package alerts

import (
	"sync/atomic"
	"testing"
	"time"

	"github.com/rcourtman/pulse-go-rewrite/internal/alerts/reducer"
	"github.com/rcourtman/pulse-go-rewrite/internal/models"
)

func TestBackupPerGuestOverrideWithZeroDefaultThresholds(t *testing.T) {
	t.Parallel()

	now := time.Now().UTC()
	rollups, guestsByKey, guestsByVMID, _ := makeRecoveryPreviewFixtures(now, []int{100, 101}, nil, nil)
	key100 := BuildGuestKey("inst", "node", 100)

	t.Run("default off and zero days with explicit per-guest override thresholds", func(t *testing.T) {
		m := newTestManager(t)
		m.ClearActiveAlerts()

		draft := BackupAlertPreviewDraft{
			BackupDefaults: BackupAlertConfig{Enabled: false, WarningDays: 0, CriticalDays: 0},
			Overrides: map[string]ThresholdConfig{
				key100: {
					Backup: &BackupAlertConfig{Enabled: true, WarningDays: 7, CriticalDays: 14},
				},
			},
		}
		if bEnabled, _ := m.PreviewAlertsEnabled(draft); !bEnabled {
			t.Fatal("PreviewAlertsEnabled = false, want true when per-guest override supplies positive thresholds")
		}
		if preview := m.PreviewBackupAlertsDraft(draft, rollups, guestsByKey, guestsByVMID, nil); preview != 1 {
			t.Fatalf("PreviewBackupAlertsDraft = %d, want 1", preview)
		}

		cfg := m.GetConfig()
		cfg.Enabled = true
		cfg.BackupDefaults = draft.BackupDefaults
		cfg.Overrides = draft.Overrides
		m.UpdateConfig(cfg)

		m.CheckBackups(rollups, guestsByKey, guestsByVMID)
		active := m.GetActiveAlerts()
		if len(active) != 1 || active[0].Type != "backup-age" || active[0].ResourceID != key100 {
			t.Fatalf("CheckBackups active alerts = %+v, want single backup-age alert for %s", active, key100)
		}
	})

	t.Run("default on and zero days with inheriting per-guest override thresholds", func(t *testing.T) {
		m := newTestManager(t)
		m.ClearActiveAlerts()

		draft := BackupAlertPreviewDraft{
			BackupDefaults: BackupAlertConfig{Enabled: true, WarningDays: 0, CriticalDays: 0},
			Overrides: map[string]ThresholdConfig{
				key100: {
					Backup: &BackupAlertConfig{InheritEnabled: true, WarningDays: 7, CriticalDays: 14},
				},
			},
		}
		if bEnabled, _ := m.PreviewAlertsEnabled(draft); !bEnabled {
			t.Fatal("PreviewAlertsEnabled = false, want true when inheriting override supplies positive thresholds")
		}
		if preview := m.PreviewBackupAlertsDraft(draft, rollups, guestsByKey, guestsByVMID, nil); preview != 1 {
			t.Fatalf("PreviewBackupAlertsDraft = %d, want 1", preview)
		}

		cfg := m.GetConfig()
		cfg.Enabled = true
		cfg.BackupDefaults = draft.BackupDefaults
		cfg.Overrides = draft.Overrides
		m.UpdateConfig(cfg)

		m.CheckBackups(rollups, guestsByKey, guestsByVMID)
		active := m.GetActiveAlerts()
		if len(active) != 1 || active[0].Type != "backup-age" || active[0].ResourceID != key100 {
			t.Fatalf("CheckBackups active alerts = %+v, want single backup-age alert for %s", active, key100)
		}
	})

	t.Run("zero default days with only disabled or zero overrides stays off and clears", func(t *testing.T) {
		m := newTestManager(t)
		m.ClearActiveAlerts()

		cfg := m.GetConfig()
		cfg.Enabled = true
		cfg.BackupDefaults = BackupAlertConfig{Enabled: true, WarningDays: 7, CriticalDays: 14}
		m.UpdateConfig(cfg)
		m.CheckBackups(rollups, guestsByKey, guestsByVMID)
		if len(m.GetActiveAlerts()) != 2 {
			t.Fatalf("expected 2 seed backup alerts, got %d", len(m.GetActiveAlerts()))
		}

		draft := BackupAlertPreviewDraft{
			BackupDefaults: BackupAlertConfig{Enabled: true, WarningDays: 0, CriticalDays: 0},
			Overrides: map[string]ThresholdConfig{
				key100: {
					Disabled: true,
					Backup:   &BackupAlertConfig{Enabled: true, WarningDays: 7, CriticalDays: 14},
				},
			},
		}
		if bEnabled, _ := m.PreviewAlertsEnabled(draft); bEnabled {
			t.Fatal("PreviewAlertsEnabled = true, want false when only disabled override has thresholds")
		}
		if preview := m.PreviewBackupAlertsDraft(draft, rollups, guestsByKey, guestsByVMID, nil); preview != 0 {
			t.Fatalf("PreviewBackupAlertsDraft = %d, want 0", preview)
		}

		cfg.BackupDefaults = draft.BackupDefaults
		cfg.Overrides = draft.Overrides
		m.UpdateConfig(cfg)
		m.CheckBackups(rollups, guestsByKey, guestsByVMID)
		if active := m.GetActiveAlerts(); len(active) != 0 {
			t.Fatalf("expected zero-threshold CheckBackups to clear alerts, remaining = %+v", active)
		}
	})
}

func TestHostGuestAndStorageCleanupsPreserveIndependentAlerts(t *testing.T) {
	t.Parallel()

	t.Run("SyncStorageAlertsForInstance preserves Patrol requested alerts on storage", func(t *testing.T) {
		m := newTestManager(t)
		m.ClearActiveAlerts()

		m.mu.Lock()
		m.activeAlerts["storage-gone-usage"] = &Alert{
			ID:         "storage-gone-usage",
			Type:       "usage",
			ResourceID: "pve1-node1-oldpool",
			Instance:   "pve1",
			Metadata:   map[string]interface{}{"resourceType": "storage"},
		}
		m.activeAlerts["storage-requested"] = &Alert{
			ID:         "storage-requested",
			Type:       RequestedDiskAlertType,
			ResourceID: "pve1-node1-oldpool",
			Instance:   "pve1",
			Metadata:   map[string]interface{}{"resourceType": "storage", requestedAlertIDKey: "req-1"},
		}
		m.mu.Unlock()

		m.SyncStorageAlertsForInstance("pve1", []models.Storage{
			{ID: "pve1-node1-local", Name: "local", Instance: "pve1"},
		})

		if testHasActiveAlert(t, m, "storage-gone-usage") {
			t.Fatal("expected removed storage usage alert to be cleared")
		}
		if !testHasActiveAlert(t, m, "storage-requested") {
			t.Fatal("expected Patrol requested alert on storage to be preserved")
		}
	})

	t.Run("host disk, temperature, custom sensor, native sensor, and removal cleanups preserve independent alerts", func(t *testing.T) {
		m := newTestManager(t)
		m.ClearActiveAlerts()

		hostID := "srv-1"
		host := models.Host{ID: hostID, Hostname: "srv-1"}
		diskRes := hostResourceID(hostID) + "/disk:var"
		tempRes := hostDiskTemperatureResourceID(hostID, "/dev/sda")
		customRes := hostResourceID(hostID) + "/custom:ups"
		sensorRes := HostNativeSensorResourceID(hostID, "coretemp/temp1")

		m.mu.Lock()
		m.activeAlerts["host-disk-owned"] = &Alert{ID: "host-disk-owned", Type: "disk", ResourceID: diskRes}
		m.activeAlerts["host-disk-req"] = &Alert{ID: "host-disk-req", Type: RequestedDiskAlertType, ResourceID: diskRes}
		m.activeAlerts["host-temp-owned"] = &Alert{ID: "host-temp-owned", Type: "diskTemperature", ResourceID: tempRes}
		m.activeAlerts["host-temp-req"] = &Alert{ID: "host-temp-req", Type: RequestedTemperatureAlertType, ResourceID: tempRes}
		m.activeAlerts["host-custom-owned"] = &Alert{ID: "host-custom-owned", Type: "custom-sensor", ResourceID: customRes}
		m.activeAlerts["host-custom-req"] = &Alert{ID: "host-custom-req", Type: RequestedAppAlertType, ResourceID: customRes}
		m.activeAlerts["host-sensor-owned"] = &Alert{ID: "host-sensor-owned", Type: "temperature", ResourceID: sensorRes}
		m.activeAlerts["host-sensor-req"] = &Alert{ID: "host-sensor-req", Type: RequestedTemperatureAlertType, ResourceID: sensorRes}
		// Seed pending independent reducer runs alongside metric pending runs on tempRes and sensorRes.
		now := time.Now()
		m.core.ApplyDiscrete(reducer.DiscreteSignal{
			ResourceID: tempRes,
			Key:        canonicalDiscreteStateSpecID(tempRes, requestedAlertStateKey("req-temp")),
			Matched:    true,
			Severity:   reducer.SeverityWarning,
			ObservedAt: now,
		}, reducer.DiscreteRule{Confirmations: 2})
		m.core.ApplyDiscrete(reducer.DiscreteSignal{
			ResourceID: sensorRes,
			Key:        canonicalDiscreteStateSpecID(sensorRes, requestedAlertStateKey("req-sensor")),
			Matched:    true,
			Severity:   reducer.SeverityWarning,
			ObservedAt: now,
		}, reducer.DiscreteRule{Confirmations: 2})
		// Seed disk temperature pending context, absence count, and intent pending on tempRes.
		m.core.ApplyMetric(reducer.MetricSignal{
			ResourceID: tempRes,
			Key:        canonicalMetricSpecID(tempRes, "diskTemperature"),
			Value:      70,
			ObservedAt: now,
		}, reducer.MetricRule{Trigger: 55, Clear: 50, DelaySeconds: 300})
		m.hostDiskTempPendingContexts = map[string]hostDiskTempContext{tempRes: {hostID: hostID, diskType: "sata"}}
		m.hostDiskTempAbsences = map[string]int{tempRes: 2}
		m.intentPending[canonicalMetricStateID(tempRes, "diskTemperature")] = IntentPendingState{
			TrackingKey: canonicalMetricStateID(tempRes, "diskTemperature"),
			ResourceID:  tempRes,
			Signal:      MetricAlertIntentSignal("diskTemperature"),
		}
		m.mu.Unlock()

		// Excluded disk temperature cleanup must drop metric pending/context/absence/intent
		// and clear host-temp-owned, while keeping independent alert & pending spec.
		m.clearHostDiskTemperatureResources(map[string]struct{}{tempRes: {}})
		if testHasActiveAlert(t, m, "host-temp-owned") {
			t.Fatal("expected excluded disk temperature alert to be cleared")
		}
		if !testHasActiveAlert(t, m, "host-temp-req") {
			t.Fatal("expected independent requested alert on disk_temp resource to be preserved")
		}
		m.mu.RLock()
		_, hasTempCtx := m.hostDiskTempPendingContexts[tempRes]
		_, hasTempAbs := m.hostDiskTempAbsences[tempRes]
		_, hasTempIntent := m.intentPending[canonicalMetricStateID(tempRes, "diskTemperature")]
		_, hasTempMetricPending := m.core.Incident(tempRes, canonicalMetricSpecID(tempRes, "diskTemperature"))
		_, hasTempReqPending := m.core.Incident(tempRes, canonicalDiscreteStateSpecID(tempRes, requestedAlertStateKey("req-temp")))
		m.mu.RUnlock()
		if hasTempCtx || hasTempAbs || hasTempIntent || hasTempMetricPending {
			t.Fatalf("excluded disk temp left stale tracking state: ctx=%v abs=%v intent=%v metricPending=%v",
				hasTempCtx, hasTempAbs, hasTempIntent, hasTempMetricPending)
		}
		if !hasTempReqPending {
			t.Fatal("expected independent requested pending run on tempRes to survive clearHostDiskTemperatureResources")
		}

		// Host disk, custom sensor, native sensor, and full removal cleanups preserve all independent alerts.
		m.cleanupHostDiskAlerts(host, map[string]struct{}{})
		m.cleanupHostCustomSensorAlerts(hostID, map[string]struct{}{})
		m.clearHostNativeSensorAlerts(hostID)
		m.HandleHostRemoved(host)

		for _, cleared := range []string{"host-disk-owned", "host-custom-owned", "host-sensor-owned"} {
			if testHasActiveAlert(t, m, cleared) {
				t.Fatalf("expected host-owned alert %s to be cleared", cleared)
			}
		}
		for _, kept := range []string{"host-disk-req", "host-temp-req", "host-custom-req", "host-sensor-req"} {
			if !testHasActiveAlert(t, m, kept) {
				t.Fatalf("expected independent alert %s to survive host cleanup/removal", kept)
			}
		}
		m.mu.RLock()
		_, hasSensorReqPending := m.core.Incident(sensorRes, canonicalDiscreteStateSpecID(sensorRes, requestedAlertStateKey("req-sensor")))
		m.mu.RUnlock()
		if !hasSensorReqPending {
			t.Fatal("expected independent requested pending run on sensorRes to survive clearHostNativeSensorAlerts")
		}
	})

	t.Run("cleanupGuestDiskAlerts preserves Patrol requested alerts on guest disks", func(t *testing.T) {
		m := newTestManager(t)
		m.ClearActiveAlerts()

		guestID := "pve1:node1:100"
		diskRes := guestID + "-disk-var"
		m.mu.Lock()
		m.activeAlerts["guest-disk-owned"] = &Alert{ID: "guest-disk-owned", Type: "disk", ResourceID: diskRes}
		m.activeAlerts["guest-disk-req"] = &Alert{ID: "guest-disk-req", Type: RequestedDiskAlertType, ResourceID: diskRes}
		m.mu.Unlock()

		if cleared := m.cleanupGuestDiskAlerts(guestID, map[string]struct{}{}); cleared != 1 {
			t.Fatalf("cleanupGuestDiskAlerts cleared %d alerts, want 1", cleared)
		}
		if testHasActiveAlert(t, m, "guest-disk-owned") {
			t.Fatal("expected guest disk alert to be cleared")
		}
		if !testHasActiveAlert(t, m, "guest-disk-req") {
			t.Fatal("expected Patrol requested alert on guest disk to be preserved")
		}
	})
}

func TestNotificationPolicyClockFallbackAndFlappingClear(t *testing.T) {
	t.Parallel()

	t.Run("dispatch and cooldown use policyNow consistently", func(t *testing.T) {
		m := newTestManager(t)
		m.ClearActiveAlerts()
		baseTime := time.Date(2026, 1, 10, 12, 0, 0, 0, time.UTC)
		var fakeNowUnix atomic.Int64
		fakeNowUnix.Store(baseTime.UnixNano())
		m.mu.Lock()
		m.now = func() time.Time { return time.Unix(0, fakeNowUnix.Load()).UTC() }
		m.mu.Unlock()

		cfg := m.GetConfig()
		cfg.Enabled = true
		cfg.ActivationState = ActivationActive
		cfg.FlappingEnabled = false
		cfg.Schedule.Cooldown = 10
		m.UpdateConfig(cfg)

		var dispatched atomic.Int32
		m.SetAlertCallback(func(*Alert) { dispatched.Add(1) })

		alert := &Alert{
			ID:           "node-cpu-clock",
			Type:         "cpu",
			Level:        AlertLevelWarning,
			ResourceID:   "pve1-node1",
			ResourceName: "node1",
			StartTime:    baseTime.Add(-time.Minute),
			LastSeen:     baseTime,
		}
		m.mu.Lock()
		m.setActiveAlertNoLock(alert.ID, alert)
		var diags notificationPolicyDiagnostics
		if !m.dispatchAlertLocked(alert, false, &diags) {
			m.mu.Unlock()
			t.Fatal("expected initial dispatch to succeed")
		}
		if alert.LastNotified == nil || !alert.LastNotified.Equal(baseTime) {
			m.mu.Unlock()
			t.Fatalf("LastNotified = %v, want policyNow %v", alert.LastNotified, baseTime)
		}
		if !alert.EscalationFrom.Equal(baseTime) {
			m.mu.Unlock()
			t.Fatalf("EscalationFrom = %v, want policyNow %v", alert.EscalationFrom, baseTime)
		}
		// 5 minutes later in policy time: still inside 10m cooldown even though wall clock is far ahead.
		fakeNowUnix.Store(baseTime.Add(5 * time.Minute).UnixNano())
		if m.shouldNotifyAfterCooldown(alert) {
			m.mu.Unlock()
			t.Fatal("shouldNotifyAfterCooldown returned true at +5m policy time with 10m cooldown")
		}
		// 11 minutes after first dispatch in policy time: cooldown elapsed.
		fakeNowUnix.Store(baseTime.Add(11 * time.Minute).UnixNano())
		if !m.shouldNotifyAfterCooldown(alert) {
			m.mu.Unlock()
			t.Fatal("shouldNotifyAfterCooldown returned false at +11m policy time with 10m cooldown")
		}
		m.mu.Unlock()
		if dispatched.Load() != 1 {
			t.Fatalf("dispatched = %d, want 1", dispatched.Load())
		}
	})

	t.Run("recordAlertNotifiedNoLock fallback clears held and flapping checkpoint", func(t *testing.T) {
		m := newTestManager(t)
		m.ClearActiveAlerts()
		fakeNow := time.Date(2026, 2, 1, 8, 0, 0, 0, time.UTC)
		m.mu.Lock()
		m.now = func() time.Time { return fakeNow }
		m.mu.Unlock()

		active := &Alert{
			ID:               "legacy-alert-id",
			Type:             "cpu",
			Level:            AlertLevelCritical,
			ResourceID:       "pve1-node1",
			StartTime:        fakeNow.Add(-5 * time.Minute),
			NotificationHeld: true,
			FlappingUntil:    fakeNow.Add(15 * time.Minute),
		}
		m.mu.Lock()
		// Store strictly under legacy alert.ID so canonical tracking key misses and alert.ID fallback runs.
		m.activeAlerts[active.ID] = active
		copyWithCanonicalSpec := active.Clone()
		copyWithCanonicalSpec.CanonicalSpecID = "different-spec-id"

		m.recordAlertNotifiedNoLock(copyWithCanonicalSpec, fakeNow, false)
		m.mu.Unlock()

		if active.LastNotified == nil || !active.LastNotified.Equal(fakeNow) {
			t.Fatalf("active.LastNotified = %v, want %v", active.LastNotified, fakeNow)
		}
		if active.NotificationHeld {
			t.Fatal("expected active.NotificationHeld to be cleared via alert.ID fallback")
		}
		if !active.EscalationFrom.Equal(fakeNow) {
			t.Fatalf("active.EscalationFrom = %v, want %v", active.EscalationFrom, fakeNow)
		}
		if !active.FlappingUntil.IsZero() {
			t.Fatalf("active.FlappingUntil = %v, want zero after delivery", active.FlappingUntil)
		}
	})

	t.Run("delivering after disabling flapping clears FlappingUntil checkpoint", func(t *testing.T) {
		rig := newSteadyAlertRig(t, ActivationActive, 0)
		rig.poll(90)
		rig.waitFor("initial notification", func() bool { return rig.delivered.Load() == 1 })

		alert := rig.m.snapshotActiveAlerts()[0]
		alert.LastNotified = nil
		alert.NotificationHeld = true
		alert.FlappingUntil = time.Now().Add(10 * time.Minute)
		if err := rig.m.restoreActiveAlertSnapshots([]*Alert{alert}, "test checkpoint", true); err != nil {
			t.Fatal(err)
		}
		// Confirm the restored metric reading so awaitsMetricReading releases the held alert.
		rig.poll(94)

		cfg := rig.m.GetConfig()
		cfg.FlappingEnabled = false
		rig.m.UpdateConfig(cfg)
		rig.m.sendHeldNotifications()
		rig.drain()

		if got := rig.delivered.Load(); got != 2 {
			t.Fatalf("delivered = %d after disabling flapping, want 2", got)
		}
		snaps := rig.m.snapshotActiveAlerts()
		if len(snaps) != 1 {
			t.Fatalf("expected 1 active alert, got %d", len(snaps))
		}
		if !snaps[0].FlappingUntil.IsZero() {
			t.Fatalf("FlappingUntil = %v after delivery with flapping disabled, want zero", snaps[0].FlappingUntil)
		}
	})
}
