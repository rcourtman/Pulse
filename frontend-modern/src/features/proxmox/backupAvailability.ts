import type { AvailabilityHistoryResponse, AvailabilityInterval } from '@/api/availabilityHistory';
import { parseBackupTimestampMs } from '@/utils/backupTimestamp';
import type { CoverageTask } from './proxmoxBackupRecoveryModel';

export interface BackupWindow {
  start: number;
  end: number;
}

export function backupWindow(task: CoverageTask, newestBackupMs?: number): BackupWindow | string {
  const { startedMs: start, recordedEndMs: end } = task;
  if (start === undefined || end === undefined || end <= start) {
    return 'This guest needs a recorded start and finish.';
  }
  if (newestBackupMs !== undefined && newestBackupMs > end) {
    return 'A newer backup exists. Check task history in Proxmox.';
  }
  if (end - start > 86400000) return 'Detailed comparisons cover backups up to 24 hours long.';
  return { start, end };
}

interface Segment extends BackupWindow {
  state: AvailabilityInterval['outcome'] | 'unknown' | 'changed';
}

export interface Comparison {
  bounds: BackupWindow;
  segments: Segment[];
  readings: number;
  carried: boolean;
  timing: 'during' | 'before' | 'after' | 'both' | 'clear' | 'incomplete';
  incomplete: boolean;
  changed: boolean;
}

export function compareAvailability(
  task: BackupWindow,
  targetId: string,
  response: AvailabilityHistoryResponse,
): Comparison {
  const target = response.targets.find((item) => item.targetId === targetId);
  const start = parseBackupTimestampMs(response.start);
  const end = parseBackupTimestampMs(response.end);
  if (
    !target ||
    target.error ||
    !target.currentRevision ||
    start === undefined ||
    end === undefined ||
    start > task.start ||
    end < task.end
  ) {
    throw new Error('Incomplete availability response');
  }
  const segments: Segment[] = [];
  let readings = 0;
  let carried = false;
  let cursor = start;
  for (const interval of target.intervals ?? []) {
    const from = parseBackupTimestampMs(interval.start);
    const to = parseBackupTimestampMs(interval.end);
    if (
      from === undefined ||
      to === undefined ||
      from < cursor ||
      to <= from ||
      to > end ||
      !['reachable', 'unreachable', 'indeterminate'].includes(interval.outcome)
    ) {
      throw new Error('Invalid availability interval');
    }
    if (from > cursor) segments.push({ start: cursor, end: from, state: 'unknown' });
    const state = interval.revision === target.currentRevision ? interval.outcome : 'changed';
    const left = Math.max(from, task.start);
    const right = Math.min(to, task.end);
    const count = interval.windowReadings ?? 0;
    if (!Number.isSafeInteger(count) || count < 0) throw new Error('Invalid reading count');
    if (state !== 'changed' && left < right && count === 0) {
      // An observation before a short backup can stay valid until after it.
      // Keep the context visible without colouring the unsampled backup.
      if (from < left) segments.push({ start: from, end: left, state });
      segments.push({ start: left, end: right, state: 'unknown' });
      if (right < to) segments.push({ start: right, end: to, state });
      carried ||= interval.windowReadings === 0;
    } else {
      if (state !== 'changed' && left < right) readings += count;
      segments.push({ start: from, end: to, state });
    }
    cursor = to;
  }
  if (cursor < end) segments.push({ start: cursor, end, state: 'unknown' });

  const during = segments.filter((part) => part.start < task.end && part.end > task.start);
  const failure = (part: Segment) => part.state === 'unreachable';
  const overlap = during.find(failure);
  const incomplete = during.some((part) => !failure(part) && part.state !== 'reachable');
  const before = segments.some((part) => failure(part) && part.end <= task.start);
  const after = segments.some((part) => failure(part) && part.start >= task.end);
  let timing: Comparison['timing'] = 'clear';
  if (overlap) timing = 'during';
  else if (incomplete) timing = 'incomplete';
  else if (before && after) timing = 'both';
  else if (before) timing = 'before';
  else if (after) timing = 'after';
  return {
    bounds: { start, end },
    segments,
    readings,
    carried,
    timing,
    incomplete,
    changed: segments.some((part) => part.state === 'changed'),
  };
}
