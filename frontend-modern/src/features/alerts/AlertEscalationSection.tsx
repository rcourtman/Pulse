import { Index, Show, createEffect, createSignal, createUniqueId, on } from 'solid-js';
import Plus from 'lucide-solid/icons/plus';
import Trash2 from 'lucide-solid/icons/trash-2';

import { controlClass, formHelpText } from '@/components/shared/Form';
import { SettingsPanel } from '@/components/shared/SettingsPanel';
import { Toggle } from '@/components/shared/Toggle';
import {
  ALERT_CONFIG_ESCALATION_DESTINATIONS_LOAD_ERROR_HELP,
  ALERT_CONFIG_ESCALATION_DESTINATIONS_LOADING_HELP,
  ALERT_CONFIG_ESCALATION_REMOVE_UNAVAILABLE_LABEL,
  ALERT_CONFIG_ESCALATION_USE_ENABLED_LABEL,
  getAlertConfigEscalationNotifyLabel,
  getAlertConfigToggleStatusLabel,
  getAlertEscalationLevelDestinationIssue,
  getAlertEscalationOrderingIssue,
  getAlertNumericClampNotice,
  resolveEscalationLevelSelectedDestinationIds,
} from '@/utils/alertConfigPresentation';

import { focusIfLost } from '@/utils/focusIfLost';
import { AlertNotificationsLink } from './AlertDeliveryRoutingSection';
import type { EscalationConfig, EscalationDestination } from './types';
import {
  ESCALATION_DELAY_MAX_MINUTES,
  ESCALATION_DELAY_MIN_MINUTES,
  clampEscalationDelayMinutes,
} from './helpers';

interface AlertEscalationSectionProps {
  escalation: EscalationConfig;
  setEscalationEnabled: (value: boolean) => void;
  setEscalationAfter: (index: number, value: string) => void;
  destinations: EscalationDestination[];
  destinationsAvailable?: boolean;
  destinationsStatus?: 'ready' | 'loading' | 'error' | 'restricted';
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
  let applyingLocalAdjustment = false;
  const orderingIssue = () => getAlertEscalationOrderingIssue(props.escalation.levels);

  createEffect(
    on(
      () =>
        [
          props.escalation,
          props.escalation.enabled,
          props.escalation.repeatCritical,
          props.escalation.repeatEvery,
          props.escalation.levels.map((level) => level.after).join(','),
        ] as const,
      () => {
        if (!applyingLocalAdjustment) setAdjustmentNotice(null);
      },
      { defer: true },
    ),
  );

  let addLevelButton: HTMLButtonElement | undefined;
  const applyDelayChange = (
    event: Event & { currentTarget: HTMLInputElement },
    label: string,
    fallback: number,
    commit: (raw: string) => void,
  ) => {
    const rawValue = event.currentTarget.value;
    const clamped = clampEscalationDelayMinutes(Number.parseInt(rawValue, 10), fallback);
    applyingLocalAdjustment = true;
    try {
      commit(rawValue);
    } finally {
      applyingLocalAdjustment = false;
    }
    event.currentTarget.value = String(clamped);
    setAdjustmentNotice(
      getAlertNumericClampNotice(
        label,
        rawValue,
        clamped,
        ESCALATION_DELAY_MIN_MINUTES,
        ESCALATION_DELAY_MAX_MINUTES,
        'min',
      ),
    );
  };

  const handleAfterChange = (
    index: number,
    fallbackAfter: number,
    event: Event & { currentTarget: HTMLInputElement },
  ) =>
    applyDelayChange(event, `Level ${index + 1} delay`, fallbackAfter, (raw) =>
      props.setEscalationAfter(index, raw),
    );

  const handleRepeatEveryChange = (event: Event & { currentTarget: HTMLInputElement }) =>
    applyDelayChange(event, 'Repeat every', props.escalation.repeatEvery, (raw) =>
      props.setEscalationRepeatEvery(raw),
    );

  return (
    <SettingsPanel
      titleId={titleId}
      title="Alert escalation"
      description="Notify additional contacts for persistent issues."
      action={
        <Toggle
          checked={props.escalation.enabled}
          onChange={(event) => {
            setAdjustmentNotice(null);
            props.setEscalationEnabled(event.currentTarget.checked);
          }}
          containerClass="sm:self-start"
          ariaLabelledBy={titleId}
          label={
            <span class="text-xs font-medium text-muted">
              {getAlertConfigToggleStatusLabel(props.escalation.enabled)}
            </span>
          }
        />
      }
      noPadding={!props.escalation.enabled}
    >
      <Show when={props.escalation.enabled}>
        <div class="space-y-3">
          <p class={formHelpText}>Define escalation levels for unresolved alerts:</p>
          <Show when={props.escalation.levels.length === 0}>
            <p
              role="status"
              class="rounded-md border border-amber-300 bg-amber-50 px-3 py-2 text-xs font-medium text-amber-900 dark:border-amber-800 dark:bg-amber-950/30 dark:text-amber-200"
            >
              No escalation levels configured yet. Add at least one level below or disable
              escalation.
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
                    onClick={() => {
                      setAdjustmentNotice(null);
                      props.sortEscalationLevelsByDelay?.();
                      focusIfLost(() => document.getElementById(`${fieldIdPrefix}-after-0`));
                    }}
                    class="inline-flex min-h-11 items-center rounded-md border border-amber-400 bg-surface px-2.5 py-1.5 text-xs font-medium text-amber-900 transition-colors hover:bg-amber-100 focus-visible:outline-hidden focus-visible:ring-2 focus-visible:ring-blue-500 focus-visible:ring-offset-1 sm:min-h-0 dark:border-amber-700 dark:text-amber-100 dark:hover:bg-amber-900/40 dark:focus-visible:ring-offset-surface"
                  >
                    Sort levels by delay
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
          {/* Index keeps each level's fields mounted when an edit replaces the level,
              so the keyboard stays where it was. */}
          <Index each={props.escalation.levels}>
            {(level, index) => {
              const levelNumber = () => index + 1;
              const removeLabel = () => `Remove escalation level ${levelNumber()}`;
              const afterId = () => `${fieldIdPrefix}-after-${index}`;
              const destinationsId = () => `${fieldIdPrefix}-destinations-${index}`;
              const firstDestination = () =>
                document
                  .getElementById(destinationsId())
                  ?.querySelector<HTMLElement>('input:not(:disabled)') ??
                document.getElementById(afterId());
              const destinationsStatus = () =>
                props.destinationsStatus ??
                (props.destinationsAvailable === false ? 'restricted' : 'ready');
              const savedDestinationCount = () => level().destinationIds?.length ?? 0;
              const selectedDestinationIds = () =>
                resolveEscalationLevelSelectedDestinationIds(level(), props.destinations);
              const configuredDestinationIds = () =>
                new Set(props.destinations.map((destination) => destination.id));
              const enabledDestinationIds = () =>
                props.destinations
                  .filter((destination) => destination.enabled)
                  .map((destination) => destination.id);
              const destinationOptions = () => [
                ...props.destinations.map((destination) => ({
                  ...destination,
                  removed: false,
                })),
                ...selectedDestinationIds()
                  .filter((id) => !configuredDestinationIds().has(id))
                  .map((id) => ({
                    id,
                    label: `Unavailable destination (${id})`,
                    kind: (id === 'email'
                      ? 'email'
                      : id === 'apprise'
                        ? 'apprise'
                        : 'webhook') as EscalationDestination['kind'],
                    enabled: false,
                    removed: true,
                  })),
              ];
              const destinationIssue = () =>
                destinationsStatus() === 'ready'
                  ? getAlertEscalationLevelDestinationIssue(level(), props.destinations)
                  : null;
              const targetKind = () => {
                const kinds = new Set(
                  destinationOptions()
                    .filter((option) => selectedDestinationIds().includes(option.id))
                    .map((option) => option.kind),
                );
                const notify = level().notify;
                if (kinds.size === 0 && notify !== 'all') kinds.add(notify);
                return kinds.size === 1 ? [...kinds][0] : undefined;
              };
              const unavailableDestinationHelp = () => {
                switch (destinationsStatus()) {
                  case 'loading':
                    return ALERT_CONFIG_ESCALATION_DESTINATIONS_LOADING_HELP;
                  case 'error':
                    return ALERT_CONFIG_ESCALATION_DESTINATIONS_LOAD_ERROR_HELP;
                  default:
                    return 'Notification destination details require organization-manager or administrator access. Existing escalation targets are preserved when you save.';
                }
              };

              return (
                <div
                  role="group"
                  aria-labelledby={`${afterId()}-level`}
                  class="flex items-start gap-3 rounded-md border border-border bg-surface-hover p-3"
                >
                  <div class="flex flex-1 flex-col gap-3">
                    <div
                      id={`${afterId()}-level`}
                      class="text-xs font-semibold uppercase tracking-wide text-muted"
                    >
                      Level {levelNumber()}
                    </div>
                    <div class="flex flex-wrap items-center gap-2">
                      <label for={afterId()} class="text-xs font-medium text-muted">
                        After
                      </label>
                      <input
                        id={afterId()}
                        type="number"
                        min={ESCALATION_DELAY_MIN_MINUTES}
                        max={ESCALATION_DELAY_MAX_MINUTES}
                        value={level().after}
                        aria-describedby={`${afterId()}-unit`}
                        onChange={(event) => handleAfterChange(index, level().after, event)}
                        class={`${controlClass('px-2 py-1 text-sm')} w-20 max-w-20`}
                      />
                      <span id={`${afterId()}-unit`} class="text-xs text-muted">
                        min (5–180 min)
                      </span>
                    </div>
                    <fieldset id={destinationsId()} class="space-y-2">
                      <legend class="text-xs font-medium text-muted">Notify</legend>
                      <Show
                        when={destinationsStatus() === 'ready'}
                        fallback={
                          <div class="space-y-1">
                            <p class="text-xs font-medium text-base-content">
                              {savedDestinationCount() > 0
                                ? `${savedDestinationCount()} configured destination${savedDestinationCount() === 1 ? '' : 's'}`
                                : getAlertConfigEscalationNotifyLabel(level().notify)}
                            </p>
                            <p class={formHelpText}>{unavailableDestinationHelp()}</p>
                          </div>
                        }
                      >
                        <Show
                          when={destinationOptions().length > 0}
                          fallback={
                            <div class="space-y-2">
                              <p class={formHelpText}>
                                No notification destinations are configured yet. Add a destination
                                in Notifications to target specific channels.
                              </p>
                              <AlertNotificationsLink />
                            </div>
                          }
                        >
                          <div class="grid gap-2 sm:grid-cols-2 xl:grid-cols-1 2xl:grid-cols-2">
                            <Index each={destinationOptions()}>
                              {(destination) => {
                                const checked = () =>
                                  selectedDestinationIds().includes(destination().id);
                                return (
                                  <label class="flex min-h-11 min-w-0 cursor-pointer items-center gap-2 rounded-md border border-border bg-surface px-2.5 py-2 text-sm transition-colors hover:bg-surface-hover focus-within:ring-2 focus-within:ring-blue-500 focus-within:ring-offset-1 sm:min-h-0 dark:focus-within:ring-offset-surface">
                                    <input
                                      type="checkbox"
                                      checked={checked()}
                                      disabled={checked() && selectedDestinationIds().length === 1}
                                      onChange={(event) => {
                                        const next = event.currentTarget.checked
                                          ? [...selectedDestinationIds(), destination().id]
                                          : selectedDestinationIds().filter(
                                              (id) => id !== destination().id,
                                            );
                                        props.setEscalationDestinationIds(index, next);
                                      }}
                                      class="h-4 w-4 rounded-sm border-border focus-visible:outline-hidden focus-visible:ring-2 focus-visible:ring-blue-500"
                                    />
                                    <span class="min-w-0 [overflow-wrap:anywhere]">
                                      {destination().label}
                                    </span>
                                    <Show when={destination().removed}>
                                      <span class="ml-auto shrink-0 rounded-sm border border-amber-300 bg-amber-50 px-1.5 py-0.5 text-[11px] font-medium text-amber-900 dark:border-amber-800 dark:bg-amber-950/40 dark:text-amber-200">
                                        removed
                                      </span>
                                    </Show>
                                    <Show when={!destination().removed && !destination().enabled}>
                                      <span class="ml-auto shrink-0 text-xs text-muted">
                                        disabled
                                      </span>
                                    </Show>
                                  </label>
                                );
                              }}
                            </Index>
                          </div>
                          <Show when={destinationIssue()}>
                            {(issue) => (
                              <div
                                role="status"
                                class="space-y-2 rounded-md border border-amber-300 bg-amber-50 px-2.5 py-2 text-xs text-amber-900 dark:border-amber-800 dark:bg-amber-950/30 dark:text-amber-200"
                              >
                                <p class="font-medium">{issue().message}</p>
                                <div class="flex flex-wrap items-center gap-2">
                                  <Show
                                    when={
                                      issue().canUseEnabledDestinations &&
                                      enabledDestinationIds().length > 0
                                    }
                                  >
                                    <button
                                      type="button"
                                      onClick={() => {
                                        props.setEscalationDestinationIds(
                                          index,
                                          enabledDestinationIds(),
                                        );
                                        focusIfLost(firstDestination);
                                      }}
                                      class="inline-flex min-h-11 items-center rounded-md border border-amber-400 bg-surface px-2.5 py-1.5 text-xs font-medium text-amber-900 transition-colors hover:bg-amber-100 focus-visible:outline-hidden focus-visible:ring-2 focus-visible:ring-blue-500 focus-visible:ring-offset-1 sm:min-h-0 dark:border-amber-700 dark:text-amber-100 dark:hover:bg-amber-900/40 dark:focus-visible:ring-offset-surface"
                                    >
                                      {ALERT_CONFIG_ESCALATION_USE_ENABLED_LABEL}
                                    </button>
                                  </Show>
                                  <Show when={issue().canRemoveUnavailable}>
                                    <button
                                      type="button"
                                      onClick={() => {
                                        const removed = new Set(issue().removedIds);
                                        const remaining = selectedDestinationIds().filter(
                                          (id) => !removed.has(id),
                                        );
                                        if (remaining.length > 0) {
                                          props.setEscalationDestinationIds(index, remaining);
                                          focusIfLost(firstDestination);
                                        }
                                      }}
                                      class="inline-flex min-h-11 items-center rounded-md border border-amber-400 bg-surface px-2.5 py-1.5 text-xs font-medium text-amber-900 transition-colors hover:bg-amber-100 focus-visible:outline-hidden focus-visible:ring-2 focus-visible:ring-blue-500 focus-visible:ring-offset-1 sm:min-h-0 dark:border-amber-700 dark:text-amber-100 dark:hover:bg-amber-900/40 dark:focus-visible:ring-offset-surface"
                                    >
                                      {ALERT_CONFIG_ESCALATION_REMOVE_UNAVAILABLE_LABEL}
                                    </button>
                                  </Show>
                                  <Show when={issue().kind !== 'has-removed'}>
                                    <AlertNotificationsLink kind={targetKind()} />
                                  </Show>
                                </div>
                              </div>
                            )}
                          </Show>
                          <p class={formHelpText}>
                            Choose the exact destinations for this level. Disabled destinations
                            remain selected but will not receive alerts until they are enabled.
                          </p>
                        </Show>
                      </Show>
                    </fieldset>
                  </div>
                  <button
                    type="button"
                    onClick={() => {
                      setAdjustmentNotice(null);
                      props.removeEscalationLevel(index);
                      focusIfLost(
                        () =>
                          document.getElementById(`${fieldIdPrefix}-remove-${index - 1}`) ??
                          addLevelButton,
                      );
                    }}
                    id={`${fieldIdPrefix}-remove-${index}`}
                    class="inline-flex min-h-11 min-w-11 shrink-0 items-center justify-center rounded-md p-1.5 text-red-600 transition-colors hover:bg-red-100 focus-visible:outline-hidden focus-visible:ring-2 focus-visible:ring-blue-500 focus-visible:ring-offset-1 sm:min-h-0 sm:min-w-0 dark:text-red-400 dark:hover:bg-red-900/25 dark:focus-visible:ring-offset-surface"
                    title={removeLabel()}
                    aria-label={removeLabel()}
                  >
                    <Trash2 aria-hidden="true" class="h-4 w-4" />
                  </button>
                </div>
              );
            }}
          </Index>

          <Show when={props.escalation.levels.length > 0}>
            <div class="space-y-3 rounded-md border border-border bg-surface p-3">
              <Toggle
                checked={props.escalation.repeatCritical}
                onChange={(event) => {
                  if (!event.currentTarget.checked) setAdjustmentNotice(null);
                  props.setEscalationRepeatCritical(event.currentTarget.checked);
                }}
                label={
                  <span class="text-sm font-medium text-base-content">
                    Repeat critical escalation until acknowledged
                  </span>
                }
              />
              <Show when={props.escalation.repeatCritical}>
                <div class="flex flex-wrap items-center gap-2">
                  <label
                    for={`${fieldIdPrefix}-repeat-every`}
                    class="text-xs font-medium text-muted"
                  >
                    Repeat every
                  </label>
                  <input
                    id={`${fieldIdPrefix}-repeat-every`}
                    type="number"
                    min={ESCALATION_DELAY_MIN_MINUTES}
                    max={ESCALATION_DELAY_MAX_MINUTES}
                    value={props.escalation.repeatEvery}
                    aria-describedby={`${fieldIdPrefix}-repeat-unit`}
                    onChange={handleRepeatEveryChange}
                    class={`${controlClass('px-2 py-1 text-sm')} w-20 max-w-20`}
                  />
                  <span id={`${fieldIdPrefix}-repeat-unit`} class="text-xs text-muted">
                    min (5–180 min)
                  </span>
                </div>
              </Show>
              <p class={formHelpText}>
                After the final level, repeat critical alerts at this interval. Repeats stop when
                the alert is acknowledged, resolved, snoozed, or notifications are paused.
              </p>
            </div>
          </Show>

          <button
            ref={addLevelButton}
            type="button"
            onClick={() => {
              setAdjustmentNotice(null);
              props.addEscalationLevel();
            }}
            class="flex min-h-11 w-full items-center justify-center gap-2 rounded-md border-2 border-dashed border-border py-2 text-sm text-muted transition-all hover:border-slate-400 hover:bg-surface-hover focus-visible:outline-hidden focus-visible:ring-2 focus-visible:ring-blue-500 focus-visible:ring-offset-1 sm:min-h-0 dark:focus-visible:ring-offset-surface"
          >
            <Plus aria-hidden="true" class="h-4 w-4" />
            Add Escalation Level
          </button>
        </div>
      </Show>
    </SettingsPanel>
  );
}
