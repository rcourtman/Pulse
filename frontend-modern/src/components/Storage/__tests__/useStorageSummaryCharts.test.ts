import { renderHook } from '@solidjs/testing-library';
import { createSignal } from 'solid-js';
import { afterEach, describe, expect, it, vi } from 'vitest';

import { useStorageSummaryCharts } from '@/components/Storage/useStorageSummaryCharts';

const summaryCacheMocks = vi.hoisted(() => ({
  fetchStorageSummaryAndCache: vi.fn(async () => ({ pools: {}, disks: {} })),
  readStorageSummaryCache: vi.fn(() => null),
}));

vi.mock('@/utils/storageSummaryCache', () => summaryCacheMocks);
vi.mock('@/stores/events', () => ({
  eventBus: {
    on: () => vi.fn(),
  },
}));

afterEach(() => {
  vi.unstubAllGlobals();
  vi.clearAllMocks();
});

describe('useStorageSummaryCharts', () => {
  it('stops polling while hidden and ignores a late response for the previous node', async () => {
    vi.useFakeTimers();
    const [enabled, setEnabled] = createSignal(true);
    const [nodeId, setNodeId] = createSignal('east');
    let finishEast!: () => void;
    const fetch = summaryCacheMocks.fetchStorageSummaryAndCache;
    fetch.mockImplementationOnce(
      () =>
        new Promise((resolve) => {
          finishEast = () => resolve({ pools: { east: {} }, disks: {} });
        }),
    );
    const { result, cleanup } = renderHook(() =>
      useStorageSummaryCharts({ timeRange: () => '24h', nodeId, enabled }),
    );
    try {
      expect(fetch).toHaveBeenCalledWith('24h', expect.objectContaining({ nodeId: 'east' }));
      setEnabled(false);
      setNodeId('all');
      await vi.advanceTimersByTimeAsync(31_000);
      expect(fetch).toHaveBeenCalledTimes(1);
      setNodeId('west');
      setEnabled(true);
      await vi.advanceTimersByTimeAsync(0);
      expect(fetch).toHaveBeenLastCalledWith('24h', expect.objectContaining({ nodeId: 'west' }));
      finishEast();
      await vi.advanceTimersByTimeAsync(0);
      expect(result.data()?.pools).toEqual({});
      await vi.advanceTimersByTimeAsync(30_000);
      expect(fetch).toHaveBeenCalledTimes(3);
    } finally {
      cleanup();
      vi.useRealTimers();
    }
  });

  it('defers cache parsing and the first summary request until browser idle', async () => {
    let runWhenIdle: IdleRequestCallback | undefined;
    vi.stubGlobal(
      'requestIdleCallback',
      vi.fn((callback: IdleRequestCallback) => {
        runWhenIdle = callback;
        return 1;
      }),
    );
    vi.stubGlobal('cancelIdleCallback', vi.fn());
    Object.defineProperty(window, 'cancelIdleCallback', {
      configurable: true,
      value: vi.fn(),
    });

    const { cleanup } = renderHook(() =>
      useStorageSummaryCharts({
        timeRange: () => '24h',
        deferInitialLoad: true,
      }),
    );

    expect(summaryCacheMocks.readStorageSummaryCache).not.toHaveBeenCalled();
    expect(summaryCacheMocks.fetchStorageSummaryAndCache).not.toHaveBeenCalled();

    runWhenIdle?.({ didTimeout: false, timeRemaining: () => 50 } as IdleDeadline);
    await Promise.resolve();

    expect(summaryCacheMocks.readStorageSummaryCache).toHaveBeenCalledWith('24h', undefined);
    expect(summaryCacheMocks.fetchStorageSummaryAndCache).toHaveBeenCalledTimes(1);
    cleanup();
    Reflect.deleteProperty(window, 'cancelIdleCallback');
  });
});
