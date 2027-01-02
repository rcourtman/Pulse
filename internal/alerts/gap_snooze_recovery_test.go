package alerts

import (
	"testing"
	"time"
)

// Someone who snoozed an alert asked for silence, so its end during the snooze is
// not announced either. A snooze that ran out before does not hide the recovery.
func TestRecoveryDuringASnoozeIsNotSent(t *testing.T) {
	for name, tc := range map[string]struct {
		snoozed, resolvesAfter time.Duration
		sent                   bool
	}{
		"during the snooze":            {time.Hour, 0, false},
		"after the snooze had run out": {time.Minute, 2 * time.Minute, true},
	} {
		t.Run(name, func(t *testing.T) {
			rig := newSteadyAlertRig(t, ActivationActive, 0)
			resolved := make(chan *Alert, 1)
			rig.m.SetResolvedAlertCallback(func(alert *ResolvedAlert) { resolved <- alert.Alert })
			rig.poll(90)
			now := time.Now()
			// The snooze began long enough ago to end before the recovery.
			rig.setClock(now.Add(-tc.resolvesAfter))
			if err := rig.m.SnoozeAlert(rig.activeAlertID(), "operator", now.Add(-tc.resolvesAfter+tc.snoozed)); err != nil {
				t.Fatal(err)
			}
			rig.setClock(now)
			rig.poll(10)
			select {
			case alert := <-resolved:
				if got := !rig.m.ShouldSuppressResolvedNotification(alert); got != tc.sent {
					t.Fatalf("the recovery is sent = %v, want %v", got, tc.sent)
				}
			case <-time.After(5 * time.Second):
				t.Fatal("the alert did not end")
			}
		})
	}
}
