package monitoring

import (
	"testing"

	"github.com/rcourtman/pulse-go-rewrite/internal/alerts"
	"github.com/rcourtman/pulse-go-rewrite/internal/models"
)

// A linked agent's link type must not hide a proven 0% life reading from the
// Proxmox disk alert. The agent's own SMART alert stands aside for the
// node's, so nothing else would raise it.
func TestSpentSSDRaisesWearAlertWhateverLinkTheAgentNames(t *testing.T) {
	t.Parallel()
	used := 100
	nodes := []models.Node{{Name: "n1", Instance: "pve", LinkedAgentID: "h1"}}
	sasRow := models.HostDiskSMART{Device: "sda", Serial: "S1", Type: "sas", Health: "PASSED"}
	sataRow := models.HostDiskSMART{Device: "sda", Serial: "S1", Type: "sata", Health: "PASSED",
		Attributes: &models.SMARTAttributes{PercentageUsed: &used}}
	proxmoxRow := func(diskType string) models.PhysicalDisk {
		return models.PhysicalDisk{Instance: "pve", Node: "n1", DevPath: "/dev/sda", Serial: "S1", Type: diskType, Health: "PASSED"}
	}
	merge := func(disk models.PhysicalDisk, row models.HostDiskSMART) models.PhysicalDisk {
		hosts := []models.Host{{ID: "h1", Sensors: models.HostSensorSummary{SMART: []models.HostDiskSMART{row}}}}
		return mergeHostAgentSMARTIntoDisks([]models.PhysicalDisk{disk}, nodes, hosts, nil)[0]
	}
	for name, tc := range map[string]struct {
		disk models.PhysicalDisk
		want int
	}{
		"ssd that the agent calls sas":  {merge(proxmoxRow("ssd"), sasRow), 1},
		"hdd that the agent calls sas":  {merge(proxmoxRow("hdd"), sasRow), 0},
		"agent inventory without a ssd": {physicalDisksFromHostAgentSMART("pve", "n1", []models.HostDiskSMART{sataRow})[0], 1},
	} {
		t.Run(name, func(t *testing.T) {
			manager := alerts.NewManagerWithDataDir(t.TempDir())
			t.Cleanup(manager.Stop)
			monitor := &Monitor{alertManager: manager}
			monitor.checkPhysicalDiskAlerts("pve", tc.disk, nil)
			if got := len(manager.GetActiveAlerts()); got != tc.want {
				t.Fatalf("raised %d alerts for %+v, want %d", got, tc.disk, tc.want)
			}
			// Excluding the disk stands for a healthy reading, not a spent one.
			for i := 0; i < 3; i++ {
				monitor.checkPhysicalDiskAlerts("pve", tc.disk, []string{"sda"})
			}
			if got := len(manager.GetActiveAlerts()); got != 0 {
				t.Fatalf("%d alerts left on an excluded disk", got)
			}
		})
	}
}
