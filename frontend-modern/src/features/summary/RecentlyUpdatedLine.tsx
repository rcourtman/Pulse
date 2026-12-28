import { A } from '@solidjs/router';
import { Show, createMemo } from 'solid-js';
import CircleCheckIcon from 'lucide-solid/icons/circle-check';
import { recentlyUpdated, updateProgressRows } from '@/features/softwareUpdates/updateProgress';
import { PATROL_PATH, SOFTWARE_UPDATES_PATH } from '@/routing/resourceLinks';
import { patrolUpdatesStore } from '@/stores/patrolUpdates';
import { updateActionsStore } from '@/stores/updateActions';
import { isFeatureAvailable } from '@/utils/featureReleases';
import { useRelativeTimeNow } from '@/utils/relativeTimeClock';

/** Says what Pulse has updated lately, and goes away by itself the day after. */
export function RecentlyUpdatedLine() {
  patrolUpdatesStore.use();
  updateActionsStore.use();
  const now = useRelativeTimeNow();
  const recent = createMemo(() =>
    recentlyUpdated(
      updateProgressRows({
        subjects: patrolUpdatesStore.subjects(),
        stopped: patrolUpdatesStore.stopped(),
        actions: updateActionsStore.all(),
        now: now(),
      }),
      now(),
    ),
  );
  return (
    <Show when={recent()}>
      {(line) => (
        <A
          href={isFeatureAvailable('softwareUpdates') ? SOFTWARE_UPDATES_PATH : PATROL_PATH}
          class="flex min-h-11 items-center gap-1.5 text-sm text-muted hover:underline sm:min-h-0"
          data-testid="summary-recently-updated"
        >
          <CircleCheckIcon
            class="size-4 shrink-0 text-emerald-600 dark:text-emerald-400"
            aria-hidden="true"
          />
          <span>
            {line().text}
            <Show when={line().failed}>
              {(count) => (
                <span class="font-medium text-amber-800 dark:text-amber-300">
                  . {count()} failed
                </span>
              )}
            </Show>
          </span>
        </A>
      )}
    </Show>
  );
}
