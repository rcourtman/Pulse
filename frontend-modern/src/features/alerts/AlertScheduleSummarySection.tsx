import { Show } from 'solid-js';

import { SettingsPanel } from '@/components/shared/SettingsPanel';
import {
  ALERT_CONFIG_SUMMARY_DESCRIPTION,
  ALERT_CONFIG_SUMMARY_ESCALATION_EMPTY,
  ALERT_CONFIG_SUMMARY_TITLE,
  formatAlertQuietHoursDays,
  getAlertConfigSummaryAllDisabled,
  getAlertConfigSummaryCooldown,
  getAlertConfigSummaryDelivery,
  getAlertConfigSummaryEscalation,
  getAlertConfigSummaryGrouping,
  getAlertConfigSummaryQuietHours,
  getAlertConfigSummaryRecoveryEnabled,
  getAlertConfigSummarySuppressing,
} from '@/utils/alertConfigPresentation';

import { getQuietHoursValidationError } from './helpers';
import type {
  CooldownConfig,
  EscalationConfig,
  GroupingConfig,
  NotificationDeliveryTarget,
  QuietHoursConfig,
} from './types';

interface QuietSuppressOption {
  key: keyof QuietHoursConfig['suppress'];
  label: string;
  description: string;
}

interface AlertScheduleSummarySectionProps {
  quietHours: QuietHoursConfig;
  cooldown: CooldownConfig;
  grouping: GroupingConfig;
  initialNotify: NotificationDeliveryTarget;
  notifyOnResolve: boolean;
  escalation: EscalationConfig;
  quietHourSuppressOptions: QuietSuppressOption[];
}

export function AlertScheduleSummarySection(props: AlertScheduleSummarySectionProps) {
  const quietHoursValidationError = () => getQuietHoursValidationError(props.quietHours);
  const quietDaysSummary = () => formatAlertQuietHoursDays(props.quietHours.days);

  return (
    <SettingsPanel
      title={ALERT_CONFIG_SUMMARY_TITLE}
      description={ALERT_CONFIG_SUMMARY_DESCRIPTION}
      tone="muted"
      padding="lg"
      bodyClass="space-y-1 text-sm text-blue-800 dark:text-blue-300"
      class="lg:col-span-2"
    >
      <Show when={props.quietHours.enabled}>
        <Show
          when={!quietHoursValidationError()}
          fallback={
            <p class="font-medium text-amber-700 dark:text-amber-300">
              • Quiet hours incomplete — {quietHoursValidationError()}
            </p>
          }
        >
          <p>
            {getAlertConfigSummaryQuietHours(
              props.quietHours.start,
              props.quietHours.end,
              props.quietHours.timezone,
              quietDaysSummary(),
            )}
          </p>
        </Show>
      </Show>
      <Show
        when={
          props.quietHours.enabled &&
          !quietHoursValidationError() &&
          (props.quietHours.suppress.performance ||
            props.quietHours.suppress.storage ||
            props.quietHours.suppress.offline)
        }
      >
        <p>
          {getAlertConfigSummarySuppressing(
            props.quietHourSuppressOptions
              .filter((option) => props.quietHours.suppress[option.key])
              .map((option) => option.label),
          )}
        </p>
      </Show>
      <Show when={props.cooldown.enabled}>
        <p>{getAlertConfigSummaryCooldown(props.cooldown.minutes, props.cooldown.maxAlerts)}</p>
      </Show>
      <Show when={props.grouping.enabled}>
        <p>
          {getAlertConfigSummaryGrouping(
            props.grouping.window,
            props.grouping.byNode ?? false,
            props.grouping.byGuest ?? false,
          )}
        </p>
      </Show>
      <p>{getAlertConfigSummaryDelivery(props.initialNotify)}</p>
      <Show when={props.notifyOnResolve}>
        <p>{getAlertConfigSummaryRecoveryEnabled()}</p>
      </Show>
      <Show when={props.escalation.enabled}>
        <Show
          when={props.escalation.levels.length > 0}
          fallback={
            <p class="font-medium text-amber-700 dark:text-amber-300">
              {ALERT_CONFIG_SUMMARY_ESCALATION_EMPTY}
            </p>
          }
        >
          <p>
            {getAlertConfigSummaryEscalation(props.escalation.levels.length, {
              delaysMinutes: props.escalation.levels.map((level) => level.after),
              repeatCritical: props.escalation.repeatCritical,
              repeatEvery: props.escalation.repeatEvery,
            })}
          </p>
        </Show>
      </Show>
      <Show
        when={
          !props.quietHours.enabled &&
          !props.cooldown.enabled &&
          !props.grouping.enabled &&
          !props.escalation.enabled
        }
      >
        <p>{getAlertConfigSummaryAllDisabled()}</p>
      </Show>
    </SettingsPanel>
  );
}
