import { Show, createMemo, type Component } from 'solid-js';
import { PulsePatrolLogo } from '@/components/Brand/PulsePatrolLogo';
import { StatusDot } from '@/components/shared/StatusDot';
import { patrolPresenceFor, type PatrolPresence } from './patrolPresence';

const quiet = (tone: PatrolPresence['tone']) => tone === 'idle' || tone === 'round';

/**
 * Marks something Patrol looks after. The mark keeps Patrol's colour. A problem
 * adds a warning dot. It is fainter where nobody gave Patrol an instruction, or
 * where the instruction is paused, and a phone leaves the faint one out: it is on
 * nearly every row there and took the room the row's name needs.
 */
export const PatrolWatchMark: Component<{ resourceId: string }> = (props) => {
  const presence = createMemo(() => patrolPresenceFor(props.resourceId));
  return (
    <Show when={presence()}>
      {(value) => (
        <span
          class={`relative inline-flex shrink-0 ${quiet(value().tone) ? 'max-sm:hidden' : ''}`}
          data-tone={value().tone}
          title={value().label}
          data-testid="patrol-watch-mark"
        >
          <PulsePatrolLogo
            class={`h-3.5 w-3.5 ${quiet(value().tone) ? 'opacity-60' : ''}`}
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
