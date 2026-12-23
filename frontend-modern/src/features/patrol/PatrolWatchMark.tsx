import { Show, createMemo, type Component } from 'solid-js';
import { PulsePatrolLogo } from '@/components/Brand/PulsePatrolLogo';
import { StatusDot } from '@/components/shared/StatusDot';
import { patrolPresenceFor } from './patrolPresence';

/**
 * Marks something Patrol looks after. The mark keeps Patrol's colour. A problem
 * adds a warning dot. It is fainter where nobody gave Patrol an instruction, or
 * where the instruction is paused.
 */
export const PatrolWatchMark: Component<{ resourceId: string }> = (props) => {
  const presence = createMemo(() => patrolPresenceFor(props.resourceId));
  return (
    <Show when={presence()}>
      {(value) => (
        <span
          class="relative inline-flex shrink-0"
          data-tone={value().tone}
          title={value().label}
          data-testid="patrol-watch-mark"
        >
          <PulsePatrolLogo
            class={`h-3.5 w-3.5 ${value().tone === 'idle' || value().tone === 'round' ? 'opacity-60' : ''}`}
            title={value().label}
          />
          <Show when={value().tone === 'attention'}>
            <StatusDot
              variant="warning"
              size="xs"
              class="absolute -right-0.5 -top-0.5 ring-1 ring-surface"
            />
          </Show>
        </span>
      )}
    </Show>
  );
};
