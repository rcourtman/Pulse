package metrics

import (
	"path/filepath"
	"testing"
	"time"
)

// A ten-day chart must include the day it starts in and show each daily
// average within the day it covers, whichever reader serves it.
func TestDailyAveragesCoverTheDayAWindowStartsIn(t *testing.T) {
	store, err := NewStore(DefaultConfig(filepath.Join(t.TempDir(), "daily")))
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()

	firstDay := time.Now().UTC().Truncate(24*time.Hour).AddDate(0, 0, -9)
	insert := func(id string, tier Tier, ts time.Time, value float64) {
		t.Helper()
		if _, err := store.db.Exec(`INSERT INTO metrics
			(resource_type, resource_id, metric_type, tier, timestamp, value, min_value, max_value)
			VALUES ('node', ?, 'cpu', ?, ?, ?, ?, ?)`, id, string(tier), ts.Unix(), value, value, value); err != nil {
			t.Fatal(err)
		}
	}
	for _, id := range []string{"n1", "n2"} {
		for day := -1; day < 9; day++ {
			insert(id, TierDaily, firstDay.AddDate(0, 0, day), float64(50+day))
		}
		insert(id, TierHourly, firstDay.AddDate(0, 0, 9).Add(2*time.Hour), 70)
	}

	for _, startHour := range []int{0, 10, 23} {
		start := firstDay.Add(time.Duration(startHour) * time.Hour)
		end := start.Add(10 * 24 * time.Hour)
		wantFirst := firstDay.Add(12 * time.Hour)
		if wantFirst.Before(start) {
			wantFirst = start
		}
		check := func(reader string, times []time.Time, values []float64) {
			t.Helper()
			if len(times) != 10 {
				t.Fatalf("%s from %02d:00: %d points, want 10: %v", reader, startHour, len(times), times)
			}
			if !times[0].Equal(wantFirst) || values[0] != 50 {
				t.Errorf("%s from %02d:00: first point %v=%v, want %v=50", reader, startHour, times[0].UTC(), values[0], wantFirst)
			}
			if want := firstDay.AddDate(0, 0, 1).Add(12 * time.Hour); !times[1].Equal(want) || values[1] != 51 {
				t.Errorf("%s from %02d:00: second point %v=%v, want %v=51", reader, startHour, times[1].UTC(), values[1], want)
			}
			if values[9] != 70 {
				t.Errorf("%s from %02d:00: last value %v, want 70", reader, startHour, values[9])
			}
		}
		split := func(points []MetricPoint) (times []time.Time, values []float64) {
			for _, p := range points {
				times, values = append(times, p.Timestamp), append(values, p.Value)
			}
			return
		}
		one, err := store.QueryAll("node", "n1", start, end, 0)
		if err != nil {
			t.Fatal(err)
		}
		times, values := split(one["cpu"])
		check("single", times, values)
		stepped, err := store.QueryAll("node", "n1", start, end, 86400)
		if err != nil {
			t.Fatal(err)
		}
		if got := len(stepped["cpu"]); got != 10 {
			t.Errorf("stepped from %02d:00: %d points, want 10", startHour, got)
		}
		fleet, err := store.QueryMetricTypesBatch("node", []string{"n1", "n2"}, []string{"cpu"}, start, end, 0)
		if err != nil {
			t.Fatal(err)
		}
		times, values = split(fleet["n2"]["cpu"])
		check("fleet", times, values)
		for _, metrics := range [][]string{nil, {"cpu", "memory"}} {
			packed, err := store.QueryMetricValuesBatch("node", []string{"n1", "n2"}, metrics, start, end, 0)
			if err != nil {
				t.Fatal(err)
			}
			times, values = nil, nil
			for _, p := range packed["n2"]["cpu"] {
				times, values = append(times, p.Timestamp), append(values, p.Value)
			}
			check("packed", times, values)
		}
	}
}
