package alerts

import (
	"slices"
	"testing"
	"time"

	"github.com/rcourtman/pulse-go-rewrite/internal/models"
)

// setClock makes the alert manager believe that it is this time.
func (r *steadyAlertRig) setClock(now time.Time) {
	r.m.mu.Lock()
	defer r.m.mu.Unlock()
	r.m.now = func() time.Time { return now }
}

func (r *steadyAlertRig) escalateAfter(levels ...EscalationLevel) {
	r.m.mu.Lock()
	defer r.m.mu.Unlock()
	r.m.config.Schedule.Escalation = EscalationConfig{Enabled: true, Levels: levels}
}

func (r *steadyAlertRig) pollGuest(cpu float64, tags ...string) {
	r.t.Helper()
	r.m.CheckGuest(models.VM{ID: "pve1:pve1:100", VMID: 100, Name: "web", Node: "pve1", Instance: "pve1", Status: "running",
		CPU: cpu, Memory: models.Memory{Usage: 10}, Tags: tags}, "pve1")
}

// Someone tags a guest "pulse-monitor-only" to see its alerts without ever being
// told about them: not when one starts, not by an escalation, not when it ends.
func TestMonitorOnlyGuestIsShownButNeverNotified(t *testing.T) {
	for name, tc := range map[string]struct {
		tags []string
		told bool
	}{
		"ordinary guest":     {nil, true},
		"monitor-only guest": {[]string{"pulse-monitor-only"}, false},
	} {
		t.Run(name, func(t *testing.T) {
			rig := newSteadyAlertRig(t, ActivationActive, 5)
			rig.escalateAfter(EscalationLevel{After: 5, Notify: "all"})
			escalated := make(chan struct{}, 10)
			rig.m.SetEscalateCallback(func(*Alert, int) { escalated <- struct{}{} })
			resolved := make(chan *Alert, 1)
			rig.m.SetResolvedAlertCallback(func(alert *ResolvedAlert) { resolved <- alert.Alert })

			rig.pollGuest(1.0, tc.tags...)
			active := rig.m.GetActiveAlerts()
			if len(active) != 1 {
				t.Fatalf("active alerts = %d, want the CPU alert to be shown", len(active))
			}
			if got := !rig.m.ShouldSuppressNotification(active[0].Clone()); got != tc.told {
				t.Fatalf("a repeated message is allowed = %v, want %v", got, tc.told)
			}
			rig.setClock(time.Now().Add(time.Hour))
			rig.m.checkEscalations()
			if _, _, got := rig.m.PrepareEscalationNotification(&active[0], 1); got != tc.told {
				t.Fatalf("an escalation is allowed = %v, want %v", got, tc.told)
			}
			for i := 0; i < 5 && len(rig.m.GetActiveAlerts()) > 0; i++ {
				rig.pollGuest(0.01, tc.tags...)
			}
			select {
			case alert := <-resolved:
				if got := !rig.m.ShouldSuppressResolvedNotification(alert); got != tc.told {
					t.Fatalf("the recovery message is allowed = %v, want %v", got, tc.told)
				}
			case <-time.After(5 * time.Second):
				t.Fatal("the alert did not end")
			}
			rig.drain()
			want := int32(0)
			if tc.told {
				want = 1
			}
			if got := rig.delivered.Load(); got != want {
				t.Fatalf("notifications = %d, want %d", got, want)
			}
			if got := int32(len(escalated)); got != want {
				t.Fatalf("escalations = %d, want %d", got, want)
			}
		})
	}
}

// Every escalation level goes to its own people. The second one must not wake
// those of the first again and leave out its own.
func TestEachEscalationLevelNamesItsOwnDestinations(t *testing.T) {
	rig := newSteadyAlertRig(t, ActivationActive, 0)
	rig.escalateAfter(
		EscalationLevel{After: 5, Notify: "email", DestinationIDs: []string{"email"}},
		EscalationLevel{After: 10, Notify: "webhook", DestinationIDs: []string{"webhook:pager"}})
	targets := make(chan EscalationLevel, 10)
	rig.m.SetEscalateCallback(func(alert *Alert, level int) {
		if _, target, ok := rig.m.PrepareEscalationNotification(alert, level); ok {
			targets <- target
		}
	})
	rig.poll(90)
	start := time.Now()
	for _, step := range []struct {
		minutes int
		notify  string
		ids     []string
	}{{6, "email", []string{"email"}}, {11, "webhook", []string{"webhook:pager"}}} {
		rig.setClock(start.Add(time.Duration(step.minutes) * time.Minute))
		rig.m.checkEscalations()
		select {
		case got := <-targets:
			if got.Notify != step.notify || !slices.Equal(got.DestinationIDs, step.ids) {
				t.Fatalf("after %d minutes: escalated to %s %v, want %s %v", step.minutes, got.Notify, got.DestinationIDs, step.notify, step.ids)
			}
		case <-time.After(5 * time.Second):
			t.Fatalf("after %d minutes: no escalation", step.minutes)
		}
	}
}

// A usage alert that comes and goes is paused for flapping. What fired during
// the pause was not sent, so it must not use up the hourly limit. Otherwise the
// problem that is still there after the pause stays unannounced.
func TestAlertsPausedForFlappingDoNotUseUpTheHourlyLimit(t *testing.T) {
	rig := newSteadyAlertRig(t, ActivationActive, 0)
	rig.m.mu.Lock()
	rig.m.config.Schedule.MaxAlertsHour = 6
	rig.m.mu.Unlock()
	fires := func() {
		for i := 0; i < 5 && len(rig.m.GetActiveAlerts()) == 0; i++ {
			rig.poll(90)
		}
		rig.activeAlertID()
	}
	for range 8 {
		fires()
		for i := 0; i < 5 && len(rig.m.GetActiveAlerts()) > 0; i++ {
			rig.poll(50)
		}
	}
	fires()
	rig.waitFor("the alerts before the pause", func() bool { return rig.delivered.Load() == 4 })
	if diagnosis := rig.diagnosis(); !diagnosis.FlappingActive {
		t.Fatalf("the alert is not paused for flapping: %+v", diagnosis)
	}

	id := rig.activeAlertID()
	rig.m.mu.Lock()
	rig.m.suppressedUntil[id] = time.Now().Add(-time.Second)
	rig.m.mu.Unlock()
	rig.m.checkEscalations()
	rig.drain()
	if got := rig.delivered.Load(); got != 5 {
		t.Fatalf("notifications after the pause = %d, want 5", got)
	}
}

// "Why was I not told?" must name the real reason while delivery is not turned
// on, and must not claim that the alert would be sent.
func TestDeliveryDiagnosisSaysThatDeliveryIsNotTurnedOn(t *testing.T) {
	for _, state := range []ActivationState{ActivationPending, ActivationSnoozed} {
		t.Run(string(state), func(t *testing.T) {
			rig := newSteadyAlertRig(t, state, 5)
			rig.poll(90)
			got := rig.diagnosis()
			if got.Status != AlertDeliveryStatusSuppressed || got.Reason != AlertDeliveryReasonNotificationsInactive || got.NotificationsEnabled {
				t.Fatalf("diagnosis with delivery %s = %s, %s, enabled=%v", state, got.Status, got.Reason, got.NotificationsEnabled)
			}
			rig.m.mu.Lock()
			rig.m.config.ActivationState = ActivationActive
			rig.m.mu.Unlock()
			if got := rig.diagnosis(); got.Status != AlertDeliveryStatusWouldSend || !got.NotificationsEnabled {
				t.Fatalf("diagnosis with delivery on = %s, %s, enabled=%v", got.Status, got.Reason, got.NotificationsEnabled)
			}
		})
	}
}

// A message that still waits in the queue when maintenance starts must not go
// out during the window. It is let go afterwards.
func TestQueuedFiringWaitsForMaintenanceToEnd(t *testing.T) {
	rig := newSteadyAlertRig(t, ActivationActive, 0)
	rig.poll(90)
	queued := rig.m.GetActiveAlerts()[0]
	began := time.Now()
	start, end := began.Add(-time.Minute), began.Add(20*time.Minute)
	rig.m.SetOperatorIntentContextResolver(func(id string, _ time.Time) (OperatorIntentContext, bool) {
		return OperatorIntentContext{MaintenanceStartAt: &start, MaintenanceEndAt: &end}, id == queued.ResourceID
	})
	for _, step := range []struct {
		after time.Duration
		held  bool
	}{{0, true}, {19 * time.Minute, true}, {21 * time.Minute, false}} {
		rig.setClock(began.Add(step.after))
		if got := rig.m.HoldNotification(&queued, false).Held; got != step.held {
			t.Fatalf("%s into a 20 minute window: held = %v, want %v", step.after, got, step.held)
		}
	}
}

// Maintenance ended a disk alert, and the machine is still down afterwards. The
// disk has not recovered, so nobody may be told that it has.
func TestPartOfAnOfflineMachineIsNotAnnouncedAsRecovered(t *testing.T) {
	for name, offline := range map[string]bool{"machine is back": false, "machine is offline": true} {
		t.Run(name, func(t *testing.T) {
			rig := newSteadyAlertRig(t, ActivationActive, 0)
			host := models.Host{ID: "nas", Hostname: "nas", Status: "online", LastSeen: time.Now(),
				Disks: []models.Disk{{Mountpoint: "/data", Device: "/dev/sda1", Total: 1000, Used: 970, Free: 30, Usage: 97}}}
			for i := 0; i < 5 && len(rig.m.GetActiveAlerts()) == 0; i++ {
				rig.m.CheckHost(host)
			}
			disk := rig.m.GetActiveAlerts()[0]
			resolved := make(chan *Alert, 1)
			rig.m.SetResolvedAlertCallback(func(alert *ResolvedAlert) { resolved <- alert.Alert.Clone() })
			began := time.Now()
			start, end := began.Add(-time.Minute), began.Add(time.Minute)
			rig.m.SetOperatorIntentContextResolver(func(id string, _ time.Time) (OperatorIntentContext, bool) {
				return OperatorIntentContext{MaintenanceStartAt: &start, MaintenanceEndAt: &end}, id == disk.ResourceID
			})
			rig.m.ReconcileOperatorIntentState()
			var recovery *Alert
			select {
			case recovery = <-resolved:
			case <-time.After(5 * time.Second):
				t.Fatal("maintenance did not end the disk alert")
			}
			if rig.m.ShouldSuppressResolvedNotification(recovery) {
				t.Fatal("the recovery was dropped")
			}
			rig.m.HoldNotification(recovery, true)
			if offline {
				for i := 0; i < 5 && len(rig.m.GetActiveAlerts()) == 0; i++ {
					rig.m.HandleHostOffline(host)
				}
				rig.activeAlertID()
			}
			// The first check after the window starts the time an alert has to
			// come back. Look again once that has passed.
			rig.setClock(began.Add(time.Hour))
			rig.m.HoldNotification(recovery, true)
			rig.setClock(began.Add(time.Hour + maintenanceRecoverySettle))
			if got := rig.m.HoldNotification(recovery, true).Held; got != offline {
				t.Fatalf("recovery held = %v, want %v (disk %s)", got, offline, disk.ResourceID)
			}
		})
	}
}
