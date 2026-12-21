import { Show, createUniqueId } from 'solid-js';

import { formHelpText } from '@/components/shared/Form';
import { FormSelect } from '@/components/shared/FormSelect';
import { SettingsPanel } from '@/components/shared/SettingsPanel';
import {
  ALERT_CONFIG_DELIVERY_DESCRIPTION,
  ALERT_CONFIG_DELIVERY_HELP,
  ALERT_CONFIG_DELIVERY_OPEN_NOTIFICATIONS_LABEL,
  ALERT_CONFIG_DELIVERY_SWITCH_ALL_LABEL,
  ALERT_CONFIG_DELIVERY_TARGET_LABEL,
  ALERT_CONFIG_DELIVERY_TITLE,
  getAlertConfigEscalationNotifyLabel,
  getAlertInitialDeliveryWarning,
} from '@/utils/alertConfigPresentation';

import type { EscalationDestination, NotificationDeliveryTarget } from './types';

interface AlertDeliveryRoutingSectionProps {
  initialNotify: NotificationDeliveryTarget;
  setInitialNotifyTarget: (value: NotificationDeliveryTarget) => void;
  destinations?: EscalationDestination[];
}

export function AlertDeliveryRoutingSection(props: AlertDeliveryRoutingSectionProps) {
  const fieldId = `alert-initial-delivery-${createUniqueId()}`;
  const warning = () => getAlertInitialDeliveryWarning(props.initialNotify, props.destinations);

  return (
    <SettingsPanel
      title={ALERT_CONFIG_DELIVERY_TITLE}
      description={ALERT_CONFIG_DELIVERY_DESCRIPTION}
    >
      <div class="space-y-3">
        <FormSelect
          id={fieldId}
          label={ALERT_CONFIG_DELIVERY_TARGET_LABEL}
          value={props.initialNotify}
          onChange={(event) =>
            props.setInitialNotifyTarget(event.currentTarget.value as NotificationDeliveryTarget)
          }
        >
          <option value="all">{getAlertConfigEscalationNotifyLabel('all')}</option>
          <option value="email">{getAlertConfigEscalationNotifyLabel('email')}</option>
          <option value="webhook">{getAlertConfigEscalationNotifyLabel('webhook')}</option>
          <option value="apprise">{getAlertConfigEscalationNotifyLabel('apprise')}</option>
        </FormSelect>
        <Show when={warning()}>
          {(deliveryWarning) => (
            <div
              role="status"
              class="space-y-2 rounded-md border border-amber-300 bg-amber-50 px-3 py-2 text-xs text-amber-900 dark:border-amber-800 dark:bg-amber-950/30 dark:text-amber-200"
            >
              <p class="font-medium">{deliveryWarning().message}</p>
              <div class="flex flex-wrap items-center gap-2">
                <Show when={deliveryWarning().canSwitchToAll}>
                  <button
                    type="button"
                    onClick={() => props.setInitialNotifyTarget('all')}
                    class="inline-flex min-h-11 items-center rounded-md border border-amber-400 bg-surface px-2.5 py-1.5 text-xs font-medium text-amber-900 transition-colors hover:bg-amber-100 focus-visible:outline-hidden focus-visible:ring-2 focus-visible:ring-blue-500 focus-visible:ring-offset-1 sm:min-h-0 dark:border-amber-700 dark:text-amber-100 dark:hover:bg-amber-900/40 dark:focus-visible:ring-offset-surface"
                  >
                    {ALERT_CONFIG_DELIVERY_SWITCH_ALL_LABEL}
                  </button>
                </Show>
                <a
                  href="/alerts/notifications"
                  class="inline-flex min-h-11 items-center rounded-xs text-xs font-medium text-blue-700 hover:underline focus-visible:outline-hidden focus-visible:ring-2 focus-visible:ring-blue-500 sm:min-h-0 dark:text-blue-300"
                >
                  {ALERT_CONFIG_DELIVERY_OPEN_NOTIFICATIONS_LABEL} →
                </a>
              </div>
            </div>
          )}
        </Show>
        <p class={formHelpText}>{ALERT_CONFIG_DELIVERY_HELP}</p>
      </div>
    </SettingsPanel>
  );
}
