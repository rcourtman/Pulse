package alerts

import (
	"encoding/json"
	"os"
	"testing"
	"time"

	"github.com/rcourtman/pulse-go-rewrite/internal/alerts/eventlog"
)

func damagedHistorySource(t *testing.T) (dataDir, historyFile, backupFile string, complete []byte) {
	t.Helper()
	dataDir = t.TempDir()
	m := NewManagerWithDataDir(dataDir)
	historyFile, backupFile = m.historyManager.historyFile, m.historyManager.backupFile
	m.Stop()
	for _, path := range []string{historyFile, backupFile} {
		if err := os.Remove(path); err != nil && !os.IsNotExist(err) {
			t.Fatal(err)
		}
	}
	start := time.Now().Add(-2 * time.Hour).UTC()
	acked := start.Add(time.Minute)
	complete, err := json.Marshal([]HistoryEntry{{Timestamp: start, Alert: Alert{
		ID: "lab:pve:101-cpu", Type: "cpu", Level: AlertLevelWarning, ResourceID: "lab:pve:101",
		StartTime: start, LastSeen: start.Add(10 * time.Minute), Acknowledged: true, AckTime: &acked, AckUser: "bob",
	}}})
	if err != nil {
		t.Fatal(err)
	}
	return dataDir, historyFile, backupFile, complete
}

func TestDamagedLegacyHistoryIsImportedFromItsBackup(t *testing.T) {
	t.Parallel()
	dataDir, historyFile, backupFile, complete := damagedHistorySource(t)
	if err := os.WriteFile(historyFile, complete[:len(complete)/2], 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(backupFile, complete, 0o600); err != nil {
		t.Fatal(err)
	}
	// The second start reads the retired copies, whose primary is still damaged.
	for start := 1; start <= 2; start++ {
		m := NewManagerWithDataDir(dataDir)
		m.EnableEventLog()
		history := m.GetAlertHistory(0)
		status := m.EventHistoryDurability()
		m.SetEventLog(nil)
		m.Stop()
		if len(history) != 1 || !history[0].Acknowledged || history[0].AckUser != "bob" {
			t.Fatalf("start %d: history = %+v, want the acknowledged entry from the backup", start, summarizeHistory(history))
		}
		if status.Error != "" {
			t.Fatalf("start %d: history reported unavailable: %s", start, status.Error)
		}
	}
}

func TestNewHistorySurvivesRestartBesideUnreadableLegacyFile(t *testing.T) {
	t.Parallel()
	dataDir, historyFile, _, _ := damagedHistorySource(t)
	if err := os.WriteFile(historyFile, nil, 0o600); err != nil {
		t.Fatal(err)
	}
	m := NewManagerWithDataDir(dataDir)
	m.EnableEventLog()
	now := time.Now()
	alert := &Alert{ID: "new-alert", Type: "cpu", Level: AlertLevelWarning, ResourceID: "vm", StartTime: now, LastSeen: now}
	m.recordAlertEvent(eventlog.TypeFired, alert, alert.ID, "", "", nil)
	m.recordAlertEvent(eventlog.TypeResolved, alert, alert.ID, "", "", nil)
	m.SetEventLog(nil)
	m.Stop()

	restarted := NewManagerWithDataDir(dataDir)
	t.Cleanup(restarted.Stop)
	restarted.EnableEventLog()
	if history := restarted.GetAlertHistory(0); len(history) != 1 || history[0].ResourceID != "vm" {
		t.Fatalf("history after restart = %+v, want the alert recorded before it", summarizeHistory(history))
	}
	if restarted.EventHistoryDurability().Error == "" {
		t.Fatal("the unreadable legacy file is no longer reported")
	}
	if info, err := os.Stat(historyFile); err != nil || info.Size() != 0 {
		t.Fatalf("unreadable legacy file was changed: %v %v", info, err)
	}
}

// Without the event log the JSON files stay in use. A save that fails must not
// cost the backup the history was just read from.
func TestDamagedLegacyHistoryKeepsItsBackupUntilASaveSucceeds(t *testing.T) {
	t.Parallel()
	dataDir, historyFile, backupFile, complete := damagedHistorySource(t)
	if err := os.WriteFile(historyFile, complete[:len(complete)/2], 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(backupFile, complete, 0o600); err != nil {
		t.Fatal(err)
	}
	m := NewManagerWithDataDir(dataDir)
	t.Cleanup(m.Stop)
	// A non-empty directory in its place makes the final rename fail, as root too.
	if err := os.Remove(historyFile); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(historyFile+"/blocks-the-rename", 0o700); err != nil {
		t.Fatal(err)
	}
	if err := m.historyManager.saveHistoryWithRetry(1); err == nil {
		t.Fatal("save unexpectedly succeeded")
	}
	if kept, err := os.ReadFile(backupFile); err != nil || string(kept) != string(complete) {
		t.Fatalf("the only complete copy was changed by a failed save: %v", err)
	}

	if err := os.RemoveAll(historyFile); err != nil {
		t.Fatal(err)
	}
	if err := m.historyManager.saveHistoryWithRetry(1); err != nil {
		t.Fatal(err)
	}
	var saved []HistoryEntry
	if data, err := os.ReadFile(historyFile); err != nil || json.Unmarshal(data, &saved) != nil || len(saved) != 1 {
		t.Fatalf("history after a successful save = %d entries, %v", len(saved), err)
	}
}

// A readable file with one entry that cannot be imported is in memory. The log
// does not hold its entries, so it must not be served in its place.
func TestHistoryWithUnidentifiableEntryIsStillShown(t *testing.T) {
	t.Parallel()
	dataDir, historyFile, _, complete := damagedHistorySource(t)
	var entries []HistoryEntry
	if err := json.Unmarshal(complete, &entries); err != nil {
		t.Fatal(err)
	}
	entries = append(entries, HistoryEntry{Timestamp: time.Now(), Alert: Alert{StartTime: time.Now(), LastSeen: time.Now()}})
	data, err := json.Marshal(entries)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(historyFile, data, 0o600); err != nil {
		t.Fatal(err)
	}
	m := NewManagerWithDataDir(dataDir)
	t.Cleanup(m.Stop)
	m.EnableEventLog()
	found := false
	for _, alert := range m.GetAlertHistory(0) {
		found = found || alert.AckUser == "bob"
	}
	if !found {
		t.Fatalf("history read before the upgrade is hidden: %+v", summarizeHistory(m.GetAlertHistory(0)))
	}
}
