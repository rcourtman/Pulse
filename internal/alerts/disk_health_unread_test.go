package alerts

import (
	"testing"

	"github.com/rcourtman/pulse-go-rewrite/pkg/proxmox"
)

// SMART answers UNKNOWN or nothing for a disk it cannot read, such as one that
// sleeps. That is not a recovery of a disk that failed.
func TestFailedDiskAlertStaysWhileHealthCannotBeRead(t *testing.T) {
	t.Parallel()
	disk := func(serial, health string) proxmox.Disk {
		return proxmox.Disk{DevPath: "/dev/sdb", Model: "Crucial MX500", Serial: serial, Type: "ssd", Health: health, Wearout: 95}
	}
	for _, tc := range []struct {
		name  string
		next  proxmox.Disk
		stays bool
	}{
		{"unknown", disk("S1", "UNKNOWN"), true},
		{"empty", disk("S1", ""), true},
		{"unknown without a serial", disk("", "UNKNOWN"), true},
		{"passed", disk("S1", "PASSED"), false},
		{"ok", disk("S1", "OK"), false},
		{"another disk in its place", disk("S2", "UNKNOWN"), false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			m := newTestManager(t)
			m.CheckDiskHealth("lab", "pve1", disk("S1", "FAILED"))
			if got := len(m.GetActiveAlerts()); got != 1 {
				t.Fatalf("alerts for a failed disk = %d, want 1", got)
			}
			m.CheckDiskHealth("lab", "pve1", tc.next)
			if stays := len(m.GetActiveAlerts()) == 1; stays != tc.stays {
				t.Fatalf("alert stays = %t, want %t", stays, tc.stays)
			}
		})
	}
}
