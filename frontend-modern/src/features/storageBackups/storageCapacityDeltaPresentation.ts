import type { MetricPoint } from '@/api/charts';
import { formatBytes } from '@/utils/format';

export interface StorageCapacityDeltaPresentation {
  deltaBytes: number | null;
  label: string;
  title: string;
  toneClass: string;
}

// A shorter history is not shown: its change would be read as the change over
// the whole range. The slack covers hourly history points and short gaps.
const MIN_RANGE_COVERAGE = 0.9;

/**
 * Change between the first and the last reading of the range that ends at the
 * newest reading, or null when the history does not cover that range.
 */
export function computeStorageCapacityDelta(points: MetricPoint[], rangeMs: number): number | null {
  const readings = points
    .filter((point) => Number.isFinite(point.timestamp) && Number.isFinite(point.value))
    .sort((left, right) => left.timestamp - right.timestamp);
  const last = readings[readings.length - 1];
  // The history of a storage that stopped reporting can reach back for days.
  const first = last && readings.find((point) => point.timestamp >= last.timestamp - rangeMs);
  if (!last || !first || last.timestamp - first.timestamp < rangeMs * MIN_RANGE_COVERAGE) {
    return null;
  }
  const delta = last.value - first.value;
  return Math.abs(delta) < 1 ? 0 : delta;
}

export function formatStorageCapacityDelta(deltaBytes: number | null): string {
  if (deltaBytes === null) {
    return '—';
  }
  if (deltaBytes === 0) {
    return '0 B';
  }
  const sign = deltaBytes > 0 ? '+' : '-';
  return `${sign}${formatBytes(Math.abs(deltaBytes))}`;
}

export function getStorageCapacityDeltaToneClass(deltaBytes: number | null): string {
  if (deltaBytes === null || deltaBytes === 0) {
    return 'text-muted';
  }
  if (deltaBytes > 0) {
    return 'text-amber-700 dark:text-amber-300';
  }
  return 'text-sky-700 dark:text-sky-300';
}

export function buildStorageCapacityDeltaPresentation(
  points: MetricPoint[],
  rangeLabel: string,
  rangeMs: number,
): StorageCapacityDeltaPresentation {
  const deltaBytes = computeStorageCapacityDelta(points, rangeMs);
  const label = formatStorageCapacityDelta(deltaBytes);
  if (deltaBytes === null) {
    return {
      deltaBytes,
      label,
      title: `Not enough history to show the change over ${rangeLabel}.`,
      toneClass: getStorageCapacityDeltaToneClass(deltaBytes),
    };
  }
  if (deltaBytes === 0) {
    return {
      deltaBytes,
      label,
      title: `No used-capacity change over ${rangeLabel}.`,
      toneClass: getStorageCapacityDeltaToneClass(deltaBytes),
    };
  }
  const direction = deltaBytes > 0 ? 'Used capacity grew' : 'Used capacity shrank';
  return {
    deltaBytes,
    label,
    title: `${direction} by ${formatBytes(Math.abs(deltaBytes))} over ${rangeLabel}.`,
    toneClass: getStorageCapacityDeltaToneClass(deltaBytes),
  };
}
