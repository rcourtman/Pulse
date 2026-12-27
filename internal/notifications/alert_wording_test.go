package notifications

import (
	"strings"
	"testing"
	"time"

	"github.com/rcourtman/pulse-go-rewrite/internal/alerts"
)

// builtInText renders the built-in firing message of every service.
func builtInText(t *testing.T, alert *alerts.Alert) map[string]string {
	t.Helper()
	manager := &NotificationManager{}
	texts := make(map[string]string)
	for _, provider := range GetWebhookTemplates() {
		body, err := manager.generatePayloadFromTemplateWithService(provider.PayloadTemplate, manager.prepareWebhookData(alert, nil), provider.Service)
		if err != nil {
			t.Fatalf("%s: %v", provider.Service, err)
		}
		texts[provider.Service] = string(body)
	}
	return texts
}

func TestAlertTypesAndReadingsReadAsWords(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		alert        alerts.Alert
		label        string
		want, forbid []string
	}{
		{alerts.Alert{Type: "raid", Level: "critical", Message: "RAID array /dev/md0 has 1 failed device(s)", Value: 1}, "RAID", nil, []string{"1.0"}},
		{alerts.Alert{Type: "raid", Level: "warning", Message: "RAID array /dev/md0 is rebuilding", Value: 30, Threshold: 100}, "RAID", nil, []string{"30.0", "100"}},
		{alerts.Alert{Type: "custom-sensor", Message: "UPS load is high", Value: 95}, "Custom sensor", nil, []string{"95.0"}},
		{alerts.Alert{Type: "docker-container-oom-kill", Message: "Killed"}, "Docker container OOM kill", nil, []string{"0.0"}},
		{alerts.Alert{Type: "host-offline", Message: "Stopped reporting"}, "Host offline", nil, []string{"0.0"}},
		{alerts.Alert{Type: "backup-age", Message: "Backup is old", Value: 8.34, Threshold: 7}, "Backup age", []string{"8.3 days", "7 days"}, nil},
		{alerts.Alert{Type: "message-age", Message: "Mail is queued", Value: 45, Threshold: 30}, "Message age", []string{"45.0 minutes", "30 minutes"}, nil},
		{alerts.Alert{Type: "snapshot-age", Message: "Snapshot is old", Value: 3, Threshold: 1, Metadata: map[string]any{"primaryMetric": "age"}}, "Snapshot age", []string{"3.0 days", "1 day"}, []string{"1 days"}},
		{alerts.Alert{Type: "snapshot-age", Message: "Snapshot is big", Value: 3, Threshold: 2.5, Metadata: map[string]any{"primaryMetric": "size"}}, "Snapshot age", []string{"3.0 GiB", "2.5 GiB"}, nil},
	} {
		alert := tc.alert
		alert.ID, alert.ResourceID = "docker:dk/cid::raw", "docker:dk/cid"
		alert.ResourceName, alert.Node, alert.StartTime = "disk one", "nas", time.Now()

		texts := builtInText(t, &alert)
		_, texts["email html"], texts["email"] = EmailTemplateWithBranding([]*alerts.Alert{&alert}, true, "", EmailBranding{})
		_, texts["group email html"], texts["group email"] = EmailTemplateWithBranding([]*alerts.Alert{&alert, &alert}, false, "", EmailBranding{})
		_, _, texts["resolved"] = buildResolvedNotificationContent([]*alerts.Alert{&alert}, time.Now(), "")
		for channel, text := range texts {
			switch channel {
			case "generic", "halopsa", "connectwise", "pagerduty":
				continue // structured data keeps the identifiers
			}
			if channel == "gotify" {
				text, _, _ = strings.Cut(text, `"extras"`)
			}
			if !strings.Contains(text, tc.label) {
				t.Errorf("%s, %s: no %q in %s", alert.Type, channel, tc.label, text)
			}
			if strings.Contains(text, "docker:dk") {
				t.Errorf("%s, %s: shows an internal ID: %s", alert.Type, channel, text)
			}
			for _, want := range tc.want {
				if !strings.Contains(text, want) {
					t.Errorf("%s, %s: no %q in %s", alert.Type, channel, want, text)
				}
			}
			if strings.HasSuffix(channel, "html") {
				continue // the style sheet is full of numbers
			}
			for _, forbid := range tc.forbid {
				if strings.Contains(text, forbid) {
					t.Errorf("%s, %s: %q in %s", alert.Type, channel, forbid, text)
				}
			}
		}
	}
}

func TestPagerDutyNamesTheMachineAndLeavesOutAMissingReading(t *testing.T) {
	t.Parallel()
	cpu := builtInText(t, &alerts.Alert{ID: "id", Type: "cpu", ResourceName: "tower", Node: "tower", Message: "Agent CPU at 99.4%", Value: 99.4, Threshold: 80, StartTime: time.Now()})["pagerduty"]
	for _, want := range []string{`"summary": "tower: Agent CPU at 99.4%"`, `"dedup_key": "id"`, `"current_value": "99.4%"`} {
		if !strings.Contains(cpu, want) {
			t.Errorf("no %s in %s", want, cpu)
		}
	}
	offline := builtInText(t, &alerts.Alert{ID: "id", Type: "offline", ResourceName: "web", Node: "pve1", Message: "Stopped", StartTime: time.Now()})["pagerduty"]
	if !strings.Contains(offline, `"summary": "web on pve1: Stopped"`) || strings.Contains(offline, "current_value") {
		t.Errorf("offline: %s", offline)
	}
}
