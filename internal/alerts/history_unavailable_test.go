package alerts

import (
	"context"
	"database/sql"
	"errors"
	"os"
	"path/filepath"
	"testing"
	"time"

	_ "modernc.org/sqlite"
)

func managerWithSavedHistory(t *testing.T) (dataDir, eventsPath string) {
	t.Helper()
	dataDir = t.TempDir()
	m := NewManagerWithDataDir(dataDir)
	m.EnableEventLog()
	if !m.RaiseSystemAlert(SystemAlertInput{Type: "storage", Level: AlertLevelWarning, Message: "saved alert", Fingerprint: "one"}) {
		t.Fatal("alert was not raised")
	}
	m.Stop()
	// The next start moves the history file into the event log.
	m = NewManagerWithDataDir(dataDir)
	m.EnableEventLog()
	m.Stop()
	matches, _ := filepath.Glob(filepath.Join(dataDir, "alerts", "events.db"))
	if len(matches) != 1 {
		t.Fatalf("event log not found under %s", dataDir)
	}
	return dataDir, matches[0]
}

func TestReadAlertHistoryReportsDamagedEventLog(t *testing.T) {
	dataDir, eventsPath := managerWithSavedHistory(t)
	for _, suffix := range []string{"-wal", "-shm"} {
		_ = os.Remove(eventsPath + suffix)
	}
	if err := os.WriteFile(eventsPath, []byte("this is not a database, and it is long enough to be read as one"), 0o600); err != nil {
		t.Fatal(err)
	}

	m := NewManagerWithDataDir(dataDir)
	t.Cleanup(m.Stop)
	m.EnableEventLog()

	if history, err := m.ReadAlertHistory(time.Time{}, 10); !errors.Is(err, ErrAlertHistoryUnavailable) {
		t.Fatalf("damaged event log gave %d alerts and error %v, want ErrAlertHistoryUnavailable", len(history), err)
	}
	if !m.EventLogFailedAtStart() || m.ProbeEventLog() == nil {
		t.Fatal("damaged event log was not reported as unusable")
	}
}

func TestReadAlertHistoryWithHealthyEventLog(t *testing.T) {
	dataDir, _ := managerWithSavedHistory(t)
	m := NewManagerWithDataDir(dataDir)
	t.Cleanup(m.Stop)
	m.EnableEventLog()
	history, err := m.ReadAlertHistory(time.Time{}, 10)
	if err != nil || len(history) != 1 {
		t.Fatalf("got %d alerts and error %v, want the saved one", len(history), err)
	}
	if m.EventLogFailedAtStart() {
		t.Fatal("healthy event log was reported as failed")
	}
}

func TestLockedEventLogDoesNotHoldStartupForMinutes(t *testing.T) {
	if testing.Short() {
		t.Skip("waits for the 30 second database lock timeout")
	}
	dataDir, eventsPath := managerWithSavedHistory(t)
	db, err := sql.Open("sqlite", eventsPath)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	conn, err := db.Conn(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Close()
	for _, statement := range []string{"PRAGMA locking_mode=EXCLUSIVE", "BEGIN EXCLUSIVE"} {
		if _, err := conn.ExecContext(context.Background(), statement); err != nil {
			t.Fatal(err)
		}
	}

	m := NewManagerWithDataDir(dataDir)
	t.Cleanup(m.Stop)
	started := time.Now()
	m.EnableEventLog()
	if took := time.Since(started); took > time.Minute {
		t.Fatalf("startup waited %s for a locked event log", took)
	}
	if _, err := m.ReadAlertHistory(time.Time{}, 10); !errors.Is(err, ErrAlertHistoryUnavailable) {
		t.Fatalf("locked event log: error %v, want ErrAlertHistoryUnavailable", err)
	}

	_, _ = conn.ExecContext(context.Background(), "ROLLBACK")
	conn.Close()
	db.Close()
	deadline := time.Now().Add(20 * time.Second)
	for m.ProbeEventLog() != nil {
		if time.Now().After(deadline) {
			t.Fatalf("event log still unusable after the lock was released: %v", m.ProbeEventLog())
		}
		time.Sleep(100 * time.Millisecond)
	}
	// Storage recovery now reloads the manager.
	m.Stop()
	m = NewManagerWithDataDir(dataDir)
	t.Cleanup(m.Stop)
	m.EnableEventLog()
	if history, err := m.ReadAlertHistory(time.Time{}, 10); err != nil || len(history) != 1 {
		t.Fatalf("after release: %d alerts, error %v", len(history), err)
	}
}
