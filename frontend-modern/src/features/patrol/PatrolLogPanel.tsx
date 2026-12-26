import { A } from '@solidjs/router';
import { For, Show, createEffect, createMemo, createSignal, on, type Component } from 'solid-js';
import { getPatrolLog, type PatrolLogEntry } from '@/api/patrol';
import { Button } from '@/components/shared/Button';
import { InlineNotice } from '@/components/shared/InlineNotice';
import { SelectablePillButton } from '@/components/shared/SelectablePillButton';
import { StatusDot } from '@/components/shared/StatusDot';
import { patrolRoundsStore } from '@/stores/patrolRounds';
import { formatRelativeTime } from '@/utils/format';
import { useRelativeTimeNow } from '@/utils/relativeTimeClock';
import type { StatusIndicatorVariant } from '@/utils/status';
import { isPatrolReadUnavailable } from './patrolReadAccess';
import { patrolRoundCheckLabel } from './patrolRoundsPresentation';
import { sessionCanActOnPatrolActions } from './patrolSessionAccess';
import { buildPatrolWorkspacePath } from './patrolWorkspaceRouting';
import { usePatrolResourceName } from './usePatrolResourceName';

const PREVIEW = 12;
const UPDATES: ReadonlySet<PatrolLogEntry['kind']> = new Set(['updated', 'failed', 'skipped']);

const VARIANT: Record<PatrolLogEntry['kind'], StatusIndicatorVariant> = {
  started: 'info',
  problem: 'warning',
  cleared: 'success',
  changed: 'muted',
  updated: 'success',
  failed: 'danger',
  skipped: 'warning',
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

const LogEntry: Component<{
  entry: PatrolLogEntry;
  Name: ReturnType<typeof usePatrolResourceName>;
}> = (props) => {
  const now = useRelativeTimeNow();
  return (
    <li class="flex items-start gap-3 px-4 py-2.5 text-sm sm:px-5">
      <StatusDot variant={VARIANT[props.entry.kind]} class="mt-1.5" />
      <p class="min-w-0 flex-1 wrap-break-word text-muted">
        <Show when={props.entry.name}>
          <span class="font-medium text-base-content">
            <props.Name id={props.entry.resource_id} name={props.entry.name!} />
          </span>
          :{' '}
        </Show>
        {describe(props.entry)}
      </p>
      <time
        dateTime={props.entry.at}
        title={new Date(props.entry.at).toLocaleString()}
        class="shrink-0 text-xs text-muted"
      >
        {formatRelativeTime(props.entry.at, { now: now() })}
      </time>
    </li>
  );
};

/** Reads the log now, and again whenever Patrol finishes a round. */
function usePatrolLog() {
  const [entries, setEntries] = createSignal<PatrolLogEntry[]>([]);
  // An empty log and one that never arrived are different things to say.
  const [state, setState] = createSignal<'reading' | 'read' | 'failed' | 'hidden'>('reading');
  const load = async () => {
    try {
      setEntries(await getPatrolLog());
      setState('read');
    } catch (cause) {
      // Without permission, or on an older server, there is no log to speak of.
      setState(isPatrolReadUnavailable(cause) ? 'hidden' : 'failed');
    }
  };
  createEffect(
    on(
      () => patrolRoundsStore.rounds()?.completed_at,
      () => void load(),
    ),
  );
  return { entries, state, load };
}

const LogUnread: Component<{ onRetry: () => void; class?: string }> = (props) => (
  <InlineNotice
    tone="warning"
    role="alert"
    class={props.class}
    actionLabel="Try again"
    actionOnClick={props.onRetry}
  >
    Pulse could not load what Patrol did. This does not mean it did nothing.
  </InlineNotice>
);

const RECENT_MS = 7 * 24 * 60 * 60_000;
const HANDLED = 4;

/** What Patrol did by itself this week, and where to hand it more. */
export const PatrolHandledPanel: Component = () => {
  const now = useRelativeTimeNow();
  const { entries, state, load } = usePatrolLog();
  const Name = usePatrolResourceName();
  const handled = createMemo(() =>
    entries().filter(
      (entry) =>
        (entry.kind === 'updated' || entry.kind === 'failed') &&
        now() - Date.parse(entry.at) < RECENT_MS,
    ),
  );
  const canHandOver = createMemo(
    () => sessionCanActOnPatrolActions() && (patrolRoundsStore.rounds()?.total ?? 0) > 0,
  );
  const linkClass = `inline-flex items-center text-blue-600 underline-offset-2 hover:underline dark:text-blue-400 min-h-11 sm:min-h-0`;

  return (
    <Show
      when={
        patrolRoundsStore.on() &&
        state() !== 'reading' &&
        (handled().length > 0 || state() === 'failed' || (state() === 'read' && canHandOver()))
      }
    >
      <section
        aria-labelledby="patrol-handled-title"
        class="rounded-lg border border-border bg-surface"
        data-testid="patrol-handled"
      >
        <h2
          id="patrol-handled-title"
          class="border-b border-border px-4 py-3 text-sm font-semibold text-base-content sm:px-5"
        >
          Done for you this week
        </h2>
        <Show when={state() === 'failed'}>
          <LogUnread class="m-3" onRetry={() => void load()} />
        </Show>
        <Show
          when={handled().length > 0}
          fallback={
            <Show when={state() !== 'failed'}>
              <div class="px-4 py-3 text-sm text-muted sm:px-5">
                <p>
                  Nothing yet. Patrol can install updates while you sleep. For a VM or container it
                  waits for a recent backup first.
                </p>
                <A href={buildPatrolWorkspacePath('protection')} class={linkClass}>
                  Choose what it keeps updated
                </A>
              </div>
            </Show>
          }
        >
          <ol class="divide-y divide-border">
            <For each={handled().slice(0, HANDLED)}>
              {(entry) => <LogEntry entry={entry} Name={Name} />}
            </For>
          </ol>
          <p class="border-t border-border px-4 py-2 text-sm sm:px-5">
            <A href={buildPatrolWorkspacePath('activity')} class={linkClass}>
              {handled().length > HANDLED
                ? `See all ${handled().length}`
                : 'See everything Patrol noticed'}
            </A>
          </p>
        </Show>
      </section>
    </Show>
  );
};

/** What Patrol noticed and did, newest first. */
export const PatrolLogPanel: Component = () => {
  const { entries, state, load } = usePatrolLog();
  const Name = usePatrolResourceName();
  const [showsAll, setShowsAll] = createSignal(false);
  const [onlyUpdates, setOnlyUpdates] = createSignal(false);
  const updates = createMemo(() => entries().filter((entry) => UPDATES.has(entry.kind)));
  const listed = createMemo(() => (onlyUpdates() ? updates() : entries()));
  const visible = createMemo(() => (showsAll() ? listed() : listed().slice(0, PREVIEW)));

  return (
    <Show when={entries().length > 0 || state() === 'failed'}>
      <section
        aria-labelledby="patrol-log-title"
        class="rounded-lg border border-border bg-surface"
        data-testid="patrol-log"
      >
        <div class="flex flex-wrap items-center justify-between gap-x-3 gap-y-2 border-b border-border px-4 py-3 sm:px-5">
          <h2 id="patrol-log-title" class="text-sm font-semibold text-base-content">
            What Patrol noticed and did
          </h2>
          <Show when={updates().length > 0 && updates().length < entries().length}>
            <div role="group" aria-label="Show" class="flex gap-1">
              <SelectablePillButton
                active={!onlyUpdates()}
                class="min-h-11 sm:min-h-0"
                onClick={() => setOnlyUpdates(false)}
              >
                Everything
              </SelectablePillButton>
              <SelectablePillButton
                active={onlyUpdates()}
                class="min-h-11 sm:min-h-0"
                onClick={() => setOnlyUpdates(true)}
              >
                Updates
              </SelectablePillButton>
            </div>
          </Show>
        </div>
        <Show when={state() === 'failed'}>
          <LogUnread class="m-3" onRetry={() => void load()} />
        </Show>
        <ol class="divide-y divide-border">
          <For each={visible()}>{(entry) => <LogEntry entry={entry} Name={Name} />}</For>
        </ol>
        <Show when={!showsAll() && listed().length > PREVIEW}>
          <div class="border-t border-border px-2 py-1 sm:px-3">
            <Button
              variant="ghost"
              size="sm"
              class="min-h-11 sm:min-h-0"
              onClick={() => setShowsAll(true)}
            >
              Show all {listed().length}
            </Button>
          </div>
        </Show>
      </section>
    </Show>
  );
};
