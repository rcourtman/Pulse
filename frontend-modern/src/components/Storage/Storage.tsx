import { Component, Show, createEffect } from 'solid-js';
import { InlineNotice } from '@/components/shared/InlineNotice';
import StorageContentCard from '@/components/Storage/StorageContentCard';
import StoragePageControls from '@/components/Storage/StoragePageControls';
import {
  describeStaleSourceItems,
  type StaleSourceItem,
} from '@/features/platformPage/staleSourceSummary';
import { useRelativeTimeNow } from '@/utils/relativeTimeClock';
import {
  DEFAULT_STORAGE_DISK_GROUP_FILTER,
  DEFAULT_STORAGE_DISK_ROLE_FILTER,
  DEFAULT_STORAGE_SELECTED_NODE_ID,
  DEFAULT_STORAGE_SOURCE_FILTER,
  DEFAULT_STORAGE_STATUS_FILTER,
} from './storagePageState';
import { useStoragePageModel } from './useStoragePageModel';
import type { StoragePageResourceSource } from './useStoragePageResources';

// Names the affected storage sources or disk hosts and the age of each one's
// last reading, so operators see at a glance which host or shared pool went
// quiet without hovering individual rows. Ticks on the shared relative clock;
// aria-live="off" prevents the outer role="status" notice from re-announcing.
const StorageStaleReadingDetail = (props: {
  kind: 'pools' | 'disks';
  items: readonly StaleSourceItem[];
  variant?: 'stale' | 'collection';
}) => {
  const now = useRelativeTimeNow();
  const detail = () =>
    describeStaleSourceItems(
      props.items,
      now(),
      props.kind === 'disks'
        ? {
            sourceLabel: 'disk',
            moreNoun: ['more host', 'more hosts'],
          }
        : {
            sourceLabel: 'storage',
            moreNoun: ['more source', 'more sources'],
          },
    );

  return (
    <Show when={detail()}>
      {(text) =>
        props.variant === 'collection' ? (
          <p
            class="mt-1 text-xs font-medium leading-5"
            aria-live="off"
            data-testid="storage-collection-notice-detail"
          >
            {text()}
          </p>
        ) : (
          <p
            class="mt-1 text-xs font-medium leading-5"
            aria-live="off"
            data-testid="storage-stale-notice-detail"
          >
            {text()}
          </p>
        )
      }
    </Show>
  );
};

type StorageProps = {
  forcedView?: 'pools' | 'disks';
  forcedSourceFilter?: string;
  // `suppressSourceFilter` drops the redundant Source chip from the
  // controls toolbar since the platform page already locks source scope
  // through `forcedSourceFilter`. `suppressNodeFilter` lets platform
  // pages use the search input for host/node scoping, matching their
  // overview-page filter contract.
  suppressSourceFilter?: boolean;
  suppressNodeFilter?: boolean;
  filterAriaLabel?: string;
  filterSearchPlaceholder?: string;
  filterSearchEmptyMessage?: string;
  resourceSource?: StoragePageResourceSource;
  // False while the platform page shows another tab; `?resource=` links
  // then belong to that tab.
  routeActive?: boolean;
};

const Storage: Component<StorageProps> = (props) => {
  const {
    kioskMode,
    linkedNodeLabel,
    selectedNodeId,
    setSelectedNodeId,
    view,
    setView,
    search,
    setSearch,
    sourceFilter,
    setSourceFilter,
    healthFilter,
    diskRoleFilter,
    setDiskRoleFilter,
    diskRoleOptions,
    diskGroupFilter,
    setDiskGroupFilter,
    diskGroupOptions,
    sortKey,
    setSortKey,
    sortDirection,
    setSortDirection,
    groupBy,
    setGroupBy,
    storageFilterStatus,
    setStorageFilterStatus,
    storageFilterGroupBy,
    sourceFilterOptions,
    nodeFilterOptions,
    clearPinnedSummaryScope,
    clearStorageFilters,
    activeSummaryStorageResourceId,
    physicalDisks,
    getDiskAlertResourceIds,
    getDiskAlerts,
    nodes,
    groupedRecords,
    expandedGroups,
    toggleGroup,
    expandedPoolId,
    setExpandedPoolId,
    storageGrowthBySeriesId,
    storageGrowthColumnLabel,
    nodeOnlineByLabel,
    highlightedRecordId,
    getRecordAlertState,
    getRecordAlerts,
    hoveredStorageResourceId,
    isLoadingPools,
    selectedDiskId,
    staleReadingsNotice,
    collectionFailureNotice,
    setClearSurfaceRootRef,
    setHoveredStorageResourceId,
    setSelectedDiskId,
    setSummaryTableRootRef,
  } = useStoragePageModel({
    forcedSourceFilter: () => props.forcedSourceFilter,
    resourceSource: props.resourceSource,
    routeActive: () => props.routeActive ?? true,
  });

  createEffect(() => {
    if (!props.forcedView) return;
    if (view() !== props.forcedView) {
      setView(props.forcedView);
    }
  });

  createEffect(() => {
    if (!props.suppressNodeFilter) return;
    if (selectedNodeId() !== DEFAULT_STORAGE_SELECTED_NODE_ID) {
      setSelectedNodeId(DEFAULT_STORAGE_SELECTED_NODE_ID);
    }
  });

  const suppressSourceFilter = () =>
    Boolean(props.suppressSourceFilter || props.forcedSourceFilter);

  const hasActiveFilters = () =>
    Boolean(linkedNodeLabel()) ||
    search().trim() !== '' ||
    storageFilterStatus() !== DEFAULT_STORAGE_STATUS_FILTER ||
    (!suppressSourceFilter() && sourceFilter() !== DEFAULT_STORAGE_SOURCE_FILTER) ||
    (!props.suppressNodeFilter && selectedNodeId() !== DEFAULT_STORAGE_SELECTED_NODE_ID) ||
    (view() === 'disks' &&
      (diskRoleFilter() !== DEFAULT_STORAGE_DISK_ROLE_FILTER ||
        diskGroupFilter() !== DEFAULT_STORAGE_DISK_GROUP_FILTER));

  return (
    <div ref={setClearSurfaceRootRef} class="space-y-4" data-testid="storage-page">
      <div class="space-y-4" data-testid="storage-interaction-surface">
        <div data-summary-clear-ignore>
          <StoragePageControls
            kioskMode={kioskMode}
            view={view}
            setView={setView}
            showViewTabs={!props.forcedView}
            search={search}
            setSearch={setSearch}
            filterAriaLabel={props.filterAriaLabel}
            searchPlaceholder={props.filterSearchPlaceholder}
            searchEmptyMessage={props.filterSearchEmptyMessage}
            groupBy={groupBy}
            setGroupBy={setGroupBy}
            sortKey={sortKey}
            setSortKey={setSortKey}
            sortDirection={sortDirection}
            setSortDirection={setSortDirection}
            statusFilter={storageFilterStatus}
            setStatusFilter={setStorageFilterStatus}
            sourceFilter={sourceFilter}
            setSourceFilter={setSourceFilter}
            sourceOptions={sourceFilterOptions}
            suppressSourceFilter={props.suppressSourceFilter || Boolean(props.forcedSourceFilter)}
            suppressNodeFilter={props.suppressNodeFilter}
            linkedNodeLabel={linkedNodeLabel()}
            diskRoleFilter={diskRoleFilter}
            setDiskRoleFilter={setDiskRoleFilter}
            diskRoleOptions={diskRoleOptions}
            diskGroupFilter={diskGroupFilter}
            setDiskGroupFilter={setDiskGroupFilter}
            diskGroupOptions={diskGroupOptions}
            nodeFilterOptions={nodeFilterOptions()}
            selectedNodeId={selectedNodeId}
            setSelectedNodeId={setSelectedNodeId}
            storageFilterGroupBy={storageFilterGroupBy}
          />
        </div>

        <Show when={staleReadingsNotice()}>
          {(notice) => (
            <InlineNotice tone="warning" role="status" data-testid="storage-stale-notice">
              <Show
                when={notice().kind === 'disks'}
                fallback={
                  <>
                    <strong>Some storage pool readings are stale.</strong> Capacity, usage, and
                    health for affected pools show the last successful poll, not current conditions.
                  </>
                }
              >
                <>
                  <strong>Some physical disk readings are stale.</strong> SMART health, temperature,
                  and wear for affected disks show the last successful poll, not current conditions.
                </>
              </Show>
              <StorageStaleReadingDetail kind={notice().kind} items={notice().items} />
            </InlineNotice>
          )}
        </Show>

        <Show when={collectionFailureNotice()}>
          {(notice) => (
            <InlineNotice tone="warning" role="status" data-testid="storage-collection-notice">
              <Show
                when={notice().kind === 'disks'}
                fallback={
                  <>
                    <strong>Some storage pool collections failed.</strong> Capacity, usage, and
                    health for affected pools show the last successful poll because Pulse could not
                    refresh storage data.
                  </>
                }
              >
                <>
                  <strong>Some physical disk collections failed.</strong> SMART health, temperature,
                  and wear for affected disks show the last successful poll because Pulse could not
                  refresh disk data.
                </>
              </Show>
              <StorageStaleReadingDetail
                kind={notice().kind}
                items={notice().items}
                variant="collection"
              />
            </InlineNotice>
          )}
        </Show>

        <StorageContentCard
          view={view}
          physicalDisks={physicalDisks}
          getDiskAlertResourceIds={getDiskAlertResourceIds}
          getDiskAlerts={getDiskAlerts}
          nodes={nodes}
          sourceFilter={sourceFilter}
          sourceFilterLocked={suppressSourceFilter}
          healthFilter={healthFilter}
          diskRoleFilter={diskRoleFilter}
          diskGroupFilter={diskGroupFilter}
          selectedNodeId={selectedNodeId}
          search={search}
          groupedRecords={groupedRecords}
          groupBy={groupBy}
          expandedGroups={expandedGroups}
          toggleGroup={toggleGroup}
          expandedPoolId={expandedPoolId}
          setExpandedPoolId={setExpandedPoolId}
          storageGrowthBySeriesId={storageGrowthBySeriesId}
          storageGrowthColumnLabel={storageGrowthColumnLabel}
          nodeOnlineByLabel={nodeOnlineByLabel}
          highlightedRecordId={highlightedRecordId}
          getRecordAlertState={getRecordAlertState}
          getRecordAlerts={getRecordAlerts}
          isLoadingPools={isLoadingPools}
          clearPinnedSummaryScope={clearPinnedSummaryScope}
          highlightedSummaryResourceId={activeSummaryStorageResourceId}
          hoveredStorageResourceId={hoveredStorageResourceId}
          setTableRootRef={setSummaryTableRootRef}
          setHoveredStorageResourceId={setHoveredStorageResourceId}
          selectedDiskId={selectedDiskId}
          setSelectedDiskId={setSelectedDiskId}
          hasActiveFilters={hasActiveFilters}
          onResetFilters={clearStorageFilters}
        />
      </div>
    </div>
  );
};

export default Storage;
