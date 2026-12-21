import { Show, type Component } from 'solid-js';
import { InlineNotice } from '@/components/shared/InlineNotice';
import type { AvailabilityCheckAttentionCue } from './availabilityViewPresentation';

export const AvailabilityCheckStaleNotice: Component<{
  cue: AvailabilityCheckAttentionCue | null;
}> = (props) => (
  <Show when={props.cue?.kind === 'stale' ? props.cue : null}>
    {(cue) => (
      <InlineNotice
        tone="warning"
        role="status"
        class="mb-3"
        data-testid="availability-check-stale-notice"
      >
        <strong class="font-semibold">{cue().drawerLead}</strong>{' '}
        <span aria-live="off" data-testid="availability-check-stale-notice-detail">
          {cue().drawerDetail}
        </span>
      </InlineNotice>
    )}
  </Show>
);
