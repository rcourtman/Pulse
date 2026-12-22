import { describe, expect, it } from 'vitest';

import type { Resource, ResourceVMwareMeta } from '@/types/resource';
import {
  formatVmwareClusterServices,
  getVmwareStaleNotice,
  isVmwareHealthStale,
  isVmwareSourceImpaired,
} from '@/utils/vmwareDisplay';

const makeVmwareResource = (overrides: Partial<Resource> = {}): Resource =>
  ({
    id: 'esxi-01',
    type: 'agent',
    name: 'esxi-01.lab.local',
    displayName: 'esxi-01.lab.local',
    status: 'online',
    platformType: 'vmware-vsphere',
    platformScopes: ['vmware-vsphere'],
    sourceType: 'api',
    sources: ['vmware-vsphere'],
    lastSeen: 1_700_000_000_000,
    ...overrides,
  }) as Resource;

describe('vmwareDisplay', () => {
  describe('formatVmwareClusterServices', () => {
    it('returns empty string when meta is undefined', () => {
      expect(formatVmwareClusterServices(undefined)).toBe('');
    });

    it('returns empty string when neither flag is set', () => {
      expect(formatVmwareClusterServices({})).toBe('');
    });

    it.each([
      ['HA enabled', { clusterHaEnabled: true }, 'HA enabled'],
      ['HA disabled', { clusterHaEnabled: false }, 'HA disabled'],
      ['DRS enabled', { clusterDrsEnabled: true }, 'DRS enabled'],
      ['DRS disabled', { clusterDrsEnabled: false }, 'DRS disabled'],
    ])('renders a single flag for %s', (_label, meta, expected) => {
      expect(formatVmwareClusterServices(meta as ResourceVMwareMeta)).toBe(expected);
    });

    it.each([
      [
        'both enabled',
        { clusterHaEnabled: true, clusterDrsEnabled: true },
        'HA enabled · DRS enabled',
      ],
      [
        'both disabled',
        { clusterHaEnabled: false, clusterDrsEnabled: false },
        'HA disabled · DRS disabled',
      ],
      [
        'HA enabled DRS disabled',
        { clusterHaEnabled: true, clusterDrsEnabled: false },
        'HA enabled · DRS disabled',
      ],
      [
        'HA disabled DRS enabled',
        { clusterHaEnabled: false, clusterDrsEnabled: true },
        'HA disabled · DRS enabled',
      ],
    ])('joins both flags with " · " for %s', (_label, meta, expected) => {
      expect(formatVmwareClusterServices(meta as ResourceVMwareMeta)).toBe(expected);
    });

    it('ignores unrelated fields on the meta object', () => {
      expect(
        formatVmwareClusterServices({
          clusterName: 'vc-1',
          clusterHaEnabled: true,
        } as ResourceVMwareMeta),
      ).toBe('HA enabled');
    });
  });

  describe('getVmwareStaleNotice', () => {
    it('returns null for healthy, pending, and unknown sightings without an error', () => {
      expect(getVmwareStaleNotice(makeVmwareResource())).toBeNull();
      expect(
        getVmwareStaleNotice(
          makeVmwareResource({ sourceStatus: { vmware: { status: 'online' } } }),
        ),
      ).toBeNull();
      expect(
        getVmwareStaleNotice(
          makeVmwareResource({ sourceStatus: { vmware: { status: 'pending' } } }),
        ),
      ).toBeNull();
      expect(
        getVmwareStaleNotice(
          makeVmwareResource({ sourceStatus: { 'vmware-vsphere': { status: 'unknown' } } }),
        ),
      ).toBeNull();
    });

    it('qualifies backend health-stale vSphere resources when no unrelated source explains it', () => {
      const stale = makeVmwareResource({
        health: {
          verdict: 'stale',
          reasons: [{ code: 'telemetry_stale', detail: '14m' }],
        },
      });
      expect(getVmwareStaleNotice(stale)).toEqual({
        badge: 'Stale data',
        detail: 'No vCenter report for 14m — showing the last values received',
        kind: 'stale',
        age: '14m',
      });
      expect(isVmwareHealthStale(stale)).toBe(true);
      expect(isVmwareSourceImpaired(stale)).toBe(true);
    });

    it('does not blame vCenter when vCenter is online or only an unrelated source is stale', () => {
      const hybridOnline = makeVmwareResource({
        sourceStatus: { vmware: { status: 'online' }, agent: { status: 'stale' } },
        health: {
          verdict: 'stale',
          reasons: [{ code: 'telemetry_stale', detail: '14m' }],
        },
      });
      expect(getVmwareStaleNotice(hybridOnline)).toBeNull();
      expect(isVmwareHealthStale(hybridOnline)).toBe(false);
      expect(isVmwareSourceImpaired(hybridOnline)).toBe(false);

      const agentOnlyStale = makeVmwareResource({
        sourceStatus: { agent: { status: 'stale' } },
        health: {
          verdict: 'stale',
          reasons: [{ code: 'telemetry_stale', detail: '14m' }],
        },
      });
      expect(getVmwareStaleNotice(agentOnlyStale)).toBeNull();
    });

    it('classifies collection errors with error kind while preserving age and error detail', () => {
      const errored = makeVmwareResource({
        sourceStatus: {
          vmware: { status: 'error', error: 'dial tcp 10.0.0.5:443: i/o timeout' },
        },
        health: {
          verdict: 'stale',
          reasons: [{ code: 'telemetry_stale', detail: '9m' }],
        },
      });
      expect(getVmwareStaleNotice(errored)).toEqual({
        badge: 'Stale data',
        detail: 'vCenter collection error: dial tcp 10.0.0.5:443: i/o timeout (last report 9m ago)',
        error: 'dial tcp 10.0.0.5:443: i/o timeout',
        kind: 'error',
        age: '9m',
      });
      expect(isVmwareHealthStale(errored)).toBe(false);
      expect(isVmwareSourceImpaired(errored)).toBe(true);
    });

    it('resolves live silence ages from sourceStatus.vmware.lastSeen and ignores Go zero-time placeholders', () => {
      const now = Date.UTC(2026, 11, 6, 12, 0, 0);
      const staleWithLastSeen = makeVmwareResource({
        sourceStatus: {
          vmware: { status: 'stale', lastSeen: new Date(now - 25 * 60_000).toISOString() },
          agent: { status: 'online', lastSeen: new Date(now - 10_000).toISOString() },
        },
      });
      expect(getVmwareStaleNotice(staleWithLastSeen, now)).toEqual({
        badge: 'Stale data',
        detail: 'vCenter has not updated this recently (last report 25m ago)',
        kind: 'stale',
        age: '25m',
        lastReadingMs: now - 25 * 60_000,
      });
      expect(getVmwareStaleNotice(staleWithLastSeen, now + 60_000)).toEqual({
        badge: 'Stale data',
        detail: 'vCenter has not updated this recently (last report 26m ago)',
        kind: 'stale',
        age: '26m',
        lastReadingMs: now - 25 * 60_000,
      });

      const zeroTime = makeVmwareResource({
        sourceStatus: {
          vmware: { status: 'stale', lastSeen: '0001-01-01T00:00:00Z' },
        },
      });
      expect(getVmwareStaleNotice(zeroTime, now)).toEqual({
        badge: 'Stale data',
        detail: 'vCenter has not updated this recently',
        kind: 'stale',
      });
    });

    it('lets live top-level online sourceStatus override a stale platformData copy', () => {
      const recovered = makeVmwareResource({
        sourceStatus: { vmware: { status: 'online' } },
        platformData: { sourceStatus: { vmware: { status: 'stale' } } },
      });
      expect(getVmwareStaleNotice(recovered)).toBeNull();
    });

    it('classifies unestablished pending/unknown vCenter errors as collection errors without borrowing unrelated stale ages', () => {
      const now = Date.UTC(2026, 11, 22, 8, 30, 0);
      const pendingWithErrorAndStaleAgent = makeVmwareResource({
        sourceStatus: {
          vmware: { status: 'pending', error: 'dial tcp 10.0.0.5:443: connection refused' },
          agent: { status: 'stale', lastSeen: new Date(now - 47 * 60_000).toISOString() },
        },
        health: {
          verdict: 'stale',
          reasons: [{ code: 'telemetry_stale', detail: '47m' }],
        },
      });
      expect(getVmwareStaleNotice(pendingWithErrorAndStaleAgent, now)).toEqual({
        badge: 'Stale data',
        detail: 'vCenter collection error: dial tcp 10.0.0.5:443: connection refused',
        error: 'dial tcp 10.0.0.5:443: connection refused',
        kind: 'error',
      });

      const staleZeroTimeWithErroredPendingAgent = makeVmwareResource({
        sourceStatus: {
          vmware: { status: 'stale', lastSeen: '0001-01-01T00:00:00Z' },
          agent: { status: 'pending', error: 'agent handshake timeout' },
        },
        health: {
          verdict: 'stale',
          reasons: [{ code: 'telemetry_stale', detail: '33m' }],
        },
      });
      expect(getVmwareStaleNotice(staleZeroTimeWithErroredPendingAgent, now)).toEqual({
        badge: 'Stale data',
        detail: 'vCenter has not updated this recently',
        kind: 'stale',
      });

      const unrelatedPendingAgentErrorOnly = makeVmwareResource({
        sourceStatus: {
          agent: { status: 'pending', error: 'agent handshake timeout' },
        },
        health: {
          verdict: 'stale',
          reasons: [{ code: 'telemetry_stale', detail: '33m' }],
        },
      });
      expect(getVmwareStaleNotice(unrelatedPendingAgentErrorOnly, now)).toBeNull();
    });
  });
});
