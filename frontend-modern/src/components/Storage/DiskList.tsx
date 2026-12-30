import { Component, For, Show, createMemo } from 'solid-js';
import {
  buildSummaryDisclosureControlsId,
  createSummaryInteractiveRowPreviewHandlers,
} from '@/components/shared/summaryInteractionA11y';
import { InlineDetailTableRow } from '@/components/shared/InlineDetailTableRow';
import { SummaryRowActionButton } from '@/components/shared/SummaryRowActionButton';
import { resolvePhysicalDiskMetricResourceId } from '@/features/storageBackups/storageMetricsIdentity';
import {
  Table,
  TableBody,
  TableCell,
  TableHead,
  TableHeader,
  TableRow,
} from '@/components/shared/Table';
import { formatBytes } from '@/utils/format';
import { getTemperatureTextClass } from '@/utils/temperature';
import {
  PHYSICAL_DISK_CELL_DEVICE_CLASS,
  PHYSICAL_DISK_CELL_DISK_CLASS,
  PHYSICAL_DISK_CELL_HEALTH_CLASS,
  PHYSICAL_DISK_CELL_HOST_CLASS,
  PHYSICAL_DISK_CELL_LIFE_CLASS,
  PHYSICAL_DISK_CELL_PARENT_CLASS,
  PHYSICAL_DISK_CELL_ROLE_CLASS,
  PHYSICAL_DISK_CELL_SIZE_CLASS,
  PHYSICAL_DISK_CELL_TEMP_CLASS,
  PHYSICAL_DISK_COL_DEVICE_CLASS,
  PHYSICAL_DISK_COL_DISK_CLASS,
  PHYSICAL_DISK_COL_HEALTH_CLASS,
  PHYSICAL_DISK_COL_HOST_CLASS,
  PHYSICAL_DISK_COL_LIFE_CLASS,
  PHYSICAL_DISK_COL_PARENT_CLASS,
  PHYSICAL_DISK_COL_ROLE_CLASS,
  PHYSICAL_DISK_COL_SIZE_CLASS,
  PHYSICAL_DISK_COL_TEMP_CLASS,
  PHYSICAL_DISK_EMPTY_CARD_CLASS,
  PHYSICAL_DISK_EMPTY_FALLBACK_CLASS,
  PHYSICAL_DISK_EMPTY_FALLBACK_TEXT_CLASS,
  PHYSICAL_DISK_EMPTY_MESSAGE_CLASS,
  PHYSICAL_DISK_EMPTY_REQUIREMENTS_CLASS,
  PHYSICAL_DISK_EMPTY_REQUIREMENTS_LIST_CLASS,
  PHYSICAL_DISK_EMPTY_REQUIREMENTS_NOTE_CLASS,
  PHYSICAL_DISK_EMPTY_REQUIREMENTS_TITLE_CLASS,
  PHYSICAL_DISK_EMPTY_TITLE_CLASS,
  PHYSICAL_DISK_HEADER_DEVICE_CLASS,
  PHYSICAL_DISK_HEADER_DISK_CLASS,
  PHYSICAL_DISK_HEADER_HEALTH_CLASS,
  PHYSICAL_DISK_HEADER_HOST_CLASS,
  PHYSICAL_DISK_HEADER_LIFE_CLASS,
  PHYSICAL_DISK_HEADER_PARENT_CLASS,
  PHYSICAL_DISK_HEADER_ROLE_CLASS,
  PHYSICAL_DISK_HEADER_SIZE_CLASS,
  PHYSICAL_DISK_HEADER_TEMP_CLASS,
  PHYSICAL_DISK_HEALTH_LABEL_CLASS,
  PHYSICAL_DISK_HEALTH_WRAP_CLASS,
  PHYSICAL_DISK_LIFE_CLASS,
  PHYSICAL_DISK_MUTED_PLACEHOLDER_CLASS,
  PHYSICAL_DISK_NAME_TEXT_CLASS,
  PHYSICAL_DISK_NAME_WRAP_CLASS,
  PHYSICAL_DISK_SIZE_VALUE_CLASS,
  PHYSICAL_DISK_TEMPERATURE_CLASS,
  PHYSICAL_DISK_TEMPERATURE_LAST_KNOWN_CLASS,
  PHYSICAL_DISK_VALUE_TEXT_CLASS,
  PHYSICAL_DISK_TABLE_BODY_CLASS,
  PHYSICAL_DISK_TABLE_CLASS,
  PHYSICAL_DISK_TABLE_HEADER_ROW_CLASS,
  PHYSICAL_DISK_TABLE_ROW_CLASS,
  PHYSICAL_DISK_TABLE_ROW_HOVER_CLASS,
  PHYSICAL_DISK_TABLE_ROW_SELECTED_CLASS,
  PHYSICAL_DISK_TABLE_ROW_STYLE,
  getPhysicalDiskCellPaddingClass,
  getPhysicalDiskColumnWidthStyle,
  getPhysicalDiskEmptyStatePresentation,
  getPhysicalDiskHealthCompactLabel,
  getPhysicalDiskHealthStatus,
  getPhysicalDiskInlineStaleLabel,
  getPhysicalDiskTemperatureThresholds,
  getPhysicalDiskHealthSummary,
  getPhysicalDiskLifeLabel,
  getPhysicalDiskLifeTextClass,
  getPhysicalDiskParentLabel,
  getPhysicalDiskRoleLabel,
  getPhysicalDiskStaleAge,
  getPhysicalDiskStaleDetail,
  getPhysicalDiskTableLayoutModeForContainer,
  getPhysicalDiskTemperaturePresentation,
  isPhysicalDiskColumnVisible,
  isPhysicalDiskFreshnessVerdictLabel,
  type PhysicalDiskAlertResourceIdResolver,
  type PhysicalDiskTableColumnId,
} from '@/features/storageBackups/diskPresentation';
import { formatStorageStaleLabel } from '@/features/storageBackups/storageStaleAge';
import { getResourceStaleness } from '@/features/platformPage/resourceStaleness';
import { useObservedElementWidth } from '@/hooks/useObservedElementWidth';
import { useRelativeTimeNow } from '@/utils/relativeTimeClock';
import {
  PlatformTableResetFiltersButton,
  PlatformWindowedRows,
} from '@/features/platformPage/sharedPlatformPage';
import type { Alert } from '@/types/api';
import type { Resource } from '@/types/resource';
import type { StorageHealthFilter } from '@/features/storageBackups/models';
import { getStorageSourceOption } from '@/utils/storageSources';
import { DiskDrawer } from './DiskDrawer';
import { useDiskListModel } from './useDiskListModel';

interface DiskListProps {
  disks: Resource[];
  /** Alert override keys of the machine reporting each disk; absent means none. */
  getDiskAlertResourceIds?: PhysicalDiskAlertResourceIdResolver;
  /** A disk's own open alerts, for its drawer. */
  getDiskAlerts?: (disk: Resource) => Alert[];
  nodes: Resource[];
  selectedNode: string | null;
  sourceFilter?: string;
  sourceFilterLocked?: boolean;
  healthFilter?: StorageHealthFilter;
  roleFilter?: string;
  groupFilter?: string;
  searchTerm: string;
  selectedDiskId: string | null;
  highlightedSummarySeriesId?: string | null;
  onSelectedDiskChange: (diskId: string | null) => void;
  onHoverChange?: (diskId: string | null) => void;
  hasActiveFilters?: boolean;
  onResetFilters?: () => void;
}

// The disk table's columns: the colgroup below declares one <col> for each.
const PHYSICAL_DISK_TABLE_COLUMN_COUNT = 9;

export const DiskList: Component<DiskListProps> = (props) => {
  const tableWidth = useObservedElementWidth();
  const layoutMode = createMemo(() =>
    getPhysicalDiskTableLayoutModeForContainer(tableWidth.width() ?? 0),
  );
  // On phones the Device column is hidden. Span the existing Disk and Host
  // tracks so a hostname can use the available width alongside the device.
  const combineHost = () => layoutMode() === 'narrow' || layoutMode() === 'compact';
  const showDeviceColumn = () => isPhysicalDiskColumnVisible(layoutMode(), 'device');
  const columnClass = (
    baseClass: string,
    columnId: PhysicalDiskTableColumnId,
    visibleClass: 'table-column' | 'table-cell',
  ) => {
    const visibility = isPhysicalDiskColumnVisible(layoutMode(), columnId)
      ? visibleClass
      : 'hidden';
    // Rendered cells and headers shed the shared primitives' desktop padding
    // on the phone layouts; `<col>` elements carry no padding.
    const padding =
      visibleClass === 'table-cell' ? getPhysicalDiskCellPaddingClass(layoutMode()) : '';
    return `${baseClass} ${padding} ${visibility}`.replace(/\s+/g, ' ').trim();
  };
  const columnStyle = (columnId: PhysicalDiskTableColumnId) =>
    getPhysicalDiskColumnWidthStyle(layoutMode(), columnId);
  const model = useDiskListModel({
    disks: () => props.disks,
    getDiskAlertResourceIds: (disk) => props.getDiskAlertResourceIds?.(disk) ?? [],
    nodes: () => props.nodes,
    selectedNode: () => props.selectedNode,
    sourceFilter: () => props.sourceFilter ?? 'all',
    healthFilter: () => props.healthFilter ?? 'all',
    roleFilter: () => props.roleFilter ?? 'all',
    groupFilter: () => props.groupFilter ?? 'all',
    searchTerm: () => props.searchTerm,
    selectedDiskId: () => props.selectedDiskId,
    setSelectedDiskId: props.onSelectedDiskChange,
  });
  // The same alias can name different nodes, and separate instances can have
  // identically named nodes. Keep the distinction stable through filtering.
  const hostVariants = createMemo(() => {
    const titles = new Map<string, Set<string>>();
    const instances = new Map<string, Set<string>>();
    for (const disk of props.disks) {
      const { node, instance } = model.getDiskData(disk);
      const title = model.getDiskHostTitle(disk);
      if (!titles.has(node)) titles.set(node, new Set());
      if (!instances.has(title)) instances.set(title, new Set());
      titles.get(node)!.add(title);
      instances.get(title)!.add(instance || disk.proxmox?.instance?.trim() || '');
    }
    return { titles, instances };
  });
  const emptyState = () =>
    getPhysicalDiskEmptyStatePresentation({
      selectedNodeName: model.selectedNodeName(),
      searchTerm: props.searchTerm,
      diskCount: (props.disks || []).length,
      hasPVENodes: model.hasPVENodes(),
      healthFilter: props.healthFilter ?? 'all',
      sourceFilterLabel:
        !props.sourceFilterLocked && props.sourceFilter && props.sourceFilter !== 'all'
          ? getStorageSourceOption(props.sourceFilter).label
          : null,
      roleFilterLabel:
        props.roleFilter && props.roleFilter !== 'all'
          ? (model.roleFilterOptions().find((option) => option.value === props.roleFilter)?.label ??
            null)
          : null,
      groupFilterLabel:
        props.groupFilter && props.groupFilter !== 'all'
          ? (model.groupFilterOptions().find((option) => option.value === props.groupFilter)
              ?.label ?? null)
          : null,
    });

  const hasActiveFilter = () =>
    props.hasActiveFilters !== undefined
      ? Boolean(props.hasActiveFilters)
      : Boolean(
          props.searchTerm.trim() ||
          props.selectedNode ||
          (!props.sourceFilterLocked && props.sourceFilter && props.sourceFilter !== 'all') ||
          (props.healthFilter && props.healthFilter !== 'all') ||
          (props.roleFilter && props.roleFilter !== 'all') ||
          (props.groupFilter && props.groupFilter !== 'all'),
        );

  return (
    <div>
      <Show when={model.filteredDisks().length === 0}>
        <div class={`p-4 sm:p-6 ${PHYSICAL_DISK_EMPTY_CARD_CLASS}`}>
          <div class="">
            <p class={PHYSICAL_DISK_EMPTY_TITLE_CLASS}>{emptyState().title}</p>
            <Show when={emptyState().nodeMessage}>
              {(message) => <p class={PHYSICAL_DISK_EMPTY_MESSAGE_CLASS}>{message()}</p>}
            </Show>
            <Show when={emptyState().searchMessage}>
              {(message) => <p class={PHYSICAL_DISK_EMPTY_MESSAGE_CLASS}>{message()}</p>}
            </Show>
            <For each={emptyState().filterMessages}>
              {(message) => <p class={PHYSICAL_DISK_EMPTY_MESSAGE_CLASS}>{message}</p>}
            </For>
          </div>
          <Show when={hasActiveFilter() && props.onResetFilters}>
            {(onReset) => (
              <div class="mt-3 flex justify-center">
                <PlatformTableResetFiltersButton onReset={onReset()} />
              </div>
            )}
          </Show>
          <Show when={!hasActiveFilter() && (props.disks || []).length === 0}>
            <Show
              when={emptyState().showRequirements}
              fallback={
                <div class={PHYSICAL_DISK_EMPTY_FALLBACK_CLASS}>
                  <p class={PHYSICAL_DISK_EMPTY_FALLBACK_TEXT_CLASS}>
                    {emptyState().fallbackMessage}
                  </p>
                </div>
              }
            >
              <div class={PHYSICAL_DISK_EMPTY_REQUIREMENTS_CLASS}>
                <p class={PHYSICAL_DISK_EMPTY_REQUIREMENTS_TITLE_CLASS}>
                  {emptyState().requirementsTitle}
                </p>
                <ol class={PHYSICAL_DISK_EMPTY_REQUIREMENTS_LIST_CLASS}>
                  <For each={emptyState().requirementsItems}>{(item) => <li>{item}</li>}</For>
                </ol>
                <p class={PHYSICAL_DISK_EMPTY_REQUIREMENTS_NOTE_CLASS}>
                  {emptyState().requirementsNote}
                </p>
              </div>
            </Show>
          </Show>
        </div>
      </Show>

      <Show when={model.filteredDisks().length > 0}>
        <Table
          class={PHYSICAL_DISK_TABLE_CLASS}
          wrapperRef={tableWidth.setElement}
          data-storage-table="physical-disks"
          data-storage-layout={layoutMode()}
        >
          <colgroup>
            <col
              class={columnClass(PHYSICAL_DISK_COL_DISK_CLASS, 'disk', 'table-column')}
              style={columnStyle('disk')}
              data-storage-column="disk"
            />
            <col
              class={columnClass(PHYSICAL_DISK_COL_DEVICE_CLASS, 'device', 'table-column')}
              style={columnStyle('device')}
              data-storage-column="device"
            />
            <col
              class={columnClass(PHYSICAL_DISK_COL_HOST_CLASS, 'host', 'table-column')}
              style={columnStyle('host')}
              data-storage-column="host"
            />
            <col
              class={columnClass(PHYSICAL_DISK_COL_ROLE_CLASS, 'role', 'table-column')}
              style={columnStyle('role')}
              data-storage-column="role"
            />
            <col
              class={columnClass(PHYSICAL_DISK_COL_PARENT_CLASS, 'parent', 'table-column')}
              style={columnStyle('parent')}
              data-storage-column="parent"
            />
            <col
              class={columnClass(PHYSICAL_DISK_COL_HEALTH_CLASS, 'health', 'table-column')}
              style={columnStyle('health')}
              data-storage-column="health"
            />
            <col
              class={columnClass(PHYSICAL_DISK_COL_LIFE_CLASS, 'life', 'table-column')}
              style={columnStyle('life')}
              data-storage-column="life"
            />
            <col
              class={columnClass(PHYSICAL_DISK_COL_TEMP_CLASS, 'temp', 'table-column')}
              style={columnStyle('temp')}
              data-storage-column="temp"
            />
            <col
              class={columnClass(PHYSICAL_DISK_COL_SIZE_CLASS, 'size', 'table-column')}
              style={columnStyle('size')}
              data-storage-column="size"
            />
          </colgroup>
          <TableHeader>
            <TableRow class={PHYSICAL_DISK_TABLE_HEADER_ROW_CLASS}>
              <TableHead
                class={columnClass(PHYSICAL_DISK_HEADER_DISK_CLASS, 'disk', 'table-cell')}
                data-storage-column="disk"
                colSpan={combineHost() ? 2 : 1}
              >
                {combineHost() ? 'Disk / Host' : 'Disk'}
              </TableHead>
              <TableHead
                class={columnClass(PHYSICAL_DISK_HEADER_DEVICE_CLASS, 'device', 'table-cell')}
                data-storage-column="device"
              >
                Device
              </TableHead>
              <Show when={!combineHost()}>
                <TableHead
                  class={columnClass(PHYSICAL_DISK_HEADER_HOST_CLASS, 'host', 'table-cell')}
                  data-storage-column="host"
                >
                  Host
                </TableHead>
              </Show>
              <TableHead
                class={columnClass(PHYSICAL_DISK_HEADER_ROLE_CLASS, 'role', 'table-cell')}
                data-storage-column="role"
              >
                Role
              </TableHead>
              <TableHead
                class={columnClass(PHYSICAL_DISK_HEADER_PARENT_CLASS, 'parent', 'table-cell')}
                data-storage-column="parent"
                title="Pool, array, or filesystem usage"
              >
                Usage
              </TableHead>
              <TableHead
                class={columnClass(PHYSICAL_DISK_HEADER_HEALTH_CLASS, 'health', 'table-cell')}
                data-storage-column="health"
              >
                Health
              </TableHead>
              <TableHead
                class={columnClass(PHYSICAL_DISK_HEADER_LIFE_CLASS, 'life', 'table-cell')}
                data-storage-column="life"
                aria-label="SSD life remaining"
                title="SSD life remaining"
              >
                Life
              </TableHead>
              <TableHead
                class={columnClass(PHYSICAL_DISK_HEADER_TEMP_CLASS, 'temp', 'table-cell')}
                data-storage-column="temp"
              >
                Temp
              </TableHead>
              <TableHead
                class={columnClass(PHYSICAL_DISK_HEADER_SIZE_CLASS, 'size', 'table-cell')}
                data-storage-column="size"
              >
                Size
              </TableHead>
            </TableRow>
          </TableHeader>
          <TableBody class={PHYSICAL_DISK_TABLE_BODY_CLASS}>
            <PlatformWindowedRows items={model.filteredDisks} estimatedRowHeight={32}>
              {(disk) => {
                // Windowed rows retain their owner by resource ID across live
                // snapshots. Derive the presentation reactively, not just when
                // the row first mounts, so health and identity cannot go stale.
                const data = createMemo(() => model.getDiskData(disk));
                const isStale = createMemo(() => data().freshness === 'stale');
                const staleClock = createMemo(() => (isStale() ? useRelativeTimeNow() : null));
                const staleAge = createMemo(() =>
                  isStale() ? getPhysicalDiskStaleAge(data(), staleClock()?.()) : null,
                );
                const staleDetail = createMemo(() =>
                  isStale() ? getPhysicalDiskStaleDetail(data(), staleClock()?.()) : '',
                );
                const status = createMemo(() =>
                  getPhysicalDiskHealthStatus(data(), staleClock()?.()),
                );
                const showInlineStaleCue = () =>
                  isStale() && !isPhysicalDiskFreshnessVerdictLabel(status().label);
                const host = createMemo(() => {
                  const { node, instance } = data();
                  const title = model.getDiskHostTitle(disk);
                  const scope = instance || disk.proxmox?.instance?.trim();
                  const variants = hostVariants();
                  if (title && scope && (variants.instances.get(title)?.size ?? 0) > 1) {
                    const qualified = `${title} (${scope})`;
                    return { label: qualified, title: qualified };
                  }
                  const shared = (variants.titles.get(node)?.size ?? 0) > 1;
                  return { label: shared ? title : node, title };
                });
                const deviceLabel = createMemo(() => {
                  const { devPath, model, serial, wwn } = data();
                  if (devPath) return devPath === model ? '' : devPath;
                  if (serial) return `Serial ${serial}`;
                  if (wwn) return `WWN ${wwn}`;
                  return disk.name !== model ? disk.name : '';
                });
                const subjectLabel = () =>
                  [data().model || 'disk', deviceLabel(), host().title].filter(Boolean).join(' · ');
                const healthSummary = createMemo(() => getPhysicalDiskHealthSummary(status()));
                const warningReason = createMemo(() => {
                  const { label } = status();
                  // The generated staleness label can repeat a frozen age beside the
                  // live age in Health. Keep only a separate reported cause.
                  if (isPhysicalDiskFreshnessVerdictLabel(label)) {
                    const error = data().freshnessError;
                    return error === getResourceStaleness(disk)?.label ? '' : error;
                  }
                  if (label === 'Unknown' || label === 'Standby') return '';
                  return healthSummary();
                });
                const temperature = createMemo(() => {
                  const current = data();
                  return getPhysicalDiskTemperaturePresentation(
                    isStale() ? { ...current, freshnessReason: staleDetail() } : current,
                  );
                });
                const healthCompactLabel = createMemo(() =>
                  getPhysicalDiskHealthCompactLabel(status().label),
                );
                const healthLabelClass = () =>
                  `${PHYSICAL_DISK_HEALTH_LABEL_CLASS} ${status().tone}`;
                const isSelected = () => model.selectedDisk()?.id === disk.id;
                const summarySeriesId = createMemo(() => resolvePhysicalDiskMetricResourceId(disk));
                const isSummaryHighlighted = () =>
                  props.highlightedSummarySeriesId === summarySeriesId();
                const detailControlsId = createMemo(() =>
                  buildSummaryDisclosureControlsId(summarySeriesId()),
                );
                const interactiveRowHandlers = createSummaryInteractiveRowPreviewHandlers({
                  onPreview: () => props.onHoverChange?.(disk.id),
                  onPreviewClear: () => props.onHoverChange?.(null),
                });

                return (
                  <>
                    <TableRow
                      data-row-id={disk.id}
                      data-summary-series-id={summarySeriesId()}
                      data-summary-row-active={
                        isSummaryHighlighted() && !isSelected() ? 'true' : 'false'
                      }
                      class={`${PHYSICAL_DISK_TABLE_ROW_CLASS} ${
                        isSelected()
                          ? PHYSICAL_DISK_TABLE_ROW_SELECTED_CLASS
                          : PHYSICAL_DISK_TABLE_ROW_HOVER_CLASS
                      }`.trim()}
                      style={PHYSICAL_DISK_TABLE_ROW_STYLE}
                      onClick={() => model.toggleSelectedDisk(disk)}
                      {...interactiveRowHandlers}
                    >
                      <TableCell
                        class={columnClass(
                          `${PHYSICAL_DISK_CELL_DISK_CLASS} py-0!`,
                          'disk',
                          'table-cell',
                        )}
                        data-storage-column="disk"
                        colSpan={combineHost() ? 2 : 1}
                      >
                        <div class={PHYSICAL_DISK_NAME_WRAP_CLASS}>
                          <SummaryRowActionButton
                            kind="disclosure"
                            subjectLabel={subjectLabel()}
                            expanded={isSelected()}
                            controlsId={detailControlsId()}
                            hideWhenRowTappableOnMobile
                            onAction={() => model.toggleSelectedDisk(disk)}
                            onPreviewClear={() => props.onHoverChange?.(null)}
                          />
                          <div class="min-w-0 py-0.5 leading-[1.15]">
                            <span
                              class={
                                deviceLabel()
                                  ? PHYSICAL_DISK_NAME_TEXT_CLASS
                                  : 'block wrap-anywhere font-semibold whitespace-normal text-base-content'
                              }
                              title={subjectLabel()}
                            >
                              {data().model || 'Unknown Disk'}
                            </span>
                            <div class="flex flex-wrap items-baseline gap-x-1.5 wrap-anywhere text-[11px] leading-[1.15] whitespace-normal text-muted">
                              <Show
                                when={(!showDeviceColumn() || !data().devPath) && deviceLabel()}
                              >
                                <span class="font-mono">{deviceLabel()}</span>
                              </Show>
                              <Show when={combineHost() && host().label}>
                                <span title={host().title}>{host().label}</span>
                              </Show>
                            </div>
                            <Show when={showInlineStaleCue()}>
                              <span
                                class="block truncate text-[10px] font-medium text-amber-800 dark:text-amber-300"
                                title={staleDetail()}
                                data-disk-stale-cue
                              >
                                {formatStorageStaleLabel(
                                  getPhysicalDiskInlineStaleLabel(data()),
                                  staleAge(),
                                )}
                              </span>
                            </Show>
                            <Show when={warningReason()}>
                              <span
                                class={`mt-0.5 block wrap-anywhere text-[11px] leading-tight whitespace-normal ${status().tone}`}
                                data-disk-health-reason
                              >
                                {warningReason()}
                              </span>
                            </Show>
                          </div>
                        </div>
                      </TableCell>

                      <TableCell
                        class={columnClass(PHYSICAL_DISK_CELL_DEVICE_CLASS, 'device', 'table-cell')}
                        data-storage-column="device"
                      >
                        <Show
                          when={showDeviceColumn() && data().devPath}
                          fallback={<span class={PHYSICAL_DISK_MUTED_PLACEHOLDER_CLASS}>—</span>}
                        >
                          <span
                            class="block wrap-anywhere font-mono text-[11px] leading-tight whitespace-normal text-base-content"
                            title={data().devPath}
                          >
                            {data().devPath}
                          </span>
                        </Show>
                      </TableCell>

                      <Show when={!combineHost()}>
                        <TableCell
                          class={columnClass(PHYSICAL_DISK_CELL_HOST_CLASS, 'host', 'table-cell')}
                          data-storage-column="host"
                        >
                          <Show
                            when={host().label}
                            fallback={<span class={PHYSICAL_DISK_MUTED_PLACEHOLDER_CLASS}>—</span>}
                          >
                            <span
                              class="block wrap-anywhere text-[11px] leading-tight whitespace-normal text-base-content"
                              title={host().title}
                            >
                              {host().label}
                            </span>
                          </Show>
                        </TableCell>
                      </Show>

                      <TableCell
                        class={columnClass(PHYSICAL_DISK_CELL_ROLE_CLASS, 'role', 'table-cell')}
                        data-storage-column="role"
                      >
                        <Show
                          when={getPhysicalDiskRoleLabel(data())}
                          fallback={<span class={PHYSICAL_DISK_MUTED_PLACEHOLDER_CLASS}>—</span>}
                        >
                          <span
                            class={PHYSICAL_DISK_VALUE_TEXT_CLASS}
                            title={getPhysicalDiskRoleLabel(data())}
                          >
                            {getPhysicalDiskRoleLabel(data())}
                          </span>
                        </Show>
                      </TableCell>

                      <TableCell
                        class={columnClass(PHYSICAL_DISK_CELL_PARENT_CLASS, 'parent', 'table-cell')}
                        data-storage-column="parent"
                      >
                        <Show
                          when={getPhysicalDiskParentLabel(data())}
                          fallback={<span class={PHYSICAL_DISK_MUTED_PLACEHOLDER_CLASS}>—</span>}
                        >
                          <span
                            class={PHYSICAL_DISK_VALUE_TEXT_CLASS}
                            title={getPhysicalDiskParentLabel(data())}
                          >
                            {getPhysicalDiskParentLabel(data())}
                          </span>
                        </Show>
                      </TableCell>

                      <TableCell
                        class={columnClass(PHYSICAL_DISK_CELL_HEALTH_CLASS, 'health', 'table-cell')}
                        data-storage-column="health"
                      >
                        <div class={PHYSICAL_DISK_HEALTH_WRAP_CLASS}>
                          {/* Keep the verdict whole. The reason wraps with the disk identity
                              so it does not compete for space in the Health column. */}
                          <Show
                            when={
                              isStale() &&
                              isPhysicalDiskFreshnessVerdictLabel(status().label) &&
                              Boolean(staleAge())
                            }
                            fallback={
                              <Show
                                when={healthCompactLabel() !== status().label}
                                fallback={
                                  <span
                                    class={healthLabelClass()}
                                    title={healthSummary() || undefined}
                                  >
                                    {status().label}
                                  </span>
                                }
                              >
                                <span
                                  class={`${healthLabelClass()} platform-table-label-compact`}
                                  title={healthSummary() || undefined}
                                >
                                  {healthCompactLabel()}
                                </span>
                                <span
                                  class={`${healthLabelClass()} platform-table-label-full`}
                                  title={healthSummary() || undefined}
                                >
                                  {status().label}
                                </span>
                              </Show>
                            }
                          >
                            <span
                              class={`${healthLabelClass()} platform-table-label-compact leading-tight`}
                              title={healthSummary() || undefined}
                            >
                              <span class="block">{status().label}</span>
                              <span class="block text-[10px] font-medium opacity-85">
                                {staleAge()}
                              </span>
                            </span>
                            <span
                              class={`${healthLabelClass()} platform-table-label-full`}
                              title={healthSummary() || undefined}
                            >
                              {formatStorageStaleLabel(status().label, staleAge())}
                            </span>
                          </Show>
                        </div>
                      </TableCell>

                      <TableCell
                        class={columnClass(PHYSICAL_DISK_CELL_LIFE_CLASS, 'life', 'table-cell')}
                        data-storage-column="life"
                      >
                        <Show
                          when={getPhysicalDiskLifeLabel(data())}
                          fallback={<span class={PHYSICAL_DISK_MUTED_PLACEHOLDER_CLASS}>—</span>}
                        >
                          <span
                            class={`${PHYSICAL_DISK_LIFE_CLASS} ${getPhysicalDiskLifeTextClass(data())}`}
                            title={isStale() ? staleDetail() : undefined}
                            data-life-reading={isStale() ? 'last-known' : 'current'}
                          >
                            {getPhysicalDiskLifeLabel(data())}
                            <Show when={isStale()}>
                              <span class="sr-only">, last known</span>
                            </Show>
                          </span>
                        </Show>
                      </TableCell>

                      <TableCell
                        class={columnClass(PHYSICAL_DISK_CELL_TEMP_CLASS, 'temp', 'table-cell')}
                        data-storage-column="temp"
                      >
                        <Show
                          when={temperature()}
                          fallback={<span class={PHYSICAL_DISK_MUTED_PLACEHOLDER_CLASS}>—</span>}
                        >
                          {(reading) => (
                            <span
                              class={`${PHYSICAL_DISK_TEMPERATURE_CLASS} ${
                                reading().current
                                  ? getTemperatureTextClass(
                                      data().temperature,
                                      getPhysicalDiskTemperatureThresholds(data()),
                                      'diskTemperature',
                                    )
                                  : PHYSICAL_DISK_TEMPERATURE_LAST_KNOWN_CLASS
                              }`}
                              title={reading().title}
                              data-temperature-reading={
                                reading().current ? 'current' : 'last-known'
                              }
                            >
                              {reading().label}
                              <Show when={!reading().current}>
                                <span class="sr-only">, last known</span>
                              </Show>
                            </span>
                          )}
                        </Show>
                      </TableCell>

                      <TableCell
                        class={columnClass(PHYSICAL_DISK_CELL_SIZE_CLASS, 'size', 'table-cell')}
                        data-storage-column="size"
                      >
                        <Show
                          when={data().size > 0}
                          fallback={
                            <span
                              class={PHYSICAL_DISK_MUTED_PLACEHOLDER_CLASS}
                              title="Disk size not reported by SMART/agent"
                            >
                              —
                            </span>
                          }
                        >
                          <span class={PHYSICAL_DISK_SIZE_VALUE_CLASS}>
                            {formatBytes(data().size)}
                          </span>
                        </Show>
                      </TableCell>
                    </TableRow>
                    <Show when={isSelected()}>
                      <InlineDetailTableRow
                        cellId={detailControlsId()}
                        colspan={PHYSICAL_DISK_TABLE_COLUMN_COUNT}
                        data-inline-detail-for={summarySeriesId()}
                      >
                        <DiskDrawer
                          disk={disk}
                          alertResourceIds={props.getDiskAlertResourceIds?.(disk)}
                          alerts={props.getDiskAlerts?.(disk)}
                          onClose={() => model.toggleSelectedDisk(disk)}
                        />
                      </InlineDetailTableRow>
                    </Show>
                  </>
                );
              }}
            </PlatformWindowedRows>
          </TableBody>
        </Table>
      </Show>
    </div>
  );
};
