import { Show, createMemo, type Component } from 'solid-js';
import { TableCell, TableRow } from '@/components/shared/Table';
import { InlineDetailTableRow } from '@/components/shared/InlineDetailTableRow';
import { asTrimmedString } from '@/utils/stringUtils';
import { titleCaseDelimitedLabel } from '@/utils/textPresentation';
import {
  PlatformWindowedRows,
  PLATFORM_HEALTH_FILTER_OPTIONS,
  PlatformSortableTableHead,
  PlatformTableEmptyState,
  PlatformTableResetFiltersButton,
  PlatformTableToolbar,
  createPlatformTableFilterState,
  createPlatformTableSortState,
  getPlatformTableCellClassForKind,
  getPlatformTableDateTimeSortValue,
  PlatformTableRelativeTimeValue,
  PlatformTableShell,
  type PlatformTableSortValue,
  withPlatformStatusCounts,
} from '@/features/platformPage/sharedPlatformPage';
import {
  PlatformResourceDetailToggleButton,
  createPlatformResourceDetailState,
  getPlatformResourceDetailRowClass,
} from '@/features/platformPage/PlatformResourceDetailTableRow';
import {
  compactDetailRows,
  makeDetailRow,
  type DetailSection,
} from '@/components/shared/DetailSectionTable';
import {
  DockerNativeDetailPanel,
  DockerResourceNameCell,
  DockerStaleDataCue,
  DockerSwarmStaleSourcesBanner,
  dockerDetailTimestampRow,
  dockerDetailToneForVariant,
  dockerLabelsSection,
  dockerReportedBySection,
  dockerNumberValue,
  dockerResourceName,
  dockerStateTextToneClass,
  dockerTextValue,
  type DockerNativeTableProps,
} from './DockerNativeTableShared';
import {
  compareDockerTasks,
  filterDockerResources,
  getDockerStaleNotice,
  mapDockerTaskReportedStatus,
  mapDockerTaskStatus,
  type DockerResourceStatusFilter,
} from './dockerPageModel';
import type { Resource } from '@/types/resource';

const DOCKER_TASK_SORT_KEYS = [
  'task',
  'service',
  'slot',
  'desired',
  'current',
  'node',
  'started',
] as const;

type DockerTaskSortKey = (typeof DOCKER_TASK_SORT_KEYS)[number];

const getDockerTaskSortValue = (
  resource: Resource,
  key: DockerTaskSortKey,
): PlatformTableSortValue => {
  switch (key) {
    case 'task':
      return dockerResourceName(resource);
    case 'service':
      return asTrimmedString(resource.docker?.serviceName) || null;
    case 'slot':
      return typeof resource.docker?.slot === 'number' ? resource.docker.slot : null;
    case 'desired':
      return asTrimmedString(resource.docker?.desiredState) || null;
    case 'current':
      return asTrimmedString(resource.docker?.currentState) || null;
    case 'node':
      return asTrimmedString(resource.docker?.nodeName || resource.docker?.nodeId) || null;
    case 'started':
      return getPlatformTableDateTimeSortValue(resource.docker?.startedAt);
    default:
      key satisfies never;
      return null;
  }
};

// The drawer leads with why a task failed or what Docker last said about it,
// for a phone that cannot hover the Current cell; otherwise where it runs.
const taskReason = (resource: Resource): string =>
  asTrimmedString(resource.docker?.error) || asTrimmedString(resource.docker?.message) || '';

const taskSummary = (resource: Resource): string => {
  const reason = taskReason(resource);
  if (reason) return reason;
  const node = asTrimmedString(resource.docker?.nodeName || resource.docker?.nodeId);
  const service = asTrimmedString(resource.docker?.serviceName);
  return [service ? `Task of ${service}` : '', node ? `on ${node}` : ''].filter(Boolean).join(' ');
};

const buildTaskDetailSections = (resource: Resource, now: number): Array<DetailSection | null> => {
  const status = mapDockerTaskReportedStatus(resource);
  return [
    {
      label: 'Task',
      rows: compactDetailRows([
        makeDetailRow('Service', asTrimmedString(resource.docker?.serviceName), { wrap: true }),
        typeof resource.docker?.slot === 'number'
          ? makeDetailRow('Slot', String(resource.docker.slot))
          : null,
        makeDetailRow(
          'Node',
          asTrimmedString(resource.docker?.nodeName || resource.docker?.nodeId),
          { wrap: true },
        ),
        makeDetailRow('Image', asTrimmedString(resource.docker?.image), { wrap: true }),
        makeDetailRow('Task ID', asTrimmedString(resource.docker?.taskId), { wrap: true }),
      ]),
    },
    {
      label: 'State',
      rows: compactDetailRows([
        makeDetailRow(
          'Desired',
          titleCaseDelimitedLabel(resource.docker?.desiredState, { fallback: '' }),
        ),
        makeDetailRow('Current', status.label, {
          title: asTrimmedString(resource.docker?.currentState) || undefined,
          tone: dockerDetailToneForVariant(status.variant),
        }),
        // The summary already reads the error, or the message when there is
        // none; the other one, if Docker sent both, stays here.
        asTrimmedString(resource.docker?.error)
          ? makeDetailRow('Message', asTrimmedString(resource.docker?.message), { wrap: true })
          : null,
        dockerDetailTimestampRow('Started', resource.docker?.startedAt, now),
        dockerDetailTimestampRow('Finished', resource.docker?.completedAt, now),
      ]),
    },
    dockerReportedBySection(resource),
    dockerLabelsSection('Labels', resource.docker?.labels),
  ];
};

export const DockerTasksTable: Component<DockerNativeTableProps> = (props) => {
  const tableState = createPlatformTableFilterState({
    resources: () => props.resources,
    initialStatus: 'all' as DockerResourceStatusFilter,
    filter: filterDockerResources,
  });
  const sort = createPlatformTableSortState({
    storageKey: 'dockerTasks',
    sortKeys: DOCKER_TASK_SORT_KEYS,
    descendingFirst: ['started'],
  });
  const sortedRows = createMemo(() =>
    sort.sortRows([...tableState.filtered()].sort(compareDockerTasks), getDockerTaskSortValue),
  );
  const drawer = createPlatformResourceDetailState({ idPrefix: 'docker-task-detail' });

  return (
    <Show
      when={props.resources.length > 0}
      fallback={
        <PlatformTableEmptyState
          icon={props.emptyIcon}
          title={props.emptyTitle}
          description={props.emptyDescription}
        />
      }
    >
      <div class="space-y-3">
        <DockerSwarmStaleSourcesBanner
          section="tasks"
          resources={tableState.filtered}
          active={() => props.resources.length > 0}
        />
        <Show when={props.showToolbar !== false}>
          <PlatformTableToolbar
            search={tableState.search}
            onSearchChange={tableState.setSearch}
            searchPlaceholder="Search Swarm tasks"
            searchSuggestions={tableState.searchSuggestions}
            status={tableState.status()}
            onStatusChange={tableState.setStatus}
            statusOptions={withPlatformStatusCounts(
              PLATFORM_HEALTH_FILTER_OPTIONS,
              tableState.countForStatus,
            )}
            visible={tableState.visible()}
            total={tableState.total()}
            rowNoun="tasks"
            hasActiveFilters={tableState.hasActiveFilters()}
            onResetFilters={tableState.resetFilters}
          />
        </Show>

        <Show
          when={tableState.filtered().length > 0}
          fallback={
            <PlatformTableEmptyState
              icon={props.emptyIcon}
              title="No Swarm tasks match current filters"
              description="Adjust the search or status filter to see more Docker Swarm tasks."
              actions={<PlatformTableResetFiltersButton onReset={tableState.resetFilters} />}
            />
          }
        >
          <PlatformTableShell
            title={props.title ?? 'Swarm Tasks'}
            tableClass="min-w-full table-fixed text-xs md:min-w-[1160px]"
            header={
              <>
                <PlatformSortableTableHead
                  kind="name"
                  sort={sort}
                  sortKey="task"
                  class="platform-table-mobile-w-30 md:w-[18%]"
                >
                  Task
                </PlatformSortableTableHead>
                <PlatformSortableTableHead
                  kind="text"
                  sort={sort}
                  sortKey="service"
                  class="platform-table-mobile-w-15 md:w-[18%]"
                >
                  Service
                </PlatformSortableTableHead>
                <PlatformSortableTableHead
                  kind="numeric-value"
                  sort={sort}
                  sortKey="slot"
                  class="platform-table-narrow-hidden hidden md:table-cell md:w-[8%]"
                >
                  Slot
                </PlatformSortableTableHead>
                <PlatformSortableTableHead
                  kind="text"
                  sort={sort}
                  sortKey="desired"
                  class="platform-table-phone-hidden md:w-[12%]"
                >
                  Desired
                </PlatformSortableTableHead>
                <PlatformSortableTableHead
                  kind="text"
                  sort={sort}
                  sortKey="current"
                  class="platform-table-mobile-w-15 md:w-[16%]"
                >
                  Current
                </PlatformSortableTableHead>
                <PlatformSortableTableHead
                  kind="text"
                  sort={sort}
                  sortKey="node"
                  class="platform-table-mobile-w-15 md:w-[16%]"
                >
                  Node
                </PlatformSortableTableHead>
                <PlatformSortableTableHead
                  kind="text"
                  sort={sort}
                  sortKey="started"
                  class="platform-table-narrow-hidden hidden md:table-cell md:w-[12%]"
                >
                  Started
                </PlatformSortableTableHead>
              </>
            }
            body={
              <>
                <PlatformWindowedRows items={sortedRows} estimatedRowHeight={32}>
                  {(resource) => {
                    const detailRowId = () => drawer.detailRowId(resource);
                    const isExpanded = () => drawer.isExpanded(resource);
                    const indicator = () => mapDockerTaskStatus(resource);
                    const reported = () => mapDockerTaskReportedStatus(resource);
                    const staleNotice = () => getDockerStaleNotice(resource);
                    const currentTitle = () => {
                      const raw = dockerTextValue(
                        resource.docker?.error ||
                          resource.docker?.message ||
                          resource.docker?.currentState,
                      );
                      const stale = staleNotice();
                      if (!stale) return raw;
                      return raw === '—' ? stale.detail : `${raw} · ${stale.detail}`;
                    };
                    const desiredText = () =>
                      titleCaseDelimitedLabel(resource.docker?.desiredState, { fallback: '—' });
                    const hasDesired = () => desiredText() !== '—';
                    const hasStarted = () => Boolean(asTrimmedString(resource.docker?.startedAt));
                    return (
                      <>
                        <TableRow
                          class={`${getPlatformResourceDetailRowClass(isExpanded())} text-[11px] sm:text-xs`}
                          data-docker-task-row={resource.id}
                          onClick={() => drawer.toggle(resource)}
                        >
                          <DockerResourceNameCell
                            resource={resource}
                            indicator={indicator()}
                            detail={<DockerStaleDataCue notice={staleNotice()} scope="task" />}
                            stackDetailOnMobile={Boolean(staleNotice())}
                            detailToggle={
                              <PlatformResourceDetailToggleButton
                                expanded={isExpanded()}
                                resourceLabel={dockerResourceName(resource)}
                                controlsId={detailRowId()}
                                onToggle={() => drawer.toggle(resource)}
                              />
                            }
                          />
                          <TableCell
                            class={`${getPlatformTableCellClassForKind('text')} text-base-content`}
                          >
                            {dockerTextValue(resource.docker?.serviceName)}
                          </TableCell>
                          <TableCell
                            class={`${getPlatformTableCellClassForKind('numeric-value')} platform-table-narrow-hidden hidden text-base-content md:table-cell`}
                          >
                            {dockerNumberValue(resource.docker?.slot)}
                          </TableCell>
                          <TableCell
                            class={`${getPlatformTableCellClassForKind('text')} platform-table-phone-hidden text-base-content`}
                          >
                            {/* Read as words beside Current; Docker's token on hover. */}
                            <Show when={hasDesired()} fallback="—">
                              <span
                                class={staleNotice() ? 'opacity-50' : undefined}
                                title={
                                  staleNotice()
                                    ? `${dockerTextValue(resource.docker?.desiredState)} — ${staleNotice()?.detail}`
                                    : dockerTextValue(resource.docker?.desiredState)
                                }
                                data-desired-reading={staleNotice() ? 'last-known' : 'current'}
                              >
                                {desiredText()}
                                <Show when={staleNotice()}>
                                  <span class="sr-only">, last known</span>
                                </Show>
                              </span>
                            </Show>
                          </TableCell>
                          <TableCell
                            class={`${getPlatformTableCellClassForKind('text')} text-base-content`}
                          >
                            {/* Preserve the last reported task state at a glance; stale
                                snapshots surface their warning on the row dot and cue. */}
                            <span
                              class={`block truncate ${dockerStateTextToneClass(
                                reported().variant,
                              )}${staleNotice() ? ' opacity-50' : ''}`}
                              title={currentTitle()}
                              data-docker-task-state={reported().variant}
                              data-task-state-reading={staleNotice() ? 'last-known' : 'current'}
                            >
                              {reported().label}
                              <Show when={staleNotice()}>
                                <span class="sr-only">, last known</span>
                              </Show>
                            </span>
                          </TableCell>
                          <TableCell
                            class={`${getPlatformTableCellClassForKind('text')} text-base-content`}
                          >
                            {dockerTextValue(resource.docker?.nodeName || resource.docker?.nodeId)}
                          </TableCell>
                          <TableCell
                            class={`${getPlatformTableCellClassForKind('text')} platform-table-narrow-hidden hidden text-base-content md:table-cell`}
                          >
                            {/* Swarm reports a raw RFC3339 stamp with microseconds; an age
                                reads at a glance and the stamp stays in the title. */}
                            <Show
                              when={hasStarted()}
                              fallback={
                                <PlatformTableRelativeTimeValue
                                  value={resource.docker?.startedAt}
                                />
                              }
                            >
                              <span
                                class={staleNotice() ? 'opacity-50' : undefined}
                                title={
                                  staleNotice()
                                    ? `${dockerTextValue(resource.docker?.startedAt)} — ${staleNotice()?.detail}`
                                    : dockerTextValue(resource.docker?.startedAt)
                                }
                                data-started-reading={staleNotice() ? 'last-known' : 'current'}
                              >
                                <PlatformTableRelativeTimeValue
                                  value={resource.docker?.startedAt}
                                />
                                <Show when={staleNotice()}>
                                  <span class="sr-only">, last known</span>
                                </Show>
                              </span>
                            </Show>
                          </TableCell>
                        </TableRow>
                        <Show when={isExpanded()}>
                          <InlineDetailTableRow
                            cellId={detailRowId()}
                            colspan={7}
                            data-inline-docker-task-detail-for={resource.id}
                          >
                            <DockerNativeDetailPanel
                              testId="docker-task-detail"
                              resource={resource}
                              status={indicator()}
                              summary={taskSummary(resource)}
                              sections={(now) => buildTaskDetailSections(resource, now)}
                              onClose={() => drawer.close(resource)}
                            />
                          </InlineDetailTableRow>
                        </Show>
                      </>
                    );
                  }}
                </PlatformWindowedRows>
              </>
            }
          />
        </Show>
      </div>
    </Show>
  );
};

export default DockerTasksTable;
