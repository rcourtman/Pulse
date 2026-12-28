import { createRoot } from 'solid-js';
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest';

import { NotificationsAPI, type NotificationHealth } from '@/api/notifications';
import { eventBus } from '@/stores/events';
import { notificationStore } from '@/stores/notifications';
import { syncSessionSettingsCapabilities } from '@/stores/sessionSettingsCapabilities';
import { setOrgID } from '@/utils/apiClient';
import { logger } from '@/utils/logger';

import { useNotificationDeliveryHealth } from '../useNotificationDeliveryHealth';

vi.mock('@/api/notifications', () => ({
  NotificationsAPI: {
    getHealth: vi.fn(),
    dismissTerminalFailures: vi.fn(),
    retryTerminalFailures: vi.fn(),
  },
}));
vi.mock('@/stores/notifications', () => ({
  notificationStore: { success: vi.fn(), error: vi.fn() },
}));
vi.mock('@/utils/logger', () => ({ logger: { error: vi.fn() } }));

const health = {
  queue: { status: 'degraded', attentionRequired: 2, failed: 1, deadLetter: 1 },
} as NotificationHealth;
const deferred = <T,>() => {
  let resolve!: (value: T) => void;
  let reject!: (error: Error) => void;
  const promise = new Promise<T>((yes, no) => {
    resolve = yes;
    reject = no;
  });
  return { promise, resolve, reject };
};
const mount = (onAfterQueueAction = vi.fn()) => {
  let dispose!: () => void;
  const state = createRoot((stop) => {
    dispose = stop;
    return useNotificationDeliveryHealth({ onAfterQueueAction });
  });
  return { state, dispose, onAfterQueueAction };
};

describe('notification recovery view lifetime', () => {
  beforeEach(() => {
    vi.resetAllMocks();
    setOrgID('default');
    syncSessionSettingsCapabilities({ requiresAuth: false });
    vi.mocked(NotificationsAPI.getHealth).mockResolvedValue(health);
  });

  afterEach(() => {
    setOrgID('default');
    syncSessionSettingsCapabilities({ requiresAuth: false });
  });

  it.each(['accepted', 'rejected'] as const)(
    'withdraws a retired health read even when it is %s',
    async (outcome) => {
      const read = deferred<NotificationHealth>();
      vi.mocked(NotificationsAPI.getHealth).mockReturnValueOnce(read.promise);
      const { state, dispose } = mount();
      const pending = state.loadDeliveryHealth();
      dispose();
      if (outcome === 'accepted') read.resolve(health);
      else read.reject(new Error('retired read failed'));
      await pending;
      expect(state.deliveryHealth()).toBeNull();
      expect(state.deliveryHealthUnavailable()).toBe(false);
      expect(state.deliveryNeedsAttention()).toBe(false);
      expect(state.refreshingDeliveryHealth()).toBe(true);
      expect(logger.error).not.toHaveBeenCalled();
      await state.loadDeliveryHealth();
      expect(NotificationsAPI.getHealth).toHaveBeenCalledOnce();
    },
  );

  describe.each(['retryTerminalFailures', 'dismissTerminalFailures'] as const)('%s', (action) => {
    it.each(['accepted', 'rejected'] as const)(
      'does not publish a late %s outcome or start follow-up reads after unmount',
      async (outcome) => {
        const confirm = vi.spyOn(window, 'confirm');
        const write = deferred<Awaited<ReturnType<(typeof NotificationsAPI)[typeof action]>>>();
        vi.mocked(NotificationsAPI[action]).mockReturnValueOnce(write.promise);
        const { state, dispose, onAfterQueueAction } = mount();
        try {
          await state.loadDeliveryHealth();
          const pending = state[action]();
          dispose();
          if (outcome === 'accepted') write.resolve({ success: true, affected: 2 });
          else write.reject(new Error('retired action failed'));
          await pending;
          expect(NotificationsAPI[action]).toHaveBeenCalledOnce();
          expect(confirm).not.toHaveBeenCalled();
          expect(NotificationsAPI.getHealth).toHaveBeenCalledOnce();
          expect(onAfterQueueAction).not.toHaveBeenCalled();
          expect(notificationStore.success).not.toHaveBeenCalled();
          expect(notificationStore.error).not.toHaveBeenCalled();
          expect(logger.error).not.toHaveBeenCalled();
          expect(state.queueActionFeedback()).toBeNull();
          expect(state.deliveryHealth()).toBe(health);
          await state[action]();
          expect(NotificationsAPI[action]).toHaveBeenCalledOnce();
          expect(confirm).not.toHaveBeenCalled();
        } finally {
          confirm.mockRestore();
          dispose();
        }
      },
    );

    it('withdraws optional activity work if the view retires before its scheduled callback', async () => {
      const confirm = vi.spyOn(window, 'confirm').mockReturnValue(true);
      const { state, dispose, onAfterQueueAction } = mount();
      try {
        await state.loadDeliveryHealth();
        vi.mocked(NotificationsAPI[action]).mockResolvedValueOnce({ success: true, affected: 2 });
        // Simulate navigation after the accepted mutation, while starting its
        // health refresh but before the optional activity microtask executes.
        vi.mocked(NotificationsAPI.getHealth).mockImplementationOnce(async () => {
          dispose();
          return { ...health, queue: { ...health.queue, status: 'healthy' } };
        });
        await state[action]();
        expect(notificationStore.success).toHaveBeenCalledOnce();
        expect(onAfterQueueAction).not.toHaveBeenCalled();
        expect(state.deliveryHealth()).toBe(health);
        expect(notificationStore.error).not.toHaveBeenCalled();
      } finally {
        confirm.mockRestore();
        dispose();
      }
    });

    it.each(['accepted', 'rejected'] as const)(
      'keeps a retired post-action refresh inert when its already-started work is %s',
      async (outcome) => {
        const confirm = vi.spyOn(window, 'confirm').mockReturnValue(true);
        const read = deferred<NotificationHealth>();
        const activity = deferred<void>();
        const onAfterQueueAction = vi.fn().mockReturnValue(activity.promise);
        const { state, dispose } = mount(onAfterQueueAction);
        try {
          await state.loadDeliveryHealth();
          vi.mocked(NotificationsAPI.getHealth).mockReturnValueOnce(read.promise);
          vi.mocked(NotificationsAPI[action]).mockResolvedValueOnce({ success: true, affected: 2 });
          const pending = state[action]();
          await Promise.resolve();
          await Promise.resolve();
          expect(onAfterQueueAction).toHaveBeenCalledOnce();
          expect(notificationStore.success).toHaveBeenCalledOnce();
          dispose();
          if (outcome === 'accepted') {
            activity.resolve();
            read.resolve({ ...health, queue: { ...health.queue, status: 'healthy' } });
          } else {
            activity.reject(new Error('retired activity failed'));
            read.reject(new Error('retired health failed'));
          }
          await pending;
          expect(state.queueActionFeedback()).toBeNull();
          expect(state.deliveryHealth()).toBe(health);
          expect(state.deliveryNeedsAttention()).toBe(true);
          expect(state.refreshingDeliveryHealth()).toBe(true);
          expect(notificationStore.error).not.toHaveBeenCalled();
          expect(logger.error).not.toHaveBeenCalled();
        } finally {
          confirm.mockRestore();
          dispose();
        }
      },
    );
  });

  it('does not change retained feedback through a retired clear callback', async () => {
    const confirm = vi.spyOn(window, 'confirm').mockReturnValue(true);
    const { state, dispose } = mount();
    try {
      await state.loadDeliveryHealth();
      vi.mocked(NotificationsAPI.retryTerminalFailures).mockRejectedValueOnce(new Error('failed'));
      await state.retryTerminalFailures();
      const feedback = state.queueActionFeedback();
      expect(feedback).toMatch(/^Unable to/);
      dispose();
      state.clearQueueActionFeedback();
      expect(state.queueActionFeedback()).toBe(feedback);
    } finally {
      confirm.mockRestore();
      dispose();
    }
  });

  it('clears the previous organization warning on org_switched, reloads for the new org, and ignores late reads', async () => {
    const orgARead = deferred<NotificationHealth>();
    const orgBRead = deferred<NotificationHealth>();
    const healthyOrgB = {
      queue: { status: 'healthy', attentionRequired: 0, failed: 0, deadLetter: 0 },
      destinations: { available: true, enabledCount: 1 },
    } as NotificationHealth;
    vi.mocked(NotificationsAPI.getHealth)
      .mockResolvedValueOnce(health)
      .mockReturnValueOnce(orgARead.promise)
      .mockReturnValueOnce(orgBRead.promise);

    setOrgID('org-a');
    const { state, dispose } = mount();
    try {
      await state.loadDeliveryHealth();
      expect(NotificationsAPI.getHealth).toHaveBeenLastCalledWith({ expectedOrgID: 'org-a' });
      expect(state.deliveryNeedsAttention()).toBe(true);

      // Start another read for org-a, then switch to org-b before it finishes.
      const staleRead = state.loadDeliveryHealth();
      setOrgID('org-b');
      eventBus.emit('org_switched', 'org-b');

      // Stale org-a warning clears immediately while org-b reloads on the microtask.
      expect(state.deliveryHealth()).toBeNull();
      expect(state.deliveryNeedsAttention()).toBe(false);
      await Promise.resolve();
      expect(NotificationsAPI.getHealth).toHaveBeenLastCalledWith({ expectedOrgID: 'org-b' });

      orgARead.resolve(health);
      await staleRead;
      expect(state.deliveryHealth()).toBeNull();
      expect(state.deliveryNeedsAttention()).toBe(false);

      orgBRead.resolve(healthyOrgB);
      await Promise.resolve();
      await Promise.resolve();
      expect(state.deliveryHealth()).toBe(healthyOrgB);
      expect(state.deliveryNeedsAttention()).toBe(false);
    } finally {
      dispose();
    }
  });

  it('skips the org_switched reload when the caller unmounts during the switch', async () => {
    setOrgID('org-a');
    const { state, dispose } = mount();
    try {
      await state.loadDeliveryHealth();
      expect(NotificationsAPI.getHealth).toHaveBeenCalledTimes(1);

      setOrgID('org-b');
      eventBus.emit('org_switched', 'org-b');
      dispose();
      await Promise.resolve();

      expect(NotificationsAPI.getHealth).toHaveBeenCalledTimes(1);
    } finally {
      dispose();
    }
  });

  it('clears delivery health without reloading when the new org session cannot read health', async () => {
    setOrgID('org-a');
    const { state, dispose } = mount();
    try {
      await state.loadDeliveryHealth();
      expect(state.deliveryNeedsAttention()).toBe(true);
      expect(NotificationsAPI.getHealth).toHaveBeenCalledTimes(1);

      syncSessionSettingsCapabilities({
        requiresAuth: true,
        settingsCapabilities: { infrastructureRead: false } as never,
      });
      setOrgID('org-b');
      eventBus.emit('org_switched', 'org-b');
      await Promise.resolve();

      expect(state.deliveryHealth()).toBeNull();
      expect(state.deliveryNeedsAttention()).toBe(false);
      expect(NotificationsAPI.getHealth).toHaveBeenCalledTimes(1);
    } finally {
      dispose();
    }
  });

  describe.each(['retryTerminalFailures', 'dismissTerminalFailures'] as const)(
    '%s across org_switched',
    (action) => {
      it.each(['accepted', 'rejected'] as const)(
        'binds expectedOrgID and ignores a late %s result after switching organizations',
        async (outcome) => {
          const write = deferred<Awaited<ReturnType<(typeof NotificationsAPI)[typeof action]>>>();
          const healthyOrgB = {
            queue: { status: 'healthy', attentionRequired: 0, failed: 0, deadLetter: 0 },
          } as NotificationHealth;
          vi.mocked(NotificationsAPI.getHealth)
            .mockResolvedValueOnce(health)
            .mockResolvedValueOnce(healthyOrgB);
          vi.mocked(NotificationsAPI[action]).mockReturnValueOnce(write.promise);

          setOrgID('org-a');
          const { state, dispose, onAfterQueueAction } = mount();
          try {
            await state.loadDeliveryHealth();
            const pending = state[action]();
            expect(NotificationsAPI[action]).toHaveBeenCalledWith({ expectedOrgID: 'org-a' });

            setOrgID('org-b');
            eventBus.emit('org_switched', 'org-b');
            await Promise.resolve();
            await Promise.resolve();

            expect(state.retryingTerminalFailures()).toBe(false);
            expect(state.dismissingTerminalFailures()).toBe(false);
            expect(state.deliveryHealth()).toBe(healthyOrgB);
            expect(state.deliveryNeedsAttention()).toBe(false);

            if (outcome === 'accepted') write.resolve({ success: true, affected: 2 });
            else write.reject(new Error('org-a action failed'));
            await pending;

            expect(notificationStore.success).not.toHaveBeenCalled();
            expect(notificationStore.error).not.toHaveBeenCalled();
            expect(state.queueActionFeedback()).toBeNull();
            expect(onAfterQueueAction).not.toHaveBeenCalled();
            expect(state.deliveryHealth()).toBe(healthyOrgB);
            expect(NotificationsAPI.getHealth).toHaveBeenCalledTimes(2);
          } finally {
            dispose();
          }
        },
      );
    },
  );
});
