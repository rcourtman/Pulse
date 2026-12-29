import {
  ensureStaleNoticeSentence,
  getResourceStaleness,
  hasUnrelatedImpairedSourceFor,
  parseValidStaleTimestampMs,
} from '@/features/platformPage/resourceStaleness';
import {
  compareStaleSourceItems,
  pickLongerReportedAge,
  resolveStaleSourceAge,
  type StaleSourceItem,
} from '@/features/platformPage/staleSourceSummary';
import type { Resource } from '@/types/resource';
import { getServerNow } from '@/utils/relativeTimeClock';
import { getResourceSourceStatus } from '@/utils/resourceSourceHealth';
import { asTrimmedString } from '@/utils/stringUtils';
import type { RecoverableArtifact, WorkloadCoverageRow } from './proxmoxBackupRecoveryModel';
import { resolveProxmoxPlatformScope } from './proxmoxPageModel';

export type BackupSourceFreshnessKind = 'stale' | 'collection-error';

interface StaleBackupSource {
  kind: BackupSourceFreshnessKind;
  provider: 'proxmox-pve' | 'proxmox-pbs';
  name: string;
  instance?: string;
  node?: string;
  age: string | null;
  lastReadingMs: number | null;
  error?: string;
  detail: string;
}

export interface BackupStaleNotice {
  kind: BackupSourceFreshnessKind;
  badge: string;
  compactBadge: string;
  detail: string;
  error?: string;
  sources: string[];
}

interface PBSServerPollStaleness {
  kind: BackupSourceFreshnessKind;
  age: string | null;
  error?: string;
  badge: string;
  detail: string;
  /** Unix ms of PBS's own last reading from `sourceStatus.pbs.lastSeen`, when valid. */
  lastReadingMs?: number;
}

const CONNECTED = new Set(['online', 'running', 'healthy', 'connected', 'ok']);
const COLLECTION_FAILURE_STATUSES = new Set(['error', 'failed', 'unauthorized']);
const IMPAIRED_HEALTH = new Set([
  'stale',
  'error',
  'failed',
  'unauthorized',
  'degraded',
  'offline',
  'unreachable',
  'unhealthy',
]);

const norm = (value: unknown): string =>
  typeof value === 'string' ? value.trim().toLowerCase() : '';

const isBackupCollectionFailure = (
  sourceStatus: string,
  connectionHealth: string,
  hasSourceError: boolean,
): boolean =>
  COLLECTION_FAILURE_STATUSES.has(sourceStatus) ||
  (sourceStatus !== 'stale' && COLLECTION_FAILURE_STATUSES.has(connectionHealth)) ||
  (hasSourceError &&
    (sourceStatus === '' || sourceStatus === 'unknown' || sourceStatus === 'pending'));

const resolveBackupStaleAge = (
  lastReadingMs: number | null,
  reportedAge: string | null,
  nowMs?: number,
): string | null =>
  nowMs === undefined
    ? reportedAge?.trim() || null
    : resolveStaleSourceAge(lastReadingMs, reportedAge, nowMs);

// A collector failure can coexist with an unrelated stale source on the same
// resource. Only the collector's own receipt can date its last successful reading.
const resolveCollectionFailureAge = (lastReadingMs: number | null, nowMs?: number) =>
  resolveStaleSourceAge(lastReadingMs, null, nowMs);

export const resolveProxmoxSourceStaleness = (
  resource: Resource,
  kind: 'proxmox' | 'pbs',
  subjectOverride?: string,
  nowMs?: number,
): {
  kind: BackupSourceFreshnessKind;
  name: string;
  age: string | null;
  lastReadingMs: number | null;
  error?: string;
  reason: string;
} | null => {
  const source = getResourceSourceStatus(resource, kind);
  const srcStatus = norm(source?.status);
  const connHealth = norm(
    kind === 'pbs' ? resource.pbs?.connectionHealth : resource.proxmox?.connectionHealth,
  );
  if (CONNECTED.has(srcStatus) && !IMPAIRED_HEALTH.has(connHealth)) return null;
  const unrelatedImpaired = hasUnrelatedImpairedSourceFor(resource, kind, {
    countSourceErrors: true,
  });
  if (!srcStatus && CONNECTED.has(connHealth) && unrelatedImpaired) {
    return null;
  }

  const staleness = !unrelatedImpaired ? getResourceStaleness(resource) : null;
  const error = asTrimmedString(source?.error);
  const resStatus = norm(resource.status);
  const impaired =
    Boolean(staleness) ||
    Boolean(error) ||
    (srcStatus !== '' &&
      srcStatus !== 'pending' &&
      srcStatus !== 'unknown' &&
      !CONNECTED.has(srcStatus)) ||
    IMPAIRED_HEALTH.has(connHealth) ||
    ((resStatus === 'offline' || resStatus === 'unknown' || resStatus === 'unreachable') &&
      !CONNECTED.has(srcStatus));
  if (!impaired) return null;

  // Distinguish explicit collection failures (error/failed/unauthorized or an
  // unpolled source error) from silent staleness so operators can tell an
  // active poll/auth failure apart from a quiet source.
  const isCollectionFailure = isBackupCollectionFailure(srcStatus, connHealth, Boolean(error));
  const freshnessKind: BackupSourceFreshnessKind = isCollectionFailure
    ? 'collection-error'
    : 'stale';

  const label = kind === 'pbs' ? 'Proxmox Backup Server' : 'Proxmox';
  const name =
    asTrimmedString(subjectOverride) ||
    (kind === 'pbs'
      ? asTrimmedString(resource.name) || asTrimmedString(resource.displayName) || resource.id
      : asTrimmedString(resource.proxmox?.nodeName) ||
        (resource.type === 'agent'
          ? asTrimmedString(resource.name)
          : asTrimmedString(resource.parentName)) ||
        asTrimmedString(resource.proxmox?.instance) ||
        asTrimmedString(resource.platformId) ||
        asTrimmedString(resource.name) ||
        'Proxmox');
  const lastReadingMs = parseValidStaleTimestampMs(source?.lastSeen);
  const age = isCollectionFailure
    ? resolveCollectionFailureAge(lastReadingMs, nowMs)
    : resolveBackupStaleAge(lastReadingMs, staleness?.age ?? null, nowMs);
  const ageSuffix = age ? ` (last report ${age} ago)` : '';
  const reason =
    error && age
      ? `No ${label} report from ${name} for ${age} (${error})`
      : error
        ? `${label} poll failed on ${name} (${error})`
        : srcStatus === 'unauthorized' || connHealth === 'unauthorized'
          ? `${label} API authentication failed on ${name}${ageSuffix}`
          : connHealth === 'error' ||
              connHealth === 'failed' ||
              srcStatus === 'error' ||
              srcStatus === 'failed'
            ? `${label} API poll failed on ${name}${ageSuffix}`
            : connHealth === 'offline' ||
                connHealth === 'unreachable' ||
                srcStatus === 'offline' ||
                resStatus === 'offline'
              ? `${label} ${kind === 'pbs' ? '' : 'node '}${name} is ${kind === 'pbs' ? 'unreachable' : 'offline'} in Pulse${ageSuffix}`
              : age
                ? `No ${label} report from ${name} for ${age}`
                : connHealth === 'degraded'
                  ? `${label} connection for ${name} is degraded`
                  : `No recent ${label} report from ${name}`;

  return { kind: freshnessKind, name, age, lastReadingMs, ...(error ? { error } : {}), reason };
};

const formatPBSServerPollStaleness = (
  kind: BackupSourceFreshnessKind,
  age: string | null,
  error?: string,
): Pick<PBSServerPollStaleness, 'badge' | 'detail'> => {
  const label = kind === 'collection-error' ? 'PBS collection failed' : 'PBS data stale';
  const badge = age ? `${label} · ${age}` : label;
  const prefix =
    kind === 'collection-error'
      ? `The last PBS collection failed.${age ? ` Last PBS reading: ${age} ago.` : ''}`
      : age
        ? `Stale (${age}).`
        : 'Stale.';
  const baseDetail = `${prefix} Capacity, forecasts and jobs are last reported values.`;
  const detail = error
    ? `${baseDetail} Last error: ${ensureStaleNoticeSentence(error)}`
    : baseDetail;
  return { badge, detail };
};

export const resolvePBSServerPollStalenessAt = (
  input: {
    kind: BackupSourceFreshnessKind;
    lastReadingMs?: number;
    reportedAge?: string | null;
    error?: string;
    badge?: string;
    detail?: string;
  },
  nowMs: number,
): Pick<PBSServerPollStaleness, 'badge' | 'detail'> => {
  const liveAge = resolveStaleSourceAge(
    input.lastReadingMs ?? null,
    input.reportedAge ?? null,
    nowMs,
  );
  if (liveAge !== null) {
    return formatPBSServerPollStaleness(input.kind, liveAge, input.error);
  }
  if (input.badge && input.detail) {
    return { badge: input.badge, detail: input.detail };
  }
  return formatPBSServerPollStaleness(input.kind, null, input.error);
};

export const getPBSServerPollStaleness = (
  server: Resource,
  nowMs?: number,
): PBSServerPollStaleness | null => {
  const source = getResourceSourceStatus(server, 'pbs');
  const srcStatus = norm(source?.status);
  const connHealth = norm(server.pbs?.connectionHealth);
  if (CONNECTED.has(srcStatus) && !IMPAIRED_HEALTH.has(connHealth)) return null;
  const unrelatedImpaired = hasUnrelatedImpairedSourceFor(server, 'pbs', {
    countSourceErrors: true,
  });
  if (!srcStatus && CONNECTED.has(connHealth) && unrelatedImpaired) {
    return null;
  }

  const staleness = !unrelatedImpaired ? getResourceStaleness(server) : null;
  const error = asTrimmedString(source?.error);
  const kind = isBackupCollectionFailure(srcStatus, connHealth, Boolean(error))
    ? 'collection-error'
    : 'stale';
  // The source stays "online" until its last reading ages out, so a failed
  // connection has to count by itself.
  const srcImpaired =
    Boolean(error) ||
    COLLECTION_FAILURE_STATUSES.has(connHealth) ||
    (srcStatus !== '' &&
      srcStatus !== 'pending' &&
      srcStatus !== 'unknown' &&
      !CONNECTED.has(srcStatus));
  const connStale = connHealth === 'stale';
  if (!srcImpaired && !connStale && !staleness) return null;

  const lastReadingMs = parseValidStaleTimestampMs(source?.lastSeen);
  const age =
    kind === 'collection-error'
      ? resolveCollectionFailureAge(lastReadingMs, nowMs)
      : resolveBackupStaleAge(lastReadingMs, staleness?.age ?? null, nowMs);
  const { badge, detail } = formatPBSServerPollStaleness(kind, age, error);

  return {
    kind,
    age,
    ...(error ? { error } : {}),
    badge,
    detail,
    ...(lastReadingMs !== null ? { lastReadingMs } : {}),
  };
};

export const isPBSServerPollStale = (server: Resource): boolean =>
  Boolean(getPBSServerPollStaleness(server));

const toStaleSource = (
  resource: Resource,
  provider: 'proxmox-pve' | 'proxmox-pbs',
  nowMs?: number,
): StaleBackupSource | null => {
  const hit = resolveProxmoxSourceStaleness(
    resource,
    provider === 'proxmox-pbs' ? 'pbs' : 'proxmox',
    undefined,
    nowMs,
  );
  if (!hit) return null;
  const isPBS = provider === 'proxmox-pbs';
  return {
    kind: hit.kind,
    provider,
    name: hit.name,
    instance: isPBS
      ? hit.name
      : asTrimmedString(resource.proxmox?.instance) ||
        asTrimmedString(resource.platformId) ||
        undefined,
    node: isPBS
      ? undefined
      : asTrimmedString(resource.proxmox?.nodeName) ||
        (resource.type === 'agent'
          ? asTrimmedString(resource.name)
          : asTrimmedString(resource.parentName)) ||
        undefined,
    age: hit.age,
    lastReadingMs: hit.lastReadingMs,
    ...(hit.error ? { error: hit.error } : {}),
    detail: hit.reason,
  };
};

const compareStaleBackupSources = (
  a: StaleBackupSource,
  b: StaleBackupSource,
  nowMs: number,
): number =>
  compareStaleSourceItems(
    { id: a.name, name: a.name, lastReadingMs: a.lastReadingMs, reportedAge: a.age },
    { id: b.name, name: b.name, lastReadingMs: b.lastReadingMs, reportedAge: b.age },
    nowMs,
  ) ||
  a.provider.localeCompare(b.provider) ||
  (a.instance ?? '').localeCompare(b.instance ?? '');

export const collectStaleBackupSources = (
  servers: readonly Resource[] | undefined,
  workloads?: readonly Resource[] | undefined,
  nowMs?: number,
): StaleBackupSource[] => {
  const byKey = new Map<string, StaleBackupSource>();
  const add = (entry: StaleBackupSource | null) => {
    if (!entry) return;
    const key = `${entry.provider}\u0000${norm(entry.instance)}\u0000${norm(entry.node || entry.name)}`;
    const existing = byKey.get(key);
    if (!existing) {
      byKey.set(key, entry);
      return;
    }
    const earliestLastReadingMs =
      existing.lastReadingMs === null
        ? entry.lastReadingMs
        : entry.lastReadingMs === null
          ? existing.lastReadingMs
          : Math.min(existing.lastReadingMs, entry.lastReadingMs);
    const preferEntry =
      entry.lastReadingMs !== null &&
      (existing.lastReadingMs === null || entry.lastReadingMs < existing.lastReadingMs);
    const mergedKind: BackupSourceFreshnessKind =
      existing.kind === 'collection-error' || entry.kind === 'collection-error'
        ? 'collection-error'
        : 'stale';
    const mergedError =
      (preferEntry ? entry.error : existing.error) ?? (preferEntry ? existing.error : entry.error);
    // A stale guest's resource-wide age may also describe an unrelated agent.
    // Merging it into an explicit failure must not reintroduce that fallback.
    const mergedAge =
      mergedKind === 'collection-error'
        ? resolveCollectionFailureAge(earliestLastReadingMs, nowMs)
        : earliestLastReadingMs !== null
          ? ((preferEntry ? entry.age : existing.age) ??
            pickLongerReportedAge(existing.age, entry.age))
          : pickLongerReportedAge(existing.age, entry.age);
    const preferred =
      mergedKind === 'collection-error' && existing.kind !== entry.kind
        ? entry.kind === 'collection-error'
          ? entry
          : existing
        : preferEntry
          ? entry
          : existing;
    byKey.set(key, {
      ...preferred,
      kind: mergedKind,
      lastReadingMs: earliestLastReadingMs,
      age: mergedAge,
      ...(mergedError ? { error: mergedError } : {}),
    });
  };
  for (const r of servers ?? []) {
    if (r.type === 'pbs') add(toStaleSource(r, 'proxmox-pbs', nowMs));
    else if (r.type === 'agent' && resolveProxmoxPlatformScope(r) === 'proxmox-pve') {
      add(toStaleSource(r, 'proxmox-pve', nowMs));
    }
  }
  for (const w of workloads ?? []) add(toStaleSource(w, 'proxmox-pve', nowMs));
  const effectiveNow = nowMs ?? getServerNow();
  return [...byKey.values()].sort((a, b) => compareStaleBackupSources(a, b, effectiveNow));
};

export const collectStaleWorkloadNotices = (
  workloads: readonly Resource[] | undefined,
  nowMs?: number,
): ReadonlyMap<string, StaleBackupSource> => {
  const map = new Map<string, StaleBackupSource>();
  for (const w of workloads ?? []) {
    const stale = toStaleSource(w, 'proxmox-pve', nowMs);
    if (stale) map.set(w.id, stale);
  }
  return map;
};

const disambiguatedBackupSourceName = (
  source: StaleBackupSource,
  nameCounts: ReadonlyMap<string, number>,
): string => {
  if ((nameCounts.get(norm(source.name)) ?? 0) <= 1) return source.name;
  if (
    source.provider === 'proxmox-pve' &&
    source.instance &&
    norm(source.instance) !== norm(source.name)
  ) {
    return `${source.name} (${source.instance})`;
  }
  return `${source.name} (${source.provider === 'proxmox-pbs' ? 'PBS' : 'PVE'})`;
};

const countBackupSourceNames = (sources: readonly StaleBackupSource[]): Map<string, number> => {
  const counts = new Map<string, number>();
  for (const source of sources) {
    const key = norm(source.name);
    counts.set(key, (counts.get(key) ?? 0) + 1);
  }
  return counts;
};

export const toStaleBackupSourceItems = (
  sources: readonly StaleBackupSource[],
  disambiguationPool: readonly StaleBackupSource[] = sources,
): StaleSourceItem[] => {
  const nameCounts = countBackupSourceNames(disambiguationPool);
  return sources.map((source) => ({
    id: `${source.provider}:${source.instance ?? ''}:${source.node ?? source.name}`,
    name: disambiguatedBackupSourceName(source, nameCounts),
    lastReadingMs: source.lastReadingMs,
    reportedAge: source.age,
  }));
};

export const describeStaleBackupSources = (
  sources: readonly StaleBackupSource[],
  nowMs?: number,
): string | null => {
  if (sources.length === 0) return null;
  const effectiveNow = nowMs ?? getServerNow();
  const ordered = [...sources].sort((a, b) => compareStaleBackupSources(a, b, effectiveNow));
  const nameCounts = countBackupSourceNames(ordered);
  const labels = ordered.slice(0, 3).map((s) => {
    const displayName = disambiguatedBackupSourceName(s, nameCounts);
    const age = resolveBackupStaleAge(s.lastReadingMs, s.age, nowMs);
    return age ? `${displayName} (${age})` : displayName;
  });
  if (ordered.length > 3) labels.push(`${ordered.length - 3} more`);
  const list =
    labels.length === 1 ? labels[0] : `${labels.slice(0, -1).join(', ')} and ${labels.at(-1)}`;
  return `Backup telemetry is stale for ${list}. Protection status, job counts, and restore points show the last values received before polling stopped.`;
};

const matchesPVE = (
  source: StaleBackupSource,
  instance: string | undefined,
  nodes: readonly (string | undefined)[],
): boolean => {
  if (source.provider !== 'proxmox-pve') return false;
  const si = norm(source.instance);
  const ti = norm(instance);
  if (si && ti && si !== ti) return false;
  const sn = norm(source.node || source.name);
  const tn = nodes.map(norm).filter(Boolean);
  return sn && tn.length > 0 ? tn.includes(sn) : Boolean(si && ti && si === ti);
};

const matchesPBS = (source: StaleBackupSource, scope: string | undefined): boolean => {
  if (source.provider !== 'proxmox-pbs') return false;
  const t = norm(scope);
  return Boolean(t && (t === norm(source.name) || t === norm(source.instance)));
};

const toNotice = (
  matches: readonly StaleBackupSource[],
  suffix: string,
  nowMs?: number,
): BackupStaleNotice | null => {
  if (matches.length === 0) return null;
  const effectiveNow = nowMs ?? getServerNow();
  const ordered = [...matches].sort((a, b) => compareStaleBackupSources(a, b, effectiveNow));
  const collectionFailed = ordered.some((m) => m.kind === 'collection-error');
  const kind: BackupSourceFreshnessKind = collectionFailed ? 'collection-error' : 'stale';
  // Date failed-poll badges strictly from failed sources so a quiet sibling
  // source never invents an age for a never-read failed collection.
  const agePool = collectionFailed ? ordered.filter((m) => m.kind === 'collection-error') : ordered;
  const longestSilenceSource =
    agePool.find((m) => m.lastReadingMs !== null || m.age !== null) ?? agePool[0];
  const age = collectionFailed
    ? resolveCollectionFailureAge(longestSilenceSource.lastReadingMs, nowMs)
    : resolveBackupStaleAge(longestSilenceSource.lastReadingMs, longestSilenceSource.age, nowMs);
  const error =
    (collectionFailed ? agePool.find((m) => m.error)?.error : undefined) ??
    ordered.find((m) => m.error)?.error;
  return {
    kind,
    badge: collectionFailed
      ? age
        ? `Poll failed · ${age}`
        : 'Poll failed'
      : age
        ? `Stale · ${age}`
        : 'Stale data',
    compactBadge: collectionFailed ? 'Poll failed' : 'Stale',
    detail: `${ordered.map((m) => m.detail).join('. ')} — ${suffix}`,
    ...(error ? { error } : {}),
    sources: ordered.map((m) => m.name),
  };
};

const workloadNodes = (w: { nativeNode?: string; node?: string; nativeNodeAliases?: string[] }) => [
  w.nativeNode,
  w.node,
  ...(w.nativeNodeAliases ?? []),
];

export const getCoverageRowStaleNotice = (
  row: WorkloadCoverageRow,
  staleSources: readonly StaleBackupSource[],
  staleWorkloads?: ReadonlyMap<string, StaleBackupSource>,
  nowMs?: number,
): BackupStaleNotice | null => {
  const seen = new Map<string, StaleBackupSource>();
  const push = (s: StaleBackupSource | undefined) => {
    if (s) seen.set(`${s.provider}\0${norm(s.name)}`, s);
  };
  if (row.workload.resourceId) push(staleWorkloads?.get(row.workload.resourceId));
  const nodes = workloadNodes(row.workload);
  const pbsScopes = [
    ...(row.protectionPosture?.providerStates ?? [])
      .filter((s) => s.provider === 'proxmox-pbs')
      .map((s) => s.scope),
    ...row.artifacts.filter((a) => a.sourceKind === 'pbs').map((a) => a.locationConnection),
  ];
  for (const s of staleSources) {
    if (matchesPVE(s, row.workload.instance, nodes) || pbsScopes.some((sc) => matchesPBS(s, sc))) {
      push(s);
    }
  }
  return toNotice(
    [...seen.values()],
    'protection status and restore points show the last values received.',
    nowMs,
  );
};

export const hasStaleTextMatch = (notice: BackupStaleNotice | null, term: string): boolean => {
  if (!term || !notice) return false;
  const keywords =
    notice.kind === 'collection-error'
      ? 'poll failed collection error collection failed stale stale data'
      : 'stale stale data';
  return `${notice.badge} ${notice.detail} ${notice.error ?? ''} ${keywords}`
    .toLowerCase()
    .includes(term);
};

export const getArtifactStaleNotice = (
  artifact: RecoverableArtifact,
  staleSources: readonly StaleBackupSource[],
  nowMs?: number,
): BackupStaleNotice | null => {
  if (!staleSources.length) return null;
  const isPBS = artifact.sourceKind === 'pbs';
  const scope =
    artifact.locationConnection || (isPBS ? artifact.location.split('/')[0] : undefined);
  const nodes = workloadNodes(artifact.workload);
  return toNotice(
    staleSources.filter((s) =>
      isPBS ? matchesPBS(s, scope) : matchesPVE(s, artifact.workload.instance || scope, nodes),
    ),
    'newer backups or prunes may not appear yet.',
    nowMs,
  );
};
