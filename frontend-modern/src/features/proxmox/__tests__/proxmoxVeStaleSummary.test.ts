import { describe, expect, it } from 'vitest';
import type { Resource } from '@/types/resource';
import {
  type ProxmoxVeReadingIssue,
  describeCollectionErrorProxmoxVeReadings,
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

describe('describeCollectionErrorProxmoxVeReadings', () => {
  it('names failed nodes with their last reading ages, caps at three, and falls back to guest counts', () => {
    const failedNodes = summarizeProxmoxVeReadings(
      [
        resource('pve-b', { status: 'unauthorized', lastSeen: hoursAgo(2) }),
        resource('pve-a', { status: 'unauthorized' }),
        resource('pve-c', { status: 'unauthorized', lastSeen: hoursAgo(8) }),
        resource('pve-d', { status: 'unauthorized', lastSeen: hoursAgo(1) }),
        resource('pve-stale', { status: 'stale', lastSeen: hoursAgo(20) }),
      ],
      [resource('vm-100', { status: 'unauthorized' })],
      getIssue,
    );
    expect(failedNodes.hasCollectionError).toBe(true);
    expect(failedNodes.collectionErrorNodes.map((n) => n.name)).toEqual([
      'pve-c',
      'pve-b',
      'pve-d',
      'pve-a',
    ]);
    expect(describeCollectionErrorProxmoxVeReadings(failedNodes, NOW)).toBe(
      'Last Proxmox VE reading: pve-c 8 hours ago, pve-b 2 hours ago, pve-d 1 hour ago and 1 more node.',
    );
    expect(describeStaleProxmoxVeReadings(failedNodes, NOW)).toBe(
      'Last Proxmox VE reading: pve-stale 20 hours ago.',
    );

    const guestOnlyFailure = summarizeProxmoxVeReadings(
      [resource('pve1', { status: 'online', lastSeen: hoursAgo(0) })],
      [resource('vm-100', { status: 'unauthorized' })],
      getIssue,
    );
    expect(describeCollectionErrorProxmoxVeReadings(guestOnlyFailure, NOW)).toBe(
      'Affected: 1 guest.',
    );
    expect(describeStaleProxmoxVeReadings(guestOnlyFailure, NOW)).toBeNull();
  });
});
