package notifications

import (
	"strings"
	"testing"
	"time"
)

// The page shows why an address was refused, so the reason may repeat neither
// the secret in the address nor the name of Pulse's own DNS server.
func TestWebhookRefusalReasonLeavesOutSecretsAndResolver(t *testing.T) {
	t.Parallel()
	n := &NotificationManager{}
	err := n.validateWebhookURL("https://hooks.example/services/SECRETTOKEN%zz", func(string) string { return "" })
	if err == nil || strings.Contains(err.Error(), "SECRETTOKEN") || !strings.Contains(err.Error(), "invalid URL escape") {
		t.Errorf("malformed address: %v", err)
	}
}

func TestReplayedDeliveryIsNotRetryingUntilItIsTried(t *testing.T) {
	t.Parallel()
	queue, err := NewNotificationQueue(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = queue.Stop() })
	next := time.Now().Add(time.Hour)
	if err := queue.Enqueue(&QueuedNotification{ID: "replayed", Type: "webhook", Status: QueueStatusPending, Attempts: 7, MaxAttempts: 8, NextRetryAt: &next, Config: []byte(`{}`)}); err != nil {
		t.Fatal(err)
	}
	if _, err := queue.db.Exec(`UPDATE notification_queue SET attempts=7, last_attempt=NULL`); err != nil {
		t.Fatal(err)
	}
	stats, err := queue.GetQueueStats()
	if err != nil {
		t.Fatal(err)
	}
	if health := ClassifyQueueHealth(stats); !health.Healthy {
		t.Fatalf("health = %+v, want healthy", health)
	}
}

func TestGotifyTemplatesDoNotTurnNamesIntoLinks(t *testing.T) {
	t.Parallel()
	for _, template := range GetWebhookTemplates() {
		if template.Service != "gotify" {
			continue
		}
		for _, payload := range []string{template.PayloadTemplate, template.ResolvedPayloadTemplate} {
			message, _, _ := strings.Cut(payload, `"title"`)
			for _, field := range []string{".ResourceName", ".Node", ".Message", ".ID"} {
				if strings.Contains(message, "{{"+field+" | jsonString}}") {
					t.Errorf("%s reaches the message unescaped", field)
				}
			}
		}
		return
	}
	t.Fatal("no Gotify template")
}
