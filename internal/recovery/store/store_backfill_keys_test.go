package store

import (
	"context"
	"path/filepath"
	"testing"
	"time"

	"github.com/rcourtman/pulse-go-rewrite/internal/recovery"
	"github.com/rcourtman/pulse-go-rewrite/internal/unifiedresources"
)

// Releases before v6.2 linked a Proxmox guest by a node-scoped resource ID. A history
// longer than one backfill page must still move onto the current ID completely:
// rows left behind are a second bucket for the same guest, which protection
// posture cannot store.
func TestStore_OpenRekeysGuestHistoryLongerThanOnePage(t *testing.T) {
	t.Parallel()

	ctx := context.Background()
	dbPath := filepath.Join(t.TempDir(), "recovery.db")
	store, err := Open(dbPath)
	if err != nil {
		t.Fatalf("Open() error = %v", err)
	}

	const sourceID = "lab:pve1:100"
	legacyRID := unifiedresources.SourceSpecificID(unifiedresources.ResourceTypeVM, unifiedresources.SourceProxmox, sourceID)
	currentRID := unifiedresources.ProxmoxGuestCanonicalID(unifiedresources.ResourceTypeVM, "lab", 100)
	if legacyRID == currentRID {
		t.Fatal("legacy and current guest IDs are equal")
	}

	completed := time.Now().UTC().Add(-time.Hour).Truncate(time.Millisecond)
	if _, err := store.db.ExecContext(ctx, `
		WITH RECURSIVE n(i) AS (SELECT 1 UNION ALL SELECT i + 1 FROM n WHERE i < 5200)
		INSERT INTO recovery_points (
			id, provider, kind, mode, outcome, started_at_ms, completed_at_ms,
			provider_scope, subject_key, subject_resource_id, subject_ref_json,
			details_json, created_at_ms, updated_at_ms
		)
		SELECT printf('pve-task:%05d', i), 'proxmox-pve', 'other', 'local', 'success', ?1 - i, ?1 - i,
			'lab', 'res:' || ?2, ?2, ?3, '{"instance":"lab","vmid":100}', ?1, ?1
		FROM n
	`, completed.UnixMilli(), legacyRID, `{"type":"proxmox-vm","namespace":"lab","name":"web","id":"`+sourceID+`","class":"pve1"}`); err != nil {
		t.Fatalf("insert legacy history: %v", err)
	}
	// A database from an older release has no record of a full pass.
	if _, err := store.db.ExecContext(ctx, "PRAGMA user_version = 0"); err != nil {
		t.Fatal(err)
	}
	if err := store.Close(); err != nil {
		t.Fatalf("Close() error = %v", err)
	}

	store, err = Open(dbPath)
	if err != nil {
		t.Fatalf("reopen error = %v", err)
	}
	defer store.Close()

	var legacyRows int
	if err := store.db.QueryRowContext(ctx, `
		SELECT COUNT(*) FROM recovery_points
		WHERE subject_key != 'res:' || ?1 OR subject_resource_id != ?1
	`, currentRID).Scan(&legacyRows); err != nil {
		t.Fatalf("count legacy rows: %v", err)
	}
	if legacyRows != 0 {
		t.Errorf("%d points kept the retired guest ID", legacyRows)
	}

	// The next starts need no second full pass, and change nothing.
	var version int
	if err := store.db.QueryRowContext(ctx, "PRAGMA user_version").Scan(&version); err != nil || version != subjectKeyDerivation {
		t.Errorf("user_version = %d, %v, want the full pass recorded", version, err)
	}
	var before, after int
	if err := store.db.QueryRowContext(ctx, "SELECT total_changes()").Scan(&before); err != nil {
		t.Fatal(err)
	}
	if err := store.backfillSubjectKeys(ctx, 5000); err != nil {
		t.Fatal(err)
	}
	if err := store.db.QueryRowContext(ctx, "SELECT total_changes()").Scan(&after); err != nil || after != before {
		t.Errorf("a repeated pass changed %d rows, %v", after-before, err)
	}

	if err := store.UpsertPoints(ctx, []recovery.RecoveryPoint{{
		ID:                "pve-backup:latest",
		Provider:          recovery.ProviderProxmoxPVE,
		Kind:              recovery.KindBackup,
		Mode:              recovery.ModeLocal,
		Outcome:           recovery.OutcomeSuccess,
		CompletedAt:       &completed,
		SubjectResourceID: currentRID,
		SubjectRef:        &recovery.ExternalRef{Type: "proxmox-vm", Namespace: "lab", Name: "web", ID: sourceID, Class: "pve1"},
		ProviderScope:     "lab",
	}}); err != nil {
		t.Errorf("UpsertPoints() after upgrade error = %v", err)
	}
}
