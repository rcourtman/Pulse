import type { AISettings } from '@/types/ai';

/** Patrol's AI checks are off: nothing runs, not even by hand. */
export const PATROL_SCHEDULE_OFF = -1;
/** Patrol is on and runs only when somebody starts a check. */
export const PATROL_SCHEDULE_MANUAL_ONLY = 0;

/** The saved "How often" choice: a schedule in minutes, manual only, or off. */
export function savedPatrolSchedule(
  settings: Pick<AISettings, 'patrol_enabled' | 'patrol_interval_minutes'> | null | undefined,
): number {
  if (settings?.patrol_enabled === false) return PATROL_SCHEDULE_OFF;
  return settings?.patrol_interval_minutes ?? 360;
}

export function formatPatrolSchedule(minutes: number): string {
  if (minutes < 0) return 'Off';
  if (minutes === PATROL_SCHEDULE_MANUAL_ONLY) return 'Manual only';
  if (minutes === 1440) return 'Daily';
  if (minutes % 60 !== 0) return `Every ${minutes} minutes`;
  return minutes === 60 ? 'Every hour' : `Every ${minutes / 60} hours`;
}
