import { createEffect, createRoot } from 'solid-js';
import { afterEach, describe, expect, it, vi } from 'vitest';

import { formatRelativeTime, formatTimeUntil } from '@/utils/format';
import {
  RELATIVE_TIME_TICK_MS,
  SERVER_CLOCK_MAX_SAMPLE_RTT_MS,
  getServerClockOffsetMs,
  getServerNow,
  observeServerClockSample,
  observeServerDateHeader,
  resetServerClockOffset,
  useRelativeTimeNow,
  useServerClockOffsetMs,
} from '@/utils/relativeTimeClock';

afterEach(() => {
  resetServerClockOffset();
  vi.useRealTimers();
});

describe('useRelativeTimeNow', () => {
  it('ticks while read inside a component and stops when nothing reads it', () => {
    vi.useFakeTimers({ now: new Date('2026-10-06T10:00:00Z') });

    const { now, dispose } = createRoot((dispose) => ({ now: useRelativeTimeNow(), dispose }));
    expect(now()).toBe(Date.parse('2026-10-06T10:00:00Z'));

    vi.advanceTimersByTime(RELATIVE_TIME_TICK_MS);
    expect(now()).toBe(Date.parse('2026-10-06T10:00:30Z'));

    dispose();
    expect(vi.getTimerCount()).toBe(0);
  });

  it('reads the wall clock between ticks, so a late reader never trails it', () => {
    vi.useFakeTimers({ now: new Date('2026-10-06T10:00:00Z') });

    const first = createRoot((dispose) => ({ now: useRelativeTimeNow(), dispose }));
    // A second cell mounts 20s after the clock started, before the next tick.
    vi.setSystemTime(new Date('2026-10-06T10:00:20Z'));
    const second = createRoot((dispose) => ({ now: useRelativeTimeNow(), dispose }));

    expect(second.now()).toBe(Date.parse('2026-10-06T10:00:20Z'));
    expect(first.now()).toBe(second.now());

    first.dispose();
    second.dispose();
    expect(vi.getTimerCount()).toBe(0);
  });

  it('reads the time directly outside a reactive owner', () => {
    vi.useFakeTimers({ now: new Date('2026-10-06T10:00:00Z') });
    const now = useRelativeTimeNow();
    vi.setSystemTime(new Date('2026-10-06T12:00:00Z'));
    expect(now()).toBe(Date.parse('2026-10-06T12:00:00Z'));
    expect(vi.getTimerCount()).toBe(0);
  });

  it('keeps synced browsers at an exact 0ms offset across HTTP Date truncation jitter', () => {
    vi.useFakeTimers({ now: new Date('2026-12-14T18:49:12.800Z') });

    expect(
      observeServerDateHeader('Mon, 14 Dec 2026 18:49:12 GMT', {
        requestStartedAtMs: Date.now() - 20,
        responseReceivedAtMs: Date.now(),
      }),
    ).toBe(false);
    expect(getServerClockOffsetMs()).toBe(0);
    expect(getServerNow()).toBe(Date.parse('2026-12-14T18:49:12.800Z'));
  });

  it('anchors mounted readers and default formatters immediately when the browser clock is skewed', () => {
    const serverMs = Date.parse('2026-12-14T18:49:12.000Z');
    const skewedBrowserMs = serverMs + 3_600_000;
    vi.useFakeTimers({ now: skewedBrowserMs });

    const observed: number[] = [];
    const { now, dispose } = createRoot((dispose) => {
      const clock = useRelativeTimeNow();
      createEffect(() => {
        observed.push(clock());
      });
      return { now: clock, dispose };
    });

    expect(observed).toEqual([skewedBrowserMs]);
    expect(formatRelativeTime(new Date(serverMs - 5_000).toISOString(), { compact: true })).toBe(
      '1h ago',
    );

    expect(
      observeServerDateHeader('Mon, 14 Dec 2026 18:49:12 GMT', {
        requestStartedAtMs: skewedBrowserMs - 40,
        responseReceivedAtMs: skewedBrowserMs,
      }),
    ).toBe(true);

    expect(Math.abs(now() - serverMs)).toBeLessThanOrEqual(600);
    expect(observed.length).toBe(2);
    expect(formatRelativeTime(new Date(serverMs - 5_000).toISOString(), { compact: true })).toBe(
      'just now',
    );
    expect(formatTimeUntil(new Date(serverMs + 5 * 60_000).toISOString(), { compact: true })).toBe(
      'in 5m',
    );

    // Small 1s quantization jitter on subsequent samples does not re-trigger readers.
    expect(
      observeServerDateHeader('Mon, 14 Dec 2026 18:49:12 GMT', {
        requestStartedAtMs: skewedBrowserMs - 10,
        responseReceivedAtMs: skewedBrowserMs + 200,
      }),
    ).toBe(false);
    expect(observed.length).toBe(2);

    // Fixing the browser clock back to server time snaps the offset back to 0.
    vi.setSystemTime(serverMs + 10_000);
    expect(
      observeServerDateHeader('Mon, 14 Dec 2026 18:49:22 GMT', {
        requestStartedAtMs: serverMs + 9_980,
        responseReceivedAtMs: serverMs + 10_000,
      }),
    ).toBe(true);
    expect(getServerClockOffsetMs()).toBe(0);

    dispose();
    expect(vi.getTimerCount()).toBe(0);
  });

  it('ignores cached responses, invalid dates, and slow RTT samples', () => {
    const serverMs = Date.parse('2026-12-14T18:49:12.000Z');
    const skewedBrowserMs = serverMs + 3_600_000;
    vi.useFakeTimers({ now: skewedBrowserMs });

    expect(
      observeServerDateHeader('Mon, 14 Dec 2026 18:49:12 GMT', {
        requestStartedAtMs: skewedBrowserMs - 20,
        responseReceivedAtMs: skewedBrowserMs,
        ageHeader: '45',
      }),
    ).toBe(false);
    expect(
      observeServerDateHeader('not-a-date', {
        requestStartedAtMs: skewedBrowserMs - 20,
        responseReceivedAtMs: skewedBrowserMs,
      }),
    ).toBe(false);
    expect(
      observeServerClockSample(Date.UTC(1970, 0, 1), {
        requestStartedAtMs: skewedBrowserMs - 20,
        responseReceivedAtMs: skewedBrowserMs,
      }),
    ).toBe(false);
    expect(
      observeServerClockSample(serverMs, {
        requestStartedAtMs: skewedBrowserMs - (SERVER_CLOCK_MAX_SAMPLE_RTT_MS + 1),
        responseReceivedAtMs: skewedBrowserMs,
      }),
    ).toBe(false);
    expect(getServerClockOffsetMs()).toBe(0);
  });

  it('notifies useServerClockOffsetMs subscribers only when the offset changes', () => {
    const serverMs = Date.parse('2026-12-14T18:49:12.000Z');
    const skewedBrowserMs = serverMs + 3_600_000;
    vi.useFakeTimers({ now: skewedBrowserMs });

    const observed: number[] = [];
    const dispose = createRoot((dispose) => {
      const offset = useServerClockOffsetMs();
      createEffect(() => {
        observed.push(offset());
      });
      return dispose;
    });

    expect(observed).toEqual([0]);
    // No 30-second interval timer should be allocated for offset-only readers.
    expect(vi.getTimerCount()).toBe(0);

    observeServerDateHeader('Mon, 14 Dec 2026 18:49:12 GMT', {
      requestStartedAtMs: skewedBrowserMs - 20,
      responseReceivedAtMs: skewedBrowserMs,
    });
    expect(observed.length).toBe(2);
    expect(observed[1]).toBeLessThan(-3_599_000);

    resetServerClockOffset();
    expect(observed.length).toBe(3);
    expect(observed[2]).toBe(0);
    dispose();
  });
});
