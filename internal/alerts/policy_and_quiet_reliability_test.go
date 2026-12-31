package alerts

import (
	"slices"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/rcourtman/pulse-go-rewrite/internal/alerts/reducer"
	alertspecs "github.com/rcourtman/pulse-go-rewrite/internal/alerts/specs"
	"github.com/rcourtman/pulse-go-rewrite/internal/models"
	"github.com/rcourtman/pulse-go-rewrite/internal/recovery"
	"github.com/rcourtman/pulse-go-rewrite/pkg/proxmox"
)

func TestUpdateConfigResolvesExcludedGuestAlertsAndPropagatesBackupSnapshotTags(t *testing.T) {
	t.Parallel()

	t.Run("guest metrics filesystem and powered-off resolve on prefix blacklist and whitelist saves", func(t *testing.T) {
		t.Parallel()
		m := newTestManager(t)
		m.ClearActiveAlerts()

		cfg := m.GetConfig()
		cfg.Enabled = true
		cfg.GuestDefaults = ThresholdConfig{
			CPU:  &HysteresisThreshold{Trigger: 80, Clear: 70},
			Disk: &HysteresisThreshold{Trigger: 80, Clear: 70},
		}
		cfg.TimeThresholds = map[string]int{}
		cfg.MetricTimeThresholds = map[string]map[string]int{"all": {"cpu": 0, "disk": 0}}
		m.UpdateConfig(cfg)

		devVM := models.VM{
			ID:       "pve1:node1:101",
			VMID:     101,
			Name:     "dev-web",
			Node:     "node1",
			Instance: "pve1",
			Status:   "running",
			CPU:      0.95,
			Disks:    []models.Disk{{Mountpoint: "/data", Device: "/dev/vdb", Total: 1000, Used: 920, Usage: 92}},
		}
		stageVM := models.VM{
			ID:       "pve1:node1:102",
			VMID:     102,
			Name:     "app-stage",
			Node:     "node1",
			Instance: "pve1",
			Status:   "stopped",
			Tags:     []string{"staging"},
		}
		untaggedVM := models.VM{
			ID:       "pve1:node1:103",
			VMID:     103,
			Name:     "misc-worker",
			Node:     "node1",
			Instance: "pve1",
			Status:   "running",
			CPU:      0.95,
		}
		prodVM := models.VM{
			ID:       "pve1:node1:104",
			VMID:     104,
			Name:     "prod-api",
			Node:     "node1",
			Instance: "pve1",
			Status:   "running",
			CPU:      0.95,
			Tags:     []string{"production"},
		}

		m.CheckGuest(devVM, "pve1")
		m.CheckGuest(stageVM, "pve1")
		m.CheckGuest(stageVM, "pve1") // 2 confirmations for powered-off
		m.CheckGuest(untaggedVM, "pve1")
		m.CheckGuest(prodVM, "pve1")

		devCPU := canonicalMetricStateID(devVM.ID, "cpu")
		_, _, diskKey := guestDiskIdentity(devVM.Disks[0], 0)
		devDisk := canonicalMetricStateID(devVM.ID+"-disk-"+diskKey, "disk")
		stageOff := canonicalPoweredStateStateID(stageVM.ID)
		untaggedCPU := canonicalMetricStateID(untaggedVM.ID, "cpu")
		prodCPU := canonicalMetricStateID(prodVM.ID, "cpu")

		for _, id := range []string{devCPU, devDisk, stageOff, untaggedCPU, prodCPU} {
			testRequireActiveAlert(t, m, id)
		}

		// IgnoredGuestPrefixes resolves dev-web CPU and per-filesystem disk alerts immediately.
		cfg = m.GetConfig()
		cfg.IgnoredGuestPrefixes = []string{"dev-"}
		m.UpdateConfig(cfg)
		assertAlertMissing(t, m, devCPU)
		assertAlertMissing(t, m, devDisk)
		testRequireActiveAlert(t, m, stageOff)
		testRequireActiveAlert(t, m, prodCPU)

		// GuestTagBlacklist resolves stage-db powered-off alert immediately.
		cfg = m.GetConfig()
		cfg.GuestTagBlacklist = []string{"staging"}
		m.UpdateConfig(cfg)
		assertAlertMissing(t, m, stageOff)
		testRequireActiveAlert(t, m, untaggedCPU)
		testRequireActiveAlert(t, m, prodCPU)

		// GuestTagWhitelist resolves untagged guest immediately while keeping tagged production guest open.
		cfg = m.GetConfig()
		cfg.GuestTagWhitelist = []string{"production"}
		m.UpdateConfig(cfg)
		assertAlertMissing(t, m, untaggedCPU)
		testRequireActiveAlert(t, m, prodCPU)
	})

	t.Run("backup and snapshot alerts carry guest tags and resolve on exclusion save while keeping orphans and legacy tagless alerts", func(t *testing.T) {
		t.Parallel()
		m := newTestManager(t)
		m.ClearActiveAlerts()

		alertOrphaned := true
		cfg := m.GetConfig()
		cfg.Enabled = true
		cfg.BackupDefaults = BackupAlertConfig{
			Enabled:       true,
			WarningDays:   7,
			CriticalDays:  14,
			AlertOrphaned: &alertOrphaned,
		}
		cfg.SnapshotDefaults = SnapshotAlertConfig{
			Enabled:      true,
			WarningDays:  10,
			CriticalDays: 20,
		}
		m.UpdateConfig(cfg)

		now := time.Now().UTC()
		oldBackup := now.Add(-10 * 24 * time.Hour)
		oldSnap := now.Add(-15 * 24 * time.Hour)

		devKey := BuildGuestKey("pve1", "node1", 201)
		stageKey := BuildGuestKey("pve1", "node1", 202)
		prodKey := BuildGuestKey("pve1", "node1", 203)
		orphanKey := BuildGuestKey("pve1", "node1", 299)

		guestsByKey := map[string]GuestLookup{
			devKey:   {ResourceID: devKey, Name: "dev-cache", Instance: "pve1", Node: "node1", Type: "qemu", VMID: 201, Tags: []string{"production"}},
			stageKey: {ResourceID: stageKey, Name: "api-stage", Instance: "pve1", Node: "node1", Type: "qemu", VMID: 202, Tags: []string{"staging"}},
			prodKey:  {ResourceID: prodKey, Name: "prod-db", Instance: "pve1", Node: "node1", Type: "qemu", VMID: 203, Tags: []string{"production"}},
		}
		guestsByVMID := map[string][]GuestLookup{
			"201": {guestsByKey[devKey]},
			"202": {guestsByKey[stageKey]},
			"203": {guestsByKey[prodKey]},
		}
		rollups := []recovery.ProtectionRollup{
			{
				RollupID:      "rollup-dev",
				Providers:     []recovery.Provider{recovery.ProviderProxmoxPVE},
				LastSuccessAt: &oldBackup,
				LastOutcome:   recovery.OutcomeSuccess,
				SubjectRef:    &recovery.ExternalRef{Type: "proxmox-vm", ID: devKey, Name: "dev-cache"},
			},
			{
				RollupID:      "rollup-stage",
				Providers:     []recovery.Provider{recovery.ProviderProxmoxPVE},
				LastSuccessAt: &oldBackup,
				LastOutcome:   recovery.OutcomeSuccess,
				SubjectRef:    &recovery.ExternalRef{Type: "proxmox-vm", ID: stageKey, Name: "api-stage"},
			},
			{
				RollupID:      "rollup-prod",
				Providers:     []recovery.Provider{recovery.ProviderProxmoxPVE},
				LastSuccessAt: &oldBackup,
				LastOutcome:   recovery.OutcomeSuccess,
				SubjectRef:    &recovery.ExternalRef{Type: "proxmox-vm", ID: prodKey, Name: "prod-db"},
			},
			{
				RollupID:      "rollup-orphan",
				Providers:     []recovery.Provider{recovery.ProviderProxmoxPVE},
				LastSuccessAt: &oldBackup,
				LastOutcome:   recovery.OutcomeSuccess,
				SubjectRef:    &recovery.ExternalRef{Type: "proxmox-vm", ID: orphanKey, Name: "dev-deleted"},
			},
		}
		snapshots := []models.GuestSnapshot{
			{ID: "snap-dev", Instance: "pve1", Node: "node1", VMID: 201, Type: "qemu", Name: "pre-upgrade", Time: oldSnap},
			{ID: "snap-stage", Instance: "pve1", Node: "node1", VMID: 202, Type: "qemu", Name: "pre-upgrade", Time: oldSnap},
			{ID: "snap-prod", Instance: "pve1", Node: "node1", VMID: 203, Type: "qemu", Name: "pre-upgrade", Time: oldSnap},
		}

		m.CheckBackups(rollups, guestsByKey, guestsByVMID)
		m.CheckSnapshotsForInstance("pve1", snapshots, guestsByKey)

		devBackupID := buildCanonicalStateID(devKey, devKey+"-backup-age")
		stageBackupID := buildCanonicalStateID(stageKey, stageKey+"-backup-age")
		prodBackupID := buildCanonicalStateID(prodKey, prodKey+"-backup-age")
		orphanBackupID := buildCanonicalStateID(orphanKey, orphanKey+"-backup-age")
		devSnapID := buildCanonicalStateID(devKey, devKey+"/snapshot:snap-dev")
		stageSnapID := buildCanonicalStateID(stageKey, stageKey+"/snapshot:snap-stage")
		prodSnapID := buildCanonicalStateID(prodKey, prodKey+"/snapshot:snap-prod")

		// Verify tags are stamped onto active backup and snapshot alerts for tag-filter routing.
		prodBackup := testRequireActiveAlert(t, m, prodBackupID)
		if tags, ok := metadataStringsValue(prodBackup.Metadata, "tags"); !ok || !slices.Equal(tags, []string{"production"}) {
			t.Fatalf("prod backup tags = %v (ok=%v), want [production]", tags, ok)
		}
		prodSnap := testRequireActiveAlert(t, m, prodSnapID)
		if tags, ok := metadataStringsValue(prodSnap.Metadata, "tags"); !ok || !slices.Equal(tags, []string{"production"}) {
			t.Fatalf("prod snapshot tags = %v (ok=%v), want [production]", tags, ok)
		}

		// Seed a pre-upgrade persisted backup alert without a "tags" metadata key.
		legacyKey := BuildGuestKey("pve1", "node1", 204)
		legacyID := buildCanonicalStateID(legacyKey, legacyKey+"-backup-age")
		m.mu.Lock()
		m.activeAlerts[legacyID] = &Alert{
			ID:           legacyID,
			Type:         "backup-age",
			Level:        AlertLevelWarning,
			ResourceID:   legacyKey,
			ResourceName: "legacy-vm backup",
			Instance:     "pve1",
			Node:         "node1",
			Value:        10,
			Metadata: map[string]interface{}{
				"ageDays":   10.0,
				"guestName": "legacy-vm",
				"guestVmid": 204,
				"orphaned":  false,
			},
		}
		m.mu.Unlock()

		// Saving exclusions resolves dev- (prefix) and stage (blacklist/whitelist),
		// keeps prod-db, keeps orphaned backup, and keeps pre-upgrade tagless alert on whitelist.
		cfg = m.GetConfig()
		cfg.IgnoredGuestPrefixes = []string{"dev-"}
		cfg.GuestTagWhitelist = []string{"production"}
		m.UpdateConfig(cfg)

		assertAlertMissing(t, m, devBackupID)
		assertAlertMissing(t, m, devSnapID)
		assertAlertMissing(t, m, stageBackupID)
		assertAlertMissing(t, m, stageSnapID)
		testRequireActiveAlert(t, m, prodBackupID)
		testRequireActiveAlert(t, m, prodSnapID)
		testRequireActiveAlert(t, m, orphanBackupID)
		testRequireActiveAlert(t, m, legacyID)
	})
}

func TestPMGCriticalAlertsCategorizedForQuietHours(t *testing.T) {
	t.Parallel()

	pmgTypes := []string{
		"queue-total",
		"quarantine-spam",
		"quarantine-virus",
		"anomaly-spamIn",
		"anomaly-spamOut",
		"anomaly-virusIn",
		"anomaly-virusOut",
	}
	for _, alertType := range pmgTypes {
		alert := &Alert{Type: alertType, Level: AlertLevelCritical}
		if got := quietHoursCategoryForAlert(alert); got != "performance" {
			t.Errorf("quietHoursCategoryForAlert(%q) = %q, want performance", alertType, got)
		}
		if suppressed, reason := quietHoursSuppressionForAlert(alert, QuietHoursSuppression{Performance: true}); !suppressed || reason != "performance" {
			t.Errorf("quietHoursSuppressionForAlert(%q, Performance=true) = (%v, %q), want (true, performance)", alertType, suppressed, reason)
		}
		if suppressed, _ := quietHoursSuppressionForAlert(alert, QuietHoursSuppression{Storage: true, Offline: true}); suppressed {
			t.Errorf("quietHoursSuppressionForAlert(%q, Performance=false) = true, want false", alertType)
		}
	}
}

func TestMaintenanceDispatchSetsNotificationHeldAndUsesPolicyClock(t *testing.T) {
	t.Parallel()

	m := newTestManager(t)
	now := time.Date(2026, 12, 31, 6, 0, 0, 0, time.UTC)
	m.mu.Lock()
	m.now = func() time.Time { return now }
	m.mu.Unlock()

	cfg := m.GetConfig()
	cfg.Enabled = true
	cfg.ActivationState = ActivationActive
	m.UpdateConfig(cfg)

	maintStart := now.Add(-5 * time.Minute)
	maintEnd := now.Add(30 * time.Minute)
	m.SetOperatorIntentContextResolver(func(resourceID string, at time.Time) (OperatorIntentContext, bool) {
		if resourceID != "node-maint-clock" {
			return OperatorIntentContext{}, false
		}
		return OperatorIntentContext{
			MaintenanceStartAt: &maintStart,
			MaintenanceEndAt:   &maintEnd,
			MaintenanceReason:  "kernel patch",
		}, true
	})

	// setActiveAlertNoLock must honor policyNow (inside synthetic window even though wall clock differs).
	storageKey, blockedAlert := testNewCanonicalAlert("node-maint-clock", canonicalConnectivitySpecID("node-maint-clock"), string(alertspecs.AlertSpecKindConnectivity), "connectivity")
	m.mu.Lock()
	admitted := m.setActiveAlertNoLock(storageKey, blockedAlert)
	m.mu.Unlock()
	if admitted {
		t.Fatal("expected setActiveAlertNoLock to reject admission during synthetic policyNow maintenance window")
	}

	// An existing open alert whose dispatch hits operator_maintenance must set NotificationHeld
	// so sendHeldNotifications delivers it once the window ends.
	var delivered atomic.Int32
	m.SetAlertCallback(func(*Alert) { delivered.Add(1) })

	alert := &Alert{
		ID:           storageKey,
		Type:         "connectivity",
		Level:        AlertLevelCritical,
		ResourceID:   "node-maint-clock",
		ResourceName: "pve-maint",
		StartTime:    now.Add(-10 * time.Minute),
		LastSeen:     now,
	}
	backfillCanonicalIdentity(alert)
	m.mu.Lock()
	m.activeAlerts[storageKey] = alert
	var diag notificationPolicyDiagnostics
	sent := m.dispatchAlertLocked(alert, false, &diag)
	heldDuringMaint := alert.NotificationHeld
	m.mu.Unlock()
	diag.emit()

	if sent || delivered.Load() != 0 {
		t.Fatalf("expected dispatch during maintenance to suppress (sent=%v delivered=%d)", sent, delivered.Load())
	}
	if !heldDuringMaint {
		t.Fatal("expected dispatchAlertLocked during operator_maintenance to set NotificationHeld=true")
	}

	// Advance policy clock past maintenance end: sendHeldNotifications must now deliver once.
	m.mu.Lock()
	now = maintEnd.Add(time.Minute)
	m.mu.Unlock()
	m.sendHeldNotifications()
	m.callbackWG.Wait()

	if delivered.Load() != 1 {
		t.Fatalf("delivered after maintenance end = %d, want 1", delivered.Load())
	}
	m.mu.RLock()
	heldAfter := m.activeAlerts[storageKey].NotificationHeld
	m.mu.RUnlock()
	if heldAfter {
		t.Fatal("expected NotificationHeld to clear after delivery")
	}

	// ReconcileOperatorIntentState must also honor policyNow when entering a future window.
	m.mu.Lock()
	now = maintStart.Add(time.Minute)
	m.mu.Unlock()
	if cleared := m.ReconcileOperatorIntentState(); cleared != 1 {
		t.Fatalf("ReconcileOperatorIntentState cleared %d alerts during synthetic maintenance window, want 1", cleared)
	}
}

func TestSilentHostAgentRespectsDisableAndDiskTempType(t *testing.T) {
	t.Parallel()

	m := newTestManager(t)
	m.ClearActiveAlerts()

	cfg := m.GetConfig()
	cfg.Enabled = true
	cfg.AgentDefaults = ThresholdConfig{
		CPU:             &HysteresisThreshold{Trigger: 80, Clear: 70},
		DiskTemperature: &HysteresisThreshold{Trigger: 55, Clear: 48},
	}
	cfg.TimeThresholds = map[string]int{}
	cfg.MetricTimeThresholds = map[string]map[string]int{"all": {"cpu": 0, "disktemperature": 0}}
	m.UpdateConfig(cfg)

	host := models.Host{
		ID:           "agent-silent-1",
		Hostname:     "pve1",
		LinkedNodeID: "pve1-node1",
		Status:       "online",
		CPUUsage:     95,
		Sensors: models.HostSensorSummary{
			SMART: []models.HostDiskSMART{{Device: "/dev/sda", Type: "sata", Temperature: 62}},
		},
	}
	m.CheckHost(host)

	cpuStateID := canonicalMetricStateID(hostResourceID(host.ID), "cpu")
	tempResourceID := hostDiskTemperatureResourceID(host.ID, "/dev/sda")
	tempStateID := canonicalMetricStateID(tempResourceID, "diskTemperature")
	testRequireActiveAlert(t, m, cpuStateID)
	testRequireActiveAlert(t, m, tempStateID)

	// Confirm the agent silent and attach node instance/name via a node poll.
	m.markHostAgentSilent(host, true)
	node := models.Node{
		ID:               "pve1-node1",
		Name:             "pve1",
		Instance:         "lab",
		Status:           "online",
		ConnectionHealth: "healthy",
		CPU:              0.92,
	}
	m.CheckNode(node)

	// Fallback Proxmox disk temperature evaluation must keep agent-disk wording (not "Agent disk temperature").
	m.CheckProxmoxDiskTemperature("lab", "pve1", ProxmoxDiskTemperatureReading{
		Disk:    proxmox.Disk{DevPath: "/dev/sda", Model: "Samsung SSD", Type: "sata"},
		Celsius: 64,
	})
	tempAlert := testRequireActiveAlert(t, m, tempStateID)
	if strings.HasPrefix(tempAlert.Message, "Agent ") {
		t.Fatalf("silent agent disk temperature message = %q, want Disk classification (agent-disk)", tempAlert.Message)
	}
	if rt := alertMetadataResourceType(tempAlert); rt != hostDiskAlertResourceType {
		t.Fatalf("silent agent disk temperature resourceType = %q, want %q", rt, hostDiskAlertResourceType)
	}

	// If alerts for this agent are disabled (without calling UpdateConfig, e.g. restored state),
	// silent-agent fallback must release rather than keep disabled alerts open.
	m.mu.Lock()
	m.config.Overrides[hostResourceID(host.ID)] = ThresholdConfig{Disabled: true}
	m.mu.Unlock()

	m.CheckNode(node)
	m.CheckProxmoxDiskTemperature("lab", "pve1", ProxmoxDiskTemperatureReading{
		Disk:    proxmox.Disk{DevPath: "/dev/sda", Model: "Samsung SSD", Type: "sata"},
		Celsius: 65,
	})
	assertAlertMissing(t, m, cpuStateID)
	assertAlertMissing(t, m, tempStateID)
}

func TestUpdateConfigDropsPendingRunsWhenMetricOrDockerThresholdsDisabled(t *testing.T) {
	t.Parallel()

	t.Run("disabling metric threshold drops pending sustained-for and intent runs across node guest and agent", func(t *testing.T) {
		t.Parallel()
		m, clock := newMetricStatusTestManager(t)

		cfg := m.GetConfig()
		cfg.Enabled = true
		cfg.NodeDefaults = ThresholdConfig{CPU: &HysteresisThreshold{Trigger: 80, Clear: 70}}
		cfg.GuestDefaults = ThresholdConfig{CPU: &HysteresisThreshold{Trigger: 80, Clear: 70}}
		cfg.AgentDefaults = ThresholdConfig{Disk: &HysteresisThreshold{Trigger: 80, Clear: 70}}
		cfg.MetricTimeThresholds = map[string]map[string]int{"all": {"cpu": 120, "disk": 120}}
		m.UpdateConfig(cfg)

		node := models.Node{ID: "node-p1", Name: "pve1", Instance: "lab", Status: "online", CPU: 0.95}
		guest := models.VM{ID: "lab:pve1:100", VMID: 100, Name: "web", Node: "pve1", Instance: "lab", Status: "running", CPU: 0.95}
		host := models.Host{
			ID:     "host-p1",
			Status: "online",
			Disks:  []models.Disk{{Mountpoint: "/", Device: "/dev/sda1", Total: 1000, Used: 920, Usage: 92}},
		}
		diskResID, _ := hostDiskResourceID(host, host.Disks[0])

		m.CheckNode(node)
		m.CheckGuest(guest, "lab")
		m.CheckHost(host)

		// Advance almost through the 120s delay, then disable the three metric thresholds via UpdateConfig.
		clock.advance(110 * time.Second)
		cfg = m.GetConfig()
		cfg.NodeDefaults.CPU = &HysteresisThreshold{Trigger: 0, Clear: 0}
		cfg.GuestDefaults.CPU = &HysteresisThreshold{Trigger: 0, Clear: 0}
		cfg.AgentDefaults.Disk = &HysteresisThreshold{Trigger: 0, Clear: 0}
		m.UpdateConfig(cfg)

		// Re-enable before any poll runs: stale pending runs must be gone.
		cfg = m.GetConfig()
		cfg.NodeDefaults.CPU = &HysteresisThreshold{Trigger: 80, Clear: 70}
		cfg.GuestDefaults.CPU = &HysteresisThreshold{Trigger: 80, Clear: 70}
		cfg.AgentDefaults.Disk = &HysteresisThreshold{Trigger: 80, Clear: 70}
		m.UpdateConfig(cfg)

		// 10s after re-enable (would exceed original 120s if stale run survived) must still be pending.
		clock.advance(10 * time.Second)
		m.CheckNode(node)
		m.CheckGuest(guest, "lab")
		m.CheckHost(host)
		assertAlertMissing(t, m, canonicalMetricStateID(node.ID, "cpu"))
		assertAlertMissing(t, m, canonicalMetricStateID(guest.ID, "cpu"))
		assertAlertMissing(t, m, canonicalMetricStateID(diskResID, "disk"))

		// Full fresh 120s later must fire.
		clock.advance(120 * time.Second)
		m.CheckNode(node)
		m.CheckGuest(guest, "lab")
		m.CheckHost(host)
		testRequireActiveAlert(t, m, canonicalMetricStateID(node.ID, "cpu"))
		testRequireActiveAlert(t, m, canonicalMetricStateID(guest.ID, "cpu"))
		testRequireActiveAlert(t, m, canonicalMetricStateID(diskResID, "disk"))
	})

	t.Run("custom rule enabling guest CPU preserves pending guest CPU run when GuestDefaults CPU is off", func(t *testing.T) {
		t.Parallel()
		m, clock := newMetricStatusTestManager(t)

		cfg := m.GetConfig()
		cfg.Enabled = true
		cfg.GuestDefaults = ThresholdConfig{CPU: &HysteresisThreshold{Trigger: 80, Clear: 70}}
		cfg.CustomRules = []CustomAlertRule{
			{
				ID:       "rule-cpu",
				Name:     "High CPU rule",
				Enabled:  true,
				Priority: 10,
				Thresholds: ThresholdConfig{
					CPU: &HysteresisThreshold{Trigger: 75, Clear: 65},
				},
			},
		}
		cfg.MetricTimeThresholds = map[string]map[string]int{"all": {"cpu": 120}}
		m.UpdateConfig(cfg)

		guest := models.VM{ID: "lab:pve1:105", VMID: 105, Name: "ruled-vm", Node: "pve1", Instance: "lab", Status: "running", CPU: 0.90}
		m.CheckGuest(guest, "lab")

		// Turn GuestDefaults.CPU off while CustomRule still enables CPU: pending run must survive.
		clock.advance(60 * time.Second)
		cfg = m.GetConfig()
		cfg.GuestDefaults.CPU = &HysteresisThreshold{Trigger: 0, Clear: 0}
		m.UpdateConfig(cfg)

		clock.advance(60 * time.Second)
		m.CheckGuest(guest, "lab")
		testRequireActiveAlert(t, m, canonicalMetricStateID(guest.ID, "cpu"))
	})

	t.Run("disabling Docker and backup thresholds drops pending discrete runs", func(t *testing.T) {
		t.Parallel()
		m := newTestManager(t)
		now := time.Date(2026, 12, 31, 6, 30, 0, 0, time.UTC)

		containerRes := DockerContainerResourceID("dh1", "cid1", "web")
		serviceRes := DockerServiceResourceID("dh1", "svc1", "api")
		backupRes := BuildGuestKey("pve1", "node1", 301)

		m.mu.Lock()
		m.core.ApplyDiscrete(reducer.DiscreteSignal{ResourceID: containerRes, ResourceType: "app-container", Key: containerRes + "-restart-loop", Matched: true, ObservedAt: now}, reducer.DiscreteRule{Confirmations: 3})
		m.core.ApplyDiscrete(reducer.DiscreteSignal{ResourceID: containerRes, ResourceType: "app-container", Key: containerRes + "-memory-limit", Matched: true, ObservedAt: now}, reducer.DiscreteRule{Confirmations: 3})
		m.core.ApplyDiscrete(reducer.DiscreteSignal{ResourceID: serviceRes, ResourceType: "docker-service", Key: canonicalServiceGapSpecID(serviceRes), Matched: true, ObservedAt: now}, reducer.DiscreteRule{Confirmations: 3})
		m.core.ApplyDiscrete(reducer.DiscreteSignal{ResourceID: backupRes, ResourceType: "vm", Key: backupRes + "-backup-age", Matched: true, ObservedAt: now}, reducer.DiscreteRule{Confirmations: 3})
		m.mu.Unlock()

		cfg := m.GetConfig()
		cfg.Enabled = true
		cfg.DockerDefaults.RestartCount = 0
		cfg.DockerDefaults.MemoryWarnPct = 0
		cfg.DockerDefaults.MemoryCriticalPct = 0
		cfg.DockerDefaults.ServiceWarnGapPct = 0
		cfg.DockerDefaults.ServiceCritGapPct = 0
		cfg.BackupDefaults = BackupAlertConfig{Enabled: true, WarningDays: 0, CriticalDays: 0}
		m.UpdateConfig(cfg)

		m.mu.RLock()
		defer m.mu.RUnlock()
		for _, pair := range [][2]string{
			{containerRes, containerRes + "-restart-loop"},
			{containerRes, containerRes + "-memory-limit"},
			{serviceRes, canonicalServiceGapSpecID(serviceRes)},
			{backupRes, backupRes + "-backup-age"},
		} {
			if _, ok := m.core.Incident(pair[0], pair[1]); ok {
				t.Errorf("expected pending incident (%s, %s) to be dropped when threshold disabled", pair[0], pair[1])
			}
		}
	})
}
