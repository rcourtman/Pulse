package monitoring

import (
	"context"
	"testing"
	"time"

	"github.com/rcourtman/pulse-go-rewrite/internal/config"
	"github.com/stretchr/testify/require"
)

// A loop that outlasts the shutdown wait stops the reload, but it finishes
// soon afterwards. Monitoring must come back then without a second request.
func TestReloadRecoversOnceASlowMonitoringLoopHasStopped(t *testing.T) {
	t.Setenv("PULSE_DATA_DIR", t.TempDir())
	previous := tenantMonitorShutdownTimeout
	tenantMonitorShutdownTimeout = 20 * time.Millisecond
	t.Cleanup(func() { tenantMonitorShutdownTimeout = previous })

	cfg, err := config.LoadWithoutLoggingInit()
	require.NoError(t, err)
	rm, err := NewReloadableMonitor(cfg, config.NewMultiTenantPersistence(cfg.DataPath), nil)
	require.NoError(t, err)
	ctx, cancel := context.WithCancel(context.Background())
	// Run the watcher here rather than through Start so the test can wait for
	// it to exit before the shutdown timeout is restored.
	rm.parentCtx = ctx
	watcherDone := make(chan struct{})
	go func() {
		defer close(watcherDone)
		rm.watchReload(ctx)
	}()
	defer func() {
		cancel()
		<-watcherDone
		tenantMonitorShutdownTimeout = 30 * time.Second
		rm.Stop()
	}()

	recovered := make(chan struct{})
	rm.SetRecoveredHook(func() { close(recovered) })
	retired := rm.GetMultiTenantMonitor()
	release := holdReloadTenantLifetime(retired)
	defer release()

	require.ErrorContains(t, rm.Reload(), "monitoring loop has not stopped")
	require.Nil(t, rm.GetMonitor(), "the retired runtime must stay closed while its loop runs")

	release()
	require.Eventually(t, func() bool { return rm.GetMonitor() != nil }, 10*time.Second, 50*time.Millisecond,
		"monitoring never came back after the slow loop stopped")
	waitForSignal(t, recovered, 5*time.Second, "holders of the previous monitor were not refreshed")
	require.NotSame(t, retired, rm.GetMultiTenantMonitor())
}
