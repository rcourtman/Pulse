import { createMemo, For, Index, Show, Suspense, lazy } from 'solid-js';
import { StatusDot } from '@/components/shared/StatusDot';
import { TableHead, TableCell, TableRow } from '@/components/shared/Table';
import { SummaryRowActionButton } from '@/components/shared/SummaryRowActionButton';
import { InlineDetailTableRow } from '@/components/shared/InlineDetailTableRow';
import { getPlatformResourceDetailRowInteractionProps } from '@/features/platformPage/PlatformResourceDetailTableRow';
import {
  PlatformDetailTable,
  PlatformDetailTableBody,
  PlatformDetailTableHeader,
  getPlatformTableHeadClassForKind,
  getPlatformTableCellClassForKind,
  getPlatformTableRowClass,
} from '@/features/platformPage/sharedPlatformPage';
import ChevronRight from 'lucide-solid/icons/chevron-right';
import CircleAlert from 'lucide-solid/icons/circle-alert';
import { TableCardHeader } from '@/components/shared/TableCardHeader';
import { PatrolUpdateMark } from '@/features/patrol/PatrolUpdateMark';
import { formatRelativeTime } from '@/utils/format';
import {
  primarySections,
  matchingPackages,
  nextStep,
  sectionNames,
  type Section,
  type UpdateRow,
} from './model';

const UpdateDetails = lazy(() => import('./UpdateDetails'));

function problems(row: UpdateRow) {
  return row.checks.flatMap((check) => (check.problem ? [check.problem] : [])).join(' · ');
}

function powerSummary(rows: UpdateRow[]) {
  const online = rows.filter((row) => row.resource.status === 'online').length;
  const offline = rows.filter((row) => row.resource.status === 'offline').length;
  return [online && `${online} online`, offline && `${offline} offline`]
    .filter(Boolean)
    .join(' · ');
}

type ReportProps = {
  row: UpdateRow;
  now: number;
  commonProblem?: string;
  commonStep?: string;
};

function primaryCheck(row: UpdateRow) {
  // Proxmox can include updates needing new packages. Use the larger count.
  return (
    row.checks
      .filter((check) => !check.problem)
      .sort((a, b) => (b.count ?? 0) - (a.count ?? 0))[0] ?? row.checks[0]
  );
}

function ReportResult(props: ReportProps) {
  const row = () => props.row;
  const primary = () => primaryCheck(row());
  const summary = () => {
    const check = primary();
    const packages = `${check.count} ${check.count === 1 ? 'package' : 'packages'}`;
    if (check.source === 'Image registry') {
      if (check.problem) return check.count ? 'Last reported · New image' : '';
      return check.count ? 'New image' : 'No updates reported';
    }
    if (check.problem) return check.count ? `Last reported · ${packages}` : '';
    if (check.count) return `${check.source} · ${packages}`;
    return `${check.source} · ${
      check.source === 'APT' ? 'No updates found in local lists' : 'No updates reported'
    }`;
  };
  const refresh = () => !primary().problem && primary().aptRefreshMarkerAt;
  const age = (stamp: number) => formatRelativeTime(stamp, { compact: true, now: props.now });
  return (
    <div class="whitespace-normal [overflow-wrap:anywhere]">
      <span class="flex flex-wrap items-center gap-x-2 gap-y-1">
        <span
          classList={{
            'text-blue-700 dark:text-blue-300': row().state === 'pending',
            'text-muted': row().state === 'reported',
            'font-medium': row().state === 'unknown',
          }}
        >
          {summary()}
        </span>
        <Show when={row().security}>
          {(count) => (
            <span class="rounded border border-amber-300 bg-amber-50 px-1.5 text-xs font-medium text-amber-900 @max-2xs:px-0.5 dark:border-amber-700 dark:bg-amber-950/40 dark:text-amber-200">
              {count()} security
            </span>
          )}
        </Show>
        <Show when={row().reboot}>
          <span class="rounded border border-border px-1.5 text-xs font-medium @max-2xs:px-0.5">
            Restart required
          </span>
        </Show>
        <Show when={row().state === 'pending'}>
          <PatrolUpdateMark resourceId={row().id} />
        </Show>
      </span>
      <Show when={!props.commonProblem && problems(row())}>
        {(problem) => <span class="block text-xs">{problem()}</span>}
      </Show>
      <Show when={!props.commonStep && nextStep(row())}>
        {(step) => <span class="block text-xs text-muted">{step()}</span>}
      </Show>
      <Show when={primary().caveat}>
        {(caveat) => <span class="block text-xs text-muted">{caveat()}. There may be more.</span>}
      </Show>
      <Show when={!primary().caveat && refresh()}>
        {(stamp) => (
          <time
            class="block text-xs text-muted"
            dateTime={new Date(stamp()).toISOString()}
            title={new Date(stamp()).toLocaleString()}
          >
            APT list refresh recorded {age(stamp())}
          </time>
        )}
      </Show>
      <Show when={row().checks[0].image}>
        <span class="platform-table-phone-only-inline text-muted"> {row().checks[0].image}</span>
      </Show>
    </div>
  );
}

function Report(props: ReportProps) {
  const age = (stamp: number) => formatRelativeTime(stamp, { compact: true, now: props.now });
  const local = () => props.row.sources?.[0] ?? props.row;
  return (
    <>
      <TableCell class={getPlatformTableCellClassForKind('text')}>
        <Show when={props.row.sources}>
          <strong>Agent</strong>
        </Show>
        <ReportResult {...props} row={local()} />
        <Show when={props.row.sources?.[1]}>
          {(node) => (
            <div class="mt-1 whitespace-normal text-xs [overflow-wrap:anywhere]">
              <Show when={node().resource.status === 'offline'}>
                <StatusDot
                  size="xs"
                  variant="danger"
                  title="Container offline"
                  ariaLabel="Container offline"
                />{' '}
              </Show>
              <strong>Proxmox node check · {node().name}</strong> · {node().resource.status}
              <Show when={primaryCheck(node()).checkedAt}>{(stamp) => <> · {age(stamp())}</>}</Show>
              <ReportResult row={node()} now={props.now} />
            </div>
          )}
        </Show>
      </TableCell>
      <TableCell
        class={getPlatformTableCellClassForKind('numeric-value') + ' tabular-nums text-muted'}
      >
        <Show when={primaryCheck(local()).checkedAt}>
          {(stamp) => (
            <time
              class="@max-2xs:whitespace-normal @max-2xs:wrap-anywhere"
              dateTime={new Date(stamp()).toISOString()}
              title={new Date(stamp()).toLocaleString()}
            >
              {age(stamp())}
            </time>
          )}
        </Show>
      </TableCell>
    </>
  );
}

export function UpdateGroup(props: {
  section: Section;
  rows: UpdateRow[];
  byId: Map<string, UpdateRow>;
  now: number;
  query: string;
  filtered: boolean;
  collapsed?: boolean;
  onCollapse: (collapsed: boolean) => void;
  expanded?: string;
  standalone: boolean;
  onExpand: (id?: string) => void;
}) {
  const title = () => sectionNames[props.section];
  const primary = () => primarySections.includes(props.section);
  const collapseByDefault = (expanded?: string) =>
    !primary() &&
    !props.filtered &&
    props.rows.length > 1 &&
    !props.rows.some(
      (row) => row.id === expanded || row.reboot || (row.state === 'reported' && problems(row)),
    );
  const open = () => !(props.collapsed ?? collapseByDefault(props.expanded));
  const commonProblem = createMemo(() => {
    const rows = props.rows;
    if (props.section !== 'verify' || rows.length < 2 || rows.some((row) => row.sources)) return;
    const message = problems(rows[0]);
    return message && rows.every((row) => problems(row) === message) ? message : undefined;
  });
  // Said once above the rows when it is the same for all of them.
  const commonStep = createMemo(() => {
    if (!commonProblem()) return;
    const step = nextStep(props.rows[0]);
    return step && props.rows.every((row) => nextStep(row) === step) ? step : undefined;
  });
  const summary = createMemo(() => {
    if (props.section === 'missingPackages' || props.section === 'missingImages')
      return powerSummary(props.rows);
    const parent = props.rows[0]?.parent;
    return parent && props.rows.every((row) => row.parent === parent) ? parent : undefined;
  });
  const ids = createMemo(() => props.rows.map((row) => row.id));
  const hasImages = () => props.rows.some((row) => row.kind === 'images');
  return (
    <section aria-label={title()}>
      <Show
        when={primary()}
        fallback={
          <h2>
            <button
              type="button"
              aria-expanded={open()}
              onClick={() => props.onCollapse(open())}
              class="flex w-full items-center gap-2 px-3 py-1.5 text-left text-xs hover:bg-surface-hover focus-visible:outline-2 focus-visible:-outline-offset-2 focus-visible:outline-blue-500"
            >
              <ChevronRight
                class="size-4 shrink-0 text-muted"
                classList={{ 'rotate-90': open() }}
                aria-hidden="true"
              />
              <span class="font-medium">{title()}</span>
              <span class="rounded bg-surface-alt px-1.5 text-xs tabular-nums">
                {props.rows.length}
              </span>
              <span class="ml-auto text-right text-xs text-muted [overflow-wrap:anywhere]">
                {summary()}
              </span>
            </button>
          </h2>
        }
      >
        <TableCardHeader
          title={
            <h2 class="flex items-center gap-2">
              {title()} <span class="tabular-nums text-base-content">{props.rows.length}</span>
            </h2>
          }
          actions={
            <Show when={summary()}>
              {(parent) => <span class="[overflow-wrap:anywhere]">On {parent()}</span>}
            </Show>
          }
        />
      </Show>
      <Show when={open()}>
        <Show when={commonProblem()}>
          {(message) => (
            <div class="flex items-start gap-2 border-b border-border bg-amber-500/5 px-3 py-2 text-xs text-amber-800 dark:text-amber-300">
              <CircleAlert class="size-4 shrink-0" aria-hidden="true" />
              <span>
                {message()}
                <Show when={commonStep()}>{(step) => <span class="block">{step()}</span>}</Show>
              </span>
            </div>
          )}
        </Show>
        <PlatformDetailTable
          aria-label={title()}
          class="table-fixed text-xs @max-2xs:[&_td:not([colspan])]:px-0.5"
        >
          <PlatformDetailTableHeader>
            <TableHead
              class={getPlatformTableHeadClassForKind('name') + ' w-[27%] @max-2xs:w-1/3!'}
            >
              {props.section === 'images' ? 'Container' : 'Resource'}
            </TableHead>
            <TableHead
              class={
                getPlatformTableHeadClassForKind('text') + ' platform-table-phone-hidden w-[27%]'
              }
            >
              {hasImages() ? 'Image / source' : 'Source'}
            </TableHead>
            <TableHead class={getPlatformTableHeadClassForKind('text')}>Result</TableHead>
            <TableHead
              class={
                getPlatformTableHeadClassForKind('numeric-value') + ' w-20 sm:w-24 @max-2xs:w-1/4'
              }
            >
              Checked
            </TableHead>
          </PlatformDetailTableHeader>
          <PlatformDetailTableBody>
            <For each={ids()}>
              {(id) => {
                const row = () => props.byId.get(id)!;
                const expanded = () => props.expanded === id;
                let summaryRow!: HTMLTableRowElement;
                const toggle = () => {
                  const fromDetail = summaryRow.nextElementSibling?.contains(
                    document.activeElement,
                  );
                  if (
                    (props.standalone || row().kind === 'images') &&
                    expanded() &&
                    (fromDetail || summaryRow.contains(document.activeElement))
                  ) {
                    // A refresh can move the open row into an otherwise collapsed group.
                    if (props.collapsed === undefined && collapseByDefault())
                      props.onCollapse(false);
                    // Return focus before the owner link disappears, even when a
                    // matching package preview stays mounted.
                    summaryRow
                      .querySelector<HTMLButtonElement>('button[data-row-action]')
                      ?.focus({ preventScroll: true });
                    // Enlarged reports can leave the focused name above the viewport.
                    if (fromDetail && primary()) summaryRow.scrollIntoView?.({ block: 'nearest' });
                  }
                  props.onExpand(expanded() ? undefined : id);
                };
                const matches = createMemo(() => matchingPackages(row(), props.query));
                const context = () => [row().guest, row().parent].filter(Boolean).join(' · ');
                const source = () =>
                  row().sources
                    ? 'Agent + Proxmox node'
                    : row().checks[0].image ||
                      row()
                        .checks.map((check) => check.source)
                        .join(' + ');
                const status = () => row().resource.status;
                const detailId = 'update-details-' + encodeURIComponent(id);
                return (
                  <>
                    <TableRow
                      ref={summaryRow}
                      {...getPlatformResourceDetailRowInteractionProps({
                        expanded: expanded(),
                        onToggle: toggle,
                        class:
                          getPlatformTableRowClass() +
                          (props.standalone && primary() ? ' max-sm:*:align-top' : ''),
                      })}
                    >
                      <TableCell class={getPlatformTableCellClassForKind('name')}>
                        <div class="flex min-w-0 items-center gap-1 @max-2xs:focus-within:flex-wrap">
                          <SummaryRowActionButton
                            kind="disclosure"
                            expanded={expanded()}
                            subjectLabel={[row().name, context()].filter(Boolean).join(' · ')}
                            controlsId={expanded() ? detailId : undefined}
                            hideWhenRowTappableOnMobile={true}
                            onAction={toggle}
                          />
                          <StatusDot
                            size="xs"
                            variant={
                              status() === 'online'
                                ? 'success'
                                : status() === 'offline'
                                  ? 'danger'
                                  : 'muted'
                            }
                            title={status()}
                            ariaLabel={status()}
                          />
                          <span class="min-w-0 whitespace-normal [overflow-wrap:anywhere]">
                            <strong class="font-semibold">{row().name}</strong>
                            <Show when={context() && !(props.section === 'images' && summary())}>
                              <span class="text-[11px] text-muted"> · {context()}</span>
                            </Show>
                            <Show when={status() === 'offline'}>
                              <span class="text-[11px] text-muted"> · offline</span>
                            </Show>
                          </span>
                        </div>
                      </TableCell>
                      <TableCell
                        class={
                          getPlatformTableCellClassForKind('text') + ' platform-table-phone-hidden'
                        }
                      >
                        <div class="whitespace-normal [overflow-wrap:anywhere]">{source()}</div>
                      </TableCell>
                      <Report
                        row={row()}
                        now={props.now}
                        commonProblem={commonProblem()}
                        commonStep={commonStep()}
                      />
                    </TableRow>
                    <Show when={expanded() || matches().length}>
                      <InlineDetailTableRow
                        cellId={detailId}
                        data-inline-detail-for={id}
                        colSpan={4}
                        class="@max-2xs:[&_.grid.flex-1]:basis-full"
                      >
                        <Suspense
                          fallback={
                            <span role="status" class="text-xs text-muted">
                              Loading report…
                            </span>
                          }
                        >
                          <Show
                            when={row().sources}
                            fallback={
                              <UpdateDetails
                                row={row()}
                                expanded={expanded()}
                                matches={matches()}
                              />
                            }
                          >
                            {(sources) => (
                              <Index each={sources()}>
                                {(source, i) => {
                                  const found = createMemo(() =>
                                    matchingPackages(source(), props.query),
                                  );
                                  return (
                                    <Show when={expanded() || found().length}>
                                      <section class="space-y-2 py-2 text-xs [overflow-wrap:anywhere] not-first:border-t border-border">
                                        <h3 class="font-medium">
                                          {i ? 'Proxmox node check' : 'Agent inside the container'}{' '}
                                          · {source().name}
                                        </h3>
                                        <UpdateDetails
                                          row={source()}
                                          expanded={expanded()}
                                          matches={found()}
                                        />
                                      </section>
                                    </Show>
                                  );
                                }}
                              </Index>
                            )}
                          </Show>
                        </Suspense>
                      </InlineDetailTableRow>
                    </Show>
                  </>
                );
              }}
            </For>
          </PlatformDetailTableBody>
        </PlatformDetailTable>
      </Show>
    </section>
  );
}
