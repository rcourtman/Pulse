package monitoring

import (
	"fmt"
	"reflect"
	"testing"
	"time"

	"github.com/rcourtman/pulse-go-rewrite/pkg/metrics"
)

// seedWeekOfGuestHistory writes what a guest has after a week: seven metrics,
// by the hour for the week, by the minute for a day and raw for two hours.
func seedWeekOfGuestHistory(store *metrics.Store, now time.Time, guests int) {
	for guest := range guests {
		var batch []metrics.WriteMetric
		for m, metric := range []string{"cpu", "memory", "disk", "netin", "netout", "diskread", "diskwrite"} {
			write := func(tier metrics.Tier, step, span time.Duration) {
				for age := span; age > 0; age -= step {
					batch = append(batch, metrics.WriteMetric{
						ResourceType: "vm", ResourceID: fmt.Sprintf("vm-%d", guest), MetricType: metric, Tier: tier,
						Value: float64(guest+m) + 60 - age.Hours()/24, Timestamp: now.Add(-age),
					})
				}
			}
			write(metrics.TierHourly, time.Hour, 7*24*time.Hour)
			write(metrics.TierMinute, time.Minute, 24*time.Hour)
			write(metrics.TierRaw, 10*time.Second, 2*time.Hour)
		}
		store.WriteBatchSync(batch)
	}
}

// TestGuestSingleMetricHistoryMatchesFullRead checks that asking for one metric
// gives exactly what reading them all and picking that one does.
func TestGuestSingleMetricHistoryMatchesFullRead(t *testing.T) {
	monitor := newGuestHistoryMonitor(t)
	seedWeekOfGuestHistory(monitor.metricsStore, time.Now().Truncate(time.Hour), 2)
	for _, window := range []time.Duration{24 * time.Hour, 7 * 24 * time.Hour, 30 * 24 * time.Hour} {
		all := monitor.GetGuestMetricsForChart("vm-1", "vm", "vm-1", window)
		for _, metric := range []string{"disk", "cpu", "netin"} {
			one := monitor.GetGuestMetricsForChart("vm-1", "vm", "vm-1", window, metric)
			if len(one) != 1 || len(one[metric]) < 20 || !reflect.DeepEqual(one[metric], all[metric]) {
				t.Fatalf("%s over %s: %d points alone, %d in the full read", metric, window, len(one[metric]), len(all[metric]))
			}
		}
	}
	if missing := monitor.GetGuestMetricsForChart("vm-1", "vm", "vm-1", 7*24*time.Hour, "temperature"); len(missing) != 0 {
		t.Fatalf("a metric that was never recorded gave %v", missing)
	}
}

func BenchmarkPatrolDiskHistory(b *testing.B) {
	monitor := newGuestHistoryMonitor(b)
	const guests = 50
	seedWeekOfGuestHistory(monitor.metricsStore, time.Now().Truncate(time.Second), guests)
	b.ReportAllocs()
	for i := 0; b.Loop(); i++ {
		id := fmt.Sprintf("vm-%d", i%guests)
		if points := monitor.GetGuestMetricsForChart(id, "vm", id, 7*24*time.Hour, "disk")["disk"]; len(points) < 100 {
			b.Fatalf("only %d points", len(points))
		}
	}
}

func newGuestHistoryMonitor(tb testing.TB) *Monitor {
	tb.Helper()
	config := metrics.DefaultConfig(tb.TempDir())
	config.FlushInterval = time.Hour
	store, err := metrics.NewStore(config)
	if err != nil {
		tb.Fatal(err)
	}
	tb.Cleanup(func() { _ = store.Close() })
	if err := store.WaitForMaintenance(30 * time.Second); err != nil {
		tb.Fatal(err)
	}
	return &Monitor{metricsHistory: NewMetricsHistory(4096, 24*time.Hour), metricsStore: store}
}
