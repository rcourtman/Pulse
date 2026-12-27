import { describe, expect, it } from 'vitest';
import { formatAvailabilityPercent } from '@/utils/availabilityHistoryPresentation';

describe('formatAvailabilityPercent', () => {
  it('does not round real downtime up to 100%', () => {
    expect(formatAvailabilityPercent(99.996)).toBe('99.99%');
    expect(formatAvailabilityPercent(99.9999)).toBe('99.99%');
  });

  it('keeps other values as they are', () => {
    expect(formatAvailabilityPercent(100)).toBe('100%');
    expect(formatAvailabilityPercent(99.5)).toBe('99.5%');
    expect(formatAvailabilityPercent(0)).toBe('0%');
  });
});
