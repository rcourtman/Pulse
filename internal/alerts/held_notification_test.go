package alerts

import (
	"testing"
	"time"

	"github.com/rcourtman/pulse-go-rewrite/internal/models"
)

func (r *steadyAlertRig) pollStatus(status string) {
	r.t.Helper()
	r.m.CheckStorage(models.Storage{ID: "pve1-nfs", Name: "nfs", Node: "pve1", Instance: "pve1", Status: status})
}

func (r *steadyAlertRig) pollLocalOffline() {
	r.t.Helper()
	for range 5 {
		r.m.CheckStorage(models.Storage{ID: "pve1-local", Name: "local", Node: "pve1", Instance: "pve1", Status: "offline"})
	}
}

// goesOffline polls until the storage alert is open and comesBack until it is
// closed, the way a real outage passes its confirmations.
func (r *steadyAlertRig) goesOffline() {
	r.t.Helper()
	for i := 0; i < 5 && len(r.m.GetActiveAlerts()) == 0; i++ {
		r.pollStatus("offline")
	}
	r.activeAlertID()
}

func (r *steadyAlertRig) comesBack() {
	r.t.Helper()
	for i := 0; i < 5 && len(r.m.GetActiveAlerts()) > 0; i++ {
		r.pollStatus("available")
	}
	if active := r.m.GetActiveAlerts(); len(active) != 0 {
		r.t.Fatalf("storage alert did not clear: %+v", active)
	}
}

// Storage that drops out five times in a few minutes and then stays down fires
// once more while its notifications are paused for flapping. Nothing evaluates
// that firing as new again, so the outage must be announced when the pause ends.
func TestOutageThatOutlastsFlappingPauseIsAnnounced(t *testing.T) {
	rig := newSteadyAlertRig(t, ActivationActive, 5)
	for range 4 {
		rig.goesOffline()
		rig.comesBack()
	}
	rig.goesOffline()
	rig.waitFor("four announced outages", func() bool { return rig.delivered.Load() == 4 })
	if diagnosis := rig.diagnosis(); !diagnosis.FlappingActive {
		t.Fatalf("fifth outage is not held for flapping: %+v", diagnosis)
	}
	rig.m.checkEscalations()
	if rig.delivered.Load() != 4 {
		t.Fatalf("%d notifications during the flapping pause, want 4", rig.delivered.Load())
	}

	id := rig.activeAlertID()
	rig.m.mu.Lock()
	rig.m.suppressedUntil[id] = time.Now().Add(-time.Second)
	rig.m.mu.Unlock()
	for range 3 {
		rig.pollStatus("offline")
		rig.m.checkEscalations()
	}
	rig.drain()
	if rig.delivered.Load() != 5 {
		t.Fatalf("%d notifications after the pause ended with the storage still down, want 5", rig.delivered.Load())
	}
}

// The hourly limit delays a notification. It must not lose the last one, which
// is the outage that is still going on.
func TestOutageHeldByHourlyLimitIsAnnouncedWhenTheHourPasses(t *testing.T) {
	rig := newSteadyAlertRig(t, ActivationActive, 5)
	rig.m.mu.Lock()
	rig.m.config.FlappingEnabled = false
	rig.m.config.Schedule.MaxAlertsHour = 2
	rig.m.mu.Unlock()
	for range 2 {
		rig.goesOffline()
		rig.comesBack()
	}
	rig.goesOffline()
	rig.m.checkEscalations()
	rig.waitFor("two announced outages", func() bool { return rig.delivered.Load() == 2 })

	id := rig.activeAlertID()
	rig.m.mu.Lock()
	for i := range rig.m.alertRateLimit[id] {
		rig.m.alertRateLimit[id][i] = time.Now().Add(-61 * time.Minute)
	}
	rig.m.mu.Unlock()
	rig.m.checkEscalations()
	rig.m.checkEscalations()
	rig.drain()
	if rig.delivered.Load() != 3 {
		t.Fatalf("%d notifications once the hour passed with the storage still down, want 3", rig.delivered.Load())
	}
}

// A snoozed alert is still polled. Those polls must neither use up the hourly
// limit, which would keep the alert quiet after the snooze, nor forget that the
// alert was announced, which would drop its recovery message.
func TestSnoozedAlertKeepsItsNotificationState(t *testing.T) {
	snoozed := func(t *testing.T) *steadyAlertRig {
		rig := newSteadyAlertRig(t, ActivationActive, 5)
		rig.poll(90)
		rig.waitFor("first notification", func() bool { return rig.delivered.Load() == 1 })
		if err := rig.m.SnoozeAlert(rig.activeAlertID(), "operator", time.Now().Add(time.Hour)); err != nil {
			t.Fatal(err)
		}
		rig.ageLastNotification(10)
		for range 15 {
			rig.poll(90)
		}
		if err := rig.m.UnsnoozeAlert(rig.activeAlertID(), "operator"); err != nil {
			t.Fatal(err)
		}
		return rig
	}

	t.Run("reminder resumes", func(t *testing.T) {
		rig := snoozed(t)
		rig.poll(90)
		rig.drain()
		if rig.delivered.Load() != 2 {
			t.Fatalf("%d notifications after the snooze ended, want 2", rig.delivered.Load())
		}
	})

	t.Run("recovery is still announced", func(t *testing.T) {
		rig := snoozed(t)
		resolved := make(chan *ResolvedAlert, 1)
		rig.m.SetResolvedAlertCallback(func(alert *ResolvedAlert) { resolved <- alert })
		rig.poll(10)
		select {
		case alert := <-resolved:
			if rig.m.ShouldSuppressResolvedNotification(alert.Alert) {
				t.Fatal("recovery of an announced alert is suppressed as never announced")
			}
		case <-time.After(5 * time.Second):
			t.Fatal("alert did not resolve")
		}
	})

	t.Run("critical raised while snoozed is announced afterwards", func(t *testing.T) {
		rig := newSteadyAlertRig(t, ActivationActive, 0)
		rig.poll(90)
		rig.waitFor("first notification", func() bool { return rig.delivered.Load() == 1 })
		if err := rig.m.SnoozeAlert(rig.activeAlertID(), "operator", time.Now().Add(time.Hour)); err != nil {
			t.Fatal(err)
		}
		rig.poll(99)
		if level := rig.m.GetActiveAlerts()[0].Level; level != AlertLevelCritical {
			t.Fatalf("level = %s, want critical", level)
		}
		if err := rig.m.UnsnoozeAlert(rig.activeAlertID(), "operator"); err != nil {
			t.Fatal(err)
		}
		rig.m.checkEscalations()
		rig.m.checkEscalations()
		rig.drain()
		if rig.delivered.Load() != 2 {
			t.Fatalf("%d notifications after the snooze ended, want 2", rig.delivered.Load())
		}
	})
}

// Polls keep retrying a usage alert that cannot be sent yet. Those retries must
// not count as sent, or the alert is refused for up to an hour once it can be.
func TestUsageAlertIsSentAsSoonAsDeliveryIsPossible(t *testing.T) {
	setup := func(t *testing.T, state ActivationState) *steadyAlertRig {
		rig := newSteadyAlertRig(t, state, 5)
		cfg := rig.m.GetConfig()
		cfg.TimeThresholds = map[string]int{"storage": 0}
		rig.m.UpdateConfig(cfg)
		return rig
	}

	t.Run("notifications were paused", func(t *testing.T) {
		rig := setup(t, ActivationSnoozed)
		for range 20 {
			rig.poll(90)
		}
		cfg := rig.m.GetConfig()
		cfg.ActivationState = ActivationActive
		rig.m.UpdateConfig(cfg)
		rig.poll(90)
		rig.drain()
		if got := rig.delivered.Load(); got != 1 {
			t.Fatalf("notifications after resuming = %d, want 1", got)
		}
	})

	t.Run("rose to critical while notifications were paused", func(t *testing.T) {
		rig := setup(t, ActivationActive)
		rig.poll(90)
		rig.waitFor("first notification", func() bool { return rig.delivered.Load() == 1 })
		cfg := rig.m.GetConfig()
		cfg.ActivationState = ActivationSnoozed
		rig.m.UpdateConfig(cfg)
		rig.poll(99)
		rig.m.checkEscalations()
		cfg = rig.m.GetConfig()
		cfg.ActivationState = ActivationActive
		rig.m.UpdateConfig(cfg)
		rig.poll(99)
		rig.m.checkEscalations()
		rig.m.checkEscalations()
		rig.drain()
		if got := rig.delivered.Load(); got != 2 {
			t.Fatalf("notifications = %d, want the warning and the critical one", got)
		}
	})

	t.Run("eased back to warning before notifications resumed", func(t *testing.T) {
		rig := setup(t, ActivationActive)
		rig.poll(90)
		rig.waitFor("first notification", func() bool { return rig.delivered.Load() == 1 })
		cfg := rig.m.GetConfig()
		cfg.ActivationState = ActivationSnoozed
		rig.m.UpdateConfig(cfg)
		rig.poll(99)
		rig.poll(90)
		if level := rig.m.GetActiveAlerts()[0].Level; level != AlertLevelWarning {
			t.Fatalf("level = %s, want warning", level)
		}
		cfg = rig.m.GetConfig()
		cfg.ActivationState = ActivationActive
		rig.m.UpdateConfig(cfg)
		rig.m.checkEscalations()
		rig.drain()
		if got := rig.delivered.Load(); got != 1 {
			t.Fatalf("notifications = %d, want only the first warning", got)
		}
	})

	t.Run("alert was snoozed", func(t *testing.T) {
		rig := setup(t, ActivationActive)
		rig.poll(90)
		id := rig.activeAlertID()
		if err := rig.m.SnoozeAlert(id, "me", time.Now().Add(time.Hour)); err != nil {
			t.Fatal(err)
		}
		for range 20 {
			rig.ageLastNotification(6)
			rig.poll(90)
		}
		if rig.m.GetActiveAlerts()[0].LastNotified == nil {
			t.Error("snoozing forgot that the alert had been sent")
		}
		if err := rig.m.UnsnoozeAlert(id, "me"); err != nil {
			t.Fatal(err)
		}
		rig.poll(99) // now critical
		rig.drain()
		if got := rig.delivered.Load(); got != 2 {
			t.Fatalf("notifications = %d, want the first and the critical one", got)
		}
	})
}
