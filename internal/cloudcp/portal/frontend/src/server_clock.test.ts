import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest';

import {
  getPortalServerClockOffsetMs,
  getPortalServerDate,
  getPortalServerNow,
  observePortalServerClockSample,
  observePortalServerDateHeader,
  resetPortalServerClockOffset,
  subscribePortalServerClock,
} from './server_clock';

describe('portal server clock', function() {
  beforeEach(function() {
    vi.useFakeTimers();
    resetPortalServerClockOffset();
  });

  afterEach(function() {
    resetPortalServerClockOffset();
    vi.useRealTimers();
  });

  it('keeps synced browsers at 0ms offset inside the deadband and engages on real skew', function() {
    var serverMs = Date.parse('2026-12-15T18:49:00Z');
    vi.setSystemTime(serverMs + 1_800);

    expect(
      observePortalServerDateHeader(new Date(serverMs).toUTCString(), {
        requestStartedAtMs: Date.now() - 40,
        responseReceivedAtMs: Date.now(),
      }),
    ).toBe(false);
    expect(getPortalServerClockOffsetMs()).toBe(0);

    // Shift browser +1h ahead of control plane.
    vi.setSystemTime(serverMs + 3_600_000);
    expect(
      observePortalServerDateHeader(new Date(serverMs).toUTCString(), {
        requestStartedAtMs: Date.now() - 100,
        responseReceivedAtMs: Date.now(),
      }),
    ).toBe(true);
    // HTTP Date precision (+500ms) minus 50ms half-RTT shifts raw offset within 1s of -3_600_000ms.
    expect(Math.abs(getPortalServerClockOffsetMs() + 3_600_000)).toBeLessThanOrEqual(600);
    expect(Math.abs(getPortalServerNow() - serverMs)).toBeLessThanOrEqual(600);
    expect(Math.abs(getPortalServerDate().getTime() - serverMs)).toBeLessThanOrEqual(600);

    // Small <2s jitter step does not churn the offset.
    expect(
      observePortalServerClockSample(serverMs, {
        requestStartedAtMs: serverMs + 3_600_500,
        responseReceivedAtMs: serverMs + 3_600_540,
        precisionMs: 1_000,
      }),
    ).toBe(false);

    // Return browser within the 1.5s release deadband.
    vi.setSystemTime(serverMs + 800);
    expect(
      observePortalServerDateHeader(new Date(serverMs).toUTCString(), {
        requestStartedAtMs: Date.now() - 20,
        responseReceivedAtMs: Date.now(),
      }),
    ).toBe(true);
    expect(getPortalServerClockOffsetMs()).toBe(0);
  });

  it('ignores cached responses, slow RTT samples, and invalid or pre-2020 timestamps', function() {
    var serverMs = Date.parse('2026-12-15T18:49:00Z');
    vi.setSystemTime(serverMs + 3_600_000);

    // Cached HTTP response with positive Age header must not shift the clock.
    expect(
      observePortalServerDateHeader(new Date(serverMs).toUTCString(), {
        requestStartedAtMs: Date.now() - 20,
        responseReceivedAtMs: Date.now(),
        ageHeader: '45',
      }),
    ).toBe(false);
    expect(getPortalServerClockOffsetMs()).toBe(0);

    // Response RTT exceeding 10 seconds is rejected.
    expect(
      observePortalServerDateHeader(new Date(serverMs).toUTCString(), {
        requestStartedAtMs: Date.now() - 12_000,
        responseReceivedAtMs: Date.now(),
      }),
    ).toBe(false);
    expect(getPortalServerClockOffsetMs()).toBe(0);

    // Negative RTT or malformed/pre-2020 dates are rejected.
    expect(
      observePortalServerClockSample(serverMs, {
        requestStartedAtMs: Date.now() + 50,
        responseReceivedAtMs: Date.now(),
      }),
    ).toBe(false);
    expect(observePortalServerDateHeader('not-a-date')).toBe(false);
    expect(observePortalServerDateHeader('Mon, 01 Jan 2001 00:00:00 GMT')).toBe(false);
    expect(getPortalServerClockOffsetMs()).toBe(0);

    // Explicit Age: 0 is uncached and accepted.
    expect(
      observePortalServerDateHeader(new Date(serverMs).toUTCString(), {
        requestStartedAtMs: Date.now() - 20,
        responseReceivedAtMs: Date.now(),
        ageHeader: '0',
      }),
    ).toBe(true);
    expect(getPortalServerClockOffsetMs()).toBeLessThan(-3_599_000);
  });

  it('notifies subscribers only when the clock offset changes and supports unsubscribe', function() {
    var serverMs = Date.parse('2026-12-15T18:49:00Z');
    vi.setSystemTime(serverMs - 3_600_000);
    var calls = 0;
    var unsubscribe = subscribePortalServerClock(function() {
      calls += 1;
    });

    expect(observePortalServerDateHeader(new Date(serverMs).toUTCString())).toBe(true);
    expect(calls).toBe(1);

    // Same offset does not fire listeners again.
    expect(observePortalServerDateHeader(new Date(serverMs).toUTCString())).toBe(false);
    expect(calls).toBe(1);

    unsubscribe();
    resetPortalServerClockOffset();
    expect(calls).toBe(1);
  });
});
