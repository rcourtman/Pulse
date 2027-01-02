package monitoring

import (
	"database/sql"
	"path/filepath"
	"sync"
	"testing"
	"time"

	"github.com/rcourtman/pulse-go-rewrite/internal/alerts"
	"github.com/rcourtman/pulse-go-rewrite/internal/notifications"
	"github.com/stretchr/testify/require"
)

// deliver does what the Schedule page does when delivery is switched.
func (r *recoveryRig) deliver(on bool) {
	cfg := r.mgr.GetConfig()
	cfg.ActivationState = alerts.ActivationSnoozed
	if on {
		cfg.ActivationState = alerts.ActivationActive
	}
	r.mgr.UpdateConfig(cfg)
	r.nm.SetEnabled(on)
	r.nm.RecheckHeldNotifications()
	if on {
		r.mgr.NotifyOpenAlerts(r.nm.WaitingFirings())
	}
}

// makeDue moves the clock past every waiting deadline.
func (r *recoveryRig) makeDue() {
	r.t.Helper()
	db, err := sql.Open("sqlite", filepath.Join(r.dataDir, "notification_queue.db")+"?_pragma=busy_timeout(5000)")
	require.NoError(r.t, err)
	defer db.Close()
	_, err = db.Exec(`UPDATE notification_queue SET next_retry_at = 1 WHERE status = 'pending'`)
	require.NoError(r.t, err)
}

func (r *recoveryRig) expectNothingFor(wait time.Duration) {
	r.t.Helper()
	select {
	case got := <-r.received:
		r.t.Fatalf("unexpected %q", got)
	case <-time.After(wait):
	}
}

func TestDeliveryTurnedOffAndOnSendsWhatWaitedOnce(t *testing.T) {
	t.Run("held by quiet hours", func(t *testing.T) {
		t.Parallel()
		rig := newRecoveryRig(t)
		rig.startQuietHours()
		rig.storage("stays", 88)
		rig.storage("clears", 88)
		rig.waitPending(2)
		rig.deliver(false)
		rig.storage("clears", 50)
		rig.storage("unseen", 88)
		rig.storage("unseen", 50)
		rig.deliver(true)
		time.Sleep(500 * time.Millisecond)
		rig.waitPending(1)
		rig.endQuietHours()
		rig.expect("alert warning stays")
		rig.makeDue()
		rig.expectQuiet()
		rig.storage("stays", 50)
		rig.expect("resolved warning stays")
		rig.expectQuiet()
	})

	t.Run("in the grouping window", func(t *testing.T) {
		t.Parallel()
		rig := newRecoveryRig(t)
		rig.nm.SetGroupingWindow(3600)
		rig.storage("stays", 88)
		rig.storage("clears", 88)
		time.Sleep(200 * time.Millisecond)
		rig.deliver(false)
		rig.makeDue()
		rig.expectNothingFor(6 * time.Second)
		rig.storage("clears", 50)
		rig.nm.SetGroupingWindow(0)
		rig.deliver(true)
		rig.expect("alert warning stays")
		rig.makeDue()
		rig.expectQuiet()
	})
}

func TestRecoveryWhileDeliveryIsOffIsSentWhenItReturns(t *testing.T) {
	t.Parallel()
	rig := newRecoveryRig(t)
	rig.storage("backups", 88)
	rig.expect("alert warning backups")
	rig.deliver(false)
	// This destination never got the alert, so it is owed nothing.
	rig.nm.AddWebhook(notifications.WebhookConfig{ID: "late", Name: "late", URL: rig.url + "/late", Enabled: true,
		Template: `{"event":"late {{.Event}}","level":"{{.Level}}","name":"{{.ResourceName}}"}`})
	rig.storage("backups", 50)
	rig.storage("unseen", 88)
	rig.storage("unseen", 50)
	rig.expectNothingFor(6 * time.Second)
	rig.deliver(true)
	rig.expect("resolved warning backups")
	rig.expectQuiet()
}

func TestAcknowledgedAlertDoesNotLeaveTheQueue(t *testing.T) {
	t.Parallel()
	rig := newRecoveryRig(t)
	rig.startQuietHours()
	rig.storage("backups", 88)
	rig.storage("media", 88)
	rig.waitPending(2)
	for _, alert := range rig.mgr.GetActiveAlerts() {
		if alert.ResourceName == "backups" {
			require.NoError(t, rig.mgr.AcknowledgeAlert(alert.ID, "operator"))
		}
	}
	rig.endQuietHours()
	require.Equal(t, "alert warning media", <-rig.received)
	rig.waitPending(1)
	rig.expectNothingFor(6 * time.Second)
	for _, alert := range rig.mgr.GetActiveAlerts() {
		if alert.Acknowledged {
			require.NoError(t, rig.mgr.UnacknowledgeAlert(alert.ID))
		}
	}
	rig.makeDue()
	rig.expect("alert warning backups")
	rig.expectQuiet()
}

func TestHeldNotificationFollowsAScheduleChange(t *testing.T) {
	t.Parallel()
	rig := newRecoveryRig(t)
	rig.startQuietHours()
	rig.storage("backups", 88)
	rig.waitPending(1)
	rig.nm.RecheckHeldNotifications()
	rig.expectNothingFor(6 * time.Second) // Still quiet.
	cfg := rig.mgr.GetConfig()
	cfg.Schedule.QuietHours.Enabled = false
	rig.mgr.UpdateConfig(cfg)
	rig.nm.RecheckHeldNotifications()
	rig.expect("alert warning backups")
	rig.storage("backups", 50) // Not held until the end that no longer applies.
	rig.expect("resolved warning backups")
	rig.expectQuiet()
}

func TestHeldRecoveryIsDroppedWithRecoveryMessagesOff(t *testing.T) {
	t.Parallel()
	rig := newRecoveryRig(t)
	rig.storage("backups", 88)
	rig.expect("alert warning backups")
	rig.startQuietHours()
	rig.storage("backups", 50)
	rig.waitPending(1)
	rig.nm.SetNotifyOnResolve(false)
	rig.waitPending(0)
	rig.endQuietHours()
	rig.expectQuiet()
}

func TestRecoveryAfterDestinationWasOffWhileTheAlertWaited(t *testing.T) {
	t.Parallel()
	rig := newRecoveryRig(t)
	rig.startQuietHours()
	rig.storage("backups", 88)
	rig.waitPending(1)
	hook := rig.nm.GetWebhooks()[0]
	for _, enabled := range []bool{false, true} {
		hook.Enabled = enabled
		require.NoError(t, rig.nm.UpdateWebhook(hook.ID, hook))
	}
	rig.endQuietHours()
	rig.expect("alert warning backups")
	rig.storage("backups", 50)
	rig.expect("resolved warning backups")
	rig.expectQuiet()
}

// The alert manager counts an alert as sent when it hands it over. Delivery can
// be turned off before the notification side takes it.
func TestAlertHandedOverWhileDeliveryTurnsOffIsSentWhenItIsBackOn(t *testing.T) {
	t.Parallel()
	rig := newRecoveryRig(t)
	reached, handOver := make(chan struct{}), make(chan struct{})
	var once sync.Once
	rig.monitor.alertToldCallback = func(*alerts.Alert) bool {
		once.Do(func() { close(reached) })
		<-handOver
		return false
	}
	rig.storage("stays", 88)
	<-reached
	rig.deliver(false)
	close(handOver)
	rig.monitor.notificationProducers.wg.Wait()
	rig.deliver(true)
	rig.expect("alert warning stays")
	// One pause later the warning was sent, so it is not repeated.
	rig.deliver(false)
	rig.deliver(true)
	rig.expectQuiet()
}
