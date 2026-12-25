import { cleanup, render } from '@solidjs/testing-library';
import { afterEach, describe, expect, it } from 'vitest';
import { getWorkloadIORateBand, WorkloadIORateValue } from '../WorkloadIORateValue';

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

describe('WorkloadIORateValue tooltip', () => {
  afterEach(cleanup);

  it('names the measurer only when it is not the row platform', () => {
    const emphasis = { className: 'text-muted', showOutlierHint: false };
    const title = (sourceNote?: string) =>
      render(() => (
        <WorkloadIORateValue value={2 * MIB} relativeEmphasis={emphasis} sourceNote={sourceNote} />
      ))
        .container.querySelector('span')!
        .getAttribute('title');
    expect(title()).toBe('2.00 MB/s');
    expect(title('Latest from Pulse agent')).toBe('2.00 MB/s (Latest from Pulse agent)');
  });
});
