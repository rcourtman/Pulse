import { Show, type Component } from 'solid-js';
import { patrolUpdatesStore } from '@/stores/patrolUpdates';

/** Says next to a waiting update what Patrol decided about it. */
export const PatrolUpdateMark: Component<{ resourceId: string; class?: string }> = (props) => (
  <Show when={patrolUpdatesStore.forResource(props.resourceId)}>
    {(hold) => (
      <span
        class={`text-xs ${hold().held ? 'font-medium text-amber-800 dark:text-amber-300' : 'text-muted'} ${props.class ?? ''}`}
        title={hold().detail}
        data-testid="patrol-update-mark"
      >
        {hold().label}
      </span>
    )}
  </Show>
);
