package monitoring

import (
	"database/sql"
	"testing"
	"time"

	pkgmetrics "github.com/rcourtman/pulse-go-rewrite/pkg/metrics"
	_ "modernc.org/sqlite"
)

func TestDeadManMonitoringProgressReportsStalledMetricsStore(t *testing.T) {
	t.Parallel()

	cfg := pkgmetrics.DefaultConfig(t.TempDir())
	cfg.BusyTimeout = 2 * time.Second
	store, err := pkgmetrics.NewStore(cfg)
	if err != nil {
		t.Fatalf("NewStore: %v", err)
	}
	defer store.Close()

	if err := store.WaitForMaintenance(10 * time.Second); err != nil {
		t.Fatalf("WaitForMaintenance: %v", err)
	}

	// Establish a healthy baseline write first.
	store.WriteBatchSync([]pkgmetrics.WriteMetric{{
		ResourceType: "vm",
		ResourceID:   "pve:node1:100",
		MetricType:   "cpu",
		Value:        12.5,
		Timestamp:    time.Now().UTC(),
		Tier:         pkgmetrics.TierRaw,
	}})

	store.SetWriteTxTimeout(5 * time.Second)
	store.SetIngestionStallAfter(40 * time.Millisecond)

	m := &Monitor{
		taskQueue:    NewTaskQueue(),
		pollTimeout:  time.Minute,
		metricsStore: store,
	}
	loopNow := time.Now().UTC()
	m.markDeadManMonitoringProgress(loopNow)
	if got := m.deadManMonitoringProgress(); !got.Equal(loopNow) {
		t.Fatalf("healthy progress = %s, want %s", got, loopNow)
	}

	// Hold an external SQLite write lock so backgroundWorker blocks inside its
	// write transaction past the configured stall budget.
	locker, err := sql.Open("sqlite", cfg.DBPath+"?_pragma=busy_timeout(1000)&_pragma=journal_mode(WAL)")
	if err != nil {
		t.Fatalf("open lock handle: %v", err)
	}
	defer locker.Close()
	locker.SetMaxOpenConns(1)
	if _, err := locker.Exec("BEGIN IMMEDIATE"); err != nil {
		t.Fatalf("BEGIN IMMEDIATE: %v", err)
	}
	lockHeld := true
	releaseLock := func() {
		if !lockHeld {
			return
		}
		lockHeld = false
		_, _ = locker.Exec("ROLLBACK")
	}
	defer releaseLock()

	writeDone := make(chan struct{})
	go func() {
		defer close(writeDone)
		store.WriteBatchSync([]pkgmetrics.WriteMetric{{
			ResourceType: "vm",
			ResourceID:   "pve:node1:100",
			MetricType:   "cpu",
			Value:        25.0,
			Timestamp:    time.Now().UTC(),
			Tier:         pkgmetrics.TierRaw,
		}})
	}()

	// Wait until the active write exceeds the stall threshold and confirm the
	// watchdog progress retreats behind loopNow.
	deadline := time.Now().Add(2 * time.Second)
	var stalledProgress time.Time
	for time.Now().Before(deadline) {
		freshLoop := time.Now().UTC()
		m.markDeadManMonitoringProgress(freshLoop)
		got := m.deadManMonitoringProgress()
		if got.Before(freshLoop) {
			stalledProgress = got
			break
		}
		time.Sleep(15 * time.Millisecond)
	}
	if stalledProgress.IsZero() {
		t.Fatal("deadManMonitoringProgress did not detect stalled metrics store write worker")
	}

	// Releasing the lock lets the write complete and clears the stall.
	releaseLock()
	select {
	case <-writeDone:
	case <-time.After(5 * time.Second):
		t.Fatal("WriteBatchSync did not finish after releasing lock")
	}

	afterRecovery := time.Now().UTC()
	m.markDeadManMonitoringProgress(afterRecovery)
	if got := m.deadManMonitoringProgress(); !got.Equal(afterRecovery) {
		t.Fatalf("recovered progress = %s, want %s", got, afterRecovery)
	}
}
