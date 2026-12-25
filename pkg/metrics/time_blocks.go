package metrics

import (
	"cmp"
	"database/sql"
	"fmt"
	"math"
	"slices"
	"strconv"
	"strings"
	"time"
)

// A resource-major table dirties at least one leaf per active resource on
// every flush. A second (tier, timestamp) tree also repeats each primary key,
// including long container IDs. Group nearby observations together first so
// a flush appends to a small range and retention can use the same tree.
// Blocks are a physical address only. Neither tier nor timestamp is rounded.
var timeBlockColumns = []string{"tier", "time_block", "resource_type", "resource_id", "timestamp", "metric_type"}

// These widths are part of the on-disk format, independent of flush,
// retention and rollup settings. Changing them requires a migration.
func metricBlockSeconds(tier Tier) int64 {
	switch tier {
	case TierMinute:
		return 3600
	case TierHourly:
		return 86400
	case TierDaily:
		return 30 * 86400
	default:
		return 60
	}
}

func metricBlock(tier Tier, ts int64) int64 {
	width := metricBlockSeconds(tier)
	block := ts / width
	if ts%width < 0 {
		block--
	}
	return block
}

// SQLite and Go both truncate integer division toward zero. Use floor
// division so every block also has the same width before the Unix epoch.
// The arguments are internal SQL expressions, never user-supplied values.
func metricBlockSQL(ts, width string) string {
	return fmt.Sprintf("((%[1]s) / %[2]s - ((%[1]s) %% %[2]s < 0))", ts, width)
}

func metricRowBlockSQL(ts, tier string) string {
	width := fmt.Sprintf("(CASE %s WHEN 'minute' THEN %d WHEN 'hourly' THEN %d WHEN 'daily' THEN %d ELSE %d END)",
		tier, metricBlockSeconds(TierMinute), metricBlockSeconds(TierHourly), metricBlockSeconds(TierDaily), metricBlockSeconds(TierRaw))
	return metricBlockSQL(ts, width)
}

// SQLite does not allow a generated column in a primary key. Require the
// derived value, with an out-of-range default for existing eight-column
// writers. The trigger replaces that default in the same statement. An old
// executable creates its legacy unique index before performing UPSERTs.
// With INSERT OR IGNORE, a duplicate can suppress the trigger's UPDATE. In
// that case remove only the still-unassigned row, preserving the original.
const unassignedMetricBlock = "(-9223372036854775808)"

var timeBlockTableColumns = metricValueColumns + `
    time_block INTEGER NOT NULL DEFAULT ` + unassignedMetricBlock + `
        CHECK(time_block = ` + unassignedMetricBlock + ` OR time_block = ` + metricRowBlockSQL("timestamp", "tier") + `),
    PRIMARY KEY(tier, time_block, resource_type, resource_id, timestamp, metric_type)
`

const unassignedMetricPredicate = `tier = NEW.tier AND time_block = ` + unassignedMetricBlock + `
          AND resource_type = NEW.resource_type AND resource_id = NEW.resource_id
          AND timestamp = NEW.timestamp AND metric_type = NEW.metric_type`

var timeBlockSchema = `
    CREATE TRIGGER IF NOT EXISTS assign_metric_block AFTER INSERT ON metrics
    WHEN NEW.time_block = ` + unassignedMetricBlock + `
    BEGIN
        UPDATE metrics SET time_block = ` + metricRowBlockSQL("NEW.timestamp", "NEW.tier") + `
        WHERE ` + unassignedMetricPredicate + `;
        DELETE FROM metrics WHERE ` + unassignedMetricPredicate + `;
    END;
    -- Keep the v5 host migration probe cheap on restart. This partial tree
    -- stays empty because the writer canonicalizes host to agent.
    CREATE INDEX IF NOT EXISTS idx_metrics_legacy_host ON metrics(resource_type) WHERE resource_type = 'host';
`

// Most reads (including alert windows) know every possible block without
// consulting SQLite. A few blocks are named in the statement, rounding their
// number up to a power of two to limit the number of SQL shapes. More are
// counted from the first to the last. The exact timestamp predicates are
// always applied. A zero count uses the sparse lookup below, as does a fleet
// read, where one seek per resource in every empty block would add up.
const (
	maxNamedReadBlocks   = 8
	maxCountedReadBlocks = 128
	countedReadBlocks    = math.MaxUint8
)

type readBlockCounts [4]uint8

func metricReadBlocks(layout metricsLayout, resources int, tiers []Tier, start, end time.Time, exact bool) (counts readBlockCounts) {
	if layout != metricsByTimeBlock || resources != 1 || len(tiers) > len(counts) {
		return counts
	}
	lo, hi := retainedQuerySecondBounds(start, end, exact)
	for i, tier := range tiers {
		reach := tierStartReach(tier, exact)
		if lo < math.MinInt64+reach {
			continue
		}
		n := metricBlock(tier, hi) - metricBlock(tier, lo-reach) + 1
		if n < 1 || n > maxCountedReadBlocks {
			continue
		}
		if n > maxNamedReadBlocks {
			counts[i] = countedReadBlocks
			continue
		}
		counts[i] = 1
		for int64(counts[i]) < n {
			counts[i] *= 2
		}
	}
	return counts
}

func (counts readBlockCounts) bind(params []any, tiers []Tier, start, end int64, exact bool) []any {
	for i, count := range counts {
		if count == 0 {
			continue
		}
		params = append(params, sql.Named("b"+strconv.Itoa(i), metricBlock(tiers[i], start-tierStartReach(tiers[i], exact))))
		if count == countedReadBlocks {
			params = append(params, sql.Named("e"+strconv.Itoa(i), metricBlock(tiers[i], end)))
		}
	}
	return params
}

// named reports whether a tier's blocks fit in the statement itself.
func (counts readBlockCounts) named(i int) bool {
	return i < len(counts) && counts[i] > 0 && counts[i] <= maxNamedReadBlocks
}

func (counts readBlockCounts) scope(alias string, i int) string {
	return namedBlockScope(alias+".", ":b"+strconv.Itoa(i), int(counts[i]))
}

func namedBlockScope(alias, first string, count int) string {
	if count == 1 {
		return " AND " + alias + "time_block = " + first
	}
	slots := make([]string, count)
	for j := range slots {
		slots[j] = first + "+" + strconv.Itoa(j)
	}
	return " AND " + alias + "time_block IN (" + strings.Join(slots, ",") + ")"
}

// A counted list is produced as it is read, so a presence check can stop at
// the first block that holds an observation.
func countedBlocksSQL(first, last string) string {
	return "WITH RECURSIVE counted(b) AS (SELECT " + first + " UNION ALL SELECT b + 1 FROM counted WHERE b < " + last + ") SELECT b FROM counted"
}

// tierBlocks names a tier's block list. Reading it as the outermost table
// visits each block once and collects every requested resource there.
// Resource-first order would walk all of the window's pages again for each
// resource, and a window larger than the page cache would miss every time.
func tierBlocks(tierIndex int) string {
	return "tier_blocks_" + strconv.Itoa(tierIndex)
}

// Skip directly from one populated block to the next in the primary tree.
// Enumerating seconds or blocks arithmetically would turn sparse backfills
// and open-ended windows into unbounded work. DISTINCT walks every sample.
// SQLite builds this IN list once per scope, then seeks a resource and
// timestamp range in each block. No separate directory can become stale.
func metricBlockScope(alias, tierParam, start, end string, tier Tier) string {
	return " AND " + alias + "time_block IN (" + populatedBlocksSQL(tierParam, start, end, tier) + ")"
}

func populatedBlocksSQL(tierParam, start, end string, tier Tier) string {
	width := strconv.FormatInt(metricBlockSeconds(tier), 10)
	return fmt.Sprintf(`
      WITH RECURSIVE blocks(b) AS (
        SELECT MIN(time_block) FROM metrics WHERE tier = %[1]s
          AND time_block BETWEEN %[2]s AND %[3]s
        UNION ALL
        SELECT (SELECT MIN(time_block) FROM metrics WHERE tier = %[1]s
          AND time_block > b AND time_block <= %[3]s)
        FROM blocks WHERE b IS NOT NULL
      ) SELECT b FROM blocks WHERE b IS NOT NULL
    `, tierParam, metricBlockSQL(start, width), metricBlockSQL(end, width))
}

// displayBuckets averages one series' observations for a chart. Fleet rows
// arrive block by block and one tier after another, so a bucket can still
// receive an observation after a later bucket has opened.
type displayBuckets struct {
	metric  string
	buckets []displayBucket
}

type displayBucket struct {
	start int64
	count int
	point MetricPoint
}

func (d *displayBuckets) add(start int64, p MetricPoint) {
	i := len(d.buckets) - 1
	if i < 0 || d.buckets[i].start != start {
		if i < 0 || d.buckets[i].start < start {
			d.buckets = append(d.buckets, displayBucket{start: start, count: 1, point: p})
			return
		}
		found := false
		i, found = slices.BinarySearchFunc(d.buckets, start, func(b displayBucket, at int64) int { return cmp.Compare(b.start, at) })
		if !found {
			d.buckets = slices.Insert(d.buckets, i, displayBucket{start: start, count: 1, point: p})
			return
		}
	}
	bucket := &d.buckets[i]
	bucket.count++
	bucket.point.Value += p.Value
	bucket.point.Min = min(bucket.point.Min, p.Min)
	bucket.point.Max = max(bucket.point.Max, p.Max)
}

// A preferred tier usually contains the entire overlapping bucket in one
// block. Only coarser fallbacks may need several preferred blocks.
func metricOverlapBlockScope(tierParam string, preferred Tier, bucket int64) string {
	width := metricBlockSeconds(preferred)
	start := fmt.Sprintf("(m.timestamp / %d) * %d", bucket, bucket)
	if width%bucket == 0 {
		return " AND h.time_block = " + metricBlockSQL(start, strconv.FormatInt(width, 10))
	}
	return metricBlockScope("h.", tierParam, start, fmt.Sprintf("%s + %d", start, bucket-1), preferred)
}

// The primary tree already contains all values in the source window.
// Reuse the rollup's existing six bindings and bind the two block widths.
const timeBlockRollupSource = `
    INSERT OR IGNORE INTO metrics
        (resource_type, resource_id, metric_type, value, min_value, max_value, timestamp, tier, time_block)
    SELECT resource_type, resource_id, metric_type, AVG(value),
        MIN(COALESCE(min_value, value)), MAX(COALESCE(max_value, value)),
        (timestamp / ?1) * ?2 AS bucket_ts, ?3,
        ((timestamp / ?1) * ?2) / ?8 - (((timestamp / ?1) * ?2) % ?8 < 0) AS dest_block
    FROM metrics
    WHERE tier = ?4 AND time_block BETWEEN (?5 / ?7 - (?5 % ?7 < 0)) AND (?6 / ?7 - (?6 % ?7 < 0))
        AND timestamp >= ?5 AND timestamp < ?6
`
const timeBlockRollupGroup = ` GROUP BY resource_type, resource_id, bucket_ts, metric_type`
const timeBlockRollupSQL = timeBlockRollupSource + timeBlockRollupGroup
