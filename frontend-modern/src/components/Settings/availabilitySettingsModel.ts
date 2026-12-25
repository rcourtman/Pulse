import type {
  AvailabilityProbeProtocol,
  AvailabilityTarget,
  AvailabilityTargetKind,
  AvailabilityTestResponse,
} from '@/api/availabilityTargets';
import type { Resource } from '@/types/resource';
import {
  getAvailabilityTargetKindInfo,
  normalizeAvailabilityTargetKind,
} from '@/utils/availabilityTargetKinds';
import { getAvailabilityProbeEndpointLabel } from '@/utils/availabilityProbePresentation';
import { getStandaloneResourceStatusIndicator } from '@/features/standalone/standalonePageModel';
import {
  PROBE_AGENT_STALE_LABEL,
  getProbeSourceChipLabel,
  isProbeAgentStaleStatus,
  type ProbeAgentOption,
} from '@/utils/availabilityProbeAgents';

const AVAILABILITY_SETTINGS_PATH = '/settings/monitoring/availability';
export const AVAILABILITY_ADD_QUERY_PARAM = 'add';
const AVAILABILITY_ADD_TARGET_VALUE = 'target';
const AVAILABILITY_TARGET_KIND_QUERY_PARAM = 'targetKind';
const AVAILABILITY_TARGET_NAME_QUERY_PARAM = 'name';
const AVAILABILITY_TARGET_ADDRESS_QUERY_PARAM = 'address';
const AVAILABILITY_TARGET_FROM_QUERY_PARAM = 'from';

export function buildAvailabilitySettingsPath(): string {
  return AVAILABILITY_SETTINGS_PATH;
}

export { normalizeAvailabilityTargetKind };

/**
 * What a link can fill in on the add-check form, for a thing another page
 * already knows about, such as a gateway the map draws. It only saves typing:
 * the owner still reads the form and saves it.
 */
export interface AvailabilityTargetAddPrefill {
  name?: string;
  address?: string;
  /**
   * The page that sent the owner here, when closing the form should take them
   * back to it. Only the map does, and only by this name: no address is read
   * from the link.
   */
  from?: 'map';
}

// As long as a hostname can be. A longer value is not an address.
const AVAILABILITY_PREFILL_MAX_LENGTH = 253;

export function buildAvailabilityTargetAddPath(
  targetKind?: AvailabilityTargetKind,
  prefill: AvailabilityTargetAddPrefill = {},
): string {
  const params = new URLSearchParams();
  params.set(AVAILABILITY_ADD_QUERY_PARAM, AVAILABILITY_ADD_TARGET_VALUE);
  if (targetKind) {
    params.set(AVAILABILITY_TARGET_KIND_QUERY_PARAM, targetKind);
  }
  const name = prefill.name?.trim();
  if (name) params.set(AVAILABILITY_TARGET_NAME_QUERY_PARAM, name);
  const address = prefill.address?.trim();
  if (address) params.set(AVAILABILITY_TARGET_ADDRESS_QUERY_PARAM, address);
  if (prefill.from === 'map') params.set(AVAILABILITY_TARGET_FROM_QUERY_PARAM, 'map');
  return `${AVAILABILITY_SETTINGS_PATH}?${params.toString()}`;
}

export function getAvailabilityTargetAddPrefill(
  pathname: string,
  search: string,
): AvailabilityTargetAddPrefill {
  if (!shouldOpenAvailabilityTargetAddDialog(pathname, search)) return {};
  const params = new URLSearchParams(search);
  const read = (key: string): string | undefined =>
    params.get(key)?.trim().slice(0, AVAILABILITY_PREFILL_MAX_LENGTH) || undefined;
  const name = read(AVAILABILITY_TARGET_NAME_QUERY_PARAM);
  const address = read(AVAILABILITY_TARGET_ADDRESS_QUERY_PARAM);
  const fromMap = params.get(AVAILABILITY_TARGET_FROM_QUERY_PARAM)?.trim() === 'map';
  return {
    ...(name ? { name } : {}),
    ...(address ? { address } : {}),
    ...(fromMap ? { from: 'map' as const } : {}),
  };
}

export function shouldOpenAvailabilityTargetAddDialog(pathname: string, search: string): boolean {
  if (pathname !== AVAILABILITY_SETTINGS_PATH && pathname !== `${AVAILABILITY_SETTINGS_PATH}/`) {
    return false;
  }
  const params = new URLSearchParams(search);
  if (params.get(AVAILABILITY_ADD_QUERY_PARAM)?.trim() !== AVAILABILITY_ADD_TARGET_VALUE) {
    return false;
  }
  if (!params.has(AVAILABILITY_TARGET_KIND_QUERY_PARAM)) return true;
  return Boolean(normalizeAvailabilityTargetKind(params.get(AVAILABILITY_TARGET_KIND_QUERY_PARAM)));
}

export function getAvailabilityTargetAddKind(
  pathname: string,
  search: string,
): AvailabilityTargetKind | undefined {
  if (!shouldOpenAvailabilityTargetAddDialog(pathname, search)) return undefined;
  return normalizeAvailabilityTargetKind(
    new URLSearchParams(search).get(AVAILABILITY_TARGET_KIND_QUERY_PARAM),
  );
}

export function getAvailabilityTargetMethodLabel(target: AvailabilityTarget): string {
  switch (target.protocol) {
    case 'icmp':
      return 'ICMP ping';
    case 'tcp':
      return target.port ? `TCP ${target.port}` : 'TCP port';
    case 'udp':
      return target.port ? `UDP ${target.port}` : 'UDP port';
    case 'http':
      return 'HTTP check';
    case 'https':
      return 'HTTPS check';
    case 'dns': {
      const recordType = target.dns?.recordType?.trim().toUpperCase() || 'A';
      return `DNS ${recordType}`;
    }
    case 'push':
      return 'Push heartbeat';
    default:
      return String(target.protocol).toUpperCase();
  }
}

export function getAvailabilityTargetKindLabel(target: AvailabilityTarget): string {
  // A check saved before kinds existed is a service, as the server defaults it.
  if (target.targetKind === undefined) return 'Service';
  return getAvailabilityTargetKindInfo(target.targetKind)?.short ?? 'Endpoint';
}

export function getAvailabilityTargetAddressLabel(target: AvailabilityTarget): string {
  if (target.protocol === 'push') {
    if (target.push?.scheduleType === 'cron' && target.push.cronExpression?.trim()) {
      return `Cron ${target.push.cronExpression.trim()} (UTC)`;
    }
    const secs = target.push?.intervalSeconds ?? 86400;
    if (secs % 86400 === 0) return `Every ${secs / 86400}d`;
    if (secs % 3600 === 0) return `Every ${secs / 3600}h`;
    if (secs % 60 === 0) return `Every ${secs / 60}m`;
    return `Every ${secs}s`;
  }
  if (target.protocol === 'http' || target.protocol === 'https') {
    return getAvailabilityProbeEndpointLabel(target);
  }
  if (target.protocol === 'dns') {
    const query = target.dns?.queryName?.trim();
    const server =
      target.port && target.port !== 53 ? `${target.address}:${target.port}` : target.address;
    return query ? `${query} @ ${server}` : server;
  }
  if ((target.protocol === 'tcp' || target.protocol === 'udp') && target.port) {
    return `${target.address}:${target.port}`;
  }
  return target.address;
}

export function getAvailabilityTargetStatusLabel(
  target: AvailabilityTarget,
  resource?: Resource,
  nowMs: number = Date.now(),
): string {
  if (!target.enabled) return 'Paused';
  const status = target.status;
  if (target.protocol === 'push' && (!status || !status.lastChecked)) {
    return 'Waiting for first ping';
  }
  if (!status) return 'Not checked yet';
  if (resource && getStandaloneResourceStatusIndicator(resource, nowMs).label === 'Stale') {
    return isProbeAgentStaleStatus(status) ? PROBE_AGENT_STALE_LABEL : 'Stale';
  }
  if (status.aggregateState === 'degraded') return 'Observation paths disagree';
  if (status.aggregateState === 'unknown') {
    return `${status.reportingLocations ?? 0}/${status.expectedLocations ?? status.locations?.length ?? 0} locations reporting`;
  }
  // Every check reports an aggregate. With one location, say what went wrong
  // instead of naming locations the operator never chose.
  if (status.aggregateState === 'unavailable' && (status.expectedLocations ?? 0) > 1) {
    return 'Unavailable from all locations';
  }
  if (status.aggregateState === 'healthy' && (status.expectedLocations ?? 0) > 1) {
    return `Available from all ${status.expectedLocations} locations`;
  }
  // A probe-assigned check whose agent stopped reporting derives to
  // indeterminate at read time. It shares the warning treatment with the UDP
  // open-or-filtered case but needs its own copy.
  if (isProbeAgentStaleStatus(status)) return PROBE_AGENT_STALE_LABEL;
  if (status.outcome === 'indeterminate') return 'Open or filtered';
  if (status.available) {
    return typeof status.latencyMillis === 'number'
      ? `Online · ${status.latencyMillis} ms`
      : 'Online';
  }
  return status.lastError?.trim() || 'Offline';
}

// One classification for a check, shared with the Machines availability tab.
// When the check's unified resource is loaded, its Machines status indicator
// decides (so stale evidence and unresolved identity count the same way on
// both pages). Without it, the target's own status is read the way
// availability_poller.go derives the resource status: a failing probe is
// offline only once its consecutive failures reach the failure threshold
// (default 2) and needs attention before that.
type AvailabilityTargetHealth = 'paused' | 'pending' | 'healthy' | 'attention' | 'offline';

const DEFAULT_AVAILABILITY_FAILURE_THRESHOLD = 2;

const availabilityFailureThreshold = (target: AvailabilityTarget): number => {
  const configured = target.status?.failureThreshold ?? target.failureThreshold;
  return typeof configured === 'number' && configured > 0
    ? configured
    : DEFAULT_AVAILABILITY_FAILURE_THRESHOLD;
};

export function getAvailabilityTargetHealth(
  target: AvailabilityTarget,
  resource?: Resource,
  nowMs: number = Date.now(),
): AvailabilityTargetHealth {
  if (!target.enabled) return 'paused';
  if (target.protocol === 'push' && (!target.status || !target.status.lastChecked)) {
    return 'pending';
  }
  if (resource) {
    const variant = getStandaloneResourceStatusIndicator(resource, nowMs).variant;
    if (variant === 'success') return 'healthy';
    if (variant === 'warning') return 'attention';
    if (variant === 'danger') return 'offline';
    return 'pending';
  }
  const status = target.status;
  if (!status) return 'pending';
  if (isProbeAgentStaleStatus(status)) return 'attention';
  const failures = status.consecutiveFailures ?? 0;
  const thresholdReached = failures >= availabilityFailureThreshold(target);
  switch (status.aggregateState) {
    case 'healthy':
      return 'healthy';
    case 'degraded':
    case 'unknown':
      return 'attention';
    case 'unavailable':
      return thresholdReached ? 'offline' : 'attention';
  }
  if (!status.lastChecked) return 'pending';
  if (status.available) return 'healthy';
  return thresholdReached ? 'offline' : 'attention';
}

/** Explain stale evidence or a check that is failing but not yet offline. */
export function getAvailabilityTargetStatusTitle(
  target: AvailabilityTarget,
  resource?: Resource,
  nowMs: number = Date.now(),
): string | undefined {
  if (getAvailabilityTargetHealth(target, resource, nowMs) !== 'attention') return undefined;
  if (resource && getStandaloneResourceStatusIndicator(resource, nowMs).label === 'Stale') {
    return 'The last check is stale. It does not establish current availability.';
  }
  const status = target.status;
  const failures = status?.consecutiveFailures;
  if (status?.available !== false || typeof failures !== 'number' || failures <= 0) {
    return undefined;
  }
  const threshold = availabilityFailureThreshold(target);
  return `${failures} failed ${failures === 1 ? 'check' : 'checks'} in a row. It counts as offline after ${threshold}.`;
}

const AVAILABILITY_HEALTH_CLASS: Record<AvailabilityTargetHealth, string> = {
  paused: 'bg-surface-alt text-muted',
  pending: 'bg-sky-100 text-sky-700 dark:bg-sky-900/25 dark:text-sky-300',
  healthy: 'bg-emerald-100 text-emerald-700 dark:bg-emerald-900/25 dark:text-emerald-300',
  attention: 'bg-amber-100 text-amber-700 dark:bg-amber-900/25 dark:text-amber-300',
  offline: 'bg-rose-100 text-rose-700 dark:bg-rose-900/25 dark:text-rose-300',
};

export function getAvailabilityTargetStatusClass(
  target: AvailabilityTarget,
  resource?: Resource,
  nowMs: number = Date.now(),
): string {
  return AVAILABILITY_HEALTH_CLASS[getAvailabilityTargetHealth(target, resource, nowMs)];
}

/**
 * Source attribution for the latest observation. Returns null when the check
 * ran locally, so the chip only appears for probe-reported results.
 */
export function getAvailabilityTargetProbeSourceLabel(
  target: AvailabilityTarget,
  probeAgentOptions: readonly ProbeAgentOption[],
): string | null {
  const locationCount =
    target.status?.locations?.length ?? target.observationLocationIds?.length ?? 0;
  if (locationCount > 1) return `${locationCount} observation locations`;
  return getProbeSourceChipLabel(probeAgentOptions, target.status?.probeAgentId);
}

// The same words and buckets as the Machines availability summary: every
// unhealthy check needs attention, and offline ones are also named, so the two
// pages never report different counts for the same checks.
export function getAvailabilityTargetsSummary(
  targets: readonly AvailabilityTarget[],
  resourceFor: (target: AvailabilityTarget) => Resource | undefined = () => undefined,
  nowMs: number = Date.now(),
): string {
  if (targets.length === 0) return 'No availability checks configured';
  const enabled = targets.filter((target) => target.enabled).length;
  const health = targets.map((target) =>
    getAvailabilityTargetHealth(target, resourceFor(target), nowMs),
  );
  const offline = health.filter((state) => state === 'offline').length;
  const attention = health.filter((state) => state === 'attention' || state === 'offline').length;
  if (attention === 0) return `${enabled} enabled · ${targets.length} total`;
  const parts = [`${attention} ${attention === 1 ? 'needs' : 'need'} attention`];
  if (offline > 0) parts.push(`${offline} offline`);
  return `${parts.join(' · ')} · ${enabled} enabled`;
}

const availabilityTestSuccessDescription = (
  result: AvailabilityTestResponse,
  protocol?: AvailabilityProbeProtocol,
): string => {
  const application = result.application;
  const base =
    application?.outcome === 'passed'
      ? protocol === 'dns'
        ? `DNS server answered in ${result.latencyMillis} ms and returned a matching record.`
        : `Endpoint answered in ${result.latencyMillis} ms and the application contract passed${application.statusCode ? ` (HTTP ${application.statusCode})` : ''}.`
      : `Probe reached the target in ${result.latencyMillis} ms.`;
  const certificate = result.certificate;
  if (!certificate) return base;
  const trust = certificate.trustStatus.replace('-', ' ');
  const expiry = new Date(certificate.notAfter);
  if (!Number.isFinite(expiry.getTime())) {
    return `${base} Certificate: ${trust}.`;
  }
  return `${base} Certificate: ${trust}, expires ${expiry.toLocaleDateString(undefined, {
    day: 'numeric',
    month: 'short',
    year: 'numeric',
  })}.`;
};

const availabilityTestFailureDescription = (
  result: AvailabilityTestResponse,
  protocol?: AvailabilityProbeProtocol,
): string => {
  if (result.transportOutcome === 'reachable' && result.application?.outcome === 'failed') {
    if (protocol === 'dns' || result.application.failureCode?.startsWith('dns_')) {
      return `DNS server answered in ${result.latencyMillis} ms, but the DNS check failed. ${result.error || 'The response did not satisfy the DNS query.'}`;
    }
    const status = result.application.statusCode ? ` HTTP ${result.application.statusCode}.` : '';
    return `Endpoint answered in ${result.latencyMillis} ms, but the application contract failed.${status} ${result.error || 'The response did not satisfy the configured assertion.'}`;
  }
  // Only a refused HTTPS certificate comes back with a failed transport, and
  // its fingerprint is what the operator needs in order to pin it.
  const refused =
    result.transportOutcome === 'unreachable' && result.certificate?.fingerprintSha256
      ? ` (presented certificate SHA-256: ${result.certificate.fingerprintSha256})`
      : '';
  return `${result.error || 'Probe failed.'}${refused}`;
};

/** One sentence for the result of testing a check, in the form and in the list. */
export const getAvailabilityTestDescription = (
  result: AvailabilityTestResponse,
  protocol?: AvailabilityProbeProtocol,
): string => {
  if (result.outcome === 'indeterminate') {
    return `No UDP rejection was received in ${result.latencyMillis} ms. The port is open or filtered, not proven reachable.`;
  }
  return result.success
    ? availabilityTestSuccessDescription(result, protocol)
    : availabilityTestFailureDescription(result, protocol);
};
