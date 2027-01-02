package store

import (
	"context"
	"path/filepath"
	"testing"
	"time"

	"github.com/rcourtman/pulse-go-rewrite/internal/recovery"
	"github.com/rcourtman/pulse-go-rewrite/internal/recovery/model"
	"github.com/stretchr/testify/require"
)

func openGapRecovery(t *testing.T, path string) *Store {
	t.Helper()
	s, err := Open(path)
	require.NoError(t, err)
	t.Cleanup(func() { _ = s.Close() })
	return s
}

func gapCollection(instance string, at time.Time, complete bool) model.BackupHistoryCollection {
	return model.BackupHistoryCollection{Provider: recovery.ProviderProxmoxPVE, Instance: instance, ObservedAt: at, Complete: complete, Reason: "collection_failed", MaxGap: 5 * time.Minute}
}

func gapBackupTask(id, instance string, started time.Time, finished *time.Time, outcome recovery.Outcome) recovery.RecoveryPoint {
	return recovery.RecoveryPoint{ID: "pve-task:" + id, Provider: recovery.ProviderProxmoxPVE, Kind: recovery.KindOther, Mode: recovery.ModeLocal,
		Outcome: outcome, StartedAt: &started, CompletedAt: finished, Details: map[string]any{"instance": instance}}
}

// One Proxmox connection failing, or being added later, must not change what
// Pulse says it knows about the backups of another.
func TestBackupCoverageOfOneConnectionIgnoresTheOthers(t *testing.T) {
	ctx := context.Background()
	path := filepath.Join(t.TempDir(), "recovery.db")
	s := openGapRecovery(t, path)
	at := time.Now().UTC().Add(-time.Hour).Truncate(time.Millisecond)
	for minute := range 5 {
		now := at.Add(time.Duration(minute) * time.Minute)
		require.NoError(t, s.RecordBackupHistory(ctx, nil, []model.BackupHistoryCollection{gapCollection("steady", now, true)}))
		require.NoError(t, s.RecordBackupHistory(ctx, nil, []model.BackupHistoryCollection{gapCollection("flaky", now, minute != 2 && minute != 4)}))
	}
	require.NoError(t, s.Close())
	s = openGapRecovery(t, path)

	coverage, err := s.BackupHistoryCoverage(ctx, at, at.Add(time.Hour))
	require.NoError(t, err)
	spans := map[string][][2]time.Duration{}
	for _, interval := range coverage.Intervals {
		spans[interval.Instance] = append(spans[interval.Instance], [2]time.Duration{interval.Start.Sub(at), interval.End.Sub(at)})
	}
	require.Equal(t, map[string][][2]time.Duration{
		"steady": {{0, 4 * time.Minute}},
		"flaky":  {{0, time.Minute}, {3 * time.Minute, 3 * time.Minute}},
	}, spans)
	reasons := map[string]string{}
	for _, source := range coverage.Sources {
		require.Equal(t, source.Instance == "steady", source.Complete)
		reasons[source.Instance] = source.Reason
	}
	require.Equal(t, map[string]string{"steady": "", "flaky": "collection_failed"}, reasons)
}

// If a batch of job results is refused, Pulse must not claim it has complete
// history for that time: the report would show no failures instead of a gap.
func TestRefusedBackupResultsDoNotCountAsCoverage(t *testing.T) {
	ctx := context.Background()
	at := time.Now().UTC().Add(-time.Hour)
	good := gapBackupTask("good", "site", at, &at, recovery.OutcomeSuccess)
	otherConnection := gapBackupTask("other", "elsewhere", at, &at, recovery.OutcomeFailed)
	restorePoint := gapBackupTask("artifact", "site", at, &at, recovery.OutcomeSuccess)
	restorePoint.Kind = recovery.KindBackup
	inventory := gapBackupTask("listed", "site", at, &at, recovery.OutcomeSuccess)
	inventory.ID = "pve-backup:listed"

	s := openGapRecovery(t, filepath.Join(t.TempDir(), "recovery.db"))
	for name, bad := range map[string]recovery.RecoveryPoint{"another connection": otherConnection, "a restore point": restorePoint, "an inventory entry": inventory} {
		t.Run(name, func(t *testing.T) {
			err := s.RecordBackupHistory(ctx, []recovery.RecoveryPoint{good, bad}, []model.BackupHistoryCollection{gapCollection("site", at, true)})
			require.Error(t, err)
			points, coverage, err := s.BackupHealthHistory(ctx, at.Add(-time.Hour), time.Now())
			require.NoError(t, err)
			require.Empty(t, points)
			require.Empty(t, coverage.Sources)
			require.Empty(t, coverage.Intervals)
		})
	}
}

// Stored history is trimmed to the retention period. The recent part, and a
// job that ran long ago but only finished recently, must stay.
func TestBackupHistoryRetentionDropsOnlyExpiredRecords(t *testing.T) {
	ctx := context.Background()
	path := filepath.Join(t.TempDir(), "recovery.db")
	s := openGapRecovery(t, path)
	now := time.Now().UTC().Truncate(time.Millisecond)
	expired, recent := now.Add(-91*24*time.Hour), now.Add(-89*24*time.Hour)
	require.NoError(t, s.RecordBackupHistory(ctx, []recovery.RecoveryPoint{
		gapBackupTask("expired", "site", expired.Add(-time.Hour), &expired, recovery.OutcomeSuccess),
		gapBackupTask("recent", "site", recent.Add(-time.Hour), &recent, recovery.OutcomeFailed),
		gapBackupTask("long", "site", expired, &recent, recovery.OutcomeSuccess),
	}, []model.BackupHistoryCollection{gapCollection("site", expired, true)}))
	require.NoError(t, s.RecordBackupHistory(ctx, nil, []model.BackupHistoryCollection{gapCollection("site", recent, true)}))
	require.NoError(t, s.Close())

	// Trimming runs with the first write after a restart.
	s = openGapRecovery(t, path)
	require.NoError(t, s.RecordBackupHistory(ctx, []recovery.RecoveryPoint{
		gapBackupTask("today", "site", now.Add(-time.Minute), &now, recovery.OutcomeSuccess),
	}, []model.BackupHistoryCollection{gapCollection("site", now, true)}))

	points, total, err := s.ListPoints(ctx, recovery.ListPointsOptions{Kind: recovery.KindOther})
	require.NoError(t, err)
	ids := make([]string, 0, total)
	for _, point := range points {
		ids = append(ids, point.ID)
	}
	require.ElementsMatch(t, []string{"pve-task:recent", "pve-task:long", "pve-task:today"}, ids)
	coverage, err := s.BackupHistoryCoverage(ctx, now.AddDate(-1, 0, 0), now)
	require.NoError(t, err)
	starts := make([]time.Time, 0, 2)
	for _, interval := range coverage.Intervals {
		starts = append(starts, interval.Start)
	}
	require.Equal(t, []time.Time{recent, now}, starts)
}
