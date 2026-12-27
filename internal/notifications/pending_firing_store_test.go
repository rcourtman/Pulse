package notifications

import (
	"testing"
	"time"

	"github.com/rcourtman/pulse-go-rewrite/internal/alerts"
	"github.com/stretchr/testify/require"
)

// savedPendingFiring returns how many grouped alerts a killed process would
// leave for the next one.
func savedPendingFiring(t *testing.T, m *NotificationManager) []*alerts.Alert {
	t.Helper()
	pending, _, err := m.GetQueue().pendingFiring()
	require.NoError(t, err)
	return pending
}

func groupingManager(m *NotificationManager) { m.SetGroupingConfig(true, 600, true, true) }

// A killed process never runs Stop, so the tests open a second manager on the
// same directory while the first still holds its group.
func TestAlertsWaitingForTheirGroupSurviveAKill(t *testing.T) {
	f := newShutdownAdmissionFixture(t)
	start := time.Now().UTC().Add(-time.Minute)
	critical := pendingGroupSnapshot("critical", start, start, alerts.AlertLevelCritical, "critical")
	reminder := pendingGroupSnapshot("reminder", start, start, alerts.AlertLevelWarning, "reminder")
	reminder.Reminder = true

	killed := f.open(groupingManager)
	killed.SendAlert(critical)
	killed.SendAlert(reminder)
	require.Empty(t, quietReplayRows(t, killed.GetQueue()))
	killed.mu.RLock()
	deadline := killed.groupDeadline
	killed.mu.RUnlock()

	next := f.open(groupingManager)
	require.NoError(t, next.StartQueueProcessingWithConfiguration(true))
	next.mu.RLock()
	restored := append([]*alerts.Alert(nil), next.pendingAlerts...)
	restoredDeadline := next.groupDeadline
	next.mu.RUnlock()
	require.Len(t, restored, 2)
	require.Equal(t, "critical", restored[0].Message)
	require.False(t, restored[0].Reminder)
	require.True(t, restored[1].Reminder, "a reminder must still pass the cooldown of the message before it")
	require.WithinDuration(t, deadline, restoredDeadline, time.Second, "the restart moved the group's deadline")

	// The alert manager may announce the restored alert again. It is one message.
	next.SendAlert(critical)
	next.sendGroupedAlerts()
	rows := quietReplayRows(t, next.GetQueue())
	require.Len(t, rows, 1)
	require.Len(t, rows[0].Alerts, 2)
	require.Empty(t, savedPendingFiring(t, next), "a sent group would be sent again after the next restart")
}

func TestAGroupOverdueAfterAKillWaitsForTheFirstPoll(t *testing.T) {
	f := newShutdownAdmissionFixture(t)
	start := time.Now().UTC().Add(-time.Minute)
	killed := f.open(groupingManager)
	alert := pendingGroupSnapshot("overdue", start, start, alerts.AlertLevelCritical, "overdue")
	require.NoError(t, killed.GetQueue().savePendingFiring(alert, start))

	next := f.open(groupingManager)
	before := time.Now()
	require.NoError(t, next.StartQueueProcessingWithConfiguration(true))
	next.mu.RLock()
	deadline := next.groupDeadline
	next.mu.RUnlock()
	require.False(t, deadline.Before(before.Add(restoredGroupDelay)))

	// It recovered while Pulse was down, so nobody hears of it.
	require.True(t, next.CancelResolvedAlert(alert))
	require.Empty(t, savedPendingFiring(t, next))
}

// Whatever ends a group must also end its saved copy, or the next restart
// would send it a second time.
func TestNothingIsRestoredOnceAGroupHasEnded(t *testing.T) {
	for name, end := range map[string]func(*NotificationManager, *alerts.Alert){
		"stop":         func(m *NotificationManager, _ *alerts.Alert) { m.Stop() },
		"sent":         func(m *NotificationManager, _ *alerts.Alert) { m.sendGroupedAlerts() },
		"recovered":    func(m *NotificationManager, a *alerts.Alert) { m.CancelResolvedAlert(a) },
		"cancelled":    func(m *NotificationManager, a *alerts.Alert) { m.CancelAlert(a.ID) },
		"paused":       func(m *NotificationManager, _ *alerts.Alert) { m.SetEnabled(false) },
		"grouping off": func(m *NotificationManager, _ *alerts.Alert) { m.SetGroupingConfig(false, 0, false, false) },
	} {
		t.Run(name, func(t *testing.T) {
			f := newShutdownAdmissionFixture(t)
			start := time.Now().UTC().Add(-time.Minute)
			alert := pendingGroupSnapshot("cpu", start, start, alerts.AlertLevelCritical, "cpu")
			m := f.open(groupingManager)
			m.SendAlert(alert)
			require.Len(t, savedPendingFiring(t, m), 1)
			end(m, alert)
			next := f.open(groupingManager)
			require.Empty(t, savedPendingFiring(t, next))
			require.NoError(t, next.StartQueueProcessingWithConfiguration(true))
			next.mu.RLock()
			defer next.mu.RUnlock()
			require.Empty(t, next.pendingAlerts)
			require.Nil(t, next.groupTimer)
		})
	}
}

// An alert sent at once has no group, so it leaves no copy behind.
func TestImmediateAlertIsNotSaved(t *testing.T) {
	f := newShutdownAdmissionFixture(t)
	start := time.Now().UTC().Add(-time.Minute)
	m := f.open(nil)
	m.SendAlert(pendingGroupSnapshot("cpu", start, start, alerts.AlertLevelCritical, "cpu"))
	require.Len(t, quietReplayRows(t, m.GetQueue()), 1)
	require.Empty(t, savedPendingFiring(t, m))
}

// The clock was a day ahead when the alert was saved, then corrected.
func TestAWrongClockDoesNotHoldBackARestoredGroup(t *testing.T) {
	f := newShutdownAdmissionFixture(t)
	start := time.Now().UTC().Add(-time.Minute)
	killed := f.open(groupingManager)
	alert := pendingGroupSnapshot("cpu", start, start, alerts.AlertLevelCritical, "cpu")
	require.NoError(t, killed.GetQueue().savePendingFiring(alert, time.Now().Add(24*time.Hour)))

	next := f.open(groupingManager)
	require.NoError(t, next.StartQueueProcessingWithConfiguration(true))
	next.mu.RLock()
	defer next.mu.RUnlock()
	require.False(t, next.groupDeadline.After(time.Now().Add(10*time.Minute)))
}

// The kill came after the recovery was saved, before it cancelled the message.
func TestARecoveredAlertIsNotRestored(t *testing.T) {
	f := newShutdownAdmissionFixture(t)
	start := time.Now().UTC().Add(-time.Minute)
	killed := f.open(groupingManager)
	killed.SendAlert(pendingGroupSnapshot("recovered", start, start, alerts.AlertLevelCritical, "recovered"))
	killed.SendAlert(pendingGroupSnapshot("open", start, start, alerts.AlertLevelCritical, "open"))

	next := f.open(groupingManager)
	next.SetOccurrenceLifecycleProvider(func(id string, _ time.Time) alerts.NotificationOccurrenceLifecycle {
		if id == "recovered" {
			return alerts.NotificationOccurrenceLifecycle{State: alerts.NotificationOccurrenceResolved}
		}
		return alerts.NotificationOccurrenceLifecycle{State: alerts.NotificationOccurrenceActive}
	})
	require.NoError(t, next.StartQueueProcessingWithConfiguration(true))
	next.mu.RLock()
	require.Len(t, next.pendingAlerts, 1)
	next.mu.RUnlock()
	saved := savedPendingFiring(t, next)
	require.Len(t, saved, 1)
	require.Equal(t, "open", saved[0].ID)
}

func TestRestoredGroupKeepsWinningObservationAndCriticalReturn(t *testing.T) {
	for _, tc := range []struct {
		name  string
		delay time.Duration
		level alerts.AlertLevel
		want  string
		back  bool
	}{
		{"older warning", -time.Second, alerts.AlertLevelWarning, "critical", true},
		{"simultaneous warning", 0, alerts.AlertLevelWarning, "critical", true},
		{"critical refresh", time.Second, alerts.AlertLevelCritical, "update", true},
		{"actually eased", time.Second, alerts.AlertLevelWarning, "update", false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			f := newShutdownAdmissionFixture(t)
			start := time.Now().UTC().Add(-time.Minute)
			seen := start.Add(time.Second)
			first := pendingGroupSnapshot("disk", start, seen, alerts.AlertLevelCritical, "critical")
			first.BackToCritical = true
			update := pendingGroupSnapshot("disk", start, seen.Add(tc.delay), tc.level, "update")
			update.Reminder = true
			killed := f.open(groupingManager)
			killed.SendAlert(first)
			killed.SendAlert(update)
			next := f.open(groupingManager)
			require.NoError(t, next.StartQueueProcessingWithConfiguration(true))
			next.mu.RLock()
			defer next.mu.RUnlock()
			require.Len(t, next.pendingAlerts, 1)
			got := next.pendingAlerts[0]
			require.Equal(t, tc.want, got.Message)
			require.Equal(t, "transition-"+tc.want, got.LatestTransition.ID)
			require.Equal(t, tc.back, got.BackToCritical)
			require.True(t, got.Reminder)
		})
	}
}

func TestRestoredGroupDoesNotInheritDetachedCriticalReturn(t *testing.T) {
	f := newShutdownAdmissionFixture(t)
	m := f.open(groupingManager)
	start := time.Now().UTC().Add(-time.Minute)
	first := pendingGroupSnapshot("disk", start, start, alerts.AlertLevelCritical, "first")
	first.BackToCritical, first.Reminder = true, true
	m.SendAlert(first)

	// Pause the flush after taking the batch but before cleaning up its rows.
	m.destinationMu.Lock()
	m.mu.Lock()
	batch, taken := m.takePendingFiringLocked()
	m.mu.Unlock()
	m.destinationMu.Unlock()
	require.Len(t, batch, 1)
	require.True(t, batch[0].BackToCritical)

	m.SetGroupingWindow(300)
	m.SendAlert(pendingGroupSnapshot("disk", start, start.Add(time.Second), alerts.AlertLevelCritical, "second"))
	m.queue.forgetPendingFiring(batch, taken)
	m.mu.RLock()
	live, deadline := m.pendingAlerts[0], m.groupDeadline
	m.mu.RUnlock()
	require.False(t, live.BackToCritical)
	require.False(t, live.Reminder)

	next := f.open(groupingManager)
	require.NoError(t, next.StartQueueProcessingWithConfiguration(true))
	next.mu.RLock()
	defer next.mu.RUnlock()
	require.Len(t, next.pendingAlerts, 1)
	got := next.pendingAlerts[0]
	require.Equal(t, live.Message, got.Message)
	require.Equal(t, live.LatestTransition.ID, got.LatestTransition.ID)
	require.True(t, live.LastSeen.Equal(got.LastSeen))
	require.Equal(t, live.Level, got.Level)
	require.Equal(t, live.BackToCritical, got.BackToCritical)
	require.Equal(t, live.Reminder, got.Reminder)
	require.True(t, deadline.Equal(next.groupDeadline))
	record := notificationRecord{level: first.Level, alertStart: start, lastSent: time.Now()}
	require.True(t, receiptInCooldown(record, got, time.Minute))
}
