import type { Alert } from '@/types/api';
import type { Resource, ResourceType } from '@/types/resource';
import { getDiskPercent, getMemoryPercent } from '@/types/resource';
import { createUnifiedResourceAlertLookup } from '@/utils/alerts';
import { parseBackupTimestampMs } from '@/utils/backupTimestamp';
import { formatBytes } from '@/utils/format';
import { isCacheInclusiveMemorySource } from '@/utils/memoryObservation';
import { getServerNow } from '@/utils/relativeTimeClock';
import { LXC_DOCKER_HOST_PREFIX } from '@/utils/resourceBadgePresentation';
import type { AvailabilityTargetKind } from '@/api/availabilityTargets';
import { normalizeAvailabilityTargetKind } from '@/utils/availabilityTargetKinds';
import {
  resolveMapApp,
  resolveMapCategory,
  type MapApp,
  type MapCategoryId,
} from './infrastructureMapCatalogue';
import { resolveMapConnections, type MapConnections } from './infrastructureMapConnections';
import {
  HOST_LOCAL_INTERFACE,
  lanDockerNetworkNames,
  parseMapAddress,
  resolveMapNetworks,
  type MapAttachment,
  type MapSegment,
} from './infrastructureMapNetworks';

/**
 * The infrastructure map draws what Pulse already monitors, and nothing else:
 * every box is a resource in the unified registry and every nesting is a
 * parent the registry reports. There are no hand-placed devices and no links
 * inferred from names, so the map cannot drift from the estate it shows.
 */

export type MapHealth = 'ok' | 'attention' | 'critical' | 'off' | 'stale' | 'unknown';

export type MapTrafficTier = 'low' | 'medium' | 'high';

/** Minimum combined throughput (10 KB/s) before a tile or network counts as active. */
export const MAP_TRAFFIC_ACTIVE_BYTES = 10 * 1024;

/** Minimum combined disk I/O rate (256 KB/s) before a workload counts as disk-active. */
const MAP_DISK_ACTIVE_BYTES = 256 * 1024;

/** Maximum age (2 minutes) before a real-timestamped telemetry sample expires from live indicators. */
export const MAP_LIVE_SAMPLE_MAX_AGE_MS = 2 * 60 * 1000;

const REAL_EPOCH_MS_FLOOR = 1_000_000_000_000;

/** Full-duplex peak utilization threshold (%) at which a physical link is flagged as busy. */
export const MAP_LINK_SATURATED_PERCENT = 80;

export const computeMapLinkUtilizationPercent = (
  rxBytes: number | undefined,
  txBytes: number | undefined,
  speedMbps: number | undefined,
): number | undefined => {
  const safeRx =
    typeof rxBytes === 'number' && Number.isFinite(rxBytes) && rxBytes >= 0 ? rxBytes : 0;
  const safeTx =
    typeof txBytes === 'number' && Number.isFinite(txBytes) && txBytes >= 0 ? txBytes : 0;
  const peakBytes = Math.max(safeRx, safeTx);
  if (
    typeof speedMbps !== 'number' ||
    !Number.isFinite(speedMbps) ||
    !(speedMbps > 0) ||
    !(peakBytes > 0)
  ) {
    return undefined;
  }
  const pct = ((peakBytes * 8) / (speedMbps * 1_000_000)) * 100;
  if (!Number.isFinite(pct) || pct < 1) return undefined;
  return Math.min(100, Math.round(pct));
};

export const resolveMapTrafficTier = (
  bytesPerSec: number | undefined,
): MapTrafficTier | undefined => {
  if (typeof bytesPerSec !== 'number' || !Number.isFinite(bytesPerSec)) return undefined;
  if (bytesPerSec < MAP_TRAFFIC_ACTIVE_BYTES) return undefined;
  if (bytesPerSec < 1024 * 1024) return 'low';
  if (bytesPerSec < 25 * 1024 * 1024) return 'medium';
  return 'high';
};

export const resolveMapDiskTier = (bytesPerSec: number | undefined): MapTrafficTier | undefined => {
  if (typeof bytesPerSec !== 'number' || !Number.isFinite(bytesPerSec)) return undefined;
  if (bytesPerSec < MAP_DISK_ACTIVE_BYTES) return undefined;
  if (bytesPerSec < 2 * 1024 * 1024) return 'low';
  if (bytesPerSec < 20 * 1024 * 1024) return 'medium';
  return 'high';
};

export type MapPlatform =
  | 'proxmox'
  | 'vmware'
  | 'kubernetes'
  | 'docker'
  | 'unraid'
  | 'truenas'
  | 'backup'
  | 'mail'
  | 'machine'
  | 'storage'
  | 'checks';

export type MapWorkloadRuntime = 'vm' | 'lxc' | 'docker' | 'app' | 'pod';

export interface MapItem {
  id: string;
  name: string;
  typeLabel: string;
  runtimeKind?: MapWorkloadRuntime;
  health: MapHealth;
  status: string;
  /** Human-readable reasons explaining why this item needs attention or is critical. */
  attentionReasons?: string[];
  /** Concise uppercase badge summarizing the primary warning/critical reason. */
  attentionPill?: string;
  hasActiveAlert?: boolean;
  hasCollectionError?: boolean;
  /** Proxmox VM or LXC numeric identifier, when known. */
  vmid?: number;
  /** Docker Compose project name, when an app container belongs to a Compose stack. */
  composeProject?: string;
  cpu?: number;
  memory?: number;
  /** The memory figure may count cache the guest can reuse, so a high one is no sign of trouble. */
  memoryMayIncludeCache?: boolean;
  /** Live inbound network rate in bytes per second, when collected. */
  netRxBytes?: number;
  /** Live outbound network rate in bytes per second, when collected. */
  netTxBytes?: number;
  /** Live disk read rate in bytes per second, when collected. */
  diskReadBytes?: number;
  /** Live disk write rate in bytes per second, when collected. */
  diskWriteBytes?: number;
  /** Live uptime in whole seconds when the resource is running or online. */
  uptimeSeconds?: number;
  /** Count of pending package or image updates reported for the resource, when positive. */
  pendingUpdates?: number;
  /** Valid ISO timestamp of the latest completed backup, when reported. */
  lastBackupAt?: string;
  /** Availability probe latency in milliseconds, when the check is reachable. */
  latencyMs?: number;
  /** Fastest reported physical link speed in Mbps across non-host-local interfaces. */
  linkSpeedMbps?: number;
  /** Full-duplex peak link utilization percentage (1 to 100) when speed and live rate are known. */
  linkUtilizationPercent?: number;
  /** Number of non-host-local interfaces currently reporting link down. */
  linkDownCount?: number;
  /** True when a Proxmox guest has firewall enabled on any network interface. */
  firewallEnabled?: boolean;
  /** The resource an availability check is explicitly linked to, when set. */
  linkedResourceId?: string;
  /** Sorted unique user-defined Docker networks a container is attached to. */
  dockerNetworks?: string[];
  /** Sorted unique lowercase Kubernetes Ingress hostnames routing to a pod via a matching Service. */
  ingressHosts?: string[];
  /** Sorted unique hardware accelerators attached to this workload (e.g. `GPU`, `iGPU`, `TPU`). */
  accelerators?: string[];
  /** Concise factual summary of an availability check probe (e.g. `HTTPS 200`, `TCP :443`). */
  probeSummary?: string;
  /** Concise TLS certificate warning for an availability check, when unhealthy or expiring. */
  certWarning?: string;
  /** True when the item itself is directly attached to a Proxmox bridge or vSphere port group. */
  onBridge?: boolean;
  /** Parent guest resource ID when a Docker container runs inside a coalesced VM/LXC guest. */
  parentGuestId?: string;
  /** The address the item answers on, when Pulse knows one. */
  address?: string;
  /** Published ports, for a container. */
  detail?: string;
  /** The networks the item is on, as ids into the model's segments. */
  segmentIds?: string[];
  /** The well-known app this guest or container is, when the map knows it. */
  app?: MapApp;
  /** The group a guest or container is drawn in on the service diagram. */
  category?: MapCategoryId;
  /**
   * What an availability check is on, as its owner typed it. The map reads
   * the kind and never works one out: a router, switch or access point is
   * drawn as that device, and every other kind as a check.
   */
  checkKind?: AvailabilityTargetKind;
  /**
   * The filesystems a guest mounts from outside itself, by size only: a
   * share or a directory of its host, never a disk of its own.
   */
  mounts?: MapMount[];
  /** True when an uncatalogued container's pre-anonymization name matched its enclosing guest. */
  matchesGuestName?: boolean;
}

/** A filesystem as the guest that mounts it reports it, in bytes. */
export interface MapMount {
  total: number;
  used: number;
}

interface MapSection {
  key: string;
  label: string;
  items: MapItem[];
}

export interface MapPool {
  id: string;
  name: string;
  health: MapHealth;
  usedPercent?: number;
  sizeLabel?: string;
  /** ZFS or storage vdev layout for display (e.g. `mirror`, `raidz2`). */
  vdevLayout?: string;
  /** Storage driver or backend type (e.g. `zfspool`, `nfs`, `pbs`). */
  storageType?: string;
  /** Uppercase degraded or faulted ZFS/array state, omitted when healthy. */
  zfsState?: string;
  /** True when the pool or array is actively resilvering, rebuilding, reconstructing, or recovering. */
  rebuildInProgress?: boolean;
  /** Sum of positive ZFS read, write, and checksum error counts when greater than zero. */
  zfsErrorCount?: number;
  /** A place backups are written to, as opposed to one guests run from. */
  backup?: boolean;
  totalBytes?: number;
  usedBytes?: number;
  /** The hosts storage shared across a cluster is set up on, as host ids. */
  hostIds?: string[];
  /** The guests the platform reports with a disk on this pool. */
  consumerIds?: string[];
  /** Human-readable reasons why this pool needs attention (alerts, degraded state). */
  attentionReasons?: string[];
  hasCollectionError?: boolean;
}

interface MapNetworkLink {
  segmentIds: string[];
  speedMbps?: number;
  down: boolean;
}

export interface MapHost {
  id: string;
  /** False for the holders the map composes itself (shared storage, checks). */
  isResource: boolean;
  name: string;
  platform: MapPlatform;
  typeLabel: string;
  /** Short OS or appliance identity tag for host headers (e.g. `Unraid`, `macOS`, `Ubuntu`). */
  platformBadge?: string;
  health: MapHealth;
  status: string;
  /** Last valid report from an offline host, using the server clock. */
  lastSeenMs?: number;
  /** Active alerts can share a message. Their distinct reasons come first
   * in attentionReasons, before host and storage observations. */
  alertSummary?: { count: number; reasonCount: number };
  /** Human-readable reasons explaining why this host needs attention or is critical. */
  attentionReasons?: string[];
  /** Concise uppercase pill summarizing the primary warning/critical reason in the host header. */
  attentionPill?: string;
  /** Logical CPU cores reported for the host, when positive. */
  cpuCores?: number;
  /** Total physical memory in bytes reported for the host, when positive. */
  memoryTotalBytes?: number;
  /** Short truthful platform or OS version label (e.g. `PVE 8.3`, `Docker 27.3`, `Debian 12`). */
  versionLabel?: string;
  /** Host primary temperature in degrees Celsius, rounded to the nearest integer. */
  temperatureC?: number;
  /** Compact host GPU summary (e.g. `RTX 4090`, `2× GPU`), stripped to generic label under Hide names. */
  gpuSummary?: string;
  /** Peak GPU utilization percentage (0 to 100) across host GPUs, when reported. */
  gpuUtilPercent?: number;
  /** Peak GPU temperature in degrees Celsius across host GPUs, rounded to integer. */
  gpuTempC?: number;
  /** Compact physical disk inventory summary (e.g. `2× NVMe · 4× HDD`). */
  diskSummary?: string;
  /** Highest reported physical disk temperature in degrees Celsius, rounded to integer. */
  diskMaxTempC?: number;
  /** Count of child physical disks reporting unhealthy, degraded, or failing health. */
  unhealthyDiskCount?: number;
  /** Live uptime in whole seconds when the host is online. */
  uptimeSeconds?: number;
  /** Count of pending package or image updates reported for the host, when positive. */
  pendingUpdates?: number;
  cpu?: number;
  memory?: number;
  /** Live inbound network rate in bytes per second, when collected. */
  netRxBytes?: number;
  /** Live outbound network rate in bytes per second, when collected. */
  netTxBytes?: number;
  /** Live disk read rate in bytes per second, when collected. */
  diskReadBytes?: number;
  /** Live disk write rate in bytes per second, when collected. */
  diskWriteBytes?: number;
  /** Fastest reported physical link speed in Mbps across non-host-local interfaces. */
  linkSpeedMbps?: number;
  /** Full-duplex peak link utilization percentage (1 to 100) when speed and live rate are known. */
  linkUtilizationPercent?: number;
  /** Number of non-host-local interfaces currently reporting link down. */
  linkDownCount?: number;
  sections: MapSection[];
  pools: MapPool[];
  /** True when the host itself is directly attached to a Proxmox bridge or vSphere port group. */
  onBridge?: boolean;
  /** The address the host itself answers on. */
  address?: string;
  /** Networks the host has an address on. */
  ownSegmentIds: string[];
  /** Keep each interface distinct until the diagram folds related segments. */
  networkLinks?: MapNetworkLink[];
  hasActiveAlert?: boolean;
  hasCollectionError?: boolean;
  /**
   * The Proxmox guest this Docker host is, as a resource id. Set only when
   * Pulse found the host by probing that guest, so the host's own id names
   * the guest's connection and VMID. A matching name is never enough.
   */
  insideGuestId?: string;
}

interface MapGroup {
  id: string;
  name: string;
  typeLabel: string;
  platform: MapPlatform;
  hosts: MapHost[];
  pools: MapPool[];
}

export type MapBlock = { kind: 'group'; group: MapGroup } | { kind: 'host'; host: MapHost };

interface MapTotal {
  key: string;
  label: string;
  singular: string;
  count: number;
}

export const formatMapTotalLabel = (total: MapTotal): string =>
  total.count === 1 ? total.singular : total.label;

export interface InfrastructureMapModel {
  /** Topology keeps stable ids. Display notes on an anonymized map must omit them. */
  namesHidden?: true;
  blocks: MapBlock[];
  /** Every network the estate's addresses fall into, largest first. */
  segments: MapSegment[];
  /** The connections between things that a collected value states. */
  connections: MapConnections;
  totals: MapTotal[];
  attentionCount: number;
  isEmpty: boolean;
  /** Newest real Unix ms `lastSeen` timestamp across resources, when present. */
  latestSampleAtMs?: number;
  /** True when live telemetry samples have expired beyond MAP_LIVE_SAMPLE_MAX_AGE_MS. */
  liveSamplesExpired?: boolean;
}

const PLATFORM_ORDER: readonly MapPlatform[] = [
  'proxmox',
  'vmware',
  'kubernetes',
  'docker',
  'unraid',
  'truenas',
  'backup',
  'mail',
  'machine',
  'storage',
  'checks',
];

const HOST_TYPE_LABEL: Record<MapPlatform, string> = {
  proxmox: 'Proxmox node',
  vmware: 'vSphere host',
  kubernetes: 'Kubernetes cluster',
  docker: 'Docker host',
  unraid: 'Unraid server',
  truenas: 'TrueNAS system',
  backup: 'Backup server',
  mail: 'Mail gateway',
  machine: 'Machine',
  storage: 'Storage',
  checks: 'Checks',
};

/**
 * What a machine is called with its name hidden: this word and a number.
 * Shorter than the type label, because a tile cuts a name that does not fit
 * it and the number is all that tells two machines apart. The tile's logo
 * and its card still say what the machine is.
 */
const HOST_STAND_IN: Record<MapPlatform, string> = {
  proxmox: 'Proxmox',
  vmware: 'vSphere',
  kubernetes: 'Cluster',
  docker: 'Docker',
  unraid: 'Unraid',
  truenas: 'TrueNAS',
  backup: 'Backup',
  mail: 'Mail',
  machine: 'Machine',
  storage: 'Storage',
  checks: 'Checks',
};

const SYSTEM_CONTAINER_LABEL = 'System container';

/** The same for a guest or container: its type, or a shorter word for it. */
const itemStandIn = (typeLabel: string): string =>
  typeLabel === SYSTEM_CONTAINER_LABEL ? 'Container' : typeLabel;

/** And for a check, which stays what it is on with its name hidden. */
const CHECK_STAND_IN: Partial<Record<AvailabilityTargetKind, string>> = {
  router: 'Router',
  switch: 'Switch',
  access_point: 'AP',
};

const GROUP_TYPE_LABEL: Partial<Record<MapPlatform, string>> = {
  proxmox: 'Proxmox cluster',
  vmware: 'vSphere cluster',
  docker: 'Swarm',
  machine: 'XCP-ng pool',
};

const SYSTEM_CONTAINER_TYPES = new Set<ResourceType>(['system-container', 'oci-container', 'jail']);
const POOL_TYPES = new Set<ResourceType>(['storage', 'datastore', 'pool', 'ceph']);

const SHARED_STORAGE_HOST_ID = 'map:shared-storage';
const CHECKS_HOST_ID = 'map:checks';

const collator = new Intl.Collator(undefined, { numeric: true, sensitivity: 'base' });
const byName = <T extends { name: string }>(a: T, b: T) => collator.compare(a.name, b.name);

const clean = (value: unknown): string => (typeof value === 'string' ? value.trim() : '');

const finitePercent = (value: number | undefined): number | undefined =>
  typeof value === 'number' && Number.isFinite(value)
    ? Math.min(100, Math.max(0, value))
    : undefined;

const finiteNonNegative = (value: number | undefined): number | undefined =>
  typeof value === 'number' && Number.isFinite(value) && value >= 0 ? value : undefined;

const positiveInt = (value: number | undefined): number | undefined =>
  typeof value === 'number' && Number.isFinite(value) && Number.isInteger(value) && value > 0
    ? value
    : undefined;

const positiveFinite = (value: number | undefined): number | undefined =>
  typeof value === 'number' && Number.isFinite(value) && value > 0 ? value : undefined;

const isUnreachableOrOffline = (resource: Resource, health: MapHealth): boolean =>
  health === 'off' ||
  resource.status === 'stopped' ||
  resource.status === 'offline' ||
  (resource.health?.reasons ?? []).some(
    (reason) => reason.code === 'unreachable' || reason.code === 'offline',
  );

const uptimeSecondsOf = (resource: Resource, health: MapHealth): number | undefined => {
  if (isUnreachableOrOffline(resource, health)) {
    return undefined;
  }
  const raw =
    positiveFinite(resource.proxmox?.uptime) ??
    positiveFinite(resource.agent?.uptimeSeconds) ??
    positiveFinite(resource.docker?.uptimeSeconds) ??
    positiveFinite(resource.pbs?.uptimeSeconds) ??
    positiveFinite(resource.truenas?.uptimeSeconds) ??
    positiveFinite(resource.pmg?.uptimeSeconds) ??
    positiveFinite(resource.kubernetes?.uptimeSeconds) ??
    positiveFinite(resource.uptime);
  if (raw === undefined) return undefined;
  const rounded = Math.round(raw);
  return rounded > 0 ? rounded : undefined;
};

const pendingUpdatesOf = (resource: Resource): number | undefined => {
  const agentPending =
    resource.agent?.packageUpdates?.supported !== false
      ? positiveInt(resource.agent?.packageUpdates?.pendingCount)
      : undefined;
  return (
    positiveInt(resource.proxmox?.pendingUpdates) ??
    agentPending ??
    positiveInt(resource.docker?.updatesAvailableCount) ??
    (resource.docker?.updateStatus?.updateAvailable === true ? 1 : undefined)
  );
};

const lastBackupAtOf = (resource: Resource): string | undefined => {
  const value = clean(resource.proxmox?.lastBackup);
  if (!value) return undefined;
  const parsed = parseBackupTimestampMs(value);
  return parsed !== undefined && parsed > 0 ? value : undefined;
};

const compactGpuName = (raw: string): string => {
  const trimmed = raw
    .replace(
      /^(?:NVIDIA\s+GeForce|NVIDIA\s+Tesla|NVIDIA\s+Quadro|NVIDIA|AMD\s+Radeon|AMD|Intel\s+Arc|Intel)\s+/i,
      '',
    )
    .trim();
  return trimmed || raw.trim() || 'GPU';
};

const hostGpuTelemetryOf = (
  resource: Resource,
  reachable: boolean,
): { gpuSummary?: string; gpuUtilPercent?: number; gpuTempC?: number } => {
  const gpus = resource.agent?.sensors?.gpu;
  if (!gpus?.length) return {};
  const gpuSummary =
    gpus.length === 1 ? compactGpuName(clean(gpus[0].name)) : `${gpus.length}× GPU`;
  if (!reachable) return { gpuSummary };
  let maxUtil: number | undefined;
  let maxTemp: number | undefined;
  for (const gpu of gpus) {
    const util = finitePercent(gpu.utilizationPercent);
    if (util !== undefined && (maxUtil === undefined || util > maxUtil)) {
      maxUtil = Math.round(util);
    }
    if (
      typeof gpu.temperatureCelsius === 'number' &&
      Number.isFinite(gpu.temperatureCelsius) &&
      gpu.temperatureCelsius > 0
    ) {
      const temp = Math.round(gpu.temperatureCelsius);
      if (maxTemp === undefined || temp > maxTemp) maxTemp = temp;
    }
  }
  return {
    gpuSummary,
    ...(maxUtil !== undefined ? { gpuUtilPercent: maxUtil } : {}),
    ...(maxTemp !== undefined ? { gpuTempC: maxTemp } : {}),
  };
};

const acceleratorsOf = (resource: Resource): string[] | undefined => {
  const set = new Set<string>();
  const add = (label: string) => {
    const trimmed = clean(label);
    if (trimmed) set.add(trimmed);
  };
  for (const label of resource.docker?.accelerators ?? []) add(label);
  for (const label of resource.proxmox?.accelerators ?? []) add(label);
  // Also recognize device bind mounts reported by older Docker agents immediately.
  for (const mount of resource.docker?.mounts ?? []) {
    for (const rawPath of [mount.source, mount.destination]) {
      const path = clean(rawPath).toLowerCase();
      if (!path) continue;
      if (path.startsWith('/dev/nvidia')) add('GPU');
      else if (path.startsWith('/dev/kfd')) add('AMD GPU');
      else if (path === '/dev/dri' || path.startsWith('/dev/dri/')) add('iGPU');
      else if (path.startsWith('/dev/apex')) add('TPU');
      else if (path.startsWith('/dev/hailo')) add('NPU');
    }
  }
  if (set.size === 0) return undefined;
  return [...set].sort(collator.compare);
};

const HEALTHY_POOL_STATES = new Set([
  'ONLINE',
  'STARTED',
  'OPTIMAL',
  'HEALTHY',
  'ACTIVE',
  'NORMAL',
  'OK',
]);

const REBUILD_SYNC_ACTION = /^(resilver|rebuild|reconstruct|recover)/i;

const poolZfsStateOf = (resource: Resource): string | undefined => {
  const raw = clean(resource.storage?.zfsPoolState) || clean(resource.storage?.arrayState);
  if (!raw) return undefined;
  const normalized = raw.toUpperCase();
  return HEALTHY_POOL_STATES.has(normalized) ? undefined : normalized;
};

const poolRebuildInProgressOf = (resource: Resource): boolean =>
  resource.storage?.rebuildInProgress === true ||
  REBUILD_SYNC_ACTION.test(clean(resource.storage?.syncAction));

const zfsErrorCountOf = (resource: Resource): number | undefined => {
  const storage = resource.storage;
  if (!storage) return undefined;
  let total = 0;
  for (const count of [storage.zfsReadErrors, storage.zfsWriteErrors, storage.zfsChecksumErrors]) {
    const valid = positiveFinite(count);
    if (valid !== undefined) total += Math.round(valid);
  }
  return total > 0 ? total : undefined;
};

const validTemperature = (value: unknown, min: number, max: number): number | undefined =>
  typeof value === 'number' && Number.isFinite(value) && value >= min && value <= max
    ? value
    : undefined;

const hostTemperatureOf = (resource: Resource): number | undefined => {
  const direct =
    validTemperature(resource.proxmox?.temperature, 1, 150) ??
    validTemperature(resource.docker?.temperature, 1, 150) ??
    validTemperature(resource.temperature, 1, 150);
  if (direct !== undefined) return Math.round(direct);

  const sensorTemps = resource.agent?.sensors?.temperatureCelsius;
  if (!sensorTemps) return undefined;
  let maxTemp: number | undefined;
  for (const reading of Object.values(sensorTemps)) {
    const valid = validTemperature(reading, 1, 150);
    if (valid !== undefined && (maxTemp === undefined || valid > maxTemp)) {
      maxTemp = valid;
    }
  }
  return maxTemp !== undefined ? Math.round(maxTemp) : undefined;
};

type DiskBucket = 'NVMe' | 'SSD' | 'HDD' | 'Disk';

const DISK_BUCKET_ORDER: readonly DiskBucket[] = ['NVMe', 'SSD', 'HDD', 'Disk'];

const UNHEALTHY_DISK_HEALTH =
  /^(FAIL|FAILED|CRITICAL|DEGRADED|PREFAIL|WARN|WARNING|UNHEALTHY|ERROR)/;

const diskBucketOf = (diskType: string | undefined): DiskBucket => {
  switch (clean(diskType).toLowerCase()) {
    case 'nvme':
      return 'NVMe';
    case 'ssd':
      return 'SSD';
    case 'hdd':
      return 'HDD';
    default:
      return 'Disk';
  }
};

const summarizeHostDisks = (
  disks: readonly Resource[],
): { diskSummary?: string; diskMaxTempC?: number; unhealthyDiskCount?: number } => {
  if (disks.length === 0) return {};
  const counts: Record<DiskBucket, number> = { NVMe: 0, SSD: 0, HDD: 0, Disk: 0 };
  let maxTemp: number | undefined;
  let unhealthyCount = 0;

  for (const disk of disks) {
    counts[diskBucketOf(disk.physicalDisk?.diskType)] += 1;
    const temp = validTemperature(disk.physicalDisk?.temperature, 1, 120);
    if (temp !== undefined && (maxTemp === undefined || temp > maxTemp)) {
      maxTemp = temp;
    }
    const diskHealth = clean(disk.physicalDisk?.health).toUpperCase();
    if (isProblem(resolveMapHealth(disk)) || UNHEALTHY_DISK_HEALTH.test(diskHealth)) {
      unhealthyCount += 1;
    }
  }

  const diskSummary =
    counts.NVMe === 0 && counts.SSD === 0 && counts.HDD === 0
      ? `${counts.Disk} ${counts.Disk === 1 ? 'disk' : 'disks'}`
      : DISK_BUCKET_ORDER.filter((bucket) => counts[bucket] > 0)
          .map((bucket) => `${counts[bucket]}× ${bucket}`)
          .join(' · ');

  return {
    diskSummary,
    ...(maxTemp !== undefined ? { diskMaxTempC: Math.round(maxTemp) } : {}),
    ...(unhealthyCount > 0 ? { unhealthyDiskCount: unhealthyCount } : {}),
  };
};

const extractMajorMinor = (raw: string | undefined): string | undefined => {
  const value = clean(raw);
  if (!value) return undefined;
  const match = value.match(/(\d+\.\d+)/) ?? value.match(/(\d+)/);
  return match?.[1];
};

const hostCpuCoresOf = (resource: Resource): number | undefined =>
  positiveInt(resource.proxmox?.cpus) ??
  positiveInt(resource.proxmox?.cpuInfo?.cores) ??
  positiveInt(resource.agent?.cpuCount) ??
  positiveInt(resource.docker?.cpus) ??
  positiveInt(resource.vmware?.cpuCount);

const hostMemoryTotalBytesOf = (resource: Resource): number | undefined =>
  positiveFinite(resource.memory?.total) ??
  positiveFinite(resource.proxmox?.memory?.total) ??
  positiveFinite(resource.agent?.memory?.total) ??
  positiveFinite(resource.docker?.memory?.total);

const HOST_OS_BADGE_PATTERNS: ReadonlyArray<{ pattern: RegExp; label: string }> = [
  { pattern: /\bunraid\b/i, label: 'Unraid' },
  { pattern: /\btruenas\b/i, label: 'TrueNAS' },
  { pattern: /\bsynology\b|\bdsm\b/i, label: 'Synology' },
  { pattern: /\bqnap\b|\bqts\b|\bquts\b/i, label: 'QNAP' },
  { pattern: /\bmac\s*os\b|\bmacos\b|\bdarwin\b/i, label: 'macOS' },
  { pattern: /\bubuntu\b/i, label: 'Ubuntu' },
  { pattern: /\bdebian\b/i, label: 'Debian' },
  { pattern: /\bfedora\b/i, label: 'Fedora' },
  { pattern: /\brocky\b/i, label: 'Rocky' },
  { pattern: /\balmalinux\b|\balma\b/i, label: 'AlmaLinux' },
  { pattern: /\barch\b/i, label: 'Arch' },
  { pattern: /\balpine\b/i, label: 'Alpine' },
  { pattern: /\bnixos\b/i, label: 'NixOS' },
  { pattern: /\bfreebsd\b/i, label: 'FreeBSD' },
  { pattern: /\bwindows\b/i, label: 'Windows' },
  { pattern: /\blinux\b/i, label: 'Linux' },
];

const isUnraidResource = (resource: Resource): boolean => {
  const profile = clean(resource.agent?.hostProfile).toLowerCase();
  if (profile === 'unraid') return true;
  if (resource.agent?.unraid) return true;
  return /\bunraid\b/i.test(clean(resource.agent?.osName));
};

const hostPlatformBadgeOf = (resource: Resource, platform: MapPlatform): string | undefined => {
  if (platform === 'unraid') return 'Unraid';
  if (platform === 'truenas') return 'TrueNAS';
  if (platform === 'docker' && clean(resource.docker?.runtime).toLowerCase() === 'podman') {
    return 'Podman';
  }
  if (platform !== 'machine') return undefined;
  const candidates = [
    clean(resource.agent?.hostProfile),
    clean(resource.agent?.osName),
    clean(resource.agent?.platform),
  ];
  for (const candidate of candidates) {
    if (!candidate) continue;
    for (const entry of HOST_OS_BADGE_PATTERNS) {
      if (entry.pattern.test(candidate)) return entry.label;
    }
  }
  return undefined;
};

const hostOsVersionLabelOf = (resource: Resource): string | undefined => {
  if (isUnraidResource(resource)) {
    const ver = extractMajorMinor(resource.agent?.osVersion);
    return ver ? `Unraid ${ver}` : 'Unraid';
  }
  const rawOsName = clean(resource.agent?.osName)
    .replace(/\([^)]*\)/g, '')
    .replace(/\bGNU\/Linux\b/gi, '')
    .replace(/\s+/g, ' ')
    .trim();
  const osOrPlatform = rawOsName || clean(resource.agent?.platform);
  if (!osOrPlatform) return undefined;
  if (/^darwin$/i.test(osOrPlatform)) return 'macOS';
  if (/^(macos|mac\s*os)$/i.test(osOrPlatform)) {
    const ver = extractMajorMinor(resource.agent?.osVersion);
    return ver ? `macOS ${ver}` : 'macOS';
  }
  const osMajor = clean(resource.agent?.osVersion).match(/(\d+)/)?.[1];
  const hasMajor =
    osMajor !== undefined && new RegExp(`(^|\\D)${osMajor}(\\D|$)`).test(osOrPlatform);
  const combined = osMajor && !hasMajor ? `${osOrPlatform} ${osMajor}` : osOrPlatform;
  return combined.length > 18 ? combined.slice(0, 18).trimEnd() : combined;
};

const hostVersionLabelOf = (resource: Resource): string | undefined => {
  const pve = extractMajorMinor(resource.proxmox?.pveVersion);
  if (pve) return `PVE ${pve}`;

  const pbs = extractMajorMinor(resource.pbs?.version);
  if (pbs) return `PBS ${pbs}`;

  const pmg = extractMajorMinor(resource.pmg?.version);
  if (pmg) return `PMG ${pmg}`;

  const truenas = extractMajorMinor(resource.truenas?.version);
  if (truenas) return `TrueNAS ${truenas}`;

  const k8s = extractMajorMinor(resource.kubernetes?.version);
  if (k8s) return `K8s ${k8s}`;

  // For managed machines (e.g. Unraid, macOS, Ubuntu) that also run Docker,
  // keep the host OS/appliance identity instead of letting Docker overwrite it.
  if (resource.type === 'agent') {
    const osLabel = hostOsVersionLabelOf(resource);
    if (osLabel) return osLabel;
  }

  const docker = extractMajorMinor(resource.docker?.dockerVersion);
  if (docker) return `Docker ${docker}`;

  const runtimeVer = extractMajorMinor(resource.docker?.runtimeVersion);
  if (runtimeVer) {
    const runtime = clean(resource.docker?.runtime).toLowerCase();
    const prefix = runtime === 'podman' ? 'Podman' : 'Docker';
    return `${prefix} ${runtimeVer}`;
  }

  return hostOsVersionLabelOf(resource);
};

const isRealEpochMs = (value: number | undefined): value is number =>
  typeof value === 'number' && Number.isFinite(value) && value >= REAL_EPOCH_MS_FLOOR;

/** Single canonical sample expiry comparison used by both model gating and UI timers. */
export const isSampleTimestampExpired = (lastSeenMs: number | undefined, nowMs: number): boolean =>
  isRealEpochMs(lastSeenMs) && nowMs - lastSeenMs >= MAP_LIVE_SAMPLE_MAX_AGE_MS;

const isLiveTelemetryFresh = (
  resource: Resource,
  health: MapHealth,
  nowMs: number,
  rateObservedAtMs?: number,
): boolean => {
  if (
    isUnreachableOrOffline(resource, health) ||
    health === 'stale' ||
    health === 'unknown' ||
    resource.status === 'paused'
  ) {
    return false;
  }
  const sampleAtMs = isRealEpochMs(rateObservedAtMs) ? rateObservedAtMs : resource.lastSeen;
  if (isSampleTimestampExpired(sampleAtMs, nowMs)) {
    return false;
  }
  return true;
};

const networkRatesOf = (
  resource: Resource,
  health: MapHealth,
  nowMs: number,
): { netRxBytes?: number; netTxBytes?: number } => {
  if (!resource.network) return {};
  const rxObservedAt = resource.network.rxObservedAt ?? resource.network.observedAt;
  const txObservedAt = resource.network.txObservedAt ?? resource.network.observedAt;
  const netRxBytes = isLiveTelemetryFresh(resource, health, nowMs, rxObservedAt)
    ? finiteNonNegative(resource.network.rxBytes)
    : undefined;
  const netTxBytes = isLiveTelemetryFresh(resource, health, nowMs, txObservedAt)
    ? finiteNonNegative(resource.network.txBytes)
    : undefined;
  return {
    ...(netRxBytes !== undefined ? { netRxBytes } : {}),
    ...(netTxBytes !== undefined ? { netTxBytes } : {}),
  };
};

const diskRatesOf = (
  resource: Resource,
  health: MapHealth,
  nowMs: number,
): { diskReadBytes?: number; diskWriteBytes?: number } => {
  if (!resource.diskIO) return {};
  const readObservedAt = resource.diskIO.readObservedAt ?? resource.diskIO.observedAt;
  const writeObservedAt = resource.diskIO.writeObservedAt ?? resource.diskIO.observedAt;
  const diskReadBytes = isLiveTelemetryFresh(resource, health, nowMs, readObservedAt)
    ? finiteNonNegative(resource.diskIO.readRate)
    : undefined;
  const diskWriteBytes = isLiveTelemetryFresh(resource, health, nowMs, writeObservedAt)
    ? finiteNonNegative(resource.diskIO.writeRate)
    : undefined;
  return {
    ...(diskReadBytes !== undefined ? { diskReadBytes } : {}),
    ...(diskWriteBytes !== undefined ? { diskWriteBytes } : {}),
  };
};

const latencyOf = (resource: Resource): number | undefined => {
  if (resource.type !== 'network-endpoint') return undefined;
  if (resource.availability?.available === false) return undefined;
  return finiteNonNegative(resource.availability?.latencyMillis);
};

const interfaceTelemetryOf = (
  resource: Resource,
  health: MapHealth,
  placements?: ReadonlyMap<string, string>,
): Pick<MapHost, 'linkSpeedMbps' | 'linkDownCount' | 'networkLinks'> => {
  const lists = [
    resource.agent?.networkInterfaces,
    resource.docker?.networkInterfaces,
    resource.proxmox?.networkInterfaces,
  ];
  let maxSpeed = 0;
  const links = new Map<string, MapNetworkLink>();
  const downNames = new Set<string>();
  let unnamedDown = 0;
  const countLinkDown =
    !isUnreachableOrOffline(resource, health) &&
    (health === 'ok' ||
      health === 'attention' ||
      health === 'critical' ||
      resource.status === 'online' ||
      resource.status === 'running');
  for (const list of lists) {
    for (const nic of list ?? []) {
      const name = clean(nic.name);
      if (HOST_LOCAL_INTERFACE.test(name)) continue;
      if (
        typeof nic.speedMbps === 'number' &&
        Number.isFinite(nic.speedMbps) &&
        nic.speedMbps > maxSpeed
      ) {
        maxSpeed = nic.speedMbps;
      }
      // An unaddressed port is a host observation. It says nothing about
      // the other interfaces, even on a host with only one known subnet.
      if (placements && nic.addresses?.length) {
        const segmentIds = nic.addresses.flatMap((raw) => {
          const address = parseMapAddress(raw);
          const id = address && placements.get(address.ip);
          return id ? [id] : [];
        });
        if (segmentIds.length) {
          const key = name.toLowerCase() || JSON.stringify(nic.addresses);
          const link: MapNetworkLink = links.get(key) ?? { segmentIds: [], down: false };
          link.segmentIds = [...new Set([...link.segmentIds, ...segmentIds])];
          link.down ||= countLinkDown && nic.linkUp === false;
          if (
            nic.speedMbps &&
            Number.isFinite(nic.speedMbps) &&
            nic.speedMbps > (link.speedMbps ?? 0)
          ) {
            link.speedMbps = nic.speedMbps;
          }
          links.set(key, link);
        }
      }
      if (countLinkDown && nic.linkUp === false) {
        if (name) downNames.add(name.toLowerCase());
        else unnamedDown += 1;
      }
    }
  }
  const linkDownCount = downNames.size + unnamedDown;
  return {
    ...(links.size ? { networkLinks: [...links.values()] } : {}),
    ...(maxSpeed > 0 ? { linkSpeedMbps: maxSpeed } : {}),
    ...(linkDownCount > 0 ? { linkDownCount } : {}),
  };
};

const proxmoxFirewallEnabled = (resource: Resource): boolean =>
  resource.platformType === 'proxmox-pve' &&
  (resource.proxmox?.networkInterfaces ?? []).some((nic) => nic.firewall === true);

const DEFAULT_DOCKER_NETWORKS = new Set([
  'bridge',
  'host',
  'none',
  'ingress',
  'docker_gwbridge',
  'podman',
]);

const dockerNetworksOf = (resource: Resource): string[] | undefined => {
  if (resource.type !== 'app-container') return undefined;
  const names = new Set<string>();
  for (const network of resource.docker?.networks ?? []) {
    const name = clean(network.name);
    if (!name || DEFAULT_DOCKER_NETWORKS.has(name.toLowerCase())) continue;
    names.add(name);
  }
  if (names.size === 0) return undefined;
  return [...names].sort(collator.compare);
};

const probeSummaryOf = (resource: Resource): string | undefined => {
  if (resource.type !== 'network-endpoint') return undefined;
  const avail = resource.availability;
  if (!avail) return undefined;
  const protocol = clean(avail.protocol).toLowerCase();
  const statusCode =
    typeof avail.applicationStatusCode === 'number' &&
    Number.isFinite(avail.applicationStatusCode) &&
    avail.applicationStatusCode > 0
      ? Math.round(avail.applicationStatusCode)
      : undefined;
  const port =
    typeof avail.port === 'number' && Number.isFinite(avail.port) && avail.port > 0
      ? Math.round(avail.port)
      : undefined;
  if (!protocol) {
    return statusCode !== undefined ? `HTTP ${statusCode}` : undefined;
  }
  if (protocol === 'http' || protocol === 'https') {
    const label = protocol.toUpperCase();
    return statusCode !== undefined ? `${label} ${statusCode}` : label;
  }
  if (protocol === 'tcp' || protocol === 'udp') {
    const label = protocol.toUpperCase();
    return port !== undefined ? `${label} :${port}` : label;
  }
  if (protocol === 'push') return 'Push';
  return protocol.toUpperCase();
};

const certWarningOf = (resource: Resource, nowMs: number): string | undefined => {
  if (resource.type !== 'network-endpoint') return undefined;
  const cert = resource.availability?.certificate;
  if (!cert) return undefined;
  const trust = clean(cert.trustStatus).toLowerCase();
  if (trust === 'expired') return 'Cert expired';
  if (trust === 'untrusted') return 'Cert untrusted';
  if (
    trust === 'invalid' ||
    trust === 'not-yet-valid' ||
    (trust !== 'self-signed' && cert.chainValid === false) ||
    cert.hostnameValid === false
  ) {
    return 'Cert invalid';
  }
  if (trust === 'expiring_soon') return 'Cert expiring soon';
  if (resource.availability?.certificateMonitoring && cert.notAfter) {
    const expiryMs = Date.parse(cert.notAfter);
    const warnDays = resource.availability.certificateExpiryWarningDays ?? 30;
    if (Number.isFinite(expiryMs) && warnDays > 0) {
      const remainingMs = expiryMs - nowMs;
      if (remainingMs <= 0) return 'Cert expired';
      if (remainingMs <= warnDays * 86_400_000) return 'Cert expiring soon';
    }
  }
  return undefined;
};

const asRecord = (value: unknown): Record<string, unknown> | undefined =>
  value && typeof value === 'object' ? (value as Record<string, unknown>) : undefined;

const COLLECTION_ERROR_SOURCE_STATUSES = new Set([
  'error',
  'failed',
  'unauthorized',
  'unreachable',
  'disconnected',
  'unhealthy',
]);

const CONNECTED_SOURCE_STATUSES = new Set(['online', 'running', 'healthy', 'connected', 'ok']);

const MAP_COLLECTION_SOURCE_LABELS: Record<string, string> = {
  proxmox: 'Proxmox VE',
  pve: 'Proxmox VE',
  'proxmox-pve': 'Proxmox VE',
  pbs: 'PBS',
  'proxmox-pbs': 'PBS',
  pmg: 'PMG',
  'proxmox-pmg': 'PMG',
  docker: 'Docker',
  kubernetes: 'Kubernetes',
  k8s: 'Kubernetes',
  truenas: 'TrueNAS',
  vmware: 'vCenter',
  vsphere: 'vCenter',
  'vmware-vsphere': 'vCenter',
  agent: 'Agent',
  'host-agent': 'Agent',
};

const formatMapCollectionSourceLabel = (sourceKey: string): string | undefined => {
  const normalized = clean(sourceKey).toLowerCase();
  if (!normalized) return undefined;
  return MAP_COLLECTION_SOURCE_LABELS[normalized] ?? clean(sourceKey);
};

export interface MapCollectionError {
  sourceLabel?: string;
  error?: string;
}

const readCollectionErrorFromSourceMap = (
  sourceStatus: Record<string, unknown> | undefined,
): MapCollectionError | null => {
  if (!sourceStatus) return null;
  let fallback: MapCollectionError | null = null;
  for (const [key, rawEntry] of Object.entries(sourceStatus)) {
    const entry = asRecord(rawEntry);
    if (!entry) continue;
    const status = typeof entry.status === 'string' ? entry.status.trim().toLowerCase() : '';
    const error = typeof entry.error === 'string' ? clean(entry.error) : '';
    // Explicit source staleness stays quiet staleness even if an older error string remains.
    if (status === 'stale') continue;
    if (
      COLLECTION_ERROR_SOURCE_STATUSES.has(status) ||
      (Boolean(error) && !CONNECTED_SOURCE_STATUSES.has(status))
    ) {
      const candidate: MapCollectionError = {
        ...(formatMapCollectionSourceLabel(key)
          ? { sourceLabel: formatMapCollectionSourceLabel(key) }
          : {}),
        ...(error ? { error } : {}),
      };
      if (error) return candidate;
      if (!fallback) fallback = candidate;
    }
  }
  return fallback;
};

const hasExplicitStaleSourceForAliases = (
  resource: Resource,
  aliases: readonly string[],
): boolean => {
  const check = (sourceStatus: Record<string, unknown> | undefined): boolean => {
    if (!sourceStatus) return false;
    for (const [key, rawEntry] of Object.entries(sourceStatus)) {
      if (!aliases.includes(key.trim().toLowerCase())) continue;
      const status = asRecord(rawEntry)?.status;
      if (typeof status === 'string' && status.trim().toLowerCase() === 'stale') return true;
    }
    return false;
  };
  return (
    check(asRecord(resource.sourceStatus)) || check(asRecord(resource.platformData?.sourceStatus))
  );
};

/**
 * Returns the active collection or poll failure reported for a resource across
 * `sourceStatus` (top-level or `platformData`) and platform `connectionHealth`.
 */
export const getMapCollectionError = (
  resource: Resource | undefined,
): MapCollectionError | null => {
  if (!resource) return null;
  const topLevel = readCollectionErrorFromSourceMap(asRecord(resource.sourceStatus));
  if (topLevel?.error) return topLevel;
  const nested = readCollectionErrorFromSourceMap(asRecord(resource.platformData?.sourceStatus));
  if (nested?.error) return nested;
  if (topLevel) return topLevel;
  if (nested) return nested;

  const pveHealth = clean(resource.proxmox?.connectionHealth).toLowerCase();
  if (
    COLLECTION_ERROR_SOURCE_STATUSES.has(pveHealth) &&
    !hasExplicitStaleSourceForAliases(resource, ['proxmox', 'pve', 'proxmox-pve'])
  ) {
    return { sourceLabel: 'Proxmox VE' };
  }
  const pbsHealth = clean(resource.pbs?.connectionHealth).toLowerCase();
  if (
    COLLECTION_ERROR_SOURCE_STATUSES.has(pbsHealth) &&
    !hasExplicitStaleSourceForAliases(resource, ['pbs', 'proxmox-pbs'])
  ) {
    return { sourceLabel: 'PBS' };
  }
  const pmgHealth = clean(resource.pmg?.connectionHealth).toLowerCase();
  if (
    COLLECTION_ERROR_SOURCE_STATUSES.has(pmgHealth) &&
    !hasExplicitStaleSourceForAliases(resource, ['pmg', 'proxmox-pmg'])
  ) {
    return { sourceLabel: 'PMG' };
  }
  return null;
};

/**
 * True when any monitoring source on the resource explicitly reports a
 * collection or polling failure rather than quiet staleness.
 */
export const hasCollectionErrorMapResourceTelemetry = (resource: Resource | undefined): boolean =>
  getMapCollectionError(resource) !== null;

const hasStaleSourceStatusEntry = (sourceStatus: Record<string, unknown> | undefined): boolean => {
  if (!sourceStatus) return false;
  for (const entry of Object.values(sourceStatus)) {
    const status = asRecord(entry)?.status;
    if (typeof status === 'string' && status.trim().toLowerCase() === 'stale') {
      return true;
    }
  }
  return false;
};

/**
 * True when any source reported on the resource is explicitly marked stale,
 * whether attached at top-level `sourceStatus` or nested under `platformData`.
 */
export const hasStaleMapSourceStatus = (resource: Resource): boolean =>
  hasStaleSourceStatusEntry(asRecord(resource.sourceStatus)) ||
  hasStaleSourceStatusEntry(asRecord(resource.platformData?.sourceStatus));

/**
 * True when the resource carries stale telemetry evidence via its canonical
 * health verdict or reasons, or via an explicit stale `sourceStatus` entry.
 */
export const hasStaleMapResourceTelemetry = (resource: Resource | undefined): boolean => {
  if (!resource) return false;
  if (resource.health?.verdict === 'stale') return true;
  if (resource.health?.reasons?.some((reason) => reason.code === 'telemetry_stale')) return true;
  return hasStaleMapSourceStatus(resource);
};

const isExplicitlyPoweredOffWorkload = (resource: Resource): boolean => {
  const vmState = clean(resource.virtualMachine?.runtimeState).toLowerCase();
  if (
    vmState === 'shutoff' ||
    vmState === 'stopped' ||
    vmState === 'halted' ||
    vmState === 'paused' ||
    vmState === 'suspended'
  ) {
    return true;
  }
  const pveState = clean(resource.proxmox?.runtimeStatus).toLowerCase();
  if (pveState === 'stopped' || pveState === 'paused' || pveState === 'suspended') return true;
  const rawDockerState =
    resource.docker?.containerState ??
    asRecord(resource.docker)?.state ??
    asRecord(resource.platformData)?.state;
  const dockerState = typeof rawDockerState === 'string' ? clean(rawDockerState).toLowerCase() : '';
  if (
    dockerState === 'exited' ||
    dockerState === 'created' ||
    dockerState === 'dead' ||
    dockerState === 'paused'
  ) {
    return true;
  }
  const vmwareState = clean(resource.vmware?.powerState).toLowerCase();
  if (
    vmwareState === 'poweredoff' ||
    vmwareState === 'powered_off' ||
    vmwareState === 'suspended'
  ) {
    return true;
  }
  const podPhase = clean(resource.kubernetes?.podPhase).toLowerCase();
  if (podPhase === 'succeeded') return true;
  return false;
};

/** Proxmox storage somebody switched off, which the Storage page calls Disabled. */
const isSwitchedOffStorage = (resource: Resource): boolean =>
  resource.storage?.enabled === false && resource.status === 'unknown';

const reportedMapHealth = (resource: Resource): MapHealth => {
  const verdict = resource.health?.verdict;
  if (verdict) {
    if (verdict === 'off') return 'off';
    if (verdict === 'critical' || verdict === 'attention') return verdict;
    if (hasCollectionErrorMapResourceTelemetry(resource)) return 'attention';
    if (hasStaleMapSourceStatus(resource)) return 'stale';
    if (verdict === 'unknown' && isSwitchedOffStorage(resource)) return 'off';
    return verdict;
  }
  switch (resource.status) {
    case 'degraded':
    case 'warning':
      return 'attention';
    case 'offline':
      return isExplicitlyPoweredOffWorkload(resource) ? 'off' : 'critical';
    default:
      break;
  }
  if (hasCollectionErrorMapResourceTelemetry(resource)) return 'attention';
  if (hasStaleMapSourceStatus(resource)) return 'stale';
  switch (resource.status) {
    case 'online':
    case 'running':
      return 'ok';
    case 'stopped':
    case 'paused':
      return 'off';
    default:
      return isSwitchedOffStorage(resource) ? 'off' : 'unknown';
  }
};

// A silent estate can leave the last good verdict in the store indefinitely.
// Keep stronger findings and explicit off states when the snapshot expires.
export const resolveMapHealth = (resource: Resource, liveSamplesExpired = false): MapHealth => {
  const health = reportedMapHealth(resource);
  return liveSamplesExpired && health === 'ok' ? 'stale' : health;
};

const displayName = (resource: Resource): string =>
  clean(resource.displayName) || clean(resource.name) || resource.id;

const hostPlatform = (resource: Resource): MapPlatform | null => {
  switch (resource.type) {
    case 'docker-host':
      return 'docker';
    case 'k8s-cluster':
      return 'kubernetes';
    case 'pbs':
      return 'backup';
    case 'pmg':
      return 'mail';
    case 'agent':
      if (resource.platformType === 'proxmox-pve') return 'proxmox';
      if (resource.platformType === 'vmware-vsphere') return 'vmware';
      if (resource.platformType === 'truenas') return 'truenas';
      if (isUnraidResource(resource)) return 'unraid';
      return 'machine';
    default:
      return null;
  }
};

/** Said of a resource whose source reports it unwell and gives no reason. */
export const DEGRADED_STATUS = 'Degraded status';

const HEALTH_REASON_LABELS: Record<string, string> = {
  warning_alert: 'Warning alert',
  critical_alert: 'Critical alert',
  degraded: DEGRADED_STATUS,
  offline: 'Offline',
  telemetry_stale: 'Telemetry stale',
  resource_risk: 'Resource risk',
};

const ALERT_TYPE_LABELS: Record<string, string> = {
  cpu: 'CPU',
  memory: 'Memory',
  disk: 'Disk',
  diskRead: 'Disk read',
  diskWrite: 'Disk write',
  networkIn: 'Network in',
  networkOut: 'Network out',
  temperature: 'Temperature',
  offline: 'Offline',
  poweredOff: 'Powered off',
  storage: 'Storage',
  backup: 'Backup',
  zfs: 'ZFS',
  smart: 'SMART',
  raid: 'RAID',
  unraid: 'Array',
};

const formatAlertReason = (alert: Alert): string => {
  const msg = clean(alert.message);
  if (msg) return msg;
  const typeKey = clean(alert.type);
  const typeLabel =
    ALERT_TYPE_LABELS[typeKey] ?? (typeKey ? typeKey.replace(/[_-]+/g, ' ') : 'Alert');
  if (
    typeof alert.value === 'number' &&
    Number.isFinite(alert.value) &&
    typeof alert.threshold === 'number' &&
    Number.isFinite(alert.threshold) &&
    alert.threshold > 0
  ) {
    return `${typeLabel} at ${Math.round(alert.value)}% (threshold ${Math.round(alert.threshold)}%)`;
  }
  return `${typeLabel} ${alert.level === 'critical' ? 'critical' : 'warning'}`;
};

const formatHealthReason = (code: string, detail?: string): string => {
  const normalized = clean(code).toLowerCase();
  const cleanDetail = clean(detail);
  if ((normalized === 'warning_alert' || normalized === 'critical_alert') && cleanDetail) {
    const label = ALERT_TYPE_LABELS[cleanDetail] ?? cleanDetail.replace(/[_-]+/g, ' ');
    return `${label} ${normalized === 'critical_alert' ? 'critical alert' : 'warning alert'}`;
  }
  if (cleanDetail && !HEALTH_REASON_LABELS[normalized]) {
    return cleanDetail;
  }
  return HEALTH_REASON_LABELS[normalized] ?? (normalized ? normalized.replace(/[_-]+/g, ' ') : '');
};

const formatCollectionErrorReason = (collectionError: MapCollectionError): string => {
  const prefix = collectionError.sourceLabel
    ? `${collectionError.sourceLabel} collection error`
    : 'Collection error';
  const detail = clean(collectionError.error);
  if (!detail) return prefix;
  const clipped = detail.length > 80 ? `${detail.slice(0, 79).trimEnd()}…` : detail;
  return `${prefix}: ${clipped}`;
};

const deriveAttentionPill = (
  health: MapHealth,
  matchedAlerts: readonly Alert[],
  reasons: readonly string[],
  pools?: readonly MapPool[],
  hasCollectionError?: boolean,
): string | undefined => {
  if (health !== 'attention' && health !== 'critical' && matchedAlerts.length === 0) {
    return undefined;
  }
  if (matchedAlerts.length > 1) {
    return `${matchedAlerts.length} ALERTS`;
  }
  if (matchedAlerts.length === 1) {
    const alert = matchedAlerts[0];
    const type = clean(alert.type).toLowerCase();
    if (
      type === 'disk' ||
      type === 'storage' ||
      type === 'unraid' ||
      type === 'raid' ||
      type === 'zfs'
    ) {
      if (
        typeof alert.value === 'number' &&
        Number.isFinite(alert.value) &&
        alert.value > 0 &&
        alert.value <= 100
      ) {
        return `DISK ${Math.round(alert.value)}%`;
      }
      return 'STORAGE';
    }
    if (type === 'memory') return 'MEMORY';
    if (type === 'cpu') return 'CPU';
    if (type === 'smart') return 'SMART';
    if (type === 'offline' || type === 'poweredoff') return 'OFFLINE';
    return '1 ALERT';
  }
  const hotPool = pools?.find(
    (pool) =>
      pool.rebuildInProgress ||
      Boolean(pool.zfsState) ||
      (pool.zfsErrorCount ?? 0) > 0 ||
      (pool.usedPercent !== undefined && pool.usedPercent >= 80) ||
      (!pool.hasCollectionError && (pool.health === 'critical' || pool.health === 'attention')),
  );
  if (hotPool) {
    if (hotPool.rebuildInProgress) return 'REBUILD';
    if (hotPool.zfsState) return hotPool.zfsState.slice(0, 10);
    if (hotPool.usedPercent !== undefined && hotPool.usedPercent >= 80) {
      return `DISK ${Math.round(hotPool.usedPercent)}%`;
    }
    return 'STORAGE';
  }
  if (hasCollectionError || pools?.some((pool) => pool.hasCollectionError)) {
    return 'POLL ERR';
  }
  const joined = reasons.join(' ').toLowerCase();
  if (/\b(array|pool|disk|storage|parity|zfs|raid|smart|rebuild|resilver)\b/.test(joined)) {
    return 'STORAGE';
  }
  if (health === 'critical' || /\boffline\b/.test(joined)) return 'OFFLINE';
  if (reasons.length > 0 || health === 'attention') return 'WARN';
  return undefined;
};

const collectResourceAttention = (
  resource: Resource,
  health: MapHealth,
  alertsFor?: (resource: Resource) => Alert[],
  pools?: readonly MapPool[],
): {
  attentionReasons?: string[];
  attentionPill?: string;
  hasActiveAlert?: boolean;
  hasCollectionError?: boolean;
  alertSummary?: MapHost['alertSummary'];
} => {
  // Most severe first.
  const matchedAlerts = alertsFor?.(resource) ?? [];
  const collectionError = getMapCollectionError(resource);
  const hasProblem = health === 'attention' || health === 'critical' || matchedAlerts.length > 0;
  if (!hasProblem) {
    return collectionError ? { hasCollectionError: true } : {};
  }

  const reasons: string[] = [];
  const seen = new Set<string>();
  const add = (text: string | undefined, alertCount = 1) => {
    const trimmed = clean(text);
    if (!trimmed) return;
    const key = trimmed.toLowerCase();
    // The drawer can expand the full list. Compact previews choose their own
    // limit without dropping the remaining matching alerts from the model.
    if (seen.has(key)) return;
    seen.add(key);
    reasons.push(alertCount > 1 ? `${trimmed} · ${alertCount.toLocaleString()} alerts` : trimmed);
  };

  // Count equal messages before any display shortening. Two long alerts
  // can differ only by the device or mount point at the end.
  if (matchedAlerts.length) {
    const messages = new Map<string, { text: string; count: number }>();
    for (const alert of matchedAlerts) {
      const text = formatAlertReason(alert);
      const key = text.toLowerCase();
      const existing = messages.get(key);
      if (existing) existing.count += 1;
      else messages.set(key, { text, count: 1 });
    }
    for (const { text, count } of messages.values()) add(text, count);
  }
  const alertReasonCount = reasons.length;

  for (const incident of resource.incidents ?? []) {
    add(incident.summary);
  }
  if (resource.incidentSummary) {
    add(resource.incidentSummary);
  }

  for (const riskReason of resource.agent?.storageRisk?.reasons ?? []) {
    add(riskReason.summary);
  }
  if (resource.agent?.storageRiskSummary) {
    add(resource.agent.storageRiskSummary);
  }
  if (resource.agent?.rebuildInProgress && resource.agent.rebuildSummary) {
    add(resource.agent.rebuildSummary);
  }
  if (resource.agent?.protectionReduced && resource.agent.protectionSummary) {
    add(resource.agent.protectionSummary);
  }

  // Availability checks that failed probing surface the concrete failure code or probe status.
  if (resource.type === 'network-endpoint' && resource.availability) {
    const avail = resource.availability;
    const failureCode = clean(avail.applicationFailureCode);
    const probeSummary = probeSummaryOf(resource);
    if (failureCode) {
      add(
        probeSummary
          ? `Probe failed (${probeSummary}, ${failureCode.replace(/[_-]+/g, ' ')})`
          : `Probe failed (${failureCode.replace(/[_-]+/g, ' ')})`,
      );
    } else if (avail.available === false) {
      add(probeSummary ? `Probe unreachable (${probeSummary})` : 'Probe unreachable');
    }
  }

  if (collectionError) {
    add(formatCollectionErrorReason(collectionError));
  }

  // Child storage pools that are high-usage, degraded, or rebuilding explain host storage warnings,
  // unless an existing alert or storage-risk summary already names the pool.
  if (pools && pools.length > 0) {
    for (const pool of pools) {
      const poolLower = clean(pool.name).toLowerCase();
      if (poolLower && reasons.some((existing) => existing.toLowerCase().includes(poolLower))) {
        continue;
      }
      if (pool.rebuildInProgress) {
        add(`${pool.name} rebuilding`);
      } else if (pool.zfsState) {
        add(`${pool.name} ${pool.zfsState.toLowerCase()}`);
      } else if ((pool.zfsErrorCount ?? 0) > 0) {
        add(
          `${pool.name}: ${pool.zfsErrorCount} storage ${pool.zfsErrorCount === 1 ? 'error' : 'errors'}`,
        );
      } else if (pool.attentionReasons?.length) {
        for (const reason of pool.attentionReasons) add(reason);
      } else if (
        pool.health === 'critical' ||
        pool.health === 'attention' ||
        (pool.usedPercent !== undefined && pool.usedPercent >= 80)
      ) {
        add(
          pool.usedPercent !== undefined && pool.usedPercent >= 80
            ? `${pool.name} at ${Math.round(pool.usedPercent)}%`
            : `${pool.name} needs attention`,
        );
      }
    }
  }

  if (reasons.length === 0) {
    for (const reason of resource.health?.reasons ?? []) {
      if (reason.code === 'telemetry_stale') continue;
      add(formatHealthReason(reason.code, reason.detail));
    }
  }

  const attentionPill = deriveAttentionPill(
    health,
    matchedAlerts,
    reasons,
    pools,
    Boolean(collectionError),
  );
  return {
    ...(matchedAlerts.length
      ? {
          hasActiveAlert: true,
          alertSummary: { count: matchedAlerts.length, reasonCount: alertReasonCount },
        }
      : {}),
    ...(collectionError ? { hasCollectionError: true } : {}),
    ...(reasons.length > 0 ? { attentionReasons: reasons } : {}),
    ...(attentionPill ? { attentionPill } : {}),
  };
};

/** Why a resource is marked, in words, most important first. Empty when it is not. */
export const describeResourceAttention = (resource: Resource): string[] =>
  collectResourceAttention(resource, resolveMapHealth(resource)).attentionReasons ?? [];

const anonymizeAttentionSummary = (
  health: MapHealth,
  reasons: readonly string[] | undefined,
  pill: string | undefined,
): { attentionReasons?: string[]; attentionPill?: string } => {
  if (!reasons?.length && !pill) return {};
  const joined = `${reasons?.join(' ') ?? ''} ${pill ?? ''}`.toLowerCase();
  const safePill = pill
    ? /^(?:disk|array)\s+\d+%$/i.test(pill)
      ? pill.toUpperCase()
      : /^\d+\s+alerts?$/i.test(pill) ||
          /^(storage|memory|cpu|smart|offline|warn|rebuild|degraded|faulted|poll err)$/i.test(pill)
        ? pill.toUpperCase()
        : 'WARN'
    : undefined;
  if (!reasons?.length) {
    return safePill ? { attentionPill: safePill } : {};
  }
  const allCollectionErrors =
    reasons.length > 0 &&
    reasons.every((reason) => /\b(collection error|poll failed)\b/i.test(reason));
  const safeReason =
    safePill === 'POLL ERR' || allCollectionErrors
      ? 'Collection error'
      : /\b(array|pool|disk|storage|parity|zfs|raid|smart|rebuild|resilver)\b/.test(joined)
        ? health === 'critical'
          ? 'Storage critical'
          : 'Storage warning'
        : /\balert\b/.test(joined) || /\bthreshold\b/.test(joined)
          ? health === 'critical'
            ? 'Active critical alert'
            : 'Active warning alert'
          : /\b(collection error|poll failed)\b/.test(joined)
            ? 'Collection error'
            : health === 'critical'
              ? 'Critical status'
              : 'Needs attention';
  return {
    attentionReasons: [safeReason],
    ...(safePill ? { attentionPill: safePill } : {}),
  };
};

type Attachments = ReadonlyMap<string, MapAttachment[]>;

interface PodExposure {
  detail?: string;
  ingressHosts?: string[];
}

type PodExposures = ReadonlyMap<string, PodExposure>;

const formatPortList = (ports: Iterable<number>): string | undefined => {
  const unique = new Set<number>();
  for (const port of ports) {
    if (typeof port === 'number' && Number.isFinite(port) && port > 0) {
      unique.add(Math.round(port));
    }
  }
  if (unique.size === 0) return undefined;
  const sorted = [...unique].sort((a, b) => a - b);
  const shown = sorted.slice(0, 3).join(', ');
  return sorted.length > 3 ? `:${shown} +${sorted.length - 3}` : `:${shown}`;
};

// A published port says nothing about internet reachability. Only label a
// number host-only if every reported binding for it is loopback.
const publishedPorts = (resource: Resource): string | undefined => {
  const bindings = new Map<number, boolean>();
  const add = (port?: number, address?: string) => {
    if (!port || !Number.isInteger(port) || port < 1 || port > 65535) return;
    const ip = address?.trim().toLowerCase() ?? '';
    const local = /^(?:::1|0:0:0:0:0:0:0:1|(?:::ffff:)?127(?:\.\d{1,3}){3})$/.test(ip);
    bindings.set(port, local && bindings.get(port) !== false);
  };
  for (const port of resource.docker?.ports ?? []) add(port.publicPort, port.ip);
  for (const port of resource.docker?.endpointPorts ?? []) add(port.publishedPort);
  const app = resource.truenas?.app;
  const ports = [
    ...(app?.usedPorts ?? []),
    ...(app?.containers ?? []).flatMap((container) => container.portConfig ?? []),
  ];
  for (const port of ports) {
    for (const binding of port.hostPorts ?? []) add(binding.hostPort, binding.hostIp);
  }
  const local: number[] = [];
  const other: number[] = [];
  for (const [port, hostOnly] of bindings) (hostOnly ? local : other).push(port);
  const localLabel = formatPortList(local);
  return (
    [formatPortList(other), localLabel && localLabel + ' (host only)']
      .filter(Boolean)
      .join(' · ') || undefined
  );
};

interface IndexedK8sService {
  selectorEntries: Array<[string, string]>;
  names: string[];
  exposedPorts: number[];
}

const resolveKubernetesPodExposures = (resources: readonly Resource[]): PodExposures => {
  const servicesByScope = new Map<string, IndexedK8sService[]>();
  const ingressHostsByService = new Map<string, Set<string>>();

  const byId = new Map(resources.map((resource) => [resource.id, resource] as const));
  const resolveClusterScopeId = (resource: Resource): string => {
    let parentId = clean(resource.parentId);
    for (let depth = 0; depth < 2 && parentId; depth += 1) {
      const parent = byId.get(parentId);
      if (!parent || (parent.type !== 'k8s-node' && parent.type !== 'agent')) break;
      const next = clean(parent.parentId);
      if (!next) break;
      parentId = next;
    }
    return parentId;
  };

  for (const resource of resources) {
    const parentId = resolveClusterScopeId(resource);
    if (!parentId) continue;
    const namespace = clean(resource.kubernetes?.namespace) || 'default';
    if (resource.type === 'k8s-service') {
      const selectorEntries = Object.entries(resource.kubernetes?.selector ?? {});
      if (selectorEntries.length === 0) continue;
      const names = [
        ...new Set(
          [
            clean(resource.name).toLowerCase(),
            clean(resource.kubernetes?.serviceName).toLowerCase(),
          ].filter(Boolean),
        ),
      ];
      const serviceType = clean(resource.kubernetes?.serviceType).toLowerCase();
      const exposedPorts: number[] = [];
      if (serviceType === 'nodeport') {
        for (const port of resource.kubernetes?.servicePorts ?? []) {
          if (
            typeof port.nodePort === 'number' &&
            Number.isFinite(port.nodePort) &&
            port.nodePort > 0
          ) {
            exposedPorts.push(port.nodePort);
          }
        }
      } else if (serviceType === 'loadbalancer') {
        for (const port of resource.kubernetes?.servicePorts ?? []) {
          if (typeof port.port === 'number' && Number.isFinite(port.port) && port.port > 0) {
            exposedPorts.push(port.port);
          }
        }
      }
      const scopeKey = `${parentId}\0${namespace}`;
      const list = servicesByScope.get(scopeKey) ?? [];
      list.push({ selectorEntries, names, exposedPorts });
      servicesByScope.set(scopeKey, list);
    } else if (resource.type === 'k8s-ingress') {
      const serviceNames = [
        ...new Set(
          [...(resource.kubernetes?.serviceNames ?? []), resource.kubernetes?.serviceName]
            .map((name) => clean(name).toLowerCase())
            .filter(Boolean),
        ),
      ];
      if (serviceNames.length === 0) continue;
      const hosts = (resource.kubernetes?.hosts ?? [])
        .map((host) => clean(host).toLowerCase())
        .filter((host) => Boolean(host) && host !== '*');
      if (hosts.length === 0) continue;
      for (const serviceName of serviceNames) {
        const key = `${parentId}\0${namespace}\0${serviceName}`;
        const set = ingressHostsByService.get(key) ?? new Set<string>();
        for (const host of hosts) set.add(host);
        ingressHostsByService.set(key, set);
      }
    }
  }

  const exposures = new Map<string, PodExposure>();
  if (servicesByScope.size === 0) return exposures;

  for (const resource of resources) {
    if (resource.type !== 'pod') continue;
    const parentId = resolveClusterScopeId(resource);
    const labels = resource.kubernetes?.labels;
    if (!parentId || !labels) continue;
    const namespace = clean(resource.kubernetes?.namespace) || 'default';
    const scopeServices = servicesByScope.get(`${parentId}\0${namespace}`);
    if (!scopeServices?.length) continue;

    const ports: number[] = [];
    const hosts = new Set<string>();
    for (const service of scopeServices) {
      if (!service.selectorEntries.every(([key, value]) => labels[key] === value)) continue;
      for (const port of service.exposedPorts) ports.push(port);
      for (const serviceName of service.names) {
        const matchedHosts = ingressHostsByService.get(`${parentId}\0${namespace}\0${serviceName}`);
        if (!matchedHosts) continue;
        for (const host of matchedHosts) hosts.add(host);
      }
    }
    const detail = formatPortList(ports);
    const ingressHosts = hosts.size > 0 ? [...hosts].sort(collator.compare) : undefined;
    if (detail || ingressHosts) {
      exposures.set(resource.id, {
        ...(detail ? { detail } : {}),
        ...(ingressHosts ? { ingressHosts } : {}),
      });
    }
  }
  return exposures;
};

interface MapSnapshot {
  nowMs: number;
  liveSamplesExpired: boolean;
  alertsFor?: (resource: Resource) => Alert[];
  resting?: ReadonlySet<string>;
  /** Docker networks whose containers sit straight on the LAN (macvlan, ipvlan). */
  lanNetworks: ReadonlySet<string>;
}

const memoryMayIncludeCache = (resource: Resource): boolean =>
  isCacheInclusiveMemorySource(
    resource.memory?.observation?.source ?? '',
    resource.type === 'vm' ? 'vm' : resource.type === 'system-container' ? 'container' : undefined,
  );

type MemoryReading = { memory?: number; memoryMayIncludeCache?: boolean };

/** The memory figure to colour or warn by, if it can show that a machine is short of memory. */
export const memoryPressureOf = (reading: MemoryReading): number | undefined =>
  reading.memoryMayIncludeCache ? undefined : reading.memory;

export const formatMapMemory = (label: string, reading: MemoryReading): string =>
  reading.memory === undefined
    ? ''
    : `${label} ${Math.round(reading.memory)}%${reading.memoryMayIncludeCache ? ' (may include cache)' : ''}`;

const toItem = (
  resource: Resource,
  typeLabel: string,
  attachments: Attachments,
  snapshot: MapSnapshot,
  podExposure?: PodExposure,
  runtimeKind?: MapWorkloadRuntime,
  onBridge?: boolean,
  parentGuestId?: string,
): MapItem => {
  const { nowMs, alertsFor } = snapshot;
  const attached = attachments.get(resource.id) ?? [];
  const health = snapshot.resting?.has(resource.id)
    ? 'off'
    : resolveMapHealth(resource, snapshot.liveSamplesExpired);
  const attention = collectResourceAttention(resource, health, alertsFor);
  const rates = networkRatesOf(resource, health, nowMs);
  const nic = interfaceTelemetryOf(resource, health);
  const uptimeSeconds = uptimeSecondsOf(resource, health);
  const pendingUpdates = pendingUpdatesOf(resource);
  const lastBackupAt = lastBackupAtOf(resource);
  const linkUtilizationPercent = computeMapLinkUtilizationPercent(
    rates.netRxBytes,
    rates.netTxBytes,
    nic.linkSpeedMbps,
  );
  const latencyMs = latencyOf(resource);
  const firewallEnabled = proxmoxFirewallEnabled(resource);
  const linkedResourceId =
    resource.type === 'network-endpoint'
      ? clean(resource.availability?.linkedResourceId) || undefined
      : undefined;
  const dockerNetworks = dockerNetworksOf(resource);
  const probeSummary = probeSummaryOf(resource);
  const certWarning = certWarningOf(resource, nowMs);
  const vmid = positiveInt(resource.proxmox?.vmid);
  const composeProject =
    resource.type === 'app-container'
      ? clean(resource.docker?.composeProject) ||
        clean(resource.docker?.podman?.composeProject) ||
        undefined
      : undefined;
  const detail =
    resource.type === 'app-container' || resource.type === 'docker-service'
      ? publishedPorts(resource)
      : resource.type === 'pod'
        ? podExposure?.detail
        : undefined;
  const ingressHosts = resource.type === 'pod' ? podExposure?.ingressHosts : undefined;
  const accelerators = acceleratorsOf(resource);
  return {
    id: resource.id,
    name: displayName(resource),
    typeLabel,
    ...(runtimeKind ? { runtimeKind } : {}),
    health,
    status: resource.status,
    ...attention,
    ...(vmid !== undefined ? { vmid } : {}),
    ...(composeProject ? { composeProject } : {}),
    cpu: finitePercent(resource.cpu?.current),
    // A hypervisor may know a VM's size without knowing what it uses.
    memory:
      resource.memory?.observation?.state === 'unavailable'
        ? undefined
        : finitePercent(getMemoryPercent(resource)),
    ...(memoryMayIncludeCache(resource) ? { memoryMayIncludeCache: true } : {}),
    ...rates,
    ...diskRatesOf(resource, health, nowMs),
    ...(uptimeSeconds !== undefined ? { uptimeSeconds } : {}),
    ...(pendingUpdates !== undefined ? { pendingUpdates } : {}),
    ...(lastBackupAt ? { lastBackupAt } : {}),
    ...nic,
    ...(linkUtilizationPercent !== undefined ? { linkUtilizationPercent } : {}),
    ...(latencyMs !== undefined ? { latencyMs } : {}),
    ...(firewallEnabled ? { firewallEnabled: true } : {}),
    ...(linkedResourceId ? { linkedResourceId } : {}),
    ...(dockerNetworks ? { dockerNetworks } : {}),
    ...(ingressHosts ? { ingressHosts } : {}),
    ...(accelerators ? { accelerators } : {}),
    ...(probeSummary ? { probeSummary } : {}),
    ...(certWarning ? { certWarning } : {}),
    ...(onBridge ? { onBridge: true } : {}),
    ...(parentGuestId ? { parentGuestId } : {}),
    ...(attached[0]?.address ? { address: attached[0].address } : {}),
    ...(attached.length > 0 ? { segmentIds: attached.map((entry) => entry.segmentId) } : {}),
    ...(detail ? { detail } : {}),
  };
};

const NETWORK_FILESYSTEMS = new Set([
  'nfs',
  'nfs4',
  'cifs',
  'smb3',
  'smbfs',
  'fuse.sshfs',
  '9p',
  'virtiofs',
  'ceph',
  'fuse.glusterfs',
]);

// What a guest mounts from outside itself, and nothing else: a host folder
// Proxmox binds into a container (`mp0` from `/mnt/media`), or a network
// share. Anything else a guest reports is a disk of its own, which a clone
// of the same guest has a copy of, so it is never read as shared.
const isOutsideMount = (device: string, filesystem: string): boolean =>
  (/^mp\d+$/.test(filesystem) && device.startsWith('/') && !device.startsWith('/dev/')) ||
  NETWORK_FILESYSTEMS.has(filesystem) ||
  /^[^/\\\s:]{2,}:\//.test(device) ||
  device.startsWith('//');

const mountsOf = (resource: Resource): MapMount[] => {
  const mounts: MapMount[] = [];
  for (const disk of resource.proxmox?.disks ?? []) {
    const { total, used } = disk;
    if (clean(disk.mountpoint) === '/') continue;
    const filesystem = clean(disk.filesystem || (disk as { type?: string }).type).toLowerCase();
    if (!isOutsideMount(clean(disk.device), filesystem)) continue;
    if (typeof total !== 'number' || typeof used !== 'number' || !(total > 0) || used < 0) continue;
    mounts.push({ total, used });
  }
  return mounts;
};

/** Most plain Nginx containers serve one app's pages. It is a way in only where
    traffic can reach it: with a published port, or on the host's network or the
    LAN. SWAG shares its tile and is always a reverse proxy. */
const isInternalWebServer = (
  resource: Resource,
  app: MapApp | undefined,
  lanNetworks: ReadonlySet<string>,
): boolean => {
  if (app?.id !== 'nginx' || resource.type !== 'app-container') return false;
  if (/\bswag\b/i.test(clean(resource.docker?.image))) return false;
  const mode = clean(resource.docker?.networkMode);
  return (
    publishedPorts(resource) === undefined &&
    mode.toLowerCase() !== 'host' &&
    !lanNetworks.has(mode)
  );
};

// A guest or container is what the service diagram draws as one tile, so it
// also carries the app it is and the group that puts it in.
const toService = (
  resource: Resource,
  typeLabel: string,
  attachments: Attachments,
  snapshot: MapSnapshot,
  podExposure?: PodExposure,
  runtimeKind?: MapWorkloadRuntime,
  onBridge?: boolean,
  parentGuestId?: string,
): MapItem => {
  const known = resolveMapApp({ name: displayName(resource), image: resource.docker?.image });
  const app: MapApp | undefined =
    known && isInternalWebServer(resource, known, snapshot.lanNetworks)
      ? { id: known.id, label: known.label, category: 'other', icon: known.icon }
      : known;
  const mounts = mountsOf(resource);
  return {
    ...toItem(
      resource,
      typeLabel,
      attachments,
      snapshot,
      podExposure,
      runtimeKind,
      onBridge,
      parentGuestId,
    ),
    ...(app ? { app } : {}),
    category: resolveMapCategory(app, resource.tags),
    ...(mounts.length > 0 ? { mounts } : {}),
  };
};

const isBackupTarget = (resource: Resource): boolean => {
  if (resource.type === 'datastore' || resource.platformType === 'proxmox-pbs') return true;
  const storageType = clean(resource.storage?.type).toLowerCase();
  if (storageType === 'pbs' || storageType === 'pbs-datastore') return true;
  const content = clean(resource.storage?.content).toLowerCase();
  if (content === 'backup') return true;
  const contentTypes = (resource.storage?.contentTypes ?? [])
    .map((entry) => clean(entry).toLowerCase())
    .filter(Boolean);
  return contentTypes.length > 0 && contentTypes.every((entry) => entry === 'backup');
};

const toPool = (resource: Resource, snapshot: MapSnapshot): MapPool => {
  const { alertsFor } = snapshot;
  const total = positiveFinite(resource.disk?.total);
  const used = finiteNonNegative(resource.disk?.used);
  const vdevLayout = clean(resource.storage?.vdevLayout) || undefined;
  const storageType = clean(resource.storage?.type) || undefined;
  const zfsState = poolZfsStateOf(resource);
  const rebuildInProgress = poolRebuildInProgressOf(resource);
  const zfsErrorCount = zfsErrorCountOf(resource);
  const selfId = clean(resource.id);
  const explicitConsumerIds = [
    ...new Set(
      (resource.storage?.consumerIds ?? [])
        .map((id) => clean(id))
        .filter((id) => Boolean(id) && id !== selfId),
    ),
  ];
  const consumerIds =
    explicitConsumerIds.length > 0
      ? explicitConsumerIds
      : [
          ...new Set(
            (resource.storage?.topConsumers ?? [])
              .map((consumer) => clean(consumer.resourceId))
              .filter((id) => Boolean(id) && id !== selfId),
          ),
        ];
  const health = resolveMapHealth(resource, snapshot.liveSamplesExpired);
  const { attentionReasons, hasCollectionError } = collectResourceAttention(
    resource,
    health,
    alertsFor,
  );
  return {
    id: resource.id,
    name: displayName(resource),
    health,
    usedPercent: finitePercent(getDiskPercent(resource)),
    sizeLabel: total !== undefined ? formatBytes(total, 0) : undefined,
    ...(vdevLayout ? { vdevLayout } : {}),
    ...(storageType ? { storageType } : {}),
    ...(zfsState ? { zfsState } : {}),
    ...(rebuildInProgress ? { rebuildInProgress: true } : {}),
    ...(zfsErrorCount !== undefined ? { zfsErrorCount } : {}),
    ...(isBackupTarget(resource) ? { backup: true } : {}),
    ...(total !== undefined && used !== undefined ? { totalBytes: total, usedBytes: used } : {}),
    ...(consumerIds.length > 0 ? { consumerIds } : {}),
    ...(attentionReasons?.length ? { attentionReasons } : {}),
    ...(hasCollectionError ? { hasCollectionError: true } : {}),
  };
};

interface HostDraft {
  host: MapHost;
  resource: Resource;
  sections: Map<string, MapSection>;
  disks: Resource[];
}

const sectionFor = (draft: HostDraft, key: string, label: string): MapSection => {
  let section = draft.sections.get(key);
  if (!section) {
    section = { key, label, items: [] };
    draft.sections.set(key, section);
  }
  return section;
};

// The order a host's sections are kept in.
const SECTION_RANK = (key: string): number => {
  if (key === 'vms') return 1;
  if (key === 'lxcs') return 2;
  if (key === 'containers') return 3;
  return 4;
};

const placeChild = (
  draft: HostDraft,
  child: Resource,
  attachments: Attachments,
  podExposures: PodExposures,
  snapshot: MapSnapshot,
  onBridge?: boolean,
  parentGuestId?: string,
): 'placed' | 'pool' | 'skipped' => {
  if (child.proxmox?.template === true) return 'skipped';
  if (child.type === 'pod' && clean(child.kubernetes?.podPhase).toLowerCase() === 'succeeded') {
    return 'skipped';
  }
  const platform = draft.host.platform;
  if (child.type === 'vm') {
    sectionFor(draft, 'vms', 'VMs').items.push(
      toService(child, 'VM', attachments, snapshot, undefined, 'vm', onBridge),
    );
    return 'placed';
  }
  if (SYSTEM_CONTAINER_TYPES.has(child.type)) {
    const proxmox = platform === 'proxmox';
    sectionFor(draft, 'lxcs', proxmox ? 'LXCs' : 'System containers').items.push(
      toService(
        child,
        proxmox ? 'LXC' : SYSTEM_CONTAINER_LABEL,
        attachments,
        snapshot,
        undefined,
        'lxc',
        onBridge,
      ),
    );
    return 'placed';
  }
  if (child.type === 'app-container' || child.type === 'docker-service') {
    const app = platform === 'truenas' && child.type === 'app-container';
    const label = child.type === 'docker-service' ? 'Swarm service' : app ? 'App' : 'Container';
    sectionFor(draft, 'containers', app ? 'Apps' : 'Containers').items.push(
      toService(
        child,
        label,
        attachments,
        snapshot,
        undefined,
        app ? 'app' : 'docker',
        onBridge,
        parentGuestId,
      ),
    );
    return 'placed';
  }
  if (child.type === 'pod') {
    const namespace = clean(child.kubernetes?.namespace) || 'default';
    sectionFor(draft, `ns:${namespace}`, namespace).items.push(
      toService(child, 'Pod', attachments, snapshot, podExposures.get(child.id), 'pod', onBridge),
    );
    return 'placed';
  }
  if (POOL_TYPES.has(child.type)) {
    draft.host.pools.push(toPool(child, snapshot));
    return 'pool';
  }
  return 'skipped';
};

const groupKeyFor = (resource: Resource, platform: MapPlatform): string | null => {
  const cluster = clean(resource.clusterId);
  if (!cluster) return null;
  if (platform === 'proxmox') {
    return resource.proxmox?.isClusterMember === false ? null : `proxmox:${cluster}`;
  }
  if (platform === 'vmware') return `vmware:${cluster}`;
  if (platform === 'docker') return `docker:${cluster}`;
  if (platform === 'machine' && resource.docker?.swarm) {
    return `docker:${cluster}`;
  }
  if (
    platform === 'machine' &&
    (clean(resource.platformType).toLowerCase() === 'xcpng' ||
      clean(resource.platformType).toLowerCase() === 'xcp-ng' ||
      clean(resource.agent?.platform).toLowerCase() === 'xcp-ng' ||
      clean(resource.technology).toLowerCase() === 'xcp-ng')
  ) {
    return `xcpng:${cluster}`;
  }
  return null;
};

/** `connection:node:vmid` without the node. The connection can hold colons. */
const proxmoxGuestKey = (sourceId: string): string | undefined => {
  const match = /^(.+):[^:]+:(\d+)$/.exec(sourceId);
  return match ? `${match[1]}:${match[2]}` : undefined;
};

const isProblem = (health: MapHealth): boolean => health === 'attention' || health === 'critical';

export function buildInfrastructureMapModel(
  resources: readonly Resource[],
  options?: {
    nowMs?: number;
    activeAlerts?: Record<string, Alert>;
    /** Stopped on purpose, says the page around the map, so drawn as off. */
    resting?: ReadonlySet<string>;
  },
): InfrastructureMapModel {
  const nowMs = options?.nowMs ?? getServerNow();
  const alertsFor = options?.activeAlerts && createUnifiedResourceAlertLookup(options.activeAlerts);
  let latestSampleAtMs: number | undefined;
  const byId = new Map<string, Resource>();
  for (const resource of resources) {
    byId.set(resource.id, resource);
    if (
      isRealEpochMs(resource.lastSeen) &&
      (latestSampleAtMs === undefined || resource.lastSeen > latestSampleAtMs)
    ) {
      latestSampleAtMs = resource.lastSeen;
    }
  }
  const liveSamplesExpired = isSampleTimestampExpired(latestSampleAtMs, nowMs);
  const snapshot: MapSnapshot = {
    nowMs,
    liveSamplesExpired,
    alertsFor,
    resting: options?.resting,
    lanNetworks: lanDockerNetworkNames(resources),
  };
  const networks = resolveMapNetworks(resources);
  const attachments = networks.attachments;
  const podExposures = resolveKubernetesPodExposures(resources);

  // Guests by the connection and VMID Proxmox knows them by. A probed Docker
  // host keeps the id it was found under when its guest moves to another node,
  // so the node in that id is not compared. Two guests that claim one key
  // place nothing.
  const guestByKey = new Map<string, string | null>();
  for (const resource of resources) {
    if (resource.type !== 'vm' && resource.type !== 'system-container') continue;
    const instance = clean(resource.proxmox?.instance);
    const vmid = positiveInt(resource.proxmox?.vmid);
    const keys = new Set([
      proxmoxGuestKey(clean(resource.proxmox?.sourceId)),
      instance && vmid !== undefined ? `${instance}:${vmid}` : undefined,
    ]);
    for (const key of keys) {
      if (key) guestByKey.set(key, guestByKey.has(key) ? null : resource.id);
    }
  }
  const guestInsideOf = (resource: Resource): string | undefined => {
    const hostSourceId = clean(resource.docker?.hostSourceId);
    if (resource.type !== 'docker-host' || !hostSourceId.startsWith(LXC_DOCKER_HOST_PREFIX)) {
      return undefined;
    }
    const key = proxmoxGuestKey(hostSourceId.slice(LXC_DOCKER_HOST_PREFIX.length));
    return (key && guestByKey.get(key)) || undefined;
  };

  const drafts = new Map<string, HostDraft>();
  for (const resource of resources) {
    const platform = hostPlatform(resource);
    if (!platform) continue;
    // A Kubernetes node is a machine too, but on the map it belongs inside
    // the cluster the registry parents it to.
    const parent = resource.parentId ? byId.get(resource.parentId) : undefined;
    if (resource.type === 'agent' && parent?.type === 'k8s-cluster') continue;
    const own = attachments.get(resource.id) ?? [];
    const health = resolveMapHealth(resource, liveSamplesExpired);
    const rates = networkRatesOf(resource, health, nowMs);
    const nic = interfaceTelemetryOf(resource, health, networks.segmentsByAddress.get(resource.id));
    const linkUtilizationPercent = computeMapLinkUtilizationPercent(
      rates.netRxBytes,
      rates.netTxBytes,
      nic.linkSpeedMbps,
    );
    const cpuCores = hostCpuCoresOf(resource);
    const memoryTotalBytes = hostMemoryTotalBytesOf(resource);
    const platformBadge = hostPlatformBadgeOf(resource, platform);
    const versionLabel = hostVersionLabelOf(resource);
    // Keep hardware identity, but never turn a lost machine's last sample
    // into a new high-load or thermal warning in either layout.
    const reachable = !isUnreachableOrOffline(resource, health);
    const temperatureC = reachable ? hostTemperatureOf(resource) : undefined;
    const gpu = hostGpuTelemetryOf(resource, reachable);
    const uptimeSeconds = uptimeSecondsOf(resource, health);
    const pendingUpdates = pendingUpdatesOf(resource);
    drafts.set(resource.id, {
      resource,
      sections: new Map(),
      disks: [],
      host: {
        id: resource.id,
        isResource: true,
        name: displayName(resource),
        platform,
        typeLabel: HOST_TYPE_LABEL[platform],
        ...(platformBadge ? { platformBadge } : {}),
        health,
        status: resource.status,
        ...(resource.status === 'offline' &&
        isRealEpochMs(resource.lastSeen) &&
        resource.lastSeen <= nowMs
          ? { lastSeenMs: resource.lastSeen }
          : {}),
        ...(cpuCores !== undefined ? { cpuCores } : {}),
        ...(memoryTotalBytes !== undefined ? { memoryTotalBytes } : {}),
        ...(versionLabel ? { versionLabel } : {}),
        ...(temperatureC !== undefined ? { temperatureC } : {}),
        ...gpu,
        ...(uptimeSeconds !== undefined ? { uptimeSeconds } : {}),
        ...(pendingUpdates !== undefined ? { pendingUpdates } : {}),
        cpu: reachable ? finitePercent(resource.cpu?.current) : undefined,
        memory: reachable ? finitePercent(getMemoryPercent(resource)) : undefined,
        ...rates,
        ...diskRatesOf(resource, health, nowMs),
        ...nic,
        ...(linkUtilizationPercent !== undefined ? { linkUtilizationPercent } : {}),
        sections: [],
        pools: [],
        ...(networks.bridgedResourceIds.has(resource.id) ? { onBridge: true } : {}),
        ...(own[0]?.address ? { address: own[0].address } : {}),
        ownSegmentIds: own.map((entry) => entry.segmentId),
        ...(guestInsideOf(resource) ? { insideGuestId: guestInsideOf(resource) } : {}),
      },
    });
  }

  // Index host drafts by retired/canonical aliases and unique host names so
  // children (including standalone libvirt VMs) stay attached across coalescing.
  const draftsByAlias = new Map<string, HostDraft | null>();
  const draftsByName = new Map<string, HostDraft | null>();
  const indexDraftKey = (map: Map<string, HostDraft | null>, key: string, draft: HostDraft) => {
    if (!key) return;
    const existing = map.get(key);
    if (existing === undefined) map.set(key, draft);
    else if (existing !== draft) map.set(key, null);
  };
  for (const draft of drafts.values()) {
    const primaryId = clean(draft.resource.canonicalIdentity?.primaryId);
    if (primaryId && primaryId !== draft.resource.id) {
      indexDraftKey(draftsByAlias, primaryId, draft);
    }
    for (const supersededId of draft.resource.canonicalIdentity?.supersededIds ?? []) {
      const cleanedId = clean(supersededId);
      if (cleanedId && cleanedId !== draft.resource.id) {
        indexDraftKey(draftsByAlias, cleanedId, draft);
      }
    }
    for (const candidate of [
      draft.resource.name,
      draft.resource.displayName,
      draft.resource.agent?.hostname,
    ]) {
      const normalized = clean(candidate).toLowerCase();
      if (normalized) indexDraftKey(draftsByName, normalized, draft);
    }
  }

  // The host a resource sits on is the parent the registry gives it, with
  // alias, unique parentName, agent-linked K8s node, and coalesced guest fallbacks.
  const owningDraft = (
    resource: Resource,
    depth = 0,
  ): { draft: HostDraft; parentGuestId?: string } | undefined => {
    if (depth > 2) return undefined;
    const parentId = clean(resource.parentId);
    if (parentId) {
      const direct = drafts.get(parentId);
      if (direct) return { draft: direct };
      const aliased = draftsByAlias.get(parentId);
      if (aliased) return { draft: aliased };
      // Follow through a coalesced VM/LXC guest (hosting Docker containers) or an
      // agent-linked Kubernetes node whose own parent is the cluster draft.
      const parentResource = byId.get(parentId);
      if (parentResource) {
        if (
          (resource.type === 'app-container' || resource.type === 'docker-service') &&
          (parentResource.type === 'vm' || SYSTEM_CONTAINER_TYPES.has(parentResource.type))
        ) {
          const ancestor = owningDraft(parentResource, depth + 1);
          if (ancestor) return { draft: ancestor.draft, parentGuestId: parentResource.id };
        }
        if (parentResource.type === 'agent' || parentResource.type === 'k8s-node') {
          const ancestor = owningDraft(parentResource, depth + 1);
          if (ancestor) return ancestor;
        }
      }
    }
    const parentName = clean(resource.parentName).toLowerCase();
    if (parentName) {
      const named = draftsByName.get(parentName);
      if (named) return { draft: named };
    }
    // Unparented Docker Swarm services attach to the manager that reported them,
    // else to a host of their Swarm (or the sole Docker host when only one exists).
    if (resource.type === 'docker-service') {
      const cluster = clean(resource.clusterId);
      const dockerDrafts = [...drafts.values()].filter(
        (candidate) =>
          candidate.host.platform === 'docker' ||
          candidate.resource.sources?.includes('docker') ||
          Boolean(candidate.resource.docker),
      );
      const reporter = clean(resource.docker?.hostSourceId);
      if (reporter) {
        const matched = dockerDrafts.find(
          (c) => clean(c.resource.docker?.hostSourceId) === reporter,
        );
        if (matched) return { draft: matched };
      }
      if (cluster) {
        const matched = dockerDrafts.find((c) => clean(c.resource.clusterId) === cluster);
        if (matched) return { draft: matched };
      }
      if (dockerDrafts.length === 1) return { draft: dockerDrafts[0] };
    }
    return undefined;
  };
  const owningDiskDraft = (resource: Resource): HostDraft | undefined => {
    const direct = owningDraft(resource);
    if (direct) return direct.draft;
    const parent = resource.parentId ? byId.get(resource.parentId) : undefined;
    return parent && POOL_TYPES.has(parent.type) ? owningDraft(parent)?.draft : undefined;
  };

  const sharedPools: Resource[] = [];
  const checks: MapItem[] = [];
  for (const resource of resources) {
    if (drafts.has(resource.id)) continue;
    if (resource.type === 'network-endpoint') {
      const checkKind = normalizeAvailabilityTargetKind(resource.availability?.targetKind);
      checks.push({
        ...toItem(
          resource,
          'Check',
          attachments,
          snapshot,
          undefined,
          undefined,
          networks.bridgedResourceIds.has(resource.id),
        ),
        ...(checkKind ? { checkKind } : {}),
      });
      continue;
    }
    if (resource.type === 'physical_disk') {
      const diskHost = owningDiskDraft(resource);
      if (diskHost) diskHost.disks.push(resource);
      continue;
    }
    const owner = owningDraft(resource);
    if (owner) {
      placeChild(
        owner.draft,
        resource,
        attachments,
        podExposures,
        snapshot,
        networks.bridgedResourceIds.has(resource.id),
        owner.parentGuestId,
      );
      continue;
    }
    if (!resource.parentId && POOL_TYPES.has(resource.type)) sharedPools.push(resource);
  }

  const groups = new Map<string, MapGroup>();
  const looseHosts: MapHost[] = [];
  const hostGroup = new Map<string, MapGroup>();
  for (const draft of drafts.values()) {
    const host = draft.host;
    const diskMeta = summarizeHostDisks(draft.disks);
    if (diskMeta.diskSummary) host.diskSummary = diskMeta.diskSummary;
    if (
      diskMeta.diskMaxTempC !== undefined &&
      !isUnreachableOrOffline(draft.resource, host.health)
    ) {
      host.diskMaxTempC = diskMeta.diskMaxTempC;
    }
    if (diskMeta.unhealthyDiskCount !== undefined) {
      host.unhealthyDiskCount = diskMeta.unhealthyDiskCount;
      // The host is drawn with a disk warning, so it must be counted, coloured
      // and kept by the attention filter as one that needs attention.
      if (!isProblem(host.health) && host.health !== 'off') host.health = 'attention';
    }
    host.sections = [...draft.sections.values()]
      .map((section) => ({
        ...section,
        items: [...section.items].sort(byName),
      }))
      .sort(
        (a, b) => SECTION_RANK(a.key) - SECTION_RANK(b.key) || collator.compare(a.label, b.label),
      );
    host.pools.sort(byName);
    const hostAttention = collectResourceAttention(
      draft.resource,
      host.health,
      alertsFor,
      host.pools,
    );
    if (hostAttention.alertSummary) {
      host.hasActiveAlert = true;
      host.alertSummary = hostAttention.alertSummary;
    }
    if (hostAttention.hasCollectionError) host.hasCollectionError = true;
    if (hostAttention.attentionReasons) host.attentionReasons = hostAttention.attentionReasons;
    if (hostAttention.attentionPill) host.attentionPill = hostAttention.attentionPill;
    const key = groupKeyFor(draft.resource, host.platform);
    if (!key) {
      looseHosts.push(host);
      continue;
    }
    let group = groups.get(key);
    if (!group) {
      group = {
        id: `map:group:${key}`,
        name: clean(draft.resource.clusterId),
        // A Swarm's hosts are machines when each also runs a host agent.
        typeLabel: key.startsWith('docker:')
          ? 'Swarm'
          : (GROUP_TYPE_LABEL[host.platform] ?? 'Cluster'),
        platform: host.platform,
        hosts: [],
        pools: [],
      };
      groups.set(key, group);
    }
    group.hosts.push(host);
    hostGroup.set(host.id, group);
  }

  // Shared storage belongs to the cluster that reports it. Proxmox names the
  // connection, vSphere names the hosts that mount it; anything else stays in
  // its own card rather than being guessed into a cluster.
  const unplacedPools: MapPool[] = [];
  const vmwareHostsByName = new Map<string, MapHost | null>();
  for (const draft of drafts.values()) {
    if (draft.host.platform !== 'vmware') continue;
    const name = clean(draft.resource.name).toLowerCase();
    vmwareHostsByName.set(name, vmwareHostsByName.has(name) ? null : draft.host);
  }
  const proxmoxGroupByInstance = new Map<string, MapGroup | null>();
  for (const draft of drafts.values()) {
    if (draft.host.platform !== 'proxmox') continue;
    const grp = hostGroup.get(draft.host.id);
    const inst = clean(draft.resource.proxmox?.instance).toLowerCase();
    if (!grp || !inst) continue;
    const prev = proxmoxGroupByInstance.get(inst);
    proxmoxGroupByInstance.set(inst, prev === undefined || prev === grp ? grp : null);
  }
  for (const resource of sharedPools) {
    const pool = toPool(resource, snapshot);
    let target: MapGroup | undefined;
    if (resource.platformType === 'proxmox-pve') {
      const clusterKey = clean(resource.clusterId) || clean(resource.proxmox?.clusterName);
      const instanceKey = clean(resource.proxmox?.instance);
      target =
        (clusterKey ? groups.get(`proxmox:${clusterKey}`) : undefined) ??
        (instanceKey ? groups.get(`proxmox:${instanceKey}`) : undefined) ??
        (instanceKey
          ? (proxmoxGroupByInstance.get(instanceKey.toLowerCase()) ?? undefined)
          : undefined);
      // Proxmox names the nodes the storage is set up on, by node name. A
      // name two of the cluster's hosts answer to points at neither.
      const byName = new Map<string, MapHost | null>();
      for (const host of target?.hosts ?? []) {
        const own = drafts.get(host.id)?.resource;
        const names = new Set(
          [host.name, own?.name, own?.proxmox?.nodeName]
            .map((name) => clean(name).toLowerCase())
            .filter(Boolean),
        );
        for (const name of names) {
          const known = byName.get(name);
          byName.set(name, known === undefined || known === host ? host : null);
        }
      }
      const hostIds = [
        ...new Set(
          (resource.storage?.nodes ?? [])
            .map((node) => byName.get(clean(node).toLowerCase())?.id)
            .filter((id): id is string => Boolean(id)),
        ),
      ];
      if (hostIds.length > 0) pool.hostIds = hostIds;
    } else if (resource.platformType === 'vmware-vsphere') {
      const mounted = (resource.storage?.nodes ?? []).map((node) =>
        vmwareHostsByName.get(clean(node).toLowerCase()),
      );
      const owners = new Set(mounted.map((host) => (host ? hostGroup.get(host.id) : undefined)));
      if (mounted.length > 0 && owners.size === 1) target = [...owners][0];
      const hostIds = [
        ...new Set(mounted.map((host) => host?.id).filter((id): id is string => Boolean(id))),
      ];
      if (target && hostIds.length > 0) pool.hostIds = hostIds;
    }
    if (target) target.pools.push(pool);
    else unplacedPools.push(pool);
  }

  const blocks: MapBlock[] = [];
  for (const group of groups.values()) {
    group.hosts.sort(byName);
    group.pools.sort(byName);
    blocks.push({ kind: 'group', group });
  }
  for (const host of looseHosts) blocks.push({ kind: 'host', host });

  const blockPlatform = (block: MapBlock) =>
    block.kind === 'group' ? block.group.platform : block.host.platform;
  const blockName = (block: MapBlock) =>
    block.kind === 'group' ? block.group.name : block.host.name;
  blocks.sort(
    (a, b) =>
      PLATFORM_ORDER.indexOf(blockPlatform(a)) - PLATFORM_ORDER.indexOf(blockPlatform(b)) ||
      (a.kind === b.kind ? 0 : a.kind === 'group' ? -1 : 1) ||
      collator.compare(blockName(a), blockName(b)),
  );

  if (unplacedPools.length > 0) {
    const pools = unplacedPools.sort(byName);
    blocks.push({
      kind: 'host',
      host: {
        id: SHARED_STORAGE_HOST_ID,
        isResource: false,
        name: 'Shared storage',
        platform: 'storage',
        typeLabel: HOST_TYPE_LABEL.storage,
        health: worstHealth(pools.map((pool) => pool.health)),
        status: '',
        sections: [],
        pools,
        ownSegmentIds: [],
      },
    });
  }
  if (checks.length > 0) {
    checks.sort(byName);
    blocks.push({
      kind: 'host',
      host: {
        id: CHECKS_HOST_ID,
        isResource: false,
        name: 'Availability checks',
        platform: 'checks',
        typeLabel: HOST_TYPE_LABEL.checks,
        health: worstHealth(checks.map((check) => check.health)),
        status: '',
        sections: [{ key: 'checks', label: 'Endpoints', items: checks }],
        pools: [],
        ownSegmentIds: [],
      },
    });
  }

  return summarize(
    blocks,
    networks.segments,
    ownedConnections(resources, attachments),
    latestSampleAtMs,
    liveSamplesExpired,
  );
}

// A gateway or resolver address that exactly one thing on the map answers on
// is that thing. Held by none, or by several, it stays a bare address.
function ownedConnections(
  resources: readonly Resource[],
  attachments: Attachments,
): MapConnections {
  const connections = resolveMapConnections(resources);
  const byId = new Map(resources.map((resource) => [resource.id, resource] as const));
  const owners = new Map<string, Set<string>>();
  for (const [id, attached] of attachments) {
    if (byId.get(id)?.type === 'k8s-node') continue;
    for (const { address } of attached) {
      if (!address) continue;
      const ids = owners.get(address) ?? new Set<string>();
      ids.add(id);
      owners.set(address, ids);
    }
  }
  const resolveOwnerId = (
    address: string,
    preferredCheckKind: 'router' | 'dns',
  ): string | undefined => {
    const ids = owners.get(address);
    if (!ids || ids.size === 0) return undefined;
    if (ids.size === 1) return [...ids][0];
    const all = [...ids];
    const nonChecks = all.filter((id) => byId.get(id)?.type !== 'network-endpoint');
    if (nonChecks.length === 1) return nonChecks[0];
    if (nonChecks.length === 0) {
      const preferredChecks = all.filter(
        (id) => clean(byId.get(id)?.availability?.targetKind).toLowerCase() === preferredCheckKind,
      );
      if (preferredChecks.length === 1) return preferredChecks[0];
    }
    return undefined;
  };
  const own = <T extends { address: string }>(
    entry: T,
    preferredCheckKind: 'router' | 'dns',
  ): T & { resourceId?: string } => {
    const resourceId = resolveOwnerId(entry.address, preferredCheckKind);
    return resourceId ? { ...entry, resourceId } : entry;
  };
  return {
    links: connections.links,
    gateways: connections.gateways.map((entry) => own(entry, 'router')),
    // A router is often the resolver too. The same address is the same box.
    resolvers: connections.resolvers
      .map((entry) => own(entry, 'dns'))
      .map((resolver) => {
        const gateway = connections.gateways.findIndex(
          (entry) => entry.address === resolver.address,
        );
        return gateway >= 0 ? { ...resolver, gateway } : resolver;
      }),
  };
}

const HEALTH_RANK: Record<MapHealth, number> = {
  critical: 5,
  attention: 4,
  stale: 3,
  unknown: 2,
  off: 1,
  ok: 0,
};

function worstHealth(values: readonly MapHealth[]): MapHealth {
  let worst: MapHealth = 'ok';
  for (const value of values) if (HEALTH_RANK[value] > HEALTH_RANK[worst]) worst = value;
  return worst;
}

const blockHosts = (block: MapBlock): MapHost[] =>
  block.kind === 'group' ? block.group.hosts : [block.host];

function summarize(
  blocks: MapBlock[],
  segments: MapSegment[],
  connections: MapConnections,
  latestSampleAtMs?: number,
  liveSamplesExpired?: boolean,
): InfrastructureMapModel {
  const counts = new Map<string, number>();
  const add = (key: string, by: number) => counts.set(key, (counts.get(key) ?? 0) + by);
  let attentionCount = 0;

  for (const block of blocks) {
    if (block.kind === 'group') {
      add('pools', block.group.pools.length);
      attentionCount += block.group.pools.filter((pool) => isProblem(pool.health)).length;
    }
    for (const host of blockHosts(block)) {
      if (host.isResource) {
        // Probed Docker-inside-LXC hosts are merged into their Proxmox guest
        // tile on the diagram, so do not double-count them in attentionCount.
        if (!host.insideGuestId) {
          add('hosts', 1);
          if (isProblem(host.health)) attentionCount += 1;
        }
      }
      add('pools', host.pools.length);
      attentionCount += host.pools.filter((pool) => isProblem(pool.health)).length;
      for (const section of host.sections) {
        const key = section.key.startsWith('ns:') ? 'pods' : section.key;
        add(key, section.items.length);
        attentionCount += section.items.filter((item) => isProblem(item.health)).length;
      }
    }
  }

  const TOTAL_LABELS: Array<[string, string, string]> = [
    ['hosts', 'Hosts', 'Host'],
    ['vms', 'VMs', 'VM'],
    ['lxcs', 'LXCs', 'LXC'],
    ['containers', 'Containers', 'Container'],
    ['pods', 'Pods', 'Pod'],
    ['pools', 'Storage', 'Storage'],
    ['checks', 'Checks', 'Check'],
  ];
  const totals = TOTAL_LABELS.map(([key, label, singular]) => ({
    key,
    label,
    singular,
    count: counts.get(key) ?? 0,
  })).filter((total) => total.count > 0);

  return {
    blocks,
    segments,
    connections,
    totals,
    attentionCount,
    isEmpty: blocks.length === 0,
    ...(latestSampleAtMs !== undefined ? { latestSampleAtMs } : {}),
    ...(liveSamplesExpired ? { liveSamplesExpired: true } : {}),
  };
}

/**
 * The same map with every name replaced by what the thing is, for an image
 * that can be posted without publishing hostnames. Versions, sizes, counts
 * and health stay: they are what makes the picture worth sharing.
 */
export function anonymizeInfrastructureMapModel(
  model: InfrastructureMapModel,
): InfrastructureMapModel {
  const counters = new Map<string, number>();
  const next = (label: string): string => {
    const count = (counters.get(label) ?? 0) + 1;
    counters.set(label, count);
    return `${label} ${count}`;
  };
  // One resource keeps one stand-in name wherever it is drawn.
  const names = new Map<string, string>();
  const nameFor = (id: string, label: string): string => {
    let name = names.get(id);
    if (!name) {
      name = next(label);
      names.set(id, name);
    }
    return name;
  };
  // Preserve same-name absorption for uncatalogued Docker-in-guest containers
  // across Hide names so anonymization never alters the map's topology.
  const originalGuestNameById = new Map<string, string>();
  for (const block of model.blocks) {
    const hosts = block.kind === 'host' ? [block.host] : block.group.hosts;
    for (const host of hosts) {
      if (!host.isResource) continue;
      for (const section of host.sections) {
        for (const item of section.items) {
          originalGuestNameById.set(item.id, item.name.trim().toLowerCase());
        }
      }
    }
  }
  // Pools that share a name share a stand-in. The map draws a cluster's
  // `local` on every node as one tile, and it has to stay one tile with the
  // names hidden, or the image shows a different estate from the page.
  const anonymizePools = (pools: MapPool[]): MapPool[] =>
    pools.map(({ attentionReasons, ...pool }) => {
      const sanitized = anonymizeAttentionSummary(pool.health, attentionReasons, undefined);
      return {
        ...pool,
        ...(sanitized.attentionReasons?.length
          ? { attentionReasons: sanitized.attentionReasons }
          : {}),
        name: nameFor(`pool-name:${pool.name}`, 'Pool'),
      };
    });
  const anonymizeAcceleratorToken = (token: string): string => {
    const lower = clean(token).toLowerCase();
    if (!lower) return 'GPU';
    if (lower.includes('tpu') || lower.includes('coral') || lower.includes('hailo')) return 'TPU';
    if (lower.includes('npu')) return 'NPU';
    if (lower.includes('igpu') || lower.includes('quicksync') || lower.includes('qsv'))
      return 'iGPU';
    if (lower.includes('pcie') || lower.includes('usb') || lower.includes('passthrough')) {
      return 'PCIe';
    }
    return 'GPU';
  };
  const anonymizeItems = (items: MapItem[], enclosingGuestName?: string): MapItem[] =>
    items.map(
      ({
        address: _address,
        dockerNetworks: _dockerNetworks,
        ingressHosts: _ingressHosts,
        composeProject: _composeProject,
        vmid: _vmid,
        accelerators,
        attentionReasons,
        attentionPill,
        ...item
      }) => {
        const redactedAccelerators = accelerators?.length
          ? [...new Set(accelerators.map(anonymizeAcceleratorToken))]
          : undefined;
        const matchesGuestName =
          item.matchesGuestName ||
          (!item.app &&
            Boolean(enclosingGuestName) &&
            item.name.trim().toLowerCase() === enclosingGuestName);
        return {
          ...item,
          ...(matchesGuestName ? { matchesGuestName: true } : {}),
          ...(redactedAccelerators ? { accelerators: redactedAccelerators } : {}),
          ...anonymizeAttentionSummary(item.health, attentionReasons, attentionPill),
          // A well-known app keeps its own name: it says what runs here and
          // gives nothing away about the estate.
          name: item.app
            ? item.app.label
            : nameFor(
                item.id,
                (item.checkKind && CHECK_STAND_IN[item.checkKind]) || itemStandIn(item.typeLabel),
              ),
        };
      },
    );
  const anonymizeHost = ({
    address: _address,
    attentionReasons,
    attentionPill,
    ...host
  }: MapHost): MapHost => {
    const enclosingGuestName = host.insideGuestId
      ? originalGuestNameById.get(host.insideGuestId)
      : undefined;
    return {
      ...host,
      ...anonymizeAttentionSummary(host.health, attentionReasons, attentionPill),
      // A redacted host has at most one generic reason for all alerts.
      ...(host.alertSummary
        ? { alertSummary: { count: host.alertSummary.count, reasonCount: 1 } }
        : {}),
      ...(host.gpuSummary
        ? { gpuSummary: /^\d+×\s+GPU$/i.test(host.gpuSummary) ? host.gpuSummary : 'GPU' }
        : {}),
      name: host.isResource ? nameFor(host.id, HOST_STAND_IN[host.platform]) : host.name,
      pools: anonymizePools(host.pools),
      sections: host.sections.map((section) => ({
        ...section,
        label: section.key.startsWith('ns:') ? next('Namespace') : section.label,
        items: anonymizeItems(section.items, enclosingGuestName),
      })),
    };
  };

  return {
    ...model,
    namesHidden: true,
    // A route's hostnames, estate-specific volume names, and a gateway's
    // address identify the estate. The connections and the counts stay: they
    // are the shape of it, not its names.
    connections: {
      links: model.connections.links.map(({ sensitiveDetail, detail, ...link }) => ({
        ...link,
        hosts: [],
        ...(!sensitiveDetail && detail ? { detail } : {}),
      })),
      gateways: model.connections.gateways.map((gateway) => ({ ...gateway, address: '' })),
      resolvers: model.connections.resolvers.map((resolver) => ({ ...resolver, address: '' })),
    },
    segments: model.segments.map((segment) => ({
      ...segment,
      label: segment.kind === 'other' ? segment.label : next('Network'),
      // A subnet, a cluster name or a bridge name says as much as the label.
      detail: undefined,
      bridge: undefined,
    })),
    blocks: model.blocks.map((block) =>
      block.kind === 'host'
        ? { kind: 'host', host: anonymizeHost(block.host) }
        : {
            kind: 'group',
            group: {
              ...block.group,
              name: next(block.group.typeLabel),
              hosts: block.group.hosts.map(anonymizeHost),
              pools: anonymizePools(block.group.pools),
            },
          },
    ),
  };
}
