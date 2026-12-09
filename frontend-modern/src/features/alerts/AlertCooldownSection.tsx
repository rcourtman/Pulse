import { Show, createSignal, createUniqueId } from 'solid-js';

import { controlClass, formHelpText, formField, labelClass } from '@/components/shared/Form';
import { SettingsPanel } from '@/components/shared/SettingsPanel';
import { Toggle } from '@/components/shared/Toggle';
import {
  ALERT_CONFIG_COOLDOWN_DESCRIPTION,
  ALERT_CONFIG_COOLDOWN_MAX_ALERTS_HELP,
  ALERT_CONFIG_COOLDOWN_MAX_ALERTS_LABEL,
  ALERT_CONFIG_COOLDOWN_MAX_ALERTS_RANGE_HINT,
  ALERT_CONFIG_COOLDOWN_MAX_ALERTS_SUFFIX,
  ALERT_CONFIG_COOLDOWN_PERIOD_HELP,
  ALERT_CONFIG_COOLDOWN_PERIOD_LABEL,
  ALERT_CONFIG_COOLDOWN_PERIOD_RANGE_HINT,
  ALERT_CONFIG_COOLDOWN_PERIOD_SUFFIX,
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

  const handleMinutesChange = (event: Event & { currentTarget: HTMLInputElement }) => {
    const rawValue = event.currentTarget.value;
    const parsed = Number.parseInt(rawValue, 10);
    const clamped = Number.isNaN(parsed) ? props.cooldown.minutes : clampCooldownMinutes(parsed);
    props.setCooldownMinutes(rawValue);
    // Sync DOM value explicitly when clamping returns the already-stored bound.
    event.currentTarget.value = String(clamped);
    setAdjustmentNotice(
      getAlertNumericClampNotice(
        ALERT_CONFIG_COOLDOWN_PERIOD_LABEL,
        rawValue,
        clamped,
        COOLDOWN_MIN_MINUTES,
        COOLDOWN_MAX_MINUTES,
        ALERT_CONFIG_COOLDOWN_PERIOD_SUFFIX,
      ),
    );
  };

  const handleMaxAlertsChange = (event: Event & { currentTarget: HTMLInputElement }) => {
    const rawValue = event.currentTarget.value;
    const parsed = Number.parseInt(rawValue, 10);
    const clamped = Number.isNaN(parsed) ? props.cooldown.maxAlerts : clampMaxAlertsPerHour(parsed);
    props.setCooldownMaxAlerts(rawValue);
    event.currentTarget.value = String(clamped);
    setAdjustmentNotice(
      getAlertNumericClampNotice(
        ALERT_CONFIG_COOLDOWN_MAX_ALERTS_LABEL,
        rawValue,
        clamped,
        MAX_ALERTS_MIN,
        MAX_ALERTS_MAX,
        ALERT_CONFIG_COOLDOWN_MAX_ALERTS_SUFFIX,
      ),
    );
  };

  return (
    <SettingsPanel
      titleId={fieldIds.title}
      title={ALERT_CONFIG_COOLDOWN_TITLE}
      description={ALERT_CONFIG_COOLDOWN_DESCRIPTION}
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
      class="space-y-4"
      noPadding={!props.cooldown.enabled}
    >
      <Show when={props.cooldown.enabled}>
        <div class="space-y-4">
          <div class="grid grid-cols-1 gap-4 sm:grid-cols-2">
            <div class={formField}>
              <label
                for={fieldIds.minutes}
                class={labelClass('text-xs uppercase tracking-[0.08em]')}
              >
                {ALERT_CONFIG_COOLDOWN_PERIOD_LABEL}
              </label>
              <div class="relative">
                <input
                  id={fieldIds.minutes}
                  type="number"
                  min={COOLDOWN_MIN_MINUTES}
                  max={COOLDOWN_MAX_MINUTES}
                  value={props.cooldown.minutes}
                  onChange={handleMinutesChange}
                  class={controlClass('pr-16')}
                />
                <span class="pointer-events-none absolute inset-y-0 right-3 flex items-center text-sm text-muted">
                  {ALERT_CONFIG_COOLDOWN_PERIOD_SUFFIX}
                </span>
              </div>
              <p class={`${formHelpText} mt-1`}>
                {ALERT_CONFIG_COOLDOWN_PERIOD_HELP}. {ALERT_CONFIG_COOLDOWN_PERIOD_RANGE_HINT}
              </p>
            </div>

            <div class={formField}>
              <label
                for={fieldIds.maxAlerts}
                class={labelClass('text-xs uppercase tracking-[0.08em]')}
              >
                {ALERT_CONFIG_COOLDOWN_MAX_ALERTS_LABEL}
              </label>
              <div class="relative">
                <input
                  id={fieldIds.maxAlerts}
                  type="number"
                  min={MAX_ALERTS_MIN}
                  max={MAX_ALERTS_MAX}
                  value={props.cooldown.maxAlerts}
                  onChange={handleMaxAlertsChange}
                  class={controlClass('pr-16')}
                />
                <span class="pointer-events-none absolute inset-y-0 right-3 flex items-center text-sm text-muted">
                  {ALERT_CONFIG_COOLDOWN_MAX_ALERTS_SUFFIX}
                </span>
              </div>
              <p class={`${formHelpText} mt-1`}>
                {ALERT_CONFIG_COOLDOWN_MAX_ALERTS_HELP}.{' '}
                {ALERT_CONFIG_COOLDOWN_MAX_ALERTS_RANGE_HINT}
              </p>
            </div>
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
