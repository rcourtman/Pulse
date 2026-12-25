import type { Resource } from '@/types/resource';
import {
  getSourceLastReadingMs,
  resolveStaleSourceAge,
} from '@/features/platformPage/staleSourceSummary';
import { getServerNow } from '@/utils/relativeTimeClock';
import {
  getResourceSourceStatus,
  hasUnrelatedImpairedSourceFor,
} from '@/utils/resourceSourceHealth';
import { asTrimmedString } from '@/utils/stringUtils';

// Why a TrueNAS dataset is unavailable, from its state tag (datasetStateTag in
// internal/truenas/provider.go). Locked and unmounted datasets raise incidents
// too, which callers prefer when present. Read-only is not a fault, so it is
// not listed. Shares and apps carry their own state tags, so only dataset
// resources should be read this way.
const TRUENAS_DATASET_STATE_SUMMARIES: Record<string, string> = {
  'state:locked': 'Dataset is locked',
  'state:unmounted': 'Dataset is not mounted',
};

export const getTrueNASDatasetStateSummary = (
  tags: readonly string[] | undefined,
): string | null => {
  for (const tag of tags ?? []) {
    const summary = TRUENAS_DATASET_STATE_SUMMARIES[tag.trim().toLowerCase()];
    if (summary) return summary;
  }
  return null;
};

const CONNECTED_STATUS = /^(online|running|healthy|connected|ok)$/i;
const ERROR_STATUS = /^(error|failed|unauthorized)$/i;

export type ProviderStaleNotice = {
  badge: string;
  detail: string;
  error?: string;
};

export type TrueNASStaleNoticeKind = 'collection-error' | 'stale';

export type TrueNASStaleNotice = ProviderStaleNotice & {
  kind?: TrueNASStaleNoticeKind;
  age?: string;
  lastReadingMs?: number | null;
};

// The poller keeps the last readings when a poll fails, and stamps the reason
// on them until a poll succeeds. Once they are stale, that is a failed
// collection, not a quiet one.
export const resolveTrueNASSourceEntry = <T extends { status?: unknown; error?: unknown }>(
  entry: T | undefined,
): T | undefined =>
  entry && asTrimmedString(entry.error) && /^stale$/i.test(asTrimmedString(entry.status) ?? '')
    ? { ...entry, status: 'error' }
    : entry;

const isTrueNASCollectionFailureStatus = (status: unknown): boolean =>
  typeof status === 'string' && ERROR_STATUS.test(status.trim());

// A failed collection says so on its rows, matching the "collections failed"
// banners above them. Silent staleness keeps "Stale data".
const TRUENAS_COLLECTION_ERROR_BADGE = 'Collection error';

export const formatTrueNASStaleBadge = (
  notice: Pick<TrueNASStaleNotice, 'badge' | 'age'>,
): string => {
  const age = asTrimmedString(notice.age);
  return age ? `${notice.badge} · ${age}` : notice.badge;
};

// Phones abbreviate only the quiet-source label. A failed collection keeps its
// whole label so the failure stays distinguishable from staleness; callers show
// the reading age beside either form.
export const getTrueNASStaleCompactLabel = (
  notice: Pick<TrueNASStaleNotice, 'badge' | 'kind'>,
): string => (notice.kind === 'collection-error' ? notice.badge : 'Stale');

export const buildProviderStaleNotice = (
  entry: { status?: unknown; error?: unknown } | undefined,
  provider: string,
): ProviderStaleNotice | null => {
  const status = typeof entry?.status === 'string' ? entry.status.trim() : '';
  if (!entry || CONNECTED_STATUS.test(status)) return null;
  const error = asTrimmedString(entry.error);
  const prefix = ERROR_STATUS.test(status)
    ? !error && status.toLowerCase() === 'unauthorized'
      ? `${provider} authentication failed`
      : `${provider} collection error`
    : `${provider} has not updated this recently`;
  return {
    badge: 'Stale data',
    detail: error ? `${prefix}: ${error}` : prefix,
    ...(error ? { error } : {}),
  };
};

const getHealthStaleness = (
  resource: Pick<Resource, 'health'> | undefined | null,
): { age: string | null } | null => {
  const health = resource?.health;
  if (!health) return null;
  const reason = health.reasons?.find((entry) => entry.code === 'telemetry_stale');
  if (!reason && health.verdict !== 'stale') return null;
  const age = asTrimmedString(reason?.detail) || null;
  return { age };
};

// Prefer top-level sourceStatus written by live WebSocket and REST adaptation,
// falling back to platformData.sourceStatus for older fixtures so live recovery
// clears a stale REST copy without waiting for a reload.
export const getTrueNASProviderSourceNotice = (resource: Resource): TrueNASStaleNotice | null => {
  const entry = resolveTrueNASSourceEntry(
    resource.sourceStatus?.truenas ?? getResourceSourceStatus(resource, 'truenas'),
  );
  const status = typeof entry?.status === 'string' ? entry.status.trim().toLowerCase() : '';
  if (status === 'pending' && !asTrimmedString(entry?.error)) return null;
  const notice = buildProviderStaleNotice(entry, 'TrueNAS');
  if (!notice) return null;
  const collectionError = isTrueNASCollectionFailureStatus(entry?.status);
  return {
    ...notice,
    badge: collectionError ? TRUENAS_COLLECTION_ERROR_BADGE : notice.badge,
    kind: collectionError ? 'collection-error' : 'stale',
  };
};

export const getTrueNASStaleNotice = (
  resource: Resource,
  nowMs = getServerNow(),
): TrueNASStaleNotice | null => {
  const providerNotice = getTrueNASProviderSourceNotice(resource);
  const unrelatedImpaired = hasUnrelatedImpairedSourceFor(resource, 'truenas', {
    countSourceErrors: true,
  });
  const healthStale = unrelatedImpaired ? null : getHealthStaleness(resource);
  const lastReadingMs = getSourceLastReadingMs(resource, 'truenas');
  const reportedAge = healthStale?.age ?? null;
  const age = resolveStaleSourceAge(lastReadingMs, reportedAge, nowMs);
  if (providerNotice) {
    const detail =
      age && !providerNotice.detail.includes(age)
        ? `${providerNotice.detail} (last report ${age} ago)`
        : providerNotice.detail;
    return {
      ...providerNotice,
      detail,
      ...(age ? { age } : {}),
      ...(lastReadingMs !== null ? { lastReadingMs } : {}),
    };
  }
  if (!healthStale) return null;
  return {
    badge: 'Stale data',
    kind: 'stale',
    detail: age
      ? `No TrueNAS report for ${age} — showing the last values received.`
      : 'TrueNAS has not updated this recently',
    ...(age ? { age } : {}),
    ...(lastReadingMs !== null ? { lastReadingMs } : {}),
  };
};

export const isTrueNASSourceImpaired = (resource: Resource): boolean =>
  getTrueNASStaleNotice(resource) !== null;
