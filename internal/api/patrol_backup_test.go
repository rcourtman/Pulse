package api

import (
	"testing"
	"time"

	"github.com/rcourtman/pulse-go-rewrite/internal/config"
	"github.com/rcourtman/pulse-go-rewrite/internal/recovery"
	recoverymanager "github.com/rcourtman/pulse-go-rewrite/internal/recovery/manager"
)

// Patrol hears about a failed backup from the same history that Alerts reads.
func TestPatrolReadsBackupPosturesFromTheHistory(t *testing.T) {
	manager := recoverymanager.New(config.NewMultiTenantPersistence(t.TempDir()))
	store, err := manager.StoreForOrg("default")
	if err != nil {
		t.Fatal(err)
	}
	good, failed := time.Now().UTC().Add(-26*time.Hour), time.Now().UTC().Add(-2*time.Hour)
	point := func(id string, outcome recovery.Outcome, at time.Time) recovery.RecoveryPoint {
		return recovery.RecoveryPoint{
			ID: id, Provider: recovery.ProviderProxmoxPBS, Kind: recovery.KindBackup, Mode: recovery.ModeRemote,
			Outcome: outcome, StartedAt: &at, CompletedAt: &at, SubjectResourceID: "system-container-1", ProviderScope: "pbs-1",
		}
	}
	if err := store.UpsertPoints(t.Context(), []recovery.RecoveryPoint{
		point("good", recovery.OutcomeSuccess, good), point("failed", recovery.OutcomeFailed, failed),
	}); err != nil {
		t.Fatal(err)
	}
	postures, complete := NewAttentionHandlers(nil, manager).patrolBackupPostures("default")(t.Context(), []string{"system-container-1"})
	posture := postures["system-container-1"]
	if !complete || posture.LastSuccessfulPointAt == nil || posture.LastAttemptAt == nil || !posture.LastAttemptAt.After(*posture.LastSuccessfulPointAt) {
		t.Fatalf("complete %v, posture %+v", complete, posture)
	}
	if _, complete := (&AttentionHandlers{}).patrolBackupPostures("default")(t.Context(), []string{"system-container-1"}); complete {
		t.Fatal("no history counts as nothing wrong")
	}
}
