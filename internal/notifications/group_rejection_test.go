package notifications

import (
	"bytes"
	"io"
	"net/http"
	"net/textproto"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/rcourtman/pulse-go-rewrite/internal/alerts"
	"github.com/stretchr/testify/require"
)

func TestOnlyMessageRefusalsCanSplitGroupedMail(t *testing.T) {
	t.Parallel()
	reply := &textproto.Error{Code: 552, Msg: "private receiver text"}
	refusal := completedEmailError(reply)
	require.ErrorIs(t, refusal, reply)
	require.NotContains(t, refusal.Error(), reply.Msg)
	for _, kind := range []string{"email", "email_resolved"} {
		require.True(t, isGroupedPayloadRejection(kind, refusal))
		require.False(t, isGroupedPayloadRejection(kind, reply), "recipient or envelope failure")
		require.False(t, isGroupedPayloadRejection(kind, completedEmailError(io.EOF)), "missing acknowledgement")
		for _, code := range []int{421, 451, 500, 535} {
			require.False(t, isGroupedPayloadRejection(kind, completedEmailError(&textproto.Error{Code: code})))
		}
	}
	require.False(t, isGroupedPayloadRejection("apprise", refusal))
	require.False(t, isGroupedPayloadRejection("webhook", refusal))
}

// Each receiver refuses one member of a four-alert batch. Count the actual
// accepted messages before and after retrying the retained failure.
func TestGroupedMessageRejectionKeepsHealthyEmailAndAppriseAlerts(t *testing.T) {
	t.Parallel()
	for _, kind := range []string{"email", "apprise"} {
		t.Run(kind, func(t *testing.T) {
			t.Parallel()
			var repaired atomic.Bool
			var mu sync.Mutex
			accepted := make(map[string]int)
			names := []string{"alpha", "beta", "toxic", "gamma"}
			accept := func(body []byte) bool {
				// SMTP dot decoding normalises line endings to LF. Undo
				// quoted-printable soft wraps before looking for the names.
				body = bytes.ReplaceAll(body, []byte("=\n"), nil)
				if !repaired.Load() && bytes.Contains(body, []byte("host-toxic")) {
					return false
				}
				mu.Lock()
				defer mu.Unlock()
				for _, name := range names {
					if bytes.Contains(body, []byte("host-"+name)) {
						accepted[name]++
					}
				}
				return true
			}
			assertAccepted := func(want map[string]int) {
				t.Helper()
				mu.Lock()
				defer mu.Unlock()
				require.Equal(t, want, accepted)
			}

			m := NewNotificationManagerWithDeferredQueue("https://pulse.example.test", t.TempDir())
			t.Cleanup(m.Stop)
			require.NoError(t, m.UpdateAllowedPrivateCIDRs("127.0.0.1/32"))
			job := notificationDeliveryJob{Type: kind, Event: eventAlert}
			if kind == "email" {
				server, _, _ := smtpServerWithDataVerdict(t, "plain", func(message []byte) int {
					if !accept(message) {
						return 552
					}
					return 250
				}, "221 Bye")
				config := server.config.EmailConfig
				config.Enabled = true
				require.NoError(t, m.SetEmailConfig(config))
				job.EmailConfig = &config
			} else {
				server := newIPv4HTTPServer(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
					body, err := io.ReadAll(r.Body)
					if err != nil {
						t.Error(err)
						w.WriteHeader(http.StatusInternalServerError)
					} else if !accept(body) {
						w.WriteHeader(http.StatusRequestEntityTooLarge)
					}
				}))
				t.Cleanup(server.Close)
				config := AppriseConfig{Enabled: true, Mode: AppriseModeHTTP, ServerURL: server.URL, ConfigKey: "home"}
				require.NoError(t, m.SetAppriseConfig(config))
				job.AppriseConfig = &config
			}

			m.SetGroupingConfig(true, 60, false, false)
			start := time.Now().Add(-time.Minute).Truncate(time.Second)
			for _, name := range names {
				m.SendAlert(isolationLinkedAlert(name, "CPU high", start))
			}
			m.sendGroupedAlerts()
			require.NoError(t, m.StartQueueProcessing())
			awaitQueueIdle(t, m.queue)
			assertAccepted(map[string]int{"alpha": 1, "beta": 1, "gamma": 1})
			dlq, err := m.queue.GetDLQ(10)
			require.NoError(t, err)
			require.Len(t, dlq, 1)
			require.Equal(t, []string{"toxic"}, alertIdentifiersFromAlerts(dlq[0].Alerts))
			require.Len(t, dlq[0].Links, 1)
			require.Equal(t, dlq[0].ID, dlq[0].Links[0].NotificationID)
			key := notificationDeliveryDestinationKey(job)
			for _, name := range names {
				found, err := m.queue.HasDeliveryReceipt(name, start, key)
				require.NoError(t, err)
				require.Equal(t, name != "toxic", found, "receipt for %s", name)
			}

			repaired.Store(true)
			retried, err := m.queue.RetryTerminalFailures()
			require.NoError(t, err)
			require.Equal(t, 1, retried)
			awaitQueueIdle(t, m.queue)
			assertAccepted(map[string]int{"alpha": 1, "beta": 1, "gamma": 1, "toxic": 1})
		})
	}
}

func TestDirectAppriseSplitsOnlyExplicitPayloadRefusals(t *testing.T) {
	t.Parallel()
	for _, status := range []int{http.StatusRequestEntityTooLarge, http.StatusUnauthorized, http.StatusFailedDependency} {
		t.Run(http.StatusText(status), func(t *testing.T) {
			var attempts, accepted atomic.Int32
			server := newIPv4HTTPServer(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				attempts.Add(1)
				body, err := io.ReadAll(r.Body)
				if err != nil {
					t.Error(err)
				}
				if bytes.Contains(body, []byte("host-toxic")) {
					w.WriteHeader(status)
					return
				}
				accepted.Add(1)
			}))
			t.Cleanup(server.Close)
			m := NewNotificationManager("https://pulse.example.test")
			require.NoError(t, m.UpdateAllowedPrivateCIDRs("127.0.0.1/32"))
			config := AppriseConfig{Enabled: true, Mode: AppriseModeHTTP, ServerURL: server.URL, ConfigKey: "home"}
			require.NoError(t, m.SetAppriseConfig(config))
			start := time.Now().Add(-time.Minute)
			job := m.bindDeliveryEpochs([]notificationDeliveryJob{{
				Type: "apprise", Event: eventAlert, AppriseConfig: &config,
				Alerts: []*alerts.Alert{isolationLinkedAlert("good", "safe", start), isolationLinkedAlert("toxic", "bad", start)},
			}})[0]
			m.dispatchNotificationJobAsync(job, "direct send failed")
			m.Stop()
			if status == http.StatusRequestEntityTooLarge {
				require.Equal(t, int32(3), attempts.Load())
				require.Equal(t, int32(1), accepted.Load())
			} else {
				require.Equal(t, int32(1), attempts.Load())
				require.Zero(t, accepted.Load())
			}
		})
	}
}
