import { For, Show, createEffect, createMemo, createSignal, on, type Component } from 'solid-js';
import { getPatrolLog, type PatrolLogEntry } from '@/api/patrol';
import { Button } from '@/components/shared/Button';
import { StatusDot } from '@/components/shared/StatusDot';
import { patrolRoundsStore } from '@/stores/patrolRounds';
import { formatRelativeTime } from '@/utils/format';
import { useRelativeTimeNow } from '@/utils/relativeTimeClock';
import type { StatusIndicatorVariant } from '@/utils/status';
import { patrolRoundCheckLabel } from './patrolRoundsPresentation';

const PREVIEW = 12;

const VARIANT: Record<PatrolLogEntry['kind'], StatusIndicatorVariant> = {
  started: 'info',
  problem: 'warning',
  cleared: 'success',
  updated: 'success',
  failed: 'danger',
};

const describe = (entry: PatrolLogEntry): string => {
  switch (entry.kind) {
    case 'started':
      return 'Patrol made its first round.';
    case 'cleared':
      return entry.summary
        ? `Fine again. ${entry.summary}`
        : `${patrolRoundCheckLabel(entry.check ?? '')} is fine again.`;
    default:
      return entry.summary ?? '';
  }
};

/** What Patrol noticed and did, newest first. */
export const PatrolLogPanel: Component = () => {
  const now = useRelativeTimeNow();
  const [entries, setEntries] = createSignal<PatrolLogEntry[]>([]);
  const [showsAll, setShowsAll] = createSignal(false);
  const visible = createMemo(() => (showsAll() ? entries() : entries().slice(0, PREVIEW)));

  createEffect(
    on(
      () => patrolRoundsStore.rounds()?.completed_at,
      () => {
        void getPatrolLog()
          .then(setEntries)
          .catch(() => undefined);
      },
    ),
  );

  return (
    <Show when={entries().length > 0}>
      <section
        aria-labelledby="patrol-log-title"
        class="rounded-lg border border-border bg-surface"
        data-testid="patrol-log"
      >
        <h2
          id="patrol-log-title"
          class="border-b border-border px-4 py-3 text-sm font-semibold text-base-content sm:px-5"
        >
          What Patrol noticed and did
        </h2>
        <ol class="divide-y divide-border">
          <For each={visible()}>
            {(entry) => (
              <li class="flex items-start gap-3 px-4 py-2.5 text-sm sm:px-5">
                <StatusDot variant={VARIANT[entry.kind]} class="mt-1.5" />
                <p class="min-w-0 flex-1 wrap-break-word text-muted">
                  <Show when={entry.name}>
                    <span class="font-medium text-base-content">{entry.name}</span>:{' '}
                  </Show>
                  {describe(entry)}
                </p>
                <time
                  dateTime={entry.at}
                  title={new Date(entry.at).toLocaleString()}
                  class="shrink-0 text-xs text-muted"
                >
                  {formatRelativeTime(entry.at, { now: now() })}
                </time>
              </li>
            )}
          </For>
        </ol>
        <Show when={!showsAll() && entries().length > PREVIEW}>
          <div class="border-t border-border px-2 py-1 sm:px-3">
            <Button
              variant="ghost"
              size="sm"
              class="min-h-11 sm:min-h-0"
              onClick={() => setShowsAll(true)}
            >
              Show all {entries().length}
            </Button>
          </div>
        </Show>
      </section>
    </Show>
  );
};
