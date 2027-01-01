import { For, Show, createMemo, createSignal, type Component, type JSX } from 'solid-js';
import { Button } from '@/components/shared/Button';
import { filterChipStatusDot } from '@/components/shared/FilterBar';
import { InlineDetailTableRow } from '@/components/shared/InlineDetailTableRow';
import { DisclosureNotice } from '@/components/shared/DisclosureNotice';
import { StatusDot } from '@/components/shared/StatusDot';
import type { StatusIndicatorVariant } from '@/utils/status';
import { TableCell, TableRow } from '@/components/shared/Table';
import { asTrimmedString } from '@/utils/stringUtils';
import {
  PlatformTableToolbar,
  formatPlatformTableBytesValue,
  formatPlatformTablePercentValue,
  getPlatformTableCellClassForKind,
  getPlatformTableContainerLayout,
  getPlatformTableWeightedColumnWidthStyle,
  PlatformResponsiveTableLabel,
  type PlatformTableFilterOption,
  PlatformTableEmptyState,
  PlatformSortableTableHead,
  createPlatformTableSortState,
  getPlatformTableStatusSortValue,
  type PlatformTableSortValue,
  PlatformTableShell,
  PlatformWindowedRows,
  withPlatformStatusCounts,
} from '@/features/platformPage/sharedPlatformPage';
import {
  getPlatformResourceDetailRowInteractionProps,
  PlatformResourceDetailToggleButton,
} from '@/features/platformPage/PlatformResourceDetailTableRow';
import { useObservedElementWidth } from '@/hooks/useObservedElementWidth';
import type { Resource, ResourceCephServiceMeta } from '@/types/resource';
import { ProxmoxCephClusterDrawer } from './ProxmoxCephClusterDrawer';
import {
  getCephClusterStaleNotice,
  getCephReadingTime,
  getCephMonitorCount,
  type CephStaleNotice,
} from './proxmoxCephClusterDrawerModel';
import {
  describeStaleSourceItems,
  summarizePartitionedStaleSourceItems,
  type StaleSourceItem,
} from '@/features/platformPage/staleSourceSummary';
import { buildPlatformResourceSearchSuggestions } from '@/features/platformPage/platformSearchSuggestions';
import { useRelativeTimeNow } from '@/utils/relativeTimeClock';
import { matchesSearchTermSplit, splitSearchExclusions } from '@/utils/searchQuery';

// Ceph clusters are first-class Resources (type='ceph') with structured
// metadata: pools, monitors, managers, OSDs, placement groups, health.
// The previous /proxmox/ceph view shoehorned this into the generic
// Storage component with `forcedView="pools"` + a Proxmox source
// filter, which (a) showed the Storage page's Pools/Physical-disks
// sub-tabs that get reset on every click by the forcedView effect and
// (b) collapsed Ceph's topology back into generic storage rows. This
// bespoke table renders one row per cluster with the operational facts
// a Proxmox operator looks at: health, monitor counts, OSD up/in,
// placement groups, pool count and capacity utilisation.

type CephHealth = 'healthy' | 'warning' | 'critical' | 'unknown';
type CephStatusFilter = 'all' | CephHealth;

type CephPhoneColumn = 'cluster' | 'health' | 'osds' | 'pools' | 'capacity';

// Keep the existing responsive column key; its cell now describes the
// monitor evidence that Pulse actually receives.
type CephColumn = CephPhoneColumn | 'quorum' | 'pgs' | 'services' | 'detail';

// One phone projection for every compact width: five values that each fit
// whole. A sixth column left the cluster name, the health word, and every
// figure clipped ("Heal", "MO…", "15/1…"); the monitor and manager counts it
// carried are itemised in the expansion's Services table.
export const CEPH_PHONE_COLUMNS: readonly CephPhoneColumn[] = [
  'cluster',
  'health',
  'osds',
  'pools',
  'capacity',
];

export const CEPH_PHONE_COLUMN_WIDTHS: Readonly<Record<CephPhoneColumn, number>> = {
  cluster: 36,
  health: 21,
  osds: 13,
  pools: 12,
  capacity: 18,
};

// Above the phone projection every visible column takes a weighted share of
// the row. Sizing only the always-on columns left PGs, Services, and Detail to
// split the remainder, which truncated both their headers and their values on
// a full-width desktop table.
export const CEPH_COLUMN_WEIGHTS: Readonly<Record<CephColumn, number>> = {
  cluster: 20,
  health: 12,
  quorum: 11,
  osds: 12,
  pgs: 6,
  pools: 13,
  capacity: 13,
  services: 22,
  detail: 14,
};

const STATUS_FILTER_OPTIONS: PlatformTableFilterOption<CephStatusFilter>[] = [
  { value: 'all', label: 'All' },
  {
    value: 'healthy',
    label: 'Healthy',
    tone: 'success',
    leading: filterChipStatusDot('bg-emerald-500'),
  },
  {
    value: 'warning',
    label: 'Warning',
    tone: 'warning',
    leading: filterChipStatusDot('bg-amber-500'),
  },
  {
    value: 'critical',
    label: 'Critical',
    tone: 'danger',
    leading: filterChipStatusDot('bg-red-500'),
  },
  {
    value: 'unknown',
    label: 'Unknown',
    leading: filterChipStatusDot('bg-slate-400'),
  },
];

const NAME_CELL_CLASS = getPlatformTableCellClassForKind('name');
const TEXT_CELL_CLASS = getPlatformTableCellClassForKind('text');
const TEXT_BODY_CELL_CLASS = `${TEXT_CELL_CLASS} text-base-content`;
const NUMERIC_BODY_CELL_CLASS = `${getPlatformTableCellClassForKind('numeric-value')} text-base-content`;

const CEPH_HEALTH_MAP: Record<string, CephHealth> = {
  HEALTH_OK: 'healthy',
  OK: 'healthy',
  ONLINE: 'healthy',
  HEALTH_WARN: 'warning',
  WARN: 'warning',
  WARNING: 'warning',
  DEGRADED: 'warning',
  HEALTH_ERR: 'critical',
  ERR: 'critical',
  ERROR: 'critical',
  CRITICAL: 'critical',
  OFFLINE: 'critical',
};

function classifyReported(resource: Resource): CephHealth {
  // Prefer native health when reported; topology and capacity alone say
  // nothing about whether the cluster is healthy.
  const raw = (asTrimmedString(resource.ceph?.healthStatus) || resource.status || '').toUpperCase();
  return CEPH_HEALTH_MAP[raw] ?? 'unknown';
}

function classify(resource: Resource): CephHealth {
  const reported = classifyReported(resource);
  if (reported === 'critical') return 'critical';
  return getCephClusterStaleNotice(resource) ? 'warning' : reported;
}

const WARNING_TONE = 'text-amber-700 dark:text-amber-300';
const DANGER_TONE = 'text-red-600 dark:text-red-300';
const PHONE_HIDDEN_META_CLASS = 'platform-table-phone-hidden-inline text-muted text-[10px]';
const MUTED_DASH = () => <span class="text-muted">—</span>;
const countTone = (running: number, total: number) =>
  running === 0
    ? `font-semibold ${DANGER_TONE}`
    : running < total
      ? `font-semibold ${WARNING_TONE}`
      : '';
const joinMeta = (...parts: (string | undefined)[]) => parts.filter(Boolean).join(' · ');

const HEALTH_INDICATORS: Record<
  CephHealth,
  { variant: StatusIndicatorVariant; label: string; tone: string }
> = {
  healthy: { variant: 'success', label: 'Healthy', tone: 'text-emerald-700 dark:text-emerald-300' },
  warning: { variant: 'warning', label: 'Warning', tone: WARNING_TONE },
  critical: { variant: 'danger', label: 'Critical', tone: DANGER_TONE },
  unknown: { variant: 'muted', label: 'Unknown', tone: 'text-muted' },
};

const STALE_INDICATOR = { ...HEALTH_INDICATORS.warning, label: 'Stale' };
const POLL_FAILED_INDICATOR = { ...HEALTH_INDICATORS.warning, label: 'Poll failed' };

function getClusterIndicator(
  resource: Resource,
  staleNotice: CephStaleNotice | null,
): { variant: StatusIndicatorVariant; label: string; tone: string } {
  const reported = classifyReported(resource);
  if (staleNotice && (reported === 'healthy' || reported === 'unknown')) {
    return staleNotice.kind === 'collection-error' ? POLL_FAILED_INDICATOR : STALE_INDICATOR;
  }
  return HEALTH_INDICATORS[reported];
}

const CEPH_SORT_KEYS = [
  'cluster',
  'health',
  'monitors',
  'osds',
  'pgs',
  'pools',
  'capacity',
] as const;

type CephSortKey = (typeof CEPH_SORT_KEYS)[number];

function getCephSortValue(cluster: Resource, key: CephSortKey): PlatformTableSortValue {
  switch (key) {
    case 'cluster':
      return asTrimmedString(cluster.name) || cluster.id;
    case 'health':
      return getPlatformTableStatusSortValue(
        getClusterIndicator(cluster, getCephClusterStaleNotice(cluster)).variant,
      );
    case 'monitors':
      return getCephMonitorCount(cluster);
    case 'osds':
      return cluster.ceph?.numOsds || null;
    case 'pgs':
      return cluster.ceph?.numPGs || null;
    case 'pools':
      return cluster.ceph?.pools?.length || null;
    case 'capacity':
      return cluster.disk?.current ?? null;
    default:
      key satisfies never;
      return null;
  }
}

function servicesCell(services: ResourceCephServiceMeta[] | undefined): JSX.Element {
  const reported = (services ?? []).filter((svc) => svc.total > 0);
  if (reported.length === 0) return MUTED_DASH();
  return (
    <span class="tabular-nums">
      <For each={reported}>
        {(svc, idx) => (
          <>
            <Show when={idx() > 0}>
              <span class="text-muted"> · </span>
            </Show>
            <span class={countTone(svc.running, svc.total) || undefined}>
              {`${svc.type.toUpperCase()} ${svc.running}/${svc.total}`}
            </span>
          </>
        )}
      </For>
    </span>
  );
}

function poolsLabel(resource: Resource): JSX.Element {
  const pools = resource.ceph?.pools ?? [];
  if (pools.length === 0) return MUTED_DASH();
  const stored = pools.reduce((sum, p) => sum + (p.storedBytes ?? 0), 0);
  return (
    <span class="tabular-nums">
      {pools.length}
      <span class={PHONE_HIDDEN_META_CLASS}>
        {` · ${formatPlatformTableBytesValue(stored, '0 B')} stored`}
      </span>
    </span>
  );
}

function osdLabel(resource: Resource): JSX.Element {
  const meta = resource.ceph;
  const total = meta?.numOsds ?? 0;
  if (!meta || total === 0) return MUTED_DASH();
  const up = meta.numOsdsUp ?? 0;
  const inService = meta.numOsdsIn ?? 0;
  const allUp = up === total && inService === total;
  return (
    <span class={allUp ? 'tabular-nums' : `tabular-nums font-semibold ${WARNING_TONE}`}>
      {`${up}/${total}`}
      <span class={PHONE_HIDDEN_META_CLASS}>{` up · ${inService} in`}</span>
    </span>
  );
}

function monitorLabel(resource: Resource): JSX.Element {
  // The reported daemon state and topology count do not establish membership
  // in quorum. The native health message still carries explicit Ceph checks.
  const service = resource.ceph?.services?.find(
    ({ type, total, running }) =>
      type.toLowerCase() === 'mon' &&
      Number.isInteger(total) &&
      total > 0 &&
      Number.isInteger(running) &&
      running >= 0 &&
      running <= total,
  );
  if (service) {
    const { running, total } = service;
    const tone = countTone(running, total);
    return (
      <span
        class={tone ? `tabular-nums ${tone}` : 'tabular-nums'}
        title={`${running} of ${total} reported monitors running`}
      >
        {`${running}/${total} running`}
      </span>
    );
  }
  const count = getCephMonitorCount(resource);
  return (
    <span class={count === null ? 'text-muted' : 'tabular-nums'}>
      {count === null ? 'Not reported' : `${count} reported`}
    </span>
  );
}

function capacityLabel(resource: Resource): JSX.Element {
  const pct = resource.disk?.current;
  if (typeof pct !== 'number') return MUTED_DASH();
  const total = resource.disk?.total;
  return (
    <span class="tabular-nums">
      {formatPlatformTablePercentValue(pct)}
      {typeof total === 'number' && total > 0 && (
        <span class={PHONE_HIDDEN_META_CLASS}> of {formatPlatformTableBytesValue(total)}</span>
      )}
    </span>
  );
}

function healthMessageCell(resource: Resource, staleNotice: CephStaleNotice | null): JSX.Element {
  const msg = asTrimmedString(resource.ceph?.healthMessage);
  const text = msg || staleNotice?.detail;
  if (!text) return MUTED_DASH();
  return (
    <span class={msg ? 'block truncate' : `block truncate ${WARNING_TONE}`} title={text}>
      {text}
    </span>
  );
}

// Names the affected Ceph clusters and the age of each one's last Ceph
// reading, so operators see at a glance which cluster failed or went quiet
// without scanning or hovering rows. Ticks on the shared relative clock;
// aria-live="off" prevents the outer role="status" notice from re-announcing.
const CephFreshnessNotice = (props: {
  items: readonly StaleSourceItem[];
  'data-testid': string;
  heading: string;
  body: string;
}) => {
  const now = useRelativeTimeNow();
  const detail = () =>
    describeStaleSourceItems(props.items, now(), {
      sourceLabel: 'Ceph',
      moreNoun: ['more cluster', 'more clusters'],
    });

  return (
    <Show when={props.items.length > 0}>
      <DisclosureNotice
        tone="warning"
        role="status"
        data-testid={props['data-testid']}
        headline={props.heading}
      >
        {props.body}
        <Show when={detail()}>
          {(text) => (
            <p
              class="mt-1 text-xs font-medium leading-5"
              aria-live="off"
              data-testid={`${props['data-testid']}-detail`}
            >
              {text()}
            </p>
          )}
        </Show>
      </DisclosureNotice>
    </Show>
  );
};

export const ProxmoxCephTable: Component<{
  resources: Resource[];
  emptyIcon: JSX.Element;
  emptyTitle: string;
  emptyDescription: string;
}> = (props) => {
  const [search, setSearch] = createSignal('');
  const [status, setStatus] = createSignal<CephStatusFilter>('all');
  // Undefined follows the single-cluster default. Null is an explicit collapse.
  const [selection, select] = createSignal<string | null>();

  const filterByStatus = (want: CephStatusFilter) => {
    const split = splitSearchExclusions(search());
    return props.resources.filter((cluster) => {
      if (want !== 'all' && classify(cluster) !== want) return false;
      if (!split.needle && split.excludes.length === 0) return true;
      const staleNotice = getCephClusterStaleNotice(cluster);
      const haystack = [
        cluster.name,
        cluster.displayName,
        cluster.ceph?.fsid,
        cluster.ceph?.healthMessage,
        cluster.platformId,
        staleNotice ? 'stale data' : undefined,
        staleNotice?.kind === 'collection-error' ? 'collection error' : undefined,
        staleNotice?.badge,
        staleNotice?.detail,
        ...(cluster.ceph?.pools?.map((p) => p.name) ?? []),
      ]
        .filter(Boolean)
        .join(' ')
        .toLowerCase();
      return matchesSearchTermSplit(haystack, split);
    });
  };
  const filtered = createMemo(() => filterByStatus(status()));
  const sort = createPlatformTableSortState({
    storageKey: 'proxmoxCeph',
    sortKeys: CEPH_SORT_KEYS,
    descendingFirst: ['monitors', 'osds', 'pgs', 'pools', 'capacity'],
  });
  const sortedRows = createMemo(() => sort.sortRows(filtered(), getCephSortValue));
  const displayedCephFreshness = createMemo(() =>
    summarizePartitionedStaleSourceItems(
      filtered(),
      getCephReadingTime,
      (cluster) => getCephClusterStaleNotice(cluster)?.kind ?? null,
      (cluster) => cluster.platformId,
    ),
  );
  const readStaleNow = createMemo<() => number | undefined>(() => {
    const { collectionError, stale } = displayedCephFreshness();
    return collectionError.length || stale.length ? useRelativeTimeNow() : () => undefined;
  });
  const resetFilters = () => {
    setSearch('');
    setStatus('all');
  };
  const searchSuggestions = createMemo(() =>
    buildPlatformResourceSearchSuggestions(props.resources),
  );
  const observedWidth = useObservedElementWidth();
  const layout = createMemo(() =>
    getPlatformTableContainerLayout(observedWidth.width() ?? 1920, [520, 720, 960, 1200]),
  );
  const showServices = () => layout() === 'full';
  const showExpanded = () => showServices() || layout() === 'expanded';
  const showMonitors = () => showExpanded() || layout() === 'operational';
  const isCompact = () => layout() === 'compact';
  const visibleColumns = createMemo<readonly CephColumn[]>(() =>
    isCompact()
      ? CEPH_PHONE_COLUMNS
      : (
          [
            'cluster',
            'health',
            showMonitors() && 'quorum',
            'osds',
            showExpanded() && 'pgs',
            'pools',
            'capacity',
            showServices() && 'services',
            showExpanded() && 'detail',
          ] as (CephColumn | false)[]
        ).filter((column): column is CephColumn => Boolean(column)),
  );
  const columnWidthStyle = (column: CephColumn) =>
    isCompact()
      ? { width: `${CEPH_PHONE_COLUMN_WIDTHS[column as CephPhoneColumn] ?? 0}%` }
      : getPlatformTableWeightedColumnWidthStyle(column, CEPH_COLUMN_WEIGHTS, visibleColumns());
  const compactWrapClass = () =>
    isCompact() ? 'whitespace-normal wrap-anywhere leading-tight' : 'truncate';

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
      <div
        ref={observedWidth.setElement}
        class="space-y-3 max-sm:[&_[aria-label=Status]]:flex-wrap"
        data-proxmox-ceph-layout={layout()}
      >
        <PlatformTableToolbar
          search={search}
          onSearchChange={setSearch}
          searchPlaceholder="Search clusters, pools, FSID"
          searchSuggestions={searchSuggestions}
          status={status()}
          onStatusChange={setStatus}
          statusOptions={withPlatformStatusCounts(
            STATUS_FILTER_OPTIONS,
            (value) => filterByStatus(value).length,
          )}
          visible={filtered().length}
          total={props.resources.length}
          rowNoun="clusters"
          hasActiveFilters={search().trim().length > 0 || status() !== 'all'}
          onResetFilters={resetFilters}
        />

        <Show
          when={filtered().length > 0}
          fallback={
            <PlatformTableEmptyState
              icon={props.emptyIcon}
              title="No clusters match current filters"
              description="Adjust the search or status filter to see more clusters."
              actions={
                <Button variant="secondary" size="sm" onClick={resetFilters}>
                  Reset filters
                </Button>
              }
            />
          }
        >
          <CephFreshnessNotice
            items={displayedCephFreshness().collectionError}
            data-testid="proxmox-ceph-collection-notice"
            heading="Some Ceph cluster collections failed."
            body="Health, monitors, OSDs, pools and capacity are last known. Check the VE connection in Settings or the host agent."
          />
          <CephFreshnessNotice
            items={displayedCephFreshness().stale}
            data-testid="proxmox-ceph-stale-notice"
            heading="Some Ceph cluster readings are stale."
            body="Health, monitors, OSDs, pools and capacity are last known, not current."
          />
          <PlatformTableShell
            tableClass="min-w-0 table-fixed text-xs"
            colgroup={
              <colgroup>
                <For each={visibleColumns()}>
                  {(column) => (
                    <col style={columnWidthStyle(column)} data-proxmox-ceph-column={column} />
                  )}
                </For>
              </colgroup>
            }
            header={
              <>
                <PlatformSortableTableHead
                  kind="name"
                  sort={sort}
                  sortKey="cluster"
                  class="platform-table-mobile-w-30"
                >
                  Cluster
                </PlatformSortableTableHead>
                <PlatformSortableTableHead
                  kind="text"
                  sort={sort}
                  sortKey="health"
                  class="platform-table-mobile-w-15"
                >
                  Health
                </PlatformSortableTableHead>
                <Show when={showMonitors()}>
                  <PlatformSortableTableHead
                    kind="text"
                    sort={sort}
                    sortKey="monitors"
                    title="Monitor counts do not establish quorum membership"
                  >
                    Monitors
                  </PlatformSortableTableHead>
                </Show>
                <PlatformSortableTableHead
                  kind="numeric-value"
                  sort={sort}
                  sortKey="osds"
                  class="platform-table-mobile-w-15"
                >
                  OSDs
                </PlatformSortableTableHead>
                <Show when={showExpanded()}>
                  <PlatformSortableTableHead kind="numeric-value" sort={sort} sortKey="pgs">
                    PGs
                  </PlatformSortableTableHead>
                </Show>
                <PlatformSortableTableHead
                  kind="numeric-value"
                  sort={sort}
                  sortKey="pools"
                  class="platform-table-mobile-w-15"
                >
                  Pools
                </PlatformSortableTableHead>
                <PlatformSortableTableHead
                  kind="numeric-value"
                  sort={sort}
                  sortKey="capacity"
                  class="platform-table-mobile-w-15"
                >
                  <PlatformResponsiveTableLabel compact="Used" full="Capacity" />
                </PlatformSortableTableHead>
                <Show when={showServices()}>
                  <PlatformSortableTableHead kind="text" sort={sort}>
                    Services
                  </PlatformSortableTableHead>
                </Show>
                <Show when={showExpanded()}>
                  <PlatformSortableTableHead kind="text" sort={sort}>
                    Detail
                  </PlatformSortableTableHead>
                </Show>
              </>
            }
            body={
              <PlatformWindowedRows items={sortedRows} estimatedRowHeight={32}>
                {(cluster) => {
                  // One verdict for the row's dot and the drawer header.
                  const staleNotice = () => getCephClusterStaleNotice(cluster, readStaleNow()());
                  const staleMetricClass = () => (staleNotice() ? 'last-known-reading' : '');
                  const ind = () => getClusterIndicator(cluster, staleNotice());
                  const name = () => asTrimmedString(cluster.name) || cluster.id;
                  const isOpen = () =>
                    selection() === undefined
                      ? props.resources.length === 1
                      : selection() === cluster.id;
                  const detailRowId = `proxmox-ceph-detail-${cluster.id}`;
                  const toggle = () => select(isOpen() ? null : cluster.id);
                  return (
                    <>
                      <TableRow
                        {...getPlatformResourceDetailRowInteractionProps({
                          expanded: isOpen(),
                          onToggle: toggle,
                        })}
                      >
                        <TableCell
                          class={NAME_CELL_CLASS}
                          title={joinMeta(name(), cluster.platformId, staleNotice()?.detail)}
                        >
                          <div class="flex items-center gap-2 min-w-0">
                            <PlatformResourceDetailToggleButton
                              expanded={isOpen()}
                              resourceLabel={name()}
                              controlsId={detailRowId}
                              onToggle={toggle}
                            />
                            <div class="min-w-0 flex-1">
                              <span
                                class={`block font-semibold text-base-content ${compactWrapClass()}`}
                                title={name()}
                              >
                                {name()}
                              </span>
                              <Show when={staleNotice()}>
                                {(notice) => (
                                  <span
                                    class={`block text-[10px] leading-tight font-medium ${WARNING_TONE} ${compactWrapClass()}`}
                                    data-proxmox-ceph-stale="cluster"
                                    title={notice().detail}
                                  >
                                    {notice().badge}
                                  </span>
                                )}
                              </Show>
                            </div>
                          </div>
                        </TableCell>
                        <TableCell
                          class={TEXT_CELL_CLASS}
                          title={joinMeta(
                            ind().label,
                            cluster.ceph?.healthStatus &&
                              (staleNotice()
                                ? `Last reported ${cluster.ceph.healthStatus}`
                                : cluster.ceph.healthStatus),
                            staleNotice()?.detail,
                          )}
                        >
                          <div class="flex items-center gap-2">
                            <StatusDot
                              size="sm"
                              variant={ind().variant}
                              title={ind().label}
                              ariaHidden
                            />
                            <span class={`text-[11px] leading-tight font-medium ${ind().tone}`}>
                              {ind().label}
                            </span>
                          </div>
                        </TableCell>
                        <Show when={showMonitors()}>
                          <TableCell class={`${TEXT_BODY_CELL_CLASS} ${staleMetricClass()}`}>
                            {monitorLabel(cluster)}
                          </TableCell>
                        </Show>
                        <TableCell class={`${NUMERIC_BODY_CELL_CLASS} ${staleMetricClass()}`}>
                          {osdLabel(cluster)}
                        </TableCell>
                        <Show when={showExpanded()}>
                          <TableCell
                            class={`${NUMERIC_BODY_CELL_CLASS} tabular-nums ${staleMetricClass()}`}
                          >
                            {(cluster.ceph?.numPGs ?? 0) > 0 ? cluster.ceph?.numPGs : MUTED_DASH()}
                          </TableCell>
                        </Show>
                        <TableCell class={`${NUMERIC_BODY_CELL_CLASS} ${staleMetricClass()}`}>
                          {poolsLabel(cluster)}
                        </TableCell>
                        <TableCell class={`${NUMERIC_BODY_CELL_CLASS} ${staleMetricClass()}`}>
                          {capacityLabel(cluster)}
                        </TableCell>
                        <Show when={showServices()}>
                          <TableCell
                            class={`${TEXT_BODY_CELL_CLASS} text-[11px] ${staleMetricClass()}`}
                          >
                            {servicesCell(cluster.ceph?.services)}
                          </TableCell>
                        </Show>
                        <Show when={showExpanded()}>
                          <TableCell class={TEXT_BODY_CELL_CLASS}>
                            {healthMessageCell(cluster, staleNotice())}
                          </TableCell>
                        </Show>
                      </TableRow>
                      <Show when={isOpen()}>
                        <InlineDetailTableRow
                          cellId={detailRowId}
                          colspan={visibleColumns().length}
                          data-inline-detail-for={cluster.id}
                        >
                          <ProxmoxCephClusterDrawer
                            cluster={cluster}
                            statusIndicator={ind()}
                            onClose={() => select(null)}
                          />
                        </InlineDetailTableRow>
                      </Show>
                    </>
                  );
                }}
              </PlatformWindowedRows>
            }
          />
        </Show>
      </div>
    </Show>
  );
};

export default ProxmoxCephTable;
