import { returnFocusToSearchField } from '@/features/platformPage/searchFocusReturn';
import { A } from '@solidjs/router';
import { For, Show, createMemo, createSignal, type Component } from 'solid-js';
import {
  compactDetailRows,
  makeDetailRow,
  type DetailSection,
} from '@/components/shared/DetailSectionTable';
import { InlineNotice } from '@/components/shared/InlineNotice';
import { InlineDetailTableRow } from '@/components/shared/InlineDetailTableRow';
import { StatusDot } from '@/components/shared/StatusDot';
import { TableCell, TableRow } from '@/components/shared/Table';
import { filterChipStatusDot } from '@/components/shared/FilterBar';
import {
  PlatformResponsiveTableLabel,
  type PlatformTableFilterOption,
  PlatformTableEmptyState,
  PlatformSortableTableHead,
  createPlatformTableSortState,
  getPlatformTableStatusSortValue,
  type PlatformTableSortValue,
  PlatformTableResetFiltersButton,
  PlatformTableToolbar,
  createPlatformTableFilterState,
  getPlatformTableCellClassForKind,
  getPlatformTableContainerLayout,
  type PlatformTableContainerLayout,
  PlatformTableShell,
  PlatformWindowedRows,
  withPlatformStatusCounts,
} from '@/features/platformPage/sharedPlatformPage';
import { useObservedElementWidth } from '@/hooks/useObservedElementWidth';
import { buildRecordOwnerPath } from '@/features/platformPage/RecordOwnerLink';
import { asTrimmedString } from '@/utils/stringUtils';
import {
  PlatformResourceDetailToggleButton,
  createPlatformResourceDetailState,
  getPlatformResourceDetailRowClass,
} from '@/features/platformPage/PlatformResourceDetailTableRow';
import { getSimpleStatusIndicator, type StatusIndicator } from '@/utils/status';
import {
  DockerNativeDetailPanel,
  DockerResourceNameCell,
  DockerStaleCueBadge,
  DockerStaleDataCue,
  DockerStaleSourcesBanner,
  dockerLabelsSection,
  dockerReportedBySection,
  dockerJoinValues,
  dockerResourceName,
  dockerStateTextToneClass,
  dockerTextValue,
  type DockerNativeTableProps,
} from './DockerNativeTableShared';
import { useDockerHostIdentities } from './dockerHostIdentity';
import {
  applyDockerSourceFreshness,
  buildDockerNetworkAttachmentRows,
  dockerContainerRunState,
  dockerResourceSearchHaystack,
  getDockerStaleNotice,
  type DockerNetworkAttachmentRow,
  type DockerStaleNotice,
} from './dockerPageModel';

const DOCKER_NETWORK_SORT_KEYS = [
  'network',
  'attached',
  'state',
  'subnets',
  'driver',
  'host',
] as const;

type DockerNetworkSortKey = (typeof DOCKER_NETWORK_SORT_KEYS)[number];

type DockerNetworkFilter = 'all' | 'attention' | 'in-use' | 'unused';

const DOCKER_NETWORK_FILTER_OPTIONS: PlatformTableFilterOption<DockerNetworkFilter>[] = [
  { value: 'all', label: 'All' },
  {
    value: 'attention',
    label: 'Attention',
    tone: 'warning',
    leading: filterChipStatusDot('bg-amber-500'),
  },
  {
    value: 'in-use',
    label: 'In use',
    tone: 'success',
    leading: filterChipStatusDot('bg-emerald-500'),
  },
  {
    value: 'unused',
    label: 'Unused',
    leading: filterChipStatusDot('bg-slate-400'),
  },
];
import type { Resource } from '@/types/resource';

type DockerNetworksTableProps = DockerNativeTableProps & {
  relatedResources?: Resource[];
};

type AttachmentGroupKey = 'attention' | 'running' | 'other';

type AttachmentStatusFilter = 'all' | AttachmentGroupKey;

type DockerNetworkColumn = 'network' | 'attached' | 'attention' | 'subnet' | 'driver' | 'host';

const DOCKER_NETWORK_COLUMN_WIDTH_CLASS: Record<
  PlatformTableContainerLayout,
  Record<DockerNetworkColumn, string>
> = {
  // A phone row has no Subnets or Driver column (the expansion's Network
  // details list both), so the attached summary and its state get the room:
  // "3 need attention" whole beside its dot, the summary truncating instead.
  compact: {
    network: 'w-[30%]',
    attached: 'w-[30%]',
    attention: 'w-[40%]',
    subnet: 'w-0',
    driver: 'w-0',
    host: 'w-0',
  },
  basic: {
    network: 'w-[30%]',
    attached: 'w-[25%]',
    attention: 'w-[15%]',
    subnet: 'w-[15%]',
    driver: 'w-[15%]',
    host: 'w-0',
  },
  operational: {
    network: 'w-[25%]',
    attached: 'w-[30%]',
    attention: 'w-[15%]',
    subnet: 'w-[20%]',
    driver: 'w-[10%]',
    host: 'w-0',
  },
  expanded: {
    network: 'w-[23%]',
    attached: 'w-[32%]',
    attention: 'w-[13%]',
    subnet: 'w-[22%]',
    driver: 'w-[10%]',
    host: 'w-0',
  },
  full: {
    network: 'w-[20%]',
    attached: 'w-[27%]',
    attention: 'w-[13%]',
    subnet: 'w-[18%]',
    driver: 'w-[10%]',
    host: 'w-[12%]',
  },
};

type AttachmentGroup = {
  key: AttachmentGroupKey;
  label: string;
  description: string;
};

const ATTACHMENT_DETAIL_ROW_LIMIT = 24;

const ATTACHMENT_GROUPS: readonly AttachmentGroup[] = [
  { key: 'attention', label: 'Attention', description: 'Needs operator review' },
  { key: 'other', label: 'Other', description: 'Stopped, paused, or unknown' },
  { key: 'running', label: 'Running', description: 'No active issue reported' },
] as const;

// No static ariaLabel here: the shared chip naming (label plus live count)
// is the accessible name, and the titles carry the descriptions.
const ATTACHMENT_STATUS_FILTER_OPTIONS: PlatformTableFilterOption<AttachmentStatusFilter>[] = [
  { value: 'all', label: 'All', title: 'All attached containers' },
  {
    value: 'attention',
    label: 'Attention',
    title: 'Containers that need review',
  },
  {
    value: 'running',
    label: 'Running',
    title: 'Running containers, including any that need review',
  },
  {
    value: 'other',
    label: 'Other',
    title: 'Containers not known to be running: stopped, paused, restarting, or unknown',
  },
];

const networkFlags = (resource: Resource): string =>
  dockerJoinValues(
    [
      resource.docker?.internal ? 'internal' : undefined,
      resource.docker?.attachable ? 'attachable' : undefined,
      resource.docker?.ingress ? 'ingress' : undefined,
      resource.docker?.configOnly ? 'config-only' : undefined,
    ],
    'standard',
  );

const networkAddressing = (resource: Resource): string =>
  dockerJoinValues(
    [
      resource.docker?.enableIpv4 ? 'IPv4' : undefined,
      resource.docker?.enableIpv6 ? 'IPv6' : undefined,
    ],
    '—',
  );

const networkSubnets = (resource: Resource): string =>
  dockerJoinValues(
    resource.docker?.subnets?.map((subnet) =>
      subnet.gateway ? `${subnet.subnet} via ${subnet.gateway}` : subnet.subnet,
    ),
  );

const attachmentCountLabel = (count: number): string =>
  `${count} attached ${count === 1 ? 'container' : 'containers'}`;

const attachmentPlainCountLabel = (count: number): string =>
  `${count} ${count === 1 ? 'container' : 'containers'}`;

const attachmentSummary = (rows: readonly DockerNetworkAttachmentRow[]): string => {
  if (rows.length === 0) return 'No containers';
  const labels = rows.slice(0, 3).map((row) => {
    if (row.address && row.address !== '—') return `${row.name} ${row.address}`;
    return row.name;
  });
  const suffix = rows.length > labels.length ? ` +${rows.length - labels.length}` : '';
  return `${attachmentCountLabel(rows.length)} · ${labels.join(', ')}${suffix}`;
};

const attachmentAttention = (rows: readonly DockerNetworkAttachmentRow[]): StatusIndicator => {
  if (rows.length === 0) return { variant: 'muted', label: 'Unused' };
  // Counts every row the Attention filter holds. The network itself is
  // degraded, not down, while something on it needs a look, so this reads
  // amber; each container's own dot in the expansion keeps its severity.
  const attention = rows.filter((row) => attachmentGroupKey(row) === 'attention');
  if (attention.length > 0) {
    return {
      variant: 'warning',
      label: `${attention.length} ${attention.length === 1 ? 'needs' : 'need'} attention`,
    };
  }
  const running = rows.filter((row) => row.status.variant === 'success').length;
  if (running === rows.length) {
    return { variant: 'success', label: `${running} running` };
  }
  return { variant: 'muted', label: attachmentCountLabel(rows.length) };
};

const NETWORK_DOT_RANK: Record<StatusIndicator['variant'], number> = {
  danger: 0,
  warning: 1,
  info: 2,
  muted: 3,
  success: 4,
};

// A network has no health of its own: Docker reports it or the host is lost.
// Its row dot says whether anything on it needs a look, unless the network's
// own status is worse (its host stopped reporting or went stale). The domain
// filter reads the same verdict, so stale or amber rows sit under Attention.
const networkRowIndicator = (resource: Resource, attention: StatusIndicator): StatusIndicator => {
  const own = applyDockerSourceFreshness(resource, getSimpleStatusIndicator(resource.status));
  const attachedProblem = attention.variant === 'danger' || attention.variant === 'warning';
  return attachedProblem && NETWORK_DOT_RANK[attention.variant] < NETWORK_DOT_RANK[own.variant]
    ? attention
    : own;
};

const networkStatePresentation = (
  attention: StatusIndicator,
  staleNotice: DockerStaleNotice | null,
): { variant: StatusIndicator['variant']; label: string; title: string } => {
  if (!staleNotice) {
    return { variant: attention.variant, label: attention.label, title: attention.label };
  }
  return {
    // Keep last-reported container counts visible while preventing a stale
    // network row from painting its State column green.
    variant: attention.variant === 'success' ? 'muted' : attention.variant,
    label: attention.label,
    title: `${attention.label} — ${staleNotice.detail}`,
  };
};

const isNetworkRowAttention = (indicator: StatusIndicator): boolean =>
  indicator.variant === 'warning' || indicator.variant === 'danger';

// The network's own configuration, below the containers on it: what an
// operator copies (the ID, subnets, gateways) wraps in full.
const buildNetworkDetailSections = (resource: Resource): Array<DetailSection | null> => {
  const subnets = (resource.docker?.subnets ?? []).filter((subnet) =>
    asTrimmedString(subnet.subnet),
  );
  return [
    {
      label: 'Network',
      rows: compactDetailRows([
        makeDetailRow('Driver', asTrimmedString(resource.docker?.driver)),
        makeDetailRow('Scope', asTrimmedString(resource.docker?.scope)),
        makeDetailRow(
          'Addressing',
          networkAddressing(resource) === '—' ? null : networkAddressing(resource),
        ),
        makeDetailRow('Flags', networkFlags(resource), { wrap: true }),
        makeDetailRow('Network ID', asTrimmedString(resource.docker?.networkId), { wrap: true }),
      ]),
    },
    subnets.length > 0
      ? {
          label: subnets.length === 1 ? 'Subnet' : `Subnets (${subnets.length})`,
          rows: compactDetailRows(
            subnets.map((subnet) =>
              makeDetailRow(
                asTrimmedString(subnet.subnet) ?? '',
                asTrimmedString(subnet.gateway)
                  ? `Gateway ${asTrimmedString(subnet.gateway)}`
                  : 'No gateway',
                { wrap: true },
              ),
            ),
          ),
        }
      : null,
    dockerReportedBySection(resource),
    dockerLabelsSection('Options', resource.docker?.options),
    dockerLabelsSection('Labels', resource.docker?.labels),
  ];
};

const networkSummary = (resource: Resource, attachmentCount: number): string =>
  [
    asTrimmedString(resource.docker?.driver),
    asTrimmedString(resource.docker?.scope),
    attachmentCount > 0 ? attachmentCountLabel(attachmentCount) : 'No containers attached',
  ]
    .filter(Boolean)
    .join(' · ');

const attachmentGroupKey = (row: DockerNetworkAttachmentRow): AttachmentGroupKey => {
  if (row.status.variant === 'danger' || row.status.variant === 'warning') return 'attention';
  if (row.status.variant === 'success') return 'running';
  return 'other';
};

// Attention is Pulse's verdict on the row; Running and Other are Docker's run
// state. A container that is unhealthy or restarting too often while it runs
// is both running and worth a look, so it matches the Running filter as well
// as Attention. The sections below stay one per row: Attention first.
const attachmentMatchesStatus = (
  row: DockerNetworkAttachmentRow,
  status: AttachmentStatusFilter,
): boolean => {
  if (status === 'all') return true;
  if (status === 'attention') return attachmentGroupKey(row) === 'attention';
  const running = dockerContainerRunState(row.resource) === 'running';
  return status === 'running' ? running : !running;
};

const filterAttachmentRows = (
  rows: DockerNetworkAttachmentRow[],
  search: string,
  status: AttachmentStatusFilter,
): DockerNetworkAttachmentRow[] => {
  const needle = search.trim().toLowerCase();
  return rows.filter((row) => {
    if (!attachmentMatchesStatus(row, status)) return false;
    if (!needle) return true;
    return row.searchText.includes(needle);
  });
};

// Names, addresses, ports and images wrap: a phone has no hover to read the
// rest, and operators compare values that differ at their end. The name
// opens the container on the Docker overview where that page can filter to it.
const AttachmentRowCard: Component<{ row: DockerNetworkAttachmentRow }> = (props) => {
  const containerPath = () =>
    buildRecordOwnerPath({
      id: props.row.resource.id,
      name: props.row.name,
      type: props.row.resource.type,
      resource: props.row.resource,
    });
  const staleNotice = () => getDockerStaleNotice(props.row.resource);
  const showSeparateStaleCue = () =>
    Boolean(staleNotice()) && props.row.status.label !== staleNotice()?.label;
  return (
    <div class="rounded-sm border border-border bg-surface px-3 py-2">
      <div class="grid gap-x-3 gap-y-1 text-[11px] md:grid-cols-[minmax(0,1.2fr)_7rem_9rem_minmax(0,1fr)] md:items-start">
        <div class="flex min-w-0 items-start gap-2">
          <StatusDot
            size="sm"
            variant={props.row.status.variant}
            title={props.row.status.label}
            class="mt-1"
          />
          <div class="flex min-w-0 flex-1 flex-wrap items-center gap-x-1.5 gap-y-0.5">
            <Show
              when={containerPath()}
              fallback={
                <span class="min-w-0 font-semibold text-base-content wrap-anywhere">
                  {props.row.name}
                </span>
              }
            >
              {(path) => (
                <A
                  href={path()}
                  class="min-w-0 font-semibold text-base-content wrap-anywhere hover:underline"
                  title={`Open ${props.row.name}`}
                  data-docker-attachment-link={props.row.resource.id}
                >
                  {props.row.name}
                </A>
              )}
            </Show>
            <Show when={showSeparateStaleCue()}>
              <DockerStaleDataCue notice={staleNotice()} scope="network-attachment" />
            </Show>
          </div>
        </div>
        <Show
          when={props.row.status.label === staleNotice()?.label ? staleNotice() : null}
          fallback={
            <span
              class={dockerStateTextToneClass(props.row.status.variant) || 'text-base-content'}
              title={staleNotice()?.detail || props.row.status.label}
              data-docker-attachment-state={props.row.status.variant}
            >
              {props.row.status.label}
            </span>
          }
        >
          {(stale) => (
            <DockerStaleCueBadge
              notice={stale()}
              class={dockerStateTextToneClass(props.row.status.variant) || 'text-base-content'}
              attachmentState={props.row.status.variant}
            />
          )}
        </Show>
        <span class="min-w-0 font-mono text-base-content wrap-anywhere">{props.row.address}</span>
        <span class="min-w-0 font-mono text-muted wrap-anywhere">{props.row.ports}</span>
      </div>
      <div class="mt-1 min-w-0 text-[10px] text-muted wrap-anywhere">{props.row.image}</div>
    </div>
  );
};

const AttachmentDetail: Component<{ rows: readonly DockerNetworkAttachmentRow[] }> = (props) => {
  const [showAll, setShowAll] = createSignal(false);
  const tableState = createPlatformTableFilterState<
    DockerNetworkAttachmentRow,
    AttachmentStatusFilter
  >({
    resources: () => [...props.rows],
    initialStatus: 'all',
    filter: filterAttachmentRows,
  });
  const visibleRows = createMemo(() =>
    showAll() ? tableState.filtered() : tableState.filtered().slice(0, ATTACHMENT_DETAIL_ROW_LIMIT),
  );
  // Every live update builds new rows. Groups and cards key on stable values,
  // so a card and the keyboard focus on its link survive the update.
  const rowsById = createMemo(() => new Map(visibleRows().map((row) => [row.id, row] as const)));
  const visibleGroups = createMemo(() =>
    ATTACHMENT_GROUPS.filter((group) =>
      visibleRows().some((row) => attachmentGroupKey(row) === group.key),
    ),
  );
  const rowIdsInGroup = (key: AttachmentGroupKey): string[] =>
    visibleRows()
      .filter((row) => attachmentGroupKey(row) === key)
      .map((row) => row.id);
  const hiddenRowCount = createMemo(() =>
    Math.max(tableState.filtered().length - visibleRows().length, 0),
  );

  const setSearch = (value: string) => {
    tableState.setSearch(value);
    setShowAll(false);
  };
  const setStatus = (value: AttachmentStatusFilter) => {
    tableState.setStatus(value);
    setShowAll(false);
  };

  return (
    <section class="min-w-0">
      <div class="mb-2 flex items-center justify-between gap-2">
        <h3 class="text-xs font-semibold text-base-content">Attached containers</h3>
        <span class="text-[11px] text-muted">{attachmentCountLabel(tableState.total())}</span>
      </div>
      <Show
        when={props.rows.length > 0}
        fallback={
          <InlineNotice tone="info">
            No Docker containers are attached to this network.
          </InlineNotice>
        }
      >
        <div class="mb-3">
          <PlatformTableToolbar
            search={tableState.search}
            onSearchChange={setSearch}
            searchPlaceholder="Search attached containers"
            searchSuggestions={tableState.searchSuggestions}
            status={tableState.status()}
            onStatusChange={setStatus}
            statusOptions={withPlatformStatusCounts(
              ATTACHMENT_STATUS_FILTER_OPTIONS,
              tableState.countForStatus,
            )}
            visible={tableState.visible()}
            total={tableState.total()}
            rowNoun="containers"
            hasActiveFilters={tableState.hasActiveFilters()}
            onResetFilters={() => {
              tableState.resetFilters();
              setShowAll(false);
            }}
          />
        </div>

        <Show
          when={tableState.filtered().length > 0}
          fallback={
            <InlineNotice
              ref={returnFocusToSearchField}
              tone="info"
              actionLabel="Reset filters"
              actionOnClick={() => {
                tableState.resetFilters();
                setShowAll(false);
              }}
            >
              No attached containers match the current filters.
            </InlineNotice>
          }
        >
          <div class="space-y-3">
            <For each={visibleGroups()}>
              {(group) => (
                <section class="space-y-1.5">
                  <div class="flex items-center justify-between gap-2 text-[11px]">
                    <div class="flex min-w-0 items-center gap-2">
                      <span class="font-semibold text-base-content">{group.label}</span>
                      <span class="truncate text-muted">{group.description}</span>
                    </div>
                    <span class="text-muted">
                      {attachmentPlainCountLabel(rowIdsInGroup(group.key).length)}
                    </span>
                  </div>
                  <div class="space-y-1.5">
                    <For each={rowIdsInGroup(group.key)}>
                      {(id) => {
                        const row = createMemo<DockerNetworkAttachmentRow>(
                          (previous) => rowsById().get(id) ?? previous,
                          rowsById().get(id)!,
                        );
                        return <AttachmentRowCard row={row()} />;
                      }}
                    </For>
                  </div>
                </section>
              )}
            </For>
            <Show when={hiddenRowCount() > 0}>
              <button
                type="button"
                class="w-full rounded-sm border border-border bg-surface px-3 py-2 text-xs font-medium text-base-content hover:bg-surface-hover"
                onClick={() => setShowAll(true)}
              >
                Show all {attachmentPlainCountLabel(tableState.filtered().length)}
              </button>
            </Show>
            <Show when={showAll() && tableState.filtered().length > ATTACHMENT_DETAIL_ROW_LIMIT}>
              <button
                type="button"
                class="w-full rounded-sm border border-border bg-surface px-3 py-2 text-xs font-medium text-base-content hover:bg-surface-hover"
                onClick={() => setShowAll(false)}
              >
                Show first {ATTACHMENT_DETAIL_ROW_LIMIT}
              </button>
            </Show>
          </div>
        </Show>
      </Show>
    </section>
  );
};

export const DockerNetworksTable: Component<DockerNetworksTableProps> = (props) => {
  const hostIdentities = useDockerHostIdentities();
  const allResources = () => props.relatedResources ?? props.resources;
  const attachmentsByNetwork = createMemo(() => {
    const rows = new Map<string, DockerNetworkAttachmentRow[]>();
    for (const network of props.resources) {
      rows.set(network.id, buildDockerNetworkAttachmentRows(network, allResources()));
    }
    return rows;
  });
  const networkAttachments = (resource: Resource): readonly DockerNetworkAttachmentRow[] =>
    attachmentsByNetwork().get(resource.id) ?? [];

  const filterNetworks = (
    resources: Resource[],
    search: string,
    filter: DockerNetworkFilter,
  ): Resource[] => {
    const needle = search.trim().toLowerCase();
    return resources.filter((resource) => {
      if (filter !== 'all') {
        const attachments = networkAttachments(resource);
        const attention = attachmentAttention(attachments);
        const hasAttention = isNetworkRowAttention(networkRowIndicator(resource, attention));
        if (filter === 'attention' && !hasAttention) return false;
        if (filter === 'in-use' && (hasAttention || attachments.length === 0)) return false;
        if (filter === 'unused' && (hasAttention || attachments.length > 0)) return false;
      }
      if (!needle) return true;
      if (
        dockerResourceSearchHaystack(
          resource,
          undefined,
          hostIdentities().savedNameFor(resource),
        ).includes(needle)
      )
        return true;
      return networkAttachments(resource).some((row) => row.searchText.includes(needle));
    });
  };

  const tableState = createPlatformTableFilterState({
    resources: () => props.resources,
    initialStatus: 'all' as DockerNetworkFilter,
    filter: filterNetworks,
  });
  const staleBannerResources = createMemo(() => {
    const displayed = tableState.filtered();
    if (displayed.length === 0) return [];
    const byId = new Map<string, Resource>();
    for (const network of displayed) {
      byId.set(network.id, network);
      for (const row of networkAttachments(network)) {
        if (!byId.has(row.resource.id)) byId.set(row.resource.id, row.resource);
      }
    }
    return [...byId.values()];
  });
  const getNetworkSortValue = (
    resource: Resource,
    key: DockerNetworkSortKey,
  ): PlatformTableSortValue => {
    switch (key) {
      case 'network':
        return dockerResourceName(resource);
      case 'attached':
        return networkAttachments(resource).length;
      case 'state':
        return getPlatformTableStatusSortValue(
          networkRowIndicator(resource, attachmentAttention(networkAttachments(resource))).variant,
        );
      case 'subnets':
        return asTrimmedString(resource.docker?.subnets?.[0]?.subnet) || null;
      case 'driver':
        return asTrimmedString(resource.docker?.driver) || null;
      case 'host':
        return hostIdentities().labelFor(resource) || null;
      default:
        key satisfies never;
        return null;
    }
  };
  const sort = createPlatformTableSortState({
    storageKey: 'dockerNetworks',
    sortKeys: DOCKER_NETWORK_SORT_KEYS,
    descendingFirst: ['attached'],
  });
  const sortedRows = createMemo(() => sort.sortRows(tableState.filtered(), getNetworkSortValue));
  const drawer = createPlatformResourceDetailState({ idPrefix: 'docker-network-drawer' });
  const observedWidth = useObservedElementWidth();
  const layout = createMemo(() =>
    getPlatformTableContainerLayout(observedWidth.width() ?? 1920, [480, 720, 960, 1200]),
  );
  const showSubnet = createMemo(() => layout() !== 'compact');
  const showDriver = createMemo(() => layout() !== 'compact');
  const showHost = createMemo(() => layout() === 'full');
  const columnWidthClass = (column: DockerNetworkColumn) =>
    DOCKER_NETWORK_COLUMN_WIDTH_CLASS[layout()][column];
  const visibleColumnCount = createMemo(
    () => 3 + Number(showSubnet()) + Number(showDriver()) + Number(showHost()),
  );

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
      <div ref={observedWidth.setElement} class="space-y-3" data-docker-networks-layout={layout()}>
        <Show when={props.showToolbar !== false}>
          <PlatformTableToolbar
            search={tableState.search}
            onSearchChange={tableState.setSearch}
            searchPlaceholder="Search networks"
            searchSuggestions={tableState.searchSuggestions}
            status={tableState.status()}
            onStatusChange={tableState.setStatus}
            statusOptions={withPlatformStatusCounts(
              DOCKER_NETWORK_FILTER_OPTIONS,
              tableState.countForStatus,
            )}
            visible={tableState.visible()}
            total={tableState.total()}
            rowNoun="networks"
            hasActiveFilters={tableState.hasActiveFilters()}
            onResetFilters={tableState.resetFilters}
          />
        </Show>

        <Show
          when={tableState.filtered().length > 0}
          fallback={
            <PlatformTableEmptyState
              icon={props.emptyIcon}
              title="No networks match current filters"
              description="Adjust the search or status filter to see more Docker networks."
              actions={<PlatformTableResetFiltersButton onReset={tableState.resetFilters} />}
            />
          }
        >
          <DockerStaleSourcesBanner
            resources={staleBannerResources()}
            collectionHeading="Some Docker network collections failed."
            heading="Some Docker network readings are stale."
            body="Attached containers, subnets, and network state reflect the last successful Docker report, not current conditions."
            affectedNoun={['network', 'networks']}
            testId="docker-networks-stale-banner"
            collectionTestId="docker-networks-collection-error-banner"
          />
          <PlatformTableShell
            title={props.title ?? 'Networks'}
            tableClass="min-w-0 table-fixed text-xs"
            header={
              <>
                <PlatformSortableTableHead
                  kind="name"
                  sort={sort}
                  sortKey="network"
                  class={`platform-table-mobile-w-30 ${columnWidthClass('network')}`}
                >
                  Network
                </PlatformSortableTableHead>
                <PlatformSortableTableHead
                  kind="text"
                  sort={sort}
                  sortKey="attached"
                  class={columnWidthClass('attached')}
                >
                  <PlatformResponsiveTableLabel compact="Attached" full="Attached workloads" />
                </PlatformSortableTableHead>
                <PlatformSortableTableHead
                  kind="text"
                  sort={sort}
                  sortKey="state"
                  class={columnWidthClass('attention')}
                >
                  State
                </PlatformSortableTableHead>
                <Show when={showSubnet()}>
                  <PlatformSortableTableHead
                    kind="text"
                    sort={sort}
                    sortKey="subnets"
                    class={columnWidthClass('subnet')}
                  >
                    Subnets
                  </PlatformSortableTableHead>
                </Show>
                <Show when={showDriver()}>
                  <PlatformSortableTableHead
                    kind="text"
                    sort={sort}
                    sortKey="driver"
                    class={columnWidthClass('driver')}
                  >
                    Driver
                  </PlatformSortableTableHead>
                </Show>
                <Show when={showHost()}>
                  <PlatformSortableTableHead
                    kind="text"
                    sort={sort}
                    sortKey="host"
                    class={columnWidthClass('host')}
                  >
                    Host
                  </PlatformSortableTableHead>
                </Show>
              </>
            }
            body={
              <>
                <PlatformWindowedRows items={sortedRows} estimatedRowHeight={32}>
                  {(resource) => {
                    const detailRowId = () => drawer.detailRowId(resource);
                    const isExpanded = () => drawer.isExpanded(resource);
                    const staleNotice = () => getDockerStaleNotice(resource);
                    const attachments = () => networkAttachments(resource);
                    const attention = () => attachmentAttention(attachments());
                    const indicator = () => networkRowIndicator(resource, attention());
                    const stateDisplay = () => networkStatePresentation(attention(), staleNotice());
                    const subnets = () => networkSubnets(resource);

                    return (
                      <>
                        <TableRow
                          class={`${getPlatformResourceDetailRowClass(isExpanded())} text-[11px] sm:text-xs`}
                          data-docker-network-row={resource.id}
                          onClick={() => drawer.toggle(resource)}
                        >
                          <DockerResourceNameCell
                            resource={resource}
                            indicator={indicator()}
                            detail={<DockerStaleDataCue notice={staleNotice()} scope="network" />}
                            stackDetailOnMobile={Boolean(staleNotice())}
                            detailToggle={
                              <PlatformResourceDetailToggleButton
                                expanded={isExpanded()}
                                resourceLabel={dockerResourceName(resource)}
                                controlsId={detailRowId()}
                                onToggle={() => drawer.toggle(resource)}
                              />
                            }
                          />
                          <TableCell
                            class={`${getPlatformTableCellClassForKind('text')} text-base-content`}
                          >
                            <span
                              class={`block max-w-full truncate${staleNotice() ? ' last-known-reading' : ''}`}
                              title={
                                staleNotice()
                                  ? `${attachmentSummary(attachments())} — ${staleNotice()?.detail}`
                                  : attachmentSummary(attachments())
                              }
                              data-attachments-reading={staleNotice() ? 'last-known' : 'current'}
                            >
                              {attachmentSummary(attachments())}
                              <Show when={staleNotice()}>
                                <span class="sr-only">, last known</span>
                              </Show>
                            </span>
                          </TableCell>
                          <TableCell
                            class={`${getPlatformTableCellClassForKind('text')} text-base-content`}
                          >
                            <span
                              class={`block max-w-full truncate ${dockerStateTextToneClass(
                                stateDisplay().variant,
                              )}${staleNotice() ? ' last-known-reading' : ''}`}
                              title={stateDisplay().title}
                              data-docker-network-state={stateDisplay().variant}
                              data-network-state-reading={staleNotice() ? 'last-known' : 'current'}
                            >
                              {stateDisplay().label}
                              <Show when={staleNotice()}>
                                <span class="sr-only">, last known</span>
                              </Show>
                            </span>
                          </TableCell>
                          <Show when={showSubnet()}>
                            <TableCell
                              class={`${getPlatformTableCellClassForKind('text')} text-base-content`}
                            >
                              <span class="block truncate" title={subnets()}>
                                {subnets()}
                              </span>
                            </TableCell>
                          </Show>
                          <Show when={showDriver()}>
                            <TableCell
                              class={`${getPlatformTableCellClassForKind('text')} text-base-content`}
                            >
                              {dockerTextValue(resource.docker?.driver)}
                            </TableCell>
                          </Show>
                          <Show when={showHost()}>
                            <TableCell
                              class={`${getPlatformTableCellClassForKind('text')} text-base-content`}
                            >
                              {hostIdentities().labelFor(resource)}
                            </TableCell>
                          </Show>
                        </TableRow>
                        <Show when={isExpanded()}>
                          <InlineDetailTableRow
                            cellId={detailRowId()}
                            colspan={visibleColumnCount()}
                            data-docker-network-detail-row={resource.id}
                          >
                            <DockerNativeDetailPanel
                              testId="docker-network-detail"
                              resource={resource}
                              status={indicator()}
                              summary={networkSummary(resource, attachments().length)}
                              sections={() => buildNetworkDetailSections(resource)}
                              onClose={() => drawer.close(resource)}
                            >
                              <AttachmentDetail rows={attachments()} />
                            </DockerNativeDetailPanel>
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
