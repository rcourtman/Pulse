package monitoring

import (
	"context"
	"net/http"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
)

func TestDeadManSignalsWhileCheckpointIsBlocked(t *testing.T) {
	t.Parallel()
	start := time.Date(2026, 12, 5, 10, 0, 0, 0, time.UTC)
	const endpoint = "https://watchdog.example.com/ping/fixture"
	type signal struct{ method, path string }
	received := make(chan signal, 4)
	d := newDeadManTestRuntime(t, start, deadManRoundTripFunc(func(req *http.Request) (*http.Response, error) {
		received <- signal{req.Method, req.URL.Path}
		return deadManResponse(http.StatusOK, "OK"), nil
	}))
	d.interval = time.Hour // Send exact wakeups instead of racing a wall-clock timer.
	var elapsed, progress atomic.Int64
	d.now = func() time.Time { return start.Add(time.Duration(elapsed.Load())) }

	// Hold the real persistence serialization lock before the first
	// checkpoint; not even initialization can commit state until released.
	d.persistMu.Lock()
	var release sync.Once
	unblock := func() { release.Do(d.persistMu.Unlock) }
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	go func() {
		defer close(done)
		d.run(ctx, func() string { return endpoint }, func() time.Time {
			return start.Add(time.Duration(progress.Load()))
		}, nil)
	}()
	t.Cleanup(func() {
		cancel()
		unblock()
		<-done
	})

	expect := func(method, path, state string, lastSuccess time.Time) {
		t.Helper()
		select {
		case got := <-received:
			require.Equal(t, signal{method, path}, got)
		case <-time.After(2 * time.Second):
			t.Fatalf("external watchdog did not send %s %s while the checkpoint was blocked", method, path)
		}
		require.Eventually(t, func() bool {
			got := d.statusSnapshot()
			return got.State == state && got.LastSuccessAt != nil && got.LastSuccessAt.Equal(lastSuccess)
		}, 2*time.Second, time.Millisecond, "the status must reflect actual signal acceptance")
	}

	expect(http.MethodGet, "/ping/fixture", "healthy", start)
	elapsed.Store(int64(time.Minute))
	d.wake <- struct{}{}
	expect(http.MethodPost, "/ping/fixture/fail", "monitor_stalled", start)
	elapsed.Store(int64(2 * time.Minute))
	progress.Store(elapsed.Load())
	d.wake <- struct{}{}
	recoveredAt := start.Add(2 * time.Minute)
	expect(http.MethodGet, "/ping/fixture", "healthy", recoveredAt)

	cancel()
	select {
	case <-done:
		t.Fatal("watchdog released ownership while checkpoint writes were blocked")
	default:
	}
	unblock()
	<-done
	state, err := loadDeadManState(d.statePath)
	require.NoError(t, err)
	require.True(t, state.Enabled)
	require.True(t, state.LastHealthyAt.Equal(recoveredAt))
	require.True(t, state.LastSuccessfulPing.Equal(recoveredAt))

	stoppedAt := recoveredAt.Add(time.Second)
	d.stop(stoppedAt, nil)
	state, err = loadDeadManState(d.statePath)
	require.NoError(t, err)
	require.True(t, state.StoppedAt.Equal(stoppedAt))
}
