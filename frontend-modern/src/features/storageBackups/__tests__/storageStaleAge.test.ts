import { describe, expect, it } from 'vitest';
import {
  formatStorageStaleLabel,
  formatStorageStaleRefreshSentence,
  resolveStorageStaleAge,
} from '../storageStaleAge';

describe('storageStaleAge', () => {
  const baseNow = Date.parse('2026-12-06T12:00:00Z');

  it('resolves compact silence ages from valid timestamps and ticks forward with nowMs', () => {
    const twentyFiveMinsAgo = baseNow - 25 * 60_000;
    expect(resolveStorageStaleAge(twentyFiveMinsAgo, null, baseNow)).toBe('25m');
    expect(resolveStorageStaleAge(twentyFiveMinsAgo, null, baseNow + 60_000)).toBe('26m');
    expect(resolveStorageStaleAge(baseNow - 3 * 3_600_000, null, baseNow)).toBe('3h');
  });

  it('rejects Go zero-time and pre-2000 timestamps and falls back to backend reportedAge', () => {
    const goZeroMs = Date.parse('0001-01-01T00:00:00Z');
    expect(resolveStorageStaleAge(goZeroMs, null, baseNow)).toBeNull();
    expect(resolveStorageStaleAge(0, null, baseNow)).toBeNull();
    expect(resolveStorageStaleAge(null, '18m', baseNow)).toBe('18m');
    expect(resolveStorageStaleAge(goZeroMs, '18m', baseNow)).toBe('18m');
  });

  it('keeps backend reportedAge until live timestamp catches up, then ticks live', () => {
    const tenMinsAgo = baseNow - 10 * 60_000;
    expect(resolveStorageStaleAge(tenMinsAgo, '14m', baseNow)).toBe('14m');
    expect(resolveStorageStaleAge(tenMinsAgo, '14m', baseNow + 4 * 60_000)).toBe('14m');
    expect(resolveStorageStaleAge(tenMinsAgo, '14m', baseNow + 5 * 60_000)).toBe('15m');
  });

  it('formats live refresh sentences and falls back cleanly to reportedAge', () => {
    const twentyFiveMinsAgo = baseNow - 25 * 60_000;
    expect(formatStorageStaleRefreshSentence(twentyFiveMinsAgo, null, baseNow)).toBe(
      ' Last successful refresh 25 mins ago.',
    );
    expect(formatStorageStaleRefreshSentence(twentyFiveMinsAgo, null, baseNow + 60_000)).toBe(
      ' Last successful refresh 26 mins ago.',
    );
    expect(formatStorageStaleRefreshSentence(null, '18m', baseNow)).toBe(
      ' Last successful refresh 18m ago.',
    );
    expect(
      formatStorageStaleRefreshSentence(Date.parse('0001-01-01T00:00:00Z'), null, baseNow),
    ).toBe('');
  });

  it('formats stale labels with compact age suffix only when an age is known', () => {
    expect(formatStorageStaleLabel('Stale', '25m')).toBe('Stale · 25m');
    expect(formatStorageStaleLabel('Stale data', '12m')).toBe('Stale data · 12m');
    expect(formatStorageStaleLabel('Stale', null)).toBe('Stale');
    expect(formatStorageStaleLabel('Stale data', null)).toBe('Stale data');
  });
});
