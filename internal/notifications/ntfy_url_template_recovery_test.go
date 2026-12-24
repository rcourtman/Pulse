package notifications

import (
	"net/http"
	"testing"
	"time"

	"github.com/rcourtman/pulse-go-rewrite/internal/alerts"
	"github.com/stretchr/testify/require"
)

// A topic chosen by a URL template must receive the recovery as well as the alert.
func TestNtfyTemplatedTopicReceivesRecovery(t *testing.T) {
	t.Parallel()
	paths := make(chan string, 4)
	server := newIPv4HTTPServer(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		paths <- r.URL.Path
	}))
	defer server.Close()
	manager := NewNotificationManagerWithDataDir("", t.TempDir())
	t.Cleanup(manager.Stop)
	manager.webhookClient = server.Client()
	require.NoError(t, manager.UpdateAllowedPrivateCIDRs("127.0.0.1/32"))
	manager.SetNotifyOnResolve(true)
	manager.SetGroupingConfig(false, 0, false, false)
	manager.AddWebhook(WebhookConfig{ID: "ntfy", Name: "ntfy", URL: server.URL + "/pulse-{{.Level}}", Enabled: true, Service: "ntfy"})
	next := func(what string) string {
		select {
		case path := <-paths:
			return path
		case <-time.After(10 * time.Second):
			t.Fatalf("%s was not delivered", what)
			return ""
		}
	}

	alert := &alerts.Alert{ID: "cpu", Type: "cpu", Level: alerts.AlertLevelCritical, ResourceName: "web", Node: "pve1", Message: "CPU high", StartTime: time.Now()}
	manager.SendAlert(alert)
	require.Equal(t, "/pulse-critical", next("alert"))
	require.Eventually(t, func() bool {
		manager.mu.RLock()
		defer manager.mu.RUnlock()
		_, ok := manager.lastNotified[alert.ID]
		return ok
	}, 10*time.Second, 10*time.Millisecond)
	manager.CancelResolvedAlert(alert)
	manager.SendResolvedAlert(&alerts.ResolvedAlert{Alert: alert, ResolvedTime: time.Now()})
	require.Equal(t, "/pulse-critical", next("recovery"))
}
