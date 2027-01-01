import { resolveResourcePlatformType } from '@/utils/sourcePlatforms';
import { hasUnrelatedImpairedSourceFor } from '@/utils/resourceSourceHealth';
import { asTrimmedString } from '@/utils/stringUtils';
import { parseBackupTimestampMs } from '@/utils/backupTimestamp';
import { getServerNow } from '@/utils/relativeTimeClock';
import {
  getPlatformResourceStaleNotice,
  getResourceStaleness,
} from '@/features/platformPage/resourceStaleness';
import {
  compareStaleSourceItems,
  getSourceLastReadingMs,
  pickLongerReportedAge,
  resolveStaleSourceAge,
  type StaleSourceItem,
} from '@/features/platformPage/staleSourceSummary';
import {
  formatTrueNASStaleBadge,
  getTrueNASStaleCompactLabel,
  getTrueNASDatasetStateSummary,
  getTrueNASProviderSourceNotice,
  getTrueNASStaleNotice,
  isTrueNASSourceImpaired,
  type TrueNASStaleNotice,
  type TrueNASStaleNoticeKind,
} from '@/utils/truenasDatasetState';

export {
  formatTrueNASStaleBadge,
  getTrueNASStaleCompactLabel,
  getTrueNASStaleNotice,
  isTrueNASSourceImpaired,
  type TrueNASStaleNotice,
  type TrueNASStaleNoticeKind,
};
import type { MetricDisplayThresholds } from '@/utils/metricThresholds';
import {
  getPhysicalDiskHeatSummary,
  isPhysicalDiskRunningHot,
} from '@/features/storageBackups/diskTemperaturePresentation';
import type {
  Resource,
  ResourceIncident,
  ResourceTrueNASServiceMeta,
  ResourceTrueNASUnreadMeta,
  ResourceType,
} from '@/types/resource';
import type { RecoveryPoint } from '@/types/recovery';

export type TrueNASPageTabId =
  'overview' | 'storage' | 'services' | 'apps' | 'vms' | 'shares' | 'protection';
export type TrueNASAppStatusFilter = 'all' | 'running' | 'attention' | 'stopped';
export type TrueNASServiceStatusFilter = 'all' | 'running' | 'attention' | 'stopped' | 'disabled';
export type TrueNASVMStatusFilter = 'all' | 'running' | 'attention' | 'stopped';
export type TrueNASShareStatusFilter = 'all' | 'active' | 'attention' | 'disabled';
export type TrueNASIncidentSeverityFilter = 'all' | 'critical' | 'warning' | 'info';
export type TrueNASStorageStatusFilter = 'all' | 'healthy' | 'attention' | 'offline';
export type TrueNASStorageKindFilter = 'all' | 'volumes' | 'disks';
export type TrueNASProtectionStatusFilter =
  'all' | 'attention' | 'stale' | 'success' | 'warning' | 'failed' | 'running' | 'unknown';
export type TrueNASProtectionStatusBucket = Exclude<
  TrueNASProtectionStatusFilter,
  'all' | 'attention' | 'stale'
>;
export type TrueNASProtectionKind = 'snapshot' | 'replication' | 'other';

type TrueNASTabSpec = {
  id: TrueNASPageTabId;
  label: string;
  path: string;
};

// The Overview tab is intentionally narrow: appliance systems and active
// health signals. Native API inventory has first-class homes: Storage for
// pools, datasets, and disks; Services, Apps, VMs, and Shares for their TrueNAS
// API facets; and Protection for snapshots and replication over the canonical
// recovery points contract.
export const TRUENAS_TAB_SPECS: readonly TrueNASTabSpec[] = [
  { id: 'overview', label: 'Overview', path: '/truenas/overview' },
  { id: 'storage', label: 'Storage', path: '/truenas/storage' },
  { id: 'services', label: 'Services', path: '/truenas/services' },
  { id: 'apps', label: 'Apps', path: '/truenas/apps' },
  { id: 'vms', label: 'VMs', path: '/truenas/vms' },
  { id: 'shares', label: 'Shares', path: '/truenas/shares' },
  { id: 'protection', label: 'Protection', path: '/truenas/protection' },
] as const;

type TrueNASTabInventoryOptions = {
  hasProtectionInventory?: boolean;
  typeCounts?: Partial<Record<ResourceType, number>>;
};

const TRUENAS_RESOURCE_TYPES = new Set<ResourceType>([
  'agent',
  'vm',
  'app-container',
  'network-share',
  'storage',
  'pool',
  'dataset',
  'physical_disk',
]);

const isTrueNASPlatform = (resource: Resource): boolean =>
  resolveResourcePlatformType(resource) === 'truenas';

export type TrueNASPageModel = {
  resources: Resource[];
  systems: Resource[];
  pools: Resource[];
  datasets: Resource[];
  disks: Resource[];
  shares: Resource[];
  vms: Resource[];
  apps: Resource[];
  services: TrueNASServiceRow[];
  incidents: TrueNASIncidentRow[];
};

export type TrueNASServiceRow = {
  id: string;
  system: Resource;
  systemId: string;
  systemName: string;
  service: ResourceTrueNASServiceMeta;
};

export type TrueNASIncidentRow = {
  id: string;
  resource: Resource;
  resourceId: string;
  resourceName: string;
  resourceType: ResourceType;
  severity: string;
  severityBucket: Exclude<TrueNASIncidentSeverityFilter, 'all'>;
  code: string;
  source: string;
  summary: string;
  label: string;
  category: string;
  startedAt?: string;
  action: string;
  priority: number;
};

export type TrueNASSystemChildCounts = {
  pools: number;
  datasets: number;
  shares: number;
  vms: number;
  apps: number;
  disks: number;
  services: number;
};

type TrueNASStorageChildCounts = {
  datasets: number;
  shares: number;
  disks: number;
};

export type TrueNASStorageTopologyKind = 'pool' | 'dataset' | 'disk';

export type TrueNASStorageTopologyRow = {
  id: string;
  resource: Resource;
  kind: TrueNASStorageTopologyKind;
  depth: number;
  parentRowId?: string;
  counts: TrueNASStorageChildCounts;
};

const emptyTrueNASSystemChildCounts = (): TrueNASSystemChildCounts => ({
  pools: 0,
  datasets: 0,
  shares: 0,
  vms: 0,
  apps: 0,
  disks: 0,
  services: 0,
});

const emptyTrueNASStorageChildCounts = (): TrueNASStorageChildCounts => ({
  datasets: 0,
  shares: 0,
  disks: 0,
});

export function buildTrueNASPageModel(resources: Resource[]): TrueNASPageModel {
  const trueNasResources: Resource[] = [];
  const systems: Resource[] = [];
  const pools: Resource[] = [];
  const datasets: Resource[] = [];
  const disks: Resource[] = [];
  const shares: Resource[] = [];
  const vms: Resource[] = [];
  const apps: Resource[] = [];

  for (const resource of resources) {
    if (!isTrueNASPlatform(resource) || !TRUENAS_RESOURCE_TYPES.has(resource.type)) continue;
    trueNasResources.push(resource);
    if (resource.type === 'agent') systems.push(resource);
    else if (resource.type === 'physical_disk') disks.push(resource);
    else if (resource.type === 'network-share') shares.push(resource);
    else if (resource.type === 'vm') vms.push(resource);
    else if (resource.type === 'app-container') apps.push(resource);
    else if (isTrueNASPoolResource(resource)) pools.push(resource);
    else if (isTrueNASDatasetResource(resource)) datasets.push(resource);
  }

  return {
    resources: trueNasResources,
    systems,
    pools,
    datasets,
    disks,
    shares,
    vms,
    apps,
    services: buildTrueNASServiceRows(systems),
    incidents: buildTrueNASIncidentRows(trueNasResources),
  };
}

type TrueNASUnreadKind = ResourceTrueNASUnreadMeta['kind'];

const TRUENAS_UNREAD_KINDS_BY_TAB: Record<TrueNASPageTabId, readonly TrueNASUnreadKind[]> = {
  overview: [
    'boot-pool',
    'services',
    'apps',
    'vms',
    'smb-shares',
    'nfs-shares',
    'snapshots',
    'replication',
  ],
  storage: ['boot-pool'],
  services: ['services'],
  apps: ['apps'],
  vms: ['vms'],
  shares: ['smb-shares', 'nfs-shares'],
  protection: ['snapshots', 'replication'],
};

const TRUENAS_UNREAD_LABELS: Record<TrueNASUnreadKind, string> = {
  'boot-pool': 'boot pool details',
  services: 'services',
  apps: 'apps',
  vms: 'VMs',
  'smb-shares': 'SMB shares',
  'nfs-shares': 'NFS shares',
  snapshots: 'snapshots',
  replication: 'replication tasks',
};

export const isTrueNASTabUnread = (system: Resource, tab: TrueNASPageTabId): boolean =>
  (system.truenas?.unread ?? []).some(({ kind }) =>
    TRUENAS_UNREAD_KINDS_BY_TAB[tab].includes(kind),
  );

const joinWords = (words: readonly string[]): string =>
  words.length < 2 ? words.join('') : `${words.slice(0, -1).join(', ')} and ${words.at(-1)}`;

// One line per system naming what its latest poll could not read for a tab.
export const describeTrueNASUnread = (
  systems: readonly Resource[],
  tab: TrueNASPageTabId,
): string[] =>
  systems.flatMap((system) => {
    const unread = (system.truenas?.unread ?? []).filter(({ kind }) =>
      TRUENAS_UNREAD_KINDS_BY_TAB[tab].includes(kind),
    );
    if (unread.length === 0) return [];
    const labels = (items: typeof unread) =>
      joinWords(items.map(({ kind }) => TRUENAS_UNREAD_LABELS[kind]));
    const denied = unread.filter((item) => item.accessDenied);
    const cause =
      denied.length === 0
        ? ''
        : ` The account Pulse uses is not allowed to read ${
            denied.length === unread.length ? 'them' : labels(denied)
          }.`;
    return [`Pulse could not read ${labels(unread)} on ${resourceDisplayName(system)}.${cause}`];
  });

const hasTrueNASStorageInventory = (model: TrueNASPageModel): boolean =>
  model.pools.length > 0 || model.datasets.length > 0 || model.disks.length > 0;

const hasTrueNASTabInventory = (
  model: TrueNASPageModel,
  tab: TrueNASPageTabId,
  options: TrueNASTabInventoryOptions = {},
): boolean => {
  // A list that could not be read keeps its tab, which says so.
  if (model.systems.some((system) => isTrueNASTabUnread(system, tab))) return true;
  const hasType = (...types: ResourceType[]) =>
    types.some((type) => (options.typeCounts?.[type] ?? 0) > 0);
  switch (tab) {
    case 'overview':
      return true;
    case 'storage':
      return hasTrueNASStorageInventory(model) || hasType('storage', 'physical_disk');
    case 'services':
      return model.services.length > 0;
    case 'apps':
      return model.apps.length > 0 || hasType('app-container');
    case 'vms':
      return model.vms.length > 0 || hasType('vm');
    case 'shares':
      return model.shares.length > 0 || hasType('network-share');
    case 'protection':
      // Protection is a first-class TrueNAS workflow. Keep the route visible
      // once a system exists so the page can defer the recovery inventory
      // request until the operator opens it without creating a discovery
      // request on every other TrueNAS tab.
      return model.systems.length > 0 || Boolean(options.hasProtectionInventory);
  }
};

export const getTrueNASPageTabSpecs = (
  model: TrueNASPageModel,
  options: TrueNASTabInventoryOptions = {},
): readonly TrueNASTabSpec[] =>
  TRUENAS_TAB_SPECS.filter((tab) => hasTrueNASTabInventory(model, tab.id, options));

const isTrueNASPoolResource = (resource: Resource): boolean =>
  resource.type === 'pool' || resource.storage?.topology === 'pool';

const isTrueNASDatasetResource = (resource: Resource): boolean =>
  resource.type === 'dataset' || resource.storage?.topology === 'dataset';

const normalizeTrueNASStoragePath = (value?: string | null): string => {
  const trimmed = asTrimmedString(value);
  if (!trimmed) return '';
  return trimmed
    .replace(/^\/mnt\//i, '')
    .replace(/^\/+/, '')
    .replace(/\/+$/, '')
    .toLowerCase();
};

const firstTrueNASStoragePathSegment = (value?: string | null): string => {
  const normalized = normalizeTrueNASStoragePath(value);
  return normalized.split('/').filter(Boolean)[0] ?? '';
};

const normalizedPathSet = (values: readonly (string | undefined | null)[]): Set<string> =>
  new Set(values.map(normalizeTrueNASStoragePath).filter(Boolean));

const trueNASPoolAliases = (resource: Resource): Set<string> =>
  normalizedPathSet([
    resource.storage?.pool,
    resource.storage?.path,
    resource.name,
    resource.displayName,
  ]);

const trueNASDatasetAliases = (resource: Resource): Set<string> =>
  normalizedPathSet([resource.storage?.path, resource.name, resource.displayName]);

const trueNASResourceDatasetAliases = (resource: Resource): Set<string> =>
  normalizedPathSet([
    resource.truenas?.share?.dataset,
    resource.truenas?.share?.path,
    resource.storage?.path,
    resource.name,
    resource.displayName,
  ]);

const findParentInChain = (
  resource: Resource,
  resourceById: Map<string, Resource>,
  match: (parentId: string, parent: Resource | undefined) => 'hit' | 'stop' | 'continue',
): string => {
  let parentId = asTrimmedString(resource.parentId);
  const visited = new Set<string>();
  while (parentId && !visited.has(parentId)) {
    const parent = resourceById.get(parentId);
    const verdict = match(parentId, parent);
    if (verdict === 'hit') return parentId;
    if (verdict === 'stop') return '';
    visited.add(parentId);
    parentId = asTrimmedString(parent?.parentId);
  }
  return '';
};

// Pool, dataset and disk names, and TrueNAS alert IDs, repeat across systems.
// Resolves to the system a resource belongs to: the one its parents lead to, the
// only one there is, or the one it names. A disk that a Pulse agent reports too
// has the agent's machine as its parent, which is not a TrueNAS system here.
// '' when nothing says.
const createTrueNASSystemIdResolver = (
  resources: readonly Resource[],
): ((resource: Resource) => string) => {
  const resourceById = new Map(resources.map((resource) => [resource.id, resource]));
  const systems = resources.filter((resource) => resource.type === 'agent');
  const namesOf = (resource: Resource, ...more: (string | undefined)[]): string[] =>
    [resource.truenas?.hostname, resource.identity?.hostname, ...more]
      .map((name) => normalize(name))
      .filter(Boolean);
  return (resource) => {
    if (resource.type === 'agent') return resource.id;
    const byParent = findParentInChain(resource, resourceById, (_id, parent) =>
      parent?.type === 'agent' ? 'hit' : 'continue',
    );
    if (byParent) return byParent;
    if (systems.length === 1) return systems[0]!.id;
    const names = new Set(namesOf(resource, resource.parentName));
    const named = systems.filter((system) =>
      namesOf(system, system.name, system.displayName).some((name) => names.has(name)),
    );
    return named.length === 1 ? named[0]!.id : '';
  };
};

const inferTrueNASPoolName = (resource: Resource): string =>
  normalizeTrueNASStoragePath(resource.physicalDisk?.storageGroup) ||
  firstTrueNASStoragePathSegment(resource.truenas?.share?.dataset) ||
  firstTrueNASStoragePathSegment(resource.truenas?.share?.path) ||
  normalizeTrueNASStoragePath(resource.storage?.pool) ||
  firstTrueNASStoragePathSegment(resource.storage?.path) ||
  firstTrueNASStoragePathSegment(resource.name) ||
  firstTrueNASStoragePathSegment(resource.displayName);

const pathContainsOrDescendsFrom = (candidate: string, ancestor: string): boolean =>
  Boolean(
    candidate && ancestor && (candidate === ancestor || candidate.startsWith(`${ancestor}/`)),
  );

export function buildTrueNASSystemChildCounts(
  resources: Resource[],
  systems: Resource[],
): Map<string, TrueNASSystemChildCounts> {
  const countsBySystem = new Map<string, TrueNASSystemChildCounts>();
  for (const system of systems) {
    countsBySystem.set(system.id, emptyTrueNASSystemChildCounts());
  }
  if (systems.length === 0) return countsBySystem;

  const systemIds = new Set(systems.map((system) => system.id));
  const resourceById = new Map(resources.map((resource) => [resource.id, resource]));
  const fallbackSystemId = systems.length === 1 ? asTrimmedString(systems[0]?.id) : '';

  const owningSystemId = (resource: Resource): string =>
    findParentInChain(resource, resourceById, (parentId) =>
      systemIds.has(parentId) ? 'hit' : 'continue',
    ) || (fallbackSystemId && resource.id !== fallbackSystemId ? fallbackSystemId : '');

  for (const resource of resources) {
    if (resource.type === 'agent') continue;
    const systemId = owningSystemId(resource);
    if (!systemId) continue;
    const counts = countsBySystem.get(systemId);
    if (!counts) continue;

    if (isTrueNASPoolResource(resource)) counts.pools += 1;
    else if (isTrueNASDatasetResource(resource)) counts.datasets += 1;
    else if (resource.type === 'network-share') counts.shares += 1;
    else if (resource.type === 'vm') counts.vms += 1;
    else if (resource.type === 'app-container') counts.apps += 1;
    else if (resource.type === 'physical_disk') counts.disks += 1;
  }

  for (const system of systems) {
    const counts = countsBySystem.get(system.id);
    if (!counts) continue;
    counts.services = system.truenas?.services?.length ?? 0;
  }

  return countsBySystem;
}

export function buildTrueNASStorageChildCounts(
  resources: Resource[],
): Map<string, TrueNASStorageChildCounts> {
  const countsByStorage = new Map<string, TrueNASStorageChildCounts>();
  const trueNasResources = resources.filter(isTrueNASPlatform);
  const resourceById = new Map(trueNasResources.map((resource) => [resource.id, resource]));
  const storageResources = trueNasResources.filter(
    (resource) => isTrueNASPoolResource(resource) || isTrueNASDatasetResource(resource),
  );

  for (const storage of storageResources) {
    countsByStorage.set(storage.id, emptyTrueNASStorageChildCounts());
  }

  const hasAncestor = (resource: Resource, ancestorId: string): boolean =>
    Boolean(
      findParentInChain(resource, resourceById, (parentId) =>
        parentId === ancestorId ? 'hit' : 'continue',
      ),
    );

  const systemIdOf = createTrueNASSystemIdResolver(trueNasResources);
  const hasInferredStorageRelationship = (resource: Resource, storage: Resource): boolean => {
    const systemId = systemIdOf(resource);
    const storageSystemId = systemIdOf(storage);
    if (systemId && storageSystemId && systemId !== storageSystemId) return false;
    if (isTrueNASPoolResource(storage)) {
      const poolName = inferTrueNASPoolName(resource);
      return poolName ? trueNASPoolAliases(storage).has(poolName) : false;
    }
    if (!isTrueNASDatasetResource(storage)) return false;
    const datasetAliases = trueNASDatasetAliases(storage);
    const resourceAliases = trueNASResourceDatasetAliases(resource);
    for (const datasetAlias of datasetAliases) {
      for (const resourceAlias of resourceAliases) {
        if (pathContainsOrDescendsFrom(resourceAlias, datasetAlias)) return true;
      }
    }
    return false;
  };

  for (const storage of storageResources) {
    const counts = countsByStorage.get(storage.id);
    if (!counts) continue;
    for (const resource of trueNasResources) {
      if (
        resource.id === storage.id ||
        (!hasAncestor(resource, storage.id) && !hasInferredStorageRelationship(resource, storage))
      ) {
        continue;
      }
      if (isTrueNASDatasetResource(resource)) {
        counts.datasets += 1;
      } else if (resource.type === 'network-share') {
        counts.shares += 1;
      } else if (resource.type === 'physical_disk') {
        counts.disks += 1;
      }
    }
  }

  return countsByStorage;
}

export function buildTrueNASStorageTopologyRows(
  resources: Resource[],
  resolveDiskTemperatureThresholds?: TrueNASDiskTemperatureThresholdResolver,
): TrueNASStorageTopologyRow[] {
  const compareStorageResources = (left: Resource, right: Resource): number =>
    compareStorageResourcesByStatus(left, right, resolveDiskTemperatureThresholds);
  const storageResources = resources.filter(
    (resource) =>
      isTrueNASPlatform(resource) &&
      (isTrueNASPoolResource(resource) ||
        isTrueNASDatasetResource(resource) ||
        resource.type === 'physical_disk'),
  );
  const resourceById = new Map(storageResources.map((resource) => [resource.id, resource]));
  const countsByStorage = buildTrueNASStorageChildCounts(resources);
  const pools = storageResources.filter(isTrueNASPoolResource).sort(compareStorageResources);
  const datasets = storageResources.filter(isTrueNASDatasetResource).sort(compareStorageResources);
  const disks = storageResources
    .filter((resource) => resource.type === 'physical_disk')
    .sort(compareStorageResources);

  const systemIdOf = createTrueNASSystemIdResolver(resources);
  const mayShareSystem = (left: Resource, right: Resource): boolean => {
    const leftId = systemIdOf(left);
    const rightId = systemIdOf(right);
    return !leftId || !rightId || leftId === rightId;
  };

  const owningPoolId = (resource: Resource): string => {
    const direct = findParentInChain(resource, resourceById, (_id, parent) =>
      parent && isTrueNASPoolResource(parent) ? 'hit' : 'continue',
    );
    if (direct) return direct;
    const poolName = inferTrueNASPoolName(resource);
    if (poolName) {
      const inferredPool = pools.find(
        (pool) => trueNASPoolAliases(pool).has(poolName) && mayShareSystem(pool, resource),
      );
      if (inferredPool) return inferredPool.id;
    }
    if (
      pools.length === 1 &&
      !isTrueNASPoolResource(resource) &&
      mayShareSystem(pools[0]!, resource)
    )
      return pools[0]!.id;
    return '';
  };

  const owningDatasetId = (resource: Resource): string => {
    const direct = findParentInChain(resource, resourceById, (_id, parent) =>
      parent && isTrueNASDatasetResource(parent)
        ? 'hit'
        : parent && isTrueNASPoolResource(parent)
          ? 'stop'
          : 'continue',
    );
    if (direct) return direct;

    const resourceAliases = trueNASDatasetAliases(resource);
    const resourcePoolId = owningPoolId(resource);
    let bestMatch: { id: string; length: number } | undefined;
    for (const candidate of datasets) {
      if (candidate.id === resource.id || !mayShareSystem(candidate, resource)) continue;
      const candidatePoolId = owningPoolId(candidate);
      if (resourcePoolId && candidatePoolId && resourcePoolId !== candidatePoolId) continue;

      for (const candidateAlias of trueNASDatasetAliases(candidate)) {
        for (const resourceAlias of resourceAliases) {
          if (
            resourceAlias !== candidateAlias &&
            pathContainsOrDescendsFrom(resourceAlias, candidateAlias) &&
            candidateAlias.length > (bestMatch?.length ?? 0)
          ) {
            bestMatch = { id: candidate.id, length: candidateAlias.length };
          }
        }
      }
    }
    return bestMatch?.id ?? '';
  };

  const rootDatasetsByPool = new Map<string, Resource[]>();
  const childDatasetsByDataset = new Map<string, Resource[]>();
  const rootDatasets: Resource[] = [];
  for (const dataset of datasets) {
    const datasetParentId = owningDatasetId(dataset);
    if (datasetParentId) {
      const children = childDatasetsByDataset.get(datasetParentId) ?? [];
      children.push(dataset);
      childDatasetsByDataset.set(datasetParentId, children);
      continue;
    }

    const poolId = owningPoolId(dataset);
    if (poolId) {
      const roots = rootDatasetsByPool.get(poolId) ?? [];
      roots.push(dataset);
      rootDatasetsByPool.set(poolId, roots);
      continue;
    }

    rootDatasets.push(dataset);
  }

  const rows: TrueNASStorageTopologyRow[] = [];
  const emitted = new Set<string>();
  const appendRow = (
    resource: Resource,
    kind: TrueNASStorageTopologyKind,
    depth: number,
    parentRowId?: string,
  ) => {
    emitted.add(resource.id);
    rows.push({
      id: `${kind}:${resource.id}`,
      resource,
      kind,
      depth,
      parentRowId,
      counts: countsByStorage.get(resource.id) ?? emptyTrueNASStorageChildCounts(),
    });
  };

  const appendDatasetTree = (
    dataset: Resource,
    depth: number,
    parentRowId: string | undefined,
    visiting = new Set<string>(),
  ) => {
    if (emitted.has(dataset.id) || visiting.has(dataset.id)) return;
    visiting.add(dataset.id);
    const datasetRowId = `dataset:${dataset.id}`;
    appendRow(dataset, 'dataset', depth, parentRowId);
    for (const child of childDatasetsByDataset.get(dataset.id) ?? []) {
      appendDatasetTree(child, depth + 1, datasetRowId, visiting);
    }
    visiting.delete(dataset.id);
  };

  for (const pool of pools) {
    const poolRowId = `pool:${pool.id}`;
    appendRow(pool, 'pool', 0);
    for (const dataset of rootDatasetsByPool.get(pool.id) ?? []) {
      appendDatasetTree(dataset, 1, poolRowId);
    }
    for (const disk of disks) {
      if (owningPoolId(disk) === pool.id) appendRow(disk, 'disk', 1, poolRowId);
    }
  }

  for (const dataset of rootDatasets) appendDatasetTree(dataset, 0, undefined);
  for (const dataset of datasets) {
    if (!emitted.has(dataset.id)) appendDatasetTree(dataset, 0, undefined);
  }
  for (const disk of disks) {
    if (!emitted.has(disk.id)) appendRow(disk, 'disk', 0);
  }

  return rows;
}

function filterTrueNASStorageTopologyRow(
  row: TrueNASStorageTopologyRow,
  search: string,
  status: TrueNASStorageStatusFilter,
  resolveDiskTemperatureThresholds?: TrueNASDiskTemperatureThresholdResolver,
): boolean {
  if (
    status !== 'all' &&
    mapTrueNASStorageStatus(row.resource, resolveDiskTemperatureThresholds) !== status
  ) {
    return false;
  }
  if (!search.trim()) return true;
  if (row.kind.includes(search.trim().toLowerCase())) return true;
  return matchesTrueNASStorageSearch(row.resource, search);
}

export function countTrueNASStorageTopologyMatches(
  rows: readonly TrueNASStorageTopologyRow[],
  search: string,
  status: TrueNASStorageStatusFilter,
  resolveDiskTemperatureThresholds?: TrueNASDiskTemperatureThresholdResolver,
): number {
  let count = 0;
  for (const row of rows) {
    if (filterTrueNASStorageTopologyRow(row, search, status, resolveDiskTemperatureThresholds)) {
      count += 1;
    }
  }
  return count;
}

export function filterTrueNASStorageTopologyRows(
  rows: TrueNASStorageTopologyRow[],
  search: string,
  status: TrueNASStorageStatusFilter,
  resolveDiskTemperatureThresholds?: TrueNASDiskTemperatureThresholdResolver,
): TrueNASStorageTopologyRow[] {
  const directMatches = new Set(
    rows
      .filter((row) =>
        filterTrueNASStorageTopologyRow(row, search, status, resolveDiskTemperatureThresholds),
      )
      .map((row) => row.id),
  );
  if (directMatches.size === rows.length) return rows;

  const rowById = new Map(rows.map((row) => [row.id, row]));
  for (const row of rows) {
    if (!directMatches.has(row.id)) continue;
    let parentRowId = row.parentRowId;
    const visited = new Set<string>();
    while (parentRowId && !visited.has(parentRowId)) {
      directMatches.add(parentRowId);
      visited.add(parentRowId);
      parentRowId = rowById.get(parentRowId)?.parentRowId;
    }
  }

  return rows.filter((row) => directMatches.has(row.id));
}

export function filterTrueNASStorageTopologyRowsByKind(
  rows: readonly TrueNASStorageTopologyRow[],
  kind: TrueNASStorageKindFilter,
): TrueNASStorageTopologyRow[] {
  if (kind === 'all') return [...rows];
  if (kind === 'disks') return rows.filter((row) => row.kind === 'disk');
  return rows.filter((row) => row.kind === 'pool' || row.kind === 'dataset');
}

const normalize = (value: unknown): string =>
  typeof value === 'string' ? value.trim().toLowerCase() : '';

const WORSE_THAN_DEGRADED_STATUSES = new Set([
  'offline',
  'stopped',
  'faulted',
  'critical',
  'failed',
]);

export const getTrueNASResourceDisplayStatus = (resource: Resource): string => {
  if (!isTrueNASSourceImpaired(resource)) return resource.status;
  return WORSE_THAN_DEGRADED_STATUSES.has(normalize(resource.status))
    ? resource.status
    : 'degraded';
};

const normalizeProtectionOutcome = (value: unknown): TrueNASProtectionStatusBucket => {
  const normalized = normalize(value);
  if (normalized === 'success' || normalized === 'ok') return 'success';
  if (normalized === 'warning' || normalized === 'warn') return 'warning';
  if (normalized === 'failed' || normalized === 'failure' || normalized === 'error') {
    return 'failed';
  }
  if (normalized === 'running') return 'running';
  return 'unknown';
};

const getRecoveryPointTimestampMs = (point: RecoveryPoint): number | undefined =>
  parseBackupTimestampMs(
    asTrimmedString(point.completedAt) || asTrimmedString(point.startedAt) || '',
  );

const titleize = (value: string): string =>
  value
    .split(/[\s_-]+/)
    .filter(Boolean)
    .map((part) => part.charAt(0).toUpperCase() + part.slice(1).toLowerCase())
    .join(' ');

const storageStatusRank = (
  resource: Resource,
  resolveDiskTemperatureThresholds?: TrueNASDiskTemperatureThresholdResolver,
): number => {
  switch (mapTrueNASStorageStatus(resource, resolveDiskTemperatureThresholds)) {
    case 'attention':
      return 0;
    case 'offline':
      return 1;
    case 'unknown':
      return 2;
    case 'healthy':
      return 3;
  }
};

const compareStorageResourcesByStatus = (
  left: Resource,
  right: Resource,
  resolveDiskTemperatureThresholds?: TrueNASDiskTemperatureThresholdResolver,
): number => {
  const rankDelta =
    storageStatusRank(left, resolveDiskTemperatureThresholds) -
    storageStatusRank(right, resolveDiskTemperatureThresholds);
  if (rankDelta !== 0) return rankDelta;
  const nameDelta = resourceDisplayName(left).localeCompare(resourceDisplayName(right));
  if (nameDelta !== 0) return nameDelta;
  // Two systems can expose identically-named pools (a DR pair both named
  // "tank"); without a deterministic tie-break their order tracked map
  // iteration order and flipped between refreshes (#1573).
  const parentDelta = (asTrimmedString(left.parentName) ?? '').localeCompare(
    asTrimmedString(right.parentName) ?? '',
  );
  if (parentDelta !== 0) return parentDelta;
  return left.id.localeCompare(right.id);
};

const serviceStatusRank = (row: TrueNASServiceRow): number => {
  switch (mapTrueNASServiceStatus(row)) {
    case 'attention':
      return 0;
    case 'stopped':
      return 1;
    case 'disabled':
      return 2;
    case 'running':
      return 3;
  }
};

const compareServiceRows = (left: TrueNASServiceRow, right: TrueNASServiceRow): number => {
  const rankDelta = serviceStatusRank(left) - serviceStatusRank(right);
  if (rankDelta !== 0) return rankDelta;
  const systemDelta = left.systemName.localeCompare(right.systemName);
  if (systemDelta !== 0) return systemDelta;
  return serviceDisplayName(left.service).localeCompare(serviceDisplayName(right.service));
};

const incidentSeverityRank = (severity: string): number => {
  switch (mapTrueNASIncidentSeverity(severity)) {
    case 'critical':
      return 3;
    case 'warning':
      return 2;
    case 'info':
      return 1;
  }
};

export function mapTrueNASIncidentSeverity(
  severity: string | undefined,
): Exclude<TrueNASIncidentSeverityFilter, 'all'> {
  const normalized = normalize(severity);
  if (['critical', 'crit', 'fatal', 'error', 'failed', 'failure'].includes(normalized)) {
    return 'critical';
  }
  if (['warning', 'warn', 'alert', 'degraded'].includes(normalized)) return 'warning';
  return 'info';
}

/**
 * Resolves the temperature thresholds that judge a TrueNAS disk: the alerts
 * store's `getTrueNASDiskTemperatureThresholds`, which applies the disk's own
 * override, then the TrueNAS-wide value, then its type's policy, as the disk's
 * temperature alert does. Without one, disk heat is not judged.
 */
export type TrueNASDiskTemperatureThresholdResolver = (
  disk: Pick<Resource, 'id' | 'physicalDisk'>,
) => MetricDisplayThresholds | null;

// Disk risk carries no heat, so a disk whose current reading has reached the
// trigger its temperature alert fires at is judged here. Returns the heat
// reason, or null.
function getTrueNASDiskHeatSummary(
  resource: Resource,
  resolveDiskTemperatureThresholds?: TrueNASDiskTemperatureThresholdResolver,
): string | null {
  const disk = resource.physicalDisk;
  if (
    !resolveDiskTemperatureThresholds ||
    resource.type !== 'physical_disk' ||
    !disk ||
    isTrueNASSourceImpaired(resource)
  ) {
    return null;
  }
  const temperature = disk.temperature ?? 0;
  const thresholds = resolveDiskTemperatureThresholds(resource);
  return isPhysicalDiskRunningHot({ temperature, collection: disk.collection }, thresholds)
    ? getPhysicalDiskHeatSummary(temperature, thresholds)
    : null;
}

// A hot disk reports `online` (disk risk carries no heat), so its status dot
// takes the warning tone its Health cell gives it. On phones the dot is the
// row's only health signal.
export function getTrueNASStorageDotStatus(
  resource: Resource,
  resolveDiskTemperatureThresholds?: TrueNASDiskTemperatureThresholdResolver,
): string {
  const status = getTrueNASResourceDisplayStatus(resource);
  if (normalize(status) !== 'online') return status;
  return getTrueNASDiskHeatSummary(resource, resolveDiskTemperatureThresholds) ? 'warning' : status;
}

export function mapTrueNASStorageStatus(
  resource: Resource,
  resolveDiskTemperatureThresholds?: TrueNASDiskTemperatureThresholdResolver,
): Exclude<TrueNASStorageStatusFilter, 'all'> | 'unknown' {
  const status = normalize(getTrueNASResourceDisplayStatus(resource));
  const zfsState = normalize(resource.storage?.zfsPoolState);
  const diskHealth = normalize(resource.physicalDisk?.health);

  if (
    ['warning', 'degraded', 'faulted', 'critical', 'failed', 'failure', 'paused'].includes(status)
  ) {
    return 'attention';
  }
  if (['offline', 'stopped'].includes(status)) return 'offline';
  if (zfsState && zfsState !== 'online' && zfsState !== 'healthy') return 'attention';
  // The TrueNAS disk API carries no SMART/health field, so "unknown" is the
  // normal state of a healthy disk, not a warning signal (#1573). Only an
  // affirmatively bad health value earns the attention bucket.
  if (diskHealth && !['passed', 'healthy', 'ok', 'unknown', 'unavailable'].includes(diskHealth)) {
    return 'attention';
  }
  if (getTrueNASDiskHeatSummary(resource, resolveDiskTemperatureThresholds)) return 'attention';
  if (['online', 'running', 'healthy'].includes(status)) return 'healthy';
  return 'unknown';
}

export type TrueNASStorageIssue = {
  status: Exclude<TrueNASStorageStatusFilter, 'all' | 'healthy'> | 'unknown';
  label: string;
  reasons: string[];
};

const TRUENAS_STORAGE_ISSUE_LABELS: Record<TrueNASStorageIssue['status'], string> = {
  attention: 'Attention',
  offline: 'Offline',
  unknown: 'Unknown',
};

const TRUENAS_STORAGE_SILENT_REASONS: Record<TrueNASStorageIssue['status'], string> = {
  attention: 'TrueNAS flagged this without a reason',
  offline: 'Offline, and TrueNAS gave no reason',
  unknown: 'TrueNAS has not reported a state for this',
};

const reasonKey = (text: string): string =>
  text
    .toLowerCase()
    .replace(/\s+/g, ' ')
    .replace(/[.\s]+$/, '');

// Healthy storage needs no explanation, so this returns null for it. Anything
// else carries the reasons TrueNAS gave, most specific first, so a row can say
// why it is amber instead of only that it is. TrueNAS's own alert text names
// the failing member or test, so it leads. Pulse's derived risk summaries
// restate the same pool and disk state, so they only stand in when TrueNAS
// raised no alert; the row drawer still lists every one of them.
export function getTrueNASStorageIssue(
  resource: Resource,
  resolveDiskTemperatureThresholds?: TrueNASDiskTemperatureThresholdResolver,
  nowMs?: number,
): TrueNASStorageIssue | null {
  const status = mapTrueNASStorageStatus(resource, resolveDiskTemperatureThresholds);
  if (status === 'healthy') return null;

  const reasons: string[] = [];
  const push = (value: unknown) => {
    const text = asTrimmedString(value);
    if (!text) return;
    const key = reasonKey(text);
    if (reasons.some((existing) => reasonKey(existing) === key)) return;
    reasons.push(text);
  };

  // Stale TrueNAS data is why the row left Healthy, whatever else it says.
  const staleNotice = getTrueNASStaleNotice(resource, nowMs);
  if (staleNotice) {
    push(staleNotice.detail);
  }
  const leading = reasons.length;
  for (const incident of resource.incidents ?? []) push(incident.summary);
  if (reasons.length === leading) {
    for (const reason of resource.storage?.risk?.reasons ?? []) push(reason.summary);
    for (const reason of resource.physicalDisk?.risk?.reasons ?? []) push(reason.summary);
  }
  // Heat is Pulse's own judgement, not a restatement of TrueNAS state, so it
  // stays listed beside any native alert text.
  push(getTrueNASDiskHeatSummary(resource, resolveDiskTemperatureThresholds));
  // Stands in when a locked or unmounted dataset arrives without its incident.
  // The drawer reads the same shared mapping.
  if (reasons.length === leading && resource.storage?.topology === 'dataset') {
    push(getTrueNASDatasetStateSummary(resource.tags));
  }
  if (reasons.length === leading) {
    const zfsState = asTrimmedString(resource.storage?.zfsPoolState);
    const diskHealth = asTrimmedString(resource.physicalDisk?.health);
    if (zfsState && !['online', 'healthy'].includes(zfsState.toLowerCase())) {
      push(`Pool state ${zfsState.toUpperCase()}`);
    } else if (
      diskHealth &&
      !['passed', 'healthy', 'ok', 'unknown', 'unavailable'].includes(diskHealth.toLowerCase())
    ) {
      push(`Disk health ${diskHealth.toUpperCase()}`);
    }
  }
  if (reasons.length === 0) push(TRUENAS_STORAGE_SILENT_REASONS[status]);

  return { status, label: TRUENAS_STORAGE_ISSUE_LABELS[status], reasons };
}

export interface TrueNASWarningSystemInput {
  id: string;
  name: string;
  disambiguator?: string;
  kind: TrueNASStaleNoticeKind;
  lastReadingMs: number | null;
  reportedAge: string | null;
}

export interface PartitionedTrueNASWarningSystems {
  collectionFailed: StaleSourceItem[];
  stale: StaleSourceItem[];
}

const trueNASSystemDisplayName = (system: Resource): string =>
  asTrimmedString(system.displayName) ||
  asTrimmedString(system.name) ||
  asTrimmedString(system.truenas?.hostname) ||
  system.id;

// Group impaired TrueNAS rows by owning system so explicit collection failures
// (`error`, `failed`, `unauthorized`) stay separate from silent staleness.
// Collection failures take precedence when a system has mixed rows, and
// identically named appliances across either bucket are disambiguated so an
// operator can tell which connection failed versus went quiet.
export function partitionTrueNASWarningSystems(
  entries: readonly TrueNASWarningSystemInput[],
): PartitionedTrueNASWarningSystems {
  if (entries.length === 0) return { collectionFailed: [], stale: [] };

  const byId = new Map<string, TrueNASWarningSystemInput>();
  for (const entry of entries) {
    const existing = byId.get(entry.id);
    if (!existing) {
      byId.set(entry.id, { ...entry });
      continue;
    }
    if (entry.kind === 'collection-error') {
      existing.kind = 'collection-error';
    }
    if (!existing.disambiguator && entry.disambiguator) {
      existing.disambiguator = entry.disambiguator;
    }
    if (
      entry.lastReadingMs !== null &&
      (existing.lastReadingMs === null || entry.lastReadingMs < existing.lastReadingMs)
    ) {
      existing.lastReadingMs = entry.lastReadingMs;
    }
    existing.reportedAge = pickLongerReportedAge(existing.reportedAge, entry.reportedAge);
  }

  const merged = [...byId.values()];
  const nameCounts = new Map<string, number>();
  for (const item of merged) {
    const key = item.name.trim().toLowerCase();
    nameCounts.set(key, (nameCounts.get(key) ?? 0) + 1);
  }

  const collectionFailed: StaleSourceItem[] = [];
  const stale: StaleSourceItem[] = [];
  for (const item of merged) {
    const duplicate = (nameCounts.get(item.name.trim().toLowerCase()) ?? 0) > 1;
    const rawSuffix = item.disambiguator?.trim() || item.id.trim();
    const displayName =
      duplicate && rawSuffix && rawSuffix.toLowerCase() !== item.name.trim().toLowerCase()
        ? `${item.name} (${rawSuffix})`
        : item.name;
    const target = item.kind === 'collection-error' ? collectionFailed : stale;
    target.push({
      id: item.id,
      name: displayName,
      lastReadingMs: item.lastReadingMs,
      reportedAge: item.reportedAge,
    });
  }

  collectionFailed.sort((a, b) => compareStaleSourceItems(a, b));
  stale.sort((a, b) => compareStaleSourceItems(a, b));
  return { collectionFailed, stale };
}

const safeTrueNASReportedAge = (resource: Resource | undefined): string | null =>
  !resource || hasUnrelatedImpairedSourceFor(resource, 'truenas', { countSourceErrors: true })
    ? null
    : (getResourceStaleness(resource)?.age ?? null);

export function collectTrueNASResourceWarningEntries(
  displayedResources: readonly Resource[],
  scope: readonly Resource[],
): TrueNASWarningSystemInput[] {
  const impaired: Array<{ resource: Resource; notice: TrueNASStaleNotice }> = [];
  for (const resource of displayedResources) {
    const notice = getTrueNASStaleNotice(resource);
    if (notice) impaired.push({ resource, notice });
  }
  if (impaired.length === 0) return [];

  const byId = new Map<string, Resource>();
  const byPlatform = new Map<string, Resource[]>();
  const index = (r: Resource) => {
    if (byId.has(r.id)) return;
    byId.set(r.id, r);
    const pid = r.type === 'agent' ? asTrimmedString(r.platformId) : '';
    if (pid) (byPlatform.get(pid) ?? byPlatform.set(pid, []).get(pid)!).push(r);
  };
  for (const r of scope) index(r);
  for (const { resource } of impaired) index(resource);

  return impaired.map(({ resource, notice }) => {
    let cur = resource;
    let sys: Resource | undefined;
    const seen = new Set([resource.id]);
    for (let pid = asTrimmedString(cur.parentId); pid && !seen.has(pid);) {
      const parent = byId.get(pid);
      if (!parent) break;
      if (parent.type === 'agent') {
        sys = parent;
        break;
      }
      cur = parent;
      seen.add(pid);
      pid = asTrimmedString(cur.parentId);
    }
    const platformId = asTrimmedString(resource.platformId) || asTrimmedString(cur.platformId);
    if (!sys && platformId) {
      const matches = byPlatform.get(platformId);
      if (matches?.length === 1) sys = matches[0];
    }
    const host =
      asTrimmedString(resource.truenas?.hostname) || asTrimmedString(cur.truenas?.hostname);
    const isSystemChild =
      cur.type !== 'dataset' &&
      cur.storage?.topology !== 'dataset' &&
      !(cur.type === 'physical_disk' && asTrimmedString(cur.physicalDisk?.storageGroup));
    const parentName = isSystemChild ? asTrimmedString(cur.parentName) : '';
    const id = sys
      ? sys.id
      : host
        ? `${platformId ? `platform:${platformId}` : `hostname:${host}`}`.toLowerCase()
        : parentName
          ? asTrimmedString(cur.parentId) || `parent:${parentName.toLowerCase()}`
          : resource.id;
    const name = sys
      ? trueNASSystemDisplayName(sys)
      : host || parentName || trueNASSystemDisplayName(resource);
    const disambiguator = sys
      ? asTrimmedString(sys.platformId) || asTrimmedString(sys.agent?.agentId)
      : platformId;
    return {
      id,
      name,
      disambiguator,
      kind: notice.kind === 'collection-error' ? 'collection-error' : 'stale',
      lastReadingMs:
        getSourceLastReadingMs(resource, 'truenas') ??
        (sys ? getSourceLastReadingMs(sys, 'truenas') : null),
      reportedAge: safeTrueNASReportedAge(resource) ?? safeTrueNASReportedAge(sys) ?? null,
    };
  });
}

export function partitionTrueNASResourceWarningSystems(
  displayedResources: readonly Resource[],
  scope: readonly Resource[],
): PartitionedTrueNASWarningSystems {
  return partitionTrueNASWarningSystems(
    collectTrueNASResourceWarningEntries(displayedResources, scope),
  );
}

export function partitionTrueNASServiceWarningSystems(
  displayedServices: readonly TrueNASServiceRow[],
): PartitionedTrueNASWarningSystems {
  const entries: TrueNASWarningSystemInput[] = [];
  for (const row of displayedServices) {
    const notice = getTrueNASStaleNotice(row.system);
    if (!notice) continue;
    const sys = row.system;
    entries.push({
      id: asTrimmedString(sys.id) || row.systemId,
      name: trueNASSystemDisplayName(sys) || asTrimmedString(row.systemName) || row.systemId,
      disambiguator:
        asTrimmedString(sys.platformId) || asTrimmedString(sys.agent?.agentId) || undefined,
      kind: notice.kind === 'collection-error' ? 'collection-error' : 'stale',
      lastReadingMs: getSourceLastReadingMs(sys, 'truenas'),
      reportedAge: safeTrueNASReportedAge(sys),
    });
  }
  return partitionTrueNASWarningSystems(entries);
}

export type TrueNASProtectionStaleNotice = TrueNASStaleNotice & {
  systemName: string;
  systemId?: string;
  systemDisambiguator?: string;
  lastReadingMs?: number | null;
  age?: string;
};

const addConnectionTokens = (target: Set<string>, value: unknown) => {
  const normalized = normalize(value);
  if (!normalized) return;
  target.add(normalized);
  const systemIndex = normalized.lastIndexOf('system:');
  if (systemIndex >= 0) {
    const suffix = normalized.slice(systemIndex + 'system:'.length).trim();
    if (suffix) target.add(suffix);
  }
  if (normalized.startsWith('agent:')) {
    const suffix = normalized.slice('agent:'.length).trim();
    if (suffix) target.add(suffix);
  }
};

const buildTrueNASSystemStaleNotice = (
  system: Resource,
  nowMs = getServerNow(),
): TrueNASProtectionStaleNotice | null => {
  const systemName =
    asTrimmedString(system.displayName) ||
    asTrimmedString(system.name) ||
    asTrimmedString(system.truenas?.hostname) ||
    system.id;
  const systemDisambiguator =
    asTrimmedString(system.platformId) || asTrimmedString(system.agent?.agentId) || undefined;
  const lastReadingMs = getSourceLastReadingMs(system, 'truenas');
  const baseNotice = getTrueNASProviderSourceNotice(system);
  const unrelatedImpaired = hasUnrelatedImpairedSourceFor(system, 'truenas', {
    countSourceErrors: true,
  });
  const staleness = unrelatedImpaired ? null : getResourceStaleness(system);
  const age = resolveStaleSourceAge(lastReadingMs, staleness?.age ?? null, nowMs) ?? undefined;
  const ageSuffix = age ? ` (last report ${age} ago)` : '';
  if (baseNotice) {
    const detail =
      age && !baseNotice.detail.includes(age)
        ? `${baseNotice.detail}${ageSuffix}`
        : baseNotice.detail;
    return {
      ...baseNotice,
      detail,
      systemName,
      systemId: system.id,
      ...(systemDisambiguator ? { systemDisambiguator } : {}),
      lastReadingMs,
      ...(age ? { age } : {}),
    };
  }
  if (staleness) {
    return {
      badge: 'Stale data',
      kind: 'stale',
      detail: age
        ? `No TrueNAS report from ${systemName} for ${age}`
        : `TrueNAS has not updated ${systemName} recently`,
      systemName,
      systemId: system.id,
      ...(systemDisambiguator ? { systemDisambiguator } : {}),
      lastReadingMs,
      ...(age ? { age } : {}),
    };
  }
  if (!system.sourceStatus?.truenas && normalize(system.status) === 'offline') {
    return {
      badge: 'Stale data',
      kind: 'stale',
      detail: `TrueNAS system ${systemName} is offline in Pulse`,
      systemName,
      systemId: system.id,
      ...(systemDisambiguator ? { systemDisambiguator } : {}),
      lastReadingMs,
    };
  }
  return null;
};

type IndexedTrueNASSystem = {
  notice: TrueNASProtectionStaleNotice | null;
  connectionIds: Set<string>;
  hasExplicitConnectionId: boolean;
  hostnames: Set<string>;
};

const indexTrueNASSystemsForProtection = (
  systems: readonly Resource[],
  nowMs?: number,
): IndexedTrueNASSystem[] =>
  systems.map((system) => {
    const connectionIds = new Set<string>();
    const explicitAgentId = normalize(system.agent?.agentId);
    const explicitMetricId = normalize(system.metricsTarget?.resourceId);
    addConnectionTokens(connectionIds, system.agent?.agentId);
    addConnectionTokens(connectionIds, system.metricsTarget?.resourceId);
    addConnectionTokens(connectionIds, system.platformId);
    addConnectionTokens(connectionIds, system.canonicalIdentity?.platformId);
    addConnectionTokens(connectionIds, system.id);
    for (const alias of system.canonicalIdentity?.aliases ?? []) {
      addConnectionTokens(connectionIds, alias);
    }
    const hostnames = new Set<string>();
    for (const value of [
      system.truenas?.hostname,
      system.agent?.hostname,
      system.canonicalIdentity?.hostname,
      system.name,
      system.displayName,
    ]) {
      const normalized = normalize(value);
      if (normalized) hostnames.add(normalized);
    }
    return {
      notice: buildTrueNASSystemStaleNotice(system, nowMs),
      connectionIds,
      hasExplicitConnectionId: Boolean(explicitAgentId || explicitMetricId),
      hostnames,
    };
  });

const resolveStaleNoticeFromCandidates = (
  candidates: readonly IndexedTrueNASSystem[],
): TrueNASProtectionStaleNotice | null => {
  if (candidates.length === 0) return null;
  if (!candidates.every((entry) => entry.notice !== null)) return null;
  return (
    candidates.find((entry) => entry.notice?.kind === 'collection-error')?.notice ??
    candidates[0].notice
  );
};

const resolveProtectionStaleNotice = (
  point: RecoveryPoint,
  indexedSystems: readonly IndexedTrueNASSystem[],
): TrueNASProtectionStaleNotice | null => {
  if (indexedSystems.length === 0) return null;

  const pointConnIds = [
    normalize(point.details?.connectionId),
    (() => {
      const scope = normalize(point.providerScope);
      return scope && scope !== 'provider-default' ? scope : '';
    })(),
  ].filter(Boolean);

  const pointHostnames = [
    normalize(point.details?.hostname),
    normalize(point.display?.nodeHostLabel),
    normalize(point.display?.nodeAgentLabel),
    normalize(point.display?.clusterLabel),
    normalize(point.node),
    normalize(point.cluster),
  ].filter(Boolean);

  if (pointConnIds.length > 0) {
    const connMatches = indexedSystems.filter((entry) =>
      pointConnIds.some((id) => entry.connectionIds.has(id)),
    );
    if (connMatches.length > 0) {
      return resolveStaleNoticeFromCandidates(connMatches);
    }
    if (pointHostnames.length > 0) {
      const hostMatches = indexedSystems.filter(
        (entry) =>
          !entry.hasExplicitConnectionId &&
          pointHostnames.some((host) => entry.hostnames.has(host)),
      );
      return resolveStaleNoticeFromCandidates(hostMatches);
    }
    return null;
  }

  if (pointHostnames.length > 0) {
    const hostMatches = indexedSystems.filter((entry) =>
      pointHostnames.some((host) => entry.hostnames.has(host)),
    );
    return resolveStaleNoticeFromCandidates(hostMatches);
  }

  return resolveStaleNoticeFromCandidates(indexedSystems);
};

export function getTrueNASProtectionStaleNotice(
  point: RecoveryPoint,
  systems: readonly Resource[],
  nowMs?: number,
): TrueNASProtectionStaleNotice | null {
  if (systems.length === 0) return null;
  return resolveProtectionStaleNotice(point, indexTrueNASSystemsForProtection(systems, nowMs));
}

export function buildTrueNASProtectionStaleNoticeMap(
  points: readonly RecoveryPoint[],
  systems: readonly Resource[],
  nowMs?: number,
): Map<string, TrueNASProtectionStaleNotice> {
  const notices = new Map<string, TrueNASProtectionStaleNotice>();
  if (points.length === 0 || systems.length === 0) return notices;
  const indexed = indexTrueNASSystemsForProtection(systems, nowMs);
  if (!indexed.some((entry) => entry.notice !== null)) return notices;
  for (const point of points) {
    const notice = resolveProtectionStaleNotice(point, indexed);
    if (notice) notices.set(point.id, notice);
  }
  return notices;
}

export function mapTrueNASProtectionStatus(point: RecoveryPoint): TrueNASProtectionStatusBucket {
  return normalizeProtectionOutcome(point.outcome);
}

type TrueNASProtectionPosture = {
  healthy: number;
  stale: number;
  warning: number;
  failed: number;
  running: number;
  unknown: number;
  attention: number;
};

export function buildTrueNASProtectionPosture(
  points: readonly RecoveryPoint[],
  staleNotices?: ReadonlyMap<string, TrueNASProtectionStaleNotice>,
): TrueNASProtectionPosture {
  const posture: TrueNASProtectionPosture = {
    healthy: 0,
    stale: 0,
    warning: 0,
    failed: 0,
    running: 0,
    unknown: 0,
    attention: 0,
  };
  for (const point of points) {
    const status = mapTrueNASProtectionStatus(point);
    const isStale = Boolean(staleNotices?.get(point.id));
    if (isStale) posture.stale += 1;
    if (status === 'success') {
      if (!isStale) posture.healthy += 1;
    } else if (status === 'running') {
      if (!isStale) posture.running += 1;
    } else {
      posture[status] += 1;
    }
    if (status === 'failed' || status === 'warning' || isStale) {
      posture.attention += 1;
    }
  }
  return posture;
}

export function mapTrueNASProtectionKind(point: RecoveryPoint): TrueNASProtectionKind {
  const kind = normalize(point.kind);
  const mode = normalize(point.mode);
  if (kind === 'snapshot' || mode === 'snapshot') return 'snapshot';
  if (kind === 'backup' && mode === 'remote') return 'replication';
  const details = point.details ?? {};
  if (
    asTrimmedString(details.taskName) ||
    asTrimmedString(details.taskId) ||
    asTrimmedString(details.targetDataset)
  ) {
    return 'replication';
  }
  return 'other';
}

// Every impaired row sits under the Stale filter, so "stale data" still finds a
// failed collection whose badge now reads "Collection error".
const trueNASStaleSearchTokens = (
  staleNotice: Pick<TrueNASStaleNotice, 'badge'> | null | undefined,
): string[] => (staleNotice ? [staleNotice.badge, 'Stale data'] : []);

const trueNASProtectionSearchTokens = (
  point: RecoveryPoint,
  staleNotice?: TrueNASProtectionStaleNotice,
): string => {
  const details = point.details ?? {};
  const sourceDatasets = Array.isArray(details.sourceDatasets) ? details.sourceDatasets : [];
  return joinSearchTokens([
    point.id,
    point.platform,
    point.kind,
    point.mode,
    point.outcome,
    details.disabled === true ? 'disabled' : '',
    point.entityId,
    point.cluster,
    point.node,
    point.namespace,
    ...Object.values(point.display ?? {}),
    ...Object.values(point.itemRef ?? {}),
    ...Object.values(point.repositoryRef ?? {}),
    details.connectionId,
    details.dataset,
    details.direction,
    details.fullName,
    details.hostname,
    details.lastError,
    details.lastSnapshot,
    details.lastState,
    details.snapshot,
    details.targetDataset,
    details.taskId,
    details.taskName,
    ...sourceDatasets,
    ...trueNASStaleSearchTokens(staleNotice),
    staleNotice?.detail,
    staleNotice?.systemName,
  ]);
};

const trueNASProtectionAttentionRank = (
  point: RecoveryPoint,
  staleNotices?: ReadonlyMap<string, TrueNASProtectionStaleNotice>,
): number => {
  const status = mapTrueNASProtectionStatus(point);
  if (status === 'failed') return 0;
  if (status === 'warning') return 1;
  if (staleNotices?.has(point.id)) return 2;
  return 3;
};

export function sortTrueNASProtectionPoints(
  points: readonly RecoveryPoint[],
  staleNotices?: ReadonlyMap<string, TrueNASProtectionStaleNotice>,
): RecoveryPoint[] {
  return [...points].sort((left, right) => {
    const attentionDelta =
      trueNASProtectionAttentionRank(left, staleNotices) -
      trueNASProtectionAttentionRank(right, staleNotices);
    if (attentionDelta !== 0) return attentionDelta;
    const leftTime = getRecoveryPointTimestampMs(left);
    const rightTime = getRecoveryPointTimestampMs(right);
    // Unknown dates have no chronological rank, including next to pre-epoch
    // instants. A malformed completion cannot borrow a valid start instead.
    if (leftTime === undefined && rightTime !== undefined) return 1;
    if (rightTime === undefined && leftTime !== undefined) return -1;
    const timeDelta = (rightTime ?? 0) - (leftTime ?? 0);
    if (timeDelta !== 0) return timeDelta;
    const leftLabel =
      asTrimmedString(left.display?.itemLabel) || asTrimmedString(left.itemRef?.name) || left.id;
    const rightLabel =
      asTrimmedString(right.display?.itemLabel) || asTrimmedString(right.itemRef?.name) || right.id;
    return leftLabel.localeCompare(rightLabel);
  });
}

export function filterTrueNASProtectionPoints(
  points: RecoveryPoint[],
  search: string,
  status: TrueNASProtectionStatusFilter,
  staleNotices?: ReadonlyMap<string, TrueNASProtectionStaleNotice>,
): RecoveryPoint[] {
  const needle = search.trim().toLowerCase();
  return points.filter((point) => {
    const pointStatus = mapTrueNASProtectionStatus(point);
    const staleNotice = staleNotices?.get(point.id);
    const isStale = Boolean(staleNotice);
    if (
      status === 'attention' &&
      pointStatus !== 'warning' &&
      pointStatus !== 'failed' &&
      !isStale
    ) {
      return false;
    }
    if (status === 'stale' && !isStale) return false;
    if (status === 'success' && (pointStatus !== 'success' || isStale)) return false;
    if (status === 'running' && (pointStatus !== 'running' || isStale)) return false;
    if (
      status !== 'all' &&
      status !== 'attention' &&
      status !== 'stale' &&
      status !== 'success' &&
      status !== 'running' &&
      pointStatus !== status
    ) {
      return false;
    }
    if (!needle) return true;
    if (mapTrueNASProtectionKind(point).includes(needle)) return true;
    return trueNASProtectionSearchTokens(point, staleNotice).includes(needle);
  });
}

const matchesTrueNASStorageSearch = (resource: Resource, search: string): boolean => {
  const needle = normalize(search);
  if (!needle) return true;
  const storage = resource.storage;
  const disk = resource.physicalDisk;
  const staleNotice = getTrueNASStaleNotice(resource);
  return joinSearchTokens([
    ...resourceSearchBase(resource),
    resource.status,
    resource.metricsTarget?.resourceId,
    ...trueNASStaleSearchTokens(staleNotice),
    staleNotice?.detail,
    storage?.type,
    storage?.topology,
    storage?.platform,
    storage?.protection,
    storage?.pool,
    storage?.path,
    storage?.zfsPoolState,
    storage?.risk?.level,
    storage?.riskSummary,
    storage?.protectionSummary,
    disk?.devPath,
    disk?.model,
    disk?.serial,
    disk?.wwn,
    disk?.diskType,
    disk?.health,
    disk?.storageGroup,
    disk?.storageRole,
    disk?.storageState,
    ...(resource.tags ?? []),
    ...(resource.incidents ?? []).flatMap((incident) => [incident.summary, incident.code]),
  ]).includes(needle);
};

// The resource's label and action describe its worst incident. They overstate
// any less severe one it also carries.
const isLeadIncident = (resource: Resource, incident: ResourceIncident): boolean =>
  incidentSeverityRank(asTrimmedString(incident.severity) || 'info') >=
  incidentSeverityRank(asTrimmedString(resource.incidentSeverity) || 'info');

const resourceIncidentLabel = (resource: Resource, incident: ResourceIncident): string => {
  const label = asTrimmedString(resource.incidentLabel);
  if (label && isLeadIncident(resource, incident)) return label;
  const code = asTrimmedString(incident.code);
  return code ? titleize(code.replace(/^truenas_/, '')) : 'TrueNAS Alert';
};

const resourceDisplayName = (resource: Resource): string =>
  asTrimmedString(resource.displayName) ||
  asTrimmedString(resource.name) ||
  asTrimmedString(resource.truenas?.hostname) ||
  resource.id;

const serviceDisplayName = (service: ResourceTrueNASServiceMeta): string =>
  asTrimmedString(service.service) || asTrimmedString(service.id) || 'unknown';

export function buildTrueNASServiceRows(systems: Resource[]): TrueNASServiceRow[] {
  const rows: TrueNASServiceRow[] = [];
  for (const system of systems) {
    const systemName = resourceDisplayName(system);
    for (const service of system.truenas?.services ?? []) {
      const serviceKey = serviceDisplayName(service);
      rows.push({
        id: `${system.id}:service:${asTrimmedString(service.id) || serviceKey}`,
        system,
        systemId: system.id,
        systemName,
        service,
      });
    }
  }
  return rows.sort(compareServiceRows);
}

const hasIncidentSignal = (incident: ResourceIncident): boolean =>
  Boolean(asTrimmedString(incident.code) || asTrimmedString(incident.summary));

const hasIncidentRollup = (resource: Resource): boolean =>
  (resource.incidentCount ?? 0) > 0 ||
  Boolean(
    asTrimmedString(resource.incidentCode) ||
    asTrimmedString(resource.incidentSummary) ||
    asTrimmedString(resource.incidentLabel),
  );

const buildIncidentRow = (
  resource: Resource,
  incident: ResourceIncident,
  index: number,
): TrueNASIncidentRow => {
  const severity =
    asTrimmedString(incident.severity) || asTrimmedString(resource.incidentSeverity) || 'info';
  const code =
    asTrimmedString(incident.code) || asTrimmedString(resource.incidentCode) || 'truenas_alert';
  const summary =
    asTrimmedString(incident.summary) ||
    asTrimmedString(resource.incidentSummary) ||
    resourceIncidentLabel(resource, incident);
  const nativeId = asTrimmedString(incident.nativeId);
  const rowKey = nativeId || code || String(index);

  return {
    id: `${resource.id}:incident:${rowKey}:${index}`,
    resource,
    resourceId: resource.id,
    resourceName: resourceDisplayName(resource),
    resourceType: resource.type,
    severity,
    severityBucket: mapTrueNASIncidentSeverity(severity),
    code,
    source: asTrimmedString(incident.source) || asTrimmedString(incident.provider) || 'truenas',
    summary,
    label: resourceIncidentLabel(resource, incident),
    category: asTrimmedString(resource.incidentCategory) || 'health',
    startedAt: incident.startedAt,
    action:
      (isLeadIncident(resource, incident) && asTrimmedString(resource.incidentAction)) ||
      'Investigate in TrueNAS',
    priority: resource.incidentPriority ?? incidentSeverityRank(severity) * 1000,
  };
};

const buildRollupIncidentRow = (resource: Resource): TrueNASIncidentRow => {
  const severity = asTrimmedString(resource.incidentSeverity) || 'info';
  const code = asTrimmedString(resource.incidentCode) || 'truenas_alert';
  const count = resource.incidentCount ?? 0;
  const summary =
    asTrimmedString(resource.incidentSummary) ||
    asTrimmedString(resource.incidentLabel) ||
    `${count || 1} active TrueNAS alert${count === 1 ? '' : 's'}`;
  const incident: ResourceIncident = {
    code,
    severity,
    summary,
    source: 'truenas',
  };

  return {
    ...buildIncidentRow(resource, incident, 0),
    id: `${resource.id}:incident:rollup`,
  };
};

export function buildTrueNASIncidentRows(resources: Resource[]): TrueNASIncidentRow[] {
  const rows: TrueNASIncidentRow[] = [];
  const rowByNativeSignal = new Map<string, number>();
  const systemIdOf = createTrueNASSystemIdResolver(resources);
  const systems = new Map(
    resources.filter((resource) => resource.type === 'agent').map((system) => [system.id, system]),
  );
  // With more than one system, a disk's or pool's name does not say which.
  const withSystemName = (row: TrueNASIncidentRow): TrueNASIncidentRow => {
    const system = systems.get(systemIdOf(row.resource));
    return systems.size > 1 && system && system.id !== row.resourceId
      ? { ...row, resourceName: `${row.resourceName} on ${trueNASSystemDisplayName(system)}` }
      : row;
  };
  const specificity = (resource: Resource): number => {
    if (resource.type === 'physical_disk') return 4;
    if (resource.type === 'app-container') return 3;
    if (resource.type === 'storage') return 2;
    return 1;
  };
  for (const resource of resources) {
    const incidents = (resource.incidents ?? []).filter(hasIncidentSignal);
    if (incidents.length > 0) {
      incidents.forEach((incident, index) => {
        const row = withSystemName(buildIncidentRow(resource, incident, index));
        const nativeId = asTrimmedString(incident.nativeId);
        const provider = asTrimmedString(incident.provider);
        const signalKey =
          nativeId && provider
            ? `${systemIdOf(resource)}|${provider.toLowerCase()}|${nativeId}|${row.code.toLowerCase()}`
            : '';
        const existingIndex = signalKey ? rowByNativeSignal.get(signalKey) : undefined;
        if (existingIndex === undefined) {
          if (signalKey) rowByNativeSignal.set(signalKey, rows.length);
          rows.push(row);
          return;
        }
        if (specificity(resource) > specificity(rows[existingIndex]!.resource)) {
          rows[existingIndex] = row;
        }
      });
      continue;
    }
    if (hasIncidentRollup(resource)) {
      rows.push(withSystemName(buildRollupIncidentRow(resource)));
    }
  }

  return rows.sort((a, b) => {
    const severityDelta = incidentSeverityRank(b.severity) - incidentSeverityRank(a.severity);
    if (severityDelta !== 0) return severityDelta;
    const priorityDelta = b.priority - a.priority;
    if (priorityDelta !== 0) return priorityDelta;
    return a.resourceName.localeCompare(b.resourceName);
  });
}

export function mapTrueNASAppStatus(resource: Resource): Exclude<TrueNASAppStatusFilter, 'all'> {
  if (isTrueNASSourceImpaired(resource)) return 'attention';
  const state = normalize(resource.truenas?.app?.state);
  if (state === 'running') return 'running';
  if (state === 'stopped') return 'stopped';
  if (state === 'crashed' || state === 'deploying' || state === 'stopping') return 'attention';

  if (resource.status === 'online' || resource.status === 'running') return 'running';
  if (resource.status === 'offline' || resource.status === 'stopped') return 'stopped';
  if (resource.status === 'degraded' || resource.status === 'paused') return 'attention';
  return 'attention';
}

export function mapTrueNASServiceStatus(
  row: TrueNASServiceRow,
): Exclude<TrueNASServiceStatusFilter, 'all'> {
  if (isTrueNASSourceImpaired(row.system)) return 'attention';
  const state = normalize(row.service.state);
  if (['running', 'started', 'active'].includes(state)) return 'running';
  if (['failed', 'error', 'crashed', 'degraded', 'unknown'].includes(state)) return 'attention';
  if (['stopped', 'stop', 'inactive'].includes(state)) {
    return row.service.enabled === false ? 'disabled' : 'stopped';
  }
  if (row.service.enabled === false) return 'disabled';
  return 'attention';
}

export function mapTrueNASVMStatus(resource: Resource): Exclude<TrueNASVMStatusFilter, 'all'> {
  if (isTrueNASSourceImpaired(resource)) return 'attention';
  const state = normalize(resource.truenas?.vm?.state || resource.truenas?.vm?.domainState);
  if (state === 'running' || state === 'active') return 'running';
  if (state === 'stopped' || state === 'shutoff' || state === 'shutdown' || state === 'poweroff') {
    return 'stopped';
  }
  if (state === 'paused' || state === 'suspended' || state === 'error' || state === 'crashed') {
    return 'attention';
  }

  if (resource.status === 'online' || resource.status === 'running') return 'running';
  if (resource.status === 'offline' || resource.status === 'stopped') return 'stopped';
  return 'attention';
}

export function mapTrueNASShareStatus(
  resource: Resource,
): Exclude<TrueNASShareStatusFilter, 'all'> {
  if (isTrueNASSourceImpaired(resource)) return 'attention';
  const share = resource.truenas?.share;
  if (share?.enabled === false || resource.status === 'offline' || resource.status === 'stopped') {
    return 'disabled';
  }
  if (share?.locked || resource.status === 'degraded' || resource.status === 'paused') {
    return 'attention';
  }
  if (share?.enabled === true || resource.status === 'online' || resource.status === 'running') {
    return 'active';
  }
  return 'attention';
}

const portSearchTokens = (resource: Resource): string[] => {
  const app = resource.truenas?.app;
  const tokens: string[] = [];
  for (const port of app?.usedPorts ?? []) {
    if (typeof port.containerPort === 'number') tokens.push(String(port.containerPort));
    if (port.protocol) tokens.push(port.protocol);
    for (const hostPort of port.hostPorts ?? []) {
      if (typeof hostPort.hostPort === 'number') tokens.push(String(hostPort.hostPort));
      if (hostPort.hostIp) tokens.push(hostPort.hostIp);
    }
  }
  for (const port of resource.docker?.ports ?? []) {
    if (typeof port.publicPort === 'number') tokens.push(String(port.publicPort));
    if (typeof port.privatePort === 'number') tokens.push(String(port.privatePort));
    if (port.protocol) tokens.push(port.protocol);
    if (port.ip) tokens.push(port.ip);
  }
  return tokens;
};

const joinSearchTokens = (tokens: readonly unknown[]): string =>
  tokens
    .filter((value): value is string => typeof value === 'string' && value.trim().length > 0)
    .join(' ')
    .toLowerCase();

const resourceSearchBase = (resource: Resource): (string | undefined)[] => [
  resource.name,
  resource.displayName,
  resource.id,
  resource.parentName,
  resource.platformId,
  resource.platformType,
  resource.truenas?.hostname,
];

const filterByStatusAndSearch = <T, TStatus extends string>(
  items: T[],
  search: string,
  status: TStatus,
  getStatus: (item: T) => string,
  getHaystack: (item: T) => string,
): T[] => {
  const needle = normalize(search);
  return items.filter((item) => {
    if (status !== 'all' && getStatus(item) !== status) return false;
    return !needle || getHaystack(item).includes(needle);
  });
};

const appSearchHaystack = (resource: Resource): string => {
  const app = resource.truenas?.app;
  return joinSearchTokens([
    ...resourceSearchBase(resource),
    resource.docker?.runtime,
    resource.docker?.image,
    app?.id,
    app?.name,
    app?.state,
    app?.version,
    app?.humanVersion,
    app?.notes,
    ...(app?.usedHostIps ?? []),
    ...(app?.images ?? []),
    ...(app?.containers?.flatMap((container) => [
      container.id,
      container.serviceName,
      container.image,
      container.state,
    ]) ?? []),
    ...(app?.volumes?.flatMap((volume) => [
      volume.source,
      volume.destination,
      volume.mode,
      volume.type,
    ]) ?? []),
    ...(app?.networks?.flatMap((network) => [network.id, network.name]) ?? []),
    ...portSearchTokens(resource),
    ...(resource.tags ?? []),
  ]);
};

export function filterTrueNASApps(
  apps: Resource[],
  search: string,
  status: TrueNASAppStatusFilter,
): Resource[] {
  return filterByStatusAndSearch(apps, search, status, mapTrueNASAppStatus, appSearchHaystack);
}

const serviceSearchHaystack = (row: TrueNASServiceRow): string =>
  joinSearchTokens([
    row.id,
    row.systemId,
    row.systemName,
    row.system.truenas?.hostname,
    row.service.id,
    row.service.service,
    formatTrueNASServiceName(row.service.service),
    row.service.state,
    row.service.enabled === true ? 'enabled boot start' : 'disabled no boot',
    ...(row.service.pids ?? []).map(String),
  ]);

export function filterTrueNASServices(
  services: TrueNASServiceRow[],
  search: string,
  status: TrueNASServiceStatusFilter,
): TrueNASServiceRow[] {
  return filterByStatusAndSearch(
    services,
    search,
    status,
    mapTrueNASServiceStatus,
    serviceSearchHaystack,
  );
}

const vmSearchHaystack = (resource: Resource): string => {
  const vm = resource.truenas?.vm;
  return joinSearchTokens([
    ...resourceSearchBase(resource),
    vm?.id,
    vm?.name,
    vm?.description,
    vm?.state,
    vm?.domainState,
    vm?.cpuMode,
    vm?.cpuModel,
    vm?.bootloader,
    vm?.time,
    vm?.archType,
    vm?.machineType,
    vm?.uuid,
    ...(resource.tags ?? []),
  ]);
};

export function filterTrueNASVMs(
  vms: Resource[],
  search: string,
  status: TrueNASVMStatusFilter,
): Resource[] {
  return filterByStatusAndSearch(vms, search, status, mapTrueNASVMStatus, vmSearchHaystack);
}

const shareSearchHaystack = (resource: Resource): string => {
  const share = resource.truenas?.share;
  return joinSearchTokens([
    ...resourceSearchBase(resource),
    share?.id,
    share?.name,
    share?.protocol,
    share?.path,
    share?.dataset,
    share?.relativePath,
    share?.comment,
    share?.enabled === false ? 'disabled' : share?.enabled && 'enabled active',
    share?.readOnly === true ? 'read-only readonly' : share?.readOnly === false && 'read-write',
    share?.browsable && 'browsable',
    share?.locked && 'locked',
    share?.accessBasedEnumeration && 'access based enumeration abe',
    share?.auditEnabled && 'audit audited',
    share?.exposeSnapshots && 'snapshots',
    ...(share?.aliases ?? []),
    ...(share?.hosts ?? []),
    ...(share?.networks ?? []),
    ...(share?.security ?? []),
    ...(resource.tags ?? []),
  ]);
};

export function filterTrueNASShares(
  shares: Resource[],
  search: string,
  status: TrueNASShareStatusFilter,
): Resource[] {
  return filterByStatusAndSearch(
    shares,
    search,
    status,
    mapTrueNASShareStatus,
    shareSearchHaystack,
  );
}

const incidentSearchHaystack = (row: TrueNASIncidentRow): string => {
  const staleNotice = getPlatformResourceStaleNotice('truenas', row.resource);
  return joinSearchTokens([
    row.resourceName,
    row.resourceId,
    row.resourceType,
    row.resource.parentName,
    row.resource.platformId,
    row.resource.truenas?.hostname,
    row.severity,
    row.code,
    row.source,
    row.summary,
    row.label,
    row.category,
    row.action,
    staleNotice?.label,
    staleNotice ? 'Stale data' : undefined,
    staleNotice?.detail,
    ...(row.resource.tags ?? []),
  ]);
};

export function filterTrueNASIncidents(
  incidents: TrueNASIncidentRow[],
  search: string,
  severity: TrueNASIncidentSeverityFilter,
): TrueNASIncidentRow[] {
  return filterByStatusAndSearch(
    incidents,
    search,
    severity,
    (incident) => incident.severityBucket,
    incidentSearchHaystack,
  );
}

// Keyed by service.query's names: TrueNAS calls its SMB service cifs.
const TRUENAS_SERVICE_NAME_LABELS: Record<string, string> = {
  cifs: 'SMB',
  ftp: 'FTP',
  iscsitarget: 'iSCSI',
  nfs: 'NFS',
  nvmet: 'NVMe-oF',
  rsync: 'Rsync',
  s3: 'S3',
  smartd: 'SMART',
  smb: 'SMB',
  snmp: 'SNMP',
  ssh: 'SSH',
  ups: 'UPS',
};

export const formatTrueNASServiceName = (value: string | undefined): string => {
  const normalized = asTrimmedString(value);
  if (!normalized) return 'Unknown';
  return TRUENAS_SERVICE_NAME_LABELS[normalized.toLowerCase()] ?? normalized;
};

// Services set to start at boot that are not running, in table order.
export const listTrueNASServicesDown = (services: readonly TrueNASServiceRow[]) =>
  services.filter((row) => mapTrueNASServiceStatus(row) === 'stopped');

// Replication tasks whose latest run failed. Each run is its own recovery
// point, so an older failure that a later run made good is left out.
export const listTrueNASFailedReplications = (points: readonly RecoveryPoint[]) => {
  const latestByTask = new Map<string, RecoveryPoint>();
  for (const point of points) {
    if (mapTrueNASProtectionKind(point) !== 'replication') continue;
    const task =
      asTrimmedString(point.details?.taskId) ||
      asTrimmedString(point.details?.taskName) ||
      point.id;
    const key = `${asTrimmedString(point.details?.connectionId) ?? ''}\u0000${task}`;
    const latest = latestByTask.get(key);
    // A run with no time has not finished, so it is the task's current one.
    const at = getRecoveryPointTimestampMs(point) ?? Infinity;
    const latestAt = latest ? (getRecoveryPointTimestampMs(latest) ?? Infinity) : -Infinity;
    if (at > latestAt) latestByTask.set(key, point);
  }
  return [...latestByTask.values()].filter(
    (point) => mapTrueNASProtectionStatus(point) === 'failed',
  );
};
