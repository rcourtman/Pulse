package metrics

import (
	"bytes"
	"context"
	"database/sql"
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"syscall"
	"testing"
	"time"

	pdb "github.com/rcourtman/pulse-go-rewrite/pkg/db"
	"github.com/rs/zerolog"
	"github.com/rs/zerolog/log"
)

func TestDefaultConfigUsesLargerWriteBuffer(t *testing.T) {
	t.Parallel()
	cfg := DefaultConfig("/tmp/pulse")
	if cfg.WriteBufferSize != 25000 {
		t.Fatalf("WriteBufferSize = %d, want 25000", cfg.WriteBufferSize)
	}
	if 2*cfg.WriteBufferSize >= maxQueuedSamples {
		t.Fatalf("two full buffers (%d samples) leave no room in the queue budget %d", 2*cfg.WriteBufferSize, maxQueuedSamples)
	}
	if cfg.FlushInterval != 60*time.Second {
		t.Fatalf("FlushInterval = %v, want 60s", cfg.FlushInterval)
	}
	if cfg.RollupInterval != defaultRollupInterval {
		t.Fatalf("RollupInterval = %v, want %v", cfg.RollupInterval, defaultRollupInterval)
	}
}

func TestNormalizeRollupInterval(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name         string
		interval     time.Duration
		rawRetention time.Duration
		want         time.Duration
	}{
		{
			name:         "default",
			interval:     0,
			rawRetention: 2 * time.Hour,
			want:         defaultRollupInterval,
		},
		{
			name:         "minimum",
			interval:     time.Minute,
			rawRetention: 2 * time.Hour,
			want:         minRollupInterval,
		},
		{
			name:         "configured",
			interval:     30 * time.Minute,
			rawRetention: 2 * time.Hour,
			want:         30 * time.Minute,
		},
		{
			name:         "bounded by raw retention",
			interval:     3 * time.Hour,
			rawRetention: 2 * time.Hour,
			want:         time.Hour,
		},
		{
			name:         "no raw retention bound",
			interval:     2 * time.Hour,
			rawRetention: 0,
			want:         2 * time.Hour,
		},
		{
			name:         "short raw retention still honors minimum",
			interval:     20 * time.Minute,
			rawRetention: 6 * time.Minute,
			want:         minRollupInterval,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := normalizeRollupInterval(tt.interval, tt.rawRetention); got != tt.want {
				t.Fatalf("normalizeRollupInterval(%v, %v) = %v, want %v", tt.interval, tt.rawRetention, got, tt.want)
			}
		})
	}
}

func TestStoreCoalesceQueuedBatches(t *testing.T) {
	t.Parallel()
	store := &Store{
		writeCh: make(chan writeRequest, 4),
	}

	initial := writeRequest{
		metrics: []bufferedMetric{
			{resourceType: "vm", resourceID: "vm-1", metricType: "cpu", value: 10},
		},
	}
	store.writeCh <- writeRequest{metrics: []bufferedMetric{
		{resourceType: "vm", resourceID: "vm-1", metricType: "memory", value: 20},
	}}
	store.writeCh <- writeRequest{metrics: []bufferedMetric{
		{resourceType: "vm", resourceID: "vm-2", metricType: "cpu", value: 30},
	}}

	combined := store.coalesceQueuedRequests(initial)
	if len(combined) != 3 {
		t.Fatalf("expected 3 combined requests, got %d", len(combined))
	}
	totalMetrics := 0
	for _, req := range combined {
		totalMetrics += len(req.metrics)
	}
	if totalMetrics != 3 {
		t.Fatalf("expected 3 combined metrics, got %d", totalMetrics)
	}
	if len(store.writeCh) != 0 {
		t.Fatalf("expected queued batches to be drained, got %d remaining", len(store.writeCh))
	}
}

func TestStoreWriteBatchSync(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	store, err := NewStore(DefaultConfig(dir))
	if err != nil {
		t.Fatalf("NewStore returned error: %v", err)
	}
	defer store.Close()

	ts := time.Now().UTC().Truncate(time.Second)
	metrics := []WriteMetric{
		{ResourceType: "vm", ResourceID: "v1", MetricType: "cpu", Value: 10.0, Timestamp: ts, Tier: TierRaw},
		{ResourceType: "vm", ResourceID: "v1", MetricType: "mem", Value: 50.0, Timestamp: ts, Tier: TierRaw},
	}

	store.WriteBatchSync(metrics)

	// Verify data was written
	points, err := store.Query("vm", "v1", "cpu", ts.Add(-time.Second), ts.Add(time.Second), 0)
	if err != nil {
		t.Fatalf("Query failed: %v", err)
	}
	if len(points) != 1 || points[0].Value != 10.0 {
		t.Fatalf("expected 1 point with value 10.0, got %v", points)
	}
}

func TestStoreWriteBatchSyncSerializesConcurrentPollers(t *testing.T) {
	t.Parallel()
	store, err := NewStore(DefaultConfig(t.TempDir()))
	if err != nil {
		t.Fatalf("NewStore: %v", err)
	}
	defer store.Close()
	if err := store.WaitForMaintenance(10 * time.Second); err != nil {
		t.Fatalf("WaitForMaintenance: %v", err)
	}

	// Hold SQLite's WAL writer lock while several platform pollers submit
	// synchronous batches. Only the store's single ingestion worker should
	// wait on a database connection; callers must queue before the pool instead
	// of consuming every reader connection with competing write transactions.
	blockingTx, err := store.db.Begin()
	if err != nil {
		t.Fatalf("begin blocking transaction: %v", err)
	}
	if _, err := blockingTx.Exec(`
		INSERT INTO metrics (resource_type, resource_id, metric_type, value, timestamp, tier)
		VALUES ('node', 'blocker', 'cpu', 1, ?, 'raw')
	`, time.Now().UTC().Unix()); err != nil {
		_ = blockingTx.Rollback()
		t.Fatalf("lock WAL writer: %v", err)
	}

	const pollers = 8
	start := make(chan struct{})
	done := make(chan struct{}, pollers)
	base := time.Now().UTC().Truncate(time.Second)
	for i := 0; i < pollers; i++ {
		i := i
		go func() {
			<-start
			store.WriteBatchSync([]WriteMetric{{
				ResourceType: "node",
				ResourceID:   "poller-" + strconv.Itoa(i),
				MetricType:   "cpu",
				Value:        float64(i),
				Timestamp:    base,
				Tier:         TierRaw,
			}})
			done <- struct{}{}
		}()
	}
	close(start)

	maxInUse := 0
	observationDeadline := time.Now().Add(750 * time.Millisecond)
	for time.Now().Before(observationDeadline) {
		if inUse := store.db.DB.Stats().InUse; inUse > maxInUse {
			maxInUse = inUse
		}
		time.Sleep(5 * time.Millisecond)
	}

	if err := blockingTx.Rollback(); err != nil {
		t.Fatalf("release WAL writer: %v", err)
	}
	for i := 0; i < pollers; i++ {
		select {
		case <-done:
		case <-time.After(10 * time.Second):
			t.Fatal("concurrent synchronous metrics writes did not drain")
		}
	}

	if maxInUse > 2 {
		t.Fatalf("concurrent writers consumed %d database connections, want at most blocker plus one ingestion worker", maxInUse)
	}

	var persisted int
	if err := store.db.QueryRow(`
		SELECT COUNT(*)
		FROM metrics
		WHERE resource_type = 'node' AND resource_id LIKE 'poller-%'
	`).Scan(&persisted); err != nil {
		t.Fatalf("count persisted poller metrics: %v", err)
	}
	if persisted != pollers {
		t.Fatalf("persisted poller metrics = %d, want %d", persisted, pollers)
	}
}

func TestStoreWriteBatchUpsertsDuplicateRawMetric(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	cfg := DefaultConfig(dir)
	cfg.DBPath = filepath.Join(dir, "metrics-duplicates.db")
	cfg.FlushInterval = time.Hour

	store, err := NewStore(cfg)
	if err != nil {
		t.Fatalf("NewStore returned error: %v", err)
	}
	defer store.Close()

	ts := time.Now().UTC().Truncate(time.Second)
	store.writeBatch([]bufferedMetric{
		{resourceType: "agent", resourceID: "host-1", metricType: "memory", value: 42, timestamp: ts, tier: TierRaw},
		{resourceType: "agent", resourceID: "host-1", metricType: "memory", value: 55, timestamp: ts, tier: TierRaw},
	})

	points, err := store.Query("agent", "host-1", "memory", ts.Add(-time.Second), ts.Add(time.Second), 0)
	if err != nil {
		t.Fatalf("Query returned error: %v", err)
	}
	if len(points) != 1 {
		t.Fatalf("expected duplicate timestamp to collapse to one point, got %+v", points)
	}
	if points[0].Value != 55 {
		t.Fatalf("expected latest duplicate value to win, got %+v", points[0])
	}
}

func TestCoalesceMetricBatchReducesPreSQLCardinalityAndPreservesLatestValue(t *testing.T) {
	t.Parallel()
	ts := time.Unix(1700000000, 123)
	batch := []bufferedMetric{
		{resourceType: "agent", resourceID: "host-1", metricType: "cpu", value: 10, timestamp: ts, tier: TierRaw},
		{resourceType: "agent", resourceID: "host-1", metricType: "cpu", value: 20, timestamp: ts.Add(500 * time.Millisecond), tier: TierRaw},
		{resourceType: "agent", resourceID: "host-1", metricType: "memory", value: 30, timestamp: ts, tier: TierRaw},
		{resourceType: "agent", resourceID: "host-1", metricType: "cpu", value: 40, timestamp: ts, tier: TierMinute},
		{resourceType: "agent", resourceID: "host-1", metricType: "cpu", value: 50, timestamp: ts.Add(time.Second), tier: TierRaw},
	}

	coalesced := coalesceMetricBatch(batch)
	if len(coalesced) != 4 {
		t.Fatalf("expected pre-SQL batch cardinality to drop from %d to 4, got %d: %+v", len(batch), len(coalesced), coalesced)
	}

	foundRawCPU := false
	for _, metric := range coalesced {
		if metric.resourceType == "agent" &&
			metric.resourceID == "host-1" &&
			metric.metricType == "cpu" &&
			metric.timestamp.Unix() == ts.Unix() &&
			metric.tier == TierRaw {
			foundRawCPU = true
			if metric.value != 20 {
				t.Fatalf("expected latest duplicate raw CPU value to win before SQL execution, got %+v", metric)
			}
		}
	}
	if !foundRawCPU {
		t.Fatalf("expected coalesced batch to retain raw CPU sample: %+v", coalesced)
	}
}

func TestResolveStoreDBPathCanonicalizesOwnedPath(t *testing.T) {
	t.Parallel()
	root := t.TempDir()
	rawPath := filepath.Join(root, "metrics", "..", "metrics", "metrics.db")

	resolved, err := resolveStoreDBPath("  " + rawPath + "  ")
	if err != nil {
		t.Fatalf("resolveStoreDBPath() error = %v", err)
	}

	want := filepath.Join(filepath.Clean(filepath.Join(root, "metrics")), "metrics.db")
	if resolved != want {
		t.Fatalf("resolveStoreDBPath() = %q, want %q", resolved, want)
	}
}

func TestResolveStoreDBPathRejectsBlank(t *testing.T) {
	t.Parallel()
	if _, err := resolveStoreDBPath(" \t "); err == nil {
		t.Fatal("expected blank DB path to be rejected")
	}
}

func TestNewStoreCanonicalizesDBPath(t *testing.T) {
	t.Parallel()
	root := t.TempDir()
	cfg := DefaultConfig(root)
	cfg.DBPath = filepath.Join(root, "metrics", "..", "metrics", "tenant-metrics.db")

	store, err := NewStore(cfg)
	if err != nil {
		t.Fatalf("NewStore() error = %v", err)
	}
	defer store.Close()

	want := filepath.Join(filepath.Clean(filepath.Join(root, "metrics")), "tenant-metrics.db")
	if store.config.DBPath != want {
		t.Fatalf("store.config.DBPath = %q, want %q", store.config.DBPath, want)
	}
	if _, err := os.Stat(want); err != nil {
		t.Fatalf("expected canonical metrics DB at %q: %v", want, err)
	}
}

func TestEnsureOwnerOnlyDirHardensOwnedDirectory(t *testing.T) {
	t.Parallel()
	dir := filepath.Join(t.TempDir(), "metrics")
	if err := os.Mkdir(dir, 0o755); err != nil {
		t.Fatalf("Mkdir: %v", err)
	}

	if err := ensureOwnerOnlyDir(dir); err != nil {
		t.Fatalf("ensureOwnerOnlyDir: %v", err)
	}

	info, err := os.Stat(dir)
	if err != nil {
		t.Fatalf("Stat: %v", err)
	}
	if got := info.Mode().Perm(); got != privateDirPerm {
		t.Fatalf("directory permissions = %#o, want %#o", got, privateDirPerm)
	}
}

func TestEnsureOwnerOnlyDirRejectsFilesystemRoot(t *testing.T) {
	t.Parallel()
	root := string(filepath.Separator)
	before, err := os.Stat(root)
	if err != nil {
		t.Fatalf("Stat root: %v", err)
	}

	err = ensureOwnerOnlyDir(root)
	if err == nil || !strings.Contains(err.Error(), "dedicated subdirectory") {
		t.Fatalf("ensureOwnerOnlyDir(root) error = %v, want dedicated-subdirectory guidance", err)
	}

	after, err := os.Stat(root)
	if err != nil {
		t.Fatalf("Stat root after rejection: %v", err)
	}
	if after.Mode().Perm() != before.Mode().Perm() {
		t.Fatalf("root permissions changed from %#o to %#o", before.Mode().Perm(), after.Mode().Perm())
	}
}

func TestEnsureOwnerOnlyDirRejectsSystemTemporaryDirectory(t *testing.T) {
	t.Parallel()
	dir := os.TempDir()
	before, err := os.Stat(dir)
	if err != nil {
		t.Skipf("temporary directory is unavailable: %v", err)
	}
	if directoryOwnedByCurrentUser(before) {
		t.Skip("temporary directory is owned by the test user on this platform")
	}

	err = ensureOwnerOnlyDir(dir)
	if err == nil || (!strings.Contains(err.Error(), "is shared") && !strings.Contains(err.Error(), "not owned by the current user")) {
		t.Fatalf("ensureOwnerOnlyDir(%q) error = %v, want shared-directory or ownership guidance", dir, err)
	}

	after, err := os.Stat(dir)
	if err != nil {
		t.Fatalf("Stat shared directory after rejection: %v", err)
	}
	if after.Mode().Perm() != before.Mode().Perm() {
		t.Fatalf("shared directory permissions changed from %#o to %#o", before.Mode().Perm(), after.Mode().Perm())
	}
}

func TestEnsureOwnerOnlyDirRejectsOwnedStickySharedDirectory(t *testing.T) {
	t.Parallel()
	dir := filepath.Join(t.TempDir(), "shared")
	if err := os.Mkdir(dir, 0o777); err != nil {
		t.Fatalf("Mkdir: %v", err)
	}
	if err := os.Chmod(dir, os.ModeSticky|0o777); err != nil {
		t.Skipf("sticky directories are unavailable: %v", err)
	}

	err := ensureOwnerOnlyDir(dir)
	if err == nil || !strings.Contains(err.Error(), "is shared") {
		t.Fatalf("ensureOwnerOnlyDir(sticky shared directory) error = %v, want shared-directory guidance", err)
	}

	after, err := os.Stat(dir)
	if err != nil {
		t.Fatalf("Stat shared directory after rejection: %v", err)
	}
	if after.Mode().Perm() != 0o777 || after.Mode()&os.ModeSticky == 0 {
		t.Fatalf("shared directory mode changed to %v", after.Mode())
	}
}

func TestEnsureOwnerOnlyDirRejectsSymlink(t *testing.T) {
	t.Parallel()
	root := t.TempDir()
	target := filepath.Join(root, "target")
	link := filepath.Join(root, "metrics")
	if err := os.Mkdir(target, privateDirPerm); err != nil {
		t.Fatalf("Mkdir target: %v", err)
	}
	if err := os.Symlink(target, link); err != nil {
		t.Skipf("symlinks are unavailable: %v", err)
	}

	err := ensureOwnerOnlyDir(link)
	if err == nil || !strings.Contains(err.Error(), "symlink is not allowed") {
		t.Fatalf("ensureOwnerOnlyDir(symlink) error = %v, want symlink rejection", err)
	}
}

func TestStoreFilesOwnerOnlyUnderPermissiveUmask(t *testing.T) {
	t.Parallel()
	oldUmask := syscall.Umask(0o022)
	defer syscall.Umask(oldUmask)

	dir := t.TempDir()
	cfg := DefaultConfig(dir)
	cfg.DBPath = filepath.Join(dir, "metrics-perm-test.db")
	cfg.FlushInterval = time.Hour

	store, err := NewStore(cfg)
	if err != nil {
		t.Fatalf("NewStore: %v", err)
	}
	defer store.Close()

	ts := time.Now().UTC().Truncate(time.Second)
	store.writeBatch([]bufferedMetric{
		{resourceType: "vm", resourceID: "vm-1", metricType: "cpu", value: 1.0, timestamp: ts, tier: TierRaw},
	})

	artifactPaths := []string{cfg.DBPath, cfg.DBPath + "-wal", cfg.DBPath + "-shm"}
	for _, path := range artifactPaths {
		fi, err := os.Stat(path)
		if err != nil {
			t.Errorf("%s: os.Stat() failed: %v", path, err)
			continue
		}
		gotPerm := fi.Mode().Perm()
		if gotPerm != 0o600 {
			t.Errorf("%s: expected 0600, got %#o", path, gotPerm)
		}
	}
}

func TestStoreClear(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	store, err := NewStore(DefaultConfig(dir))
	if err != nil {
		t.Fatalf("NewStore returned error: %v", err)
	}
	defer store.Close()

	// Write some data
	store.Write("vm", "v1", "cpu", 10.0, time.Now())
	store.Flush()

	// Write some data
	store.Write("vm", "v1", "cpu", 10.0, time.Now())
	store.Flush()

	stats := store.GetStats()
	if stats.RawCount == 0 {
		t.Fatal("expected data to be written before clearing")
	}

	// clear
	if err := store.Clear(); err != nil {
		t.Fatalf("Clear failed: %v", err)
	}

	// Verify empty
	stats = store.GetStats()
	if stats.RawCount != 0 {
		t.Fatalf("expected empty store, got %d raw records", stats.RawCount)
	}
}

func TestStoreRunRollupManually(t *testing.T) {
	t.Parallel()
	// Tests the runRollup function wrapper which was showing 0% coverage
	dir := t.TempDir()
	cfg := DefaultConfig(dir)
	// Create separate DB for this test
	cfg.DBPath = filepath.Join(dir, "metrics-rollup-manual.db")

	store, err := NewStore(cfg)
	if err != nil {
		t.Fatalf("NewStore returned error: %v", err)
	}
	defer store.Close()

	// Trigger manual rollup - should not panic
	store.runRollup()
}

func TestStoreGetMetaIntInvalid(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	store, err := NewStore(DefaultConfig(dir))
	if err != nil {
		t.Fatalf("NewStore returned error: %v", err)
	}
	defer store.Close()

	// Insert invalid int value
	_, err = store.db.Exec("INSERT INTO metrics_meta (key, value) VALUES (?, ?)", "bad_key", "not_an_int")
	if err != nil {
		t.Fatalf("failed to insert invalid meta: %v", err)
	}

	val, ok := store.getMetaInt("bad_key")
	if ok {
		t.Fatalf("expected getMetaInt to fail for invalid int, got %d", val)
	}
}

func TestStoreFlushLockedLogsStructuredContextWhenWriteChannelFull(t *testing.T) {
	var buf bytes.Buffer
	origLogger := log.Logger
	log.Logger = zerolog.New(&buf).Level(zerolog.DebugLevel)
	t.Cleanup(func() {
		log.Logger = origLogger
	})

	store := &Store{
		config: StoreConfig{WriteBufferSize: 4},
		buffer: []bufferedMetric{
			{
				resourceType: "vm",
				resourceID:   "vm-101",
				metricType:   "cpu",
				value:        42,
				timestamp:    time.Unix(1000, 0),
				tier:         TierRaw,
			},
		},
		writeCh: make(chan writeRequest, 1),
	}

	store.writeCh <- writeRequest{metrics: []bufferedMetric{{
		resourceType: "vm",
		resourceID:   "vm-102",
		metricType:   "memory",
		value:        12,
		timestamp:    time.Unix(1000, 0),
		tier:         TierRaw,
	}}}

	store.enqueueWrite(writeRequest{metrics: store.detachBufferLocked()})

	if len(store.buffer) != 0 {
		t.Fatalf("expected the flush to clear in-memory buffer, got %d items", len(store.buffer))
	}

	logOutput := buf.String()
	required := []string{
		`"component":"metrics_store"`,
		`"action":"drop_write_batch"`,
		`"batch_size":1`,
		`"write_queue_depth":1`,
		`"write_queue_capacity":1`,
	}
	for _, token := range required {
		if !strings.Contains(logOutput, token) {
			t.Fatalf("expected log output to contain %s, got %s", token, logOutput)
		}
	}
}

func TestStoreFlushMakesQueuedWritesVisible(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	cfg := DefaultConfig(dir)
	cfg.WriteBufferSize = 1
	cfg.FlushInterval = time.Hour

	store, err := NewStore(cfg)
	if err != nil {
		t.Fatalf("NewStore returned error: %v", err)
	}
	defer store.Close()

	ts := time.Now().UTC().Truncate(time.Second)
	store.Write("vm", "vm-1", "cpu", 42, ts)

	// With a buffer size of 1, the write above is already queued
	// asynchronously. Flush must still wait for that queued batch to commit.
	store.Flush()

	points, err := store.Query("vm", "vm-1", "cpu", ts.Add(-time.Second), ts.Add(time.Second), 0)
	if err != nil {
		t.Fatalf("Query failed: %v", err)
	}
	if len(points) != 1 || points[0].Value != 42 {
		t.Fatalf("expected flushed metric to be immediately visible, got %v", points)
	}
}

func TestNewStoreDefersStartupMaintenance(t *testing.T) {
	previousHook := startupMaintenanceHook

	// The hook parks the maintenance worker before any startup work runs, so
	// startup maintenance cannot complete until the test releases it.
	started := make(chan struct{})
	release := make(chan struct{})
	var releaseOnce sync.Once
	startupMaintenanceHook = func() {
		close(started)
		<-release
	}

	dir := t.TempDir()
	cfg := DefaultConfig(dir)
	cfg.FlushInterval = time.Hour

	done := make(chan struct{})
	var (
		store *Store
		err   error
	)
	go func() {
		store, err = NewStore(cfg)
		close(done)
	}()

	// Release the worker and wait for NewStore before restoring the hook, so a
	// failed run never leaks a parked store into the next test.
	t.Cleanup(func() {
		releaseOnce.Do(func() { close(release) })
		<-done
		if store != nil {
			store.Close()
		}
		startupMaintenanceHook = previousHook
	})

	// Deferral is proven by ordering, not by a wall-clock bound: NewStore must
	// return while the worker is still parked in the hook. If startup
	// maintenance ever ran inline again, this receive would block until the
	// package test timeout instead of flaking on a slow CI disk.
	<-started
	<-done
	if err != nil {
		t.Fatalf("NewStore returned error: %v", err)
	}

	releaseOnce.Do(func() { close(release) })
}

func TestStoreWaitForMaintenanceWaitsForQueuedStartupWork(t *testing.T) {
	previousHook := startupMaintenanceHook

	started := make(chan struct{})
	release := make(chan struct{})
	var releaseOnce sync.Once
	releaseMaintenance := func() {
		releaseOnce.Do(func() { close(release) })
	}
	startupMaintenanceHook = func() {
		close(started)
		<-release
	}

	dir := t.TempDir()
	cfg := DefaultConfig(dir)
	cfg.FlushInterval = time.Hour

	store, err := NewStore(cfg)
	t.Cleanup(func() {
		releaseMaintenance()
		if store != nil {
			store.Close()
		}
		startupMaintenanceHook = previousHook
	})
	if err != nil {
		t.Fatalf("NewStore returned error: %v", err)
	}

	select {
	case <-started:
	case <-time.After(5 * time.Second):
		t.Fatal("startup maintenance did not start")
	}

	waitDone := make(chan error, 1)
	go func() {
		waitDone <- store.WaitForMaintenance(time.Second)
	}()

	// Wait until the barrier is observably queued behind the blocked startup
	// work, then assert it has not completed. This tests ordering rather than
	// relying on a scheduler-sensitive sleep.
	queueDeadline := time.NewTimer(5 * time.Second)
	defer queueDeadline.Stop()
	for len(store.maintenanceCh) == 0 {
		select {
		case err := <-waitDone:
			t.Fatalf("WaitForMaintenance returned before queuing its barrier: %v", err)
		case <-queueDeadline.C:
			t.Fatal("WaitForMaintenance did not queue its maintenance barrier")
		case <-time.After(time.Millisecond):
		}
	}

	select {
	case err := <-waitDone:
		t.Fatalf("WaitForMaintenance returned before startup maintenance completed: %v", err)
	default:
	}

	releaseMaintenance()

	select {
	case err := <-waitDone:
		if err != nil {
			t.Fatalf("WaitForMaintenance returned error: %v", err)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("WaitForMaintenance did not return after startup maintenance completed")
	}
}

// A connection pool of one queued every UI history read behind metric-flush
// commits, freezing charts whenever a commit picked up a WAL checkpoint
// (#1601). Reads must proceed on their own connections while a write
// transaction holds the WAL write lock.
func TestQueriesDoNotQueueBehindWriteTransaction(t *testing.T) {
	t.Parallel()
	store, err := NewStore(DefaultConfig(t.TempDir()))
	if err != nil {
		t.Fatalf("NewStore: %v", err)
	}
	defer store.Close()

	if err := store.WaitForMaintenance(10 * time.Second); err != nil {
		t.Fatalf("WaitForMaintenance: %v", err)
	}

	if got := store.db.DB.Stats().MaxOpenConnections; got < 2 {
		t.Fatalf("MaxOpenConnections = %d, want at least 2 so reads do not serialize behind writes", got)
	}

	tx, err := store.db.Begin()
	if err != nil {
		t.Fatalf("Begin: %v", err)
	}
	defer func() { _ = tx.Rollback() }()
	if _, err := tx.Exec(
		`INSERT INTO metrics (resource_type, resource_id, metric_type, value, timestamp, tier)
		 VALUES ('node', 'n1', 'cpu', 1.0, ?, 'raw')`,
		time.Now().Unix(),
	); err != nil {
		t.Fatalf("write inside transaction: %v", err)
	}

	done := make(chan error, 1)
	go func() {
		_, err := store.Query("node", "n1", "cpu", time.Now().Add(-time.Hour), time.Now(), 60)
		done <- err
	}()

	select {
	case err := <-done:
		if err != nil {
			t.Fatalf("Query during open write transaction: %v", err)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("Query blocked behind the open write transaction")
	}
}

// Startup maintenance used to execute on the same worker that drained
// writeCh. A large retention/VACUUM pass could therefore fill the bounded
// write queue and drop live samples. Keep maintenance blocked here and prove
// that ingestion and its Flush barrier remain operational.
func TestStartupMaintenanceDoesNotBlockIngestionWorker(t *testing.T) {
	maintenanceEntered := make(chan struct{})
	releaseMaintenance := make(chan struct{})
	var releaseOnce sync.Once
	release := func() {
		releaseOnce.Do(func() { close(releaseMaintenance) })
	}
	previousHook := startupMaintenanceHook
	startupMaintenanceHook = func() {
		close(maintenanceEntered)
		<-releaseMaintenance
	}

	config := DefaultConfig(t.TempDir())
	config.WriteBufferSize = 1
	config.FlushInterval = time.Hour

	store, err := NewStore(config)
	t.Cleanup(func() {
		release()
		if store != nil {
			store.Close()
		}
		startupMaintenanceHook = previousHook
	})
	if err != nil {
		t.Fatalf("NewStore: %v", err)
	}

	select {
	case <-maintenanceEntered:
	case <-time.After(5 * time.Second):
		t.Fatal("startup maintenance did not begin")
	}

	timestamp := time.Now().UTC().Truncate(time.Second)
	store.Write("node", "n1", "cpu", 42, timestamp)

	flushed := make(chan struct{})
	go func() {
		store.Flush()
		close(flushed)
	}()

	select {
	case <-flushed:
	case <-time.After(5 * time.Second):
		t.Fatal("metric ingestion blocked behind startup maintenance")
	}

	release()
	if err := store.WaitForMaintenance(10 * time.Second); err != nil {
		t.Fatalf("WaitForMaintenance: %v", err)
	}

	points, err := store.Query("node", "n1", "cpu", timestamp.Add(-time.Second), timestamp.Add(time.Second), 0)
	if err != nil {
		t.Fatalf("Query: %v", err)
	}
	if len(points) != 1 || points[0].Value != 42 {
		t.Fatalf("persisted points = %+v, want one value 42", points)
	}
}

func TestStoreMigratesLegacyHostResourceTypeToAgent(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	cfg := DefaultConfig(dir)

	store1, err := NewStore(cfg)
	if err != nil {
		t.Fatalf("NewStore returned error: %v", err)
	}

	ts := time.Now().UTC().Truncate(time.Second)
	if _, err := store1.db.Exec(`
		INSERT INTO metrics (resource_type, resource_id, metric_type, value, timestamp, tier)
		VALUES (?, ?, ?, ?, ?, ?)
	`, "host", "host-1", "cpu", 77.0, ts.Unix(), string(TierRaw)); err != nil {
		t.Fatalf("failed to seed legacy host metric row: %v", err)
	}

	if err := store1.Close(); err != nil {
		t.Fatalf("failed to close first store: %v", err)
	}

	store2, err := NewStore(cfg)
	if err != nil {
		t.Fatalf("failed to reopen metrics store: %v", err)
	}
	defer store2.Close()

	agentPoints, err := store2.Query("agent", "host-1", "cpu", ts.Add(-time.Second), ts.Add(time.Second), 0)
	if err != nil {
		t.Fatalf("query migrated agent metrics failed: %v", err)
	}
	if len(agentPoints) != 1 || agentPoints[0].Value != 77 {
		t.Fatalf("expected migrated agent metric value 77, got %+v", agentPoints)
	}

	legacyPoints, err := store2.Query("host", "host-1", "cpu", ts.Add(-time.Second), ts.Add(time.Second), 0)
	if err != nil {
		t.Fatalf("query legacy host metrics failed: %v", err)
	}
	if len(legacyPoints) != 0 {
		t.Fatalf("expected no legacy host metrics after migration, got %+v", legacyPoints)
	}
}

func TestStoreRejectsLegacyHostWrites(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	store, err := NewStore(DefaultConfig(dir))
	if err != nil {
		t.Fatalf("NewStore returned error: %v", err)
	}
	defer store.Close()

	ts := time.Now().UTC().Truncate(time.Second)
	store.WriteBatchSync([]WriteMetric{
		{
			ResourceType: "host",
			ResourceID:   "host-1",
			MetricType:   "cpu",
			Value:        61,
			Timestamp:    ts,
			Tier:         TierRaw,
		},
	})

	agentPoints, err := store.Query("agent", "host-1", "cpu", ts.Add(-time.Second), ts.Add(time.Second), 0)
	if err != nil {
		t.Fatalf("query agent metrics failed: %v", err)
	}
	if len(agentPoints) != 0 {
		t.Fatalf("expected no agent rows from rejected legacy host write, got %+v", agentPoints)
	}

	legacyPoints, err := store.Query("host", "host-1", "cpu", ts.Add(-time.Second), ts.Add(time.Second), 0)
	if err != nil {
		t.Fatalf("query legacy host metrics failed: %v", err)
	}
	if len(legacyPoints) != 0 {
		t.Fatalf("expected no host rows for rejected writes, got %+v", legacyPoints)
	}
}

func TestStoreRejectsMalformedWrites(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	store, err := NewStore(DefaultConfig(dir))
	if err != nil {
		t.Fatalf("NewStore returned error: %v", err)
	}
	defer store.Close()

	ts := time.Now().UTC().Truncate(time.Second)
	store.WriteWithTier("", "agent-1", "cpu", 12, ts, TierRaw)
	store.WriteWithTier("agent", "", "cpu", 12, ts, TierRaw)
	store.WriteWithTier("agent", "agent-1", "", 12, ts, TierRaw)
	store.WriteWithTier("agent", "agent-1", "cpu", 12, ts, Tier("bogus"))
	store.Flush()

	store.WriteBatchSync([]WriteMetric{
		{ResourceType: "", ResourceID: "agent-1", MetricType: "cpu", Value: 1, Timestamp: ts, Tier: TierRaw},
		{ResourceType: "agent", ResourceID: "", MetricType: "cpu", Value: 1, Timestamp: ts, Tier: TierRaw},
		{ResourceType: "agent", ResourceID: "agent-1", MetricType: "", Value: 1, Timestamp: ts, Tier: TierRaw},
		{ResourceType: "agent", ResourceID: "agent-1", MetricType: "cpu", Value: 1, Timestamp: ts, Tier: Tier("bogus")},
	})

	stats := store.GetStats()
	if stats.RawCount != 0 || stats.MinuteCount != 0 || stats.HourlyCount != 0 || stats.DailyCount != 0 {
		t.Fatalf("expected malformed writes to be dropped, got stats %+v", stats)
	}

	points, err := store.Query("agent", "agent-1", "cpu", ts.Add(-time.Second), ts.Add(time.Second), 0)
	if err != nil {
		t.Fatalf("query failed: %v", err)
	}
	if len(points) != 0 {
		t.Fatalf("expected no stored points from malformed writes, got %+v", points)
	}
}

func TestStoreCanonicalizesResourceTypeCaseOnWriteAndQuery(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	store, err := NewStore(DefaultConfig(dir))
	if err != nil {
		t.Fatalf("NewStore returned error: %v", err)
	}
	defer store.Close()

	ts := time.Now().UTC().Truncate(time.Second)
	store.WriteBatchSync([]WriteMetric{
		{
			ResourceType: " AGENT ",
			ResourceID:   "host-1",
			MetricType:   "cpu",
			Value:        61,
			Timestamp:    ts,
			Tier:         TierRaw,
		},
	})

	lowerPoints, err := store.Query("agent", "host-1", "cpu", ts.Add(-time.Second), ts.Add(time.Second), 0)
	if err != nil {
		t.Fatalf("lowercase query failed: %v", err)
	}
	if len(lowerPoints) != 1 || lowerPoints[0].Value != 61 {
		t.Fatalf("expected lowercase query to return canonicalized point, got %+v", lowerPoints)
	}

	upperPoints, err := store.Query("AGENT", "host-1", "cpu", ts.Add(-time.Second), ts.Add(time.Second), 0)
	if err != nil {
		t.Fatalf("uppercase query failed: %v", err)
	}
	if len(upperPoints) != 1 || upperPoints[0].Value != 61 {
		t.Fatalf("expected uppercase query to normalize to canonical resource type, got %+v", upperPoints)
	}
}

func TestStoreQueryCanonicalizesIdentifiers(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	store, err := NewStore(DefaultConfig(dir))
	if err != nil {
		t.Fatalf("NewStore returned error: %v", err)
	}
	defer store.Close()
	ts := time.Now().UTC().Truncate(time.Second)

	store.WriteBatchSync([]WriteMetric{{
		ResourceType: "agent",
		ResourceID:   " agent-1 ",
		MetricType:   " cpu ",
		Value:        42.0,
		Timestamp:    ts,
		Tier:         TierRaw,
	}})

	points, err := store.Query(" agent ", "agent-1", "cpu", ts.Add(-time.Second), ts.Add(time.Second), 0)
	if err != nil {
		t.Fatalf("query canonical identifiers failed: %v", err)
	}
	if len(points) != 1 {
		t.Fatalf("expected 1 point after identifier normalization, got %+v", points)
	}

	all, err := store.QueryAll(" agent ", " agent-1 ", ts.Add(-time.Second), ts.Add(time.Second), 0)
	if err != nil {
		t.Fatalf("query all canonical identifiers failed: %v", err)
	}
	if got := len(all["cpu"]); got != 1 {
		t.Fatalf("expected cpu metric after identifier normalization, got %+v", all)
	}
}

func TestStoreCanonicalizesMetricTypeCaseOnWriteAndQuery(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	store, err := NewStore(DefaultConfig(dir))
	if err != nil {
		t.Fatalf("NewStore returned error: %v", err)
	}
	defer store.Close()

	ts := time.Now().UTC().Truncate(time.Second)
	store.WriteBatchSync([]WriteMetric{{
		ResourceType: "agent",
		ResourceID:   "agent-1",
		MetricType:   " CPU ",
		Value:        27.0,
		Timestamp:    ts,
		Tier:         TierRaw,
	}})

	lowerPoints, err := store.Query("agent", "agent-1", "cpu", ts.Add(-time.Second), ts.Add(time.Second), 0)
	if err != nil {
		t.Fatalf("lowercase metric query failed: %v", err)
	}
	if len(lowerPoints) != 1 || lowerPoints[0].Value != 27 {
		t.Fatalf("expected lowercase metric query to return canonicalized point, got %+v", lowerPoints)
	}

	upperPoints, err := store.Query("agent", "agent-1", "CPU", ts.Add(-time.Second), ts.Add(time.Second), 0)
	if err != nil {
		t.Fatalf("uppercase metric query failed: %v", err)
	}
	if len(upperPoints) != 1 || upperPoints[0].Value != 27 {
		t.Fatalf("expected uppercase metric query to normalize to canonical metric type, got %+v", upperPoints)
	}

	all, err := store.QueryAll("agent", "agent-1", ts.Add(-time.Second), ts.Add(time.Second), 0)
	if err != nil {
		t.Fatalf("query all metric case canonicalization failed: %v", err)
	}
	if got := len(all["cpu"]); got != 1 {
		t.Fatalf("expected canonical lowercase metric key after normalization, got %+v", all)
	}
}

func TestStoreQueryAllBatchCanonicalizesAndDeduplicatesIdentifiers(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	store, err := NewStore(DefaultConfig(dir))
	if err != nil {
		t.Fatalf("NewStore returned error: %v", err)
	}
	defer store.Close()
	ts := time.Now().UTC().Truncate(time.Second)

	store.WriteBatchSync([]WriteMetric{
		{ResourceType: "agent", ResourceID: "agent-1", MetricType: "cpu", Value: 11.0, Timestamp: ts, Tier: TierRaw},
		{ResourceType: "agent", ResourceID: "agent-2", MetricType: "cpu", Value: 22.0, Timestamp: ts, Tier: TierRaw},
	})

	result, err := store.QueryAllBatch(" agent ", []string{" agent-1 ", "agent-1", "", " agent-2 "}, ts.Add(-time.Second), ts.Add(time.Second), 0)
	if err != nil {
		t.Fatalf("query all batch canonical identifiers failed: %v", err)
	}
	if len(result) != 2 {
		t.Fatalf("expected 2 unique resources after normalization, got %+v", result)
	}
	if got := len(result["agent-1"]["cpu"]); got != 1 {
		t.Fatalf("expected agent-1 cpu metric after normalization, got %+v", result["agent-1"])
	}
	if got := len(result["agent-2"]["cpu"]); got != 1 {
		t.Fatalf("expected agent-2 cpu metric after normalization, got %+v", result["agent-2"])
	}
}

func TestStoreQueryMetricTypesBatchFiltersMetricTypes(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	store, err := NewStore(DefaultConfig(dir))
	if err != nil {
		t.Fatalf("NewStore returned error: %v", err)
	}
	defer store.Close()
	ts := time.Now().UTC().Truncate(time.Second)

	store.WriteBatchSync([]WriteMetric{
		{ResourceType: "agent", ResourceID: "agent-1", MetricType: "cpu", Value: 11.0, Timestamp: ts, Tier: TierRaw},
		{ResourceType: "agent", ResourceID: "agent-1", MetricType: "memory", Value: 21.0, Timestamp: ts, Tier: TierRaw},
		{ResourceType: "agent", ResourceID: "agent-2", MetricType: "cpu", Value: 12.0, Timestamp: ts, Tier: TierRaw},
		{ResourceType: "agent", ResourceID: "agent-2", MetricType: "memory", Value: 22.0, Timestamp: ts, Tier: TierRaw},
	})

	result, err := store.QueryMetricTypesBatch(
		" agent ",
		[]string{" agent-1 ", "agent-2", "agent-2"},
		[]string{" CPU ", "cpu"},
		ts.Add(-time.Second),
		ts.Add(time.Second),
		0,
	)
	if err != nil {
		t.Fatalf("query metric types batch failed: %v", err)
	}
	if len(result) != 2 {
		t.Fatalf("expected 2 resources after normalization, got %+v", result)
	}
	if got := len(result["agent-1"]["cpu"]); got != 1 {
		t.Fatalf("expected agent-1 cpu metric, got %+v", result["agent-1"])
	}
	if got := len(result["agent-2"]["cpu"]); got != 1 {
		t.Fatalf("expected agent-2 cpu metric, got %+v", result["agent-2"])
	}
	if _, ok := result["agent-1"]["memory"]; ok {
		t.Fatalf("expected metric filter to exclude memory for agent-1, got %+v", result["agent-1"])
	}
	if _, ok := result["agent-2"]["memory"]; ok {
		t.Fatalf("expected metric filter to exclude memory for agent-2, got %+v", result["agent-2"])
	}
}

// TestStoreRetentionReclaimsFreePages guards the fix for unbounded metrics.db
// growth. A pre-existing freelist backlog must drain on a normal retention pass
// even in an hour where nothing new was deleted. The previous code reclaimed
// only when that cycle deleted rows, and only 5000 pages at a time, so on busy
// instances the freelist outpaced reclaim and the file bloated to GBs over
// ~60MB of live data. Reclaiming every cycle, proportional to the freelist,
// returns the freed pages to the OS so the file shrinks.
func TestStoreRetentionReclaimsFreePages(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	cfg := DefaultConfig(dir)
	cfg.DBPath = filepath.Join(dir, "metrics-reclaim.db")
	cfg.RetentionRaw = time.Minute
	cfg.FlushInterval = time.Hour

	store, err := NewStore(cfg)
	if err != nil {
		t.Fatalf("NewStore returned error: %v", err)
	}
	defer store.Close()
	if err := store.WaitForMaintenance(10 * time.Second); err != nil {
		t.Fatalf("wait for startup maintenance: %v", err)
	}

	// Build a freelist backlog: insert many rows (kept unique by timestamp) then
	// delete them directly, so the rows are already gone before runRetention.
	tx, err := store.db.Begin()
	if err != nil {
		t.Fatalf("begin tx: %v", err)
	}
	stmt, err := tx.Prepare(`INSERT INTO metrics (resource_type, resource_id, metric_type, value, timestamp, tier) VALUES ('vm', 'vm-101', 'cpu', 1.0, ?, 'raw')`)
	if err != nil {
		t.Fatalf("prepare: %v", err)
	}
	base := time.Now().Add(-72 * time.Hour).Unix()
	for i := 0; i < 20000; i++ {
		if _, err := stmt.Exec(base + int64(i)); err != nil {
			t.Fatalf("insert: %v", err)
		}
	}
	stmt.Close()
	if err := tx.Commit(); err != nil {
		t.Fatalf("commit: %v", err)
	}
	if _, err := store.db.Exec(`DELETE FROM metrics`); err != nil {
		t.Fatalf("delete: %v", err)
	}
	if _, err := store.db.Exec(`PRAGMA wal_checkpoint(TRUNCATE)`); err != nil {
		t.Fatalf("checkpoint: %v", err)
	}

	var freelistBefore, pagesBefore int64
	if err := store.db.QueryRow(`PRAGMA freelist_count`).Scan(&freelistBefore); err != nil {
		t.Fatalf("freelist before: %v", err)
	}
	if err := store.db.QueryRow(`PRAGMA page_count`).Scan(&pagesBefore); err != nil {
		t.Fatalf("page_count before: %v", err)
	}
	if freelistBefore == 0 {
		t.Fatalf("test precondition failed: expected a freelist backlog, got 0 free pages")
	}

	// Nothing to prune this cycle (table is already empty), but the backlog must
	// still be reclaimed. The old code skipped reclaim entirely when nothing was
	// deleted, so the file would not shrink and this would fail.
	store.runRetention()

	var freelistAfter, pagesAfter int64
	if err := store.db.QueryRow(`PRAGMA freelist_count`).Scan(&freelistAfter); err != nil {
		t.Fatalf("freelist after: %v", err)
	}
	if err := store.db.QueryRow(`PRAGMA page_count`).Scan(&pagesAfter); err != nil {
		t.Fatalf("page_count after: %v", err)
	}
	if pagesAfter >= pagesBefore {
		t.Fatalf("expected database file to shrink after reclaim: pages before=%d after=%d (freelist %d -> %d)", pagesBefore, pagesAfter, freelistBefore, freelistAfter)
	}
	if freelistAfter >= freelistBefore {
		t.Fatalf("expected freelist to shrink after reclaim: %d -> %d", freelistBefore, freelistAfter)
	}
}

// Exercise shared query reuse under race detection without latency assertions.
// A one-connection pool also exposes preparation/read-transaction lock inversion.
func TestStoreRetainedConcurrentQueryBindings(t *testing.T) {
	t.Parallel()
	db := newPlanTestDB(t)
	db.SetMaxOpenConns(1)
	store := &Store{db: pdb.Wrap(db, "concurrent-retained-bindings")}
	base := time.Date(2026, 9, 6, 0, 0, 0, 0, time.UTC)
	type scope struct {
		family, id, metric string
		value              float64
	}
	var scopes []scope
	for i := 0; i < 8; i++ {
		item := scope{family: "node", id: strconv.Itoa(i / 2), metric: "cpu", value: float64(i + 1)}
		if i%2 != 0 {
			item.family = "vm"
		}
		if i%4 >= 2 {
			item.metric = "memory"
		}
		if _, err := db.Exec(`INSERT INTO metrics(resource_type,resource_id,metric_type,tier,timestamp,value) VALUES (?,?,?,'raw',?,?)`, item.family, item.id, item.metric, base.Add(70*time.Second).Unix(), item.value); err != nil {
			t.Fatal(err)
		}
		scopes = append(scopes, item)
	}
	start := make(chan struct{})
	var workers sync.WaitGroup
	for _, item := range scopes {
		workers.Add(1)
		go func(item scope) {
			defer workers.Done()
			<-start
			for i := 0; i < 12; i++ {
				step := []int64{0, 60, 120}[i%3]
				points, err := store.Query(item.family, item.id, item.metric, base.Add(time.Duration(i)*time.Second), base.Add(3*time.Minute), step)
				if err != nil {
					t.Errorf("scope %+v step %d: %v", item, step, err)
					return
				}
				if len(points) != 1 || points[0].Value != item.value {
					t.Errorf("scope %+v step %d received another query's values: %+v", item, step, points)
					return
				}
			}
		}(item)
	}
	close(start)
	workers.Wait()
}

// A cached large-scope query must bind every identity and filter anew. Values
// resembling SQL parameters or SQL syntax remain resource data.
func TestStoreRetainedLargeQueryBindings(t *testing.T) {
	t.Parallel()
	db := newPlanTestDB(t)
	store := &Store{db: pdb.Wrap(db, "large-retained-bindings")}
	base := time.Date(2026, 9, 6, 0, 0, 0, 0, time.UTC)
	for round := 0; round < 2; round++ {
		family := []string{"node", "vm"}[round]
		metrics := [][]string{{"cpu", "memory"}, {"disk_read", "disk_write"}}[round]
		start := base.Add(time.Duration(round) * time.Hour)
		observed := start.Add(30 * time.Second)
		ids := make([]string, queryAllBatchChunkSize)
		for i := range ids {
			ids[i] = strconv.Itoa(round) + "/resource-" + strconv.Itoa(i)
		}
		ids[0] += ":p1"
		ids[len(ids)-1] += "' OR 1=1 --"
		for _, index := range []int{0, len(ids) - 1} {
			for _, metric := range metrics {
				if _, err := db.Exec(`INSERT INTO metrics(resource_type,resource_id,metric_type,tier,timestamp,value) VALUES (?,?,?,'raw',?,?)`, family, ids[index], metric, observed.Unix(), float64(index+round+1)); err != nil {
					t.Fatal(err)
				}
			}
		}
		result, err := store.QueryMetricTypesBatch(family, ids, metrics, start, start.Add(time.Minute), 0)
		if err != nil {
			t.Fatal(err)
		}
		if len(result) != 2 {
			t.Fatalf("round %d returned %d resources, want two", round, len(result))
		}
		for _, index := range []int{0, len(ids) - 1} {
			if len(result[ids[index]]) != len(metrics) {
				t.Fatalf("round %d resource %q returned unexpected metrics: %+v", round, ids[index], result[ids[index]])
			}
			for _, metric := range metrics {
				points := result[ids[index]][metric]
				if len(points) != 1 || points[0].Value != float64(index+round+1) || !points[0].Timestamp.Equal(observed) {
					t.Fatalf("round %d resource %q metric %q returned wrong scope: %+v", round, ids[index], metric, points)
				}
			}
		}
	}
}

// Holding every history connection makes starvation deterministic, independent
// of machine speed or how database/sql happens to schedule a request burst.
func TestStoreStatsRemainAvailableWhenHistoryPoolIsSaturated(t *testing.T) {
	t.Parallel()
	for _, size := range []int{1, 4} {
		t.Run(fmt.Sprintf("history_connections_%d", size), func(t *testing.T) {
			cfg := DefaultConfig(t.TempDir())
			cfg.FlushInterval = time.Hour
			store, err := NewStore(cfg)
			if err != nil {
				t.Fatal(err)
			}
			t.Cleanup(func() { store.Close() })
			if err := store.WaitForMaintenance(5 * time.Second); err != nil {
				t.Fatal(err)
			}
			store.Write("node", "one", "cpu", 10, time.Now())
			store.Flush()
			store.SetMaxOpenConns(size)
			ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
			defer cancel()
			var held []*sql.Conn
			release := func() {
				for _, conn := range held {
					conn.Close()
				}
				held = nil
			}
			defer release()
			for i := 0; i < size; i++ {
				conn, err := store.db.DB.Conn(ctx)
				if err != nil {
					t.Fatal(err)
				}
				held = append(held, conn)
			}
			done := make(chan Stats, 1)
			go func() { done <- store.GetStats() }()
			select {
			case stats := <-done:
				if stats.RawCount != 1 {
					t.Fatalf("statistics lost committed data: %+v", stats)
				}
			case <-time.After(2 * time.Second):
				release()
				<-done
				t.Fatal("statistics waited for the saturated history connection pool")
			}
		})
	}
}

func TestStoreStatsReaderObservesCommittedDataAndCloses(t *testing.T) {
	t.Parallel()
	cfg := DefaultConfig(t.TempDir() + "/metrics with spaces")
	store, err := NewStore(cfg)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { store.Close() })
	if err := store.WaitForMaintenance(5 * time.Second); err != nil {
		t.Fatal(err)
	}
	store.Write("node", "one", "cpu", 10, time.Now())
	store.Flush()
	if stats := store.GetStats(); stats.RawCount != 1 {
		t.Fatalf("missing flushed sample: %+v", stats)
	}

	tx, err := store.db.DB.Begin()
	if err != nil {
		t.Fatal(err)
	}
	defer tx.Rollback()
	if _, err := tx.Exec(`INSERT INTO metrics
		(resource_type, resource_id, metric_type, value, timestamp, tier)
		VALUES ('node', 'two', 'cpu', 20, ?, 'raw')`, time.Now().Unix()); err != nil {
		t.Fatal(err)
	}
	if stats := store.GetStats(); stats.RawCount != 1 {
		t.Fatalf("statistics exposed an uncommitted write: %+v", stats)
	}
	if err := tx.Commit(); err != nil {
		t.Fatal(err)
	}
	if stats := store.GetStats(); stats.RawCount != 2 {
		t.Fatalf("statistics failed to observe commit: %+v", stats)
	}
	if _, err := store.statsDB.Exec(`DELETE FROM metrics`); err == nil {
		t.Fatal("statistics connection permitted a write")
	}
	if err := store.Clear(); err != nil {
		t.Fatal(err)
	}
	if stats := store.GetStats(); stats.RawCount != 0 {
		t.Fatalf("statistics retained cleared data: %+v", stats)
	}
	if err := store.Close(); err != nil {
		t.Fatal(err)
	}
	if err := store.statsDB.DB.Ping(); err == nil {
		t.Fatal("statistics pool remained open after store shutdown")
	}
	if err := store.db.DB.Ping(); err == nil {
		t.Fatal("main pool remained open after store shutdown")
	}
}

// Regression coverage for the shutdown send-on-closed-channel review of
// pkg/metrics/store.go. The ingestion worker used to close writeCh on
// <-stopCh. A writer that passed the stopping check just before Close, or a
// WriteBatchSync/WriteBatchBounded caller (which never checks stopping), could
// then send on the closed channel and panic the process during shutdown.

func newShutdownRaceStore(t *testing.T) *Store {
	t.Helper()
	dir := t.TempDir()
	cfg := DefaultConfig(dir)
	cfg.DBPath = filepath.Join(dir, "metrics-shutdown-race.db")
	cfg.FlushInterval = time.Hour
	store, err := NewStore(cfg)
	if err != nil {
		t.Fatalf("NewStore returned error: %v", err)
	}
	return store
}

func shutdownRaceMetric() bufferedMetric {
	return bufferedMetric{
		resourceType: "vm",
		resourceID:   "shutdown-race",
		metricType:   "cpu",
		value:        1,
		timestamp:    time.Unix(1_700_000_000, 0),
		tier:         TierRaw,
	}
}

// A send that reaches the ingestion channel after the worker has finished
// shutdown must not panic. Before the fix the worker closed writeCh, so this
// deterministic post-Close enqueue hit a closed channel.
func TestEnqueueWriteAfterShutdownDoesNotPanic(t *testing.T) {
	t.Parallel()
	store := newShutdownRaceStore(t)
	if err := store.Close(); err != nil {
		t.Fatalf("Close returned error: %v", err)
	}

	defer func() {
		if r := recover(); r != nil {
			t.Fatalf("enqueueWrite panicked after shutdown: %v", r)
		}
	}()
	store.enqueueWrite(writeRequest{metrics: []bufferedMetric{shutdownRaceMetric()}})
}

// Concurrent writers racing a Close exercise the real window: WriteBatchSync
// and WriteBatchBounded do not consult stopping, and WriteWithTier checks it
// before releasing bufferMu. None of them may panic.
func TestConcurrentWritesDuringShutdownDoNotPanic(t *testing.T) {
	t.Parallel()
	store := newShutdownRaceStore(t)

	var wg sync.WaitGroup
	stop := make(chan struct{})

	for i := 0; i < 8; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for {
				select {
				case <-stop:
					return
				default:
				}
				store.WriteWithTier("vm", "shutdown-race", "cpu", 1, time.Unix(1_700_000_000, 0), TierRaw)
				store.WriteBatchBounded([]WriteMetric{{
					ResourceType: "vm",
					ResourceID:   "shutdown-race",
					MetricType:   "cpu",
					Value:        1,
					Timestamp:    time.Unix(1_700_000_000, 0),
					Tier:         TierRaw,
				}})
			}
		}()
	}

	time.Sleep(50 * time.Millisecond)
	if err := store.Close(); err != nil {
		t.Fatalf("Close returned error: %v", err)
	}
	close(stop)
	wg.Wait()
}

// TestStoreRollupTierBackfillsInterspersedGap verifies that a rollup checkpoint
// does not leap over a gap between already-processed source windows. A late
// backfill into that gap must still be aggregated on a later run instead of
// being stranded below the checkpoint and eventually purged.
func TestStoreRollupTierBackfillsInterspersedGap(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	cfg := DefaultConfig(dir)
	cfg.DBPath = filepath.Join(dir, "metrics-rollup-gap.db")
	cfg.FlushInterval = time.Hour

	store, err := NewStore(cfg)
	if err != nil {
		t.Fatalf("NewStore returned error: %v", err)
	}
	defer store.Close()

	base := time.Now().UTC().Add(-4 * time.Hour).Truncate(time.Hour)
	firstHour := base.Unix()
	thirdHour := base.Add(2 * time.Hour).Unix()
	gapHour := base.Add(time.Hour).Unix()

	if _, err := store.db.Exec(
		`INSERT INTO metrics (resource_type, resource_id, metric_type, value, min_value, max_value, timestamp, tier) VALUES
		('vm','vm-gap','cpu',1.0,1.0,1.0,?, 'minute'),
		('vm','vm-gap','cpu',3.0,3.0,3.0,?, 'minute')`, firstHour, thirdHour); err != nil {
		t.Fatalf("insert source rows: %v", err)
	}

	store.rollupTier(TierMinute, TierHourly, time.Hour, time.Hour)

	// Backfill the interspersed gap after the first rollup ran.
	if _, err := store.db.Exec(
		`INSERT INTO metrics (resource_type, resource_id, metric_type, value, min_value, max_value, timestamp, tier) VALUES
		('vm','vm-gap','cpu',2.0,2.0,2.0,?, 'minute')`, gapHour); err != nil {
		t.Fatalf("backfill gap row: %v", err)
	}

	store.rollupTier(TierMinute, TierHourly, time.Hour, time.Hour)

	var count int
	if err := store.db.QueryRow(
		`SELECT COUNT(*) FROM metrics WHERE tier='hourly' AND resource_id='vm-gap' AND timestamp=?`, gapHour).Scan(&count); err != nil {
		t.Fatalf("query hourly gap: %v", err)
	}
	if count != 1 {
		t.Fatalf("expected backfilled gap hour %d to roll up to hourly, got %d rows", gapHour, count)
	}
}

// TestStoreWriteBatchPreservesRollupSpread verifies that a direct write to an
// aggregate tier does not erase an existing rollup row's min/max spread. The
// write statement omits min/max, so excluded.* are NULL and a naive upsert
// would null the stored spread.
func TestStoreWriteBatchPreservesRollupSpread(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	cfg := DefaultConfig(dir)
	cfg.DBPath = filepath.Join(dir, "metrics-spread.db")
	cfg.FlushInterval = time.Hour

	store, err := NewStore(cfg)
	if err != nil {
		t.Fatalf("NewStore returned error: %v", err)
	}
	defer store.Close()

	ts := time.Now().UTC().Add(-2 * time.Hour).Truncate(time.Minute)
	if _, err := store.db.Exec(
		`INSERT INTO metrics (resource_type, resource_id, metric_type, value, min_value, max_value, timestamp, tier) VALUES
		('vm','vm-spread','cpu',5.0,1.0,9.0,?, 'minute')`, ts.Unix()); err != nil {
		t.Fatalf("insert rollup row: %v", err)
	}

	store.writeBatch([]bufferedMetric{
		{resourceType: "vm", resourceID: "vm-spread", metricType: "cpu", value: 7.0, timestamp: ts, tier: TierMinute},
	})

	var minValue, maxValue sql.NullFloat64
	if err := store.db.QueryRow(
		`SELECT min_value, max_value FROM metrics WHERE tier='minute' AND resource_id='vm-spread' AND timestamp=?`, ts.Unix()).Scan(&minValue, &maxValue); err != nil {
		t.Fatalf("query spread: %v", err)
	}
	if !minValue.Valid || !maxValue.Valid {
		t.Fatalf("direct write erased rollup spread: min=%+v max=%+v", minValue, maxValue)
	}
	if minValue.Float64 != 1.0 || maxValue.Float64 != 9.0 {
		t.Fatalf("unexpected spread after direct write: min=%v max=%v", minValue.Float64, maxValue.Float64)
	}
}

func TestIsRetryableWriteError(t *testing.T) {
	t.Parallel()
	cases := []struct {
		name string
		err  error
		want bool
	}{
		{"nil", nil, false},
		{"driver busy", fmt.Errorf("database is locked (5) (SQLITE_BUSY)"), true},
		{"legacy busy", fmt.Errorf("database is locked"), true},
		{"closed pool", fmt.Errorf("sql: database is closed"), true},
		{"unrelated", fmt.Errorf("no such table: metrics"), false},
	}
	for _, tc := range cases {
		if got := isRetryableWriteError(tc.err); got != tc.want {
			t.Fatalf("%s: isRetryableWriteError(%v) = %v, want %v", tc.name, tc.err, got, tc.want)
		}
	}
}

// TestIsRetryableWriteErrorMatchesDriverBusyCode proves the classifier matches
// a real SQLITE_BUSY error returned by the modernc driver, not just its message.
func TestIsRetryableWriteErrorMatchesDriverBusyCode(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	path := filepath.Join(dir, "busy.db")

	holder, err := sql.Open("sqlite", "file:"+path+"?_pragma=busy_timeout(0)")
	if err != nil {
		t.Fatalf("open holder: %v", err)
	}
	defer holder.Close()
	holder.SetMaxOpenConns(1)
	if _, err := holder.Exec("CREATE TABLE t (x INTEGER)"); err != nil {
		t.Fatalf("create table: %v", err)
	}
	if _, err := holder.Exec("BEGIN IMMEDIATE"); err != nil {
		t.Fatalf("begin immediate: %v", err)
	}
	defer holder.Exec("ROLLBACK")

	waiter, err := sql.Open("sqlite", "file:"+path+"?_pragma=busy_timeout(0)")
	if err != nil {
		t.Fatalf("open waiter: %v", err)
	}
	defer waiter.Close()

	_, err = waiter.Exec("BEGIN IMMEDIATE")
	if err == nil {
		waiter.Exec("ROLLBACK")
		t.Skip("driver did not report SQLITE_BUSY on a contended write lock")
	}
	if !isRetryableWriteError(err) {
		t.Fatalf("real driver busy error not classified retryable: %v", err)
	}
}

// TestStoreAutoVacuumPersistsAcrossRestart verifies that the one-time
// auto-vacuum conversion is committed to the database file and remains in
// effect after reopening the store, rather than being re-run every restart.
func TestStoreAutoVacuumPersistsAcrossRestart(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	cfg := DefaultConfig(dir)
	cfg.DBPath = filepath.Join(dir, "metrics-autovacuum.db")
	cfg.FlushInterval = time.Hour

	for i := 0; i < 2; i++ {
		store, err := NewStore(cfg)
		if err != nil {
			t.Fatalf("open %d: %v", i, err)
		}
		if err := store.WaitForMaintenance(10 * time.Second); err != nil {
			store.Close()
			t.Fatalf("maintenance %d: %v", i, err)
		}
		var mode int
		if err := store.db.QueryRow("PRAGMA auto_vacuum").Scan(&mode); err != nil {
			store.Close()
			t.Fatalf("pragma %d: %v", i, err)
		}
		if mode != 2 {
			store.Close()
			t.Fatalf("open %d: auto_vacuum = %d, want 2 (INCREMENTAL)", i, mode)
		}
		if err := store.Close(); err != nil {
			t.Fatalf("close %d: %v", i, err)
		}
	}
}

// TestStoreAutoVacuumInitializedWithoutVacuumAndMigratesLegacy verifies that a
// brand-new metrics store persists auto_vacuum=INCREMENTAL from schema creation
// without running a startup VACUUM, while an existing NONE database still
// migrates via startup maintenance.
func TestStoreAutoVacuumInitializedWithoutVacuumAndMigratesLegacy(t *testing.T) {
	t.Parallel()

	t.Run("new database starts incremental without vacuum", func(t *testing.T) {
		t.Parallel()
		dir := t.TempDir()
		cfg := DefaultConfig(dir)
		cfg.DBPath = filepath.Join(dir, "fresh.db")
		cfg.FlushInterval = time.Hour

		store, err := NewStore(cfg)
		if err != nil {
			t.Fatalf("NewStore: %v", err)
		}
		defer store.Close()

		// Check on a separate read-only connection before startup maintenance needs VACUUM.
		var mode int
		if err := store.statsDB.QueryRow("PRAGMA auto_vacuum").Scan(&mode); err != nil {
			t.Fatalf("statsDB pragma: %v", err)
		}
		if mode != 2 {
			t.Fatalf("fresh auto_vacuum = %d, want 2 (INCREMENTAL) immediately", mode)
		}
		if err := store.WaitForMaintenance(10 * time.Second); err != nil {
			t.Fatalf("WaitForMaintenance: %v", err)
		}
	})

	t.Run("legacy database with auto_vacuum=NONE still migrates", func(t *testing.T) {
		t.Parallel()
		dir := t.TempDir()
		dbPath := filepath.Join(dir, "legacy.db")

		legacyDB, err := sql.Open("sqlite", dbPath)
		if err != nil {
			t.Fatalf("open legacy db: %v", err)
		}
		if _, err := legacyDB.Exec(`PRAGMA auto_vacuum = NONE; CREATE TABLE legacy_marker (id INTEGER PRIMARY KEY);`); err != nil {
			legacyDB.Close()
			t.Fatalf("seed legacy db: %v", err)
		}
		legacyDB.Close()

		cfg := DefaultConfig(dir)
		cfg.DBPath = dbPath
		cfg.FlushInterval = time.Hour

		store, err := NewStore(cfg)
		if err != nil {
			t.Fatalf("NewStore(legacy): %v", err)
		}
		defer store.Close()

		if err := store.WaitForMaintenance(10 * time.Second); err != nil {
			t.Fatalf("WaitForMaintenance(legacy): %v", err)
		}
		var mode int
		if err := store.db.QueryRow("PRAGMA auto_vacuum").Scan(&mode); err != nil {
			t.Fatalf("pragma(legacy): %v", err)
		}
		if mode != 2 {
			t.Fatalf("legacy auto_vacuum = %d, want 2 (INCREMENTAL) after maintenance", mode)
		}
	})
}

// TestStoreStartupMaintenanceSignalsWriteRetryBudget verifies the ingestion
// worker can tell when the one-time startup maintenance holds the write lock,
// and that the signal is cleared once maintenance completes.
func TestStoreStartupMaintenanceSignalsWriteRetryBudget(t *testing.T) {
	previousHook := startupMaintenanceHook
	defer func() { startupMaintenanceHook = previousHook }()

	// The automatic startup run may begin before NewStore returns, so the hook
	// reads the store through an atomic pointer rather than a captured local.
	var storePtr atomic.Pointer[Store]
	var observedDuringHook atomic.Bool
	startupMaintenanceHook = func() {
		if s := storePtr.Load(); s != nil {
			observedDuringHook.Store(s.startupMaintenanceActive.Load())
		}
	}

	dir := t.TempDir()
	cfg := DefaultConfig(dir)
	cfg.DBPath = filepath.Join(dir, "startup-signal.db")
	cfg.FlushInterval = time.Hour

	store, err := NewStore(cfg)
	if err != nil {
		t.Fatalf("NewStore returned error: %v", err)
	}
	defer store.Close()
	storePtr.Store(store)

	if err := store.WaitForMaintenance(10 * time.Second); err != nil {
		t.Fatalf("maintenance did not complete: %v", err)
	}

	// Re-run synchronously so the hook is guaranteed to observe the flag while
	// it is active.
	observedDuringHook.Store(false)
	store.runStartupMaintenance()

	if !observedDuringHook.Load() {
		t.Fatalf("startup maintenance did not signal an active write-retry budget")
	}
	if store.startupMaintenanceActive.Load() {
		t.Fatalf("startup maintenance left the extended write-retry budget active")
	}
}

// TestStoreWriteBatchExtendsRetryDuringStartupMaintenance proves that a batch
// enqueued while the startup maintenance holds the write lock survives past
// the steady-state retry budget. Without the extension it is dropped after
// five fast attempts (#2079 finding 5).
func TestStoreWriteBatchExtendsRetryDuringStartupMaintenance(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	path := filepath.Join(dir, "retry.db")

	holder, err := sql.Open("sqlite", "file:"+path+"?_pragma=busy_timeout(0)")
	if err != nil {
		t.Fatalf("open holder: %v", err)
	}
	defer holder.Close()
	holder.SetMaxOpenConns(1)
	schema := `
		CREATE TABLE metrics (
			id INTEGER PRIMARY KEY AUTOINCREMENT,
			resource_type TEXT NOT NULL,
			resource_id TEXT NOT NULL,
			metric_type TEXT NOT NULL,
			value REAL NOT NULL,
			min_value REAL,
			max_value REAL,
			timestamp INTEGER NOT NULL,
			tier TEXT NOT NULL DEFAULT 'raw'
		);
		CREATE UNIQUE INDEX idx_metrics_lookup
		ON metrics(resource_type, resource_id, metric_type, tier, timestamp);
	`
	if _, err := holder.Exec(schema); err != nil {
		t.Fatalf("create schema: %v", err)
	}
	if _, err := holder.Exec("BEGIN IMMEDIATE"); err != nil {
		t.Fatalf("begin immediate: %v", err)
	}

	rawDB, err := sql.Open("sqlite", "file:"+path+"?_pragma=busy_timeout(0)")
	if err != nil {
		t.Fatalf("open writer: %v", err)
	}
	defer rawDB.Close()
	store := &Store{db: pdb.Wrap(rawDB, "metrics")}
	store.startupMaintenanceActive.Store(true)

	// Hold the write lock for longer than the steady-state budget
	// (5 attempts, ~1s of backoff) but within the extended budget.
	released := make(chan struct{})
	go func() {
		time.Sleep(2 * time.Second)
		_, _ = holder.Exec("ROLLBACK")
		close(released)
	}()

	store.writeBatch([]bufferedMetric{{
		resourceType: "vm",
		resourceID:   "vm-1",
		metricType:   "cpu",
		value:        1,
		timestamp:    time.Now().UTC().Truncate(time.Second),
		tier:         TierRaw,
	}})
	<-released

	var count int
	if err := store.db.QueryRow("SELECT COUNT(*) FROM metrics").Scan(&count); err != nil {
		t.Fatalf("count metrics: %v", err)
	}
	if count != 1 {
		t.Fatalf("expected the batch to survive the startup lock window, got %d rows", count)
	}
}

// TestEstimateQueryAllBatchSeriesCapacityCapsPreallocation verifies a fine
// requested step over a long range cannot reserve hundreds of thousands of
// MetricPoint slots per series when the tier fallback returns far fewer rows.
func TestEstimateQueryAllBatchSeriesCapacityCapsPreallocation(t *testing.T) {
	t.Parallel()
	start := time.Unix(0, 0)
	end := start.Add(90 * 24 * time.Hour)
	if got := estimateQueryAllBatchSeriesCapacity(start, end, 5); got != maxQueryAllSeriesCapacity {
		t.Fatalf("90 days at 5s step: capacity = %d, want cap %d", got, maxQueryAllSeriesCapacity)
	}
	if got := estimateQueryAllBatchSeriesCapacity(start, start.Add(10*time.Minute), 5); got != 122 {
		t.Fatalf("10 minutes at 5s step: capacity = %d, want 122", got)
	}
}

// Raw samples wait in the write buffer for up to one flush interval, and the
// minute rollup never revisits a minute it has processed. A flush interval
// near rawRollupMinAge would roll minutes up before their samples are written
// and leave the minute tier permanently short.
func TestDefaultFlushStaysWellInsideRawRollupAge(t *testing.T) {
	t.Parallel()
	cfg := DefaultConfig("/tmp/pulse")
	if cfg.FlushInterval <= 0 || 3*cfg.FlushInterval > rawRollupMinAge {
		t.Fatalf("FlushInterval %v leaves less than two intervals of margin before raw rollup at %v", cfg.FlushInterval, rawRollupMinAge)
	}
}

func newReadFreshnessStore(t *testing.T, freshness time.Duration) *Store {
	t.Helper()
	previous := storeReadFreshness
	storeReadFreshness = freshness
	t.Cleanup(func() { storeReadFreshness = previous })
	cfg := DefaultConfig(t.TempDir())
	cfg.FlushInterval = time.Hour
	store, err := NewStore(cfg)
	if err != nil {
		t.Fatalf("NewStore: %v", err)
	}
	t.Cleanup(func() { _ = store.Close() })
	return store
}

// Raw samples wait in the buffer to batch page rewrites, but readers keep the
// freshness a 5-second flush gave them: a read commits samples older than
// storeReadFreshness before it queries.
func TestReadCommitsBufferedSamplesOlderThanFreshness(t *testing.T) {
	store := newReadFreshnessStore(t, 20*time.Millisecond)
	now := time.Now()
	store.Write("vm", "v1", "cpu", 42, now)
	time.Sleep(50 * time.Millisecond)

	points, err := store.Query("vm", "v1", "cpu", now.Add(-time.Minute), now.Add(time.Minute), 0)
	if err != nil {
		t.Fatalf("Query: %v", err)
	}
	if len(points) != 1 || points[0].Value != 42 {
		t.Fatalf("Query = %+v, want the buffered sample", points)
	}
	values, err := store.QueryMetricValues("vm", "v1", now.Add(-time.Minute), now.Add(time.Minute), 0)
	if err != nil || len(values["cpu"]) != 1 {
		t.Fatalf("QueryMetricValues = %+v, %v; want the committed sample", values, err)
	}
}

// Samples newer than the freshness bound stay batched: a read does not force a
// commit for them, so steady polling readers do not undo the batching.
func TestReadLeavesFreshBufferedSamplesBatched(t *testing.T) {
	store := newReadFreshnessStore(t, time.Hour)
	now := time.Now()
	store.Write("vm", "v1", "cpu", 42, now)

	points, err := store.Query("vm", "v1", "cpu", now.Add(-time.Minute), now.Add(time.Minute), 0)
	if err != nil {
		t.Fatalf("Query: %v", err)
	}
	if len(points) != 0 {
		t.Fatalf("a fresh sample was committed by a read: %+v", points)
	}
	store.Flush()
	points, err = store.Query("vm", "v1", "cpu", now.Add(-time.Minute), now.Add(time.Minute), 0)
	if err != nil || len(points) != 1 {
		t.Fatalf("after Flush Query = %+v, %v; want the sample", points, err)
	}
}

// QueryCommitted serves hot callers that merge their own in-memory tail, such
// as alert metric windows. It must never commit the buffer, or every alert
// evaluation would restore per-sample commits.
func TestQueryCommittedLeavesBufferAlone(t *testing.T) {
	store := newReadFreshnessStore(t, 20*time.Millisecond)
	now := time.Now()
	store.Write("vm", "v1", "cpu", 42, now)
	time.Sleep(50 * time.Millisecond)

	points, err := store.QueryCommitted("vm", "v1", "cpu", now.Add(-time.Minute), now.Add(time.Minute), 0)
	if err != nil {
		t.Fatalf("QueryCommitted: %v", err)
	}
	if len(points) != 0 {
		t.Fatalf("QueryCommitted committed the buffer: %+v", points)
	}
	points, err = store.Query("vm", "v1", "cpu", now.Add(-time.Minute), now.Add(time.Minute), 0)
	if err != nil || len(points) != 1 {
		t.Fatalf("Query after QueryCommitted = %+v, %v; want the buffered sample", points, err)
	}
}

// A read only commits the buffer for the series it reads. Charts that poll
// other series, such as disk temperatures written synchronously, must not
// restore per-sample commits for everything else.
func TestReadOfOtherSeriesLeavesBufferBatched(t *testing.T) {
	store := newReadFreshnessStore(t, 20*time.Millisecond)
	now := time.Now()
	store.Write("vm", "v1", "cpu", 42, now)
	time.Sleep(50 * time.Millisecond)

	if _, err := store.Query("vm", "v2", "cpu", now.Add(-time.Minute), now.Add(time.Minute), 0); err != nil {
		t.Fatalf("Query other resource: %v", err)
	}
	if _, err := store.QueryMetricTypesBatch("vm", []string{"v1"}, []string{"memory"}, now.Add(-time.Minute), now.Add(time.Minute), 0); err != nil {
		t.Fatalf("Query other metric: %v", err)
	}
	points, err := store.QueryCommitted("vm", "v1", "cpu", now.Add(-time.Minute), now.Add(time.Minute), 0)
	if err != nil {
		t.Fatalf("QueryCommitted: %v", err)
	}
	if len(points) != 0 {
		t.Fatalf("a read of another series committed the buffer: %+v", points)
	}
}

// Close drains the buffer on the ingestion worker, so samples still waiting
// for the minute flush survive a clean stop.
func TestCloseKeepsBufferedSamples(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	cfg := DefaultConfig(dir)
	cfg.FlushInterval = time.Hour
	store, err := NewStore(cfg)
	if err != nil {
		t.Fatalf("NewStore: %v", err)
	}
	now := time.Now()
	store.Write("vm", "v1", "cpu", 42, now)
	if err := store.Close(); err != nil {
		t.Fatalf("Close: %v", err)
	}
	reopened, err := NewStore(cfg)
	if err != nil {
		t.Fatalf("reopen: %v", err)
	}
	defer reopened.Close()
	points, err := reopened.QueryCommitted("vm", "v1", "cpu", now.Add(-time.Minute), now.Add(time.Minute), 0)
	if err != nil || len(points) != 1 {
		t.Fatalf("after Close and reopen = %+v, %v; want the buffered sample", points, err)
	}
}

// A fresh sample of the read's series does not trigger a drain just because
// another series has waited long: staleness is judged per buffered sample.
func TestReadJudgesStalenessPerSeries(t *testing.T) {
	store := newReadFreshnessStore(t, 100*time.Millisecond)
	now := time.Now()
	store.Write("vm", "old", "cpu", 1, now)
	time.Sleep(150 * time.Millisecond)
	store.Write("vm", "new", "cpu", 2, now)

	if _, err := store.Query("vm", "new", "cpu", now.Add(-time.Minute), now.Add(time.Minute), 0); err != nil {
		t.Fatalf("Query: %v", err)
	}
	points, err := store.QueryCommitted("vm", "old", "cpu", now.Add(-time.Minute), now.Add(time.Minute), 0)
	if err != nil {
		t.Fatalf("QueryCommitted: %v", err)
	}
	if len(points) != 0 {
		t.Fatalf("a fresh read drained the buffer for another series: %+v", points)
	}
}

// A read that arrives while another read's flush is in flight waits for that
// commit instead of reading between its detach and its commit.
func TestReadWaitsForInFlightReadFlush(t *testing.T) {
	store := newReadFreshnessStore(t, time.Hour)
	inflight := make(chan struct{})
	store.bufferMu.Lock()
	store.readFlush = inflight
	store.bufferMu.Unlock()

	returned := make(chan struct{})
	go func() {
		_, _ = store.Query("vm", "v1", "cpu", time.Now().Add(-time.Minute), time.Now(), 0)
		close(returned)
	}()
	select {
	case <-returned:
		t.Fatal("read did not wait for the in-flight flush")
	case <-time.After(100 * time.Millisecond):
	}
	close(inflight)
	select {
	case <-returned:
	case <-time.After(syncWriteWaitTimeout):
		t.Fatal("read kept waiting after the in-flight flush committed")
	}
}

// Minute-sized flush batches are up to 50 times larger than the old 500-row
// ones, so the write queue is bounded by samples, not only by requests: over
// the budget an asynchronous batch is dropped as a full queue drops it.
func TestWriteQueueSampleBudgetDropsAsyncBatch(t *testing.T) {
	store := newReadFreshnessStore(t, time.Hour)
	store.queuedSamples.Store(maxQueuedSamples)
	done := make(chan struct{})
	now := time.Now().Truncate(time.Second)
	store.enqueueWrite(writeRequest{
		metrics: []bufferedMetric{{resourceType: "vm", resourceID: "v1", metricType: "cpu", value: 1, timestamp: now, tier: TierRaw}},
		done:    done,
	})
	select {
	case <-done:
	case <-time.After(time.Second):
		t.Fatal("an over-budget batch was queued instead of dropped")
	}
	store.queuedSamples.Store(0)
	points, err := store.QueryCommitted("vm", "v1", "cpu", now.Add(-time.Minute), now.Add(time.Minute), 0)
	if err != nil || len(points) != 0 {
		t.Fatalf("over-budget batch reached the store: %+v, %v", points, err)
	}
}

// Readings left from before a long stop are past raw retention at the next
// start. They must reach the minute tier before they are deleted.
func TestStartupMaintenanceSummarisesBeforeDeleting(t *testing.T) {
	dir := t.TempDir()
	cfg := DefaultConfig(dir)
	cfg.DBPath = filepath.Join(dir, "startup-rollup.db")
	cfg.FlushInterval = time.Hour
	store, err := NewStore(cfg)
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()
	if err := store.WaitForMaintenance(10 * time.Second); err != nil {
		t.Fatal(err)
	}
	at := time.Now().Add(-cfg.RetentionRaw - time.Hour)
	store.WriteBatchSync([]WriteMetric{{ResourceType: "vm", ResourceID: "vm-1", MetricType: "cpu", Value: 42, Timestamp: at, Tier: TierRaw}})
	if err := store.Close(); err != nil {
		t.Fatal(err)
	}
	if store, err = NewStore(cfg); err != nil {
		t.Fatal(err)
	}
	defer store.Close()
	if err := store.WaitForMaintenance(10 * time.Second); err != nil {
		t.Fatal(err)
	}

	var raw, minute int
	if err := store.db.QueryRow(`SELECT COALESCE(SUM(tier = 'raw'), 0), COALESCE(SUM(tier = 'minute'), 0) FROM metrics`).Scan(&raw, &minute); err != nil {
		t.Fatal(err)
	}
	if raw != 0 || minute != 1 {
		t.Fatalf("raw = %d, minute = %d, want 0 and 1", raw, minute)
	}
}
