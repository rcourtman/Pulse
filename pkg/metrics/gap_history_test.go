package metrics

import (
	"bytes"
	"math"
	"os"
	"path/filepath"
	"testing"
	"time"
)

func openGapStore(t *testing.T, cfg StoreConfig) *Store {
	t.Helper()
	cfg.FlushInterval = time.Hour
	store, err := NewStore(cfg)
	if err != nil {
		t.Fatalf("NewStore: %v", err)
	}
	t.Cleanup(func() { _ = store.Close() })
	if err := store.WaitForMaintenance(30 * time.Second); err != nil {
		t.Fatalf("startup maintenance: %v", err)
	}
	return store
}

func closeGapStore(t *testing.T, store *Store) {
	t.Helper()
	if err := store.Close(); err != nil {
		t.Fatalf("Close: %v", err)
	}
}

func gapSample(id string, tier Tier, at time.Time, value float64) WriteMetric {
	return WriteMetric{ResourceType: "vm", ResourceID: id, MetricType: "cpu", Value: value, Timestamp: at, Tier: tier}
}

func gapQuery(t *testing.T, store *Store, id string, start, end time.Time) []MetricPoint {
	t.Helper()
	points, err := store.Query("vm", id, "cpu", start, end, 0)
	if err != nil {
		t.Fatalf("Query %s: %v", id, err)
	}
	return points
}

// Each level of detail has its own retention. Pruning one with another's limit
// would either empty the 90-day chart or let the database grow without bound.
func TestEachDetailLevelIsKeptForItsOwnRetention(t *testing.T) {
	store := openGapStore(t, DefaultConfig(t.TempDir()))
	now := time.Now()
	const day = 24 * time.Hour
	tiers := []struct {
		tier      Tier
		kept, old time.Duration
	}{
		{TierRaw, 110 * time.Minute, 130 * time.Minute},
		{TierMinute, 23 * time.Hour, 25 * time.Hour},
		{TierHourly, 6 * day, 8 * day},
		{TierDaily, 88 * day, 92 * day},
	}
	for _, tier := range tiers {
		id := string(tier.tier)
		store.WriteBatchSync([]WriteMetric{
			gapSample(id, tier.tier, now.Add(-tier.kept), 1),
			gapSample(id, tier.tier, now.Add(-tier.old), 2),
		})
	}
	store.runRetention()
	for _, tier := range tiers {
		points := gapQuery(t, store, string(tier.tier), now.Add(-100*day), now)
		if len(points) != 1 || points[0].Value != 1 {
			t.Errorf("%s after retention = %+v, want only the point aged %v", tier.tier, points, tier.kept)
		}
	}
}

// A short spike has to stay visible as the peak of the hour and the day once
// only averages are left, and the averages must not drift on the way.
func TestSpikeSurvivesEverySummaryAndRestart(t *testing.T) {
	cfg := DefaultConfig(t.TempDir())
	long := cfg
	long.RetentionRaw, long.RetentionMinute = 30*24*time.Hour, 30*24*time.Hour
	store := openGapStore(t, long)

	day := time.Now().UTC().Truncate(24*time.Hour).AddDate(0, 0, -3)
	first := day.Add(6 * time.Hour)
	var batch []WriteMetric
	for i := range 120 { // one sample a minute for two hours
		batch = append(batch, gapSample("vm-1", TierRaw, first.Add(time.Duration(i)*time.Minute), 50))
	}
	batch[17].Value, batch[80].Value = 98, 2 // the first hour's peak, the second hour's dip
	store.WriteBatchSync(batch)
	store.runRollup()

	check := func(stage string, store *Store) {
		t.Helper()
		for _, want := range []struct {
			start  time.Time
			points []MetricPoint
		}{
			{day.AddDate(0, 0, -2), []MetricPoint{{Value: 50.8, Min: 50, Max: 98}, {Value: 49.2, Min: 2, Max: 50}}},
			{day.AddDate(0, 0, -20), []MetricPoint{{Value: 50, Min: 2, Max: 98}}},
		} {
			got := gapQuery(t, store, "vm-1", want.start, time.Now())
			if len(got) != len(want.points) {
				t.Fatalf("%s: got %d points %+v, want %d", stage, len(got), got, len(want.points))
			}
			for i, p := range want.points {
				if math.Abs(got[i].Value-p.Value) > 1e-9 || got[i].Min != p.Min || got[i].Max != p.Max {
					t.Errorf("%s: point %d = %+v, want average %v, low %v, high %v", stage, i, got[i], p.Value, p.Min, p.Max)
				}
			}
		}
	}
	check("after rollup", store)
	closeGapStore(t, store)

	// The normal limits now remove the samples and minute averages.
	reopened := openGapStore(t, cfg)
	reopened.runRollup()
	check("after restart", reopened)
}

// An hour is summarised once and never revised, so it must not be summarised
// while samples for it are still arriving.
func TestAnHourStillFillingIsNotSummarisedEarly(t *testing.T) {
	store := openGapStore(t, DefaultConfig(t.TempDir()))
	// The first hour that is not yet a full hour old. The margin keeps the
	// choice right if the clock crosses an hour during the test.
	hour := time.Now().Add(-time.Hour + 10*time.Second).Truncate(time.Hour)
	store.WriteBatchSync([]WriteMetric{gapSample("vm-1", TierMinute, hour, 10)})
	store.runRollup()
	store.WriteBatchSync([]WriteMetric{gapSample("vm-1", TierMinute, hour.Add(20*time.Minute), 30)})
	// Later, when the whole hour is over.
	store.rollupTier(TierMinute, TierHourly, time.Hour, -time.Minute)

	points := gapQuery(t, store, "vm-1", hour.Add(-5*24*time.Hour), hour.Add(time.Minute))
	if len(points) != 1 || points[0].Value != 20 || points[0].Max != 30 {
		t.Fatalf("hour summary = %+v, want average 20 with peak 30", points)
	}
}

// Upgrading from v5 renames hosts to agents. The upgrade must not replace what
// the agent already recorded, drop peaks, or leave the point stored twice.
func TestUpgradeKeepsAgentHistoryWhenHostHistoryOverlaps(t *testing.T) {
	cfg := DefaultConfig(t.TempDir())
	store := openGapStore(t, cfg)
	at := time.Now().UTC().Add(-2 * 24 * time.Hour).Truncate(time.Hour)
	if _, err := store.db.Exec(`INSERT INTO metrics
		(resource_type, resource_id, metric_type, value, min_value, max_value, timestamp, tier) VALUES
		('agent', 'h1', 'cpu', 20, 15, 25, ?1, 'hourly'),
		('host',  'h1', 'cpu', 60, 55, 65, ?1, 'hourly'),
		('host',  'h1', 'cpu', 40, 5, 95, ?2, 'hourly')`, at.Unix(), at.Add(-time.Hour).Unix()); err != nil {
		t.Fatal(err)
	}
	closeGapStore(t, store)

	reopened := openGapStore(t, cfg)
	points, err := reopened.Query("agent", "h1", "cpu", at.Add(-3*24*time.Hour), time.Now(), 0)
	if err != nil {
		t.Fatal(err)
	}
	if len(points) != 2 {
		t.Fatalf("points after upgrade = %+v, want 2", points)
	}
	if p := points[0]; p.Value != 40 || p.Min != 5 || p.Max != 95 {
		t.Errorf("moved host point = %+v, want 40 (5 to 95)", p)
	}
	if p := points[1]; p.Value != 20 || p.Min != 15 || p.Max != 25 {
		t.Errorf("agent's own point = %+v, want 20 (15 to 25)", p)
	}
}

// One impossible reading must not reach a chart: averaging it overflows and
// the whole chart response then fails to encode.
func TestImpossibleReadingsAreNotStored(t *testing.T) {
	store := openGapStore(t, DefaultConfig(t.TempDir()))
	now := time.Now().Truncate(time.Second)
	for i, value := range []float64{math.NaN(), math.Inf(1), math.Inf(-1), math.MaxFloat64, -math.MaxFloat64, 12.5} {
		store.Write("vm", "vm-1", "cpu", value, now.Add(time.Duration(i-10)*time.Second))
	}
	store.Flush()
	points := gapQuery(t, store, "vm-1", now.Add(-time.Minute), now)
	if len(points) != 1 || points[0].Value != 12.5 {
		t.Fatalf("stored points = %+v, want only 12.5", points)
	}
}

// A power cut can leave an empty database file, which must not disable history
// for good. A damaged one is left alone, because it may be recoverable.
func TestEmptyAndDamagedDatabaseFiles(t *testing.T) {
	cfg := DefaultConfig(t.TempDir())
	if err := os.WriteFile(cfg.DBPath, nil, 0o600); err != nil {
		t.Fatal(err)
	}
	store := openGapStore(t, cfg)
	now := time.Now()
	store.WriteBatchSync([]WriteMetric{gapSample("vm-1", TierRaw, now, 5)})
	if points := gapQuery(t, store, "vm-1", now.Add(-time.Minute), now); len(points) != 1 {
		t.Fatalf("history on a recreated database = %+v, want one point", points)
	}

	damaged := DefaultConfig(t.TempDir())
	damaged.DBPath = filepath.Join(filepath.Dir(damaged.DBPath), "damaged.db")
	content := bytes.Repeat([]byte("lost sectors "), 1000)
	if err := os.WriteFile(damaged.DBPath, content, 0o600); err != nil {
		t.Fatal(err)
	}
	if broken, err := NewStore(damaged); err == nil {
		_ = broken.Close()
		t.Fatal("a damaged database opened without an error")
	}
	if left, err := os.ReadFile(damaged.DBPath); err != nil || !bytes.Equal(left, content) {
		t.Fatalf("the damaged database was changed (read error %v)", err)
	}
}
