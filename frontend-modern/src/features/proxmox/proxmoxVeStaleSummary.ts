import type { Resource } from '@/types/resource';
import { formatRelativeTime } from '@/utils/format';
import {
  getResourceStaleness,
  hasUnrelatedImpairedSourceFor,
} from '@/features/platformPage/resourceStaleness';
import { getResourceSourceStatus } from '@/utils/resourceSourceHealth';
import { getSourceLastReadingMs } from '@/features/platformPage/staleSourceSummary';
import { COLLECTION_ERROR_NODE_CONNECTIONS } from '@/utils/status';
import { asTrimmedString } from '@/utils/stringUtils';
import { isProxmoxChildOfNode } from './proxmoxPageModel';

// Which Proxmox VE nodes the Overview stale notice is about, and when Proxmox
// last delivered each one. The notice alone said only that "some" readings
// were stale, so someone looking at a node that had been silent for hours
// could not tell which node, or for how long, without hovering row by row.

export type ProxmoxVeReadingIssue = 'collection-error' | 'stale';

const CONNECTED_PROXMOX_SOURCE_STATUSES = new Set([
  'online',
  'running',
  'healthy',
  'connected',
  'ok',
]);

const IMPAIRED_PROXMOX_SOURCE_STATUSES = new Set([
  ...COLLECTION_ERROR_NODE_CONNECTIONS,
  'stale',
  'degraded',
  'offline',
  'unreachable',
  'unhealthy',
]);

// A linked agent can keep the row online while its VE poll has stopped.
// Attribute the warning to VE, not the merged row or an unrelated source.
export const getProxmoxVeReadingIssue = (resource: Resource): ProxmoxVeReadingIssue | null => {
  const proxmoxSource = getResourceSourceStatus(resource, 'proxmox');
  const sourceStatus = asTrimmedString(proxmoxSource?.status)?.toLowerCase() ?? '';
  const connHealth = (resource.proxmox?.connectionHealth ?? '').trim().toLowerCase();
  const sourceError = asTrimmedString(proxmoxSource?.error);

  // A retained source can carry its old error after it stops reporting.
  // Explicit source staleness is not evidence of another failed collection.
  if (sourceStatus === 'stale') return 'stale';
  if (
    COLLECTION_ERROR_NODE_CONNECTIONS.has(sourceStatus) ||
    COLLECTION_ERROR_NODE_CONNECTIONS.has(connHealth)
  ) {
    return 'collection-error';
  }
  if (sourceError && (!sourceStatus || sourceStatus === 'pending' || sourceStatus === 'unknown')) {
    return 'collection-error';
  }
  if (IMPAIRED_PROXMOX_SOURCE_STATUSES.has(connHealth)) return 'stale';
  if (CONNECTED_PROXMOX_SOURCE_STATUSES.has(sourceStatus) || sourceStatus === 'pending')
    return null;
  if (IMPAIRED_PROXMOX_SOURCE_STATUSES.has(sourceStatus) || sourceError) return 'stale';
  return getResourceStaleness(resource) && !hasUnrelatedImpairedSourceFor(resource, 'proxmox')
    ? 'stale'
    : null;
};

interface StaleProxmoxVeNode {
  name: string;
  // Milliseconds of the Proxmox VE source's last delivery, or null when the
  // source did not report one.
  lastReadingMs: number | null;
}

interface ProxmoxVeReadingSummary {
  hasCollectionError: boolean;
  collectionErrorNodes: StaleProxmoxVeNode[];
  collectionErrorGuestCount: number;
  // Down, not merely quiet. Kept apart so the notice never calls an offline
  // node stale.
  offlineNodes: StaleProxmoxVeNode[];
  nodes: StaleProxmoxVeNode[];
  // Stale guests. Like the failed ones, without those an offline node explains.
  guestCount: number;
}

// The notice names at most this many nodes and counts the rest, so a large
// cluster losing its poll does not push the page's tables down the screen.
const PROXMOX_VE_STALE_NODES_NAMED = 3;

const nodeName = (node: Resource): string => asTrimmedString(node.name) || node.id;

// Prefer the same connection name shown by the node table for namesakes.
// A cluster can still distinguish nodes if a connection name is shared.
const nodeContexts = (node: Resource): string[] =>
  [
    asTrimmedString(node.proxmox?.instance),
    asTrimmedString(node.proxmox?.clusterName) || asTrimmedString(node.identity?.clusterName),
  ].filter((label): label is string => Boolean(label));

// The Proxmox VE source's own last delivery for a resource. The resource's
// overall last-seen time is not used: a linked agent keeps that current
// while the Proxmox poll is silent.
export const getProxmoxVeLastReadingMs = (resource: Resource): number | null =>
  getSourceLastReadingMs(resource, 'proxmox');

const sortProxmoxVeNodes = (items: StaleProxmoxVeNode[]): void => {
  // Longest silence first; a node with no recorded reading goes last.
  items.sort((a, b) => {
    if (a.lastReadingMs === b.lastReadingMs) return a.name.localeCompare(b.name);
    if (a.lastReadingMs === null) return 1;
    if (b.lastReadingMs === null) return -1;
    return a.lastReadingMs - b.lastReadingMs;
  });
};

export const summarizeProxmoxVeReadings = (
  nodes: readonly Resource[],
  guests: readonly Resource[],
  getIssue: (resource: Resource) => ProxmoxVeReadingIssue | null,
): ProxmoxVeReadingSummary => {
  let hasCollectionError = false;
  const collectionErrorNodes: StaleProxmoxVeNode[] = [];
  let collectionErrorGuestCount = 0;
  const offline: Resource[] = [];
  const staleNodes: StaleProxmoxVeNode[] = [];
  let guestCount = 0;

  // Count every VE node: a current or failed namesake can already make a
  // stale or failed node's bare name ambiguous. Count each context only once per row.
  const names = new Map<string, { count: number; contexts: Map<string, number> }>();
  for (const node of nodes) {
    const key = nodeName(node).toLowerCase();
    let entry = names.get(key);
    if (!entry) {
      entry = { count: 0, contexts: new Map() };
      names.set(key, entry);
    }
    entry.count += 1;
    for (const context of new Set(nodeContexts(node).map((label) => label.toLowerCase()))) {
      entry.contexts.set(context, (entry.contexts.get(context) ?? 0) + 1);
    }
  }
  const toNamedNode = (node: Resource): StaleProxmoxVeNode => {
    const name = nodeName(node);
    const entry = names.get(name.toLowerCase());
    const context =
      entry && entry.count > 1
        ? nodeContexts(node).find((label) => entry.contexts.get(label.toLowerCase()) === 1) ||
          `ID: ${node.id}`
        : null;
    return {
      name: context ? `${name} (${context})` : name,
      lastReadingMs: getProxmoxVeLastReadingMs(node),
    };
  };
  const connection = (node: Resource) => asTrimmedString(node.proxmox?.instance);
  const workingConnections = new Set(
    nodes.filter((node) => node.status !== 'offline' && !getIssue(node)).map(connection),
  );
  const hasWorkingPeer = (node: Resource) =>
    Boolean(connection(node)) && workingConnections.has(connection(node));
  for (const node of nodes) {
    const issue = getIssue(node);
    // A node that is down also fails its own reads. When nothing on its
    // connection answers, the connection may be the fault (a refused login also
    // marks its nodes offline), so that stays a failed collection.
    if (node.status === 'offline' && (issue !== 'collection-error' || hasWorkingPeer(node))) {
      offline.push(node);
    } else if (issue === 'collection-error') {
      hasCollectionError = true;
      collectionErrorNodes.push(toNamedNode(node));
    } else if (issue === 'stale') {
      staleNodes.push(toNamedNode(node));
    }
  }
  const nodeIds = new Set(nodes.map((node) => node.id));
  // Match by name only when the guest does not say which listed node it is on.
  // Two connections can each have a node with the same name.
  const isOnNode = (guest: Resource, node: Resource) =>
    guest.parentId && nodeIds.has(guest.parentId)
      ? guest.parentId === node.id
      : isProxmoxChildOfNode(guest, node);
  for (const guest of guests) {
    const issue = getIssue(guest);
    if (!issue || offline.some((node) => isOnNode(guest, node))) continue;
    if (issue === 'collection-error') {
      hasCollectionError = true;
      collectionErrorGuestCount++;
    } else {
      guestCount++;
    }
  }
  sortProxmoxVeNodes(collectionErrorNodes);
  sortProxmoxVeNodes(staleNodes);
  const offlineNodes = offline.map(toNamedNode);
  sortProxmoxVeNodes(offlineNodes);
  return {
    hasCollectionError,
    collectionErrorNodes,
    collectionErrorGuestCount,
    offlineNodes,
    nodes: staleNodes,
    guestCount,
  };
};

const pluralize = (count: number, singular: string, plural: string): string =>
  `${count} ${count === 1 ? singular : plural}`;

const describeProxmoxVeReadingGroup = (
  nodes: readonly StaleProxmoxVeNode[],
  guestCount: number,
  now: number,
): string | null => {
  if (nodes.length === 0) {
    if (guestCount === 0) return null;
    return `Affected: ${pluralize(guestCount, 'guest', 'guests')}.`;
  }
  const named = nodes.slice(0, PROXMOX_VE_STALE_NODES_NAMED).map((node) => {
    if (node.lastReadingMs === null) return `${node.name} (no reading time reported)`;
    return `${node.name} ${formatRelativeTime(node.lastReadingMs, { now })}`;
  });
  const remaining = nodes.length - named.length;
  const list =
    remaining > 0
      ? `${named.join(', ')} and ${pluralize(remaining, 'more node', 'more nodes')}`
      : named.length > 1
        ? `${named.slice(0, -1).join(', ')} and ${named[named.length - 1]}`
        : named[0];
  return `Last Proxmox VE reading: ${list}.`;
};

// One sentence naming the affected nodes with the age of each node's last
// Proxmox VE reading. When only guests are affected, it counts them instead.
export const describeStaleProxmoxVeReadings = (
  summary: ProxmoxVeReadingSummary,
  now: number,
): string | null => describeProxmoxVeReadingGroup(summary.nodes, summary.guestCount, now);

export const describeOfflineProxmoxVeReadings = (
  summary: ProxmoxVeReadingSummary,
  now: number,
): string | null => {
  const [node, ...others] = summary.offlineNodes;
  // The notice already names a lone offline node.
  if (node && others.length === 0 && node.lastReadingMs !== null) {
    return `Last Proxmox VE reading: ${formatRelativeTime(node.lastReadingMs, { now })}.`;
  }
  return describeProxmoxVeReadingGroup(summary.offlineNodes, 0, now);
};

export const describeFailedProxmoxVeReadings = (
  summary: ProxmoxVeReadingSummary,
  now: number,
): string | null =>
  describeProxmoxVeReadingGroup(
    summary.collectionErrorNodes,
    summary.collectionErrorGuestCount,
    now,
  );
