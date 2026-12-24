package notifications

import (
	"testing"
	"time"

	"github.com/stretchr/testify/require"

	"github.com/rcourtman/pulse-go-rewrite/internal/alerts"
)

// A reminder comes one cooldown after the last request, but less than a cooldown
// after that message went out: it waited for its grouping window, or for a slow
// receiver. It must be sent, and a repeat that is no reminder must not.
func TestReminderIsNotLostToALateDelivery(t *testing.T) {
	t.Parallel()
	for name, test := range map[string]struct {
		cooldownMinutes int
		reminder, sent  bool
	}{
		"reminder":      {5, true, true},
		"other repeat":  {5, false, false},
		"reminders off": {0, true, false},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			hook := WebhookConfig{ID: "ops", URL: "https://ops.example.test", Enabled: true}
			m := NewNotificationManagerWithDeferredQueue("", t.TempDir())
			t.Cleanup(m.Stop)
			m.SetCooldown(test.cooldownMinutes)
			m.SetGroupingWindow(3600)
			m.AddWebhook(hook)
			alert := &alerts.Alert{ID: "cpu", StartTime: time.Now().Add(-time.Hour), Level: alerts.AlertLevelWarning, Reminder: test.reminder}
			key := notificationDeliveryDestinationKey(notificationDeliveryJob{Type: "webhook", WebhookConfig: &hook})
			require.NoError(t, recordFixtureDeliveryReceipt(m.queue, alert.ID, alert.StartTime, key, time.Now().Add(-4*time.Minute), notificationSeverityRank(alert.Level)))

			m.SendAlert(alert)
			// A newer reading may replace it while the window is open.
			repeat := alert.Clone()
			repeat.Reminder, repeat.LastSeen = false, time.Now()
			m.mu.Lock()
			if len(m.pendingAlerts) > 0 {
				m.addPendingFiringAlertLocked(repeat)
			}
			pending := m.pendingAlerts
			m.mu.Unlock()
			if !test.sent {
				require.Empty(t, pending)
				return
			}
			require.Len(t, pending, 1)
			job := notificationDeliveryJob{Type: "webhook", WebhookConfig: &hook, Alerts: pending}
			require.Len(t, m.filterFiringJobsByCooldown([]notificationDeliveryJob{job}), 1, "dropped when its window ended")
		})
	}
}
