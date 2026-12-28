import { createEffect, createMemo, createRoot, createSignal, onCleanup } from 'solid-js';
import { getPatrolUpdateSubjects, type PatrolUpdateSubject } from '@/api/patrol';
import { patrolUpdateHold, type PatrolUpdateHold } from '@/features/patrol/patrolUpdateHold';
import { patrolRoundsStore } from './patrolRounds';
import { refreshWhileVisible } from './refreshWhileVisible';

const REFRESH_MS = 60_000;
/** An update takes a minute or so, and people watch it. */
const REFRESH_INSTALLING_MS = 5_000;
/** While something waits its turn, or Patrol looks at how an update went. */
const REFRESH_BUSY_MS = 15_000;

interface View {
  subjects: readonly PatrolUpdateSubject[];
  stopped: boolean;
}
const NOTHING: View = { subjects: [], stopped: false };

const [view, setView] = createSignal<View>(NOTHING);
const holds = createRoot(() =>
  createMemo(() => {
    const { subjects, stopped } = view();
    const next = new Map<string, PatrolUpdateHold>();
    for (const subject of subjects) {
      const hold = patrolUpdateHold(subject, stopped);
      if (hold) next.set(subject.resource_id, hold);
    }
    return next;
  }),
);
let latestRequest = 0;
let users = 0;
let stop: (() => void) | undefined;

function clear() {
  latestRequest += 1;
  setView(NOTHING);
}

function refreshDelay(): number {
  const planned = view().subjects.filter(({ plan }) => plan);
  if (planned.some(({ plan, status }) => status.installing || plan?.progress?.request_id)) {
    return REFRESH_INSTALLING_MS;
  }
  return planned.some(({ plan, status }) => plan?.watch || (status.due && status.waiting > 0))
    ? REFRESH_BUSY_MS
    : REFRESH_MS;
}

// Without permission to read it, or on an older server, nothing is shown.
async function refresh(): Promise<void> {
  const request = ++latestRequest;
  try {
    const { subjects, stopped } = await getPatrolUpdateSubjects();
    if (request === latestRequest) setView({ subjects, stopped });
  } catch {
    if (request === latestRequest) setView(NOTHING);
  }
}

// Most installations have no schedule, and then there is nothing to ask for.
const start = () =>
  createRoot((dispose) => {
    const scheduled = createMemo(() => (patrolRoundsStore.rounds()?.update_schedules ?? 0) > 0);
    createEffect(() => {
      if (!scheduled()) return clear();
      onCleanup(refreshWhileVisible(refresh, refreshDelay));
    });
    return dispose;
  });

/** What Patrol decided about updates. Every page that offers an update shares one request. */
export const patrolUpdatesStore = {
  forResource: (resourceId: string): PatrolUpdateHold | undefined => holds().get(resourceId),
  /** Everything that has updates, with its schedule where somebody made one. */
  subjects: () => view().subjects,
  /** Somebody stopped every change. */
  stopped: () => view().stopped,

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
