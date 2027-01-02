package notifications

import (
	"context"
	"fmt"
	"io"
	"net"
	"net/http"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/rcourtman/pulse-go-rewrite/internal/alerts"
	"github.com/stretchr/testify/require"
)

func TestCancelByTypesPreservesInFlightFlightAndNotifiesHealth(t *testing.T) {
	t.Parallel()
	q, err := NewNotificationQueue(t.TempDir())
	require.NoError(t, err)
	t.Cleanup(func() { _ = q.Stop() })

	var callbacks atomic.Int32
	q.SetDeliveryHealthChangedCallback(func() { callbacks.Add(1) })

	future := time.Now().Add(time.Hour)
	inFlight := &QueuedNotification{
		ID:          "email-in-flight",
		Type:        "email",
		Status:      QueueStatusPending,
		MaxAttempts: 5,
		Config:      []byte(`{}`),
		NextRetryAt: &future,
		Alerts:      []*alerts.Alert{{ID: "alert-in-flight"}},
	}
	retrying := &QueuedNotification{
		ID:          "email-retrying",
		Type:        "email",
		Status:      QueueStatusPending,
		MaxAttempts: 8,
		Config:      []byte(`{}`),
		NextRetryAt: &future,
		Alerts:      []*alerts.Alert{{ID: "alert-retrying"}},
	}
	abandoned := &QueuedNotification{
		ID:          "email-abandoned-sending",
		Type:        "email",
		Status:      QueueStatusPending,
		MaxAttempts: 5,
		Config:      []byte(`{}`),
		NextRetryAt: &future,
		Alerts:      []*alerts.Alert{{ID: "alert-abandoned"}},
	}
	for _, row := range []*QueuedNotification{inFlight, retrying, abandoned} {
		require.NoError(t, q.Enqueue(row))
	}

	// Simulate an active worker flight on inFlight, a degraded retrying row,
	// and an unowned sending row left behind outside processingNotifications.
	flight := q.beginDelivery(inFlight)
	require.NotNil(t, flight)
	defer q.finishDelivery(flight)

	q.mu.Lock()
	_, err = q.db.Exec(`UPDATE notification_queue SET status = 'sending', attempts = 1 WHERE id IN (?, ?)`, inFlight.ID, abandoned.ID)
	require.NoError(t, err)
	_, err = q.db.Exec(`UPDATE notification_queue SET attempts = ?, last_error = 'connection refused' WHERE id = ?`, retryingAttentionAttempts, retrying.ID)
	require.NoError(t, err)
	q.mu.Unlock()

	stats, err := q.GetQueueStats()
	require.NoError(t, err)
	require.Equal(t, DeliveryDegraded, ClassifyQueueHealth(stats).Status)

	require.NoError(t, q.CancelByTypes([]string{"email", "email_resolved"}, "Email notifications disabled"))

	// Active in-flight row must remain owned in 'sending'; waiting retrying and
	// unowned sending rows are cancelled, restoring healthy status via callback.
	var inFlightStatus, retryingStatus, abandonedStatus string
	q.mu.RLock()
	require.NoError(t, q.db.QueryRow(`SELECT status FROM notification_queue WHERE id = ?`, inFlight.ID).Scan(&inFlightStatus))
	require.NoError(t, q.db.QueryRow(`SELECT status FROM notification_queue WHERE id = ?`, retrying.ID).Scan(&retryingStatus))
	require.NoError(t, q.db.QueryRow(`SELECT status FROM notification_queue WHERE id = ?`, abandoned.ID).Scan(&abandonedStatus))
	q.mu.RUnlock()

	require.Equal(t, string(QueueStatusSending), inFlightStatus, "active delivery flight must not be cancelled mid-send")
	require.Equal(t, string(QueueStatusCancelled), retryingStatus)
	require.Equal(t, string(QueueStatusCancelled), abandonedStatus)
	require.Equal(t, int32(1), callbacks.Load(), "CancelByTypes must reconcile delivery health after cancelling rows")

	stats, err = q.GetQueueStats()
	require.NoError(t, err)
	require.Equal(t, DeliveryHealthy, ClassifyQueueHealth(stats).Status)
}

func TestPerformCleanupNotifiesHealthWhenExpiredTerminalRowsRemoved(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		name   string
		status NotificationQueueStatus
		age    time.Duration
	}{
		{name: "expired failed row", status: QueueStatusFailed, age: 8 * 24 * time.Hour},
		{name: "expired dlq row", status: QueueStatusDLQ, age: 31 * 24 * time.Hour},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			q, err := NewNotificationQueue(t.TempDir())
			require.NoError(t, err)
			t.Cleanup(func() { _ = q.Stop() })

			var callbacks atomic.Int32
			q.SetDeliveryHealthChangedCallback(func() { callbacks.Add(1) })

			row := &QueuedNotification{
				ID:          "expired-" + string(tc.status),
				Type:        "webhook",
				Status:      QueueStatusPending,
				MaxAttempts: 1,
				Config:      []byte(`{}`),
				Alerts:      []*alerts.Alert{{ID: "alert-expired"}},
			}
			require.NoError(t, q.Enqueue(row))

			expiredAt := time.Now().Add(-tc.age).Unix()
			q.mu.Lock()
			_, err = q.db.Exec(`UPDATE notification_queue SET status = ?, completed_at = ?, last_error = 'terminal error' WHERE id = ?`, tc.status, expiredAt, row.ID)
			require.NoError(t, err)
			q.mu.Unlock()

			stats, err := q.GetQueueStats()
			require.NoError(t, err)
			require.Equal(t, DeliveryDegraded, ClassifyQueueHealth(stats).Status)

			q.performCleanup()

			require.Equal(t, int32(1), callbacks.Load(), "performCleanup must reconcile delivery health after expiring terminal rows")
			stats, err = q.GetQueueStats()
			require.NoError(t, err)
			require.Equal(t, DeliveryHealthy, ClassifyQueueHealth(stats).Status)
		})
	}
}

func TestSendTestNotificationConcurrentConfigMutationIsRaceFree(t *testing.T) {
	t.Parallel()
	nm := NewNotificationManagerWithDeferredQueue("", t.TempDir())
	t.Cleanup(nm.Stop)

	var wg sync.WaitGroup
	stop := make(chan struct{})

	wg.Add(1)
	go func() {
		defer wg.Done()
		for i := 0; ; i++ {
			select {
			case <-stop:
				return
			default:
			}
			_ = nm.SetEmailConfig(EmailConfig{
				Enabled:  false,
				SMTPHost: "smtp.example.invalid",
				SMTPPort: 587,
				From:     "pulse@example.invalid",
				To:       []string{"ops@example.invalid"},
			})
			_ = nm.SetAppriseConfig(AppriseConfig{
				Enabled: false,
				Mode:    AppriseModeCLI,
				Targets: []string{"ntfy://example.invalid/topic"},
			})
		}
	}()

	for range 25 {
		err := nm.SendTestNotification("email")
		require.Error(t, err)
		err = nm.SendTestNotification("apprise")
		require.Error(t, err)
	}
	close(stop)
	wg.Wait()
}

func TestValidateWebhookURLAllowsExplicitIPv6AndNonDefaultLoopback(t *testing.T) {
	t.Parallel()
	newManager := func(t *testing.T, cidrs string, answers []net.IP) *NotificationManager {
		t.Helper()
		m := &NotificationManager{}
		require.NoError(t, m.UpdateAllowedPrivateCIDRs(cidrs))
		m.resolveWebhookIPs = func(context.Context, string) ([]net.IP, error) { return answers, nil }
		return m
	}

	// Explicit ::1 allowlist admits [::1] and IPv6-only localhost, but not 127.0.0.1.
	ipv6Loopback := newManager(t, "::1", []net.IP{net.IPv6loopback})
	require.NoError(t, ipv6Loopback.ValidateWebhookURL("http://[::1]:8080/hook"))
	require.NoError(t, ipv6Loopback.ValidateWebhookURL("http://localhost:8080/hook"))
	require.Error(t, ipv6Loopback.ValidateWebhookURL("http://127.0.0.1:8080/hook"))

	// Dual-stack localhost with only ::1 allowlisted must still reject unlisted 127.0.0.1.
	ipv6OnlyDualDNS := newManager(t, "::1", []net.IP{net.IPv6loopback, net.IPv4(127, 0, 0, 1)})
	require.Error(t, ipv6OnlyDualDNS.ValidateWebhookURL("http://localhost:8080/hook"))

	// Explicit 127.0.0.2/32 allowlist admits 127.0.0.2, while blocking 127.0.0.1 and ::1.
	altLoopback := newManager(t, "127.0.0.2/32", nil)
	require.NoError(t, altLoopback.ValidateWebhookURL("http://127.0.0.2:8080/hook"))
	require.Error(t, altLoopback.ValidateWebhookURL("http://127.0.0.1:8080/hook"))
	require.Error(t, altLoopback.ValidateWebhookURL("http://[::1]:8080/hook"))

	// Non-loopback allowlist continues rejecting all loopback forms as localhost.
	lanOnly := newManager(t, "192.168.1.0/24", []net.IP{net.IPv6loopback})
	for _, rawURL := range []string{"http://[::1]:8080/hook", "http://127.0.0.2:8080/hook", "http://localhost:8080/hook"} {
		err := lanOnly.ValidateWebhookURL(rawURL)
		require.Error(t, err, rawURL)
		require.Contains(t, err.Error(), "localhost are not allowed")
	}
}

func TestWebhookSendReportsDiscordAndTelegram429Hints(t *testing.T) {
	t.Parallel()
	cases := []struct {
		name    string
		service string
		reply   func(w http.ResponseWriter)
	}{
		{
			name:    "Discord X-RateLimit-Reset-After",
			service: "discord",
			reply: func(w http.ResponseWriter) {
				w.Header().Set("X-RateLimit-Reset-After", "2")
				w.WriteHeader(http.StatusTooManyRequests)
			},
		},
		{
			name:    "Telegram JSON retry_after",
			service: "telegram",
			reply: func(w http.ResponseWriter) {
				w.Header().Set("Content-Type", "application/json")
				w.WriteHeader(http.StatusTooManyRequests)
				_, _ = io.WriteString(w, `{"ok":false,"error_code":429,"parameters":{"retry_after":2}}`)
			},
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			nm := NewNotificationManagerWithDeferredQueue("", t.TempDir())
			t.Cleanup(nm.Stop)
			require.NoError(t, nm.UpdateAllowedPrivateCIDRs("127.0.0.1/32"))

			server := newIPv4HTTPServer(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				_, _ = io.Copy(io.Discard, r.Body)
				tc.reply(w)
			}))
			defer server.Close()

			err := nm.sendWebhookRequest(WebhookConfig{Name: tc.name, URL: server.URL + "/hook", Service: tc.service},
				[]byte(`{"ok":true}`), "alert", "hint:alert")
			hint, ok := RetryAfterFromError(err)
			require.True(t, ok)
			require.Equal(t, 2*time.Second, hint, "the queue must be told the provider's wait")
		})
	}
}

func TestSendResolvedWebhookNtfyHandlesNilClientAndCaseInsensitiveHeaders(t *testing.T) {
	t.Parallel()
	var gotHeaders http.Header
	var gotBody string
	server := newIPv4HTTPServer(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		gotHeaders = r.Header.Clone()
		body, _ := io.ReadAll(r.Body)
		gotBody = string(body)
		w.WriteHeader(http.StatusOK)
	}))
	defer server.Close()

	// Intentionally leave webhookClient nil to confirm executeWebhookRequest's
	// client fallback prevents panics on resolved ntfy deliveries.
	nm := &NotificationManager{
		webhookRateLimits: make(map[string]*webhookRateLimit),
	}
	require.NoError(t, nm.UpdateAllowedPrivateCIDRs("127.0.0.1/32"))

	alert := &alerts.Alert{
		ID:           "node-1-cpu",
		Type:         "cpu",
		ResourceName: "node-1",
		Node:         "node-1",
		StartTime:    time.Now().Add(-time.Minute),
	}
	err := nm.sendResolvedWebhookNtfy(WebhookConfig{
		Name:          "ntfy-nil-client",
		URL:           server.URL + "/ops",
		Service:       "ntfy",
		SigningSecret: "synthetic-signing-secret",
		Headers: map[string]string{
			"priority":      "high",
			"Authorization": "Bearer synthetic-token",
		},
	}, []*alerts.Alert{alert}, time.Now())
	require.NoError(t, err)
	require.Equal(t, "text/plain", gotHeaders.Get("Content-Type"))
	require.Equal(t, "RESOLVED: node-1", gotHeaders.Get("Title"))
	require.Equal(t, "high", gotHeaders.Get("Priority"), "lowercase custom header should override default deterministically")
	require.Equal(t, "Bearer synthetic-token", gotHeaders.Get("Authorization"))
	require.Equal(t, "node-1-cpu:resolved", gotHeaders.Get("X-Pulse-Event-ID"))
	require.True(t, strings.HasPrefix(gotHeaders.Get("X-Pulse-Signature"), "v1="))
	require.Contains(t, gotBody, "Resolved: CPU alert for node-1 has cleared")
}

// Cleanup removes finished notifications after 7 days and ones that were given
// up on after 30. Anything still to be sent stays, however old.
func TestPerformCleanupKeepsRowsWithinTheirRetention(t *testing.T) {
	t.Parallel()
	q, err := NewNotificationQueue(t.TempDir())
	require.NoError(t, err)
	t.Cleanup(func() { _ = q.Stop() })

	want := map[string]bool{}
	for _, row := range []struct {
		status NotificationQueueStatus
		days   int
		kept   bool
	}{
		{QueueStatusSent, 6, true}, {QueueStatusSent, 8, false},
		{QueueStatusFailed, 6, true}, {QueueStatusFailed, 8, false},
		{QueueStatusCancelled, 6, true}, {QueueStatusCancelled, 8, false},
		{QueueStatusDLQ, 29, true}, {QueueStatusDLQ, 31, false},
		{QueueStatusPending, 60, true},
	} {
		id := fmt.Sprintf("%s-%d", row.status, row.days)
		want[id] = row.kept
		at := time.Now().AddDate(0, 0, -row.days).Unix()
		var completed any = at
		if row.status == QueueStatusPending {
			completed = nil
		}
		// Far in the future, so the worker does not pick the pending row up.
		_, err := q.db.Exec(`INSERT INTO notification_queue
			(id, type, status, config, alerts, attempts, max_attempts, created_at, completed_at, next_retry_at)
			VALUES (?, 'webhook', ?, '{}', '[]', 1, 3, ?, ?, ?)`, id, row.status, at, completed, time.Now().Add(time.Hour).Unix())
		require.NoError(t, err)
	}

	q.performCleanup()

	for id, kept := range want {
		var count int
		require.NoError(t, q.db.QueryRow(`SELECT COUNT(*) FROM notification_queue WHERE id = ?`, id).Scan(&count))
		require.Equal(t, kept, count == 1, "%s kept", id)
	}
}
