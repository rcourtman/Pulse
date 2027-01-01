package metrics

import (
	"testing"
	"time"
)

// The clock ran three days ahead for a while, so the rollup saved a checkpoint
// there, and was then corrected. Raw samples are kept for two hours only: if
// the rollup waited for the clock to reach the checkpoint, they would be lost.
func TestStoreRollupContinuesAfterTheClockIsSetBack(t *testing.T) {
	store, err := NewStore(DefaultConfig(t.TempDir()))
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()
	if err := store.WaitForMaintenance(5 * time.Second); err != nil {
		t.Fatal(err)
	}

	end := time.Now().Truncate(time.Minute).Add(-rawRollupMinAge - time.Minute)
	start := end.Add(-80 * time.Minute)
	ahead := end.Add(72 * time.Hour)
	var batch []WriteMetric
	add := func(at time.Time, value float64, tier Tier) {
		batch = append(batch, WriteMetric{ResourceType: "vm", ResourceID: "100", MetricType: "cpu", Value: value, Timestamp: at, Tier: tier})
	}
	add(start, 1, TierMinute) // summarised before the clock ran ahead
	for at := start; at.Before(end); at = at.Add(30 * time.Second) {
		add(at, 50, TierRaw)
	}
	add(ahead, 2, TierMinute)
	store.WriteBatchSync(batch)
	if err := store.setMetaInt("rollup:raw:minute", ahead.Unix()); err != nil {
		t.Fatal(err)
	}

	store.runRollup()

	rows := make(map[int64]float64)
	result, err := store.db.Query(`SELECT timestamp, value FROM metrics WHERE tier = 'minute'`)
	if err != nil {
		t.Fatal(err)
	}
	defer result.Close()
	for result.Next() {
		var at int64
		var value float64
		if err := result.Scan(&at, &value); err != nil {
			t.Fatal(err)
		}
		rows[at] = value
	}
	if rows[start.Unix()] != 1 || rows[ahead.Unix()] != 2 {
		t.Errorf("existing summaries changed: %v, %v", rows[start.Unix()], rows[ahead.Unix()])
	}
	missing := 0
	for at := start.Add(time.Minute); at.Before(end); at = at.Add(time.Minute) {
		if rows[at.Unix()] != 50 {
			missing++
		}
	}
	if missing > 0 {
		t.Errorf("%d of 79 minutes were not summarised", missing)
	}
	if checkpoint, _ := store.getMetaInt("rollup:raw:minute"); checkpoint > time.Now().Unix() {
		t.Error("the checkpoint is still ahead of the clock")
	}
}
