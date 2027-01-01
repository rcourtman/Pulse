import { focusIfLost } from '@/utils/focusIfLost';
import { Show, createEffect, createMemo, on, type Accessor } from 'solid-js';
import type { Incident } from '@/types/api';
import { filterIncidentEvents, INCIDENT_EVENT_TYPES } from '@/features/alerts/types';
import {
  IncidentEventFilterReset,
  IncidentEventFilters,
} from '@/components/Alerts/IncidentEventFilters';
import { IncidentRefreshButton } from '@/components/Alerts/IncidentRefreshButton';
import { IncidentTimelineEventCard } from '@/components/Alerts/IncidentTimelineEventCard';
import { Button } from '@/components/shared/Button';
import { FormTextarea } from '@/components/shared/FormTextarea';
import { PlatformWindowedList } from '@/features/platformPage/PlatformWindowedList';
import { t } from '@/i18n';
import { sessionCanWriteMonitoringMetadata } from '@/stores/sessionCapabilities';
import { presentationPolicyIsReadOnly } from '@/stores/sessionPresentationPolicy';
import {
  getAlertTimelineFailureState,
  getAlertTimelineSaveNoteLabel,
} from '@/utils/alertOverviewPresentation';
import {
  ALERT_INCIDENT_TIMELINE_HEADING_CLASS,
  ALERT_INCIDENT_TIMELINE_META_ROW_CLASS,
  type AlertIncidentEventFilterVariant,
  formatIncidentEvidenceTime,
  INCIDENT_HISTORY_PARTIAL,
  INCIDENT_HISTORY_LEGACY,
  getAlertIncidentStatusPresentation,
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
  let filterSummary: HTMLElement | undefined;
  const restoreEvents = () => {
    props.setFilters(new Set(INCIDENT_EVENT_TYPES));
    filterSummary?.focus();
  };
  // Saving empties the note, which disables its button and drops focus.
  let noteField: HTMLDivElement | undefined;
  createEffect(
    on(props.noteSaving, (saving, wasSaving) => {
      if (wasSaving && !saving) focusIfLost(() => noteField?.querySelector('textarea'));
    }),
  );
  const events = createMemo(() => timeline()?.events || []);
  const filteredEvents = createMemo(() => filterIncidentEvents(events(), props.filters()));
  // Mirrors POST /api/alerts/incidents/note (`ScopeMonitoringWrite`) and read-only policy.
  const canAddNote = () => !presentationPolicyIsReadOnly() && sessionCanWriteMonitoringMetadata();

  return (
    <>
      <Show when={props.loading() && timeline() === undefined && !props.error()}>
        <p class="text-xs text-muted" role="status">
          {t('alerts.timeline.loading')}
        </p>
      </Show>
      <Show when={timeline() || props.error()}>
        <div class="space-y-2">
          <div class="flex items-center justify-between gap-2">
            <div class="min-w-0 flex-1 wrap-anywhere">
              <Show when={timeline()}>
                {(loadedTimeline) => {
                  const statusPresentation = () =>
                    getAlertIncidentStatusPresentation(
                      loadedTimeline().status,
                      loadedTimeline().acknowledged,
                    );
                  return (
                    <div class={ALERT_INCIDENT_TIMELINE_META_ROW_CLASS}>
                      <span class={ALERT_INCIDENT_TIMELINE_HEADING_CLASS}>
                        {t('alerts.timeline.heading')}
                      </span>
                      <span class={statusPresentation().className}>
                        {statusPresentation().label === 'acknowledged'
                          ? t('alerts.timeline.acknowledged')
                          : statusPresentation().label}
                      </span>
                      <Show
                        when={
                          loadedTimeline().acknowledged &&
                          statusPresentation().label !== 'acknowledged'
                        }
                      >
                        <span class="px-2 py-0.5 rounded-sm bg-emerald-100 text-emerald-700 dark:bg-emerald-900/25 dark:text-emerald-300">
                          {t('alerts.timeline.acknowledged')}
                        </span>
                      </Show>
                      <Show when={formatIncidentEvidenceTime(loadedTimeline().openedAt)}>
                        {(openedAt) => (
                          <time dateTime={loadedTimeline().openedAt}>
                            {t('alerts.timeline.openedAt', { openedAt: openedAt() })}
                          </time>
                        )}
                      </Show>
                      <Show when={formatIncidentEvidenceTime(loadedTimeline().closedAt)}>
                        {(closedAt) => (
                          <time dateTime={loadedTimeline().closedAt as string}>
                            {t('alerts.timeline.closedAt', { closedAt: closedAt() })}
                          </time>
                        )}
                      </Show>
                    </div>
                  );
                }}
              </Show>
              <Show when={!props.loading() && props.error()}>
                <p class="text-xs text-red-700 dark:text-red-400" role="alert">
                  {getAlertTimelineFailureState().text}
                </p>
              </Show>
            </div>
            <IncidentRefreshButton
              loading={props.loading()}
              failed={props.error()}
              refreshLabel="Refresh timeline"
              onRefresh={props.onRetry}
            />
          </div>
          <Show when={timeline()}>
            <Show when={timeline()?.history?.hasMoreChanges}>
              <p class="text-xs text-muted" role="status">
                {INCIDENT_HISTORY_PARTIAL}
              </p>
            </Show>
            <Show when={timeline()?.history?.source === 'legacy_incident_memory'}>
              <p class="text-xs text-muted">{INCIDENT_HISTORY_LEGACY}</p>
            </Show>
            <Show when={events().length > 0}>
              <IncidentEventFilters
                summaryRef={(element) => {
                  filterSummary = element;
                }}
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
              <IncidentEventFilterReset onShowAll={restoreEvents} />
            </Show>
            <Show when={events().length === 0}>
              <p class="text-xs text-muted">{t('alerts.timeline.empty')}</p>
            </Show>
            <Show when={canAddNote()}>
              <div class="flex flex-col gap-2 sm:flex-row sm:items-center">
                <div ref={noteField} class="min-w-0 flex-1">
                  <FormTextarea
                    label={t('alerts.timeline.noteLabel')}
                    labelClass="sr-only"
                    fieldBaseClass="contents"
                    textareaBaseClass="w-full rounded-sm border border-border bg-surface p-2 text-xs text-base-content"
                    rows={1}
                    placeholder={t('alerts.timeline.notePlaceholder')}
                    value={props.noteDraft()}
                    onInput={(event) => props.onNoteDraftChange(event.currentTarget.value)}
                  />
                </div>
                <div class="flex shrink-0 justify-end">
                  <Button
                    size="sm"
                    class="px-3 py-1.5 text-xs font-medium border rounded-md transition-all bg-surface text-base-content border-border hover:bg-surface-hover disabled:opacity-50 disabled:cursor-not-allowed"
                    disabled={props.noteSaving() || !props.noteDraft().trim()}
                    aria-busy={props.noteSaving()}
                    onClick={() => props.onSaveNote()}
                  >
                    {getAlertTimelineSaveNoteLabel(props.noteSaving())}
                  </Button>
                </div>
              </div>
            </Show>
          </Show>
        </div>
      </Show>
      <Show when={!timeline() && !props.error() && (!props.loading() || timeline() === null)}>
        <div class="flex items-center justify-between gap-2">
          <p class="min-w-0 text-xs text-muted" role="status">
            {t('alerts.timeline.unavailable')}
          </p>
          <IncidentRefreshButton
            loading={props.loading()}
            failed={false}
            refreshLabel="Refresh timeline"
            onRefresh={props.onRetry}
          />
        </div>
      </Show>
    </>
  );
}
