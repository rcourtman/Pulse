import { describe, expect, it } from 'vitest';
import { getWorkloadIORateBand } from '../WorkloadIORateValue';

const KIB = 1024;
const MIB = 1024 ** 2;

describe('getWorkloadIORateBand', () => {
  it('ignores negative and non-finite inputs while treating 0 B/s as below-1k', () => {
    expect(getWorkloadIORateBand(-1)).toBeNull();
    expect(getWorkloadIORateBand(Number.NaN)).toBeNull();
    expect(getWorkloadIORateBand(Number.POSITIVE_INFINITY)).toBeNull();
    expect(getWorkloadIORateBand(0)).toBe('below-1k');
  });

  it('classifies boundaries on formatSpeed 1024-based units', () => {
    expect(getWorkloadIORateBand(512)).toBe('below-1k');
    expect(getWorkloadIORateBand(KIB - 1)).toBe('below-1k');
    expect(getWorkloadIORateBand(KIB)).toBe('from-1k');
    expect(getWorkloadIORateBand(MIB - 1)).toBe('from-1k');
    expect(getWorkloadIORateBand(MIB)).toBe('from-1m');
    expect(getWorkloadIORateBand(10 * MIB - 1)).toBe('from-1m');
    expect(getWorkloadIORateBand(10 * MIB)).toBe('from-10m');
  });
});
