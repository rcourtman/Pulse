package metrics

import (
	"math"
	"testing"
	"time"
)

// Polling can be as slow as once an hour. Between two samples the store then
// has empty minutes, and the rollup must still keep pace with the clock:
// falling behind loses the raw samples that retention deletes first.
func TestStoreRollupKeepsPaceWithSlowSampling(t *testing.T) {
	for _, interval := range []time.Duration{30 * time.Second, 2 * time.Minute, 6 * time.Minute, 10 * time.Minute, 20 * time.Minute} {
		t.Run(interval.String(), func(t *testing.T) {
			store, err := NewStore(DefaultConfig(t.TempDir()))
			if err != nil {
				t.Fatal(err)
			}
			defer store.Close()
			if err := store.WaitForMaintenance(5 * time.Second); err != nil {
				t.Fatal(err)
			}

			end := time.Now().Truncate(time.Hour)
			start := end.Add(-10 * time.Hour)
			signal := func(ts time.Time) float64 { return ts.Sub(start).Minutes() }

			// Replay ten hours of the maintenance schedule. The store reads the
			// real clock, so a run at an earlier time is one whose age limits
			// are longer by the difference.
			retention := store.config.RetentionRaw
			next := start
			for run := 0; !start.Add(time.Duration(run) * store.config.RollupInterval).After(end); run++ {
				at := start.Add(time.Duration(run) * store.config.RollupInterval)
				var batch []WriteMetric
				for ; !next.After(at); next = next.Add(interval) {
					batch = append(batch, WriteMetric{ResourceType: "vm", ResourceID: "slow", MetricType: "cpu", Value: signal(next), Timestamp: next, Tier: TierRaw})
				}
				store.WriteBatchSync(batch)
				age := time.Since(at)
				if !store.rollupTier(TierRaw, TierMinute, time.Minute, rawRollupMinAge+age) ||
					!store.rollupTier(TierMinute, TierHourly, time.Hour, time.Hour+age) {
					t.Fatal("rollup failed")
				}
				if run%4 == 3 {
					if _, err := store.db.Exec(`DELETE FROM metrics WHERE tier = 'raw' AND timestamp < ?`, at.Add(-retention).Unix()); err != nil {
						t.Fatal(err)
					}
				}
			}

			points, err := store.Query("vm", "slow", "cpu", start, end, 0)
			if err != nil {
				t.Fatal(err)
			}
			for i := 1; i < len(points); i++ {
				if gap := points[i].Timestamp.Sub(points[i-1].Timestamp); gap > max(interval, time.Minute) {
					t.Fatalf("samples lost: %s gap at %s", gap, points[i].Timestamp.Sub(start))
				}
			}
			for hour := start; hour.Before(end.Add(-2 * time.Hour)); hour = hour.Add(time.Hour) {
				sum, count := 0.0, 0
				for ts := start; ts.Before(hour.Add(time.Hour)); ts = ts.Add(interval) {
					if !ts.Before(hour) {
						sum += signal(ts)
						count++
					}
				}
				var got float64
				if err := store.db.QueryRow(`SELECT value FROM metrics WHERE tier = 'hourly' AND timestamp = ?`, hour.Unix()).Scan(&got); err != nil {
					t.Fatalf("hour %s: %v", hour.Sub(start), err)
				}
				if want := sum / float64(count); math.Abs(got-want) > 1e-6 {
					t.Errorf("hour %s average = %v, want %v", hour.Sub(start), got, want)
				}
			}
		})
	}
}

// A clock that ran ahead leaves a rollup checkpoint in the future. Once the
// clock is corrected, history must keep rolling up before retention removes
// the raw samples.
func TestStoreRollupRecoversAfterClockRanAhead(t *testing.T) {
	cfg := DefaultConfig(t.TempDir())
	cfg.FlushInterval = time.Hour
	store, err := NewStore(cfg)
	if err != nil {
		t.Fatalf("NewStore: %v", err)
	}
	defer store.Close()
	if err := store.WaitForMaintenance(5 * time.Second); err != nil {
		t.Fatal(err)
	}

	now := time.Now().Truncate(time.Minute)
	at := func(offset time.Duration, value float64, tier Tier) WriteMetric {
		return WriteMetric{ResourceType: "vm", ResourceID: "vm-1", MetricType: "cpu",
			Value: value, Timestamp: now.Add(offset), Tier: tier}
	}
	batch := []WriteMetric{
		at(-4*time.Hour, 5, TierMinute), // rolled up before the jump
		at(24*time.Hour, 5, TierMinute), // rolled up while the clock was ahead
	}
	for m := 121; m < 180; m++ {
		batch = append(batch, at(-time.Duration(m)*time.Minute, 10, TierRaw))
	}
	store.WriteBatchSync(batch)
	if err := store.setMetaInt("rollup:raw:minute", now.Add(24*time.Hour).Unix()); err != nil {
		t.Fatalf("set checkpoint: %v", err)
	}

	store.runRollup()
	store.runRollup()
	store.runRetention()

	points, err := store.Query("vm", "vm-1", "cpu", now.Add(-3*time.Hour), now.Add(-2*time.Hour), 0)
	if err != nil {
		t.Fatalf("Query: %v", err)
	}
	if len(points) != 59 {
		t.Fatalf("got %d points of history after the clock was corrected, want 59", len(points))
	}
}
