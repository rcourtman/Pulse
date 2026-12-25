package monitoring

import (
	"slices"
	"testing"
	"time"

	"github.com/rcourtman/pulse-go-rewrite/internal/config"
	"github.com/rcourtman/pulse-go-rewrite/internal/models"
	"github.com/rcourtman/pulse-go-rewrite/internal/unifiedresources"
	"github.com/rcourtman/pulse-go-rewrite/pkg/proxmox"
)

func hasPoweredOffAlert(m *Monitor, guestID string) bool {
	for _, alert := range m.alertManager.GetActiveAlerts() {
		if alert.ResourceID == guestID && alert.Type == "powered-off" {
			return true
		}
	}
	return false
}

// About five minutes after a node goes down Proxmox drops its guests'
// statistics and lists them with only their number, node and kind.
func TestGuestsOnALongDeadNodeKeepWhatIsKnown(t *testing.T) {
	m, c, poll := newGuestRetentionPoll(t)
	store := config.NewGuestMetadataStore(t.TempDir(), nil)
	m.guestMetadataStore = store
	up := []proxmox.Node{{Node: "a", Status: "online"}, {Node: "b", Status: "online"}}
	down := []proxmox.Node{{Node: "a", Status: "offline"}, {Node: "b", Status: "online"}}
	online := map[string]string{"a": "online", "b": "online"}
	offline := map[string]string{"a": "offline", "b": "online"}
	const gib = uint64(1 << 30)
	live := []proxmox.ClusterResource{
		{Node: "a", Type: "qemu", VMID: 100, Name: "web", Status: "running", CPU: 0.4, MaxCPU: 4, Mem: 2 * gib, MaxMem: 8 * gib, MaxDisk: 32 * gib, Uptime: 900, Tags: "prod;blue"},
		{Node: "a", Type: "lxc", VMID: 101, Name: "dns", Status: "running", CPU: 0.1, MaxCPU: 2, Mem: gib, MaxMem: 2 * gib, Disk: gib, MaxDisk: 8 * gib, Uptime: 900, Tags: "infra"},
		{Node: "a", Type: "qemu", VMID: 102, Name: "db", Status: "stopped", MaxCPU: 2, MaxMem: 4 * gib, MaxDisk: 16 * gib},
		{Node: "a", Type: "qemu", VMID: 103, Name: "golden", Status: "stopped", Template: 1},
		{Node: "b", Type: "qemu", VMID: 200, Name: "other", Status: "running", MaxCPU: 1, MaxMem: gib, Uptime: 5},
	}
	bare := func(rows ...proxmox.ClusterResource) []proxmox.ClusterResource {
		out := slices.Clone(rows)
		for i, r := range out {
			if r.Node == "a" {
				out[i] = proxmox.ClusterResource{Node: r.Node, Type: r.Type, VMID: r.VMID, Status: "unknown", IOCounters: proxmox.IOCounterPresence{Explicit: true}}
			}
		}
		return out
	}

	c.rows = live
	for range 4 {
		poll(up, online)
	}
	if !hasPoweredOffAlert(m, "lab:a:102") {
		t.Fatal("setup: no powered-off alert for the stopped VM")
	}
	before := sortedGuestSnapshot(m)
	seenVM, seenCT := before.VMs[0].LastSeen, before.Containers[0].LastSeen
	time.Sleep(5 * time.Millisecond)

	c.rows = bare(live...)
	for range 3 {
		poll(down, offline)
	}
	snap := sortedGuestSnapshot(m)
	assertGuestIDs(t, snap.VMs, []string{"lab:a:100", "lab:a:102", "lab:b:200"})
	assertGuestIDs(t, snap.Containers, []string{"lab:a:101"})
	vm, ct := snap.VMs[0], snap.Containers[0]
	if vm.Name != "web" || !slices.Equal(vm.Tags, []string{"prod", "blue"}) || vm.CPUs != 4 || vm.Memory.Total != int64(8*gib) || vm.Disk.Total != int64(32*gib) {
		t.Errorf("VM lost its last known identity: %+v", vm)
	}
	if ct.Name != "dns" || !slices.Equal(ct.Tags, []string{"infra"}) || ct.CPUs != 2 || ct.Memory.Total != int64(2*gib) || ct.Disk.Total != int64(8*gib) {
		t.Errorf("container lost its last known identity: %+v", ct)
	}
	if vm.Status != "unknown" || ct.Status != "unknown" {
		t.Errorf("status = %q and %q, want unknown", vm.Status, ct.Status)
	}
	if !vm.LastSeen.Equal(seenVM) || !ct.LastSeen.Equal(seenCT) {
		t.Errorf("last seen moved without a reading: %v -> %v, %v -> %v", seenVM, vm.LastSeen, seenCT, ct.LastSeen)
	}
	registry := unifiedresources.NewRegistry(nil)
	registry.IngestSnapshot(models.StateSnapshot{VMs: snap.VMs[:1], Containers: snap.Containers})
	for _, r := range registry.List() {
		if r.Status != unifiedresources.StatusUnknown {
			t.Errorf("%s: resource status = %q, want unknown", r.Name, r.Status)
		}
		if x := r.Metrics; x != nil && (x.CPU != nil || x.Memory != nil || x.Disk != nil || x.NetIn != nil || x.DiskRead != nil) {
			t.Errorf("%s: presents readings nobody took: %+v", r.Name, *x)
		}
	}
	if !hasPoweredOffAlert(m, "lab:a:102") {
		t.Error("losing sight of a stopped VM cleared its powered-off alert")
	}
	if hasPoweredOffAlert(m, "lab:a:100") || hasPoweredOffAlert(m, "lab:a:101") {
		t.Error("raised a powered-off alert for a guest nobody could read")
	}

	// A deletion still shows while the node is down.
	c.rows = slices.Delete(slices.Clone(c.rows), 1, 2)
	poll(down, offline)
	assertGuestIDs(t, m.GetState().Containers, nil)

	// The node returns: a rename, new sizes and a start all take effect.
	c.rows = slices.Clone(live)
	c.rows[0].Name, c.rows[0].Tags, c.rows[0].MaxCPU = "web2", "", 8
	c.rows[2].Status, c.rows[2].Uptime = "running", 60
	poll(up, online)
	snap = sortedGuestSnapshot(m)
	assertGuestIDs(t, snap.VMs, []string{"lab:a:100", "lab:a:102", "lab:b:200"})
	if back := snap.VMs[0]; back.Name != "web2" || len(back.Tags) != 0 || back.CPUs != 8 || back.Status != "running" || back.CPU != 0.4 || !back.LastSeen.After(seenVM) {
		t.Errorf("returned VM = %+v", back)
	}
	if hasPoweredOffAlert(m, "lab:a:102") {
		t.Error("powered-off alert outlived the VM starting")
	}
}

// Pulse may start while the node is already down. The saved name is all it has.
func TestUnreadGuestUsesTheSavedNameAfterARestart(t *testing.T) {
	m, c, poll := newGuestRetentionPoll(t)
	store := config.NewGuestMetadataStore(t.TempDir(), nil)
	m.guestMetadataStore = store
	if err := store.RememberIdentity("lab:a:100", "web", "qemu"); err != nil {
		t.Fatal(err)
	}
	c.rows = []proxmox.ClusterResource{{Node: "a", Type: "qemu", VMID: 100, Status: "unknown", Tags: "prod"}}
	poll([]proxmox.Node{{Node: "a", Status: "offline"}}, map[string]string{"a": "offline"})
	vms := m.GetState().VMs
	if len(vms) != 1 || vms[0].Name != "web" || !slices.Equal(vms[0].Tags, []string{"prod"}) || !vms[0].LastSeen.IsZero() {
		t.Fatalf("got %+v", vms)
	}
}

// A number can be used again. A new guest must not take the old one's name.
func TestUnreadGuestIgnoresASavedNameThatIsNotItsOwn(t *testing.T) {
	for name, tc := range map[string]struct{ nodeStatus, savedType string }{
		"new guest on a node that is up": {"online", "qemu"},
		"other kind of guest":            {"offline", "lxc"},
	} {
		t.Run(name, func(t *testing.T) {
			m, c, poll := newGuestRetentionPoll(t)
			m.guestMetadataStore = config.NewGuestMetadataStore(t.TempDir(), nil)
			if err := m.guestMetadataStore.RememberIdentity("lab:a:100", "old", tc.savedType); err != nil {
				t.Fatal(err)
			}
			c.rows = []proxmox.ClusterResource{{Node: "a", Type: "qemu", VMID: 100, Status: "unknown"}}
			poll([]proxmox.Node{{Node: "a", Status: tc.nodeStatus}}, map[string]string{"a": tc.nodeStatus})
			if vms := m.GetState().VMs; len(vms) != 1 || vms[0].Name != "" {
				t.Fatalf("got %+v", vms)
			}
		})
	}
}
