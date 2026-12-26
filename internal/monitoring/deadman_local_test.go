package monitoring

import (
	"context"
	"net/http"
	"strings"
	"testing"
	"testing/synctest"
	"time"

	"github.com/rs/zerolog"
	"github.com/stretchr/testify/require"
)

func TestWatchdogLogsLocalStallWithoutDestination(t *testing.T) {
	var logs syncTestLogBuffer
	defer setPackageTestLogOutput(t, &logs, zerolog.InfoLevel)()
	synctest.Test(t, func(t *testing.T) {
		ctx, cancel := context.WithCancel(t.Context())
		defer cancel()
		d := newDeadManRuntime(t.TempDir())
		m := &Monitor{taskQueue: NewTaskQueue(), pollTimeout: time.Minute}
		// A monitor lock may be what is stuck. The watchdog must not need it.
		m.mu.Lock()
		defer m.mu.Unlock()
		go d.run(ctx, func() string { return "" }, m.deadManMonitoringProgress, nil)
		synctest.Wait()
		tick := func() {
			m.markDeadManMonitoringProgress(time.Now())
			d.wake <- struct{}{}
			synctest.Wait()
		}
		tick()
		overdue := time.Now().Add(-10 * time.Hour)
		slow, peer := taskQueueKey{InstanceTypePVE, "slow"}, taskQueueKey{InstanceTypePBS, "peer"}
		polls := &m.taskQueue.claimProgress
		polls.claim(slow, overdue)
		polls.claim(peer, time.Now())
		polls.release(peer, time.Now(), true)
		tick()
		require.NotContains(t, logs.String(), deadManMonitoringStalledError)
		polls.forget(peer)
		apply := m.agentReportApplies.begin(overdue)
		tick()
		tick()
		require.Equal(t, 1, strings.Count(logs.String(), deadManMonitoringStalledError))
		require.Contains(t, logs.String(), `"level":"error"`)
		require.Equal(t, "disabled", d.statusSnapshot().State)
		require.Nil(t, d.statusSnapshot().LastAttemptAt)
		polls.release(slow, time.Now(), true)
		tick()
		require.NotContains(t, logs.String(), "Pulse monitoring resumed")
		m.agentReportApplies.end(apply, time.Now(), true)
		tick()
		tick()
		require.Equal(t, 1, strings.Count(logs.String(), "Pulse monitoring resumed"))
		// The canonical loop itself can also stop.
		time.Sleep(time.Minute)
		synctest.Wait()
		require.Equal(t, 2, strings.Count(logs.String(), deadManMonitoringStalledError))
		cancel()
		synctest.Wait()
		require.Equal(t, 1, strings.Count(logs.String(), "Pulse monitoring resumed"))
		t.Log(logs.String())
	})
}

func TestWatchdogBlockedLocalLogDoesNotDelaySignal(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		entered, release := make(chan struct{}), make(chan struct{})
		defer setPackageTestLogOutput(t, pollRecoveryWriter(func(p []byte) (int, error) {
			if strings.Contains(string(p), deadManMonitoringStalledError) {
				close(entered)
				<-release
			}
			return len(p), nil
		}), zerolog.ErrorLevel)()
		ctx, cancel := context.WithCancel(t.Context())
		defer cancel()
		defer close(release)
		sent := make(chan string, 2)
		d := newDeadManTestRuntime(t, time.Now(), deadManRoundTripFunc(func(req *http.Request) (*http.Response, error) {
			sent <- req.URL.Path
			return deadManResponse(http.StatusOK, "OK"), nil
		}))
		d.now = time.Now
		at := time.Now().Add(-time.Hour)
		go d.run(ctx, func() string { return "https://watchdog.example.com/ping/fixture" }, func() time.Time { return at }, nil)
		synctest.Wait()
		select {
		case <-entered:
		default:
			t.Fatal("no local stall log")
		}
		require.Len(t, sent, 1)
		require.Equal(t, "/ping/fixture/fail", <-sent)
		at = time.Now()
		d.wake <- struct{}{}
		synctest.Wait()
		require.Len(t, sent, 1)
		require.Equal(t, "/ping/fixture", <-sent)
	})
}
