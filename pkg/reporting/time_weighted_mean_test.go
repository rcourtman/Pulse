package reporting

import (
	"testing"
	"time"

	"github.com/rcourtman/pulse-go-rewrite/pkg/metrics"
	"github.com/stretchr/testify/require"
)

// A 30 day report mixes daily buckets with hourly and minute points for the
// part that is not rolled up yet. A busy last few minutes must not move the
// average of a month that was idle.
func TestReportAverageWeighsPointsByTheTimeTheyCover(t *testing.T) {
	store, err := metrics.NewStore(metrics.DefaultConfig(t.TempDir()))
	require.NoError(t, err)
	defer store.Close()

	now := time.Now().UTC().Truncate(time.Minute)
	hour := now.Truncate(time.Hour)
	if now.Sub(hour) < 10*time.Minute {
		hour = hour.Add(-time.Hour)
	}
	day := hour.Truncate(24 * time.Hour)
	var batch []metrics.WriteMetric
	add := func(tier metrics.Tier, at time.Time, value float64) {
		batch = append(batch, metrics.WriteMetric{ResourceType: "vm", ResourceID: "vm-1", MetricType: "cpu", Value: value, Timestamp: at, Tier: tier})
	}
	for d := 29; d >= 1; d-- {
		add(metrics.TierDaily, day.AddDate(0, 0, -d), 10)
	}
	for at := day; at.Before(hour); at = at.Add(time.Hour) {
		add(metrics.TierHourly, at, 10)
	}
	for minute := 0; minute < 10; minute++ {
		add(metrics.TierMinute, hour.Add(time.Duration(minute)*time.Minute), 90)
	}
	store.WriteBatchSync(batch)

	engine := NewReportEngine(EngineConfig{MetricsStore: store})
	data, err := engine.queryMetrics(MetricReportRequest{ResourceID: "vm-1", ResourceType: "vm", Start: now.AddDate(0, 0, -30), End: now})
	require.NoError(t, err)
	stats := data.Summary.ByMetric["cpu"]
	require.GreaterOrEqual(t, stats.Count, 39)
	require.InDelta(t, 10.0, stats.Avg, 0.5)
}

func TestTimeWeightedMean(t *testing.T) {
	base := time.Date(2026, 12, 1, 0, 0, 0, 0, time.UTC)
	at := func(offset time.Duration, value float64) metrics.MetricPoint {
		return metrics.MetricPoint{Timestamp: base.Add(offset), Value: value}
	}
	for _, tc := range []struct {
		name   string
		points []metrics.MetricPoint
		want   float64
	}{
		{"one point keeps the plain mean", []metrics.MetricPoint{at(0, 7)}, 7},
		{"even spacing is the plain mean", []metrics.MetricPoint{at(0, 1), at(time.Minute, 2), at(2*time.Minute, 6)}, 3},
		{"an outage does not inflate its neighbours", []metrics.MetricPoint{at(0, 1), at(time.Minute, 1), at(10*time.Hour, 5), at(10*time.Hour+time.Minute, 5)}, 3},
		{"a daily bucket outweighs a minute", []metrics.MetricPoint{at(0, 10), at(24*time.Hour, 10), at(48*time.Hour, 90), at(48*time.Hour+time.Minute, 90)}, 10.055},
		{"a lone last reading counts like the one before it", []metrics.MetricPoint{at(0, 88), at(2*time.Minute, 89), at(time.Hour, 90)}, 89},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var sum float64
			for _, point := range tc.points {
				sum += point.Value
			}
			require.InDelta(t, tc.want, timeWeightedMean(tc.points, sum/float64(len(tc.points))), 0.01)
		})
	}
}
