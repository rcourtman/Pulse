package alerts

import (
	"testing"
	"time"

	"github.com/rcourtman/pulse-go-rewrite/internal/models"
	"github.com/rcourtman/pulse-go-rewrite/internal/storagehealth"
	"github.com/rcourtman/pulse-go-rewrite/internal/unifiedresources"
)

func TestSyncUnifiedResourceIncidentsRespectsAllFamilySwitchesMutesAndOverrides(t *testing.T) {
	t.Parallel()
	m := newTestManager(t)
	cfg := unifiedEvalBaseConfig()
	configureUnifiedEvalManager(t, m, cfg)
	now := time.Now().UTC()

	vmRes := unifiedresources.Resource{
		ID:      "pve1:node1:101",
		Type:    unifiedresources.ResourceTypeVM,
		Name:    "db-vm",
		Proxmox: &unifiedresources.ProxmoxData{Instance: "pve1", NodeName: "node1", VMID: 101},
		Sources: []unifiedresources.DataSource{unifiedresources.SourceProxmox, unifiedresources.SourceAvailability},
		Availability: &unifiedresources.AvailabilityData{
			TargetID: "vm-http", Enabled: true, FailureThreshold: 1, ConsecutiveFailures: 2,
		},
		Incidents: []unifiedresources.ResourceIncident{
			{
				Provider: "proxmox", NativeID: "vm-101-halt", Code: unifiedresources.VMHaltedIncidentCode,
				Severity: storagehealth.RiskCritical, Summary: "VM halted due to I/O error", StartedAt: now.Add(-time.Hour),
			},
			{
				Provider: string(unifiedresources.SourceAvailability), NativeID: "vm-http", Code: "availability_unreachable",
				Severity: storagehealth.RiskCritical, Source: "availability", Summary: "VM HTTP unreachable", StartedAt: now.Add(-time.Hour),
			},
		},
	}
	agentRes := unifiedresources.Resource{
		ID:      "agent:host-1",
		Type:    unifiedresources.ResourceTypeAgent,
		Name:    "host-1",
		Sources: []unifiedresources.DataSource{unifiedresources.SourceAgent},
		Incidents: []unifiedresources.ResourceIncident{{
			Provider: "agent", NativeID: "raid-1", Code: "agent_health_error",
			Severity: storagehealth.RiskCritical, Summary: "Agent health incident", StartedAt: now.Add(-time.Hour),
		}},
	}
	dockerRes := unifiedresources.Resource{
		ID:      "docker:dhost-1/cid-1",
		Type:    unifiedresources.ResourceTypeAppContainer,
		Name:    "ephemeral-worker",
		Sources: []unifiedresources.DataSource{unifiedresources.SourceDocker, unifiedresources.SourceAvailability},
		Docker:  &unifiedresources.DockerData{HostSourceID: "dhost-1", ContainerID: "cid-1"},
		Availability: &unifiedresources.AvailabilityData{
			TargetID: "docker-http", Enabled: true, FailureThreshold: 1, ConsecutiveFailures: 2,
		},
		Incidents: []unifiedresources.ResourceIncident{
			{
				Provider: "docker", NativeID: "oom-1", Code: "container_oom",
				Severity: storagehealth.RiskCritical, Summary: "Container OOM killed", StartedAt: now.Add(-time.Hour),
			},
			{
				Provider: string(unifiedresources.SourceAvailability), NativeID: "docker-http", Code: "availability_unreachable",
				Severity: storagehealth.RiskCritical, Source: "availability", Summary: "Container HTTP unreachable", StartedAt: now.Add(-time.Hour),
			},
		},
	}
	truenasAppRes := unifiedresources.Resource{
		ID:      "truenas:nas1:app:plex",
		Type:    unifiedresources.ResourceTypeAppContainer,
		Name:    "plex",
		Sources: []unifiedresources.DataSource{unifiedresources.SourceTrueNAS},
		TrueNAS: &unifiedresources.TrueNASData{Hostname: "nas1"},
		Incidents: []unifiedresources.ResourceIncident{{
			Provider: "truenas", NativeID: "app-plex", Code: "truenas_app_crashed",
			Severity: storagehealth.RiskWarning, Summary: "TrueNAS app crashed", StartedAt: now.Add(-time.Hour),
		}},
	}
	resources := []unifiedresources.Resource{vmRes, agentRes, dockerRes, truenasAppRes}
	m.SyncUnifiedResourceIncidents(resources)

	vmHaltID := unifiedIncidentAlertID(vmRes, vmRes.Incidents[0])
	vmAvailID := unifiedIncidentAlertID(vmRes, vmRes.Incidents[1])
	agentID := unifiedIncidentAlertID(agentRes, agentRes.Incidents[0])
	dockerID := unifiedIncidentAlertID(dockerRes, dockerRes.Incidents[0])
	dockerAvailID := unifiedIncidentAlertID(dockerRes, dockerRes.Incidents[1])
	truenasAppID := unifiedIncidentAlertID(truenasAppRes, truenasAppRes.Incidents[0])

	for _, id := range []string{vmHaltID, vmAvailID, agentID, dockerID, dockerAvailID, truenasAppID} {
		assertAlertPresent(t, m, id)
	}

	// Global family switches must suppress matching provider incidents on both
	// UpdateConfig and subsequent SyncUnifiedResourceIncidents calls without
	// suppressing independent availability check alerts.
	cfg = m.GetConfig()
	cfg.DisableAllGuests = true
	cfg.DisableAllAgents = true
	cfg.DisableAllDockerContainers = true
	cfg.DisableAllTrueNAS = true
	m.UpdateConfig(cfg)
	m.SyncUnifiedResourceIncidents(resources)

	for _, id := range []string{vmHaltID, agentID, dockerID, truenasAppID} {
		assertAlertMissing(t, m, id)
	}
	assertAlertPresent(t, m, vmAvailID)
	assertAlertPresent(t, m, dockerAvailID)

	// Re-enabling family switches restores all four provider incidents.
	cfg.DisableAllGuests = false
	cfg.DisableAllAgents = false
	cfg.DisableAllDockerContainers = false
	cfg.DisableAllTrueNAS = false
	m.UpdateConfig(cfg)
	m.SyncUnifiedResourceIncidents(resources)
	for _, id := range []string{vmHaltID, agentID, dockerID, truenasAppID} {
		assertAlertPresent(t, m, id)
	}

	// Docker container host mute suppresses the Docker incident without touching
	// the independent availability check on that container.
	cfg = m.GetConfig()
	cfg.DockerMutedContainerHosts = map[string]bool{"dhost-1": true}
	m.UpdateConfig(cfg)
	m.SyncUnifiedResourceIncidents(resources)
	assertAlertMissing(t, m, dockerID)
	assertAlertPresent(t, m, dockerAvailID)

	// Docker ignored prefix suppresses the Docker incident too.
	cfg.DockerMutedContainerHosts = nil
	cfg.DockerIgnoredContainerPrefixes = []string{"ephemeral-*"}
	m.UpdateConfig(cfg)
	m.SyncUnifiedResourceIncidents(resources)
	assertAlertMissing(t, m, dockerID)
	assertAlertPresent(t, m, dockerAvailID)

	// Alias-aware per-resource disabled overrides suppress VM (clustered key),
	// host agent (raw host ID), and Docker container (stable host/name key).
	cfg.DockerIgnoredContainerPrefixes = nil
	cfg.Overrides = map[string]ThresholdConfig{
		"guest:pve1:101":                  {Disabled: true},
		"host-1":                          {Disabled: true},
		"docker:dhost-1/ephemeral-worker": {Disabled: true},
	}
	m.UpdateConfig(cfg)
	m.SyncUnifiedResourceIncidents(resources)
	for _, id := range []string{vmHaltID, vmAvailID, agentID, dockerID, dockerAvailID} {
		assertAlertMissing(t, m, id)
	}
}

func TestSyncUnifiedResourceIncidentsClearsPendingConfirmationsWhenDisabled(t *testing.T) {
	t.Parallel()
	m := newTestManager(t)
	cfg := unifiedEvalBaseConfig()
	configureUnifiedEvalManager(t, m, cfg)

	clock := time.Date(2026, 12, 29, 10, 0, 0, 0, time.UTC)
	m.mu.Lock()
	m.now = func() time.Time { return clock }
	m.mu.Unlock()

	buildResource := func(startedAt time.Time) []unifiedresources.Resource {
		return []unifiedresources.Resource{{
			ID:      "pve1:node1:102",
			Type:    unifiedresources.ResourceTypeVM,
			Name:    "app-vm",
			Proxmox: &unifiedresources.ProxmoxData{Instance: "pve1", NodeName: "node1", VMID: 102},
			Sources: []unifiedresources.DataSource{unifiedresources.SourceProxmox},
			Incidents: []unifiedresources.ResourceIncident{{
				Provider: "proxmox", NativeID: "vm-102-halt", Code: unifiedresources.VMHaltedIncidentCode,
				Severity: storagehealth.RiskCritical, Summary: "VM halted", StartedAt: startedAt,
				ConfirmationsRequired: 2,
			}},
		}}
	}

	firstPollTime := clock
	m.SyncUnifiedResourceIncidents(buildResource(firstPollTime))
	alertID := unifiedIncidentAlertID(buildResource(firstPollTime)[0], buildResource(firstPollTime)[0].Incidents[0])
	assertAlertMissing(t, m, alertID)

	// Disabling guest alerts must discard the 1/2 pending confirmation and its
	// stale FirstSeen timestamp.
	cfg = m.GetConfig()
	cfg.DisableAllGuests = true
	m.UpdateConfig(cfg)
	clock = clock.Add(15 * time.Minute)
	m.SyncUnifiedResourceIncidents(buildResource(clock))
	assertAlertMissing(t, m, alertID)

	// Re-enabling hours later must require a full 2-poll confirmation and record
	// the fresh StartTime rather than firing immediately on poll 1.
	cfg.DisableAllGuests = false
	m.UpdateConfig(cfg)
	clock = clock.Add(2 * time.Hour)
	freshStart := clock
	m.SyncUnifiedResourceIncidents(buildResource(freshStart))
	assertAlertMissing(t, m, alertID)

	clock = clock.Add(time.Minute)
	m.SyncUnifiedResourceIncidents(buildResource(clock))
	alert := testRequireActiveAlert(t, m, alertID)
	if !alert.StartTime.Equal(freshStart) {
		t.Fatalf("StartTime = %v, want fresh confirmation start %v (stale first-seen leaked across disable)", alert.StartTime, freshStart)
	}
}

func TestUnobservedMetricsClearDisabledThresholdsAcrossEvaluators(t *testing.T) {
	t.Parallel()

	t.Run("CheckNode clears disabled memory alert while memory reading is unavailable", func(t *testing.T) {
		m := newTestManager(t)
		cfg := unifiedEvalBaseConfig()
		cfg.NodeDefaults.Memory = &HysteresisThreshold{Trigger: 80, Clear: 75}
		configureUnifiedEvalManager(t, m, cfg)

		node := models.Node{
			ID:       "pve1-node1",
			Name:     "node1",
			Instance: "pve1",
			Status:   "online",
			Memory:   models.Memory{Total: 16 << 30, Used: 14 << 30, Free: 2 << 30, Usage: 88},
		}
		m.CheckNode(node)
		memID := canonicalMetricStateID(node.ID, "memory")
		assertAlertPresent(t, m, memID)

		// Unavailable memory with enabled threshold keeps the alert open.
		node.Memory = models.UnavailableMemory(16 << 30)
		m.CheckNode(node)
		assertAlertPresent(t, m, memID)

		// Disabling memory threshold directly clears the alert even without a reading.
		m.mu.Lock()
		m.config.NodeDefaults.Memory = nil
		m.mu.Unlock()
		m.CheckNode(node)
		assertAlertMissing(t, m, memID)
	})

	t.Run("CheckGuest clears disabled memory and disk alerts while readings are unavailable", func(t *testing.T) {
		m := newTestManager(t)
		cfg := unifiedEvalBaseConfig()
		cfg.GuestDefaults.Memory = &HysteresisThreshold{Trigger: 80, Clear: 75}
		cfg.GuestDefaults.Disk = &HysteresisThreshold{Trigger: 80, Clear: 75}
		configureUnifiedEvalManager(t, m, cfg)

		vm := models.VM{
			ID:       "pve1:node1:201",
			Name:     "worker-201",
			Node:     "node1",
			Instance: "pve1",
			Status:   "running",
			Memory:   models.Memory{Total: 8 << 30, Used: 7 << 30, Free: 1 << 30, Usage: 88},
			Disk:     models.Disk{Total: 100 << 30, Used: 90 << 30, Free: 10 << 30, Usage: 90},
		}
		m.CheckGuest(vm, "pve1")
		memID := canonicalMetricStateID(vm.ID, "memory")
		diskID := canonicalMetricStateID(vm.ID, "disk")
		assertAlertPresent(t, m, memID)
		assertAlertPresent(t, m, diskID)

		vm.Memory = models.UnavailableMemory(8 << 30)
		vm.DiskStatusReason = "no-agent"
		m.CheckGuest(vm, "pve1")
		assertAlertPresent(t, m, memID)
		assertAlertPresent(t, m, diskID)

		m.mu.Lock()
		m.config.GuestDefaults.Memory = nil
		m.config.GuestDefaults.Disk = nil
		m.mu.Unlock()
		m.CheckGuest(vm, "pve1")
		assertAlertMissing(t, m, memID)
		assertAlertMissing(t, m, diskID)
	})

	t.Run("CheckPBS clears disabled CPU and memory alerts while node metrics are unavailable", func(t *testing.T) {
		m := newTestManager(t)
		cfg := unifiedEvalBaseConfig()
		cfg.PBSDefaults.CPU = &HysteresisThreshold{Trigger: 80, Clear: 75}
		cfg.PBSDefaults.Memory = &HysteresisThreshold{Trigger: 80, Clear: 75}
		configureUnifiedEvalManager(t, m, cfg)

		pbs := models.PBSInstance{
			ID:     "pbs-main",
			Name:   "pbs-main",
			Host:   "pbs-main",
			Status: "online",
			CPU:    92,
			Memory: 91,
		}
		m.CheckPBS(pbs)
		cpuID := canonicalMetricStateID(pbs.ID, "cpu")
		memID := canonicalMetricStateID(pbs.ID, "memory")
		assertAlertPresent(t, m, cpuID)
		assertAlertPresent(t, m, memID)

		pbs.NodeMetricsUnavailable = true
		m.CheckPBS(pbs)
		assertAlertPresent(t, m, cpuID)
		assertAlertPresent(t, m, memID)

		m.mu.Lock()
		m.config.PBSDefaults.CPU = nil
		m.config.PBSDefaults.Memory = nil
		m.mu.Unlock()
		m.CheckPBS(pbs)
		assertAlertMissing(t, m, cpuID)
		assertAlertMissing(t, m, memID)
	})

	t.Run("CheckUnifiedResource respects DisableAllGuests for vm inputs", func(t *testing.T) {
		m := newTestManager(t)
		cfg := unifiedEvalBaseConfig()
		configureUnifiedEvalManager(t, m, cfg)

		input := &UnifiedResourceInput{
			ID: "pve1:node1:301", Type: "vm", Name: "vm-301", Node: "node1", Instance: "pve1",
			CPU: &UnifiedResourceMetric{Percent: 95},
		}
		m.CheckUnifiedResource(input)
		cpuID := canonicalMetricStateID(input.ID, "cpu")
		assertAlertPresent(t, m, cpuID)

		m.mu.Lock()
		m.config.DisableAllGuests = true
		m.mu.Unlock()
		m.CheckUnifiedResource(input)
		assertAlertMissing(t, m, cpuID)
	})
}

func TestReevaluateGuestAlertRespectsDisabledAndNoRecoveryBand(t *testing.T) {
	t.Parallel()

	t.Run("clears active metric alerts when guest override is disabled", func(t *testing.T) {
		m := newTestManager(t)
		m.mu.Lock()
		m.config.Enabled = true
		m.config.GuestDefaults.CPU = &HysteresisThreshold{Trigger: 80, Clear: 75}
		m.config.Overrides["guest-disabled"] = ThresholdConfig{Disabled: true}
		m.activeAlerts["guest-disabled-cpu"] = &Alert{
			ID: "guest-disabled-cpu", ResourceID: "guest-disabled", Type: "cpu", Value: 95,
		}
		m.mu.Unlock()

		m.ReevaluateGuestAlert(nil, "guest-disabled")
		assertAlertMissing(t, m, "guest-disabled-cpu")
	})

	t.Run("keeps alert at exact trigger when no recovery band exists", func(t *testing.T) {
		m := newTestManager(t)
		m.mu.Lock()
		m.config.Enabled = true
		m.config.GuestDefaults.CPU = &HysteresisThreshold{Trigger: 80, Clear: 0}
		m.config.GuestDefaults.Memory = &HysteresisThreshold{Trigger: 70, Clear: 75}
		m.activeAlerts["guest-band-cpu"] = &Alert{
			ID: "guest-band-cpu", ResourceID: "guest-band", Type: "cpu", Value: 80,
		}
		m.activeAlerts["guest-band-memory"] = &Alert{
			ID: "guest-band-memory", ResourceID: "guest-band", Type: "memory", Value: 72,
		}
		m.mu.Unlock()

		m.ReevaluateGuestAlert(nil, "guest-band")
		assertAlertPresent(t, m, "guest-band-cpu")
		assertAlertPresent(t, m, "guest-band-memory")
	})

	t.Run("preserves forecast-origin capacity alert below static trigger", func(t *testing.T) {
		m := newTestManager(t)
		m.mu.Lock()
		m.config.Enabled = true
		m.config.GuestDefaults.Disk = &HysteresisThreshold{Trigger: 90, Clear: 85}
		m.activeAlerts["guest-fc-disk"] = &Alert{
			ID: "guest-fc-disk", ResourceID: "guest-fc", Type: "disk", Value: 72,
			Metadata: map[string]interface{}{capacityAlertOriginKey: capacityAlertOriginForecast},
		}
		m.mu.Unlock()

		m.ReevaluateGuestAlert(nil, "guest-fc")
		assertAlertPresent(t, m, "guest-fc-disk")
	})
}

func TestNodeAndDockerCleanupsPreserveIndependentAlerts(t *testing.T) {
	t.Parallel()
	m := newTestManager(t)

	legacyConnID := canonicalDiscreteStateStateID("pve:lab", connectionDegradedStateKey)
	snapID := "snapshot-age-pve1:node1:100:daily"
	availID := "avail-node-check"
	dockerReqID := "docker:orphan-host::requested-down"
	dockerPkgID := "docker:orphan-host::package-updates"
	dockerAvailID := "docker:orphan-host::avail"
	dockerRealID := "docker-host-offline-real-orphan"

	m.mu.Lock()
	m.activeAlerts[legacyConnID] = &Alert{
		ID: legacyConnID, Type: connectionDegradedAlertType, ResourceID: "pve:lab",
		Metadata: map[string]interface{}{"resourceType": "connection", "connectionType": "pve"},
	}
	m.activeAlerts[snapID] = &Alert{
		ID: snapID, Type: "snapshot-age", ResourceID: "pve1:gone-node:100", Node: "gone-node",
		Metadata: map[string]interface{}{"resourceType": "vm"},
	}
	m.activeAlerts[availID] = &Alert{
		ID: availID, Type: "resource-incident", ResourceID: "pve1:gone-node:100", Node: "gone-node",
		Metadata: map[string]interface{}{"incidentProvider": string(unifiedresources.SourceAvailability), "incidentNativeID": "chk-1"},
	}
	m.activeAlerts[dockerReqID] = &Alert{
		ID: dockerReqID, Type: RequestedDownAlertType, ResourceID: "docker:orphan-host",
	}
	m.activeAlerts[dockerPkgID] = &Alert{
		ID: dockerPkgID, Type: packageUpdateAlert, ResourceID: "docker:orphan-host",
	}
	m.activeAlerts[dockerAvailID] = &Alert{
		ID: dockerAvailID, Type: "resource-incident", ResourceID: "docker:orphan-host",
		Metadata: map[string]interface{}{"incidentProvider": string(unifiedresources.SourceAvailability), "incidentNativeID": "chk-2"},
	}
	m.mu.Unlock()

	m.CleanupAlertsForNodes(map[string]bool{"pve1": true})
	for _, id := range []string{legacyConnID, snapID, availID} {
		assertAlertPresent(t, m, id)
	}

	if m.HasDockerAlertCleanupCandidates() {
		t.Fatal("HasDockerAlertCleanupCandidates() = true when only independent alerts exist on docker host")
	}
	if hosts := m.OrphanedDockerAlertHosts(nil); len(hosts) != 0 {
		t.Fatalf("OrphanedDockerAlertHosts() = %+v, want empty when only independent alerts exist", hosts)
	}

	m.mu.Lock()
	m.activeAlerts[dockerRealID] = &Alert{
		ID: dockerRealID, Type: "docker-host-offline", ResourceID: "docker:real-orphan",
		ResourceName: "real-orphan", Node: "real-orphan",
	}
	m.mu.Unlock()

	if !m.HasDockerAlertCleanupCandidates() {
		t.Fatal("HasDockerAlertCleanupCandidates() = false when an ordinary docker-host-offline alert exists")
	}
	hosts := m.OrphanedDockerAlertHosts(nil)
	if len(hosts) != 1 || hosts[0].ID != "real-orphan" {
		t.Fatalf("OrphanedDockerAlertHosts() = %+v, want only real-orphan", hosts)
	}
}
