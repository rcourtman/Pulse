import type { PatrolObjective, PatrolRoundResource, PatrolRounds } from '@/api/patrol';
import { aiIntelligenceStore, type UnifiedFinding } from '@/stores/aiIntelligence';
import { aiAvailabilityStore } from '@/stores/aiAvailability';
import { patrolIsOffered, summaryListsNeeds } from '@/stores/patrolAvailability';
import { patrolRoundsStore } from '@/stores/patrolRounds';
import { patrolWatchStore } from '@/stores/patrolWatches';
import { sessionCanExecuteAI } from '@/stores/sessionCapabilities';
import { patrolLooks } from '@/utils/patrolPagePresentation';
import { listPatrolNeeds, type PatrolNeed } from './patrolNeeds';
import { summarizePatrolWatches } from './patrolWatchPresentation';

export interface PatrolPresence {
  /** `round` is something Patrol checks by itself, without having been asked. */
  tone: 'ok' | 'attention' | 'idle' | 'round';
  label: string;
}

/** What Patrol is doing about one resource, in one line. */
export function describePatrolPresence(
  objectives: readonly PatrolObjective[],
  looked: PatrolRoundResource | undefined,
  finding?: string,
): PatrolPresence | null {
  const watches = summarizePatrolWatches(objectives);
  if (watches?.tone === 'attention') return watches;
  const issues = (looked?.issues ?? []).filter((issue) => !issue.accepted);
  if (issues.length > 0) {
    const more = issues.length - 1;
    return {
      tone: 'attention',
      label: `Patrol: ${issues[0].summary}${more > 0 ? ` And ${more} more.` : ''}`,
    };
  }
  if (finding) return { tone: 'attention', label: `Patrol: ${finding}` };
  if (watches) return watches;
  if (!looked || looked.state === 'unknown') return null;
  return {
    tone: 'round',
    // Says no more than Patrol knows: the resource can still have an open alert.
    label: 'Patrol checks this. Its last check found nothing wrong.',
  };
}

export const patrolPresenceFor = (resourceId: string): PatrolPresence | null =>
  describePatrolPresence(
    patrolWatchStore.forResource(resourceId),
    patrolRoundsStore.forResource(resourceId),
    aiIntelligenceStore.patrolFindings.find(
      (finding) => finding.status === 'active' && finding.resourceId === resourceId,
    )?.title,
  );

/**
 * The same for something drawn once that stands for several resources. What needs
 * somebody on any one of them is said before what is well on another, and nothing
 * is called well while Patrol could not check one of them.
 */
export const patrolPresenceForAny = (resourceIds: readonly string[]): PatrolPresence | null => {
  const found = resourceIds
    .map(patrolPresenceFor)
    .filter((presence): presence is PatrolPresence => presence !== null);
  const first = found.find((presence) => presence.tone === 'attention') ?? found[0] ?? null;
  const unchecked = resourceIds.some(
    (id) => patrolRoundsStore.forResource(id)?.state === 'unknown',
  );
  return first?.tone === 'round' && unchecked ? null : first;
};

/**
 * True where a resource's drawer has a Patrol tab: Patrol looks after it, or this
 * session may ask it to.
 */
export const showsPatrolFor = (resourceId: string): boolean =>
  (patrolIsOffered() && sessionCanExecuteAI()) ||
  patrolRoundsStore.forResource(resourceId) !== undefined ||
  patrolWatchStore.forResource(resourceId).length > 0;

/**
 * True where Patrol has a tab in the navigation: with AI on, or once somebody has
 * given it something to do. Until Summary lists what Patrol finds, making rounds
 * is enough.
 */
export const showsPatrolTab = (): boolean =>
  aiAvailabilityStore.enabled === true ||
  patrolRoundsStore.asked() ||
  (!summaryListsNeeds() && patrolRoundsStore.on());

/** Patrol's open findings. */
export const activePatrolFindings = (): UnifiedFinding[] =>
  aiIntelligenceStore.patrolFindings.filter((finding) => finding.status === 'active');

/** Patrol's last round, where Patrol itself lists what it found and has looked. */
export const listedPatrolRound = (): PatrolRounds | null => {
  const rounds = patrolRoundsStore.rounds();
  return rounds && !summaryListsNeeds() && patrolLooks(rounds) ? rounds : null;
};

/**
 * What needs somebody, as Patrol's page lists it. The number on its tab and the
 * page's first sentence count these rows, so all three always agree.
 */
export const patrolNeeds = (): PatrolNeed[] =>
  listPatrolNeeds(listedPatrolRound(), activePatrolFindings());

export const countPatrolNeedsYou = (): number => patrolNeeds().length;

/** Keeps what `patrolPresenceFor` reads fresh while the caller is on screen. */
export function usePatrolPresence(): void {
  patrolWatchStore.use();
  patrolRoundsStore.use();
}
