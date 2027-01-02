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
import { showRest } from '@/utils/focusRescue';
import CheckIcon from 'lucide-solid/icons/check';
import { Button, ButtonLink } from '@/components/shared/Button';
import { InlineNotice } from '@/components/shared/InlineNotice';
import { MetadataBadge } from '@/components/shared/MetadataBadge';
import { aiIntelligenceStore, type UnifiedFinding } from '@/stores/aiIntelligence';
import { summaryListsNeeds } from '@/stores/patrolAvailability';
import { patrolRoundsStore } from '@/stores/patrolRounds';
import {
  getFindingSubjectPresentation,
  getFindingTitlePresentation,
  getPatrolFindingActionableState,
  isPatrolRuntimeFinding,
} from '@/utils/aiFindingPresentation';
import {
  acceptedPatrolRoundIssues,
  namePatrolThings,
  patrolRoundCheckLabel,
  patrolRoundName,
  type PatrolRoundIssueGroup,
} from './patrolRoundsPresentation';
import { PatrolCard, PatrolDisclosure } from './PatrolCard';
import { PatrolIssue } from './PatrolRoundIssues';
import { listedPatrolRound, patrolNeeds } from './patrolPresence';
import {
  sessionCanActOnPatrolActions,
  sessionCanManagePatrolObjectives,
} from './patrolSessionAccess';
import { usePatrolResources } from './usePatrolResourceName';
import {
  buildPatrolWorkspacePath,
  KEEP_UPDATED_QUERY,
  KEEP_UPDATED_SECURITY,
  UPDATE_GAPS_ID,
} from './patrolWorkspaceRouting';

const LINK_CLASS = 'text-blue-600 underline-offset-2 hover:underline dark:text-blue-400';
const PREVIEW = 8;
const TOUCH = 'min-h-11 sm:min-h-0';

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
  const accepted = createMemo(() => acceptedPatrolRoundIssues(rounds()));
  const needs = createMemo(() =>
    patrolNeeds().filter(
      (need) =>
        need.kind !== 'finding' || !props.showsSetup || !isPatrolRuntimeFinding(need.finding),
    ),
  );
  const unread = () => Boolean(aiIntelligenceStore.patrolFindingsError);
  const [showsAll, setShowsAll] = createSignal(false);
  let list: HTMLUListElement | undefined;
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
  // Some gaps and notes appear only in the checks table below.
  const quietRound = () => {
    const round = listedPatrolRound();
    return (
      round &&
      !patrolRoundsStore.unavailable() &&
      round.attention === 0 &&
      round.checks.every((check) => !check.unknown && !check.notes && !check.attention) &&
      !props.showsSetup &&
      !aiIntelligenceStore.approvalsError &&
      aiIntelligenceStore.patrolPendingApprovals.length === 0
    );
  };
  const reading = () =>
    aiIntelligenceStore.patrolFindingsLoading || aiIntelligenceStore.approvalsLoading;
  const hasAccepted = () => checked() && accepted().length > 0;
  const Group = (props: { group: PatrolRoundIssueGroup }) => {
    const only = () => (props.group.issues.length === 1 ? props.group.issues[0] : undefined);
    return (
      <li data-check={props.group.id}>
        <PatrolDisclosure
          variant="warning"
          title={
            <span class="font-medium text-base-content">{only()?.name ?? props.group.title}</span>
          }
          aside={only() ? patrolRoundCheckLabel(props.group.id) : undefined}
        >
          <ul class="space-y-1.5">
            <For each={props.group.issues}>
              {(issue) => (
                <li>
                  <PatrolIssue issue={issue} onError={setError}>
                    <Name id={issue.resourceId} name={issue.name} />
                    <span class="text-muted">: {issue.check.summary}</span>
                  </PatrolIssue>
                </li>
              )}
            </For>
          </ul>
          <Show when={props.group.advice}>
            <p class="mt-1.5 text-xs text-muted">{props.group.advice}</p>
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
        </PatrolDisclosure>
      </li>
    );
  };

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
    const subject = createMemo(() => {
      const finding = row.finding;
      const label = getFindingSubjectPresentation(finding).label;
      if (isPatrolRuntimeFinding(finding)) return label;
      const id = finding.resourceId?.trim();
      const name = finding.resourceName?.trim() || id;
      if (!name) return '';
      // Two different resources can have the same display name.
      if (
        id &&
        id !== name &&
        needs().some(
          (need) =>
            need.kind === 'finding' &&
            need.finding.resourceName?.trim() === name &&
            need.finding.resourceId !== id,
        )
      ) {
        return `${name} (${id})`;
      }
      return title() === name || title().endsWith(` on ${name}`) ? '' : label;
    });
    const state = () =>
      getPatrolFindingActionableState(
        row.finding,
        aiIntelligenceStore.patrolPendingApprovals,
        undefined,
        aiIntelligenceStore.approvalsReadState,
      );
    return (
      <li ref={element} id={id()}>
        <PatrolDisclosure
          variant={row.finding.severity === 'critical' ? 'danger' : 'warning'}
          open={open()}
          onToggle={setOpen}
          title={
            <span class="flex flex-wrap items-baseline gap-x-2">
              <Show when={subject()}>
                {(name) => <span class="min-w-0 text-xs text-muted">{name()}</span>}
              </Show>
              <span class="min-w-0 font-medium text-base-content">{title()}</span>
            </span>
          }
          aside={
            <>
              <Show when={row.finding.severity === 'critical'}>
                <MetadataBadge tone="danger" size="xs" shape="rounded">
                  Urgent
                </MetadataBadge>
              </Show>
              <Show when={state()}>
                {(current) => (
                  <MetadataBadge tone={current().tone} size="xs" shape="rounded">
                    {current().label}
                  </MetadataBadge>
                )}
              </Show>
            </>
          }
        >
          <Show when={open()}>{props.review?.(row.finding)}</Show>
        </PatrolDisclosure>
      </li>
    );
  };

  return (
    <Show
      when={
        needs().length > 0 ||
        unread() ||
        error() ||
        behind().length > 0 ||
        unseen() ||
        hasAccepted()
      }
      fallback={
        <Show when={quietRound()}>
          {/* Keep the checks in place while the next read is in flight. */}
          <p class="flex min-h-5 items-center gap-2 px-3 text-sm text-base-content sm:px-4">
            <Show when={!reading()}>
              <CheckIcon
                class="h-4 w-4 text-emerald-600 dark:text-emerald-400"
                aria-hidden="true"
              />
              Everything Patrol checked is in order.
            </Show>
          </p>
        </Show>
      }
    >
      <PatrolCard
        id="patrol-needs-you"
        title={summaryListsNeeds() ? 'What Patrol found' : 'Needs you'}
        testId="patrol-rounds"
      >
        <Show when={error()}>
          <InlineNotice tone="danger" role="alert" class="m-3">
            {error()}
          </InlineNotice>
        </Show>
        <Show when={unread()}>
          <p class="px-3 py-3 text-sm text-muted sm:px-4">
            Pulse could not load everything Patrol found, so this list may be incomplete.
          </p>
        </Show>
        <Show when={needs().length > 0}>
          <ul ref={list} class="divide-y divide-border">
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
              <Button
                variant="ghost"
                size="sm"
                class={TOUCH}
                onClick={() => showRest(list, () => setShowsAll(true))}
              >
                Show all {keys().length}
              </Button>
            </div>
          </Show>
        </Show>
        <Show when={behind().length > 0}>
          <p class="border-t border-border px-3 py-2 text-sm text-muted sm:px-4">
            Security updates are waiting on{' '}
            {namePatrolThings(behind().map((id) => patrolRoundName(rounds(), id)))}.{' '}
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
            <p class="border-t border-border px-3 py-2 text-sm text-muted sm:px-4">
              Patrol can't see security updates on {gap().count} of {gap().total}{' '}
              {gap().total === 1 ? 'system' : 'systems'}.{' '}
              <Show when={sessionCanManagePatrolObjectives()}>
                <A
                  href={`${buildPatrolWorkspacePath('protection')}#${UPDATE_GAPS_ID}`}
                  class={`flex w-fit items-center sm:inline-flex ${LINK_CLASS} ${TOUCH}`}
                >
                  See what each one needs
                </A>
              </Show>
            </p>
          )}
        </Show>
        <Show when={hasAccepted()}>
          <div class="border-t border-border">
            <PatrolDisclosure
              variant="muted"
              title={
                <span class="text-muted">
                  {accepted().length} you said {accepted().length === 1 ? 'is' : 'are'} fine
                </span>
              }
            >
              <ul class="space-y-1.5">
                <For each={accepted()}>
                  {(issue) => (
                    <li>
                      <PatrolIssue issue={issue} undo onError={setError}>
                        <Name id={issue.resourceId} name={issue.name} />
                        <span class="text-muted">: {issue.check.summary}</span>
                      </PatrolIssue>
                    </li>
                  )}
                </For>
              </ul>
            </PatrolDisclosure>
          </div>
        </Show>
      </PatrolCard>
    </Show>
  );
};
