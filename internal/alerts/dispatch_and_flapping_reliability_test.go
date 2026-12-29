package alerts

import (
	"sync/atomic"
	"testing"
	"time"

	alertspecs "github.com/rcourtman/pulse-go-rewrite/internal/alerts/specs"
	"github.com/rcourtman/pulse-go-rewrite/internal/models"
	"github.com/rcourtman/pulse-go-rewrite/internal/unifiedresources"
)

func TestSuppressedCanonicalLifecycleAndStatefulDispatchesReturnRateLimitSlot(t *testing.T) {
	t.Parallel()

	t.Run("lifecycle alert suppressed by snooze does not leak rate-limit slot", func(t *testing.T) {
		t.Parallel()
		rig := newSteadyAlertRig(t, ActivationActive, 0)
		rig.m.mu.Lock()
		rig.m.config.FlappingEnabled = false
		rig.m.config.Schedule.MaxAlertsHour = 2
		rig.m.mu.Unlock()

		snap := func(state ConnectionState) {
			for range 3 {
				rig.m.CheckConnection(ConnectionSnapshot{
					ID:          "pve:rate-slot",
					Name:        "pve-rate-slot",
					Type:        ConnectionTypePVE,
					State:       state,
					StateReason: "poll " + string(state),
					Enabled:     true,
				})
			}
		}

		snap(ConnectionStateStale)
		rig.waitFor("initial warning", func() bool { return rig.delivered.Load() == 1 })
		id := rig.activeAlertID()

		if err := rig.m.SnoozeAlert(id, "operator", time.Now().Add(time.Hour)); err != nil {
			t.Fatal(err)
		}
		// Escalate while snoozed: dispatch is suppressed and must return its hourly slot.
		snap(ConnectionStateUnreachable)
		if got := rig.delivered.Load(); got != 1 {
			t.Fatalf("delivered while snoozed = %d, want 1", got)
		}

		rig.m.mu.RLock()
		usedWhileSnoozed := len(rig.m.alertRateLimit[id])
		rig.m.mu.RUnlock()
		if usedWhileSnoozed != 1 {
			t.Fatalf("rate-limit slots used after suppressed lifecycle escalation = %d, want 1", usedWhileSnoozed)
		}

		if err := rig.m.UnsnoozeAlert(id, "operator"); err != nil {
			t.Fatal(err)
		}
		rig.m.checkEscalations()
		rig.drain()
		if got := rig.delivered.Load(); got != 2 {
			t.Fatalf("delivered after unsnooze = %d, want 2", got)
		}
	})

	t.Run("stateful alert suppressed by acknowledgement does not leak rate-limit slot", func(t *testing.T) {
		t.Parallel()
		rig := newSteadyAlertRig(t, ActivationActive, 0)
		rig.m.mu.Lock()
		rig.m.config.FlappingEnabled = false
		rig.m.config.Schedule.MaxAlertsHour = 2
		rig.m.mu.Unlock()

		raid := func(state string) {
			rig.m.CheckHost(models.Host{
				ID: "h-rate-slot", Hostname: "nas-rate", DisplayName: "nas-rate", Status: "online", LastSeen: time.Now(),
				RAID: []models.HostRAIDArray{{
					Device: "/dev/md0", Level: "raid1", State: state,
					TotalDevices: 2, ActiveDevices: 2, WorkingDevices: 2, RebuildPercent: 30,
				}},
			})
		}

		raid("recovering")
		rig.waitFor("initial RAID warning", func() bool { return rig.delivered.Load() == 1 })
		id := rig.activeAlertID()

		if err := rig.m.AcknowledgeAlert(id, "operator"); err != nil {
			t.Fatal(err)
		}
		// Escalate to critical while acknowledged: suppressed dispatch must return its slot.
		raid("degraded")
		if got := rig.delivered.Load(); got != 1 {
			t.Fatalf("delivered while acknowledged = %d, want 1", got)
		}

		rig.m.mu.RLock()
		usedWhileAcked := len(rig.m.alertRateLimit[id])
		rig.m.mu.RUnlock()
		if usedWhileAcked != 1 {
			t.Fatalf("rate-limit slots used after suppressed stateful escalation = %d, want 1", usedWhileAcked)
		}

		if err := rig.m.UnacknowledgeAlert(id); err != nil {
			t.Fatal(err)
		}
		rig.m.checkEscalations()
		rig.drain()
		if got := rig.delivered.Load(); got != 2 {
			t.Fatalf("delivered after unacknowledge = %d, want 2", got)
		}
	})

	t.Run("suppressed initial stateful fire returns slot and MaxAlertsHour=0 preserves history", func(t *testing.T) {
		t.Parallel()
		m := newTestManager(t)
		cfg := m.GetConfig()
		cfg.Enabled = true
		cfg.ActivationState = ActivationActive
		cfg.FlappingEnabled = false
		cfg.Schedule.MaxAlertsHour = 1
		m.UpdateConfig(cfg)

		// No alert callbacks registered -> dispatchAlertLocked returns false.
		spec, err := buildCanonicalDiscreteStateSpec("res-rl", "Res RL", unifiedresources.ResourceTypeAgent, AlertLevelWarning, 1, false, "state-rl", []string{"bad"})
		if err != nil {
			t.Fatal(err)
		}
		alertID := canonicalDiscreteStateStateID("res-rl", "state-rl")
		trackingKey := canonicalTrackingKeyForSpec(spec, alertID)
		evidence := alertspecs.AlertEvidence{
			ObservedAt:    time.Now(),
			DiscreteState: &alertspecs.DiscreteStateEvidence{StateKey: "state-rl", Observed: "bad"},
		}
		if res, ok := m.evaluateCanonicalStatefulAlert(canonicalStatefulAlertParams{
			Spec: spec, Evidence: evidence, AlertID: alertID, AlertType: "state-rl",
			ResourceID: "res-rl", ResourceName: "Res RL", RateLimit: true,
		}); !ok || res.State.State != alertspecs.AlertStateFiring {
			t.Fatalf("expected firing stateful alert, got ok=%v state=%s", ok, res.State.State)
		}

		m.mu.RLock()
		slots := len(m.alertRateLimit[trackingKey])
		m.mu.RUnlock()
		if slots != 0 {
			t.Fatalf("rate-limit slots after suppressed initial stateful fire = %d, want 0", slots)
		}

		// With MaxAlertsHour disabled (0), a suppressed dispatch must not pop pre-existing entries.
		historical := time.Now().Add(-10 * time.Minute)
		m.mu.Lock()
		m.config.Schedule.MaxAlertsHour = 0
		m.alertRateLimit[trackingKey] = []time.Time{historical}
		var diag notificationPolicyDiagnostics
		m.dispatchRateLimitedWithAsyncNoLock(trackingKey, &Alert{ID: alertID, Acknowledged: true}, false, &diag)
		remaining := len(m.alertRateLimit[trackingKey])
		m.mu.Unlock()
		if remaining != 1 {
			t.Fatalf("historical rate-limit entries after MaxAlertsHour=0 suppressed dispatch = %d, want 1", remaining)
		}
	})
}

func TestStatefulAndLifecycleCriticalRiseAcrossHolds(t *testing.T) {
	t.Parallel()

	t.Run("snoozed stateful alert that rises to critical and eases back does not resend warning", func(t *testing.T) {
		t.Parallel()
		raid := func(rig *steadyAlertRig, state string) {
			rig.m.CheckHost(models.Host{
				ID: "h-snooze-rise", Hostname: "nas-snooze", DisplayName: "nas-snooze", Status: "online", LastSeen: time.Now(),
				RAID: []models.HostRAIDArray{{
					Device: "/dev/md0", Level: "raid1", State: state,
					TotalDevices: 2, ActiveDevices: 2, WorkingDevices: 2, RebuildPercent: 30,
				}},
			})
		}

		for _, tc := range []struct {
			name  string
			eases bool
			want  int32
		}{
			{name: "stays critical", eases: false, want: 2},
			{name: "eases back to warning", eases: true, want: 1},
		} {
			t.Run(tc.name, func(t *testing.T) {
				t.Parallel()
				rig := newSteadyAlertRig(t, ActivationActive, 0)
				raid(rig, "recovering")
				rig.waitFor("warning", func() bool { return rig.delivered.Load() == 1 })
				id := rig.activeAlertID()

				if err := rig.m.SnoozeAlert(id, "operator", time.Now().Add(time.Hour)); err != nil {
					t.Fatal(err)
				}
				raid(rig, "degraded")
				if active := rig.m.GetActiveAlerts(); len(active) != 1 || active[0].Level != AlertLevelCritical {
					t.Fatalf("expected critical RAID alert, got %+v", active)
				}
				if tc.eases {
					raid(rig, "recovering")
					if active := rig.m.GetActiveAlerts(); len(active) != 1 || active[0].Level != AlertLevelWarning {
						t.Fatalf("expected eased warning RAID alert, got %+v", active)
					}
				}
				if err := rig.m.UnsnoozeAlert(id, "operator"); err != nil {
					t.Fatal(err)
				}
				rig.m.checkEscalations()
				rig.m.checkEscalations()
				rig.drain()
				if got := rig.delivered.Load(); got != tc.want {
					t.Fatalf("delivered after unsnooze = %d, want %d", got, tc.want)
				}
			})
		}
	})

	t.Run("stateful alert rising to critical while delivery paused is announced on resume unless eased", func(t *testing.T) {
		t.Parallel()
		raid := func(rig *steadyAlertRig, state string) {
			rig.m.CheckHost(models.Host{
				ID: "h-pause-rise", Hostname: "nas-pause", DisplayName: "nas-pause", Status: "online", LastSeen: time.Now(),
				RAID: []models.HostRAIDArray{{
					Device: "/dev/md0", Level: "raid1", State: state,
					TotalDevices: 2, ActiveDevices: 2, WorkingDevices: 2, RebuildPercent: 30,
				}},
			})
		}

		for _, tc := range []struct {
			name  string
			eases bool
			want  int32
		}{
			{name: "stays critical", eases: false, want: 2},
			{name: "eases back to warning", eases: true, want: 1},
		} {
			t.Run(tc.name, func(t *testing.T) {
				t.Parallel()
				rig := newSteadyAlertRig(t, ActivationActive, 0)
				raid(rig, "recovering")
				rig.waitFor("warning", func() bool { return rig.delivered.Load() == 1 })

				cfg := rig.m.GetConfig()
				cfg.ActivationState = ActivationSnoozed
				rig.m.UpdateConfig(cfg)

				raid(rig, "degraded")
				if tc.eases {
					raid(rig, "recovering")
				}

				cfg = rig.m.GetConfig()
				cfg.ActivationState = ActivationActive
				rig.m.UpdateConfig(cfg)

				rig.m.checkEscalations()
				rig.m.checkEscalations()
				rig.drain()
				if got := rig.delivered.Load(); got != tc.want {
					t.Fatalf("delivered after resuming = %d, want %d", got, tc.want)
				}
			})
		}
	})

	t.Run("snoozed lifecycle alert that rises to critical and eases back does not resend warning", func(t *testing.T) {
		t.Parallel()
		observe := func(rig *steadyAlertRig, state ConnectionState) {
			for range 3 {
				rig.m.CheckConnection(ConnectionSnapshot{
					ID:          "pve:snooze-rise",
					Name:        "pve-snooze",
					Type:        ConnectionTypePVE,
					State:       state,
					StateReason: "poll " + string(state),
					Enabled:     true,
				})
			}
		}

		for _, tc := range []struct {
			name  string
			eases bool
			want  int32
		}{
			{name: "stays critical", eases: false, want: 2},
			{name: "eases back to warning", eases: true, want: 1},
		} {
			t.Run(tc.name, func(t *testing.T) {
				t.Parallel()
				rig := newSteadyAlertRig(t, ActivationActive, 0)
				observe(rig, ConnectionStateStale)
				rig.waitFor("warning", func() bool { return rig.delivered.Load() == 1 })
				id := rig.activeAlertID()

				if err := rig.m.SnoozeAlert(id, "operator", time.Now().Add(time.Hour)); err != nil {
					t.Fatal(err)
				}
				observe(rig, ConnectionStateUnreachable)
				if tc.eases {
					observe(rig, ConnectionStateStale)
				}
				if err := rig.m.UnsnoozeAlert(id, "operator"); err != nil {
					t.Fatal(err)
				}
				rig.m.checkEscalations()
				rig.m.checkEscalations()
				rig.drain()
				if got := rig.delivered.Load(); got != tc.want {
					t.Fatalf("delivered after unsnooze = %d, want %d", got, tc.want)
				}
			})
		}
	})
}

func TestClearAlertResetsFlappingEpisodeState(t *testing.T) {
	t.Parallel()

	rig := newSteadyAlertRig(t, ActivationActive, 0)
	rig.m.mu.Lock()
	rig.m.config.FlappingEnabled = true
	rig.m.config.FlappingThreshold = 3
	rig.m.config.FlappingWindowSeconds = 300
	rig.m.config.FlappingCooldownMinutes = 10
	rig.m.config.Schedule.MaxAlertsHour = 0
	rig.m.mu.Unlock()

	var flappingCallbacks atomic.Int32
	rig.m.SetFlappingDetectedCallback(func(*Alert, string) {
		flappingCallbacks.Add(1)
	})

	// Trigger 3 firings to enter flapping suppression.
	for range 2 {
		rig.goesOffline()
		rig.comesBack()
	}
	rig.goesOffline()
	rig.waitFor("two notifications before flapping", func() bool { return rig.delivered.Load() == 2 })
	rig.waitFor("first flapping callback", func() bool { return flappingCallbacks.Load() == 1 })

	id := rig.activeAlertID()
	if !rig.m.ClearAlert(id) {
		t.Fatalf("ClearAlert(%q) = false, want true", id)
	}

	rig.m.mu.RLock()
	hasActive := rig.m.flappingActive[id]
	hasHistory := len(rig.m.flappingHistory[id])
	_, hasUntil := rig.m.suppressedUntil[id]
	rig.m.mu.RUnlock()
	if hasActive || hasHistory != 0 || hasUntil {
		t.Fatalf("ClearAlert left flapping state behind: active=%v history=%d until=%v", hasActive, hasHistory, hasUntil)
	}

	// Next outage must NOT be silently suppressed by a latched flappingActive flag.
	rig.goesOffline()
	rig.waitFor("first notification after manual clear", func() bool { return rig.delivered.Load() == 3 })

	// Flapping again after clear must arm a fresh cooldown and fire onFlappingDetected again.
	rig.comesBack()
	rig.goesOffline()
	rig.waitFor("second notification after manual clear", func() bool { return rig.delivered.Load() == 4 })
	rig.comesBack()
	rig.goesOffline()
	rig.waitFor("second flapping callback", func() bool { return flappingCallbacks.Load() == 2 })

	rig.m.mu.RLock()
	rearmedUntil := rig.m.suppressedUntil[id]
	rearmedActive := rig.m.flappingActive[id]
	rig.m.mu.RUnlock()
	if !rearmedActive || rearmedUntil.IsZero() {
		t.Fatalf("expected rearmed flapping episode after clear, got active=%v until=%v", rearmedActive, rearmedUntil)
	}
}
