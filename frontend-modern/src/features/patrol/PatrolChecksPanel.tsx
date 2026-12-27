import { For, Show, createMemo, createSignal, createUniqueId, type Component } from 'solid-js';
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
  patrolRoundName,
  sortPatrolRoundChecks,
} from './patrolRoundsPresentation';
import { usePatrolResources } from './usePatrolResourceName';

type Check = ReturnType<typeof patrolCheckTotals>[number];
type NameComponent = ReturnType<typeof usePatrolResources>['Name'];

const NAMED = 4;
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
  return results.length > 0 ? results : [{ text: 'All fine', class: 'text-muted' }];
};

const Reason: Component<{ reason: PatrolRoundReason; Name: NameComponent }> = (props) => {
  const [showsAll, setShowsAll] = createSignal(false);
  const ids = () => props.reason.resource_ids;
  // One more than fits is named too, because "and 1 more" is no shorter.
  const tooMany = () => ids().length > NAMED + 1;
  const shown = () => (showsAll() || !tooMany() ? ids() : ids().slice(0, NAMED));
  return (
    <li class="wrap-break-word">
      <p class="text-base-content">{props.reason.summary}</p>
      <Show when={ids().length > 0}>
        <p class="mt-0.5 text-xs leading-5 text-muted">
          <For each={shown()}>
            {(id, index) => (
              <>
                {index() > 0 ? ', ' : ''}
                <props.Name id={id} name={patrolRoundName(patrolRoundsStore.rounds(), id)} />
              </>
            )}
          </For>
          <Show when={tooMany()}>
            {' '}
            <button
              type="button"
              class="-my-3 py-3 font-medium text-base-content underline underline-offset-2 hover:no-underline focus:outline-hidden focus-visible:ring-2 focus-visible:ring-blue-500 sm:my-0 sm:py-0"
              onClick={() => setShowsAll((all) => !all)}
            >
              {showsAll() ? 'show fewer' : `and ${ids().length - NAMED} more`}
            </button>
          </Show>
        </p>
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
    <div class="grid gap-1 py-2.5 sm:grid-cols-[11rem_minmax(0,1fr)] sm:gap-4">
      <h3 class="text-xs font-semibold leading-5 text-muted">
        {props.title} <span class="font-normal tabular-nums @2xl:hidden">{props.count}</span>
      </h3>
      <ul class="space-y-2.5">
        <For each={props.reasons}>{(reason) => <Reason reason={reason} Name={props.Name} />}</For>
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

/** Takes the room left over on a wide screen, so that the numbers stay beside the names. */
const Rest: Component = () => <TableCell class="max-lg:hidden" aria-hidden="true" />;

const COLUMNS = 7;
const ROW = 'h-11 sm:h-9';
const DISCLOSURE =
  'flex min-h-11 w-full min-w-0 items-center gap-2 text-left focus:outline-hidden focus-visible:ring-2 focus-visible:ring-inset focus-visible:ring-blue-500 sm:min-h-9';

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
  const checks = createMemo(() =>
    sortPatrolRoundChecks(patrolCheckTotals(rounds(), activePatrolFindings())),
  );
  // Lines stay open, and keep the keyboard, while the round behind them is read again.
  const ids = createMemo(() => checks().map((check) => check.id), [], {
    equals: (a, b) => a.length === b.length && a.every((id, index) => id === b[index]),
  });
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

  const CheckRow: Component<{ check: Check }> = (props) => {
    const id = () => props.check.id;
    const found = createMemo(() => patrolCheckFound(rounds(), activePatrolFindings(), id()));
    const hasDetail = () =>
      (props.check.attention > 0 && found().length > 0) ||
      (props.check.notes > 0 && Boolean(props.check.noted?.length)) ||
      (props.check.unknown > 0 && Boolean(props.check.gaps?.length));
    const open = () => hasDetail() && openIds().has(id());
    const label = () => (
      <>
        <StatusDot variant={checkVariant(props.check)} />
        <span class="min-w-0 font-medium leading-tight whitespace-normal text-base-content">
          {patrolRoundCheckLabel(id())}
        </span>
      </>
    );
    return (
      <>
        <TableRow
          class={`${ROW} ${hasDetail() ? 'cursor-pointer' : ''} ${open() ? 'bg-surface-hover' : ''}`}
          data-check={id()}
          onClick={() => hasDetail() && toggle(id())}
        >
          <TableCell class="py-0 pl-3 pr-2 sm:pl-4">
            <Show
              when={hasDetail()}
              fallback={<span class="flex min-w-0 items-center gap-2 pl-6">{label()}</span>}
            >
              <button
                type="button"
                class={DISCLOSURE}
                aria-expanded={open()}
                aria-controls={open() ? `${detailId}-${id()}` : undefined}
                onClick={(event) => {
                  event.stopPropagation();
                  toggle(id());
                }}
              >
                <Chevron open={open()} />
                {label()}
              </button>
            </Show>
          </TableCell>
          <TableCell class="py-0 pl-2 pr-3 text-right text-xs tabular-nums @2xl:hidden">
            <For each={shortResults(props.check)}>
              {(result) => <span class={`block ${result.class}`}>{result.text}</span>}
            </For>
          </TableCell>
          <Count value={toFix(props.check)} class={TO_FIX} />
          <Show when={summaryListsNeeds()}>
            <Count value={canWait(props.check)} class={CAN_WAIT} />
          </Show>
          <Count value={props.check.notes} />
          <Count value={props.check.unknown} />
          <Count value={props.check.ok} class="text-muted" last />
          <Rest />
        </TableRow>
        <Show when={open()}>
          <InlineDetailTableRow cellId={`${detailId}-${id()}`} colspan={COLUMNS}>
            <div class="divide-y divide-border px-1 text-sm sm:pl-6 sm:pr-0">
              <Reasons
                title={summaryListsNeeds() ? 'To fix' : 'Needs you'}
                count={toFix(props.check)}
                reasons={found().filter((reason) => reason.pressing || !summaryListsNeeds())}
                Name={Name}
              />
              <Reasons
                title="When you have time"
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
        <Table class="table-fixed text-sm" aria-labelledby="patrol-checks">
          <TableHeader>
            <tr>
              <TableHead class="pl-3 pr-2 text-muted sm:pl-4 lg:w-72">Check</TableHead>
              <TableHead class="w-32 pl-2 pr-3 text-right text-muted @2xl:hidden">Result</TableHead>
              <TableHead class="w-20 text-right text-muted @max-2xl:hidden lg:w-24">
                {summaryListsNeeds() ? 'To fix' : 'Needs you'}
              </TableHead>
              <Show when={summaryListsNeeds()}>
                <TableHead class="w-24 text-right text-muted @max-2xl:hidden">Can wait</TableHead>
              </Show>
              <TableHead class="w-24 text-right text-muted @max-2xl:hidden">To know</TableHead>
              <TableHead class="w-30 text-right text-muted @max-2xl:hidden lg:w-32">
                Not checked
              </TableHead>
              <TableHead class="w-16 text-right text-muted @max-2xl:hidden sm:pr-4 lg:w-20">
                Fine
              </TableHead>
              <Rest />
            </tr>
          </TableHeader>
          <TableBody>
            <For each={ids()}>
              {(id) => <Show when={byId().get(id)}>{(check) => <CheckRow check={check()} />}</Show>}
            </For>
            <Show when={accepted().length > 0}>
              <TableRow class={`${ROW} cursor-pointer`} onClick={() => toggle(ACCEPTED)}>
                <TableCell class="py-0 pl-3 pr-2 sm:pl-4">
                  <button
                    type="button"
                    class={DISCLOSURE}
                    aria-expanded={openIds().has(ACCEPTED)}
                    aria-controls={openIds().has(ACCEPTED) ? `${detailId}-${ACCEPTED}` : undefined}
                    onClick={(event) => {
                      event.stopPropagation();
                      toggle(ACCEPTED);
                    }}
                  >
                    <Chevron open={openIds().has(ACCEPTED)} />
                    <span class="min-w-0 truncate text-muted">You said it's fine</span>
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
                <Rest />
              </TableRow>
              <Show when={openIds().has(ACCEPTED)}>
                <InlineDetailTableRow cellId={`${detailId}-${ACCEPTED}`} colspan={COLUMNS}>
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
      </PatrolCard>
    </Show>
  );
};
