package alerts

import (
	"testing"
	"time"

	"github.com/rcourtman/pulse-go-rewrite/internal/alerts/reducer"
	"github.com/rcourtman/pulse-go-rewrite/internal/models"
	"github.com/rcourtman/pulse-go-rewrite/internal/unifiedresources"
	"github.com/rcourtman/pulse-go-rewrite/pkg/proxmox"
)

func TestGlobalDisableBetweenPollsInterruptsPendingActivationAndRecoveryRuns(t *testing.T) {
	t.Parallel()

	t.Run("node CPU activation and recovery windows restart across global pause", func(t *testing.T) {
		t.Parallel()
		m, clock := newMetricStatusTestManager(t)
		cfg := m.GetConfig()
		cfg.Enabled = true
		cfg.NodeDefaults = ThresholdConfig{CPU: &HysteresisThreshold{Trigger: 80, Clear: 70}}
		cfg.MetricTimeThresholds = map[string]map[string]int{"all": {"cpu": 300}}
		m.UpdateConfig(cfg)

		nodeHot := models.Node{ID: "pve1-node1", Name: "node1", Instance: "pve1", Status: "online", CPU: 0.92}
		nodeCool := models.Node{ID: "pve1-node1", Name: "node1", Instance: "pve1", Status: "online", CPU: 0.20}
		alertID := canonicalMetricStateID(nodeHot.ID, "cpu")
		specID := canonicalMetricSpecID(nodeHot.ID, "cpu")

		// Start pending activation run.
		m.CheckNode(nodeHot)
		assertAlertMissing(t, m, alertID)

		// Pause globally via UpdateConfig, let the 5m window elapse with zero polls, then re-enable.
		cfg.Enabled = false
		m.UpdateConfig(cfg)
		clock.advance(6 * time.Minute)
		cfg.Enabled = true
		m.UpdateConfig(cfg)

		// First hot poll after re-enabling must start a fresh 300s run, not fire immediately.
		m.CheckNode(nodeHot)
		assertAlertMissing(t, m, alertID)

		clock.advance(299 * time.Second)
		m.CheckNode(nodeHot)
		assertAlertMissing(t, m, alertID)

		clock.advance(time.Second)
		m.CheckNode(nodeHot)
		testRequireActiveAlert(t, m, alertID)

		// Begin a 300s recovery run on the firing alert.
		clock.advance(10 * time.Second)
		m.CheckNode(nodeCool)
		testRequireActiveAlert(t, m, alertID)

		// Pause globally via UpdateConfig across the recovery window, then re-enable.
		cfg.Enabled = false
		m.UpdateConfig(cfg)
		clock.advance(6 * time.Minute)
		cfg.Enabled = true
		m.UpdateConfig(cfg)

		// Active alert must survive global pause, and recovery must require a fresh 300s window.
		testRequireActiveAlert(t, m, alertID)
		m.mu.RLock()
		inc, ok := m.core.Incident(nodeHot.ID, specID)
		m.mu.RUnlock()
		if !ok || inc.State != reducer.StateFiring || !inc.RecoverySince.IsZero() {
			t.Fatalf("expected firing node CPU incident with reset RecoverySince, got %+v (ok=%v)", inc, ok)
		}

		m.CheckNode(nodeCool)
		testRequireActiveAlert(t, m, alertID)
		clock.advance(299 * time.Second)
		m.CheckNode(nodeCool)
		testRequireActiveAlert(t, m, alertID)
		clock.advance(time.Second)
		m.CheckNode(nodeCool)
		assertAlertMissing(t, m, alertID)
	})

	t.Run("guest, storage, PBS, host, and Docker pending runs interrupt on global disable", func(t *testing.T) {
		t.Parallel()
		m, clock := newMetricStatusTestManager(t)
		cfg := m.GetConfig()
		cfg.Enabled = true
		cfg.GuestDefaults = ThresholdConfig{CPU: &HysteresisThreshold{Trigger: 80, Clear: 70}}
		cfg.StorageDefault = HysteresisThreshold{Trigger: 80, Clear: 70}
		cfg.PBSDefaults = ThresholdConfig{CPU: &HysteresisThreshold{Trigger: 80, Clear: 70}}
		cfg.AgentDefaults = ThresholdConfig{CPU: &HysteresisThreshold{Trigger: 80, Clear: 70}}
		cfg.DockerDefaults.CPU = HysteresisThreshold{Trigger: 80, Clear: 70}
		cfg.MetricTimeThresholds = map[string]map[string]int{"all": {"cpu": 120, "usage": 120}}
		m.UpdateConfig(cfg)

		vm := models.VM{ID: "pve1:node1:101", VMID: 101, Name: "app-vm", Node: "node1", Instance: "pve1", Status: "running", CPU: 0.95}
		storage := models.Storage{ID: "pve1:storage/local", Name: "local", Node: "node1", Instance: "pve1", Status: "available", Total: 1000, Used: 920, Usage: 92}
		pbs := models.PBSInstance{ID: "pbs-1", Name: "pbs-1", Host: "pbs.local", Status: "online", CPU: 95}
		host := models.Host{ID: "host-1", Hostname: "host-1", DisplayName: "host-1", Status: "online", CPUUsage: 95}
		dockerHost := models.DockerHost{
			ID: "dock-1", Hostname: "dock-1", DisplayName: "dock-1", CPUs: 4,
			Containers: []models.DockerContainer{{ID: "c1", Name: "web", State: "running", CPUPercent: 380}},
		}

		m.CheckGuest(vm, "pve1")
		m.CheckStorage(storage)
		m.CheckPBS(pbs)
		m.CheckHost(host)
		m.CheckDockerHost(dockerHost)

		// Also verify direct m.config.Enabled = false + poll interrupts pending runs.
		clock.advance(5 * time.Minute)
		m.mu.Lock()
		m.config.Enabled = false
		m.mu.Unlock()
		m.CheckGuest(vm, "pve1")

		m.mu.RLock()
		if m.core.PendingCount() != 0 {
			pending := m.core.PendingCount()
			m.mu.RUnlock()
			t.Fatalf("expected all pending runs interrupted while disabled, got %d", pending)
		}
		m.mu.RUnlock()

		// Re-enable and verify none of the five families fire on the first poll.
		m.mu.Lock()
		m.config.Enabled = true
		m.mu.Unlock()
		clock.advance(time.Second)
		m.CheckGuest(vm, "pve1")
		m.CheckStorage(storage)
		m.CheckPBS(pbs)
		m.CheckHost(host)
		m.CheckDockerHost(dockerHost)
		if active := m.GetActiveAlerts(); len(active) != 0 {
			t.Fatalf("expected zero alerts on first poll after global pause, got %+v", active)
		}
	})

	t.Run("DisableAllGuests clears pending guest metric runs on CheckGuest", func(t *testing.T) {
		t.Parallel()
		m, clock := newMetricStatusTestManager(t)
		cfg := m.GetConfig()
		cfg.Enabled = true
		cfg.GuestDefaults = ThresholdConfig{CPU: &HysteresisThreshold{Trigger: 80, Clear: 70}}
		cfg.MetricTimeThresholds = map[string]map[string]int{"all": {"cpu": 120}}
		m.UpdateConfig(cfg)

		vm := models.VM{ID: "pve1:node1:102", VMID: 102, Name: "web-vm", Node: "node1", Instance: "pve1", Status: "running", CPU: 0.95}
		alertID := canonicalMetricStateID(vm.ID, "cpu")

		m.CheckGuest(vm, "pve1")
		assertAlertMissing(t, m, alertID)

		clock.advance(5 * time.Minute)
		cfg.DisableAllGuests = true
		m.UpdateConfig(cfg)
		m.CheckGuest(vm, "pve1")

		cfg.DisableAllGuests = false
		m.UpdateConfig(cfg)
		clock.advance(time.Second)
		m.CheckGuest(vm, "pve1")
		assertAlertMissing(t, m, alertID)
	})

	t.Run("unified global disable preserves firing incident in core while restarting recovery", func(t *testing.T) {
		t.Parallel()
		m, clock := newMetricStatusTestManager(t)
		cfg := m.GetConfig()
		cfg.Enabled = true
		cfg.TrueNASDefaults = ThresholdConfig{CPU: &HysteresisThreshold{Trigger: 80, Clear: 70}}
		cfg.MetricTimeThresholds = map[string]map[string]int{"all": {"cpu": 300}}
		m.UpdateConfig(cfg)

		res := unifiedresources.Resource{
			ID: "agent:truenas-firing-pause", Type: unifiedresources.ResourceTypeAgent, Name: "truenas-firing-pause",
			Status: unifiedresources.StatusOnline, Sources: []unifiedresources.DataSource{unifiedresources.SourceTrueNAS},
			TrueNAS: &unifiedresources.TrueNASData{Hostname: "truenas-firing-pause"},
			Metrics: &unifiedresources.ResourceMetrics{CPU: &unifiedresources.MetricValue{Percent: 95}},
		}
		resCool := res
		resCool.Metrics = &unifiedresources.ResourceMetrics{CPU: &unifiedresources.MetricValue{Percent: 20}}
		alertID := canonicalMetricStateID(res.ID, "cpu")
		specID := canonicalMetricSpecID(res.ID, "cpu")

		m.CheckUnifiedResourceMetrics([]unifiedresources.Resource{res})
		clock.advance(300 * time.Second)
		m.CheckUnifiedResourceMetrics([]unifiedresources.Resource{res})
		testRequireActiveAlert(t, m, alertID)

		// Acknowledge and begin recovery.
		if err := m.AcknowledgeAlert(alertID, "operator"); err != nil {
			t.Fatalf("AcknowledgeAlert: %v", err)
		}
		clock.advance(10 * time.Second)
		m.CheckUnifiedResourceMetrics([]unifiedresources.Resource{resCool})

		// Global disable + poll must preserve the firing incident in m.core (not Forget it) and reset RecoverySince.
		m.mu.Lock()
		m.config.Enabled = false
		m.mu.Unlock()
		clock.advance(6 * time.Minute)
		m.CheckUnifiedResourceMetrics([]unifiedresources.Resource{resCool})

		testRequireActiveAlert(t, m, alertID)
		m.mu.RLock()
		inc, ok := m.core.Incident(res.ID, specID)
		m.mu.RUnlock()
		if !ok || inc.State != reducer.StateFiring || !inc.Acknowledged || !inc.RecoverySince.IsZero() {
			t.Fatalf("expected firing acknowledged incident with reset recovery in core, got %+v (ok=%v)", inc, ok)
		}

		// Re-enable: recovery must require a full fresh 300s window.
		m.mu.Lock()
		m.config.Enabled = true
		m.mu.Unlock()
		m.CheckUnifiedResourceMetrics([]unifiedresources.Resource{resCool})
		testRequireActiveAlert(t, m, alertID)
		clock.advance(299 * time.Second)
		m.CheckUnifiedResourceMetrics([]unifiedresources.Resource{resCool})
		testRequireActiveAlert(t, m, alertID)
		clock.advance(time.Second)
		m.CheckUnifiedResourceMetrics([]unifiedresources.Resource{resCool})
		assertAlertMissing(t, m, alertID)
	})
}

func TestDiskHealthWearoutGapInterruptsRecoveryConfirmations(t *testing.T) {
	t.Parallel()
	m := newTestManager(t)
	disk := proxmox.Disk{
		DevPath: "/dev/sda", Model: "KINGSTON SA400", Serial: "wearout-gap-1",
		Type: "ssd", Health: "PASSED", Wearout: 0,
	}

	// Open wearout alert.
	m.CheckDiskHealth("pve", "node1", disk)
	if active := m.GetActiveAlerts(); len(active) != 1 || active[0].Type != "disk-wearout" {
		t.Fatalf("expected active wearout alert, got %+v", active)
	}

	// Two optimistic readings (2 of 3 required recovery confirmations).
	disk.Wearout = 100
	m.CheckDiskHealth("pve", "node1", disk)
	m.CheckDiskHealth("pve", "node1", disk)
	if len(m.GetActiveAlerts()) != 1 {
		t.Fatal("alert resolved before 3 consecutive recovery polls")
	}

	// Standby / missing wearout reading interrupts the recovery streak without clearing the alert.
	disk.Wearout = -1
	m.CheckDiskHealth("pve", "node1", disk)
	if len(m.GetActiveAlerts()) != 1 {
		t.Fatal("missing wearout reading cleared active wearout alert")
	}

	// Next single optimistic reading must NOT complete recovery; needs 3 fresh consecutive polls.
	disk.Wearout = 100
	m.CheckDiskHealth("pve", "node1", disk)
	if len(m.GetActiveAlerts()) != 1 {
		t.Fatal("wearout recovery bridged across missing-reading gap")
	}
	m.CheckDiskHealth("pve", "node1", disk)
	if len(m.GetActiveAlerts()) != 1 {
		t.Fatal("wearout alert resolved on 2nd post-gap poll")
	}
	m.CheckDiskHealth("pve", "node1", disk)
	if len(m.GetActiveAlerts()) != 0 {
		t.Fatal("wearout alert did not resolve after 3 fresh consecutive recovery polls")
	}
}

func TestUnifiedProviderIncidentMissingResourceRestartsRecoveryRun(t *testing.T) {
	t.Parallel()
	m := newTestManager(t)
	configureUnifiedEvalManager(t, m, unifiedEvalBaseConfig())

	now := time.Date(2026, 12, 23, 10, 0, 0, 0, time.UTC)
	failing := confirmedProviderIncidentResource(now)
	healthy := failing
	healthy.Incidents = nil

	// Activate (requires 2 confirmations).
	m.SyncUnifiedResourceIncidents([]unifiedresources.Resource{failing})
	m.SyncUnifiedResourceIncidents([]unifiedresources.Resource{failing})
	if len(m.GetActiveAlerts()) != 1 {
		t.Fatalf("expected 1 active provider incident, got %d", len(m.GetActiveAlerts()))
	}

	// 1 healthy poll (out of 2 required recovery confirmations).
	m.SyncUnifiedResourceIncidents([]unifiedresources.Resource{healthy})
	if len(m.GetActiveAlerts()) != 1 {
		t.Fatal("provider incident resolved after 1 healthy poll")
	}

	// Sync omitting the resource entirely: must restart recovery streak, keeping the alert active.
	m.SyncUnifiedResourceIncidents(nil)
	if len(m.GetActiveAlerts()) != 1 {
		t.Fatal("missing resource resolved active provider incident")
	}

	// Single post-gap healthy poll must NOT bridge the gap; needs 2 fresh consecutive healthy polls.
	m.SyncUnifiedResourceIncidents([]unifiedresources.Resource{healthy})
	if len(m.GetActiveAlerts()) != 1 {
		t.Fatal("provider incident recovery bridged across missing-resource gap")
	}
	m.SyncUnifiedResourceIncidents([]unifiedresources.Resource{healthy})
	if len(m.GetActiveAlerts()) != 0 {
		t.Fatal("provider incident did not resolve after 2 fresh consecutive healthy polls")
	}
}

func TestDockerMuteAndRemovalClearIntentPending(t *testing.T) {
	t.Parallel()

	t.Run("runtime mute clears container intentPending", func(t *testing.T) {
		t.Parallel()
		m := newTestManager(t)
		rid := DockerContainerResourceID("dock-mute", "c1", "api")
		trackingKey := canonicalMetricStateID(rid, "cpu")
		m.mu.Lock()
		m.intentPending[trackingKey] = IntentPendingState{
			TrackingKey: trackingKey, ResourceID: rid, ResourceType: "app-container",
			Signal: MetricAlertIntentSignal("cpu"), FirstMatchedAt: time.Now(), LastObservedAt: time.Now(),
		}
		m.mu.Unlock()

		cfg := m.GetConfig()
		cfg.DockerMutedContainerHosts = map[string]bool{"dock-mute": true}
		m.UpdateConfig(cfg)

		m.mu.RLock()
		_, stillPending := m.intentPending[trackingKey]
		m.mu.RUnlock()
		if stillPending {
			t.Fatal("expected muted Docker host container intentPending to be cleared")
		}
	})

	t.Run("container removal and host removal clear intentPending", func(t *testing.T) {
		t.Parallel()
		m := newTestManager(t)
		host := models.DockerHost{ID: "dock-rm", Hostname: "dock-rm", DisplayName: "dock-rm", CPUs: 2}
		rid1 := DockerContainerResourceID(host.ID, "c1", "one")
		rid2 := DockerContainerResourceID(host.ID, "c2", "two")
		key1 := canonicalMetricStateID(rid1, "cpu")
		key2 := canonicalMetricStateID(rid2, "cpu")

		m.mu.Lock()
		m.intentPending[key1] = IntentPendingState{TrackingKey: key1, ResourceID: rid1, ResourceType: "app-container", Signal: MetricAlertIntentSignal("cpu")}
		m.intentPending[key2] = IntentPendingState{TrackingKey: key2, ResourceID: rid2, ResourceType: "app-container", Signal: MetricAlertIntentSignal("cpu")}
		m.mu.Unlock()

		// Only c2 remains in seen -> c1 intentPending must clear, c2 stays.
		m.cleanupDockerContainerAlertsWithTracking(host, map[string]struct{}{rid2: {}}, nil, nil)
		m.mu.RLock()
		_, has1 := m.intentPending[key1]
		_, has2 := m.intentPending[key2]
		m.mu.RUnlock()
		if has1 || !has2 {
			t.Fatalf("after container removal: has1=%v (want false), has2=%v (want true)", has1, has2)
		}

		// Clearing the whole host drops c2 as well.
		m.clearDockerHostContainerAlerts(host)
		m.mu.RLock()
		_, has2 = m.intentPending[key2]
		m.mu.RUnlock()
		if has2 {
			t.Fatal("expected host clear to remove remaining container intentPending")
		}
	})
}
