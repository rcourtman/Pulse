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

// partialSMTPReceiver refuses any recipient containing "gone" for good, any
// containing "banned" while hanging up, and any containing "busy" for now, and reports the envelope of each accepted message.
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
				_ = conn.PrintfLine("354 Send message")
				if _, err := conn.ReadDotBytes(); err != nil {
					return
				}
				_ = conn.PrintfLine("250 Accepted")
				accepted <- recipients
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
