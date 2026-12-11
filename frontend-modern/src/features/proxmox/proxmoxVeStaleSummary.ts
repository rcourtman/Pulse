import type { Resource } from '@/types/resource';
import { formatRelativeTime } from '@/utils/format';
import { getResourceSourceStatus } from '@/utils/resourceSourceHealth';
import { asTrimmedString } from '@/utils/stringUtils';

// Which Proxmox VE nodes the Overview stale notice is about, and when Proxmox
// last delivered each one. The notice alone said only that "some" readings
// were stale, so someone looking at a node that had been silent for hours
// could not tell which node, or for how long, without hovering row by row.

export type ProxmoxVeReadingIssue = 'collection-error' | 'stale';

interface StaleProxmoxVeNode {
  name: string;
  // Milliseconds of the Proxmox VE source's last delivery, or null when the
  // source did not report one.
  lastReadingMs: number | null;
}

interface ProxmoxVeReadingSummary {
  hasCollectionError: boolean;
  nodes: StaleProxmoxVeNode[];
  guestCount: number;
}

// The notice names at most this many nodes and counts the rest, so a large
// cluster losing its poll does not push the page's tables down the screen.
export const PROXMOX_VE_STALE_NODES_NAMED = 3;

// The Proxmox VE source's own last delivery for a resource. The resource's
// overall last-seen time is not used: a linked agent keeps that current
// while the Proxmox poll is silent.
export const getProxmoxVeLastReadingMs = (resource: Resource): number | null => {
  const lastSeen = getResourceSourceStatus(resource, 'proxmox')?.lastSeen;
  if (typeof lastSeen !== 'string' || !lastSeen.trim()) return null;
  const ms = Date.parse(lastSeen);
  // Go encodes a never-set time as year 1; treat anything before 2000 as unset.
  if (!Number.isFinite(ms) || ms < Date.UTC(2000, 0, 1)) return null;
  return ms;
};

export const summarizeProxmoxVeReadings = (
  nodes: readonly Resource[],
  guests: readonly Resource[],
  getIssue: (resource: Resource) => ProxmoxVeReadingIssue | null,
): ProxmoxVeReadingSummary => {
  let hasCollectionError = false;
  const staleNodes: StaleProxmoxVeNode[] = [];
  let guestCount = 0;
  for (const node of nodes) {
    const issue = getIssue(node);
    if (issue === 'collection-error') hasCollectionError = true;
    if (issue === 'stale') {
      staleNodes.push({
        name: asTrimmedString(node.name) || node.id,
        lastReadingMs: getProxmoxVeLastReadingMs(node),
      });
    }
  }
  for (const guest of guests) {
    const issue = getIssue(guest);
    if (issue === 'collection-error') hasCollectionError = true;
    if (issue === 'stale') guestCount++;
  }
  // Longest silence first; a node with no recorded reading goes last.
  staleNodes.sort((a, b) => {
    if (a.lastReadingMs === b.lastReadingMs) return a.name.localeCompare(b.name);
    if (a.lastReadingMs === null) return 1;
    if (b.lastReadingMs === null) return -1;
    return a.lastReadingMs - b.lastReadingMs;
  });
  return { hasCollectionError, nodes: staleNodes, guestCount };
};

const pluralize = (count: number, singular: string, plural: string): string =>
  `${count} ${count === 1 ? singular : plural}`;

// One sentence naming the affected nodes with the age of each node's last
// Proxmox VE reading. When only guests are stale, it counts them instead.
export const describeStaleProxmoxVeReadings = (
  summary: ProxmoxVeReadingSummary,
  now: number,
): string | null => {
  if (summary.nodes.length === 0) {
    if (summary.guestCount === 0) return null;
    return `Affected: ${pluralize(summary.guestCount, 'guest', 'guests')}.`;
  }
  const named = summary.nodes.slice(0, PROXMOX_VE_STALE_NODES_NAMED).map((node) => {
    if (node.lastReadingMs === null) return `${node.name} (no reading time reported)`;
    return `${node.name} ${formatRelativeTime(node.lastReadingMs, { now })}`;
  });
  const remaining = summary.nodes.length - named.length;
  const list =
    remaining > 0
      ? `${named.join(', ')} and ${pluralize(remaining, 'more node', 'more nodes')}`
      : named.length > 1
        ? `${named.slice(0, -1).join(', ')} and ${named[named.length - 1]}`
        : named[0];
  return `Last Proxmox VE reading: ${list}.`;
};
