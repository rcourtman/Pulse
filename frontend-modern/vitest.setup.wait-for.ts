import { createRequire } from 'node:module';
import { setImmediate as nodeSetImmediate, setTimeout as nodeSetTimeout } from 'node:timers';
import { vi } from 'vitest';

const INSTALLED_MARKER = Symbol.for('pulse.vitest.fastTestingLibraryWaitFor');

export interface WaitForOptionsLike {
  container?: unknown;
  timeout?: number;
  interval?: number;
  onTimeout?: (error: Error) => Error;
  mutationObserverOptions?: MutationObserverInit;
  showOriginalStackTrace?: boolean;
}

export type WaitForFn = <T>(
  callback: () => Promise<T> | T,
  options?: WaitForOptionsLike,
) => Promise<T>;

export interface FastWaitForRuntime {
  isFakeTimers: () => boolean;
  runWithoutExpensiveDiagnostics: <T>(fn: () => T) => T;
  asyncWrapper: <T>(cb: () => Promise<T> | T) => Promise<T> | T;
}

interface MarkedWaitFor extends WaitForFn {
  [INSTALLED_MARKER]?: boolean;
}

interface WaitForModuleLike {
  waitFor?: MarkedWaitFor;
}

interface ConfigModuleLike {
  getConfig: () => {
    asyncWrapper: <T>(cb: () => Promise<T> | T) => Promise<T> | T;
  };
  runWithExpensiveErrorDiagnosticsDisabled: <T>(fn: () => T) => T;
}

function isThenable(value: unknown): value is PromiseLike<unknown> {
  return (
    value !== null &&
    (typeof value === 'object' || typeof value === 'function') &&
    typeof (value as { then?: unknown }).then === 'function'
  );
}

export function areFakeTimersEnabled(): boolean {
  if (vi.isFakeTimers()) {
    return true;
  }
  const timerFn = globalThis.setTimeout as unknown as
    { clock?: unknown; _isMockFunction?: unknown } | undefined;
  return Boolean(timerFn && ('clock' in timerFn || timerFn._isMockFunction));
}

async function drainMicrotasks(): Promise<void> {
  // Four microtask hops stay strictly inside the current microtask checkpoint
  // (before any pending setTimeout(0)/setImmediate/JSDOM task fires), matching
  // native MutationObserver timing for microtask-settled state and focus updates.
  await Promise.resolve();
  await Promise.resolve();
  await Promise.resolve();
  await Promise.resolve();
}

function nextImmediate(): Promise<void> {
  return new Promise<void>((resolve) => {
    nodeSetImmediate(resolve);
  });
}

function nextMacrotask(): Promise<void> {
  return new Promise<void>((resolve) => {
    nodeSetTimeout(resolve, 0);
  });
}

/**
 * Wrap `@testing-library/dom`'s `waitFor` so real-timer assertions that settle
 * on microtasks or a `setTimeout(0)` tick without mutating `document.body`
 * (such as Solid hook/signal and mocked-transport tests) resolve in <1ms
 * instead of idling for `@testing-library/dom`'s hardcoded 50ms `setInterval`.
 *
 * Fake timers, explicit `interval` options, short timeouts (`<= 10ms`), async
 * callbacks, and anything still unmet after one immediate + one macrotask tick
 * delegate unchanged to native `waitFor` (preserving `MutationObserver`,
 * `getElementError`, stack traces, and low-CPU 50ms polling on long waits).
 */
export function createFastWaitFor(
  nativeWaitFor: WaitForFn,
  runtime: FastWaitForRuntime,
): MarkedWaitFor {
  const fastWaitFor: MarkedWaitFor = function fastWaitFor<T>(
    callback: () => Promise<T> | T,
    waitForOptions?: WaitForOptionsLike,
  ): Promise<T> {
    if (
      typeof callback !== 'function' ||
      callback.constructor?.name === 'AsyncFunction' ||
      waitForOptions?.interval !== undefined ||
      (waitForOptions?.timeout !== undefined && waitForOptions.timeout <= 10) ||
      runtime.isFakeTimers()
    ) {
      return nativeWaitFor(callback, waitForOptions);
    }

    const trySync = ():
      | { ok: true; value: T; thenable: false }
      | { ok: true; value: Promise<T>; thenable: true }
      | { ok: false } => {
      try {
        const value = runtime.runWithoutExpensiveDiagnostics(() => callback());
        if (isThenable(value)) {
          return { ok: true, value: value as Promise<T>, thenable: true };
        }
        return { ok: true, value: value as T, thenable: false };
      } catch {
        return { ok: false };
      }
    };

    const startTime = Date.now();
    const remainingOptions = (): WaitForOptionsLike | undefined => {
      if (waitForOptions?.timeout === undefined) {
        return waitForOptions;
      }
      const elapsed = Date.now() - startTime;
      const remaining = Math.max(1, waitForOptions.timeout - elapsed);
      return { ...waitForOptions, timeout: remaining };
    };

    const delegatePending = (
      pending: Promise<T>,
      options: WaitForOptionsLike | undefined,
    ): Promise<T> => {
      let reused = false;
      return nativeWaitFor(() => {
        if (!reused) {
          reused = true;
          return pending;
        }
        return callback();
      }, options);
    };

    const first = trySync();
    if (first.ok) {
      if (first.thenable) {
        return delegatePending(first.value, waitForOptions);
      }
      return Promise.resolve(runtime.asyncWrapper(() => first.value));
    }

    return Promise.resolve(
      runtime.asyncWrapper(async () => {
        await drainMicrotasks();
        if (runtime.isFakeTimers()) {
          return nativeWaitFor(callback, remainingOptions());
        }
        const afterMicrotasks = trySync();
        if (afterMicrotasks.ok) {
          if (afterMicrotasks.thenable) {
            return delegatePending(afterMicrotasks.value, remainingOptions());
          }
          return afterMicrotasks.value;
        }

        await nextImmediate();
        if (runtime.isFakeTimers()) {
          return nativeWaitFor(callback, remainingOptions());
        }
        const afterImmediate = trySync();
        if (afterImmediate.ok) {
          if (afterImmediate.thenable) {
            return delegatePending(afterImmediate.value, remainingOptions());
          }
          return afterImmediate.value;
        }

        await nextMacrotask();
        if (runtime.isFakeTimers()) {
          return nativeWaitFor(callback, remainingOptions());
        }
        const afterMacrotask = trySync();
        if (afterMacrotask.ok) {
          if (afterMacrotask.thenable) {
            return delegatePending(afterMacrotask.value, remainingOptions());
          }
          return afterMacrotask.value;
        }

        return nativeWaitFor(callback, remainingOptions());
      }),
    );
  };

  fastWaitFor[INSTALLED_MARKER] = true;
  return fastWaitFor;
}

export function installFastTestingLibraryWaitFor(
  isFakeTimers: () => boolean = areFakeTimersEnabled,
): () => void {
  const req = createRequire(import.meta.url);
  let waitForMod: WaitForModuleLike;
  let configMod: ConfigModuleLike;
  let domMod: Record<string, unknown>;
  try {
    waitForMod = req('@testing-library/dom/dist/wait-for') as WaitForModuleLike;
    configMod = req('@testing-library/dom/dist/config') as ConfigModuleLike;
    domMod = req('@testing-library/dom') as Record<string, unknown>;
  } catch {
    return () => {};
  }

  const original = waitForMod.waitFor;
  if (typeof original !== 'function' || original[INSTALLED_MARKER]) {
    return () => {};
  }

  const wrapped = createFastWaitFor(original, {
    isFakeTimers,
    runWithoutExpensiveDiagnostics: (fn) => configMod.runWithExpensiveErrorDiagnosticsDisabled(fn),
    asyncWrapper: (cb) => configMod.getConfig().asyncWrapper(cb),
  });

  waitForMod.waitFor = wrapped;

  const originalDomDesc = Object.getOwnPropertyDescriptor(domMod, 'waitFor');
  let patchedDomMod = false;
  if (domMod.waitFor !== wrapped) {
    if (originalDomDesc?.configurable) {
      Object.defineProperty(domMod, 'waitFor', {
        value: wrapped,
        writable: true,
        enumerable: originalDomDesc.enumerable ?? true,
        configurable: true,
      });
      patchedDomMod = true;
    } else if (originalDomDesc?.writable) {
      domMod.waitFor = wrapped;
      patchedDomMod = true;
    }
  }

  return () => {
    if (waitForMod.waitFor === wrapped) {
      waitForMod.waitFor = original;
    }
    if (patchedDomMod && originalDomDesc) {
      Object.defineProperty(domMod, 'waitFor', originalDomDesc);
    }
  };
}
