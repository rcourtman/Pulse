import { createMemo, createRoot, onCleanup } from 'solid-js';
import { createStore, reconcile } from 'solid-js/store';
import {
  changePatrolRounds,
  getPatrolRounds,
  type PatrolRoundResource,
  type PatrolRounds,
} from '@/api/patrol';
import { apiErrorStatus } from '@/api/responseUtils';
import { patrolIsOffered } from './patrolAvailability';

const REFRESH_MS = 60_000;

const [state, setState] = createStore<{ rounds: PatrolRounds | null; unavailable: boolean }>({
  rounds: null,
  unavailable: false,
});

/**
 * The last round, where Patrol may be shown. It also shows where somebody has an
 * update schedule, which runs with the rounds off too: Patrol never changes a
 * system with nowhere to see it or stop it.
 */
const shownRounds = (): PatrolRounds | null => {
  const rounds = state.rounds;
  if (!rounds) return null;
  return hasSchedules(rounds) || patrolIsOffered() ? rounds : null;
};

const hasSchedules = (rounds: PatrolRounds | null) => (rounds?.update_schedules ?? 0) > 0;

const byResource = createRoot(() =>
  createMemo(
    () =>
      new Map((shownRounds()?.resources ?? []).map((item) => [item.resource_id, item] as const)),
  ),
);

let latestRequest = 0;
let users = 0;
let timer: number | undefined;

function apply(request: number, next: PatrolRounds): void {
  if (request !== latestRequest || !Array.isArray(next?.resources)) return;
  setState('rounds', reconcile(next, { key: 'resource_id' }));
  setState('unavailable', false);
}

async function refresh(): Promise<void> {
  const request = ++latestRequest;
  try {
    apply(request, await getPatrolRounds());
  } catch (error) {
    if (request !== latestRequest) return;
    // Without permission to read it, or on an older server, nothing is shown.
    if ([401, 402, 403, 404, 405].includes(apiErrorStatus(error) ?? 0)) {
      setState({ rounds: null, unavailable: false });
      return;
    }
    setState('unavailable', true);
  }
}

const refreshIfVisible = () => {
  if (document.visibilityState === 'visible') void refresh();
};

/**
 * What Patrol found on its last round of everything Pulse monitors. Everything
 * on screen that shows it shares one request.
 */
export const patrolRoundsStore = {
  rounds: shownRounds,
  unavailable: () => state.unavailable && (patrolIsOffered() || hasSchedules(state.rounds)),
  /** True once Patrol is known to make rounds here, and may be shown. */
  on: (): boolean => shownRounds()?.enabled === true,
  /** True where somebody gave Patrol an instruction or an update schedule. */
  asked: (): boolean => hasSchedules(shownRounds()) || (shownRounds()?.instructions ?? 0) > 0,
  forResource: (resourceId: string): PatrolRoundResource | undefined =>
    byResource().get(resourceId),
  refresh,
  async change(change: Parameters<typeof changePatrolRounds>[0]) {
    const request = ++latestRequest;
    apply(request, await changePatrolRounds(change));
  },
  /** Forgets another organization's round. */
  clear() {
    latestRequest += 1;
    setState({ rounds: null, unavailable: false });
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
