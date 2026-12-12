package monitoring

import (
	"encoding/json"
	"testing"
	"time"

	"github.com/rcourtman/pulse-go-rewrite/internal/models"
	"github.com/rcourtman/pulse-go-rewrite/internal/unifiedresources"
	agentshost "github.com/rcourtman/pulse-go-rewrite/pkg/agents/host"
	"github.com/rcourtman/pulse-go-rewrite/pkg/proxmox"
)

func TestGuestHostMemory(t *testing.T) {
	now := time.Now().UTC()
	var res proxmox.ClusterResource
	if err := json.Unmarshal([]byte(`{"type":"qemu","status":"running","vmid":262,"mem":680,"maxmem":11000,"memhost":11100}`), &res); err != nil {
		t.Fatal(err)
	}
	res.ObservedAt = now.Add(-10 * time.Second)
	if got := guestHostMemory(res, nil, now); got.UsedBytes != 11100 || !got.ObservedAt.Equal(res.ObservedAt) {
		t.Fatalf("VM listing: %+v", got)
	}
	var status proxmox.VMStatus
	if err := json.Unmarshal([]byte(`{"status":"running","memhost":11150}`), &status); err != nil {
		t.Fatal(err)
	}
	status.ObservedAt = now
	got := guestHostMemory(res, &status, now)
	vm := models.VM{ID: "site-pve-262", VMID: 262, Name: "test", Node: "pve", Instance: "site", Status: "running", Memory: models.Memory{Total: 11000, Used: 680}, HostMemory: got, LastSeen: now}
	registry := unifiedresources.NewRegistry(nil)
	registry.IngestSnapshot(models.StateSnapshot{VMs: []models.VM{vm}})
	rows := registry.ListByType(unifiedresources.ResourceTypeVM)
	if len(rows) != 1 || rows[0].Proxmox == nil || rows[0].Proxmox.HostMemory.UsedBytes != 11150 || rows[0].Proxmox.Memory.Used != 680 {
		t.Fatalf("VM host and guest metrics must stay separate: %+v", rows)
	}
	res.MemHost = 0
	if guestHostMemory(res, nil, now).UsedBytes != 0 {
		t.Fatal("guest usage or configured allocation substituted for memhost")
	}
	res.Type = "lxc"
	if guestHostMemory(res, nil, now).UsedBytes != 680 || guestHostMemory(res, nil, now.Add(time.Hour)).UsedBytes != 0 {
		t.Fatal("expected only current LXC usage")
	}
	res.Status = "stopped"
	if guestHostMemory(res, nil, now).UsedBytes != 0 {
		t.Fatal("stopped guest retained its old charge")
	}
}

func TestAgentLXCMemoryProjection(t *testing.T) {
	now := time.Now().UTC()
	state := models.NewState()
	node := models.Node{ID: "node", Name: "pve", Instance: "site", LinkedAgentID: "reporter"}
	state.UpdateNodes([]models.Node{node})
	m := &Monitor{state: state}
	ct := models.Container{ID: "site-pve-130", VMID: 130, Name: "studio", Node: "pve", Instance: "site", Status: "running", Uptime: 3600, Memory: models.Memory{Total: 8192, Used: 5900}, LastSeen: now}
	sample := &agentshost.LXCMemory{CurrentBytes: 7800, FileCacheBytes: 100, LimitBytes: 8192, SwapBytes: 1023, SwapLimitBytes: 1024, OOMKills: 3, ObservedAt: now.Add(-time.Second)}
	apply := func(reading *agentshost.LXCMemory) {
		m.applyAgentLXCFilesystems("node", "reporter", &agentshost.ProxmoxLXCInventory{
			Status: "complete", Containers: []agentshost.ProxmoxLXCContainer{{VMID: 130, Name: "studio", Memory: reading,
				Disks: []agentshost.Disk{{Type: "rootfs", Device: "local:disk", Mountpoint: "/", TotalBytes: 4096}}}},
		}, now, 30)
	}
	apply(sample)
	got := ct
	m.enrichContainerWithAgentLXCFilesystems("site", "pve", &got, now)
	registry := unifiedresources.NewRegistry(nil)
	registry.IngestSnapshot(models.StateSnapshot{Nodes: []models.Node{node}, Containers: []models.Container{got}})
	rows := registry.ListByType(unifiedresources.ResourceTypeSystemContainer)
	if len(rows) != 1 || rows[0].Proxmox == nil || rows[0].Proxmox.LXCMemory.UsedBytes != 7700 || rows[0].Proxmox.LXCMemory.OOMKills != 3 || rows[0].Proxmox.Memory.Used != 5900 {
		t.Fatalf("expected separate cgroup and guest readings: %+v", rows)
	}
	expiry := sample.ObservedAt.Add(hostAgentHealthWindow(30))
	if !got.LXCMemory.ExpiresAt.Equal(expiry) {
		t.Fatal("memory lease was extended")
	}
	for _, change := range []func(*models.Container){
		func(g *models.Container) { g.Name = "other" }, func(g *models.Container) { g.Status = "stopped" },
		func(g *models.Container) { g.Memory.Total = 16384 }, func(g *models.Container) { g.Uptime = 1 },
		func(g *models.Container) { g.Instance = "other" },
	} {
		guest := ct
		change(&guest)
		m.enrichContainerWithAgentLXCFilesystems(guest.Instance, guest.Node, &guest, now.Add(time.Second))
		if !guest.LXCMemory.ExpiresAt.IsZero() {
			t.Errorf("unexpected reading for %+v", guest)
		}
	}
	for _, invalid := range []*agentshost.LXCMemory{nil, {ObservedAt: now, LimitBytes: 1, CurrentBytes: 2}, {ObservedAt: now.Add(-time.Hour), LimitBytes: 123}} {
		apply(invalid)
		guest := ct
		m.enrichContainerWithAgentLXCFilesystems("site", "pve", &guest, now)
		wire, err := json.Marshal(guest)
		var fields map[string]json.RawMessage
		if err != nil || json.Unmarshal(wire, &fields) != nil || fields["lxcMemory"] != nil || len(guest.Disks) != 1 {
			t.Fatalf("invalid reading displaced disk or survived: %s", wire)
		}
	}
}
