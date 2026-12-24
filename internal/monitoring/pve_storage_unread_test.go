package monitoring

import (
	"testing"
	"time"

	"github.com/rcourtman/pulse-go-rewrite/internal/config"
	"github.com/rcourtman/pulse-go-rewrite/internal/models"
	"github.com/rcourtman/pulse-go-rewrite/pkg/proxmox"
)

func pveStorageByID(m *Monitor) map[string]models.Storage {
	rows := map[string]models.Storage{}
	for _, row := range m.state.GetSnapshot().Storage {
		rows[row.ID] = row
	}
	return rows
}

// The connection name usually differs from the cluster name, and storage rows
// are filed under the cluster name.
func newPVEStorageClusterMonitor() *Monitor {
	return &Monitor{
		state:          models.NewState(),
		metricsHistory: NewMetricsHistory(16, time.Hour),
		config: &config.Config{PVEInstances: []config.PVEInstance{
			{Name: "conn", IsCluster: true, ClusterName: "homelab"},
		}},
	}
}

func pveStorageClusterClient() *fakeStorageClient {
	local := proxmox.Storage{Storage: "local", Type: "dir", Total: 100, Used: 40, Available: 60, Enabled: 1, Active: 1}
	nas := proxmox.Storage{Storage: "nas", Type: "nfs", Shared: 1, Total: 1000, Used: 700, Available: 300, Enabled: 1, Active: 1}
	return &fakeStorageClient{
		// PVE's /storage is configuration only: no capacity, enabled or active.
		allStorage: []proxmox.Storage{{Storage: "local", Type: "dir"}, {Storage: "nas", Type: "nfs"}},
		storageByNode: map[string][]proxmox.Storage{
			"n1": {local, nas},
			"n2": {local, nas},
		},
	}
}

// PVE reports zero capacity for a storage it could not activate.
func TestPVEInactiveStorageDoesNotRecordZeroUsage(t *testing.T) {
	t.Setenv("PULSE_DISABLE_ZFS_MONITORING", "true")
	m, client := newPVEStorageClusterMonitor(), pveStorageClusterClient()
	nodes := []proxmox.Node{{Node: "n1", Status: "online"}}
	m.pollStorageWithNodes(t.Context(), "conn", client, nodes)
	client.storageByNode["n1"][1] = proxmox.Storage{Storage: "nas", Type: "nfs", Shared: 1, Enabled: 1}
	m.pollStorageWithNodes(t.Context(), "conn", client, nodes)

	if row := pveStorageByID(m)["homelab-cluster-nas"]; row.Status != "inactive" {
		t.Fatalf("control: storage status = %q, want inactive", row.Status)
	}
	used := m.metricsHistory.GetAllStorageMetrics("homelab-cluster-nas", time.Hour)["used"]
	if len(used) != 1 || used[0].Value != 700 {
		t.Fatalf("inactive storage recorded unread usage: %+v", used)
	}
}
