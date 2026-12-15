// Anchor portal workspace health staleness, agent/alert recency ages, and
// provider plan expiry checks to the control plane's live wall clock rather
// than raw browser time so a skewed workstation clock (e.g. +/-1h DST drift)
// does not mark healthy clients stale or mask genuinely stalled health checks.
// Hysteresis around ~2s absorbs 1-second HTTP Date quantization and network
// jitter so synced browsers remain at an exact 0ms offset with no extra renders.

export const PORTAL_SERVER_CLOCK_OFFSET_ENGAGE_MS = 2_500;
export const PORTAL_SERVER_CLOCK_OFFSET_RELEASE_MS = 1_500;
export const PORTAL_SERVER_CLOCK_OFFSET_STEP_MS = 2_000;
export const PORTAL_SERVER_CLOCK_MAX_SAMPLE_RTT_MS = 10_000;
const MIN_PLAUSIBLE_SERVER_TIME_MS = Date.UTC(2020, 0, 1);

export interface PortalServerClockSampleOptions {
  requestStartedAtMs?: number | null;
  responseReceivedAtMs?: number;
  precisionMs?: number;
}

export interface PortalServerDateHeaderOptions {
  requestStartedAtMs?: number | null;
  responseReceivedAtMs?: number;
  ageHeader?: string | null;
}

type ServerClockListener = () => void;

let serverClockOffsetMs = 0;
const listeners = new Set<ServerClockListener>();

function notifyListeners(): void {
  listeners.forEach(function(listener) {
    listener();
  });
}

export function getPortalServerClockOffsetMs(): number {
  return serverClockOffsetMs;
}

export function getPortalServerNow(): number {
  return Date.now() + serverClockOffsetMs;
}

export function getPortalServerDate(): Date {
  return new Date(getPortalServerNow());
}

export function subscribePortalServerClock(listener: ServerClockListener): () => void {
  listeners.add(listener);
  return function() {
    listeners.delete(listener);
  };
}

export function observePortalServerClockSample(
  serverTimeMs: number,
  options?: PortalServerClockSampleOptions,
): boolean {
  if (!Number.isFinite(serverTimeMs) || serverTimeMs < MIN_PLAUSIBLE_SERVER_TIME_MS) {
    return false;
  }

  var receivedAtMs = options && typeof options.responseReceivedAtMs === 'number'
    ? options.responseReceivedAtMs
    : Date.now();
  if (!Number.isFinite(receivedAtMs)) {
    return false;
  }

  var localReferenceMs = receivedAtMs;
  if (
    options &&
    typeof options.requestStartedAtMs === 'number' &&
    Number.isFinite(options.requestStartedAtMs)
  ) {
    var rttMs = receivedAtMs - options.requestStartedAtMs;
    if (rttMs < 0 || rttMs > PORTAL_SERVER_CLOCK_MAX_SAMPLE_RTT_MS) {
      return false;
    }
    localReferenceMs = options.requestStartedAtMs + Math.round(rttMs / 2);
  }

  var precisionMs =
    options &&
    typeof options.precisionMs === 'number' &&
    Number.isFinite(options.precisionMs) &&
    options.precisionMs > 0
      ? options.precisionMs
      : 0;
  var rawOffsetMs = Math.round(serverTimeMs + precisionMs / 2 - localReferenceMs);
  var deadbandMs =
    serverClockOffsetMs === 0
      ? PORTAL_SERVER_CLOCK_OFFSET_ENGAGE_MS
      : PORTAL_SERVER_CLOCK_OFFSET_RELEASE_MS;
  var nextOffsetMs = Math.abs(rawOffsetMs) < deadbandMs ? 0 : rawOffsetMs;

  if (nextOffsetMs === serverClockOffsetMs) {
    return false;
  }
  if (
    nextOffsetMs !== 0 &&
    serverClockOffsetMs !== 0 &&
    Math.abs(nextOffsetMs - serverClockOffsetMs) < PORTAL_SERVER_CLOCK_OFFSET_STEP_MS
  ) {
    return false;
  }

  serverClockOffsetMs = nextOffsetMs;
  notifyListeners();
  return true;
}

export function observePortalServerDateHeader(
  dateHeader: string | null | undefined,
  options?: PortalServerDateHeaderOptions,
): boolean {
  if (!dateHeader) {
    return false;
  }

  if (options && options.ageHeader) {
    var parsedAge = Number(options.ageHeader.trim());
    if (Number.isFinite(parsedAge) && parsedAge > 0) {
      return false;
    }
  }

  var parsedMs = Date.parse(dateHeader);
  if (!Number.isFinite(parsedMs)) {
    return false;
  }

  return observePortalServerClockSample(parsedMs, {
    requestStartedAtMs: options ? options.requestStartedAtMs : undefined,
    responseReceivedAtMs: options ? options.responseReceivedAtMs : undefined,
    precisionMs: 1_000,
  });
}

export function resetPortalServerClockOffset(): void {
  if (serverClockOffsetMs === 0) {
    return;
  }
  serverClockOffsetMs = 0;
  notifyListeners();
}
