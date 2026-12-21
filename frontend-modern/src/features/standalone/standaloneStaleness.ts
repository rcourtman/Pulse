import type { Resource } from '@/types/resource';
import {
  getResourceStaleness,
  hasUnrelatedImpairedSourceFor,
} from '@/features/platformPage/resourceStaleness';
import {
  STALE_SOURCE_ITEMS_NAMED,
  compareStaleSourceItems,
  parseStaleReportedAgeMs,
  pickLongerReportedAge,
  type StaleSourceItem,
} from '@/features/platformPage/staleSourceSummary';
import {
  HOST_AGENT_COLLECTION_FAILED_REASON,
  HOST_AGENT_STOPPED_REPORTING_REASON,
} from '@/components/Infrastructure/resourceDetailMappers';
import { getAgentFirstReportStatusIndicator } from '@/utils/agentResources';
import { formatRelativeTime } from '@/utils/format';
import { getServerNow } from '@/utils/relativeTimeClock';
import { getResourceSourceStatus } from '@/utils/resourceSourceHealth';
import { getSimpleStatusIndicator, type StatusIndicator } from '@/utils/status';
import { asTrimmedString } from '@/utils/stringUtils';
import { getStandaloneResourceStatusIndicator } from './standalonePageModel';

const AGENT_REPORT_STALE_AFTER_MS = 5 * 60 * 1000;
const MIN_VALID_TIMESTAMP_MS = Date.UTC(2000, 0, 1);
const HEALTHY_AGENT_STATUSES = new Set(['online', 'running', 'healthy', 'connected', 'ok']);
const QUIET_AGENT_STATUSES = new Set(['pending', 'unknown']);
const COLLECTION_ERROR_AGENT_STATUSES = new Set(['error', 'failed', 'unauthorized']);
const COLLECTION_ERROR_LABEL = 'Collection error';

export type StandaloneFreshnessKind = 'stale' | 'collection-error';

export interface StandaloneStaleNotice {
  kind: StandaloneFreshnessKind;
  badge: string;
  compactBadge: string;
  age: string | null;
  lastReadingMs?: number | null;
  detail: string;
  /** Static lead sentence announced once inside role="status". */
  detailLead: string;
  /** Live-ticking remainder rendered inside aria-live="off". */
  detailBody: string;
  cueTitle: string;
  error?: string;
}

interface StandaloneStaleBannerParts {
  lead: string;
  detail: string;
}

export interface StandaloneStaleSourceEntry {
  name: string;
  age: string | null;
  lastReadingMs?: number | null;
}

// Go encodes an unset time.Time as year 1 ("0001-01-01T00:00:00Z"); treat
// anything before 2000 as unset so never-reported hosts never display ~740000d.
export const parseStandaloneTimestampMs = (value: unknown): number | null => {
  if (typeof value === 'number') {
    return Number.isFinite(value) && value >= MIN_VALID_TIMESTAMP_MS ? value : null;
  }
  const trimmed = asTrimmedString(value);
  if (!trimmed) return null;
  const ms = Date.parse(trimmed);
  return Number.isFinite(ms) && ms >= MIN_VALID_TIMESTAMP_MS ? ms : null;
};

const formatCompactRelative = (ms: number | null, nowMs: number): string =>
  ms === null ? '' : formatRelativeTime(ms, { compact: true, emptyText: '', now: nowMs });

const formatCompactAgeFromMs = (ms: number | null, nowMs: number): string | null => {
  const rel = formatCompactRelative(ms, nowMs);
  if (!rel || rel === 'just now' || rel === '—') return null;
  return rel.replace(/\s+ago$/i, '').trim() || null;
};

const resolveStaleAgeAndTimestamp = (
  candidateMs: number | null,
  reportedAge: string | null,
  nowMs: number,
): { age: string | null; lastReadingMs: number | null; rel: string } => {
  const rel = formatCompactRelative(candidateMs, nowMs);
  const relAge = formatCompactAgeFromMs(candidateMs, nowMs);
  const reportedMs = parseStaleReportedAgeMs(reportedAge);
  const elapsedMs = candidateMs !== null ? nowMs - candidateMs : null;

  if (
    candidateMs !== null &&
    relAge !== null &&
    elapsedMs !== null &&
    (reportedMs === null || elapsedMs >= reportedMs)
  ) {
    return { age: relAge, lastReadingMs: candidateMs, rel };
  }
  if (reportedAge) {
    return { age: reportedAge, lastReadingMs: null, rel: '' };
  }
  return { age: null, lastReadingMs: null, rel };
};

const getAgentSourceEntry = (resource: Resource) =>
  getResourceSourceStatus(resource, 'agent') ?? resource.sourceStatus?.agent;

const isAgentSourceConnected = (resource: Resource): boolean => {
  const entry = getAgentSourceEntry(resource);
  if (!entry || asTrimmedString(entry.error)) return false;
  const status = (asTrimmedString(entry.status) ?? '').toLowerCase();
  return HEALTHY_AGENT_STATUSES.has(status);
};

const isAgentSourceImpaired = (resource: Resource, ignorePendingAndOffline = true): boolean => {
  const entry = getAgentSourceEntry(resource);
  if (!entry) return false;
  if (asTrimmedString(entry.error)) return true;
  const status = (asTrimmedString(entry.status) ?? '').toLowerCase();
  if (!status || HEALTHY_AGENT_STATUSES.has(status) || QUIET_AGENT_STATUSES.has(status)) {
    return false;
  }
  return !ignorePendingAndOffline || status !== 'offline';
};

const isBackendHealthStaleForAgent = (
  resource: Resource,
  healthStale: ReturnType<typeof getResourceStaleness>,
): boolean =>
  Boolean(healthStale) &&
  !isAgentSourceConnected(resource) &&
  !hasUnrelatedImpairedSourceFor(resource, 'agent', { countSourceErrors: true });

export const hasExplicitBackendAgentStaleness = (machine: Resource | undefined | null): boolean =>
  Boolean(
    machine &&
    machine.type === 'agent' &&
    !getAgentFirstReportStatusIndicator(machine) &&
    (machine.agent?.stale === true ||
      isBackendHealthStaleForAgent(machine, getResourceStaleness(machine)) ||
      isAgentSourceImpaired(machine)),
  );

// Returns why a host's linked or standalone Pulse Agent readings (disks, RAID,
// thermals, native sensors, custom metrics) are retained rather than current.
// Works on both standalone machines and hybrid hosts (e.g. Proxmox/Docker/TrueNAS
// with a linked agent) without attributing unrelated source staleness to the agent.
export const getAgentReadingsLastKnownReason = (
  resource: Resource | undefined | null,
): string | undefined => {
  if (!resource || getAgentFirstReportStatusIndicator(resource)) return undefined;
  const agentSource = getAgentSourceEntry(resource);
  const sourceStatus = (asTrimmedString(agentSource?.status) ?? '').toLowerCase();
  const sourceError = asTrimmedString(agentSource?.error);

  if (COLLECTION_ERROR_AGENT_STATUSES.has(sourceStatus)) {
    return HOST_AGENT_COLLECTION_FAILED_REASON;
  }
  if (resource.agent?.stale === true || sourceStatus === 'stale') {
    return HOST_AGENT_STOPPED_REPORTING_REASON;
  }
  if (sourceError && (sourceStatus === '' || QUIET_AGENT_STATUSES.has(sourceStatus))) {
    return HOST_AGENT_COLLECTION_FAILED_REASON;
  }
  if (sourceError && HEALTHY_AGENT_STATUSES.has(sourceStatus)) {
    return HOST_AGENT_COLLECTION_FAILED_REASON;
  }
  if (isAgentSourceImpaired(resource, false)) {
    return HOST_AGENT_STOPPED_REPORTING_REASON;
  }
  if (
    resource.type === 'agent' &&
    isBackendHealthStaleForAgent(resource, getResourceStaleness(resource))
  ) {
    return HOST_AGENT_STOPPED_REPORTING_REASON;
  }
  return undefined;
};

export const getStandaloneMachineStaleness = (
  machine: Resource | undefined | null,
  nowMs = getServerNow(),
  options?: { includeClockStale?: boolean },
): StandaloneStaleNotice | null => {
  if (!machine || machine.type !== 'agent' || getAgentFirstReportStatusIndicator(machine)) {
    return null;
  }
  if (getSimpleStatusIndicator(machine.status).variant === 'danger') return null;

  const agentSource = getAgentSourceEntry(machine);
  const healthStale = getResourceStaleness(machine);
  const agentHealthStale = isBackendHealthStaleForAgent(machine, healthStale);
  const agentReportMs =
    parseStandaloneTimestampMs(machine.agent?.lastReportAt) ??
    parseStandaloneTimestampMs(agentSource?.lastSeen);
  const lastSeenMs = parseStandaloneTimestampMs(machine.lastSeen);
  const clockReferenceMs = agentReportMs ?? lastSeenMs;
  const lastSeenStale =
    options?.includeClockStale !== false &&
    clockReferenceMs !== null &&
    nowMs - clockReferenceMs > AGENT_REPORT_STALE_AFTER_MS;

  if (
    !agentHealthStale &&
    !isAgentSourceImpaired(machine) &&
    machine.agent?.stale !== true &&
    !lastSeenStale
  ) {
    return null;
  }

  const sourceStatus = (asTrimmedString(agentSource?.status) ?? '').toLowerCase();
  const candidateMs = agentReportMs ?? lastSeenMs;
  const reportedAge = agentHealthStale ? (healthStale?.age ?? null) : null;
  const { age, lastReadingMs, rel } = resolveStaleAgeAndTimestamp(candidateMs, reportedAge, nowMs);
  const error = asTrimmedString(agentSource?.error);
  const lastReportText = rel ? ` Last report ${rel}.` : age ? ` Last report ${age} ago.` : '';
  const errorText = error ? ` Last error: ${error}.` : '';
  // Explicit collection failures (error, failed, unauthorized, or an error
  // before a status is established on a non-stale host) stay distinct from
  // quiet staleness. Explicit `stale` keeps quiet staleness even when an older
  // error lingers.
  const explicitFailure = COLLECTION_ERROR_AGENT_STATUSES.has(sourceStatus);
  const kind: StandaloneFreshnessKind =
    explicitFailure ||
    (Boolean(error) &&
      machine.agent?.stale !== true &&
      !agentHealthStale &&
      !lastSeenStale &&
      (sourceStatus === '' || QUIET_AGENT_STATUSES.has(sourceStatus)))
      ? 'collection-error'
      : 'stale';

  if (kind === 'collection-error') {
    const detailLead =
      sourceStatus === 'unauthorized' ? 'Agent authentication failed.' : 'Agent collection failed.';
    const cueLead =
      sourceStatus === 'unauthorized' ? 'Agent authentication failed' : 'Agent collection failed';
    const cueBase = age
      ? `${cueLead} (last report ${age} ago) — showing last known readings.`
      : `${cueLead} — showing last known readings.`;
    const detailBody = `${lastReportText} Showing last known readings.${errorText}`;
    const badge = age ? `${COLLECTION_ERROR_LABEL} · ${age}` : COLLECTION_ERROR_LABEL;
    return {
      kind,
      badge,
      compactBadge: badge,
      age,
      lastReadingMs,
      detail: `${detailLead}${detailBody}`,
      detailLead,
      detailBody,
      cueTitle: `${cueBase}${errorText}`,
      ...(error ? { error } : {}),
    };
  }

  const cueBase = age
    ? `No report for ${age} — showing last known readings.`
    : 'Showing last known readings — no fresh update received recently.';

  return {
    kind,
    badge: age ? `Stale · ${age}` : 'Stale data',
    compactBadge: 'Stale',
    age,
    lastReadingMs,
    detail: `Agent has stopped reporting.${lastReportText} Showing last known readings.${errorText}`,
    detailLead: 'Agent has stopped reporting.',
    detailBody: `${lastReportText} Showing last known readings.${errorText}`,
    cueTitle: `${cueBase}${errorText}`,
    ...(error ? { error } : {}),
  };
};

export const getStandaloneMachineStatusIndicator = (
  machine: Resource,
  nowMs = getServerNow(),
): StatusIndicator => {
  const base = getStandaloneResourceStatusIndicator(machine, nowMs);
  if (base.variant === 'danger' || getAgentFirstReportStatusIndicator(machine)) return base;
  const notice = getStandaloneMachineStaleness(machine, nowMs);
  if (!notice) return base;
  return {
    variant: 'warning',
    label: notice.kind === 'collection-error' ? COLLECTION_ERROR_LABEL : 'Stale',
  };
};

export const getStandaloneVMStaleness = (
  vm: Resource,
  parentHost?: Resource,
  nowMs = getServerNow(),
): StandaloneStaleNotice | null => {
  const healthStale = getResourceStaleness(vm);
  const agentHealthStale = isBackendHealthStaleForAgent(vm, healthStale);
  const parentStale = parentHost
    ? getStandaloneMachineStaleness(parentHost, nowMs, { includeClockStale: false })
    : null;
  if (!agentHealthStale && !isAgentSourceImpaired(vm, false) && !parentStale) return null;

  const agentSource = getAgentSourceEntry(vm);
  const vmSourceMs = parseStandaloneTimestampMs(agentSource?.lastSeen);
  const parentMs = parseStandaloneTimestampMs(parentStale?.lastReadingMs);
  const candidateMs =
    vmSourceMs !== null && parentMs !== null
      ? Math.min(vmSourceMs, parentMs)
      : (parentMs ?? vmSourceMs);
  const reportedAge = pickLongerReportedAge(
    agentHealthStale ? (healthStale?.age ?? null) : null,
    parentStale?.age ?? null,
  );
  const { age, lastReadingMs } = resolveStaleAgeAndTimestamp(candidateMs, reportedAge, nowMs);
  const error = asTrimmedString(agentSource?.error) || parentStale?.error;
  const detailLead = 'Host agent has not reported recently';
  const detailBody =
    !age && !error
      ? ''
      : `${age ? ` (${age} ago)` : ''}. Showing last known VM state and metrics.${error ? ` Last error: ${error}.` : ''}`;
  const detail = `${detailLead}${detailBody}`;

  return {
    kind: 'stale',
    badge: age ? `stale · ${age}` : 'stale',
    compactBadge: 'stale',
    age,
    lastReadingMs,
    detail,
    detailLead,
    detailBody,
    cueTitle: detail,
    ...(error ? { error } : {}),
  };
};

const getItemSilenceMs = (item: StaleSourceItem, nowMs: number): number | null => {
  if (item.lastReadingMs !== null) {
    return nowMs - item.lastReadingMs;
  }
  return parseStaleReportedAgeMs(item.reportedAge);
};

const formatStaleSourceList = (
  entries: readonly StandaloneStaleSourceEntry[],
  nowMs = getServerNow(),
): string => {
  const byKey = new Map<string, StaleSourceItem>();
  for (const entry of entries) {
    const name = entry.name.trim();
    const key = name.toLowerCase();
    if (!key) continue;

    const lastReadingMs = parseStandaloneTimestampMs(entry.lastReadingMs);
    const reportedAge = asTrimmedString(entry.age) ?? null;
    const candidate: StaleSourceItem = { id: key, name, lastReadingMs, reportedAge };
    const existing = byKey.get(key);
    if (!existing) {
      byKey.set(key, candidate);
      continue;
    }

    const existingSilence = getItemSilenceMs(existing, nowMs);
    const candidateSilence = getItemSilenceMs(candidate, nowMs);
    if (
      candidateSilence !== null &&
      (existingSilence === null || candidateSilence > existingSilence)
    ) {
      existing.lastReadingMs = candidate.lastReadingMs;
      existing.reportedAge = candidate.reportedAge;
    } else if (
      candidateSilence !== null &&
      candidateSilence === existingSilence &&
      candidate.lastReadingMs !== null &&
      existing.lastReadingMs === null
    ) {
      existing.lastReadingMs = candidate.lastReadingMs;
      existing.reportedAge = pickLongerReportedAge(existing.reportedAge, candidate.reportedAge);
    } else {
      existing.reportedAge = pickLongerReportedAge(existing.reportedAge, candidate.reportedAge);
    }
  }

  const ordered = [...byKey.values()].sort((left, right) =>
    compareStaleSourceItems(left, right, nowMs),
  );
  if (ordered.length === 0) return '';

  const labels = ordered.slice(0, STALE_SOURCE_ITEMS_NAMED).map((item) => {
    const displayAge = formatCompactAgeFromMs(item.lastReadingMs, nowMs) ?? item.reportedAge;
    return displayAge ? `${item.name} (${displayAge})` : `${item.name} (no reading time reported)`;
  });
  if (ordered.length === 1) return labels[0] ?? '';
  if (ordered.length === 2) return `${labels[0]} and ${labels[1]}`;
  if (ordered.length === 3) return `${labels[0]}, ${labels[1]}, and ${labels[2]}`;
  return `${labels[0]}, ${labels[1]}, ${labels[2]}, +${ordered.length - STALE_SOURCE_ITEMS_NAMED} more`;
};

export const describeCollectionErrorStandaloneMachinesParts = (
  entries: readonly StandaloneStaleSourceEntry[],
  nowMs = getServerNow(),
): StandaloneStaleBannerParts | null => {
  const list = formatStaleSourceList(entries, nowMs);
  return list
    ? {
        lead: 'Agent collection failed',
        detail: ` for ${list}. CPU, memory, disk, and sensor readings shown are last known values until collection recovers.`,
      }
    : null;
};

export const describeCollectionErrorStandaloneMachines = (
  entries: readonly StandaloneStaleSourceEntry[],
  nowMs = getServerNow(),
): string | null => {
  const list = formatStaleSourceList(entries, nowMs);
  return list
    ? `Agent collection failed for ${list}. CPU, memory, disk, and sensor readings shown are last known values until collection recovers.`
    : null;
};

export const describeStaleStandaloneMachinesParts = (
  entries: readonly StandaloneStaleSourceEntry[],
  nowMs = getServerNow(),
): StandaloneStaleBannerParts | null => {
  const list = formatStaleSourceList(entries, nowMs);
  return list
    ? {
        lead: 'Telemetry is stale',
        detail: ` for ${list}. CPU, memory, disk, and sensor readings shown are last known values until their agents report again.`,
      }
    : null;
};

export const describeStaleStandaloneMachines = (
  entries: readonly StandaloneStaleSourceEntry[],
  nowMs = getServerNow(),
): string | null => {
  const list = formatStaleSourceList(entries, nowMs);
  return list
    ? `Telemetry is stale for ${list}. CPU, memory, disk, and sensor readings shown are last known values until their agents report again.`
    : null;
};

export const describeStaleStandaloneVMsParts = (
  entries: readonly StandaloneStaleSourceEntry[],
  nowMs = getServerNow(),
): StandaloneStaleBannerParts | null => {
  const list = formatStaleSourceList(entries, nowMs);
  return list
    ? {
        lead: 'Host agent telemetry is stale',
        detail: ` for ${list}. VM states and metrics shown for affected guests are last known values.`,
      }
    : null;
};

export const describeStaleStandaloneVMs = (
  entries: readonly StandaloneStaleSourceEntry[],
  nowMs = getServerNow(),
): string | null => {
  const list = formatStaleSourceList(entries, nowMs);
  return list
    ? `Host agent telemetry is stale for ${list}. VM states and metrics shown for affected guests are last known values.`
    : null;
};
