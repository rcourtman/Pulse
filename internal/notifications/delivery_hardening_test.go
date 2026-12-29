package notifications

import (
	"testing"
	"time"

	"github.com/rcourtman/pulse-go-rewrite/internal/alerts"
	"github.com/stretchr/testify/require"
)

func TestSetEmailConfigPreservesRateLimiterAcrossNonTransportEdits(t *testing.T) {
	t.Parallel()

	nm := NewNotificationManagerWithDeferredQueue("", t.TempDir())
	defer nm.Stop()

	base := EmailConfig{
		Enabled:   true,
		Provider:  "SendGrid",
		SMTPHost:  "smtp.sendgrid.net",
		SMTPPort:  587,
		Username:  "apikey",
		Password:  "secret-1",
		From:      "pulse@example.test",
		To:        []string{"ops-a@example.test"},
		StartTLS:  true,
		RateLimit: 10,
	}
	require.NoError(t, nm.SetEmailConfig(base))

	nm.mu.RLock()
	initialMgr := nm.emailManager
	nm.mu.RUnlock()
	require.NotNil(t, initialMgr)
	require.Equal(t, "SendGrid", initialMgr.config.Provider)

	// Record sends against the initial transport's rate limiter.
	initialMgr.rateLimit.mu.Lock()
	initialMgr.rateLimit.sentCount = 4
	initialMgr.rateLimit.lastSent = time.Now()
	initialMgr.rateLimit.mu.Unlock()

	// Edit recipients, branding, and rate limit without changing the SMTP transport.
	edited := base
	edited.To = []string{"ops-b@example.test"}
	edited.SubjectPrefix = "[Prod]"
	edited.RateLimit = 5
	require.NoError(t, nm.SetEmailConfig(edited))

	nm.mu.RLock()
	afterEditMgr := nm.emailManager
	nm.mu.RUnlock()
	require.Same(t, initialMgr.rateLimit, afterEditMgr.rateLimit, "non-transport edits must preserve the active rate-limit window")
	require.Equal(t, 5, afterEditMgr.config.RateLimit)
	require.Equal(t, "SendGrid", afterEditMgr.config.Provider)
	afterEditMgr.rateLimit.mu.Lock()
	require.Equal(t, 4, afterEditMgr.rateLimit.sentCount)
	afterEditMgr.rateLimit.mu.Unlock()

	// Changing the SMTP host must allocate a fresh rate limiter.
	moved := edited
	moved.SMTPHost = "smtp.mailgun.org"
	moved.Provider = "Mailgun"
	require.NoError(t, nm.SetEmailConfig(moved))

	nm.mu.RLock()
	afterMoveMgr := nm.emailManager
	nm.mu.RUnlock()
	require.NotSame(t, initialMgr.rateLimit, afterMoveMgr.rateLimit, "changing SMTP transport should start a fresh rate-limit window")
	require.Equal(t, "Mailgun", afterMoveMgr.config.Provider)
}

func TestCancelAlertCleansDeliveryCooldownPerOccurrence(t *testing.T) {
	t.Parallel()

	oldStart := time.Now().Add(-10 * time.Minute).UTC().Truncate(time.Second)
	newStart := time.Now().Add(-1 * time.Minute).UTC().Truncate(time.Second)
	oldAlert := &alerts.Alert{ID: "node1-mem", Level: alerts.AlertLevelWarning, StartTime: oldStart}
	newAlert := &alerts.Alert{ID: "node1-mem", Level: alerts.AlertLevelCritical, StartTime: newStart}
	otherAlert := &alerts.Alert{ID: "node2-mem", Level: alerts.AlertLevelWarning, StartTime: oldStart}

	t.Run("queueless", func(t *testing.T) {
		nm := &NotificationManager{
			lastNotified:     make(map[string]notificationRecord),
			deliveryCooldown: make(map[string]notificationRecord),
		}
		require.Nil(t, nm.queue)

		nm.cacheDeliveryReceipt(oldAlert, "webhook:dest-1", oldStart.Add(5*time.Second), eventAlert)
		nm.cacheDeliveryReceipt(newAlert, "webhook:dest-1", newStart.Add(5*time.Second), eventAlert)
		nm.cacheDeliveryReceipt(otherAlert, "webhook:dest-1", oldStart.Add(5*time.Second), eventAlert)

		oldKey := notificationDeliveryReceiptKey(oldAlert, "webhook:dest-1")
		newKey := notificationDeliveryReceiptKey(newAlert, "webhook:dest-1")
		otherKey := notificationDeliveryReceiptKey(otherAlert, "webhook:dest-1")

		// Cancelling the older occurrence clears only the older cooldown entry.
		nm.CancelResolvedAlert(oldAlert)
		nm.mu.RLock()
		_, hasOld := nm.deliveryCooldown[oldKey]
		_, hasNew := nm.deliveryCooldown[newKey]
		_, hasOther := nm.deliveryCooldown[otherKey]
		nm.mu.RUnlock()
		require.False(t, hasOld, "resolved occurrence cooldown should be removed in queue-less mode")
		require.True(t, hasNew, "newer occurrence cooldown must survive cancelling an older occurrence")
		require.True(t, hasOther, "unrelated alert cooldown must survive")

		// Cancelling without a start timestamp clears all occurrences for that alert ID.
		nm.CancelAlert(newAlert.ID)
		nm.mu.RLock()
		_, hasNew = nm.deliveryCooldown[newKey]
		_, hasOther = nm.deliveryCooldown[otherKey]
		nm.mu.RUnlock()
		require.False(t, hasNew, "CancelAlert should clear remaining occurrences for the alert ID")
		require.True(t, hasOther, "unrelated alert cooldown must survive CancelAlert")
	})

	t.Run("queued_preserves_newer_occurrence", func(t *testing.T) {
		nm := NewNotificationManagerWithDeferredQueue("", t.TempDir())
		defer nm.Stop()
		require.NotNil(t, nm.queue)

		oldKey := notificationDeliveryReceiptKey(oldAlert, "webhook:dest-1")
		newKey := notificationDeliveryReceiptKey(newAlert, "webhook:dest-1")
		nm.mu.Lock()
		if nm.deliveryCooldown == nil {
			nm.deliveryCooldown = make(map[string]notificationRecord)
		}
		nm.deliveryCooldown[oldKey] = notificationRecord{lastSent: oldStart, alertStart: oldStart, level: oldAlert.Level}
		nm.deliveryCooldown[newKey] = notificationRecord{lastSent: newStart, alertStart: newStart, level: newAlert.Level}
		nm.mu.Unlock()

		nm.CancelResolvedAlert(oldAlert)
		nm.mu.RLock()
		_, hasOld := nm.deliveryCooldown[oldKey]
		_, hasNew := nm.deliveryCooldown[newKey]
		nm.mu.RUnlock()
		require.False(t, hasOld)
		require.True(t, hasNew, "cancelling an older occurrence must not wipe a newer occurrence's cooldown")
	})
}
