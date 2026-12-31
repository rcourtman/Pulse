package notifications

import (
	"net"
	"net/textproto"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/rcourtman/pulse-go-rewrite/internal/alerts"
	"github.com/stretchr/testify/require"
)

// partialSMTPReceiver rejects selected senders, recipients or messages.
// Some replies deliberately mention the wrong step. Only the command that
// received the reply tells us what failed.
func partialSMTPReceiver(t *testing.T) (EmailConfig, <-chan []string) {
	t.Helper()
	listener, err := net.Listen("tcp4", "127.0.0.1:0")
	require.NoError(t, err)
	accepted := make(chan []string, 16)
	serve := func(raw net.Conn) {
		defer raw.Close()
		_ = raw.SetDeadline(time.Now().Add(5 * time.Second))
		conn := textproto.NewConn(raw)
		_ = conn.PrintfLine("220 localhost ESMTP")
		var recipients []string
		for {
			line, err := conn.ReadLine()
			if err != nil {
				return
			}
			command, argument, _ := strings.Cut(line, " ")
			switch command {
			case "MAIL":
				switch {
				case strings.Contains(argument, "refused@"):
					_ = conn.PrintfLine("550 5.7.1 RCPT TO failed")
				case strings.Contains(argument, "login@"):
					_ = conn.PrintfLine("530 5.7.0 Authentication required")
				default:
					_ = conn.PrintfLine("250 OK")
				}
			case "RCPT":
				switch {
				case strings.Contains(argument, "gone"):
					_ = conn.PrintfLine("550 5.1.1 No such user")
				case strings.Contains(argument, "banned"):
					_ = conn.PrintfLine("550 5.7.1 Refused")
					return
				case strings.Contains(argument, "busy"):
					_ = conn.PrintfLine("451 4.7.1 Try again later")
				default:
					recipients = append(recipients, argument)
					_ = conn.PrintfLine("250 OK")
				}
			case "DATA":
				if len(recipients) == 1 && strings.Contains(recipients[0], "nodata@") {
					_ = conn.PrintfLine("550 5.7.1 MAIL FROM failed")
					continue
				}
				_ = conn.PrintfLine("354 Send message")
				if _, err := conn.ReadDotBytes(); err != nil {
					return
				}
				if len(recipients) == 1 && strings.Contains(recipients[0], "oversize@") {
					_ = conn.PrintfLine("552 5.3.4 Too large")
					continue
				}
				// A completed send must already be observable by the test.
				accepted <- recipients
				if len(recipients) == 1 && strings.Contains(recipients[0], "unconfirmed@") {
					return
				}
				_ = conn.PrintfLine("250 Accepted")
			case "QUIT":
				_ = conn.PrintfLine("221 Bye")
				return
			default:
				_ = conn.PrintfLine("250 OK")
			}
		}
	}
	go func() {
		for {
			raw, err := listener.Accept()
			if err != nil {
				return
			}
			go serve(raw)
		}
	}()
	t.Cleanup(func() { _ = listener.Close() })
	_, rawPort, err := net.SplitHostPort(listener.Addr().String())
	require.NoError(t, err)
	port, err := strconv.Atoi(rawPort)
	require.NoError(t, err)
	return EmailConfig{Enabled: true, SMTPHost: "127.0.0.1", SMTPPort: port, From: "pulse@example.test", RateLimit: 100}, accepted
}

func TestAlertEmailReachesValidRecipientsWhenOneIsRefused(t *testing.T) {
	t.Parallel()
	for _, to := range [][]string{
		{"gone@example.test", "ops@example.test"},
		{"ops@example.test", "gone@example.test"},
	} {
		cfg, accepted := partialSMTPReceiver(t)
		cfg.To = to
		manager := NewNotificationManagerWithDataDir("", t.TempDir())
		t.Cleanup(manager.Stop)
		if err := manager.SetEmailConfig(cfg); err != nil {
			t.Fatal(err)
		}
		manager.SetNotifyOnResolve(true)
		manager.SetGroupingConfig(false, 0, false, false)
		alert := &alerts.Alert{ID: "disk", ResourceName: "nas", Node: "pve1", Type: "disk",
			Level: alerts.AlertLevelCritical, Message: "Disk full", StartTime: time.Now()}

		want := []string{"TO:<ops@example.test>"}
		manager.SendAlert(alert)
		select {
		case got := <-accepted:
			require.Equal(t, want, got)
		case <-time.After(10 * time.Second):
			t.Fatal("one refused address stopped the alert reaching anybody")
		}
		require.Eventually(t, func() bool {
			manager.mu.RLock()
			defer manager.mu.RUnlock()
			_, ok := manager.lastNotified[alert.ID]
			return ok
		}, 10*time.Second, 10*time.Millisecond)

		manager.CancelResolvedAlert(alert)
		manager.SendResolvedAlert(&alerts.ResolvedAlert{Alert: alert, ResolvedTime: time.Now()})
		select {
		case got := <-accepted:
			require.Equal(t, want, got)
		case <-time.After(10 * time.Second):
			t.Fatal("recovery was not sent to the recipient that got the alert")
		}
		awaitQueueIdle(t, manager.queue)
		require.Empty(t, accepted)
		entries, err := manager.GetDeliveryLog(time.Time{}, 10)
		require.NoError(t, err)
		require.Len(t, entries, 2)
		for i, kind := range []string{"email_resolved", "email"} {
			entry := entries[i]
			require.Equal(t, kind, entry.Type)
			require.True(t, entry.Success)
			require.Equal(t, DeliveryOutcomeSent, entry.Outcome)
			require.Equal(t, 1, entry.Attempts)
			if kind == "email_resolved" {
				// Offering the refused address again would leave another partial result.
				require.Empty(t, entry.FailureClass)
				require.Empty(t, entry.ErrorMessage)
				continue
			}
			require.Equal(t, "rejected", entry.FailureClass)
			require.Contains(t, entry.ErrorMessage, "refused")
			require.NotContains(t, entry.ErrorMessage, "@")
			require.NotContains(t, entry.ErrorMessage, "No such user")
		}
		stats, err := manager.queue.GetTelemetryStats(time.Time{})
		require.NoError(t, err)
		require.Equal(t, TelemetryStats{Attempts: 2, Deliveries: 2}, stats)
	}
}

func TestPartialEmailRetainsRefusalWhenAcknowledgementNeedsASecondWrite(t *testing.T) {
	t.Parallel()
	cfg, accepted := partialSMTPReceiver(t)
	cfg.To = []string{"ops@example.test", "gone@example.test"}
	m := NewNotificationManagerWithDeferredQueue("", t.TempDir())
	t.Cleanup(m.Stop)
	require.NoError(t, m.SetEmailConfig(cfg))
	m.SetGroupingConfig(false, 0, false, false)
	q := m.GetQueue()
	// The initial receipt is recorded while sending. The fallback writes
	// the same acknowledgement after scheduling local settlement.
	_, err := q.db.Exec(`CREATE TRIGGER reject_initial_ack BEFORE INSERT ON notification_audit
		WHEN NEW.success=1 AND (SELECT status FROM notification_queue WHERE id=NEW.notification_id)='sending'
		BEGIN SELECT RAISE(ABORT,'first write unavailable'); END`)
	require.NoError(t, err)
	m.SendAlert(isolationLinkedAlert("mail", "Disk full", time.Now()))
	require.NoError(t, m.StartQueueProcessing())
	require.Eventually(t, func() bool {
		rows, err := q.GetDeliveryLog(time.Time{}, 10)
		return err == nil && len(rows) == 1 && continuityQueueIdle(q)
	}, 10*time.Second, 5*time.Millisecond)
	retryContinuitySettlementNow(t, q)
	awaitQueueIdle(t, q)
	require.Len(t, accepted, 1)
	rows, err := q.GetDeliveryLog(time.Time{}, 10)
	require.NoError(t, err)
	require.Len(t, rows, 1)
	require.True(t, rows[0].Success)
	require.Equal(t, "rejected", rows[0].FailureClass)
	require.NotContains(t, rows[0].ErrorMessage, "@")
}

func TestPartialEmailDoesNotMarkAnEarlierAttemptAsFullySent(t *testing.T) {
	t.Parallel()
	cfg, accepted := partialSMTPReceiver(t)
	cfg.To = []string{"gone@example.test", "ops@example.test"}
	m := NewNotificationManagerWithDeferredQueue("", t.TempDir())
	t.Cleanup(m.Stop)
	require.NoError(t, m.SetEmailConfig(cfg))
	m.SetGroupingConfig(false, 0, false, false)
	m.SendAlert(isolationLinkedAlert("mail-retry", "Disk full", time.Now()))
	q := m.GetQueue()
	q.SetProcessor(func(row *QueuedNotification) error {
		if row.Attempts == 1 {
			return FailfWithClass(NotificationFailureServerError, "temporary refusal")
		}
		return m.ProcessQueuedNotification(row)
	})
	awaitQueueIdle(t, q)
	require.Len(t, accepted, 1)
	rows, err := q.GetDeliveryLog(time.Time{}, 10)
	require.NoError(t, err)
	require.Len(t, rows, 2)
	require.Equal(t, "retried", rows[1].FollowUp)
	require.Equal(t, "rejected", rows[0].FailureClass)
	require.Equal(t, 2, rows[0].Attempts)
	require.True(t, rows[0].Success)
}

func TestEmailRefusalListsEachMailboxOnce(t *testing.T) {
	t.Parallel()
	cfg, accepted := partialSMTPReceiver(t)
	cfg.To = []string{
		"gone@example.test", "Duty <ops@example.test>",
		"Former <gone@example.test>", "ops@example.test",
	}
	err := newEmailDeliveryManager(cfg, cfg.To).sendEmailOnceWithOptions("test", "<p>test</p>", "test", nil, "")
	var partial *EmailRecipientsRefusedError
	require.ErrorAs(t, err, &partial)
	require.Equal(t, []string{"gone@example.test"}, partial.Recipients)
	select {
	case recipients := <-accepted:
		require.Equal(t, []string{"TO:<ops@example.test>"}, recipients)
	case <-time.After(5 * time.Second):
		t.Fatal("no delivery to the valid recipient")
	}
}

func TestEmailTestReportsRefusedRecipient(t *testing.T) {
	t.Parallel()
	cfg, _ := partialSMTPReceiver(t)
	cfg.To = []string{"ops@example.test", "gone@example.test"}
	manager := NewNotificationManagerWithDataDir("", t.TempDir())
	t.Cleanup(manager.Stop)
	err := manager.SendTestNotificationWithConfig("email", &cfg, nil)
	require.ErrorContains(t, err, "gone@example.test")
	require.NotContains(t, err.Error(), "email failed after")
	require.Equal(t, NotificationFailureRejected, ClassifyNotificationFailureError(err))
}

func TestEmailWaitsForTemporarilyRefusedRecipient(t *testing.T) {
	t.Parallel()
	cfg, accepted := partialSMTPReceiver(t)
	cfg.To = []string{"ops@example.test", "busy@example.test"}
	err := newEmailDeliveryManager(cfg, cfg.To).sendEmailOnceWithOptions("test", "<p>test</p>", "test", nil, "")
	require.Equal(t, NotificationFailureServerError, ClassifyNotificationFailureError(err))
	require.Empty(t, accepted, "a retry would send a duplicate to the address already served")
}

// A server may refuse a recipient and hang up. The refusal is what the person
// can act on, not the lost connection that follows it.
func TestEmailReportsRefusalWhenServerHangsUp(t *testing.T) {
	t.Parallel()
	cfg, _ := partialSMTPReceiver(t)
	cfg.To = []string{"banned@example.test", "ops@example.test"}
	err := NewEnhancedEmailManager(EmailProviderConfig{EmailConfig: cfg}).SendEmailWithRetry("subject", "<p>body</p>", "body")
	require.ErrorContains(t, err, "550")
	require.Equal(t, NotificationFailureRejected, ClassifyNotificationFailureError(err))
}

func TestEmailRefusalDisconnectKeepsRemainingRecipientsAcrossRestart(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		name      string
		to        []string
		remaining []emailRecipientSet
	}{
		{"first", []string{"banned", "ops", "backup"}, []emailRecipientSet{"1r1"}},
		{"middle", []string{"ops", "banned", "backup"}, []emailRecipientSet{"1r1"}},
		{"last", []string{"ops", "backup", "banned"}, []emailRecipientSet{"1r1"}},
		{"two closed sessions", []string{"banned", "ops", "banned2", "backup"}, []emailRecipientSet{"11r1", "1rr1"}},
		{"two refusals together", []string{"ops", "gone", "banned", "backup"}, []emailRecipientSet{"1rr1"}},
		{"another refusal on retry", []string{"ops", "banned", "gone", "backup"}, []emailRecipientSet{"1r11"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			dir := t.TempDir()
			cfg, accepted := partialSMTPReceiver(t)
			for _, name := range tc.to {
				cfg.To = append(cfg.To, name+"@example.test")
			}
			open := func() *NotificationManager {
				m := deferredContinuityManager(t, dir)
				require.NoError(t, m.SetEmailConfig(cfg))
				m.SetNotifyOnResolve(true)
				return m
			}
			m := open()
			a := isolationLinkedAlert("disk", "Disk full", time.Now())
			m.SendAlert(a)
			for i, mask := range tc.remaining {
				q := m.GetQueue()
				require.NoError(t, m.StartQueueProcessing())
				require.Eventually(t, func() bool {
					log, err := m.GetDeliveryLog(time.Time{}, 20)
					return err == nil && len(log) == i+1
				}, 5*time.Second, 5*time.Millisecond)
				rows := quietReplayRows(t, q)
				require.Len(t, rows, 1)
				require.Equal(t, QueueStatusPending, rows[0].Status)
				require.Equal(t, mask, rows[0].recoveryRecipients)
				require.Equal(t, i+1, rows[0].Attempts)
				require.Empty(t, accepted)

				m.Stop()
				m = open()
				q = m.GetQueue()
				// Bring forward the saved retry without touching its envelope.
				_, err := q.db.Exec("UPDATE notification_queue SET next_retry_at=0 WHERE status='pending'")
				require.NoError(t, err)
			}
			require.NoError(t, m.StartQueueProcessing())
			awaitQueueIdle(t, m.GetQueue())
			want := []string{"TO:<ops@example.test>", "TO:<backup@example.test>"}
			require.Len(t, accepted, 1)
			require.Equal(t, want, <-accepted)
			m.Stop()
			m = open()
			require.NoError(t, m.StartQueueProcessing())
			m.CancelResolvedAlert(a)
			m.SendResolvedAlert(&alerts.ResolvedAlert{Alert: a, ResolvedTime: time.Now()})
			awaitQueueIdle(t, m.GetQueue())
			require.Len(t, accepted, 1)
			require.Equal(t, want, <-accepted)

			log, err := m.GetDeliveryLog(time.Time{}, 20)
			require.NoError(t, err)
			require.Len(t, log, len(tc.remaining)+2)
			require.True(t, log[0].Success)
			require.Equal(t, "email_resolved", log[0].Type)
			require.Empty(t, log[0].FailureClass)
			require.True(t, log[1].Success)
			require.Equal(t, "rejected", log[1].FailureClass)
			require.NotContains(t, log[1].ErrorMessage, "@")
			require.Equal(t, len(tc.remaining)+1, log[1].Attempts)
			for _, earlier := range log[2:] {
				require.False(t, earlier.Success)
				require.Equal(t, "connectivity", earlier.FailureClass)
				require.Equal(t, "interrupted", earlier.ConnectionIssue)
				require.Equal(t, "recipient", earlier.EmailRefusal)
				require.Equal(t, "The mail server disconnected after refusing an address, before Pulse sent the message.", earlier.ErrorMessage)
			}
		})
	}
}

func TestEmailRefusalDisconnectAppliesOnlyToThisMessage(t *testing.T) {
	t.Parallel()
	cfg, accepted := partialSMTPReceiver(t)
	cfg.To = []string{"banned@example.test", "ops@example.test"}
	manager := NewEnhancedEmailManager(emailProviderConfigFor(cfg, cfg.To, 1, 0))
	for range 2 {
		err := manager.SendEmailWithRetry("Notice", "Body", "Body")
		var partial *EmailRecipientsRefusedError
		require.ErrorAs(t, err, &partial)
		require.Equal(t, []string{"banned@example.test"}, partial.Recipients)
		require.Equal(t, emailRecipientSet("01"), partial.accepted)
		require.Len(t, accepted, 1)
		require.Equal(t, []string{"TO:<ops@example.test>"}, <-accepted)
		require.Empty(t, manager.recoveryRecipients)
	}
	m := deferredContinuityManager(t, t.TempDir())
	err := m.SendTestNotificationWithConfig("email", &cfg, nil)
	require.ErrorContains(t, err, "550")
	require.ErrorContains(t, err, "banned@example.test")
	require.False(t, someEmailRecipientsRefused(err))
	step, reason := ClassifyNotificationFailureError(err).EmailRefusal(err)
	require.Equal(t, "recipient", step)
	require.Contains(t, reason, "550")
	require.Empty(t, accepted, "a manual test must stop at the first result")
}

func TestEmailRefusalDisconnectKeepsEarlierRecoveryRestrictions(t *testing.T) {
	t.Parallel()
	cfg, accepted := partialSMTPReceiver(t)
	cfg.To = []string{"banned@example.test", "ops@example.test", "other@example.test"}
	m := NewEnhancedEmailManager(emailProviderConfigFor(cfg, cfg.To, 1, 0))
	m.recoveryRecipients = "110"
	err := m.SendEmailWithRetry("Resolved", "Body", "Body")
	var partial *EmailRecipientsRefusedError
	require.ErrorAs(t, err, &partial)
	require.Equal(t, []string{"banned@example.test"}, partial.Recipients)
	require.Equal(t, emailRecipientSet("010"), partial.accepted)
	require.Len(t, accepted, 1)
	require.Equal(t, []string{"TO:<ops@example.test>"}, <-accepted)
	require.Equal(t, emailRecipientSet("110"), m.recoveryRecipients)
}

func TestEmailRefusalDisconnectAfterBodyRemainsUnconfirmed(t *testing.T) {
	t.Parallel()
	cfg, accepted := partialSMTPReceiver(t)
	cfg.To = []string{"gone@example.test", "unconfirmed@example.test"}
	m := NewEnhancedEmailManager(emailProviderConfigFor(cfg, cfg.To, 2, 0))
	err := m.SendEmailWithRetry("Notice", "Body", "Body")
	var lost *EmailAcceptanceUnconfirmedError
	require.ErrorAs(t, err, &lost)
	require.False(t, someEmailRecipientsRefused(err))
	require.Len(t, accepted, 1)
	require.Equal(t, []string{"TO:<unconfirmed@example.test>"}, <-accepted)
}
