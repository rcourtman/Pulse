package notifications

import (
	"net/http"
	"sync/atomic"
	"testing"
	"testing/synctest"
	"time"

	"github.com/rcourtman/pulse-go-rewrite/internal/alerts"
	"github.com/stretchr/testify/require"
)

// The history used to be written only by a sender that nothing called, so the
// API answered with an empty list however many alerts went out.
func TestWebhookHistoryRecordsQueuedAttempts(t *testing.T) {
	for _, service := range []string{"generic", "ntfy"} {
		t.Run(service, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				var requests atomic.Int32
				endpoint := newResolvedContractServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
					if requests.Add(1) == 1 {
						w.WriteHeader(http.StatusServiceUnavailable)
						return
					}
					w.WriteHeader(http.StatusOK)
				}))
				defer endpoint.Close()

				m := NewNotificationManagerWithDeferredQueue("", t.TempDir())
				defer m.Stop()
				m.webhookClient = endpoint.Client()
				require.NoError(t, m.UpdateAllowedPrivateCIDRs("127.0.0.1/32"))
				m.AddWebhook(WebhookConfig{ID: "ops", Name: "Ops", Service: service, URL: endpoint.URL + "/hook", Enabled: true})
				m.SetGroupingConfig(false, 0, false, false)
				m.SetNotifyOnResolve(true)
				alert := quietReplayAlert("disk:one", alerts.AlertLevelWarning, time.Now())
				m.SendAlert(alert)
				require.NoError(t, m.StartQueueProcessing())
				time.Sleep(time.Minute)
				synctest.Wait()
				m.SendResolvedAlert(&alerts.ResolvedAlert{Alert: alert, ResolvedTime: time.Now()})
				time.Sleep(time.Minute)
				synctest.Wait()

				history := m.GetWebhookHistory()
				require.Len(t, history, 3)
				for i, want := range []struct{ status, retries int }{{503, 0}, {200, 1}, {200, 0}} {
					got := history[i]
					require.Equal(t, want.status, got.StatusCode)
					require.Equal(t, want.retries, got.RetryAttempts)
					require.Equal(t, want.status == 200, got.Success)
					require.Equal(t, want.status != 200, got.ErrorMessage != "")
					require.Equal(t, "Ops", got.WebhookName)
					require.Equal(t, service, got.Service)
					require.Equal(t, endpoint.URL+"/hook", got.WebhookURL)
					require.Equal(t, "disk:one", got.AlertIdentifier)
					require.Positive(t, got.PayloadSize)
				}
			})
		})
	}
}

func TestWebhookHistoryHoldsAttemptsOnly(t *testing.T) {
	t.Parallel()
	server := newIPv4HTTPServer(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { w.WriteHeader(http.StatusOK) }))
	defer server.Close()
	n := notificationRedirectManager(t)
	hook := WebhookConfig{Name: "ops", URL: server.URL + "/hook"}
	require.NoError(t, n.SendTestWebhook(hook))
	require.Empty(t, n.GetWebhookHistory())

	require.Error(t, n.sendWebhookRequest(WebhookConfig{Name: "refused", URL: "http://192.168.1.50/hook"}, []byte(`{}`), "grouped", "a:alert"))
	for range WebhookRateLimitMax {
		require.NoError(t, n.sendWebhookRequest(hook, []byte(`{}`), "grouped", ""))
	}
	require.Error(t, n.sendWebhookRequest(hook, []byte(`{}`), "grouped", ""))
	history := n.GetWebhookHistory()
	require.Len(t, history, 1+WebhookRateLimitMax)
	require.Contains(t, history[0].ErrorMessage, "URL validation failed")
}
