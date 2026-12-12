import { For, createMemo, useContext, type JSX } from 'solid-js';

import { ComponentErrorBoundary } from '@/components/ErrorBoundary';
import { Table } from '@/components/shared/Table';
import { TableCard } from '@/components/shared/TableCard';
import { TableCardHeader } from '@/components/shared/TableCardHeader';

import { WorkloadHostMemoryContext, memoryComparisonWidths } from './WorkloadHostMemory';
import { getGuestColumnWidthStyle } from './guestRowModel';
import type { WorkloadsState } from './useWorkloadsState';
import { WorkloadPanel } from './WorkloadPanel';
import { WorkloadTableHeader } from './WorkloadTableHeader';

export const WORKLOAD_TABLE_MOBILE_MIN_WIDTH_CLASS = 'min-w-0';

type WorkloadsTableProps = Pick<
  WorkloadsState,
  | 'activeAlerts'
  | 'alertsEnabled'
  | 'bottomSpacerHeight'
  | 'getGroupLabel'
  | 'groupedGuests'
  | 'groupedWindowing'
  | 'groupLabelBadges'
  | 'guestMetadata'
  | 'guestParentNodeMap'
  | 'groupingMode'
  | 'handleCustomUrlUpdate'
  | 'handleSort'
  | 'handleTagClick'
  | 'activeSummaryWorkloadId'
  | 'isMobile'
  | 'nestedWorkloadContextByGuestId'
  | 'nodeByInstance'
  | 'search'
  | 'selectedGuestDrawerState'
  | 'selectedGuestId'
  | 'setHoveredWorkloadId'
  | 'setSelectedGuestId'
  | 'setTableRootRef'
  | 'setTableBodyRef'
  | 'setTableWrapperRef'
  | 'sortDirection'
  | 'sortKey'
  | 'topSpacerHeight'
  | 'totalColumns'
  | 'visibleColumns'
  | 'visibleGroupKeys'
  | 'windowedGroupedGuests'
  | 'workloadIOEmphasis'
  | 'workloadMetricDisplayMode'
  | 'workloadMetricHoverMode'
  | 'workloadMemoryDisplayBasis'
  | 'workloadMetricHistory'
  | 'workloadTableLayoutMode'
  | 'workloadTableVisibleColumnIds'
  | 'workloadTableVisibleColumns'
  | 'workloadColumnWidths'
  | 'workloadManualColumnSizing'
  | 'workloadManualColumnSizingSupported'
  | 'workloadTableManualWidth'
  | 'beginWorkloadColumnResize'
  | 'previewWorkloadColumnWidth'
  | 'commitWorkloadColumnResize'
  | 'cancelWorkloadColumnResize'
  | 'clearWorkloadColumnWidth'
> & {
  workloadIOColorByRate?: () => boolean;
  title?: JSX.Element;
  actions?: JSX.Element;
};

export function WorkloadsTable(props: WorkloadsTableProps) {
  const attribution = useContext(WorkloadHostMemoryContext);
  const nativeWidth = (id: string) =>
    getGuestColumnWidthStyle(
      id,
      props.isMobile(),
      props.workloadTableLayoutMode(),
      props.workloadTableVisibleColumnIds(),
      props.workloadColumnWidths(),
    )?.width;
  const comparison = createMemo(() =>
    attribution &&
    props.workloadMemoryDisplayBasis() === 'host' &&
    props.workloadMetricDisplayMode() === 'bars' &&
    !props.workloadManualColumnSizing()
      ? memoryComparisonWidths(
          attribution.width(),
          props.workloadTableVisibleColumns().map((c) => c.id),
          nativeWidth,
        )
      : undefined,
  );
  return (
    <ComponentErrorBoundary name="Guest Table">
      <TableCard
        ref={props.setTableRootRef}
        class="mb-4 rounded-md"
        data-summary-clear-surface
        data-testid="workloads-table-surface"
      >
        <TableCardHeader title={props.title} actions={props.actions} />
        <Table
          wrapperRef={props.setTableWrapperRef}
          class={`platform-table workload-table table-fixed ${props.isMobile() ? `workload-table--mobile ${WORKLOAD_TABLE_MOBILE_MIN_WIDTH_CLASS}` : 'workload-table--desktop min-w-full'}${props.workloadManualColumnSizing() ? ' workload-table--manual-widths' : ''}`}
          style={
            props.workloadTableManualWidth() === null
              ? undefined
              : { width: `${props.workloadTableManualWidth()}px` }
          }
        >
          <colgroup>
            <For each={props.workloadTableVisibleColumns()}>
              {(column) => (
                <col
                  data-workload-col={column.id}
                  style={{ width: comparison()?.get(column.id) ?? nativeWidth(column.id) }}
                />
              )}
            </For>
          </colgroup>
          <WorkloadTableHeader
            comparisonWidths={comparison}
            handleSort={props.handleSort}
            isMobile={props.isMobile}
            sortDirection={props.sortDirection}
            sortKey={props.sortKey}
            visibleColumns={props.visibleColumns}
            workloadMemoryDisplayBasis={props.workloadMemoryDisplayBasis}
            workloadTableLayoutMode={props.workloadTableLayoutMode}
            workloadTableVisibleColumnIds={props.workloadTableVisibleColumnIds}
            workloadTableVisibleColumns={props.workloadTableVisibleColumns}
            workloadColumnWidths={props.workloadColumnWidths}
            workloadManualColumnSizingSupported={props.workloadManualColumnSizingSupported}
            beginWorkloadColumnResize={props.beginWorkloadColumnResize}
            previewWorkloadColumnWidth={props.previewWorkloadColumnWidth}
            commitWorkloadColumnResize={props.commitWorkloadColumnResize}
            cancelWorkloadColumnResize={props.cancelWorkloadColumnResize}
            clearWorkloadColumnWidth={props.clearWorkloadColumnWidth}
          />
          <WorkloadPanel
            activeAlerts={props.activeAlerts}
            alertsEnabled={props.alertsEnabled}
            bottomSpacerHeight={props.bottomSpacerHeight}
            getGroupLabel={props.getGroupLabel}
            groupedGuests={props.groupedGuests}
            groupedWindowing={props.groupedWindowing}
            groupLabelBadges={props.groupLabelBadges}
            guestMetadata={props.guestMetadata}
            guestParentNodeMap={props.guestParentNodeMap}
            groupingMode={props.groupingMode}
            handleCustomUrlUpdate={props.handleCustomUrlUpdate}
            handleTagClick={props.handleTagClick}
            activeSummaryWorkloadId={props.activeSummaryWorkloadId}
            nestedWorkloadContextByGuestId={props.nestedWorkloadContextByGuestId}
            nodeByInstance={props.nodeByInstance}
            search={props.search}
            selectedGuestDrawerState={props.selectedGuestDrawerState}
            selectedGuestId={props.selectedGuestId}
            setHoveredWorkloadId={props.setHoveredWorkloadId}
            setSelectedGuestId={props.setSelectedGuestId}
            setTableBodyRef={props.setTableBodyRef}
            topSpacerHeight={props.topSpacerHeight}
            totalColumns={props.totalColumns}
            visibleGroupKeys={props.visibleGroupKeys}
            windowedGroupedGuests={props.windowedGroupedGuests}
            workloadIOColorByRate={props.workloadIOColorByRate}
            workloadIOEmphasis={props.workloadIOEmphasis}
            workloadMetricDisplayMode={props.workloadMetricDisplayMode}
            workloadMetricHoverMode={props.workloadMetricHoverMode}
            workloadMemoryDisplayBasis={props.workloadMemoryDisplayBasis}
            workloadMetricHistory={props.workloadMetricHistory}
            workloadTableLayoutMode={props.workloadTableLayoutMode}
            workloadTableVisibleColumnIds={props.workloadTableVisibleColumnIds}
            workloadColumnWidths={props.workloadColumnWidths}
          />
        </Table>
      </TableCard>
    </ComponentErrorBoundary>
  );
}
