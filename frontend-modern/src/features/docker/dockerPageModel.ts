import {
  getPlatformResourceStaleNotice,
  getResourceStaleness,
  hasUnrelatedImpairedSourceFor,
} from '@/features/platformPage/resourceStaleness';
import {
  compareStaleSourceItems,
  getSourceLastReadingMs,
  parseStaleReportedAgeMs,
  pickLongerReportedAge,
  type StaleSourceItem,
} from '@/features/platformPage/staleSourceSummary';
import { formatRelativeTime } from '@/utils/format';
import { getServerNow } from '@/utils/relativeTimeClock';
import { getResourceSourceStatus } from '@/utils/resourceSourceHealth';
import { resolveResourcePlatformType } from '@/utils/sourcePlatforms';
import { matchesSearchTermSplit, splitSearchExclusions } from '@/utils/searchQuery';
import type {
  DockerStorageUsageMeta,
  Resource,
  ResourceIncident,
  ResourceType,
} from '@/types/resource';
import type { StatusIndicator, StatusIndicatorVariant } from '@/utils/status';
import {
  getInfrastructureSystemIdentityBadges,
  type ResourceBadge,
} from '@/utils/resourceBadgePresentation';
import { hasDockerRuntimeHostEvidence } from '@/utils/agentResources';
import { hasFailedAttachedAvailabilityCheck } from '@/utils/availabilityProbePresentation';
import { isFeatureAvailable } from '@/utils/featureReleases';

const DOCKER_HOST_TYPES = new Set<ResourceType>(['agent', 'docker-host']);
const DOCKER_CONTAINER_TYPES = new Set<ResourceType>(['app-container']);
const DOCKER_SERVICE_TYPES = new Set<ResourceType>(['docker-service']);
const DOCKER_IMAGE_TYPES = new Set<ResourceType>(['docker-image']);
const DOCKER_VOLUME_TYPES = new Set<ResourceType>(['docker-volume']);
const DOCKER_NETWORK_TYPES = new Set<ResourceType>(['docker-network']);
const DOCKER_TASK_TYPES = new Set<ResourceType>(['docker-task']);
const DOCKER_SWARM_NODE_TYPES = new Set<ResourceType>(['docker-swarm-node']);
const DOCKER_SECRET_TYPES = new Set<ResourceType>(['docker-secret']);
const DOCKER_CONFIG_TYPES = new Set<ResourceType>(['docker-config']);

export type DockerPageTabId =
  'overview' | 'updates' | 'applications' | 'images' | 'storage' | 'networks' | 'swarm';

type DockerTabSpec = {
  id: DockerPageTabId;
  label: string;
  path: string;
};

export const DOCKER_TAB_SPECS: readonly DockerTabSpec[] = [
  // Keep the runtime lens at operator-workflow granularity. Overview owns
  // runtime hosts plus primary container workloads; detailed supporting object
  // inventory belongs in the Images, Storage, Networks, and Swarm workflows.
  { id: 'overview', label: 'Overview', path: '/docker/overview' },
  { id: 'updates', label: 'Updates', path: '/docker/updates' },
  { id: 'applications', label: 'Applications', path: '/docker/applications' },
  { id: 'images', label: 'Images', path: '/docker/images' },
  { id: 'storage', label: 'Storage', path: '/docker/storage' },
  { id: 'networks', label: 'Networks', path: '/docker/networks' },
  { id: 'swarm', label: 'Swarm', path: '/docker/swarm' },
] as const;

const asTrimmedString = (value: unknown): string => (typeof value === 'string' ? value.trim() : '');

const DOCKER_ROUTE_TAB_ALIASES: Record<string, DockerPageTabId> = {
  containers: 'overview',
  configs: 'swarm',
  secrets: 'swarm',
  services: 'swarm',
  'swarm-nodes': 'swarm',
  tasks: 'swarm',
  volumes: 'storage',
};

export const resolveDockerPageTabId = (segment: string | undefined): DockerPageTabId => {
  const normalized = asTrimmedString(segment).toLowerCase();
  if (!normalized) return 'overview';
  const direct = DOCKER_TAB_SPECS.find((tab) => tab.id === normalized);
  if (direct) return direct.id;
  return DOCKER_ROUTE_TAB_ALIASES[normalized] ?? 'overview';
};

const isDockerPlatform = (resource: Resource): boolean =>
  resolveResourcePlatformType(resource) === 'docker';

const isDockerRuntimeHost = (resource: Resource): boolean =>
  hasDockerRuntimeHostEvidence(resource) ||
  (DOCKER_HOST_TYPES.has(resource.type) && isDockerPlatform(resource));

// `containerState` reasons that mean the container will not stay up on its
// own. Distinct from `exited` with exit code 0, which is just a stopped
// container, and from `restarting`, which is in-flight.
const FATAL_CONTAINER_STATES = new Set(['dead', 'removing', 'oomkilled']);

// Container states that read as deliberately stopped rather than as a
// problem. Pulse should surface these as muted, not as success or danger.
const STOPPED_CONTAINER_STATES = new Set(['created', 'paused', 'stopped', 'exited']);

// Unified statuses that stand in when a container reports no state of its own.
const CONTAINER_LOST_STATUSES = new Set([
  'offline',
  'error',
  'failed',
  'down',
  'unreachable',
  'disconnected',
  'timeout',
]);
const CONTAINER_DEGRADED_STATUSES = new Set(['degraded', 'warning', 'partial', 'recovering']);

const normalizeDockerToken = (value: unknown): string =>
  typeof value === 'string'
    ? value
        .trim()
        .toLowerCase()
        .replace(/[\s_-]/g, '')
    : '';

const dockerDisplayName = (resource: Resource): string =>
  asTrimmedString(resource.displayName) ||
  asTrimmedString(resource.name) ||
  asTrimmedString(resource.docker?.serviceName) ||
  asTrimmedString(resource.docker?.nodeName) ||
  resource.id;

// Docker's own container state, or the unified resource status when an agent
// did not report one; "online" there means the container is running.
export const dockerContainerRunState = (resource: Resource): string => {
  // A blank reported state is no report: fall back to the unified status.
  const state =
    normalizeDockerToken(resource.docker?.containerState) || normalizeDockerToken(resource.status);
  return state === 'online' ? 'running' : state;
};

// v5 flagged crash-loopers in the restarts column; a container that restarted
// more than this many times needs an operator's eye even while "running".
// Docker's restart count covers the container's life, not a recent window:
// the alert engine owns the windowed restart-loop alert.
const DOCKER_RESTART_ATTENTION_THRESHOLD = 5;

// "7 restarts" for a running container past the restart threshold, the one
// restart verdict the row dot, the State words, the sort and the drawer share.
export const dockerContainerRestartAttentionLabel = (resource: Resource): string | undefined => {
  const restarts = resource.docker?.restartCount;
  if (dockerContainerRunState(resource) !== 'running') return undefined;
  if (typeof restarts !== 'number' || restarts <= DOCKER_RESTART_ATTENTION_THRESHOLD) {
    return undefined;
  }
  return `${restarts} restarts`;
};

// Docker's restart count is a total, not a rate, which the hover says.
export const dockerContainerRestartCountTitle = (restarts: number): string =>
  `Docker has restarted it ${restarts} times in total, not necessarily recently`;

// Short on purpose: the State column is sized for words up to about
// "Exited (139)". "Not responding" was cut to "Not respo…" in a 500px window
// and at the narrow end of the laptop layout; the hover carries the detail.
export const DOCKER_CONTAINER_NOT_RESPONDING_LABEL = 'No answer';

// A running container whose attached availability check is failing. A stopped
// container is left to its own state: nobody expects it to answer.
const dockerContainerNotResponding = (resource: Resource): boolean =>
  dockerContainerRunState(resource) === 'running' && hasFailedAttachedAvailabilityCheck(resource);

// ignoreRestartCount: for a surface that shows the count on its own (a Restarts
// column or drawer row).
export function mapDockerContainerStatus(
  resource: Resource,
  options: { ignoreRestartCount?: boolean } = {},
): StatusIndicator {
  const state = dockerContainerRunState(resource);
  const health = normalizeDockerToken(resource.docker?.health);
  const exitCode = resource.docker?.exitCode;

  if (FATAL_CONTAINER_STATES.has(state)) {
    return { variant: 'danger', label: state === 'oomkilled' ? 'OOMKilled' : titleCase(state) };
  }
  // Docker keeps the last health status on a stopped or paused container
  // (#1724), so a health check only speaks for a running one, or for one whose
  // state was never reported.
  if ((state === 'running' || !state) && health === 'unhealthy') {
    return { variant: 'danger', label: 'Unhealthy' };
  }
  if (state === 'exited' && typeof exitCode === 'number' && exitCode !== 0) {
    return { variant: 'danger', label: `Exited (${exitCode})` };
  }
  if (state === 'restarting') return { variant: 'warning', label: 'Restarting' };
  if (state === 'running' && health === 'starting') {
    return { variant: 'warning', label: 'Starting' };
  }
  // Docker only knows the container is up. An availability check attached to
  // it that has failed past its threshold says the service inside stopped
  // answering, which a plain "Running" would hide. Same predicate and tone as
  // a guest row, so the dot agrees with the alert the check raises.
  if (dockerContainerNotResponding(resource)) {
    return { variant: 'warning', label: DOCKER_CONTAINER_NOT_RESPONDING_LABEL };
  }
  const restartLabel = options.ignoreRestartCount
    ? undefined
    : dockerContainerRestartAttentionLabel(resource);
  if (restartLabel) return { variant: 'warning', label: restartLabel };
  if (state === 'running') {
    return { variant: 'success', label: health === 'healthy' ? 'Healthy' : 'Running' };
  }
  if (STOPPED_CONTAINER_STATES.has(state)) {
    return { variant: 'muted', label: titleCase(state) };
  }
  // With no container state reported, the unified status stands in, read as
  // every other resource's dot reads it: lost contact is danger, a degraded
  // or warning status is warning. Unknown stays muted.
  if (!normalizeDockerToken(resource.docker?.containerState)) {
    if (CONTAINER_LOST_STATUSES.has(state)) return { variant: 'danger', label: titleCase(state) };
    if (CONTAINER_DEGRADED_STATUSES.has(state)) {
      return { variant: 'warning', label: titleCase(state) };
    }
  }
  if (!state) return { variant: 'muted', label: 'Unknown' };
  return { variant: 'muted', label: titleCase(state) };
}

// Docker's update states that leave a service mid-change: an update paused on
// a failure, a rollback under way, or a rollback that itself paused.
const DOCKER_SERVICE_UPDATE_ATTENTION: Record<string, string> = {
  paused: 'Update paused',
  rollbackstarted: 'Rolling back',
  rollbackpaused: 'Rollback paused',
};

// The service's update verdict, when its update state needs a look.
export const dockerServiceUpdateAttention = (resource: Resource): StatusIndicator | undefined => {
  const label =
    DOCKER_SERVICE_UPDATE_ATTENTION[normalizeDockerToken(resource.docker?.serviceUpdate?.state)];
  return label ? { variant: 'warning', label } : undefined;
};

// Tasks of a job stop once they have done their work, so a job is judged by the
// tasks that run or have finished.
export const isDockerJobService = (resource: Resource): boolean =>
  asTrimmedString(resource.docker?.mode).endsWith('-job');

// The service's replica verdict alone: what its Running count says.
export const dockerServiceReplicaStatus = (resource: Resource): StatusIndicator => {
  const desired = resource.docker?.desiredTasks ?? 0;
  const running = resource.docker?.runningTasks ?? 0;
  const completed = resource.docker?.completedTasks ?? 0;
  if (desired <= 0) {
    // Nothing left to run: its one-shot tasks finished, or no node takes a
    // global service.
    if (completed > 0) return { variant: 'success', label: 'Completed' };
    if (asTrimmedString(resource.docker?.mode).startsWith('global')) {
      return { variant: 'muted', label: 'No tasks' };
    }
    return { variant: 'muted', label: 'Scaled to 0' };
  }
  if (isDockerJobService(resource)) {
    if (completed >= desired) return { variant: 'success', label: 'Completed' };
    if (running + completed >= desired) return { variant: 'success', label: 'Running' };
    const label = `${running + completed} / ${desired} running or finished`;
    return { variant: running + completed <= 0 ? 'danger' : 'warning', label };
  }
  if (running >= desired) return { variant: 'success', label: 'Healthy' };
  if (running <= 0) return { variant: 'danger', label: `0 / ${desired} running` };
  return { variant: 'warning', label: `${running} / ${desired} running` };
};

export const DOCKER_STALE_READINGS_LABEL = 'Stale data';
export const DOCKER_COLLECTION_ERROR_LABEL = 'Collection error';

export type DockerFreshnessKind = 'stale' | 'collection-error';

export interface DockerStaleNotice {
  kind?: DockerFreshnessKind;
  label: string;
  age: string | null;
  detail: string;
  /** Unix ms of the impaired Docker/agent source's own last reading, when valid. */
  lastReadingMs?: number | null;
  /** True when the notice reflects a collection error without explicit staleness. */
  isErrorOnly?: boolean;
  /** Underlying impaired source error message, when present. */
  sourceError?: string;
}

interface ResolvedDockerStaleNotice {
  kind: DockerFreshnessKind;
  label: string;
  cueLabel: string;
  age: string | null;
  detail: string;
}

export const isDockerCollectionErrorNotice = (
  notice: Pick<DockerStaleNotice, 'kind' | 'isErrorOnly'> | null | undefined,
): boolean => Boolean(notice && (notice.kind === 'collection-error' || notice.isErrorOnly));

const DOCKER_ERROR_SOURCE_STATUSES = new Set(['error', 'failed', 'unauthorized']);
const DOCKER_HEALTHY_SOURCE_STATUSES = new Set(['online', 'running', 'healthy', 'connected', 'ok']);
const MIN_VALID_DOCKER_TIMESTAMP_MS = Date.UTC(2000, 0, 1);

const isHealthyDockerSource = (entry: { status?: unknown; error?: unknown } | undefined): boolean =>
  Boolean(
    entry &&
    !asTrimmedString(entry.error) &&
    DOCKER_HEALTHY_SOURCE_STATUSES.has(normalizeDockerToken(entry.status)),
  );

const formatDockerCompactAge = (lastReadingMs: number, nowMs: number): string | null => {
  const rel = formatRelativeTime(lastReadingMs, { compact: true, emptyText: '', now: nowMs });
  if (!rel || rel === 'just now' || rel === '—') return null;
  return rel.replace(/\s+ago$/i, '').trim() || null;
};

// Resolve a compact silence age ("25m", "3h") from the impaired Docker/agent
// source's own lastSeen timestamp and any backend-reported telemetry_stale age.
// Prefers the live-ticking timestamp once it reaches or passes the backend age
// so row cues and open drawers stay in lockstep with the top stale banner.
export const resolveDockerStaleAge = (
  lastReadingMs: number | null | undefined,
  reportedAge: string | null | undefined,
  nowMs = getServerNow(),
): string | null => {
  if (
    typeof lastReadingMs === 'number' &&
    Number.isFinite(lastReadingMs) &&
    lastReadingMs >= MIN_VALID_DOCKER_TIMESTAMP_MS
  ) {
    const liveAge = formatDockerCompactAge(lastReadingMs, nowMs);
    const reportedMs = parseStaleReportedAgeMs(reportedAge ?? null);
    const elapsedMs = nowMs - lastReadingMs;
    if (liveAge !== null && (reportedMs === null || elapsedMs >= reportedMs)) {
      return liveAge;
    }
  }
  return asTrimmedString(reportedAge) || null;
};

export const formatDockerStaleCueLabel = (
  age: string | null | undefined,
  label: string = DOCKER_STALE_READINGS_LABEL,
): string => (age ? `${label} · ${age}` : label);

export const buildDockerStaleDetail = (
  isCollectionError: boolean,
  age: string | null,
  sourceError?: string,
): string => {
  const base = isCollectionError
    ? age
      ? `Docker collection error (last report ${age} ago) — showing the last report received.`
      : 'Docker collection error — showing the last report received.'
    : age
      ? `No Docker report for ${age} — showing the last values received.`
      : 'Showing the last Docker report — no fresh update received recently.';
  return sourceError ? `${base} Last error: ${sourceError}` : base;
};

export const resolveDockerStaleNoticeAt = (
  notice: DockerStaleNotice,
  nowMs: number,
): ResolvedDockerStaleNotice => {
  const isCollectionError = isDockerCollectionErrorNotice(notice);
  const kind: DockerFreshnessKind = isCollectionError ? 'collection-error' : 'stale';
  const label =
    notice.label ||
    (isCollectionError ? DOCKER_COLLECTION_ERROR_LABEL : DOCKER_STALE_READINGS_LABEL);
  const age = resolveDockerStaleAge(notice.lastReadingMs, notice.age, nowMs);
  const hasMetadata =
    notice.kind !== undefined ||
    notice.lastReadingMs !== undefined ||
    notice.isErrorOnly !== undefined ||
    notice.sourceError !== undefined;
  return {
    kind,
    label,
    cueLabel: formatDockerStaleCueLabel(age, label),
    age,
    detail: hasMetadata
      ? buildDockerStaleDetail(isCollectionError, age, notice.sourceError)
      : notice.detail,
  };
};

// Backend owns staleness via `health` (`verdict === 'stale'` or `telemetry_stale`)
// and per-source freshness (`sourceStatus.docker` / `sourceStatus.agent`). Keep
// last-reported values visible while preventing stale snapshots from reading green.
const resolveDockerStaleNotice = (
  resource: Resource | undefined | null,
  nowMs: number | undefined,
  scope: 'inventory' | 'storage-usage' | 'docker-only',
): DockerStaleNotice | null => {
  if (!resource) return null;
  const dockerSource = getResourceSourceStatus(resource, 'docker');
  const dockerStatus = normalizeDockerToken(dockerSource?.status);
  // Engine storage and container inventory figures come from Docker, not the
  // linked machine agent. Older inventory without a Docker verdict keeps its
  // existing fallback.
  const dockerOnly =
    (scope === 'storage-usage' || scope === 'docker-only') && Boolean(dockerStatus);
  const agentSource = dockerOnly ? undefined : getResourceSourceStatus(resource, 'agent');
  const agentStatus = normalizeDockerToken(agentSource?.status);
  // On multi-source unified hosts (for example a Proxmox node running Docker),
  // ignore resource-wide backend telemetry_stale when Docker (and any linked
  // agent) are explicitly healthy and an unrelated source is impaired.
  const dockerHealthy = isHealthyDockerSource(dockerSource);
  const agentHealthy = isHealthyDockerSource(agentSource);
  const hasOwnHealthyCoverage =
    (dockerHealthy && (!agentSource || agentHealthy)) || (!dockerSource && agentHealthy);
  const unrelatedImpaired =
    hasOwnHealthyCoverage &&
    hasUnrelatedImpairedSourceFor(resource, dockerHealthy ? 'docker' : 'agent', {
      countSourceErrors: true,
    });
  const healthStale = dockerOnly || unrelatedImpaired ? null : getResourceStaleness(resource);
  const isStale = Boolean(healthStale) || dockerStatus === 'stale' || agentStatus === 'stale';
  const isError =
    DOCKER_ERROR_SOURCE_STATUSES.has(dockerStatus) || DOCKER_ERROR_SOURCE_STATUSES.has(agentStatus);
  if (!isStale && !isError) return null;

  const sourceError = asTrimmedString(dockerSource?.error) || asTrimmedString(agentSource?.error);
  const kind: DockerFreshnessKind = isError ? 'collection-error' : 'stale';
  const label = isError ? DOCKER_COLLECTION_ERROR_LABEL : DOCKER_STALE_READINGS_LABEL;
  const isErrorOnly = isError && !isStale;
  const lastReadingMs = dockerOnly
    ? getSourceLastReadingMs(resource, 'docker')
    : getDockerResourceLastReadingMs(resource);
  // For an explicit collection error, only use the impaired source's own receipt
  // timestamp rather than a resource-wide health staleness age that may belong
  // to another source.
  const reportedAge = isError ? null : (healthStale?.age ?? null);
  const age =
    nowMs !== undefined ? resolveDockerStaleAge(lastReadingMs, reportedAge, nowMs) : reportedAge;
  return {
    kind,
    label,
    age,
    detail: buildDockerStaleDetail(isError, age, sourceError || undefined),
    ...(lastReadingMs !== null ? { lastReadingMs } : {}),
    ...(isErrorOnly ? { isErrorOnly: true } : {}),
    ...(sourceError ? { sourceError } : {}),
  };
};

export const getDockerStaleNotice = (
  resource: Resource | undefined | null,
  nowMs?: number,
): DockerStaleNotice | null => resolveDockerStaleNotice(resource, nowMs, 'inventory');

// The Storage tab combines engine usage and volumes. Only engine-usage host
// rows opt in; keep the volume warning behavior unchanged.
export const getDockerStorageStaleNotice = (resource: Resource): DockerStaleNotice | null =>
  resolveDockerStaleNotice(
    resource,
    undefined,
    resource.type === 'docker-volume' ? 'inventory' : 'storage-usage',
  );

// Container rows and host group headers reflect Docker engine inventory, not
// linked host-agent metrics. When the host carries a Docker source verdict,
// read Docker freshness directly; otherwise keep legacy fallback behavior
// without letting an unrelated impaired source fabricate staleness.
export const getDockerHostContainersStaleNotice = (
  host: Resource | undefined | null,
  nowMs?: number,
): DockerStaleNotice | null => resolveDockerStaleNotice(host, nowMs, 'docker-only');

export const getDockerContainerStaleNotice = (
  resource: Resource | undefined | null,
  parentHost?: Resource | null,
  nowMs?: number,
): DockerStaleNotice | null => {
  if (!resource) return null;
  const ownNotice = resolveDockerStaleNotice(resource, nowMs, 'docker-only');
  if (ownNotice) return ownNotice;
  if (isHealthyDockerSource(getResourceSourceStatus(resource, 'docker'))) {
    return null;
  }
  return parentHost ? getDockerHostContainersStaleNotice(parentHost, nowMs) : null;
};

type DockerStaleNoticeReader = (resource: Resource) => DockerStaleNotice | null;

const isImpairedDockerSourceStatus = (status: unknown): boolean => {
  const normalized = normalizeDockerToken(status);
  return normalized === 'stale' || DOCKER_ERROR_SOURCE_STATUSES.has(normalized);
};

// Read only the impaired source's own lastSeen timestamp so a connected host
// agent cannot mask a silent Docker collector on the same host.
export const getDockerResourceLastReadingMs = (resource: Resource | undefined): number | null => {
  if (!resource) return null;
  const dockerSource = getResourceSourceStatus(resource, 'docker');
  const agentSource = getResourceSourceStatus(resource, 'agent');
  if (isImpairedDockerSourceStatus(dockerSource?.status)) {
    return getSourceLastReadingMs(resource, 'docker');
  }
  if (isImpairedDockerSourceStatus(agentSource?.status)) {
    return getSourceLastReadingMs(resource, 'agent');
  }
  return getSourceLastReadingMs(resource, 'docker') ?? getSourceLastReadingMs(resource, 'agent');
};

interface DockerStaleApplicationHostEntry {
  app: {
    hostId: string;
    host?: Resource;
    containers: Resource[];
  };
  hostLabel: string;
  staleness: DockerStaleNotice | null;
}

export const summarizeStaleDockerApplicationHosts = (
  entries: readonly DockerStaleApplicationHostEntry[],
): StaleSourceItem[] => {
  const byHost = new Map<string, StaleSourceItem>();
  for (const entry of entries) {
    if (!entry.staleness) continue;
    const isCollectionError = isDockerCollectionErrorNotice(entry.staleness);
    const notices: DockerStaleNotice[] = [];
    if (entry.app.host) {
      const notice = getDockerStaleNotice(entry.app.host);
      if (notice) notices.push(notice);
    }
    for (const container of entry.app.containers) {
      const notice = getDockerStaleNotice(container);
      if (notice) notices.push(notice);
    }
    let lastReadingMs: number | null = entry.staleness.lastReadingMs ?? null;
    let reportedAge: string | null = entry.staleness.age ?? null;
    for (const notice of notices) {
      if (isCollectionError && !isDockerCollectionErrorNotice(notice)) continue;
      const ms = notice.lastReadingMs ?? null;
      if (ms !== null && (lastReadingMs === null || ms < lastReadingMs)) {
        lastReadingMs = ms;
      }
      reportedAge = pickLongerReportedAge(reportedAge, notice.age ?? null);
    }
    const name =
      entry.hostLabel !== '—'
        ? entry.hostLabel
        : asTrimmedString(entry.app.host?.displayName) ||
          asTrimmedString(entry.app.host?.name) ||
          entry.app.hostId;
    const existing = byHost.get(entry.app.hostId);
    if (!existing) {
      byHost.set(entry.app.hostId, {
        id: entry.app.hostId,
        name,
        lastReadingMs,
        reportedAge,
      });
    } else {
      if (
        lastReadingMs !== null &&
        (existing.lastReadingMs === null || lastReadingMs < existing.lastReadingMs)
      ) {
        existing.lastReadingMs = lastReadingMs;
      }
      existing.reportedAge = pickLongerReportedAge(existing.reportedAge, reportedAge);
    }
  }
  return [...byHost.values()].sort((a, b) => compareStaleSourceItems(a, b));
};

// Keep failure/attention verdicts ahead of staleness so operators still see
// 0/3 running, rollbacks, failed tasks, or unreachable managers, while turning
// stale healthy/muted snapshots amber.
export const applyDockerSourceFreshness = (
  resource: Resource,
  base: StatusIndicator,
  getNotice: DockerStaleNoticeReader = getDockerStaleNotice,
): StatusIndicator => {
  if (base.variant === 'danger' || base.variant === 'warning') return base;
  const notice = getNotice(resource);
  if (notice) {
    return { variant: 'warning', label: notice.label };
  }
  return base;
};

// The row dot: no replicas running outranks a rollout in progress, which
// outranks a partial count; stale snapshots never read healthy.
export function mapDockerServiceStatus(resource: Resource): StatusIndicator {
  const replicas = dockerServiceReplicaStatus(resource);
  if (replicas.variant === 'danger') return replicas;
  return applyDockerSourceFreshness(resource, dockerServiceUpdateAttention(resource) ?? replicas);
}

export function mapDockerTaskReportedStatus(resource: Resource): StatusIndicator {
  const current = normalizeDockerToken(resource.docker?.currentState);
  const desired = normalizeDockerToken(resource.docker?.desiredState);
  if (current === 'failed' || current === 'rejected' || current === 'orphaned') {
    return { variant: 'danger', label: titleCase(current) };
  }
  if (current === 'running') return { variant: 'success', label: 'Running' };
  if (current === 'complete') return { variant: 'success', label: 'Complete' };
  if (current === 'shutdown' && desired === 'shutdown') {
    return { variant: 'muted', label: 'Shutdown' };
  }
  if (
    current === 'preparing' ||
    current === 'starting' ||
    current === 'pending' ||
    current === 'assigned' ||
    current === 'accepted' ||
    current === 'ready'
  ) {
    return { variant: 'warning', label: titleCase(current) };
  }
  if (!current) return { variant: 'muted', label: 'Unknown' };
  return { variant: 'muted', label: titleCase(current) };
}

export function mapDockerTaskStatus(resource: Resource): StatusIndicator {
  return applyDockerSourceFreshness(resource, mapDockerTaskReportedStatus(resource));
}

export function mapDockerSwarmNodeStatus(resource: Resource): StatusIndicator {
  const availability = normalizeDockerToken(resource.docker?.availability);
  const reachability = normalizeDockerToken(resource.docker?.managerReachability);
  const role = normalizeDockerToken(resource.docker?.nodeRole);
  const status = normalizeDockerToken(resource.status);

  if (role === 'manager' && reachability === 'unreachable') {
    return { variant: 'danger', label: 'Manager unreachable' };
  }
  if (status === 'offline' || status === 'stopped' || status === 'failed') {
    return { variant: 'danger', label: 'Down' };
  }
  if (availability === 'drain') return { variant: 'warning', label: 'Drained' };
  if (availability === 'pause') {
    return applyDockerSourceFreshness(resource, { variant: 'muted', label: 'Paused' });
  }
  if (status === 'degraded' || status === 'warning') {
    return { variant: 'warning', label: 'Degraded' };
  }
  // Availability is what the operator asked for, not whether the node is up: it
  // only stands in when no state was reported.
  if (
    status === 'online' ||
    status === 'running' ||
    (availability === 'active' && !normalizeDockerToken(resource.docker?.currentState))
  ) {
    return applyDockerSourceFreshness(resource, {
      variant: 'success',
      label: resource.docker?.leader ? 'Leader' : 'Ready',
    });
  }
  return applyDockerSourceFreshness(resource, { variant: 'muted', label: 'Unknown' });
}

const titleCase = (value: string): string =>
  value ? value.charAt(0).toUpperCase() + value.slice(1) : '';

// Attention-first ordering: rows that need an operator's eye float to the
// top of the table. Tie-broken by display name for stable rendering.
const STATUS_VARIANT_RANK: Record<StatusIndicatorVariant, number> = {
  danger: 0,
  warning: 1,
  info: 2,
  muted: 3,
  success: 4,
};

const compareByDockerStatus = (
  mapper: (resource: Resource) => StatusIndicator,
): ((left: Resource, right: Resource) => number) => {
  return (left, right) => {
    const rankDelta =
      STATUS_VARIANT_RANK[mapper(left).variant] - STATUS_VARIANT_RANK[mapper(right).variant];
    if (rankDelta !== 0) return rankDelta;
    return dockerDisplayName(left).localeCompare(dockerDisplayName(right));
  };
};

export const createDockerContainerComparator = (
  getNotice: DockerStaleNoticeReader = getDockerStaleNotice,
): ((left: Resource, right: Resource) => number) =>
  compareByDockerStatus((resource) =>
    applyDockerSourceFreshness(resource, mapDockerContainerStatus(resource), getNotice),
  );

export const compareDockerContainers = createDockerContainerComparator();
export const compareDockerServices = compareByDockerStatus(mapDockerServiceStatus);
export const compareDockerTasks = compareByDockerStatus(mapDockerTaskStatus);
export const compareDockerSwarmNodes = compareByDockerStatus(mapDockerSwarmNodeStatus);

export type DockerResourceStatusFilter = 'all' | 'online' | 'degraded' | 'offline';

const ONLINE_STATUSES = new Set<string>(['online', 'running']);
const DEGRADED_STATUSES = new Set<string>(['degraded', 'warning', 'paused']);
const OFFLINE_STATUSES = new Set<string>(['offline', 'stopped']);

const mapResourceStatusToTriad = (
  status: string | undefined,
): Exclude<DockerResourceStatusFilter, 'all'> | 'unknown' => {
  if (!status) return 'unknown';
  const normalized = status.trim().toLowerCase();
  if (ONLINE_STATUSES.has(normalized)) return 'online';
  if (DEGRADED_STATUSES.has(normalized)) return 'degraded';
  if (OFFLINE_STATUSES.has(normalized)) return 'offline';
  return 'unknown';
};

// The Healthy / Attention / Offline chip a row is counted under. A running
// container is healthy only when its own dot is green: a failing or starting
// health check, a failing availability check or many restarts need attention.
export const dockerResourceStatusTriad = (
  resource: Resource,
  getNotice: DockerStaleNoticeReader = getDockerStaleNotice,
): Exclude<DockerResourceStatusFilter, 'all'> | 'unknown' => {
  // The unified status reads a finished job as down, for want of running tasks.
  const triad =
    resource.type === 'docker-service' &&
    isDockerJobService(resource) &&
    dockerServiceReplicaStatus(resource).variant === 'success'
      ? 'online'
      : mapResourceStatusToTriad(resource.status);
  if ((triad === 'online' || triad === 'unknown') && getNotice(resource)) {
    return 'degraded';
  }
  if (triad === 'online' && resource.type === 'app-container') {
    return mapDockerContainerStatus(resource).variant === 'success' ? triad : 'degraded';
  }
  // Every replica can run while an update is paused or rolling back.
  if (triad === 'online' && resource.type === 'docker-service') {
    return dockerServiceUpdateAttention(resource) ? 'degraded' : triad;
  }
  return triad;
};

const numberToken = (value: number | undefined): string | undefined =>
  typeof value === 'number' ? String(value) : undefined;

const dockerPortToken = (
  port: NonNullable<NonNullable<Resource['docker']>['ports']>[number],
): string => {
  const protocol = asTrimmedString(port.protocol)?.toLowerCase() || 'tcp';
  const privatePort = numberToken(port.privatePort);
  const publicPort = numberToken(port.publicPort);
  const ip = asTrimmedString(port.ip);
  if (privatePort && publicPort) {
    return `${ip ? `${ip}:` : ''}${publicPort}->${privatePort}/${protocol}`;
  }
  if (privatePort) return `${privatePort}/${protocol}`;
  if (publicPort) return `${ip ? `${ip}:` : ''}${publicPort}/${protocol}`;
  return protocol;
};

type DockerContainerPort = NonNullable<NonNullable<Resource['docker']>['ports']>[number];
type DockerContainerNetwork = NonNullable<NonNullable<Resource['docker']>['networks']>[number];

export type DockerNetworkAttachmentRow = {
  id: string;
  resource: Resource;
  name: string;
  networkName: string;
  address: string;
  image: string;
  state: string;
  health: string;
  ports: string;
  status: StatusIndicator;
  searchText: string;
};

export const dockerContainerPortLabel = (port: DockerContainerPort): string =>
  dockerPortToken(port);

export const dockerContainerPortsSummary = (resource: Resource): string =>
  (resource.docker?.ports ?? [])
    .map((port) => dockerContainerPortLabel(port))
    .filter((value) => value.trim().length > 0)
    .join(', ') || '—';

// Docker prints a port published on every interface with the 0.0.0.0 (and
// again the ::) address in front, which fills a narrow Ports cell before the
// mapping is reached. The table cell keeps only the mapping for those, folds
// the IPv4/IPv6 pair into one entry, and keeps a specific address such as
// 127.0.0.1, which says who can connect. The title, drawer and search keep the
// full form.
const ALL_INTERFACE_PORT_ADDRESSES = new Set(['0.0.0.0', '::', '[::]']);

export const dockerContainerPortsCompactSummary = (resource: Resource): string =>
  [
    ...new Set(
      (resource.docker?.ports ?? [])
        .map((port) =>
          dockerPortToken(
            ALL_INTERFACE_PORT_ADDRESSES.has(asTrimmedString(port.ip) ?? '')
              ? { ...port, ip: undefined }
              : port,
          ),
        )
        .filter((value) => value.trim().length > 0),
    ),
  ].join(', ') || '—';

const dockerContainerNetworkAddress = (
  network: DockerContainerNetwork | undefined,
  relationship: NonNullable<Resource['relationships']>[number] | undefined,
): string =>
  asTrimmedString(network?.ipv4) ||
  asTrimmedString(network?.ipv6) ||
  asTrimmedString(relationship?.metadata?.ipv4) ||
  asTrimmedString(relationship?.metadata?.ipv6) ||
  '—';

const dockerContainerNetworkName = (
  network: DockerContainerNetwork | undefined,
  relationship: NonNullable<Resource['relationships']>[number] | undefined,
  fallbackName: string,
): string =>
  asTrimmedString(network?.name) ||
  asTrimmedString(relationship?.metadata?.networkName) ||
  fallbackName;

const findContainerNetworkAttachment = (
  network: Resource,
  container: Resource,
): DockerContainerNetwork | undefined => {
  const networkName = asTrimmedString(network.name || network.displayName).toLowerCase();
  if (!networkName) return undefined;
  return container.docker?.networks?.find(
    (attachment) => asTrimmedString(attachment.name).toLowerCase() === networkName,
  );
};

const dockerHostScopeMatches = (network: Resource, container: Resource): boolean => {
  const networkHostSourceId = asTrimmedString(network.docker?.hostSourceId);
  const containerHostSourceId = asTrimmedString(container.docker?.hostSourceId);
  if (networkHostSourceId && containerHostSourceId) {
    return networkHostSourceId === containerHostSourceId;
  }

  const networkHostName = asTrimmedString(network.docker?.hostname);
  const containerHostName = asTrimmedString(container.docker?.hostname);
  return networkHostName !== '' && networkHostName === containerHostName;
};

const findDockerNetworkAttachmentRelationship = (
  network: Resource,
  container: Resource,
): NonNullable<Resource['relationships']>[number] | undefined => {
  const sourceId = asTrimmedString(container.id);
  const targetId = asTrimmedString(network.id);
  return [...(container.relationships ?? []), ...(network.relationships ?? [])].find(
    (relationship) =>
      relationship.active !== false &&
      relationship.type === 'attached_to' &&
      asTrimmedString(relationship.sourceId) === sourceId &&
      asTrimmedString(relationship.targetId) === targetId,
  );
};

export function buildDockerNetworkAttachmentRows(
  network: Resource,
  resources: readonly Resource[],
): DockerNetworkAttachmentRow[] {
  const fallbackNetworkName = asTrimmedString(network.name || network.displayName) || network.id;
  return resources
    .filter((resource) => DOCKER_CONTAINER_TYPES.has(resource.type) && isDockerPlatform(resource))
    .flatMap((container): DockerNetworkAttachmentRow[] => {
      const relationship = findDockerNetworkAttachmentRelationship(network, container);
      const attachment = findContainerNetworkAttachment(network, container);
      if (!relationship && (!attachment || !dockerHostScopeMatches(network, container))) {
        return [];
      }

      const name = dockerDisplayName(container);
      const networkName = dockerContainerNetworkName(attachment, relationship, fallbackNetworkName);
      const address = dockerContainerNetworkAddress(attachment, relationship);
      const image = asTrimmedString(container.docker?.image) || '—';
      const state = asTrimmedString(container.docker?.containerState || container.status) || '—';
      const health = asTrimmedString(container.docker?.health) || '—';
      const ports = dockerContainerPortsSummary(container);
      const staleNotice = getDockerStaleNotice(container);
      const status = applyDockerSourceFreshness(container, mapDockerContainerStatus(container));
      const searchText = [
        name,
        networkName,
        address,
        image,
        state,
        health,
        ports,
        staleNotice?.label,
        staleNotice?.detail,
        container.id,
        ...(container.tags ?? []),
      ]
        .filter((value): value is string => typeof value === 'string' && value.trim().length > 0)
        .join(' ')
        .toLowerCase();

      return [
        {
          id: `${network.id}:${container.id}`,
          resource: container,
          name,
          networkName,
          address,
          image,
          state,
          health,
          ports,
          status,
          searchText,
        },
      ];
    })
    .sort((left, right) => compareDockerContainers(left.resource, right.resource));
}

// Prefer the backend-authored service stack while keeping the Docker label as
// compatibility for older payloads.
export const dockerServiceStack = (resource: Resource): string => {
  const docker = resource.docker;
  return (
    asTrimmedString(docker?.stack) ||
    asTrimmedString(docker?.labels?.['com.docker.stack.namespace'])
  );
};

const dockerPrefixedToken = (prefix: string, value: string | undefined): string | undefined => {
  const trimmed = asTrimmedString(value);
  return trimmed ? `${prefix}:${trimmed}` : undefined;
};

export function dockerComposeMembership(docker?: Resource['docker']) {
  const labels = docker?.labels;
  return {
    project:
      docker?.composeProject?.trim() ||
      docker?.podman?.composeProject?.trim() ||
      labels?.['com.docker.compose.project']?.trim() ||
      labels?.['io.podman.compose.project']?.trim() ||
      '',
    service:
      docker?.composeService?.trim() ||
      docker?.podman?.composeService?.trim() ||
      labels?.['com.docker.compose.service']?.trim() ||
      labels?.['io.podman.compose.service']?.trim() ||
      '',
  };
}

// Builds the lowercase search haystack a Docker page table consults when
// filtering rows. The shared platformPage helper carries only generic Resource
// fields; docker.* lookups live here so the cross-platform helper does not
// have to know which platforms exist.
export function dockerResourceSearchHaystack(
  resource: Resource,
  getNotice: DockerStaleNoticeReader = getDockerStaleNotice,
  savedHostName?: string | null,
): string {
  const notice = getNotice(resource);
  const docker = resource.docker;
  const { project, service } = dockerComposeMembership(docker);
  return [
    resource.id,
    resource.name,
    resource.displayName,
    resource.parentName,
    resource.platformId,
    resource.platformType,
    resource.agent?.hostname,
    resource.identity?.hostname,
    resource.canonicalIdentity?.displayName,
    resource.canonicalIdentity?.hostname,
    resource.canonicalIdentity?.primaryId,
    ...(resource.canonicalIdentity?.aliases ?? []),
    docker?.hostname,
    savedHostName,
    docker?.hostSourceId,
    docker?.displayName,
    docker?.runtime,
    docker?.runtimeVersion,
    docker?.dockerVersion,
    docker?.containerId,
    docker?.image,
    docker?.imageId,
    docker?.containerState,
    docker?.health,
    numberToken(docker?.restartCount),
    numberToken(docker?.exitCode),
    docker?.updateStatus?.error,
    docker?.updateStatus?.currentDigest,
    docker?.updateStatus?.latestDigest,
    docker?.volumeName,
    docker?.networkId,
    docker?.driver,
    docker?.mountpoint,
    docker?.serviceName,
    docker?.taskId,
    docker?.nodeId,
    docker?.nodeName,
    docker?.nodeRole,
    docker?.availability,
    docker?.address,
    docker?.managerReachability,
    docker?.managerAddress,
    docker?.engineVersion,
    docker?.secretName,
    docker?.configName,
    docker?.mode,
    docker?.currentState,
    docker?.desiredState,
    docker?.message,
    docker?.error,
    docker?.swarm?.clusterId,
    docker?.swarm?.clusterName,
    docker?.swarm?.nodeRole,
    docker?.swarm?.localState,
    docker?.podman?.podName,
    docker?.podman?.podId,
    project,
    service,
    docker?.podman?.autoUpdatePolicy,
    docker?.podman?.userNamespace,
    dockerPrefixedToken('pod', docker?.podman?.podName),
    dockerPrefixedToken('pod', docker?.podman?.podId),
    dockerPrefixedToken('compose', project),
    dockerPrefixedToken('compose', service),
    ...(docker?.ports?.flatMap((port) => [
      dockerPortToken(port),
      port.ip,
      port.protocol,
      numberToken(port.privatePort),
      numberToken(port.publicPort),
    ]) ?? []),
    ...(docker?.networks?.flatMap((network) => [network.name, network.ipv4, network.ipv6]) ?? []),
    ...(docker?.mounts?.flatMap((mount) => [
      mount.type,
      mount.source,
      mount.destination,
      mount.mode,
      mount.rw === false ? 'read-only' : mount.rw === true ? 'read-write' : undefined,
    ]) ?? []),
    ...(docker?.repoTags ?? []),
    ...(docker?.repoDigests ?? []),
    // Labels carry the operator-meaningful container organizers (compose
    // project/service, Swarm stack, traefik rules); v5 searched them and the
    // unified payload still ships them.
    ...(docker?.labels
      ? Object.entries(docker.labels).flatMap(([key, value]) => [key, value])
      : []),
    dockerServiceStack(resource),
    notice?.label,
    notice?.detail,
    ...(resource.tags ?? []),
  ]
    .filter((value): value is string => typeof value === 'string' && value.trim().length > 0)
    .join(' ')
    .toLowerCase();
}

export function filterDockerResources(
  resources: Resource[],
  search: string,
  status: DockerResourceStatusFilter,
  getNotice: DockerStaleNoticeReader = getDockerStaleNotice,
  savedHostNameFor?: (resource: Resource) => string | null,
): Resource[] {
  const split = splitSearchExclusions(search);
  const hasSearch = split.needle.length > 0 || split.excludes.length > 0;
  const result: Resource[] = [];
  for (const resource of resources) {
    if (status !== 'all') {
      if (dockerResourceStatusTriad(resource, getNotice) !== status) continue;
    }
    if (!hasSearch) {
      result.push(resource);
      continue;
    }
    const haystack = dockerResourceSearchHaystack(
      resource,
      getNotice,
      savedHostNameFor?.(resource),
    );
    if (matchesSearchTermSplit(haystack, split)) {
      result.push(resource);
    }
  }
  return result;
}

export type DockerIncidentSeverityFilter = 'all' | 'critical' | 'warning' | 'info';

export type DockerIncidentRow = {
  id: string;
  resource: Resource;
  resourceId: string;
  resourceName: string;
  resourceType: ResourceType;
  severity: string;
  severityBucket: Exclude<DockerIncidentSeverityFilter, 'all'>;
  code: string;
  source: string;
  summary: string;
  label: string;
  category: string;
  startedAt?: string;
  action: string;
  priority: number;
};

export function mapDockerIncidentSeverity(
  severity: string | undefined,
): Exclude<DockerIncidentSeverityFilter, 'all'> {
  const normalized = asTrimmedString(severity).toLowerCase();
  if (['critical', 'crit', 'fatal', 'error', 'failed', 'failure'].includes(normalized)) {
    return 'critical';
  }
  if (['warning', 'warn', 'alert', 'degraded'].includes(normalized)) return 'warning';
  return 'info';
}

const incidentSeverityRank = (severity: string): number => {
  switch (mapDockerIncidentSeverity(severity)) {
    case 'critical':
      return 3;
    case 'warning':
      return 2;
    case 'info':
      return 1;
  }
};

const titleCaseIncidentCode = (value: string): string =>
  value
    .split(/[\s_-]+/)
    .filter(Boolean)
    .map((part) => part.charAt(0).toUpperCase() + part.slice(1).toLowerCase())
    .join(' ');

const dockerIncidentLabel = (resource: Resource, incident: ResourceIncident): string => {
  const label = asTrimmedString(resource.incidentLabel);
  if (label) return label;
  const code = asTrimmedString(incident.code);
  return code ? titleCaseIncidentCode(code.replace(/^docker_/, '')) : 'Docker Alert';
};

const dockerIncidentResourceDisplayName = (resource: Resource): string =>
  asTrimmedString(resource.displayName) ||
  asTrimmedString(resource.name) ||
  asTrimmedString(resource.docker?.serviceName) ||
  asTrimmedString(resource.docker?.hostname) ||
  resource.id;

const hasIncidentSignal = (incident: ResourceIncident): boolean =>
  Boolean(asTrimmedString(incident.code) || asTrimmedString(incident.summary));

const hasIncidentRollup = (resource: Resource): boolean =>
  (resource.incidentCount ?? 0) > 0 ||
  Boolean(
    asTrimmedString(resource.incidentCode) ||
    asTrimmedString(resource.incidentSummary) ||
    asTrimmedString(resource.incidentLabel),
  );

const buildDockerIncidentRow = (
  resource: Resource,
  incident: ResourceIncident,
  index: number,
): DockerIncidentRow => {
  const severity =
    asTrimmedString(incident.severity) || asTrimmedString(resource.incidentSeverity) || 'info';
  const code =
    asTrimmedString(incident.code) || asTrimmedString(resource.incidentCode) || 'docker_alert';
  const summary =
    asTrimmedString(incident.summary) ||
    asTrimmedString(resource.incidentSummary) ||
    dockerIncidentLabel(resource, incident);
  const nativeId = asTrimmedString(incident.nativeId);
  const rowKey = nativeId || code || String(index);
  return {
    id: `${resource.id}:incident:${rowKey}:${index}`,
    resource,
    resourceId: resource.id,
    resourceName: dockerIncidentResourceDisplayName(resource),
    resourceType: resource.type,
    severity,
    severityBucket: mapDockerIncidentSeverity(severity),
    code,
    source: asTrimmedString(incident.source) || asTrimmedString(incident.provider) || 'docker',
    summary,
    label: dockerIncidentLabel(resource, incident),
    category: asTrimmedString(resource.incidentCategory) || 'docker-health',
    startedAt: incident.startedAt,
    action: asTrimmedString(resource.incidentAction) || 'Investigate in Pulse alerts',
    priority: resource.incidentPriority ?? incidentSeverityRank(severity) * 1000,
  };
};

const buildDockerRollupIncidentRow = (resource: Resource): DockerIncidentRow => {
  const severity = asTrimmedString(resource.incidentSeverity) || 'info';
  const code = asTrimmedString(resource.incidentCode) || 'docker_alert';
  const count = resource.incidentCount ?? 0;
  const summary =
    asTrimmedString(resource.incidentSummary) ||
    asTrimmedString(resource.incidentLabel) ||
    `${count || 1} active Docker alert${count === 1 ? '' : 's'}`;
  const incident: ResourceIncident = { code, severity, summary, source: 'docker' };
  return {
    ...buildDockerIncidentRow(resource, incident, 0),
    id: `${resource.id}:incident:rollup`,
  };
};

// Walks resource.incidents[] for each row; when a resource carries only
// rollup-level incident fields (incidentCount / incidentSeverity / etc.) but
// no per-incident list, emits a single synthesized row so the operator still
// sees the alert on the Overview. Mirrors buildTrueNASIncidentRows /
// buildVmwareIncidentRows.
export function buildDockerIncidentRows(resources: Resource[]): DockerIncidentRow[] {
  const rows: DockerIncidentRow[] = [];
  for (const resource of resources) {
    const incidents = (resource.incidents ?? []).filter(hasIncidentSignal);
    if (incidents.length > 0) {
      incidents.forEach((incident, index) =>
        rows.push(buildDockerIncidentRow(resource, incident, index)),
      );
      continue;
    }
    if (hasIncidentRollup(resource)) {
      rows.push(buildDockerRollupIncidentRow(resource));
    }
  }
  return rows.sort((a, b) => {
    const severityDelta = incidentSeverityRank(b.severity) - incidentSeverityRank(a.severity);
    if (severityDelta !== 0) return severityDelta;
    const priorityDelta = b.priority - a.priority;
    if (priorityDelta !== 0) return priorityDelta;
    return a.resourceName.localeCompare(b.resourceName);
  });
}

const dockerIncidentSearchHaystack = (row: DockerIncidentRow): string => {
  const staleNotice = getPlatformResourceStaleNotice('docker', row.resource);
  return [
    row.resourceName,
    row.resourceId,
    row.resourceType,
    row.resource.parentName,
    row.resource.platformId,
    row.resource.docker?.hostname,
    row.resource.docker?.serviceName,
    row.resource.docker?.swarm?.clusterName,
    row.severity,
    row.code,
    row.source,
    row.summary,
    row.label,
    row.category,
    row.action,
    staleNotice?.label,
    staleNotice?.detail,
    ...(row.resource.tags ?? []),
  ]
    .filter((value): value is string => typeof value === 'string' && value.trim().length > 0)
    .join(' ')
    .toLowerCase();
};

export function filterDockerIncidents(
  incidents: DockerIncidentRow[],
  search: string,
  severity: DockerIncidentSeverityFilter,
): DockerIncidentRow[] {
  const needle = search.trim().toLowerCase();
  return incidents.filter((incident) => {
    if (severity !== 'all' && incident.severityBucket !== severity) return false;
    if (!needle) return true;
    return dockerIncidentSearchHaystack(incident).includes(needle);
  });
}

export function hasDockerSwarmEvidence(resource: Resource): boolean {
  const swarm = resource.docker?.swarm;
  if (!swarm) return false;

  const localState = asTrimmedString(swarm.localState).toLowerCase();
  if (localState === 'inactive') {
    return (
      swarm.controlAvailable === true ||
      asTrimmedString(swarm.clusterId) !== '' ||
      asTrimmedString(swarm.clusterName) !== '' ||
      asTrimmedString(swarm.error) !== ''
    );
  }

  return (
    asTrimmedString(swarm.nodeId) !== '' ||
    localState !== '' ||
    swarm.controlAvailable === true ||
    asTrimmedString(swarm.clusterId) !== '' ||
    asTrimmedString(swarm.clusterName) !== '' ||
    asTrimmedString(swarm.error) !== ''
  );
}

export type DockerPageModel = {
  resources: Resource[];
  hosts: Resource[];
  containers: Resource[];
  services: Resource[];
  images: Resource[];
  volumes: Resource[];
  networks: Resource[];
  nodes: Resource[];
  tasks: Resource[];
  secrets: Resource[];
  configs: Resource[];
  incidents: DockerIncidentRow[];
};

export const hasDockerStorageUsageBucket = (bucket?: DockerStorageUsageMeta): boolean =>
  Boolean(
    bucket &&
    ((bucket.totalCount ?? 0) > 0 ||
      (bucket.activeCount ?? 0) > 0 ||
      (bucket.totalSizeBytes ?? 0) > 0 ||
      (bucket.reclaimableBytes ?? 0) > 0),
  );

export const hasDockerEngineStorageUsage = (host: Resource): boolean =>
  hasDockerStorageUsageBucket(host.docker?.imagesUsage) ||
  hasDockerStorageUsageBucket(host.docker?.containersUsage) ||
  hasDockerStorageUsageBucket(host.docker?.volumesUsage) ||
  hasDockerStorageUsageBucket(host.docker?.buildCacheUsage);

export const hasDockerStorageInventory = (model: DockerPageModel): boolean =>
  model.hosts.some(hasDockerEngineStorageUsage) || model.volumes.length > 0;

export const hasDockerSwarmInventory = (model: DockerPageModel): boolean =>
  model.hosts.some(hasDockerSwarmEvidence) ||
  model.services.length > 0 ||
  model.tasks.length > 0 ||
  model.nodes.length > 0 ||
  model.secrets.length > 0 ||
  model.configs.length > 0;

const hasDockerTypeEvidence = (
  typeCounts: Partial<Record<ResourceType, number>> | undefined,
  ...types: ResourceType[]
): boolean => types.some((type) => (typeCounts?.[type] ?? 0) > 0);

const hasDockerTabInventory = (
  model: DockerPageModel,
  tab: DockerPageTabId,
  typeCounts?: Partial<Record<ResourceType, number>>,
): boolean => {
  switch (tab) {
    case 'overview':
      return true;
    case 'updates':
      return isFeatureAvailable('softwareUpdates');
    case 'applications':
      return model.containers.length > 0 || hasDockerTypeEvidence(typeCounts, 'app-container');
    case 'images':
      return model.images.length > 0 || hasDockerTypeEvidence(typeCounts, 'docker-image');
    case 'storage':
      return hasDockerStorageInventory(model) || hasDockerTypeEvidence(typeCounts, 'docker-volume');
    case 'networks':
      return model.networks.length > 0 || hasDockerTypeEvidence(typeCounts, 'docker-network');
    case 'swarm':
      return (
        hasDockerSwarmInventory(model) ||
        hasDockerTypeEvidence(
          typeCounts,
          'docker-service',
          'docker-task',
          'docker-swarm-node',
          'docker-secret',
          'docker-config',
        )
      );
  }
};

export const getDockerPageTabSpecs = (
  model: DockerPageModel,
  typeCounts?: Partial<Record<ResourceType, number>>,
): readonly DockerTabSpec[] =>
  DOCKER_TAB_SPECS.filter((tab) => hasDockerTabInventory(model, tab.id, typeCounts));

const RUNTIME_ONLY_SYSTEM_LABELS = new Set(['docker', 'docker / podman', 'podman']);

export const getDockerHostSystemBadge = (host: Resource): ResourceBadge | undefined =>
  getInfrastructureSystemIdentityBadges(host).find(
    (badge) => !RUNTIME_ONLY_SYSTEM_LABELS.has(badge.label.trim().toLowerCase()),
  );

export function buildDockerPageModel(resources: Resource[]): DockerPageModel {
  const dockerResources = resources.filter(
    (resource) =>
      isDockerPlatform(resource) ||
      isDockerRuntimeHost(resource) ||
      DOCKER_CONTAINER_TYPES.has(resource.type) ||
      DOCKER_SERVICE_TYPES.has(resource.type) ||
      DOCKER_IMAGE_TYPES.has(resource.type) ||
      DOCKER_VOLUME_TYPES.has(resource.type) ||
      DOCKER_NETWORK_TYPES.has(resource.type) ||
      DOCKER_SWARM_NODE_TYPES.has(resource.type) ||
      DOCKER_SECRET_TYPES.has(resource.type) ||
      DOCKER_CONFIG_TYPES.has(resource.type) ||
      DOCKER_TASK_TYPES.has(resource.type),
  );

  const hosts = dockerResources.filter(isDockerRuntimeHost);
  const containers = dockerResources
    .filter((resource) => DOCKER_CONTAINER_TYPES.has(resource.type) && isDockerPlatform(resource))
    .sort(compareDockerContainers);
  const services = dockerResources
    .filter((resource) => DOCKER_SERVICE_TYPES.has(resource.type))
    .sort(compareDockerServices);
  const images = dockerResources.filter((resource) => DOCKER_IMAGE_TYPES.has(resource.type));
  const volumes = dockerResources.filter((resource) => DOCKER_VOLUME_TYPES.has(resource.type));
  const networks = dockerResources.filter((resource) => DOCKER_NETWORK_TYPES.has(resource.type));
  const nodes = dockerResources
    .filter((resource) => DOCKER_SWARM_NODE_TYPES.has(resource.type))
    .sort(compareDockerSwarmNodes);
  const tasks = dockerResources
    .filter((resource) => DOCKER_TASK_TYPES.has(resource.type))
    .sort(compareDockerTasks);
  const secrets = dockerResources.filter((resource) => DOCKER_SECRET_TYPES.has(resource.type));
  const configs = dockerResources.filter((resource) => DOCKER_CONFIG_TYPES.has(resource.type));
  const incidents = buildDockerIncidentRows(dockerResources);

  return {
    resources: dockerResources,
    hosts,
    containers,
    services,
    images,
    volumes,
    networks,
    nodes,
    tasks,
    secrets,
    configs,
    incidents,
  };
}

export type DockerStorageFilter = 'all' | 'reclaimable' | 'active';

function getDockerHostReclaimableBytes(host: Resource): number {
  const docker = host.docker;
  if (!docker) return 0;
  return (
    (docker.imagesUsage?.reclaimableBytes ?? 0) +
    (docker.containersUsage?.reclaimableBytes ?? 0) +
    (docker.volumesUsage?.reclaimableBytes ?? 0) +
    (docker.buildCacheUsage?.reclaimableBytes ?? 0)
  );
}

// Docker reports -1 when it has not counted the containers using a volume.
export const isDockerVolumeUseUnknown = (resource: Resource): boolean =>
  resource.type === 'docker-volume' && (resource.docker?.refCount ?? 0) < 0;

function isDockerStorageReclaimable(resource: Resource): boolean {
  if (resource.type === 'docker-volume') {
    return (resource.docker?.refCount ?? 0) <= 0;
  }
  return getDockerHostReclaimableBytes(resource) > 0;
}

export function filterDockerStorageResources(
  resources: Resource[],
  search: string,
  filter: DockerStorageFilter,
  savedHostNameFor?: (resource: Resource) => string | null,
): Resource[] {
  const matchingSearch = filterDockerResources(
    resources,
    search,
    'all',
    getDockerStorageStaleNotice,
    savedHostNameFor,
  );
  if (filter === 'all') return matchingSearch;
  return matchingSearch.filter((resource) => {
    if (isDockerVolumeUseUnknown(resource)) return false;
    const reclaimable = isDockerStorageReclaimable(resource);
    return filter === 'reclaimable' ? reclaimable : !reclaimable;
  });
}
