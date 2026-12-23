import { Show, createMemo, type Component } from 'solid-js';
import { PulsePatrolLogo } from '@/components/Brand/PulsePatrolLogo';
import { StatusDot } from '@/components/shared/StatusDot';
import { patrolWatchStore } from '@/stores/patrolWatches';
import { summarizePatrolWatches } from './patrolWatchPresentation';

/**
 * Marks something Patrol has been asked to look after. The mark keeps Patrol's
 * colour. A problem adds a warning dot, and a paused watch fades it.
 */
export const PatrolWatchMark: Component<{ resourceId: string }> = (props) => {
  const summary = createMemo(() =>
    summarizePatrolWatches(patrolWatchStore.forResource(props.resourceId)),
  );
  return (
    <Show when={summary()}>
      {(value) => (
        <span
          class="relative inline-flex shrink-0"
          data-tone={value().tone}
          title={value().label}
          data-testid="patrol-watch-mark"
        >
          <PulsePatrolLogo
            class={`h-3.5 w-3.5 ${value().tone === 'idle' ? 'opacity-50' : ''}`}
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
