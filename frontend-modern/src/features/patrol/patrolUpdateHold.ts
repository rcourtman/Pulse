import type { PatrolUpdateSubject, PatrolUpdateView } from '@/api/patrol';
import { PATROL_NEEDS_PRO } from './PatrolUpdateFields';

export const PATROL_CHECKS_UPDATE = 'Patrol is checking that everything still works.';
export const PATROL_STOPPED_UPDATES = 'Patrol stopped installing updates here.';
const PATROL_WAITS_FOR_ANOTHER =
  'Something else gets the same updates first. Patrol waits until it knows how that went.';

/** Whether an update is held back only until Patrol has seen it work somewhere else. */
export const patrolWaitsForAnother = (view: Pick<PatrolUpdateView, 'plan' | 'status'>) =>
  Boolean(view.status.due && view.status.waiting > 0 && view.plan?.progress?.waited);

/** An open window means there are tries left, even when Patrol may not install. */
export function patrolUpdateNextStep(view: PatrolUpdateView, allStopped = false) {
  const { plan, status } = view;
  if (allStopped || !status.due || !status.waiting) return '';
  if (status.changed || status.blocked || status.needs_pro) return '';
  if (patrolWaitsForAnother(view)) return PATROL_WAITS_FOR_ANOTHER;
  if (plan?.last_run?.state === 'skipped') return 'Patrol tries again in a few minutes.';
  return `Patrol installs ${status.waiting === 1 ? 'it' : 'them'} in a few minutes.`;
}

/** What Patrol decided about something's updates, for the pages that also offer them. */
export interface PatrolUpdateHold {
  label: string;
  detail: string;
  /** Patrol has a reason not to install now, so nobody should install without reading it. */
  held: boolean;
  installing?: boolean;
  /** The reason already included in the detail, if any. */
  reason?: string;
}

export function patrolUpdateHold(
  { plan, status }: Pick<PatrolUpdateSubject, 'plan' | 'status'>,
  allStopped: boolean,
): PatrolUpdateHold | undefined {
  if (!plan) return undefined;
  const say = (label: string, held: boolean, detail: string, reason?: string) => ({
    label,
    held,
    installing: status.installing,
    reason,
    detail: reason ? `${detail} ${reason}` : detail,
  });
  if (status.installing)
    return say('Patrol is updating', true, 'Patrol is installing updates now.');
  if (plan.stopped)
    return say('Patrol stopped', true, PATROL_STOPPED_UPDATES, plan.last_run?.summary);
  if (plan.watch) return say('Patrol is checking', true, PATROL_CHECKS_UPDATE);
  if (status.changed || status.gap)
    return say(
      'Patrol can’t update',
      false,
      'Patrol installs nothing here.',
      status.gap || status.blocked,
    );
  if (allStopped)
    return say('Patrol stopped', true, 'Somebody stopped all changes, so Patrol installs nothing.');
  if (status.needs_pro) return say('Patrol can’t update', false, PATROL_NEEDS_PRO);
  if (patrolWaitsForAnother({ plan, status }))
    return say('Patrol is waiting', true, PATROL_WAITS_FOR_ANOTHER);
  const reason =
    plan.held?.summary ?? (plan.last_run?.state === 'skipped' ? plan.last_run.summary : undefined);
  if (reason && status.waiting > 0)
    return say('Held back by Patrol', true, 'Patrol is holding this back.', reason);
  return say('Patrol updates this', false, 'Patrol keeps this updated on a schedule.');
}
