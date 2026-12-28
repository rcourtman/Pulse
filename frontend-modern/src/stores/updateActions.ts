import { createRoot, createEffect, createSignal, onCleanup } from 'solid-js';
import { ResourceActionsAPI } from '@/api/resourceActions';
import { sessionCanApproveActions } from '@/stores/sessionSettingsCapabilities';
import type { ActionAuditRecord } from '@/types/actionAudit';
import { refreshWhileVisible } from './refreshWhileVisible';

const REFRESH_MS = 60_000;
const REFRESH_RUNNING_MS = 5_000;

/** Patrol tells about the updates on its schedules itself, and knows more about them. */
const PATROL_SCHEDULE_SURFACE = 'patrol_schedule';
const UPDATES = new Set(['update', 'install_os_updates']);

const isUpdate = (action: ActionAuditRecord) =>
  UPDATES.has(action.request.capabilityName) && action.origin?.surface !== PATROL_SCHEDULE_SURFACE;

const [running, setRunning] = createSignal<readonly ActionAuditRecord[]>([]);
const [settled, setSettled] = createSignal<readonly ActionAuditRecord[]>([]);
let latestRequest = 0;
let settledAt = 0;
let users = 0;
let stop: (() => void) | undefined;

function clear() {
  latestRequest += 1;
  settledAt = 0;
  setRunning([]);
  setSettled([]);
}

// Without permission to read actions, nothing is shown.
async function refresh(): Promise<void> {
  if (users === 0) return;
  const request = ++latestRequest;
  try {
    const open = await ResourceActionsAPI.listActions('pending');
    if (request !== latestRequest) return;
    const next = open.actions.filter((action) => action.state === 'executing' && isUpdate(action));
    const ids = new Set(next.map((action) => action.id));
    // The history is long, so it is read again only when something has ended.
    const ended = running().some((action) => !ids.has(action.id));
    if (ended || Date.now() - settledAt >= REFRESH_MS) {
      const history = await ResourceActionsAPI.listActions('settled');
      if (request !== latestRequest) return;
      settledAt = Date.now();
      setSettled(history.actions.filter(isUpdate));
    }
    setRunning(next);
  } catch {
    if (request === latestRequest) clear();
  }
}

const start = () =>
  createRoot((dispose) => {
    createEffect(() => {
      if (!sessionCanApproveActions()) return clear();
      onCleanup(
        refreshWhileVisible(refresh, () => (running().length ? REFRESH_RUNNING_MS : REFRESH_MS)),
      );
    });
    return dispose;
  });

/** Updates that a person started, running now or ended. Pages share one request. */
export const updateActionsStore = {
  all: (): readonly ActionAuditRecord[] => [...running(), ...settled()],
  refresh,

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
