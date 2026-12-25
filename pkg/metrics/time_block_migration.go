package metrics

import (
	"context"
	"database/sql"
	"fmt"
	"slices"
)

var timeBlockReplacement = `CREATE TABLE metrics_clustered_upgrade (` + timeBlockTableColumns + `) WITHOUT ROWID`

var timeBlockCopySQL = `
    INSERT INTO metrics_clustered_upgrade
        (resource_type, resource_id, metric_type, value, min_value, max_value, timestamp, tier, time_block)
    SELECT resource_type, resource_id, metric_type, value, min_value, max_value, timestamp, tier,
        ` + metricRowBlockSQL("timestamp", "tier") + ` AS time_block
    FROM metrics
`

// Keep the old table authoritative until the swap. Each source mutation
// mirrors its entire row in the *same* transaction, including deletes from
// retention. Thus a row behind the cursor can still be corrected or removed
// and a late backfill is visible even if it precedes the copied range.
var mirrorMetricInsert = `
    INSERT OR REPLACE INTO metrics_clustered_upgrade
        (resource_type, resource_id, metric_type, value, min_value, max_value, timestamp, tier, time_block)
    VALUES (NEW.resource_type, NEW.resource_id, NEW.metric_type, NEW.value, NEW.min_value, NEW.max_value,
        NEW.timestamp, NEW.tier, ` + metricRowBlockSQL("NEW.timestamp", "NEW.tier") + `);`

var mirrorMetricDelete = `
    DELETE FROM metrics_clustered_upgrade WHERE tier = OLD.tier
        AND time_block = ` + metricRowBlockSQL("OLD.timestamp", "OLD.tier") + `
        AND resource_type = OLD.resource_type AND resource_id = OLD.resource_id
        AND timestamp = OLD.timestamp AND metric_type = OLD.metric_type;`

// These statements also identify resumable upgrades in sqlite_schema.
// Keep them stable across versions. An unrecognized table or trigger must
// never be trusted as a source of observations or dropped as a side effect.
var timeBlockMigrationSchema = []string{
	timeBlockReplacement,
	`CREATE TABLE metrics_block_cursor (
        singleton INTEGER PRIMARY KEY CHECK (singleton = 1),
        resource_type TEXT NOT NULL, resource_id TEXT NOT NULL,
        tier TEXT NOT NULL, timestamp INTEGER NOT NULL, metric_type TEXT NOT NULL
    )`,
	"CREATE TRIGGER metrics_block_insert AFTER INSERT ON metrics BEGIN" + mirrorMetricInsert + " END",
	"CREATE TRIGGER metrics_block_update AFTER UPDATE ON metrics BEGIN" + mirrorMetricDelete + mirrorMetricInsert + " END",
	"CREATE TRIGGER metrics_block_delete AFTER DELETE ON metrics BEGIN" + mirrorMetricDelete + " END",
}

// Walk the resource-first primary key or the legacy rowid table's
// idx_metrics_query_all in order. The tier/time index would scatter reads
// across the source and revisit the same destination pages many times.
// The bounded OFFSET finds the cursor without copying samples into Go.
const (
	timeBlockCopyRows  = 4096
	timeBlockCopyKey   = "resource_type, resource_id, tier, timestamp, metric_type"
	timeBlockCopyOrder = " ORDER BY " + timeBlockCopyKey
	timeBlockCopyAfter = " WHERE (" + timeBlockCopyKey + ") > (?, ?, ?, ?, ?)"
)

func timeBlockMigrationStarted(ctx context.Context, conn *sql.Conn) (bool, error) {
	rows, err := conn.QueryContext(ctx, `SELECT sql FROM sqlite_schema
        WHERE name IN ('metrics_clustered_upgrade','metrics_block_cursor',
            'metrics_block_insert','metrics_block_update','metrics_block_delete')`)
	if err != nil {
		return false, err
	}
	defer rows.Close()
	n := 0
	for rows.Next() {
		var stmt string
		if err := rows.Scan(&stmt); err != nil {
			return false, err
		}
		if !slices.Contains(timeBlockMigrationSchema, stmt) {
			return false, fmt.Errorf("unrecognized metrics upgrade schema")
		}
		n++
	}
	if err := rows.Err(); err != nil {
		return false, err
	}
	if n != 0 && n != len(timeBlockMigrationSchema) {
		return false, fmt.Errorf("incomplete metrics upgrade schema (%d objects)", n)
	}
	return n != 0, nil
}

// The caller owns BEGIN IMMEDIATE. A crash commits either both the rows
// and their cursor or neither. A second Store resumes at the same boundary.
// Reject unrelated tables or a partial set of triggers before touching
// them. Renaming the replacement and dropping the old table (including
// its triggers) happen together in the final transaction.
func (s *Store) copyTimeBlockChunk(ctx context.Context, conn *sql.Conn) (bool, error) {
	started, err := timeBlockMigrationStarted(ctx, conn)
	if err != nil {
		return false, err
	}
	suffix := timeBlockCopyOrder
	var args []any
	if started {
		var rt, id, tier, metric string
		var ts int64
		if err := conn.QueryRowContext(ctx, "SELECT "+timeBlockCopyKey+" FROM metrics_block_cursor WHERE singleton = 1").
			Scan(&rt, &id, &tier, &ts, &metric); err != nil {
			return false, fmt.Errorf("read metrics upgrade cursor: %w", err)
		}
		suffix = timeBlockCopyAfter + timeBlockCopyOrder
		args = []any{rt, id, tier, ts, metric}
	} else {
		if err := s.checkClusteredMigrationSpace(ctx, conn); err != nil {
			return false, err
		}
		for _, stmt := range timeBlockMigrationSchema {
			if _, err := conn.ExecContext(ctx, stmt); err != nil {
				return false, err
			}
		}
		// Build the partial index while empty, avoiding a full scan under
		// the final swap lock.
		if _, err := conn.ExecContext(ctx, `CREATE INDEX idx_metrics_legacy_host ON metrics_clustered_upgrade(resource_type) WHERE resource_type='host'`); err != nil {
			return false, err
		}
		if s.clusteredMigrationHook != nil {
			s.clusteredMigrationHook("before-copy")
		}
	}

	// Rows inserted or changed ahead of the cursor are already mirrored.
	// Ignore only a duplicate identity, never a data or integrity error.
	if _, err := conn.ExecContext(ctx, timeBlockCopySQL+suffix+` LIMIT ?
        ON CONFLICT(tier, time_block, resource_type, resource_id, timestamp, metric_type) DO NOTHING`, append(args, timeBlockCopyRows)...); err != nil {
		return false, err
	}
	cursor, err := conn.ExecContext(ctx, `INSERT OR REPLACE INTO metrics_block_cursor
        SELECT 1, `+timeBlockCopyKey+" FROM metrics"+suffix+" LIMIT 1 OFFSET ?", append(args, timeBlockCopyRows-1)...)
	if err != nil {
		return false, err
	}
	n, err := cursor.RowsAffected()
	if err != nil || n != 0 {
		return false, err
	}
	_, err = conn.ExecContext(ctx, "DROP TABLE metrics_block_cursor")
	return true, err
}
