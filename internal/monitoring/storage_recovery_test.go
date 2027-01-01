package monitoring

import (
	"context"
	"database/sql"
	"os"
	"path/filepath"
	"sync/atomic"
	"testing"
	"time"

	"github.com/stretchr/testify/require"

	"github.com/rcourtman/pulse-go-rewrite/internal/alerts"
	"github.com/rcourtman/pulse-go-rewrite/internal/config"
)

// A full or locked disk at startup kept metrics history and notifications off
// until someone restarted Pulse.
func TestStorageThatFailedAtStartupIsOpenedLater(t *testing.T) {
	dir := t.TempDir()
	t.Setenv("PULSE_DATA_DIR", dir)
	// A directory in place of each file fails as an unusable disk does.
	blocked := []string{filepath.Join(dir, "metrics.db"), filepath.Join(dir, "notification_queue.db")}
	for _, path := range blocked {
		require.NoError(t, os.MkdirAll(filepath.Join(path, "x"), 0o700))
	}
	cfg, err := config.LoadWithoutLoggingInit()
	require.NoError(t, err)
	rm, err := NewReloadableMonitor(cfg, config.NewMultiTenantPersistence(dir), nil)
	require.NoError(t, err)
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	rm.Start(ctx)
	defer rm.Stop()

	first := rm.GetMonitor()
	require.NotNil(t, first)
	require.Nil(t, first.GetMetricsStore())
	require.True(t, first.notificationStorageMissing())

	var reloads atomic.Int32
	go rm.recoverStorage(ctx, func() error {
		reloads.Add(1)
		err := rm.Reload()
		rm.GetMonitor()
		return err
	}, 10*time.Millisecond)
	time.Sleep(200 * time.Millisecond)
	require.Zero(t, reloads.Load(), "monitoring must not be interrupted while the files are unusable")

	for _, path := range blocked {
		require.NoError(t, os.RemoveAll(path))
	}
	require.Eventually(t, func() bool {
		m := rm.GetMonitor()
		return m != nil && m != first && m.GetMetricsStore() != nil && !m.notificationStorageMissing()
	}, 20*time.Second, 20*time.Millisecond)
	settled := reloads.Load()
	time.Sleep(200 * time.Millisecond)
	require.Equal(t, settled, reloads.Load(), "no more reloads once everything is open")
}

func TestLockedMetricsHistoryIsNotReadyYet(t *testing.T) {
	dir := t.TempDir()
	m := startedMonitor(t, dir)
	require.NoError(t, m.metricsStore.Close())
	m.metricsStoreErr = context.DeadlineExceeded
	lock, err := sql.Open("sqlite", filepath.Join(dir, "metrics.db"))
	require.NoError(t, err)
	defer lock.Close()
	lock.SetMaxOpenConns(1)
	_, err = lock.Exec("PRAGMA locking_mode=EXCLUSIVE; BEGIN EXCLUSIVE")
	require.NoError(t, err)
	require.Error(t, m.probeStartupStorage())
	_, err = lock.Exec("ROLLBACK")
	require.NoError(t, err)
	require.NoError(t, lock.Close())
	require.NoError(t, m.probeStartupStorage())
}

// Putting the file back is enough. The defaults Pulse saves meanwhile are not a
// reason to reload.
func TestRestoredAlertSettingsAreLoaded(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "alerts.json")
	require.NoError(t, os.WriteFile(path, nil, 0o600))
	m := startedMonitor(t, dir)
	require.True(t, m.startupStorageMissing())
	require.Error(t, m.probeStartupStorage())

	settings := m.alertManager.GetConfig()
	require.NoError(t, m.configPersist.SaveAlertConfig(settings))
	require.Error(t, m.probeStartupStorage())

	settings.ActivationState = alerts.ActivationActive
	require.NoError(t, m.configPersist.SaveAlertConfig(settings))
	require.NoError(t, m.probeStartupStorage())
}
