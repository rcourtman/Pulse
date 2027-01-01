package models

import (
	"testing"
	"time"
)

// A snapshot PBS verified and found corrupt is not a backup to count on, so a
// guest's last backup is the newest one that is not known to be damaged.
func TestSyncGuestBackupTimesSkipsFailedVerification(t *testing.T) {
	good := time.Now().Add(-48 * time.Hour).Truncate(time.Second)
	damaged := good.Add(24 * time.Hour)
	failed := map[string]interface{}{"state": "failed", "upid": "UPID:pbs"}

	state := NewState()
	state.UpdateVMs([]VM{{ID: "pve-100", VMID: 100, Instance: "pve", Node: "node", Name: "direct"}})
	state.UpdateContainers([]Container{{ID: "pve-101", VMID: 101, Instance: "pve", Node: "node", Name: "through-pve"}})
	state.UpdatePBSBackups("pbs", []PBSBackup{
		{ID: "good", Instance: "pbs", Datastore: "d", BackupType: "vm", VMID: "100", BackupTime: good, Size: 10},
		{ID: "damaged", Instance: "pbs", Datastore: "d", BackupType: "vm", VMID: "100", BackupTime: damaged, Size: 10, VerificationRaw: failed},
	})
	state.UpdateStorageBackupsForInstance("pve", []StorageBackup{
		{ID: "good", Storage: "s", Instance: "pve", Type: "lxc", VMID: 101, Time: good, Size: 10, IsPBS: true},
		{ID: "damaged", Storage: "s", Instance: "pve", Type: "lxc", VMID: 101, Time: damaged, Size: 10, IsPBS: true, Verification: "failed"},
	})
	state.SyncGuestBackupTimes()

	snapshot := state.GetSnapshot()
	if got := snapshot.VMs[0].LastBackup; !got.Equal(good) {
		t.Errorf("VM last backup = %s, want the undamaged one at %s", got, good)
	}
	if got := snapshot.Containers[0].LastBackup; !got.Equal(good) {
		t.Errorf("container last backup = %s, want the undamaged one at %s", got, good)
	}
}
