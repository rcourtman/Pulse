package notifications

import (
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/require"

	"github.com/rcourtman/pulse-go-rewrite/internal/alerts"
)

func reasonAlert(id, name, reason string, level alerts.AlertLevel) *alerts.Alert {
	return &alerts.Alert{ID: id, Type: "cpu", Level: level, ResourceID: name, ResourceName: name, Node: "pve1",
		Message: name + " is busy", Value: 96, Threshold: 80, StartTime: time.Now().Add(-time.Hour), LastSeen: time.Now(),
		NotificationReason: reason}
}

// What went out, by service, for one message.
func sentWithReasons(t *testing.T, service, template string, list ...*alerts.Alert) (body, title string) {
	t.Helper()
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		raw, _ := io.ReadAll(r.Body)
		body, title = string(raw), r.Header.Get("Title")
	}))
	defer server.Close()
	n := NewNotificationManager("")
	defer n.Stop()
	require.NoError(t, n.UpdateAllowedPrivateCIDRs("127.0.0.1"))
	url := server.URL
	if service == "telegram" {
		url += "/botx/sendMessage?chat_id=1"
	}
	require.NoError(t, n.sendGroupedWebhook(WebhookConfig{ID: "w", Name: "w", URL: url, Method: "POST", Enabled: true,
		Service: service, Template: template, CustomFields: map[string]string{"routing_key": "rk", "token": "t", "user": "u"}}, list))
	return body, title
}

func TestEveryServiceSaysWhyAnAlertIsSentAgain(t *testing.T) {
	t.Parallel()
	for _, tmpl := range GetWebhookTemplates() {
		t.Run(tmpl.Service, func(t *testing.T) {
			for reason, heading := range map[string]string{"": "", reasonReminder: "Reminder", reasonEscalation: "Escalated"} {
				body, title := sentWithReasons(t, tmpl.Service, "", reasonAlert("a", "web1", reason, alerts.AlertLevelCritical))
				if tmpl.Service != "ntfy" {
					require.True(t, json.Valid([]byte(body)), body)
				}
				all := title + body
				switch {
				case heading == "":
					require.NotContains(t, all, "Reminder")
					require.NotContains(t, all, "Escalated")
				case tmpl.Service == "generic" || tmpl.Service == "pagerduty":
					// A program or an incident that is already open: a field says it.
					require.Contains(t, strings.ReplaceAll(all, `": "`, `":"`), `"reason":"`+reason+`"`)
				default:
					require.Contains(t, all, heading)
				}
			}
		})
	}
}

func TestGroupHeadingAndLinesSayWhichAlertsAreNotNew(t *testing.T) {
	t.Parallel()
	old := reasonAlert("a", "web1", reasonReminder, alerts.AlertLevelCritical)
	fresh := reasonAlert("b", "web2", "", alerts.AlertLevelWarning)
	late := reasonAlert("c", "web3", reasonEscalation, alerts.AlertLevelWarning)

	body, title := sentWithReasons(t, "ntfy", "", fresh, old, late)
	require.Equal(t, "CRITICAL: 3 alerts", title)
	require.Contains(t, body, "Reminder - web1 is busy")
	require.Contains(t, body, "web2 on pve1: ")
	require.Contains(t, body, "web3 on pve1 (escalation): ")

	_, title = sentWithReasons(t, "ntfy", "", old, reasonAlert("d", "web4", reasonReminder, alerts.AlertLevelWarning))
	require.Equal(t, "Reminder - CRITICAL: 2 alerts", title)

	subject, htmlBody, text := EmailTemplateWithBranding([]*alerts.Alert{fresh, old}, false, "", EmailBranding{})
	require.NotContains(t, subject, "Reminder")
	require.Contains(t, htmlBody, ">reminder</div>")
	require.Contains(t, text, "web1 (reminder)")

	subject, htmlBody, text = EmailTemplateWithBranding([]*alerts.Alert{old}, true, "", EmailBranding{})
	require.Contains(t, subject, "Reminder - Critical: ")
	require.Contains(t, htmlBody, "Reminder: this alert is still open.")
	require.Contains(t, text, "Reminder - CRITICAL ALERT: web1\n\nReminder: this alert is still open.\n\nResource: web1\n")

	appriseTitle, appriseBody, _ := buildApprisePayload([]*alerts.Alert{late}, "")
	require.Equal(t, "Escalated - Pulse alert: web3", appriseTitle)
	require.Contains(t, appriseBody, "[WARNING] web3 (escalation)")
}

func TestReasonOnlyAddsToCustomTemplatesAndDefaultPayload(t *testing.T) {
	t.Parallel()
	old := reasonAlert("a", "web1", reasonReminder, alerts.AlertLevelCritical)
	fresh := reasonAlert("b", "web2", "", alerts.AlertLevelWarning)
	template := `{"event":"{{.Event}}","text":"{{.Message | jsonString}}"}`

	oldPlain := *old
	oldPlain.NotificationReason = ""
	with, _ := sentWithReasons(t, "generic", template, old, fresh)
	without, _ := sentWithReasons(t, "generic", template, &oldPlain, fresh)
	require.Equal(t, without, with)

	own, _ := sentWithReasons(t, "generic", `{"why":"{{.Reason}}"}`, old)
	require.JSONEq(t, `{"why":"reminder"}`, own)

	body, _ := sentWithReasons(t, "", "", old, fresh)
	var payload struct {
		Event, Reason string
		Alerts        []map[string]any
	}
	require.NoError(t, json.Unmarshal([]byte(body), &payload))
	require.Equal(t, "alert", payload.Event)
	require.Equal(t, reasonNew, payload.Reason)
	require.Equal(t, reasonReminder, payload.Alerts[0]["notificationReason"])
	require.NotContains(t, payload.Alerts[1], "notificationReason")
}

func TestReasonFollowsWhatTheDestinationHeard(t *testing.T) {
	t.Parallel()
	const critical, warning = alerts.AlertLevelCritical, alerts.AlertLevelWarning
	for name, tc := range map[string]struct {
		told   alerts.AlertLevel // the level it was told, if any
		level  alerts.AlertLevel
		marked string
		want   string
	}{
		"never told, such as a first message that failed or waited": {level: warning},
		"told":                       {told: warning, level: warning, want: reasonReminder},
		"told, now less serious":     {told: critical, level: warning, want: reasonReminder},
		"told, now more serious":     {told: warning, level: critical},
		"escalated to someone new":   {level: warning, marked: reasonEscalation, want: reasonEscalation},
		"escalated to the same one":  {told: warning, level: warning, marked: reasonEscalation, want: reasonEscalation},
		"critical repeat":            {told: critical, level: critical, marked: reasonEscalationRepeat, want: reasonReminder},
		"critical repeat, not heard": {level: critical, marked: reasonEscalationRepeat, want: reasonEscalation},
	} {
		t.Run(name, func(t *testing.T) {
			hook := WebhookConfig{ID: "ops", URL: "https://ops.example.test", Enabled: true}
			n := NewNotificationManagerWithDeferredQueue("", t.TempDir())
			t.Cleanup(n.Stop)
			n.AddWebhook(hook)
			alert := reasonAlert("cpu", "web1", tc.marked, tc.level)
			job := notificationDeliveryJob{Type: "webhook", WebhookConfig: &hook, Alerts: []*alerts.Alert{alert}}
			if tc.told != "" {
				require.NoError(t, recordFixtureDeliveryReceipt(n.queue, alert.ID, alert.StartTime, notificationDeliveryDestinationKey(job), time.Now(), notificationSeverityRank(tc.told)))
			}
			require.Equal(t, tc.want, n.alertsWithReason(job)[0].NotificationReason)

			next := *alert
			next.StartTime = time.Now()
			job.Alerts = []*alerts.Alert{&next}
			require.NotEqual(t, reasonReminder, n.alertsWithReason(job)[0].NotificationReason, "a later firing is a new alert")
		})
	}
}

// An escalation that quiet hours hold stays one when a reminder or a repeat
// refreshes it, and only for the destination it was meant for.
func TestHeldEscalationKeepsItsReason(t *testing.T) {
	t.Parallel()
	now := time.Now()
	q := newQuietReplayQueue(t, t.TempDir(), &now)
	hold := func(reason string, destinations ...string) {
		until := now.Add(time.Hour)
		alert := quietReplayAlert("disk", alerts.AlertLevelWarning, now)
		alert.NotificationReason = reason
		for _, destination := range destinations { // they share the alert
			require.NoError(t, q.enqueueHeldFiring(&QueuedNotification{Type: "webhook", Status: QueueStatusPending,
				Alerts: []*alerts.Alert{alert}, Config: []byte(destination), MaxAttempts: 3, NextRetryAt: &until}))
		}
	}
	const first, second = `{"id":"first"}`, `{"id":"second"}`
	hold("", first, second)
	hold(reasonEscalation, first)
	hold(reasonEscalationRepeat, first)
	hold("", first, second)
	reasons := map[string]string{}
	for _, row := range quietReplayRows(t, q) {
		require.Len(t, row.Alerts, 1)
		reasons[string(row.Config)] = row.Alerts[0].NotificationReason
	}
	require.Equal(t, map[string]string{first: reasonEscalation, second: ""}, reasons)
}

// A full disk keeps the receipt in memory, and the next message is still a reminder.
func TestReminderIsKnownWhileTheReceiptCannotBeSaved(t *testing.T) {
	t.Parallel()
	hook := WebhookConfig{ID: "ops", URL: "https://ops.example.test", Enabled: true}
	n := NewNotificationManagerWithDeferredQueue("", t.TempDir())
	t.Cleanup(n.Stop)
	n.AddWebhook(hook)
	alert := reasonAlert("cpu", "web1", "", alerts.AlertLevelWarning)
	job := notificationDeliveryJob{Type: "webhook", WebhookConfig: &hook, Alerts: []*alerts.Alert{alert}}
	n.keepUnsavedReceipt(alert, notificationDeliveryDestinationKey(job), "", time.Now())
	require.Equal(t, reasonReminder, n.alertsWithReason(job)[0].NotificationReason)
}
