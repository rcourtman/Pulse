import { Show, createMemo, type Component } from 'solid-js';
import { PulsePatrolLogo } from '@/components/Brand/PulsePatrolLogo';
import { pageWaitsToBeAdded } from '@/features/firstSystem/optionalPages';
import { StatusDot } from '@/components/shared/StatusDot';
import { patrolPresenceFor, type PatrolPresence } from './patrolPresence';

const quiet = (tone: PatrolPresence['tone']) => tone === 'idle' || tone === 'round';

/**
 * Marks something Patrol looks after. The mark keeps Patrol's colour. A problem
 * adds a warning dot. It is fainter where nobody gave Patrol an instruction, or
 * where the instruction is paused. A phone needs that room for the row's name, so
 * it leaves the faint mark out and shows a problem as its dot alone.
 */
export const PatrolWatchMark: Component<{ resourceId: string }> = (props) => {
  const presence = createMemo(() => {
    const found = patrolPresenceFor(props.resourceId);
    // Until somebody adds Patrol, only what needs them shows.
    return found && quiet(found.tone) && pageWaitsToBeAdded('patrol') ? null : found;
  });
  return (
    <Show when={presence()}>
      {(value) => (
        <span
          class={`relative inline-flex shrink-0 items-center ${quiet(value().tone) ? 'max-sm:hidden' : ''}`}
          data-tone={value().tone}
          role="img"
          aria-label={value().label}
          title={value().label}
          data-testid="patrol-watch-mark"
        >
          <PulsePatrolLogo
            class={`h-3.5 w-3.5 max-sm:hidden ${quiet(value().tone) ? 'opacity-60' : ''}`}
            decorative
          />
          <Show when={value().tone === 'attention'}>
            <StatusDot
              variant="warning"
              size="xs"
              class="ring-1 ring-surface sm:absolute sm:-right-0.5 sm:-top-0.5"
            />
          </Show>
        </span>
      )}
    </Show>
  );
};
