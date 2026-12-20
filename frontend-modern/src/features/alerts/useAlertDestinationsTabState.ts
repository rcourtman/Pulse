import { createMemo, createSignal, onCleanup, onMount, type Accessor } from 'solid-js';

import { NotificationsAPI, type AppriseConfig, type Webhook } from '@/api/notifications';
import type { Setter } from 'solid-js';
import { notificationStore } from '@/stores/notifications';
import { logger } from '@/utils/logger';
import { showErrorWithDetail } from '@/utils/toast';
import { getOrgID } from '@/utils/apiClient';
import {
  clampAppriseTimeoutSeconds,
  createAlertDestinationTestErrorResult,
  getAlertDestinationsAppriseApiKeyIssue,
  getAlertDestinationsAppriseServerUrlIssue,
  getAlertDestinationsAppriseTestFailure,
  getAlertDestinationsAppriseTestSuccess,
  getAlertDestinationsAppriseValidationError,
  getAlertDestinationsEmailTestFailure,
  getAlertDestinationsEmailTestSuccess,
  getAlertDestinationsTestPausedWarning,
  markAlertDestinationTestResultEdited,
  type AlertDestinationTestResult,
} from '@/utils/alertDestinationsPresentation';

import {
  ALERT_EMAIL_TEST_DISABLED_HINT,
  getAlertEmailFromIssue,
  getAlertEmailPasswordIssue,
  getAlertEmailPortIssue,
  getAlertEmailRecipientsIssue,
  getAlertEmailServerIssue,
} from '@/utils/alertEmailPresentation';

import { buildEmailConfigPayload } from './alertDestinationsModel';
import { parseAppriseTargets } from './helpers';
import type { UIAppriseConfig, UIEmailConfig } from './types';
import { useNotificationDeliveryHealth } from './useNotificationDeliveryHealth';
import { useNotificationDeliveryLog } from './useNotificationDeliveryLog';
import { useAlertWebhookDestinationsState } from './useAlertWebhookDestinationsState';

export interface AlertDestinationsTabStateProps {
  emailConfig: Accessor<UIEmailConfig>;
  appriseConfig: Accessor<UIAppriseConfig>;
  setAppriseConfig: (config: UIAppriseConfig) => void;
  configLoadError: Accessor<string | null>;
  isRetrying: Accessor<boolean>;
  isLoadingDestinations: Accessor<boolean>;
  onRetryLoad: () => void;
  webhooks?: Accessor<Webhook[]>;
  setWebhooks?: Setter<Webhook[]>;
}

export function useAlertDestinationsTabState(props: AlertDestinationsTabStateProps) {
  const org = getOrgID() || 'default';
  const requestOptions = { expectedOrgID: org, retry: false } as const;
  let disposed = false;
  onCleanup(() => {
    disposed = true;
  });
  const isCurrentReader = () => !disposed && (getOrgID() || 'default') === org;
  const [testingEmail, setTestingEmail] = createSignal(false);
  const [testingApprise, setTestingApprise] = createSignal(false);
  const [emailTestResult, setEmailTestResult] = createSignal<AlertDestinationTestResult | null>(
    null,
  );
  const [appriseTestResult, setAppriseTestResult] = createSignal<AlertDestinationTestResult | null>(
    null,
  );
  const clearEmailTestResult = () => setEmailTestResult(null);
  const markEmailTestResultEdited = () =>
    setEmailTestResult((current) => markAlertDestinationTestResultEdited(current));
  const clearAppriseTestResult = () => setAppriseTestResult(null);
  const markAppriseTestResultEdited = () =>
    setAppriseTestResult((current) => markAlertDestinationTestResultEdited(current));
  const {
    queueActionFeedback,
    clearQueueActionFeedback,
    deliveryHealth,
    deliveryHealthUnavailable,
    refreshingDeliveryHealth,
    deliveryNeedsAttention,
    loadDeliveryHealth,
    retryTerminalFailures,
    retryingTerminalFailures,
    dismissTerminalFailures,
    dismissingTerminalFailures,
  } = useNotificationDeliveryHealth({
    requestOptions,
    isCurrentReader,
    onAfterQueueAction: () => loadDeliveryLog(),
  });
  const {
    deliveryLog,
    deliveryLogUnavailable,
    refreshingDeliveryLog,
    heldEvents,
    heldEventsUnavailable,
    refreshingHeldEvents,
    loadDeliveryLog,
  } = useNotificationDeliveryLog({ requestOptions, isCurrentReader });
  const webhookState = useAlertWebhookDestinationsState({
    webhooks: props.webhooks,
    setWebhooks: props.setWebhooks,
    autoLoad: props.webhooks === undefined,
  });

  const isLoading = createMemo(
    () => props.isLoadingDestinations() || webhookState.isLoadingWebhooks() || props.isRetrying(),
  );
  const hasLoadError = createMemo(() => props.configLoadError() || webhookState.webhookLoadError());
  const appriseState = createMemo(() => props.appriseConfig());

  const updateApprise = (partial: Partial<UIAppriseConfig>) => {
    markAppriseTestResultEdited();
    props.setAppriseConfig({ ...props.appriseConfig(), ...partial });
  };

  const buildAppriseRequestConfig = (): AppriseConfig => {
    const config = appriseState();
    const serverUrl = (config.serverUrl || '').trim();
    const apiKeyHeader = (config.apiKeyHeader || '').trim() || 'X-API-KEY';
    return {
      enabled: config.enabled,
      mode: config.mode,
      targets: parseAppriseTargets(config.targetsText),
      cliPath: config.cliPath?.trim() || 'apprise',
      timeoutSeconds: clampAppriseTimeoutSeconds(config.timeoutSeconds),
      serverUrl,
      configKey: config.configKey.trim(),
      apiKey: config.apiKey,
      apiKeyHeader,
      skipTlsVerify: config.skipTlsVerify,
    };
  };

  const testEmailConfig = async () => {
    if (!isCurrentReader() || hasLoadError() || isLoading() || testingEmail()) return;
    setEmailTestResult(null);
    setTestingEmail(true);
    try {
      const draft = props.emailConfig();
      if (!draft.enabled) {
        throw new Error(ALERT_EMAIL_TEST_DISABLED_HINT);
      }
      const serverIssue = getAlertEmailServerIssue(draft.server, { required: true });
      if (serverIssue) {
        throw new Error(serverIssue.message);
      }
      const portIssue = getAlertEmailPortIssue(draft.port);
      if (portIssue) {
        throw new Error(portIssue);
      }
      const fromIssue = getAlertEmailFromIssue(draft.from, { required: true });
      if (fromIssue) {
        throw new Error(fromIssue);
      }
      const passwordIssue = getAlertEmailPasswordIssue(draft);
      if (passwordIssue) {
        throw new Error(passwordIssue);
      }
      const recipientsIssue = getAlertEmailRecipientsIssue(draft.to);
      if (recipientsIssue) {
        throw new Error(recipientsIssue.message);
      }

      const result = await NotificationsAPI.testNotification(
        {
          type: 'email',
          config: buildEmailConfigPayload(draft) as unknown as Record<string, unknown>,
        },
        requestOptions,
      );
      if (!isCurrentReader()) return;
      if (result.deliveryPaused) {
        const pausedMessage = getAlertDestinationsTestPausedWarning();
        setEmailTestResult({ status: 'paused', message: pausedMessage });
        notificationStore.warning(pausedMessage);
      } else {
        const successMessage = getAlertDestinationsEmailTestSuccess();
        setEmailTestResult({ status: 'success', message: successMessage });
        notificationStore.success(successMessage);
      }
    } catch (error) {
      if (!isCurrentReader()) return;
      logger.error(getAlertDestinationsEmailTestFailure(), error);
      const message =
        error instanceof Error ? error.message : getAlertDestinationsEmailTestFailure();
      const detail = (error as Error & { detail?: string })?.detail;
      const failureClass = (error as Error & { failureClass?: string })?.failureClass;
      setEmailTestResult(createAlertDestinationTestErrorResult(message, detail, failureClass));
      showErrorWithDetail(message, detail);
    } finally {
      if (isCurrentReader()) setTestingEmail(false);
    }
  };

  const testApprise = async () => {
    if (!isCurrentReader() || hasLoadError() || isLoading() || testingApprise()) return;
    setAppriseTestResult(null);
    setTestingApprise(true);
    try {
      const config = buildAppriseRequestConfig();

      if (!config.enabled) {
        throw new Error(getAlertDestinationsAppriseValidationError('disabled'));
      }

      const targets = (config.targets || []).filter((target) => !target.startsWith('-'));
      if (config.mode === 'cli' && targets.length === 0) {
        throw new Error(getAlertDestinationsAppriseValidationError('missingTargets'));
      }
      if (config.mode === 'http' && !config.serverUrl) {
        throw new Error(getAlertDestinationsAppriseValidationError('missingServerUrl'));
      }
      if (config.mode === 'http') {
        const serverUrlIssue = getAlertDestinationsAppriseServerUrlIssue(config.serverUrl || '', {
          required: true,
        });
        if (serverUrlIssue) {
          throw new Error(serverUrlIssue.message);
        }
        const apiKeyIssue = getAlertDestinationsAppriseApiKeyIssue(appriseState());
        if (apiKeyIssue) {
          throw new Error(apiKeyIssue);
        }
      }

      const result = await NotificationsAPI.testNotification(
        {
          type: 'apprise',
          config,
        },
        requestOptions,
      );
      if (!isCurrentReader()) return;
      if (result.deliveryPaused) {
        const pausedMessage = getAlertDestinationsTestPausedWarning();
        setAppriseTestResult({ status: 'paused', message: pausedMessage });
        notificationStore.warning(pausedMessage);
      } else {
        const successMessage = getAlertDestinationsAppriseTestSuccess();
        setAppriseTestResult({ status: 'success', message: successMessage });
        notificationStore.success(successMessage);
      }
    } catch (error) {
      if (!isCurrentReader()) return;
      logger.error(getAlertDestinationsAppriseTestFailure(), error);
      const message =
        error instanceof Error ? error.message : getAlertDestinationsAppriseTestFailure();
      const detail = (error as Error & { detail?: string })?.detail;
      const failureClass = (error as Error & { failureClass?: string })?.failureClass;
      setAppriseTestResult(createAlertDestinationTestErrorResult(message, detail, failureClass));
      showErrorWithDetail(message, detail);
    } finally {
      if (isCurrentReader()) setTestingApprise(false);
    }
  };

  const handleRetry = () => {
    if (!isCurrentReader()) return;
    setEmailTestResult(null);
    setAppriseTestResult(null);
    props.onRetryLoad();
    if (props.webhooks === undefined) {
      void webhookState.loadWebhooks();
    }
    void loadDeliveryHealth();
    void loadDeliveryLog();
  };

  onMount(() => {
    void loadDeliveryHealth();
    void loadDeliveryLog();
  });

  return {
    appriseState,
    appriseTestResult,
    clearAppriseTestResult,
    clearEmailTestResult,
    queueActionFeedback,
    clearQueueActionFeedback,
    deliveryHealth,
    deliveryHealthUnavailable,
    deliveryLog,
    deliveryLogUnavailable,
    deliveryNeedsAttention,
    emailTestResult,
    heldEvents,
    heldEventsUnavailable,
    refreshingHeldEvents,
    dismissTerminalFailures,
    dismissingTerminalFailures,
    handleRetry,
    hasLoadError,
    isLoading,
    loadDeliveryHealth,
    loadDeliveryLog,
    markAppriseTestResultEdited,
    markEmailTestResultEdited,
    refreshingDeliveryHealth,
    refreshingDeliveryLog,
    retryTerminalFailures,
    retryingTerminalFailures,
    testApprise,
    testEmailConfig,
    testingApprise,
    testingEmail,
    updateApprise,
    ...webhookState,
  };
}
