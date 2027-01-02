import { For, Show, createMemo, type Component, type JSX } from 'solid-js';
import { Button } from '@/components/shared/Button';
import { DisclosureNotice } from '@/components/shared/DisclosureNotice';
import { InlineNotice } from '@/components/shared/InlineNotice';
import { StatusDot } from '@/components/shared/StatusDot';
import { TableCell, TableHead, TableRow } from '@/components/shared/Table';
import { getSimpleStatusIndicator, type StatusIndicator } from '@/utils/status';
import { getAlertsForResource } from '@/utils/alerts';
import { getResourceIdentityAliases } from '@/utils/resourceIdentity';
import { alertTypeDisplayLabel } from '@/features/alerts/helpers';
import { useWebSocket } from '@/contexts/appRuntime';
import { useAlertsActivation } from '@/stores/alertsActivation';
import type { Alert } from '@/types/api';
import { asTrimmedString } from '@/utils/stringUtils';
import {
  PLATFORM_HEALTH_FILTER_OPTIONS,
  PlatformTableNumberValue,
  PlatformTableToolbar,
  createPlatformTableFilterState,
  filterPlatformResources,
  formatPlatformTableIntegerValue,
  formatPlatformTableUptimeValue,
  getPlatformTableCellClassForKind,
  getPlatformTableContainerLayout,
  getPlatformTableHeadClassForKind,
  getPlatformTableWeightedColumnWidthStyle,
  PlatformResponsiveTableLabel,
  type PlatformResourceStatusFilter,
  PlatformTableEmptyState,
  PlatformTableShell,
  PlatformWindowedRows,
  withPlatformStatusCounts,
} from '@/features/platformPage/sharedPlatformPage';
import { useObservedElementWidth } from '@/hooks/useObservedElementWidth';
import {
  createPlatformResourceDetailState,
  getPlatformResourceDetailRowInteractionProps,
  PlatformResourceDetailTableRow,
  PlatformResourceDetailToggleButton,
} from '@/features/platformPage/PlatformResourceDetailTableRow';
import { ensureStaleNoticeSentence } from '@/features/platformPage/resourceStaleness';
import {
  describeStaleSourceItems,
  summarizePartitionedStaleSourceItems,
  type StaleSourceItem,
} from '@/features/platformPage/staleSourceSummary';
import { useRelativeTimeNow } from '@/utils/relativeTimeClock';
import type { Resource } from '@/types/resource';
import {
  describeMailGatewayDegradation,
  getMailGatewayStaleNotice,
  hasStaleMailGatewayReadings,
} from './ProxmoxMailGatewayDrawer';

type MailGatewayAlertColumn = 'queue' | 'deferred' | 'quarantine' | 'spam' | 'virus';
const STALE_READINGS = 'Readings stale';
const NUMERIC_CELL_CLASS = getPlatformTableCellClassForKind('numeric-value') + ' text-base-content';

type PMGQuarantineLike =
  | number
  | {
      spam?: number;
      virus?: number;
      attachment?: number;
      blacklisted?: number;
    };

type PMGPayloadLike = {
  mailCountTotal?: number;
  mailStats?: {
    countIn?: number;
    countOut?: number;
    countTotal?: number;
    spamIn?: number;
    virusIn?: number;
  };
  quarantine?: PMGQuarantineLike;
  nodes?: readonly { queueStatus?: { total: number; deferred: number } }[];
};

const readPmgPayload = (resource: Resource): PMGPayloadLike | undefined => {
  const direct = resource.pmg as (Resource['pmg'] & PMGPayloadLike) | undefined;
  const fallback = (resource.platformData as { pmg?: PMGPayloadLike } | undefined)?.pmg;
  if (!direct) return fallback;
  if (!fallback) return direct;
  return {
    ...fallback,
    ...direct,
    mailStats: direct.mailStats ?? fallback.mailStats,
    quarantine: direct.quarantine ?? fallback.quarantine,
  };
};

const getMailGatewayQueue = (resource: Resource) => {
  const nodes = readPmgPayload(resource)?.nodes;
  if (!nodes?.length) {
    // Slim payloads without a node roster do not establish reading coverage.
    return {
      total: resource.pmg?.queueTotal ?? resource.pmg?.queueActive,
      deferred: resource.pmg?.queueDeferred,
      partial: false,
      coverageLabel: '',
    };
  }

  let count = 0;
  let total = 0;
  let deferred = 0;
  for (const { queueStatus } of nodes) {
    if (!queueStatus) continue;
    count++;
    total += queueStatus.total;
    deferred += queueStatus.deferred;
  }
  const partial = count > 0 && count < nodes.length;
  return {
    total: count > 0 ? total : undefined,
    deferred: count > 0 ? deferred : undefined,
    partial,
    coverageLabel:
      count === 0
        ? 'Queue not reported'
        : partial
          ? `Queue: ${count} of ${nodes.length} nodes reported`
          : '',
  };
};

// The table column is "Mail in", matching the Mail tab's "Mail in / out" row.
// Prefer mailStats.countIn when present on the unified PMG resource so the row
// agrees with its expanded drawer, falling back to mailCountTotal only for
// slim payloads that do not carry mailStats.
export const resolveMailGatewayMailIn = (resource: Resource): number | undefined => {
  const payload = readPmgPayload(resource);
  const countIn = payload?.mailStats?.countIn;
  if (typeof countIn === 'number' && Number.isFinite(countIn)) return countIn;
  const total = payload?.mailCountTotal;
  return typeof total === 'number' && Number.isFinite(total) ? total : undefined;
};

// Unified PMG resources emit `quarantine` as a category breakdown object
// ({ spam, virus, attachment, blacklisted }) while older fixtures may pass a
// pre-summed number. Resolve both into the total quarantined item count so the
// row matches the Quarantine card in the drawer.
export const resolveMailGatewayQuarantineTotal = (resource: Resource): number | undefined => {
  const quarantine = readPmgPayload(resource)?.quarantine;
  if (typeof quarantine === 'number') {
    return Number.isFinite(quarantine) ? quarantine : undefined;
  }
  if (!quarantine || typeof quarantine !== 'object') return undefined;
  const values = [
    quarantine.spam,
    quarantine.virus,
    quarantine.attachment,
    quarantine.blacklisted,
  ].filter((value): value is number => typeof value === 'number' && Number.isFinite(value));
  if (values.length === 0) return undefined;
  return values.reduce((sum, value) => sum + value, 0);
};

// Each mail gateway alert is about one number in the row, so that number
// carries it: coloured, with the alert on hover and for screen readers.
// Affected rows also name their state, including when no metric has a column
// of its own (such as offline).
export const mailGatewayAlertColumn = (type: string | undefined): MailGatewayAlertColumn | null => {
  const normalized = (type ?? '').toLowerCase();
  if (normalized === 'queue-deferred') return 'deferred';
  if (
    normalized === 'queue-total' ||
    normalized === 'queue-depth' ||
    normalized === 'queue' ||
    normalized === 'queue-hold' ||
    normalized === 'message-age'
  ) {
    return 'queue';
  }
  if (normalized.startsWith('quarantine-')) return 'quarantine';
  // The Spam and Virus columns count inbound mail, so only the inbound
  // anomalies (anomaly-spamIn, anomaly-virusIn in internal/alerts/pmg.go) mark
  // them. Outbound anomalies have no column and stay on the dot and drawer.
  if (normalized === 'anomaly-spamin') return 'spam';
  if (normalized === 'anomaly-virusin') return 'virus';
  return null;
};

const AlertedMetric: Component<{
  alerts: Alert[];
  column: MailGatewayAlertColumn;
  children: JSX.Element;
}> = (props) => (
  <Show when={props.alerts.length > 0} fallback={props.children}>
    <span
      class={`font-semibold ${
        props.alerts.some((alert) => alert.level === 'critical')
          ? 'text-red-700 dark:text-red-300'
          : 'text-amber-700 dark:text-amber-300'
      }`}
      title={props.alerts.map((alert) => alert.message).join('\n')}
      data-mail-gateway-alert-column={props.column}
    >
      {props.children}
      <span class="sr-only">
        {`. ${props.alerts.map((alert) => `${alertTypeDisplayLabel(alert.type)}: ${alert.message}`).join('. ')}`}
      </span>
    </span>
  </Show>
);

type MailGatewayPhoneColumn = 'instance' | 'uptime' | 'mail' | 'queue' | 'deferred';

export type MailGatewayColumn =
  MailGatewayPhoneColumn | 'nodes' | 'version' | 'spam' | 'virus' | 'quarantine';

// Phones carry five tracks. With node count as a sixth, gateway names that
// share a prefix ("mail-gateway-eu", "mail-gateway-us") truncated to the same
// text; the count stays in the row expansion.
export const MAIL_GATEWAY_PHONE_COLUMNS: readonly MailGatewayPhoneColumn[] = [
  'instance',
  'uptime',
  'mail',
  'queue',
  'deferred',
];

export const MAIL_GATEWAY_PHONE_COLUMN_WIDTHS: Readonly<Record<MailGatewayPhoneColumn, number>> = {
  instance: 40,
  uptime: 15,
  mail: 15,
  queue: 15,
  deferred: 15,
};

// Above the phone projection every visible column takes a weighted share of
// the row. Sizing only the always-on columns left Version, Spam, Virus, and
// Quarantine to split the remainder, which clipped their values to a single
// digit on a full-width desktop table.
export const MAIL_GATEWAY_COLUMN_WEIGHTS: Readonly<Record<MailGatewayColumn, number>> = {
  instance: 24,
  version: 11,
  nodes: 10,
  uptime: 12,
  mail: 12,
  spam: 10,
  virus: 10,
  quarantine: 14,
  queue: 12,
  deferred: 13,
};

// Proxmox Mail Gateway instances are mail-flow / quarantine appliances.
// The generic infrastructure table renders dashes for Disk I/O / Uptime
// / Temperature (PMG only exposes uptime, which we project now) and
// omits the queue / spam / virus / quarantine counts that are the
// operator columns. This bespoke table reuses canonical shared
// primitives and surfaces those PMG-native columns.

// Names the affected Mail Gateways and the age of each one's last PMG reading,
// so operators see at a glance which gateway failed or went quiet without
// scanning or hovering rows. Ticks on the shared relative clock;
// aria-live="off" prevents the outer role="status" notice from re-announcing.
const MailGatewayFreshnessNotice = (props: {
  items: readonly StaleSourceItem[];
  'data-testid': string;
  headline: string;
  children: JSX.Element;
}) => {
  const now = useRelativeTimeNow();
  const detail = () =>
    describeStaleSourceItems(props.items, now(), {
      sourceLabel: 'Mail Gateway',
      moreNoun: ['more gateway', 'more gateways'],
    });

  return (
    <Show when={props.items.length > 0}>
      <DisclosureNotice
        tone="warning"
        role="status"
        data-testid={props['data-testid']}
        headline={props.headline}
      >
        {props.children}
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

export const ProxmoxMailGatewayTable: Component<{
  resources: Resource[];
  emptyTitle: string;
  emptyDescription: string;
}> = (props) => {
  // A gateway the provider reports online can still be failing its job (mail
  // held in the queue past the configured age, a backlog). Its open alerts
  // decide the row's state, the status filter counts and the reason shown
  // under its name, so "is mail flowing" is answered here, not only on Alerts.
  const { activeAlerts } = useWebSocket();
  const alertsActivation = useAlertsActivation();
  // Alerts are keyed by the PMG instance id while the row carries the unified
  // id, so match across the resource's identity aliases (alerts contract).
  // There is deliberately no node-name fallback: PMG node alerts carry node
  // names, and matching on them could pin one gateway's alert on another.
  const alertIdsFor = (resource: Resource): string[] => [
    resource.id,
    ...getResourceIdentityAliases(resource),
  ];
  // One scan of the active-alert map per gateway, shared by the filter, the
  // status counts and the row. The drawer lists the same alerts through the
  // canonical resource matcher (PMG alerts carry the instance id, which is
  // the resource's metrics target).
  const openAlertsById = createMemo(() => {
    const byId = new Map<string, Alert[]>();
    for (const resource of props.resources) {
      byId.set(
        resource.id,
        getAlertsForResource(
          alertIdsFor(resource),
          activeAlerts,
          alertsActivation.detectionEnabled(),
        )
          .filter((alert) => !alert.acknowledged)
          .sort((a, b) => Number(b.level === 'critical') - Number(a.level === 'critical')),
      );
    }
    return byId;
  });
  const openAlertsFor = (resource: Resource): Alert[] => openAlertsById().get(resource.id) ?? [];
  // Filtering keeps the provider's buckets: an alerted, reachable gateway
  // or a gateway with stale readings counts under Attention. Offline stays offline.
  const effectiveStatus = (resource: Resource): string | undefined => {
    if (!hasStaleMailGatewayReadings(resource) && openAlertsFor(resource).length === 0)
      return resource.status;
    return getSimpleStatusIndicator(resource.status).variant === 'danger'
      ? resource.status
      : 'warning';
  };
  const mailGatewayStaleSearchTerms = (resource: Resource): readonly (string | undefined)[] => {
    const staleNotice = getMailGatewayStaleNotice(resource);
    if (!staleNotice) return [];
    return ['readings stale stale data', staleNotice.badge, staleNotice.detail, staleNotice.error];
  };
  const tableState = createPlatformTableFilterState({
    resources: () => props.resources,
    initialStatus: 'all' as PlatformResourceStatusFilter,
    filter: (resources, search, status) =>
      filterPlatformResources(
        resources,
        search,
        status,
        effectiveStatus,
        mailGatewayStaleSearchTerms,
      ),
  });
  const hasStaleDisplayedInstances = createMemo(() =>
    tableState.filtered().some(hasStaleMailGatewayReadings),
  );
  const readStaleNow = createMemo<() => number | undefined>(() =>
    hasStaleDisplayedInstances() ? useRelativeTimeNow() : () => undefined,
  );
  // Explicit PMG poll failures and silent polls get separate notices: the
  // first needs the connection checked in Settings, the second does not.
  // Same-named gateways are told apart by their PMG host.
  const displayedFreshness = createMemo(() => {
    if (!hasStaleDisplayedInstances())
      return { collectionError: [] as StaleSourceItem[], stale: [] as StaleSourceItem[] };
    const failedConnections = new Set<string>();
    const summary = summarizePartitionedStaleSourceItems(
      tableState.filtered(),
      'pmg',
      (gateway) => {
        const notice = getMailGatewayStaleNotice(gateway);
        if (notice?.connectionFailed) failedConnections.add(gateway.id);
        return notice?.kind ?? null;
      },
      (gateway) => gateway.pmg?.hostname,
    );
    // Do not date a reading using the failed connection attempt or a
    // resource-wide health age. The other gateway ages remain useful.
    return {
      ...summary,
      collectionError: summary.collectionError.map((item) =>
        failedConnections.has(item.id) ? { ...item, lastReadingMs: null, reportedAge: null } : item,
      ),
    };
  });
  const detail = createPlatformResourceDetailState({ idPrefix: 'proxmox-mail-gateway-detail' });
  const observedWidth = useObservedElementWidth();
  const layout = createMemo(() =>
    getPlatformTableContainerLayout(observedWidth.width() ?? 1920, [520, 720, 960, 1200]),
  );
  // Uptime and mail-flow counters remain in the phone projection; node count
  // moves into the existing instance detail expansion on phones.
  const showNodes = createMemo(() => layout() !== 'compact');
  const showOperational = createMemo(() => showNodes() && layout() !== 'basic');
  const showVersion = createMemo(() => layout() === 'full');
  const showVirus = createMemo(() => showVersion() || layout() === 'expanded');
  const visibleColumns = createMemo<readonly MailGatewayColumn[]>(() => {
    if (layout() === 'compact') return MAIL_GATEWAY_PHONE_COLUMNS;
    const columns: MailGatewayColumn[] = ['instance'];
    if (showVersion()) columns.push('version');
    if (showNodes()) columns.push('nodes');
    columns.push('uptime', 'mail');
    if (showOperational()) columns.push('spam');
    if (showVirus()) columns.push('virus');
    if (showOperational()) columns.push('quarantine');
    columns.push('queue', 'deferred');
    return columns;
  });
  const visibleColumnCount = createMemo(() => visibleColumns().length);
  const columnWidthStyle = (column: MailGatewayColumn) => {
    if (layout() !== 'compact') {
      return getPlatformTableWeightedColumnWidthStyle(
        column,
        MAIL_GATEWAY_COLUMN_WEIGHTS,
        visibleColumns(),
      );
    }
    const phoneWidths: Partial<Record<MailGatewayColumn, number>> =
      MAIL_GATEWAY_PHONE_COLUMN_WIDTHS;
    return { width: `${phoneWidths[column] ?? 0}%` };
  };

  return (
    <Show
      when={props.resources.length > 0}
      fallback={
        <PlatformTableEmptyState title={props.emptyTitle} description={props.emptyDescription} />
      }
    >
      <div ref={observedWidth.setElement} class="space-y-3" data-proxmox-mail-layout={layout()}>
        <PlatformTableToolbar
          search={tableState.search}
          onSearchChange={tableState.setSearch}
          searchPlaceholder="Search Mail Gateways"
          searchSuggestions={tableState.searchSuggestions}
          status={tableState.status()}
          onStatusChange={tableState.setStatus}
          statusOptions={withPlatformStatusCounts(
            PLATFORM_HEALTH_FILTER_OPTIONS,
            tableState.countForStatus,
          )}
          visible={tableState.visible()}
          total={tableState.total()}
          rowNoun="instances"
          hasActiveFilters={tableState.hasActiveFilters()}
          onResetFilters={tableState.resetFilters}
        />

        <Show
          when={tableState.filtered().length > 0}
          fallback={
            <PlatformTableEmptyState
              title="No instances match current filters"
              description="Adjust the search or status filter to see more instances."
              actions={
                <Button variant="secondary" size="sm" onClick={tableState.resetFilters}>
                  Reset filters
                </Button>
              }
            />
          }
        >
          <MailGatewayFreshnessNotice
            items={displayedFreshness().collectionError}
            data-testid="proxmox-mail-gateway-collection-notice"
            headline="Some Mail Gateway collections failed."
          >
            <span>
              Affected uptime, mail-flow, quarantine, and queue figures may be missing or out of
              date. Check the affected Mail Gateway connections in Settings.
            </span>
          </MailGatewayFreshnessNotice>
          <MailGatewayFreshnessNotice
            items={displayedFreshness().stale}
            data-testid="proxmox-mail-gateway-stale-notice"
            headline="Some Mail Gateway readings are stale."
          >
            <span>
              Affected uptime, mail-flow, quarantine, and queue figures reflect the last successful
              Mail Gateway poll, not current conditions.
            </span>
          </MailGatewayFreshnessNotice>
          <PlatformTableShell
            tableClass="min-w-0 table-fixed text-xs"
            colgroup={
              <colgroup>
                <For each={visibleColumns()}>
                  {(column) => (
                    <col style={columnWidthStyle(column)} data-proxmox-mail-column={column} />
                  )}
                </For>
              </colgroup>
            }
            header={
              <>
                <TableHead
                  class={`${getPlatformTableHeadClassForKind('name')} platform-table-mobile-w-30`}
                >
                  Instance
                </TableHead>
                <Show when={showVersion()}>
                  <TableHead class={getPlatformTableHeadClassForKind('text')}>Version</TableHead>
                </Show>
                <Show when={showNodes()}>
                  <TableHead
                    class={`${getPlatformTableHeadClassForKind('numeric-value')} platform-table-mobile-w-15`}
                  >
                    Nodes
                  </TableHead>
                </Show>
                <TableHead
                  class={`${getPlatformTableHeadClassForKind('numeric-value')} platform-table-mobile-w-15`}
                >
                  Uptime
                </TableHead>
                <TableHead
                  class={`${getPlatformTableHeadClassForKind('numeric-value')} platform-table-mobile-w-15`}
                >
                  <PlatformResponsiveTableLabel compact="Mail" full="Mail in" />
                </TableHead>
                <Show when={showOperational()}>
                  <TableHead class={getPlatformTableHeadClassForKind('numeric-value')}>
                    Spam
                  </TableHead>
                </Show>
                <Show when={showVirus()}>
                  <TableHead class={getPlatformTableHeadClassForKind('numeric-value')}>
                    Virus
                  </TableHead>
                </Show>
                <Show when={showOperational()}>
                  <TableHead class={getPlatformTableHeadClassForKind('numeric-value')}>
                    Quarantine
                  </TableHead>
                </Show>
                <TableHead
                  class={`${getPlatformTableHeadClassForKind('numeric-value')} platform-table-mobile-w-15`}
                >
                  <PlatformResponsiveTableLabel compact="Queue" full="Queue" />
                </TableHead>
                <TableHead
                  class={`${getPlatformTableHeadClassForKind('numeric-value')} platform-table-mobile-w-10`}
                >
                  <PlatformResponsiveTableLabel compact="Defer" full="Deferred" />
                </TableHead>
              </>
            }
            body={
              <>
                <PlatformWindowedRows items={tableState.filtered} estimatedRowHeight={32}>
                  {(instance) => {
                    const pmg = () => instance.pmg;
                    // The flat spam and virus counts are left out when they are
                    // 0, so a count of none is only known from mailStats.
                    const mailStats = () => readPmgPayload(instance)?.mailStats;
                    const queue = createMemo(() => getMailGatewayQueue(instance));
                    const formatQueueCount = (value: number) =>
                      `${queue().partial ? '≥' : ''}${formatPlatformTableIntegerValue(value)}`;
                    const name = () => asTrimmedString(instance.name) || instance.id;
                    const version = () => asTrimmedString(pmg()?.version) || '—';
                    const rowAlerts = createMemo(() => openAlertsFor(instance));
                    const columnAlerts = (column: MailGatewayAlertColumn) =>
                      rowAlerts().filter((alert) => mailGatewayAlertColumn(alert.type) === column);
                    const topAlert = () => rowAlerts()[0];
                    const staleNotice = () => {
                      const base = getMailGatewayStaleNotice(instance);
                      if (!base?.lastReadingMs) return base;
                      return getMailGatewayStaleNotice(instance, readStaleNow()());
                    };
                    const readingsStale = () => Boolean(staleNotice());
                    const staleMetricClass = () => (readingsStale() ? 'last-known-reading' : '');
                    // Offline and open alerts keep their severity, even while
                    // the mail readings are stale. The drawer repeats the dot.
                    const indicator = createMemo((): StatusIndicator => {
                      const base = getSimpleStatusIndicator(instance.status);
                      if (base.variant === 'danger') return base;
                      const top = topAlert();
                      if (top)
                        return {
                          variant: top.level === 'critical' ? 'danger' : 'warning',
                          label: 'Needs attention',
                        };
                      return readingsStale() ? { variant: 'warning', label: STALE_READINGS } : base;
                    });
                    const degradation = () =>
                      topAlert() ? '' : describeMailGatewayDegradation(instance).join(' ');
                    // Same tint as the other platform tables, from the cached alerts.
                    const rowAlertBg = () => {
                      const top = topAlert();
                      if (!top) return '';
                      return top.level === 'critical'
                        ? 'bg-red-50 dark:bg-red-950/25'
                        : 'bg-yellow-50 dark:bg-yellow-950/25';
                    };
                    const isOpen = () => detail.isExpanded(instance);
                    const detailRowId = () => detail.detailRowId(instance);
                    return (
                      <>
                        <TableRow
                          {...getPlatformResourceDetailRowInteractionProps({
                            expanded: isOpen(),
                            onToggle: () => detail.toggle(instance),
                            class: rowAlertBg(),
                          })}
                        >
                          <TableCell class={getPlatformTableCellClassForKind('name')}>
                            <div class="flex items-center gap-2 min-w-0">
                              <PlatformResourceDetailToggleButton
                                expanded={isOpen()}
                                resourceLabel={name()}
                                controlsId={detailRowId()}
                                onToggle={() => detail.toggle(instance)}
                              />
                              <StatusDot
                                size="sm"
                                variant={indicator().variant}
                                title={topAlert()?.message || indicator().label}
                                ariaHidden
                              />
                              <span class="min-w-0">
                                <span
                                  class="block truncate font-semibold text-base-content"
                                  title={name()}
                                >
                                  {name()}
                                </span>
                                <Show
                                  when={
                                    indicator().variant !== 'success' &&
                                    indicator().label !== STALE_READINGS
                                  }
                                >
                                  <span
                                    class="block break-words text-[11px] font-medium"
                                    classList={{
                                      'text-red-700 dark:text-red-300':
                                        indicator().variant === 'danger',
                                      'text-amber-700 dark:text-amber-300':
                                        indicator().variant === 'warning',
                                      'text-muted': indicator().variant === 'muted',
                                    }}
                                  >
                                    {indicator().label}
                                  </span>
                                </Show>
                                <Show when={staleNotice()}>
                                  {(notice) => (
                                    <span
                                      class="block text-[11px] font-medium text-amber-700 dark:text-amber-300"
                                      data-proxmox-pmg-stale="gateway"
                                      title={notice().detail}
                                    >
                                      {notice().badge}
                                    </span>
                                  )}
                                </Show>
                                <Show when={queue().coverageLabel}>
                                  {(label) => (
                                    <span class="block whitespace-normal break-words text-[11px] font-medium text-amber-700 dark:text-amber-300">
                                      {label()}
                                    </span>
                                  )}
                                </Show>
                              </span>
                              <Show when={rowAlerts().length > 0}>
                                <span class="sr-only" data-mail-gateway-alert-summary>
                                  {`Needs attention: ${rowAlerts()
                                    .map((alert) => alert.message)
                                    .join('. ')}`}
                                </span>
                              </Show>
                            </div>
                          </TableCell>
                          <Show when={showVersion()}>
                            <TableCell
                              class={`${getPlatformTableCellClassForKind('text')} text-base-content font-mono text-[11px]`}
                            >
                              {version()}
                            </TableCell>
                          </Show>
                          <Show when={showNodes()}>
                            <TableCell class={`${NUMERIC_CELL_CLASS} ${staleMetricClass()}`}>
                              <PlatformTableNumberValue
                                value={pmg()?.nodeCount}
                                format={formatPlatformTableIntegerValue}
                              />
                            </TableCell>
                          </Show>
                          <TableCell class={`${NUMERIC_CELL_CLASS} ${staleMetricClass()}`}>
                            {formatPlatformTableUptimeValue(
                              instance.uptime ?? pmg()?.uptimeSeconds,
                            )}
                          </TableCell>
                          <TableCell class={`${NUMERIC_CELL_CLASS} ${staleMetricClass()}`}>
                            <PlatformTableNumberValue
                              value={resolveMailGatewayMailIn(instance)}
                              format={formatPlatformTableIntegerValue}
                            />
                          </TableCell>
                          <Show when={showOperational()}>
                            <TableCell class={`${NUMERIC_CELL_CLASS} ${staleMetricClass()}`}>
                              <AlertedMetric alerts={columnAlerts('spam')} column="spam">
                                <PlatformTableNumberValue
                                  value={pmg()?.spamIn ?? mailStats()?.spamIn}
                                  format={formatPlatformTableIntegerValue}
                                />
                              </AlertedMetric>
                            </TableCell>
                          </Show>
                          <Show when={showVirus()}>
                            <TableCell class={`${NUMERIC_CELL_CLASS} ${staleMetricClass()}`}>
                              <AlertedMetric alerts={columnAlerts('virus')} column="virus">
                                <PlatformTableNumberValue
                                  value={pmg()?.virusIn ?? mailStats()?.virusIn}
                                  format={formatPlatformTableIntegerValue}
                                />
                              </AlertedMetric>
                            </TableCell>
                          </Show>
                          <Show when={showOperational()}>
                            <TableCell class={`${NUMERIC_CELL_CLASS} ${staleMetricClass()}`}>
                              <AlertedMetric
                                alerts={columnAlerts('quarantine')}
                                column="quarantine"
                              >
                                <PlatformTableNumberValue
                                  value={resolveMailGatewayQuarantineTotal(instance)}
                                  format={formatPlatformTableIntegerValue}
                                />
                              </AlertedMetric>
                            </TableCell>
                          </Show>
                          <TableCell class={`${NUMERIC_CELL_CLASS} ${staleMetricClass()}`}>
                            <AlertedMetric alerts={columnAlerts('queue')} column="queue">
                              <PlatformTableNumberValue
                                value={queue().total}
                                format={formatQueueCount}
                              />
                            </AlertedMetric>
                          </TableCell>
                          <TableCell class={`${NUMERIC_CELL_CLASS} ${staleMetricClass()}`}>
                            <AlertedMetric alerts={columnAlerts('deferred')} column="deferred">
                              <PlatformTableNumberValue
                                value={queue().deferred}
                                format={formatQueueCount}
                              />
                            </AlertedMetric>
                          </TableCell>
                        </TableRow>
                        <PlatformResourceDetailTableRow
                          resource={instance}
                          statusIndicator={indicator()}
                          open={isOpen()}
                          detailRowId={detailRowId()}
                          colSpan={visibleColumnCount()}
                          onClose={() => detail.close(instance)}
                          context={
                            <Show when={staleNotice() || degradation()}>
                              <div class="mb-3" data-testid="pmg-drawer-degradation-context">
                                <InlineNotice tone="warning" role="status">
                                  <span class="font-medium">
                                    {staleNotice()?.connectionFailed
                                      ? 'Poll failed'
                                      : staleNotice()
                                        ? STALE_READINGS
                                        : 'Why degraded:'}
                                  </span>
                                  {staleNotice()?.connectionFailed
                                    ? '. This poll did not return readings. '
                                    : staleNotice()
                                      ? '. Showing the last poll. '
                                      : ' '}
                                  <Show when={staleNotice()}>
                                    {(notice) => (
                                      <>
                                        <span aria-live="off">
                                          {ensureStaleNoticeSentence(notice().detail)}
                                        </span>
                                        <Show when={degradation()}> </Show>
                                      </>
                                    )}
                                  </Show>
                                  {degradation()}
                                </InlineNotice>
                              </div>
                            </Show>
                          }
                        />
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

export default ProxmoxMailGatewayTable;
