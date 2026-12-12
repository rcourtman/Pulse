package unifiedresources

import (
	"fmt"
	"reflect"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/rcourtman/pulse-go-rewrite/internal/models"
)

func TestMonitorAdapterResolvesDockerAlertReferencesAndParentAncestors(t *testing.T) {
	t.Parallel()
	now := time.Now().UTC()
	containerID := strings.Repeat("a", 64)
	namelessName := "worker-nameless"
	serviceID := "svc123456"

	store := NewMemoryStore()
	registry := NewRegistry(store)
	registry.IngestSnapshot(models.StateSnapshot{
		Hosts: []models.Host{{
			ID:        "docker-vm-1",
			Hostname:  "docker-vm",
			MachineID: "machine-docker-vm-1",
			Status:    "online",
			LastSeen:  now,
		}},
		DockerHosts: []models.DockerHost{{
			ID:        "docker-vm-1",
			AgentID:   "docker-vm-1",
			Hostname:  "docker-vm",
			MachineID: "machine-docker-vm-1",
			Status:    "online",
			LastSeen:  now,
			Swarm: &models.DockerSwarmInfo{
				ClusterID: "swarm-cluster-1",
			},
			Containers: []models.DockerContainer{
				{ID: containerID, Name: "app", State: "restarting"},
				{ID: "", Name: namelessName, State: "exited"},
			},
			Services: []models.DockerService{
				{ID: serviceID, Name: "api"},
			},
		}},
	})
	adapter := NewMonitorAdapter(registry)

	hostID, ok := adapter.ResolveCanonicalResourceID("docker:docker-vm-1")
	if !ok || hostID == "" {
		t.Fatalf("ResolveCanonicalResourceID(docker host) = (%q, %v), want resolved host", hostID, ok)
	}
	wantHostID, _ := adapter.ResolveCanonicalResourceID("agent:docker-vm-1")
	if hostID != wantHostID {
		t.Fatalf("docker host canonical ID = %q, want merged agent ID %q", hostID, wantHostID)
	}

	ctRef := "docker:docker-vm-1/" + containerID
	ctCanonicalID, ok := adapter.ResolveCanonicalResourceID(ctRef)
	if !ok || ctCanonicalID == "" || ctCanonicalID == hostID {
		t.Fatalf("ResolveCanonicalResourceID(%q) = (%q, %v), want distinct container ID", ctRef, ctCanonicalID, ok)
	}
	if got := adapter.ResolveCanonicalResourceAncestors(ctRef); !reflect.DeepEqual(got, []string{hostID}) {
		t.Fatalf("ResolveCanonicalResourceAncestors(%q) = %v, want [%s]", ctRef, got, hostID)
	}

	namelessRef := "docker:docker-vm-1/name:" + namelessName
	namelessID, ok := adapter.ResolveCanonicalResourceID(namelessRef)
	if !ok || namelessID == "" || namelessID == hostID {
		t.Fatalf("ResolveCanonicalResourceID(%q) = (%q, %v), want distinct nameless container ID", namelessRef, namelessID, ok)
	}
	if got := adapter.ResolveCanonicalResourceAncestors(namelessRef); !reflect.DeepEqual(got, []string{hostID}) {
		t.Fatalf("ResolveCanonicalResourceAncestors(%q) = %v, want [%s]", namelessRef, got, hostID)
	}

	svcRef := "docker:docker-vm-1/service/" + serviceID
	svcCanonicalID, ok := adapter.ResolveCanonicalResourceID(svcRef)
	if !ok || svcCanonicalID == "" || svcCanonicalID == hostID {
		t.Fatalf("ResolveCanonicalResourceID(%q) = (%q, %v), want distinct service ID", svcRef, svcCanonicalID, ok)
	}

	// Unpublished container on a known host (e.g., startup report evaluated
	// before the Docker host/containers are published to the registry):
	// ResolveCanonicalResourceID must stay false (never impersonate the host),
	// while ResolveCanonicalResourceAncestors resolves the parent host chain.
	unpublishedRef := "docker:docker-vm-1/" + strings.Repeat("b", 64)
	if gotID, found := adapter.ResolveCanonicalResourceID(unpublishedRef); found || gotID != "" {
		t.Fatalf("ResolveCanonicalResourceID(unpublished container) = (%q, %v), want (\"\", false)", gotID, found)
	}
	if got := adapter.ResolveCanonicalResourceAncestors(unpublishedRef); !reflect.DeepEqual(got, []string{hostID}) {
		t.Fatalf("ResolveCanonicalResourceAncestors(unpublished container) = %v, want [%s]", got, hostID)
	}

	// Negative controls: unknown or malformed docker references resolve neither
	// an identity nor an ancestor.
	for _, bad := range []string{"docker:", "docker:unknown", "docker:unknown/" + containerID, "docker:container/" + strings.Repeat("c", 64), "docker:missing-host/" + containerID} {
		if id, found := adapter.ResolveCanonicalResourceID(bad); found || id != "" {
			t.Errorf("ResolveCanonicalResourceID(%q) = (%q, %v), want empty", bad, id, found)
		}
		if ancestors := adapter.ResolveCanonicalResourceAncestors(bad); len(ancestors) != 0 {
			t.Errorf("ResolveCanonicalResourceAncestors(%q) = %v, want empty", bad, ancestors)
		}
	}
}

func TestMonitorAdapterResolvesUnpublishedDockerContainerAcrossHostContinuityAndVMLink(t *testing.T) {
	t.Parallel()
	now := time.Now().UTC()
	store := NewMemoryStore()
	registry := NewRegistry(store)
	registry.IngestSnapshot(models.StateSnapshot{
		Nodes: []models.Node{{
			ID: "pve1-node1", Instance: "pve1", Name: "node1", Status: "online", LastSeen: now,
		}},
		VMs: []models.VM{{
			ID: "pve1:node1:101", Instance: "pve1", Node: "node1", VMID: 101, Name: "docker-vm", Status: "running", LastSeen: now,
		}},
	})
	vmID, ok := registry.ResolveReferenceID("pve1:node1:101")
	if !ok {
		t.Fatal("fixture VM did not resolve")
	}
	nodeID, ok := registry.ResolveReferenceID("pve1-node1")
	if !ok {
		t.Fatal("fixture PVE node did not resolve")
	}
	savedHost := models.Host{
		ID:        "docker-vm-agent",
		Hostname:  "docker-vm",
		MachineID: "machine-docker-vm",
		Status:    "offline",
		LastSeen:  now.Add(-time.Minute),
	}
	savedHostID := MachineIdentityCanonicalID(ResourceTypeAgent, savedHost.MachineID)
	if err := store.AddLink(ResourceLink{
		ResourceA: vmID,
		ResourceB: savedHostID,
		CreatedAt: now,
	}); err != nil {
		t.Fatal(err)
	}

	// Rebuild with the link persisted, then overlay the saved host continuity
	// entry (before any Docker report has been published to the registry).
	base := NewMonitorAdapter(NewRegistry(store))
	base.PopulateFromSnapshot(models.StateSnapshot{
		Nodes: []models.Node{{
			ID: "pve1-node1", Instance: "pve1", Name: "node1", Status: "online", LastSeen: now,
		}},
		VMs: []models.VM{{
			ID: "pve1:node1:101", Instance: "pve1", Node: "node1", VMID: 101, Name: "docker-vm", Status: "running", LastSeen: now,
		}},
		LastUpdate: now,
	})
	overlay := ReadStateWithHostContinuity(base, []IngestRecord{HostIngestRecord(savedHost)}).(*MonitorAdapter)

	ctRef := "docker:docker-vm-agent/" + strings.Repeat("d", 64)
	if gotID, found := overlay.ResolveCanonicalResourceID(ctRef); found || gotID != "" {
		t.Fatalf("ResolveCanonicalResourceID(%q) = (%q, %v), want empty before container publish", ctRef, gotID, found)
	}
	gotAncestors := overlay.ResolveCanonicalResourceAncestors(ctRef)
	wantAncestors := []string{vmID, nodeID}
	if !reflect.DeepEqual(gotAncestors, wantAncestors) {
		t.Fatalf("ResolveCanonicalResourceAncestors(%q) = %v, want %v", ctRef, gotAncestors, wantAncestors)
	}
}

func TestMonitorAdapterResolvesSubResourceAndUnpublishedProxmoxGuestAncestors(t *testing.T) {
	t.Parallel()
	now := time.Now().UTC()
	registry := NewRegistry(NewMemoryStore())
	registry.IngestSnapshot(models.StateSnapshot{
		Nodes: []models.Node{
			{ID: "site-a-pve1", Instance: "site-a", Name: "pve1", Status: "online", LastSeen: now},
			{ID: "site-b-pve1", Instance: "site-b", Name: "pve1", Status: "online", LastSeen: now},
		},
		Hosts: []models.Host{{
			ID: "host-a", Hostname: "host-a", MachineID: "machine-host-a", Status: "online", LastSeen: now,
		}},
	})
	adapter := NewMonitorAdapter(registry)

	hostID, _ := adapter.ResolveCanonicalResourceID("agent:host-a")
	if got, ok := adapter.ResolveCanonicalResourceID("agent:host-a/disk:var-lib-docker"); !ok || got != hostID {
		t.Fatalf("sub-resource disk alert resolved to (%q, %v), want (%q, true)", got, ok, hostID)
	}
	if got, ok := adapter.ResolveCanonicalResourceID("agent:host-a/disk:/var/lib/docker"); ok || got != "" {
		t.Fatalf("unsanitized slash disk label resolved to (%q, %v), want empty", got, ok)
	}

	nodeAID, _ := adapter.ResolveCanonicalResourceID("site-a-pve1")
	nodeBID, _ := adapter.ResolveCanonicalResourceID("site-b-pve1")
	if nodeAID == "" || nodeBID == "" || nodeAID == nodeBID {
		t.Fatalf("fixture nodes did not stay distinct: a=%q b=%q", nodeAID, nodeBID)
	}

	// Unpublished guest must resolve only to its own connection's node, never
	// a same-named node on another connection, and must not impersonate the node.
	if got, ok := adapter.ResolveCanonicalResourceID("site-a:pve1:101"); ok || got != "" {
		t.Fatalf("unpublished guest resolved own ID (%q, %v), want empty", got, ok)
	}
	if got := adapter.ResolveCanonicalResourceAncestors("site-a:pve1:101"); !reflect.DeepEqual(got, []string{nodeAID}) {
		t.Fatalf("unpublished guest ancestors = %v, want [%s]", got, nodeAID)
	}
	if got := adapter.ResolveCanonicalResourceAncestors("site-a:pve1:101-disk-root"); !reflect.DeepEqual(got, []string{nodeAID}) {
		t.Fatalf("unpublished guest filesystem ancestors = %v, want [%s]", got, nodeAID)
	}
	if got := adapter.ResolveCanonicalResourceAncestors("site-c:pve1:101"); len(got) != 0 {
		t.Fatalf("unknown connection guest leaked another cluster's node: %v", got)
	}
}

func TestMonitorAdapterBridgesPreReportProxmoxNodeToUniqueContinuityAgent(t *testing.T) {
	t.Parallel()
	now := time.Now().UTC()
	savedHost := models.Host{
		ID:           "host-pve1",
		Hostname:     "pve1",
		MachineID:    "machine-pve1",
		LinkedNodeID: "pve1-pve1",
		Status:       "offline",
		LastSeen:     now.Add(-time.Minute),
	}
	savedHostID := MachineIdentityCanonicalID(ResourceTypeAgent, savedHost.MachineID)

	buildOverlay := func(store ResourceStore, continuity []IngestRecord) (*MonitorAdapter, string) {
		t.Helper()
		base := NewMonitorAdapter(NewRegistry(store))
		base.PopulateFromSnapshot(models.StateSnapshot{
			Nodes: []models.Node{{
				ID: "pve1-pve1", Instance: "pve1", Name: "pve1", Host: "https://192.0.2.10:8006", Status: "online", LastSeen: now,
			}},
			VMs: []models.VM{{
				ID: "pve1:pve1:101", Instance: "pve1", Node: "pve1", VMID: 101, Name: "app-vm", Status: "stopped", LastSeen: now,
			}},
			LastUpdate: now,
		})
		pveOnlyID, ok := base.ResolveCanonicalResourceID("pve1-pve1")
		if !ok || pveOnlyID == "" || pveOnlyID == savedHostID {
			t.Fatalf("expected distinct PVE-only node ID before live agent report, got %q (saved=%q)", pveOnlyID, savedHostID)
		}
		overlay := ReadStateWithHostContinuity(base, continuity).(*MonitorAdapter)
		return overlay, pveOnlyID
	}

	t.Run("unique continuity link bridges node and guest ancestors", func(t *testing.T) {
		overlay, pveOnlyID := buildOverlay(NewMemoryStore(), []IngestRecord{HostIngestRecord(savedHost)})
		if got, ok := overlay.ResolveCanonicalResourceID("pve1-pve1"); !ok || got != savedHostID {
			t.Fatalf("ResolveCanonicalResourceID(node) = (%q, %v), want %q", got, ok, savedHostID)
		}
		if got, ok := overlay.ResolveCanonicalResourceID("pve:pve1"); !ok || got != savedHostID {
			t.Fatalf("ResolveCanonicalResourceID(connection) = (%q, %v), want %q", got, ok, savedHostID)
		}
		ancestors := overlay.ResolveCanonicalResourceAncestors("pve1:pve1:101")
		if !slices.Contains(ancestors, pveOnlyID) || !slices.Contains(ancestors, savedHostID) {
			t.Fatalf("guest ancestors = %v, want both %q and %q", ancestors, pveOnlyID, savedHostID)
		}
	})

	t.Run("operator exclusion prevents bridging", func(t *testing.T) {
		store := NewMemoryStore()
		// Discover the PVE-only ID first so we can exclude the exact pair.
		_, pveOnlyID := buildOverlay(NewMemoryStore(), nil)
		if err := store.AddExclusion(ResourceExclusion{
			ResourceA: pveOnlyID,
			ResourceB: savedHostID,
			CreatedAt: now,
		}); err != nil {
			t.Fatal(err)
		}
		overlay, _ := buildOverlay(store, []IngestRecord{HostIngestRecord(savedHost)})
		if got, ok := overlay.ResolveCanonicalResourceID("pve1-pve1"); !ok || got != pveOnlyID {
			t.Fatalf("excluded node bridged to %q, want %q", got, pveOnlyID)
		}
		if ancestors := overlay.ResolveCanonicalResourceAncestors("pve1:pve1:101"); slices.Contains(ancestors, savedHostID) {
			t.Fatalf("excluded continuity agent leaked into guest ancestors: %v", ancestors)
		}
	})

	t.Run("ambiguous continuity links fail closed", func(t *testing.T) {
		secondHost := savedHost
		secondHost.ID = "host-pve1-dup"
		secondHost.MachineID = "machine-pve1-dup"
		overlay, pveOnlyID := buildOverlay(NewMemoryStore(), []IngestRecord{
			HostIngestRecord(savedHost),
			HostIngestRecord(secondHost),
		})
		if got, ok := overlay.ResolveCanonicalResourceID("pve1-pve1"); !ok || got != pveOnlyID {
			t.Fatalf("ambiguous continuity links resolved to %q, want %q", got, pveOnlyID)
		}
		if ancestors := overlay.ResolveCanonicalResourceAncestors("pve1:pve1:101"); slices.Contains(ancestors, savedHostID) {
			t.Fatalf("ambiguous continuity links leaked into guest ancestors: %v", ancestors)
		}
	})
}

// Exercise the same three reads as a steady guest poll on an agentless node.
func BenchmarkGuestIntentLookup(b *testing.B) {
	for _, size := range []int{100, 10000} {
		b.Run(fmt.Sprint(size), func(b *testing.B) {
			now := time.Now()
			snapshot := models.StateSnapshot{Nodes: []models.Node{{ID: "pve-node", Instance: "pve", Name: "node", Status: "online", LastSeen: now}}, LastUpdate: now}
			for i := 100; i < 100+size; i++ {
				snapshot.VMs = append(snapshot.VMs, models.VM{ID: fmt.Sprintf("pve:node:%d", i), Instance: "pve", Node: "node", VMID: i, Name: fmt.Sprintf("vm%d", i), Status: "running", LastSeen: now})
			}
			a := NewMonitorAdapter(nil)
			a.PopulateFromSnapshot(snapshot)
			b.ResetTimer()
			for i := 0; i < b.N; i++ {
				id, found := a.ResolveCanonicalResourceID(snapshot.VMs[i%100].ID)
				node, ok := a.ResolveCanonicalResourceID("pve-node")
				if !found || !ok || !slices.Contains(a.ResolveCanonicalResourceAncestors(id), node) {
					b.Fatal("missing guest parent")
				}
			}
		})
	}
}
