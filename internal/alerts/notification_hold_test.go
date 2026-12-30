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
		if got := rig.m.HoldNotification(&queued, false).Held; got != want {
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
	until := time.Now().Add(time.Hour)
	for _, end := range []time.Time{until, until.Add(time.Minute)} {
		must(rig.m.SnoozeAlert(queued.ID, "operator", end))
		assertHeld("snoozed", true)
		if got := rig.m.HoldNotification(&queued, false).CheckBy; !got.Equal(end) {
			t.Errorf("snooze deadline = %v, want %v", got, end)
		}
	}
	must(rig.m.UnsnoozeAlert(queued.ID, "operator"))
	assertHeld("resumed", false)
	older := queued
	older.StartTime = older.StartTime.Add(-time.Hour)
	must(rig.m.AcknowledgeAlert(queued.ID, "operator"))
	if rig.m.HoldNotification(&older, false).Held {
		t.Fatal("acknowledging this occurrence held a message about an earlier one")
	}
}

func TestQueuedFiringWakesWhenThePauseChanges(t *testing.T) {
	rig := newSteadyAlertRig(t, ActivationActive, 0)
	rig.poll(90)
	queued := rig.m.GetActiveAlerts()[0]
	must := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	watch := func(until time.Time) <-chan struct{} {
		t.Helper()
		wait := rig.m.HoldNotification(&queued, false)
		if !wait.Held || wait.Changed == nil || !wait.CheckBy.Equal(until) {
			t.Fatalf("missing pause signal or wrong deadline: %+v", wait)
		}
		if second := rig.m.HoldNotification(&queued, false); second.Changed != wait.Changed {
			t.Fatal("destinations for one alert did not share a pause")
		}
		return wait.Changed
	}
	check := func(action string, ch <-chan struct{}, want bool) {
		t.Helper()
		var changed bool
		select {
		case <-ch:
			changed = true
		default:
		}
		if changed != want {
			t.Fatalf("%s: signalled = %v, want %v", action, changed, want)
		}
	}
	until := time.Now().Add(time.Hour)
	must(rig.m.SnoozeAlert(queued.ID, "operator", until))
	first := watch(until)
	rig.poll(90)
	check("unchanged reading", first, false)
	end := until.Add(-30 * time.Minute)
	must(rig.m.SnoozeAlert(queued.ID, "operator", end))
	check("shorter snooze", first, true)
	second := watch(end)
	must(rig.m.SnoozeAlert(queued.ID, "operator", until))
	check("extension", second, true)
	last := watch(until)
	must(rig.m.UnsnoozeAlert(queued.ID, "operator"))
	check("resume", last, true)
	if rig.m.HoldNotification(&queued, false).Held {
		t.Fatal("the resumed occurrence is still waiting")
	}

	must(rig.m.AcknowledgeAlert(queued.ID, "operator"))
	ack := watch(time.Time{})
	rig.poll(90)
	check("still acknowledged", ack, false)
	must(rig.m.UnacknowledgeAlert(queued.ID))
	check("acknowledgement removed", ack, true)
}

// A restored alert can get its first reading on a different node.
// Delivery still waits under the original ID.
func TestQuietHoursMoveConfirmsTheRestoredGuest(t *testing.T) {
	dir := t.TempDir()
	start := func() *Manager {
		m := NewManagerWithDataDir(dir)
		cfg := m.GetConfig()
		cfg.Enabled, cfg.ActivationState = true, ActivationActive
		m.UpdateConfig(cfg)
		return m
	}
	stopped := func(m *Manager, node string) Alert {
		t.Helper()
		for range 3 {
			m.CheckGuest(models.VM{ID: "home:" + node + ":101", VMID: 101, Name: "nas", Node: node, Instance: "home", Type: "qemu", Status: "stopped"}, "home")
		}
		open := m.GetActiveAlerts()
		if len(open) != 1 {
			t.Fatalf("%d open alerts on %s, want 1", len(open), node)
		}
		return open[0]
	}

	first := start()
	before := stopped(first, "pve1")
	queued := before.ForDelivery()
	markQuietHoursNotificationReplay(queued, "critical-only", time.Now().Add(-time.Minute))
	first.Stop()

	second := start()
	defer second.Stop()
	wait := second.HoldNotification(queued, false)
	if !wait.Held || wait.Changed == nil {
		t.Fatal("the restored firing did not wait for a reading")
	}
	moved := stopped(second, "pve2")
	if moved.ID == queued.ID || !moved.StartTime.Equal(queued.StartTime) {
		t.Fatal("the same alert must follow the guest")
	}
	select {
	case <-wait.Changed:
	default:
		t.Fatal("a reading on the new node did not wake the original delivery")
	}
	if second.HoldNotification(queued, false).Held {
		t.Fatal("the moved alert is still waiting")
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
	if m.HoldNotification(queued, false).Held {
		t.Fatal("held an open alert")
	}
	if err := m.AcknowledgeAlert(moved.ID, "operator"); err != nil {
		t.Fatal(err)
	}
	if !m.HoldNotification(queued, false).Held {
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
			began := time.Now()
			var elapsed atomic.Int64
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
			rig.m.mu.Lock()
			rig.m.now = func() time.Time { return began.Add(time.Duration(elapsed.Load())) }
			rig.m.mu.Unlock()
			assertHeld := func(when string, want bool, checkBy time.Time) {
				t.Helper()
				got := rig.m.HoldNotification(resolved, true)
				if got.Held != want {
					t.Fatalf("%s: held = %v, want %v", when, got.Held, want)
				}
				if !got.CheckBy.Equal(checkBy) {
					t.Errorf("%s: maintenance deadline = %v, want %v", when, got.CheckBy, checkBy)
				}
			}
			// The queue also checks while the window is still active.
			// None of that time counts as evidence of recovery.
			windowEnd := began.Add(20 * time.Minute)
			assertHeld("during the window", true, windowEnd)
			elapsed.Add(int64(45 * time.Second))
			ended.Store(true)
			deadline := began.Add(45*time.Second + maintenanceRecoverySettle)
			assertHeld("right after the window", true, deadline)
			tc.after(rig)
			elapsed.Add(int64(maintenanceRecoverySettle - time.Second))
			if tc.held {
				deadline = time.Time{}
			}
			assertHeld("one second before the full check period", true, deadline)
			if !tc.held {
				// A new window invalidates the first confirmation period.
				ended.Store(false)
				assertHeld("during a second window", true, windowEnd)
				elapsed.Store(int64(windowEnd.Sub(began)))
				ended.Store(true)
				assertHeld("after the second window", true, windowEnd.Add(maintenanceRecoverySettle))
				elapsed.Add(int64(maintenanceRecoverySettle - time.Second))
				assertHeld("before the new deadline", true, windowEnd.Add(maintenanceRecoverySettle))
			}
			elapsed.Add(int64(time.Second))
			assertHeld("after the full check period", tc.held, time.Time{})
			assertHeld("for a second destination", tc.held, time.Time{})
		})
	}
}

// Pulse was off when quiet hours ended. The problem may have ended meanwhile, so
// the message waits until its alert was checked again, but not for ever.
func TestQuietHoursFiringWaitsForItsAlertAfterARestart(t *testing.T) {
	storage := func(usage float64) models.Storage {
		return models.Storage{ID: "local", Name: "local", Node: "pve1", Instance: "home", Status: "available",
			Total: 1000, Used: int64(usage * 10), Free: int64(1000 - usage*10), Usage: usage}
	}
	start := func(t *testing.T, dataDir string) *Manager {
		m := NewManagerWithDataDir(dataDir)
		t.Cleanup(m.Stop)
		cfg := m.GetConfig()
		cfg.Enabled, cfg.ActivationState = true, ActivationActive
		cfg.TimeThresholds = map[string]int{"storage": 0}
		m.UpdateConfig(cfg)
		return m
	}
	for name, tc := range map[string]struct {
		quiet bool
		after func(*Manager)
		held  bool
	}{
		"not checked yet":           {true, func(*Manager) {}, true},
		"still full":                {true, func(m *Manager) { m.CheckStorage(storage(90)) }, false},
		"not a quiet hours message": {false, func(*Manager) {}, false},
		"nothing checks it": {true, func(m *Manager) {
			m.mu.Lock()
			m.now = func() time.Time { return time.Now().Add(quietFiringRestoreGrace) }
			m.mu.Unlock()
		}, false},
	} {
		t.Run(name, func(t *testing.T) {
			dataDir := t.TempDir()
			first := start(t, dataDir)
			first.CheckStorage(storage(90))
			open := first.GetActiveAlerts()
			if len(open) != 1 {
				t.Fatalf("%d open alerts, want 1", len(open))
			}
			queued := open[0].ForDelivery()
			if tc.quiet {
				markQuietHoursNotificationReplay(queued, "critical-only", time.Now().Add(-time.Minute))
			}
			if first.HoldNotification(queued, false).Held {
				t.Fatal("held without a restart")
			}
			first.Stop()

			second := start(t, dataDir)
			wait := second.HoldNotification(queued, false)
			if tc.quiet {
				if !wait.Held || wait.Changed == nil || !wait.CheckBy.Equal(second.unifiedIncidentTrackingSince.Add(quietFiringRestoreGrace)) {
					t.Fatalf("missing startup deadline: %+v", wait)
				}
				if other := second.HoldNotification(queued, false); other.Changed != wait.Changed {
					t.Fatal("destinations for the same alert must share one reading")
				}
			} else if wait.Held || wait.Changed != nil {
				t.Fatal("ordinary firing waited for a startup reading")
			}
			tc.after(second)
			select {
			case <-wait.Changed:
				if name != "still full" {
					t.Fatal("unexpected confirmation without a reading")
				}
			default:
				if name == "still full" {
					t.Fatal("the first fresh breach did not wake the pending notification")
				}
			}
			if got := second.HoldNotification(queued, false).Held; got != tc.held {
				t.Fatalf("held = %v, want %v", got, tc.held)
			}
		})
	}
}

// A live Docker host can report before it has a result from the image
// registry. That report keeps the alert open, but cannot confirm a firing
// that was waiting for quiet hours when Pulse stopped.
func TestQuietHoursDockerUpdateNeedsAComparisonAfterRestart(t *testing.T) {
	for name, durable := range map[string]bool{"mirror": false, "durable": true} {
		t.Run(name, func(t *testing.T) {
			dir := t.TempDir()
			first := newCleanupRetentionManager(t, dir, durable)
			pending := &models.DockerContainerUpdateStatus{
				UpdateAvailable: true, CurrentDigest: "sha256:old", LatestDigest: "sha256:new",
				LastChecked: time.Now(),
			}
			host := models.DockerHost{ID: "host", AgentID: "agent", Hostname: "host", Containers: []models.DockerContainer{
				{ID: "web", Name: "web", Image: "web:1", State: "running", UpdateStatus: pending},
			}}
			resource := DockerContainerResourceID(host.ID, "web", "")
			age := time.Now().Add(-48 * time.Hour)
			first.mu.Lock()
			first.dockerUpdateFirstSeen[resource] = age
			first.mu.Unlock()
			first.CheckDockerHost(host)
			open := first.GetActiveAlerts()
			if len(open) != 1 || !open[0].StartTime.Equal(age) {
				t.Fatalf("missing pending update: %+v", open)
			}
			queued := open[0].ForDelivery()
			markQuietHoursNotificationReplay(queued, "critical-only", time.Now().Add(-time.Minute))
			first.Stop()

			second := newCleanupRetentionManager(t, dir, durable)
			if !second.HoldNotification(queued, false).Held {
				t.Fatal("restored update was not held")
			}
			for _, status := range []*models.DockerContainerUpdateStatus{
				nil, {UpdateAvailable: true, Error: "registry unavailable"}, {UpdateAvailable: false},
			} {
				host.Containers[0].UpdateStatus = status
				second.CheckDockerHost(host)
				second.cleanupStaleMaps()
				second.Cleanup(24 * time.Hour)
				got := second.GetActiveAlerts()
				if len(got) != 1 || got[0].ID != queued.ID || !got[0].StartTime.Equal(age) {
					t.Fatalf("unknown check lost the pending update: %+v", got)
				}
				if !second.HoldNotification(queued, false).Held || !got[0].LastSeen.Equal(open[0].LastSeen) {
					t.Errorf("inconclusive update check confirmed a waiting notification: %+v", status)
				}
			}
			host.Containers[0].UpdateStatus = pending
			second.CheckDockerHost(host)
			if len(second.GetActiveAlerts()) != 1 || second.HoldNotification(queued, false).Held {
				t.Fatal("a confirmed update did not release the waiting notification")
			}
		})
	}
}
