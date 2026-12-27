import { describe, expect, it } from 'vitest';
import type { Resource } from '@/types/resource';
import {
  type ProxmoxVeReadingIssue,
  describeFailedProxmoxVeReadings,
  describeStaleProxmoxVeReadings,
  getProxmoxVeLastReadingMs,
  summarizeProxmoxVeReadings,
} from '../proxmoxVeStaleSummary';

const NOW = Date.parse('2026-12-04T20:00:00Z');
const hoursAgo = (hours: number) => new Date(NOW - hours * 3_600_000).toISOString();

const resource = (
  id: string,
  proxmox?: { status?: string; lastSeen?: string },
  name: string = id,
): Resource =>
  ({
    id,
    name,
    type: 'agent',
    status: 'online',
    lastSeen: NOW,
    sourceStatus: proxmox ? { proxmox, agent: { status: 'online', lastSeen: hoursAgo(0) } } : {},
  }) as unknown as Resource;

const getIssue = (r: Resource): ProxmoxVeReadingIssue | null => {
  switch (r.sourceStatus?.proxmox?.status) {
    case 'stale':
      return 'stale';
    case 'unauthorized':
      return 'collection-error';
    default:
      return null;
  }
};

describe('getProxmoxVeLastReadingMs', () => {
  it('reads the Proxmox source time, not the agent or row time', () => {
    expect(getProxmoxVeLastReadingMs(resource('a', { lastSeen: hoursAgo(10) }))).toBe(
      NOW - 10 * 3_600_000,
    );
  });

  it('treats missing, unparseable and Go zero times as unknown', () => {
    expect(getProxmoxVeLastReadingMs(resource('a'))).toBeNull();
    expect(getProxmoxVeLastReadingMs(resource('a', { lastSeen: '' }))).toBeNull();
    expect(getProxmoxVeLastReadingMs(resource('a', { lastSeen: 'nope' }))).toBeNull();
    expect(
      getProxmoxVeLastReadingMs(resource('a', { lastSeen: '0001-01-01T00:00:00Z' })),
    ).toBeNull();
  });
});

describe('describeStaleProxmoxVeReadings', () => {
  it('stays empty when nothing is stale', () => {
    const summary = summarizeProxmoxVeReadings(
      [resource('pve1', { status: 'online', lastSeen: hoursAgo(0) })],
      [],
      getIssue,
    );
    expect(describeStaleProxmoxVeReadings(summary, NOW)).toBeNull();
  });

  it('names one stale node with its last reading age', () => {
    const summary = summarizeProxmoxVeReadings(
      [resource('pve1', { status: 'stale', lastSeen: hoursAgo(10) })],
      [resource('vm-100', { status: 'unauthorized' })],
      getIssue,
    );
    expect(summary.hasCollectionError).toBe(true);
    expect(summary.guestCount).toBe(0);
    expect(describeStaleProxmoxVeReadings(summary, NOW)).toBe(
      'Last Proxmox VE reading: pve1 10 hours ago.',
    );
  });

  it('orders by longest silence, puts unknown times last and caps the list', () => {
    const summary = summarizeProxmoxVeReadings(
      [
        resource('pve-b', { status: 'stale', lastSeen: hoursAgo(1) }),
        resource('pve-a', { status: 'stale' }),
        resource('pve-c', { status: 'stale', lastSeen: hoursAgo(26) }),
        resource('pve-d', { status: 'online', lastSeen: hoursAgo(0) }),
      ],
      [],
      getIssue,
    );
    expect(summary.nodes.map((n) => n.name)).toEqual(['pve-c', 'pve-b', 'pve-a']);
    expect(describeStaleProxmoxVeReadings(summary, NOW)).toBe(
      'Last Proxmox VE reading: pve-c 1 day ago, pve-b 1 hour ago and pve-a (no reading time reported).',
    );

    const many = summarizeProxmoxVeReadings(
      ['n1', 'n2', 'n3', 'n4'].map((id, i) =>
        resource(id, { status: 'stale', lastSeen: hoursAgo(4 - i) }),
      ),
      [],
      getIssue,
    );
    expect(describeStaleProxmoxVeReadings(many, NOW)).toBe(
      'Last Proxmox VE reading: n1 4 hours ago, n2 3 hours ago, n3 2 hours ago and 1 more node.',
    );
  });

  it('uses a distinct cluster or falls back to the ID when connection names collide', () => {
    const duplicate = (id: string, clusterName?: string, name = 'pve1'): Resource => ({
      ...resource(id, { status: 'stale' }, name),
      proxmox: { instance: 'lab', clusterName },
    });
    const summary = summarizeProxmoxVeReadings(
      [
        duplicate('pve-east', 'East'),
        duplicate('pve-west', undefined, ' PVE1 '),
        duplicate('pve-remote'),
      ],
      [],
      getIssue,
    );
    expect(summary.nodes.map((n) => n.name)).toEqual(
      expect.arrayContaining(['pve1 (East)', 'PVE1 (ID: pve-west)', 'pve1 (ID: pve-remote)']),
    );
  });

  it('falls back to the id when a node has no name and counts guest-only staleness', () => {
    const unnamed = summarizeProxmoxVeReadings(
      [resource('node-id', { status: 'stale', lastSeen: hoursAgo(0.25) }, '  ')],
      [],
      getIssue,
    );
    expect(describeStaleProxmoxVeReadings(unnamed, NOW)).toBe(
      'Last Proxmox VE reading: node-id 15 mins ago.',
    );

    const guestsOnly = summarizeProxmoxVeReadings(
      [resource('pve1', { status: 'online', lastSeen: hoursAgo(0) })],
      [resource('vm-100', { status: 'stale' }), resource('ct-200', { status: 'stale' })],
      getIssue,
    );
    expect(describeStaleProxmoxVeReadings(guestsOnly, NOW)).toBe('Affected: 2 guests.');
  });
});

describe('offline nodes', () => {
  const node = (id: string, instance: string, status: string, source: string, name = id) =>
    ({
      ...resource(id, { status: source, lastSeen: hoursAgo(1) }, name),
      status,
      proxmox: { instance, nodeName: name },
    }) as Resource;
  const guest = (id: string, parentId: string, nodeName = parentId) =>
    ({
      ...resource(id, { status: 'unauthorized' }),
      type: 'vm',
      parentId,
      proxmox: { nodeName },
    }) as Resource;

  it('reports a down node and its guests as offline, not as failed collections', () => {
    const nodes = [
      node('pve1', 'lab', 'online', 'online'),
      node('pve3', 'lab', 'offline', 'unauthorized'),
    ];
    const summary = summarizeProxmoxVeReadings(nodes, [guest('vm-300', 'pve3')], getIssue);
    expect(summary.offlineNodes.map((n) => n.name)).toEqual(['pve3']);
    expect(summary.hasCollectionError).toBe(false);

    // A failure elsewhere still shows.
    const mixed = summarizeProxmoxVeReadings(
      nodes,
      [guest('vm-300', 'pve3'), guest('vm-100', 'pve1')],
      getIssue,
    );
    expect(mixed.collectionErrorGuestCount).toBe(1);
  });

  it('keeps a connection that answers for none of its nodes a failed collection', () => {
    // A refused login marks the connection's nodes offline too.
    const summary = summarizeProxmoxVeReadings(
      [node('pve1', 'lab', 'offline', 'unauthorized'), node('pve9', 'other', 'online', 'online')],
      [],
      getIssue,
    );
    expect(summary.offlineNodes).toEqual([]);
    expect(summary.collectionErrorNodes.map((n) => n.name)).toEqual(['pve1']);
  });

  it('only suppresses guest warnings attributable to the offline connection', () => {
    const nodes = [
      node('site-a', 'a', 'offline', 'stale', 'pve'),
      node('site-b', 'b', 'online', 'online', 'pve'),
    ].map((n) => ({ ...n, clusterId: 'production' }));
    const guests = ['a', 'b', undefined].map((instance, i) => ({
      ...guest('vm-' + i, '', 'pve'),
      clusterId: 'production',
      proxmox: { instance, nodeName: 'pve' },
    }));
    expect(summarizeProxmoxVeReadings(nodes, guests, getIssue).collectionErrorGuestCount).toBe(2);
  });

  it('does not blame an offline node for guests of a namesake on another connection', () => {
    const summary = summarizeProxmoxVeReadings(
      [
        node('site-a', 'a', 'offline', 'stale', 'pve'),
        node('site-b', 'b', 'online', 'online', 'pve'),
      ],
      [guest('vm-1', 'site-a', 'pve'), guest('vm-2', 'site-b', 'pve')],
      getIssue,
    );
    expect(summary.collectionErrorGuestCount).toBe(1);
  });
});

describe('describeFailedProxmoxVeReadings', () => {
  it('names failed nodes ordered by longest silence, caps overflow, and stays separate from stale nodes', () => {
    const summary = summarizeProxmoxVeReadings(
      [
        resource('pve-fail-1', { status: 'unauthorized', lastSeen: hoursAgo(2) }),
        resource('pve-fail-2', { status: 'unauthorized' }),
        resource('pve-fail-3', { status: 'unauthorized', lastSeen: hoursAgo(12) }),
        resource('pve-stale-1', { status: 'stale', lastSeen: hoursAgo(5) }),
      ],
      [],
      getIssue,
    );
    expect(summary.hasCollectionError).toBe(true);
    expect(summary.collectionErrorNodes.map((n) => n.name)).toEqual([
      'pve-fail-3',
      'pve-fail-1',
      'pve-fail-2',
    ]);
    expect(describeFailedProxmoxVeReadings(summary, NOW)).toBe(
      'Last Proxmox VE reading: pve-fail-3 12 hours ago, pve-fail-1 2 hours ago and pve-fail-2 (no reading time reported).',
    );
    expect(describeStaleProxmoxVeReadings(summary, NOW)).toBe(
      'Last Proxmox VE reading: pve-stale-1 5 hours ago.',
    );

    const guestsOnly = summarizeProxmoxVeReadings(
      [resource('pve1', { status: 'online', lastSeen: hoursAgo(0) })],
      [resource('vm-200', { status: 'unauthorized' })],
      getIssue,
    );
    expect(describeFailedProxmoxVeReadings(guestsOnly, NOW)).toBe('Affected: 1 guest.');
    expect(describeStaleProxmoxVeReadings(guestsOnly, NOW)).toBeNull();
  });
});
