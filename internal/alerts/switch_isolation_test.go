package alerts

import (
	"sync"
	"testing"
	"time"

	"github.com/rcourtman/pulse-go-rewrite/internal/models"
	"github.com/rcourtman/pulse-go-rewrite/internal/recovery"
	"github.com/rcourtman/pulse-go-rewrite/internal/storagehealth"
	"github.com/rcourtman/pulse-go-rewrite/internal/unifiedresources"
)

func TestDisableAllGuestsPreservesIndependentAlertsOnConfigSave(t *testing.T) {
	t.Parallel()
	m := newTestManager(t)
	cfg := unifiedEvalBaseConfig()
	cfg.BackupDefaults = BackupAlertConfig{Enabled: true, WarningDays: 7, CriticalDays: 14}
	cfg.SnapshotDefaults = SnapshotAlertConfig{Enabled: true, WarningDays: 7, CriticalDays: 14}
	cfg.PackageUpdateMinimum = 1
	configureUnifiedEvalManager(t, m, cfg)

	now := time.Now().UTC()
	oldBackup := now.Add(-10 * 24 * time.Hour)
	oldSnapshot := now.Add(-10 * 24 * time.Hour)

	// 1. System alerts.
	if !m.RaiseSystemAlert(SystemAlertInput{
		Type:    NotificationDeliveryAlertType,
		Level:   AlertLevelWarning,
		Message: "Webhook delivery failing",
	}) {
		t.Fatal("expected notification-delivery system alert to raise")
	}
	if !m.RaiseSystemAlert(SystemAlertInput{
		Type:    DeadManMonitoringStalledAlertType,
		Level:   AlertLevelCritical,
		Message: "Monitoring loop stalled",
	}) {
		t.Fatal("expected deadman-monitoring-stalled system alert to raise")
	}

	// 2. Standalone availability check, VM-attached availability check, and non-VMware network incident.
	standaloneAvail := unifiedresources.Resource{
		ID:      "network-endpoint:app-api",
		Type:    unifiedresources.ResourceTypeNetworkEndpoint,
		Name:    "App API",
		Sources: []unifiedresources.DataSource{unifiedresources.SourceAvailability},
		Availability: &unifiedresources.AvailabilityData{
			TargetID: "app-api", Enabled: true, FailureThreshold: 1, ConsecutiveFailures: 2,
		},
		Incidents: []unifiedresources.ResourceIncident{{
			Provider: string(unifiedresources.SourceAvailability), NativeID: "app-api",
			Code: "availability_unreachable", Severity: storagehealth.RiskCritical,
			Source: "availability", Summary: "App API unreachable", StartedAt: now.Add(-time.Hour),
		}},
	}
	vmAvail := unifiedresources.Resource{
		ID:      "pve1:node1:100",
		Type:    unifiedresources.ResourceTypeVM,
		Name:    "web-100",
		Sources: []unifiedresources.DataSource{unifiedresources.SourceProxmox, unifiedresources.SourceAvailability},
		Availability: &unifiedresources.AvailabilityData{
			TargetID: "web-100-http", Enabled: true, FailureThreshold: 1, ConsecutiveFailures: 2,
		},
		Incidents: []unifiedresources.ResourceIncident{{
			Provider: string(unifiedresources.SourceAvailability), NativeID: "web-100-http",
			Code: "availability_unreachable", Severity: storagehealth.RiskCritical,
			Source: "availability", Summary: "web-100 HTTP check failed", StartedAt: now.Add(-time.Hour),
		}},
	}
	genericNetwork := unifiedresources.Resource{
		ID:   "net:br0",
		Type: unifiedresources.ResourceTypeNetwork,
		Name: "br0",
		Incidents: []unifiedresources.ResourceIncident{{
			Provider: "network", NativeID: "br0-down",
			Code: "link_down", Severity: storagehealth.RiskWarning,
			Summary: "Bridge br0 link down", StartedAt: now.Add(-time.Hour),
		}},
	}
	m.SyncUnifiedResourceIncidents([]unifiedresources.Resource{standaloneAvail, vmAvail, genericNetwork})

	// 3. Backup-age (live guest + orphaned) and snapshot-age alerts.
	guestKey := "pve1:node1:100"
	guestsByKey := map[string]GuestLookup{
		guestKey: {ResourceID: guestKey, Name: "web-100", Instance: "pve1", Node: "node1", VMID: 100, Type: "qemu"},
	}
	m.CheckBackups(
		[]recovery.ProtectionRollup{
			{
				RollupID:      "pve-live-100",
				Providers:     []recovery.Provider{recovery.ProviderProxmoxPVE},
				SubjectRef:    &recovery.ExternalRef{ID: guestKey, Type: "qemu", Name: "web-100"},
				LastSuccessAt: &oldBackup,
			},
			{
				RollupID:      "recovery-orphan",
				Providers:     []recovery.Provider{recovery.ProviderProxmoxPBS},
				SubjectRef:    &recovery.ExternalRef{ID: "999", Type: "qemu", Name: "deleted-vm"},
				LastSuccessAt: &oldBackup,
			},
		},
		guestsByKey,
		nil,
	)
	m.CheckSnapshotsForInstance("pve1", []models.GuestSnapshot{{
		ID: "snap-100", Instance: "pve1", Node: "node1", VMID: 100, Type: "qemu", Name: "before-upgrade", Time: oldSnapshot,
	}}, guestsByKey)

	// 4. Guest CPU and powered-off alerts (must resolve on DisableAllGuests).
	m.CheckGuest(models.VM{
		ID: guestKey, Name: "web-100", Node: "node1", Instance: "pve1", VMID: 100,
		Status: "running", CPU: 0.96,
	}, "pve1")
	m.mu.Lock()
	m.setActiveAlertNoLock(canonicalPoweredStateStateID("pve1:node1:101"), &Alert{
		ID:            canonicalPoweredStateStateID("pve1:node1:101"),
		Type:          "powered-off",
		ResourceID:    "pve1:node1:101",
		CanonicalKind: "powered-state",
		Metadata:      map[string]interface{}{"resourceType": "vm"},
	})
	m.mu.Unlock()

	standaloneAvailKey := unifiedIncidentAlertID(standaloneAvail, standaloneAvail.Incidents[0])
	vmAvailKey := unifiedIncidentAlertID(vmAvail, vmAvail.Incidents[0])
	genericNetKey := unifiedIncidentAlertID(genericNetwork, genericNetwork.Incidents[0])
	liveBackupKey := buildCanonicalStateID(guestKey, guestKey+"-backup-age")
	orphanBackupKey := buildCanonicalStateID("backup-subject:recovery-orphan", "backup-subject:recovery-orphan-backup-age")
	snapshotKey := buildCanonicalStateID(guestKey, guestKey+"/snapshot:snap-100")
	guestCPUKey := canonicalMetricStateID(guestKey, "cpu")
	guestPoweredOffKey := canonicalPoweredStateStateID("pve1:node1:101")

	expectedPreserved := []string{
		SystemAlertID(NotificationDeliveryAlertType),
		SystemAlertID(DeadManMonitoringStalledAlertType),
		standaloneAvailKey,
		vmAvailKey,
		genericNetKey,
		liveBackupKey,
		orphanBackupKey,
		snapshotKey,
	}
	for _, id := range append(append([]string(nil), expectedPreserved...), guestCPUKey, guestPoweredOffKey) {
		if !testHasActiveAlert(t, m, id) {
			t.Fatalf("expected alert %q to be active before DisableAllGuests save", id)
		}
	}

	var resolvedMu sync.Mutex
	resolvedIDs := make(map[string]bool)
	m.SetResolvedCallback(func(id string) {
		resolvedMu.Lock()
		resolvedIDs[id] = true
		resolvedMu.Unlock()
	})

	// Saving DisableAllGuests=true must resolve only guest CPU/powered-off alerts.
	cfg = m.GetConfig()
	cfg.DisableAllGuests = true
	m.UpdateConfig(cfg)

	if testHasActiveAlert(t, m, guestCPUKey) {
		t.Fatalf("expected guest CPU alert %q to resolve on DisableAllGuests=true", guestCPUKey)
	}
	if testHasActiveAlert(t, m, guestPoweredOffKey) {
		t.Fatalf("expected guest powered-off alert %q to resolve on DisableAllGuests=true", guestPoweredOffKey)
	}
	resolvedMu.Lock()
	for _, id := range expectedPreserved {
		if !testHasActiveAlert(t, m, id) {
			t.Errorf("DisableAllGuests=true falsely resolved independent alert %q", id)
		}
		if resolvedIDs[id] {
			t.Errorf("DisableAllGuests=true fired false recovery callback for %q", id)
		}
	}
	resolvedMu.Unlock()

	// Explicit per-resource Disabled override still resolves availability, network, and guest recovery alerts.
	cfg = m.GetConfig()
	cfg.Overrides = map[string]ThresholdConfig{
		standaloneAvail.ID: {Disabled: true},
		genericNetwork.ID:  {Disabled: true},
		guestKey:           {Disabled: true},
	}
	m.UpdateConfig(cfg)

	for _, id := range []string{standaloneAvailKey, vmAvailKey, genericNetKey, liveBackupKey, snapshotKey} {
		if testHasActiveAlert(t, m, id) {
			t.Errorf("expected alert %q to resolve on explicit per-resource Disabled override", id)
		}
	}
	// System alerts and unassociated orphaned backup alerts still remain active.
	for _, id := range []string{
		SystemAlertID(NotificationDeliveryAlertType),
		SystemAlertID(DeadManMonitoringStalledAlertType),
		orphanBackupKey,
	} {
		if !testHasActiveAlert(t, m, id) {
			t.Errorf("expected unrelated alert %q to remain active", id)
		}
	}
}

func TestCheckGuestDisableAllGuestsPreservesIndependentGuestAlerts(t *testing.T) {
	t.Parallel()
	m := newTestManager(t)
	cfg := unifiedEvalBaseConfig()
	cfg.BackupDefaults = BackupAlertConfig{Enabled: true, WarningDays: 7, CriticalDays: 14}
	cfg.SnapshotDefaults = SnapshotAlertConfig{Enabled: true, WarningDays: 7, CriticalDays: 14}
	cfg.PackageUpdateMinimum = 1
	configureUnifiedEvalManager(t, m, cfg)

	now := time.Now().UTC()
	guestID := "pve1:node1:200"
	vm := models.VM{
		ID: guestID, Name: "db-200", Node: "node1", Instance: "pve1", VMID: 200,
		Status: "running", CPU: 0.96,
	}

	// Seed guest CPU, backup-age, snapshot-age, Patrol requested, package-updates, and availability alerts on guestID.
	m.CheckGuest(vm, "pve1")
	guestsByKey := map[string]GuestLookup{
		guestID: {ResourceID: guestID, Name: "db-200", Instance: "pve1", Node: "node1", VMID: 200, Type: "qemu"},
	}
	old := now.Add(-10 * 24 * time.Hour)
	m.CheckBackups([]recovery.ProtectionRollup{{
		RollupID:      "pve-live-200",
		Providers:     []recovery.Provider{recovery.ProviderProxmoxPVE},
		SubjectRef:    &recovery.ExternalRef{ID: guestID, Type: "qemu", Name: "db-200"},
		LastSuccessAt: &old,
	}}, guestsByKey, nil)
	m.CheckSnapshotsForInstance("pve1", []models.GuestSnapshot{{
		ID: "snap-200", Instance: "pve1", Node: "node1", VMID: 200, Type: "qemu", Name: "pre-patch", Time: old,
	}}, guestsByKey)

	availRes := unifiedresources.Resource{
		ID: guestID, Type: unifiedresources.ResourceTypeVM, Name: "db-200",
		Sources: []unifiedresources.DataSource{unifiedresources.SourceProxmox, unifiedresources.SourceAvailability},
		Availability: &unifiedresources.AvailabilityData{
			TargetID: "db-200-tcp", Enabled: true, FailureThreshold: 1, ConsecutiveFailures: 2,
		},
		Incidents: []unifiedresources.ResourceIncident{{
			Provider: string(unifiedresources.SourceAvailability), NativeID: "db-200-tcp",
			Code: "availability_unreachable", Severity: storagehealth.RiskCritical,
			Source: "availability", Summary: "db-200 TCP check failed", StartedAt: now.Add(-time.Hour),
		}},
	}
	m.SyncUnifiedResourceIncidents([]unifiedresources.Resource{availRes})

	m.RaiseRequestedAlert(RequestedAlert{
		RequestID: "req-1",
		Request:   "Tell me if db-200 stops",
		Type:      RequestedDownAlertType,
		Level:     AlertLevelWarning,
		Resource:  unifiedresources.Resource{ID: guestID, Name: "db-200", Type: unifiedresources.ResourceTypeVM},
		Message:   "db-200 is down",
	}, now)
	requestedKey := requestedAlertStateID("req-1", guestID)
	packageKey := buildCanonicalStateID(guestID, guestID+"-"+packageUpdateAlert)
	backupKey := buildCanonicalStateID(guestID, guestID+"-backup-age")
	snapshotKey := buildCanonicalStateID(guestID, guestID+"/snapshot:snap-200")
	availKey := unifiedIncidentAlertID(availRes, availRes.Incidents[0])
	cpuKey := canonicalMetricStateID(guestID, "cpu")
	availPendingKey := "avail-pending-200"

	m.mu.Lock()
	m.setActiveAlertNoLock(packageKey, &Alert{
		ID: packageKey, Type: packageUpdateAlert, ResourceID: guestID, StartTime: now,
	})
	m.suppressedUntil[backupKey] = now.Add(time.Hour)
	m.suppressedUntil[cpuKey] = now.Add(time.Hour)
	m.intentPending[availPendingKey] = IntentPendingState{
		ResourceID: guestID, Signal: string(AlertIntentSignalAvailability), FirstMatchedAt: now,
	}
	m.mu.Unlock()

	// DisableAllGuests + repeated CheckGuest polls must clear guest CPU without touching
	// backup-age, snapshot-age, requested, or availability alerts/pending state
	// (UpdateConfig handles package-update retirement silently without recovery callbacks).
	cfg = m.GetConfig()
	cfg.DisableAllGuests = true
	m.UpdateConfig(cfg)
	m.CheckGuest(vm, "pve1")

	if testHasActiveAlert(t, m, cpuKey) {
		t.Fatalf("expected guest CPU alert %q to clear under DisableAllGuests", cpuKey)
	}
	for _, id := range []string{backupKey, snapshotKey, requestedKey, availKey} {
		if !testHasActiveAlert(t, m, id) {
			t.Errorf("CheckGuest under DisableAllGuests falsely cleared %q", id)
		}
	}
	m.mu.RLock()
	_, backupSuppressionKept := m.suppressedUntil[backupKey]
	_, cpuSuppressionKept := m.suppressedUntil[cpuKey]
	_, availPendingKept := m.intentPending[availPendingKey]
	m.mu.RUnlock()
	if !backupSuppressionKept {
		t.Error("expected backup-age flapping suppression to survive DisableAllGuests")
	}
	if cpuSuppressionKept {
		t.Error("expected guest CPU flapping suppression to clear under DisableAllGuests")
	}
	if !availPendingKept {
		t.Error("expected pending availability intent to survive DisableAllGuests")
	}

	// An explicit per-guest pulse-no-alerts tag suppresses backup-age and snapshot-age
	// while still preserving Patrol requested, package-update, and availability alerts
	// from being resolved as recoveries by CheckGuest.
	cfg.DisableAllGuests = false
	m.UpdateConfig(cfg)
	m.mu.Lock()
	m.setActiveAlertNoLock(packageKey, &Alert{
		ID: packageKey, Type: packageUpdateAlert, ResourceID: guestID, StartTime: now,
	})
	m.mu.Unlock()
	vm.Tags = []string{"pulse-no-alerts"}
	m.CheckGuest(vm, "pve1")

	if testHasActiveAlert(t, m, backupKey) || testHasActiveAlert(t, m, snapshotKey) {
		t.Error("expected pulse-no-alerts tag to suppress guest backup-age and snapshot-age alerts")
	}
	for _, id := range []string{requestedKey, packageKey, availKey} {
		if !testHasActiveAlert(t, m, id) {
			t.Errorf("pulse-no-alerts tag on CheckGuest falsely resolved %q", id)
		}
	}
}

func TestSyncUnifiedResourceIncidentsMatchesGlobalSwitches(t *testing.T) {
	t.Parallel()
	m := newTestManager(t)
	cfg := unifiedEvalBaseConfig()
	configureUnifiedEvalManager(t, m, cfg)
	now := time.Now().UTC()

	pbsRes := unifiedresources.Resource{
		ID:   "pbs-main",
		Type: unifiedresources.ResourceTypePBS,
		Name: "pbs-main",
		Sources: []unifiedresources.DataSource{
			unifiedresources.SourcePBS,
			unifiedresources.SourceAvailability,
		},
		Availability: &unifiedresources.AvailabilityData{
			TargetID: "pbs-ui", Enabled: true, FailureThreshold: 1, ConsecutiveFailures: 2,
		},
		Incidents: []unifiedresources.ResourceIncident{
			{
				Provider: "pulse", NativeID: "pbs-main:ds1", Code: "pbs_datastore_error",
				Severity: storagehealth.RiskCritical, Summary: "Datastore I/O error", StartedAt: now.Add(-time.Hour),
			},
			{
				Provider: string(unifiedresources.SourceAvailability), NativeID: "pbs-ui", Code: "availability_unreachable",
				Severity: storagehealth.RiskCritical, Source: "availability", Summary: "PBS UI unreachable", StartedAt: now.Add(-time.Hour),
			},
		},
	}
	cephRes := unifiedresources.Resource{
		ID:   "ceph:cluster-1",
		Type: unifiedresources.ResourceTypeCeph,
		Name: "ceph-cluster",
		Incidents: []unifiedresources.ResourceIncident{{
			Provider: "proxmox", NativeID: "ceph-health", Code: "ceph_health_err",
			Severity: storagehealth.RiskCritical, Summary: "Ceph cluster HEALTH_ERR", StartedAt: now.Add(-time.Hour),
		}},
	}
	resources := []unifiedresources.Resource{pbsRes, cephRes}
	m.SyncUnifiedResourceIncidents(resources)

	pbsPostureID := unifiedIncidentAlertID(pbsRes, pbsRes.Incidents[0])
	pbsAvailID := unifiedIncidentAlertID(pbsRes, pbsRes.Incidents[1])
	cephID := unifiedIncidentAlertID(cephRes, cephRes.Incidents[0])

	for _, id := range []string{pbsPostureID, pbsAvailID, cephID} {
		assertAlertPresent(t, m, id)
	}

	// Disabling PBS and Storage must resolve PBS posture and Ceph incidents on save
	// AND keep SyncUnifiedResourceIncidents from re-firing them on the next poll,
	// while leaving the availability check alert intact.
	cfg = m.GetConfig()
	cfg.DisableAllPBS = true
	cfg.DisableAllStorage = true
	m.UpdateConfig(cfg)
	assertAlertMissing(t, m, pbsPostureID)
	assertAlertMissing(t, m, cephID)
	assertAlertPresent(t, m, pbsAvailID)

	m.SyncUnifiedResourceIncidents(resources)
	assertAlertMissing(t, m, pbsPostureID)
	assertAlertMissing(t, m, cephID)
	assertAlertPresent(t, m, pbsAvailID)

	// Re-enabling PBS and Storage restores both incidents on the next sync.
	cfg.DisableAllPBS = false
	cfg.DisableAllStorage = false
	m.UpdateConfig(cfg)
	m.SyncUnifiedResourceIncidents(resources)
	assertAlertPresent(t, m, pbsPostureID)
	assertAlertPresent(t, m, cephID)
	assertAlertPresent(t, m, pbsAvailID)
}
