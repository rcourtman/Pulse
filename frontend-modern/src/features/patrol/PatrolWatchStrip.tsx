import { Show, createMemo, type Component } from 'solid-js';
import { A } from '@solidjs/router';
import { PulsePatrolLogo } from '@/components/Brand/PulsePatrolLogo';
import { patrolRoundsStore } from '@/stores/patrolRounds';
import { patrolWatchStore } from '@/stores/patrolWatches';
import { formatRelativeTime } from '@/utils/format';
import { useRelativeTimeNow } from '@/utils/relativeTimeClock';
import { patrolPresenceFor, usePatrolPresence } from './patrolPresence';
import { countPatrolWatches, describePatrolWatchCount } from './patrolWatchPresentation';
import { buildPatrolWorkspacePath } from './patrolWorkspaceRouting';

const LINK_CLASS =
  'inline-flex min-h-11 items-center font-medium text-blue-600 underline-offset-2 hover:underline sm:min-h-0 dark:text-blue-400';

/** One line on a platform page: what Patrol is looking after there. */
export const PatrolWatchStrip: Component<{ resourceIds: readonly string[] }> = (props) => {
  usePatrolPresence();
  const now = useRelativeTimeNow();
  const looked = createMemo(
    () =>
      props.resourceIds.filter((id) => {
        const state = patrolRoundsStore.forResource(id)?.state;
        return state !== undefined && state !== 'unknown';
      }).length,
  );
  const watches = createMemo(() => {
    const here = new Set(props.resourceIds);
    return countPatrolWatches(
      patrolWatchStore
        .all()
        .filter((objective) => objective.scope.resource_ids.some((id) => here.has(id))),
    );
  });
  const attention = createMemo(
    () => props.resourceIds.filter((id) => patrolPresenceFor(id)?.tone === 'attention').length,
  );
  const checkedAt = () =>
    looked() > 0 ? patrolRoundsStore.rounds()?.completed_at : watches().lastCheckedAt;

  return (
    <Show when={looked() > 0 || watches().active > 0}>
      <div
        class="flex items-center gap-2 rounded-lg border border-patrol-edge bg-patrol-tint px-3 py-2 text-sm max-sm:py-0"
        data-testid="patrol-watch-strip"
      >
        <PulsePatrolLogo class="h-4 w-4 shrink-0" decorative />
        <p class="flex min-w-0 flex-1 flex-wrap items-center gap-x-2 text-muted">
          <span class="text-base-content">
            <Show when={looked() > 0} fallback={`${describePatrolWatchCount(watches(), 'here')}.`}>
              Patrol is looking after {looked()} {looked() === 1 ? 'thing' : 'things'}
              <span class="max-sm:hidden"> here</span>.
            </Show>
          </span>
          <Show when={checkedAt()}>
            {(at) => (
              <span class="max-sm:hidden">
                Last look {formatRelativeTime(at(), { now: now() })}.
              </span>
            )}
          </Show>
          <Show when={attention() > 0}>
            <span class="font-medium text-amber-700 dark:text-amber-300">
              {attention()} {attention() === 1 ? 'needs' : 'need'} you.
            </span>
          </Show>
        </p>
        <A href={buildPatrolWorkspacePath('inbox')} class={LINK_CLASS}>
          Open Patrol
        </A>
      </div>
    </Show>
  );
};
