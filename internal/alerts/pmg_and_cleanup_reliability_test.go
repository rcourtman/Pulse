package alerts

import (
	"fmt"
	"sync"
	"testing"
	"time"

	"github.com/rcourtman/pulse-go-rewrite/internal/alerts/reducer"
	"github.com/rcourtman/pulse-go-rewrite/internal/models"
	"github.com/rcourtman/pulse-go-rewrite/internal/recovery"
	"github.com/rcourtman/pulse-go-rewrite/internal/storagehealth"
	"github.com/rcourtman/pulse-go-rewrite/internal/unifiedresources"
)

// Regression: SyncUnifiedResourceIncidents previously copied m.config.Overrides
// under RLock and read the map after unlocking, racing with UpdateConfig's
// normalizeOverrides writes.
func TestSyncUnifiedResourceIncidentsConcurrentWithUpdateConfig(t *testing.T) {
	t.Parallel()
	m := newTestManager(t)

	resID := "storage:tank"
	resources := []unifiedresources.Resource{
		{
			ID:         resID,
			Type:       unifiedresources.ResourceTypeStorage,
			Name:       "tank",
			ParentName: "truenas-main",
			Sources:    []unifiedresources.DataSource{unifiedresources.SourceTrueNAS},
			Storage: &unifiedresources.StorageMeta{
				Platform:   "truenas",
				Topology:   "pool",
				Protection: "zfs",
				IsZFS:      true,
			},
			Incidents: []unifiedresources.ResourceIncident{
				{
					Provider: "truenas",
					NativeID: "alert-1",
					Code:     "truenas_volume_status",
					Severity: storagehealth.RiskWarning,
					Summary:  "Pool tank is DEGRADED",
				},
			},
		},
	}

	var wg sync.WaitGroup
	wg.Add(2)
	go func() {
		defer wg.Done()
		for i := 0; i < 60; i++ {
			m.SyncUnifiedResourceIncidents(resources)
		}
	}()
	go func() {
		defer wg.Done()
		for i := 0; i < 60; i++ {
			cfg := m.GetConfig()
			cfg.Overrides = map[string]ThresholdConfig{
				resID: {Disabled: i%2 == 0},
			}
			m.UpdateConfig(cfg)
		}
	}()
	wg.Wait()
}

// Regression: checkPMGAnomalies previously read tracker.Samples outside m.mu
// (racing with concurrent appends) and left pending confirmation runs alive
// across >90-minute timestamp discontinuities.
func TestCheckPMGAnomaliesConcurrentSamplesAndGapInterrupt(t *testing.T) {
	t.Parallel()

	t.Run("concurrent anomaly checks do not race on tracker samples", func(t *testing.T) {
		t.Parallel()
		m := newTestManager(t)
		start := time.Now().Add(-30 * time.Hour)
		for i := 0; i < 24; i++ {
			m.checkPMGAnomalies(models.PMGInstance{
				ID:   "pmg-race",
				Name: "PMG Race",
				MailCount: []models.PMGMailCountPoint{{
					Timestamp: start.Add(time.Duration(i) * time.Hour),
					SpamIn:    10,
				}},
			}, PMGThresholdConfig{})
		}

		var wg sync.WaitGroup
		wg.Add(2)
		for g := 0; g < 2; g++ {
			offset := g
			go func() {
				defer wg.Done()
				for i := 0; i < 40; i++ {
					ts := start.Add(time.Duration(24+i*2+offset) * time.Minute)
					m.checkPMGAnomalies(models.PMGInstance{
						ID:   "pmg-race",
						Name: "PMG Race",
						MailCount: []models.PMGMailCountPoint{{
							Timestamp: ts,
							SpamIn:    10 + float64(i%5),
						}},
					}, PMGThresholdConfig{})
				}
			}()
		}
		wg.Wait()
	})

	t.Run("timestamp gap over 90 minutes drops pending anomaly confirmation", func(t *testing.T) {
		t.Parallel()
		m := newTestManager(t)
		pmgID := "pmg-gap"
		feed := func(ts time.Time, spamIn float64) {
			m.checkPMGAnomalies(models.PMGInstance{
				ID:   pmgID,
				Name: "PMG Gap",
				MailCount: []models.PMGMailCountPoint{{
					Timestamp: ts,
					SpamIn:    spamIn,
				}},
			}, PMGThresholdConfig{})
		}

		base := time.Now().Add(-40 * time.Hour)
		for i := 0; i < 24; i++ {
			feed(base.Add(time.Duration(i)*time.Hour), 10)
		}
		spikeTime := base.Add(24 * time.Hour)
		feed(spikeTime, 100)

		m.mu.Lock()
		pendingBeforeGap := testCoreIsPending(m, pmgID, pmgID+"-anomaly-spamIn")
		m.mu.Unlock()
		if !pendingBeforeGap {
			t.Fatal("expected pending anomaly confirmation after first spike")
		}

		// >90m gap resets history and must drop the pre-gap pending confirmation.
		afterGap := spikeTime.Add(2 * time.Hour)
		feed(afterGap, 10)

		m.mu.Lock()
		pendingAfterGap := testCoreIsPending(m, pmgID, pmgID+"-anomaly-spamIn")
		m.mu.Unlock()
		if pendingAfterGap {
			t.Fatal("expected >90m data gap to drop pending anomaly confirmation run")
		}

		// Re-warm 12 steady samples and send one spike: must start fresh as pending, not fire immediately.
		for i := 1; i < 12; i++ {
			feed(afterGap.Add(time.Duration(i)*time.Hour), 10)
		}
		feed(afterGap.Add(12*time.Hour), 100)
		if alerts := m.GetActiveAlerts(); len(alerts) != 0 {
			t.Fatalf("expected first post-gap spike to stay pending, got active alerts: %+v", alerts)
		}
	})
}

// Regression: turning off PMG queue/age/quarantine thresholds (0) or raising
// them previously left active alerts stuck both on UpdateConfig and CheckPMG.
func TestPMGThresholdDisableAndConfigUpdateResolvesAlerts(t *testing.T) {
	t.Parallel()

	t.Run("UpdateConfig resolves disabled and raised PMG thresholds", func(t *testing.T) {
		t.Parallel()
		m := newTestManager(t)
		cfg := m.GetConfig()
		cfg.PMGDefaults = PMGThresholdConfig{
			QueueTotalWarning:       100,
			QueueTotalCritical:      200,
			DeferredQueueWarn:       50,
			DeferredQueueCritical:   100,
			HoldQueueWarn:           20,
			HoldQueueCritical:       40,
			OldestMessageWarnMins:   30,
			OldestMessageCritMins:   60,
			QuarantineSpamWarn:      100,
			QuarantineSpamCritical:  200,
			QuarantineVirusWarn:     10,
			QuarantineVirusCritical: 20,
		}
		m.UpdateConfig(cfg)

		pmg := models.PMGInstance{
			ID:               "pmg-cfg",
			Name:             "PMG Cfg",
			Host:             "pmg.lan",
			Status:           "online",
			ConnectionHealth: "healthy",
			Nodes: []models.PMGNodeStatus{{
				Name: "relay1",
				QueueStatus: &models.PMGQueueStatus{
					Total:     120,
					Deferred:  60,
					Hold:      25,
					OldestAge: 40 * 60,
				},
			}},
			Quarantine: &models.PMGQuarantineTotals{Spam: 150, Virus: 15},
		}
		m.CheckPMG(pmg)
		if got := len(m.GetActiveAlerts()); got != 10 {
			t.Fatalf("expected 10 active PMG alerts (4 instance + 4 node + 2 quarantine), got %d", got)
		}

		// Raise queue-total so instance (120 < 150) resolves while scaled node
		// threshold (0.6*150 = 90 <= 120) stays active, and turn off deferred,
		// hold, oldest-message, and spam quarantine.
		cfg = m.GetConfig()
		cfg.PMGDefaults.QueueTotalWarning = 150
		cfg.PMGDefaults.QueueTotalCritical = 300
		cfg.PMGDefaults.DeferredQueueWarn = 0
		cfg.PMGDefaults.DeferredQueueCritical = 0
		cfg.PMGDefaults.HoldQueueWarn = 0
		cfg.PMGDefaults.HoldQueueCritical = 0
		cfg.PMGDefaults.OldestMessageWarnMins = 0
		cfg.PMGDefaults.OldestMessageCritMins = 0
		cfg.PMGDefaults.QuarantineSpamWarn = 0
		cfg.PMGDefaults.QuarantineSpamCritical = 0
		cfg.PMGDefaults.QuarantineGrowthWarnPct = 0
		cfg.PMGDefaults.QuarantineGrowthWarnMin = 0
		cfg.PMGDefaults.QuarantineGrowthCritPct = 0
		cfg.PMGDefaults.QuarantineGrowthCritMin = 0
		m.UpdateConfig(cfg)

		remaining := make(map[string]bool)
		for _, a := range m.GetActiveAlerts() {
			remaining[a.CanonicalSpecID] = true
		}
		wantRemaining := map[string]bool{
			"pmg-cfg-relay1-queue-total": true,
			"pmg-cfg-quarantine-virus":   true,
		}
		if len(remaining) != len(wantRemaining) {
			t.Fatalf("remaining PMG alerts = %v, want %v", remaining, wantRemaining)
		}
		for specID := range wantRemaining {
			if !remaining[specID] {
				t.Fatalf("expected %s to remain active; remaining=%v", specID, remaining)
			}
		}
	})

	t.Run("CheckPMG clears alerts when thresholds are 0 even with missing readings", func(t *testing.T) {
		t.Parallel()
		m := newTestManager(t)
		m.mu.Lock()
		m.config.PMGDefaults = PMGThresholdConfig{
			QueueTotalWarning:     100,
			DeferredQueueWarn:     50,
			HoldQueueWarn:         20,
			OldestMessageWarnMins: 30,
		}
		m.mu.Unlock()

		pmg := models.PMGInstance{
			ID:               "pmg-zero",
			Name:             "PMG Zero",
			Host:             "pmg.lan",
			Status:           "online",
			ConnectionHealth: "healthy",
			Nodes: []models.PMGNodeStatus{{
				Name: "relay1",
				QueueStatus: &models.PMGQueueStatus{
					Total:     120,
					Deferred:  60,
					Hold:      25,
					OldestAge: 40 * 60,
				},
			}},
		}
		m.CheckPMG(pmg)
		if got := len(m.GetActiveAlerts()); got != 8 {
			t.Fatalf("expected 8 active PMG queue/age alerts, got %d", got)
		}

		// Disable thresholds directly without UpdateConfig and pass negative/unobserved readings.
		m.mu.Lock()
		m.config.PMGDefaults = PMGThresholdConfig{}
		m.mu.Unlock()
		pmg.Nodes[0].QueueStatus.OldestAge = -1
		m.CheckPMGWithNodeQueueObservations(pmg, map[string]PMGNodeQueueObservation{
			"relay1": {TotalObserved: false, DeferredObserved: false, HoldObserved: false, AgeBounded: false},
		})
		if got := m.GetActiveAlerts(); len(got) != 0 {
			t.Fatalf("expected all disabled PMG queue/age alerts to clear, got %+v", got)
		}
	})

	t.Run("checkPMGOffline honors DisableAllPMGOffline", func(t *testing.T) {
		t.Parallel()
		m := newTestManager(t)
		m.mu.Lock()
		m.config.DisableAllPMGOffline = true
		m.mu.Unlock()

		pmg := models.PMGInstance{ID: "pmg-off", Name: "PMG Off", Status: "offline"}
		for i := 0; i < 4; i++ {
			m.checkPMGOffline(pmg)
		}
		if got := m.GetActiveAlerts(); len(got) != 0 {
			t.Fatalf("expected no offline alert when DisableAllPMGOffline is true, got %+v", got)
		}
	})
}

// Regression: CleanupAlertsForNodes previously retired orphaned/non-PVE
// backup-age alerts whose Node was empty or removed, causing CheckBackups to
// re-fire them on every cycle.
func TestCleanupAlertsForNodesPreservesBackupAgeAlerts(t *testing.T) {
	t.Parallel()
	m := newTestManager(t)

	cfg := m.GetConfig()
	cfg.BackupDefaults.Enabled = true
	cfg.BackupDefaults.WarningDays = 7
	cfg.BackupDefaults.CriticalDays = 14
	alertOrphaned := true
	cfg.BackupDefaults.AlertOrphaned = &alertOrphaned
	m.UpdateConfig(cfg)

	old := time.Now().Add(-20 * 24 * time.Hour)
	m.CheckBackups([]recovery.ProtectionRollup{
		{
			RollupID:      "ext-pbs-orphan-999",
			Providers:     []recovery.Provider{recovery.ProviderProxmoxPBS},
			LastSuccessAt: &old,
			SubjectRef: &recovery.ExternalRef{
				ID:   "999",
				Name: "orphan-vm",
				Type: "qemu",
			},
		},
		{
			RollupID:      "pve-gone-node-100",
			Providers:     []recovery.Provider{recovery.ProviderProxmoxPVE},
			LastSuccessAt: &old,
			SubjectRef: &recovery.ExternalRef{
				ID:   "pve1:gone-node:100",
				Name: "gone-vm",
				Type: "qemu",
			},
		},
	}, nil, nil)

	// Control: plain guest metric alert on a removed PVE node should still be removed.
	m.CheckUnifiedResource(&UnifiedResourceInput{
		ID:       "pve1:gone-node:101",
		Type:     "vm",
		Name:     "vm-101",
		Node:     "gone-node",
		Instance: "pve1",
		CPU:      &UnifiedResourceMetric{Percent: 99},
	})
	if got := len(m.GetActiveAlerts()); got < 2 {
		t.Fatalf("expected backup-age alerts to be active, got %d", got)
	}

	m.CleanupAlertsForNodes(map[string]bool{"pve1": true})

	orphanKey := buildCanonicalStateID("backup-subject:ext-pbs-orphan-999", "backup-subject:ext-pbs-orphan-999-backup-age")
	pveKey := buildCanonicalStateID("pve1:gone-node:100", "pve1:gone-node:100-backup-age")
	if _, ok := testLookupActiveAlert(t, m, orphanKey); !ok {
		t.Fatal("expected orphaned PBS backup-age alert to survive CleanupAlertsForNodes")
	}
	if _, ok := testLookupActiveAlert(t, m, pveKey); !ok {
		t.Fatal("expected PVE backup-age alert to survive CleanupAlertsForNodes")
	}
	if _, ok := testLookupActiveAlert(t, m, canonicalMetricStateID("pve1:gone-node:101", "cpu")); ok {
		t.Fatal("expected removed-node guest CPU alert to still be cleaned up")
	}
}

// Regression: ClearActiveAlerts previously returned early when activeAlerts was
// empty (skipping m.core.Reset and trackers) and left unifiedIncident, flapping,
// PMG, and host-absence trackers populated.
func TestClearActiveAlertsResetsPendingAndTrackersWhenNoActiveAlerts(t *testing.T) {
	t.Parallel()
	m := newTestManager(t)

	m.mu.Lock()
	m.core.ApplyDiscrete(reducer.DiscreteSignal{
		ResourceID: "node-pending",
		Key:        "node-pending-connectivity",
		Matched:    true,
		Severity:   reducer.SeverityCritical,
		ObservedAt: time.Now(),
	}, reducer.DiscreteRule{Confirmations: 3})
	m.unifiedIncidentConfirmations["u1"] = 1
	m.unifiedIncidentFirstSeen["u1"] = time.Now()
	m.unifiedIncidentRecoveries["u1"] = 1
	m.flappingHistory["f1"] = []time.Time{time.Now()}
	m.flappingActive["f1"] = true
	m.pmgQuarantineHistory["pmg1"] = []pmgQuarantineSnapshot{{Spam: 5, Timestamp: time.Now()}}
	m.pmgAnomalyTrackers["pmg1"] = &pmgAnomalyTracker{SampleCount: 5}
	m.hostDiskTempAbsences["agent:h1/disk:sda"] = 2
	m.hostSMARTRiskAbsences = map[string]int{"agent:h1/disk:sda": 1}
	m.hostRAIDAbsences = map[string]int{"agent:h1/raid:md0": 1}
	m.mu.Unlock()

	m.ClearActiveAlerts()

	m.mu.RLock()
	defer m.mu.RUnlock()
	if m.core.PendingCount() != 0 {
		t.Fatalf("expected core pending count 0, got %d", m.core.PendingCount())
	}
	if len(m.unifiedIncidentConfirmations) != 0 || len(m.unifiedIncidentFirstSeen) != 0 || len(m.unifiedIncidentRecoveries) != 0 {
		t.Fatalf("expected unified incident trackers cleared")
	}
	if len(m.flappingHistory) != 0 || len(m.flappingActive) != 0 {
		t.Fatalf("expected flapping trackers cleared")
	}
	if len(m.pmgQuarantineHistory) != 0 || len(m.pmgAnomalyTrackers) != 0 {
		t.Fatalf("expected PMG trackers cleared")
	}
	if len(m.hostDiskTempAbsences) != 0 || len(m.hostSMARTRiskAbsences) != 0 || len(m.hostRAIDAbsences) != 0 {
		t.Fatalf("expected host absence trackers cleared")
	}
}

// Regression: disabling a per-filesystem guest disk override previously called
// clearAlert without dropping pending sustained-for runs in m.core.
func TestGuestPerFilesystemDisableClearsPendingRun(t *testing.T) {
	t.Parallel()
	m := newTestManager(t)

	baseTime := time.Date(2026, 12, 23, 18, 0, 0, 0, time.UTC)
	now := baseTime
	m.now = func() time.Time { return now }

	cfg := m.GetConfig()
	cfg.TimeThresholds = map[string]int{"guest": 300}
	cfg.GuestDefaults.Disk = &HysteresisThreshold{Trigger: 80, Clear: 75}
	m.UpdateConfig(cfg)

	vm := models.VM{
		ID:       "pve1:node1:100",
		VMID:     100,
		Name:     "db-vm",
		Node:     "node1",
		Instance: "pve1",
		Status:   "running",
		Disks: []models.Disk{{
			Mountpoint: "/var/lib/data",
			Device:     "/dev/sdb1",
			Total:      1000,
			Used:       950,
			Usage:      95,
		}},
	}
	_, keySource, sanitizedKey := guestDiskIdentity(vm.Disks[0], 0)
	perDiskResourceID := fmt.Sprintf("%s-disk-%s", vm.ID, sanitizedKey)
	perDiskSpecID := canonicalMetricSpecID(perDiskResourceID, "disk")
	overrideKey := guestDiskOverrideKey(vm, vm.ID, keySource)

	// First breach starts a pending sustained-for run.
	m.CheckGuest(vm, vm.Instance)
	m.mu.Lock()
	if !testCoreIsPending(m, perDiskResourceID, perDiskSpecID) {
		m.mu.Unlock()
		t.Fatal("expected pending per-filesystem disk run after first breach")
	}
	// Disable per-filesystem disk override directly and evaluate.
	m.config.Overrides[overrideKey] = ThresholdConfig{Disabled: true}
	m.mu.Unlock()

	now = baseTime.Add(60 * time.Second)
	m.CheckGuest(vm, vm.Instance)

	m.mu.Lock()
	if testCoreIsPending(m, perDiskResourceID, perDiskSpecID) {
		m.mu.Unlock()
		t.Fatal("expected disabling per-filesystem disk override to drop pending run")
	}
	// Re-enable and evaluate after the original 300s window: must start fresh as pending, not fire immediately.
	delete(m.config.Overrides, overrideKey)
	m.mu.Unlock()

	now = baseTime.Add(305 * time.Second)
	m.CheckGuest(vm, vm.Instance)
	if _, active := testLookupActiveAlert(t, m, canonicalMetricStateID(perDiskResourceID, "disk")); active {
		t.Fatal("expected re-enabled per-filesystem disk to restart sustained-for window instead of firing immediately")
	}
}
