import { describe, expect, it } from 'vitest';

import type { Resource } from '@/types/resource';
import {
  buildCephClusterContentSections,
  buildCephClusterDetailSections,
  getCephClusterExceptionRows,
  getCephClusterFacts,
  getCephClusterStaleNotice,
  getCephPoolAlertResourceIds,
} from '../proxmoxCephClusterDrawerModel';

const cluster = (ceph: Partial<NonNullable<Resource['ceph']>> = {}): Resource =>
  ({
    id: 'ceph-main',
    type: 'ceph',
    name: 'ceph-main',
    platformId: 'homelab',
    platformType: 'proxmox-pve',
    sourceType: 'api',
    status: 'online',
    lastSeen: 1,
    tags: ['prod'],
    disk: { total: 10 * 1024 ** 4, used: 4 * 1024 ** 4, free: 6 * 1024 ** 4, current: 40 },
    ceph: {
      fsid: '8f1c2d3e-0000-4b8c-9d2e-1234567890ab',
      healthStatus: 'HEALTH_OK',
      numMons: 3,
      numMgrs: 2,
      numOsds: 4,
      numOsdsUp: 4,
      numOsdsIn: 4,
      numPGs: 128,
      pools: [
        {
          name: 'rbd',
          storedBytes: 1024 ** 3,
          availableBytes: 2 * 1024 ** 3,
          objects: 1500,
          percentUsed: 33.3,
        },
      ],
      services: [
        { type: 'mon', running: 3, total: 3 },
        { type: 'mgr', running: 1, total: 2 },
      ],
      ...ceph,
    },
  }) as Resource;

describe('proxmoxCephClusterDrawerModel', () => {
  it('lifts nothing for a healthy cluster', () => {
    expect(
      getCephClusterExceptionRows(cluster({ services: [{ type: 'mon', running: 3, total: 3 }] })),
    ).toEqual([]);
  });

  it('lifts each health check, down OSDs, short daemons and nearly full pools', () => {
    const rows = getCephClusterExceptionRows(
      cluster({
        healthStatus: 'HEALTH_ERR',
        healthChecks: [
          { code: 'OSD_DOWN', severity: 'HEALTH_WARN', summary: '1 osds down' },
          { code: 'POOL_FULL', severity: 'HEALTH_ERR', summary: '1 pool(s) full' },
        ],
        numOsdsUp: 3,
        pools: [{ name: 'rbd', storedBytes: 1, availableBytes: 0, objects: 1, percentUsed: 97.1 }],
      }),
    );
    expect(rows.map((row) => [row.label, row.value, row.tone])).toEqual([
      ['Health', '1 osds down', 'warning'],
      ['Health', '1 pool(s) full', 'danger'],
      ['OSDs', '3 of 4 up, 4 in', 'warning'],
      ['MGR daemons', '1 of 2 running', 'warning'],
      ['Pool rbd', '97.1% used', 'danger'],
    ]);
  });

  it('falls back to the health message when no checks are reported', () => {
    const rows = getCephClusterExceptionRows(
      cluster({ healthStatus: 'HEALTH_WARN', healthMessage: 'clock skew detected', services: [] }),
    );
    expect(rows).toEqual([
      expect.objectContaining({ label: 'Health', value: 'clock skew detected', tone: 'warning' }),
    ]);
  });

  it('leaves out a fact an open alert already states', () => {
    const rows = getCephClusterExceptionRows(
      cluster({
        healthStatus: 'HEALTH_WARN',
        healthChecks: [{ code: 'OSD_DOWN', severity: 'HEALTH_WARN', summary: '1 osds down' }],
        services: [],
      }),
      ['Ceph cluster ceph-main: 1 osds down'],
    );
    expect(rows).toEqual([]);
  });

  it('leaves out an object count Proxmox does not report', () => {
    const pool = { storedBytes: 1024 ** 3, availableBytes: 1024 ** 3, percentUsed: 50 };
    const [pools] = buildCephClusterContentSections(
      cluster({ pools: [{ name: 'rbd', objects: 0, ...pool }] }),
    );
    expect(pools.rows[0].value).toBe('50.0% used · 1.00 GB stored · 1.00 GB available');
  });

  it('keeps pools and daemons in view as content cards', () => {
    const [pools, services] = buildCephClusterContentSections(cluster());
    expect(pools.label).toBe('Pools (1)');
    expect(pools.rows[0]).toMatchObject({
      label: 'rbd',
      layout: 'stacked',
      wrap: true,
      value: '33.3% used · 1.00 GB stored · 2.00 GB available · 1,500 objects',
    });
    expect(pools.rows[0].progress?.value).toBeCloseTo(33.3);
    expect(services.rows.map((row) => [row.label, row.value, row.tone])).toEqual([
      ['MON', '3 of 3 running', 'success'],
      ['MGR', '1 of 2 running', 'warning'],
    ]);
  });

  it('drops empty content cards so the drawer can say so plainly', () => {
    expect(buildCephClusterContentSections(cluster({ pools: [], services: [] }))).toEqual([]);
  });

  it('keeps identifiers and raw health text behind Details, wrapping copyable values', () => {
    const sections = buildCephClusterDetailSections(
      cluster({ healthStatus: 'HEALTH_WARN', healthMessage: 'clock skew detected' }),
    );
    expect(sections.map((section) => section.label)).toEqual(['Cluster', 'Health', 'Topology']);
    const fsid = sections[0].rows.find((row) => row.label === 'FSID');
    expect(fsid).toMatchObject({ value: '8f1c2d3e-0000-4b8c-9d2e-1234567890ab', wrap: true });
    expect(sections[0].rows.find((row) => row.label === 'Tags')?.value).toBe('prod');
    expect(sections[1].rows.map((row) => row.label)).toEqual(['Status', 'Message']);
    expect(sections[2].rows.find((row) => row.label === 'Placement groups')?.value).toBe('128');
  });

  it('states capacity, OSDs, reported topology and placement groups in one facts line', () => {
    expect(getCephClusterFacts(cluster())).toEqual([
      '40.0% used · 4.00 TB of 10.0 TB',
      'OSDs 4 of 4 up, 4 in',
      'MON 3 · MGR 2',
      '128 placement groups',
    ]);
  });

  it('qualifies an unreported topology count without hiding monitor runtime evidence', () => {
    const resource = cluster({ numMons: 0 });
    expect(getCephClusterFacts(resource)).toContain('MON topology not reported · MGR 2');
    expect(
      buildCephClusterDetailSections(resource).find(({ label }) => label === 'Topology')?.rows,
    ).toContainEqual(expect.objectContaining({ label: 'Monitors', value: 'Not reported' }));
    expect(
      buildCephClusterContentSections(resource).find(({ label }) => label === 'Services')?.rows,
    ).toContainEqual(expect.objectContaining({ label: 'MON', value: '3 of 3 running' }));
  });

  it('returns stale notices from top-level sourceStatus ahead of platformData and lifts Readings into Worth checking', () => {
    const staleCluster: Resource = {
      ...cluster({ services: [{ type: 'mon', running: 3, total: 3 }] }),
      sourceStatus: {
        proxmox: { status: 'error', error: 'Proxmox API request timed out' },
      },
    };
    expect(getCephClusterStaleNotice(staleCluster)).toEqual({
      kind: 'collection-error',
      badge: 'Poll failed',
      detail: 'Ceph collection error: Proxmox API request timed out',
    });

    const rows = getCephClusterExceptionRows(staleCluster);
    expect(rows).toEqual([
      expect.objectContaining({
        label: 'Readings',
        value:
          'Ceph collection error: Proxmox API request timed out. Shown figures are last reported values.',
        tone: 'warning',
        wrap: true,
      }),
    ]);

    // Live WebSocket recovery on top-level sourceStatus clears stale platformData.
    const recoveredCluster: Resource = {
      ...staleCluster,
      sourceStatus: { proxmox: { status: 'online' } },
      platformData: { sourceStatus: { proxmox: { status: 'stale' } } },
    };
    expect(getCephClusterStaleNotice(recoveredCluster)).toBeNull();
    expect(getCephClusterExceptionRows(recoveredCluster)).toEqual([]);

    // Older fixtures carrying sourceStatus under platformData still surface staleness.
    const legacyStaleCluster: Resource = {
      ...cluster({ services: [] }),
      platformData: { sourceStatus: { proxmox: { status: 'stale' } } },
    };
    expect(getCephClusterStaleNotice(legacyStaleCluster)).toEqual({
      kind: 'stale',
      badge: 'Stale data',
      detail: 'No recent Ceph report',
    });

    // Explicit error/unauthorized statuses without an error string still classify as collection errors.
    const unauthorizedCluster: Resource = {
      ...cluster({ services: [] }),
      sourceStatus: { proxmox: { status: 'unauthorized' } },
    };
    expect(getCephClusterStaleNotice(unauthorizedCluster)).toEqual({
      kind: 'collection-error',
      badge: 'Poll failed',
      detail: 'Ceph authentication failed',
    });

    const failedCluster: Resource = {
      ...cluster({ services: [] }),
      sourceStatus: { proxmox: { status: 'failed' } },
    };
    expect(getCephClusterStaleNotice(failedCluster)).toEqual({
      kind: 'collection-error',
      badge: 'Poll failed',
      detail: 'Ceph collection failed',
    });

    const unpolledErrorCluster: Resource = {
      ...cluster({ services: [] }),
      sourceStatus: { proxmox: { status: 'unknown', error: 'dial tcp: i/o timeout' } },
    };
    expect(getCephClusterStaleNotice(unpolledErrorCluster)).toEqual({
      kind: 'collection-error',
      badge: 'Poll failed',
      detail: 'Ceph collection error: dial tcp: i/o timeout',
    });
  });

  it('qualifies backend health staleness with report age, keeps pending quiet, and demotes positive service tones when stale', () => {
    const healthStaleCluster: Resource = {
      ...cluster({
        services: [
          { type: 'mon', running: 3, total: 3 },
          { type: 'mgr', running: 1, total: 2 },
        ],
      }),
      health: {
        verdict: 'stale',
        reasons: [{ code: 'telemetry_stale', detail: '14m' }],
      },
    };
    expect(getCephClusterStaleNotice(healthStaleCluster)).toEqual({
      kind: 'stale',
      badge: 'Stale · 14m',
      detail: 'No Ceph report for 14m',
    });

    const serviceRows = buildCephClusterContentSections(healthStaleCluster).find(
      ({ label }) => label === 'Services',
    )?.rows;
    expect(serviceRows).toEqual([
      expect.objectContaining({ label: 'MON', value: '3 of 3 running', tone: 'default' }),
      expect.objectContaining({ label: 'MGR', value: '1 of 2 running', tone: 'warning' }),
    ]);

    const erroredWithAge: Resource = {
      ...healthStaleCluster,
      sourceStatus: {
        proxmox: { status: 'error', error: 'Proxmox API request timed out' },
      },
    };
    expect(getCephClusterStaleNotice(erroredWithAge)).toEqual({
      kind: 'collection-error',
      badge: 'Poll failed · 14m',
      detail: 'Ceph collection error: Proxmox API request timed out (last report 14m ago)',
    });

    const pendingCluster: Resource = {
      ...cluster({ services: [] }),
      sourceStatus: { proxmox: { status: 'pending' } },
    };
    expect(getCephClusterStaleNotice(pendingCluster)).toBeNull();
  });

  it('derives live silence ages from sourceStatus.proxmox.lastSeen, ignores linked agents and Go zero-time, and advances Readings rows', () => {
    const now = Date.UTC(2026, 11, 5, 12, 0, 0);
    const lastSeen = now - 25 * 60_000;
    const providerTimedCluster: Resource = {
      ...cluster({ services: [{ type: 'mon', running: 3, total: 3 }] }),
      sourceStatus: {
        agent: { status: 'online', lastSeen: new Date(now - 5_000).toISOString() },
        proxmox: { status: 'stale', lastSeen: new Date(lastSeen).toISOString() },
      },
    };
    expect(getCephClusterStaleNotice(providerTimedCluster, now)).toEqual({
      kind: 'stale',
      badge: 'Stale · 25m',
      detail: 'No Ceph report for 25m',
      lastReadingMs: lastSeen,
    });
    expect(getCephClusterExceptionRows(providerTimedCluster, [], now + 60_000)).toEqual([
      expect.objectContaining({
        label: 'Readings',
        value: 'No Ceph report for 26m. Shown figures are last reported values.',
        tone: 'warning',
      }),
    ]);

    const zeroTimeCluster: Resource = {
      ...cluster({ services: [] }),
      sourceStatus: { proxmox: { status: 'stale', lastSeen: '0001-01-01T00:00:00Z' } },
    };
    expect(getCephClusterStaleNotice(zeroTimeCluster, now)).toEqual({
      kind: 'stale',
      badge: 'Stale data',
      detail: 'No recent Ceph report',
    });

    const pendingErroredCluster: Resource = {
      ...cluster({ services: [] }),
      health: { verdict: 'stale', reasons: [{ code: 'telemetry_stale', detail: '14m' }] },
      sourceStatus: {
        proxmox: { status: 'pending', error: 'Proxmox API TLS handshake timeout' },
      },
    };
    expect(getCephClusterStaleNotice(pendingErroredCluster, now)).toEqual({
      kind: 'collection-error',
      badge: 'Poll failed · 14m',
      detail: 'Ceph collection error: Proxmox API TLS handshake timeout (last report 14m ago)',
    });

    const unrelatedAgentErroredCluster: Resource = {
      ...cluster({ services: [] }),
      health: { verdict: 'stale', reasons: [{ code: 'telemetry_stale', detail: '45m' }] },
      sourceStatus: {
        agent: { status: 'error', error: 'agent socket timeout' },
      },
    };
    expect(getCephClusterStaleNotice(unrelatedAgentErroredCluster, now)).toBeNull();
  });

  it('resolves Ceph pool storage override ids and applies configured pool thresholds', () => {
    const multiPool = cluster({
      services: [],
      pools: [
        { name: 'bulk', storedBytes: 88, availableBytes: 12, objects: 10, percentUsed: 88 },
        { name: 'default-rbd', storedBytes: 86, availableBytes: 14, objects: 10, percentUsed: 86 },
        { name: 'fast-nvme', storedBytes: 74, availableBytes: 26, objects: 10, percentUsed: 74 },
      ],
    });
    expect(getCephPoolAlertResourceIds(multiPool, multiPool.ceph!.pools![0])).toEqual([
      'homelab-ceph-pool-bulk',
      'agent:homelab-ceph-pool-bulk',
      'ceph-main-ceph-pool-bulk',
      'agent:ceph-main-ceph-pool-bulk',
    ]);

    const thresholdsByPool: Record<string, { warning: number; critical: number }> = {
      bulk: { warning: 90, critical: 95 },
      'default-rbd': { warning: 80, critical: 85 },
      'fast-nvme': { warning: 65, critical: 70 },
    };
    const resolver = (pool: { name: string }) => thresholdsByPool[pool.name];

    const exceptions = getCephClusterExceptionRows(multiPool, [], undefined, resolver);
    expect(exceptions.map((row) => [row.label, row.value, row.tone])).toEqual([
      ['Pool default-rbd', '86.0% used', 'danger'],
      ['Pool fast-nvme', '74.0% used', 'danger'],
    ]);

    const [poolsSection] = buildCephClusterContentSections(multiPool, resolver);
    expect(poolsSection.rows.map((row) => [row.label, row.tone, row.progress?.fillClass])).toEqual([
      ['bulk', undefined, 'bg-metric-normal-bg dark:bg-metric-normal-bg'],
      ['default-rbd', 'danger', 'bg-metric-critical-bg dark:bg-metric-critical-bg'],
      ['fast-nvme', 'danger', 'bg-metric-critical-bg dark:bg-metric-critical-bg'],
    ]);
  });
});
