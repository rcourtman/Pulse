import { A, useLocation } from '@solidjs/router';
import {
  For,
  Match,
  Show,
  Switch,
  createEffect,
  createMemo,
  createSignal,
  type Component,
  type JSX,
} from 'solid-js';
import ChevronRightIcon from 'lucide-solid/icons/chevron-right';
import CheckIcon from 'lucide-solid/icons/check';
import { Button, ButtonLink } from '@/components/shared/Button';
import { InlineNotice } from '@/components/shared/InlineNotice';
import { MetadataBadge } from '@/components/shared/MetadataBadge';
import { StatusDot } from '@/components/shared/StatusDot';
import type { PatrolRoundReason } from '@/api/patrol';
import { aiIntelligenceStore, type UnifiedFinding } from '@/stores/aiIntelligence';
import { summaryListsNeeds } from '@/stores/patrolAvailability';
import { patrolRoundsStore } from '@/stores/patrolRounds';
import {
  getFindingTitlePresentation,
  getPatrolFindingActionableState,
  isPatrolRuntimeFinding,
} from '@/utils/aiFindingPresentation';
import { showError } from '@/utils/toast';
import {
  acceptedPatrolRoundIssues,
  describePatrolRoundInterval,
  isPressingPatrolCheck,
  namePatrolThings,
  patrolRoundCheckLabel,
  patrolRoundName,
  sortPatrolRoundChecks,
  type PatrolRoundIssue,
  type PatrolRoundIssueGroup,
} from './patrolRoundsPresentation';
import { patrolCheckTotals } from './patrolNeeds';
import { activePatrolFindings, listedPatrolRound, patrolNeeds } from './patrolPresence';
import {
  sessionCanActOnPatrolActions,
  sessionCanManagePatrolObjectives,
} from './patrolSessionAccess';
import { usePatrolResources } from './usePatrolResourceName';
import {
  buildPatrolWorkspacePath,
  KEEP_UPDATED_QUERY,
  KEEP_UPDATED_SECURITY,
} from './patrolWorkspaceRouting';

const LINK_CLASS = 'text-blue-600 underline-offset-2 hover:underline dark:text-blue-400';
const PREVIEW = 8;
const TOUCH = 'min-h-11 sm:min-h-0';

/** One problem, with the button that says it is fine, or that takes that back. */
const Issue: Component<{
  issue: PatrolRoundIssue;
  undo?: boolean;
  onError: (message: string) => void;
  children: JSX.Element;
}> = (props) => {
  const [busy, setBusy] = createSignal(false);
  const canChange = createMemo(() => sessionCanManagePatrolObjectives());
  const accept = async () => {
    setBusy(true);
    props.onError('');
    try {
      await patrolRoundsStore.change({
        resource_id: props.issue.resourceId,
        check: props.issue.check.id,
        accepted: !props.undo,
      });
    } catch (cause) {
      props.onError(
        cause instanceof Error && cause.message ? cause.message : 'Pulse could not save that.',
      );
    } finally {
      setBusy(false);
    }
  };
  return (
    <div class="flex flex-col gap-1 sm:flex-row sm:items-center sm:justify-between sm:gap-3">
      <p class="min-w-0 wrap-break-word text-sm">{props.children}</p>
      {/* A schedule that can't run is fixed or turned off, not waved through. */}
      <Show when={canChange() && (props.undo || props.issue.check.id !== 'automatic_updates')}>
        <Button
          variant="ghost"
          size="sm"
          class={`shrink-0 self-start sm:self-auto ${TOUCH}`}
          isLoading={busy()}
          title={
            props.undo
              ? undefined
              : 'Patrol stops asking about this until it has been fine and goes wrong again.'
          }
          aria-label={`${props.undo ? 'Ask me again' : 'This is fine'}: ${props.issue.name}, ${patrolRoundCheckLabel(props.issue.check.id)}`}
          onClick={() => void accept()}
        >
          {props.undo ? 'Ask me again' : 'This is fine'}
        </Button>
      </Show>
    </div>
  );
};

/** What somebody said is fine, and a way to take that back. */
const Accepted: Component<{ class: string; onError: (message: string) => void }> = (props) => {
  const { Name } = usePatrolResources();
  const accepted = createMemo(() => acceptedPatrolRoundIssues(patrolRoundsStore.rounds()));
  return (
    <Show when={accepted().length > 0}>
      <details class={props.class}>
        <summary class={`cursor-pointer text-xs text-muted ${TOUCH}`}>
          {accepted().length} you said {accepted().length === 1 ? 'is' : 'are'} fine
        </summary>
        <ul class="mt-2 space-y-1.5 pb-1">
          <For each={accepted()}>
            {(issue) => (
              <li>
                <Issue issue={issue} undo onError={props.onError}>
                  <Name id={issue.resourceId} name={issue.name} />
                  <span class="text-muted">: {issue.check.summary}</span>
                </Issue>
              </li>
            )}
          </For>
        </ul>
      </details>
    </Show>
  );
};

/**
 * Everything that needs somebody, whichever way Patrol noticed it. Where Summary
 * lists that, only what the AI model found is left, because it is dealt with here.
 */
export const PatrolRoundsPanel: Component<{
  /** What there is to say and do about a finding. Drawn once its row is open. */
  review?: (finding: UnifiedFinding) => JSX.Element;
  /** Setup is on screen and already says why the AI model cannot run. */
  showsSetup?: boolean;
}> = (props) => {
  const location = useLocation();
  const { Name, runsProxmox } = usePatrolResources();
  const [error, setError] = createSignal('');
  const rounds = patrolRoundsStore.rounds;
  const checked = () => listedPatrolRound() !== null;
  const needs = createMemo(() =>
    patrolNeeds().filter(
      (need) =>
        need.kind !== 'finding' || !props.showsSetup || !isPatrolRuntimeFinding(need.finding),
    ),
  );
  const unread = () => Boolean(aiIntelligenceStore.patrolFindingsError);
  const [showsAll, setShowsAll] = createSignal(false);
  // Rows keep their place on screen and stay open while the data behind them
  // is read again, so the list goes by key.
  const keys = createMemo(() => needs().map((need) => need.key), [], {
    equals: (a, b) => a.length === b.length && a.every((key, index) => key === b[index]),
  });
  const byKey = createMemo(() => new Map(needs().map((need) => [need.key, need] as const)));
  const visible = createMemo(() =>
    showsAll() || keys().length <= PREVIEW + 1 ? keys() : keys().slice(0, PREVIEW),
  );
  const unseen = createMemo(() => {
    const updates = rounds()?.checks.find((check) => check.id === KEEP_UPDATED_SECURITY);
    if (!updates || !checked()) return null;
    const total = updates.ok + updates.notes + updates.attention + updates.unknown;
    return updates.unknown > 0 ? { count: updates.unknown, total } : null;
  });
  const behind = createMemo(() => {
    const updates = rounds()?.checks.find((check) => check.id === KEEP_UPDATED_SECURITY);
    if (!checked()) return [];
    // A schedule that can't run is listed by itself, with what it needs.
    const scheduled = new Set(
      (rounds()?.resources ?? [])
        .filter((item) => item.issues?.some((issue) => issue.id === 'automatic_updates'))
        .map((item) => item.resource_id),
    );
    return (updates?.noted ?? [])
      .flatMap((note) => note.resource_ids)
      .filter((id) => !scheduled.has(id));
  });
  const Group = (props: { group: PatrolRoundIssueGroup }) => (
    <li class="flex items-start gap-3 px-4 py-3 sm:px-5" data-check={props.group.id}>
      <StatusDot variant="warning" class="mt-1.5" />
      <div class="min-w-0 flex-1">
        <Show
          when={props.group.issues.length > 1}
          fallback={
            <Issue issue={props.group.issues[0]} onError={setError}>
              <span class="font-medium">
                <Name id={props.group.issues[0].resourceId} name={props.group.issues[0].name} />
              </span>
              <span class="text-base-content">: {props.group.issues[0].check.summary}</span>
            </Issue>
          }
        >
          <details class="group">
            <summary
              class={`flex cursor-pointer list-none items-center gap-x-2 text-sm [&::-webkit-details-marker]:hidden focus:outline-hidden focus-visible:ring-2 focus-visible:ring-blue-500 ${TOUCH}`}
            >
              <ChevronRightIcon
                class="h-4 w-4 shrink-0 text-muted transition-transform group-open:rotate-90"
                aria-hidden="true"
              />
              <span class="min-w-0 flex-1">
                <span class="block font-medium text-base-content">{props.group.title}</span>
                <span class="block truncate text-xs text-muted group-open:hidden">
                  {namePatrolThings(props.group.issues.map((issue) => issue.name))}
                </span>
              </span>
            </summary>
            <ul class="mt-2 space-y-1.5 border-l border-border pl-3">
              <For each={props.group.issues}>
                {(issue) => (
                  <li>
                    <Issue issue={issue} onError={setError}>
                      <Name id={issue.resourceId} name={issue.name} />
                      <span class="text-muted">: {issue.check.summary}</span>
                    </Issue>
                  </li>
                )}
              </For>
            </ul>
          </details>
        </Show>
        <Show when={props.group.id === 'automatic_updates' && sessionCanActOnPatrolActions()}>
          <ButtonLink
            href={buildPatrolWorkspacePath('protection')}
            variant="secondary"
            size="sm"
            class={`mt-2 ${TOUCH}`}
          >
            Open the update {props.group.issues.length === 1 ? 'schedule' : 'schedules'}
          </ButtonLink>
        </Show>
        <Show when={props.group.advice}>
          <p class="mt-0.5 text-xs text-muted">{props.group.advice}</p>
        </Show>
        <Show
          when={
            props.group.id === KEEP_UPDATED_SECURITY &&
            sessionCanActOnPatrolActions() &&
            props.group.issues.some((issue) => !runsProxmox(issue.resourceId))
          }
        >
          <ButtonLink
            href={`${buildPatrolWorkspacePath('protection')}?${KEEP_UPDATED_QUERY}=${KEEP_UPDATED_SECURITY}`}
            variant="secondary"
            size="sm"
            class={`mt-2 ${TOUCH}`}
          >
            Let Patrol keep {props.group.issues.length === 1 ? 'it' : 'them'} updated
          </ButtonLink>
        </Show>
      </div>
    </li>
  );

  const Finding = (row: { finding: UnifiedFinding }) => {
    const id = () => `finding-${row.finding.id}`;
    const [open, setOpen] = createSignal(false);
    let element: HTMLLIElement | undefined;
    createEffect(() => {
      if (location.hash !== `#${id()}`) return;
      setOpen(true);
      requestAnimationFrame(() => element?.scrollIntoView?.({ block: 'start' }));
    });
    const title = () => getFindingTitlePresentation(row.finding).label;
    const state = () =>
      getPatrolFindingActionableState(
        row.finding,
        aiIntelligenceStore.patrolPendingApprovals,
        undefined,
        aiIntelligenceStore.approvalsReadState,
      );
    return (
      <li ref={element} id={id()} class="flex items-start gap-3 px-4 py-3 sm:px-5">
        <StatusDot
          variant={row.finding.severity === 'critical' ? 'danger' : 'warning'}
          class="mt-1.5"
        />
        <details
          class="group min-w-0 flex-1"
          open={open()}
          onToggle={(event) => setOpen(event.currentTarget.open)}
        >
          <summary
            class={`flex cursor-pointer list-none items-start gap-x-2 text-sm [&::-webkit-details-marker]:hidden focus:outline-hidden focus-visible:ring-2 focus-visible:ring-blue-500 ${TOUCH}`}
          >
            <ChevronRightIcon
              class="mt-0.5 h-4 w-4 shrink-0 text-muted transition-transform group-open:rotate-90"
              aria-hidden="true"
            />
            <span class="min-w-0 flex-1">
              <span class="flex flex-wrap items-center gap-x-2 gap-y-1">
                <Show when={row.finding.severity === 'critical'}>
                  <MetadataBadge tone="danger" size="xs" shape="rounded">
                    Urgent
                  </MetadataBadge>
                </Show>
                <span class="min-w-0 wrap-break-word font-medium text-base-content">{title()}</span>
                <Show when={state()}>
                  {(current) => (
                    <MetadataBadge tone={current().tone} size="xs" shape="rounded">
                      {current().label}
                    </MetadataBadge>
                  )}
                </Show>
              </span>
              <Show when={!open()}>
                <span class="mt-0.5 line-clamp-2 text-xs text-muted">
                  {row.finding.description}
                </span>
              </Show>
            </span>
          </summary>
          <Show when={open()}>{props.review?.(row.finding)}</Show>
        </details>
      </li>
    );
  };

  return (
    <Show when={checked() || needs().length > 0 || unread()}>
      <section
        aria-labelledby="patrol-needs-you"
        class="rounded-lg border border-border bg-surface"
        data-testid="patrol-rounds"
      >
        <h2
          id="patrol-needs-you"
          class="border-b border-border px-4 py-3 text-sm font-semibold text-base-content sm:px-5"
        >
          {summaryListsNeeds() ? 'What Patrol found' : 'Needs you'}
        </h2>
        <Show when={error()}>
          <InlineNotice tone="danger" role="alert" class="m-3">
            {error()}
          </InlineNotice>
        </Show>
        <Show when={unread()}>
          <p class="px-4 py-3 text-sm text-muted sm:px-5">
            Pulse could not load everything Patrol found, so this list may be incomplete.
          </p>
        </Show>
        <Show
          when={needs().length > 0 || unread()}
          fallback={
            <p class="flex items-center gap-2 px-4 py-4 text-sm text-base-content sm:px-5">
              <CheckIcon
                class="h-4 w-4 text-emerald-600 dark:text-emerald-400"
                aria-hidden="true"
              />
              {unseen() || behind().length > 0
                ? 'Nothing needs you right now.'
                : 'Everything Patrol checked is in order.'}
            </p>
          }
        >
          <ul class="divide-y divide-border">
            <For each={visible()}>
              {(key) => {
                const need = () => byKey().get(key);
                const group = () => {
                  const current = need();
                  return current?.kind === 'group' ? current.group : undefined;
                };
                const finding = () => {
                  const current = need();
                  return current?.kind === 'finding' ? current.finding : undefined;
                };
                return (
                  <Switch>
                    <Match when={group()}>{(current) => <Group group={current()} />}</Match>
                    <Match when={finding()}>{(current) => <Finding finding={current()} />}</Match>
                  </Switch>
                );
              }}
            </For>
          </ul>
          <Show when={visible().length < keys().length}>
            <div class="border-t border-border px-2 py-1 sm:px-3">
              <Button variant="ghost" size="sm" class={TOUCH} onClick={() => setShowsAll(true)}>
                Show all {keys().length}
              </Button>
            </div>
          </Show>
        </Show>
        <Show when={behind().length > 0}>
          <p class="border-t border-border px-4 py-2 text-sm text-muted sm:px-5">
            Security updates are waiting on{' '}
            {namePatrolThings(behind().map((id) => patrolRoundName(rounds(), id)))}. Many systems
            install these by themselves, so Patrol asks you after a week.{' '}
            <Show when={sessionCanActOnPatrolActions() && behind().some((id) => !runsProxmox(id))}>
              <A
                href={`${buildPatrolWorkspacePath('protection')}?${KEEP_UPDATED_QUERY}=${KEEP_UPDATED_SECURITY}`}
                class={`flex w-fit items-center sm:inline-flex ${LINK_CLASS} ${TOUCH}`}
              >
                Let Patrol install them
              </A>
            </Show>
          </p>
        </Show>
        <Show when={unseen()}>
          {(gap) => (
            <p class="border-t border-border px-4 py-2 text-sm text-muted sm:px-5">
              Patrol can't see security updates on {gap().count} of {gap().total}{' '}
              {gap().total === 1 ? 'system' : 'systems'}.{' '}
              <Show when={sessionCanManagePatrolObjectives()}>
                <A
                  href={buildPatrolWorkspacePath('protection')}
                  class={`flex w-fit items-center sm:inline-flex ${LINK_CLASS} ${TOUCH}`}
                >
                  See what each one needs
                </A>
              </Show>
            </p>
          )}
        </Show>
        <Show when={checked()}>
          <Accepted class="border-t border-border px-4 py-2 sm:px-5" onError={setError} />
        </Show>
      </section>
    </Show>
  );
};

/** Why a check says what it says, with the things it says it about. */
const Reasons: Component<{ title: string; reasons?: PatrolRoundReason[] }> = (props) => (
  <Show when={props.reasons?.length}>
    <details class="ml-5 text-xs text-muted">
      <summary class="cursor-pointer py-3 sm:py-0.5">{props.title}</summary>
      <ul class="mt-1 space-y-1">
        <For each={props.reasons}>
          {(reason) => (
            <li class="wrap-break-word">
              <span class="text-base-content">
                {namePatrolThings(
                  reason.resource_ids.map((id) => patrolRoundName(patrolRoundsStore.rounds(), id)),
                )}
              </span>
              : {reason.summary}
            </li>
          )}
        </For>
      </ul>
    </details>
  </Show>
);

/**
 * How many things a check found something on. Where Summary lists those, it alone
 * says what needs somebody, and puts what is not broken under "When you have time".
 */
const foundLabel = (id: string, count: number): string => {
  if (!summaryListsNeeds()) return `${count} ${count === 1 ? 'needs' : 'need'} you`;
  return isPressingPatrolCheck(id) ? `${count} with a problem` : `${count} for when you have time`;
};

/** What Patrol looks at on its rounds, and where it can't. */
export const PatrolChecksPanel: Component = () => {
  const rounds = patrolRoundsStore.rounds;
  const checks = createMemo(() =>
    sortPatrolRoundChecks(patrolCheckTotals(rounds(), activePatrolFindings())),
  );
  return (
    <Show when={rounds()?.enabled && rounds()?.completed_at && rounds()!.total > 0}>
      <section
        aria-labelledby="patrol-checks"
        class="rounded-lg border border-border bg-surface px-4 py-3 sm:px-5"
        data-testid="patrol-checks"
      >
        <h2 id="patrol-checks" class="text-sm font-semibold text-base-content">
          What Patrol checks
        </h2>
        <p class="mt-0.5 text-xs text-muted">
          {describePatrolRoundInterval(rounds()?.interval_seconds)}, using what Pulse already
          collects. It uses no AI and changes nothing.
        </p>
        <ul class="mt-2 divide-y divide-border-subtle">
          <For each={checks()}>
            {(check) => (
              <li class="py-2 text-sm">
                <div class="flex flex-wrap items-center gap-x-3 gap-y-0.5">
                  <StatusDot
                    variant={
                      check.attention > 0
                        ? summaryListsNeeds() && !isPressingPatrolCheck(check.id)
                          ? 'info'
                          : 'warning'
                        : check.ok + check.notes <= check.unknown
                          ? 'muted'
                          : check.ok === 0
                            ? 'info'
                            : 'success'
                    }
                  />
                  <span class="min-w-0 flex-1 text-base-content">
                    {patrolRoundCheckLabel(check.id)}
                  </span>
                  <span class="w-full pl-5 text-xs text-muted tabular-nums sm:w-auto sm:pl-0">
                    {[
                      // What it can't see comes first where that is most of it.
                      check.unknown > check.ok + check.notes + check.attention
                        ? `${check.unknown} can't be checked`
                        : '',
                      check.ok > 0 ? `${check.ok} fine` : '',
                      check.notes > 0 ? `${check.notes} to know about` : '',
                      check.attention > 0 ? foundLabel(check.id, check.attention) : '',
                      check.unknown > 0 && check.unknown <= check.ok + check.notes + check.attention
                        ? `${check.unknown} can't be checked`
                        : '',
                    ]
                      .filter(Boolean)
                      .join(' · ')}
                  </span>
                </div>
                <Show when={check.notes > 0}>
                  <Reasons title="What is worth knowing" reasons={check.noted} />
                </Show>
                <Show when={check.unknown > 0}>
                  <Reasons title="Why some can't be checked" reasons={check.gaps} />
                </Show>
              </li>
            )}
          </For>
        </ul>
        <Show when={summaryListsNeeds()}>
          <Accepted
            class="border-t border-border-subtle py-2"
            onError={(message) => message && showError(message)}
          />
        </Show>
        <Show when={sessionCanManagePatrolObjectives()}>
          <p class="mt-1 flex flex-wrap items-center gap-x-1 border-t border-border-subtle pt-2 text-xs text-muted">
            Don't want this?
            <Button
              variant="ghost"
              size="sm"
              class={TOUCH}
              title="Your own instructions keep working."
              onClick={() =>
                void patrolRoundsStore
                  .change({ enabled: false })
                  .catch(() => showError('Pulse could not save that. Try again.'))
              }
            >
              Turn off these checks
            </Button>
          </p>
        </Show>
      </section>
    </Show>
  );
};
