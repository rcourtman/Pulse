package notifications

import (
	"strings"
	"testing"
	"time"

	"github.com/rcourtman/pulse-go-rewrite/internal/alerts"
)

func offlineNodeAlert() *alerts.Alert {
	return &alerts.Alert{ID: "node", Type: "connectivity", Level: alerts.AlertLevelCritical, ResourceName: "pve1", Node: "pve1",
		Message: "Node 'pve1' is offline", StartTime: time.Now().Add(-90 * time.Second)}
}

// An offline node has no reading, and the email used to say "0.0 (Threshold: 0)".
func TestStateAlertEmailsLeaveOutReadings(t *testing.T) {
	disk := &alerts.Alert{ID: "disk", Type: "usage", Level: alerts.AlertLevelWarning, ResourceName: "backups", Node: "pve1",
		Message: "Storage at 88.0%", Value: 88, Threshold: 85, StartTime: time.Now()}

	subject, html, text := EmailTemplateWithBranding([]*alerts.Alert{offlineNodeAlert()}, true, "", EmailBranding{})
	if subject != "[Pulse Alert] Critical: Offline on pve1" {
		t.Errorf("subject = %q", subject)
	}
	if strings.Contains(html, "Threshold") || strings.Contains(text, "Threshold") {
		t.Errorf("offline alert shows a reading:\n%s", text)
	}

	_, html, text = EmailTemplateWithBranding([]*alerts.Alert{offlineNodeAlert(), disk}, false, "", EmailBranding{})
	if strings.Contains(html, "of 0<") || strings.Contains(text, "Threshold: 0)") {
		t.Errorf("offline alert shows a reading:\n%s", text)
	}
	if !strings.Contains(html, "88.0%") || !strings.Contains(text, "Value: 88.0% (Threshold: 85%)") {
		t.Errorf("storage alert lost its reading:\n%s", text)
	}
	if !strings.Contains(text, "Started: 1 minute ago") {
		t.Errorf("duration wording:\n%s", text)
	}
}

func TestGroupedRecoveryGivesEachAlertItsOwnTime(t *testing.T) {
	first, second := offlineNodeAlert(), offlineNodeAlert()
	firstAt, secondAt := time.Now().Add(-10*time.Minute), time.Now()
	annotateResolvedMetadata(first, firstAt)
	annotateResolvedMetadata(second, secondAt)
	_, _, text := buildResolvedNotificationContent([]*alerts.Alert{first, second}, firstAt, "")
	for _, want := range []string{
		"Cleared: " + formatAlertStartTime(firstAt), "Cleared: " + formatAlertStartTime(secondAt),
		"Alert was: Node 'pve1' is offline",
	} {
		if !strings.Contains(text, want) {
			t.Errorf("missing %q in:\n%s", want, text)
		}
	}
}
