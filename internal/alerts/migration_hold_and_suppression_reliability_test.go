package alerts

import (
	"sync/atomic"
	"testing"
	"time"

	"github.com/rcourtman/pulse-go-rewrite/internal/alerts/reducer"
	"github.com/rcourtman/pulse-go-rewrite/internal/models"
	"github.com/rcourtman/pulse-go-rewrite/internal/operationaltrust"
)

func TestMigratedGuestAlertForgetsOldNodeReducerIncidentOnReturn(t *testing.T) {
	t.Parallel()

	start := time.Date(2026, 12, 31, 12, 0, 0, 0, time.UTC)
	var nowNanos atomic.Int64
	nowNanos.Store(start.UnixNano())
	advance := func(d time.Duration) {
		nowNanos.Add(int64(d))
	}

	m := newTestManager(t)
	m.mu.Lock()
	m.now = func() time.Time { return time.Unix(0, nowNanos.Load()).UTC() }
	m.intentClock = func() time.Duration { return time.Duration(nowNanos.Load() - start.UnixNano()) }
	m.mu.Unlock()

	cfg := DefaultAlertConfig()
	cfg.Enabled = true
	cfg.ActivationState = ActivationActive
	cfg.MinimumDelta = 0
	cfg.GuestDefaults.CPU = &HysteresisThreshold{Trigger: 80, Clear: 70}
	cfg.TimeThresholds = map[string]int{"all": 60, "guest": 60}
	cfg.MetricTimeThresholds = map[string]map[string]int{"guest": {"cpu": 60}}
	cfg.MetricEvaluationWindows = map[string]map[string]int{"all": {"cpu": 0}}
	m.UpdateConfig(cfg)

	node1ID := BuildGuestKey("pve1", "node1", 101)
	node2ID := BuildGuestKey("pve1", "node2", 101)
	node1State := canonicalMetricStateID(node1ID, "cpu")
	node2State := canonicalMetricStateID(node2ID, "cpu")

	vmOnNode := func(node string, cpu float64) models.VM {
		return models.VM{
			ID:       BuildGuestKey("pve1", node, 101),
			VMID:     101,
			Name:     "app-ha",
			Node:     node,
			Instance: "pve1",
			Status:   "running",
			CPU:      cpu,
		}
	}

	// Fire CPU alert on node1 after the 60s sustained-for window and acknowledge it.
	m.CheckGuest(vmOnNode("node1", 0.90), "pve1")
	advance(61 * time.Second)
	m.CheckGuest(vmOnNode("node1", 0.90), "pve1")

	original, exists := testActiveAlertSnapshot(m, node1State)
	if !exists {
		t.Fatalf("expected CPU alert %q to fire on node1", node1State)
	}
	originalStart := original.StartTime
	if err := m.AcknowledgeAlert(node1State, "ops"); err != nil {
		t.Fatalf("AcknowledgeAlert failed: %v", err)
	}

	// Live-migrate to node2 while still hot: alert moves to node2 and preserves
	// start/ack, while node1's reducer incident must be forgotten.
	advance(10 * time.Second)
	m.CheckGuest(vmOnNode("node2", 0.91), "pve1")

	migrated, exists := testActiveAlertSnapshot(m, node2State)
	if !exists {
		t.Fatalf("expected migrated CPU alert %q on node2", node2State)
	}
	if !migrated.StartTime.Equal(originalStart) || !migrated.Acknowledged {
		t.Fatalf("migrated alert lost continuity: start=%v want=%v ack=%v", migrated.StartTime, originalStart, migrated.Acknowledged)
	}
	m.mu.RLock()
	_, oldCoreStillTracked := m.core.Incident(node1ID, canonicalMetricSpecID(node1ID, "cpu"))
	m.mu.RUnlock()
	if oldCoreStillTracked {
		t.Fatalf("expected old node1 reducer incident to be forgotten after migration")
	}

	// Recover on node2 across the 60s CPU stability window.
	advance(10 * time.Second)
	m.CheckGuest(vmOnNode("node2", 0.20), "pve1")
	advance(61 * time.Second)
	m.CheckGuest(vmOnNode("node2", 0.20), "pve1")
	if _, exists := testActiveAlertSnapshot(m, node2State); exists {
		t.Fatalf("expected CPU alert on node2 to recover")
	}

	// Return to node1 later and experience a single brief CPU spike.
	// Without forgetting the old node1 reducer incident, this single sample
	// would bypass the 60s sustained-for delay and resurrect yesterday's ack/start.
	advance(2 * time.Hour)
	m.CheckGuest(vmOnNode("node1", 0.92), "pve1")
	if got, exists := testActiveAlertSnapshot(m, node1State); exists {
		t.Fatalf("single spike after returning to node1 bypassed 60s delay and reopened alert: %+v", got)
	}

	// Sustaining for the full 60s opens a genuinely new, unacknowledged incident.
	advance(61 * time.Second)
	m.CheckGuest(vmOnNode("node1", 0.92), "pve1")
	fresh, exists := testActiveAlertSnapshot(m, node1State)
	if !exists {
		t.Fatalf("expected fresh CPU alert on node1 after full 60s delay")
	}
	if fresh.StartTime.Equal(originalStart) {
		t.Fatalf("fresh incident reused stale pre-migration StartTime %v", originalStart)
	}
	if fresh.Acknowledged {
		t.Fatalf("fresh incident inherited stale pre-migration acknowledgement")
	}
}

func TestOnBootFalseOnMigratedStoppedGuestSuppressesWithoutFalseRecovery(t *testing.T) {
	t.Parallel()

	now := time.Date(2026, 12, 31, 12, 0, 0, 0, time.UTC)
	m := newTestManager(t)
	m.mu.Lock()
	m.now = func() time.Time { return now }
	m.mu.Unlock()

	cfg := DefaultAlertConfig()
	cfg.Enabled = true
	cfg.ActivationState = ActivationActive
	m.UpdateConfig(cfg)

	var resolvedCount atomic.Int32
	m.SetResolvedCallback(func(alertID string) {
		resolvedCount.Add(1)
	})

	on := true
	off := false
	node1ID := BuildGuestKey("pve1", "node1", 202)
	node2ID := BuildGuestKey("pve1", "node2", 202)

	stoppedNode1 := models.VM{
		ID:       node1ID,
		VMID:     202,
		Name:     "db-replica",
		Node:     "node1",
		Instance: "pve1",
		Status:   "stopped",
		OnBoot:   &on,
	}
	m.CheckGuest(stoppedNode1, "pve1")
	m.CheckGuest(stoppedNode1, "pve1")

	if _, exists := testActiveAlertSnapshot(m, canonicalPoweredStateStateID(node1ID)); !exists {
		t.Fatalf("expected powered-off alert on node1")
	}

	// Guest moved to node2 while still stopped, with onboot=0.
	stoppedNode2 := models.VM{
		ID:       node2ID,
		VMID:     202,
		Name:     "db-replica",
		Node:     "node2",
		Instance: "pve1",
		Status:   "stopped",
		OnBoot:   &off,
	}
	m.CheckGuest(stoppedNode2, "pve1")

	if _, exists := testActiveAlertSnapshot(m, canonicalPoweredStateStateID(node1ID)); exists {
		t.Fatalf("expected stranded node1 powered-off alert to be cleared")
	}
	if _, exists := testActiveAlertSnapshot(m, canonicalPoweredStateStateID(node2ID)); exists {
		t.Fatalf("expected no node2 powered-off alert when onboot=false")
	}
	if got := resolvedCount.Load(); got != 1 {
		t.Fatalf("expected stranded powered-off alert to clear once via clearDisabledSpecAlert, got %d", got)
	}
	m.mu.RLock()
	_, hasNode1Core := m.core.Incident(node1ID, canonicalPoweredStateSpecID(node1ID))
	_, hasNode2Core := m.core.Incident(node2ID, canonicalPoweredStateSpecID(node2ID))
	m.mu.RUnlock()
	if hasNode1Core || hasNode2Core {
		t.Fatalf("expected reducer incidents cleared on both nodes, got node1=%v node2=%v", hasNode1Core, hasNode2Core)
	}
}

func TestResolveMigratedGuestPoweredOffAlertForgetsReducerState(t *testing.T) {
	t.Parallel()

	start := time.Date(2026, 12, 31, 12, 0, 0, 0, time.UTC)
	var nowNanos atomic.Int64
	nowNanos.Store(start.UnixNano())
	advance := func(d time.Duration) {
		nowNanos.Add(int64(d))
	}

	m := newTestManager(t)
	m.mu.Lock()
	m.now = func() time.Time { return time.Unix(0, nowNanos.Load()).UTC() }
	m.mu.Unlock()

	cfg := DefaultAlertConfig()
	cfg.Enabled = true
	cfg.ActivationState = ActivationActive
	m.UpdateConfig(cfg)

	resolvedCh := make(chan string, 1)
	m.SetResolvedCallback(func(alertID string) {
		resolvedCh <- alertID
	})

	on := true
	node1ID := BuildGuestKey("pve1", "node1", 203)
	node2ID := BuildGuestKey("pve1", "node2", 203)
	stoppedNode1 := models.VM{
		ID:       node1ID,
		VMID:     203,
		Name:     "worker-ha",
		Node:     "node1",
		Instance: "pve1",
		Status:   "stopped",
		OnBoot:   &on,
	}
	m.CheckGuest(stoppedNode1, "pve1")
	m.CheckGuest(stoppedNode1, "pve1")

	advance(5 * time.Minute)
	runningNode2 := models.VM{
		ID:       node2ID,
		VMID:     203,
		Name:     "worker-ha",
		Node:     "node2",
		Instance: "pve1",
		Status:   "running",
		OnBoot:   &on,
	}
	m.CheckGuest(runningNode2, "pve1")

	select {
	case <-resolvedCh:
	case <-time.After(2 * time.Second):
		t.Fatalf("expected resolved callback after migrated guest started on node2")
	}
	if len(m.GetActiveAlerts()) != 0 {
		t.Fatalf("expected powered-off alert resolved after guest started on node2, got %d active", len(m.GetActiveAlerts()))
	}
	m.mu.RLock()
	_, hasNode1Core := m.core.Incident(node1ID, canonicalPoweredStateSpecID(node1ID))
	_, hasNode2Core := m.core.Incident(node2ID, canonicalPoweredStateSpecID(node2ID))
	m.mu.RUnlock()
	if hasNode1Core || hasNode2Core {
		t.Fatalf("expected reducer incidents forgotten after migrated recovery, got node1=%v node2=%v", hasNode1Core, hasNode2Core)
	}
	// Stopping once back on node1 later must require the full 2 confirmations.
	advance(10 * time.Minute)
	m.CheckGuest(stoppedNode1, "pve1")
	if _, exists := testActiveAlertSnapshot(m, canonicalPoweredStateStateID(node1ID)); exists {
		t.Fatalf("expected first stopped observation back on node1 to stay pending")
	}
}

func TestFiringWaitChannelsCloseOnAlertRemovalAndReset(t *testing.T) {
	t.Parallel()

	start := time.Date(2026, 12, 31, 12, 0, 0, 0, time.UTC)
	var nowNanos atomic.Int64
	nowNanos.Store(start.UnixNano())
	currentNow := func() time.Time { return time.Unix(0, nowNanos.Load()).UTC() }

	m := newTestManager(t)
	m.mu.Lock()
	m.now = currentNow
	m.mu.Unlock()

	assertClosed := func(t *testing.T, ch <-chan struct{}, label string) {
		t.Helper()
		if ch == nil {
			t.Fatalf("%s: expected non-nil hold change channel", label)
		}
		select {
		case <-ch:
		default:
			t.Fatalf("%s: expected firingWait Changed channel to be closed", label)
		}
	}

	seedSnoozed := func(id string) (*Alert, <-chan struct{}) {
		now := currentNow()
		alert := &Alert{
			ID:           id,
			Type:         "cpu",
			Level:        AlertLevelWarning,
			ResourceID:   "pve1:node1:" + id,
			ResourceName: "vm-" + id,
			StartTime:    now,
			LastSeen:     now,
			OperationalRecord: &operationaltrust.OperationalRecord{
				ID:             "op-" + id,
				State:          operationaltrust.OperationalSuppressed,
				StateChangedAt: now,
				Suppression: &operationaltrust.Suppression{
					At:        now,
					By:        "ops",
					Reason:    "user_snooze",
					ExpiresAt: ptrTime(now.Add(10 * time.Minute)),
				},
			},
		}
		m.mu.Lock()
		m.setActiveAlertNoLock(id, alert)
		m.mu.Unlock()
		hold := m.HoldNotification(alert, false)
		if !hold.Held || hold.Changed == nil {
			t.Fatalf("expected snoozed alert %s to return a watched hold", id)
		}
		return alert, hold.Changed
	}

	t.Run("resolve closes hold channel", func(t *testing.T) {
		alert, ch := seedSnoozed("101")
		m.clearAlert(alert.ID)
		assertClosed(t, ch, "clearAlert")
	})

	t.Run("ClearActiveAlerts closes all hold channels", func(t *testing.T) {
		_, ch1 := seedSnoozed("102")
		_, ch2 := seedSnoozed("103")
		m.ClearActiveAlerts()
		assertClosed(t, ch1, "ClearActiveAlerts ch1")
		assertClosed(t, ch2, "ClearActiveAlerts ch2")
	})

	t.Run("restoreActiveAlertSnapshots replace closes hold channels", func(t *testing.T) {
		_, ch := seedSnoozed("104")
		if err := m.restoreActiveAlertSnapshots(nil, "test-replace", true); err != nil {
			t.Fatalf("restoreActiveAlertSnapshots failed: %v", err)
		}
		assertClosed(t, ch, "restoreActiveAlertSnapshots")
	})

	t.Run("quiet-hours restore grace expiry closes hold channel", func(t *testing.T) {
		now := currentNow()
		m.mu.Lock()
		m.unifiedIncidentTrackingSince = now
		m.mu.Unlock()
		alert := &Alert{
			ID:           "quiet-restore-105",
			Type:         "cpu",
			Level:        AlertLevelWarning,
			ResourceID:   "pve1:node1:105",
			ResourceName: "vm-105",
			StartTime:    now.Add(-20 * time.Minute),
			LastSeen:     now.Add(-10 * time.Minute),
			Metadata: map[string]interface{}{
				MetadataQuietHoursReplayAt: now.Add(-1 * time.Minute).Format(time.RFC3339),
			},
		}
		m.mu.Lock()
		m.setActiveAlertNoLock(alert.ID, alert)
		m.mu.Unlock()

		hold := m.HoldNotification(alert, false)
		if !hold.Held || hold.Changed == nil {
			t.Fatalf("expected post-restart quiet alert to wait for first reading")
		}
		nowNanos.Add(int64(quietFiringRestoreGrace + time.Second))
		after := m.HoldNotification(alert, false)
		if after.Held {
			t.Fatalf("expected restore grace hold to expire")
		}
		assertClosed(t, hold.Changed, "restore grace expiry")
	})
}

func TestSuppressConnectionDegradedAlertForgetsReducerFiringState(t *testing.T) {
	t.Parallel()

	m := newTestManager(t)

	cfg := DefaultAlertConfig()
	cfg.Enabled = true
	cfg.ActivationState = ActivationActive
	m.UpdateConfig(cfg)

	snap := ConnectionSnapshot{
		ID:          "pve:lab",
		Name:        "lab",
		Type:        ConnectionTypePVE,
		State:       ConnectionStateUnreachable,
		StateReason: "dial tcp timeout",
		Enabled:     true,
	}
	specKey := canonicalDiscreteStateSpecID(snap.ID, connectionDegradedStateKey)
	alertID := canonicalDiscreteStateStateID(snap.ID, connectionDegradedStateKey)

	// Reach the 3-confirmation firing threshold.
	m.CheckConnection(snap)
	m.CheckConnection(snap)
	m.CheckConnection(snap)
	if _, exists := testActiveAlertSnapshot(m, alertID); !exists {
		t.Fatalf("expected connection-degraded alert %q to fire after 3 observations", alertID)
	}

	// Simulate an already-cleared active alert with a lingering firing reducer
	// incident (or a paused connection disabling alerts), then pause the connection.
	m.mu.Lock()
	m.core.SeedFiringIncident(snap.ID, specKey, reducer.SeverityCritical, time.Now(), false, "", time.Time{})
	delete(m.activeAlerts, alertID)
	m.mu.Unlock()

	paused := snap
	paused.State = ConnectionStatePaused
	m.CheckConnection(paused)

	m.mu.RLock()
	_, stillInCore := m.core.Incident(snap.ID, specKey)
	m.mu.RUnlock()
	if stillInCore {
		t.Fatalf("expected paused connection to forget firing reducer incident")
	}

	// Unpausing must require 3 fresh degraded observations instead of firing on 1.
	m.CheckConnection(snap)
	if _, exists := testActiveAlertSnapshot(m, alertID); exists {
		t.Fatalf("expected unpaused connection to require 3 fresh confirmations, fired on 1")
	}
}

func TestSuppressMigratedGuestClearsPendingReducerAndIntentState(t *testing.T) {
	t.Parallel()

	start := time.Date(2026, 12, 31, 12, 0, 0, 0, time.UTC)
	var nowNanos atomic.Int64
	nowNanos.Store(start.UnixNano())
	advance := func(d time.Duration) {
		nowNanos.Add(int64(d))
	}

	m := newTestManager(t)
	m.mu.Lock()
	m.now = func() time.Time { return time.Unix(0, nowNanos.Load()).UTC() }
	m.intentClock = func() time.Duration { return time.Duration(nowNanos.Load() - start.UnixNano()) }
	m.mu.Unlock()

	cfg := DefaultAlertConfig()
	cfg.Enabled = true
	cfg.ActivationState = ActivationActive
	cfg.MinimumDelta = 0
	cfg.GuestDefaults.CPU = &HysteresisThreshold{Trigger: 80, Clear: 70}
	cfg.TimeThresholds = map[string]int{"all": 60, "guest": 60}
	cfg.MetricTimeThresholds = map[string]map[string]int{"guest": {"cpu": 60}}
	cfg.MetricEvaluationWindows = map[string]map[string]int{"all": {"cpu": 0}}
	m.UpdateConfig(cfg)

	node1ID := BuildGuestKey("pve1", "node1", 204)
	node2ID := BuildGuestKey("pve1", "node2", 204)
	node1CPUState := canonicalMetricStateID(node1ID, "cpu")
	node1CPUSpec := canonicalMetricSpecID(node1ID, "cpu")

	// Start a pending CPU sustained-for run and pending intent on node1.
	m.CheckGuest(models.VM{
		ID:       node1ID,
		VMID:     204,
		Name:     "migrating-app",
		Node:     "node1",
		Instance: "pve1",
		Status:   "running",
		CPU:      0.92,
	}, "pve1")
	m.mu.Lock()
	m.intentPending[node1CPUState] = IntentPendingState{
		TrackingKey:    node1CPUState,
		ResourceID:     node1ID,
		Signal:         MetricAlertIntentSignal("cpu"),
		FirstSeenAt:    start,
		LastObservedAt: start,
	}
	_, pendingBefore := m.core.Incident(node1ID, node1CPUSpec)
	m.mu.Unlock()
	if !pendingBefore {
		t.Fatalf("expected pending CPU reducer incident on node1 before migration")
	}

	// Guest migrates to node2 and is suppressed via pulse-no-alerts.
	advance(10 * time.Second)
	m.CheckGuest(models.VM{
		ID:       node2ID,
		VMID:     204,
		Name:     "migrating-app",
		Node:     "node2",
		Instance: "pve1",
		Status:   "running",
		CPU:      0.95,
		Tags:     []string{"pulse-no-alerts"},
	}, "pve1")

	m.mu.RLock()
	_, pendingAfter := m.core.Incident(node1ID, node1CPUSpec)
	_, intentAfter := m.intentPending[node1CPUState]
	m.mu.RUnlock()
	if pendingAfter {
		t.Fatalf("expected pending CPU reducer incident on node1 to be dropped when suppressed on node2")
	}
	if intentAfter {
		t.Fatalf("expected pending CPU intent on node1 to be cleared when suppressed on node2")
	}

	// Returning to node1 without pulse-no-alerts after 60s must require a fresh delay.
	advance(61 * time.Second)
	m.CheckGuest(models.VM{
		ID:       node1ID,
		VMID:     204,
		Name:     "migrating-app",
		Node:     "node1",
		Instance: "pve1",
		Status:   "running",
		CPU:      0.95,
	}, "pve1")
	if got, exists := testActiveAlertSnapshot(m, node1CPUState); exists {
		t.Fatalf("stale pre-suppression pending run bypassed sustained-for delay on node1: %+v", got)
	}
}

func TestMigratedGuestRecoveryAndOnBootOffClearOldNodePendingPoweredOff(t *testing.T) {
	t.Parallel()

	for _, tc := range []struct {
		name      string
		nextState string
		onBoot    bool
	}{
		{name: "running on node2", nextState: "running", onBoot: true},
		{name: "stopped onboot=false on node2", nextState: "stopped", onBoot: false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()

			start := time.Date(2026, 12, 31, 12, 0, 0, 0, time.UTC)
			var nowNanos atomic.Int64
			nowNanos.Store(start.UnixNano())

			m := newTestManager(t)
			m.mu.Lock()
			m.now = func() time.Time { return time.Unix(0, nowNanos.Load()).UTC() }
			m.mu.Unlock()

			cfg := DefaultAlertConfig()
			cfg.Enabled = true
			cfg.ActivationState = ActivationActive
			m.UpdateConfig(cfg)

			on := true
			node1ID := BuildGuestKey("pve1", "node1", 205)
			node2ID := BuildGuestKey("pve1", "node2", 205)
			node1State := canonicalPoweredStateStateID(node1ID)
			node1Spec := canonicalPoweredStateSpecID(node1ID)

			stoppedNode1 := models.VM{
				ID:       node1ID,
				VMID:     205,
				Name:     "ha-pending",
				Node:     "node1",
				Instance: "pve1",
				Status:   "stopped",
				OnBoot:   &on,
			}
			// Single stopped observation creates a pending (not firing) powered-off incident.
			m.CheckGuest(stoppedNode1, "pve1")
			m.mu.Lock()
			m.intentPending[node1State] = IntentPendingState{
				TrackingKey:    node1State,
				ResourceID:     node1ID,
				Signal:         string(AlertIntentSignalOffline),
				FirstSeenAt:    start,
				LastObservedAt: start,
			}
			_, pendingBefore := m.core.Incident(node1ID, node1Spec)
			m.mu.Unlock()
			if !pendingBefore {
				t.Fatalf("expected pending powered-off incident on node1 after first stopped check")
			}

			nextOnBoot := tc.onBoot
			nowNanos.Add(int64(time.Minute))
			m.CheckGuest(models.VM{
				ID:       node2ID,
				VMID:     205,
				Name:     "ha-pending",
				Node:     "node2",
				Instance: "pve1",
				Status:   tc.nextState,
				OnBoot:   &nextOnBoot,
			}, "pve1")

			m.mu.RLock()
			_, pendingAfter := m.core.Incident(node1ID, node1Spec)
			_, intentAfter := m.intentPending[node1State]
			m.mu.RUnlock()
			if pendingAfter {
				t.Fatalf("expected node1 pending powered-off incident cleared after %s", tc.name)
			}
			if intentAfter {
				t.Fatalf("expected node1 pending offline intent cleared after %s", tc.name)
			}

			// A single later stopped observation back on node1 must stay pending.
			nowNanos.Add(int64(time.Minute))
			m.CheckGuest(stoppedNode1, "pve1")
			if _, exists := testActiveAlertSnapshot(m, node1State); exists {
				t.Fatalf("expected first stopped observation back on node1 to stay pending")
			}
		})
	}
}

func testActiveAlertSnapshot(m *Manager, id string) (*Alert, bool) {
	m.mu.RLock()
	defer m.mu.RUnlock()
	alert, ok := m.getActiveAlertNoLock(id)
	if !ok || alert == nil {
		return nil, false
	}
	return alert.Clone(), true
}
