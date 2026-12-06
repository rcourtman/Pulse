import { Show } from 'solid-js';
import type { IncidentEvent } from '@/types/api';
import {
  formatIncidentEvidenceTime,
  INCIDENT_EVIDENCE_DETAILS,
  INCIDENT_TIME_UNAVAILABLE,
  getAlertIncidentTimelineCommandClass,
  getAlertIncidentTimelineDetailClass,
  getAlertIncidentTimelineEventCardClass,
  getAlertIncidentTimelineHeadingClass,
  getAlertIncidentTimelineMetaRowClass,
  getAlertIncidentTimelineOutputClass,
} from '@/utils/alertIncidentPresentation';

export interface IncidentTimelineEventCardProps {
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
      <div class={getAlertIncidentTimelineMetaRowClass()}>
        <span class={getAlertIncidentTimelineHeadingClass()}>{props.event.summary}</span>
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
              <summary class="cursor-pointer rounded-sm focus-visible:outline-solid focus-visible:outline-2 focus-visible:outline-offset-2">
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
        <p class={getAlertIncidentTimelineDetailClass()}>{note()}</p>
      </Show>
      <Show when={command()}>
        <p class={getAlertIncidentTimelineCommandClass()}>{command()}</p>
      </Show>
      <Show when={outputExcerpt()}>
        <p class={getAlertIncidentTimelineOutputClass()}>{outputExcerpt()}</p>
      </Show>
    </div>
  );
}
