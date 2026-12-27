package monitoring

import (
	"testing"

	"github.com/rcourtman/pulse-go-rewrite/pkg/proxmox"
)

// PVE lists container archives from before version 4 as vzdump-openvz and
// treats them as LXC backups (pve-manager Utils.js, volume_is_lxc_backup).
func TestPVEStorageBackupTypeReadsOpenVZArchiveAsContainer(t *testing.T) {
	for volid, want := range map[string]string{
		"local:backup/vzdump-openvz-101-2015_10_27-01_00_00.tar.lzo": "lxc",
		"local:backup/vzdump-openvz-102-2015_10_27-01_00_00.tar.lzo": "unknown", // not the VMID PVE reported
	} {
		got := pveStorageBackupType(proxmox.StorageContent{Volid: volid, Content: "backup", VMID: 101, Format: "tar.lzo"})
		if got != want {
			t.Errorf("%s: type=%q, want %q", volid, got, want)
		}
	}
}
