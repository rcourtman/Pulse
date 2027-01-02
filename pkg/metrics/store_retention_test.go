package metrics

import (
	"reflect"
	"testing"
	"time"
)

// Each resolution has a retention of its own. Cleanup must not apply a short
// one to the longer history, and must report a failed pass as not done.
func TestRetentionKeepsEachTierForItsOwnTime(t *testing.T) {
	t.Parallel()
	cfg := DefaultConfig(t.TempDir())
	cfg.FlushInterval = time.Hour
	cfg.RetentionRaw = 2 * time.Hour
	cfg.RetentionMinute = 24 * time.Hour
	cfg.RetentionHourly = 7 * 24 * time.Hour
	cfg.RetentionDaily = 90 * 24 * time.Hour
	store, err := NewStore(cfg)
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()
	// The start runs a cleanup of its own, which must not meet these samples.
	if err := store.WaitForMaintenance(0); err != nil {
		t.Fatal(err)
	}

	now := time.Now()
	retention := map[Tier]time.Duration{
		TierRaw: cfg.RetentionRaw, TierMinute: cfg.RetentionMinute,
		TierHourly: cfg.RetentionHourly, TierDaily: cfg.RetentionDaily,
	}
	var samples []WriteMetric
	for tier, keep := range retention {
		for value, age := range map[float64]time.Duration{1: keep - 10*time.Minute, 2: keep + 10*time.Minute} {
			samples = append(samples, WriteMetric{
				ResourceType: "vm", ResourceID: "vm-1", MetricType: "cpu", Value: value, Timestamp: now.Add(-age), Tier: tier,
			})
		}
	}
	store.WriteBatchSync(samples)
	values := func() map[string][]float64 {
		t.Helper()
		rows, err := store.db.Query(`SELECT tier, value FROM metrics ORDER BY tier, value`)
		if err != nil {
			t.Fatal(err)
		}
		defer rows.Close()
		found := map[string][]float64{}
		for rows.Next() {
			var tier string
			var value float64
			if err := rows.Scan(&tier, &value); err != nil {
				t.Fatal(err)
			}
			found[tier] = append(found[tier], value)
		}
		return found
	}
	for tier, found := range values() {
		if len(found) != 2 {
			t.Fatalf("%s holds %v before cleanup, want both samples", tier, found)
		}
	}

	store.lastRetentionNano.Store(0)
	if _, err := store.db.Exec(`CREATE TRIGGER no_delete BEFORE DELETE ON metrics BEGIN SELECT RAISE(ABORT, 'disk I/O error'); END`); err != nil {
		t.Fatal(err)
	}
	store.runRetention()
	if store.lastRetentionNano.Load() != 0 {
		t.Error("a cleanup that deleted nothing was recorded as done")
	}
	if _, err := store.db.Exec(`DROP TRIGGER no_delete`); err != nil {
		t.Fatal(err)
	}

	store.runRetention()
	want := map[string][]float64{"raw": {1}, "minute": {1}, "hourly": {1}, "daily": {1}}
	if got := values(); !reflect.DeepEqual(got, want) {
		t.Errorf("after cleanup the tiers hold %v, want only the samples within each retention", got)
	}
	if store.lastRetentionNano.Load() == 0 {
		t.Error("a completed cleanup was not recorded")
	}
}
