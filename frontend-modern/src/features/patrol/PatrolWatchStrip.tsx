import { Show, createMemo, type Component } from 'solid-js';
import { A } from '@solidjs/router';
import XIcon from 'lucide-solid/icons/x';
import { PulsePatrolLogo } from '@/components/Brand/PulsePatrolLogo';
import { Button } from '@/components/shared/Button';
import { patrolWatchStore } from '@/stores/patrolWatches';
import { formatRelativeTime } from '@/utils/format';
import { createLocalStorageBooleanSignal } from '@/utils/localStorage';
import { useRelativeTimeNow } from '@/utils/relativeTimeClock';
import { sessionCanManagePatrolObjectives } from './patrolSessionAccess';
import { countPatrolWatches, describePatrolWatchCount } from './patrolWatchPresentation';
import { buildPatrolWorkspacePath } from './patrolWorkspaceRouting';

const TIP_DISMISSED_KEY = 'pulse-patrol-watch-tip-dismissed';

const LINK_CLASS =
  'inline-flex min-h-11 items-center font-medium text-blue-600 underline-offset-2 hover:underline sm:min-h-0 dark:text-blue-400';

/** One line on a platform page: what Patrol is looking after there. */
export const PatrolWatchStrip: Component<{ resourceIds: readonly string[] }> = (props) => {
  patrolWatchStore.use();
  const now = useRelativeTimeNow();
  const [tipDismissed, setTipDismissed] = createLocalStorageBooleanSignal(TIP_DISMISSED_KEY, false);
  const count = createMemo(() => {
    const here = new Set(props.resourceIds);
    return countPatrolWatches(
      patrolWatchStore
        .all()
        .filter((objective) => objective.scope.resource_ids.some((id) => here.has(id))),
    );
  });
  const showTip = () =>
    count().active === 0 &&
    props.resourceIds.length > 0 &&
    !tipDismissed() &&
    sessionCanManagePatrolObjectives();

  return (
    <Show when={patrolWatchStore.loaded() && (count().active > 0 || showTip())}>
      <div
        class="flex items-center gap-2 rounded-lg border border-border bg-surface px-3 py-2 text-sm"
        data-testid="patrol-watch-strip"
      >
        <PulsePatrolLogo class="h-4 w-4 shrink-0 text-blue-600 dark:text-blue-400" decorative />
        <Show
          when={count().active > 0}
          fallback={
            <>
              <p class="min-w-0 flex-1 text-muted">
                Patrol can look after things here. Open a VM or container and choose Patrol to tell
                it what to watch.
              </p>
              <Button
                variant="ghost"
                size="icon"
                aria-label="Dismiss Patrol tip"
                onClick={() => setTipDismissed(true)}
              >
                <XIcon class="h-4 w-4" aria-hidden="true" />
              </Button>
            </>
          }
        >
          <p class="flex min-w-0 flex-1 flex-wrap items-center gap-x-2 text-muted">
            <span class="text-base-content">{describePatrolWatchCount(count(), 'here')}.</span>
            <Show when={count().lastCheckedAt}>
              {(checkedAt) => (
                <span>Last look {formatRelativeTime(checkedAt(), { now: now() })}.</span>
              )}
            </Show>
            <Show when={count().attention > 0}>
              <span class="font-medium text-amber-700 dark:text-amber-300">
                {count().attention} {count().attention === 1 ? 'needs' : 'need'} attention.
              </span>
            </Show>
          </p>
          <A href={buildPatrolWorkspacePath('protection')} class={LINK_CLASS}>
            Open Patrol
          </A>
        </Show>
      </div>
    </Show>
  );
};
