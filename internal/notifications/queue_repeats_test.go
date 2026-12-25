package notifications

import (
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/rcourtman/pulse-go-rewrite/internal/alerts"
	"github.com/stretchr/testify/require"
)

// While a receiver is down every reminder fails on its own. When it returns it
// gets each alert once, at its worst, and nothing it has not heard is lost.
func TestReceiverThatReturnsHearsEachAlertOnce(t *testing.T) {
	t.Parallel()
	base := time.Now().UTC().Truncate(time.Second)
	q := newQuietReplayQueue(t, t.TempDir(), &base)
	start := base.Add(-5 * time.Hour)
	config := []byte(`{"id":"hook","url":"https://hook.example.test"}`)
	alert := func(id string, level alerts.AlertLevel, age time.Duration) *alerts.Alert {
		return &alerts.Alert{ID: id, ResourceName: id, Level: level, StartTime: start, LastSeen: base.Add(-age)}
	}
	add := func(id, kind string, attempts, limit int, batch ...*alerts.Alert) {
		require.NoError(t, q.Enqueue(&QueuedNotification{ID: id, Type: kind, Config: config, Attempts: attempts, MaxAttempts: limit, CreatedAt: base, Alerts: batch}))
	}
	down := true
	var sent []string
	q.processor = func(n *QueuedNotification) error {
		if strings.HasPrefix(n.ID, "rejected") {
			return errors.New("webhook returned status 400 bad request")
		}
		if down {
			return errors.New("webhook returned status 503 service unavailable")
		}
		line := n.ID + ":"
		for _, alert := range n.Alerts {
			line += " " + alert.ID + "=" + string(alert.Level)
		}
		sent = append(sent, line)
		return nil
	}
	warning, critical := alerts.AlertLevelWarning, alerts.AlertLevelCritical
	// Another alert will be the one that finds the receiver back.
	add("disk-1", "webhook", 0, 1, alert("disk", warning, 3*time.Hour))
	add("disk-2", "webhook", 0, 1, alert("disk", warning, 2*time.Hour), alert("only-here", warning, 2*time.Hour))
	add("disk-3", "webhook", 0, 1, alert("disk", critical, time.Hour))
	// This receiver refused the newest one, so it speaks for nothing.
	add("cpu-1", "webhook", 0, 1, alert("cpu", warning, 2*time.Hour))
	add("rejected-cpu", "webhook", 0, 1, alert("cpu", warning, time.Hour))
	// The alert that is sent first also failed before, once at a higher level.
	add("ram-old", "webhook", 0, 1, alert("ram", warning, 3*time.Hour))
	add("ram-rise", "webhook", 0, 1, alert("ram", critical, 0))
	add("ended", "webhook_resolved", 0, 1, alert("gone", warning, time.Hour))
	q.processBatch()
	require.Empty(t, sent)

	down = false
	add("ram-now", "webhook", 0, 1, alert("ram", warning, time.Minute))
	for range 4 {
		q.processBatch()
	}
	require.Equal(t, "ram-now: ram=warning", sent[0])
	require.ElementsMatch(t, []string{
		"ram-now: ram=warning", "ram-rise: ram=critical", "disk-2: only-here=warning",
		"disk-3: disk=critical", "cpu-1: cpu=warning", "ended: gone=warning",
	}, sent)
	for id, want := range map[string]NotificationQueueStatus{
		"disk-1": QueueStatusCancelled, "ram-old": QueueStatusCancelled, "rejected-cpu": QueueStatusCancelled,
	} {
		var status, reason string
		require.NoError(t, q.db.QueryRow(`SELECT status, last_error FROM notification_queue WHERE id = ?`, id).Scan(&status, &reason))
		require.Equal(t, string(want), status, id)
		require.Equal(t, "A newer message about this alert was sent", reason)
	}
}

func TestDeliveredAlertDropsItsWaitingRetries(t *testing.T) {
	t.Parallel()
	now := time.Now()
	q := newQuietReplayQueue(t, t.TempDir(), &now)
	add := func(id, config string, attempts int, start time.Time) {
		require.NoError(t, q.Enqueue(&QueuedNotification{ID: id, Type: "webhook", Config: []byte(config), Attempts: attempts, CreatedAt: now,
			Alerts: []*alerts.Alert{{ID: "disk", Level: alerts.AlertLevelWarning, StartTime: start, LastSeen: now}}}))
	}
	add("retry", `{"id":"a"}`, 2, now)
	add("other-receiver", `{"id":"b"}`, 2, now)
	add("other-occurrence", `{"id":"a"}`, 2, now.Add(-time.Hour))
	add("never-tried", `{"id":"a"}`, 0, now.Add(time.Second))
	add("reminder", `{"id":"a"}`, 0, now)
	var sent []string
	q.processor = func(n *QueuedNotification) error {
		if n.ID != "other-receiver" {
			sent = append(sent, n.ID)
		}
		return nil
	}
	q.processBatch()
	require.Equal(t, []string{"never-tried", "reminder", "other-occurrence"}, sent)
}
