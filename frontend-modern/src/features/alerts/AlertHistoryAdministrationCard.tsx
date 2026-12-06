import { Show, createEffect, createSignal } from 'solid-js';

import {
  getAlertAdministrationClearHistoryCancelLabel,
  getAlertAdministrationClearHistoryConfirmLabel,
  getAlertAdministrationClearHistoryLabel,
  getAlertAdministrationClearHistoryWarning,
  getAlertAdministrationSectionDescription,
  getAlertAdministrationSectionTitle,
} from '@/utils/alertAdministrationPresentation';

import type { AlertHistoryState } from './useAlertHistoryState';

interface AlertHistoryAdministrationCardProps {
  state: AlertHistoryState;
}

export function AlertHistoryAdministrationCard(props: AlertHistoryAdministrationCardProps) {
  const [confirmingClear, setConfirmingClear] = createSignal(false);
  const clearing = () => Boolean(props.state.clearingHistory?.());

  createEffect(() => {
    if (props.state.alertHistory().length === 0) {
      setConfirmingClear(false);
    }
  });

  return (
    <Show when={props.state.alertHistory().length > 0}>
      <div class="mt-8 border-t border-border pt-6">
        <div class="rounded-md bg-surface-alt p-4">
          <div class="flex flex-col gap-3 sm:flex-row sm:items-start sm:justify-between">
            <div>
              <h4 class="mb-1 text-sm font-medium text-base-content">
                {getAlertAdministrationSectionTitle()}
              </h4>
              <p class="text-xs text-muted">{getAlertAdministrationSectionDescription()}</p>
            </div>
            <Show when={!confirmingClear()}>
              <button
                type="button"
                disabled={clearing()}
                onClick={() => setConfirmingClear(true)}
                class="min-h-11 shrink-0 self-start rounded-md border border-red-300 px-3 py-2 text-xs text-red-600 transition-colors hover:bg-red-50 focus:outline-hidden focus-visible:ring-2 focus-visible:ring-red-500 disabled:opacity-50 sm:min-h-0 dark:border-red-600 dark:text-red-400 dark:hover:bg-red-900/25"
              >
                {getAlertAdministrationClearHistoryLabel()}
              </button>
            </Show>
          </div>
          <Show when={confirmingClear()}>
            <div
              class="mt-3 flex flex-col gap-3 rounded-md border border-red-200 bg-red-50/70 p-3 sm:flex-row sm:items-center sm:justify-between dark:border-red-900/70 dark:bg-red-950/30"
              role="group"
              aria-label="Confirm clearing alert history"
            >
              <p class="text-xs font-medium text-red-800 dark:text-red-200">
                {getAlertAdministrationClearHistoryWarning()}
              </p>
              <div class="flex shrink-0 flex-wrap items-center gap-2">
                <button
                  type="button"
                  disabled={clearing()}
                  onClick={() => setConfirmingClear(false)}
                  class="min-h-11 rounded-md border border-border bg-surface px-3 py-1.5 text-xs font-medium text-base-content transition-colors hover:bg-surface-hover focus:outline-hidden focus-visible:ring-2 focus-visible:ring-blue-500 disabled:opacity-50 sm:min-h-0"
                >
                  {getAlertAdministrationClearHistoryCancelLabel()}
                </button>
                <button
                  type="button"
                  disabled={clearing()}
                  aria-busy={clearing()}
                  onClick={() => {
                    void Promise.resolve(props.state.clearAlertHistory()).finally(() => {
                      setConfirmingClear(false);
                    });
                  }}
                  class="min-h-11 rounded-md border border-red-600 bg-red-600 px-3 py-1.5 text-xs font-medium text-white transition-colors hover:bg-red-700 focus:outline-hidden focus-visible:ring-2 focus-visible:ring-red-500 disabled:opacity-50 sm:min-h-0 dark:border-red-500 dark:bg-red-700 dark:hover:bg-red-600"
                >
                  {getAlertAdministrationClearHistoryConfirmLabel(clearing())}
                </button>
              </div>
            </div>
          </Show>
        </div>
      </div>
    </Show>
  );
}
