import { describe, expect, it } from 'vitest';
import {
  getZfsPoolErrorOverlayClass,
  getZfsPoolStateTextClass,
} from '@/features/storageBackups/zfsPresentation';

describe('zfsPresentation', () => {
  it('returns canonical pool tooltip classes', () => {
    expect(getZfsPoolStateTextClass(true)).toBe('text-red-700 dark:text-red-400 font-bold');
    expect(getZfsPoolStateTextClass(false)).toBe('text-emerald-700 dark:text-green-400');
    expect(getZfsPoolErrorOverlayClass(true)).toContain('border-red-500');
    expect(getZfsPoolErrorOverlayClass(false)).toBe('');
  });
});
