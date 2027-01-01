import type { DockerHealthProbe, Resource } from '@/types/resource';
import { asTrimmedString } from '@/utils/stringUtils';
import { dockerVPNStart } from './dockerContainerLifecycleActions';

import {
  DOCKER_CONTAINER_NOT_RESPONDING_LABEL,
  dockerContainerRestartAttentionLabel,
  dockerContainerRestartCountTitle,
  dockerContainerRunState,
  mapDockerContainerStatus,
} from './dockerPageModel';

// The State column says what `docker ps` would flag beside the status: a
// failing or starting health check, a non-zero exit code, a restart. It reuses
// the row's status-dot verdict so the dot and the words never disagree. Only a
// problem or a stopped container carries a tone; a running one reads plainly.
type DockerContainerStateTone = 'danger' | 'warning' | 'muted';

export interface DockerContainerStatePresentation {
  label: string;
  title: string;
  tone: DockerContainerStateTone | null;
}

const normalizedToken = (value: unknown): string =>
  (asTrimmedString(value) ?? '').toLowerCase().replace(/[\s_-]/g, '');

const presentationTone = (variant: string): DockerContainerStateTone | null =>
  variant === 'danger' || variant === 'warning' || variant === 'muted' ? variant : null;

// Why the last health check failed, in a few words. The agent reports a
// reason code and never the probe output; a probe whose output named nothing
// known gives its exit code. The wording matches the alert's.
const describeDockerHealthProbe = (probe: DockerHealthProbe | undefined): string | undefined => {
  if (!probe) return undefined;
  switch (probe.reason) {
    case 'connection_refused':
      return 'connection refused';
    case 'timeout':
      return 'timed out';
    case 'name_not_resolved':
      return 'name not resolved';
    case 'http_status':
      return probe.httpStatus ? `HTTP ${probe.httpStatus}` : 'HTTP error';
    case 'tls':
      return 'TLS error';
    case 'command_missing':
      return 'command not found';
    default:
      return typeof probe.exitCode === 'number' ? `exit code ${probe.exitCode}` : undefined;
  }
};

const failingHealthCheckTitle = (resource: Resource, lead: string): string => {
  const probe = resource.docker?.healthProbe;
  const why = describeDockerHealthProbe(probe);
  if (!why) return lead;
  const streak = probe?.failingStreak ?? 0;
  return streak > 1 ? `${lead}: ${why}, ${streak} in a row` : `${lead}: ${why}`;
};

// The checks that are failing, by name: "web:8081" or "web:8081, web:8443".
const failingAvailabilityCheckNames = (resource: Resource): string =>
  (resource.availabilityChecks ?? (resource.availability ? [resource.availability] : []))
    .filter(
      (check) =>
        check.enabled !== false &&
        check.available === false &&
        check.correlationState === 'attached',
    )
    .map((check) => asTrimmedString(check.name) || asTrimmedString(check.address) || '')
    .filter(Boolean)
    .join(', ');

const containerStateTitle = (resource: Resource, label: string): string => {
  const state = dockerContainerRunState(resource);
  const health = normalizedToken(resource.docker?.health);
  if (label === DOCKER_CONTAINER_NOT_RESPONDING_LABEL) {
    const names = failingAvailabilityCheckNames(resource);
    return names
      ? `Running, but its availability check is failing: ${names}`
      : 'Running, but its availability check is failing';
  }
  if (state === 'running') {
    if (health === 'unhealthy') {
      return failingHealthCheckTitle(resource, 'Running, but its health check is failing');
    }
    if (health === 'starting') return 'Running, and its health check has not passed yet';
    if (health === 'healthy') return 'Running, and its health check is passing';
    return 'Running, with no health check';
  }
  return runStateTitle(resource) ?? label;
};

// Docker's own state words, for a surface that names the health check on a
// row of its own (the resource drawer).
const runStateTitle = (resource: Resource): string | undefined => {
  const state = dockerContainerRunState(resource);
  const exitCode = resource.docker?.exitCode;
  if (state === 'exited' && typeof exitCode === 'number') {
    return resource.docker?.oomKilled === true
      ? `Exited with code ${exitCode} after running out of memory`
      : `Exited with code ${exitCode}`;
  }
  if (state === 'restarting') return 'Docker is restarting it';
  if (state === 'oomkilled') return 'Killed after running out of memory';
  if (state === 'dead') return 'Docker failed to stop or remove it';
  if (state === 'removing') return 'Docker is removing it';
  return undefined;
};

const vpnStartPresentation = (resource: Resource): DockerContainerStatePresentation | undefined => {
  const vpn = dockerVPNStart(resource);
  if (!vpn) return undefined;
  return { label: vpn.label, title: vpn.reason, tone: 'warning' };
};

// flagRestarts: the row shows no Restarts column (narrow layouts), so a
// running container past the restart threshold says so in its State cell, in
// the words its row dot already uses. Where the row has a Restarts column,
// that column carries the flag and State keeps Docker's own words.
export const getDockerContainerStatePresentation = (
  resource: Resource,
  options: { flagRestarts?: boolean } = {},
): DockerContainerStatePresentation => {
  const vpn = vpnStartPresentation(resource);
  if (vpn) return vpn;
  // Read the row in place. The table asks this of every container, and a copy
  // of a live row would read, and so follow, every one of its fields.
  const status = mapDockerContainerStatus(resource, {
    ignoreRestartCount: !options.flagRestarts,
  });
  const restartLabel = options.flagRestarts
    ? dockerContainerRestartAttentionLabel(resource)
    : undefined;
  if (restartLabel && status.label === restartLabel) {
    return {
      label: restartLabel,
      title: `Running. ${dockerContainerRestartCountTitle(resource.docker?.restartCount ?? 0)}`,
      tone: 'warning',
    };
  }
  const tone = presentationTone(status.variant);
  return { label: status.label, title: containerStateTitle(resource, status.label), tone };
};

// The container's state without its health check (Running, Exited (139),
// Paused): the drawer shows the health check on its own row.
export const getDockerContainerRunStatePresentation = (
  resource: Resource,
): DockerContainerStatePresentation => {
  const vpn = vpnStartPresentation(resource);
  if (vpn) return { ...vpn, label: vpn.title };
  // The drawer shows the restart count on its own row too.
  // The drawer lists the availability checks themselves as well.
  const status = mapDockerContainerStatus({
    ...resource,
    availability: undefined,
    availabilityChecks: undefined,
    docker: { ...resource.docker, health: undefined, restartCount: undefined },
  });
  // Docker's exit code for an out-of-memory kill (137) is also that of a
  // forced stop, so the drawer, which has the room, says which it was.
  const outOfMemory =
    resource.docker?.oomKilled === true && dockerContainerRunState(resource) === 'exited';
  return {
    label: outOfMemory ? `${status.label}, out of memory` : status.label,
    title: runStateTitle(resource) ?? status.label,
    tone: presentationTone(status.variant),
  };
};

// The health check of a running container. Docker keeps the last result on a
// stopped container (#1724), so a stopped one has none to show.
export const getDockerContainerHealthCheckPresentation = (
  resource: Resource,
): DockerContainerStatePresentation | undefined => {
  const state = dockerContainerRunState(resource);
  if (state && state !== 'running') return undefined;
  const health = normalizedToken(resource.docker?.health);
  if (health === 'unhealthy') {
    const why = describeDockerHealthProbe(resource.docker?.healthProbe);
    return {
      label: why ? `Failing: ${why}` : 'Failing',
      title: failingHealthCheckTitle(resource, 'Its health check is failing'),
      tone: 'danger',
    };
  }
  if (health === 'starting') {
    return { label: 'Starting', title: 'Its health check has not passed yet', tone: 'warning' };
  }
  if (health === 'healthy') {
    return { label: 'Passing', title: 'Its health check is passing', tone: null };
  }
  return undefined;
};

// Uptime is only the current run: Docker keeps the last value on a stopped
// container, which would read as time spent running.
const UPTIME_STATES = new Set(['running', 'paused']);

export const getDockerContainerUptimeSeconds = (resource: Resource): number | undefined => {
  const state = dockerContainerRunState(resource);
  const seconds = resource.docker?.uptimeSeconds;
  if (!UPTIME_STATES.has(state)) return undefined;
  return typeof seconds === 'number' && Number.isFinite(seconds) && seconds > 0
    ? seconds
    : undefined;
};
