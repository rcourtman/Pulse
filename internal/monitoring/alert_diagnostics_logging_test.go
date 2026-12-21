package monitoring

import (
	"bytes"
	"context"
	"os"
	"path/filepath"
	"sync"
	"testing"
	"time"

	"github.com/rcourtman/pulse-go-rewrite/internal/ai/memory"
	"github.com/rcourtman/pulse-go-rewrite/internal/alerts"
	"github.com/rcourtman/pulse-go-rewrite/internal/alerts/eventlog"
	"github.com/rcourtman/pulse-go-rewrite/internal/recovery"
	recoverymanager "github.com/rcourtman/pulse-go-rewrite/internal/recovery/manager"
	"github.com/rcourtman/pulse-go-rewrite/internal/unifiedresources"
	"github.com/rs/zerolog"
	"github.com/stretchr/testify/require"
)

func TestBackupAlertEvaluationLogDoesNotHideAlertOrHoldLock(t *testing.T) {
	m, mtp := backupEvaluationMonitor(t)
	m.recoveryManager = recoverymanager.New(nil)

	entered, release, done := make(chan struct{}), make(chan struct{}), make(chan struct{})
	var enterOnce, releaseOnce sync.Once
	unblock := func() { releaseOnce.Do(func() { close(release) }) }
	defer setPackageTestLogOutput(t, pollRecoveryWriter(func(p []byte) (int, error) {
		if bytes.Contains(p, []byte(`"message":"Failed to list recovery rollups for backup alerts"`)) {
			enterOnce.Do(func() { close(entered) })
			<-release
		}
		return len(p), nil
	}), zerolog.WarnLevel)()

	go func() {
		defer close(done)
		m.checkBackupAlerts(context.Background())
	}()
	defer func() {
		unblock()
		<-done
	}()

	select {
	case <-entered:
	case <-time.After(5 * time.Second):
		t.Fatal("backup alert failure did not reach its warning diagnostic")
	}

	// While the warning sink is stalled, the evaluation-unavailable alert must
	// already be active and the evaluation lock must already be released so a
	// subsequent evaluation can run and recover once storage is readable again.
	self, _ := backupEvaluationAlerts(t, m)
	require.NotNil(t, self, "backup evaluation outage alert must be raised before writing the warning log")
	require.True(t, m.backupAlertEvalMu.TryLock(), "backup evaluation warning must not hold backupAlertEvalMu")
	m.backupAlertEvalMu.Unlock()

	m.recoveryManager = recoverymanager.New(mtp)
	store, err := m.recoveryManager.StoreForOrg("default")
	require.NoError(t, err)
	defer store.Close()
	require.NoError(t, store.UpsertPoints(context.Background(), []recovery.RecoveryPoint{backupEvaluationPoint(time.Now().UTC())}))

	m.checkBackupAlerts(context.Background())
	recovered, ages := backupEvaluationAlerts(t, m)
	require.Nil(t, recovered, "subsequent backup evaluation must clear the outage alert even while an earlier warning log is blocked")
	require.Zero(t, ages)
}

func TestAlertLifecycleProjectionReplayLogDoesNotHoldReplayLock(t *testing.T) {
	t.Run("completion diagnostic", func(t *testing.T) {
		am := alerts.NewManagerWithDataDir(t.TempDir(), alerts.WithoutPersistedAlertRestore())
		t.Cleanup(am.Stop)
		importReplaySnapshots(t, am, shutdownHistorySnapshots())

		store := unifiedresources.NewMemoryStore()
		adapter := unifiedresources.NewMonitorAdapter(unifiedresources.NewRegistry(store))
		incidents := memory.NewIncidentStore(memory.IncidentStoreConfig{})
		incidents.SetResourceTimelineStore(adapter)
		m := &Monitor{
			alertManager:  am,
			resourceStore: adapter,
			incidentStore: incidents,
		}

		entered, release, done := make(chan struct{}), make(chan struct{}), make(chan struct{})
		var enterOnce, releaseOnce sync.Once
		unblock := func() { releaseOnce.Do(func() { close(release) }) }
		defer setPackageTestLogOutput(t, pollRecoveryWriter(func(p []byte) (int, error) {
			if bytes.Contains(p, []byte(`"message":"alert lifecycle projection replay completed"`)) {
				enterOnce.Do(func() { close(entered) })
				<-release
			}
			return len(p), nil
		}), zerolog.InfoLevel)()

		go func() {
			defer close(done)
			m.replayAlertLifecycleProjections(context.Background())
		}()
		defer func() {
			unblock()
			<-done
		}()

		select {
		case <-entered:
		case <-time.After(5 * time.Second):
			t.Fatal("replay completion did not reach its info diagnostic")
		}

		require.Positive(t, am.LifecycleProjectionWatermark(alertLifecycleProjectionConsumer),
			"watermark must be persisted before writing the completion diagnostic")
		require.True(t, m.alertProjectionReplayMu.TryLock(), "replay completion log must not hold alertProjectionReplayMu")
		m.alertProjectionReplayMu.Unlock()

		// A follow-up replay pass must proceed without waiting on the blocked sink.
		nextDone := make(chan struct{})
		go func() {
			defer close(nextDone)
			m.replayAlertLifecycleProjections(context.Background())
		}()
		select {
		case <-nextDone:
		case <-time.After(5 * time.Second):
			t.Fatal("subsequent replay pass blocked behind completion diagnostic")
		}
	})

	t.Run("error diagnostic", func(t *testing.T) {
		am := alerts.NewManagerWithDataDir(t.TempDir(), alerts.WithoutPersistedAlertRestore())
		t.Cleanup(am.Stop)
		store, err := eventlog.Open(t.TempDir())
		require.NoError(t, err)
		am.SetEventLog(store)
		store.Close()

		m := &Monitor{alertManager: am}

		entered, release, done := make(chan struct{}), make(chan struct{}), make(chan struct{})
		var enterOnce, releaseOnce sync.Once
		unblock := func() { releaseOnce.Do(func() { close(release) }) }
		defer setPackageTestLogOutput(t, pollRecoveryWriter(func(p []byte) (int, error) {
			if bytes.Contains(p, []byte(`"message":"failed to replay canonical alert lifecycle projections"`)) {
				enterOnce.Do(func() { close(entered) })
				<-release
			}
			return len(p), nil
		}), zerolog.ErrorLevel)()

		go func() {
			defer close(done)
			m.replayAlertLifecycleProjections(context.Background())
		}()
		defer func() {
			unblock()
			<-done
		}()

		select {
		case <-entered:
		case <-time.After(5 * time.Second):
			t.Fatal("replay failure did not reach its error diagnostic")
		}

		require.True(t, m.alertProjectionReplayMu.TryLock(), "replay error log must not hold alertProjectionReplayMu")
		m.alertProjectionReplayMu.Unlock()
	})
}

func TestDeadManPersistenceAlertRaisedBeforeBlockedLog(t *testing.T) {
	unwritableStatePath := func(t *testing.T) string {
		t.Helper()
		blocker := filepath.Join(t.TempDir(), "blocked-alerts-dir")
		require.NoError(t, os.WriteFile(blocker, []byte("not-a-directory"), 0o600))
		return filepath.Join(blocker, "deadman-state.json")
	}

	t.Run("checkpoint write", func(t *testing.T) {
		manager := alerts.NewManagerWithDataDir(t.TempDir(), alerts.WithoutPersistedAlertRestore())
		t.Cleanup(manager.Stop)
		d := newDeadManRuntime(t.TempDir())
		d.statePath = unwritableStatePath(t)

		entered, release, done := make(chan struct{}), make(chan struct{}), make(chan struct{})
		var enterOnce, releaseOnce sync.Once
		unblock := func() { releaseOnce.Do(func() { close(release) }) }
		defer setPackageTestLogOutput(t, pollRecoveryWriter(func(p []byte) (int, error) {
			if bytes.Contains(p, []byte(`"message":"failed to persist dead-man restart state"`)) {
				enterOnce.Do(func() { close(entered) })
				<-release
			}
			return len(p), nil
		}), zerolog.ErrorLevel)()

		go func() {
			defer close(done)
			d.writeCheckpoint()
		}()
		defer func() {
			unblock()
			<-done
		}()

		select {
		case <-entered:
		case <-time.After(5 * time.Second):
			t.Fatal("checkpoint persistence failure did not reach its error diagnostic")
		}

		d.alertProjection.drain(manager)
		require.True(t, hasActiveSystemAlert(manager, alerts.DeadManStateAlertType),
			"dead-man state alert must be queued before writing the persistence error log")
	})

	t.Run("stop write", func(t *testing.T) {
		manager := alerts.NewManagerWithDataDir(t.TempDir(), alerts.WithoutPersistedAlertRestore())
		t.Cleanup(manager.Stop)
		d := newDeadManRuntime(t.TempDir())
		d.statePath = unwritableStatePath(t)
		d.initialized = true
		d.persisted.Enabled = true

		entered, release, done := make(chan struct{}), make(chan struct{}), make(chan struct{})
		var enterOnce, releaseOnce sync.Once
		unblock := func() { releaseOnce.Do(func() { close(release) }) }
		defer setPackageTestLogOutput(t, pollRecoveryWriter(func(p []byte) (int, error) {
			if bytes.Contains(p, []byte(`"message":"failed to persist dead-man restart state"`)) {
				enterOnce.Do(func() { close(entered) })
				<-release
			}
			return len(p), nil
		}), zerolog.ErrorLevel)()

		go func() {
			defer close(done)
			d.stop(time.Now().UTC(), manager)
		}()
		defer func() {
			unblock()
			<-done
		}()

		select {
		case <-entered:
		case <-time.After(5 * time.Second):
			t.Fatal("shutdown persistence failure did not reach its error diagnostic")
		}

		require.True(t, hasActiveSystemAlert(manager, alerts.DeadManStateAlertType),
			"dead-man state alert must be raised before writing the shutdown persistence error log")
	})
}
