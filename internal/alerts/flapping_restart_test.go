package alerts

import (
	"bytes"
	"encoding/json"
	"testing"
	"time"
)

func TestFlappingPauseSurvivesRestart(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		name    string
		options []ManagerOption
	}{
		{"recovery mirror", nil},
		{"durable store", []ManagerOption{WithDurableAlertStore()}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			dir := t.TempDir()
			start := func() *steadyAlertRig {
				m := NewManagerWithDataDir(dir, tc.options...)
				return steadyAlertRigForManager(t, m, ActivationActive, 0)
			}
			before := start()
			for range 4 {
				before.poll(90)
				before.poll(50)
			}
			before.poll(90)
			pause := before.diagnosis()
			if pause.Reason != AlertDeliveryReasonFlapping || pause.SuppressedUntil == nil {
				t.Fatalf("missing pause before restart: %+v", pause)
			}
			if err := before.m.SaveActiveAlerts(); err != nil {
				t.Fatal(err)
			}
			before.drain()

			after := start()
			after.m.sendHeldNotifications()
			after.poll(94)
			after.poll(98)
			after.m.sendHeldNotifications()
			current := after.diagnosis()
			if current.Reason != AlertDeliveryReasonFlapping || !current.FlappingActive ||
				current.SuppressedUntil == nil || !current.SuppressedUntil.Equal(*pause.SuppressedUntil) ||
				current.LastNotified != nil || current.RecentAlertsInHour != 0 {
				t.Fatalf("restart changed the original pause ending at %s: %+v", pause.SuppressedUntil, current)
			}
			public, err := json.Marshal(after.m.GetActiveAlerts())
			if err != nil || bytes.Contains(public, []byte("flappingUntil")) {
				t.Fatalf("active response exposed the private checkpoint: %s (%v)", public, err)
			}
			after.m.mu.Lock()
			after.m.suppressedUntil[current.TrackingKey] = time.Now().Add(-time.Second)
			after.m.mu.Unlock()
			after.m.sendHeldNotifications()
			after.m.sendHeldNotifications()
			after.drain()
			if after.delivered.Load() != 1 || after.flapping.Load() != 0 {
				t.Fatalf("got %d deliveries and %d new pauses, want one and none", after.delivered.Load(), after.flapping.Load())
			}
		})
	}
}

func TestFlappingPauseFollowsTheAuthoritativeFiring(t *testing.T) {
	t.Parallel()
	rig := newSteadyAlertRig(t, ActivationActive, 0)
	rig.poll(90)
	rig.waitFor("initial notification", func() bool { return rig.delivered.Load() == 1 })
	alert := rig.m.snapshotActiveAlerts()[0]
	alert.LastNotified = nil
	alert.NotificationHeld = true
	restore := func(until time.Time) {
		t.Helper()
		saved := alert.Clone()
		saved.FlappingUntil = until
		if err := rig.m.restoreActiveAlertSnapshots([]*Alert{saved}, "test checkpoint", true); err != nil {
			t.Fatal(err)
		}
	}
	for _, deadline := range []time.Time{{}, time.Now().Add(-time.Minute)} {
		restore(time.Now().Add(time.Minute))
		if !rig.diagnosis().FlappingActive {
			t.Fatal("missing pause from first checkpoint")
		}
		restore(deadline)
		if got := rig.diagnosis(); got.FlappingActive || got.SuppressedUntil != nil {
			t.Fatalf("a superseded pause survived the authoritative checkpoint: %+v", got)
		}
	}
	restore(time.Now().Add(time.Minute))
	rig.poll(94)
	config := rig.m.GetConfig()
	config.FlappingEnabled = false
	rig.m.UpdateConfig(config)
	rig.m.sendHeldNotifications()
	rig.drain()
	if got := rig.delivered.Load(); got != 2 {
		t.Errorf("switching off flapping must release the held alert, got %d total deliveries", got)
	}
}
