package notifications

import (
	"strings"
	"testing"

	"github.com/rcourtman/pulse-go-rewrite/internal/alerts"
)

// An offline machine has no reading, and is its own node.
func TestBuiltInWebhooksDescribeOfflineMachinePlainly(t *testing.T) {
	manager := &NotificationManager{}
	reading := &alerts.Alert{ID: "io", Type: "diskRead", Level: alerts.AlertLevelWarning, ResourceName: "web", Node: "pve1",
		Message: "VM disk read at 120.0 MB/s", Value: 120, Threshold: 100}
	for _, tmpl := range GetWebhookTemplates() {
		if tmpl.Service == "generic" || tmpl.Service == "pagerduty" {
			continue // structured fields for machines to read
		}
		t.Run(tmpl.Service, func(t *testing.T) {
			hook := WebhookConfig{Service: tmpl.Service, URL: "https://example.com/hook", CustomFields: map[string]string{"token": "t", "user": "u"}}
			render := func(alert *alerts.Alert) string {
				t.Helper()
				data := manager.prepareWebhookData(alert, convertWebhookCustomFields(hook.CustomFields))
				data.ChatID = "1"
				body, err := manager.renderWebhookPayloadJSON(hook, data, webhookRenderModeGrouped, nil)
				if err != nil {
					t.Fatal(err)
				}
				return string(body)
			}
			offline := render(offlineNodeAlert())
			for _, bad := range []string{"Threshold:", "Threshold\"", "| Threshold", "(threshold", "pve1 on pve1", "**pve1** on **pve1**"} {
				if strings.Contains(offline, bad) {
					t.Errorf("offline alert contains %q:\n%s", bad, offline)
				}
			}
			if hot := render(reading); !strings.Contains(hot, "120.0 MB/s") || !strings.Contains(hot, "100 MB/s") || strings.Contains(hot, "Diskread") {
				t.Errorf("reading alert:\n%s", hot)
			}
		})
	}
	if got, named := resolvedAlertMessage(offlineNodeAlert()); !named || got != "Offline alert for pve1 has cleared" {
		t.Errorf("recovery = %q", got)
	}
}

func TestGroupedAlertHeadingCountsTheListedAlerts(t *testing.T) {
	if got := slackGroupedMessage("first", 3, []string{"b", "c"}); got != "first\n\n2 more alerts:\nb\nc" {
		t.Errorf("slack = %q", got)
	}
	if got := pushoverGroupedMessage("first", 2, []string{"b"}, 0); got != "first\n\n1 more alert:\nb" {
		t.Errorf("pushover = %q", got)
	}
}
