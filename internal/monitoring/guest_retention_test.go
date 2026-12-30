package monitoring

import (
	"cmp"
	"context"
	"slices"
	"testing"
	"time"

	"github.com/rcourtman/pulse-go-rewrite/internal/config"
	"github.com/rcourtman/pulse-go-rewrite/internal/models"
	"github.com/rcourtman/pulse-go-rewrite/pkg/proxmox"
)

type guestRetentionClient struct {
	*partialNodeGuestClient
	rows                 []proxmox.ClusterResource
	fallback             bool
	allowEmptyContainers bool
}

func (c *guestRetentionClient) GetClusterResources(ctx context.Context, kind string) ([]proxmox.ClusterResource, error) {
	if c.fallback {
		return c.partialNodeGuestClient.GetClusterResources(ctx, kind)
	}
	return c.rows, nil
}

func (c *guestRetentionClient) GetContainers(ctx context.Context, node string) ([]proxmox.Container, error) {
	if c.allowEmptyContainers {
		return nil, nil
	}
	return c.partialNodeGuestClient.GetContainers(ctx, node)
}

func sortedGuestSnapshot(m *Monitor) models.StateSnapshot {
	s := m.GetState()
	slices.SortFunc(s.VMs, func(a, b models.VM) int { return cmp.Compare(a.ID, b.ID) })
	slices.SortFunc(s.Containers, func(a, b models.Container) int { return cmp.Compare(a.ID, b.ID) })
	return s
}

func newGuestRetentionPoll(t *testing.T) (*Monitor, *guestRetentionClient, func([]proxmox.Node, map[string]string)) {
	t.Helper()
	// Stopped guests can persist power alerts. Keep them local to this poll fixture.
	t.Setenv("PULSE_DATA_DIR", t.TempDir())
	m := newTestPVEMonitor("lab")
	t.Cleanup(m.alertManager.Stop)
	t.Cleanup(m.notificationMgr.Stop)
	c := &guestRetentionClient{partialNodeGuestClient: &partialNodeGuestClient{
		stubPVEClient: &stubPVEClient{}, failedNodes: map[string]bool{},
		vmsByNode: map[string][]proxmox.VM{}, containersByNode: map[string][]proxmox.Container{},
	}}
	m.replacePVEClient("lab", c)
	cfg := &config.PVEInstance{MonitorVMs: true, MonitorContainers: true}
	return m, c, func(nodes []proxmox.Node, effective map[string]string) {
		t.Helper()
		if err := m.pollGuestsWithFallback(context.Background(), "lab", cfg, c, nodes, effective); err != nil {
			t.Fatal(err)
		}
	}
}

func TestGuestRetentionLastGuestMovesAndEmptyCluster(t *testing.T) {
	m, c, poll := newGuestRetentionPoll(t)
	nodes := []proxmox.Node{{Node: "a", Status: "online"}, {Node: "b", Status: "online"}}
	online := map[string]string{"a": "online", "b": "online"}
	c.rows = []proxmox.ClusterResource{
		{Node: "a", Type: "qemu", VMID: 811, UID: "vm", Status: "stopped"},
		{Node: "a", Type: "lxc", VMID: 812, UID: "ct", Status: "stopped"},
	}
	poll(nodes, online)
	c.rows[1].Node = "b"
	poll(nodes, online)
	assertGuestIDs(t, m.GetState().Containers, []string{"lab:b:812"})
	c.rows[0].Node = "b"
	poll(nodes, online)
	if !reconcileGuestInventory {
		// The shipped build still uses the original node-only grace rule.
		assertGuestIDs(t, sortedGuestSnapshot(m).VMs, []string{"lab:a:811", "lab:b:811"})
		return
	}
	assertGuestIDs(t, m.GetState().VMs, []string{"lab:b:811"})
	c.rows[0].Node = "a"
	poll(nodes, online)
	c.rows[1].Node = "a"
	poll(nodes, online)
	assertGuestIDs(t, m.GetState().VMs, []string{"lab:a:811"})
	assertGuestIDs(t, m.GetState().Containers, []string{"lab:a:812"})
	c.rows = nil
	poll(nodes, online)
	assertGuestIDs(t, m.GetState().VMs, nil)
	assertGuestIDs(t, m.GetState().Containers, nil)
}

func TestGuestRetentionFallbackSeparatesKinds(t *testing.T) {
	if !reconcileGuestInventory {
		t.Skip("development inventory reconciliation")
	}
	m, c, poll := newGuestRetentionPoll(t)
	nodes := []proxmox.Node{{Node: "a", Status: "online"}}
	online := map[string]string{"a": "online"}
	c.rows = []proxmox.ClusterResource{
		{Node: "a", Type: "qemu", VMID: 701, Status: "stopped"},
		{Node: "a", Type: "lxc", VMID: 702, Status: "stopped"},
	}
	poll(nodes, online)
	c.fallback = true
	c.failedNodes["a"] = true
	c.allowEmptyContainers = true
	poll(nodes, online)
	assertGuestIDs(t, m.GetState().VMs, []string{"lab:a:701"})
	assertGuestIDs(t, m.GetState().Containers, nil)
	c.failedNodes["a"] = false
	poll(nodes, online)
	assertGuestIDs(t, m.GetState().VMs, nil)
}

func TestGuestRetentionUnpolledKindCannotDisplaceCurrentGuest(t *testing.T) {
	if !reconcileGuestInventory {
		t.Skip("development inventory reconciliation")
	}
	m, c, _ := newGuestRetentionPoll(t)
	c.fallback = true
	m.state.UpdateGuestsForInstance("lab", nil, []models.Container{
		{ID: "lab:a:101", Node: "a", Instance: "lab", VMID: 101},
		{ID: "lab:a:102", Node: "a", Instance: "lab", VMID: 102},
	})
	c.vmsByNode["a"] = []proxmox.VM{{VMID: 101, Status: "stopped"}}
	cfg := &config.PVEInstance{MonitorVMs: true}
	if err := m.pollGuestsWithFallback(context.Background(), "lab", cfg, c, []proxmox.Node{{Node: "a", Status: "online"}}, map[string]string{"a": "online"}); err != nil {
		t.Fatal(err)
	}
	assertGuestIDs(t, m.GetState().VMs, []string{"lab:a:101"})
	assertGuestIDs(t, m.GetState().Containers, []string{"lab:a:102"})
}

func TestGuestRetentionUnavailableSource(t *testing.T) {
	if !reconcileGuestInventory {
		t.Skip("development inventory reconciliation")
	}
	for _, path := range []string{"cluster", "fallback"} {
		t.Run(path, func(t *testing.T) {
			m, c, poll := newGuestRetentionPoll(t)
			c.fallback = path == "fallback"
			last := time.Unix(1710000000, 0)
			m.state.UpdateGuestsForInstance("lab", []models.VM{
				{ID: "lab:a:101", Node: "a", Instance: "lab", VMID: 101, GuestUID: "stays", LastSeen: last, Status: "running"},
				{ID: "lab:a:102", Node: "a", Instance: "lab", VMID: 102, GuestUID: "renumbered"},
				{ID: "lab:a:103", Node: "a", Instance: "lab", VMID: 103, GuestUID: "old"},
				{ID: "lab:a:104", Node: "a", Instance: "lab", VMID: 104},
			}, []models.Container{
				{ID: "lab:a:105", Node: "a", Instance: "lab", VMID: 105},
				{ID: "lab:a:106", Node: "a", Instance: "lab", VMID: 106, GuestUID: "original"},
			})
			poll(nil, nil)
			if len(m.GetState().VMs) != 4 || len(m.GetState().Containers) != 2 {
				t.Fatal("lost inventory without any node observations")
			}
			nodes := []proxmox.Node{{Node: "a", Status: "offline"}, {Node: "b", Status: "online"}}
			effective := map[string]string{"a": "online", "b": "online"}
			c.failedNodes["a"] = true
			c.rows = []proxmox.ClusterResource{
				{Node: "b", Type: "qemu", VMID: 202, UID: "RENUMBERED", Status: "stopped"},
				{Node: "b", Type: "lxc", VMID: 103, Status: "stopped"},
				{Node: "b", Type: "qemu", VMID: 104, Template: 1},
				{Node: "b", Type: "lxc", VMID: 105, Template: 1},
				{Node: "b", Type: "lxc", VMID: 106, UID: "new", Status: "stopped"},
			}
			c.vmsByNode["b"] = []proxmox.VM{{VMID: 202, UID: "RENUMBERED", Status: "stopped"}, {VMID: 104, Template: 1}}
			c.containersByNode["b"] = []proxmox.Container{{VMID: 103, Status: "stopped"}, {VMID: 105, Template: 1}, {VMID: 106, UID: "new", Status: "stopped"}}
			for range 2 {
				poll(nodes, effective)
				snap := sortedGuestSnapshot(m)
				assertGuestIDs(t, snap.VMs, []string{"lab:a:101", "lab:b:202"})
				assertGuestIDs(t, snap.Containers, []string{"lab:b:103", "lab:b:106"})
				if kept := snap.VMs[0]; kept.GuestUID != "stays" || kept.Status != "running" || !kept.LastSeen.Equal(last) {
					t.Fatal("grace changed the last observation")
				}
				if snap.Containers[1].GuestUID != "new" {
					t.Fatal("lost replacement identity")
				}
			}
			effective["a"] = "offline"
			poll(nodes, effective)
			assertGuestIDs(t, m.GetState().VMs, []string{"lab:b:202"})
		})
	}
}

func TestClusterPollHonoursEachGuestSwitch(t *testing.T) {
	nodes := []proxmox.Node{{Node: "a", Status: "online"}}
	online := map[string]string{"a": "online"}
	for name, cfg := range map[string]*config.PVEInstance{
		"VMs only":        {MonitorVMs: true},
		"containers only": {MonitorContainers: true},
	} {
		t.Run(name, func(t *testing.T) {
			m, c, poll := newGuestRetentionPoll(t)
			c.rows = []proxmox.ClusterResource{
				{Node: "a", Type: "qemu", VMID: 701, Status: "stopped"},
				{Node: "a", Type: "lxc", VMID: 702, Status: "stopped"},
			}
			poll(nodes, online)
			if err := m.pollGuestsWithFallback(context.Background(), "lab", cfg, c, nodes, online); err != nil {
				t.Fatal(err)
			}
			var vms, containers []string
			if cfg.MonitorVMs {
				vms = []string{"lab:a:701"}
			} else {
				containers = []string{"lab:a:702"}
			}
			assertGuestIDs(t, m.GetState().VMs, vms)
			assertGuestIDs(t, m.GetState().Containers, containers)
		})
	}
}
