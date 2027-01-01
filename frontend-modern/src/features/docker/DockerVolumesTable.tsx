import { Show, createMemo, onCleanup, type Component } from 'solid-js';
import { TableCell, TableRow } from '@/components/shared/Table';
import { asTrimmedString } from '@/utils/stringUtils';
import { filterChipStatusDot } from '@/components/shared/FilterBar';
import {
  PlatformWindowedRows,
  PlatformSortableTableHead,
  PlatformTableEmptyState,
  PlatformTableRelativeTimeValue,
  PlatformTableResetFiltersButton,
  PlatformTableToolbar,
  createPlatformTableFilterState,
  createPlatformTableSortState,
  formatPlatformTableDateTimeValue,
  getPlatformTableCellClassForKind,
  getPlatformTableDateTimeSortValue,
  type PlatformTableFilterOption,
  PlatformTableShell,
  type PlatformTableSortValue,
  withPlatformStatusCounts,
} from '@/features/platformPage/sharedPlatformPage';
import {
  PlatformResourceDetailToggleButton,
  PlatformResourceDetailTableRow,
  createPlatformResourceDetailState,
  createPlatformResourceLabelResolver,
  getPlatformResourceDetailRowClass,
} from '@/features/platformPage/PlatformResourceDetailTableRow';
import {
  DockerResourceNameCell,
  DockerStaleDataCue,
  DockerStaleReadingsNotice,
  DockerStorageStaleSourcesBanner,
  dockerByteValue,
  dockerNumberValue,
  dockerResourceName,
  dockerTextValue,
  type DockerNativeTableProps,
  useDockerStorageFilter,
} from './DockerNativeTableShared';
import { useDockerStorageStaleBannerScope } from './dockerHostIdentity';
import {
  applyDockerSourceFreshness,
  getDockerStaleNotice,
  isDockerVolumeUseUnknown,
  type DockerStorageFilter,
} from './dockerPageModel';

const DOCKER_VOLUME_FILTER_OPTIONS: PlatformTableFilterOption<DockerStorageFilter>[] = [
  { value: 'all', label: 'All' },
  {
    value: 'active',
    label: 'In use',
    tone: 'success',
    leading: filterChipStatusDot('bg-emerald-500'),
  },
  {
    value: 'reclaimable',
    label: 'Unused',
    tone: 'warning',
    leading: filterChipStatusDot('bg-amber-500'),
  },
];
import type { Resource } from '@/types/resource';
import { getSimpleStatusIndicator } from '@/utils/status';

const DOCKER_VOLUME_SORT_KEYS = [
  'volume',
  'driver',
  'scope',
  'size',
  'refs',
  'created',
  'mountpoint',
] as const;

type DockerVolumeSortKey = (typeof DOCKER_VOLUME_SORT_KEYS)[number];

const getDockerVolumeSortValue = (
  resource: Resource,
  key: DockerVolumeSortKey,
): PlatformTableSortValue => {
  switch (key) {
    case 'volume':
      return dockerResourceName(resource);
    case 'driver':
      return asTrimmedString(resource.docker?.driver) || null;
    case 'scope':
      return asTrimmedString(resource.docker?.scope) || null;
    case 'size':
      return typeof resource.docker?.sizeBytes === 'number' && resource.docker.sizeBytes > 0
        ? resource.docker.sizeBytes
        : null;
    case 'refs':
      return typeof resource.docker?.refCount === 'number' && !isDockerVolumeUseUnknown(resource)
        ? resource.docker.refCount
        : null;
    case 'created':
      return getPlatformTableDateTimeSortValue(resource.docker?.createdAt);
    case 'mountpoint':
      return asTrimmedString(resource.docker?.mountpoint) || null;
    default:
      key satisfies never;
      return null;
  }
};

export const DockerVolumesTable: Component<
  Omit<DockerNativeTableProps, 'externalStatus'> & {
    externalFilter?: () => DockerStorageFilter;
    onResetFilters?: () => void;
  }
> = (props) => {
  const tableState = createPlatformTableFilterState({
    resources: () => props.resources,
    initialStatus: 'all' as DockerStorageFilter,
    filter: useDockerStorageFilter(),
    externalSearch: props.externalSearch,
    externalStatus: props.externalFilter,
  });
  const canResetFilters = () =>
    Boolean(props.onResetFilters) ||
    (props.externalSearch === undefined && props.externalFilter === undefined);
  const resetFilters = () => {
    if (props.onResetFilters) {
      props.onResetFilters();
      return;
    }
    tableState.resetFilters();
  };
  const drawer = createPlatformResourceDetailState({ idPrefix: 'docker-volume-drawer' });
  const resolveResourceLabel = createPlatformResourceLabelResolver(() => props.resources);
  const sort = createPlatformTableSortState({
    storageKey: 'dockerVolumes',
    sortKeys: DOCKER_VOLUME_SORT_KEYS,
    descendingFirst: ['size', 'refs', 'created'],
  });
  const sortedRows = createMemo(() =>
    sort.sortRows(tableState.filtered(), getDockerVolumeSortValue),
  );
  const storageBannerScope = useDockerStorageStaleBannerScope();
  if (storageBannerScope) {
    onCleanup(
      storageBannerScope.registerVolumes(tableState.filtered, () => props.resources.length > 0),
    );
  }
  const showStaleBanner = () => !storageBannerScope?.hasActiveUsageTable();
  const staleBannerResources = createMemo(() =>
    storageBannerScope ? storageBannerScope.combinedResources() : tableState.filtered(),
  );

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
        <Show when={props.showToolbar !== false}>
          <PlatformTableToolbar
            search={tableState.search}
            onSearchChange={tableState.setSearch}
            searchPlaceholder="Search volumes"
            searchSuggestions={tableState.searchSuggestions}
            status={tableState.status()}
            onStatusChange={tableState.setStatus}
            statusOptions={withPlatformStatusCounts(
              DOCKER_VOLUME_FILTER_OPTIONS,
              tableState.countForStatus,
            )}
            visible={tableState.visible()}
            total={tableState.total()}
            rowNoun="volumes"
            hasActiveFilters={tableState.hasActiveFilters()}
            onResetFilters={canResetFilters() ? resetFilters : undefined}
          />
        </Show>

        <Show when={showStaleBanner()}>
          <DockerStorageStaleSourcesBanner resources={staleBannerResources()} />
        </Show>

        <Show
          when={tableState.filtered().length > 0}
          fallback={
            <PlatformTableEmptyState
              icon={props.emptyIcon}
              title="No volumes match current filters"
              description="Adjust the search or status filter to see more Docker volumes."
              actions={
                canResetFilters() ? (
                  <PlatformTableResetFiltersButton onReset={resetFilters} />
                ) : undefined
              }
            />
          }
        >
          <PlatformTableShell
            title={props.title ?? 'Volumes'}
            tableClass="min-w-full table-fixed text-xs md:min-w-[1120px]"
            header={
              <>
                <PlatformSortableTableHead
                  kind="name"
                  sort={sort}
                  sortKey="volume"
                  class="platform-table-mobile-w-38 md:w-[22%]"
                >
                  Volume
                </PlatformSortableTableHead>
                <PlatformSortableTableHead
                  kind="text"
                  sort={sort}
                  sortKey="driver"
                  class="platform-table-phone-hidden md:w-[12%]"
                >
                  Driver
                </PlatformSortableTableHead>
                <PlatformSortableTableHead
                  kind="text"
                  sort={sort}
                  sortKey="scope"
                  class="platform-table-phone-hidden md:w-[10%]"
                >
                  Scope
                </PlatformSortableTableHead>
                <PlatformSortableTableHead
                  kind="numeric-value"
                  sort={sort}
                  sortKey="size"
                  class="platform-table-mobile-w-20 md:w-[10%]"
                >
                  Size
                </PlatformSortableTableHead>
                <PlatformSortableTableHead
                  kind="numeric-value"
                  sort={sort}
                  sortKey="refs"
                  class="platform-table-mobile-w-15 md:w-[8%]"
                >
                  Refs
                </PlatformSortableTableHead>
                <PlatformSortableTableHead
                  kind="text"
                  sort={sort}
                  sortKey="created"
                  class="platform-table-mobile-w-25 md:w-[14%]"
                >
                  Created
                </PlatformSortableTableHead>
                <PlatformSortableTableHead
                  kind="text"
                  sort={sort}
                  sortKey="mountpoint"
                  class="hidden md:table-cell md:w-[24%]"
                >
                  Mountpoint
                </PlatformSortableTableHead>
              </>
            }
            body={
              <>
                <PlatformWindowedRows items={sortedRows} estimatedRowHeight={32}>
                  {(resource) => {
                    const staleNotice = () => getDockerStaleNotice(resource);
                    const indicator = () =>
                      applyDockerSourceFreshness(
                        resource,
                        getSimpleStatusIndicator(resource.status),
                      );
                    const sizeText = () => dockerByteValue(resource.docker?.sizeBytes);
                    const hasSize = () => sizeText() !== '—';
                    const hasRefs = () =>
                      typeof resource.docker?.refCount === 'number' &&
                      Number.isFinite(resource.docker.refCount) &&
                      !isDockerVolumeUseUnknown(resource);
                    const detailRowId = () => drawer.detailRowId(resource);
                    const isExpanded = () => drawer.isExpanded(resource);
                    return (
                      <>
                        <TableRow
                          class={`${getPlatformResourceDetailRowClass(isExpanded())} text-[11px] sm:text-xs`}
                          data-docker-volume-row={resource.id}
                          onClick={() => drawer.toggle(resource)}
                        >
                          <DockerResourceNameCell
                            resource={resource}
                            volumeName
                            indicator={indicator()}
                            detail={<DockerStaleDataCue notice={staleNotice()} scope="volume" />}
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
                            class={`${getPlatformTableCellClassForKind('text')} platform-table-phone-hidden text-base-content`}
                          >
                            {dockerTextValue(resource.docker?.driver)}
                          </TableCell>
                          <TableCell
                            class={`${getPlatformTableCellClassForKind('text')} platform-table-phone-hidden text-base-content`}
                          >
                            {dockerTextValue(resource.docker?.scope)}
                          </TableCell>
                          <TableCell
                            class={`${getPlatformTableCellClassForKind('numeric-value')} text-base-content`}
                          >
                            <Show when={hasSize()} fallback="—">
                              <span
                                class={staleNotice() ? 'last-known-reading' : undefined}
                                title={staleNotice()?.detail}
                                data-size-reading={staleNotice() ? 'last-known' : 'current'}
                              >
                                {sizeText()}
                                <Show when={staleNotice()}>
                                  <span class="sr-only">, last known</span>
                                </Show>
                              </span>
                            </Show>
                          </TableCell>
                          <TableCell
                            class={`${getPlatformTableCellClassForKind('numeric-value')} text-base-content`}
                          >
                            <Show when={hasRefs()} fallback={dockerNumberValue(undefined)}>
                              <span
                                class={staleNotice() ? 'last-known-reading' : undefined}
                                title={staleNotice()?.detail}
                                data-refs-reading={staleNotice() ? 'last-known' : 'current'}
                              >
                                {dockerNumberValue(resource.docker?.refCount)}
                                <Show when={staleNotice()}>
                                  <span class="sr-only">, last known</span>
                                </Show>
                              </span>
                            </Show>
                          </TableCell>
                          <TableCell
                            class={`${getPlatformTableCellClassForKind('text')} text-base-content`}
                          >
                            <span
                              class="block truncate"
                              title={formatPlatformTableDateTimeValue(resource.docker?.createdAt)}
                            >
                              <PlatformTableRelativeTimeValue
                                value={resource.docker?.createdAt}
                                compact={false}
                              />
                            </span>
                          </TableCell>
                          <TableCell
                            class={`${getPlatformTableCellClassForKind('text')} hidden text-base-content md:table-cell`}
                          >
                            <span
                              class="block truncate"
                              title={dockerTextValue(resource.docker?.mountpoint)}
                            >
                              {dockerTextValue(resource.docker?.mountpoint)}
                            </span>
                          </TableCell>
                        </TableRow>
                        <PlatformResourceDetailTableRow
                          resource={resource}
                          statusIndicator={indicator()}
                          open={isExpanded()}
                          detailRowId={detailRowId()}
                          colSpan={7}
                          resolveResourceLabel={resolveResourceLabel}
                          context={
                            <DockerStaleReadingsNotice notice={staleNotice()} class="mb-3" />
                          }
                          onClose={() => drawer.close(resource)}
                        />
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

export default DockerVolumesTable;
