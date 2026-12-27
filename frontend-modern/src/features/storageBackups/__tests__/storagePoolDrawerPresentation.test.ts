import { describe, expect, it } from 'vitest';
import type { StorageRecord } from '@/features/storageBackups/models';
import {
  buildStoragePoolDetailZfsSummary,
  type StoragePoolDetailLinkedDisk,
} from '@/features/storageBackups/storagePoolDetailPresentation';
import {
  buildStoragePoolDrawerDetailSections,
  buildStoragePoolDrawerExceptionRows,
  buildStoragePoolDrawerZfsSections,
  getStoragePoolDrawerDeferredMetrics,
  getStoragePoolDrawerFacts,
  getStoragePoolLinkedDiskSummary,
} from '@/features/storageBackups/storagePoolDrawerPresentation';

const record = (overrides: Partial<StorageRecord> = {}): StorageRecord => ({
  id: 'storage-1',
  name: 'tank',
  category: 'pool',
  health: 'healthy',
  location: { label: 'truenas01', scope: 'host' },
  capacity: { totalBytes: 1_000, usedBytes: 400, freeBytes: 600, usagePercent: 40 },
  capabilities: ['capacity', 'health'],
  source: { platform: 'truenas', family: 'onprem', origin: 'resource', adapterId: 'resource' },
  observedAt: Date.now(),
  ...overrides,
});

const linkedDisk = (overrides: Partial<StoragePoolDetailLinkedDisk> = {}) =>
  ({
    id: 'disk-1',
    devPath: '/dev/sda',
    model: 'Disk A',
    role: '',
    state: '',
    sizeLabel: '',
    diskType: 'hdd',
    alertResourceIds: [],
    temperature: 0,
    hasIssue: false,
    spunDown: false,
    errorCount: 0,
    ioLabel: '',
    ...overrides,
  }) satisfies StoragePoolDetailLinkedDisk;

describe('storage pool drawer presentation', () => {
  it('lists nothing worth checking for a healthy pool', () => {
    expect(
      buildStoragePoolDrawerExceptionRows({
        record: record(),
        zfsSummary: null,
        linkedDisks: [linkedDisk({ temperature: 35 })],
        getDiskHeat: () => null,
      }),
    ).toEqual([]);
  });

  it.each([
    ['online', 'warning', ''],
    ['faulted', 'danger', 'Faulted: '],
  ])('explains a failed poll without hiding a pool state of %s', (status, tone, prefix) => {
    expect(
      buildStoragePoolDrawerExceptionRows({
        record: record({
          statusLabel: status,
          freshness: 'stale',
          freshnessWarning: 'collection',
          freshnessObservedAt: null,
          freshnessError: 'API token rejected',
        }),
        zfsSummary: null,
        linkedDisks: [],
        getDiskHeat: () => null,
      }),
    ).toEqual([
      expect.objectContaining({
        label: 'State',
        tone,
        value: `${prefix}Poll failed. Retained last-known storage values. API token rejected`,
      }),
    ]);
  });

  it('lifts reduced protection, disk errors and hot disks, but not a retained reading', () => {
    const rows = buildStoragePoolDrawerExceptionRows({
      record: record({ protectionReduced: true, protectionSummary: 'One mirror member missing' }),
      zfsSummary: null,
      linkedDisks: [
        linkedDisk({ errorCount: 2 }),
        linkedDisk({ devPath: '/dev/sdb', hasIssue: true }),
        linkedDisk({ devPath: '/dev/sdc', temperature: 66 }),
        linkedDisk({
          devPath: '/dev/sdd',
          temperature: 70,
          temperatureLastKnownTitle: 'Last known reading, not current',
        }),
      ],
      getDiskHeat: (disk) => (disk.temperature >= 65 ? 'critical' : null),
    });
    expect(rows.map((row) => [row.label, row.value, row.tone])).toEqual([
      ['Protection', 'One mirror member missing', 'danger'],
      ['Disk', '/dev/sda: 2 errors', 'warning'],
      ['Disk', '/dev/sdb: reallocated sectors', 'warning'],
      ['Disk temperature', '/dev/sdc: 66°C', 'danger'],
    ]);
  });

  it('names linked disks whose readings stopped refreshing while the pool is current', () => {
    const detail = 'Retained last-known disk readings. Last successful refresh 2 hours ago.';
    const rows = buildStoragePoolDrawerExceptionRows({
      record: record({ freshness: 'fresh' }),
      zfsSummary: null,
      linkedDisks: [
        linkedDisk({ devPath: '/dev/sda', staleDetail: detail }),
        linkedDisk({ devPath: '/dev/sdb' }),
      ],
      getDiskHeat: () => null,
    });
    expect(rows.map((row) => [row.label, row.value, row.tone])).toEqual([
      ['Disk data', `/dev/sda: ${detail}`, 'warning'],
    ]);
  });

  it('groups several stale linked disks into one row and keeps a shared reason', () => {
    const detail = 'Retained last-known disk readings. Agent stopped reporting';
    const rows = buildStoragePoolDrawerExceptionRows({
      record: record(),
      zfsSummary: null,
      linkedDisks: [
        linkedDisk({ devPath: '/dev/sda', staleDetail: detail }),
        linkedDisk({ devPath: '/dev/sdb', staleDetail: detail }),
        linkedDisk({ devPath: '/dev/sdc' }),
      ],
      getDiskHeat: () => null,
    });
    expect(rows.map((row) => row.value)).toEqual([`2 of 3 disks (/dev/sda, /dev/sdb): ${detail}`]);
  });

  it('falls back to a plain reason when stale linked disks disagree on why', () => {
    const rows = buildStoragePoolDrawerExceptionRows({
      record: record(),
      zfsSummary: null,
      linkedDisks: [
        linkedDisk({ devPath: '/dev/sda', staleDetail: 'Retained last-known disk readings. A' }),
        linkedDisk({ devPath: '/dev/sdb', staleDetail: 'Retained last-known disk readings. B' }),
      ],
      getDiskHeat: () => null,
    });
    expect(rows.map((row) => row.value)).toEqual([
      '2 of 2 disks (/dev/sda, /dev/sdb): Retained last-known disk readings.',
    ]);
  });

  it('carries a stale disk reason into the row hover text', () => {
    expect(
      getStoragePoolLinkedDiskSummary(
        linkedDisk({ state: 'ONLINE', staleDetail: 'Retained last-known disk readings.' }),
      ),
    ).toBe('Disk A · ONLINE · Stale data: Retained last-known disk readings.');
    expect(getStoragePoolLinkedDiskSummary(linkedDisk({ errorCount: 1 }))).toMatch(
      /\b1 error\b(?!s)/,
    );
    expect(getStoragePoolLinkedDiskSummary(linkedDisk({ state: 'ONLINE' }))).toBe(
      'Disk A · ONLINE',
    );
  });

  it('does not repeat disk staleness for a pool that is itself stale', () => {
    expect(
      buildStoragePoolDrawerExceptionRows({
        record: record({ freshness: 'stale', health: 'warning' }),
        zfsSummary: null,
        linkedDisks: [linkedDisk({ staleDetail: 'Retained last-known disk readings.' })],
        getDiskHeat: () => null,
      }).some((row) => row.label === 'Disk data'),
    ).toBe(false);
  });

  it('keeps the whole device tree in front and moves pool counters into Worth checking', () => {
    const zfs = buildStoragePoolDetailZfsSummary(
      record({
        details: {
          zfsPool: {
            name: 'tank',
            state: 'ONLINE',
            scan: 'scrub in progress',
            readErrors: 1,
            writeErrors: 0,
            checksumErrors: 0,
            devices: [
              { name: 'mirror-0', type: 'mirror', state: 'ONLINE' },
              { name: 'sdb', type: 'disk', state: 'DEGRADED' },
            ],
          },
        },
      }),
    );
    const sections = buildStoragePoolDrawerZfsSections(zfs);
    expect(sections.map((section) => section.label)).toEqual(['ZFS pool', 'ZFS devices (2)']);
    expect(sections[0].rows.map((row) => row.label)).toEqual(['State', 'Scan']);
    expect(sections[1].rows.map((row) => [row.label, row.tone, row.layout, row.wrap])).toEqual([
      ['mirror-0', 'default', 'stacked', true],
      ['sdb', 'warning', 'stacked', true],
    ]);
  });

  it('keeps configuration, topology and datasets for Details', () => {
    const sections = buildStoragePoolDrawerDetailSections({
      configRows: [{ label: 'Node', value: 'truenas01' }],
      topologyRows: [],
      zfsSummary: null,
    });
    expect(sections.map((section) => section.label)).toEqual(['Configuration']);
    expect(sections[0].rows[0]).toMatchObject({ label: 'Node', value: 'truenas01', wrap: true });
  });

  it('states facts plainly and never a used amount for a stale pool', () => {
    expect(getStoragePoolDrawerFacts(record())).toEqual([
      'pool',
      '400 B of 1000 B used',
      'On truenas01',
    ]);
    expect(getStoragePoolDrawerFacts(record({ freshness: 'stale' }))).toContain('1000 B total');
    // Proxmox lists content types comma-separated without spaces.
    expect(getStoragePoolDrawerFacts(record({ details: { content: 'images,rootdir' } }))).toContain(
      'Holds images, rootdir',
    );
  });

  it('keeps linked disk poll failures distinct from quiet stale disks without duplicating prefixes', () => {
    const failedLinked = {
      id: 'disk-failed',
      devPath: '/dev/sda',
      model: 'Samsung 870 EVO',
      role: 'data',
      state: 'online',
      sizeLabel: '1 TB',
      diskType: 'ssd',
      alertResourceIds: [],
      temperature: 38,
      staleDetail:
        'Poll failed. Retained last-known disk readings. Last successful refresh 15 mins ago. smartctl failed',
      hasIssue: false,
      spunDown: false,
      errorCount: 0,
      ioLabel: '',
    };
    const quietLinked = {
      ...failedLinked,
      id: 'disk-stale',
      devPath: '/dev/sdb',
      staleDetail: 'Retained last-known disk readings. Last successful refresh 15 mins ago.',
    };

    expect(getStoragePoolLinkedDiskSummary(failedLinked)).toContain(
      'Poll failed. Retained last-known disk readings.',
    );
    expect(getStoragePoolLinkedDiskSummary(failedLinked)).not.toContain('Stale data: Poll failed.');
    expect(getStoragePoolLinkedDiskSummary(quietLinked)).toContain(
      'Stale data: Retained last-known disk readings.',
    );

    const failedRows = buildStoragePoolDrawerExceptionRows({
      record: record({ freshness: 'fresh' }),
      zfsSummary: null,
      linkedDisks: [failedLinked],
      getDiskHeat: () => null,
    });
    expect(failedRows).toContainEqual(
      expect.objectContaining({
        label: 'Disk data',
        value:
          '/dev/sda: Poll failed. Retained last-known disk readings. Last successful refresh 15 mins ago. smartctl failed',
        tone: 'warning',
      }),
    );
  });

  it('includes live refresh age and poll-failed reason in deferred capacity metrics, falling back cleanly when unset', () => {
    const nowMs = Date.UTC(2026, 11, 22, 20, 0, 0);

    expect(
      getStoragePoolDrawerDeferredMetrics(
        record({
          freshness: 'stale',
          freshnessWarning: 'collection',
          freshnessObservedAt: nowMs - 15 * 60_000,
          freshnessError: 'PVE API timeout on pve2',
        }),
        nowMs,
      ),
    ).toEqual({
      usage: {
        lastKnownValue: 40,
        message:
          'Poll failed. Retained last-known storage values. Last successful refresh 15 mins ago. PVE API timeout on pve2',
      },
    });

    expect(
      getStoragePoolDrawerDeferredMetrics(
        record({
          freshness: 'stale',
          freshnessObservedAt: null,
          freshnessReportedAge: undefined,
          freshnessError: undefined,
          freshnessWarning: 'stale',
        }),
        nowMs,
      ),
    ).toEqual({
      usage: {
        lastKnownValue: 40,
        message: 'Retained last-known storage values, not a current reading.',
      },
    });
  });
});
