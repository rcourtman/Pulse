import type { ResourceType as MetricsHistoryResourceType } from '@/api/charts';
import {
  DOCKER_RUNTIME_METRICS_HISTORY_GROUPS,
  getGPUMetricsHistoryGroups,
  HOST_METRICS_HISTORY_GROUPS,
} from '@/components/shared/hostMetricsHistoryModel';
import type {
  GuestDrawerHistoryDeferredMetric,
  GuestDrawerHistoryTarget,
} from '@/components/Workloads/guestDrawerModel';
import {
  GUEST_DRAWER_HISTORY_GROUPS,
  type GuestDrawerHistoryGroupConfig,
} from '@/components/Workloads/guestDrawerModel';
import type { HostGPUSensor } from '@/types/api';
import type { Resource } from '@/types/resource';
import { getDiskPercent, getMemoryPercent } from '@/types/resource';
import {
  getPhysicalDiskTemperaturePresentation,
  isPhysicalDiskTemperatureCurrent,
} from '@/features/storageBackups/diskTemperaturePresentation';
import { asTrimmedString } from '@/utils/stringUtils';
import { getMemoryObservationPresentation } from '@/utils/memoryObservation';
import { getWorkloadGuestDiskRead } from '@/utils/workloadGuestPresentation';
import {
  getAgentFirstReportStatusIndicator,
  isTrueNASSystemResource,
} from '@/utils/agentResources';
import {
  ensureStaleNoticeSentence,
  getKubernetesSourceFreshnessNotice,
  getResourceStaleness,
} from '@/features/platformPage/resourceStaleness';
import { getDockerContainerStaleNotice } from '@/features/docker/dockerPageModel';
import { getPBSServerPollStaleness } from '@/features/proxmox/proxmoxBackupStaleness';
import { getCephClusterStaleNotice } from '@/features/proxmox/proxmoxCephClusterDrawerModel';
import { getMailGatewayStaleNotice } from '@/features/proxmox/ProxmoxMailGatewayDrawer';
import {
  getStandaloneMachineStaleness,
  getStandaloneVMStaleness,
} from '@/features/standalone/standaloneStaleness';
import { getResourceSourceHealth, getResourceSourceStatus } from '@/utils/resourceSourceHealth';
import { getTrueNASStaleNotice } from '@/utils/truenasDatasetState';
import { getVmwareStaleNotice } from '@/utils/vmwareDisplay';

const finiteMetric = (value: number | undefined): number | undefined =>
  typeof value === 'number' && Number.isFinite(value) ? value : undefined;

// History stores the percentage the platform reports. On PBS that is not used
// over total, because the total includes space only root can use, so a live or
// last known value must be the reported one to sit on the stored line.
const storedDiskPercent = (resource: Resource): number | undefined => {
  const reported = finiteMetric(resource.disk?.current);
  return reported !== undefined && reported > 0 && reported <= 100
    ? reported
    : finiteMetric(getDiskPercent(resource));
};

const maxFiniteGPUValue = (
  resource: Resource,
  select: (gpu: HostGPUSensor) => number | undefined,
): number | undefined => {
  let maximum: number | undefined;
  for (const gpu of resource.agent?.sensors?.gpu ?? []) {
    const value = finiteMetric(select(gpu));
    if (value === undefined) continue;
    maximum = maximum === undefined ? value : Math.max(maximum, value);
  }
  return maximum;
};

const getResourceGPUUtilizationPercent = (resource: Resource): number | undefined =>
  maxFiniteGPUValue(resource, (gpu) => {
    const utilization = finiteMetric(gpu.utilizationPercent);
    return utilization !== undefined && utilization >= 0 && utilization <= 100
      ? utilization
      : undefined;
  });

const getResourceGPUMemoryPercent = (resource: Resource): number | undefined =>
  maxFiniteGPUValue(resource, (gpu) => {
    const used = finiteMetric(gpu.memoryUsedBytes);
    const total = finiteMetric(gpu.memoryTotalBytes);
    if (used === undefined || total === undefined || used < 0 || total <= 0) return undefined;
    return Math.min(100, Math.max(0, (used / total) * 100));
  });

const getResourceGPUTemperatureCelsius = (resource: Resource): number | undefined =>
  maxFiniteGPUValue(resource, (gpu) => {
    const temperature = finiteMetric(gpu.temperatureCelsius);
    return temperature !== undefined && temperature > 0 && temperature <= 150
      ? temperature
      : undefined;
  });

const NODE_METRICS_HISTORY_GROUPS = HOST_METRICS_HISTORY_GROUPS.filter(
  (group) => group.id !== 'disk-io',
);

// A Backup Server or Mail Gateway reports its own CPU, memory and root disk.
// Neither sends network or disk rates or a temperature with its status.
const PROXMOX_SERVICE_METRICS_HISTORY_GROUPS = HOST_METRICS_HISTORY_GROUPS.filter(
  (group) => group.id === 'utilization',
);

const STORAGE_METRICS_HISTORY_GROUPS: GuestDrawerHistoryGroupConfig[] = [
  {
    id: 'capacity',
    label: 'Capacity',
    unit: '%',
    series: [{ metric: 'usage', label: 'Used', unit: '%', color: '#22c55e' }],
  },
];

const DISK_METRICS_HISTORY_GROUPS: GuestDrawerHistoryGroupConfig[] = [
  {
    id: 'disk-activity',
    label: 'Activity',
    unit: '%',
    series: [{ metric: 'disk', label: 'Busy', unit: '%', color: '#8b5cf6' }],
  },
  {
    id: 'disk-io',
    label: 'Disk I/O',
    unit: 'B/s',
    series: [
      { metric: 'diskread', label: 'Read', unit: 'B/s', color: '#3b82f6' },
      { metric: 'diskwrite', label: 'Write', unit: 'B/s', color: '#f59e0b' },
    ],
  },
  {
    id: 'disk-thermal',
    label: 'Temperature',
    unit: 'C',
    series: [{ metric: 'smart_temp', label: 'Disk', unit: 'C', color: '#ef4444' }],
  },
];

const getBaseMetricsHistoryGroups = (
  resourceType: MetricsHistoryResourceType | undefined,
): GuestDrawerHistoryGroupConfig[] => {
  switch (resourceType) {
    case 'agent':
      return HOST_METRICS_HISTORY_GROUPS;
    case 'docker-host':
      return DOCKER_RUNTIME_METRICS_HISTORY_GROUPS;
    case 'node':
      return NODE_METRICS_HISTORY_GROUPS;
    case 'storage':
      return STORAGE_METRICS_HISTORY_GROUPS;
    case 'disk':
      return DISK_METRICS_HISTORY_GROUPS;
    default:
      return GUEST_DRAWER_HISTORY_GROUPS;
  }
};

// A Pulse agent on the same machine or disk stores the readings the platform
// itself does not give.
const hasAgentReadings = (resource: Resource): boolean =>
  resource.sources?.includes('agent') === true ||
  Boolean(getResourceSourceStatus(resource, 'agent'));

// TrueNAS gives no disk busy time, and a rate per disk only on releases that
// report one (CORE, and SCALE before 25.04).
const TRUENAS_DISK_METRICS_HISTORY_GROUPS = DISK_METRICS_HISTORY_GROUPS.filter(
  (group) => group.id !== 'disk-activity',
);
const TRUENAS_DISK_WITHOUT_RATES_HISTORY_GROUPS = TRUENAS_DISK_METRICS_HISTORY_GROUPS.filter(
  (group) => group.id !== 'disk-io',
);

// TrueNAS reports no disk usage for an app.
const TRUENAS_APP_METRICS_HISTORY_GROUPS = GUEST_DRAWER_HISTORY_GROUPS.map((group) => ({
  ...group,
  series: group.series.filter((series) => series.metric !== 'disk'),
}));

const getAPIOnlyMetricsHistoryGroups = (
  resource: Resource,
  targetType: MetricsHistoryResourceType | undefined,
): GuestDrawerHistoryGroupConfig[] | null => {
  if (hasAgentReadings(resource)) return null;
  if (resource.type === 'pbs' || resource.type === 'pmg') {
    return PROXMOX_SERVICE_METRICS_HISTORY_GROUPS;
  }
  if (!isTrueNASScopedResource(resource)) return null;
  if (targetType === 'app-container') return TRUENAS_APP_METRICS_HISTORY_GROUPS;
  if (targetType === 'disk') {
    return finiteMetric(resource.diskIO?.readRate) !== undefined ||
      finiteMetric(resource.diskIO?.writeRate) !== undefined
      ? TRUENAS_DISK_METRICS_HISTORY_GROUPS
      : TRUENAS_DISK_WITHOUT_RATES_HISTORY_GROUPS;
  }
  return null;
};

export const getResourceMetricsHistoryGroups = (
  resource: Resource,
): GuestDrawerHistoryGroupConfig[] => {
  const target = getResourceMetricsHistoryTarget(resource);
  const apiOnlyGroups = getAPIOnlyMetricsHistoryGroups(resource, target?.resourceType);
  if (apiOnlyGroups) return apiOnlyGroups;
  const baseGroups = getBaseMetricsHistoryGroups(target?.resourceType);
  const supportsGPUHistory = target?.resourceType === 'agent' || target?.resourceType === 'node';
  return supportsGPUHistory
    ? [...baseGroups, ...getGPUMetricsHistoryGroups(resource.agent?.sensors?.gpu)]
    : baseGroups;
};

// The Kubernetes agent's readings are stored per pod. Clusters, nodes and
// deployments have a target but nothing is ever recorded against it, so their
// charts would stay empty. A node that also runs a host agent is charted as
// that machine.
const TARGETS_WITHOUT_HISTORY = new Set(['k8s-cluster', 'k8s-node', 'k8s-deployment']);

export const getResourceMetricsHistoryTarget = (
  resource: Resource,
): GuestDrawerHistoryTarget | null => {
  const metricsType = asTrimmedString(resource.metricsTarget?.resourceType);
  const metricsId = asTrimmedString(resource.metricsTarget?.resourceId);
  // TrueNAS host history can still be returning useful data after one tick.
  // Keep the host's read and poll independently of disk/VM history.
  const readTiming = isTrueNASSystemResource(resource) ? { pollAfterRead: true } : undefined;
  if (metricsType && TARGETS_WITHOUT_HISTORY.has(metricsType)) return null;
  // TrueNAS lists its virtual machines but gives no usage for them.
  if (resource.type === 'vm' && isTrueNASScopedResource(resource) && !hasAgentReadings(resource)) {
    return null;
  }
  if (metricsType && metricsId) {
    return {
      resourceType: metricsType as MetricsHistoryResourceType,
      resourceId: metricsId,
      ...readTiming,
    };
  }

  if (resource.type === 'agent') {
    const resourceId = asTrimmedString(resource.id);
    return resourceId ? { resourceType: 'agent', resourceId, ...readTiming } : null;
  }

  return null;
};

// Any resource that resolves a metrics history target can chart history. Each target type selects the catalog that matches the metrics
// actually persisted for it; storage and physical disks must not inherit the
// CPU/network workload catalog merely because they use the shared renderer.
// Gating on type === 'agent' silently hid history for Docker containers
// even though the store records their CPU/memory/disk/IO samples.
export const resourceSupportsMetricsHistory = (resource: Resource): boolean =>
  getResourceMetricsHistoryTarget(resource) !== null;

const isProxmoxGuest = (resource: Resource): boolean =>
  (resource.type === 'vm' || resource.type === 'system-container') &&
  (resource.platformType === 'proxmox-pve' ||
    resource.platformScopes?.includes('proxmox-pve') === true);

// The guest kind decides whether a Proxmox listing reading counts cache, the
// same distinction the Workloads drawer makes.
const memoryReading = (resource: Resource) =>
  getMemoryObservationPresentation(
    resource.memory ? finiteMetric(getMemoryPercent(resource)) : undefined,
    resource.memory?.observation,
    isProxmoxGuest(resource),
    {
      agentStale: resource.agent?.stale === true,
      guestKind:
        resource.type === 'vm'
          ? 'vm'
          : resource.type === 'system-container'
            ? 'container'
            : undefined,
    },
  );

const guestDiskReading = (resource: Resource, nowMs?: number) => {
  if (!isProxmoxGuest(resource)) return null;
  // A linked source can keep the canonical resource online while Proxmox
  // reports the VM stopped. Judge filesystem carriers by the native state,
  // using the same read admission as Workloads and Alerts, not Last seen.
  const status = (asTrimmedString(resource.proxmox?.runtimeStatus) || resource.status)
    .trim()
    .toLowerCase();
  return getWorkloadGuestDiskRead(
    {
      status: status === 'offline' ? 'stopped' : status,
      diskStatusReason: resource.proxmox?.diskStatusReason,
      diskObservedAt: resource.proxmox?.diskObservedAt,
      // Match the Workloads projection: the linked agent owns filesystem
      // readings only when Proxmox supplied no filesystem list. Its own
      // reporting lease then qualifies them, not the unrelated QGA failure.
      disksFromAgent: resource.proxmox?.disks == null && resource.agent?.disks != null,
      agentStale: resource.agent?.stale === true,
    },
    resource.type === 'vm',
    nowMs === undefined ? undefined : () => nowMs,
  );
};

// A physical disk's reading and its collection state both live on
// physicalDisk, so read them only together: websocket rows carry no top-level
// temperature for a disk, which only the REST mapper copies across. The
// reading may be a last known one kept while the current observation could
// not collect it, such as a disk in standby or a host agent past its
// reporting lease, and is then never current. A disk sends 0 when it has no
// reading at all.
const resourceTemperature = (resource: Resource): number | undefined =>
  resource.physicalDisk ? resource.physicalDisk.temperature || undefined : resource.temperature;

const isResourceTemperatureCurrent = (resource: Resource): boolean =>
  isPhysicalDiskTemperatureCurrent(resource.physicalDisk?.collection);

export const isTrueNASScopedResource = (resource: Resource): boolean =>
  resource.platformType === 'truenas' ||
  resource.platformScopes?.includes('truenas') === true ||
  resource.sources?.includes('truenas') === true ||
  resource.storage?.platform === 'truenas' ||
  Boolean(resource.truenas) ||
  isTrueNASSystemResource(resource);

const getRetainedTrueNASReading = (
  resource: Resource,
  nowMs?: number,
): {
  kind: 'system' | 'storage' | 'disk' | 'app' | 'vm';
  message: string;
  hasLiveAge: boolean;
} | null => {
  if (!isTrueNASScopedResource(resource)) return null;
  const stale = getTrueNASStaleNotice(resource, nowMs);
  if (!stale) return null;
  const message = ensureStaleNoticeSentence(stale.detail);
  const hasLiveAge = typeof stale.lastReadingMs === 'number';
  if (isTrueNASSystemResource(resource)) {
    // Keep live Pulse-agent host metrics flowing when only the TrueNAS API
    // stalled, unless backend health itself marked the system stale.
    if (
      getResourceSourceHealth(resource, 'agent') === 'connected' &&
      !getResourceStaleness(resource)
    ) {
      return null;
    }
    return { kind: 'system', message, hasLiveAge };
  }
  if (resource.type === 'storage' || resource.type === 'pool' || resource.type === 'dataset') {
    return { kind: 'storage', message, hasLiveAge };
  }
  if (resource.type === 'physical_disk') {
    return { kind: 'disk', message, hasLiveAge };
  }
  if (Boolean(resource.truenas?.app) || resource.type === 'app-container') {
    return { kind: 'app', message, hasLiveAge };
  }
  if (Boolean(resource.truenas?.vm) || resource.type === 'vm') {
    return { kind: 'vm', message, hasLiveAge };
  }
  return null;
};

const isVmwareScopedStorage = (resource: Resource): boolean =>
  resource.type === 'storage' &&
  (resource.platformType === 'vmware-vsphere' ||
    resource.platformScopes?.includes('vmware-vsphere') === true ||
    resource.sources?.includes('vmware-vsphere') === true ||
    resource.sources?.includes('vmware') === true ||
    Boolean(resource.vmware) ||
    Boolean(resource.sourceStatus?.vmware) ||
    Boolean(resource.sourceStatus?.['vmware-vsphere']) ||
    Boolean(getResourceSourceStatus(resource, 'vmware-vsphere')));

const isVmwareScopedVM = (resource: Resource): boolean =>
  resource.type === 'vm' &&
  (resource.platformType === 'vmware-vsphere' ||
    resource.platformScopes?.includes('vmware-vsphere') === true ||
    resource.sources?.includes('vmware-vsphere') === true ||
    resource.sources?.includes('vmware') === true ||
    Boolean(resource.vmware));

const getRetainedVcenterReading = (
  resource: Resource,
  nowMs?: number,
): { kind: 'host' | 'vm' | 'storage'; message: string; hasLiveAge: boolean } | null => {
  const kind: 'host' | 'vm' | 'storage' | null =
    resource.type === 'agent' &&
    (resource.platformType === 'vmware-vsphere' || Boolean(resource.vmware))
      ? 'host'
      : isVmwareScopedVM(resource)
        ? 'vm'
        : isVmwareScopedStorage(resource)
          ? 'storage'
          : null;
  if (!kind) return null;
  const stale = getVmwareStaleNotice(resource, nowMs);
  if (!stale) return null;
  // On a hybrid ESXi host or vSphere VM carrying a connected, non-stale Pulse
  // Agent, keep live agent host/guest metrics flowing while vCenter is silent.
  if (
    (kind === 'host' || kind === 'vm') &&
    getResourceSourceHealth(resource, 'agent') === 'connected' &&
    resource.agent?.stale !== true &&
    !getResourceStaleness(resource)
  ) {
    return null;
  }
  const subject = kind === 'host' ? 'host' : kind === 'vm' ? 'VM' : 'datastore';
  const message =
    stale.error || stale.kind === 'error'
      ? ensureStaleNoticeSentence(stale.detail)
      : stale.age
        ? `vCenter has not updated this ${subject} recently (last report ${stale.age} ago).`
        : `vCenter has not updated this ${subject} recently.`;
  return {
    kind,
    message,
    hasLiveAge: stale.lastReadingMs !== undefined,
  };
};

export const isStandaloneAgentVM = (resource: Resource): boolean =>
  resource.type === 'vm' &&
  !resource.proxmox &&
  !resource.vmware &&
  !resource.docker &&
  !resource.kubernetes &&
  !isTrueNASScopedResource(resource) &&
  resource.platformType !== 'proxmox-pve' &&
  resource.platformType !== 'vmware-vsphere' &&
  resource.platformType !== 'docker' &&
  resource.platformType !== 'kubernetes' &&
  (resource.sourceType === 'agent' ||
    resource.sources?.includes('agent') === true ||
    Boolean(resource.sourceStatus?.agent) ||
    Boolean(getResourceSourceStatus(resource, 'agent')));

const getRetainedStandaloneAgentReading = (
  resource: Resource,
  parentHost?: Resource,
  nowMs?: number,
): { kind: 'machine' | 'vm'; message: string; hasLiveAge: boolean } | null => {
  if (
    resource.type === 'agent' &&
    resource.platformType !== 'vmware-vsphere' &&
    !resource.vmware &&
    !isTrueNASScopedResource(resource)
  ) {
    const stale = getStandaloneMachineStaleness(resource, nowMs, {
      includeClockStale: false,
    });
    return stale
      ? {
          kind: 'machine',
          message: ensureStaleNoticeSentence(stale.detail),
          hasLiveAge: typeof stale.lastReadingMs === 'number',
        }
      : null;
  }
  if (isStandaloneAgentVM(resource)) {
    const stale = getStandaloneVMStaleness(resource, parentHost, nowMs);
    return stale
      ? {
          kind: 'vm',
          message: ensureStaleNoticeSentence(stale.detail),
          hasLiveAge: typeof stale.lastReadingMs === 'number',
        }
      : null;
  }
  return null;
};

const isDockerContainerResource = (resource: Resource): boolean =>
  resource.type === 'app-container' &&
  !isTrueNASScopedResource(resource) &&
  (resource.platformType === 'docker' ||
    Boolean(resource.docker) ||
    resource.sources?.includes('docker') === true);

const KUBERNETES_METRICS_RESOURCE_TYPES = new Set([
  'k8s-cluster',
  'k8s-node',
  'pod',
  'k8s-deployment',
]);

const isKubernetesMetricsResource = (resource: Resource): boolean =>
  KUBERNETES_METRICS_RESOURCE_TYPES.has(resource.type) ||
  (resource.type === 'agent' &&
    (resource.platformType === 'kubernetes' ||
      resource.platformScopes?.includes('kubernetes') === true ||
      resource.sources?.includes('kubernetes') === true ||
      Boolean(resource.kubernetes?.nodeUid) ||
      Boolean(resource.kubernetes?.kubeletVersion)));

const getRetainedKubernetesReading = (
  resource: Resource,
  nowMs?: number,
): { isNode: boolean; message: string; hasLiveAge: boolean } | null => {
  if (!isKubernetesMetricsResource(resource)) return null;
  const stale = getKubernetesSourceFreshnessNotice(resource, nowMs);
  if (!stale) return null;
  const isHybridAgentHost = resource.type === 'agent';
  // On a merged host carrying both Pulse Agent and Kubernetes node metadata,
  // keep live host CPU/memory/disk/network metrics flowing while the Pulse
  // Agent source is connected.
  if (isHybridAgentHost && getResourceSourceHealth(resource, 'agent') === 'connected') {
    return null;
  }
  return {
    isNode: isHybridAgentHost || resource.type === 'k8s-node',
    message: ensureStaleNoticeSentence(stale.detail),
    hasLiveAge: typeof stale.lastReadingMs === 'number',
  };
};

const getRetainedDockerContainerReading = (
  resource: Resource,
  parentHost?: Resource,
  nowMs?: number,
): { message: string; hasLiveAge: boolean } | null => {
  if (!isDockerContainerResource(resource)) return null;
  const stale = getDockerContainerStaleNotice(resource, parentHost, nowMs);
  if (!stale) return null;
  return {
    message: ensureStaleNoticeSentence(stale.detail),
    hasLiveAge: typeof stale.lastReadingMs === 'number',
  };
};

const getRetainedProxmoxSecondaryReading = (
  resource: Resource,
  nowMs?: number,
): { kind: 'host' | 'storage'; message: string; hasLiveAge: boolean } | null => {
  if (resource.type === 'ceph') {
    const stale = getCephClusterStaleNotice(resource, nowMs);
    return stale
      ? {
          kind: 'storage',
          message: ensureStaleNoticeSentence(stale.detail),
          hasLiveAge: typeof stale.lastReadingMs === 'number',
        }
      : null;
  }
  const isPbs = resource.type === 'pbs' || resource.platformType === 'proxmox-pbs';
  const isPmg = resource.type === 'pmg' || resource.platformType === 'proxmox-pmg';
  if (!isPbs && !isPmg) return null;
  const stale = isPbs
    ? getPBSServerPollStaleness(resource, nowMs)
    : getMailGatewayStaleNotice(resource, nowMs);
  if (!stale) return null;
  if (
    getResourceSourceHealth(resource, 'agent') === 'connected' &&
    resource.agent?.stale !== true &&
    !getResourceStaleness(resource)
  ) {
    return null;
  }
  return {
    kind: resource.type === 'storage' ? 'storage' : 'host',
    message: ensureStaleNoticeSentence(stale.detail),
    hasLiveAge: typeof stale.lastReadingMs === 'number',
  };
};

export const hasLiveResourceMetricsHistoryStaleAge = (
  resource: Resource,
  parentHost?: Resource,
): boolean =>
  Boolean(
    getRetainedVcenterReading(resource)?.hasLiveAge ||
    getRetainedTrueNASReading(resource)?.hasLiveAge ||
    getRetainedStandaloneAgentReading(resource, parentHost)?.hasLiveAge ||
    getRetainedKubernetesReading(resource)?.hasLiveAge ||
    getRetainedDockerContainerReading(resource, parentHost)?.hasLiveAge ||
    getRetainedProxmoxSecondaryReading(resource)?.hasLiveAge ||
    (resource.proxmox?.diskObservedAt && guestDiskReading(resource)?.state === 'last-known'),
  );

export const getResourceMetricsHistoryDeferredMetrics = (
  resource: Resource,
  nowMs?: number,
  parentHost?: Resource,
): Record<string, GuestDrawerHistoryDeferredMetric> => {
  const metrics: Record<string, GuestDrawerHistoryDeferredMetric> = {};
  const memory = memoryReading(resource);
  if (memory && memory.state !== 'current') {
    metrics.memory = {
      lastKnownValue:
        memory.state === 'unavailable' ? undefined : finiteMetric(getMemoryPercent(resource)),
      ...(memory.state === 'unknown' ? { valueLabel: 'freshness unknown' as const } : {}),
      message: memory.message,
    };
  }
  const disk = guestDiskReading(resource, nowMs);
  if (disk && disk.state !== 'current') {
    metrics.disk = {
      lastKnownValue:
        disk.state === 'last-known' && resource.disk ? storedDiskPercent(resource) : undefined,
      message: disk.message,
    };
  }
  const retainedVcenter = getRetainedVcenterReading(resource, nowMs);
  if (retainedVcenter) {
    const { kind, message } = retainedVcenter;
    if (kind === 'host' || kind === 'vm') {
      for (const [metric, lastKnownValue] of Object.entries({
        cpu: finiteMetric(resource.cpu?.current),
        memory: resource.memory ? finiteMetric(getMemoryPercent(resource)) : undefined,
        ...(kind === 'vm' ? { disk: resource.disk ? storedDiskPercent(resource) : undefined } : {}),
        netin: finiteMetric(resource.network?.rxBytes),
        netout: finiteMetric(resource.network?.txBytes),
        diskread: finiteMetric(resource.diskIO?.readRate),
        diskwrite: finiteMetric(resource.diskIO?.writeRate),
      })) {
        if (metrics[metric]) continue;
        if (metric === 'cpu' || metric === 'memory' || lastKnownValue !== undefined) {
          metrics[metric] = { lastKnownValue, message };
        }
      }
    } else {
      metrics.usage = { lastKnownValue: storedDiskPercent(resource), message };
    }
  }
  const retainedTrueNAS = getRetainedTrueNASReading(resource, nowMs);
  if (retainedTrueNAS) {
    const { kind, message } = retainedTrueNAS;
    if (kind === 'system') {
      for (const [metric, lastKnownValue] of Object.entries({
        cpu: finiteMetric(resource.cpu?.current),
        memory: resource.memory ? finiteMetric(getMemoryPercent(resource)) : undefined,
        disk: resource.disk ? storedDiskPercent(resource) : undefined,
        netin: finiteMetric(resource.network?.rxBytes),
        netout: finiteMetric(resource.network?.txBytes),
        diskread: finiteMetric(resource.diskIO?.readRate),
        diskwrite: finiteMetric(resource.diskIO?.writeRate),
        temperature: finiteMetric(resourceTemperature(resource)),
      })) {
        if (metric === 'cpu' || metric === 'memory' || lastKnownValue !== undefined) {
          metrics[metric] = { lastKnownValue, message };
        }
      }
    } else if (kind === 'storage') {
      metrics.usage = { lastKnownValue: storedDiskPercent(resource), message };
    } else if (kind === 'disk') {
      const diskTemp = finiteMetric(resourceTemperature(resource));
      if (diskTemp !== undefined) {
        metrics.smart_temp = { lastKnownValue: diskTemp, message };
      }
      const readRate = finiteMetric(resource.diskIO?.readRate);
      const writeRate = finiteMetric(resource.diskIO?.writeRate);
      if (readRate !== undefined) metrics.diskread = { lastKnownValue: readRate, message };
      if (writeRate !== undefined) metrics.diskwrite = { lastKnownValue: writeRate, message };
    } else if (kind === 'app' || kind === 'vm') {
      for (const [metric, lastKnownValue] of Object.entries({
        cpu: finiteMetric(resource.cpu?.current),
        memory: resource.memory ? finiteMetric(getMemoryPercent(resource)) : undefined,
        netin: finiteMetric(resource.network?.rxBytes),
        netout: finiteMetric(resource.network?.txBytes),
        diskread: finiteMetric(resource.diskIO?.readRate),
        diskwrite: finiteMetric(resource.diskIO?.writeRate),
      })) {
        if (metric === 'cpu' || metric === 'memory' || lastKnownValue !== undefined) {
          metrics[metric] = { lastKnownValue, message };
        }
      }
    }
  }
  const retainedStandaloneAgent = getRetainedStandaloneAgentReading(resource, parentHost, nowMs);
  if (retainedStandaloneAgent) {
    const { kind, message } = retainedStandaloneAgent;
    const entries: Record<string, number | undefined> = {
      cpu: finiteMetric(resource.cpu?.current),
      memory: resource.memory ? finiteMetric(getMemoryPercent(resource)) : undefined,
      disk: resource.disk ? storedDiskPercent(resource) : undefined,
      netin: finiteMetric(resource.network?.rxBytes),
      netout: finiteMetric(resource.network?.txBytes),
      diskread: finiteMetric(resource.diskIO?.readRate),
      diskwrite: finiteMetric(resource.diskIO?.writeRate),
      ...(kind === 'machine'
        ? {
            temperature: finiteMetric(resourceTemperature(resource)),
            gpu: getResourceGPUUtilizationPercent(resource),
            gpu_memory: getResourceGPUMemoryPercent(resource),
            gpu_temperature: getResourceGPUTemperatureCelsius(resource),
          }
        : {}),
    };
    for (const [metric, lastKnownValue] of Object.entries(entries)) {
      if (metrics[metric]) continue;
      if (metric === 'cpu' || metric === 'memory' || lastKnownValue !== undefined) {
        metrics[metric] = { lastKnownValue, message };
      }
    }
  }
  const retainedKubernetes = getRetainedKubernetesReading(resource, nowMs);
  if (retainedKubernetes) {
    const { isNode, message } = retainedKubernetes;
    const entries: Record<string, number | undefined> = {
      cpu: finiteMetric(resource.cpu?.current),
      memory: resource.memory ? finiteMetric(getMemoryPercent(resource)) : undefined,
      disk: resource.disk ? storedDiskPercent(resource) : undefined,
      netin: finiteMetric(resource.network?.rxBytes),
      netout: finiteMetric(resource.network?.txBytes),
      diskread: finiteMetric(resource.diskIO?.readRate),
      diskwrite: finiteMetric(resource.diskIO?.writeRate),
      ...(isNode
        ? {
            temperature: finiteMetric(resourceTemperature(resource)),
            gpu: getResourceGPUUtilizationPercent(resource),
            gpu_memory: getResourceGPUMemoryPercent(resource),
            gpu_temperature: getResourceGPUTemperatureCelsius(resource),
          }
        : {}),
    };
    for (const [metric, lastKnownValue] of Object.entries(entries)) {
      if (metrics[metric]) continue;
      if (metric === 'cpu' || metric === 'memory' || lastKnownValue !== undefined) {
        metrics[metric] = { lastKnownValue, message };
      }
    }
  }
  const retainedDockerContainer = getRetainedDockerContainerReading(resource, parentHost, nowMs);
  if (retainedDockerContainer) {
    const { message } = retainedDockerContainer;
    const entries: Record<string, number | undefined> = {
      cpu: finiteMetric(resource.cpu?.current),
      memory: resource.memory ? finiteMetric(getMemoryPercent(resource)) : undefined,
      netin: finiteMetric(resource.network?.rxBytes),
      netout: finiteMetric(resource.network?.txBytes),
      diskread: finiteMetric(resource.diskIO?.readRate),
      diskwrite: finiteMetric(resource.diskIO?.writeRate),
    };
    for (const [metric, lastKnownValue] of Object.entries(entries)) {
      if (metrics[metric]) continue;
      if (metric === 'cpu' || metric === 'memory' || lastKnownValue !== undefined) {
        metrics[metric] = { lastKnownValue, message };
      }
    }
  }
  const retainedProxmoxSecondary = getRetainedProxmoxSecondaryReading(resource, nowMs);
  if (retainedProxmoxSecondary) {
    const { kind, message } = retainedProxmoxSecondary;
    if (kind === 'storage') {
      metrics.usage = { lastKnownValue: storedDiskPercent(resource), message };
    } else {
      for (const [metric, lastKnownValue] of Object.entries({
        cpu: finiteMetric(resource.cpu?.current),
        memory: resource.memory ? finiteMetric(getMemoryPercent(resource)) : undefined,
        disk: resource.disk ? storedDiskPercent(resource) : undefined,
        netin: finiteMetric(resource.network?.rxBytes),
        netout: finiteMetric(resource.network?.txBytes),
        diskread: finiteMetric(resource.diskIO?.readRate),
        diskwrite: finiteMetric(resource.diskIO?.writeRate),
        temperature: finiteMetric(resourceTemperature(resource)),
      })) {
        if (metrics[metric]) continue;
        if (metric === 'cpu' || metric === 'memory' || lastKnownValue !== undefined) {
          metrics[metric] = { lastKnownValue, message };
        }
      }
    }
  }
  if (!isResourceTemperatureCurrent(resource)) {
    const temperature = resourceTemperature(resource);
    const retained = getPhysicalDiskTemperaturePresentation({
      temperature: temperature ?? 0,
      collection: resource.physicalDisk?.collection,
    });
    if (retained?.title) {
      metrics.smart_temp = {
        lastKnownValue: temperature,
        message: `${retained.title}.`,
      };
    }
  }
  return metrics;
};

export const getResourceMetricsHistoryCurrentMetrics = (
  resource: Resource,
  parentHost?: Resource,
): Record<string, number | undefined> => {
  if (getAgentFirstReportStatusIndicator(resource)) return {};
  const retainedVcenter = getRetainedVcenterReading(resource);
  const retainedTrueNAS = getRetainedTrueNASReading(resource);
  const retainedStandaloneAgent = getRetainedStandaloneAgentReading(resource, parentHost);
  const retainedKubernetes = getRetainedKubernetesReading(resource);
  const retainedDockerContainer = getRetainedDockerContainerReading(resource, parentHost);
  const retainedProxmoxSecondary = getRetainedProxmoxSecondaryReading(resource);
  const hideHost =
    retainedVcenter?.kind === 'host' ||
    retainedVcenter?.kind === 'vm' ||
    retainedTrueNAS?.kind === 'system' ||
    retainedTrueNAS?.kind === 'app' ||
    retainedTrueNAS?.kind === 'vm' ||
    Boolean(retainedStandaloneAgent) ||
    Boolean(retainedKubernetes) ||
    Boolean(retainedDockerContainer) ||
    retainedProxmoxSecondary?.kind === 'host';
  const hideStorage =
    retainedVcenter?.kind === 'storage' ||
    retainedTrueNAS?.kind === 'storage' ||
    retainedProxmoxSecondary?.kind === 'storage';
  const hideDisk = retainedTrueNAS?.kind === 'disk';
  const disk = guestDiskReading(resource);
  const diskPercent =
    !hideHost && resource.disk && (!disk || disk.state === 'current')
      ? storedDiskPercent(resource)
      : undefined;
  const temperature =
    !hideHost && !hideDisk && isResourceTemperatureCurrent(resource)
      ? finiteMetric(resourceTemperature(resource))
      : undefined;
  const memory = memoryReading(resource);
  return {
    cpu: hideHost ? undefined : finiteMetric(resource.cpu?.current),
    memory:
      !hideHost && resource.memory && (!memory || memory.state === 'current')
        ? finiteMetric(getMemoryPercent(resource))
        : undefined,
    disk: hideStorage || hideDisk ? undefined : diskPercent,
    usage: hideStorage ? undefined : diskPercent,
    netin: hideHost ? undefined : finiteMetric(resource.network?.rxBytes),
    netout: hideHost ? undefined : finiteMetric(resource.network?.txBytes),
    diskread: hideHost || hideDisk ? undefined : finiteMetric(resource.diskIO?.readRate),
    diskwrite: hideHost || hideDisk ? undefined : finiteMetric(resource.diskIO?.writeRate),
    temperature,
    smart_temp: temperature,
    gpu: hideHost ? undefined : getResourceGPUUtilizationPercent(resource),
    gpu_memory: hideHost ? undefined : getResourceGPUMemoryPercent(resource),
    gpu_temperature: hideHost ? undefined : getResourceGPUTemperatureCelsius(resource),
  };
};
