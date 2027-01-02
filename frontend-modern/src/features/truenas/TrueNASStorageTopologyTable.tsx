import { Show, createMemo, createSignal, useContext, type Component, type JSX } from 'solid-js';
import type { FilterDef } from '@/components/shared/FilterBar';
import { DisclosureNotice } from '@/components/shared/DisclosureNotice';
import { ResponsiveMetricCell } from '@/components/shared/responsive';
import { TableCell, TableRow } from '@/components/shared/Table';
import { filterChipStatusDot } from '@/components/shared/FilterBar';
import { WebSocketContext } from '@/contexts/appRuntime';
import { getAlertsForUnifiedResource } from '@/utils/alerts';
import { getSimpleStatusIndicator } from '@/utils/status';
import { asTrimmedString } from '@/utils/stringUtils';
import { buildMetricKeyForUnifiedResource } from '@/utils/metricsKeys';
import {
  PlatformWindowedRows,
  PlatformSortableTableHead,
  PlatformResponsiveTableLabel,
  PlatformTableNumberValue,
  PlatformTableTemperatureValue,
  createPlatformTableFilterState,
  createPlatformTableSortState,
  formatPlatformTableBytesValue,
  getPlatformTableCellClassForKind,
  type PlatformTableFilterOption,
  type PlatformTableSortState,
  type PlatformTableSortValue,
} from '@/features/platformPage/sharedPlatformPage';
import {
  TrueNASResourceDetailRow,
  TrueNASRowLead,
  TrueNASStaleBadge,
  TrueNASTableFrame,
  createTrueNASDetailState,
} from './TrueNASTableFrame';
import {
  PlatformIssueReason,
  type PlatformIssue,
  type PlatformIssueTone,
} from '@/features/platformPage/PlatformIssueReason';
import {
  createPlatformResourceLabelResolver,
  getPlatformResourceDetailRowClass,
} from '@/features/platformPage/PlatformResourceDetailTableRow';
import {
  describeStaleSourceItems,
  type StaleSourceItem,
} from '@/features/platformPage/staleSourceSummary';
import { useRelativeTimeNow } from '@/utils/relativeTimeClock';
import {
  PHYSICAL_DISK_TEMPERATURE_LAST_KNOWN_CLASS,
  getPhysicalDiskOpenTemperatureAlertSeverity,
  getPhysicalDiskTemperaturePresentation,
} from '@/features/storageBackups/diskTemperaturePresentation';
import { unifiedPlatformOverrideIdCandidates } from '@/features/alerts/alertOverridesModel';
import { useAlertsActivation } from '@/stores/alertsActivation';
import type { Resource } from '@/types/resource';
import type { MetricDisplayThresholds } from '@/utils/metricThresholds';
import {
  buildTrueNASStorageTopologyRows,
  collectTrueNASResourceWarningEntries,
  countTrueNASStorageTopologyMatches,
  filterTrueNASStorageTopologyRows,
  filterTrueNASStorageTopologyRowsByKind,
  getTrueNASStaleNotice,
  getTrueNASStorageDotStatus,
  getTrueNASStorageIssue,
  partitionTrueNASWarningSystems,
  type TrueNASDiskTemperatureThresholdResolver,
  type TrueNASStaleNotice,
  type TrueNASStorageIssue,
  type TrueNASStorageStatusFilter,
  type TrueNASStorageKindFilter,
  type TrueNASStorageTopologyKind,
  type TrueNASStorageTopologyRow,
} from './truenasPageModel';

const TRUENAS_STORAGE_STATUS_OPTIONS: PlatformTableFilterOption<TrueNASStorageStatusFilter>[] = [
  { value: 'all', label: 'All' },
  {
    value: 'healthy',
    label: 'Healthy',
    tone: 'success',
    leading: filterChipStatusDot('bg-emerald-500'),
  },
  {
    value: 'attention',
    label: 'Attention',
    tone: 'warning',
    leading: filterChipStatusDot('bg-amber-500'),
  },
  {
    value: 'offline',
    label: 'Offline',
    tone: 'danger',
    leading: filterChipStatusDot('bg-red-500'),
  },
];

const TRUENAS_STORAGE_KIND_OPTIONS: ReadonlyArray<{
  value: TrueNASStorageKindFilter;
  label: string;
  compactLabel?: string;
}> = [
  { value: 'all', label: 'All' },
  { value: 'volumes', label: 'Volumes' },
  { value: 'disks', label: 'Physical disks', compactLabel: 'Disks' },
];

const resourceName = (resource: Resource): string =>
  asTrimmedString(resource.displayName) || asTrimmedString(resource.name) || resource.id;

const kindLabel = (kind: TrueNASStorageTopologyKind): string => {
  if (kind === 'pool') return 'Pool';
  if (kind === 'dataset') return 'Dataset';
  return 'Disk';
};

const subtitle = (row: TrueNASStorageTopologyRow): string => {
  if (row.kind === 'pool') return row.resource.parentName || 'TrueNAS pool';
  if (row.kind === 'dataset') return row.resource.parentName || 'Dataset';
  return row.resource.physicalDisk?.serial || row.resource.physicalDisk?.devPath || 'Physical disk';
};

const capacityPercent = (resource: Resource): number | undefined => {
  if (typeof resource.disk?.current === 'number' && Number.isFinite(resource.disk.current)) {
    return resource.disk.current;
  }
  if (
    typeof resource.disk?.used === 'number' &&
    typeof resource.disk?.total === 'number' &&
    resource.disk.total > 0
  ) {
    return (resource.disk.used / resource.disk.total) * 100;
  }
  return undefined;
};

const diskSizeLabel = (row: TrueNASStorageTopologyRow): string => {
  const size = row.resource.physicalDisk?.sizeBytes;
  return formatPlatformTableBytesValue(size, '—');
};

const capacitySublabel = (row: TrueNASStorageTopologyRow): string | undefined => {
  if (typeof row.resource.disk?.used === 'number' && typeof row.resource.disk?.total === 'number') {
    return `${formatPlatformTableBytesValue(row.resource.disk.used, '—')} / ${formatPlatformTableBytesValue(row.resource.disk.total, '—')}`;
  }
  return undefined;
};

const CapacityCell: Component<{
  row: TrueNASStorageTopologyRow;
  staleNotice?: TrueNASStaleNotice | null;
  thresholds?: MetricDisplayThresholds | null;
}> = (props) => {
  if (props.row.kind === 'disk') {
    const label = () => diskSizeLabel(props.row);
    const isStale = () => Boolean(props.staleNotice) && label() !== '—';
    return (
      <span
        class={`text-base-content tabular-nums ${isStale() ? 'last-known-reading' : ''}`}
        title={isStale() ? `${label()} · ${props.staleNotice!.detail}` : label()}
        data-usage-reading={isStale() ? 'last-known' : undefined}
      >
        {label()}
        <Show when={isStale()}>
          <span class="sr-only">, last known</span>
        </Show>
      </span>
    );
  }
  const percent = () => capacityPercent(props.row.resource);
  const sublabel = () => capacitySublabel(props.row);
  const metricsKey = () => buildMetricKeyForUnifiedResource(props.row.resource);
  const isStale = () => Boolean(props.staleNotice) && percent() !== undefined;
  return (
    <div
      class={isStale() ? 'last-known-reading' : undefined}
      title={isStale() ? props.staleNotice!.detail : undefined}
      data-usage-reading={isStale() ? 'last-known' : undefined}
    >
      <ResponsiveMetricCell
        class="w-full"
        value={percent() ?? 0}
        type="disk"
        sublabel={sublabel()}
        resourceId={metricsKey()}
        isRunning={percent() !== undefined}
        thresholds={props.thresholds}
        showMobile={false}
      />
      <Show when={isStale()}>
        <span class="sr-only">, last known</span>
      </Show>
    </div>
  );
};

const diskEndurance = (
  row: TrueNASStorageTopologyRow,
): { value: number; label: string; class: string } | undefined => {
  const disk = row.resource.physicalDisk;
  const diskType = asTrimmedString(disk?.diskType)?.toLowerCase() ?? '';
  const wearout = disk?.wearout;
  if (
    typeof wearout === 'number' &&
    Number.isFinite(wearout) &&
    (wearout > 0 ||
      (wearout === 0 && (disk?.wearoutSpent || diskType === 'ssd' || diskType === 'nvme')))
  ) {
    const value = Math.max(0, Math.min(100, wearout));
    return {
      value,
      label: `${value.toFixed(0)}% left`,
      class:
        value < 20
          ? 'text-red-700 dark:text-red-300'
          : value < 50
            ? 'text-amber-700 dark:text-amber-300'
            : 'text-emerald-700 dark:text-emerald-300',
    };
  }
  const percentageUsed = disk?.smart?.percentageUsed;
  if (typeof percentageUsed !== 'number' || !Number.isFinite(percentageUsed)) return undefined;
  const used = Math.max(0, Math.min(100, percentageUsed));
  return {
    value: 100 - used,
    label: `${used.toFixed(0)}% used`,
    class:
      used >= 90
        ? 'text-red-700 dark:text-red-300'
        : used >= 80
          ? 'text-amber-700 dark:text-amber-300'
          : 'text-base-content',
  };
};

const DiskEnduranceCell: Component<{
  row: TrueNASStorageTopologyRow;
  staleNotice?: TrueNASStaleNotice | null;
}> = (props) => {
  const endurance = () => diskEndurance(props.row);
  const isStale = () => Boolean(props.staleNotice) && Boolean(endurance());
  return (
    <span
      class={`tabular-nums ${endurance()?.class ?? 'text-muted'} ${isStale() ? 'last-known-reading' : ''}`}
      title={
        endurance()
          ? isStale()
            ? `Disk endurance: ${endurance()!.label} · ${props.staleNotice!.detail}`
            : `Disk endurance: ${endurance()!.label}`
          : 'Endurance not reported'
      }
      data-endurance-reading={isStale() ? 'last-known' : undefined}
    >
      {endurance()?.label ?? '—'}
      <Show when={isStale()}>
        <span class="sr-only">, last known</span>
      </Show>
    </span>
  );
};

// A disk row may carry a last known temperature it did not collect now, such
// as a host agent's reading after the agent stopped reporting on a merged disk.
const diskTemperatureReading = (row: TrueNASStorageTopologyRow) => {
  const disk = row.kind === 'disk' ? row.resource.physicalDisk : undefined;
  return disk
    ? getPhysicalDiskTemperaturePresentation({
        temperature: disk.temperature ?? 0,
        collection: disk.collection,
      })
    : null;
};

// A retained reading reads as last known, never as the disk's temperature now.
const DiskTemperatureCell: Component<{
  row: TrueNASStorageTopologyRow;
  staleNotice?: TrueNASStaleNotice | null;
  thresholds?: MetricDisplayThresholds | null;
  alertSeverity?: 'warning' | 'critical' | null;
}> = (props) => {
  const reading = () => diskTemperatureReading(props.row);
  const value = () =>
    props.row.kind === 'disk' ? props.row.resource.physicalDisk?.temperature : undefined;
  const hasTemperature = () =>
    typeof value() === 'number' && Number.isFinite(value()!) && (value() as number) > 0;
  const isLastKnown = () =>
    reading()?.current === false || (Boolean(props.staleNotice) && hasTemperature());
  const lastKnownTitle = () =>
    reading()?.current === false ? reading()?.title : props.staleNotice?.detail;
  return (
    <Show
      when={isLastKnown()}
      fallback={
        <PlatformTableTemperatureValue
          value={value()}
          emptyText="—"
          thresholds={props.thresholds}
          metric="diskTemperature"
          alertSeverity={props.alertSeverity}
        />
      }
    >
      <span
        class={`${PHYSICAL_DISK_TEMPERATURE_LAST_KNOWN_CLASS}${props.staleNotice ? ' last-known-reading' : ''}`}
        title={lastKnownTitle()}
        data-temperature-reading="last-known"
      >
        <PlatformTableTemperatureValue value={value()} />
        <span class="sr-only">, last known</span>
      </span>
    </Show>
  );
};

const ISSUE_TONES: Record<TrueNASStorageIssue['status'], PlatformIssueTone> = {
  attention: 'warning',
  offline: 'danger',
  unknown: 'muted',
};

const toPlatformIssue = (issue: TrueNASStorageIssue | null): PlatformIssue | null =>
  issue && { tone: ISSUE_TONES[issue.status], label: issue.label, reasons: issue.reasons };

const HEALTH_SORT_RANK: Record<TrueNASStorageIssue['status'] | 'healthy', number> = {
  attention: 0,
  offline: 1,
  unknown: 2,
  healthy: 3,
};

// Columns a user can sort by. Usage / Size orders pools and datasets on their
// used percentage and disks on their raw size, so same-kind siblings compare
// on the number their cell actually shows.
const TRUENAS_STORAGE_SORT_KEYS = [
  'resource',
  'kind',
  'usage',
  'disks',
  'endurance',
  'temp',
  'health',
] as const;

type TrueNASStorageSortKey = (typeof TRUENAS_STORAGE_SORT_KEYS)[number];

const getTrueNASStorageSortValue = (
  row: TrueNASStorageTopologyRow,
  key: TrueNASStorageSortKey,
  resolveDiskTemperatureThresholds?: TrueNASDiskTemperatureThresholdResolver,
): PlatformTableSortValue => {
  switch (key) {
    case 'resource':
      return resourceName(row.resource);
    case 'kind':
      return kindLabel(row.kind);
    case 'usage': {
      if (row.kind === 'disk') {
        const size = row.resource.physicalDisk?.sizeBytes;
        return typeof size === 'number' && Number.isFinite(size) ? size : null;
      }
      return capacityPercent(row.resource) ?? null;
    }
    case 'disks':
      return row.kind === 'pool' ? row.counts.disks : null;
    case 'endurance':
      return row.kind === 'disk' ? (diskEndurance(row)?.value ?? null) : null;
    case 'temp': {
      // Hottest first ranks current readings only; a last known one sorts as
      // no reading.
      const reading = diskTemperatureReading(row);
      return reading?.current ? (row.resource.physicalDisk?.temperature ?? null) : null;
    }
    case 'health':
      return HEALTH_SORT_RANK[
        getTrueNASStorageIssue(row.resource, resolveDiskTemperatureThresholds)?.status ?? 'healthy'
      ];
    default:
      key satisfies never;
      return null;
  }
};

// The topology renders as a flattened tree (pool → datasets → disks with
// indentation), so a flat re-order would tear children away from their
// parents. Sort each sibling group instead and re-emit depth-first: pools
// re-order against pools, and every parent keeps its subtree directly below
// it. Rows whose parent was filtered out re-root, matching how the filter
// already presents them.
const sortTrueNASStorageTopologyRows = (
  rows: readonly TrueNASStorageTopologyRow[],
  sort: PlatformTableSortState<TrueNASStorageSortKey>,
  resolveDiskTemperatureThresholds?: TrueNASDiskTemperatureThresholdResolver,
): readonly TrueNASStorageTopologyRow[] => {
  if (!sort.sortKey()) return rows;
  const present = new Set(rows.map((row) => row.id));
  const roots: TrueNASStorageTopologyRow[] = [];
  const childrenByParent = new Map<string, TrueNASStorageTopologyRow[]>();
  for (const row of rows) {
    const parentRowId = row.parentRowId && present.has(row.parentRowId) ? row.parentRowId : '';
    if (!parentRowId) {
      roots.push(row);
      continue;
    }
    const siblings = childrenByParent.get(parentRowId) ?? [];
    siblings.push(row);
    childrenByParent.set(parentRowId, siblings);
  }
  const ordered: TrueNASStorageTopologyRow[] = [];
  const emit = (siblings: TrueNASStorageTopologyRow[]) => {
    for (const row of sort.sortRows(siblings, (sibling, key) =>
      getTrueNASStorageSortValue(sibling, key, resolveDiskTemperatureThresholds),
    )) {
      ordered.push(row);
      const children = childrenByParent.get(row.id);
      if (children) emit(children);
    }
  };
  emit(roots);
  return ordered;
};

export const getTrueNASStorageTopologyIndentClass = (depth: number): string => {
  if (depth <= 0) return '';
  if (depth === 1) return 'pl-3 sm:pl-7';
  if (depth === 2) return 'pl-6 sm:pl-11';
  return 'pl-8 sm:pl-16';
};

const TrueNASStorageStaleDetail = (props: {
  items: readonly StaleSourceItem[];
  testId: string;
}) => {
  const now = useRelativeTimeNow();
  const detail = () =>
    describeStaleSourceItems(props.items, now(), {
      sourceLabel: 'TrueNAS',
      moreNoun: ['more system', 'more systems'],
    });
  return (
    <Show when={detail()}>
      {(text) => (
        <p class="mt-1 text-xs font-medium leading-5" aria-live="off" data-testid={props.testId}>
          {text()}
        </p>
      )}
    </Show>
  );
};

export const TrueNASStorageTopologyTable: Component<{
  resources: Resource[];
  scope: Resource[];
  emptyIcon: JSX.Element;
  emptyTitle: string;
  emptyDescription: string;
  showToolbar?: boolean;
  kindFilter?: TrueNASStorageKindFilter;
  onKindFilterChange?: (value: TrueNASStorageKindFilter) => void;
  /** The page's URL search, when it owns one; the table then reads and writes it. */
  search?: () => string;
  onSearchChange?: (value: string) => void;
}> = (props) => {
  // Disk heat follows the thresholds each disk's temperature alert fires at:
  // its own override, the TrueNAS-wide value, then its type's policy.
  const ws = useContext(WebSocketContext);
  const { detectionEnabled, getMetricThresholds, getTrueNASDiskTemperatureThresholds } =
    useAlertsActivation();
  const rows = createMemo(() =>
    buildTrueNASStorageTopologyRows(props.resources, getTrueNASDiskTemperatureThresholds),
  );
  const [internalKindFilter, setInternalKindFilter] = createSignal<TrueNASStorageKindFilter>('all');
  const kindFilter = () => props.kindFilter ?? internalKindFilter();
  const setKindFilter = (value: TrueNASStorageKindFilter) => {
    if (props.onKindFilterChange) {
      props.onKindFilterChange(value);
      return;
    }
    setInternalKindFilter(value);
  };
  const scopedRows = createMemo(() => filterTrueNASStorageTopologyRowsByKind(rows(), kindFilter()));
  const tableState = createPlatformTableFilterState({
    resources: scopedRows,
    initialStatus: 'all' as TrueNASStorageStatusFilter,
    filter: (rows, search, status) =>
      filterTrueNASStorageTopologyRows(rows, search, status, getTrueNASDiskTemperatureThresholds),
    externalSearch: props.search,
    onExternalSearchChange: props.onSearchChange,
  });
  const countForStatus = (status: TrueNASStorageStatusFilter): number =>
    countTrueNASStorageTopologyMatches(
      scopedRows(),
      tableState.search(),
      status,
      getTrueNASDiskTemperatureThresholds,
    );
  const kindFilters = createMemo<FilterDef[]>(() => [
    {
      id: 'storage-kind',
      label: 'Storage type',
      group: 'scope',
      inline: true,
      options: () =>
        TRUENAS_STORAGE_KIND_OPTIONS.map((option) => ({
          value: option.value,
          label: option.label,
          compactLabel: option.compactLabel,
          count: countTrueNASStorageTopologyMatches(
            filterTrueNASStorageTopologyRowsByKind(rows(), option.value),
            tableState.search(),
            tableState.status(),
            getTrueNASDiskTemperatureThresholds,
          ),
        })),
      value: kindFilter,
      setValue: (value) => setKindFilter(value === 'volumes' || value === 'disks' ? value : 'all'),
      defaultValue: 'all',
    },
  ]);
  const hasActiveFilters = () => tableState.hasActiveFilters() || kindFilter() !== 'all';
  const resetFilters = () => {
    tableState.resetFilters();
    setKindFilter('all');
  };
  const drawer = createTrueNASDetailState('truenas-storage-drawer');
  const resolveResourceLabel = createPlatformResourceLabelResolver(() => props.scope);
  const hasSeveralSystems = createMemo(
    () => props.scope.filter((resource) => resource.type === 'agent').length > 1,
  );
  const sort = createPlatformTableSortState({
    storageKey: 'truenasStorage',
    sortKeys: TRUENAS_STORAGE_SORT_KEYS,
    descendingFirst: ['usage', 'disks', 'temp'],
  });
  const sortedRows = createMemo(() =>
    sortTrueNASStorageTopologyRows(
      tableState.filtered(),
      sort,
      getTrueNASDiskTemperatureThresholds,
    ),
  );
  const hasImpairedDisplayedRows = createMemo(() =>
    sortedRows().some((row) => Boolean(getTrueNASStaleNotice(row.resource))),
  );
  const hasLiveStaleAge = createMemo(() =>
    sortedRows().some(
      (row) => typeof getTrueNASStaleNotice(row.resource)?.lastReadingMs === 'number',
    ),
  );
  const readStaleNow = createMemo<() => number | undefined>(() =>
    hasLiveStaleAge() ? useRelativeTimeNow() : () => undefined,
  );
  const displayedFreshness = createMemo(() => {
    if (!hasImpairedDisplayedRows()) {
      return { collectionFailed: [] as StaleSourceItem[], stale: [] as StaleSourceItem[] };
    }
    const entries = collectTrueNASResourceWarningEntries(
      sortedRows().map((row) => row.resource),
      props.scope,
    );
    return partitionTrueNASWarningSystems(entries);
  });
  const collectionFailedDisplayedSystems = () => displayedFreshness().collectionFailed;
  const staleDisplayedSystems = () => displayedFreshness().stale;

  return (
    <TrueNASTableFrame
      hasItems={rows().length > 0}
      tableState={tableState}
      common={props}
      filteredEmptyTitle="No storage items match current filters"
      filteredEmptyDescription="Adjust the search, status, or storage type filter to see more TrueNAS storage."
      searchPlaceholder="Search TrueNAS pools, datasets, or disks"
      statusOptions={TRUENAS_STORAGE_STATUS_OPTIONS}
      countForStatus={countForStatus}
      filters={kindFilters()}
      rowNoun="items"
      hasActiveFilters={hasActiveFilters()}
      onResetFilters={resetFilters}
      notice={
        <>
          <Show when={collectionFailedDisplayedSystems().length > 0}>
            <DisclosureNotice
              tone="warning"
              role="status"
              data-testid="truenas-storage-collection-notice"
              headline="Some TrueNAS storage collections failed."
            >
              Affected pool, dataset, and disk capacity, health, and temperature figures reflect the
              last successful TrueNAS poll because Pulse could not refresh TrueNAS storage data.
              Check the affected TrueNAS connections in Settings.
              <TrueNASStorageStaleDetail
                items={collectionFailedDisplayedSystems()}
                testId="truenas-storage-collection-notice-detail"
              />
            </DisclosureNotice>
          </Show>
          <Show when={staleDisplayedSystems().length > 0}>
            <DisclosureNotice
              tone="warning"
              role="status"
              data-testid="truenas-storage-stale-notice"
              headline="Some TrueNAS storage readings are stale."
            >
              Affected pool, dataset, and disk capacity, health, and temperature figures reflect the
              last successful TrueNAS poll, not current conditions.
              <TrueNASStorageStaleDetail
                items={staleDisplayedSystems()}
                testId="truenas-storage-stale-notice-detail"
              />
            </DisclosureNotice>
          </Show>
        </>
      }
      title="Storage"
      tableClass="min-w-full table-fixed text-xs md:min-w-[960px]"
      header={
        <>
          <PlatformSortableTableHead
            kind="name"
            sort={sort}
            sortKey="resource"
            class="platform-table-mobile-w-30 md:w-[32%]"
          >
            Resource
          </PlatformSortableTableHead>
          <PlatformSortableTableHead
            kind="text"
            sort={sort}
            sortKey="kind"
            class={`${
              kindFilter() === 'disks' ? 'hidden md:table-cell' : 'table-cell'
            } platform-table-mobile-w-15 md:w-[10%]`}
          >
            Kind
          </PlatformSortableTableHead>
          <PlatformSortableTableHead
            kind="metric-bar"
            sort={sort}
            sortKey="usage"
            class="platform-table-mobile-w-25 md:w-[20%]"
          >
            <PlatformResponsiveTableLabel compact="Usage" full="Usage / Size" />
          </PlatformSortableTableHead>
          <PlatformSortableTableHead
            kind="numeric-value"
            sort={sort}
            sortKey={kindFilter() === 'disks' ? 'endurance' : 'disks'}
            class={
              kindFilter() === 'disks'
                ? 'platform-table-mobile-w-25 md:w-[10%]'
                : 'platform-table-mobile-w-15 md:w-[7%]'
            }
          >
            {kindFilter() === 'disks' ? 'Endurance' : 'Disks'}
          </PlatformSortableTableHead>
          <PlatformSortableTableHead
            kind="numeric-value"
            sort={sort}
            sortKey="temp"
            class={`${
              kindFilter() === 'disks'
                ? 'table-cell platform-table-mobile-w-20'
                : 'hidden lg:table-cell'
            } md:w-[7%]`}
          >
            Temp
          </PlatformSortableTableHead>
          <PlatformSortableTableHead
            kind="text"
            sort={sort}
            sortKey="health"
            class={`platform-table-phone-hidden ${
              kindFilter() === 'disks' ? 'md:w-[21%]' : 'md:w-[24%]'
            }`}
          >
            <PlatformResponsiveTableLabel compact="H" full="Health" />
          </PlatformSortableTableHead>
        </>
      }
      body={
        <>
          <PlatformWindowedRows items={sortedRows} estimatedRowHeight={32}>
            {(row) => {
              const resource = () => row.resource;
              // Two systems can each have a pool of this name.
              const name = () =>
                row.kind === 'pool' && hasSeveralSystems() && resource().parentName
                  ? `${resourceName(resource())} on ${resource().parentName}`
                  : resourceName(resource());
              const indicator = () =>
                getSimpleStatusIndicator(
                  getTrueNASStorageDotStatus(resource(), getTrueNASDiskTemperatureThresholds),
                );
              const staleNotice = () => getTrueNASStaleNotice(resource(), readStaleNow()());
              const issue = createMemo(() =>
                getTrueNASStorageIssue(
                  resource(),
                  getTrueNASDiskTemperatureThresholds,
                  readStaleNow()(),
                ),
              );
              // A stale row's first reason repeats the badge already under its name.
              const phoneIssue = () => {
                const current = toPlatformIssue(issue());
                if (!current || !staleNotice()) return current;
                const reasons = current.reasons.slice(1);
                return reasons.length > 0 ? { ...current, reasons } : null;
              };
              const isExpanded = () => drawer.isExpanded(resource());
              return (
                <>
                  <TableRow
                    class={`${getPlatformResourceDetailRowClass(isExpanded())} text-[11px] sm:text-xs`}
                    data-truenas-storage-row={row.id}
                    data-truenas-storage-kind={row.kind}
                    data-truenas-storage-resource={resource().id}
                    data-truenas-storage-depth={row.depth}
                    data-truenas-storage-metrics-stale={staleNotice() ? 'true' : undefined}
                    onClick={() => drawer.toggle(resource())}
                  >
                    <TableCell class={getPlatformTableCellClassForKind('name')}>
                      <TrueNASRowLead
                        item={resource()}
                        drawer={drawer}
                        label={name()}
                        variant={indicator().variant}
                        dotTitle={indicator().label}
                        class={getTrueNASStorageTopologyIndentClass(row.depth)}
                        indentDepth={row.depth}
                      >
                        <div class="min-w-0">
                          <div
                            class="truncate font-medium text-base-content"
                            title={[name(), subtitle(row)].filter(Boolean).join(' · ')}
                          >
                            {name()}
                          </div>
                          <TrueNASStaleBadge notice={staleNotice()} attr="storage" />
                        </div>
                      </TrueNASRowLead>
                      <div class={getTrueNASStorageTopologyIndentClass(row.depth)}>
                        <PlatformIssueReason issue={phoneIssue()} phoneOnly />
                      </div>
                    </TableCell>
                    <TableCell
                      class={`${getPlatformTableCellClassForKind('text')} ${
                        kindFilter() === 'disks' ? 'hidden md:table-cell' : 'table-cell'
                      }`}
                    >
                      <span class="text-base-content">{kindLabel(row.kind)}</span>
                    </TableCell>
                    <TableCell class={getPlatformTableCellClassForKind('metric-bar')}>
                      <CapacityCell
                        row={row}
                        staleNotice={staleNotice()}
                        thresholds={
                          row.kind === 'disk'
                            ? undefined
                            : getMetricThresholds(
                                'truenas',
                                'usage',
                                unifiedPlatformOverrideIdCandidates(resource()),
                              )
                        }
                      />
                    </TableCell>
                    <TableCell
                      class={`${getPlatformTableCellClassForKind('numeric-value')} text-base-content`}
                    >
                      <Show
                        when={kindFilter() === 'disks'}
                        fallback={
                          <Show
                            when={
                              Boolean(staleNotice()) &&
                              row.kind === 'pool' &&
                              typeof row.counts.disks === 'number'
                            }
                            fallback={
                              <PlatformTableNumberValue
                                value={row.kind === 'pool' ? row.counts.disks : undefined}
                                emptyText="—"
                              />
                            }
                          >
                            <span
                              class="last-known-reading"
                              title={staleNotice()!.detail}
                              data-disks-reading="last-known"
                            >
                              <PlatformTableNumberValue value={row.counts.disks} emptyText="—" />
                              <span class="sr-only">, last known</span>
                            </span>
                          </Show>
                        }
                      >
                        <DiskEnduranceCell row={row} staleNotice={staleNotice()} />
                      </Show>
                    </TableCell>
                    <TableCell
                      class={`${getPlatformTableCellClassForKind('numeric-value')} ${
                        kindFilter() === 'disks' ? 'table-cell' : 'hidden lg:table-cell'
                      } text-base-content`}
                    >
                      <DiskTemperatureCell
                        row={row}
                        staleNotice={staleNotice()}
                        thresholds={
                          row.kind === 'disk'
                            ? getTrueNASDiskTemperatureThresholds(resource())
                            : undefined
                        }
                        alertSeverity={
                          row.kind === 'disk' && ws && detectionEnabled()
                            ? getPhysicalDiskOpenTemperatureAlertSeverity(
                                getAlertsForUnifiedResource(resource(), ws.activeAlerts, true),
                              )
                            : null
                        }
                      />
                    </TableCell>
                    <TableCell
                      class={`${getPlatformTableCellClassForKind('text')} platform-table-phone-hidden`}
                    >
                      <PlatformIssueReason
                        issue={toPlatformIssue(issue())}
                        data-truenas-storage-health={issue()?.status}
                      />
                    </TableCell>
                  </TableRow>
                  <TrueNASResourceDetailRow
                    resource={resource()}
                    indicator={indicator()}
                    drawer={drawer}
                    colSpan={6}
                    resolveResourceLabel={resolveResourceLabel}
                  />
                </>
              );
            }}
          </PlatformWindowedRows>
        </>
      }
    />
  );
};

export default TrueNASStorageTopologyTable;
