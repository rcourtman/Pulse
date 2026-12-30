import { For, Show, createMemo, createSignal, onCleanup } from 'solid-js';

import { Button } from '@/components/shared/Button';
import { Dialog } from '@/components/shared/Dialog';
import { getActiveLocale, t } from '@/i18n';
import { eventBus } from '@/stores/events';
import { sessionCanWriteMonitoringMetadata } from '@/stores/sessionCapabilities';
import { presentationPolicyIsReadOnly } from '@/stores/sessionPresentationPolicy';
import type { Alert } from '@/types/api';
import { getAlertOverviewSnoozeOptionLabel } from '@/utils/alertOverviewPresentation';
import { getOrgID } from '@/utils/apiClient';
import { getServerNow, useRelativeTimeNow } from '@/utils/relativeTimeClock';

import { alertTypeDisplayLabel } from './helpers';
import { getCanonicalAlertId } from './identity';
import { isAlertSnoozed, type SnoozeResult } from './useAlertSnoozeState';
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
  const [submittingPreset, setSubmittingPreset] = createSignal<SnoozePreset>();
  const [result, setResult] = createSignal<SnoozeResult & { snoozed: boolean }>();
  let scopeVersion = 0;
  const resetScope = () => {
    scopeVersion += 1;
    setOpen(false);
    setResult(undefined);
    setSubmittingPreset(undefined);
  };
  const unsubscribeOrgSwitched = eventBus.on('org_switched', resetScope);
  onCleanup(() => {
    scopeVersion += 1;
    unsubscribeOrgSwitched();
  });
  const id = () => getCanonicalAlertId(props.alert);
  const snoozed = () => isAlertSnoozed(props.alert, now());
  const busy = () =>
    submittingPreset() !== undefined ||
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
  const closeChooser = () => {
    setResult(undefined);
    setOpen(false);
  };
  const currentResult = () => (result()?.snoozed === snoozed() ? result() : undefined);
  const failure = () => currentResult()?.kind === 'error' && currentResult()?.message;
  const runScoped = async (until?: Date) => {
    const version = scopeVersion;
    const org = getOrgID() || 'default';
    const isCurrentScope = () => version === scopeVersion && (getOrgID() || 'default') === org;
    const alertId = id();
    const startTime = props.alert.startTime;
    setResult(undefined);
    const reportInPlace = (outcome: SnoozeResult) => {
      if (!isCurrentScope() || !canWriteMonitoring()) return false;
      setResult({ ...outcome, snoozed: snoozed() });
      return true;
    };
    if (until) await props.state.handleSnooze(props.alert, until, reportInPlace);
    else await props.state.handleUnsnooze(props.alert, reportInPlace);
    if (!isCurrentScope()) return;
    await refreshOpenTimeline(alertId, startTime);
    if (until && isCurrentScope()) setOpen(false);
  };

  return (
    <Show when={canWriteMonitoring()}>
      <>
        <Button
          variant="outline"
          size="sm"
          class="text-muted hover:text-base-content aria-disabled:cursor-not-allowed aria-disabled:opacity-50"
          aria-disabled={busy()}
          aria-busy={busy()}
          onClick={() => {
            // A native disabled button loses keyboard focus on Resume
            // and cannot receive focus when the dialog closes.
            if (busy()) return;
            if (snoozed()) {
              void runScoped().catch(() => undefined);
            } else {
              setResult(undefined);
              setOpen(true);
            }
          }}
        >
          {snoozed() ? t('alerts.overview.action.resume') : t('alerts.overview.action.snooze')}
        </Button>
        <span role="status" class="sr-only">
          {!open() && currentResult()?.kind === 'success' && currentResult()?.message}
        </span>
        <Show when={!open() && failure()}>
          {(message) => (
            <p role="alert" class="order-last basis-full text-sm text-red-700 dark:text-red-300">
              {message()}
            </p>
          )}
        </Show>
        <Dialog
          isOpen={open()}
          onClose={closeChooser}
          panelClass="max-w-md"
          ariaLabel={t('alerts.overview.snooze.title')}
        >
          <div class="p-5">
            <h2 class="text-lg font-semibold text-base-content">
              {t('alerts.overview.snooze.title')}
            </h2>
            <Show when={alertSubject()}>
              {(subject) => (
                <p class="mt-0.5 text-xs font-medium wrap-anywhere text-muted">{subject()}</p>
              )}
            </Show>
            <Show
              when={failure()}
              fallback={
                <p class="mt-1 text-sm text-muted">{t('alerts.overview.snooze.description')}</p>
              }
            >
              {(message) => (
                <p role="alert" class="mt-1 text-sm text-red-700 dark:text-red-300">
                  {message()}
                </p>
              )}
            </Show>
            <div class="mt-4 grid gap-2" aria-busy={submittingPreset() !== undefined}>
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
                      class="w-full rounded-lg text-left hover:border-blue-500 hover:bg-blue-50/70 aria-disabled:cursor-not-allowed aria-disabled:opacity-50 dark:hover:border-blue-400 dark:hover:bg-blue-950/30"
                      disabled={busy() && submittingPreset() !== preset}
                      aria-disabled={submittingPreset() === preset || undefined}
                      onClick={async () => {
                        if (busy()) return;
                        const version = scopeVersion;
                        setSubmittingPreset(preset);
                        try {
                          await runScoped(
                            preset === 'tomorrowMorning' ? expiry() : snoozePresetExpiry(preset),
                          );
                        } catch {
                          // State owns rollback and user-visible failure reporting.
                        } finally {
                          if (version === scopeVersion) setSubmittingPreset(undefined);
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
              <Button variant="ghost" size="sm" onClick={closeChooser}>
                {t('alerts.overview.action.cancel')}
              </Button>
            </div>
          </div>
        </Dialog>
      </>
    </Show>
  );
}
