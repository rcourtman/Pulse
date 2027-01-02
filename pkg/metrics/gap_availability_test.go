package metrics

import (
	"fmt"
	"testing"
	"time"
)

func gapLatency(ms int64) *int64 { return &ms }

func writeGapReadings(t *testing.T, store *Store, target string, from time.Time, count int, every, valid time.Duration, outcome AvailabilityOutcome, latency *int64) {
	t.Helper()
	for i := range count {
		at := from.Add(time.Duration(i) * every)
		id := fmt.Sprintf("%s-%d", target, at.UnixNano())
		if err := store.WriteAvailabilityObservationSync(availabilityObservation(id, target, 1, outcome, at, valid, latency)); err != nil {
			t.Fatal(err)
		}
	}
}

func gapAvailability(t *testing.T, store *Store, target string, start, end time.Time) AvailabilityHistoryTarget {
	t.Helper()
	result, err := store.QueryAvailabilityHistory([]string{target}, start, end, 0)
	if err != nil {
		t.Fatal(err)
	}
	return result[target]
}

func checkGapDurations(t *testing.T, view string, target AvailabilityHistoryTarget, up, down float64) {
	t.Helper()
	var bucketUp, bucketDown float64
	for _, bucket := range target.Buckets {
		bucketUp += bucket.ReachableSeconds
		bucketDown += bucket.UnreachableSeconds
		if known, length := bucket.ReachableSeconds+bucket.UnreachableSeconds, bucket.End.Sub(bucket.Start).Seconds(); known > length {
			t.Errorf("%s: bucket at %v reports %vs of readings in %vs", view, bucket.Start, known, length)
		}
	}
	if target.Summary.ReachableSeconds != up || target.Summary.UnreachableSeconds != down {
		t.Errorf("%s: up %vs, down %vs; want %v and %v", view, target.Summary.ReachableSeconds, target.Summary.UnreachableSeconds, up, down)
	}
	if bucketUp != up || bucketDown != down {
		t.Errorf("%s: bars add up to %vs up, %vs down; want %v and %v", view, bucketUp, bucketDown, up, down)
	}
}

// Every reading is saved at three levels of detail. Each uptime range has to
// count an outage exactly once, before and after the finer levels expire.
func TestUptimeCountsEachOutageOnceInEveryRange(t *testing.T) {
	cfg := DefaultConfig(t.TempDir())
	store := openGapStore(t, cfg)
	const day = 24 * time.Hour
	end := time.Now().UTC().Truncate(time.Hour)
	noon := func(daysAgo int) time.Time { return end.Truncate(day).AddDate(0, 0, -daysAgo).Add(12 * time.Hour) }

	// Ten minutes up, then ten minutes down, on days that the 120-day range
	// reads from the daily, hourly and minute levels respectively. The final
	// reading closes the outage, as the next check would.
	for _, daysAgo := range []int{100, 30, 3} {
		writeGapReadings(t, store, "nas", noon(daysAgo), 2, 5*time.Minute, 5*time.Minute, AvailabilityReachable, nil)
		writeGapReadings(t, store, "nas", noon(daysAgo).Add(10*time.Minute), 2, 5*time.Minute, 5*time.Minute, AvailabilityUnreachable, nil)
		writeGapReadings(t, store, "nas", noon(daysAgo).Add(20*time.Minute), 1, time.Minute, time.Minute, AvailabilityIndeterminate, nil)
	}
	check := func(stage string, store *Store) {
		t.Helper()
		for _, r := range []struct{ days, outages int }{{6, 1}, {40, 2}, {120, 3}} {
			view := fmt.Sprintf("%s, %d days", stage, r.days)
			checkGapDurations(t, view, gapAvailability(t, store, "nas", end.Add(-time.Duration(r.days)*day), end), float64(600*r.outages), float64(600*r.outages))
		}
	}
	check("fresh", store)
	closeGapStore(t, store)
	check("after retention and restart", openGapStore(t, cfg))
}

// A reading stays valid for several check intervals so one late check is not
// an outage. The next reading replaces it, or uptime would exceed 100%.
func TestNextReadingEndsThePreviousOne(t *testing.T) {
	store := openGapStore(t, DefaultConfig(t.TempDir()))
	end := time.Now().UTC().Truncate(time.Minute)
	start := end.Add(-time.Hour)
	writeGapReadings(t, store, "web", start.Add(10*time.Minute), 10, time.Minute, 5*time.Minute, AvailabilityReachable, nil)
	writeGapReadings(t, store, "web", start.Add(20*time.Minute), 1, time.Minute, 5*time.Minute, AvailabilityUnreachable, nil)

	target := gapAvailability(t, store, "web", start, end)
	checkGapDurations(t, "one hour", target, 600, 300)
	if target.Summary.UnknownSeconds != 2700 {
		t.Errorf("unknown time = %vs, want 2700: readings must expire", target.Summary.UnknownSeconds)
	}
}

// The latest reading counts only until now, not for its remaining validity.
func TestCurrentReadingDoesNotCountFutureTime(t *testing.T) {
	store := openGapStore(t, DefaultConfig(t.TempDir()))
	end := time.Now().UTC().Truncate(time.Minute)
	writeGapReadings(t, store, "web", end.Add(-2*time.Minute), 1, time.Minute, time.Hour, AvailabilityUnreachable, nil)
	// The extra half minute makes the last bar end now, partway through a step.
	checkGapDurations(t, "one hour", gapAvailability(t, store, "web", end.Add(-time.Hour-30*time.Second), end), 0, 120)
}

// Slowest and fastest replies must survive merging many readings into a bar,
// and a failed check's timeout is not a reply time.
func TestLatencyExtremesSurviveMerging(t *testing.T) {
	store := openGapStore(t, DefaultConfig(t.TempDir()))
	end := time.Now().UTC().Truncate(24 * time.Hour)
	base := end.Add(-3 * time.Hour)
	for i, reading := range []struct {
		outcome AvailabilityOutcome
		ms      int64
	}{
		{AvailabilityReachable, 40}, {AvailabilityReachable, 900}, {AvailabilityReachable, 5},
		{AvailabilityUnreachable, 30000}, {AvailabilityReachable, 55},
	} {
		writeGapReadings(t, store, "web", base.Add(time.Duration(i)*20*time.Second), 1, time.Minute, time.Minute, reading.outcome, gapLatency(reading.ms))
	}
	for _, days := range []int{1, 60} {
		got := gapAvailability(t, store, "web", end.AddDate(0, 0, -days), end).Summary.ReachableLatencyMillis
		if got == nil || got.Min != 5 || got.Max != 900 || got.Average != 250 {
			t.Errorf("%d-day latency = %+v, want 5 to 900, average 250", days, got)
		}
	}
}
