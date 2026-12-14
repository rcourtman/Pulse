import type { Resource } from '@/types/resource';
import { formatRelativeTime } from '@/utils/format';
import { getServerNow } from '@/utils/relativeTimeClock';
import { getResourceSourceStatus, hasImpairedResourceSource } from '@/utils/resourceSourceHealth';
import { normalizeSourcePlatformKey } from '@/utils/sourcePlatforms';
import { asTrimmedString } from '@/utils/stringUtils';
import { buildProviderStaleNotice } from '@/utils/truenasDatasetState';

interface ResourceStaleness {
  // Backend-formatted age of the last report, e.g. "9m" or "1h"; null when
  // the backend did not say.
  age: string | null;
  label: string;
}

type PlatformStaleNoticePlatform = 'docker' | 'kubernetes' | 'truenas' | 'vmware';

interface PlatformResourceStaleNotice {
  label: string;
  detail: string;
  age?: string;
  lastReadingMs?: number;
}

interface ResolvedResourceStaleAge {
  age: string | null;
  lastReadingMs: number | null;
}

const MIN_VALID_STALE_TIMESTAMP_MS = Date.UTC(2000, 0, 1);
const REPORTED_STALE_AGE_UNIT_MS: Record<string, number> = {
  s: 1_000,
  m: 60_000,
  h: 3_600_000,
  d: 86_400_000,
  w: 7 * 86_400_000,
};
const REPORTED_STALE_AGE_FULL_PATTERN = /^\s*(?:\d+\s*[smhdw]\s*)+$/i;
const REPORTED_STALE_AGE_TOKEN_PATTERN = /(\d+)\s*([smhdw])/gi;

// Go encodes an unset time.Time as year 0001; reject anything before 2000 so
// zero-time placeholders never fabricate a 2025-year silence age.
export const parseValidStaleTimestampMs = (lastSeen: unknown): number | null => {
  if (typeof lastSeen !== 'string' || !lastSeen.trim()) return null;
  const ms = Date.parse(lastSeen);
  if (!Number.isFinite(ms) || ms < MIN_VALID_STALE_TIMESTAMP_MS) return null;
  return ms;
};

const parseReportedStaleAgeMs = (age: string | null | undefined): number | null => {
  if (typeof age !== 'string') return null;
  const trimmed = age.trim();
  if (!trimmed || !REPORTED_STALE_AGE_FULL_PATTERN.test(trimmed)) return null;
  let totalMs = 0;
  REPORTED_STALE_AGE_TOKEN_PATTERN.lastIndex = 0;
  let match: RegExpExecArray | null;
  while ((match = REPORTED_STALE_AGE_TOKEN_PATTERN.exec(trimmed)) !== null) {
    const value = Number.parseInt(match[1], 10);
    const unitMs = REPORTED_STALE_AGE_UNIT_MS[match[2].toLowerCase()];
    if (!Number.isFinite(value) || !unitMs) return null;
    totalMs += value * unitMs;
  }
  return Number.isFinite(totalMs) ? totalMs : null;
};

const formatCompactSilenceAge = (lastReadingMs: number, nowMs: number): string | null => {
  const rel = formatRelativeTime(lastReadingMs, { compact: true, emptyText: '', now: nowMs });
  if (!rel || rel === 'just now' || rel === '—') return null;
  return rel.replace(/\s+ago$/i, '').trim() || null;
};

// Resolve a compact silence age ("25m", "3h") from a provider source's own
// lastSeen timestamp and any backend-reported telemetry_stale age. Prefers the
// live-ticking timestamp once it reaches or passes the backend age so row
// badges and open drawers stay in lockstep with the top stale banner.
export const resolveResourceStaleAge = (
  lastSeen: unknown,
  reportedAge: string | null | undefined,
  nowMs = getServerNow(),
): ResolvedResourceStaleAge => {
  const lastReadingMs = parseValidStaleTimestampMs(lastSeen);
  if (lastReadingMs !== null) {
    const liveAge = formatCompactSilenceAge(lastReadingMs, nowMs);
    const reportedMs = parseReportedStaleAgeMs(reportedAge);
    const elapsedMs = nowMs - lastReadingMs;
    if (liveAge !== null && (reportedMs === null || elapsedMs >= reportedMs)) {
      return { age: liveAge, lastReadingMs };
    }
  }
  return {
    age: reportedAge?.trim() || null,
    lastReadingMs,
  };
};

const DOCKER_ERROR_SOURCE_STATUSES = new Set(['error', 'failed', 'unauthorized']);
const PROVIDER_COLLECTION_ERROR_STATUSES = DOCKER_ERROR_SOURCE_STATUSES;
export const DOCKER_COLLECTION_ERROR_LABEL = 'Collection error';
export const PROVIDER_COLLECTION_ERROR_LABEL = 'Collection error';
const CONNECTED_PROVIDER_STATUSES = new Set(['online', 'running', 'healthy', 'connected', 'ok']);
const QUIET_PROVIDER_STATUSES = new Set(['pending', 'unknown']);

interface UnrelatedImpairedSourceOptions {
  // Also treat an unrelated source that carries an error as impaired, even
  // when its delivery status still reads as connected or quiet.
  countSourceErrors?: boolean;
}

// The single rule every page uses to decide whether backend health staleness
// may belong to a source other than the one a notice is about. Keys and the
// target are compared after alias normalization, so `pmg`, `proxmox-pmg`,
// `proxmox`, `pve` and `proxmox-pve` all name their own source and never
// count as unrelated. Quiet pending/unknown entries never count.
export const hasUnrelatedImpairedSourceFor = (
  resource: Resource,
  targetSource: string,
  options: UnrelatedImpairedSourceOptions = {},
): boolean => {
  const normalizedTarget =
    normalizeSourcePlatformKey(targetSource) || targetSource.trim().toLowerCase();
  const checkMap = (sourceStatus: Record<string, unknown> | undefined): boolean => {
    if (!sourceStatus) return false;
    for (const [key, value] of Object.entries(sourceStatus)) {
      const normalizedKey = normalizeSourcePlatformKey(key) || key.trim().toLowerCase();
      if (normalizedKey === normalizedTarget) continue;
      if (!value || typeof value !== 'object') continue;
      const entry = value as { status?: unknown; error?: unknown };
      if (options.countSourceErrors && asTrimmedString(entry.error)) return true;
      const status = typeof entry.status === 'string' ? entry.status.trim().toLowerCase() : '';
      if (
        status &&
        !CONNECTED_PROVIDER_STATUSES.has(status) &&
        !QUIET_PROVIDER_STATUSES.has(status)
      ) {
        return true;
      }
    }
    return false;
  };
  return (
    checkMap(resource.sourceStatus as Record<string, unknown> | undefined) ||
    checkMap(
      (resource.platformData?.sourceStatus as Record<string, unknown> | undefined) ?? undefined,
    )
  );
};

const normalizeToken = (value: unknown): string =>
  typeof value === 'string'
    ? value
        .trim()
        .toLowerCase()
        .replace(/[\s_-]/g, '')
    : '';

export const ensureStaleNoticeSentence = (value: string): string => {
  const trimmed = value.trim();
  if (!trimmed) return '';
  return /[.!?]$/.test(trimmed) ? trimmed : `${trimmed}.`;
};

// The backend owns staleness: a resource whose sources stopped reporting
// carries a `telemetry_stale` health reason with the age, either as the reason
// for a `stale` verdict or behind an alert that outranks it. Tables use this
// to stop presenting the last received metrics as live.
export const getResourceStaleness = (
  resource: Pick<Resource, 'health'> | undefined | null,
): ResourceStaleness | null => {
  const health = resource?.health;
  if (!health) return null;
  const reason = health.reasons?.find((entry) => entry.code === 'telemetry_stale');
  if (!reason && health.verdict !== 'stale') return null;
  const age = reason?.detail?.trim() || null;
  return { age, label: age ? `No report for ${age}` : 'No recent report' };
};

// Use the same source attribution for Kubernetes inventory and retained alerts.
export const KUBERNETES_STALE_READINGS_LABEL = 'Stale data';
export const KUBERNETES_COLLECTION_ERROR_LABEL = 'Collection error';
export const KUBERNETES_COLLECTION_DEGRADED_LABEL = 'Collection degraded';

type KubernetesSourceFreshnessKind = 'stale' | 'error' | 'degraded';

export type KubernetesSourceFreshnessNotice = {
  kind: KubernetesSourceFreshnessKind;
  label: string;
  detail: string;
  age?: string;
  lastReadingMs?: number;
  error?: string;
};

const KUBERNETES_COLLECTION_ERROR_STATUSES = new Set([
  'error',
  'failed',
  'unauthorized',
  'offline',
  'unreachable',
  'disconnected',
]);

const KUBERNETES_COLLECTION_DEGRADED_STATUSES = new Set(['degraded', 'warning']);

const hasOtherImpairedSourceStatus = (resource: Resource): boolean => {
  const sources = new Set<string>([
    ...(resource.sourceStatus ? Object.keys(resource.sourceStatus) : []),
    ...(resource.platformData?.sourceStatus &&
    typeof resource.platformData.sourceStatus === 'object'
      ? Object.keys(resource.platformData.sourceStatus as Record<string, unknown>)
      : []),
  ]);
  for (const source of sources) {
    if (normalizeToken(source) === 'kubernetes') continue;
    if (hasImpairedResourceSource(resource, source)) return true;
  }
  return false;
};

export const hasStaleKubernetesReadings = (resource: Resource): boolean => {
  const k8sSource = getResourceSourceStatus(resource, 'kubernetes');
  if (k8sSource) {
    return normalizeToken(k8sSource.status) === 'stale';
  }
  if (hasOtherImpairedSourceStatus(resource)) return false;
  return Boolean(getResourceStaleness(resource));
};

export const getKubernetesSourceError = (resource: Resource): string =>
  asTrimmedString(getResourceSourceStatus(resource, 'kubernetes')?.error) ?? '';

export const getKubernetesSourceFreshnessKind = (
  resource: Resource,
): KubernetesSourceFreshnessNotice['kind'] | null => {
  if (hasStaleKubernetesReadings(resource)) return 'stale';
  const status = normalizeToken(getResourceSourceStatus(resource, 'kubernetes')?.status);
  if (KUBERNETES_COLLECTION_ERROR_STATUSES.has(status)) return 'error';
  if (KUBERNETES_COLLECTION_DEGRADED_STATUSES.has(status)) return 'degraded';
  return null;
};

export const getKubernetesSourceFreshnessNotice = (
  resource: Resource,
  nowMs = getServerNow(),
): KubernetesSourceFreshnessNotice | null => {
  const kind = getKubernetesSourceFreshnessKind(resource);
  if (!kind) return null;
  const sourceError = getKubernetesSourceError(resource);
  if (kind === 'stale') {
    const k8sLastSeen = getResourceSourceStatus(resource, 'kubernetes')?.lastSeen;
    const { age, lastReadingMs } = resolveResourceStaleAge(
      k8sLastSeen,
      getResourceStaleness(resource)?.age ?? null,
      nowMs,
    );
    const base = age
      ? `No Kubernetes report for ${age} — showing the last values received.`
      : 'Showing the last Kubernetes report — no fresh update received recently.';
    const detail = sourceError ? `${base} Last error: ${sourceError}` : base;
    return {
      kind: 'stale',
      label: KUBERNETES_STALE_READINGS_LABEL,
      detail,
      ...(age ? { age } : {}),
      ...(lastReadingMs !== null ? { lastReadingMs } : {}),
      ...(sourceError ? { error: sourceError } : {}),
    };
  }

  const isError = kind === 'error';
  const label = isError ? KUBERNETES_COLLECTION_ERROR_LABEL : KUBERNETES_COLLECTION_DEGRADED_LABEL;
  const base = isError
    ? 'Kubernetes collection error — showing the last report received.'
    : 'Kubernetes collection is degraded — showing the last report received.';
  const detail = sourceError ? `${base} Last error: ${sourceError}` : base;
  return {
    kind,
    label,
    detail,
    ...(sourceError ? { error: sourceError } : {}),
  };
};

// Shared stale-reading notice for cross-platform record tables (Alerts/Health
// and Activity) without coupling shared primitives to every platform page model.
export const getPlatformResourceStaleNotice = (
  platform: PlatformStaleNoticePlatform,
  resource: Resource | undefined | null,
  nowMs = getServerNow(),
): PlatformResourceStaleNotice | null => {
  if (!resource) return null;

  if (platform === 'docker') {
    const dockerSource = getResourceSourceStatus(resource, 'docker');
    const dockerStatus = normalizeToken(dockerSource?.status);
    // An alert's resource can also have an agent sighting. Neither that
    // sighting nor the resource-wide health age measures Docker report silence.
    const isStale = dockerStatus === 'stale';
    const isError = DOCKER_ERROR_SOURCE_STATUSES.has(dockerStatus);
    if (!isStale && !isError) return null;
    const { age, lastReadingMs } = resolveResourceStaleAge(dockerSource?.lastSeen, null, nowMs);
    const sourceError = asTrimmedString(dockerSource?.error);
    if (isError) {
      const base = 'Docker collection error — showing the last report received.';
      const withError = sourceError ? `${base} Last error: ${sourceError}` : base;
      const detail = age
        ? `${ensureStaleNoticeSentence(withError)} Last Docker report: ${age} ago`
        : withError;
      return {
        label: DOCKER_COLLECTION_ERROR_LABEL,
        detail,
        ...(age ? { age } : {}),
        ...(lastReadingMs !== null ? { lastReadingMs } : {}),
      };
    }
    const base = age
      ? `No Docker report for ${age} — showing the last values received.`
      : 'Showing the last Docker report — no fresh update received recently.';
    return {
      label: 'Stale data',
      detail: sourceError ? `${base} Last error: ${sourceError}` : base,
      ...(age ? { age } : {}),
      ...(lastReadingMs !== null ? { lastReadingMs } : {}),
    };
  }

  if (platform === 'kubernetes') {
    const notice = getKubernetesSourceFreshnessNotice(resource, nowMs);
    if (!notice) return null;
    const { kind, label, detail, age, lastReadingMs } = notice;
    if (kind === 'stale') {
      return {
        label,
        detail,
        ...(age ? { age } : {}),
        ...(lastReadingMs ? { lastReadingMs } : {}),
      };
    }

    // Keep the age on alert rows when we know it. A collection failure can
    // coexist with staleness elsewhere; use only the Kubernetes report time.
    const reading = resolveResourceStaleAge(
      getResourceSourceStatus(resource, 'kubernetes')?.lastSeen,
      null,
      nowMs,
    );
    return {
      label,
      detail: reading.age
        ? `${ensureStaleNoticeSentence(detail)} Last Kubernetes report: ${reading.age} ago`
        : detail,
      ...(reading.age ? { age: reading.age } : {}),
      ...(reading.lastReadingMs !== null ? { lastReadingMs: reading.lastReadingMs } : {}),
    };
  }

  const healthStale = getResourceStaleness(resource);
  const reportedAge = healthStale?.age ?? null;
  const providerLabel = platform === 'truenas' ? 'TrueNAS' : 'vCenter';
  const sourceEntry =
    platform === 'truenas'
      ? (resource.sourceStatus?.truenas ?? getResourceSourceStatus(resource, 'truenas'))
      : (resource.sourceStatus?.vmware ??
        resource.sourceStatus?.['vmware-vsphere'] ??
        getResourceSourceStatus(resource, 'vmware-vsphere'));
  if (platform === 'vmware') {
    const entryStatus =
      typeof sourceEntry?.status === 'string' ? sourceEntry.status.trim().toLowerCase() : '';
    if (CONNECTED_PROVIDER_STATUSES.has(entryStatus)) return null;
    if (QUIET_PROVIDER_STATUSES.has(entryStatus) && !asTrimmedString(sourceEntry?.error)) {
      return null;
    }
  }
  const providerNotice = buildProviderStaleNotice(sourceEntry, providerLabel);
  if (providerNotice) {
    const entryStatus =
      typeof sourceEntry?.status === 'string' ? sourceEntry.status.trim().toLowerCase() : '';
    const isCollectionError = PROVIDER_COLLECTION_ERROR_STATUSES.has(entryStatus);
    const targetSource = platform === 'truenas' ? 'truenas' : 'vmware-vsphere';
    // Never borrow an unrelated impaired source's aggregate telemetry_stale age
    // onto a provider notice that has no valid lastSeen of its own.
    const safeReportedAge = hasUnrelatedImpairedSourceFor(resource, targetSource, {
      countSourceErrors: true,
    })
      ? null
      : reportedAge;
    const { age, lastReadingMs } = resolveResourceStaleAge(
      sourceEntry?.lastSeen,
      safeReportedAge,
      nowMs,
    );
    const detail =
      age && !providerNotice.detail.includes(age)
        ? `${providerNotice.detail} (last report ${age} ago)`
        : providerNotice.detail;
    return {
      label: isCollectionError ? PROVIDER_COLLECTION_ERROR_LABEL : providerNotice.badge,
      detail,
      ...(age ? { age } : {}),
      ...(lastReadingMs !== null ? { lastReadingMs } : {}),
    };
  }
  if (
    !healthStale ||
    (platform === 'vmware' && hasUnrelatedImpairedSourceFor(resource, 'vmware-vsphere'))
  ) {
    return null;
  }
  const { age } = resolveResourceStaleAge(undefined, reportedAge, nowMs);
  return {
    label: 'Stale data',
    detail: age
      ? `No ${providerLabel} report for ${age} — showing the last values received.`
      : `${providerLabel} has not updated this recently.`,
    ...(age ? { age } : {}),
  };
};
