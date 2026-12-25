import type { PatrolRounds } from '@/api/patrol';

export const PATROL_PAGE_TITLE = 'Patrol';

/** True once Patrol has looked at something, and does so again every few minutes. */
export const patrolLooks = (rounds: PatrolRounds): boolean =>
  Boolean(rounds.enabled && rounds.completed_at && rounds.total > 0);

/**
 * The one sentence at the top of the Patrol page. Without a count it says only
 * what Patrol checked.
 */
export function describePatrolRound(rounds: PatrolRounds, needsYou?: number): string {
  if (!rounds.enabled) return "Patrol's checks are turned off.";
  if (!rounds.completed_at) return 'Patrol is making its first round.';
  if (rounds.total === 0) return 'Patrol has nothing to look after yet.';
  const things = `${rounds.total} ${rounds.total === 1 ? 'thing' : 'things'}`;
  if (needsYou === undefined) return `Patrol checked ${things}.`;
  if (needsYou === 0) return `Patrol checked ${things}. Nothing needs you.`;
  return `Patrol checked ${things}. ${needsYou} ${needsYou === 1 ? 'thing needs' : 'things need'} you.`;
}
