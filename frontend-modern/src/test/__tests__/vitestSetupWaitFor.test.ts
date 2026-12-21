import { waitFor } from '@solidjs/testing-library';
import { afterEach, describe, expect, it, vi } from 'vitest';
import { needsFastWaitForForSource } from '../../../vitest.setup.helpers';
import {
  areFakeTimersEnabled,
  createFastWaitFor,
  type WaitForFn,
  type WaitForOptionsLike,
} from '../../../vitest.setup.wait-for';

describe('vitest fast waitFor settlement and window.scrollTo setup', () => {
  afterEach(() => {
    vi.useRealTimers();
    vi.restoreAllMocks();
  });

  it('detects waitFor, findBy, and waitForElementToBeRemoved while skipping synchronous render and pure tests', () => {
    expect(needsFastWaitForForSource('src/components/Foo.test.tsx', 'expect(1).toBe(1)')).toBe(
      false,
    );
    expect(
      needsFastWaitForForSource(
        'src/hooks/useFoo.test.ts',
        "import { renderHook } from '@solidjs/testing-library';",
      ),
    ).toBe(false);
    expect(
      needsFastWaitForForSource('src/utils/bar.test.ts', 'await waitFor(() => expect(ok))'),
    ).toBe(true);
    expect(
      needsFastWaitForForSource('src/utils/bar.test.ts', 'await screen.findByText("Ready")'),
    ).toBe(true);
    expect(
      needsFastWaitForForSource('src/utils/bar.test.ts', 'await screen.findAllByRole("row")'),
    ).toBe(true);
    expect(
      needsFastWaitForForSource(
        'src/components/Foo.test.tsx',
        'await waitForElementToBeRemoved(() => el)',
      ),
    ).toBe(true);
    expect(
      needsFastWaitForForSource('src/utils/pure.test.ts', 'expect(formatBytes(1024)).toBe("1 KB")'),
    ).toBe(false);
  });

  it('resolves synchronous, microtask, and setTimeout(0) assertions without delegating to native waitFor or global setTimeout', async () => {
    const nativeWaitFor = vi.fn(() => Promise.reject(new Error('should not delegate')));
    const fastWaitFor = createFastWaitFor(nativeWaitFor as unknown as WaitForFn, {
      isFakeTimers: () => false,
      runWithoutExpensiveDiagnostics: (fn) => fn(),
      asyncWrapper: (cb) => cb(),
    });

    const syncResult = await fastWaitFor(() => 'sync-ok');
    expect(syncResult).toBe('sync-ok');

    const globalSetTimeoutSpy = vi.spyOn(globalThis, 'setTimeout');

    let microtaskReady = false;
    void Promise.resolve().then(() => {
      microtaskReady = true;
    });
    const microResult = await fastWaitFor(() => {
      if (!microtaskReady) throw new Error('pending microtask');
      return 'micro-ok';
    });
    expect(microResult).toBe('micro-ok');

    let macrotaskReady = false;
    globalSetTimeoutSpy.mockClear();
    queueMicrotask(() => {
      // Simulate work scheduled via a zero-delay timer after microtasks.
      setTimeout(() => {
        macrotaskReady = true;
      }, 0);
    });
    const macroResult = await fastWaitFor(() => {
      if (!macrotaskReady) throw new Error('pending macrotask');
      return 'macro-ok';
    });
    expect(macroResult).toBe('macro-ok');

    // Only the test's own setTimeout inside queueMicrotask ran; fastWaitFor uses node:timers.
    expect(globalSetTimeoutSpy).toHaveBeenCalledTimes(1);
    expect(nativeWaitFor).not.toHaveBeenCalled();
  });

  it('observes microtask state before a pending setTimeout(0) overwrites it', async () => {
    const nativeWaitFor = vi.fn(() => Promise.reject(new Error('should not delegate')));
    const fastWaitFor = createFastWaitFor(nativeWaitFor as unknown as WaitForFn, {
      isFakeTimers: () => false,
      runWithoutExpensiveDiagnostics: (fn) => fn(),
      asyncWrapper: (cb) => cb(),
    });

    let state = 'initial';
    // A pending macrotask will overwrite the microtask-settled state once timers run.
    const macroHandle = setTimeout(() => {
      state = 'overwritten-by-macrotask';
    }, 0);
    void Promise.resolve().then(() => {
      state = 'settled-on-microtask';
    });

    try {
      const observed = await fastWaitFor(() => {
        expect(state).toBe('settled-on-microtask');
        return state;
      });
      expect(observed).toBe('settled-on-microtask');
      expect(nativeWaitFor).not.toHaveBeenCalled();
    } finally {
      clearTimeout(macroHandle);
    }
  });

  it('delegates unmet assertions, explicit intervals, fake timers, short timeouts, and async callbacks to native waitFor', async () => {
    const nativeWaitFor = vi.fn(async (cb: () => unknown, _options?: WaitForOptionsLike) => {
      try {
        return await cb();
      } catch {
        return 'delegated';
      }
    });
    let fakeTimers = false;
    const fastWaitFor = createFastWaitFor(nativeWaitFor as unknown as WaitForFn, {
      isFakeTimers: () => fakeTimers,
      runWithoutExpensiveDiagnostics: (fn) => fn(),
      asyncWrapper: (cb) => cb(),
    });

    await expect(
      fastWaitFor(
        () => {
          throw new Error('still unmet');
        },
        { timeout: 250 },
      ),
    ).resolves.toBe('delegated');
    expect(nativeWaitFor).toHaveBeenCalledTimes(1);
    expect(nativeWaitFor.mock.calls[0][1]?.timeout).toBeLessThanOrEqual(250);
    expect(nativeWaitFor.mock.calls[0][1]?.timeout).toBeGreaterThan(0);

    nativeWaitFor.mockClear();
    await fastWaitFor(() => 'custom-interval', { interval: 15 });
    expect(nativeWaitFor).toHaveBeenCalledTimes(1);

    nativeWaitFor.mockClear();
    await fastWaitFor(() => 'short-timeout', { timeout: 10 });
    expect(nativeWaitFor).toHaveBeenCalledTimes(1);

    nativeWaitFor.mockClear();
    await fastWaitFor(async () => 'async-cb');
    expect(nativeWaitFor).toHaveBeenCalledTimes(1);

    nativeWaitFor.mockClear();
    await fastWaitFor(() => Promise.resolve('thenable-cb'));
    expect(nativeWaitFor).toHaveBeenCalledTimes(1);

    nativeWaitFor.mockClear();
    fakeTimers = true;
    await fastWaitFor(() => 'fake-timer');
    expect(nativeWaitFor).toHaveBeenCalledTimes(1);
  });

  it('retries promise-returning callbacks through native waitFor after initial rejections', async () => {
    const nativeWaitFor = vi.fn(async (cb: () => unknown) => {
      let lastError: unknown;
      for (let attempt = 0; attempt < 5; attempt += 1) {
        try {
          return await cb();
        } catch (error) {
          lastError = error;
        }
      }
      throw lastError;
    });
    const fastWaitFor = createFastWaitFor(nativeWaitFor as unknown as WaitForFn, {
      isFakeTimers: () => false,
      runWithoutExpensiveDiagnostics: (fn) => fn(),
      asyncWrapper: (cb) => cb(),
    });

    let immediateCalls = 0;
    const immediateResult = await fastWaitFor(() => {
      immediateCalls += 1;
      return Promise.resolve('resolved-once');
    });
    expect(immediateResult).toBe('resolved-once');
    expect(immediateCalls).toBe(1);
    expect(nativeWaitFor).toHaveBeenCalledTimes(1);

    nativeWaitFor.mockClear();
    let directCalls = 0;
    const directResult = await fastWaitFor(() => {
      directCalls += 1;
      if (directCalls < 3) {
        return Promise.reject(new Error(`reject-${directCalls}`));
      }
      return Promise.resolve('resolved-after-retries');
    });
    expect(directResult).toBe('resolved-after-retries');
    expect(directCalls).toBe(3);
    expect(nativeWaitFor).toHaveBeenCalledTimes(1);

    nativeWaitFor.mockClear();
    let delayedCalls = 0;
    const delayedResult = await fastWaitFor(() => {
      delayedCalls += 1;
      if (delayedCalls === 1) {
        throw new Error('sync-not-ready');
      }
      if (delayedCalls < 4) {
        return Promise.reject(new Error(`micro-reject-${delayedCalls}`));
      }
      return Promise.resolve('delayed-resolved');
    });
    expect(delayedResult).toBe('delayed-resolved');
    expect(delayedCalls).toBe(4);
    expect(nativeWaitFor).toHaveBeenCalledTimes(1);

    let liveCalls = 0;
    const liveResult = await waitFor(
      () => {
        liveCalls += 1;
        if (liveCalls < 3) {
          return Promise.reject(new Error(`live-reject-${liveCalls}`));
        }
        return Promise.resolve('live-resolved');
      },
      { timeout: 500 },
    );
    expect(liveResult).toBe('live-resolved');
    expect(liveCalls).toBe(3);
  });

  it('speeds up live @solidjs/testing-library waitFor on microtask assertions without breaking timeouts or fake timers', async () => {
    const start = performance.now();
    for (let i = 0; i < 10; i += 1) {
      let ready = false;
      void Promise.resolve().then(() => {
        ready = true;
      });
      await waitFor(() => {
        expect(ready).toBe(true);
      });
    }
    const elapsedMs = performance.now() - start;
    // Ten sequential microtask waits would take >=500ms with the native 50ms interval.
    expect(elapsedMs).toBeLessThan(250);

    await expect(
      waitFor(
        () => {
          throw new Error('never satisfied');
        },
        { timeout: 25 },
      ),
    ).rejects.toThrow('never satisfied');

    expect(areFakeTimersEnabled()).toBe(false);
    vi.useFakeTimers();
    expect(areFakeTimersEnabled()).toBe(true);
    let timerFired = false;
    setTimeout(() => {
      timerFired = true;
    }, 100);
    await vi.advanceTimersByTimeAsync(100);
    await waitFor(() => {
      expect(timerFired).toBe(true);
    });
    vi.useRealTimers();
    expect(areFakeTimersEnabled()).toBe(false);
  });

  it('provides a spyable no-op window.scrollTo without JSDOM not-implemented console.error noise', () => {
    const errorSpy = vi.spyOn(console, 'error').mockImplementation(() => {});
    const scrollSpy = vi.spyOn(window, 'scrollTo');

    window.scrollTo(0, 0);

    expect(scrollSpy).toHaveBeenCalledWith(0, 0);
    expect(errorSpy).not.toHaveBeenCalled();
  });
});
