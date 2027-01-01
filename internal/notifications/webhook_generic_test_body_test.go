package notifications

import (
	"encoding/json"
	"io"
	"net/http"
	"testing"
	"time"

	"github.com/rcourtman/pulse-go-rewrite/internal/alerts"
	"github.com/stretchr/testify/require"
)

// Somebody building a receiver works from what Test sends, so a webhook
// without its own format must get the body a real alert sends.
func TestGenericWebhookTestSendsTheLiveBody(t *testing.T) {
	t.Parallel()
	shape := func(body []byte) (map[string]any, map[string]any) {
		var payload map[string]any
		require.NoError(t, json.Unmarshal(body, &payload), string(body))
		list, _ := payload["alerts"].([]any)
		require.Len(t, list, 1, string(body))
		return payload, list[0].(map[string]any)
	}
	keys := func(m map[string]any) (names []string) {
		for name := range m {
			names = append(names, name)
		}
		return names
	}

	for _, service := range []string{"generic", "", "my-own-service"} {
		t.Run("service "+service, func(t *testing.T) {
			hook := WebhookConfig{Service: service, Headers: map[string]string{"Content-Type": "application/vnd.ops+json"}}
			type request struct {
				body        []byte
				contentType string
			}
			var requests []request
			server := newIPv4HTTPServer(t, http.HandlerFunc(func(_ http.ResponseWriter, r *http.Request) {
				body, _ := io.ReadAll(r.Body)
				requests = append(requests, request{body, r.Header.Get("Content-Type")})
			}))
			defer server.Close()
			hook.URL, hook.Enabled = server.URL, true
			manager := &NotificationManager{webhookClient: server.Client(), webhookRateLimits: make(map[string]*webhookRateLimit)}
			require.NoError(t, manager.UpdateAllowedPrivateCIDRs("127.0.0.1/32"))
			require.NoError(t, manager.sendGroupedWebhook(hook, []*alerts.Alert{buildNotificationTestAlert()}))
			require.NoError(t, manager.SendTestWebhook(hook))
			require.Len(t, requests, 2)

			want, wantAlert := shape(requests[0].body)
			got, gotAlert := shape(requests[1].body)
			require.ElementsMatch(t, keys(want), keys(got))
			require.Subset(t, keys(gotAlert), keys(wantAlert))
			require.Equal(t, "alert", got["event"])
			require.Equal(t, want["reason"], got["reason"])
			require.InDelta(t, time.Now().Unix(), got["timestamp"], 60)
			require.Equal(t, requests[0].contentType, requests[1].contentType)
		})
	}
}
