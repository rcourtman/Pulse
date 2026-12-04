import { describe, expect, it } from 'vitest';
import type { Resource } from '@/types/resource';
import {
  describeStaleProxmoxVeReadings,
  getProxmoxVeLastReadingMs,
  summarizeStaleProxmoxVeReadings,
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

const isStale = (r: Resource) => r.sourceStatus?.proxmox?.status === 'stale';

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
    const summary = summarizeStaleProxmoxVeReadings(
      [resource('pve1', { status: 'online', lastSeen: hoursAgo(0) })],
      [],
      isStale,
    );
    expect(describeStaleProxmoxVeReadings(summary, NOW)).toBeNull();
  });

  it('names one stale node with its last reading age', () => {
    const summary = summarizeStaleProxmoxVeReadings(
      [resource('pve1', { status: 'stale', lastSeen: hoursAgo(10) })],
      [resource('vm-100', { status: 'stale', lastSeen: hoursAgo(10) })],
      isStale,
    );
    expect(describeStaleProxmoxVeReadings(summary, NOW)).toBe(
      'Last Proxmox VE reading: pve1 10 hours ago.',
    );
  });

  it('orders by longest silence, puts unknown times last and caps the list', () => {
    const summary = summarizeStaleProxmoxVeReadings(
      [
        resource('pve-b', { status: 'stale', lastSeen: hoursAgo(1) }),
        resource('pve-a', { status: 'stale' }),
        resource('pve-c', { status: 'stale', lastSeen: hoursAgo(26) }),
        resource('pve-d', { status: 'online', lastSeen: hoursAgo(0) }),
      ],
      [],
      isStale,
    );
    expect(summary.nodes.map((n) => n.name)).toEqual(['pve-c', 'pve-b', 'pve-a']);
    expect(describeStaleProxmoxVeReadings(summary, NOW)).toBe(
      'Last Proxmox VE reading: pve-c 1 day ago, pve-b 1 hour ago and pve-a (no reading time reported).',
    );

    const many = summarizeStaleProxmoxVeReadings(
      ['n1', 'n2', 'n3', 'n4'].map((id, i) =>
        resource(id, { status: 'stale', lastSeen: hoursAgo(4 - i) }),
      ),
      [],
      isStale,
    );
    expect(describeStaleProxmoxVeReadings(many, NOW)).toBe(
      'Last Proxmox VE reading: n1 4 hours ago, n2 3 hours ago, n3 2 hours ago and 1 more node.',
    );
  });

  it('falls back to the id when a node has no name and counts guest-only staleness', () => {
    const unnamed = summarizeStaleProxmoxVeReadings(
      [resource('node-id', { status: 'stale', lastSeen: hoursAgo(0.25) }, '  ')],
      [],
      isStale,
    );
    expect(describeStaleProxmoxVeReadings(unnamed, NOW)).toBe(
      'Last Proxmox VE reading: node-id 15 mins ago.',
    );

    const guestsOnly = summarizeStaleProxmoxVeReadings(
      [resource('pve1', { status: 'online', lastSeen: hoursAgo(0) })],
      [resource('vm-100', { status: 'stale' }), resource('ct-200', { status: 'stale' })],
      isStale,
    );
    expect(describeStaleProxmoxVeReadings(guestsOnly, NOW)).toBe('Affected: 2 guests.');
  });
});
