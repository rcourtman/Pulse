package unifiedresources

import (
	"encoding/json"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/rcourtman/pulse-go-rewrite/internal/mockruntime"
	"github.com/rcourtman/pulse-go-rewrite/internal/models"
	"github.com/rcourtman/pulse-go-rewrite/internal/operationreceipt"
	"github.com/rcourtman/pulse-go-rewrite/internal/storagehealth"
)

func TestResourceFromProxmoxNodeIncludesTemperature(t *testing.T) {
	t.Parallel()
	node := models.Node{
		ID:     "mock-cluster-pve1",
		Name:   "pve1",
		Status: "online",
		Temperature: &models.Temperature{
			Available:  true,
			HasCPU:     true,
			CPUPackage: 55.2,
			CPUMax:     61.9,
		},
	}

	resource, _ := resourceFromProxmoxNode(node, nil)
	if resource.Proxmox == nil {
		t.Fatal("expected proxmox payload")
	}
	if resource.Proxmox.SourceID != node.ID {
		t.Fatalf("SourceID = %q, want %q (must preserve legacy node ID for MetricsHistory)", resource.Proxmox.SourceID, node.ID)
	}
	if resource.Proxmox.Temperature == nil {
		t.Fatal("expected proxmox temperature to be populated")
	}
	if got, want := *resource.Proxmox.Temperature, 61.9; got != want {
		t.Fatalf("temperature = %v, want %v", got, want)
	}
}

func TestHostRAIDRequiredMembersCanonicalRisk(t *testing.T) {
	t.Parallel()
	for _, active := range []int{4, 3} {
		host := models.Host{ID: "raid-source", Hostname: "linux", Status: "online", RAID: []models.HostRAIDArray{{
			Device: "/dev/md2", Level: "raid5", State: "clean", RequiredDevices: 4, TotalDevices: 5, ActiveDevices: active, WorkingDevices: 5, SpareDevices: 1,
		}}}
		record := HostIngestRecord(host)
		arrays := NewHostView(&record.Resource).RAID()
		if len(arrays) != 1 || arrays[0].RequiredDevices != 4 || arrays[0].TotalDevices != 5 || arrays[0].SpareDevices != 1 {
			t.Fatalf("canonical RAID count provenance=%+v", arrays)
		}
		if active == 4 {
			if arrays[0].Risk != nil || record.Resource.Agent.StorageRisk != nil || record.Resource.Agent.ProtectionReduced {
				t.Fatalf("healthy spare reduced protection: %+v", record.Resource.Agent)
			}
		} else if arrays[0].Risk == nil || arrays[0].Risk.Level != storagehealth.RiskCritical || !record.Resource.Agent.ProtectionReduced {
			t.Fatalf("member deficit with spare lost protection risk: %+v", record.Resource.Agent)
		}
		arrays[0].RequiredDevices = 1
		if record.Resource.Agent.RAID[0].RequiredDevices != 4 {
			t.Fatal("read view mutated canonical required count")
		}
	}
}

func TestResourceFromProxmoxNodeIncludesNetworkInterfaces(t *testing.T) {
	t.Parallel()
	node := models.Node{
		ID: "mock-cluster-pve1", Name: "pve1", Status: "online",
		NetworkInterfaces: []models.HostNetworkInterface{{
			Name: "vmbr0", Addresses: []string{"192.0.2.10/24"},
		}},
	}

	resource, _ := resourceFromProxmoxNode(node, nil)
	if resource.Proxmox == nil || len(resource.Proxmox.NetworkInterfaces) != 1 {
		t.Fatalf("expected proxmox network interface projection, got %+v", resource.Proxmox)
	}
	if got := resource.Proxmox.NetworkInterfaces[0]; got.Name != "vmbr0" || !reflect.DeepEqual(got.Addresses, []string{"192.0.2.10/24"}) {
		t.Fatalf("network interface = %+v", got)
	}
}

func TestResourceFromHostProjectsXCPNGPoolIdentity(t *testing.T) {
	t.Parallel()
	host := models.Host{
		ID:       "agent-one",
		Hostname: "xcp-one",
		Platform: "linux",
		Status:   "online",
		LastSeen: time.Now().UTC(),
		Tags:     []string{"lab"},
		XCPNG: &models.HostXCPNGInventory{
			PoolUUID: "11111111-1111-1111-1111-111111111111",
			PoolName: "Lab Pool",
		},
	}
	resource, identity := resourceFromHost(host)
	if resource.Technology != "xcp-ng" ||
		resource.Agent == nil ||
		resource.Agent.Platform != "xcp-ng" ||
		identity.ClusterName != "Lab Pool" ||
		!reflect.DeepEqual(resource.Tags, []string{"lab", "xcp-ng"}) {
		t.Fatalf("XCP-ng host projection = resource %+v identity %+v", resource, identity)
	}
}

func TestResourceFromHostPreservesNativeSensorInventory(t *testing.T) {
	t.Parallel()
	battery, unattached := 34.2, -127.0
	host := models.Host{
		ID:       "host-macbook",
		Hostname: "macbook-pve",
		Status:   "online",
		LastSeen: time.Date(2026, 10, 31, 12, 0, 0, 0, time.UTC),
		Sensors: models.HostSensorSummary{
			Native: []models.HostNativeSensor{
				{ID: "applesmc-isa-0300/temp1", Chip: "applesmc-isa-0300", Adapter: "ISA adapter", Channel: "temp1", Label: "TB0T",
					Kind: "temperature", Unit: "celsius", Value: &battery, Status: "ok"},
				{ID: "applesmc-isa-0300/temp4", Chip: "applesmc-isa-0300", Adapter: "ISA adapter", Channel: "temp4", Label: "TG1D",
					Kind: "temperature", Unit: "celsius", Value: &unattached, Status: "invalid"},
			},
		},
	}

	rr := NewRegistry(nil)
	rr.IngestSnapshot(models.StateSnapshot{Hosts: []models.Host{host}})
	agents := rr.ListByType(ResourceTypeAgent)
	if len(agents) != 1 || agents[0].Agent == nil || agents[0].Agent.Sensors == nil {
		t.Fatalf("expected one agent resource with sensors, got %+v", agents)
	}
	native := agents[0].Agent.Sensors.Native
	if len(native) != 2 || native[0].ID != "applesmc-isa-0300/temp1" || native[0].Label != "TB0T" || native[0].Value == nil || *native[0].Value != battery ||
		native[1].Status != "invalid" || native[1].Value == nil || *native[1].Value != unattached {
		t.Fatalf("registry native inventory = %+v, want TB0T then the invalid TG1D", native)
	}

	*host.Sensors.Native[0].Value = 99
	again := rr.ListByType(ResourceTypeAgent)[0].Agent.Sensors.Native[0]
	if again.Value == nil || *again.Value != 34.2 {
		t.Fatalf("registry inventory value = %v, want 34.2 independent of the source host", again.Value)
	}
}

func TestResourceFromHostPreservesCustomSensorMeta(t *testing.T) {
	t.Parallel()
	value := 12.5
	observedAt := time.Date(2026, 7, 30, 19, 0, 0, 0, time.UTC)
	eventAt := observedAt.Add(-2 * time.Hour)
	host := models.Host{
		ID:       "agent-custom",
		Hostname: "edge-1",
		Sensors: models.HostSensorSummary{
			Custom: []models.HostCustomSensorMetric{{
				ID:           "queue_depth",
				Name:         "Queue depth",
				Group:        "Main server",
				Subgroup:     "Backup",
				Kind:         "timestamp",
				Unit:         "items",
				Value:        &value,
				Status:       "warning",
				ObservedAt:   observedAt,
				EventAt:      &eventAt,
				AlertOnError: true,
			}},
		},
	}

	resource, _ := resourceFromHost(host)
	if resource.Agent == nil || resource.Agent.Sensors == nil || len(resource.Agent.Sensors.Custom) != 1 {
		t.Fatalf("custom sensor projection = %+v", resource.Agent)
	}
	custom := resource.Agent.Sensors.Custom[0]
	if custom.ID != "queue_depth" || custom.Group != "Main server" || custom.Subgroup != "Backup" ||
		custom.Kind != "timestamp" || custom.Value == nil || *custom.Value != 12.5 ||
		custom.ObservedAt != observedAt || custom.EventAt == nil || !custom.EventAt.Equal(eventAt) {
		t.Fatalf("custom sensor projection = %+v", custom)
	}
	value = 99
	if *custom.Value != 12.5 {
		t.Fatal("custom sensor projection aliases the model value")
	}
	eventAt = eventAt.Add(time.Hour)
	if custom.EventAt.Equal(eventAt) {
		t.Fatal("custom sensor projection aliases the model event time")
	}
}

func TestResourceFromProxmoxNodeUsesDisplayNameWithoutChangingRawNodeIdentity(t *testing.T) {
	t.Parallel()
	node := models.Node{
		ID:              "pve-cluster-node01",
		NodeIdentity:    "pve-cluster-node01",
		Name:            "node01",
		DisplayName:     "Compute East",
		ClusterName:     "PVE Cluster",
		IsClusterMember: true,
		Status:          "online",
	}

	resource, identity := resourceFromProxmoxNode(node, nil)
	if resource.Name != "Compute East" {
		t.Fatalf("resource.Name = %q, want custom display label", resource.Name)
	}
	if resource.Proxmox == nil || resource.Proxmox.NodeName != "node01" ||
		resource.Proxmox.NodeIdentity != "pve-cluster-node01" ||
		resource.Proxmox.NodeDisplayName != "Compute East" {
		t.Fatalf("Proxmox.NodeName = %+v, want raw node identity node01", resource.Proxmox)
	}
	foundClusterIdentity := false
	for _, hostname := range identity.Hostnames {
		if hostname == "PVE Cluster:node01" {
			foundClusterIdentity = true
			break
		}
	}
	if !foundClusterIdentity {
		t.Fatalf("identity hostnames = %v, want cluster-qualified raw hostname identity", identity.Hostnames)
	}
}

func TestResourceFromRenamedNodeKeepsSameNameClustersProviderScoped(t *testing.T) {
	t.Parallel()
	node := models.Node{
		ID: "site-a-pve-old", NodeIdentity: "site-a-pve-old",
		Name: "pve-new", DisplayName: "Render East",
		Instance: "site-a", ClusterName: "production", IsClusterMember: true,
		ProviderScopedIdentity: true, Status: "online",
	}
	resource, identity := resourceFromProxmoxNode(node, nil)
	if identity.ClusterName != "" {
		t.Fatalf("same-name cluster identity became globally cluster scoped after native rename: %+v", identity)
	}
	if resource.Proxmox == nil || resource.Proxmox.SourceID != "site-a-pve-old" ||
		resource.Proxmox.NodeName != "pve-new" {
		t.Fatalf("stable source ID/native name separation failed: %+v", resource.Proxmox)
	}
}

func TestResourceFromHostAdvertisesElevatedTypedPackageUpdateCapability(t *testing.T) {
	t.Parallel()
	now := time.Now().UTC()
	host := models.Host{
		ID: "agent-1", Hostname: "host-1", Platform: "linux", Status: "online", LastSeen: now, CommandsEnabled: true, OperationReceiptVersion: operationreceipt.ProtocolVersion,
		PackageUpdates: &models.HostPackageUpdateStatus{
			Supported: true, Manager: "apt", InventoryHash: "sha256:" + strings.Repeat("a", 64), PendingCount: 2, CheckedAt: now.Add(-time.Minute), ObservedAt: now, RebootRequired: true,
			Packages: []models.HostPackageUpdate{{Name: "openssl", InstalledVersion: "1.0", AvailableVersion: "1.1"}},
		},
	}

	resource, _ := resourceFromHost(host)
	if resource.Agent == nil || resource.Agent.PackageUpdates == nil || resource.Agent.PackageUpdates.PendingCount != 2 || !resource.Agent.PackageUpdates.RebootRequired || !resource.Agent.PackageUpdates.CheckedAt.Equal(now.Add(-time.Minute)) || !resource.Agent.PackageUpdates.ObservedAt.Equal(now) {
		t.Fatalf("package update projection = %#v", resource.Agent)
	}
	if len(resource.Capabilities) != 1 {
		t.Fatalf("capabilities = %#v", resource.Capabilities)
	}
	capability := resource.Capabilities[0]
	if capability.Name != "install_os_updates" || capability.MinimumApprovalLevel != ApprovalAdmin || capability.AutoAuthorization != AutoAuthorizeElevated || capability.InternalHandler != "host.package_updates" {
		t.Fatalf("capability = %#v", capability)
	}
	if len(capability.Params) != 0 {
		t.Fatalf("package update capability must not accept model-selected packages: %#v", capability.Params)
	}

	host.PackageUpdates.Packages[0].Name = "mutated"
	if resource.Agent.PackageUpdates.Packages[0].Name != "openssl" {
		t.Fatalf("resource package inventory aliases model input: %#v", resource.Agent.PackageUpdates.Packages)
	}
}

func TestResourceFromHostDoesNotAdvertiseUnsupportedOrCommandDisabledPackageUpdates(t *testing.T) {
	t.Parallel()
	base := models.Host{
		ID: "agent-1", Hostname: "host-1", Platform: "linux", Status: "online", LastSeen: time.Now().UTC(), CommandsEnabled: true, OperationReceiptVersion: operationreceipt.ProtocolVersion,
		PackageUpdates: &models.HostPackageUpdateStatus{Supported: true, Manager: "apt", InventoryHash: "sha256:" + strings.Repeat("a", 64), PendingCount: 1, CheckedAt: time.Now().UTC()},
	}
	for _, mutate := range []func(*models.Host){
		func(host *models.Host) { host.CommandsEnabled = false },
		func(host *models.Host) { host.OperationReceiptVersion = 0 },
		func(host *models.Host) { host.OperationReceiptVersion = operationreceipt.ProtocolVersion + 1 },
		func(host *models.Host) { host.PackageUpdates.Supported = false },
		func(host *models.Host) { host.PackageUpdates.Manager = "dnf" },
		func(host *models.Host) { host.PackageUpdates = nil },
	} {
		host := base
		status := *base.PackageUpdates
		host.PackageUpdates = &status
		mutate(&host)
		resource, _ := resourceFromHost(host)
		if len(resource.Capabilities) != 0 {
			t.Fatalf("host %#v advertised capabilities %#v", host.PackageUpdates, resource.Capabilities)
		}
	}
}

func TestResourceFromHostAdvertisesPressureBoundPackageCacheCleanup(t *testing.T) {
	t.Parallel()
	now := time.Now().UTC()
	host := models.Host{
		ID: "agent-cleanup", Hostname: "host-cleanup", Platform: "linux", Status: "online", LastSeen: now, CommandsEnabled: true, OperationReceiptVersion: operationreceipt.ProtocolVersion,
		Disks: []models.Disk{{Mountpoint: "/", Usage: 95}},
		StorageCleanup: &models.HostStorageCleanupStatus{
			Supported: true, Provider: "apt-package-cache", Fingerprint: "sha256:" + strings.Repeat("c", 64), ReclaimableBytes: 512 * 1024 * 1024, CheckedAt: now, ObservedAt: now,
		},
	}

	resource, _ := resourceFromHost(host)
	if resource.Agent == nil || resource.Agent.StorageCleanup == nil || resource.Agent.StorageCleanup.ReclaimableBytes != 512*1024*1024 {
		t.Fatalf("storage cleanup projection = %#v", resource.Agent)
	}
	if len(resource.Capabilities) != 1 {
		t.Fatalf("capabilities = %#v", resource.Capabilities)
	}
	capability := resource.Capabilities[0]
	if capability.Name != "clean_package_cache" || capability.MinimumApprovalLevel != ApprovalAdmin || capability.AutoAuthorization != AutoAuthorizeLowRisk || capability.InternalHandler != "host.storage_cleanup" {
		t.Fatalf("capability = %#v", capability)
	}
	if len(capability.Params) != 0 {
		t.Fatalf("storage cleanup capability must not accept paths or selectors: %#v", capability.Params)
	}
}

func TestResourceFromHostStorageCleanupUsesActualCacheFilesystemAndFailsClosed(t *testing.T) {
	t.Parallel()
	now := time.Now().UTC()
	base := models.Host{
		ID: "agent-cleanup", Hostname: "host-cleanup", Platform: "linux", Status: "online", LastSeen: now, CommandsEnabled: true, OperationReceiptVersion: operationreceipt.ProtocolVersion,
		Disks: []models.Disk{{Mountpoint: "/", Usage: 95}},
		StorageCleanup: &models.HostStorageCleanupStatus{
			Supported: true, Provider: "apt-package-cache", Fingerprint: "sha256:" + strings.Repeat("c", 64), ReclaimableBytes: 512 * 1024 * 1024, CheckedAt: now, ObservedAt: now,
		},
	}
	mutations := []func(*models.Host){
		func(host *models.Host) { host.CommandsEnabled = false },
		func(host *models.Host) { host.OperationReceiptVersion = 0 },
		func(host *models.Host) { host.OperationReceiptVersion = operationreceipt.ProtocolVersion + 1 },
		func(host *models.Host) { host.StorageCleanup.Supported = false },
		func(host *models.Host) { host.StorageCleanup.Provider = "arbitrary-path" },
		func(host *models.Host) { host.StorageCleanup.Fingerprint = "" },
		func(host *models.Host) {
			host.StorageCleanup.ReclaimableBytes = HostStorageCleanupMinReclaimableBytes - 1
		},
		func(host *models.Host) {
			host.StorageCleanup.CheckedAt = now.Add(-HostStorageCleanupFreshness - time.Minute)
		},
		func(host *models.Host) { host.StorageCleanup.Error = "inspection failed" },
		func(host *models.Host) { host.Disks[0].Usage = HostStoragePressureThreshold - 1 },
		func(host *models.Host) { host.Disks = append(host.Disks, models.Disk{Mountpoint: "/var", Usage: 50}) },
		func(host *models.Host) { host.StorageCleanup = nil },
	}
	for i, mutate := range mutations {
		host := base
		host.Disks = append([]models.Disk(nil), base.Disks...)
		status := *base.StorageCleanup
		host.StorageCleanup = &status
		mutate(&host)
		resource, _ := resourceFromHost(host)
		if len(resource.Capabilities) != 0 {
			t.Fatalf("case %d advertised capabilities %#v", i, resource.Capabilities)
		}
	}
}

func TestResourceFromCompatibleHostAdvertisesBothDurableAPTCapabilities(t *testing.T) {
	t.Parallel()
	now := time.Now().UTC()
	host := models.Host{ID: "agent", Hostname: "host", Platform: "linux", Status: "online", LastSeen: now, CommandsEnabled: true, OperationReceiptVersion: operationreceipt.ProtocolVersion, Disks: []models.Disk{{Mountpoint: "/", Usage: 95}}, PackageUpdates: &models.HostPackageUpdateStatus{Supported: true, Manager: "apt", InventoryHash: "sha256:" + strings.Repeat("a", 64), PendingCount: 2, CheckedAt: now, ObservedAt: now}, StorageCleanup: &models.HostStorageCleanupStatus{Supported: true, Provider: "apt-package-cache", Fingerprint: "sha256:" + strings.Repeat("b", 64), ReclaimableBytes: 512 * 1024 * 1024, CheckedAt: now, ObservedAt: now}}
	resource, _ := resourceFromHost(host)
	if len(resource.Capabilities) != 2 || resource.Agent.OperationReceiptVersion != operationreceipt.ProtocolVersion {
		t.Fatalf("resource=%#v", resource)
	}
	encoded, err := json.Marshal(resource)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(encoded), "operationReceiptVersion") {
		t.Fatalf("public resource exposed receipt protocol: %s", encoded)
	}
}

func TestResourceFromDockerContainerAdvertisesLifecycleCapabilities(t *testing.T) {
	t.Parallel()
	now := time.Now().UTC()
	host := models.DockerHost{
		ID:       "docker-host-1",
		AgentID:  "agent-1",
		Hostname: "dock1",
		Runtime:  "docker",
		LastSeen: now,
	}

	running, _ := resourceFromDockerContainer(models.DockerContainer{
		ID:    "abc123",
		Name:  "web",
		State: "running",
	}, host)
	if running.Docker == nil || running.Docker.AgentID != "agent-1" {
		t.Fatalf("docker agent id was not projected onto container resource: %#v", running.Docker)
	}
	if got := capabilityNames(running.Capabilities); !reflect.DeepEqual(got, []string{"stop", "restart"}) {
		t.Fatalf("running container capabilities = %#v, want stop/restart", got)
	}
	for _, capability := range running.Capabilities {
		if capability.MinimumApprovalLevel != ApprovalAdmin {
			t.Fatalf("capability %q approval = %q, want admin", capability.Name, capability.MinimumApprovalLevel)
		}
		if capability.Platform != "docker" || capability.InternalHandler != "docker.container.lifecycle" {
			t.Fatalf("capability %q platform/handler = %q/%q", capability.Name, capability.Platform, capability.InternalHandler)
		}
		wantAuto := AutoAuthorizeNever
		if capability.Name == "restart" {
			wantAuto = AutoAuthorizeLowRisk
		}
		if capability.AutoAuthorization != wantAuto {
			t.Fatalf("capability %q auto authorization = %q, want %q", capability.Name, capability.AutoAuthorization, wantAuto)
		}
	}

	exited, _ := resourceFromDockerContainer(models.DockerContainer{
		ID:    "def456",
		Name:  "worker",
		State: "exited",
	}, host)
	if got := capabilityNames(exited.Capabilities); !reflect.DeepEqual(got, []string{"start"}) {
		t.Fatalf("exited container capabilities = %#v, want start", got)
	}
}

func TestResourceFromDockerContainerNormalizesDockerCPUCapacity(t *testing.T) {
	t.Parallel()
	resource, _ := resourceFromDockerContainer(models.DockerContainer{
		ID:         "abc123",
		Name:       "transcoder",
		State:      "running",
		CPUPercent: 240,
	}, models.DockerHost{
		ID:       "docker-host-1",
		Hostname: "dock1",
		CPUs:     4,
	})

	if resource.Metrics == nil || resource.Metrics.CPU == nil {
		t.Fatalf("expected CPU metric on Docker container resource: %+v", resource.Metrics)
	}
	if got := resource.Metrics.CPU.Percent; got != 60 {
		t.Fatalf("Docker container CPU metric percent = %v, want host-capacity-normalized 60", got)
	}
	if resource.Docker == nil {
		t.Fatal("expected Docker metadata")
	}
	if resource.Docker.CPURawPercent != 240 {
		t.Fatalf("Docker raw CPU percent = %v, want 240", resource.Docker.CPURawPercent)
	}
	if resource.Docker.CPUCapacityPercent != 60 || resource.Docker.CPUCapacityCores != 4 {
		t.Fatalf("Docker capacity CPU metadata = %v across %d cores, want 60 across 4", resource.Docker.CPUCapacityPercent, resource.Docker.CPUCapacityCores)
	}
}

func TestResourceFromDockerContainerLifecycleCapabilitiesFailClosed(t *testing.T) {
	t.Parallel()
	now := time.Now().UTC()
	baseHost := models.DockerHost{
		ID:       "docker-host-1",
		AgentID:  "agent-1",
		Hostname: "dock1",
		Runtime:  "docker",
		LastSeen: now,
	}
	container := models.DockerContainer{ID: "abc123", Name: "web", State: "running"}

	cases := []struct {
		name string
		host models.DockerHost
		ct   models.DockerContainer
	}{
		{
			name: "missing agent",
			host: func() models.DockerHost {
				host := baseHost
				host.AgentID = ""
				return host
			}(),
			ct: container,
		},
		{
			name: "stale inventory",
			host: func() models.DockerHost {
				host := baseHost
				host.LastSeen = now.Add(-10 * time.Minute)
				return host
			}(),
			ct: container,
		},
		{
			name: "daemon mutation blocked",
			host: func() models.DockerHost {
				host := baseHost
				host.Security = &models.DockerHostSecurity{MutatingCommandsBlocked: true, MutatingCommandsBlockedReason: "blocked"}
				return host
			}(),
			ct: container,
		},
		{
			name: "unsupported runtime",
			host: func() models.DockerHost {
				host := baseHost
				host.Runtime = "containerd"
				return host
			}(),
			ct: container,
		},
		{
			name: "non-actionable state",
			host: baseHost,
			ct:   models.DockerContainer{ID: "abc123", Name: "web", State: "removing"},
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			resource, _ := resourceFromDockerContainer(tc.ct, tc.host)
			if len(resource.Capabilities) != 0 {
				t.Fatalf("capabilities = %#v, want none", resource.Capabilities)
			}
		})
	}
}

func TestResourceFromDockerContainerRestartLoopCanOnlyBeStopped(t *testing.T) {
	t.Parallel()
	resource, _ := resourceFromDockerContainer(models.DockerContainer{
		ID: "abc123", Name: "web", State: "restarting",
		UpdateStatus: &models.DockerContainerUpdateStatus{UpdateAvailable: true, CurrentDigest: "sha256:old"},
	}, models.DockerHost{ID: "host-1", AgentID: "agent-1", Hostname: "docker1", LastSeen: time.Now().UTC()})

	if got := capabilityNames(resource.Capabilities); !reflect.DeepEqual(got, []string{"stop"}) {
		t.Fatalf("restart loop capabilities = %#v, want stop only", got)
	}
	if got := resource.Capabilities[0].AutoAuthorization; got != AutoAuthorizeNever {
		t.Fatalf("stop auto authorization = %q, want never", got)
	}
}

func TestResourceFromDockerContainerPodmanLifecycleCapabilities(t *testing.T) {
	t.Parallel()
	resource, _ := resourceFromDockerContainer(models.DockerContainer{
		ID:     "podman-1",
		Name:   "api",
		State:  "running",
		Podman: &models.DockerPodmanContainer{PodName: "apps"},
	}, models.DockerHost{
		ID:       "podman-host-1",
		AgentID:  "agent-1",
		Hostname: "podman1",
		LastSeen: time.Now().UTC(),
	})

	if got := capabilityNames(resource.Capabilities); !reflect.DeepEqual(got, []string{"stop", "restart"}) {
		t.Fatalf("podman capabilities = %#v, want stop/restart", got)
	}
	for _, capability := range resource.Capabilities {
		if capability.Platform != "podman" {
			t.Fatalf("capability %q platform = %q, want podman", capability.Name, capability.Platform)
		}
	}
	if resource.Docker == nil || resource.Docker.Runtime != "podman" {
		t.Fatalf("podman runtime not projected: %#v", resource.Docker)
	}
}

func TestResourceFromProxmoxGuestAdvertisesLifecycleCapabilities(t *testing.T) {
	t.Parallel()
	now := time.Now().UTC()

	vm, _ := resourceFromVM(models.VM{
		ID:       "homelab:delly:160",
		VMID:     160,
		Name:     "windows-runner",
		Node:     "delly",
		Instance: "homelab",
		Status:   "running",
		LastSeen: now,
	})
	if got := capabilityNames(vm.Capabilities); !reflect.DeepEqual(got, []string{"shutdown", "reboot", "stop"}) {
		t.Fatalf("running VM capabilities = %#v, want shutdown/reboot/stop", got)
	}
	for _, capability := range vm.Capabilities {
		if capability.MinimumApprovalLevel != ApprovalAdmin {
			t.Fatalf("VM capability %q approval = %q, want admin", capability.Name, capability.MinimumApprovalLevel)
		}
		if capability.Platform != "qemu" || capability.InternalHandler != "proxmox.vm.lifecycle" {
			t.Fatalf("VM capability %q platform/handler = %q/%q", capability.Name, capability.Platform, capability.InternalHandler)
		}
	}

	stoppedCT, _ := resourceFromContainer(models.Container{
		ID:       "homelab:delly:101",
		VMID:     101,
		Name:     "homeassistant",
		Node:     "delly",
		Instance: "homelab",
		Status:   "stopped",
		LastSeen: now,
	})
	if got := capabilityNames(stoppedCT.Capabilities); !reflect.DeepEqual(got, []string{"start"}) {
		t.Fatalf("stopped LXC capabilities = %#v, want start", got)
	}
	if stoppedCT.Capabilities[0].Platform != "lxc" || stoppedCT.Capabilities[0].InternalHandler != "proxmox.ct.lifecycle" {
		t.Fatalf("LXC platform/handler = %q/%q", stoppedCT.Capabilities[0].Platform, stoppedCT.Capabilities[0].InternalHandler)
	}
}

func TestResourceFromProxmoxGuestLifecycleCapabilitiesFailClosed(t *testing.T) {
	t.Parallel()
	now := time.Now().UTC()
	cases := []struct {
		name string
		vm   models.VM
	}{
		{
			name: "template",
			vm: models.VM{
				ID:       "homelab:delly:9000",
				VMID:     9000,
				Name:     "template",
				Node:     "delly",
				Instance: "homelab",
				Status:   "stopped",
				Template: true,
				LastSeen: now,
			},
		},
		{
			name: "locked",
			vm: models.VM{
				ID:       "homelab:delly:161",
				VMID:     161,
				Name:     "locked",
				Node:     "delly",
				Instance: "homelab",
				Status:   "running",
				Lock:     "backup",
				LastSeen: now,
			},
		},
		{
			name: "unknown transition state",
			vm: models.VM{
				ID:       "homelab:delly:162",
				VMID:     162,
				Name:     "transitioning",
				Node:     "delly",
				Instance: "homelab",
				Status:   "migrating",
				LastSeen: now,
			},
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			resource, _ := resourceFromVM(tc.vm)
			if len(resource.Capabilities) != 0 {
				t.Fatalf("capabilities = %#v, want none", resource.Capabilities)
			}
		})
	}
}

func capabilityNames(capabilities []ResourceCapability) []string {
	names := make([]string, 0, len(capabilities))
	for _, capability := range capabilities {
		names = append(names, capability.Name)
	}
	return names
}

func TestResourceFromProxmoxNodeStoresEndpointIPAsIPAddress(t *testing.T) {
	t.Parallel()
	node := models.Node{
		ID:   "mock-cluster-minipc",
		Name: "minipc",
		Host: "https://10.0.0.5:8006",
	}

	_, identity := resourceFromProxmoxNode(node, nil)
	if len(identity.Hostnames) != 1 || identity.Hostnames[0] != "minipc" {
		t.Fatalf("Hostnames = %v, want [minipc]", identity.Hostnames)
	}
	if len(identity.IPAddresses) != 1 || identity.IPAddresses[0] != "10.0.0.5" {
		t.Fatalf("IPAddresses = %v, want [10.0.0.5]", identity.IPAddresses)
	}
}

func TestResourceFromProxmoxNodeInheritsLinkedHostIdentity(t *testing.T) {
	t.Parallel()
	node := models.Node{
		ID:            "mock-cluster-minipc",
		Name:          "minipc",
		Host:          "https://10.0.0.5:8006",
		LinkedAgentID: "host-1",
	}
	host := &models.Host{
		ID:        "host-1",
		Hostname:  "minipc.local",
		MachineID: "machine-1",
		ReportIP:  "10.0.0.5",
		NetworkInterfaces: []models.HostNetworkInterface{
			{Name: "eth0", MAC: "00:11:22:33:44:55", Addresses: []string{"10.0.0.5/24"}},
		},
	}

	_, identity := resourceFromProxmoxNode(node, host)
	if identity.MachineID != "machine-1" {
		t.Fatalf("MachineID = %q, want machine-1", identity.MachineID)
	}
	if len(identity.MACAddresses) != 1 || identity.MACAddresses[0] != "00:11:22:33:44:55" {
		t.Fatalf("MACAddresses = %v, want [00:11:22:33:44:55]", identity.MACAddresses)
	}
}

func TestResourceTemperatureUsesPrimaryCPURuleForNodeAndAgent(t *testing.T) {
	t.Parallel()
	// The shape a linked agent produces: its package reads hotter than every
	// core, so the node's CPUMax (built from cores) sits below the package.
	// Node and agent resources must both carry the hottest reading, the value
	// their history records and the drawer headlines.
	sensors := models.HostSensorSummary{TemperatureCelsius: map[string]float64{
		"cpu_package": 61,
		"cpu_core_0":  55,
		"cpu_core_1":  57,
		"nvme0":       70,
	}}
	node := models.Node{
		ID:   "pve1-node",
		Name: "pve1",
		Temperature: &models.Temperature{
			CPUPackage: 61,
			CPUMax:     57,
			Cores:      []models.CoreTemp{{Core: 0, Temp: 55}, {Core: 1, Temp: 57}},
			NVMe:       []models.NVMeTemp{{Device: "nvme0", Temp: 70}},
			Available:  true,
			HasCPU:     true,
		},
	}
	nodeResource, _ := resourceFromProxmoxNode(node, nil)
	if got := nodeResource.Proxmox.Temperature; got == nil || *got != 61 {
		t.Fatalf("proxmox temperature = %v, want 61", derefTemperature(got))
	}
	hostResource, _ := resourceFromHost(models.Host{ID: "host-1", Hostname: "pve1", Sensors: sensors})
	if got := hostResource.Agent.Temperature; got == nil || *got != 61 {
		t.Fatalf("agent temperature = %v, want 61", derefTemperature(got))
	}

	// A core above the package wins, and an unavailable or empty reading
	// carries no temperature at all.
	node.Temperature = &models.Temperature{CPUPackage: 60, Cores: []models.CoreTemp{{Core: 0, Temp: 66}}, Available: true}
	if nodeResource, _ = resourceFromProxmoxNode(node, nil); nodeResource.Proxmox.Temperature == nil || *nodeResource.Proxmox.Temperature != 66 {
		t.Fatalf("hot-core proxmox temperature = %v, want 66", derefTemperature(nodeResource.Proxmox.Temperature))
	}
	node.Temperature = &models.Temperature{Available: false, CPUPackage: 90}
	if nodeResource, _ = resourceFromProxmoxNode(node, nil); nodeResource.Proxmox.Temperature != nil {
		t.Fatalf("unavailable proxmox temperature = %v, want nil", *nodeResource.Proxmox.Temperature)
	}
	if hostResource, _ = resourceFromHost(models.Host{ID: "host-2", Hostname: "h2"}); hostResource.Agent.Temperature != nil {
		t.Fatalf("sensorless agent temperature = %v, want nil", *hostResource.Agent.Temperature)
	}
}

func derefTemperature(value *float64) any {
	if value == nil {
		return nil
	}
	return *value
}

func TestResourceFromDockerHostIncludesTemperature(t *testing.T) {
	t.Parallel()
	value := 52.7
	host := models.DockerHost{
		ID:          "docker-1",
		Hostname:    "docker-1",
		DisplayName: "Docker 1",
		Status:      "online",
		Temperature: &value,
	}

	resource, _ := resourceFromDockerHost(host)
	if resource.Docker == nil {
		t.Fatal("expected docker payload")
	}
	if resource.Docker.Temperature == nil {
		t.Fatal("expected docker temperature to be populated")
	}
	if got, want := *resource.Docker.Temperature, value; got != want {
		t.Fatalf("temperature = %v, want %v", got, want)
	}
}

func TestResourceFromDockerHostOmitsStandaloneInactiveSwarm(t *testing.T) {
	t.Parallel()
	host := models.DockerHost{
		ID:       "docker-1",
		Hostname: "docker-1",
		Status:   "online",
		Swarm: &models.DockerSwarmInfo{
			NodeRole:   "worker",
			LocalState: "inactive",
			Scope:      "node",
		},
	}

	resource, _ := resourceFromDockerHost(host)
	if resource.Docker == nil {
		t.Fatal("expected docker payload")
	}
	if resource.Docker.Swarm != nil {
		t.Fatalf("standalone inactive Docker Swarm metadata should be omitted, got %+v", resource.Docker.Swarm)
	}
}

func TestResourceFromDockerContainerIncludesContainerID(t *testing.T) {
	t.Parallel()
	oomKilled := false
	container := models.DockerContainer{
		ID:            "aurora-3-abcdef123456",
		Name:          "web",
		State:         "running",
		Image:         "ghcr.io/example/web:1.0.0",
		ImageDigest:   "sha256:current",
		UptimeSeconds: 1234,
		CPUPercent:    12.5,
		OOMKilled:     &oomKilled,
	}

	host := models.DockerHost{
		ID:             "docker-1",
		Hostname:       "docker-1",
		Runtime:        "podman",
		RuntimeVersion: "5.2.0",
		CollectionMode: "typed-helper-summary",
	}
	resource, _ := resourceFromDockerContainer(container, host)
	if resource.Docker == nil {
		t.Fatal("expected docker payload")
	}
	if got, want := resource.Docker.ContainerID, container.ID; got != want {
		t.Fatalf("containerId = %q, want %q", got, want)
	}
	if got, want := resource.Docker.Runtime, host.Runtime; got != want {
		t.Fatalf("runtime = %q, want %q", got, want)
	}
	if got, want := resource.Docker.Hostname, host.Hostname; got != want {
		t.Fatalf("hostname = %q, want %q", got, want)
	}
	if got, want := resource.Docker.RuntimeVersion, host.RuntimeVersion; got != want {
		t.Fatalf("runtimeVersion = %q, want %q", got, want)
	}
	if got, want := resource.Docker.CollectionMode, host.CollectionMode; got != want {
		t.Fatalf("collectionMode = %q, want %q", got, want)
	}
	if got, want := resource.Docker.ImageID, container.ImageDigest; got != want {
		t.Fatalf("imageId = %q, want %q", got, want)
	}
	if resource.Docker.OOMKilled == nil || *resource.Docker.OOMKilled {
		t.Fatalf("oomKilled = %v, want explicit false", resource.Docker.OOMKilled)
	}
	oomKilled = true
	if *resource.Docker.OOMKilled {
		t.Fatal("unified resource must own an independent OOM evidence value")
	}
}

func TestResourceFromDockerContainerComposeLabels(t *testing.T) {
	t.Parallel()
	host := models.DockerHost{ID: "runtime-east"}
	container := models.DockerContainer{
		Labels: map[string]string{
			"com.docker.compose.project": " paperless ",
			"com.docker.compose.service": " db ",
			"com.docker.stack.namespace": "other",
		},
	}
	resource, _ := resourceFromDockerContainer(container, host)
	if resource.Docker.HostSourceID != host.ID || resource.Docker.ComposeProject != "paperless" || resource.Docker.ComposeService != "db" {
		t.Fatal("Compose identity must preserve the reporting runtime, project and service")
	}
	delete(container.Labels, "com.docker.compose.project")
	resource, _ = resourceFromDockerContainer(container, host)
	if resource.Docker.ComposeProject != "" {
		t.Fatalf("Swarm namespace projected as Compose project %q", resource.Docker.ComposeProject)
	}
}

func TestResourceFromDockerContainerPreservesRuntimeMetadata(t *testing.T) {
	t.Parallel()
	startedAt := time.Date(2026, 6, 11, 8, 15, 30, 0, time.FixedZone("UTC-5", -5*60*60))
	finishedAt := startedAt.Add(45 * time.Minute)
	container := models.DockerContainer{
		ID:         "abcdef123456",
		Name:       "edge-web",
		State:      "exited",
		StartedAt:  &startedAt,
		FinishedAt: &finishedAt,
		BlockIO: &models.DockerContainerBlockIO{
			ReadBytes:  9_876_543,
			WriteBytes: 1_234_567,
		},
		Podman: &models.DockerPodmanContainer{
			PodName:          "edge-pod",
			PodID:            "pod-123",
			Infra:            true,
			ComposeProject:   "orion",
			ComposeService:   "web",
			AutoUpdatePolicy: "registry",
			UserNamespace:    "keep-id",
		},
	}
	host := models.DockerHost{
		ID:       "podman-1",
		Hostname: "podman-1",
	}

	resource, _ := resourceFromDockerContainer(container, host)
	if resource.Docker == nil {
		t.Fatal("expected docker payload")
	}
	if got, want := resource.Docker.Runtime, "podman"; got != want {
		t.Fatalf("runtime = %q, want %q", got, want)
	}
	if resource.Docker.ComposeProject != "orion" || resource.Docker.ComposeService != "web" {
		t.Fatalf("missing Compose membership: %q/%q", resource.Docker.ComposeProject, resource.Docker.ComposeService)
	}
	if resource.Docker.StartedAt == nil {
		t.Fatal("expected startedAt")
	}
	if got, want := *resource.Docker.StartedAt, startedAt.UTC(); !got.Equal(want) || got.Location() != time.UTC {
		t.Fatalf("startedAt = %s (%s), want UTC %s", got, got.Location(), want)
	}
	if resource.Docker.FinishedAt == nil {
		t.Fatal("expected finishedAt")
	}
	if got, want := *resource.Docker.FinishedAt, finishedAt.UTC(); !got.Equal(want) || got.Location() != time.UTC {
		t.Fatalf("finishedAt = %s (%s), want UTC %s", got, got.Location(), want)
	}
	if resource.Docker.BlockIO == nil {
		t.Fatal("expected block IO totals")
	}
	if got, want := resource.Docker.BlockIO.ReadBytes, container.BlockIO.ReadBytes; got != want {
		t.Fatalf("blockIo.readBytes = %d, want %d", got, want)
	}
	if got, want := resource.Docker.BlockIO.WriteBytes, container.BlockIO.WriteBytes; got != want {
		t.Fatalf("blockIo.writeBytes = %d, want %d", got, want)
	}
	if resource.Docker.Podman == nil {
		t.Fatal("expected podman metadata")
	}
	if got, want := resource.Docker.Podman.PodName, container.Podman.PodName; got != want {
		t.Fatalf("podman.podName = %q, want %q", got, want)
	}
	if got, want := resource.Docker.Podman.PodID, container.Podman.PodID; got != want {
		t.Fatalf("podman.podId = %q, want %q", got, want)
	}
	if got, want := resource.Docker.Podman.Infra, container.Podman.Infra; got != want {
		t.Fatalf("podman.infra = %t, want %t", got, want)
	}
	if got, want := resource.Docker.Podman.ComposeProject, container.Podman.ComposeProject; got != want {
		t.Fatalf("podman.composeProject = %q, want %q", got, want)
	}
	if got, want := resource.Docker.Podman.ComposeService, container.Podman.ComposeService; got != want {
		t.Fatalf("podman.composeService = %q, want %q", got, want)
	}
	if got, want := resource.Docker.Podman.AutoUpdatePolicy, container.Podman.AutoUpdatePolicy; got != want {
		t.Fatalf("podman.autoUpdatePolicy = %q, want %q", got, want)
	}
	if got, want := resource.Docker.Podman.UserNamespace, container.Podman.UserNamespace; got != want {
		t.Fatalf("podman.userNamespace = %q, want %q", got, want)
	}
}

func TestResourceFromHostProjectsAgentHostProfile(t *testing.T) {
	t.Parallel()
	host := models.Host{
		ID:        "tower-host",
		Hostname:  "tower",
		Platform:  "slackware",
		OSName:    "Unraid",
		OSVersion: "7.1.0",
		Status:    "online",
	}

	resource, _ := resourceFromHost(host)
	if resource.Technology != "linux" {
		t.Fatalf("Technology = %q, want linux runtime platform", resource.Technology)
	}
	if resource.Agent == nil {
		t.Fatal("expected agent payload")
	}
	if resource.Agent.Platform != "linux" {
		t.Fatalf("agent platform = %q, want linux runtime platform", resource.Agent.Platform)
	}
	if resource.Agent.HostProfile != "unraid" {
		t.Fatalf("agent host profile = %q, want unraid", resource.Agent.HostProfile)
	}
}

func TestResourceFromHostMarksOfflineAgentStale(t *testing.T) {
	t.Parallel()
	lastReport := time.Now().Add(-30 * time.Minute).UTC()
	host := models.Host{
		ID:           "omv-host",
		Hostname:     "omv",
		Platform:     "linux",
		Status:       "offline", // set by the staleness evaluator when reports stop
		AgentVersion: "6.0.2",
		LastSeen:     lastReport,
	}

	resource, _ := resourceFromHost(host)
	if resource.Agent == nil {
		t.Fatal("expected agent payload")
	}
	if !resource.Agent.Stale {
		t.Fatalf("expected offline agent to be marked stale, got %+v", resource.Agent)
	}
	if resource.Agent.AgentVersion != "6.0.2" {
		t.Fatalf("agent version = %q, want the last reported 6.0.2 retained", resource.Agent.AgentVersion)
	}
	if resource.Agent.LastReportAt == nil || !resource.Agent.LastReportAt.Equal(lastReport) {
		t.Fatalf("expected agent LastReportAt = %v, got %v", lastReport, resource.Agent.LastReportAt)
	}
}

func TestResourceFromHostOnlineAgentNotStale(t *testing.T) {
	t.Parallel()
	host := models.Host{
		ID:           "live-host",
		Hostname:     "live",
		Platform:     "linux",
		Status:       "online",
		AgentVersion: "6.0.5",
		LastSeen:     time.Now().UTC(),
	}

	resource, _ := resourceFromHost(host)
	if resource.Agent == nil {
		t.Fatal("expected agent payload")
	}
	if resource.Agent.Stale {
		t.Fatalf("online agent should not be marked stale, got %+v", resource.Agent)
	}
	if resource.Agent.LastReportAt == nil {
		t.Fatalf("expected LastReportAt to be populated for a reporting agent")
	}
}

func TestResourceFromHostProjectsPressureOnlyThermalState(t *testing.T) {
	t.Parallel()
	warningLevel := 1
	host := models.Host{
		ID:       "mac-host",
		Hostname: "mac-mini",
		Platform: "macos",
		Status:   "online",
		Sensors: models.HostSensorSummary{
			ThermalState: &models.HostThermalState{
				Source:              "pmset",
				Pressure:            "constrained",
				ThermalWarningLevel: &warningLevel,
				LimitsPercent:       map[string]int{"cpu_speed_limit": 72},
			},
		},
	}

	resource, _ := resourceFromHost(host)
	if resource.Agent == nil || resource.Agent.Sensors == nil || resource.Agent.Sensors.ThermalState == nil {
		t.Fatalf("expected host thermal state on agent resource, got %+v", resource.Agent)
	}
	state := resource.Agent.Sensors.ThermalState
	if state.Source != "pmset" || state.Pressure != "constrained" {
		t.Fatalf("unexpected thermal state: %+v", state)
	}
	if got := state.LimitsPercent["cpu_speed_limit"]; got != 72 {
		t.Fatalf("thermal limit = %d, want 72", got)
	}
	if resource.Agent.Temperature != nil || len(resource.Agent.Sensors.TemperatureCelsius) != 0 {
		t.Fatalf("pressure-only host must not create Celsius values: agent=%+v sensors=%+v", resource.Agent.Temperature, resource.Agent.Sensors)
	}
}

func TestResourceFromHostProjectsTypedGPUSensors(t *testing.T) {
	t.Parallel()
	temperature := 63.0
	utilization := 18.0
	usedBytes := int64(3 * 1024 * 1024 * 1024)
	totalBytes := int64(24 * 1024 * 1024 * 1024)
	host := models.Host{
		ID:       "gpu-host",
		Hostname: "gpu-node",
		Platform: "linux",
		Status:   "online",
		Sensors: models.HostSensorSummary{
			TemperatureCelsius: map[string]float64{"gpu_nvidia_0": temperature},
			GPU: []models.HostGPUSensor{
				{
					ID:                 "0",
					Name:               "NVIDIA RTX A6000",
					TemperatureCelsius: &temperature,
					UtilizationPercent: &utilization,
					MemoryUsedBytes:    &usedBytes,
					MemoryTotalBytes:   &totalBytes,
				},
			},
		},
	}

	resource, _ := resourceFromHost(host)
	if resource.Agent == nil || resource.Agent.Sensors == nil {
		t.Fatalf("expected agent sensor payload, got %+v", resource.Agent)
	}
	if len(resource.Agent.Sensors.GPU) != 1 {
		t.Fatalf("GPU sensors = %+v, want one sensor", resource.Agent.Sensors.GPU)
	}
	gpu := resource.Agent.Sensors.GPU[0]
	if gpu.ID != "0" || gpu.Name != "NVIDIA RTX A6000" {
		t.Fatalf("unexpected GPU identity: %+v", gpu)
	}
	if gpu.UtilizationPercent == nil || *gpu.UtilizationPercent != utilization {
		t.Fatalf("GPU utilization = %#v, want %.1f", gpu.UtilizationPercent, utilization)
	}
	if gpu.MemoryTotalBytes == nil || *gpu.MemoryTotalBytes != totalBytes {
		t.Fatalf("GPU memory total = %#v, want %d", gpu.MemoryTotalBytes, totalBytes)
	}
	if resource.Agent.Sensors.TemperatureCelsius["gpu_nvidia_0"] != temperature {
		t.Fatalf("legacy GPU temperature = %+v, want %.1f", resource.Agent.Sensors.TemperatureCelsius, temperature)
	}
}

func TestResourceFromHostProjectsPowerSensors(t *testing.T) {
	t.Parallel()
	host := models.Host{
		ID:       "power-host",
		Hostname: "power-node",
		Platform: "linux",
		Status:   "online",
		Sensors: models.HostSensorSummary{
			PowerWatts: map[string]float64{
				"cpu_package": 82.4,
				"dram":        13.2,
			},
		},
	}

	resource, _ := resourceFromHost(host)
	if resource.Agent == nil || resource.Agent.Sensors == nil {
		t.Fatalf("expected agent sensor payload, got %+v", resource.Agent)
	}
	if got := resource.Agent.Sensors.PowerWatts["cpu_package"]; got != 82.4 {
		t.Fatalf("power sensor = %.1f, want 82.4", got)
	}
	if resource.Agent.Temperature != nil || len(resource.Agent.Sensors.TemperatureCelsius) != 0 {
		t.Fatalf("power-only sensors must not create Celsius values: agent=%+v sensors=%+v", resource.Agent.Temperature, resource.Agent.Sensors)
	}
}

func TestResourceFromVMPreservesProxmoxPool(t *testing.T) {
	t.Parallel()
	vm := models.VM{
		ID:       "cluster-a:pve-a:101",
		Name:     "app-vm",
		Node:     "pve-a",
		Pool:     "prod-vms",
		Instance: "cluster-a",
		VMID:     101,
		Status:   "running",
	}

	resource, _ := resourceFromVM(vm)
	if resource.Proxmox == nil {
		t.Fatal("expected proxmox payload")
	}
	if got, want := resource.Proxmox.Pool, "prod-vms"; got != want {
		t.Fatalf("pool = %q, want %q", got, want)
	}
}

func TestResourceFromContainerPreservesProxmoxPool(t *testing.T) {
	t.Parallel()
	container := models.Container{
		ID:       "cluster-a:pve-a:202",
		Name:     "cache-ct",
		Node:     "pve-a",
		Pool:     "ops-lxc",
		Instance: "cluster-a",
		VMID:     202,
		Status:   "running",
		Type:     "lxc",
	}

	resource, _ := resourceFromContainer(container)
	if resource.Proxmox == nil {
		t.Fatal("expected proxmox payload")
	}
	if got, want := resource.Proxmox.Pool, "ops-lxc"; got != want {
		t.Fatalf("pool = %q, want %q", got, want)
	}
}

func TestResourceFromStorageIncludesStorageMetadata(t *testing.T) {
	t.Parallel()
	storage := models.Storage{
		ID:       "storage-1",
		AliasIDs: []string{"cluster-a-pve-1-ceph-rbd-pool"},
		Name:     "ceph-rbd-pool",
		Node:     "pve-1",
		Instance: "cluster-a",
		Type:     "RBD",
		Pool:     "ceph/rbd-a",
		Content:  "images, rootdir,images",
		Shared:   true,
		Status:   "available",
		Enabled:  true,
		Active:   true,
		Total:    100,
		Used:     20,
		Free:     80,
		Usage:    20,
	}

	resource, _ := resourceFromStorage(storage)
	if resource.Storage == nil {
		t.Fatal("expected storage metadata payload")
	}
	if got, want := resource.Storage.Type, "rbd"; got != want {
		t.Fatalf("storage type = %q, want %q", got, want)
	}
	if got, want := resource.Storage.Content, "images, rootdir,images"; got != want {
		t.Fatalf("storage content = %q, want %q", got, want)
	}
	if got, want := resource.Storage.Pool, "ceph/rbd-a"; got != want {
		t.Fatalf("storage pool = %q, want %q", got, want)
	}
	if got, want := resource.Storage.AliasIDs, storage.AliasIDs; !reflect.DeepEqual(got, want) {
		t.Fatalf("storage alias IDs = %v, want %v", got, want)
	}
	wantContentTypes := []string{"images", "rootdir"}
	if len(resource.Storage.ContentTypes) != len(wantContentTypes) {
		t.Fatalf("contentTypes length = %d, want %d (%v)", len(resource.Storage.ContentTypes), len(wantContentTypes), resource.Storage.ContentTypes)
	}
	for i, want := range wantContentTypes {
		if got := resource.Storage.ContentTypes[i]; got != want {
			t.Fatalf("contentTypes[%d] = %q, want %q", i, got, want)
		}
	}
	if !resource.Storage.Shared {
		t.Fatalf("expected shared=true")
	}
	if !resource.Storage.IsCeph {
		t.Fatalf("expected isCeph=true")
	}
	if resource.Storage.IsZFS {
		t.Fatalf("expected isZfs=false")
	}
	if resource.Proxmox == nil || resource.Proxmox.NodeName != "pve-1" || resource.Proxmox.Instance != "cluster-a" {
		t.Fatalf("expected existing proxmox mapping to remain populated, got %+v", resource.Proxmox)
	}
}

func TestResourceFromStorageDetectsZFSMetadata(t *testing.T) {
	t.Parallel()
	storage := models.Storage{
		ID:       "storage-zfs",
		Name:     "local-zfs",
		Node:     "pve-2",
		Instance: "cluster-a",
		Type:     "zfspool",
		Content:  "images",
		Shared:   false,
		Status:   "available",
		Enabled:  true,
		Active:   true,
		ZFSPool: &models.ZFSPool{
			Name:  "rpool",
			State: "DEGRADED",
			Scan:  "resilver in progress since Thu Jun 11 09:00:00 2026",
			Devices: []models.ZFSDevice{
				{Name: "sda2", Type: "disk", State: "ONLINE"},
				{Name: "sdb2", Type: "disk", State: "FAULTED", ReadErrors: 3},
			},
		},
	}

	resource, _ := resourceFromStorage(storage)
	if resource.Storage == nil {
		t.Fatal("expected storage metadata payload")
	}
	if !resource.Storage.IsZFS {
		t.Fatalf("expected isZfs=true")
	}
	if resource.Storage.IsCeph {
		t.Fatalf("expected isCeph=false")
	}
	if resource.Storage.Shared {
		t.Fatalf("expected shared=false")
	}
	pool := resource.Storage.ZFSPool
	if pool == nil {
		t.Fatal("expected full ZFS pool payload on storage metadata")
	}
	if pool.Scan != storage.ZFSPool.Scan {
		t.Fatalf("zfs scan = %q, want %q", pool.Scan, storage.ZFSPool.Scan)
	}
	if len(pool.Devices) != 2 {
		t.Fatalf("zfs devices = %d, want 2", len(pool.Devices))
	}
	if pool.Devices[1].State != "FAULTED" || pool.Devices[1].ReadErrors != 3 {
		t.Fatalf("zfs device passthrough mismatch: %+v", pool.Devices[1])
	}
	if pool == storage.ZFSPool {
		t.Fatal("expected ZFS pool to be copied, not aliased to the source pointer")
	}
}

func TestResourceFromStorageDerivesZFSTopologyRisk(t *testing.T) {
	t.Parallel()
	storage := models.Storage{
		ID:       "storage-zfs-risk",
		Name:     "tank",
		Node:     "pve-2",
		Instance: "cluster-a",
		Type:     "zfspool",
		Content:  "images",
		Shared:   false,
		Status:   "available",
		Enabled:  true,
		Active:   true,
		ZFSPool: &models.ZFSPool{
			Name:           "tank",
			State:          "ONLINE",
			ChecksumErrors: 2,
		},
	}

	resource, _ := resourceFromStorage(storage)
	if resource.Status != StatusWarning {
		t.Fatalf("Status = %q, want %q", resource.Status, StatusWarning)
	}
	if resource.Storage == nil || resource.Storage.Risk == nil {
		t.Fatalf("expected zfs topology risk payload, got %+v", resource.Storage)
	}
	if resource.Storage.Risk.Level != storagehealth.RiskWarning {
		t.Fatalf("risk level = %q, want %q", resource.Storage.Risk.Level, storagehealth.RiskWarning)
	}
}

func TestResourceFromPBSDatastoreDerivesRiskAndIncidents(t *testing.T) {
	t.Parallel()
	now := time.Now().UTC()
	instance := models.PBSInstance{
		ID:       "pbs-1",
		Name:     "pbs-main",
		Host:     "https://pbs-main.local:8007",
		LastSeen: now,
	}
	datastore := models.PBSDatastore{
		Name:   "backup-store",
		Status: "online",
		Total:  100,
		Used:   96,
	}

	resource, _ := resourceFromPBSDatastore(instance, datastore)
	if resource.Status != StatusWarning {
		t.Fatalf("Status = %q, want %q", resource.Status, StatusWarning)
	}
	if resource.Storage == nil || resource.Storage.Risk == nil {
		t.Fatalf("expected PBS datastore risk payload, got %+v", resource.Storage)
	}
	if resource.Storage.Risk.Level != storagehealth.RiskCritical {
		t.Fatalf("risk level = %q, want %q", resource.Storage.Risk.Level, storagehealth.RiskCritical)
	}
	if len(resource.Incidents) != 1 {
		t.Fatalf("expected 1 datastore incident, got %+v", resource.Incidents)
	}
	if resource.Incidents[0].Code != "capacity_runway_low" {
		t.Fatalf("incident code = %q, want capacity_runway_low", resource.Incidents[0].Code)
	}
	if resource.Incidents[0].Source != "pbs" {
		t.Fatalf("incident source = %q, want pbs", resource.Incidents[0].Source)
	}
}

func TestResourceFromPBSDatastoreReadsStorageStatusVocabulary(t *testing.T) {
	t.Parallel()
	instance := models.PBSInstance{ID: "pbs-1", Name: "pbs-main", LastSeen: time.Now().UTC()}
	// The poller stamps "available" when PBS reports no error and
	// "unavailable" when it does; neither is in the generic status mapper.
	cases := []struct {
		status string
		want   ResourceStatus
	}{
		{status: "available", want: StatusOnline},
		{status: "unavailable", want: StatusOffline},
		{status: "degraded", want: StatusWarning},
		{status: "", want: StatusUnknown},
	}
	for _, tc := range cases {
		datastore := models.PBSDatastore{Name: "backup-store", Status: tc.status, Total: 100, Used: 10}
		resource, _ := resourceFromPBSDatastore(instance, datastore)
		if resource.Status != tc.want {
			t.Fatalf("status %q: Status = %q, want %q", tc.status, resource.Status, tc.want)
		}
	}
}

// A closed datastore is only a warning, so its status cannot say why it has no
// capacity. The state carries PBS's reason for the pages.
func TestResourceFromPBSDatastoreNamesWhyItIsClosed(t *testing.T) {
	t.Parallel()
	instance := models.PBSInstance{ID: "pbs-1", Name: "pbs-main", LastSeen: time.Now().UTC()}
	for status, want := range map[string]string{
		"not_mounted": "not_mounted",
		"maintenance": "maintenance",
		"available":   "",
		"read_only":   "",
	} {
		resource, _ := resourceFromPBSDatastore(instance, models.PBSDatastore{Name: "archive", Status: status})
		payload, err := json.Marshal(resource.Storage)
		if err != nil {
			t.Fatal(err)
		}
		var storage struct {
			DatastoreState string `json:"datastoreState"`
		}
		if err := json.Unmarshal(payload, &storage); err != nil {
			t.Fatal(err)
		}
		if storage.DatastoreState != want {
			t.Errorf("status %q: datastoreState = %q, want %q", status, storage.DatastoreState, want)
		}
	}
}

func TestResourceFromPBSInstanceRollsUpDatastoreRisk(t *testing.T) {
	t.Parallel()
	now := time.Now().UTC()
	instance := models.PBSInstance{
		ID:       "pbs-1",
		Name:     "pbs-main",
		Host:     "https://pbs-main.local:8007",
		Status:   "online",
		LastSeen: now,
		Datastores: []models.PBSDatastore{
			{
				Name:   "backup-store",
				Status: "online",
				Total:  100,
				Used:   96,
			},
		},
	}

	resource, _ := resourceFromPBSInstance(instance)
	if resource.Status != StatusWarning {
		t.Fatalf("Status = %q, want %q", resource.Status, StatusWarning)
	}
	if resource.PBS == nil || resource.PBS.StorageRisk == nil {
		t.Fatalf("expected PBS storage risk payload, got %+v", resource.PBS)
	}
	if resource.PBS.StorageRisk.Level != storagehealth.RiskCritical {
		t.Fatalf("storage risk level = %q, want %q", resource.PBS.StorageRisk.Level, storagehealth.RiskCritical)
	}
	if len(resource.Incidents) != 1 {
		t.Fatalf("expected 1 rolled-up PBS incident, got %+v", resource.Incidents)
	}
	if resource.Incidents[0].Code != "capacity_runway_low" {
		t.Fatalf("incident code = %q, want capacity_runway_low", resource.Incidents[0].Code)
	}
}

func TestResourceFromHostUnraidStorageIncludesTopologyMetadata(t *testing.T) {
	t.Parallel()
	host := models.Host{
		ID:          "tower-host",
		Hostname:    "tower",
		DisplayName: "Tower",
		Status:      "online",
		LastSeen:    time.Now().UTC(),
		Disks: []models.Disk{
			{Mountpoint: "/mnt/user", Total: 1000, Used: 400, Free: 600, Usage: 40},
		},
		Unraid: &models.HostUnraidStorage{
			ArrayStarted: true,
			ArrayState:   "STARTED",
			SyncAction:   "check",
			SyncProgress: 22,
			NumProtected: 1,
			Disks: []models.HostUnraidDisk{
				{Name: "parity", Role: "parity", Status: "online"},
				{Name: "disk1", Role: "data", Status: "online"},
			},
		},
	}

	resource, identity := resourceFromHostUnraidStorage(host)
	if resource.Type != ResourceTypeStorage {
		t.Fatalf("Type = %q, want %q", resource.Type, ResourceTypeStorage)
	}
	if resource.Storage == nil {
		t.Fatal("expected storage metadata payload")
	}
	if got := resource.Storage.Type; got != "unraid-array" {
		t.Fatalf("storage type = %q, want unraid-array", got)
	}
	if got := resource.Storage.Platform; got != "unraid" {
		t.Fatalf("platform = %q, want unraid", got)
	}
	if got := resource.Storage.Protection; got != "single-parity" {
		t.Fatalf("protection = %q, want single-parity", got)
	}
	if resource.Metrics == nil || resource.Metrics.Disk == nil || resource.Metrics.Disk.Percent != 40 {
		t.Fatalf("expected disk metrics from /mnt/user, got %+v", resource.Metrics)
	}
	if got := identity.MachineID; got != "" && !strings.Contains(got, "/storage/unraid-array") {
		t.Fatalf("expected unraid storage identity suffix, got %q", got)
	}
}

func TestResourceFromHostUnraidStorageKeepsReportedDiskPercent(t *testing.T) {
	t.Parallel()
	host := models.Host{
		ID:          "tower-host",
		Hostname:    "tower",
		DisplayName: "Tower",
		Status:      "online",
		LastSeen:    time.Now().UTC(),
		Disks: []models.Disk{
			{Mountpoint: "/mnt/user", Total: 1000, Used: 4, Free: 996, Usage: 0.4},
		},
		Unraid: &models.HostUnraidStorage{
			ArrayStarted: true,
			ArrayState:   "STARTED",
		},
	}

	resource, _ := resourceFromHostUnraidStorage(host)
	if resource.Metrics == nil || resource.Metrics.Disk == nil || resource.Metrics.Disk.Percent != 0.4 {
		t.Fatalf("expected reported /mnt/user disk percent 0.4, got %+v", resource.Metrics)
	}
}

func TestResourceFromHostDerivesStorageTopologyRisk(t *testing.T) {
	t.Parallel()
	host := models.Host{
		ID:       "tower-host",
		Hostname: "tower",
		Status:   "online",
		Unraid: &models.HostUnraidStorage{
			ArrayStarted: true,
			Disks: []models.HostUnraidDisk{
				{Name: "parity", Role: "parity", Status: "disabled"},
				{Name: "disk1", Role: "data", Status: "online"},
			},
		},
	}

	resource, _ := resourceFromHost(host)
	if resource.Status != StatusWarning {
		t.Fatalf("Status = %q, want %q", resource.Status, StatusWarning)
	}
	if resource.Agent == nil || resource.Agent.StorageRisk == nil {
		t.Fatalf("expected host storage risk payload, got %+v", resource.Agent)
	}
	if resource.Agent.StorageRisk.Level != storagehealth.RiskCritical {
		t.Fatalf("risk level = %q, want %q", resource.Agent.StorageRisk.Level, storagehealth.RiskCritical)
	}
	if resource.Agent.StorageRiskSummary != "Unraid parity disk parity is DISABLED" {
		t.Fatalf("storage risk summary = %q", resource.Agent.StorageRiskSummary)
	}
	if resource.Agent.StoragePostureSummary != "Unraid parity disk parity is DISABLED" {
		t.Fatalf("storage posture summary = %q", resource.Agent.StoragePostureSummary)
	}
	if !resource.Agent.ProtectionReduced || resource.Agent.ProtectionSummary != "Unraid parity disk parity is DISABLED" {
		t.Fatalf("protection semantics = reduced:%v summary:%q", resource.Agent.ProtectionReduced, resource.Agent.ProtectionSummary)
	}
	if resource.Agent.Unraid == nil || resource.Agent.Unraid.Risk == nil {
		t.Fatalf("expected unraid risk payload, got %+v", resource.Agent.Unraid)
	}
	if resource.Agent.Unraid.RiskSummary != "Unraid parity disk parity is DISABLED" || resource.Agent.Unraid.PostureSummary != "Unraid parity disk parity is DISABLED" {
		t.Fatalf("unexpected unraid summaries %+v", resource.Agent.Unraid)
	}
}

func TestResourceFromHostSMARTDiskCarriesUnraidRole(t *testing.T) {
	t.Parallel()
	host := models.Host{
		ID:       "tower-host",
		Hostname: "tower",
		LastSeen: time.Now().UTC(),
		Unraid: &models.HostUnraidStorage{
			ArrayStarted: true,
			Disks: []models.HostUnraidDisk{
				{
					Name:       "parity",
					Device:     "/dev/sdb",
					Role:       "parity",
					Status:     "online",
					Model:      "Seagate",
					Serial:     "PARITY-1",
					SizeBytes:  6_000_000_000_000,
					SpunDown:   true,
					ReadCount:  11,
					WriteCount: 12,
					ErrorCount: 16,
				},
			},
		},
		Sensors: models.HostSensorSummary{
			SMART: []models.HostDiskSMART{
				{Device: "sdb [sat]", Serial: "PARITY-1"},
			},
		},
	}

	resource, _ := resourceFromHostSMARTDisk(host, host.Sensors.SMART[0])
	if resource.PhysicalDisk == nil {
		t.Fatal("expected physical disk metadata")
	}
	if resource.PhysicalDisk.StorageRole != "parity" {
		t.Fatalf("storageRole = %q, want parity", resource.PhysicalDisk.StorageRole)
	}
	if resource.PhysicalDisk.StorageGroup != "unraid-array" {
		t.Fatalf("storageGroup = %q, want unraid-array", resource.PhysicalDisk.StorageGroup)
	}
	if resource.PhysicalDisk.SizeBytes != 6_000_000_000_000 {
		t.Fatalf("sizeBytes = %d, want unraid disk size", resource.PhysicalDisk.SizeBytes)
	}
	if resource.PhysicalDisk.Health != "PASSED" {
		t.Fatalf("health = %q, want PASSED from Unraid online state", resource.PhysicalDisk.Health)
	}
	if !resource.PhysicalDisk.SpunDown || resource.PhysicalDisk.ReadCount != 11 || resource.PhysicalDisk.WriteCount != 12 || resource.PhysicalDisk.ErrorCount != 16 {
		t.Fatalf("expected native Unraid disk counters, got %+v", resource.PhysicalDisk)
	}
}

func TestResourceFromHostSMARTDiskInfersUnraidArrayRole(t *testing.T) {
	t.Parallel()
	host := models.Host{
		ID:       "tower-host",
		Hostname: "tower",
		LastSeen: time.Now().UTC(),
		Unraid: &models.HostUnraidStorage{
			ArrayStarted: true,
			Disks: []models.HostUnraidDisk{
				{
					Name:      "md1p1",
					Device:    "/dev/sde",
					Status:    "online",
					SizeBytes: 6_000_000_000_000,
					Slot:      1,
				},
			},
		},
		Sensors: models.HostSensorSummary{
			SMART: []models.HostDiskSMART{
				{Device: "sde [sat]", Health: "UNKNOWN"},
			},
		},
	}

	resource, _ := resourceFromHostSMARTDisk(host, host.Sensors.SMART[0])
	if resource.PhysicalDisk == nil {
		t.Fatal("expected physical disk metadata")
	}
	if resource.PhysicalDisk.StorageRole != "data" {
		t.Fatalf("storageRole = %q, want data", resource.PhysicalDisk.StorageRole)
	}
	if resource.PhysicalDisk.StorageGroup != "unraid-array" {
		t.Fatalf("storageGroup = %q, want unraid-array", resource.PhysicalDisk.StorageGroup)
	}
	if resource.PhysicalDisk.SizeBytes != 6_000_000_000_000 {
		t.Fatalf("sizeBytes = %d, want unraid disk size", resource.PhysicalDisk.SizeBytes)
	}
	if resource.PhysicalDisk.Health != "PASSED" {
		t.Fatalf("health = %q, want PASSED from Unraid online state", resource.PhysicalDisk.Health)
	}
}

func TestResourceFromHostSMARTDiskNormalizesLegacyUnraidKiBSize(t *testing.T) {
	t.Parallel()
	const legacyDiskKiB = int64(5_860_522_532)
	const normalizedDiskBytes = legacyDiskKiB * 1024
	host := models.Host{
		ID:       "tower-host",
		Hostname: "tower",
		LastSeen: time.Now().UTC(),
		Disks: []models.Disk{
			{
				Mountpoint: "/mnt/user",
				Total:      normalizedDiskBytes * 4,
				Used:       normalizedDiskBytes * 3,
				Free:       normalizedDiskBytes,
				Usage:      75,
			},
		},
		Unraid: &models.HostUnraidStorage{
			ArrayStarted: true,
			Disks: []models.HostUnraidDisk{
				{Name: "md1p1", Device: "/dev/sde", Status: "online", SizeBytes: legacyDiskKiB, Slot: 1},
				{Name: "md2p1", Device: "/dev/sdd", Status: "online", SizeBytes: legacyDiskKiB, Slot: 2},
				{Name: "md3p1", Device: "/dev/sdb", Status: "online", SizeBytes: legacyDiskKiB, Slot: 3},
				{Name: "md4p1", Device: "/dev/sdc", Status: "online", SizeBytes: legacyDiskKiB, Slot: 4},
			},
		},
		Sensors: models.HostSensorSummary{
			SMART: []models.HostDiskSMART{
				{Device: "sde [sat]", Health: "UNKNOWN"},
			},
		},
	}

	resource, _ := resourceFromHostSMARTDisk(host, host.Sensors.SMART[0])
	if resource.PhysicalDisk == nil {
		t.Fatal("expected physical disk metadata")
	}
	if resource.PhysicalDisk.SizeBytes != normalizedDiskBytes {
		t.Fatalf("sizeBytes = %d, want normalized Unraid bytes %d", resource.PhysicalDisk.SizeBytes, normalizedDiskBytes)
	}

	agentResource, _ := resourceFromHost(host)
	if agentResource.Agent == nil || agentResource.Agent.Unraid == nil || len(agentResource.Agent.Unraid.Disks) == 0 {
		t.Fatalf("expected agent Unraid metadata, got %+v", agentResource.Agent)
	}
	if got := agentResource.Agent.Unraid.Disks[0].SizeBytes; got != normalizedDiskBytes {
		t.Fatalf("agent Unraid disk sizeBytes = %d, want %d", got, normalizedDiskBytes)
	}
}

func TestResourceFromHostSMARTDiskPrefersReportedSize(t *testing.T) {
	t.Parallel()
	const diskBytes = int64(2000398934016)
	host := models.Host{
		ID:       "pve-host",
		Hostname: "pve",
		LastSeen: time.Now().UTC(),
		// A filesystem-usage entry whose Total is NOT the whole-disk size. The
		// adapter must not pick this up over the agent-reported capacity.
		Disks: []models.Disk{
			{Device: "/dev/nvme0n1p2", Mountpoint: "/", Total: 100_000_000_000},
		},
		Sensors: models.HostSensorSummary{
			SMART: []models.HostDiskSMART{
				{Device: "nvme0n1", Serial: "50026B72FB69", Type: "nvme", Health: "PASSED", SizeBytes: diskBytes},
			},
		},
	}

	resource, _ := resourceFromHostSMARTDisk(host, host.Sensors.SMART[0])
	if resource.PhysicalDisk == nil {
		t.Fatal("expected physical disk metadata")
	}
	if resource.PhysicalDisk.SizeBytes != diskBytes {
		t.Fatalf("sizeBytes = %d, want reported capacity %d", resource.PhysicalDisk.SizeBytes, diskBytes)
	}
}

func TestResourceFromHostSMARTDiskFallsBackToFilesystemSize(t *testing.T) {
	t.Parallel()
	const fsBytes = int64(240057409536)
	host := models.Host{
		ID:       "pve-host",
		Hostname: "pve",
		LastSeen: time.Now().UTC(),
		Disks: []models.Disk{
			{Device: "/dev/sda", Mountpoint: "/data", Total: fsBytes},
		},
		Sensors: models.HostSensorSummary{
			SMART: []models.HostDiskSMART{
				// Legacy agent with no SizeBytes: fall back to the filesystem match.
				{Device: "sda", Serial: "INTEL-1", Type: "sata", Health: "PASSED"},
			},
		},
	}

	resource, _ := resourceFromHostSMARTDisk(host, host.Sensors.SMART[0])
	if resource.PhysicalDisk == nil {
		t.Fatal("expected physical disk metadata")
	}
	if resource.PhysicalDisk.SizeBytes != fsBytes {
		t.Fatalf("sizeBytes = %d, want filesystem fallback %d", resource.PhysicalDisk.SizeBytes, fsBytes)
	}
}

func TestResourceFromKubernetesNodeProjectsClusterAgentVersion(t *testing.T) {
	t.Parallel()
	cluster := models.KubernetesCluster{
		ID:           "cluster-1",
		AgentID:      "agent-k8s-1",
		Name:         "prod",
		DisplayName:  "Production",
		LastSeen:     time.Now().UTC(),
		AgentVersion: "5.1.34",
	}
	node := models.KubernetesNode{
		UID:        "node-1",
		Name:       "worker-1",
		MachineID:  " machine-1 ",
		SystemUUID: " system-1 ",
		Ready:      true,
	}

	resource, identity := resourceFromKubernetesNode(cluster, node, nil, nil)
	if resource.Type != ResourceTypeK8sNode {
		t.Fatalf("resource type = %q, want %q", resource.Type, ResourceTypeK8sNode)
	}
	if resource.Agent != nil {
		t.Fatalf("expected pure k8s-node adapter row without agent facet, got %+v", resource.Agent)
	}
	if resource.Kubernetes == nil {
		t.Fatalf("expected kubernetes facet")
	}
	if resource.Kubernetes.AgentID != "agent-k8s-1" {
		t.Fatalf("agent id = %q, want agent-k8s-1", resource.Kubernetes.AgentID)
	}
	if resource.Kubernetes.AgentVersion != "5.1.34" {
		t.Fatalf("agent version = %q, want 5.1.34", resource.Kubernetes.AgentVersion)
	}
	if identity.MachineID != "machine-1" || identity.DMIUUID != "system-1" {
		t.Fatalf("node identity = %+v, want reported machine and system IDs", identity)
	}
}

func TestResourceFromKubernetesDeployment_PopulatesMetricsUnderMockMode(t *testing.T) {
	mockruntime.SetEnabled(true)
	t.Cleanup(func() { mockruntime.SetEnabled(false) })

	cluster := models.KubernetesCluster{
		ID:   "cluster-1",
		Name: "production",
	}
	deployment := models.KubernetesDeployment{
		UID:                "dep-uid-1",
		Name:               "checkout-api",
		Namespace:          "services",
		CreatedAt:          time.Date(2026, 5, 24, 15, 0, 0, 0, time.UTC),
		DesiredReplicas:    3,
		UpdatedReplicas:    3,
		ReadyReplicas:      2,
		AvailableReplicas:  2,
		ObservedGeneration: 12,
	}

	resource, _ := resourceFromKubernetesDeployment(cluster, deployment, nil)
	if resource.Kubernetes == nil {
		t.Fatal("expected kubernetes payload")
	}
	if resource.Kubernetes.ResourceKind != "Deployment" || resource.Kubernetes.ResourceUID != "dep-uid-1" {
		t.Fatalf("deployment resource identity fields = kind %q uid %q", resource.Kubernetes.ResourceKind, resource.Kubernetes.ResourceUID)
	}
	if resource.Kubernetes.ObservedGeneration != 12 {
		t.Fatalf("observedGeneration = %d, want 12", resource.Kubernetes.ObservedGeneration)
	}
	if resource.Kubernetes.CreatedAt == nil || !resource.Kubernetes.CreatedAt.Equal(deployment.CreatedAt) {
		t.Fatalf("createdAt = %+v, want %s", resource.Kubernetes.CreatedAt, deployment.CreatedAt)
	}
	if resource.Metrics == nil {
		t.Fatal("expected mock-mode deployment to carry synthetic Metrics, got nil")
	}
	if resource.Metrics.CPU == nil || resource.Metrics.CPU.Percent <= 0 {
		t.Fatalf("expected non-zero CPU percent, got %+v", resource.Metrics.CPU)
	}
	if resource.Metrics.Memory == nil || resource.Metrics.Memory.Percent <= 0 {
		t.Fatalf("expected non-zero Memory percent, got %+v", resource.Metrics.Memory)
	}
	if resource.Metrics.Disk == nil || resource.Metrics.Disk.Percent < 0 {
		t.Fatalf("expected Disk metric, got %+v", resource.Metrics.Disk)
	}
}

func TestResourceFromKubernetesDeployment_NilMetricsOutsideMockMode(t *testing.T) {
	mockruntime.SetEnabled(false)
	cluster := models.KubernetesCluster{ID: "cluster-2", Name: "live"}
	deployment := models.KubernetesDeployment{
		Name: "frontend", Namespace: "web", DesiredReplicas: 2, ReadyReplicas: 2, AvailableReplicas: 2,
	}
	resource, _ := resourceFromKubernetesDeployment(cluster, deployment, nil)
	if resource.Metrics != nil {
		t.Fatalf("expected nil Metrics outside mock mode (no canonical aggregation yet), got %+v", resource.Metrics)
	}
}

func TestNamespacedKubernetesResourceScaffold(t *testing.T) {
	t.Parallel()
	lastSeen := time.Date(2026, 6, 1, 12, 0, 0, 0, time.UTC)
	cluster := models.KubernetesCluster{ID: "cluster-3", Name: "prod", LastSeen: lastSeen}
	labels := map[string]string{"app": "ingest"}
	data := baseKubernetesData(cluster, "prod", "Job", nil)
	data.Namespace = "pipelines"

	resource, identity := namespacedKubernetesResource(cluster, "prod", "pipelines", "nightly", ResourceTypeK8sJob, StatusOnline, data, labels)

	if resource.Type != ResourceTypeK8sJob {
		t.Fatalf("type = %q, want %q", resource.Type, ResourceTypeK8sJob)
	}
	if resource.Technology != "kubernetes" {
		t.Fatalf("technology = %q, want kubernetes", resource.Technology)
	}
	if resource.Name != "nightly" {
		t.Fatalf("name = %q, want nightly", resource.Name)
	}
	if resource.Status != StatusOnline {
		t.Fatalf("status = %q, want %q", resource.Status, StatusOnline)
	}
	if !resource.LastSeen.Equal(lastSeen) {
		t.Fatalf("lastSeen = %s, want cluster lastSeen %s", resource.LastSeen, lastSeen)
	}
	if resource.UpdatedAt.IsZero() {
		t.Fatal("expected UpdatedAt to be stamped")
	}
	if resource.Kubernetes == nil || resource.Kubernetes.Namespace != "pipelines" {
		t.Fatalf("expected Kubernetes facet with namespace, got %+v", resource.Kubernetes)
	}
	if len(resource.Tags) == 0 {
		t.Fatal("expected label-derived tags on the scaffold")
	}
	wantHostnames := []string{"nightly", "pipelines/nightly", "prod:nightly"}
	if len(identity.Hostnames) != len(wantHostnames) {
		t.Fatalf("identity hostnames = %v, want %v", identity.Hostnames, wantHostnames)
	}
	for i, want := range wantHostnames {
		if identity.Hostnames[i] != want {
			t.Fatalf("identity hostnames[%d] = %q, want %q", i, identity.Hostnames[i], want)
		}
	}
	if identity.ClusterName != "prod" {
		t.Fatalf("identity clusterName = %q, want prod", identity.ClusterName)
	}
}

// Storage models carry the timestamp of the poll that delivered them. The
// adapter must pass that sighting through — and preserve zero for never-seen
// entries — instead of fabricating a fresh one at conversion time, because
// the registry is rebuilt from the retained snapshot every cycle and a
// conversion-time stamp would report a dead source as freshly delivering.
func TestResourceFromStorageUsesModelSighting(t *testing.T) {
	t.Parallel()
	seen := time.Now().UTC().Add(-45 * time.Second).Truncate(time.Millisecond)
	storage := models.Storage{
		ID:       "cluster-a-pve-1-local",
		Name:     "local",
		Node:     "pve-1",
		Instance: "cluster-a",
		Type:     "dir",
		Status:   "available",
		LastSeen: seen,
	}

	resource, _ := resourceFromStorage(storage)
	if !resource.LastSeen.Equal(seen) {
		t.Fatalf("resource.LastSeen = %s, want the model sighting %s", resource.LastSeen, seen)
	}

	storage.LastSeen = time.Time{}
	resource, _ = resourceFromStorage(storage)
	if !resource.LastSeen.IsZero() {
		t.Fatalf("resource.LastSeen = %s, want zero for a never-seen storage entry", resource.LastSeen)
	}
}

// Docker containers are delivered wholesale with each host report, so the
// host's report timestamp is the container's sighting. Stamping conversion
// time instead would keep a container "fresh" forever after its host agent
// stopped reporting.
func TestResourceFromDockerContainerUsesHostSighting(t *testing.T) {
	t.Parallel()
	seen := time.Now().UTC().Add(-45 * time.Second).Truncate(time.Millisecond)
	container := models.DockerContainer{
		ID:    "abcdef123456",
		Name:  "web",
		State: "running",
	}
	host := models.DockerHost{
		ID:       "docker-1",
		Hostname: "docker-1",
		LastSeen: seen,
	}

	resource, _ := resourceFromDockerContainer(container, host)
	if !resource.LastSeen.Equal(seen) {
		t.Fatalf("resource.LastSeen = %s, want the host report sighting %s", resource.LastSeen, seen)
	}

	host.LastSeen = time.Time{}
	resource, _ = resourceFromDockerContainer(container, host)
	if !resource.LastSeen.IsZero() {
		t.Fatalf("resource.LastSeen = %s, want zero when the host has never reported", resource.LastSeen)
	}
}

func TestResourceFromHostCarriesReclaimableMemoryCache(t *testing.T) {
	t.Parallel()
	host := models.Host{
		ID:       "cache-host",
		Hostname: "cache-host",
		Platform: "linux",
		Status:   "online",
		Memory: models.Memory{
			Total: 16 << 30,
			Used:  6 << 30,
			Free:  4 << 30,
			Cache: 6 << 30,
			Usage: 37.5,
		},
	}

	resource, _ := resourceFromHost(host)
	if resource.Agent == nil || resource.Agent.Memory == nil {
		t.Fatal("expected agent memory payload")
	}
	if got, want := resource.Agent.Memory.Cache, int64(6<<30); got != want {
		t.Fatalf("agent memory cache = %d, want %d", got, want)
	}
	if sum := resource.Agent.Memory.Used + resource.Agent.Memory.Cache + resource.Agent.Memory.Free; sum > resource.Agent.Memory.Total {
		t.Fatalf("agent memory used+cache+free %d exceeds total %d", sum, resource.Agent.Memory.Total)
	}
}

func TestResourceFromDockerContainerAdvertisesUpdateCapabilityOnlyWithDigest(t *testing.T) {
	t.Parallel()
	now := time.Now().UTC()
	host := models.DockerHost{
		ID:       "docker-host-1",
		AgentID:  "agent-1",
		Hostname: "dock1",
		Runtime:  "docker",
		LastSeen: now,
	}

	withDigest, _ := resourceFromDockerContainer(models.DockerContainer{
		ID:    "abc123",
		Name:  "web",
		State: "running",
		Image: "example/web:latest",
		UpdateStatus: &models.DockerContainerUpdateStatus{
			UpdateAvailable: true,
			CurrentDigest:   "sha256:" + strings.Repeat("1", 64),
			LatestDigest:    "sha256:" + strings.Repeat("2", 64),
		},
	}, host)
	if got := capabilityNames(withDigest.Capabilities); !reflect.DeepEqual(got, []string{"stop", "restart", "update"}) {
		t.Fatalf("capabilities with detected update = %#v, want stop/restart/update", got)
	}
	for _, capability := range withDigest.Capabilities {
		if capability.Name != "update" {
			continue
		}
		if capability.InternalHandler != "docker.container.update" || capability.MinimumApprovalLevel != ApprovalAdmin || capability.AutoAuthorization != AutoAuthorizeLowRisk || !capability.SupportsRollback {
			t.Fatalf("update capability contract = %+v", capability)
		}
	}

	// The typed dispatch binds to the plan-observed digest; a report that
	// cannot state the current digest must not offer the action.
	withoutDigest, _ := resourceFromDockerContainer(models.DockerContainer{
		ID:    "abc124",
		Name:  "web2",
		State: "running",
		Image: "example/web:latest",
		UpdateStatus: &models.DockerContainerUpdateStatus{
			UpdateAvailable: true,
		},
	}, host)
	if got := capabilityNames(withoutDigest.Capabilities); !reflect.DeepEqual(got, []string{"stop", "restart"}) {
		t.Fatalf("capabilities without current digest = %#v, want stop/restart only", got)
	}

	current, _ := resourceFromDockerContainer(models.DockerContainer{
		ID:    "abc125",
		Name:  "web3",
		State: "running",
		Image: "example/web:latest",
		UpdateStatus: &models.DockerContainerUpdateStatus{
			CurrentDigest: "sha256:" + strings.Repeat("1", 64),
		},
	}, host)
	if got := capabilityNames(current.Capabilities); !reflect.DeepEqual(got, []string{"stop", "restart"}) {
		t.Fatalf("capabilities without available update = %#v, want stop/restart only", got)
	}
}

// The agent starts and checks the replacement only when the original was
// running (dockeragent updateContainerWithProgress). The description must not
// let a reader take an update for a way to bring a stopped container back.
func TestDockerUpdateCapabilitySaysAStoppedContainerStaysStopped(t *testing.T) {
	t.Parallel()
	host := models.DockerHost{
		ID:       "docker-host-1",
		AgentID:  "agent-1",
		Hostname: "dock1",
		Runtime:  "docker",
		LastSeen: time.Now().UTC(),
	}
	update := &models.DockerContainerUpdateStatus{
		UpdateAvailable: true,
		CurrentDigest:   "sha256:" + strings.Repeat("1", 64),
		LatestDigest:    "sha256:" + strings.Repeat("2", 64),
	}
	updateDescription := func(t *testing.T, state string, wantNames []string) string {
		t.Helper()
		resource, _ := resourceFromDockerContainer(models.DockerContainer{
			ID: "abc123", Name: "web", State: state, Image: "example/web:latest", UpdateStatus: update,
		}, host)
		if got := capabilityNames(resource.Capabilities); !reflect.DeepEqual(got, wantNames) {
			t.Fatalf("%s container capabilities = %#v, want %#v", state, got, wantNames)
		}
		for _, capability := range resource.Capabilities {
			if capability.Name == "update" {
				return capability.Description
			}
		}
		t.Fatalf("%s container advertises no update", state)
		return ""
	}

	for _, state := range []string{"exited", "created", "dead", "stopped"} {
		description := updateDescription(t, state, []string{"start", "update"})
		if !strings.Contains(description, "stays stopped") || !strings.Contains(description, "does not start it") {
			t.Fatalf("%s container update must say it stays stopped, got %q", state, description)
		}
		if strings.Contains(description, "rollback") {
			t.Fatalf("%s container update is not checked after it, so it must not promise a rollback: %q", state, description)
		}
	}

	running := updateDescription(t, "running", []string{"stop", "restart", "update"})
	if strings.Contains(running, "stays stopped") || !strings.Contains(running, "put the old container back") {
		t.Fatalf("running container update description = %q", running)
	}
	// Pulse keeps the old container, which shares its volumes with the new
	// one. Calling that a backup tells people their data is safe.
	if !strings.Contains(running, "not backed up") || strings.Contains(running, "automatic backup") {
		t.Fatalf("running container update must not promise a data backup: %q", running)
	}
}

func TestCollectInterfaceIDsOrdersPhysicalInterfacesFirst(t *testing.T) {
	t.Parallel()
	interfaces := []models.HostNetworkInterface{
		{Name: "br-8f2a1c3d", MAC: "02:42:aa:bb:cc:01", Addresses: []string{"172.18.0.1/16"}},
		{Name: "docker0", MAC: "02:42:aa:bb:cc:02", Addresses: []string{"172.17.0.1/16"}},
		{Name: "eth0", MAC: "aa:bb:cc:dd:ee:ff", Addresses: []string{"192.168.1.50/24"}},
	}

	ips, macs := collectInterfaceIDs(interfaces)

	if len(ips) != 3 || ips[0] != "192.168.1.50" {
		t.Fatalf("expected physical interface IP first, got %v", ips)
	}
	if ips[1] != "172.18.0.1" || ips[2] != "172.17.0.1" {
		t.Fatalf("expected bridge IPs to follow in report order, got %v", ips)
	}
	if len(macs) != 3 || macs[0] != "aa:bb:cc:dd:ee:ff" {
		t.Fatalf("expected physical interface MAC first, got %v", macs)
	}
}

func TestIdentityFromHostReportIPLeadsAddresses(t *testing.T) {
	t.Parallel()
	host := models.Host{
		Hostname: "multi-nic",
		ReportIP: "192.168.1.9",
		NetworkInterfaces: []models.HostNetworkInterface{
			{Name: "eth0", Addresses: []string{"2.2.2.10/24"}},
			{Name: "eth1", Addresses: []string{"192.168.1.9/24"}},
		},
	}

	identity := identityFromHost(host)
	if len(identity.IPAddresses) == 0 || identity.IPAddresses[0] != "192.168.1.9" {
		t.Fatalf("expected --report-ip to lead identity addresses, got %v", identity.IPAddresses)
	}
}

func TestCollectInterfaceIDsAllVirtualStillCollects(t *testing.T) {
	t.Parallel()
	interfaces := []models.HostNetworkInterface{
		{Name: "docker0", Addresses: []string{"172.17.0.1/16"}},
	}

	ips, _ := collectInterfaceIDs(interfaces)
	if len(ips) != 1 || ips[0] != "172.17.0.1" {
		t.Fatalf("expected virtual-only host to keep its address, got %v", ips)
	}
}

func TestIssue2757AgentDisplayPrefersNonContainerInterfaces(t *testing.T) {
	t.Parallel()
	for _, name := range []string{"eth0", "wlp2s0", "br0", "vmbr0", "bond0", "vlan100", "eth0.100", "tun0", "wg0"} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			host := models.Host{ID: "agent-a", Hostname: "agent", MachineID: "machine-a", NetworkInterfaces: []models.HostNetworkInterface{
				{Name: "podman0", MAC: "02:00:00:00:00:01", Addresses: []string{"10.88.0.1/16"}},
				{Name: name, MAC: "02:00:00:00:00:02", Addresses: []string{"192.0.2.80/24"}},
			}}
			before, err := json.Marshal(host)
			if err != nil {
				t.Fatal(err)
			}
			resource, identity := resourceFromHost(host)
			if !reflect.DeepEqual(identity.IPAddresses, []string{"192.0.2.80", "10.88.0.1"}) || identity.MachineID != "machine-a" || resource.Agent.AgentID != "agent-a" {
				t.Fatalf("agent display IPs or supplied identity changed: %+v", identity)
			}
			if !reflect.DeepEqual(identity.MACAddresses, []string{"02:00:00:00:00:01", "02:00:00:00:00:02"}) {
				t.Fatalf("display preference changed the legacy MAC sequence: %v", identity.MACAddresses)
			}
			host.ReportIP = "10.88.0.1"
			_, override := resourceFromHost(host)
			if !reflect.DeepEqual(override.IPAddresses, []string{"10.88.0.1", "192.0.2.80"}) {
				t.Fatalf("explicit report IP did not lead: %v", override.IPAddresses)
			}
			host.ReportIP = ""
			after, err := json.Marshal(host)
			if err != nil || string(before) != string(after) {
				t.Fatal("host input mutated")
			}
		})
	}
}

func TestIssue2757AgentDisplayKeepsSecondaryOnlyAddresses(t *testing.T) {
	t.Parallel()
	_, identity := resourceFromHost(models.Host{ID: "agent-a", NetworkInterfaces: []models.HostNetworkInterface{
		{Name: "podman0", Addresses: []string{"10.88.0.1/16"}},
		{Name: "veth0", Addresses: []string{"10.89.0.1/16"}},
	}})
	if !reflect.DeepEqual(identity.IPAddresses, []string{"10.88.0.1", "10.89.0.1"}) {
		t.Fatalf("secondary-only host lost addresses: %v", identity.IPAddresses)
	}
}

func TestPhysicalDiskWearoutFromSMARTAttributesClampsExhaustedMedia(t *testing.T) {
	t.Parallel()
	percentageUsed := 143
	got := physicalDiskWearoutFromSMARTAttributes(&models.SMARTAttributes{
		PercentageUsed: &percentageUsed,
	})
	if got != 0 {
		t.Fatalf("wearout remaining = %d, want 0 for percentage-used above 100", got)
	}
}

func TestResourceAdaptersPreserveUnavailableMemoryAsRawEvidence(t *testing.T) {
	t.Parallel()
	unavailable := models.UnavailableMemory(8 << 30)

	hostResource, _ := resourceFromHost(models.Host{
		ID:       "agent-1501",
		Hostname: "linux-host",
		Memory:   unavailable,
	})
	if hostResource.Metrics == nil || hostResource.Metrics.Memory != nil {
		t.Fatalf("agent metrics = %+v, want unavailable memory omitted", hostResource.Metrics)
	}
	if hostResource.Agent == nil || hostResource.Agent.Memory == nil ||
		!hostResource.Agent.Memory.UsageUnavailable {
		t.Fatalf("agent raw memory = %+v, want explicit unavailable evidence", hostResource.Agent)
	}

	vmResource, _ := resourceFromVM(models.VM{
		VMID:   1501,
		Name:   "linux-guest",
		Memory: unavailable,
	})
	if vmResource.Metrics == nil || vmResource.Metrics.Memory != nil {
		t.Fatalf("Proxmox metrics = %+v, want unavailable memory omitted", vmResource.Metrics)
	}
	if vmResource.Proxmox == nil || vmResource.Proxmox.Memory == nil ||
		!vmResource.Proxmox.Memory.UsageUnavailable {
		t.Fatalf("Proxmox raw memory = %+v, want explicit unavailable evidence", vmResource.Proxmox)
	}

	dockerResource, _ := resourceFromDockerHost(models.DockerHost{
		ID:       "docker-1501",
		Hostname: "docker-host",
		Memory:   unavailable,
	})
	if dockerResource.Metrics == nil || dockerResource.Metrics.Memory != nil {
		t.Fatalf("Docker metrics = %+v, want unavailable memory omitted", dockerResource.Metrics)
	}
	if dockerResource.Docker == nil || dockerResource.Docker.Memory == nil ||
		!dockerResource.Docker.Memory.UsageUnavailable {
		t.Fatalf("Docker raw memory = %+v, want explicit unavailable evidence", dockerResource.Docker)
	}
}

// Proxmox guest adapters must publish the node-independent identity key so
// canonical ID derivation survives live migration (#1669); guests without an
// instance+VMID stay keyless and fall back to source-specific derivation.
func TestResourceFromGuestSetsProxmoxGuestKey(t *testing.T) {
	t.Parallel()
	_, vmIdentity := resourceFromVM(models.VM{ID: "delly:pve1:100", VMID: 100, Name: "web-vm", Node: "pve1", Instance: "delly"})
	if want := ProxmoxGuestIdentityKey("delly", 100); vmIdentity.ProxmoxGuestKey != want {
		t.Fatalf("VM ProxmoxGuestKey = %q, want %q", vmIdentity.ProxmoxGuestKey, want)
	}

	_, ctIdentity := resourceFromContainer(models.Container{ID: "delly:pve1:112", VMID: 112, Name: "debian-ct", Node: "pve1", Instance: "delly"})
	if want := ProxmoxGuestIdentityKey("delly", 112); ctIdentity.ProxmoxGuestKey != want {
		t.Fatalf("container ProxmoxGuestKey = %q, want %q", ctIdentity.ProxmoxGuestKey, want)
	}

	_, keyless := resourceFromVM(models.VM{ID: "legacy-opaque-id", Name: "old-vm"})
	if keyless.ProxmoxGuestKey != "" {
		t.Fatalf("keyless VM must not carry a guest key, got %q", keyless.ProxmoxGuestKey)
	}
}

func TestUnraidArrayDiskCountAdapters(t *testing.T) {
	t.Parallel()
	for _, count := range []*int{nil, new(int), func() *int { n := 3; return &n }()} {
		host := models.Host{ID: "pool-only", Hostname: "pool-only", Unraid: &models.HostUnraidStorage{NumDisks: count}}
		resource, _ := resourceFromHost(host)
		storage, _ := resourceFromHostUnraidStorage(host)
		if !reflect.DeepEqual(resource.Agent.Unraid.NumDisks, count) || !reflect.DeepEqual(storage.Storage.NumDisks, count) {
			t.Fatalf("adapters lost disk count %v", count)
		}
	}
}

func TestProviderURLHostnamePreservesIPv6(t *testing.T) {
	t.Parallel()
	for _, test := range []struct{ endpoint, want string }{
		{"https://[fd00::13]:8007", "fd00::13"},
		{"https://[::1]:8007", "::1"},
		{"https://backup-host.local:8007", "backup-host.local"},
		{"https://10.2.0.13:8007", "10.2.0.13"},
	} {
		if got := extractHostname(test.endpoint); got != test.want {
			t.Errorf("extractHostname(%q) = %q, want %q", test.endpoint, got, test.want)
		}
	}
}

func TestHostUpdateEvidenceSurvivesCanonicalAdapterViewAndClone(t *testing.T) {
	t.Parallel()
	expected := func() *models.AgentUpdateStatus {
		checked, attempted, succeeded := time.Unix(100, 0).UTC(), time.Unix(200, 0).UTC(), time.Unix(300, 0).UTC()
		return &models.AgentUpdateStatus{State: "error", AutoUpdate: true, UpdatedFrom: "6.6.0", AvailableVersion: "6.7.0",
			LastCheckedAt: &checked, LastAttemptAt: &attempted, LastSuccessAt: &succeeded, LastError: "helper restored the previous executable"}
	}
	host := models.Host{ID: "updater-host", Hostname: "updater.example.test", AgentVersion: "6.6.0", Status: "online", AgentUpdate: expected()}
	record := HostIngestRecord(host)
	view := NewHostView(&record.Resource)
	if got := view.AgentUpdate(); !reflect.DeepEqual(got, expected()) {
		t.Fatalf("canonical updater evidence=%+v, want %+v", got, expected())
	}
	host.AgentUpdate.LastError = "source mutated"
	*host.AgentUpdate.LastCheckedAt = time.Unix(999, 0)
	if got := view.AgentUpdate(); !reflect.DeepEqual(got, expected()) {
		t.Fatalf("source mutation changed canonical updater evidence: %+v", got)
	}
	got := view.AgentUpdate()
	got.LastError = "reader mutated"
	*got.LastAttemptAt = time.Unix(999, 0)
	*got.LastSuccessAt = time.Unix(999, 0)
	if got := view.AgentUpdate(); !reflect.DeepEqual(got, expected()) {
		t.Fatalf("view mutation changed canonical updater evidence: %+v", got)
	}
	if NewHostView(&Resource{Agent: &AgentData{}}).AgentUpdate() != nil {
		t.Fatal("absent updater status became evidence")
	}
}

// #1815: the guest's backup to the primary store succeeded, then the sync that
// copies it to the second store failed. The failure belongs to the store the
// sync writes to, as its own incident, and leaves the primary store clean.
func TestResourceFromPBSDatastoreRaisesIncidentForFailedSync(t *testing.T) {
	t.Parallel()
	now := time.Date(2026, 11, 3, 6, 0, 0, 0, time.UTC)
	sync := pbsJobEvidence("s-offsite", "sync", "offsite", "critical", now.Add(-time.Hour))
	sync.Remote = "pbs-main"
	instance := models.PBSInstance{
		ID:       "pbs-1",
		Name:     "pbs-main",
		LastSeen: now,
		JobHealthEvidence: []models.PBSJobHealthEvidence{
			pbsJobEvidence("backup:vm/100", "backup", "main", "healthy", now.Add(-2*time.Hour)),
			sync,
		},
	}

	offsite, _ := resourceFromPBSDatastore(instance, models.PBSDatastore{Name: "offsite", Status: "available", Total: 100, Used: 10})
	if len(offsite.Incidents) != 1 {
		t.Fatalf("expected one job incident on the sync's store, got %+v", offsite.Incidents)
	}
	incident := offsite.Incidents[0]
	if incident.Code != PBSJobFailedIncidentCode || incident.Severity != storagehealth.RiskWarning {
		t.Fatalf("incident = %+v, want a warning %s", incident, PBSJobFailedIncidentCode)
	}
	if want := "Sync job s-offsite failed on datastore offsite (copying from pbs-main)"; incident.Summary != want {
		t.Fatalf("summary = %q, want %q", incident.Summary, want)
	}
	if incident.NativeID != "pbs-datastore:offsite:job:sync:s-offsite" {
		t.Fatalf("native id = %q", incident.NativeID)
	}
	if !incident.StartedAt.Equal(now.Add(-time.Hour)) {
		t.Fatalf("started at = %v, want the failed run's end", incident.StartedAt)
	}
	if offsite.Status != StatusWarning {
		t.Fatalf("status = %q, want %q", offsite.Status, StatusWarning)
	}
	if got := IncidentCategoryForResource(&offsite, incident); got != IncidentCategoryRecoverability {
		t.Fatalf("category = %q, want %q", got, IncidentCategoryRecoverability)
	}

	main, _ := resourceFromPBSDatastore(instance, models.PBSDatastore{Name: "main", Status: "available", Total: 100, Used: 10})
	if len(main.Incidents) != 0 || main.Status != StatusOnline {
		t.Fatalf("primary store must stay clean, got status %q incidents %+v", main.Status, main.Incidents)
	}
}

// A push job copies the datastore out, so the message must not say it copies in.
func TestResourceFromPBSDatastorePushSyncNamesItsTarget(t *testing.T) {
	t.Parallel()
	now := time.Date(2026, 12, 20, 6, 0, 0, 0, time.UTC)
	sync := pbsJobEvidence("s-push", "sync", "main", "critical", now.Add(-time.Hour))
	sync.Remote, sync.SyncDirection = "offsite", "push"
	instance := models.PBSInstance{ID: "pbs-1", Name: "pbs-main", LastSeen: now, JobHealthEvidence: []models.PBSJobHealthEvidence{sync}}
	main, _ := resourceFromPBSDatastore(instance, models.PBSDatastore{Name: "main", Status: "available", Total: 100, Used: 10})
	if len(main.Incidents) != 1 || main.Incidents[0].Summary != "Sync job s-push failed on datastore main (copying to offsite)" {
		t.Fatalf("incidents = %+v", main.Incidents)
	}
}

func TestHostReportCadenceFollowsEachResource(t *testing.T) {
	t.Parallel()
	now := time.Now().UTC()
	builders := []struct {
		name  string
		build func(models.Host) (Resource, ResourceIdentity)
	}{
		{"agent", resourceFromHost},
		{"smart-disk", func(host models.Host) (Resource, ResourceIdentity) {
			return resourceFromHostSMARTDisk(host, models.HostDiskSMART{Device: "/dev/sda", Serial: "cadence-smart", Model: "Synthetic SMART disk", Health: "PASSED", Temperature: 37})
		}},
		{"unraid-array", resourceFromHostUnraidStorage},
		{"unraid-cache", func(host models.Host) (Resource, ResourceIdentity) {
			return resourceFromHostUnraidCacheStorage(host, models.HostUnraidDisk{Name: "cache", Device: "/dev/sdb", Role: "cache", Status: "online", Serial: "cadence-cache"})
		}},
		{"unraid-disk", func(host models.Host) (Resource, ResourceIdentity) {
			return resourceFromHostUnraidPhysicalDisk(host, models.HostUnraidDisk{Name: "disk1", Device: "/dev/sdc", Role: "data", Status: "online", Serial: "cadence-array", Model: "Synthetic array disk", Temperature: 35})
		}},
	}
	for _, tc := range []struct {
		name     string
		interval int
		floor    time.Duration
		want     time.Duration
	}{
		{"slow", 120, 0, 4 * time.Minute},
		{"long", 600, 0, 20 * time.Minute},
		{"fast-default-floor", 10, 0, time.Minute},
		{"missing", 0, 0, time.Minute},
		{"invalid", -120, 0, time.Minute},
		{"configured-floor", 120, 10 * time.Minute, 10 * time.Minute},
	} {
		for _, builder := range builders {
			t.Run(tc.name+"/"+builder.name, func(t *testing.T) {
				numDisks := 2
				host := models.Host{
					ID: "cadence-host", Hostname: "cadence-host", MachineID: "cadence-machine", Status: "online", LastSeen: now, IntervalSeconds: tc.interval,
					Unraid: &models.HostUnraidStorage{ArrayStarted: true, ArrayState: "STARTED", NumProtected: 1, NumDisks: &numDisks},
				}
				resource, identity := builder.build(host)
				wantInterval := int64(max(tc.interval, 0))
				if got := resource.SourceStatus[SourceAgent].ExpectedUpdateIntervalSeconds; got != wantInterval {
					t.Fatalf("report cadence = %d, want %d", got, wantInterval)
				}
				thresholds := map[DataSource]time.Duration{SourceAgent: tc.floor}
				rr := NewRegistryWithStaleThresholds(nil, thresholds)
				id := rr.ingest(SourceAgent, "cadence-source", resource, identity)
				if got := sourceStaleThreshold(SourceAgent, resource.SourceStatus[SourceAgent], thresholds); got != tc.want {
					t.Fatalf("freshness window = %s, want %s", got, tc.want)
				}
				rr.MarkStale(now.Add(tc.want), nil)
				fresh, ok := rr.Get(id)
				if !ok || fresh.SourceStatus[SourceAgent].Status != "online" || fresh.Status != resource.Status || fresh.LastSeen != host.LastSeen {
					t.Fatalf("on-schedule observation changed: %+v", fresh)
				}
				// The REST registry rebuild must retain this per-source evidence,
				// without referring back to a host row or taking a fleet-wide max.
				encoded, err := json.Marshal(rr.List())
				if err != nil {
					t.Fatal(err)
				}
				var decoded []Resource
				if err := json.Unmarshal(encoded, &decoded); err != nil {
					t.Fatal(err)
				}
				rebuilt := NewRegistryWithStaleThresholds(nil, thresholds)
				rebuilt.IngestResources(decoded)
				rebuilt.MarkStale(now.Add(tc.want+time.Second), nil)
				late, ok := rebuilt.Get(id)
				if !ok || late.SourceStatus[SourceAgent].Status != "stale" || late.SourceStatus[SourceAgent].ExpectedUpdateIntervalSeconds != wantInterval {
					t.Fatalf("missed reports did not become stale: %+v", late)
				}
				health := EvaluateResourceHealth(*late, nil, now.Add(tc.want+time.Second))
				if health.Verdict != HealthStale {
					t.Fatalf("late health = %+v, want telemetry_stale", health)
				}
				resource.LastSeen = now.Add(tc.want + 2*time.Second)
				rebuilt.IngestRecords(SourceAgent, []IngestRecord{{SourceID: "cadence-source", Resource: resource, Identity: identity}})
				recovered, ok := rebuilt.Get(id)
				if !ok || recovered.SourceStatus[SourceAgent].Status != "online" || recovered.Status != resource.Status || recovered.LastSeen != resource.LastSeen {
					t.Fatalf("new report did not recover the same resource: %+v", recovered)
				}
				alerts := []ResourceHealthAlert{{ResourceID: id, Level: "critical", Type: "temperature"}}
				if health := EvaluateResourceHealth(*recovered, alerts, resource.LastSeen); health.Verdict != HealthCritical {
					t.Fatalf("freshness hid a live alert: %+v", health)
				}
			})
		}
	}
}

func TestHostReportCadenceRemainsPerReporterAndUpdates(t *testing.T) {
	t.Parallel()
	now := time.Now().UTC()
	slow := models.Host{
		ID: "slow", Hostname: "slow", MachineID: "cadence-slow", Status: "online", IntervalSeconds: 120, LastSeen: now.Add(-90 * time.Second),
		Sensors: models.HostSensorSummary{SMART: []models.HostDiskSMART{{Device: "/dev/sda", Serial: "cadence-slow-disk", Model: "Synthetic disk", Health: "PASSED", Temperature: 37}}},
	}
	fast := models.Host{ID: "fast", Hostname: "fast", MachineID: "cadence-fast", Status: "online", IntervalSeconds: 30, LastSeen: slow.LastSeen}
	unknown := models.Host{ID: "unknown", Hostname: "unknown", MachineID: "cadence-unknown", Status: "online", LastSeen: slow.LastSeen}
	rr := NewRegistry(nil)
	snapshot := models.StateSnapshot{Hosts: []models.Host{slow, fast, unknown}, Nodes: []models.Node{{ID: "pve-source", Name: "pve-node", Status: "online", LastSeen: slow.LastSeen}}}
	rr.IngestSnapshot(snapshot)
	ids := map[string]string{}
	for _, resource := range rr.List() {
		ids[resource.Name] = resource.ID
		switch resource.Name {
		case "slow", "Synthetic disk":
			if resource.SourceStatus[SourceAgent].Status != "online" || EvaluateResourceHealth(resource, nil, now).Verdict != HealthOK {
				t.Fatalf("120-second report is stale at 90 seconds: %+v", resource)
			}
		case "fast", "unknown":
			if resource.SourceStatus[SourceAgent].Status != "stale" {
				t.Fatalf("another reporter inherited slow cadence: %+v", resource)
			}
		case "pve-node":
			if resource.SourceStatus[SourceProxmox].Status != "stale" {
				t.Fatalf("agent cadence relaxed the provider: %+v", resource)
			}
		default:
			t.Fatalf("unexpected resource: %+v", resource)
		}
	}
	if len(ids) != 5 {
		t.Fatalf("inventory = %v, want host/disk and independent controls", ids)
	}
	// A newly reported shorter interval replaces, rather than retaining, the
	// previous cadence on both the host and its inventory.
	slow.IntervalSeconds = 30
	snapshot.Hosts[0] = slow
	rr.IngestSnapshot(snapshot)
	for _, name := range []string{"slow", "Synthetic disk"} {
		resource, ok := rr.Get(ids[name])
		if !ok || resource.SourceStatus[SourceAgent].ExpectedUpdateIntervalSeconds != 30 || resource.SourceStatus[SourceAgent].Status != "stale" {
			t.Fatalf("shorter report cadence retained old grace: %+v", resource)
		}
	}
	slow.LastSeen = now
	snapshot.Hosts[0] = slow
	rr.IngestSnapshot(snapshot)
	for _, name := range []string{"slow", "Synthetic disk"} {
		resource, ok := rr.Get(ids[name])
		if !ok || resource.SourceStatus[SourceAgent].Status != "online" || EvaluateResourceHealth(*resource, nil, now).Verdict != HealthOK {
			t.Fatalf("current report did not restore the same inventory: %+v", resource)
		}
	}
}

func TestProxmoxGuestInterfacesCarryBridgeAndVLAN(t *testing.T) {
	t.Parallel()
	interfaces := []models.GuestNetworkInterface{
		{Name: "ens18", MAC: "BC:24:11:00:00:01", Addresses: []string{"10.0.30.5"}, Bridge: " vmbr0 ", VLAN: 30, Firewall: true},
		{Name: "net1", MAC: "BC:24:11:00:00:02", Addresses: []string{}, Bridge: "vmbr1"},
		// A tag or firewall flag without a bridge names no network.
		{Name: "eth9", Addresses: []string{"10.0.0.9"}, VLAN: 12, Firewall: true},
		{Name: "eth8", Bridge: "vmbr0", VLAN: 5000},
	}

	vm, _ := resourceFromVM(models.VM{ID: "pve-node1-100", VMID: 100, Name: "vm", Node: "node1", Instance: "pve", Type: "qemu", NetworkInterfaces: interfaces})
	ct, _ := resourceFromContainer(models.Container{ID: "pve-node1-200", VMID: 200, Name: "ct", Node: "node1", Instance: "pve", Type: "lxc", NetworkInterfaces: interfaces})

	for name, resource := range map[string]Resource{"vm": vm, "container": ct} {
		if resource.Proxmox == nil || len(resource.Proxmox.NetworkInterfaces) != 4 {
			t.Fatalf("%s: interfaces = %+v", name, resource.Proxmox)
		}
		got := resource.Proxmox.NetworkInterfaces
		if got[0].Bridge != "vmbr0" || got[0].VLAN != 30 || !got[0].Firewall {
			t.Fatalf("%s: tagged interface = %+v", name, got[0])
		}
		if got[1].Bridge != "vmbr1" || got[1].VLAN != 0 || got[1].Firewall {
			t.Fatalf("%s: untagged interface = %+v", name, got[1])
		}
		if got[2].Bridge != "" || got[2].VLAN != 0 || got[2].Firewall {
			t.Fatalf("%s: an interface with no bridge must carry no placement: %+v", name, got[2])
		}
		if got[3].Bridge != "vmbr0" || got[3].VLAN != 0 {
			t.Fatalf("%s: an out-of-range tag must be dropped: %+v", name, got[3])
		}
	}

	payload, err := json.Marshal(vm.Proxmox.NetworkInterfaces[:3])
	if err != nil {
		t.Fatal(err)
	}
	wire := string(payload)
	if !strings.Contains(wire, `"bridge":"vmbr0","vlan":30,"firewall":true`) {
		t.Fatalf("wire payload lacks the placement fields: %s", wire)
	}
	if strings.Count(wire, `"vlan"`) != 1 || strings.Count(wire, `"firewall"`) != 1 || strings.Count(wire, `"bridge"`) != 2 {
		t.Fatalf("empty placement fields must be omitted: %s", wire)
	}
}

// A container that uses another container's network has no attachments and no
// ports of its own. The network mode is the only fact that says whose network
// it is on, so it has to reach the resource as the runtime wrote it.
func TestDockerContainerResourceCarriesNetworkMode(t *testing.T) {
	t.Parallel()
	vpnID := strings.Repeat("ab", 32)
	host := models.DockerHost{ID: "docker-host-1", AgentID: "agent-1", Hostname: "tower", CPUs: 4}

	shared, _ := resourceFromDockerContainer(models.DockerContainer{ID: "c-torrent", Name: "qbittorrent", State: "running", NetworkMode: " container:" + vpnID + " "}, host)
	named, _ := resourceFromDockerContainer(models.DockerContainer{ID: "c-app", Name: "app", State: "running", NetworkMode: "Media_Net", Networks: []models.DockerContainerNetworkLink{{Name: "Media_Net", IPv4: "172.20.0.4"}}}, host)
	unreported, _ := resourceFromDockerContainer(models.DockerContainer{ID: "c-old", Name: "legacy", State: "running"}, host)

	if shared.Docker == nil || shared.Docker.NetworkMode != "container:"+vpnID {
		t.Fatalf("shared network mode = %+v", shared.Docker)
	}
	if len(shared.Docker.Networks) != 0 || len(shared.Docker.Ports) != 0 {
		t.Fatalf("a container in another's network has none of its own: %+v", shared.Docker)
	}
	if named.Docker == nil || named.Docker.NetworkMode != "Media_Net" {
		t.Fatalf("a network name must keep its case: %+v", named.Docker)
	}
	if unreported.Docker == nil || unreported.Docker.NetworkMode != "" {
		t.Fatalf("an unreported mode must stay empty: %+v", unreported.Docker)
	}

	wire, err := json.Marshal(shared.Docker)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(wire), `"networkMode":"container:`+vpnID+`"`) {
		t.Fatalf("wire payload lacks the network mode: %s", wire)
	}
	old, err := json.Marshal(unreported.Docker)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(old), `"networkMode"`) {
		t.Fatalf("an unreported mode must be omitted: %s", old)
	}

	// The clone the registry hands to readers keeps it.
	if clone := cloneDockerData(shared.Docker); clone == nil || clone.NetworkMode != shared.Docker.NetworkMode {
		t.Fatalf("clone dropped the network mode: %+v", clone)
	}
}

// A host's default gateway and DNS servers are the only statement Pulse has
// of where a machine sends traffic for other networks and where it resolves
// names, so they reach the agent facet unchanged and survive the clone and
// the read-state view.
func TestHostResourceCarriesDefaultGatewaysAndDNSServers(t *testing.T) {
	t.Parallel()
	host := models.Host{
		ID:              "host-1",
		Hostname:        "tower",
		Status:          "online",
		DefaultGateways: []models.HostDefaultGateway{{Address: " 192.168.0.1 ", Interface: "eth0"}, {Address: "  "}},
		DNSServers:      []string{"192.168.0.53", "1.1.1.1"},
	}
	resource, _ := resourceFromHost(host)
	if resource.Agent == nil {
		t.Fatal("host resource has no agent facet")
	}
	wantGateways := []NetworkGateway{{Address: "192.168.0.1", Interface: "eth0"}}
	if !reflect.DeepEqual(resource.Agent.DefaultGateways, wantGateways) {
		t.Fatalf("gateways = %+v, want %+v", resource.Agent.DefaultGateways, wantGateways)
	}
	if !reflect.DeepEqual(resource.Agent.DNSServers, []string{"192.168.0.53", "1.1.1.1"}) {
		t.Fatalf("DNS servers = %v", resource.Agent.DNSServers)
	}

	wire, err := json.Marshal(resource.Agent)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(wire), `"defaultGateways":[{"address":"192.168.0.1","interface":"eth0"}]`) ||
		!strings.Contains(string(wire), `"dnsServers":["192.168.0.53","1.1.1.1"]`) {
		t.Fatalf("wire payload lacks the routing fields: %s", wire)
	}

	clone := cloneAgentData(resource.Agent)
	resource.Agent.DefaultGateways[0].Address = "mutated"
	resource.Agent.DNSServers[0] = "mutated"
	if clone.DefaultGateways[0].Address != "192.168.0.1" || clone.DNSServers[0] != "192.168.0.53" {
		t.Fatalf("clone shares the routing lists: %+v %v", clone.DefaultGateways, clone.DNSServers)
	}

	view := HostView{r: &Resource{Agent: clone}}
	if got := view.DefaultGateways(); !reflect.DeepEqual(got, wantGateways) {
		t.Fatalf("view gateways = %+v", got)
	}
	if got := view.DNSServers(); !reflect.DeepEqual(got, []string{"192.168.0.53", "1.1.1.1"}) {
		t.Fatalf("view DNS servers = %v", got)
	}

	// An agent that reported neither leaves both absent from the payload.
	older, _ := resourceFromHost(models.Host{ID: "host-2", Hostname: "mac-mini", Status: "online"})
	olderWire, err := json.Marshal(older.Agent)
	if err != nil {
		t.Fatal(err)
	}
	if older.Agent.DefaultGateways != nil || older.Agent.DNSServers != nil ||
		strings.Contains(string(olderWire), "defaultGateways") || strings.Contains(string(olderWire), "dnsServers") {
		t.Fatalf("unreported routing must be omitted: %s", olderWire)
	}
}

func TestContainerOffersTheUpdatesItsNodeFoundInside(t *testing.T) {
	now := time.Now().UTC()
	container := func(change func(*models.Container)) models.Container {
		ct := models.Container{
			ID: "pve:node:105", VMID: 105, Name: "pihole", Node: "node", Instance: "pve", Status: "running", Type: "lxc", PackageUpdateAgentID: "agent-1",
			PackageUpdates: &models.HostPackageUpdateStatus{Supported: true, Manager: "apt", InventoryHash: "sha256:" + strings.Repeat("a", 64), PendingCount: 2, CheckedAt: now, ObservedAt: now},
		}
		if change != nil {
			change(&ct)
		}
		return ct
	}
	for name, test := range map[string]struct {
		change func(*models.Container)
		offers string
	}{
		"waiting":         {offers: "install_os_updates"},
		"nothing waiting": {change: func(ct *models.Container) { ct.PackageUpdates.PendingCount = 0 }, offers: "check_os_updates"},
		"stopped":         {change: func(ct *models.Container) { ct.Status = "stopped" }},
		"locked":          {change: func(ct *models.Container) { ct.Lock = "backup" }},
		"template":        {change: func(ct *models.Container) { ct.Template = true }},
		"no agent":        {change: func(ct *models.Container) { ct.PackageUpdateAgentID = "" }},
		"old report":      {change: func(ct *models.Container) { ct.PackageUpdates.ObservedAt = now.Add(-24 * time.Hour) }},
	} {
		resource, _ := resourceFromContainer(container(test.change))
		var offered []string
		for _, capability := range resource.Capabilities {
			if capability.InternalHandler == "host.package_updates" {
				if capability.MinimumApprovalLevel != ApprovalAdmin || len(capability.Params) != 0 {
					t.Errorf("%s: %+v", name, capability)
				}
				offered = append(offered, capability.Name)
			}
		}
		if strings.Join(offered, ",") != test.offers {
			t.Errorf("%s: offers %v", name, offered)
		}
		if resource.Proxmox == nil || resource.Proxmox.PackageUpdates == nil {
			t.Errorf("%s: updates are missing from the resource", name)
		}
	}
}
