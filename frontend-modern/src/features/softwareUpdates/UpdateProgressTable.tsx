import { A } from '@solidjs/router';
import { For, Show, createMemo, createSignal } from 'solid-js';
import { InlineDetailTableRow } from '@/components/shared/InlineDetailTableRow';
import { StatusDot } from '@/components/shared/StatusDot';
import { SummaryRowActionButton } from '@/components/shared/SummaryRowActionButton';
import { TableCell, TableHead, TableRow } from '@/components/shared/Table';
import { TableCard } from '@/components/shared/TableCard';
import { TableCardHeader } from '@/components/shared/TableCardHeader';
import { buildActionReviewPath } from '@/features/actions/actionRouting';
import { getPlatformResourceDetailRowInteractionProps } from '@/features/platformPage/PlatformResourceDetailTableRow';
import {
  PlatformDetailTable,
  PlatformDetailTableBody,
  PlatformDetailTableHeader,
  getPlatformTableCellClassForKind,
  getPlatformTableHeadClassForKind,
  getPlatformTableRowClass,
} from '@/features/platformPage/sharedPlatformPage';
import { patrolUpdatesStore } from '@/stores/patrolUpdates';
import { sessionCanApproveActions } from '@/stores/sessionSettingsCapabilities';
import { updateActionsStore } from '@/stores/updateActions';
import {
  updateProgressCounts,
  updateProgressRows,
  updateProgressWhen,
  type UpdatePhase,
  type UpdateProgressRow,
} from './updateProgress';

/** What runs or failed is always listed. The rest only as far as it says something new. */
const SHOWN: Record<UpdatePhase, number> = {
  now: Infinity,
  failed: Infinity,
  waiting: 5,
  done: 5,
};

const linkClass = 'text-blue-700 hover:underline dark:text-blue-300';

// When enlarged text leaves too little room for three columns, put the
// resource on its own line so the time cannot squeeze out a failure.
const narrowProgress = [
  '@max-[19rem]:[&>thead]:sr-only @max-[19rem]:[&>tbody]:block',
  '@max-[19rem]:[&>tbody>tr]:flex @max-[19rem]:[&>tbody>tr]:h-auto!',
  '@max-[19rem]:[&>tbody>tr]:flex-wrap @max-[19rem]:[&>tbody>tr]:justify-between',
  '@max-[19rem]:[&_td:first-child]:w-full',
].join(' ');

function Details(props: { row: UpdateProgressRow }) {
  return (
    <div class="space-y-2 text-xs [overflow-wrap:anywhere]">
      <p>{props.row.detail}</p>
      <Show when={props.row.contents.length}>
        <ul class="text-muted" aria-label="What it installs">
          <For each={props.row.contents}>{(item) => <li>{item}</li>}</For>
        </ul>
      </Show>
      <Show when={sessionCanApproveActions() && props.row.actionId}>
        {(id) => (
          <A href={buildActionReviewPath(id())} class={linkClass}>
            Open the record
          </A>
        )}
      </Show>
    </div>
  );
}

/** Follows updates while they happen. It is there only when there is something to follow. */
export function UpdateProgress(props: {
  standalone: boolean;
  now: number;
  query: string;
  /** Whether the page around it is about this resource. */
  lists: (id: string) => boolean;
}) {
  updateActionsStore.use();
  const [expanded, setExpanded] = createSignal<string>();
  const [showAll, setShowAll] = createSignal(false);
  const rows = createMemo(() =>
    updateProgressRows({
      subjects: patrolUpdatesStore.subjects(),
      stopped: patrolUpdatesStore.stopped(),
      actions: updateActionsStore.all(),
      now: props.now,
    }).filter((row) => props.lists(row.id) && row.name.toLowerCase().includes(props.query)),
  );
  const byId = createMemo(() => new Map(rows().map((row) => [row.id, row] as const)));
  const short = createMemo(() => {
    const left = { ...SHOWN };
    return rows().filter((row) => left[row.phase]-- > 0);
  });
  const ids = createMemo(() => (showAll() ? rows() : short()).map((row) => row.id));
  const hidden = () => rows().length - short().length;
  // A few phone rows already show every state. Keep the live totals and
  // column labels for screen readers, and the column widths for the rows.
  const compact = () => props.standalone && rows().length <= 3;

  return (
    <Show when={rows().length}>
      <TableCard>
        <section aria-label="Update progress" data-testid="update-progress">
          <div class={compact() ? 'max-sm:sr-only' : undefined}>
            <TableCardHeader
              title="Progress"
              actions={
                <span role="status" class={props.standalone ? 'max-sm:text-balance' : undefined}>
                  {updateProgressCounts(rows())}
                </span>
              }
            />
          </div>
          <PlatformDetailTable
            aria-label="Update progress"
            class={`table-fixed text-xs ${props.standalone ? narrowProgress : ''}`}
          >
            <PlatformDetailTableHeader
              class={compact() ? 'max-sm:[&>th]:py-0! max-sm:[&>th>span]:sr-only' : undefined}
            >
              <TableHead scope="col" class={getPlatformTableHeadClassForKind('name') + ' w-[45%]'}>
                <span>Resource</span>
              </TableHead>
              <TableHead scope="col" class={getPlatformTableHeadClassForKind('text')}>
                <span>Status</span>
              </TableHead>
              <TableHead
                scope="col"
                class={getPlatformTableHeadClassForKind('numeric-value') + ' w-24 sm:w-36'}
              >
                <span>When</span>
              </TableHead>
            </PlatformDetailTableHeader>
            <PlatformDetailTableBody>
              <For each={ids()}>
                {(id) => {
                  // A row that has just left still reads its last state while it is removed.
                  const row = createMemo<UpdateProgressRow>(
                    (last) => byId().get(id) ?? last,
                    byId().get(id)!,
                  );
                  const open = () => expanded() === id;
                  let summaryRow!: HTMLTableRowElement;
                  const toggle = () => {
                    // Escape closes through the disclosure while the record link still has focus.
                    if (
                      props.standalone &&
                      open() &&
                      summaryRow.nextElementSibling?.contains(document.activeElement)
                    ) {
                      summaryRow
                        .querySelector<HTMLButtonElement>('button[data-row-action]')
                        ?.focus();
                    }
                    setExpanded(open() ? undefined : id);
                  };
                  const detailId = 'update-progress-' + encodeURIComponent(id);
                  return (
                    <>
                      <TableRow
                        ref={summaryRow}
                        {...getPlatformResourceDetailRowInteractionProps({
                          expanded: open(),
                          onToggle: toggle,
                          class: getPlatformTableRowClass(),
                        })}
                      >
                        <TableCell class={getPlatformTableCellClassForKind('name')}>
                          <div class="flex min-w-0 items-center gap-1">
                            <SummaryRowActionButton
                              kind="disclosure"
                              expanded={open()}
                              subjectLabel={row().name}
                              controlsId={open() ? detailId : undefined}
                              hideWhenRowTappableOnMobile={true}
                              onAction={toggle}
                            />
                            <strong class="min-w-0 whitespace-normal font-semibold [overflow-wrap:anywhere]">
                              {row().name}
                            </strong>
                          </div>
                        </TableCell>
                        <TableCell class={getPlatformTableCellClassForKind('text')}>
                          <span class="flex items-center gap-1.5 whitespace-normal">
                            <StatusDot
                              size="sm"
                              variant={row().tone}
                              pulse={row().phase === 'now'}
                            />
                            <span
                              classList={{
                                'font-medium': row().phase === 'now' || row().phase === 'failed',
                                'text-red-700 dark:text-red-300': row().phase === 'failed',
                              }}
                            >
                              {row().label}
                            </span>
                          </span>
                        </TableCell>
                        <TableCell
                          class={
                            getPlatformTableCellClassForKind('numeric-value') +
                            ' tabular-nums text-muted'
                          }
                        >
                          <div
                            class="whitespace-normal"
                            title={row().at ? new Date(row().at!).toLocaleString() : undefined}
                          >
                            {updateProgressWhen(row(), props.now)}
                          </div>
                        </TableCell>
                      </TableRow>
                      <Show when={open()}>
                        <InlineDetailTableRow
                          cellId={detailId}
                          data-inline-detail-for={id}
                          colSpan={3}
                        >
                          <Details row={row()} />
                        </InlineDetailTableRow>
                      </Show>
                    </>
                  );
                }}
              </For>
            </PlatformDetailTableBody>
          </PlatformDetailTable>
          <Show when={hidden() > 0}>
            <button
              type="button"
              class={`min-h-11 w-full px-3 text-left text-xs sm:min-h-8 ${linkClass}`}
              aria-expanded={showAll()}
              onClick={() => setShowAll(!showAll())}
            >
              {showAll() ? 'Show fewer' : `Show ${hidden()} more`}
            </button>
          </Show>
        </section>
      </TableCard>
    </Show>
  );
}
