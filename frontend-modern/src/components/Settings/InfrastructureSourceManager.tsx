import {
  For,
  Show,
  createMemo,
  createSignal,
  createUniqueId,
  onCleanup,
  onMount,
  type Accessor,
  type Component,
  type JSX,
} from 'solid-js';
import {
  AlertTriangle,
  ChevronDown,
  ChevronRight,
  Cpu,
  Plus,
  RotateCw,
  Search,
  SlidersHorizontal,
} from 'lucide-solid';
import { Button } from '@/components/shared/Button';
import { ExternalTextLink } from '@/components/shared/ExternalTextLink';
import { SearchInput } from '@/components/shared/SearchInput';
import { getAPIReadAccessErrorMessage } from '@/utils/apiAccessError';
import SettingsPanel from '@/components/shared/SettingsPanel';
import {
  Table,
  TableBody,
  TableCell,
  TableHead,
  TableHeader,
  TableRow,
} from '@/components/shared/Table';
import {
  getGroupedTableRowCellClass,
  getGroupedTableRowClass,
} from '@/components/shared/groupedTableRowPresentation';
import {
  connectionAgentPlatformFamilyLabel,
  connectionAgentVersionPresentation,
  infrastructureRowMonitoringPath,
  infrastructureSourcePresentation,
  surfaceLabel,
  type InfrastructureSourcePresentation,
  type InfrastructureSystemMemberRow,
  type InfrastructureSystemRow,
} from './connectionsTableModel';
import type { Connection } from '@/api/connections';
import { AGENT_WAITING_FOR_FIRST_REPORT_LABEL } from '@/utils/agentResources';
import type { DiscoveredServer, DiscoveryScanStatus } from './infrastructureSettingsModel';
import {
  getInfrastructureEmptyStateDetail,
  getInfrastructureEmptyStateSummary,
  getInfrastructureOnboardingProductPresentation,
  getInfrastructureSourceManagerProducts,
  getInfrastructureSourcePickerItemForRouteStep,
  type InfrastructureOnboardingConnectionType,
  type InfrastructureSourcePickerRouteStep,
} from '@/utils/infrastructureOnboardingPresentation';
import { CERTIFICATE_HELP_DOC_URL } from '@/utils/docsLinks';
import { getAgentHostProfileFamily } from '@/utils/platformSupportManifest';
import { useRelativeTimeNow } from '@/utils/relativeTimeClock';
import { ClusterAgentDeployDialog } from './ClusterAgentDeployDialog';

interface InfrastructureSourceManagerProps {
  rows: Accessor<readonly InfrastructureSystemRow[]>;
  inventoryLoading?: boolean;
  inventoryError?: unknown;
  onRetryInventory?: () => void;
  discoveredNodes: Accessor<readonly DiscoveredServer[]>;
  discoveryEnabled: boolean;
  discoveryScanStatus: Accessor<DiscoveryScanStatus>;
  readOnly: boolean;
  onAddSource?: (type: InfrastructureOnboardingConnectionType) => void;
  onAddSourceStep?: (step: InfrastructureSourcePickerRouteStep) => void;
  onAddInfrastructure?: () => void;
  onRunDiscovery?: () => void;
  onOpenDiscoverySettings?: () => void;
  onOpenConnection?: (row: InfrastructureSystemRow) => void;
  onOpenAgentDoctor?: (agentIds?: string[]) => void;
  onReviewDiscoveredSource?: (server: DiscoveredServer) => void;
}

// A connected system's name opens the page that shows its data (#2905).
// Underlined at rest: touch users get no hover hint, and the user in #2905 was
// not looking for something to click.
const MONITORING_LINK_CLASS =
  'text-blue-700 underline decoration-blue-700/40 underline-offset-2 hover:decoration-current focus-visible:decoration-current dark:text-blue-300 dark:decoration-blue-300/40';

// Per-section 'Add' shortcuts are demoted to ghost text buttons so the
// primary '+ Add infrastructure' CTA at the top of the page stays visually
// dominant. They retain the 1-click shortcut for users adding another node
// to an existing platform without competing with the primary CTA.
const addSectionButtonClass =
  'inline-flex min-h-11 items-center justify-center gap-1 rounded-sm px-2 py-0.5 text-xs font-medium text-blue-700 transition-colors hover:bg-blue-50 lg:min-h-0 dark:text-blue-300 dark:hover:bg-blue-950/30';
const discoveryRowClass =
  'border-b border-border-subtle bg-blue-50/30 hover:bg-blue-50/40 dark:bg-blue-950/10 dark:hover:bg-blue-950/20';
const discoveryScanTargetLabel = 'Proxmox VE, Proxmox Backup Server, and Proxmox Mail Gateway APIs';
// The system column shows just the name on a single line. The OS / version
// (standalone) or cluster identity (cluster) descriptor that used to sit on a
// second line moves into the name's hover title, so every row stays one line
// like the platform overview tables. Discovery rows already fold version into
// the name title the same way.
const rowSystemTitle = (row: InfrastructureSystemRow): string => {
  const detail = row.isCluster ? row.subtitle : row.identitySubtitle;
  return detail ? `${row.name} · ${detail}` : row.name;
};

const memberSystemTitle = (member: InfrastructureSystemMemberRow): string => {
  const details = [
    member.subtitle,
    member.nativeName && member.nativeName !== member.name
      ? `Proxmox node ${member.nativeName}`
      : undefined,
  ].filter(Boolean);
  return details.length > 0 ? `${member.name} · ${details.join(' · ')}` : member.name;
};
// The connected-systems table sets `min-w-[820px]`; switch to the card
// layout whenever the measured container can't fit that, otherwise the
// table renders but overflows horizontally inside the settings panel.
const CARD_LAYOUT_MAX_WIDTH_PX = 819;

// Narrow list: one short ruled row per system with aligned columns (system,
// status, last seen). The whole row opens the rest, as on the Docker and Agent
// Doctor pages, so a long list scans like a table. The lines use `border`, not
// `border-subtle`, which matches the surface colour in the dark theme and would
// leave the rows undivided.
const LIST_INSET_CLASS = 'px-2.5 sm:px-4';
const LIST_COLUMNS_CLASS =
  'grid grid-cols-[1rem_minmax(0,1fr)_6rem_3.5rem] items-center gap-x-2 sm:grid-cols-[1rem_minmax(0,1fr)_10rem_6rem]';
const LIST_ATTENTION_COLUMNS_CLASS = 'grid grid-cols-[1rem_minmax(0,1fr)] items-center gap-x-2';
const LIST_LINE_CLASS = `${LIST_INSET_CLASS} flex min-h-11 items-center justify-between gap-2 border-b border-border py-1.5 text-xs`;
const LIST_ACTION_CLASS = 'min-h-11 shrink-0 lg:min-h-0';
const LIST_LINK_BUTTON_CLASS =
  'inline-flex min-h-11 items-center justify-center rounded-md border border-border bg-surface px-3 text-xs font-medium text-base-content hover:bg-surface-hover lg:min-h-8';
// A short list needs no filter, and the space goes to the systems.
const FILTER_MIN_SYSTEMS = 6;
const LIST_GROUP_HEADER_CLASS = `${LIST_INSET_CLASS} flex items-center justify-between gap-2 border-b border-border bg-[var(--color-grouped-table-row-bg)]`;

const sortRows = (rows: readonly InfrastructureSystemRow[]): InfrastructureSystemRow[] =>
  [...rows].sort((left, right) => left.name.localeCompare(right.name));

const sortDiscoveredNodes = (nodes: readonly DiscoveredServer[]): DiscoveredServer[] =>
  [...nodes].sort((left, right) => {
    const leftLabel = (left.hostname || left.ip).toLowerCase();
    const rightLabel = (right.hostname || right.ip).toLowerCase();
    return leftLabel.localeCompare(rightLabel);
  });

const matchesInfrastructureRow = (row: InfrastructureSystemRow, query: string): boolean => {
  const tokens = query.split(/\s+/).filter(Boolean);
  if (tokens.length === 0) return true;
  const haystack = [
    row.name,
    row.host,
    row.ownerType,
    row.subtitle,
    row.identitySubtitle,
    row.statusLabel,
    row.coverageLabels.join(' '),
    row.connection.address,
    row.connection.agentIdentity?.hostProfile,
    row.proxyRoute?.mode === 'agent-proxy'
      ? 'agent proxy'
      : row.proxyRoute?.mode === 'direct'
        ? 'direct'
        : undefined,
    row.proxyRoute?.agentLabel,
    row.proxyRoute?.agentId,
    row.problem?.label,
    ...row.members.flatMap((member) => [member.name, member.nativeName, member.host]),
  ]
    .filter(Boolean)
    .join(' ')
    .toLowerCase();
  return tokens.every((token) => haystack.includes(token));
};

const matchesDiscoveredServer = (server: DiscoveredServer, query: string): boolean => {
  const tokens = query.split(/\s+/).filter(Boolean);
  if (tokens.length === 0) return true;
  const haystack = [server.hostname, server.ip, server.type, server.version, String(server.port)]
    .filter(Boolean)
    .join(' ')
    .toLowerCase();
  return tokens.every((token) => haystack.includes(token));
};

const normalizeDiscoveryTimestamp = (value?: number): number | undefined => {
  if (typeof value !== 'number' || !Number.isFinite(value) || value <= 0) {
    return undefined;
  }

  return value < 1_000_000_000_000 ? value * 1000 : value;
};

const formatRelativeTimestamp = (value: number | undefined, now: number): string | undefined => {
  const timestamp = normalizeDiscoveryTimestamp(value);
  if (!timestamp) return undefined;

  const diff = Math.max(0, now - timestamp);
  const sec = Math.floor(diff / 1000);
  if (sec < 60) return `${sec}s ago`;
  const min = Math.floor(sec / 60);
  if (min < 60) return `${min}m ago`;
  const hr = Math.floor(min / 60);
  if (hr < 24) return `${hr}h ago`;
  const days = Math.floor(hr / 24);
  return `${days}d ago`;
};

const discoverySubnetLabel = (status: DiscoveryScanStatus): string => {
  const subnet = status.subnet?.trim();
  if (!subnet || subnet.toLowerCase() === 'auto') {
    return 'auto-detected networks';
  }
  return subnet;
};

const discoveryErrorSummary = (errors?: readonly string[]): string | undefined => {
  const normalized = (errors ?? []).map((error) => error.trim()).filter(Boolean);
  if (normalized.length === 0) return undefined;
  if (normalized.length === 1) return normalized[0];
  return `${normalized.length} scan issues reported`;
};

const discoveredServerName = (server: DiscoveredServer): string =>
  server.hostname?.trim() || server.ip;

const discoveredServerEndpoint = (server: DiscoveredServer): string =>
  `https://${server.hostname?.trim() || server.ip}:${server.port}`;

const discoveredCoverageText = (server: DiscoveredServer): string => {
  const keys = getInfrastructureOnboardingProductPresentation(server.type).defaultSurfaceKeys;
  if (keys.length === 0) return '';
  return keys.map(surfaceLabel).join(', ');
};

const agentMethodTitleFor = (row: InfrastructureSystemRow): string | undefined => {
  const agentConnections = row.attachedConnections.filter(
    (connection) => connection.type === 'agent',
  );
  if (row.connection.type === 'agent') {
    agentConnections.unshift(row.connection);
  }
  if (agentConnections.length === 0) return undefined;
  if (agentConnections.length === 1) {
    return connectionAgentVersionPresentation(agentConnections[0])?.title ?? 'Pulse Agent attached';
  }
  return `${agentConnections.length} Pulse Agent attachments`;
};

const memberMethodTitleFor = (
  row: InfrastructureSystemRow,
  memberIndex: number,
): string | undefined => {
  const member = row.members[memberIndex];
  if (!member?.agentConnection) return undefined;
  return (
    connectionAgentVersionPresentation(member.agentConnection)?.title ??
    'Pulse Agent attached to cluster member'
  );
};

// Cluster member rows describe nodes reached through the cluster's single API
// connection. Repeating the connection-level "API" badge on every node reads
// as per-node API credentials (#1493), so member rows only badge sources that
// are actually node-local: an attached Pulse Agent. API-only members render a
// muted dash with an explanatory tooltip instead.
const MEMBER_SHARED_API_TITLE =
  "Monitored through the cluster's API connection. One connection covers every node in the cluster.";

const memberMethodPresentation = (
  member: InfrastructureSystemMemberRow,
): InfrastructureSourcePresentation | null => {
  if (member.source === 'api') return null;
  if (member.source === 'both') return infrastructureSourcePresentation('agent');
  return infrastructureSourcePresentation(member.source);
};

interface SetupConfidenceAction {
  label: string;
  onClick: () => void;
}

interface ConfiguredSourceGroup {
  id: string;
  label: string;
  actionLabel: string;
  actionType: InfrastructureOnboardingConnectionType;
  actionStep?: InfrastructureSourcePickerRouteStep;
  rows: InfrastructureSystemRow[];
}

// A partial read is a warning on a reachable source; any other error is an
// outage and keeps the critical treatment.
const rowErrorBannerClass = (row: InfrastructureSystemRow): string =>
  (row.lastErrorTone ?? (row.problem?.tone === 'critical' ? 'critical' : 'warning')) === 'warning'
    ? 'rounded-md border border-amber-300 bg-amber-50 px-3 py-2 text-xs text-amber-800 dark:border-amber-900/25 dark:bg-amber-950/25 dark:text-amber-200'
    : 'rounded-md border border-rose-300 bg-rose-50 px-3 py-2 text-xs text-rose-800 dark:border-rose-900/25 dark:bg-rose-950/25 dark:text-rose-200';

const CertificateHelpLink: Component<{ row: InfrastructureSystemRow }> = (props) => (
  <Show when={props.row.lastErrorIsCertificate}>
    <ExternalTextLink href={CERTIFICATE_HELP_DOC_URL} variant="inlineInherit">
      How to fix certificate errors
    </ExternalTextLink>
  </Show>
);

const formatCount = (count: number, noun: string): string =>
  `${count} ${noun}${count === 1 ? '' : 's'}`;

const rowCoverageText = (row: InfrastructureSystemRow): string => {
  const coverage = row.coverageLabels.join(', ');
  if (!row.apiScopeOff) return coverage;
  return coverage ? `All API scope options off · ${coverage}` : 'All API scope options off';
};

interface RowProxyRoutePresentation {
  badgeLabel?: string;
  badgeClassName?: string;
  detail: string;
  detailClassName: string;
  title: string;
}

const rowProxyRoutePresentation = (
  row: InfrastructureSystemRow,
): RowProxyRoutePresentation | null => {
  const route = row.proxyRoute;
  if (!route) return null;
  if (route.mode === 'agent-proxy') {
    const label = route.agentLabel || route.agentId || 'Pulse Agent';
    const status = route.agentReporting ? 'reporting' : (route.agentState ?? 'not reporting');
    return {
      badgeLabel: 'Agent proxy',
      badgeClassName: route.agentReporting
        ? 'inline-flex items-center rounded-full bg-sky-100 px-1.5 py-0.5 text-[10px] font-medium text-sky-800 dark:bg-sky-950/40 dark:text-sky-200'
        : 'inline-flex items-center rounded-full bg-amber-100 px-1.5 py-0.5 text-[10px] font-medium text-amber-800 dark:bg-amber-900/25 dark:text-amber-200',
      detail: `Selected: ${label} (agent ${status})`,
      detailClassName: route.agentReporting
        ? 'text-[11px] text-sky-700 dark:text-sky-300 wrap-anywhere'
        : 'text-[11px] text-amber-700 dark:text-amber-300 wrap-anywhere',
      title: `Pulse Agent ${label} is configured for outbound Proxmox API polling. Agent status does not confirm the polling route.`,
    };
  }
  return {
    detail: 'Direct API selected',
    detailClassName: 'text-[11px] text-muted',
    title: 'Configured to poll the Proxmox API directly from the Pulse server.',
  };
};

const rowHasApiCoverage = (row: InfrastructureSystemRow): boolean =>
  row.source === 'api' ||
  row.source === 'both' ||
  row.members.some((member) => member.source === 'api' || member.source === 'both');

const rowHasAgentCoverage = (row: InfrastructureSystemRow): boolean =>
  row.source === 'agent' ||
  row.source === 'both' ||
  row.attachedConnections.some((connection) => connection.type === 'agent') ||
  row.members.some(
    (member) => member.source === 'agent' || member.source === 'both' || member.agentConnection,
  );

const memberHasAgentCoverage = (member: InfrastructureSystemMemberRow): boolean =>
  member.source === 'agent' || member.source === 'both' || Boolean(member.agentConnection);

const missingAgentMembers = (row: InfrastructureSystemRow): InfrastructureSystemMemberRow[] => {
  if (row.ownerType !== 'pve' || !row.isCluster) return [];
  return row.members.filter((member) => !memberHasAgentCoverage(member));
};

// A cluster is not fully covered when even one node lacks its local agent.
// Checking only the parent source hides onboarding as soon as the first member
// reports, which makes a partly instrumented cluster look complete.
const rowNeedsAgentCoverage = (row: InfrastructureSystemRow): boolean => {
  if (row.ownerType !== 'pve' || !rowHasApiCoverage(row)) return false;
  if (row.isCluster) return missingAgentMembers(row).length > 0;
  return !rowHasAgentCoverage(row);
};

const missingAgentTargetNames = (row: InfrastructureSystemRow): string[] => {
  if (!rowNeedsAgentCoverage(row)) return [];
  if (!row.isCluster) return [row.name];
  return missingAgentMembers(row).map((member) => member.name);
};

const missingAgentCoverageLabel = (row: InfrastructureSystemRow): string => {
  const count = missingAgentMembers(row).length;
  return row.isCluster
    ? `${formatCount(count, 'node')} ${count === 1 ? 'needs' : 'need'} host telemetry`
    : 'Host telemetry not installed';
};

const installAgentActionLabel = (row: InfrastructureSystemRow): string => {
  const count = missingAgentMembers(row).length;
  return row.isCluster
    ? `Install agents on ${formatCount(count, 'uncovered node')} in ${row.name}`
    : `Install agent on ${row.name}`;
};

export const agentConnectionIDsForInfrastructureRow = (
  row: InfrastructureSystemRow,
  updatesOnly = false,
): string[] => {
  const connections = [
    row.connection,
    ...row.attachedConnections,
    ...row.members.map((member) => member.agentConnection).filter(Boolean),
  ];
  return Array.from(
    new Set(
      connections
        .filter(
          (connection) =>
            connection?.type === 'agent' &&
            (!updatesOnly ||
              Boolean(connection.agentUpdateAvailable) ||
              connection.fleet?.versionDrift === 'behind'),
        )
        .map((connection) => connection!.id),
    ),
  ).sort((left, right) => left.localeCompare(right));
};

// Labels of a connection that works, that the user paused, or that has not
// reported for the first time yet. Every other status is a fault.
const SETTLED_STATUS_LABELS: ReadonlySet<string> = new Set([
  'Active',
  'Paused',
  'Pending',
  AGENT_WAITING_FOR_FIRST_REPORT_LABEL,
]);

const memberNeedsAttention = (member: InfrastructureSystemMemberRow): boolean =>
  Boolean(member.problem) || !SETTLED_STATUS_LABELS.has(member.statusLabel);

const rowNeedsAttention = (row: InfrastructureSystemRow): boolean =>
  row.enabled &&
  (Boolean(row.problem || row.lastErrorMessage) ||
    !SETTLED_STATUS_LABELS.has(row.statusLabel) ||
    row.members.some(memberNeedsAttention));

const PROBLEM_BADGE_CLASS = {
  critical: 'bg-rose-100 text-rose-800 dark:bg-rose-900/25 dark:text-rose-200',
  warning: 'bg-amber-100 text-amber-800 dark:bg-amber-900/25 dark:text-amber-200',
} as const;

// The fault in a few words. The row shows only this; `rowProblemSentences`
// holds the explanation, which the person opens.
const rowProblemBadge = (row: InfrastructureSystemRow): { label: string; className: string } => {
  const affected = row.members.filter(memberNeedsAttention);
  if (!row.lastErrorMessage && !row.problem && affected.length > 0) {
    const states = new Set(affected.map((member) => member.problem?.label ?? member.statusLabel));
    const members = formatCount(affected.length, row.ownerType === 'vmware' ? 'host' : 'node');
    const [state] = states;
    const shared = states.size === 1 && !affected.some((member) => member.problem);
    return {
      label: shared
        ? `${members} ${state.toLowerCase()}`
        : `${members} ${affected.length === 1 ? 'needs' : 'need'} attention`,
      className: PROBLEM_BADGE_CLASS.warning,
    };
  }
  if (SETTLED_STATUS_LABELS.has(row.statusLabel)) {
    if (row.problem) {
      return {
        label: row.problem.label,
        className: PROBLEM_BADGE_CLASS[row.problem.tone === 'critical' ? 'critical' : 'warning'],
      };
    }
    if (row.lastErrorMessage) {
      return row.lastErrorTone === 'warning'
        ? { label: 'Partial data', className: PROBLEM_BADGE_CLASS.warning }
        : { label: 'Connection problem', className: PROBLEM_BADGE_CLASS.critical };
    }
  }
  return { label: row.statusLabel, className: row.statusClassName };
};

const hasProblemText = (row: InfrastructureSystemRow): boolean =>
  Boolean(row.problem || row.lastErrorMessage);

// The full explanation. Empty when only nodes are at fault, because the opened
// row lists each node with its own status.
const rowProblemSentences = (row: InfrastructureSystemRow): string[] => {
  const sentences: string[] = [];
  if (row.lastErrorMessage) sentences.push(row.lastErrorMessage);
  if (row.problem) {
    sentences.push([row.problem.label, row.problem.detail].filter(Boolean).join(': '));
  }
  if (sentences.length > 0 || row.members.some(memberNeedsAttention)) return sentences;
  if (row.statusLabel === 'Stale') {
    return [row.isAgent ? 'The agent stopped reporting.' : 'Readings stopped arriving.'];
  }
  return [row.connection.stateReason || 'Pulse is not getting current readings.'];
};

// Agents behind a row's fault. Empty when the fault is in the API connection.
const faultyAgentIDs = (row: InfrastructureSystemRow): string[] => {
  if (row.isAgent) return [row.connection.id];
  if (row.lastErrorMessage) return [];
  return [...row.attachedConnections, ...row.members.map((member) => member.agentConnection)]
    .filter(
      (connection): connection is Connection =>
        connection?.type === 'agent' &&
        connection.state !== 'active' &&
        connection.state !== 'paused',
    )
    .map((connection) => connection.id)
    .filter((id, index, ids) => ids.indexOf(id) === index);
};

const agentHostProfileRouteStep = (
  row: InfrastructureSystemRow,
): InfrastructureSourcePickerRouteStep | null => {
  if (row.connection.type !== 'agent') return null;
  const hostProfile = row.connection.agentIdentity?.hostProfile?.trim().toLowerCase();
  if (!hostProfile) return null;
  return getInfrastructureSourcePickerItemForRouteStep(hostProfile)?.routeStep ?? null;
};

const agentHostProfileGroupLabel = (row: InfrastructureSystemRow): string | null => {
  if (row.connection.type !== 'agent') return null;
  return (
    getAgentHostProfileFamily(row.connection.agentIdentity?.hostProfile) ??
    connectionAgentPlatformFamilyLabel(row.connection.agentIdentity) ??
    null
  );
};

export const InfrastructureSourceManager: Component<InfrastructureSourceManagerProps> = (props) => {
  let layoutContainerRef: HTMLDivElement | undefined;
  const [searchQuery, setSearchQuery] = createSignal('');
  const products = createMemo(() => getInfrastructureSourceManagerProducts());
  const inventoryReadUncertain = () => Boolean(props.inventoryLoading || props.inventoryError);
  const infrastructureRows = createMemo(() =>
    props.rows().filter((row) => row.ownerType !== 'availability'),
  );
  const normalizedSearchQuery = createMemo(() => searchQuery().trim().toLowerCase());
  const hasSearchQuery = createMemo(() => normalizedSearchQuery().length > 0);
  const filteredInfrastructureRows = createMemo(() => {
    const query = normalizedSearchQuery();
    return query
      ? infrastructureRows().filter((row) => matchesInfrastructureRow(row, query))
      : infrastructureRows();
  });
  const filteredDiscoveredNodes = createMemo(() => {
    const nodes = inventoryReadUncertain() ? [] : props.discoveredNodes();
    const query = normalizedSearchQuery();
    return query ? nodes.filter((server) => matchesDiscoveredServer(server, query)) : nodes;
  });

  const groupedConfiguredRows = createMemo(() => {
    const next = new Map<InfrastructureOnboardingConnectionType, InfrastructureSystemRow[]>();
    for (const product of products()) {
      next.set(product.type, []);
    }

    for (const row of filteredInfrastructureRows()) {
      const productRows = next.get(row.ownerType as InfrastructureOnboardingConnectionType);
      if (!productRows) continue;
      productRows.push(row);
    }

    for (const [type, rows] of next.entries()) {
      next.set(type, sortRows(rows));
    }

    return next;
  });

  const groupedDiscoveredRows = createMemo(() => {
    const next = new Map<InfrastructureOnboardingConnectionType, DiscoveredServer[]>();
    for (const product of products()) {
      next.set(product.type, []);
    }

    // A failed inventory cannot establish that a discovered system is new.
    for (const server of filteredDiscoveredNodes()) {
      const productRows = next.get(server.type as InfrastructureOnboardingConnectionType);
      if (!productRows) continue;
      productRows.push(server);
    }

    for (const [type, rows] of next.entries()) {
      next.set(type, sortDiscoveredNodes(rows));
    }

    return next;
  });

  const sortedProducts = createMemo(() =>
    products().filter((product) => {
      const configuredCount = groupedConfiguredRows().get(product.type)?.length ?? 0;
      const discoveredCount = groupedDiscoveredRows().get(product.type)?.length ?? 0;
      return configuredCount + discoveredCount > 0;
    }),
  );

  const configuredSourceGroupsForProduct = (
    product: ReturnType<typeof getInfrastructureSourceManagerProducts>[number],
    rows: readonly InfrastructureSystemRow[],
  ): ConfiguredSourceGroup[] => {
    if (product.type !== 'agent') {
      return [
        {
          id: product.type,
          label: product.label,
          actionLabel: product.actionLabel,
          actionType: product.type,
          rows: [...rows],
        },
      ];
    }

    const profileGroups = new Map<string, ConfiguredSourceGroup>();
    const genericRows: InfrastructureSystemRow[] = [];

    for (const row of rows) {
      const profileLabel = agentHostProfileGroupLabel(row);
      const profileStep = agentHostProfileRouteStep(row);
      if (!profileLabel) {
        genericRows.push(row);
        continue;
      }

      const groupKey = profileLabel.toLowerCase();
      const existing = profileGroups.get(groupKey);
      if (existing) {
        existing.rows.push(row);
        continue;
      }

      profileGroups.set(groupKey, {
        id: `agent-profile:${groupKey}`,
        label: profileLabel,
        actionLabel: `Add ${profileLabel}`,
        actionType: product.type,
        actionStep: profileStep ?? undefined,
        rows: [row],
      });
    }

    return [
      ...Array.from(profileGroups.values()).sort((left, right) =>
        left.label.localeCompare(right.label),
      ),
      ...(genericRows.length > 0
        ? [
            {
              id: product.type,
              label: product.label,
              actionLabel: product.actionLabel,
              actionType: product.type,
              rows: genericRows,
            },
          ]
        : []),
    ];
  };

  const fallbackConfiguredGroupForProduct = (
    product: ReturnType<typeof getInfrastructureSourceManagerProducts>[number],
  ): ConfiguredSourceGroup => ({
    id: product.type,
    label: product.label,
    actionLabel: product.actionLabel,
    actionType: product.type,
    rows: [],
  });

  const visibleSourceGroupsForProduct = (
    product: ReturnType<typeof getInfrastructureSourceManagerProducts>[number],
    configuredGroups: readonly ConfiguredSourceGroup[],
    hasDiscoveredRows: boolean,
  ): ConfiguredSourceGroup[] => {
    const groups = [...configuredGroups];
    const hasFallbackGroup = groups.some((group) => group.id === product.type);
    if (groups.length === 0 || (hasDiscoveredRows && !hasFallbackGroup)) {
      groups.push(fallbackConfiguredGroupForProduct(product));
    }
    return groups;
  };

  const handleGroupAddSource = (group: ConfiguredSourceGroup) => {
    if (group.actionStep && props.onAddSourceStep) {
      props.onAddSourceStep(group.actionStep);
      return;
    }
    props.onAddSource?.(group.actionType);
  };

  const handleInstallAgentShortcut = () => {
    if (props.onAddSourceStep) {
      props.onAddSourceStep('linux-host');
      return;
    }
    props.onAddSource?.('agent');
  };

  // Cluster members are installed in one step when a sibling already runs
  // the agent: Pulse asks that agent to install on its peers, so there is no
  // per-host token to copy. Clusters without a reporting agent, and standalone
  // hosts, keep the scoped manual installer.
  const [clusterDeploy, setClusterDeploy] = createSignal<{
    clusterName: string;
    nodeName?: string;
  } | null>(null);
  const canInstallFromCluster = (row: InfrastructureSystemRow): boolean =>
    !props.readOnly &&
    row.isCluster &&
    Boolean(row.clusterName) &&
    row.members.some((member) => Boolean(member.agentConnection));
  const handleInstallAgent = (
    row: InfrastructureSystemRow,
    member?: InfrastructureSystemMemberRow,
  ) => {
    if (canInstallFromCluster(row)) {
      setClusterDeploy({
        clusterName: row.clusterName!,
        nodeName: member?.nativeName || member?.name,
      });
      return;
    }
    handleInstallAgentShortcut();
  };

  const hasAnyConfigured = createMemo(() => infrastructureRows().length > 0);
  const hasAnyDiscovered = createMemo(() => props.discoveredNodes().length > 0);

  const rowInteractive = (row: InfrastructureSystemRow): boolean =>
    !props.readOnly && Boolean(props.onOpenConnection) && (row.canEdit || row.isAgent);

  const actionColumnVisible = () => !props.readOnly;
  // Actions holds Manage (about 96px with padding) and, on a row missing agent
  // coverage, an install button beside it. Reserving the wide column only when
  // a row shows that button leaves Health room for its state, the Agent update
  // badge and the last-seen time on one line.
  const actionColumnShowsInstall = createMemo(
    () =>
      Boolean(props.onAddSourceStep || props.onAddSource) &&
      infrastructureRows().some((row) => rowNeedsAgentCoverage(row)),
  );
  const now = useRelativeTimeNow();
  const lastDiscoveryResultText = createMemo(() =>
    formatRelativeTimestamp(props.discoveryScanStatus().lastResultAt, now()),
  );
  const connectedSystemCount = createMemo(() => infrastructureRows().length);
  const agentConnectionIds = createMemo(() =>
    Array.from(
      new Set(infrastructureRows().flatMap((row) => agentConnectionIDsForInfrastructureRow(row))),
    ),
  );
  const discoveredCandidateCount = createMemo(() => props.discoveredNodes().length);
  // Scoped to Proxmox VE: PBS/PMG/TrueNAS/etc. are fully covered by their
  // own API and don't benefit from a paired agent in the way PVE hosts do
  // (where the agent adds temps, SMART, host identity). Counting them here
  // would create "Needs agent" pressure for systems that need nothing.
  const uncoveredAgentTargets = createMemo(() =>
    infrastructureRows().flatMap((row) => missingAgentTargetNames(row)),
  );
  const uncoveredAgentTargetCount = createMemo(() => uncoveredAgentTargets().length);
  // Counters read directly off the row state the user sees: a row is live
  // when its status is "Active" and needs attention when its derived
  // problem (or any member's) is non-empty. Going via signal predicates
  // duplicated the rollup logic and could disagree with what was rendered.
  const liveFleetSystemCount = createMemo(
    () => infrastructureRows().filter((row) => row.statusLabel === 'Active').length,
  );
  const fleetAttentionSystemCount = createMemo(
    () =>
      infrastructureRows().filter(
        (row) => Boolean(row.problem) || row.members.some((member) => member.problem),
      ).length,
  );
  // Outdated agents are maintenance rather than attention (see
  // FleetGovernanceSignal.maintenance); the band still counts them once.
  const agentUpdateTotal = createMemo(() =>
    infrastructureRows().reduce((total, row) => total + row.agentUpdateCount, 0),
  );
  const discoveryMonitorTitle = createMemo(() => {
    const status = props.discoveryScanStatus();
    if (status.scanning) return 'Scanning';
    if (discoveredCandidateCount() > 0) {
      return `${discoveredCandidateCount()} to review`;
    }
    if (!props.discoveryEnabled) return 'Off';
    if (discoveryErrorSummary(status.errors)) return 'Needs attention';
    return 'Ready';
  });
  const discoveryMonitorDetail = createMemo(() => {
    const status = props.discoveryScanStatus();
    const subnet = discoverySubnetLabel(status);
    const errors = discoveryErrorSummary(status.errors);
    if (status.scanning) {
      return `Pulse is scanning ${subnet} for ${discoveryScanTargetLabel}. Candidates appear below for review before anything is added.`;
    }
    if (discoveredCandidateCount() > 0) {
      const found = `${formatCount(discoveredCandidateCount(), 'candidate')} found on ${subnet}.`;
      if (props.readOnly) return found;
      return `${found} Review and add credentials before Pulse starts monitoring ${discoveredCandidateCount() === 1 ? 'it' : 'them'}.`;
    }
    if (!props.discoveryEnabled) {
      return `Enable discovery to scan configured networks for ${discoveryScanTargetLabel}.`;
    }
    // The warning line below this one names the problem.
    if (errors) {
      return 'The last scan did not finish cleanly. Check the scanned networks in Settings, then run discovery again.';
    }
    if (lastDiscoveryResultText()) {
      return `Last scan checked ${subnet} ${lastDiscoveryResultText()} and found no unattached platform APIs.`;
    }
    return `Run discovery to look for unattached ${discoveryScanTargetLabel} on the configured networks.`;
  });
  const discoveryMonitorMeta = createMemo(() => {
    const status = props.discoveryScanStatus();
    if (status.scanning && status.lastScanStartedAt) {
      return `Started ${formatRelativeTimestamp(status.lastScanStartedAt, now()) ?? 'just now'}`;
    }
    if (lastDiscoveryResultText()) return `Last scanned ${lastDiscoveryResultText()}`;
    // Off with no result says nothing more than the Off badge beside it. A
    // manual scan's result is not stored server-side, so after a reload "never
    // scanned" could be false; "no result yet" is true either way.
    return props.discoveryEnabled ? 'No scan result yet' : '';
  });
  // Follow-up action for systems that are already connected. With none
  // connected the page-header 'Add infrastructure' button is the one way in,
  // so this band offers nothing rather than a second button for the same job.
  const setupConfidenceAction = createMemo<SetupConfidenceAction | undefined>(() => {
    if (uncoveredAgentTargetCount() > 0 && (props.onAddSourceStep || props.onAddSource)) {
      // When every uncovered host sits in one cluster that can install from a
      // sibling, the summary action opens that one-step install directly.
      const uncoveredRows = infrastructureRows().filter((row) => rowNeedsAgentCoverage(row));
      const soleCluster =
        uncoveredRows.length === 1 && canInstallFromCluster(uncoveredRows[0])
          ? uncoveredRows[0]
          : undefined;
      return {
        label: uncoveredAgentTargetCount() === 1 ? 'Install agent' : 'Install agents',
        onClick: soleCluster ? () => handleInstallAgent(soleCluster) : handleInstallAgentShortcut,
      };
    }

    return undefined;
  });
  const [layoutWidth, setLayoutWidth] = createSignal(
    typeof window !== 'undefined' ? window.innerWidth : 1024,
  );
  const [expandedSystemIds, setExpandedSystemIds] = createSignal<ReadonlySet<string>>(new Set());

  const membersExpanded = (row: InfrastructureSystemRow): boolean =>
    expandedSystemIds().has(row.id);

  // Table rows whose problem explanation is open.
  const [openProblemIds, setOpenProblemIds] = createSignal<ReadonlySet<string>>(new Set());
  const toggleProblem = (id: string) =>
    setOpenProblemIds((current) => {
      const next = new Set(current);
      if (!next.delete(id)) next.add(id);
      return next;
    });

  const toggleMembers = (row: InfrastructureSystemRow) => {
    setExpandedSystemIds((current) => {
      const next = new Set(current);
      if (next.has(row.id)) {
        next.delete(row.id);
      } else {
        next.add(row.id);
      }
      return next;
    });
  };

  const updateLayoutWidth = (width: number) => {
    if (!Number.isFinite(width) || width <= 0) return;
    setLayoutWidth(Math.round(width));
  };

  const measureLayoutWidth = () => {
    const width = layoutContainerRef?.getBoundingClientRect().width;
    if (typeof width === 'number') {
      updateLayoutWidth(width);
    }
  };

  onMount(() => {
    measureLayoutWidth();

    if (typeof ResizeObserver === 'undefined' || !layoutContainerRef) {
      const handleResize = () => measureLayoutWidth();
      window.addEventListener('resize', handleResize);
      onCleanup(() => window.removeEventListener('resize', handleResize));
      return;
    }

    const observer = new ResizeObserver((entries) => {
      const entryWidth = entries[0]?.contentRect.width;
      if (typeof entryWidth === 'number') {
        updateLayoutWidth(entryWidth);
        return;
      }
      measureLayoutWidth();
    });
    observer.observe(layoutContainerRef);
    onCleanup(() => observer.disconnect());
  });
  const useCardLayout = createMemo(() => layoutWidth() <= CARD_LAYOUT_MAX_WIDTH_PX);

  const discoveryCompact = createMemo(() => {
    const status = props.discoveryScanStatus();
    if (status.scanning || discoveredCandidateCount() > 0) return false;
    const errors = discoveryErrorSummary(status.errors);
    if (props.readOnly)
      return !props.discoveryEnabled || Boolean(errors) || !lastDiscoveryResultText();
    return !props.discoveryEnabled && !errors && hasAnyConfigured();
  });

  const discoveryMonitorBand = () => (
    <section
      aria-label="Discover Proxmox systems"
      class={`${LIST_INSET_CLASS} border-b border-border py-3`}
    >
      <div
        class={`flex gap-3 lg:flex-row lg:items-center lg:justify-between ${discoveryCompact() ? 'flex-row items-center justify-between' : 'flex-col'}`}
      >
        <div class="min-w-0 flex-1">
          <Show when={!discoveryCompact() && !props.readOnly}>
            <div class="text-[11px] font-medium uppercase tracking-[0.08em] text-muted">
              Optional setup
            </div>
          </Show>
          <div class={`${discoveryCompact() ? '' : 'mt-1 '}flex flex-wrap items-center gap-2`}>
            <h3 class="flex items-center gap-2 text-sm font-semibold text-base-content">
              <Search class="h-4 w-4 text-blue-600 dark:text-blue-300" aria-hidden="true" />
              Discover Proxmox systems
            </h3>
            {/* Only the state is live: the scan age beside it changes every second. */}
            <span
              role="status"
              class={`inline-flex items-center rounded-full px-2 py-0.5 text-[11px] font-medium ${
                props.discoveryScanStatus().scanning
                  ? 'bg-blue-100 text-blue-800 dark:bg-blue-950/40 dark:text-blue-200'
                  : discoveryErrorSummary(props.discoveryScanStatus().errors)
                    ? 'bg-amber-100 text-amber-800 dark:bg-amber-950/40 dark:text-amber-200'
                    : props.discoveryEnabled
                      ? 'bg-emerald-100 text-emerald-800 dark:bg-emerald-950/40 dark:text-emerald-200'
                      : 'border border-border bg-surface-alt text-muted'
              }`}
            >
              {discoveryMonitorTitle()}
            </span>
            <Show when={discoveryMonitorMeta()}>
              <span class="text-xs text-muted">{discoveryMonitorMeta()}</span>
            </Show>
          </div>
          <Show when={!discoveryCompact()}>
            <p class="mt-1 max-w-4xl text-xs leading-5 text-muted">{discoveryMonitorDetail()}</p>
          </Show>
          <Show when={discoveryErrorSummary(props.discoveryScanStatus().errors)}>
            {(summary) => (
              <div class="mt-2 flex items-start gap-2 text-xs text-amber-800 dark:text-amber-200">
                <AlertTriangle class="mt-0.5 h-3.5 w-3.5 shrink-0" aria-hidden="true" />
                <span>{summary()}</span>
              </div>
            )}
          </Show>
        </div>

        <Show when={!props.readOnly}>
          <div class="flex flex-wrap gap-2 lg:justify-end">
            <Show when={discoveredCandidateCount() > 0 && props.onReviewDiscoveredSource}>
              <Button
                type="button"
                variant="primary"
                size="mdCompact"
                class="min-h-11 gap-2 lg:min-h-9"
                onClick={() => props.onReviewDiscoveredSource?.(props.discoveredNodes()[0])}
              >
                <Search class="h-4 w-4" aria-hidden="true" />
                {discoveredCandidateCount() === 1 ? 'Review candidate' : 'Review first candidate'}
              </Button>
            </Show>
            <Show when={props.discoveryEnabled && props.onRunDiscovery}>
              <Button
                type="button"
                variant={discoveredCandidateCount() > 0 ? 'secondary' : 'primary'}
                size="mdCompact"
                class="min-h-11 gap-2 lg:min-h-9"
                onClick={props.onRunDiscovery}
                disabled={props.discoveryScanStatus().scanning}
                title={`Scan configured networks for reachable ${discoveryScanTargetLabel}. Discovered candidates appear here for review before they are added.`}
              >
                <RotateCw
                  class={`h-4 w-4 ${props.discoveryScanStatus().scanning ? 'animate-spin' : ''}`}
                  aria-hidden="true"
                />
                {props.discoveryScanStatus().scanning ? 'Scanning...' : 'Run discovery'}
              </Button>
            </Show>
            <Show when={props.onOpenDiscoverySettings}>
              <Button
                type="button"
                variant="secondary"
                size="mdCompact"
                class="min-h-11 gap-2 lg:min-h-9"
                onClick={props.onOpenDiscoverySettings}
                title={`Configure which networks Pulse scans for ${discoveryScanTargetLabel}.`}
              >
                <SlidersHorizontal class="h-4 w-4" aria-hidden="true" />
                <Show when={!props.discoveryEnabled} fallback="Settings">
                  <span>
                    Configure
                    <span class={discoveryCompact() ? 'sr-only sm:not-sr-only' : ''}>
                      {' discovery'}
                    </span>
                  </span>
                </Show>
              </Button>
            </Show>
          </div>
        </Show>
      </div>
    </section>
  );

  const postureActions = () => (
    <>
      <Show when={agentConnectionIds().length > 0 && props.onOpenAgentDoctor}>
        <Button
          type="button"
          variant={fleetAttentionSystemCount() > 0 ? 'primary' : 'secondary'}
          size="mdCompact"
          onClick={() => props.onOpenAgentDoctor?.()}
          class={`min-h-11 lg:min-h-9 ${useCardLayout() ? 'flex-1 sm:flex-none' : ''}`}
        >
          Open Agent Doctor
        </Button>
      </Show>
      <Show when={!useCardLayout() && setupConfidenceAction()}>
        {(action) => (
          <Button
            type="button"
            variant="secondary"
            size="mdCompact"
            onClick={() => action().onClick()}
            class="min-h-11 gap-2 lg:min-h-9"
          >
            <Cpu class="h-4 w-4" />
            {action().label}
          </Button>
        )}
      </Show>
    </>
  );
  const hasPostureActions = () =>
    !props.readOnly && agentConnectionIds().length > 0 && Boolean(props.onOpenAgentDoctor);

  // On narrow widths the list should start on the first screen, so the counts
  // share one line with a button that opens the occasional tools (Agent Doctor
  // and discovery). With no systems yet there
  // is no list to reach, and the tools stay in view.
  const [toolsOpen, setToolsOpen] = createSignal(false);
  const toolsCollapsible = () => useCardLayout() && hasAnyConfigured();
  const showTools = () => !toolsCollapsible() || toolsOpen();
  const TOOLS_ID = 'infrastructure-tools';

  const attentionSystemCount = createMemo(
    () => infrastructureRows().filter(rowNeedsAttention).length,
  );
  const setupSummaryLine = () => (
    <section
      aria-label="Connection posture"
      class={`${LIST_INSET_CLASS} flex min-h-11 items-center justify-between gap-2 border-b border-border bg-surface py-1.5`}
    >
      <h3 class="sr-only">Connection posture</h3>
      <p class="min-w-0 text-sm">
        <span class="font-semibold text-base-content">
          {formatCount(connectedSystemCount(), 'system')}
          {connectedSystemCount() === 0 ? ' connected' : ''}
        </span>
        <Show when={connectedSystemCount() > 0}>
          <span class="text-muted">
            {attentionSystemCount() > 0
              ? ` · ${attentionSystemCount()} ${attentionSystemCount() === 1 ? 'needs' : 'need'} attention`
              : liveFleetSystemCount() === connectedSystemCount()
                ? ' · all active'
                : ` · ${liveFleetSystemCount()} active`}
          </span>
        </Show>
      </p>
      <Show when={toolsCollapsible() && (!props.readOnly || props.discoveryEnabled)}>
        <Button
          type="button"
          variant="secondary"
          size="mdCompact"
          class="min-h-11 shrink-0 gap-1.5 lg:min-h-9"
          aria-expanded={toolsOpen()}
          aria-controls={toolsOpen() ? TOOLS_ID : undefined}
          onClick={() => setToolsOpen((open) => !open)}
        >
          <SlidersHorizontal class="h-4 w-4" aria-hidden="true" />
          Tools
        </Button>
      </Show>
    </section>
  );

  // Discovery sits in the closed tools, so what it needs shows above the list.
  const discoveryNotice = (text: () => string, action: JSX.Element) => (
    <div
      class={`${LIST_INSET_CLASS} flex items-center justify-between gap-2 border-b border-border bg-amber-50 py-1.5 text-xs font-medium text-amber-800 dark:bg-amber-950/25 dark:text-amber-200`}
    >
      <span class="flex min-w-0 items-center gap-2">
        <AlertTriangle class="h-3.5 w-3.5 shrink-0" aria-hidden="true" />
        <span>{text()}</span>
      </span>
      {action}
    </div>
  );
  const discoveryNotices = () => (
    <Show when={toolsCollapsible()}>
      <Show when={!toolsOpen() && discoveredCandidateCount() > 0}>
        {discoveryNotice(
          () => `${formatCount(discoveredCandidateCount(), 'discovered system')} to review`,
          <Show when={!props.readOnly && props.onReviewDiscoveredSource}>
            <Button
              type="button"
              variant="outline"
              size="xs"
              class="min-h-11 shrink-0 lg:min-h-0"
              onClick={() => props.onReviewDiscoveredSource?.(props.discoveredNodes()[0])}
            >
              Review
            </Button>
          </Show>,
        )}
      </Show>
      <Show when={!toolsOpen() && discoveryErrorSummary(props.discoveryScanStatus().errors)}>
        {discoveryNotice(
          () => 'Discovery had a problem',
          <Button
            type="button"
            variant="outline"
            size="xs"
            class="min-h-11 shrink-0 lg:min-h-0"
            onClick={() => setToolsOpen(true)}
          >
            Show details
          </Button>,
        )}
      </Show>
    </Show>
  );

  const toolsBand = () => (
    <Show when={showTools()}>
      <div id={TOOLS_ID}>
        <Show when={useCardLayout() && hasPostureActions()}>
          <div class={`${LIST_INSET_CLASS} flex flex-wrap gap-2 border-b border-border py-2.5`}>
            {postureActions()}
          </div>
        </Show>
        {discoveryMonitorBand()}
      </div>
    </Show>
  );

  const setupSummaryBand = () => (
    <section aria-label="Connection posture" class="border-b border-border bg-surface px-4 py-3">
      <h3 class="sr-only">Connection posture</h3>
      <div class="flex flex-col gap-2 sm:flex-row sm:items-center sm:justify-between">
        <div class="flex min-w-0 flex-wrap items-center gap-x-2 gap-y-1 text-sm">
          <span class="font-semibold text-base-content">
            {formatCount(connectedSystemCount(), 'system')} connected
          </span>
          <Show when={connectedSystemCount() > 0}>
            <span aria-hidden="true" class="text-muted">
              ·
            </span>
            <span class="text-muted">
              {liveFleetSystemCount() === connectedSystemCount()
                ? 'All active'
                : `${formatCount(liveFleetSystemCount(), 'system')} active`}
            </span>
          </Show>
          <Show when={fleetAttentionSystemCount() > 0}>
            <span aria-hidden="true" class="text-muted">
              ·
            </span>
            <span class="font-medium text-amber-700 dark:text-amber-300">
              {formatCount(fleetAttentionSystemCount(), 'system')}{' '}
              {fleetAttentionSystemCount() === 1 ? 'needs' : 'need'} attention
            </span>
          </Show>
          <Show when={agentUpdateTotal() > 0}>
            <span aria-hidden="true" class="text-muted">
              ·
            </span>
            <span class="text-muted" data-infrastructure-agent-updates>
              {formatCount(agentUpdateTotal(), 'agent update')} available
            </span>
          </Show>
          <Show when={uncoveredAgentTargetCount() > 0}>
            <span aria-hidden="true" class="text-muted">
              ·
            </span>
            <span class="font-medium text-amber-700 dark:text-amber-300">
              {formatCount(uncoveredAgentTargetCount(), 'host')}{' '}
              {uncoveredAgentTargetCount() === 1 ? 'has' : 'have'} limited coverage
            </span>
          </Show>
        </div>
        <Show when={!props.readOnly}>
          <div class="flex flex-wrap gap-2 self-start sm:self-center">{postureActions()}</div>
        </Show>
      </div>
    </section>
  );

  // Rendered inside a `.table-fixed` cell, whose global rule forces nowrap on
  // the cell itself (and a utility class on the cell loses to it), so the
  // wrapper resets wrapping: the prose below must wrap, not clip.
  const emptyStateContent = () => (
    <div class="mx-auto max-w-3xl space-y-2 whitespace-normal">
      <Show
        when={!props.readOnly}
        fallback={<p>This view is read-only. Ask an administrator to add a system.</p>}
      >
        <div class="text-sm font-semibold text-base-content">Start monitoring infrastructure</div>
        <p>{getInfrastructureEmptyStateSummary()}</p>
        <p class="text-xs leading-5 text-muted">{getInfrastructureEmptyStateDetail()}</p>
      </Show>
    </div>
  );

  const inventoryReadNotice = () => (
    <Show
      when={props.inventoryError}
      fallback={
        <Show when={props.inventoryLoading}>
          <div role="status" class="border-b border-border px-4 py-4 text-sm text-muted">
            {hasAnyConfigured()
              ? 'Refreshing connected systems...'
              : 'Loading connected systems...'}
          </div>
        </Show>
      }
    >
      <div
        role="alert"
        class="flex flex-col gap-3 border-b border-amber-300 bg-amber-50 px-4 py-4 text-sm text-amber-900 sm:flex-row sm:items-center sm:justify-between dark:border-amber-900/25 dark:bg-amber-950/25 dark:text-amber-200"
      >
        <div class="min-w-0 space-y-1">
          <p class="font-semibold">Connected systems unavailable</p>
          <p>
            {getAPIReadAccessErrorMessage(props.inventoryError) ??
              'Pulse could not read the connection list. Retry to check your saved systems.'}
          </p>
          <Show when={hasAnyConfigured()}>
            <p>Showing the last loaded list. Connection status may be out of date.</p>
          </Show>
        </div>
        <Show when={props.onRetryInventory}>
          <Button
            type="button"
            variant="secondary"
            size="mdCompact"
            class="min-h-11 shrink-0 self-start sm:self-center lg:min-h-9"
            disabled={props.inventoryLoading}
            onClick={() => props.onRetryInventory?.()}
          >
            {props.inventoryLoading ? 'Retrying...' : 'Retry'}
          </Button>
        </Show>
      </div>
    </Show>
  );

  const filterEmptyStateContent = () => (
    <div class="mx-auto max-w-md space-y-2 whitespace-normal">
      <div class="text-sm font-semibold text-base-content">No matching connected systems</div>
      <p class="text-xs leading-5 text-muted">
        No connected systems match &ldquo;{searchQuery().trim()}&rdquo;.
      </p>
      <button
        type="button"
        onClick={() => setSearchQuery('')}
        class="text-xs font-medium text-blue-600 hover:underline dark:text-blue-400"
      >
        Clear filter
      </button>
    </div>
  );

  const showFilter = () =>
    useCardLayout()
      ? hasSearchQuery() ||
        connectedSystemCount() + discoveredCandidateCount() >= FILTER_MIN_SYSTEMS
      : hasAnyConfigured() || hasAnyDiscovered();

  const searchFilterBand = () => (
    <Show when={showFilter()}>
      <div
        class={`${LIST_INSET_CLASS} flex flex-col gap-2 border-b border-border bg-surface sm:flex-row sm:items-center sm:justify-between ${toolsCollapsible() ? 'py-2' : 'py-3'}`}
      >
        <SearchInput
          value={searchQuery}
          onChange={setSearchQuery}
          title="Filter connected systems by name, address, platform, or status"
          placeholder={
            useCardLayout()
              ? 'Filter systems...'
              : 'Filter by name, address, platform, or status...'
          }
          class="sm:max-w-md"
          typeToSearch={false}
          clearOnFocusedEscape
        />
        <Show when={hasSearchQuery()}>
          <div class="flex items-center gap-2 text-xs text-muted">
            <span role="status">
              Showing {filteredInfrastructureRows().length} of {connectedSystemCount()} systems
            </span>
            <button
              type="button"
              onClick={() => setSearchQuery('')}
              class="font-medium text-blue-600 hover:underline dark:text-blue-400"
            >
              Clear filter
            </button>
          </div>
        </Show>
      </div>
    </Show>
  );

  // Rows are keyed by id: each poll builds new row objects, and recreating the
  // row would drop keyboard focus from the button that opens it.
  const latest = <T,>(find: () => T | undefined, initial: T): Accessor<T> => {
    let current = initial;
    return createMemo(() => (current = find() ?? current));
  };
  const attentionRows = createMemo(() =>
    sortRows(filteredInfrastructureRows().filter(rowNeedsAttention)),
  );
  const settledRowsFor = (type: InfrastructureOnboardingConnectionType) =>
    (groupedConfiguredRows().get(type) ?? []).filter((row) => !rowNeedsAttention(row));

  // The only system opens by itself: there is nothing to scan past.
  const listRowOpen = (row: InfrastructureSystemRow): boolean =>
    membersExpanded(row) !== (connectedSystemCount() === 1);

  const attentionFix = (
    row: InfrastructureSystemRow,
  ): { label: string; href?: string; onClick?: () => void } | undefined => {
    // The connection works and only a node or host behind it is in trouble, so
    // editing the connection would not help. Its page shows what is wrong.
    const membersOnly =
      !row.lastErrorMessage &&
      !row.problem &&
      row.connection.state === 'active' &&
      faultyAgentIDs(row).length === 0 &&
      row.members.some(memberNeedsAttention);
    const path = infrastructureRowMonitoringPath(row);
    if (membersOnly && path) {
      return { label: row.ownerType === 'vmware' ? 'View hosts' : 'View nodes', href: path };
    }
    if (props.readOnly) return undefined;
    const agentIDs = faultyAgentIDs(row);
    const openAgentDoctor = props.onOpenAgentDoctor;
    if (agentIDs.length > 0 && openAgentDoctor) {
      return {
        label: agentIDs.length === 1 ? 'Check agent' : 'Check agents',
        onClick: () => openAgentDoctor(agentIDs),
      };
    }
    if (!rowInteractive(row)) return undefined;
    return {
      label: row.statusLabel === 'Unauthorized' ? 'Fix sign-in' : 'Check connection',
      onClick: () => props.onOpenConnection?.(row),
    };
  };

  const rowPlatformLabel = (row: InfrastructureSystemRow): string =>
    agentHostProfileGroupLabel(row) ??
    getInfrastructureOnboardingProductPresentation(
      row.ownerType as InfrastructureOnboardingConnectionType,
    ).label;

  const listRowDetails = (row: Accessor<InfrastructureSystemRow>, id: string) => (
    <div id={id} class={`${LIST_INSET_CLASS} border-t border-border bg-page py-2.5`}>
      <Show when={rowNeedsAttention(row()) && rowProblemSentences(row()).length > 0}>
        <div class={`mb-2.5 space-y-1 ${rowErrorBannerClass(row())}`}>
          <For each={rowProblemSentences(row())}>{(sentence) => <p>{sentence}</p>}</For>
          <CertificateHelpLink row={row()} />
        </div>
      </Show>
      <dl class="grid grid-cols-[5.5rem_minmax(0,1fr)] gap-x-2 gap-y-1 text-xs">
        <Show when={rowNeedsAttention(row())}>
          <dt class="text-muted">Platform</dt>
          <dd>{rowPlatformLabel(row())}</dd>
          <Show when={rowProblemBadge(row()).label !== row().statusLabel}>
            <dt class="text-muted">Connection</dt>
            <dd title={row().statusTitle}>{row().statusLabel}</dd>
          </Show>
        </Show>
        <dt class="text-muted">Connected by</dt>
        <dd
          title={agentMethodTitleFor(row()) ?? infrastructureSourcePresentation(row().source).title}
        >
          {infrastructureSourcePresentation(row().source).label}
        </dd>
        <Show when={row().isCluster ? row().subtitle : row().identitySubtitle}>
          {(detail) => (
            <>
              <dt class="text-muted">System</dt>
              <dd>{detail()}</dd>
            </>
          )}
        </Show>
        <Show when={rowCoverageText(row())}>
          {(text) => (
            <>
              <dt class="text-muted">Reads</dt>
              <dd>{text()}</dd>
            </>
          )}
        </Show>
        <Show when={rowNeedsAgentCoverage(row())}>
          <dt class="text-muted">Agent</dt>
          <dd class="text-amber-700 dark:text-amber-300">{missingAgentCoverageLabel(row())}</dd>
        </Show>
      </dl>
      <Show when={rowProxyRoutePresentation(row())}>
        {(route) => (
          <div class="mt-1 flex flex-wrap items-center gap-1" title={route().title}>
            <Show when={route().badgeLabel}>
              <span class={route().badgeClassName}>{route().badgeLabel}</span>
            </Show>
            <span class={route().detailClassName}>{route().detail}</span>
          </div>
        )}
      </Show>
      <Show when={row().members.length > 0}>
        <div class="mt-3">
          <div class="text-[11px] font-medium uppercase tracking-[0.08em] text-muted">
            {row().ownerType === 'vmware' ? 'Hosts' : 'Cluster nodes'}
          </div>
          <div class="mt-1 divide-y divide-border border-y border-border">
            <For each={row().members}>
              {(member, memberIndex) => {
                const memberPresentation = memberMethodPresentation(member);
                const memberSourceTitle = memberPresentation
                  ? (memberMethodTitleFor(row(), memberIndex()) ?? memberPresentation.title)
                  : MEMBER_SHARED_API_TITLE;
                return (
                  <div class="py-2">
                    <div class="flex items-center justify-between gap-2">
                      <div class="min-w-0 flex-1">
                        <div class="flex flex-wrap items-center gap-x-1.5">
                          <span
                            class="wrap-anywhere text-[13px] font-medium text-base-content"
                            title={member.name}
                          >
                            {member.name}
                          </span>
                          <Show when={memberPresentation}>
                            {(presentation) => (
                              <span
                                class={`${presentation().badgeClassName} shrink-0`}
                                title={memberSourceTitle}
                              >
                                {presentation().label}
                              </span>
                            )}
                          </Show>
                        </div>
                        <Show when={member.host}>
                          <div
                            class="truncate text-[11px] leading-4 text-muted"
                            title={member.host}
                          >
                            {member.host}
                          </div>
                        </Show>
                        <Show when={member.coverageLabels.length > 0}>
                          <div class="text-[11px] leading-4 text-muted">
                            {member.coverageLabels.join(', ')}
                          </div>
                        </Show>
                      </div>
                      <div class="flex shrink-0 flex-col items-end gap-1.5">
                        <div class="flex items-center gap-1.5">
                          <span
                            class={`inline-flex items-center rounded-full px-2 py-0.5 text-[11px] font-medium whitespace-nowrap ${member.statusClassName}`}
                            title={member.statusTitle}
                          >
                            {member.statusLabel}
                          </span>
                          <span class="text-[11px] text-muted">{member.lastActivityText}</span>
                        </div>
                        <Show
                          when={
                            !props.readOnly &&
                            row().ownerType === 'pve' &&
                            !memberHasAgentCoverage(member) &&
                            Boolean(props.onAddSourceStep || props.onAddSource)
                          }
                        >
                          <Button
                            type="button"
                            variant="outline"
                            size="xs"
                            class="min-h-11 gap-1.5 lg:min-h-0"
                            onClick={() => handleInstallAgent(row(), member)}
                            aria-label={`Install agent on ${member.name}`}
                            title={
                              canInstallFromCluster(row())
                                ? `Install Pulse Agent on ${member.name} from a node that already runs it.`
                                : `Generate an installer command to run on ${member.name}.`
                            }
                          >
                            <Cpu class="h-3.5 w-3.5" />
                            Install agent
                          </Button>
                        </Show>
                      </div>
                    </div>
                    <Show when={member.problem}>
                      {(problem) => (
                        <div
                          class={`mt-1 text-[11px] italic ${
                            problem().tone === 'critical'
                              ? 'text-rose-700 dark:text-rose-300'
                              : 'text-amber-700 dark:text-amber-300'
                          }`}
                          title={problem().detail}
                        >
                          {problem().label}
                        </div>
                      )}
                    </Show>
                  </div>
                );
              }}
            </For>
          </div>
        </div>
      </Show>
      <div class="mt-3 flex flex-wrap gap-2 empty:hidden">
        <Show when={infrastructureRowMonitoringPath(row())}>
          {(path) => (
            <a
              href={path()}
              class={`${LIST_LINK_BUTTON_CLASS} flex-1 sm:flex-none`}
              aria-label={`View data for ${row().name}`}
            >
              View data
            </a>
          )}
        </Show>
        <Show when={!props.readOnly && rowInteractive(row())}>
          <Button
            type="button"
            variant="outline"
            size="xs"
            class="min-h-11 flex-1 sm:flex-none lg:min-h-8"
            onClick={() => props.onOpenConnection?.(row())}
            aria-label={`Manage ${row().name}`}
          >
            Manage
          </Button>
        </Show>
        <Show when={!props.readOnly && row().agentUpdateCount > 0 && props.onOpenAgentDoctor}>
          <Button
            type="button"
            variant="outline"
            size="xs"
            class="min-h-11 flex-1 sm:flex-none lg:min-h-8"
            onClick={() =>
              props.onOpenAgentDoctor?.(agentConnectionIDsForInfrastructureRow(row(), true))
            }
            aria-label={`${row().agentUpdateCount === 1 ? 'Agent update' : `${row().agentUpdateCount} agent updates`}: open Agent Doctor for ${row().name}`}
          >
            {row().agentUpdateCount === 1
              ? 'Agent update'
              : `${row().agentUpdateCount} agent updates`}
          </Button>
        </Show>
      </div>
    </div>
  );

  const listRow = (initial: InfrastructureSystemRow, attention: boolean) => {
    const row = latest(
      () => infrastructureRows().find((candidate) => candidate.id === initial.id),
      initial,
    );
    const detailsId = createUniqueId();
    const memberCount = () =>
      row().members.length > 0
        ? formatCount(row().members.length, row().ownerType === 'vmware' ? 'host' : 'node')
        : undefined;
    const badge = () =>
      attention
        ? rowProblemBadge(row())
        : { label: row().statusLabel, className: row().statusClassName };
    const statusBadge = () => (
      <span
        class={`inline-flex items-center rounded-full px-2 py-0.5 text-[11px] font-medium ${badge().className}`}
        title={row().statusTitle}
      >
        {badge().label}
      </span>
    );
    return (
      <article class="border-b border-border bg-surface">
        <div
          class={
            attention
              ? 'flex items-center pr-2.5 transition-colors hover:bg-surface-hover sm:pr-4'
              : 'contents'
          }
        >
          <button
            type="button"
            class={`${LIST_INSET_CLASS} ${attention ? LIST_ATTENTION_COLUMNS_CLASS : `${LIST_COLUMNS_CLASS} transition-colors hover:bg-surface-hover`} min-h-11 w-full min-w-0 py-1.5 text-left focus-visible:outline-2 focus-visible:-outline-offset-2 focus-visible:outline-blue-500`}
            aria-expanded={listRowOpen(row())}
            aria-controls={listRowOpen(row()) ? detailsId : undefined}
            onClick={() => toggleMembers(row())}
            data-infrastructure-manage-id={row().id}
          >
            <ChevronRight
              class={`h-4 w-4 text-muted transition-transform ${listRowOpen(row()) ? 'rotate-90' : ''}`}
              aria-hidden="true"
            />
            <span class="min-w-0">
              <span class="block wrap-anywhere text-[13px] font-medium leading-4 text-base-content">
                {row().name}
              </span>
              <Show
                when={attention}
                fallback={
                  <Show when={memberCount()}>
                    <span class="block text-[11px] leading-4 text-muted">{memberCount()}</span>
                  </Show>
                }
              >
                <span class="mt-1 flex flex-wrap items-center gap-x-1.5 gap-y-1 text-[11px] leading-4 text-muted">
                  {statusBadge()}
                  <span>{row().lastActivityText}</span>
                </span>
              </Show>
            </span>
            <Show when={!attention}>
              <span>{statusBadge()}</span>
              <span class="text-right text-[11px] leading-4 text-muted">
                {row().lastActivityText}
              </span>
            </Show>
          </button>
          <Show when={attention}>
            <Show when={attentionFix(row())}>
              {(fix) => (
                <Show
                  when={fix().href}
                  fallback={
                    <Button
                      type="button"
                      variant="outline"
                      size="xs"
                      class={LIST_ACTION_CLASS}
                      onClick={() => fix().onClick?.()}
                      aria-label={`${fix().label} for ${row().name}`}
                    >
                      {fix().label}
                    </Button>
                  }
                >
                  {(href) => (
                    <a
                      href={href()}
                      class={`${LIST_LINK_BUTTON_CLASS} shrink-0`}
                      aria-label={`${fix().label} for ${row().name}`}
                    >
                      {fix().label}
                    </a>
                  )}
                </Show>
              )}
            </Show>
          </Show>
        </div>
        <Show when={listRowOpen(row())}>{listRowDetails(row, detailsId)}</Show>
      </article>
    );
  };

  const listRows = (rows: () => InfrastructureSystemRow[], attention: boolean) => (
    <For each={rows().map((row) => row.id)}>
      {(id) => {
        const initial = rows().find((row) => row.id === id);
        return initial ? listRow(initial, attention) : null;
      }}
    </For>
  );

  // One line per kind of agent work, however many systems it covers.
  const agentPrompts = () => (
    <Show when={!inventoryReadUncertain() && !hasSearchQuery()}>
      <Show when={agentUpdateTotal() > 0}>
        <div class={LIST_LINE_CLASS} data-infrastructure-agent-updates>
          <span>{formatCount(agentUpdateTotal(), 'agent update')} available</span>
          <Show when={!props.readOnly && props.onOpenAgentDoctor}>
            <Button
              type="button"
              variant="outline"
              size="xs"
              class={LIST_ACTION_CLASS}
              onClick={() =>
                props.onOpenAgentDoctor?.(
                  Array.from(
                    new Set(
                      infrastructureRows().flatMap((row) =>
                        agentConnectionIDsForInfrastructureRow(row, true),
                      ),
                    ),
                  ),
                )
              }
            >
              {agentUpdateTotal() === 1 ? 'Update agent' : 'Update agents'}
            </Button>
          </Show>
        </div>
      </Show>
      <Show when={uncoveredAgentTargetCount() > 0}>
        <div class={LIST_LINE_CLASS}>
          <span>{formatCount(uncoveredAgentTargetCount(), 'Proxmox host')} without an agent</span>
          <Show when={!props.readOnly && setupConfidenceAction()}>
            {(action) => (
              <Button
                type="button"
                variant="outline"
                size="xs"
                class={LIST_ACTION_CLASS}
                onClick={() => action().onClick()}
              >
                {action().label}
              </Button>
            )}
          </Show>
        </div>
      </Show>
    </Show>
  );

  const systemList = () => (
    <>
      <Show when={attentionRows().length > 0}>
        <section aria-label="Needs attention">
          <header
            class={`${LIST_INSET_CLASS} flex min-h-9 items-center border-b border-border bg-amber-50 dark:bg-amber-950/25`}
          >
            <h3 class="flex items-center gap-1.5 text-[13px] font-semibold text-amber-800 dark:text-amber-200">
              <AlertTriangle class="h-3.5 w-3.5" aria-hidden="true" />
              Needs attention
              <span class="text-[11px] font-medium">{attentionRows().length}</span>
            </h3>
          </header>
          {listRows(attentionRows, true)}
        </section>
      </Show>
      {agentPrompts()}
      <Show when={filteredInfrastructureRows().length > attentionRows().length}>
        <div
          aria-hidden="true"
          class={`${LIST_INSET_CLASS} ${LIST_COLUMNS_CLASS} border-b border-border py-1.5 text-[11px] font-semibold uppercase tracking-wider text-muted`}
        >
          <span class="col-start-2">System</span>
          <span>Status</span>
          <span class="text-right">Seen</span>
        </div>
      </Show>
      <For each={sortedProducts()}>
        {(product) => {
          const discoveredRows = () => groupedDiscoveredRows().get(product.type) ?? [];
          const groups = createMemo(() => {
            const rows = settledRowsFor(product.type);
            if (rows.length === 0 && discoveredRows().length === 0) return [];
            return visibleSourceGroupsForProduct(
              product,
              configuredSourceGroupsForProduct(product, rows),
              discoveredRows().length > 0,
            );
          });
          return (
            <For each={groups().map((group) => group.id)}>
              {(groupId) => {
                const group = latest(
                  () => groups().find((candidate) => candidate.id === groupId),
                  fallbackConfiguredGroupForProduct(product),
                );
                return (
                  <section aria-label={group().label}>
                    <header class={LIST_GROUP_HEADER_CLASS}>
                      <h3 class="py-1.5 text-[13px] font-semibold text-base-content">
                        {group().label}
                        <Show when={group().rows.length > 0}>
                          <span class="ml-1.5 text-[11px] font-medium text-muted">
                            {group().rows.length}
                          </span>
                        </Show>
                      </h3>
                      <Show
                        when={
                          !props.readOnly && Boolean(props.onAddSource || props.onAddSourceStep)
                        }
                      >
                        <button
                          type="button"
                          onClick={() => handleGroupAddSource(group())}
                          class={`${addSectionButtonClass} whitespace-nowrap`}
                          aria-label={`Add ${group().label}`}
                          title={group().actionLabel}
                        >
                          <Plus class="h-3.5 w-3.5" />
                          Add
                        </button>
                      </Show>
                    </header>
                    {listRows(() => group().rows, false)}
                    <Show when={group().id === product.type && discoveredRows().length > 0}>
                      <For each={discoveredRows()}>
                        {(server) => (
                          <article
                            class={`${LIST_INSET_CLASS} border-b border-border bg-blue-50/50 py-2 dark:bg-blue-950/20`}
                          >
                            <div class="grid grid-cols-[minmax(0,1fr)_auto_auto] items-center gap-x-2">
                              <div class="min-w-0">
                                <div class="flex flex-wrap items-center gap-x-1.5 gap-y-0.5">
                                  <span
                                    class="wrap-break-word text-[13px] font-medium text-base-content"
                                    title={`${discoveredServerName(server)}${server.version ? ` · ${server.version}` : ''}`}
                                  >
                                    {discoveredServerName(server)}
                                  </span>
                                  <span
                                    class="inline-flex shrink-0 items-center rounded-full border border-dashed border-border bg-surface-alt px-2 py-0.5 text-[11px] font-medium text-muted whitespace-nowrap"
                                    title="Discovery candidate — review to attach a source"
                                  >
                                    Candidate
                                  </span>
                                </div>
                                <div
                                  class="mt-0.5 truncate text-[11px] leading-4 text-muted"
                                  title={discoveredServerEndpoint(server)}
                                >
                                  {discoveredServerEndpoint(server)}
                                </div>
                                <div class="text-[11px] leading-4 text-muted">
                                  {discoveredCoverageText(server)}
                                </div>
                              </div>
                              <div class="flex min-w-0 flex-wrap items-center gap-x-1.5 gap-y-1">
                                <span class="inline-flex items-center rounded-full bg-blue-100 px-2 py-0.5 text-[11px] font-medium text-blue-800 dark:bg-blue-950/40 dark:text-blue-200">
                                  Discovered
                                </span>
                                <span class="text-[11px] text-muted">
                                  {lastDiscoveryResultText() ?? 'Waiting for scan'}
                                </span>
                              </div>
                              <Show when={!props.readOnly && props.onReviewDiscoveredSource}>
                                <Button
                                  type="button"
                                  variant="outline"
                                  size="xs"
                                  class="min-h-11 min-w-18 lg:min-h-0"
                                  onClick={() => props.onReviewDiscoveredSource?.(server)}
                                >
                                  Review
                                </Button>
                              </Show>
                            </div>
                          </article>
                        )}
                      </For>
                    </Show>
                  </section>
                );
              }}
            </For>
          );
        }}
      </For>
    </>
  );

  return (
    <div ref={layoutContainerRef} class="min-w-0">
      <SettingsPanel
        title="Connected systems"
        noPadding
        action={
          !props.readOnly && props.onAddInfrastructure ? (
            <Button
              type="button"
              variant="primary"
              size="mdCompact"
              class="min-h-11 w-full gap-2 sm:w-auto lg:min-h-9"
              onClick={props.onAddInfrastructure}
            >
              <Plus class="h-4 w-4" />
              Add infrastructure
            </Button>
          ) : undefined
        }
      >
        {inventoryReadNotice()}
        <Show when={!inventoryReadUncertain()}>
          {useCardLayout() ? setupSummaryLine() : setupSummaryBand()}
        </Show>
        <Show when={!inventoryReadUncertain()}>{toolsBand()}</Show>
        <Show when={!inventoryReadUncertain()}>{discoveryNotices()}</Show>
        <Show when={!inventoryReadUncertain()}>{searchFilterBand()}</Show>

        <Show when={!useCardLayout() && (hasAnyConfigured() || !inventoryReadUncertain())}>
          <Table class="w-full min-w-[820px] table-fixed text-sm">
            <TableHeader class="">
              <TableRow>
                <TableHead class="w-[32%] py-1.5 pl-3 pr-3 text-left text-[11px] font-medium text-muted whitespace-nowrap">
                  System
                </TableHead>
                <TableHead class="w-[24%] px-3 py-1.5 text-left text-[11px] font-medium text-muted whitespace-nowrap">
                  Coverage
                </TableHead>
                <TableHead class="w-[28%] px-3 py-1.5 text-left text-[11px] font-medium text-muted whitespace-nowrap">
                  Health
                </TableHead>
                <Show when={actionColumnVisible()}>
                  <TableHead
                    class={`${actionColumnShowsInstall() ? 'w-60' : 'w-28'} px-3 py-1.5 text-right text-[11px] font-medium text-muted whitespace-nowrap`}
                  >
                    Actions
                  </TableHead>
                </Show>
              </TableRow>
            </TableHeader>

            <TableBody class="bg-surface">
              <For each={sortedProducts()}>
                {(product) => {
                  const configuredRows = () => groupedConfiguredRows().get(product.type) ?? [];
                  const configuredGroups = () =>
                    configuredSourceGroupsForProduct(product, configuredRows());
                  const discoveredRows = () => groupedDiscoveredRows().get(product.type) ?? [];
                  const visibleConfiguredGroups = () =>
                    visibleSourceGroupsForProduct(
                      product,
                      configuredGroups(),
                      discoveredRows().length > 0,
                    );
                  const groupRowClass = () =>
                    getGroupedTableRowClass('border-b border-border-subtle');

                  return (
                    <>
                      <For each={visibleConfiguredGroups()}>
                        {(group) => (
                          <>
                            <Show
                              when={actionColumnVisible()}
                              fallback={
                                <TableRow class={groupRowClass()}>
                                  <TableCell colspan={3} class={getGroupedTableRowCellClass()}>
                                    <div class="flex min-w-0 items-center gap-2">
                                      <span>{group.label}</span>
                                    </div>
                                  </TableCell>
                                </TableRow>
                              }
                            >
                              <TableRow class={groupRowClass()}>
                                <TableCell colspan={4} class={getGroupedTableRowCellClass()}>
                                  <div class="flex items-center justify-between gap-2 whitespace-nowrap">
                                    <span>{group.label}</span>
                                    <Show
                                      when={
                                        !props.readOnly &&
                                        Boolean(props.onAddSource || props.onAddSourceStep)
                                      }
                                    >
                                      <button
                                        type="button"
                                        onClick={() => handleGroupAddSource(group)}
                                        class={`${addSectionButtonClass} whitespace-nowrap`}
                                        aria-label={`Add ${group.label}`}
                                        title={group.actionLabel}
                                      >
                                        <Plus class="h-3.5 w-3.5" />
                                        Add
                                      </button>
                                    </Show>
                                  </div>
                                </TableCell>
                              </TableRow>
                            </Show>

                            <Show when={group.rows.length > 0}>
                              <For each={group.rows}>
                                {(row) => (
                                  <>
                                    <TableRow
                                      class={`border-b border-border-subtle ${
                                        row.isCluster ? '' : ''
                                      }`}
                                    >
                                      <TableCell class="py-1 pl-3 pr-3 align-middle">
                                        <div class="flex min-w-0 items-center gap-1.5">
                                          <Show
                                            when={infrastructureRowMonitoringPath(row)}
                                            fallback={
                                              <div
                                                class={`min-w-0 truncate text-[13px] ${
                                                  row.isCluster
                                                    ? 'font-medium text-base-content'
                                                    : ''
                                                }`}
                                                title={rowSystemTitle(row)}
                                              >
                                                {row.name}
                                              </div>
                                            }
                                          >
                                            {(path) => (
                                              <a
                                                href={path()}
                                                class={`${MONITORING_LINK_CLASS} min-w-0 truncate text-[13px] ${
                                                  row.isCluster ? 'font-medium' : ''
                                                }`}
                                                title={rowSystemTitle(row)}
                                              >
                                                {row.name}
                                              </a>
                                            )}
                                          </Show>
                                          {(() => {
                                            const presentation = infrastructureSourcePresentation(
                                              row.source,
                                            );
                                            const title =
                                              agentMethodTitleFor(row) ?? presentation.title;
                                            return (
                                              <span
                                                class={`${presentation.badgeClassName} shrink-0 whitespace-nowrap`}
                                                title={title}
                                              >
                                                {presentation.label}
                                              </span>
                                            );
                                          })()}
                                          <Show when={row.members.length > 0}>
                                            <button
                                              type="button"
                                              class="inline-flex shrink-0 items-center gap-0.5 whitespace-nowrap rounded-sm px-1 py-0.5 text-[11px] font-medium text-muted transition-colors hover:bg-surface-alt hover:text-base-content"
                                              aria-expanded={membersExpanded(row)}
                                              aria-label={`${membersExpanded(row) ? 'Hide' : 'Show'} ${formatCount(row.members.length, row.ownerType === 'vmware' ? 'host' : 'node')} for ${row.name}`}
                                              onClick={() => toggleMembers(row)}
                                            >
                                              <Show
                                                when={membersExpanded(row)}
                                                fallback={<ChevronRight class="h-3.5 w-3.5" />}
                                              >
                                                <ChevronDown class="h-3.5 w-3.5" />
                                              </Show>
                                              {formatCount(
                                                row.members.length,
                                                row.ownerType === 'vmware' ? 'host' : 'node',
                                              )}
                                            </button>
                                          </Show>
                                        </div>
                                      </TableCell>

                                      <TableCell class="px-3 py-1 align-middle">
                                        <Show
                                          when={rowCoverageText(row)}
                                          fallback={
                                            <span class="text-xs text-muted" aria-hidden="true">
                                              —
                                            </span>
                                          }
                                        >
                                          {(text) => (
                                            <div
                                              class="whitespace-normal text-[12px] leading-4 text-muted"
                                              title={text()}
                                            >
                                              {text()}
                                            </div>
                                          )}
                                        </Show>
                                        <Show when={rowProxyRoutePresentation(row)}>
                                          {(route) => (
                                            <div
                                              class="mt-0.5 flex flex-wrap items-center gap-1 whitespace-normal"
                                              title={route().title}
                                            >
                                              <Show when={route().badgeLabel}>
                                                <span class={route().badgeClassName}>
                                                  {route().badgeLabel}
                                                </span>
                                              </Show>
                                              <span class={route().detailClassName}>
                                                {route().detail}
                                              </span>
                                            </div>
                                          )}
                                        </Show>
                                        {/* A lone host's Install agent button already says this. */}
                                        <Show
                                          when={
                                            rowNeedsAgentCoverage(row) &&
                                            (row.isCluster ||
                                              !actionColumnShowsInstall() ||
                                              !rowInteractive(row))
                                          }
                                        >
                                          <div class="mt-0.5 text-[11px] font-medium text-amber-700 dark:text-amber-300">
                                            {missingAgentCoverageLabel(row)}
                                          </div>
                                        </Show>
                                      </TableCell>

                                      <TableCell class="px-3 py-1 align-middle">
                                        <div class="flex items-center gap-1.5 overflow-hidden whitespace-nowrap">
                                          <Show
                                            when={
                                              !hasProblemText(row) ||
                                              SETTLED_STATUS_LABELS.has(row.statusLabel)
                                            }
                                          >
                                            <span
                                              class={`inline-flex items-center rounded-full px-2 py-0.5 text-[11px] font-medium whitespace-nowrap ${row.statusClassName}`}
                                              title={row.statusTitle}
                                            >
                                              {row.statusLabel}
                                            </span>
                                          </Show>
                                          <Show when={hasProblemText(row)}>
                                            <button
                                              type="button"
                                              class={`inline-flex min-h-6 items-center gap-0.5 rounded-full py-0.5 pl-2 pr-1 text-[11px] font-medium whitespace-nowrap focus-visible:outline-2 focus-visible:-outline-offset-2 focus-visible:outline-blue-500 ${rowProblemBadge(row).className}`}
                                              title={rowProblemSentences(row).join(' ')}
                                              aria-expanded={openProblemIds().has(row.id)}
                                              aria-controls={
                                                openProblemIds().has(row.id)
                                                  ? `infrastructure-problem-${row.id}`
                                                  : undefined
                                              }
                                              aria-label={`${rowProblemBadge(row).label}: ${openProblemIds().has(row.id) ? 'hide' : 'show'} details for ${row.name}`}
                                              onClick={() => toggleProblem(row.id)}
                                            >
                                              {rowProblemBadge(row).label}
                                              <ChevronDown
                                                class={`h-3 w-3 transition-transform ${openProblemIds().has(row.id) ? 'rotate-180' : ''}`}
                                                aria-hidden="true"
                                              />
                                            </button>
                                          </Show>
                                          <Show when={row.agentUpdateCount > 0}>
                                            <Show
                                              when={!props.readOnly && props.onOpenAgentDoctor}
                                              fallback={
                                                <span class="inline-flex items-center rounded-full bg-amber-100 px-2 py-0.5 text-[11px] font-medium whitespace-nowrap text-amber-800 dark:bg-amber-900/25 dark:text-amber-200">
                                                  {row.agentUpdateCount === 1
                                                    ? 'Agent update'
                                                    : `${row.agentUpdateCount} updates`}
                                                </span>
                                              }
                                            >
                                              <button
                                                type="button"
                                                class="inline-flex items-center rounded-full bg-amber-100 px-2 py-0.5 text-[11px] font-medium whitespace-nowrap text-amber-800 transition-colors hover:bg-amber-200 dark:bg-amber-900/25 dark:text-amber-200 dark:hover:bg-amber-800"
                                                onClick={() =>
                                                  props.onOpenAgentDoctor?.(
                                                    agentConnectionIDsForInfrastructureRow(
                                                      row,
                                                      true,
                                                    ),
                                                  )
                                                }
                                                aria-label={`${row.agentUpdateCount === 1 ? 'Agent update' : `${row.agentUpdateCount} updates`}: open Agent Doctor for ${row.name}`}
                                              >
                                                {row.agentUpdateCount === 1
                                                  ? 'Agent update'
                                                  : `${row.agentUpdateCount} updates`}
                                              </button>
                                            </Show>
                                          </Show>
                                          <span
                                            class="truncate text-[12px]"
                                            title={
                                              row.isCluster
                                                ? 'Oldest activity across cluster API and member agents'
                                                : undefined
                                            }
                                          >
                                            {row.lastActivityText}
                                          </span>
                                        </div>
                                      </TableCell>

                                      <Show when={actionColumnVisible()}>
                                        <TableCell class="px-3 py-1 align-middle text-right">
                                          <Show
                                            when={rowInteractive(row)}
                                            fallback={
                                              <span class="text-xs text-muted">Read only</span>
                                            }
                                          >
                                            <div class="-my-0.5 flex items-center justify-end gap-1.5">
                                              <Show
                                                when={
                                                  rowNeedsAgentCoverage(row) &&
                                                  Boolean(
                                                    props.onAddSourceStep || props.onAddSource,
                                                  )
                                                }
                                              >
                                                <Button
                                                  type="button"
                                                  variant="outline"
                                                  size="xs"
                                                  class="gap-1.5"
                                                  onClick={() => handleInstallAgent(row)}
                                                  aria-label={installAgentActionLabel(row)}
                                                  title={
                                                    row.isCluster
                                                      ? canInstallFromCluster(row)
                                                        ? 'Install Pulse Agent on the uncovered nodes from a node that already runs it.'
                                                        : 'Generate an installer command to run once on each uncovered Proxmox node.'
                                                      : 'Install Pulse Agent on this system to add node-local telemetry (temperatures, SMART, host identity).'
                                                  }
                                                >
                                                  <Cpu class="h-3.5 w-3.5" />
                                                  {row.isCluster
                                                    ? 'Install agents'
                                                    : 'Install agent'}
                                                </Button>
                                              </Show>
                                              <Button
                                                type="button"
                                                variant="outline"
                                                size="xs"
                                                class="min-w-18"
                                                onClick={() => props.onOpenConnection?.(row)}
                                                data-infrastructure-manage-id={row.id}
                                                aria-label={`Manage ${row.name}`}
                                              >
                                                Manage
                                              </Button>
                                            </div>
                                          </Show>
                                        </TableCell>
                                      </Show>
                                    </TableRow>

                                    <Show
                                      when={hasProblemText(row) && openProblemIds().has(row.id)}
                                    >
                                      <TableRow class="border-b border-border-subtle">
                                        <TableCell
                                          colspan={actionColumnVisible() ? 4 : 3}
                                          class="whitespace-normal bg-surface px-3 pb-1.5 pt-0"
                                        >
                                          <div
                                            id={`infrastructure-problem-${row.id}`}
                                            class={`mt-1 space-y-1 whitespace-normal ${rowErrorBannerClass(row)}`}
                                          >
                                            <For each={rowProblemSentences(row)}>
                                              {(sentence) => <p>{sentence}</p>}
                                            </For>
                                            <CertificateHelpLink row={row} />
                                          </div>
                                        </TableCell>
                                      </TableRow>
                                    </Show>

                                    <Show when={row.members.length > 0 && membersExpanded(row)}>
                                      <For each={row.members}>
                                        {(member, memberIndex) => {
                                          const memberPresentation =
                                            memberMethodPresentation(member);
                                          const memberSourceTitle = memberPresentation
                                            ? (memberMethodTitleFor(row, memberIndex()) ??
                                              memberPresentation.title)
                                            : MEMBER_SHARED_API_TITLE;
                                          return (
                                            <>
                                              <TableRow class="border-b border-border-subtle">
                                                <TableCell class="py-1 pl-3 pr-3 align-middle">
                                                  <div class="min-w-0 pl-4">
                                                    <div class="flex min-w-0 items-center gap-1.5">
                                                      <span class="h-1.5 w-1.5 shrink-0 rounded-full bg-border" />
                                                      <div
                                                        class="truncate text-[13px]"
                                                        title={memberSystemTitle(member)}
                                                      >
                                                        {member.name}
                                                      </div>
                                                      <Show when={memberPresentation}>
                                                        {(presentation) => (
                                                          <span
                                                            class={`${presentation().badgeClassName} shrink-0 whitespace-nowrap`}
                                                            title={memberSourceTitle}
                                                          >
                                                            {presentation().label}
                                                          </span>
                                                        )}
                                                      </Show>
                                                    </div>
                                                    <Show when={member.host}>
                                                      <div
                                                        class="mt-0.5 truncate pl-3.5 text-[11px] text-muted"
                                                        title={member.host}
                                                      >
                                                        {member.host}
                                                      </div>
                                                    </Show>
                                                  </div>
                                                </TableCell>

                                                <TableCell class="px-3 py-1 align-middle">
                                                  <Show
                                                    when={member.coverageLabels.length > 0}
                                                    fallback={
                                                      <span
                                                        class="text-xs text-muted"
                                                        aria-hidden="true"
                                                      >
                                                        —
                                                      </span>
                                                    }
                                                  >
                                                    <div
                                                      class="whitespace-normal text-[12px] leading-4 text-muted"
                                                      title={member.coverageLabels.join(', ')}
                                                    >
                                                      {member.coverageLabels.join(', ')}
                                                    </div>
                                                  </Show>
                                                </TableCell>

                                                <TableCell class="px-3 py-1 align-middle">
                                                  <div class="flex items-center gap-1.5 overflow-hidden whitespace-nowrap">
                                                    <span
                                                      class={`inline-flex items-center rounded-full px-2 py-0.5 text-[11px] font-medium whitespace-nowrap ${member.statusClassName}`}
                                                      title={member.statusTitle}
                                                    >
                                                      {member.statusLabel}
                                                    </span>
                                                    <span class="truncate text-[12px]">
                                                      {member.lastActivityText}
                                                    </span>
                                                  </div>
                                                </TableCell>

                                                <Show when={actionColumnVisible()}>
                                                  <TableCell class="px-3 py-1 align-middle text-right">
                                                    <Show
                                                      when={
                                                        row.ownerType === 'pve' &&
                                                        !memberHasAgentCoverage(member) &&
                                                        Boolean(
                                                          props.onAddSourceStep ||
                                                          props.onAddSource,
                                                        )
                                                      }
                                                      fallback={
                                                        <span
                                                          class="text-xs text-muted"
                                                          aria-hidden="true"
                                                        >
                                                          —
                                                        </span>
                                                      }
                                                    >
                                                      <Button
                                                        type="button"
                                                        variant="outline"
                                                        size="xs"
                                                        class="gap-1.5"
                                                        onClick={() =>
                                                          handleInstallAgent(row, member)
                                                        }
                                                        aria-label={`Install agent on ${member.name}`}
                                                        title={
                                                          canInstallFromCluster(row)
                                                            ? `Install Pulse Agent on ${member.name} from a node that already runs it.`
                                                            : `Generate an installer command to run on ${member.name}.`
                                                        }
                                                      >
                                                        <Cpu class="h-3.5 w-3.5" />
                                                        Install agent
                                                      </Button>
                                                    </Show>
                                                  </TableCell>
                                                </Show>
                                              </TableRow>

                                              <Show when={member.problem}>
                                                {(problem) => (
                                                  <TableRow class="border-b border-border-subtle">
                                                    <TableCell
                                                      colspan={actionColumnVisible() ? 4 : 3}
                                                      class="pb-1.5 pl-9 pr-3 pt-0"
                                                    >
                                                      <div
                                                        class={`text-[11px] italic ${
                                                          problem().tone === 'critical'
                                                            ? 'text-rose-700 dark:text-rose-300'
                                                            : 'text-amber-700 dark:text-amber-300'
                                                        }`}
                                                        title={problem().detail}
                                                      >
                                                        {problem().label}
                                                      </div>
                                                    </TableCell>
                                                  </TableRow>
                                                )}
                                              </Show>
                                            </>
                                          );
                                        }}
                                      </For>
                                    </Show>
                                  </>
                                )}
                              </For>
                            </Show>

                            <Show when={group.id === product.type && discoveredRows().length > 0}>
                              <For each={discoveredRows()}>
                                {(server) => {
                                  return (
                                    <TableRow class={discoveryRowClass}>
                                      <TableCell class="py-1 pl-3 pr-3 align-middle">
                                        <div class="min-w-0">
                                          <div class="flex items-center gap-1.5">
                                            <div
                                              class="truncate text-[13px]"
                                              title={`${discoveredServerName(server)}${server.version ? ` · ${server.version}` : ''}`}
                                            >
                                              {discoveredServerName(server)}
                                            </div>
                                            <span
                                              class="inline-flex shrink-0 items-center rounded-full border border-dashed border-border bg-surface-alt px-2 py-0.5 text-[11px] font-medium text-muted whitespace-nowrap"
                                              title="Discovery candidate — review to attach a source"
                                            >
                                              Candidate
                                            </span>
                                          </div>
                                          <div
                                            class="mt-0.5 truncate text-[11px] text-muted"
                                            title={discoveredServerEndpoint(server)}
                                          >
                                            {discoveredServerEndpoint(server)}
                                          </div>
                                        </div>
                                      </TableCell>

                                      <TableCell class="px-3 py-1 align-middle">
                                        <div
                                          class="whitespace-normal text-[12px] leading-4 text-muted"
                                          title={discoveredCoverageText(server)}
                                        >
                                          {discoveredCoverageText(server)}
                                        </div>
                                      </TableCell>

                                      <TableCell class="px-3 py-1 align-middle">
                                        <div class="flex items-center gap-1.5 overflow-hidden whitespace-nowrap">
                                          <span class="inline-flex items-center rounded-full bg-blue-100 px-2 py-0.5 text-[11px] font-medium whitespace-nowrap text-blue-800 dark:bg-blue-950/40 dark:text-blue-200">
                                            Discovered
                                          </span>
                                          <span class="truncate text-[12px]">
                                            {lastDiscoveryResultText() ?? 'Waiting for scan'}
                                          </span>
                                        </div>
                                      </TableCell>

                                      <Show when={actionColumnVisible()}>
                                        <TableCell class="px-3 py-1 align-middle text-right">
                                          <Show
                                            when={props.onReviewDiscoveredSource}
                                            fallback={
                                              <span class="text-xs text-muted">Read only</span>
                                            }
                                          >
                                            <Button
                                              type="button"
                                              variant="outline"
                                              size="xs"
                                              class="min-w-18"
                                              onClick={() =>
                                                props.onReviewDiscoveredSource?.(server)
                                              }
                                            >
                                              Review
                                            </Button>
                                          </Show>
                                        </TableCell>
                                      </Show>
                                    </TableRow>
                                  );
                                }}
                              </For>
                            </Show>
                          </>
                        )}
                      </For>
                    </>
                  );
                }}
              </For>

              <Show when={!hasAnyConfigured() && !hasAnyDiscovered()}>
                <TableRow>
                  <TableCell
                    colspan={actionColumnVisible() ? 4 : 3}
                    class="px-4 py-8 text-center text-sm text-muted"
                  >
                    {emptyStateContent()}
                  </TableCell>
                </TableRow>
              </Show>

              <Show
                when={
                  hasSearchQuery() &&
                  (hasAnyConfigured() || hasAnyDiscovered()) &&
                  sortedProducts().length === 0
                }
              >
                <TableRow>
                  <TableCell
                    colspan={actionColumnVisible() ? 4 : 3}
                    class="px-4 py-8 text-center text-sm text-muted"
                  >
                    {filterEmptyStateContent()}
                  </TableCell>
                </TableRow>
              </Show>
            </TableBody>
          </Table>
        </Show>

        <Show when={useCardLayout() && (hasAnyConfigured() || !inventoryReadUncertain())}>
          <div>
            {systemList()}

            <Show when={!hasAnyConfigured() && !hasAnyDiscovered()}>
              <div class="px-3 py-6 text-center text-sm text-muted">{emptyStateContent()}</div>
            </Show>

            <Show
              when={
                hasSearchQuery() &&
                (hasAnyConfigured() || hasAnyDiscovered()) &&
                sortedProducts().length === 0
              }
            >
              <div class="px-3 py-6 text-center text-sm text-muted">
                {filterEmptyStateContent()}
              </div>
            </Show>
          </div>
        </Show>
        {/* Keyed so the dialog gets plain values: an install it started keeps
            running after close, and must not read a stale <Show> accessor. */}
        <Show when={clusterDeploy()} keyed>
          {(target) => (
            <ClusterAgentDeployDialog
              isOpen={true}
              clusterName={target.clusterName}
              preselectNodeName={target.nodeName}
              onClose={() => setClusterDeploy(null)}
              onUseInstaller={handleInstallAgentShortcut}
            />
          )}
        </Show>
      </SettingsPanel>
    </div>
  );
};

export default InfrastructureSourceManager;
