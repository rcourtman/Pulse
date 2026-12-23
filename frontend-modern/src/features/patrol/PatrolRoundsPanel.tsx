import { A } from '@solidjs/router';
import { For, Show, createMemo, createSignal, type Component, type JSX } from 'solid-js';
import ChevronRightIcon from 'lucide-solid/icons/chevron-right';
import CheckIcon from 'lucide-solid/icons/check';
import { Button, ButtonLink } from '@/components/shared/Button';
import { InlineNotice } from '@/components/shared/InlineNotice';
import { StatusDot } from '@/components/shared/StatusDot';
import { buildResourcePagePath } from '@/features/platformNavigation/resourcePagePath';
import { useResources } from '@/hooks/useResources';
import { patrolRoundsStore } from '@/stores/patrolRounds';
import { showError } from '@/utils/toast';
import {
  acceptedPatrolRoundIssues,
  describePatrolRoundInterval,
  groupPatrolRoundIssues,
  patrolRoundCheckLabel,
  sortedPatrolRoundChecks,
  type PatrolRoundIssue,
  type PatrolRoundIssueGroup,
} from './patrolRoundsPresentation';
import {
  sessionCanActOnPatrolActions,
  sessionCanManagePatrolObjectives,
} from './patrolSessionAccess';
import {
  buildPatrolWorkspacePath,
  KEEP_UPDATED_QUERY,
  KEEP_UPDATED_SECURITY,
} from './patrolWorkspaceRouting';

const LINK_CLASS = 'text-blue-600 underline-offset-2 hover:underline dark:text-blue-400';
const NAMED = 4;
const TOUCH = 'min-h-11 sm:min-h-0';

/** What needs somebody, from Patrol's own rounds. */
export const PatrolRoundsPanel: Component = () => {
  const { resources } = useResources();
  const byId = createMemo(() => new Map(resources().map((item) => [item.id, item] as const)));
  const [busy, setBusy] = createSignal('');
  const [error, setError] = createSignal('');
  const rounds = patrolRoundsStore.rounds;
  const groups = createMemo(() => groupPatrolRoundIssues(rounds()));
  const accepted = createMemo(() => acceptedPatrolRoundIssues(rounds()));
  const canChange = createMemo(() => sessionCanManagePatrolObjectives());

  const accept = async (issue: PatrolRoundIssue, value: boolean) => {
    const key = `${issue.resourceId}/${issue.check.id}`;
    setBusy(key);
    setError('');
    try {
      await patrolRoundsStore.change({
        resource_id: issue.resourceId,
        check: issue.check.id,
        accepted: value,
      });
    } catch (cause) {
      setError(
        cause instanceof Error && cause.message ? cause.message : 'Pulse could not save that.',
      );
    } finally {
      setBusy('');
    }
  };

  const Name: Component<{ id: string; name: string }> = (props) => {
    const href = () =>
      byId().has(props.id)
        ? buildResourcePagePath({ id: props.id, resource: byId().get(props.id) })
        : null;
    return (
      <Show when={href()} fallback={props.name}>
        {(to) => (
          <A href={to()} class={LINK_CLASS}>
            {props.name}
          </A>
        )}
      </Show>
    );
  };

  const Issue = (props: { issue: PatrolRoundIssue; undo?: boolean; children: JSX.Element }) => (
    <div class="flex flex-col gap-1 sm:flex-row sm:items-center sm:justify-between sm:gap-3">
      <p class="min-w-0 wrap-break-word text-sm">{props.children}</p>
      <Show when={canChange()}>
        <Button
          variant="ghost"
          size="sm"
          class={`shrink-0 self-start sm:self-auto ${TOUCH}`}
          isLoading={busy() === `${props.issue.resourceId}/${props.issue.check.id}`}
          title={
            props.undo
              ? undefined
              : 'Patrol stops asking about this until it has been fine and goes wrong again.'
          }
          aria-label={`${props.undo ? 'Ask me again' : 'This is fine'}: ${props.issue.name}, ${patrolRoundCheckLabel(props.issue.check.id)}`}
          onClick={() => void accept(props.issue, !props.undo)}
        >
          {props.undo ? 'Ask me again' : 'This is fine'}
        </Button>
      </Show>
    </div>
  );

  const Group = (props: { group: PatrolRoundIssueGroup }) => (
    <li class="flex items-start gap-3 px-4 py-3 sm:px-5" data-check={props.group.id}>
      <StatusDot variant="warning" class="mt-1.5" />
      <div class="min-w-0 flex-1">
        <Show
          when={props.group.issues.length > 1}
          fallback={
            <Issue issue={props.group.issues[0]}>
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
                  {props.group.issues
                    .slice(0, NAMED)
                    .map((issue) => issue.name)
                    .join(', ')}
                  {props.group.issues.length > NAMED
                    ? ` and ${props.group.issues.length - NAMED} more`
                    : ''}
                </span>
              </span>
            </summary>
            <ul class="mt-2 space-y-1.5 border-l border-border pl-3">
              <For each={props.group.issues}>
                {(issue) => (
                  <li>
                    <Issue issue={issue}>
                      <Name id={issue.resourceId} name={issue.name} />
                      <span class="text-muted">: {issue.check.summary}</span>
                    </Issue>
                  </li>
                )}
              </For>
            </ul>
          </details>
        </Show>
        <Show when={props.group.advice}>
          <p class="mt-0.5 text-xs text-muted">{props.group.advice}</p>
        </Show>
        <Show when={props.group.id === KEEP_UPDATED_SECURITY && sessionCanActOnPatrolActions()}>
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

  return (
    <Show when={rounds()?.enabled && rounds()?.completed_at && rounds()!.total > 0}>
      <section
        aria-labelledby="patrol-needs-you"
        class="rounded-lg border border-border bg-surface"
        data-testid="patrol-rounds"
      >
        <h2
          id="patrol-needs-you"
          class="border-b border-border px-4 py-3 text-sm font-semibold text-base-content sm:px-5"
        >
          Needs you
        </h2>
        <Show when={error()}>
          <InlineNotice tone="danger" role="alert" class="m-3">
            {error()}
          </InlineNotice>
        </Show>
        <Show
          when={groups().length > 0}
          fallback={
            <p class="flex items-center gap-2 px-4 py-4 text-sm text-base-content sm:px-5">
              <CheckIcon
                class="h-4 w-4 text-emerald-600 dark:text-emerald-400"
                aria-hidden="true"
              />
              Everything Patrol checked is in order.
            </p>
          }
        >
          <ul class="divide-y divide-border">
            <For each={groups()}>{(group) => <Group group={group} />}</For>
          </ul>
        </Show>
        <Show when={accepted().length > 0}>
          <details class="border-t border-border px-4 py-2 sm:px-5">
            <summary class={`cursor-pointer text-xs text-muted ${TOUCH}`}>
              {accepted().length} you said {accepted().length === 1 ? 'is' : 'are'} fine
            </summary>
            <ul class="mt-2 space-y-1.5 pb-1">
              <For each={accepted()}>
                {(issue) => (
                  <li>
                    <Issue issue={issue} undo>
                      <Name id={issue.resourceId} name={issue.name} />
                      <span class="text-muted">: {issue.check.summary}</span>
                    </Issue>
                  </li>
                )}
              </For>
            </ul>
          </details>
        </Show>
      </section>
    </Show>
  );
};

/** What Patrol looks at on its rounds, and where it can't. */
export const PatrolChecksPanel: Component = () => {
  const rounds = patrolRoundsStore.rounds;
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
          <For each={sortedPatrolRoundChecks(rounds())}>
            {(check) => (
              <li class="py-2 text-sm">
                <div class="flex flex-wrap items-center gap-x-3 gap-y-0.5">
                  <StatusDot
                    variant={
                      check.attention > 0
                        ? 'warning'
                        : check.ok + check.notes > 0
                          ? 'success'
                          : 'muted'
                    }
                  />
                  <span class="min-w-0 flex-1 text-base-content">
                    {patrolRoundCheckLabel(check.id)}
                  </span>
                  <span class="text-xs text-muted tabular-nums">
                    {[
                      check.ok > 0 ? `${check.ok} fine` : '',
                      check.notes > 0 ? `${check.notes} to know about` : '',
                      check.attention > 0
                        ? `${check.attention} ${check.attention === 1 ? 'needs' : 'need'} you`
                        : '',
                      check.unknown > 0 ? `${check.unknown} can't be checked` : '',
                    ]
                      .filter(Boolean)
                      .join(' · ')}
                  </span>
                </div>
                <Show when={check.unknown > 0 && check.gaps?.length}>
                  <details class="ml-5 text-xs text-muted">
                    <summary class={`cursor-pointer ${TOUCH}`}>Why some can't be checked</summary>
                    <ul class="mt-1 space-y-1">
                      <For each={check.gaps}>
                        {(gap) => (
                          <li>
                            {gap.resource_ids.length}: {gap.summary}
                          </li>
                        )}
                      </For>
                    </ul>
                  </details>
                </Show>
              </li>
            )}
          </For>
        </ul>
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
