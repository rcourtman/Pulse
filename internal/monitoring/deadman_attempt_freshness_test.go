package monitoring

import (
	"encoding/json"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/rcourtman/pulse-go-rewrite/internal/alerts"
	"github.com/rcourtman/pulse-go-rewrite/internal/notifications"
	"github.com/stretchr/testify/require"
)

func TestDeadManSignalUsesFreshProgressForEachAttempt(t *testing.T) {
	t.Parallel()

	start := time.Date(2026, 12, 10, 10, 0, 0, 0, time.UTC)
	const next = 6 * time.Second
	const endpoint = "https://watchdog.example.com/ping/fixture"
	type signal struct {
		Method string
		Failed bool
	}
	healthy := signal{http.MethodGet, false}
	stalled := signal{http.MethodPost, true}
	for _, tt := range []struct {
		name        string
		age         time.Duration
		delayedRead bool
		retry       bool
		newProgress bool
		want        []signal
	}{
		{"expires_during_read", 40 * time.Second, true, false, false, []signal{stalled}},
		{"advances_during_read", 40 * time.Second, true, false, true, []signal{healthy}},
		{"expires_before_retry", 40 * time.Second, false, true, false, []signal{healthy, stalled}},
		{"recovers_before_retry", 46 * time.Second, false, true, true, []signal{stalled, healthy}},
	} {
		t.Run(tt.name, func(t *testing.T) {
			now := start.Add(-time.Minute)
			progress := now
			var sent []signal
			retry := false
			runtime := newDeadManTestRuntime(t, now, deadManRoundTripFunc(func(r *http.Request) (*http.Response, error) {
				sent = append(sent, signal{r.Method, strings.HasSuffix(r.URL.Path, "/fail")})
				if retry && len(sent) == 1 {
					now = now.Add(next)
					if tt.newProgress {
						progress = now
					}
					return deadManResponse(http.StatusServiceUnavailable, "unavailable"), nil
				}
				return deadManResponse(http.StatusOK, "OK"), nil
			}))
			runtime.now = func() time.Time { return now }
			m := &Monitor{deadMan: runtime, deadManConfig: notifications.DeadManConfig{PingURL: endpoint}}
			readConfig := func() string { return m.DeadManConfig().PingURL }

			// Establish a real accepted healthy heartbeat for Last success.
			runtime.runCycle(t.Context(), readConfig, func() time.Time { return progress })
			previous := m.DeadManStatus()
			require.NotNil(t, previous.LastSuccessAt)
			sent = nil
			if tt.retry {
				retry = true
				runtime.retryDelays = []time.Duration{0}
			}
			now, progress = start, start.Add(-tt.age)
			runtime.runCycle(t.Context(), readConfig, func() time.Time {
				if tt.delayedRead {
					now = now.Add(next)
					if tt.newProgress {
						progress = now
					}
				}
				return progress
			})

			status := m.DeadManStatus()
			payload, err := json.Marshal(status)
			require.NoError(t, err)
			t.Logf("WATCHDOG_FIXTURE %s %s", tt.name, payload)
			t.Logf("wire signals: %+v", sent)
			require.Equal(t, tt.want, sent)
			require.Equal(t, progress, *status.LastMonitoringProgress)
			require.Equal(t, now, *status.LastAttemptAt)
			require.Zero(t, status.ConsecutiveFailures)
			state, err := loadDeadManState(runtime.statePath)
			require.NoError(t, err)
			manager := alerts.NewManagerWithDataDir(t.TempDir(), alerts.WithoutPersistedAlertRestore())
			defer manager.Stop()
			runtime.alertProjection.drain(manager)
			alertsRaised := manager.GetActiveAlerts()

			if tt.want[len(tt.want)-1].Failed {
				require.Equal(t, "monitor_stalled", status.State)
				require.Equal(t, *previous.LastSuccessAt, *status.LastSuccessAt)
				require.Equal(t, *previous.LastSuccessAt, state.LastSuccessfulPing)
				require.Len(t, alertsRaised, 1)
				require.Equal(t, alerts.DeadManMonitoringStalledAlertType, alertsRaised[0].Type)
			} else {
				require.Equal(t, "healthy", status.State)
				require.Equal(t, now, *status.LastSuccessAt)
				require.Equal(t, now, state.LastSuccessfulPing)
				require.Empty(t, alertsRaised)
			}
		})
	}
}
