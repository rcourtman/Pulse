import { apiFetchJSON } from '@/utils/apiClient';
import { arrayOrEmpty } from '@/api/responseUtils';

const AVAILABILITY_HISTORY_PATH = '/api/availability-history';
const MAX_TARGETS_PER_REQUEST = 200;

export type AvailabilityHistoryRange = '24h' | '7d' | '30d' | '365d';

interface AvailabilityLatencySummary {
  average: number;
  min: number;
  max: number;
}

interface AvailabilityHistorySummary {
  reachableSeconds: number;
  unreachableSeconds: number;
  indeterminateSeconds: number;
  unknownSeconds: number;
  coveragePercent: number;
  availabilityPercent?: number;
  reachableLatencyMillis?: AvailabilityLatencySummary;
}

export interface AvailabilityHistoryBucket {
  start: string;
  end: string;
  reachableSeconds: number;
  unreachableSeconds: number;
  indeterminateSeconds: number;
  unknownSeconds: number;
  latencyMillis?: AvailabilityLatencySummary;
}

interface AvailabilityRevisionBoundary {
  revision: number;
  at: string;
}

interface AvailabilityHistoryTargetError {
  code: 'not_found' | 'forbidden' | string;
  message: string;
}

export interface AvailabilityInterval {
  /** Readings in the requested window, excluding surrounding context. */
  windowReadings?: number;
  start: string;
  end: string;
  outcome: 'reachable' | 'unreachable' | 'indeterminate';
  revision: number;
}

export interface AvailabilityHistoryTarget {
  currentRevision?: number;
  intervals?: AvailabilityInterval[];
  targetId: string;
  summary?: AvailabilityHistorySummary;
  buckets?: AvailabilityHistoryBucket[];
  revisionBoundaries?: AvailabilityRevisionBoundary[];
  error?: AvailabilityHistoryTargetError;
}

/** Edits made to the check in this window. Revision 1 is the check being created, not a change. */
export const getAvailabilityConfigChanges = (
  history: AvailabilityHistoryTarget | null | undefined,
): AvailabilityRevisionBoundary[] =>
  arrayOrEmpty<AvailabilityRevisionBoundary>(history?.revisionBoundaries).filter(
    (boundary) => boundary.revision > 1,
  );

export interface AvailabilityHistoryResponse {
  start: string;
  end: string;
  targets: AvailabilityHistoryTarget[];
}

const uniqueTargetIds = (targetIds: readonly string[]): string[] => [
  ...new Set(targetIds.map((targetId) => targetId.trim()).filter(Boolean)),
];

export class AvailabilityHistoryAPI {
  static window(targetId: string, start: number, end: number, signal: AbortSignal) {
    return apiFetchJSON<AvailabilityHistoryResponse>(AVAILABILITY_HISTORY_PATH, {
      method: 'POST',
      signal,
      body: JSON.stringify({
        targetIds: [targetId],
        window: { start: new Date(start).toISOString(), end: new Date(end).toISOString() },
      }),
    });
  }

  static async batch(
    targetIds: readonly string[],
    range = '24h',
  ): Promise<AvailabilityHistoryResponse> {
    const ids = uniqueTargetIds(targetIds);
    if (ids.length === 0) {
      const now = new Date().toISOString();
      return { start: now, end: now, targets: [] };
    }

    const chunks: string[][] = [];
    for (let index = 0; index < ids.length; index += MAX_TARGETS_PER_REQUEST) {
      chunks.push(ids.slice(index, index + MAX_TARGETS_PER_REQUEST));
    }
    const responses = await Promise.all(
      chunks.map((targetIdsChunk) =>
        apiFetchJSON<AvailabilityHistoryResponse>(AVAILABILITY_HISTORY_PATH, {
          method: 'POST',
          body: JSON.stringify({ targetIds: targetIdsChunk, range }),
        }),
      ),
    );

    return {
      start: responses[0]?.start ?? new Date().toISOString(),
      end: responses[0]?.end ?? new Date().toISOString(),
      targets: responses.flatMap((response) => response.targets),
    };
  }
}
