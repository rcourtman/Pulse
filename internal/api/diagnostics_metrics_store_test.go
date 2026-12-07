package api

import (
	"database/sql"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/rcourtman/pulse-go-rewrite/internal/monitoring"
	pkgmetrics "github.com/rcourtman/pulse-go-rewrite/pkg/metrics"
	_ "modernc.org/sqlite"
)

func TestBuildMetricsStoreDiagnosticAndStatsSurfaceDegradedAndStalledStates(t *testing.T) {
	t.Parallel()

	cfg := pkgmetrics.DefaultConfig(t.TempDir())
	cfg.BusyTimeout = 80 * time.Millisecond
	store, err := pkgmetrics.NewStore(cfg)
	if err != nil {
		t.Fatalf("NewStore: %v", err)
	}
	defer store.Close()

	if err := store.WaitForMaintenance(10 * time.Second); err != nil {
		t.Fatalf("WaitForMaintenance: %v", err)
	}

	monitor := &monitoring.Monitor{}
	setUnexportedField(t, monitor, "metricsStore", store)

	// Healthy after a committed write.
	store.WriteBatchSync([]pkgmetrics.WriteMetric{{
		ResourceType: "vm",
		ResourceID:   "pve:node1:101",
		MetricType:   "cpu",
		Value:        20,
		Timestamp:    time.Now().UTC(),
		Tier:         pkgmetrics.TierRaw,
	}})

	healthyDiag := buildMetricsStoreDiagnostic(monitor)
	if healthyDiag.Status != "healthy" {
		t.Fatalf("healthy diagnostic status = %q, want %q", healthyDiag.Status, "healthy")
	}

	// Trigger a bounded write timeout against a held SQLite write lock so the
	// store records consecutive errors and a dropped batch.
	store.SetWriteTxTimeout(30 * time.Millisecond)
	store.SetIngestionStallAfter(5 * time.Minute)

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

	store.WriteBatchSync([]pkgmetrics.WriteMetric{{
		ResourceType: "vm",
		ResourceID:   "pve:node1:101",
		MetricType:   "cpu",
		Value:        35,
		Timestamp:    time.Now().UTC(),
		Tier:         pkgmetrics.TierRaw,
	}})

	degradedDiag := buildMetricsStoreDiagnostic(monitor)
	if degradedDiag.Status != "degraded" {
		t.Fatalf("degraded diagnostic status = %q, want %q (diag=%+v)", degradedDiag.Status, "degraded", degradedDiag)
	}
	if degradedDiag.ConsecutiveWriteErrors == 0 || degradedDiag.DroppedBatches == 0 || degradedDiag.Error == "" {
		t.Fatalf("expected degraded diagnostic to expose errors and dropped batches, got %+v", degradedDiag)
	}

	// Lower stall threshold below the error streak age so diagnostics and the
	// stats endpoint report stalled.
	store.SetIngestionStallAfter(1 * time.Millisecond)
	time.Sleep(5 * time.Millisecond)

	stalledDiag := buildMetricsStoreDiagnostic(monitor)
	if stalledDiag.Status != "stalled" || !stalledDiag.WriteStalled {
		t.Fatalf("expected stalled diagnostic, got %+v", stalledDiag)
	}

	router := &Router{monitor: monitor}
	rec := httptest.NewRecorder()
	router.handleMetricsStoreStats(rec, httptest.NewRequest(http.MethodGet, "/api/metrics-store/stats", nil))
	if rec.Code != http.StatusOK {
		t.Fatalf("stats status = %d, want 200", rec.Code)
	}
	var payload map[string]any
	if err := json.Unmarshal(rec.Body.Bytes(), &payload); err != nil {
		t.Fatalf("unmarshal stats: %v", err)
	}
	if payload["writeStalled"] != true {
		t.Fatalf("expected writeStalled=true in /api/metrics-store/stats, got %+v", payload)
	}
	if dropped, _ := payload["droppedBatches"].(float64); dropped < 1 {
		t.Fatalf("expected droppedBatches >= 1 in /api/metrics-store/stats, got %+v", payload)
	}

	releaseLock()
}
