import { beforeEach, describe, expect, it, vi } from 'vitest';

const listPendingActions = vi.hoisted(() => vi.fn());
vi.mock('@/api/resourceActions', () => ({ ResourceActionsAPI: { listPendingActions } }));

const loadStore = async () => (await import('@/stores/actionInbox')).actionInboxStore;
const refusal = (status: number) => Object.assign(new Error('refused'), { status });

describe('the count of actions waiting for approval', () => {
  beforeEach(() => {
    vi.resetModules();
    listPendingActions.mockReset();
  });

  // Dropping to zero on a blip tells the operator nothing is waiting for them.
  it('keeps the last known count through a failed refresh, then takes the next answer', async () => {
    const store = await loadStore();
    listPendingActions.mockResolvedValueOnce({ actions: [], count: 3 });
    await store.loadPendingActionCount();
    expect(store.pendingActionCount).toBe(3);

    for (const failure of [refusal(500), new TypeError('Failed to fetch')]) {
      listPendingActions.mockRejectedValueOnce(failure);
      await store.loadPendingActionCount();
      expect(store.pendingActionCount).toBe(3);
    }

    listPendingActions.mockResolvedValueOnce({ actions: [], count: 1 });
    await store.loadPendingActionCount();
    expect(store.pendingActionCount).toBe(1);
  });

  it.each([402, 403, 404])(
    'shows nothing waiting and stops asking once the server refuses the queue (%i)',
    async (status) => {
      const store = await loadStore();
      listPendingActions.mockResolvedValueOnce({ actions: [], count: 2 });
      await store.loadPendingActionCount();
      listPendingActions.mockRejectedValueOnce(refusal(status));
      await store.loadPendingActionCount();
      expect(store.pendingActionCount).toBe(0);

      await store.loadPendingActionCount();
      expect(listPendingActions).toHaveBeenCalledTimes(2);
    },
  );
});
