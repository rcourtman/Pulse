import { batch, createMemo, createSignal, onCleanup } from 'solid-js';

import { NotificationsAPI, type NotificationHealth } from '@/api/notifications';
import { RelayAPI } from '@/api/relay';
import { eventBus } from '@/stores/events';
import { hasFeature, loadRuntimeCapabilities } from '@/stores/license';
import { notificationStore } from '@/stores/notifications';
import {
  sessionCanReadNotificationHealth,
  sessionCanReadRelaySettings,
} from '@/stores/sessionSettingsCapabilities';
import { getOrgID, type APIContextOptions } from '@/utils/apiClient';
import { logger } from '@/utils/logger';

/** Whether alerts are pushed to Pulse Mobile, or `unknown` when Pulse cannot say. */
export type PhonePushes = 'on' | 'off' | 'unknown';

const hasNoCountedDestination = (health: NotificationHealth | null) =>
  health?.destinations?.available === true && health.destinations.enabledCount === 0;

const readPhonePushes = async (requestOptions?: APIContextOptions): Promise<PhonePushes> => {
  await loadRuntimeCapabilities();
  if (!hasFeature('relay')) return 'off';
  if (!sessionCanReadRelaySettings()) return 'unknown';
  try {
    return (await RelayAPI.getConfig(requestOptions)).enabled ? 'on' : 'off';
  } catch (error) {
    logger.debug('Could not read whether alerts are pushed to Pulse Mobile', error);
    return 'unknown';
  }
};

// Delivery health is the only evidence a user has that configured destinations
// are actually reaching them. It is shared rather than owned by the
// destinations tab so the warning can also reach the alerts overview, which is
// where someone looks when they are wondering about their alerting at all.
// The retained-queue actions live here for the same reason: the warning must
// be clearable wherever it is shown, not only on the destinations tab.
export function useNotificationDeliveryHealth(options?: {
  requestOptions?: APIContextOptions;
  isCurrentReader?: () => boolean;
  onAfterQueueAction?: () => Promise<unknown> | unknown;
}) {
  const [deliveryHealth, setDeliveryHealth] = createSignal<NotificationHealth | null>(null);
  const [deliveryHealthUnavailable, setDeliveryHealthUnavailable] = createSignal(false);
  const [refreshingDeliveryHealth, setRefreshingDeliveryHealth] = createSignal(false);
  const [loadedOnce, setLoadedOnce] = createSignal(false);
  // Pulse Mobile is set up apart from the destinations the server counts, so it
  // is asked about only when nothing else would carry an alert.
  const [phonePushes, setPhonePushes] = createSignal<PhonePushes>('unknown');
  // A request already sent is not cancelled on navigation. Its retired view
  // must not publish a toast or start follow-up reads in the replacement view.
  const pinnedOrg = options?.requestOptions?.expectedOrgID;
  let disposed = false;
  let workspaceGeneration = 0;
  let hasRequestedHealth = false;

  // Mount, configuration retry and queue actions can overlap. Only the latest
  // requested snapshot owns health and loading state, regardless of completion order.
  let latestHealthRequest = 0;
  const currentOrg = () => pinnedOrg ?? (getOrgID() || 'default');
  const requestOptionsFor = (expectedOrg: string): APIContextOptions => ({
    ...options?.requestOptions,
    expectedOrgID: expectedOrg,
  });
  const isCurrentReader = () => !disposed && options?.isCurrentReader?.() !== false;
  const ownsWorkspace = (generation: number, expectedOrg: string) =>
    isCurrentReader() &&
    generation === workspaceGeneration &&
    (pinnedOrg !== undefined || (getOrgID() || 'default') === expectedOrg);
  const ownsHealthRequest = (request: number, generation: number, expectedOrg: string) =>
    ownsWorkspace(generation, expectedOrg) && request === latestHealthRequest;
  const loadDeliveryHealth = async () => {
    if (!isCurrentReader()) return;
    hasRequestedHealth = true;
    const generation = workspaceGeneration;
    const expectedOrg = currentOrg();
    const requestOptions = requestOptionsFor(expectedOrg);
    const request = ++latestHealthRequest;
    setRefreshingDeliveryHealth(true);
    try {
      const health = await NotificationsAPI.getHealth(requestOptions);
      if (!ownsHealthRequest(request, generation, expectedOrg)) return;
      // Snapshot and availability change together. Set one at a time and
      // deliveryNeedsAttention reads a half-updated pair (no health, not yet
      // unavailable), briefly unmounting the warning and everything it holds.
      batch(() => {
        setDeliveryHealth(health);
        setDeliveryHealthUnavailable(health.queue.status === 'unavailable');
      });
    } catch (error) {
      if (!ownsHealthRequest(request, generation, expectedOrg)) return;
      logger.error('Failed to load notification delivery health', error);
      batch(() => {
        setDeliveryHealth(null);
        setDeliveryHealthUnavailable(true);
      });
    } finally {
      if (ownsHealthRequest(request, generation, expectedOrg)) {
        setLoadedOnce(true);
        setRefreshingDeliveryHealth(false);
      }
    }
    if (
      !ownsHealthRequest(request, generation, expectedOrg) ||
      !hasNoCountedDestination(deliveryHealth())
    )
      return;
    const pushes = await readPhonePushes(requestOptions);
    if (ownsHealthRequest(request, generation, expectedOrg)) setPhonePushes(pushes);
  };

  // Only a queue the server itself calls degraded, or one it cannot report on,
  // is worth interrupting someone over. Stay silent until the first load
  // resolves so a slow request cannot flash a warning.
  const deliveryNeedsAttention = createMemo(
    () =>
      loadedOnce() &&
      (deliveryHealthUnavailable() || deliveryHealth()?.queue.status === 'degraded'),
  );

  // Only true when the server explicitly returned a readable destination
  // inventory with zero enabled channels, and alerts are not pushed to Pulse
  // Mobile either. Unloaded or unavailable inventory stays false so storage
  // errors never masquerade as an empty setup.
  const hasNoEnabledDestinations = createMemo(
    () => loadedOnce() && hasNoCountedDestination(deliveryHealth()) && phonePushes() === 'off',
  );

  // Action failure is independent of current queue health. A healthy read is
  // not evidence that a previously rejected action succeeded.
  const [queueActionFeedback, setQueueActionFeedback] = createSignal<string | null>(null);
  let latestAction = 0;
  const clearQueueActionFeedback = () => {
    if (!isCurrentReader()) return;
    ++latestAction;
    setQueueActionFeedback(null);
  };
  const refreshAfterAction = async (action: number, generation: number, expectedOrg: string) => {
    if (!ownsWorkspace(generation, expectedOrg)) return;
    await Promise.all([
      loadDeliveryHealth(),
      Promise.resolve()
        .then(() =>
          !ownsWorkspace(generation, expectedOrg) ? undefined : options?.onAfterQueueAction?.(),
        )
        .catch((error) => {
          if (!ownsWorkspace(generation, expectedOrg)) return;
          logger.error(
            'Failed to refresh notification activity after accepted queue action',
            error,
          );
          if (action === latestAction) {
            setQueueActionFeedback(
              'The queue action succeeded, but notification activity could not be refreshed. Reload this view to check activity.',
            );
          }
        }),
    ]);
  };

  const [retryingTerminalFailures, setRetryingTerminalFailures] = createSignal(false);
  const [dismissingTerminalFailures, setDismissingTerminalFailures] = createSignal(false);

  const runTerminalFailureAction = async (config: {
    execute: (requestOptions: APIContextOptions) => Promise<{ affected: number }>;
    setBusy: (busy: boolean) => void;
    successMessage: (affected: number) => string;
    logError: string;
    errorMessage: string;
  }) => {
    if (!isCurrentReader()) return;
    const queue = deliveryHealth()?.queue;
    if ((queue?.failed ?? 0) + (queue?.deadLetter ?? 0) <= 0) return;
    const generation = workspaceGeneration;
    const expectedOrg = currentOrg();
    const action = ++latestAction;
    setQueueActionFeedback(null);
    config.setBusy(true);
    try {
      const result = await config.execute(requestOptionsFor(expectedOrg));
      if (!ownsWorkspace(generation, expectedOrg)) return;
      notificationStore.success(config.successMessage(result.affected));
      await refreshAfterAction(action, generation, expectedOrg);
    } catch (error) {
      if (!ownsWorkspace(generation, expectedOrg)) return;
      logger.error(config.logError, error);
      if (action === latestAction) setQueueActionFeedback(config.errorMessage);
      notificationStore.error(config.errorMessage);
    } finally {
      if (ownsWorkspace(generation, expectedOrg)) config.setBusy(false);
    }
  };

  const retryTerminalFailures = () =>
    runTerminalFailureAction({
      execute: (requestOptions) => NotificationsAPI.retryTerminalFailures(requestOptions),
      setBusy: setRetryingTerminalFailures,
      successMessage: (affected) =>
        `${affected} retained ${affected === 1 ? 'delivery' : 'deliveries'} queued for retry.`,
      logError: 'Failed to retry retained notification deliveries',
      errorMessage: 'Unable to retry retained notification deliveries.',
    });

  const dismissTerminalFailures = () =>
    runTerminalFailureAction({
      execute: (requestOptions) => NotificationsAPI.dismissTerminalFailures(requestOptions),
      setBusy: setDismissingTerminalFailures,
      successMessage: (affected) =>
        `${affected} retained ${affected === 1 ? 'failure' : 'failures'} dismissed.`,
      logError: 'Failed to dismiss retained notification failures',
      errorMessage: 'Unable to dismiss retained notification failures.',
    });

  // Long-lived surfaces (such as Summary) stay mounted across org switches,
  // so clear the previous org's banner synchronously and reload for the new
  // org on the next microtask unless this owner disposes during the switch.
  const unsubscribeOrgSwitched =
    pinnedOrg === undefined
      ? eventBus.on('org_switched', () => {
          const generation = ++workspaceGeneration;
          ++latestHealthRequest;
          ++latestAction;
          batch(() => {
            setDeliveryHealth(null);
            setDeliveryHealthUnavailable(false);
            setRefreshingDeliveryHealth(false);
            setLoadedOnce(false);
            setPhonePushes('unknown');
            setQueueActionFeedback(null);
            setRetryingTerminalFailures(false);
            setDismissingTerminalFailures(false);
          });
          if (hasRequestedHealth) {
            queueMicrotask(() => {
              if (
                disposed ||
                generation !== workspaceGeneration ||
                !sessionCanReadNotificationHealth()
              ) {
                return;
              }
              void loadDeliveryHealth();
            });
          }
        })
      : undefined;

  onCleanup(() => {
    disposed = true;
    unsubscribeOrgSwitched?.();
  });

  return {
    queueActionFeedback,
    clearQueueActionFeedback,
    deliveryHealth,
    deliveryHealthUnavailable,
    refreshingDeliveryHealth,
    deliveryNeedsAttention,
    hasNoEnabledDestinations,
    phonePushes,
    loadDeliveryHealth,
    retryTerminalFailures,
    retryingTerminalFailures,
    dismissTerminalFailures,
    dismissingTerminalFailures,
  };
}
