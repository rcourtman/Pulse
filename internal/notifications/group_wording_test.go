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
	custom := WebhookConfig{Template: `{"level":"{{.Level}}","name":"{{.ResourceName}}"}`}
	require.JSONEq(t, `{"level":"critical","name":"nas - /dev/md0"}`, sendWording(t, custom, group, false).body)

	// Clearing in another order must not change which alert names the group.
	cleared := []*alerts.Alert{group[2], group[0], group[1]}
	require.Equal(t, "raid:alert", sendWording(t, WebhookConfig{}, group, false).eventID)
	require.Equal(t, "raid:resolved", sendWording(t, WebhookConfig{}, cleared, true).eventID)
	require.Equal(t, "disk", group[0].ID, "the caller's list was reordered")

	_, _, email := EmailTemplateWithBranding(group, false, "", EmailBranding{})
	require.Contains(t, email, "1. nas - /dev/md0")
	require.Contains(t, telegramAlertBatches(group, eventAlert)[0][0].ID, "raid")
}

// An incident or ticket that is already open is named after the first alert.
// Reordering would resolve another key and leave it open.
func TestTicketGroupKeepsItsKey(t *testing.T) {
	t.Parallel()
	template := `{"event_action":"trigger","dedup_key":"{{.ID}}","payload":{"summary":"{{.Message | jsonString}}","source":"x","severity":"{{.Level}}"}}`
	for _, service := range []string{"halopsa", "connectwise"} {
		require.Equal(t, "disk:resolved", sendWording(t, WebhookConfig{Service: service}, wordingGroup(), true).eventID)
	}
	for _, webhook := range []WebhookConfig{
		{Service: "generic", Template: template},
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
	_, html, text := EmailTemplateWithBranding(wordingGroup(), false, "", EmailBranding{})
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

// A recovery that covers several alerts must not look like it is about one.
func TestGroupedRecoveryIsTitledByItsCount(t *testing.T) {
	t.Parallel()
	for _, provider := range GetWebhookTemplates() {
		switch provider.Service {
		case "generic", "pagerduty", "halopsa", "connectwise":
			continue
		}
		webhook := WebhookConfig{Service: provider.Service, URL: "/x?chat_id=-1"}
		grouped := sendWording(t, webhook, wordingGroup(), true).body
		single := sendWording(t, webhook, wordingGroup()[:1], true).body
		want := "Resolved: 3 alerts"
		switch provider.Service {
		case "mattermost":
			want = "**3 alerts**"
		case "ntfy":
			want = "3 alerts resolved"
		}
		require.Contains(t, grouped, want, provider.Service)
		require.NotContains(t, grouped, "Duration", provider.Service)
		require.NotContains(t, single, want, provider.Service)
		require.Contains(t, single, "nas (/)", provider.Service)
		if provider.Service != "ntfy" {
			require.Contains(t, grouped, "Resolved At", provider.Service)
			require.Contains(t, single, "Duration", provider.Service)
		}
	}
	data := WebhookPayloadData{AlertCount: 3, ResourceName: "nas", Type: "cpu", ResolvedAt: "now"}
	require.Equal(t, len([]rune("\n\n• Resolved At: now")), pushoverBuiltInResolvedDetailsLen(data))
}

func TestNtfyHasNoEmptyPulseLinkWithoutAPublicURL(t *testing.T) {
	t.Parallel()
	body := sendWording(t, WebhookConfig{Service: "ntfy"}, wordingGroup(), false).body
	require.NotContains(t, body, "View in Pulse")
	require.Equal(t, strings.TrimSpace(body), body)
}

func TestSlackMentionNotifies(t *testing.T) {
	t.Parallel()
	for mention, want := range map[string]string{
		"@channel": "<!channel>", "@here, <@U1>": "<!here>, <@U1>", "<!channel>": "<!channel>",
		"<!subteam^S1>": "<!subteam^S1>", "@channels": "@channels", "ops@here": "ops@here",
	} {
		require.Equal(t, want, slackMention(mention))
	}
	for _, resolved := range []bool{false, true} {
		var got struct{ Text string }
		require.NoError(t, json.Unmarshal([]byte(sendWording(t, WebhookConfig{Service: "slack", Mention: "@channel"}, wordingGroup(), resolved).body), &got))
		require.True(t, strings.HasPrefix(got.Text, "<!channel> "), got.Text)
	}
}

// Teams and Gotify read Markdown, which joins lines without a blank line between them.
func TestMarkdownReceiversKeepAlertsOnSeparateLines(t *testing.T) {
	t.Parallel()
	for _, service := range []string{"teams", "teams-adaptive", "gotify"} {
		body := sendWording(t, WebhookConfig{Service: service}, wordingGroup(), false).body
		require.Contains(t, body, `2 more alerts:\n\n• db on dock1: Container was killed\n\n• nas (/) on nas: Disk at 91.2%`, service)
	}
}

func TestPagerDutyTestResolvesItsIncident(t *testing.T) {
	t.Parallel()
	type event struct {
		Action string `json:"event_action"`
		Key    string `json:"dedup_key"`
		Route  string `json:"routing_key"`
	}
	run := func(webhook WebhookConfig, statuses ...int) ([]event, error) {
		var events []event
		server := newIPv4HTTPServer(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			var got event
			_ = json.NewDecoder(r.Body).Decode(&got)
			w.WriteHeader(statuses[len(events)])
			events = append(events, got)
		}))
		defer server.Close()
		manager := NewNotificationManagerWithDataDir("", t.TempDir())
		defer manager.Stop()
		require.NoError(t, manager.UpdateAllowedPrivateCIDRs("127.0.0.1/32"))
		webhook.URL, webhook.Service, webhook.Headers = server.URL, "pagerduty", map[string]string{"routing_key": "rk"}
		err := manager.SendTestWebhook(webhook)
		return events, err
	}

	events, err := run(WebhookConfig{}, 202, 202)
	require.NoError(t, err)
	require.Len(t, events, 2)
	require.Equal(t, "trigger", events[0].Action)
	require.Equal(t, event{"resolve", events[0].Key, "rk"}, events[1])

	_, err = run(WebhookConfig{}, 202, 500)
	require.ErrorContains(t, err, "resolve it in PagerDuty")

	events, err = run(WebhookConfig{}, 400)
	require.Error(t, err)
	require.Len(t, events, 1, "a refused trigger opened nothing to resolve")

	events, err = run(WebhookConfig{Template: `{"event_action":"trigger","dedup_key":"mine","routing_key":"rk"}`}, 202)
	require.NoError(t, err)
	require.Len(t, events, 1, "a custom template is sent once")
}
