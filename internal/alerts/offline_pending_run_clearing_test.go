package alerts

import (
	"testing"
	"time"

	alertspecs "github.com/rcourtman/pulse-go-rewrite/internal/alerts/specs"
	"github.com/rcourtman/pulse-go-rewrite/internal/models"
)

func offlinePendingGuestSample(id, status string, cpu, mem, disk float64) models.VM {
	return models.VM{
		ID:       id,
		VMID:     101,
		Name:     "app-vm",
		Node:     "pve1",
		Instance: "homelab",
		Status:   status,
		CPU:      cpu / 100.0,
		Memory:   models.Memory{Total: 1000, Used: int64(mem * 10), Usage: mem},
		Disk:     models.Disk{Total: 1000, Used: int64(disk * 10), Usage: disk},
		Disks: []models.Disk{
			{Mountpoint: "/", Device: "/dev/vda1", Total: 1000, Used: int64(disk * 10), Usage: disk},
		},
	}
}

func offlinePendingPBSSample(id string, online bool, cpu, mem float64) models.PBSInstance {
	status := "online"
	health := "healthy"
	if !online {
		status = "offline"
		health = "error"
	}
	return models.PBSInstance{
		ID:               id,
		Name:             "pbs-main",
		Host:             "pbs.local",
		Status:           status,
		ConnectionHealth: health,
		CPU:              cpu,
		Memory:           mem,
	}
}

func offlinePendingPMGSample(id string, online bool) models.PMGInstance {
	status := "online"
	health := "healthy"
	if !online {
		status = "offline"
		health = "error"
	}
	return models.PMGInstance{
		ID:               id,
		Name:             "pmg-main",
		Host:             "pmg.local",
		Status:           status,
		ConnectionHealth: health,
	}
}

func TestCheckGuestNonRunningDropsPendingSustainedRuns(t *testing.T) {
	t.Parallel()

	for _, nonRunningStatus := range []string{"stopped", "paused", "suspended"} {
		t.Run(nonRunningStatus, func(t *testing.T) {
			t.Parallel()
			m, clock := newMetricStatusTestManager(t)
			const guestID = "homelab-pve1-101"
			m.mu.Lock()
			m.config.GuestDefaults = ThresholdConfig{
				CPU:    &HysteresisThreshold{Trigger: 80, Clear: 70},
				Memory: &HysteresisThreshold{Trigger: 85, Clear: 75},
				Disk:   &HysteresisThreshold{Trigger: 80, Clear: 70},
			}
			m.config.MetricTimeThresholds = map[string]map[string]int{
				"all": {"cpu": 120, "memory": 120, "disk": 120},
			}
			m.config.DisableAllGuestsOffline = true
			m.mu.Unlock()

			running := offlinePendingGuestSample(guestID, "running", 95, 90, 90)
			_, _, diskKey := guestDiskIdentity(running.Disks[0], 0)
			diskResourceID := guestID + "-disk-" + diskKey
			cpuID := canonicalMetricStateID(guestID, "cpu")
			memID := canonicalMetricStateID(guestID, "memory")
			diskID := canonicalMetricStateID(diskResourceID, "disk")

			// Start pending sustained-for runs while running.
			m.CheckGuest(running, running.Instance)
			assertAlertMissing(t, m, cpuID)
			assertAlertMissing(t, m, memID)
			assertAlertMissing(t, m, diskID)

			// Guest stops/pauses/suspends for 10 minutes.
			clock.advance(10 * time.Minute)
			m.CheckGuest(offlinePendingGuestSample(guestID, nonRunningStatus, 0, 0, 0), running.Instance)

			// Returning to running must start fresh sustained-for runs rather
			// than firing immediately on the first boot poll.
			clock.advance(30 * time.Second)
			m.CheckGuest(running, running.Instance)
			assertAlertMissing(t, m, cpuID)
			assertAlertMissing(t, m, memID)
			assertAlertMissing(t, m, diskID)

			clock.advance(119 * time.Second)
			m.CheckGuest(running, running.Instance)
			assertAlertMissing(t, m, cpuID)
			assertAlertMissing(t, m, memID)
			assertAlertMissing(t, m, diskID)

			clock.advance(time.Second)
			m.CheckGuest(running, running.Instance)
			testRequireActiveAlert(t, m, cpuID)
			testRequireActiveAlert(t, m, memID)
			testRequireActiveAlert(t, m, diskID)
		})
	}
}

func TestCheckGuestDisableAllGuestsOfflineForgetsPendingConfirmations(t *testing.T) {
	t.Parallel()
	m := newTestManager(t)
	const guestID = "homelab-pve1-102"
	stopped := offlinePendingGuestSample(guestID, "stopped", 0, 0, 0)
	poweredID := canonicalPoweredStateStateID(guestID)
	poweredSpecID := canonicalPoweredStateSpecID(guestID)

	// One stopped observation: pending confirmation (needs 2).
	m.CheckGuest(stopped, stopped.Instance)
	assertAlertMissing(t, m, poweredID)
	m.mu.RLock()
	if got := testCoreConfirmations(m, guestID, poweredSpecID); got != 1 {
		m.mu.RUnlock()
		t.Fatalf("expected 1 pending powered-off confirmation, got %d", got)
	}
	m.mu.RUnlock()

	// Disable global guest offline alerts; pending confirmation must clear.
	m.mu.Lock()
	m.config.DisableAllGuestsOffline = true
	m.mu.Unlock()
	m.CheckGuest(stopped, stopped.Instance)

	m.mu.RLock()
	if testCoreHasIncident(m, guestID, poweredSpecID) {
		m.mu.RUnlock()
		t.Fatal("expected pending powered-off confirmation to clear when DisableAllGuestsOffline is true")
	}
	m.mu.RUnlock()

	// Re-enable global guest offline alerts: first stopped poll must not fire yet.
	m.mu.Lock()
	m.config.DisableAllGuestsOffline = false
	m.mu.Unlock()
	m.CheckGuest(stopped, stopped.Instance)
	assertAlertMissing(t, m, poweredID)
	m.CheckGuest(stopped, stopped.Instance)
	testRequireActiveAlert(t, m, poweredID)
}

func TestCheckGuestDisabledOverrideDropsPendingSustainedRuns(t *testing.T) {
	t.Parallel()
	m, clock := newMetricStatusTestManager(t)
	const guestID = "homelab-pve1-103"
	m.mu.Lock()
	m.config.GuestDefaults = ThresholdConfig{
		CPU: &HysteresisThreshold{Trigger: 80, Clear: 70},
	}
	m.config.MetricTimeThresholds = map[string]map[string]int{"all": {"cpu": 120}}
	m.mu.Unlock()

	running := offlinePendingGuestSample(guestID, "running", 95, 20, 20)
	cpuID := canonicalMetricStateID(guestID, "cpu")

	m.CheckGuest(running, running.Instance)
	assertAlertMissing(t, m, cpuID)

	// Disable alerts for the guest while the run is pending.
	clock.advance(5 * time.Minute)
	m.mu.Lock()
	m.config.Overrides[guestID] = ThresholdConfig{Disabled: true}
	m.mu.Unlock()
	m.CheckGuest(running, running.Instance)

	// Re-enable alerts: must require a fresh 120s run.
	m.mu.Lock()
	delete(m.config.Overrides, guestID)
	m.mu.Unlock()
	clock.advance(10 * time.Second)
	m.CheckGuest(running, running.Instance)
	assertAlertMissing(t, m, cpuID)

	clock.advance(119 * time.Second)
	m.CheckGuest(running, running.Instance)
	assertAlertMissing(t, m, cpuID)

	clock.advance(time.Second)
	m.CheckGuest(running, running.Instance)
	testRequireActiveAlert(t, m, cpuID)
}

func TestSuppressGuestAlertsDropsPendingAcrossMirrorStatesAndDisks(t *testing.T) {
	t.Parallel()
	m, _ := newMetricStatusTestManager(t)
	const guestID = "homelab-pve1-104"
	m.mu.Lock()
	m.config.GuestDefaults = ThresholdConfig{
		CPU:  &HysteresisThreshold{Trigger: 80, Clear: 70},
		Disk: &HysteresisThreshold{Trigger: 80, Clear: 70},
	}
	m.config.MetricTimeThresholds = map[string]map[string]int{"all": {"cpu": 120, "disk": 120}}
	m.mu.Unlock()

	running := offlinePendingGuestSample(guestID, "running", 95, 20, 95)
	_, _, diskKey := guestDiskIdentity(running.Disks[0], 0)
	diskResourceID := guestID + "-disk-" + diskKey

	m.CheckGuest(running, running.Instance)
	m.suppressGuestAlerts(guestID)

	m.mu.RLock()
	defer m.mu.RUnlock()
	for _, state := range m.mirrorStatesNoLock() {
		if _, ok := state.Incident(guestID, canonicalMetricSpecID(guestID, "cpu")); ok {
			t.Fatal("expected pending guest cpu run to be dropped across all mirror states")
		}
		if _, ok := state.Incident(diskResourceID, canonicalMetricSpecID(diskResourceID, "disk")); ok {
			t.Fatal("expected pending guest filesystem disk run to be dropped across all mirror states")
		}
	}
}

func TestCheckPBSOfflineDropsPendingSustainedRuns(t *testing.T) {
	t.Parallel()
	m, clock := newMetricStatusTestManager(t)
	const pbsID = "pbs-sustained"
	m.mu.Lock()
	m.config.NodeDefaults = ThresholdConfig{
		CPU:    &HysteresisThreshold{Trigger: 80, Clear: 70},
		Memory: &HysteresisThreshold{Trigger: 85, Clear: 75},
	}
	m.config.MetricTimeThresholds = map[string]map[string]int{"all": {"cpu": 120, "memory": 120}}
	m.mu.Unlock()

	cpuID := canonicalMetricStateID(pbsID, "cpu")
	memID := canonicalMetricStateID(pbsID, "memory")

	// Start pending sustained-for runs while PBS is online.
	m.CheckPBS(offlinePendingPBSSample(pbsID, true, 90, 90))
	assertAlertMissing(t, m, cpuID)
	assertAlertMissing(t, m, memID)

	// PBS goes offline for 10 minutes.
	clock.advance(10 * time.Minute)
	m.CheckPBS(offlinePendingPBSSample(pbsID, false, 0, 0))

	// Returning online breaching again must start fresh 120s runs.
	clock.advance(30 * time.Second)
	m.CheckPBS(offlinePendingPBSSample(pbsID, true, 90, 90))
	assertAlertMissing(t, m, cpuID)
	assertAlertMissing(t, m, memID)

	clock.advance(119 * time.Second)
	m.CheckPBS(offlinePendingPBSSample(pbsID, true, 90, 90))
	assertAlertMissing(t, m, cpuID)
	assertAlertMissing(t, m, memID)

	clock.advance(time.Second)
	m.CheckPBS(offlinePendingPBSSample(pbsID, true, 90, 90))
	testRequireActiveAlert(t, m, cpuID)
	testRequireActiveAlert(t, m, memID)
}

func TestCheckPBSDisableConnectivityForgetsPendingConfirmations(t *testing.T) {
	t.Parallel()

	for _, tc := range []struct {
		name      string
		disable   func(*Manager, string)
		reenable  func(*Manager, string)
	}{
		{
			name:     "global DisableAllPBSOffline",
			disable:  func(m *Manager, _ string) { m.config.DisableAllPBSOffline = true },
			reenable: func(m *Manager, _ string) { m.config.DisableAllPBSOffline = false },
		},
		{
			name:     "per-instance DisableConnectivity",
			disable:  func(m *Manager, id string) { m.config.Overrides[id] = ThresholdConfig{DisableConnectivity: true} },
			reenable: func(m *Manager, id string) { delete(m.config.Overrides, id) },
		},
		{
			name:     "global DisableAllPBS",
			disable:  func(m *Manager, _ string) { m.config.DisableAllPBS = true },
			reenable: func(m *Manager, _ string) { m.config.DisableAllPBS = false },
		},
		{
			name:     "per-instance Disabled",
			disable:  func(m *Manager, id string) { m.config.Overrides[id] = ThresholdConfig{Disabled: true} },
			reenable: func(m *Manager, id string) { delete(m.config.Overrides, id) },
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			m := newTestManager(t)
			const pbsID = "pbs-pending-conn"
			offline := offlinePendingPBSSample(pbsID, false, 0, 0)
			connStateID := canonicalConnectivityStateID(pbsID)
			connSpecID := canonicalConnectivitySpecID(pbsID)

			m.CheckPBS(offline)
			m.CheckPBS(offline)
			assertAlertMissing(t, m, connStateID)
			m.mu.RLock()
			if got := testCoreConfirmations(m, pbsID, connSpecID); got != 2 {
				m.mu.RUnlock()
				t.Fatalf("expected 2 pending PBS offline confirmations, got %d", got)
			}
			m.mu.RUnlock()

			m.mu.Lock()
			tc.disable(m, pbsID)
			m.mu.Unlock()
			m.CheckPBS(offline)

			m.mu.RLock()
			if testCoreHasIncident(m, pbsID, connSpecID) {
				m.mu.RUnlock()
				t.Fatal("expected pending PBS offline confirmation to clear when disabled")
			}
			m.mu.RUnlock()

			m.mu.Lock()
			tc.reenable(m, pbsID)
			m.mu.Unlock()
			m.CheckPBS(offline)
			m.CheckPBS(offline)
			assertAlertMissing(t, m, connStateID)
			m.CheckPBS(offline)
			testRequireActiveAlert(t, m, connStateID)
		})
	}
}

func TestCheckPMGDisableConnectivityForgetsPendingConfirmations(t *testing.T) {
	t.Parallel()

	for _, tc := range []struct {
		name     string
		disable  func(*Manager, string)
		reenable func(*Manager, string)
	}{
		{
			name:     "global DisableAllPMGOffline",
			disable:  func(m *Manager, _ string) { m.config.DisableAllPMGOffline = true },
			reenable: func(m *Manager, _ string) { m.config.DisableAllPMGOffline = false },
		},
		{
			name:     "per-instance DisableConnectivity",
			disable:  func(m *Manager, id string) { m.config.Overrides[id] = ThresholdConfig{DisableConnectivity: true} },
			reenable: func(m *Manager, id string) { delete(m.config.Overrides, id) },
		},
		{
			name:     "global DisableAllPMG",
			disable:  func(m *Manager, _ string) { m.config.DisableAllPMG = true },
			reenable: func(m *Manager, _ string) { m.config.DisableAllPMG = false },
		},
		{
			name:     "per-instance Disabled",
			disable:  func(m *Manager, id string) { m.config.Overrides[id] = ThresholdConfig{Disabled: true} },
			reenable: func(m *Manager, id string) { delete(m.config.Overrides, id) },
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			m := newTestManager(t)
			const pmgID = "pmg-pending-conn"
			offline := offlinePendingPMGSample(pmgID, false)
			connStateID := canonicalConnectivityStateID(pmgID)
			connSpecID := canonicalConnectivitySpecID(pmgID)

			m.CheckPMG(offline)
			m.CheckPMG(offline)
			assertAlertMissing(t, m, connStateID)
			m.mu.RLock()
			if got := testCoreConfirmations(m, pmgID, connSpecID); got != 2 {
				m.mu.RUnlock()
				t.Fatalf("expected 2 pending PMG offline confirmations, got %d", got)
			}
			m.mu.RUnlock()

			m.mu.Lock()
			tc.disable(m, pmgID)
			m.mu.Unlock()
			m.CheckPMG(offline)

			m.mu.RLock()
			if testCoreHasIncident(m, pmgID, connSpecID) {
				m.mu.RUnlock()
				t.Fatal("expected pending PMG offline confirmation to clear when disabled")
			}
			m.mu.RUnlock()

			m.mu.Lock()
			tc.reenable(m, pmgID)
			m.mu.Unlock()
			m.CheckPMG(offline)
			m.CheckPMG(offline)
			assertAlertMissing(t, m, connStateID)
			m.CheckPMG(offline)
			testRequireActiveAlert(t, m, connStateID)
		})
	}
}

func TestCheckPMGOfflineDropsPendingNonConnectivityRunsPreservingOfflineConfirmations(t *testing.T) {
	t.Parallel()
	m := newTestManager(t)
	const pmgID = "pmg-offline-anomaly"
	anomalySpecID := pmgID + "-anomaly-spam-in"
	connSpecID := canonicalConnectivitySpecID(pmgID)
	connStateID := canonicalConnectivityStateID(pmgID)

	// Seed a pending PMG anomaly confirmation (1 of 2) alongside mirror states.
	spec, err := buildCanonicalBaselineAnomalySpec(anomalySpecID, pmgID, "pmg-main", "pmg", "spam-in", 2, false)
	if err != nil {
		t.Fatalf("buildCanonicalBaselineAnomalySpec: %v", err)
	}
	m.evaluateCanonicalStatefulAlert(canonicalStatefulAlertParams{
		Spec: spec,
		Evidence: alertspecs.AlertEvidence{
			ObservedAt:      time.Now(),
			BaselineAnomaly: &alertspecs.BaselineAnomalyEvidence{Metric: "spam-in", Observed: 100, Baseline: 10},
		},
		AlertID:      anomalySpecID,
		AlertType:    "anomaly-spam-in",
		ResourceID:   pmgID,
		ResourceName: "pmg-main",
		Node:         "pmg.local",
		Instance:     "pmg-main",
	})
	m.mu.RLock()
	if got := testCoreConfirmations(m, pmgID, spec.ID); got != 1 {
		m.mu.RUnlock()
		t.Fatalf("expected 1 pending PMG anomaly confirmation, got %d", got)
	}
	m.mu.RUnlock()

	offline := offlinePendingPMGSample(pmgID, false)

	// First offline poll drops the pending anomaly run while recording offline confirmation 1/3.
	m.CheckPMG(offline)
	m.mu.RLock()
	if testCoreHasIncident(m, pmgID, spec.ID) {
		m.mu.RUnlock()
		t.Fatal("expected pending PMG anomaly confirmation to be dropped when PMG goes offline")
	}
	if got := testCoreConfirmations(m, pmgID, connSpecID); got != 1 {
		m.mu.RUnlock()
		t.Fatalf("expected 1 pending PMG offline confirmation preserved, got %d", got)
	}
	m.mu.RUnlock()

	// Two more offline polls must still activate the offline alert on tick 3.
	m.CheckPMG(offline)
	assertAlertMissing(t, m, connStateID)
	m.CheckPMG(offline)
	testRequireActiveAlert(t, m, connStateID)
}

func TestCheckNodeDisabledPolicyForgetsPendingRuns(t *testing.T) {
	t.Parallel()

	for _, tc := range []struct {
		name     string
		disable  func(*Manager, string)
		reenable func(*Manager, string)
	}{
		{
			name:     "global DisableAllNodes",
			disable:  func(m *Manager, _ string) { m.config.DisableAllNodes = true },
			reenable: func(m *Manager, _ string) { m.config.DisableAllNodes = false },
		},
		{
			name:     "per-node Disabled",
			disable:  func(m *Manager, id string) { m.config.Overrides[id] = ThresholdConfig{Disabled: true} },
			reenable: func(m *Manager, id string) { delete(m.config.Overrides, id) },
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			m, clock := newMetricStatusTestManager(t)
			const nodeID = "homelab-pve-disabled"
			m.mu.Lock()
			m.config.NodeDefaults = ThresholdConfig{
				CPU: &HysteresisThreshold{Trigger: 80, Clear: 70},
			}
			m.config.MetricTimeThresholds = map[string]map[string]int{"all": {"cpu": 120}}
			m.mu.Unlock()
			cpuID := canonicalMetricStateID(nodeID, "cpu")

			// Start pending CPU run.
			m.CheckNode(nodeConnectivityTestSample(nodeID, true, 90, 20, 20, 50))
			assertAlertMissing(t, m, cpuID)

			// Disable alerts and run CheckNode; pending run must be forgotten.
			clock.advance(5 * time.Minute)
			m.mu.Lock()
			tc.disable(m, nodeID)
			m.mu.Unlock()
			m.CheckNode(nodeConnectivityTestSample(nodeID, true, 90, 20, 20, 50))

			// Re-enable alerts: must require a fresh 120s run.
			m.mu.Lock()
			tc.reenable(m, nodeID)
			m.mu.Unlock()
			clock.advance(10 * time.Second)
			m.CheckNode(nodeConnectivityTestSample(nodeID, true, 90, 20, 20, 50))
			assertAlertMissing(t, m, cpuID)

			clock.advance(119 * time.Second)
			m.CheckNode(nodeConnectivityTestSample(nodeID, true, 90, 20, 20, 50))
			assertAlertMissing(t, m, cpuID)

			clock.advance(time.Second)
			m.CheckNode(nodeConnectivityTestSample(nodeID, true, 90, 20, 20, 50))
			testRequireActiveAlert(t, m, cpuID)
		})
	}
}

func TestHandleHostOfflineDisabledForgetsPendingConfirmations(t *testing.T) {
	t.Parallel()

	for _, tc := range []struct {
		name     string
		disable  func(*Manager, string)
		reenable func(*Manager, string)
	}{
		{
			name:     "global DisableAllAgentsOffline",
			disable:  func(m *Manager, _ string) { m.config.DisableAllAgentsOffline = true },
			reenable: func(m *Manager, _ string) { m.config.DisableAllAgentsOffline = false },
		},
		{
			name:     "global DisableAllAgents",
			disable:  func(m *Manager, _ string) { m.config.DisableAllAgents = true },
			reenable: func(m *Manager, _ string) { m.config.DisableAllAgents = false },
		},
		{
			name:     "per-host DisableConnectivity",
			disable:  func(m *Manager, id string) { m.config.Overrides[id] = ThresholdConfig{DisableConnectivity: true} },
			reenable: func(m *Manager, id string) { delete(m.config.Overrides, id) },
		},
		{
			name:     "per-host Disabled",
			disable:  func(m *Manager, id string) { m.config.Overrides[id] = ThresholdConfig{Disabled: true} },
			reenable: func(m *Manager, id string) { delete(m.config.Overrides, id) },
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			m := newTestManager(t)
			host := models.Host{ID: "host-pending-conn", Hostname: "host-pending-conn", DisplayName: "Host Pending", Status: "offline"}
			resourceKey := hostResourceID(host.ID)
			connStateID := canonicalConnectivityStateID(resourceKey)
			connSpecID := canonicalConnectivitySpecID(resourceKey)

			m.HandleHostOffline(host)
			m.HandleHostOffline(host)
			assertAlertMissing(t, m, connStateID)
			m.mu.RLock()
			if got := testCoreConfirmations(m, resourceKey, connSpecID); got != 2 {
				m.mu.RUnlock()
				t.Fatalf("expected 2 pending host offline confirmations, got %d", got)
			}
			m.mu.RUnlock()

			m.mu.Lock()
			tc.disable(m, host.ID)
			m.mu.Unlock()
			m.HandleHostOffline(host)

			m.mu.RLock()
			if testCoreHasIncident(m, resourceKey, connSpecID) {
				m.mu.RUnlock()
				t.Fatal("expected pending host offline confirmation to clear when disabled")
			}
			m.mu.RUnlock()

			m.mu.Lock()
			tc.reenable(m, host.ID)
			m.mu.Unlock()
			m.HandleHostOffline(host)
			m.HandleHostOffline(host)
			assertAlertMissing(t, m, connStateID)
			m.HandleHostOffline(host)
			testRequireActiveAlert(t, m, connStateID)
		})
	}
}

func TestHandleDockerHostOfflineDisabledForgetsPendingConfirmations(t *testing.T) {
	t.Parallel()

	for _, tc := range []struct {
		name     string
		disable  func(*Manager, string)
		reenable func(*Manager, string)
	}{
		{
			name:     "global DisableAllDockerHostsOffline",
			disable:  func(m *Manager, _ string) { m.config.DisableAllDockerHostsOffline = true },
			reenable: func(m *Manager, _ string) { m.config.DisableAllDockerHostsOffline = false },
		},
		{
			name:     "global DisableAllDockerHosts",
			disable:  func(m *Manager, _ string) { m.config.DisableAllDockerHosts = true },
			reenable: func(m *Manager, _ string) { m.config.DisableAllDockerHosts = false },
		},
		{
			name:     "per-host DisableConnectivity by host ID",
			disable:  func(m *Manager, id string) { m.config.Overrides[id] = ThresholdConfig{DisableConnectivity: true} },
			reenable: func(m *Manager, id string) { delete(m.config.Overrides, id) },
		},
		{
			name:     "per-host Disabled by canonical resource ID",
			disable:  func(m *Manager, id string) { m.config.Overrides[DockerHostResourceID(id)] = ThresholdConfig{Disabled: true} },
			reenable: func(m *Manager, id string) { delete(m.config.Overrides, DockerHostResourceID(id)) },
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			m := newTestManager(t)
			host := models.DockerHost{ID: "docker-pending-conn", Hostname: "docker-pending-conn", DisplayName: "Docker Pending", Status: "offline"}
			resourceID := DockerHostResourceID(host.ID)
			connStateID := canonicalConnectivityStateID(resourceID)
			connSpecID := canonicalConnectivitySpecID(resourceID)

			m.HandleDockerHostOffline(host)
			m.HandleDockerHostOffline(host)
			assertAlertMissing(t, m, connStateID)
			m.mu.RLock()
			if got := testCoreConfirmations(m, resourceID, connSpecID); got != 2 {
				m.mu.RUnlock()
				t.Fatalf("expected 2 pending docker host offline confirmations, got %d", got)
			}
			m.mu.RUnlock()

			m.mu.Lock()
			tc.disable(m, host.ID)
			m.mu.Unlock()
			m.HandleDockerHostOffline(host)

			m.mu.RLock()
			if testCoreHasIncident(m, resourceID, connSpecID) {
				m.mu.RUnlock()
				t.Fatal("expected pending docker host offline confirmation to clear when disabled")
			}
			m.mu.RUnlock()

			m.mu.Lock()
			tc.reenable(m, host.ID)
			m.mu.Unlock()
			m.HandleDockerHostOffline(host)
			m.HandleDockerHostOffline(host)
			assertAlertMissing(t, m, connStateID)
			m.HandleDockerHostOffline(host)
			testRequireActiveAlert(t, m, connStateID)
		})
	}
}
