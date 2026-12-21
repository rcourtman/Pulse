import type { Resource } from '@/types/resource';
import { formatRelativeTime } from '@/utils/format';
import { getServerNow } from '@/utils/relativeTimeClock';
import {
  getResourceSourceStatus,
  hasUnrelatedImpairedSourceFor,
} from '@/utils/resourceSourceHealth';
import { asTrimmedString } from '@/utils/stringUtils';
import { getResourceStaleness } from './resourceStaleness';

// Which resources a page's stale notice is about, and when the provider last
// delivered each one. A notice that only says "some readings are stale" leaves
// someone to hover row by row to learn which system went quiet and for how
// long; on a touch screen the row badge's tooltip is not reachable at all.

export interface StaleSourceItem {
  id: string;
  name: string;
  // Milliseconds of the provider source's own last delivery, or null when the
  // source did not report one.
  lastReadingMs: number | null;
  // Backend-formatted age from the resource's health staleness ("19m"), used
  // when the source carries no delivery time.
  reportedAge: string | null;
}

// A notice normally names this many resources and counts the rest, so a large
// estate losing its poll does not push the page's tables down the screen.
export const STALE_SOURCE_ITEMS_NAMED = 3;

// The provider source's own last delivery for a resource. The resource's
// overall last-seen time is not used: a linked agent keeps that current while
// the provider poll is silent.
export const getSourceLastReadingMs = (resource: Resource, source: string): number | null => {
  const lastSeen = getResourceSourceStatus(resource, source)?.lastSeen;
  if (typeof lastSeen !== 'string' || !lastSeen.trim()) return null;
  const ms = Date.parse(lastSeen);
  // Go encodes a never-set time as year 1; treat anything before 2000 as unset.
  if (!Number.isFinite(ms) || ms < Date.UTC(2000, 0, 1)) return null;
  return ms;
};

const REPORTED_AGE_UNIT_MS: Record<string, number> = {
  s: 1_000,
  m: 60_000,
  h: 3_600_000,
  d: 86_400_000,
  w: 7 * 86_400_000,
};
const REPORTED_AGE_FULL_PATTERN = /^\s*(?:\d+\s*[smhdw]\s*)+$/i;
const REPORTED_AGE_TOKEN_PATTERN = /(\d+)\s*([smhdw])/gi;

// Parse backend health staleness durations emitted by formatHealthAge ("11m",
// "2h", "3d", plus compound or seconds/weeks forms) into milliseconds so items
// without a provider lastSeen timestamp sort on the same silence scale as
// timestamped items.
export const parseStaleReportedAgeMs = (age: string | null | undefined): number | null => {
  if (typeof age !== 'string') return null;
  const trimmed = age.trim();
  if (!trimmed || !REPORTED_AGE_FULL_PATTERN.test(trimmed)) return null;
  let totalMs = 0;
  REPORTED_AGE_TOKEN_PATTERN.lastIndex = 0;
  let match: RegExpExecArray | null;
  while ((match = REPORTED_AGE_TOKEN_PATTERN.exec(trimmed)) !== null) {
    const value = Number.parseInt(match[1], 10);
    const unitMs = REPORTED_AGE_UNIT_MS[match[2].toLowerCase()];
    if (!Number.isFinite(value) || !unitMs) return null;
    totalMs += value * unitMs;
  }
  return Number.isFinite(totalMs) ? totalMs : null;
};

// Keep the longer backend-reported silence age when collapsing multiple stale
// rows belonging to the same source.
export const pickLongerReportedAge = (
  existing: string | null,
  candidate: string | null,
): string | null => {
  if (!candidate) return existing;
  if (!existing) return candidate;
  const existingMs = parseStaleReportedAgeMs(existing);
  const candidateMs = parseStaleReportedAgeMs(candidate);
  if (candidateMs !== null && (existingMs === null || candidateMs > existingMs)) {
    return candidate;
  }
  return existing;
};

const MIN_VALID_STALE_TIMESTAMP_MS = Date.UTC(2000, 0, 1);

const formatCompactSilenceAge = (lastReadingMs: number, nowMs: number): string | null => {
  const rel = formatRelativeTime(lastReadingMs, { compact: true, emptyText: '', now: nowMs });
  if (!rel || rel === 'just now' || rel === '—') return null;
  return rel.replace(/\s+ago$/i, '').trim() || null;
};

// Resolve a compact silence age ("25m", "3h") from a provider source's own
// lastSeen timestamp and any backend-reported telemetry_stale age. Prefers the
// live-ticking timestamp once it reaches or passes the backend age so row
// badges and open drawers stay in lockstep with the top stale banner.
export const resolveStaleSourceAge = (
  lastReadingMs: number | null,
  reportedAge: string | null,
  nowMs = getServerNow(),
): string | null => {
  if (
    lastReadingMs !== null &&
    Number.isFinite(lastReadingMs) &&
    lastReadingMs >= MIN_VALID_STALE_TIMESTAMP_MS
  ) {
    const liveAge = formatCompactSilenceAge(lastReadingMs, nowMs);
    const reportedMs = parseStaleReportedAgeMs(reportedAge);
    const elapsedMs = nowMs - lastReadingMs;
    if (liveAge !== null && (reportedMs === null || elapsedMs >= reportedMs)) {
      return liveAge;
    }
  }
  return reportedAge?.trim() || null;
};

const getStaleSilenceMs = (item: StaleSourceItem, now: number): number | null => {
  if (item.lastReadingMs !== null) {
    return now - item.lastReadingMs;
  }
  return parseStaleReportedAgeMs(item.reportedAge);
};

// Never-read sources (no provider lastSeen and no parseable reportedAge) rank
// first so a source that has never delivered since startup is never hidden
// behind "N more". Sources with a known silence duration follow, longest
// silence first across both provider timestamps and backend reported ages.
export const compareStaleSourceItems = (
  a: StaleSourceItem,
  b: StaleSourceItem,
  now = getServerNow(),
): number => {
  const silenceA = getStaleSilenceMs(a, now);
  const silenceB = getStaleSilenceMs(b, now);
  if (silenceA === null && silenceB === null) {
    return a.name.localeCompare(b.name);
  }
  if (silenceA === null) return -1;
  if (silenceB === null) return 1;
  if (silenceA !== silenceB) return silenceB - silenceA;
  return a.name.localeCompare(b.name);
};

const safeReportedAgeForSource = (resource: Resource, source: string): string | null =>
  hasUnrelatedImpairedSourceFor(resource, source, { countSourceErrors: true })
    ? null
    : (getResourceStaleness(resource)?.age ?? null);

export const summarizeStaleSourceItems = (
  resources: readonly Resource[],
  source: string,
  isStale: (resource: Resource) => boolean,
  now = getServerNow(),
): StaleSourceItem[] =>
  resources
    .filter(isStale)
    .map((resource) => ({
      id: resource.id,
      name: asTrimmedString(resource.name) || resource.id,
      lastReadingMs: getSourceLastReadingMs(resource, source),
      reportedAge: safeReportedAgeForSource(resource, source),
    }))
    .sort((a, b) => compareStaleSourceItems(a, b, now));

type SourceFreshnessKind = 'stale' | 'collection-error';

export const summarizePartitionedStaleSourceItems = (
  resources: readonly Resource[],
  source: string | ((resource: Resource) => Pick<StaleSourceItem, 'lastReadingMs' | 'reportedAge'>),
  classify: (resource: Resource) => SourceFreshnessKind | null,
  getScope?: (resource: Resource) => string | undefined,
  now = getServerNow(),
): { collectionError: StaleSourceItem[]; stale: StaleSourceItem[] } => {
  const matched: Array<{
    resource: Resource;
    kind: SourceFreshnessKind;
    name: string;
    key: string;
  }> = [];
  const counts = new Map<string, number>();
  for (const resource of resources) {
    const kind = classify(resource);
    if (!kind) continue;
    const name = asTrimmedString(resource.name) || resource.id;
    const key = name.toLowerCase();
    counts.set(key, (counts.get(key) ?? 0) + 1);
    matched.push({ resource, kind, name, key });
  }
  const collectionError: StaleSourceItem[] = [];
  const stale: StaleSourceItem[] = [];
  for (const entry of matched) {
    const scope = asTrimmedString(getScope?.(entry.resource));
    const displayName =
      (counts.get(entry.key) ?? 0) > 1 && scope && scope.toLowerCase() !== entry.key
        ? `${entry.name} (${scope})`
        : entry.name;
    const item: StaleSourceItem = {
      id: entry.resource.id,
      name: displayName,
      ...(typeof source === 'string'
        ? {
            lastReadingMs: getSourceLastReadingMs(entry.resource, source),
            reportedAge: safeReportedAgeForSource(entry.resource, source),
          }
        : source(entry.resource)),
    };
    (entry.kind === 'collection-error' ? collectionError : stale).push(item);
  }
  collectionError.sort((a, b) => compareStaleSourceItems(a, b, now));
  stale.sort((a, b) => compareStaleSourceItems(a, b, now));
  return { collectionError, stale };
};

type Noun = readonly [singular: string, plural: string];

const pluralize = (count: number, [singular, plural]: Noun): string =>
  `${count} ${count === 1 ? singular : plural}`;

interface DescribeStaleSourceOptions {
  // Provider name as shown to people, e.g. "TrueNAS".
  sourceLabel: string;
  // How to count named items beyond the limit, e.g. ['more system', 'more systems'].
  moreNoun: Noun;
  // Stale rows that are not named items (e.g. alerts on disks), counted when
  // no named item is stale.
  affectedCount?: number;
  affectedNoun?: Noun;
}

// A grouped source can have a provider timestamp and a longer telemetry
// gap. Keep the two facts distinct rather than backdating the provider poll.
const longerReportedGap = (item: StaleSourceItem, now: number): number => {
  if (item.lastReadingMs === null) return 0;
  const gap = parseStaleReportedAgeMs(item.reportedAge);
  return gap !== null && gap > now - item.lastReadingMs ? gap : 0;
};

const describeItem = (item: StaleSourceItem, now: number): string => {
  if (item.lastReadingMs !== null) {
    const reading = `${item.name} ${formatRelativeTime(item.lastReadingMs, { now })}`;
    return longerReportedGap(item, now)
      ? `${reading} (reported stale age: ${item.reportedAge})`
      : reading;
  }
  if (item.reportedAge) return `${item.name} (no report for ${item.reportedAge})`;
  return `${item.name} (no reading time reported)`;
};

// One sentence naming the affected items with the age of each one's last
// provider reading. When only other rows are stale, it counts them instead.
export const describeStaleSourceItems = (
  items: readonly StaleSourceItem[],
  now: number,
  options: DescribeStaleSourceOptions,
): string | null => {
  if (items.length === 0) {
    const affected = options.affectedCount ?? 0;
    if (affected === 0 || !options.affectedNoun) return null;
    return `Affected: ${pluralize(affected, options.affectedNoun)}.`;
  }
  const ordered = [...items].sort((a, b) => compareStaleSourceItems(a, b, now));
  const visible = ordered.slice(0, STALE_SOURCE_ITEMS_NAMED);
  // Allow one extra name for the longest conflicting age without displacing
  // a never-read source or one of the oldest provider readings.
  let longestGap = 0;
  let extra: StaleSourceItem | undefined;
  for (const item of ordered) {
    const gap = longerReportedGap(item, now);
    if (gap > longestGap) {
      longestGap = gap;
      extra = item;
    }
  }
  if (extra && !visible.includes(extra)) visible.push(extra);
  const named = visible.map((item) => describeItem(item, now));
  const remaining = ordered.length - named.length;
  const list =
    remaining > 0
      ? `${named.join(', ')} and ${pluralize(remaining, options.moreNoun)}`
      : named.length > 1
        ? `${named.slice(0, -1).join(', ')} and ${named[named.length - 1]}`
        : named[0];
  return `Last ${options.sourceLabel} reading: ${list}.`;
};
