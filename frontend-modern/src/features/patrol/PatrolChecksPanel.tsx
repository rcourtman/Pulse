import {
  For,
  Show,
  createMemo,
  createSignal,
  createUniqueId,
  onCleanup,
  type Component,
} from 'solid-js';
import CheckIcon from 'lucide-solid/icons/check';
import ChevronRightIcon from 'lucide-solid/icons/chevron-right';
import type { PatrolRoundReason } from '@/api/patrol';
import { HelpIcon } from '@/components/shared/HelpIcon';
import { InlineDetailTableRow } from '@/components/shared/InlineDetailTableRow';
import { StatusDot } from '@/components/shared/StatusDot';
import {
  Table,
  TableBody,
  TableCell,
  TableHead,
  TableHeader,
  TableRow,
} from '@/components/shared/Table';
import { aiIntelligenceStore } from '@/stores/aiIntelligence';
import { summaryListsNeeds } from '@/stores/patrolAvailability';
import { patrolRoundsStore } from '@/stores/patrolRounds';
import type { StatusIndicatorVariant } from '@/utils/status';
import { showError } from '@/utils/toast';
import { PatrolCard } from './PatrolCard';
import { PatrolIssue } from './PatrolRoundIssues';
import { patrolCheckFound, patrolCheckTotals } from './patrolNeeds';
import { activePatrolFindings } from './patrolPresence';
import {
  acceptedPatrolRoundIssues,
  describePatrolRoundInterval,
  patrolRoundCheckLabel,
  sortPatrolRoundChecks,
} from './patrolRoundsPresentation';
import { usePatrolResources } from './usePatrolResourceName';

type Check = ReturnType<typeof patrolCheckTotals>[number];
type NameComponent = ReturnType<typeof usePatrolResources>['Name'];

const NAMED = 2;
const ACCEPTED = 'accepted';

/** What it can't see is most of it, so no colour may suggest that things are fine. */
const mostlyUnseen = (check: Check) => check.unknown > check.ok + check.notes + check.attention;

/** Something found that can wait for a quiet evening, as on Summary. */
const canWait = (check: Check) => (summaryListsNeeds() ? check.attention - check.pressing : 0);

/** What it found that can't. */
const toFix = (check: Check) => check.attention - canWait(check);

const checkVariant = (check: Check): StatusIndicatorVariant => {
  if (check.attention > 0) return toFix(check) > 0 ? 'warning' : 'info';
  if (check.ok + check.notes <= check.unknown) return 'muted';
  return check.ok === 0 ? 'info' : 'success';
};

const TO_FIX = 'font-medium text-amber-700 dark:text-amber-300';
const CAN_WAIT = 'font-medium text-blue-700 dark:text-blue-300';

/** What to say about a check where there is no room for the numbers, first things first. */
const shortResults = (check: Check): { text: string; class: string }[] => {
  const fix = toFix(check);
  const wait = canWait(check);
  const unseen = { text: `${check.unknown} not checked`, class: 'text-muted' };
  const results: { text: string; class: string }[] = [];
  if (fix > 0) {
    const text = summaryListsNeeds() ? 'to fix' : fix === 1 ? 'needs you' : 'need you';
    results.push({ text: `${fix} ${text}`, class: TO_FIX });
  }
  if (wait > 0) results.push({ text: `${wait} can wait`, class: CAN_WAIT });
  if (results.length === 0 && check.notes > 0 && !(check.unknown > 0 && mostlyUnseen(check))) {
    results.push({ text: `${check.notes} to know`, class: 'text-muted' });
  }
  // What was not checked is said beside whatever else there is to say.
  if (check.unknown > 0) results.push(unseen);
  return results;
};

const Reason: Component<{ summary: string; ids: string[]; Name: NameComponent }> = (props) => {
  const [showsAll, setShowsAll] = createSignal(false);
  const summaryId = createUniqueId();
  const moreId = createUniqueId();
  // One more than fits is named too, because "and 1 more" is no shorter.
  const tooMany = () => props.ids.length > NAMED + 1;
  const shown = () => (tooMany() ? props.ids.slice(0, NAMED) : props.ids);
  const name = (id: string) => (
    <props.Name id={id} name={patrolRoundsStore.forResource(id)?.name ?? id} />
  );
  return (
    <li class="grid min-w-0 items-baseline gap-x-6 gap-y-1 py-2 wrap-anywhere @2xl:grid-cols-[minmax(0,2fr)_minmax(0,3fr)]">
      <Show when={props.ids.length > 0}>
        <div class="flex min-w-0 flex-wrap items-baseline gap-x-1.5 gap-y-1 font-medium text-base-content">
          <For each={shown()}>
            {(id, index) => (
              <span class="relative min-w-0 [&>a]:after:absolute [&>a]:after:inset-0">
                {name(id)}
                <Show when={index() < shown().length - 1}>,</Show>
              </span>
            )}
          </For>
          <Show when={tooMany()}>
            <button
              type="button"
              class="min-h-9 rounded px-1.5 text-xs text-muted underline underline-offset-2 hover:bg-surface-hover hover:text-base-content focus-visible:ring-2 focus-visible:ring-blue-500 sm:min-h-6"
              aria-expanded={showsAll()}
              aria-controls={showsAll() ? moreId : undefined}
              aria-describedby={summaryId}
              onClick={() => setShowsAll((all) => !all)}
            >
              {showsAll() ? 'Show fewer' : `+${props.ids.length - NAMED} more`}
            </button>
          </Show>
        </div>
      </Show>
      <p id={summaryId} class="min-w-0 text-muted only:col-span-full">
        {props.summary}
      </p>
      <Show when={tooMany() && showsAll()}>
        <ul
          id={moreId}
          aria-labelledby={summaryId}
          class="col-span-full mt-1 grid grid-cols-[repeat(auto-fit,minmax(min(100%,13rem),1fr))] gap-x-4 text-sm"
        >
          <For each={props.ids.slice(NAMED)}>
            {(id) => <li class="flex min-w-0 py-1.5 sm:py-1">{name(id)}</li>}
          </For>
        </ul>
      </Show>
    </li>
  );
};

const Reasons: Component<{
  title: string;
  count: number;
  reasons?: readonly PatrolRoundReason[];
  Name: NameComponent;
}> = (props) => (
  <Show when={props.count > 0 && props.reasons?.length}>
    <div class="grid min-w-0 gap-x-4 @2xl:grid-cols-[9rem_minmax(0,1fr)]">
      <h3 class="flex items-baseline gap-2 pt-2 font-semibold leading-5 text-base-content">
        <span>{props.title}</span>
        <span class="text-xs font-medium text-muted tabular-nums">{props.count}</span>
      </h3>
      <ul class="min-w-0 divide-y divide-border">
        {/* The same reason can arrive in a fresh object on each round. Keep
            its disclosure and focus while the affected resources change. */}
        <For each={props.reasons?.map((reason) => reason.summary)}>
          {(summary, index) => (
            <Reason
              summary={summary}
              ids={props.reasons?.[index()]?.resource_ids ?? []}
              Name={props.Name}
            />
          )}
        </For>
      </ul>
    </div>
  </Show>
);

const Count: Component<{ value: number; class?: string; last?: boolean }> = (props) => (
  <TableCell class={`text-right tabular-nums @max-2xl:hidden ${props.last ? 'sm:pr-4' : ''}`}>
    <span class={props.value > 0 ? (props.class ?? 'text-base-content') : 'text-muted'}>
      {props.value > 0 ? props.value : '-'}
    </span>
  </TableCell>
);

// Includes the compact result cell. The shared detail row measures visible columns.
const columns = () => (summaryListsNeeds() ? 7 : 6);
const ROW = 'h-11 sm:h-9';
const DISCLOSURE =
  'flex min-h-11 w-full min-w-0 items-center gap-2 text-left focus:outline-hidden focus-visible:ring-2 focus-visible:ring-inset focus-visible:ring-blue-500 sm:min-h-9 @max-3xs:gap-0.5';

const Chevron: Component<{ open: boolean }> = (props) => (
  <ChevronRightIcon
    class={`h-4 w-4 shrink-0 text-muted transition-transform ${props.open ? 'rotate-90' : ''}`}
    aria-hidden="true"
  />
);

/**
 * What Patrol looks at on its rounds, one line per check. What it found, what is
 * worth knowing and why it can't check something are in the line that says so.
 */
export const PatrolChecksPanel: Component = () => {
  const rounds = patrolRoundsStore.rounds;
  const { Name } = usePatrolResources();
  const detailId = createUniqueId();
  const routineId = `${detailId}-toggle`;
  const checks = createMemo(() =>
    sortPatrolRoundChecks(patrolCheckTotals(rounds(), activePatrolFindings())),
  );
  // Don't offer an all-clear before the first read. During a background
  // refresh keep the current rows and the focused disclosure in place.
  const canGroup = createMemo<boolean>((ready) => {
    if (
      !rounds()?.completed_at ||
      patrolRoundsStore.unavailable() ||
      aiIntelligenceStore.patrolFindingsError
    )
      return false;
    return ready || !aiIntelligenceStore.patrolFindingsLoading;
  }, false);
  const groups = createMemo(() => {
    const visible: string[] = [];
    const routine: string[] = [];
    for (const check of checks()) {
      if (check.ok > 0 && check.attention === 0 && check.notes === 0 && check.unknown === 0) {
        routine.push(check.id);
      } else {
        visible.push(check.id);
      }
    }
    // One row takes no more room than its disclosure. Keep exceptions first
    // even when a failed read leaves the last known rows on display.
    if (routine.length < 2 || !canGroup())
      return { visible: [...visible, ...routine], routine: [] };
    return { visible, routine };
  });
  const [showRoutine, setShowRoutine] = createSignal(false);

  // A refresh can resolve a focused exception or remove the routine group.
  const keepFocus = (button: HTMLButtonElement) => {
    onCleanup(() => {
      const active = document.activeElement;
      const detail = button.getAttribute('aria-controls');
      if (active !== button && !(detail && document.getElementById(detail)?.contains(active)))
        return;
      const panel = button.closest('section');
      queueMicrotask(() => {
        if (!panel?.isConnected || document.activeElement !== document.body) return;
        const next =
          document.getElementById(routineId) ??
          panel.querySelector<HTMLButtonElement>('button[aria-haspopup="dialog"]');
        next?.focus({ preventScroll: true });
      });
    });
  };

  const byId = createMemo(() => new Map(checks().map((check) => [check.id, check] as const)));
  const [openIds, setOpenIds] = createSignal<ReadonlySet<string>>(new Set<string>());
  const toggle = (id: string) =>
    setOpenIds((current) => {
      const next = new Set(current);
      if (!next.delete(id)) next.add(id);
      return next;
    });
  const accepted = createMemo(() =>
    summaryListsNeeds() ? acceptedPatrolRoundIssues(rounds()) : [],
  );

  // The row key outlives the data when an open detail is being removed.
  const CheckRow: Component<{ id: string; check: Check }> = (props) => {
    const cellId = () => `${detailId}-${props.id}`;
    const results = createMemo(() => shortResults(props.check));
    const fine = () => props.check.ok > 0 && results().length === 0;
    const found = createMemo(() => patrolCheckFound(rounds(), activePatrolFindings(), props.id));
    const hasDetail = () =>
      (props.check.attention > 0 && found().length > 0) ||
      (props.check.notes > 0 && Boolean(props.check.noted?.length)) ||
      (props.check.unknown > 0 && Boolean(props.check.gaps?.length));
    const open = () => hasDetail() && openIds().has(props.id);
    const label = () => (
      <>
        <StatusDot
          variant={checkVariant(props.check)}
          class={fine() ? '@max-2xl:invisible' : undefined}
        />
        <span class="min-w-0 font-medium leading-tight whitespace-normal wrap-anywhere text-base-content">
          {patrolRoundCheckLabel(props.id)}
        </span>
      </>
    );
    return (
      <>
        <TableRow
          class={`${ROW} ${hasDetail() ? 'cursor-pointer' : ''} ${open() ? 'bg-surface-hover' : ''}`}
          data-check={props.id}
          onClick={() => hasDetail() && toggle(props.id)}
        >
          <TableCell class="py-0 pl-3 pr-2 sm:pl-4 @max-3xs:p-1">
            <Show
              when={hasDetail()}
              fallback={
                <span class="flex min-w-0 items-center gap-0.5 @3xs:gap-2 @3xs:pl-6">
                  {label()}
                </span>
              }
            >
              <button
                type="button"
                ref={keepFocus}
                class={DISCLOSURE}
                aria-expanded={open()}
                aria-controls={open() ? cellId() : undefined}
                onClick={(event) => {
                  event.stopPropagation();
                  toggle(props.id);
                }}
              >
                <Chevron open={open()} />
                {label()}
              </button>
            </Show>
          </TableCell>
          <TableCell class="py-0 pl-1 pr-3 text-right text-xs tabular-nums @max-3xs:pl-0 @max-3xs:pr-1 @2xl:hidden">
            <Show when={fine()}>
              <CheckIcon
                class="ml-auto h-4 w-4 text-emerald-600 dark:text-emerald-400"
                aria-hidden="true"
              />
              <span class="sr-only">All fine</span>
            </Show>
            <For each={results()}>
              {(result) => (
                <span class={`block whitespace-normal wrap-anywhere ${result.class}`}>
                  {result.text}
                </span>
              )}
            </For>
          </TableCell>
          <Count value={toFix(props.check)} class={TO_FIX} />
          <Show when={summaryListsNeeds()}>
            <Count value={canWait(props.check)} class={CAN_WAIT} />
          </Show>
          <Count value={props.check.notes} />
          <Count value={props.check.unknown} />
          <Count value={props.check.ok} class="text-muted" last />
        </TableRow>
        <Show when={open()}>
          <InlineDetailTableRow cellId={cellId()} colspan={columns()}>
            <div class="divide-y divide-border px-1 text-sm sm:pl-6 sm:pr-0">
              <Reasons
                title={summaryListsNeeds() ? 'To fix' : 'Needs you'}
                count={toFix(props.check)}
                reasons={found().filter((reason) => reason.pressing || !summaryListsNeeds())}
                Name={Name}
              />
              <Reasons
                title="Can wait"
                count={canWait(props.check)}
                reasons={found().filter((reason) => !reason.pressing && summaryListsNeeds())}
                Name={Name}
              />
              <Reasons
                title="To know"
                count={props.check.notes}
                reasons={props.check.noted}
                Name={Name}
              />
              <Reasons
                title="Not checked"
                count={props.check.unknown}
                reasons={props.check.gaps}
                Name={Name}
              />
              <Show when={props.check.ok > 0}>
                <p class="py-2 text-xs text-muted @2xl:hidden">{props.check.ok} fine</p>
              </Show>
            </div>
          </InlineDetailTableRow>
        </Show>
      </>
    );
  };

  const CheckTable: Component<{ routine?: boolean }> = (props) => {
    const rows = () => (props.routine ? groups().routine : groups().visible);
    const showAccepted = () => !props.routine && accepted().length > 0;
    return (
      <Show when={rows().length > 0 || showAccepted()}>
        <Table
          class="table-fixed text-sm"
          id={props.routine ? `${detailId}-routine` : undefined}
          aria-labelledby={props.routine ? routineId : 'patrol-checks'}
        >
          <TableHeader>
            <tr>
              <TableHead class="pl-3 pr-2 text-muted sm:pl-4">Check</TableHead>
              <TableHead class="w-1/3 pl-2 pr-3 text-right text-muted @max-3xs:w-[36%] @max-3xs:pr-1 @xs:w-32 @2xl:hidden">
                Result
              </TableHead>
              <TableHead class="w-24 pl-1 text-right text-muted @max-2xl:hidden @4xl:w-[14%]">
                {summaryListsNeeds() ? 'To fix' : 'Needs you'}
              </TableHead>
              <Show when={summaryListsNeeds()}>
                <TableHead class="w-24 text-right text-muted @max-2xl:hidden @4xl:w-[14%]">
                  Can wait
                </TableHead>
              </Show>
              <TableHead class="w-24 text-right text-muted @max-2xl:hidden @4xl:w-[14%]">
                To know
              </TableHead>
              <TableHead class="w-32 text-right text-muted @max-2xl:hidden @4xl:w-[17%]">
                Not checked
              </TableHead>
              <TableHead class="w-16 text-right text-muted @max-2xl:hidden sm:pr-4 @4xl:w-[12%]">
                Fine
              </TableHead>
            </tr>
          </TableHeader>
          <TableBody>
            <For each={rows()}>
              {(id) => (
                <Show when={byId().get(id)}>{(check) => <CheckRow id={id} check={check()} />}</Show>
              )}
            </For>
            <Show when={showAccepted()}>
              <TableRow class={`${ROW} cursor-pointer`} onClick={() => toggle(ACCEPTED)}>
                <TableCell class="py-0 pl-3 pr-2 sm:pl-4">
                  <button
                    type="button"
                    ref={keepFocus}
                    class={DISCLOSURE}
                    aria-expanded={openIds().has(ACCEPTED)}
                    aria-controls={openIds().has(ACCEPTED) ? `${detailId}-${ACCEPTED}` : undefined}
                    onClick={(event) => {
                      event.stopPropagation();
                      toggle(ACCEPTED);
                    }}
                  >
                    <Chevron open={openIds().has(ACCEPTED)} />
                    <span class="min-w-0 leading-tight whitespace-normal text-muted">
                      You said it's fine
                    </span>
                  </button>
                </TableCell>
                <TableCell class="py-0 pl-2 pr-3 text-right text-xs tabular-nums text-muted @2xl:hidden">
                  {accepted().length}
                </TableCell>
                <Count value={0} />
                <Count value={0} />
                <Count value={0} />
                <Count value={0} />
                <Count value={accepted().length} class="text-muted" last />
              </TableRow>
              <Show when={openIds().has(ACCEPTED)}>
                <InlineDetailTableRow cellId={`${detailId}-${ACCEPTED}`} colspan={columns()}>
                  <ul class="space-y-1.5 px-1 py-1 sm:pl-6 sm:pr-0">
                    <For each={accepted()}>
                      {(issue) => (
                        <li>
                          <PatrolIssue
                            issue={issue}
                            undo
                            onError={(message) => message && showError(message)}
                          >
                            <Name id={issue.resourceId} name={issue.name} />
                            <span class="text-muted">: {issue.check.summary}</span>
                          </PatrolIssue>
                        </li>
                      )}
                    </For>
                  </ul>
                </InlineDetailTableRow>
              </Show>
            </Show>
          </TableBody>
        </Table>
      </Show>
    );
  };

  return (
    <Show when={rounds()?.enabled && rounds()?.completed_at && rounds()!.total > 0}>
      <PatrolCard
        id="patrol-checks"
        title="What Patrol checks"
        testId="patrol-checks"
        help={
          <HelpIcon
            size="xs"
            class="-my-2"
            inline={{
              title: 'What Patrol checks',
              description:
                'Patrol uses what Pulse already collects. These checks use no AI and change nothing. You can turn them off in Patrol settings.',
            }}
          />
        }
        aside={describePatrolRoundInterval(rounds()?.interval_seconds)}
      >
        <div class="divide-y divide-border">
          <CheckTable />
          <Show when={groups().routine.length > 0}>
            <button
              type="button"
              ref={keepFocus}
              id={routineId}
              class={`${DISCLOSURE} px-3 text-sm whitespace-normal text-base-content hover:bg-surface-hover sm:px-4`}
              aria-expanded={showRoutine()}
              aria-controls={showRoutine() ? `${detailId}-routine` : undefined}
              onClick={() => setShowRoutine((open) => !open)}
            >
              <Chevron open={showRoutine()} />
              {groups().routine.length} checks with no issues
            </button>
            <Show when={showRoutine()}>
              <CheckTable routine />
            </Show>
          </Show>
        </div>
      </PatrolCard>
    </Show>
  );
};
