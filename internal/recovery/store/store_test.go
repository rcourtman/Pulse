package store

import (
	"context"
	"database/sql"
	"encoding/json"
	"path/filepath"
	"testing"
	"time"

	"github.com/rcourtman/pulse-go-rewrite/internal/recovery"
	kubernetesmapper "github.com/rcourtman/pulse-go-rewrite/internal/recovery/mapper/kubernetes"
	truenasmapper "github.com/rcourtman/pulse-go-rewrite/internal/recovery/mapper/truenas"
	"github.com/rcourtman/pulse-go-rewrite/internal/truenas"
	"github.com/rcourtman/pulse-go-rewrite/internal/unifiedresources"
	agentsk8s "github.com/rcourtman/pulse-go-rewrite/pkg/agents/kubernetes"
)

func TestNormalizeLimitAndPageUseSharedListBounds(t *testing.T) {
	t.Parallel()

	if got := normalizeLimit(0); got != recovery.DefaultListPageLimit {
		t.Fatalf("normalizeLimit(0) = %d, want shared default %d", got, recovery.DefaultListPageLimit)
	}
	if got := normalizeLimit(-1); got != recovery.DefaultListPageLimit {
		t.Fatalf("normalizeLimit(-1) = %d, want shared default %d", got, recovery.DefaultListPageLimit)
	}
	if got := normalizeLimit(recovery.MaxListPageLimit + 1); got != recovery.MaxListPageLimit {
		t.Fatalf(
			"normalizeLimit(%d) = %d, want shared max %d",
			recovery.MaxListPageLimit+1, got, recovery.MaxListPageLimit,
		)
	}
	if got := normalizeLimit(250); got != 250 {
		t.Fatalf("normalizeLimit(250) = %d, want 250", got)
	}
	if got := normalizePage(0); got != 1 {
		t.Fatalf("normalizePage(0) = %d, want 1", got)
	}
	if got := normalizePage(3); got != 3 {
		t.Fatalf("normalizePage(3) = %d, want 3", got)
	}
}

func TestStore_UndatedTrueNASReplicationRetainsState(t *testing.T) {
	t.Parallel()
	zero := time.Time{}
	for _, date := range []struct {
		name string
		time *time.Time
	}{{"missing", nil}, {"zero", &zero}} {
		t.Run(date.name, func(t *testing.T) {
			ctx := context.Background()
			dbPath := filepath.Join(t.TempDir(), "recovery.db")
			s, err := Open(dbPath)
			if err != nil {
				t.Fatal(err)
			}
			t.Cleanup(func() { _ = s.Close() })
			snapshot := &truenas.FixtureSnapshot{ReplicationTasks: []truenas.ReplicationTask{{
				ID: "7", Name: "offsite", LastRun: date.time, LastState: "FAILED",
				SourceDatasets: []string{"tank/apps"}, TargetDataset: "vault/apps",
			}}}
			mapped := truenasmapper.FromTrueNASSnapshot("nas-a", snapshot)
			// A former ingest erased the state but retained its source evidence.
			legacy := mapped[0]
			legacy.Outcome = recovery.OutcomeUnknown
			if err := s.UpsertPoints(ctx, []recovery.RecoveryPoint{legacy}); err != nil {
				t.Fatal(err)
			}
			other := truenasmapper.FromTrueNASSnapshot("nas-b", snapshot)[0]
			other.Outcome = recovery.OutcomeUnknown
			if err := s.UpsertPoints(ctx, []recovery.RecoveryPoint{other}); err != nil {
				t.Fatal(err)
			}
			for i, state := range []struct {
				native string
				want   recovery.Outcome
			}{{"FAILED", recovery.OutcomeFailed}, {"WARNING", recovery.OutcomeWarning},
				{"RUNNING", recovery.OutcomeRunning}, {"SUCCESS", recovery.OutcomeUnknown}} {
				snapshot.ReplicationTasks[0].LastState = state.native
				snapshot.CollectedAt = time.Date(2026, 10, 1, 12+i, 0, 0, 0, time.UTC)
				if err := s.UpsertPoints(ctx, truenasmapper.FromTrueNASSnapshot("nas-a", snapshot)); err != nil {
					t.Fatal(err)
				}
				if err := s.Close(); err != nil {
					t.Fatal(err)
				}
				s, err = Open(dbPath)
				if err != nil {
					t.Fatal(err)
				}
				points, total, err := s.ListPoints(ctx, recovery.ListPointsOptions{Provider: recovery.ProviderTrueNAS})
				if err != nil || total != 2 || len(points) != 2 {
					t.Fatalf("ListPoints = %d/%d points, %v; want two connection-scoped rows", len(points), total, err)
				}
				byID := map[string]recovery.RecoveryPoint{}
				for _, p := range points {
					byID[p.ID] = p
				}
				p := byID[legacy.ID]
				if p.Outcome != state.want || p.StartedAt != nil || p.CompletedAt != nil {
					t.Fatalf("%s lost state or gained dates after reopen: %+v", state.native, p)
				}
				if p.SubjectRef.ID != "tank/apps" || p.RepositoryRef.ID != "vault/apps" || p.Details["lastState"] != state.native {
					t.Fatalf("task source/target/evidence changed: %+v", p)
				}
				if byID[other.ID].Outcome != recovery.OutcomeUnknown {
					t.Fatal("ingest crossed connection scope")
				}
				filtered, _, err := s.ListPoints(ctx, recovery.ListPointsOptions{Provider: recovery.ProviderTrueNAS, Outcome: state.want})
				if err != nil || len(filtered) == 0 {
					t.Fatalf("outcome filter lost undated %s: %+v, %v", state.want, filtered, err)
				}
			}
		})
	}
}

func TestStore_UpsertAndList(t *testing.T) {
	t.Parallel()

	dir := t.TempDir()
	dbPath := filepath.Join(dir, "recovery.db")

	store, err := Open(dbPath)
	if err != nil {
		t.Fatalf("Open() error = %v", err)
	}
	t.Cleanup(func() { _ = store.Close() })

	now := time.Date(2026, 2, 17, 12, 0, 0, 0, time.UTC)
	size := int64(1234)
	verified := true

	point := recovery.RecoveryPoint{
		ID:          "point-1",
		Provider:    recovery.ProviderKubernetes,
		Kind:        recovery.KindSnapshot,
		Mode:        recovery.ModeSnapshot,
		Outcome:     recovery.OutcomeSuccess,
		StartedAt:   &now,
		CompletedAt: &now,
		SizeBytes:   &size,
		Verified:    &verified,
		SubjectRef: &recovery.ExternalRef{
			Type:      "k8s-pvc",
			Namespace: "default",
			Name:      "data",
			UID:       "pvc-uid",
		},
		Details: map[string]any{"foo": "bar"},
	}

	if err := store.UpsertPoints(context.Background(), []recovery.RecoveryPoint{point}); err != nil {
		t.Fatalf("UpsertPoints() error = %v", err)
	}

	got, total, err := store.ListPoints(context.Background(), recovery.ListPointsOptions{Provider: recovery.ProviderKubernetes, Page: 1, Limit: 50})
	if err != nil {
		t.Fatalf("ListPoints() error = %v", err)
	}
	if total != 1 {
		t.Fatalf("total = %d, want 1", total)
	}
	if len(got) != 1 {
		t.Fatalf("len(points) = %d, want 1", len(got))
	}
	if got[0].ID != "point-1" {
		t.Fatalf("point id = %q, want point-1", got[0].ID)
	}
	if got[0].SubjectRef == nil || got[0].SubjectRef.Type != "k8s-pvc" {
		t.Fatalf("subjectRef = %#v, want k8s-pvc", got[0].SubjectRef)
	}
}

// TestStore_ReconcileInstancePoints pins the deleted-at-source cleanup (#1580):
// points in the reconciled scope that are missing from the enumeration are
// removed, while other instances, other point classes, and other providers
// survive, and an empty enumeration clears the scope entirely.
func TestStore_ReconcileInstancePoints(t *testing.T) {
	t.Parallel()

	dir := t.TempDir()
	dbPath := filepath.Join(dir, "recovery.db")

	store, err := Open(dbPath)
	if err != nil {
		t.Fatalf("Open() error = %v", err)
	}
	t.Cleanup(func() { _ = store.Close() })

	now := time.Date(2026, 7, 1, 12, 0, 0, 0, time.UTC)
	pvePoint := func(id, instance string) recovery.RecoveryPoint {
		return recovery.RecoveryPoint{
			ID:          id,
			Provider:    recovery.ProviderProxmoxPVE,
			Kind:        recovery.KindBackup,
			Mode:        recovery.ModeLocal,
			Outcome:     recovery.OutcomeSuccess,
			StartedAt:   &now,
			CompletedAt: &now,
			Details:     map[string]any{"instance": instance},
		}
	}
	pbsPoint := func(id, instance string) recovery.RecoveryPoint {
		return recovery.RecoveryPoint{
			ID:          id,
			Provider:    recovery.ProviderProxmoxPBS,
			Kind:        recovery.KindBackup,
			Mode:        recovery.ModeRemote,
			Outcome:     recovery.OutcomeSuccess,
			StartedAt:   &now,
			CompletedAt: &now,
			RepositoryRef: &recovery.ExternalRef{
				Type:      "proxmox-pbs-datastore",
				Namespace: instance,
				Name:      "main",
			},
		}
	}

	seed := []recovery.RecoveryPoint{
		pvePoint("pve-backup:pve1-vzdump-100", "pve1"),
		pvePoint("pve-backup:pve1-vzdump-101", "pve1"),
		pvePoint("pve-backup:pve2-vzdump-100", "pve2"),
		pvePoint("pve-snapshot:pve1-snap-100", "pve1"),
		pbsPoint("pbs-backup:pbs-pbs1-main-vm-100-1", "pbs1"),
	}
	if err := store.UpsertPoints(context.Background(), seed); err != nil {
		t.Fatalf("UpsertPoints() error = %v", err)
	}

	// vzdump-101 was deleted at the source; the enumeration keeps only vzdump-100.
	deleted, err := store.ReconcileInstancePoints(
		context.Background(),
		string(recovery.ProviderProxmoxPVE), "pve-backup:", "pve1",
		[]string{"pve-backup:pve1-vzdump-100"},
	)
	if err != nil {
		t.Fatalf("ReconcileInstancePoints() error = %v", err)
	}
	if deleted != 1 {
		t.Fatalf("deleted = %d, want 1", deleted)
	}

	remaining := map[string]bool{}
	rows, err := store.db.Query(`SELECT id FROM recovery_points`)
	if err != nil {
		t.Fatalf("query ids: %v", err)
	}
	defer rows.Close()
	for rows.Next() {
		var id string
		if err := rows.Scan(&id); err != nil {
			t.Fatalf("scan id: %v", err)
		}
		remaining[id] = true
	}
	if err := rows.Err(); err != nil {
		t.Fatalf("rows err: %v", err)
	}

	if remaining["pve-backup:pve1-vzdump-101"] {
		t.Fatal("stale point pve-backup:pve1-vzdump-101 should have been removed")
	}
	for _, want := range []string{
		"pve-backup:pve1-vzdump-100",        // still enumerated
		"pve-backup:pve2-vzdump-100",        // other instance
		"pve-snapshot:pve1-snap-100",        // other point class
		"pbs-backup:pbs-pbs1-main-vm-100-1", // other provider
	} {
		if !remaining[want] {
			t.Fatalf("point %q should have survived reconciliation", want)
		}
	}

	// The source now reports zero backups (user deleted them all): the scope empties.
	deleted, err = store.ReconcileInstancePoints(
		context.Background(),
		string(recovery.ProviderProxmoxPVE), "pve-backup:", "pve1",
		nil,
	)
	if err != nil {
		t.Fatalf("ReconcileInstancePoints(empty) error = %v", err)
	}
	if deleted != 1 {
		t.Fatalf("deleted = %d, want 1 (the last pve1 backup point)", deleted)
	}

	// PBS scope reconciles via repository_ref_json namespace.
	deleted, err = store.ReconcileInstancePoints(
		context.Background(),
		string(recovery.ProviderProxmoxPBS), "pbs-backup:", "pbs1",
		nil,
	)
	if err != nil {
		t.Fatalf("ReconcileInstancePoints(pbs) error = %v", err)
	}
	if deleted != 1 {
		t.Fatalf("pbs deleted = %d, want 1", deleted)
	}
}

func TestStore_ReconcilePVESnapshotPointsRequiresExactReadTarget(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	store, err := Open(filepath.Join(t.TempDir(), "recovery.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = store.Close() })
	now := time.Now().UTC()
	point := func(name, instance, node, kind string, vmid int) recovery.RecoveryPoint {
		return recovery.RecoveryPoint{
			ID: "pve-snapshot:" + name, Provider: recovery.ProviderProxmoxPVE,
			Kind: recovery.KindSnapshot, Mode: recovery.ModeSnapshot, Outcome: recovery.OutcomeSuccess,
			StartedAt: &now, CompletedAt: &now,
			Details: map[string]any{"instance": instance, "node": node, "type": kind, "vmid": vmid},
		}
	}
	stale := point("absent", "east", "node-a", "qemu", 101)
	fresh := point("still-listed", "east", "node-a", "qemu", 101)
	otherProvider := point("different-provider", "east", "node-a", "qemu", 101)
	otherProvider.Provider = recovery.ProviderTrueNAS
	archive := point("archive", "east", "node-a", "qemu", 101)
	archive.ID, archive.Kind, archive.Mode = "pve-backup:archive", recovery.KindBackup, recovery.ModeLocal
	keep := []recovery.RecoveryPoint{
		fresh,
		point("opposite-kind", "east", "node-a", "lxc", 101),
		point("different-vmid", "east", "node-a", "qemu", 102),
		point("different-node", "east", "node-b", "qemu", 101),
		point("different-connection", "west", "node-a", "qemu", 101),
		point("legacy-kind", "east", "node-a", "", 101),
		point("legacy-node", "east", "", "qemu", 101),
		otherProvider,
		archive,
	}
	if err := store.UpsertPoints(ctx, append([]recovery.RecoveryPoint{stale}, keep...)); err != nil {
		t.Fatal(err)
	}
	check := func(targets map[PVESnapshotGuest]struct{}, listed []string, want int64) {
		t.Helper()
		deleted, err := store.ReconcilePVESnapshotPoints(ctx, "east", targets, listed)
		if err != nil || deleted != want {
			t.Fatalf("reconcile deleted %d, want %d: %v", deleted, want, err)
		}
	}
	check(nil, nil, 0)
	targets := map[PVESnapshotGuest]struct{}{{Node: "node-a", Kind: "qemu", VMID: 101}: {}}
	check(targets, []string{fresh.ID}, 1)
	got, _, err := store.ListPoints(ctx, recovery.ListPointsOptions{})
	if err != nil || len(got) != len(keep) {
		t.Fatalf("retained points: got %d, want %d: %v", len(got), len(keep), err)
	}
	retained := make(map[string]bool, len(got))
	for _, p := range got {
		retained[p.ID] = true
	}
	for _, p := range keep {
		if !retained[p.ID] {
			t.Errorf("reconciled untouched point %s", p.ID)
		}
	}
	check(targets, nil, 1) // Explicit empty inventory removes the last exact point.
	check(targets, nil, 0)
}

func TestStore_ListPoints_IgnoresMalformedJSONFields(t *testing.T) {
	t.Parallel()

	dir := t.TempDir()
	dbPath := filepath.Join(dir, "recovery.db")

	store, err := Open(dbPath)
	if err != nil {
		t.Fatalf("Open() error = %v", err)
	}
	t.Cleanup(func() { _ = store.Close() })

	now := time.Date(2026, 2, 18, 12, 0, 0, 0, time.UTC)

	point := recovery.RecoveryPoint{
		ID:          "point-bad-json",
		Provider:    recovery.ProviderKubernetes,
		Kind:        recovery.KindSnapshot,
		Mode:        recovery.ModeSnapshot,
		Outcome:     recovery.OutcomeSuccess,
		StartedAt:   &now,
		CompletedAt: &now,
		SubjectRef: &recovery.ExternalRef{
			Type:      "k8s-pvc",
			Namespace: "default",
			Name:      "data",
		},
		RepositoryRef: &recovery.ExternalRef{
			Type: "velero-backup-storage-location",
			Name: "repo-a",
		},
		Details: map[string]any{"foo": "bar"},
	}

	if err := store.UpsertPoints(context.Background(), []recovery.RecoveryPoint{point}); err != nil {
		t.Fatalf("UpsertPoints() error = %v", err)
	}

	if _, err := store.db.ExecContext(
		context.Background(),
		`UPDATE recovery_points
		 SET subject_ref_json = '{',
		     repository_ref_json = '{',
		     details_json = '{'
		 WHERE id = ?`,
		point.ID,
	); err != nil {
		t.Fatalf("corrupt recovery point json: %v", err)
	}

	got, total, err := store.ListPoints(context.Background(), recovery.ListPointsOptions{Page: 1, Limit: 50})
	if err != nil {
		t.Fatalf("ListPoints() error = %v, want graceful degradation", err)
	}
	if total != 1 || len(got) != 1 {
		t.Fatalf("ListPoints() total=%d len=%d, want 1/1", total, len(got))
	}
	if got[0].SubjectRef != nil {
		t.Fatalf("SubjectRef = %#v, want nil after malformed json fallback", got[0].SubjectRef)
	}
	if got[0].RepositoryRef != nil {
		t.Fatalf("RepositoryRef = %#v, want nil after malformed json fallback", got[0].RepositoryRef)
	}
	if got[0].Details != nil {
		t.Fatalf("Details = %#v, want nil after malformed json fallback", got[0].Details)
	}
	if got[0].Display == nil || got[0].Display.SubjectLabel != "default/data" {
		t.Fatalf("Display = %#v, want preserved normalized subject label", got[0].Display)
	}
	if got[0].Display == nil || got[0].Display.ItemType != "pvc" {
		t.Fatalf("Display = %#v, want preserved normalized item type pvc", got[0].Display)
	}
}

func TestStoreConcurrentFirstMigration(t *testing.T) {
	t.Parallel()
	path := filepath.Join(t.TempDir(), "recovery.db")
	first, err := Open(path)
	if err != nil {
		t.Fatal(err)
	}
	// Simulate an existing WAL database from before scoped PBS observations.
	if _, err := first.db.Exec("ALTER TABLE protection_provider_observations DROP COLUMN unread_scopes_json"); err != nil {
		t.Fatal(err)
	}
	if err := first.Close(); err != nil {
		t.Fatal(err)
	}

	const workers = 8
	start := make(chan struct{})
	done := make(chan error, workers)
	for i := 0; i < workers; i++ {
		go func() {
			<-start
			s, err := Open(path)
			if err == nil {
				_, err = s.db.Exec("SELECT unread_scopes_json FROM protection_provider_observations LIMIT 0")
				if closeErr := s.Close(); err == nil {
					err = closeErr
				}
			}
			done <- err
		}()
	}
	close(start)
	for i := 0; i < workers; i++ {
		if err := <-done; err != nil {
			t.Errorf("concurrent recovery open: %v", err)
		}
	}
}

func TestStoreSchemaFailureRollsBack(t *testing.T) {
	t.Parallel()
	path := filepath.Join(t.TempDir(), "recovery.db")
	db, err := sql.Open("sqlite", path)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	// A conflicting name makes the final index creation fail after migration.
	if _, err := db.Exec("CREATE TABLE idx_recovery_points_item_type_completed (id INTEGER)"); err != nil {
		t.Fatal(err)
	}
	if s, err := Open(path); err == nil {
		s.Close()
		t.Fatal("expected the conflicting index name to prevent initialization")
	}
	var count int
	if err := db.QueryRow("SELECT count(*) FROM sqlite_master WHERE name = 'recovery_points'").Scan(&count); err != nil || count != 0 {
		t.Fatalf("partial schema after failed migration: tables=%d err=%v", count, err)
	}
	if _, err := db.Exec("DROP TABLE idx_recovery_points_item_type_completed"); err != nil {
		t.Fatal(err)
	}
	s, err := Open(path)
	if err != nil {
		t.Fatalf("retry after removing the conflict: %v", err)
	}
	s.Close()
}

func TestStore_OpenMigratesLegacySchemaMissingItemType(t *testing.T) {
	t.Parallel()

	dir := t.TempDir()
	dbPath := filepath.Join(dir, "recovery.db")

	now := time.Date(2026, 2, 24, 12, 0, 0, 0, time.UTC)
	legacyPoint := recovery.RecoveryPoint{
		ID:          "legacy-point-no-item-type",
		Provider:    recovery.ProviderKubernetes,
		Kind:        recovery.KindSnapshot,
		Mode:        recovery.ModeSnapshot,
		Outcome:     recovery.OutcomeSuccess,
		StartedAt:   &now,
		CompletedAt: &now,
		SubjectRef: &recovery.ExternalRef{
			Type:      "k8s-pvc",
			Namespace: "default",
			Name:      "data",
		},
		RepositoryRef: &recovery.ExternalRef{
			Type: "velero-backup-storage-location",
			Name: "repo-a",
		},
		Details: map[string]any{
			"foo": "bar",
		},
	}

	createLegacyRecoveryDBWithoutItemType(t, dbPath, legacyPoint)

	store, err := Open(dbPath)
	if err != nil {
		t.Fatalf("Open() error = %v", err)
	}
	t.Cleanup(func() { _ = store.Close() })

	assertRecoveryColumnExists(t, dbPath, "item_type")

	points, total, err := store.ListPoints(context.Background(), recovery.ListPointsOptions{Page: 1, Limit: 50})
	if err != nil {
		t.Fatalf("ListPoints() error = %v", err)
	}
	if total != 1 || len(points) != 1 {
		t.Fatalf("ListPoints() total=%d len=%d, want 1/1", total, len(points))
	}
	if points[0].Display == nil || points[0].Display.ItemType != "pvc" {
		t.Fatalf("ListPoints() display = %#v, want item type pvc", points[0].Display)
	}

	rollups, rollupTotal, err := store.ListRollups(context.Background(), recovery.ListPointsOptions{Page: 1, Limit: 50})
	if err != nil {
		t.Fatalf("ListRollups() error = %v", err)
	}
	if rollupTotal != 1 || len(rollups) != 1 {
		t.Fatalf("ListRollups() total=%d len=%d, want 1/1", rollupTotal, len(rollups))
	}
	if rollups[0].Display == nil || rollups[0].Display.ItemType != "pvc" {
		t.Fatalf("ListRollups() display = %#v, want item type pvc", rollups[0].Display)
	}
}

func TestStore_OpenBackfillsLegacyNumericPBSSubjectLabels(t *testing.T) {
	t.Parallel()

	dir := t.TempDir()
	dbPath := filepath.Join(dir, "recovery.db")

	store, err := Open(dbPath)
	if err != nil {
		t.Fatalf("Open() error = %v", err)
	}

	now := time.Date(2026, 3, 27, 12, 0, 0, 0, time.UTC)
	point := recovery.RecoveryPoint{
		ID:          "pbs-backup-legacy-140",
		Provider:    recovery.ProviderProxmoxPBS,
		Kind:        recovery.KindBackup,
		Mode:        recovery.ModeRemote,
		Outcome:     recovery.OutcomeSuccess,
		StartedAt:   &now,
		CompletedAt: &now,
		SubjectRef: &recovery.ExternalRef{
			Type:      "proxmox-lxc",
			Namespace: "pbs-docker",
			Name:      "pulse-v4-prod",
			ID:        "140",
		},
		Details: map[string]any{
			"comment":    "pulse-v4-prod, pi, 140",
			"vmid":       "140",
			"backupType": "ct",
		},
	}

	if err := store.UpsertPoints(context.Background(), []recovery.RecoveryPoint{point}); err != nil {
		t.Fatalf("UpsertPoints() error = %v", err)
	}

	if _, err := store.db.ExecContext(
		context.Background(),
		`UPDATE recovery_points
		 SET subject_label = ?, entity_id_label = ?, details_summary = ?
		 WHERE id = ?`,
		"140",
		"140",
		"pulse-v4-prod, pi, 140",
		point.ID,
	); err != nil {
		t.Fatalf("degrade legacy numeric pbs label: %v", err)
	}

	if err := store.Close(); err != nil {
		t.Fatalf("Close() error = %v", err)
	}

	reopened, err := Open(dbPath)
	if err != nil {
		t.Fatalf("reopen Open() error = %v", err)
	}
	t.Cleanup(func() { _ = reopened.Close() })

	points, total, err := reopened.ListPoints(context.Background(), recovery.ListPointsOptions{Page: 1, Limit: 50})
	if err != nil {
		t.Fatalf("ListPoints() error = %v", err)
	}
	if total != 1 || len(points) != 1 {
		t.Fatalf("ListPoints() total=%d len=%d, want 1/1", total, len(points))
	}
	if points[0].Display == nil || points[0].Display.SubjectLabel != "pulse-v4-prod" {
		t.Fatalf("ListPoints() display = %#v, want backfilled subject label pulse-v4-prod", points[0].Display)
	}

	rollups, rollupTotal, err := reopened.ListRollups(context.Background(), recovery.ListPointsOptions{Page: 1, Limit: 50})
	if err != nil {
		t.Fatalf("ListRollups() error = %v", err)
	}
	if rollupTotal != 1 || len(rollups) != 1 {
		t.Fatalf("ListRollups() total=%d len=%d, want 1/1", rollupTotal, len(rollups))
	}
	if rollups[0].Display == nil || rollups[0].Display.SubjectLabel != "pulse-v4-prod" {
		t.Fatalf("ListRollups() display = %#v, want backfilled subject label pulse-v4-prod", rollups[0].Display)
	}
}

func TestStore_OpenBackfillsLegacyProxmoxGuestSubjectKeys(t *testing.T) {
	t.Parallel()

	dir := t.TempDir()
	dbPath := filepath.Join(dir, "recovery.db")

	store, err := Open(dbPath)
	if err != nil {
		t.Fatalf("Open() error = %v", err)
	}

	legacyTime := time.Date(2026, 3, 4, 4, 3, 10, 0, time.UTC)
	currentTime := time.Date(2026, 3, 29, 3, 3, 31, 0, time.UTC)
	currentRID := unifiedresources.SourceSpecificID(
		unifiedresources.ResourceTypeSystemContainer,
		unifiedresources.SourceProxmox,
		"system-container-fb42a70d89bd20a6",
	)

	points := []recovery.RecoveryPoint{
		{
			ID:                "pbs-backup-legacy-lxc-id",
			Provider:          recovery.ProviderProxmoxPBS,
			Kind:              recovery.KindBackup,
			Mode:              recovery.ModeRemote,
			Outcome:           recovery.OutcomeSuccess,
			StartedAt:         &legacyTime,
			CompletedAt:       &legacyTime,
			SubjectResourceID: "lxc-fb42a70d89bd20a6",
			SubjectRef: &recovery.ExternalRef{
				Type:      "proxmox-lxc",
				Namespace: "delly",
				Name:      "debian-go",
				ID:        "delly:minipc:112",
				Class:     "minipc",
			},
			Details: map[string]any{
				"backupType": "ct",
				"comment":    "debian-go",
				"vmid":       "112",
			},
		},
		{
			ID:                "pbs-backup-current-canonical-id",
			Provider:          recovery.ProviderProxmoxPBS,
			Kind:              recovery.KindBackup,
			Mode:              recovery.ModeRemote,
			Outcome:           recovery.OutcomeSuccess,
			StartedAt:         &currentTime,
			CompletedAt:       &currentTime,
			SubjectResourceID: currentRID,
			SubjectRef: &recovery.ExternalRef{
				Type:      "proxmox-lxc",
				Namespace: "delly",
				Name:      "debian-go",
				ID:        "system-container-fb42a70d89bd20a6",
				Class:     "minipc",
			},
			Details: map[string]any{
				"backupType": "ct",
				"comment":    "debian-go",
				"vmid":       "112",
			},
		},
	}

	if err := store.UpsertPoints(context.Background(), points); err != nil {
		t.Fatalf("UpsertPoints() error = %v", err)
	}

	if _, err := store.db.ExecContext(
		context.Background(),
		`UPDATE recovery_points
		 SET subject_key = CASE
		   WHEN id = ? THEN ?
		   WHEN id = ? THEN ?
		   ELSE subject_key
		 END
		 WHERE id IN (?, ?)`,
		points[0].ID,
		"res:lxc-fb42a70d89bd20a6",
		points[1].ID,
		"res:system-container-fb42a70d89bd20a6",
		points[0].ID,
		points[1].ID,
	); err != nil {
		t.Fatalf("degrade legacy proxmox subject keys: %v", err)
	}

	if err := store.Close(); err != nil {
		t.Fatalf("Close() error = %v", err)
	}

	reopened, err := Open(dbPath)
	if err != nil {
		t.Fatalf("reopen Open() error = %v", err)
	}
	t.Cleanup(func() { _ = reopened.Close() })

	rollups, total, err := reopened.ListRollups(context.Background(), recovery.ListPointsOptions{Page: 1, Limit: 50})
	if err != nil {
		t.Fatalf("ListRollups() error = %v", err)
	}
	if total != 1 || len(rollups) != 1 {
		t.Fatalf("ListRollups() total=%d len=%d, want 1/1", total, len(rollups))
	}
	if rollups[0].LastSuccessAt == nil || !rollups[0].LastSuccessAt.Equal(currentTime) {
		t.Fatalf("LastSuccessAt = %v, want %v", rollups[0].LastSuccessAt, currentTime)
	}
	if rollups[0].SubjectResourceID != currentRID {
		t.Fatalf("SubjectResourceID = %q, want %q", rollups[0].SubjectResourceID, currentRID)
	}
	if rollups[0].Display == nil || rollups[0].Display.SubjectLabel != "debian-go" {
		t.Fatalf("Display = %#v, want subject label debian-go", rollups[0].Display)
	}
}

func TestStore_UpsertPointsRelinksHistoricalProxmoxPBSGuestIdentity(t *testing.T) {
	t.Parallel()

	dir := t.TempDir()
	dbPath := filepath.Join(dir, "recovery.db")

	store, err := Open(dbPath)
	if err != nil {
		t.Fatalf("Open() error = %v", err)
	}
	t.Cleanup(func() { _ = store.Close() })

	linkedTime := time.Date(2026, 2, 23, 2, 30, 19, 0, time.UTC)
	currentTime := time.Date(2026, 3, 29, 1, 30, 13, 0, time.UTC)
	currentRID := unifiedresources.SourceSpecificID(
		unifiedresources.ResourceTypeSystemContainer,
		unifiedresources.SourceProxmox,
		"pi:pi:140",
	)

	linked := recovery.RecoveryPoint{
		ID:                "pbs-linked-pulse-v4-prod",
		Provider:          recovery.ProviderProxmoxPBS,
		Kind:              recovery.KindBackup,
		Mode:              recovery.ModeRemote,
		Outcome:           recovery.OutcomeSuccess,
		StartedAt:         &linkedTime,
		CompletedAt:       &linkedTime,
		SubjectResourceID: currentRID,
		SubjectRef: &recovery.ExternalRef{
			Type:      "proxmox-lxc",
			Namespace: "pi",
			Name:      "pulse-v4-prod",
			ID:        "pi:pi:140",
			Class:     "pi",
		},
		Details: map[string]any{
			"backupType": "ct",
			"comment":    "pulse-v4-prod, pi, 140",
			"namespace":  "pimox",
			"vmid":       "140",
		},
	}
	if err := store.UpsertPoints(context.Background(), []recovery.RecoveryPoint{linked}); err != nil {
		t.Fatalf("UpsertPoints(linked) error = %v", err)
	}

	unresolved := recovery.RecoveryPoint{
		ID:          "pbs-unresolved-pulse-v4-prod",
		Provider:    recovery.ProviderProxmoxPBS,
		Kind:        recovery.KindBackup,
		Mode:        recovery.ModeRemote,
		Outcome:     recovery.OutcomeSuccess,
		StartedAt:   &currentTime,
		CompletedAt: &currentTime,
		SubjectRef: &recovery.ExternalRef{
			Type:      "proxmox-lxc",
			Namespace: "pbs-docker",
			Name:      "pulse-v4-prod",
			ID:        "140",
		},
		Details: map[string]any{
			"backupType": "ct",
			"comment":    "pulse-v4-prod, pi, 140",
			"namespace":  "pimox",
			"vmid":       "140",
		},
	}
	if err := store.UpsertPoints(context.Background(), []recovery.RecoveryPoint{unresolved}); err != nil {
		t.Fatalf("UpsertPoints(unresolved) error = %v", err)
	}

	points, total, err := store.ListPoints(context.Background(), recovery.ListPointsOptions{Page: 1, Limit: 50})
	if err != nil {
		t.Fatalf("ListPoints() error = %v", err)
	}
	if total != 2 || len(points) != 2 {
		t.Fatalf("ListPoints() total=%d len=%d, want 2/2", total, len(points))
	}

	var newest recovery.RecoveryPoint
	for _, point := range points {
		if point.ID == unresolved.ID {
			newest = point
			break
		}
	}
	if newest.ID == "" {
		t.Fatalf("failed to find upserted unresolved point in ListPoints(): %#v", points)
	}
	if newest.SubjectResourceID != currentRID {
		t.Fatalf("SubjectResourceID = %q, want %q", newest.SubjectResourceID, currentRID)
	}
	if newest.SubjectRef == nil || newest.SubjectRef.Class != "pi" || newest.SubjectRef.Namespace != "pi" {
		t.Fatalf("SubjectRef = %#v, want linked pi guest ref", newest.SubjectRef)
	}

	rollups, rollupTotal, err := store.ListRollups(context.Background(), recovery.ListPointsOptions{Page: 1, Limit: 50})
	if err != nil {
		t.Fatalf("ListRollups() error = %v", err)
	}
	if rollupTotal != 1 || len(rollups) != 1 {
		t.Fatalf("ListRollups() total=%d len=%d, want 1/1", rollupTotal, len(rollups))
	}
	if rollups[0].LastSuccessAt == nil || !rollups[0].LastSuccessAt.Equal(currentTime) {
		t.Fatalf("LastSuccessAt = %v, want %v", rollups[0].LastSuccessAt, currentTime)
	}
	if rollups[0].SubjectResourceID != currentRID {
		t.Fatalf("SubjectResourceID = %q, want %q", rollups[0].SubjectResourceID, currentRID)
	}
}

// History keeps a link while a guest is away. It must not choose between live
// guests the evidence could not settle (#2681).
func TestStore_UpsertPointsDoesNotRelinkUnsettledProxmoxPBSPoint(t *testing.T) {
	t.Parallel()

	store, err := Open(filepath.Join(t.TempDir(), "recovery.db"))
	if err != nil {
		t.Fatalf("Open() error = %v", err)
	}
	t.Cleanup(func() { _ = store.Close() })

	linkedTime := time.Date(2026, 2, 23, 2, 30, 19, 0, time.UTC)
	currentTime := linkedTime.Add(24 * time.Hour)
	homeRID := unifiedresources.ProxmoxGuestCanonicalID(unifiedresources.ResourceTypeVM, "home", 100)
	details := map[string]any{"backupType": "vm", "comment": "docker1", "vmid": "100"}
	if err := store.UpsertPoints(context.Background(), []recovery.RecoveryPoint{{
		ID: "pbs-linked", Provider: recovery.ProviderProxmoxPBS, Kind: recovery.KindBackup, Mode: recovery.ModeRemote,
		Outcome: recovery.OutcomeSuccess, StartedAt: &linkedTime, CompletedAt: &linkedTime,
		SubjectResourceID: homeRID,
		SubjectRef:        &recovery.ExternalRef{Type: "proxmox-vm", Namespace: "home", Name: "docker1", ID: "home:pmx1:100", Class: "pmx1"},
		Details:           details,
	}}); err != nil {
		t.Fatalf("UpsertPoints(linked) error = %v", err)
	}

	unresolved := func(id string, unsettled bool) recovery.RecoveryPoint {
		return recovery.RecoveryPoint{
			ID: id, Provider: recovery.ProviderProxmoxPBS, Kind: recovery.KindBackup, Mode: recovery.ModeRemote,
			Outcome: recovery.OutcomeSuccess, StartedAt: &currentTime, CompletedAt: &currentTime,
			SubjectUnsettled: unsettled,
			SubjectRef:       &recovery.ExternalRef{Type: "proxmox-vm", Namespace: "pbs-main", Name: "docker1", ID: "100"},
			Details:          details,
		}
	}
	if err := store.UpsertPoints(context.Background(), []recovery.RecoveryPoint{unresolved("pbs-unsettled", true), unresolved("pbs-away", false)}); err != nil {
		t.Fatalf("UpsertPoints(unresolved) error = %v", err)
	}
	points, _, err := store.ListPoints(context.Background(), recovery.ListPointsOptions{Page: 1, Limit: 50})
	if err != nil {
		t.Fatalf("ListPoints() error = %v", err)
	}
	subjects := make(map[string]string, len(points))
	for _, point := range points {
		subjects[point.ID] = point.SubjectResourceID
	}
	if subjects["pbs-unsettled"] != "" {
		t.Errorf("unsettled point relinked to %q, want no guest", subjects["pbs-unsettled"])
	}
	if subjects["pbs-away"] != homeRID {
		t.Errorf("point of an absent guest linked to %q, want %q from history", subjects["pbs-away"], homeRID)
	}
}

func TestStore_OpenBackfillsLegacyUnresolvedProxmoxPBSGuestRows(t *testing.T) {
	t.Parallel()

	dir := t.TempDir()
	dbPath := filepath.Join(dir, "recovery.db")

	store, err := Open(dbPath)
	if err != nil {
		t.Fatalf("Open() error = %v", err)
	}

	linkedTime := time.Date(2026, 2, 23, 2, 30, 19, 0, time.UTC)
	currentTime := time.Date(2026, 3, 29, 1, 30, 13, 0, time.UTC)
	// Reopening runs the startup backfill, which converges guest rows onto
	// the node-independent canonical derivation (#1669).
	currentRID := unifiedresources.ProxmoxGuestCanonicalID(
		unifiedresources.ResourceTypeSystemContainer,
		"pi",
		140,
	)

	linked := recovery.RecoveryPoint{
		ID:                "pbs-linked-pulse-v4-prod",
		Provider:          recovery.ProviderProxmoxPBS,
		Kind:              recovery.KindBackup,
		Mode:              recovery.ModeRemote,
		Outcome:           recovery.OutcomeSuccess,
		StartedAt:         &linkedTime,
		CompletedAt:       &linkedTime,
		SubjectResourceID: currentRID,
		SubjectRef: &recovery.ExternalRef{
			Type:      "proxmox-lxc",
			Namespace: "pi",
			Name:      "pulse-v4-prod",
			ID:        "pi:pi:140",
			Class:     "pi",
		},
		Details: map[string]any{
			"backupType": "ct",
			"comment":    "pulse-v4-prod, pi, 140",
			"namespace":  "pimox",
			"vmid":       "140",
		},
	}
	unresolved := recovery.RecoveryPoint{
		ID:                "pbs-unresolved-pulse-v4-prod",
		Provider:          recovery.ProviderProxmoxPBS,
		Kind:              recovery.KindBackup,
		Mode:              recovery.ModeRemote,
		Outcome:           recovery.OutcomeSuccess,
		StartedAt:         &currentTime,
		CompletedAt:       &currentTime,
		SubjectResourceID: currentRID,
		SubjectRef: &recovery.ExternalRef{
			Type:      "proxmox-lxc",
			Namespace: "pi",
			Name:      "pulse-v4-prod",
			ID:        "pi:pi:140",
			Class:     "pi",
		},
		Details: map[string]any{
			"backupType": "ct",
			"comment":    "pulse-v4-prod, pi, 140",
			"namespace":  "pimox",
			"vmid":       "140",
		},
	}
	if err := store.UpsertPoints(context.Background(), []recovery.RecoveryPoint{linked, unresolved}); err != nil {
		t.Fatalf("UpsertPoints() error = %v", err)
	}

	degradedRef := recovery.ExternalRef{
		Type:      "proxmox-lxc",
		Namespace: "pbs-docker",
		Name:      "pulse-v4-prod",
		ID:        "140",
	}
	degradedRefJSON, err := json.Marshal(degradedRef)
	if err != nil {
		t.Fatalf("json.Marshal(degradedRef): %v", err)
	}

	if _, err := store.db.ExecContext(
		context.Background(),
		`UPDATE recovery_points
		 SET subject_key = ?,
		     subject_resource_id = '',
		     subject_ref_json = ?,
		     subject_label = ?,
		     subject_type = ?,
		     item_type = ?,
		     cluster_label = ?,
		     node_host_label = '',
		     namespace_label = ?,
		     entity_id_label = ?
		 WHERE id = ?`,
		recovery.SubjectKey(recovery.ProviderProxmoxPBS, "", &degradedRef),
		string(degradedRefJSON),
		"pulse-v4-prod",
		"proxmox-lxc",
		"system-container",
		"pbs-docker",
		"pimox",
		"140",
		unresolved.ID,
	); err != nil {
		t.Fatalf("degrade unresolved legacy pbs row: %v", err)
	}

	if err := store.Close(); err != nil {
		t.Fatalf("Close() error = %v", err)
	}

	reopened, err := Open(dbPath)
	if err != nil {
		t.Fatalf("reopen Open() error = %v", err)
	}
	t.Cleanup(func() { _ = reopened.Close() })

	rollups, total, err := reopened.ListRollups(context.Background(), recovery.ListPointsOptions{Page: 1, Limit: 50})
	if err != nil {
		t.Fatalf("ListRollups() error = %v", err)
	}
	if total != 1 || len(rollups) != 1 {
		t.Fatalf("ListRollups() total=%d len=%d, want 1/1", total, len(rollups))
	}
	if rollups[0].LastSuccessAt == nil || !rollups[0].LastSuccessAt.Equal(currentTime) {
		t.Fatalf("LastSuccessAt = %v, want %v", rollups[0].LastSuccessAt, currentTime)
	}
	if rollups[0].SubjectResourceID != currentRID {
		t.Fatalf("SubjectResourceID = %q, want %q", rollups[0].SubjectResourceID, currentRID)
	}
	if rollups[0].Display == nil || rollups[0].Display.ClusterLabel != "pi" || rollups[0].Display.NodeHostLabel != "pi" {
		t.Fatalf("Display = %#v, want linked pi identity after reopen backfill", rollups[0].Display)
	}
}

func TestStore_OpenBackfillsLegacyPVETaskSubjectLabels(t *testing.T) {
	t.Parallel()

	dir := t.TempDir()
	dbPath := filepath.Join(dir, "recovery.db")

	store, err := Open(dbPath)
	if err != nil {
		t.Fatalf("Open() error = %v", err)
	}

	now := time.Date(2026, 3, 27, 4, 7, 9, 0, time.UTC)
	point := recovery.RecoveryPoint{
		ID:          "pve-task:delly-UPID:minipc:0014B9F1:22DC4693:69C600C1:vzdump::root@pam:",
		Provider:    recovery.ProviderProxmoxPVE,
		Kind:        recovery.KindBackup,
		Mode:        recovery.ModeLocal,
		Outcome:     recovery.OutcomeSuccess,
		StartedAt:   &now,
		CompletedAt: &now,
		Details: map[string]any{
			"instance": "delly",
			"node":     "minipc",
			"status":   "OK",
			"type":     "vzdump",
			"taskID":   "delly-UPID:minipc:0014B9F1:22DC4693:69C600C1:vzdump::root@pam:",
			"vmid":     0,
		},
	}

	if err := store.UpsertPoints(context.Background(), []recovery.RecoveryPoint{point}); err != nil {
		t.Fatalf("UpsertPoints() error = %v", err)
	}

	if _, err := store.db.ExecContext(
		context.Background(),
		`UPDATE recovery_points
		 SET subject_label = ?, entity_id_label = ?
		 WHERE id = ?`,
		point.ID,
		"0",
		point.ID,
	); err != nil {
		t.Fatalf("degrade legacy pve task label: %v", err)
	}

	if err := store.Close(); err != nil {
		t.Fatalf("Close() error = %v", err)
	}

	reopened, err := Open(dbPath)
	if err != nil {
		t.Fatalf("reopen Open() error = %v", err)
	}
	t.Cleanup(func() { _ = reopened.Close() })

	points, total, err := reopened.ListPoints(context.Background(), recovery.ListPointsOptions{Page: 1, Limit: 50})
	if err != nil {
		t.Fatalf("ListPoints() error = %v", err)
	}
	if total != 1 || len(points) != 1 {
		t.Fatalf("ListPoints() total=%d len=%d, want 1/1", total, len(points))
	}
	if points[0].Display == nil || points[0].Display.SubjectLabel != "minipc backup task" {
		t.Fatalf("ListPoints() display = %#v, want backfilled subject label minipc backup task", points[0].Display)
	}
	if points[0].Display != nil && points[0].Display.EntityIDLabel != "" {
		t.Fatalf("ListPoints() display entity id = %#v, want empty for synthetic PVE task label", points[0].Display)
	}
	if points[0].Display == nil || points[0].Display.ItemType != "task" {
		t.Fatalf("ListPoints() display = %#v, want synthetic item type task", points[0].Display)
	}
}

func createLegacyRecoveryDBWithoutItemType(t *testing.T, dbPath string, point recovery.RecoveryPoint) {
	t.Helper()

	db, err := sql.Open("sqlite", dbPath)
	if err != nil {
		t.Fatalf("sql.Open(%q): %v", dbPath, err)
	}
	defer db.Close()

	schema := `
		CREATE TABLE recovery_points (
			id TEXT PRIMARY KEY,
			provider TEXT NOT NULL,
			kind TEXT NOT NULL,
			mode TEXT NOT NULL,
			outcome TEXT NOT NULL,
			started_at_ms INTEGER,
			completed_at_ms INTEGER,
			size_bytes INTEGER,
			verified INTEGER,
			encrypted INTEGER,
			immutable INTEGER,
			subject_key TEXT,
			repository_key TEXT,
			subject_resource_id TEXT,
			repository_resource_id TEXT,
			subject_ref_json TEXT,
			repository_ref_json TEXT,
			details_json TEXT,
			subject_label TEXT,
			subject_type TEXT,
			is_workload INTEGER,
			cluster_label TEXT,
			node_host_label TEXT,
			namespace_label TEXT,
			entity_id_label TEXT,
			repository_label TEXT,
			details_summary TEXT,
			created_at_ms INTEGER NOT NULL,
			updated_at_ms INTEGER NOT NULL
		);

		CREATE INDEX idx_recovery_points_completed
		ON recovery_points(completed_at_ms);

		CREATE INDEX idx_recovery_points_provider_completed
		ON recovery_points(provider, completed_at_ms);

		CREATE INDEX idx_recovery_points_subject_completed
		ON recovery_points(subject_resource_id, completed_at_ms);

		CREATE INDEX idx_recovery_points_subject_key_completed
		ON recovery_points(subject_key, completed_at_ms);

		CREATE INDEX idx_recovery_points_cluster_completed
		ON recovery_points(cluster_label, completed_at_ms);

		CREATE INDEX idx_recovery_points_node_completed
		ON recovery_points(node_host_label, completed_at_ms);

		CREATE INDEX idx_recovery_points_namespace_completed
		ON recovery_points(namespace_label, completed_at_ms);
	`
	if _, err := db.Exec(schema); err != nil {
		t.Fatalf("create legacy recovery schema: %v", err)
	}

	var (
		subjectRefJSON    sql.NullString
		repositoryRefJSON sql.NullString
		detailsJSON       sql.NullString
		sizeBytes         sql.NullInt64
		verified          sql.NullInt64
		encrypted         sql.NullInt64
		immutable         sql.NullInt64
		subjectRID        sql.NullString
		repositoryRID     sql.NullString
		startedAtMs       sql.NullInt64
		completedAtMs     sql.NullInt64
	)

	if point.SubjectRef != nil {
		data, err := json.Marshal(point.SubjectRef)
		if err != nil {
			t.Fatalf("marshal subject ref: %v", err)
		}
		subjectRefJSON = sql.NullString{String: string(data), Valid: true}
	}
	if point.RepositoryRef != nil {
		data, err := json.Marshal(point.RepositoryRef)
		if err != nil {
			t.Fatalf("marshal repository ref: %v", err)
		}
		repositoryRefJSON = sql.NullString{String: string(data), Valid: true}
	}
	if len(point.Details) > 0 {
		data, err := json.Marshal(point.Details)
		if err != nil {
			t.Fatalf("marshal details: %v", err)
		}
		detailsJSON = sql.NullString{String: string(data), Valid: true}
	}
	if point.SizeBytes != nil {
		sizeBytes = sql.NullInt64{Int64: *point.SizeBytes, Valid: true}
	}
	if point.Verified != nil {
		if *point.Verified {
			verified = sql.NullInt64{Int64: 1, Valid: true}
		} else {
			verified = sql.NullInt64{Int64: 0, Valid: true}
		}
	}
	if point.Encrypted != nil {
		if *point.Encrypted {
			encrypted = sql.NullInt64{Int64: 1, Valid: true}
		} else {
			encrypted = sql.NullInt64{Int64: 0, Valid: true}
		}
	}
	if point.Immutable != nil {
		if *point.Immutable {
			immutable = sql.NullInt64{Int64: 1, Valid: true}
		} else {
			immutable = sql.NullInt64{Int64: 0, Valid: true}
		}
	}
	if point.SubjectResourceID != "" {
		subjectRID = sql.NullString{String: point.SubjectResourceID, Valid: true}
	}
	if point.RepositoryResourceID != "" {
		repositoryRID = sql.NullString{String: point.RepositoryResourceID, Valid: true}
	}
	if point.StartedAt != nil {
		startedAtMs = sql.NullInt64{Int64: point.StartedAt.UTC().UnixMilli(), Valid: true}
	}
	if point.CompletedAt != nil {
		completedAtMs = sql.NullInt64{Int64: point.CompletedAt.UTC().UnixMilli(), Valid: true}
	}

	idx := recovery.DeriveIndex(point)
	isWorkload := 0
	if idx.IsWorkload {
		isWorkload = 1
	}

	createdAtMs := time.Date(2026, 2, 26, 12, 0, 0, 0, time.UTC).UnixMilli()
	updatedAtMs := createdAtMs

	if _, err := db.ExecContext(context.Background(), `
		INSERT INTO recovery_points (
			id, provider, kind, mode, outcome,
			started_at_ms, completed_at_ms, size_bytes,
			verified, encrypted, immutable,
			subject_key, repository_key,
			subject_resource_id, repository_resource_id,
			subject_ref_json, repository_ref_json, details_json,
			subject_label, subject_type, is_workload,
			cluster_label, node_host_label, namespace_label, entity_id_label,
			repository_label, details_summary,
			created_at_ms, updated_at_ms
		) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)
	`,
		point.ID,
		string(point.Provider),
		string(point.Kind),
		string(point.Mode),
		string(point.Outcome),
		startedAtMs,
		completedAtMs,
		sizeBytes,
		verified,
		encrypted,
		immutable,
		recovery.SubjectKeyForPoint(point),
		nil,
		subjectRID,
		repositoryRID,
		subjectRefJSON,
		repositoryRefJSON,
		detailsJSON,
		idx.SubjectLabel,
		idx.SubjectType,
		isWorkload,
		idx.ClusterLabel,
		idx.NodeHostLabel,
		idx.NamespaceLabel,
		idx.EntityIDLabel,
		idx.RepositoryLabel,
		idx.DetailsSummary,
		createdAtMs,
		updatedAtMs,
	); err != nil {
		t.Fatalf("insert legacy recovery point: %v", err)
	}
}

func assertRecoveryColumnExists(t *testing.T, dbPath string, column string) {
	t.Helper()

	db, err := sql.Open("sqlite", dbPath)
	if err != nil {
		t.Fatalf("sql.Open(%q): %v", dbPath, err)
	}
	defer db.Close()

	rows, err := db.QueryContext(context.Background(), `PRAGMA table_info(recovery_points)`)
	if err != nil {
		t.Fatalf("PRAGMA table_info(recovery_points): %v", err)
	}
	defer rows.Close()

	for rows.Next() {
		var (
			cid        int
			name       string
			colType    string
			notNull    int
			defaultVal sql.NullString
			primaryKey int
		)
		if err := rows.Scan(&cid, &name, &colType, &notNull, &defaultVal, &primaryKey); err != nil {
			t.Fatalf("scan table_info row: %v", err)
		}
		if name == column {
			return
		}
	}
	if err := rows.Err(); err != nil {
		t.Fatalf("table_info rows err: %v", err)
	}
	t.Fatalf("expected recovery_points column %q to exist after migration", column)
}

func TestStore_TrueNASReplicationSupersedesOnlyRunningTaskObservation(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	db, err := Open(filepath.Join(t.TempDir(), "recovery.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = db.Close() })
	prior := time.Now().UTC().Truncate(time.Millisecond).Add(-time.Hour)
	next := prior.Add(time.Minute)
	finish := next.Add(time.Minute)
	point := func(conn, taskID, name, state string, at *time.Time) recovery.RecoveryPoint {
		t.Helper()
		return truenasmapper.FromTrueNASSnapshot(conn, &truenas.FixtureSnapshot{
			ReplicationTasks: []truenas.ReplicationTask{{
				ID: taskID, Name: name, LastState: state, LastRun: at,
				SourceDatasets: []string{"tank/archives"}, TargetDataset: "vault/archives",
			}},
		})[0]
	}
	write := func(points ...recovery.RecoveryPoint) {
		t.Helper()
		if err := db.UpsertPoints(ctx, points); err != nil {
			t.Fatal(err)
		}
	}
	assertOutcomes := func(want ...recovery.RecoveryPoint) {
		t.Helper()
		rows, total, err := db.ListPoints(ctx, recovery.ListPointsOptions{Provider: recovery.ProviderTrueNAS})
		if err != nil || total != len(want) || len(rows) != len(want) {
			t.Fatalf("ListPoints: %d/%d, %v; want %d", len(rows), total, err, len(want))
		}
		byID := make(map[string]recovery.Outcome)
		for _, row := range rows {
			byID[row.ID] = row.Outcome
		}
		for _, p := range want {
			if byID[p.ID] != p.Outcome {
				t.Errorf("task %s / %s (%s): got %q, want %q", p.Details["connectionId"], p.Details["taskId"], p.ID, byID[p.ID], p.Outcome)
			}
		}
	}

	// A database seen on upgrade can already contain aged running rows
	// collected before the live task reported a different completion time.
	first := point("nas-a", "7", "copy", "FINISHED", &prior)
	write(first)
	legacy := point("nas-a", "7", "copy", "RUNNING", &next)
	sibling := point("nas-a", "8", "copy", "RUNNING", &next)
	otherNAS := point("nas-b", "7", "copy", "RUNNING", &next)
	write(legacy, sibling, otherNAS)
	unknown := point("nas-a", "7", "copy", "", nil)
	write(unknown)
	assertOutcomes(first, legacy, sibling, otherNAS, unknown)

	second := point("nas-a", "7", "new name", "FINISHED", &finish)
	write(second)
	assertOutcomes(first, second, sibling, otherNAS, unknown)

	// Preserve an existing event ID when an active observation finishes
	// without changing its date. The UI can update its expanded details.
	nextActive := finish.Add(time.Hour)
	running := point("nas-a", "7", "new name", "RUNNING", &nextActive)
	failed := point("nas-a", "7", "new name", "FAILED", &nextActive)
	if failed.ID != running.ID {
		t.Fatal("changing only outcome must retain the recovery event's ID")
	}
	write(running)
	assertOutcomes(first, second, sibling, otherNAS, unknown, running)
	write(failed)
	assertOutcomes(first, second, sibling, otherNAS, unknown, failed)

	// An explicit undated FINISHED is not a usable copy, but it still retires
	// the obsolete Running row. Missing state by itself did not do so above.
	activeWithoutDate := point("nas-b", "7", "copy", "FINISHED", nil)
	if activeWithoutDate.Outcome != recovery.OutcomeUnknown {
		t.Fatal("undated FINISHED must not fabricate success")
	}
	write(activeWithoutDate)
	assertOutcomes(first, second, sibling, activeWithoutDate, unknown, failed)

	// A task that was switched off is pending without a date. Once it runs
	// again that row is wrong, whatever the run's outcome and the task's name.
	pending := point("nas-a", "7", "old name", "PENDING", nil)
	siblingPending := point("nas-a", "8", "copy", "PENDING", nil)
	write(pending, siblingPending)
	assertOutcomes(first, second, sibling, activeWithoutDate, unknown, failed, pending, siblingPending)
	resumedAt := nextActive.Add(time.Hour)
	resumed := point("nas-a", "7", "new name", "FAILED", &resumedAt)
	write(resumed)
	assertOutcomes(first, second, sibling, activeWithoutDate, unknown, failed, siblingPending, resumed)
}

func TestStore_TrueNASFinishedReplicationRollup(t *testing.T) {
	t.Parallel()
	at := time.Date(2026, 9, 4, 12, 0, 0, 0, time.UTC)
	for _, tc := range []struct {
		name    string
		lastRun *time.Time
		errText string
		want    recovery.Outcome
	}{
		{"finished", &at, "", recovery.OutcomeSuccess},
		{"explicit error", &at, "transfer failed", recovery.OutcomeFailed},
		{"missing run", nil, "", recovery.OutcomeUnknown},
	} {
		t.Run(tc.name, func(t *testing.T) {
			dbPath := filepath.Join(t.TempDir(), "recovery.db")
			db, err := Open(dbPath)
			if err != nil {
				t.Fatal(err)
			}
			points := truenasmapper.FromTrueNASSnapshot("nas", &truenas.FixtureSnapshot{
				CollectedAt: at,
				ReplicationTasks: []truenas.ReplicationTask{{
					ID: "1", Name: "backup", LastState: "FINISHED", LastRun: tc.lastRun, LastError: tc.errText,
				}},
			})
			if err := db.UpsertPoints(context.Background(), points); err != nil {
				_ = db.Close()
				t.Fatal(err)
			}
			if err := db.Close(); err != nil {
				t.Fatal(err)
			}
			db, err = Open(dbPath)
			if err != nil {
				t.Fatal(err)
			}
			t.Cleanup(func() { _ = db.Close() })
			rows, total, err := db.ListRollups(context.Background(), recovery.ListPointsOptions{Page: 1, Limit: 50})
			if err != nil {
				t.Fatal(err)
			}
			if total != 1 || len(rows) != 1 {
				t.Fatalf("rollups total=%d len=%d, want 1/1", total, len(rows))
			}
			if rows[0].LastOutcome != tc.want {
				t.Fatalf("outcome=%v, want %v", rows[0].LastOutcome, tc.want)
			}
			if tc.want == recovery.OutcomeSuccess {
				if rows[0].LastSuccessAt == nil || !rows[0].LastSuccessAt.Equal(at) {
					t.Fatalf("success time=%v, want %v", rows[0].LastSuccessAt, at)
				}
			} else if rows[0].LastSuccessAt != nil {
				t.Fatalf("unexpected success time: %v", rows[0].LastSuccessAt)
			}
		})
	}
}

func TestStore_TrueNASSnapshotMissingTimeDoesNotAdvanceRecovery(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	at := time.Now().UTC().Truncate(time.Second)
	created := at.Add(-24 * time.Hour)
	zero := time.Time{}
	snapshot := &truenas.FixtureSnapshot{
		System: truenas.SystemInfo{Hostname: "fixture-nas"},
		ZFSSnapshots: []truenas.ZFSSnapshot{
			{FullName: "tank/undated@daily"},
			{FullName: "tank/zero@daily", CreatedAt: &zero},
			{FullName: "tank/known@daily", CreatedAt: &created},
		},
		ReplicationTasks: []truenas.ReplicationTask{
			{ID: "running", Name: "running", SourceDatasets: []string{"tank/running"}, LastRun: &at, LastState: "RUNNING"},
			{ID: "no-run", Name: "no-run", SourceDatasets: []string{"tank/no-run"}, LastState: "SUCCESS"},
		},
	}
	path := filepath.Join(t.TempDir(), "recovery.db")
	db, err := Open(path)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = db.Close() })
	var undated recovery.RecoveryPoint
	for _, collected := range []time.Time{at, at.Add(time.Hour), {}} {
		snapshot.CollectedAt = collected
		points := truenasmapper.FromTrueNASSnapshot("nas-a", snapshot)
		if err := db.UpsertPoints(ctx, points); err != nil {
			t.Fatal(err)
		}
		for _, p := range points {
			if p.Details["fullName"] == "tank/undated@daily" {
				undated = p
			}
		}
	}
	if err := db.Close(); err != nil {
		t.Fatal(err)
	}
	db, err = Open(path)
	if err != nil {
		t.Fatal(err)
	}
	points, total, err := db.ListPoints(ctx, recovery.ListPointsOptions{Limit: 50})
	if err != nil {
		t.Fatal(err)
	}
	if total != 5 || len(points) != 5 {
		t.Fatalf("repeated collection added events: total=%d len=%d, want 5", total, len(points))
	}
	for _, p := range points {
		switch p.SubjectRef.ID {
		case "tank/undated", "tank/zero", "tank/no-run":
			if p.Outcome != recovery.OutcomeUnknown || p.StartedAt != nil || p.CompletedAt != nil {
				t.Errorf("undated artifact gained completion: %+v", p)
			}
		case "tank/known":
			if p.Outcome != recovery.OutcomeSuccess || p.CompletedAt == nil || !p.CompletedAt.Equal(created) {
				t.Errorf("native snapshot lost its date/outcome: %+v", p)
			}
		case "tank/running":
			if p.Outcome != recovery.OutcomeRunning || p.CompletedAt == nil || !p.CompletedAt.Equal(at) {
				t.Errorf("running replication changed: %+v", p)
			}
		default:
			t.Errorf("unexpected artifact: %+v", p)
		}
	}
	assertUndatedTrueNASRollupAndSeries(t, db, undated)
	from, to := created.Add(-time.Hour), at.Add(time.Hour)
	series, err := db.ListPointsSeries(ctx, recovery.ListPointsOptions{From: &from, To: &to}, 0)
	if err != nil {
		t.Fatal(err)
	}
	var events int
	for _, day := range series {
		events += day.Total
	}
	if events != 2 {
		t.Errorf("dated activity=%d, want only native snapshot and dated running task", events)
	}
}

func TestStore_OpenCorrectsTrueNASSnapshotCollectionTimes(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	at := time.Now().UTC().Truncate(time.Second)
	created := at.Add(-24 * time.Hour)
	path := filepath.Join(t.TempDir(), "recovery.db")
	db, err := Open(path)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = db.Close() })
	// Recreate the old mapper's asymmetric dates, retaining all artifact evidence.
	legacy := truenasmapper.FromTrueNASSnapshot("nas-a", &truenas.FixtureSnapshot{
		ZFSSnapshots: []truenas.ZFSSnapshot{{FullName: "tank/undated@daily", UsedBytes: ptrInt64Store(1234)}},
	})[0]
	legacy.ID, legacy.StartedAt, legacy.CompletedAt, legacy.Outcome = "legacy-poll-1", nil, &at, recovery.OutcomeSuccess
	legacy.Details["retained"] = "artifact-evidence"
	second := legacy
	second.ID = "legacy-poll-2"
	later := at.Add(time.Minute)
	second.CompletedAt = &later
	known := truenasmapper.FromTrueNASSnapshot("nas-a", &truenas.FixtureSnapshot{
		ZFSSnapshots: []truenas.ZFSSnapshot{{FullName: "tank/known@daily", CreatedAt: &created}},
	})[0]
	controls := []recovery.RecoveryPoint{known}
	for _, tc := range []struct {
		id       string
		provider recovery.Provider
		kind     recovery.Kind
		mode     recovery.Mode
		outcome  recovery.Outcome
	}{
		{"replication", recovery.ProviderTrueNAS, recovery.KindBackup, recovery.ModeRemote, recovery.OutcomeSuccess},
		{"other-provider", recovery.ProviderKubernetes, recovery.KindSnapshot, recovery.ModeSnapshot, recovery.OutcomeSuccess},
		{"other-mode", recovery.ProviderTrueNAS, recovery.KindSnapshot, recovery.ModeRemote, recovery.OutcomeSuccess},
		{"other-kind", recovery.ProviderTrueNAS, recovery.KindBackup, recovery.ModeSnapshot, recovery.OutcomeSuccess},
		{"failed-snapshot", recovery.ProviderTrueNAS, recovery.KindSnapshot, recovery.ModeSnapshot, recovery.OutcomeFailed},
	} {
		p := legacy
		p.ID, p.Provider, p.Kind, p.Mode, p.Outcome = tc.id, tc.provider, tc.kind, tc.mode, tc.outcome
		p.SubjectRef = &recovery.ExternalRef{Type: "fixture-control", ID: tc.id, Name: tc.id}
		controls = append(controls, p)
	}
	legacyZero := legacy
	legacyZero.ID, legacyZero.CompletedAt = "legacy-zero-date", nil
	seed := append([]recovery.RecoveryPoint{legacy, second, legacyZero}, controls...)
	if err := db.UpsertPoints(ctx, seed); err != nil {
		t.Fatal(err)
	}
	// A corrupt details field must not turn this bounded correction into an open failure.
	broken := legacy
	broken.ID = "legacy-broken-details"
	if err := db.UpsertPoints(ctx, []recovery.RecoveryPoint{broken}); err != nil {
		t.Fatal(err)
	}
	if _, err := db.db.Exec(`UPDATE recovery_points SET details_json = '{broken' WHERE id = ?`, broken.ID); err != nil {
		t.Fatal(err)
	}
	if err := db.Close(); err != nil {
		t.Fatal(err)
	}
	for reopen := 0; reopen < 2; reopen++ {
		db, err = Open(path)
		if err != nil {
			t.Fatal(err)
		}
		points, total, err := db.ListPoints(ctx, recovery.ListPointsOptions{Limit: 50})
		if err != nil {
			t.Fatal(err)
		}
		if total != len(seed)+1 || len(points) != total {
			t.Fatalf("correction removed history: total=%d, want %d", total, len(seed)+1)
		}
		byID := make(map[string]recovery.RecoveryPoint)
		for _, p := range points {
			byID[p.ID] = p
		}
		for _, original := range []recovery.RecoveryPoint{legacy, second, legacyZero, broken} {
			p, ok := byID[original.ID]
			if !ok || p.Outcome != recovery.OutcomeUnknown || p.CompletedAt != nil || p.StartedAt != nil {
				t.Errorf("legacy collection still claims completion: %+v", p)
			}
			if p.SizeBytes == nil || *p.SizeBytes != 1234 || p.SubjectRef.ID != original.SubjectRef.ID {
				t.Errorf("correction lost artifact evidence: %+v", p)
			}
			if original.ID != broken.ID {
				if p.Details["retained"] != "artifact-evidence" {
					t.Errorf("lost artifact evidence: %+v", p.Details)
				}
				if original.CompletedAt != nil {
					if p.Details["legacyCollectedAtMs"] != float64(original.CompletedAt.UnixMilli()) {
						t.Errorf("lost prior collection evidence: %+v", p.Details)
					}
				} else if _, ok := p.Details["legacyCollectedAtMs"]; ok {
					t.Errorf("invented collection evidence for a legacy zero date: %+v", p.Details)
				}
			}
		}
		for _, original := range controls {
			p := byID[original.ID]
			if p.CompletedAt == nil || !p.CompletedAt.Equal(*original.CompletedAt) || p.Outcome != original.Outcome {
				t.Errorf("correction changed unrelated/native point %s: %+v", original.ID, p)
			}
		}
		assertUndatedTrueNASRollupAndSeries(t, db, legacy)
		var raw string
		if err := db.db.QueryRow(`SELECT details_json FROM recovery_points WHERE id = ?`, broken.ID).Scan(&raw); err != nil {
			t.Fatal(err)
		}
		if raw != "{broken" {
			t.Errorf("rewrote corrupt evidence: %q", raw)
		}
		if err := db.Close(); err != nil {
			t.Fatal(err)
		}
	}
}

func assertUndatedTrueNASRollupAndSeries(t *testing.T, db *Store, point recovery.RecoveryPoint) {
	t.Helper()
	opts := recovery.ListPointsOptions{RollupID: recovery.SubjectKeyForPoint(point), Limit: 50}
	rollups, total, err := db.ListRollups(context.Background(), opts)
	if err != nil {
		t.Fatal(err)
	}
	if total != 1 || len(rollups) != 1 {
		t.Fatalf("undated artifact lost rollup identity: %d/%d", total, len(rollups))
	}
	r := rollups[0]
	if r.LastSuccessAt != nil || r.LastAttemptAt != nil || r.LastVerifiedAt != nil || r.LastOutcome != recovery.OutcomeUnknown {
		t.Errorf("undated snapshot gained rollup timestamps/success: %+v", r)
	}
	series, err := db.ListPointsSeries(context.Background(), opts, 0)
	if err != nil {
		t.Fatal(err)
	}
	for _, day := range series {
		if day.Total != 0 {
			t.Errorf("undated snapshot created dated activity: %+v", day)
		}
	}
}

func ptrInt64Store(value int64) *int64 { return &value }

func TestNeedsHistoricalProxmoxPBSIdentity(t *testing.T) {
	t.Parallel()

	resolvedRef := &recovery.ExternalRef{
		Type:      "proxmox-vm",
		Namespace: "pve-a",
		Name:      "web",
		ID:        "pve-a:pve1:101",
		Class:     "pve1",
	}
	unresolvedRef := &recovery.ExternalRef{
		Type:      "proxmox-vm",
		Namespace: "pbs-main",
		Name:      "web",
		ID:        "101",
	}

	cases := []struct {
		name   string
		points []recovery.RecoveryPoint
		want   bool
	}{
		{
			name: "pve only skips pbs historical scan",
			points: []recovery.RecoveryPoint{{
				ID:       "pve-1",
				Provider: recovery.ProviderProxmoxPVE,
			}},
			want: false,
		},
		{
			name: "already resolved pbs point skips scan",
			points: []recovery.RecoveryPoint{{
				ID:                "pbs-resolved",
				Provider:          recovery.ProviderProxmoxPBS,
				SubjectResourceID: "vm:proxmox:pve-a:101",
				SubjectRef:        resolvedRef,
			}},
			want: false,
		},
		{
			name: "unsettled pbs point skips scan",
			points: []recovery.RecoveryPoint{{
				ID:               "pbs-unsettled",
				Provider:         recovery.ProviderProxmoxPBS,
				SubjectUnsettled: true,
				SubjectRef:       unresolvedRef,
			}},
			want: false,
		},
		{
			name: "pbs point missing subject resource id needs scan",
			points: []recovery.RecoveryPoint{{
				ID:         "pbs-missing-rid",
				Provider:   recovery.ProviderProxmoxPBS,
				SubjectRef: resolvedRef,
			}},
			want: true,
		},
		{
			name: "pbs point with unresolved ref needs scan",
			points: []recovery.RecoveryPoint{{
				ID:                "pbs-unresolved-ref",
				Provider:          recovery.ProviderProxmoxPBS,
				SubjectResourceID: "vm:proxmox:pve-a:101",
				SubjectRef:        unresolvedRef,
			}},
			want: true,
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := needsHistoricalProxmoxPBSIdentity(tc.points); got != tc.want {
				t.Fatalf("needsHistoricalProxmoxPBSIdentity() = %v, want %v", got, tc.want)
			}
		})
	}
}

func TestLoadHistoricalProxmoxPBSGuestIdentitiesAmbiguity(t *testing.T) {
	t.Parallel()

	store, err := Open(filepath.Join(t.TempDir(), "recovery.db"))
	if err != nil {
		t.Fatalf("Open() error = %v", err)
	}
	t.Cleanup(func() { _ = store.Close() })

	t1 := time.Date(2026, 2, 1, 1, 0, 0, 0, time.UTC)
	t2 := time.Date(2026, 2, 2, 1, 0, 0, 0, time.UTC)

	ridA := unifiedresources.ProxmoxGuestCanonicalID(unifiedresources.ResourceTypeVM, "cluster-a", 101)
	ridB := unifiedresources.ProxmoxGuestCanonicalID(unifiedresources.ResourceTypeVM, "cluster-b", 101)
	ridUnique := unifiedresources.ProxmoxGuestCanonicalID(unifiedresources.ResourceTypeVM, "cluster-a", 202)

	seed := []recovery.RecoveryPoint{
		{
			ID: "ambig-a", Provider: recovery.ProviderProxmoxPBS, Kind: recovery.KindBackup, Mode: recovery.ModeRemote, Outcome: recovery.OutcomeSuccess,
			StartedAt: &t1, CompletedAt: &t1, SubjectResourceID: ridA,
			SubjectRef: &recovery.ExternalRef{Type: "proxmox-vm", Namespace: "cluster-a", Name: "shared-app", ID: "cluster-a:pve1:101", Class: "pve1"},
			Details:    map[string]any{"backupType": "vm", "comment": "shared-app", "namespace": "ns-a", "vmid": "101"},
		},
		{
			ID: "ambig-b", Provider: recovery.ProviderProxmoxPBS, Kind: recovery.KindBackup, Mode: recovery.ModeRemote, Outcome: recovery.OutcomeSuccess,
			StartedAt: &t2, CompletedAt: &t2, SubjectResourceID: ridB,
			SubjectRef: &recovery.ExternalRef{Type: "proxmox-vm", Namespace: "cluster-b", Name: "shared-app", ID: "cluster-b:pve2:101", Class: "pve2"},
			Details:    map[string]any{"backupType": "vm", "comment": "shared-app", "namespace": "ns-b", "vmid": "101"},
		},
		{
			ID: "uniq-1", Provider: recovery.ProviderProxmoxPBS, Kind: recovery.KindBackup, Mode: recovery.ModeRemote, Outcome: recovery.OutcomeSuccess,
			StartedAt: &t1, CompletedAt: &t1, SubjectResourceID: ridUnique,
			SubjectRef: &recovery.ExternalRef{Type: "proxmox-vm", Namespace: "cluster-a", Name: "solo-app", ID: "cluster-a:pve1:202", Class: "pve1"},
			Details:    map[string]any{"backupType": "vm", "comment": "solo-app", "namespace": "ns-a", "vmid": "202"},
		},
		{
			ID: "uniq-2", Provider: recovery.ProviderProxmoxPBS, Kind: recovery.KindBackup, Mode: recovery.ModeRemote, Outcome: recovery.OutcomeSuccess,
			StartedAt: &t2, CompletedAt: &t2, SubjectResourceID: ridUnique,
			SubjectRef: &recovery.ExternalRef{Type: "proxmox-vm", Namespace: "cluster-a", Name: "solo-app", ID: "cluster-a:pve2:202", Class: "pve2"},
			Details:    map[string]any{"backupType": "vm", "comment": "solo-app", "namespace": "ns-b", "vmid": "202"},
		},
	}
	if err := store.UpsertPoints(context.Background(), seed); err != nil {
		t.Fatalf("UpsertPoints(seed) error = %v", err)
	}
	if _, err := store.db.ExecContext(context.Background(), `UPDATE recovery_points SET updated_at_ms = completed_at_ms`); err != nil {
		t.Fatalf("UPDATE updated_at_ms error = %v", err)
	}

	identities, looseIdentities, err := store.loadHistoricalProxmoxPBSGuestIdentities(context.Background())
	if err != nil {
		t.Fatalf("loadHistoricalProxmoxPBSGuestIdentities() error = %v", err)
	}

	if len(identities) != 4 {
		t.Fatalf("len(identities) = %d, want 4 exact namespace keys", len(identities))
	}
	ambigLoose := recovery.ProxmoxPBSGuestLooseContinuityKey("shared-app", "vm", "101")
	if _, exists := looseIdentities[ambigLoose]; exists {
		t.Fatalf("ambiguous loose key %q should be excluded", ambigLoose)
	}
	uniqLoose := recovery.ProxmoxPBSGuestLooseContinuityKey("solo-app", "vm", "202")
	got, exists := looseIdentities[uniqLoose]
	if !exists || got.subjectResourceID != ridUnique || got.subjectRef == nil || got.subjectRef.Class != "pve2" {
		t.Fatalf("unique loose identity = %+v (exists=%v), want newest rid %q with class pve2", got, exists, ridUnique)
	}
}

// A backup that was seen running and then finished is one backup.
func TestStore_VeleroBackupFinishesItsRunningRecord(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	s, err := Open(filepath.Join(t.TempDir(), "recovery.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = s.Close() })

	completed := time.Now().UTC().Truncate(time.Second)
	started := completed.Add(-10 * time.Minute)
	for _, backup := range []agentsk8s.VeleroBackup{
		{UID: "u", Name: "daily", Namespace: "velero", Phase: "InProgress", StartedAt: &started},
		{UID: "u", Name: "daily", Namespace: "velero", Phase: "Completed", StartedAt: &started, CompletedAt: &completed},
	} {
		points := kubernetesmapper.FromKubernetesRecoveryReport(
			agentsk8s.ClusterInfo{ID: "c"},
			&agentsk8s.RecoveryReport{VeleroBackups: []agentsk8s.VeleroBackup{backup}},
		)
		if err := s.UpsertPoints(ctx, points); err != nil {
			t.Fatal(err)
		}
	}

	points, total, err := s.ListPoints(ctx, recovery.ListPointsOptions{})
	if err != nil {
		t.Fatal(err)
	}
	if total != 1 || points[0].Outcome != recovery.OutcomeSuccess {
		t.Fatalf("stored %d points %+v, want the one finished backup", total, points)
	}
}
