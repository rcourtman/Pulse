package store

import (
	"context"
	"path/filepath"
	"testing"
	"time"

	"github.com/rcourtman/pulse-go-rewrite/internal/operationaltrust"
	"github.com/rcourtman/pulse-go-rewrite/internal/recovery"
)

// Polling writes only the backups that changed, so a restore point pruned for
// its age while the server still lists it would not come back.
func TestStoreRetentionKeepsOldBackupsTheServerStillLists(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	now := time.Now().UTC().Truncate(time.Millisecond)
	old := now.Add(-100 * 24 * time.Hour)

	for _, tc := range []struct {
		name         string
		completeness recovery.ProtectionHistoryCompleteness
		observedAt   time.Time
		writtenAt    time.Time
		want         bool
	}{
		// Complete reads reconcile away what they no longer list, and do not
		// rewrite unchanged rows.
		{"complete reads", recovery.ProtectionHistoryComplete, now, old, true},
		// Partial reads cannot remove rows, so each row needs its own renewal.
		{"partial reads, still listed", recovery.ProtectionHistoryPartial, now, now, true},
		{"partial reads, no longer listed", recovery.ProtectionHistoryPartial, now, old, false},
		{"connection no longer read", recovery.ProtectionHistoryComplete, old, now, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			s, err := Open(filepath.Join(t.TempDir(), "recovery.db"))
			if err != nil {
				t.Fatal(err)
			}
			t.Cleanup(func() { _ = s.Close() })
			s.lastPrune = time.Now().UTC()

			point := func(id string, kind recovery.Kind, at time.Time) recovery.RecoveryPoint {
				return recovery.RecoveryPoint{
					ID: id, Provider: recovery.ProviderProxmoxPVE, Kind: kind, Mode: recovery.ModeLocal,
					Outcome: recovery.OutcomeSuccess, CompletedAt: &at, SubjectResourceID: "vm-100",
					Details: map[string]any{"instance": "site"},
				}
			}
			if err := s.UpsertPoints(ctx, []recovery.RecoveryPoint{
				point("pve-backup:monthly", recovery.KindBackup, old),
				point("pve-task:old-job", recovery.KindOther, old),
			}); err != nil {
				t.Fatal(err)
			}
			if _, err := s.db.Exec("UPDATE recovery_points SET updated_at_ms = ?", tc.writtenAt.UnixMilli()); err != nil {
				t.Fatal(err)
			}
			observation, err := recovery.NewProtectionProviderObservation(
				recovery.ProviderProxmoxPVE, "pve-backup-enumeration", "site", recovery.OutcomeSuccess,
				tc.completeness, operationaltrust.EvidencePermissionsSufficient, false, tc.observedAt, tc.observedAt, nil,
			)
			if err != nil {
				t.Fatal(err)
			}
			if err := s.UpsertProtectionProviderObservations(ctx, []recovery.ProtectionProviderObservation{observation}); err != nil {
				t.Fatal(err)
			}

			// An hour later, any other write prunes.
			s.lastPrune = time.Time{}
			if err := s.UpsertPoints(ctx, []recovery.RecoveryPoint{point("pve-snapshot:new", recovery.KindSnapshot, now)}); err != nil {
				t.Fatal(err)
			}

			points, _, err := s.ListPoints(ctx, recovery.ListPointsOptions{Limit: 10})
			if err != nil {
				t.Fatal(err)
			}
			got := map[string]bool{}
			for _, p := range points {
				got[p.ID] = true
			}
			if got["pve-backup:monthly"] != tc.want {
				t.Errorf("old backup kept = %v, want %v", got["pve-backup:monthly"], tc.want)
			}
			if got["pve-task:old-job"] {
				t.Error("old task record outlived retention")
			}
		})
	}
}
