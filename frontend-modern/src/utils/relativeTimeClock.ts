import { createSignal, getOwner, onCleanup } from 'solid-js';

// One clock for every relative time on screen ("2h ago"), so ages keep moving
// while rows stay mounted. Tables keep their rows across data refreshes, and a
// timestamp that does not change would otherwise freeze its age at whatever it
// read when the row first rendered. It ticks while anything reads it and stops
// when nothing does.
export const RELATIVE_TIME_TICK_MS = 30_000;

// Anchor relative ages and freshness windows to the Pulse server's wall clock
// rather than raw browser time so a skewed workstation clock (e.g. +1h DST
// drift) does not turn live checks falsely stale or mask genuinely stale ones.
// Hysteresis around ~2s absorbs 1-second HTTP Date / Unix-second quantization
// and LAN jitter so synced browsers remain at an exact 0ms offset with no
// extra reactive invalidations.
export const SERVER_CLOCK_OFFSET_ENGAGE_MS = 2_500;
export const SERVER_CLOCK_OFFSET_RELEASE_MS = 1_500;
export const SERVER_CLOCK_OFFSET_STEP_MS = 2_000;
export const SERVER_CLOCK_MAX_SAMPLE_RTT_MS = 10_000;
const MIN_PLAUSIBLE_SERVER_TIME_MS = Date.UTC(2020, 0, 1);

export interface ServerClockSampleOptions {
  requestStartedAtMs?: number | null;
  responseReceivedAtMs?: number;
  precisionMs?: number;
}

export interface ServerDateHeaderOptions {
  requestStartedAtMs?: number | null;
  responseReceivedAtMs?: number;
  ageHeader?: string | null;
}

let serverClockOffsetMs = 0;
const [serverClockOffsetSignal, setServerClockOffsetSignal] = createSignal(0);

// The tick only tells readers to re-read; every read returns the server-anchored
// wall clock. A cell that mounts between ticks would otherwise measure from up
// to one tick ago, so a timestamp from the last few seconds could read as in
// the future and two cells formatted from the same time could disagree.
const [tick, setTick] = createSignal(0);
let readers = 0;
let timer: ReturnType<typeof setInterval> | undefined;

export function getServerClockOffsetMs(): number {
  return serverClockOffsetMs;
}

// Reactive offset accessor for views that schedule their own expiry timers
// (such as the Infrastructure Map) and need to re-evaluate immediately when
// live HTTP Date or WebSocket pong samples reveal browser clock skew without
// subscribing to the periodic 30-second relative-time tick.
export function useServerClockOffsetMs(): () => number {
  return serverClockOffsetSignal;
}

export function getServerNow(): number {
  return Date.now() + serverClockOffsetMs;
}

export function observeServerClockSample(
  serverTimeMs: number,
  options?: ServerClockSampleOptions,
): boolean {
  if (!Number.isFinite(serverTimeMs) || serverTimeMs < MIN_PLAUSIBLE_SERVER_TIME_MS) {
    return false;
  }

  const receivedAtMs = options?.responseReceivedAtMs ?? Date.now();
  if (!Number.isFinite(receivedAtMs)) {
    return false;
  }

  let localReferenceMs = receivedAtMs;
  if (options?.requestStartedAtMs != null && Number.isFinite(options.requestStartedAtMs)) {
    const rttMs = receivedAtMs - options.requestStartedAtMs;
    if (rttMs < 0 || rttMs > SERVER_CLOCK_MAX_SAMPLE_RTT_MS) {
      return false;
    }
    localReferenceMs = options.requestStartedAtMs + Math.round(rttMs / 2);
  }

  const precisionMs =
    typeof options?.precisionMs === 'number' &&
    Number.isFinite(options.precisionMs) &&
    options.precisionMs > 0
      ? options.precisionMs
      : 0;
  const rawOffsetMs = Math.round(serverTimeMs + precisionMs / 2 - localReferenceMs);
  const deadbandMs =
    serverClockOffsetMs === 0 ? SERVER_CLOCK_OFFSET_ENGAGE_MS : SERVER_CLOCK_OFFSET_RELEASE_MS;
  const nextOffsetMs = Math.abs(rawOffsetMs) < deadbandMs ? 0 : rawOffsetMs;

  if (nextOffsetMs === serverClockOffsetMs) {
    return false;
  }
  if (
    nextOffsetMs !== 0 &&
    serverClockOffsetMs !== 0 &&
    Math.abs(nextOffsetMs - serverClockOffsetMs) < SERVER_CLOCK_OFFSET_STEP_MS
  ) {
    return false;
  }

  serverClockOffsetMs = nextOffsetMs;
  setServerClockOffsetSignal(nextOffsetMs);
  if (readers > 0) {
    setTick((count) => count + 1);
  }
  return true;
}

export function observeServerDateHeader(
  dateHeader: string | null | undefined,
  options?: ServerDateHeaderOptions,
): boolean {
  if (!dateHeader) {
    return false;
  }

  if (options?.ageHeader) {
    const parsedAge = Number(options.ageHeader.trim());
    if (Number.isFinite(parsedAge) && parsedAge > 0) {
      return false;
    }
  }

  const parsedMs = Date.parse(dateHeader);
  if (!Number.isFinite(parsedMs)) {
    return false;
  }

  return observeServerClockSample(parsedMs, {
    requestStartedAtMs: options?.requestStartedAtMs,
    responseReceivedAtMs: options?.responseReceivedAtMs,
    precisionMs: 1_000,
  });
}

export function resetServerClockOffset(): void {
  if (serverClockOffsetMs === 0) {
    return;
  }
  serverClockOffsetMs = 0;
  setServerClockOffsetSignal(0);
  if (readers > 0) {
    setTick((count) => count + 1);
  }
}

const now = (): number => {
  tick();
  return getServerNow();
};

// Inside a component or reactive root, the returned accessor tracks the shared
// tick. Outside one there is nothing to stop a timer, so it reads the time
// directly.
export function useRelativeTimeNow(): () => number {
  if (!getOwner()) return () => getServerNow();
  readers += 1;
  if (timer === undefined) {
    timer = setInterval(() => setTick((count) => count + 1), RELATIVE_TIME_TICK_MS);
  }
  onCleanup(() => {
    readers -= 1;
    if (readers === 0 && timer !== undefined) {
      clearInterval(timer);
      timer = undefined;
    }
  });
  return now;
}
