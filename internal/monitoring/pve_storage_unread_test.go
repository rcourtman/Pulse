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

func TestPVEClusterOfflineNodeKeepsItsLastStorageReading(t *testing.T) {
	t.Setenv("PULSE_DISABLE_ZFS_MONITORING", "true")
	m, client := newPVEStorageClusterMonitor(), pveStorageClusterClient()
	online := []proxmox.Node{{Node: "n1", Status: "online"}, {Node: "n2", Status: "online"}}
	m.pollStorageWithNodes(t.Context(), "conn", client, online)
	before := pveStorageByID(m)["conn-n2-local"]
	if before.Used != 40 {
		t.Fatalf("control poll did not publish the storage: %+v", before)
	}

	m.pollStorageWithNodes(t.Context(), "conn", client,
		[]proxmox.Node{{Node: "n1", Status: "online"}, {Node: "n2", Status: "offline"}})
	kept, ok := pveStorageByID(m)["conn-n2-local"]
	if !ok || kept.Used != 40 || !kept.LastSeen.Equal(before.LastSeen) {
		t.Fatalf("offline node lost its last storage reading: present=%t %+v", ok, kept)
	}
	if points := m.metricsHistory.GetAllStorageMetrics("conn-n2-local", time.Hour)["used"]; len(points) != 1 {
		t.Fatalf("a retained reading was recorded as new history: %+v", points)
	}

	// A node that left the cluster takes its local storage with it.
	m.pollStorageWithNodes(t.Context(), "conn", client, []proxmox.Node{{Node: "n1", Status: "online"}})
	if row, ok := pveStorageByID(m)["conn-n2-local"]; ok {
		t.Fatalf("storage of a removed node was kept: %+v", row)
	}
}

// The datacenter configuration still answers while a node does not, so it
// decides which of that node's last readings are kept.
func TestPVEUnreadNodeKeepsOnlyStorageStillConfiguredForIt(t *testing.T) {
	t.Setenv("PULSE_DISABLE_ZFS_MONITORING", "true")
	const id = "conn-n2-tank"
	local, nas := proxmox.Storage{Storage: "local", Type: "dir"}, proxmox.Storage{Storage: "nas", Type: "nfs"}
	tank := func(nodes string) proxmox.Storage {
		return proxmox.Storage{Storage: "tank", Type: "zfspool", Nodes: nodes}
	}
	configs := map[string]struct {
		config []proxmox.Storage
		keep   bool
	}{
		"unchanged":             {[]proxmox.Storage{local, nas, tank("n1,n2")}, true},
		"unrestricted":          {[]proxmox.Storage{local, nas, tank("")}, true},
		"removed":               {[]proxmox.Storage{local, nas}, false},
		"moved to another node": {[]proxmox.Storage{local, nas, tank("n1")}, false},
		// PVE hides what the account may not see; it is never truly empty.
		"configuration hidden": {nil, true},
	}
	unread := map[string]func(*fakeStorageClient) string{
		"offline":      func(*fakeStorageClient) string { return "offline" },
		"failed":       func(c *fakeStorageClient) string { delete(c.storageByNode, "n2"); return "online" },
		"empty answer": func(c *fakeStorageClient) string { c.storageByNode["n2"] = nil; return "online" },
	}
	for reason, stop := range unread {
		for change, tc := range configs {
			t.Run(reason+"/"+change, func(t *testing.T) {
				m, client := newPVEStorageClusterMonitor(), pveStorageClusterClient()
				client.allStorage = append(client.allStorage, tank("n1,n2"))
				client.storageByNode["n2"] = append(client.storageByNode["n2"],
					proxmox.Storage{Storage: "tank", Type: "zfspool", Total: 500, Used: 200, Available: 300, Enabled: 1, Active: 1})
				m.pollStorageWithNodes(t.Context(), "conn", client,
					[]proxmox.Node{{Node: "n1", Status: "online"}, {Node: "n2", Status: "online"}})
				if row := pveStorageByID(m)[id]; row.Used != 200 {
					t.Fatalf("control poll did not publish the storage: %+v", row)
				}

				client.allStorage = tc.config
				status := stop(client)
				m.pollStorageWithNodes(t.Context(), "conn", client,
					[]proxmox.Node{{Node: "n1", Status: "online"}, {Node: "n2", Status: status}})
				rows := pveStorageByID(m)
				if row, ok := rows[id]; ok != tc.keep || (ok && row.Used != 200) {
					t.Errorf("tank present=%t, want %t: %+v", ok, tc.keep, row)
				}
				if rows["conn-n2-local"].Used != 40 {
					t.Errorf("the node's other storage lost its last reading: %+v", rows["conn-n2-local"])
				}
			})
		}
	}
}

func TestPVESharedStorageIsNotReportedAvailableWhenNoNodeWasRead(t *testing.T) {
	t.Setenv("PULSE_DISABLE_ZFS_MONITORING", "true")
	m, client := newPVEStorageClusterMonitor(), pveStorageClusterClient()
	nodes := []proxmox.Node{{Node: "n1", Status: "online"}, {Node: "n2", Status: "online"}}
	readable := client.storageByNode
	const id = "homelab-cluster-nas"

	// First poll after a restart with every node's storage query failing.
	client.storageByNode = nil
	m.pollStorageWithNodes(t.Context(), "conn", client, nodes)
	if row := pveStorageByID(m)[id]; row.Status != "unknown" || row.Active {
		t.Fatalf("unread shared storage was reported as %q active=%t", row.Status, row.Active)
	}

	client.storageByNode = readable
	m.pollStorageWithNodes(t.Context(), "conn", client, nodes)
	before := pveStorageByID(m)[id]
	if before.Used != 700 || before.Status != "available" {
		t.Fatalf("control poll did not publish the shared storage: %+v", before)
	}

	client.storageByNode = nil
	m.pollStorageWithNodes(t.Context(), "conn", client, nodes)
	after := pveStorageByID(m)[id]
	if after.Used != 700 || after.Total != 1000 || !after.LastSeen.Equal(before.LastSeen) {
		t.Fatalf("shared storage reading was replaced without a read: %+v", after)
	}

	// Removing it from the datacenter configuration still removes it.
	client.allStorage = client.allStorage[:1]
	m.pollStorageWithNodes(t.Context(), "conn", client, nodes)
	if row, ok := pveStorageByID(m)[id]; ok {
		t.Fatalf("removed shared storage was kept: %+v", row)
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
