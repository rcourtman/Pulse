package alerts

import (
	"sync"
	"testing"
	"time"

	"github.com/rcourtman/pulse-go-rewrite/internal/alerts/reducer"
	alertspecs "github.com/rcourtman/pulse-go-rewrite/internal/alerts/specs"
	"github.com/rcourtman/pulse-go-rewrite/internal/unifiedresources"
	"github.com/rcourtman/pulse-go-rewrite/pkg/proxmox"
)

func TestStatefulReopenRespectsReducerAckExpiryAndStartTime(t *testing.T) {
	t.Parallel()

	t.Run("expired acknowledgement is not resurrected by wall-clock ackState", func(t *testing.T) {
		t.Parallel()
		m := newTestManager(t)
		cfg := m.GetConfig()
		cfg.Enabled = true
		cfg.ActivationState = ActivationActive
		cfg.FlappingEnabled = false
		m.UpdateConfig(cfg)

		var (
			mu         sync.Mutex
			dispatched []*Alert
		)
		m.SetAlertCallback(func(alert *Alert) {
			mu.Lock()
			dispatched = append(dispatched, alert.Clone())
			mu.Unlock()
		})

		spec, err := buildCanonicalSeverityThresholdSpec(
			"web-image-update",
			"web",
			"web",
			unifiedresources.ResourceTypeAppContainer,
			"image-update-hours",
			24,
			0,
			false,
		)
		if err != nil {
			t.Fatal(err)
		}

		base := time.Now().UTC().Truncate(time.Second)
		originalStart := base.Add(-48 * time.Hour)
		observe := func(at, start time.Time, hours float64) {
			t.Helper()
			_, ok := m.evaluateCanonicalStatefulAlert(canonicalStatefulAlertParams{
				Spec: spec,
				Evidence: alertspecs.AlertEvidence{
					ObservedAt: at,
					SeverityThreshold: &alertspecs.SeverityThresholdEvidence{
						Metric:    "image-update-hours",
						Direction: alertspecs.ThresholdDirectionAbove,
						Observed:  hours,
					},
				},
				AlertID:           "docker-container-update-web",
				AlertType:         "docker-container-update",
				ResourceID:        "web",
				ResourceName:      "web",
				Message:           "Image update available",
				StartTimeOverride: start,
				AddToHistory:      true,
				DispatchAsync:     false,
			})
			if !ok {
				t.Fatal("expected stateful evaluation")
			}
		}

		// 1. Open and acknowledge the occurrence.
		observe(base, originalStart, 26)
		active := testRequireActiveAlert(t, m, "docker-container-update-web")
		if err := m.AcknowledgeAlert(active.ID, "operator"); err != nil {
			t.Fatalf("AcknowledgeAlert: %v", err)
		}

		// 2. Resolve it; wall-clock ackState stays within recentlyResolvedRetention.
		observe(base.Add(time.Minute), originalStart, 0)
		if testHasActiveAlert(t, m, "docker-container-update-web") {
			t.Fatal("expected stateful alert to resolve")
		}

		// 3. Reopen the same occurrence past reducer.AckRetention on ObservedAt.
		// Reducer expires the ack; evaluateCanonicalStatefulAlert must not let
		// preserveAlertState resurrect the wall-clock ackState record.
		observe(base.Add(time.Minute+reducer.AckRetention+time.Minute), originalStart, 27)
		reopened := testRequireActiveAlert(t, m, "docker-container-update-web")
		if !reopened.StartTime.Equal(originalStart) {
			t.Fatalf("StartTime = %v, want %v", reopened.StartTime, originalStart)
		}
		if reopened.Acknowledged || reopened.AckUser != "" || reopened.AckTime != nil {
			t.Fatalf("expired acknowledgement was resurrected on reopened stateful alert: ack=%v user=%q time=%v",
				reopened.Acknowledged, reopened.AckUser, reopened.AckTime)
		}

		mu.Lock()
		gotDispatches := len(dispatched)
		mu.Unlock()
		if gotDispatches != 2 {
			t.Fatalf("dispatches = %d, want 2 (initial fire + unacknowledged reopen)", gotDispatches)
		}
	})

	t.Run("fresh occurrence past refire retention keeps reducer start instead of history start", func(t *testing.T) {
		t.Parallel()
		m := newTestManager(t)
		cfg := m.GetConfig()
		cfg.Enabled = true
		cfg.ActivationState = ActivationActive
		cfg.FlappingEnabled = false
		m.UpdateConfig(cfg)

		spec, err := buildCanonicalSeverityThresholdSpec(
			"web2-image-update",
			"web2",
			"web2",
			unifiedresources.ResourceTypeAppContainer,
			"image-update-hours",
			24,
			0,
			false,
		)
		if err != nil {
			t.Fatal(err)
		}

		base := time.Now().UTC().Truncate(time.Second)
		firstStart := base.Add(-48 * time.Hour)
		freshStart := base.Add(-12 * time.Hour)
		observe := func(at, start time.Time, hours float64) {
			t.Helper()
			_, ok := m.evaluateCanonicalStatefulAlert(canonicalStatefulAlertParams{
				Spec: spec,
				Evidence: alertspecs.AlertEvidence{
					ObservedAt: at,
					SeverityThreshold: &alertspecs.SeverityThresholdEvidence{
						Metric:    "image-update-hours",
						Direction: alertspecs.ThresholdDirectionAbove,
						Observed:  hours,
					},
				},
				AlertID:           "docker-container-update-web2",
				AlertType:         "docker-container-update",
				ResourceID:        "web2",
				ResourceName:      "web2",
				Message:           "Image update available",
				StartTimeOverride: start,
				AddToHistory:      true,
				DispatchAsync:     false,
			})
			if !ok {
				t.Fatal("expected stateful evaluation")
			}
		}

		observe(base, firstStart, 26)
		observe(base.Add(time.Minute), firstStart, 0)
		// Past reducer.RefireRetention on ObservedAt with a different start, even
		// though wall-clock historyManager.ResolvedAt is still within 5 minutes.
		observe(base.Add(time.Minute+reducer.RefireRetention+time.Minute), freshStart, 26)
		active := testRequireActiveAlert(t, m, "docker-container-update-web2")
		if !active.StartTime.Equal(freshStart) {
			t.Fatalf("fresh stateful occurrence StartTime = %v, want %v (must not inherit stale history StartTime %v)",
				active.StartTime, freshStart, firstStart)
		}
	})
}

func TestMetricAlertRefireClearsStaleRecentlyResolved(t *testing.T) {
	t.Parallel()
	m := newTestManager(t)
	cfg := m.GetConfig()
	cfg.Enabled = true
	cfg.ActivationState = ActivationActive
	cfg.FlappingEnabled = false
	m.UpdateConfig(cfg)
	disableTestTimeThresholds(m)

	const guestID = "pve1:node1:101"
	threshold := &HysteresisThreshold{Trigger: 80, Clear: 75}
	alertID := canonicalMetricStateID(guestID, "cpu")

	// 1. Fire above trigger.
	m.checkMetric(guestID, "app-vm", "node1", "pve1", "vm", "cpu", 90, threshold, nil)
	first := testRequireActiveAlert(t, m, alertID).Clone()

	// 2. Recover below clear -> moves into recentlyResolved.
	m.checkMetric(guestID, "app-vm", "node1", "pve1", "vm", "cpu", 50, threshold, nil)
	if testHasActiveAlert(t, m, alertID) {
		t.Fatal("expected CPU metric alert to resolve")
	}
	if got := len(m.GetRecentlyResolved()); got != 1 {
		t.Fatalf("recently resolved after recovery = %d, want 1", got)
	}

	// 3. Re-fire within retention -> hidden from GetRecentlyResolved while active,
	// yet GetResolvedAlert still retains the prior resolved occurrence for delayed
	// ID-only recovery consumers.
	m.checkMetric(guestID, "app-vm", "node1", "pve1", "vm", "cpu", 92, threshold, nil)
	if !testHasActiveAlert(t, m, alertID) {
		t.Fatal("expected CPU metric alert to re-activate")
	}
	if resolved := m.GetRecentlyResolved(); len(resolved) != 0 {
		t.Fatalf("metric alert remained in GetRecentlyResolved while active: %+v", resolved)
	}
	prior := m.GetResolvedAlert(alertID)
	if prior == nil || prior.Alert == nil || !prior.Alert.StartTime.Equal(first.StartTime) {
		t.Fatalf("GetResolvedAlert(%s) = %+v, want prior occurrence starting %v", alertID, prior, first.StartTime)
	}
}

func TestCanonicalLifecycleAndStatefulSaveActiveAlertsAcrossRestart(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()

	connSpec, err := buildCanonicalConnectivitySpec(
		"node-restart-1",
		"node-restart-1",
		unifiedresources.ResourceType("node"),
		AlertLevelCritical,
		1,
		false,
	)
	if err != nil {
		t.Fatal(err)
	}
	connAlertID := canonicalConnectivityStateID("node-restart-1")
	disk := proxmox.Disk{
		DevPath: "/dev/sda",
		Model:   "Crucial MX500",
		Serial:  "serial-restart-1",
		Type:    "ssd",
		Health:  "FAILED",
		Wearout: 50,
	}
	diskCanonicalID := buildCanonicalStateID(
		proxmoxDiskCanonicalResourceID("pve1", "node1", disk.DevPath),
		proxmoxDiskCanonicalResourceID("pve1", "node1", disk.DevPath)+"-health",
	)

	// Phase 1: activate both a lifecycle alert and a stateful alert while
	// notifications are pending activation (so dispatchAlertLocked does NOT save).
	m1 := NewManagerWithDataDir(dir)
	cfg := m1.GetConfig()
	cfg.Enabled = true
	cfg.ActivationState = ActivationPending
	m1.UpdateConfig(cfg)

	_, ok := m1.evaluateCanonicalLifecycleAlert(canonicalLifecycleAlertParams{
		Spec: connSpec,
		Evidence: alertspecs.AlertEvidence{
			ObservedAt:   time.Now(),
			Connectivity: &alertspecs.ConnectivityEvidence{Signal: "status", Connected: false},
		},
		AlertID:      connAlertID,
		AlertType:    "offline",
		ResourceID:   "node-restart-1",
		ResourceName: "node-restart-1",
		Node:         "node-restart-1",
		Instance:     "pve1",
		Message:      "Node is offline",
	})
	if !ok {
		t.Fatal("expected lifecycle alert activation")
	}
	m1.CheckDiskHealth("pve1", "node1", disk)
	if !testHasActiveAlert(t, m1, connAlertID) || !testHasActiveAlert(t, m1, diskCanonicalID) {
		t.Fatalf("expected both lifecycle and stateful alerts active before restart: %+v", m1.GetActiveAlerts())
	}
	m1.Stop() // Drains async save queue without calling SaveActiveAlerts explicitly.

	// Phase 2: restart and verify both alerts were checkpointed on activation.
	m2 := NewManagerWithDataDir(dir)
	cfg2 := m2.GetConfig()
	cfg2.Enabled = true
	cfg2.ActivationState = ActivationPending
	m2.UpdateConfig(cfg2)
	if !testHasActiveAlert(t, m2, connAlertID) {
		m2.Stop()
		t.Fatal("lifecycle alert lost across restart when notifications were not dispatched")
	}
	if !testHasActiveAlert(t, m2, diskCanonicalID) {
		m2.Stop()
		t.Fatal("stateful alert lost across restart when notifications were not dispatched")
	}

	// Recover both alerts and restart again to verify recovery checkpoints clear
	// active-alerts.json so resolved alerts never resurrect.
	_, ok = m2.evaluateCanonicalLifecycleAlert(canonicalLifecycleAlertParams{
		Spec: connSpec,
		Evidence: alertspecs.AlertEvidence{
			ObservedAt:   time.Now(),
			Connectivity: &alertspecs.ConnectivityEvidence{Signal: "status", Connected: true},
		},
		AlertID:      connAlertID,
		AlertType:    "offline",
		ResourceID:   "node-restart-1",
		ResourceName: "node-restart-1",
		Node:         "node-restart-1",
		Instance:     "pve1",
		Message:      "Node is online",
	})
	if !ok {
		m2.Stop()
		t.Fatal("expected lifecycle alert recovery")
	}
	disk.Health = "PASSED"
	m2.CheckDiskHealth("pve1", "node1", disk)
	if testHasActiveAlert(t, m2, connAlertID) || testHasActiveAlert(t, m2, diskCanonicalID) {
		m2.Stop()
		t.Fatalf("expected both alerts cleared after recovery: %+v", m2.GetActiveAlerts())
	}
	m2.Stop()

	// Phase 3: neither recovered alert may resurrect on restart.
	m3 := NewManagerWithDataDir(dir)
	defer m3.Stop()
	if testHasActiveAlert(t, m3, connAlertID) || testHasActiveAlert(t, m3, diskCanonicalID) {
		t.Fatalf("recovered alerts resurrected across restart: %+v", m3.GetActiveAlerts())
	}
}

func TestExternalProbeNilClockDoesNotPanic(t *testing.T) {
	t.Parallel()
	m := newTestManager(t)
	m.now = nil

	m.SyncExternalProbes([]ExternalProbeSnapshot{{
		AgentID:        "probe-agent-1",
		Name:           "probe-1",
		State:          ExternalProbeStateUnavailable,
		TargetIDs:      []string{"t1"},
		StaleTargetIDs: []string{"t1"},
	}})

	alertID := canonicalDiscreteStateStateID(hostResourceID("probe-agent-1"), externalProbeUnavailableStateKey)
	if !testHasActiveAlert(t, m, alertID) {
		t.Fatalf("expected external probe alert %s to activate with nil m.now", alertID)
	}
}

func TestEscalationCriticalRepeatNormalizesLevelAndClearActiveResetsMaintenanceRecoveries(t *testing.T) {
	t.Parallel()

	t.Run("uppercase critical level still repeats and passes PrepareEscalationNotification", func(t *testing.T) {
		t.Parallel()
		m := newTestManager(t)
		now := time.Now().UTC().Truncate(time.Second)
		m.now = func() time.Time { return now }

		cfg := m.GetConfig()
		cfg.Enabled = true
		cfg.ActivationState = ActivationActive
		cfg.Schedule.Escalation = EscalationConfig{
			Enabled:        true,
			RepeatCritical: true,
			RepeatEvery:    5,
			Levels: []EscalationLevel{{
				After:  5,
				Notify: "webhook",
			}},
		}
		m.UpdateConfig(cfg)

		var (
			mu             sync.Mutex
			repeats        int
			repeatSnapshot *Alert
		)
		m.SetEscalateCallback(func(alert *Alert, _ int) {
			mu.Lock()
			if alert.Reminder {
				repeats++
				repeatSnapshot = alert.Clone()
			}
			mu.Unlock()
		})

		alert := &Alert{
			ID:              "upper-crit",
			Level:           AlertLevel("CRITICAL"),
			ResourceID:      "node-upper",
			CanonicalSpecID: "connectivity",
			StartTime:       now.Add(-20 * time.Minute),
			LastSeen:        now,
			LastEscalation:  1,
			EscalationTimes: []time.Time{now.Add(-10 * time.Minute)},
		}
		m.mu.Lock()
		m.setActiveAlertNoLock(alert.ID, alert)
		m.mu.Unlock()

		m.checkEscalations()
		waitForEscalationCallbacks(t, &mu, &repeats, 1)

		mu.Lock()
		snapshot := repeatSnapshot
		mu.Unlock()
		if snapshot == nil {
			t.Fatal("expected repeat escalation snapshot")
		}
		if _, _, ok := m.PrepareEscalationNotification(snapshot, 1); !ok {
			t.Fatal("PrepareEscalationNotification rejected uppercase CRITICAL repeat")
		}
	})

	t.Run("ClearActiveAlerts clears maintenanceRecoveries even when activeAlerts is empty", func(t *testing.T) {
		t.Parallel()
		m := newTestManager(t)
		m.mu.Lock()
		m.maintenanceRecoveries = map[string]time.Time{"stale-key": time.Now()}
		m.mu.Unlock()

		m.ClearActiveAlerts()

		m.mu.RLock()
		remaining := len(m.maintenanceRecoveries)
		m.mu.RUnlock()
		if remaining != 0 {
			t.Fatalf("maintenanceRecoveries len = %d after ClearActiveAlerts, want 0", remaining)
		}
	})
}
