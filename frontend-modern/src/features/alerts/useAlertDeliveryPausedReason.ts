import { createMemo, onCleanup, type Accessor } from 'solid-js';

import { useAlertsActivation } from '@/stores/alertsActivation';
import { eventBus } from '@/stores/events';
import { notificationStore } from '@/stores/notifications';
import { presentationPolicyIsReadOnly } from '@/stores/sessionPresentationPolicy';
import { sessionCanWriteAlertPolicy } from '@/stores/sessionSettingsCapabilities';
import {
  getAlertActivationFailure,
  getAlertActivationSuccess,
  getAlertDeactivationFailure,
  getAlertDeactivationSuccess,
} from '@/utils/alertActivationPresentation';
import type { AlertDestinationsDeliveryPausedReason } from '@/utils/alertDestinationsPresentation';
import { getOrgID } from '@/utils/apiClient';
import { logger } from '@/utils/logger';

interface AlertDeliveryPausedState {
  pausedReason: Accessor<AlertDestinationsDeliveryPausedReason | null>;
  deliveryEnabled: Accessor<boolean | null>;
  activating: Accessor<boolean>;
  activate: () => Promise<void>;
}

// Shared delivery toggle for the Overview header switch and the paused-delivery
// banner so both report success/failure and suppress stale workspace toasts.
export function useAlertDeliveryToggle(canToggle: () => boolean = () => true) {
  const alertsActivation = useAlertsActivation();
  let workspaceRevision = 0;
  let disposed = false;
  const unsubscribe = eventBus.on('org_switched', () => {
    workspaceRevision += 1;
  });
  onCleanup(() => {
    disposed = true;
    unsubscribe();
  });

  return async (enable: boolean): Promise<void> => {
    if (
      alertsActivation.isLoading?.() ||
      alertsActivation.isWritingActivation?.() ||
      !canToggle()
    ) {
      return;
    }
    const revision = workspaceRevision;
    const orgID = getOrgID();
    const ownsFeedback = () =>
      !disposed && workspaceRevision === revision && getOrgID() === orgID && canToggle();
    const failure = enable ? getAlertActivationFailure : getAlertDeactivationFailure;
    try {
      const success = await (enable ? alertsActivation.activate() : alertsActivation.deactivate());
      if (!ownsFeedback()) return;
      if (success) {
        notificationStore.success(
          (enable ? getAlertActivationSuccess : getAlertDeactivationSuccess)(),
        );
      } else {
        notificationStore.error(failure());
      }
    } catch (error) {
      if (!ownsFeedback()) return;
      logger.error('Failed to change alert notification delivery', error);
      notificationStore.error(failure());
    }
  };
}

// Why live alerts are not reaching any destination, or null when delivery is
// on. Shared by the overview and the notifications tab so both surfaces name
// the same gate in the same words.
export function useAlertDeliveryPausedReason(): AlertDeliveryPausedState {
  const alertsActivation = useAlertsActivation();
  const setDeliveryEnabled = useAlertDeliveryToggle(
    () => !presentationPolicyIsReadOnly() && sessionCanWriteAlertPolicy(),
  );

  // Loading the policy is different from a confirmed pause. Test responses
  // and the banner must observe the same transition when delivery resumes.
  const deliveryEnabled = createMemo(() =>
    alertsActivation.config() && alertsActivation.activationState() !== null
      ? alertsActivation.notificationDeliveryEnabled()
      : null,
  );
  const pausedReason = createMemo<AlertDestinationsDeliveryPausedReason | null>(() => {
    if (deliveryEnabled() !== false) return null;
    if (!alertsActivation.detectionEnabled()) {
      return 'detection_off';
    }
    // Pending covers a fresh install and someone switching delivery off; the
    // config cannot tell which (an import can carry another install's
    // activation time), so the banner only says delivery is off.
    return alertsActivation.activationState() === 'snoozed' ? 'snoozed' : 'not_activated';
  });

  const activate = async () => {
    await setDeliveryEnabled(true);
  };

  return {
    pausedReason,
    deliveryEnabled,
    activating: alertsActivation.isWritingActivation,
    activate,
  };
}
