package store

import (
	"context"
	"database/sql"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/rcourtman/pulse-go-rewrite/internal/recovery"
)

// Recreate the shipped schema without relying on a database from an install.
const legacyPointIndexes = `
    DROP INDEX idx_recovery_points_subject_by_kind;
    DROP INDEX idx_recovery_points_subject_key_by_kind;
    DROP INDEX idx_recovery_points_scope_subject;
    CREATE INDEX idx_recovery_points_subject_completed ON recovery_points(subject_resource_id, completed_at_ms);
    CREATE INDEX idx_recovery_points_subject_key_completed ON recovery_points(subject_key, completed_at_ms);
    CREATE INDEX idx_recovery_points_subject_provider_scope ON recovery_points(subject_key, provider, provider_scope, completed_at_ms);
    CREATE INDEX idx_recovery_points_provider_scope ON recovery_points(provider, provider_scope, completed_at_ms);
`

func TestPointIndexUpgradeAndRestart(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	path := filepath.Join(t.TempDir(), "recovery.db")
	s, err := Open(path)
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	if _, err := s.db.Exec(legacyPointIndexes); err != nil {
		t.Fatal(err)
	}
	// Fixed middle of a UTC day for the activity series. The upper and
	// lower bounds are inclusive. Undated points appear only in the list.
	at := time.Now().UTC().Truncate(24 * time.Hour).Add(12 * time.Hour)
	earlier := at.Add(-time.Second)
	point := func(id, rid string, kind recovery.Kind, ts *time.Time) recovery.RecoveryPoint {
		return recovery.RecoveryPoint{ID: id, SubjectResourceID: rid, Provider: recovery.ProviderKubernetes,
			Kind: kind, Mode: recovery.ModeRemote, Outcome: recovery.OutcomeSuccess, CompletedAt: ts}
	}
	if err := s.UpsertPoints(ctx, []recovery.RecoveryPoint{
		point("a", "first", recovery.KindBackup, &at),
		point("b", "first", recovery.KindSnapshot, &at),
		point("c", "first", "legacy-kind", &at),
		point("d", "first", recovery.KindBackup, nil),
		point("e", "second", recovery.KindBackup, &at),
		point("f", "first", recovery.KindBackup, &earlier),
	}); err != nil {
		t.Fatal(err)
	}
	// Fail after both subject indexes have been created. The next open
	// must see the complete old schema and be able to retry.
	if _, err := s.db.Exec("CREATE TABLE idx_recovery_points_scope_subject(id INTEGER)"); err != nil {
		t.Fatal(err)
	}
	if err := s.Close(); err != nil {
		t.Fatal(err)
	}
	if handle, err := Open(path); err == nil {
		handle.Close()
		t.Fatal("accepted conflicting scope index")
	}
	db, err := sql.Open("sqlite", path)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	checkIndexes := func(db *sql.DB, wantOld, wantNew int) {
		t.Helper()
		var oldCount, newCount int
		err := db.QueryRow(`SELECT
            COUNT(*) FILTER (WHERE name IN ('idx_recovery_points_subject_completed', 'idx_recovery_points_subject_key_completed',
              'idx_recovery_points_subject_provider_scope','idx_recovery_points_provider_scope')),
            COUNT(*) FILTER (WHERE name IN ('idx_recovery_points_subject_by_kind',
              'idx_recovery_points_subject_key_by_kind','idx_recovery_points_scope_subject'))
            FROM sqlite_schema WHERE type='index' AND tbl_name='recovery_points'`).Scan(&oldCount, &newCount)
		if err != nil || oldCount != wantOld || newCount != wantNew {
			t.Fatalf("old indexes %d, new %d, error %v, want %d/%d", oldCount, newCount, err, wantOld, wantNew)
		}
	}
	checkIndexes(db, 4, 0)
	if _, err := db.Exec("DROP TABLE idx_recovery_points_scope_subject"); err != nil {
		t.Fatal(err)
	}
	if err := db.Close(); err != nil {
		t.Fatal(err)
	}

	for i := 0; i < 2; i++ {
		reopened, err := Open(path)
		if err != nil {
			t.Fatal(err)
		}
		defer reopened.Close()
		checkIndexes(reopened.db, 0, 3)
		var level, page, frames int
		for name, dst := range map[string]*int{"synchronous": &level, "page_size": &page, "wal_autocheckpoint": &frames} {
			if err := reopened.db.QueryRow("PRAGMA " + name).Scan(dst); err != nil {
				t.Fatal(err)
			}
		}
		if level != 1 || frames <= 0 || frames > 1000 || (page >= 4096 && frames > 500) {
			t.Fatalf("synchronous=%d page size=%d checkpoint frames=%d", level, page, frames)
		}
		for _, opts := range []recovery.ListPointsOptions{
			{SubjectResourceID: "first", From: &at, To: &at},
			{RollupID: "first", SubjectResourceID: "second", From: &at, To: &at},
		} {
			got, total, err := reopened.ListPoints(ctx, opts)
			if err != nil || total != 4 || len(got) != 4 {
				t.Fatalf("%+v: points=%v total=%d err=%v", opts, got, total, err)
			}
			want := map[string]bool{"a": true, "b": true, "c": true, "d": true}
			for _, p := range got {
				delete(want, p.ID)
			}
			if len(want) != 0 {
				t.Fatalf("missing IDs %v", want)
			}
			series, err := reopened.ListPointsSeries(ctx, opts, 0)
			if err != nil || len(series) != 1 || series[0].Total != 3 {
				t.Fatalf("series=%v err=%v", series, err)
			}
		}
		if err := reopened.Close(); err != nil {
			t.Fatal(err)
		}
	}
}

func TestPointIndexRangePlans(t *testing.T) {
	t.Parallel()
	s, err := Open(filepath.Join(t.TempDir(), "recovery.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	// A fresh database has no planner statistics. Exercise the actual
	// production filters rather than relying on ANALYZE for a skip-scan.
	from, to := time.Unix(10, 0), time.Unix(100, 0)
	for _, tc := range []struct {
		opts          recovery.ListPointsOptions
		index, column string
	}{
		{recovery.ListPointsOptions{SubjectResourceID: "one", From: &from, To: &to}, "idx_recovery_points_subject_by_kind", "subject_resource_id"},
		{recovery.ListPointsOptions{RollupID: "one", From: &from, To: &to}, "idx_recovery_points_subject_key_by_kind", "subject_key"},
	} {
		where, args := appendCommonPointFilters(nil, nil, tc.opts, "completed_at_ms", false)
		plan := explainRecoveryQueryPlan(t, s.db, "SELECT * FROM recovery_points WHERE "+strings.Join(where, " AND "), args...)
		if !containsRecoverySearchWithIndex(plan, tc.index) || !strings.Contains(plan, tc.column+"=? AND completed_at_ms>? AND completed_at_ms<?") {
			t.Fatalf("unbounded subject range: %s", plan)
		}
	}
	plan := explainRecoveryQueryPlan(t, s.db, scopeSubjectsSQL, "pbs", "one")
	if !strings.Contains(plan, "USING COVERING INDEX idx_recovery_points_scope_subject (provider=? AND provider_scope=?") || strings.Contains(plan, "TEMP B-TREE") {
		t.Fatalf("scope query no longer covered: %s", plan)
	}
	plan = explainRecoveryQueryPlan(t, s.db, backfillSubjectKeysSQL, 5000)
	if strings.Count(plan, "idx_recovery_points_subject_key_by_kind") != 2 || !strings.Contains(plan, "MERGE (UNION)") || strings.Contains(plan, "TEMP B-TREE") {
		t.Fatalf("subject backfill must merge both ordered index ranges: %s", plan)
	}
	plan = explainRecoveryQueryPlan(t, s.db, protectionPointGroupSQL(2), "res:a", "res:b")
	if strings.Count(plan, "USING INDEX idx_recovery_points_subject_key_by_kind") != 2 ||
		strings.Count(plan, "subject_key=?") != 2 || !strings.Contains(plan, "MERGE (UNION ALL)") ||
		strings.Contains(plan, "TEMP B-TREE FOR ORDER BY") {
		t.Fatalf("posture refresh must merge two subject seeks without sorting the entire evidence set: %s", plan)
	}
}

func TestPointIndexPostureOrder(t *testing.T) {
	t.Parallel()
	s, err := Open(filepath.Join(t.TempDir(), "recovery.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	// Merge both kinds into one callback per subject. Ties on observation
	// time are resolved by update time and then ID even across partitions.
	if _, err := s.db.Exec(`INSERT INTO recovery_points
		(id, provider, kind, mode, outcome, subject_key, completed_at_ms, started_at_ms, created_at_ms, updated_at_ms)
		VALUES
		('a', 'pve', 'snapshot', 'local', 'success', 'res:a', 50, 30, 1, 65),
		('b', 'pve', 'backup',   'local', 'success', 'res:a', 50, 10, 1, 65),
		('c', 'pve', 'older',    'local', 'success', 'res:a', NULL, 50, 1, 70),
		('d', 'pve', 'backup',   'local', 'success', 'res:a', NULL, NULL, 1, 40),
		('e', 'pve', 'backup',   'local', 'success', 'res:b', 80, 10, 1, 81),
		('f', 'pve', 'snapshot', 'local', 'success', 'res:b', 90, 20, 1, 91),
		('g', 'pve', 'backup',   'local', 'success', 'res:c', 70, 10, 1, 73)`); err != nil {
		t.Fatal(err)
	}
	// The limit applies to distinct keys, even when the first subject
	// appears in both partitions or has more rows than the limit.
	rows, err := s.db.Query(backfillSubjectKeysSQL, 2)
	if err != nil {
		t.Fatal(err)
	}
	var keys []string
	for rows.Next() {
		var key string
		if err := rows.Scan(&key); err != nil {
			rows.Close()
			t.Fatal(err)
		}
		keys = append(keys, key)
	}
	if err := rows.Close(); err != nil {
		t.Fatal(err)
	}
	if err := rows.Err(); err != nil || !slices.Equal(keys, []string{"res:a", "res:b"}) {
		t.Fatalf("backfill keys=%v, err=%v", keys, err)
	}
	var got []string
	err = s.forEachProtectionPointGroup(context.Background(), []string{"res:b", "res:a", "res:b"}, func(key string, points []recovery.RecoveryPoint) error {
		ids := make([]string, len(points))
		for i := range points {
			ids[i] = points[i].ID
		}
		got = append(got, key+"/"+strings.Join(ids, ""))
		return nil
	})
	if err != nil || !slices.Equal(got, []string{"res:a/cbad", "res:b/fe"}) {
		t.Fatalf("groups=%v, err=%v", got, err)
	}
}

func TestPointIndexPostureReferences(t *testing.T) {
	t.Parallel()
	s, err := Open(filepath.Join(t.TempDir(), "recovery.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	// The same subject can have a mix of current and legacy references.
	// A new reference must never retain fields from the previous one.
	if _, err := s.db.Exec(`INSERT INTO recovery_points
		(id, provider, kind, mode, outcome, subject_key, subject_ref_json, created_at_ms, updated_at_ms)
		VALUES
		('a','pve','backup','local','success','res:a','{"id":"vm1","extra":{"node":"n"}}',1,7),
		('b','pve','backup','local','success','res:a','{"id":"vm1","extra":{"node":"n"}}',1,6),
		('c','pve','snapshot','local','success','res:a','{"name":"legacy"}',1,5),
		('d','pve','backup','local','success','res:a',NULL,1,4),
		('e','pve','snapshot','local','success','res:b','{"id":"vm2"}',1,3),
		('f','pve','snapshot','local','success','res:b','{',1,2)`); err != nil {
		t.Fatal(err)
	}
	var got []string
	err = s.forEachProtectionPointGroup(context.Background(), []string{"res:a", "res:b"}, func(key string, points []recovery.RecoveryPoint) error {
		for _, point := range points {
			record := key + "/" + point.ID
			if ref := point.SubjectRef; ref != nil {
				record += "/" + ref.ID + "/" + ref.Name + "/" + ref.Extra["node"]
			}
			got = append(got, record)
		}
		return nil
	})
	want := []string{"res:a/a/vm1//n", "res:a/b/vm1//n", "res:a/c//legacy/", "res:a/d", "res:b/e/vm2//", "res:b/f"}
	if err != nil || !slices.Equal(got, want) {
		t.Fatalf("got %v, err=%v, want %v", got, err, want)
	}
}

func TestPointIndexSnapshotWrites(t *testing.T) {
	t.Parallel()
	// Place each changing snapshot among a deep history for its subject.
	// Count the WAL of the same update on each layout, excluding setup.
	measure := func(legacy bool) int64 {
		t.Helper()
		path := filepath.Join(t.TempDir(), "recovery.db")
		s, err := Open(path)
		if err != nil {
			t.Fatal(err)
		}
		defer s.Close()
		if legacy {
			if _, err := s.db.Exec(legacyPointIndexes); err != nil {
				t.Fatal(err)
			}
		}
		if _, err := s.db.Exec(`WITH RECURSIVE
            subjects(i) AS (VALUES(1) UNION ALL SELECT i+1 FROM subjects WHERE i < 32),
            history(j) AS (VALUES(0) UNION ALL SELECT j+1 FROM history WHERE j < 128)
            INSERT INTO recovery_points (id, provider, provider_scope, kind, mode, outcome,
                subject_key,subject_resource_id, completed_at_ms, created_at_ms, updated_at_ms)
            SELECT printf('%03d-%03d',i,j), 'pve',
                'cluster', CASE j WHEN 0 THEN 'snapshot' ELSE 'backup' END, 'local', 'success',
                printf('res:cluster/node/guest-%03d',i),printf('cluster/node/guest-%03d',i),
                1800000000000-j,1800000000000,1800000000000
            FROM history CROSS JOIN subjects`); err != nil {
			t.Fatal(err)
		}
		if _, err := s.db.Exec("PRAGMA wal_checkpoint(TRUNCATE)"); err != nil {
			t.Fatal(err)
		}
		result, err := s.db.Exec(`UPDATE recovery_points SET completed_at_ms=completed_at_ms+1000,
            updated_at_ms=updated_at_ms+1000, subject_key=subject_key, subject_resource_id=subject_resource_id,
            provider=provider, provider_scope=provider_scope, kind=kind WHERE kind='snapshot'`)
		if err != nil {
			t.Fatal(err)
		}
		if n, err := result.RowsAffected(); err != nil || n != 32 {
			t.Fatalf("updated=%d err=%v", n, err)
		}
		wal, err := os.Stat(path + "-wal")
		if err != nil {
			t.Fatal(err)
		}
		return wal.Size()
	}
	old, current := measure(true), measure(false)
	t.Logf("snapshot update WAL bytes: %d -> %d", old, current)
	if current <= 0 || current*2 > old {
		t.Fatalf("snapshot update WAL bytes %d vs old %d", current, old)
	}
}
