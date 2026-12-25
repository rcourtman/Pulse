package monitoring

import (
	"path/filepath"
	"testing"
	"time"

	"github.com/rcourtman/pulse-go-rewrite/internal/models"
	"github.com/rcourtman/pulse-go-rewrite/internal/unifiedresources"
	"github.com/rcourtman/pulse-go-rewrite/pkg/metrics"
)

func TestStorageCapacityTrendUsesDurableHistoryAfterRestart(t *testing.T) {
	t.Parallel()
	now := time.Now().UTC().Truncate(time.Hour)
	config := metrics.DefaultConfig(t.TempDir())
	config.DBPath = filepath.Join(t.TempDir(), "capacity-metrics.db")
	store, err := metrics.NewStore(config)
	if err != nil {
		t.Fatalf("new metrics store: %v", err)
	}
	t.Cleanup(func() { _ = store.Close() })

	writes := make([]metrics.WriteMetric, 0, 72)
	for hour := 72; hour >= 1; hour-- {
		writes = append(writes, metrics.WriteMetric{
			ResourceType: "storage",
			ResourceID:   "durable-storage",
			MetricType:   "usage",
			Value:        60 + float64(72-hour)*0.08,
			Timestamp:    now.Add(-time.Duration(hour) * time.Hour),
			Tier:         metrics.TierHourly,
		})
	}
	store.WriteBatchSync(writes)

	// Deliberately omit MetricsHistory: this models the process immediately
	// after restart, when the in-memory ring is empty but SQLite remains.
	monitor := &Monitor{metricsStore: store}
	trend := monitor.storageCapacityTrend(models.Storage{
		ID:     "durable-storage",
		Name:   "archive",
		Status: "active",
		Usage:  65.76,
	}, now)
	if !trend.Ready || trend.Reason != "increasing" {
		t.Fatalf("trend = %+v, want trusted increasing evidence from durable history", trend)
	}
	if trend.CoverageSpan < 48*time.Hour {
		t.Fatalf("coverage = %s, want at least 48h", trend.CoverageSpan)
	}
	if trend.Confidence < 0.8 {
		t.Fatalf("confidence = %.3f, want alert-grade evidence", trend.Confidence)
	}
}

// The poller records a PBS datastore under the target its unified resource
// names, so the forecast has to read the same series.
func TestStorageCapacityTrendReadsPBSDatastoreHistory(t *testing.T) {
	now := time.Now()
	adapter := unifiedresources.NewMonitorAdapter(unifiedresources.NewRegistry(nil))
	adapter.PopulateFromSnapshot(models.StateSnapshot{PBSInstances: []models.PBSInstance{{
		ID: "pbs-main", Name: "main", Status: "online", LastSeen: now,
		Datastores: []models.PBSDatastore{{Name: "archive", Total: 100, Used: 80, Free: 20, Usage: 80, Status: "available"}},
	}}})
	target := ""
	for _, resource := range adapter.GetAll() {
		if resource.Type != unifiedresources.ResourceTypeStorage {
			continue
		}
		if got := adapter.MetricsTargetForResource(resource.ID); got != nil {
			target = got.ResourceID
		}
	}
	if target == "" {
		t.Fatal("PBS datastore has no metrics target")
	}

	monitor := &Monitor{metricsHistory: NewMetricsHistory(100000, 40*24*time.Hour)}
	for hour := 20 * 24; hour >= 0; hour-- {
		monitor.metricsHistory.AddStorageMetric(target, "usage", 80-float64(hour)*0.05, now.Add(-time.Duration(hour)*time.Hour))
	}
	trend := monitor.storageCapacityTrend(models.Storage{
		ID: "pbs-main-archive", AliasIDs: []string{"pbs-main/archive"}, Type: "pbs", Name: "archive", Usage: 80,
	}, now)
	if !trend.Ready || trend.Reason != "increasing" {
		t.Fatalf("trend = %+v from history %q, want an increasing datastore", trend, target)
	}
}
