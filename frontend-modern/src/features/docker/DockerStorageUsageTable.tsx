import { Show, createMemo, onCleanup, type Component, type JSX } from 'solid-js';
import { StatusDot } from '@/components/shared/StatusDot';
import { TableCell, TableHead, TableRow } from '@/components/shared/Table';
import { InlineDetailTableRow } from '@/components/shared/InlineDetailTableRow';
import {
  InlineDetailPanel,
  compactDetailRows,
  compactDetailSections,
  makeDetailRow,
  type DetailSection,
} from '@/components/shared/DetailSectionTable';
import { RecordOwnerLink } from '@/features/platformPage/RecordOwnerLink';
import {
  PlatformResourceDetailToggleButton,
  createPlatformResourceDetailState,
  getPlatformResourceDetailRowClass,
} from '@/features/platformPage/PlatformResourceDetailTableRow';
import { getSimpleStatusIndicator } from '@/utils/status';
import { asTrimmedString } from '@/utils/stringUtils';
import { filterChipStatusDot } from '@/components/shared/FilterBar';
import {
  PlatformWindowedRows,
  PlatformResponsiveTableLabel,
  PlatformTableEmptyState,
  PlatformTableResetFiltersButton,
  PlatformTableToolbar,
  createPlatformTableFilterState,
  formatPlatformTableBytesValue,
  getPlatformTableCellClassForKind,
  getPlatformTableHeadClassForKind,
  type PlatformTableFilterOption,
  PlatformTableShell,
  withPlatformStatusCounts,
} from '@/features/platformPage/sharedPlatformPage';
import type { DockerStorageUsageMeta, Resource } from '@/types/resource';
import {
  applyDockerSourceFreshness,
  getDockerStorageStaleNotice,
  hasDockerEngineStorageUsage,
  hasDockerStorageUsageBucket,
  type DockerStaleNotice,
  type DockerStorageFilter,
} from './dockerPageModel';

const DOCKER_STORAGE_USAGE_FILTER_OPTIONS: PlatformTableFilterOption<DockerStorageFilter>[] = [
  { value: 'all', label: 'All' },
  {
    value: 'reclaimable',
    label: 'Reclaimable',
    tone: 'warning',
    leading: filterChipStatusDot('bg-amber-500'),
  },
  {
    value: 'active',
    label: 'Active',
    tone: 'success',
    leading: filterChipStatusDot('bg-emerald-500'),
  },
];
import {
  DockerStaleDataCue,
  DockerStaleReadingsNotice,
  DockerStorageStaleSourcesBanner,
  dockerResourceName,
  useDockerStorageFilter,
} from './DockerNativeTableShared';
import {
  getDockerHostRowName,
  useDockerHostIdentities,
  useDockerStorageStaleBannerScope,
} from './dockerHostIdentity';

const bucketValue = (
  bucket: DockerStorageUsageMeta | undefined,
  staleNotice: DockerStaleNotice | null,
): JSX.Element => {
  if (!hasDockerStorageUsageBucket(bucket)) return <span class="text-muted">—</span>;
  const totalSize = bucket?.totalSizeBytes ?? 0;
  const reclaimable = bucket?.reclaimableBytes ?? 0;
  const count = bucket?.totalCount ?? 0;
  const active = bucket?.activeCount ?? 0;
  const baseTitle = `${formatPlatformTableBytesValue(totalSize, '0 B')} total · ${active}/${count} active · ${formatPlatformTableBytesValue(reclaimable, '0 B')} reclaimable`;
  const title = staleNotice ? `${baseTitle} — ${staleNotice.detail}` : baseTitle;
  return (
    <span
      class={`block truncate tabular-nums text-base-content${staleNotice ? ' last-known-reading' : ''}`}
      title={title}
      data-storage-reading={staleNotice ? 'last-known' : 'current'}
    >
      <PlatformResponsiveTableLabel
        compact={formatPlatformTableBytesValue(totalSize, '0 B')}
        full={`${formatPlatformTableBytesValue(totalSize, '0 B')} · ${active}/${count}`}
      />
      <Show when={staleNotice}>
        <span class="sr-only">, last known</span>
      </Show>
    </span>
  );
};

const STORAGE_BUCKETS: ReadonlyArray<{
  label: string;
  bucket: (host: Resource) => DockerStorageUsageMeta | undefined;
}> = [
  { label: 'Images', bucket: (host) => host.docker?.imagesUsage },
  { label: 'Containers', bucket: (host) => host.docker?.containersUsage },
  { label: 'Volumes', bucket: (host) => host.docker?.volumesUsage },
  { label: 'Build cache', bucket: (host) => host.docker?.buildCacheUsage },
];

const bucketSection = (label: string, bucket?: DockerStorageUsageMeta): DetailSection | null => {
  if (!hasDockerStorageUsageBucket(bucket)) return null;
  const reclaimable = bucket?.reclaimableBytes ?? 0;
  return {
    label,
    rows: compactDetailRows([
      makeDetailRow('Size', formatPlatformTableBytesValue(bucket?.totalSizeBytes ?? 0, '0 B')),
      makeDetailRow('In use', `${bucket?.activeCount ?? 0} of ${bucket?.totalCount ?? 0}`),
      makeDetailRow('Reclaimable', formatPlatformTableBytesValue(reclaimable, '0 B'), {
        tone: reclaimable > 0 ? 'accent' : 'muted',
      }),
    ]),
  };
};

// What the operator came for: how much `docker system prune` would give back.
const storageSummary = (host: Resource): string => {
  const reclaimable = STORAGE_BUCKETS.reduce(
    (total, entry) => total + (entry.bucket(host)?.reclaimableBytes ?? 0),
    0,
  );
  return reclaimable > 0
    ? `${formatPlatformTableBytesValue(reclaimable, '0 B')} reclaimable in total`
    : 'Nothing reclaimable';
};

const StorageUsageDetail: Component<{ host: Resource; onClose: () => void }> = (props) => {
  const hostIdentities = useDockerHostIdentities();
  const staleNotice = createMemo(() => getDockerStorageStaleNotice(props.host));
  const indicator = () =>
    applyDockerSourceFreshness(
      props.host,
      getSimpleStatusIndicator(props.host.status),
      staleNotice,
    );
  const hostname = () =>
    asTrimmedString(props.host.docker?.hostname)
      ? hostIdentities().labelFor(props.host)
      : dockerResourceName(props.host);
  return (
    <InlineDetailPanel
      testId="docker-storage-detail"
      detailFor={props.host.id}
      title={getDockerHostRowName(props.host, hostIdentities()).label}
      status={indicator()}
      summary={storageSummary(props.host)}
      actions={
        <RecordOwnerLink subject={{ id: props.host.id, name: hostname(), type: 'docker-host' }} />
      }
      sections={compactDetailSections(
        STORAGE_BUCKETS.map((entry) => bucketSection(entry.label, entry.bucket(props.host))),
      )}
      onClose={props.onClose}
    >
      <DockerStaleReadingsNotice notice={staleNotice()} />
    </InlineDetailPanel>
  );
};

export const DockerStorageUsageTable: Component<{
  hosts: Resource[];
  sourceCount?: number;
  emptyIcon: JSX.Element;
  emptyTitle: string;
  emptyDescription: string;
  showToolbar?: boolean;
  externalSearch?: () => string;
  externalFilter?: () => DockerStorageFilter;
  onResetFilters?: () => void;
}> = (props) => {
  const hostIdentities = useDockerHostIdentities();
  const storageHosts = () => props.hosts.filter(hasDockerEngineStorageUsage);
  const tableState = createPlatformTableFilterState({
    resources: storageHosts,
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
  const drawer = createPlatformResourceDetailState({ idPrefix: 'docker-storage-detail' });
  const hasFilteredSourceRows = () => (props.sourceCount ?? props.hosts.length) > 0;
  const storageBannerScope = useDockerStorageStaleBannerScope();
  if (storageBannerScope) {
    onCleanup(
      storageBannerScope.registerUsage(tableState.filtered, () => storageHosts().length > 0),
    );
  }
  const staleBannerResources = createMemo(() =>
    storageBannerScope ? storageBannerScope.combinedResources() : tableState.filtered(),
  );

  return (
    <Show
      when={storageHosts().length > 0}
      fallback={
        <PlatformTableEmptyState
          icon={props.emptyIcon}
          title={hasFilteredSourceRows() ? 'No engine storage usage reported' : props.emptyTitle}
          description={
            hasFilteredSourceRows()
              ? 'Hosts are present, but none have reported the Docker / Podman disk-usage snapshot yet.'
              : props.emptyDescription
          }
        />
      }
    >
      <div class="space-y-3">
        <Show when={props.showToolbar !== false}>
          <PlatformTableToolbar
            search={tableState.search}
            onSearchChange={tableState.setSearch}
            searchPlaceholder="Search storage usage"
            searchSuggestions={tableState.searchSuggestions}
            status={tableState.status()}
            onStatusChange={tableState.setStatus}
            statusOptions={withPlatformStatusCounts(
              DOCKER_STORAGE_USAGE_FILTER_OPTIONS,
              tableState.countForStatus,
            )}
            visible={tableState.visible()}
            total={tableState.total()}
            rowNoun="hosts"
            hasActiveFilters={tableState.hasActiveFilters()}
            onResetFilters={canResetFilters() ? resetFilters : undefined}
          />
        </Show>

        <DockerStorageStaleSourcesBanner resources={staleBannerResources()} />

        <Show
          when={tableState.filtered().length > 0}
          fallback={
            <PlatformTableEmptyState
              icon={props.emptyIcon}
              title="No storage rows match current filters"
              description="Adjust the search or status filter to see more rows."
              actions={
                canResetFilters() ? (
                  <PlatformTableResetFiltersButton onReset={resetFilters} />
                ) : undefined
              }
            />
          }
        >
          <PlatformTableShell
            title="Engine Storage Usage"
            tableClass="min-w-full table-fixed text-xs md:min-w-[1080px]"
            header={
              <>
                <TableHead
                  class={`${getPlatformTableHeadClassForKind('name')} platform-table-mobile-w-30 md:w-[22%]`}
                >
                  Host
                </TableHead>
                <TableHead
                  class={`${getPlatformTableHeadClassForKind('numeric-value')} platform-table-mobile-w-20 md:w-[19%]`}
                >
                  Images
                </TableHead>
                <TableHead
                  class={`${getPlatformTableHeadClassForKind('numeric-value')} platform-table-mobile-w-20 md:w-[19%]`}
                >
                  <PlatformResponsiveTableLabel compact="Ctrs" full="Containers" />
                </TableHead>
                <TableHead
                  class={`${getPlatformTableHeadClassForKind('numeric-value')} platform-table-mobile-w-20 md:w-[20%]`}
                >
                  <PlatformResponsiveTableLabel compact="Vols" full="Volumes" />
                </TableHead>
                <TableHead
                  class={`${getPlatformTableHeadClassForKind('numeric-value')} platform-table-phone-hidden md:w-[20%]`}
                >
                  Build Cache
                </TableHead>
              </>
            }
            body={
              <>
                <PlatformWindowedRows items={tableState.filtered} estimatedRowHeight={32}>
                  {(host) => {
                    const name = () => getDockerHostRowName(host, hostIdentities()).label;
                    const staleNotice = createMemo(() => getDockerStorageStaleNotice(host));
                    const indicator = () =>
                      applyDockerSourceFreshness(
                        host,
                        getSimpleStatusIndicator(host.status),
                        staleNotice,
                      );
                    const detailRowId = () => drawer.detailRowId(host);
                    const isExpanded = () => drawer.isExpanded(host);
                    return (
                      <>
                        <TableRow
                          class={`${getPlatformResourceDetailRowClass(isExpanded())} text-[11px] sm:text-xs`}
                          data-docker-storage-row={host.id}
                          onClick={() => drawer.toggle(host)}
                        >
                          <TableCell class={getPlatformTableCellClassForKind('name')}>
                            <div
                              class={`flex min-w-0 gap-2 ${staleNotice() ? 'items-start sm:items-center' : 'items-center'}`}
                            >
                              <PlatformResourceDetailToggleButton
                                expanded={isExpanded()}
                                resourceLabel={name()}
                                controlsId={detailRowId()}
                                onToggle={() => drawer.toggle(host)}
                              />
                              <StatusDot
                                size="sm"
                                variant={indicator().variant}
                                title={indicator().label}
                                class={staleNotice() ? 'mt-1 sm:mt-0' : undefined}
                                ariaHidden
                              />
                              <div
                                class={
                                  staleNotice()
                                    ? 'flex min-w-0 flex-1 flex-col items-start gap-0.5 sm:flex-row sm:items-center sm:gap-1.5'
                                    : 'flex min-w-0 flex-1 items-center gap-1.5'
                                }
                              >
                                <span
                                  class="block max-w-full truncate font-semibold text-base-content"
                                  title={name()}
                                >
                                  {name()}
                                </span>
                                <DockerStaleDataCue notice={staleNotice()} scope="storage-usage" />
                              </div>
                            </div>
                          </TableCell>
                          <TableCell
                            class={`${getPlatformTableCellClassForKind('numeric-value')} text-base-content`}
                          >
                            {bucketValue(host.docker?.imagesUsage, staleNotice())}
                          </TableCell>
                          <TableCell
                            class={`${getPlatformTableCellClassForKind('numeric-value')} text-base-content`}
                          >
                            {bucketValue(host.docker?.containersUsage, staleNotice())}
                          </TableCell>
                          <TableCell
                            class={`${getPlatformTableCellClassForKind('numeric-value')} text-base-content`}
                          >
                            {bucketValue(host.docker?.volumesUsage, staleNotice())}
                          </TableCell>
                          <TableCell
                            class={`${getPlatformTableCellClassForKind('numeric-value')} platform-table-phone-hidden text-base-content`}
                          >
                            {bucketValue(host.docker?.buildCacheUsage, staleNotice())}
                          </TableCell>
                        </TableRow>
                        <Show when={isExpanded()}>
                          <InlineDetailTableRow
                            cellId={detailRowId()}
                            colspan={5}
                            data-inline-docker-storage-detail-for={host.id}
                          >
                            <StorageUsageDetail host={host} onClose={() => drawer.close(host)} />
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

export default DockerStorageUsageTable;
