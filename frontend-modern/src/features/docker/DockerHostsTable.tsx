import WifiOffIcon from 'lucide-solid/icons/wifi-off';
import { getResourceStaleness } from '@/features/platformPage/resourceStaleness';
import { PatrolWatchMark } from '@/features/patrol/PatrolWatchMark';
import { Show, createMemo, createSignal, type Component, type JSX } from 'solid-js';
import { InlineDetailTableRow } from '@/components/shared/InlineDetailTableRow';
import { ResourceNameWithWebInterfaceLink } from '@/components/shared/WebInterfaceLink';
import { StatusDot } from '@/components/shared/StatusDot';
import { DockerHostDrawer } from './DockerHostDrawer';
import {
  DockerRowHistoryMetric,
  createDockerRowHistory,
  dockerHostHistoryTarget,
  type DockerHistoryLens,
} from './dockerRowHistoryLens';
import { ResponsiveMetricCell } from '@/components/shared/responsive';
import { StackedMemoryBar } from '@/components/Workloads/StackedMemoryBar';
import { StackedDiskBar } from '@/components/Workloads/StackedDiskBar';
import { TableCell, TableRow } from '@/components/shared/Table';
import { getSimpleStatusIndicator } from '@/utils/status';
import { getAlertsForUnifiedResource } from '@/utils/alerts';
import {
  createHostOpenAlertCheck,
  describeHostRowStatus,
  getHostOpenTemperatureAlertSeverity,
  getHostRowAlertPresentation,
} from '@/features/platformPage/hostRowAlerts';
import { useWebSocket } from '@/contexts/appRuntime';
import { useAlertsActivation } from '@/stores/alertsActivation';
import { resolveHostFilesystemDiskThresholds } from '@/utils/resourceThresholds';
import { hostOverrideIdCandidates } from '@/features/alerts/alertOverridesModel';
import { asTrimmedString } from '@/utils/stringUtils';
import { getFullestDiskPercent } from '@/utils/filesystemByteUsage';
import { normalizeDiskArray } from '@/utils/format';
import { buildMetricKeyForUnifiedResource } from '@/utils/metricsKeys';
import { useRelativeTimeNow } from '@/utils/relativeTimeClock';
import {
  PlatformWindowedRows,
  PLATFORM_HEALTH_FILTER_OPTIONS,
  PlatformSortableTableHead,
  PlatformResponsiveTableLabel,
  PlatformTableMetricFallback,
  PlatformTableEmptyState,
  PlatformTableTemperatureValue,
  PlatformTableShell,
  PlatformTableToolbar,
  createPlatformTableFilterState,
  createPlatformTableSortState,
  formatPlatformTableUptimeValue,
  getPlatformTableFiniteMetric,
  getPlatformTableCellClassForKind,
  type PlatformTableSortValue,
  withPlatformStatusCounts,
} from '@/features/platformPage/sharedPlatformPage';
import {
  PlatformResourceDetailToggleButton,
  getPlatformResourceDetailRowInteractionProps,
} from '@/features/platformPage/PlatformResourceDetailTableRow';
import { PlatformHostScopeNameButton } from '@/features/platformPage/PlatformHostScope';
import type { Disk } from '@/types/api';
import type { Resource } from '@/types/resource';
import {
  applyDockerSourceFreshness,
  dockerResourceStatusTriad,
  getDockerHostSystemBadge,
  getDockerStaleNotice,
  hasDockerSwarmEvidence,
  isDockerCollectionErrorNotice,
  resolveDockerStaleNoticeAt,
  type DockerResourceStatusFilter,
  type DockerStaleNotice,
} from './dockerPageModel';
import {
  DockerHostQualifier,
  getDockerHostRowName,
  useDockerHostIdentities,
} from './dockerHostIdentity';
import {
  DockerStaleDataCue,
  DockerStaleSourcesBanner,
  useDockerResourceFilter,
} from './DockerNativeTableShared';

// Docker / Podman hosts are container hosts, not generic Pulse Agents.
// The operator columns that matter are runtime version, container count,
// and Swarm role, alongside the
// usual CPU / Memory / Disk / Uptime / Temperature from the agent
// telemetry. The generic infrastructure table renders the metrics fine
// but omits the runtime context that distinguishes a Docker host from
// any other agent. This bespoke table reuses canonical shared
// primitives and surfaces the Docker-native columns.

const percentFromMetric = (metric: Resource['cpu'] | undefined): number | undefined =>
  getPlatformTableFiniteMetric(metric?.current);

const memoryTotalFor = (host: Resource): number =>
  getPlatformTableFiniteMetric(host.memory?.total) ??
  getPlatformTableFiniteMetric(host.agent?.memory?.total) ??
  getPlatformTableFiniteMetric(host.docker?.memory?.total) ??
  0;

const memoryUsedFor = (host: Resource): number =>
  getPlatformTableFiniteMetric(host.memory?.used) ??
  getPlatformTableFiniteMetric(host.agent?.memory?.used) ??
  getPlatformTableFiniteMetric(host.docker?.memory?.used) ??
  0;

const memoryPercentOnlyFor = (host: Resource): number | undefined => {
  if (memoryTotalFor(host) > 0) return undefined;
  return (
    getPlatformTableFiniteMetric(host.memory?.current) ??
    getPlatformTableFiniteMetric(host.agent?.memory?.usage) ??
    getPlatformTableFiniteMetric(host.docker?.memory?.usage)
  );
};

const memoryUnavailableFor = (host: Resource): boolean =>
  !host.memory &&
  (host.agent?.memory?.usageUnavailable === true || host.docker?.memory?.usageUnavailable === true);

// Host telemetry the Docker agent reports beyond the typed Resource docker
// block. One cast site shared by the row renderer and the sort accessor.
type DockerHostDockerMeta = NonNullable<Resource['docker']> & {
  runtime?: string;
  runtimeVersion?: string;
  containerCount?: number;
  uptimeSeconds?: number;
  temperature?: number;
  swarm?: { nodeRole?: string };
};

const dockerHostMeta = (host: Resource): DockerHostDockerMeta | undefined =>
  host.docker as DockerHostDockerMeta | undefined;

const aggregateDiskFor = (host: Resource): Disk | undefined => {
  if (!host.disk) return undefined;
  const total = getPlatformTableFiniteMetric(host.disk.total) ?? 0;
  const used = getPlatformTableFiniteMetric(host.disk.used) ?? 0;
  const free =
    getPlatformTableFiniteMetric(host.disk.free) ?? (total > 0 ? Math.max(0, total - used) : 0);
  const usage =
    total > 0 && used > 0
      ? (used / total) * 100
      : (getPlatformTableFiniteMetric(host.disk.current) ?? 0);
  if (total <= 0 && usage <= 0) return undefined;
  return { total, used, free, usage };
};

const DOCKER_HOST_SORT_KEYS = [
  'host',
  'system',
  'version',
  'containers',
  'cpu',
  'memory',
  'disk',
  'uptime',
  'temp',
  'swarm',
] as const;

type DockerHostSortKey = (typeof DOCKER_HOST_SORT_KEYS)[number];

const getDockerHostSortValue = (host: Resource, key: DockerHostSortKey): PlatformTableSortValue => {
  switch (key) {
    case 'host':
      return asTrimmedString(host.name) || host.id;
    case 'system':
      return getDockerHostSystemBadge(host)?.label ?? null;
    case 'version':
      return asTrimmedString(dockerHostMeta(host)?.runtimeVersion) || null;
    case 'containers':
      return dockerHostMeta(host)?.containerCount ?? null;
    case 'cpu':
      return percentFromMetric(host.cpu) ?? null;
    case 'memory': {
      if (memoryUnavailableFor(host)) return null;
      const total = memoryTotalFor(host);
      if (total > 0) return (memoryUsedFor(host) / total) * 100;
      return memoryPercentOnlyFor(host) ?? null;
    }
    case 'disk':
      // The cell shows the fullest disk, so the order has to follow it.
      return (
        getFullestDiskPercent(normalizeDiskArray(host.agent?.disks)) ??
        aggregateDiskFor(host)?.usage ??
        null
      );
    case 'uptime':
      return host.uptime ?? dockerHostMeta(host)?.uptimeSeconds ?? null;
    case 'temp': {
      const temp = host.temperature ?? dockerHostMeta(host)?.temperature;
      return typeof temp === 'number' && Number.isFinite(temp) && temp > 0 ? temp : null;
    }
    case 'swarm': {
      if (!hasDockerSwarmEvidence(host)) return null;
      return asTrimmedString(dockerHostMeta(host)?.swarm?.nodeRole) || null;
    }
    default:
      key satisfies never;
      return null;
  }
};

/** Which hosts' figures are old. Docker's overview shows it with its other notices. */
export const DockerHostsStaleBanner: Component<{ hosts: readonly Resource[] }> = (props) => (
  <DockerStaleSourcesBanner
    resources={props.hosts}
    collectionHeading="Some Docker host collections failed."
    heading="Some Docker host readings are stale."
    body="Host metrics, uptime, and container counts reflect the last successful Docker report, not current conditions."
    affectedNoun={['Docker host', 'Docker hosts']}
    testId="docker-hosts-stale-banner"
    collectionTestId="docker-hosts-collection-error-banner"
  />
);

const DockerHostStaleUptimeCueContent: Component<{
  isCollectionError: boolean;
  age: string | null;
  detail: string;
  fallbackLabel?: string;
}> = (props) => {
  const srText = () =>
    props.isCollectionError
      ? props.age
        ? `Docker collection error, no report for ${props.age}`
        : 'Docker collection error'
      : props.age
        ? `No report for ${props.age}`
        : (props.fallbackLabel ?? 'Readings stale');
  return (
    <span
      class="inline-flex items-center justify-end gap-1 font-medium text-amber-700 dark:text-amber-300"
      title={props.detail}
      data-docker-host-stale
    >
      <WifiOffIcon class="h-3 w-3 shrink-0" aria-hidden="true" />
      <span aria-hidden="true">{props.age ?? '—'}</span>
      <span class="sr-only">{srText()}</span>
    </span>
  );
};

const DockerHostStaleUptimeCueLive: Component<{
  notice: DockerStaleNotice;
  fallbackLabel?: string;
}> = (props) => {
  const now = useRelativeTimeNow();
  const resolved = () => resolveDockerStaleNoticeAt(props.notice, now());
  return (
    <DockerHostStaleUptimeCueContent
      isCollectionError={resolved().kind === 'collection-error'}
      age={resolved().age}
      detail={resolved().detail}
      fallbackLabel={props.fallbackLabel}
    />
  );
};

const DockerHostStaleUptimeCue: Component<{
  notice: DockerStaleNotice;
  fallbackLabel?: string;
}> = (props) => (
  <Show
    when={typeof props.notice.lastReadingMs === 'number'}
    fallback={
      <DockerHostStaleUptimeCueContent
        isCollectionError={isDockerCollectionErrorNotice(props.notice)}
        age={props.notice.age}
        detail={props.notice.detail}
        fallbackLabel={props.fallbackLabel}
      />
    }
  >
    <DockerHostStaleUptimeCueLive notice={props.notice} fallbackLabel={props.fallbackLabel} />
  </Show>
);

export const DockerHostsTable: Component<{
  resources: Resource[];
  sourceCount?: number;
  emptyIcon: JSX.Element;
  emptyTitle: string;
  emptyDescription: string;
  title?: JSX.Element;
  actions?: JSX.Element;
  showToolbar?: boolean;
  showStaleBanner?: boolean;
  /**
   * When set, a row click narrows the page's container table to that host
   * (as on the Proxmox overview) and the chevron alone opens the host's drawer.
   */
  containerScope?: {
    sectionId: string;
    isSelected: (host: Resource) => boolean;
    onShow: (host: Resource) => void;
  };
  /** The page's History hover; without it, hovering a row keeps its bars. */
  historyLens?: DockerHistoryLens;
}> = (props) => {
  const { activeAlerts } = useWebSocket();
  const alertsActivation = useAlertsActivation();
  const alertsEnabled = alertsActivation.detectionEnabled;
  const now = useRelativeTimeNow();
  const hostIdentities = useDockerHostIdentities();
  const hasOpenAlert = createHostOpenAlertCheck(() => props.resources);
  const filterResources = useDockerResourceFilter();
  const tableState = createPlatformTableFilterState({
    resources: () => props.resources,
    initialStatus: 'all' as DockerResourceStatusFilter,
    filter: (resources, search, status) => {
      const matching = filterResources(resources, search, 'all');
      if (status === 'all') return matching;
      return matching.filter((host) => {
        const hostStatus = dockerResourceStatusTriad(host);
        return (hostStatus === 'online' && hasOpenAlert(host) ? 'degraded' : hostStatus) === status;
      });
    },
  });
  const showSwarmColumn = createMemo(() => props.resources.some(hasDockerSwarmEvidence));
  const [selectedHostId, setSelectedHostId] = createSignal<string | null>(null);
  const drawerColspan = createMemo(() => (showSwarmColumn() ? 10 : 9));
  const sort = createPlatformTableSortState({
    storageKey: 'dockerHosts',
    sortKeys: DOCKER_HOST_SORT_KEYS,
    descendingFirst: ['containers', 'cpu', 'memory', 'disk', 'uptime', 'temp'],
  });
  const hostLabel = (host: Resource) => getDockerHostRowName(host, hostIdentities()).label;
  const sortedHosts = createMemo(() => {
    const filtered = tableState.filtered();
    // Renamed hosts and hosts sharing a hostname read in the same order as
    // their container groups.
    const rows = filtered.some(
      (host) => hostIdentities().savedNameFor(host) || hostIdentities().qualifierFor(host),
    )
      ? [...filtered].sort((a, b) => hostLabel(a).localeCompare(hostLabel(b)))
      : filtered;
    return sort.sortRows(rows, (host, key) =>
      key === 'host' ? hostLabel(host) : getDockerHostSortValue(host, key),
    );
  });

  const hasFilteredSourceRows = () => (props.sourceCount ?? props.resources.length) > 0;
  // A scoping table keeps the details chevron on phones, so the host column
  // takes 38% while CPU/Mem/Disk/Uptime fit cleanly inside 100% without clipping.
  const phoneWidths = () =>
    props.containerScope
      ? { host: 'platform-table-mobile-w-38', uptime: 'platform-table-mobile-w-15' }
      : { host: 'platform-table-mobile-w-30', uptime: 'platform-table-mobile-w-20' };

  return (
    <Show
      when={props.resources.length > 0}
      fallback={
        <PlatformTableEmptyState
          icon={props.emptyIcon}
          title={hasFilteredSourceRows() ? 'No hosts match current filters' : props.emptyTitle}
          description={
            hasFilteredSourceRows()
              ? 'Adjust the shared Docker page filters to see more hosts.'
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
            searchPlaceholder="Search Docker hosts"
            searchSuggestions={tableState.searchSuggestions}
            status={tableState.status()}
            onStatusChange={tableState.setStatus}
            statusOptions={withPlatformStatusCounts(
              PLATFORM_HEALTH_FILTER_OPTIONS,
              tableState.countForStatus,
            )}
            visible={tableState.visible()}
            total={tableState.total()}
            rowNoun="hosts"
          />
        </Show>

        <Show
          when={tableState.filtered().length > 0}
          fallback={
            <PlatformTableEmptyState
              icon={props.emptyIcon}
              title="No hosts match current filters"
              description="Adjust the search or status filter to see more hosts."
            />
          }
        >
          <Show when={props.showStaleBanner !== false}>
            <DockerHostsStaleBanner hosts={tableState.filtered()} />
          </Show>
          <PlatformTableShell
            title={props.title ?? 'Docker hosts'}
            actions={props.actions}
            tableClass="min-w-full table-fixed text-xs md:min-w-[1240px]"
            header={
              <>
                {/*
                    Desktop widths balance the three bar-metric columns (CPU /
                    Memory / Disk) against the short-content columns so the
                    bars aren't squeezed by table-fixed's equal split. Mobile
                    widths keep host identity at roughly one-third while
                    reserving room for all six operational phone fields.
                  */}
                <PlatformSortableTableHead
                  kind="name"
                  sort={sort}
                  sortKey="host"
                  class={`${phoneWidths().host} md:w-[17.5%]`}
                >
                  Host
                </PlatformSortableTableHead>
                <PlatformSortableTableHead
                  kind="text"
                  sort={sort}
                  sortKey="system"
                  class="hidden md:table-cell md:w-[6.5%]"
                >
                  System
                </PlatformSortableTableHead>
                <PlatformSortableTableHead
                  kind="text"
                  sort={sort}
                  sortKey="version"
                  class="hidden md:table-cell md:w-[6%]"
                >
                  Version
                </PlatformSortableTableHead>
                <PlatformSortableTableHead
                  kind="metric-bar"
                  sort={sort}
                  sortKey="cpu"
                  class="platform-table-mobile-w-15 md:w-[12.5%]"
                >
                  CPU
                </PlatformSortableTableHead>
                <PlatformSortableTableHead
                  kind="metric-bar"
                  sort={sort}
                  sortKey="memory"
                  class="platform-table-mobile-w-15 md:w-[13.5%]"
                >
                  <span class="md:hidden">Mem</span>
                  <span class="hidden md:inline">Memory</span>
                </PlatformSortableTableHead>
                <PlatformSortableTableHead
                  kind="metric-bar"
                  sort={sort}
                  sortKey="disk"
                  class="platform-table-mobile-w-15 md:w-[13.5%]"
                >
                  Disk
                </PlatformSortableTableHead>
                <PlatformSortableTableHead
                  kind="numeric-value"
                  sort={sort}
                  sortKey="temp"
                  class="hidden md:table-cell md:w-[6%]"
                >
                  <PlatformResponsiveTableLabel compact="Temp" full="Temp" />
                </PlatformSortableTableHead>
                <PlatformSortableTableHead
                  kind="numeric-value"
                  sort={sort}
                  sortKey="uptime"
                  class={`${phoneWidths().uptime} platform-table-narrow-hidden sm:hidden md:table-cell md:w-[6%]`}
                >
                  <PlatformResponsiveTableLabel compact="Up" full="Uptime" />
                </PlatformSortableTableHead>
                <PlatformSortableTableHead
                  kind="numeric-value"
                  sort={sort}
                  sortKey="containers"
                  class="hidden md:table-cell md:w-[10%]"
                >
                  Containers
                </PlatformSortableTableHead>
                <Show when={showSwarmColumn()}>
                  <PlatformSortableTableHead
                    kind="text"
                    sort={sort}
                    sortKey="swarm"
                    class="hidden md:table-cell md:w-[8.5%]"
                  >
                    Swarm role
                  </PlatformSortableTableHead>
                </Show>
              </>
            }
            body={
              <>
                <PlatformWindowedRows items={sortedHosts} estimatedRowHeight={32}>
                  {(host) => {
                    const docker = () => dockerHostMeta(host);
                    const rowName = () => getDockerHostRowName(host, hostIdentities());
                    const name = () => rowName().label;
                    const [customUrl, setCustomUrl] = createSignal(asTrimmedString(host.customUrl));
                    const systemBadge = () => getDockerHostSystemBadge(host);
                    const version = () => asTrimmedString(docker()?.runtimeVersion) || '—';
                    const containerCount = () => docker()?.containerCount ?? 0;
                    const swarmRole = () => {
                      if (!hasDockerSwarmEvidence(host)) return '—';
                      const role = asTrimmedString(docker()?.swarm?.nodeRole);
                      return role ? role.charAt(0).toUpperCase() + role.slice(1) : '—';
                    };
                    const baseIndicator = () => getSimpleStatusIndicator(host.status);
                    const staleNotice = createMemo(() => getDockerStaleNotice(host));
                    const indicator = () => applyDockerSourceFreshness(host, baseIndicator());
                    const showInlineCue = () =>
                      Boolean(staleNotice()) && baseIndicator().variant !== 'danger';
                    const canRenderMetrics = () => baseIndicator().variant !== 'danger';
                    const metricsKey = () => buildMetricKeyForUnifiedResource(host);
                    const alertResourceIds = () => hostOverrideIdCandidates(host);
                    const cpuThresholds = () =>
                      alertsActivation.getMetricThresholds('agent', 'cpu', alertResourceIds());
                    const memoryThresholds = () =>
                      alertsActivation.getMetricThresholds('agent', 'memory', alertResourceIds());
                    const diskThresholds = () =>
                      typeof alertsActivation.config === 'function'
                        ? (disk: Disk) =>
                            resolveHostFilesystemDiskThresholds(
                              alertsActivation.config(),
                              alertResourceIds(),
                              disk,
                            )
                        : alertsActivation.getMetricThresholds('agent', 'disk', alertResourceIds());
                    const temperatureThresholds = () =>
                      alertsActivation.getMetricThresholds(
                        'node',
                        'temperature',
                        alertResourceIds(),
                      );
                    const cpuPercent = () => percentFromMetric(host.cpu);
                    const memoryUsed = () => memoryUsedFor(host);
                    const memoryTotal = () => memoryTotalFor(host);
                    const memoryPercentOnly = () => memoryPercentOnlyFor(host);
                    const hasMemoryMetric = () =>
                      memoryTotal() > 0 || memoryPercentOnly() !== undefined;
                    const aggregateDisk = () => aggregateDiskFor(host);
                    const disks = () => normalizeDiskArray(host.agent?.disks);
                    const hasDiskMetric = () =>
                      aggregateDisk() !== undefined || (disks()?.length ?? 0) > 0;
                    const detailRowId = () => `docker-host-drawer-${host.id}`;
                    const isSelected = () => selectedHostId() === host.id;
                    const toggleDrawer = () =>
                      setSelectedHostId((current) => (current === host.id ? null : host.id));
                    const isContainerScopeSelected = () =>
                      props.containerScope?.isSelected(host) ?? false;
                    const rowInteraction = getPlatformResourceDetailRowInteractionProps({
                      expanded: false,
                      onToggle: () =>
                        props.containerScope ? props.containerScope.onShow(host) : toggleDrawer(),
                    });
                    // The same open alerts the host's drawer lists: Docker alerts
                    // are keyed on the Docker host id and carry the hostname, so
                    // matching the row's id or display name finds none of them.
                    const hostAlerts = createMemo(() =>
                      getAlertsForUnifiedResource(host, activeAlerts, alertsEnabled()),
                    );
                    const hostAlert = createMemo(() =>
                      getHostRowAlertPresentation(host, hostAlerts(), now),
                    );
                    const temperatureAlertSeverity = () =>
                      getHostOpenTemperatureAlertSeverity(host, hostAlerts());
                    // Metrics from a host whose Docker or agent collector stopped
                    // reporting or errored are its last values, not live readings;
                    // mark the row and dim its retained metrics instead of showing
                    // them as green and current.
                    const resourceStaleness = createMemo(() => getResourceStaleness(host));
                    const staleness = createMemo(() => {
                      const notice = staleNotice();
                      if (!notice) return null;
                      return (
                        resourceStaleness() ?? {
                          age: notice.age,
                          label: notice.label,
                        }
                      );
                    });
                    const dotLabel = () => describeHostRowStatus(indicator(), hostAlert().reason);
                    const staleMetricClass = () => (staleness() ? 'opacity-50' : '');
                    const temperature = () =>
                      canRenderMetrics()
                        ? getPlatformTableFiniteMetric(host.temperature ?? docker()?.temperature)
                        : undefined;
                    const memoryPercent = () => {
                      if (memoryUnavailableFor(host)) return undefined;
                      const total = memoryTotal();
                      return total > 0 ? (memoryUsed() / total) * 100 : memoryPercentOnly();
                    };
                    const history = createDockerRowHistory({
                      lens: props.historyLens,
                      target: () => dockerHostHistoryTarget(host),
                      live: () => canRenderMetrics() && !staleNotice(),
                      metrics: ['cpu', 'memory', 'disk', 'temperature'],
                      name,
                    });
                    return (
                      <>
                        <TableRow
                          class={`host-row cursor-pointer text-[11px] sm:text-xs ${
                            isSelected() ? 'bg-surface-hover' : hostAlert().backgroundClass
                          }`}
                          data-workload-alert-accent={hostAlert().accent}
                          data-docker-host-row={host.id}
                          data-summary-row-active={isContainerScopeSelected() ? 'true' : undefined}
                          data-history-lens-active={history.visible() ? 'true' : undefined}
                          onClick={rowInteraction.onClick}
                          {...history.handlers}
                        >
                          <TableCell class={getPlatformTableCellClassForKind('name')}>
                            <div
                              class={`flex min-w-0 items-center ${props.containerScope ? 'gap-1 sm:gap-2' : 'gap-2'}`}
                            >
                              <PlatformResourceDetailToggleButton
                                expanded={isSelected()}
                                resourceLabel={name()}
                                controlsId={detailRowId()}
                                hideWhenRowTappableOnMobile={!props.containerScope}
                                onToggle={toggleDrawer}
                              />
                              <StatusDot
                                size="sm"
                                variant={indicator().variant}
                                title={dotLabel()}
                                ariaLabel={hostAlert().reason && dotLabel()}
                                ariaHidden={!hostAlert().reason}
                              />
                              <div
                                class={
                                  showInlineCue()
                                    ? 'flex min-w-0 flex-1 flex-col items-start gap-0.5'
                                    : 'flex min-w-0 flex-1 items-center gap-1.5'
                                }
                              >
                                <div class="flex min-w-0 max-w-full items-center gap-1.5">
                                  <ResourceNameWithWebInterfaceLink
                                    name={name()}
                                    url={customUrl()}
                                    class="min-w-0"
                                    nameClass="truncate font-semibold text-base-content"
                                  >
                                    <Show when={props.containerScope} fallback={rowName().name}>
                                      {(scope) => (
                                        <PlatformHostScopeNameButton
                                          name={name()}
                                          workloadNoun="containers"
                                          controlsId={scope().sectionId}
                                          selected={isContainerScopeSelected()}
                                          onSelect={() => scope().onShow(host)}
                                        >
                                          {rowName().name}
                                        </PlatformHostScopeNameButton>
                                      )}
                                    </Show>
                                  </ResourceNameWithWebInterfaceLink>
                                  <DockerHostQualifier value={rowName().qualifier} />
                                  <PatrolWatchMark resourceId={host.id} />
                                </div>
                                <Show when={showInlineCue()}>
                                  <DockerStaleDataCue notice={staleNotice()} scope="host" />
                                </Show>
                              </div>
                            </div>
                          </TableCell>
                          <TableCell
                            class={`${getPlatformTableCellClassForKind('text')} hidden text-base-content md:table-cell`}
                          >
                            <Show when={systemBadge()} fallback={<span class="text-muted">—</span>}>
                              {(badge) => (
                                <span
                                  class={badge().classes}
                                  title={badge().title ?? badge().label}
                                >
                                  {badge().label}
                                </span>
                              )}
                            </Show>
                          </TableCell>
                          <TableCell
                            class={`${getPlatformTableCellClassForKind('text')} hidden font-mono text-[11px] text-base-content md:table-cell`}
                          >
                            {version()}
                          </TableCell>
                          <TableCell
                            class={`${getPlatformTableCellClassForKind('metric-bar')} ${staleMetricClass()}`}
                          >
                            <DockerRowHistoryMetric
                              history={history}
                              metric="cpu"
                              value={cpuPercent()}
                            >
                              <ResponsiveMetricCell
                                class="w-full"
                                value={cpuPercent() ?? 0}
                                type="cpu"
                                resourceId={metricsKey()}
                                isRunning={canRenderMetrics() && cpuPercent() !== undefined}
                                showMobile={false}
                                thresholds={cpuThresholds()}
                              />
                            </DockerRowHistoryMetric>
                          </TableCell>
                          <TableCell
                            class={`${getPlatformTableCellClassForKind('metric-bar')} ${staleMetricClass()}`}
                          >
                            <Show
                              when={canRenderMetrics() && hasMemoryMetric()}
                              fallback={<PlatformTableMetricFallback />}
                            >
                              <DockerRowHistoryMetric
                                history={history}
                                metric="memory"
                                value={memoryPercent()}
                              >
                                <StackedMemoryBar
                                  used={memoryUsed()}
                                  total={memoryTotal()}
                                  unavailable={memoryUnavailableFor(host)}
                                  percentOnly={memoryPercentOnly()}
                                  thresholds={memoryThresholds()}
                                />
                              </DockerRowHistoryMetric>
                            </Show>
                          </TableCell>
                          <TableCell
                            class={`${getPlatformTableCellClassForKind('metric-bar')} ${staleMetricClass()}`}
                          >
                            <Show
                              when={canRenderMetrics() && hasDiskMetric()}
                              fallback={<PlatformTableMetricFallback />}
                            >
                              <DockerRowHistoryMetric
                                history={history}
                                metric="disk"
                                value={aggregateDisk()?.usage}
                                label={(disks()?.length ?? 0) > 1 ? 'combined disk' : undefined}
                              >
                                <StackedDiskBar
                                  mode={(disks()?.length ?? 0) > 1 ? 'vertical-bars' : undefined}
                                  disks={disks()}
                                  aggregateDisk={aggregateDisk()}
                                  thresholds={diskThresholds()}
                                />
                              </DockerRowHistoryMetric>
                            </Show>
                          </TableCell>
                          <TableCell
                            class={`${getPlatformTableCellClassForKind('numeric-value')} hidden text-base-content md:table-cell`}
                          >
                            <DockerRowHistoryMetric
                              history={history}
                              metric="temperature"
                              value={temperature()}
                            >
                              <span class={staleMetricClass()}>
                                <PlatformTableTemperatureValue
                                  value={temperature()}
                                  thresholds={
                                    staleNotice() || !canRenderMetrics()
                                      ? undefined
                                      : temperatureThresholds()
                                  }
                                  alertSeverity={
                                    staleNotice() || !canRenderMetrics()
                                      ? null
                                      : temperatureAlertSeverity()
                                  }
                                />
                              </span>
                            </DockerRowHistoryMetric>
                          </TableCell>
                          <TableCell
                            class={`${getPlatformTableCellClassForKind('numeric-value')} platform-table-narrow-hidden text-base-content sm:hidden md:table-cell`}
                          >
                            <Show
                              when={staleNotice()}
                              fallback={formatPlatformTableUptimeValue(
                                host.uptime ?? docker()?.uptimeSeconds,
                              )}
                            >
                              {(notice) => (
                                <DockerHostStaleUptimeCue
                                  notice={notice()}
                                  fallbackLabel={resourceStaleness()?.label}
                                />
                              )}
                            </Show>
                          </TableCell>
                          <TableCell
                            class={`${getPlatformTableCellClassForKind('numeric-value')} hidden text-base-content tabular-nums md:table-cell`}
                          >
                            {containerCount()}
                          </TableCell>
                          <Show when={showSwarmColumn()}>
                            <TableCell
                              class={`${getPlatformTableCellClassForKind('text')} hidden text-base-content md:table-cell`}
                            >
                              {swarmRole()}
                            </TableCell>
                          </Show>
                        </TableRow>
                        <Show when={isSelected()}>
                          <InlineDetailTableRow
                            cellId={detailRowId()}
                            colspan={drawerColspan()}
                            data-inline-docker-host-detail-for={host.id}
                          >
                            <DockerHostDrawer
                              host={host}
                              onClose={() => setSelectedHostId(null)}
                              customUrl={customUrl()}
                              onCustomUrlChange={setCustomUrl}
                            />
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

export default DockerHostsTable;
