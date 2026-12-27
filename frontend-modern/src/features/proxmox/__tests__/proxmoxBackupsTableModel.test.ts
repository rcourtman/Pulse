import { describe, expect, it } from 'vitest';

import {
  COVERAGE_SORT_DEFAULT_DIRECTION,
  RECOVERABLE_SORT_DEFAULT_DIRECTION,
  cmpNumber,
  cmpString,
  formatDurationFromSeconds,
} from '../proxmoxBackupsTableModel';

describe('proxmoxBackupsTableModel', () => {
  describe('duration formatting', () => {
    it('formats raw seconds', () => {
      expect(formatDurationFromSeconds(0)).toBe('—');
      expect(formatDurationFromSeconds(45)).toBe('45s');
      expect(formatDurationFromSeconds(125)).toBe('2m 5s');
      expect(formatDurationFromSeconds(5400)).toBe('1h 30m');
    });
  });

  describe('comparators', () => {
    it('sorts strings case-insensitively and pushes blanks last', () => {
      expect(cmpString('alpha', 'beta', 'asc')).toBeLessThan(0);
      expect(cmpString('alpha', 'beta', 'desc')).toBeGreaterThan(0);
      expect(cmpString('Zeta', 'alpha', 'asc')).toBeGreaterThan(0);
      expect(cmpString('', 'alpha', 'asc')).toBe(1);
      expect(cmpString('alpha', '', 'asc')).toBe(-1);
    });

    it('sorts numbers and pushes missing values last regardless of direction', () => {
      expect(cmpNumber(1, 2, 'asc')).toBeLessThan(0);
      expect(cmpNumber(1, 2, 'desc')).toBeGreaterThan(0);
      expect(cmpNumber(undefined, 5, 'asc')).toBe(1);
      expect(cmpNumber(undefined, 5, 'desc')).toBe(1);
      expect(cmpNumber(Number.NaN, 5, 'asc')).toBe(1);
    });
  });

  describe('default sort directions', () => {
    it('defaults numeric/timestamp columns to desc and string columns to asc', () => {
      expect(COVERAGE_SORT_DEFAULT_DIRECTION.workload).toBe('asc');
      expect(COVERAGE_SORT_DEFAULT_DIRECTION.latest).toBe('desc');
      expect(RECOVERABLE_SORT_DEFAULT_DIRECTION.size).toBe('desc');
    });
  });
});
