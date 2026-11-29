package monitoring

import (
	"fmt"
	"reflect"
	"slices"
	"sort"
	"testing"
	"testing/synctest"
	"time"
)

// Keep the pre-optimization append-and-trim algorithm as an independent
// reference. Backfill must keep the same points, timestamps and final values.
func legacyHistoryBackfill(mh *MetricsHistory, metrics []MetricPoint, values []float64, timestamps []time.Time) []MetricPoint {
	count := min(len(values), len(timestamps))
	if count == 0 {
		return metrics
	}
	for i := 0; i < count; i++ {
		point := MetricPoint{Value: values[i], Timestamp: timestamps[i]}
		if len(metrics) > 0 && metrics[len(metrics)-1].Timestamp.Equal(point.Timestamp) {
			metrics[len(metrics)-1] = point
		} else {
			metrics = append(metrics, point)
		}
	}
	cutoff := time.Now().Add(-mh.retentionTime)
	first := sort.Search(len(metrics), func(i int) bool { return metrics[i].Timestamp.After(cutoff) })
	if first == len(metrics) {
		metrics = metrics[:0]
	} else if first > 0 {
		metrics = append(metrics[:0], metrics[first:]...)
	}
	if over := len(metrics) - mh.maxDataPoints; over > 0 {
		metrics = append(metrics[:0], metrics[over:]...)
	}
	return releaseTrimmedCapacity(metrics)
}

func TestHistoryBackfillMatchesAppendThenTrim(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		now := time.Now()
		cases := 0
		for _, limit := range []int{0, 1, 3, 1000} {
			for _, count := range []int{0, 1, limit, limit + 1, 3*limit + 2} {
				for _, duplicates := range []int{1, 3, count + 1} {
					for _, shift := range []time.Duration{0, -time.Hour, -2 * time.Hour} {
						values, timestamps := historyBackfillFixture(count, now.Add(shift), duplicates)
						for _, old := range [][]MetricPoint{
							nil,
							{{Value: 99, Timestamp: now.Add(shift).Add(-time.Hour)}},
							{{Value: 99, Timestamp: now.Add(shift)}},
							{{Value: 99, Timestamp: now.Add(time.Hour)}, {Value: 98, Timestamp: now.Add(-time.Hour)}},
						} {
							mh := NewMetricsHistory(limit, time.Hour)
							check := func(label string, times []time.Time, vals []float64) {
								t.Helper()
								want := legacyHistoryBackfill(mh, slices.Clone(old), vals, times)
								got := mh.appendMetricSeries(slices.Clone(old), vals, times)
								if !reflect.DeepEqual(got, want) {
									t.Fatalf("%s: limit=%d count=%d duplicates=%d shift=%v old=%v: got %v, want %v", label, limit, count, duplicates, shift, old, got, want)
								}
								cases++
							}
							check("ordered", timestamps, values)
							if count > 1 {
								check("short values", timestamps, values[:count-1])
								check("short times", timestamps[:count-1], values)
								timestamps[0], timestamps[count-1] = timestamps[count-1], timestamps[0]
								check("unordered", timestamps, values)
								timestamps[0], timestamps[count-1] = timestamps[count-1], timestamps[0]
							}
						}
					}
				}
			}
		}
		t.Logf("matched %d old-algorithm comparisons", cases)
	})
}

func historyBackfillFixture(count int, start time.Time, duplicates int) ([]float64, []time.Time) {
	values, timestamps := make([]float64, count), make([]time.Time, count)
	for i := range values {
		values[i] = float64(i)
		timestamps[i] = start.Add(time.Duration(i/duplicates) * time.Second)
	}
	return values, timestamps
}

func TestHistoryBackfillSeriesConsumers(t *testing.T) {
	const limit = 1000
	values, timestamps := historyBackfillFixture(2820, time.Now().Add(-time.Hour), 2)
	want := make([]MetricPoint, 0, limit)
	for i := len(values) - 2*limit + 1; i < len(values); i += 2 {
		want = append(want, MetricPoint{Value: values[i], Timestamp: timestamps[i]})
	}
	for _, scope := range []string{"guest", "node", "storage", "disk"} {
		t.Run(scope, func(t *testing.T) {
			mh := NewMetricsHistory(limit, 24*time.Hour)
			var got []MetricPoint
			switch scope {
			case "guest":
				mh.addGuestMetricSeries("resource", "cpu", values, timestamps)
				got = mh.GetGuestMetrics("resource", "cpu", 24*time.Hour)
			case "node":
				mh.addNodeMetricSeries("resource", "cpu", values, timestamps)
				got = mh.GetNodeMetrics("resource", "cpu", 24*time.Hour)
			case "storage":
				mh.addStorageMetricSeries("resource", "usage", values, timestamps)
				got = mh.GetAllStorageMetrics("resource", 24*time.Hour)["usage"]
			case "disk":
				mh.addDiskMetricSeries("resource", "smart_temp", values, timestamps)
				got = mh.GetDiskMetrics("resource", "smart_temp", 24*time.Hour)
			}
			if !reflect.DeepEqual(got, want) {
				t.Fatal("series read lost retained points or the last duplicate value")
			}
		})
	}
}

func TestHistoryBackfillAllocationBound(t *testing.T) {
	if historyReadAllocationTestInChild(t) {
		return
	}
	const limit = 1000 // The running monitor's point limit.
	mh := NewMetricsHistory(limit, 24*time.Hour)
	for _, count := range []int{2820, 28200} {
		values, timestamps := historyBackfillFixture(count, time.Now().Add(-time.Hour), 1)
		var got []MetricPoint
		allocs := testing.AllocsPerRun(25, func() { got = mh.appendMetricSeries(nil, values, timestamps) })
		t.Logf("seed=%d retained=%d capacity=%d allocations=%.0f", count, len(got), cap(got), allocs)
		if len(got) != limit || cap(got) != limit || allocs > 1 {
			t.Fatalf("backfill must allocate at most one retained-window array, got len=%d cap=%d allocations=%.0f", len(got), cap(got), allocs)
		}
		full := make([]MetricPoint, limit)
		for i := range full {
			full[i].Timestamp = timestamps[0].Add(-time.Second)
		}
		allocs = testing.AllocsPerRun(25, func() {
			clear(full) // Each call starts with an older window, not the preceding seed.
			got = mh.appendMetricSeries(full, values, timestamps)
		})
		if allocs != 0 || &got[0] != &full[0] {
			t.Fatalf("full-window backfill failed to reuse its buffer: allocations=%.0f", allocs)
		}
		control := testing.AllocsPerRun(25, func() { got = legacyHistoryBackfill(mh, nil, values, timestamps) })
		t.Logf("old append-then-trim control: seed=%d allocations=%.0f capacity=%d", count, control, cap(got))
		if control <= 1 {
			t.Fatal("old-algorithm control did not detect seed-sized growth")
		}
	}
}

func BenchmarkHistoryBackfillRetainedWindow(b *testing.B) {
	for _, count := range []int{2820, 28200} {
		values, timestamps := historyBackfillFixture(count, time.Now().Add(-time.Hour), 1)
		for _, method := range []struct {
			name string
			seed func(*MetricsHistory, []MetricPoint, []float64, []time.Time) []MetricPoint
		}{
			{"append-then-trim", legacyHistoryBackfill},
			{"bounded", (*MetricsHistory).appendMetricSeries},
		} {
			b.Run(fmt.Sprintf("%d/%s", count, method.name), func(b *testing.B) {
				mh := NewMetricsHistory(1000, 24*time.Hour)
				var got []MetricPoint
				b.ReportAllocs()
				b.ResetTimer()
				for range b.N {
					got = method.seed(mh, nil, values, timestamps)
				}
				b.ReportMetric(float64(len(got)), "points")
			})
		}
	}
}
