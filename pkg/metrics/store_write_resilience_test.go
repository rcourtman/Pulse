package metrics

import (
	"context"
	"database/sql"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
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

// TestWriteBatchTimeoutInterruptsLongBusyTimeoutAndRecovers proves that a short
// writeTxTimeout interrupts a 10-second SQLite busy_timeout promptly (requiring
// driver-level cancellation-aware busy waits) and recovers once the lock clears.
func TestWriteBatchTimeoutInterruptsLongBusyTimeoutAndRecovers(t *testing.T) {
	t.Parallel()

	cfg := DefaultConfig(t.TempDir())
	cfg.DBPath = filepath.Join(filepath.Dir(cfg.DBPath), "metrics.db")
	cfg.BusyTimeout = 10 * time.Second
	store, err := NewStore(cfg)
	if err != nil {
		t.Fatalf("NewStore: %v", err)
	}
	defer store.Close()

	if err := store.WaitForMaintenance(10 * time.Second); err != nil {
		t.Fatalf("WaitForMaintenance: %v", err)
	}

	// Deadline is 66x shorter than BusyTimeout (150ms vs 10s).
	store.SetWriteTxTimeout(150 * time.Millisecond)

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
	if elapsed > 1500*time.Millisecond {
		t.Fatalf("locked write batch did not interrupt 10s busy_timeout within 1.5s (elapsed %v)", elapsed)
	}

	health := store.IngestionHealth()
	if health.DroppedBatches == 0 {
		t.Fatalf("expected DroppedBatches > 0 after write timeout, got %+v", health)
	}
	if health.ConsecutiveWriteErrors == 0 {
		t.Fatalf("expected ConsecutiveWriteErrors > 0 after write timeout, got %+v", health)
	}
	if health.LastWriteError == "" {
		t.Fatalf("expected LastWriteError to be populated, got %+v", health)
	}

	releaseLock()

	// Subsequent write must succeed and clear the error streak.
	store.SetWriteTxTimeout(5 * time.Second)
	ts := time.Now().UTC().Truncate(time.Second)
	store.WriteBatchSync([]WriteMetric{{
		ResourceType: "vm",
		ResourceID:   "pve:node1:101",
		MetricType:   "cpu",
		Value:        55.0,
		Timestamp:    ts,
		Tier:         TierRaw,
	}})

	recovered := store.IngestionHealth()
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

	pts, err := store.Query("vm", "pve:node1:101", "cpu", ts.Add(-time.Minute), ts.Add(time.Minute), 0)
	if err != nil {
		t.Fatalf("Query after recovery: %v", err)
	}
	if len(pts) != 1 || pts[0].Value != 55.0 {
		t.Fatalf("unexpected persisted points after recovery: %+v", pts)
	}
}

// TestWriteAvailabilityBatchTimeoutInterruptsLongBusyTimeout proves availability
// writes honor a short context deadline against a 10-second busy_timeout.
func TestWriteAvailabilityBatchTimeoutInterruptsLongBusyTimeout(t *testing.T) {
	t.Parallel()

	cfg := DefaultConfig(t.TempDir())
	cfg.BusyTimeout = 10 * time.Second
	store, err := NewStore(cfg)
	if err != nil {
		t.Fatalf("NewStore: %v", err)
	}
	defer store.Close()

	if err := store.WaitForMaintenance(10 * time.Second); err != nil {
		t.Fatalf("WaitForMaintenance: %v", err)
	}

	store.SetWriteTxTimeout(150 * time.Millisecond)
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
	if elapsed := time.Since(start); elapsed > 1500*time.Millisecond {
		t.Fatalf("locked availability write did not interrupt 10s busy_timeout within 1.5s (elapsed %v)", elapsed)
	}

	health := store.IngestionHealth()
	if health.ConsecutiveWriteErrors == 0 || health.DroppedBatches == 0 {
		t.Fatalf("expected availability timeout to record error and dropped batch, got %+v", health)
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

	recovered := store.IngestionHealth()
	if recovered.ConsecutiveWriteErrors != 0 || recovered.LastWriteError != "" {
		t.Fatalf("expected availability write recovery to clear error state, got %+v", recovered)
	}
}

// TestSQLiteCommitHonorsBeginTxContextUnderLongBusyTimeout proves that the
// pinned SQLite driver interrupts a blocked COMMIT (waiting for an EXCLUSIVE
// lock behind a reader's SHARED lock) using the BeginTx context instead of
// waiting out busy_timeout.
func TestSQLiteCommitHonorsBeginTxContextUnderLongBusyTimeout(t *testing.T) {
	t.Parallel()

	dbPath := filepath.Join(t.TempDir(), "commit_cancel.db")
	dsn := dbPath + "?_pragma=busy_timeout(10000)&_pragma=journal_mode(DELETE)"

	writerDB, err := sql.Open("sqlite", dsn)
	if err != nil {
		t.Fatalf("open writer db: %v", err)
	}
	defer writerDB.Close()
	writerDB.SetMaxOpenConns(1)

	if _, err := writerDB.Exec(`CREATE TABLE items (id INTEGER PRIMARY KEY)`); err != nil {
		t.Fatalf("create table: %v", err)
	}

	readerDB, err := sql.Open("sqlite", dsn)
	if err != nil {
		t.Fatalf("open reader db: %v", err)
	}
	defer readerDB.Close()
	readerDB.SetMaxOpenConns(1)

	// Hold a SHARED read lock so the writer's INSERT (RESERVED lock) succeeds
	// while its COMMIT (requiring EXCLUSIVE lock) blocks in SQLite's busy wait.
	readTx, err := readerDB.Begin()
	if err != nil {
		t.Fatalf("begin reader tx: %v", err)
	}
	var count int
	if err := readTx.QueryRow(`SELECT COUNT(*) FROM items`).Scan(&count); err != nil {
		_ = readTx.Rollback()
		t.Fatalf("reader select: %v", err)
	}

	ctx, cancel := context.WithTimeout(context.Background(), 150*time.Millisecond)
	defer cancel()

	tx, err := writerDB.BeginTx(ctx, nil)
	if err != nil {
		_ = readTx.Rollback()
		t.Fatalf("BeginTx: %v", err)
	}
	if _, err := tx.ExecContext(ctx, `INSERT INTO items (id) VALUES (1)`); err != nil {
		_ = tx.Rollback()
		_ = readTx.Rollback()
		t.Fatalf("INSERT under RESERVED lock should succeed immediately: %v", err)
	}

	commitStart := time.Now()
	commitErr := tx.Commit()
	commitElapsed := time.Since(commitStart)
	if commitErr == nil {
		_ = readTx.Rollback()
		t.Fatal("expected blocked COMMIT to fail when BeginTx context expires")
	}
	if commitElapsed > 1500*time.Millisecond {
		_ = readTx.Rollback()
		t.Fatalf("blocked COMMIT did not honor 150ms BeginTx context against 10s busy_timeout (elapsed %v, err=%v)", commitElapsed, commitErr)
	}

	// Release the reader lock and verify the writer connection recovered cleanly.
	if err := readTx.Rollback(); err != nil {
		t.Fatalf("rollback reader tx: %v", err)
	}
	if _, err := writerDB.Exec(`INSERT INTO items (id) VALUES (2)`); err != nil {
		t.Fatalf("subsequent write after cancelled COMMIT failed: %v", err)
	}
	if err := writerDB.QueryRow(`SELECT COUNT(*) FROM items`).Scan(&count); err != nil {
		t.Fatalf("count after recovery: %v", err)
	}
	if count != 1 {
		t.Fatalf("expected only committed recovery row (count=1), got %d", count)
	}
}

// TestCancellationAfterAcquiringWALWriterLockReleasesStoreWriter proves that
// cancelling a transaction after it has acquired the WAL writer lock rolls back
// cleanly and leaves the Store writer able to commit immediately afterward.
func TestCancellationAfterAcquiringWALWriterLockReleasesStoreWriter(t *testing.T) {
	t.Parallel()

	cfg := DefaultConfig(t.TempDir())
	cfg.BusyTimeout = 5 * time.Second
	store, err := NewStore(cfg)
	if err != nil {
		t.Fatalf("NewStore: %v", err)
	}
	defer store.Close()

	if err := store.WaitForMaintenance(10 * time.Second); err != nil {
		t.Fatalf("WaitForMaintenance: %v", err)
	}

	ctx, cancel := context.WithCancel(context.Background())
	tx, err := store.db.BeginTx(ctx, nil)
	if err != nil {
		cancel()
		t.Fatalf("BeginTx: %v", err)
	}
	ts := time.Now().UTC().Truncate(time.Second)
	if _, err := tx.ExecContext(ctx, `
		INSERT INTO metrics (resource_type, resource_id, metric_type, value, timestamp, tier)
		VALUES ('vm', 'lock-test', 'cpu', 10.0, ?, 'raw')
	`, ts.Unix()); err != nil {
		_ = tx.Rollback()
		cancel()
		t.Fatalf("acquire WAL writer lock via INSERT: %v", err)
	}

	// Cancel context after acquiring the WAL writer lock; Commit must fail and
	// release the WAL write lock so Store ingestion proceeds immediately.
	cancel()
	if err := tx.Commit(); err == nil {
		t.Fatal("expected Commit on cancelled transaction to fail")
	}

	start := time.Now()
	store.WriteBatchSync([]WriteMetric{{
		ResourceType: "vm",
		ResourceID:   "after-cancel",
		MetricType:   "cpu",
		Value:        77.0,
		Timestamp:    ts,
		Tier:         TierRaw,
	}})
	if elapsed := time.Since(start); elapsed > 2*time.Second {
		t.Fatalf("Store write blocked after cancelled WAL writer (elapsed %v)", elapsed)
	}

	pts, err := store.Query("vm", "after-cancel", "cpu", ts.Add(-time.Minute), ts.Add(time.Minute), 0)
	if err != nil || len(pts) != 1 || pts[0].Value != 77.0 {
		t.Fatalf("expected recovery write to persist, got pts=%+v err=%v", pts, err)
	}
	if cancelledPts, err := store.Query("vm", "lock-test", "cpu", ts.Add(-time.Minute), ts.Add(time.Minute), 0); err != nil || len(cancelledPts) != 0 {
		t.Fatalf("expected cancelled WAL writer row to roll back, got pts=%+v err=%v", cancelledPts, err)
	}
}

// TestAvailabilityWritePartialFailureRollsBackAndPreservesErrorState verifies
// that SQL failures in availability persistence roll back atomically (leaving
// zero partial rows) and never clear prior write errors or report false success.
func TestAvailabilityWritePartialFailureRollsBackAndPreservesErrorState(t *testing.T) {
	t.Parallel()

	cfg := DefaultConfig(t.TempDir())
	cfg.BusyTimeout = 50 * time.Millisecond
	store, err := NewStore(cfg)
	if err != nil {
		t.Fatalf("NewStore: %v", err)
	}
	defer store.Close()

	if err := store.WaitForMaintenance(10 * time.Second); err != nil {
		t.Fatalf("WaitForMaintenance: %v", err)
	}

	// Case 1: SQLITE_BUSY without context timeout must fail all retries,
	// increment error counters, and never commit an empty transaction as success.
	store.SetWriteTxTimeout(5 * time.Second)
	releaseLock := openExternalWriteLock(t, cfg.DBPath)
	now := time.Now().UTC()
	if err := store.WriteAvailabilityObservationSync(AvailabilityObservation{
		ObservationID:   "obs-busy-1",
		TargetID:        "target-busy",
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
	releaseLock()

	busyHealth := store.IngestionHealth()
	if busyHealth.ConsecutiveWriteErrors == 0 || busyHealth.DroppedBatches == 0 {
		t.Fatalf("SQLITE_BUSY availability write must record failure and drop, got %+v", busyHealth)
	}
	if busyHealth.TotalWrites != 0 {
		t.Fatalf("SQLITE_BUSY availability write must not increment TotalWrites, got %d", busyHealth.TotalWrites)
	}

	// Case 2: Non-retryable SQL error partway through insertAvailabilityObservation
	// (after availability_observations and availability_revision_boundaries succeed,
	// failing on availability_history_buckets) must roll back the entire transaction
	// and preserve the error streak.
	if _, err := store.db.Exec(`
		CREATE TRIGGER fail_broken_target_buckets
		BEFORE INSERT ON availability_history_buckets
		WHEN NEW.target_id = 'broken-target'
		BEGIN
			SELECT RAISE(ABORT, 'injected bucket failure');
		END;
	`); err != nil {
		t.Fatalf("create trigger: %v", err)
	}

	prevErrors := busyHealth.ConsecutiveWriteErrors
	prevDrops := busyHealth.DroppedBatches
	if err := store.WriteAvailabilityObservationSync(AvailabilityObservation{
		ObservationID:   "obs-partial-1",
		TargetID:        "broken-target",
		ConfigRevision:  1,
		Outcome:         AvailabilityReachable,
		ObservedAt:      now.Add(time.Minute),
		TimelineAt:      now.Add(time.Minute),
		IngestedAt:      now.Add(time.Minute),
		ValidFor:        5 * time.Minute,
		ExecutionSource: AvailabilitySourceLocal,
	}); err != nil {
		t.Fatalf("WriteAvailabilityObservationSync (broken-target): %v", err)
	}

	raw, buckets, boundaries, err := store.AvailabilityHistoryRowCounts("broken-target")
	if err != nil {
		t.Fatalf("AvailabilityHistoryRowCounts: %v", err)
	}
	if raw != 0 || buckets != 0 || boundaries != 0 {
		t.Fatalf("partial availability failure leaked rows: raw=%d buckets=%d boundaries=%d", raw, buckets, boundaries)
	}

	afterPartial := store.IngestionHealth()
	if afterPartial.ConsecutiveWriteErrors <= prevErrors {
		t.Fatalf("expected ConsecutiveWriteErrors to increase past %d, got %d", prevErrors, afterPartial.ConsecutiveWriteErrors)
	}
	if afterPartial.DroppedBatches <= prevDrops {
		t.Fatalf("expected DroppedBatches to increase past %d, got %d", prevDrops, afterPartial.DroppedBatches)
	}
	if !strings.Contains(afterPartial.LastWriteError, "injected bucket failure") {
		t.Fatalf("LastWriteError = %q, want injected bucket failure", afterPartial.LastWriteError)
	}
	if afterPartial.TotalWrites != 0 {
		t.Fatalf("failed availability batch must not increment TotalWrites, got %d", afterPartial.TotalWrites)
	}

	// Case 3: Deleting an availability target cleanly clears prior error streaks.
	store.DeleteAvailabilityTargetHistory("broken-target")
	afterDelete := store.IngestionHealth()
	if afterDelete.ConsecutiveWriteErrors != 0 || afterDelete.LastWriteError != "" {
		t.Fatalf("successful availability target deletion should clear prior error streak, got %+v", afterDelete)
	}
}

// TestMetricsBatchRowErrorsDoNotReportUnqualifiedSuccess proves that non-retryable
// per-row insert failures are never masked as a clean healthy write.
func TestMetricsBatchRowErrorsDoNotReportUnqualifiedSuccess(t *testing.T) {
	t.Parallel()

	cfg := DefaultConfig(t.TempDir())
	store, err := NewStore(cfg)
	if err != nil {
		t.Fatalf("NewStore: %v", err)
	}
	defer store.Close()

	if err := store.WaitForMaintenance(10 * time.Second); err != nil {
		t.Fatalf("WaitForMaintenance: %v", err)
	}

	if _, err := store.db.Exec(`
		CREATE TRIGGER fail_bad_metric_row
		BEFORE INSERT ON metrics
		WHEN NEW.resource_id = 'bad-row'
		BEGIN
			SELECT RAISE(ABORT, 'injected metric row error');
		END;
	`); err != nil {
		t.Fatalf("create trigger: %v", err)
	}

	now := time.Now().UTC().Truncate(time.Second)

	// All-failed batch must roll back and record failure + dropped batch.
	store.WriteBatchSync([]WriteMetric{{
		ResourceType: "vm",
		ResourceID:   "bad-row",
		MetricType:   "cpu",
		Value:        10,
		Timestamp:    now,
		Tier:         TierRaw,
	}})
	allFailed := store.IngestionHealth()
	if allFailed.ConsecutiveWriteErrors == 0 || allFailed.DroppedBatches == 0 {
		t.Fatalf("all-failed metrics batch must record failure and drop, got %+v", allFailed)
	}
	if allFailed.TotalWrites != 0 {
		t.Fatalf("all-failed metrics batch must not increment TotalWrites, got %d", allFailed.TotalWrites)
	}

	// Partially failed batch commits good rows but keeps error streak non-zero.
	store.WriteBatchSync([]WriteMetric{
		{
			ResourceType: "vm",
			ResourceID:   "good-row",
			MetricType:   "cpu",
			Value:        20,
			Timestamp:    now,
			Tier:         TierRaw,
		},
		{
			ResourceType: "vm",
			ResourceID:   "bad-row",
			MetricType:   "cpu",
			Value:        30,
			Timestamp:    now,
			Tier:         TierRaw,
		},
	})
	partial := store.IngestionHealth()
	if partial.TotalWrites != 1 {
		t.Fatalf("expected 1 committed good row in TotalWrites, got %d", partial.TotalWrites)
	}
	if partial.ConsecutiveWriteErrors == 0 || !strings.Contains(partial.LastWriteError, "injected metric row error") {
		t.Fatalf("partially failed metrics batch must retain failure state, got %+v", partial)
	}
}

// TestProgressWithinCoalescedProcessingGroupDoesNotFalseStall verifies that
// stall detection tracks individual write operations rather than the total age
// of a multi-request coalesced processing group making steady progress.
func TestProgressWithinCoalescedProcessingGroupDoesNotFalseStall(t *testing.T) {
	t.Parallel()

	cfg := DefaultConfig(t.TempDir())
	cfg.BusyTimeout = 2 * time.Second
	store, err := NewStore(cfg)
	if err != nil {
		t.Fatalf("NewStore: %v", err)
	}
	defer store.Close()

	if err := store.WaitForMaintenance(10 * time.Second); err != nil {
		t.Fatalf("WaitForMaintenance: %v", err)
	}

	// Keep the store's background stall threshold well above a single SQLite
	// write under -race contention; per-operation progress vs. coalesced group
	// span is asserted directly against each operation's recorded start time.
	store.SetIngestionStallAfter(5 * time.Second)

	now := time.Now().UTC()
	var requests []writeRequest
	for i := 0; i < 4; i++ {
		ts := now.Add(time.Duration(i) * time.Second)
		requests = append(requests, writeRequest{
			availability: []AvailabilityObservation{{
				ObservationID:   "obs-group-" + string(rune('a'+i)),
				TargetID:        "target-group",
				ConfigRevision:  1,
				Outcome:         AvailabilityReachable,
				ObservedAt:      ts,
				TimelineAt:      ts,
				IngestedAt:      ts,
				ValidFor:        5 * time.Minute,
				ExecutionSource: AvailabilitySourceLocal,
			}},
		})
	}

	// Pace each operation inside ONE single processWriteRequests(requests) call
	// so the total coalesced group spans >= 150ms across 4 distinct write ops.
	// On the final op (immediately after beginActiveWrite records the fresh
	// activeWriteStartNano and before SQLite I/O begins), verify IngestionStall
	// does NOT trigger for a threshold strictly smaller than the coalesced group
	// age since op 0. This proves stall age resets per write operation without
	// racing a tight fixed wall-clock budget against SQLite fsync under -race.
	var (
		hookMu                  sync.Mutex
		opStarts                []int64
		opPhases                []int32
		coalescedGroupFalseTrip bool
		checkedGroupThreshold   bool
	)
	store.setBeforeWriteOpHook(func(phase int32) {
		activeNS := store.activeWriteStartNano.Load()
		checkNow := time.Now().UTC()

		hookMu.Lock()
		opStarts = append(opStarts, activeNS)
		opPhases = append(opPhases, phase)
		firstNS := opStarts[0]
		opIndex := len(opStarts) - 1
		hookMu.Unlock()

		if opIndex == len(requests)-1 && firstNS > 0 {
			groupElapsed := checkNow.Sub(time.Unix(0, firstNS).UTC())
			if groupElapsed >= 100*time.Millisecond {
				// Threshold is strictly below the coalesced group age since op 0,
				// so a group-scoped activeWriteStartNano would always trip stalled,
				// while a freshly reset per-op timestamp has virtually zero age.
				threshold := groupElapsed - 10*time.Millisecond
				if _, stalled := store.IngestionStall(checkNow, threshold); stalled {
					hookMu.Lock()
					coalescedGroupFalseTrip = true
					hookMu.Unlock()
				}
				hookMu.Lock()
				checkedGroupThreshold = true
				hookMu.Unlock()
			}
		}

		// Sleep on ops 0..n-2 so each subsequent op starts measurably later than
		// the previous op and the full coalesced group spans >= 150ms.
		if opIndex < len(requests)-1 {
			time.Sleep(50 * time.Millisecond)
		}
	})
	defer store.setBeforeWriteOpHook(nil)

	// Concurrently poll IngestionStall and IngestionHealth during the coalesced
	// group so -race exercises lock-free stall probes against active writes.
	var sawConcurrentStall atomic.Bool
	stopPoll := make(chan struct{})
	pollDone := make(chan struct{})
	go func() {
		defer close(pollDone)
		ticker := time.NewTicker(10 * time.Millisecond)
		defer ticker.Stop()
		for {
			select {
			case <-stopPoll:
				return
			case <-ticker.C:
				if _, stalled := store.IngestionStall(time.Now(), 5*time.Second); stalled {
					sawConcurrentStall.Store(true)
				}
				if store.IngestionHealth().WriteStalled {
					sawConcurrentStall.Store(true)
				}
			}
		}
	}()

	groupStart := time.Now()
	store.processWriteRequests(requests)
	close(stopPoll)
	<-pollDone

	if time.Since(groupStart) < 150*time.Millisecond {
		t.Fatalf("test expected single coalesced group span >= 150ms, got %v", time.Since(groupStart))
	}

	hookMu.Lock()
	gotStarts := append([]int64(nil), opStarts...)
	gotPhases := append([]int32(nil), opPhases...)
	falseTrip := coalescedGroupFalseTrip
	checkedThreshold := checkedGroupThreshold
	hookMu.Unlock()

	if len(gotStarts) != len(requests) {
		t.Fatalf("expected %d per-operation active-write cycles in coalesced group, got %d", len(requests), len(gotStarts))
	}
	for i := range gotStarts {
		if gotStarts[i] <= 0 {
			t.Fatalf("op %d recorded non-positive activeWriteStartNano=%d", i, gotStarts[i])
		}
		if gotPhases[i] != writePhaseAvailabilityBatch {
			t.Fatalf("op %d active phase = %d, want %d", i, gotPhases[i], writePhaseAvailabilityBatch)
		}
		if i > 0 && gotStarts[i] <= gotStarts[i-1] {
			t.Fatalf("op %d activeWriteStartNano (%d) did not advance past op %d (%d)", i, gotStarts[i], i-1, gotStarts[i-1])
		}
	}
	if !checkedThreshold {
		t.Fatal("expected coalesced group threshold check to execute on final operation")
	}
	if falseTrip {
		t.Fatal("steady per-transaction progress inside a coalesced group triggered a false ingestion stall")
	}
	if sawConcurrentStall.Load() {
		t.Fatal("concurrent stall poller reported false ingestion stall during healthy coalesced writes")
	}
	if active := store.activeWriteStartNano.Load(); active != 0 {
		t.Fatalf("expected activeWriteStartNano cleared after coalesced group, got %d", active)
	}
	if _, stalled := store.IngestionStall(time.Now(), 10*time.Millisecond); stalled {
		t.Fatal("idle store reported stalled immediately after coalesced group completed")
	}
	if raw, _, _, err := store.AvailabilityHistoryRowCounts("target-group"); err != nil || raw != int64(len(requests)) {
		t.Fatalf("expected %d persisted availability rows after coalesced group, got raw=%d err=%v", len(requests), raw, err)
	}
}

// TestCloseCancelsActiveBlockedWriteTransactionWithinBudget verifies that Close
// actively cancels an already-running blocked write transaction before the
// shutdown deadline instead of waiting out the transaction or busy timeout.
func TestCloseCancelsActiveBlockedWriteTransactionWithinBudget(t *testing.T) {
	t.Parallel()

	cfg := DefaultConfig(t.TempDir())
	cfg.BusyTimeout = 10 * time.Second
	store, err := NewStore(cfg)
	if err != nil {
		t.Fatalf("NewStore: %v", err)
	}
	if err := store.WaitForMaintenance(10 * time.Second); err != nil {
		t.Fatalf("WaitForMaintenance: %v", err)
	}

	store.SetWriteTxTimeout(10 * time.Second)
	store.SetShutdownTimeout(400 * time.Millisecond)

	releaseLock := openExternalWriteLock(t, cfg.DBPath)
	defer releaseLock()

	writeDone := make(chan struct{})
	go func() {
		defer close(writeDone)
		store.WriteBatchSync([]WriteMetric{{
			ResourceType: "vm",
			ResourceID:   "shutdown-blocked",
			MetricType:   "cpu",
			Value:        15.0,
			Timestamp:    time.Now().UTC(),
			Tier:         TierRaw,
		}})
	}()

	// Wait until backgroundWorker is actively inside writeBatch.
	waitDeadline := time.Now().Add(2 * time.Second)
	for time.Now().Before(waitDeadline) {
		if store.IngestionHealth().ActiveWritePhase == "metrics_batch" {
			break
		}
		time.Sleep(10 * time.Millisecond)
	}
	if phase := store.IngestionHealth().ActiveWritePhase; phase != "metrics_batch" {
		t.Fatalf("expected worker to enter metrics_batch before Close, got phase %q", phase)
	}

	closeStart := time.Now()
	closeErr := store.Close()
	closeElapsed := time.Since(closeStart)
	if closeErr != nil {
		t.Fatalf("expected Close to cancel active blocked write within budget and return nil, got %v (elapsed %v)", closeErr, closeElapsed)
	}
	if closeElapsed > 2*time.Second {
		t.Fatalf("Close waited too long for active blocked write (elapsed %v)", closeElapsed)
	}

	select {
	case <-writeDone:
	case <-time.After(2 * time.Second):
		t.Fatal("WriteBatchSync caller did not unblock on Close")
	}
}

// TestCloseReturnsErrorWhenIngestionWorkerTimesOut ensures Close does not return
// nil (which causes callers to log a clean close) when doneCh fails to finish.
func TestCloseReturnsErrorWhenIngestionWorkerTimesOut(t *testing.T) {
	t.Parallel()

	cfg := DefaultConfig(t.TempDir())
	store, err := NewStore(cfg)
	if err != nil {
		t.Fatalf("NewStore: %v", err)
	}
	// Replace doneCh with a channel that never closes after shutting down real
	// workers cleanly first, or simulate directly on a dedicated struct using a
	// fresh DB handle.
	if err := store.Close(); err != nil {
		t.Fatalf("initial clean Close: %v", err)
	}

	stuck := &Store{
		db:                store.db,
		stopCh:            make(chan struct{}),
		doneCh:            make(chan struct{}), // never closed
		maintenanceDoneCh: make(chan struct{}),
	}
	stuck.SetShutdownTimeout(30 * time.Millisecond)

	err = stuck.Close()
	if err == nil || !strings.Contains(err.Error(), "ingestion shutdown timed out") {
		t.Fatalf("expected ingestion shutdown timeout error, got %v", err)
	}
}

// TestStallWatcherCapturesBoundedStacksOncePerEpisode verifies the independent
// stall watcher emits one bounded goroutine snapshot on stall entry and resets
// after recovery.
func TestStallWatcherCapturesBoundedStacksOncePerEpisode(t *testing.T) {
	t.Parallel()

	cfg := DefaultConfig(t.TempDir())
	cfg.BusyTimeout = 10 * time.Second
	store, err := NewStore(cfg)
	if err != nil {
		t.Fatalf("NewStore: %v", err)
	}
	defer store.Close()

	if err := store.WaitForMaintenance(10 * time.Second); err != nil {
		t.Fatalf("WaitForMaintenance: %v", err)
	}

	store.SetWriteTxTimeout(5 * time.Second)
	store.SetIngestionStallAfter(40 * time.Millisecond)
	store.SetStallCheckInterval(15 * time.Millisecond)

	type stallEvent struct {
		stalled   bool
		health    IngestionHealth
		stacks    string
		truncated bool
	}
	var mu sync.Mutex
	var events []stallEvent
	stallCh := make(chan struct{}, 4)
	recoverCh := make(chan struct{}, 4)
	store.setStallHook(func(stalled bool, health IngestionHealth, stacks string, truncated bool) {
		mu.Lock()
		events = append(events, stallEvent{stalled: stalled, health: health, stacks: stacks, truncated: truncated})
		mu.Unlock()
		if stalled {
			select {
			case stallCh <- struct{}{}:
			default:
			}
		} else {
			select {
			case recoverCh <- struct{}{}:
			default:
			}
		}
	})

	releaseLock := openExternalWriteLock(t, cfg.DBPath)
	writeDone := make(chan struct{})
	go func() {
		defer close(writeDone)
		store.WriteBatchSync([]WriteMetric{{
			ResourceType: "vm",
			ResourceID:   "watcher-test",
			MetricType:   "cpu",
			Value:        33.0,
			Timestamp:    time.Now().UTC(),
			Tier:         TierRaw,
		}})
	}()

	// Wait for the real stallWatcher goroutine to fire on its own.
	select {
	case <-stallCh:
	case <-time.After(2 * time.Second):
		releaseLock()
		t.Fatal("stall watcher did not capture stall episode")
	}

	// Let several watcher intervals pass while still stalled to verify one-shot
	// capture per episode (no log/stack spam).
	time.Sleep(75 * time.Millisecond)

	mu.Lock()
	if len(events) != 1 || !events[0].stalled {
		mu.Unlock()
		releaseLock()
		t.Fatalf("expected exactly 1 stall event, got %d", len(events))
	}
	ev := events[0]
	mu.Unlock()

	if ev.health.ActiveWritePhase != "metrics_batch" {
		releaseLock()
		t.Fatalf("expected ActiveWritePhase=metrics_batch, got %q", ev.health.ActiveWritePhase)
	}
	if !strings.Contains(ev.stacks, "pkg/metrics") {
		releaseLock()
		t.Fatalf("expected captured stacks to include pkg/metrics frames, got %q", ev.stacks)
	}
	if len(ev.stacks) > maxStallStackBytes {
		releaseLock()
		t.Fatalf("captured stacks exceeded %d byte cap: %d", maxStallStackBytes, len(ev.stacks))
	}

	// Release lock and verify the real watcher records recovery and resets latch.
	releaseLock()
	select {
	case <-writeDone:
	case <-time.After(5 * time.Second):
		t.Fatal("blocked write did not complete after lock release")
	}

	select {
	case <-recoverCh:
	case <-time.After(2 * time.Second):
		t.Fatal("stall watcher did not record recovery")
	}

	mu.Lock()
	defer mu.Unlock()
	if len(events) != 2 || events[1].stalled {
		t.Fatalf("expected 1 stall + 1 recovery event, got %+v", events)
	}
}

func TestFilterMetricsStallStacksFiltersAndBoundsOutput(t *testing.T) {
	t.Parallel()

	raw := strings.Join([]string{
		"goroutine 1 [running]:\nmain.unrelated()\n\t/app/main.go:10",
		"goroutine 2 [IO wait]:\ngithub.com/rcourtman/pulse-go-rewrite/pkg/metrics.(*Store).writeBatchOnce()\n\t/app/pkg/metrics/store.go:1500\nmodernc.org/libc.Xusleep()\n\t/mod/libc/libc.go:42",
		"goroutine 3 [select]:\ndatabase/sql.(*DB).connectionOpener()\n\t/go/src/database/sql/sql.go:1200",
		"goroutine 4 [chan receive]:\nnet/http.(*Server).Serve()\n\t/go/src/net/http/server.go:3000",
	}, "\n\n")

	filtered, truncated := filterMetricsStallStacks(raw, 4096)
	if truncated {
		t.Fatal("expected small filtered snapshot not to be truncated")
	}
	if strings.Contains(filtered, "main.unrelated") || strings.Contains(filtered, "net/http") {
		t.Fatalf("unrelated goroutines should be excluded, got:\n%s", filtered)
	}
	if !strings.Contains(filtered, "pkg/metrics") || !strings.Contains(filtered, "modernc.org/libc.Xusleep") || !strings.Contains(filtered, "database/sql") {
		t.Fatalf("expected matching complete blocks with libc frames preserved, got:\n%s", filtered)
	}

	capped, wasTruncated := filterMetricsStallStacks(raw, 60)
	if !wasTruncated || len(capped) != 60 {
		t.Fatalf("expected output capped at 60 bytes with truncated=true, got len=%d truncated=%v", len(capped), wasTruncated)
	}
}

func TestStoreIngestionStallDetectionAndSuppressionCap(t *testing.T) {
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

	// One-time startup maintenance suppresses stall reporting within its finite budget.
	s.startupMaintenanceStartNano.Store(base.Add(-10 * time.Minute).UnixNano())
	s.startupMaintenanceActive.Store(true)
	if _, stalled := s.IngestionStall(base, 3*time.Minute); stalled {
		t.Fatal("startup maintenance within budget must suppress ingestion stall reporting")
	}

	// Startup maintenance exceeding its finite cap must NOT hide an indefinite stall.
	s.startupMaintenanceStartNano.Store(base.Add(-(startupMaintenanceMaxSuppression + time.Minute)).UnixNano())
	if _, stalled := s.IngestionStall(base, 3*time.Minute); !stalled {
		t.Fatal("expired startup maintenance suppression must allow stall reporting")
	}
	s.startupMaintenanceActive.Store(false)
	s.startupMaintenanceStartNano.Store(0)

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

// TestAvailabilityPredecessorLookupUsesIndexWithoutTempBTree verifies that both
// new and migrated pre-existing metrics databases create the (target_id, id)
// predecessor index and execute insertAvailabilityObservation's predecessor
// lookup without a temporary B-tree or MakeRecord opcode.
func TestAvailabilityPredecessorLookupUsesIndexWithoutTempBTree(t *testing.T) {
	t.Parallel()

	dir := t.TempDir()
	dbPath := filepath.Join(dir, "metrics.db")

	// Seed a legacy pre-existing database that has the old schema without
	// idx_availability_observations_target_id.
	legacyDB, err := sql.Open("sqlite", dbPath+"?_pragma=journal_mode(WAL)")
	if err != nil {
		t.Fatalf("open legacy db: %v", err)
	}
	if _, err := legacyDB.Exec(`
		CREATE TABLE availability_observations (
			id INTEGER PRIMARY KEY AUTOINCREMENT,
			observation_id TEXT NOT NULL UNIQUE,
			target_id TEXT NOT NULL,
			config_revision INTEGER NOT NULL,
			outcome TEXT NOT NULL CHECK(outcome IN ('reachable', 'unreachable', 'indeterminate')),
			observed_at_ns INTEGER NOT NULL,
			timeline_at_ns INTEGER NOT NULL,
			ingested_at_ns INTEGER NOT NULL,
			valid_until_ns INTEGER NOT NULL,
			execution_source TEXT NOT NULL CHECK(execution_source IN ('local', 'assigned_agent')),
			latency_millis INTEGER
		);
		CREATE INDEX idx_availability_observations_target_timeline
			ON availability_observations(target_id, timeline_at_ns, id);
		CREATE INDEX idx_availability_observations_retention
			ON availability_observations(timeline_at_ns);
	`); err != nil {
		_ = legacyDB.Close()
		t.Fatalf("create legacy table: %v", err)
	}
	base := time.Now().UTC().Add(-10 * time.Minute).Truncate(time.Second)
	for i := 0; i < 5; i++ {
		ts := base.Add(time.Duration(i) * time.Minute)
		if _, err := legacyDB.Exec(`
			INSERT INTO availability_observations (
				observation_id, target_id, config_revision, outcome, observed_at_ns,
				timeline_at_ns, ingested_at_ns, valid_until_ns, execution_source
			) VALUES (?, 'target-legacy', 1, 'reachable', ?, ?, ?, ?, 'local')
		`, "legacy-obs-"+string(rune('a'+i)), ts.UnixNano(), ts.UnixNano(), ts.UnixNano(), ts.Add(5*time.Minute).UnixNano()); err != nil {
			_ = legacyDB.Close()
			t.Fatalf("seed legacy row: %v", err)
		}
	}
	if err := legacyDB.Close(); err != nil {
		t.Fatalf("close legacy db: %v", err)
	}

	cfg := DefaultConfig(dir)
	cfg.DBPath = dbPath
	store, err := NewStore(cfg)
	if err != nil {
		t.Fatalf("NewStore on legacy db: %v", err)
	}
	defer store.Close()

	if err := store.WaitForMaintenance(10 * time.Second); err != nil {
		t.Fatalf("WaitForMaintenance: %v", err)
	}

	const predQuery = `
		SELECT outcome, timeline_at_ns, valid_until_ns
		FROM availability_observations
		WHERE target_id = ? AND id < ?
		ORDER BY id DESC LIMIT 1
	`

	rows, err := store.db.Query("EXPLAIN QUERY PLAN "+predQuery, "target-legacy", 100)
	if err != nil {
		t.Fatalf("EXPLAIN QUERY PLAN: %v", err)
	}
	var planLines []string
	for rows.Next() {
		var id, parent, notused int
		var detail string
		if err := rows.Scan(&id, &parent, &notused, &detail); err != nil {
			_ = rows.Close()
			t.Fatalf("scan plan: %v", err)
		}
		planLines = append(planLines, detail)
	}
	_ = rows.Close()
	planText := strings.Join(planLines, "\n")
	if !strings.Contains(planText, "idx_availability_observations_target_id") {
		t.Fatalf("expected plan to use idx_availability_observations_target_id, got:\n%s", planText)
	}
	if strings.Contains(strings.ToUpper(planText), "TEMP B-TREE") {
		t.Fatalf("predecessor lookup must not use a temporary B-tree, got:\n%s", planText)
	}

	opRows, err := store.db.Query("EXPLAIN "+predQuery, "target-legacy", 100)
	if err != nil {
		t.Fatalf("EXPLAIN: %v", err)
	}
	for opRows.Next() {
		var addr, p1, p2, p3 int
		var opcode string
		var p4, p5, comment sql.NullString
		if err := opRows.Scan(&addr, &opcode, &p1, &p2, &p3, &p4, &p5, &comment); err != nil {
			_ = opRows.Close()
			t.Fatalf("scan explain opcode: %v", err)
		}
		if opcode == "MakeRecord" {
			_ = opRows.Close()
			t.Fatalf("predecessor SELECT must not emit MakeRecord opcode (addr=%d)", addr)
		}
	}
	_ = opRows.Close()

	// Verify live availability insertion and duration aggregation still work
	// cleanly with the new index in place.
	nextTS := base.Add(6 * time.Minute)
	if err := store.WriteAvailabilityObservationSync(AvailabilityObservation{
		ObservationID:   "new-obs-1",
		TargetID:        "target-legacy",
		ConfigRevision:  1,
		Outcome:         AvailabilityReachable,
		ObservedAt:      nextTS,
		TimelineAt:      nextTS,
		IngestedAt:      nextTS,
		ValidFor:        5 * time.Minute,
		ExecutionSource: AvailabilitySourceLocal,
	}); err != nil {
		t.Fatalf("WriteAvailabilityObservationSync: %v", err)
	}
	raw, buckets, boundaries, err := store.AvailabilityHistoryRowCounts("target-legacy")
	if err != nil {
		t.Fatalf("AvailabilityHistoryRowCounts: %v", err)
	}
	if raw != 6 || buckets == 0 || boundaries == 0 {
		t.Fatalf("unexpected availability counts after write: raw=%d buckets=%d boundaries=%d", raw, buckets, boundaries)
	}
}

func (s *Store) setBeforeWriteOpHook(fn func(phase int32)) {
	s.stallHookMu.Lock()
	s.beforeWriteOpHook = fn
	s.stallHookMu.Unlock()
}

func (s *Store) setStallHook(fn func(stalled bool, health IngestionHealth, stacks string, truncated bool)) {
	s.stallHookMu.Lock()
	s.stallHook = fn
	s.stallHookMu.Unlock()
}
