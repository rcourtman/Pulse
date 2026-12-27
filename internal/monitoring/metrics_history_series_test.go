package monitoring

import (
	"math"
	"math/rand"
	"reflect"
	"runtime"
	"testing"
	"testing/synctest"
	"time"
)

// plainHistory is the unpacked reference that historySeries must match.
type plainHistory []historyPoint

func (p plainHistory) add(point historyPoint, limit int, cutoff int64) plainHistory {
	if n := len(p); n > 0 && p[n-1].at == point.at {
		p[n-1] = point
	} else {
		p = append(p, point)
	}
	for len(p) > 0 && p[0].at <= cutoff {
		p = p[1:]
	}
	return p[max(0, len(p)-limit):]
}

func (p plainHistory) read(from, to int64) []MetricPoint {
	points := []MetricPoint{}
	for _, point := range p {
		if point.at >= from && point.at <= to {
			points = append(points, point.metricPoint())
		}
	}
	return points
}

// Two metrics of one guest get gaps, repeats, late samples and pauses that
// expire part or all of the series, and must read like plain lists throughout.
func TestHistorySeriesMatchesPlainSamples(t *testing.T) {
	for seed := range int64(6) {
		synctest.Test(t, func(t *testing.T) {
			random := rand.New(rand.NewSource(seed))
			const limit, retention = 1000, 4 * time.Hour
			history := NewMetricsHistory(limit, retention)
			kinds := []string{"cpu", "memoryused"}
			plain := map[string]plainHistory{}
			latest := time.Now()
			for step := range 4000 {
				time.Sleep(time.Duration(8+random.Intn(5)) * time.Second)
				if random.Intn(700) == 0 {
					time.Sleep(time.Duration(random.Intn(300)) * time.Minute)
				}
				now, at := time.Now(), latest
				switch random.Intn(40) {
				case 0: // The same time again replaces the sample.
				case 1:
					at = now.Add(-time.Duration(random.Intn(5*3600)) * time.Second)
				default:
					at = now.Add(time.Duration(random.Intn(1e6)))
				}
				latest = at
				for _, kind := range kinds {
					if random.Intn(50) == 0 {
						continue
					}
					value := []float64{0, 42, random.Float64() * 100, float64(random.Int63n(1<<38) &^ 4095), -random.ExpFloat64()}[random.Intn(5)]
					history.AddGuestMetric("vm", kind, value, at)
					plain[kind] = plain[kind].add(historyPoint{value, at.UnixNano()}, limit, now.Add(-retention).UnixNano())
				}
				if step%500 == 0 {
					history.Cleanup()
				}
				if step%25 != 0 {
					continue
				}
				for _, kind := range kinds {
					cutoff, end := now.Add(-time.Duration(random.Intn(5*3600))*time.Second), now.Add(-time.Duration(random.Intn(3600))*time.Second)
					if got, want := history.GetGuestMetrics("vm", kind, now.Sub(cutoff)), plain[kind].read(cutoff.UnixNano()+1, math.MaxInt64); !reflect.DeepEqual(got, want) {
						t.Fatalf("seed %d step %d %s: read %d samples, want %d", seed, step, kind, len(got), len(want))
					}
					if got, want := history.GetGuestMetricsInRange("vm", kind, cutoff, end), plain[kind].read(cutoff.UnixNano(), end.UnixNano()); !reflect.DeepEqual(got, want) {
						t.Fatalf("seed %d step %d %s: ranged read %d samples, want %d", seed, step, kind, len(got), len(want))
					}
					series := guestMetricSeries(history.guestMetrics["vm"], kind)
					if series == nil {
						continue
					}
					if series.len() != len(plain[kind]) {
						t.Fatalf("seed %d step %d %s: holds %d samples, want %d", seed, step, kind, series.len(), len(plain[kind]))
					}
					for i, point := range plain[kind] {
						if series.at(i) != point.at {
							t.Fatalf("seed %d step %d %s: sample %d is out of place", seed, step, kind, i)
						}
					}
				}
			}
		})
	}
}

func TestPackedValuesKeepEveryBit(t *testing.T) {
	values := []float64{
		0, math.Copysign(0, -1), 0, 1, 1, 0.1 + 0.2, -0.1, math.SmallestNonzeroFloat64, 1e30, -1e30,
		math.MaxInt64, 34359738368, 34359742464, math.Float64frombits(0x0100000000000001), math.Float64frombits(1), 0,
	}
	random := rand.New(rand.NewSource(1))
	for len(values) < historyBlockPoints {
		values = append(values, math.Float64frombits(random.Uint64()&^(0xff<<56)))
	}
	points := make([]historyPoint, len(values))
	for i, value := range values {
		points[i] = historyPoint{value: value, at: int64(i)}
	}
	// Every length, so each value is also the last one in its block.
	for n := 1; n <= len(points); n++ {
		packed, bits := packValues(nil, points[:n]), uint64(0)
		for i := range n {
			if bits, packed = unpackValue(bits, packed); bits != math.Float64bits(values[i]) {
				t.Fatalf("value %d of %d = %x, want %x", i, n, bits, math.Float64bits(values[i]))
			}
		}
		if len(packed) != 0 {
			t.Fatalf("%d bytes left after %d values", len(packed), n)
		}
	}
}

// Rates start one poll after the other metrics. They must still end up on the
// same list of times, or that list is stored once for each metric.
func TestHistorySeriesOfOneResourceShareTimes(t *testing.T) {
	history := NewMetricsHistory(1000, 24*time.Hour)
	fillGuestHistory(history, "vm", time.Now().Add(-6*time.Hour), 1500)
	metrics := history.guestMetrics["vm"]
	for name, series := range map[string]historySeries{"memory": metrics.Memory, "disk": metrics.Disk, "netin": metrics.NetworkIn, "netout": metrics.NetworkOut} {
		if len(series.packed) < 6 {
			t.Fatalf("%s packed only %d blocks", name, len(series.packed))
		}
		for i, block := range series.packed {
			if &block.times()[0] != &metrics.CPU.packed[i].times()[0] {
				t.Errorf("%s block %d keeps its own times", name, i)
			}
		}
	}
}

// A full history fills the blocks it drops again. That must not reach a copy, or
// the samples of another resource.
func TestDroppedHistoryBlocksAreNotSharedWhenFilledAgain(t *testing.T) {
	history := NewMetricsHistory(1000, 24*time.Hour)
	start := time.Now().Add(-12 * time.Hour)
	ids := []string{"a", "bb", "ccc"}
	for _, id := range ids {
		fillGuestHistory(history, id, start, 1100)
	}
	read := func(history *MetricsHistory, id string) map[string][]MetricPoint {
		return history.GetAllGuestMetrics(id, 24*time.Hour)
	}
	copied := history.clone()
	want := map[string]map[string][]MetricPoint{}
	for _, id := range ids {
		want[id] = read(history, id)
		if !reflect.DeepEqual(read(copied, id), want[id]) {
			t.Fatalf("the copy of %s differs", id)
		}
	}
	list := copied.guestMetrics["a"].CPU.packed[2].list
	if list != copied.guestMetrics["a"].Memory.packed[2].list || list == history.guestMetrics["a"].CPU.packed[2].list {
		t.Fatal("a copy must share times between its own metrics only")
	}
	fillGuestHistory(history, "a", start.Add(4*time.Hour), 2500)
	if len(history.seriesTimes.spareLists) == 0 && len(history.seriesTimes.spareValues) == 0 {
		t.Fatal("no dropped block was kept, so this test proves nothing")
	}
	for _, id := range ids {
		if !reflect.DeepEqual(read(copied, id), want[id]) {
			t.Errorf("recording changed the copy of %s", id)
		}
		if id != "a" && !reflect.DeepEqual(read(history, id), want[id]) {
			t.Errorf("recording one guest changed %s", id)
		}
	}
	fillGuestHistory(copied, "bb", start.Add(4*time.Hour), 2500)
	if !reflect.DeepEqual(read(history, "bb"), want["bb"]) {
		t.Error("recording in the copy changed the original")
	}
}

func TestHistoryMemoryPerGuest(t *testing.T) {
	const guests = 50
	perGuest := measureGuestHistoryBytes(guests)
	t.Logf("%d bytes for each guest with 8 full series", perGuest)
	// Plain 16-byte samples take 128,000 bytes.
	if perGuest > 80_000 {
		t.Errorf("a guest's full history takes %d bytes, want at most 80,000", perGuest)
	}
}

func measureGuestHistoryBytes(guests int) uint64 {
	history := NewMetricsHistory(1000, 24*time.Hour)
	start := time.Now().Add(-6 * time.Hour)
	var before, after runtime.MemStats
	runtime.GC()
	runtime.ReadMemStats(&before)
	for i := range guests {
		// Stop at different points between two packings.
		fillGuestHistory(history, string(rune('a'+i)), start.Add(time.Duration(i)*time.Millisecond), 1000+i*7)
	}
	runtime.GC()
	runtime.ReadMemStats(&after)
	runtime.KeepAlive(history)
	return (after.HeapAlloc - before.HeapAlloc) / uint64(guests)
}

// fillGuestHistory records polls like those of a live VM: a full-precision CPU
// share, memory in 4 KiB pages, a steady disk, and I/O rates that start one poll
// late because a rate needs two readings.
func fillGuestHistory(history *MetricsHistory, id string, start time.Time, polls int) {
	random := rand.New(rand.NewSource(int64(len(id)) + start.UnixNano()))
	const total = 16 << 30
	used := int64(6 << 30)
	rate := func(mean, quiet float64) float64 {
		if random.Float64() < quiet {
			return 0
		}
		return math.Trunc(mean*random.ExpFloat64()/4096) * 4096 / (10 + random.Float64()/100)
	}
	for i := range polls {
		at := start.Add(time.Duration(i)*10*time.Second + time.Duration(random.Intn(2e8)))
		used = min(max(used+(random.Int63n(1<<27)-1<<26)&^4095, 1<<30), total)
		samples := []guestMetricSample{
			{"cpu", 100 * random.Float64() * 0.2},
			{"memory", float64(used) / total * 100},
			{"memoryused", float64(used)},
			{"disk", 41.5 + float64(i/200)/7},
		}
		if i > 0 {
			samples = append(samples, guestMetricSample{"diskread", rate(1e5, 0.7)}, guestMetricSample{"diskwrite", rate(1e6, 0.1)},
				guestMetricSample{"netin", rate(1e5, 0)}, guestMetricSample{"netout", rate(1e5, 0)})
		}
		history.addGuestMetrics(id, at, samples)
	}
}
