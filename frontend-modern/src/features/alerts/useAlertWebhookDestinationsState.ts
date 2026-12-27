import { createSignal, onCleanup, onMount, type Accessor, type Setter } from 'solid-js';

import { NotificationsAPI, type Webhook } from '@/api/notifications';
import { notificationStore } from '@/stores/notifications';
import { getAPIWriteRefusalReason } from '@/utils/apiAccessError';
import { logger } from '@/utils/logger';
import { showErrorWithDetail } from '@/utils/toast';
import { getOrgID } from '@/utils/apiClient';
import {
  createAlertDestinationTestErrorResult,
  getAlertDestinationsTestPausedWarning,
  getAlertDestinationsWebhookLoadError,
  markAlertDestinationTestResultEdited,
  type AlertDestinationTestResult,
} from '@/utils/alertDestinationsPresentation';
import {
  getAlertWebhookMutationFailure,
  getAlertWebhookMutationSuccess,
  getAlertWebhookTestFailure,
  getAlertWebhookTestSuccess,
} from '@/utils/alertWebhookPresentation';

const normalizeWebhook = (webhook: Webhook): Webhook => ({
  ...webhook,
  service: webhook.service || 'generic',
});

interface AlertWebhookDestinationsStateOptions {
  webhooks?: Accessor<Webhook[]>;
  setWebhooks?: Setter<Webhook[]>;
  autoLoad?: boolean;
}

export function useAlertWebhookDestinationsState(
  options: AlertWebhookDestinationsStateOptions = {},
) {
  const [localWebhooks, setLocalWebhooks] = createSignal<Webhook[]>([]);
  const webhooks = options.webhooks ?? localWebhooks;
  const setWebhooks = options.setWebhooks ?? setLocalWebhooks;
  const [webhookLoadError, setWebhookLoadError] = createSignal<string | null>(null);
  const [isLoadingWebhooks, setIsLoadingWebhooks] = createSignal(options.autoLoad !== false);
  const [testingWebhook, setTestingWebhook] = createSignal<string | null>(null);
  const [webhookTestResults, setWebhookTestResults] = createSignal<
    Record<string, AlertDestinationTestResult>
  >({});
  const org = getOrgID() || 'default';
  const requestOptions = { expectedOrgID: org, retry: false } as const;
  let disposed = false;
  const isCurrentReader = () => !disposed && (getOrgID() || 'default') === org;
  onCleanup(() => {
    disposed = true;
  });

  // Tests are single-flight. A dismissed draft must stay dismissed even if
  // the next form reuses its key before the response arrives.
  let pending: { edited: boolean } | null = null;
  const setWebhookTestResult = (id: string, result: AlertDestinationTestResult | null) => {
    setWebhookTestResults((current) => {
      if ((current[id] ?? null) === result) return current;
      const next = { ...current };
      if (result) next[id] = result;
      else delete next[id];
      return next;
    });
  };

  const clearWebhookTestResult = (id: string) => {
    if (testingWebhook() === id) pending = null;
    setWebhookTestResult(id, null);
  };

  const markWebhookTestResultEdited = (id: string) => {
    if (pending && testingWebhook() === id) pending.edited = true;
    setWebhookTestResult(
      id,
      markAlertDestinationTestResultEdited(webhookTestResults()[id] ?? null),
    );
  };

  const loadWebhooks = async () => {
    if (!isCurrentReader()) return;
    setWebhookLoadError(null);
    setWebhooks([]);
    pending = null;
    setWebhookTestResults({});
    setIsLoadingWebhooks(true);
    try {
      const hooks = await NotificationsAPI.getWebhooks(requestOptions);
      if (!isCurrentReader()) return;
      setWebhooks(hooks.map(normalizeWebhook));
    } catch {
      if (!isCurrentReader()) return;
      logger.error('Failed to load webhooks');
      setWebhookLoadError(getAlertDestinationsWebhookLoadError());
    } finally {
      if (isCurrentReader()) setIsLoadingWebhooks(false);
    }
  };

  onMount(() => {
    if (options.autoLoad !== false) {
      void loadWebhooks();
    }
  });

  const testWebhook = async (webhookId: string, webhookData?: Omit<Webhook, 'id'>) => {
    if (!isCurrentReader() || webhookLoadError() || isLoadingWebhooks() || testingWebhook()) return;
    clearWebhookTestResult(webhookId);
    pending = { edited: false };
    setTestingWebhook(webhookId);
    try {
      const result = webhookData
        ? await NotificationsAPI.testWebhook(webhookData, requestOptions)
        : await NotificationsAPI.testNotification({ type: 'webhook', webhookId }, requestOptions);
      if (!isCurrentReader() || !pending || pending.edited) return;
      if (result.deliveryPaused) {
        const pausedMessage = getAlertDestinationsTestPausedWarning();
        setWebhookTestResult(webhookId, { status: 'paused', message: pausedMessage });
        notificationStore.warning(pausedMessage);
      } else {
        const successMessage = getAlertWebhookTestSuccess();
        setWebhookTestResult(webhookId, { status: 'success', message: successMessage });
        notificationStore.success(successMessage);
      }
    } catch (error) {
      if (!isCurrentReader() || !pending) return;
      const message = error instanceof Error ? error.message : getAlertWebhookTestFailure();
      const detail = (error as Error & { detail?: string })?.detail;
      const failureClass = (error as Error & { failureClass?: string })?.failureClass;
      const failure = createAlertDestinationTestErrorResult(message, detail, failureClass);
      setWebhookTestResult(
        webhookId,
        pending.edited ? markAlertDestinationTestResultEdited(failure) : failure,
      );
      if (!pending.edited) showErrorWithDetail(message, detail);
    } finally {
      pending = null;
      if (isCurrentReader()) setTestingWebhook(null);
    }
  };

  const addWebhook = async (webhook: Omit<Webhook, 'id'>) => {
    if (!isCurrentReader()) return false;
    try {
      const created = await NotificationsAPI.createWebhook(webhook, requestOptions);
      if (!isCurrentReader()) return false;
      clearWebhookTestResult('temp-new-webhook');
      setWebhooks((current) => [...current, normalizeWebhook(created)]);
      notificationStore.success(getAlertWebhookMutationSuccess('add'));
      return true;
    } catch (error) {
      if (!isCurrentReader()) return false;
      logger.error('Failed to add webhook:', error);
      notificationStore.error(
        error instanceof Error ? error.message : getAlertWebhookMutationFailure('add'),
      );
      // The editor shows why the server refused; anything else is unconfirmed.
      if (getAPIWriteRefusalReason(error)) throw error;
      return false;
    }
  };

  const updateWebhook = async (webhook: Webhook) => {
    if (!isCurrentReader()) return false;
    try {
      const updated = await NotificationsAPI.updateWebhook(webhook.id, webhook, requestOptions);
      if (!isCurrentReader()) return false;
      clearWebhookTestResult(webhook.id);
      setWebhooks((current) =>
        current.map((entry) => (entry.id === webhook.id ? normalizeWebhook(updated) : entry)),
      );
      notificationStore.success(getAlertWebhookMutationSuccess('update'));
      return true;
    } catch (error) {
      if (!isCurrentReader()) return false;
      logger.error('Failed to update webhook:', error);
      notificationStore.error(
        error instanceof Error ? error.message : getAlertWebhookMutationFailure('update'),
      );
      if (getAPIWriteRefusalReason(error)) throw error;
      return false;
    }
  };

  const deleteWebhook = async (id: string) => {
    if (!isCurrentReader()) return false;
    try {
      const result = await NotificationsAPI.deleteWebhook(id, requestOptions);
      if (!isCurrentReader()) return false;
      if (result.success !== true) {
        throw new Error(getAlertWebhookMutationFailure('delete'));
      }
      clearWebhookTestResult(id);
      setWebhooks((current) => current.filter((entry) => entry.id !== id));
      notificationStore.success(getAlertWebhookMutationSuccess('delete'));
      return true;
    } catch (error) {
      if (!isCurrentReader()) return false;
      logger.error('Failed to delete webhook:', error);
      notificationStore.error(
        error instanceof Error ? error.message : getAlertWebhookMutationFailure('delete'),
      );
      if (getAPIWriteRefusalReason(error)) throw error;
      return false;
    }
  };

  return {
    addWebhook,
    clearWebhookTestResult,
    deleteWebhook,
    isLoadingWebhooks,
    loadWebhooks,
    markWebhookTestResultEdited,
    testWebhook,
    testingWebhook,
    updateWebhook,
    webhookLoadError,
    webhookTestResults,
    webhooks,
  };
}
