import { describe, expect, it } from 'vitest';
import { isCephType } from '@/features/storageBackups/storageDomain';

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
