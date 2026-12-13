package monitoring

import (
	"bytes"
	"context"
	"testing"
	"testing/synctest"

	"github.com/rcourtman/pulse-go-rewrite/internal/config"
	"github.com/rs/zerolog"
	"github.com/stretchr/testify/require"
)

func TestReloadDiagnosticsDoNotHoldRuntimeOrResult(t *testing.T) {
	const startMessage = "performing full monitor reload"
	const successMessage = "monitor reloaded successfully"
	t.Setenv("PULSE_DATA_DIR", t.TempDir())

	for _, message := range []string{startMessage, successMessage} {
		t.Run(message, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				cfg, err := config.LoadWithoutLoggingInit()
				require.NoError(t, err)
				rm, err := NewReloadableMonitor(cfg, nil, nil)
				require.NoError(t, err)
				old := rm.GetMultiTenantMonitor()

				entered, release := make(chan struct{}), make(chan struct{})
				defer setPackageTestLogOutput(t, pollRecoveryWriter(func(p []byte) (int, error) {
					if bytes.Contains(p, []byte(message)) {
						close(entered)
						<-release
					}
					return len(p), nil
				}), zerolog.InfoLevel)()
				ctx, cancel := context.WithCancel(t.Context())
				rm.Start(ctx)
				defer func() {
					close(release)
					synctest.Wait()
					cancel()
					rm.Stop()
					synctest.Wait()
				}()

				result := make(chan error, 1)
				go func() { result <- rm.Reload() }()
				synctest.Wait()
				select {
				case <-entered:
				default:
					t.Fatal("reload did not reach the held diagnostic")
				}

				// Try rather than parking a test goroutine on a mutex held by
				// the writer. Once granted, use the ordinary runtime lookup.
				if !rm.mu.TryRLock() {
					t.Fatal("held reload diagnostic blocked runtime lookup")
				}
				rm.mu.RUnlock()
				current := rm.GetMultiTenantMonitor()

				if message == startMessage {
					require.Same(t, old, current, "a start log must run before retirement")
					require.NoError(t, old.globalCtx.Err(), "the current runtime must still be serving")
					require.Empty(t, result)
					return
				}
				require.NotSame(t, old, current, "the replacement must already be published")
				require.NoError(t, current.globalCtx.Err())
				select {
				case err := <-result:
					require.NoError(t, err)
				default:
					t.Fatal("completed reload still waiting to report its result")
				}
			})
		})
	}
}
