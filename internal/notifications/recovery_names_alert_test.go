package notifications

import (
	"bytes"
	"encoding/json"
	"strings"
	"testing"
	"time"

	"github.com/rcourtman/pulse-go-rewrite/internal/alerts"
)

// A recovery closes one alert. The same guest can still have another one open
// (memory cleared, disk still at 95%), so every channel names the alert that
// cleared and none calls the resource healthy.
func TestRecoveryNamesTheAlertInEveryChannel(t *testing.T) {
	t.Parallel()
	start := time.Now().Add(-10 * time.Minute)
	memory := &alerts.Alert{ID: "100-memory", Type: "memory", Level: alerts.AlertLevelWarning, ResourceID: "100",
		ResourceName: "pihole", Node: "pve", Message: "Memory at 92%", Value: 92, Threshold: 85, StartTime: start}
	container := &alerts.Alert{ID: "web-state", Type: "docker-container-state", Level: alerts.AlertLevelCritical,
		ResourceID: "web", ResourceName: "web", Node: "docker1", Message: "Container is exited", StartTime: start}

	const memoryAlert, containerAlert = "Memory alert for pihole on pve", "Docker container state alert for web on docker1"
	channels := 0
	for _, provider := range GetWebhookTemplates() {
		if provider.Service == "pagerduty" || provider.Service == "generic" {
			// PagerDuty resolves its incident by key. Generic sends the
			// structured alerts, type included. Neither carries a sentence.
			continue
		}
		channels++
		for _, group := range [][]*alerts.Alert{{memory}, {memory, container}} {
			body, _ := captureResolvedWebhook(t, provider.Service, group)
			text := string(body)
			if strings.Contains(text, "healthy") {
				t.Errorf("%s calls the resource healthy: %s", provider.Service, text)
			}
			if !strings.Contains(text, memoryAlert) {
				t.Errorf("%s does not say what recovered: %s", provider.Service, text)
			}
			if len(group) == 1 && !strings.Contains(text, memoryAlert+" has cleared") {
				t.Errorf("%s does not say the alert cleared: %s", provider.Service, text)
			}
			if len(group) > 1 && !strings.Contains(text, containerAlert) {
				t.Errorf("%s leaves the second alert unnamed: %s", provider.Service, text)
			}
			if provider.Service == "slack" {
				// Slack shows only the top-level text in a push notification.
				var payload struct{ Text string }
				if err := json.NewDecoder(bytes.NewReader(body)).Decode(&payload); err != nil {
					t.Fatal(err)
				}
				if !strings.Contains(payload.Text, memoryAlert) {
					t.Errorf("Slack push text = %q", payload.Text)
				}
			}
		}
	}
	if channels < 11 {
		t.Fatalf("checked %d channels, want at least 11", channels)
	}

	// Email and Apprise share this content.
	_, htmlBody, textBody := buildResolvedNotificationContent([]*alerts.Alert{memory, container}, time.Now(), "")
	if strings.Contains(textBody, "healthy") || !strings.Contains(textBody, "pihole\nType: Memory\n") ||
		!strings.Contains(textBody, "web\nType: Docker container state\n") {
		t.Errorf("email and Apprise recovery does not name each alert: %s", textBody)
	}
	if strings.Contains(htmlBody, "healthy") || !strings.Contains(htmlBody, "<h2>pihole</h2>") ||
		!strings.Contains(htmlBody, "Memory on pve") || !strings.Contains(htmlBody, "<h2>web</h2>") ||
		!strings.Contains(htmlBody, "Docker container state on docker1") {
		t.Errorf("HTML recovery does not name each alert: %s", htmlBody)
	}
}
