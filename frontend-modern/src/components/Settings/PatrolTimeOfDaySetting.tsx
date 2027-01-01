import { For, Show, createResource, createUniqueId, type Component } from 'solid-js';
import { getPatrolStatus } from '@/api/patrol';
import { controlClass, formField, labelClass } from '@/components/shared/Form';
import { FormSelect } from '@/components/shared/FormSelect';
import { Toggle } from '@/components/shared/Toggle';
import { getLocalTimezone } from '@/features/alerts/helpers';
import { getAlertScheduleTimezoneOptions } from '@/features/alerts/useAlertScheduleState';
import { useRelativeTimeNow } from '@/utils/relativeTimeClock';
import { patrolIntervalAllowsTimeOfDay } from './aiSettingsModel';
import type { useAISettingsState } from './useAISettingsState';

const DEFAULT_TIME_OF_DAY = '03:00';

const formatNextCheck = (timestamp: number, timeZone: string) => {
  const options: Intl.DateTimeFormatOptions = {
    weekday: 'short',
    day: 'numeric',
    month: 'short',
    hour: '2-digit',
    minute: '2-digit',
    timeZoneName: 'short',
  };
  try {
    return new Intl.DateTimeFormat(undefined, { ...options, timeZone }).format(timestamp);
  } catch {
    // This browser doesn't know the saved zone.
    return new Intl.DateTimeFormat(undefined, options).format(timestamp);
  }
};

/** Pins a daily (or longer) Patrol schedule to a local time. */
export const PatrolTimeOfDaySetting: Component<{
  state: ReturnType<typeof useAISettingsState>;
}> = (props) => {
  const timeId = createUniqueId();
  const now = useRelativeTimeNow();
  const form = () => props.state.form;
  const saved = () => props.state.settings();

  // Only the server knows the next check, and only for what has been saved.
  const savedTimeShown = () =>
    Boolean(saved()?.patrol_time_of_day) &&
    saved()?.patrol_time_of_day === form().patrolTimeOfDay &&
    saved()?.patrol_timezone === form().patrolTimezone &&
    saved()?.patrol_interval_minutes === form().patrolIntervalMinutes;
  const [status] = createResource(
    () => saved()?.patrol_time_of_day && saved(),
    () => getPatrolStatus().catch(() => null),
  );
  const nextCheck = () => {
    if (!savedTimeShown() || status.loading) return undefined;
    const at = Date.parse(status()?.next_patrol_at ?? '');
    return at > now() ? at : undefined;
  };

  return (
    <Show when={patrolIntervalAllowsTimeOfDay(form().patrolIntervalMinutes)}>
      <div class="rounded-md border border-border bg-surface-alt p-3 lg:col-span-2">
        <div class="flex items-center justify-between gap-3">
          <div>
            <p class="text-sm font-medium text-base-content">At a set time</p>
            <p class="mt-1 text-xs text-muted">
              Keeps the same local time when you save settings or the clocks change.
            </p>
          </div>
          <Toggle
            checked={Boolean(form().patrolTimeOfDay)}
            onChange={(event) => {
              const on = event.currentTarget.checked;
              props.state.setForm({
                patrolTimeOfDay: on ? saved()?.patrol_time_of_day || DEFAULT_TIME_OF_DAY : '',
                patrolTimezone: form().patrolTimezone || getLocalTimezone(),
              });
            }}
            disabled={props.state.saving()}
            ariaLabel="Check at a set time"
          />
        </div>
        <Show when={form().patrolTimeOfDay}>
          <div class="mt-3 grid gap-3 sm:grid-cols-2">
            <div class={formField}>
              <label class={labelClass('text-xs text-muted')} for={timeId}>
                Time
              </label>
              <input
                id={timeId}
                type="time"
                required
                class={controlClass()}
                value={form().patrolTimeOfDay}
                disabled={props.state.saving()}
                onChange={(event) => {
                  const input = event.currentTarget;
                  if (input.value) props.state.setForm('patrolTimeOfDay', input.value);
                  else input.value = form().patrolTimeOfDay;
                }}
              />
            </div>
            <FormSelect
              label="Timezone"
              labelClass="text-xs text-muted"
              value={form().patrolTimezone}
              disabled={props.state.saving()}
              onChange={(event) => props.state.setForm('patrolTimezone', event.currentTarget.value)}
            >
              <For each={getAlertScheduleTimezoneOptions(form().patrolTimezone)}>
                {(timezone) => <option value={timezone}>{timezone}</option>}
              </For>
            </FormSelect>
          </div>
          <Show when={nextCheck()}>
            {(at) => (
              <p class="mt-3 text-xs text-muted" data-testid="patrol-next-check">
                Next check: {formatNextCheck(at(), form().patrolTimezone)}
              </p>
            )}
          </Show>
        </Show>
      </div>
    </Show>
  );
};
