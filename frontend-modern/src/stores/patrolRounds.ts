import { createMemo, createRoot, createSignal, onCleanup } from 'solid-js';
import { createStore, reconcile } from 'solid-js/store';
import {
  changePatrolRounds,
  getPatrolRounds,
  type PatrolRoundResource,
  type PatrolRounds,
} from '@/api/patrol';
import { patrolIsOffered } from './patrolAvailability';

const REFRESH_MS = 60_000;

const [state, setState] = createStore<{ rounds: PatrolRounds | null }>({ rounds: null });
/** Rises when a round finishes while someone is looking. */
const [finished, setFinished] = createSignal(0);

/** The check that exists only where a person set an update schedule. */
const SCHEDULED_UPDATES = 'automatic_updates';

/**
 * The last round, where Patrol may be shown. It also shows where somebody has an
 * update schedule: Patrol never changes a system with nowhere to see it or stop it.
 */
const shownRounds = (): PatrolRounds | null => {
  const rounds = state.rounds;
  if (!rounds) return null;
  const scheduled = rounds.checks?.some((check) => check.id === SCHEDULED_UPDATES) === true;
  return scheduled || patrolIsOffered() ? rounds : null;
};

const byResource = createRoot(() =>
  createMemo(
    () =>
      new Map((shownRounds()?.resources ?? []).map((item) => [item.resource_id, item] as const)),
  ),
);

let latestRequest = 0;
let users = 0;
let timer: number | undefined;

async function apply(load: () => Promise<PatrolRounds>): Promise<void> {
  const request = ++latestRequest;
  const next = await load();
  if (request !== latestRequest || !Array.isArray(next?.resources)) return;
  const previous = state.rounds?.completed_at;
  setState('rounds', reconcile(next, { key: 'resource_id' }));
  if (shownRounds() && previous && next.completed_at && previous !== next.completed_at) {
    setFinished((count) => count + 1);
  }
}

// Without permission to read it, or on an older server, nothing is shown.
const refresh = () => apply(getPatrolRounds).catch(() => undefined);

const refreshIfVisible = () => {
  if (document.visibilityState === 'visible') void refresh();
};

/**
 * What Patrol found on its last round of everything Pulse monitors. Everything
 * on screen that shows it shares one request.
 */
export const patrolRoundsStore = {
  rounds: shownRounds,
  /** True once Patrol is known to make rounds here, and may be shown. */
  on: (): boolean => shownRounds()?.enabled === true,
  finished,
  forResource: (resourceId: string): PatrolRoundResource | undefined =>
    byResource().get(resourceId),
  refresh,
  change: (change: Parameters<typeof changePatrolRounds>[0]) =>
    apply(() => changePatrolRounds(change)),
  /** Forgets another organization's round. */
  clear() {
    latestRequest += 1;
    setState('rounds', null);
  },

  /** Keeps the store fresh until the calling component is removed. */
  use(): void {
    users += 1;
    if (users === 1) {
      void refresh();
      timer = window.setInterval(refreshIfVisible, REFRESH_MS);
      document.addEventListener('visibilitychange', refreshIfVisible);
    }
    onCleanup(() => {
      users -= 1;
      if (users > 0) return;
      window.clearInterval(timer);
      document.removeEventListener('visibilitychange', refreshIfVisible);
    });
  },
};
