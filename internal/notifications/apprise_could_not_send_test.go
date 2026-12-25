package notifications

import (
	"encoding/json"
	"io"
	"net/http"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/rcourtman/pulse-go-rewrite/internal/alerts"
	"github.com/stretchr/testify/require"
)

// Apprise answers 424 when it could not reach a target. That once counted as a
// refusal of the message, so one short outage lost the alert.
func TestAppriseThatCouldNotSendIsRetried(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		name     string
		cfg      AppriseConfig
		attempts int32
	}{
		{"one target gets the ordinary retries", AppriseConfig{Targets: []string{"tgram://a/b"}}, defaultQueueMaxAttempts},
		{"several targets get few repeats", AppriseConfig{Targets: []string{"tgram://a/b", "ntfy://c"}}, 3},
		{"a saved key can name several targets", AppriseConfig{ConfigKey: "home"}, 3},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var requests atomic.Int32
			server := newIPv4HTTPServer(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				requests.Add(1)
				w.WriteHeader(http.StatusFailedDependency)
			}))
			t.Cleanup(server.Close)
			now := time.Now()
			q := newQuietReplayQueue(t, t.TempDir(), &now)
			m := &NotificationManager{}
			require.NoError(t, m.UpdateAllowedPrivateCIDRs("127.0.0.1/32"))
			tc.cfg.Enabled, tc.cfg.Mode, tc.cfg.ServerURL = true, AppriseModeHTTP, server.URL
			config, err := json.Marshal(tc.cfg)
			require.NoError(t, err)
			alert := &alerts.Alert{ID: "a", StartTime: now}
			require.NoError(t, q.Enqueue(&QueuedNotification{ID: "row", Type: "apprise", Config: config, Alerts: []*alerts.Alert{alert}}))
			q.SetProcessor(func(*QueuedNotification) error { return m.sendGroupedApprise(tc.cfg, []*alerts.Alert{alert}) })
			for range defaultQueueMaxAttempts + 2 {
				_, err := q.db.Exec(`UPDATE notification_queue SET next_retry_at = 0 WHERE status = 'pending'`)
				require.NoError(t, err)
				q.processBatch()
			}
			require.Equal(t, tc.attempts, requests.Load())
			var status string
			require.NoError(t, q.db.QueryRow(`SELECT status FROM notification_queue`).Scan(&status))
			require.Equal(t, string(QueueStatusDLQ), status)
		})
	}
	require.Equal(t, NotificationFailureRejected, ClassFromHTTPStatus(http.StatusFailedDependency), "424 means this only from Apprise")
}

func TestAppriseWithNothingToSendToIsNotSent(t *testing.T) {
	server := newIPv4HTTPServer(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { w.WriteHeader(http.StatusNoContent) }))
	t.Cleanup(server.Close)
	m := &NotificationManager{}
	require.NoError(t, m.UpdateAllowedPrivateCIDRs("127.0.0.1/32"))
	for key, want := range map[string]string{"typo": "nothing saved under this config key", "": "no targets to send to"} {
		err := m.sendGroupedApprise(AppriseConfig{Enabled: true, Mode: AppriseModeHTTP, ServerURL: server.URL, ConfigKey: key}, []*alerts.Alert{{ID: "a", StartTime: time.Now()}})
		require.ErrorContains(t, err, want)
		require.Equal(t, NotificationFailureConfiguration, ClassifyNotificationFailureError(err))
	}
}

// A successful receiver can echo the alert verbatim. Only a Teams connector
// uses this text to report that its 200 response did not deliver the message.
func TestWebhookAcceptanceUsesTheConfiguredService(t *testing.T) {
	t.Parallel()
	const message = "Webhook message delivery failed with error: rack power"
	server := newIPv4HTTPServer(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = io.WriteString(w, message)
	}))
	t.Cleanup(server.Close)
	m := &NotificationManager{}
	require.NoError(t, m.UpdateAllowedPrivateCIDRs("127.0.0.1/32"))
	for _, service := range []string{"generic", "gotify", "ntfy", "teams", "teams-adaptive"} {
		t.Run(service, func(t *testing.T) {
			config := WebhookConfig{Service: service, URL: server.URL}
			result, err := m.executeWebhookRequest(config, []byte(message), webhookRequestOptions{})
			if service == "teams" || service == "teams-adaptive" {
				require.Error(t, err)
				require.Equal(t, NotificationFailureServerError, ClassifyNotificationFailureError(err))
				require.NotContains(t, err.Error(), "rack power")
				return
			}
			require.NoError(t, err)
			require.Equal(t, int64(len(message)), result.responseBytes)
			require.NotContains(t, result.responseSummary(), message)
		})
	}
	t.Run("apprise", func(t *testing.T) {
		config := AppriseConfig{Enabled: true, Mode: AppriseModeHTTP, ServerURL: server.URL, ConfigKey: "home"}
		require.NoError(t, m.sendGroupedApprise(config, []*alerts.Alert{{ID: "a", StartTime: time.Now(), Message: message}}))
	})
}

// Old Teams connectors answer 200 and put the failure in the body.
func TestTeamsFailureInsideOKResponseIsNotSent(t *testing.T) {
	t.Parallel()
	const private = "ContextId=private-context"
	read := func(body string) (*webhookHTTPResult, error) {
		return readWebhookResponse(&http.Response{StatusCode: 200, Header: http.Header{}, Body: io.NopCloser(strings.NewReader(body))}, "teams")
	}
	_, err := read("Webhook message delivery failed with error: Microsoft Teams endpoint returned HTTP error 429 with " + private)
	require.Error(t, err)
	require.True(t, ClassifyNotificationFailureError(err).Retryable())
	require.NotContains(t, err.Error(), private)

	for _, body := range []string{"", "1", strings.Repeat("x", webhookVerdictBytes), strings.Repeat("x", webhookVerdictBytes+7)} {
		result, err := read(body)
		require.NoError(t, err)
		require.Equal(t, int64(len(body)), result.responseBytes)
	}
}
