package audit

import (
	"slices"
	"testing"
	"time"
)

// Retention of 0 means the log is kept for good; any other value removes only
// what is older than that many days.
func TestAuditRetentionRemovesOnlyOlderEvents(t *testing.T) {
	t.Parallel()
	logger, err := NewSQLiteLogger(SQLiteLoggerConfig{
		DataDir: t.TempDir(), CryptoMgr: newMockCryptoManager(), RetentionDays: 30,
	})
	if err != nil {
		t.Fatal(err)
	}
	defer logger.Close()
	now := time.Now()
	for id, days := range map[string]int{"today": 0, "day-29": 29, "day-31": 31, "day-400": 400} {
		if err := logger.Record(Event{ID: id, Timestamp: now.AddDate(0, 0, -days), EventType: "login", User: "alice", Success: true}); err != nil {
			t.Fatal(err)
		}
	}
	remaining := func() []string {
		t.Helper()
		events, err := logger.Query(QueryFilter{EventType: "login"})
		if err != nil {
			t.Fatal(err)
		}
		var ids []string
		for _, event := range events {
			ids = append(ids, event.ID)
		}
		slices.Sort(ids)
		return ids
	}

	logger.SetRetentionDays(0)
	logger.cleanupOldEvents()
	if got := remaining(); len(got) != 4 {
		t.Fatalf("keeping the log for good left %v, want all four events", got)
	}
	logger.SetRetentionDays(30)
	logger.cleanupOldEvents()
	if got := remaining(); !slices.Equal(got, []string{"day-29", "today"}) {
		t.Fatalf("30 days of retention left %v, want day-29 and today", got)
	}
}

// Upgrading an old audit database rebuilds its table. A signed event has to
// verify afterwards, or the whole earlier log looks tampered with.
func TestAuditUpgradeKeepsSignaturesValid(t *testing.T) {
	t.Parallel()
	dataDir, cryptoMgr := t.TempDir(), newMockCryptoManager()
	signer, err := NewSigner(dataDir+"/audit", cryptoMgr)
	if err != nil {
		t.Fatal(err)
	}
	event := Event{
		ID: "signed", Timestamp: time.Now().Add(-time.Hour).UTC().Truncate(time.Second), EventType: "startup",
		User: "alice", IP: "127.0.0.1", Path: "/api/audit", Success: true, Details: "fixture",
	}
	createLegacyAuditFixture(t, dataDir, []legacyAuditFixtureRow{
		{id: event.ID, timestamp: event.Timestamp, user: event.User, signature: signer.Sign(event)},
	})

	logger, err := NewSQLiteLogger(SQLiteLoggerConfig{DataDir: dataDir, CryptoMgr: cryptoMgr})
	if err != nil {
		t.Fatal(err)
	}
	defer logger.Close()
	events, err := logger.Query(QueryFilter{ID: event.ID})
	if err != nil || len(events) != 1 {
		t.Fatalf("loaded %d events: %v", len(events), err)
	}
	if !logger.VerifySignature(events[0]) {
		t.Fatalf("signature no longer verifies after the upgrade: %+v", events[0])
	}
}
