import { describe, expect, it } from 'vitest';
import type { Resource } from '@/types/resource';
import {
  getResourceMetricsHistoryCurrentMetrics,
  getResourceMetricsHistoryDeferredMetrics,
  getResourceMetricsHistoryGroups,
  resourceSupportsMetricsHistory,
} from '../resourceDetailDrawerMetricsHistoryModel';

const resource = (patch: Partial<Resource>): Resource =>
  ({
    id: 'r1',
    name: 'r1',
    displayName: 'r1',
    platformId: 'r1',
    sourceType: 'api',
    status: 'online',
    lastSeen: Date.now(),
    ...patch,
  }) as Resource;

const truenas = (patch: Partial<Resource>): Resource =>
  resource({ platformType: 'truenas', sources: ['truenas'], ...patch });

const charted = (value: Resource): string[] =>
  getResourceMetricsHistoryGroups(value).flatMap((group) =>
    group.series.map((series) => series.metric),
  );

// Pulse records only what each platform sends. These lists match what the
// real pollers store: internal/api/proxmox_service_history_test.go and
// truenas_chart_history_test.go.
describe('charts are drawn only for readings Pulse records', () => {
  it.each(['pbs', 'pmg'] as const)('charts CPU, memory and disk for a %s server', (type) => {
    const server = resource({
      type,
      platformType: type === 'pbs' ? 'proxmox-pbs' : 'proxmox-pmg',
      sources: [type],
      metricsTarget: { resourceType: 'agent', resourceId: `${type}-main` },
    });
    expect(charted(server)).toEqual(['cpu', 'memory', 'disk']);
    // The Backup servers page joins a server with the agent on its machine and
    // charts that agent's history.
    expect(charted({ ...server, sources: [type, 'agent'] })).toEqual(
      expect.arrayContaining(['netin', 'diskread', 'temperature']),
    );
  });

  it('draws no charts for a TrueNAS virtual machine', () => {
    const vm = truenas({
      type: 'vm',
      metricsTarget: { resourceType: 'vm', resourceId: 'system:nas/vm:1' },
    });
    expect(resourceSupportsMetricsHistory(vm)).toBe(false);
    expect(resourceSupportsMetricsHistory({ ...vm, sources: ['truenas', 'agent'] })).toBe(true);
  });

  it('leaves disk usage out of a TrueNAS app', () => {
    const app = truenas({
      type: 'app-container',
      metricsTarget: { resourceType: 'app-container', resourceId: 'system:nas/app:plex' },
    });
    expect(charted(app)).toEqual(['cpu', 'memory', 'netin', 'netout', 'diskread', 'diskwrite']);
  });

  it('charts a TrueNAS disk without busy time, and its rates only where TrueNAS sends them', () => {
    const disk = truenas({
      type: 'physical_disk',
      metricsTarget: { resourceType: 'disk', resourceId: 'SERIAL1' },
    });
    expect(charted(disk)).toEqual(['smart_temp']);
    expect(charted({ ...disk, diskIO: { readRate: 0, writeRate: 0 } })).toEqual([
      'diskread',
      'diskwrite',
      'smart_temp',
    ]);
    expect(charted({ ...disk, sources: ['truenas', 'agent'] })).toContain('disk');
  });
});

it('gives a PBS datastore the same percentage live, last known and in its history', () => {
  // 1000 in total, 50 of it only for root: PBS says 900 of 950, which is stored.
  const datastore = (status: 'online' | 'stale') =>
    resource({
      type: 'storage',
      platformType: 'proxmox-pbs',
      sources: ['pbs'],
      metricsTarget: { resourceType: 'storage', resourceId: 'pbs-main/backups' },
      disk: { current: 94.7, used: 900, total: 1000, free: 50 },
      sourceStatus: {
        pbs: {
          status,
          lastSeen: new Date(Date.now() - (status === 'stale' ? 25 * 60_000 : 0)).toISOString(),
        },
      },
    });
  expect(getResourceMetricsHistoryCurrentMetrics(datastore('online')).usage).toBe(94.7);
  const stale = datastore('stale');
  expect(getResourceMetricsHistoryCurrentMetrics(stale).usage).toBeUndefined();
  expect(getResourceMetricsHistoryDeferredMetrics(stale).usage?.lastKnownValue).toBe(94.7);
});
