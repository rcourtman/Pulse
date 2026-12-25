package alerts

import (
	"slices"
	"testing"

	"github.com/rcourtman/pulse-go-rewrite/internal/models"
)

// Proxmox lists the pool and its disk groups as devices too. One bad disk must
// not raise an alert for each of them.
func TestZFSPoolAndGroupRowsDoNotRepeatADiskAlert(t *testing.T) {
	t.Parallel()
	row := func(name, state string, leaf bool, errors int64) models.ZFSDevice {
		kind := "mirror"
		if leaf {
			kind = "disk"
		}
		return models.ZFSDevice{Name: name, Type: kind, State: state, ReadErrors: errors}
	}
	pool, mirror := row("tank", "DEGRADED", false, 0), row("mirror-0", "DEGRADED", false, 0)
	for _, tc := range []struct {
		name    string
		devices []models.ZFSDevice
		want    []string
	}{
		{"faulted disk", []models.ZFSDevice{pool, mirror, row("sda", "FAULTED", true, 0)}, []string{"sda"}},
		{"disk with errors", []models.ZFSDevice{pool, mirror, row("sda", "ONLINE", true, 3)}, []string{"sda"}},
		{"group without a bad disk", []models.ZFSDevice{pool, mirror}, []string{"mirror-0"}},
		{"group with its own errors", []models.ZFSDevice{pool, row("mirror-0", "DEGRADED", false, 2), row("sda", "FAULTED", true, 0)}, []string{"mirror-0", "sda"}},
		{"group that is gone", []models.ZFSDevice{pool, row("mirror-0", "UNAVAIL", false, 0), row("sda", "FAULTED", true, 0)}, []string{"mirror-0", "sda"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			m := newTestManager(t)
			m.CheckStorage(models.Storage{ID: "lab-pve1-tank", Name: "tank", Node: "pve1", Instance: "lab", Type: "zfspool", Status: "available",
				ZFSPool: &models.ZFSPool{Name: "tank", State: "DEGRADED", Status: "One or more devices has faulted", Devices: tc.devices}})
			var got []string
			poolAlert := false
			for _, alert := range m.GetActiveAlerts() {
				if alert.Type == "zfs-device" {
					got = append(got, metadataStringValue(alert.Metadata, "device_name"))
				}
				poolAlert = poolAlert || alert.Type == "zfs-pool-state"
			}
			slices.Sort(got)
			if !slices.Equal(got, tc.want) || !poolAlert {
				t.Fatalf("device alerts = %v, pool alert = %t, want %v and the pool alert", got, poolAlert, tc.want)
			}
		})
	}
}
