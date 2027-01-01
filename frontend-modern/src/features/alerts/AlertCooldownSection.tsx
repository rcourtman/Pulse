import { For, Show, createEffect, createSignal, createUniqueId, on } from 'solid-js';

import { controlClass, formHelpText, formField, labelClass } from '@/components/shared/Form';
import { SettingsPanel } from '@/components/shared/SettingsPanel';
import { Toggle } from '@/components/shared/Toggle';
import {
  ALERT_CONFIG_COOLDOWN_MAX_ALERTS_LABEL,
  ALERT_CONFIG_COOLDOWN_PERIOD_LABEL,
  ALERT_CONFIG_COOLDOWN_TITLE,
  getAlertConfigToggleStatusLabel,
  getAlertNumericClampNotice,
} from '@/utils/alertConfigPresentation';

import { clampMaxAlertsPerHour } from './helpers';
import {
  COOLDOWN_MAX_MINUTES,
  COOLDOWN_MIN_MINUTES,
  MAX_ALERTS_MAX,
  MAX_ALERTS_MIN,
  clampCooldownMinutes,
  type CooldownConfig,
} from './types';

interface AlertCooldownSectionProps {
  cooldown: CooldownConfig;
  setCooldownEnabled: (value: boolean) => void;
  setCooldownMinutes: (value: string) => void;
  setCooldownMaxAlerts: (value: string) => void;
}

export function AlertCooldownSection(props: AlertCooldownSectionProps) {
  const fieldIdPrefix = `alert-cooldown-${createUniqueId()}`;
  const fieldIds = {
    title: `${fieldIdPrefix}-title`,
    minutes: `${fieldIdPrefix}-minutes`,
    maxAlerts: `${fieldIdPrefix}-max-alerts`,
  };
  const [adjustmentNotice, setAdjustmentNotice] = createSignal<string | null>(null);
  let applyingLocalAdjustment = false;

  createEffect(
    on(
      () =>
        [
          props.cooldown,
          props.cooldown.enabled,
          props.cooldown.minutes,
          props.cooldown.maxAlerts,
        ] as const,
      () => {
        if (!applyingLocalAdjustment) setAdjustmentNotice(null);
      },
      { defer: true },
    ),
  );

  const fields = [
    {
      id: fieldIds.minutes,
      label: ALERT_CONFIG_COOLDOWN_PERIOD_LABEL,
      min: COOLDOWN_MIN_MINUTES,
      max: COOLDOWN_MAX_MINUTES,
      unit: 'minutes',
      help: '5 to 120 minutes. Repeats usage and temperature alerts. Others, such as RAID or offline, are sent once.',
      value: () => props.cooldown.minutes,
      clamp: clampCooldownMinutes,
      commit: (raw: string) => props.setCooldownMinutes(raw),
    },
    {
      id: fieldIds.maxAlerts,
      label: ALERT_CONFIG_COOLDOWN_MAX_ALERTS_LABEL,
      min: MAX_ALERTS_MIN,
      max: MAX_ALERTS_MAX,
      unit: 'alerts',
      help: '1 to 10, for each metric on each resource.',
      value: () => props.cooldown.maxAlerts,
      clamp: clampMaxAlertsPerHour,
      commit: (raw: string) => props.setCooldownMaxAlerts(raw),
    },
  ] as const;

  const handleFieldChange = (
    field: (typeof fields)[number],
    event: Event & { currentTarget: HTMLInputElement },
  ) => {
    const rawValue = event.currentTarget.value;
    const parsed = Number.parseInt(rawValue, 10);
    const clamped = Number.isNaN(parsed) ? field.value() : field.clamp(parsed);
    applyingLocalAdjustment = true;
    try {
      field.commit(rawValue);
    } finally {
      applyingLocalAdjustment = false;
    }
    // Sync DOM value explicitly when clamping returns the already-stored bound.
    event.currentTarget.value = String(clamped);
    setAdjustmentNotice(
      getAlertNumericClampNotice(field.label, rawValue, clamped, field.min, field.max, field.unit),
    );
  };

  return (
    <SettingsPanel
      titleId={fieldIds.title}
      title={ALERT_CONFIG_COOLDOWN_TITLE}
      description="How often open alerts repeat."
      action={
        <Toggle
          checked={props.cooldown.enabled}
          onChange={(event) => {
            setAdjustmentNotice(null);
            props.setCooldownEnabled(event.currentTarget.checked);
          }}
          containerClass="sm:self-start"
          ariaLabelledBy={fieldIds.title}
          label={
            <span class="text-xs font-medium text-muted">
              {getAlertConfigToggleStatusLabel(props.cooldown.enabled)}
            </span>
          }
        />
      }
      noPadding={!props.cooldown.enabled}
    >
      <Show when={props.cooldown.enabled}>
        <div class="space-y-4">
          <div class="grid grid-cols-1 gap-4 sm:grid-cols-2">
            <For each={fields}>
              {(field) => (
                <div class={formField}>
                  <label for={field.id} class={labelClass('text-xs uppercase tracking-[0.08em]')}>
                    {field.label}
                  </label>
                  <div class="relative">
                    <input
                      id={field.id}
                      type="number"
                      min={field.min}
                      max={field.max}
                      value={field.value()}
                      aria-describedby={`${field.id}-help`}
                      onChange={(event) => handleFieldChange(field, event)}
                      class={controlClass('pr-16')}
                    />
                    <span class="pointer-events-none absolute inset-y-0 right-3 flex items-center text-sm text-muted">
                      {field.unit}
                    </span>
                  </div>
                  <p id={`${field.id}-help`} class={`${formHelpText} mt-1`}>
                    {field.help}
                  </p>
                </div>
              )}
            </For>
          </div>

          <Show when={adjustmentNotice()}>
            {(notice) => (
              <p
                role="status"
                class="rounded-md border border-amber-300 bg-amber-50 px-3 py-2 text-xs font-medium text-amber-900 dark:border-amber-800 dark:bg-amber-950/30 dark:text-amber-200"
              >
                {notice()}
              </p>
            )}
          </Show>
        </div>
      </Show>
    </SettingsPanel>
  );
}
