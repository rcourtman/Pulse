import { describe, expect, it } from 'vitest';
import type { AvailabilityInterval } from '@/api/availabilityHistory';
import { backupWindow, compareAvailability } from './backupAvailability';

const instant = (ms: number) => new Date(ms).toISOString();
const part = (
  start: number,
  end: number,
  outcome: AvailabilityInterval['outcome'] = 'reachable',
  revision = 2,
  windowReadings = start < 20000 && end > 10000 ? 1 : 0,
) => ({ start: instant(start), end: instant(end), outcome, revision, windowReadings });
const compare = (...intervals: AvailabilityInterval[]) =>
  compareAvailability({ start: 10000, end: 20000 }, 'one', {
    start: instant(0),
    end: instant(30000),
    targets: [{ targetId: 'one', currentRevision: 2, intervals }],
  });

describe('backup availability', () => {
  it('distinguishes the last millisecond from a failure starting at completion', () => {
    expect(compare(part(0, 19999), part(19999, 22000, 'unreachable')).timing).toBe('during');
    expect(compare(part(0, 20000), part(20000, 22001, 'unreachable')).timing).toBe('after');
    expect(compare(part(0, 10000, 'unreachable'), part(10000, 20000)).timing).toBe('before');
  });
  it('separates partial evidence from absence and never treats gaps as success', () => {
    expect(compare().timing).toBe('incomplete');
    expect(compare(part(0, 30000)).timing).toBe('clear');
    const before = part(0, 10000, 'unreachable');
    const after = part(20000, 30000, 'unreachable');
    expect(compare(before, part(10000, 20000), after).timing).toBe('both');
    expect(compare(before, after).timing).toBe('incomplete');
    expect(compare(part(10000, 12000), part(12001, 20000)).incomplete).toBe(true);
    expect(compare(part(10000, 20000, 'indeterminate')).incomplete).toBe(true);
    expect(compare(part(11000, 12000, 'unreachable'))).toMatchObject({
      incomplete: true,
      timing: 'during',
    });
    expect(compare(part(10000, 20000)).incomplete).toBe(false);
  });
  it('separates live readings from valid context on either side of a short backup', () => {
    for (const outcome of ['reachable', 'unreachable'] as const) {
      const carried = part(0, 30000, outcome, 2, 0);
      const result = compare(carried);
      expect(result).toMatchObject({ timing: 'incomplete', readings: 0, carried: true });
      expect(result.segments).toEqual([
        { start: 0, end: 10000, state: outcome },
        { start: 10000, end: 20000, state: 'unknown' },
        { start: 20000, end: 30000, state: outcome },
      ]);
      expect(compare({ ...carried, windowReadings: undefined }).timing).toBe('incomplete');
    }
    expect(compare(part(0, 30000, 'reachable', 2, 4))).toMatchObject({
      timing: 'clear',
      readings: 4,
    });
    expect(compare(part(0, 15000, 'unreachable', 2, 0), part(15000, 30000))).toMatchObject({
      timing: 'incomplete',
      readings: 1,
    });
    expect(
      compare(part(0, 15000, 'reachable', 2, 0), part(15000, 30000, 'unreachable')),
    ).toMatchObject({ timing: 'during', incomplete: true, readings: 1 });
    expect(() => compare(part(0, 30000, 'reachable', 2, -1))).toThrow();
  });
  it('excludes stale definitions and rejects malformed evidence', () => {
    expect(compare(part(10000, 20000, 'unreachable', 1))).toMatchObject({
      changed: true,
      incomplete: true,
      timing: 'incomplete',
    });
    expect(() => compare(part(10000, 15000), part(14999, 20000))).toThrow();
  });
  it('never infers a finish from a rounded or reconstructed duration', () => {
    const task = {
      id: 'a',
      startedAt: instant(10000),
      status: 'OK',
      label: 'OK',
      startedMs: 10000,
      durationSeconds: 10,
    };
    expect(typeof backupWindow(task)).toBe('string');
    const recorded = { ...task, recordedEndMs: 20250 };
    expect(backupWindow(recorded)).toEqual({ start: 10000, end: 20250 });
    expect(backupWindow(recorded, 20250)).toEqual({ start: 10000, end: 20250 });
    expect(backupWindow(recorded, 20251)).toContain('newer backup');
  });
});
