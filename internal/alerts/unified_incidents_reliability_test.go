package alerts

import (
	"testing"
	"time"

	"github.com/rcourtman/pulse-go-rewrite/internal/storagehealth"
	"github.com/rcourtman/pulse-go-rewrite/internal/unifiedresources"
)

func TestSyncUnifiedResourceIncidentsIsolatesTrueNASAndVMwareStorageFromDisableAllStorage(t *testing.T) {
	t.Parallel()
	m := newTestManager(t)
	cfg := unifiedEvalBaseConfig()
	configureUnifiedEvalManager(t, m, cfg)

	now := time.Now()
	truenasPool := unifiedresources.Resource{
		ID:      "truenas:nas-1:pool:tank",
		Type:    unifiedresources.ResourceTypeStorage,
		Name:    "tank",
		Sources: []unifiedresources.DataSource{unifiedresources.SourceTrueNAS},
		Storage: &unifiedresources.StorageMeta{Platform: "truenas", Topology: "pool"},
		Incidents: []unifiedresources.ResourceIncident{{
			Provider:  "truenas",
			NativeID:  "pool-degraded",
			Code:      "truenas_pool_degraded",
			Severity:  storagehealth.RiskCritical,
			Summary:   "Pool tank is DEGRADED",
			StartedAt: now,
		}},
	}
	truenasDisk := unifiedresources.Resource{
		ID:           "truenas:nas-1:disk:sda",
		Type:         unifiedresources.ResourceTypePhysicalDisk,
		Name:         "sda",
		Sources:      []unifiedresources.DataSource{unifiedresources.SourceTrueNAS},
		PhysicalDisk: &unifiedresources.PhysicalDiskMeta{DevPath: "/dev/sda"},
		Incidents: []unifiedresources.ResourceIncident{{
			Provider:  "truenas",
			NativeID:  "smart-1",
			Code:      "truenas_smart",
			Severity:  storagehealth.RiskCritical,
			Summary:   "Disk /dev/sda has SMART errors",
			StartedAt: now,
		}},
	}
	vmwareDatastore := unifiedresources.Resource{
		ID:      "vmware:vc-1:datastore:ds-1",
		Type:    unifiedresources.ResourceTypeStorage,
		Name:    "ds-1",
		Sources: []unifiedresources.DataSource{unifiedresources.SourceVMware},
		Storage: &unifiedresources.StorageMeta{Platform: "vmware-vsphere"},
		Incidents: []unifiedresources.ResourceIncident{{
			Provider:  "vmware",
			NativeID:  "alarm-ds-1",
			Code:      "vmware_alarm_state",
			Severity:  storagehealth.RiskWarning,
			Summary:   "Datastore ds-1 alarm triggered",
			StartedAt: now,
		}},
	}
	pveCeph := unifiedresources.Resource{
		ID:   "ceph:pve-cluster-1",
		Type: unifiedresources.ResourceTypeCeph,
		Name: "pve-cluster-1",
		Incidents: []unifiedresources.ResourceIncident{{
			Provider:  "proxmox",
			NativeID:  "ceph-err",
			Code:      "ceph_health_err",
			Severity:  storagehealth.RiskCritical,
			Summary:   "Ceph HEALTH_ERR",
			StartedAt: now,
		}},
	}

	resources := []unifiedresources.Resource{truenasPool, truenasDisk, vmwareDatastore, pveCeph}
	m.SyncUnifiedResourceIncidents(resources)

	poolID := unifiedIncidentAlertID(truenasPool, truenasPool.Incidents[0])
	diskID := unifiedIncidentAlertID(truenasDisk, truenasDisk.Incidents[0])
	dsID := unifiedIncidentAlertID(vmwareDatastore, vmwareDatastore.Incidents[0])
	cephID := unifiedIncidentAlertID(pveCeph, pveCeph.Incidents[0])

	for _, id := range []string{poolID, diskID, dsID, cephID} {
		assertAlertPresent(t, m, id)
	}

	// Disabling Proxmox Storage alerts must clear native Ceph/Storage incidents
	// without silencing TrueNAS pool/disk or VMware datastore incidents.
	cfg = m.GetConfig()
	cfg.DisableAllStorage = true
	m.UpdateConfig(cfg)
	m.SyncUnifiedResourceIncidents(resources)

	assertAlertMissing(t, m, cephID)
	assertAlertPresent(t, m, poolID)
	assertAlertPresent(t, m, diskID)
	assertAlertPresent(t, m, dsID)

	// TrueNAS and VMware global switches still own their own resources.
	cfg = m.GetConfig()
	cfg.DisableAllTrueNAS = true
	m.UpdateConfig(cfg)
	m.SyncUnifiedResourceIncidents(resources)

	assertAlertMissing(t, m, poolID)
	assertAlertMissing(t, m, diskID)
	assertAlertPresent(t, m, dsID)

	cfg = m.GetConfig()
	cfg.DisableAllVMware = true
	m.UpdateConfig(cfg)
	m.SyncUnifiedResourceIncidents(resources)

	assertAlertMissing(t, m, dsID)
}

func TestSyncUnifiedResourceIncidentsEscalationHoldRateLimitAndPersistence(t *testing.T) {
	t.Parallel()

	makePool := func(sev storagehealth.RiskLevel, at time.Time) unifiedresources.Resource {
		return unifiedresources.Resource{
			ID:      "truenas:nas-esc:pool:tank",
			Type:    unifiedresources.ResourceTypeStorage,
			Name:    "tank",
			Sources: []unifiedresources.DataSource{unifiedresources.SourceTrueNAS},
			Storage: &unifiedresources.StorageMeta{Platform: "truenas", Topology: "pool"},
			Incidents: []unifiedresources.ResourceIncident{{
				Provider:  "truenas",
				NativeID:  "pool-1",
				Code:      "truenas_pool_status",
				Severity:  sev,
				Summary:   "Pool tank status degraded",
				StartedAt: at,
			}},
		}
	}

	waitDelivery := func(t *testing.T, ch <-chan AlertLevel, want AlertLevel) {
		t.Helper()
		select {
		case got := <-ch:
			if got != want {
				t.Fatalf("delivered alert level = %q, want %q", got, want)
			}
		case <-time.After(3 * time.Second):
			t.Fatalf("timed out waiting for %q alert delivery", want)
		}
	}

	t.Run("snoozed_escalation_returns_rate_limit_slot_and_delivers_on_resume", func(t *testing.T) {
		t.Parallel()
		m := newTestManager(t)
		cfg := unifiedEvalBaseConfig()
		cfg.Enabled = true
		cfg.ActivationState = ActivationActive
		cfg.Schedule.MaxAlertsHour = 1
		configureUnifiedEvalManager(t, m, cfg)

		delivered := make(chan AlertLevel, 4)
		m.SetAlertCallback(func(a *Alert) {
			delivered <- a.Level
		})

		now := time.Now()
		warnPool := makePool(storagehealth.RiskWarning, now)
		m.SyncUnifiedResourceIncidents([]unifiedresources.Resource{warnPool})
		waitDelivery(t, delivered, AlertLevelWarning)
		alertID := canonicalTrackingKeyForAlert(testRequireActiveAlert(t, m, unifiedIncidentAlertID(warnPool, warnPool.Incidents[0])))

		// Snooze the warning alert, then escalate to critical.
		if err := m.SnoozeAlert(alertID, "operator", now.Add(time.Hour)); err != nil {
			t.Fatalf("SnoozeAlert: %v", err)
		}
		critPool := makePool(storagehealth.RiskCritical, now)
		m.SyncUnifiedResourceIncidents([]unifiedresources.Resource{critPool})

		m.mu.RLock()
		active, ok := m.getActiveAlertNoLock(alertID)
		trackingKey := canonicalTrackingKeyForAlert(active)
		usedSlots := m.rateLimitCountLocked(trackingKey, m.policyNow())
		held := ok && active.NotificationHeld
		m.mu.RUnlock()
		if usedSlots != 0 {
			t.Fatalf("suppressed escalation leaked rate-limit slots: used=%d, want 0", usedSlots)
		}
		if !held {
			t.Fatal("expected critical escalation during snooze to retain NotificationHeld")
		}
		select {
		case unexpected := <-delivered:
			t.Fatalf("unexpected delivery while snoozed: %q", unexpected)
		default:
		}

		// Unsnooze and run sendHeldNotifications: critical escalation is delivered immediately.
		if err := m.UnsnoozeAlert(alertID, "operator"); err != nil {
			t.Fatalf("UnsnoozeAlert: %v", err)
		}
		m.sendHeldNotifications()
		waitDelivery(t, delivered, AlertLevelCritical)
	})

	t.Run("acknowledged_critical_rise_held_and_cleared_if_eased", func(t *testing.T) {
		t.Parallel()
		m := newTestManager(t)
		cfg := unifiedEvalBaseConfig()
		cfg.Enabled = true
		cfg.ActivationState = ActivationActive
		configureUnifiedEvalManager(t, m, cfg)

		delivered := make(chan AlertLevel, 4)
		m.SetAlertCallback(func(a *Alert) {
			delivered <- a.Level
		})

		now := time.Now()
		warnPool := makePool(storagehealth.RiskWarning, now)
		m.SyncUnifiedResourceIncidents([]unifiedresources.Resource{warnPool})
		waitDelivery(t, delivered, AlertLevelWarning)
		alertID := canonicalTrackingKeyForAlert(testRequireActiveAlert(t, m, unifiedIncidentAlertID(warnPool, warnPool.Incidents[0])))

		if err := m.AcknowledgeAlert(alertID, "operator"); err != nil {
			t.Fatalf("AcknowledgeAlert: %v", err)
		}

		// Rise to critical while acknowledged -> owed.
		critPool := makePool(storagehealth.RiskCritical, now)
		m.SyncUnifiedResourceIncidents([]unifiedresources.Resource{critPool})

		m.mu.RLock()
		active, _ := m.getActiveAlertNoLock(alertID)
		heldAfterRise := active != nil && active.NotificationHeld
		m.mu.RUnlock()
		if !heldAfterRise {
			t.Fatal("expected critical rise while acknowledged to set NotificationHeld")
		}

		// Easing back to warning while still acknowledged forgets the owed rise
		// because the warning was already notified.
		m.SyncUnifiedResourceIncidents([]unifiedresources.Resource{warnPool})
		m.mu.RLock()
		active, _ = m.getActiveAlertNoLock(alertID)
		heldAfterEase := active != nil && active.NotificationHeld
		m.mu.RUnlock()
		if heldAfterEase {
			t.Fatal("expected easing back to warning to clear owed critical rise")
		}

		// Rising again and unacknowledging delivers the critical escalation.
		m.SyncUnifiedResourceIncidents([]unifiedresources.Resource{critPool})
		if err := m.UnacknowledgeAlert(alertID); err != nil {
			t.Fatalf("UnacknowledgeAlert: %v", err)
		}
		m.sendHeldNotifications()
		waitDelivery(t, delivered, AlertLevelCritical)
	})

	t.Run("new_incident_persists_when_delivery_pending", func(t *testing.T) {
		t.Parallel()
		dir := t.TempDir()
		first := NewManagerWithDataDir(dir)
		cfg := unifiedEvalBaseConfig()
		cfg.Enabled = true
		cfg.ActivationState = ActivationPending
		configureUnifiedEvalManager(t, first, cfg)

		now := time.Now()
		warnPool := makePool(storagehealth.RiskWarning, now)
		alertID := unifiedIncidentAlertID(warnPool, warnPool.Incidents[0])
		first.SyncUnifiedResourceIncidents([]unifiedresources.Resource{warnPool})
		first.Stop()

		second := NewManagerWithDataDir(dir)
		defer second.Stop()
		restored := testRequireActiveAlert(t, second, alertID)
		if restored.Level != AlertLevelWarning {
			t.Fatalf("restored alert level = %q, want warning", restored.Level)
		}
	})
}
