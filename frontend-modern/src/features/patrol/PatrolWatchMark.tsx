import { Show, createMemo, type Component } from 'solid-js';
import { PulsePatrolLogo } from '@/components/Brand/PulsePatrolLogo';
import { patrolWatchStore } from '@/stores/patrolWatches';
import { summarizePatrolWatches } from './patrolWatchPresentation';

const TONE_CLASSES = {
  ok: 'text-emerald-600 dark:text-emerald-400',
  attention: 'text-amber-600 dark:text-amber-400',
  idle: 'text-muted',
} as const;

/** Marks something Patrol has been asked to look after. */
export const PatrolWatchMark: Component<{ resourceId: string }> = (props) => {
  const summary = createMemo(() =>
    summarizePatrolWatches(patrolWatchStore.forResource(props.resourceId)),
  );
  return (
    <Show when={summary()}>
      {(value) => (
        <span
          class={`inline-flex shrink-0 ${TONE_CLASSES[value().tone]}`}
          title={value().label}
          data-testid="patrol-watch-mark"
        >
          <PulsePatrolLogo class="h-3.5 w-3.5" title={value().label} />
        </span>
      )}
    </Show>
  );
};
