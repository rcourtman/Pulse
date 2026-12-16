import { For, Show, createSignal, createUniqueId } from 'solid-js';

import { controlClass, formHelpText } from '@/components/shared/Form';
import { SettingsPanel } from '@/components/shared/SettingsPanel';
import { Toggle } from '@/components/shared/Toggle';
import {
  ALERT_CONFIG_ESCALATION_ADD_LABEL,
  ALERT_CONFIG_ESCALATION_AFTER_LABEL,
  ALERT_CONFIG_ESCALATION_ALL_DISABLED_WARNING,
  ALERT_CONFIG_ESCALATION_DELAY_RANGE_HINT,
  ALERT_CONFIG_ESCALATION_DESCRIPTION,
  ALERT_CONFIG_ESCALATION_DESTINATIONS_HELP,
  ALERT_CONFIG_ESCALATION_DESTINATION_DISABLED,
  ALERT_CONFIG_ESCALATION_DESTINATION_UNAVAILABLE,
  ALERT_CONFIG_ESCALATION_EMPTY_WARNING,
  ALERT_CONFIG_ESCALATION_MINUTES_SUFFIX,
  ALERT_CONFIG_ESCALATION_NO_DESTINATIONS_HELP,
  ALERT_CONFIG_ESCALATION_NOTIFY_LABEL,
  ALERT_CONFIG_ESCALATION_REPEAT_EVERY_LABEL,
  ALERT_CONFIG_ESCALATION_REPEAT_HELP,
  ALERT_CONFIG_ESCALATION_REPEAT_LABEL,
  ALERT_CONFIG_ESCALATION_SORT_LABEL,
  ALERT_CONFIG_ESCALATION_TITLE,
  getAlertConfigEscalationHelp,
  getAlertConfigEscalationNotifyLabel,
  getAlertConfigEscalationRemoveLabel,
  getAlertConfigToggleStatusLabel,
  getAlertEscalationOrderingIssue,
  getAlertNumericClampNotice,
} from '@/utils/alertConfigPresentation';

import type { EscalationConfig, EscalationDestination, EscalationNotifyTarget } from './types';
import {
  ESCALATION_DELAY_MAX_MINUTES,
  ESCALATION_DELAY_MIN_MINUTES,
  clampEscalationDelayMinutes,
} from './helpers';

interface AlertEscalationSectionProps {
  escalation: EscalationConfig;
  setEscalationEnabled: (value: boolean) => void;
  setEscalationAfter: (index: number, value: string) => void;
  setEscalationNotify: (index: number, value: EscalationNotifyTarget) => void;
  destinations: EscalationDestination[];
  destinationsAvailable?: boolean;
  setEscalationDestinationIds: (index: number, destinationIds: string[]) => void;
  setEscalationRepeatCritical: (value: boolean) => void;
  setEscalationRepeatEvery: (value: string) => void;
  removeEscalationLevel: (index: number) => void;
  addEscalationLevel: () => void;
  sortEscalationLevelsByDelay?: () => void;
}

export function AlertEscalationSection(props: AlertEscalationSectionProps) {
  const fieldIdPrefix = `alert-escalation-${createUniqueId()}`;
  const titleId = `${fieldIdPrefix}-title`;
  const [adjustmentNotice, setAdjustmentNotice] = createSignal<string | null>(null);
  const orderingIssue = () => getAlertEscalationOrderingIssue(props.escalation.levels);

  const handleAfterChange = (
    index: number,
    fallbackAfter: number,
    event: Event & { currentTarget: HTMLInputElement },
  ) => {
    const rawValue = event.currentTarget.value;
    const parsed = Number.parseInt(rawValue, 10);
    const clamped = clampEscalationDelayMinutes(parsed, fallbackAfter);
    props.setEscalationAfter(index, rawValue);
    event.currentTarget.value = String(clamped);
    setAdjustmentNotice(
      getAlertNumericClampNotice(
        `Level ${index + 1} delay`,
        rawValue,
        clamped,
        ESCALATION_DELAY_MIN_MINUTES,
        ESCALATION_DELAY_MAX_MINUTES,
        ALERT_CONFIG_ESCALATION_MINUTES_SUFFIX,
      ),
    );
  };

  const handleRepeatEveryChange = (event: Event & { currentTarget: HTMLInputElement }) => {
    const rawValue = event.currentTarget.value;
    const parsed = Number.parseInt(rawValue, 10);
    const clamped = clampEscalationDelayMinutes(parsed, props.escalation.repeatEvery);
    props.setEscalationRepeatEvery(rawValue);
    event.currentTarget.value = String(clamped);
    setAdjustmentNotice(
      getAlertNumericClampNotice(
        ALERT_CONFIG_ESCALATION_REPEAT_EVERY_LABEL,
        rawValue,
        clamped,
        ESCALATION_DELAY_MIN_MINUTES,
        ESCALATION_DELAY_MAX_MINUTES,
        ALERT_CONFIG_ESCALATION_MINUTES_SUFFIX,
      ),
    );
  };

  return (
    <SettingsPanel
      titleId={titleId}
      title={ALERT_CONFIG_ESCALATION_TITLE}
      description={ALERT_CONFIG_ESCALATION_DESCRIPTION}
      action={
        <Toggle
          checked={props.escalation.enabled}
          onChange={(event) => props.setEscalationEnabled(event.currentTarget.checked)}
          containerClass="sm:self-start"
          ariaLabelledBy={titleId}
          label={
            <span class="text-xs font-medium text-muted">
              {getAlertConfigToggleStatusLabel(props.escalation.enabled)}
            </span>
          }
        />
      }
      class="space-y-4"
      noPadding={!props.escalation.enabled}
    >
      <Show when={props.escalation.enabled}>
        <div class="space-y-3">
          <p class={formHelpText}>{getAlertConfigEscalationHelp()}</p>
          <Show when={props.escalation.levels.length === 0}>
            <p
              role="status"
              class="rounded-md border border-amber-300 bg-amber-50 px-3 py-2 text-xs font-medium text-amber-900 dark:border-amber-800 dark:bg-amber-950/30 dark:text-amber-200"
            >
              {ALERT_CONFIG_ESCALATION_EMPTY_WARNING}
            </p>
          </Show>
          <Show when={orderingIssue()}>
            {(issue) => (
              <div
                role="status"
                class="space-y-2 rounded-md border border-amber-300 bg-amber-50 px-3 py-2 text-xs text-amber-900 dark:border-amber-800 dark:bg-amber-950/30 dark:text-amber-200"
              >
                <p class="font-medium">{issue().message}</p>
                <Show when={issue().kind === 'out-of-order' && props.sortEscalationLevelsByDelay}>
                  <button
                    type="button"
                    onClick={() => props.sortEscalationLevelsByDelay?.()}
                    class="inline-flex min-h-11 items-center rounded-md border border-amber-400 bg-surface px-2.5 py-1.5 text-xs font-medium text-amber-900 transition-colors hover:bg-amber-100 focus-visible:outline-hidden focus-visible:ring-2 focus-visible:ring-blue-500 focus-visible:ring-offset-1 sm:min-h-0 dark:border-amber-700 dark:text-amber-100 dark:hover:bg-amber-900/40 dark:focus-visible:ring-offset-surface"
                  >
                    {ALERT_CONFIG_ESCALATION_SORT_LABEL}
                  </button>
                </Show>
              </div>
            )}
          </Show>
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
          <For each={props.escalation.levels}>
            {(level, index) => {
              const levelNumber = () => index() + 1;
              const removeLabel = () => getAlertConfigEscalationRemoveLabel(levelNumber());
              const afterId = () => `${fieldIdPrefix}-after-${index()}`;
              const destinationsId = () => `${fieldIdPrefix}-destinations-${index()}`;
              const selectedDestinationIds = () =>
                level.destinationIds && level.destinationIds.length > 0
                  ? level.destinationIds
                  : props.destinations
                      .filter(
                        (destination) =>
                          level.notify === 'all' || destination.kind === level.notify,
                      )
                      .map((destination) => destination.id);
              const destinationOptions = () => [
                ...props.destinations,
                ...selectedDestinationIds()
                  .filter((id) => !props.destinations.some((destination) => destination.id === id))
                  .map(
                    (id) =>
                      ({
                        id,
                        label: `${ALERT_CONFIG_ESCALATION_DESTINATION_UNAVAILABLE} (${id})`,
                        kind: id === 'email' ? 'email' : id === 'apprise' ? 'apprise' : 'webhook',
                        enabled: false,
                      }) as EscalationDestination,
                  ),
              ];
              const allSelectedDestinationsDisabled = () => {
                const selected = selectedDestinationIds();
                if (selected.length === 0) return false;
                const options = destinationOptions();
                return selected.every((id) => {
                  const match = options.find((destination) => destination.id === id);
                  return !match || !match.enabled;
                });
              };

              return (
                <div class="flex items-start gap-3 rounded-md border border-border bg-surface-hover p-3">
                  <div class="flex flex-1 flex-col gap-3">
                    <div class="text-xs font-semibold uppercase tracking-wide text-muted">
                      Level {levelNumber()}
                    </div>
                    <div class="flex flex-wrap items-center gap-2">
                      <label for={afterId()} class="text-xs font-medium text-muted">
                        {ALERT_CONFIG_ESCALATION_AFTER_LABEL}
                      </label>
                      <input
                        id={afterId()}
                        type="number"
                        min={ESCALATION_DELAY_MIN_MINUTES}
                        max={ESCALATION_DELAY_MAX_MINUTES}
                        value={level.after}
                        onChange={(event) => handleAfterChange(index(), level.after, event)}
                        class={`${controlClass('px-2 py-1 text-sm')} w-20 max-w-20`}
                      />
                      <span class="text-xs text-muted">
                        {ALERT_CONFIG_ESCALATION_MINUTES_SUFFIX} (
                        {ALERT_CONFIG_ESCALATION_DELAY_RANGE_HINT})
                      </span>
                    </div>
                    <fieldset id={destinationsId()} class="space-y-2">
                      <legend class="text-xs font-medium text-muted">
                        {ALERT_CONFIG_ESCALATION_NOTIFY_LABEL}
                      </legend>
                      <Show
                        when={props.destinationsAvailable !== false}
                        fallback={
                          <div class="space-y-1">
                            <p class="text-xs font-medium text-base-content">
                              {level.destinationIds && level.destinationIds.length > 0
                                ? `${level.destinationIds.length} configured destination${level.destinationIds.length === 1 ? '' : 's'}`
                                : getAlertConfigEscalationNotifyLabel(level.notify)}
                            </p>
                            <p class={formHelpText}>
                              Notification destination details require organization-manager or
                              administrator access. Existing escalation targets are preserved when
                              you save.
                            </p>
                          </div>
                        }
                      >
                        <Show
                          when={destinationOptions().length > 0}
                          fallback={
                            <p class={formHelpText}>
                              {ALERT_CONFIG_ESCALATION_NO_DESTINATIONS_HELP}
                            </p>
                          }
                        >
                          <div class="grid gap-2 sm:grid-cols-2 xl:grid-cols-1 2xl:grid-cols-2">
                            <For each={destinationOptions()}>
                              {(destination) => {
                                const checked = () =>
                                  selectedDestinationIds().includes(destination.id);
                                return (
                                  <label class="flex min-h-11 min-w-0 cursor-pointer items-center gap-2 rounded-md border border-border bg-surface px-2.5 py-2 text-sm transition-colors hover:bg-surface-hover focus-within:ring-2 focus-within:ring-blue-500 focus-within:ring-offset-1 sm:min-h-0 dark:focus-within:ring-offset-surface">
                                    <input
                                      type="checkbox"
                                      checked={checked()}
                                      disabled={checked() && selectedDestinationIds().length === 1}
                                      onChange={(event) => {
                                        const next = event.currentTarget.checked
                                          ? [...selectedDestinationIds(), destination.id]
                                          : selectedDestinationIds().filter(
                                              (id) => id !== destination.id,
                                            );
                                        props.setEscalationDestinationIds(index(), next);
                                      }}
                                      class="h-4 w-4 rounded-sm border-border focus-visible:outline-hidden focus-visible:ring-2 focus-visible:ring-blue-500"
                                    />
                                    <span class="min-w-0 truncate">{destination.label}</span>
                                    <Show when={!destination.enabled}>
                                      <span class="ml-auto text-xs text-muted">
                                        {ALERT_CONFIG_ESCALATION_DESTINATION_DISABLED}
                                      </span>
                                    </Show>
                                  </label>
                                );
                              }}
                            </For>
                          </div>
                          <Show when={allSelectedDestinationsDisabled()}>
                            <p class="rounded-md border border-amber-300 bg-amber-50 px-2.5 py-1.5 text-xs text-amber-900 dark:border-amber-800 dark:bg-amber-950/30 dark:text-amber-200">
                              {ALERT_CONFIG_ESCALATION_ALL_DISABLED_WARNING}
                            </p>
                          </Show>
                          <p class={formHelpText}>{ALERT_CONFIG_ESCALATION_DESTINATIONS_HELP}</p>
                        </Show>
                      </Show>
                    </fieldset>
                  </div>
                  <button
                    type="button"
                    onClick={() => props.removeEscalationLevel(index())}
                    class="inline-flex min-h-11 min-w-11 shrink-0 items-center justify-center rounded-md p-1.5 text-red-600 transition-colors hover:bg-red-100 focus-visible:outline-hidden focus-visible:ring-2 focus-visible:ring-blue-500 focus-visible:ring-offset-1 sm:min-h-0 sm:min-w-0 dark:text-red-400 dark:hover:bg-red-900/25 dark:focus-visible:ring-offset-surface"
                    title={removeLabel()}
                    aria-label={removeLabel()}
                  >
                    <svg
                      aria-hidden="true"
                      class="h-4 w-4"
                      fill="none"
                      stroke="currentColor"
                      viewBox="0 0 24 24"
                    >
                      <path
                        stroke-linecap="round"
                        stroke-linejoin="round"
                        stroke-width="2"
                        d="M19 7l-.867 12.142A2 2 0 0116.138 21H7.862a2 2 0 01-1.995-1.858L5 7m5 4v6m4-6v6m1-10V4a1 1 0 00-1-1h-4a1 1 0 00-1 1v3M4 7h16"
                      />
                    </svg>
                  </button>
                </div>
              );
            }}
          </For>

          <Show when={props.escalation.levels.length > 0}>
            <div class="space-y-3 rounded-md border border-border bg-surface p-3">
              <Toggle
                checked={props.escalation.repeatCritical}
                onChange={(event) => props.setEscalationRepeatCritical(event.currentTarget.checked)}
                label={
                  <span class="text-sm font-medium text-base-content">
                    {ALERT_CONFIG_ESCALATION_REPEAT_LABEL}
                  </span>
                }
              />
              <Show when={props.escalation.repeatCritical}>
                <div class="flex flex-wrap items-center gap-2">
                  <label
                    for={`${fieldIdPrefix}-repeat-every`}
                    class="text-xs font-medium text-muted"
                  >
                    {ALERT_CONFIG_ESCALATION_REPEAT_EVERY_LABEL}
                  </label>
                  <input
                    id={`${fieldIdPrefix}-repeat-every`}
                    type="number"
                    min={ESCALATION_DELAY_MIN_MINUTES}
                    max={ESCALATION_DELAY_MAX_MINUTES}
                    value={props.escalation.repeatEvery}
                    onChange={handleRepeatEveryChange}
                    class={`${controlClass('px-2 py-1 text-sm')} w-20 max-w-20`}
                  />
                  <span class="text-xs text-muted">
                    {ALERT_CONFIG_ESCALATION_MINUTES_SUFFIX} (
                    {ALERT_CONFIG_ESCALATION_DELAY_RANGE_HINT})
                  </span>
                </div>
              </Show>
              <p class={formHelpText}>{ALERT_CONFIG_ESCALATION_REPEAT_HELP}</p>
            </div>
          </Show>

          <button
            type="button"
            onClick={props.addEscalationLevel}
            class="flex min-h-11 w-full items-center justify-center gap-2 rounded-md border-2 border-dashed border-border py-2 text-sm text-muted transition-all hover:border-slate-400 hover:bg-surface-hover focus-visible:outline-hidden focus-visible:ring-2 focus-visible:ring-blue-500 focus-visible:ring-offset-1 sm:min-h-0 dark:focus-visible:ring-offset-surface"
          >
            <svg
              aria-hidden="true"
              class="h-4 w-4"
              fill="none"
              stroke="currentColor"
              viewBox="0 0 24 24"
            >
              <path
                stroke-linecap="round"
                stroke-linejoin="round"
                stroke-width="2"
                d="M12 6v6m0 0v6m0-6h6m-6 0H6"
              />
            </svg>
            {ALERT_CONFIG_ESCALATION_ADD_LABEL}
          </button>
        </div>
      </Show>
    </SettingsPanel>
  );
}
