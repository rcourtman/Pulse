import { createEffect, createSignal, on, Show } from 'solid-js';
import { useLocation } from '@solidjs/router';
import { hasFeature } from '@/stores/license';
import { sessionCanReadRelaySettings } from '@/stores/sessionSettingsCapabilities';
import { AlertAppriseDestinationsSection } from '../AlertAppriseDestinationsSection';
import { AlertDeadManDestinationSection } from '../AlertDeadManDestinationSection';
import { AlertDeliveryHealthCard } from '../AlertDeliveryHealthCard';
import { AlertDeliveryLogCard } from '../AlertDeliveryLogCard';
import { AlertDeliveryPausedCard } from '../AlertDeliveryPausedCard';
import { AlertDeliveryRehearsal } from '../AlertDeliveryRehearsal';
import { AlertDestinationsLoadErrorCard } from '../AlertDestinationsLoadErrorCard';
import { AlertDestinationsLoadingState } from '../AlertDestinationsLoadingState';
import { AlertEmailDestinationsSection } from '../AlertEmailDestinationsSection';
import { AlertPushDestinationsSection } from '../AlertPushDestinationsSection';
import { AlertQueueActionFeedback } from '../AlertQueueActionFeedback';
import { AlertWebhookDestinationsSection } from '../AlertWebhookDestinationsSection';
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
  const state = useAlertDestinationsTabState(props);
  const [selectedFailureClass, setSelectedFailureClass] = createSignal<string | null>(null);
  createEffect(() => {
    if (state.isLoading() || state.hasLoadError()) return;
    const hash = location?.hash?.replace(/^#/, '') || '';
    if (!hash) return;
    queueMicrotask(() => {
      const target = document.getElementById(hash);
      if (target?.isConnected) {
        target.scrollIntoView?.({ block: 'start' });
      }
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
  // Destinations configured here are inert while delivery is gated off, so the
  // pause has to be visible on this surface rather than only on the overview.
  const deliveryPaused = useAlertDeliveryPausedReason();
  const deliveryLog = () => (
    <AlertDeliveryLogCard
      log={state.deliveryLog()}
      unavailable={state.deliveryLogUnavailable()}
      refreshing={state.refreshingDeliveryLog()}
      onRefresh={() => void state.loadDeliveryLog()}
      webhooks={state.hasLoadError() ? [] : state.webhooks()}
      heldEvents={state.heldEvents()}
      heldEventsUnavailable={state.heldEventsUnavailable()}
      refreshingHeldEvents={state.refreshingHeldEvents()}
      selectedFailureClass={selectedFailureClass()}
      onSelectFailureClass={setSelectedFailureClass}
    />
  );

  return (
    <div class="flex w-full max-w-full flex-col gap-6 md:gap-8">
      <Show when={!state.isLoading()} fallback={<AlertDestinationsLoadingState />}>
        <Show when={deliveryPaused.pausedReason()}>
          {(reason) => (
            <AlertDeliveryPausedCard
              reason={reason()}
              activating={deliveryPaused.activating()}
              onActivate={() => void deliveryPaused.activate()}
            />
          )}
        </Show>

        <AlertQueueActionFeedback
          message={state.queueActionFeedback()}
          onClear={state.clearQueueActionFeedback}
        />
        <Show when={state.deliveryNeedsAttention()}>
          <AlertDeliveryHealthCard
            health={state.deliveryHealth()?.queue ?? null}
            unavailable={state.deliveryHealthUnavailable()}
            refreshing={state.refreshingDeliveryHealth()}
            onRefresh={() => void state.loadDeliveryHealth()}
            retryingFailures={state.retryingTerminalFailures()}
            dismissingFailures={state.dismissingTerminalFailures()}
            onRetryFailures={() => void state.retryTerminalFailures()}
            onDismissFailures={() => void state.dismissTerminalFailures()}
            selectedFailureClass={selectedFailureClass()}
            onSelectFailureClass={setSelectedFailureClass}
          />
          {/* Degraded delivery keeps its evidence beside the recovery controls. */}
          {deliveryLog()}
        </Show>

        <Show when={state.hasLoadError()}>
          <AlertDestinationsLoadErrorCard
            error={props.configLoadError() || state.webhookLoadError() || ''}
            isRetrying={props.isRetrying()}
            onRetry={state.handleRetry}
          />
        </Show>

        {/*
          Unless delivery is degraded, destinations lead: "where do my alerts
          go" is the page's job. Webhooks (Discord, Telegram, ntfy, Gotify,
          Teams, Slack) come first because they are what most installs use, and
          delivery activity follows the destinations.
        */}
        <Show when={!state.hasLoadError()}>
          <AlertWebhookDestinationsSection
            webhooks={state.webhooks()}
            addWebhook={state.addWebhook}
            updateWebhook={state.updateWebhook}
            deleteWebhook={state.deleteWebhook}
            testWebhook={state.testWebhook}
            testingWebhook={state.testingWebhook()}
          />

          <AlertEmailDestinationsSection
            config={props.emailConfig()}
            setConfig={props.setEmailConfig}
            setHasUnsavedChanges={props.setHasUnsavedChanges}
            onTest={state.testEmailConfig}
            testing={state.testingEmail()}
          />

          <AlertAppriseDestinationsSection
            config={state.appriseState()}
            updateApprise={state.updateApprise}
            setHasUnsavedChanges={props.setHasUnsavedChanges}
            onTest={state.testApprise}
            testing={state.testingApprise()}
          />
        </Show>

        <Show when={!state.hasLoadError()}>
          <AlertDeliveryRehearsal
            hasUnsavedChanges={props.hasUnsavedChanges}
            requestedRehearsalID={props.requestedRehearsalID}
          />
        </Show>
        <Show when={!state.deliveryNeedsAttention()}>{deliveryLog()}</Show>

        <Show when={!state.hasLoadError()}>
          <AlertDeadManDestinationSection
            pingUrl={props.deadManPingUrl}
            setPingUrl={props.setDeadManPingUrl}
            setHasUnsavedChanges={props.setHasUnsavedChanges}
            savedConfigured={props.deadManSavedConfigured}
            statusRefreshVersion={props.deadManStatusRefreshVersion}
          />

          <AlertPushDestinationsSection
            relayLicensed={hasFeature('relay') && sessionCanReadRelaySettings()}
            minimumSeverity={props.pushMinimumSeverity()}
            onMinimumSeverityChange={(minimumSeverity) => {
              props.setPushMinimumSeverity(minimumSeverity);
              props.setHasUnsavedChanges(true);
            }}
          />
        </Show>
      </Show>
    </div>
  );
}

export default DestinationsTabContent;
