import { parseStaleReportedAgeMs } from '@/features/platformPage/staleSourceSummary';
import { formatRelativeTime } from '@/utils/format';
import { getServerNow } from '@/utils/relativeTimeClock';

// Go encodes an unset time.Time as year 1; ignore anything before 2000 so
// zero-time placeholders never fabricate a bogus silence duration.
const MIN_VALID_STORAGE_STALE_TIMESTAMP_MS = Date.UTC(2000, 0, 1);

const formatCompactSilenceAge = (observedAtMs: number, nowMs: number): string | null => {
  const relative = formatRelativeTime(observedAtMs, { compact: true, emptyText: '', now: nowMs });
  if (!relative || relative === 'just now' || relative === '—') return null;
  return relative.replace(/\s+ago$/i, '').trim() || null;
};

/**
 * Resolve a compact silence age ("25m", "3h") for a stale storage pool or
 * physical disk from its silent source's own lastSeen timestamp and any
 * backend-reported telemetry_stale age. Prefers the live-ticking timestamp once
 * it reaches or passes the backend age so rows and drawers stay in lockstep
 * with the top stale banner.
 */
export function resolveStorageStaleAge(
  observedAtMs: number | null | undefined,
  reportedAge: string | null | undefined,
  nowMs = getServerNow(),
): string | null {
  if (
    typeof observedAtMs === 'number' &&
    Number.isFinite(observedAtMs) &&
    observedAtMs >= MIN_VALID_STORAGE_STALE_TIMESTAMP_MS
  ) {
    const liveAge = formatCompactSilenceAge(observedAtMs, nowMs);
    const reportedMs = parseStaleReportedAgeMs(reportedAge);
    const elapsedMs = nowMs - observedAtMs;
    if (liveAge !== null && (reportedMs === null || elapsedMs >= reportedMs)) {
      return liveAge;
    }
  }
  return reportedAge?.trim() || null;
}

/**
 * Format the trailing " Last successful refresh ..." clause for storage pool
 * and physical disk stale details, ticking live from observedAtMs or falling
 * back to a backend-reported age when no valid provider timestamp exists.
 */
export function formatStorageStaleRefreshSentence(
  observedAtMs: number | null | undefined,
  reportedAge: string | null | undefined,
  nowMs = getServerNow(),
): string {
  if (
    typeof observedAtMs === 'number' &&
    Number.isFinite(observedAtMs) &&
    observedAtMs >= MIN_VALID_STORAGE_STALE_TIMESTAMP_MS
  ) {
    const reportedMs = parseStaleReportedAgeMs(reportedAge);
    const elapsedMs = nowMs - observedAtMs;
    if (reportedMs === null || elapsedMs >= reportedMs) {
      const observed = formatRelativeTime(observedAtMs, { now: nowMs });
      if (observed && observed !== '—') {
        return ` Last successful refresh ${observed}.`;
      }
    }
  }
  const fallbackAge = reportedAge?.trim();
  return fallbackAge ? ` Last successful refresh ${fallbackAge} ago.` : '';
}

export function formatStorageStaleLabel(baseLabel: string, age: string | null): string {
  return age ? `${baseLabel} · ${age}` : baseLabel;
}
