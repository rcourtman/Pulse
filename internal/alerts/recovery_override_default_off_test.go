package alerts

import (
	"testing"
	"time"

	"github.com/rcourtman/pulse-go-rewrite/internal/models"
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
