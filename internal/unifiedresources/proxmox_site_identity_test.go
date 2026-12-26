package unifiedresources

import (
	"cmp"
	"testing"
	"time"

	"github.com/rcourtman/pulse-go-rewrite/internal/models"
)

func siteNode(site, name string, now time.Time) models.Node {
	id := site + "-" + name
	return models.Node{
		ID: id, NodeIdentity: id, Instance: site, Name: name,
		Host:   "https://" + name + "." + site + ".example:8006",
		Status: "online", LastSeen: now,
	}
}

func siteVM(node models.Node, uid string) models.VM {
	return models.VM{
		ID: node.Instance + ":" + node.Name + ":100", Instance: node.Instance, Node: node.Name,
		VMID: 100, Name: "database", GuestUID: uid, Status: "running", LastSeen: node.LastSeen,
	}
}

func checkSiteVM(t *testing.T, adapter *MonitorAdapter, vm models.VM, wantID string, node models.Node) string {
	t.Helper()
	parent, parentID, ok := adapter.GetByReference("node:" + node.ID)
	if !ok || parent == nil || parentID == "" || parent.Proxmox == nil || parent.Proxmox.SourceID != node.ID || parent.Proxmox.Instance != node.Instance {
		t.Fatalf("%s: node reference resolved to %q, want node %s on %s", vm.ID, parentID, node.ID, node.Instance)
	}
	if got := parent.Proxmox.LinkedAgentID; got != node.LinkedAgentID {
		t.Errorf("%s: parent agent = %q, want %q", vm.ID, got, node.LinkedAgentID)
	}
	loc := ResolveResourceContext(adapter, vm.ID).Location
	if !loc.Found || loc.NodeResourceID != parentID || loc.AgentID != node.LinkedAgentID {
		t.Errorf("%s: location resolved to node %q, agent %q, want %q, %q", vm.ID, loc.NodeResourceID, loc.AgentID, parentID, node.LinkedAgentID)
	}
	guest, id, ok := adapter.GetByReference(vm.ID)
	if !ok || guest == nil || id == "" || id != wantID || guest.ID != wantID || guest.Type != ResourceTypeVM {
		t.Fatalf("%s: resolved to %q, want VM %q", vm.ID, id, wantID)
	}
	p := guest.Proxmox
	if p == nil || p.Instance != vm.Instance || p.VMID != vm.VMID || p.GuestUID != vm.GuestUID || p.NodeName != node.Name {
		t.Fatalf("%s: want guest %q on %s, got %+v", vm.ID, vm.GuestUID, node.ID, p)
	}
	if guest.ParentID == nil {
		t.Fatalf("%s: missing parent, want %q", vm.ID, parentID)
	}
	if *guest.ParentID != parentID || p.NodeIdentity != node.NodeIdentity || p.LinkedAgentID != node.LinkedAgentID {
		t.Fatalf("%s: want parent %q, node %q, agent %q, got parent %q, node %q, agent %q",
			vm.ID, parentID, node.NodeIdentity, node.LinkedAgentID, *guest.ParentID, p.NodeIdentity, p.LinkedAgentID)
	}
	var targets []string
	for _, edge := range ResourceRelationshipsWithCanonicalParent(*guest) {
		if edge.Active && edge.Type == RelRunsOn && edge.SourceID == id {
			targets = append(targets, edge.TargetID)
		}
	}
	if len(targets) != 1 || targets[0] != parentID {
		t.Fatalf("%s: active runs_on targets = %v, want only %s", vm.ID, targets, parentID)
	}
	return parentID
}

func TestProxmoxSiteIdentityWithOverlappingVMIDs(t *testing.T) {
	t.Parallel()
	t.Run("before agent check-in", func(t *testing.T) {
		now := time.Now().UTC()
		east, west := siteNode("east", "pve", now), siteNode("west", "pve", now)
		east.LinkedAgentID = "agent-east"
		guest := siteVM(east, "uid-east")
		adapter := NewMonitorAdapter(NewRegistry(nil))
		// Keep a single node's hint until the agent reports. A second
		// provider claiming the same agent makes that hint ambiguous.
		for _, step := range []struct{ westClaim, want string }{
			{"", east.LinkedAgentID}, {east.LinkedAgentID, ""}, {"", east.LinkedAgentID},
		} {
			west.LinkedAgentID = step.westClaim
			adapter.PopulateFromSnapshot(models.StateSnapshot{
				Nodes: []models.Node{east, west}, VMs: []models.VM{guest}, LastUpdate: now,
			})
			for _, ref := range []string{"node:" + east.ID, guest.ID} {
				row, _, ok := adapter.GetByReference(ref)
				if !ok || row == nil || row.Proxmox == nil {
					t.Fatalf("%s with west claim %q: missing Proxmox resource", ref, step.westClaim)
				}
				if got := row.Proxmox.LinkedAgentID; got != step.want {
					t.Fatalf("%s with west claim %q: agent = %q, want %q", ref, step.westClaim, got, step.want)
				}
			}
		}
	})
	for _, tc := range []struct {
		name, secondNode, agentHostname string
		linked, conflictingClaims       bool
		reverse, oneSided, clustered    bool
	}{
		{name: "unlinked short agent"},
		{name: "two nodes claim one short agent", conflictingClaims: true},
		{name: "two nodes claim one short agent reversed", conflictingClaims: true, reverse: true},
		{name: "reciprocal link wins", conflictingClaims: true, linked: true},
		{name: "reciprocal link wins reversed", conflictingClaims: true, linked: true, reverse: true},
		{name: "repeated cluster label", conflictingClaims: true, clustered: true},
		{name: "repeated cluster label with reciprocal link", conflictingClaims: true, clustered: true, linked: true},
		{name: "single corroborated claim", linked: true, oneSided: true},
		{name: "only one claim matches the host", secondNode: "pve-west", linked: true, oneSided: true, conflictingClaims: true},
		{name: "linked short agent", linked: true},
		{name: "linked FQDN agent", agentHostname: "pve.east.example", linked: true},
		{name: "distinct node control", secondNode: "pve-west", linked: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			now := time.Now().UTC()
			east := siteNode("east", "pve", now)
			west := siteNode("west", cmp.Or(tc.secondNode, "pve"), now)
			host := models.Host{ID: "agent-east", Hostname: cmp.Or(tc.agentHostname, "pve"), MachineID: "machine-east", Status: "online", LastSeen: now}
			if tc.linked {
				east.LinkedAgentID = host.ID
				if !tc.oneSided {
					host.LinkedNodeID = east.ID
				}
			}
			nodes := []models.Node{west, east}
			if tc.clustered {
				for i := range nodes {
					nodes[i].IsClusterMember = true
					nodes[i].ClusterName = "homelab"
					nodes[i].ClusterID = "cluster-" + nodes[i].Instance
				}
			}
			if tc.conflictingClaims {
				// Put both claims in the input copies. Keep the expected
				// links on east and west independent of the disputed hints.
				nodes[0].LinkedAgentID, nodes[1].LinkedAgentID = host.ID, host.ID
			}
			a, b := siteVM(east, "uid-east"), siteVM(west, "uid-west")
			vms := []models.VM{a, b}
			if tc.reverse {
				nodes[0], nodes[1] = nodes[1], nodes[0]
				vms[0], vms[1] = vms[1], vms[0]
			}
			adapter := NewMonitorAdapter(NewRegistry(nil))
			adapter.PopulateFromSnapshot(models.StateSnapshot{
				Nodes: nodes, Hosts: []models.Host{host}, VMs: vms, LastUpdate: now,
			})
			if tc.conflictingClaims && (nodes[0].LinkedAgentID != host.ID || nodes[1].LinkedAgentID != host.ID) {
				t.Fatal("registry changed node claims in the caller's snapshot")
			}

			eastID, westID := ProxmoxGuestCanonicalID(ResourceTypeVM, "east", 100), ProxmoxGuestCanonicalID(ResourceTypeVM, "west", 100)
			if eastID == westID || len(adapter.GetByType(ResourceTypeVM)) != 2 {
				t.Fatalf("want two distinct VMs at east=%q and west=%q", eastID, westID)
			}
			eastNodeID := checkSiteVM(t, adapter, a, eastID, east)
			westNodeID := checkSiteVM(t, adapter, b, westID, west)

			// A short name shared across sites cannot select an owner. Each
			// exact endpoint and the agent's own reference still can.
			if east.Name == west.Name {
				if _, id, ok := adapter.GetByReference("pve"); ok {
					t.Fatalf("ambiguous short name pve resolved to %q", id)
				}
			}
			if eastNodeID == westNodeID {
				t.Fatalf("both sites resolved to node %q", eastNodeID)
			}
			for fqdn, want := range map[string]string{"pve.east.example": eastNodeID, west.Name + ".west.example": westNodeID} {
				if _, got, ok := adapter.GetByReference(fqdn); !ok || got != want {
					t.Fatalf("%s resolved to %q, want %q", fqdn, got, want)
				}
			}
			agent, agentID, ok := adapter.GetByReference("agent:" + host.ID)
			if !ok || agent == nil || agentID != MachineIdentityCanonicalID(ResourceTypeAgent, host.MachineID) {
				t.Fatalf("agent reference resolved to %q, want its machine identity", agentID)
			}
			if (eastNodeID == agentID) != tc.linked || westNodeID == agentID || (agent.Proxmox != nil) != tc.linked {
				t.Fatalf("east linked=%t: east=%q west=%q agent=%q", tc.linked, eastNodeID, westNodeID, agentID)
			}
			// The broadcast must keep each distinct registry owner.
			missing := map[string]bool{eastNodeID: true, westNodeID: true, agentID: true}
			for _, row := range CoalescePresentationHostResources(adapter.GetAll()) {
				delete(missing, row.ID)
			}
			if len(missing) != 0 {
				t.Fatalf("presentation merged distinct owners: %v", missing)
			}
		})
	}
}
