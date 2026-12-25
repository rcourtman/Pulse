package monitoring

import (
	"context"
	"encoding/json"
	"math"
	"os"
	"os/exec"
	"reflect"
	"regexp"
	"testing"
	"time"

	"github.com/rcourtman/pulse-go-rewrite/internal/alerts"
	"github.com/rcourtman/pulse-go-rewrite/internal/mock"
)

// Preserve the original reader as the test-only reference for the semantics
// readHistory must keep.
func legacyHistoryReadFilter(data []MetricPoint, cutoff time.Time) []MetricPoint {
	filtered := make([]MetricPoint, 0)
	for _, point := range data {
		if point.Timestamp.After(cutoff) {
			filtered = append(filtered, point)
		}
	}
	return filtered
}

func historyReadFixture(size, retained int, interleaved bool) ([]MetricPoint, time.Time) {
	cutoff := time.Unix(1700000000, 0)
	data := make([]MetricPoint, size)
	for i := range data {
		offset := i - (size - retained) + 1
		if interleaved {
			offset = i + 1
			if i%2 == 0 {
				offset = -offset
			}
		}
		data[i] = MetricPoint{Timestamp: cutoff.Add(time.Duration(offset) * time.Second), Value: float64(i)}
	}
	return data, cutoff
}

func TestHistoryReadFilterPreservesSemantics(t *testing.T) {
	cutoff := time.Unix(1700000000, 0)
	before := MetricPoint{Timestamp: cutoff.Add(-time.Second), Value: -1}
	equal := MetricPoint{Timestamp: cutoff.In(time.FixedZone("other", 3600)), Value: 0}
	after := MetricPoint{Timestamp: cutoff.Add(time.Second), Value: 2}
	later := MetricPoint{Timestamp: cutoff.Add(2 * time.Second), Value: 3}
	for name, data := range map[string][]MetricPoint{
		"nil": nil, "empty": {}, "expired": {before, equal},
		"all": {after, later}, "prefix": {before, equal, after, later},
		"unordered": {later, before, after, equal}, "duplicates": {before, after, after},
	} {
		t.Run(name, func(t *testing.T) {
			stored := storedSamples(data...)
			original := append([]historyPoint(nil), stored...)
			want := legacyHistoryReadFilter(data, cutoff)
			got := readHistory(stored, cutoff)
			if !reflect.DeepEqual(got, want) {
				t.Fatalf("filtered points = %#v, want %#v", got, want)
			}
			if got == nil {
				t.Fatal("empty History arrays must remain [] rather than null")
			}
			if len(got) > 0 {
				got[0].Value = -999
				got[0].Timestamp = time.Time{}
				if !reflect.DeepEqual(stored, original) {
					t.Fatal("caller mutation changed retained History")
				}
			}
		})
	}
}

func TestHistoryReadFilterAllocationBudget(t *testing.T) {
	if historyReadAllocationTestInChild(t) {
		return
	}
	for _, tc := range []struct {
		name           string
		size, retained int
		interleaved    bool
	}{
		{"empty", 0, 0, false}, {"expired", 2880, 0, false},
		{"one", 2880, 1, false}, {"hour", 2880, 60, false},
		{"day", 2880, 1440, false}, {"all", 2880, 2880, false},
		{"interleaved", 2880, 1440, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			data, cutoff := historyReadFixture(tc.size, tc.retained, tc.interleaved)
			stored := storedSamples(data...)
			var snapshot []MetricPoint
			allocs := testing.AllocsPerRun(25, func() { snapshot = readHistory(stored, cutoff) })
			budget := float64(1)
			if tc.retained == 0 {
				budget = 0
			}
			t.Logf("retained=%d input=%d allocations=%.0f capacity=%d", len(snapshot), len(data), allocs, cap(snapshot))
			if allocs > budget {
				t.Errorf("snapshot allocated %.0f times, want at most %.0f", allocs, budget)
			}
			if cap(snapshot) != len(snapshot) {
				t.Errorf("snapshot capacity=%d, want exactly its %d retained points", cap(snapshot), len(snapshot))
			}
		})
	}
	t.Run("extra-copy-control", func(t *testing.T) {
		data, cutoff := historyReadFixture(2880, 2880, false)
		stored := storedSamples(data...)
		var snapshot []MetricPoint
		allocs := testing.AllocsPerRun(25, func() {
			snapshot = append([]MetricPoint(nil), readHistory(stored, cutoff)...)
		})
		t.Logf("intentional extra copy: retained=%d allocations=%.0f", len(snapshot), allocs)
		if allocs <= 1 {
			t.Fatal("allocation control did not detect a second snapshot")
		}
	})
}

func TestHistoryReadPublicAllocationBudget(t *testing.T) {
	if historyReadAllocationTestInChild(t) {
		return
	}
	history := NewMetricsHistory(1024, 4*time.Hour)
	now := time.Now()
	for i := 0; i < 512; i++ {
		stamp := now.Add(time.Duration(i-512) * time.Second)
		history.AddGuestMetric("dense", "cpu", float64(i), stamp)
		history.AddGuestMetric("dense", "memoryused", float64(i), stamp)
		history.AddNodeMetric("dense", "cpu", float64(i), stamp)
		history.AddDiskMetric("dense", "smart_temp", float64(i), stamp)
		history.AddStorageMetric("dense", "usage", float64(i), stamp)
		history.AddStorageMetric("dense", "used", float64(i), stamp)
	}
	// These entries have the same map/empty-series shape but no sample arrays.
	history.AddGuestMetric("empty", "unknown", 0, now)
	history.AddStorageMetric("empty", "unknown", 0, now)
	for name, read := range map[string]func() []MetricPoint{
		"guest": func() []MetricPoint { return history.GetGuestMetrics("dense", "cpu", time.Hour) },
		"node":  func() []MetricPoint { return history.GetNodeMetrics("dense", "cpu", time.Hour) },
		"disk":  func() []MetricPoint { return history.GetDiskMetrics("dense", "smart_temp", time.Hour) },
	} {
		t.Run(name, func(t *testing.T) {
			var snapshot []MetricPoint
			allocs := testing.AllocsPerRun(25, func() { snapshot = read() })
			t.Logf("points=%d allocations=%.0f", len(snapshot), allocs)
			if len(snapshot) != 512 || allocs > 1 {
				t.Fatalf("dense read: points=%d allocations=%.0f, want 512/at most 1", len(snapshot), allocs)
			}
		})
	}
	for name, read := range map[string]func(string, time.Duration) map[string][]MetricPoint{
		"guest-all": history.GetAllGuestMetrics, "storage-all": history.GetAllStorageMetrics,
	} {
		t.Run(name, func(t *testing.T) {
			var snapshot map[string][]MetricPoint
			emptyAllocs := testing.AllocsPerRun(25, func() { snapshot = read("empty", time.Hour) })
			denseAllocs := testing.AllocsPerRun(25, func() { snapshot = read("dense", time.Hour) })
			count := 0
			for _, points := range snapshot {
				count += len(points)
			}
			t.Logf("points=%d empty allocations=%.0f dense allocations=%.0f", count, emptyAllocs, denseAllocs)
			if count != 1024 || denseAllocs-emptyAllocs > 2 {
				t.Fatalf("two populated series allocated %.0f extra times, want at most 2; points=%d", denseAllocs-emptyAllocs, count)
			}
		})
	}
}

// AllocsPerRun reads the process-wide Mallocs counter, not just allocations
// made by its callback. Background work from other monitoring tests can run
// even with GOMAXPROCS=1. Keep the original budgets and sample count, but run
// each allocation test alone in this same binary, including its -race build.
// Return true in the parent, which has already checked the child's result.
func historyReadAllocationTestInChild(t *testing.T) bool {
	t.Helper()
	const childEnv = "PULSE_HISTORY_READ_ALLOCATION_CHILD"
	if os.Getenv(childEnv) == t.Name() {
		return false
	}
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, os.Args[0],
		"-test.run=^"+regexp.QuoteMeta(t.Name())+"$",
		"-test.count=1", "-test.v", "-test.timeout=20s")
	cmd.Env = append(os.Environ(), childEnv+"="+t.Name())
	output, err := cmd.CombinedOutput()
	t.Logf("isolated History allocation check:\n%s", output)
	if err != nil {
		t.Fatalf("isolated History allocation check: %v", err)
	}
	return true
}

func TestHistoryReadSnapshotsEverySeries(t *testing.T) {
	for scope, metrics := range map[string][]string{
		"guest": {"cpu", "memory", "memoryused", "disk", "gpu", "gpu_memory", "gpu_temperature", "diskread", "diskwrite", "netin", "netout", "temperature"},
		"node":  {"cpu", "memory", "memoryused", "disk", "netin", "netout", "temperature"},
		"disk":  {"smart_temp", "disk", "diskread", "diskwrite"}, "storage": {"usage", "used", "total", "avail"},
	} {
		for _, metric := range metrics {
			t.Run(scope+"/"+metric, func(t *testing.T) {
				history := NewMetricsHistory(32, 4*time.Hour)
				add, read := history.AddGuestMetric, history.GetGuestMetrics
				switch scope {
				case "node":
					add, read = history.AddNodeMetric, history.GetNodeMetrics
				case "disk":
					add, read = history.AddDiskMetric, history.GetDiskMetrics
				case "storage":
					add = history.AddStorageMetric
					read = func(id, metric string, duration time.Duration) []MetricPoint {
						return history.GetAllStorageMetrics(id, duration)[metric]
					}
				}
				now := time.Now().Round(0) // History keeps wall time, not the monotonic reading.
				add("resource", metric, 10, now.Add(-2*time.Hour))
				add("resource", metric, 20, now.Add(-10*time.Minute))
				add("resource", metric, 30, now.Add(-time.Minute))
				want := []MetricPoint{{Timestamp: now.Add(-10 * time.Minute), Value: 20}, {Timestamp: now.Add(-time.Minute), Value: 30}}
				got := read("resource", metric, time.Hour)
				if !reflect.DeepEqual(got, want) {
					t.Fatalf("snapshot = %+v, want %+v", got, want)
				}
				got[0] = MetricPoint{}
				got = append(got, MetricPoint{Value: -999})
				if !reflect.DeepEqual(read("resource", metric, time.Hour), want) {
					t.Fatal("caller mutation changed History")
				}
				if scope == "guest" && !reflect.DeepEqual(history.GetAllGuestMetrics("resource", time.Hour)[metric], want) {
					t.Fatal("all-series guest read diverged")
				}
			})
		}
	}
}

func TestHistoryReadChartAndWindowSnapshots(t *testing.T) {
	previous := mock.IsMockEnabled()
	mustSetMockEnabled(t, false)
	defer mustSetMockEnabled(t, previous)
	now := time.Now().Round(0) // History keeps wall time, not the monotonic reading.
	history := NewMetricsHistory(32, 4*time.Hour)
	monitor := &Monitor{metricsHistory: history}
	const id = "instance:node:105"
	for i, offset := range []time.Duration{-2 * time.Hour, -10 * time.Minute, -time.Minute} {
		monitor.recordGuestMetric("vm", id, float64(10+i), 60, float64(4096+i), -1, -1, -1, -1, -1, now.Add(offset))
	}
	want := []MetricPoint{{Timestamp: now.Add(-10 * time.Minute), Value: 11}, {Timestamp: now.Add(-time.Minute), Value: 12}}
	chart := monitor.GetGuestMetricsForChart(id, "vm", id, time.Hour)
	if !reflect.DeepEqual(chart["cpu"], want) {
		t.Fatalf("chart = %+v, want %+v", chart["cpu"], want)
	}
	emptyJSON, err := json.Marshal(chart["disk"])
	if err != nil || string(emptyJSON) != "[]" {
		t.Fatalf("empty chart JSON = %s, err=%v", emptyJSON, err)
	}
	chart["cpu"][0] = MetricPoint{}
	batch := monitor.GetGuestMetricsForChartBatch("vm", []GuestChartRequest{{InMemoryKey: id, SQLResourceID: id}}, time.Hour, "cpu")
	if !reflect.DeepEqual(batch[id]["cpu"], want) {
		t.Fatalf("batch = %+v, want %+v", batch, want)
	}
	batch[id]["cpu"][0] = MetricPoint{}
	points, err := monitor.metricWindowPoints(alerts.MetricWindowRequest{ResourceID: id, ResourceType: "vm", Metric: "cpu", Start: now.Add(-time.Hour), End: now})
	if err != nil || len(points) != 2 || points[0].Value != 11 || points[1].Value != 12 {
		t.Fatalf("metric window = %+v, err=%v", points, err)
	}
	if !reflect.DeepEqual(monitor.GetGuestMetrics(id, time.Hour)["cpu"], want) {
		t.Fatal("chart/window mutation reached poll History")
	}
}

// Every monitored resource keeps up to 1,000 samples for each of its metrics,
// so a wider or pointer-carrying sample costs every install memory and
// garbage-collection time.
func TestHistoryRetainsCompactSamples(t *testing.T) {
	sample := reflect.TypeFor[historyPoint]()
	if sample.Size() != 16 {
		t.Errorf("retained sample is %d bytes, want 16", sample.Size())
	}
	for i := 0; i < sample.NumField(); i++ {
		if kind := sample.Field(i).Type.Kind(); kind != reflect.Float64 && kind != reflect.Int64 {
			t.Errorf("retained sample field %s is a %s, which the garbage collector may scan", sample.Field(i).Name, kind)
		}
	}
}

func TestHistoryRetainsExactSamples(t *testing.T) {
	history := NewMetricsHistory(32, 4*time.Hour)
	now := time.Now().Round(0)
	want := []MetricPoint{
		{Value: 0.1 + 0.2, Timestamp: now.Add(-3*time.Minute + time.Nanosecond)},
		{Value: math.Copysign(0, -1), Timestamp: now.Add(-3*time.Minute + 2*time.Nanosecond)},
		{Value: math.SmallestNonzeroFloat64, Timestamp: now.Add(-2 * time.Minute)},
		{Value: math.MaxInt64, Timestamp: now.Add(-time.Minute)},
	}
	for _, point := range want {
		// Reports arrive stamped in other zones; the instant is what counts.
		history.AddGuestMetric("vm", "cpu", point.Value, point.Timestamp.In(time.FixedZone("agent", 5400)))
	}
	got := history.GetGuestMetrics("vm", "cpu", time.Hour)
	if !reflect.DeepEqual(got, want) || !math.Signbit(got[1].Value) {
		t.Fatalf("samples = %+v, want %+v", got, want)
	}
	if ranged := history.GetGuestMetricsInRange("vm", "cpu", want[1].Timestamp, want[2].Timestamp); !reflect.DeepEqual(ranged, want[1:3]) {
		t.Fatalf("inclusive range = %+v, want %+v", ranged, want[1:3])
	}
	if ranged := history.GetGuestMetricsInRange("vm", "cpu", time.Time{}, now); !reflect.DeepEqual(ranged, want) {
		t.Fatalf("range from the zero time = %+v, want %+v", ranged, want)
	}
}

func TestHistoryOrdersOutOfRangeTimestamps(t *testing.T) {
	now := time.Now()
	last := historyNanos(time.Time{}.AddDate(-5000, 0, 0))
	for _, at := range []time.Time{{}, time.Unix(0, 0), now, now.AddDate(100, 0, 0), now.AddDate(5000, 0, 0)} {
		if nanos := historyNanos(at); nanos < last {
			t.Fatalf("%v is stored before an earlier time", at)
		} else {
			last = nanos
		}
	}
	history := NewMetricsHistory(32, time.Hour)
	history.AddGuestMetric("vm", "cpu", 1, time.Time{})
	history.AddGuestMetric("vm", "cpu", 2, now)
	if got := history.GetGuestMetrics("vm", "cpu", 24*time.Hour); len(got) != 1 || got[0].Value != 2 {
		t.Fatalf("samples = %+v, want only the dated one", got)
	}
}

func TestVisitGuestMetricsMatchesReads(t *testing.T) {
	history := NewMetricsHistory(32, 4*time.Hour)
	now := time.Now().Round(0)
	for i, age := range []time.Duration{10 * time.Minute, 2 * time.Hour, time.Minute} { // Late sample behind a newer one.
		history.AddGuestMetric("vm", "cpu", float64(i), now.Add(-age))
	}
	history.AddGuestMetric("vm", "memory", 7, now)
	visited := map[string][]MetricPoint{}
	if !history.VisitGuestMetricsIfCovered("vm", []string{"cpu", "memory", "disk"}, time.Hour, false, func(metric string, points []MetricPoint) {
		visited[metric] = append([]MetricPoint{}, points...)
	}) {
		t.Fatal("in-memory history was not visited")
	}
	want := history.GetGuestMetricsFiltered("vm", []string{"cpu", "memory", "disk"}, time.Hour)
	if len(want["cpu"]) != 2 || !reflect.DeepEqual(visited, want) {
		t.Fatalf("visited = %+v, want %+v", visited, want)
	}
}

var historyReadBenchmarkSink []MetricPoint

// BenchmarkHistoryReadFilter times only the filter that ships. Timing the legacy
// reference failed the regression gate on unrelated pull requests: its loop moves
// by up to 20% with its address in the test binary, and it never reaches users.
func BenchmarkHistoryReadFilter(b *testing.B) {
	for _, tc := range []struct {
		name           string
		size, retained int
		interleaved    bool
	}{
		{"empty", 0, 0, false}, {"expired", 2880, 0, false},
		{"one", 2880, 1, false}, {"hour", 2880, 60, false},
		{"day", 2880, 1440, false}, {"all", 2880, 2880, false},
		{"interleaved", 2880, 1440, true},
	} {
		data, cutoff := historyReadFixture(tc.size, tc.retained, tc.interleaved)
		stored := storedSamples(data...)
		b.Run(tc.name, func(b *testing.B) {
			if !reflect.DeepEqual(readHistory(stored, cutoff), legacyHistoryReadFilter(data, cutoff)) {
				b.Fatal("benchmark changed samples")
			}
			b.ReportAllocs()
			b.ResetTimer()
			for i := 0; i < b.N; i++ {
				historyReadBenchmarkSink = readHistory(stored, cutoff)
			}
		})
	}
}

func TestDropOldestPointsKeepsTheRestInOrder(t *testing.T) {
	for _, total := range []int{1, 64, 65, 129, 1000} {
		for _, n := range []int{0, 1, 63, 64, 65, total} {
			if n > total {
				continue
			}
			points := make([]historyPoint, total)
			for i := range points {
				points[i] = historyPoint{value: float64(i), at: int64(i)}
			}
			got := dropOldestPoints(points, n)
			if len(got) != total-n || cap(got) != total {
				t.Fatalf("dropping %d of %d: len=%d cap=%d", n, total, len(got), cap(got))
			}
			for i, point := range got {
				if point.at != int64(i+n) || point.value != float64(i+n) {
					t.Fatalf("dropping %d of %d: point %d = %+v", n, total, i, point)
				}
			}
		}
	}
}
