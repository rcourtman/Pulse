package monitoring

import (
	"context"
	"testing"
	"time"

	"github.com/rcourtman/pulse-go-rewrite/internal/config"
	"github.com/rcourtman/pulse-go-rewrite/internal/models"
	"github.com/rcourtman/pulse-go-rewrite/internal/unifiedresources"
)

// Between full disk polls the node's own sensor readings keep disk
// temperatures current, however the disk is matched to its reading.
func TestSkippedDiskPollRefreshesNodeSensorTemperatures(t *testing.T) {
	t.Parallel()
	nvme := func(value float64) *models.Temperature {
		return &models.Temperature{Available: true, HasNVMe: true, NVMe: []models.NVMeTemp{{Device: "nvme0", Temp: value}}}
	}
	smart := func(row models.DiskTemp) *models.Temperature {
		return &models.Temperature{Available: true, HasSMART: true, SMART: []models.DiskTemp{row}}
	}
	for _, tc := range []struct {
		name          string
		first, second *models.Temperature
		want          int
	}{
		{"NVMe list", nvme(45), nvme(70), 70},
		{"NVMe list has no reading", nvme(45), &models.Temperature{Available: true}, 45},
		{"SMART serial", smart(models.DiskTemp{Device: "/dev/other", Serial: "SER123456", Temperature: 45}), smart(models.DiskTemp{Device: "/dev/other", Serial: "SER123456", Temperature: 70}), 70},
		{"SMART path", smart(models.DiskTemp{Device: "/dev/nvme0n1", Temperature: 45}), smart(models.DiskTemp{Device: "/dev/nvme0n1", Temperature: 70}), 70},
		{"SMART standby", smart(models.DiskTemp{Device: "/dev/nvme0n1", Temperature: 45}), smart(models.DiskTemp{Device: "/dev/nvme0n1", Temperature: 70, StandbySkipped: true}), 45},
		{"identified SMART reading is not replaced by the ordered guess", smart(models.DiskTemp{Device: "/dev/nvme0n1", Temperature: 45}), nvme(70), 45},
	} {
		t.Run(tc.name, func(t *testing.T) {
			now := time.Now()
			node := models.Node{ID: "pve-node1", Name: "node1", Instance: "pve", Status: "online", LastSeen: now, Temperature: tc.first}
			disk := models.PhysicalDisk{
				ID:       unifiedresources.ProxmoxPhysicalDiskSourceID("pve", "node1", "/dev/nvme0n1", "SER123456", ""),
				Instance: "pve", Node: "node1", DevPath: "/dev/nvme0n1", Serial: "SER123456", Type: "nvme",
				Model: "NVMe fixture", Size: 1024, Wearout: -1, LastChecked: now, ExpectedUpdateInterval: 5 * time.Minute,
			}
			state := models.NewState()
			state.UpdateNodesForInstance("pve", []models.Node{node})
			state.UpdatePhysicalDisks("pve", mergeNVMeTempsIntoDisks([]models.PhysicalDisk{disk}, []models.Node{node}))
			adapter := unifiedresources.NewMonitorAdapter(unifiedresources.NewRegistry(nil))
			adapter.PopulateFromSnapshot(state.GetSnapshot())

			node.Temperature = tc.second
			state.UpdateNodesForInstance("pve", []models.Node{node})
			adapter.PopulateFromSnapshot(state.GetSnapshot())
			m := &Monitor{state: state, resourceStore: adapter, lastPhysicalDiskPoll: map[string]time.Time{"pve": now}}
			m.maybePollPhysicalDisksAsync(context.Background(), "pve", &config.PVEInstance{}, nil, nil, nil, nil)

			disks := state.GetSnapshot().PhysicalDisks
			if len(disks) != 1 || disks[0].Temperature != tc.want {
				t.Fatalf("disks after a skipped poll = %+v, want one at %d", disks, tc.want)
			}
		})
	}
}
