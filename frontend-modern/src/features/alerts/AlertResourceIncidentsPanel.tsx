import { For, Show, createMemo, createSignal, createUniqueId } from 'solid-js';

import { IncidentEventFilters } from '@/components/Alerts/IncidentEventFilters';
import { IncidentTimelineEventCard } from '@/components/Alerts/IncidentTimelineEventCard';
import { Button } from '@/components/shared/Button';
import { Card } from '@/components/shared/Card';
import type { Alert, Incident } from '@/types/api';
import type { Resource } from '@/types/resource';
import { formatAlertSeverityLabel } from '@/utils/alertSeverityPresentation';
import { useRelativeTimeNow } from '@/utils/relativeTimeClock';
import { getPreferredInfrastructureDisplayName } from '@/utils/resourceIdentity';
import {
  formatIncidentEvidenceTime,
  INCIDENT_HISTORY_PARTIAL,
  getAlertIncidentLevelBadgeClass,
  getAlertIncidentStatusPresentation,
  getAlertIncidentTimelineHeadingClass,
  getAlertIncidentTimelineMetaRowClass,
  getAlertIncidentTimelineOutputClass,
  getAlertResourceIncidentAcknowledgedByLabel,
  getAlertResourceIncidentActivityChipClass,
  getAlertResourceIncidentActivitySummaryClass,
  getAlertResourceIncidentCardClass,
  getAlertResourceIncidentCountLabel,
  getAlertResourceIncidentEmptyState,
  getAlertResourceIncidentFilteredEventsEmptyState,
  getAlertResourceIncidentLoadingState,
  getAlertResourceIncidentLoadFailure,
  getAlertResourceIncidentPanelTitle,
  getAlertResourceIncidentRefreshLabel,
  getAlertResourceIncidentSummaryRowClass,
  getAlertResourceIncidentToggleButtonClass,
  getAlertResourceIncidentToggleLabel,
  getAlertResourceIncidentTruncatedEventsLabel,
  normalizeAlertIncidentStatus,
} from '@/utils/alertIncidentPresentation';

import { alertTypeDisplayLabel } from './helpers';
import { getMetricAlertPresentation } from './metricAlertPresentation';
import { filterIncidentEvents, INCIDENT_EVENT_TYPES, summarizeIncidentEvents } from './types';
import type { AlertHistoryState } from './useAlertHistoryState';

const RECENT_EVENT_LIMIT = 6;

interface AlertResourceIncidentsPanelProps {
  state: AlertHistoryState;
  getResource?: (resourceId: string) => Resource | undefined;
  onClose?: () => void;
  showCloseAction?: boolean;
  showTitle?: boolean;
}

const RESOURCE_INCIDENT_HEADER_ACTION_CLASS =
  'min-h-11 rounded-md border border-border px-2 py-1 text-xs text-muted hover:bg-surface-hover focus:outline-hidden focus-visible:ring-2 focus-visible:ring-blue-500 sm:min-h-0';

export function AlertResourceIncidentsPanel(props: AlertResourceIncidentsPanelProps) {
  // The live reading turns stale when evaluations stop, so it rechecks on the
  // shared clock rather than only when the alert changes.
  const now = useRelativeTimeNow();
  const panelIdPrefix = `resource-incidents-${createUniqueId()}`;
  const [expandedAllEventsIds, setExpandedAllEventsIds] = createSignal<Set<string>>(new Set());
  const toggleShowAllEvents = (incidentId: string) => {
    setExpandedAllEventsIds((prev) => {
      const next = new Set(prev);
      if (next.has(incidentId)) {
        next.delete(incidentId);
      } else {
        next.add(incidentId);
      }
      return next;
    });
  };
  return (
    <Show when={props.state.resourceIncidentPanel()}>
      {(selection) => {
        const resourceId = selection().resourceId;
        const incidents = () => props.state.resourceIncidents()[resourceId] || [];
        const isLoading = () => props.state.resourceIncidentLoading()[resourceId];
        const hasError = () => props.state.resourceIncidentError()[resourceId];
        const lookupResource = () => props.getResource ?? props.state.getResource;
        const resource = () => lookupResource()?.(resourceId);
        // An open occurrence's message is the breach that opened it. A
        // threshold alert can stay open below its trigger, so describe the
        // open occurrence from its live alert; closed ones keep their copy.
        // An occurrence is its alert id plus its start, as the incident store
        // keys it, so a cached row never takes a later recurrence's reading.
        const liveAlertFor = (incident: Incident): Alert | undefined => {
          if (normalizeAlertIncidentStatus(incident.status) !== 'open') return undefined;
          const openedAt = Date.parse(incident.openedAt);
          if (!Number.isFinite(openedAt)) return undefined;
          return Object.values(props.state.activeAlerts?.() ?? {}).find(
            (alert) =>
              alert?.id === incident.alertIdentifier && Date.parse(alert.startTime) === openedAt,
          );
        };
        const resourceDisplayName = () => {
          const current = resource();
          if (current) {
            return getPreferredInfrastructureDisplayName(current);
          }
          return selection().resourceName;
        };

        return (
          <Card padding="md">
            <div class="flex flex-col gap-3 sm:flex-row sm:items-start sm:justify-between">
              <div>
                <Show when={props.showTitle ?? true}>
                  <h3 class="text-sm font-semibold text-base-content">
                    {getAlertResourceIncidentPanelTitle()}
                  </h3>
                </Show>
                <p class="text-xs text-muted">
                  {resourceDisplayName()}
                  <Show when={incidents().length > 0}>
                    <span> · {getAlertResourceIncidentCountLabel(incidents().length)}</span>
                  </Show>
                </p>
              </div>
              <div class="flex items-center gap-2">
                <button
                  type="button"
                  class={`${RESOURCE_INCIDENT_HEADER_ACTION_CLASS} disabled:opacity-50`}
                  disabled={isLoading()}
                  aria-busy={isLoading()}
                  onClick={() => {
                    void props.state.refreshResourceIncidentPanel();
                  }}
                >
                  {getAlertResourceIncidentRefreshLabel(isLoading())}
                </button>
                <Show when={props.showCloseAction ?? true}>
                  <button
                    type="button"
                    class={RESOURCE_INCIDENT_HEADER_ACTION_CLASS}
                    onClick={() =>
                      props.onClose ? props.onClose() : props.state.setResourceIncidentPanel(null)
                    }
                  >
                    Close
                  </button>
                </Show>
              </div>
            </div>
            <Show when={isLoading()}>
              <p class="mt-2 text-xs text-muted" role="status">
                {getAlertResourceIncidentLoadingState().text}
              </p>
            </Show>
            <Show when={!isLoading() && hasError()}>
              <div class="mt-2 flex flex-wrap items-center gap-2">
                <p class="text-xs text-red-700 dark:text-red-400" role="alert">
                  {getAlertResourceIncidentLoadFailure()}. Use Refresh to try again.
                </p>
                <Button
                  variant="ghost"
                  size="sm"
                  class="text-blue-700 hover:underline dark:text-blue-300"
                  onClick={() => {
                    void props.state.refreshResourceIncidentPanel();
                  }}
                >
                  Retry
                </Button>
              </div>
            </Show>
            <Show when={!isLoading()}>
              <Show when={incidents().length > 0}>
                <div class="mt-2">
                  <IncidentEventFilters
                    filters={props.state.resourceIncidentEventFilters}
                    setFilters={props.state.setResourceIncidentEventFilters}
                    variant="compact"
                    showQuickSelection
                  />
                </div>
              </Show>
              <Show
                when={incidents().length > 0}
                fallback={
                  <Show when={!hasError()}>
                    <p class="mt-2 text-xs text-muted">
                      {getAlertResourceIncidentEmptyState().text}
                    </p>
                  </Show>
                }
              >
                <div class="mt-3 space-y-3">
                  <For each={incidents()}>
                    {(incident) => {
                      const statusPresentation = getAlertIncidentStatusPresentation(
                        incident.status,
                        incident.acknowledged,
                      );
                      const events = incident.events || [];
                      const isExpanded = () =>
                        props.state.expandedResourceIncidentIds().has(incident.id);
                      const showingAllEvents = () => expandedAllEventsIds().has(incident.id);
                      const eventsContainerId = `${panelIdPrefix}-${incident.id}-events`;
                      const filteredEvents = createMemo(() =>
                        filterIncidentEvents(events, props.state.resourceIncidentEventFilters()),
                      );
                      const eventSummary = createMemo(() =>
                        summarizeIncidentEvents(filteredEvents()),
                      );
                      const visibleEvents = createMemo(() =>
                        !showingAllEvents() && filteredEvents().length > RECENT_EVENT_LIMIT
                          ? filteredEvents().slice(filteredEvents().length - RECENT_EVENT_LIMIT)
                          : filteredEvents(),
                      );
                      const lastEvent = () =>
                        filteredEvents().length > 0
                          ? filteredEvents()[filteredEvents().length - 1]
                          : undefined;
                      const livePresentation = () => {
                        const alert = liveAlertFor(incident);
                        return alert ? getMetricAlertPresentation(alert, now()) : null;
                      };
                      const filteredLabel = () =>
                        filteredEvents().length !== events.length
                          ? `${filteredEvents().length}/${events.length}`
                          : `${events.length}`;

                      return (
                        <div class={getAlertResourceIncidentCardClass()}>
                          <div class="flex flex-col gap-2 sm:flex-row sm:items-start sm:justify-between">
                            <div class={getAlertIncidentTimelineMetaRowClass()}>
                              <span class={getAlertIncidentTimelineHeadingClass()}>
                                {alertTypeDisplayLabel(incident.alertType)}
                              </span>
                              <span class={getAlertIncidentLevelBadgeClass(incident.level)}>
                                {formatAlertSeverityLabel(incident.level)}
                              </span>
                              <span class={statusPresentation.className}>
                                {statusPresentation.label}
                              </span>
                              <Show when={formatIncidentEvidenceTime(incident.openedAt)}>
                                {(openedAt) => (
                                  <span>
                                    opened <time dateTime={incident.openedAt}>{openedAt()}</time>
                                  </span>
                                )}
                              </Show>
                              <Show when={formatIncidentEvidenceTime(incident.closedAt)}>
                                {(closedAt) => (
                                  <span>
                                    closed{' '}
                                    <time dateTime={incident.closedAt as string}>{closedAt()}</time>
                                  </span>
                                )}
                              </Show>
                            </div>
                          </div>
                          <Show when={incident.history?.hasMoreChanges}>
                            <p class="text-xs text-muted" role="status">
                              {INCIDENT_HISTORY_PARTIAL}
                            </p>
                          </Show>
                          <Show
                            when={livePresentation()}
                            fallback={
                              <Show when={incident.message}>
                                <p class={getAlertIncidentTimelineOutputClass()}>
                                  {incident.message}
                                </p>
                              </Show>
                            }
                          >
                            {(live) => (
                              <>
                                <p
                                  class={getAlertIncidentTimelineOutputClass()}
                                  title={live().lastBreach}
                                >
                                  {live().summary}. {live().detail}
                                </p>
                                <Show when={live().lastBreach}>
                                  {(lastBreach) => (
                                    <p class="mt-0.5 text-[11px] text-muted">{lastBreach()}</p>
                                  )}
                                </Show>
                              </>
                            )}
                          </Show>
                          <Show when={incident.acknowledged && incident.ackUser}>
                            <p class={getAlertIncidentTimelineOutputClass()}>
                              {getAlertResourceIncidentAcknowledgedByLabel(incident.ackUser ?? '')}
                            </p>
                          </Show>
                          <Show when={events.length > 0}>
                            <div class={getAlertResourceIncidentSummaryRowClass()}>
                              <Show
                                when={filteredEvents().length > 0}
                                fallback={
                                  <Show
                                    when={!isExpanded()}
                                    fallback={<span>{`0/${events.length} events`}</span>}
                                  >
                                    <div class="flex flex-wrap items-center gap-2">
                                      <span>
                                        {getAlertResourceIncidentFilteredEventsEmptyState().text}
                                      </span>
                                      <button
                                        type="button"
                                        class="inline-flex min-h-11 items-center rounded-md border border-border bg-surface px-2.5 py-1 text-xs font-medium text-blue-700 transition-colors hover:bg-surface-hover focus:outline-hidden focus-visible:ring-2 focus-visible:ring-blue-500 sm:min-h-0 dark:text-blue-300"
                                        onClick={() =>
                                          props.state.setResourceIncidentEventFilters(
                                            new Set(INCIDENT_EVENT_TYPES),
                                          )
                                        }
                                      >
                                        Show all events
                                      </button>
                                    </div>
                                  </Show>
                                }
                              >
                                <div class={getAlertResourceIncidentActivitySummaryClass()}>
                                  <span class="text-[10px] font-medium uppercase tracking-wide text-muted">
                                    Activity
                                  </span>
                                  <For each={eventSummary()}>
                                    {(summary) => (
                                      <span class={getAlertResourceIncidentActivityChipClass()}>
                                        {summary.label} {summary.count}
                                      </span>
                                    )}
                                  </For>
                                  <span>
                                    {filteredEvents().length !== events.length
                                      ? `${filteredEvents().length}/${events.length} events`
                                      : `${events.length} event${events.length === 1 ? '' : 's'}`}
                                  </span>
                                  <Show when={lastEvent()}>
                                    <span>Latest: {lastEvent()?.summary}</span>
                                  </Show>
                                </div>
                              </Show>
                              <button
                                type="button"
                                aria-expanded={isExpanded()}
                                aria-controls={eventsContainerId}
                                class={`${getAlertResourceIncidentToggleButtonClass()} min-h-11 focus:outline-hidden focus-visible:ring-2 focus-visible:ring-blue-500 sm:min-h-0`}
                                onClick={() =>
                                  props.state.toggleResourceIncidentDetails(incident.id)
                                }
                              >
                                {getAlertResourceIncidentToggleLabel(isExpanded(), filteredLabel())}
                              </button>
                            </div>
                          </Show>
                          <Show when={isExpanded()}>
                            <div id={eventsContainerId} class="mt-2 space-y-2">
                              <Show
                                when={filteredEvents().length > 0}
                                fallback={
                                  <div class="flex flex-wrap items-center gap-2">
                                    <p class="text-xs text-muted">
                                      {getAlertResourceIncidentFilteredEventsEmptyState().text}
                                    </p>
                                    <button
                                      type="button"
                                      class="inline-flex min-h-11 items-center rounded-md border border-border bg-surface px-2.5 py-1 text-xs font-medium text-blue-700 transition-colors hover:bg-surface-hover focus:outline-hidden focus-visible:ring-2 focus-visible:ring-blue-500 sm:min-h-0 dark:text-blue-300"
                                      onClick={() =>
                                        props.state.setResourceIncidentEventFilters(
                                          new Set(INCIDENT_EVENT_TYPES),
                                        )
                                      }
                                    >
                                      Show all events
                                    </button>
                                  </div>
                                }
                              >
                                <For each={visibleEvents()}>
                                  {(event) => (
                                    <IncidentTimelineEventCard event={event} variant="alt" />
                                  )}
                                </For>
                                <Show when={filteredEvents().length > 0}>
                                  <div class="flex flex-wrap items-center justify-between gap-2 pt-0.5">
                                    <p class="text-[10px] text-muted">
                                      {getAlertResourceIncidentTruncatedEventsLabel(
                                        visibleEvents().length,
                                        filteredEvents().length,
                                      )}
                                    </p>
                                    <Show when={filteredEvents().length > RECENT_EVENT_LIMIT}>
                                      <button
                                        type="button"
                                        class="min-h-11 rounded-md px-1.5 py-0.5 text-xs font-medium text-blue-700 hover:underline focus:outline-hidden focus-visible:ring-2 focus-visible:ring-blue-500 sm:min-h-0 dark:text-blue-300"
                                        onClick={() => toggleShowAllEvents(incident.id)}
                                      >
                                        {showingAllEvents()
                                          ? `Show last ${RECENT_EVENT_LIMIT} events`
                                          : `Show all ${filteredEvents().length} events`}
                                      </button>
                                    </Show>
                                  </div>
                                </Show>
                              </Show>
                            </div>
                          </Show>
                        </div>
                      );
                    }}
                  </For>
                </div>
              </Show>
            </Show>
          </Card>
        );
      }}
    </Show>
  );
}
