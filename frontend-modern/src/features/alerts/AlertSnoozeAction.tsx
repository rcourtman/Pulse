import { For, Show, createMemo, createSignal, onCleanup } from 'solid-js';

import { Button } from '@/components/shared/Button';
import { Dialog } from '@/components/shared/Dialog';
import { getActiveLocale } from '@/i18n';
import { eventBus } from '@/stores/events';
import { sessionCanWriteMonitoringMetadata } from '@/stores/sessionCapabilities';
import { presentationPolicyIsReadOnly } from '@/stores/sessionPresentationPolicy';
import type { Alert } from '@/types/api';
import {
  getAlertOverviewCancelLabel,
  getAlertOverviewResumeLabel,
  getAlertOverviewSnoozeDescription,
  getAlertOverviewSnoozeLabel,
  getAlertOverviewSnoozeOptionLabel,
  getAlertOverviewSnoozeTitle,
} from '@/utils/alertOverviewPresentation';
import { getOrgID } from '@/utils/apiClient';
import { getServerNow, useRelativeTimeNow } from '@/utils/relativeTimeClock';

import { alertTypeDisplayLabel } from './helpers';
import { getCanonicalAlertId } from './identity';
import { isAlertSnoozed } from './useAlertSnoozeState';
import type { AlertOverviewState } from './useAlertOverviewState';
import type { AlertIncidentTimelineState } from './useAlertIncidentTimelineState';

type SnoozePreset = 'oneHour' | 'twoHours' | 'eightHours' | 'tomorrowMorning' | 'sevenDays';

export function snoozePresetExpiry(preset: SnoozePreset, now = new Date(getServerNow())): Date {
  if (preset === 'tomorrowMorning') {
    const result = new Date(now);
    result.setDate(result.getDate() + 1);
    result.setHours(9, 0, 0, 0);
    return result;
  }
  const hours = { oneHour: 1, twoHours: 2, eightHours: 8, sevenDays: 24 * 7 }[preset];
  return new Date(now.getTime() + hours * 60 * 60 * 1000);
}

function formatSnoozePresetExpiry(expiry: Date, now: Date): string {
  const locale = getActiveLocale();
  const sameDay =
    expiry.getFullYear() === now.getFullYear() &&
    expiry.getMonth() === now.getMonth() &&
    expiry.getDate() === now.getDate();
  if (sameDay) {
    return expiry.toLocaleTimeString(locale, { hour: 'numeric', minute: '2-digit' });
  }
  return expiry.toLocaleString(locale, {
    month: 'short',
    day: 'numeric',
    hour: 'numeric',
    minute: '2-digit',
  });
}

export function AlertSnoozeAction(props: {
  alert: Alert;
  state: AlertOverviewState;
  timelineState: AlertIncidentTimelineState;
}) {
  // Subscribe to the shared clock so the Resume button flips back to Snooze
  // on expiry in sync with the card's Snoozed badge and expiry line.
  const now = useRelativeTimeNow();
  const canWriteMonitoring = () =>
    !presentationPolicyIsReadOnly() && sessionCanWriteMonitoringMetadata();
  const [open, setOpen] = createSignal(false);
  const [submittingPreset, setSubmittingPreset] = createSignal(false);
  let scopeVersion = 0;
  const resetScope = () => {
    scopeVersion += 1;
    setOpen(false);
    setSubmittingPreset(false);
  };
  const unsubscribeOrgSwitched = eventBus.on('org_switched', resetScope);
  onCleanup(() => {
    scopeVersion += 1;
    unsubscribeOrgSwitched();
  });
  const id = () => getCanonicalAlertId(props.alert);
  const snoozed = () => isAlertSnoozed(props.alert, now());
  const busy = () =>
    submittingPreset() ||
    props.state.snoozeProcessingAlerts().has(id()) ||
    props.state.processingAlerts().has(id());
  const presets: SnoozePreset[] = [
    'oneHour',
    'twoHours',
    'eightHours',
    'tomorrowMorning',
    'sevenDays',
  ];
  const alertSubject = () =>
    [props.alert.resourceName, alertTypeDisplayLabel(props.alert.type)].filter(Boolean).join(' · ');
  const refreshOpenTimeline = async (alertId: string, startTime: string) => {
    if (props.timelineState.expandedIncidents().has(alertId)) {
      await props.timelineState.loadIncidentTimeline(alertId, alertId, startTime);
    }
  };
  const runScoped = async (work: () => Promise<void>, closeOnSuccess: boolean) => {
    const version = scopeVersion;
    const org = getOrgID() || 'default';
    const isCurrentScope = () => version === scopeVersion && (getOrgID() || 'default') === org;
    const alertId = id();
    const startTime = props.alert.startTime;
    await work();
    if (!isCurrentScope()) return;
    await refreshOpenTimeline(alertId, startTime);
    if (closeOnSuccess && isCurrentScope()) setOpen(false);
  };

  return (
    <Show when={canWriteMonitoring()}>
      <>
        <Button
          variant="outline"
          size="sm"
          class="text-muted hover:text-base-content"
          disabled={busy()}
          onClick={() => {
            if (snoozed()) {
              void runScoped(() => props.state.handleUnsnooze(props.alert), false).catch(
                () => undefined,
              );
            } else {
              setOpen(true);
            }
          }}
        >
          {snoozed() ? getAlertOverviewResumeLabel() : getAlertOverviewSnoozeLabel()}
        </Button>
        <Dialog
          isOpen={open()}
          onClose={() => setOpen(false)}
          panelClass="max-w-md"
          ariaLabel={getAlertOverviewSnoozeTitle()}
        >
          <div class="p-5">
            <h2 class="text-lg font-semibold text-base-content">{getAlertOverviewSnoozeTitle()}</h2>
            <Show when={alertSubject()}>
              {(subject) => (
                <p class="mt-0.5 text-xs font-medium wrap-anywhere text-muted">{subject()}</p>
              )}
            </Show>
            <p class="mt-1 text-sm text-muted">{getAlertOverviewSnoozeDescription()}</p>
            <div class="mt-4 grid gap-2" aria-busy={submittingPreset()}>
              <For each={presets}>
                {(preset) => {
                  // Midnight can pass between clock ticks. Keep the calendar choice
                  // tied to the displayed date, but start durations at click time.
                  const preview = createMemo(() => new Date(now()));
                  const expiry = () => snoozePresetExpiry(preset, preview());
                  return (
                    <Button
                      variant="outline"
                      size="md"
                      class="w-full rounded-lg text-left hover:border-blue-500 hover:bg-blue-50/70 dark:hover:border-blue-400 dark:hover:bg-blue-950/30"
                      disabled={busy()}
                      onClick={async () => {
                        if (busy()) return;
                        const version = scopeVersion;
                        setSubmittingPreset(true);
                        try {
                          await runScoped(
                            () =>
                              props.state.handleSnooze(
                                props.alert,
                                preset === 'tomorrowMorning'
                                  ? expiry()
                                  : snoozePresetExpiry(preset),
                              ),
                            true,
                          );
                        } catch {
                          // State owns rollback and user-visible failure reporting.
                        } finally {
                          if (version === scopeVersion) setSubmittingPreset(false);
                        }
                      }}
                    >
                      <span class="flex w-full items-center justify-between gap-3">
                        <span>{getAlertOverviewSnoozeOptionLabel(preset)}</span>
                        <span class="shrink-0 text-xs font-normal tabular-nums text-muted">
                          {formatSnoozePresetExpiry(expiry(), preview())}
                        </span>
                      </span>
                    </Button>
                  );
                }}
              </For>
            </div>
            <div class="mt-4 flex justify-end">
              <Button variant="ghost" size="sm" onClick={() => setOpen(false)}>
                {getAlertOverviewCancelLabel()}
              </Button>
            </div>
          </div>
        </Dialog>
      </>
    </Show>
  );
}
