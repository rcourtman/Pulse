package monitoring

import (
	"context"
	"net/http"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
)

// The clock is set between the last sign of progress and the heartbeat. That is
// not monitoring that has stopped, which the outside service is told as a failure.
func TestDeadManHeartbeatStaysHealthyWhenTheClockIsSet(t *testing.T) {
	for _, by := range []time.Duration{6 * time.Hour, -6 * time.Hour} {
		now := time.Now()
		path := ""
		d := newDeadManTestRuntime(t, now, deadManRoundTripFunc(func(request *http.Request) (*http.Response, error) {
			path = request.URL.Path
			return deadManResponse(http.StatusOK, "OK"), nil
		}))
		m := &Monitor{}
		m.markDeadManMonitoringProgress(now)
		beat := func(after time.Duration) string {
			d.now = func() time.Time { return withWallClockMoved(t, now.Add(after), by) }
			d.runCycle(context.Background(), func() string { return "https://watchdog.example.com/ping/token" }, m.deadManMonitoringProgress)
			return path
		}
		require.Equal(t, "/ping/token", beat(10*time.Second), "clock moved by %v", by)
		require.Equal(t, "/ping/token/fail", beat(time.Minute), "no progress for a minute, clock moved by %v", by)
	}
}
