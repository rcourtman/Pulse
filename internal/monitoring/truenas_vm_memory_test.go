package monitoring

import (
	"context"
	"math"
	"testing"
	"time"

	"github.com/rcourtman/pulse-go-rewrite/internal/config"
	"github.com/rcourtman/pulse-go-rewrite/internal/models"
	"github.com/rcourtman/pulse-go-rewrite/internal/truenas"
	"github.com/rcourtman/pulse-go-rewrite/internal/unifiedresources"
	"github.com/rcourtman/pulse-go-rewrite/pkg/proxmox"
)

type trueNASPVEStatusClient struct {
	stubPVEClient
	status *proxmox.VMStatus
	err    error
}

func (c *trueNASPVEStatusClient) GetVMStatus(context.Context, string, int) (*proxmox.VMStatus, error) {
	return c.status, c.err
}

func makeTrueNASSystemSnapshot(hostname string, collectedAt time.Time, totalGiB, availGiB, arcGiB int64, degradedPool bool) *truenas.FixtureSnapshot {
	const giB = int64(1024 * 1024 * 1024)
	poolStatus := "ONLINE"
	if degradedPool {
		poolStatus = "DEGRADED"
	}
	return &truenas.FixtureSnapshot{
		CollectedAt: collectedAt,
		System: truenas.SystemInfo{
			Hostname:             hostname,
			Version:              "TrueNAS-SCALE-25.04",
			UptimeSeconds:        86400,
			Healthy:              !degradedPool,
			CPUCount:             8,
			MemoryTotalBytes:     totalGiB * giB,
			MemoryAvailableBytes: availGiB * giB,
			ARCSizeBytes:         arcGiB * giB,
			CollectedAt:          collectedAt,
			Telemetry:            &truenas.SystemTelemetryAvailability{Memory: true, CPU: true},
		},
		Pools: []truenas.Pool{
			{ID: "1", Name: "tank", Status: poolStatus, TotalBytes: 1000 * giB, UsedBytes: 200 * giB, FreeBytes: 800 * giB},
		},
	}
}

func newTestTrueNASPollerWithHosts(configs map[string]config.TrueNASInstance) *TrueNASPoller {
	return &TrueNASPoller{
		configsByOrg: map[string]map[string]config.TrueNASInstance{
			"default": configs,
		},
	}
}

func TestIssue4340APIOnlyTrueNASVMUnlinkedSuppliesARCExcludedMemory(t *testing.T) {
	const giB = int64(1024 * 1024 * 1024)
	now := time.Now().UTC().Truncate(time.Second)
	trueNASAt := now.Add(-20 * time.Second)
	guestID := makeGuestID("pve-a", "node1", 105)

	// TrueNAS has a degraded pool (resource StatusWarning) so we also prove
	// pool warnings never block online TrueNAS memory/ARC reporting.
	provider := truenas.NewLiveProviderForConnection(nil, "tn-conn-1")
	records := provider.RecordsFromSnapshot(makeTrueNASSystemSnapshot("truenas.home.arpa", trueNASAt, 32, 2, 26, true))

	registry := unifiedresources.NewRegistry(nil)
	registry.IngestSnapshot(models.StateSnapshot{
		VMs: []models.VM{{
			ID:          guestID,
			Instance:    "pve-a",
			Node:        "node1",
			VMID:        105,
			Name:        "truenas",
			Type:        "qemu",
			Status:      "running",
			IPAddresses: []string{"192.168.10.50"},
		}},
	})
	registry.IngestRecords(unifiedresources.SourceTrueNAS, records)

	poller := newTestTrueNASPollerWithHosts(map[string]config.TrueNASInstance{
		"tn-conn-1": {ID: "tn-conn-1", Host: "https://192.168.10.50"},
	})
	mon := &Monitor{
		state:                 models.NewState(),
		resourceStore:         unifiedresources.NewMonitorAdapter(registry),
		vmAgentMemCache:       make(map[string]agentMemCacheEntry),
		guestSnapshots:        make(map[string]GuestMemorySnapshot),
		rateTracker:           NewRateTracker(),
		supplementalProviders: map[unifiedresources.DataSource]MonitorSupplementalRecordsProvider{unifiedresources.SourceTrueNAS: poller},
	}

	prev := mon.previousGuestContextForInstance("pve-a")
	linked, ok := prev.hostAgentsByVMID[guestID]
	if !ok {
		t.Fatalf("expected API-only TrueNAS system to attach to VM %q", guestID)
	}
	if linked.Memory.Observation.Source != "truenas" || linked.Memory.Cache != 26*giB || linked.Memory.Used != 4*giB {
		t.Fatalf("unexpected linked TrueNAS memory: %+v", linked.Memory)
	}

	// Proxmox status.MemInfo reports ZFS ARC as Used (30/32 GiB = 93.75%).
	client := &trueNASPVEStatusClient{
		status: &proxmox.VMStatus{
			Status: "running",
			Agent:  proxmox.VMAgentField{Value: 1},
			MaxMem: uint64(32 * giB),
			Mem:    uint64(30 * giB),
			MemInfo: &proxmox.VMMemInfo{
				Total:     uint64(32 * giB),
				Used:      uint64(30 * giB),
				Available: uint64(2 * giB),
			},
		},
	}
	listing := proxmox.ClusterResource{
		Type: "qemu", Status: "running", Node: "node1", VMID: 105, Name: "truenas",
		MaxMem: uint64(32 * giB), Mem: uint64(30 * giB),
	}
	vm, _, _, _, _, ok := mon.buildVMFromClusterResource(context.Background(), "pve-a", listing, client, guestID, prev.hostAgentsByVMID, nil)
	if !ok {
		t.Fatal("buildVMFromClusterResource returned ok=false")
	}
	if vm.Memory.Total != 32*giB || vm.Memory.Used != 4*giB || vm.Memory.Cache != 26*giB || vm.Memory.Free != 2*giB {
		t.Fatalf("Proxmox VM memory did not separate TrueNAS ARC: got %+v", vm.Memory)
	}
	if math.Abs(vm.Memory.Usage-12.5) > 0.01 {
		t.Fatalf("Proxmox VM memory usage = %.2f%%, want 12.50%%", vm.Memory.Usage)
	}
	if vm.Memory.Observation.State != "current" || vm.Memory.Observation.Source != "truenas" || !vm.Memory.Observation.ObservedAt.Equal(trueNASAt) {
		t.Fatalf("Proxmox VM memory observation = %+v, want current truenas @ %v", vm.Memory.Observation, trueNASAt)
	}

	// When TrueNAS goes stale past its lease, Proxmox must stop using TrueNAS memory.
	registry.MarkStale(trueNASAt.Add(5*time.Minute), nil)
	stalePrev := mon.previousGuestContextForInstance("pve-a")
	if _, stillLinked := stalePrev.hostAgentsByVMID[guestID]; stillLinked {
		t.Fatalf("stale TrueNAS source must not stay attached to VM %q", guestID)
	}
	fallbackVM, _, _, _, _, ok := mon.buildVMFromClusterResource(context.Background(), "pve-a", listing, client, guestID, stalePrev.hostAgentsByVMID, nil)
	if !ok {
		t.Fatal("buildVMFromClusterResource returned ok=false on stale fallback")
	}
	if fallbackVM.Memory.Observation.Source != "available-field" || fallbackVM.Memory.Used != 30*giB {
		t.Fatalf("expected fallback to PVE status meminfo after TrueNAS stale, got %+v", fallbackVM.Memory)
	}
}

func TestIssue4340APIOnlyTrueNASVMManualLinkAndNoStatusPath(t *testing.T) {
	const giB = int64(1024 * 1024 * 1024)
	now := time.Now().UTC().Truncate(time.Second)
	trueNASAt := now.Add(-15 * time.Second)
	guestID := makeGuestID("pve-a", "node1", 106)

	// Deliberately use unrelated VM and TrueNAS hostnames and no IPs so only
	// the explicit operator manual link connects them.
	snapshot := models.StateSnapshot{
		VMs: []models.VM{{
			ID: guestID, Instance: "pve-a", Node: "node1", VMID: 106,
			Name: "storage-appliance", Type: "qemu", Status: "running",
		}},
	}
	provider := truenas.NewLiveProviderForConnection(nil, "tn-manual")
	records := provider.RecordsFromSnapshot(makeTrueNASSystemSnapshot("nas-box", trueNASAt, 32, 4, 24, false))

	store := unifiedresources.NewMemoryStore()
	probe := unifiedresources.NewRegistry(store)
	probe.IngestSnapshot(snapshot)
	probe.IngestRecords(unifiedresources.SourceTrueNAS, records)
	var vmCanonicalID, trueNASCanonicalID string
	for _, r := range probe.List() {
		switch r.Type {
		case unifiedresources.ResourceTypeVM:
			vmCanonicalID = r.ID
		case unifiedresources.ResourceTypeAgent:
			trueNASCanonicalID = r.ID
		}
	}
	if vmCanonicalID == "" || trueNASCanonicalID == "" {
		t.Fatalf("expected separate VM and TrueNAS resources before link: vm=%q tn=%q", vmCanonicalID, trueNASCanonicalID)
	}
	if err := store.AddLink(unifiedresources.ResourceLink{
		ResourceA: vmCanonicalID, ResourceB: trueNASCanonicalID, PrimaryID: vmCanonicalID, CreatedAt: now,
	}); err != nil {
		t.Fatal(err)
	}

	registry := unifiedresources.NewRegistry(store)
	registry.IngestSnapshot(snapshot)
	registry.IngestRecords(unifiedresources.SourceTrueNAS, records)

	mon := &Monitor{
		state:           models.NewState(),
		resourceStore:   unifiedresources.NewMonitorAdapter(registry),
		vmAgentMemCache: make(map[string]agentMemCacheEntry),
		guestSnapshots:  make(map[string]GuestMemorySnapshot),
		rateTracker:     NewRateTracker(),
	}

	prev := mon.previousGuestContextForInstance("pve-a")
	linked, ok := prev.hostAgentsByVMID[guestID]
	if !ok || linked.Memory.Observation.Source != "truenas" || linked.Memory.Cache != 24*giB {
		t.Fatalf("manual-linked TrueNAS VM did not expose TrueNAS memory: ok=%v host=%+v", ok, linked)
	}

	// Verify the no-status (detailedStatus == nil) path also honors current Source "truenas".
	listing := proxmox.ClusterResource{
		Type: "qemu", Status: "running", Node: "node1", VMID: 106, Name: "storage-appliance",
		MaxMem: uint64(32 * giB), Mem: uint64(28 * giB),
	}
	vm, _, _, _, _, ok := mon.buildVMFromClusterResource(context.Background(), "pve-a", listing, &trueNASPVEStatusClient{}, guestID, prev.hostAgentsByVMID, nil)
	if !ok {
		t.Fatal("buildVMFromClusterResource returned ok=false on no-status path")
	}
	if vm.Memory.Used != 4*giB || vm.Memory.Cache != 24*giB || vm.Memory.Free != 4*giB {
		t.Fatalf("no-status path lost TrueNAS ARC breakdown: %+v", vm.Memory)
	}
	if vm.Memory.Observation.State != "current" || vm.Memory.Observation.Source != "truenas" || !vm.Memory.Observation.ObservedAt.Equal(trueNASAt) {
		t.Fatalf("no-status path observation = %+v, want current truenas @ %v", vm.Memory.Observation, trueNASAt)
	}
}

func TestIssue4340DRCloneSeparationAndSafetyGuards(t *testing.T) {
	const giB = int64(1024 * 1024 * 1024)
	now := time.Now().UTC().Truncate(time.Second)
	trueNASAt := now.Add(-10 * time.Second)

	t.Run("DR clones disambiguated by configured IP match their own VMs", func(t *testing.T) {
		vmA := makeGuestID("pve-a", "node1", 101)
		vmB := makeGuestID("pve-a", "node2", 201)
		registry := unifiedresources.NewRegistry(nil)
		registry.IngestSnapshot(models.StateSnapshot{
			VMs: []models.VM{
				{ID: vmA, Instance: "pve-a", Node: "node1", VMID: 101, Name: "truenas", Type: "qemu", Status: "running", IPAddresses: []string{"10.0.0.10"}},
				{ID: vmB, Instance: "pve-a", Node: "node2", VMID: 201, Name: "truenas", Type: "qemu", Status: "running", IPAddresses: []string{"10.0.0.20"}},
			},
		})
		recA := truenas.NewLiveProviderForConnection(nil, "conn-a").RecordsFromSnapshot(makeTrueNASSystemSnapshot("truenas", trueNASAt, 32, 2, 26, false))
		recB := truenas.NewLiveProviderForConnection(nil, "conn-b").RecordsFromSnapshot(makeTrueNASSystemSnapshot("truenas", trueNASAt, 64, 8, 40, false))
		registry.IngestRecords(unifiedresources.SourceTrueNAS, append(recA, recB...))

		mon := &Monitor{
			state:         models.NewState(),
			resourceStore: unifiedresources.NewMonitorAdapter(registry),
			supplementalProviders: map[unifiedresources.DataSource]MonitorSupplementalRecordsProvider{
				unifiedresources.SourceTrueNAS: newTestTrueNASPollerWithHosts(map[string]config.TrueNASInstance{
					"conn-a": {ID: "conn-a", Host: "https://10.0.0.10"},
					"conn-b": {ID: "conn-b", Host: "https://10.0.0.20"},
				}),
			},
		}
		prev := mon.previousGuestContextForInstance("pve-a")
		if got := prev.hostAgentsByVMID[vmA].Memory; got.Total != 32*giB || got.Cache != 26*giB || got.Observation.Source != "truenas" {
			t.Fatalf("VM A got wrong TrueNAS memory: %+v", got)
		}
		if got := prev.hostAgentsByVMID[vmB].Memory; got.Total != 64*giB || got.Cache != 40*giB || got.Observation.Source != "truenas" {
			t.Fatalf("VM B got wrong TrueNAS memory: %+v", got)
		}
	})

	t.Run("DR clones without disambiguating IPs fail closed", func(t *testing.T) {
		vmA := makeGuestID("pve-a", "node1", 101)
		vmB := makeGuestID("pve-a", "node2", 201)
		registry := unifiedresources.NewRegistry(nil)
		registry.IngestSnapshot(models.StateSnapshot{
			VMs: []models.VM{
				{ID: vmA, Instance: "pve-a", Node: "node1", VMID: 101, Name: "truenas", Type: "qemu", Status: "running"},
				{ID: vmB, Instance: "pve-a", Node: "node2", VMID: 201, Name: "truenas", Type: "qemu", Status: "running"},
			},
		})
		recA := truenas.NewLiveProviderForConnection(nil, "conn-a").RecordsFromSnapshot(makeTrueNASSystemSnapshot("truenas", trueNASAt, 32, 2, 26, false))
		recB := truenas.NewLiveProviderForConnection(nil, "conn-b").RecordsFromSnapshot(makeTrueNASSystemSnapshot("truenas", trueNASAt, 64, 8, 40, false))
		registry.IngestRecords(unifiedresources.SourceTrueNAS, append(recA, recB...))

		mon := &Monitor{state: models.NewState(), resourceStore: unifiedresources.NewMonitorAdapter(registry)}
		prev := mon.previousGuestContextForInstance("pve-a")
		if len(prev.hostAgentsByVMID) != 0 {
			t.Fatalf("ambiguous DR clones must not auto-link: %+v", prev.hostAgentsByVMID)
		}
	})

	t.Run("two DR clones contending for one VM fail closed even when one is stale", func(t *testing.T) {
		vmA := makeGuestID("pve-a", "node1", 101)
		registry := unifiedresources.NewRegistry(nil)
		registry.IngestSnapshot(models.StateSnapshot{
			VMs: []models.VM{{ID: vmA, Instance: "pve-a", Node: "node1", VMID: 101, Name: "truenas", Type: "qemu", Status: "running"}},
		})
		recA := truenas.NewLiveProviderForConnection(nil, "conn-a").RecordsFromSnapshot(makeTrueNASSystemSnapshot("truenas", trueNASAt, 32, 2, 26, false))
		recB := truenas.NewLiveProviderForConnection(nil, "conn-b").RecordsFromSnapshot(makeTrueNASSystemSnapshot("truenas", trueNASAt.Add(-10*time.Minute), 64, 8, 40, false))
		registry.IngestRecords(unifiedresources.SourceTrueNAS, append(recA, recB...))
		registry.MarkStale(now, nil)

		mon := &Monitor{state: models.NewState(), resourceStore: unifiedresources.NewMonitorAdapter(registry)}
		prev := mon.previousGuestContextForInstance("pve-a")
		if len(prev.hostAgentsByVMID) != 0 {
			t.Fatalf("contending DR clones must not auto-link: %+v", prev.hostAgentsByVMID)
		}
	})

	t.Run("bare-metal DR clone with contradicting IP does not block VM clone", func(t *testing.T) {
		vmA := makeGuestID("pve-a", "node1", 101)
		registry := unifiedresources.NewRegistry(nil)
		registry.IngestSnapshot(models.StateSnapshot{
			VMs: []models.VM{{ID: vmA, Instance: "pve-a", Node: "node1", VMID: 101, Name: "truenas", Type: "qemu", Status: "running", IPAddresses: []string{"10.0.0.10"}}},
		})
		recA := truenas.NewLiveProviderForConnection(nil, "conn-a").RecordsFromSnapshot(makeTrueNASSystemSnapshot("truenas", trueNASAt, 32, 2, 26, false))
		recB := truenas.NewLiveProviderForConnection(nil, "conn-b").RecordsFromSnapshot(makeTrueNASSystemSnapshot("truenas", trueNASAt, 64, 8, 40, false))
		registry.IngestRecords(unifiedresources.SourceTrueNAS, append(recA, recB...))

		mon := &Monitor{
			state:         models.NewState(),
			resourceStore: unifiedresources.NewMonitorAdapter(registry),
			supplementalProviders: map[unifiedresources.DataSource]MonitorSupplementalRecordsProvider{
				unifiedresources.SourceTrueNAS: newTestTrueNASPollerWithHosts(map[string]config.TrueNASInstance{
					"conn-a": {ID: "conn-a", Host: "https://10.0.0.10"},
					"conn-b": {ID: "conn-b", Host: "https://10.0.0.20"},
				}),
			},
		}
		prev := mon.previousGuestContextForInstance("pve-a")
		if got := prev.hostAgentsByVMID[vmA].Memory; got.Total != 32*giB || got.Observation.Source != "truenas" {
			t.Fatalf("expected VM clone conn-a to match VM A cleanly: %+v", got)
		}
	})

	t.Run("installed Pulse Agent takes precedence over API-only TrueNAS", func(t *testing.T) {
		vmA := makeGuestID("pve-a", "node1", 101)
		registry := unifiedresources.NewRegistry(nil)
		registry.IngestSnapshot(models.StateSnapshot{
			VMs: []models.VM{{ID: vmA, Instance: "pve-a", Node: "node1", VMID: 101, Name: "truenas", Type: "qemu", Status: "running"}},
			Hosts: []models.Host{{
				ID:         "agent-1",
				Hostname:   "truenas",
				Status:     "online",
				LinkedVMID: vmA,
				LastSeen:   now,
				Memory:     models.Memory{Total: 32 * giB, Used: 5 * giB, Free: 27 * giB, Usage: 15.625},
			}},
		})
		recA := truenas.NewLiveProviderForConnection(nil, "conn-a").RecordsFromSnapshot(makeTrueNASSystemSnapshot("truenas", trueNASAt, 32, 2, 26, false))
		registry.IngestRecords(unifiedresources.SourceTrueNAS, recA)

		mon := &Monitor{state: models.NewState(), resourceStore: unifiedresources.NewMonitorAdapter(registry)}
		prev := mon.previousGuestContextForInstance("pve-a")
		if got := prev.hostAgentsByVMID[vmA].Memory; got.Observation.Source != "agent" || got.Used != 5*giB {
			t.Fatalf("expected installed Pulse Agent to take precedence over TrueNAS API: %+v", got)
		}
	})

	t.Run("operator exclusion prevents auto-matching TrueNAS to VM", func(t *testing.T) {
		vmA := makeGuestID("pve-a", "node1", 101)
		snapshot := models.StateSnapshot{
			VMs: []models.VM{{ID: vmA, Instance: "pve-a", Node: "node1", VMID: 101, Name: "truenas", Type: "qemu", Status: "running"}},
		}
		records := truenas.NewLiveProviderForConnection(nil, "conn-a").RecordsFromSnapshot(makeTrueNASSystemSnapshot("truenas", trueNASAt, 32, 2, 26, false))

		store := unifiedresources.NewMemoryStore()
		probe := unifiedresources.NewRegistry(store)
		probe.IngestSnapshot(snapshot)
		probe.IngestRecords(unifiedresources.SourceTrueNAS, records)
		var vmCanonicalID, tnCanonicalID string
		for _, r := range probe.List() {
			if r.Type == unifiedresources.ResourceTypeVM {
				vmCanonicalID = r.ID
			} else if r.Type == unifiedresources.ResourceTypeAgent {
				tnCanonicalID = r.ID
			}
		}
		if err := store.AddExclusion(unifiedresources.ResourceExclusion{
			ResourceA: vmCanonicalID, ResourceB: tnCanonicalID, CreatedAt: now,
		}); err != nil {
			t.Fatal(err)
		}

		registry := unifiedresources.NewRegistry(store)
		registry.IngestSnapshot(snapshot)
		registry.IngestRecords(unifiedresources.SourceTrueNAS, records)

		mon := &Monitor{state: models.NewState(), resourceStore: unifiedresources.NewMonitorAdapter(registry)}
		prev := mon.previousGuestContextForInstance("pve-a")
		if _, attached := prev.hostAgentsByVMID[vmA]; attached {
			t.Fatalf("operator-excluded TrueNAS system must not auto-attach to VM %q", vmA)
		}
	})

	t.Run("configured IP uniquely matches VM even when VM name differs", func(t *testing.T) {
		vmA := makeGuestID("pve-a", "node1", 109)
		vmOther := makeGuestID("pve-a", "node1", 110)
		registry := unifiedresources.NewRegistry(nil)
		registry.IngestSnapshot(models.StateSnapshot{
			VMs: []models.VM{
				{ID: vmA, Instance: "pve-a", Node: "node1", VMID: 109, Name: "nas-vm", Type: "qemu", Status: "running", IPAddresses: []string{"192.168.50.10"}},
				{ID: vmOther, Instance: "pve-a", Node: "node1", VMID: 110, Name: "app-vm", Type: "qemu", Status: "running", IPAddresses: []string{"192.168.50.20"}},
			},
		})
		records := truenas.NewLiveProviderForConnection(nil, "conn-ip").RecordsFromSnapshot(makeTrueNASSystemSnapshot("truenas.local", trueNASAt, 32, 2, 26, false))
		registry.IngestRecords(unifiedresources.SourceTrueNAS, records)

		mon := &Monitor{
			state:         models.NewState(),
			resourceStore: unifiedresources.NewMonitorAdapter(registry),
			supplementalProviders: map[unifiedresources.DataSource]MonitorSupplementalRecordsProvider{
				unifiedresources.SourceTrueNAS: newTestTrueNASPollerWithHosts(map[string]config.TrueNASInstance{
					"conn-ip": {ID: "conn-ip", Host: "https://192.168.50.10"},
				}),
			},
		}
		prev := mon.previousGuestContextForInstance("pve-a")
		if got := prev.hostAgentsByVMID[vmA].Memory; got.Observation.Source != "truenas" || got.Cache != 26*giB {
			t.Fatalf("expected unique configured IP to match VM %q: %+v", vmA, got)
		}
	})
}
