package metrics

import (
	"math/rand"
	"path/filepath"
	"slices"
	"testing"
	"time"
)

// The minute flush inserts in primary-key order so each page is finished
// before the next and is written to the WAL about once per commit. The Go
// comparator must agree with SQLite's BINARY ordering of the clustered key, or
// the batch is only partly ordered and the spill rewrites come back.
func TestWriteBatchInsertsInMetricsPrimaryKeyOrder(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	cfg := DefaultConfig(dir)
	cfg.DBPath = filepath.Join(dir, "metrics-order.db")
	cfg.FlushInterval = time.Hour

	store, err := NewStore(cfg)
	if err != nil {
		t.Fatalf("NewStore returned error: %v", err)
	}
	defer store.Close()

	base := time.Now().UTC().Truncate(time.Minute).Add(-10 * time.Minute)
	resources := []struct{ kind, id string }{
		{"agent", "host-1"},
		{"agent", "Host-1"},
		{"agent", "host-10"},
		{"agent", "host-1/disk"},
		{"agent", "hôst-é"},
		{"dockerContainer", "host-1/abc"},
		{"dockerHost", "host-1"},
		{"vm", "pve:node/100"},
	}
	metricTypes := []string{"netout", "cpu", "memory", "diskread", "Disk"}
	var batch []bufferedMetric
	for i, r := range resources {
		for step := 0; step < 3; step++ {
			// Sub-second offsets share a stored second with the whole second.
			ts := base.Add(time.Duration(step*30+i)*time.Second + time.Duration(step*250)*time.Millisecond)
			for k, m := range metricTypes {
				batch = append(batch, bufferedMetric{
					resourceType: r.kind, resourceID: r.id, metricType: m,
					value: float64(i*100 + step*10 + k), timestamp: ts, tier: TierRaw,
				})
			}
		}
	}
	batch = append(batch, bufferedMetric{resourceType: "agent", resourceID: "host-1", metricType: "cpu", value: 7, timestamp: base, tier: TierMinute})
	rand.New(rand.NewSource(1)).Shuffle(len(batch), func(i, j int) { batch[i], batch[j] = batch[j], batch[i] })

	want := slices.Clone(batch)
	sortMetricBatchByKey(want, metricsByTimeBlock)
	if slices.EqualFunc(want, batch, func(a, b bufferedMetric) bool { return a == b }) {
		t.Fatal("fixture was already in key order; the shuffle proves nothing")
	}

	store.writeBatch(batch)

	rows, err := store.db.Query(`SELECT resource_type, resource_id, tier, timestamp, metric_type, value
		FROM metrics ORDER BY tier, time_block, resource_type, resource_id, timestamp, metric_type`)
	if err != nil {
		t.Fatalf("read back metrics: %v", err)
	}
	defer rows.Close()
	i := 0
	for rows.Next() {
		var kind, id, tier, metric string
		var ts int64
		var value float64
		if err := rows.Scan(&kind, &id, &tier, &ts, &metric, &value); err != nil {
			t.Fatalf("scan: %v", err)
		}
		if i >= len(want) {
			t.Fatalf("SQLite returned more rows than written: extra %s/%s/%s/%d/%s", kind, id, tier, ts, metric)
		}
		w := want[i]
		if kind != w.resourceType || id != w.resourceID || tier != string(w.tier) || ts != w.timestamp.Unix() || metric != w.metricType || value != w.value {
			t.Fatalf("row %d: SQLite key order has %s/%s/%s/%d/%s=%v, sorted batch has %s/%s/%s/%d/%s=%v",
				i, kind, id, tier, ts, metric, value, w.resourceType, w.resourceID, w.tier, w.timestamp.Unix(), w.metricType, w.value)
		}
		i++
	}
	if err := rows.Err(); err != nil {
		t.Fatalf("rows: %v", err)
	}
	if i != len(want) {
		t.Fatalf("SQLite returned %d rows, wrote %d", i, len(want))
	}
}
