package unifiedresources

import (
	"testing"
	"time"

	"github.com/rcourtman/pulse-go-rewrite/internal/models"
)

func TestRegistryProjectsAgentLibvirtDomainsAsVMResources(t *testing.T) {
	t.Parallel()
	now := time.Now().UTC()
	host := models.Host{
		ID:       "host-1",
		Hostname: "kvm-host",
		Status:   "online",
		LastSeen: now,
		Libvirt: &models.HostLibvirtInventory{Domains: []models.HostLibvirtDomain{{
			ID:                 "domain-a",
			Name:               "app",
			State:              "running",
			VCPUs:              4,
			CPUUsagePercent:    12.5,
			CPUUsageValid:      true,
			MemoryCurrentBytes: 2 << 30,
			MemoryMaximumBytes: 4 << 30,
			NetworkInRate:      100,
			NetworkOutRate:     200,
			DiskReadRate:       300,
			DiskWriteRate:      400,
			IORatesValid:       true,
		}}},
	}

	registry := NewRegistry(nil)
	registry.IngestSnapshot(models.StateSnapshot{Hosts: []models.Host{host}})
	vms := registry.ListByType(ResourceTypeVM)
	if len(vms) != 1 {
		t.Fatalf("VM resources = %d, want 1: %+v", len(vms), vms)
	}
	vm := vms[0]
	if vm.Name != "app" ||
		vm.Technology != "libvirt" ||
		vm.Status != StatusOnline ||
		vm.VirtualMachine == nil ||
		vm.VirtualMachine.VCPUs != 4 ||
		vm.VirtualMachine.RuntimeState != "running" {
		t.Fatalf("VM resource = %+v", vm)
	}
	if vm.ParentID == nil || *vm.ParentID == "" {
		t.Fatalf("VM parent = %+v, want host resource", vm.ParentID)
	}
	if vm.Metrics == nil ||
		vm.Metrics.CPU == nil ||
		vm.Metrics.CPU.Percent != 12.5 ||
		vm.Metrics.Memory == nil ||
		vm.Metrics.Memory.Percent != 50 ||
		vm.Metrics.NetIn == nil ||
		vm.Metrics.NetIn.Value != 100 {
		t.Fatalf("VM metrics = %+v", vm.Metrics)
	}
	wantMetricID := "host-1:libvirt:domain-a"
	metricsTarget := BuildMetricsTargetForRegistry(registry, vm.ID)
	if metricsTarget == nil ||
		metricsTarget.ResourceType != "vm" ||
		metricsTarget.ResourceID != wantMetricID {
		t.Fatalf("metrics target = %+v, want vm/%s", metricsTarget, wantMetricID)
	}
}

func TestLibvirtResourceStatusMapping(t *testing.T) {
	t.Parallel()
	tests := map[string]ResourceStatus{
		"running":       StatusOnline,
		"blocked":       StatusOnline,
		"shutoff":       StatusOffline,
		"paused":        StatusWarning,
		"shutting-down": StatusWarning,
		"crashed":       StatusWarning,
		"suspended":     StatusWarning,
		"unknown":       StatusUnknown,
	}
	for state, want := range tests {
		if got := libvirtResourceStatus(state); got != want {
			t.Errorf("libvirtResourceStatus(%q) = %q, want %q", state, got, want)
		}
	}
}

func TestLibvirtMemoryPrefersBalloonUsableAndZerosShutoff(t *testing.T) {
	t.Parallel()
	now := time.Now().UTC()
	host := models.Host{
		ID:       "host-tower",
		Hostname: "Tower",
		Status:   "online",
		LastSeen: now,
		Libvirt: &models.HostLibvirtInventory{Domains: []models.HostLibvirtDomain{
			{
				ID:                   "domain-running",
				Name:                 "pulse-dev",
				State:                "running",
				VCPUs:                8,
				MemoryCurrentBytes:   20 << 30,
				MemoryMaximumBytes:   20 << 30,
				MemoryAvailableBytes: 20 << 30,
				MemoryUsableBytes:    15 << 30,
				MemoryUnusedBytes:    18 << 30,
			},
			{
				ID:                 "domain-shutoff",
				Name:               "win11",
				State:              "shutoff",
				VCPUs:              4,
				MemoryCurrentBytes: 16 << 30,
				MemoryMaximumBytes: 16 << 30,
			},
		}},
	}

	registry := NewRegistry(nil)
	registry.IngestSnapshot(models.StateSnapshot{Hosts: []models.Host{host}})
	byName := make(map[string]Resource)
	for _, vm := range registry.ListByType(ResourceTypeVM) {
		byName[vm.Name] = vm
	}

	running := byName["pulse-dev"]
	if running.Metrics == nil || running.Metrics.Memory == nil {
		t.Fatalf("running VM missing memory metric: %+v", running)
	}
	if running.Metrics.Memory.Percent != 25 || *running.Metrics.Memory.Used != 5<<30 || *running.Metrics.Memory.Total != 20<<30 {
		t.Fatalf("running VM memory = %+v, want 5 GiB / 20 GiB (25%%)", running.Metrics.Memory)
	}

	shutoff := byName["win11"]
	if shutoff.Metrics == nil || shutoff.Metrics.Memory == nil {
		t.Fatalf("shutoff VM missing memory metric: %+v", shutoff)
	}
	if shutoff.Metrics.Memory.Percent != 0 || *shutoff.Metrics.Memory.Used != 0 || *shutoff.Metrics.Memory.Total != 16<<30 {
		t.Fatalf("shutoff VM memory = %+v, want 0 / 16 GiB (0%%)", shutoff.Metrics.Memory)
	}
	if shutoff.Metrics.Memory.Observation.State != "unavailable" || shutoff.Metrics.Memory.Observation.Source != "powered-off" {
		t.Fatalf("shutoff VM observation = %+v, want unavailable/powered-off", shutoff.Metrics.Memory.Observation)
	}
}

func TestLibvirtMemoryFallsBackToRSSWhenBalloonIsStaleAndSetsObservation(t *testing.T) {
	t.Parallel()
	now := time.Date(2026, 12, 9, 11, 0, 0, 0, time.UTC)
	host := models.Host{
		ID:       "host-tower",
		Hostname: "Tower",
		Status:   "online",
		LastSeen: now,
		Libvirt: &models.HostLibvirtInventory{
			CollectedAt: now,
			Domains: []models.HostLibvirtDomain{
				{
					ID:                      "domain-stale",
					Name:                    "pulse-dev",
					State:                   "running",
					VCPUs:                   8,
					MemoryCurrentBytes:      20 << 30,
					MemoryMaximumBytes:      20 << 30,
					MemoryAvailableBytes:    19 << 30,
					MemoryUsableBytes:       (19 << 30) - (281 << 20),
					MemoryRSSBytes:          (20 << 30) + (7 << 20), // slight QEMU overhead clamped to max
					MemoryBalloonLastUpdate: now.Add(-4 * 24 * time.Hour).Unix(),
				},
				{
					ID:                      "domain-fresh",
					Name:                    "live-guest",
					State:                   "running",
					VCPUs:                   4,
					MemoryCurrentBytes:      16 << 30,
					MemoryMaximumBytes:      16 << 30,
					MemoryAvailableBytes:    16 << 30,
					MemoryUsableBytes:       12 << 30,
					MemoryRSSBytes:          15 << 30,
					MemoryBalloonLastUpdate: now.Add(-10 * time.Second).Unix(),
				},
				{
					ID:                 "domain-alloc",
					Name:               "alloc-only",
					State:              "running",
					VCPUs:              2,
					MemoryCurrentBytes: 4 << 30,
					MemoryMaximumBytes: 8 << 30,
				},
			},
		},
	}

	registry := NewRegistry(nil)
	registry.IngestSnapshot(models.StateSnapshot{Hosts: []models.Host{host}})
	byName := make(map[string]Resource)
	for _, vm := range registry.ListByType(ResourceTypeVM) {
		byName[vm.Name] = vm
	}

	stale := byName["pulse-dev"]
	if stale.Metrics == nil || stale.Metrics.Memory == nil {
		t.Fatalf("stale VM missing memory: %+v", stale)
	}
	if *stale.Metrics.Memory.Used != 20<<30 || *stale.Metrics.Memory.Total != 20<<30 || stale.Metrics.Memory.Percent != 100 {
		t.Fatalf("stale VM memory = %+v, want clamped 20 GiB / 20 GiB (100%%)", stale.Metrics.Memory)
	}
	if stale.Metrics.Memory.Observation.State != "current" || stale.Metrics.Memory.Observation.Source != "libvirt-rss" {
		t.Fatalf("stale VM observation = %+v, want current/libvirt-rss", stale.Metrics.Memory.Observation)
	}
	staleEvidence := GuestMemoryEvidenceForResource(&stale, now)
	if !staleEvidence.MayIncludeCache || staleEvidence.PressureKnown {
		t.Fatalf("stale VM evidence = %+v, want MayIncludeCache=true, PressureKnown=false", staleEvidence)
	}

	fresh := byName["live-guest"]
	if fresh.Metrics == nil || fresh.Metrics.Memory == nil {
		t.Fatalf("fresh VM missing memory: %+v", fresh)
	}
	if *fresh.Metrics.Memory.Used != 4<<30 || *fresh.Metrics.Memory.Total != 16<<30 || fresh.Metrics.Memory.Percent != 25 {
		t.Fatalf("fresh VM memory = %+v, want 4 GiB / 16 GiB (25%%)", fresh.Metrics.Memory)
	}
	if fresh.Metrics.Memory.Observation.State != "current" || fresh.Metrics.Memory.Observation.Source != "libvirt-balloon" {
		t.Fatalf("fresh VM observation = %+v, want current/libvirt-balloon", fresh.Metrics.Memory.Observation)
	}
	freshEvidence := GuestMemoryEvidenceForResource(&fresh, now)
	if freshEvidence.MayIncludeCache || !freshEvidence.PressureKnown {
		t.Fatalf("fresh VM evidence = %+v, want MayIncludeCache=false, PressureKnown=true", freshEvidence)
	}

	alloc := byName["alloc-only"]
	if alloc.Metrics == nil || alloc.Metrics.Memory == nil {
		t.Fatalf("alloc VM missing memory: %+v", alloc)
	}
	if *alloc.Metrics.Memory.Used != 4<<30 || *alloc.Metrics.Memory.Total != 8<<30 || alloc.Metrics.Memory.Percent != 50 {
		t.Fatalf("alloc VM memory = %+v, want 4 GiB / 8 GiB (50%%)", alloc.Metrics.Memory)
	}
	if alloc.Metrics.Memory.Observation.Source != "libvirt-allocation" {
		t.Fatalf("alloc VM observation = %+v, want libvirt-allocation", alloc.Metrics.Memory.Observation)
	}
	allocEvidence := GuestMemoryEvidenceForResource(&alloc, now)
	if !allocEvidence.MayIncludeCache || allocEvidence.PressureKnown {
		t.Fatalf("alloc VM evidence = %+v, want MayIncludeCache=true, PressureKnown=false", allocEvidence)
	}
}
