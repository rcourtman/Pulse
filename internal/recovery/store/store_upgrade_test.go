package store

import (
	"context"
	"path/filepath"
	"slices"
	"testing"
	"time"

	"github.com/rcourtman/pulse-go-rewrite/internal/recovery"
	"github.com/rcourtman/pulse-go-rewrite/pkg/db"
)

// The first release that recorded recovery points had these columns. Every
// column added since has to be added to an existing database too: one that is
// only in CREATE TABLE works on new installations and fails on upgraded ones.
func TestStore_OpenUpgradesTheFirstSchema(t *testing.T) {
	t.Parallel()
	original := []string{
		"id", "provider", "kind", "mode", "outcome", "started_at_ms", "completed_at_ms", "size_bytes", "verified",
		"encrypted", "immutable", "subject_resource_id", "repository_resource_id", "subject_ref_json",
		"repository_ref_json", "details_json", "created_at_ms", "updated_at_ms",
	}
	path := filepath.Join(t.TempDir(), "recovery.db")
	open := func() *Store {
		t.Helper()
		store, err := Open(path)
		if err != nil {
			t.Fatal(err)
		}
		return store
	}
	columns := func(list func(string) (names []string)) []string {
		return list(`SELECT name FROM pragma_table_info('recovery_points')`)
	}

	store := open()
	at := time.Now().Add(-time.Hour).UTC().Truncate(time.Second)
	point := recovery.RecoveryPoint{
		ID: "pve-backup:before-upgrade", Provider: recovery.ProviderProxmoxPVE, Kind: recovery.KindBackup, Mode: recovery.ModeLocal,
		Outcome: recovery.OutcomeSuccess, CompletedAt: &at, SubjectResourceID: "vm-100",
		SubjectRef: &recovery.ExternalRef{Type: "proxmox-vm", Name: "web", ID: "100"},
	}
	if err := store.UpsertPoints(context.Background(), []recovery.RecoveryPoint{point}); err != nil {
		t.Fatal(err)
	}
	if err := store.Close(); err != nil {
		t.Fatal(err)
	}

	// Take the database back to the first schema.
	raw, err := db.OpenSQLite(path)
	if err != nil {
		t.Fatal(err)
	}
	list := func(query string) (names []string) {
		t.Helper()
		rows, err := raw.Query(query)
		if err != nil {
			t.Fatal(err)
		}
		defer rows.Close()
		for rows.Next() {
			var name string
			if err := rows.Scan(&name); err != nil {
				t.Fatal(err)
			}
			names = append(names, name)
		}
		return names
	}
	current := columns(list)
	for _, index := range list(`SELECT name FROM sqlite_master WHERE type = 'index' AND tbl_name = 'recovery_points' AND sql IS NOT NULL`) {
		if _, err := raw.Exec(`DROP INDEX ` + index); err != nil {
			t.Fatal(err)
		}
	}
	for _, column := range current {
		if !slices.Contains(original, column) {
			if _, err := raw.Exec(`ALTER TABLE recovery_points DROP COLUMN ` + column); err != nil {
				t.Fatal(err)
			}
		}
	}
	if err := raw.Close(); err != nil {
		t.Fatal(err)
	}

	store = open()
	defer store.Close()
	points, _, err := store.ListPoints(context.Background(), recovery.ListPointsOptions{Page: 1, Limit: 10})
	if err != nil || len(points) != 1 || points[0].ID != point.ID {
		t.Fatalf("after the upgrade the store lists %+v, %v", points, err)
	}
	if raw, err = db.OpenSQLite(path); err != nil {
		t.Fatal(err)
	}
	defer raw.Close()
	upgraded := columns(list)
	for _, column := range current {
		if !slices.Contains(upgraded, column) {
			t.Errorf("column %s is missing after the upgrade", column)
		}
	}
}

// Once a PBS server is connected directly, its backups as seen through Proxmox
// VE are dropped. Backups on the VE storage itself are the only record of those.
func TestStore_PurgeStalePVEPBSBackupsKeepsLocalBackups(t *testing.T) {
	t.Parallel()
	store, err := Open(filepath.Join(t.TempDir(), "recovery.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()
	at := time.Now().Add(-time.Hour)
	point := func(id string, provider recovery.Provider, details map[string]any) recovery.RecoveryPoint {
		return recovery.RecoveryPoint{
			ID: id, Provider: provider, Kind: recovery.KindBackup, Mode: recovery.ModeLocal, Outcome: recovery.OutcomeSuccess,
			CompletedAt: &at, SubjectResourceID: "vm-100", Details: details,
		}
	}
	if err := store.UpsertPoints(context.Background(), []recovery.RecoveryPoint{
		point("pve-backup:through-ve", recovery.ProviderProxmoxPVE, map[string]any{"isPBS": true}),
		point("pve-backup:local", recovery.ProviderProxmoxPVE, map[string]any{"isPBS": false}),
		point("pve-backup:no-details", recovery.ProviderProxmoxPVE, nil),
		point("pbs-backup:direct", recovery.ProviderProxmoxPBS, map[string]any{"isPBS": true}),
	}); err != nil {
		t.Fatal(err)
	}

	if err := store.PurgeStalePVEPBSBackups(context.Background()); err != nil {
		t.Fatal(err)
	}

	points, _, err := store.ListPoints(context.Background(), recovery.ListPointsOptions{Page: 1, Limit: 10})
	if err != nil {
		t.Fatal(err)
	}
	var left []string
	for _, p := range points {
		left = append(left, p.ID)
	}
	slices.Sort(left)
	if want := []string{"pbs-backup:direct", "pve-backup:local", "pve-backup:no-details"}; !slices.Equal(left, want) {
		t.Fatalf("left %v, want %v", left, want)
	}
}
