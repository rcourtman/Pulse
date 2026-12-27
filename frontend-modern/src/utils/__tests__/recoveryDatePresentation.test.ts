import { describe, expect, it } from 'vitest';
import {
  getRecoveryFilterDateLabel,
  getRecoveryFullDateLabel,
  getRecoveryPrettyDateLabel,
  parseRecoveryDateKey,
  recoveryDateKeyFromTimestamp,
} from '@/utils/recoveryDatePresentation';

describe('recoveryDatePresentation', () => {
  it('builds and parses recovery date keys', () => {
    const timestamp = Date.UTC(2026, 2, 9, 12, 30, 0);
    const key = recoveryDateKeyFromTimestamp(timestamp);
    expect(key).toBe('2026-03-09');

    const parsed = parseRecoveryDateKey(key);
    expect(parsed.getFullYear()).toBe(2026);
    expect(parsed.getMonth()).toBe(2);
    expect(parsed.getDate()).toBe(9);
  });

  it('formats recovery date labels', () => {
    const key = '2026-03-09';
    expect(getRecoveryPrettyDateLabel(key)).toContain('Mar');
    expect(getRecoveryFullDateLabel(key)).toContain('2026');
    const filterLabel = getRecoveryFilterDateLabel(key);
    expect(filterLabel).toContain('Mar');
    expect(filterLabel).toContain('9');
    expect(filterLabel).toContain('2026');
  });
});
