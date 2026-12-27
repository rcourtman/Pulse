import { normalizeSourcePlatformQueryValue } from '@/utils/sourcePlatforms';
import { normalizeStorageSourceKey } from '@/utils/storageSources';
import { canonicalizeWorkloadFilterType } from '@/utils/workloads';

export const WORKLOADS_QUERY_PARAMS = {
  type: 'type',
  platform: 'platform',
  runtime: 'runtime',
  context: 'context',
  namespace: 'namespace',
  cluster: 'cluster',
  // Canonical v6 agent filter query param.
  agent: 'agent',
  resource: 'resource',
} as const;

export const STANDALONE_PATH = '/standalone';
export const STANDALONE_DEFAULT_TAB = 'machines';
export const STANDALONE_VMS_PATH = `${STANDALONE_PATH}/vms`;
export const isStandaloneVmsRoute = (route: string): boolean =>
  route.split(/[?#]/, 1)[0]?.replace(/\/+/g, '/').replace(/\/$/, '').toLowerCase() ===
  STANDALONE_VMS_PATH;
export const STANDALONE_QUERY_PARAMS = {
  query: 'q',
  status: 'status',
  host: 'host',
  view: 'view',
  /** The availability check whose detail a link opens. */
  check: 'check',
} as const;

export const buildStandaloneHostVmsPath = (hostId: string): string => {
  const normalized = hostId.trim();
  if (!normalized) return STANDALONE_VMS_PATH;
  const params = new URLSearchParams();
  params.set(STANDALONE_QUERY_PARAMS.host, normalized);
  return `${STANDALONE_VMS_PATH}?${params.toString()}`;
};

export const AVAILABILITY_PATH = '/availability';
export const AVAILABILITY_QUERY_PARAMS = {
  query: 'q',
  status: 'status',
  view: 'view',
  /** The availability check whose detail a link opens. */
  check: 'check',
} as const;

export const buildAvailabilityPath = (): string => AVAILABILITY_PATH;

/**
 * The Availability page with one check's detail open. The table is
 * named, because the detail is a row of it and a large estate opens on the
 * fleet view.
 */
export const buildAvailabilityCheckPath = (checkId: string): string => {
  const params = new URLSearchParams();
  params.set(AVAILABILITY_QUERY_PARAMS.view, 'table');
  params.set(AVAILABILITY_QUERY_PARAMS.check, checkId);
  return `${AVAILABILITY_PATH}?${params.toString()}`;
};
export const PROXMOX_PATH = '/proxmox';
export const PROXMOX_DEFAULT_TAB = 'overview';
export const PROXMOX_BACKUPS_PATH = `${PROXMOX_PATH}/backups`;
export const PROXMOX_BACKUPS_DEFAULT_VIEW = 'coverage';
// A link from a disappearing disclosure needs a focus target on arrival.
// This is navigation state, not a saved view or a query filter.
export const PROXMOX_BACKUPS_INSPECTION_STATE = { focusBackupInspection: true } as const;
export type ProxmoxBackupsView = 'date' | 'coverage';
export const PROXMOX_BACKUPS_QUERY_PARAMS = {
  query: 'q',
  // Legacy query-param compatibility. The canonical view now lives in the
  // /proxmox/backups/:view route segment.
  view: 'view',
  node: 'node',
  type: 'type',
  source: 'source',
  location: 'location',
  posture: 'posture',
  // An exception group from the backup verdict: guests sharing one posture reason.
  reason: 'reason',
  day: 'day',
} as const;
export const DOCKER_PATH = '/docker';
const DOCKER_DEFAULT_TAB = 'overview';
export const KUBERNETES_PATH = '/kubernetes';
const KUBERNETES_DEFAULT_TAB = 'overview';
export const TRUENAS_PATH = '/truenas';
const TRUENAS_DEFAULT_TAB = 'overview';
// The storage tab's kind filter, and the search each tab's table reads, so a
// link can open a tab already narrowed to one pool, app, VM or share.
export const TRUENAS_QUERY_PARAMS = {
  kind: 'kind',
  query: 'q',
} as const;
export const VMWARE_PATH = '/vmware';
const VMWARE_DEFAULT_TAB = 'overview';
export const ALERT_THRESHOLDS_PATH = '/alerts/thresholds';
export const PMG_THRESHOLDS_PATH = '/alerts/thresholds/mail-gateway';
// The Recovery section, whose fresh and stale hours colour every backup shield.
export const ALERT_BACKUP_THRESHOLDS_PATH = `${ALERT_THRESHOLDS_PATH}/proxmox#backups`;
export const ALERT_THRESHOLDS_QUERY_PARAMS = {
  query: 'q',
} as const;
export type AlertThresholdsTab =
  'proxmox' | 'docker' | 'kubernetes' | 'truenas' | 'vmware' | 'systems';

/** A thresholds tab, optionally already searched to one resource's rows. */
export const buildAlertThresholdsPath = (
  tab?: AlertThresholdsTab,
  options: { query?: string | null } = {},
): string => {
  const path = tab ? `${ALERT_THRESHOLDS_PATH}/${tab}` : ALERT_THRESHOLDS_PATH;
  const query = options.query?.trim();
  return query
    ? `${path}?${new URLSearchParams({ [ALERT_THRESHOLDS_QUERY_PARAMS.query]: query }).toString()}`
    : path;
};
const ALERT_HISTORY_PATH = '/alerts/history';
export const ALERT_HISTORY_QUERY_PARAMS = {
  query: 'q',
  period: 'period',
  severity: 'severity',
  alert: 'alert',
} as const;

/**
 * Alert History narrowed to one alert's occurrences, with its latest timeline
 * open. Notifications link here (`internal/notifications` builds the same
 * address), so the parameter name is a public contract.
 */
export const buildAlertHistoryAlertPath = (alertId: string): string =>
  `${ALERT_HISTORY_PATH}?${new URLSearchParams({ [ALERT_HISTORY_QUERY_PARAMS.alert]: alertId }).toString()}`;
export const PATROL_PATH = '/patrol';
const PATROL_ATTENTION_QUERY_PARAM = 'attention';
export const ACTIONS_PATH = '/actions';
export const INFRASTRUCTURE_MAP_PATH = '/map';
/** Where a new install starts: adding its first system. */
export const START_PATH = '/start';
export const SOFTWARE_UPDATES_PATH = '/software-updates';
export const SUMMARY_PATH = '/summary';
export const PATROL_CONTROL_ANCHOR = 'patrol-control';
export const PATROL_CONTROL_STARTER_QUERY_PARAM = 'patrolControlStarter';
export const PATROL_CONTROL_STARTER = 'patrol_control';
export const PATROL_CONTROL_PATH = `${PATROL_PATH}#${PATROL_CONTROL_ANCHOR}`;
export const PATROL_OPERATIONS_LOOP_ANCHOR = 'operations-loop';
export const PATROL_OPERATIONS_LOOP_STARTER_QUERY_PARAM = 'operationsLoopStarter';
export const PATROL_OPERATIONS_LOOP_PATROL_CONTROL_STARTER = PATROL_CONTROL_STARTER;
export const PATROL_OPERATIONS_LOOP_PATROL_AUTONOMY_STARTER = 'patrol_autonomy';
export const PATROL_OPERATIONS_LOOP_PRO_ACTIVATION_STARTER = 'pulse_pro_activation';
export const PATROL_OPERATIONS_LOOP_PATH = PATROL_CONTROL_PATH;
export const SETTINGS_API_ACCESS_PATH = '/settings/security/api';
export const SETTINGS_PULSE_INTELLIGENCE_PATH = '/settings/pulse-intelligence';
export const SETTINGS_PULSE_INTELLIGENCE_AGENTS_PATH = `${SETTINGS_PULSE_INTELLIGENCE_PATH}/agents`;
export const SETTINGS_PULSE_INTELLIGENCE_DISCOVERY_PATH = `${SETTINGS_PULSE_INTELLIGENCE_PATH}/discovery`;
export const API_TOKEN_CREATE_ANCHOR = 'api-token-create';
export const API_TOKEN_PRESET_QUERY_PARAM = 'tokenPreset';
export const PULSE_INTELLIGENCE_AGENT_TOKEN_PRESET = 'pulse-intelligence-agent';
export const EXTERNAL_AGENT_SETUP_ANCHOR = 'external-agent-setup';
export const EXTERNAL_AGENT_SETUP_PATH = `${SETTINGS_PULSE_INTELLIGENCE_AGENTS_PATH}#${EXTERNAL_AGENT_SETUP_ANCHOR}`;
export const PULSE_MCP_SETUP_ANCHOR = 'pulse-mcp-setup';
export const PULSE_MCP_LEGACY_SETUP_PATH = `${SETTINGS_API_ACCESS_PATH}#${PULSE_MCP_SETUP_ANCHOR}`;
export const PULSE_MCP_SETUP_PATH = EXTERNAL_AGENT_SETUP_PATH;
export const PULSE_MCP_TOKEN_SETUP_PATH = `${SETTINGS_API_ACCESS_PATH}?${API_TOKEN_PRESET_QUERY_PARAM}=${PULSE_INTELLIGENCE_AGENT_TOKEN_PRESET}#${API_TOKEN_CREATE_ANCHOR}`;

export const isExternalAgentSetupHash = (hash: string | null | undefined): boolean =>
  hash === `#${EXTERNAL_AGENT_SETUP_ANCHOR}` || hash === `#${PULSE_MCP_SETUP_ANCHOR}`;

export const DOCKER_QUERY_PARAMS = {
  alerts: 'alerts',
  host: 'host',
  query: 'q',
  status: 'status',
} as const;

export const KUBERNETES_QUERY_PARAMS = {
  cluster: 'cluster',
  namespace: 'namespace',
  query: 'q',
  status: 'status',
} as const;

export const STORAGE_QUERY_PARAMS = {
  tab: 'tab',
  group: 'group',
  source: 'source',
  status: 'status',
  diskRole: 'diskRole',
  diskGroup: 'diskGroup',
  node: 'node',
  query: 'q',
  resource: 'resource',
  sort: 'sort',
  order: 'order',
} as const;

const normalizeQueryValue = (value: string | null | undefined): string => (value || '').trim();

const normalizeWorkloadsType = (value: string | null | undefined): string =>
  canonicalizeWorkloadFilterType(normalizeQueryValue(value));

const firstNonEmpty = (values: Array<string | undefined | null>): string | undefined => {
  for (const value of values) {
    if (typeof value !== 'string') continue;
    const trimmed = value.trim();
    if (trimmed.length > 0) return trimmed;
  }
  return undefined;
};

type WorkloadsLinkOptions = {
  type?: string | null;
  platform?: string | null;
  runtime?: string | null;
  context?: string | null;
  namespace?: string | null;
  cluster?: string | null;
  agent?: string | null;
  resource?: string | null;
};

type DockerLinkOptions = {
  host?: string | null;
};

type KubernetesLinkOptions = {
  cluster?: string | null;
  namespace?: string | null;
};

type StorageLinkOptions = {
  tab?: string | null;
  group?: string | null;
  source?: string | null;
  status?: string | null;
  diskRole?: string | null;
  diskGroup?: string | null;
  node?: string | null;
  query?: string | null;
  resource?: string | null;
  sort?: string | null;
  order?: string | null;
};

export const parseWorkloadsLinkSearch = (search: string) => {
  const params = new URLSearchParams(search);
  return {
    type: normalizeQueryValue(params.get(WORKLOADS_QUERY_PARAMS.type)),
    platform: normalizeSourcePlatformQueryValue(params.get(WORKLOADS_QUERY_PARAMS.platform)),
    runtime: normalizeQueryValue(params.get(WORKLOADS_QUERY_PARAMS.runtime)),
    context: normalizeQueryValue(params.get(WORKLOADS_QUERY_PARAMS.context)),
    namespace: normalizeQueryValue(params.get(WORKLOADS_QUERY_PARAMS.namespace)),
    cluster: normalizeQueryValue(params.get(WORKLOADS_QUERY_PARAMS.cluster)),
    agent: normalizeQueryValue(params.get(WORKLOADS_QUERY_PARAMS.agent)),
    resource: normalizeQueryValue(params.get(WORKLOADS_QUERY_PARAMS.resource)),
  };
};

const serializedRouteSearch = (params: URLSearchParams): string => {
  const query = params.toString();
  return query ? `?${query}` : '';
};

type PatrolOperationsLoopStarter =
  | typeof PATROL_OPERATIONS_LOOP_PATROL_CONTROL_STARTER
  | typeof PATROL_OPERATIONS_LOOP_PATROL_AUTONOMY_STARTER
  | typeof PATROL_OPERATIONS_LOOP_PRO_ACTIVATION_STARTER;

type PatrolControlStarter = PatrolOperationsLoopStarter;

const isPatrolControlStarter = (starter: string): starter is PatrolControlStarter =>
  starter === PATROL_CONTROL_STARTER ||
  starter === PATROL_OPERATIONS_LOOP_PATROL_AUTONOMY_STARTER ||
  starter === PATROL_OPERATIONS_LOOP_PRO_ACTIVATION_STARTER;

export const buildPatrolControlPath = (
  options: {
    starter?: PatrolControlStarter | null;
  } = {},
): string => {
  const params = new URLSearchParams();
  const starter = normalizeQueryValue(options.starter);
  if (isPatrolControlStarter(starter)) {
    params.set(PATROL_CONTROL_STARTER_QUERY_PARAM, PATROL_CONTROL_STARTER);
  }
  return `${PATROL_PATH}${serializedRouteSearch(params)}#${PATROL_CONTROL_ANCHOR}`;
};

export const buildPatrolOperationsLoopPath = buildPatrolControlPath;

export const buildPatrolAttentionPath = (attentionItemId: string): string => {
  const params = new URLSearchParams();
  const normalized = normalizeQueryValue(attentionItemId);
  if (normalized) {
    params.set(PATROL_ATTENTION_QUERY_PARAM, normalized);
  }
  return `${PATROL_PATH}${serializedRouteSearch(params)}`;
};

export const parsePatrolAttentionItemId = (search: string): string =>
  normalizeQueryValue(new URLSearchParams(search).get(PATROL_ATTENTION_QUERY_PARAM));

export const PATROL_CONTROL_PATH_WITH_STARTER = buildPatrolControlPath({
  starter: PATROL_CONTROL_STARTER,
});

export const PATROL_CONTROL_OPERATIONS_LOOP_PATH = PATROL_CONTROL_PATH_WITH_STARTER;

export const PATROL_AUTONOMY_OPERATIONS_LOOP_PATH = buildPatrolControlPath({
  starter: PATROL_OPERATIONS_LOOP_PATROL_AUTONOMY_STARTER,
});

export const PATROL_PRO_ACTIVATION_OPERATIONS_LOOP_PATH = buildPatrolControlPath({
  starter: PATROL_OPERATIONS_LOOP_PRO_ACTIVATION_STARTER,
});

export const parsePatrolControlStarter = (search: string): PatrolControlStarter | '' => {
  const params = new URLSearchParams(search);
  const starter = normalizeQueryValue(
    firstNonEmpty([
      params.get(PATROL_CONTROL_STARTER_QUERY_PARAM),
      params.get(PATROL_OPERATIONS_LOOP_STARTER_QUERY_PARAM),
    ]),
  ).toLowerCase();
  if (isPatrolControlStarter(starter)) {
    return PATROL_CONTROL_STARTER;
  }
  return '';
};

export const parsePatrolOperationsLoopStarter = parsePatrolControlStarter;

export const buildWorkloadsRouteSearch = (options: WorkloadsLinkOptions = {}): string => {
  const params = new URLSearchParams();
  const type = normalizeWorkloadsType(options.type);
  const platform = normalizeSourcePlatformQueryValue(options.platform);
  const runtime = normalizeQueryValue(options.runtime);
  const context = normalizeQueryValue(options.context);
  const namespace = normalizeQueryValue(options.namespace);
  const cluster = normalizeQueryValue(options.cluster);
  const agent = normalizeQueryValue(options.agent);
  const resource = normalizeQueryValue(options.resource);
  if (type) params.set(WORKLOADS_QUERY_PARAMS.type, type);
  if (platform) params.set(WORKLOADS_QUERY_PARAMS.platform, platform);
  if (runtime) params.set(WORKLOADS_QUERY_PARAMS.runtime, runtime);
  if (context) params.set(WORKLOADS_QUERY_PARAMS.context, context);
  if (namespace) params.set(WORKLOADS_QUERY_PARAMS.namespace, namespace);
  if (cluster) params.set(WORKLOADS_QUERY_PARAMS.cluster, cluster);
  if (agent) params.set(WORKLOADS_QUERY_PARAMS.agent, agent);
  if (resource) params.set(WORKLOADS_QUERY_PARAMS.resource, resource);
  return serializedRouteSearch(params);
};

export const buildProxmoxPath = (tab: string = PROXMOX_DEFAULT_TAB): string => {
  const normalized = tab.trim().replace(/^\/+|\/+$/g, '');
  return normalized ? `${PROXMOX_PATH}/${normalized}` : PROXMOX_PATH;
};

export const buildProxmoxBackupsPath = (
  view: ProxmoxBackupsView = PROXMOX_BACKUPS_DEFAULT_VIEW,
): string => `${PROXMOX_BACKUPS_PATH}/${view}`;

export const buildStandalonePath = (tab: string = STANDALONE_DEFAULT_TAB): string => {
  const normalized = tab.trim().replace(/^\/+|\/+$/g, '');
  return normalized ? `${STANDALONE_PATH}/${normalized}` : STANDALONE_PATH;
};

export const buildDockerPath = (tab: string = DOCKER_DEFAULT_TAB): string => {
  const normalized = tab.trim().replace(/^\/+|\/+$/g, '');
  return normalized ? `${DOCKER_PATH}/${normalized}` : DOCKER_PATH;
};

export const buildDockerRouteSearch = (options: DockerLinkOptions = {}): string => {
  const params = new URLSearchParams();
  const host = normalizeQueryValue(options.host);
  if (host) params.set(DOCKER_QUERY_PARAMS.host, host);
  return serializedRouteSearch(params);
};

export const buildKubernetesPath = (tab: string = KUBERNETES_DEFAULT_TAB): string => {
  const normalized = tab.trim().replace(/^\/+|\/+$/g, '');
  return normalized ? `${KUBERNETES_PATH}/${normalized}` : KUBERNETES_PATH;
};

// The cluster and namespace scope the Kubernetes tabs read from the URL. The
// cluster value is the one the page matches rows on: the cluster id, or its
// name when no id is reported.
export const buildKubernetesRouteSearch = (options: KubernetesLinkOptions = {}): string => {
  const params = new URLSearchParams();
  const cluster = normalizeQueryValue(options.cluster);
  const namespace = normalizeQueryValue(options.namespace);
  if (cluster) params.set(KUBERNETES_QUERY_PARAMS.cluster, cluster);
  if (namespace) params.set(KUBERNETES_QUERY_PARAMS.namespace, namespace);
  return serializedRouteSearch(params);
};

export const buildTrueNASPath = (tab: string = TRUENAS_DEFAULT_TAB): string => {
  const normalized = tab.trim().replace(/^\/+|\/+$/g, '');
  return normalized ? `${TRUENAS_PATH}/${normalized}` : TRUENAS_PATH;
};

export const buildVmwarePath = (tab: string = VMWARE_DEFAULT_TAB): string => {
  const normalized = tab.trim().replace(/^\/+|\/+$/g, '');
  return normalized ? `${VMWARE_PATH}/${normalized}` : VMWARE_PATH;
};

export const parseStorageLinkSearch = (search: string) => {
  const params = new URLSearchParams(search);
  return {
    tab: normalizeQueryValue(params.get(STORAGE_QUERY_PARAMS.tab)),
    group: normalizeQueryValue(params.get(STORAGE_QUERY_PARAMS.group)),
    source: normalizeStorageSourceKey(params.get(STORAGE_QUERY_PARAMS.source)),
    status: normalizeQueryValue(params.get(STORAGE_QUERY_PARAMS.status)),
    diskRole: normalizeQueryValue(params.get(STORAGE_QUERY_PARAMS.diskRole)),
    diskGroup: normalizeQueryValue(params.get(STORAGE_QUERY_PARAMS.diskGroup)),
    node: normalizeQueryValue(params.get(STORAGE_QUERY_PARAMS.node)),
    query: normalizeQueryValue(params.get(STORAGE_QUERY_PARAMS.query)),
    resource: normalizeQueryValue(params.get(STORAGE_QUERY_PARAMS.resource)),
    sort: normalizeQueryValue(params.get(STORAGE_QUERY_PARAMS.sort)),
    order: normalizeQueryValue(params.get(STORAGE_QUERY_PARAMS.order)),
  };
};

export const buildStorageRouteSearch = (options: StorageLinkOptions = {}): string => {
  const params = new URLSearchParams();
  const tab = normalizeQueryValue(options.tab);
  const group = normalizeQueryValue(options.group);
  const source = normalizeStorageSourceKey(options.source);
  const status = normalizeQueryValue(options.status);
  const diskRole = normalizeQueryValue(options.diskRole);
  const diskGroup = normalizeQueryValue(options.diskGroup);
  const node = normalizeQueryValue(options.node);
  const query = normalizeQueryValue(options.query);
  const resource = normalizeQueryValue(options.resource);
  const sort = normalizeQueryValue(options.sort);
  const order = normalizeQueryValue(options.order);

  if (tab) params.set(STORAGE_QUERY_PARAMS.tab, tab);
  if (group) params.set(STORAGE_QUERY_PARAMS.group, group);
  if (source) params.set(STORAGE_QUERY_PARAMS.source, source);
  if (status) params.set(STORAGE_QUERY_PARAMS.status, status);
  if (diskRole) params.set(STORAGE_QUERY_PARAMS.diskRole, diskRole);
  if (diskGroup) params.set(STORAGE_QUERY_PARAMS.diskGroup, diskGroup);
  if (node) params.set(STORAGE_QUERY_PARAMS.node, node);
  if (query) params.set(STORAGE_QUERY_PARAMS.query, query);
  if (resource) params.set(STORAGE_QUERY_PARAMS.resource, resource);
  if (sort) params.set(STORAGE_QUERY_PARAMS.sort, sort);
  if (order) params.set(STORAGE_QUERY_PARAMS.order, order);

  return serializedRouteSearch(params);
};
