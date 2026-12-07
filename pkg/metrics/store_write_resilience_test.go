package metrics

import (
	"database/sql"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func openExternalWriteLock(t *testing.T, dbPath string) func() {
	t.Helper()
	locker, err := sql.Open("sqlite", dbPath+"?_pragma=busy_timeout(1000)&_pragma=journal_mode(WAL)")
	if err != nil {
		t.Fatalf("open external lock handle: %v", err)
	}
	locker.SetMaxOpenConns(1)
	if _, err := locker.Exec("BEGIN IMMEDIATE"); err != nil {
		locker.Close()
		t.Fatalf("acquire external write lock: %v", err)
	}
	released := false
	release := func() {
		if released {
			return
		}
		released = true
		_, _ = locker.Exec("ROLLBACK")
		_ = locker.Close()
	}
	t.Cleanup(release)
	return release
}

func TestWriteBatchTimeoutInterruptsLockedWriteAndRecovers(t *testing.T) {
	t.Parallel()

	cfg := DefaultConfig(t.TempDir())
	cfg.DBPath = filepath.Join(filepath.Dir(cfg.DBPath), "metrics.db")
	cfg.BusyTimeout = 80 * time.Millisecond
	store, err := NewStore(cfg)
	if err != nil {
		t.Fatalf("NewStore: %v", err)
	}
	defer store.Close()

	if err := store.WaitForMaintenance(10 * time.Second); err != nil {
		t.Fatalf("WaitForMaintenance: %v", err)
	}

	// Bound the write transaction below the busy_timeout so context expiry
	// aborts after the first blocked attempt instead of retrying five times.
	store.SetWriteTxTimeout(30 * time.Millisecond)

	releaseLock := openExternalWriteLock(t, cfg.DBPath)

	start := time.Now()
	store.WriteBatchSync([]WriteMetric{{
		ResourceType: "vm",
		ResourceID:   "pve:node1:101",
		MetricType:   "cpu",
		Value:        42.5,
		Timestamp:    time.Now().UTC(),
		Tier:         TierRaw,
	}})
	elapsed := time.Since(start)
	if elapsed > 5*time.Second {
		t.Fatalf("locked write batch did not honor writeTxTimeout (elapsed %v)", elapsed)
	}

	stats := store.GetStats()
	if stats.DroppedBatches == 0 {
		t.Fatalf("expected DroppedBatches > 0 after write timeout, got %+v", stats)
	}
	if stats.ConsecutiveWriteErrors == 0 {
		t.Fatalf("expected ConsecutiveWriteErrors > 0 after write timeout, got %+v", stats)
	}
	if stats.LastWriteError == "" {
		t.Fatalf("expected LastWriteError to be populated, got %+v", stats)
	}

	releaseLock()

	// Subsequent write must succeed and clear the error streak.
	store.SetWriteTxTimeout(5 * time.Second)
	store.WriteBatchSync([]WriteMetric{{
		ResourceType: "vm",
		ResourceID:   "pve:node1:101",
		MetricType:   "cpu",
		Value:        55.0,
		Timestamp:    time.Now().UTC(),
		Tier:         TierRaw,
	}})

	recovered := store.GetStats()
	if recovered.ConsecutiveWriteErrors != 0 {
		t.Fatalf("expected ConsecutiveWriteErrors == 0 after recovery, got %d", recovered.ConsecutiveWriteErrors)
	}
	if recovered.LastWriteError != "" {
		t.Fatalf("expected LastWriteError cleared after recovery, got %q", recovered.LastWriteError)
	}
	if recovered.TotalWrites < 1 {
		t.Fatalf("expected TotalWrites >= 1 after recovery, got %d", recovered.TotalWrites)
	}
	if recovered.LastFlush.IsZero() {
		t.Fatal("expected LastFlush to be populated after recovery")
	}
}

func TestWriteAvailabilityBatchTimeoutInterruptsLockedWrite(t *testing.T) {
	t.Parallel()

	cfg := DefaultConfig(t.TempDir())
	cfg.BusyTimeout = 80 * time.Millisecond
	store, err := NewStore(cfg)
	if err != nil {
		t.Fatalf("NewStore: %v", err)
	}
	defer store.Close()

	if err := store.WaitForMaintenance(10 * time.Second); err != nil {
		t.Fatalf("WaitForMaintenance: %v", err)
	}

	store.SetWriteTxTimeout(30 * time.Millisecond)
	releaseLock := openExternalWriteLock(t, cfg.DBPath)

	now := time.Now().UTC()
	start := time.Now()
	if err := store.WriteAvailabilityObservationSync(AvailabilityObservation{
		ObservationID:   "obs-timeout-1",
		TargetID:        "target-1",
		ConfigRevision:  1,
		Outcome:         AvailabilityReachable,
		ObservedAt:      now,
		TimelineAt:      now,
		IngestedAt:      now,
		ValidFor:        5 * time.Minute,
		ExecutionSource: AvailabilitySourceLocal,
	}); err != nil {
		t.Fatalf("WriteAvailabilityObservationSync: %v", err)
	}
	if elapsed := time.Since(start); elapsed > 5*time.Second {
		t.Fatalf("locked availability write did not honor writeTxTimeout (elapsed %v)", elapsed)
	}

	stats := store.GetStats()
	if stats.ConsecutiveWriteErrors == 0 || stats.DroppedBatches == 0 {
		t.Fatalf("expected availability timeout to record error and dropped batch, got %+v", stats)
	}

	releaseLock()

	store.SetWriteTxTimeout(5 * time.Second)
	if err := store.WriteAvailabilityObservationSync(AvailabilityObservation{
		ObservationID:   "obs-recover-2",
		TargetID:        "target-1",
		ConfigRevision:  1,
		Outcome:         AvailabilityReachable,
		ObservedAt:      now.Add(time.Minute),
		TimelineAt:      now.Add(time.Minute),
		IngestedAt:      now.Add(time.Minute),
		ValidFor:        5 * time.Minute,
		ExecutionSource: AvailabilitySourceLocal,
	}); err != nil {
		t.Fatalf("recovery WriteAvailabilityObservationSync: %v", err)
	}

	recovered := store.GetStats()
	if recovered.ConsecutiveWriteErrors != 0 || recovered.LastWriteError != "" {
		t.Fatalf("expected availability write recovery to clear error state, got %+v", recovered)
	}
}

func TestStoreIngestionStallDetectionAndSuppression(t *testing.T) {
	t.Parallel()

	s := &Store{
		writeCh: make(chan writeRequest, 4),
		stopCh:  make(chan struct{}),
	}

	base := time.Date(2026, 12, 7, 10, 0, 0, 0, time.UTC)

	// Idle store is never stalled.
	if _, stalled := s.IngestionStall(base, 3*time.Minute); stalled {
		t.Fatal("idle store must not report stalled")
	}

	// Active write below threshold is not stalled.
	s.lastWriteSuccessNano.Store(base.Add(-5 * time.Minute).UnixNano())
	s.activeWriteStartNano.Store(base.Add(-2 * time.Minute).UnixNano())
	if _, stalled := s.IngestionStall(base, 3*time.Minute); stalled {
		t.Fatal("active write below stall threshold must not report stalled")
	}

	// Active write at or past threshold reports stalled with last success time.
	s.activeWriteStartNano.Store(base.Add(-4 * time.Minute).UnixNano())
	stalledAt, stalled := s.IngestionStall(base, 3*time.Minute)
	if !stalled {
		t.Fatal("expected active write past threshold to report stalled")
	}
	if !stalledAt.Equal(base.Add(-5 * time.Minute)) {
		t.Fatalf("stalledAt = %s, want %s", stalledAt, base.Add(-5*time.Minute))
	}

	// One-time startup maintenance suppresses stall reporting.
	s.startupMaintenanceActive.Store(true)
	if _, stalled := s.IngestionStall(base, 3*time.Minute); stalled {
		t.Fatal("startup maintenance must suppress ingestion stall reporting")
	}
	s.startupMaintenanceActive.Store(false)

	// Consecutive write errors past threshold also report stalled even when no
	// single transaction is currently stuck in flight.
	s.activeWriteStartNano.Store(0)
	s.consecutiveWriteErrors.Store(4)
	s.firstConsecutiveErrorNano.Store(base.Add(-4 * time.Minute).UnixNano())
	stalledAt, stalled = s.IngestionStall(base, 3*time.Minute)
	if !stalled {
		t.Fatal("expected sustained consecutive write errors to report stalled")
	}
	if !stalledAt.Equal(base.Add(-5 * time.Minute)) {
		t.Fatalf("error-streak stalledAt = %s, want %s", stalledAt, base.Add(-5*time.Minute))
	}

	// Recording a successful write clears the stall immediately.
	s.recordWriteSuccess(3)
	if _, stalled := s.IngestionStall(base.Add(time.Second), 3*time.Minute); stalled {
		t.Fatal("store must clear stalled state after a successful write")
	}
}

func TestStoreDroppedBatchCountersAndErrorSummary(t *testing.T) {
	t.Parallel()

	s := &Store{
		writeCh: make(chan writeRequest, 1),
		stopCh:  make(chan struct{}),
	}
	s.writeCh <- writeRequest{metrics: []bufferedMetric{{}}}

	// Enqueue into a full channel increments DroppedBatches.
	s.enqueueWrite(writeRequest{metrics: []bufferedMetric{{resourceType: "vm", resourceID: "a", metricType: "cpu"}}})
	if got := s.droppedBatches.Load(); got != 1 {
		t.Fatalf("droppedBatches after full channel = %d, want 1", got)
	}

	s.recordWriteFailure(sql.ErrTxDone, true)
	if got := s.droppedBatches.Load(); got != 2 {
		t.Fatalf("droppedBatches after write failure = %d, want 2", got)
	}
	if got := s.lastWriteErrorText(); !strings.Contains(got, "transaction") {
		t.Fatalf("lastWriteErrorText = %q, expected transaction error text", got)
	}
}
