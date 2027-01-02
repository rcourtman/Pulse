import {
  Show,
  batch,
  createEffect,
  createMemo,
  createSignal,
  on,
  type Accessor,
  type JSX,
} from 'solid-js';
import ChevronRightIcon from 'lucide-solid/icons/chevron-right';
import { Button } from '@/components/shared/Button';
import { useKioskMode } from '@/hooks/useKioskMode';
import { useRelativeTimeNow } from '@/utils/relativeTimeClock';

import { getAlertHistoryResourceTypeBadgeClass } from '@/utils/alertHistoryPresentation';
import {
  getAlertHistoryStatusPresentation,
  getAlertIncidentLevelBadgeClass,
} from '@/utils/alertIncidentPresentation';

import { AlertHistoryItemActions } from './AlertHistoryItemActions';
import { AlertHistoryDuration } from './AlertHistoryDuration';
import { getAlertHistoryHostText, getAlertHistoryRowCopy } from './alertHistoryModel';
import { PlatformWindowedList } from '@/features/platformPage/PlatformWindowedList';
import { getGroupSummaryLabel } from './AlertHistoryTableGroupRow';
import {
  MobileAlertHistoryInvestigationDialog,
  type MobileAlertHistoryInvestigation,
} from './MobileAlertHistoryInvestigationDialog';
import type { AlertHistoryState } from './useAlertHistoryState';

interface AlertHistoryMobileListProps {
  state: AlertHistoryState;
  /**
   * Whether the cards are the history layout on show. The table section
   * decides from its card's width; a list rendered on its own is active.
   */
  active?: Accessor<boolean>;
}

type AlertHistoryGroup = ReturnType<AlertHistoryState['groupedAlerts']>[number];
type AlertHistoryAlert = AlertHistoryGroup['alerts'][number];
type AlertHistoryMobileItem =
  | { kind: 'group'; key: string; group: AlertHistoryGroup }
  | { kind: 'alert'; key: string; alert: AlertHistoryAlert };

type AlertHistoryRowCopyAccessor = () => ReturnType<typeof getAlertHistoryRowCopy>;

// Mounted only for active alerts so resolved ones do not subscribe to the
// shared relative-time clock.
function LiveMobileAlertCopy(props: {
  alert: AlertHistoryAlert;
  children: (copy: AlertHistoryRowCopyAccessor) => JSX.Element;
}) {
  const now = useRelativeTimeNow();
  return (
    <>{props.children(() => getAlertHistoryRowCopy(props.alert, now, { subjectFree: true }))}</>
  );
}

function MobileAlertCopy(props: {
  alert: AlertHistoryAlert;
  children: (copy: AlertHistoryRowCopyAccessor) => JSX.Element;
}) {
  return (
    <Show
      when={props.alert.liveAlert}
      fallback={props.children(() =>
        getAlertHistoryRowCopy(props.alert, undefined, { subjectFree: true }),
      )}
    >
      <LiveMobileAlertCopy alert={props.alert}>{props.children}</LiveMobileAlertCopy>
    </Show>
  );
}

// Cards shown before the reader asks for more, and added each time they do.
const ALERT_HISTORY_CARD_PAGE_SIZE = 25;

export function AlertHistoryMobileList(props: AlertHistoryMobileListProps) {
  const [investigation, setInvestigation] = createSignal<MobileAlertHistoryInvestigation | null>(
    null,
  );

  // Kept above the rows, which are rebuilt when they scroll out of the window.
  const [openRows, setOpenRows] = createSignal<ReadonlySet<string>>(new Set<string>());
  const setRowOpen = (rowKey: string, open: boolean) => {
    if (openRows().has(rowKey) === open) return;
    setOpenRows((current) => {
      const next = new Set(current);
      if (open) next.add(rowKey);
      else next.delete(rowKey);
      return next;
    });
  };

  const kioskMode = useKioskMode();
  const [cardLimit, setCardLimit] = createSignal(ALERT_HISTORY_CARD_PAGE_SIZE);
  // Another period, severity, search or alert is another list, so it starts at
  // its first page. New alerts arriving keep the cards already opened.
  createEffect(
    on(
      () => [
        props.state.timeFilter?.(),
        props.state.severityFilter?.(),
        props.state.searchTerm?.(),
        props.state.selectedBarIndex?.(),
        props.state.focusedAlertId?.(),
      ],
      () => setCardLimit(ALERT_HISTORY_CARD_PAGE_SIZE),
      { defer: true },
    ),
  );
  const alertCount = createMemo(() =>
    props.state.groupedAlerts().reduce((total, group) => total + group.alerts.length, 0),
  );
  // Nobody can press Load more on a kiosk wall display.
  const visibleLimit = () => (kioskMode() ? Number.POSITIVE_INFINITY : cardLimit());
  const remainingCount = () => Math.max(0, alertCount() - visibleLimit());

  const mobileItems = createMemo<AlertHistoryMobileItem[]>(() => {
    const items: AlertHistoryMobileItem[] = [];
    let room = visibleLimit();
    for (const [groupIndex, group] of props.state.groupedAlerts().entries()) {
      if (room <= 0) break;
      items.push({ kind: 'group', key: `group:${groupIndex}:${group.fullLabel}`, group });
      for (const alert of group.alerts.slice(0, room)) {
        items.push({ kind: 'alert', key: `alert:${alert.id}:${alert.startTime}`, alert });
      }
      room -= group.alerts.length;
    }
    return items;
  });

  // Only a change of layout may move expansions into the drawer: an accessor
  // that reads a width would otherwise rerun this on every resized pixel and
  // reopen a drawer the operator just closed.
  const active = createMemo(() => props.active?.() ?? true);

  // The shared expansion state survives layout changes. Project it into the
  // cards' single drawer instead of leaving a hidden table expansion open.
  createEffect(
    on(active, (isActive) => {
      if (!isActive) {
        setInvestigation(null);
        return;
      }
      const alerts = props.state.groupedAlerts().flatMap((group) => group.alerts);
      const resourcePanel = props.state.resourceIncidentPanel();
      const resourceAlert =
        resourcePanel &&
        alerts.find((alert) => props.state.getIncidentRowKey(alert) === resourcePanel.rowKey);
      if (resourcePanel && resourceAlert) {
        setInvestigation({ kind: 'resource', alert: resourceAlert, rowKey: resourcePanel.rowKey });
        return;
      }
      for (const rowKey of [...props.state.expandedIncidents()].reverse()) {
        const alert = alerts.find(
          (candidate) => props.state.getIncidentRowKey(candidate) === rowKey,
        );
        if (alert) {
          setInvestigation({ kind: 'timeline', alert, rowKey });
          return;
        }
      }
      setInvestigation(null);
    }),
  );

  // A link that opened one alert asks for its timeline; the cards show a
  // timeline only in their drawer, so open it there while they are on show.
  createEffect(
    on(
      () => props.state.focusRequest?.(),
      (request) => {
        if (!request) return;
        props.state.takeFocusRequest();
        if (!active()) return;
        setInvestigation({ kind: 'timeline', alert: request.alert, rowKey: request.rowKey });
      },
    ),
  );

  // Dismiss the mobile drawer when its backing state is cleared externally (e.g. org switch).
  createEffect(() => {
    const current = investigation();
    if (!current) return;
    const stillOpen =
      current.kind === 'timeline'
        ? props.state.expandedIncidents().has(current.rowKey)
        : props.state.resourceIncidentPanel()?.rowKey === current.rowKey;
    if (!stillOpen) setInvestigation(null);
  });

  const getInvestigationReturnFocusTarget = (
    current: MobileAlertHistoryInvestigation,
  ): HTMLElement | null => {
    const card = Array.from(
      document.querySelectorAll<HTMLElement>('[data-alert-history-row-key]'),
    ).find((candidate) => candidate.dataset.alertHistoryRowKey === current.rowKey);
    const action = card?.querySelector<HTMLElement>(
      `[data-alert-history-action="${current.kind}"]`,
    );
    const list = document.querySelector<HTMLElement>('[data-testid="alert-history-mobile-list"]');
    // A closed row cannot give focus to an action inside it.
    const row = card?.querySelector('details');
    if (row && !row.open) return row.querySelector('summary');
    return action ?? list;
  };

  const clearBackingInvestigation = (current: MobileAlertHistoryInvestigation) => {
    if (current.kind === 'timeline' && props.state.expandedIncidents().has(current.rowKey)) {
      void props.state.toggleIncidentTimeline(
        current.rowKey,
        current.alert.id,
        current.alert.startTime,
      );
    } else if (
      current.kind === 'resource' &&
      props.state.resourceIncidentPanel()?.rowKey === current.rowKey
    ) {
      props.state.setResourceIncidentPanel(null);
    }
  };

  const closeInvestigation = () => {
    const current = investigation();
    if (!current) return;
    const currentFocusTarget = getInvestigationReturnFocusTarget(current);
    setInvestigation(null);
    currentFocusTarget?.focus({ preventScroll: true });
    requestAnimationFrame(() => {
      requestAnimationFrame(() => {
        getInvestigationReturnFocusTarget(current)?.focus({ preventScroll: true });
      });
    });
    clearBackingInvestigation(current);
  };

  const openTimelineInvestigation = (alert: AlertHistoryAlert, rowKey: string) => {
    const current = investigation();
    if (current?.kind === 'timeline' && current.rowKey === rowKey) {
      closeInvestigation();
      return;
    }

    batch(() => {
      if (current) clearBackingInvestigation(current);
      if (!props.state.expandedIncidents().has(rowKey)) {
        void props.state.toggleIncidentTimeline(rowKey, alert.id, alert.startTime);
      }
      setInvestigation({ kind: 'timeline', alert, rowKey });
    });
  };

  const openResourceInvestigation = (alert: AlertHistoryAlert, rowKey: string) => {
    const current = investigation();
    if (current?.kind === 'resource' && current.rowKey === rowKey) {
      closeInvestigation();
      return;
    }

    batch(() => {
      if (current) clearBackingInvestigation(current);
      void props.state.openResourceIncidentPanel(
        alert.resourceId as string,
        alert.resourceName,
        rowKey,
      );
      setInvestigation({ kind: 'resource', alert, rowKey });
    });
  };

  return (
    <>
      <div
        class="divide-y divide-border overflow-hidden rounded-lg border border-border"
        classList={{ hidden: !active() }}
        data-testid="alert-history-mobile-list"
        tabindex="-1"
      >
        <PlatformWindowedList
          items={mobileItems}
          estimatedItemHeight={58}
          enableThreshold={18}
          windowSize={24}
        >
          {(item) => {
            if (item.kind === 'group') {
              return (
                <header class="flex items-start justify-between gap-3 bg-surface-alt px-3 py-2">
                  <h3
                    class="min-w-0 truncate text-xs font-semibold text-base-content"
                    title={item.group.fullLabel}
                  >
                    {item.group.label}
                  </h3>
                  <span class="shrink-0 text-[10px] text-muted">
                    {getGroupSummaryLabel(item.group)}
                  </span>
                </header>
              );
            }

            const alert = item.alert;
            const rowKey = () => props.state.getIncidentRowKey(alert);
            const status = () => getAlertHistoryStatusPresentation(alert.status);

            return (
              <article class={status().rowClassName} data-alert-history-row-key={rowKey()}>
                <details
                  class="group"
                  open={openRows().has(rowKey())}
                  onToggle={(event) => setRowOpen(rowKey(), event.currentTarget.open)}
                >
                  <summary class="flex min-h-11 cursor-pointer list-none items-center gap-2 px-2 py-2 focus-visible:outline-solid focus-visible:outline-2 focus-visible:-outline-offset-2 focus-visible:outline-blue-500 [&::-webkit-details-marker]:hidden">
                    <ChevronRightIcon
                      class="h-4 w-4 shrink-0 text-muted transition-transform group-open:rotate-90"
                      aria-hidden="true"
                    />
                    <div class="min-w-0 flex-1">
                      <div class="flex items-center gap-1.5">
                        <h4
                          class="min-w-0 flex-1 wrap-anywhere text-sm font-semibold text-base-content"
                          title={alert.resourceName}
                        >
                          {alert.resourceName}
                        </h4>
                        <span class={`shrink-0 ${getAlertIncidentLevelBadgeClass(alert.severity)}`}>
                          {alert.severity}
                        </span>
                        <span class={`shrink-0 ${status().className}`}>{status().label}</span>
                      </div>
                      <div class="mt-0.5 flex items-baseline gap-2 text-xs">
                        <MobileAlertCopy alert={alert}>
                          {(copy) => (
                            <span class="flex h-[1lh] min-w-0 flex-1 flex-wrap overflow-hidden group-open:h-auto">
                              <span class="max-w-full truncate text-base-content group-open:whitespace-normal">
                                {copy().text}
                              </span>{' '}
                              {/* Takes only the width the message leaves, as in
                                  the table. The open row names it below, in full. */}
                              <Show when={getAlertHistoryHostText(alert)}>
                                {(host) => (
                                  <span
                                    class="min-w-0 max-w-max flex-1 basis-16 truncate pl-1 text-muted group-open:hidden"
                                    data-alert-history-cell="host"
                                  >
                                    {host()}
                                  </span>
                                )}
                              </Show>
                            </span>
                          )}
                        </MobileAlertCopy>
                        <time
                          class="shrink-0 font-mono text-[11px] text-muted"
                          dateTime={alert.startTime}
                          title={props.state.formatAlertRowTimestamp(alert.startTime)}
                        >
                          {props.state.formatAlertRowTime(alert.startTime)}
                        </time>
                      </div>
                    </div>
                  </summary>
                  <div class="space-y-1 border-t border-border px-3 pb-3 pt-2 text-xs leading-relaxed">
                    <div class="flex min-w-0 flex-wrap items-center gap-x-2 gap-y-1 text-[11px] text-muted">
                      <span
                        class={`${getAlertHistoryResourceTypeBadgeClass(alert.resourceType)} inline-flex`}
                        title={alert.resourceType}
                      >
                        {alert.title}
                      </span>
                      <span data-alert-history-cell="duration">
                        <span class="sr-only">Duration </span>
                        <AlertHistoryDuration alert={alert} />
                      </span>
                      <Show when={alert.nodeDisplayName || alert.node}>
                        {(node) => (
                          <span class="max-w-full wrap-anywhere" title={node()}>
                            <span class="sr-only">Node </span>
                            {node()}
                          </span>
                        )}
                      </Show>
                    </div>
                    {/* The open row shows its short text in full, so only what
                        that leaves out is here. */}
                    <MobileAlertCopy alert={alert}>
                      {(copy) => (
                        <Show
                          when={copy().detail}
                          fallback={
                            <Show when={copy().title !== copy().text}>
                              <p class="text-base-content">{copy().title}</p>
                            </Show>
                          }
                        >
                          <p class="text-muted">{copy().detail}</p>
                          <Show when={copy().lastBreach}>
                            <p class="text-muted">{copy().lastBreach}</p>
                          </Show>
                        </Show>
                      )}
                    </MobileAlertCopy>
                    <Show when={alert.closeDetail}>
                      {(detail) => <p class="text-muted">{detail()}</p>}
                    </Show>
                    <AlertHistoryItemActions
                      alert={alert}
                      state={props.state}
                      class="pt-1"
                      touchSized
                      timelineOpen={
                        investigation()?.kind === 'timeline' && investigation()?.rowKey === rowKey()
                      }
                      onTimelineClick={() => openTimelineInvestigation(alert, rowKey())}
                      onResourceClick={() => openResourceInvestigation(alert, rowKey())}
                    />
                  </div>
                </details>
              </article>
            );
          }}
        </PlatformWindowedList>
        <Show when={remainingCount() > 0}>
          <div class="flex justify-center py-3">
            <Button
              variant="secondary"
              size="sm"
              class="min-h-11"
              onClick={(event) => {
                const button = event.currentTarget;
                const shown = visibleLimit();
                setCardLimit((limit) => limit + ALERT_HISTORY_CARD_PAGE_SIZE);
                // The last page removes this button. Carry on from the first
                // card it added.
                if (button.isConnected) return;
                const next = props.state.groupedAlerts().flatMap((group) => group.alerts)[shown];
                const key = next && props.state.getIncidentRowKey(next);
                [...document.querySelectorAll<HTMLElement>('[data-alert-history-row-key]')]
                  .find((card) => card.dataset.alertHistoryRowKey === key)
                  ?.querySelector<HTMLElement>('summary')
                  ?.focus({ preventScroll: true });
              }}
            >
              Load more ({remainingCount()} remaining)
            </Button>
          </div>
        </Show>
      </div>

      <Show when={investigation()}>
        {(selectedInvestigation) => (
          <MobileAlertHistoryInvestigationDialog
            investigation={selectedInvestigation()}
            state={props.state}
            onClose={() => closeInvestigation()}
          />
        )}
      </Show>
    </>
  );
}
