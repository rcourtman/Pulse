package alerts

import (
	"testing"
	"time"

	alertspecs "github.com/rcourtman/pulse-go-rewrite/internal/alerts/specs"
)

func TestUpdateConfigDisableAllGuestsPreservesNonGuestAlerts(t *testing.T) {
	t.Parallel()
	m := newTestManager(t)

	add := func(storageKey string, alert *Alert) string {
		m.mu.Lock()
		m.setActiveAlertNoLock(storageKey, alert)
		m.mu.Unlock()
		return storageKey
	}

	nodeState, nodeAlert := testNewCanonicalAlert("pve1-node1", canonicalConnectivitySpecID("pve1-node1"), string(alertspecs.AlertSpecKindConnectivity), "connectivity")
	nodeAlert.Metadata = map[string]interface{}{"resourceType": "node"}

	storageOfflineState, storageOfflineAlert := testNewCanonicalAlert("pve1:storage/local", canonicalConnectivitySpecID("pve1:storage/local"), string(alertspecs.AlertSpecKindConnectivity), "offline")
	storageOfflineAlert.Metadata = map[string]interface{}{"resourceType": "storage"}

	zfsState := add("zfs-pool-pve1-rpool", &Alert{
		ID:         "zfs-pool-pve1-rpool",
		Type:       "zfs-pool-state",
		ResourceID: "pve1:storage/rpool",
		Metadata:   map[string]interface{}{"resourceType": "storage"},
	})

	pbsState, pbsAlert := testNewCanonicalAlert("pbs-1", canonicalConnectivitySpecID("pbs-1"), string(alertspecs.AlertSpecKindConnectivity), "offline")
	pbsAlert.Metadata = map[string]interface{}{"resourceType": "pbs"}

	pmgOfflineState, pmgOfflineAlert := testNewCanonicalAlert("pmg-1", canonicalConnectivitySpecID("pmg-1"), string(alertspecs.AlertSpecKindConnectivity), "offline")
	pmgOfflineAlert.Metadata = map[string]interface{}{"resourceType": "pmg"}

	preserved := []string{
		add(nodeState, nodeAlert),
		add(storageOfflineState, storageOfflineAlert),
		zfsState,
		add(pbsState, pbsAlert),
		add(pmgOfflineState, pmgOfflineAlert),
		add("pmg-1-queue-total", &Alert{ID: "pmg-1-queue-total", Type: "queue-depth", ResourceID: "pmg-1"}),
		add("pmg-1-n1-queue-total", &Alert{ID: "pmg-1-n1-queue-total", Type: "queue-total", ResourceID: "pmg-1"}),
		add("pmg-1-queue-deferred", &Alert{ID: "pmg-1-queue-deferred", Type: "queue-deferred", ResourceID: "pmg-1"}),
		add("pmg-1-queue-hold", &Alert{ID: "pmg-1-queue-hold", Type: "queue-hold", ResourceID: "pmg-1"}),
		add("pmg-1-message-age", &Alert{ID: "pmg-1-message-age", Type: "message-age", ResourceID: "pmg-1"}),
		add("pmg-1-quarantine-spam", &Alert{ID: "pmg-1-quarantine-spam", Type: "quarantine-spam", ResourceID: "pmg-1"}),
		add("pmg-1-anomaly-spam", &Alert{ID: "pmg-1-anomaly-spam", Type: "anomaly-spam", ResourceID: "pmg-1"}),
		add("docker-service-svc1", &Alert{
			ID:         "docker-service-svc1",
			Type:       "docker-service-health",
			ResourceID: "docker:host1/service/svc1",
			Metadata:   map[string]interface{}{"resourceType": "docker-service"},
		}),
		add("docker-container-health-c1", &Alert{
			ID:         "docker-container-health-c1",
			Type:       "docker-container-health",
			ResourceID: "docker:host1/c1",
			Metadata:   map[string]interface{}{"resourceType": "app-container"},
		}),
		add("docker-container-state-c1", &Alert{
			ID:         "docker-container-state-c1",
			Type:       "docker-container-state",
			ResourceID: "docker:host1/c1",
			Metadata:   map[string]interface{}{"resourceType": "app-container"},
		}),
	}

	guestKey := add("pve1:node1:100-cpu", &Alert{
		ID:         "pve1:node1:100-cpu",
		Type:       "cpu",
		ResourceID: "pve1:node1:100",
		Instance:   "qemu/100",
		Node:       "node1",
		Value:      95,
		Threshold:  80,
	})

	cfg := m.GetConfig()
	cfg.DisableAllGuests = true
	m.UpdateConfig(cfg)

	if testHasActiveAlert(t, m, guestKey) {
		t.Fatalf("expected guest alert %q to resolve when DisableAllGuests is enabled", guestKey)
	}
	for _, key := range preserved {
		if !testHasActiveAlert(t, m, key) {
			t.Errorf("DisableAllGuests falsely resolved non-guest alert %q", key)
		}
	}
}

func TestUpdateConfigEnforcesOfflineAndPerResourceDisable(t *testing.T) {
	t.Parallel()

	t.Run("DisableAllAgentsOffline resolves host-offline and external-probe-unavailable", func(t *testing.T) {
		t.Parallel()
		m := newTestManager(t)

		hostRes := hostResourceID("agent-1")
		hostOfflineKey, hostOffline := testNewCanonicalAlert(hostRes, canonicalConnectivitySpecID(hostRes), string(alertspecs.AlertSpecKindConnectivity), HostOfflineAlertType)
		hostOffline.Metadata = map[string]interface{}{"resourceType": "agent", "hostId": "agent-1"}

		probeKey := canonicalDiscreteStateStateID(hostRes, externalProbeUnavailableStateKey)
		probeAlert := &Alert{
			ID:            probeKey,
			Type:          ExternalProbeUnavailableAlertType,
			ResourceID:    hostRes,
			CanonicalKind: string(alertspecs.AlertSpecKindDiscreteState),
			Metadata:      map[string]interface{}{"resourceType": "agent", "hostId": "agent-1"},
		}
		cpuKey, cpuAlert := testNewCanonicalAlert(hostRes, canonicalMetricSpecID(hostRes, "cpu"), string(alertspecs.AlertSpecKindMetricThreshold), "cpu")
		cpuAlert.Value = 95
		cpuAlert.Metadata = map[string]interface{}{"resourceType": "agent", "hostId": "agent-1"}

		m.mu.Lock()
		m.setActiveAlertNoLock(hostOfflineKey, hostOffline)
		m.setActiveAlertNoLock(probeKey, probeAlert)
		m.setActiveAlertNoLock(cpuKey, cpuAlert)
		m.mu.Unlock()

		cfg := m.GetConfig()
		cfg.DisableAllAgentsOffline = true
		m.UpdateConfig(cfg)

		if testHasActiveAlert(t, m, hostOfflineKey) {
			t.Error("expected host-offline alert to resolve when DisableAllAgentsOffline is true")
		}
		if testHasActiveAlert(t, m, probeKey) {
			t.Error("expected external-probe-unavailable alert to resolve when DisableAllAgentsOffline is true")
		}
		if !testHasActiveAlert(t, m, cpuKey) {
			t.Error("expected agent cpu alert to remain active when only DisableAllAgentsOffline is true")
		}
	})

	t.Run("DisableAllPMGOffline and DisableAllPMG resolve PMG alerts", func(t *testing.T) {
		t.Parallel()
		m := newTestManager(t)

		pmgOfflineKey, pmgOffline := testNewCanonicalAlert("pmg-1", canonicalConnectivitySpecID("pmg-1"), string(alertspecs.AlertSpecKindConnectivity), "offline")
		pmgOffline.Metadata = map[string]interface{}{"resourceType": "pmg"}

		m.mu.Lock()
		m.setActiveAlertNoLock(pmgOfflineKey, pmgOffline)
		m.setActiveAlertNoLock("pmg-1-n1-queue-total", &Alert{ID: "pmg-1-n1-queue-total", Type: "queue-total", ResourceID: "pmg-1"})
		m.setActiveAlertNoLock("pmg-1-quarantine-spam", &Alert{ID: "pmg-1-quarantine-spam", Type: "quarantine-spam", ResourceID: "pmg-1"})
		m.setActiveAlertNoLock("pmg-1-anomaly-spam", &Alert{ID: "pmg-1-anomaly-spam", Type: "anomaly-spam", ResourceID: "pmg-1"})
		m.mu.Unlock()

		cfg := m.GetConfig()
		cfg.DisableAllPMGOffline = true
		m.UpdateConfig(cfg)

		if testHasActiveAlert(t, m, pmgOfflineKey) {
			t.Error("expected pmg-offline alert to resolve when DisableAllPMGOffline is true")
		}
		if !testHasActiveAlert(t, m, "pmg-1-n1-queue-total") || !testHasActiveAlert(t, m, "pmg-1-quarantine-spam") || !testHasActiveAlert(t, m, "pmg-1-anomaly-spam") {
			t.Error("expected non-offline PMG alerts to remain active when only DisableAllPMGOffline is true")
		}

		cfg.DisableAllPMG = true
		m.UpdateConfig(cfg)
		for _, id := range []string{"pmg-1-n1-queue-total", "pmg-1-quarantine-spam", "pmg-1-anomaly-spam"} {
			if testHasActiveAlert(t, m, id) {
				t.Errorf("expected PMG alert %q to resolve when DisableAllPMG is true", id)
			}
		}
	})

	t.Run("DisableAllDockerHosts resolves docker-host-offline", func(t *testing.T) {
		t.Parallel()
		m := newTestManager(t)

		dockerRes := DockerHostResourceID("dh-1")
		key, alert := testNewCanonicalAlert(dockerRes, canonicalConnectivitySpecID(dockerRes), string(alertspecs.AlertSpecKindConnectivity), "docker-host-offline")
		alert.Metadata = map[string]interface{}{"resourceType": "docker-host", "hostId": "dh-1"}
		m.mu.Lock()
		m.setActiveAlertNoLock(key, alert)
		m.mu.Unlock()

		cfg := m.GetConfig()
		cfg.DisableAllDockerHosts = true
		m.UpdateConfig(cfg)

		if testHasActiveAlert(t, m, key) {
			t.Error("expected docker-host-offline alert to resolve when DisableAllDockerHosts is true")
		}
	})

	t.Run("per-resource DisableConnectivity and Disabled overrides resolve connectivity and service alerts", func(t *testing.T) {
		t.Parallel()
		m := newTestManager(t)

		nodeConnKey, nodeConn := testNewCanonicalAlert("node-1", canonicalConnectivitySpecID("node-1"), string(alertspecs.AlertSpecKindConnectivity), "connectivity")
		nodeConn.Metadata = map[string]interface{}{"resourceType": "node"}
		nodeCPUKey, nodeCPU := testNewCanonicalAlert("node-1", canonicalMetricSpecID("node-1", "cpu"), string(alertspecs.AlertSpecKindMetricThreshold), "cpu")
		nodeCPU.Value = 95
		nodeCPU.Metadata = map[string]interface{}{"resourceType": "node"}

		storageConnKey, storageConn := testNewCanonicalAlert("pve1:storage/fast", canonicalConnectivitySpecID("pve1:storage/fast"), string(alertspecs.AlertSpecKindConnectivity), "offline")
		storageConn.Metadata = map[string]interface{}{"resourceType": "storage"}

		pbsConnKey, pbsConn := testNewCanonicalAlert("pbs-1", canonicalConnectivitySpecID("pbs-1"), string(alertspecs.AlertSpecKindConnectivity), "offline")
		pbsConn.Metadata = map[string]interface{}{"resourceType": "pbs"}

		pmgConnKey, pmgConn := testNewCanonicalAlert("pmg-1", canonicalConnectivitySpecID("pmg-1"), string(alertspecs.AlertSpecKindConnectivity), "offline")
		pmgConn.Metadata = map[string]interface{}{"resourceType": "pmg"}
		pmgQueueKey := "pmg-1-queue-total"

		agentRes := hostResourceID("agent-2")
		agentConnKey, agentConn := testNewCanonicalAlert(agentRes, canonicalConnectivitySpecID(agentRes), string(alertspecs.AlertSpecKindConnectivity), HostOfflineAlertType)
		agentConn.Metadata = map[string]interface{}{"resourceType": "agent", "hostId": "agent-2"}
		probeKey := canonicalDiscreteStateStateID(agentRes, externalProbeUnavailableStateKey)
		probeAlert := &Alert{
			ID:         probeKey,
			Type:       ExternalProbeUnavailableAlertType,
			ResourceID: agentRes,
			Metadata:   map[string]interface{}{"resourceType": "agent", "hostId": "agent-2"},
		}

		dockerRes := DockerHostResourceID("dh-2")
		dockerConnKey, dockerConn := testNewCanonicalAlert(dockerRes, canonicalConnectivitySpecID(dockerRes), string(alertspecs.AlertSpecKindConnectivity), "docker-host-offline")
		dockerConn.Metadata = map[string]interface{}{"resourceType": "docker-host", "hostId": "dh-2"}

		svcRes := "docker:dh-2/service/web"
		svcKey := "docker-service-web"

		m.mu.Lock()
		m.setActiveAlertNoLock(nodeConnKey, nodeConn)
		m.setActiveAlertNoLock(nodeCPUKey, nodeCPU)
		m.setActiveAlertNoLock(storageConnKey, storageConn)
		m.setActiveAlertNoLock(pbsConnKey, pbsConn)
		m.setActiveAlertNoLock(pmgConnKey, pmgConn)
		m.setActiveAlertNoLock(pmgQueueKey, &Alert{ID: pmgQueueKey, Type: "queue-depth", ResourceID: "pmg-1"})
		m.setActiveAlertNoLock(agentConnKey, agentConn)
		m.setActiveAlertNoLock(probeKey, probeAlert)
		m.setActiveAlertNoLock(dockerConnKey, dockerConn)
		m.setActiveAlertNoLock(svcKey, &Alert{
			ID:         svcKey,
			Type:       "docker-service-health",
			ResourceID: svcRes,
			Metadata:   map[string]interface{}{"resourceType": "docker-service"},
		})
		m.mu.Unlock()

		cfg := m.GetConfig()
		cfg.Overrides = map[string]ThresholdConfig{
			"node-1":            {DisableConnectivity: true},
			"pve1:storage/fast": {DisableConnectivity: true},
			"pbs-1":             {DisableConnectivity: true},
			"pmg-1":             {DisableConnectivity: true},
			"agent-2":           {DisableConnectivity: true},
			"dh-2":              {DisableConnectivity: true},
			svcRes:              {Disabled: true},
		}
		m.UpdateConfig(cfg)

		for _, resolved := range []string{nodeConnKey, storageConnKey, pbsConnKey, pmgConnKey, agentConnKey, probeKey, dockerConnKey, svcKey} {
			if testHasActiveAlert(t, m, resolved) {
				t.Errorf("expected alert %q to resolve on per-resource disable", resolved)
			}
		}
		if !testHasActiveAlert(t, m, nodeCPUKey) {
			t.Error("expected node cpu alert to remain active when only DisableConnectivity is set")
		}
		if !testHasActiveAlert(t, m, pmgQueueKey) {
			t.Error("expected PMG queue alert to remain active when only DisableConnectivity is set")
		}

		cfg.Overrides["pmg-1"] = ThresholdConfig{Disabled: true}
		m.UpdateConfig(cfg)
		if testHasActiveAlert(t, m, pmgQueueKey) {
			t.Error("expected PMG queue alert to resolve when PMG override Disabled is true")
		}
	})

	t.Run("Docker container state, ignored prefix, override, and default disable edits resolve active alerts", func(t *testing.T) {
		t.Parallel()
		m := newTestManager(t)

		mkContainerAlert := func(id, alertType, hostID, cid, name string) *Alert {
			return &Alert{
				ID:           id,
				Type:         alertType,
				Level:        AlertLevelWarning,
				ResourceID:   DockerContainerResourceID(hostID, cid, ""),
				ResourceName: name,
				Metadata: map[string]interface{}{
					"resourceType":  "app-container",
					"hostId":        hostID,
					"containerId":   cid,
					"containerName": name,
				},
			}
		}

		m.mu.Lock()
		m.setActiveAlertNoLock("state-a", mkContainerAlert("state-a", "docker-container-state", "dh", "c1", "api"))
		m.setActiveAlertNoLock("state-override", mkContainerAlert("state-override", "docker-container-state", "dh", "c2", "db"))
		m.setActiveAlertNoLock("health-ignored", mkContainerAlert("health-ignored", "docker-container-health", "dh", "c3", "tmp-worker"))
		m.setActiveAlertNoLock("oom-disabled", mkContainerAlert("oom-disabled", "docker-container-oom-kill", "dh", "c4", "batch"))
		m.setActiveAlertNoLock("restart-a", mkContainerAlert("restart-a", "docker-container-restart-loop", "dh", "c5", "flappy"))
		m.setActiveAlertNoLock("memlim-a", mkContainerAlert("memlim-a", "docker-container-memory-limit", "dh", "c6", "cache"))
		m.mu.Unlock()

		cfg := m.GetConfig()
		cfg.DockerIgnoredContainerPrefixes = []string{"tmp-"}
		cfg.DockerDefaults.StateDisableConnectivity = true
		cfg.DockerDefaults.RestartCount = 0
		cfg.DockerDefaults.MemoryWarnPct = 0
		cfg.DockerDefaults.MemoryCriticalPct = 0
		cfg.Overrides = map[string]ThresholdConfig{
			dockerContainerOverrideKey("dh", "db"):    {PoweredOffSeverity: AlertLevelCritical},
			dockerContainerOverrideKey("dh", "batch"): {Disabled: true},
		}
		m.UpdateConfig(cfg)

		for _, resolved := range []string{"state-a", "health-ignored", "oom-disabled", "restart-a", "memlim-a"} {
			if testHasActiveAlert(t, m, resolved) {
				t.Errorf("expected container alert %q to resolve on config update", resolved)
			}
		}
		kept, exists := testLookupActiveAlert(t, m, "state-override")
		if !exists {
			t.Fatal("expected container state alert with explicit PoweredOffSeverity override to stay active")
		}
		if kept.Level != AlertLevelCritical {
			t.Fatalf("state-override level = %s, want critical", kept.Level)
		}
	})
}

func TestSyncExternalProbesDisableAllAgentsAndGlobalPause(t *testing.T) {
	t.Parallel()
	m := newTestManager(t)

	snap := externalProbeSnapshot("agent-1", ExternalProbeStateUnavailable, "target-a")
	m.SyncExternalProbes([]ExternalProbeSnapshot{snap})
	if got := activeExternalProbeAlerts(m); len(got) != 1 {
		t.Fatalf("active alerts = %+v, want 1", got)
	}

	// DisableAllAgents must resolve the active alert on config save AND prevent
	// SyncExternalProbes from re-firing it on the next poll.
	cfg := m.GetConfig()
	cfg.DisableAllAgents = true
	m.UpdateConfig(cfg)
	if got := activeExternalProbeAlerts(m); len(got) != 0 {
		t.Fatalf("active alerts after DisableAllAgents = %+v, want 0", got)
	}
	m.SyncExternalProbes([]ExternalProbeSnapshot{snap})
	if got := activeExternalProbeAlerts(m); len(got) != 0 {
		t.Fatalf("SyncExternalProbes re-fired alert while DisableAllAgents=true: %+v", got)
	}

	// Re-enable and re-raise; seed a pending intent entry for a second probe.
	cfg.DisableAllAgents = false
	m.UpdateConfig(cfg)
	m.SyncExternalProbes([]ExternalProbeSnapshot{snap})
	if got := activeExternalProbeAlerts(m); len(got) != 1 {
		t.Fatalf("active alerts after re-enabling = %+v, want 1", got)
	}
	pendingRes := hostResourceID("agent-pending")
	pendingKey := canonicalDiscreteStateStateID(pendingRes, externalProbeUnavailableStateKey)
	m.mu.Lock()
	m.intentPending[pendingKey] = IntentPendingState{
		ResourceID:     pendingRes,
		Signal:         string(AlertIntentSignalAvailability),
		FirstMatchedAt: time.Now(),
	}
	m.mu.Unlock()

	// Global alert pause (!Enabled) must preserve firing external-probe alerts
	// (even across SyncExternalProbes calls) while dropping pending runs.
	cfg.Enabled = false
	m.UpdateConfig(cfg)
	m.SyncExternalProbes([]ExternalProbeSnapshot{snap})
	m.SyncExternalProbes(nil)
	if got := activeExternalProbeAlerts(m); len(got) != 1 {
		t.Fatalf("global pause cleared firing external-probe alert: %+v", got)
	}
	m.mu.RLock()
	_, stillPending := m.intentPending[pendingKey]
	m.mu.RUnlock()
	if stillPending {
		t.Fatal("expected global pause to clear pending external-probe intent")
	}

	// clearExternalProbeAlert must also clear pending intent alongside the alert.
	m.mu.Lock()
	m.intentPending[pendingKey] = IntentPendingState{
		ResourceID:     pendingRes,
		Signal:         string(AlertIntentSignalAvailability),
		FirstMatchedAt: time.Now(),
	}
	m.mu.Unlock()
	m.clearExternalProbeAlert("agent-pending")
	m.mu.RLock()
	_, stillPending = m.intentPending[pendingKey]
	m.mu.RUnlock()
	if stillPending {
		t.Fatal("expected clearExternalProbeAlert to clear pending intent")
	}
}
