package updates

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"
)

// writeHistoryJournal writes entries exactly as an earlier Pulse process
// would have left them in update-history.jsonl.
func writeHistoryJournal(t *testing.T, dir string, entries ...UpdateHistoryEntry) string {
	t.Helper()
	var b strings.Builder
	for _, entry := range entries {
		data, err := json.Marshal(entry)
		if err != nil {
			t.Fatalf("marshal %s: %v", entry.EventID, err)
		}
		b.Write(data)
		b.WriteByte('\n')
	}
	path := filepath.Join(dir, updateHistoryFileName)
	if err := os.WriteFile(path, []byte(b.String()), 0o644); err != nil {
		t.Fatalf("write journal: %v", err)
	}
	return path
}

// #5422: a forced LXC restart killed an in-app update mid-attempt, and after
// the restart Update History kept showing it "In progress" beside the later
// update that succeeded. A fresh process must report such leftovers as failed
// with an interrupted reason, and leave every settled entry exactly as written.
func TestUpdateHistoryReportsAttemptsLeftByAStoppedProcessAsInterrupted(t *testing.T) {
	t.Parallel()

	dir := t.TempDir()
	base := time.Date(2026, 12, 1, 10, 0, 0, 0, time.UTC)
	priorFailure := &UpdateError{Message: "failed to download update: timeout", Code: "update_failed"}
	journal := writeHistoryJournal(t, dir,
		UpdateHistoryEntry{EventID: "abandoned-update", Timestamp: base, Action: "update", VersionFrom: "6.9.0", VersionTo: "6.10.0", DeploymentType: "proxmoxve", Status: StatusInProgress},
		UpdateHistoryEntry{EventID: "later-success", Timestamp: base.Add(time.Hour), Action: "update", VersionFrom: "6.9.0", VersionTo: "6.10.0", DeploymentType: "proxmoxve", Status: StatusSuccess, BackupPath: "/opt/pulse/backup-1", DurationMs: 41000},
		UpdateHistoryEntry{EventID: "failed-download", Timestamp: base.Add(2 * time.Hour), Action: "update", Status: StatusFailed, Error: priorFailure},
		UpdateHistoryEntry{EventID: "rolled-back", Timestamp: base.Add(3 * time.Hour), Action: "update", Status: StatusRolledBack},
		UpdateHistoryEntry{EventID: "cancelled", Timestamp: base.Add(4 * time.Hour), Action: "update", Status: StatusCancelled},
		UpdateHistoryEntry{EventID: "abandoned-rollback", Timestamp: base.Add(5 * time.Hour), Action: "rollback", RelatedEventID: "rolled-back", Status: StatusInProgress},
		UpdateHistoryEntry{EventID: "abandoned-with-reason", Timestamp: base.Add(6 * time.Hour), Action: "update", Status: StatusInProgress, Error: &UpdateError{Message: "kept", Code: "custom"}},
	)
	before, err := os.ReadFile(journal)
	if err != nil {
		t.Fatalf("read journal: %v", err)
	}

	h, err := NewUpdateHistory(dir)
	if err != nil {
		t.Fatalf("NewUpdateHistory: %v", err)
	}

	get := func(id string) *UpdateHistoryEntry {
		t.Helper()
		entry, err := h.GetEntry(id)
		if err != nil {
			t.Fatalf("GetEntry(%s): %v", id, err)
		}
		return entry
	}

	update := get("abandoned-update")
	if update.Status != StatusFailed || update.Error == nil || update.Error.Code != interruptedEntryErrorCode || update.Error.Message != interruptedUpdateErrorMessage {
		t.Fatalf("abandoned update = %+v (error %+v), want failed with interrupted reason", update, update.Error)
	}
	if update.VersionFrom != "6.9.0" || update.VersionTo != "6.10.0" || update.DurationMs != 0 || !update.Timestamp.Equal(base) {
		t.Fatalf("abandoned update identity changed: %+v", update)
	}
	rollback := get("abandoned-rollback")
	if rollback.Status != StatusFailed || rollback.Error == nil || rollback.Error.Message != interruptedRollbackErrorMessage || rollback.RelatedEventID != "rolled-back" {
		t.Fatalf("abandoned rollback = %+v (error %+v), want failed with rollback reason", rollback, rollback.Error)
	}
	if kept := get("abandoned-with-reason"); kept.Status != StatusFailed || kept.Error == nil || kept.Error.Code != "custom" || kept.Error.Message != "kept" {
		t.Fatalf("abandoned entry with a recorded reason = %+v (error %+v), want failed with its own reason", kept, kept.Error)
	}

	if s := get("later-success"); s.Status != StatusSuccess || s.Error != nil || s.BackupPath != "/opt/pulse/backup-1" || s.DurationMs != 41000 {
		t.Fatalf("completed update changed: %+v", s)
	}
	if f := get("failed-download"); f.Status != StatusFailed || f.Error == nil || *f.Error != *priorFailure {
		t.Fatalf("failed update changed: %+v", f)
	}
	if r := get("rolled-back"); r.Status != StatusRolledBack || r.Error != nil {
		t.Fatalf("rolled back update changed: %+v", r)
	}
	if c := get("cancelled"); c.Status != StatusCancelled || c.Error != nil {
		t.Fatalf("cancelled update changed: %+v", c)
	}
	if stillRunning := h.ListEntries(HistoryFilter{Status: StatusInProgress}); len(stillRunning) != 0 {
		t.Fatalf("in_progress filter after restart = %+v, want none", stillRunning)
	}
	if latest, err := h.GetLatestSuccessful(); err != nil || latest.EventID != "later-success" {
		t.Fatalf("GetLatestSuccessful = %+v, %v; want later-success", latest, err)
	}

	// Loading reads only: the journal is not rewritten at startup.
	after, err := os.ReadFile(journal)
	if err != nil {
		t.Fatalf("re-read journal: %v", err)
	}
	if string(after) != string(before) {
		t.Fatalf("loading history rewrote the journal")
	}

	// An attempt this process starts is genuinely active and stays in
	// progress until it settles.
	ctx := context.Background()
	activeID, err := h.CreateEntry(ctx, UpdateHistoryEntry{Action: "update", Status: StatusInProgress})
	if err != nil {
		t.Fatalf("CreateEntry: %v", err)
	}
	if active := get(activeID); active.Status != StatusInProgress || active.Error != nil {
		t.Fatalf("active attempt = %+v, want in_progress without error", active)
	}
	if err := h.UpdateEntry(ctx, activeID, func(e *UpdateHistoryEntry) error {
		e.Status = StatusSuccess
		return nil
	}); err != nil {
		t.Fatalf("UpdateEntry: %v", err)
	}

	// The rewrite that settles it persists the interrupted outcome too, and a
	// further restart reads the same result.
	reopened, err := NewUpdateHistory(dir)
	if err != nil {
		t.Fatalf("reopen: %v", err)
	}
	if got, err := reopened.GetEntry("abandoned-update"); err != nil || got.Status != StatusFailed || got.Error == nil || got.Error.Code != interruptedEntryErrorCode {
		t.Fatalf("reopened abandoned update = %+v, %v", got, err)
	}
	if got, err := reopened.GetEntry(activeID); err != nil || got.Status != StatusSuccess {
		t.Fatalf("reopened settled attempt = %+v, %v", got, err)
	}
	persisted, err := os.ReadFile(journal)
	if err != nil {
		t.Fatalf("read persisted journal: %v", err)
	}
	if strings.Contains(string(persisted), `"status":"in_progress"`) {
		t.Fatalf("journal still records an in_progress attempt after the rewrite:\n%s", persisted)
	}
}

// The interrupted reason must not be mistaken for a specific failing update
// stage by the update funnel classifier, which matches stage words in the
// error text.
func TestInterruptedHistoryReasonsNameNoUpdateStage(t *testing.T) {
	t.Parallel()
	for _, message := range []string{interruptedUpdateErrorMessage, interruptedRollbackErrorMessage} {
		lower := strings.ToLower(interruptedEntryErrorCode + " " + message)
		for _, stage := range []string{"signature", "checksum", "download", "disk space", "insufficient disk", "extract", "archive", "backup", "apply", "restart"} {
			if strings.Contains(lower, stage) {
				t.Fatalf("interrupted reason %q names update stage %q", message, stage)
			}
		}
	}
}

// A finished operation must be on disk as successful before the restart is
// announced or scheduled: the next process reports whatever is still in
// progress as failed. Holding the publisher parks the rollback inside its
// "restarting" announcement, where the journal shows what a restart at that
// moment would leave behind.
func TestFinishedOperationIsRecordedBeforeRestartIsAnnounced(t *testing.T) {
	h := newOwnershipHarness(t)
	backupDir := filepath.Join(os.Getenv("PULSE_DATA_DIR"), "backup-20261104-235900")
	if err := os.MkdirAll(backupDir, 0o755); err != nil {
		t.Fatalf("mkdir backup: %v", err)
	}
	useFakeServerBinary(t, h.manager, backupDir, "6.5.0")
	historyDir := t.TempDir()
	history, err := NewUpdateHistory(historyDir)
	if err != nil {
		t.Fatalf("NewUpdateHistory: %v", err)
	}
	eventID, err := history.CreateEntry(context.Background(), UpdateHistoryEntry{
		Action: "update", Status: StatusSuccess, VersionFrom: "6.5.0", VersionTo: "6.6.0", BackupPath: backupDir,
	})
	if err != nil {
		t.Fatalf("CreateEntry: %v", err)
	}
	h.manager.SetHistory(history)

	waitFor := func(what string, reached func() bool) {
		t.Helper()
		for deadline := time.Now().Add(ownershipTimeout); !reached(); time.Sleep(time.Millisecond) {
			if time.Now().After(deadline) {
				t.Fatalf("timed out waiting for %s", what)
			}
		}
	}

	// A history reader stops the rollback at its first journal write, after it
	// has published "restoring" and before it publishes anything else.
	history.mu.RLock()
	releaseHistory := sync.OnceFunc(history.mu.RUnlock)
	defer releaseHistory()
	done := make(chan error, 1)
	go func() {
		done <- h.manager.RollbackToBackup(context.Background(), RollbackRequest{EventID: eventID})
	}()
	waitFor("the restoring stage", func() bool {
		for _, s := range h.progress.snapshot() {
			if s.Status == "restoring" {
				return true
			}
		}
		return false
	})

	h.manager.lifecycleMu.Lock()
	releasePublisher := sync.OnceFunc(h.manager.lifecycleMu.Unlock)
	defer releasePublisher()
	releaseHistory()
	waitFor("the restarting stage", func() bool { return h.manager.GetStatus().Status == "restarting" })

	// Load the journal the way the restarted process would.
	reopened, err := NewUpdateHistory(historyDir)
	if err != nil {
		t.Fatalf("reopen history: %v", err)
	}
	rollbacks := reopened.ListEntries(HistoryFilter{Action: "rollback"})
	if len(rollbacks) != 1 || rollbacks[0].Status != StatusSuccess || rollbacks[0].Error != nil {
		t.Errorf("history after a restart at this point = %+v, want one successful rollback", rollbacks)
	}

	releasePublisher()
	if err := <-done; err != nil {
		t.Fatalf("RollbackToBackup: %v", err)
	}
}

// Updaters before v6.12.0 scheduled the restart before they recorded the
// result, so a slow disk could leave an installed update in_progress. The
// version that ran next proves it was installed. A retry from the old version,
// an attempt that never reached its backup, and a switch between builds of one
// version prove nothing and stay interrupted.
func TestUpdateHistoryReportsAnInstalledUpdateWithoutAResultAsSuccessful(t *testing.T) {
	previous := BuildVersion
	BuildVersion = "6.13.0"
	t.Cleanup(func() { BuildVersion = previous })

	interrupted := &UpdateError{Message: interruptedUpdateErrorMessage, Code: interruptedEntryErrorCode}
	attempt := func(id, from, to, backup string) UpdateHistoryEntry {
		return UpdateHistoryEntry{EventID: id, Action: "update", VersionFrom: from, VersionTo: to, BackupPath: backup, Status: StatusInProgress}
	}
	alreadyFailed := attempt("installed-reported-failed", "6.11.0", "v6.11.1", "/b/3")
	alreadyFailed.Status, alreadyFailed.Error = StatusFailed, interrupted
	otherFailure := attempt("other-failure", "6.11.1", "6.12.0", "/b/4")
	otherFailure.Status, otherFailure.Error = StatusFailed, &UpdateError{Message: "failed to apply update: x", Code: "update_failed"}

	dir := t.TempDir()
	writeHistoryJournal(t, dir,
		attempt("retried", "6.10.0", "6.11.0", "/b/1"),
		attempt("no-backup", "6.10.0", "6.11.0", ""),
		alreadyFailed,
		otherFailure,
		attempt("same-version-switch", "6.12.0", "6.12.0", "/b/5"),
		attempt("installed", "6.12.0", "v6.13.0", "/b/6"),
	)
	h, err := NewUpdateHistory(dir)
	if err != nil {
		t.Fatalf("NewUpdateHistory: %v", err)
	}
	for id, want := range map[string]struct {
		status UpdateStatusType
		code   string
	}{
		"retried":                   {StatusFailed, interruptedEntryErrorCode},
		"no-backup":                 {StatusFailed, interruptedEntryErrorCode},
		"installed-reported-failed": {StatusSuccess, ""},
		"other-failure":             {StatusFailed, "update_failed"},
		"same-version-switch":       {StatusFailed, interruptedEntryErrorCode},
		"installed":                 {StatusSuccess, ""},
	} {
		entry, err := h.GetEntry(id)
		if err != nil {
			t.Fatalf("GetEntry(%s): %v", id, err)
		}
		code := ""
		if entry.Error != nil {
			code = entry.Error.Code
		}
		if entry.Status != want.status || code != want.code {
			t.Errorf("%s = %s (code %q), want %s (code %q)", id, entry.Status, code, want.status, want.code)
		}
	}

	// The same newest entry under any other running version is unproven.
	BuildVersion = "6.12.0"
	h, err = NewUpdateHistory(dir)
	if err != nil {
		t.Fatalf("reopen: %v", err)
	}
	if entry, err := h.GetEntry("installed"); err != nil || entry.Status != StatusFailed {
		t.Errorf("update to a version that is not running = %+v, %v; want failed", entry, err)
	}
}
