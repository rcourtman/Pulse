package notifications

import (
	"encoding/json"
	"io"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/rcourtman/pulse-go-rewrite/internal/alerts"
	"github.com/stretchr/testify/require"
)

// The configured mention exists to wake somebody up, so the firing post needs
// it at least as much as the recovery does.
func TestFiringWebhookCarriesConfiguredMention(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct{ service, mention, wantPrefix string }{
		{"mattermost", "@channel", "@channel\n\n"},
		{"slack", "<@U123>", "<@U123> "},
	} {
		for _, count := range []int{1, 3} {
			received := make(chan []byte, 1)
			server := newIPv4HTTPServer(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				body, _ := io.ReadAll(r.Body)
				received <- body
			}))
			defer server.Close()
			manager := NewNotificationManagerWithDataDir("", t.TempDir())
			t.Cleanup(manager.Stop)
			manager.webhookClient = server.Client()
			require.NoError(t, manager.UpdateAllowedPrivateCIDRs("127.0.0.1/32"))
			manager.SetGroupingConfig(true, 1, false, false)
			manager.AddWebhook(WebhookConfig{ID: "chat", Name: "chat", URL: server.URL, Enabled: true, Service: tc.service, Mention: tc.mention})
			for i := range count {
				manager.SendAlert(&alerts.Alert{ID: string(rune('a' + i)), Type: "cpu", Level: alerts.AlertLevelCritical,
					ResourceName: "web", Node: "pve1", Message: "CPU high", StartTime: time.Now()})
			}
			select {
			case body := <-received:
				var payload struct{ Text string }
				require.NoError(t, json.Unmarshal(body, &payload))
				require.True(t, strings.HasPrefix(payload.Text, tc.wantPrefix), "%s x%d: %q", tc.service, count, payload.Text)
			case <-time.After(15 * time.Second):
				t.Fatal("alert was not delivered")
			}
		}
	}
}
