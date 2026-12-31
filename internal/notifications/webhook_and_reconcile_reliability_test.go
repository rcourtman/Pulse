package notifications

import (
	"bufio"
	"context"
	"crypto/tls"
	"crypto/x509"
	"encoding/json"
	"fmt"
	"net"
	"net/http"
	"net/url"
	"strings"
	"sync/atomic"
	"testing"
	"time"
	"unicode/utf8"

	"github.com/rcourtman/pulse-go-rewrite/internal/alerts"
)

func TestIsRetryableWebhookErrorStopsOnStructuredTLSCertificateErrors(t *testing.T) {
	t.Parallel()

	certErrors := []struct {
		name string
		err  error
	}{
		{name: "cert verification", err: &tls.CertificateVerificationError{Err: x509.UnknownAuthorityError{}}},
		{name: "unknown authority", err: x509.UnknownAuthorityError{}},
		{name: "hostname mismatch", err: x509.HostnameError{Host: "hooks.example.test"}},
		{name: "invalid cert", err: x509.CertificateInvalidError{Reason: x509.Expired}},
		{name: "record header", err: tls.RecordHeaderError{Msg: "first record does not look like a TLS handshake"}},
	}
	for _, tc := range certErrors {
		t.Run(tc.name, func(t *testing.T) {
			wrapped := &url.Error{Op: "Post", URL: "https://hooks.example.test/alerts", Err: tc.err}
			if isRetryableWebhookError(wrapped) {
				t.Fatalf("structured TLS error %T should not be retryable", tc.err)
			}
		})
	}

	var attempts atomic.Int32
	nm := &NotificationManager{
		webhookClient: &http.Client{
			Transport: confidentialityTransport(func(*http.Request) (*http.Response, error) {
				attempts.Add(1)
				return nil, x509.UnknownAuthorityError{}
			}),
		},
	}
	nm.resolveWebhookIPs = func(context.Context, string) ([]net.IP, error) {
		return []net.IP{net.ParseIP("93.184.216.34")}, nil
	}

	err := nm.sendWebhookWithRetry(EnhancedWebhookConfig{
		WebhookConfig: WebhookConfig{Name: "bad-cert", URL: "https://hooks.example.test/alerts"},
		RetryEnabled:  true,
		RetryCount:    3,
	}, []byte(`{"test":true}`), "tls:alert")
	if err == nil {
		t.Fatal("expected TLS failure")
	}
	if got := attempts.Load(); got != 1 {
		t.Fatalf("attempts = %d, want 1 (must not retry deterministic certificate error)", got)
	}
}

func TestResolvedEmailKeepsThreadHeadersWithNilSlot(t *testing.T) {
	t.Parallel()

	now := time.Now().UTC().Truncate(time.Second)
	alert := &alerts.Alert{
		ID:           "vm-101-cpu",
		Type:         "cpu",
		Level:        alerts.AlertLevelCritical,
		ResourceID:   "vm-101",
		ResourceName: "db-1",
		Node:         "pve-1",
		Message:      "CPU high",
		StartTime:    now.Add(-5 * time.Minute),
	}

	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("listen SMTP: %v", err)
	}
	defer ln.Close()

	dataCh := make(chan string, 1)
	go func() {
		conn, err := ln.Accept()
		if err != nil {
			return
		}
		defer conn.Close()
		rw := bufio.NewReadWriter(bufio.NewReader(conn), bufio.NewWriter(conn))
		writeLine := func(line string) {
			_, _ = rw.WriteString(line + "\r\n")
			_ = rw.Flush()
		}
		writeLine("220 test.local ESMTP")
		var data strings.Builder
		inData := false
		for {
			line, err := rw.ReadString('\n')
			if err != nil {
				return
			}
			trimmed := strings.TrimRight(line, "\r\n")
			if inData {
				if trimmed == "." {
					inData = false
					writeLine("250 OK")
					dataCh <- data.String()
					continue
				}
				data.WriteString(line)
				continue
			}
			upper := strings.ToUpper(trimmed)
			switch {
			case strings.HasPrefix(upper, "EHLO"), strings.HasPrefix(upper, "HELO"):
				writeLine("250-test.local")
				writeLine("250 OK")
			case strings.HasPrefix(upper, "MAIL FROM:"), strings.HasPrefix(upper, "RCPT TO:"):
				writeLine("250 OK")
			case upper == "DATA":
				inData = true
				writeLine("354 End data with <CR><LF>.<CR><LF>")
			case upper == "QUIT":
				writeLine("221 Bye")
				return
			default:
				writeLine("250 OK")
			}
		}
	}()

	host, portStr, _ := net.SplitHostPort(ln.Addr().String())
	var port int
	_, _ = fmt.Sscanf(portStr, "%d", &port)

	nm := NewNotificationManager("https://pulse.example.test")
	defer nm.Stop()
	emailCfg := EmailConfig{
		Enabled:  true,
		SMTPHost: host,
		SMTPPort: port,
		From:     "alerts@example.test",
		To:       []string{"ops@example.test"},
	}
	err = nm.sendAlertEmail(notificationDeliveryJob{
		Type:        "email",
		Event:       eventResolved,
		Alerts:      []*alerts.Alert{nil, alert},
		EmailConfig: &emailCfg,
		ResolvedAt:  now,
	})
	if err != nil {
		t.Fatalf("sendAlertEmail: %v", err)
	}

	select {
	case rawMsg := <-dataCh:
		wantThreadID := alertThreadMessageID(alert.ID, alert.StartTime)
		if !strings.Contains(rawMsg, "In-Reply-To: "+wantThreadID) {
			t.Fatalf("resolved email lost thread header %q:\n%s", wantThreadID, rawMsg)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("timed out waiting for SMTP message")
	}
}

func TestReconcileDeliveryDestinationsClearsInMemoryReceipts(t *testing.T) {
	t.Parallel()

	nm := NewNotificationManager("https://pulse.example.test")
	defer nm.Stop()
	q, err := NewNotificationQueue(t.TempDir())
	if err != nil {
		t.Fatalf("NewNotificationQueue: %v", err)
	}
	nm.mu.Lock()
	nm.queue = q
	nm.mu.Unlock()

	hook := WebhookConfig{
		ID:      "hook-retired",
		Name:    "retired",
		URL:     "https://hooks.example.test/retired",
		Enabled: true,
		Service: "generic",
	}
	job := notificationDeliveryJob{Type: "webhook", WebhookConfig: &hook}
	destKey := notificationDeliveryDestinationKey(job)
	fp := notificationDeliveryConfigurationFingerprint(job)
	epoch, err := nm.queue.activateDeliveryDestination(destKey, fp)
	if err != nil {
		t.Fatalf("activateDeliveryDestination: %v", err)
	}

	alert := &alerts.Alert{ID: "alert-1", Level: alerts.AlertLevelCritical, StartTime: time.Now().UTC().Truncate(time.Second)}
	receiptKey := notificationDeliveryReceiptKey(alert, destKey)
	nm.mu.Lock()
	if nm.deliveryCooldown == nil {
		nm.deliveryCooldown = make(map[string]notificationRecord)
	}
	if nm.deliveryReceipts == nil {
		nm.deliveryReceipts = make(map[string]struct{})
	}
	if nm.deliveryReceiptLevels == nil {
		nm.deliveryReceiptLevels = make(map[string]alerts.AlertLevel)
	}
	nm.deliveryCooldown[receiptKey] = notificationRecord{lastSent: time.Now(), alertStart: alert.StartTime, level: alert.Level}
	nm.deliveryReceipts[receiptKey] = struct{}{}
	nm.deliveryReceiptLevels[receiptKey] = alert.Level
	nm.webhooks = nil
	nm.mu.Unlock()
	nm.keepUnsavedReceipt(alert, destKey, epoch, time.Now())

	if err := nm.reconcileDeliveryDestinations(); err != nil {
		t.Fatalf("reconcileDeliveryDestinations: %v", err)
	}

	nm.mu.RLock()
	_, hasCooldown := nm.deliveryCooldown[receiptKey]
	_, hasReceipt := nm.deliveryReceipts[receiptKey]
	_, hasLevel := nm.deliveryReceiptLevels[receiptKey]
	unsavedCount := len(nm.unsavedReceipts)
	nm.mu.RUnlock()

	if hasCooldown || hasReceipt || hasLevel || unsavedCount != 0 {
		t.Fatalf("retired destination leaked in-memory state: cooldown=%v receipt=%v level=%v unsaved=%d",
			hasCooldown, hasReceipt, hasLevel, unsavedCount)
	}
}

func TestDestinationWorkerStopsImmediatelyWhenPausedMidBatch(t *testing.T) {
	t.Parallel()

	// Drive deliveries solely via processBatch so buffered Enqueue wakeups do
	// not let a background processQueue worker claim the destination first.
	now := time.Now().UTC().Truncate(time.Second)
	q := newQuietReplayQueue(t, t.TempDir(), &now)

	cfg, _ := json.Marshal(WebhookConfig{ID: "hook-1", Name: "hook-1", URL: "https://hooks.example.test/p", Enabled: true})
	for i := 0; i < 3; i++ {
		if err := q.Enqueue(&QueuedNotification{
			ID:          fmt.Sprintf("pause-row-%d", i),
			Type:        "webhook",
			Alerts:      []*alerts.Alert{{ID: fmt.Sprintf("a-%d", i), StartTime: now}},
			Config:      cfg,
			MaxAttempts: 3,
		}); err != nil {
			t.Fatalf("Enqueue %d: %v", i, err)
		}
	}

	var processed atomic.Int32
	q.installProcessor(func(notif *QueuedNotification) error {
		if processed.Add(1) == 1 {
			q.setPaused(true)
		}
		return nil
	})

	q.processBatch()

	if got := processed.Load(); got != 1 {
		t.Fatalf("processed = %d, want 1 after mid-batch pause", got)
	}
	stats, err := q.GetQueueStats()
	if err != nil {
		t.Fatalf("GetQueueStats: %v", err)
	}
	if stats[string(QueueStatusPending)] != 2 {
		t.Fatalf("pending = %d, want 2 remaining rows untouched while paused", stats[string(QueueStatusPending)])
	}
}

func TestPushoverAndDiscordGroupedOversizedPrimaryPreservesOmissionCount(t *testing.T) {
	t.Parallel()

	now := time.Now().UTC()

	t.Run("pushover trims oversized primary so omission count and footer survive", func(t *testing.T) {
		receiver := &fakePushover{}
		server := newIPv4HTTPServer(t, http.HandlerFunc(receiver.handler))
		defer server.Close()
		manager := newPushoverTestManager(t, server.Client())

		hook := WebhookConfig{
			ID:      "pushover-long-primary",
			Name:    "pushover-long-primary",
			URL:     server.URL + "/1/messages.json",
			Service: "pushover",
			Enabled: true,
			CustomFields: map[string]string{
				"token": "synthetic-app-token",
				"user":  "synthetic-user-key",
			},
		}
		batch := []*alerts.Alert{
			{
				ID:           "a-0",
				Type:         "cpu",
				Level:        alerts.AlertLevelCritical,
				ResourceName: "db-primary",
				Node:         "pve-1",
				Message:      strings.Repeat("primary-detail ", 90),
				Value:        98,
				Threshold:    90,
				StartTime:    now.Add(-5 * time.Minute),
			},
			{ID: "a-1", Type: "memory", Level: alerts.AlertLevelWarning, ResourceName: "app-1", Node: "pve-1", Message: "Memory high", StartTime: now.Add(-4 * time.Minute)},
			{ID: "a-2", Type: "disk", Level: alerts.AlertLevelWarning, ResourceName: "app-2", Node: "pve-1", Message: "Disk high", StartTime: now.Add(-3 * time.Minute)},
		}

		if err := manager.sendGroupedWebhook(hook, batch); err != nil {
			t.Fatalf("Pushover rejected oversized-primary group: %v", err)
		}
		msg, _ := receiver.lastBody(t)["message"].(string)
		if utf8.RuneCountInString(msg) > pushoverMessageLimit {
			t.Fatalf("message length %d > %d", utf8.RuneCountInString(msg), pushoverMessageLimit)
		}
		if !strings.Contains(msg, "2 more alerts:") || !strings.Contains(msg, "more not shown") {
			t.Fatalf("oversized primary wiped out grouped count/omission notice: %s", msg)
		}
		if !strings.Contains(msg, "• Resource: db-primary") || !strings.Contains(msg, "• Duration:") {
			t.Fatalf("oversized primary wiped out Pushover details footer: %s", msg)
		}
	})

	t.Run("discord trims oversized primary so group count and omission notice survive", func(t *testing.T) {
		nm, discord, webhook := newFakeDiscordManager(t)
		defer nm.Stop()

		batch := []*alerts.Alert{
			{
				ID:           "d-0",
				Type:         "cpu",
				Level:        alerts.AlertLevelCritical,
				ResourceName: "db-primary",
				Node:         "pve-1",
				Message:      strings.Repeat("discord_primary_detail ", 220),
				Value:        98,
				Threshold:    90,
				StartTime:    now.Add(-5 * time.Minute),
			},
			{ID: "d-1", Type: "memory", Level: alerts.AlertLevelWarning, ResourceName: "app-1", Node: "pve-1", Message: "Memory high", StartTime: now.Add(-4 * time.Minute)},
			{ID: "d-2", Type: "disk", Level: alerts.AlertLevelWarning, ResourceName: "app-2", Node: "pve-1", Message: "Disk high", StartTime: now.Add(-3 * time.Minute)},
		}

		if err := nm.sendGroupedWebhook(webhook, batch); err != nil {
			t.Fatalf("Discord rejected oversized-primary group: %v", err)
		}
		embed := firstEmbed(t, discord.lastBody(t))
		desc, _ := embed["description"].(string)
		if utf8.RuneCountInString(desc) > discordEmbedDescriptionLimit {
			t.Fatalf("description length %d > %d", utf8.RuneCountInString(desc), discordEmbedDescriptionLimit)
		}
		if !strings.Contains(desc, "| 2 more alerts:") || !strings.Contains(desc, "more not shown") {
			t.Fatalf("oversized primary wiped out Discord group count/omission notice: %.200q ... %.200q", desc, desc[max(0, len(desc)-200):])
		}
	})
}
