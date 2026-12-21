package monitoring

import (
	"context"
	"sync"
	"testing"
	"testing/synctest"
	"time"

	"github.com/rcourtman/pulse-go-rewrite/internal/config"
	"github.com/stretchr/testify/require"
)

// A synthetic tenant completion channel isolates the reload's real drain
// boundary from provider latency and background persistence.
func holdReloadTenantLifetime(m *MultiTenantMonitor) func() {
	done := make(chan struct{})
	m.mu.Lock()
	m.tenantDone["default"] = done
	m.mu.Unlock()
	return sync.OnceFunc(func() { close(done) })
}

func TestReloadPublishesReplacementAsSoonAsTenantDrains(t *testing.T) {
	t.Setenv("PULSE_DATA_DIR", t.TempDir())
	synctest.Test(t, func(t *testing.T) {
		cfg, err := config.LoadWithoutLoggingInit()
		require.NoError(t, err)
		rm, err := NewReloadableMonitor(cfg, nil, nil)
		require.NoError(t, err)
		ctx, cancel := context.WithCancel(t.Context())
		rm.Start(ctx)
		defer rm.Stop()
		defer cancel()

		old := rm.GetMultiTenantMonitor()
		release := holdReloadTenantLifetime(old)
		defer release()
		reloaded := make(chan error, 1)
		go func() { reloaded <- rm.Reload() }()

		<-old.globalCtx.Done()
		time.Sleep(250 * time.Millisecond)
		synctest.Wait()
		require.Empty(t, reloaded, "the replacement must not publish while the old tenant owns work")

		releasedAt := time.Now()
		release()
		synctest.Wait()
		select {
		case err := <-reloaded:
			require.NoError(t, err)
		default:
			t.Error("reload still blocked after tenant drain with no other work outstanding")
			require.NoError(t, <-reloaded)
		}
		t.Logf("elapsed from confirmed tenant drain to reload completion: %v", time.Since(releasedAt))
		require.Equal(t, time.Duration(0), time.Since(releasedAt), "do not wait for a timer after the drain")
		require.NotSame(t, old, rm.GetMultiTenantMonitor())
		require.Same(t, cfg, rm.GetConfig())
	})
}
