import { createMemo, For, Show } from 'solid-js';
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
import { formatRelativeTime } from '@/utils/format';
import {
  primarySections,
  matchingPackages,
  sectionNames,
  type Section,
  type UpdateRow,
} from './model';
import { PackageVersion, UpdateDetails } from './UpdateDetails';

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

function Report(props: { row: UpdateRow; now: number; commonProblem?: string }) {
  const row = () => props.row;
  const primary = () => row().checks.find((check) => !check.problem) ?? row().checks[0];
  const summary = () => {
    if (row().conflict) return 'Reports disagree';
    const check = primary();
    if (check.problem)
      return check.count
        ? `Last reported · ${check.count} ${check.count === 1 ? 'package' : 'packages'}`
        : '';
    const source = check.source !== 'Image registry' ? check.source + ' · ' : '';
    if (check.source === 'Image registry') return check.count ? 'New image' : 'No updates reported';
    if (check.count) return `${source}${check.count} ${check.count === 1 ? 'package' : 'packages'}`;
    return (
      source + (check.source === 'APT' ? 'No updates found in local lists' : 'No updates reported')
    );
  };
  const refresh = () => !row().conflict && !primary().problem && primary().aptRefreshMarkerAt;
  const age = (stamp: number) => formatRelativeTime(stamp, { compact: true, now: props.now });
  return (
    <>
      <TableCell class={getPlatformTableCellClassForKind('text')}>
        <div class="whitespace-normal [overflow-wrap:anywhere]">
          <span class="flex flex-wrap items-center gap-x-2 gap-y-1">
            <span
              classList={{
                'font-semibold text-blue-700 dark:text-blue-300': row().state === 'pending',
                'text-muted': row().state === 'reported',
                'font-medium': row().state === 'unknown',
              }}
            >
              {summary()}
            </span>
            <Show when={row().reboot}>
              <span class="rounded border border-border px-1.5 text-xs font-medium">
                Restart required
              </span>
            </Show>
          </span>
          <Show when={!props.commonProblem && problems(row())}>
            {(problem) => <span class="block text-xs">{problem()}</span>}
          </Show>
          <Show when={refresh()}>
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
            <span class="platform-table-phone-only-inline text-muted">
              {' '}
              {row().checks[0].image}
            </span>
          </Show>
        </div>
      </TableCell>
      <TableCell
        class={getPlatformTableCellClassForKind('numeric-value') + ' tabular-nums text-muted'}
      >
        <Show when={!row().conflict && primary().checkedAt}>
          {(stamp) => (
            <time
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
  onExpand: (id?: string) => void;
}) {
  const title = () => sectionNames[props.section];
  const primary = () => primarySections.includes(props.section);
  const open = () =>
    !(
      props.collapsed ??
      (!primary() &&
        !props.filtered &&
        props.rows.length > 1 &&
        !props.rows.some(
          (row) =>
            row.id === props.expanded || row.reboot || (row.state === 'reported' && problems(row)),
        ))
    );
  const commonProblem = createMemo(() => {
    const rows = props.rows;
    if (props.section !== 'verify' || rows.length < 2) return;
    const message = problems(rows[0]);
    return message && rows.every((row) => problems(row) === message) ? message : undefined;
  });
  const summary = createMemo(() => {
    if (props.section === 'missingPackages' || props.section === 'missingImages')
      return powerSummary(props.rows);
    const parent = props.rows[0]?.parent;
    return parent && props.rows.every((row) => row.parent === parent) ? parent : undefined;
  });
  const ids = createMemo(() => props.rows.map((row) => row.id));
  const hasImages = () => props.rows.some((row) => row.checks[0].source === 'Image registry');
  return (
    <section aria-label={title()}>
      <Show
        when={primary()}
        fallback={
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
            <span class="rounded bg-surface-alt px-1.5 text-xs font-semibold tabular-nums">
              {props.rows.length}
            </span>
            <span class="ml-auto text-right text-xs text-muted [overflow-wrap:anywhere]">
              {summary()}
            </span>
          </button>
        }
      >
        <TableCardHeader
          title={
            <span class="flex items-center gap-2">
              {title()} <span class="tabular-nums text-base-content">{props.rows.length}</span>
            </span>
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
              {message()}
            </div>
          )}
        </Show>
        <PlatformDetailTable aria-label={title()} class="table-fixed text-xs">
          <PlatformDetailTableHeader>
            <TableHead class={getPlatformTableHeadClassForKind('name') + ' w-[27%]'}>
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
            <TableHead class={getPlatformTableHeadClassForKind('numeric-value') + ' w-20 sm:w-24'}>
              Checked
            </TableHead>
          </PlatformDetailTableHeader>
          <PlatformDetailTableBody>
            <For each={ids()}>
              {(id) => {
                const row = () => props.byId.get(id)!;
                const expanded = () => props.expanded === id;
                const toggle = () => props.onExpand(expanded() ? undefined : id);
                const matches = createMemo(() => matchingPackages(row(), props.query));
                const context = () => [row().guest, row().parent].filter(Boolean).join(' · ');
                const source = () =>
                  row().checks[0].image ||
                  row()
                    .checks.map((check) => check.source)
                    .join(' + ');
                const status = () => row().resource.status;
                const detailId = 'update-details-' + encodeURIComponent(id);
                return (
                  <>
                    <TableRow
                      {...getPlatformResourceDetailRowInteractionProps({
                        expanded: expanded(),
                        onToggle: toggle,
                        class: getPlatformTableRowClass(),
                      })}
                    >
                      <TableCell class={getPlatformTableCellClassForKind('name')}>
                        <div class="flex min-w-0 items-center gap-1">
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
                      <Report row={row()} now={props.now} commonProblem={commonProblem()} />
                    </TableRow>
                    <Show when={expanded() || matches().length}>
                      <InlineDetailTableRow
                        cellId={detailId}
                        data-inline-detail-for={id}
                        colSpan={4}
                      >
                        <Show
                          when={expanded()}
                          fallback={
                            <div class="space-y-1 text-xs [overflow-wrap:anywhere]">
                              <Show
                                when={row().checks.find((check) => check.source === 'APT')?.problem}
                              >
                                <span class="text-muted">Previously reported packages</span>
                              </Show>
                              <For each={matches().slice(0, 3)}>
                                {(pkg) => <PackageVersion pkg={pkg} />}
                              </For>
                              <Show when={matches().length > 3}>
                                <span class="text-muted">+{matches().length - 3} more matches</span>
                              </Show>
                            </div>
                          }
                        >
                          <UpdateDetails row={row()} query={props.query} />
                        </Show>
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
