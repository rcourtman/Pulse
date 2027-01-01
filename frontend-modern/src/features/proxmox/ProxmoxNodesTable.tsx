import { useRelativeTimeNow } from '@/utils/relativeTimeClock';
import WrenchIcon from 'lucide-solid/icons/wrench';
import { PatrolWatchMark } from '@/features/patrol/PatrolWatchMark';
import {
  describeHostRowStatus,
  getHostRowAlertPresentation,
} from '@/features/platformPage/hostRowAlerts';
import {
  For,
  Show,
  createMemo,
  createSignal,
  type Accessor,
  type Component,
  type JSX,
} from 'solid-js';
import { useWebSocket } from '@/contexts/appRuntime';
import { useAlertsActivation } from '@/stores/alertsActivation';
import {
  getAlertsForProxmoxNode,
  getAlertsForResource,
  getAlertsForUnifiedResource,
} from '@/utils/alerts';
import { StatusDot } from '@/components/shared/StatusDot';
import { ResourceNameWithWebInterfaceLink } from '@/components/shared/WebInterfaceLink';
import { InlineDetailTableRow } from '@/components/shared/InlineDetailTableRow';
import { ResponsiveMetricCell } from '@/components/shared/responsive';
import { NodeDrawer } from '@/components/Workloads/NodeDrawer';
import { StackedMemoryBar } from '@/components/Workloads/StackedMemoryBar';
import { StackedDiskBar } from '@/components/Workloads/StackedDiskBar';
import { MetricMiniSparkline } from '@/components/Workloads/MetricMiniSparkline';
import { TemperatureGauge } from '@/components/shared/TemperatureGauge';
import { MetricBarWithHistory, createRowHistoryLens } from '@/components/Workloads/rowHistoryLens';
import { hostOverrideIdCandidates } from '@/features/alerts/alertOverridesModel';
import { getMetricAlertPresentation } from '@/features/alerts/metricAlertPresentation';
import { useBreakpoint } from '@/hooks/useBreakpoint';
import { TableCell, TableRow } from '@/components/shared/Table';
import type { StatusIndicator } from '@/utils/status';
import {
  resolveProxmoxFilesystemDiskThresholds,
  resolveProxmoxUsageThresholds,
} from '@/utils/resourceThresholds';
import { getResourceSourceHealth } from '@/utils/resourceSourceHealth';
import { buildProxmoxNodeLabel, getProxmoxVeReadingIssue } from './proxmoxVeStaleSummary';
import { getNodeExternalUrl } from '@/utils/nodes';
import { asTrimmedString } from '@/utils/stringUtils';
import { formatPercent, normalizeDiskArray } from '@/utils/format';
import { buildMetricKeyForUnifiedResource } from '@/utils/metricsKeys';
import { useWorkloadTableMetricHistory } from '@/components/Workloads/useWorkloadTableMetricHistory';
import { getWorkloadTableLayoutMode } from '@/components/Workloads/guestRowModel';
import {
  PlatformSortableTableHead,
  PlatformTableEmptyState,
  PlatformTableMetricFallback,
  PlatformTablePreviewFooter,
  PlatformTableShell,
  PlatformWindowedRows,
  createPlatformTablePreview,
  createPlatformTableSortState,
  formatPlatformTableIntegerValue,
  formatPlatformTablePercentValue,
  formatPlatformTableUptimeValue,
  getPlatformTableFiniteMetric,
  getPlatformTableCellClassForKind,
  type PlatformTableSortValue,
} from '@/features/platformPage/sharedPlatformPage';
import {
  getPlatformResourceDetailRowInteractionProps,
  PlatformResourceDetailToggleButton,
} from '@/features/platformPage/PlatformResourceDetailTableRow';
import { PlatformHostScopeNameButton } from '@/features/platformPage/PlatformHostScope';
import { type ProxmoxEstateTopology } from '@/features/platformPage/platformEstateOverviewModel';
import {
  type WorkloadsMetricDisplayMode,
  type WorkloadsMetricHoverMode,
} from '@/components/Workloads/workloadsFilterModel';
import {
  hasRenderableMetricSeries,
  TEMPERATURE_SPARKLINE_UNIT,
  type NodeHistoryIdentity,
  type WorkloadTableMetricHistoryRange,
} from '@/components/Workloads/workloadMetricHistoryModel';
import { formatTemperature, getTemperatureTextClass } from '@/utils/temperature';
import type { Alert, Disk, Node as LegacyNode } from '@/types/api';
import { getDiskPercent, type Resource } from '@/types/resource';
import { hasCurrentProxmoxUpdateEvidence } from '@/utils/proxmoxUpdateEvidence';
import { getProxmoxNodeProblemRank } from './proxmoxNodeProblemRank';
import { nodeFromResource } from '@/utils/resourceStateAdapters';
import {
  getResourceClusterLabel,
  filterProxmoxNodes,
  getResourceVersion,
  buildProxmoxNodeResolver,
} from './proxmoxPageModel';
import {
  getProxmoxHostColumnWidthStyle,
  getProxmoxHostTableLayoutModeForContainer,
  getProxmoxHostTableMinWidthClass,
  getProxmoxHostVisibleColumnsForLayout,
  type ProxmoxHostTableColumn,
  type ProxmoxHostTableColumnId,
} from './proxmoxHostTableModel';

// Proxmox Overview mirrors the v5 Dashboard layout: a dedicated nodes table on
// top, the canonical Workloads filter + guest table below. The nodes table
// uses the canonical metric primitives (ResponsiveMetricCell / StackedMemoryBar
// / StackedDiskBar / TemperatureGauge) so the bars, severity coloring, and
// sparkline overlays match the rest of the platform-first surfaces. v5's
// NodeSummaryTable didn't have a search box or status chip strip — node lists
// are short and the Workloads filter below covers the place where filtering
// actually matters, so this table renders the rows directly. The bars /
// sparklines toggle in the workloads filter is shared by the page-level
// metricDisplayMode signal so the hosts table swaps to MetricMiniSparkline
// whenever the user flips the toggle.

const formatNodeUptime = (
  seconds: number | undefined,
  compact = false,
): { label: string; warn: boolean } => {
  if (!seconds || seconds <= 0) return { label: '—', warn: false };
  // Full "26d 4h" precision matches v5 and the guest rows below; <1h keeps
  // the v5 "recently restarted" highlight.
  return {
    label: formatPlatformTableUptimeValue(seconds, { compact }),
    warn: seconds < 3_600,
  };
};

// Node readings are already in percentage points. Under 2%, retain hundredths
// so 0.88% is not shown as 1%, or a small reading as empty.
const formatLowNodePercent = (value: number): string | undefined => {
  if (value <= 0 || value >= 2) return undefined;
  return value < 0.01 ? '<0.01%' : `${Number(value.toFixed(2))}%`;
};
const formatNodeBarPercent = (value: number): string =>
  formatLowNodePercent(value) ?? formatPercent(value);
const formatNodeHistoryPercent = (value: number): string =>
  formatLowNodePercent(value) ?? formatPlatformTablePercentValue(value, { clamp: true });

type NodeReadingState = StatusIndicator & {
  detail?: string;
  keepReadings?: boolean;
  lastKnown?: boolean;
};

function getNodeReadingState(node: Resource): NodeReadingState {
  const health = node.proxmox?.connectionHealth?.trim().toLowerCase();
  if (node.status === 'offline' || (health === 'error' && node.status !== 'online')) {
    return {
      label: 'Offline',
      variant: 'danger',
      detail:
        health === 'error'
          ? 'Offline in Pulse. A failed Proxmox read does not prove the host is powered off.'
          : undefined,
    };
  }
  // Keep the existing stale-readings treatment when a linked agent is online
  // but the Proxmox connection failed, or when the provider is degraded.
  if (health === 'error') return { label: 'Stale · API error', variant: 'warning' };
  if (health === 'degraded') return { label: 'Stale · Degraded', variant: 'warning' };
  if (node.status === 'unknown' || health === 'stale') {
    return { label: 'Stale', variant: 'warning' };
  }
  // The merged host can be up while VE is silent. Flag the same source
  // as Overview, without blanking readings supplied by a live agent.
  const issue = getProxmoxVeReadingIssue(node);
  if (issue) {
    const agentOnline = getResourceSourceHealth(node, 'agent') === 'connected';
    const failed = issue === 'collection-error';
    return {
      variant: 'warning',
      label: failed ? 'API error' : agentOnline ? 'VE stale' : 'Stale',
      detail: failed ? 'Proxmox API error.' : 'Pulse has no recent Proxmox readings.',
      keepReadings: agentOnline || node.status === 'online',
      lastKnown: !agentOnline,
    };
  }
  if (node.status === 'degraded' || node.status === 'warning') {
    // Something is wrong with the node, but it still reports.
    return { label: 'Degraded', variant: 'warning', keepReadings: true };
  }
  return { label: 'Online', variant: 'success' };
}

type GuestCounts = { vms: number; containers: number };

const VMS_BADGE =
  'inline-flex min-w-8 justify-center items-center rounded-md bg-sky-100 px-1.5 py-0.5 text-[11px] font-semibold tabular-nums text-sky-700 dark:bg-sky-900/40 dark:text-sky-300';
const CTS_BADGE =
  'inline-flex min-w-8 justify-center items-center rounded-md bg-violet-100 px-1.5 py-0.5 text-[11px] font-semibold tabular-nums text-violet-700 dark:bg-violet-900/40 dark:text-violet-300';
const ZERO_BADGE =
  'inline-flex min-w-8 justify-center items-center rounded-md bg-surface-alt px-1.5 py-0.5 text-[11px] font-medium tabular-nums text-muted';

// The recorded member ID survives display-name changes and may not resemble
// the canonical row ID. For older API-only rows use the native PVE source ID,
// not a guessed display name or an agent ID.
const getNodeHistoryIdentity = (resource: Resource): LegacyNode => {
  const linkedAgentId = resource.agent?.agentId;
  const sourceId = asTrimmedString(resource.proxmox?.sourceId);
  const identity: NodeHistoryIdentity = {
    id: resource.id,
    name: resource.name,
    instance: resource.proxmox?.instance ?? '',
    linkedAgentId,
    metricsTarget:
      resource.metricsTarget ??
      (sourceId && resource.sourceType === 'api' && !linkedAgentId
        ? { resourceType: 'node', resourceId: sourceId }
        : undefined),
  };
  // The legacy reader accepts a Node, but its chart-key model only reads
  // these identity fields. Avoid building the full drawer state for charts.
  return identity as LegacyNode;
};

// Every host column carries a scalar to order on, so the sortable-key list is
// the full column-id list. Metric and count columns read "biggest on top", so
// their first click sorts descending; the identity/context text columns start
// ascending.
const PROXMOX_HOST_SORT_KEYS = [
  'node',
  'version',
  'uptime',
  'cpu',
  'memory',
  'disk',
  'temp',
  'vms',
  'cts',
  'cluster',
] as const satisfies readonly ProxmoxHostTableColumnId[];

type HostSortKey = (typeof PROXMOX_HOST_SORT_KEYS)[number];

const getEffectiveNodeDiskPercent = (node: Resource): number | undefined => {
  const direct = getDiskPercent(node);
  if (direct !== undefined) return direct;
  const disks = normalizeDiskArray(node.agent?.disks);
  if (!disks || disks.length === 0) return undefined;
  let total = 0;
  let used = 0;
  for (const disk of disks) {
    if (
      typeof disk.total === 'number' &&
      Number.isFinite(disk.total) &&
      disk.total > 0 &&
      typeof disk.used === 'number' &&
      Number.isFinite(disk.used) &&
      disk.used >= 0
    ) {
      total += disk.total;
      used += disk.used;
    }
  }
  return total > 0 ? (used / total) * 100 : undefined;
};

const getHostSortValue = (
  node: Resource,
  counts: GuestCounts,
  key: HostSortKey,
): PlatformTableSortValue => {
  switch (key) {
    case 'node':
      return asTrimmedString(node.name) || node.id;
    case 'version':
      return asTrimmedString(getResourceVersion(node)) || null;
    case 'cluster':
      return getResourceClusterLabel(node);
    case 'cpu':
      return node.cpu?.current ?? null;
    case 'memory': {
      const total = node.memory?.total ?? 0;
      if (total > 0) return ((node.memory?.used ?? 0) / total) * 100;
      return typeof node.memory?.current === 'number' ? node.memory.current : null;
    }
    case 'disk':
      return getEffectiveNodeDiskPercent(node) ?? null;
    case 'temp':
      return typeof node.temperature === 'number' && node.temperature > 0 ? node.temperature : null;
    case 'uptime':
      return node.uptime ?? null;
    case 'vms':
      return counts.vms;
    case 'cts':
      return counts.containers;
    default:
      key satisfies never;
      return null;
  }
};

const repeatedLabels = (labels: string[]): Set<string> => {
  const seen = new Set<string>();
  const repeated = new Set<string>();
  for (const label of labels) {
    const key = label.toLowerCase();
    if (!key) continue;
    if (seen.has(key)) repeated.add(key);
    seen.add(key);
  }
  return repeated;
};

export const ProxmoxNodesTable: Component<{
  nodes: Resource[];
  guests: Resource[];
  search?: Accessor<string>;
  // Nodes whose guests match a field search such as "tags:web" or "cpu>80",
  // which node text cannot answer. Null for a plain text search.
  fieldSearchNodeIds?: Accessor<ReadonlySet<string> | null>;
  metricDisplayMode?: Accessor<WorkloadsMetricDisplayMode>;
  metricHoverMode?: Accessor<WorkloadsMetricHoverMode>;
  metricHistoryRange?: Accessor<WorkloadTableMetricHistoryRange>;
  layoutWidth?: Accessor<number | null | undefined>;
  emptyIcon: JSX.Element;
  emptyTitle: string;
  emptyDescription: string;
  topology?: ProxmoxEstateTopology;
  inventoryCountsVisible?: Accessor<boolean>;
  onShowGuests?: (node: Resource) => void;
  guestFilterNodeId?: Accessor<string | null>;
}> = (props) => {
  const breakpoint = useBreakpoint();
  const inventoryCountsVisible = () => props.inventoryCountsVisible?.() ?? true;
  const { activeAlerts } = useWebSocket();
  const alertsActivation = useAlertsActivation();
  const alertsEnabled = alertsActivation.detectionEnabled;
  const now = useRelativeTimeNow();
  const [selectedNodeId, setSelectedNodeId] = createSignal<string | null>(null);
  const layoutMode = createMemo(() => {
    const measuredWidth = props.layoutWidth?.();
    return typeof measuredWidth === 'number' && measuredWidth > 0
      ? getProxmoxHostTableLayoutModeForContainer(measuredWidth)
      : getWorkloadTableLayoutMode(breakpoint.width());
  });
  // Two installations can each have a pmx1, and a narrow row has no Cluster column.
  const sharedNativeNames = createMemo(() =>
    repeatedLabels(props.nodes.map((node) => asTrimmedString(node.proxmox?.nodeName) ?? '')),
  );
  const nodeLabel = createMemo(() => buildProxmoxNodeLabel(props.nodes));
  const singleClusterName = createMemo(() => {
    const labels = new Set(props.nodes.map((node) => getResourceClusterLabel(node)));
    if (labels.size !== 1) return null;
    const [label] = [...labels];
    return label && label !== '—' && props.topology?.standalone === 0 ? label : null;
  });
  const visibleColumns = createMemo(() =>
    getProxmoxHostVisibleColumnsForLayout(layoutMode(), {
      singleCluster: singleClusterName() !== null,
    }),
  );
  const visibleColumnIds = createMemo(() => visibleColumns().map((column) => column.id));
  const displayMode = () => props.metricDisplayMode?.() ?? 'bars';
  const isSparklineMode = () => displayMode() === 'sparklines';
  // Row hover follows the guest table's setting: in History mode a hovered
  // node row previews its own history in place of the bars.
  const hoverHistoryEnabled = () =>
    !isSparklineMode() && (props.metricHoverMode?.() ?? 'history') === 'history';
  // Fetch node history on the first hover, then keep it polled so later
  // hovers are instant.
  const [hoverHistoryRequested, setHoverHistoryRequested] = createSignal(false);
  const filteredNodes = createMemo(() => {
    const matching = props.fieldSearchNodeIds?.();
    return matching
      ? props.nodes.filter((node) => matching.has(node.id))
      : filterProxmoxNodes(props.nodes, props.guests, props.search?.() ?? '');
  });
  const sort = createPlatformTableSortState({
    storageKey: 'proxmoxNodes',
    sortKeys: PROXMOX_HOST_SORT_KEYS,
    descendingFirst: ['uptime', 'cpu', 'memory', 'disk', 'temp', 'vms', 'cts'],
  });
  const previewLimit = createMemo(() =>
    layoutMode() === 'narrow' || layoutMode() === 'phone' || layoutMode() === 'mobile' ? 6 : 12,
  );
  // A list that fits keeps its usual order, because nothing in it is hidden. A
  // column the operator sorts by always wins.
  const defaultOrderedNodes = createMemo<readonly Resource[]>(() => {
    const nodes = filteredNodes();
    if (sort.sortKey() !== null || nodes.length <= previewLimit()) return nodes;
    return nodes
      .map(
        (node) =>
          [
            getProxmoxNodeProblemRank(
              node,
              getNodeReadingState(node),
              activeAlerts,
              alertsEnabled(),
            ),
            node,
          ] as const,
      )
      .sort(([left], [right]) => left - right)
      .map(([, node]) => node);
  });
  // Resolve against the full inventory, never just the visible search results.
  const guestCounts = createMemo(() => {
    const resolve = buildProxmoxNodeResolver(props.nodes);
    const counts = new Map<string, GuestCounts>();
    for (const guest of props.guests) {
      const parent = resolve(guest);
      if (!parent) continue;
      const row = counts.get(parent.id) ?? { vms: 0, containers: 0 };
      if (guest.type === 'vm') row.vms++;
      else if (guest.type === 'system-container' || guest.type === 'oci-container')
        row.containers++;
      counts.set(parent.id, row);
    }
    return counts;
  });
  const countsFor = (node: Resource) => guestCounts().get(node.id) ?? { vms: 0, containers: 0 };
  const sortedNodes = createMemo(() =>
    sort.sortRows(defaultOrderedNodes(), (node, key) =>
      getHostSortValue(node, countsFor(node), key),
    ),
  );
  const nodePreview = createPlatformTablePreview({ rows: sortedNodes, limit: previewLimit });
  const toggleNodePreview = () => {
    if (nodePreview.expanded()) setSelectedNodeId(null);
    nodePreview.toggle();
  };

  // Use the same canonical history reader the workloads table uses. This
  // table draws node rows only, so it polls the infrastructure summary and
  // leaves the guest history to the workloads table below.
  const metricHistory = useWorkloadTableMetricHistory({
    enabled: () => isSparklineMode() || (hoverHistoryEnabled() && hoverHistoryRequested()),
    range: () => props.metricHistoryRange?.() ?? '1h',
    series: 'nodes',
  });

  return (
    <Show
      when={props.nodes.length > 0}
      fallback={
        <PlatformTableEmptyState
          icon={props.emptyIcon}
          title={props.emptyTitle}
          description={props.emptyDescription}
        />
      }
    >
      <Show
        when={filteredNodes().length > 0}
        fallback={
          <PlatformTableEmptyState
            icon={props.emptyIcon}
            title="No matching Proxmox VE nodes"
            description="Adjust the search to see nodes or guests in this Proxmox estate."
          />
        }
      >
        <PlatformTableShell
          title={
            <span class="inline-flex items-center gap-1.5">
              Nodes
              <Show when={inventoryCountsVisible()}>
                <span class="font-semibold tabular-nums text-base-content">
                  {formatPlatformTableIntegerValue(filteredNodes().length)}
                  <Show when={filteredNodes().length !== props.nodes.length}>
                    <span class="ml-1 text-xs font-medium text-muted">
                      of {formatPlatformTableIntegerValue(props.nodes.length)}
                    </span>
                  </Show>
                </span>
              </Show>
            </span>
          }
          actions={
            <span class="inline-flex items-center gap-2">
              <Show
                when={singleClusterName()}
                fallback={
                  <Show
                    when={
                      inventoryCountsVisible() &&
                      props.topology &&
                      !props.search?.()?.trim() &&
                      (props.topology.clusters > 0 || props.topology.standalone > 0)
                    }
                  >
                    <span class="text-[10px] font-medium text-muted">
                      <Show when={props.topology!.clusters > 0}>
                        {formatPlatformTableIntegerValue(props.topology!.clusters)}{' '}
                        {props.topology!.clusters === 1 ? 'cluster' : 'clusters'}
                      </Show>
                      <Show when={props.topology!.clusters > 0 && props.topology!.standalone > 0}>
                        {' / '}
                      </Show>
                      <Show when={props.topology!.standalone > 0}>
                        {formatPlatformTableIntegerValue(props.topology!.standalone)} standalone
                      </Show>
                    </span>
                  </Show>
                }
              >
                {/* The hidden Cluster column's value lives here, so it stays
                    visible while searching and when inventory counts are off. */}
                {(name) => (
                  <span
                    class="text-[10px] font-medium text-muted"
                    data-testid="proxmox-single-cluster-label"
                  >
                    Cluster {name()}
                  </span>
                )}
              </Show>
            </span>
          }
          footer={
            <PlatformTablePreviewFooter
              expanded={nodePreview.expanded()}
              canExpand={nodePreview.canExpand()}
              total={filteredNodes().length}
              visibleCount={nodePreview.visibleRows().length}
              noun="nodes"
              showCount={inventoryCountsVisible()}
              onToggle={toggleNodePreview}
            />
          }
          cardClass="proxmox-nodes-card"
          tableClass={`${getProxmoxHostTableMinWidthClass(layoutMode())} table-fixed text-xs`}
          colgroup={
            <colgroup>
              <For each={visibleColumns()}>
                {(column) => (
                  <col
                    style={getProxmoxHostColumnWidthStyle(
                      column.id,
                      layoutMode(),
                      visibleColumnIds(),
                    )}
                  />
                )}
              </For>
            </colgroup>
          }
          header={
            <For each={visibleColumns()}>
              {(column) => (
                <PlatformSortableTableHead kind={column.kind} sort={sort} sortKey={column.id}>
                  {(layoutMode() === 'narrow' ||
                    layoutMode() === 'phone' ||
                    layoutMode() === 'mobile') &&
                  column.id === 'memory'
                    ? 'Mem'
                    : column.label}
                </PlatformSortableTableHead>
              )}
            </For>
          }
          body={
            <PlatformWindowedRows items={nodePreview.visibleRows} estimatedRowHeight={32}>
              {(node) => {
                const name = () => nodeLabel()(node);
                const nativeNodeName = () => asTrimmedString(node.proxmox?.nodeName) ?? '';
                const visibleNodeLabel = () => {
                  if (layoutMode() !== 'narrow') return name();
                  const native = nativeNodeName();
                  if (native && !sharedNativeNames().has(native.toLowerCase())) return native;
                  return name();
                };
                const drawerNode = createMemo(() => nodeFromResource(node));
                const detailRowId = () => `proxmox-host-drawer-${node.id}`;
                const isSelected = () => selectedNodeId() === node.id;
                const toggleNodeDrawer = () =>
                  setSelectedNodeId((current) => (current === node.id ? null : node.id));
                const version = () => asTrimmedString(getResourceVersion(node));
                const cluster = () => getResourceClusterLabel(node);
                const counts = () => countsFor(node);
                const isGuestFilterSelected = () => props.guestFilterNodeId?.() === node.id;
                const showGuests = () => props.onShowGuests?.(node);
                const rowInteraction = getPlatformResourceDetailRowInteractionProps({
                  expanded: false,
                  onToggle: showGuests,
                });
                const readingState = createMemo(() => getNodeReadingState(node));
                const showReadings = () =>
                  readingState().variant === 'success' || readingState().keepReadings;
                const usesCompactMetrics = () =>
                  layoutMode() === 'narrow' ||
                  layoutMode() === 'phone' ||
                  layoutMode() === 'mobile';
                const usesCondensedIdentity = () =>
                  layoutMode() === 'narrow' || layoutMode() === 'phone';
                const uptime = () =>
                  formatNodeUptime(showReadings() ? node.uptime : undefined, usesCompactMetrics());
                const fullUptime = () =>
                  formatNodeUptime(showReadings() ? node.uptime : undefined).label;
                const metricsKey = () => buildMetricKeyForUnifiedResource(node);
                const temperature = () => node.temperature;
                const alertResourceIds = () => hostOverrideIdCandidates(node);
                const temperatureThresholds = () =>
                  alertsActivation.getMetricThresholds(
                    'node',
                    'temperature',
                    [node.proxmox?.sourceId, node.id].filter(Boolean) as string[],
                  );
                // The node's own temperature alert holds after the reading dips
                // under its trigger; the cell keeps the alert's tone and says why
                // instead of reading green beside a warning row.
                const temperatureAlert = createMemo(() => {
                  let best: Alert | undefined;
                  for (const alert of getAlertsForResource(
                    alertResourceIds(),
                    activeAlerts,
                    alertsEnabled(),
                  )) {
                    const type = alert.type.trim().toLowerCase();
                    if (type !== 'temperature' && type !== 'requested-temperature') continue;
                    if (!best || (best.acknowledged && !alert.acknowledged)) {
                      best = alert;
                    } else if (
                      !alert.acknowledged &&
                      best.level !== 'critical' &&
                      alert.level === 'critical'
                    ) {
                      best = alert;
                    }
                  }
                  return best;
                });
                const temperatureAlertSeverity = () => {
                  const alert = temperatureAlert();
                  if (!alert || alert.acknowledged) return null;
                  return alert.level === 'critical' ? 'critical' : 'warning';
                };
                const temperatureAlertTitle = () => {
                  const alert = temperatureAlert();
                  const presentation = alert ? getMetricAlertPresentation(alert, now()) : null;
                  return presentation
                    ? `${presentation.summary}. ${presentation.detail}`
                    : alert?.message;
                };
                const usageThresholds = (metric: 'cpu' | 'memory' | 'disk') =>
                  resolveProxmoxUsageThresholds(
                    alertsActivation.config(),
                    node,
                    metric,
                    alertResourceIds(),
                  );
                const diskThresholds = (disk: Disk) =>
                  resolveProxmoxFilesystemDiskThresholds(
                    alertsActivation.config(),
                    node,
                    alertResourceIds(),
                    disk,
                  );
                const cpuPercent = () => getPlatformTableFiniteMetric(node.cpu?.current) ?? 0;
                const hasCpuReading = () =>
                  getPlatformTableFiniteMetric(node.cpu?.current) !== undefined;
                const memoryUsed = () => getPlatformTableFiniteMetric(node.memory?.used) ?? 0;
                const memoryTotal = () => getPlatformTableFiniteMetric(node.memory?.total) ?? 0;
                const memoryPercent = () =>
                  memoryTotal() > 0
                    ? (memoryUsed() / memoryTotal()) * 100
                    : (getPlatformTableFiniteMetric(node.memory?.current) ?? 0);
                const memoryPercentOnly = () =>
                  !memoryTotal() && getPlatformTableFiniteMetric(node.memory?.current) !== undefined
                    ? getPlatformTableFiniteMetric(node.memory?.current)
                    : undefined;
                const diskPercent = createMemo(() => getEffectiveNodeDiskPercent(node));
                const diskHistoryLabel = () => {
                  const value = diskPercent();
                  return value === undefined ? undefined : formatNodeHistoryPercent(value);
                };
                const aggregateDisk = (): Disk | undefined => {
                  if (!node.disk) return undefined;
                  const { total, used, free } = node.disk;
                  // Match the canonical disk reader: measured bytes beat the
                  // redundant percentage; unavailable is never an empty disk.
                  return { total, used, free, usage: diskPercent() ?? -1 };
                };
                const historyIdentity = () => getNodeHistoryIdentity(node);
                const externalUrl = () => {
                  const shimmed = drawerNode();
                  return shimmed ? getNodeExternalUrl(shimmed) : '';
                };
                const pendingUpdates = () => drawerNode()?.pendingUpdates ?? 0;
                const pendingUpdatesAreCurrent = () => {
                  const currentNode = drawerNode();
                  return currentNode ? hasCurrentProxmoxUpdateEvidence(currentNode) : false;
                };
                const haMaintenance = () =>
                  Boolean(node.proxmox?.haMaintenance || drawerNode()?.haMaintenance);
                // The node's own alerts, the set its drawer lists, as on every
                // other host table. Matching on the node name would also tint
                // the row for any guest's alert, with nothing in it to say why.
                const nodeAlert = createMemo(() =>
                  getHostRowAlertPresentation(
                    node,
                    getAlertsForUnifiedResource(node, activeAlerts, alertsEnabled()),
                    now,
                  ),
                );
                const dotLabel = () =>
                  describeHostRowStatus(
                    {
                      variant: readingState().variant,
                      label: readingState().detail ?? readingState().label,
                    },
                    nodeAlert().reason,
                  );
                const cpuSeries = () => metricHistory.getNodeMetricSeries(historyIdentity(), 'cpu');
                const memorySeries = () =>
                  metricHistory.getNodeMetricSeries(historyIdentity(), 'memory');
                const diskSeries = () =>
                  metricHistory.getNodeMetricSeries(historyIdentity(), 'disk');
                const temperatureSeries = () =>
                  metricHistory.getNodeMetricSeries(historyIdentity(), 'temperature');
                const historyLens = createRowHistoryLens({
                  enabled: hoverHistoryEnabled,
                  hasHistory: () =>
                    [cpuSeries(), memorySeries(), diskSeries(), temperatureSeries()].some(
                      hasRenderableMetricSeries,
                    ),
                  onPreview: () => setHoverHistoryRequested(true),
                });
                const showsHistory = () => isSparklineMode() || historyLens.visible();
                const historyCursorProps = () => ({
                  cursorRatio: historyLens.cursorRatio(),
                  onCursorRatioChange: historyLens.setCursorRatio,
                  showTooltip: true,
                });
                const renderColumnCell = (column: ProxmoxHostTableColumn): JSX.Element => {
                  switch (column.id) {
                    case 'node':
                      return (
                        <TableCell class={getPlatformTableCellClassForKind(column.kind)}>
                          <div
                            class={`flex min-w-0 items-center ${usesCondensedIdentity() ? 'gap-1' : 'gap-2'}`}
                          >
                            <PlatformResourceDetailToggleButton
                              expanded={isSelected()}
                              resourceLabel={name()}
                              controlsId={detailRowId()}
                              hideWhenRowTappableOnMobile={false}
                              onToggle={toggleNodeDrawer}
                            />
                            <StatusDot
                              size="sm"
                              variant={readingState().variant}
                              title={dotLabel()}
                              ariaLabel={
                                showReadings() || nodeAlert().reason ? dotLabel() : undefined
                              }
                            />
                            <div class="flex min-w-0 flex-1 items-center gap-1 sm:gap-2">
                              <div class="min-w-0 flex-1">
                                <span class="flex min-w-0 items-center gap-1.5">
                                  <ResourceNameWithWebInterfaceLink
                                    name={name()}
                                    url={externalUrl()}
                                    class={`min-w-0 ${usesCondensedIdentity() ? '[&>a]:hidden' : ''}`}
                                    nameClass="truncate font-semibold text-base-content"
                                    title={
                                      nativeNodeName() && nativeNodeName() !== name()
                                        ? `${name()} · Proxmox node ${nativeNodeName()}`
                                        : `Open ${name()} web interface`
                                    }
                                  >
                                    <PlatformHostScopeNameButton
                                      name={name()}
                                      workloadNoun="guests"
                                      controlsId="proxmox-guests-section"
                                      selected={isGuestFilterSelected()}
                                      onSelect={showGuests}
                                    >
                                      {visibleNodeLabel()}
                                    </PlatformHostScopeNameButton>
                                  </ResourceNameWithWebInterfaceLink>
                                  <PatrolWatchMark resourceId={node.id} />
                                </span>
                                <Show when={readingState().variant !== 'success'}>
                                  <span
                                    class="block text-[10px] leading-tight font-semibold text-base-content"
                                    title={readingState().detail}
                                  >
                                    {readingState().label}
                                  </span>
                                </Show>
                              </div>
                              <Show when={haMaintenance()}>
                                <span
                                  class="inline-flex shrink-0 items-center rounded bg-amber-100 px-1.5 py-0.5 text-[9px] font-medium whitespace-nowrap text-amber-800 dark:bg-amber-900/30 dark:text-amber-300"
                                  title="Proxmox HA maintenance mode is active. Node alerts are suppressed until maintenance ends in Proxmox."
                                  data-testid="proxmox-node-ha-maintenance-badge"
                                >
                                  {/* One line per row: the phone column only has room for an icon. */}
                                  <WrenchIcon class="h-3 w-3 sm:hidden" aria-hidden="true" />
                                  <span class="sr-only sm:not-sr-only">Maintenance</span>
                                </span>
                              </Show>
                            </div>
                            <Show
                              when={
                                showReadings() && pendingUpdatesAreCurrent() && pendingUpdates() > 0
                              }
                            >
                              <span
                                class={`hidden rounded px-1 py-0 text-[9px] font-medium whitespace-nowrap sm:inline-flex ${
                                  pendingUpdates() >= 10
                                    ? 'bg-orange-100 text-orange-700 dark:bg-orange-900 dark:text-orange-400'
                                    : 'bg-yellow-100 text-yellow-700 dark:bg-yellow-900/25 dark:text-yellow-400'
                                }`}
                                title={`${pendingUpdates()} pending apt update${pendingUpdates() !== 1 ? 's' : ''}`}
                              >
                                {pendingUpdates()} {pendingUpdates() === 1 ? 'update' : 'updates'}
                              </span>
                            </Show>
                          </div>
                        </TableCell>
                      );
                    case 'version':
                      return (
                        <TableCell class={getPlatformTableCellClassForKind(column.kind)}>
                          <Show when={version()} fallback={<span class="text-muted">—</span>}>
                            <span class="inline-flex items-center rounded-sm border border-border/70 bg-black/[0.04] px-1.5 py-0.5 font-mono text-[10px] text-base-content dark:border-white/10 dark:bg-white/[0.07]">
                              {version()}
                            </span>
                          </Show>
                        </TableCell>
                      );
                    case 'uptime':
                      return (
                        <TableCell
                          class={`${getPlatformTableCellClassForKind(column.kind)} tabular-nums ${
                            uptime().warn
                              ? 'text-orange-600 dark:text-orange-400'
                              : 'text-base-content'
                          }`}
                          title={usesCompactMetrics() ? fullUptime() : undefined}
                        >
                          {uptime().label}
                        </TableCell>
                      );
                    case 'cpu':
                      return (
                        <TableCell class={getPlatformTableCellClassForKind(column.kind)}>
                          <Show
                            when={showReadings() && hasCpuReading()}
                            fallback={<PlatformTableMetricFallback />}
                          >
                            <MetricBarWithHistory
                              trends={isSparklineMode()}
                              preview={historyLens.visible()}
                              bar={
                                <ResponsiveMetricCell
                                  class="w-full"
                                  value={cpuPercent()}
                                  type="cpu"
                                  resourceId={metricsKey()}
                                  isRunning
                                  showMobile={false}
                                  thresholds={usageThresholds('cpu')}
                                />
                              }
                            >
                              <MetricMiniSparkline
                                series={cpuSeries()}
                                unit="%"
                                valueLabel={formatNodeHistoryPercent(cpuPercent())}
                                title={`${name()} CPU history`}
                                {...historyCursorProps()}
                              />
                            </MetricBarWithHistory>
                          </Show>
                        </TableCell>
                      );
                    case 'memory':
                      return (
                        <TableCell class={getPlatformTableCellClassForKind(column.kind)}>
                          <Show
                            when={
                              showReadings() && (memoryTotal() > 0 || memoryPercentOnly() != null)
                            }
                            fallback={<PlatformTableMetricFallback />}
                          >
                            <MetricBarWithHistory
                              trends={isSparklineMode()}
                              preview={historyLens.visible()}
                              bar={
                                <StackedMemoryBar
                                  used={memoryUsed()}
                                  total={memoryTotal()}
                                  unavailable={drawerNode()?.memory?.usageUnavailable === true}
                                  percentOnly={memoryPercentOnly()}
                                  formatUtilizationPercent={formatNodeBarPercent}
                                  cache={drawerNode()?.memory?.cache || 0}
                                  cacheInclusiveLabel="Shown in Proxmox"
                                  swapUsed={drawerNode()?.memory?.swapUsed || 0}
                                  swapTotal={drawerNode()?.memory?.swapTotal || 0}
                                  thresholds={usageThresholds('memory')}
                                />
                              }
                            >
                              <MetricMiniSparkline
                                series={memorySeries()}
                                unit="%"
                                valueLabel={
                                  drawerNode()?.memory?.usageUnavailable
                                    ? 'N/A'
                                    : formatNodeHistoryPercent(memoryPercent())
                                }
                                title={`${name()} memory history`}
                                {...historyCursorProps()}
                              />
                            </MetricBarWithHistory>
                          </Show>
                        </TableCell>
                      );
                    case 'disk':
                      return (
                        <TableCell class={getPlatformTableCellClassForKind(column.kind)}>
                          <Show
                            when={showReadings() && (aggregateDisk() || node.agent?.disks?.length)}
                            fallback={<PlatformTableMetricFallback />}
                          >
                            <MetricBarWithHistory
                              trends={isSparklineMode()}
                              preview={historyLens.visible()}
                              bar={
                                <StackedDiskBar
                                  mode="aggregate"
                                  // Keep a consistent horizontal usage bar across single-disk
                                  // and multi-disk nodes; compact cells summarize by the fullest
                                  // disk so a nearly full mount is never averaged away.
                                  summaryStrategy={usesCompactMetrics() ? 'max' : 'total'}
                                  disks={normalizeDiskArray(node.agent?.disks)}
                                  aggregateDisk={aggregateDisk()}
                                  formatAggregatePercent={formatNodeBarPercent}
                                  thresholds={diskThresholds}
                                />
                              }
                            >
                              <MetricMiniSparkline
                                series={diskSeries()}
                                unit="%"
                                valueLabel={diskHistoryLabel()}
                                formatValue={formatNodeHistoryPercent}
                                title={`${name()} disk history`}
                                {...historyCursorProps()}
                              />
                            </MetricBarWithHistory>
                          </Show>
                        </TableCell>
                      );
                    case 'temp':
                      return (
                        <TableCell class={getPlatformTableCellClassForKind(column.kind)}>
                          <Show
                            when={
                              showReadings() &&
                              typeof temperature() === 'number' &&
                              (temperature() as number) > 0
                            }
                            fallback={<span class="text-xs text-muted">—</span>}
                          >
                            <Show
                              when={showsHistory()}
                              fallback={
                                <TemperatureGauge
                                  value={temperature() as number}
                                  thresholds={temperatureThresholds()}
                                  alertSeverity={temperatureAlertSeverity()}
                                  title={temperatureAlertTitle()}
                                />
                              }
                            >
                              <MetricMiniSparkline
                                series={temperatureSeries()}
                                valueLabel={formatTemperature(temperature())}
                                // The value keeps the gauge's threshold tone; the line
                                // colour is the temperature series identity, as in the drawer.
                                valueContent={
                                  <span
                                    class={getTemperatureTextClass(
                                      temperature(),
                                      temperatureThresholds(),
                                      'temperature',
                                      temperatureAlertSeverity(),
                                    )}
                                    title={temperatureAlertTitle()}
                                    data-temperature-sparkline-value
                                  >
                                    {formatTemperature(temperature())}
                                  </span>
                                }
                                unit={TEMPERATURE_SPARKLINE_UNIT}
                                formatValue={(value) => formatTemperature(value)}
                                title={`${name()} temperature history`}
                                {...historyCursorProps()}
                              />
                            </Show>
                          </Show>
                        </TableCell>
                      );
                    case 'vms':
                      return (
                        <TableCell class={getPlatformTableCellClassForKind(column.kind)}>
                          <span
                            class={counts().vms > 0 ? VMS_BADGE : ZERO_BADGE}
                            data-proxmox-vm-count
                          >
                            {counts().vms}
                          </span>
                        </TableCell>
                      );
                    case 'cts':
                      return (
                        <TableCell class={getPlatformTableCellClassForKind(column.kind)}>
                          <span
                            class={counts().containers > 0 ? CTS_BADGE : ZERO_BADGE}
                            data-proxmox-container-count
                          >
                            {counts().containers}
                          </span>
                        </TableCell>
                      );
                    case 'cluster':
                      return (
                        <TableCell class={getPlatformTableCellClassForKind(column.kind)}>
                          <span class="inline-flex items-center rounded-md bg-surface-alt px-2 py-0.5 text-[11px] font-medium text-base-content">
                            {cluster()}
                          </span>
                        </TableCell>
                      );
                    default:
                      column.id satisfies never;
                      return <></>;
                  }
                };

                return (
                  <>
                    <TableRow
                      class={`host-row cursor-pointer text-[11px] sm:text-xs ${
                        isSelected() ? 'bg-surface-hover' : nodeAlert().backgroundClass
                      } ${showReadings() && !readingState().lastKnown ? '' : 'opacity-60'}`}
                      data-proxmox-host-row={node.id}
                      data-workload-alert-accent={nodeAlert().accent}
                      data-summary-row-active={isGuestFilterSelected() ? 'true' : undefined}
                      data-history-lens-active={historyLens.visible() ? 'true' : undefined}
                      onClick={rowInteraction.onClick}
                      {...historyLens.handlers}
                    >
                      <For each={visibleColumns()}>{(column) => renderColumnCell(column)}</For>
                    </TableRow>
                    <Show when={isSelected() && drawerNode()}>
                      {(selectedNode) => (
                        <InlineDetailTableRow
                          cellId={detailRowId()}
                          colspan={visibleColumns().length}
                          data-inline-detail-for={node.id}
                        >
                          <NodeDrawer
                            node={selectedNode()}
                            readingState={readingState()}
                            webInterfaceUrl={externalUrl()}
                            onClose={() => setSelectedNodeId(null)}
                            alerts={getAlertsForProxmoxNode(
                              node,
                              activeAlerts,
                              alertsEnabled(),
                              alertResourceIds(),
                            )}
                            // Without the node-name match: the node's own alerts,
                            // not its guests', drive its trend cards.
                            ownAlerts={getAlertsForResource(
                              alertResourceIds(),
                              activeAlerts,
                              alertsEnabled(),
                            )}
                            disks={normalizeDiskArray(node.agent?.disks)}
                            diskThresholds={diskThresholds}
                            temperatureThresholds={temperatureThresholds()}
                          />
                        </InlineDetailTableRow>
                      )}
                    </Show>
                  </>
                );
              }}
            </PlatformWindowedRows>
          }
        />
      </Show>
    </Show>
  );
};

export default ProxmoxNodesTable;
