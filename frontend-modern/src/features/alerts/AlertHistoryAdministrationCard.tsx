import { Show, createEffect, createSignal, createUniqueId } from 'solid-js';

import { Button } from '@/components/shared/Button';
import { presentationPolicyIsReadOnly } from '@/stores/sessionPresentationPolicy';
import { sessionCanWriteAlertPolicy } from '@/stores/sessionSettingsCapabilities';
import {
  ALERT_ADMINISTRATION_CLEAR_HISTORY_CANCEL_LABEL,
  ALERT_ADMINISTRATION_CLEAR_HISTORY_LABEL,
  ALERT_ADMINISTRATION_CLEAR_HISTORY_WARNING,
  getAlertAdministrationClearHistoryConfirmLabel,
} from '@/utils/alertAdministrationPresentation';

import type { AlertHistoryState } from './useAlertHistoryState';

interface AlertHistoryAdministrationCardProps {
  state: AlertHistoryState;
}

export function AlertHistoryAdministrationCard(props: AlertHistoryAdministrationCardProps) {
  const [confirmingClear, setConfirmingClear] = createSignal(false);
  const warningId = createUniqueId();
  // Each button replaces the other, so focus moves with the step.
  let clearButton: HTMLButtonElement | undefined;
  let cancelButton: HTMLButtonElement | undefined;
  const clearing = () => Boolean(props.state.clearingHistory?.());
  // Mirrors DELETE /api/alerts/history (`requireAlertPolicyManager` + `ScopeMonitoringWrite`) and read-only policy.
  const canClearHistory = () => !presentationPolicyIsReadOnly() && sessionCanWriteAlertPolicy();

  createEffect(() => {
    if (!canClearHistory() || props.state.alertHistory().length === 0) {
      setConfirmingClear(false);
    }
  });

  return (
    <Show when={canClearHistory() && props.state.alertHistory().length > 0}>
      <div class="flex justify-end">
        <Show when={!confirmingClear()}>
          <Button
            size="sm"
            variant="secondary"
            ref={clearButton}
            disabled={clearing()}
            onClick={() => {
              setConfirmingClear(true);
              cancelButton?.focus();
            }}
          >
            {ALERT_ADMINISTRATION_CLEAR_HISTORY_LABEL}
          </Button>
        </Show>
        <Show when={confirmingClear()}>
          <div
            class="flex w-full flex-col gap-3 rounded-md border border-red-200 bg-red-50/70 p-3 sm:flex-row sm:items-center sm:justify-between dark:border-red-900/70 dark:bg-red-950/30"
            role="group"
            aria-label="Confirm clearing alert history"
            aria-describedby={warningId}
          >
            <p id={warningId} class="text-xs font-medium text-red-800 dark:text-red-200">
              {ALERT_ADMINISTRATION_CLEAR_HISTORY_WARNING}
            </p>
            <div class="flex shrink-0 flex-wrap items-center gap-2">
              <Button
                variant="secondary"
                size="sm"
                disabled={clearing()}
                ref={cancelButton}
                onClick={() => {
                  setConfirmingClear(false);
                  clearButton?.focus();
                }}
              >
                {ALERT_ADMINISTRATION_CLEAR_HISTORY_CANCEL_LABEL}
              </Button>
              <Button
                variant="danger"
                size="sm"
                disabled={clearing()}
                aria-busy={clearing()}
                onClick={() => {
                  void Promise.resolve(props.state.clearAlertHistory()).finally(() => {
                    setConfirmingClear(false);
                    clearButton?.focus();
                  });
                }}
              >
                {getAlertAdministrationClearHistoryConfirmLabel(clearing())}
              </Button>
            </div>
          </div>
        </Show>
      </div>
    </Show>
  );
}
