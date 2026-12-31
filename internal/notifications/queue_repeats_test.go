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

// When live traffic resumes the queue must not send its old warning about
// its own delivery and immediately follow it with an all-clear. Keep other
// members, recoveries already owed and refused user alerts.
func TestReceiverRecoveryRetiresOnlyItsFailedDeliveryWarning(t *testing.T) {
	t.Parallel()
	now := time.Now().UTC().Truncate(time.Second)
	q := newQuietReplayQueue(t, t.TempDir(), &now)
	const (
		receiver = `{"id":"hook"}`
		other    = `{"id":"other"}`
	)
	warning := func(age time.Duration) *alerts.Alert {
		return &alerts.Alert{
			ID: alerts.SystemAlertID(alerts.NotificationDeliveryAlertType), Type: alerts.NotificationDeliveryAlertType,
			StartTime: now.Add(-age), Level: alerts.AlertLevelWarning, Message: "Pulse is still trying to send 7 notifications.",
		}
	}
	add := func(id, kind, config string, batch ...*alerts.Alert) {
		t.Helper()
		require.NoError(t, q.Enqueue(&QueuedNotification{
			ID: id, Type: kind, Config: []byte(config), CreatedAt: now, MaxAttempts: 1, Alerts: batch,
			Links: notificationLinksForAlerts(batch, "webhook:hook"),
		}))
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
		for _, a := range n.Alerts {
			sent = append(sent, n.ID+" "+a.ID)
		}
		return nil
	}
	cpu := quietReplayAlert("cpu", alerts.AlertLevelCritical, now)
	mixedWarning := warning(2 * time.Hour)
	linked := quietReplayAlert(mixedWarning.ID, mixedWarning.Level, mixedWarning.StartTime)
	mixedWarning.OperationalRecord, mixedWarning.LatestTransition = linked.OperationalRecord, linked.LatestTransition
	storage := &alerts.Alert{ID: alerts.SystemAlertID(alerts.MetricsPersistenceAlertType), Type: alerts.MetricsPersistenceAlertType, StartTime: now}
	add("warning", "webhook", receiver, warning(time.Hour))
	add("neighbour", "webhook", receiver, mixedWarning, cpu)
	add("unrelated", "webhook", receiver, storage)
	add("recovery", "webhook_resolved", receiver, warning(3*time.Hour))
	add("elsewhere", "webhook", other, warning(time.Hour))
	add("rejected", "webhook", receiver, warning(4*time.Hour))
	add("rejected-mixed", "webhook", receiver, mixedWarning, quietReplayAlert("disk", alerts.AlertLevelCritical, now))
	add("rejected-alert", "webhook", receiver, quietReplayAlert("network", alerts.AlertLevelCritical, now))
	q.processBatch()
	require.Empty(t, sent)
	waitForNotificationStatus(t, q, "warning", QueueStatusDLQ, 1)

	down = false
	add("fresh", "webhook", receiver, &alerts.Alert{ID: "ram", Type: "memory", StartTime: now})
	for range 3 {
		q.processBatch()
	}
	require.ElementsMatch(t, []string{
		"fresh ram", "neighbour cpu", "unrelated " + storage.ID, "recovery " + warning(0).ID,
	}, sent)
	waitForNotificationStatus(t, q, "warning", QueueStatusCancelled, 1)
	waitForNotificationStatus(t, q, "neighbour", QueueStatusSent, 2)
	links, err := q.getNotificationLinks("neighbour")
	require.NoError(t, err)
	require.Equal(t, []string{"transition-cpu"}, notificationTransitionIDs(links))
	waitForNotificationStatus(t, q, "elsewhere", QueueStatusDLQ, 1)
	waitForNotificationStatus(t, q, "rejected-alert", QueueStatusDLQ, 1)
	waitForNotificationStatus(t, q, "rejected-mixed", QueueStatusDLQ, 1)
	links, err = q.getNotificationLinks("rejected-mixed")
	require.NoError(t, err)
	require.Equal(t, []string{"transition-disk"}, notificationTransitionIDs(links))
	var members string
	require.NoError(t, q.db.QueryRow("SELECT alerts FROM notification_queue WHERE id = 'rejected-mixed'").Scan(&members))
	require.Contains(t, members, "disk")
	require.NotContains(t, members, mixedWarning.ID)
	waitForNotificationStatus(t, q, "rejected", QueueStatusCancelled, 1)
}

func TestDeliveryWarningRetiresOutsideReplayLimits(t *testing.T) {
	t.Parallel()
	for _, scenario := range []string{"cooldown", "expired"} {
		t.Run(scenario, func(t *testing.T) {
			now := time.Now().UTC().Truncate(time.Second)
			q := newQuietReplayQueue(t, t.TempDir(), &now)
			config := []byte(`{"id":"hook","url":"https://one.example.test"}`)
			warning := &alerts.Alert{
				ID: alerts.SystemAlertID(alerts.NotificationDeliveryAlertType), Type: alerts.NotificationDeliveryAlertType,
				StartTime: now, Level: alerts.AlertLevelWarning,
			}
			q.processor = func(*QueuedNotification) error { return errors.New("webhook returned status 503") }
			add := func(id string, limit int, alert *alerts.Alert) {
				t.Helper()
				require.NoError(t, q.Enqueue(&QueuedNotification{ID: id, Type: "webhook", Config: config,
					CreatedAt: now, MaxAttempts: limit, Alerts: []*alerts.Alert{alert}}))
			}
			add("stopped", 1, warning)
			add("waiting", 3, warning)
			add("user", 1, quietReplayAlert("unseen", alerts.AlertLevelCritical, now))
			q.processBatch()
			waitForNotificationStatus(t, q, "stopped", QueueStatusDLQ, 1)
			waitForNotificationStatus(t, q, "waiting", QueueStatusPending, 1)
			if scenario == "cooldown" {
				q.lastAutoReplay = map[string]time.Time{"webhook\x00" + string(config): now}
			} else {
				now = now.Add(autoReplayDLQWindow + time.Hour)
			}

			// Neither a rehearsal nor a send to an edited receiver establishes recovery.
			const id = "71b619ac-edad-4af8-a382-5bd138139782"
			test := &alerts.Alert{ID: "delivery-rehearsal:" + id, Metadata: map[string]any{rehearsalMetadataKey: id}}
			changed, err := q.replayRecoverableDeadLettersForDestination(&QueuedNotification{
				ID: "trial", Type: "webhook", Config: config, Alerts: []*alerts.Alert{test},
			})
			require.NoError(t, err)
			require.Zero(t, changed)
			live := &QueuedNotification{ID: "live", Type: "webhook_resolved",
				Config: []byte(`{"id":"hook","url":"https://two.example.test"}`),
				Alerts: []*alerts.Alert{quietReplayAlert("other", alerts.AlertLevelWarning, now)}}
			changed, err = q.replayRecoverableDeadLettersForDestination(live)
			require.NoError(t, err)
			require.Zero(t, changed)
			live.Config = config
			changed, err = q.replayRecoverableDeadLettersForDestination(live)
			require.NoError(t, err)
			require.Equal(t, 1, changed)
			waitForNotificationStatus(t, q, "stopped", QueueStatusCancelled, 1)
			waitForNotificationStatus(t, q, "waiting", QueueStatusPending, 1)
			waitForNotificationStatus(t, q, "user", QueueStatusDLQ, 1)
			var reason string
			require.NoError(t, q.db.QueryRow("SELECT last_error FROM notification_queue WHERE id = 'stopped'").Scan(&reason))
			require.Equal(t, "Delivery to this destination resumed", reason)
			changed, err = q.replayRecoverableDeadLettersForDestination(live)
			require.NoError(t, err)
			require.Zero(t, changed)
		})
	}
}
