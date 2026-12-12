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
    return 'Pulse needs a recorded start and finish for this guest. A job estimate cannot establish overlap.';
  }
  if (newestBackupMs !== undefined && newestBackupMs > end) {
    return 'Pulse lists a newer backup than this task. Check the guest’s task history in Proxmox before comparing availability.';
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
  headline: string;
  firstFailure?: Segment;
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
  const firstFailure = overlap ?? segments.find(failure);
  const before = segments.some((part) => failure(part) && part.end <= task.start);
  const after = segments.some((part) => failure(part) && part.start >= task.end);
  let headline = 'The check reported no failures during the backup.';
  if (overlap) headline = 'The check failed during the backup.';
  else if (incomplete) headline = 'There is not enough evidence to rule out an outage.';
  else if (before && after)
    headline = 'The check failed before and after the backup. It passed throughout the backup.';
  else if (before) headline = 'The check failed before the backup and passed throughout it.';
  else if (after) headline = 'The check passed throughout the backup and failed afterwards.';
  return {
    bounds: { start, end },
    segments,
    headline,
    firstFailure,
    incomplete,
    changed: segments.some((part) => part.state === 'changed'),
  };
}
