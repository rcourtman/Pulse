package notifications

import (
	"bufio"
	"context"
	"crypto/tls"
	"crypto/x509"
	"encoding/json"
	"fmt"
	"io"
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

func TestResolvedWebhookAndEmailCompactNilAlerts(t *testing.T) {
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

	t.Run("generic webhook compacts nil entries", func(t *testing.T) {
		var body []byte
		server := newIPv4HTTPServer(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			body, _ = io.ReadAll(r.Body)
			w.WriteHeader(http.StatusOK)
		}))
		defer server.Close()

		nm := createTestNotificationManager(t)
		nm.webhookClient = server.Client()
		hook := WebhookConfig{Name: "generic", URL: server.URL + "/hook", Enabled: true, Service: "generic"}
		if err := nm.sendResolvedWebhook(hook, []*alerts.Alert{nil, alert, nil}, now); err != nil {
			t.Fatalf("sendResolvedWebhook: %v", err)
		}

		var payload map[string]any
		if err := json.Unmarshal(body, &payload); err != nil {
			t.Fatalf("unmarshal payload: %v", err)
		}
		if payload["count"] != float64(1) {
			t.Fatalf("count = %v, want 1", payload["count"])
		}
		if payload["alertIdentifier"] != alert.ID {
			t.Fatalf("alertIdentifier = %v, want %q", payload["alertIdentifier"], alert.ID)
		}
		if rawAlerts, ok := payload["alerts"].([]any); !ok || len(rawAlerts) != 1 {
			t.Fatalf("alerts = %#v, want 1 non-nil alert", payload["alerts"])
		}
	})

	t.Run("ntfy resolved compacts nil entries", func(t *testing.T) {
		var gotTitle, gotBody string
		server := newIPv4HTTPServer(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			gotTitle = r.Header.Get("Title")
			raw, _ := io.ReadAll(r.Body)
			gotBody = string(raw)
			w.WriteHeader(http.StatusOK)
		}))
		defer server.Close()

		nm := createTestNotificationManager(t)
		nm.webhookClient = server.Client()
		hook := WebhookConfig{Name: "ntfy", URL: server.URL + "/topic", Enabled: true, Service: "ntfy"}
		if err := nm.sendResolvedWebhookNtfy(hook, []*alerts.Alert{alert, nil}, now); err != nil {
			t.Fatalf("sendResolvedWebhookNtfy: %v", err)
		}
		if gotTitle != "RESOLVED: db-1" {
			t.Fatalf("Title = %q, want %q", gotTitle, "RESOLVED: db-1")
		}
		if strings.Contains(gotBody, "2 alerts resolved") {
			t.Fatalf("body treated nil slot as second alert: %q", gotBody)
		}
	})

	t.Run("resolved email keeps thread headers when nil slot is present", func(t *testing.T) {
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
	})
}

func TestValidateWebhookURLNormalizesLocalhostCaseAndTrailingDot(t *testing.T) {
	t.Parallel()

	t.Run("blocked without DNS lookup when loopback is not allowlisted", func(t *testing.T) {
		dnsCalls := 0
		nm := NewNotificationManager("")
		defer nm.Stop()
		nm.resolveWebhookIPs = func(context.Context, string) ([]net.IP, error) {
			dnsCalls++
			return []net.IP{net.ParseIP("127.0.0.1")}, nil
		}

		for _, raw := range []string{"http://LOCALHOST:8080/hook", "http://localhost.:8080/hook"} {
			err := nm.ValidateWebhookURL(raw)
			if err == nil {
				t.Fatalf("ValidateWebhookURL(%q) = nil, want localhost refusal", raw)
			}
			if !strings.Contains(err.Error(), "localhost are not allowed") {
				t.Fatalf("ValidateWebhookURL(%q) = %v, want localhost refusal", raw, err)
			}
		}
		if dnsCalls != 0 {
			t.Fatalf("dnsCalls = %d, want 0 for unlisted localhost variants", dnsCalls)
		}
	})

	t.Run("allows IPv4 loopback allowlist with extra ::1 answer for uppercase and trailing-dot localhost", func(t *testing.T) {
		nm := NewNotificationManager("")
		defer nm.Stop()
		if err := nm.UpdateAllowedPrivateCIDRs("127.0.0.1/32"); err != nil {
			t.Fatalf("allowlist: %v", err)
		}
		nm.resolveWebhookIPs = func(context.Context, string) ([]net.IP, error) {
			return []net.IP{net.ParseIP("127.0.0.1"), net.IPv6loopback}, nil
		}

		for _, raw := range []string{"http://LOCALHOST:8080/hook", "http://localhost.:8080/hook"} {
			if err := nm.ValidateWebhookURL(raw); err != nil {
				t.Fatalf("ValidateWebhookURL(%q) failed despite 127.0.0.1/32 allowlist: %v", raw, err)
			}
		}
		if err := nm.ValidateWebhookURL("http://other.local:8080/hook"); err == nil {
			t.Fatal("non-localhost hostname with unlisted ::1 must still be rejected")
		}
	})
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

	q, err := NewNotificationQueue(t.TempDir())
	if err != nil {
		t.Fatalf("NewNotificationQueue: %v", err)
	}
	defer q.Stop()

	var processed atomic.Int32
	q.SetProcessor(func(notif *QueuedNotification) error {
		if processed.Add(1) == 1 {
			q.setPaused(true)
		}
		return nil
	})

	cfg, _ := json.Marshal(WebhookConfig{ID: "hook-1", Name: "hook-1", URL: "https://hooks.example.test/p", Enabled: true})
	for i := 0; i < 3; i++ {
		if err := q.Enqueue(&QueuedNotification{
			ID:          fmt.Sprintf("pause-row-%d", i),
			Type:        "webhook",
			Alerts:      []*alerts.Alert{{ID: fmt.Sprintf("a-%d", i), StartTime: time.Now().UTC().Truncate(time.Second)}},
			Config:      cfg,
			MaxAttempts: 3,
		}); err != nil {
			t.Fatalf("Enqueue %d: %v", i, err)
		}
	}

	q.startDeliveries().Wait()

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
