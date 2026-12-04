import type { Resource } from '@/types/resource';
import { formatRelativeTime } from '@/utils/format';
import { getResourceSourceStatus } from '@/utils/resourceSourceHealth';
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

// A notice names at most this many resources and counts the rest, so a large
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

export const summarizeStaleSourceItems = (
  resources: readonly Resource[],
  source: string,
  isStale: (resource: Resource) => boolean,
): StaleSourceItem[] =>
  resources
    .filter(isStale)
    .map((resource) => ({
      id: resource.id,
      name: asTrimmedString(resource.name) || resource.id,
      lastReadingMs: getSourceLastReadingMs(resource, source),
      reportedAge: getResourceStaleness(resource)?.age ?? null,
    }))
    // Longest silence first; an item with no recorded reading goes last.
    .sort((a, b) => {
      if (a.lastReadingMs === b.lastReadingMs) return a.name.localeCompare(b.name);
      if (a.lastReadingMs === null) return 1;
      if (b.lastReadingMs === null) return -1;
      return a.lastReadingMs - b.lastReadingMs;
    });

type Noun = readonly [singular: string, plural: string];

const pluralize = (count: number, [singular, plural]: Noun): string =>
  `${count} ${count === 1 ? singular : plural}`;

export interface DescribeStaleSourceOptions {
  // Provider name as shown to people, e.g. "TrueNAS".
  sourceLabel: string;
  // How to count named items beyond the limit, e.g. ['more system', 'more systems'].
  moreNoun: Noun;
  // Stale rows that are not named items (e.g. alerts on disks), counted when
  // no named item is stale.
  affectedCount?: number;
  affectedNoun?: Noun;
}

const describeItem = (item: StaleSourceItem, now: number): string => {
  if (item.lastReadingMs !== null) {
    return `${item.name} ${formatRelativeTime(item.lastReadingMs, { now })}`;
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
  const named = items.slice(0, STALE_SOURCE_ITEMS_NAMED).map((item) => describeItem(item, now));
  const remaining = items.length - named.length;
  const list =
    remaining > 0
      ? `${named.join(', ')} and ${pluralize(remaining, options.moreNoun)}`
      : named.length > 1
        ? `${named.slice(0, -1).join(', ')} and ${named[named.length - 1]}`
        : named[0];
  return `Last ${options.sourceLabel} reading: ${list}.`;
};
