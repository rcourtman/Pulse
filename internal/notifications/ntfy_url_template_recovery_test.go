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

// The rendered address, not the saved template, decides where a recovery may go.
func TestNtfyTemplatedRecoveryAddressIsCheckedAfterRendering(t *testing.T) {
	t.Parallel()
	manager := NewNotificationManagerWithDataDir("", t.TempDir())
	t.Cleanup(manager.Stop)
	require.NoError(t, manager.UpdateAllowedPrivateCIDRs("203.0.113.0/24"))
	var sent []string
	manager.webhookClient = &http.Client{Transport: confidentialityTransport(func(r *http.Request) (*http.Response, error) {
		sent = append(sent, r.URL.String())
		return &http.Response{StatusCode: http.StatusOK, Header: http.Header{}, Body: http.NoBody, Request: r}, nil
	})}
	webhook := WebhookConfig{ID: "ntfy", Name: "ntfy", URL: "http://{{.ResourceName}}/pulse-{{.Level}}", Enabled: true, Service: "ntfy"}
	recover := func(host string) error {
		alert := &alerts.Alert{ID: "cpu", Type: "cpu", Level: alerts.AlertLevelCritical, ResourceName: host, Node: "pve1", Message: "CPU high", StartTime: time.Now()}
		return manager.sendResolvedWebhook(webhook, []*alerts.Alert{alert}, time.Now())
	}

	for _, blocked := range []string{"169.254.169.254", "127.0.0.1", "10.0.0.5"} {
		require.ErrorContains(t, recover(blocked), "webhook URL validation failed", blocked)
	}
	require.Empty(t, sent)

	// The same template still delivers to an address the checks allow.
	require.NoError(t, recover("203.0.113.10"))
	require.Equal(t, []string{"http://203.0.113.10/pulse-critical"}, sent)
}
