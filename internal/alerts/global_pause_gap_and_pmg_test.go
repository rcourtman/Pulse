package alerts

import (
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/rcourtman/pulse-go-rewrite/internal/models"
	"github.com/rcourtman/pulse-go-rewrite/internal/recovery"
	"github.com/rcourtman/pulse-go-rewrite/internal/storagehealth"
	"github.com/rcourtman/pulse-go-rewrite/internal/unifiedresources"
)

func TestGlobalPausePreservesBackupSnapshotAndConnectionAlerts(t *testing.T) {
	t.Parallel()

	t.Run("backup-age preserves firing alert and interrupts pending runs", func(t *testing.T) {
		t.Parallel()
		m := newTestManager(t)
		var resolved atomic.Int32
		m.SetResolvedCallback(func(string) { resolved.Add(1) })

		cfg := m.GetConfig()
		cfg.Enabled = true
		cfg.BackupDefaults = BackupAlertConfig{Enabled: true, WarningDays: 7, CriticalDays: 14}
		m.UpdateConfig(cfg)

		rollup, guests, byVMID := backupDateFixture("pve")
		m.CheckBackupsWithInventory([]recovery.ProtectionRollup{rollup}, guests, byVMID, nil)
		alertID := buildCanonicalStateID("east:pve:101", "east:pve:101-backup-age")
		before := testRequireActiveAlert(t, m, alertID)

		// Seed an unrelated pending discrete run to verify direct global pause
		// interrupts pending runs inside CheckBackupsWithInventory.
		pendingSnap := ConnectionSnapshot{
			ID: "pbs-pending", Name: "PBS Pending", Type: ConnectionTypePBS,
			Enabled: true, State: ConnectionStateDegraded, StateReason: "timeout",
		}
		m.CheckConnection(pendingSnap)
		m.CheckConnection(pendingSnap)
		pendingSpecID := canonicalDiscreteStateSpecID(pendingSnap.ID, connectionDegradedStateKey)
		if got := testCoreConfirmations(m, pendingSnap.ID, pendingSpecID); got != 2 {
			t.Fatalf("pending confirmations before pause = %d, want 2", got)
		}

		m.mu.Lock()
		m.config.Enabled = false
		m.mu.Unlock()
		m.CheckBackupsWithInventory([]recovery.ProtectionRollup{rollup}, guests, byVMID, nil)

		after := testRequireActiveAlert(t, m, alertID)
		if !after.StartTime.Equal(before.StartTime) || resolved.Load() != 0 {
			t.Fatalf("global pause altered or resolved backup-age alert: before=%v after=%v resolved=%d",
				before.StartTime, after.StartTime, resolved.Load())
		}
		if testCoreHasIncident(m, pendingSnap.ID, pendingSpecID) {
			t.Fatal("expected CheckBackupsWithInventory under global pause to interrupt pending runs")
		}

		// Explicit BackupDefaults disablement (while globally enabled) still clears alerts.
		cfg = m.GetConfig()
		cfg.Enabled = true
		cfg.BackupDefaults.Enabled = false
		m.UpdateConfig(cfg)
		m.CheckBackupsWithInventory([]recovery.ProtectionRollup{rollup}, guests, byVMID, nil)
		assertAlertMissing(t, m, alertID)
	})

	t.Run("snapshot-age preserves firing alert and interrupts pending runs", func(t *testing.T) {
		t.Parallel()
		m := newTestManager(t)
		cfg := m.GetConfig()
		cfg.Enabled = true
		cfg.SnapshotDefaults = SnapshotAlertConfig{Enabled: true, WarningDays: 7, CriticalDays: 14}
		m.UpdateConfig(cfg)

		snap, guests := snapshotDateFixture("qemu")
		m.CheckSnapshotsForInstance("east", []models.GuestSnapshot{snap}, guests)
		if len(m.GetActiveAlerts()) != 1 {
			t.Fatalf("expected 1 active snapshot alert, got %+v", m.GetActiveAlerts())
		}

		pendingConn := ConnectionSnapshot{
			ID: "pbs-snap-pending", Name: "PBS Snap Pending", Type: ConnectionTypePBS,
			Enabled: true, State: ConnectionStateDegraded, StateReason: "timeout",
		}
		m.CheckConnection(pendingConn)
		pendingConnSpecID := canonicalDiscreteStateSpecID(pendingConn.ID, connectionDegradedStateKey)
		if got := testCoreConfirmations(m, pendingConn.ID, pendingConnSpecID); got != 1 {
			t.Fatalf("pending confirmations before pause = %d, want 1", got)
		}

		m.mu.Lock()
		m.config.Enabled = false
		m.mu.Unlock()
		m.CheckSnapshotsForInstance("east", []models.GuestSnapshot{snap}, guests)

		if len(m.GetActiveAlerts()) != 1 {
			t.Fatalf("global pause cleared snapshot alert: %+v", m.GetActiveAlerts())
		}
		if testCoreHasIncident(m, pendingConn.ID, pendingConnSpecID) {
			t.Fatal("expected CheckSnapshotsForInstance under global pause to interrupt pending runs")
		}
	})

	t.Run("connection-degraded preserves firing alert across UpdateConfig and CheckConnection pause while restarting runs", func(t *testing.T) {
		t.Parallel()
		m := newTestManager(t)
		var resolved atomic.Int32
		m.SetResolvedCallback(func(string) { resolved.Add(1) })

		firingSnap := ConnectionSnapshot{
			ID: "pbs-main", Name: "PBS Main", Type: ConnectionTypePBS,
			Enabled: true, State: ConnectionStateDegraded, StateReason: "502 bad gateway",
		}
		pendingSnap := ConnectionSnapshot{
			ID: "pbs-secondary", Name: "PBS Secondary", Type: ConnectionTypePBS,
			Enabled: true, State: ConnectionStateDegraded, StateReason: "connection refused",
		}
		for range 3 {
			m.CheckConnection(firingSnap)
		}
		firingID := canonicalDiscreteStateStateID(firingSnap.ID, connectionDegradedStateKey)
		pendingID := canonicalDiscreteStateStateID(pendingSnap.ID, connectionDegradedStateKey)
		testRequireActiveAlert(t, m, firingID)

		// Start both a pending activation run (2/3) and an in-flight recovery run (2/3).
		m.CheckConnection(pendingSnap)
		m.CheckConnection(pendingSnap)
		healthyMain := firingSnap
		healthyMain.State, healthyMain.StateReason = ConnectionStateActive, ""
		m.CheckConnection(healthyMain)
		m.CheckConnection(healthyMain)
		testRequireActiveAlert(t, m, firingID)

		// Global pause via UpdateConfig AND subsequent CheckConnection calls must
		// preserve the firing alert while interrupting pending/recovery runs.
		cfg := m.GetConfig()
		cfg.Enabled = false
		m.UpdateConfig(cfg)
		testRequireActiveAlert(t, m, firingID)

		m.CheckConnection(healthyMain)
		m.CheckConnection(firingSnap)
		m.CheckConnection(pendingSnap)
		testRequireActiveAlert(t, m, firingID)
		if resolved.Load() != 0 {
			t.Fatalf("global pause emitted %d false resolution callbacks", resolved.Load())
		}

		// Re-enable: pending activation and recovery windows must both require 3 fresh polls.
		cfg.Enabled = true
		m.UpdateConfig(cfg)

		m.CheckConnection(pendingSnap)
		m.CheckConnection(pendingSnap)
		assertAlertMissing(t, m, pendingID)
		m.CheckConnection(pendingSnap)
		testRequireActiveAlert(t, m, pendingID)

		m.CheckConnection(healthyMain)
		m.CheckConnection(healthyMain)
		testRequireActiveAlert(t, m, firingID)
		m.CheckConnection(healthyMain)
		assertAlertMissing(t, m, firingID)

		// Explicit per-platform and per-connection disablement still clears immediately.
		cfg.DisableAllPBSOffline = true
		m.UpdateConfig(cfg)
		assertAlertMissing(t, m, pendingID)

		cfg.DisableAllPBSOffline = false
		m.UpdateConfig(cfg)
		for range 3 {
			m.CheckConnection(pendingSnap)
		}
		testRequireActiveAlert(t, m, pendingID)

		pausedSnap := pendingSnap
		pausedSnap.State = ConnectionStatePaused
		m.CheckConnection(pausedSnap)
		assertAlertMissing(t, m, pendingID)
	})
}

func TestBackupUnreadyInventoryPreservesActiveAlertWithoutCreatingOrphans(t *testing.T) {
	t.Parallel()

	staleTime := time.Now().Add(-16 * 24 * time.Hour)
	freshTime := time.Now().Add(-1 * time.Hour)
	makePVE := func(vmid string, last time.Time) recovery.ProtectionRollup {
		return recovery.ProtectionRollup{
			RollupID:      "res:pve-" + vmid,
			LastSuccessAt: ptrTime(last),
			LastOutcome:   recovery.OutcomeSuccess,
			SubjectRef: &recovery.ExternalRef{
				Type:      "proxmox-vm",
				ID:        "inst:node:" + vmid,
				Namespace: "inst",
				Name:      "guest-" + vmid,
				Class:     "pve",
			},
			Providers: []recovery.Provider{recovery.ProviderProxmoxPVE},
		}
	}
	guest701 := GuestLookup{ResourceID: "inst:node:701", Name: "guest-701", Instance: "inst", Node: "node", VMID: 701, Type: "qemu"}
	readyGuests := map[string]GuestLookup{guest701.ResourceID: guest701}
	readyByVMID := map[string][]GuestLookup{"701": {guest701}}
	readyScope := &BackupInventoryScope{
		PVEOrphanInventoryReady: map[string]map[string]bool{"inst": {"qemu": true}},
	}
	unreadyScope := &BackupInventoryScope{
		PVEOrphanInventoryReady: map[string]map[string]bool{},
	}

	t.Run("default-enabled preserves existing alert and blocks new orphans", func(t *testing.T) {
		t.Parallel()
		m := newTestManager(t)
		var resolved atomic.Int32
		m.SetResolvedCallback(func(string) { resolved.Add(1) })

		cfg := m.GetConfig()
		cfg.Enabled = true
		cfg.BackupDefaults = BackupAlertConfig{Enabled: true, WarningDays: 7, CriticalDays: 14}
		m.UpdateConfig(cfg)

		r701 := makePVE("701", staleTime)
		r702 := makePVE("702", staleTime)
		m.CheckBackupsWithInventory([]recovery.ProtectionRollup{r701}, readyGuests, readyByVMID, readyScope)
		id701 := buildCanonicalStateID("inst:node:701", "inst:node:701-backup-age")
		id702 := buildCanonicalStateID("inst:node:702", "inst:node:702-backup-age")
		before := testRequireActiveAlert(t, m, id701)

		// Transient unready guest inventory: keep 701 open, do not open orphan 702.
		m.CheckBackupsWithInventory(
			[]recovery.ProtectionRollup{r701, r702},
			map[string]GuestLookup{},
			map[string][]GuestLookup{},
			unreadyScope,
		)
		after := testRequireActiveAlert(t, m, id701)
		if !after.StartTime.Equal(before.StartTime) || resolved.Load() != 0 {
			t.Fatalf("unready inventory resolved or replaced active backup alert: before=%v after=%v resolved=%d",
				before.StartTime, after.StartTime, resolved.Load())
		}
		assertAlertMissing(t, m, id702)

		// Known template exclusion still clears even when orphan inventory is unready.
		templateScope := &BackupInventoryScope{
			PVEOrphanInventoryReady: map[string]map[string]bool{},
			PVETemplateSubjects: map[string]struct{}{
				BuildBackupPVETemplateSubjectKey("inst", "qemu", "node", 701): {},
			},
		}
		m.CheckBackupsWithInventory(
			[]recovery.ProtectionRollup{r701},
			map[string]GuestLookup{},
			map[string][]GuestLookup{},
			templateScope,
		)
		assertAlertMissing(t, m, id701)
	})

	t.Run("per-guest override with defaults disabled survives unready inventory", func(t *testing.T) {
		t.Parallel()
		m := newTestManager(t)
		cfg := m.GetConfig()
		cfg.Enabled = true
		cfg.BackupDefaults = BackupAlertConfig{Enabled: false, WarningDays: 0, CriticalDays: 0}
		cfg.Overrides = map[string]ThresholdConfig{
			"inst:node:701": {
				Backup: &BackupAlertConfig{Enabled: true, WarningDays: 7, CriticalDays: 14},
			},
		}
		m.UpdateConfig(cfg)

		r701 := makePVE("701", staleTime)
		m.CheckBackupsWithInventory([]recovery.ProtectionRollup{r701}, readyGuests, readyByVMID, readyScope)
		id701 := buildCanonicalStateID("inst:node:701", "inst:node:701-backup-age")
		testRequireActiveAlert(t, m, id701)

		// When PVE inventory is unready, guest lookup is absent so currentBackupCfg
		// falls back to BackupDefaults (Enabled=false). The active override alert
		// must still be preserved until inventory returns.
		m.CheckBackupsWithInventory(
			[]recovery.ProtectionRollup{r701},
			map[string]GuestLookup{},
			map[string][]GuestLookup{},
			unreadyScope,
		)
		testRequireActiveAlert(t, m, id701)

		// Once inventory returns with a fresh backup, the alert resolves normally.
		fresh701 := makePVE("701", freshTime)
		m.CheckBackupsWithInventory([]recovery.ProtectionRollup{fresh701}, readyGuests, readyByVMID, readyScope)
		assertAlertMissing(t, m, id701)
	})
}

func TestCapacityForecastAndCanonicalEvaluatorsRespectGlobalPause(t *testing.T) {
	t.Parallel()

	t.Run("storage capacity forecast does not resolve under concurrent global pause", func(t *testing.T) {
		t.Parallel()
		m, _ := storageObservationManager(t, false)
		s := storageObservationSample("site-pve-backups", 72)
		trend := storageObservationTrend()
		for range 2 {
			m.CheckStorageWithCapacityTrend(s, trend)
		}
		id := canonicalMetricStateID(s.ID, "usage")
		testRequireActiveAlert(t, m, id)

		// Simulate UpdateConfig(Enabled=false) landing after CheckStorage's initial
		// check by calling evaluateStorageCapacity directly while Enabled=false.
		m.mu.Lock()
		m.config.Enabled = false
		thresholds := m.resolveStorageThresholdsNoLock(s)
		m.mu.Unlock()
		m.evaluateStorageCapacity(s, thresholds, trend)
		testRequireActiveAlert(t, m, id)
	})

	t.Run("unified storage capacity forecast does not resolve under concurrent global pause", func(t *testing.T) {
		t.Parallel()
		m, _ := storageObservationManager(t, false)
		input := &UnifiedResourceInput{
			ID:       "storage:unified-backups",
			Type:     "storage",
			Name:     "unified-backups",
			Node:     "pve",
			Instance: "site",
			Status:   "online",
			Disk:     &UnifiedResourceMetric{Percent: 72},
		}
		trend := storageObservationTrend()
		for range 2 {
			m.CheckUnifiedResourceWithCapacityTrend(input, trend)
		}
		id := canonicalMetricStateID(input.ID, "usage")
		testRequireActiveAlert(t, m, id)

		m.mu.Lock()
		m.config.Enabled = false
		thresholds := m.resolveResourceThresholds(input.Type, input.ID)
		m.mu.Unlock()
		m.evaluateUnifiedCapacity(input, thresholds, trend, func() bool {
			allDisabled, _ := m.alertPolicyTypeSwitchesNoLock(input.Type)
			return allDisabled || m.resolveResourceThresholds(input.Type, input.ID).Disabled
		})
		testRequireActiveAlert(t, m, id)
	})

	t.Run("canonical stateful evaluator skips activation while globally paused", func(t *testing.T) {
		t.Parallel()
		m := newTestManager(t)
		m.mu.Lock()
		m.config.Enabled = false
		m.mu.Unlock()

		_, ok := m.syncCanonicalHealthAssessmentAlert(canonicalHealthAssessmentAlertParams{
			SpecID:         "pool-health",
			Signal:         "zfs_pool",
			Codes:          zfsPoolAssessmentCodes,
			Reasons:        []storagehealth.Reason{{Code: "zfs_pool_state", Severity: storagehealth.RiskCritical, Summary: "Pool is degraded"}},
			AlertID:        "pool-health",
			AlertType:      "zfs-pool-state",
			SpecResourceID: "storage:tank-paused",
			ResourceID:     "storage:tank-paused",
			ResourceName:   "tank-paused",
			ResourceType:   unifiedresources.ResourceTypeStorage,
		})
		if ok {
			t.Fatal("expected syncCanonicalHealthAssessmentAlert to skip while globally paused")
		}
		if active := m.GetActiveAlerts(); len(active) != 0 {
			t.Fatalf("expected no active alerts while globally paused, got %+v", active)
		}
	})
}

func TestPMGQuarantineThresholdReevaluationOnUpdateConfig(t *testing.T) {
	t.Parallel()

	t.Run("raising absolute thresholds resolves active absolute alerts even with growth enabled", func(t *testing.T) {
		t.Parallel()
		m := newTestManager(t)
		cfg := m.GetConfig()
		cfg.Enabled = true
		cfg.PMGDefaults = PMGThresholdConfig{
			QuarantineSpamWarn:      100,
			QuarantineSpamCritical:  250,
			QuarantineVirusWarn:     10,
			QuarantineVirusCritical: 25,
			QuarantineGrowthWarnPct: 50,
			QuarantineGrowthWarnMin: 20,
			QuarantineGrowthCritPct: 100,
			QuarantineGrowthCritMin: 50,
		}
		m.UpdateConfig(cfg)

		pmg := models.PMGInstance{
			ID:               "pmg-abs",
			Name:             "PMG Abs",
			Host:             "pmg-abs.local",
			Status:           "online",
			ConnectionHealth: "healthy",
			Quarantine:       &models.PMGQuarantineTotals{Spam: 150, Virus: 15},
		}
		m.CheckPMG(pmg)
		spamKey := buildCanonicalStateID(pmg.ID, pmg.ID+"-quarantine-spam")
		virusKey := buildCanonicalStateID(pmg.ID, pmg.ID+"-quarantine-virus")
		testRequireActiveAlert(t, m, spamKey)
		testRequireActiveAlert(t, m, virusKey)

		// Raise absolute thresholds above observed counts while keeping growth enabled.
		cfg.PMGDefaults.QuarantineSpamWarn = 200
		cfg.PMGDefaults.QuarantineSpamCritical = 300
		cfg.PMGDefaults.QuarantineVirusWarn = 20
		cfg.PMGDefaults.QuarantineVirusCritical = 40
		m.UpdateConfig(cfg)

		assertAlertMissing(t, m, spamKey)
		assertAlertMissing(t, m, virusKey)
	})

	t.Run("disabling absolute resolves absolute alert while preserving growth alert", func(t *testing.T) {
		t.Parallel()
		m := newTestManager(t)
		cfg := m.GetConfig()
		cfg.Enabled = true
		cfg.PMGDefaults = PMGThresholdConfig{
			QuarantineSpamWarn:      100,
			QuarantineSpamCritical:  250,
			QuarantineGrowthWarnPct: 50,
			QuarantineGrowthWarnMin: 20,
			QuarantineGrowthCritPct: 100,
			QuarantineGrowthCritMin: 50,
		}
		m.UpdateConfig(cfg)

		// pmg-abs triggers via absolute spam threshold (150 >= 100).
		pmgAbs := models.PMGInstance{
			ID:               "pmg-abs-2",
			Name:             "PMG Abs 2",
			Host:             "pmg-abs-2.local",
			Status:           "online",
			ConnectionHealth: "healthy",
			Quarantine:       &models.PMGQuarantineTotals{Spam: 150},
		}
		m.CheckPMG(pmgAbs)
		absKey := buildCanonicalStateID(pmgAbs.ID, pmgAbs.ID+"-quarantine-spam")
		absAlert := testRequireActiveAlert(t, m, absKey)
		if strings.Contains(absAlert.Message, "quarantine growing") {
			t.Fatalf("expected absolute alert message, got %q", absAlert.Message)
		}

		// pmg-growth triggers via growth threshold (20 -> 60 = +200%, +40) while below absolute 100.
		pmgGrowth := models.PMGInstance{
			ID:               "pmg-growth",
			Name:             "PMG Growth",
			Host:             "pmg-growth.local",
			Status:           "online",
			ConnectionHealth: "healthy",
			Quarantine:       &models.PMGQuarantineTotals{Spam: 60},
		}
		m.mu.Lock()
		m.pmgQuarantineHistory[pmgGrowth.ID] = []pmgQuarantineSnapshot{
			{Spam: 20, Timestamp: time.Now().Add(-2 * time.Hour)},
		}
		m.mu.Unlock()
		m.CheckPMG(pmgGrowth)
		growthKey := buildCanonicalStateID(pmgGrowth.ID, pmgGrowth.ID+"-quarantine-spam")
		growthAlert := testRequireActiveAlert(t, m, growthKey)
		if !strings.Contains(growthAlert.Message, "quarantine growing") {
			t.Fatalf("expected growth alert message, got %q", growthAlert.Message)
		}

		// Disabling absolute thresholds resolves the absolute alert while preserving growth.
		cfg.PMGDefaults.QuarantineSpamWarn = 0
		cfg.PMGDefaults.QuarantineSpamCritical = 0
		m.UpdateConfig(cfg)
		assertAlertMissing(t, m, absKey)
		testRequireActiveAlert(t, m, growthKey)

		// Disabling growth thresholds too resolves the growth alert.
		cfg.PMGDefaults.QuarantineGrowthWarnPct = 0
		cfg.PMGDefaults.QuarantineGrowthCritPct = 0
		m.UpdateConfig(cfg)
		assertAlertMissing(t, m, growthKey)
	})

	t.Run("disabling growth resolves growth alert below absolute threshold but preserves one still breaching absolute", func(t *testing.T) {
		t.Parallel()
		m := newTestManager(t)
		cfg := m.GetConfig()
		cfg.Enabled = true
		cfg.PMGDefaults = PMGThresholdConfig{
			QuarantineSpamWarn:      100,
			QuarantineSpamCritical:  250,
			QuarantineGrowthWarnPct: 50,
			QuarantineGrowthWarnMin: 20,
			QuarantineGrowthCritPct: 100,
			QuarantineGrowthCritMin: 50,
		}
		m.UpdateConfig(cfg)

		// Alert 1: growth alert with value 60 (< absolute warn 100).
		belowAbsKey := buildCanonicalStateID("pmg-g1", "pmg-g1-quarantine-spam")
		// Alert 2: growth alert with value 150 (>= absolute warn 100).
		aboveAbsKey := buildCanonicalStateID("pmg-g2", "pmg-g2-quarantine-spam")
		// Alert 3: legacy zero-value alert with growth still enabled vs all disabled.
		zeroValKey := buildCanonicalStateID("pmg-g3", "pmg-g3-quarantine-spam")

		m.mu.Lock()
		m.activeAlerts[belowAbsKey] = &Alert{
			ID: belowAbsKey, Type: "quarantine-spam", ResourceID: "pmg-g1",
			Value: 60, Message: "PMG G1 spam quarantine growing rapidly: 60 messages",
			Metadata: map[string]interface{}{"resourceType": "pmg"},
		}
		m.activeAlerts[aboveAbsKey] = &Alert{
			ID: aboveAbsKey, Type: "quarantine-spam", ResourceID: "pmg-g2",
			Value: 150, Message: "PMG G2 spam quarantine growing rapidly: 150 messages",
			Metadata: map[string]interface{}{"resourceType": "pmg"},
		}
		m.activeAlerts[zeroValKey] = &Alert{
			ID: zeroValKey, Type: "quarantine-spam", ResourceID: "pmg-g3",
			Value: 0, Message: "PMG G3 spam quarantine backlog",
			Metadata: map[string]interface{}{"resourceType": "pmg"},
		}
		m.mu.Unlock()

		// While growth is still enabled, zero-value legacy alert stays preserved.
		m.UpdateConfig(cfg)
		testRequireActiveAlert(t, m, belowAbsKey)
		testRequireActiveAlert(t, m, aboveAbsKey)
		testRequireActiveAlert(t, m, zeroValKey)

		// Disable growth while keeping absolute warn=100: belowAbs (60) resolves;
		// aboveAbs (150 >= 100) and zeroVal (unknown value) stay preserved.
		cfg.PMGDefaults.QuarantineGrowthWarnPct = 0
		cfg.PMGDefaults.QuarantineGrowthCritPct = 0
		m.UpdateConfig(cfg)
		assertAlertMissing(t, m, belowAbsKey)
		testRequireActiveAlert(t, m, aboveAbsKey)
		testRequireActiveAlert(t, m, zeroValKey)

		// Disable absolute too -> aboveAbs and zeroVal both resolve.
		cfg.PMGDefaults.QuarantineSpamWarn = 0
		cfg.PMGDefaults.QuarantineSpamCritical = 0
		m.UpdateConfig(cfg)
		assertAlertMissing(t, m, aboveAbsKey)
		assertAlertMissing(t, m, zeroValKey)
	})
}
