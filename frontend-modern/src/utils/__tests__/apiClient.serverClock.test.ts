import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest';
import { apiFetch } from '@/utils/apiClient';
import {
  getServerClockOffsetMs,
  getServerNow,
  resetServerClockOffset,
} from '@/utils/relativeTimeClock';

const mockFetch = vi.fn();

describe('apiClient server clock synchronization', () => {
  const serverNowMs = Date.parse('2026-12-14T18:49:12.000Z');
  const skewedBrowserMs = serverNowMs + 3_600_000;

  beforeEach(() => {
    vi.useFakeTimers({ now: skewedBrowserMs });
    resetServerClockOffset();
    mockFetch.mockReset();
    global.fetch = mockFetch as unknown as typeof fetch;
  });

  afterEach(() => {
    resetServerClockOffset();
    vi.useRealTimers();
  });

  it('syncs the shared relative-time clock from same-origin Date headers', async () => {
    mockFetch.mockResolvedValueOnce(
      new Response('{}', {
        status: 200,
        headers: { Date: 'Mon, 14 Dec 2026 18:49:12 GMT' },
      }),
    );

    await apiFetch('/api/state/summary');

    expect(getServerClockOffsetMs()).toBeLessThan(-3_590_000);
    expect(Math.abs(getServerNow() - serverNowMs)).toBeLessThanOrEqual(600);
  });

  it('ignores cached responses with positive Age and cross-origin URLs', async () => {
    mockFetch
      .mockResolvedValueOnce(
        new Response('{}', {
          status: 200,
          headers: {
            Date: 'Mon, 14 Dec 2026 18:49:12 GMT',
            Age: '120',
          },
        }),
      )
      .mockResolvedValueOnce(
        new Response('{}', {
          status: 200,
          headers: { Date: 'Mon, 14 Dec 2026 18:49:12 GMT' },
        }),
      );

    await apiFetch('/api/state/summary');
    expect(getServerClockOffsetMs()).toBe(0);

    await apiFetch('https://other-origin.example.invalid/api/health');
    expect(getServerClockOffsetMs()).toBe(0);
  });

  it('anchors Retry-After HTTP-date delays to synced server time under browser clock skew', async () => {
    mockFetch
      .mockResolvedValueOnce(
        new Response('rate limited', {
          status: 429,
          headers: {
            Date: 'Mon, 14 Dec 2026 18:49:12 GMT',
            'Retry-After': 'Mon, 14 Dec 2026 18:49:17 GMT',
          },
        }),
      )
      .mockResolvedValueOnce(
        new Response('{}', {
          status: 200,
          headers: { Date: 'Mon, 14 Dec 2026 18:49:17 GMT' },
        }),
      );

    const pending = apiFetch('/api/updates/check');
    await vi.advanceTimersByTimeAsync(4_000);
    expect(mockFetch).toHaveBeenCalledTimes(1);

    await vi.advanceTimersByTimeAsync(1_000);
    const response = await pending;
    expect(response.status).toBe(200);
    expect(mockFetch).toHaveBeenCalledTimes(2);
  });
});
