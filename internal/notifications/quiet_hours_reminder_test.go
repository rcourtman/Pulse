package notifications

import (
	"testing"
	"time"

	"github.com/stretchr/testify/require"

	"github.com/rcourtman/pulse-go-rewrite/internal/alerts"
	"github.com/rcourtman/pulse-go-rewrite/internal/models"
)

// A problem that lasts through the night comes due for a reminder again and
// again. The morning must bring one message about it, with the latest reading,
// not one for every reminder and escalation that was held.
func TestQuietHoursDeliverOneMessagePerAlertWhenTheyEnd(t *testing.T) {
	owner := alerts.NewManagerWithDataDir(t.TempDir())
	t.Cleanup(owner.Stop)
	config := owner.GetConfig()
	config.Enabled = true
	config.ActivationState = alerts.ActivationActive
	config.StorageDefault = alerts.HysteresisThreshold{Trigger: 85, Clear: 80}
	config.TimeThresholds = map[string]int{"all": 0, "guest": 0, "node": 0, "agent": 0, "storage": 0, "pbs": 0}
	config.Schedule.QuietHours = quietReplaySchedule("00:00", "23:59", "UTC")
	owner.UpdateConfig(config)

	now := time.Now()
	q := newQuietReplayQueue(t, t.TempDir(), &now)
	n, _, sink := newQuietReplayNotifier(t, q, owner)
	dispatched := make(chan *alerts.Alert, 1)
	owner.SetAlertCallback(func(alert *alerts.Alert) { dispatched <- alert })
	next := func() *alerts.Alert {
		t.Helper()
		select {
		case alert := <-dispatched:
			return alert
		case <-time.After(5 * time.Second):
			t.Fatal("alert was not handed to notifications")
			return nil
		}
	}
	poll := func(name string, usage float64) {
		owner.CheckStorage(models.Storage{ID: "pve1-" + name, Name: name, Node: "pve1", Instance: "pve1",
			Status: "available", Total: 1000, Used: int64(usage * 10), Free: int64(1000 - usage*10), Usage: usage})
	}

	for i := 0; i < 5 && len(owner.GetActiveAlerts()) == 0; i++ {
		poll("local", 90)
	}
	first := next()
	n.SendAlert(first)
	poll("local", 94)
	for range 4 {
		owner.NotifyExistingAlert(first.ID)
		n.SendAlert(next())
	}
	owner.NotifyExistingAlert(first.ID)
	n.SendEscalatedAlert(next(), "all")

	// A second problem in the same night keeps its own message.
	for i := 0; i < 5 && len(owner.GetActiveAlerts()) == 1; i++ {
		poll("backup", 90)
	}
	second := next()
	n.SendAlert(second)

	require.Empty(t, sink.all(), "nothing may be sent during quiet hours")

	setQuietReplaySchedule(owner, alerts.QuietHours{})
	now = now.Add(25 * time.Hour)
	for _, row := range quietReplayRows(t, q) {
		q.processNotification(row)
	}
	received := map[string][]float64{}
	for _, receipt := range sink.all() {
		for _, alert := range receipt.Alerts {
			received[alert.ID] = append(received[alert.ID], alert.Value)
		}
	}
	require.Equal(t, map[string][]float64{first.ID: {94}, second.ID: {90}}, received)
}

// Shortening quiet hours while an alert is held must not leave it waiting for
// the old end once another reminder has come due.
func TestHeldAlertFollowsShortenedQuietHours(t *testing.T) {
	now := time.Now()
	q := newQuietReplayQueue(t, t.TempDir(), &now)
	alert := quietReplayAlert("disk", alerts.AlertLevelWarning, now)
	hold := func(until time.Time) {
		require.NoError(t, q.enqueueHeldFiring(&QueuedNotification{Type: "webhook", Status: QueueStatusPending,
			Alerts: []*alerts.Alert{alert}, Config: []byte(`{}`), MaxAttempts: 3, NextRetryAt: &until}))
	}
	hold(now.Add(8 * time.Hour))
	hold(now.Add(time.Hour))
	hold(now.Add(3 * time.Hour))
	rows := quietReplayRows(t, q)
	require.Len(t, rows, 1)
	require.Equal(t, now.Add(time.Hour).Unix(), rows[0].NextRetryAt.Unix())
}

// A warning that waited for a send slot when quiet hours began is held by them
// from then on, so a critical update must not join it.
func TestCriticalDoesNotJoinWarningHeldAfterWaitingForSendSlot(t *testing.T) {
	t.Parallel()
	q, err := NewNotificationQueue(t.TempDir())
	require.NoError(t, err)
	t.Cleanup(func() { _ = q.Stop() })
	start := time.Now().Add(-time.Minute)
	alert := func(level alerts.AlertLevel) *QueuedNotification {
		return &QueuedNotification{Type: "webhook", Config: []byte(`{"id":"pd"}`), Alerts: []*alerts.Alert{
			{ID: "disk", Level: level, StartTime: start, LastSeen: time.Now()}}}
	}
	warning := alert(alerts.AlertLevelWarning)
	soon := time.Now().Add(time.Hour)
	warning.NextRetryAt = &soon
	require.NoError(t, q.Enqueue(warning))
	_, err = q.db.Exec(`UPDATE notification_queue SET last_error = ?, next_retry_at = 1 WHERE id = ?`, webhookRateHoldMessage, warning.ID)
	require.NoError(t, err)
	morning := time.Now().Add(8 * time.Hour)
	ready, err := q.prepareQuietHoursDelivery(warning, quietHoursSnapshot{
		policy: func(*alerts.Alert, time.Time) *time.Time { return &morning },
	})
	require.NoError(t, err)
	require.False(t, ready)

	critical := alert(alerts.AlertLevelCritical)
	require.NoError(t, q.enqueueFiring(critical, true))
	pending, err := q.GetPending(10)
	require.NoError(t, err)
	require.Len(t, pending, 1, "the critical alert must be due now")
	require.Equal(t, alerts.AlertLevelCritical, pending[0].Alerts[0].Level)
	var held int
	require.NoError(t, q.db.QueryRow(`SELECT COUNT(*) FROM notification_queue WHERE status = 'pending'`).Scan(&held))
	require.Equal(t, 1, held, "the outdated warning must not follow in the morning")
}

// The reverse order: the warning still waits for its send slot when the
// critical alert goes out, and quiet hours would then hold it until morning.
func TestCriticalDropsWarningStillWaitingForSendSlot(t *testing.T) {
	t.Parallel()
	q, err := NewNotificationQueue(t.TempDir())
	require.NoError(t, err)
	t.Cleanup(func() { _ = q.Stop() })
	start := time.Now().Add(-time.Minute)
	soon := time.Now().Add(time.Hour)
	firing := func(level alerts.AlertLevel) *QueuedNotification {
		return &QueuedNotification{Type: "webhook", Config: []byte(`{"id":"tg"}`), Alerts: []*alerts.Alert{
			{ID: "disk", Level: level, StartTime: start, LastSeen: time.Now()}}}
	}
	pending := func() (n int) {
		require.NoError(t, q.db.QueryRow(`SELECT COUNT(*) FROM notification_queue WHERE status = 'pending'`).Scan(&n))
		return n
	}
	warning := firing(alerts.AlertLevelWarning)
	warning.NextRetryAt = &soon
	require.NoError(t, q.Enqueue(warning))
	_, err = q.db.Exec(`UPDATE notification_queue SET last_error = ? WHERE id = ?`, webhookRateHoldMessage, warning.ID)
	require.NoError(t, err)

	require.NoError(t, q.enqueueFiring(firing(alerts.AlertLevelWarning), false))
	require.Equal(t, 2, pending(), "a reminder must not replace a message that waits for its slot")
	require.NoError(t, q.enqueueFiring(firing(alerts.AlertLevelCritical), false))
	due, err := q.GetPending(10)
	require.NoError(t, err)
	require.Len(t, due, 2)
	require.Equal(t, 2, pending(), "the waiting warning must not follow the critical alert")
}

// Quiet hours hold a return to critical, and the reminders that refresh it keep
// it news: the last message people got said warning.
func TestHeldReturnToCriticalStaysNews(t *testing.T) {
	now := time.Now()
	q := newQuietReplayQueue(t, t.TempDir(), &now)
	until := now.Add(time.Hour)
	for _, back := range []bool{true, false} {
		alert := quietReplayAlert("disk", alerts.AlertLevelCritical, now)
		alert.BackToCritical = back
		require.NoError(t, q.enqueueHeldFiring(&QueuedNotification{Type: "webhook", Status: QueueStatusPending,
			Alerts: []*alerts.Alert{alert}, Config: []byte(`{}`), MaxAttempts: 3, NextRetryAt: &until}))
	}
	rows := quietReplayRows(t, q)
	require.Len(t, rows, 1)
	require.True(t, rows[0].Alerts[0].BackToCritical)
}

// A rule change can finish before the grouping timer hands its alerts to the
// queue. The old timestamp must neither delay those alerts nor split the group.
func TestGroupedFiringUsesCurrentQuietHours(t *testing.T) {
	for _, change := range []string{"disabled", "shortened", "during handoff"} {
		t.Run(change, func(t *testing.T) {
			now := time.Now()
			q := newQuietReplayQueue(t, t.TempDir(), &now)
			q.now = nil // Rechecks use the real queue clock.
			owner := alerts.NewManagerWithDataDir(t.TempDir())
			t.Cleanup(owner.Stop)
			m, _, sink := newQuietReplayNotifier(t, q, owner)
			m.SetGroupingConfig(true, 600, true, true)
			held := pendingGroupSnapshot("disk", now, now, alerts.AlertLevelWarning, "held")
			held.Metadata[alerts.MetadataQuietHoursReplayAt] = now.Add(8 * time.Hour).UTC().Format(time.RFC3339Nano)
			m.SendAlert(held)
			earlier := now.Add(time.Hour).Truncate(time.Second)
			var until *time.Time
			if change != "disabled" {
				until = &earlier
			}
			m.SetQuietHoursPolicyProvider(func() func(*alerts.Alert, time.Time) *time.Time {
				snapshot := until
				if change == "during handoff" && until != nil {
					// Save completes while the old rule is on its way to the queue.
					until = nil
					m.RecheckHeldNotifications()
				}
				return func(a *alerts.Alert, _ time.Time) *time.Time {
					if a.Level == alerts.AlertLevelWarning {
						return snapshot
					}
					return nil
				}
			})
			m.RecheckHeldNotifications()
			m.SendAlert(pendingGroupSnapshot("net", now, now, alerts.AlertLevelCritical, "peer"))
			m.sendGroupedAlerts()
			ready, err := q.GetPending(10)
			require.NoError(t, err)
			require.NotEmpty(t, ready)
			for _, row := range ready {
				q.processNotification(row)
			}
			if change == "shortened" {
				require.Len(t, sink.all(), 1)
				require.Len(t, sink.all()[0].Alerts, 1)
				require.Equal(t, "net", sink.all()[0].Alerts[0].ID)
				rows := quietReplayRows(t, q)
				require.Len(t, rows, 2)
				for _, row := range rows {
					if row.Status == QueueStatusPending {
						require.Zero(t, row.Attempts)
						require.NotNil(t, row.NextRetryAt)
						require.Equal(t, earlier.Unix(), row.NextRetryAt.Unix())
					}
				}
				until = nil
				m.RecheckHeldNotifications()
				ready, err = q.GetPending(10)
				require.NoError(t, err)
				require.Len(t, ready, 1)
				q.processNotification(ready[0])
			}
			if change == "disabled" {
				require.Len(t, sink.all(), 1)
			}
			var ids []string
			for _, receipt := range sink.all() {
				for _, a := range receipt.Alerts {
					ids = append(ids, a.ID)
				}
			}
			require.ElementsMatch(t, []string{"disk", "net"}, ids)
		})
	}
}
