package api

import (
	"testing"
	"time"

	"github.com/rcourtman/pulse-go-rewrite/internal/ai"
	"github.com/rcourtman/pulse-go-rewrite/pkg/metrics"
)

// Days of stored history have to reach the forecasts: at 10-second polling the
// in-memory history holds under three hours.
func TestPatrolMetricsHistoryReadsStoredHistory(t *testing.T) {
	setMockModeForTest(t, false)
	store, err := metrics.NewStore(metrics.DefaultConfig(t.TempDir()))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = store.Close() })
	monitor, _, history := newTestMonitor(t)
	setUnexportedField(t, monitor, "metricsStore", store)

	now := time.Now()
	var rows []metrics.WriteMetric
	for hour := 72; hour >= 1; hour-- {
		at := now.Add(-time.Duration(hour) * time.Hour)
		for _, series := range [][3]string{{"node", "lab-pve1", "memory"}, {"vm", "lab:pve1:100", "disk"}, {"container", "lab:pve1:101", "disk"}, {"storage", "lab-pve1-tank", "usage"}} {
			rows = append(rows, metrics.WriteMetric{ResourceType: series[0], ResourceID: series[1], MetricType: series[2], Value: 50, Timestamp: at, Tier: metrics.TierHourly})
		}
	}
	store.WriteBatchSync(rows)
	history.AddNodeMetric("lab-pve1", "memory", 50, now)

	provider := patrolMetricsHistory{MetricsHistoryAdapter: ai.NewMetricsHistoryAdapter(history), monitor: monitor}
	window := 7 * 24 * time.Hour
	for name, points := range map[string][]ai.MetricPoint{
		"node":      provider.GetNodeMetrics("lab-pve1", "memory", window),
		"vm":        provider.GetGuestMetrics("lab:pve1:100", "disk", window),
		"container": provider.GetGuestMetrics("lab:pve1:101", "disk", window),
		"storage":   provider.GetAllStorageMetrics("lab-pve1-tank", window)["usage"],
	} {
		if len(points) == 0 || now.Sub(points[0].Timestamp) < 48*time.Hour {
			t.Errorf("%s history has %d points and does not reach back two days", name, len(points))
		}
	}
}
