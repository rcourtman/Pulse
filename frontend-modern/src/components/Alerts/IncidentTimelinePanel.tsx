import { Show, createMemo, type Accessor } from 'solid-js';
import type { Incident } from '@/types/api';
import { filterIncidentEvents, INCIDENT_EVENT_TYPES } from '@/features/alerts/types';
import { IncidentEventFilters } from '@/components/Alerts/IncidentEventFilters';
import { IncidentTimelineEventCard } from '@/components/Alerts/IncidentTimelineEventCard';
import { Button } from '@/components/shared/Button';
import { FormTextarea } from '@/components/shared/FormTextarea';
import { PlatformWindowedList } from '@/features/platformPage/PlatformWindowedList';
import { sessionCanWriteMonitoringMetadata } from '@/stores/sessionCapabilities';
import { presentationPolicyIsReadOnly } from '@/stores/sessionPresentationPolicy';
import {
  getAlertTimelineEmptyState,
  getAlertTimelineAcknowledgedLabel,
  getAlertTimelineClosedAtLabel,
  getAlertTimelineFailureState,
  getAlertTimelineFilterEmptyState,
  getAlertTimelineHeading,
  getAlertTimelineLoadingState,
  getAlertTimelineNoteLabel,
  getAlertTimelineNotePlaceholder,
  getAlertTimelineOpenedAtLabel,
  getAlertTimelineSaveNoteLabel,
  getAlertTimelineUnavailableState,
} from '@/utils/alertOverviewPresentation';
import {
  type AlertIncidentEventFilterVariant,
  formatIncidentEvidenceTime,
  INCIDENT_HISTORY_PARTIAL,
  INCIDENT_HISTORY_LEGACY,
  getAlertIncidentAcknowledgedBadgeClass,
  getAlertIncidentNoteSaveButtonClass,
  getAlertIncidentNoteTextareaClass,
  getAlertIncidentStatusPresentation,
  getAlertIncidentTimelineHeadingClass,
  getAlertIncidentTimelineMetaRowClass,
  getAlertResourceIncidentRefreshLabel,
} from '@/utils/alertIncidentPresentation';

interface IncidentTimelinePanelProps {
  timeline: Accessor<Incident | null | undefined>;
  loading: Accessor<boolean>;
  error: Accessor<boolean>;
  filters: Accessor<Set<string>>;
  setFilters: (next: Set<string>) => void;
  filterVariant: AlertIncidentEventFilterVariant;
  eventCardVariant: 'surface' | 'alt';
  noteDraft: Accessor<string>;
  onNoteDraftChange: (value: string) => void;
  noteSaving: Accessor<boolean>;
  onSaveNote: () => void;
  onRetry: () => void;
}

export function IncidentTimelinePanel(props: IncidentTimelinePanelProps) {
  const timeline = props.timeline;
  const events = createMemo(() => timeline()?.events || []);
  const filteredEvents = createMemo(() => filterIncidentEvents(events(), props.filters()));
  // Mirrors POST /api/alerts/incidents/note (`ScopeMonitoringWrite`) and read-only policy.
  const canAddNote = () => !presentationPolicyIsReadOnly() && sessionCanWriteMonitoringMetadata();

  return (
    <>
      <Show when={props.loading() && !timeline()}>
        <p class="text-xs text-muted" role="status">
          {getAlertTimelineLoadingState().text}
        </p>
      </Show>
      <Show when={!props.loading() && props.error()}>
        <div class="flex items-center gap-2">
          <p class="text-xs text-red-700 dark:text-red-400" role="alert">
            {getAlertTimelineFailureState().text}
          </p>
          <Button
            variant="ghost"
            size="sm"
            class="text-blue-700 hover:underline dark:text-blue-300"
            onClick={() => props.onRetry()}
          >
            {getAlertTimelineFailureState().actionLabel}
          </Button>
        </div>
      </Show>
      <Show when={timeline()}>
        {(loadedTimeline) => {
          const statusPresentation = () =>
            getAlertIncidentStatusPresentation(
              loadedTimeline().status,
              loadedTimeline().acknowledged,
            );
          return (
            <div class="space-y-2">
              <div class="flex flex-wrap items-start justify-between gap-2">
                <div class={getAlertIncidentTimelineMetaRowClass()}>
                  <span class={getAlertIncidentTimelineHeadingClass()}>
                    {getAlertTimelineHeading()}
                  </span>
                  <span class={statusPresentation().className}>
                    {statusPresentation().label === 'acknowledged'
                      ? getAlertTimelineAcknowledgedLabel()
                      : statusPresentation().label}
                  </span>
                  <Show
                    when={
                      loadedTimeline().acknowledged && statusPresentation().label !== 'acknowledged'
                    }
                  >
                    <span class={getAlertIncidentAcknowledgedBadgeClass()}>
                      {getAlertTimelineAcknowledgedLabel()}
                    </span>
                  </Show>
                  <Show when={formatIncidentEvidenceTime(loadedTimeline().openedAt)}>
                    {(openedAt) => (
                      <time dateTime={loadedTimeline().openedAt}>
                        {getAlertTimelineOpenedAtLabel(openedAt())}
                      </time>
                    )}
                  </Show>
                  <Show when={formatIncidentEvidenceTime(loadedTimeline().closedAt)}>
                    {(closedAt) => (
                      <time dateTime={loadedTimeline().closedAt as string}>
                        {getAlertTimelineClosedAtLabel(closedAt())}
                      </time>
                    )}
                  </Show>
                </div>
                <button
                  type="button"
                  class="min-h-11 shrink-0 rounded-md border border-border px-2 py-1 text-xs text-muted hover:bg-surface-hover focus:outline-hidden focus-visible:ring-2 focus-visible:ring-blue-500 disabled:opacity-50 sm:min-h-0"
                  aria-label="Refresh timeline"
                  aria-busy={props.loading()}
                  disabled={props.loading()}
                  onClick={() => props.onRetry()}
                >
                  {getAlertResourceIncidentRefreshLabel(props.loading())}
                </button>
              </div>
              <Show when={loadedTimeline().history?.hasMoreChanges}>
                <p class="text-xs text-muted" role="status">
                  {INCIDENT_HISTORY_PARTIAL}
                </p>
              </Show>
              <Show when={loadedTimeline().history?.source === 'legacy_incident_memory'}>
                <p class="text-xs text-muted">{INCIDENT_HISTORY_LEGACY}</p>
              </Show>
              <Show when={events().length > 0}>
                <IncidentEventFilters
                  filters={props.filters}
                  setFilters={props.setFilters}
                  variant={props.filterVariant}
                  showQuickSelection
                />
              </Show>
              <Show when={filteredEvents().length > 0}>
                <div class="space-y-1.5">
                  <PlatformWindowedList
                    items={filteredEvents}
                    estimatedItemHeight={120}
                    enableThreshold={18}
                    windowSize={24}
                  >
                    {(event) => (
                      <IncidentTimelineEventCard event={event} variant={props.eventCardVariant} />
                    )}
                  </PlatformWindowedList>
                </div>
              </Show>
              <Show when={events().length > 0 && filteredEvents().length === 0}>
                <div class="flex flex-wrap items-center gap-2">
                  <p class="text-xs text-muted">{getAlertTimelineFilterEmptyState().text}</p>
                  <button
                    type="button"
                    class="inline-flex min-h-11 items-center rounded-md border border-border bg-surface px-2.5 py-1 text-xs font-medium text-blue-700 transition-colors hover:bg-surface-hover focus:outline-hidden focus-visible:ring-2 focus-visible:ring-blue-500 sm:min-h-0 dark:text-blue-300"
                    onClick={() => props.setFilters(new Set(INCIDENT_EVENT_TYPES))}
                  >
                    Show all events
                  </button>
                </div>
              </Show>
              <Show when={events().length === 0}>
                <p class="text-xs text-muted">{getAlertTimelineEmptyState().text}</p>
              </Show>
              <Show when={canAddNote()}>
                <div class="flex flex-col gap-2 sm:flex-row sm:items-center">
                  <div class="min-w-0 flex-1">
                    <FormTextarea
                      label={getAlertTimelineNoteLabel()}
                      labelClass="sr-only"
                      fieldBaseClass="contents"
                      textareaBaseClass={getAlertIncidentNoteTextareaClass()}
                      rows={1}
                      placeholder={getAlertTimelineNotePlaceholder()}
                      value={props.noteDraft()}
                      onInput={(event) => props.onNoteDraftChange(event.currentTarget.value)}
                    />
                  </div>
                  <div class="flex shrink-0 justify-end">
                    <Button
                      size="sm"
                      class={getAlertIncidentNoteSaveButtonClass()}
                      disabled={props.noteSaving() || !props.noteDraft().trim()}
                      aria-busy={props.noteSaving()}
                      onClick={() => props.onSaveNote()}
                    >
                      {getAlertTimelineSaveNoteLabel(props.noteSaving())}
                    </Button>
                  </div>
                </div>
              </Show>
            </div>
          );
        }}
      </Show>
      <Show when={!props.loading() && !timeline() && !props.error()}>
        <p class="text-xs text-muted" role="status">
          {getAlertTimelineUnavailableState().text}
        </p>
      </Show>
    </>
  );
}
