package notifications

import (
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"sync/atomic"
	"testing"
	"time"

	"github.com/rcourtman/pulse-go-rewrite/internal/alerts"
	"github.com/stretchr/testify/require"
)

func TestScheduleRetryTerminalResetsBudgetClearsRateLimitAndWakes(t *testing.T) {
	t.Parallel()
	q, err := NewNotificationQueue(t.TempDir())
	require.NoError(t, err)
	t.Cleanup(func() { _ = q.Stop() })

	var healthCallbacks atomic.Int32
	q.SetDeliveryHealthChangedCallback(func() { healthCallbacks.Add(1) })

	cfg, err := json.Marshal(WebhookConfig{
		ID:      "wh-rate",
		Name:    "Rate Limited Hook",
		URL:     "https://hooks.example.invalid/alert",
		Enabled: true,
	})
	require.NoError(t, err)

	row := &QueuedNotification{
		ID:          "dlq-exhausted",
		Type:        "webhook",
		Status:      QueueStatusPending,
		MaxAttempts: 8,
		Config:      cfg,
		Alerts: []*alerts.Alert{{
			ID:           "alert-1",
			Type:         "cpu",
			Level:        alerts.AlertLevelCritical,
			ResourceName: "node-1",
			StartTime:    time.Now().Add(-time.Minute),
		}},
	}
	require.NoError(t, q.Enqueue(row))

	// Exhaust all 8 attempts, move to DLQ, and record a persisted destination 429 cooldown.
	now := time.Now()
	q.mu.Lock()
	_, err = q.db.Exec(
		`UPDATE notification_queue SET status = 'dlq', attempts = 8, last_attempt = ?, last_error = 'HTTP 429', completed_at = ? WHERE id = ?`,
		now.Unix(), now.Unix(), row.ID,
	)
	q.mu.Unlock()
	require.NoError(t, err)

	workerKey := destinationWorkerKey(row)
	require.NoError(t, q.noteDestinationRateLimit(workerKey, now.Add(10*time.Minute)))
	require.True(t, q.destinationRateLimited(workerKey))

	// Simulate POST /api/notifications/dlq/retry.
	require.NoError(t, q.ScheduleRetry(row.ID, 0))

	// Verify attempt budget reset, immediate eligibility, cleared error, cleared rate limit, and health callback.
	var (
		status      string
		attempts    int
		lastAttempt *int64
		lastError   *string
		nextRetryAt *int64
		completedAt *int64
		rlRows      int
	)
	q.mu.RLock()
	require.NoError(t, q.db.QueryRow(
		`SELECT status, attempts, last_attempt, last_error, next_retry_at, completed_at FROM notification_queue WHERE id = ?`,
		row.ID,
	).Scan(&status, &attempts, &lastAttempt, &lastError, &nextRetryAt, &completedAt))
	rateHash := rateLimitFor(workerKey)
	require.NoError(t, q.db.QueryRow(`SELECT COUNT(*) FROM notification_rate_limits WHERE destination_hash = ?`, rateHash[:]).Scan(&rlRows))
	q.mu.RUnlock()

	require.Equal(t, string(QueueStatusPending), status)
	require.Zero(t, attempts, "manual DLQ retry must reset exhausted attempts to a fresh budget")
	require.Nil(t, lastAttempt)
	require.Nil(t, lastError)
	require.Nil(t, completedAt)
	require.NotNil(t, nextRetryAt)
	require.LessOrEqual(t, *nextRetryAt, time.Now().Unix()+1)
	require.False(t, q.destinationRateLimited(workerKey), "manual DLQ retry must clear in-memory destination rate limit")
	require.Zero(t, rlRows, "manual DLQ retry must clear persisted destination rate limit")
	require.Equal(t, int32(1), healthCallbacks.Load())

	// Now verify live worker wake and fresh retry budget end-to-end:
	// put the row back into exhausted DLQ + rate-limit cooldown, attach a processor,
	// and confirm ScheduleRetry wakes delivery well below the 5s poll ticker and
	// keeps the row pending on a transient error instead of bouncing back to DLQ.
	q.mu.Lock()
	_, err = q.db.Exec(
		`UPDATE notification_queue SET status = 'dlq', attempts = 8, last_attempt = ?, last_error = 'HTTP 429', next_retry_at = NULL, completed_at = ? WHERE id = ?`,
		now.Unix(), now.Unix(), row.ID,
	)
	q.mu.Unlock()
	require.NoError(t, err)
	require.NoError(t, q.noteDestinationRateLimit(workerKey, time.Now().Add(10*time.Minute)))

	called := make(chan int, 1)
	q.SetProcessor(func(notif *QueuedNotification) error {
		if notif.ID == row.ID {
			select {
			case called <- notif.Attempts:
			default:
			}
		}
		return errors.New("dial tcp 192.0.2.1:443: i/o timeout")
	})

	start := time.Now()
	require.NoError(t, q.ScheduleRetry(row.ID, 0))

	select {
	case attemptNum := <-called:
		require.Equal(t, 1, attemptNum, "retried DLQ row must run with fresh attempt 1")
		require.Less(t, time.Since(start), 2*time.Second, "manual DLQ retry must wake worker immediately instead of waiting for 5s ticker")
	case <-time.After(2 * time.Second):
		t.Fatal("manual DLQ retry did not wake queue worker promptly")
	}

	require.Eventually(t, func() bool {
		var curStatus string
		var curAttempts int
		var curNextRetry *int64
		q.mu.RLock()
		scanErr := q.db.QueryRow(
			`SELECT status, attempts, next_retry_at FROM notification_queue WHERE id = ?`,
			row.ID,
		).Scan(&curStatus, &curAttempts, &curNextRetry)
		q.mu.RUnlock()
		return scanErr == nil && curStatus == string(QueueStatusPending) && curAttempts == 1 && curNextRetry != nil
	}, 2*time.Second, 20*time.Millisecond, "transient error on attempt 1 of a manually retried DLQ row must reschedule rather than re-enter DLQ")
}

func TestScheduleRetryAndCancelRejectAcknowledgedAndActiveInFlight(t *testing.T) {
	t.Parallel()
	q, err := NewNotificationQueue(t.TempDir())
	require.NoError(t, err)
	t.Cleanup(func() { _ = q.Stop() })

	future := time.Now().Add(time.Hour)
	for _, id := range []string{"ack-dlq", "in-flight", "already-sent"} {
		require.NoError(t, q.Enqueue(&QueuedNotification{
			ID:          id,
			Type:        "webhook",
			Status:      QueueStatusPending,
			MaxAttempts: 5,
			Config:      []byte(`{}`),
			NextRetryAt: &future,
			Alerts:      []*alerts.Alert{{ID: "alert-" + id}},
		}))
	}

	// 1. Provider-acknowledged row waiting on local settlement (status='dlq' with success=1 audit).
	ackRow := &QueuedNotification{ID: "ack-dlq", Type: "webhook", Status: QueueStatusSent, Attempts: 1, Config: []byte(`{}`), Alerts: []*alerts.Alert{{ID: "alert-ack-dlq"}}}
	require.NoError(t, q.RecordAudit(ackRow, true, ""))
	q.mu.Lock()
	_, err = q.db.Exec(`UPDATE notification_queue SET status = 'dlq', last_error = ? WHERE id = ?`, notificationSettlementPendingMessage, "ack-dlq")
	q.mu.Unlock()
	require.NoError(t, err)

	require.Error(t, q.ScheduleRetry("ack-dlq", 0), "acknowledged row must not be reset into a new retry")
	require.Error(t, q.UpdateStatus("ack-dlq", QueueStatusCancelled, "Manually deleted from DLQ"), "acknowledged row must not be cancelled")

	// 2. Active in-flight delivery owned by a worker.
	inFlightRow := &QueuedNotification{ID: "in-flight", Type: "webhook", Config: []byte(`{}`), Alerts: []*alerts.Alert{{ID: "alert-in-flight"}}}
	flight := q.beginDelivery(inFlightRow)
	require.NotNil(t, flight)
	defer q.finishDelivery(flight)
	q.mu.Lock()
	_, err = q.db.Exec(`UPDATE notification_queue SET status = 'sending', attempts = 1 WHERE id = ?`, "in-flight")
	q.mu.Unlock()
	require.NoError(t, err)

	require.Error(t, q.ScheduleRetry("in-flight", 0), "actively sending row must not be rescheduled")
	require.Error(t, q.UpdateStatus("in-flight", QueueStatusCancelled, "Manually deleted from DLQ"), "actively sending row must not be cancelled")

	// 3. Already-sent row.
	require.NoError(t, q.UpdateStatus("already-sent", QueueStatusSent, ""))
	require.Error(t, q.UpdateStatus("already-sent", QueueStatusCancelled, "Manually deleted from DLQ"), "already-sent row must not be cancelled")

	var ackStatus, inFlightStatus, sentStatus string
	q.mu.RLock()
	require.NoError(t, q.db.QueryRow(`SELECT status FROM notification_queue WHERE id = 'ack-dlq'`).Scan(&ackStatus))
	require.NoError(t, q.db.QueryRow(`SELECT status FROM notification_queue WHERE id = 'in-flight'`).Scan(&inFlightStatus))
	require.NoError(t, q.db.QueryRow(`SELECT status FROM notification_queue WHERE id = 'already-sent'`).Scan(&sentStatus))
	q.mu.RUnlock()
	require.Equal(t, string(QueueStatusDLQ), ackStatus)
	require.Equal(t, string(QueueStatusSending), inFlightStatus)
	require.Equal(t, string(QueueStatusSent), sentStatus)
}

func TestWithNtfyAlertHeadersDeduplicatesCaseVariantCustomHeaders(t *testing.T) {
	t.Parallel()
	var gotHeaders http.Header
	server := newIPv4HTTPServer(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = io.Copy(io.Discard, r.Body)
		gotHeaders = r.Header.Clone()
		w.WriteHeader(http.StatusOK)
	}))
	defer server.Close()

	alert := &alerts.Alert{
		ID:           "node-1-cpu",
		Type:         "cpu",
		Level:        alerts.AlertLevelCritical,
		ResourceName: "node-1",
		Node:         "node-1",
		Message:      "CPU usage critical",
		StartTime:    time.Now().Add(-time.Minute),
	}

	// Repeat across multiple sends to catch any randomized Go map iteration collision.
	for range 15 {
		nm := &NotificationManager{
			webhookRateLimits: make(map[string]*webhookRateLimit),
		}
		require.NoError(t, nm.UpdateAllowedPrivateCIDRs("127.0.0.1/32"))

		baseWebhook := WebhookConfig{
			Name:    "ntfy-case-test",
			URL:     server.URL + "/ops",
			Service: "ntfy",
			Enabled: true,
			Headers: map[string]string{
				"priority":      "min",
				"tags":          "custom-lower",
				"title":         "stale-title",
				"content-type":  "application/json",
				"Authorization": "Bearer synthetic-token",
			},
		}

		prepared := withNtfyAlertHeaders(baseWebhook, []*alerts.Alert{alert})
		_, hasLowerPriority := prepared.Headers["priority"]
		_, hasLowerTags := prepared.Headers["tags"]
		_, hasLowerTitle := prepared.Headers["title"]
		_, hasLowerCT := prepared.Headers["content-type"]
		require.False(t, hasLowerPriority)
		require.False(t, hasLowerTags)
		require.False(t, hasLowerTitle)
		require.False(t, hasLowerCT)

		err := webhookDelivery{NotificationManager: nm}.sendGroupedWebhook(baseWebhook, []*alerts.Alert{alert})
		require.NoError(t, err)
		require.Equal(t, "text/plain", gotHeaders.Get("Content-Type"))
		require.Equal(t, "urgent", gotHeaders.Get("Priority"))
		require.Equal(t, "rotating_light,pulse,cpu", gotHeaders.Get("Tags"))
		require.Equal(t, "CRITICAL: node-1", gotHeaders.Get("Title"))
		require.Equal(t, "Bearer synthetic-token", gotHeaders.Get("Authorization"))
	}
}

func TestSetGroupingConfigDuringShutdownPreservesPendingAlerts(t *testing.T) {
	t.Parallel()
	nm := NewNotificationManagerWithDeferredQueue("", t.TempDir())
	t.Cleanup(nm.Stop)

	nm.SetGroupingConfig(true, 600, false, false)
	nm.mu.Lock()
	nm.pendingAlerts = append(nm.pendingAlerts, &alerts.Alert{
		ID:           "shutdown-race-alert",
		Type:         "cpu",
		Level:        alerts.AlertLevelWarning,
		ResourceName: "node-1",
		StartTime:    time.Now(),
	})
	nm.lifecycle.drain()
	nm.mu.Unlock()

	// Turning grouping off while draining must not wipe the buffer Stop still owns.
	nm.SetGroupingConfig(false, 0, false, false)

	nm.mu.RLock()
	remaining := len(nm.pendingAlerts)
	nm.mu.RUnlock()
	require.Equal(t, 1, remaining, "SetGroupingConfig must leave buffered alerts for Stop checkpoint when draining")
}

func TestAppriseEmptyPayloadClassifiedAsConfiguration(t *testing.T) {
	t.Parallel()
	nm := &NotificationManager{}
	cfg := AppriseConfig{
		Enabled: true,
		Mode:    AppriseModeCLI,
		Targets: []string{"ntfy://example.invalid/topic"},
	}

	err := nm.sendGroupedApprise(cfg, nil)
	require.Error(t, err)
	require.Equal(t, NotificationFailureConfiguration, ClassifyNotificationFailureError(err))

	err = nm.sendGroupedApprise(cfg, []*alerts.Alert{nil})
	require.Error(t, err)
	require.Equal(t, NotificationFailureConfiguration, ClassifyNotificationFailureError(err))

	err = nm.sendResolvedApprise(cfg, nil, time.Now())
	require.Error(t, err)
	require.Equal(t, NotificationFailureConfiguration, ClassifyNotificationFailureError(err))

	err = nm.sendResolvedApprise(cfg, []*alerts.Alert{nil}, time.Now())
	require.Error(t, err)
	require.Equal(t, NotificationFailureConfiguration, ClassifyNotificationFailureError(err))
}
