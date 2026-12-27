import { describe, expect, it } from 'vitest';
import { isCephType } from '@/features/storageBackups/storageDomain';
import { getStorageBarZfsSummary } from '@/features/storageBackups/storageBarPresentation';
import { getZfsPoolStateTextClass } from '@/features/storageBackups/zfsPresentation';
import type { ZFSPool } from '@/types/api';

describe('storageDomain', () => {
  describe('isCephType', () => {
    it('returns true for ceph storage types', () => {
      expect(isCephType('rbd')).toBe(true);
      expect(isCephType('cephfs')).toBe(true);
      expect(isCephType('ceph')).toBe(true);
      expect(isCephType('RBD')).toBe(true);
      expect(isCephType(' CePhFs ')).toBe(true);
    });

    it('returns false for non-ceph storage types', () => {
      expect(isCephType('dir')).toBe(false);
      expect(isCephType('lvm')).toBe(false);
      expect(isCephType('zfspool')).toBe(false);
      expect(isCephType('pbs')).toBe(false);
      expect(isCephType('')).toBe(false);
    });

    it('handles undefined and null', () => {
      expect(isCephType(undefined)).toBe(false);
      expect(isCephType(null)).toBe(false);
    });
  });
});

describe('ZFS pool state in storage', () => {
  const pool: ZFSPool = {
    name: 'tank',
    state: 'SUSPENDED',
    status: '',
    scan: 'scrub repaired 0B in 00:10:05 with 0 errors on Sun Dec 13 00:34:06 2026',
    readErrors: 0,
    writeErrors: 0,
    checksumErrors: 0,
    devices: [],
  };

  it('keeps an unusable pool red while its error counters are zero', () => {
    const summary = getStorageBarZfsSummary(pool);
    expect(summary).toMatchObject({ state: 'SUSPENDED', hasErrors: false, isScrubbing: false });
    expect(getZfsPoolStateTextClass(Boolean(summary?.hasErrors), summary?.state)).toContain(
      'text-red-700',
    );
  });
});
