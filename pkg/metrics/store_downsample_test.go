package metrics

import (
	"math"
	"testing"
	"time"
)

func recentBucketOffsetTime(stepSecs, offsetSecs int64) time.Time {
	if stepSecs <= 0 {
		return time.Now().UTC().Truncate(time.Second)
	}
	if offsetSecs < 0 {
		offsetSecs = 0
	}
	if offsetSecs >= stepSecs {
		offsetSecs = stepSecs - 1
	}

	now := time.Now().UTC()
	bucketStart := (now.Unix() / stepSecs) * stepSecs
	ts := time.Unix(bucketStart+offsetSecs, 0).UTC()
	if ts.After(now) {
		ts = ts.Add(-time.Duration(stepSecs) * time.Second)
	}
	return ts
}

func TestStoreQueryAllDownsampling(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	store, err := NewStore(DefaultConfig(dir))
	if err != nil {
		t.Fatalf("NewStore returned error: %v", err)
	}
	defer store.Close()

	start := recentBucketOffsetTime(300, 100)
	batch := make([]bufferedMetric, 0, 20)
	for i := 0; i < 10; i++ {
		ts := start.Add(time.Duration(i) * time.Minute)
		batch = append(batch,
			bufferedMetric{resourceType: "vm", resourceID: "v1", metricType: "cpu", value: float64(i), timestamp: ts, tier: TierRaw},
			bufferedMetric{resourceType: "vm", resourceID: "v1", metricType: "mem", value: float64(100 + i), timestamp: ts, tier: TierRaw},
		)
	}
	store.writeBatch(batch)

	result, err := store.QueryAll("vm", "v1", start.Add(-time.Hour), start.Add(time.Hour), 300)
	if err != nil {
		t.Fatalf("QueryAll downsampled failed: %v", err)
	}

	cpu := result["cpu"]
	mem := result["mem"]
	if len(cpu) != 3 || len(mem) != 3 {
		t.Fatalf("expected 3 bucketed points per metric, got cpu=%d mem=%d", len(cpu), len(mem))
	}

	assertPoint := func(point MetricPoint, ts int64, value, min, max float64) {
		t.Helper()
		if point.Timestamp.Unix() != ts {
			t.Fatalf("expected bucket timestamp %d, got %d", ts, point.Timestamp.Unix())
		}
		if math.Abs(point.Value-value) > 0.0001 {
			t.Fatalf("expected value %v, got %v", value, point.Value)
		}
		if math.Abs(point.Min-min) > 0.0001 {
			t.Fatalf("expected min %v, got %v", min, point.Min)
		}
		if math.Abs(point.Max-max) > 0.0001 {
			t.Fatalf("expected max %v, got %v", max, point.Max)
		}
	}

	bucketCenter := func(ts time.Time, step int64) int64 {
		return ((ts.Unix() / step) * step) + (step / 2)
	}

	assertPoint(cpu[0], bucketCenter(start, 300), 1.5, 0, 3)
	assertPoint(cpu[1], bucketCenter(start.Add(5*time.Minute), 300), 6, 4, 8)
	assertPoint(cpu[2], bucketCenter(start.Add(9*time.Minute), 300), 9, 9, 9)

	assertPoint(mem[0], bucketCenter(start, 300), 101.5, 100, 103)
	assertPoint(mem[1], bucketCenter(start.Add(5*time.Minute), 300), 106, 104, 108)
	assertPoint(mem[2], bucketCenter(start.Add(9*time.Minute), 300), 109, 109, 109)
}

func TestStoreTierFallbacks(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	store, err := NewStore(DefaultConfig(dir))
	if err != nil {
		t.Fatalf("NewStore returned error: %v", err)
	}
	defer store.Close()

	tests := []struct {
		name     string
		duration time.Duration
		expected []Tier
	}{
		{"raw", 30 * time.Minute, []Tier{TierRaw, TierMinute, TierHourly}},
		{"minute", 3 * time.Hour, []Tier{TierMinute, TierRaw, TierHourly}},
		{"hourly", 2 * 24 * time.Hour, []Tier{TierHourly, TierMinute, TierRaw}},
		{"daily", 30 * 24 * time.Hour, []Tier{TierDaily, TierHourly, TierMinute, TierRaw}},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			got := store.tierFallbacks(tc.duration)
			if len(got) != len(tc.expected) {
				t.Fatalf("expected %d tiers, got %d (%v)", len(tc.expected), len(got), got)
			}
			for i := range got {
				if got[i] != tc.expected[i] {
					t.Fatalf("expected %v, got %v", tc.expected, got)
				}
			}
		})
	}
}

func TestStoreMetadataHelpers(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	store, err := NewStore(DefaultConfig(dir))
	if err != nil {
		t.Fatalf("NewStore returned error: %v", err)
	}
	defer store.Close()

	if value, ok := store.getMetaInt("missing"); ok {
		t.Fatalf("expected missing meta to return ok=false, got %d", value)
	}

	if ts, ok := store.getMaxTimestampForTier(TierRaw); ok || ts != 0 {
		t.Fatalf("expected no max timestamp, got %d (ok=%t)", ts, ok)
	}

	base := time.Now().UTC().Truncate(time.Second)
	firstTs := base.Add(-2 * time.Second).Unix()
	secondTs := base.Add(-1 * time.Second).Unix()

	_, err = store.db.Exec(
		`INSERT INTO metrics (resource_type, resource_id, metric_type, value, timestamp, tier) VALUES
		('vm','vm-1','cpu',1.0,?, 'raw'),
		('vm','vm-1','cpu',2.0,?, 'raw')`,
		firstTs, secondTs,
	)
	if err != nil {
		t.Fatalf("insert metrics returned error: %v", err)
	}

	if ts, ok := store.getMaxTimestampForTier(TierRaw); !ok || ts != secondTs {
		t.Fatalf("expected max timestamp %d, got %d (ok=%t)", secondTs, ts, ok)
	}
}

func TestStoreQueryDownsamplingStats(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	store, err := NewStore(DefaultConfig(dir))
	if err != nil {
		t.Fatalf("NewStore returned error: %v", err)
	}
	defer store.Close()

	start := time.Now().UTC().Truncate(time.Minute)
	store.writeBatch([]bufferedMetric{
		{resourceType: "vm", resourceID: "v2", metricType: "cpu", value: 10, timestamp: start, tier: TierRaw},
		{resourceType: "vm", resourceID: "v2", metricType: "cpu", value: 30, timestamp: start.Add(20 * time.Second), tier: TierRaw},
		{resourceType: "vm", resourceID: "v2", metricType: "cpu", value: 20, timestamp: start.Add(50 * time.Second), tier: TierRaw},
	})

	points, err := store.Query("vm", "v2", "cpu", start.Add(-time.Minute), start.Add(time.Minute), 120)
	if err != nil {
		t.Fatalf("Query downsampled failed: %v", err)
	}
	if len(points) != 1 {
		t.Fatalf("expected 1 bucketed point, got %d", len(points))
	}

	point := points[0]
	expectedBucket := time.Unix(((start.Unix()/120)*120)+(120/2), 0)
	if point.Timestamp.Unix() != expectedBucket.Unix() {
		t.Fatalf("expected bucket timestamp %d, got %d", expectedBucket.Unix(), point.Timestamp.Unix())
	}
	if point.Value != 20 || point.Min != 10 || point.Max != 30 {
		t.Fatalf("unexpected stats: value=%v min=%v max=%v", point.Value, point.Min, point.Max)
	}
}

func TestStoreFlushLockedDropsWhenChannelFull(t *testing.T) {
	t.Parallel()
	store := &Store{
		config:  StoreConfig{WriteBufferSize: 1},
		buffer:  []bufferedMetric{{resourceType: "vm", resourceID: "v3", metricType: "cpu", value: 1, timestamp: time.Now(), tier: TierRaw}},
		writeCh: make(chan writeRequest),
	}

	store.bufferMu.Lock()
	store.enqueueWrite(writeRequest{metrics: store.detachBufferLocked()})
	store.bufferMu.Unlock()

	if len(store.buffer) != 0 {
		t.Fatalf("expected buffer to be cleared, got %d", len(store.buffer))
	}
	if len(store.writeCh) != 0 {
		t.Fatalf("expected write channel to remain empty, got %d", len(store.writeCh))
	}
}
