package metrics

import (
	"testing"
	"time"
)

// The clock ran ahead for a while and was corrected. What was stored then lies
// in the future, and must give way when that time really comes.
func TestStoreDropsSamplesOfAClockThatRanAhead(t *testing.T) {
	store, err := NewStore(DefaultConfig(t.TempDir()))
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()
	if err := store.WaitForMaintenance(5 * time.Second); err != nil {
		t.Fatal(err)
	}
	now := time.Now()
	at := map[string]time.Time{"past": now.Add(-time.Hour), "soon": now.Add(10 * time.Minute), "tomorrow": now.Add(24 * time.Hour)}
	var batch []WriteMetric
	for name, when := range at {
		for _, tier := range []Tier{TierRaw, TierMinute, TierHourly, TierDaily} {
			batch = append(batch, WriteMetric{ResourceType: "vm", ResourceID: name, MetricType: "cpu", Value: 1, Timestamp: when, Tier: tier})
		}
	}
	store.WriteBatchSync(batch)
	check := func(step string, past, soon, tomorrow int) {
		t.Helper()
		for name, want := range map[string]int{"past": past, "soon": soon, "tomorrow": tomorrow} {
			var got int
			if err := store.db.QueryRow(`SELECT COUNT(*) FROM metrics WHERE resource_id = ?`, name).Scan(&got); err != nil {
				t.Fatal(err)
			}
			if got != want {
				t.Errorf("%s: %d samples of %s, want %d", step, got, name, want)
			}
		}
	}

	// Right after a start or a correction it is the clock that may be wrong.
	store.dropSupersededSamples(now)
	check("start", 4, 4, 4)
	if store.samplesAheadUntil != -1 {
		t.Error("the start did not ask for a look at the newest samples")
	}
	store.clockSteadySince = now.Add(-2 * clockSteadyFor)
	store.clockSeenWall = store.clockSeenWall.Add(3 * time.Hour)
	store.dropSupersededSamples(now)
	check("correction", 4, 4, 4)

	store.clockSteadySince = now.Add(-2 * clockSteadyFor)
	store.dropSupersededSamples(now)
	check("steady", 4, 0, 4)
}
