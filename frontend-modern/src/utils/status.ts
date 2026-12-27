import type {
  Node,
  VM,
  Container,
  Agent,
  DockerRuntime,
  DockerContainer,
  DockerService,
  ReplicationJob,
} from '@/types/api';
import type { ResourceAvailabilityMeta } from '@/types/resource';
import { hasFailedAttachedAvailabilityCheck } from '@/utils/availabilityProbePresentation';

const ONLINE_STATUS = 'online';
const RUNNING_STATUS = 'running';
const STATUS_LABELS: Record<string, string> = {
  online: 'Online',
  offline: 'Offline',
  degraded: 'Degraded',
  paused: 'Paused',
  unknown: 'Unknown',
  running: 'Running',
  stopped: 'Stopped',
};

const normalize = (value?: string | null): string => (value || '').trim().toLowerCase();

export const formatStatusLabel = (value?: string | null, fallback = 'Unknown'): string => {
  if (!value) return fallback;
  const normalized = value.trim();
  if (!normalized) return fallback;
  return normalized.charAt(0).toUpperCase() + normalized.slice(1);
};

export const getCanonicalStatusLabel = (value?: string | null, fallback = 'Unknown'): string => {
  const raw = (value || '').trim();
  const normalized = normalize(raw);
  if (!normalized) return fallback;
  return STATUS_LABELS[normalized] || raw;
};

export type StatusIndicatorVariant = 'success' | 'warning' | 'danger' | 'info' | 'muted';

export interface StatusIndicator {
  variant: StatusIndicatorVariant;
  label: string;
}

const defaultIndicator: StatusIndicator = { variant: 'muted', label: 'Unknown' };

const STATUS_INDICATOR_BADGE_TONE_CLASSES: Record<StatusIndicatorVariant, string> = {
  success: 'bg-green-100 text-green-700 dark:bg-green-900/25 dark:text-green-300',
  warning: 'bg-amber-100 text-amber-700 dark:bg-amber-900/25 dark:text-amber-300',
  danger: 'bg-red-100 text-red-700 dark:bg-red-900/25 dark:text-red-300',
  info: 'bg-blue-100 text-blue-700 dark:bg-blue-900/25 dark:text-blue-300',
  muted: 'bg-surface-alt text-base-content',
};

export const OFFLINE_HEALTH_STATUSES = new Set([
  'offline',
  'error',
  'failed',
  'down',
  'unreachable',
  'disconnected',
  'timeout',
  'stopped',
  'inactive',
]);

export const DEGRADED_HEALTH_STATUSES = new Set([
  'degraded',
  'warning',
  'stale',
  'maintenance',
  'syncing',
  'initializing',
  'starting',
  'pending',
  'partial',
  'unknown',
  'recovering',
  'pausing',
  'restarting',
]);

export const STOPPED_CONTAINER_STATES = new Set(['exited', 'stopped', 'created', 'paused']);
export const ERROR_CONTAINER_STATES = new Set([
  'restarting',
  'dead',
  'removing',
  'failed',
  'error',
  'oomkilled',
  'unhealthy',
]);

export function getSimpleStatusIndicator(value?: string | null): StatusIndicator {
  const normalized = normalize(value);
  if (!normalized) return defaultIndicator;

  if (OFFLINE_HEALTH_STATUSES.has(normalized)) {
    return { variant: 'danger', label: formatStatusLabel(value, 'Offline') };
  }

  if (DEGRADED_HEALTH_STATUSES.has(normalized)) {
    return { variant: 'warning', label: formatStatusLabel(value, 'Warning') };
  }

  if (normalized === ONLINE_STATUS || normalized === RUNNING_STATUS || normalized === 'healthy') {
    return {
      variant: 'success',
      label:
        normalized === 'healthy' ? 'Healthy' : normalized === RUNNING_STATUS ? 'Running' : 'Online',
    };
  }

  return { variant: 'muted', label: formatStatusLabel(value, 'Unknown') };
}

export function getStatusIndicatorBadgeToneClasses(variant: StatusIndicatorVariant): string {
  return STATUS_INDICATOR_BADGE_TONE_CLASSES[variant] || STATUS_INDICATOR_BADGE_TONE_CLASSES.muted;
}

export function isConnectedHealthStatus(value?: string | null): boolean {
  const normalized = normalize(value);
  return normalized === ONLINE_STATUS || normalized === RUNNING_STATUS || normalized === 'healthy';
}

export const COLLECTION_ERROR_NODE_CONNECTIONS = new Set(['error', 'failed', 'unauthorized']);

export function isNodeOnline(node: Partial<Node> | undefined | null): boolean {
  if (!node) return false;
  if (node.status !== ONLINE_STATUS) return false;
  if ((node.uptime ?? 0) <= 0) return false;
  const connection = (node as Node).connectionHealth;
  const normalizedConnection = normalize(connection);
  if (
    normalizedConnection === 'offline' ||
    COLLECTION_ERROR_NODE_CONNECTIONS.has(normalizedConnection)
  ) {
    return false;
  }
  return true;
}

export function isGuestRunning(
  guest: Partial<VM | Container> | undefined | null,
  parentNodeOnline = true,
): boolean {
  if (!guest) return false;
  if (!parentNodeOnline) return false;
  return guest.status === RUNNING_STATUS;
}

export function getNodeStatusIndicator(node: Partial<Node> | undefined | null): StatusIndicator {
  if (!node) return defaultIndicator;

  const connection = normalize((node as Node).connectionHealth);
  const status = normalize(node.status);
  const uptime = node.uptime ?? 0;

  if (
    COLLECTION_ERROR_NODE_CONNECTIONS.has(connection) &&
    uptime > 0 &&
    !OFFLINE_HEALTH_STATUSES.has(status)
  ) {
    return { variant: 'warning', label: formatStatusLabel(connection, 'Collection error') };
  }

  if (
    OFFLINE_HEALTH_STATUSES.has(connection) ||
    OFFLINE_HEALTH_STATUSES.has(status) ||
    uptime <= 0
  ) {
    return { variant: 'danger', label: formatStatusLabel(connection || status, 'Offline') };
  }

  if (DEGRADED_HEALTH_STATUSES.has(connection) || DEGRADED_HEALTH_STATUSES.has(status)) {
    return { variant: 'warning', label: formatStatusLabel(connection || status, 'Degraded') };
  }

  if (isNodeOnline(node)) {
    return { variant: 'success', label: 'Online' };
  }

  return defaultIndicator;
}

const HALTED_GUEST_STATES: Record<string, StatusIndicator | undefined> = {
  'io-error': { variant: 'danger', label: 'Halted by a disk I/O error' },
  'internal-error': { variant: 'danger', label: 'Halted by a QEMU error' },
  'guest-panicked': { variant: 'danger', label: 'Guest crashed' },
  paused: { variant: 'muted', label: 'Paused' },
  suspended: { variant: 'muted', label: 'Suspended' },
};

/**
 * Power state of a guest. Most estates keep guests that are meant to be off,
 * and Proxmox does not say which ones: a stopped guest is grey, and red only
 * while its powered-off alert is open and unacknowledged, which is how Pulse
 * knows that somebody wants it running.
 */
export function getGuestPowerIndicator(
  guest: Partial<VM | Container> | undefined | null,
  parentNodeOnline = true,
  hasPoweredOffAlert = false,
): StatusIndicator {
  if (!guest) return defaultIndicator;
  if (!parentNodeOnline) {
    return { variant: 'danger', label: 'Node offline' };
  }
  if (isGuestRunning(guest, parentNodeOnline)) return { variant: 'success', label: 'Running' };
  // QEMU's own run states, which Proxmox reports in place of "running". The VM
  // is on, but a fault or a request has halted it.
  const halted = HALTED_GUEST_STATES[normalize(guest.status)];
  if (halted) return halted;
  // Proxmox could not read the guest, which does not make it stopped.
  if (normalize(guest.status) === 'unknown') return { variant: 'muted', label: 'Unknown' };
  return hasPoweredOffAlert
    ? { variant: 'danger', label: 'Stopped, alert open' }
    : { variant: 'muted', label: 'Stopped' };
}

/**
 * Row indicator for a workload guest: power state, degraded when an
 * availability probe attached to this guest cannot reach it.
 *
 * The hypervisor only knows whether a guest is powered on. A guest that is up
 * while the service behind it stops answering is not healthy, and plain
 * "Running" hides that. This keeps the indicator agreeing with the Attention
 * bucket, which resolves the same probe facet through the same predicate.
 *
 * A guest that is not running keeps its power state unchanged: a probe says
 * nothing useful about a guest nobody expects to answer.
 */
export function getGuestHealthIndicator(
  guest:
    | (Partial<VM | Container> & {
        availability?: ResourceAvailabilityMeta;
        availabilityChecks?: ResourceAvailabilityMeta[];
        resourceStatus?: string;
        telemetryStale?: { label: string; detail: string };
      })
    | undefined
    | null,
  parentNodeOnline = true,
  hasPoweredOffAlert = false,
): StatusIndicator {
  const power = getGuestPowerIndicator(guest, parentNodeOnline, hasPoweredOffAlert);
  if (!guest) return power;
  const stale = guest.telemetryStale;
  if (power.variant !== 'success') {
    if (stale) {
      return {
        variant: power.variant,
        label: `${power.label} · ${stale.detail || stale.label}`,
      };
    }
    return power;
  }
  if (hasFailedAttachedAvailabilityCheck(guest)) {
    return {
      variant: 'warning',
      label: stale
        ? `Running, not responding to probe · ${stale.label}`
        : 'Running, not responding to probe',
    };
  }
  if (stale) {
    return { variant: 'warning', label: stale.detail || stale.label };
  }
  const normalizedResourceStatus = normalize(guest.resourceStatus);
  if (normalizedResourceStatus && DEGRADED_HEALTH_STATUSES.has(normalizedResourceStatus)) {
    return { variant: 'warning', label: formatStatusLabel(guest.resourceStatus, 'Degraded') };
  }
  return power;
}

export function getAgentStatusIndicator(agent: Partial<Agent> | undefined | null): StatusIndicator {
  if (!agent) return defaultIndicator;
  const status = normalize(agent.status);

  if (OFFLINE_HEALTH_STATUSES.has(status)) {
    return { variant: 'danger', label: formatStatusLabel(status, 'Offline') };
  }

  if (DEGRADED_HEALTH_STATUSES.has(status)) {
    return { variant: 'warning', label: formatStatusLabel(status, 'Degraded') };
  }

  if (status === ONLINE_STATUS || status === RUNNING_STATUS) {
    return { variant: 'success', label: 'Online' };
  }

  return status
    ? { variant: 'muted', label: formatStatusLabel(status, 'Unknown') }
    : defaultIndicator;
}

export function getDockerHostStatusIndicator(
  host: Partial<DockerRuntime> | string | undefined | null,
): StatusIndicator {
  const rawStatus = typeof host === 'string' ? host : host?.status;
  const status = normalize(rawStatus);

  if (OFFLINE_HEALTH_STATUSES.has(status)) {
    return { variant: 'danger', label: formatStatusLabel(status, 'Offline') };
  }

  if (DEGRADED_HEALTH_STATUSES.has(status)) {
    return { variant: 'warning', label: formatStatusLabel(status, 'Degraded') };
  }

  if (isConnectedHealthStatus(status)) {
    return { variant: 'success', label: formatStatusLabel(status, 'Online') };
  }

  return status
    ? { variant: 'muted', label: formatStatusLabel(status, 'Unknown') }
    : defaultIndicator;
}

export function getDockerContainerStatusIndicator(
  container: Partial<DockerContainer> | undefined | null,
): StatusIndicator {
  if (!container) return defaultIndicator;
  const state = normalize(container.state);
  const health = normalize(container.health);

  if (state === RUNNING_STATUS && (!health || health === 'healthy')) {
    return { variant: 'success', label: 'Running' };
  }

  if (ERROR_CONTAINER_STATES.has(state) || health === 'unhealthy') {
    const label = health === 'unhealthy' ? 'Unhealthy' : formatStatusLabel(state, 'Error');
    return { variant: 'danger', label };
  }

  if (STOPPED_CONTAINER_STATES.has(state)) {
    return { variant: 'danger', label: formatStatusLabel(state, 'Stopped') };
  }

  if (!state && health) {
    return { variant: 'warning', label: formatStatusLabel(health, 'Unknown') };
  }

  if (state) {
    return { variant: 'warning', label: formatStatusLabel(state, 'Unknown') };
  }

  return defaultIndicator;
}

export function getDockerServiceStatusIndicator(
  service: Partial<DockerService> | undefined | null,
): StatusIndicator {
  if (!service) return defaultIndicator;
  const desired = service.desiredTasks ?? 0;
  const running = service.runningTasks ?? 0;

  if (desired <= 0) {
    if (running > 0) {
      return { variant: 'warning', label: `Running ${running} task${running === 1 ? '' : 's'}` };
    }
    return { variant: 'muted', label: 'No tasks' };
  }

  if (running >= desired) {
    return { variant: 'success', label: 'Healthy' };
  }

  if (running === 0) {
    return { variant: 'danger', label: `Stopped (${running}/${desired})` };
  }

  return { variant: 'warning', label: `Degraded (${running}/${desired})` };
}

export function getReplicationJobStatusIndicator(
  job: Partial<ReplicationJob> | undefined | null,
): StatusIndicator {
  if (!job) return defaultIndicator;
  const status = normalize(job.status || job.state);
  const lastStatus = normalize(job.lastSyncStatus);

  if (status.includes('error') || lastStatus.includes('error')) {
    return { variant: 'danger', label: formatStatusLabel(status || lastStatus, 'Error') };
  }

  if (status.includes('sync')) {
    return { variant: 'warning', label: formatStatusLabel(status, 'Syncing') };
  }

  return { variant: 'success', label: formatStatusLabel(status, 'Idle') };
}
