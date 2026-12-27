package unifiedresources

import (
	"encoding/json"
	"math"
	"strings"
	"testing"
	"time"

	"github.com/rcourtman/pulse-go-rewrite/internal/models"
)

func TestPercentFromCPUUsageKeepsOverflowEncodable(t *testing.T) {
	t.Parallel()
	for _, usage := range []float64{-1e308, -math.MaxFloat64, math.Inf(-1), math.Inf(1), math.NaN()} {
		got := percentFromCPUUsage(usage)
		if math.IsNaN(got) || math.IsInf(got, 0) {
			t.Fatalf("usage %v produced non-finite value %v", usage, got)
		}
		if _, err := json.Marshal(got); err != nil {
			t.Fatalf("usage %v is not JSON encodable: %v", usage, err)
		}
	}
	if got := percentFromCPUUsage(0.25); got != 25 {
		t.Fatalf("ratio was not scaled to percent: %v", got)
	}
	if got := percentFromCPUUsage(42); got != 42 {
		t.Fatalf("percent was not retained: %v", got)
	}
}

func TestMetricsFromDockerContainerDistinguishesAbsentAndIdleIO(t *testing.T) {
	t.Parallel()
	for _, value := range []float64{0, 123, -1, math.NaN(), math.Inf(1)} {
		ct := models.DockerContainer{BlockIO: &models.DockerContainerBlockIO{ReadRateBytesPerSecond: &value, WriteRateBytesPerSecond: &value}}
		got := metricsFromDockerContainer(ct)
		valid := value >= 0 && !math.IsInf(value, 0)
		if valid {
			if got.DiskRead == nil || got.DiskWrite == nil || got.DiskRead.Value != value || got.DiskWrite.Value != value {
				t.Fatalf("lost measured rate %v: %+v", value, got)
			}
		} else if got.DiskRead != nil || got.DiskWrite != nil {
			t.Fatalf("invalid rate %v became observation: %+v", value, got)
		}
	}
	for _, io := range []*models.DockerContainerBlockIO{nil, {ReadBytes: 5000, WriteBytes: 7000}} {
		got := metricsFromDockerContainer(models.DockerContainer{BlockIO: io})
		if got.DiskRead != nil || got.DiskWrite != nil {
			t.Fatalf("absent rates became observations: %+v", got)
		}
	}
}

func TestMetricsFromDockerHostIncludesIORates(t *testing.T) {
	t.Parallel()
	host := models.DockerHost{
		CPUUsage:      12.5,
		NetInRate:     2048,
		NetOutRate:    4096,
		DiskReadRate:  8192,
		DiskWriteRate: 16384,
		Memory:        models.Memory{Total: 8, Used: 4, Usage: 50},
		Disks:         []models.Disk{{Total: 10, Used: 2, Usage: 20}},
	}

	metrics := metricsFromDockerHost(host)
	if metrics.NetIn == nil || metrics.NetIn.Value != host.NetInRate {
		t.Fatalf("expected netIn=%v, got %+v", host.NetInRate, metrics.NetIn)
	}
	if metrics.NetOut == nil || metrics.NetOut.Value != host.NetOutRate {
		t.Fatalf("expected netOut=%v, got %+v", host.NetOutRate, metrics.NetOut)
	}
	if metrics.DiskRead == nil || metrics.DiskRead.Value != host.DiskReadRate {
		t.Fatalf("expected diskRead=%v, got %+v", host.DiskReadRate, metrics.DiskRead)
	}
	if metrics.DiskWrite == nil || metrics.DiskWrite.Value != host.DiskWriteRate {
		t.Fatalf("expected diskWrite=%v, got %+v", host.DiskWriteRate, metrics.DiskWrite)
	}
}

func TestProxmoxGuestMetricsDistinguishValidZeroFromUnknown(t *testing.T) {
	t.Parallel()
	validZero := metricsFromVMInto(&models.VM{
		Status: "running",
		IORateValidity: models.IORateValidity{
			Explicit:   true,
			DiskRead:   true,
			DiskWrite:  true,
			NetworkIn:  true,
			NetworkOut: true,
		},
	}, nil)
	if validZero.DiskRead == nil || validZero.DiskRead.Value != 0 ||
		validZero.DiskWrite == nil || validZero.NetIn == nil || validZero.NetOut == nil {
		t.Fatalf("valid zero rates were not projected: %+v", validZero)
	}

	unknown := metricsFromVMInto(&models.VM{
		Status:         "running",
		IORateValidity: models.IORateValidity{Explicit: true},
	}, nil)
	if unknown.DiskRead != nil || unknown.DiskWrite != nil || unknown.NetIn != nil || unknown.NetOut != nil {
		t.Fatalf("unknown rates were projected as measurements: %+v", unknown)
	}
}

func TestUnavailableMemoryDoesNotProjectOrOverwriteTrustedCrossSourceMetric(t *testing.T) {
	t.Parallel()
	unavailable := models.UnavailableMemory(8 * 1024 * 1024 * 1024)

	for name, metrics := range map[string]*ResourceMetrics{
		"proxmox-node": metricsFromProxmoxNode(models.Node{Memory: unavailable}),
		"proxmox-vm":   metricsFromVMInto(&models.VM{Memory: unavailable}, nil),
		"proxmox-lxc":  metricsFromContainerInto(&models.Container{Memory: unavailable}, nil),
		"agent-host":   metricsFromHost(models.Host{Memory: unavailable}),
		"docker-host":  metricsFromDockerHost(models.DockerHost{Memory: unavailable}),
	} {
		t.Run(name, func(t *testing.T) {
			if metrics.Memory != nil {
				t.Fatalf("Memory = %+v, want nil for unavailable usage", metrics.Memory)
			}
		})
	}

	trustedTotal := int64(8 * 1024 * 1024 * 1024)
	trustedUsed := int64(4 * 1024 * 1024 * 1024)
	trusted := &ResourceMetrics{
		Memory: &MetricValue{
			Used:    &trustedUsed,
			Total:   &trustedTotal,
			Percent: 50,
			Source:  SourceAgent,
		},
	}
	merged := mergeMetrics(
		&Resource{Type: ResourceTypeVM, Proxmox: &ProxmoxData{VMID: 1501}},
		trusted,
		metricsFromVMInto(&models.VM{Memory: unavailable}, nil),
		SourceProxmox,
		time.Now().UTC(),
		nil,
		nil,
	)
	if merged.Memory == nil || merged.Memory.Percent != 50 || merged.Memory.Source != SourceAgent {
		t.Fatalf("merged memory = %+v, want trusted agent metric preserved", merged.Memory)
	}

	resource, _ := resourceFromVM(models.VM{VMID: 1501, Memory: unavailable})
	if resource.Metrics == nil || resource.Metrics.Memory != nil {
		t.Fatalf("canonical metrics = %+v, want absent unavailable memory metric", resource.Metrics)
	}
	if resource.Proxmox == nil || resource.Proxmox.Memory == nil || !resource.Proxmox.Memory.UsageUnavailable {
		t.Fatalf("Proxmox memory fallback = %+v, want explicit unavailable capacity", resource.Proxmox)
	}

	for name, tc := range map[string]struct {
		source   DataSource
		resource *Resource
	}{
		"proxmox": {
			source:   SourceProxmox,
			resource: &Resource{Proxmox: &ProxmoxData{Memory: &unavailable}},
		},
		"agent": {
			source: SourceAgent,
			resource: &Resource{Agent: &AgentData{Memory: &AgentMemoryMeta{
				Total:            unavailable.Total,
				UsageUnavailable: true,
			}}},
		},
		"docker": {
			source: SourceDocker,
			resource: &Resource{Docker: &DockerData{Memory: &AgentMemoryMeta{
				Total:            unavailable.Total,
				UsageUnavailable: true,
			}}},
		},
	} {
		t.Run("same-source-"+name, func(t *testing.T) {
			sameSource := &ResourceMetrics{Memory: &MetricValue{Percent: 50, Source: tc.source}}
			cleared := clearUnavailableSourceMemoryMetric(sameSource, tc.resource, tc.source)
			if cleared.Memory != nil {
				t.Fatalf("Memory = %+v, want same-source stale value cleared", cleared.Memory)
			}
		})
	}

	dockerResource, _ := resourceFromDockerHost(models.DockerHost{Memory: unavailable})
	if dockerResource.Docker == nil || dockerResource.Docker.Memory == nil || !dockerResource.Docker.Memory.UsageUnavailable {
		t.Fatalf("Docker memory fallback = %+v, want explicit unavailable capacity", dockerResource.Docker)
	}
}

func TestMetricsFromHostKeepsReportedPercentValues(t *testing.T) {
	t.Parallel()
	host := models.Host{
		CPUUsage: 1,
		Memory:   models.Memory{Total: 1000, Used: 5, Usage: 0.5},
		Disks:    []models.Disk{{Total: 1000, Used: 2, Usage: 0.2}},
	}

	metrics := metricsFromHost(host)
	if metrics.CPU == nil || metrics.CPU.Percent != 1 {
		t.Fatalf("expected host cpu percent 1, got %+v", metrics.CPU)
	}
	if metrics.Memory == nil || metrics.Memory.Percent != 0.5 {
		t.Fatalf("expected host memory percent 0.5, got %+v", metrics.Memory)
	}
	if metrics.Disk == nil || metrics.Disk.Percent != 0.2 {
		t.Fatalf("expected host disk percent 0.2, got %+v", metrics.Disk)
	}
}

func TestMetricsFromDockerHostKeepsReportedPercentValues(t *testing.T) {
	t.Parallel()
	host := models.DockerHost{
		CPUUsage: 1,
		Memory:   models.Memory{Total: 1000, Used: 5, Usage: 0.5},
		Disks:    []models.Disk{{Total: 1000, Used: 2, Usage: 0.2}},
	}

	metrics := metricsFromDockerHost(host)
	if metrics.CPU == nil || metrics.CPU.Percent != 1 {
		t.Fatalf("expected docker host cpu percent 1, got %+v", metrics.CPU)
	}
	if metrics.Memory == nil || metrics.Memory.Percent != 0.5 {
		t.Fatalf("expected docker host memory percent 0.5, got %+v", metrics.Memory)
	}
	if metrics.Disk == nil || metrics.Disk.Percent != 0.2 {
		t.Fatalf("expected docker host disk percent 0.2, got %+v", metrics.Disk)
	}
}

func TestMetricsFromDockerContainerKeepsCapacityPercentValues(t *testing.T) {
	t.Parallel()
	container := models.DockerContainer{
		CPUPercent:    2,
		MemoryUsage:   5,
		MemoryLimit:   1000,
		MemoryPercent: 0.5,
	}

	metrics := metricsFromDockerContainer(container, 4)
	if metrics.CPU == nil || metrics.CPU.Percent != 0.5 || metrics.CPU.Value != 0.5 {
		t.Fatalf("expected docker container cpu percent 0.5, got %+v", metrics.CPU)
	}
	if metrics.Memory == nil || metrics.Memory.Percent != 0.5 {
		t.Fatalf("expected docker container memory percent 0.5, got %+v", metrics.Memory)
	}
}

func TestMetricsFromProxmoxGuestsNormalizesCPUOnceIndependentOfCoreCount(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		name  string
		cores int
	}{
		{name: "one-core", cores: 1},
		{name: "four-cores", cores: 4},
		{name: "eight-cores", cores: 8},
	} {
		t.Run("vm-"+tc.name, func(t *testing.T) {
			metrics := metricsFromVMInto(&models.VM{CPU: 0.0058, CPUs: tc.cores}, nil)
			if metrics.CPU == nil {
				t.Fatal("VM CPU metric is nil")
			}
			if metrics.CPU.Percent != 0.58 || metrics.CPU.Value != 0.58 || metrics.CPU.Source != SourceProxmox {
				t.Fatalf("VM CPU = %+v, want canonical proxmox percent 0.58", metrics.CPU)
			}
		})

		t.Run("lxc-"+tc.name, func(t *testing.T) {
			metrics := metricsFromContainerInto(&models.Container{CPU: 0.0058, CPUs: tc.cores}, nil)
			if metrics.CPU == nil {
				t.Fatal("LXC CPU metric is nil")
			}
			if metrics.CPU.Percent != 0.58 || metrics.CPU.Value != 0.58 || metrics.CPU.Source != SourceProxmox {
				t.Fatalf("LXC CPU = %+v, want canonical proxmox percent 0.58", metrics.CPU)
			}
		})
	}
}

func TestProxmoxCapacityMetricsKeepPercentagePoints(t *testing.T) {
	t.Parallel()
	const total int64 = 10_000
	observation := models.MemoryObservation{
		State: "current", Source: "guest-agent-meminfo", ObservedAt: time.Unix(1780000000, 0).UTC(),
	}
	for _, sample := range []struct {
		name string
		used int64
		pct  float64
	}{
		{"idle", 0, 0},
		{"below-one", 49, 0.49},
		{"one", 100, 1},
		{"above-one", 101, 1.01},
		{"full", total, 100},
	} {
		t.Run(sample.name, func(t *testing.T) {
			used := sample.used
			memory := models.Memory{Total: total, Used: used, Free: total - used, Usage: sample.pct, Observation: observation}
			disk := models.Disk{Total: total, Used: used, Free: total - used, Usage: sample.pct}
			node := metricsFromProxmoxNode(models.Node{CPU: 0.125, Memory: memory, Disk: disk})
			vm := metricsFromVMInto(&models.VM{CPU: 1, Memory: memory, Disk: disk}, nil)
			lxc := metricsFromContainerInto(&models.Container{CPU: 0.125, Memory: memory, Disk: disk}, nil)
			pveStorage := metricsFromStorage(models.Storage{Used: used, Total: total, Usage: sample.pct})
			pbs := metricsFromPBSInstance(models.PBSInstance{CPU: 0.125, MemoryUsed: used, MemoryTotal: total, Memory: sample.pct})
			pbsDatastore := metricsFromPBSDatastore(models.PBSDatastore{Used: used, Total: total, Usage: sample.pct})
			for _, metric := range []struct {
				name   string
				value  *MetricValue
				source DataSource
			}{
				{"node memory", node.Memory, SourceProxmox},
				{"node disk", node.Disk, SourceProxmox},
				{"QEMU memory", vm.Memory, SourceProxmox},
				{"QEMU disk", vm.Disk, SourceProxmox},
				{"LXC memory", lxc.Memory, SourceProxmox},
				{"LXC disk", lxc.Disk, SourceProxmox},
				{"PVE storage disk", pveStorage.Disk, SourceProxmox},
				{"PBS memory", pbs.Memory, SourcePBS},
				{"PBS datastore disk", pbsDatastore.Disk, SourcePBS},
			} {
				value := metric.value
				if value == nil || value.Unit != "bytes" || value.Source != metric.source ||
					value.Used == nil || *value.Used != used || value.Total == nil || *value.Total != total ||
					value.Percent != sample.pct {
					t.Errorf("%s = %+v, want %d/%d bytes and %.2f percentage points from %s",
						metric.name, value, used, total, sample.pct, metric.source)
				}
			}
			if vm.Memory == nil || vm.Memory.Observation != observation || lxc.Memory == nil || lxc.Memory.Observation != observation {
				t.Errorf("guest memory observation changed: QEMU %+v, LXC %+v", vm.Memory, lxc.Memory)
			}
			if node.CPU.Percent != 12.5 || vm.CPU.Percent != 100 || lxc.CPU.Percent != 12.5 || pbs.CPU.Percent != 12.5 {
				t.Error("CPU ratios no longer convert to percentage points")
			}
		})
	}
}

func TestProxmoxStorageCapacityStillFallsBackToReportedBytes(t *testing.T) {
	t.Parallel()
	// Legacy snapshots can have a byte pair without a populated usage field.
	// Its derived sub-1% reading must not go through the CPU normalization.
	pve := metricsFromStorage(models.Storage{Used: 49, Total: 10_000})
	pbs := metricsFromPBSDatastore(models.PBSDatastore{Used: 49, Total: 10_000})
	for i, metric := range []*MetricValue{pve.Disk, pbs.Disk} {
		if metric == nil || math.Abs(metric.Percent-0.49) > 1e-9 {
			t.Errorf("capacity %d = %+v, want 0.49%% from bytes", i, metric)
		}
	}
}

func TestMetricsFromKubernetesClusterAggregatesLinkedHostReportedPercents(t *testing.T) {
	t.Parallel()
	cluster := models.KubernetesCluster{ID: "cluster-1", Name: "cluster-1"}
	hosts := []*models.Host{
		{
			Hostname: "worker-1",
			CPUUsage: 1,
		},
		{
			Hostname: "worker-2",
			CPUUsage: 2,
		},
	}

	metrics := metricsFromKubernetesCluster(cluster, hosts)
	if metrics.CPU == nil || metrics.CPU.Percent != 1.5 {
		t.Fatalf("expected linked host cluster cpu percent 1.5, got %+v", metrics.CPU)
	}
}

func TestMetricsFromKubernetesPod_MockModeIncludesLiveLikeValues(t *testing.T) {
	enableMockMode(t)

	cluster := models.KubernetesCluster{
		ID:   "cluster-1",
		Name: "cluster-1",
	}
	pod := models.KubernetesPod{
		UID:       "pod-1",
		Name:      "api-0",
		Namespace: "default",
		Phase:     "Running",
		Restarts:  2,
		Containers: []models.KubernetesPodContainer{
			{Name: "api", Ready: true},
		},
	}

	metrics := metricsFromKubernetesPod(cluster, pod)
	if metrics.CPU == nil || metrics.CPU.Value <= 0 {
		t.Fatalf("expected non-zero kubernetes cpu metric, got %+v", metrics.CPU)
	}
	if metrics.Memory == nil || metrics.Memory.Value <= 0 {
		t.Fatalf("expected non-zero kubernetes memory metric, got %+v", metrics.Memory)
	}
	if metrics.Disk == nil || metrics.Disk.Value <= 0 {
		t.Fatalf("expected non-zero kubernetes disk metric, got %+v", metrics.Disk)
	}
	if metrics.NetIn == nil || metrics.NetIn.Value <= 0 {
		t.Fatalf("expected non-zero kubernetes netIn metric, got %+v", metrics.NetIn)
	}
	if metrics.NetOut == nil || metrics.NetOut.Value <= 0 {
		t.Fatalf("expected non-zero kubernetes netOut metric, got %+v", metrics.NetOut)
	}
	if metrics.DiskRead != nil || metrics.DiskWrite != nil {
		t.Fatalf("expected kubernetes pod disk I/O metrics to remain unset without production collection path, got read=%+v write=%+v", metrics.DiskRead, metrics.DiskWrite)
	}
}

func TestMetricsFromKubernetesNode_DoesNotSynthesizeUnsupportedUsageMetrics(t *testing.T) {
	enableMockMode(t)

	cluster := models.KubernetesCluster{
		ID:   "cluster-node-1",
		Name: "cluster-node-1",
	}
	node := models.KubernetesNode{
		UID:                 "node-1",
		Name:                "worker-a",
		Ready:               true,
		Unschedulable:       false,
		Roles:               []string{"worker"},
		CapacityCPU:         8,
		AllocCPU:            6,
		CapacityMemoryBytes: 32 * 1024 * 1024 * 1024,
		AllocMemoryBytes:    24 * 1024 * 1024 * 1024,
		CapacityPods:        120,
		AllocPods:           82,
	}

	metrics := metricsFromKubernetesNode(cluster, node, nil)
	if metrics.CPU != nil || metrics.Memory != nil || metrics.Disk != nil ||
		metrics.NetIn != nil || metrics.NetOut != nil || metrics.DiskRead != nil || metrics.DiskWrite != nil {
		t.Fatalf("expected kubernetes node usage metrics to be absent, got %+v", metrics)
	}
}

func TestMetricsFromKubernetesCluster_DoesNotSynthesizeUnsupportedUsageMetrics(t *testing.T) {
	enableMockMode(t)

	cluster := models.KubernetesCluster{
		ID:   "cluster-1",
		Name: "cluster-1",
		Nodes: []models.KubernetesNode{
			{UID: "n1", Name: "n1", Ready: true},
			{UID: "n2", Name: "n2", Ready: true},
		},
		Pods: []models.KubernetesPod{
			{UID: "p1", Name: "api-0", Phase: "Running"},
			{UID: "p2", Name: "api-1", Phase: "Running"},
			{UID: "p3", Name: "worker-0", Phase: "Pending"},
		},
	}

	metrics := metricsFromKubernetesCluster(cluster, nil)
	if metrics.CPU != nil || metrics.Memory != nil || metrics.Disk != nil ||
		metrics.NetIn != nil || metrics.NetOut != nil || metrics.DiskRead != nil || metrics.DiskWrite != nil {
		t.Fatalf("expected kubernetes cluster usage metrics to be absent, got %+v", metrics)
	}
}

func TestMetricsFromKubernetesNode_UsesLinkedHostMetrics(t *testing.T) {
	t.Parallel()
	cluster := models.KubernetesCluster{ID: "cluster-1", Name: "cluster-1"}
	node := models.KubernetesNode{UID: "node-1", Name: "worker-1"}
	host := &models.Host{
		Hostname:      "worker-1",
		CPUUsage:      47.5,
		Memory:        models.Memory{Total: 16 * 1024 * 1024 * 1024, Used: 8 * 1024 * 1024 * 1024, Usage: 50},
		Disks:         []models.Disk{{Total: 500 * 1024 * 1024 * 1024, Used: 200 * 1024 * 1024 * 1024, Usage: 40}},
		NetInRate:     1234,
		NetOutRate:    2345,
		DiskReadRate:  3456,
		DiskWriteRate: 4567,
	}

	metrics := metricsFromKubernetesNode(cluster, node, host)
	if metrics.CPU == nil || metrics.CPU.Value <= 0 {
		t.Fatalf("expected cpu metric from linked host, got %+v", metrics.CPU)
	}
	if metrics.Memory == nil || metrics.Memory.Total == nil || *metrics.Memory.Total == 0 {
		t.Fatalf("expected memory metric from linked host, got %+v", metrics.Memory)
	}
	if metrics.NetIn == nil || metrics.NetIn.Value != host.NetInRate {
		t.Fatalf("expected netIn=%v from linked host, got %+v", host.NetInRate, metrics.NetIn)
	}
	if metrics.DiskWrite == nil || metrics.DiskWrite.Value != host.DiskWriteRate {
		t.Fatalf("expected diskWrite=%v from linked host, got %+v", host.DiskWriteRate, metrics.DiskWrite)
	}
}

func TestMetricsFromKubernetesCluster_AggregatesLinkedHostMetrics(t *testing.T) {
	t.Parallel()
	cluster := models.KubernetesCluster{ID: "cluster-1", Name: "cluster-1"}
	hosts := []*models.Host{
		{
			Hostname:      "worker-1",
			CPUUsage:      40,
			Memory:        models.Memory{Total: 16 * 1024, Used: 8 * 1024, Usage: 50},
			Disks:         []models.Disk{{Total: 1000, Used: 500, Usage: 50}},
			NetInRate:     100,
			NetOutRate:    200,
			DiskReadRate:  300,
			DiskWriteRate: 400,
		},
		{
			Hostname:      "worker-2",
			CPUUsage:      60,
			Memory:        models.Memory{Total: 16 * 1024, Used: 4 * 1024, Usage: 25},
			Disks:         []models.Disk{{Total: 1000, Used: 250, Usage: 25}},
			NetInRate:     300,
			NetOutRate:    500,
			DiskReadRate:  700,
			DiskWriteRate: 900,
		},
	}

	metrics := metricsFromKubernetesCluster(cluster, hosts)
	if metrics.CPU == nil || metrics.CPU.Value <= 0 {
		t.Fatalf("expected aggregated cpu metric, got %+v", metrics.CPU)
	}
	if metrics.Memory == nil || metrics.Memory.Total == nil || *metrics.Memory.Total == 0 {
		t.Fatalf("expected aggregated memory metric, got %+v", metrics.Memory)
	}
	if metrics.NetIn == nil || metrics.NetIn.Value != 400 {
		t.Fatalf("expected aggregated netIn=400, got %+v", metrics.NetIn)
	}
	if metrics.DiskWrite == nil || metrics.DiskWrite.Value != 1300 {
		t.Fatalf("expected aggregated diskWrite=1300, got %+v", metrics.DiskWrite)
	}
}

func TestMetricsFromDockerContainerIncludesContainerIORates(t *testing.T) {
	t.Parallel()
	readRate := 321.0
	writeRate := 654.0
	container := models.DockerContainer{
		ID:                  "ctr-1",
		Name:                "api",
		State:               "running",
		CPUPercent:          33,
		MemoryUsage:         1024,
		MemoryLimit:         2048,
		MemoryPercent:       50,
		NetworkRXBytes:      12_000,
		NetworkTXBytes:      19_000,
		NetInRate:           120,
		NetOutRate:          220,
		WritableLayerBytes:  200,
		RootFilesystemBytes: 1000,
		BlockIO: &models.DockerContainerBlockIO{
			ReadBytes:               5000,
			WriteBytes:              6000,
			ReadRateBytesPerSecond:  &readRate,
			WriteRateBytesPerSecond: &writeRate,
		},
	}

	metrics := metricsFromDockerContainer(container)
	if metrics.NetIn == nil || metrics.NetIn.Value != container.NetInRate {
		t.Fatalf("expected netIn=%v, got %+v", container.NetInRate, metrics.NetIn)
	}
	if metrics.NetOut == nil || metrics.NetOut.Value != container.NetOutRate {
		t.Fatalf("expected netOut=%v, got %+v", container.NetOutRate, metrics.NetOut)
	}
	if metrics.DiskRead == nil || metrics.DiskRead.Value != readRate {
		t.Fatalf("expected diskRead=%v, got %+v", readRate, metrics.DiskRead)
	}
	if metrics.DiskWrite == nil || metrics.DiskWrite.Value != writeRate {
		t.Fatalf("expected diskWrite=%v, got %+v", writeRate, metrics.DiskWrite)
	}
	if metrics.Disk != nil {
		t.Fatalf("container layer sizes are not filesystem capacity, got %+v", metrics.Disk)
	}
}

func TestMetricsFromDockerContainerUsesHostCapacityNormalizedCPU(t *testing.T) {
	t.Parallel()
	container := models.DockerContainer{
		ID:         "ctr-cpu-1",
		Name:       "api",
		State:      "running",
		CPUPercent: 240,
	}

	metrics := metricsFromDockerContainer(container, 4)
	if metrics.CPU == nil {
		t.Fatal("expected Docker container CPU metric")
	}
	if metrics.CPU.Value != 60 || metrics.CPU.Percent != 60 {
		t.Fatalf("Docker container CPU metric = value %v percent %v, want 60", metrics.CPU.Value, metrics.CPU.Percent)
	}
}

func TestMetricsFromDockerContainerMockFallbackSynthesizesIO(t *testing.T) {
	enableMockMode(t)

	container := models.DockerContainer{
		ID:            "ctr-mock-1",
		Name:          "jobs",
		State:         "running",
		CPUPercent:    21,
		MemoryUsage:   1024,
		MemoryLimit:   4096,
		MemoryPercent: 25,
	}

	metrics := metricsFromDockerContainer(container)
	if metrics.NetIn == nil || metrics.NetIn.Value <= 0 {
		t.Fatalf("expected synthesized netIn > 0, got %+v", metrics.NetIn)
	}
	if metrics.NetOut == nil || metrics.NetOut.Value <= 0 {
		t.Fatalf("expected synthesized netOut > 0, got %+v", metrics.NetOut)
	}
	if metrics.DiskRead == nil || metrics.DiskRead.Value <= 0 {
		t.Fatalf("expected synthesized diskRead > 0, got %+v", metrics.DiskRead)
	}
	if metrics.DiskWrite == nil || metrics.DiskWrite.Value <= 0 {
		t.Fatalf("expected synthesized diskWrite > 0, got %+v", metrics.DiskWrite)
	}
}

func TestCanonicalDiskUsagePreservesUnavailableAndObservedZero(t *testing.T) {
	t.Parallel()
	for _, usage := range []float64{-1, math.NaN(), math.Inf(1), 101, 0, 25} {
		disk := models.Disk{Total: 1024, Usage: usage}
		for name, metrics := range map[string]*ResourceMetrics{
			"vm":          metricsFromVMInto(&models.VM{Disk: disk}, nil),
			"container":   metricsFromContainerInto(&models.Container{Disk: disk}, nil),
			"node":        metricsFromProxmoxNode(models.Node{Disk: disk}),
			"host":        metricsFromHost(models.Host{Disks: []models.Disk{disk}}),
			"docker host": metricsFromDockerHost(models.DockerHost{Disks: []models.Disk{disk}}),
		} {
			valid := usage == 0 || usage == 25
			if (metrics.Disk != nil) != valid {
				t.Fatalf("%s usage %v produced disk metric %+v", name, usage, metrics.Disk)
			}
			if valid && metrics.Disk.Percent != usage {
				t.Fatalf("%s lost observed usage %v: %+v", name, usage, metrics.Disk)
			}
		}
	}
	for _, used := range []int64{-1, 1025} {
		if metricsFromVMInto(&models.VM{Disk: models.Disk{Total: 1024, Used: used}}, nil).Disk != nil {
			t.Fatalf("contradictory disk usage %d was projected", used)
		}
	}
}

func TestGuestMemoryMetricObservationFollowsSelectedSource(t *testing.T) {
	t.Parallel()
	at := time.Now().Add(-time.Minute)
	retained := models.Memory{Total: 100, Used: 25, Free: 75, Usage: 25,
		Observation: models.MemoryObservation{State: "last-known", Source: "guest-agent-meminfo", ObservedAt: at}}
	vm, _ := resourceFromVM(models.VM{VMID: 105, Memory: retained})
	ct, _ := resourceFromContainer(models.Container{VMID: 106, Memory: retained})
	for _, resource := range []Resource{vm, ct} {
		if resource.Metrics.Memory.Observation != retained.Observation || resource.Proxmox.Memory.Observation != retained.Observation {
			t.Fatal("guest adapter lost selected/raw observation")
		}
		copy := cloneResource(&resource)
		copy.Metrics.Memory.Observation.State = "current"
		copy.Proxmox.Memory.Observation.Source = "changed"
		if resource.Metrics.Memory.Observation != retained.Observation || resource.Proxmox.Memory.Observation != retained.Observation {
			t.Fatal("clone aliases memory provenance")
		}
	}
	// Missing platform usage must not mark a surviving live agent metric
	// unavailable just because the retained platform facet says so.
	unavailable := models.UnavailableMemory(100)
	unavailable.Observation = models.MemoryObservation{State: "unavailable", Source: "unavailable"}
	platform, _ := resourceFromVM(models.VM{VMID: 105, Memory: unavailable})
	agent := metricsFromHost(models.Host{Status: "online", LastSeen: at,
		Memory: models.Memory{Total: 100, Used: 40, Free: 60, Usage: 40,
			Observation: models.MemoryObservation{State: "current", Source: "untrusted", ObservedAt: time.Now()}}})
	merged := mergeMetrics(&platform, agent, platform.Metrics, SourceProxmox, time.Now(), nil, nil)
	if merged.Memory == nil || merged.Memory.Observation.State != "current" || merged.Memory.Observation.Source != "agent" || !merged.Memory.Observation.ObservedAt.Equal(at) || *merged.Memory.Used != 40 {
		t.Fatalf("cross-source selection lost agent receipt or trusts supplied provenance: %+v", merged.Memory)
	}
}

func TestGuestMemoryEvidenceQualification(t *testing.T) {
	t.Parallel()
	now := time.Date(2026, 10, 10, 0, 0, 0, 0, time.UTC)
	at := now.Add(-time.Minute)
	for _, source := range []string{"available-field", "derived-free-buffers-cached", "guest-agent-meminfo", "guest-agent-meminfo-derived", "agent"} {
		for _, percent := range []float64{0, 24, 96, 100} {
			e := QualifyGuestMemory(percent, models.MemoryObservation{State: "current", Source: source, ObservedAt: at}, true, true, now)
			if !e.Available || !e.PressureKnown || e.Source != source || e.ObservedAt != at || e.MayIncludeCache {
				t.Errorf("current measured control rejected: %s/%g: %+v", source, percent, e)
			}
		}
	}
	for _, source := range []string{"status-mem", "status-freemem", "cluster-resources", "derived-total-minus-used", "previous-snapshot", "unrecognised-source"} {
		e := QualifyGuestMemory(96, models.MemoryObservation{State: "current", Source: source, ObservedAt: at}, true, true, now)
		if !e.Available || e.PressureKnown || !strings.Contains(e.Format(96), "guest pressure unknown") {
			t.Errorf("unqualified source became pressure: %s: %+v", source, e)
		}
		if source == "unrecognised-source" && e.Source != "" {
			t.Fatal("unknown source text leaked into context")
		}
	}
	for _, percent := range []float64{-1, 101, math.NaN(), math.Inf(1), math.Inf(-1)} {
		e := QualifyGuestMemory(percent, models.MemoryObservation{State: "current", Source: "agent", ObservedAt: at}, true, true, now)
		if e.Available || e.PressureKnown || e.State != "unavailable" {
			t.Errorf("invalid percentage became evidence: %+v", e)
		}
	}
	for _, badTime := range []time.Time{{}, time.Unix(0, 0), now.Add(time.Second)} {
		e := QualifyGuestMemory(24, models.MemoryObservation{State: "current", Source: "agent", ObservedAt: badTime}, true, true, now)
		if e.PressureKnown || !e.ObservedAt.IsZero() || e.State != "unknown" {
			t.Errorf("invalid origin became current: %+v", e)
		}
	}
	for _, state := range []string{"last-known", "", "future-state", "unavailable"} {
		e := QualifyGuestMemory(24, models.MemoryObservation{State: state, Source: "agent", ObservedAt: at}, true, true, now)
		if e.PressureKnown {
			t.Errorf("unqualified state became current: %s: %+v", state, e)
		}
	}
	legacy := QualifyGuestMemory(24, models.MemoryObservation{}, true, false, now)
	if !legacy.Available || !legacy.PressureKnown || legacy.Format(24) != "24%" {
		t.Fatal("other platform contract changed")
	}
}

// Proxmox's listing mem is page-cache-excluded cgroup usage for an LXC
// (PVE::CGroup::get_memory_stat) but the host's view of guest RAM for QEMU.
func TestGuestMemoryClusterResourcesIsTypeAware(t *testing.T) {
	t.Parallel()
	now := time.Date(2026, 10, 10, 0, 0, 0, 0, time.UTC)
	at := now.Add(-time.Minute)
	current := models.MemoryObservation{State: "current", Source: "cluster-resources", ObservedAt: at}
	ct := QualifyGuestMemoryForKind(97, current, true, GuestMemoryProxmoxContainer, now)
	if !ct.PressureKnown || ct.MayIncludeCache || ct.Source != "cluster-resources" || !strings.Contains(ct.Format(97), "cache-aware guest usage") {
		t.Errorf("LXC listing memory lost its pressure meaning: %+v", ct)
	}
	if e := QualifyGuestMemoryForKind(97, current, true, GuestMemoryProxmoxVM, now); e.PressureKnown || !e.MayIncludeCache {
		t.Errorf("QEMU listing memory became pressure: %+v", e)
	}
	if e := QualifyGuestMemory(97, current, true, true, now); e.PressureKnown || !e.MayIncludeCache {
		t.Errorf("type-unknown Proxmox guest dropped the conservative reading: %+v", e)
	}
	for _, state := range []string{"last-known", ""} {
		obs := current
		obs.State = state
		if e := QualifyGuestMemoryForKind(97, obs, true, GuestMemoryProxmoxContainer, now); e.PressureKnown {
			t.Errorf("retained LXC listing reading became current: %s: %+v", state, e)
		}
	}
	for _, source := range []string{"status-mem", "status-freemem", "derived-total-minus-used"} {
		obs := current
		obs.Source = source
		if e := QualifyGuestMemoryForKind(97, obs, true, GuestMemoryProxmoxContainer, now); e.PressureKnown || !e.MayIncludeCache {
			t.Errorf("container kind widened %s: %+v", source, e)
		}
	}
	// Typed read state picks the kind from the resource type.
	for _, tc := range []struct {
		typ  ResourceType
		want bool
	}{{ResourceTypeSystemContainer, true}, {ResourceTypeVM, false}} {
		r := &Resource{Type: tc.typ, Proxmox: &ProxmoxData{VMID: 101},
			Metrics: &ResourceMetrics{Memory: &MetricValue{Percent: 97, Source: SourceProxmox, Observation: current}}}
		if e := GuestMemoryEvidenceForResource(r, now); e.PressureKnown != tc.want {
			t.Errorf("%s listing memory pressure=%t, want %t", tc.typ, e.PressureKnown, tc.want)
		}
	}
}

func TestHostDiskUsagePercentMatchesCanonicalPresence(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		name    string
		disks   []models.Disk
		present bool
		value   float64
	}{
		{name: "absent"},
		{name: "no capacity", disks: []models.Disk{{}}},
		{name: "unavailable", disks: []models.Disk{{Total: 100, Usage: -1}}},
		{name: "invalid", disks: []models.Disk{{Total: 100, Usage: math.NaN()}}},
		{name: "infinite", disks: []models.Disk{{Total: 100, Usage: math.Inf(1)}}},
		{name: "inconsistent bytes", disks: []models.Disk{{Total: 100, Used: 101, Usage: 0}}},
		{name: "zero", disks: []models.Disk{{Total: 100, Free: 100}}, present: true},
		{name: "small percent", disks: []models.Disk{{Total: 1000, Used: 2, Usage: 0.2}}, present: true, value: 0.2},
		{name: "first filesystem only", disks: []models.Disk{{}, {Total: 100, Usage: 25}}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			value, present := HostDiskUsagePercent(tc.disks)
			if present != tc.present || value != tc.value {
				t.Fatalf("disk usage = %v/%v, want %v/%v", value, present, tc.value, tc.present)
			}
			resource, _ := resourceFromHost(models.Host{ID: "disk-host", Disks: tc.disks})
			viewValue, viewPresent := NewHostView(&resource).DiskUsagePercent()
			if viewPresent != present || viewValue != value {
				t.Fatalf("canonical view = %v/%v, report = %v/%v", viewValue, viewPresent, value, present)
			}
		})
	}
	for _, resource := range []*Resource{nil, {}, {Metrics: &ResourceMetrics{}}} {
		if _, present := NewHostView(resource).DiskUsagePercent(); present {
			t.Fatal("missing canonical metric became zero")
		}
	}
	// Non-agent providers can report an aggregate without an agent inventory.
	provider := &Resource{Metrics: &ResourceMetrics{Disk: &MetricValue{Percent: 0}}}
	if value, present := NewHostView(provider).DiskUsagePercent(); !present || value != 0 {
		t.Fatal("provider's explicit zero requires no agent inventory")
	}
}
