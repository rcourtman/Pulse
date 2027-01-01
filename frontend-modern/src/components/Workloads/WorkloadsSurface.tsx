import ArrowUpIcon from 'lucide-solid/icons/arrow-up';
import { For, Show, createMemo, type JSX } from 'solid-js';
import { Portal } from 'solid-js/web';

import { buildInfrastructureWorkspacePath } from '@/components/Settings/infrastructureWorkspaceModel';
import { EmptyState } from '@/components/shared/EmptyState';
import { ActionIconButton, Button, ButtonLink } from '@/components/shared/Button';
import { DisclosureNotice } from '@/components/shared/DisclosureNotice';
import { TableCard } from '@/components/shared/TableCard';
import { TableCardHeader } from '@/components/shared/TableCardHeader';
import { returnFocusToSearchField } from '@/features/platformPage/searchFocusReturn';
import { sessionCanReadInfrastructureSettings } from '@/stores/sessionSettingsCapabilities';
import type { ViewMode } from '@/types/workloads';
import { sourcePlatformScopeMatchesFilter } from '@/utils/sourcePlatforms';
import { getWorkloadsNoInventoryState } from '@/utils/workloadEmptyStatePresentation';
import {
  DEFAULT_WORKLOADS_STATUS_MODE,
  DEFAULT_WORKLOADS_VIEW_MODE,
  hasActiveWorkloadsFilters,
} from './workloadsFilterModel';
import { WorkloadsTable } from './WorkloadsTable';
import { WorkloadWebLinksAction } from './WorkloadWebLinksAction';
import type { WorkloadInventorySourceIssue } from './workloadInventorySourceIssues';
import type { WorkloadsState } from './useWorkloadsState';

// The owning platform page builds the one workload state (it also feeds the
// page's WorkloadsFilter) and passes it here; the surface only renders it.
// forcedPlatform and forcedViewMode repeat the scope the page gave that state.
export interface WorkloadsSurfaceProps {
  state: WorkloadsState;
  forcedPlatform?: string;
  forcedViewMode?: ViewMode;
  emptyStateDescription?: string;
  emptyStateTitle?: string;
  tableTitle?: JSX.Element;
}

type TableOnlyEmptyState = {
  title: string;
  description: string;
  actionLabel?: string;
};

const INVENTORY_ISSUE_SCOPES: Record<WorkloadInventorySourceIssue['type'], string> = {
  docker: 'docker',
  kubernetes: 'kubernetes',
  pve: 'proxmox-pve',
  vmware: 'vmware-vsphere',
};

function WorkloadInventoryIssueList(props: { issues: readonly WorkloadInventorySourceIssue[] }) {
  return (
    <div
      class="w-full max-w-2xl border-t border-border pt-3 text-left"
      data-testid="workload-inventory-source-issues"
    >
      <ul class="divide-y divide-border">
        <For each={props.issues}>
          {(issue) => (
            <li class="py-3">
              <div class="flex flex-col gap-2 sm:flex-row sm:items-start sm:justify-between">
                <div class="min-w-0 space-y-1">
                  <p class="text-sm font-semibold text-base-content">
                    {issue.stateLabel}: {issue.name}
                  </p>
                  <p class="text-sm leading-6 text-muted">{issue.description}</p>
                </div>
                <span class="shrink-0 rounded-sm bg-amber-50 px-2 py-0.5 text-xs font-medium text-amber-700 dark:bg-amber-950/25 dark:text-amber-200">
                  {issue.coverageLabel}
                </span>
              </div>
            </li>
          )}
        </For>
      </ul>
    </div>
  );
}

export function WorkloadsSurface(props: WorkloadsSurfaceProps) {
  const state = props.state;
  const tableReady = () => state.surfaceConnected() && state.surfaceInitialDataReceived();
  const platformInventoryIssues = createMemo(() =>
    (state.workloadInventoryIssues?.() ?? []).filter((issue) =>
      sourcePlatformScopeMatchesFilter(INVENTORY_ISSUE_SCOPES[issue.type], props.forcedPlatform),
    ),
  );
  const hasInventory = () => state.allGuests().length > 0;
  // Apply source health to the inventory, not to the search result. A
  // filtered-empty table must still explain what the user's filters did.
  const emptyInventoryIssues = () => (hasInventory() ? [] : platformInventoryIssues());
  const hasManyInventoryIssues = () => platformInventoryIssues().length > 3;
  const tableOnlyFiltersActive = () =>
    hasActiveWorkloadsFilters({
      search: state.search(),
      viewMode: props.forcedViewMode !== undefined ? DEFAULT_WORKLOADS_VIEW_MODE : state.viewMode(),
      statusMode: state.statusMode(),
      hostFilterValue: state.hostFilterConfig()?.value,
      platformFilterValue: state.platformFilterConfig()?.value,
      namespaceFilterValue: state.namespaceFilterConfig()?.value,
      clusterFilterValue: state.clusterFilterConfig?.()?.value,
      containerRuntimeFilterValue: state.containerRuntimeFilterConfig()?.value,
    });
  const handleResetFilters = () => {
    if (state.resetFilters) {
      state.resetFilters();
      return;
    }
    state.setSearch?.('');
    if (props.forcedViewMode === undefined) {
      state.setViewMode?.(DEFAULT_WORKLOADS_VIEW_MODE);
    }
    state.setStatusMode?.(DEFAULT_WORKLOADS_STATUS_MODE);
    state.hostFilterConfig?.()?.onChange('');
    state.platformFilterConfig?.()?.onChange('');
    state.namespaceFilterConfig?.()?.onChange('');
    state.clusterFilterConfig?.()?.onChange('');
    state.containerRuntimeFilterConfig?.()?.onChange('');
  };
  const tableOnlyEmptyState = createMemo<TableOnlyEmptyState>(() => {
    if (tableOnlyFiltersActive()) {
      return state.workloadsGuestsEmptyState();
    }

    if (emptyInventoryIssues().length > 0) {
      // Falls back to the shared helper rather than a local literal so the
      // infrastructureRead gate cannot be bypassed by whichever path renders.
      return (
        state.workloadsNoInventoryState?.() ??
        getWorkloadsNoInventoryState(sessionCanReadInfrastructureSettings())
      );
    }

    return {
      title: props.emptyStateTitle ?? 'No workloads',
      description:
        props.emptyStateDescription ?? 'Workloads appear here when inventory is available.',
    };
  });
  // Answer the active search first. The independent source warning must not
  // push a filtered no-match explanation out of sight below an empty host table.
  const compactFilteredEmpty = () =>
    hasInventory() &&
    tableOnlyFiltersActive() &&
    state.filteredGuests().length === 0 &&
    platformInventoryIssues().length > 0;

  return (
    <div ref={state.setClearSurfaceRootRef} class="space-y-3" data-testid="workloads-page">
      <p class="sr-only" role="status">
        {tableReady() && tableOnlyFiltersActive()
          ? `${state.filteredGuests().length} of ${state.allGuests().length} shown`
          : ''}
      </p>
      <Show when={state.isScrollToTopVisible?.() ?? false}>
        <Portal>
          <ActionIconButton
            label="Back to top"
            tone="outline"
            size="lg"
            class="fixed right-3 bottom-[calc(var(--pulse-mobile-nav-height)+0.75rem)] z-70 h-11! w-11! rounded-full shadow-lg backdrop-blur-xs xl:right-6 xl:bottom-6"
            data-testid="workloads-scroll-to-top"
            onClick={() => state.scrollToTop?.()}
          >
            <ArrowUpIcon class="h-5 w-5" aria-hidden="true" />
          </ActionIconButton>
        </Portal>
      </Show>
      <div class="space-y-3" data-testid="workloads-interaction-surface">
        <Show when={tableReady() && compactFilteredEmpty()}>
          <TableCard>
            <TableCardHeader title={props.tableTitle} />
            <div class="flex flex-wrap items-center justify-between gap-3 px-3 py-2">
              <div class="min-w-0 space-y-0.5">
                <h3 class="text-sm font-semibold text-base-content">
                  {tableOnlyEmptyState().title}
                </h3>
                <p class="wrap-anywhere text-sm leading-5 text-muted">
                  {tableOnlyEmptyState().description}
                </p>
              </div>
              <Button
                ref={returnFocusToSearchField}
                variant="secondary"
                size="sm"
                onClick={handleResetFilters}
              >
                Reset filters
              </Button>
            </div>
          </TableCard>
        </Show>
        <Show when={tableReady() && hasInventory() && platformInventoryIssues().length > 0}>
          <DisclosureNotice
            tone="warning"
            role="region"
            aria-label="Guest inventory status"
            headline="Guest inventory may be incomplete or out of date"
          >
            <ul
              class="mt-1 list-disc space-y-0.5 ps-4"
              classList={{
                'max-h-24 overflow-y-auto focus-visible:outline-2 focus-visible:outline-offset-2 focus-visible:outline-current':
                  hasManyInventoryIssues(),
              }}
              tabIndex={hasManyInventoryIssues() ? 0 : undefined}
            >
              <For each={platformInventoryIssues()}>
                {(issue) => (
                  <li class="wrap-anywhere">
                    <span class="font-medium">{issue.name}</span>
                    {' · '}
                    {issue.stateLabel} ({issue.coverageLabel})
                  </li>
                )}
              </For>
            </ul>
          </DisclosureNotice>
        </Show>
        <Show when={tableReady() && state.filteredGuests().length > 0}>
          <WorkloadsTable
            activeAlerts={state.activeAlerts}
            alertsEnabled={state.alertsEnabled}
            bottomSpacerHeight={state.bottomSpacerHeight}
            getGroupLabel={state.getGroupLabel}
            groupedGuests={state.groupedGuests}
            groupedWindowing={state.groupedWindowing}
            groupLabelBadges={state.groupLabelBadges}
            guestMetadata={state.guestMetadata}
            guestParentNodeMap={state.guestParentNodeMap}
            groupingMode={state.groupingMode}
            handleCustomUrlUpdate={state.handleCustomUrlUpdate}
            handleIgnoredMetricsUpdate={state.handleIgnoredMetricsUpdate}
            handleSort={state.handleSort}
            handleTagClick={state.handleTagClick}
            activeSummaryWorkloadId={state.activeSummaryWorkloadId}
            isMobile={state.isMobile}
            nestedWorkloadContextByGuestId={state.nestedWorkloadContextByGuestId}
            nodeByInstance={state.nodeByInstance}
            search={state.search}
            selectedGuestDrawerState={state.selectedGuestDrawerState}
            selectedGuestId={state.selectedGuestId}
            setHoveredWorkloadId={state.setHoveredWorkloadId}
            setSelectedGuestId={state.setSelectedGuestId}
            setTableRootRef={state.setTableRootRef}
            setTableBodyRef={state.setTableBodyRef}
            setTableWrapperRef={state.setTableWrapperRef}
            sortDirection={state.sortDirection}
            sortKey={state.sortKey}
            topSpacerHeight={state.topSpacerHeight}
            totalColumns={state.totalColumns}
            visibleColumns={state.visibleColumns}
            visibleGroupKeys={state.visibleGroupKeys}
            windowedGroupedGuests={state.windowedGroupedGuests}
            workloadIOColorByRate={state.workloadIOColorByRate}
            workloadIOEmphasis={state.workloadIOEmphasis}
            workloadMetricDisplayMode={state.workloadMetricDisplayMode}
            workloadMetricHoverMode={state.workloadMetricHoverMode}
            workloadMemoryDisplayBasis={state.workloadMemoryDisplayBasis}
            workloadMetricHistory={state.workloadMetricHistory}
            workloadTableLayoutMode={state.workloadTableLayoutMode}
            workloadTableVisibleColumnIds={state.workloadTableVisibleColumnIds}
            workloadTableVisibleColumns={state.workloadTableVisibleColumns}
            workloadColumnWidths={state.workloadColumnWidths}
            workloadManualColumnSizing={state.workloadManualColumnSizing}
            workloadManualColumnSizingSupported={state.workloadManualColumnSizingSupported}
            workloadTableManualWidth={state.workloadTableManualWidth}
            beginWorkloadColumnResize={state.beginWorkloadColumnResize}
            previewWorkloadColumnWidth={state.previewWorkloadColumnWidth}
            commitWorkloadColumnResize={state.commitWorkloadColumnResize}
            cancelWorkloadColumnResize={state.cancelWorkloadColumnResize}
            clearWorkloadColumnWidth={state.clearWorkloadColumnWidth}
            title={props.tableTitle}
            actions={
              <WorkloadWebLinksAction
                source={{
                  kind: 'workloads',
                  guests: state.filteredGuests,
                  guestMetadata: state.guestMetadata,
                }}
              />
            }
          />
        </Show>
        <Show when={tableReady() && state.filteredGuests().length === 0 && !compactFilteredEmpty()}>
          <TableCard>
            <TableCardHeader title={props.tableTitle} />
            <div class="p-6">
              <EmptyState
                title={tableOnlyEmptyState().title}
                description={tableOnlyEmptyState().description}
                tone={emptyInventoryIssues().length > 0 ? 'warning' : 'default'}
                align={emptyInventoryIssues().length > 0 ? 'left' : 'center'}
                actions={
                  <>
                    <Show when={emptyInventoryIssues().length > 0}>
                      <WorkloadInventoryIssueList issues={emptyInventoryIssues()} />
                    </Show>
                    <Show when={tableOnlyFiltersActive()}>
                      <Button
                        ref={returnFocusToSearchField}
                        variant="secondary"
                        size="sm"
                        onClick={handleResetFilters}
                      >
                        Reset filters
                      </Button>
                    </Show>
                    <Show when={tableOnlyEmptyState().actionLabel}>
                      <ButtonLink
                        href={buildInfrastructureWorkspacePath()}
                        variant="secondary"
                        size="sm"
                      >
                        {tableOnlyEmptyState().actionLabel}
                      </ButtonLink>
                    </Show>
                  </>
                }
              />
            </div>
          </TableCard>
        </Show>
      </div>
    </div>
  );
}
