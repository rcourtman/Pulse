package alerts

import (
	"testing"
	"time"

	"github.com/rcourtman/pulse-go-rewrite/internal/alerts/reducer"
	"github.com/rcourtman/pulse-go-rewrite/internal/models"
	"github.com/rcourtman/pulse-go-rewrite/internal/unifiedresources"
)

// Toggling a family or per-resource disable switch off and back on via
// UpdateConfig between polls must forget pending confirmation and sustained-for
// runs across all resource families while leaving independent recovery alerts
// (backup-age, snapshot-age) untouched under guest switches.
func TestUpdateConfigDropsPendingRunsAcrossResourceFamilies(t *testing.T) {
	t.Parallel()

	t.Run("node_offline_and_metrics", func(t *testing.T) {
		t.Parallel()
		m, clock := newMetricStatusTestManager(t)
		cfg := m.GetConfig()
		cfg.NodeDefaults = ThresholdConfig{CPU: &HysteresisThreshold{Trigger: 80, Clear: 70}}
		cfg.MetricTimeThresholds = map[string]map[string]int{"all": {"cpu": 120}}
		m.UpdateConfig(cfg)

		nodeOffline := models.Node{ID: "pve1-node1", Name: "node1", Instance: "pve1", Status: "offline"}
		nodeOnlineHot := models.Node{ID: "pve1-node2", Name: "node2", Instance: "pve1", Status: "online", CPU: 0.95}
		offlineID := canonicalConnectivityStateID(nodeOffline.ID)
		cpuID := canonicalMetricStateID(nodeOnlineHot.ID, "cpu")

		m.CheckNode(nodeOffline)
		m.CheckNode(nodeOffline)
		m.CheckNode(nodeOnlineHot)
		assertAlertMissing(t, m, offlineID)
		assertAlertMissing(t, m, cpuID)

		// Toggle DisableAllNodesOffline off and back on between polls: drops
		// pending offline confirmation (count=2 of 3) without dropping pending CPU run.
		cfg = m.GetConfig()
		cfg.DisableAllNodesOffline = true
		m.UpdateConfig(cfg)
		cfg.DisableAllNodesOffline = false
		m.UpdateConfig(cfg)

		clock.advance(120 * time.Second)
		m.CheckNode(nodeOffline)
		assertAlertMissing(t, m, offlineID)
		m.CheckNode(nodeOnlineHot)
		testRequireActiveAlert(t, m, cpuID)

		// Second poll after re-enable still stays pending; third completes fresh confirmation.
		m.CheckNode(nodeOffline)
		assertAlertMissing(t, m, offlineID)
		m.CheckNode(nodeOffline)
		testRequireActiveAlert(t, m, offlineID)

		// Start a fresh node CPU pending run, then toggle DisableAllNodes off/on.
		nodeOnlineHot2 := models.Node{ID: "pve1-node3", Name: "node3", Instance: "pve1", Status: "online", CPU: 0.95}
		cpuID2 := canonicalMetricStateID(nodeOnlineHot2.ID, "cpu")
		m.CheckNode(nodeOnlineHot2)
		assertAlertMissing(t, m, cpuID2)

		cfg = m.GetConfig()
		cfg.DisableAllNodes = true
		m.UpdateConfig(cfg)
		cfg.DisableAllNodes = false
		m.UpdateConfig(cfg)

		clock.advance(5 * time.Minute)
		m.CheckNode(nodeOnlineHot2)
		assertAlertMissing(t, m, cpuID2)
	})

	t.Run("pbs_and_pmg_offline_between_polls", func(t *testing.T) {
		t.Parallel()
		m := newTestManager(t)
		pbs := offlinePendingPBSSample("pbs-toggle-1", false, 0, 0)
		pmg := offlinePendingPMGSample("pmg-toggle-1", false)
		pbsID := canonicalConnectivityStateID(pbs.ID)
		pmgID := canonicalConnectivityStateID(pmg.ID)

		// Two offline observations each (count=2 of 3 required confirmations).
		m.CheckPBS(pbs)
		m.CheckPBS(pbs)
		m.CheckPMG(pmg)
		m.CheckPMG(pmg)
		assertAlertMissing(t, m, pbsID)
		assertAlertMissing(t, m, pmgID)

		cfg := m.GetConfig()
		cfg.DisableAllPBSOffline = true
		cfg.DisableAllPMGOffline = true
		m.UpdateConfig(cfg)
		cfg.DisableAllPBSOffline = false
		cfg.DisableAllPMGOffline = false
		m.UpdateConfig(cfg)

		// First two polls after re-enable must not fire from stale count=2.
		for i := 0; i < 2; i++ {
			m.CheckPBS(pbs)
			m.CheckPMG(pmg)
			assertAlertMissing(t, m, pbsID)
			assertAlertMissing(t, m, pmgID)
		}

		// Third poll completes fresh confirmation.
		m.CheckPBS(pbs)
		m.CheckPMG(pmg)
		testRequireActiveAlert(t, m, pbsID)
		testRequireActiveAlert(t, m, pmgID)
	})

	t.Run("storage_and_guest_override_between_polls", func(t *testing.T) {
		t.Parallel()
		m, clock := newMetricStatusTestManager(t)
		cfg := m.GetConfig()
		cfg.StorageDefault = HysteresisThreshold{Trigger: 80, Clear: 70}
		cfg.GuestDefaults = ThresholdConfig{
			CPU:  &HysteresisThreshold{Trigger: 80, Clear: 70},
			Disk: &HysteresisThreshold{Trigger: 80, Clear: 70},
		}
		cfg.MetricTimeThresholds = map[string]map[string]int{"all": {"usage": 120, "cpu": 120, "disk": 120}}
		m.UpdateConfig(cfg)

		storage := models.Storage{ID: "pve1-node1-local", Name: "local", Node: "node1", Instance: "pve1", Status: "available", Total: 1000, Used: 920, Free: 80, Usage: 92, Active: true, Enabled: true}
		storageAlertID := canonicalMetricStateID(storage.ID, "usage")
		m.CheckStorage(storage)
		assertAlertMissing(t, m, storageAlertID)
		m.mu.RLock()
		_, storagePendingBefore := m.core.Incident(storage.ID, canonicalMetricSpecID(storage.ID, "usage"))
		m.mu.RUnlock()
		if !storagePendingBefore {
			t.Fatal("expected pending storage usage run before DisableAllStorage toggle")
		}

		guest := offlinePendingGuestSample("homelab-pve1-210", "running", 95, 20, 95)
		_, _, diskKey := guestDiskIdentity(guest.Disks[0], 0)
		guestDiskID := guest.ID + "-disk-" + diskKey
		guestCPUAlert := canonicalMetricStateID(guest.ID, "cpu")
		guestDiskAlert := canonicalMetricStateID(guestDiskID, "disk")
		m.CheckGuest(guest, guest.Instance)
		assertAlertMissing(t, m, guestCPUAlert)
		assertAlertMissing(t, m, guestDiskAlert)

		cfg = m.GetConfig()
		cfg.DisableAllStorage = true
		cfg.Overrides[guest.ID] = ThresholdConfig{Disabled: true}
		m.UpdateConfig(cfg)
		cfg.DisableAllStorage = false
		delete(cfg.Overrides, guest.ID)
		m.UpdateConfig(cfg)

		clock.advance(5 * time.Minute)
		m.CheckStorage(storage)
		m.CheckGuest(guest, guest.Instance)
		assertAlertMissing(t, m, storageAlertID)
		assertAlertMissing(t, m, guestCPUAlert)
		assertAlertMissing(t, m, guestDiskAlert)
	})

	t.Run("disable_all_guests_drops_guest_metric_but_keeps_backup_and_snapshot_pending", func(t *testing.T) {
		t.Parallel()
		m, clock := newMetricStatusTestManager(t)
		cfg := m.GetConfig()
		cfg.GuestDefaults = ThresholdConfig{CPU: &HysteresisThreshold{Trigger: 80, Clear: 70}}
		cfg.MetricTimeThresholds = map[string]map[string]int{"all": {"cpu": 120}}
		cfg.BackupDefaults = BackupAlertConfig{Enabled: true, WarningDays: 1, CriticalDays: 3}
		cfg.SnapshotDefaults = SnapshotAlertConfig{Enabled: true, WarningDays: 1, CriticalDays: 3}
		m.UpdateConfig(cfg)

		guest := offlinePendingGuestSample("pve1:node1:310", "running", 95, 20, 20)
		cpuID := canonicalMetricStateID(guest.ID, "cpu")
		backupSpec := guest.ID + "-backup-age"
		snapSpec := guest.ID + "/snapshot:snap-310"

		m.CheckGuest(guest, "pve1")
		assertAlertMissing(t, m, cpuID)

		// Seed pending backup-age and snapshot-age reducer confirmations on the guest.
		m.mu.Lock()
		m.core.ApplyDiscrete(reducer.DiscreteSignal{
			ResourceID:   guest.ID,
			ResourceType: "vm",
			Key:          backupSpec,
			Matched:      true,
			ObservedAt:   clock.now,
		}, reducer.DiscreteRule{Confirmations: 2})
		m.core.ApplyDiscrete(reducer.DiscreteSignal{
			ResourceID:   guest.ID,
			ResourceType: "vm",
			Key:          snapSpec,
			Matched:      true,
			ObservedAt:   clock.now,
		}, reducer.DiscreteRule{Confirmations: 2})
		m.mu.Unlock()

		// Toggle DisableAllGuests off and back on: drops guest CPU run only.
		cfg = m.GetConfig()
		cfg.DisableAllGuests = true
		m.UpdateConfig(cfg)
		cfg.DisableAllGuests = false
		m.UpdateConfig(cfg)

		m.mu.RLock()
		_, cpuPending := m.core.Incident(guest.ID, canonicalMetricSpecID(guest.ID, "cpu"))
		_, backupPending := m.core.Incident(guest.ID, backupSpec)
		_, snapPending := m.core.Incident(guest.ID, snapSpec)
		m.mu.RUnlock()
		if cpuPending {
			t.Fatal("expected DisableAllGuests to drop pending guest CPU run")
		}
		if !backupPending {
			t.Fatal("expected DisableAllGuests to preserve pending backup-age run")
		}
		if !snapPending {
			t.Fatal("expected DisableAllGuests to preserve pending snapshot-age run")
		}

		// Disabling backup and snapshot alerts drops their pending runs.
		cfg = m.GetConfig()
		cfg.BackupDefaults.Enabled = false
		cfg.SnapshotDefaults.Enabled = false
		m.UpdateConfig(cfg)

		m.mu.RLock()
		_, backupPending = m.core.Incident(guest.ID, backupSpec)
		_, snapPending = m.core.Incident(guest.ID, snapSpec)
		m.mu.RUnlock()
		if backupPending || snapPending {
			t.Fatalf("expected disabled recovery switches to drop pending runs: backup=%v snap=%v", backupPending, snapPending)
		}
	})
}

// TrueNAS systems and VMware hosts share the coarse unified ResourceTypeAgent
// fallback key with Host Agents, so DisableAllAgents must NOT drop their
// pending runs while DisableAllTrueNAS / DisableAllVMware / DisableAllKubernetes
// must drop their own pending runs immediately on UpdateConfig.
func TestUpdateConfigDisableAllAgentsIsolatesTrueNASAndVMwarePendingRuns(t *testing.T) {
	t.Parallel()
	m, clock := newMetricStatusTestManager(t)
	now := clock.now

	cfg := m.GetConfig()
	cfg.AgentDefaults = ThresholdConfig{CPU: &HysteresisThreshold{Trigger: 80, Clear: 70}}
	cfg.TrueNASDefaults = ThresholdConfig{CPU: &HysteresisThreshold{Trigger: 80, Clear: 70}}
	cfg.VMwareDefaults = ThresholdConfig{CPU: &HysteresisThreshold{Trigger: 80, Clear: 70}}
	cfg.KubernetesDefaults = ThresholdConfig{Memory: &HysteresisThreshold{Trigger: 85, Clear: 75}}
	cfg.MetricTimeThresholds = map[string]map[string]int{"all": {"cpu": 120, "memory": 120}}
	m.UpdateConfig(cfg)

	host := models.Host{ID: "linux-iso-1", Hostname: "linux-iso-1", Status: "online", CPUUsage: 95, LastSeen: now}
	truenas := unifiedresources.Resource{
		ID:      "agent:truenas-iso-1",
		Type:    unifiedresources.ResourceTypeAgent,
		Name:    "truenas-iso-1",
		Status:  unifiedresources.StatusOnline,
		Sources: []unifiedresources.DataSource{unifiedresources.SourceTrueNAS},
		TrueNAS: &unifiedresources.TrueNASData{Hostname: "truenas-iso-1"},
		Metrics: &unifiedresources.ResourceMetrics{CPU: &unifiedresources.MetricValue{Percent: 95}},
	}
	vmware := unifiedresources.Resource{
		ID:      "vmware:vc-iso:host:host-1",
		Type:    unifiedresources.ResourceTypeAgent,
		Name:    "esxi-iso-1",
		Status:  unifiedresources.StatusOnline,
		Sources: []unifiedresources.DataSource{unifiedresources.SourceVMware},
		VMware:  &unifiedresources.VMwareData{ConnectionName: "Lab vCenter", EntityType: "host"},
		Metrics: &unifiedresources.ResourceMetrics{CPU: &unifiedresources.MetricValue{Percent: 94}},
	}
	k8sNode := unifiedresources.Resource{
		ID:         "k8s:prod/node:worker-iso-1",
		Type:       unifiedresources.ResourceTypeK8sNode,
		Name:       "worker-iso-1",
		Status:     unifiedresources.StatusOnline,
		Sources:    []unifiedresources.DataSource{unifiedresources.SourceK8s},
		Kubernetes: &unifiedresources.K8sData{ClusterName: "prod", NodeName: "worker-iso-1"},
		Metrics:    &unifiedresources.ResourceMetrics{Memory: &unifiedresources.MetricValue{Percent: 92}},
	}

	m.CheckHost(host)
	m.CheckUnifiedResourceMetrics([]unifiedresources.Resource{truenas, vmware, k8sNode})

	// DisableAllAgents must drop ONLY the host-agent pending run, never TrueNAS,
	// VMware, or Kubernetes.
	cfg = m.GetConfig()
	cfg.DisableAllAgents = true
	m.UpdateConfig(cfg)

	m.mu.RLock()
	_, hostPending := m.core.Incident(hostResourceID(host.ID), canonicalMetricSpecID(hostResourceID(host.ID), "cpu"))
	_, truenasPending := m.core.Incident(truenas.ID, canonicalMetricSpecID(truenas.ID, "cpu"))
	_, vmwarePending := m.core.Incident(vmware.ID, canonicalMetricSpecID(vmware.ID, "cpu"))
	_, k8sPending := m.core.Incident(k8sNode.ID, canonicalMetricSpecID(k8sNode.ID, "memory"))
	m.mu.RUnlock()

	if hostPending {
		t.Fatal("expected DisableAllAgents to drop pending host-agent CPU run")
	}
	if !truenasPending {
		t.Fatal("DisableAllAgents wrongly dropped pending TrueNAS system CPU run")
	}
	if !vmwarePending {
		t.Fatal("DisableAllAgents wrongly dropped pending VMware host CPU run")
	}
	if !k8sPending {
		t.Fatal("DisableAllAgents wrongly dropped pending Kubernetes node memory run")
	}

	// Now each modern platform's own disable switch must drop its pending run.
	cfg = m.GetConfig()
	cfg.DisableAllAgents = false
	cfg.DisableAllTrueNAS = true
	cfg.DisableAllVMware = true
	cfg.DisableAllKubernetes = true
	m.UpdateConfig(cfg)

	m.mu.RLock()
	_, truenasPending = m.core.Incident(truenas.ID, canonicalMetricSpecID(truenas.ID, "cpu"))
	_, vmwarePending = m.core.Incident(vmware.ID, canonicalMetricSpecID(vmware.ID, "cpu"))
	_, k8sPending = m.core.Incident(k8sNode.ID, canonicalMetricSpecID(k8sNode.ID, "memory"))
	m.mu.RUnlock()

	if truenasPending || vmwarePending || k8sPending {
		t.Fatalf("expected platform disable switches to drop pending runs: truenas=%v vmware=%v k8s=%v",
			truenasPending, vmwarePending, k8sPending)
	}
}

func TestUpdateConfigDropsDisabledConnectionDegradedPendingRuns(t *testing.T) {
	t.Parallel()
	m := newTestManager(t)
	cfg := m.GetConfig()
	cfg.Enabled = true
	cfg.ActivationState = ActivationActive
	m.UpdateConfig(cfg)

	pve := ConnectionSnapshot{
		ID:      "pve:lab-1",
		Name:    "lab-1",
		Type:    ConnectionTypePVE,
		State:   ConnectionStateUnreachable,
		Enabled: true,
	}
	pbs := ConnectionSnapshot{
		ID:               "pbs:backup-main",
		PolicyResourceID: "pbs-backup-main",
		Name:             "backup-main",
		Type:             ConnectionTypePBS,
		State:            ConnectionStateUnreachable,
		Enabled:          true,
	}
	truenas := ConnectionSnapshot{
		ID:      "truenas:nas-1",
		Name:    "nas-1",
		Type:    ConnectionTypeTrueNAS,
		State:   ConnectionStateUnreachable,
		Enabled: true,
	}
	kept := ConnectionSnapshot{
		ID:      "vmware:vc-1",
		Name:    "vc-1",
		Type:    ConnectionTypeVMware,
		State:   ConnectionStateUnreachable,
		Enabled: true,
	}

	// Two observations each (2 of 3 required confirmations).
	for range 2 {
		m.CheckConnection(pve)
		m.CheckConnection(pbs)
		m.CheckConnection(truenas)
		m.CheckConnection(kept)
	}

	pveKey := canonicalDiscreteStateStateID(pve.ID, connectionDegradedStateKey)
	pbsKey := canonicalDiscreteStateStateID(pbs.ID, connectionDegradedStateKey)
	truenasKey := canonicalDiscreteStateStateID(truenas.ID, connectionDegradedStateKey)
	keptKey := canonicalDiscreteStateStateID(kept.ID, connectionDegradedStateKey)

	// Seed an explicit offline intent pending entry for the PVE connection too.
	m.mu.Lock()
	m.intentPending[pveKey] = IntentPendingState{
		ResourceID:     pve.ID,
		ResourceType:   "connection",
		Signal:         string(AlertIntentSignalOffline),
		FirstMatchedAt: time.Now().Add(-time.Minute),
		LastObservedAt: time.Now(),
	}
	m.mu.Unlock()

	// Disable PVE offline, PBS via its PolicyResourceID override, and TrueNAS globally,
	// then re-enable before the next poll.
	cfg = m.GetConfig()
	cfg.DisableAllNodesOffline = true
	cfg.DisableAllTrueNAS = true
	if cfg.Overrides == nil {
		cfg.Overrides = make(map[string]ThresholdConfig)
	}
	cfg.Overrides[pbs.PolicyResourceID] = ThresholdConfig{DisableConnectivity: true}
	m.UpdateConfig(cfg)

	cfg.DisableAllNodesOffline = false
	cfg.DisableAllTrueNAS = false
	delete(cfg.Overrides, pbs.PolicyResourceID)
	m.UpdateConfig(cfg)

	m.mu.RLock()
	_, pveIntentStillPending := m.intentPending[pveKey]
	m.mu.RUnlock()
	if pveIntentStillPending {
		t.Fatal("expected DisableAllNodesOffline toggle to drop pending connection-degraded intent grace")
	}

	// On the next poll, kept (vmware) fires on its 3rd observation, while the
	// three disabled-then-reenabled connections start fresh at count 1 of 3.
	m.CheckConnection(pve)
	m.CheckConnection(pbs)
	m.CheckConnection(truenas)
	m.CheckConnection(kept)

	testRequireActiveAlert(t, m, keptKey)
	assertAlertMissing(t, m, pveKey)
	assertAlertMissing(t, m, pbsKey)
	assertAlertMissing(t, m, truenasKey)

	// Two more polls complete fresh 3-poll confirmation for the three reset connections.
	m.CheckConnection(pve)
	m.CheckConnection(pbs)
	m.CheckConnection(truenas)
	assertAlertMissing(t, m, pveKey)
	assertAlertMissing(t, m, pbsKey)
	assertAlertMissing(t, m, truenasKey)

	m.CheckConnection(pve)
	m.CheckConnection(pbs)
	m.CheckConnection(truenas)
	testRequireActiveAlert(t, m, pveKey)
	testRequireActiveAlert(t, m, pbsKey)
	testRequireActiveAlert(t, m, truenasKey)
}
