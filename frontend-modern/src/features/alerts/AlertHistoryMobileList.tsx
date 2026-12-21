import { Show, createEffect, createMemo, createSignal, on, type Accessor } from 'solid-js';
import { useRelativeTimeNow } from '@/utils/relativeTimeClock';

import { getAlertHistoryResourceTypeBadgeClass } from '@/utils/alertHistoryPresentation';
import {
  getAlertHistoryStatusPresentation,
  getAlertIncidentLevelBadgeClass,
} from '@/utils/alertIncidentPresentation';

import { AlertHistoryItemActions } from './AlertHistoryItemActions';
import { getAlertHistoryRowCopy, resolveAlertHistoryRowDuration } from './alertHistoryModel';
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

// Mounted only for active cards so resolved history cards do not subscribe to
// the shared relative-time clock.
function LiveMobileAlertDescription(props: { alert: AlertHistoryAlert }) {
  const now = useRelativeTimeNow();
  const descriptionCopy = () => getAlertHistoryRowCopy(props.alert, now);

  return (
    <>
      <p class="mt-2 text-xs leading-relaxed text-base-content">{descriptionCopy().text}</p>
      {/* A phone has no hover, so what clears the alert and its last
          breach stay visible under the live reading. */}
      <Show when={descriptionCopy().detail}>
        {(detail) => <p class="mt-0.5 text-xs leading-relaxed text-muted">{detail()}</p>}
      </Show>
      <Show when={descriptionCopy().lastBreach}>
        {(lastBreach) => <p class="mt-0.5 text-xs leading-relaxed text-muted">{lastBreach()}</p>}
      </Show>
    </>
  );
}

function LiveMobileAlertDuration(props: { alert: AlertHistoryAlert }) {
  const now = useRelativeTimeNow();
  return <>{resolveAlertHistoryRowDuration(props.alert, now)}</>;
}

export function AlertHistoryMobileList(props: AlertHistoryMobileListProps) {
  const [investigation, setInvestigation] = createSignal<MobileAlertHistoryInvestigation | null>(
    null,
  );

  const mobileItems = createMemo<AlertHistoryMobileItem[]>(() => {
    const items: AlertHistoryMobileItem[] = [];
    for (const [groupIndex, group] of props.state.groupedAlerts().entries()) {
      items.push({ kind: 'group', key: `group:${groupIndex}:${group.fullLabel}`, group });
      for (const alert of group.alerts) {
        items.push({ kind: 'alert', key: `alert:${alert.id}:${alert.startTime}`, alert });
      }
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
    return action ?? list;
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

    if (current.kind === 'timeline') {
      if (props.state.expandedIncidents().has(current.rowKey)) {
        void props.state.toggleIncidentTimeline(
          current.rowKey,
          current.alert.id,
          current.alert.startTime,
        );
      }
      return;
    }

    if (props.state.resourceIncidentPanel()?.rowKey === current.rowKey) {
      props.state.setResourceIncidentPanel(null);
    }
  };

  const closePreviousInvestigationState = () => {
    const current = investigation();
    if (!current) return;

    if (current.kind === 'timeline' && props.state.expandedIncidents().has(current.rowKey)) {
      void props.state.toggleIncidentTimeline(
        current.rowKey,
        current.alert.id,
        current.alert.startTime,
      );
    }
    if (
      current.kind === 'resource' &&
      props.state.resourceIncidentPanel()?.rowKey === current.rowKey
    ) {
      props.state.setResourceIncidentPanel(null);
    }
  };

  const openTimelineInvestigation = (alert: AlertHistoryAlert, rowKey: string) => {
    const current = investigation();
    if (current?.kind === 'timeline' && current.rowKey === rowKey) {
      closeInvestigation();
      return;
    }

    closePreviousInvestigationState();
    setInvestigation({ kind: 'timeline', alert, rowKey });
    if (!props.state.expandedIncidents().has(rowKey)) {
      void props.state.toggleIncidentTimeline(rowKey, alert.id, alert.startTime);
    }
  };

  const openResourceInvestigation = (alert: AlertHistoryAlert, rowKey: string) => {
    const current = investigation();
    if (current?.kind === 'resource' && current.rowKey === rowKey) {
      closeInvestigation();
      return;
    }

    closePreviousInvestigationState();
    setInvestigation({ kind: 'resource', alert, rowKey });
    void props.state.openResourceIncidentPanel(
      alert.resourceId as string,
      alert.resourceName,
      rowKey,
    );
  };

  return (
    <>
      <div
        class="space-y-3"
        classList={{ hidden: !active() }}
        data-testid="alert-history-mobile-list"
        tabindex="-1"
      >
        <PlatformWindowedList
          items={mobileItems}
          estimatedItemHeight={260}
          enableThreshold={18}
          windowSize={24}
        >
          {(item) => {
            if (item.kind === 'group') {
              return (
                <header class="flex items-start justify-between gap-3 rounded-lg border border-border bg-surface-alt px-3 py-2">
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
            const recordedCopy = () => getAlertHistoryRowCopy(alert);

            return (
              <article
                class={`overflow-hidden rounded-lg border border-border bg-surface p-3 ${status().rowClassName}`}
                data-alert-history-row-key={rowKey()}
              >
                <div class="flex items-start justify-between gap-3">
                  <div class="min-w-0">
                    <h4
                      class="truncate text-sm font-semibold text-base-content"
                      title={alert.resourceName}
                    >
                      {alert.resourceName}
                    </h4>
                    <span
                      class={`${getAlertHistoryResourceTypeBadgeClass(alert.resourceType)} mt-1 inline-flex`}
                      title={alert.resourceType}
                    >
                      {alert.title}
                    </span>
                  </div>
                  <div class="flex shrink-0 flex-col items-end gap-1">
                    <span class={getAlertIncidentLevelBadgeClass(alert.severity)}>
                      {alert.severity}
                    </span>
                    <span class={status().className}>{status().label}</span>
                  </div>
                </div>

                <Show
                  when={alert.liveAlert}
                  fallback={
                    <p class="mt-2 text-xs leading-relaxed text-base-content">
                      {recordedCopy().text}
                    </p>
                  }
                >
                  <LiveMobileAlertDescription alert={alert} />
                </Show>
                <Show when={alert.closeDetail}>
                  {(detail) => <p class="mt-1 text-xs leading-relaxed text-muted">{detail()}</p>}
                </Show>

                <dl class="mt-3 grid grid-cols-3 gap-2 text-[10px] text-muted">
                  <div>
                    <dt class="uppercase tracking-wide">Time</dt>
                    <dd class="mt-0.5 font-mono text-base-content">
                      <time
                        dateTime={alert.startTime}
                        title={props.state.formatAlertRowTimestamp(alert.startTime)}
                      >
                        {props.state.formatAlertRowTime(alert.startTime)}
                      </time>
                    </dd>
                  </div>
                  <div>
                    <dt class="uppercase tracking-wide">Duration</dt>
                    <dd class="mt-0.5 text-base-content" data-alert-history-cell="duration">
                      <Show when={alert.status === 'active'} fallback={alert.duration}>
                        <LiveMobileAlertDuration alert={alert} />
                      </Show>
                    </dd>
                  </div>
                  <div class="min-w-0">
                    <dt class="uppercase tracking-wide">Node</dt>
                    <dd
                      class="mt-0.5 truncate text-base-content"
                      title={alert.nodeDisplayName || alert.node || ''}
                    >
                      {alert.nodeDisplayName || alert.node || '—'}
                    </dd>
                  </div>
                </dl>

                <AlertHistoryItemActions
                  alert={alert}
                  state={props.state}
                  class="mt-3"
                  touchSized
                  timelineOpen={
                    investigation()?.kind === 'timeline' && investigation()?.rowKey === rowKey()
                  }
                  onTimelineClick={() => openTimelineInvestigation(alert, rowKey())}
                  onResourceClick={() => openResourceInvestigation(alert, rowKey())}
                />
              </article>
            );
          }}
        </PlatformWindowedList>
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
