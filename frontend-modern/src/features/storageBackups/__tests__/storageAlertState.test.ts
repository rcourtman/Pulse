import { describe, expect, it } from 'vitest';
import type { StorageRecord } from '@/features/storageBackups/models';
import {
  asStorageAlertRecord,
  expandCephPoolStorageAlertIds,
  getAlertStorageId,
  getStorageRecordAlertResourceIds,
} from '@/features/storageBackups/storageAlertState';
import { getStorageAlertForecastDaysToFull } from '@/features/storageBackups/storageRowAlertPresentation';
import type { Alert } from '@/types/api';

const makeRecord = (overrides: Partial<StorageRecord> = {}): StorageRecord => ({
  id: 'storage-1',
  name: 'tank',
  category: 'pool',
  health: 'healthy',
  location: { label: 'truenas01', scope: 'host' },
  capacity: { totalBytes: 100, usedBytes: 40, freeBytes: 60, usagePercent: 40 },
  capabilities: ['capacity'],
  source: {
    platform: 'truenas',
    family: 'onprem',
    origin: 'resource',
    adapterId: 'resource-storage',
  },
  observedAt: Date.now(),
  ...overrides,
});

describe('storageAlertState', () => {
  it('normalizes alert collections into canonical alert records', () => {
    expect(
      asStorageAlertRecord([
        { id: 'a', severity: 'critical' },
        { id: 'b', severity: 'warning' },
      ]),
    ).toEqual({
      a: { id: 'a', severity: 'critical' },
      b: { id: 'b', severity: 'warning' },
    });
    expect(asStorageAlertRecord(null)).toEqual({});
  });

  it('gives a storage the alerts of the ZFS pool and devices inside it', () => {
    const storageIdOf = (resourceId: string) => getAlertStorageId({ resourceId } as Alert);
    expect(storageIdOf('lab-pve1-local-zfs/zfs-pool:rpool')).toBe('lab-pve1-local-zfs');
    expect(storageIdOf('lab-pve1-local-zfs/zfs-pool:rpool/device:sdb2')).toBe('lab-pve1-local-zfs');
    expect(storageIdOf('pbs-1/archive')).toBe('pbs-1/archive');
  });

  it('derives storage alert candidate ids canonically', () => {
    expect(
      getStorageRecordAlertResourceIds(
        makeRecord({
          refs: { resourceId: 'legacy-storage-id', platformEntityId: 'cluster-a' },
          details: { node: 'pve1' },
        }),
      ),
    ).toEqual(['storage-1', 'legacy-storage-id', 'cluster-a-pve1-tank']);
  });

  it('includes canonical metricsTarget, PBS legacy dash key, backend aliasIds, and Ceph agent twins', () => {
    expect(
      getStorageRecordAlertResourceIds(
        makeRecord({
          id: 'pbs-main/offsite',
          name: 'offsite',
          source: {
            platform: 'pbs',
            family: 'onprem',
            origin: 'resource',
            adapterId: 'resource-storage',
          },
          metricsTarget: { resourceType: 'storage', resourceId: 'pbs-main/offsite' },
        }),
      ),
    ).toEqual(['pbs-main/offsite', 'pbs-main-offsite']);

    expect(
      getStorageRecordAlertResourceIds(
        makeRecord({
          id: 'homelab-ceph-pool-bulk',
          name: 'bulk',
          details: { aliasIds: ['custom-alias'] },
        }),
      ),
    ).toEqual(['homelab-ceph-pool-bulk', 'agent:homelab-ceph-pool-bulk', 'custom-alias']);

    expect(expandCephPoolStorageAlertIds(['homelab', 'agent:homelab'], 'bulk')).toEqual([
      'homelab-ceph-pool-bulk',
      'agent:homelab-ceph-pool-bulk',
    ]);
  });
});

// The Storage page headline and the Backups page's PBS datastore rows read the
// same forecast field through this one rule.
describe('getStorageAlertForecastDaysToFull', () => {
  const alert = (metadata?: Record<string, unknown>) => ({ metadata }) as unknown as Alert;

  it('reads a finite, non-negative forecast', () => {
    expect(getStorageAlertForecastDaysToFull(alert({ forecastDaysToFull: 4.2 }))).toBe(4.2);
    expect(getStorageAlertForecastDaysToFull(alert({ forecastDaysToFull: 0 }))).toBe(0);
  });

  it('treats a missing, malformed or negative forecast as none', () => {
    expect(getStorageAlertForecastDaysToFull(alert())).toBeNull();
    expect(getStorageAlertForecastDaysToFull(alert({ forecastDaysToFull: '4' }))).toBeNull();
    expect(getStorageAlertForecastDaysToFull(alert({ forecastDaysToFull: Number.NaN }))).toBeNull();
    expect(getStorageAlertForecastDaysToFull(alert({ forecastDaysToFull: -1 }))).toBeNull();
  });
});
