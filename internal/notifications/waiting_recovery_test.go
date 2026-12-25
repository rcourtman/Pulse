package notifications

import (
	"encoding/json"
	"fmt"
	"testing"
	"time"

	"github.com/rcourtman/pulse-go-rewrite/internal/alerts"
	"github.com/stretchr/testify/require"
)

// A recovery can wait for a pause, quiet hours or a retry. What was sent or
// queued since then decides whether "resolved" is still true and still news.
func TestWaitingRecoveryIsSentOnceAndOnlyWhileTrue(t *testing.T) {
	t.Parallel()
	start := time.Now().Add(-time.Hour)
	alert := &alerts.Alert{ID: "disk", StartTime: start}
	other := &alerts.Alert{ID: "cpu", StartTime: start}
	epoch, otherEpoch := "epoch", "other"
	config, err := json.Marshal(WebhookConfig{ID: "hook", URL: "http://receiver.test", Service: "pagerduty"})
	require.NoError(t, err)
	recovery := func(id string, attempts int, list ...*alerts.Alert) *QueuedNotification {
		return &QueuedNotification{ID: id, Type: "webhook" + queueTypeSuffixResolved, Config: config, Attempts: attempts, ReceiptEpoch: &epoch, Alerts: list}
	}
	firedAgain := func(t *testing.T, q *NotificationQueue, epoch string) {
		_, err := q.db.Exec(`INSERT INTO notification_delivery_receipts (alert_id, alert_start_nanos, destination_key, delivered_at, delivery_epoch) VALUES (?, ?, 'hook', ?, ?)`,
			alert.ID, start.Add(time.Minute).UnixNano(), time.Now().Unix(), epoch)
		require.NoError(t, err)
	}
	for name, tc := range map[string]struct {
		attempts int
		then     func(*testing.T, *NotificationQueue)
		left     []string
	}{
		"nothing happened since": {then: func(*testing.T, *NotificationQueue) {}, left: []string{"disk", "cpu"}},
		"a retry after it fired again": {attempts: 3, left: []string{"cpu"},
			then: func(t *testing.T, q *NotificationQueue) { firedAgain(t, q, epoch) }},
		"fired again at another destination": {attempts: 3, left: []string{"disk", "cpu"},
			then: func(t *testing.T, q *NotificationQueue) { firedAgain(t, q, otherEpoch) }},
		"the same recovery was queued again": {left: []string{"cpu"},
			then: func(t *testing.T, q *NotificationQueue) { require.NoError(t, q.Enqueue(recovery("later", 0, alert))) }},
		"a recovery of a later occurrence waits": {left: []string{"disk", "cpu"},
			then: func(t *testing.T, q *NotificationQueue) {
				require.NoError(t, q.Enqueue(recovery("later", 0, &alerts.Alert{ID: "disk", StartTime: start.Add(time.Minute)})))
			}},
	} {
		t.Run(name, func(t *testing.T) {
			now := time.Now()
			q := newQuietReplayQueue(t, t.TempDir(), &now)
			first := recovery("first", tc.attempts, alert, other)
			require.NoError(t, q.Enqueue(first))
			tc.then(t, q)
			ready, err := q.dropSupersededRecoveries(first)
			require.NoError(t, err)
			require.True(t, ready)
			var left []string
			for _, a := range first.Alerts {
				left = append(left, a.ID)
			}
			require.Equal(t, tc.left, left)
		})
	}
}

// Quiet hours can end with a long list of held messages. A new alert must not
// stand behind them, and they must not wait for the next poll between batches.
func TestHeldMessagesDoNotDelayANewAlert(t *testing.T) {
	t.Parallel()
	now := time.Now()
	q := newQuietReplayQueue(t, t.TempDir(), &now)
	add := func(id, method string, at time.Time) {
		require.NoError(t, q.Enqueue(&QueuedNotification{ID: id, Type: "webhook", Config: []byte(`{}`), Method: method, CreatedAt: at, Alerts: []*alerts.Alert{{ID: id}}}))
	}
	for i := range 2 * pendingPerDestination {
		add(fmt.Sprintf("held-%02d", i), quietHoursReplayMethod, now.Add(-time.Hour))
	}
	add("new", "", now)
	for len(q.notifyChan) > 0 {
		<-q.notifyChan
	}
	var sent []string
	q.SetProcessor(func(n *QueuedNotification) error {
		sent = append(sent, n.ID)
		return nil
	})
	q.processBatch()
	require.Len(t, sent, pendingPerDestination)
	require.Equal(t, "new", sent[0])
	require.NotEmpty(t, q.notifyChan, "the rest waits for the next poll")
}

// v6.11.0 held a warning by its due time alone, without a mark.
func TestChangedQuietHoursReachMessagesHeldByAnOlderVersion(t *testing.T) {
	t.Parallel()
	now := time.Now()
	q := newQuietReplayQueue(t, t.TempDir(), &now)
	later := now.Add(time.Hour)
	add := func(id, kind string, attempts int) {
		require.NoError(t, q.Enqueue(&QueuedNotification{ID: id, Type: kind, Config: []byte(`{}`), Attempts: attempts, NextRetryAt: &later, CreatedAt: now, Alerts: []*alerts.Alert{{ID: id}}}))
	}
	add("held", "webhook", 0)
	add("retry", "webhook", 2)
	add("grouping recovery", "webhook"+queueTypeSuffixResolved, 0)
	require.NoError(t, q.recheckHeld())
	due, err := q.GetPending(pendingPerDestination)
	require.NoError(t, err)
	require.Len(t, due, 1)
	require.Equal(t, "held", due[0].ID)
}
