package config_test

import (
	"bytes"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/rcourtman/pulse-go-rewrite/internal/config"
)

type controllableTopologyFS struct {
	mu               sync.Mutex
	failTargetSuffix string
	failRename       bool
	failAllRenames   bool
	onReadFile       func(name string)
	onStat           func(name string)
	onRename         func(oldpath, newpath string)
}

func (f *controllableTopologyFS) setFailAllRenames(v bool) {
	f.mu.Lock()
	f.failAllRenames = v
	f.mu.Unlock()
}

func (f *controllableTopologyFS) ReadFile(name string) ([]byte, error) {
	f.mu.Lock()
	onRead := f.onReadFile
	f.mu.Unlock()
	if onRead != nil {
		onRead(name)
	}
	return os.ReadFile(name)
}
func (f *controllableTopologyFS) WriteFile(name string, data []byte, perm os.FileMode) error {
	return os.WriteFile(name, data, perm)
}
func (f *controllableTopologyFS) CreateTemp(dir, pattern string) (config.TemporaryFile, error) {
	return os.CreateTemp(dir, pattern)
}
func (f *controllableTopologyFS) Rename(oldpath, newpath string) error {
	f.mu.Lock()
	onRen := f.onRename
	failAll := f.failAllRenames
	failRen := f.failRename
	suffix := f.failTargetSuffix
	f.mu.Unlock()
	if onRen != nil {
		onRen(oldpath, newpath)
	}
	if failAll || (failRen && strings.HasSuffix(newpath, suffix)) {
		return errors.New("injected rename failure")
	}
	return os.Rename(oldpath, newpath)
}
func (f *controllableTopologyFS) Remove(name string) error { return os.Remove(name) }
func (f *controllableTopologyFS) Stat(name string) (os.FileInfo, error) {
	f.mu.Lock()
	onStat := f.onStat
	f.mu.Unlock()
	if onStat != nil {
		onStat(name)
	}
	return os.Stat(name)
}
func (f *controllableTopologyFS) MkdirAll(path string, perm os.FileMode) error {
	return os.MkdirAll(path, perm)
}

func waitForTopologyWriterBlocked(testName string, done <-chan struct{}) error {
	deadline := time.Now().Add(2 * time.Second)
	buf := make([]byte, 1<<18)
	for time.Now().Before(deadline) {
		select {
		case <-done:
			return errors.New("concurrent writer finished before snapshot released lock")
		default:
		}
		n := runtime.Stack(buf, true)
		if n == len(buf) {
			// Other parallel tests can fill the buffer before our writer's
			// stack appears. Reuse the larger buffer on subsequent samples.
			buf = make([]byte, 2*len(buf))
			continue
		}
		for g := range bytes.SplitSeq(buf[:n], []byte("\n\n")) {
			// Match this test's writer, not another test calling the same
			// method, and require the wait to be on the snapshot's RWMutex.
			if bytes.Contains(g, []byte("."+testName+".")) &&
				bytes.Contains(g, []byte(".RecordInfrastructureMapTopologyReadDay(")) &&
				bytes.Contains(g, []byte("[sync.RWMutex.Lock]")) {
				return nil
			}
		}
		// Avoid a tight loop of stop-the-world stack dumps while the
		// writer and other parallel tests are trying to make progress.
		time.Sleep(5 * time.Millisecond)
	}
	return errors.New("timed out waiting for concurrent topology writer to block on the lock")
}

func TestInfrastructureMapTopologyTallyRejectedByBrowserRecorder(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	persistence := config.NewConfigPersistence(dir)
	for _, activity := range []string{
		config.InfrastructureMapActivityTopologyRead,
		config.InfrastructureMapActivityTopologyCLI,
		config.InfrastructureMapActivityTopologyMCP,
		config.InfrastructureMapActivityTopologyAnonymized,
	} {
		if config.IsInfrastructureMapActivity(activity) {
			t.Fatalf("browser allowlist must reject server-side milestone %q", activity)
		}
		if err := persistence.RecordInfrastructureMapActivity(activity, time.Now().UTC()); err == nil {
			t.Fatalf("RecordInfrastructureMapActivity(%q) succeeded, want error", activity)
		}
	}
	if _, err := os.Stat(filepath.Join(dir, "infrastructure_map_activity_tally.json")); !os.IsNotExist(err) {
		t.Fatalf("rejected topology milestones wrote browser tally file: %v", err)
	}
	if _, err := os.Stat(filepath.Join(dir, "infrastructure_map_topology_tally.json")); !os.IsNotExist(err) {
		t.Fatalf("rejected topology milestones wrote topology tally file: %v", err)
	}
}

func TestInfrastructureMapTopologyTallyMissingReadOnlyAndRuntimeDeletionAcrossRestart(t *testing.T) {
	dir := t.TempDir()
	persistence := config.NewConfigPersistence(dir)
	day1 := time.Date(2026, 11, 28, 12, 0, 0, 0, time.UTC)
	day2 := time.Date(2026, 11, 29, 12, 0, 0, 0, time.UTC)
	day3 := time.Date(2026, 11, 30, 12, 0, 0, 0, time.UTC)

	// Uninitialized dir: both Load and Record fail without fabricating an empty file.
	if _, err := persistence.LoadInfrastructureMapTopologyTally(); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("Load on uninitialized dir err = %v, want os.ErrNotExist", err)
	}
	if err := persistence.RecordInfrastructureMapTopologyReadDay(day1, true, false, false); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("Record on uninitialized dir err = %v, want os.ErrNotExist", err)
	}
	if _, err := os.Stat(filepath.Join(dir, "infrastructure_map_topology_tally.json")); !os.IsNotExist(err) {
		t.Fatalf("Record on uninitialized dir must not create tally file: %v", err)
	}

	// Case 1: Snapshot-only detection of runtime deletion (NO topology read
	// before restart) MUST persist history_lost_day so restart stays unavailable!
	t.Run("snapshot-only deletion detection survives restart and backward clock", func(t *testing.T) {
		sDir := t.TempDir()
		p := config.NewConfigPersistence(sDir)
		if err := p.EnsureInfrastructureMapTopologyTally(day1); err != nil {
			t.Fatalf("Ensure: %v", err)
		}
		if err := p.RecordInfrastructureMapTopologyReadDay(day1, true, false, false); err != nil {
			t.Fatalf("record day1: %v", err)
		}
		if err := os.Remove(filepath.Join(sDir, "infrastructure_map_topology_tally.json")); err != nil {
			t.Fatalf("remove tally: %v", err)
		}
		// Heartbeat detects deletion without any intervening topology read.
		if _, avail, err := p.LoadInfrastructureMapTopologyTallySnapshot(day3, 30); !errors.Is(err, os.ErrNotExist) || avail {
			t.Fatalf("snapshot after runtime deletion: avail=%v err=%v", avail, err)
		}
		// Restart creates an empty tally via Ensure; next heartbeat MUST stay unavailable.
		restarted := config.NewConfigPersistence(sDir)
		if err := restarted.EnsureInfrastructureMapTopologyTally(day3); err != nil {
			t.Fatalf("Ensure after restart: %v", err)
		}
		if _, avail, err := restarted.LoadInfrastructureMapTopologyTallySnapshot(day3, 30); err != nil || avail {
			t.Fatalf("expected available=false after restart from snapshot-only deletion, got avail=%v err=%v", avail, err)
		}
		// Backward clock jump (one UTC day earlier than history_lost_day) MUST
		// NOT expose partial history as healthy!
		if _, avail, err := restarted.LoadInfrastructureMapTopologyTallySnapshot(day2, 30); err != nil || avail {
			t.Fatalf("expected available=false when clock moves backward past history_lost_day, got avail=%v err=%v", avail, err)
		}
		// Forward past 30-day window (day3 + 30d: window is day3+1..day3+30) -> available=true!
		dayAfterWindow := day3.AddDate(0, 0, 30)
		if _, avail, err := restarted.LoadInfrastructureMapTopologyTallySnapshot(dayAfterWindow, 30); err != nil || !avail {
			t.Fatalf("expected available=true once history_lost_day leaves 30d window, got avail=%v err=%v", avail, err)
		}
	})

	// Case 2: Continuous absence with repeated reads does NOT extend a single
	// loss watermark by another month, AND duplicate same-day polls during an
	// active loss window do not rewrite an identical sidecar.
	t.Run("repeated reads during one absence do not extend loss watermark and skip identical sidecar rewrites", func(t *testing.T) {
		rDir := t.TempDir()
		p := config.NewConfigPersistence(rDir)
		day0 := time.Date(2026, 11, 1, 12, 0, 0, 0, time.UTC)
		if err := p.EnsureInfrastructureMapTopologyTally(day0); err != nil {
			t.Fatalf("Ensure: %v", err)
		}
		if err := p.RecordInfrastructureMapTopologyReadDay(day0, true, false, false); err != nil {
			t.Fatalf("record day0: %v", err)
		}
		if err := os.Remove(filepath.Join(rDir, "infrastructure_map_topology_tally.json")); err != nil {
			t.Fatalf("remove tally on day0: %v", err)
		}
		// First read on day0 observes loss (history_lost_day = day0, tally_missing = true).
		if err := p.RecordInfrastructureMapTopologyReadDay(day0, false, true, false); !errors.Is(err, os.ErrNotExist) {
			t.Fatalf("day0 read after delete err = %v, want os.ErrNotExist", err)
		}
		// Read on day29 while tally is STILL absent records day29 in failed_days
		// WITHOUT extending history_lost_day to day29!
		day29 := day0.AddDate(0, 0, 29)
		if err := p.RecordInfrastructureMapTopologyReadDay(day29, true, false, true); !errors.Is(err, os.ErrNotExist) {
			t.Fatalf("day29 read while still absent err = %v, want os.ErrNotExist", err)
		}
		// Restart and reconcile on day30: window is [day1..day30], strictly after
		// day0, and day29's failed bits reconcile cleanly -> available=true on day30!
		day30 := day0.AddDate(0, 0, 30)
		restarted := config.NewConfigPersistence(rDir)
		if err := restarted.EnsureInfrastructureMapTopologyTally(day30); err != nil {
			t.Fatalf("Ensure on day30: %v", err)
		}
		if err := restarted.RecordInfrastructureMapTopologyReadDay(day30, false, false, false); err != nil {
			t.Fatalf("day30 reconciliation read: %v", err)
		}
		tally, avail, err := restarted.LoadInfrastructureMapTopologyTallySnapshot(day30, 30)
		if err != nil || !avail || tally == nil {
			t.Fatalf("expected available=true on day30 (single day0 loss not extended to day29): avail=%v err=%v", avail, err)
		}
		if got := len(tally.ActiveDaySetInWindow(config.InfrastructureMapActivityTopologyRead, day30, 30)); got != 2 {
			t.Fatalf("reconciled read days = %d, want 2 (day29 + day30)", got)
		}
		if got := len(tally.ActiveDaySetInWindow(config.InfrastructureMapActivityTopologyCLI, day30, 30)); got != 1 {
			t.Fatalf("reconciled cli days = %d, want 1 (day29)", got)
		}

		// Now verify a DISTINCT second deletion on day31 sets a new watermark,
		// AND duplicate same-day polls after restart skip rewriting the identical sidecar.
		day31 := day0.AddDate(0, 0, 31)
		if err := os.Remove(filepath.Join(rDir, "infrastructure_map_topology_tally.json")); err != nil {
			t.Fatalf("second deletion on day31: %v", err)
		}
		if err := restarted.RecordInfrastructureMapTopologyReadDay(day31, false, false, false); !errors.Is(err, os.ErrNotExist) {
			t.Fatalf("day31 read after second delete err = %v, want os.ErrNotExist", err)
		}
		restarted2 := config.NewConfigPersistence(rDir)
		if err := restarted2.EnsureInfrastructureMapTopologyTally(day31); err != nil {
			t.Fatalf("Ensure after second delete: %v", err)
		}
		// First read reconciles failed_days[day31] and keeps only history_lost_day=day31.
		if err := restarted2.RecordInfrastructureMapTopologyReadDay(day31, false, false, false); err != nil {
			t.Fatalf("first post-restart read day31: %v", err)
		}
		if _, avail, _ := restarted2.LoadInfrastructureMapTopologyTallySnapshot(day31, 30); avail {
			t.Fatalf("expected available=false due to distinct second loss on day31")
		}
		// Duplicate same-day polls MUST NOT rewrite the identical sidecar!
		sidecarRenames := 0
		restarted2.SetFileSystem(&controllableTopologyFS{
			onRename: func(_, newpath string) {
				if strings.HasSuffix(newpath, "infrastructure_map_topology_tally.degraded.json") {
					sidecarRenames++
				}
			},
		})
		for i := 0; i < 3; i++ {
			if err := restarted2.RecordInfrastructureMapTopologyReadDay(day31, false, false, false); err != nil {
				t.Fatalf("duplicate poll %d: %v", i, err)
			}
		}
		if sidecarRenames != 0 {
			t.Fatalf("duplicate same-day polls rewrote identical sidecar %d times, want 0", sidecarRenames)
		}
	})

	// Read-only / failing-commit directory cannot initialize and stays missing.
	roDir := t.TempDir()
	roPersistence := config.NewConfigPersistence(roDir)
	roPersistence.SetFileSystem(&controllableTopologyFS{
		failTargetSuffix: "infrastructure_map_topology_tally.json",
		failRename:       true,
	})
	if err := roPersistence.EnsureInfrastructureMapTopologyTally(day1); err == nil {
		t.Fatalf("Ensure on failing FS succeeded, want error")
	}
	if _, err := roPersistence.LoadInfrastructureMapTopologyTally(); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("Load on uninitialized failing FS err = %v, want os.ErrNotExist", err)
	}
}

func TestInfrastructureMapTopologyTallyCleansExpiredOnlySidecar(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	now := time.Date(2026, 11, 30, 12, 0, 0, 0, time.UTC)
	p := config.NewConfigPersistence(dir)
	if err := p.EnsureInfrastructureMapTopologyTally(now); err != nil {
		t.Fatalf("Ensure: %v", err)
	}
	degradedPath := filepath.Join(dir, "infrastructure_map_topology_tally.degraded.json")
	if err := os.WriteFile(degradedPath, []byte(`{"version":1,"failed_days":{"2026-10-01":3}}`), 0o600); err != nil {
		t.Fatalf("seed expired sidecar: %v", err)
	}
	if err := p.RecordInfrastructureMapTopologyReadDay(now, false, false, false); err != nil {
		t.Fatalf("record today: %v", err)
	}
	if _, err := os.Stat(degradedPath); !os.IsNotExist(err) {
		t.Fatalf("expected expired-only sidecar removed on healthy write, stat err = %v", err)
	}
}

func TestInfrastructureMapTopologyTallyIdempotentAndDayRoundedLastSaved(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	persistence := config.NewConfigPersistence(dir)
	day1 := time.Date(2026, 11, 29, 10, 34, 56, 0, time.UTC)
	day2 := time.Date(2026, 11, 30, 14, 15, 22, 0, time.UTC)
	if err := persistence.EnsureInfrastructureMapTopologyTally(day1); err != nil {
		t.Fatalf("Ensure: %v", err)
	}

	if err := persistence.RecordInfrastructureMapTopologyReadDay(day1, true, false, false); err != nil {
		t.Fatalf("day1 cli read 1: %v", err)
	}
	if err := persistence.RecordInfrastructureMapTopologyReadDay(day1.Add(time.Minute), true, false, false); err != nil {
		t.Fatalf("day1 cli read 2: %v", err)
	}
	if err := persistence.RecordInfrastructureMapTopologyReadDay(day1.Add(2*time.Minute), false, true, true); err != nil {
		t.Fatalf("day1 mcp anonymized read: %v", err)
	}
	if err := persistence.RecordInfrastructureMapTopologyReadDay(day2, false, false, false); err != nil {
		t.Fatalf("day2 direct api read: %v", err)
	}

	reloaded := config.NewConfigPersistence(dir)
	tally, err := reloaded.LoadInfrastructureMapTopologyTally()
	if err != nil {
		t.Fatalf("LoadInfrastructureMapTopologyTally = %v", err)
	}
	wantLastSaved := time.Date(2026, 11, 30, 0, 0, 0, 0, time.UTC)
	if !tally.LastSaved.Equal(wantLastSaved) {
		t.Fatalf("LastSaved = %v, want day-rounded %v", tally.LastSaved, wantLastSaved)
	}
	if got := len(tally.ActiveDaySetInWindow(config.InfrastructureMapActivityTopologyRead, day2, 30)); got != 2 {
		t.Fatalf("read days = %d, want 2", got)
	}
	if got := len(tally.ActiveDaySetInWindow(config.InfrastructureMapActivityTopologyCLI, day2, 30)); got != 1 {
		t.Fatalf("cli days = %d, want 1", got)
	}
	if got := len(tally.ActiveDaySetInWindow(config.InfrastructureMapActivityTopologyMCP, day2, 30)); got != 1 {
		t.Fatalf("mcp days = %d, want 1", got)
	}
	if got := len(tally.ActiveDaySetInWindow(config.InfrastructureMapActivityTopologyAnonymized, day2, 30)); got != 1 {
		t.Fatalf("anonymized days = %d, want 1", got)
	}
}

func TestInfrastructureMapTopologyTallyWindowExcludesOldFutureAndMalformedKeys(t *testing.T) {
	t.Parallel()
	now := time.Date(2026, 11, 30, 12, 0, 0, 0, time.UTC)
	data := &config.InfrastructureMapTopologyTallyData{
		Version: 1,
		Daily: map[string]map[string]int{
			config.InfrastructureMapActivityTopologyRead: {
				"2026-10-31":       1,
				"2026-11-01":       1,
				"2026-11-30":       1,
				"2026-12-01":       1,
				"2026-11-99":       1,
				"2026-11-15-extra": 1,
				"2026-11-10":       0,
			},
		},
	}
	days := data.ActiveDaySetInWindow(config.InfrastructureMapActivityTopologyRead, now, 30)
	if len(days) != 2 {
		t.Fatalf("active days = %v (len %d), want 2 (2026-11-01 and 2026-11-30)", days, len(days))
	}
	if _, ok := days["2026-11-01"]; !ok {
		t.Fatalf("missing 2026-11-01 in %v", days)
	}
	if _, ok := days["2026-11-30"]; !ok {
		t.Fatalf("missing 2026-11-30 in %v", days)
	}
}

func TestInfrastructureMapTopologyTallySurvivesV24BrowserWriteRollback(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	persistence := config.NewConfigPersistence(dir)
	day1 := time.Date(2026, 11, 29, 12, 0, 0, 0, time.UTC)
	day2 := time.Date(2026, 11, 30, 12, 0, 0, 0, time.UTC)
	if err := persistence.EnsureInfrastructureMapTopologyTally(day1); err != nil {
		t.Fatalf("Ensure: %v", err)
	}
	if err := persistence.RecordInfrastructureMapTopologyReadDay(day1, true, false, true); err != nil {
		t.Fatalf("record v26 topology read: %v", err)
	}
	if err := persistence.RecordInfrastructureMapActivity(config.InfrastructureMapActivityOpen, day2); err != nil {
		t.Fatalf("record v24 browser open: %v", err)
	}

	reloaded := config.NewConfigPersistence(dir)
	topoTally, err := reloaded.LoadInfrastructureMapTopologyTally()
	if err != nil {
		t.Fatalf("reload v26 topology tally: %v", err)
	}
	if got := len(topoTally.ActiveDaySetInWindow(config.InfrastructureMapActivityTopologyRead, day2, 30)); got != 1 {
		t.Fatalf("topology read days after v24 browser write = %d, want 1", got)
	}
	if got := len(topoTally.ActiveDaySetInWindow(config.InfrastructureMapActivityTopologyCLI, day2, 30)); got != 1 {
		t.Fatalf("topology cli days after v24 browser write = %d, want 1", got)
	}
	if got := len(topoTally.ActiveDaySetInWindow(config.InfrastructureMapActivityTopologyAnonymized, day2, 30)); got != 1 {
		t.Fatalf("topology anon days after v24 browser write = %d, want 1", got)
	}
}

func TestInfrastructureMapTopologyTallyPreservesInvalidAndDuplicateKeyFiles(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	persistence := config.NewConfigPersistence(dir)
	day1 := time.Date(2026, 11, 29, 10, 0, 0, 0, time.UTC)
	day2 := time.Date(2026, 11, 30, 10, 0, 0, 0, time.UTC)
	if err := persistence.EnsureInfrastructureMapTopologyTally(day1); err != nil {
		t.Fatalf("Ensure: %v", err)
	}
	if err := persistence.RecordInfrastructureMapTopologyReadDay(day1, true, false, false); err != nil {
		t.Fatalf("record day1: %v", err)
	}
	path := filepath.Join(dir, "infrastructure_map_topology_tally.json")
	backupBytes, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("read backup: %v", err)
	}

	for _, tc := range []struct {
		name    string
		payload []byte
	}{
		{name: "corrupt JSON", payload: []byte("{corrupt-json")},
		{name: "zero-byte file", payload: []byte{}},
		{name: "JSON null", payload: []byte("null")},
		{name: "JSON array", payload: []byte("[]")},
		{name: "unsupported version", payload: []byte(`{"version":99,"daily":{}}`)},
		{name: "null daily", payload: []byte(`{"version":1,"daily":null}`)},
		{name: "null activity map", payload: []byte(`{"version":1,"daily":{"topology_read":null}}`)},
		{name: "invalid day key", payload: []byte(`{"version":1,"daily":{"topology_read":{"bad-date":1}}}`)},
		{name: "unknown activity", payload: []byte(`{"version":1,"daily":{"unknown_key":{"2026-11-30":1}}}`)},
		{name: "non-positive count", payload: []byte(`{"version":1,"daily":{"topology_read":{"2026-11-30":0}}}`)},
		{name: "unexpected top-level field", payload: []byte(`{"version":1,"extra":true,"daily":{}}`)},
		{name: "duplicate top-level daily", payload: []byte(`{"version":1,"daily":null,"daily":{}}`)},
		{name: "duplicate activity key", payload: []byte(`{"version":1,"daily":{"topology_read":null,"topology_read":{}}}`)},
		{name: "duplicate day key", payload: []byte(`{"version":1,"daily":{"topology_read":{"2026-11-30":1,"2026-11-30":2}}}`)},
		{name: "trailing tokens", payload: []byte(`{"version":1,"daily":{}} {}`)},
	} {
		t.Run("tally/"+tc.name, func(t *testing.T) {
			if err := os.WriteFile(path, tc.payload, 0o600); err != nil {
				t.Fatalf("write %s: %v", tc.name, err)
			}
			if _, err := persistence.LoadInfrastructureMapTopologyTally(); err == nil {
				t.Fatalf("%s: expected load error", tc.name)
			}
			if err := persistence.RecordInfrastructureMapTopologyReadDay(day2, false, true, true); err == nil {
				t.Fatalf("%s: expected write error", tc.name)
			}
			if !persistence.TopologyTallyDegradedInWindow(day2, 30) {
				t.Fatalf("%s: expected degraded state after failed write", tc.name)
			}
			after, readErr := os.ReadFile(path)
			if readErr != nil {
				t.Fatalf("%s: reread preserved file failed: %v", tc.name, readErr)
			}
			if string(after) != string(tc.payload) {
				t.Fatalf("%s: file was overwritten: got %q, want %q", tc.name, string(after), string(tc.payload))
			}
		})
	}

	if err := os.WriteFile(path, backupBytes, 0o600); err != nil {
		t.Fatalf("restore backup: %v", err)
	}
	degradedPath := filepath.Join(dir, "infrastructure_map_topology_tally.degraded.json")
	for _, tc := range []struct {
		name    string
		payload []byte
	}{
		{name: "duplicate failed_days", payload: []byte(`{"version":1,"failed_days":{"2026-11-29":1},"failed_days":{}}`)},
		{name: "duplicate day key with two valid masks", payload: []byte(`{"version":1,"failed_days":{"2026-11-29":1,"2026-11-29":2}}`)},
		{name: "duplicate history_lost_day", payload: []byte(`{"version":1,"failed_days":{},"history_lost_day":"2026-11-29","history_lost_day":"2026-11-30"}`)},
		{name: "null failed_days", payload: []byte(`{"version":1,"failed_days":null}`)},
	} {
		t.Run("degraded/"+tc.name, func(t *testing.T) {
			if err := os.WriteFile(degradedPath, tc.payload, 0o600); err != nil {
				t.Fatalf("write degraded %s: %v", tc.name, err)
			}
			p := config.NewConfigPersistence(dir)
			if !p.TopologyTallyDegradedInWindow(day2, 30) {
				t.Fatalf("%s: corrupt degraded sidecar must fail closed", tc.name)
			}
			if _, avail, _ := p.LoadInfrastructureMapTopologyTallySnapshot(day2, 30); avail {
				t.Fatalf("%s: snapshot must report available=false when degraded sidecar is invalid", tc.name)
			}
			_ = p.RecordInfrastructureMapTopologyReadDay(day2, false, false, false)
			after, readErr := os.ReadFile(degradedPath)
			if readErr != nil {
				t.Fatalf("%s: reread degraded sidecar failed: %v", tc.name, readErr)
			}
			if string(after) != string(tc.payload) {
				t.Fatalf("%s: corrupt degraded sidecar was overwritten: got %q, want %q", tc.name, string(after), string(tc.payload))
			}
		})
	}
}

func TestInfrastructureMapTopologyTallyNextDayRecoveryAndRestart(t *testing.T) {
	t.Parallel()
	monday := time.Date(2026, 11, 29, 12, 0, 0, 0, time.UTC)
	tuesday := time.Date(2026, 11, 30, 12, 0, 0, 0, time.UTC)

	t.Run("both tally and sidecar fail Monday then Tuesday recovers before restart", func(t *testing.T) {
		dir := t.TempDir()
		p1 := config.NewConfigPersistence(dir)
		if err := p1.EnsureInfrastructureMapTopologyTally(monday); err != nil {
			t.Fatalf("Ensure: %v", err)
		}
		fs := &controllableTopologyFS{failAllRenames: true}
		p1.SetFileSystem(fs)

		if err := p1.RecordInfrastructureMapTopologyReadDay(monday, true, false, true); err == nil {
			t.Fatalf("expected Monday write failure")
		}
		if _, avail, _ := p1.LoadInfrastructureMapTopologyTallySnapshot(monday, 30); avail {
			t.Fatalf("expected available=false while Monday failed")
		}

		p1.WaitTopologyUncertaintyWrites()
		fs.setFailAllRenames(false)
		if err := p1.RecordInfrastructureMapTopologyReadDay(tuesday, false, false, false); err != nil {
			t.Fatalf("Tuesday recovery read: %v", err)
		}

		p2 := config.NewConfigPersistence(dir)
		tally, avail, err := p2.LoadInfrastructureMapTopologyTallySnapshot(tuesday, 30)
		if err != nil || !avail || tally == nil {
			t.Fatalf("post-restart snapshot: avail=%v err=%v", avail, err)
		}
		if got := len(tally.ActiveDaySetInWindow(config.InfrastructureMapActivityTopologyRead, tuesday, 30)); got != 2 {
			t.Fatalf("post-restart read days = %d, want 2 (Monday + Tuesday)", got)
		}
		if got := len(tally.ActiveDaySetInWindow(config.InfrastructureMapActivityTopologyCLI, tuesday, 30)); got != 1 {
			t.Fatalf("post-restart CLI days = %d, want 1 (reconciled Monday)", got)
		}
		if got := len(tally.ActiveDaySetInWindow(config.InfrastructureMapActivityTopologyAnonymized, tuesday, 30)); got != 1 {
			t.Fatalf("post-restart anon days = %d, want 1 (reconciled Monday)", got)
		}
	})

	t.Run("tally fails Monday while sidecar succeeds then restart and Tuesday reconciles", func(t *testing.T) {
		dir := t.TempDir()
		p1 := config.NewConfigPersistence(dir)
		if err := p1.EnsureInfrastructureMapTopologyTally(monday); err != nil {
			t.Fatalf("Ensure: %v", err)
		}
		p1.SetFileSystem(&controllableTopologyFS{
			failTargetSuffix: "infrastructure_map_topology_tally.json",
			failRename:       true,
		})
		if err := p1.RecordInfrastructureMapTopologyReadDay(monday, false, true, true); err == nil {
			t.Fatalf("expected Monday tally rename failure")
		}

		p2 := config.NewConfigPersistence(dir)
		if _, avail, _ := p2.LoadInfrastructureMapTopologyTallySnapshot(tuesday, 30); avail {
			t.Fatalf("expected available=false across restart before Tuesday reconciliation")
		}

		if err := p2.RecordInfrastructureMapTopologyReadDay(tuesday, true, false, false); err != nil {
			t.Fatalf("Tuesday reconciliation write: %v", err)
		}
		if _, err := os.Stat(filepath.Join(dir, "infrastructure_map_topology_tally.degraded.json")); !os.IsNotExist(err) {
			t.Fatalf("expected degraded sidecar removed after full reconciliation, stat err = %v", err)
		}

		p3 := config.NewConfigPersistence(dir)
		tally, avail, err := p3.LoadInfrastructureMapTopologyTallySnapshot(tuesday, 30)
		if err != nil || !avail || tally == nil {
			t.Fatalf("post-second-restart snapshot: avail=%v err=%v", avail, err)
		}
		if got := len(tally.ActiveDaySetInWindow(config.InfrastructureMapActivityTopologyRead, tuesday, 30)); got != 2 {
			t.Fatalf("read days = %d, want 2", got)
		}
		if got := len(tally.ActiveDaySetInWindow(config.InfrastructureMapActivityTopologyCLI, tuesday, 30)); got != 1 {
			t.Fatalf("cli days = %d, want 1", got)
		}
		if got := len(tally.ActiveDaySetInWindow(config.InfrastructureMapActivityTopologyMCP, tuesday, 30)); got != 1 {
			t.Fatalf("mcp days = %d, want 1", got)
		}
		if got := len(tally.ActiveDaySetInWindow(config.InfrastructureMapActivityTopologyAnonymized, tuesday, 30)); got != 1 {
			t.Fatalf("anon days = %d, want 1", got)
		}
	})
}

func TestInfrastructureMapTopologyTallySnapshotSingleCriticalSection(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	day1 := time.Date(2026, 11, 29, 23, 59, 0, 0, time.UTC)
	day2 := time.Date(2026, 11, 30, 0, 1, 0, 0, time.UTC)

	p := config.NewConfigPersistence(dir)
	if err := p.EnsureInfrastructureMapTopologyTally(day1); err != nil {
		t.Fatalf("Ensure: %v", err)
	}
	if err := p.RecordInfrastructureMapTopologyReadDay(day1, true, false, false); err != nil {
		t.Fatalf("seed day1: %v", err)
	}

	writerDone := make(chan struct{})
	var writerErr, overlapErr error
	sawDegradedRead := false

	fs := &controllableTopologyFS{}
	triggerConcurrentWriter := func(name string) {
		if strings.HasSuffix(name, "infrastructure_map_topology_tally.degraded.json") && !sawDegradedRead {
			sawDegradedRead = true
			go func() {
				writerErr = p.RecordInfrastructureMapTopologyReadDay(day2, false, true, false)
				close(writerDone)
			}()
			overlapErr = waitForTopologyWriterBlocked(t.Name(), writerDone)
		}
	}
	fs.onStat = triggerConcurrentWriter
	fs.onReadFile = func(name string) {
		triggerConcurrentWriter(name)
		if strings.HasSuffix(name, "infrastructure_map_topology_tally.json") && sawDegradedRead && overlapErr == nil {
			select {
			case <-writerDone:
				overlapErr = fmt.Errorf("concurrent writer finished between degraded check and tally read (err=%v)", writerErr)
			default:
			}
		}
	}
	p.SetFileSystem(fs)

	tally, avail, err := p.LoadInfrastructureMapTopologyTallySnapshot(day2, 30)
	// Report callback failures only after the snapshot releases its lock so
	// the writer can finish even when an assertion fails.
	if !sawDegradedRead {
		t.Fatal("snapshot did not reach the degraded-state check")
	}
	select {
	case <-writerDone:
	case <-time.After(2 * time.Second):
		t.Fatal("concurrent writer did not finish after snapshot returned")
	}
	if overlapErr != nil {
		t.Fatal(overlapErr)
	}
	if err != nil || !avail || tally == nil {
		t.Fatalf("snapshot: avail=%v err=%v", avail, err)
	}
	if got := len(tally.ActiveDaySetInWindow(config.InfrastructureMapActivityTopologyRead, day2, 30)); got != 1 {
		t.Fatalf("snapshot read days = %d, want 1 (pre-writer consistent view)", got)
	}

	if writerErr != nil {
		t.Fatalf("concurrent writer failed after lock release: %v", writerErr)
	}

	fs.onStat = nil
	fs.onReadFile = nil
	tallyAfter, availAfter, err := p.LoadInfrastructureMapTopologyTallySnapshot(day2, 30)
	if err != nil || !availAfter || tallyAfter == nil {
		t.Fatalf("post-writer snapshot: avail=%v err=%v", availAfter, err)
	}
	if got := len(tallyAfter.ActiveDaySetInWindow(config.InfrastructureMapActivityTopologyRead, day2, 30)); got != 2 {
		t.Fatalf("post-writer read days = %d, want 2", got)
	}
	if got := len(tallyAfter.ActiveDaySetInWindow(config.InfrastructureMapActivityTopologyMCP, day2, 30)); got != 1 {
		t.Fatalf("post-writer mcp days = %d, want 1", got)
	}
}

// Medium #1 regression: continuous absence lasting past the 31-day retention
// cutoff must NOT install a second 30-day suppression window. A snapshot poll
// on day 32 followed by restart on day 33 must immediately yield available=true.
func TestInfrastructureMapTopologyTallyContinuousAbsencePastRetentionDoesNotRestartWindow(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	day0 := time.Date(2026, 6, 1, 12, 0, 0, 0, time.UTC)
	day32 := day0.AddDate(0, 0, 32)
	day33 := day0.AddDate(0, 0, 33)

	p := config.NewConfigPersistence(dir)
	if err := p.EnsureInfrastructureMapTopologyTally(day0); err != nil {
		t.Fatalf("ensure day0: %v", err)
	}
	if err := p.RecordInfrastructureMapTopologyReadDay(day0, true, false, false); err != nil {
		t.Fatalf("record day0: %v", err)
	}

	// Delete tally on day 0 and observe via snapshot.
	tallyPath := filepath.Join(dir, "infrastructure_map_topology_tally.json")
	if err := os.Remove(tallyPath); err != nil {
		t.Fatalf("remove tally day0: %v", err)
	}
	if _, avail, err := p.LoadInfrastructureMapTopologyTallySnapshot(day0, 30); err == nil || avail {
		t.Fatalf("day0 missing snapshot: avail=%v err=%v", avail, err)
	}

	// Tally stays continuously missing through day 32; snapshot poll on day 32
	// observes ENOENT twice (must not install day 32 as a fresh history_lost_day).
	if _, avail, err := p.LoadInfrastructureMapTopologyTallySnapshot(day32, 30); err == nil || avail {
		t.Fatalf("day32 missing snapshot #1: avail=%v err=%v", avail, err)
	}
	if _, avail, err := p.LoadInfrastructureMapTopologyTallySnapshot(day32, 30); err == nil || avail {
		t.Fatalf("day32 missing snapshot #2: avail=%v err=%v", avail, err)
	}

	// Restart on day 33: EnsureInfrastructureMapTopologyTally creates a fresh
	// empty tally and clears tally_missing; day 33 snapshot must immediately be
	// available=true (no second 30-day suppression window).
	restarted := config.NewConfigPersistence(dir)
	if err := restarted.EnsureInfrastructureMapTopologyTally(day33); err != nil {
		t.Fatalf("ensure day33 restart: %v", err)
	}
	if _, avail, err := restarted.LoadInfrastructureMapTopologyTallySnapshot(day33, 30); err != nil || !avail {
		t.Fatalf("day33 post-restart snapshot: avail=%v err=%v, want available=true", avail, err)
	}

	// Medium #2: moving the clock back to day 29 (window [day0..day29], which
	// includes the lost day 0) must still report available=false because the
	// sidecar preserved pruned_before across day-32 cleanup and transferred it
	// into the recreated tally on restart.
	day29 := day0.AddDate(0, 0, 29)
	if _, avail, err := restarted.LoadInfrastructureMapTopologyTallySnapshot(day29, 30); err != nil || avail {
		t.Fatalf("day29 backward-clock snapshot after day33 restart: avail=%v err=%v, want available=false", avail, err)
	}
}

// Medium #2 regression: snapshot-only lifecycle without any topology requests:
// delete(day0) -> snapshot -> restore(day2) -> snapshot -> second delete(day5)
// -> snapshot -> restart(day5) -> day32 must stay available=false and day35
// must become available=true.
func TestInfrastructureMapTopologyTallySnapshotOnlyDistinctDeletions(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	day0 := time.Date(2026, 6, 1, 12, 0, 0, 0, time.UTC)
	day2 := day0.AddDate(0, 0, 2)
	day5 := day0.AddDate(0, 0, 5)
	day32 := day0.AddDate(0, 0, 32)
	day35 := day0.AddDate(0, 0, 35)

	p := config.NewConfigPersistence(dir)
	if err := p.EnsureInfrastructureMapTopologyTally(day0); err != nil {
		t.Fatalf("ensure day0: %v", err)
	}
	tallyPath := filepath.Join(dir, "infrastructure_map_topology_tally.json")
	savedBytes, err := os.ReadFile(tallyPath)
	if err != nil {
		t.Fatalf("read initial tally: %v", err)
	}

	// 1. Delete on day 0 -> snapshot observes ENOENT.
	if err := os.Remove(tallyPath); err != nil {
		t.Fatalf("remove day0: %v", err)
	}
	if _, avail, err := p.LoadInfrastructureMapTopologyTallySnapshot(day0, 30); err == nil || avail {
		t.Fatalf("day0 snapshot: avail=%v err=%v", avail, err)
	}

	// 2. Restore on day 2 -> snapshot validates restored tally and clears tally_missing
	//    while retaining history_lost_day=day0 (so day 2 stays unavailable).
	if err := os.WriteFile(tallyPath, savedBytes, 0o600); err != nil {
		t.Fatalf("restore day2: %v", err)
	}
	if _, avail, err := p.LoadInfrastructureMapTopologyTallySnapshot(day2, 30); err != nil || avail {
		t.Fatalf("day2 restored snapshot: avail=%v err=%v, want available=false, nil", avail, err)
	}

	// 3. Second deletion on day 5 -> snapshot observes a distinct deletion and
	//    advances history_lost_day to day 5.
	if err := os.Remove(tallyPath); err != nil {
		t.Fatalf("remove day5: %v", err)
	}
	if _, avail, err := p.LoadInfrastructureMapTopologyTallySnapshot(day5, 30); err == nil || avail {
		t.Fatalf("day5 second-delete snapshot: avail=%v err=%v", avail, err)
	}

	// 4. Restart on day 5 with zero topology requests.
	restarted := config.NewConfigPersistence(dir)
	if err := restarted.EnsureInfrastructureMapTopologyTally(day5); err != nil {
		t.Fatalf("ensure day5 restart: %v", err)
	}

	// Day 32 window is [day3..day32], which includes day 5 -> MUST be unavailable!
	if _, avail, err := restarted.LoadInfrastructureMapTopologyTallySnapshot(day32, 30); err != nil || avail {
		t.Fatalf("day32 snapshot after day5 second deletion: avail=%v err=%v, want available=false", avail, err)
	}
	// Day 35 window is [day6..day35], which excludes day 5 -> available=true!
	if _, avail, err := restarted.LoadInfrastructureMapTopologyTallySnapshot(day35, 30); err != nil || !avail {
		t.Fatalf("day35 snapshot after day5 second deletion: avail=%v err=%v, want available=true", avail, err)
	}
}

// Medium #3 regression: after a day-32 pruning write discards day-0 entries and
// cleans up any expired sidecar, restarting and jumping the clock backward to
// day 1 (or day 29) must still report available=false because the requested
// window predates retained coverage.
func TestInfrastructureMapTopologyTallyBackwardClockAfterPruningWriteAndRestart(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	day0 := time.Date(2026, 6, 1, 12, 0, 0, 0, time.UTC)
	day1 := day0.AddDate(0, 0, 1)
	day29 := day0.AddDate(0, 0, 29)
	day30 := day0.AddDate(0, 0, 30)
	day32 := day0.AddDate(0, 0, 32)

	p := config.NewConfigPersistence(dir)
	if err := p.EnsureInfrastructureMapTopologyTally(day0); err != nil {
		t.Fatalf("ensure day0: %v", err)
	}
	if err := p.RecordInfrastructureMapTopologyReadDay(day0, true, false, true); err != nil {
		t.Fatalf("record day0: %v", err)
	}

	// Day 32 write prunes day 0 (cutoff = day 1) and records pruned_before = day 1.
	if err := p.RecordInfrastructureMapTopologyReadDay(day32, false, true, false); err != nil {
		t.Fatalf("record day32: %v", err)
	}

	// Restart and move the system clock backward.
	restarted := config.NewConfigPersistence(dir)
	if err := restarted.EnsureInfrastructureMapTopologyTally(day32); err != nil {
		t.Fatalf("ensure day32 restart: %v", err)
	}

	// Clock returns to day 1 -> window predates pruned_before (day 1) -> unavailable.
	if _, avail, err := restarted.LoadInfrastructureMapTopologyTallySnapshot(day1, 30); err != nil || avail {
		t.Fatalf("day1 backward-clock snapshot after day32 prune: avail=%v err=%v, want available=false", avail, err)
	}
	// Clock returns to day 29 -> window [day0..day29] includes pruned day 0 -> unavailable.
	if _, avail, err := restarted.LoadInfrastructureMapTopologyTallySnapshot(day29, 30); err != nil || avail {
		t.Fatalf("day29 backward-clock snapshot after day32 prune: avail=%v err=%v, want available=false", avail, err)
	}
	// Even if a write happens while the clock is back at day 1, pruned_before stays monotonic.
	if err := restarted.RecordInfrastructureMapTopologyReadDay(day1, true, false, false); err != nil {
		t.Fatalf("record while clock rolled back to day1: %v", err)
	}
	if _, avail, err := restarted.LoadInfrastructureMapTopologyTallySnapshot(day1, 30); err != nil || avail {
		t.Fatalf("day1 snapshot after backward-clock write: avail=%v err=%v, want available=false", avail, err)
	}

	// Clock at day 30 -> window [day1..day30] starts at pruned_before (day 1) -> available.
	if _, avail, err := restarted.LoadInfrastructureMapTopologyTallySnapshot(day30, 30); err != nil || !avail {
		t.Fatalf("day30 snapshot at retained boundary: avail=%v err=%v, want available=true", avail, err)
	}
}

// Medium #3 regressions: validated reappearance must not be lost either when
// a second deletion occurs between RLock and Lock recheck OR when clearing
// tally_missing on disk fails temporarily before the second deletion.
func TestInfrastructureMapTopologyTallyValidatedReappearanceSurvivesRecheckRaceAndFailedSidecarClear(t *testing.T) {
	t.Parallel()
	day0 := time.Date(2026, 6, 1, 12, 0, 0, 0, time.UTC)
	day2 := day0.AddDate(0, 0, 2)
	day5 := day0.AddDate(0, 0, 5)
	day32 := day0.AddDate(0, 0, 32)
	day35 := day0.AddDate(0, 0, 35)

	t.Run("second deletion between RLock valid read and Lock recheck", func(t *testing.T) {
		dir := t.TempDir()
		p := config.NewConfigPersistence(dir)
		if err := p.EnsureInfrastructureMapTopologyTally(day0); err != nil {
			t.Fatalf("ensure day0: %v", err)
		}
		tallyPath := filepath.Join(dir, "infrastructure_map_topology_tally.json")
		savedBytes, err := os.ReadFile(tallyPath)
		if err != nil {
			t.Fatalf("read initial tally: %v", err)
		}

		// Day 0 deletion observed -> history_lost_day=day0, tally_missing=true.
		if err := os.Remove(tallyPath); err != nil {
			t.Fatalf("remove day0: %v", err)
		}
		if _, avail, err := p.LoadInfrastructureMapTopologyTallySnapshot(day0, 30); err == nil || avail {
			t.Fatalf("day0 snapshot: avail=%v err=%v", avail, err)
		}

		// Restore on day 5, then inject a hook that removes the tally right
		// after the first RLock read succeeds so Lock recheck sees ENOENT.
		if err := os.WriteFile(tallyPath, savedBytes, 0o600); err != nil {
			t.Fatalf("restore day5: %v", err)
		}
		removedOnce := false
		fs := &controllableTopologyFS{}
		fs.onReadFile = func(name string) {
			if strings.HasSuffix(name, "infrastructure_map_topology_tally.json") && !removedOnce {
				// Only remove on the second call? No: onReadFile runs BEFORE os.ReadFile,
				// so remove on the second read (the Lock recheck)!
			}
		}
		readCount := 0
		fs.onReadFile = func(name string) {
			if strings.HasSuffix(name, "infrastructure_map_topology_tally.json") {
				readCount++
				if readCount == 2 && !removedOnce {
					removedOnce = true
					_ = os.Remove(tallyPath)
				}
			}
		}
		p.SetFileSystem(fs)

		if _, avail, err := p.LoadInfrastructureMapTopologyTallySnapshot(day5, 30); err == nil || avail {
			t.Fatalf("day5 raced snapshot: avail=%v err=%v, want ENOENT + unavailable", avail, err)
		}

		// Restart on day 5: day 5 must have replaced day 0 as history_lost_day!
		restarted := config.NewConfigPersistence(dir)
		if err := restarted.EnsureInfrastructureMapTopologyTally(day5); err != nil {
			t.Fatalf("ensure day5 restart: %v", err)
		}
		if _, avail, err := restarted.LoadInfrastructureMapTopologyTallySnapshot(day32, 30); err != nil || avail {
			t.Fatalf("day32 after raced day5 deletion: avail=%v err=%v, want available=false", avail, err)
		}
		if _, avail, err := restarted.LoadInfrastructureMapTopologyTallySnapshot(day35, 30); err != nil || !avail {
			t.Fatalf("day35 after raced day5 deletion: avail=%v err=%v, want available=true", avail, err)
		}
	})

	t.Run("failed sidecar clear on reappearance followed by second deletion", func(t *testing.T) {
		dir := t.TempDir()
		p := config.NewConfigPersistence(dir)
		if err := p.EnsureInfrastructureMapTopologyTally(day0); err != nil {
			t.Fatalf("ensure day0: %v", err)
		}
		tallyPath := filepath.Join(dir, "infrastructure_map_topology_tally.json")
		savedBytes, err := os.ReadFile(tallyPath)
		if err != nil {
			t.Fatalf("read initial tally: %v", err)
		}

		// Day 0 deletion observed.
		if err := os.Remove(tallyPath); err != nil {
			t.Fatalf("remove day0: %v", err)
		}
		if _, avail, err := p.LoadInfrastructureMapTopologyTallySnapshot(day0, 30); err == nil || avail {
			t.Fatalf("day0 snapshot: avail=%v err=%v", avail, err)
		}

		// Restore on day 2 while sidecar rename fails (leaving stale tally_missing=true on disk).
		if err := os.WriteFile(tallyPath, savedBytes, 0o600); err != nil {
			t.Fatalf("restore day2: %v", err)
		}
		fs := &controllableTopologyFS{failAllRenames: true}
		p.SetFileSystem(fs)
		if _, avail, err := p.LoadInfrastructureMapTopologyTallySnapshot(day2, 30); err != nil || avail {
			t.Fatalf("day2 restored snapshot: avail=%v err=%v", avail, err)
		}

		// Storage recovers; second deletion occurs on day 5.
		fs.setFailAllRenames(false)
		if err := os.Remove(tallyPath); err != nil {
			t.Fatalf("remove day5: %v", err)
		}
		if _, avail, err := p.LoadInfrastructureMapTopologyTallySnapshot(day5, 30); err == nil || avail {
			t.Fatalf("day5 second deletion snapshot: avail=%v err=%v", avail, err)
		}

		// Restart on day 5: day 5 must be tracked as the new history_lost_day!
		restarted := config.NewConfigPersistence(dir)
		if err := restarted.EnsureInfrastructureMapTopologyTally(day5); err != nil {
			t.Fatalf("ensure day5 restart: %v", err)
		}
		if _, avail, err := restarted.LoadInfrastructureMapTopologyTallySnapshot(day32, 30); err != nil || avail {
			t.Fatalf("day32 after day5 deletion: avail=%v err=%v, want available=false", avail, err)
		}
		if _, avail, err := restarted.LoadInfrastructureMapTopologyTallySnapshot(day35, 30); err != nil || !avail {
			t.Fatalf("day35 after day5 deletion: avail=%v err=%v, want available=true", avail, err)
		}
	})
}

// Medium #1 regression: when the sidecar holds only pruned_before + tally_missing
// and a restored tally without pruned_before reappears, a day-29 snapshot must
// stay available=false both when the transfer succeeds and when it fails.
func TestInfrastructureMapTopologyTallyRestoredTallyRespectsSidecarPrunedBeforeOnRollback(t *testing.T) {
	t.Parallel()
	day0 := time.Date(2026, 6, 1, 12, 0, 0, 0, time.UTC)
	day29 := day0.AddDate(0, 0, 29)
	day32 := day0.AddDate(0, 0, 32)

	for _, failTransfer := range []bool{false, true} {
		name := "transfer succeeds"
		if failTransfer {
			name = "transfer fails"
		}
		t.Run(name, func(t *testing.T) {
			dir := t.TempDir()
			p := config.NewConfigPersistence(dir)
			if err := p.EnsureInfrastructureMapTopologyTally(day0); err != nil {
				t.Fatalf("ensure day0: %v", err)
			}
			tallyPath := filepath.Join(dir, "infrastructure_map_topology_tally.json")
			savedEmpty, err := os.ReadFile(tallyPath)
			if err != nil {
				t.Fatalf("read initial tally: %v", err)
			}

			// Delete day 0 and advance past retention via day-32 missing poll so
			// sidecar holds {failed_days:{}, pruned_before:day1, tally_missing:true}.
			if err := os.Remove(tallyPath); err != nil {
				t.Fatalf("remove day0: %v", err)
			}
			if _, avail, err := p.LoadInfrastructureMapTopologyTallySnapshot(day0, 30); err == nil || avail {
				t.Fatalf("day0 missing snapshot: avail=%v err=%v", avail, err)
			}
			if _, avail, err := p.LoadInfrastructureMapTopologyTallySnapshot(day32, 30); err == nil || avail {
				t.Fatalf("day32 missing snapshot: avail=%v err=%v", avail, err)
			}

			// Restore the original tally (without pruned_before) and move clock back to day 29.
			if err := os.WriteFile(tallyPath, savedEmpty, 0o600); err != nil {
				t.Fatalf("restore tally: %v", err)
			}
			if failTransfer {
				p.SetFileSystem(&controllableTopologyFS{failAllRenames: true})
			}
			if _, avail, err := p.LoadInfrastructureMapTopologyTallySnapshot(day29, 30); err != nil || avail {
				t.Fatalf("day29 restored snapshot (%s): avail=%v err=%v, want available=false", name, avail, err)
			}
		})
	}
}

// Medium #2 regression: day-0 deletion -> day-2 restored tally where the next
// write fails -> day-5 deletion -> restart must keep day 32 available=false
// and make day 35 available=true.
func TestInfrastructureMapTopologyTallyValidatedReappearanceSurvivesFailedWrite(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	day0 := time.Date(2026, 6, 1, 12, 0, 0, 0, time.UTC)
	day2 := day0.AddDate(0, 0, 2)
	day5 := day0.AddDate(0, 0, 5)
	day32 := day0.AddDate(0, 0, 32)
	day35 := day0.AddDate(0, 0, 35)

	p := config.NewConfigPersistence(dir)
	if err := p.EnsureInfrastructureMapTopologyTally(day0); err != nil {
		t.Fatalf("ensure day0: %v", err)
	}
	tallyPath := filepath.Join(dir, "infrastructure_map_topology_tally.json")
	savedEmpty, err := os.ReadFile(tallyPath)
	if err != nil {
		t.Fatalf("read initial tally: %v", err)
	}

	// Day 0 deletion observed.
	if err := os.Remove(tallyPath); err != nil {
		t.Fatalf("remove day0: %v", err)
	}
	if _, avail, err := p.LoadInfrastructureMapTopologyTallySnapshot(day0, 30); err == nil || avail {
		t.Fatalf("day0 snapshot: avail=%v err=%v", avail, err)
	}

	// Day 2 tally restored, then RecordInfrastructureMapTopologyReadDay fails rename.
	if err := os.WriteFile(tallyPath, savedEmpty, 0o600); err != nil {
		t.Fatalf("restore day2: %v", err)
	}
	fs := &controllableTopologyFS{failAllRenames: true}
	p.SetFileSystem(fs)
	if err := p.RecordInfrastructureMapTopologyReadDay(day2, true, false, false); err == nil {
		t.Fatal("expected injected rename failure on day 2 write")
	}

	// Storage recovers; second deletion occurs on day 5 and is observed.
	fs.setFailAllRenames(false)
	if err := os.Remove(tallyPath); err != nil {
		t.Fatalf("remove day5: %v", err)
	}
	if _, avail, err := p.LoadInfrastructureMapTopologyTallySnapshot(day5, 30); err == nil || avail {
		t.Fatalf("day5 second deletion snapshot: avail=%v err=%v", avail, err)
	}

	// Restart on day 5: day 5 must be tracked as the new history_lost_day!
	restarted := config.NewConfigPersistence(dir)
	if err := restarted.EnsureInfrastructureMapTopologyTally(day5); err != nil {
		t.Fatalf("ensure day5 restart: %v", err)
	}
	if _, avail, err := restarted.LoadInfrastructureMapTopologyTallySnapshot(day32, 30); err != nil || avail {
		t.Fatalf("day32 after day5 deletion: avail=%v err=%v, want available=false", avail, err)
	}
	if _, avail, err := restarted.LoadInfrastructureMapTopologyTallySnapshot(day35, 30); err != nil || !avail {
		t.Fatalf("day35 after day5 deletion: avail=%v err=%v, want available=true", avail, err)
	}
}

// Medium #7 regression: EnsureInfrastructureMapTopologyTally must record a
// validated reappearance immediately after decoding even if persisting
// pruned_before fails, so a subsequent deletion gets a fresh history_lost_day.
func TestEnsureInfrastructureMapTopologyTallyRemembersReappearanceWhenPrunedBeforeWriteFails(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	day0 := time.Date(2026, 6, 1, 12, 0, 0, 0, time.UTC)
	day32 := day0.AddDate(0, 0, 32)
	day35 := day0.AddDate(0, 0, 35)
	day62 := day0.AddDate(0, 0, 62)

	p := config.NewConfigPersistence(dir)
	if err := p.EnsureInfrastructureMapTopologyTally(day0); err != nil {
		t.Fatalf("ensure day0: %v", err)
	}
	tallyPath := filepath.Join(dir, "infrastructure_map_topology_tally.json")
	savedEmpty, err := os.ReadFile(tallyPath)
	if err != nil {
		t.Fatalf("read initial tally: %v", err)
	}

	// Day 0 deletion + day 32 missing poll -> sidecar holds pruned_before=day1, tally_missing=true.
	if err := os.Remove(tallyPath); err != nil {
		t.Fatalf("remove day0: %v", err)
	}
	_, _, _ = p.LoadInfrastructureMapTopologyTallySnapshot(day0, 30)
	_, _, _ = p.LoadInfrastructureMapTopologyTallySnapshot(day32, 30)

	// Restore tally on day 35, run Ensure while renames fail (so pruned_before write returns early).
	if err := os.WriteFile(tallyPath, savedEmpty, 0o600); err != nil {
		t.Fatalf("restore day35: %v", err)
	}
	fs := &controllableTopologyFS{failAllRenames: true}
	p.SetFileSystem(fs)
	if err := p.EnsureInfrastructureMapTopologyTally(day35); err != nil {
		t.Fatalf("EnsureInfrastructureMapTopologyTally on restored tally: %v", err)
	}

	// Storage recovers; second deletion occurs on day 35 -> MUST record history_lost_day=day35!
	fs.setFailAllRenames(false)
	if err := os.Remove(tallyPath); err != nil {
		t.Fatalf("remove day35: %v", err)
	}
	if _, avail, err := p.LoadInfrastructureMapTopologyTallySnapshot(day35, 30); err == nil || avail {
		t.Fatalf("day35 second deletion snapshot: avail=%v err=%v", avail, err)
	}

	// Restart on day 35; day 62 (day35 + 27d) MUST still be unavailable!
	restarted := config.NewConfigPersistence(dir)
	if err := restarted.EnsureInfrastructureMapTopologyTally(day35); err != nil {
		t.Fatalf("ensure day35 restart: %v", err)
	}
	if _, avail, err := restarted.LoadInfrastructureMapTopologyTallySnapshot(day62, 30); err != nil || avail {
		t.Fatalf("day62 after day35 second deletion: avail=%v err=%v, want available=false", avail, err)
	}
}

// Medium #8 regression: record day 40 -> move clock back to day 0 -> observe
// deletion -> restart -> return clock to day 40 -> must stay available=false
// because the deletion watermark retains the day-40 high-water day.
func TestInfrastructureMapTopologyTallyDeletionAfterClockRollbackRetainsHighWaterDay(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	day0 := time.Date(2026, 6, 1, 12, 0, 0, 0, time.UTC)
	day40 := day0.AddDate(0, 0, 40)

	p := config.NewConfigPersistence(dir)
	if err := p.EnsureInfrastructureMapTopologyTally(day40); err != nil {
		t.Fatalf("ensure day40: %v", err)
	}
	if err := p.RecordInfrastructureMapTopologyReadDay(day40, true, false, true); err != nil {
		t.Fatalf("record day40: %v", err)
	}

	// Clock jumps back to day 0 and tally is deleted.
	tallyPath := filepath.Join(dir, "infrastructure_map_topology_tally.json")
	if err := os.Remove(tallyPath); err != nil {
		t.Fatalf("remove tally: %v", err)
	}
	if _, avail, err := p.LoadInfrastructureMapTopologyTallySnapshot(day0, 30); err == nil || avail {
		t.Fatalf("day0 missing snapshot: avail=%v err=%v", avail, err)
	}

	// Restart and return clock to day 40: day-40 read was destroyed, so coverage
	// must stay unavailable rather than reporting healthy zero.
	restarted := config.NewConfigPersistence(dir)
	if err := restarted.EnsureInfrastructureMapTopologyTally(day40); err != nil {
		t.Fatalf("ensure day40 restart: %v", err)
	}
	if _, avail, err := restarted.LoadInfrastructureMapTopologyTallySnapshot(day40, 30); err != nil || avail {
		t.Fatalf("day40 post-restart snapshot after rollback deletion: avail=%v err=%v, want available=false", avail, err)
	}
}

// Medium #4 regression: an ordinary validated snapshot read (and first
// reappearance read) of a restored tally containing a day-40 marker must record
// day 40 as the high-water day immediately so a subsequent deletion while the
// clock is at day 0 still dates the loss at day 40.
func TestValidatedSnapshotReadRecordsHighWaterDayBeforeDeletion(t *testing.T) {
	t.Parallel()
	day0 := time.Date(2026, 10, 1, 12, 0, 0, 0, time.UTC)
	day40 := day0.AddDate(0, 0, 40)

	// Case 1: ordinary successful snapshot read on day 0 of a tally placed on
	// disk directly (bypassing the writer so in-memory high-water starts empty).
	t.Run("ordinary_read", func(t *testing.T) {
		dir := t.TempDir()
		tallyPath := filepath.Join(dir, "infrastructure_map_topology_tally.json")
		restored := `{"version":1,"last_saved":"2026-11-10T00:00:00Z","daily":{"topology_read":{"2026-11-10":1}}}`
		if err := os.WriteFile(tallyPath, []byte(restored), 0o600); err != nil {
			t.Fatalf("seed restored tally: %v", err)
		}

		p := config.NewConfigPersistence(dir)
		if _, avail, err := p.LoadInfrastructureMapTopologyTallySnapshot(day0, 30); err != nil || !avail {
			t.Fatalf("day0 ordinary snapshot read: avail=%v err=%v", avail, err)
		}
		if err := os.Remove(tallyPath); err != nil {
			t.Fatalf("remove tally: %v", err)
		}
		if _, avail, err := p.LoadInfrastructureMapTopologyTallySnapshot(day0, 30); err == nil || avail {
			t.Fatalf("day0 missing snapshot: avail=%v err=%v", avail, err)
		}

		restarted := config.NewConfigPersistence(dir)
		if err := restarted.EnsureInfrastructureMapTopologyTally(day40); err != nil {
			t.Fatalf("ensure day40: %v", err)
		}
		if _, avail, err := restarted.LoadInfrastructureMapTopologyTallySnapshot(day40, 30); err != nil || avail {
			t.Fatalf("day40 snapshot after ordinary-read high-water deletion: avail=%v err=%v, want available=false", avail, err)
		}
	})

	// Case 2: reappearance read where tally disappears between the first RLock
	// validation and the Lock recheck while the clock is at day 0.
	t.Run("reappearance_disappears_between_rlock_and_lock", func(t *testing.T) {
		dir := t.TempDir()
		tallyPath := filepath.Join(dir, "infrastructure_map_topology_tally.json")
		p := config.NewConfigPersistence(dir)
		// First observe absence on day 0 so tally_missing is set.
		if _, avail, err := p.LoadInfrastructureMapTopologyTallySnapshot(day0, 30); err == nil || avail {
			t.Fatalf("initial missing snapshot: avail=%v err=%v", avail, err)
		}

		// Restore day-40 tally directly on disk, then remove it immediately
		// after the first RLock read returns so the Lock recheck sees ENOENT.
		restored := `{"version":1,"last_saved":"2026-11-10T00:00:00Z","daily":{"topology_read":{"2026-11-10":1}}}`
		if err := os.WriteFile(tallyPath, []byte(restored), 0o600); err != nil {
			t.Fatalf("seed restored tally: %v", err)
		}
		readCount := 0
		fs := &controllableTopologyFS{
			onReadFile: func(name string) {
				if strings.HasSuffix(name, "infrastructure_map_topology_tally.json") {
					readCount++
					if readCount == 1 {
						// Delete right after the first read loads bytes? Actually onReadFile runs
						// before os.ReadFile; delete on the 2nd read before os.ReadFile runs!
					} else if readCount == 2 {
						_ = os.Remove(tallyPath)
					}
				}
			},
		}
		p2 := config.NewConfigPersistence(dir)
		p2.SetFileSystem(fs)
		if _, avail, err := p2.LoadInfrastructureMapTopologyTallySnapshot(day0, 30); err == nil || avail {
			t.Fatalf("reappearance-then-delete snapshot: avail=%v err=%v", avail, err)
		}

		restarted := config.NewConfigPersistence(dir)
		if err := restarted.EnsureInfrastructureMapTopologyTally(day40); err != nil {
			t.Fatalf("ensure day40: %v", err)
		}
		if _, avail, err := restarted.LoadInfrastructureMapTopologyTallySnapshot(day40, 30); err != nil || avail {
			t.Fatalf("day40 snapshot after reappearance-gap deletion: avail=%v err=%v, want available=false", avail, err)
		}
	})
}

// Medium #5 regression: if the restored primary tally disappears again during
// watermark transfer inside clearTopologyTallyMissingLocked, the snapshot must
// propagate the error and record the new deletion rather than falling back to
// earlier valid data.
func TestTallyRecoveryDoesNotDiscardSecondDeletionDuringWatermarkTransfer(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	tallyPath := filepath.Join(dir, "infrastructure_map_topology_tally.json")
	day0 := time.Date(2026, 10, 1, 12, 0, 0, 0, time.UTC)
	day100 := day0.AddDate(0, 0, 100)

	// Record an old loss on day 0, then advance to day 100 so the old loss has
	// expired and requires pruned_before watermark transfer when a tally reappears.
	p := config.NewConfigPersistence(dir)
	if _, avail, err := p.LoadInfrastructureMapTopologyTallySnapshot(day0, 30); err == nil || avail {
		t.Fatalf("day0 missing snapshot: avail=%v err=%v", avail, err)
	}

	// Restore a valid tally, then delete it right before the write-locked
	// recheck (the 2nd and final read during LoadInfrastructureMapTopologyTallySnapshot;
	// Medium #4 eliminated any 3rd read inside clearTopologyTallyMissingWithDataLocked).
	restored := `{"version":1,"last_saved":"2026-11-10T00:00:00Z","daily":{"topology_read":{"2026-11-10":1}}}`
	if err := os.WriteFile(tallyPath, []byte(restored), 0o600); err != nil {
		t.Fatalf("seed restored tally: %v", err)
	}
	readCount := 0
	fs := &controllableTopologyFS{
		onReadFile: func(name string) {
			if strings.HasSuffix(name, "infrastructure_map_topology_tally.json") {
				readCount++
				if readCount == 2 {
					_ = os.Remove(tallyPath)
				}
			}
		},
	}
	p2 := config.NewConfigPersistence(dir)
	p2.SetFileSystem(fs)
	if _, avail, err := p2.LoadInfrastructureMapTopologyTallySnapshot(day100, 30); err == nil || avail {
		t.Fatalf("second deletion during watermark transfer returned avail=%v err=%v, want error and avail=false", avail, err)
	}

	// After restart on day 100, Ensure recreates an empty tally, yet coverage
	// MUST stay unavailable because the second deletion on day 100 was recorded.
	restarted := config.NewConfigPersistence(dir)
	if err := restarted.EnsureInfrastructureMapTopologyTally(day100); err != nil {
		t.Fatalf("ensure after second deletion: %v", err)
	}
	if _, avail, err := restarted.LoadInfrastructureMapTopologyTallySnapshot(day100, 30); err != nil || avail {
		t.Fatalf("post-restart snapshot after second deletion during transfer: avail=%v err=%v, want available=false", avail, err)
	}
}

// Medium #6 regression: a second tally deletion after a clock rollback must
// preserve the tally's pruned_before boundary across deletion and restart.
func TestSecondTallyLossAfterClockRollbackPreservesPruningBoundary(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	tallyPath := filepath.Join(dir, "infrastructure_map_topology_tally.json")
	day0 := time.Date(2026, 10, 1, 12, 0, 0, 0, time.UTC)
	day15 := day0.AddDate(0, 0, 15)

	// Seed a recreated tally on day 0 whose transferred pruned_before is day 40
	// (2026-11-10), later than its LastSaved (2026-10-01).
	seeded := `{"version":1,"last_saved":"2026-10-01T00:00:00Z","pruned_before":"2026-11-10","daily":{}}`
	if err := os.WriteFile(tallyPath, []byte(seeded), 0o600); err != nil {
		t.Fatalf("seed tally with pruned_before: %v", err)
	}

	p := config.NewConfigPersistence(dir)
	// Observe the tally on day 0 so its pruned_before watermark is noted, then delete it.
	if _, avail, err := p.LoadInfrastructureMapTopologyTallySnapshot(day0, 30); err != nil || avail {
		t.Fatalf("day0 snapshot before deletion: avail=%v err=%v, want avail=false err=nil", avail, err)
	}
	if err := os.Remove(tallyPath); err != nil {
		t.Fatalf("remove tally: %v", err)
	}
	if _, avail, err := p.LoadInfrastructureMapTopologyTallySnapshot(day0, 30); err == nil || avail {
		t.Fatalf("day0 missing snapshot: avail=%v err=%v", avail, err)
	}

	// Restart on day 15 (past day 0's loss window? No, check on day 35 where day 0
	// loss has aged out of 30d window, while day 35's startDay = day 6 < day 40 pruned_before!).
	day35 := day0.AddDate(0, 0, 35)
	restarted := config.NewConfigPersistence(dir)
	if err := restarted.EnsureInfrastructureMapTopologyTally(day15); err != nil {
		t.Fatalf("ensure day15 restart: %v", err)
	}
	if _, avail, err := restarted.LoadInfrastructureMapTopologyTallySnapshot(day35, 30); err != nil || avail {
		t.Fatalf("day35 snapshot after second deletion lost pruned_before boundary: avail=%v err=%v, want available=false", avail, err)
	}
}

// Medium #4 regression: atomically restoring an older valid empty tally after
// a read day was recorded produces no ENOENT, yet watermark regression against
// the process's observed high-water day must mark the affected window
// unavailable rather than reporting available=true with zero reads.
func TestRestoringOlderValidTallyAtomicallyMarksWindowUnavailable(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	tallyPath := filepath.Join(dir, "infrastructure_map_topology_tally.json")
	day0 := time.Date(2026, 10, 1, 12, 0, 0, 0, time.UTC)
	day10 := day0.AddDate(0, 0, 10)

	p := config.NewConfigPersistence(dir)
	if err := p.EnsureInfrastructureMapTopologyTally(day0); err != nil {
		t.Fatalf("ensure tally: %v", err)
	}
	if err := p.RecordInfrastructureMapTopologyReadDay(day10, true, false, false); err != nil {
		t.Fatalf("record day10 read: %v", err)
	}

	// Atomically overwrite the tally with an older valid empty snapshot from day 0.
	older := `{"version":1,"last_saved":"2026-10-01T00:00:00Z","daily":{}}`
	tmpPath := tallyPath + ".restore"
	if err := os.WriteFile(tmpPath, []byte(older), 0o600); err != nil {
		t.Fatalf("write older tally: %v", err)
	}
	if err := os.Rename(tmpPath, tallyPath); err != nil {
		t.Fatalf("atomic restore older tally: %v", err)
	}

	// Reading on day 10 must detect watermark regression and report available=false.
	if _, avail, err := p.LoadInfrastructureMapTopologyTallySnapshot(day10, 30); err != nil || avail {
		t.Fatalf("snapshot after atomic restore of older tally: avail=%v err=%v, want avail=false err=nil", avail, err)
	}

	// Even after restart, the persisted regression loss marker keeps day 10 unavailable.
	restarted := config.NewConfigPersistence(dir)
	if _, avail, err := restarted.LoadInfrastructureMapTopologyTallySnapshot(day10, 30); err != nil || avail {
		t.Fatalf("post-restart snapshot after atomic restore regression: avail=%v err=%v, want avail=false err=nil", avail, err)
	}
}

// Medium #1 & Medium #2 regression:
//  1. A topology write arriving after an atomic restore of an older tally must
//     detect and record the regression rather than hiding it by bumping LastSaved.
//  2. A same-day restore that erases a CLI/MCP subset marker while preserving
//     both LastSaved and the read day must be detected as a regression.
//  3. Repeated daily heartbeats observing the same older restored file must NOT
//     advance history_lost_day to today; coverage must recover once the actual
//     lost days leave the 30-day window.
func TestTallyRestoreWritePathSameDaySubsetAndBoundedRecovery(t *testing.T) {
	t.Parallel()
	day0 := time.Date(2026, 10, 1, 12, 0, 0, 0, time.UTC)
	day10 := day0.AddDate(0, 0, 10)
	day12 := day0.AddDate(0, 0, 12)
	day42 := day0.AddDate(0, 0, 42)

	t.Run("write_before_heartbeat_cannot_hide_older_restore", func(t *testing.T) {
		dir := t.TempDir()
		tallyPath := filepath.Join(dir, "infrastructure_map_topology_tally.json")
		p := config.NewConfigPersistence(dir)
		if err := p.EnsureInfrastructureMapTopologyTally(day0); err != nil {
			t.Fatalf("ensure: %v", err)
		}
		if err := p.RecordInfrastructureMapTopologyReadDay(day10, true, false, false); err != nil {
			t.Fatalf("record day10: %v", err)
		}
		// Atomically restore an older empty day-0 tally, then record a new read on day 12
		// BEFORE any heartbeat snapshot runs.
		older := `{"version":1,"last_saved":"2026-10-01T00:00:00Z","daily":{}}`
		if err := os.WriteFile(tallyPath, []byte(older), 0o600); err != nil {
			t.Fatalf("restore older tally: %v", err)
		}
		if err := p.RecordInfrastructureMapTopologyReadDay(day12, false, false, false); err != nil {
			t.Fatalf("record day12 after restore: %v", err)
		}
		if _, avail, err := p.LoadInfrastructureMapTopologyTallySnapshot(day12, 30); err != nil || avail {
			t.Fatalf("day12 snapshot after write-on-restored-tally: avail=%v err=%v, want avail=false", avail, err)
		}
	})

	t.Run("same_day_restore_erasing_cli_marker_detected", func(t *testing.T) {
		dir := t.TempDir()
		tallyPath := filepath.Join(dir, "infrastructure_map_topology_tally.json")
		p := config.NewConfigPersistence(dir)
		if err := p.EnsureInfrastructureMapTopologyTally(day10); err != nil {
			t.Fatalf("ensure: %v", err)
		}
		if err := p.RecordInfrastructureMapTopologyReadDay(day10, true, false, false); err != nil {
			t.Fatalf("record day10 cli: %v", err)
		}
		// Replace with same-day tally containing only topology_read (CLI erased).
		sameDay := `{"version":1,"last_saved":"2026-10-11T00:00:00Z","daily":{"topology_read":{"2026-10-11":1}}}`
		if err := os.WriteFile(tallyPath, []byte(sameDay), 0o600); err != nil {
			t.Fatalf("restore same-day tally: %v", err)
		}
		if _, avail, err := p.LoadInfrastructureMapTopologyTallySnapshot(day10, 30); err != nil || avail {
			t.Fatalf("same-day CLI-erased restore: avail=%v err=%v, want avail=false", avail, err)
		}
	})

	t.Run("repeated_heartbeats_do_not_suppress_coverage_indefinitely", func(t *testing.T) {
		dir := t.TempDir()
		tallyPath := filepath.Join(dir, "infrastructure_map_topology_tally.json")
		p := config.NewConfigPersistence(dir)
		if err := p.EnsureInfrastructureMapTopologyTally(day0); err != nil {
			t.Fatalf("ensure: %v", err)
		}
		if err := p.RecordInfrastructureMapTopologyReadDay(day10, true, false, false); err != nil {
			t.Fatalf("record day10: %v", err)
		}
		older := `{"version":1,"last_saved":"2026-10-01T00:00:00Z","daily":{}}`
		if err := os.WriteFile(tallyPath, []byte(older), 0o600); err != nil {
			t.Fatalf("restore older tally: %v", err)
		}
		// Observe regression on day 10 and day 20 (still inside 30d window).
		if _, avail, err := p.LoadInfrastructureMapTopologyTallySnapshot(day10, 30); err != nil || avail {
			t.Fatalf("day10 snapshot: avail=%v err=%v, want avail=false", avail, err)
		}
		if _, avail, err := p.LoadInfrastructureMapTopologyTallySnapshot(day0.AddDate(0, 0, 20), 30); err != nil || avail {
			t.Fatalf("day20 snapshot: avail=%v err=%v, want avail=false", avail, err)
		}
		// By day 42, day 10 has aged out of the 30d window (startDay = day 13 > day 10),
		// so coverage MUST recover even with no intervening writes.
		if _, avail, err := p.LoadInfrastructureMapTopologyTallySnapshot(day42, 30); err != nil || !avail {
			t.Fatalf("day42 snapshot stayed suppressed after lost day aged out: avail=%v err=%v, want avail=true", avail, err)
		}
	})
}

// Medium #4 regression: a duplicate same-day topology read arriving after a
// restored tally regressed pruned_before must persist the repaired
// pruned_before to the tally file before clearing the sidecar.
func TestDuplicateTopologyReadPersistsRepairedPrunedBeforeAfterRestore(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	tallyPath := filepath.Join(dir, "infrastructure_map_topology_tally.json")
	day0 := time.Date(2026, 10, 1, 12, 0, 0, 0, time.UTC)
	day40 := day0.AddDate(0, 0, 40)

	// Seed a tally with pruned_before = 2026-11-10 and a day-40 read marker, then
	// observe it so the process knows pruned_before = 2026-11-10.
	seeded := `{"version":1,"last_saved":"2026-11-10T00:00:00Z","pruned_before":"2026-11-10","daily":{"topology_read":{"2026-11-10":1}}}`
	if err := os.WriteFile(tallyPath, []byte(seeded), 0o600); err != nil {
		t.Fatalf("seed tally: %v", err)
	}
	p := config.NewConfigPersistence(dir)
	if _, _, err := p.LoadInfrastructureMapTopologyTallySnapshot(day40, 30); err != nil {
		t.Fatalf("initial snapshot: %v", err)
	}

	// Restore a copy that STILL has the day-40 read marker, but dropped pruned_before!
	regressed := `{"version":1,"last_saved":"2026-11-10T00:00:00Z","daily":{"topology_read":{"2026-11-10":1}}}`
	if err := os.WriteFile(tallyPath, []byte(regressed), 0o600); err != nil {
		t.Fatalf("write regressed tally: %v", err)
	}

	// Record a duplicate day-40 read: markers for day 40 already exist, yet the
	// repaired pruned_before MUST be written back to the tally file on disk.
	if err := p.RecordInfrastructureMapTopologyReadDay(day40, false, false, false); err != nil {
		t.Fatalf("duplicate read day40: %v", err)
	}

	// Restart and query a backward-clock window starting before 2026-11-10:
	// must stay unavailable because pruned_before was durably persisted.
	restarted := config.NewConfigPersistence(dir)
	tally, err := restarted.LoadInfrastructureMapTopologyTally()
	if err != nil {
		t.Fatalf("load restarted tally: %v", err)
	}
	if tally.PrunedBefore != "2026-11-10" {
		t.Fatalf("duplicate read dropped pruned_before: got %q, want 2026-11-10", tally.PrunedBefore)
	}
}

// High #1 regression: a stalled topology tally write on disk must not block
// LoadAPITokens on the same ConfigPersistence directory (preventing reload /
// checkAuth stalls across tenants).
func TestStalledTopologyTallyDoesNotBlockAPITokenLoad(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	p := config.NewConfigPersistence(dir)
	now := time.Date(2026, 11, 20, 12, 0, 0, 0, time.UTC)
	if err := p.EnsureInfrastructureMapTopologyTally(now); err != nil {
		t.Fatalf("ensure tally: %v", err)
	}
	if err := p.SaveAPITokens([]config.APITokenRecord{{ID: "tok-1", Name: "t1", Hash: "abc"}}); err != nil {
		t.Fatalf("save api tokens: %v", err)
	}

	writeStarted := make(chan struct{})
	releaseWrite := make(chan struct{})

	baseFS := p.FileSystemForTest()
	p.SetFileSystem(&blockingTopologyFS{
		FileSystem: baseFS,
		onCreateTemp: func(d, pattern string) {
			select {
			case <-writeStarted:
			default:
				close(writeStarted)
			}
			<-releaseWrite
		},
	})

	done := make(chan error, 1)
	go func() {
		done <- p.RecordInfrastructureMapTopologyReadDay(now, true, false, false)
	}()
	<-writeStarted

	// A separate ConfigPersistence for the same directory (as reload.go uses)
	// must load API tokens immediately without blocking on topologyMu.
	tokenStore := config.NewConfigPersistence(dir)
	loadDone := make(chan error, 1)
	go func() {
		_, err := tokenStore.LoadAPITokens()
		loadDone <- err
	}()

	select {
	case err := <-loadDone:
		close(releaseWrite)
		<-done
		if err != nil {
			t.Fatalf("LoadAPITokens failed while topology write stalled: %v", err)
		}
	case <-time.After(2 * time.Second):
		close(releaseWrite)
		<-done
		t.Fatal("LoadAPITokens blocked behind stalled topology tally write")
	}
}

type blockingTopologyFS struct {
	config.FileSystem
	onCreateTemp func(dir, pattern string)
}

func (b *blockingTopologyFS) CreateTemp(dir, pattern string) (config.TemporaryFile, error) {
	if b.onCreateTemp != nil {
		b.onCreateTemp(dir, pattern)
	}
	return b.FileSystem.CreateTemp(dir, pattern)
}

// Medium #3 regression: a forward clock jump during a read-only snapshot must
// not evict observed per-day CLI bits when disk was never pruned, so a clock
// rollback + earlier same-day restore missing the CLI bit is still caught.
func TestForwardClockJumpSnapshotDoesNotEvictObservedRollbackEvidence(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	p := config.NewConfigPersistence(dir)
	day1 := time.Date(2026, 11, 10, 12, 0, 0, 0, time.UTC)
	tallyPath := filepath.Join(dir, "infrastructure_map_topology_tally.json")

	if err := p.EnsureInfrastructureMapTopologyTally(day1); err != nil {
		t.Fatalf("ensure tally: %v", err)
	}
	// Record total read first, capture earlier same-day snapshot.
	if err := p.RecordInfrastructureMapTopologyReadDay(day1, false, false, false); err != nil {
		t.Fatalf("record read: %v", err)
	}
	earlierBytes, err := os.ReadFile(tallyPath)
	if err != nil {
		t.Fatalf("read earlier tally: %v", err)
	}
	// Now record a CLI read on the same day.
	if err := p.RecordInfrastructureMapTopologyReadDay(day1, true, false, false); err != nil {
		t.Fatalf("record cli read: %v", err)
	}

	// Simulate a 60-day forward clock jump during a read-only snapshot (no disk pruning).
	future := day1.AddDate(0, 0, 60)
	_, _, err = p.LoadInfrastructureMapTopologyTallySnapshot(future, 30)
	if err != nil {
		t.Fatalf("future snapshot: %v", err)
	}

	// Clock returns to day1 and earlier same-day tally (missing CLI bit) is restored.
	if err := os.WriteFile(tallyPath, earlierBytes, 0o600); err != nil {
		t.Fatalf("restore earlier tally: %v", err)
	}

	_, avail, err := p.LoadInfrastructureMapTopologyTallySnapshot(day1, 30)
	if err != nil {
		t.Fatalf("snapshot after rollback: %v", err)
	}
	if avail {
		t.Fatal("expected available=false after forward clock jump + same-day CLI rollback restore")
	}
}

// High #1 regression: a stalled system.json read in LoadSystemSettingsForConsent
// must not hold c.mu or block LoadAPITokens (reload / checkAuth).
func TestStalledConsentReadDoesNotBlockAPITokenLoad(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	p := config.NewConfigPersistence(dir)
	if err := p.SaveSystemSettings(config.SystemSettings{}); err != nil {
		t.Fatalf("save system settings: %v", err)
	}
	if err := p.SaveAPITokens([]config.APITokenRecord{{ID: "tok-1", Name: "t1", Hash: "abc"}}); err != nil {
		t.Fatalf("save api tokens: %v", err)
	}

	readStarted := make(chan struct{})
	releaseRead := make(chan struct{})
	baseFS := p.FileSystemForTest()
	p.SetFileSystem(&blockingConsentReadFS{
		FileSystem: baseFS,
		onReadFile: func(name string) {
			if strings.HasSuffix(name, "system.json") {
				select {
				case <-readStarted:
				default:
					close(readStarted)
				}
				<-releaseRead
			}
		},
	})

	consentDone := make(chan error, 1)
	go func() {
		_, err := p.LoadSystemSettingsForConsent()
		consentDone <- err
	}()
	<-readStarted

	tokenStore := config.NewConfigPersistence(dir)
	loadDone := make(chan error, 1)
	go func() {
		_, err := tokenStore.LoadAPITokens()
		loadDone <- err
	}()

	select {
	case err := <-loadDone:
		close(releaseRead)
		<-consentDone
		if err != nil {
			t.Fatalf("LoadAPITokens failed while consent read stalled: %v", err)
		}
	case <-time.After(2 * time.Second):
		close(releaseRead)
		<-consentDone
		t.Fatal("LoadAPITokens blocked behind stalled LoadSystemSettingsForConsent")
	}
}

type blockingConsentReadFS struct {
	config.FileSystem
	onReadFile func(name string)
}

func (b *blockingConsentReadFS) ReadFile(name string) ([]byte, error) {
	if b.onReadFile != nil {
		b.onReadFile(name)
	}
	return b.FileSystem.ReadFile(name)
}

// Medium #1 regression: LoadInfrastructureMapTopologyTallySnapshot must use
// non-blocking TryRLock and return available=false immediately when topologyMu
// is held by a stalled writer.
func TestSnapshotReturnsUnavailableImmediatelyUnderLockContention(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	p := config.NewConfigPersistence(dir)
	now := time.Date(2026, 11, 20, 12, 0, 0, 0, time.UTC)
	if err := p.EnsureInfrastructureMapTopologyTally(now); err != nil {
		t.Fatalf("ensure tally: %v", err)
	}

	writeStarted := make(chan struct{})
	releaseWrite := make(chan struct{})
	baseFS := p.FileSystemForTest()
	p.SetFileSystem(&blockingTopologyFS{
		FileSystem: baseFS,
		onCreateTemp: func(d, pattern string) {
			select {
			case <-writeStarted:
			default:
				close(writeStarted)
			}
			<-releaseWrite
		},
	})

	done := make(chan error, 1)
	go func() {
		done <- p.RecordInfrastructureMapTopologyReadDay(now, true, false, false)
	}()
	<-writeStarted

	snapDone := make(chan bool, 1)
	go func() {
		_, avail, _ := p.LoadInfrastructureMapTopologyTallySnapshot(now, 30)
		snapDone <- avail
	}()

	select {
	case avail := <-snapDone:
		close(releaseWrite)
		<-done
		if avail {
			t.Fatal("expected available=false under topologyMu contention")
		}
	case <-time.After(2 * time.Second):
		close(releaseWrite)
		<-done
		t.Fatal("LoadInfrastructureMapTopologyTallySnapshot blocked behind stalled writer")
	}
}

// Medium #2 regression: uncertainty recorded via RecordInfrastructureMapTopologyWriteFailureInMemory
// must persist a coarse history_lost_day watermark across restarts when storage is writable.
func TestUncertaintyWatermarkPersistsAcrossRestart(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	p := config.NewConfigPersistence(dir)
	now := time.Date(2026, 11, 20, 12, 0, 0, 0, time.UTC)
	if err := p.EnsureInfrastructureMapTopologyTally(now); err != nil {
		t.Fatalf("ensure tally: %v", err)
	}
	p.RecordInfrastructureMapTopologyWriteFailureInMemory(now)
	p.WaitTopologyUncertaintyWrites()
	// A subsequent successful write guarantees the coarse loss watermark is flushed too.
	if err := p.RecordInfrastructureMapTopologyReadDay(now, true, false, false); err != nil {
		t.Fatalf("subsequent read day write: %v", err)
	}

	restarted := config.NewConfigPersistence(dir)
	_, avail, err := restarted.LoadInfrastructureMapTopologyTallySnapshot(now, 30)
	if err != nil {
		t.Fatalf("restarted snapshot: %v", err)
	}
	if avail {
		t.Fatal("expected available=false after restart when uncertainty watermark was recorded in window")
	}
}

// High #1 regression: during root backup import publication/rollback (including
// the rename gap when system.json is temporarily absent), LoadSystemSettingsForConsent
// must fail closed rather than returning nil, nil (which would fall back to runtime true).
func TestConsentReaderFailsClosedDuringRootImportFence(t *testing.T) {
	dir := t.TempDir()
	p := config.NewConfigPersistence(dir)
	// Simulate rename gap: system.json temporarily missing while import fence is active.
	endFence := config.BeginRootImportConsentFence()
	settings, err := p.LoadSystemSettingsForConsent()
	endFence()
	if err == nil || settings != nil {
		t.Fatalf("expected error during root import consent fence, got settings=%+v err=%v", settings, err)
	}
	// Once the fence ends, normal read succeeds again.
	if _, err := p.LoadSystemSettingsForConsent(); err != nil {
		t.Fatalf("expected clean read after root import fence released, got %v", err)
	}
}

// Medium #3 regression: coalesced uncertainty drainer must persist the newest
// UTC day across midnight even when the drainer is busy on an earlier day.
func TestUncertaintyDrainerCoalescesNewerDayAcrossMidnight(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	p := config.NewConfigPersistence(dir)
	day1 := time.Date(2026, 11, 20, 23, 59, 0, 0, time.UTC)
	day2 := time.Date(2026, 11, 21, 0, 1, 0, 0, time.UTC)
	if err := p.EnsureInfrastructureMapTopologyTally(day1); err != nil {
		t.Fatalf("ensure tally: %v", err)
	}

	firstWriteStarted := make(chan struct{})
	releaseFirstWrite := make(chan struct{})
	var writeCount int
	baseFS := p.FileSystemForTest()
	p.SetFileSystem(&blockingTopologyFS{
		FileSystem: baseFS,
		onCreateTemp: func(d, pattern string) {
			writeCount++
			if writeCount == 1 {
				close(firstWriteStarted)
				<-releaseFirstWrite
			}
		},
	})

	p.RecordInfrastructureMapTopologyWriteFailureInMemory(day1)
	<-firstWriteStarted
	// While the worker is busy persisting day1, day2 arrives across UTC midnight.
	p.RecordInfrastructureMapTopologyWriteFailureInMemory(day2)
	close(releaseFirstWrite)
	p.WaitTopologyUncertaintyWrites()

	// After restart 30 days after day1 (so day1 has aged out of the 30d window
	// starting on day2, while day2 is still inside), coverage MUST remain unavailable.
	day31 := day2.AddDate(0, 0, 29)
	restarted := config.NewConfigPersistence(dir)
	_, avail, err := restarted.LoadInfrastructureMapTopologyTallySnapshot(day31, 30)
	if err != nil {
		t.Fatalf("restarted snapshot: %v", err)
	}
	if avail {
		t.Fatal("expected available=false on day31 (day2 coalesced across midnight must persist across restart)")
	}
}

// Medium #8 regression: a first background marker write arriving while
// MarkTopologyInitPending is active must wait for startup initialization rather
// than treating the initial missing file on a fresh install as a runtime deletion.
func TestFirstMarkerWriteWaitsForStartupInitOnFreshInstall(t *testing.T) {
	dir := t.TempDir()
	p := config.NewConfigPersistence(dir)
	now := time.Date(2026, 11, 20, 12, 0, 0, 0, time.UTC)

	p.MarkTopologyInitPending()
	writeDone := make(chan error, 1)
	go func() {
		writeDone <- p.RecordInfrastructureMapTopologyReadDay(now, true, false, false)
	}()

	// Give the background writer a moment to block on the init barrier.
	time.Sleep(30 * time.Millisecond)
	if err := p.EnsureInfrastructureMapTopologyTally(now); err != nil {
		p.MarkTopologyInitDone()
		t.Fatalf("ensure tally: %v", err)
	}
	p.MarkTopologyInitDone()

	if err := <-writeDone; err != nil {
		t.Fatalf("RecordInfrastructureMapTopologyReadDay: %v", err)
	}
	data, avail, err := p.LoadInfrastructureMapTopologyTallySnapshot(now, 30)
	if err != nil || !avail || data == nil {
		t.Fatalf("expected healthy available=true after ordered startup init + first write, got avail=%v err=%v", avail, err)
	}
	if len(data.Daily[config.InfrastructureMapActivityTopologyRead]) != 1 || len(data.Daily[config.InfrastructureMapActivityTopologyCLI]) != 1 {
		t.Fatalf("unexpected tally daily: %+v", data.Daily)
	}
}

// High #1 regression: a consent read that starts BEFORE a root import begins
// and finishes AFTER the import rolls back (when active count is 0 again) must
// still fail closed via the monotonic rootImportRevision counter.
func TestConsentReaderFailsClosedWhenReadSpansCompletedOrRolledBackImport(t *testing.T) {
	dir := t.TempDir()
	p := config.NewConfigPersistence(dir)
	if err := os.WriteFile(filepath.Join(dir, "system.json"), []byte(`{"telemetryEnabled":true}`), 0o600); err != nil {
		t.Fatalf("seed system.json: %v", err)
	}
	readEntered := make(chan struct{})
	releaseRead := make(chan struct{})
	baseFS := p.FileSystemForTest()
	p.SetFileSystem(&blockingConsentReadFS{
		FileSystem: baseFS,
		onReadFile: func(name string) {
			if strings.HasSuffix(name, "system.json") {
				close(readEntered)
				<-releaseRead
			}
		},
	})

	errCh := make(chan error, 1)
	go func() {
		_, err := p.LoadSystemSettingsForConsent()
		errCh <- err
	}()
	<-readEntered

	// Complete a full import+rollback cycle while the consent read is mid-flight.
	endFence := config.BeginRootImportConsentFence()
	endFence()
	close(releaseRead)

	if err := <-errCh; err == nil {
		t.Fatal("expected LoadSystemSettingsForConsent to fail closed when read spanned a root import cycle")
	}
}

// High #4 regression: LoadAPITokenSnapshotForReload must fail when api_tokens.json
// is missing (never wiping live tokens during a replacement window) and must
// return a generation matching APITokensGeneration() after canonical self-migration.
func TestLoadAPITokenSnapshotForReloadRequiresFileAndTracksPostMigrationGen(t *testing.T) {
	dir := t.TempDir()
	p := config.NewConfigPersistence(dir)

	if _, _, err := p.LoadAPITokenSnapshotForReload(); err == nil {
		t.Fatal("expected error when api_tokens.json is missing on hot reload")
	}

	// Seed a legacy plaintext token file requiring canonical migration on read.
	legacy := `[{"id":"legacy-1","name":"legacy","hash":"deadbeef","scopes":["*"]}]`
	if err := os.WriteFile(filepath.Join(dir, "api_tokens.json"), []byte(legacy), 0o600); err != nil {
		t.Fatalf("seed legacy tokens: %v", err)
	}
	genBefore := config.APITokensGeneration()
	tokens, snapGen, err := p.LoadAPITokenSnapshotForReload()
	if err != nil {
		t.Fatalf("LoadAPITokenSnapshotForReload failed on valid legacy file: %v", err)
	}
	if len(tokens) != 1 || tokens[0].ID != "legacy-1" {
		t.Fatalf("unexpected tokens after migration: %+v", tokens)
	}
	if config.APITokensGeneration() != genBefore || snapGen != genBefore {
		t.Fatalf("self-migration bumped APITokensGeneration: before=%d snap=%d after=%d", genBefore, snapGen, config.APITokensGeneration())
	}
}

// Medium #2 regression: an earlier in-memory degraded day (day 0) must NOT blind
// a snapshot on day 15 from detecting and persisting a tally deletion on day 15.
func TestEarlierInMemoryDegradedDayDoesNotBlindLaterDeletionDetection(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	tallyPath := filepath.Join(dir, "infrastructure_map_topology_tally.json")
	day0 := time.Date(2026, 10, 1, 12, 0, 0, 0, time.UTC)
	day15 := day0.AddDate(0, 0, 15)
	day35 := day0.AddDate(0, 0, 35)

	p := config.NewConfigPersistence(dir)
	if err := p.EnsureInfrastructureMapTopologyTally(day0); err != nil {
		t.Fatalf("ensure day0: %v", err)
	}
	// Trigger an in-memory failure on day 0.
	p.RecordInfrastructureMapTopologyWriteFailureInMemory(day0)
	p.WaitTopologyUncertaintyWrites()

	// Delete the primary tally on day 15 and take a snapshot on day 15.
	if err := os.Remove(tallyPath); err != nil {
		t.Fatalf("remove tally on day15: %v", err)
	}
	if _, avail, err := p.LoadInfrastructureMapTopologyTallySnapshot(day15, 30); err == nil && avail {
		t.Fatalf("expected day15 snapshot degraded after deletion")
	}
	p.WaitTopologyUncertaintyWrites()

	// Recreate an empty tally on day 35 and restart persistence. Day 0 is outside
	// day 35's 30-day window [day 6..day 35], but day 15's persisted deletion MUST
	// still keep day 35's snapshot unavailable!
	restarted := config.NewConfigPersistence(dir)
	if err := restarted.EnsureInfrastructureMapTopologyTally(day35); err != nil {
		t.Fatalf("ensure day35: %v", err)
	}
	if _, avail, err := restarted.LoadInfrastructureMapTopologyTallySnapshot(day35, 30); err != nil || avail {
		t.Fatalf("day35 snapshot after restart = avail:%v err:%v, want avail:false err:nil (day15 deletion must persist)", avail, err)
	}
}

// Medium #1 regression: importing a config that transitions telemetryEnabled
// from false to true must release the root import consent fence before
// EnsureInfrastructureMapTopologyTallyIfConsented runs so the v1 tally file is
// initialized immediately instead of seeing ErrRootImportConsentFenceActive.
func TestImportedOptInInitializesTopologyTallyAfterConsentFence(t *testing.T) {
	srcDir := t.TempDir()
	srcP := config.NewConfigPersistence(srcDir)
	tr := true
	if err := srcP.SaveSystemSettings(config.SystemSettings{TelemetryEnabled: &tr}); err != nil {
		t.Fatalf("save source opt-in: %v", err)
	}
	exported, err := srcP.ExportConfig("test-import-passphrase-12345")
	if err != nil {
		t.Fatalf("ExportConfig: %v", err)
	}

	dstDir := t.TempDir()
	dstP := config.NewConfigPersistence(dstDir)
	fl := false
	if err := dstP.SaveSystemSettings(config.SystemSettings{TelemetryEnabled: &fl}); err != nil {
		t.Fatalf("save destination opt-out: %v", err)
	}
	const tallyFile = "infrastructure_map_topology_tally.json"
	if _, err := os.Stat(filepath.Join(dstDir, tallyFile)); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("expected no tally file while opted out, stat err=%v", err)
	}

	if err := dstP.ImportConfig(exported, "test-import-passphrase-12345"); err != nil {
		t.Fatalf("ImportConfig: %v", err)
	}
	if _, err := os.Stat(filepath.Join(dstDir, tallyFile)); err != nil {
		t.Fatalf("expected imported opt-in to initialize topology tally after consent fence release: %v", err)
	}
}

// High #7 + Medium #5 regression:
//  1. LoadInfrastructureMapTopologyTallySnapshotReadOnly rejects an in-memory
//     regressed older tally without creating a .degraded.json sidecar.
//  2. LoadInfrastructureMapTopologyTallySnapshotWithConsentGen writes zero
//     sidecar bytes on ENOENT once consent has been revoked.
func TestTopologySnapshotReadOnlyRegressionAndConsentGatedNoWriteAfterOptOut(t *testing.T) {
	dir := t.TempDir()
	p := config.NewConfigPersistence(dir)
	day1 := time.Date(2026, 12, 1, 12, 0, 0, 0, time.UTC)
	day2 := day1.AddDate(0, 0, 1)
	tr := true
	if err := p.SaveSystemSettings(config.SystemSettings{TelemetryEnabled: &tr}); err != nil {
		t.Fatalf("save opt-in: %v", err)
	}
	if err := p.EnsureInfrastructureMapTopologyTally(day1); err != nil {
		t.Fatalf("init tally: %v", err)
	}
	if err := p.RecordInfrastructureMapTopologyReadDay(day1, false, false, false); err != nil {
		t.Fatalf("record day1: %v", err)
	}
	const tallyFile = "infrastructure_map_topology_tally.json"
	const degradedFile = "infrastructure_map_topology_tally.degraded.json"
	tallyDay1Bytes, err := os.ReadFile(filepath.Join(dir, tallyFile))
	if err != nil {
		t.Fatalf("read day1 tally: %v", err)
	}
	if err := p.RecordInfrastructureMapTopologyReadDay(day2, true, false, false); err != nil {
		t.Fatalf("record day2: %v", err)
	}
	// Restore the older day1 tally over disk so in-memory high-water (day2) sees a regression.
	if err := os.WriteFile(filepath.Join(dir, tallyFile), tallyDay1Bytes, 0600); err != nil {
		t.Fatalf("restore older day1 tally: %v", err)
	}
	data, available, err := p.LoadInfrastructureMapTopologyTallySnapshotReadOnly(day2, 30)
	if err != nil {
		t.Fatalf("ReadOnly snapshot err: %v", err)
	}
	if available || data != nil {
		t.Fatalf("expected ReadOnly snapshot to reject regressed tally, got avail=%v data=%+v", available, data)
	}
	if _, err := os.Stat(filepath.Join(dir, degradedFile)); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("ReadOnly snapshot unexpectedly wrote degraded sidecar (stat err=%v)", err)
	}

	// Capture consent gen, opt out, remove tally, and verify consent-gated snapshot writes zero sidecar bytes.
	genBeforeOptOut := config.TelemetryConsentGeneration()
	fl := false
	if err := p.SaveSystemSettings(config.SystemSettings{TelemetryEnabled: &fl}); err != nil {
		t.Fatalf("save opt-out: %v", err)
	}
	if err := os.Remove(filepath.Join(dir, tallyFile)); err != nil {
		t.Fatalf("remove tally: %v", err)
	}
	_, availAfter, _ := p.LoadInfrastructureMapTopologyTallySnapshotWithConsentGen(day2, 30, genBeforeOptOut)
	if availAfter {
		t.Fatal("expected unavailable snapshot after opt-out")
	}
	p.WaitTopologyUncertaintyWrites()
	if _, err := os.Stat(filepath.Join(dir, degradedFile)); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("consent-gated snapshot wrote degraded sidecar after opt-out (stat err=%v)", err)
	}
}

// High #3 + High #4 regression: durable CommandsEnablePendingAuth survives
// HostMetadataStore.Set annotation saves and disk reloads until cleared.
func TestHostMetadataCommandsEnablePendingAuthSurvivesAnnotationsAndReload(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	store := config.NewHostMetadataStore(dir, nil)
	enabled := true
	if err := store.SetCommandsEnabledPendingAuth("host-1", &enabled, true); err != nil {
		t.Fatalf("SetCommandsEnabledPendingAuth(true): %v", err)
	}
	if err := store.Set("host-1", &config.HostMetadata{ID: "host-1", Description: "prod node", CommandsEnabled: &enabled}); err != nil {
		t.Fatalf("Set annotations: %v", err)
	}
	if meta := store.Get("host-1"); meta == nil || !meta.CommandsEnablePendingAuth {
		t.Fatalf("expected Set annotations to preserve CommandsEnablePendingAuth=true, got %+v", meta)
	}
	// Reload from disk to confirm crash/restart durability.
	reloaded := config.NewHostMetadataStore(dir, nil)
	if meta := reloaded.Get("host-1"); meta == nil || !meta.CommandsEnablePendingAuth {
		t.Fatalf("expected reloaded store to preserve CommandsEnablePendingAuth=true, got %+v", meta)
	}
	// High #1: DeleteUserMetadata must preserve CommandsEnablePendingAuth + token binding.
	if err := reloaded.SetCommandsEnabledPendingAuthForToken("host-1", &enabled, true, "tok-1", "hash-1"); err != nil {
		t.Fatalf("SetCommandsEnabledPendingAuthForToken: %v", err)
	}
	if err := reloaded.DeleteUserMetadata("host-1"); err != nil {
		t.Fatalf("DeleteUserMetadata: %v", err)
	}
	if meta := reloaded.Get("host-1"); meta == nil || !meta.CommandsEnablePendingAuth || meta.CommandsEnablePendingTokenID != "tok-1" || meta.CommandsEnablePendingTokenHash != "hash-1" {
		t.Fatalf("DeleteUserMetadata dropped pending auth binding: %+v", meta)
	}
	// High #2: Intervening operator PATCH (SetCommandsEnabled(false)) must NOT be
	// overwritten by a late FinalizeCommandsEnabledPendingAuth(..., true).
	disabled := false
	if err := reloaded.SetCommandsEnabled("host-1", &disabled); err != nil {
		t.Fatalf("operator disable: %v", err)
	}
	applied, err := reloaded.FinalizeCommandsEnabledPendingAuth("host-1", "tok-1", "hash-1", true)
	if err != nil {
		t.Fatalf("FinalizeCommandsEnabledPendingAuth after operator disable: %v", err)
	}
	if applied {
		t.Fatal("FinalizeCommandsEnabledPendingAuth unexpectedly overwrote intervening operator disable")
	}
	if meta := reloaded.Get("host-1"); meta == nil || meta.CommandsEnabled == nil || *meta.CommandsEnabled {
		t.Fatalf("expected operator disable (false) to remain intact, got %+v", meta)
	}
}

// Medium #4 regression: ReadOnly preview recovers on the first day AFTER a
// restored older tally's lost day ages out of the 30-day window.
func TestTopologySnapshotReadOnlyRecoversAfterLostDayAgesOut(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	p := config.NewConfigPersistence(dir)
	day1 := time.Date(2026, 12, 1, 12, 0, 0, 0, time.UTC)
	day2 := day1.AddDate(0, 0, 1)
	if err := p.EnsureInfrastructureMapTopologyTally(day1); err != nil {
		t.Fatalf("init tally: %v", err)
	}
	if err := p.RecordInfrastructureMapTopologyReadDay(day1, false, false, false); err != nil {
		t.Fatalf("record day1: %v", err)
	}
	day1Bytes, err := os.ReadFile(filepath.Join(dir, "infrastructure_map_topology_tally.json"))
	if err != nil {
		t.Fatalf("read day1 tally: %v", err)
	}
	if err := p.RecordInfrastructureMapTopologyReadDay(day2, true, false, false); err != nil {
		t.Fatalf("record day2: %v", err)
	}
	if err := os.WriteFile(filepath.Join(dir, "infrastructure_map_topology_tally.json"), day1Bytes, 0600); err != nil {
		t.Fatalf("restore day1 tally: %v", err)
	}
	// Day 2 + 29 days: day2 is still inside the 30-day window -> unavailable.
	if _, avail, err := p.LoadInfrastructureMapTopologyTallySnapshotReadOnly(day2.AddDate(0, 0, 29), 30); err != nil || avail {
		t.Fatalf("expected unavailable while lost day2 is still in window, avail=%v err=%v", avail, err)
	}
	// Day 2 + 30 days: startDay is day2+1, so lost day2 has aged out -> available!
	data, avail, err := p.LoadInfrastructureMapTopologyTallySnapshotReadOnly(day2.AddDate(0, 0, 30), 30)
	if err != nil || !avail || data == nil {
		t.Fatalf("expected ReadOnly snapshot to recover on first day after lost day2 aged out, avail=%v err=%v data=%+v", avail, err, data)
	}
}

// High #7 regression: ReportingActivitySnapshotReadOnly writes zero bytes on a
// fresh directory with absent reporting_activity.json.
func TestReportingActivitySnapshotReadOnlyWritesZeroBytesWhenAbsent(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	p := config.NewConfigPersistence(dir)
	summary, err := p.ReportingActivitySnapshotReadOnly(time.Date(2026, 12, 1, 12, 0, 0, 0, time.UTC))
	if err != nil {
		t.Fatalf("ReportingActivitySnapshotReadOnly: %v", err)
	}
	if summary.Available || summary.ObservationDays != 0 {
		t.Fatalf("expected unavailable zero summary when file absent, got %+v", summary)
	}
	if _, err := os.Stat(filepath.Join(dir, "reporting_activity.json")); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("ReportingActivitySnapshotReadOnly unexpectedly created reporting_activity.json (stat err=%v)", err)
	}
}

// High #4 + Medium #2 + Medium #3 regression:
//   - Operator disable after a crash before Phase 3 durably records the pending
//     token pin as superseded so the unapplied token cannot re-enable commands.
//   - PublicView() strips internal pending-auth credential verifiers and pins.
//   - Unbound legacy pending records cannot be promoted to enabled=true.
func TestHostMetadataSupersededPinPublicViewAndUnboundLegacyFailClosed(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	store := config.NewHostMetadataStore(dir, nil)
	enabled := true
	disabled := false

	// Phase 2 persisted pending enable bound to (tok-crash, hash-crash).
	if err := store.SetCommandsEnabledPendingAuthForToken("host-crash", &enabled, true, "tok-crash", "hash-crash"); err != nil {
		t.Fatalf("SetCommandsEnabledPendingAuthForToken: %v", err)
	}
	// Medium #3: PublicView strips pending auth hash and token ID.
	pub := store.Get("host-crash").PublicView()
	if pub.CommandsEnablePendingAuth || pub.CommandsEnablePendingTokenID != "" || pub.CommandsEnablePendingTokenHash != "" || len(pub.SupersededInstallTokenPins) != 0 {
		t.Fatalf("PublicView leaked internal pending auth fields: %+v", pub)
	}
	if pub.CommandsEnabled == nil || *pub.CommandsEnabled {
		t.Fatalf("PublicView should withhold pending CommandsEnabled as false, got %+v", pub.CommandsEnabled)
	}

	// Simulate restart between Phase 2 and Phase 3, followed by operator disable.
	restarted := config.NewHostMetadataStore(dir, nil)
	if err := restarted.SetCommandsEnabled("host-crash", &disabled); err != nil {
		t.Fatalf("operator disable after restart: %v", err)
	}
	if !restarted.IsInstallTokenSuperseded("host-crash", "tok-crash", "hash-crash") {
		t.Fatal("expected operator disable after restart to mark pending token as superseded")
	}
	// Reload once more to verify supersede pin survived persistence.
	restarted2 := config.NewHostMetadataStore(dir, nil)
	if !restarted2.IsInstallTokenSuperseded("host-crash", "tok-crash", "hash-crash") {
		t.Fatal("expected superseded token pin to survive disk reload")
	}

	// Medium #2: Legacy unbound pending record (empty ID/hash) refuses enabled=true promotion,
	// but allows fail-closed enabled=false clearance.
	if err := restarted2.SetCommandsEnabledPendingAuth("host-legacy", &enabled, true); err != nil {
		t.Fatalf("seed legacy unbound pending: %v", err)
	}
	if promoted, err := restarted2.FinalizeCommandsEnabledPendingAuth("host-legacy", "any-tok", "any-hash", true); err != nil || promoted {
		t.Fatalf("unbound legacy pending record must not promote to true: promoted=%v err=%v", promoted, err)
	}
	if cleared, err := restarted2.FinalizeCommandsEnabledPendingAuth("host-legacy", "", "", false); err != nil || !cleared {
		t.Fatalf("unbound legacy pending record should clear fail-closed: cleared=%v err=%v", cleared, err)
	}
}

// High #5 + High #6 regression:
// - ReportingActivitySnapshotWithConsentGen skips disk writes when consent gen is stale.
// - LoadAIConfigReadOnly does not rewrite legacy ai.enc on disk.
// - PatrolInvestigationTelemetryReadOnly does not rewrite ledger containing expired runs.
func TestReadOnlyPreviewAndConsentGatedReportingWriteZeroDiskBytes(t *testing.T) {
	dir := t.TempDir()
	p := config.NewConfigPersistence(dir)
	now := time.Date(2026, 12, 1, 12, 0, 0, 0, time.UTC)

	// 1. Stale consent gen must not create reporting_activity.json.
	genBefore := config.TelemetryConsentGeneration()
	fl := false
	if err := p.SaveSystemSettings(config.SystemSettings{TelemetryEnabled: &fl}); err != nil {
		t.Fatalf("opt out: %v", err)
	}
	if _, err := p.ReportingActivitySnapshotWithConsentGen(now, genBefore); err != nil {
		t.Fatalf("ReportingActivitySnapshotWithConsentGen: %v", err)
	}
	if _, err := os.Stat(filepath.Join(dir, "reporting_activity.json")); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("ReportingActivitySnapshotWithConsentGen wrote reporting_activity.json after opt-out (stat err=%v)", err)
	}

	// 2. LoadAIConfigReadOnly must not rewrite a legacy ai.enc file.
	legacyAIPath := filepath.Join(dir, "ai.enc")
	legacyAIContent := []byte(`{"enabled":true,"control_level":"suggest"}`)
	if err := os.WriteFile(legacyAIPath, legacyAIContent, 0o600); err != nil {
		t.Fatalf("seed legacy ai.enc: %v", err)
	}
	if _, err := p.LoadAIConfigReadOnly(); err != nil {
		t.Fatalf("LoadAIConfigReadOnly: %v", err)
	}
	afterAI, err := os.ReadFile(legacyAIPath)
	if err != nil {
		t.Fatalf("read legacy ai.enc: %v", err)
	}
	if string(afterAI) != string(legacyAIContent) {
		t.Fatalf("LoadAIConfigReadOnly rewrote legacy ai.enc on disk")
	}

	// 3. PatrolInvestigationTelemetryReadOnly must not rewrite an existing ledger with expired runs.
	ledgerPath := filepath.Join(dir, "patrol_investigation_telemetry.json")
	expiredLedger := []byte(`{"version":1,"observed_since":"2026-09-01T00:00:00Z","runs":{"aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa":{"completed_at":"2026-09-15T00:00:00Z","outcome":"resolved"}}}`)
	if err := os.WriteFile(ledgerPath, expiredLedger, 0o600); err != nil {
		t.Fatalf("seed expired patrol ledger: %v", err)
	}
	summary := p.PatrolInvestigationTelemetryReadOnly(now)
	if !summary.Available || summary.Runs != 0 {
		t.Fatalf("expected available ledger with 0 in-window runs, got %+v", summary)
	}
	afterLedger, err := os.ReadFile(ledgerPath)
	if err != nil {
		t.Fatalf("read patrol ledger: %v", err)
	}
	if string(afterLedger) != string(expiredLedger) {
		t.Fatalf("PatrolInvestigationTelemetryReadOnly rewrote expired patrol ledger on disk")
	}
}

// Medium #1 regression: deleting the primary topology tally while opted out,
// re-enabling telemetry, and immediately restarting (with NO intervening
// snapshot) must preserve the persisted history_lost_day so the restarted
// process reports available=false instead of an apparently healthy zero.
func TestTopologyReOptInAfterDeletionPersistsLossAcrossImmediateRestart(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	p1 := config.NewConfigPersistence(dir)
	day1 := time.Date(2026, 12, 1, 12, 0, 0, 0, time.UTC)
	tr := true
	fl := false
	if err := p1.SaveSystemSettings(config.SystemSettings{TelemetryEnabled: &tr}); err != nil {
		t.Fatalf("save opt-in: %v", err)
	}
	if err := p1.EnsureInfrastructureMapTopologyTally(day1); err != nil {
		t.Fatalf("init tally: %v", err)
	}
	if err := p1.RecordInfrastructureMapTopologyReadDay(day1, true, false, false); err != nil {
		t.Fatalf("record day1: %v", err)
	}
	// Opt out and delete the primary tally file while opted out.
	if err := p1.SaveSystemSettings(config.SystemSettings{TelemetryEnabled: &fl}); err != nil {
		t.Fatalf("save opt-out: %v", err)
	}
	if err := os.Remove(filepath.Join(dir, "infrastructure_map_topology_tally.json")); err != nil {
		t.Fatalf("remove tally: %v", err)
	}
	// Opt back in (recreates primary tally via EnsureInfrastructureMapTopologyTallyIfConsented).
	if err := p1.SaveSystemSettings(config.SystemSettings{TelemetryEnabled: &tr}); err != nil {
		t.Fatalf("re-opt-in: %v", err)
	}

	// Simulate an immediate cold restart (clearing process-wide in-memory state)
	// with a brand-new ConfigPersistence and NO intervening snapshot.
	config.ResetTopologyRuntimeStateForDir(dir)
	p2 := config.NewConfigPersistence(dir)
	_, avail, err := p2.LoadInfrastructureMapTopologyTallySnapshot(day1, 30)
	if err != nil {
		t.Fatalf("restarted snapshot err: %v", err)
	}
	if avail {
		t.Fatal("restarted process reported available=true after deletion during opt-out + re-opt-in")
	}
}

// High #7 + High #8 regression: read-only SSO and AI findings loaders must
// never migrate legacy oidc.enc -> sso.enc or rewrite legacy ai_findings.json.
func TestReadOnlySSOAndAIFindingsLeaveLegacyFilesUntouched(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	p := config.NewConfigPersistence(dir)

	// 1. Seed legacy oidc.enc; LoadSSOConfigReadOnly must NOT create sso.enc.
	legacyOIDC := []byte(`{"enabled":true,"issuer_url":"https://idp.example.com","client_id":"cid","client_secret":"sec"}`)
	oidcPath := filepath.Join(dir, "oidc.enc")
	if err := os.WriteFile(oidcPath, legacyOIDC, 0o600); err != nil {
		t.Fatalf("seed oidc.enc: %v", err)
	}
	if _, err := p.LoadSSOConfigReadOnly(); err != nil {
		t.Fatalf("LoadSSOConfigReadOnly: %v", err)
	}
	if _, err := os.Stat(filepath.Join(dir, "sso.enc")); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("LoadSSOConfigReadOnly unexpectedly created sso.enc (stat err=%v)", err)
	}

	// 2. Seed legacy v3 plaintext ai_findings.json; LoadAIFindingsReadOnly must NOT rewrite it.
	legacyFindings := []byte(`{"version":3,"findings":{},"suppression_rules":{}}`)
	findingsPath := filepath.Join(dir, "ai_findings.json")
	if err := os.WriteFile(findingsPath, legacyFindings, 0o600); err != nil {
		t.Fatalf("seed ai_findings.json: %v", err)
	}
	if _, err := p.LoadAIFindingsReadOnly(); err != nil {
		t.Fatalf("LoadAIFindingsReadOnly: %v", err)
	}
	afterFindings, err := os.ReadFile(findingsPath)
	if err != nil {
		t.Fatalf("read ai_findings.json: %v", err)
	}
	if string(afterFindings) != string(legacyFindings) {
		t.Fatalf("LoadAIFindingsReadOnly rewrote legacy ai_findings.json on disk")
	}
}

// High #4 regression: atomic BeginInstallTokenCommandsEnablePendingAuth refuses
// to reinstall pending auth for a token that an operator already superseded.
func TestBeginInstallTokenCommandsEnablePendingAuthRejectsSupersededToken(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	store := config.NewHostMetadataStore(dir, nil)
	enabled := true
	disabled := false
	if err := store.SetCommandsEnabledPendingAuthForToken("host-atom", &enabled, true, "tok-a", "hash-a"); err != nil {
		t.Fatalf("seed pending: %v", err)
	}
	if err := store.SetCommandsEnabled("host-atom", &disabled); err != nil {
		t.Fatalf("operator disable: %v", err)
	}
	superseded, err := store.BeginInstallTokenCommandsEnablePendingAuth("host-atom", true, "tok-a", "hash-a")
	if err != nil {
		t.Fatalf("BeginInstallTokenCommandsEnablePendingAuth: %v", err)
	}
	if !superseded {
		t.Fatal("expected superseded=true for operator-overridden token")
	}
	meta := store.Get("host-atom")
	if meta == nil || meta.CommandsEnablePendingAuth || meta.CommandsEnabled == nil || *meta.CommandsEnabled {
		t.Fatalf("superseded token unexpectedly overwrote operator disable: %+v", meta)
	}
}

func TestRound33_Regressions(t *testing.T) {
	t.Parallel()
	t.Run("High1_UnrelatedUpdateSystemSettingsPreservesConsentImportFence", func(t *testing.T) {
		dir := t.TempDir()
		p := config.NewConfigPersistence(dir)
		disabled := false
		if err := p.SaveSystemSettings(config.SystemSettings{TelemetryEnabled: &disabled}); err != nil {
			t.Fatalf("SaveSystemSettings: %v", err)
		}
		// Simulate an interrupted/failed import leaving system.json.import_in_progress on disk
		// and even removing system.json.
		if err := os.Remove(filepath.Join(dir, "system.json")); err != nil {
			t.Fatalf("remove system.json: %v", err)
		}
		fencePath := filepath.Join(dir, "system.json.import_in_progress")
		if err := os.WriteFile(fencePath, []byte("import_in_progress\n"), 0o600); err != nil {
			t.Fatalf("write fence: %v", err)
		}

		// Unrelated settings update (e.g. changing log level) must NOT clear the fence.
		if _, err := p.UpdateSystemSettings(func(s *config.SystemSettings) error {
			s.LogLevel = "debug"
			return nil
		}); err != nil {
			t.Fatalf("UpdateSystemSettings(LogLevel): %v", err)
		}
		if !p.HasDurableRootConsentImportFence() {
			t.Fatalf("expected unrelated UpdateSystemSettings to preserve system.json.import_in_progress")
		}
		if _, err := p.LoadSystemSettingsForConsent(); err == nil {
			t.Fatalf("expected LoadSystemSettingsForConsent to stay fail-closed while fence is active")
		}

		// Explicit telemetry preference update clears the fence cleanly.
		enabled := true
		if _, _, err := p.UpdateSystemSettingsWithConsentGenerationOptions(func(s *config.SystemSettings) error {
			s.TelemetryEnabled = &enabled
			return nil
		}, true); err != nil {
			t.Fatalf("UpdateSystemSettingsWithConsentGenerationOptions: %v", err)
		}
		if p.HasDurableRootConsentImportFence() {
			t.Fatalf("expected explicit telemetry save to clear system.json.import_in_progress")
		}
	})

	t.Run("High4_RetiredHostMetadataStoreCannotUndoReplacementDisable", func(t *testing.T) {
		dir := t.TempDir()
		oldStore := config.NewHostMetadataStore(dir, nil)
		superseded, err := oldStore.BeginInstallTokenCommandsEnablePendingAuth("host-r33", true, "tok-1", "hash-1")
		if err != nil || superseded {
			t.Fatalf("BeginInstallTokenCommandsEnablePendingAuth: superseded=%v err=%v", superseded, err)
		}

		// Replacement monitor opens a second HostMetadataStore against the same dataPath.
		newStore := config.NewHostMetadataStore(dir, nil)
		disabled := false
		if err := newStore.SetCommandsEnabled("host-r33", &disabled); err != nil {
			t.Fatalf("replacement SetCommandsEnabled(false): %v", err)
		}

		// Retired monitor tries to finalize pending auth OR re-begin pending auth.
		finalized, err := oldStore.FinalizeCommandsEnabledPendingAuth("host-r33", "tok-1", "hash-1", true)
		if err != nil {
			t.Fatalf("retired FinalizeCommandsEnabledPendingAuth err: %v", err)
		}
		if finalized {
			t.Fatalf("retired monitor must NOT finalize pending auth after replacement disabled commands")
		}
		supersededAgain, err := oldStore.BeginInstallTokenCommandsEnablePendingAuth("host-r33", true, "tok-1", "hash-1")
		if err != nil {
			t.Fatalf("retired BeginInstallTokenCommandsEnablePendingAuth err: %v", err)
		}
		if !supersededAgain {
			t.Fatalf("retired monitor must observe superseded pin written by replacement monitor")
		}

		verify := config.NewHostMetadataStore(dir, nil)
		meta := verify.Get("host-r33")
		if meta == nil || meta.CommandsEnabled == nil || *meta.CommandsEnabled {
			t.Fatalf("expected CommandsEnabled=false to stay intact, got %+v", meta)
		}
		if !verify.IsInstallTokenSuperseded("host-r33", "tok-1", "hash-1") {
			t.Fatalf("expected superseded pin to remain persisted")
		}
	})

	t.Run("High6_LoadAIFindingsReadOnlyDoesNotRewriteV1V2V3OrPlaintextV4", func(t *testing.T) {
		for _, tc := range []struct {
			ver string
			raw string
		}{
			{"1", `{"version":1,"findings":{"f1":{"id":"f1","severity":"warning"}},"suppression_rules":{}}`},
			{"2", `{"version":2,"findings":{"f1":{"id":"f1","severity":"warning"}},"suppression_rules":{}}`},
			{"3", `{"version":3,"findings":{"f1":{"id":"f1","severity":"warning"}},"suppression_rules":{}}`},
			{"4", `{"version":4,"findings":{"f1":{"id":"f1","severity":"warning"}},"suppression_rules":{}}`},
		} {
			ver := tc.ver
			dir := t.TempDir()
			p := config.NewConfigPersistence(dir)
			findingsPath := filepath.Join(dir, "ai_findings.json")
			raw := []byte(tc.raw)
			if err := os.WriteFile(findingsPath, raw, 0o600); err != nil {
				t.Fatalf("write v%s findings: %v", ver, err)
			}
			got, err := p.LoadAIFindingsReadOnly()
			if err != nil {
				t.Fatalf("LoadAIFindingsReadOnly(v%s): %v", ver, err)
			}
			if got == nil {
				t.Fatalf("LoadAIFindingsReadOnly(v%s) returned nil", ver)
			}
			after, err := os.ReadFile(findingsPath)
			if err != nil {
				t.Fatalf("read after v%s: %v", ver, err)
			}
			if string(after) != string(raw) {
				t.Fatalf("LoadAIFindingsReadOnly rewrote v%s ai_findings.json", ver)
			}
		}
	})

	t.Run("Medium3_ReOptInOntoRestoredOlderTallyPersistsLossBeforeRestart", func(t *testing.T) {
		dir := t.TempDir()
		p := config.NewConfigPersistence(dir)
		enabled := true
		disabled := false
		if err := p.SaveSystemSettings(config.SystemSettings{TelemetryEnabled: &enabled}); err != nil {
			t.Fatalf("opt-in: %v", err)
		}
		day1 := time.Date(2026, 11, 25, 10, 0, 0, 0, time.UTC)
		day2 := time.Date(2026, 11, 26, 10, 0, 0, 0, time.UTC)
		if err := p.EnsureInfrastructureMapTopologyTallyIfConsented(day1); err != nil {
			t.Fatalf("ensure day1: %v", err)
		}
		if err := p.RecordInfrastructureMapTopologyReadDay(day1, true, false, false); err != nil {
			t.Fatalf("record day1: %v", err)
		}
		tallyPath := filepath.Join(dir, "infrastructure_map_topology_tally.json")
		olderJSON, err := os.ReadFile(tallyPath)
		if err != nil {
			t.Fatalf("snapshot day1 tally: %v", err)
		}
		if err := p.RecordInfrastructureMapTopologyReadDay(day2, true, false, false); err != nil {
			t.Fatalf("record day2: %v", err)
		}

		// Opt out, restore older primary tally, then re-opt-in.
		if err := p.SaveSystemSettings(config.SystemSettings{TelemetryEnabled: &disabled}); err != nil {
			t.Fatalf("opt-out: %v", err)
		}
		if err := os.WriteFile(tallyPath, olderJSON, 0o600); err != nil {
			t.Fatalf("write older tally: %v", err)
		}
		if err := p.SaveSystemSettings(config.SystemSettings{TelemetryEnabled: &enabled}); err != nil {
			t.Fatalf("re-opt-in: %v", err)
		}
		if err := p.EnsureInfrastructureMapTopologyTallyIfConsented(day2); err != nil {
			t.Fatalf("re-ensure: %v", err)
		}

		// Simulate immediate cold process restart (clearing process-wide in-memory state) BEFORE any snapshot ran.
		config.ResetTopologyRuntimeStateForDir(dir)
		restarted := config.NewConfigPersistence(dir)
		_, available, err := restarted.LoadInfrastructureMapTopologyTallySnapshot(day2, 30)
		if err != nil {
			t.Fatalf("snapshot after restart: %v", err)
		}
		if available {
			t.Fatalf("expected restored older tally regression to persist across immediate restart (available=false)")
		}
	})
}

func TestRound34_Regressions(t *testing.T) {
	t.Parallel()
	t.Run("High1_SetAndDeleteUserMetadataShareLockAndPreserveReplacementDisable", func(t *testing.T) {
		dir := t.TempDir()
		oldStore := config.NewHostMetadataStore(dir, nil)
		superseded, err := oldStore.BeginInstallTokenCommandsEnablePendingAuth("host-r34", true, "tok-r34", "hash-r34")
		if err != nil || superseded {
			t.Fatalf("BeginInstallTokenCommandsEnablePendingAuth: superseded=%v err=%v", superseded, err)
		}

		// Replacement monitor disables commands (recording superseded pin).
		newStore := config.NewHostMetadataStore(dir, nil)
		disabled := false
		if err := newStore.SetCommandsEnabled("host-r34", &disabled); err != nil {
			t.Fatalf("replacement SetCommandsEnabled(false): %v", err)
		}

		// Old store edits user annotations on a DIFFERENT host AND on host-r34.
		if err := oldStore.SetUserMetadata("other-host", &config.HostMetadata{Description: "note"}); err != nil {
			t.Fatalf("oldStore SetUserMetadata(other-host): %v", err)
		}
		if err := oldStore.DeleteUserMetadata("host-r34"); err != nil {
			t.Fatalf("oldStore DeleteUserMetadata(host-r34): %v", err)
		}

		verify := config.NewHostMetadataStore(dir, nil)
		meta := verify.Get("host-r34")
		if meta == nil || meta.CommandsEnabled == nil || *meta.CommandsEnabled {
			t.Fatalf("annotation edit undid replacement command disable: %+v", meta)
		}
		if !verify.IsInstallTokenSuperseded("host-r34", "tok-r34", "hash-r34") {
			t.Fatalf("annotation edit erased superseded install-token pin")
		}
	})

	t.Run("High2_FailedRefreshFailsClosedForPolicyAndSupersededCheck", func(t *testing.T) {
		dir := t.TempDir()
		oldStore := config.NewHostMetadataStore(dir, nil)
		enabled := true
		if err := oldStore.SetCommandsEnabled("host-r34-fail", &enabled); err != nil {
			t.Fatalf("initial enable: %v", err)
		}
		newStore := config.NewHostMetadataStore(dir, nil)
		disabled := false
		if err := newStore.SetCommandsEnabled("host-r34-fail", &disabled); err != nil {
			t.Fatalf("replacement disable: %v", err)
		}
		// Corrupt host_metadata.json so oldStore's refresh fails.
		if err := os.WriteFile(filepath.Join(dir, "host_metadata.json"), []byte("{not-json"), 0o600); err != nil {
			t.Fatalf("corrupt host_metadata.json: %v", err)
		}
		if _, err := oldStore.GetChecked("host-r34-fail"); err == nil {
			t.Fatalf("expected GetChecked to return error on failed refresh")
		}
		if !oldStore.IsInstallTokenSuperseded("host-r34-fail", "tok-x", "hash-x") {
			t.Fatalf("expected IsInstallTokenSuperseded to fail closed (true) on failed refresh")
		}
	})

	t.Run("Medium1_TwoPersistenceHandlesShareTopologyHighWaterAcrossImportOptIn", func(t *testing.T) {
		dir := t.TempDir()
		config.ResetTopologyRuntimeStateForDir(dir)
		routerHandle := config.NewConfigPersistence(dir)
		importHandle := config.NewConfigPersistence(dir)

		enabled := true
		disabled := false
		if err := routerHandle.SaveSystemSettings(config.SystemSettings{TelemetryEnabled: &enabled}); err != nil {
			t.Fatalf("opt-in: %v", err)
		}
		day1 := time.Date(2026, 11, 25, 10, 0, 0, 0, time.UTC)
		day2 := time.Date(2026, 11, 26, 10, 0, 0, 0, time.UTC)
		if err := routerHandle.EnsureInfrastructureMapTopologyTallyIfConsented(day1); err != nil {
			t.Fatalf("ensure day1: %v", err)
		}
		if err := routerHandle.RecordInfrastructureMapTopologyReadDay(day1, true, false, false); err != nil {
			t.Fatalf("record day1: %v", err)
		}
		tallyPath := filepath.Join(dir, "infrastructure_map_topology_tally.json")
		olderJSON, err := os.ReadFile(tallyPath)
		if err != nil {
			t.Fatalf("read day1 tally: %v", err)
		}
		if err := routerHandle.RecordInfrastructureMapTopologyReadDay(day2, true, false, false); err != nil {
			t.Fatalf("record day2: %v", err)
		}

		// Opt out, restore older day1 tally, then re-opt-in through the SECOND handle (importer).
		if err := importHandle.SaveSystemSettings(config.SystemSettings{TelemetryEnabled: &disabled}); err != nil {
			t.Fatalf("opt-out: %v", err)
		}
		if err := os.WriteFile(tallyPath, olderJSON, 0o600); err != nil {
			t.Fatalf("restore older tally: %v", err)
		}
		if err := importHandle.SaveSystemSettings(config.SystemSettings{TelemetryEnabled: &enabled}); err != nil {
			t.Fatalf("re-opt-in via importHandle: %v", err)
		}
		if err := importHandle.EnsureInfrastructureMapTopologyTallyIfConsented(day2); err != nil {
			t.Fatalf("re-ensure via importHandle: %v", err)
		}

		// Cold restart (clear all in-memory state) -> must observe persisted regression on disk!
		config.ResetTopologyRuntimeStateForDir(dir)
		restarted := config.NewConfigPersistence(dir)
		_, available, err := restarted.LoadInfrastructureMapTopologyTallySnapshot(day2, 30)
		if err != nil {
			t.Fatalf("restarted snapshot: %v", err)
		}
		if available {
			t.Fatalf("expected second handle to observe router handle high-water regression and persist it across restart")
		}
	})

	t.Run("Medium2_ReOptInPreservesOriginalLossDateForAlreadyObservedDeletion", func(t *testing.T) {
		dir := t.TempDir()
		config.ResetTopologyRuntimeStateForDir(dir)
		p := config.NewConfigPersistence(dir)
		enabled := true
		disabled := false
		if err := p.SaveSystemSettings(config.SystemSettings{TelemetryEnabled: &enabled}); err != nil {
			t.Fatalf("opt-in: %v", err)
		}
		day1 := time.Date(2026, 11, 1, 10, 0, 0, 0, time.UTC)
		day5 := time.Date(2026, 11, 5, 10, 0, 0, 0, time.UTC)
		day20 := time.Date(2026, 11, 20, 10, 0, 0, 0, time.UTC)
		day36 := time.Date(2026, 12, 6, 10, 0, 0, 0, time.UTC) // >30d after day5, <30d after day20!

		if err := p.EnsureInfrastructureMapTopologyTallyIfConsented(day1); err != nil {
			t.Fatalf("ensure: %v", err)
		}
		if err := p.RecordInfrastructureMapTopologyReadDay(day1, true, false, false); err != nil {
			t.Fatalf("record day1: %v", err)
		}
		// Delete primary tally on day5 and observe the deletion while opted in.
		if err := os.Remove(filepath.Join(dir, "infrastructure_map_topology_tally.json")); err != nil {
			t.Fatalf("remove primary: %v", err)
		}
		if _, avail, err := p.LoadInfrastructureMapTopologyTallySnapshot(day5, 30); err == nil || avail {
			t.Fatalf("day5 missing snapshot expected unavailable+ENOENT, avail=%v err=%v", avail, err)
		}

		// Opt out on day5, keep primary absent, then re-opt-in on day20.
		if err := p.SaveSystemSettings(config.SystemSettings{TelemetryEnabled: &disabled}); err != nil {
			t.Fatalf("opt-out: %v", err)
		}
		if err := p.SaveSystemSettings(config.SystemSettings{TelemetryEnabled: &enabled}); err != nil {
			t.Fatalf("re-opt-in: %v", err)
		}
		if err := p.EnsureInfrastructureMapTopologyTallyIfConsented(day20); err != nil {
			t.Fatalf("re-ensure day20: %v", err)
		}

		// By day36 (>30 days after day5, but only 16 days after day20), the day5
		// loss must have aged out so availability is restored (not suppressed until day50!).
		config.ResetTopologyRuntimeStateForDir(dir)
		restarted := config.NewConfigPersistence(dir)
		_, avail36, err := restarted.LoadInfrastructureMapTopologyTallySnapshot(day36, 30)
		if err != nil {
			t.Fatalf("day36 snapshot: %v", err)
		}
		if !avail36 {
			t.Fatalf("expected day5 loss date to be preserved (aged out by day36) instead of restarted at day20")
		}
	})
}

func TestRound35_FailedSidecarWriteThenSecondHandleRecoveryAndColdRestart(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	day0 := time.Date(2026, 7, 1, 12, 0, 0, 0, time.UTC)

	faultFS := &controllableTopologyFS{failTargetSuffix: "infrastructure_map_topology_degraded.json"}
	p1 := config.NewConfigPersistence(dir)
	p1.SetFileSystem(faultFS)
	if err := p1.EnsureInfrastructureMapTopologyTally(day0); err != nil {
		t.Fatalf("p1 ensure day0: %v", err)
	}
	if err := p1.RecordInfrastructureMapTopologyReadDay(day0, true, false, false); err != nil {
		t.Fatalf("p1 record day0: %v", err)
	}

	// Delete primary tally and inject a write failure for the degraded sidecar.
	tallyPath := filepath.Join(dir, "infrastructure_map_topology_tally.json")
	if err := os.Remove(tallyPath); err != nil {
		t.Fatalf("remove primary tally: %v", err)
	}
	faultFS.mu.Lock()
	faultFS.failRename = true
	faultFS.mu.Unlock()

	if _, avail, err := p1.LoadInfrastructureMapTopologyTallySnapshot(day0, 30); err == nil || avail {
		t.Fatalf("expected degraded/missing snapshot failure on p1: avail=%v err=%v", avail, err)
	}

	// Volume recovers; a second handle sharing the process high-water state
	// ensures the tally. Because the earlier sidecar write failed, p2 must
	// durably record the loss date before recreating the empty primary tally.
	p2 := config.NewConfigPersistence(dir)
	if err := p2.EnsureInfrastructureMapTopologyTally(day0); err != nil {
		t.Fatalf("p2 ensure after recovery: %v", err)
	}

	// Cold restart: clear all process runtime state and load with a fresh handle.
	config.ResetTopologyRuntimeStateForDir(dir)
	p3 := config.NewConfigPersistence(dir)
	if _, avail, err := p3.LoadInfrastructureMapTopologyTallySnapshot(day0, 30); err != nil || avail {
		t.Fatalf("cold restart after failed sidecar write must report available=false, got avail=%v err=%v", avail, err)
	}
}

// Medium #5 regression: oversized (> 1 MiB) primary or degraded topology tally
// files must be rejected by the bounded reader and report available=false.
func TestRound37_OversizedTopologyTallyAndDegradedFilesRejected(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	p := config.NewConfigPersistence(dir)
	day0 := time.Date(2026, 12, 1, 12, 0, 0, 0, time.UTC)

	oversized := bytes.Repeat([]byte("{"), (1<<20)+64)
	tallyPath := filepath.Join(dir, "infrastructure_map_topology_tally.json")
	if err := os.WriteFile(tallyPath, oversized, 0o600); err != nil {
		t.Fatalf("write oversized tally: %v", err)
	}
	if _, avail, err := p.LoadInfrastructureMapTopologyTallySnapshot(day0, 30); err == nil || avail {
		t.Fatalf("expected oversized primary tally to be rejected with available=false, got avail=%v err=%v", avail, err)
	}

	// Valid primary tally + oversized degraded tally must also report unavailable.
	if err := os.Remove(tallyPath); err != nil {
		t.Fatalf("remove oversized tally: %v", err)
	}
	config.ResetTopologyRuntimeStateForDir(dir)
	if err := p.EnsureInfrastructureMapTopologyTally(day0); err != nil {
		t.Fatalf("EnsureInfrastructureMapTopologyTally: %v", err)
	}
	degradedPath := filepath.Join(dir, "infrastructure_map_topology_tally.degraded.json")
	if err := os.WriteFile(degradedPath, oversized, 0o600); err != nil {
		t.Fatalf("write oversized degraded tally: %v", err)
	}
	config.ResetTopologyRuntimeStateForDir(dir)
	if _, avail, err := p.LoadInfrastructureMapTopologyTallySnapshot(day0, 30); err != nil || avail {
		t.Fatalf("expected oversized degraded tally to be rejected with available=false, got avail=%v err=%v", avail, err)
	}
}
