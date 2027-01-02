import { Show, createMemo, type Component, type JSX } from 'solid-js';
import { StatusDot } from '@/components/shared/StatusDot';
import { StatusIndicatorBadge } from '@/components/shared/StatusIndicatorBadge';
import { TableCell, TableRow } from '@/components/shared/Table';
import { ResourceNameWithWebInterfaceLink } from '@/components/shared/WebInterfaceLink';
import { asTrimmedString } from '@/utils/stringUtils';
import { getAlertsForUnifiedResource } from '@/utils/alerts';
import { getResourceSourceHealth } from '@/utils/resourceSourceHealth';
import { useRelativeTimeNow } from '@/utils/relativeTimeClock';
import { getCompactAlertReason } from '@/features/alerts/metricAlertPresentation';
import { getResourceHealthIssuePresentation } from '@/components/Infrastructure/resourceHealthPresentation';
import { useWebSocket } from '@/contexts/appRuntime';
import { useAlertsActivation } from '@/stores/alertsActivation';
import {
  PlatformWindowedRows,
  PlatformSortableTableHead,
  PlatformTableMetricFallback,
  PlatformTableShell,
  PlatformResponsiveTableLabel,
  createPlatformTableFilterState,
  createPlatformTableSortState,
  formatPlatformTableBytesValue,
  formatPlatformTableTextValue,
  formatPlatformTableUptimeValue,
  getPlatformTableFiniteMetric,
  getPlatformTableCellClassForKind,
  type PlatformTableSortValue,
} from '@/features/platformPage/sharedPlatformPage';
import {
  createPlatformResourceLabelResolver,
  getPlatformResourceDetailRowClass,
} from '@/features/platformPage/PlatformResourceDetailTableRow';
import {
  getPlatformInlineStateClass,
  getPlatformStatusTextToneClass,
  isPlatformAttentionVariant,
} from '@/features/platformPage/platformStatusTone';
import type { Resource } from '@/types/resource';
import {
  compareKubernetesNodes,
  filterKubernetesResources,
  getKubernetesNodeAttentionRank,
  kubernetesClusterLabel,
  mapKubernetesNodeStatus,
  type KubernetesResourceStatusFilter,
} from './kubernetesPageModel';
import {
  KubernetesCpuMemoryCells,
  KubernetesDetailRow,
  KubernetesRowLead,
  KubernetesStaleDataCue,
  KubernetesTableFrame,
  createKubernetesDetailState,
  getKubernetesMemorySortValue,
  useLiveKubernetesFreshness,
} from './KubernetesRecordDetail';

// Kubernetes nodes carry richer Kubelet/runtime metadata than a generic
// Pulse Agent — kubelet version, container runtime, roles
// (control-plane/worker), ready state, pod capacity. They're a hybrid
// row in the canonical model (the registry merges the K8s node onto
// the linked agent host), so the generic infrastructure table renders
// the agent metrics fine but omits the K8s context that matters to the
// cluster operator. This bespoke table reuses canonical shared
// primitives and surfaces the Kubelet-native columns alongside the
// canonical bar treatment (ResponsiveMetricCell / StackedMemoryBar) so
// the Overview stack reads as one consistent surface alongside the
// Docker / Proxmox / vSphere host tables.

const formatRoles = (roles: string[] | undefined): string => {
  if (!roles || roles.length === 0) return '—';
  return roles.map((role) => role.replace('node-role.kubernetes.io/', '')).join(', ');
};

const KUBERNETES_NODE_SORT_KEYS = [
  'node',
  'status',
  'cluster',
  'roles',
  'kubelet',
  'runtime',
  'cpu',
  'memory',
  'uptime',
  'capacity',
] as const;

type KubernetesNodeSortKey = (typeof KUBERNETES_NODE_SORT_KEYS)[number];

// Scalar per column that user-controlled sorting orders on. Capacity is a
// composite label (cores / bytes / pods); CPU core count is its dominant
// scalar, so that is what the column sorts by.
const getKubernetesNodeSortValue = (
  node: Resource,
  key: KubernetesNodeSortKey,
): PlatformTableSortValue => {
  switch (key) {
    case 'node':
      return asTrimmedString(node.name) || node.id;
    case 'status': {
      // Ascending puts NotReady first, then cordoned or degraded, then Ready.
      const variant = mapKubernetesNodeStatus(node).variant;
      return variant === 'danger' ? 0 : variant === 'warning' ? 1 : variant === 'success' ? 3 : 2;
    }
    case 'cluster':
      return kubernetesClusterLabel(node) || null;
    case 'roles': {
      const roles = formatRoles(node.kubernetes?.roles);
      return roles === '—' ? null : roles;
    }
    case 'kubelet':
      return asTrimmedString(node.kubernetes?.kubeletVersion) || null;
    case 'runtime':
      return asTrimmedString(node.kubernetes?.containerRuntimeVersion) || null;
    case 'cpu':
      return getPlatformTableFiniteMetric(node.cpu?.current) ?? null;
    case 'memory':
      return getKubernetesMemorySortValue(node);
    case 'uptime':
      return getPlatformTableFiniteMetric(node.uptime) ?? null;
    case 'capacity': {
      const cores = node.kubernetes?.capacityCpuCores;
      return typeof cores === 'number' && cores > 0 ? cores : null;
    }
    default:
      key satisfies never;
      return null;
  }
};

export const KubernetesNodesTable: Component<{
  resources: Resource[];
  emptyIcon: JSX.Element;
  emptyTitle: string;
  emptyDescription: string;
  title?: string;
  showToolbar?: boolean;
  showAttentionReason?: boolean;
  /** Persisted sort slot; a second instance (the Overview attention list) needs its own. */
  sortStorageKey?: string;
  /** Keeps the search and status in the address, so a link can open one node. */
  toolbar?: {
    search: () => string;
    setSearch: (value: string) => void;
    status: () => KubernetesResourceStatusFilter;
    setStatus: (value: KubernetesResourceStatusFilter) => void;
    resetFilters: () => void;
  };
}> = (props) => {
  const now = useRelativeTimeNow();
  const { activeAlerts } = useWebSocket();
  const alertsActivation = useAlertsActivation();
  const alertsEnabled = alertsActivation.detectionEnabled;
  const tableState = createPlatformTableFilterState({
    resources: () => props.resources,
    initialStatus: 'all' as KubernetesResourceStatusFilter,
    filter: filterKubernetesResources,
    externalSearch: props.toolbar?.search,
    externalStatus: props.toolbar?.status,
    onExternalSearchChange: props.toolbar?.setSearch,
    onExternalStatusChange: props.toolbar?.setStatus,
  });
  const drawer = createKubernetesDetailState('kubernetes-node-drawer');
  const resolveResourceLabel = createPlatformResourceLabelResolver(() => props.resources);
  // User-controlled sorting layered over the attention-first default: rows
  // are pre-sorted by attention (status and open alerts), then the status
  // compare, so a user sort keeps that order for ties and the table falls
  // straight back to it when the sort clears.
  const sort = createPlatformTableSortState({
    storageKey: props.sortStorageKey ?? 'kubernetesNodes',
    sortKeys: KUBERNETES_NODE_SORT_KEYS,
    descendingFirst: ['cpu', 'memory', 'uptime', 'capacity'],
  });
  const sortedRows = createMemo(() => {
    const rows = tableState.filtered();
    const enabled = alertsEnabled();
    const ranks = new Map(
      rows.map((node) => [node.id, getKubernetesNodeAttentionRank(node, activeAlerts, enabled)]),
    );
    return sort.sortRows(
      [...rows].sort(
        (a, b) => (ranks.get(a.id) ?? 2) - (ranks.get(b.id) ?? 2) || compareKubernetesNodes(a, b),
      ),
      getKubernetesNodeSortValue,
    );
  });

  return (
    <KubernetesTableFrame
      hasResources={props.resources.length > 0}
      emptyIcon={props.emptyIcon}
      emptyTitle={props.emptyTitle}
      emptyDescription={props.emptyDescription}
      showToolbar={props.showToolbar}
      rowNoun="nodes"
      tableState={{
        ...tableState,
        // One navigation: two would each keep what the other clears.
        resetFilters: () => (props.toolbar ?? tableState).resetFilters(),
      }}
    >
      <PlatformTableShell
        title={props.title ?? 'Nodes'}
        tableClass="min-w-full table-fixed text-xs md:min-w-[1100px] 2xl:min-w-[1280px]"
        header={
          <>
            {/*
                    Desktop widths: Node gets headroom for cluster-style
                    names, Runtime gets room for "containerd://1.7.20"
                    -style values, Capacity gets room for "6 cores /
                    51.0 GB / 110 pods" strings, and the short-text columns
                    (Cluster, Roles, Kubelet, Uptime) trim accordingly. Wide
                    desktop gets extra room without forcing normal desktop
                    viewports to hide Capacity behind horizontal scroll.
                    The Status badge must not clip: Degraded and NotReady
                    need about 64px and Unschedulable about 89px. Status
                    takes its md room from CPU, whose bar never shows a
                    sublabel, so every other column keeps its width and
                    Memory keeps room for its used/total sublabel.
                    Unschedulable fits from a ~800px table and from 1280px,
                    where Kubelet, Runtime and Uptime appear. bandWidth sizes
                    the tablet band for each header and for Degraded at a
                    34rem table.
                  */}
            <PlatformSortableTableHead
              kind="name"
              sort={sort}
              sortKey="node"
              class="platform-table-mobile-w-38 md:w-[20%]"
              bandWidth={30}
            >
              Node
            </PlatformSortableTableHead>
            {/*
                  Status sits beside the name, as in kubectl get nodes: the
                  dot alone made "why is this node amber" a hover. On phones
                  the dot carries the state (and names it to assistive tech),
                  so the column is desktop-only.
                */}
            <PlatformSortableTableHead
              kind="text"
              sort={sort}
              sortKey="status"
              class="platform-table-phone-hidden md:w-[10.5%]"
              bandWidth={14.6}
            >
              Status
            </PlatformSortableTableHead>
            <PlatformSortableTableHead
              kind="text"
              sort={sort}
              sortKey="cluster"
              class="platform-table-mobile-w-20 md:w-[8%]"
              bandWidth={12.1}
            >
              <PlatformResponsiveTableLabel compact="Clus" full="Cluster" />
            </PlatformSortableTableHead>
            <PlatformSortableTableHead
              kind="text"
              sort={sort}
              sortKey="roles"
              class="platform-table-phone-hidden md:w-[8%]"
              bandWidth={9.2}
            >
              <PlatformResponsiveTableLabel compact="Role" full="Roles" />
            </PlatformSortableTableHead>
            <PlatformSortableTableHead
              kind="text"
              sort={sort}
              sortKey="kubelet"
              class="hidden md:table-cell md:w-[7%]"
            >
              Kubelet
            </PlatformSortableTableHead>
            <PlatformSortableTableHead
              kind="text"
              sort={sort}
              sortKey="runtime"
              class="hidden md:table-cell md:w-[12%]"
            >
              Runtime
            </PlatformSortableTableHead>
            <PlatformSortableTableHead
              kind="metric-bar"
              sort={sort}
              sortKey="cpu"
              class="platform-table-mobile-w-20 md:w-[7.5%]"
              bandWidth={9.2}
            >
              CPU
            </PlatformSortableTableHead>
            <PlatformSortableTableHead
              kind="metric-bar"
              sort={sort}
              sortKey="memory"
              class="platform-table-mobile-w-20 md:w-[10%]"
              bandWidth={11.8}
            >
              <PlatformResponsiveTableLabel compact="Mem" full="Memory" />
            </PlatformSortableTableHead>
            <PlatformSortableTableHead
              kind="numeric-value"
              sort={sort}
              sortKey="uptime"
              class="hidden md:table-cell md:w-[6%]"
            >
              Uptime
            </PlatformSortableTableHead>
            <PlatformSortableTableHead
              kind="numeric-value"
              sort={sort}
              sortKey="capacity"
              class="platform-table-phone-hidden md:w-[16%]"
              bandWidth={13.1}
            >
              <PlatformResponsiveTableLabel compact="Cap" full="Capacity" />
            </PlatformSortableTableHead>
          </>
        }
        body={
          <>
            <PlatformWindowedRows items={sortedRows} estimatedRowHeight={32}>
              {(node) => {
                const meta = () => node.kubernetes;
                const name = () => asTrimmedString(node.name) || node.id;
                const cluster = () => kubernetesClusterLabel(node) || '—';
                const kubelet = () => formatPlatformTableTextValue(meta()?.kubeletVersion);
                const runtime = () => formatPlatformTableTextValue(meta()?.containerRuntimeVersion);
                const capacityLabel = () => {
                  const cores = meta()?.capacityCpuCores;
                  const mem = meta()?.capacityMemoryBytes;
                  const pods = meta()?.capacityPods;
                  const parts: string[] = [];
                  if (typeof cores === 'number' && cores > 0) parts.push(`${cores} cores`);
                  if (typeof mem === 'number' && mem > 0) {
                    parts.push(formatPlatformTableBytesValue(mem));
                  }
                  if (typeof pods === 'number' && pods > 0) parts.push(`${pods} pods`);
                  return parts.join(' / ') || '—';
                };
                const compactCapacityLabel = () => {
                  const cores = meta()?.capacityCpuCores;
                  if (typeof cores === 'number' && cores > 0) return `${cores} cores`;
                  return capacityLabel();
                };
                const indicator = () => mapKubernetesNodeStatus(node);
                const freshness = useLiveKubernetesFreshness(() => node);
                const hasFreshHostAgent = () =>
                  node.type === 'agent' && getResourceSourceHealth(node, 'agent') === 'connected';
                const dimRetainedMetrics = () => Boolean(freshness()) && !hasFreshHostAgent();
                const isFreshnessStatus = () => {
                  const notice = freshness();
                  return Boolean(notice) && indicator().label === notice?.label;
                };
                const statusAge = () => (isFreshnessStatus() ? freshness()?.age : undefined);
                const statusLabel = () => {
                  const age = statusAge();
                  return age ? `${indicator().label} · ${age}` : indicator().label;
                };
                const statusTitle = () => (isFreshnessStatus() ? freshness()?.detail : undefined);
                const canRenderMetrics = () => indicator().variant !== 'muted';
                const isExpanded = () => drawer.isExpanded(node);
                // The same open alerts the node's drawer lists: a node that
                // runs a Pulse agent has its alerts keyed on the agent and
                // labelled with its hostname, so matching the row's id or
                // display name finds none of them.
                const openAlerts = createMemo(() =>
                  getAlertsForUnifiedResource(node, activeAlerts, alertsEnabled()).filter(
                    (alert) => !alert.acknowledged,
                  ),
                );
                const attentionReason = createMemo(() => {
                  if (!props.showAttentionReason) return '';
                  const [first, ...others] = openAlerts();
                  if (!first) return getResourceHealthIssuePresentation(node)?.primary ?? '';
                  const reason = getCompactAlertReason(first, now);
                  return others.length ? `${reason} · +${others.length} more` : reason;
                });
                const showInlineFreshnessCue = () => {
                  const notice = freshness();
                  return Boolean(notice) && indicator().label !== notice?.label;
                };
                const nodeAlertBg = () => {
                  const first = openAlerts()[0];
                  if (!first) return '';
                  return first.level === 'critical'
                    ? 'bg-red-50 dark:bg-red-950/25'
                    : 'bg-yellow-50 dark:bg-yellow-950/25';
                };
                return (
                  <>
                    <TableRow
                      class={`${getPlatformResourceDetailRowClass(isExpanded())} text-[11px] sm:text-xs ${
                        isExpanded() ? '' : nodeAlertBg()
                      }`}
                      data-kubernetes-node-row={node.id}
                      onClick={() => drawer.toggle(node)}
                    >
                      <TableCell class={getPlatformTableCellClassForKind('name')}>
                        <KubernetesRowLead
                          resource={node}
                          drawer={drawer}
                          label={name()}
                          status={indicator()}
                          statusDot={
                            <StatusDot
                              size="sm"
                              variant={indicator().variant}
                              title={indicator().label}
                              ariaHidden
                            />
                          }
                        >
                          <div class="flex min-w-0 flex-1 flex-col">
                            <ResourceNameWithWebInterfaceLink
                              name={name()}
                              url={node.customUrl}
                              class="min-w-0"
                              nameClass={`font-semibold text-base-content ${props.showAttentionReason ? 'min-w-0 whitespace-normal break-words' : 'truncate'}`}
                            />
                            <Show when={attentionReason()}>
                              {(reason) => (
                                <span class="whitespace-normal break-words text-[11px] leading-tight text-base-content">
                                  {reason()}
                                </span>
                              )}
                            </Show>
                            <span
                              class={`platform-table-phone-only-inline text-[11px] leading-tight ${props.showAttentionReason || isFreshnessStatus() ? 'whitespace-normal break-words' : getPlatformInlineStateClass(isPlatformAttentionVariant(indicator().variant))} ${getPlatformStatusTextToneClass(indicator().variant)}`}
                              title={statusTitle()}
                              data-kubernetes-node-status-phone={indicator().variant}
                            >
                              {statusLabel()}
                            </span>
                            <KubernetesStaleDataCue
                              when={showInlineFreshnessCue()}
                              scope="node"
                              resource={node}
                              label={freshness()?.label}
                              age={freshness()?.age}
                              title={freshness()?.detail}
                            />
                          </div>
                        </KubernetesRowLead>
                      </TableCell>
                      <TableCell
                        class={`${getPlatformTableCellClassForKind('text')} platform-table-phone-hidden`}
                      >
                        <Show
                          when={indicator().variant !== 'success'}
                          fallback={<span class="text-muted">{indicator().label}</span>}
                        >
                          <StatusIndicatorBadge
                            variant={indicator().variant}
                            label={statusLabel()}
                            title={statusTitle()}
                            size="xs"
                            class={
                              isFreshnessStatus()
                                ? 'max-w-full whitespace-normal text-left leading-tight'
                                : undefined
                            }
                          />
                        </Show>
                      </TableCell>
                      <TableCell
                        class={`${getPlatformTableCellClassForKind('text')} text-base-content`}
                      >
                        {cluster()}
                      </TableCell>
                      <TableCell
                        class={`${getPlatformTableCellClassForKind('text')} platform-table-phone-hidden text-base-content`}
                      >
                        {formatRoles(meta()?.roles)}
                      </TableCell>
                      <TableCell
                        class={`${getPlatformTableCellClassForKind('text')} hidden font-mono text-[11px] text-base-content md:table-cell`}
                      >
                        {kubelet()}
                      </TableCell>
                      <TableCell
                        class={`${getPlatformTableCellClassForKind('text')} hidden font-mono text-[11px] text-base-content md:table-cell`}
                      >
                        <span class="block truncate" title={runtime()}>
                          {runtime()}
                        </span>
                      </TableCell>
                      <KubernetesCpuMemoryCells
                        resource={node}
                        canRenderMetrics={canRenderMetrics()}
                        dimmed={dimRetainedMetrics()}
                        memoryFallback={<PlatformTableMetricFallback />}
                      />
                      <TableCell
                        class={`${getPlatformTableCellClassForKind('numeric-value')} hidden text-base-content md:table-cell${dimRetainedMetrics() ? ' last-known-reading' : ''}`}
                      >
                        {formatPlatformTableUptimeValue(node.uptime)}
                      </TableCell>
                      <TableCell
                        class={`${getPlatformTableCellClassForKind('numeric-value')} platform-table-phone-hidden text-base-content tabular-nums`}
                      >
                        <span class="md:hidden">{compactCapacityLabel()}</span>
                        <span class="hidden md:inline">{capacityLabel()}</span>
                      </TableCell>
                    </TableRow>
                    <KubernetesDetailRow
                      resource={node}
                      statusIndicator={indicator()}
                      drawer={drawer}
                      colSpan={10}
                      resolveResourceLabel={resolveResourceLabel}
                    />
                  </>
                );
              }}
            </PlatformWindowedRows>
          </>
        }
      />
    </KubernetesTableFrame>
  );
};

export default KubernetesNodesTable;
