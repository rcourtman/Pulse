import { Show } from 'solid-js';
import type { IncidentEvent } from '@/types/api';
import {
  ALERT_INCIDENT_TIMELINE_HEADING_CLASS,
  ALERT_INCIDENT_TIMELINE_META_ROW_CLASS,
  ALERT_INCIDENT_TIMELINE_OUTPUT_CLASS,
  formatIncidentEvidenceTime,
  INCIDENT_EVIDENCE_DETAILS,
  INCIDENT_TIME_UNAVAILABLE,
  getAlertIncidentTimelineEventCardClass,
} from '@/utils/alertIncidentPresentation';

interface IncidentTimelineEventCardProps {
  event: IncidentEvent;
  variant: 'surface' | 'alt';
}

function getEventDetail(event: IncidentEvent, key: 'note' | 'command' | 'output_excerpt') {
  const value = event.details?.[key];
  if (typeof value !== 'string') {
    return null;
  }

  const trimmed = value.trim();
  return trimmed.length > 0 ? trimmed : null;
}

export function IncidentTimelineEventCard(props: IncidentTimelineEventCardProps) {
  const note = () => getEventDetail(props.event, 'note');
  const command = () => getEventDetail(props.event, 'command');
  const outputExcerpt = () => getEventDetail(props.event, 'output_excerpt');

  const formattedTimestamp = () => formatIncidentEvidenceTime(props.event.timestamp);

  return (
    <div class={getAlertIncidentTimelineEventCardClass(props.variant)}>
      <div class={ALERT_INCIDENT_TIMELINE_META_ROW_CLASS}>
        <span class={ALERT_INCIDENT_TIMELINE_HEADING_CLASS}>{props.event.summary}</span>
        <Show when={formattedTimestamp()} fallback={<span>{INCIDENT_TIME_UNAVAILABLE}</span>}>
          {(timestamp) => <time dateTime={props.event.timestamp}>{timestamp()}</time>}
        </Show>
      </div>
      <Show when={props.event.evidence}>
        {(evidence) => {
          const observedAt = () => formatIncidentEvidenceTime(evidence().observedAt);
          const occurredAt = () => formatIncidentEvidenceTime(evidence().occurredAt);
          return (
            <details class="text-xs text-muted mt-2">
              <summary class="cursor-pointer rounded-sm py-3.5 focus-visible:outline-solid focus-visible:outline-2 focus-visible:outline-offset-2 sm:py-0">
                {INCIDENT_EVIDENCE_DETAILS}
              </summary>
              <dl class="mt-2 grid grid-cols-[auto_minmax(0,1fr)] gap-x-3 gap-y-1 wrap-break-word">
                <dt>Observed</dt>
                <dd>
                  <Show when={observedAt()} fallback={INCIDENT_TIME_UNAVAILABLE}>
                    {(formatted) => <time dateTime={evidence().observedAt}>{formatted()}</time>}
                  </Show>
                </dd>
                <dt>Occurred</dt>
                <dd>
                  <Show when={occurredAt()} fallback={INCIDENT_TIME_UNAVAILABLE}>
                    {(formatted) => <time dateTime={evidence().occurredAt}>{formatted()}</time>}
                  </Show>
                </dd>
                <dt>Source</dt>
                <dd>{evidence().sourceAdapter || evidence().sourceType || 'Unknown'}</dd>
                <Show when={evidence().actor}>
                  <dt>Recorded actor</dt>
                  <dd>{evidence().actor}</dd>
                </Show>
                <dt>Record</dt>
                <dd>{evidence().id}</dd>
              </dl>
            </details>
          );
        }}
      </Show>
      <Show when={note()}>
        <p class="mt-1 text-xs text-base-content whitespace-pre-wrap">{note()}</p>
      </Show>
      <Show when={command()}>
        <p class="mt-1 font-mono text-xs text-base-content">{command()}</p>
      </Show>
      <Show when={outputExcerpt()}>
        <p class={ALERT_INCIDENT_TIMELINE_OUTPUT_CLASS}>{outputExcerpt()}</p>
      </Show>
    </div>
  );
}
