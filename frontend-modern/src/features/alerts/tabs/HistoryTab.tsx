import { Show, createSignal, onCleanup, createEffect } from 'solid-js';
import { useLocation } from '@solidjs/router';

import type { Resource } from '@/types/resource';
import { useWebSocket } from '@/contexts/appRuntime';
import { useBreakpoint } from '@/hooks/useBreakpoint';
import { Button } from '@/components/shared/Button';
import {
  ALERT_HISTORY_LOAD_FAILURE,
  getAlertHistoryFocusNotice,
  getAlertOverviewHydrationState,
} from '@/utils/alertOverviewPresentation';

import { AlertFilterResultStatus } from '../AlertFilterResultStatus';
import { AlertHistoryAdministrationCard } from '../AlertHistoryAdministrationCard';
import { AlertHistoryFiltersCard } from '../AlertHistoryFiltersCard';
import { AlertHistoryFrequencyCard } from '../AlertHistoryFrequencyCard';
import { AlertHistoryTableSection } from '../AlertHistoryTableSection';
import { preferredScrollBehavior } from '@/utils/scrollBehavior';
import { useAlertHistoryState } from '../useAlertHistoryState';

interface HistoryTabProps {
  getResource: (resourceId: string) => Resource | undefined;
  allResources: () => Resource[];
}

export function HistoryTab(props: HistoryTabProps) {
  const location = useLocation();
  const { activeAlerts, activeAlertsHydrationStatus, refreshActiveAlerts } = useWebSocket();
  const { isMobile } = useBreakpoint();
  let hashScrollRafId: number | undefined;
  const [lastHashScrolled, setLastHashScrolled] = createSignal<string | null>(null);

  const historyState = useAlertHistoryState({
    activeAlerts: () => activeAlerts || {},
    getResource: props.getResource,
    allResources: props.allResources,
    // Only a delivered live list settles it: "unavailable" says nothing about
    // whether the linked alert is still firing.
    activeAlertsSettled: () => activeAlertsHydrationStatus() === 'ready',
  });

  const scrollToAlertHash = () => {
    const hash = location.hash;
    if (!hash || !hash.startsWith('#alert-')) {
      setLastHashScrolled(null);
      return;
    }
    if (hash === lastHashScrolled()) {
      return;
    }
    const target = document.getElementById(hash.slice(1));
    if (!target) {
      return;
    }
    target.scrollIntoView({ behavior: preferredScrollBehavior(), block: 'start' });
    setLastHashScrolled(hash);
  };

  createEffect(() => {
    location.hash;
    historyState.alertData().length;
    if (hashScrollRafId !== undefined) {
      cancelAnimationFrame(hashScrollRafId);
    }
    hashScrollRafId = requestAnimationFrame(() => {
      hashScrollRafId = undefined;
      scrollToAlertHash();
    });
  });

  onCleanup(() => {
    if (hashScrollRafId !== undefined) {
      cancelAnimationFrame(hashScrollRafId);
      hashScrollRafId = undefined;
    }
  });

  const liveUnavailable = () => activeAlertsHydrationStatus() === 'unavailable';
  const focusNotice = () =>
    getAlertHistoryFocusNotice({
      alertTitle: historyState.focusedAlert()?.title,
      resourceName: historyState.focusedAlert()?.resourceName,
      missing: historyState.focusedAlertMissing(),
      liveAlertsUnavailable: liveUnavailable(),
    });

  return (
    <div class="space-y-4">
      <Show when={historyState.historyLoadError()}>
        <div
          class="flex flex-col gap-3 rounded-md border border-border bg-surface-alt p-4 sm:flex-row sm:items-center sm:justify-between"
          role="alert"
        >
          <div class="min-w-0">
            <p class="text-sm font-medium text-base-content">{ALERT_HISTORY_LOAD_FAILURE.title}</p>
            <p class="mt-1 text-sm text-muted">{ALERT_HISTORY_LOAD_FAILURE.description}</p>
          </div>
          <Button
            size="sm"
            class="min-h-11 shrink-0 self-start"
            disabled={historyState.loading()}
            aria-busy={historyState.loading()}
            onClick={() => void historyState.retryHistory()}
          >
            {historyState.loading()
              ? ALERT_HISTORY_LOAD_FAILURE.retryingLabel
              : ALERT_HISTORY_LOAD_FAILURE.retryLabel}
          </Button>
        </div>
      </Show>
      <Show
        when={activeAlertsHydrationStatus() !== 'pending'}
        fallback={
          <p role="status" class="py-12 text-center text-sm text-muted">
            {getAlertOverviewHydrationState('pending').title}
          </p>
        }
      >
        <Show when={historyState.focusedAlertId() || liveUnavailable()}>
          <div
            class="flex flex-col gap-3 rounded-md border border-border bg-surface-alt p-4 sm:flex-row sm:items-center sm:justify-between"
            role={liveUnavailable() ? 'alert' : 'status'}
            data-alert-history-focus={historyState.focusedAlertId() ? true : undefined}
          >
            <p class="min-w-0 text-sm text-base-content">{focusNotice().text}</p>
            <div class="flex shrink-0 flex-wrap gap-2">
              <Show when={liveUnavailable()}>
                <Button
                  size="sm"
                  variant="secondary"
                  class="min-h-11 sm:min-h-0"
                  onClick={() => void refreshActiveAlerts()}
                >
                  {getAlertOverviewHydrationState('unavailable').retryLabel}
                </Button>
              </Show>
              <Show when={historyState.focusedAlertId()}>
                <Button
                  size="sm"
                  variant="secondary"
                  class="min-h-11 sm:min-h-0"
                  onClick={historyState.clearFocusedAlert}
                >
                  {focusNotice().clearLabel}
                </Button>
              </Show>
            </div>
          </div>
        </Show>
        <Show
          when={!liveUnavailable() && !historyState.loading() && !historyState.historyLoadError()}
        >
          <AlertHistoryFrequencyCard state={historyState} />
        </Show>
        <AlertHistoryFiltersCard state={historyState} isMobile={isMobile()} />
        <Show when={!historyState.loading() && !historyState.historyLoadError()}>
          <AlertFilterResultStatus
            filters={JSON.stringify([
              historyState.severityFilter(),
              historyState.searchTerm(),
              historyState.selectedBarIndex(),
            ])}
            count={historyState.alertData().length}
          />
        </Show>
        <Show
          when={!liveUnavailable() || historyState.loading() || historyState.alertData().length > 0}
        >
          <AlertHistoryTableSection state={historyState} />
        </Show>
        <AlertHistoryAdministrationCard state={historyState} />
      </Show>
    </div>
  );
}
