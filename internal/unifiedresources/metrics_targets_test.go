package unifiedresources

import (
	"testing"

	"github.com/rcourtman/pulse-go-rewrite/internal/mockruntime"
	"github.com/rcourtman/pulse-go-rewrite/internal/models"
)

func TestBuildMetricsTarget_UsesWrittenStoreCoordinatesForInfrastructureFamilies(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name          string
		resource      Resource
		sourceTargets []SourceTarget
		wantID        string
		wantType      string
	}{
		{
			name: "proxmox infrastructure node",
			resource: Resource{
				Type: ResourceTypeAgent,
			},
			sourceTargets: []SourceTarget{{
				Source:   SourceProxmox,
				SourceID: "pve-node-1",
			}},
			wantID:   "pve-node-1",
			wantType: "node",
		},
		{
			name: "vmware host",
			resource: Resource{
				Type: ResourceTypeAgent,
			},
			sourceTargets: []SourceTarget{{
				Source:   SourceVMware,
				SourceID: "vc-1:host:host-101",
			}},
			wantID: "vc-1:host:host-101",
		},
		{
			name: "pbs instance",
			resource: Resource{
				Type: ResourceTypePBS,
			},
			sourceTargets: []SourceTarget{{
				Source:   SourcePBS,
				SourceID: "pbs-1",
			}},
			wantID: "pbs-1",
		},
		{
			name: "pmg instance",
			resource: Resource{
				Type: ResourceTypePMG,
			},
			sourceTargets: []SourceTarget{{
				Source:   SourcePMG,
				SourceID: "pmg-1",
			}},
			wantID: "pmg-1",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			target := BuildMetricsTarget(tt.resource, tt.sourceTargets)
			if target == nil {
				t.Fatal("BuildMetricsTarget() returned nil")
			}
			wantType := tt.wantType
			if wantType == "" {
				wantType = "agent"
			}
			if target.ResourceType != wantType {
				t.Fatalf("ResourceType = %q, want %q", target.ResourceType, wantType)
			}
			if target.ResourceID != tt.wantID {
				t.Fatalf("ResourceID = %q, want %q", target.ResourceID, tt.wantID)
			}
		})
	}
}

func TestBuildMetricsTarget_AgentSourceWinsForMergedHostResources(t *testing.T) {
	t.Parallel()
	// Real-mode agent metrics are stored under the host agent ID (the
	// monitor_agents.go writer keys "agent" rows by host.ID, which is also
	// the SourceAgent ingest key). A host that is simultaneously a Proxmox
	// node (or VMware host) must still resolve its metrics target to the
	// agent key, or store readers query an ID nothing writes.
	target := BuildMetricsTarget(
		Resource{Type: ResourceTypeAgent},
		[]SourceTarget{
			{Source: SourceProxmox, SourceID: "homelab-delly"},
			{Source: SourceVMware, SourceID: "vc-1:host:host-101"},
			{Source: SourceAgent, SourceID: "7d465a78-80b8-4255-999c-88224ae57b4f"},
		},
	)
	if target == nil {
		t.Fatal("BuildMetricsTarget() returned nil")
	}
	if target.ResourceType != "agent" {
		t.Fatalf("ResourceType = %q, want agent", target.ResourceType)
	}
	if target.ResourceID != "7d465a78-80b8-4255-999c-88224ae57b4f" {
		t.Fatalf("ResourceID = %q, want the agent source ID (the metrics-store write key)", target.ResourceID)
	}
}

func TestMetricsFromUnraidDiskCapacityUsesNativeCapacityFields(t *testing.T) {
	t.Parallel()
	metrics := metricsFromUnraidDiskCapacity(1_000, 650, 65)
	if metrics == nil || metrics.Disk == nil {
		t.Fatal("expected disk metrics from native Unraid capacity")
	}
	if metrics.Disk.Total == nil || *metrics.Disk.Total != 1_000 {
		t.Fatalf("disk total = %#v, want 1000", metrics.Disk.Total)
	}
	if metrics.Disk.Used == nil || *metrics.Disk.Used != 650 {
		t.Fatalf("disk used = %#v, want 650", metrics.Disk.Used)
	}
	if metrics.Disk.Percent != 65 || metrics.Disk.Source != SourceAgent {
		t.Fatalf("unexpected disk metric projection: %+v", metrics.Disk)
	}
}

func TestBuildMetricsTarget_CanonicalizesSourceIDWhitespace(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name          string
		resource      Resource
		sourceTargets []SourceTarget
		wantType      string
		wantID        string
	}{
		{
			name: "agent target",
			resource: Resource{
				Type: ResourceTypeAgent,
			},
			sourceTargets: []SourceTarget{{
				Source:   SourceAgent,
				SourceID: " host-1 ",
			}},
			wantType: "agent",
			wantID:   "host-1",
		},
		{
			name: "docker host target",
			resource: Resource{
				Type: ResourceTypeAgent,
			},
			sourceTargets: []SourceTarget{{
				Source:   SourceDocker,
				SourceID: " docker-runtime-1 ",
			}},
			wantType: "docker-host",
			wantID:   "docker-runtime-1",
		},
		{
			name: "kubernetes pod target",
			resource: Resource{
				Type: ResourceTypePod,
			},
			sourceTargets: []SourceTarget{{
				Source:   SourceK8s,
				SourceID: " cluster-1:pod:pod-1 ",
			}},
			wantType: string(ResourceTypePod),
			wantID:   "k8s:cluster-1:pod:pod-1",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			target := BuildMetricsTarget(tt.resource, tt.sourceTargets)
			if target == nil {
				t.Fatal("BuildMetricsTarget() returned nil")
			}
			if target.ResourceType != tt.wantType {
				t.Fatalf("ResourceType = %q, want %q", target.ResourceType, tt.wantType)
			}
			if target.ResourceID != tt.wantID {
				t.Fatalf("ResourceID = %q, want %q", target.ResourceID, tt.wantID)
			}
		})
	}
}

// A container ID is only what its Docker host reports, so the target has to
// carry the host: the bare ID would hand every host reporting that ID the
// same series. The writer records under the same key.
func TestBuildMetricsTarget_DockerAppContainerIsScopedToItsHost(t *testing.T) {
	t.Parallel()
	const hostID = "proxmox-lxc-docker:pve-a:node-a:105"
	target := BuildMetricsTarget(
		Resource{
			Type: ResourceTypeAppContainer,
			Docker: &DockerData{
				HostSourceID: hostID,
				ContainerID:  "frigate",
			},
		},
		[]SourceTarget{{
			Source:   SourceDocker,
			SourceID: dockerContainerSourceID(models.DockerHost{ID: hostID}, models.DockerContainer{ID: "frigate"}),
		}},
	)

	if target == nil {
		t.Fatal("BuildMetricsTarget() returned nil")
	}
	if target.ResourceType != "app-container" {
		t.Fatalf("ResourceType = %q, want app-container", target.ResourceType)
	}
	if want := DockerContainerMetricID(hostID, "frigate"); target.ResourceID != want || want == "frigate" {
		t.Fatalf("ResourceID = %q, want host-scoped metric ID %q", target.ResourceID, want)
	}
	if other := DockerContainerMetricID("other-host", "frigate"); other == target.ResourceID {
		t.Fatalf("two hosts reporting one container ID share metric ID %q", other)
	}
}

func TestBuildMetricsTarget_UsesCanonicalTargetsForVMwareWorkloadAndStorage(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name          string
		resource      Resource
		sourceTargets []SourceTarget
		wantType      string
		wantID        string
	}{
		{
			name: "vmware vm",
			resource: Resource{
				Type: ResourceTypeVM,
			},
			sourceTargets: []SourceTarget{{
				Source:   SourceVMware,
				SourceID: "vc-1:vm:vm-201",
			}},
			wantType: "vm",
			wantID:   "vc-1:vm:vm-201",
		},
		{
			name: "vmware datastore",
			resource: Resource{
				Type: ResourceTypeStorage,
			},
			sourceTargets: []SourceTarget{{
				Source:   SourceVMware,
				SourceID: "vc-1:datastore:datastore-11",
			}},
			wantType: "storage",
			wantID:   "vc-1:datastore:datastore-11",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			target := BuildMetricsTarget(tt.resource, tt.sourceTargets)
			if target == nil {
				t.Fatal("BuildMetricsTarget() returned nil")
			}
			if target.ResourceType != tt.wantType {
				t.Fatalf("ResourceType = %q, want %q", target.ResourceType, tt.wantType)
			}
			if target.ResourceID != tt.wantID {
				t.Fatalf("ResourceID = %q, want %q", target.ResourceID, tt.wantID)
			}
		})
	}
}

func TestBuildMetricsTarget_RejectsEmptyCanonicalSourceID(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name          string
		resource      Resource
		sourceTargets []SourceTarget
	}{
		{
			name: "agent target with whitespace-only source id",
			resource: Resource{
				Type: ResourceTypeAgent,
			},
			sourceTargets: []SourceTarget{{
				Source:   SourceAgent,
				SourceID: "   ",
			}},
		},
		{
			name: "kubernetes pod target with empty source id",
			resource: Resource{
				Type: ResourceTypePod,
			},
			sourceTargets: []SourceTarget{{
				Source:   SourceK8s,
				SourceID: "",
			}},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			target := BuildMetricsTarget(tt.resource, tt.sourceTargets)
			if target != nil {
				t.Fatalf("expected nil metrics target for empty canonical source id, got %+v", target)
			}
		})
	}
}

func TestBuildMetricsTarget_UsesCanonicalKubernetesTargets(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name          string
		resource      Resource
		sourceTargets []SourceTarget
		wantType      string
		wantID        string
	}{
		{
			name:     "kubernetes cluster",
			resource: Resource{Type: ResourceTypeK8sCluster},
			sourceTargets: []SourceTarget{{
				Source:   SourceK8s,
				SourceID: " cluster-1 ",
			}},
			wantType: string(ResourceTypeK8sCluster),
			wantID:   "cluster-1",
		},
		{
			name:     "kubernetes node",
			resource: Resource{Type: ResourceTypeK8sNode},
			sourceTargets: []SourceTarget{{
				Source:   SourceK8s,
				SourceID: " cluster-1:node:node-1 ",
			}},
			wantType: string(ResourceTypeK8sNode),
			wantID:   "cluster-1:node:node-1",
		},
		{
			name:     "kubernetes deployment",
			resource: Resource{Type: ResourceTypeK8sDeployment},
			sourceTargets: []SourceTarget{{
				Source:   SourceK8s,
				SourceID: " cluster-1:deployment:default/api ",
			}},
			wantType: string(ResourceTypeK8sDeployment),
			wantID:   "cluster-1:deployment:default/api",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			target := BuildMetricsTarget(tt.resource, tt.sourceTargets)
			if target == nil {
				t.Fatal("BuildMetricsTarget() returned nil")
			}
			if target.ResourceType != tt.wantType {
				t.Fatalf("ResourceType = %q, want %q", target.ResourceType, tt.wantType)
			}
			if target.ResourceID != tt.wantID {
				t.Fatalf("ResourceID = %q, want %q", target.ResourceID, tt.wantID)
			}
		})
	}
}

func TestBuildMetricsTarget_UsesCanonicalPhysicalDiskMetricIDForTrueNAS(t *testing.T) {
	t.Parallel()
	target := BuildMetricsTarget(
		Resource{
			Type: ResourceTypePhysicalDisk,
			PhysicalDisk: &PhysicalDiskMeta{
				Serial: "SER-TRUE-1",
			},
		},
		[]SourceTarget{{
			Source:   SourceTrueNAS,
			SourceID: "disk:sda",
		}},
	)
	if target == nil {
		t.Fatal("BuildMetricsTarget() returned nil")
	}
	if target.ResourceType != "disk" {
		t.Fatalf("ResourceType = %q, want disk", target.ResourceType)
	}
	if target.ResourceID != "SER-TRUE-1" {
		t.Fatalf("ResourceID = %q, want SER-TRUE-1", target.ResourceID)
	}
}

func TestBuildMetricsTarget_AgentSourceWinsForPhysicalDiskMetrics(t *testing.T) {
	t.Parallel()
	// When a Proxmox node has an agent, the agent writes SMART/temperature
	// metrics under its own disk source ID. The metrics target must resolve
	// to the agent source ID, not the Proxmox source ID, or store readers
	// query a key nothing writes and disk metrics appear empty (#1487).
	// Without a serial, the source-specific fallback ID differs between
	// sources, so source priority determines which key is returned.
	target := BuildMetricsTarget(
		Resource{
			Type: ResourceTypePhysicalDisk,
			PhysicalDisk: &PhysicalDiskMeta{
				DiskType: "nvme",
			},
		},
		[]SourceTarget{
			{Source: SourceProxmox, SourceID: "pve-node:nvme0n1"},
			{Source: SourceAgent, SourceID: "agent-uuid:nvme0n1"},
		},
	)
	if target == nil {
		t.Fatal("BuildMetricsTarget() returned nil")
	}
	if target.ResourceType != "disk" {
		t.Fatalf("ResourceType = %q, want disk", target.ResourceType)
	}
	if target.ResourceID != "agent-uuid:nvme0n1" {
		t.Fatalf("ResourceID = %q, want agent-uuid:nvme0n1 (agent source must win for physical disk SMART metrics)", target.ResourceID)
	}
}

// An agent disk's source ID carries its host while its metrics are written
// under its serial or WWN, so a disk only the agent reports must resolve the
// writer's key from its host-scoped source target. Without hardware identity
// the source ID is the writer's key.
func TestBuildMetricsTarget_AgentOnlyPhysicalDiskReadsTheWritersKey(t *testing.T) {
	t.Parallel()
	host := models.Host{ID: "agent-uuid", Hostname: "tower"}
	for _, disk := range []models.HostDiskSMART{
		{Device: "sda", Serial: "WD-WCC4N0000001", WWN: "5000c500a1b2c3d4"},
		{Device: "sdb", WWN: "5000c500a1b2c3d5"},
		{Device: "sdc"},
	} {
		resource, _ := resourceFromHostSMARTDisk(host, disk)
		sourceID := HostSMARTDiskSourceID(host, disk)
		target := BuildMetricsTarget(resource, []SourceTarget{{Source: SourceAgent, SourceID: sourceID}})
		if target == nil {
			t.Fatalf("%s: BuildMetricsTarget() returned nil for agent source %q", disk.Device, sourceID)
		}
		if want := HostSMARTDiskMetricID(host, disk); target.ResourceType != "disk" || target.ResourceID != want {
			t.Fatalf("%s: metrics target = %+v, want disk/%s", disk.Device, *target, want)
		}
	}
}

func TestBuildMetricsTarget_PhysicalDiskSerialWinsOverAllSources(t *testing.T) {
	t.Parallel()
	// When the disk has a serial number, it becomes the metric ID
	// regardless of source, so the priority order doesn't matter.
	target := BuildMetricsTarget(
		Resource{
			Type: ResourceTypePhysicalDisk,
			PhysicalDisk: &PhysicalDiskMeta{
				Serial: "SAMSUNG-SSD-870-500GB",
			},
		},
		[]SourceTarget{
			{Source: SourceProxmox, SourceID: "pve-node:sda"},
			{Source: SourceAgent, SourceID: "agent-uuid:sda"},
		},
	)
	if target == nil {
		t.Fatal("BuildMetricsTarget() returned nil")
	}
	if target.ResourceID != "SAMSUNG-SSD-870-500GB" {
		t.Fatalf("ResourceID = %q, want SAMSUNG-SSD-870-500GB (serial should be used as canonical ID)", target.ResourceID)
	}
}

func TestBuildMetricsTarget_UsesCanonicalAppMetricIDForTrueNAS(t *testing.T) {
	t.Parallel()
	target := BuildMetricsTarget(
		Resource{
			Type: ResourceTypeAppContainer,
		},
		[]SourceTarget{{
			Source:   SourceTrueNAS,
			SourceID: " app:nextcloud ",
		}},
	)
	if target == nil {
		t.Fatal("BuildMetricsTarget() returned nil")
	}
	if target.ResourceType != "app-container" {
		t.Fatalf("ResourceType = %q, want app-container", target.ResourceType)
	}
	if target.ResourceID != "nextcloud" {
		t.Fatalf("ResourceID = %q, want nextcloud", target.ResourceID)
	}
}

func TestBuildMetricsTarget_UsesCanonicalAgentMetricIDForTrueNAS(t *testing.T) {
	t.Parallel()
	target := BuildMetricsTarget(
		Resource{
			Type: ResourceTypeAgent,
		},
		[]SourceTarget{{
			Source:   SourceTrueNAS,
			SourceID: " system:truenas-main ",
		}},
	)
	if target == nil {
		t.Fatal("BuildMetricsTarget() returned nil")
	}
	if target.ResourceType != "agent" {
		t.Fatalf("ResourceType = %q, want agent", target.ResourceType)
	}
	if target.ResourceID != "truenas-main" {
		t.Fatalf("ResourceID = %q, want truenas-main", target.ResourceID)
	}
}

func TestBuildMetricsTarget_UsesAgentSourceIDForLibvirtVM(t *testing.T) {
	t.Parallel()
	target := BuildMetricsTarget(
		Resource{Type: ResourceTypeVM, Technology: "libvirt"},
		[]SourceTarget{{
			Source:   SourceAgent,
			SourceID: " host-1:libvirt:domain-a ",
		}},
	)
	if target == nil {
		t.Fatal("BuildMetricsTarget() returned nil")
	}
	if target.ResourceType != "vm" || target.ResourceID != "host-1:libvirt:domain-a" {
		t.Fatalf("libvirt metrics target = %+v", target)
	}
}

func TestBuildMetricsTarget_UsesCanonicalVMMetricIDForTrueNAS(t *testing.T) {
	t.Parallel()
	target := BuildMetricsTarget(
		Resource{
			Type: ResourceTypeVM,
		},
		[]SourceTarget{{
			Source:   SourceTrueNAS,
			SourceID: " vm:42 ",
		}},
	)
	if target == nil {
		t.Fatal("BuildMetricsTarget() returned nil")
	}
	if target.ResourceType != "vm" {
		t.Fatalf("ResourceType = %q, want vm", target.ResourceType)
	}
	if target.ResourceID != "42" {
		t.Fatalf("ResourceID = %q, want 42", target.ResourceID)
	}
}

func TestMetricsFromKubernetesDeployment_NilOutsideMockMode(t *testing.T) {
	mockruntime.SetEnabled(false)
	got := metricsFromKubernetesDeployment(
		models.KubernetesCluster{ID: "c1", Name: "prod"},
		models.KubernetesDeployment{Name: "frontend", DesiredReplicas: 2, ReadyReplicas: 2},
	)
	if got != nil {
		t.Fatalf("expected nil metrics when mock mode is disabled, got %+v", got)
	}
}

func TestMetricsFromKubernetesDeployment_SyntheticUnderMockMode(t *testing.T) {
	mockruntime.SetEnabled(true)
	t.Cleanup(func() { mockruntime.SetEnabled(false) })

	healthy := metricsFromKubernetesDeployment(
		models.KubernetesCluster{ID: "c1", Name: "prod"},
		models.KubernetesDeployment{Name: "checkout", UID: "u1", DesiredReplicas: 3, ReadyReplicas: 3, AvailableReplicas: 3},
	)
	if healthy == nil || healthy.CPU == nil || healthy.Memory == nil {
		t.Fatalf("expected synthetic metrics for healthy deployment, got %+v", healthy)
	}

	degraded := metricsFromKubernetesDeployment(
		models.KubernetesCluster{ID: "c1", Name: "prod"},
		models.KubernetesDeployment{Name: "checkout", UID: "u1", DesiredReplicas: 3, ReadyReplicas: 1, AvailableReplicas: 1},
	)
	if degraded == nil || degraded.CPU == nil {
		t.Fatalf("expected synthetic metrics for degraded deployment, got %+v", degraded)
	}
	if degraded.CPU.Percent <= healthy.CPU.Percent {
		t.Fatalf("expected degraded deployment CPU (%.1f) to exceed healthy CPU (%.1f)", degraded.CPU.Percent, healthy.CPU.Percent)
	}
}
