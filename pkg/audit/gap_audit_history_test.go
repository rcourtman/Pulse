package audit

import (
	"database/sql"
	"fmt"
	"path/filepath"
	"reflect"
	"testing"
	"time"
)

func openGapAudit(t *testing.T, cfg SQLiteLoggerConfig) *SQLiteLogger {
	t.Helper()
	if cfg.CryptoMgr == nil {
		cfg.CryptoMgr = newMockCryptoManager()
	}
	logger, err := NewSQLiteLogger(cfg)
	if err != nil {
		t.Fatalf("NewSQLiteLogger: %v", err)
	}
	t.Cleanup(func() { _ = logger.Close() })
	return logger
}

func recordGapEvents(t *testing.T, logger Logger, events ...Event) {
	t.Helper()
	for _, event := range events {
		if err := logger.Record(event); err != nil {
			t.Fatalf("record %s: %v", event.ID, err)
		}
	}
}

func gapEvent(id string, at time.Time) Event {
	return Event{ID: id, Timestamp: at, EventType: "login", User: "alice", IP: "192.0.2.1", Path: "/api/login", Success: true, Details: "ok"}
}

func gapEventIDs(events []Event) []string {
	ids := make([]string, 0, len(events))
	for _, event := range events {
		ids = append(ids, event.ID)
	}
	return ids
}

// editGapAuditFile changes an audit database the way someone with access to
// the server's files would, while Pulse is stopped.
func editGapAuditFile(t *testing.T, dataDir string, statements ...string) {
	t.Helper()
	db, err := sql.Open("sqlite", filepath.Join(dataDir, "audit", "audit.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	for _, statement := range statements {
		result, err := db.Exec(statement)
		if err != nil {
			t.Fatalf("%s: %v", statement, err)
		}
		if changed, _ := result.RowsAffected(); changed != 1 {
			t.Fatalf("%s changed %d rows, want 1", statement, changed)
		}
	}
}

// Whoever edits the audit file to hide what they did must be caught, whichever
// column they change, and untouched entries must still pass.
func TestEditedAuditFileIsReportedAsTampered(t *testing.T) {
	dataDir := t.TempDir()
	logger := openGapAudit(t, SQLiteLoggerConfig{DataDir: dataDir})
	edits := map[string]string{
		"time":    "timestamp = timestamp - 3600",
		"type":    "event_type = 'logout'",
		"user":    "user = 'mallory'",
		"ip":      "ip = '198.51.100.9'",
		"path":    "path = '/api/other'",
		"result":  "success = 1 - success",
		"details": "details = NULL",
		"id":      "id = 'renamed'",
		"erased":  "signature = ''",
	}
	at := time.Now()
	recordGapEvents(t, logger, gapEvent("untouched", at))
	statements := make([]string, 0, len(edits))
	for id, change := range edits {
		recordGapEvents(t, logger, gapEvent(id, at))
		statements = append(statements, fmt.Sprintf("UPDATE audit_events SET %s WHERE id = '%s'", change, id))
	}
	if err := logger.Close(); err != nil {
		t.Fatal(err)
	}
	editGapAuditFile(t, dataDir, statements...)

	reopened := openGapAudit(t, SQLiteLoggerConfig{DataDir: dataDir})
	events, err := reopened.Query(QueryFilter{})
	if err != nil || len(events) != len(edits)+1 {
		t.Fatalf("got %d events, %v; want %d", len(events), err, len(edits)+1)
	}
	for _, event := range events {
		if got, want := reopened.VerifySignature(event), event.ID == "untouched"; got != want {
			t.Errorf("event %q verifies = %v, want %v", event.ID, got, want)
		}
	}
}

// Organisations sign with their own keys, so an entry copied from one
// organisation's log into another's is not accepted as genuine.
func TestAuditEntryFromAnotherOrganisationFailsVerification(t *testing.T) {
	manager := NewTenantLoggerManager(t.TempDir(), &SQLiteLoggerFactory{CryptoMgr: newMockCryptoManager()})
	defer manager.Close()
	for _, org := range []string{"org-a", "org-b"} {
		if err := manager.Log(org, "login", "alice", "192.0.2.1", "/api/login", true, "ok"); err != nil {
			t.Fatal(err)
		}
	}
	events, err := manager.Query("org-a", QueryFilter{})
	if err != nil || len(events) != 1 {
		t.Fatalf("org-a events = %+v, %v; want one", events, err)
	}
	if !manager.GetLogger("org-a").(*SQLiteLogger).VerifySignature(events[0]) {
		t.Error("an entry does not verify in its own organisation")
	}
	if manager.GetLogger("org-b").(*SQLiteLogger).VerifySignature(events[0]) {
		t.Error("another organisation's entry was accepted as genuine")
	}
}

// Deleting one organisation must not stop auditing in the others, and an
// organisation's log must still be there when it is opened again.
func TestRemovingOneOrganisationsLoggerLeavesTheOthersRunning(t *testing.T) {
	manager := NewTenantLoggerManager(t.TempDir(), &SQLiteLoggerFactory{CryptoMgr: newMockCryptoManager()})
	defer manager.Close()
	log := func(org, user string) {
		t.Helper()
		if err := manager.Log(org, "login", user, "", "", true, ""); err != nil {
			t.Fatalf("log for %s: %v", org, err)
		}
	}
	log("org-a", "alice")
	log("org-b", "bob")
	manager.RemoveTenantLogger("org-a")
	log("org-b", "bea")
	log("org-a", "anna")
	for org, want := range map[string]int{"org-a": 2, "org-b": 2} {
		if got, err := manager.Count(org, QueryFilter{}); err != nil || got != want {
			t.Errorf("%s has %d events, %v; want %d", org, got, err, want)
		}
	}
}

// Filters narrow together, both ends of the time range are included, and the
// total shown beside a page ignores paging.
func TestAuditFiltersCombineAndPagesCoverEveryMatchOnce(t *testing.T) {
	logger := openGapAudit(t, SQLiteLoggerConfig{DataDir: t.TempDir()})
	start := time.Now().Add(-time.Hour).Truncate(time.Second)
	end := start.Add(10 * time.Minute)
	matching := []Event{
		gapEvent("first", start), gapEvent("tie-a", start.Add(time.Minute)),
		gapEvent("tie-b", start.Add(time.Minute)), gapEvent("tie-c", start.Add(time.Minute)), gapEvent("last", end),
	}
	recordGapEvents(t, logger, matching...)
	for id, change := range map[string]func(*Event){
		"too-early":   func(e *Event) { e.Timestamp = start.Add(-time.Second) },
		"too-late":    func(e *Event) { e.Timestamp = end.Add(time.Second) },
		"other-user":  func(e *Event) { e.User = "bob" },
		"other-type":  func(e *Event) { e.EventType = "logout" },
		"failed-same": func(e *Event) { e.Success = false },
	} {
		event := gapEvent(id, start.Add(time.Minute))
		change(&event)
		recordGapEvents(t, logger, event)
	}

	succeeded := true
	filter := QueryFilter{StartTime: &start, EndTime: &end, EventType: "login", User: "alice", Success: &succeeded, Limit: 2}
	var seen []string
	for filter.Offset = 0; filter.Offset < 8; filter.Offset += 2 {
		events, total, err := logger.QueryPage(filter)
		if err != nil {
			t.Fatal(err)
		}
		if total != len(matching) {
			t.Fatalf("total at offset %d = %d, want %d", filter.Offset, total, len(matching))
		}
		seen = append(seen, gapEventIDs(events)...)
	}
	if want := []string{"last", "tie-c", "tie-b", "tie-a", "first"}; !reflect.DeepEqual(seen, want) {
		t.Fatalf("pages returned %v, want %v", seen, want)
	}
}

// "Keep forever" must delete nothing. A limit set later applies to the next
// cleanup, which leaves a signed record of how much it removed.
func TestAuditRetentionKeepsForeverUntilALimitIsSet(t *testing.T) {
	dataDir := t.TempDir()
	logger := openGapAudit(t, SQLiteLoggerConfig{DataDir: dataDir, RetentionConfigured: true})
	now := time.Now()
	recordGapEvents(t, logger,
		gapEvent("ancient", now.AddDate(-5, 0, 0)), gapEvent("older", now.AddDate(0, 0, -11)), gapEvent("newer", now.AddDate(0, 0, -9)))
	logger.cleanupOldEvents()
	if count, err := logger.Count(QueryFilter{}); err != nil || count != 3 {
		t.Fatalf("keeping forever left %d events, %v; want 3", count, err)
	}

	logger.SetRetentionDays(10)
	logger.cleanupOldEvents()
	events, err := logger.Query(QueryFilter{})
	if err != nil || len(events) != 2 {
		t.Fatalf("after cleanup = %+v, %v; want the newer event and the cleanup record", events, err)
	}
	if events[1].ID != "newer" {
		t.Errorf("kept %q, want newer", events[1].ID)
	}
	if record := events[0]; record.EventType != "audit_cleanup" || !logger.VerifySignature(record) {
		t.Errorf("cleanup record = %+v, want a verifiable audit_cleanup event", record)
	}
}

// Requests do not wait for the audit database, so events can still be queued
// when Pulse stops. Close must write them rather than lose the last actions.
func TestQueuedAuditEventsAreWrittenOnShutdown(t *testing.T) {
	dataDir := t.TempDir()
	backend := openGapAudit(t, SQLiteLoggerConfig{DataDir: dataDir})
	backend.mu.Lock() // a slow disk: nothing can be written yet
	logger := NewAsyncLogger(backend, AsyncLoggerConfig{BufferSize: 64})
	for i := range 20 {
		recordGapEvents(t, logger, gapEvent(fmt.Sprintf("event-%d", i), time.Now()))
	}
	backend.mu.Unlock()
	if err := logger.Close(); err != nil {
		t.Fatal(err)
	}

	reopened := openGapAudit(t, SQLiteLoggerConfig{DataDir: dataDir})
	if count, err := reopened.Count(QueryFilter{}); err != nil || count != 20 {
		t.Fatalf("events after restart = %d, %v; want 20", count, err)
	}
}
