import { For, Show, createUniqueId } from 'solid-js';

import { controlClass, formField, labelClass } from '@/components/shared/Form';
import { FormSelect } from '@/components/shared/FormSelect';
import { SettingsPanel } from '@/components/shared/SettingsPanel';
import { Toggle } from '@/components/shared/Toggle';
import {
  formatAlertQuietHoursDays,
  getAlertConfigToggleStatusLabel,
  getQuietHoursSameTimeWarning,
} from '@/utils/alertConfigPresentation';
import {
  getAlertQuietDayButtonClass,
  getAlertQuietSuppressCardClass,
  getAlertQuietSuppressCheckboxClass,
} from '@/utils/alertSchedulePresentation';

import { ALERT_SCHEDULE_DAYS, getAlertScheduleTimezoneOptions } from './useAlertScheduleState';
import { getQuietHoursValidationError, isValidQuietHoursTime } from './helpers';
import type { QuietHoursConfig } from './types';

interface QuietSuppressOption {
  key: keyof QuietHoursConfig['suppress'];
  label: string;
  description: string;
}

interface AlertQuietHoursSectionProps {
  quietHours: QuietHoursConfig;
  quietHourSuppressOptions: QuietSuppressOption[];
  setQuietHoursEnabled: (value: boolean) => void;
  setQuietHoursStart: (value: string) => void;
  setQuietHoursEnd: (value: string) => void;
  setQuietHoursTimezone: (value: string) => void;
  toggleQuietDay: (day: keyof QuietHoursConfig['days']) => void;
  setQuietSuppressCategory: (category: keyof QuietHoursConfig['suppress'], value: boolean) => void;
}

export function AlertQuietHoursSection(props: AlertQuietHoursSectionProps) {
  const fieldIdPrefix = `alert-quiet-hours-${createUniqueId()}`;
  const fieldIds = {
    title: `${fieldIdPrefix}-title`,
    start: `${fieldIdPrefix}-start`,
    end: `${fieldIdPrefix}-end`,
    timezone: `${fieldIdPrefix}-timezone`,
    error: `${fieldIdPrefix}-error`,
    days: `${fieldIdPrefix}-days`,
    categories: `${fieldIdPrefix}-categories`,
  };
  const timezoneOptions = () => getAlertScheduleTimezoneOptions(props.quietHours.timezone);
  const validationError = () => getQuietHoursValidationError(props.quietHours);
  const sameTimeWarning = () =>
    validationError() ? null : getQuietHoursSameTimeWarning(props.quietHours);
  const selectedDaysSummary = () => formatAlertQuietHoursDays(props.quietHours.days);
  const overnightSplitSummary = () => {
    if (validationError()) return null;
    const start = props.quietHours.start.trim();
    const end = props.quietHours.end.trim();
    if (start <= end) return null;
    return `00:00–${end} and ${start}–23:59 each day`;
  };
  const startInvalid = () =>
    props.quietHours.enabled && !isValidQuietHoursTime(props.quietHours.start);
  const endInvalid = () => props.quietHours.enabled && !isValidQuietHoursTime(props.quietHours.end);

  return (
    <SettingsPanel
      id="quiet-hours"
      titleId={fieldIds.title}
      title="Quiet hours"
      description="Hold non-critical notifications."
      action={
        <Toggle
          checked={props.quietHours.enabled}
          onChange={(event) => props.setQuietHoursEnabled(event.currentTarget.checked)}
          containerClass="sm:self-start"
          ariaLabelledBy={fieldIds.title}
          label={
            <span class="text-xs font-medium text-muted">
              {getAlertConfigToggleStatusLabel(props.quietHours.enabled)}
            </span>
          }
        />
      }
      class="scroll-mt-24"
      noPadding={!props.quietHours.enabled}
    >
      <Show when={props.quietHours.enabled}>
        <div class="space-y-4">
          <div class="grid grid-cols-1 gap-4 sm:grid-cols-2">
            <div class={formField}>
              <label for={fieldIds.start} class={labelClass('text-xs uppercase tracking-[0.08em]')}>
                Start time
              </label>
              <input
                id={fieldIds.start}
                type="time"
                value={props.quietHours.start}
                aria-invalid={startInvalid() ? 'true' : undefined}
                aria-describedby={startInvalid() ? fieldIds.error : undefined}
                onChange={(event) => props.setQuietHoursStart(event.currentTarget.value)}
                class={controlClass('font-mono')}
              />
            </div>
            <div class={formField}>
              <label for={fieldIds.end} class={labelClass('text-xs uppercase tracking-[0.08em]')}>
                End time
              </label>
              <input
                id={fieldIds.end}
                type="time"
                value={props.quietHours.end}
                aria-invalid={endInvalid() ? 'true' : undefined}
                aria-describedby={endInvalid() ? fieldIds.error : undefined}
                onChange={(event) => props.setQuietHoursEnd(event.currentTarget.value)}
                class={controlClass('font-mono')}
              />
            </div>
            <FormSelect
              id={fieldIds.timezone}
              label="Timezone"
              labelClass="text-xs uppercase tracking-[0.08em]"
              fieldClass="sm:col-span-2"
              value={props.quietHours.timezone}
              onChange={(event) => props.setQuietHoursTimezone(event.currentTarget.value)}
              selectBaseClass={controlClass('pr-8')}
            >
              <For each={timezoneOptions()}>
                {(timezone) => <option value={timezone}>{timezone}</option>}
              </For>
            </FormSelect>
          </div>

          <Show when={validationError()}>
            {(error) => (
              <p
                id={fieldIds.error}
                role="alert"
                class="rounded-md border border-red-200 bg-red-50 px-3 py-2 text-xs font-medium text-red-700 dark:border-red-900/50 dark:bg-red-950/30 dark:text-red-300"
              >
                {error()}
              </p>
            )}
          </Show>

          <Show when={sameTimeWarning()}>
            {(warning) => (
              <p
                role="status"
                class="rounded-md border border-amber-300 bg-amber-50 px-3 py-2 text-xs font-medium text-amber-900 dark:border-amber-800 dark:bg-amber-950/30 dark:text-amber-200"
              >
                {warning()}
              </p>
            )}
          </Show>

          <div role="group" aria-labelledby={fieldIds.days}>
            <span
              id={fieldIds.days}
              class={`${labelClass('text-xs uppercase tracking-[0.08em]')} mb-2 block`}
            >
              Quiet days
            </span>
            <div class="grid grid-cols-7 gap-1">
              <For each={ALERT_SCHEDULE_DAYS}>
                {(day) => (
                  <button
                    type="button"
                    onClick={() => props.toggleQuietDay(day.id)}
                    title={day.fullLabel}
                    aria-label={day.fullLabel}
                    aria-pressed={props.quietHours.days[day.id]}
                    class={getAlertQuietDayButtonClass(props.quietHours.days[day.id])}
                  >
                    {day.label}
                  </button>
                )}
              </For>
            </div>
            <Show when={selectedDaysSummary()}>
              {(daysSummary) => (
                <p class="mt-2 text-xs text-muted">
                  {overnightSplitSummary()
                    ? `Active days: ${daysSummary()} · ${overnightSplitSummary()}`
                    : `Active days: ${daysSummary()}`}
                </p>
              )}
            </Show>
          </div>

          <div
            role="group"
            aria-labelledby={fieldIds.categories}
            class="space-y-3 border-t border-border pt-4"
          >
            <span
              id={fieldIds.categories}
              class={`${labelClass('text-xs uppercase tracking-[0.08em]')} block`}
            >
              Suppress categories
            </span>
            <p class="text-xs text-muted">
              Critical alerts in selected categories will stay silent during quiet hours.
            </p>
            <div class="grid grid-cols-1 gap-2 sm:grid-cols-2 sm:gap-3">
              <For each={props.quietHourSuppressOptions}>
                {(option) => (
                  <label
                    class={`${getAlertQuietSuppressCardClass(props.quietHours.suppress[option.key])} w-full`}
                  >
                    <input
                      type="checkbox"
                      checked={props.quietHours.suppress[option.key]}
                      onChange={(event) =>
                        props.setQuietSuppressCategory(option.key, event.currentTarget.checked)
                      }
                      class="sr-only"
                    />
                    <div
                      class={getAlertQuietSuppressCheckboxClass(
                        props.quietHours.suppress[option.key],
                      )}
                    >
                      <Show when={props.quietHours.suppress[option.key]}>
                        <svg
                          aria-hidden="true"
                          class="h-3 w-3 text-white"
                          fill="none"
                          viewBox="0 0 24 24"
                          stroke="currentColor"
                          stroke-width="3"
                        >
                          <path stroke-linecap="round" stroke-linejoin="round" d="M5 13l4 4L19 7" />
                        </svg>
                      </Show>
                    </div>
                    <div>
                      <p class="text-sm font-medium text-base-content">{option.label}</p>
                      <p class="text-xs text-muted">{option.description}</p>
                    </div>
                  </label>
                )}
              </For>
            </div>
          </div>
        </div>
      </Show>
    </SettingsPanel>
  );
}
