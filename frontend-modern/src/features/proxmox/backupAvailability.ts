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
    segments.push({
      start: from,
      end: to,
      state: interval.revision === target.currentRevision ? interval.outcome : 'changed',
    });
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
    timing,
    incomplete,
    changed: segments.some((part) => part.state === 'changed'),
  };
}
