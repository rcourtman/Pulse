import { describe, expect, it } from 'vitest';
import type { Resource } from '@/types/resource';
import {
  mergeCanonicalResourceDeltaSnapshot,
  mergeCanonicalResourceSnapshot,
  nodeFromResource,
} from '@/utils/resourceStateAdapters';

type FacetKey = 'proxmox' | 'truenas';

const host = (key: FacetKey, facet: Record<string, unknown>, mirrored: boolean): Resource =>
  ({
    id: 'agent-1',
    type: 'agent',
    name: 'host',
    displayName: 'host',
    platformId: 'host',
    platformType: key === 'proxmox' ? 'proxmox-pve' : key,
    sourceType: 'api',
    sources: [key],
    status: 'online',
    lastSeen: 1000,
    [key]: facet,
    // REST rows mirror the facet here; websocket rows do not.
    platformData: { sources: [key], ...(mirrored ? { [key]: { ...facet } } : {}) },
  }) as unknown as Resource;

const paths = [
  ['full', false],
  ['full', true],
  ['delta', false],
  ['delta', true],
] as const;

const merge = (
  path: 'full' | 'delta',
  mirrored: boolean,
  key: FacetKey,
  before: Record<string, unknown>,
  after: Record<string, unknown>,
) => {
  const previous = mergeCanonicalResourceSnapshot([host(key, before, mirrored)], []);
  const incoming = host(key, after, mirrored);
  const [merged] =
    path === 'full'
      ? mergeCanonicalResourceSnapshot([incoming], previous)
      : mergeCanonicalResourceDeltaSnapshot(
          [incoming],
          previous,
          new Set([incoming.id]),
          new Map([[incoming.id, [key]]]),
        );
  const facets = merged as unknown as Record<string, Record<string, unknown>>;
  return {
    merged: merged!,
    facet: facets[key]!,
    mirror: facets.platformData![key] as Record<string, unknown>,
  };
};

describe.each(paths)('facts withdrawn by omission, %s merge, mirrored: %s', (path, mirrored) => {
  const node = { nodeName: 'pve1', instance: 'pve', pveVersion: '9.0' };

  it.each([{ haState: 'online' }, {}])('ends node maintenance: %j', (ha) => {
    const { merged, facet, mirror } = merge(
      path,
      mirrored,
      'proxmox',
      { ...node, sensorSetupOutdated: false, haMaintenance: true, haState: 'maintenance' },
      { nodeName: 'pve1', instance: 'pve', sensorSetupOutdated: false, ...ha },
    );
    for (const record of [facet, mirror]) {
      expect(record.haMaintenance).toBeUndefined();
      expect(record.haState).toBe(ha.haState);
      expect(record.pveVersion).toBe('9.0');
    }
    expect(nodeFromResource(merged)?.haMaintenance ?? false).toBe(false);
  });

  it('keeps node maintenance through a partial facet', () => {
    const { facet, mirror } = merge(
      path,
      mirrored,
      'proxmox',
      { ...node, sensorSetupOutdated: false, haMaintenance: true, haState: 'maintenance' },
      node,
    );
    for (const record of [facet, mirror]) {
      expect(record).toMatchObject({ haMaintenance: true, haState: 'maintenance' });
    }
  });

  const system = { hostname: 'nas', version: '25.04', uptimeSeconds: 60 };
  const unread = [{ kind: 'apps', accessDenied: true }];

  it('clears the unread TrueNAS inventory once a poll reads it', () => {
    const { facet, mirror } = merge(path, mirrored, 'truenas', { ...system, unread }, system);
    for (const record of [facet, mirror]) {
      expect(record.unread).toBeUndefined();
      expect(record.version).toBe('25.04');
    }
  });

  it('keeps the unread TrueNAS inventory through a partial facet', () => {
    const { facet, mirror } = merge(
      path,
      mirrored,
      'truenas',
      { ...system, unread },
      { hostname: 'nas' },
    );
    for (const record of [facet, mirror]) expect(record.unread).toEqual(unread);
  });
});
