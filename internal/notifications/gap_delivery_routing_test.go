package notifications

import (
	"encoding/json"
	"io"
	"net/http"
	"sync"
	"testing"
	"time"

	"github.com/rcourtman/pulse-go-rewrite/internal/alerts"
	"github.com/stretchr/testify/require"
)

// gapReceiver records what each path of one loopback receiver was sent.
type gapReceiver struct {
	url string
	mu  sync.Mutex
	got map[string][]map[string]any
}

func newGapReceiver(t *testing.T) *gapReceiver {
	t.Helper()
	r := &gapReceiver{got: make(map[string][]map[string]any)}
	server := newIPv4HTTPServer(t, http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) {
		body, _ := io.ReadAll(req.Body)
		message := map[string]any{}
		_ = json.Unmarshal(body, &message)
		r.mu.Lock()
		r.got[req.URL.Path] = append(r.got[req.URL.Path], message)
		r.mu.Unlock()
	}))
	t.Cleanup(server.Close)
	r.url = server.URL
	return r
}

// take returns the messages per path since the last call.
func (r *gapReceiver) take() map[string][]map[string]any {
	r.mu.Lock()
	defer r.mu.Unlock()
	got := r.got
	r.got = make(map[string][]map[string]any)
	return got
}

// newGapManager has a real queue without its background worker, so sendDue
// decides when messages go out.
func newGapManager(t *testing.T) *NotificationManager {
	t.Helper()
	m := NewNotificationManagerWithDeferredQueue("", t.TempDir())
	t.Cleanup(m.Stop)
	require.NoError(t, m.UpdateAllowedPrivateCIDRs("127.0.0.1/32"))
	m.SetGroupingConfig(false, 0, false, false)
	return m
}

// sendDue sends every message that is due now, once.
func sendDue(t *testing.T, m *NotificationManager) {
	t.Helper()
	due, err := m.GetQueue().GetPending(100)
	require.NoError(t, err)
	for _, message := range due {
		require.NoError(t, m.ProcessQueuedNotification(message))
		require.NoError(t, m.GetQueue().UpdateStatus(message.ID, QueueStatusSent, ""))
	}
}

func gapRoutedAlert(id string, level alerts.AlertLevel) *alerts.Alert {
	return &alerts.Alert{ID: id, Type: "cpu", Level: level, ResourceID: id, ResourceName: id, Node: "pve1",
		Message: "CPU high", Value: 95, Threshold: 80, StartTime: time.Now().Add(-time.Minute), LastSeen: time.Now()}
}

// An escalation is due now and names who is next. It must not wait for the
// grouping window, must not reach anybody else, not even a destination that was
// turned off, and must say that it is an escalation.
func TestEscalationGoesStraightToItsNamedDestinations(t *testing.T) {
	t.Parallel()
	receiver := newGapReceiver(t)
	for name, tc := range map[string]struct {
		destinations []string
		want         []string
	}{
		"one webhook":             {[]string{"webhook:pager"}, []string{"/pager"}},
		"webhook and Apprise":     {[]string{"apprise", "webhook:pager"}, []string{"/notify", "/pager"}},
		"webhook turned off":      {[]string{"webhook:off"}, nil},
		"webhook deleted":         {[]string{"webhook:gone"}, nil},
		"email, which is not set": {[]string{"email"}, nil},
	} {
		t.Run(name, func(t *testing.T) {
			m := newGapManager(t)
			m.SetGroupingConfig(true, 3600, false, false)
			m.AddWebhook(WebhookConfig{ID: "ops", Name: "ops", URL: receiver.url + "/ops", Enabled: true})
			m.AddWebhook(WebhookConfig{ID: "pager", Name: "pager", URL: receiver.url + "/pager", Enabled: true})
			m.AddWebhook(WebhookConfig{ID: "off", Name: "off", URL: receiver.url + "/off"})
			require.NoError(t, m.SetAppriseConfig(AppriseConfig{Enabled: true, Mode: AppriseModeHTTP, ServerURL: receiver.url}))
			require.NoError(t, m.SetEmailConfig(EmailConfig{SMTPHost: "127.0.0.1", SMTPPort: 1, From: "pulse@example.test", To: []string{"ops@example.test"}}))

			m.SendEscalatedAlertToDestinations(gapRoutedAlert("web", alerts.AlertLevelCritical), "all", tc.destinations)
			sendDue(t, m)

			got := receiver.take()
			var paths []string
			for path, messages := range got {
				paths = append(paths, path)
				require.Len(t, messages, 1, path)
			}
			require.ElementsMatch(t, tc.want, paths)
			if pager := got["/pager"]; len(pager) == 1 {
				require.Equal(t, "escalation", pager[0]["reason"])
			}
		})
	}
}

// Alerts that wait for their group when grouping is turned off are sent at once.
// They still go only where first notifications are meant to go.
func TestTurningGroupingOffKeepsTheFirstNotificationTarget(t *testing.T) {
	t.Parallel()
	receiver := newGapReceiver(t)
	m := newGapManager(t)
	m.SetGroupingConfig(true, 3600, false, false)
	m.SetInitialNotifyTarget("webhook")
	m.AddWebhook(WebhookConfig{ID: "ops", Name: "ops", URL: receiver.url + "/ops", Enabled: true})
	require.NoError(t, m.SetAppriseConfig(AppriseConfig{Enabled: true, Mode: AppriseModeHTTP, ServerURL: receiver.url}))

	m.SendAlert(gapRoutedAlert("web", alerts.AlertLevelWarning))
	sendDue(t, m)
	require.Empty(t, receiver.take(), "sent before its grouping window ended")

	m.SetGroupingConfig(false, 0, false, false)
	sendDue(t, m)
	got := receiver.take()
	require.Len(t, got["/ops"], 1)
	require.Len(t, got, 1, "sent to a destination that is not for first notifications: %v", got)
}

// Saving a webhook's severity or tag filter changes which alerts it gets from
// then on, without a restart.
func TestEditedWebhookFiltersApplyToTheNextAlert(t *testing.T) {
	t.Parallel()
	receiver := newGapReceiver(t)
	m := newGapManager(t)
	hook := WebhookConfig{ID: "ops", Name: "ops", URL: receiver.url + "/ops", Enabled: true, MinimumSeverity: "critical"}
	m.AddWebhook(hook)
	send := func(id string, tags ...string) int {
		t.Helper()
		alert := gapRoutedAlert(id, alerts.AlertLevelWarning)
		alert.Metadata = map[string]any{"tags": tags}
		m.SendAlert(alert)
		sendDue(t, m)
		return len(receiver.take()["/ops"])
	}
	require.Zero(t, send("before", "prod"), "a critical-only webhook got a warning")

	hook.MinimumSeverity = "warning"
	require.NoError(t, m.UpdateWebhook("ops", hook))
	require.Equal(t, 1, send("lowered", "prod"))

	hook.TagFilter = []string{"prod"}
	require.NoError(t, m.UpdateWebhook("ops", hook))
	require.Zero(t, send("other tag", "dev"))
	require.Equal(t, 1, send("right tag", "prod"))
}

// A recovery can go out long after the problem ended, for example after quiet
// hours. It must say when the problem ended and how long it lasted.
func TestLateRecoveryReportsHowLongTheProblemLasted(t *testing.T) {
	t.Parallel()
	receiver := newGapReceiver(t)
	m := newGapManager(t)
	m.AddWebhook(WebhookConfig{ID: "ops", Name: "ops", URL: receiver.url + "/ops", Enabled: true,
		Template: `{"event":"{{.Event}}","duration":"{{.Duration}}","resolvedAt":"{{.ResolvedAt}}"}`})
	alert := gapRoutedAlert("web", alerts.AlertLevelCritical)
	alert.StartTime = time.Now().Add(-10 * time.Hour).Truncate(time.Second)
	m.SendAlert(alert)
	sendDue(t, m)
	require.Len(t, receiver.take()["/ops"], 1)

	ended := alert.StartTime.Add(90 * time.Minute)
	m.SendResolvedAlert(&alerts.ResolvedAlert{Alert: alert, ResolvedTime: ended})
	sendDue(t, m)
	got := receiver.take()["/ops"]
	require.Len(t, got, 1)
	require.Equal(t, "resolved", got[0]["event"])
	require.Equal(t, "1h 30m", got[0]["duration"])
	at, err := time.Parse(time.RFC3339, got[0]["resolvedAt"].(string))
	require.NoError(t, err)
	require.True(t, at.Equal(ended), "resolvedAt = %v, want %v", at, ended)
}

// The saved-webhook test uses one that is turned on. A webhook that somebody
// turned off must stay quiet.
func TestWebhookTestSkipsWebhooksThatAreOff(t *testing.T) {
	t.Parallel()
	receiver := newGapReceiver(t)
	m := newGapManager(t)
	m.AddWebhook(WebhookConfig{ID: "off", Name: "off", URL: receiver.url + "/off"})
	require.Error(t, m.SendTestNotification("webhook"))
	require.Empty(t, receiver.take())

	m.AddWebhook(WebhookConfig{ID: "on", Name: "on", URL: receiver.url + "/on", Enabled: true})
	require.NoError(t, m.SendTestNotification("webhook"))
	got := receiver.take()
	require.Len(t, got["/on"], 1)
	require.Len(t, got, 1)
}
