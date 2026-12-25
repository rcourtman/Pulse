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

func wordingGroup() []*alerts.Alert {
	now := time.Now()
	return []*alerts.Alert{
		{ID: "disk", Type: "disk", Level: "warning", ResourceName: "nas (/)", Node: "nas", Message: "Disk at 91.2%", Value: 91.2, Threshold: 90, StartTime: now.Add(-4 * time.Minute)},
		{ID: "raid", Type: "raid", Level: "critical", ResourceName: "nas - /dev/md0", Node: "nas", Message: "RAID array has 1 failed device(s)", Value: 1, StartTime: now.Add(-3 * time.Minute)},
		{ID: "oom", Type: "docker-container-oom-kill", Level: "critical", ResourceName: "db", Node: "dock1", Message: "Container was killed", StartTime: now.Add(-2 * time.Minute)},
	}
}

type sentWebhook struct {
	body    string
	eventID string
}

// sendWording sends one message to a loopback receiver and returns it.
func sendWording(t *testing.T, webhook WebhookConfig, list []*alerts.Alert, resolved bool) sentWebhook {
	t.Helper()
	var got sentWebhook
	server := newIPv4HTTPServer(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, _ := io.ReadAll(r.Body)
		got = sentWebhook{string(body), r.Header.Get("X-Pulse-Event-ID")}
	}))
	defer server.Close()
	manager := &NotificationManager{webhookClient: server.Client(), webhookRateLimits: make(map[string]*webhookRateLimit)}
	require.NoError(t, manager.UpdateAllowedPrivateCIDRs("127.0.0.1/32"))
	webhook.Enabled, webhook.URL = true, server.URL+webhook.URL
	if resolved {
		require.NoError(t, manager.sendResolvedWebhook(webhook, list, time.Now()))
	} else {
		require.NoError(t, manager.sendGroupedWebhook(webhook, list))
	}
	return got
}

func TestGroupIsHeadedByItsWorstAlert(t *testing.T) {
	t.Parallel()
	group := wordingGroup()

	var pushover struct {
		Title    string
		Priority int
	}
	require.NoError(t, json.Unmarshal([]byte(sendWording(t, WebhookConfig{Service: "pushover"}, group, false).body), &pushover))
	require.Equal(t, "Pulse Alert: Critical - nas - /dev/md0", pushover.Title)
	require.Equal(t, 1, pushover.Priority)
	telegram := sendWording(t, WebhookConfig{Service: "telegram", URL: "/x?chat_id=-1"}, group, false)
	require.Contains(t, telegram.body, "Pulse Alert: Critical")
	custom := WebhookConfig{Template: `{"level":"{{.Level}}","id":"{{.ID}}"}`}
	require.JSONEq(t, `{"level":"critical","id":"raid"}`, sendWording(t, custom, group, false).body)

	// Clearing in another order must not change which alert names the group.
	cleared := []*alerts.Alert{group[2], group[0], group[1]}
	require.Equal(t, "raid:alert", sendWording(t, WebhookConfig{}, group, false).eventID)
	require.Equal(t, "raid:resolved", sendWording(t, WebhookConfig{}, cleared, true).eventID)
	require.Equal(t, "disk", group[0].ID, "the caller's list was reordered")

	_, _, email := EmailTemplate(group, false, "")
	require.Contains(t, email, "1. nas - /dev/md0")
	require.Contains(t, telegramAlertBatches(group, eventAlert)[0][0].ID, "raid")
}

// An incident that a custom template opened before an upgrade is named after
// the first alert. Reordering would resolve another key and leave it open.
func TestPagerDutyGroupKeepsItsIncidentKey(t *testing.T) {
	t.Parallel()
	template := `{"event_action":"trigger","dedup_key":"{{.ID}}","payload":{"summary":"{{.Message | jsonString}}","source":"x","severity":"{{.Level}}"}}`
	for _, webhook := range []WebhookConfig{
		{Service: "pagerduty", Template: template},
		{Service: "generic", URL: "/events.pagerduty.com/v2/enqueue", Template: template},
	} {
		for _, resolved := range []bool{false, true} {
			require.Contains(t, sendWording(t, webhook, wordingGroup(), resolved).body, `"dedup_key":"disk"`)
		}
		require.Contains(t, sendWording(t, webhook, wordingGroup(), false).body, `"severity":"critical"`)
	}
}

func TestGroupedReminderEmailDoesNotSayNew(t *testing.T) {
	t.Parallel()
	_, html, text := EmailTemplate(wordingGroup(), false, "")
	for _, body := range []string{html, text} {
		require.Contains(t, body, "3 Alerts")
		require.NotContains(t, body, "New Alert")
	}
}

func TestAppriseSaysWhatIsWrongWithEveryAlert(t *testing.T) {
	t.Parallel()
	group := wordingGroup()
	_, text, _ := buildApprisePayload(group, "")
	for _, alert := range group {
		if strings.Count(text, alert.Message) != 1 {
			t.Errorf("%q is not said once: %s", alert.Message, text)
		}
	}
	require.Contains(t, text, "[WARNING] nas (/)\nDisk at 91.2%\nType: Disk\nValue: 91.2% (threshold 90%)\nNode: nas\n")
	require.True(t, strings.HasPrefix(text, "[CRITICAL] nas - /dev/md0\n"), text)
	require.NotContains(t, text, "0.00")
}
