import { describe, expect, it } from 'vitest';
import type { StorageRecord } from '@/features/storageBackups/models';
import type { StorageAlertRowState } from '@/features/storageBackups/storageAlertState';
import {
  buildStoragePoolsTableGroups,
  buildStoragePoolsTableRowModel,
} from '@/features/storageBackups/storagePoolsTablePresentation';
import { buildStorageNodeOnlineByLabel } from '@/components/Storage/storagePageState';
import type { StorageGroupedRecords } from '@/components/Storage/useStorageModel';
import type { Resource } from '@/types/resource';
import { getStoragePoolLinkedDisks } from '@/features/storageBackups/storagePoolDetailPresentation';
import { buildStoragePoolDrawerExceptionRows } from '@/features/storageBackups/storagePoolDrawerPresentation';

const baseRecord = (overrides: Partial<StorageRecord> = {}): StorageRecord =>
  ({
    id: 'storage-1',
    name: 'tank',
    source: {
      platform: 'truenas',
      type: 'storage',
      label: 'TrueNAS',
    },
    category: 'pool',
    health: 'healthy',
    statusLabel: 'Healthy',
    refs: {},
    capacity: { totalBytes: 100, usedBytes: 40, freeBytes: 60 },
    ...overrides,
  }) as StorageRecord;

const baseAlertState = (overrides: Partial<StorageAlertRowState> = {}): StorageAlertRowState => ({
  hasAlert: false,
  alertCount: 0,
  severity: null,
  hasUnacknowledgedAlert: false,
  unacknowledgedCount: 0,
  acknowledgedCount: 0,
  hasAcknowledgedOnlyAlert: false,
  ...overrides,
});

describe('storage pools table presentation', () => {
  it('builds group models with canonical expansion state', () => {
    const groups = buildStoragePoolsTableGroups(
      [
        {
          key: 'pve1',
          items: [baseRecord()],
          stats: {
            totalBytes: 100,
            usedBytes: 40,
            usagePercent: 40,
            byHealth: { healthy: 1, warning: 0, critical: 0, offline: 0, unknown: 0 },
          },
        } as StorageGroupedRecords,
      ],
      'node',
      new Set(['pve1']),
    );

    expect(groups).toEqual([
      expect.objectContaining({
        key: 'pve1',
        expanded: true,
        showHeader: true,
      }),
    ]);
  });

  it.each([
    ['warning', 'unacknowledged', 'Full in ~4 days'],
    ['offline', 'none', null],
  ] as const)('states an open alert on storage whose host is %s', (status, state, headline) => {
    const row = buildStoragePoolsTableRowModel(
      baseRecord({ details: { node: 'tower' } as StorageRecord['details'] }),
      {
        expandedPoolId: null,
        highlightedRecordId: null,
        nodeOnlineByLabel: buildStorageNodeOnlineByLabel([{ name: 'tower', status } as Resource]),
        getRecordAlertState: () =>
          baseAlertState({
            hasAlert: true,
            severity: 'warning',
            hasUnacknowledgedAlert: true,
            headline: 'Full in ~4 days',
          }),
      },
    );
    expect(row.alertDataAttrs['data-alert-state']).toBe(state);
    expect(row.alertHeadline).toBe(headline);
  });

  it('builds row alert presentation from canonical storage inputs', () => {
    const record = baseRecord({
      id: 'storage-2',
      details: { node: 'tower' } as StorageRecord['details'],
    });

    const row = buildStoragePoolsTableRowModel(record, {
      expandedPoolId: 'storage-2',
      highlightedRecordId: null,
      nodeOnlineByLabel: new Map([['tower', false]]),
      getRecordAlertState: () =>
        baseAlertState({
          hasAlert: true,
          alertCount: 1,
          severity: 'critical',
          hasUnacknowledgedAlert: true,
          unacknowledgedCount: 1,
        }),
    });

    expect(row.expanded).toBe(true);
    expect(row.parentNodeOnline).toBe(false);
    expect(row.alertDataAttrs).toEqual({
      'data-row-id': 'storage-2',
      'data-alert-state': 'none',
      'data-alert-severity': 'critical',
      'data-resource-highlighted': 'false',
    });
    expect(row.rowClass).toContain('bg-surface-alt');
    expect(Object.prototype.hasOwnProperty.call(row, 'rowStyle')).toBe(false);
  });

  it('lifts linked disks with a stale source into the expanded pool drawer', () => {
    const record = baseRecord({
      details: {
        node: 'pve1',
        parentId: 'node-pve1',
        type: 'zfspool',
        zfsPool: {
          state: 'ONLINE',
          readErrors: 0,
          writeErrors: 0,
          checksumErrors: 0,
          devices: [
            { name: 'sda', type: 'disk', state: 'ONLINE' },
            { name: 'sdb', type: 'disk', state: 'ONLINE' },
          ],
        },
      } as StorageRecord['details'],
    });
    const disk = (dev: string, stale: boolean): Resource =>
      ({
        id: `disk-${dev}`,
        parentId: 'node-pve1',
        type: 'physical_disk',
        name: `/dev/${dev}`,
        displayName: `/dev/${dev}`,
        platformId: 'pve1',
        platformType: 'proxmox-pve',
        sourceType: 'agent',
        status: 'online',
        lastSeen: Date.now(),
        sourceStatus: stale
          ? {
              agent: {
                status: 'stale',
                lastSeen: new Date(Date.now() - 25 * 60_000).toISOString(),
                error: 'agent heartbeat timed out',
              },
            }
          : { agent: { status: 'online' } },
        platformData: {
          physicalDisk: { devPath: `/dev/${dev}`, model: 'Disk', storageState: 'ONLINE' },
        },
      }) as Resource;

    const linkedDisks = getStoragePoolLinkedDisks(record, [disk('sda', true), disk('sdb', false)]);
    expect(linkedDisks.map((linked) => linked.devPath)).toEqual(['/dev/sda', '/dev/sdb']);

    const rows = buildStoragePoolDrawerExceptionRows({
      record,
      zfsSummary: null,
      linkedDisks,
      getDiskHeat: () => null,
    });
    const diskData = rows.find((row) => row.label === 'Disk data');
    expect(diskData?.value).toContain('/dev/sda: Retained last-known disk readings.');
    expect(diskData?.value).toContain('agent heartbeat timed out');
    expect(diskData?.value).not.toContain('/dev/sdb');
  });
});
