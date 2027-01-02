import { A } from '@solidjs/router';
import { For, Show, createEffect, createMemo, createSignal, on, type Component } from 'solid-js';
import { getPatrolLog, type PatrolLogEntry } from '@/api/patrol';
import { Button } from '@/components/shared/Button';
import { InlineNotice } from '@/components/shared/InlineNotice';
import { SelectablePillButton } from '@/components/shared/SelectablePillButton';
import { StatusDot } from '@/components/shared/StatusDot';
import { patrolRoundsStore } from '@/stores/patrolRounds';
import { showRest } from '@/utils/focusRescue';
import { formatRelativeTime } from '@/utils/format';
import { useRelativeTimeNow } from '@/utils/relativeTimeClock';
import type { StatusIndicatorVariant } from '@/utils/status';
import { PatrolCard, PatrolDisclosure } from './PatrolCard';
import { isPatrolReadUnavailable } from './patrolReadAccess';
import { patrolRoundCheckLabel } from './patrolRoundsPresentation';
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

const RESULT: Record<PatrolLogEntry['kind'], string> = {
  started: 'First round',
  problem: 'Problem',
  cleared: 'Fine again',
  changed: 'Changed',
  updated: 'Updated',
  failed: 'Update failed',
  skipped: 'Update skipped',
};

const LogEntry: Component<{
  entry: PatrolLogEntry;
  Name: ReturnType<typeof usePatrolResourceName>;
}> = (props) => {
  const now = useRelativeTimeNow();
  const When = () => (
    <time
      dateTime={props.entry.at}
      title={new Date(props.entry.at).toLocaleString()}
      class="w-20 shrink-0 text-right text-xs text-muted"
    >
      {formatRelativeTime(props.entry.at, { now: now() })}
    </time>
  );
  return (
    <li class="@container @max-[14rem]:[&_summary]:flex-wrap @max-[14rem]:[&_summary>:last-child]:basis-full">
      <Show
        when={props.entry.name}
        fallback={
          <p class="flex min-h-11 flex-wrap items-center gap-x-2 py-1.5 pl-9 pr-3 text-sm sm:min-h-9 sm:pl-10 sm:pr-4 @max-xs:[&>time]:basis-full">
            <StatusDot variant={VARIANT[props.entry.kind]} />
            <span class="min-w-0 flex-1 wrap-break-word text-base-content">
              {describe(props.entry)}
            </span>
            <When />
          </p>
        }
      >
        <PatrolDisclosure
          variant={VARIANT[props.entry.kind]}
          title={
            <>
              <span class="font-medium text-base-content">{props.entry.name}</span>{' '}
              <Show when={props.entry.check && !UPDATES.has(props.entry.kind)}>
                <span class="ml-2 hidden text-xs text-muted sm:inline">
                  {patrolRoundCheckLabel(props.entry.check!)}
                </span>
              </Show>
            </>
          }
          aside={
            <span class="flex w-full items-center gap-2 @max-xs:flex-col @max-xs:items-end @max-xs:gap-0">
              <span>{RESULT[props.entry.kind]}</span>
              <When />
            </span>
          }
        >
          <p class="wrap-break-word text-muted">
            <props.Name id={props.entry.resource_id} name={props.entry.name!} />
            {': '}
            {describe(props.entry)}
          </p>
        </PatrolDisclosure>
      </Show>
    </li>
  );
};

/** Reads the log now, and again whenever Patrol finishes a round. */
function usePatrolLog() {
  const [entries, setEntries] = createSignal<PatrolLogEntry[]>([]);
  // An empty log and one that never arrived are different things to say.
  const [state, setState] = createSignal<'reading' | 'read' | 'failed' | 'hidden'>('reading');
  let latest = 0;
  const load = async () => {
    const request = ++latest;
    try {
      const log = await getPatrolLog();
      if (request !== latest) return;
      setEntries(log);
      setState('read');
    } catch (cause) {
      if (request !== latest) return;
      // Without permission, or on an older server, there is no log to speak of.
      const hidden = isPatrolReadUnavailable(cause);
      if (hidden) setEntries([]);
      setState(hidden ? 'hidden' : 'failed');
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

const LogUnread: Component<{ onRetry: () => void; retained: boolean }> = (props) => (
  <InlineNotice
    tone="warning"
    role="alert"
    class="m-3"
    actionLabel="Try again"
    actionOnClick={props.onRetry}
  >
    {props.retained
      ? 'Pulse could not refresh activity. Showing the last known entries.'
      : 'Pulse could not load what Patrol did. This does not mean it did nothing.'}
  </InlineNotice>
);

const RECENT_MS = 7 * 24 * 60 * 60_000;
const HANDLED = 4;

/** Updates Patrol tried to install. Skipped updates appear only in Activity. */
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
  const title = () => {
    const attempts = handled();
    if (attempts.length <= HANDLED) return 'Update attempts in the last 7 days';
    const failures = attempts.filter((entry) => entry.kind === 'failed').length;
    return `7-day update log · ${attempts.length} attempts${failures ? `, ${failures} failed` : ''}`;
  };

  return (
    <Show when={patrolRoundsStore.on() && (handled().length > 0 || state() === 'failed')}>
      <PatrolCard
        id="patrol-handled-title"
        title={title()}
        testId="patrol-handled"
        aside={
          <A
            href={buildPatrolWorkspacePath('activity')}
            class="inline-flex min-h-11 items-center text-blue-600 underline-offset-2 hover:underline sm:min-h-0 dark:text-blue-400"
          >
            See all activity
          </A>
        }
      >
        <Show when={state() === 'failed'}>
          <LogUnread retained={handled().length > 0} onRetry={() => void load()} />
        </Show>
        <ol class="divide-y divide-border">
          <For each={handled().slice(0, HANDLED)}>
            {(entry) => <LogEntry entry={entry} Name={Name} />}
          </For>
        </ol>
      </PatrolCard>
    </Show>
  );
};

/** What Patrol noticed and did, newest first. */
export const PatrolLogPanel: Component = () => {
  const { entries, state, load } = usePatrolLog();
  const Name = usePatrolResourceName();
  const [showsAll, setShowsAll] = createSignal(false);
  let list: HTMLOListElement | undefined;
  const [onlyUpdates, setOnlyUpdates] = createSignal(false);
  const updates = createMemo(() => entries().filter((entry) => UPDATES.has(entry.kind)));
  const canFilter = () => updates().length > 0 && updates().length < entries().length;
  const listed = createMemo(() => (canFilter() && onlyUpdates() ? updates() : entries()));
  const visible = createMemo(() => (showsAll() ? listed() : listed().slice(0, PREVIEW)));

  return (
    <Show when={entries().length > 0 || state() === 'failed'}>
      <PatrolCard
        id="patrol-log-title"
        title="What Patrol noticed and did"
        testId="patrol-log"
        aside={
          <Show when={canFilter()}>
            <div
              role="group"
              aria-label="Show"
              class="flex max-w-[calc(100vw-3rem)] flex-wrap justify-end gap-1"
            >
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
        }
      >
        <Show when={state() === 'failed'}>
          <LogUnread retained={entries().length > 0} onRetry={() => void load()} />
        </Show>
        <ol ref={list} class="divide-y divide-border">
          <For each={visible()}>{(entry) => <LogEntry entry={entry} Name={Name} />}</For>
        </ol>
        <Show when={!showsAll() && listed().length > PREVIEW}>
          <div class="border-t border-border px-2 py-1 sm:px-3">
            <Button
              variant="ghost"
              size="sm"
              class="min-h-11 sm:min-h-0"
              onClick={() => showRest(list, () => setShowsAll(true))}
            >
              Show all {listed().length}
            </Button>
          </div>
        </Show>
      </PatrolCard>
    </Show>
  );
};
