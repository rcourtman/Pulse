import { SettingsPanelStack } from '@/components/shared/SettingsPanelStack';
import { createEffect, createMemo, createSignal, on, Show } from 'solid-js';
import { useLocation } from '@solidjs/router';
import { hasFeature } from '@/stores/license';
import { sessionCanWriteSettings } from '@/stores/sessionCapabilities';
import { presentationPolicyIsReadOnly } from '@/stores/sessionPresentationPolicy';
import {
  sessionCanAccessAlertDestinations,
  sessionCanReadRelaySettings,
  sessionCanWriteAlertPolicy,
  sessionSettingsCapabilities,
} from '@/stores/sessionSettingsCapabilities';
import { AlertAppriseDestinationsSection } from '../AlertAppriseDestinationsSection';
import { AlertDeadManDestinationSection } from '../AlertDeadManDestinationSection';
import { AlertDeliveryHealthCard } from '../AlertDeliveryHealthCard';
import { AlertDeliveryLogCard, type DeliveryLogDestinationTarget } from '../AlertDeliveryLogCard';
import { AlertDeliveryPausedCard } from '../AlertDeliveryPausedCard';
import { AlertDeliveryRehearsal } from '../AlertDeliveryRehearsal';
import { AlertDestinationsLoadErrorCard } from '../AlertDestinationsLoadErrorCard';
import { AlertDestinationsLoadingState } from '../AlertDestinationsLoadingState';
import { AlertEmailDestinationsSection } from '../AlertEmailDestinationsSection';
import { AlertPushDestinationsSection } from '../AlertPushDestinationsSection';
import { AlertQueueActionFeedback } from '../AlertQueueActionFeedback';
import { AlertWebhookDestinationsSection } from '../AlertWebhookDestinationsSection';
import { DELIVERY_ACTIVITY_ID } from '../deliveryDiagnosisPresentation';
import { useAlertDeliveryPausedReason } from '../useAlertDeliveryPausedReason';
import { useAlertDestinationsTabState } from '../useAlertDestinationsTabState';
import type { DestinationsTabProps } from './DestinationsTab';

export function DestinationsTabContent(props: DestinationsTabProps) {
  let location: ReturnType<typeof useLocation> | undefined;
  try {
    location = useLocation();
  } catch {
    location = undefined;
  }
  // Destinations configured here are inert while delivery is gated off, so the
  // pause has to be visible on this surface rather than only on the overview.
  const deliveryPaused = useAlertDeliveryPausedReason();
  const state = useAlertDestinationsTabState(props, deliveryPaused.deliveryEnabled);
  const [selectedFailureClass, setSelectedFailureClass] = createSignal<string | null>(null);
  const [revealEmailRequest, setRevealEmailRequest] = createSignal(0);
  const [revealAppriseRequest, setRevealAppriseRequest] = createSignal(0);
  const section = () => location?.hash?.replace(/^#/, '');
  const reviewingActivity = () => section() === DELIVERY_ACTIVITY_ID;
  // Initially a warning brings delivery above settings. Once someone is
  // working here, keep the log and recovery controls on the same side of
  // the editors so a delayed status cannot move their field off screen.
  const [pinnedOrder, setPinnedOrder] = createSignal<boolean>();
  const deliveryBeforeSettings = createMemo(
    () => reviewingActivity() || (pinnedOrder() ?? state.deliveryNeedsAttention()),
  );
  const keepOrder = () => {
    if (!reviewingActivity()) setPinnedOrder(deliveryBeforeSettings());
  };
  createEffect(() => {
    const id = section();
    if (!id || state.isLoading()) return;
    if (id !== DELIVERY_ACTIVITY_ID && state.hasLoadError()) return;
    queueMicrotask(() => {
      if (section() !== id) return;
      const target = document.getElementById(id);
      if (!target?.isConnected) return;
      target.scrollIntoView?.({ block: 'start' });
      if (id === DELIVERY_ACTIVITY_ID) target.focus({ preventScroll: true });
      else keepOrder();
    });
  });
  createEffect(
    on(
      [state.deliveryNeedsAttention, state.deliveryHealthUnavailable],
      ([needsAttention, unavailable], previous) => {
        if (previous && ((previous[0] && !needsAttention) || (!previous[1] && unavailable))) {
          setSelectedFailureClass(null);
        }
      },
    ),
  );
  // Only a confirmed change to live delivery supersedes the pause warning.
  // A rejected activation must leave it, and other test results, intact.
  createEffect(
    on(deliveryPaused.deliveryEnabled, (enabled, wasEnabled) => {
      if (!enabled || wasEnabled !== false) return;
      if (state.emailTestResult()?.status === 'paused') state.clearEmailTestResult();
      if (state.appriseTestResult()?.status === 'paused') state.clearAppriseTestResult();
      for (const [id, result] of Object.entries(state.webhookTestResults())) {
        if (result.status === 'paused') state.clearWebhookTestResult(id);
      }
    }),
  );
  // Mirrors RequireOrgManager + settings:write on /api/notifications/{webhooks,email,apprise,test,rehearsals}.
  const canWriteDestinations = () =>
    !presentationPolicyIsReadOnly() &&
    sessionCanAccessAlertDestinations() &&
    sessionCanWriteSettings();
  // Mirrors requireAlertPolicyManager + monitoring:write on PUT /api/alerts/deadman/config.
  const canWriteDeadMan = () => !presentationPolicyIsReadOnly() && sessionCanWriteAlertPolicy();
  // Mirrors RequireAdmin + settings:write on PUT /api/settings/relay.
  const canWritePush = () =>
    !presentationPolicyIsReadOnly() &&
    sessionCanWriteSettings() &&
    (sessionSettingsCapabilities() === null || sessionCanReadRelaySettings());
  const scopeNotice = () => {
    const canDest = canWriteDestinations();
    const canWatchdog = canWriteDeadMan();
    if (canDest && canWatchdog) return null;
    if (!canDest && !canWatchdog) {
      return 'Read only. Ask an administrator to change destinations, run tests or edit the watchdog.';
    }
    if (!canDest) {
      return 'You can update the external watchdog. Ask an administrator to change destinations or run tests.';
    }
    return 'Ask an administrator to change the external watchdog.';
  };
  const jumpToDestination = (target: DeliveryLogDestinationTarget) => {
    if (target.type === 'email') setRevealEmailRequest((count) => count + 1);
    else if (target.type === 'apprise') setRevealAppriseRequest((count) => count + 1);
    let destinationEl: HTMLElement | null = null;
    if (target.type === 'webhook' && target.webhookId) {
      const candidates = document.querySelectorAll<HTMLElement>('[data-webhook-id]');
      for (const candidate of candidates) {
        if (candidate.dataset.webhookId === target.webhookId) {
          destinationEl = candidate;
          break;
        }
      }
    }
    if (!destinationEl) {
      destinationEl = document.getElementById(target.sectionId);
    }
    if (!destinationEl?.isConnected) return;
    const prefersReducedMotion =
      typeof window !== 'undefined' &&
      window.matchMedia?.('(prefers-reduced-motion: reduce)')?.matches;
    destinationEl.scrollIntoView?.({
      behavior: prefersReducedMotion ? 'auto' : 'smooth',
      block: 'start',
    });
    if (!destinationEl.hasAttribute('tabindex')) {
      destinationEl.setAttribute('tabindex', '-1');
    }
    destinationEl.focus?.({ preventScroll: true });
  };
  const deliveryLog = () => (
    <AlertDeliveryLogCard
      log={state.deliveryLog()}
      unavailable={state.deliveryLogUnavailable()}
      refreshing={state.refreshingDeliveryLog()}
      refreshingHealth={state.refreshingDeliveryHealth()}
      refreshDisabled={state.retryingTerminalFailures() || state.dismissingTerminalFailures()}
      onRefresh={() => {
        void state.loadDeliveryHealth();
        void state.loadDeliveryLog();
      }}
      webhooks={state.hasLoadError() ? [] : state.webhooks()}
      heldEvents={state.heldEvents()}
      heldEventsUnavailable={state.heldEventsUnavailable()}
      refreshingHeldEvents={state.refreshingHeldEvents()}
      selectedFailureClass={selectedFailureClass()}
      onSelectFailureClass={setSelectedFailureClass}
      destinationsAvailable={!state.hasLoadError()}
      emailEnabled={props.emailConfig().enabled}
      appriseEnabled={state.appriseState().enabled}
      showFailureCauseGuidance={!state.deliveryNeedsAttention()}
      prioritizeFailures={reviewingActivity() || state.deliveryNeedsAttention()}
      onJumpToDestination={jumpToDestination}
    />
  );

  const deliveryStatus = () => (
    <>
      <AlertQueueActionFeedback
        message={state.queueActionFeedback()}
        onClear={state.clearQueueActionFeedback}
      />
      <Show when={state.deliveryNeedsAttention()}>
        <AlertDeliveryHealthCard
          health={state.deliveryHealth()?.queue ?? null}
          unavailable={state.deliveryHealthUnavailable()}
          refreshing={state.refreshingDeliveryHealth()}
          showRefresh={false}
          onRefresh={() => void state.loadDeliveryHealth()}
          retryingFailures={state.retryingTerminalFailures()}
          dismissingFailures={state.dismissingTerminalFailures()}
          onRetryFailures={() => void state.retryTerminalFailures()}
          onDismissFailures={() => void state.dismissTerminalFailures()}
          selectedFailureClass={selectedFailureClass()}
          onSelectFailureClass={setSelectedFailureClass}
        />
      </Show>
      <Show when={!reviewingActivity()}>{deliveryLog()}</Show>
    </>
  );

  return (
    <Show when={!state.isLoading()} fallback={<AlertDestinationsLoadingState />}>
      <div class="flex w-full max-w-full flex-col gap-6 md:gap-8" onFocusIn={keepOrder}>
        {/* On a review link, a late warning must not push the first fix off a phone screen. */}
        <Show when={reviewingActivity()}>{deliveryLog()}</Show>
        <Show when={deliveryPaused.pausedReason()}>
          {(reason) => (
            <AlertDeliveryPausedCard
              reason={reason()}
              activating={deliveryPaused.activating()}
              onActivate={() => void deliveryPaused.activate()}
            />
          )}
        </Show>

        <Show when={deliveryBeforeSettings()}>{deliveryStatus()}</Show>

        <Show when={state.hasLoadError()}>
          <AlertDestinationsLoadErrorCard
            error={props.configLoadError() || state.webhookLoadError() || ''}
            isRetrying={props.isRetrying()}
            onRetry={state.handleRetry}
          />
        </Show>

        {/*
          On a normal visit, settings answer "where do my alerts go?"
          Webhooks come first because they are what most installs use.
        */}
        <Show when={!state.hasLoadError()}>
          <Show when={scopeNotice()}>
            {(notice) => (
              <div
                role="status"
                data-testid="alerts-destinations-readonly-notice"
                class="rounded-md border border-border bg-surface-alt px-3.5 py-2.5 text-xs leading-5 text-muted"
              >
                {notice()}
                <details class="mt-1">
                  <summary class="min-h-11 w-fit cursor-pointer rounded-xs py-3 text-blue-700 hover:underline focus-visible:outline-hidden focus-visible:ring-2 focus-visible:ring-blue-500 sm:min-h-0 sm:py-1 dark:text-blue-300">
                    Required permissions
                  </summary>
                  <Show when={!canWriteDestinations()}>
                    <p>
                      Destination changes, tests and rehearsals require <code>settings:write</code>.
                    </p>
                  </Show>
                  <Show when={!canWriteDeadMan()}>
                    <p>
                      Watchdog changes require <code>monitoring:write</code>.
                    </p>
                  </Show>
                </details>
              </div>
            )}
          </Show>
          <SettingsPanelStack>
            <AlertWebhookDestinationsSection
              webhooks={state.webhooks()}
              addWebhook={state.addWebhook}
              updateWebhook={state.updateWebhook}
              deleteWebhook={state.deleteWebhook}
              testWebhook={state.testWebhook}
              testingWebhook={state.testingWebhook()}
              testResults={state.webhookTestResults()}
              onDismissTestResult={state.clearWebhookTestResult}
              onWebhookDraftEdited={state.markWebhookTestResultEdited}
              canWrite={canWriteDestinations()}
            />

            <AlertEmailDestinationsSection
              config={props.emailConfig()}
              setConfig={(nextConfig) => {
                state.markEmailTestResultEdited();
                props.setEmailConfig(nextConfig);
              }}
              setHasUnsavedChanges={props.setHasUnsavedChanges}
              onTest={state.testEmailConfig}
              testing={state.testingEmail()}
              testResult={state.emailTestResult()}
              onDismissTestResult={state.clearEmailTestResult}
              canWrite={canWriteDestinations()}
              revealRequest={revealEmailRequest()}
            />

            <AlertAppriseDestinationsSection
              config={state.appriseState()}
              updateApprise={state.updateApprise}
              setHasUnsavedChanges={props.setHasUnsavedChanges}
              onTest={state.testApprise}
              testing={state.testingApprise()}
              testResult={state.appriseTestResult()}
              onDismissTestResult={state.clearAppriseTestResult}
              canWrite={canWriteDestinations()}
              revealRequest={revealAppriseRequest()}
            />
          </SettingsPanelStack>
        </Show>

        <Show when={!state.hasLoadError()}>
          <AlertDeliveryRehearsal
            hasUnsavedChanges={props.hasUnsavedChanges}
            requestedRehearsalID={props.requestedRehearsalID}
            canWrite={canWriteDestinations()}
            webhooks={state.hasLoadError() ? [] : state.webhooks()}
            destinationsAvailable={!state.hasLoadError()}
            emailEnabled={props.emailConfig().enabled}
            appriseEnabled={state.appriseState().enabled}
            onJumpToDestination={jumpToDestination}
          />
        </Show>
        <Show when={!deliveryBeforeSettings()}>{deliveryStatus()}</Show>

        <Show when={!state.hasLoadError()}>
          <AlertDeadManDestinationSection
            pingUrl={props.deadManPingUrl}
            setPingUrl={props.setDeadManPingUrl}
            setHasUnsavedChanges={props.setHasUnsavedChanges}
            savedConfigured={props.deadManSavedConfigured}
            statusRefreshVersion={props.deadManStatusRefreshVersion}
            canWrite={canWriteDeadMan()}
          />

          <AlertPushDestinationsSection
            relayLicensed={hasFeature('relay') && sessionCanReadRelaySettings()}
            minimumSeverity={props.pushMinimumSeverity()}
            canWrite={canWritePush()}
            onMinimumSeverityChange={(minimumSeverity) => {
              props.setPushMinimumSeverity(minimumSeverity);
              props.setHasUnsavedChanges(true);
            }}
          />
        </Show>
      </div>
    </Show>
  );
}

export default DestinationsTabContent;
