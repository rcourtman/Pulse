package metrics

import (
	"context"
	"fmt"
	"math"
	"math/rand/v2"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"strings"
	"sync"
	"testing"
	"time"

	pdb "github.com/rcourtman/pulse-go-rewrite/pkg/db"
)

func TestTimeBlockIdentityAndLegacyInserts(t *testing.T) {
	t.Parallel()
	db := newPlanTestDB(t)
	store := &Store{db: pdb.Wrap(db, "metrics-blocks")}
	installRetainedTestLayout(t, store, metricsByTimeBlock)
	for _, tier := range []Tier{TierRaw, TierMinute, TierHourly, TierDaily} {
		width := metricBlockSeconds(tier)
		for _, ts := range []int64{math.MinInt64, -width - 1, -width, -1, 0, width - 1, width, math.MaxInt64} {
			const insert = ` INTO metrics(resource_type,resource_id,metric_type,tier,timestamp,value)
                VALUES ('vm','one','cpu',?,?,?)`
			if _, err := db.Exec("INSERT"+insert, tier, ts, 1); err != nil {
				t.Fatalf("legacy insert %s/%d: %v", tier, ts, err)
			}
			if _, err := db.Exec("INSERT OR IGNORE"+insert, tier, ts, 2); err != nil {
				t.Fatal(err)
			}
			var n, block, value int64
			if err := db.QueryRow("SELECT COUNT(*), time_block, value FROM metrics WHERE tier=? AND timestamp=?", tier, ts).Scan(&n, &block, &value); err != nil {
				t.Fatal(err)
			}
			if n != 1 || value != 1 || block != metricBlock(tier, ts) {
				t.Fatalf("%s/%d count=%d value=%d block=%d, want one original at %d", tier, ts, n, value, block, metricBlock(tier, ts))
			}
			if _, err := db.Exec(`INSERT INTO metrics(resource_type,resource_id,metric_type,tier,timestamp,value,time_block)
                VALUES ('vm','one','cpu',?,?,2,?)`, tier, ts, block+1); err == nil {
				t.Fatalf("incorrect physical key bypassed identity at %s/%d", tier, ts)
			}
		}
	}
}

func TestTimeBlockStreamedFleetSnapshot(t *testing.T) {
	t.Parallel()
	cfg := DefaultConfig(t.TempDir())
	cfg.FlushInterval, cfg.RollupInterval = time.Hour, time.Hour
	store, err := NewStore(cfg)
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()
	if err := store.WaitForMaintenance(30 * time.Second); err != nil {
		t.Fatal(err)
	}
	store.SetMaxOpenConns(2)
	if _, err := store.db.Exec(`INSERT INTO metrics(resource_type,resource_id,metric_type,timestamp,value,min_value,max_value) VALUES
		('vm','a','cpu',10,3,1,NULL), ('vm','a','cpu',20,5,NULL,8), ('vm','a','cpu',65,7,NULL,NULL),
		('vm','b','cpu',10,9,NULL,NULL), ('vm','b','memory',10,11,NULL,13)`); err != nil {
		t.Fatal(err)
	}

	// Rows arrive block by block across the fleet. Every bucket is complete
	// before the first is projected, so a commit at that point changes nothing.
	changed := false
	projection := retainedMetricPoints
	projection.point = func(p MetricPoint) MetricPoint {
		if !changed {
			ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
			defer cancel()
			if _, err := store.db.ExecContext(ctx, "UPDATE metrics SET value=42 WHERE resource_id='b' AND metric_type='cpu'"); err != nil {
				t.Fatal(err)
			}
			changed = true
		}
		return p
	}
	start, end := time.Unix(0, 0), time.Unix(120, 0)
	ids := []string{"a", "missing", "b"}
	got, err := queryBatch(store, "vm", ids, nil, start, end, 60, false, projection)
	if err != nil {
		t.Fatal(err)
	}
	first, second := time.Unix(30, 0), time.Unix(90, 0)
	want := map[string]map[string][]MetricPoint{
		"a": {"cpu": {{Timestamp: first, Value: 4, Min: 1, Max: 8}, {Timestamp: second, Value: 7, Min: 7, Max: 7}}},
		"b": {
			"cpu":    {{Timestamp: first, Value: 9, Min: 9, Max: 9}},
			"memory": {{Timestamp: first, Value: 11, Min: 11, Max: 13}},
		},
	}
	if !changed || !reflect.DeepEqual(got, want) {
		t.Fatalf("streamed snapshot = %v, want %v", got, want)
	}
	values, err := store.QueryMetricValuesBatch("vm", []string{"b", "a"}, []string{"cpu"}, start, end, 60)
	if err != nil {
		t.Fatal(err)
	}
	if len(values["b"]) != 1 || len(values["b"]["cpu"]) != 1 || values["b"]["cpu"][0].Value != 42 ||
		len(values["a"]["cpu"]) != 2 || values["a"]["cpu"][0].Value != 4 {
		t.Fatalf("fresh filtered snapshot = %v", values)
	}

	store.queryMu.Lock()
	defer store.queryMu.Unlock()
	fleets := 0
	for shape, query := range store.readQueryShapes {
		if shape.resources > 1 {
			fleets++
		}
		if strings.Contains(query, "ORDER BY") {
			t.Fatalf("fleet sort can spill chart rows to disk: %s", query)
		}
	}
	if fleets != 2 {
		t.Fatalf("got %d fleet query shapes, want full and value-only", fleets)
	}
}

// A coarser tier is read after the preferred one, so its observations reach
// buckets that are already behind the newest.
func TestDisplayBucketsAcceptLateObservations(t *testing.T) {
	t.Parallel()
	var got displayBuckets
	for _, at := range []int64{60, 60, 180, 0, 120, 60, 180} {
		got.add(at, MetricPoint{Value: float64(at + 1), Min: float64(at), Max: float64(at + 2)})
	}
	want := []displayBucket{
		{start: 0, count: 1, point: MetricPoint{Value: 1, Min: 0, Max: 2}},
		{start: 60, count: 3, point: MetricPoint{Value: 183, Min: 60, Max: 62}},
		{start: 120, count: 1, point: MetricPoint{Value: 121, Min: 120, Max: 122}},
		{start: 180, count: 2, point: MetricPoint{Value: 362, Min: 180, Max: 182}},
	}
	if !reflect.DeepEqual(got.buckets, want) {
		t.Fatalf("buckets = %+v, want %+v", got.buckets, want)
	}
}

// Read a fleet block by block. Resource-first order walks every page in the
// window again for each resource.
func TestTimeBlockFleetReadsEachBlockOnce(t *testing.T) {
	t.Parallel()
	db := newPlanTestDB(t)
	s := &Store{db: pdb.Wrap(db, "fleet-order")}
	installRetainedTestLayout(t, s, metricsByTimeBlock)
	end := time.Unix(2_000_000_040, 0)
	for _, window := range []time.Duration{time.Hour, 24 * time.Hour, 30 * 24 * time.Hour} {
		tiers := s.tierFallbacks(window)
		query, args := s.retainedQuerySQL("vm", []string{"a", "b"}, nil, end.Add(-window), end, 0, tiers, false, false)
		plan := explainQueryPlan(t, db, query, args)
		for i := range tiers {
			list := strings.Index(plan, "SCAN "+tierBlocks(i))
			if list < 0 || !strings.HasPrefix(strings.TrimSpace(strings.SplitN(plan[list:], "\n", 3)[1]), "SCAN r") {
				t.Fatalf("%s: tier %d does not read its blocks outermost: %s", window, i, plan)
			}
		}
		if got := strings.Count(plan, "MATERIALIZE "+tierBlocks(0)); got != 1 {
			t.Fatalf("%s: block list built %d times: %s", window, got, plan)
		}
	}
}

func TestTimeBlockSparseWindowsMatchResourceLayout(t *testing.T) {
	t.Parallel()
	cfg := DefaultConfig(t.TempDir())
	cfg.FlushInterval, cfg.RollupInterval = time.Hour, time.Hour
	store, err := NewStore(cfg)
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()
	if err := store.WaitForMaintenance(30 * time.Second); err != nil {
		t.Fatal(err)
	}
	installRetainedTestLayout(t, store, metricsByResource)
	// Non-contiguous history, a partial first block and two resources with
	// different preferred-tier coverage. Include a negative timestamp so
	// floor division in a block lookup cannot change bucket semantics.
	for _, id := range []string{"a", "b"} {
		for _, ts := range []int64{-3601, -65, -60, -59, -1, 0, 10, 59, 60, 75, 125, 172799, 2_000_000_000} {
			if _, err := store.db.Exec(`INSERT INTO metrics(resource_type,resource_id,metric_type,timestamp,value)
                VALUES ('vm',?,'cpu',?,?)`, id, ts, ts); err != nil {
				t.Fatal(err)
			}
		}
	}
	if _, err := store.db.Exec(`INSERT INTO metrics(resource_type,resource_id,metric_type,tier,timestamp,value,min_value,max_value)
        VALUES ('vm','a','cpu','minute',60,2,0,3),('vm','b','cpu','hourly',0,4,1,5),
               ('vm','a','cpu','daily',86400,8,2,12),('vm','b','cpu','hourly',7200,8,2,12)`); err != nil {
		t.Fatal(err)
	}
	read := func() []any {
		var out []any
		for _, bounds := range [][2]int64{{-3601, 59}, {-80, 180}, {61, 8000}, {0, 172800}, {-3601, 2_000_000_000}} {
			start, end := time.Unix(bounds[0], 0), time.Unix(bounds[1], 0)
			for _, step := range []int64{0, 60, 3600} {
				all, err := store.QueryAllBatch("vm", []string{"b", "a", "missing"}, start, end, step)
				if err != nil {
					t.Fatal(err)
				}
				exact, err := store.QueryExact("vm", "a", "cpu", start, end, step)
				if err != nil {
					t.Fatal(err)
				}
				out = append(out, all, exact)
			}
		}
		return out
	}
	before := read()
	if err := store.migrateClusteredMetrics(context.Background()); err != nil {
		t.Fatal(err)
	}
	for i, got := range read() {
		if !reflect.DeepEqual(got, before[i]) {
			t.Fatalf("result %d changed after migration: got %v, want %v", i, got, before[i])
		}
	}
	if ts, ok := store.nextSourceRollupBucket(TierRaw, 126, 175000, 60); !ok || ts != 172740 {
		t.Fatalf("next nonempty rollup bucket = %d, %t", ts, ok)
	}
	if ts, ok := store.getMaxTimestampForTier(TierRaw); !ok || ts != 2_000_000_000 {
		t.Fatalf("last raw sample = %d, %t", ts, ok)
	}
	// Reproduce another writer that selected the old target before commit.
	store.setMetricsLayout(metricsByResource)
	store.WriteBatchSync([]WriteMetric{{ResourceType: "vm", ResourceID: "a", MetricType: "cpu", Tier: TierMinute, Timestamp: time.Unix(60, 0), Value: 9}})
	var count, value, low, high int
	if err := store.db.QueryRow(`SELECT COUNT(*),value,min_value,max_value FROM metrics
        WHERE tier='minute' AND resource_id='a' AND timestamp=60`).Scan(&count, &value, &low, &high); err != nil || count != 1 || value != 9 || low != 0 || high != 3 {
		t.Fatalf("concurrent upsert: count=%d value=%d bounds=%d..%d err=%v", count, value, low, high, err)
	}
}

func TestTimeBlockCachedWindows(t *testing.T) {
	t.Parallel()
	fixture := func(layout metricsLayout) *Store {
		db := newPlanTestDB(t)
		s := &Store{db: pdb.Wrap(db, "moving-window")}
		installRetainedTestLayout(t, s, layout)
		// Each minute has two edge samples and an overlapping rollup.
		if _, err := db.Exec(`WITH RECURSIVE mins(m) AS (SELECT -70 UNION ALL SELECT m+1 FROM mins WHERE m < 200)
			INSERT INTO metrics(resource_type, resource_id, metric_type, tier, timestamp, value)
			SELECT 'vm','a','cpu','raw',m*60,m*10 FROM mins
			UNION ALL SELECT 'vm','a','cpu','raw',m*60+59,m*10+1 FROM mins
			UNION ALL SELECT 'vm','a','cpu','minute',m*60,m*10+2 FROM mins
			UNION ALL SELECT 'vm','a','cpu','hourly',0,3`); err != nil {
			t.Fatal(err)
		}
		return s
	}
	reference := fixture(metricsByResource)
	blocked := fixture(metricsByTimeBlock)
	for _, tc := range []struct{ spans, seeks int }{{1, 1}, {2, 2}, {3, 4}, {8, 8}, {9, 1}, {64, 1}, {128, 1}, {129, 0}, {4, 4}} {
		// Reuse prepared statements at different first blocks. Rounding
		// the number of seeks must never include the extra minute.
		for _, first := range []int64{-61, 0, 65} {
			start := time.Unix(first*60, 1)
			end := time.Unix((first+int64(tc.spans))*60-1, 0)
			query, _ := blocked.retainedQuerySQL("vm", []string{"a"}, []string{"cpu"}, start, end, 0, []Tier{TierRaw}, false, false)
			if got := strings.Count(query, ":b0"); got != tc.seeks || strings.Contains(query, ":e0") != (tc.spans > 8 && tc.spans <= 128) || (got == 0 && !strings.Contains(query, "WITH RECURSIVE")) {
				t.Fatalf("%d blocks: got %d bound blocks, want %d: %s", tc.spans, got, tc.seeks, query)
			}
			for _, read := range []func(*Store, string, string, string, time.Time, time.Time, int64) ([]MetricPoint, error){(*Store).QueryExact, (*Store).QueryCommitted} {
				want, err := read(reference, "vm", "a", "cpu", start, end, 0)
				if err != nil || len(want) == 0 {
					t.Fatalf("reference window %v to %v: %v, %v", start, end, want, err)
				}
				got, err := read(blocked, "vm", "a", "cpu", start, end, 0)
				if err != nil || !reflect.DeepEqual(got, want) {
					t.Fatalf("window %v to %v: got %v, err %v, want %v", start, end, got, err, want)
				}
			}
		}
	}
}

func TestTimeBlockDailyWindowBounds(t *testing.T) {
	t.Parallel()
	db := newPlanTestDB(t)
	s := &Store{db: pdb.Wrap(db, "moving-daily-window")}
	installRetainedTestLayout(t, s, metricsByTimeBlock)
	day := tierBucketSeconds(TierDaily)
	width := metricBlockSeconds(TierDaily)
	// A daily average can be stored before a chart's start. Exercise
	// both ends of a physical block and a second use of each SQL shape.
	for _, stamp := range []int64{width - day, width, 3*width - day, 3 * width} {
		if _, err := db.Exec(`INSERT INTO metrics(resource_type,resource_id,metric_type,tier,timestamp,value)
			VALUES('node','a','cpu','daily',?,?)`, stamp, stamp); err != nil {
			t.Fatal(err)
		}
	}
	for _, at := range []int64{width, 3 * width} {
		// Windows longer than seven days use daily averages.
		start, end := time.Unix(at-day/2, 0), time.Unix(at+9*day, 0)
		for _, step := range []int64{0, day} {
			chart, err := s.QueryCommitted("node", "a", "cpu", start, end, step)
			if err != nil || len(chart) != 2 || chart[0].Value != float64(at-day) || chart[1].Value != float64(at) {
				t.Fatalf("chart at %d, step %d: %v, %v", at, step, chart, err)
			}
			exact, err := s.QueryExact("node", "a", "cpu", start, end, step)
			if err != nil || len(exact) != 1 || exact[0].Value != float64(at) {
				t.Fatalf("exact at %d, step %d: %v, %v", at, step, exact, err)
			}
		}
	}
}

func TestTimeBlockCrashRecovery(t *testing.T) {
	const env = "PULSE_TEST_BLOCK_DB"
	const ts = 2_000_000_000
	if dir := os.Getenv(env); dir != "" {
		stop := os.Getenv("PULSE_TEST_BLOCK_STAGE")
		metricsClusteredMigrationHook = func(stage string) {
			if stop == "chunk" && stage == "copied-chunk" {
				os.Exit(80)
			}
			if stop == "swap" && stage == "before-commit" {
				os.Exit(81)
			}
		}
		s, err := NewStore(DefaultConfig(dir))
		if err != nil {
			t.Fatal(err)
		}
		if err := s.WaitForMaintenance(30 * time.Second); err != nil {
			t.Fatal(err)
		}
		s.Write("vm", "guest", "cpu", 22, time.Unix(ts+60, 0))
		s.Flush()
		os.Exit(82) // Simulate a crash before Close can checkpoint the WAL.
	}
	t.Parallel()
	dir := t.TempDir()
	cfg := DefaultConfig(dir)
	db, err := pdb.OpenSQLite(cfg.DBPath)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := db.Exec(`CREATE TABLE metrics (`+metricsTableColumns+`) WITHOUT ROWID;
        CREATE INDEX idx_metrics_tier_time ON metrics(tier, timestamp);
        INSERT INTO metrics(resource_type,resource_id,metric_type,value,timestamp)
        VALUES ('vm','guest','cpu',11,2000000000);
        WITH RECURSIVE ids(i) AS (SELECT 1 UNION ALL SELECT i+1 FROM ids WHERE i < ?)
        INSERT INTO metrics(resource_type,resource_id,metric_type,timestamp,value)
        SELECT 'node',printf('%06d',i),'cpu',2000000000,i FROM ids`, timeBlockCopyRows); err != nil {
		t.Fatal(err)
	}
	if err := db.Close(); err != nil {
		t.Fatal(err)
	}
	for i, stage := range []string{"chunk", "swap", "flush"} {
		cmd := exec.Command(os.Args[0], "-test.run=^TestTimeBlockCrashRecovery$")
		cmd.Env = append(os.Environ(), env+"="+dir, "PULSE_TEST_BLOCK_STAGE="+stage)
		output, err := cmd.CombinedOutput()
		if exit, ok := err.(*exec.ExitError); !ok || exit.ExitCode() != 80+i {
			t.Fatalf("%s: %v, output %s", stage, err, output)
		}
		db, err := pdb.OpenSQLite(cfg.DBPath)
		if err != nil {
			t.Fatal(err)
		}
		layout, err := inspectMetricsLayout(context.Background(), db)
		if err != nil || layout != []metricsLayout{metricsByResource, metricsByResource, metricsByTimeBlock}[i] {
			t.Fatalf("%s layout=%d err=%v", stage, layout, err)
		}
		var count int
		if err := db.QueryRow("SELECT COUNT(*) FROM metrics WHERE resource_type='node'").Scan(&count); err != nil || count != timeBlockCopyRows {
			t.Fatalf("%s: lost original data, count=%d err=%v", stage, count, err)
		}
		if stage != "flush" {
			if err := db.QueryRow("SELECT COUNT(*) FROM metrics_clustered_upgrade").Scan(&count); err != nil || count != timeBlockCopyRows {
				t.Fatalf("%s: partial copy count=%d err=%v", stage, count, err)
			}
		}
		if err := db.Close(); err != nil {
			t.Fatal(err)
		}
	}
	s, err := NewStore(cfg)
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	if err := s.WaitForMaintenance(30 * time.Second); err != nil {
		t.Fatal(err)
	}
	assertClusteredStore(t, s)
	if got := issue1124PragmaInt(t, s, "synchronous"); got != 1 {
		t.Fatalf("synchronous=%d, want NORMAL", got)
	}
	points, err := s.Query("vm", "guest", "cpu", time.Unix(ts, 0), time.Unix(ts+60, 0), 0)
	if err != nil || len(points) != 2 || points[0].Value != 11 || points[1].Value != 22 {
		t.Fatalf("recovered points=%v, err=%v", points, err)
	}
}

func TestTimeBlockCheckpointWithReader(t *testing.T) {
	t.Parallel()
	s, err := NewStore(DefaultConfig(t.TempDir()))
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	if err := s.WaitForMaintenance(30 * time.Second); err != nil {
		t.Fatal(err)
	}

	// Every connection can be chosen for the next commit. Check the
	// per-connection settings while holding all four at once.
	const wantFrames = 400
	func() {
		ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
		defer cancel()
		for i := 0; i < 4; i++ {
			conn, err := s.db.DB.Conn(ctx)
			if err != nil {
				t.Fatal(err)
			}
			defer conn.Close()
			for name, want := range map[string]int{"synchronous": 1, "wal_autocheckpoint": wantFrames} {
				var got int
				if err := conn.QueryRowContext(ctx, "PRAGMA "+name).Scan(&got); err != nil || got != want {
					t.Fatalf("connection %d %s = %d, want %d, err=%v", i, name, got, want, err)
				}
			}
		}
	}()

	if _, err := s.db.Exec("PRAGMA wal_checkpoint(TRUNCATE)"); err != nil {
		t.Fatal(err)
	}
	reader, err := s.db.Begin()
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = reader.Rollback() }()
	checkOldView := func() {
		var count int
		if err := reader.QueryRow("SELECT COUNT(*) FROM metrics").Scan(&count); err != nil || count != 0 {
			t.Fatalf("pinned reader count=%d err=%v", count, err)
		}
	}
	checkOldView()

	// Cross the threshold in one transaction without depending on the
	// exact B-tree packing. Even with an old reader the next live commit
	// must be visible to a new reader.
	size := issue1124PragmaInt(t, s, "page_size")
	if _, err := s.db.Exec("INSERT INTO metrics_meta VALUES ('checkpoint_test', zeroblob(?))", wantFrames*size); err != nil {
		t.Fatal(err)
	}
	now := time.Now().UTC().Truncate(time.Second)
	s.Write("vm", "guest", "cpu", 11, now)
	s.Flush()
	checkOldView()
	if points, err := s.QueryCommitted("vm", "guest", "cpu", now.Add(-time.Second), now.Add(time.Second), 0); err != nil || len(points) != 1 || points[0].Value != 11 {
		t.Fatalf("committed points=%v err=%v", points, err)
	}
	if err := reader.Rollback(); err != nil {
		t.Fatal(err)
	}

	// The first commit after release can finish the passive checkpoint.
	// The next can reuse the WAL. Counting only the remaining frames
	// distinguishes an actual automatic checkpoint from a configured one.
	for i := 1; i <= 2; i++ {
		s.Write("vm", "guest", "cpu", 11+float64(i), now.Add(time.Duration(i)*time.Second))
		s.Flush()
	}
	var busy, frames, copied int
	if err := s.db.QueryRow("PRAGMA wal_checkpoint(PASSIVE)").Scan(&busy, &frames, &copied); err != nil || busy != 0 || frames <= 0 || frames >= wantFrames || frames != copied {
		t.Fatalf("checkpoint after reader release: busy=%d frames=%d copied=%d err=%v", busy, frames, copied, err)
	}
}

func TestTimeBlockWALFrames(t *testing.T) {
	t.Parallel()
	frames := func(layout metricsLayout) int64 {
		dir := t.TempDir()
		cfg := DefaultConfig(dir)
		cfg.DBPath = filepath.Join(dir, "metrics.db")
		cfg.FlushInterval, cfg.RollupInterval = time.Hour, time.Hour
		s, err := NewStore(cfg)
		if err != nil {
			t.Fatal(err)
		}
		defer s.Close()
		if err := s.WaitForMaintenance(30 * time.Second); err != nil {
			t.Fatal(err)
		}
		if layout == metricsByResource {
			installRetainedTestLayout(t, s, layout)
		}
		// Measure all frames on both layouts. An automatic checkpoint
		// would let SQLite recycle earlier frames before the final count.
		issue1124ConfigureConnections(t, s, 1, 0)
		if _, err := s.db.Exec("PRAGMA wal_checkpoint(TRUNCATE)"); err != nil {
			t.Fatal(err)
		}
		const resources = 32
		const minutes = 12
		for minute := 0; minute < minutes; minute++ {
			var batch []WriteMetric
			for i := 0; i < resources; i++ {
				id := fmt.Sprintf("docker-host-%02d/%064x", i%6, i)
				for _, metric := range []string{"cpu", "memory", "netin", "netout"} {
					for _, offset := range []int{0, 30} {
						batch = append(batch, WriteMetric{ResourceType: "dockercontainer", ResourceID: id, MetricType: metric, Value: float64(i), Timestamp: time.Unix(2_000_000_040+int64(minute*60+offset), 0), Tier: TierRaw})
					}
				}
			}
			s.WriteBatchSync(batch)
		}
		var rows int
		if err := s.db.QueryRow("SELECT COUNT(*) FROM metrics").Scan(&rows); err != nil || rows != minutes*resources*8 {
			t.Fatalf("persisted %d, err=%v", rows, err)
		}
		var busy, total, written int64
		if err := s.db.QueryRow("PRAGMA wal_checkpoint(PASSIVE)").Scan(&busy, &total, &written); err != nil || busy != 0 || total <= 0 || total != written {
			t.Fatalf("checkpoint %d/%d/%d, err=%v", busy, total, written, err)
		}
		return total
	}
	before, after := frames(metricsByResource), frames(metricsByTimeBlock)
	t.Logf("WAL frames for identical minute batches: %d -> %d", before, after)
	if after*2 > before {
		t.Fatalf("expected to halve WAL frames, got %d vs %d", after, before)
	}
}

func TestTimeBlockResumeMirrorsWritesAndDeletes(t *testing.T) {
	for _, layout := range []metricsLayout{metricsByResource, metricsRowID} {
		t.Run(fmt.Sprintf("layout_%d", layout), func(t *testing.T) {
			t.Parallel()
			checkTimeBlockResume(t, layout)
		})
	}
}

func checkTimeBlockResume(t *testing.T, layout metricsLayout) {
	t.Helper()
	cfg := DefaultConfig(t.TempDir())
	cfg.FlushInterval, cfg.RollupInterval = time.Hour, time.Hour
	s, err := NewStore(cfg)
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	if err := s.WaitForMaintenance(30 * time.Second); err != nil {
		t.Fatal(err)
	}
	lookup := "SEARCH metrics USING PRIMARY KEY"
	if layout == metricsRowID {
		issue1124InstallRowidSchema(t, s)
		lookup = "SEARCH metrics USING INDEX idx_metrics_query_all"
	} else {
		installRetainedTestLayout(t, s, layout)
	}
	// The first two chunk boundaries are inside a single timestamp.
	const n = 2*timeBlockCopyRows + 3
	if _, err := s.db.Exec(`WITH RECURSIVE ids(i) AS (SELECT 1 UNION ALL SELECT i+1 FROM ids WHERE i < ?)
        INSERT INTO metrics(resource_type,resource_id,metric_type,timestamp,value,min_value)
        SELECT 'vm',printf('%06d',i),'cpu',2000000000,i,0 FROM ids`, n); err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	s.clusteredMigrationHook = func(stage string) {
		if stage == "copied-chunk" {
			cancel()
		}
	}
	if err := s.migrateClusteredMetrics(ctx); err == nil {
		t.Fatal("interrupted copy succeeded")
	}
	var copied int
	if err := s.db.QueryRow("SELECT COUNT(*) FROM metrics_clustered_upgrade").Scan(&copied); err != nil || copied != timeBlockCopyRows {
		t.Fatalf("copied=%d err=%v", copied, err)
	}

	// A cursor must seek forward, including in a populated source. Scanning
	// the copied prefix on every chunk makes the last writer locks unbounded.
	plan := explainQueryPlan(t, s.db.DB, timeBlockCopySQL+timeBlockCopyAfter+timeBlockCopyOrder+" LIMIT ?",
		[]any{"vm", "000001", "raw", 2_000_000_000, "cpu", timeBlockCopyRows})
	if !strings.Contains(plan, lookup) || strings.Contains(plan, "TEMP B-TREE") {
		t.Fatalf("migration must seek the source identity index: %s", plan)
	}

	// While paused, the committed old table still handles reads and
	// writes on both sides of the cursor, including a late backfill.
	ts := time.Unix(2_000_000_000, 0)
	var batch []WriteMetric
	for _, id := range []string{"000001", fmt.Sprintf("%06d", n), "000000"} {
		sample := ts
		if id == "000000" {
			sample = ts.Add(-time.Hour)
		}
		batch = append(batch, WriteMetric{ResourceType: "vm", ResourceID: id, MetricType: "cpu", Timestamp: sample, Value: 42, Tier: TierRaw})
	}
	s.WriteBatchSync(batch)
	if _, err := s.db.Exec(`DELETE FROM metrics WHERE resource_id IN ('000002',printf('%06d',?));
        UPDATE metrics SET resource_id='moved',max_value=12 WHERE resource_id='000003'`, n-1); err != nil {
		t.Fatal(err)
	}
	view := func(store *Store) []string {
		rows, err := store.db.Query(`SELECT resource_id, timestamp, quote(value),quote(min_value),quote(max_value)
            FROM metrics ORDER BY resource_id`)
		if err != nil {
			t.Fatal(err)
		}
		defer rows.Close()
		var out []string
		for rows.Next() {
			var id, val, low, high string
			var sec int64
			if err := rows.Scan(&id, &sec, &val, &low, &high); err != nil {
				t.Fatal(err)
			}
			out = append(out, fmt.Sprintf("%s/%d/%s/%s/%s", id, sec, val, low, high))
		}
		if err := rows.Err(); err != nil {
			t.Fatal(err)
		}
		return out
	}
	before := view(s)
	if len(before) != n-1 {
		t.Fatalf("before=%d", len(before))
	}
	if err := s.Close(); err != nil {
		t.Fatal(err)
	}
	reopened, err := NewStore(cfg)
	if err != nil {
		t.Fatal(err)
	}
	defer reopened.Close()
	if err := reopened.WaitForMaintenance(30 * time.Second); err != nil {
		t.Fatal(err)
	}
	assertClusteredStore(t, reopened)
	if after := view(reopened); !reflect.DeepEqual(before, after) {
		t.Fatalf("observations changed across resume: %d before, %d after", len(before), len(after))
	}
	var leftovers int
	if err := reopened.db.QueryRow(`SELECT COUNT(*) FROM sqlite_schema WHERE name LIKE 'metrics_block_%' OR name='metrics_clustered_upgrade'`).Scan(&leftovers); err != nil || leftovers != 0 {
		t.Fatalf("migration left %d objects, error %v", leftovers, err)
	}
}

// Charts must not depend on the physical layout, whichever tiers overlap,
// however the block lists are chosen and whether SQLite or Go averages them.
func TestTimeBlockChartsMatchResourceLayout(t *testing.T) {
	t.Parallel()
	const base = int64(1_999_987_200)
	rng := rand.New(rand.NewPCG(7, 11))
	names := []string{"cpu", "memory", "custom-metric"}
	ids := []string{"b", "a", "missing", "c"}
	var stores []*Store
	for _, layout := range []metricsLayout{metricsByResource, metricsByTimeBlock} {
		db := newPlanTestDB(t)
		s := &Store{db: pdb.Wrap(db, "chart-layouts")}
		installRetainedTestLayout(t, s, layout)
		stores = append(stores, s)
	}
	type seedRow struct {
		id    string
		name  string
		tier  string
		ts    int64
		value int
	}
	rows := make([]seedRow, 0, 14000)
	for _, id := range []string{"a", "b", "c", "other"} {
		for _, name := range names {
			for tier, every := range map[Tier]int64{TierRaw: 10, TierMinute: 60, TierHourly: 3600, TierDaily: 86400} {
				for i := int64(0); i < 400; i++ {
					// Leave gaps so coarser tiers have to fill them. Whole
					// values keep averages exact in any summing order.
					if rng.IntN(3) == 0 {
						continue
					}
					rows = append(rows, seedRow{
						id:    id,
						name:  name,
						tier:  string(tier),
						ts:    base - i*every,
						value: rng.IntN(1000),
					})
				}
			}
		}
	}
	type querySpec struct {
		start       time.Time
		end         time.Time
		step        int64
		filter      []string
		fleet       []string
		downsampled bool
	}
	specs := make([]querySpec, 120)
	for i := range specs {
		window := []int64{300, 3600, 7200, 5 * 3600, 86400, 6 * 86400, 30 * 86400}[i%7]
		end := time.Unix(base-rng.Int64N(3600), 0)
		start := end.Add(-time.Duration(window-rng.Int64N(120)) * time.Second)
		step := []int64{0, 60, 300, 7200}[rng.IntN(4)]
		filter := [][]string{nil, {"cpu"}, {"memory", "custom-metric"}}[rng.IntN(3)]
		fleet := ids[:1+rng.IntN(len(ids))]
		specs[i] = querySpec{
			start:       start,
			end:         end,
			step:        step,
			filter:      filter,
			fleet:       fleet,
			downsampled: i%2 == 0,
		}
	}
	var charts, values [2][120]any
	var layoutErrs [2]error
	var wg sync.WaitGroup
	for n, s := range stores {
		wg.Add(1)
		go func(n int, s *Store) {
			defer wg.Done()
			tx, err := s.db.DB.Begin()
			if err != nil {
				layoutErrs[n] = err
				return
			}
			stmt, err := tx.Prepare(`INSERT INTO metrics(resource_type,resource_id,metric_type,tier,timestamp,value,min_value,max_value) VALUES('vm',?,?,?,?,?,?,NULL)`)
			if err != nil {
				_ = tx.Rollback()
				layoutErrs[n] = err
				return
			}
			for _, r := range rows {
				if _, err := stmt.Exec(r.id, r.name, r.tier, r.ts, r.value, r.value-3); err != nil {
					_ = stmt.Close()
					_ = tx.Rollback()
					layoutErrs[n] = err
					return
				}
			}
			if err := stmt.Close(); err != nil {
				_ = tx.Rollback()
				layoutErrs[n] = err
				return
			}
			if err := tx.Commit(); err != nil {
				layoutErrs[n] = err
				return
			}
			for i, spec := range specs {
				if charts[n][i], err = queryBatch(s, "vm", spec.fleet, spec.filter, spec.start, spec.end, spec.step, spec.downsampled, retainedMetricPoints); err != nil {
					layoutErrs[n] = err
					return
				}
				if values[n][i], err = s.QueryMetricValuesBatch("vm", spec.fleet, spec.filter, spec.start, spec.end, spec.step); err != nil {
					layoutErrs[n] = err
					return
				}
			}
		}(n, s)
	}
	wg.Wait()
	for n, err := range layoutErrs {
		if err != nil {
			t.Fatalf("layout %d: %v", n, err)
		}
	}
	for i, spec := range specs {
		if !reflect.DeepEqual(charts[0][i], charts[1][i]) || !reflect.DeepEqual(values[0][i], values[1][i]) {
			t.Fatalf("%v to %v, step %d, %v %v: layouts disagree", spec.start, spec.end, spec.step, spec.fleet, spec.filter)
		}
	}
}
