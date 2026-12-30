package alerts

import (
	"fmt"
	"reflect"
	"testing"
	"time"

	"github.com/rcourtman/pulse-go-rewrite/internal/models"
	"github.com/rcourtman/pulse-go-rewrite/internal/recovery"
)

// The count shown before a save must be what the save then raises.
func TestRecoveryAlertPreviewCountsWhatASaveWouldRaise(t *testing.T) {
	t.Parallel()
	m := newTestManager(t)
	m.ClearActiveAlerts()
	cfg := m.GetConfig()
	cfg.Enabled = true
	cfg.BackupDefaults.Enabled, cfg.SnapshotDefaults.Enabled = false, false
	m.UpdateConfig(cfg)

	now := time.Now()
	rollups, guestsByKey, guestsByVMID, key := backupTestFixtures(now, 10)
	snapshots := []models.GuestSnapshot{
		{ID: key + ":old", Name: "old", Node: "node", Instance: "inst", Type: "qemu", VMID: 100, Time: now.Add(-40 * 24 * time.Hour)},
		{ID: key + ":new", Name: "new", Node: "node", Instance: "inst", Type: "qemu", VMID: 100, Time: now.Add(-time.Hour)},
	}
	backups := BackupAlertConfig{Enabled: true, WarningDays: 7, CriticalDays: 14}
	snapshotAge := SnapshotAlertConfig{Enabled: true, WarningDays: 30, CriticalDays: 45}
	preview := func() (int, int) {
		return m.PreviewBackupAlerts(backups, rollups, guestsByKey, guestsByVMID, nil),
			m.PreviewSnapshotAlerts(snapshotAge, snapshots, guestsByKey)
	}

	if b, s := preview(); b != 1 || s != 1 {
		t.Fatalf("preview = %d backup and %d snapshot alerts, want 1 and 1", b, s)
	}
	if active := m.GetActiveAlerts(); len(active) != 0 {
		t.Fatalf("a preview raised alerts: %+v", active)
	}

	cfg = m.GetConfig()
	cfg.BackupDefaults, cfg.SnapshotDefaults = backups, snapshotAge
	m.UpdateConfig(cfg)
	m.CheckBackups(rollups, guestsByKey, guestsByVMID)
	m.CheckSnapshotsForInstance("inst", snapshots, guestsByKey)
	if active := m.GetActiveAlerts(); len(active) != 2 {
		t.Fatalf("saving raised %d alerts, want the 2 that were announced", len(active))
	}
	if b, s := preview(); b != 0 || s != 0 {
		t.Fatalf("preview counts %d and %d alerts that are already open", b, s)
	}
}

// Backup and snapshot alerts ship off. Turning them on for one guest shows
// Enabled on its row, so that guest must alert and the others must not.
func TestRecoveryAlertsEnabledForOneGuestWhileDefaultIsOff(t *testing.T) {
	t.Parallel()
	m := newTestManager(t)
	m.ClearActiveAlerts()

	cfg := m.GetConfig()
	cfg.Enabled = true
	cfg.BackupDefaults = BackupAlertConfig{Enabled: false, WarningDays: 7, CriticalDays: 14}
	cfg.SnapshotDefaults = SnapshotAlertConfig{Enabled: false, WarningDays: 30, CriticalDays: 45}
	cfg.Overrides = map[string]ThresholdConfig{
		"inst:node:100": {
			Backup:   &BackupAlertConfig{Enabled: true},
			Snapshot: &SnapshotAlertConfig{Enabled: true},
		},
	}
	m.UpdateConfig(cfg)

	now := time.Now()
	rollups, guestsByKey, guestsByVMID, _ := backupTestFixtures(now, 10)
	other := rollups[0]
	otherRef := *other.SubjectRef
	otherRef.ID, otherRef.Name = "inst:node:101", "other"
	other.RollupID, other.SubjectRef = "res:vm:proxmox:inst:node:101", &otherRef
	rollups = append(rollups, other)
	otherLookup := GuestLookup{ResourceID: "inst:node:101", Name: "other", Instance: "inst", Node: "node", Type: "qemu", VMID: 101}
	guestsByKey[BuildGuestKey("inst", "node", 101)] = otherLookup
	guestsByVMID["101"] = []GuestLookup{otherLookup}

	var snapshots []models.GuestSnapshot
	for _, vmid := range []int{100, 101} {
		id := BuildGuestKey("inst", "node", vmid)
		snapshots = append(snapshots, models.GuestSnapshot{
			ID: id + ":old", Name: "old", Node: "node", Instance: "inst", Type: "qemu",
			VMID: vmid, Time: now.Add(-40 * 24 * time.Hour),
		})
	}

	check := func(want map[string]string) {
		t.Helper()
		m.CheckBackups(rollups, guestsByKey, guestsByVMID)
		m.CheckSnapshotsForInstance("inst", snapshots, guestsByKey)
		got := map[string]string{}
		for _, alert := range m.GetActiveAlerts() {
			got[alert.Type+" "+alert.ResourceID] = string(alert.Level)
		}
		if len(got) != len(want) {
			t.Fatalf("active alerts = %v, want %v", got, want)
		}
		for key, level := range want {
			if got[key] != level {
				t.Fatalf("active alerts = %v, want %v", got, want)
			}
		}
	}
	firing := map[string]string{"backup-age inst:node:100": "warning", "snapshot-age inst:node:100": "warning"}
	check(firing)

	// An unrelated save must not resolve them and have the next poll raise
	// and notify them again.
	m.UpdateConfig(m.GetConfig())
	if active := m.GetActiveAlerts(); len(active) != 2 {
		t.Fatalf("a settings save cleared the guest's own alerts: %+v", active)
	}
	check(firing)

	cfg = m.GetConfig()
	cfg.Overrides = map[string]ThresholdConfig{}
	m.UpdateConfig(cfg)
	check(map[string]string{})
}

func makeRecoveryPreviewFixtures(now time.Time, vmids []int, names map[int]string, tags map[int][]string) ([]recovery.ProtectionRollup, map[string]GuestLookup, map[string][]GuestLookup, []models.GuestSnapshot) {
	rollups := make([]recovery.ProtectionRollup, 0, len(vmids))
	guestsByKey := make(map[string]GuestLookup, len(vmids))
	guestsByVMID := make(map[string][]GuestLookup, len(vmids))
	snapshots := make([]models.GuestSnapshot, 0, len(vmids))
	oldBackup := now.Add(-10 * 24 * time.Hour)
	for _, vmid := range vmids {
		key := BuildGuestKey("inst", "node", vmid)
		name := names[vmid]
		if name == "" {
			name = fmt.Sprintf("vm-%d", vmid)
		}
		lookup := GuestLookup{
			ResourceID: key,
			Name:       name,
			Instance:   "inst",
			Node:       "node",
			Type:       "qemu",
			VMID:       vmid,
			Tags:       tags[vmid],
		}
		guestsByKey[key] = lookup
		guestsByVMID[fmt.Sprintf("%d", vmid)] = []GuestLookup{lookup}
		rollups = append(rollups, recovery.ProtectionRollup{
			RollupID:      "res:vm:proxmox:" + key,
			Providers:     []recovery.Provider{recovery.ProviderProxmoxPVE},
			LastSuccessAt: &oldBackup,
			LastOutcome:   recovery.OutcomeSuccess,
			SubjectRef: &recovery.ExternalRef{
				Type: "proxmox-vm",
				ID:   key,
				Name: name,
			},
		})
		snapshots = append(snapshots, models.GuestSnapshot{
			ID:       key + ":old",
			Name:     "old",
			Node:     "node",
			Instance: "inst",
			Type:     "qemu",
			VMID:     vmid,
			Time:     now.Add(-40 * 24 * time.Hour),
		})
	}
	return rollups, guestsByKey, guestsByVMID, snapshots
}

// Active maintenance windows and operator monitoring suppression hold back
// backup and snapshot alerts during live evaluation; preview must match.
func TestRecoveryAlertPreviewHonorsMaintenanceAndOperatorSuppression(t *testing.T) {
	t.Parallel()
	m := newTestManager(t)
	m.ClearActiveAlerts()
	cfg := m.GetConfig()
	cfg.Enabled = true
	cfg.BackupDefaults.Enabled, cfg.SnapshotDefaults.Enabled = false, false
	m.UpdateConfig(cfg)

	now := time.Now().UTC()
	activeStart := now.Add(-15 * time.Minute)
	activeEnd := now.Add(45 * time.Minute)
	expiredStart := now.Add(-2 * time.Hour)
	expiredEnd := now.Add(-1 * time.Hour)

	rollups, guestsByKey, guestsByVMID, snapshots := makeRecoveryPreviewFixtures(now, []int{100, 101, 102}, nil, nil)
	backups := BackupAlertConfig{Enabled: true, WarningDays: 7, CriticalDays: 14}
	snapshotAge := SnapshotAlertConfig{Enabled: true, WarningDays: 30, CriticalDays: 45}

	// All 3 guests under active maintenance: preview must predict 0, matching live evaluation.
	m.SetOperatorIntentContextResolver(func(_ string, _ time.Time) (OperatorIntentContext, bool) {
		return OperatorIntentContext{
			MaintenanceStartAt: &activeStart,
			MaintenanceEndAt:   &activeEnd,
			MaintenanceReason:  "host patching",
		}, true
	})
	if b := m.PreviewBackupAlerts(backups, rollups, guestsByKey, guestsByVMID, nil); b != 0 {
		t.Fatalf("PreviewBackupAlerts under active maintenance = %d, want 0", b)
	}
	if s := m.PreviewSnapshotAlerts(snapshotAge, snapshots, guestsByKey); s != 0 {
		t.Fatalf("PreviewSnapshotAlerts under active maintenance = %d, want 0", s)
	}
	if active := m.GetActiveAlerts(); len(active) != 0 {
		t.Fatalf("preview mutated active alerts: %+v", active)
	}

	// Mixed operator states across 6 guests:
	// 100 active maintenance (suppressed), 101 expired maintenance (alerts),
	// 102 muted (suppressed), 103 retired (suppressed),
	// 104 expected_offline (does not suppress backup/snapshot), 105 normal (alerts).
	rollups6, guestsByKey6, guestsByVMID6, snapshots6 := makeRecoveryPreviewFixtures(now, []int{100, 101, 102, 103, 104, 105}, nil, nil)
	m.SetOperatorIntentContextResolver(func(resourceID string, _ time.Time) (OperatorIntentContext, bool) {
		switch resourceID {
		case BuildGuestKey("inst", "node", 100):
			return OperatorIntentContext{MaintenanceStartAt: &activeStart, MaintenanceEndAt: &activeEnd}, true
		case BuildGuestKey("inst", "node", 101):
			return OperatorIntentContext{MaintenanceStartAt: &expiredStart, MaintenanceEndAt: &expiredEnd}, true
		case BuildGuestKey("inst", "node", 102):
			return OperatorIntentContext{MonitoringMode: "muted"}, true
		case BuildGuestKey("inst", "node", 103):
			return OperatorIntentContext{LifecycleState: "retired"}, true
		case BuildGuestKey("inst", "node", 104):
			return OperatorIntentContext{MonitoringMode: "expected_offline"}, true
		default:
			return OperatorIntentContext{}, false
		}
	})
	wantBackups := m.PreviewBackupAlerts(backups, rollups6, guestsByKey6, guestsByVMID6, nil)
	wantSnapshots := m.PreviewSnapshotAlerts(snapshotAge, snapshots6, guestsByKey6)
	if wantBackups != 3 || wantSnapshots != 3 {
		t.Fatalf("mixed operator state preview = (%d backups, %d snapshots), want (3, 3)", wantBackups, wantSnapshots)
	}
	if active := m.GetActiveAlerts(); len(active) != 0 {
		t.Fatalf("preview mutated active alerts: %+v", active)
	}

	// Saving and running live evaluation must raise the exact same count (3 + 3 = 6).
	cfg = m.GetConfig()
	cfg.BackupDefaults, cfg.SnapshotDefaults = backups, snapshotAge
	m.UpdateConfig(cfg)
	m.CheckBackups(rollups6, guestsByKey6, guestsByVMID6)
	m.CheckSnapshotsForInstance("inst", snapshots6, guestsByKey6)
	if active := m.GetActiveAlerts(); len(active) != wantBackups+wantSnapshots {
		t.Fatalf("live evaluation raised %d alerts, want %d predicted by preview", len(active), wantBackups+wantSnapshots)
	}
	if b := m.PreviewBackupAlerts(backups, rollups6, guestsByKey6, guestsByVMID6, nil); b != 0 {
		t.Fatalf("preview after live save = %d backups, want 0", b)
	}
	if s := m.PreviewSnapshotAlerts(snapshotAge, snapshots6, guestsByKey6); s != 0 {
		t.Fatalf("preview after live save = %d snapshots, want 0", s)
	}

	// Migrated guest already has an open backup alert on node; moving to node2 must not count as a new alert.
	migratedKey := BuildGuestKey("inst", "node2", 105)
	migratedLookup := GuestLookup{ResourceID: migratedKey, Name: "vm-105", Instance: "inst", Node: "node2", Type: "qemu", VMID: 105}
	oldBackup := now.Add(-10 * 24 * time.Hour)
	migratedRollups := []recovery.ProtectionRollup{{
		RollupID:      "res:vm:proxmox:" + migratedKey,
		Providers:     []recovery.Provider{recovery.ProviderProxmoxPVE},
		LastSuccessAt: &oldBackup,
		LastOutcome:   recovery.OutcomeSuccess,
		SubjectRef:    &recovery.ExternalRef{Type: "proxmox-vm", ID: migratedKey, Name: "vm-105"},
	}}
	if b := m.PreviewBackupAlerts(backups, migratedRollups, map[string]GuestLookup{migratedKey: migratedLookup}, map[string][]GuestLookup{"105": {migratedLookup}}, nil); b != 0 {
		t.Fatalf("preview counted migrated already-open backup alert = %d, want 0", b)
	}
}

// Draft per-guest overrides, disabled flags, prefixes, and tag filters in the
// preview payload must be evaluated without mutating saved configuration.
func TestRecoveryAlertPreviewAppliesDraftOverridesAndExclusions(t *testing.T) {
	t.Parallel()
	m := newTestManager(t)
	m.ClearActiveAlerts()

	key100 := BuildGuestKey("inst", "node", 100)
	key101 := BuildGuestKey("inst", "node", 101)
	key102 := BuildGuestKey("inst", "node", 102)

	cfg := m.GetConfig()
	cfg.Enabled = true
	cfg.BackupDefaults = BackupAlertConfig{Enabled: false, WarningDays: 7, CriticalDays: 14}
	cfg.SnapshotDefaults = SnapshotAlertConfig{Enabled: false, WarningDays: 30, CriticalDays: 45}
	// Saved config excludes 100 via override and prefix "saved-".
	cfg.Overrides = map[string]ThresholdConfig{
		key100: {Disabled: true},
	}
	cfg.IgnoredGuestPrefixes = []string{"saved-"}
	m.UpdateConfig(cfg)
	beforeCfg := m.GetConfig()

	now := time.Now().UTC()
	rollups, guestsByKey, guestsByVMID, snapshots := makeRecoveryPreviewFixtures(
		now,
		[]int{100, 101, 102},
		map[int]string{100: "db-prod", 101: "saved-staging", 102: "dev-cache"},
		map[int][]string{100: {"prod"}, 101: {"staging"}, 102: {"ephemeral"}},
	)
	backupsOn := BackupAlertConfig{Enabled: true, WarningDays: 7, CriticalDays: 14}
	snapshotsOn := SnapshotAlertConfig{Enabled: true, WarningDays: 30, CriticalDays: 45}

	// Backward compatibility: omitting optional draft fields uses saved overrides & prefixes (100 disabled, 101 ignored prefix -> only 102 counts).
	omittedDraft := BackupAlertPreviewDraft{
		BackupDefaults:   backupsOn,
		SnapshotDefaults: snapshotsOn,
	}
	if b, s := m.PreviewBackupAlertsDraft(omittedDraft, rollups, guestsByKey, guestsByVMID, nil), m.PreviewSnapshotAlertsDraft(omittedDraft, snapshots, guestsByKey); b != 1 || s != 1 {
		t.Fatalf("omitted draft fields preview = (%d, %d), want (1, 1)", b, s)
	}

	// Explicit empty overrides + empty ignored prefixes clears saved exclusions -> all 3 count.
	emptyPrefixes := []string{}
	clearedDraft := BackupAlertPreviewDraft{
		BackupDefaults:       backupsOn,
		SnapshotDefaults:     snapshotsOn,
		Overrides:            map[string]ThresholdConfig{},
		IgnoredGuestPrefixes: &emptyPrefixes,
	}
	if b, s := m.PreviewBackupAlertsDraft(clearedDraft, rollups, guestsByKey, guestsByVMID, nil), m.PreviewSnapshotAlertsDraft(clearedDraft, snapshots, guestsByKey); b != 3 || s != 3 {
		t.Fatalf("explicitly cleared draft exclusions preview = (%d, %d), want (3, 3)", b, s)
	}

	// Draft per-guest exclusions + prefix + tag blacklist:
	// 100 backup disabled (snapshot still enabled), 101 disabled entirely, 102 excluded by draft prefix "dev-".
	devPrefixes := []string{"dev-"}
	draftExcluded := BackupAlertPreviewDraft{
		BackupDefaults:   backupsOn,
		SnapshotDefaults: snapshotsOn,
		Overrides: map[string]ThresholdConfig{
			key100: {Backup: &BackupAlertConfig{Enabled: false}},
			key101: {Disabled: true},
		},
		IgnoredGuestPrefixes: &devPrefixes,
	}
	if b, s := m.PreviewBackupAlertsDraft(draftExcluded, rollups, guestsByKey, guestsByVMID, nil), m.PreviewSnapshotAlertsDraft(draftExcluded, snapshots, guestsByKey); b != 0 || s != 1 {
		t.Fatalf("draft overrides + prefix preview = (%d, %d), want (0, 1)", b, s)
	}

	// Draft tag whitelist & blacklist:
	prodOnly := []string{"prod"}
	tagDraft := BackupAlertPreviewDraft{
		BackupDefaults:       backupsOn,
		SnapshotDefaults:     snapshotsOn,
		Overrides:            map[string]ThresholdConfig{},
		IgnoredGuestPrefixes: &emptyPrefixes,
		GuestTagWhitelist:    &prodOnly,
	}
	if b, s := m.PreviewBackupAlertsDraft(tagDraft, rollups, guestsByKey, guestsByVMID, nil), m.PreviewSnapshotAlertsDraft(tagDraft, snapshots, guestsByKey); b != 1 || s != 1 {
		t.Fatalf("draft tag whitelist preview = (%d, %d), want (1, 1)", b, s)
	}
	blockEphemeral := []string{"ephemeral"}
	blacklistDraft := BackupAlertPreviewDraft{
		BackupDefaults:       backupsOn,
		SnapshotDefaults:     snapshotsOn,
		Overrides:            map[string]ThresholdConfig{},
		IgnoredGuestPrefixes: &emptyPrefixes,
		GuestTagBlacklist:    &blockEphemeral,
	}
	if b, s := m.PreviewBackupAlertsDraft(blacklistDraft, rollups, guestsByKey, guestsByVMID, nil), m.PreviewSnapshotAlertsDraft(blacklistDraft, snapshots, guestsByKey); b != 2 || s != 2 {
		t.Fatalf("draft tag blacklist preview = (%d, %d), want (2, 2)", b, s)
	}

	// Draft enables backup/snapshot for one guest while defaults remain off -> predicts only that guest.
	perGuestEnableDraft := BackupAlertPreviewDraft{
		BackupDefaults:   BackupAlertConfig{Enabled: false, WarningDays: 7, CriticalDays: 14},
		SnapshotDefaults: SnapshotAlertConfig{Enabled: false, WarningDays: 30, CriticalDays: 45},
		Overrides: map[string]ThresholdConfig{
			key102: {
				Backup:   &BackupAlertConfig{Enabled: true},
				Snapshot: &SnapshotAlertConfig{Enabled: true},
			},
		},
		IgnoredGuestPrefixes: &emptyPrefixes,
	}
	if bEnabled, sEnabled := m.PreviewAlertsEnabled(perGuestEnableDraft); !bEnabled || !sEnabled {
		t.Fatalf("PreviewAlertsEnabled with per-guest override = (%v, %v), want (true, true)", bEnabled, sEnabled)
	}
	if b, s := m.PreviewBackupAlertsDraft(perGuestEnableDraft, rollups, guestsByKey, guestsByVMID, nil), m.PreviewSnapshotAlertsDraft(perGuestEnableDraft, snapshots, guestsByKey); b != 1 || s != 1 {
		t.Fatalf("per-guest enable while default off preview = (%d, %d), want (1, 1)", b, s)
	}

	// Saved config and active alerts must be completely untouched.
	if active := m.GetActiveAlerts(); len(active) != 0 {
		t.Fatalf("preview mutated active alerts: %+v", active)
	}
	afterCfg := m.GetConfig()
	if !reflect.DeepEqual(afterCfg.Overrides, beforeCfg.Overrides) || !reflect.DeepEqual(afterCfg.IgnoredGuestPrefixes, beforeCfg.IgnoredGuestPrefixes) {
		t.Fatalf("preview mutated saved config: overrides=%+v (want %+v) prefixes=%+v (want %+v)", afterCfg.Overrides, beforeCfg.Overrides, afterCfg.IgnoredGuestPrefixes, beforeCfg.IgnoredGuestPrefixes)
	}
}
