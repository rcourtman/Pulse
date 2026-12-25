package alerts

import (
	"sync/atomic"
	"testing"
	"time"

	"github.com/rcourtman/pulse-go-rewrite/internal/models"
)

// A queued firing waits while its alert is acknowledged or snoozed, and is let
// go when that ends.
func TestQueuedFiringWaitsForAcknowledgeAndSnooze(t *testing.T) {
	rig := newSteadyAlertRig(t, ActivationActive, 0)
	rig.poll(90)
	queued := rig.m.GetActiveAlerts()[0]
	assertHeld := func(when string, want bool) {
		t.Helper()
		if got := rig.m.HoldNotification(&queued, false); got != want {
			t.Fatalf("%s: held = %v, want %v", when, got, want)
		}
	}
	must := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	assertHeld("open", false)
	must(rig.m.AcknowledgeAlert(queued.ID, "operator"))
	assertHeld("acknowledged", true)
	rig.poll(97)
	must(rig.m.UnacknowledgeAlert(queued.ID))
	assertHeld("the critical message is owed", true)
	rig.m.checkEscalations()
	assertHeld("the critical message was sent", false)
	must(rig.m.SnoozeAlert(queued.ID, "operator", time.Now().Add(time.Hour)))
	assertHeld("snoozed", true)
	must(rig.m.UnsnoozeAlert(queued.ID, "operator"))
	assertHeld("resumed", false)
	older := queued
	older.StartTime = older.StartTime.Add(-time.Hour)
	must(rig.m.AcknowledgeAlert(queued.ID, "operator"))
	if rig.m.HoldNotification(&older, false) {
		t.Fatal("acknowledging this occurrence held a message about an earlier one")
	}
}

// A message keeps the ID it was queued under when its guest moves to another node.
func TestQueuedFiringOfAMovedGuestIsHeld(t *testing.T) {
	m := newTestManager(t)
	cfg := m.GetConfig()
	cfg.Enabled, cfg.ActivationState = true, ActivationActive
	m.UpdateConfig(cfg)
	stopped := func(node string) Alert {
		for range 3 {
			m.CheckGuest(models.VM{ID: "home:" + node + ":101", VMID: 101, Name: "nas", Node: node, Instance: "home", Type: "qemu", Status: "stopped"}, "home")
		}
		open := m.GetActiveAlerts()
		if len(open) != 1 {
			t.Fatalf("%d open alerts on %s, want 1", len(open), node)
		}
		return open[0]
	}
	before := stopped("pve1")
	queued := before.ForDelivery()
	moved := stopped("pve2")
	if moved.ID == queued.ID {
		t.Fatal("the alert did not move")
	}
	if m.HoldNotification(queued, false) {
		t.Fatal("held an open alert")
	}
	if err := m.AcknowledgeAlert(moved.ID, "operator"); err != nil {
		t.Fatal(err)
	}
	if !m.HoldNotification(queued, false) {
		t.Fatal("an acknowledged alert would still be sent")
	}
}

// A maintenance window closes its alerts without looking at the problem. The
// recovery is sent after the window, once the alert had time to come back.
func TestRecoveryFromMaintenanceWaitsForTheWindow(t *testing.T) {
	for name, tc := range map[string]struct {
		after func(*steadyAlertRig)
		held  bool
	}{
		"fixed in the window": {func(r *steadyAlertRig) { r.poll(50) }, false},
		"still full":          {func(r *steadyAlertRig) { r.poll(90) }, true},
		"offline":             {func(r *steadyAlertRig) { r.pollLocalOffline() }, true},
	} {
		t.Run(name, func(t *testing.T) {
			rig := newSteadyAlertRig(t, ActivationActive, 0)
			rig.poll(90)
			resourceID := rig.m.GetActiveAlerts()[0].ResourceID
			now := time.Now()
			began := now
			var ended atomic.Bool
			recovered := make(chan *Alert, 1)
			rig.m.SetResolvedAlertCallback(func(r *ResolvedAlert) { recovered <- r.Alert.Clone() })
			rig.m.SetOperatorIntentContextResolver(func(id string, at time.Time) (OperatorIntentContext, bool) {
				start, end := began.Add(-time.Minute), began.Add(20*time.Minute)
				return OperatorIntentContext{MaintenanceStartAt: &start, MaintenanceEndAt: &end}, id == resourceID && !ended.Load()
			})
			rig.m.ReconcileOperatorIntentState()
			var resolved *Alert
			select {
			case resolved = <-recovered:
			case <-time.After(5 * time.Second):
				t.Fatal("the window did not close the alert")
			}
			if rig.m.ShouldSuppressResolvedNotification(resolved) {
				t.Fatal("the recovery was dropped")
			}
			// The window has ended.
			ended.Store(true)
			rig.m.mu.Lock()
			rig.m.now = func() time.Time { return now }
			rig.m.mu.Unlock()
			assertHeld := func(when string, want bool) {
				t.Helper()
				if got := rig.m.HoldNotification(resolved, true); got != want {
					t.Fatalf("%s: held = %v, want %v", when, got, want)
				}
			}
			assertHeld("right after the window", true)
			tc.after(rig)
			now = now.Add(4 * time.Minute)
			assertHeld("four minutes later", true)
			now = now.Add(2 * time.Minute)
			assertHeld("six minutes later", tc.held)
			assertHeld("for a second destination", tc.held)
		})
	}
}
