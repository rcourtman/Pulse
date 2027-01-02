import { AlertQueueActionFeedback } from './AlertQueueActionFeedback';
import { createSignal, onCleanup, createEffect, on, Show } from 'solid-js';
import { useLocation } from '@solidjs/router';

import type { AlertAcknowledgementRequests } from '@/stores/alertAcknowledgementRequests';
import { useAlertsActivation } from '@/stores/alertsActivation';
import { sessionCanReadNotificationHealth } from '@/stores/sessionSettingsCapabilities';
import type { Alert } from '@/types/api';

import { AlertDeliveryHealthCard } from './AlertDeliveryHealthCard';
import { AlertDeliveryPausedCard } from './AlertDeliveryPausedCard';
import { AlertNoDestinationsCard } from './AlertNoDestinationsCard';
import { AlertOverviewActiveAlertsSection } from './AlertOverviewActiveAlertsSection';
import {
  NOTIFICATION_SETUP_PATH,
  canSetUpNotifications,
  notificationSetupRequested,
} from './notificationSetup/notificationSetupModel';
import { DELIVERY_ACTIVITY_URL } from './deliveryDiagnosisPresentation';
import { preferredScrollBehavior } from '@/utils/scrollBehavior';
import type { Override } from './types';
import { useAlertDeliveryPausedReason } from './useAlertDeliveryPausedReason';
import { useAlertIncidentTimelineState } from './useAlertIncidentTimelineState';
import { useAlertOverviewState } from './useAlertOverviewState';
import { useNotificationDeliveryHealth } from './useNotificationDeliveryHealth';
import { createLocalStorageBooleanSignal } from '@/utils/localStorage';

const ALERTS_NO_DESTINATIONS_DISMISSED_KEY = 'pulseAlertsNoDestinationsDismissed';

export function OverviewTab(props: {
  overrides: Override[];
  activeAlerts: Record<string, Alert>;
  updateAlert: (alertIdentifier: string, updates: Partial<Alert>) => void;
  acknowledgementRequests: AlertAcknowledgementRequests;
  showQuickTip: () => boolean;
  dismissQuickTip: () => void;
  showAcknowledged: () => boolean;
  setShowAcknowledged: (value: boolean) => void;
  alertsDisabled: () => boolean;
}) {
  const location = useLocation();
  let hashScrollRafId: number | undefined;
  const [lastHashScrolled, setLastHashScrolled] = createSignal<string | null>(null);
  const overviewState = useAlertOverviewState({
    activeAlerts: () => props.activeAlerts,
    overrides: () => props.overrides,
    showAcknowledged: props.showAcknowledged,
    updateAlert: props.updateAlert,
    acknowledgementRequests: props.acknowledgementRequests,
  });
  const timelineState = useAlertIncidentTimelineState();
  // A destination that stopped delivering is invisible by nature: the failure
  // is the channel that would have reported it. Surface it on the tab people
  // actually open, not only on the destinations config tab.
  const deliveryHealthState = useNotificationDeliveryHealth();
  // Delivery being off applies to every alert at once, so it is said once here
  // rather than on each card.
  const deliveryPaused = useAlertDeliveryPausedReason();
  const alertsActivation = useAlertsActivation();
  // No pause banner can also mean the config has not confirmed activation.
  // The setup hint needs a positive read, not the store's legacy default.
  const deliveryConfirmedActive = () => {
    const config = alertsActivation.config();
    return config?.enabled === true && config.activationState === 'active';
  };
  const [noDestinationsDismissed, setNoDestinationsDismissed] = createLocalStorageBooleanSignal(
    ALERTS_NO_DESTINATIONS_DISMISSED_KEY,
    false,
  );
  const canReadDeliveryHealth = () => sessionCanReadNotificationHealth();
  const showDeliveryWarning = () =>
    canReadDeliveryHealth() && deliveryHealthState.deliveryNeedsAttention();
  createEffect(() => {
    if (!canReadDeliveryHealth()) return;
    void deliveryHealthState.loadDeliveryHealth();
  });
  // The setup steps can add the first destination, and turning delivery on or
  // off changes every card's delivery diagnosis, so refresh when either shifts.
  createEffect(
    on(
      [() => notificationSetupRequested(location.search), deliveryPaused.pausedReason],
      (now, before) => {
        if (before?.[0] && canReadDeliveryHealth()) {
          void deliveryHealthState.loadDeliveryHealth();
        }
        if (before && (now[1] !== before[1] || before[0])) {
          void overviewState.refreshDeliveryDiagnoses();
        }
      },
    ),
  );
  // With nowhere to send, turning delivery on tells nobody, so setup comes first.
  const setupNeeded = () =>
    canSetUpNotifications() &&
    canReadDeliveryHealth() &&
    deliveryPaused.pausedReason() !== 'detection_off' &&
    deliveryHealthState.hasNoEnabledDestinations();

  const scrollToAlertHash = () => {
    const hash = location.hash;
    if (!hash || !hash.startsWith('#alert-')) {
      setLastHashScrolled(null);
      return;
    }
    if (hash === lastHashScrolled()) {
      return;
    }
    const target = document.getElementById(hash.slice(1));
    if (!target) {
      return;
    }
    target.scrollIntoView({ behavior: preferredScrollBehavior(), block: 'start' });
    setLastHashScrolled(hash);
  };

  createEffect(() => {
    location.hash;
    overviewState.filteredAlerts().length;
    props.showAcknowledged();
    if (hashScrollRafId !== undefined) {
      cancelAnimationFrame(hashScrollRafId);
    }
    hashScrollRafId = requestAnimationFrame(() => {
      hashScrollRafId = undefined;
      scrollToAlertHash();
    });
  });

  onCleanup(() => {
    if (hashScrollRafId !== undefined) {
      cancelAnimationFrame(hashScrollRafId);
      hashScrollRafId = undefined;
    }
  });

  return (
    <div class="space-y-4 sm:space-y-6">
      <AlertQueueActionFeedback
        message={deliveryHealthState.queueActionFeedback()}
        onClear={deliveryHealthState.clearQueueActionFeedback}
      />
      <Show when={showDeliveryWarning()}>
        <AlertDeliveryHealthCard
          health={deliveryHealthState.deliveryHealth()?.queue ?? null}
          unavailable={deliveryHealthState.deliveryHealthUnavailable()}
          refreshing={deliveryHealthState.refreshingDeliveryHealth()}
          onRefresh={() => void deliveryHealthState.loadDeliveryHealth()}
          retryingFailures={deliveryHealthState.retryingTerminalFailures()}
          dismissingFailures={deliveryHealthState.dismissingTerminalFailures()}
          onRetryFailures={() => void deliveryHealthState.retryTerminalFailures()}
          onDismissFailures={() => void deliveryHealthState.dismissTerminalFailures()}
          detailsHref={DELIVERY_ACTIVITY_URL}
          detailLevel="summary"
          showRefresh={deliveryHealthState.deliveryHealthUnavailable()}
        />
      </Show>
      <Show when={deliveryPaused.pausedReason()}>
        {(reason) => (
          <AlertDeliveryPausedCard
            reason={reason()}
            surface="overview"
            setupHref={setupNeeded() ? NOTIFICATION_SETUP_PATH : '/alerts/notifications'}
            setupFirst={setupNeeded()}
            activating={deliveryPaused.activating()}
            onActivate={() => void deliveryPaused.activate()}
          />
        )}
      </Show>
      <Show
        when={
          canReadDeliveryHealth() &&
          deliveryConfirmedActive() &&
          deliveryHealthState.hasNoEnabledDestinations() &&
          !deliveryHealthState.deliveryNeedsAttention() &&
          !props.alertsDisabled() &&
          !noDestinationsDismissed()
        }
      >
        <AlertNoDestinationsCard
          setupHref={canSetUpNotifications() ? NOTIFICATION_SETUP_PATH : '/alerts/notifications'}
          onDismiss={() => setNoDestinationsDismissed(true)}
        />
      </Show>
      <AlertOverviewActiveAlertsSection
        state={overviewState}
        timelineState={timelineState}
        activeAlerts={props.activeAlerts}
        alertsDisabled={props.alertsDisabled()}
        showAcknowledged={props.showAcknowledged()}
        setShowAcknowledged={props.setShowAcknowledged}
        deliveryPausedGlobally={deliveryPaused.pausedReason() !== null}
        deliveryWarningVisible={
          showDeliveryWarning() &&
          !deliveryHealthState.deliveryHealthUnavailable() &&
          deliveryHealthState.deliveryHealth()?.queue.status === 'degraded'
        }
      />
    </div>
  );
}
