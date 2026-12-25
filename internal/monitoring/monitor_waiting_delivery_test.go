package monitoring

import (
	"testing"
	"time"
)

func (r *recoveryRig) expectNothingFor(wait time.Duration) {
	r.t.Helper()
	select {
	case got := <-r.received:
		r.t.Fatalf("unexpected %q", got)
	case <-time.After(wait):
	}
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
