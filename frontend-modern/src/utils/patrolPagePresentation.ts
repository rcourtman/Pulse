import type { PatrolRounds } from '@/api/patrol';

export const PATROL_PAGE_TITLE = 'Patrol';

/** The one sentence at the top of the Patrol page. */
export function describePatrolRound(rounds: PatrolRounds, needsYou: number): string {
  if (!rounds.enabled) return "Patrol's checks are turned off.";
  if (!rounds.completed_at) return 'Patrol is making its first round.';
  if (rounds.total === 0) return 'Patrol has nothing to look after yet.';
  const things = `${rounds.total} ${rounds.total === 1 ? 'thing' : 'things'}`;
  if (needsYou === 0) return `Patrol checked ${things}. Nothing needs you.`;
  return `Patrol checked ${things}. ${needsYou} ${needsYou === 1 ? 'needs' : 'need'} you.`;
}
