package notifications

import (
	"net"
	"net/http"
	"net/http/httptest"
	"sync/atomic"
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

func TestNilAndEmptyAlertBatchesFailFastAsConfiguration(t *testing.T) {
	t.Parallel()

	nm := NewNotificationManagerWithDeferredQueue("", t.TempDir())
	defer nm.Stop()

	server := newIPv4HTTPServer(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusOK)
	}))
	defer server.Close()
	require.NoError(t, nm.UpdateAllowedPrivateCIDRs("127.0.0.1/32"))

	// Nil-only and empty batches across webhook, email, and dispatch paths must
	// never panic and must classify as non-retryable configuration failures.
	nilBatch := []*alerts.Alert{nil, nil}
	cases := []struct {
		name string
		job  notificationDeliveryJob
	}{
		{
			name: "grouped generic webhook nil-only batch",
			job: notificationDeliveryJob{
				Type:          "webhook",
				Event:         eventAlert,
				Alerts:        nilBatch,
				WebhookConfig: &WebhookConfig{Name: "Generic", Service: "generic", URL: server.URL, Enabled: true},
			},
		},
		{
			name: "grouped pagerduty webhook nil-only batch",
			job: notificationDeliveryJob{
				Type:          "webhook",
				Event:         eventAlert,
				Alerts:        nilBatch,
				WebhookConfig: &WebhookConfig{Name: "PD", Service: "pagerduty", URL: server.URL, Enabled: true, Headers: map[string]string{"routing_key": "rk"}},
			},
		},
		{
			name: "resolved webhook nil-only batch",
			job: notificationDeliveryJob{
				Type:          "webhook",
				Event:         eventResolved,
				Alerts:        nilBatch,
				WebhookConfig: &WebhookConfig{Name: "Generic", Service: "generic", URL: server.URL, Enabled: true},
			},
		},
		{
			name: "resolved webhook empty batch",
			job: notificationDeliveryJob{
				Type:          "webhook",
				Event:         eventResolved,
				Alerts:        nil,
				WebhookConfig: &WebhookConfig{Name: "Generic", Service: "generic", URL: server.URL, Enabled: true},
			},
		},
		{
			name: "email nil-only batch",
			job: notificationDeliveryJob{
				Type:        "email",
				Event:       eventAlert,
				Alerts:      nilBatch,
				EmailConfig: &EmailConfig{Enabled: true, SMTPHost: "smtp.example.test", SMTPPort: 25, From: "pulse@example.test", To: []string{"ops@example.test"}},
			},
		},
		{
			name: "email empty batch",
			job: notificationDeliveryJob{
				Type:        "email",
				Event:       eventResolved,
				Alerts:      nil,
				EmailConfig: &EmailConfig{Enabled: true, SMTPHost: "smtp.example.test", SMTPPort: 25, From: "pulse@example.test", To: []string{"ops@example.test"}},
			},
		},
		{
			name: "unknown notification type",
			job: notificationDeliveryJob{
				Type:   "carrier-pigeon",
				Event:  eventAlert,
				Alerts: []*alerts.Alert{quietReplayAlert("a1", alerts.AlertLevelWarning, time.Now())},
			},
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			err := nm.deliverNotificationJob(tc.job)
			require.Error(t, err)
			class := ClassifyNotificationFailureError(err)
			require.Equal(t, NotificationFailureConfiguration, class)
			require.False(t, class.Retryable())
		})
	}

	// Leading nil ahead of a real alert in a firstAlertNamesIncident webhook
	// (PagerDuty) must compact cleanly and deliver without dereferencing nil.
	validAlert := quietReplayAlert("pd-1", alerts.AlertLevelCritical, time.Now().Add(-time.Minute))
	err := nm.deliverNotificationJob(notificationDeliveryJob{
		Type:   "webhook",
		Event:  eventAlert,
		Alerts: []*alerts.Alert{nil, validAlert},
		WebhookConfig: &WebhookConfig{
			Name:    "PD",
			Service: "pagerduty",
			URL:     server.URL,
			Enabled: true,
			Headers: map[string]string{"routing_key": "rk"},
		},
	})
	require.NoError(t, err)
}

func TestApplyAllowedPrivateCIDRsClosesIdleWebhookConnections(t *testing.T) {
	t.Parallel()

	var requests atomic.Int32
	closed := make(chan struct{}, 4)
	ln, err := net.Listen("tcp4", "127.0.0.1:0")
	if err != nil {
		t.Skipf("cannot listen on tcp4 loopback: %v", err)
	}
	server := &httptest.Server{
		Listener: ln,
		Config: &http.Server{
			Handler: http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				requests.Add(1)
				w.WriteHeader(http.StatusOK)
			}),
			ConnState: func(_ net.Conn, state http.ConnState) {
				if state == http.StateClosed {
					select {
					case closed <- struct{}{}:
					default:
					}
				}
			},
		},
	}
	server.Start()
	defer server.Close()

	nm := NewNotificationManagerWithDeferredQueue("", t.TempDir())
	defer nm.Stop()
	require.NoError(t, nm.UpdateAllowedPrivateCIDRs("127.0.0.1/32"))

	hook := WebhookConfig{Name: "Private", Service: "generic", URL: server.URL, Enabled: true}
	_, err = nm.executeWebhookRequest(hook, []byte(`{"ok":true}`), webhookRequestOptions{
		timeout:   WebhookTimeout,
		userAgent: "Pulse-Test",
	})
	require.NoError(t, err)
	require.Equal(t, int32(1), requests.Load())

	// Removing the private CIDR must close pooled keep-alive sockets immediately
	// so a subsequent request cannot reuse an old connection to the revoked IP.
	require.NoError(t, nm.UpdateAllowedPrivateCIDRs(""))

	select {
	case <-closed:
	case <-time.After(2 * time.Second):
		t.Fatal("expected idle keep-alive webhook connection to close when allowlist changed")
	}

	_, err = nm.executeWebhookRequest(hook, []byte(`{"ok":true}`), webhookRequestOptions{
		timeout:   WebhookTimeout,
		userAgent: "Pulse-Test",
	})
	require.Error(t, err)
	require.Equal(t, NotificationFailureConfiguration, ClassifyNotificationFailureError(err))
	require.Equal(t, int32(1), requests.Load(), "revoked private target must not receive a second request over a pooled connection")
}

func TestSendEmailWithRetryDoesNotSpendRateSlotOnInvalidConfig(t *testing.T) {
	t.Parallel()

	cases := []struct {
		name string
		cfg  EmailConfig
	}{
		{
			name: "invalid from address",
			cfg: EmailConfig{
				SMTPHost: "smtp.example.test",
				SMTPPort: 25,
				From:     "not-an-email",
				To:       []string{"ops@example.test"},
			},
		},
		{
			name: "missing smtp host",
			cfg: EmailConfig{
				SMTPHost: "   ",
				SMTPPort: 25,
				From:     "pulse@example.test",
				To:       []string{"ops@example.test"},
			},
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			mgr := NewEnhancedEmailManager(EmailProviderConfig{
				EmailConfig: tc.cfg,
				MaxRetries:  2,
				RetryDelay:  1,
				RateLimit:   1,
			})
			err := mgr.SendEmailWithRetry("Subject", "<p>body</p>", "body")
			require.Error(t, err)
			require.Equal(t, NotificationFailureConfiguration, ClassifyNotificationFailureError(err))

			mgr.rateLimit.mu.Lock()
			used := mgr.rateLimit.sentCount
			mgr.rateLimit.mu.Unlock()
			require.Zero(t, used, "invalid email configuration must not consume a rate-limit slot")
		})
	}
}

func TestParseRetryAfterBackoffFractionalAndInvalid(t *testing.T) {
	t.Parallel()

	now := time.Date(2026, 12, 30, 5, 0, 0, 0, time.UTC)
	tests := []struct {
		raw  string
		want time.Duration
		ok   bool
	}{
		{raw: "1.5", want: 2 * time.Second, ok: true},
		{raw: "0.2", want: 1 * time.Second, ok: true},
		{raw: "45.9", want: WebhookMaxBackoff, ok: true},
		{raw: "-0.5", want: 0, ok: true},
		{raw: "NaN", want: 0, ok: false},
		{raw: "Inf", want: 0, ok: false},
		{raw: "", want: 0, ok: false},
	}

	for _, tc := range tests {
		got, ok := parseRetryAfterBackoff(tc.raw, now)
		require.Equal(t, tc.ok, ok, "raw=%q", tc.raw)
		require.Equal(t, tc.want, got, "raw=%q", tc.raw)
	}
}
