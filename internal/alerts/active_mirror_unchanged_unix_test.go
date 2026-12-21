//go:build !windows

package alerts

import (
	"bytes"
	"errors"
	"os"
	"path/filepath"
	"sync/atomic"
	"testing"
	"time"

	"github.com/rcourtman/pulse-go-rewrite/internal/alerts/eventlog"
)

// Equal size and safe permissions do not establish checkpoint identity. A
// valid but stale record must be repaired even when metadata looks unchanged.
func TestActiveMirrorRepairsSameSizeStaleContent(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	m := &Manager{alertsDir: dir}
	alerts := []*Alert{{ID: "a", Acknowledged: true, AckUser: "operator"}}
	save := func() {
		t.Helper()
		if err := m.writeActiveAlertsRecoveryMirror(alerts); err != nil {
			t.Fatal(err)
		}
	}
	save()
	path := filepath.Join(dir, "active-alerts.json")
	want, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	stale := bytes.Replace(want, []byte("operator"), []byte("previous"), 1)
	if bytes.Equal(stale, want) || len(stale) != len(want) {
		t.Fatal("fixture must change content without changing size")
	}
	if err := os.WriteFile(path, stale, alertsFilePerm); err != nil {
		t.Fatal(err)
	}
	save()
	got, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(got, want) {
		t.Fatal("same-size stale acknowledgement survived checkpoint")
	}
	repaired, err := os.Stat(path)
	if err != nil {
		t.Fatal(err)
	}
	save()
	after, err := os.Stat(path)
	if err != nil {
		t.Fatal(err)
	}
	if !os.SameFile(repaired, after) {
		t.Fatal("repaired checkpoint did not return to unchanged fast path")
	}
}

func TestActiveMirrorUnchangedRepairsUnsafeDestination(t *testing.T) {
	t.Parallel()
	for _, kind := range []string{"permissions", "symlink"} {
		t.Run(kind, func(t *testing.T) {
			dir := t.TempDir()
			m := &Manager{alertsDir: dir}
			alerts := []*Alert{{ID: "a"}}
			save := func() {
				t.Helper()
				if err := m.writeActiveAlertsRecoveryMirror(alerts); err != nil {
					t.Fatal(err)
				}
			}
			save()
			path := filepath.Join(dir, "active-alerts.json")
			target := path + ".target"
			if kind == "permissions" {
				if err := os.Chmod(path, 0644); err != nil {
					t.Fatal(err)
				}
			} else {
				if err := os.Rename(path, target); err != nil {
					t.Fatal(err)
				}
				if err := os.Symlink(target, path); err != nil {
					t.Fatal(err)
				}
			}
			save()
			info, err := os.Lstat(path)
			if err != nil {
				t.Fatal(err)
			}
			if !info.Mode().IsRegular() || info.Mode().Perm() != alertsFilePerm {
				t.Fatalf("unsafe mirror accepted: %v", info.Mode())
			}
			if kind == "symlink" {
				original, err := os.Stat(target)
				if err != nil {
					t.Fatal(err)
				}
				if os.SameFile(original, info) {
					t.Fatal("symlink target reused")
				}
			}
		})
	}
}

func TestActiveMirrorSkipsDirectorySyncWhenAlreadySyncedAndRetriesAfterFailure(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	var syncCalls atomic.Int32
	var failNextSync atomic.Bool
	m := &Manager{
		alertsDir: dir,
		activeRecoveryDirSync: func(path string) error {
			syncCalls.Add(1)
			if failNextSync.CompareAndSwap(true, false) {
				return errors.New("injected directory sync failure")
			}
			return syncActiveAlertsDirectory(path)
		},
	}

	boundary := eventlog.JournalBoundary{ID: "journal-1", Sequence: 4}
	alertsV1 := []*Alert{{ID: "a", Acknowledged: false}}
	if err := m.writeActiveAlertsRecoveryMirror(alertsV1, boundary); err != nil {
		t.Fatalf("initial mirror write: %v", err)
	}
	mirrorPath := filepath.Join(dir, "active-alerts.json")
	capturePath := filepath.Join(dir, "active-alerts.capture.json")
	mirrorBefore, err := os.Stat(mirrorPath)
	if err != nil {
		t.Fatal(err)
	}
	captureBefore, err := os.Stat(capturePath)
	if err != nil {
		t.Fatal(err)
	}

	syncsAfterInit := syncCalls.Load()
	if syncsAfterInit == 0 {
		t.Fatal("expected initial mirror/capture write to sync alerts directory")
	}

	// Repeated unchanged writes must perform zero directory fsyncs and keep files intact.
	for i := 0; i < 3; i++ {
		if err := m.writeActiveAlertsRecoveryMirror(alertsV1, boundary); err != nil {
			t.Fatalf("unchanged mirror write #%d: %v", i+1, err)
		}
	}
	if got := syncCalls.Load(); got != syncsAfterInit {
		t.Fatalf("unchanged mirror/capture checkpoints synced directory %d extra times", got-syncsAfterInit)
	}
	mirrorAfter, err := os.Stat(mirrorPath)
	if err != nil {
		t.Fatal(err)
	}
	captureAfter, err := os.Stat(capturePath)
	if err != nil {
		t.Fatal(err)
	}
	if !os.SameFile(mirrorBefore, mirrorAfter) || !os.SameFile(captureBefore, captureAfter) {
		t.Fatal("unchanged checkpoint replaced mirror or capture file")
	}

	// If a rename's directory sync fails, the next unchanged checkpoint must retry it once.
	alertsV2 := []*Alert{{ID: "a", Acknowledged: true, AckUser: "operator"}}
	failNextSync.Store(true)
	if err := m.writeActiveAlertsRecoveryMirror(alertsV2, boundary); err == nil {
		t.Fatal("expected injected directory sync failure")
	}
	syncsAfterFailure := syncCalls.Load()

	if err := m.writeActiveAlertsRecoveryMirror(alertsV2, boundary); err != nil {
		t.Fatalf("retry after directory sync failure: %v", err)
	}
	syncsAfterRetry := syncCalls.Load()
	if syncsAfterRetry <= syncsAfterFailure {
		t.Fatalf("unchanged retry did not re-sync dirty directory (before=%d after=%d)", syncsAfterFailure, syncsAfterRetry)
	}

	// Once the retry syncs cleanly, further unchanged writes skip directory sync again.
	if err := m.writeActiveAlertsRecoveryMirror(alertsV2, boundary); err != nil {
		t.Fatalf("post-retry unchanged mirror write: %v", err)
	}
	if got := syncCalls.Load(); got != syncsAfterRetry {
		t.Fatalf("post-retry unchanged checkpoint synced directory %d extra times", got-syncsAfterRetry)
	}
}

func TestSaveActiveAlertsEndToEndSkipsUnchangedSQLiteAndMirrorWrites(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	store, err := eventlog.Open(dir)
	if err != nil {
		t.Fatalf("eventlog.Open: %v", err)
	}
	t.Cleanup(store.Close)

	var syncCalls atomic.Int32
	m := &Manager{
		alertsDir:    dir,
		activeAlerts: map[string]*Alert{},
		activeRecoveryDirSync: func(path string) error {
			syncCalls.Add(1)
			return syncActiveAlertsDirectory(path)
		},
	}
	m.eventLog.Store(store)

	if err := m.SaveActiveAlerts(); err != nil {
		t.Fatalf("initial SaveActiveAlerts: %v", err)
	}
	rev1, err := store.ActiveStateRevision()
	if err != nil {
		t.Fatalf("ActiveStateRevision: %v", err)
	}
	walStat := func() int64 {
		info, err := os.Stat(filepath.Join(dir, "events.db-wal"))
		if os.IsNotExist(err) {
			return 0
		}
		if err != nil {
			t.Fatalf("stat events.db-wal: %v", err)
		}
		return info.Size()
	}
	walBefore := walStat()
	syncsBefore := syncCalls.Load()
	files := []string{
		filepath.Join(dir, "active-alerts.json"),
		filepath.Join(dir, "active-alerts.capture.json"),
		filepath.Join(dir, intentPendingFileName),
	}
	beforeStats := make([]os.FileInfo, len(files))
	for i, path := range files {
		info, err := os.Stat(path)
		if err != nil {
			t.Fatalf("stat %s: %v", path, err)
		}
		beforeStats[i] = info
	}

	// Simulate repeated idle periodicSaveAlerts ticks.
	for i := 0; i < 3; i++ {
		if err := m.SaveActiveAlerts(); err != nil {
			t.Fatalf("idle SaveActiveAlerts #%d: %v", i+1, err)
		}
	}

	revAfterIdle, err := store.ActiveStateRevision()
	if err != nil || revAfterIdle != rev1 {
		t.Fatalf("idle SaveActiveAlerts advanced revision: %d -> %d (err=%v)", rev1, revAfterIdle, err)
	}
	if got := walStat(); got != walBefore {
		t.Fatalf("idle SaveActiveAlerts grew events.db-wal: %d -> %d bytes", walBefore, got)
	}
	if got := syncCalls.Load(); got != syncsBefore {
		t.Fatalf("idle SaveActiveAlerts synced alerts directory %d extra times", got-syncsBefore)
	}
	for i, path := range files {
		after, err := os.Stat(path)
		if err != nil {
			t.Fatalf("stat %s after idle: %v", path, err)
		}
		if !os.SameFile(beforeStats[i], after) {
			t.Fatalf("idle SaveActiveAlerts replaced %s", path)
		}
	}

	// A genuine active-alert change still persists to both SQLite and JSON mirror.
	now := time.Now().UTC().Truncate(time.Second)
	m.mu.Lock()
	m.activeAlerts["vm-1-cpu"] = &Alert{
		ID:         "vm-1-cpu",
		Type:       "cpu",
		ResourceID: "vm-1",
		StartTime:  now,
		LastSeen:   now,
		Value:      95,
	}
	m.mu.Unlock()
	if err := m.SaveActiveAlerts(); err != nil {
		t.Fatalf("changed SaveActiveAlerts: %v", err)
	}
	revAfterChange, err := store.ActiveStateRevision()
	if err != nil || revAfterChange <= rev1 {
		t.Fatalf("changed SaveActiveAlerts did not advance revision: %d -> %d (err=%v)", rev1, revAfterChange, err)
	}
	rows, err := store.LoadActiveState()
	// Checkpoints store the canonical exported identity, not the legacy map key.
	const wantID = "vm-1::metric-threshold:cpu"
	if err != nil || len(rows) != 1 || rows[0].AlertID != wantID {
		ids := make([]string, 0, len(rows))
		for _, row := range rows {
			ids = append(ids, row.AlertID)
		}
		t.Fatalf("LoadActiveState after change = (%v, %v), want [%s]", ids, err, wantID)
	}
}
