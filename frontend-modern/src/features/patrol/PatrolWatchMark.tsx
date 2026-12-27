import { Show, createMemo, type Component } from 'solid-js';
import { StatusDot } from '@/components/shared/StatusDot';
import { patrolPresenceFor } from './patrolPresence';

/** Mark a resource row only when Patrol has something that needs attention. */
export const PatrolWatchMark: Component<{ resourceId: string }> = (props) => {
  const warning = createMemo(() => {
    const presence = patrolPresenceFor(props.resourceId);
    return presence?.tone === 'attention' ? presence : null;
  });
  return (
    <Show when={warning()}>
      {(value) => (
        <span
          class="inline-flex shrink-0 items-center"
          data-tone={value().tone}
          role="img"
          aria-label={value().label}
          title={value().label}
          data-testid="patrol-watch-mark"
        >
          <StatusDot variant="warning" size="xs" class="ring-1 ring-amber-700 dark:ring-surface" />
        </span>
      )}
    </Show>
  );
};
