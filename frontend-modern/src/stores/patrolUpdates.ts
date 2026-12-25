import { createEffect, createMemo, createRoot, createSignal, onCleanup } from 'solid-js';
import { getPatrolUpdateSubjects } from '@/api/patrol';
import { patrolUpdateHold, type PatrolUpdateHold } from '@/features/patrol/patrolUpdateHold';
import { patrolRoundsStore } from './patrolRounds';

const REFRESH_MS = 60_000;

const [holds, setHolds] = createSignal<ReadonlyMap<string, PatrolUpdateHold>>(new Map());
let latestRequest = 0;
let users = 0;
let stop: (() => void) | undefined;

function clear() {
  latestRequest += 1;
  setHolds(new Map());
}

// Without permission to read it, or on an older server, nothing is shown.
async function refresh(): Promise<void> {
  const request = ++latestRequest;
  try {
    const view = await getPatrolUpdateSubjects();
    if (request !== latestRequest) return;
    const next = new Map<string, PatrolUpdateHold>();
    for (const subject of view.subjects) {
      const hold = patrolUpdateHold(subject, view.stopped);
      if (hold) next.set(subject.resource_id, hold);
    }
    setHolds(next);
  } catch {
    if (request === latestRequest) setHolds(new Map());
  }
}

// Most installations have no schedule, and then there is nothing to ask for.
const start = () =>
  createRoot((dispose) => {
    const scheduled = createMemo(() => (patrolRoundsStore.rounds()?.update_schedules ?? 0) > 0);
    createEffect(() => {
      if (!scheduled()) return clear();
      const refreshIfVisible = () => {
        if (document.visibilityState === 'visible') void refresh();
      };
      void refresh();
      const timer = window.setInterval(refreshIfVisible, REFRESH_MS);
      document.addEventListener('visibilitychange', refreshIfVisible);
      onCleanup(() => {
        window.clearInterval(timer);
        document.removeEventListener('visibilitychange', refreshIfVisible);
      });
    });
    return dispose;
  });

/** What Patrol decided about updates. Every page that offers an update shares one request. */
export const patrolUpdatesStore = {
  forResource: (resourceId: string): PatrolUpdateHold | undefined => holds().get(resourceId),

  /** Keeps the store fresh until the calling component is removed. */
  use(): void {
    users += 1;
    if (users === 1) stop = start();
    onCleanup(() => {
      users -= 1;
      if (users > 0) return;
      stop?.();
      clear();
    });
  },
};
