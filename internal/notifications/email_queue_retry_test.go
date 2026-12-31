package notifications

import (
	"sync/atomic"
	"testing"
	"time"

	"github.com/rcourtman/pulse-go-rewrite/internal/alerts"
	"github.com/stretchr/testify/require"
)

// The same server accepts the second try for both the firing and recovery.
// Every refused transaction must get back to the queue, even when a second
// connection would succeed. Otherwise the destination worker sits in a local
// sleep, and neither the refusal nor the retry is visible in the activity log.
func TestQueuedSMTPAttemptsMatchDeliveryLog(t *testing.T) {
	t.Parallel()
	var attempts atomic.Int32
	server, connections, accepted := smtpServerWithDataVerdict(t, "plain", func([]byte) int {
		if attempts.Add(1)%2 != 0 {
			return 451
		}
		return 250
	}, "221 Bye")
	cfg := server.config.EmailConfig
	cfg.Enabled = true
	m := withZeroEmailRetryDelay(NewNotificationManagerWithDeferredQueue("", t.TempDir()))
	t.Cleanup(m.Stop)
	require.NoError(t, m.SetEmailConfig(cfg))
	m.SetGroupingConfig(false, 0, false, false)
	alert := isolationLinkedAlert("mail-retry", "CPU high", time.Now().Add(-time.Minute))
	m.SendAlert(alert)
	require.NoError(t, m.StartQueueProcessing())
	awaitQueueIdle(t, m.queue)
	require.Equal(t, int32(1), accepted.Load())

	m.SendResolvedAlert(&alerts.ResolvedAlert{Alert: alert, ResolvedTime: time.Now()})
	awaitQueueIdle(t, m.queue)
	require.Equal(t, int32(2), accepted.Load())
	require.Equal(t, int32(4), connections.Load())
	entries, err := m.queue.GetDeliveryLog(time.Now().Add(-time.Hour), 10)
	require.NoError(t, err)
	require.Len(t, entries, 4)
	for i, kind := range []string{"email_resolved", "email"} {
		sent, refused := entries[i*2], entries[i*2+1]
		require.Equal(t, kind, sent.Type)
		require.Equal(t, kind, refused.Type)
		require.Equal(t, refused.NotificationID, sent.NotificationID)
		require.Equal(t, DeliveryOutcomeRetry, refused.Outcome)
		require.Equal(t, "mail server declined the message (SMTP 451)", refused.ErrorMessage)
		require.Equal(t, string(NotificationFailureServerError), refused.FailureClass)
		require.Equal(t, 1, refused.Attempts)
		require.Equal(t, DeliveryOutcomeSent, sent.Outcome)
		require.Equal(t, 2, sent.Attempts)
	}

	// The envelope snapshot shares its rate window with the saved manager.
	// Its retry policy must not leak into sends without a durable queue.
	require.NoError(t, m.sendAlertEmail(notificationDeliveryJob{Type: "email", Event: eventAlert, EmailConfig: &cfg, Alerts: []*alerts.Alert{alert}}))
	require.Equal(t, int32(6), connections.Load())
	require.Equal(t, int32(3), accepted.Load())
}

// A temporary refusal must be visible to the person testing the relay.
// Only a second explicit request may use the next successful connection.
func TestManualEmailReturnsFirstSMTPVerdict(t *testing.T) {
	t.Parallel()
	for _, method := range []string{"saved", "edited", "different server"} {
		t.Run(method, func(t *testing.T) {
			var attempts atomic.Int32
			server, connections, accepted := smtpServerWithDataVerdict(t, "plain", func([]byte) int {
				if attempts.Add(1)%2 == 1 {
					return 451
				}
				return 250
			}, "221 Bye")
			cfg := server.config.EmailConfig
			cfg.Enabled = true
			m := withZeroEmailRetryDelay(NewNotificationManagerWithDeferredQueue("", t.TempDir()))
			t.Cleanup(m.Stop)
			saved := cfg
			if method == "different server" {
				saved.SMTPPort = 1
			}
			require.NoError(t, m.SetEmailConfig(saved))
			send := func() error {
				if method == "saved" {
					return m.SendTestNotification("email")
				}
				cfg.SubjectPrefix = "Edited"
				return m.SendTestNotificationWithConfig("email", &cfg, nil)
			}

			err := send()
			require.ErrorContains(t, err, "email failed after 1 attempt:")
			require.Equal(t, NotificationFailureServerError, ClassifyNotificationFailureError(err))
			require.Equal(t, int32(1), connections.Load())
			require.Zero(t, accepted.Load())
			require.NoError(t, send())
			require.Equal(t, int32(2), connections.Load())
			require.Equal(t, int32(1), accepted.Load())
			entries, err := m.queue.GetDeliveryLog(time.Now().Add(-time.Hour), 10)
			require.NoError(t, err)
			require.Empty(t, entries)
			// The same transport still retries ordinary direct mail.
			require.NoError(t, m.sendHTMLEmailWithError("Report", "<p>Report</p>", "Report", cfg))
			require.Equal(t, int32(4), connections.Load())
			require.Equal(t, int32(2), accepted.Load())
		})
	}
}
