package monitoring

import (
	"math"
	"runtime"
	"runtime/debug"
	"slices"
	"testing"
	"testing/synctest"
	"time"
)

func TestMetricsHistoryFullWindowPreservesTrimOrder(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		now := time.Now()
		cutoff := now.Add(-time.Hour)
		fresh := MetricPoint{Value: 1, Timestamp: now.Add(-time.Minute)}
		expired := MetricPoint{Value: 2, Timestamp: cutoff}
		incoming := MetricPoint{Value: 3, Timestamp: now}
		for _, tc := range []struct {
			name      string
			old, want []MetricPoint
			point     MetricPoint
		}{
			{"single slot", []MetricPoint{fresh}, []MetricPoint{incoming}, incoming},
			{"late sample previously kept behind fresh head", []MetricPoint{fresh, expired}, []MetricPoint{expired, incoming}, incoming},
			{"retention trims expired prefix at cutoff", []MetricPoint{expired, expired, fresh}, []MetricPoint{fresh, incoming}, incoming},
			{"expired series accepts fresh sample", []MetricPoint{expired, expired}, []MetricPoint{incoming}, incoming},
			{"no retained samples", []MetricPoint{expired}, nil, MetricPoint{Value: 3, Timestamp: cutoff.Add(-time.Minute)}},
			{"duplicate tail replaces instead of evicting", []MetricPoint{fresh, incoming}, []MetricPoint{fresh, {Value: 4, Timestamp: now}}, MetricPoint{Value: 4, Timestamp: now}},
			{"invalid sample leaves entire buffer untouched", []MetricPoint{fresh, incoming}, []MetricPoint{fresh, incoming}, MetricPoint{Value: math.NaN(), Timestamp: now}},
		} {
			full := storedSamples(tc.old...)
			mh := NewMetricsHistory(full.len(), time.Hour)
			if mh.appendMetric(full, storedSamples(tc.point).recent[0]); !slices.Equal(full.recent, storedSamples(tc.want...).recent) {
				t.Errorf("%s: retained samples = %v, want %v", tc.name, readSamples(full), tc.want)
			}
		}
	})
}

func TestMetricsHistoryMemoryStability(t *testing.T) {
	if testing.Short() {
		t.Skip("skipping memory regression in short mode")
	}

	history := NewMetricsHistory(64, time.Minute)
	warmupIterations := 50
	measureIterations := 200

	seed := func(iter int) {
		now := time.Now()
		value := float64(iter % 100)
		history.AddGuestMetric("guest-1", "memory", value, now)
		history.AddGuestMetric("guest-1", "cpu", value, now)
		history.AddNodeMetric("node-1", "memory", value, now)
		history.AddStorageMetric("storage-1", "usage", value, now)
		history.Cleanup()
	}

	for i := 0; i < warmupIterations; i++ {
		seed(i)
	}

	runtime.GC()
	debug.FreeOSMemory()
	var baseline runtime.MemStats
	runtime.ReadMemStats(&baseline)

	for i := 0; i < measureIterations; i++ {
		seed(i)
	}

	runtime.GC()
	debug.FreeOSMemory()
	var after runtime.MemStats
	runtime.ReadMemStats(&after)

	if baseline.HeapAlloc > 0 {
		allowed := baseline.HeapAlloc + 5*1024*1024
		growthRatio := float64(after.HeapAlloc) / float64(baseline.HeapAlloc)
		if after.HeapAlloc > allowed && growthRatio > 1.25 {
			t.Fatalf("heap allocation grew too much: baseline=%d final=%d ratio=%.2f", baseline.HeapAlloc, after.HeapAlloc, growthRatio)
		}
	}
}

// TestAppendMetricReleasesSeedSizedCapacity pins the demo-wedge fix: a dense
// historical seed builds a large backing array, and once retention trims the
// window down, the live append path must copy into a right-sized array
// rather than re-slicing and pinning the seed-sized one. Pre-fix, every
// series retained its full seed capacity (~2,800 points) forever while
// holding a few hundred live points, which pinned ~700MB across the demo
// estate's series and wedged the process against its memory cgroup.
func TestAppendMetricReleasesSeedSizedCapacity(t *testing.T) {
	mh := NewMetricsHistory(3500, time.Hour)

	const seedPoints = 2820
	values := make([]float64, seedPoints)
	timestamps := make([]time.Time, seedPoints)
	// Seed entirely outside the retention window so the first live append
	// trims it away, mirroring a seed that has aged out.
	start := time.Now().Add(-3 * time.Hour)
	for i := range values {
		values[i] = float64(i % 100)
		timestamps[i] = start.Add(time.Duration(i) * time.Second)
	}
	mh.addGuestMetricSeries("guest-1", "cpu", values, timestamps)

	series := mh.guestMetrics["guest-1"].CPU
	if series.len() != 0 {
		t.Fatalf("expected aged-out seed to be trimmed on backfill, got len=%d", series.len())
	}

	mh.AddGuestMetric("guest-1", "cpu", 42, time.Now())
	series = mh.guestMetrics["guest-1"].CPU
	if series.len() != 1 {
		t.Fatalf("expected exactly the live point after trim, got len=%d", series.len())
	}
	if slots := heldSlots(series); slots > 64 {
		t.Fatalf("append pinned the seed: %d slots for one point", slots)
	}
}

// TestCleanupReleasesSeedSizedCapacity covers the same pinning through the
// periodic Cleanup path: a mostly-expired series must not keep its original
// backing array just because a few points survive the cutoff.
func TestCleanupReleasesSeedSizedCapacity(t *testing.T) {
	mh := NewMetricsHistory(3500, time.Hour)

	now := time.Now()
	mh.retentionTime = 24 * time.Hour
	// 2000 points spanning ~20h up to now; only ~100 fall inside the 1h
	// retention window, so cleanup must shed the memory held for all 2000.
	for i := 0; i < 2000; i++ {
		mh.AddGuestMetric("guest-1", "cpu", float64(i%100), now.Add(-20*time.Hour).Add(time.Duration(i)*36*time.Second))
	}
	before := heldSlots(mh.guestMetrics["guest-1"].CPU)
	mh.retentionTime = time.Hour

	mh.Cleanup()

	series := mh.guestMetrics["guest-1"].CPU
	if series.len() == 0 || series.len() > 101 {
		t.Fatalf("cleanup kept %d points, want the last hour", series.len())
	}
	if slots := heldSlots(series); slots > series.len()+2*historyBlockPoints {
		t.Fatalf("cleanup pinned expired points: %d slots for %d points (was %d)", slots, series.len(), before)
	}
}

// heldSlots is how many samples the memory of a series has room for.
func heldSlots(series historySeries) int {
	slots := cap(series.recent)
	for _, block := range series.packed[:cap(series.packed)] {
		if block.list != nil {
			slots += len(block.times())
		}
	}
	return slots
}

func TestCleanupUsedMemoryReleasesSeedSizedCapacity(t *testing.T) {
	for _, scope := range []string{"guest", "node"} {
		t.Run(scope, func(t *testing.T) {
			mh := NewMetricsHistory(3500, 4*time.Hour)
			add := mh.AddGuestMetric
			entries := mh.guestMetrics
			if scope == "node" {
				add, entries = mh.AddNodeMetric, mh.nodeMetrics
			}
			now := time.Now()
			for i := 0; i < 2000; i++ {
				add("resource", "memoryused", float64(i), now.Add(-2*time.Hour).Add(time.Duration(i)*time.Second))
			}
			add("resource", "memoryused", 4096, now.Add(-time.Minute))
			add("resource", "cpu", 25, now)
			mh.retentionTime = time.Hour
			mh.Cleanup()
			series := entries["resource"].MemoryUsed
			if got := readSamples(&series); len(got) != 1 || got[0].Value != 4096 || !got[0].Timestamp.Equal(now.Add(-time.Minute)) {
				t.Fatalf("used-memory retention kept %v, want the unchanged live point", got)
			}
			if slots := heldSlots(series); slots > historyBlockPoints {
				t.Fatalf("used-memory cleanup pinned expired points: %d slots for one point", slots)
			}
		})
	}
}
