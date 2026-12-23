import { createMemo, createRoot, createSignal, onCleanup } from 'solid-js';
import { createStore, reconcile } from 'solid-js/store';
import { getPatrolObjectives, type PatrolObjective } from '@/api/patrol';
import { sessionCanExecuteAI } from './sessionCapabilities';

const REFRESH_MS = 30_000;

const [state, setState] = createStore<{ objectives: PatrolObjective[] }>({ objectives: [] });
const [loaded, setLoaded] = createSignal(false);
const [failed, setFailed] = createSignal(false);

// One index for every row of a table, instead of one search per row.
const byResource = createRoot(() =>
  createMemo(() => {
    const index = new Map<string, PatrolObjective[]>();
    for (const objective of state.objectives) {
      for (const id of objective.scope.resource_ids) {
        index.set(id, [...(index.get(id) ?? []), objective]);
      }
    }
    return index;
  }),
);

let latestRequest = 0;
let users = 0;
let timer: number | undefined;

async function refresh(): Promise<void> {
  if (!sessionCanExecuteAI()) return;
  const request = ++latestRequest;
  try {
    const next = await getPatrolObjectives();
    if (request !== latestRequest) return;
    // Update in place, so a refresh never replaces a row someone is using.
    setState('objectives', reconcile(next, { key: 'id' }));
    setFailed(false);
    setLoaded(true);
  } catch {
    if (request === latestRequest) setFailed(true);
  }
}

const refreshIfVisible = () => {
  if (document.visibilityState === 'visible') void refresh();
};

/**
 * What Patrol has been asked to look after, by resource. Everything on screen
 * that shows it shares one request, which repeats only while something does.
 */
export const patrolWatchStore = {
  loaded,
  failed,
  all: (): PatrolObjective[] => state.objectives,
  forResource: (resourceId: string): PatrolObjective[] => byResource().get(resourceId) ?? [],
  refresh,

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
