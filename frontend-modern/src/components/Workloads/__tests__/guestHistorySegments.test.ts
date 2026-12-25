import { describe, expect, it } from 'vitest';
import { getGuestDrawerHistorySegments } from '../guestDrawerModel';

const point = (timestamp: number, value = 0) => ({ timestamp, value, min: value, max: value });

describe('stored History segments', () => {
  it('retains real points and both sides of each missing in-panel time', () => {
    const points = Object.freeze([point(1), point(2), point(4), point(6), point(7)]);
    const times = Object.freeze([1, 2, 3, 4, 5, 6, 7]);
    const segments = getGuestDrawerHistorySegments(points, times);
    expect(segments).toEqual([[points[0], points[1]], [points[2]], [points[3], points[4]]]);
    expect(segments.flat()).toEqual(points);
    expect(segments[1][0]).toBe(points[2]);
  });

  it('keeps duplicate-time readings in the same segment, without creating a new time', () => {
    const points = [point(1, 0), point(1, 10), point(2, 20), point(4, 30)];
    expect(getGuestDrawerHistorySegments(points, [1, 2, 3, 4])).toEqual([
      points.slice(0, 3),
      [points[3]],
    ]);
  });

  it('cannot guess gaps from elapsed time when all stored times match', () => {
    const points = [point(1), point(1_000_000)];
    expect(getGuestDrawerHistorySegments(points, [1, 1_000_000])).toEqual([points]);
  });

  it('breaks the line across an outage of the whole panel', () => {
    const minute = 60_000;
    const times = [0, 1, 2, 3, 4, 20, 21, 22, 40, 41, 42, 43].map((value) => value * minute);
    const points = times.map((time) => point(time));
    expect(getGuestDrawerHistorySegments(points, times).map((segment) => segment.length)).toEqual([
      5, 3, 4,
    ]);
  });

  it('keeps sparse older readings joined to dense recent ones, and irregular ones whole', () => {
    const joined = (minutes: number[]) => {
      const times = minutes.map((value) => value * 60_000);
      return getGuestDrawerHistorySegments(
        times.map((time) => point(time)),
        times,
      ).length;
    };
    expect(joined([0, 60, 120, 180, 240, 300, 301, 302, 303, 304])).toBe(1);
    expect(joined([0, 1, 3, 4, 6, 7, 8, 10, 11])).toBe(1);
    expect(joined([0, 0.2, 0.4, 0.6, 1.8, 2, 2.2])).toBe(1);
  });

  it('keeps an empty series empty and never accepts a point outside the group times', () => {
    expect(getGuestDrawerHistorySegments([], [1, 2, 3])).toEqual([]);
    expect(getGuestDrawerHistorySegments([point(1)], [])).toEqual([]);
    expect(getGuestDrawerHistorySegments([point(1), point(2), point(3)], [1, 3])).toEqual([
      [point(1), point(3)],
    ]);
  });

  it('preserves every point at the existing request bound', () => {
    const times = Array.from({ length: 240 }, (_, index) => index);
    const points = times.filter((time) => time % 2 === 0).map((time) => point(time));
    const segments = getGuestDrawerHistorySegments(points, times);
    expect(segments).toHaveLength(120);
    expect(segments.every((segment) => segment.length === 1)).toBe(true);
    expect(segments.flat()).toEqual(points);
  });
});
