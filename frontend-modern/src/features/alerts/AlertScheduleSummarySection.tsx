import { For, Show } from 'solid-js';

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
  getAlertEscalationDestinationsSummaryIssues,
  getAlertEscalationOrderingIssue,
  getAlertInitialDeliveryWarning,
  getQuietHoursSameTimeWarning,
} from '@/utils/alertConfigPresentation';

import { getQuietHoursValidationError } from './helpers';
import type {
  CooldownConfig,
  EscalationConfig,
  EscalationDestination,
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
  destinations?: EscalationDestination[];
}

export function AlertScheduleSummarySection(props: AlertScheduleSummarySectionProps) {
  const quietHoursValidationError = () => getQuietHoursValidationError(props.quietHours);
  const quietHoursSameTimeWarning = () =>
    quietHoursValidationError() ? null : getQuietHoursSameTimeWarning(props.quietHours);
  const quietDaysSummary = () => formatAlertQuietHoursDays(props.quietHours.days);
  const initialDeliveryWarning = () =>
    getAlertInitialDeliveryWarning(props.initialNotify, props.destinations);
  const escalationOrderingIssue = () =>
    props.escalation.enabled ? getAlertEscalationOrderingIssue(props.escalation.levels) : null;
  const escalationDestinationIssues = () =>
    props.escalation.enabled
      ? getAlertEscalationDestinationsSummaryIssues(props.escalation.levels, props.destinations)
      : [];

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
          <Show when={quietHoursSameTimeWarning()}>
            {(warning) => (
              <p class="font-medium text-amber-700 dark:text-amber-300">• {warning()}</p>
            )}
          </Show>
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
      <Show
        when={initialDeliveryWarning()}
        fallback={<p>{getAlertConfigSummaryDelivery(props.initialNotify)}</p>}
      >
        {(warning) => (
          <p class="font-medium text-amber-700 dark:text-amber-300">{warning().summaryMessage}</p>
        )}
      </Show>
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
          <Show when={escalationOrderingIssue()}>
            {(issue) => (
              <p class="font-medium text-amber-700 dark:text-amber-300">{issue().summaryMessage}</p>
            )}
          </Show>
          <For each={escalationDestinationIssues()}>
            {(message) => <p class="font-medium text-amber-700 dark:text-amber-300">{message}</p>}
          </For>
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
