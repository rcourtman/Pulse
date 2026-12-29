import {
  createEffect,
  createMemo,
  createSignal,
  onCleanup,
  onMount,
  type Accessor,
} from 'solid-js';

import { NotificationsAPI, type AppriseConfig, type Webhook } from '@/api/notifications';
import type { Setter } from 'solid-js';
import { logger } from '@/utils/logger';
import { getOrgID } from '@/utils/apiClient';
import {
  beginAlertDestinationTest,
  clampAppriseTimeoutSeconds,
  getAlertDestinationsAppriseApiKeyIssue,
  getAlertDestinationsAppriseServerUrlIssue,
  getAlertDestinationsAppriseTestFailure,
  getAlertDestinationsAppriseValidationError,
  getAlertDestinationsEmailTestFailure,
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

export function useAlertDestinationsTabState(
  props: AlertDestinationsTabStateProps,
  deliveryEnabled?: Accessor<boolean | null>,
) {
  const org = getOrgID() || 'default';
  const requestOptions = { expectedOrgID: org, retry: false } as const;
  let disposed = false;
  onCleanup(() => {
    disposed = true;
  });
  const isCurrentReader = () => !disposed && (getOrgID() || 'default') === org;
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
    deliveryEnabled,
  });

  const isLoading = createMemo(
    () => props.isLoadingDestinations() || webhookState.isLoadingWebhooks() || props.isRetrying(),
  );
  const hasLoadError = createMemo(() => props.configLoadError() || webhookState.webhookLoadError());
  const appriseState = createMemo(() => props.appriseConfig());

  const updateApprise = (partial: Partial<UIAppriseConfig>) => {
    apprise.edited();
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

  function destinationTest(
    type: 'email' | 'apprise',
    buildConfig: () => AppriseConfig | Record<string, unknown>,
    failure: () => string,
  ) {
    const [testing, setTesting] = createSignal(false);
    const [result, setResult] = createSignal<AlertDestinationTestResult | null>(null);
    let pending: ReturnType<typeof beginAlertDestinationTest> | null = null;
    const edited = () => {
      pending?.edit();
      setResult(markAlertDestinationTestResultEdited);
    };
    const clear = () => {
      pending = null;
      setResult(null);
    };
    const test = async () => {
      if (!isCurrentReader() || hasLoadError() || isLoading() || testing()) return;
      clear();
      const active = beginAlertDestinationTest(type, deliveryEnabled);
      pending = active;
      setTesting(true);
      try {
        const response = await NotificationsAPI.testNotification(
          { type, config: buildConfig() },
          requestOptions,
        );
        if (!isCurrentReader() || pending !== active) return;
        setResult(active.sent(response.deliveryPaused));
      } catch (error) {
        if (!isCurrentReader() || pending !== active) return;
        logger.error(failure(), error);
        setResult(active.failed(error, failure()));
      } finally {
        if (pending === active) pending = null;
        if (isCurrentReader()) setTesting(false);
      }
    };
    return { test, testing, result, edited, clear };
  }

  const email = destinationTest(
    'email',
    () => {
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

      return buildEmailConfigPayload(draft) as unknown as Record<string, unknown>;
    },
    getAlertDestinationsEmailTestFailure,
  );

  const apprise = destinationTest(
    'apprise',
    () => {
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

      return config;
    },
    getAlertDestinationsAppriseTestFailure,
  );

  createEffect(() => {
    if (props.isLoadingDestinations() || props.isRetrying() || Boolean(props.configLoadError())) {
      email.clear();
      apprise.clear();
    }
  });

  const handleRetry = () => {
    if (!isCurrentReader()) return;
    email.clear();
    apprise.clear();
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
    appriseTestResult: apprise.result,
    clearAppriseTestResult: apprise.clear,
    clearEmailTestResult: email.clear,
    queueActionFeedback,
    clearQueueActionFeedback,
    deliveryHealth,
    deliveryHealthUnavailable,
    deliveryLog,
    deliveryLogUnavailable,
    deliveryNeedsAttention,
    emailTestResult: email.result,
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
    markAppriseTestResultEdited: apprise.edited,
    markEmailTestResultEdited: email.edited,
    refreshingDeliveryHealth,
    refreshingDeliveryLog,
    retryTerminalFailures,
    retryingTerminalFailures,
    testApprise: apprise.test,
    testEmailConfig: email.test,
    testingApprise: apprise.testing,
    testingEmail: email.testing,
    updateApprise,
    ...webhookState,
  };
}
