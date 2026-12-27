package unifiedresources

import (
	"time"

	"github.com/rcourtman/pulse-go-rewrite/internal/models"
	"github.com/rcourtman/pulse-go-rewrite/pkg/agents/filesystem"
	"github.com/rcourtman/pulse-go-rewrite/pkg/diskinventory"
)

func cloneResourcePtr(in *Resource) *Resource {
	if in == nil {
		return nil
	}
	out := cloneResource(in)
	return &out
}

func cloneResource(in *Resource) Resource {
	if in == nil {
		return Resource{}
	}
	out := cloneResourceData(in)
	RefreshCanonicalMetadata(&out)
	return out
}

// cloneMaterializedResource is only for registry bulk reads after canonical
// metadata has been refreshed under the registry write lock. Arbitrary callers
// must use cloneResource, which still derives metadata from the current input.
// Copy the derived blocks too: a List consumer must not mutate registry policy,
// identity aliases or the detached typed view through its returned resource.
func cloneMaterializedResource(in *Resource) Resource {
	if in == nil {
		return Resource{}
	}
	out := cloneResourceData(in)
	if in.Canonical != nil {
		canonical := *in.Canonical
		canonical.Aliases = cloneStringSlice(in.Canonical.Aliases)
		canonical.SupersededIDs = cloneStringSlice(in.Canonical.SupersededIDs)
		out.Canonical = &canonical
	}
	out.Policy = CloneResourcePolicy(in.Policy)
	return out
}

func cloneMaterializedResourcePtr(in *Resource) *Resource {
	if in == nil {
		return nil
	}
	out := cloneMaterializedResource(in)
	return &out
}

// cloneResourceData owns the same native payload detachments for refreshed and
// already-materialized clones. It does not decide whether metadata is current.
func cloneResourceData(in *Resource) Resource {

	out := *in
	out.DiscoveryTarget = cloneDiscoveryTarget(in.DiscoveryTarget)
	out.MetricsTarget = cloneMetricsTarget(in.MetricsTarget)
	out.SupersededCanonicalIDs = cloneStringSlice(in.SupersededCanonicalIDs)
	out.PlatformScopes = cloneStringSlice(in.PlatformScopes)
	out.Sources = cloneDataSourceSlice(in.Sources)
	out.SourceStatus = cloneSourceStatusMap(in.SourceStatus)
	out.Identity = cloneResourceIdentity(in.Identity)
	out.Metrics = cloneResourceMetrics(in.Metrics)
	out.ParentID = cloneStringPtr(in.ParentID)
	out.parentBySource = cloneParentBySourceMap(in.parentBySource)
	out.linkFolds = cloneManualLinkFolds(in.linkFolds)
	out.Tags = cloneStringSlice(in.Tags)
	out.Incidents = cloneResourceIncidentSlice(in.Incidents)
	out.Relationships = cloneResourceRelationshipSlice(in.Relationships)
	out.Proxmox = cloneProxmoxData(in.Proxmox)
	out.Storage = cloneStorageMeta(in.Storage)
	out.Agent = cloneAgentData(in.Agent)
	out.Docker = cloneDockerData(in.Docker)
	out.PBS = clonePBSData(in.PBS)
	out.PMG = clonePMGData(in.PMG)
	out.Kubernetes = cloneK8sData(in.Kubernetes)
	out.PhysicalDisk = clonePhysicalDiskMeta(in.PhysicalDisk)
	out.Ceph = cloneCephMeta(in.Ceph)
	out.TrueNAS = cloneTrueNASData(in.TrueNAS)
	out.VMware = cloneVMwareData(in.VMware)
	if in.VirtualMachine != nil {
		virtualMachine := *in.VirtualMachine
		out.VirtualMachine = &virtualMachine
	}
	out.Availability = cloneAvailabilityData(in.Availability)
	out.AvailabilityChecks = cloneAvailabilityDataSlice(in.AvailabilityChecks)
	out.FacetCounts = resourceFacetCounts(out)
	return out
}

func resourceFacetCounts(resource Resource) ResourceFacetCounts {
	return ResourceFacetCounts{
		RecentChanges:      len(resource.RecentChanges),
		AvailabilityChecks: len(AvailabilityChecksForResource(resource)),
	}
}

func cloneParentBySourceMap(in map[DataSource]string) map[DataSource]string {
	if len(in) == 0 {
		if in == nil {
			return nil
		}
		return map[DataSource]string{}
	}
	out := make(map[DataSource]string, len(in))
	for source, parentID := range in {
		out[source] = parentID
	}
	return out
}

func cloneDiscoveryTarget(in *DiscoveryTarget) *DiscoveryTarget {
	if in == nil {
		return nil
	}
	out := *in
	return &out
}

func cloneMetricsTarget(in *MetricsTarget) *MetricsTarget {
	if in == nil {
		return nil
	}
	out := *in
	return &out
}

func cloneTimePtr(in *time.Time) *time.Time {
	if in == nil {
		return nil
	}
	out := *in
	return &out
}

func cloneResourceIdentity(in ResourceIdentity) ResourceIdentity {
	out := in
	out.Hostnames = cloneStringSlice(in.Hostnames)
	out.IPAddresses = cloneStringSlice(in.IPAddresses)
	out.MACAddresses = cloneStringSlice(in.MACAddresses)
	return out
}

func cloneResourceMetrics(in *ResourceMetrics) *ResourceMetrics {
	if in == nil {
		return nil
	}
	out := *in
	out.CPU = cloneMetricValue(in.CPU)
	out.Memory = cloneMetricValue(in.Memory)
	out.Disk = cloneMetricValue(in.Disk)
	out.NetIn = cloneMetricValue(in.NetIn)
	out.NetOut = cloneMetricValue(in.NetOut)
	out.DiskRead = cloneMetricValue(in.DiskRead)
	out.DiskWrite = cloneMetricValue(in.DiskWrite)
	out.NetInObservedAt = cloneTimePtr(in.NetInObservedAt)
	out.NetOutObservedAt = cloneTimePtr(in.NetOutObservedAt)
	out.DiskReadObservedAt = cloneTimePtr(in.DiskReadObservedAt)
	out.DiskWriteObservedAt = cloneTimePtr(in.DiskWriteObservedAt)
	return &out
}

func cloneMetricValue(in *MetricValue) *MetricValue {
	if in == nil {
		return nil
	}
	out := *in
	out.Used = cloneInt64Ptr(in.Used)
	out.Total = cloneInt64Ptr(in.Total)
	out.Free = cloneInt64Ptr(in.Free)
	return &out
}

func cloneProxmoxData(in *ProxmoxData) *ProxmoxData {
	if in == nil {
		return nil
	}
	out := *in
	if in.Memory != nil {
		memory := *in.Memory
		out.Memory = &memory
	}
	out.Temperature = cloneFloat64Ptr(in.Temperature)
	out.TemperatureDetails = cloneTemperature(in.TemperatureDetails)
	out.CPUInfo = cloneCPUInfo(in.CPUInfo)
	out.LoadAverage = cloneFloat64Slice(in.LoadAverage)
	out.NodeAliases = cloneStringSlice(in.NodeAliases)
	out.NetworkInterfaces = cloneNetworkInterfaces(in.NetworkInterfaces)
	out.Accelerators = cloneStringSlice(in.Accelerators)
	out.DockerCheckedAt = cloneTimePtr(in.DockerCheckedAt)
	out.TemperatureMonitoringEnabled = cloneBoolPtr(in.TemperatureMonitoringEnabled)
	out.PendingUpdatesCheckedAt = cloneTimePtr(in.PendingUpdatesCheckedAt)
	out.SensorSetupOutdated = cloneBoolPtr(in.SensorSetupOutdated)
	out.PackageUpdates = cloneAgentPackageUpdateMeta(in.PackageUpdates)
	return &out
}

func cloneStorageMeta(in *StorageMeta) *StorageMeta {
	if in == nil {
		return nil
	}
	out := *in
	out.ContentTypes = cloneStringSlice(in.ContentTypes)
	out.AliasIDs = cloneStringSlice(in.AliasIDs)
	out.Nodes = cloneStringSlice(in.Nodes)
	out.ConsumerTypes = cloneStringSlice(in.ConsumerTypes)
	out.TopConsumers = cloneStorageConsumerMetaSlice(in.TopConsumers)
	out.Risk = cloneStorageRisk(in.Risk)
	out.PoolHealth = clonePoolHealth(in.PoolHealth)
	out.ZFSPool = cloneZFSPool(in.ZFSPool)
	return &out
}

func clonePoolHealth(in *PoolHealth) *PoolHealth {
	if in == nil {
		return nil
	}
	out := *in
	out.EvidenceCodes = cloneStringSlice(in.EvidenceCodes)
	return &out
}

func cloneZFSPool(in *models.ZFSPool) *models.ZFSPool {
	if in == nil {
		return nil
	}
	out := *in
	out.Devices = append([]models.ZFSDevice(nil), in.Devices...)
	out.Datasets = append([]models.ZFSDataset(nil), in.Datasets...)
	if in.ScanDetails != nil {
		scan := *in.ScanDetails
		scan.StartedAt = cloneTimePtr(in.ScanDetails.StartedAt)
		scan.EndedAt = cloneTimePtr(in.ScanDetails.EndedAt)
		out.ScanDetails = &scan
	}
	return &out
}

func cloneStorageConsumerMetaSlice(in []StorageConsumerMeta) []StorageConsumerMeta {
	if len(in) == 0 {
		return nil
	}
	out := make([]StorageConsumerMeta, len(in))
	copy(out, in)
	return out
}

// cloneResourceRelationshipSlice gives the clone its own backing array. Without
// it a clone shares the original's array, and any in-place compaction (a
// `Relationships[:0]` filter) writes straight through into the live registry
// from whatever goroutine holds the clone.
func cloneResourceRelationshipSlice(in []ResourceRelationship) []ResourceRelationship {
	if len(in) == 0 {
		return nil
	}
	out := make([]ResourceRelationship, len(in))
	copy(out, in)
	return out
}

func cloneResourceIncidentSlice(in []ResourceIncident) []ResourceIncident {
	if len(in) == 0 {
		return nil
	}
	out := make([]ResourceIncident, len(in))
	copy(out, in)
	return out
}

func cloneAgentData(in *AgentData) *AgentData {
	if in == nil {
		return nil
	}
	out := *in
	out.AgentUpdate = cloneAgentUpdateStatus(in.AgentUpdate)
	if in.Memory != nil {
		memory := *in.Memory
		out.Memory = &memory
	}
	out.Temperature = cloneFloat64Ptr(in.Temperature)
	out.LoadAverage = cloneFloat64Slice(in.LoadAverage)
	out.NetworkInterfaces = cloneNetworkInterfaces(in.NetworkInterfaces)
	out.Disks = cloneDiskInfos(in.Disks)
	out.Sensors = cloneHostSensorMeta(in.Sensors)
	out.DefaultGateways = append([]NetworkGateway(nil), in.DefaultGateways...)
	out.DNSServers = cloneStringSlice(in.DNSServers)
	out.RAID = cloneHostRAIDMetaSlice(in.RAID)
	out.Unraid = cloneHostUnraidMeta(in.Unraid)
	out.DiskIO = cloneHostDiskIOMetaSlice(in.DiskIO)
	out.Ceph = cloneHostCephMeta(in.Ceph)
	out.StorageRisk = cloneStorageRisk(in.StorageRisk)
	out.PackageUpdates = cloneAgentPackageUpdateMeta(in.PackageUpdates)
	out.StorageCleanup = cloneAgentStorageCleanupMeta(in.StorageCleanup)
	out.DiskExclude = cloneStringSlice(in.DiskExclude)
	out.IdentityConflict = cloneHostIdentityConflict(in.IdentityConflict)
	return &out
}

func cloneAgentUpdateStatus(in *models.AgentUpdateStatus) *models.AgentUpdateStatus {
	if in == nil {
		return nil
	}
	out := *in
	out.LastCheckedAt = cloneTimePtr(in.LastCheckedAt)
	out.LastAttemptAt = cloneTimePtr(in.LastAttemptAt)
	out.LastSuccessAt = cloneTimePtr(in.LastSuccessAt)
	return &out
}

func cloneHostIdentityConflict(in *models.HostIdentityConflict) *models.HostIdentityConflict {
	if in == nil {
		return nil
	}
	out := *in
	out.Hostnames = append([]string(nil), in.Hostnames...)
	out.ReportIPs = append([]string(nil), in.ReportIPs...)
	return &out
}

func cloneAgentPackageUpdateMeta(in *AgentPackageUpdateMeta) *AgentPackageUpdateMeta {
	if in == nil {
		return nil
	}
	out := *in
	out.Packages = append([]AgentPackageUpdate(nil), in.Packages...)
	out.KernelInventory = in.KernelInventory.Clone()
	return &out
}

func cloneAgentStorageCleanupMeta(in *AgentStorageCleanupMeta) *AgentStorageCleanupMeta {
	if in == nil {
		return nil
	}
	out := *in
	return &out
}

func cloneDockerData(in *DockerData) *DockerData {
	if in == nil {
		return nil
	}
	out := *in
	if in.Memory != nil {
		memory := *in.Memory
		out.Memory = &memory
	}
	out.OOMKilled = cloneBoolPtr(in.OOMKilled)
	out.Temperature = cloneFloat64Ptr(in.Temperature)
	out.LoadAverage = cloneFloat64Slice(in.LoadAverage)
	out.TokenLastUsedAt = cloneTimePtr(in.TokenLastUsedAt)
	out.UpdatesLastCheckedAt = cloneTimePtr(in.UpdatesLastCheckedAt)
	out.ImagesUsage = cloneDockerStorageUsageMeta(in.ImagesUsage)
	out.ContainersUsage = cloneDockerStorageUsageMeta(in.ContainersUsage)
	out.VolumesUsage = cloneDockerStorageUsageMeta(in.VolumesUsage)
	out.BuildCacheUsage = cloneDockerStorageUsageMeta(in.BuildCacheUsage)
	out.Ports = cloneDockerPortMetaSlice(in.Ports)
	out.HealthcheckTargets = cloneStringSlice(in.HealthcheckTargets)
	out.HealthProbe = cloneDockerHealthProbe(in.HealthProbe)
	out.FailureLog = in.FailureLog.Clone()
	out.Labels = cloneStringMap(in.Labels)
	out.EngineLabels = cloneStringMap(in.EngineLabels)
	out.Networks = cloneDockerNetworkMetaSlice(in.Networks)
	out.Mounts = cloneDockerMountMetaSlice(in.Mounts)
	out.Accelerators = cloneStringSlice(in.Accelerators)
	out.Filesystems = filesystem.Clone(in.Filesystems)
	out.UpdateStatus = cloneDockerUpdateStatusMeta(in.UpdateStatus)
	out.NetworkUpdate = in.NetworkUpdate.Clone()
	out.ComposeUpdate = in.ComposeUpdate.Clone()
	out.BlockIO = cloneDockerContainerBlockIOMeta(in.BlockIO)
	out.Podman = cloneDockerPodmanContainerMeta(in.Podman)
	out.RepoTags = cloneStringSlice(in.RepoTags)
	out.RepoDigests = cloneStringSlice(in.RepoDigests)
	out.Options = cloneStringMap(in.Options)
	out.Subnets = cloneDockerNetworkSubnetMetaSlice(in.Subnets)
	out.StartedAt = cloneTimePtr(in.StartedAt)
	out.FinishedAt = cloneTimePtr(in.FinishedAt)
	out.CompletedAt = cloneTimePtr(in.CompletedAt)
	out.ObjectCreatedAt = cloneTimePtr(in.ObjectCreatedAt)
	out.ObjectUpdatedAt = cloneTimePtr(in.ObjectUpdatedAt)
	out.Command = cloneDockerHostCommandStatus(in.Command)
	out.Security = cloneDockerHostSecurity(in.Security)
	out.IdentityConflict = cloneDockerHostIdentityConflict(in.IdentityConflict)
	out.Swarm = cloneDockerSwarmInfo(in.Swarm)
	out.NetworkInterfaces = cloneNetworkInterfaces(in.NetworkInterfaces)
	out.Disks = cloneDiskInfos(in.Disks)
	out.Containers = append([]models.DockerContainer(nil), in.Containers...)
	out.Images = append([]models.DockerImage(nil), in.Images...)
	out.Volumes = append([]models.DockerVolume(nil), in.Volumes...)
	out.NetworksRaw = append([]models.DockerNetwork(nil), in.NetworksRaw...)
	out.Services = append([]models.DockerService(nil), in.Services...)
	out.Tasks = append([]models.DockerTask(nil), in.Tasks...)
	out.Nodes = append([]models.DockerNode(nil), in.Nodes...)
	out.Secrets = append([]models.DockerSecret(nil), in.Secrets...)
	out.Configs = append([]models.DockerConfig(nil), in.Configs...)
	return &out
}

func cloneDockerContainerBlockIOMeta(in *DockerContainerBlockIOMeta) *DockerContainerBlockIOMeta {
	if in == nil {
		return nil
	}
	out := *in
	return &out
}

func cloneDockerPodmanContainerMeta(in *DockerPodmanContainerMeta) *DockerPodmanContainerMeta {
	if in == nil {
		return nil
	}
	out := *in
	return &out
}

func clonePBSData(in *PBSData) *PBSData {
	if in == nil {
		return nil
	}
	out := *in
	out.Datastores = clonePBSDatastoreMetaSlice(in.Datastores)
	out.DatastoreDetails = clonePBSDatastores(in.DatastoreDetails)
	out.StorageRisk = cloneStorageRisk(in.StorageRisk)
	out.AffectedDatastores = cloneStringSlice(in.AffectedDatastores)
	out.ProtectedWorkloadTypes = cloneStringSlice(in.ProtectedWorkloadTypes)
	out.ProtectedWorkloadNames = cloneStringSlice(in.ProtectedWorkloadNames)
	out.BackupJobs = append([]models.PBSBackupJob(nil), in.BackupJobs...)
	out.SyncJobs = append([]models.PBSSyncJob(nil), in.SyncJobs...)
	out.VerifyJobs = append([]models.PBSVerifyJob(nil), in.VerifyJobs...)
	out.PruneJobs = append([]models.PBSPruneJob(nil), in.PruneJobs...)
	out.GarbageJobs = append([]models.PBSGarbageJob(nil), in.GarbageJobs...)
	out.JobHealthEvidence = append([]models.PBSJobHealthEvidence(nil), in.JobHealthEvidence...)
	return &out
}

func clonePMGData(in *PMGData) *PMGData {
	if in == nil {
		return nil
	}
	out := *in
	out.Nodes = clonePMGNodeMetaSlice(in.Nodes)
	out.MailStats = clonePMGMailStatsMeta(in.MailStats)
	out.MailCount = append([]models.PMGMailCountPoint(nil), in.MailCount...)
	out.Quarantine = clonePMGQuarantineMeta(in.Quarantine)
	out.SpamDistribution = clonePMGSpamBucketMetaSlice(in.SpamDistribution)
	out.RelayDomains = clonePMGRelayDomainMetaSlice(in.RelayDomains)
	out.DomainStats = clonePMGDomainStatMetaSlice(in.DomainStats)
	return &out
}

func cloneAvailabilityData(in *AvailabilityData) *AvailabilityData {
	if in == nil {
		return nil
	}
	out := *in
	out.LastChecked = cloneTimePtr(in.LastChecked)
	out.LastSuccess = cloneTimePtr(in.LastSuccess)
	out.Certificate = in.Certificate.Clone()
	if in.Evidence != nil {
		evidence := in.Evidence.Clone()
		out.Evidence = &evidence
	}
	return &out
}

func cloneAvailabilityDataSlice(in []AvailabilityData) []AvailabilityData {
	if in == nil {
		return nil
	}
	out := make([]AvailabilityData, 0, len(in))
	for index := range in {
		cloned := cloneAvailabilityData(&in[index])
		if cloned != nil {
			out = append(out, *cloned)
		}
	}
	return out
}

func cloneVMwareData(in *VMwareData) *VMwareData {
	if in == nil {
		return nil
	}
	out := *in
	out.DatastoreIDs = cloneStringSlice(in.DatastoreIDs)
	out.DatastoreNames = cloneStringSlice(in.DatastoreNames)
	out.ClusterHAEnabled = cloneBoolPtr(in.ClusterHAEnabled)
	out.ClusterDRSEnabled = cloneBoolPtr(in.ClusterDRSEnabled)
	out.DatastoreAccessible = cloneBoolPtr(in.DatastoreAccessible)
	out.MultipleHostAccess = cloneBoolPtr(in.MultipleHostAccess)
	out.NetworkHostIDs = cloneStringSlice(in.NetworkHostIDs)
	out.NetworkHostNames = cloneStringSlice(in.NetworkHostNames)
	out.NetworkVMIDs = cloneStringSlice(in.NetworkVMIDs)
	out.NetworkVMNames = cloneStringSlice(in.NetworkVMNames)
	out.GuestIPAddresses = cloneStringSlice(in.GuestIPAddresses)
	out.SnapshotTree = cloneVMwareSnapshotDataSlice(in.SnapshotTree)
	out.NetworkAdapters = cloneVMwareNetworkAdapterDataSlice(in.NetworkAdapters)
	out.VirtualDisks = cloneVMwareVirtualDiskDataSlice(in.VirtualDisks)
	out.Tools = cloneVMwareToolsData(in.Tools)
	out.Hardware = cloneVMwareVMHardwareData(in.Hardware)
	out.Tags = cloneVMwareTagDataSlice(in.Tags)
	return &out
}

func cloneVMwareTagDataSlice(in []VMwareTagData) []VMwareTagData {
	if in == nil {
		return nil
	}
	out := make([]VMwareTagData, len(in))
	copy(out, in)
	return out
}

func cloneVMwareSnapshotDataSlice(in []VMwareSnapshotData) []VMwareSnapshotData {
	if in == nil {
		return nil
	}
	out := make([]VMwareSnapshotData, len(in))
	for i := range in {
		out[i] = in[i]
		out[i].CreatedAt = cloneTimePtr(in[i].CreatedAt)
		out[i].Children = cloneVMwareSnapshotDataSlice(in[i].Children)
	}
	return out
}

func cloneVMwareNetworkAdapterDataSlice(in []VMwareNetworkAdapterData) []VMwareNetworkAdapterData {
	if in == nil {
		return nil
	}
	out := make([]VMwareNetworkAdapterData, len(in))
	for i := range in {
		out[i] = in[i]
		out[i].PCISlotNumber = cloneInt64Ptr(in[i].PCISlotNumber)
	}
	return out
}

func cloneVMwareVirtualDiskDataSlice(in []VMwareVirtualDiskData) []VMwareVirtualDiskData {
	if in == nil {
		return nil
	}
	out := make([]VMwareVirtualDiskData, len(in))
	for i := range in {
		out[i] = in[i]
		out[i].IDEPrimary = cloneBoolPtr(in[i].IDEPrimary)
		out[i].IDEMaster = cloneBoolPtr(in[i].IDEMaster)
		out[i].SCSIBus = cloneInt64Ptr(in[i].SCSIBus)
		out[i].SCSIUnit = cloneInt64Ptr(in[i].SCSIUnit)
		out[i].SATABus = cloneInt64Ptr(in[i].SATABus)
		out[i].SATAUnit = cloneInt64Ptr(in[i].SATAUnit)
		out[i].NVMEBus = cloneInt64Ptr(in[i].NVMEBus)
		out[i].NVMEUnit = cloneInt64Ptr(in[i].NVMEUnit)
		out[i].CapacityBytes = cloneInt64Ptr(in[i].CapacityBytes)
	}
	return out
}

func cloneVMwareToolsData(in *VMwareToolsData) *VMwareToolsData {
	if in == nil {
		return nil
	}
	out := *in
	out.AutoUpdateSupported = cloneBoolPtr(in.AutoUpdateSupported)
	out.InstallAttemptCount = cloneInt64Ptr(in.InstallAttemptCount)
	out.VersionNumber = cloneInt64Ptr(in.VersionNumber)
	out.GuestRebootRequested = cloneBoolPtr(in.GuestRebootRequested)
	out.GuestRebootComponents = cloneStringSlice(in.GuestRebootComponents)
	return &out
}

func cloneVMwareVMHardwareData(in *VMwareVMHardwareData) *VMwareVMHardwareData {
	if in == nil {
		return nil
	}
	out := *in
	out.InstantCloneFrozen = cloneBoolPtr(in.InstantCloneFrozen)
	out.EFILegacyBoot = cloneBoolPtr(in.EFILegacyBoot)
	out.BootDelayMilliseconds = cloneInt64Ptr(in.BootDelayMilliseconds)
	out.BootRetry = cloneBoolPtr(in.BootRetry)
	out.BootRetryDelayMilliseconds = cloneInt64Ptr(in.BootRetryDelayMilliseconds)
	out.EnterSetupMode = cloneBoolPtr(in.EnterSetupMode)
	out.BootDevices = cloneVMwareBootDeviceDataSlice(in.BootDevices)
	out.CPUCoresPerSocket = cloneInt64Ptr(in.CPUCoresPerSocket)
	out.CPUHotAddEnabled = cloneBoolPtr(in.CPUHotAddEnabled)
	out.CPUHotRemoveEnabled = cloneBoolPtr(in.CPUHotRemoveEnabled)
	out.MemoryHotAddEnabled = cloneBoolPtr(in.MemoryHotAddEnabled)
	out.MemoryHotAddIncrementMiB = cloneInt64Ptr(in.MemoryHotAddIncrementMiB)
	out.MemoryHotAddLimitMiB = cloneInt64Ptr(in.MemoryHotAddLimitMiB)
	return &out
}

func cloneVMwareBootDeviceDataSlice(in []VMwareBootDeviceData) []VMwareBootDeviceData {
	if in == nil {
		return nil
	}
	out := make([]VMwareBootDeviceData, len(in))
	for i := range in {
		out[i] = in[i]
		out[i].Disks = cloneStringSlice(in[i].Disks)
	}
	return out
}

func clonePMGRelayDomainMetaSlice(in []PMGRelayDomainMeta) []PMGRelayDomainMeta {
	if in == nil {
		return nil
	}
	out := make([]PMGRelayDomainMeta, len(in))
	copy(out, in)
	return out
}

func clonePMGDomainStatMetaSlice(in []PMGDomainStatMeta) []PMGDomainStatMeta {
	if in == nil {
		return nil
	}
	out := make([]PMGDomainStatMeta, len(in))
	copy(out, in)
	return out
}

func cloneK8sData(in *K8sData) *K8sData {
	if in == nil {
		return nil
	}
	out := *in
	out.Roles = cloneStringSlice(in.Roles)
	out.Temperature = cloneFloat64Ptr(in.Temperature)
	out.Labels = cloneStringMap(in.Labels)
	out.ExternalIPs = cloneStringSlice(in.ExternalIPs)
	out.ServicePorts = cloneK8sServicePortSlice(in.ServicePorts)
	out.Selector = cloneStringMap(in.Selector)
	out.LastScheduleTime = cloneTimePtr(in.LastScheduleTime)
	out.LastSuccessfulTime = cloneTimePtr(in.LastSuccessfulTime)
	out.StartTime = cloneTimePtr(in.StartTime)
	out.CompletionTime = cloneTimePtr(in.CompletionTime)
	out.Hosts = cloneStringSlice(in.Hosts)
	out.Addresses = cloneStringSlice(in.Addresses)
	out.EndpointPorts = cloneK8sEndpointPortSlice(in.EndpointPorts)
	out.PolicyTypes = cloneStringSlice(in.PolicyTypes)
	out.AllowVolumeExpansion = cloneBoolPtr(in.AllowVolumeExpansion)
	out.ParameterKeys = cloneStringSlice(in.ParameterKeys)
	out.DataKeys = cloneStringSlice(in.DataKeys)
	out.BinaryDataKeys = cloneStringSlice(in.BinaryDataKeys)
	out.AutomountServiceAccountToken = cloneBoolPtr(in.AutomountServiceAccountToken)
	out.ImagePullSecrets = cloneStringSlice(in.ImagePullSecrets)
	out.Hard = cloneStringMap(in.Hard)
	out.Used = cloneStringMap(in.Used)
	out.LimitTypes = cloneStringSlice(in.LimitTypes)
	out.MetricTypes = cloneStringSlice(in.MetricTypes)
	out.AccessModes = cloneStringSlice(in.AccessModes)
	out.FirstSeen = cloneTimePtr(in.FirstSeen)
	out.EventTime = cloneTimePtr(in.EventTime)
	out.CreatedAt = cloneTimePtr(in.CreatedAt)
	out.MetricCapabilities = cloneKubernetesMetricCapabilities(in.MetricCapabilities)
	out.PodContainers = cloneK8sPodContainerSlice(in.PodContainers)
	return &out
}

func cloneK8sServicePortSlice(in []K8sServicePort) []K8sServicePort {
	if len(in) == 0 {
		return nil
	}
	out := make([]K8sServicePort, len(in))
	copy(out, in)
	return out
}

func cloneK8sEndpointPortSlice(in []K8sEndpointPort) []K8sEndpointPort {
	if len(in) == 0 {
		return nil
	}
	out := make([]K8sEndpointPort, len(in))
	copy(out, in)
	return out
}

func cloneK8sPodContainerSlice(in []K8sPodContainer) []K8sPodContainer {
	if len(in) == 0 {
		return nil
	}
	out := make([]K8sPodContainer, len(in))
	copy(out, in) // K8sPodContainer has no pointer/slice/map fields — shallow copy is sufficient
	return out
}

func clonePhysicalDiskMeta(in *PhysicalDiskMeta) *PhysicalDiskMeta {
	if in == nil {
		return nil
	}
	out := *in
	out.TemperatureAggregate = cloneTemperatureAggregateMeta(in.TemperatureAggregate)
	out.IO = clonePhysicalDiskIOMeta(in.IO)
	out.Collection = diskinventory.CloneStatus(in.Collection)
	out.SMART = cloneSMARTMeta(in.SMART)
	out.Risk = clonePhysicalDiskRisk(in.Risk)
	return &out
}

func clonePhysicalDiskIOMeta(in *PhysicalDiskIOMeta) *PhysicalDiskIOMeta {
	if in == nil {
		return nil
	}
	out := *in
	return &out
}

func cloneTemperatureAggregateMeta(in *TemperatureAggregateMeta) *TemperatureAggregateMeta {
	if in == nil {
		return nil
	}
	out := *in
	return &out
}

func cloneHostUnraidMeta(in *HostUnraidMeta) *HostUnraidMeta {
	if in == nil {
		return nil
	}
	out := *in
	if len(in.Disks) > 0 {
		out.Disks = make([]HostUnraidDiskMeta, len(in.Disks))
		copy(out.Disks, in.Disks)
	}
	out.Risk = cloneStorageRisk(in.Risk)
	return &out
}

func cloneCephMeta(in *CephMeta) *CephMeta {
	if in == nil {
		return nil
	}
	out := *in
	out.Pools = cloneCephPoolMetaSlice(in.Pools)
	out.Services = cloneCephServiceMetaSlice(in.Services)
	out.HealthChecks = append([]CephHealthCheckMeta(nil), in.HealthChecks...)
	out.PoolHealth = clonePoolHealth(in.PoolHealth)
	return &out
}

func cloneTrueNASData(in *TrueNASData) *TrueNASData {
	if in == nil {
		return nil
	}
	out := *in
	out.StorageRisk = cloneStorageRisk(in.StorageRisk)
	out.App = cloneTrueNASApp(in.App)
	out.VM = cloneTrueNASVM(in.VM)
	out.Share = cloneTrueNASShare(in.Share)
	out.Services = cloneTrueNASServices(in.Services)
	out.Unread = append([]TrueNASUnread(nil), in.Unread...)
	return &out
}

func cloneTrueNASServices(in []TrueNASService) []TrueNASService {
	if len(in) == 0 {
		return nil
	}
	out := make([]TrueNASService, len(in))
	for i := range in {
		out[i] = in[i]
		out[i].PIDs = append([]int(nil), in[i].PIDs...)
	}
	return out
}

func cloneTrueNASApp(in *TrueNASApp) *TrueNASApp {
	if in == nil {
		return nil
	}
	out := *in
	out.UsedHostIPs = append([]string(nil), in.UsedHostIPs...)
	out.UsedPorts = cloneTrueNASAppPorts(in.UsedPorts)
	out.Containers = cloneTrueNASAppContainers(in.Containers)
	out.Volumes = append([]TrueNASAppVolume(nil), in.Volumes...)
	out.Images = append([]string(nil), in.Images...)
	out.Networks = cloneTrueNASAppNetworks(in.Networks)
	if in.Stats != nil {
		stats := *in.Stats
		out.Stats = &stats
	}
	return &out
}

func cloneTrueNASAppPorts(in []TrueNASAppPort) []TrueNASAppPort {
	if len(in) == 0 {
		return nil
	}
	out := make([]TrueNASAppPort, len(in))
	for i := range in {
		out[i] = in[i]
		out[i].HostPorts = append([]TrueNASAppHostPort(nil), in[i].HostPorts...)
	}
	return out
}

func cloneTrueNASAppContainers(in []TrueNASAppContainer) []TrueNASAppContainer {
	if len(in) == 0 {
		return nil
	}
	out := make([]TrueNASAppContainer, len(in))
	for i := range in {
		out[i] = in[i]
		out[i].PortConfig = cloneTrueNASAppPorts(in[i].PortConfig)
		out[i].VolumeMounts = append([]TrueNASAppVolume(nil), in[i].VolumeMounts...)
	}
	return out
}

func cloneTrueNASAppNetworks(in []TrueNASAppNetwork) []TrueNASAppNetwork {
	if len(in) == 0 {
		return nil
	}
	out := make([]TrueNASAppNetwork, len(in))
	for i := range in {
		out[i] = in[i]
		out[i].Labels = cloneStringMap(in[i].Labels)
	}
	return out
}

func cloneTrueNASVM(in *TrueNASVM) *TrueNASVM {
	if in == nil {
		return nil
	}
	out := *in
	return &out
}

func cloneTrueNASShare(in *TrueNASShare) *TrueNASShare {
	if in == nil {
		return nil
	}
	out := *in
	out.Aliases = append([]string(nil), in.Aliases...)
	out.Hosts = append([]string(nil), in.Hosts...)
	out.Networks = append([]string(nil), in.Networks...)
	out.Security = append([]string(nil), in.Security...)
	return &out
}

func cloneCPUInfo(in *CPUInfo) *CPUInfo {
	if in == nil {
		return nil
	}
	out := *in
	return &out
}

func cloneSMARTMeta(in *SMARTMeta) *SMARTMeta {
	if in == nil {
		return nil
	}
	return &SMARTMeta{
		PowerOnHours:         cloneInt64Ptr(in.PowerOnHours),
		PowerCycles:          cloneInt64Ptr(in.PowerCycles),
		ReallocatedSectors:   cloneInt64Ptr(in.ReallocatedSectors),
		PendingSectors:       cloneInt64Ptr(in.PendingSectors),
		OfflineUncorrectable: cloneInt64Ptr(in.OfflineUncorrectable),
		UDMACRCErrors:        cloneInt64Ptr(in.UDMACRCErrors),
		PercentageUsed:       cloneIntPtr(in.PercentageUsed),
		AvailableSpare:       cloneIntPtr(in.AvailableSpare),
		MediaErrors:          cloneInt64Ptr(in.MediaErrors),
		UnsafeShutdowns:      cloneInt64Ptr(in.UnsafeShutdowns),
	}
}

func clonePhysicalDiskRisk(in *PhysicalDiskRisk) *PhysicalDiskRisk {
	if in == nil {
		return nil
	}
	out := *in
	out.Reasons = clonePhysicalDiskRiskReasonSlice(in.Reasons)
	return &out
}

func clonePhysicalDiskRiskReasonSlice(in []PhysicalDiskRiskReason) []PhysicalDiskRiskReason {
	if len(in) == 0 {
		return nil
	}
	out := make([]PhysicalDiskRiskReason, len(in))
	copy(out, in)
	return out
}

func cloneHostSensorMeta(in *HostSensorMeta) *HostSensorMeta {
	if in == nil {
		return nil
	}
	out := *in
	out.TemperatureCelsius = cloneStringFloat64Map(in.TemperatureCelsius)
	out.FanRPM = cloneStringFloat64Map(in.FanRPM)
	out.PowerWatts = cloneStringFloat64Map(in.PowerWatts)
	out.Additional = cloneStringFloat64Map(in.Additional)
	out.Custom = cloneHostCustomSensors(in.Custom)
	out.Native = cloneHostNativeSensors(in.Native)
	out.GPU = cloneHostGPUSensors(in.GPU)
	out.ThermalState = cloneHostThermalState(in.ThermalState)
	out.SMART = cloneHostSMARTMetaSlice(in.SMART)
	return &out
}

func cloneHostCustomSensors(in []HostCustomSensorMetric) []HostCustomSensorMetric {
	if len(in) == 0 {
		return nil
	}
	out := make([]HostCustomSensorMetric, len(in))
	for i, metric := range in {
		out[i] = metric
		out[i].Value = cloneFloat64Ptr(metric.Value)
		out[i].EventAt = cloneTimePtr(metric.EventAt)
	}
	return out
}

func cloneHostNativeSensors(in []HostNativeSensor) []HostNativeSensor {
	if len(in) == 0 {
		return nil
	}
	out := make([]HostNativeSensor, len(in))
	for i, sensor := range in {
		out[i] = sensor
		out[i].Value = cloneFloat64Ptr(sensor.Value)
	}
	return out
}

func cloneHostGPUSensors(in []HostGPUSensor) []HostGPUSensor {
	if len(in) == 0 {
		return nil
	}
	out := make([]HostGPUSensor, len(in))
	for i, gpu := range in {
		out[i] = HostGPUSensor{
			ID:                 gpu.ID,
			Name:               gpu.Name,
			TemperatureCelsius: cloneFloat64Ptr(gpu.TemperatureCelsius),
			UtilizationPercent: cloneFloat64Ptr(gpu.UtilizationPercent),
			MemoryUsedBytes:    cloneInt64Ptr(gpu.MemoryUsedBytes),
			MemoryTotalBytes:   cloneInt64Ptr(gpu.MemoryTotalBytes),
		}
	}
	return out
}

func cloneHostThermalState(in *HostThermalState) *HostThermalState {
	if in == nil {
		return nil
	}
	out := *in
	out.ThermalWarningLevel = cloneIntPtr(in.ThermalWarningLevel)
	out.PerformanceWarningLevel = cloneIntPtr(in.PerformanceWarningLevel)
	out.CPUPowerStatus = cloneIntPtr(in.CPUPowerStatus)
	out.LimitsPercent = cloneStringIntMap(in.LimitsPercent)
	return &out
}

func cloneHostCephMeta(in *HostCephMeta) *HostCephMeta {
	if in == nil {
		return nil
	}
	out := *in
	out.Health = cloneHostCephHealthMeta(in.Health)
	out.MonMap = cloneHostCephMonitorMapMeta(in.MonMap)
	out.Pools = cloneHostCephPoolMetaSlice(in.Pools)
	out.Services = cloneHostCephServiceMetaSlice(in.Services)
	return &out
}

func cloneDockerUpdateStatusMeta(in *DockerUpdateStatusMeta) *DockerUpdateStatusMeta {
	if in == nil {
		return nil
	}
	out := *in
	return &out
}

func cloneDockerStorageUsageMeta(in *DockerStorageUsageMeta) *DockerStorageUsageMeta {
	if in == nil {
		return nil
	}
	out := *in
	return &out
}

func cloneDockerSwarmInfo(in *DockerSwarmInfo) *DockerSwarmInfo {
	if in == nil {
		return nil
	}
	out := *in
	return &out
}

func cloneDockerHostCommandStatus(in *models.DockerHostCommandStatus) *models.DockerHostCommandStatus {
	if in == nil {
		return nil
	}
	out := *in
	return &out
}

func cloneDockerHostSecurity(in *models.DockerHostSecurity) *models.DockerHostSecurity {
	if in == nil {
		return nil
	}
	out := *in
	out.AuthorizationPlugins = append([]string(nil), in.AuthorizationPlugins...)
	return &out
}

func cloneDockerHostIdentityConflict(in *models.DockerHostIdentityConflict) *models.DockerHostIdentityConflict {
	if in == nil {
		return nil
	}
	out := *in
	out.Hostnames = append([]string(nil), in.Hostnames...)
	out.MachineIDs = append([]string(nil), in.MachineIDs...)
	return &out
}

func clonePMGMailStatsMeta(in *PMGMailStatsMeta) *PMGMailStatsMeta {
	if in == nil {
		return nil
	}
	out := *in
	return &out
}

func clonePMGQuarantineMeta(in *PMGQuarantineMeta) *PMGQuarantineMeta {
	if in == nil {
		return nil
	}
	out := *in
	return &out
}

func cloneNetworkInterfaces(in []NetworkInterface) []NetworkInterface {
	if in == nil {
		return nil
	}
	out := make([]NetworkInterface, len(in))
	for i := range in {
		out[i] = in[i]
		out[i].Addresses = cloneStringSlice(in[i].Addresses)
		out[i].SpeedMbps = cloneInt64Ptr(in[i].SpeedMbps)
		out[i].LinkUp = cloneBoolPtr(in[i].LinkUp)
	}
	return out
}

func cloneDiskInfos(in []DiskInfo) []DiskInfo {
	if in == nil {
		return nil
	}
	out := make([]DiskInfo, len(in))
	copy(out, in)
	return out
}

func cloneHostSMARTMetaSlice(in []HostSMARTMeta) []HostSMARTMeta {
	if in == nil {
		return nil
	}
	out := make([]HostSMARTMeta, len(in))
	for i := range in {
		out[i] = in[i]
		out[i].Attributes = cloneSMARTAttributes(in[i].Attributes)
	}
	return out
}

func cloneSMARTAttributes(in *models.SMARTAttributes) *models.SMARTAttributes {
	if in == nil {
		return nil
	}
	out := *in
	return &out
}

func cloneHostRAIDMetaSlice(in []HostRAIDMeta) []HostRAIDMeta {
	if in == nil {
		return nil
	}
	out := make([]HostRAIDMeta, len(in))
	for i := range in {
		out[i] = in[i]
		out[i].Devices = cloneHostRAIDDeviceMetaSlice(in[i].Devices)
		out[i].Risk = cloneStorageRisk(in[i].Risk)
	}
	return out
}

func cloneStorageRisk(in *StorageRisk) *StorageRisk {
	if in == nil {
		return nil
	}
	out := *in
	out.Reasons = cloneStorageRiskReasonSlice(in.Reasons)
	return &out
}

func cloneStorageRiskReasonSlice(in []StorageRiskReason) []StorageRiskReason {
	if len(in) == 0 {
		return nil
	}
	out := make([]StorageRiskReason, len(in))
	copy(out, in)
	return out
}

func cloneHostRAIDDeviceMetaSlice(in []HostRAIDDeviceMeta) []HostRAIDDeviceMeta {
	if in == nil {
		return nil
	}
	out := make([]HostRAIDDeviceMeta, len(in))
	copy(out, in)
	return out
}

func cloneHostCephHealthMeta(in HostCephHealthMeta) HostCephHealthMeta {
	out := HostCephHealthMeta{
		Status:  in.Status,
		Checks:  make(map[string]HostCephCheckMeta, len(in.Checks)),
		Summary: make([]HostCephHealthSummaryMeta, len(in.Summary)),
	}
	for name, check := range in.Checks {
		out.Checks[name] = HostCephCheckMeta{
			Severity: check.Severity,
			Message:  check.Message,
			Detail:   append([]string(nil), check.Detail...),
		}
	}
	copy(out.Summary, in.Summary)
	return out
}

func cloneHostCephMonitorMapMeta(in HostCephMonitorMapMeta) HostCephMonitorMapMeta {
	out := in
	out.Monitors = cloneHostCephMonitorMetaSlice(in.Monitors)
	return out
}

func cloneHostCephMonitorMetaSlice(in []HostCephMonitorMeta) []HostCephMonitorMeta {
	if in == nil {
		return nil
	}
	out := make([]HostCephMonitorMeta, len(in))
	copy(out, in)
	return out
}

func cloneHostCephPoolMetaSlice(in []HostCephPoolMeta) []HostCephPoolMeta {
	if in == nil {
		return nil
	}
	out := make([]HostCephPoolMeta, len(in))
	copy(out, in)
	return out
}

func cloneHostCephServiceMetaSlice(in []HostCephServiceMeta) []HostCephServiceMeta {
	if in == nil {
		return nil
	}
	out := make([]HostCephServiceMeta, len(in))
	for i := range in {
		out[i] = in[i]
		out[i].Daemons = cloneStringSlice(in[i].Daemons)
	}
	return out
}

func cloneHostDiskIOMetaSlice(in []HostDiskIOMeta) []HostDiskIOMeta {
	if in == nil {
		return nil
	}
	out := make([]HostDiskIOMeta, len(in))
	copy(out, in)
	return out
}

func cloneDockerPortMetaSlice(in []DockerPortMeta) []DockerPortMeta {
	if in == nil {
		return nil
	}
	out := make([]DockerPortMeta, len(in))
	copy(out, in)
	return out
}

func cloneDockerNetworkMetaSlice(in []DockerNetworkMeta) []DockerNetworkMeta {
	if in == nil {
		return nil
	}
	out := make([]DockerNetworkMeta, len(in))
	copy(out, in)
	return out
}

func cloneDockerNetworkSubnetMetaSlice(in []DockerNetworkSubnetMeta) []DockerNetworkSubnetMeta {
	if in == nil {
		return nil
	}
	out := make([]DockerNetworkSubnetMeta, len(in))
	copy(out, in)
	return out
}

func cloneDockerMountMetaSlice(in []DockerMountMeta) []DockerMountMeta {
	if in == nil {
		return nil
	}
	out := make([]DockerMountMeta, len(in))
	copy(out, in)
	return out
}

func clonePBSDatastoreMetaSlice(in []PBSDatastoreMeta) []PBSDatastoreMeta {
	if in == nil {
		return nil
	}
	out := make([]PBSDatastoreMeta, len(in))
	copy(out, in)
	return out
}

func clonePBSDatastores(in []models.PBSDatastore) []models.PBSDatastore {
	if in == nil {
		return nil
	}
	out := make([]models.PBSDatastore, len(in))
	for i := range in {
		out[i] = in[i]
		if len(in[i].Namespaces) > 0 {
			out[i].Namespaces = append([]models.PBSNamespace(nil), in[i].Namespaces...)
		}
	}
	return out
}

func clonePMGNodeMetaSlice(in []PMGNodeMeta) []PMGNodeMeta {
	if in == nil {
		return nil
	}
	out := make([]PMGNodeMeta, len(in))
	for i := range in {
		out[i] = in[i]
		out[i].QueueStatus = clonePMGQueueMeta(in[i].QueueStatus)
	}
	return out
}

func clonePMGQueueMeta(in *PMGQueueMeta) *PMGQueueMeta {
	if in == nil {
		return nil
	}
	out := *in
	return &out
}

func clonePMGSpamBucketMetaSlice(in []PMGSpamBucketMeta) []PMGSpamBucketMeta {
	if in == nil {
		return nil
	}
	out := make([]PMGSpamBucketMeta, len(in))
	copy(out, in)
	return out
}

func cloneCephPoolMetaSlice(in []CephPoolMeta) []CephPoolMeta {
	if in == nil {
		return nil
	}
	out := make([]CephPoolMeta, len(in))
	copy(out, in)
	return out
}

func cloneCephServiceMetaSlice(in []CephServiceMeta) []CephServiceMeta {
	if in == nil {
		return nil
	}
	out := make([]CephServiceMeta, len(in))
	copy(out, in)
	return out
}

func cloneDataSourceSlice(in []DataSource) []DataSource {
	if in == nil {
		return nil
	}
	out := make([]DataSource, len(in))
	copy(out, in)
	return out
}

func cloneSourceStatusMap(in map[DataSource]SourceStatus) map[DataSource]SourceStatus {
	if in == nil {
		return nil
	}
	out := make(map[DataSource]SourceStatus, len(in))
	for k, v := range in {
		out[k] = v
	}
	return out
}

func cloneStringMap(in map[string]string) map[string]string {
	if in == nil {
		return nil
	}
	out := make(map[string]string, len(in))
	for k, v := range in {
		out[k] = v
	}
	return out
}

func cloneStringFloat64Map(in map[string]float64) map[string]float64 {
	if in == nil {
		return nil
	}
	out := make(map[string]float64, len(in))
	for k, v := range in {
		out[k] = v
	}
	return out
}

func cloneStringIntMap(in map[string]int) map[string]int {
	if in == nil {
		return nil
	}
	out := make(map[string]int, len(in))
	for k, v := range in {
		out[k] = v
	}
	return out
}

func cloneStringSlice(in []string) []string {
	if in == nil {
		return nil
	}
	out := make([]string, len(in))
	copy(out, in)
	return out
}

func cloneFloat64Slice(in []float64) []float64 {
	if in == nil {
		return nil
	}
	out := make([]float64, len(in))
	copy(out, in)
	return out
}

func cloneStringPtr(in *string) *string {
	if in == nil {
		return nil
	}
	out := *in
	return &out
}

func cloneIntPtr(in *int) *int {
	if in == nil {
		return nil
	}
	out := *in
	return &out
}

func cloneInt64Ptr(in *int64) *int64 {
	if in == nil {
		return nil
	}
	out := *in
	return &out
}

func cloneFloat64Ptr(in *float64) *float64 {
	if in == nil {
		return nil
	}
	out := *in
	return &out
}

func cloneDockerHealthProbe(in *DockerHealthProbe) *DockerHealthProbe {
	if in == nil {
		return nil
	}
	out := *in
	return &out
}

func cloneBoolPtr(in *bool) *bool {
	if in == nil {
		return nil
	}
	out := *in
	return &out
}

func cloneTemperature(in *models.Temperature) *models.Temperature {
	if in == nil {
		return nil
	}
	out := *in
	out.Cores = append([]models.CoreTemp(nil), in.Cores...)
	out.GPU = append([]models.GPUTemp(nil), in.GPU...)
	out.NVMe = append([]models.NVMeTemp(nil), in.NVMe...)
	out.SMART = append([]models.DiskTemp(nil), in.SMART...)
	return &out
}

func zeroTimeToPtr(in time.Time) *time.Time {
	if in.IsZero() {
		return nil
	}
	out := in
	return &out
}

type cloneSlab[T any] struct {
	buf []T
}

func (s *cloneSlab[T]) alloc(chunkCap int) *T {
	if chunkCap <= 1 {
		return new(T)
	}
	if len(s.buf) == cap(s.buf) {
		s.buf = make([]T, 0, chunkCap)
	}
	i := len(s.buf)
	s.buf = s.buf[:i+1]
	return &s.buf[i]
}

func (s *cloneSlab[T]) allocSlice(n, chunkCap int) []T {
	if n == 0 {
		return make([]T, 0)
	}
	if chunkCap <= 1 {
		return make([]T, n)
	}
	rem := cap(s.buf) - len(s.buf)
	if n > rem {
		if n > chunkCap/2 {
			return make([]T, n)
		}
		s.buf = make([]T, 0, chunkCap)
	}
	start := len(s.buf)
	end := start + n
	s.buf = s.buf[:end]
	return s.buf[start:end:end]
}

func cloneArenaPtr[T any](s *cloneSlab[T], in *T, chunkCap int) *T {
	if in == nil {
		return nil
	}
	out := s.alloc(chunkCap)
	*out = *in
	return out
}

func cloneArenaSlice[T any](s *cloneSlab[T], in []T, chunkCap int, nilIfEmpty bool) []T {
	if in == nil {
		return nil
	}
	if len(in) == 0 {
		if nilIfEmpty {
			return nil
		}
		return make([]T, 0)
	}
	out := s.allocSlice(len(in), chunkCap)
	copy(out, in)
	return out
}

// resourceCloneArena amortizes heap allocations across bulk Resource clones while
// lazily allocating bounded slabs per field type and capping slices to len == cap.
type resourceCloneArena struct {
	remaining int

	canonicals         cloneSlab[CanonicalIdentity]
	policies           cloneSlab[ResourcePolicy]
	redactions         cloneSlab[ResourceRedactionHint]
	discoveryTargets   cloneSlab[DiscoveryTarget]
	metricsTargets     cloneSlab[MetricsTarget]
	metrics            cloneSlab[ResourceMetrics]
	metricValues       cloneSlab[MetricValue]
	virtualMachines    cloneSlab[VirtualMachineData]
	proxmox            cloneSlab[ProxmoxData]
	docker             cloneSlab[DockerData]
	k8s                cloneSlab[K8sData]
	storage            cloneSlab[StorageMeta]
	memories           cloneSlab[models.Memory]
	agentMemories      cloneSlab[AgentMemoryMeta]
	cpuInfos           cloneSlab[CPUInfo]
	netIfaces          cloneSlab[NetworkInterface]
	disks              cloneSlab[DiskInfo]
	dockerStorageUsage cloneSlab[DockerStorageUsageMeta]
	dockerBlockIO      cloneSlab[DockerContainerBlockIOMeta]
	dockerPodman       cloneSlab[DockerPodmanContainerMeta]
	dockerHealthProbes cloneSlab[DockerHealthProbe]
	dockerUpdates      cloneSlab[DockerUpdateStatusMeta]
	dockerSwarms       cloneSlab[DockerSwarmInfo]
	dockerCmds         cloneSlab[models.DockerHostCommandStatus]
	dockerSecurity     cloneSlab[models.DockerHostSecurity]
	dockerIDConflicts  cloneSlab[models.DockerHostIdentityConflict]
	dockerPorts        cloneSlab[DockerPortMeta]
	dockerNetworks     cloneSlab[DockerNetworkMeta]
	dockerMounts       cloneSlab[DockerMountMeta]
	dockerSubnets      cloneSlab[DockerNetworkSubnetMeta]
	dockerContainers   cloneSlab[models.DockerContainer]
	dockerImages       cloneSlab[models.DockerImage]
	dockerVolumes      cloneSlab[models.DockerVolume]
	dockerNetworksRaw  cloneSlab[models.DockerNetwork]
	dockerServices     cloneSlab[models.DockerService]
	dockerTasks        cloneSlab[models.DockerTask]
	dockerNodes        cloneSlab[models.DockerNode]
	dockerSecrets      cloneSlab[models.DockerSecret]
	dockerConfigs      cloneSlab[models.DockerConfig]
	k8sServicePorts    cloneSlab[K8sServicePort]
	k8sEndpointPorts   cloneSlab[K8sEndpointPort]
	k8sPodContainers   cloneSlab[K8sPodContainer]
	k8sMetricCaps      cloneSlab[K8sMetricCapabilities]
	storageConsumers   cloneSlab[StorageConsumerMeta]
	storageRisks       cloneSlab[StorageRisk]
	storageRiskReasons cloneSlab[StorageRiskReason]
	poolHealths        cloneSlab[PoolHealth]
	zfsPools           cloneSlab[models.ZFSPool]
	zfsDevices         cloneSlab[models.ZFSDevice]
	zfsDatasets        cloneSlab[models.ZFSDataset]
	zfsScans           cloneSlab[models.ZFSScan]
	dataSources        cloneSlab[DataSource]
	incidents          cloneSlab[ResourceIncident]
	relationships      cloneSlab[ResourceRelationship]
	linkFolds          cloneSlab[ManualLinkFold]
	strings            cloneSlab[string]
	float64s           cloneSlab[float64]
	times              cloneSlab[time.Time]
	int64s             cloneSlab[int64]
	bools              cloneSlab[bool]
}

func newResourceCloneArena(countHint int) *resourceCloneArena {
	if countHint < 0 {
		countHint = 0
	}
	return &resourceCloneArena{remaining: countHint}
}

func (a *resourceCloneArena) setRemaining(remaining int) {
	if remaining < 1 {
		remaining = 1
	}
	a.remaining = remaining
}

func (a *resourceCloneArena) cap(perItem, maxChunk int) int {
	if a.remaining <= 1 {
		return 1
	}
	c := a.remaining * perItem
	if c > maxChunk {
		return maxChunk
	}
	if c < 1 {
		return 1
	}
	return c
}

func (a *resourceCloneArena) cloneStringSlice(in []string, nilIfEmpty bool) []string {
	return cloneArenaSlice(&a.strings, in, a.cap(4, 1024), nilIfEmpty)
}

func (a *resourceCloneArena) cloneDataSourceSlice(in []DataSource) []DataSource {
	return cloneArenaSlice(&a.dataSources, in, a.cap(2, 512), false)
}

func (a *resourceCloneArena) cloneTimePtr(in *time.Time) *time.Time {
	return cloneArenaPtr(&a.times, in, a.cap(1, 256))
}

func (a *resourceCloneArena) cloneInt64Ptr(in *int64) *int64 {
	return cloneArenaPtr(&a.int64s, in, a.cap(2, 512))
}

func (a *resourceCloneArena) cloneFloat64Ptr(in *float64) *float64 {
	return cloneArenaPtr(&a.float64s, in, a.cap(1, 256))
}

func (a *resourceCloneArena) cloneBoolPtr(in *bool) *bool {
	return cloneArenaPtr(&a.bools, in, a.cap(1, 256))
}

func (a *resourceCloneArena) cloneStringPtr(in *string) *string {
	return cloneArenaPtr(&a.strings, in, a.cap(1, 256))
}

func (a *resourceCloneArena) cloneMaterializedResource(in *Resource) Resource {
	if in == nil {
		return Resource{}
	}
	out := a.cloneResourceData(in)
	if in.Canonical != nil {
		canonical := cloneArenaPtr(&a.canonicals, in.Canonical, a.cap(1, 256))
		canonical.Aliases = a.cloneStringSlice(in.Canonical.Aliases, false)
		canonical.SupersededIDs = a.cloneStringSlice(in.Canonical.SupersededIDs, false)
		out.Canonical = canonical
	}
	if in.Policy != nil {
		policy := cloneArenaPtr(&a.policies, in.Policy, a.cap(1, 256))
		policy.Routing.Redact = cloneArenaSlice(&a.redactions, in.Policy.Routing.Redact, a.cap(2, 512), true)
		out.Policy = policy
	}
	return out
}

func (a *resourceCloneArena) cloneResourceData(in *Resource) Resource {
	out := *in
	out.DiscoveryTarget = cloneArenaPtr(&a.discoveryTargets, in.DiscoveryTarget, a.cap(1, 256))
	out.MetricsTarget = cloneArenaPtr(&a.metricsTargets, in.MetricsTarget, a.cap(1, 256))
	out.SupersededCanonicalIDs = a.cloneStringSlice(in.SupersededCanonicalIDs, false)
	out.PlatformScopes = a.cloneStringSlice(in.PlatformScopes, false)
	out.Sources = a.cloneDataSourceSlice(in.Sources)
	out.SourceStatus = cloneSourceStatusMap(in.SourceStatus)
	out.Identity = a.cloneResourceIdentity(in.Identity)
	out.Metrics = a.cloneResourceMetrics(in.Metrics)
	out.ParentID = a.cloneStringPtr(in.ParentID)
	out.parentBySource = cloneParentBySourceMap(in.parentBySource)
	out.linkFolds = a.cloneManualLinkFolds(in.linkFolds)
	out.Tags = a.cloneStringSlice(in.Tags, false)
	out.Incidents = cloneArenaSlice(&a.incidents, in.Incidents, a.cap(1, 256), true)
	out.Relationships = cloneArenaSlice(&a.relationships, in.Relationships, a.cap(2, 512), true)
	out.Proxmox = a.cloneProxmoxData(in.Proxmox)
	out.Storage = a.cloneStorageMeta(in.Storage)
	out.Agent = cloneAgentData(in.Agent)
	out.Docker = a.cloneDockerData(in.Docker)
	out.PBS = clonePBSData(in.PBS)
	out.PMG = clonePMGData(in.PMG)
	out.Kubernetes = a.cloneK8sData(in.Kubernetes)
	out.PhysicalDisk = clonePhysicalDiskMeta(in.PhysicalDisk)
	out.Ceph = cloneCephMeta(in.Ceph)
	out.TrueNAS = cloneTrueNASData(in.TrueNAS)
	out.VMware = cloneVMwareData(in.VMware)
	out.VirtualMachine = cloneArenaPtr(&a.virtualMachines, in.VirtualMachine, a.cap(1, 128))
	out.Availability = cloneAvailabilityData(in.Availability)
	out.AvailabilityChecks = cloneAvailabilityDataSlice(in.AvailabilityChecks)
	out.FacetCounts = resourceFacetCounts(out)
	return out
}

func (a *resourceCloneArena) cloneResourceIdentity(in ResourceIdentity) ResourceIdentity {
	out := in
	out.Hostnames = a.cloneStringSlice(in.Hostnames, false)
	out.IPAddresses = a.cloneStringSlice(in.IPAddresses, false)
	out.MACAddresses = a.cloneStringSlice(in.MACAddresses, false)
	return out
}

func (a *resourceCloneArena) cloneMetricValue(in *MetricValue) *MetricValue {
	if in == nil {
		return nil
	}
	out := cloneArenaPtr(&a.metricValues, in, a.cap(4, 512))
	out.Used = a.cloneInt64Ptr(in.Used)
	out.Total = a.cloneInt64Ptr(in.Total)
	out.Free = a.cloneInt64Ptr(in.Free)
	return out
}

func (a *resourceCloneArena) cloneResourceMetrics(in *ResourceMetrics) *ResourceMetrics {
	if in == nil {
		return nil
	}
	out := cloneArenaPtr(&a.metrics, in, a.cap(1, 256))
	out.CPU = a.cloneMetricValue(in.CPU)
	out.Memory = a.cloneMetricValue(in.Memory)
	out.Disk = a.cloneMetricValue(in.Disk)
	out.NetIn = a.cloneMetricValue(in.NetIn)
	out.NetOut = a.cloneMetricValue(in.NetOut)
	out.DiskRead = a.cloneMetricValue(in.DiskRead)
	out.DiskWrite = a.cloneMetricValue(in.DiskWrite)
	out.NetInObservedAt = a.cloneTimePtr(in.NetInObservedAt)
	out.NetOutObservedAt = a.cloneTimePtr(in.NetOutObservedAt)
	out.DiskReadObservedAt = a.cloneTimePtr(in.DiskReadObservedAt)
	out.DiskWriteObservedAt = a.cloneTimePtr(in.DiskWriteObservedAt)
	return out
}

func (a *resourceCloneArena) cloneManualLinkFolds(in []ManualLinkFold) []ManualLinkFold {
	if in == nil {
		return nil
	}
	if len(in) == 0 {
		return make([]ManualLinkFold, 0)
	}
	out := a.linkFolds.allocSlice(len(in), a.cap(1, 128))
	for i, fold := range in {
		fold.Sources = a.cloneDataSourceSlice(fold.Sources)
		fold.HolderOwn = a.cloneDataSourceSlice(fold.HolderOwn)
		fold.FoldedOwn = a.cloneDataSourceSlice(fold.FoldedOwn)
		out[i] = fold
	}
	return out
}

func (a *resourceCloneArena) cloneNetworkInterfaces(in []NetworkInterface) []NetworkInterface {
	if in == nil {
		return nil
	}
	if len(in) == 0 {
		return make([]NetworkInterface, 0)
	}
	out := a.netIfaces.allocSlice(len(in), a.cap(2, 256))
	for i := range in {
		out[i] = in[i]
		out[i].Addresses = a.cloneStringSlice(in[i].Addresses, false)
		out[i].SpeedMbps = a.cloneInt64Ptr(in[i].SpeedMbps)
		out[i].LinkUp = a.cloneBoolPtr(in[i].LinkUp)
	}
	return out
}

func (a *resourceCloneArena) cloneProxmoxData(in *ProxmoxData) *ProxmoxData {
	if in == nil {
		return nil
	}
	out := cloneArenaPtr(&a.proxmox, in, a.cap(1, 256))
	out.Memory = cloneArenaPtr(&a.memories, in.Memory, a.cap(1, 256))
	out.Temperature = a.cloneFloat64Ptr(in.Temperature)
	out.TemperatureDetails = cloneTemperature(in.TemperatureDetails)
	out.CPUInfo = cloneArenaPtr(&a.cpuInfos, in.CPUInfo, a.cap(1, 128))
	out.LoadAverage = cloneArenaSlice(&a.float64s, in.LoadAverage, a.cap(1, 256), false)
	out.NodeAliases = a.cloneStringSlice(in.NodeAliases, false)
	out.NetworkInterfaces = a.cloneNetworkInterfaces(in.NetworkInterfaces)
	out.Accelerators = a.cloneStringSlice(in.Accelerators, false)
	out.DockerCheckedAt = a.cloneTimePtr(in.DockerCheckedAt)
	out.TemperatureMonitoringEnabled = a.cloneBoolPtr(in.TemperatureMonitoringEnabled)
	out.PendingUpdatesCheckedAt = a.cloneTimePtr(in.PendingUpdatesCheckedAt)
	out.SensorSetupOutdated = a.cloneBoolPtr(in.SensorSetupOutdated)
	out.PackageUpdates = cloneAgentPackageUpdateMeta(in.PackageUpdates)
	return out
}

func (a *resourceCloneArena) cloneStorageMeta(in *StorageMeta) *StorageMeta {
	if in == nil {
		return nil
	}
	out := cloneArenaPtr(&a.storage, in, a.cap(1, 128))
	out.ContentTypes = a.cloneStringSlice(in.ContentTypes, false)
	out.AliasIDs = a.cloneStringSlice(in.AliasIDs, false)
	out.Nodes = a.cloneStringSlice(in.Nodes, false)
	out.ConsumerTypes = a.cloneStringSlice(in.ConsumerTypes, false)
	out.TopConsumers = cloneArenaSlice(&a.storageConsumers, in.TopConsumers, a.cap(2, 256), true)
	if in.Risk != nil {
		risk := cloneArenaPtr(&a.storageRisks, in.Risk, a.cap(1, 64))
		risk.Reasons = cloneArenaSlice(&a.storageRiskReasons, in.Risk.Reasons, a.cap(2, 128), true)
		out.Risk = risk
	}
	if in.PoolHealth != nil {
		ph := cloneArenaPtr(&a.poolHealths, in.PoolHealth, a.cap(1, 64))
		ph.EvidenceCodes = a.cloneStringSlice(in.PoolHealth.EvidenceCodes, false)
		out.PoolHealth = ph
	}
	if in.ZFSPool != nil {
		zfs := cloneArenaPtr(&a.zfsPools, in.ZFSPool, a.cap(1, 64))
		zfs.Devices = cloneArenaSlice(&a.zfsDevices, in.ZFSPool.Devices, a.cap(2, 128), true)
		zfs.Datasets = cloneArenaSlice(&a.zfsDatasets, in.ZFSPool.Datasets, a.cap(2, 128), true)
		if in.ZFSPool.ScanDetails != nil {
			scan := cloneArenaPtr(&a.zfsScans, in.ZFSPool.ScanDetails, a.cap(1, 64))
			scan.StartedAt = a.cloneTimePtr(in.ZFSPool.ScanDetails.StartedAt)
			scan.EndedAt = a.cloneTimePtr(in.ZFSPool.ScanDetails.EndedAt)
			zfs.ScanDetails = scan
		}
		out.ZFSPool = zfs
	}
	return out
}

func (a *resourceCloneArena) cloneDockerData(in *DockerData) *DockerData {
	if in == nil {
		return nil
	}
	out := cloneArenaPtr(&a.docker, in, a.cap(1, 128))
	out.Memory = cloneArenaPtr(&a.agentMemories, in.Memory, a.cap(1, 128))
	out.OOMKilled = a.cloneBoolPtr(in.OOMKilled)
	out.Temperature = a.cloneFloat64Ptr(in.Temperature)
	out.LoadAverage = cloneArenaSlice(&a.float64s, in.LoadAverage, a.cap(1, 128), false)
	out.TokenLastUsedAt = a.cloneTimePtr(in.TokenLastUsedAt)
	out.UpdatesLastCheckedAt = a.cloneTimePtr(in.UpdatesLastCheckedAt)
	out.ImagesUsage = cloneArenaPtr(&a.dockerStorageUsage, in.ImagesUsage, a.cap(1, 64))
	out.ContainersUsage = cloneArenaPtr(&a.dockerStorageUsage, in.ContainersUsage, a.cap(1, 64))
	out.VolumesUsage = cloneArenaPtr(&a.dockerStorageUsage, in.VolumesUsage, a.cap(1, 64))
	out.BuildCacheUsage = cloneArenaPtr(&a.dockerStorageUsage, in.BuildCacheUsage, a.cap(1, 64))
	out.Ports = cloneArenaSlice(&a.dockerPorts, in.Ports, a.cap(2, 256), false)
	out.HealthcheckTargets = a.cloneStringSlice(in.HealthcheckTargets, false)
	out.HealthProbe = cloneArenaPtr(&a.dockerHealthProbes, in.HealthProbe, a.cap(1, 64))
	out.FailureLog = in.FailureLog.Clone()
	out.Labels = cloneStringMap(in.Labels)
	out.EngineLabels = cloneStringMap(in.EngineLabels)
	out.Networks = cloneArenaSlice(&a.dockerNetworks, in.Networks, a.cap(1, 256), false)
	out.Mounts = cloneArenaSlice(&a.dockerMounts, in.Mounts, a.cap(1, 256), false)
	out.Accelerators = a.cloneStringSlice(in.Accelerators, false)
	out.Filesystems = filesystem.Clone(in.Filesystems)
	out.UpdateStatus = cloneArenaPtr(&a.dockerUpdates, in.UpdateStatus, a.cap(1, 128))
	out.NetworkUpdate = in.NetworkUpdate.Clone()
	out.ComposeUpdate = in.ComposeUpdate.Clone()
	out.BlockIO = cloneArenaPtr(&a.dockerBlockIO, in.BlockIO, a.cap(1, 128))
	out.Podman = cloneArenaPtr(&a.dockerPodman, in.Podman, a.cap(1, 64))
	out.RepoTags = a.cloneStringSlice(in.RepoTags, false)
	out.RepoDigests = a.cloneStringSlice(in.RepoDigests, false)
	out.Options = cloneStringMap(in.Options)
	out.Subnets = cloneArenaSlice(&a.dockerSubnets, in.Subnets, a.cap(1, 128), false)
	out.StartedAt = a.cloneTimePtr(in.StartedAt)
	out.FinishedAt = a.cloneTimePtr(in.FinishedAt)
	out.CompletedAt = a.cloneTimePtr(in.CompletedAt)
	out.ObjectCreatedAt = a.cloneTimePtr(in.ObjectCreatedAt)
	out.ObjectUpdatedAt = a.cloneTimePtr(in.ObjectUpdatedAt)
	out.Command = cloneArenaPtr(&a.dockerCmds, in.Command, a.cap(1, 64))
	if in.Security != nil {
		sec := cloneArenaPtr(&a.dockerSecurity, in.Security, a.cap(1, 64))
		sec.AuthorizationPlugins = a.cloneStringSlice(in.Security.AuthorizationPlugins, true)
		out.Security = sec
	}
	if in.IdentityConflict != nil {
		ic := cloneArenaPtr(&a.dockerIDConflicts, in.IdentityConflict, a.cap(1, 64))
		ic.Hostnames = a.cloneStringSlice(in.IdentityConflict.Hostnames, true)
		ic.MachineIDs = a.cloneStringSlice(in.IdentityConflict.MachineIDs, true)
		out.IdentityConflict = ic
	}
	out.Swarm = cloneArenaPtr(&a.dockerSwarms, in.Swarm, a.cap(1, 64))
	out.NetworkInterfaces = a.cloneNetworkInterfaces(in.NetworkInterfaces)
	out.Disks = cloneArenaSlice(&a.disks, in.Disks, a.cap(1, 128), false)
	out.Containers = cloneArenaSlice(&a.dockerContainers, in.Containers, a.cap(2, 128), true)
	out.Images = cloneArenaSlice(&a.dockerImages, in.Images, a.cap(2, 128), true)
	out.Volumes = cloneArenaSlice(&a.dockerVolumes, in.Volumes, a.cap(2, 128), true)
	out.NetworksRaw = cloneArenaSlice(&a.dockerNetworksRaw, in.NetworksRaw, a.cap(2, 128), true)
	out.Services = cloneArenaSlice(&a.dockerServices, in.Services, a.cap(2, 128), true)
	out.Tasks = cloneArenaSlice(&a.dockerTasks, in.Tasks, a.cap(2, 128), true)
	out.Nodes = cloneArenaSlice(&a.dockerNodes, in.Nodes, a.cap(1, 64), true)
	out.Secrets = cloneArenaSlice(&a.dockerSecrets, in.Secrets, a.cap(1, 64), true)
	out.Configs = cloneArenaSlice(&a.dockerConfigs, in.Configs, a.cap(1, 64), true)
	return out
}

func (a *resourceCloneArena) cloneK8sData(in *K8sData) *K8sData {
	if in == nil {
		return nil
	}
	out := cloneArenaPtr(&a.k8s, in, a.cap(1, 128))
	out.Roles = a.cloneStringSlice(in.Roles, false)
	out.Temperature = a.cloneFloat64Ptr(in.Temperature)
	out.Labels = cloneStringMap(in.Labels)
	out.ExternalIPs = a.cloneStringSlice(in.ExternalIPs, false)
	out.ServicePorts = cloneArenaSlice(&a.k8sServicePorts, in.ServicePorts, a.cap(1, 128), false)
	out.Selector = cloneStringMap(in.Selector)
	out.LastScheduleTime = a.cloneTimePtr(in.LastScheduleTime)
	out.LastSuccessfulTime = a.cloneTimePtr(in.LastSuccessfulTime)
	out.StartTime = a.cloneTimePtr(in.StartTime)
	out.CompletionTime = a.cloneTimePtr(in.CompletionTime)
	out.Hosts = a.cloneStringSlice(in.Hosts, false)
	out.Addresses = a.cloneStringSlice(in.Addresses, false)
	out.EndpointPorts = cloneArenaSlice(&a.k8sEndpointPorts, in.EndpointPorts, a.cap(1, 128), false)
	out.PolicyTypes = a.cloneStringSlice(in.PolicyTypes, false)
	out.AllowVolumeExpansion = a.cloneBoolPtr(in.AllowVolumeExpansion)
	out.ParameterKeys = a.cloneStringSlice(in.ParameterKeys, false)
	out.DataKeys = a.cloneStringSlice(in.DataKeys, false)
	out.BinaryDataKeys = a.cloneStringSlice(in.BinaryDataKeys, false)
	out.AutomountServiceAccountToken = a.cloneBoolPtr(in.AutomountServiceAccountToken)
	out.ImagePullSecrets = a.cloneStringSlice(in.ImagePullSecrets, false)
	out.Hard = cloneStringMap(in.Hard)
	out.Used = cloneStringMap(in.Used)
	out.LimitTypes = a.cloneStringSlice(in.LimitTypes, false)
	out.MetricTypes = a.cloneStringSlice(in.MetricTypes, false)
	out.AccessModes = a.cloneStringSlice(in.AccessModes, false)
	out.FirstSeen = a.cloneTimePtr(in.FirstSeen)
	out.EventTime = a.cloneTimePtr(in.EventTime)
	out.CreatedAt = a.cloneTimePtr(in.CreatedAt)
	out.MetricCapabilities = cloneArenaPtr(&a.k8sMetricCaps, in.MetricCapabilities, a.cap(1, 128))
	out.PodContainers = cloneArenaSlice(&a.k8sPodContainers, in.PodContainers, a.cap(2, 256), false)
	return out
}
