import { describe, expect, it } from 'vitest';
import {
  buildStorageCapacityDeltaPresentation,
  computeStorageCapacityDelta,
  formatStorageCapacityDelta,
  getStorageCapacityDeltaToneClass,
} from '@/features/storageBackups/storageCapacityDeltaPresentation';

const HOUR = 60 * 60 * 1000;
const DAY = 24 * HOUR;

describe('storageCapacityDeltaPresentation', () => {
  // Readings every 30 minutes that end now and grow evenly by `total` bytes.
  const steadyGrowth = (hours: number, total: number) => {
    // Read the clock once: a tick between readings would shorten the range.
    const start = Date.now() - hours * HOUR;
    return Array.from({ length: hours * 2 + 1 }, (_, index) => ({
      timestamp: start + index * 0.5 * HOUR,
      value: 1_000 + (total * index) / (hours * 2),
    }));
  };

  it('reports the whole change between the start and the end of the range', () => {
    expect(computeStorageCapacityDelta(steadyGrowth(24, 100), DAY)).toBeCloseTo(100);
    expect(computeStorageCapacityDelta(steadyGrowth(24, -100), DAY)).toBeCloseTo(-100);
    // Hourly history can start most of an hour late.
    expect(computeStorageCapacityDelta(steadyGrowth(23, 100), DAY)).toBeCloseTo(100);
  });

  it('gives no figure for a storage with much less history than the range', () => {
    expect(computeStorageCapacityDelta([], DAY)).toBeNull();
    expect(computeStorageCapacityDelta(steadyGrowth(2, 100), DAY)).toBeNull();
    expect(computeStorageCapacityDelta(steadyGrowth(18, 100), DAY)).toBeNull();
    expect(buildStorageCapacityDeltaPresentation(steadyGrowth(2, 100), '24h', DAY)).toMatchObject({
      label: '—',
      title: 'Not enough history to show the change over 24h.',
    });
  });

  it('counts only the last range when the history reaches further back', () => {
    expect(computeStorageCapacityDelta(steadyGrowth(96, 400), DAY)).toBeCloseTo(100);
  });

  it('formats increase, decrease, and neutral deltas canonically', () => {
    expect(formatStorageCapacityDelta(2048)).toBe('+2.00 KB');
    expect(formatStorageCapacityDelta(-2048)).toBe('-2.00 KB');
    expect(formatStorageCapacityDelta(0)).toBe('0 B');
    expect(formatStorageCapacityDelta(null)).toBe('—');
  });

  it('builds tone and title metadata for operator-visible growth labels', () => {
    expect(getStorageCapacityDeltaToneClass(100)).toBe('text-amber-700 dark:text-amber-300');
    expect(getStorageCapacityDeltaToneClass(-100)).toBe('text-sky-700 dark:text-sky-300');
    expect(getStorageCapacityDeltaToneClass(0)).toBe('text-muted');

    expect(buildStorageCapacityDeltaPresentation([], '24h', DAY)).toEqual({
      deltaBytes: null,
      label: '—',
      title: 'Not enough history to show the change over 24h.',
      toneClass: 'text-muted',
    });
    expect(
      buildStorageCapacityDeltaPresentation(
        [
          { timestamp: 1, value: 100 },
          { timestamp: 1 + DAY, value: 100 },
        ],
        '24h',
        DAY,
      ),
    ).toEqual({
      deltaBytes: 0,
      label: '0 B',
      title: 'No used-capacity change over 24h.',
      toneClass: 'text-muted',
    });
  });
});
