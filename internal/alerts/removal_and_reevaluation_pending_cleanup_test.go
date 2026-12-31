package alerts

import (
	"fmt"
	"sync/atomic"
	"testing"
	"time"

	"github.com/rcourtman/pulse-go-rewrite/internal/models"
	"github.com/rcourtman/pulse-go-rewrite/internal/storagehealth"
	"github.com/rcourtman/pulse-go-rewrite/internal/unifiedresources"
	"github.com/rcourtman/pulse-go-rewrite/pkg/proxmox"
)

func newDeterministicAlertTestManager(t *testing.T, t0 time.Time) (*Manager, *atomic.Int64) {
	t.Helper()
	m := newTestManager(t)
	var clock atomic.Int64
	clock.Store(t0.UnixNano())
	m.now = func() time.Time { return time.Unix(0, clock.Load()).UTC() }
	m.intentClock = func() time.Duration { return time.Duration(clock.Load() - t0.UnixNano()) }
	return m, &clock
}

func activeAlertForTest(m *Manager, id string) (*Alert, bool) {
	m.mu.RLock()
	defer m.mu.RUnlock()
	return m.getActiveAlertNoLock(id)
}

func TestResolveRemovedGuestAlertsForgetsPendingRuns(t *testing.T) {
	t.Parallel()

	t0 := time.Date(2026, 12, 31, 19, 0, 0, 0, time.UTC)
	m, clock := newDeterministicAlertTestManager(t, t0)

	cfg := m.GetConfig()
	cfg.Enabled = true
	cfg.ActivationState = ActivationActive
	cfg.GuestDefaults.CPU = &HysteresisThreshold{Trigger: 80, Clear: 75}
	cfg.GuestDefaults.Disk = &HysteresisThreshold{Trigger: 80, Clear: 75}
	cfg.GuestDefaults.DisableConnectivity = false
	cfg.DisableAllGuestsOffline = false
	cfg.TimeThresholds = map[string]int{"guest": 60}
	m.UpdateConfig(cfg)

	doc := NewAlertIntentPolicyDocument()
	doc.Defaults[MetricAlertIntentSignal("cpu")] = AlertIntentRule{GraceSeconds: intPointer(60)}
	doc.Defaults[MetricAlertIntentSignal("disk")] = AlertIntentRule{GraceSeconds: intPointer(60)}
	doc.Defaults[string(AlertIntentSignalOffline)] = AlertIntentRule{GraceSeconds: intPointer(60)}
	if err := m.LoadIntentPolicies(doc); err != nil {
		t.Fatalf("LoadIntentPolicies() error = %v", err)
	}

	removedRunning := models.VM{
		ID:     "pve1:node1:101",
		VMID:   101,
		Name:   "removed-running",
		Node:   "node1",
		Status: "running",
		CPU:    0.95,
		Disks: []models.Disk{
			{Mountpoint: "/data", Total: 100, Used: 92, Free: 8, Usage: 92},
		},
	}
	removedStopped := models.VM{
		ID:     "pve1:node1:102",
		VMID:   102,
		Name:   "removed-stopped",
		Node:   "node1",
		Status: "stopped",
	}
	keptRunning := models.VM{
		ID:     "pve1:node1:103",
		VMID:   103,
		Name:   "kept-running",
		Node:   "node1",
		Status: "running",
		CPU:    0.95,
	}

	m.CheckGuest(removedRunning, "pve1")
	m.CheckGuest(removedStopped, "pve1")
	m.CheckGuest(keptRunning, "pve1")

	_, _, diskKey := guestDiskIdentity(removedRunning.Disks[0], 0)
	diskRes := fmt.Sprintf("%s-disk-%s", removedRunning.ID, diskKey)

	// Confirm all three guests have live pending runs before removal.
	if !hasReducerIncident(m, removedRunning.ID, canonicalMetricSpecID(removedRunning.ID, "cpu")) {
		t.Fatal("expected removed-running CPU run to be pending")
	}
	if !hasReducerIncident(m, diskRes, canonicalMetricSpecID(diskRes, "disk")) {
		t.Fatal("expected removed-running per-disk run to be pending")
	}
	if !hasReducerIncident(m, removedStopped.ID, canonicalPoweredStateSpecID(removedStopped.ID)) {
		t.Fatal("expected removed-stopped powered-off run to be pending")
	}
	if !hasReducerIncident(m, keptRunning.ID, canonicalMetricSpecID(keptRunning.ID, "cpu")) {
		t.Fatal("expected kept-running CPU run to be pending")
	}

	// Remove VM 101 and VM 102 from node1 while keeping VM 103.
	clock.Store(t0.Add(20 * time.Second).UnixNano())
	m.ResolveRemovedGuestAlerts("pve1", map[int]struct{}{103: {}}, map[string]struct{}{"node1": {}})

	if hasReducerIncident(m, removedRunning.ID, canonicalMetricSpecID(removedRunning.ID, "cpu")) {
		t.Fatal("expected removed guest CPU pending reducer run to be forgotten")
	}
	if hasReducerIncident(m, diskRes, canonicalMetricSpecID(diskRes, "disk")) {
		t.Fatal("expected removed guest per-disk pending reducer run to be forgotten")
	}
	if hasReducerIncident(m, removedStopped.ID, canonicalPoweredStateSpecID(removedStopped.ID)) {
		t.Fatal("expected removed guest powered-off pending reducer run to be forgotten")
	}
	m.mu.RLock()
	_, cpuIntent := m.intentPending[canonicalMetricStateID(removedRunning.ID, "cpu")]
	_, diskIntent := m.intentPending[canonicalMetricStateID(diskRes, "disk")]
	_, offIntent := m.intentPending[canonicalPoweredStateStateID(removedStopped.ID)]
	_, keptIntent := m.intentPending[canonicalMetricStateID(keptRunning.ID, "cpu")]
	m.mu.RUnlock()
	if cpuIntent || diskIntent || offIntent {
		t.Fatalf("expected removed guest intentPending cleared, got cpu=%t disk=%t off=%t", cpuIntent, diskIntent, offIntent)
	}
	if !keptIntent || !hasReducerIncident(m, keptRunning.ID, canonicalMetricSpecID(keptRunning.ID, "cpu")) {
		t.Fatal("expected still-present guest pending reducer and intent runs to survive")
	}

	// Reusing VMID 101 after the original 60s window elapsed must start a fresh
	// pending run rather than firing immediately on the first poll.
	clock.Store(t0.Add(75 * time.Second).UnixNano())
	m.CheckGuest(removedRunning, "pve1")
	m.CheckGuest(keptRunning, "pve1")

	if !m.alertOpen(canonicalMetricStateID(keptRunning.ID, "cpu")) {
		t.Fatal("expected continuously breaching kept guest alert to fire after 75s")
	}
	if m.alertOpen(canonicalMetricStateID(removedRunning.ID, "cpu")) {
		t.Fatal("expected recreated VMID 101 to start a fresh pending window, not fire immediately")
	}
	if m.alertOpen(canonicalMetricStateID(diskRes, "disk")) {
		t.Fatal("expected recreated VMID 101 disk to start a fresh pending window, not fire immediately")
	}
}

func TestResolveRemovedConnectionAlertsForgetsPendingAndPMGTrackers(t *testing.T) {
	t.Parallel()

	t0 := time.Date(2026, 12, 31, 19, 0, 0, 0, time.UTC)
	m, clock := newDeterministicAlertTestManager(t, t0)

	cfg := m.GetConfig()
	cfg.Enabled = true
	cfg.ActivationState = ActivationActive
	cfg.GuestDefaults.CPU = &HysteresisThreshold{Trigger: 80, Clear: 75}
	cfg.AgentDefaults.DiskTemperature = &HysteresisThreshold{Trigger: 50, Clear: 45}
	cfg.TimeThresholds = map[string]int{"guest": 60, "proxmox-disk": 60}
	m.UpdateConfig(cfg)

	doc := NewAlertIntentPolicyDocument()
	doc.Defaults[string(AlertIntentSignalOffline)] = AlertIntentRule{GraceSeconds: intPointer(60)}
	doc.Defaults[MetricAlertIntentSignal("cpu")] = AlertIntentRule{GraceSeconds: intPointer(60)}
	doc.Defaults[MetricAlertIntentSignal("diskTemperature")] = AlertIntentRule{GraceSeconds: intPointer(60)}
	if err := m.LoadIntentPolicies(doc); err != nil {
		t.Fatalf("LoadIntentPolicies() error = %v", err)
	}

	// Seed pending connection-degraded runs (1 of 3 confirmations).
	m.CheckConnection(ConnectionSnapshot{ID: "pve:old", Type: ConnectionTypePVE, Name: "old", Enabled: true, State: ConnectionStateDegraded, StateReason: "timeout"})
	m.CheckConnection(ConnectionSnapshot{ID: "pbs:old", Type: ConnectionTypePBS, Name: "old", Enabled: true, State: ConnectionStateDegraded, StateReason: "timeout"})
	m.CheckConnection(ConnectionSnapshot{ID: "pmg:old", Type: ConnectionTypePMG, Name: "old", Enabled: true, State: ConnectionStateDegraded, StateReason: "timeout"})
	m.CheckConnection(ConnectionSnapshot{ID: "pve:kept", Type: ConnectionTypePVE, Name: "kept", Enabled: true, State: ConnectionStateDegraded, StateReason: "timeout"})
	m.CheckConnection(ConnectionSnapshot{ID: "truenas:nas1", Type: ConnectionTypeTrueNAS, Name: "nas1", Enabled: true, State: ConnectionStateDegraded, StateReason: "timeout"})

	for _, id := range []string{"pve:old", "pbs:old", "pmg:old", "pve:kept", "truenas:nas1"} {
		if !hasReducerIncident(m, id, canonicalDiscreteStateSpecID(id, connectionDegradedStateKey)) {
			t.Fatalf("expected %s connection-degraded run to be pending before removal", id)
		}
	}

	// Seed pending PBS/PMG offline runs and PMG tracker maps.
	m.CheckPBS(models.PBSInstance{ID: "pbs-old", Name: "old", Status: "offline"})
	m.CheckPBS(models.PBSInstance{ID: "pbs-kept", Name: "kept", Status: "offline"})
	m.CheckPMG(models.PMGInstance{ID: "pmg-old", Name: "old", Status: "offline"})
	m.mu.Lock()
	m.pmgAnomalyTrackers["pmg-old"] = &pmgAnomalyTracker{LastSampleTime: t0}
	m.pmgQuarantineHistory["pmg-old"] = []pmgQuarantineSnapshot{{Timestamp: t0, Spam: 10}}
	m.pmgAnomalyTrackers["pmg-kept"] = &pmgAnomalyTracker{LastSampleTime: t0}
	m.mu.Unlock()

	// Seed pending PVE guest CPU and PVE disk temperature runs.
	m.CheckGuest(models.VM{ID: "old:n1:100", VMID: 100, Name: "old-vm", Node: "n1", Status: "running", CPU: 0.95}, "old")
	m.CheckGuest(models.VM{ID: "kept:n1:100", VMID: 100, Name: "kept-vm", Node: "n1", Status: "running", CPU: 0.95}, "kept")
	oldDisk := proxmox.Disk{DevPath: "/dev/sda", Model: "SSD", Type: "ssd"}
	m.CheckProxmoxDiskTemperature("old", "n1", ProxmoxDiskTemperatureReading{Disk: oldDisk, Celsius: 60})
	m.CheckProxmoxDiskTemperature("kept", "n1", ProxmoxDiskTemperatureReading{Disk: oldDisk, Celsius: 60})

	oldDiskID := proxmoxDiskCanonicalResourceID("old", "n1", "/dev/sda")
	keptDiskID := proxmoxDiskCanonicalResourceID("kept", "n1", "/dev/sda")

	// Remove all "old" connections; keep "kept" PVE/PBS and "pmg-kept".
	clock.Store(t0.Add(20 * time.Second).UnixNano())
	m.ResolveRemovedConnectionAlerts(map[string]struct{}{
		"pve:kept":             {},
		PVEInstanceKey("kept"): {},
		"pbs:kept":             {},
		"pbs-kept":             {},
		"pmg:kept":             {},
		"pmg-kept":             {},
	})

	for _, dropped := range []struct {
		res, spec string
	}{
		{"pve:old", canonicalDiscreteStateSpecID("pve:old", connectionDegradedStateKey)},
		{"pbs:old", canonicalDiscreteStateSpecID("pbs:old", connectionDegradedStateKey)},
		{"pmg:old", canonicalDiscreteStateSpecID("pmg:old", connectionDegradedStateKey)},
		{"pbs-old", canonicalConnectivitySpecID("pbs-old")},
		{"pmg-old", canonicalConnectivitySpecID("pmg-old")},
		{"old:n1:100", canonicalMetricSpecID("old:n1:100", "cpu")},
		{oldDiskID, canonicalMetricSpecID(oldDiskID, proxmoxDiskTemperatureMetric)},
	} {
		if hasReducerIncident(m, dropped.res, dropped.spec) {
			t.Fatalf("expected removed connection pending run %s / %s to be forgotten", dropped.res, dropped.spec)
		}
	}

	for _, kept := range []struct {
		res, spec string
	}{
		{"pve:kept", canonicalDiscreteStateSpecID("pve:kept", connectionDegradedStateKey)},
		{"truenas:nas1", canonicalDiscreteStateSpecID("truenas:nas1", connectionDegradedStateKey)},
		{"pbs-kept", canonicalConnectivitySpecID("pbs-kept")},
		{"kept:n1:100", canonicalMetricSpecID("kept:n1:100", "cpu")},
		{keptDiskID, canonicalMetricSpecID(keptDiskID, proxmoxDiskTemperatureMetric)},
	} {
		if !hasReducerIncident(m, kept.res, kept.spec) {
			t.Fatalf("expected kept/unrelated pending run %s / %s to survive", kept.res, kept.spec)
		}
	}

	m.mu.RLock()
	_, oldAnomaly := m.pmgAnomalyTrackers["pmg-old"]
	_, oldQuarantine := m.pmgQuarantineHistory["pmg-old"]
	_, keptAnomaly := m.pmgAnomalyTrackers["pmg-kept"]
	m.mu.RUnlock()
	if oldAnomaly || oldQuarantine {
		t.Fatalf("expected removed PMG tracker state cleared, got anomaly=%t quarantine=%t", oldAnomaly, oldQuarantine)
	}
	if !keptAnomaly {
		t.Fatal("expected configured PMG anomaly tracker to survive")
	}
}

func TestCleanupAlertsForPolledNodesForgetsPendingGuestAndDiskRuns(t *testing.T) {
	t.Parallel()

	t0 := time.Date(2026, 12, 31, 19, 0, 0, 0, time.UTC)
	m, _ := newDeterministicAlertTestManager(t, t0)

	cfg := m.GetConfig()
	cfg.Enabled = true
	cfg.ActivationState = ActivationActive
	cfg.GuestDefaults.CPU = &HysteresisThreshold{Trigger: 80, Clear: 75}
	cfg.AgentDefaults.DiskTemperature = &HysteresisThreshold{Trigger: 50, Clear: 45}
	cfg.TimeThresholds = map[string]int{"guest": 60, "proxmox-disk": 60}
	m.UpdateConfig(cfg)

	m.CheckGuest(models.VM{ID: "pve1:gone:201", VMID: 201, Name: "gone-vm", Node: "gone", Status: "running", CPU: 0.95}, "pve1")
	m.CheckGuest(models.VM{ID: "pve1:kept:202", VMID: 202, Name: "kept-vm", Node: "kept", Status: "running", CPU: 0.95}, "pve1")
	disk := proxmox.Disk{DevPath: "/dev/nvme0n1", Model: "NVMe", Type: "nvme"}
	m.CheckProxmoxDiskTemperature("pve1", "gone", ProxmoxDiskTemperatureReading{Disk: disk, Celsius: 70})
	m.CheckProxmoxDiskTemperature("pve1", "kept", ProxmoxDiskTemperatureReading{Disk: disk, Celsius: 70})

	goneDiskID := proxmoxDiskCanonicalResourceID("pve1", "gone", "/dev/nvme0n1")
	keptDiskID := proxmoxDiskCanonicalResourceID("pve1", "kept", "/dev/nvme0n1")

	m.CleanupAlertsForPolledNodes("pve1", map[string]bool{"kept": true}, map[string]bool{"kept": true})

	if hasReducerIncident(m, "pve1:gone:201", canonicalMetricSpecID("pve1:gone:201", "cpu")) {
		t.Fatal("expected removed node guest CPU pending run to be forgotten")
	}
	if hasReducerIncident(m, goneDiskID, canonicalMetricSpecID(goneDiskID, proxmoxDiskTemperatureMetric)) {
		t.Fatal("expected removed node Proxmox disk temperature pending run to be forgotten")
	}
	if !hasReducerIncident(m, "pve1:kept:202", canonicalMetricSpecID("pve1:kept:202", "cpu")) {
		t.Fatal("expected surviving node guest CPU pending run to be preserved")
	}
	if !hasReducerIncident(m, keptDiskID, canonicalMetricSpecID(keptDiskID, proxmoxDiskTemperatureMetric)) {
		t.Fatal("expected surviving node Proxmox disk temperature pending run to be preserved")
	}
}

func TestPlatformAlertOwnersAndResolveRemovedPlatformAlertsCleanPendingRuns(t *testing.T) {
	t.Parallel()

	t0 := time.Date(2026, 12, 31, 19, 0, 0, 0, time.UTC)
	m, _ := newDeterministicAlertTestManager(t, t0)

	cfg := m.GetConfig()
	cfg.Enabled = true
	cfg.ActivationState = ActivationActive
	cfg.TimeThresholds = map[string]int{"storage": 60, "truenas": 60}
	m.UpdateConfig(cfg)

	doc := NewAlertIntentPolicyDocument()
	doc.Defaults[string(AlertIntentSignalOffline)] = AlertIntentRule{GraceSeconds: intPointer(60)}
	doc.Defaults[MetricAlertIntentSignal("usage")] = AlertIntentRule{GraceSeconds: intPointer(60)}
	if err := m.LoadIntentPolicies(doc); err != nil {
		t.Fatalf("LoadIntentPolicies() error = %v", err)
	}

	// Pending TrueNAS connection degraded + pending TrueNAS pool usage.
	m.CheckConnection(ConnectionSnapshot{
		ID: "truenas:nas1", Type: ConnectionTypeTrueNAS, Name: "nas1", Enabled: true,
		State: ConnectionStateDegraded, StateReason: "timeout",
	})
	m.CheckUnifiedResource(&UnifiedResourceInput{
		ID:       "truenas-pool-1",
		Type:     "truenas-pool",
		Name:     "tank",
		Instance: "nas1",
		Status:   "online",
		Disk:     &UnifiedResourceMetric{Percent: 95},
	})
	// Unrelated pending VMware connection run that must survive.
	m.CheckConnection(ConnectionSnapshot{
		ID: "vmware:vc1", Type: ConnectionTypeVMware, Name: "vc1", Enabled: true,
		State: ConnectionStateDegraded, StateReason: "timeout",
	})

	owners := m.PlatformAlertOwners()
	connOwner := PlatformAlertOwner{ResourceID: "truenas:nas1", Connection: "truenas:nas1", Platform: ConnectionTypeTrueNAS}
	poolOwner := PlatformAlertOwner{ResourceID: "truenas-pool-1", Platform: ConnectionTypeTrueNAS}
	if _, ok := owners[connOwner]; !ok {
		t.Fatalf("expected PlatformAlertOwners to include pending TrueNAS connection %+v, got %+v", connOwner, owners)
	}
	if _, ok := owners[poolOwner]; !ok {
		t.Fatalf("expected PlatformAlertOwners to include pending TrueNAS pool %+v, got %+v", poolOwner, owners)
	}

	m.ResolveRemovedPlatformAlerts(map[PlatformAlertOwner]struct{}{
		connOwner: {},
		poolOwner: {},
	})

	if hasReducerIncident(m, "truenas:nas1", canonicalDiscreteStateSpecID("truenas:nas1", connectionDegradedStateKey)) {
		t.Fatal("expected removed TrueNAS connection pending run to be forgotten")
	}
	if hasReducerIncident(m, "truenas-pool-1", canonicalMetricSpecID("truenas-pool-1", "usage")) {
		t.Fatal("expected removed TrueNAS pool pending usage run to be forgotten")
	}
	if !hasReducerIncident(m, "vmware:vc1", canonicalDiscreteStateSpecID("vmware:vc1", connectionDegradedStateKey)) {
		t.Fatal("expected unrelated VMware connection pending run to survive")
	}
}

func TestReevaluateGuestAlertDropsPendingRunsDisabledByCustomRule(t *testing.T) {
	t.Parallel()

	t0 := time.Date(2026, 12, 31, 19, 0, 0, 0, time.UTC)
	m, clock := newDeterministicAlertTestManager(t, t0)

	cfg := m.GetConfig()
	cfg.Enabled = true
	cfg.ActivationState = ActivationActive
	cfg.GuestDefaults.CPU = &HysteresisThreshold{Trigger: 80, Clear: 75}
	cfg.GuestDefaults.Disk = &HysteresisThreshold{Trigger: 80, Clear: 75}
	cfg.TimeThresholds = map[string]int{"guest": 60}
	m.UpdateConfig(cfg)

	doc := NewAlertIntentPolicyDocument()
	doc.Defaults[MetricAlertIntentSignal("cpu")] = AlertIntentRule{GraceSeconds: intPointer(60)}
	doc.Defaults[MetricAlertIntentSignal("disk")] = AlertIntentRule{GraceSeconds: intPointer(60)}
	if err := m.LoadIntentPolicies(doc); err != nil {
		t.Fatalf("LoadIntentPolicies() error = %v", err)
	}

	vm := models.VM{
		ID:     "pve1:node1:301",
		VMID:   301,
		Name:   "batch-worker",
		Node:   "node1",
		Status: "running",
		Tags:   []string{"batch"},
		CPU:    0.95,
		Disks: []models.Disk{
			{Mountpoint: "/scratch", Total: 100, Used: 92, Free: 8, Usage: 92},
		},
	}
	m.CheckGuest(vm, "pve1")

	_, _, diskKey := guestDiskIdentity(vm.Disks[0], 0)
	diskRes := fmt.Sprintf("%s-disk-%s", vm.ID, diskKey)

	if !hasReducerIncident(m, vm.ID, canonicalMetricSpecID(vm.ID, "cpu")) {
		t.Fatal("expected guest CPU run to be pending before custom rule disable")
	}
	if !hasReducerIncident(m, diskRes, canonicalMetricSpecID(diskRes, "disk")) {
		t.Fatal("expected guest per-disk run to be pending before custom rule disable")
	}

	// Disable alerts for "batch-worker" via custom rule and reevaluate the guest.
	clock.Store(t0.Add(20 * time.Second).UnixNano())
	cfg = m.GetConfig()
	cfg.CustomRules = []CustomAlertRule{
		{
			ID:       "disable-batch",
			Name:     "Disable batch",
			Enabled:  true,
			Priority: 10,
			FilterConditions: FilterStack{
				LogicalOperator: "AND",
				Filters:         []FilterCondition{{Type: "text", Field: "name", Value: "batch-worker"}},
			},
			Thresholds: ThresholdConfig{Disabled: true},
		},
	}
	m.UpdateConfig(cfg)
	m.ReevaluateGuestAlert(vm, vm.ID)

	if hasReducerIncident(m, vm.ID, canonicalMetricSpecID(vm.ID, "cpu")) {
		t.Fatal("expected ReevaluateGuestAlert to drop pending CPU run disabled by custom rule")
	}
	if hasReducerIncident(m, diskRes, canonicalMetricSpecID(diskRes, "disk")) {
		t.Fatal("expected ReevaluateGuestAlert to drop pending per-disk run disabled by custom rule")
	}
	m.mu.RLock()
	_, cpuIntent := m.intentPending[canonicalMetricStateID(vm.ID, "cpu")]
	_, diskIntent := m.intentPending[canonicalMetricStateID(diskRes, "disk")]
	m.mu.RUnlock()
	if cpuIntent || diskIntent {
		t.Fatalf("expected custom-rule disabled guest intentPending cleared, got cpu=%t disk=%t", cpuIntent, diskIntent)
	}
}

func TestSyncStorageActivityAndHostDiskTempPendingContextCleanupAndPolicyClock(t *testing.T) {
	t.Parallel()

	t.Run("sync_storage_clears_activity_for_departed_storage", func(t *testing.T) {
		t.Parallel()

		t0 := time.Date(2026, 12, 31, 19, 0, 0, 0, time.UTC)
		m, clock := newDeterministicAlertTestManager(t, t0)
		cfg := m.GetConfig()
		cfg.Enabled = true
		cfg.ActivationState = ActivationActive
		cfg.StorageDefault = HysteresisThreshold{Trigger: 80, Clear: 75}
		cfg.TimeThresholds = map[string]int{"storage": 0}
		m.UpdateConfig(cfg)

		gone := models.Storage{
			ID:       "pve1-node1-oldstore",
			Name:     "oldstore",
			Node:     "node1",
			Instance: "pve1",
			Status:   "available",
			Active:   true,
			Enabled:  true,
			Total:    100,
			Used:     92,
			Usage:    92,
		}
		m.CheckStorage(gone)
		if !m.alertOpen(canonicalMetricStateID(gone.ID, "usage")) {
			t.Fatal("expected high-usage storage alert to open")
		}
		m.mu.RLock()
		_, hasActivityBefore := m.storageActivity[gone.ID]
		m.mu.RUnlock()
		if !hasActivityBefore {
			t.Fatal("expected storageActivity to record active storage")
		}

		// Inventory sync omits oldstore: alert clears and stale storageActivity is deleted.
		clock.Store(t0.Add(30 * time.Second).UnixNano())
		m.SyncStorageAlertsForInstance("pve1", nil)
		if m.alertOpen(canonicalMetricStateID(gone.ID, "usage")) {
			t.Fatal("expected departed storage alert to clear on inventory sync")
		}
		m.mu.RLock()
		_, hasActivityAfter := m.storageActivity[gone.ID]
		m.mu.RUnlock()
		if hasActivityAfter {
			t.Fatal("expected departed storageActivity entry to be deleted on inventory sync")
		}
	})

	t.Run("host_disk_temp_pending_context_cleaned_by_clear_and_stale_map_sweep", func(t *testing.T) {
		t.Parallel()

		t0 := time.Date(2026, 12, 31, 19, 0, 0, 0, time.UTC)
		m, clock := newDeterministicAlertTestManager(t, t0)
		cfg := m.GetConfig()
		cfg.Enabled = true
		cfg.ActivationState = ActivationActive
		cfg.AgentDefaults.DiskTemperature = &HysteresisThreshold{Trigger: 50, Clear: 45}
		cfg.TimeThresholds = map[string]int{"agent": 60}
		m.UpdateConfig(cfg)

		host := models.Host{
			ID:       "host-temp-ctx",
			Hostname: "nas-temp",
			Status:   "online",
			Sensors: models.HostSensorSummary{
				SMART: []models.HostDiskSMART{
					{Device: "/dev/sda", Type: "sata", Temperature: 58},
				},
			},
		}
		m.CheckHost(host)
		tempRes := hostDiskTemperatureResourceID(host.ID, "/dev/sda")
		m.mu.RLock()
		_, ctxTracked := m.hostDiskTempPendingContexts[tempRes]
		m.mu.RUnlock()
		if !ctxTracked {
			t.Fatal("expected hostDiskTempPendingContexts to track pending SMART temperature run")
		}

		// clearHostDiskAlerts must drop both the pending run and its context.
		m.clearHostDiskAlerts(host.ID)
		m.mu.RLock()
		_, ctxAfterClear := m.hostDiskTempPendingContexts[tempRes]
		m.mu.RUnlock()
		if ctxAfterClear {
			t.Fatal("expected clearHostDiskAlerts to delete hostDiskTempPendingContexts entry")
		}

		// Stale orphaned context entry must be pruned by cleanupStaleMaps.
		m.mu.Lock()
		m.hostDiskTempPendingContexts["agent:orphan/disk_temp:sdb"] = hostDiskTempContext{hostID: "orphan"}
		m.mu.Unlock()
		clock.Store(t0.Add(25 * time.Hour).UnixNano())
		m.cleanupStaleMaps()
		m.mu.RLock()
		_, orphanRemains := m.hostDiskTempPendingContexts["agent:orphan/disk_temp:sdb"]
		m.mu.RUnlock()
		if orphanRemains {
			t.Fatal("expected cleanupStaleMaps to prune orphaned hostDiskTempPendingContexts entry")
		}
	})

	t.Run("node_pbs_disk_health_and_health_assessment_use_policy_clock", func(t *testing.T) {
		t.Parallel()

		t0 := time.Date(2026, 12, 31, 19, 0, 0, 0, time.UTC)
		m, clock := newDeterministicAlertTestManager(t, t0)
		cfg := m.GetConfig()
		cfg.Enabled = true
		cfg.ActivationState = ActivationActive
		m.UpdateConfig(cfg)

		// Node offline (3 confirmations) uses policyNow.
		node := models.Node{ID: "pve1-n1", Name: "n1", Instance: "pve1", Status: "offline"}
		for i := 0; i < 3; i++ {
			clock.Store(t0.Add(time.Duration(i) * 10 * time.Second).UnixNano())
			m.CheckNode(node)
		}
		nodeAlert, ok := activeAlertForTest(m, canonicalConnectivityStateID(node.ID))
		if !ok || !nodeAlert.StartTime.Equal(t0) {
			t.Fatalf("expected node offline alert StartTime=%v, got ok=%t alert=%+v", t0, ok, nodeAlert)
		}

		// PBS offline (3 confirmations) uses policyNow.
		pbs := models.PBSInstance{ID: "pbs-main", Name: "main", Status: "offline"}
		t1 := t0.Add(5 * time.Minute)
		for i := 0; i < 3; i++ {
			clock.Store(t1.Add(time.Duration(i) * 10 * time.Second).UnixNano())
			m.CheckPBS(pbs)
		}
		pbsAlert, ok := activeAlertForTest(m, canonicalConnectivityStateID(pbs.ID))
		if !ok || !pbsAlert.StartTime.Equal(t1) {
			t.Fatalf("expected PBS offline alert StartTime=%v, got ok=%t alert=%+v", t1, ok, pbsAlert)
		}

		// Proxmox disk health uses policyNow.
		t2 := t0.Add(10 * time.Minute)
		clock.Store(t2.UnixNano())
		disk := proxmox.Disk{DevPath: "/dev/sdb", Model: "Enterprise SSD", Type: "ssd", Health: "FAILED", Wearout: 5}
		m.CheckDiskHealth("pve1", "n1", disk)
		diskRes := proxmoxDiskCanonicalResourceID("pve1", "n1", "/dev/sdb")
		healthAlert, ok := activeAlertForTest(m, buildCanonicalStateID(diskRes, diskRes+"-health"))
		if !ok || !healthAlert.StartTime.Equal(t2) {
			t.Fatalf("expected disk health alert StartTime=%v, got ok=%t alert=%+v", t2, ok, healthAlert)
		}

		// syncCanonicalHealthAssessmentAlert uses policyNow.
		t3 := t0.Add(15 * time.Minute)
		clock.Store(t3.UnixNano())
		_, _ = m.syncCanonicalHealthAssessmentAlert(canonicalHealthAssessmentAlertParams{
			SpecID:         "agent:h1/custom:fan-health",
			Signal:         "custom-sensor",
			Codes:          customSensorAssessmentCodes,
			Reasons:        []storagehealth.Reason{{Code: "custom_sensor_warning", Severity: storagehealth.RiskWarning, Summary: "Fan slow"}},
			AlertID:        "host-h1-custom-fan",
			AlertType:      "custom-sensor",
			SpecResourceID: "agent:h1/custom:fan",
			ResourceID:     "agent:h1/custom:fan",
			ResourceName:   "h1 - Fan",
			ResourceType:   unifiedresources.ResourceTypeAgent,
		})
		sensorAlert, ok := activeAlertForTest(m, buildCanonicalStateID("agent:h1/custom:fan", "agent:h1/custom:fan-health"))
		if !ok || !sensorAlert.StartTime.Equal(t3) {
			t.Fatalf("expected health assessment alert StartTime=%v, got ok=%t alert=%+v", t3, ok, sensorAlert)
		}
	})
}
