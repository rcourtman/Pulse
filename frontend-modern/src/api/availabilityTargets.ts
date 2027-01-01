import { apiFetchJSON, type APIContextOptions } from '@/utils/apiClient';
import type { ResourceCertificateObservation } from '@/types/resource';

const AVAILABILITY_TARGETS_PATH = '/api/availability-targets';

export type AvailabilityProbeProtocol = 'icmp' | 'tcp' | 'udp' | 'dns' | 'http' | 'https' | 'push';
export type AvailabilityPushScheduleType = 'interval' | 'cron';

interface AvailabilityPushConfig {
  token?: string;
  scheduleType: AvailabilityPushScheduleType;
  intervalSeconds?: number;
  cronExpression?: string;
  graceSeconds?: number;
}
export type AvailabilityUDPMode = 'response_required' | 'open_or_filtered';
export type AvailabilityDNSTransport = 'udp' | 'tcp';
export type AvailabilityDNSRecordType =
  'A' | 'AAAA' | 'CNAME' | 'TXT' | 'MX' | 'NS' | 'SRV' | 'PTR';

interface AvailabilityDNSConfig {
  queryName: string;
  recordType?: AvailabilityDNSRecordType;
  transport?: AvailabilityDNSTransport;
  expectedValue?: string;
}
/** What a check is on. `@/utils/availabilityTargetKinds` says what each one means. */
export type AvailabilityTargetKind =
  'service' | 'machine' | 'router' | 'switch' | 'access_point' | 'device';
export type AvailabilityHTTPMethod = 'HEAD' | 'GET' | 'POST';
export type AvailabilityHTTPAuthType = 'none' | 'basic' | 'bearer';

interface AvailabilityHTTPHeader {
  id: string;
  name: string;
  /** Write-only. Omitted values preserve the stored secret on update. */
  value?: string;
}

interface AvailabilityHTTPConfig {
  method: AvailabilityHTTPMethod;
  headers?: AvailabilityHTTPHeader[];
  authentication: {
    type: AvailabilityHTTPAuthType;
    username?: string;
    /** Write-only. */
    password?: string;
    /** Write-only. */
    bearerToken?: string;
  };
  /** Write-only POST body. */
  body?: string;
  expectedStatusMin: number;
  expectedStatusMax: number;
  textContains?: string;
  jsonPath?: string;
  jsonEquals?: string;
  /**
   * SHA-256 of the HTTPS leaf certificate to pin. Without it, a check that
   * sends authentication, header values or a body first verifies the server's
   * certificate chain and host name.
   */
  tlsFingerprintSha256?: string;
  /** Explicit opt-out: accept whatever certificate the HTTPS server presents. */
  insecureSkipVerify?: boolean;
}

interface AvailabilityHTTPSecretState {
  bodyConfigured: boolean;
  passwordConfigured: boolean;
  bearerTokenConfigured: boolean;
  headers?: Array<{ id: string; valueConfigured: boolean }>;
}

export interface AvailabilityProbeStatus {
  targetId: string;
  name: string;
  targetKind?: AvailabilityTargetKind | string;
  address: string;
  protocol: AvailabilityProbeProtocol | string;
  outcome?: 'reachable' | 'unreachable' | 'indeterminate' | string;
  transportOutcome?: 'reachable' | 'unreachable' | 'indeterminate' | string;
  applicationOutcome?: 'not_configured' | 'passed' | 'failed' | string;
  applicationStatusCode?: number;
  applicationFailureCode?: string;
  enabled: boolean;
  available: boolean;
  lastChecked?: string;
  lastSuccess?: string;
  latencyMillis?: number;
  consecutiveFailures?: number;
  lastError?: string;
  failureThreshold?: number;
  /**
   * Set when the latest observation was reported by a remote probe agent.
   * Absent (omitempty) when the local Pulse server ran the check.
   */
  probeAgentId?: string;
  aggregateState?: 'healthy' | 'degraded' | 'unavailable' | 'unknown' | string;
  disagreement?: boolean;
  expectedLocations?: number;
  reportingLocations?: number;
  locations?: AvailabilityObservationLocationStatus[];
  certificate?: ResourceCertificateObservation;
}

interface AvailabilityObservationLocationStatus {
  locationId: string;
  kind: 'pulse' | 'agent' | string;
  probeAgentId?: string;
  outcome?: 'reachable' | 'unreachable' | 'indeterminate' | string;
  transportOutcome?: string;
  applicationOutcome?: string;
  applicationStatusCode?: number;
  applicationFailureCode?: string;
  available: boolean;
  lastChecked?: string;
  lastSuccess?: string;
  freshnessAt?: string;
  latencyMillis?: number;
  consecutiveFailures?: number;
  lastError?: string;
  stale?: boolean;
}

export interface AvailabilityTarget {
  id: string;
  configRevision?: number;
  name: string;
  targetKind?: AvailabilityTargetKind;
  address: string;
  protocol: AvailabilityProbeProtocol;
  port?: number;
  path?: string;
  udpMode?: AvailabilityUDPMode;
  udpRequest?: string;
  udpExpectedResponse?: string;
  linkedResourceId?: string;
  /** Optional heading on the Availability page. Send an empty string to clear it. */
  group?: string;
  enabled: boolean;
  pollIntervalSeconds?: number;
  timeoutMillis?: number;
  failureThreshold?: number;
  certificateMonitoringDisabled?: boolean;
  certificateExpiryWarningDays?: number;
  /**
   * Host agent that runs this check. Empty string means the local Pulse
   * server. Assigning a non-empty value requires the `external_probe`
   * entitlement. Clearing an assignment requires sending an explicit empty
   * string because the server decodes updates onto the existing record.
   */
  probeAgentId?: string;
  /** Canonical execution set. `pulse:local` names this Pulse server and
   * `agent:<id>` names a connected Pulse Agent observation location. */
  observationLocationIds?: string[];
  http?: AvailabilityHTTPConfig;
  httpSecrets?: AvailabilityHTTPSecretState;
  dns?: AvailabilityDNSConfig;
  push?: AvailabilityPushConfig;
  status?: AvailabilityProbeStatus;
}

export interface AvailabilityTestResponse {
  success: boolean;
  latencyMillis: number;
  outcome?: 'reachable' | 'unreachable' | 'indeterminate' | string;
  transportOutcome?: 'reachable' | 'unreachable' | 'indeterminate' | string;
  application?: {
    outcome: 'not_configured' | 'passed' | 'failed' | string;
    statusCode?: number;
    failureCode?: string;
  };
  error?: string;
  certificate?: ResourceCertificateObservation;
}

/** A published container port that has no availability check yet. */
export interface DockerPortCheckSuggestion {
  hostId: string;
  hostName: string;
  containerId: string;
  containerName: string;
  privatePort: number;
  publicPort: number;
  /** Where Pulse would check it. Absent when `skipReason` is set. */
  address?: string;
  /** Why Pulse cannot check this port from outside its host. */
  skipReason?: 'loopback_only' | 'no_host_address' | string;
}

export interface DockerPortChecksResult {
  created: AvailabilityTarget[];
  /** Ports that did not answer from this Pulse server; no check was added. */
  unanswered: Array<DockerPortCheckSuggestion & { error: string }>;
  skipped: DockerPortCheckSuggestion[];
  remaining: number;
}

export class AvailabilityTargetsAPI {
  static async list(): Promise<AvailabilityTarget[]> {
    return apiFetchJSON(AVAILABILITY_TARGETS_PATH);
  }

  static async create(target: AvailabilityTarget): Promise<AvailabilityTarget> {
    return apiFetchJSON(AVAILABILITY_TARGETS_PATH, {
      method: 'POST',
      body: JSON.stringify(target),
    });
  }

  /**
   * Partial update. The server decodes the body onto the existing record, so
   * omitted keys keep their stored value. Send `probeAgentId: ''` explicitly to
   * clear a probe assignment and move the check back to the local Pulse server.
   */
  static async update(
    id: string,
    target: Partial<AvailabilityTarget>,
  ): Promise<AvailabilityTarget> {
    return apiFetchJSON(`${AVAILABILITY_TARGETS_PATH}/${encodeURIComponent(id)}`, {
      method: 'PUT',
      body: JSON.stringify(target),
    });
  }

  static async remove(id: string): Promise<void> {
    await apiFetchJSON(`${AVAILABILITY_TARGETS_PATH}/${encodeURIComponent(id)}`, {
      method: 'DELETE',
    });
  }

  static async test(target: AvailabilityTarget): Promise<AvailabilityTestResponse> {
    return apiFetchJSON(`${AVAILABILITY_TARGETS_PATH}/test`, {
      method: 'POST',
      body: JSON.stringify(target),
    });
  }

  static async testSaved(id: string): Promise<AvailabilityTestResponse> {
    return apiFetchJSON(`${AVAILABILITY_TARGETS_PATH}/${encodeURIComponent(id)}/test`, {
      method: 'POST',
    });
  }

  static async rotatePushToken(id: string): Promise<AvailabilityTarget> {
    return apiFetchJSON(
      `${AVAILABILITY_TARGETS_PATH}/${encodeURIComponent(id)}/rotate-push-token`,
      {
        method: 'POST',
      },
    );
  }

  /** Published container ports that have no availability check. */
  static async dockerPortSuggestions(
    context: APIContextOptions = {},
  ): Promise<DockerPortCheckSuggestion[]> {
    const response = await apiFetchJSON<{ suggestions?: DockerPortCheckSuggestion[] }>(
      `${AVAILABILITY_TARGETS_PATH}/docker-suggestions`,
      context,
    );
    return response?.suggestions ?? [];
  }

  /**
   * Adds a check for each of the given ports that answers from this server.
   * Bind the shown endpoint and container, so a republish requires a new review.
   */
  static async addDockerPortChecks(
    ports: DockerPortCheckSuggestion[],
    context: APIContextOptions = {},
  ): Promise<DockerPortChecksResult> {
    return apiFetchJSON(`${AVAILABILITY_TARGETS_PATH}/docker-suggestions`, {
      ...context,
      method: 'POST',
      body: JSON.stringify({
        ports: ports.map((port) => ({
          hostId: port.hostId,
          containerId: port.containerId,
          containerName: port.containerName,
          privatePort: port.privatePort,
          publicPort: port.publicPort,
          address: port.address,
        })),
      }),
    });
  }
}
