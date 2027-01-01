/**
 * Unified Resource Types
 *
 * These types define the unified resource model that normalizes all monitored
 * entities (VMs, containers, agents, etc.) into a common structure.
 *
 * The frontend receives these via WebSocket state.resources[].
 */

import type {
  Agent,
  Disk,
  HostDiskIO,
  HostNetworkInterface,
  HostPackageUpdateStatus,
  HostStorageCleanupStatus,
  HostSensorSummary,
  HostRAIDArray,
  Memory,
  MemoryObservation,
  DockerRuntimeCommand,
  PBSBackupJob,
  PBSGarbageJob,
  PBSJobHealthEvidence,
  PBSPruneJob,
  PBSSyncJob,
  PBSVerifyJob,
  ZFSPool,
} from '@/types/api';
import {
  PLATFORM_TYPE_KEYS as GENERATED_PLATFORM_TYPE_KEYS,
  type GeneratedPlatformType,
} from '@/utils/platformSupportManifest.generated';
import type { EvidenceEnvelope } from '@/types/operationalTrust';

// Resource types - what kind of entity is being monitored
export type ResourceType =
  | 'agent' // Unified infrastructure machine / Pulse Unified Agent
  | 'docker-host' // Docker/Podman host
  | 'k8s-cluster' // Kubernetes cluster
  | 'k8s-node' // Kubernetes node
  | 'vm' // Proxmox VM
  | 'system-container' // System container (LXC, Incus, BSD jail)
  | 'app-container' // Application container (Docker, Podman)
  | 'oci-container' // OCI container (Proxmox VE 9.1+)
  | 'pod' // Kubernetes pod
  | 'jail' // BSD jail
  | 'docker-service' // Docker Swarm service
  | 'docker-image' // Docker/Podman image
  | 'docker-volume' // Docker/Podman volume
  | 'docker-network' // Docker/Podman network
  | 'docker-task' // Docker Swarm task
  | 'docker-swarm-node' // Docker Swarm node
  | 'docker-secret' // Docker Swarm secret metadata
  | 'docker-config' // Docker Swarm config metadata
  | 'k8s-deployment' // Kubernetes deployment
  | 'k8s-replicaset' // Kubernetes replica set
  | 'k8s-service' // Kubernetes service
  | 'k8s-namespace' // Kubernetes namespace
  | 'k8s-statefulset' // Kubernetes stateful set
  | 'k8s-daemonset' // Kubernetes daemon set
  | 'k8s-job' // Kubernetes job
  | 'k8s-cronjob' // Kubernetes cron job
  | 'k8s-ingress' // Kubernetes ingress
  | 'k8s-endpoint-slice' // Kubernetes endpoint slice
  | 'k8s-network-policy' // Kubernetes network policy
  | 'k8s-persistent-volume' // Kubernetes persistent volume
  | 'k8s-persistent-volume-claim' // Kubernetes persistent volume claim
  | 'k8s-storage-class' // Kubernetes storage class
  | 'k8s-configmap' // Kubernetes config map
  | 'k8s-secret' // Kubernetes secret metadata
  | 'k8s-serviceaccount' // Kubernetes service account
  | 'k8s-role' // Kubernetes namespaced RBAC role
  | 'k8s-cluster-role' // Kubernetes cluster-scoped RBAC role
  | 'k8s-role-binding' // Kubernetes namespaced RBAC role binding
  | 'k8s-cluster-role-binding' // Kubernetes cluster-scoped RBAC role binding
  | 'k8s-resource-quota' // Kubernetes resource quota
  | 'k8s-limit-range' // Kubernetes limit range
  | 'k8s-pod-disruption-budget' // Kubernetes pod disruption budget
  | 'k8s-horizontal-pod-autoscaler' // Kubernetes horizontal pod autoscaler
  | 'k8s-event' // Kubernetes event
  | 'storage' // Storage resource
  | 'network' // Virtual/network topology resource
  | 'datastore' // PBS datastore
  | 'pool' // ZFS/Ceph pool
  | 'dataset' // ZFS dataset
  | 'pbs' // Proxmox Backup Server
  | 'pmg' // Proxmox Mail Gateway
  | 'physical_disk' // Physical disk
  | 'network-share' // SMB/NFS network share
  | 'ceph' // Ceph cluster
  | 'network-endpoint'; // Agentless availability endpoint

// Platform types - which system the resource comes from
export const PLATFORM_TYPES = GENERATED_PLATFORM_TYPE_KEYS;
export type PlatformType = GeneratedPlatformType | 'availability' | 'generic' | 'unraid';

// Source types - how data is collected
export type SourceType =
  | 'api' // Data from polling an API
  | 'agent' // Data pushed from agent
  | 'hybrid'; // Both sources, agent preferred

// Resource status - operational state. `warning` is what the canonical
// Kubernetes adapter emits for unhealthy-but-alive rows (cordoned nodes,
// not-ready containers, pending pods, partially available controllers).
export type ResourceStatus =
  'online' | 'offline' | 'running' | 'stopped' | 'degraded' | 'warning' | 'paused' | 'unknown';

type ResourceHealthVerdict = 'ok' | 'attention' | 'critical' | 'stale' | 'off' | 'unknown';

interface ResourceHealthReason {
  code: string;
  detail?: string;
}

export interface ResourceHealth {
  verdict: ResourceHealthVerdict;
  reasons: ResourceHealthReason[];
}

// Metric value with optional limits
export interface ResourceMetric {
  current: number; // Selected numeric value (percentage or bytes), not a freshness assertion.
  observation?: MemoryObservation;
  total?: number; // Total capacity (bytes) - null for percentages
  used?: number; // Used amount (bytes)
  free?: number; // Free amount (bytes)
}

// Network I/O metrics (rates in bytes/sec from backend)
export interface ResourceNetwork {
  rxBytes: number; // Inbound rate (bytes/sec)
  txBytes: number; // Outbound rate (bytes/sec)
  rxObservedAt?: number; // Unix ms when the inbound rate was observed
  txObservedAt?: number; // Unix ms when the outbound rate was observed
  observedAt?: number; // Legacy fallback Unix ms when tracked at pair level
}

// Disk I/O metrics (rates in bytes/sec from backend)
export interface ResourceDiskIO {
  readRate?: number; // Observed read rate (bytes/sec), including measured zero.
  writeRate?: number; // Absent directions remain unavailable.
  readObservedAt?: number; // Unix ms when the read rate was observed
  writeObservedAt?: number; // Unix ms when the write rate was observed
  observedAt?: number; // Legacy fallback Unix ms when tracked at pair level
  measuredBy?: string; // 'agent' when a Proxmox VM's rates are its linked agent's
}

// One measurer for both directions, or undefined when they differ or it is
// the row's own platform.
export const getDiskIOMeasuredBy = (
  read: { measuredBy?: string } | undefined,
  write: { measuredBy?: string } | undefined,
): string | undefined => {
  if (!read || !write) return (read ?? write)?.measuredBy;
  return read.measuredBy === write.measuredBy ? read.measuredBy : undefined;
};

// Provider-native incident associated with a unified resource.
export interface ResourceIncident {
  provider?: string;
  nativeId?: string;
  code: string;
  severity: string;
  source?: string;
  summary: string;
  startedAt?: string;
  confirmationsRequired?: number;
  recoveryConfirmationsRequired?: number;
}

// Identity information for deduplication
interface ResourceIdentity {
  hostname?: string;
  hostnames?: string[];
  machineId?: string;
  dmiUuid?: string;
  ips?: string[];
  clusterName?: string;
}

export interface ResourceDiscoveryTarget {
  resourceType: 'agent' | 'vm' | 'system-container' | 'app-container' | 'pod' | 'disk' | 'ceph';
  agentId: string;
  resourceId: string;
  hostname?: string;
}

export interface ResourceCanonicalIdentity {
  displayName?: string;
  hostname?: string;
  platformId?: string;
  primaryId?: string;
  aliases?: string[];
  supersededIds?: string[];
}

export type ResourceSensitivity = 'public' | 'internal' | 'sensitive' | 'restricted';

export type ResourceRoutingScope = 'cloud-summary' | 'local-first' | 'local-only';

export type ResourceRedactionHint = 'hostname' | 'ip-address' | 'platform-id' | 'alias' | 'path';

interface ResourceRoutingPolicy {
  scope: ResourceRoutingScope;
  redact?: ResourceRedactionHint[];
}

export interface ResourcePolicy {
  sensitivity: ResourceSensitivity;
  routing: ResourceRoutingPolicy;
}

export interface ResourcePolicyPostureSummary {
  totalResources: number;
  sensitivityCounts: Partial<Record<ResourceSensitivity, number>>;
  routingCounts: Partial<Record<ResourceRoutingScope, number>>;
  redactionCounts: Partial<Record<ResourceRedactionHint, number>>;
}

export const requiresGovernedResourceDisplay = (policy?: ResourcePolicy | null): boolean => {
  if (!policy) return false;
  return policy.routing.scope === 'local-only' || (policy.routing.redact?.length ?? 0) > 0;
};

// The posture the server omits from broadcast payloads: default-posture
// resources carry no inline policy on the wire (see the backend's
// isDefaultBroadcastResourcePolicy), and the websocket store synthesizes it at
// ingestion so every policy consumer keeps seeing an inline policy. Fresh
// objects per resource — a shared instance would be corrupted in place by
// store reconciliation when one resource's posture later changes.
export const createDefaultResourcePolicy = (): ResourcePolicy => ({
  sensitivity: 'internal',
  routing: { scope: 'cloud-summary', redact: [] },
});
type ResourceChangeConfidence = 'high' | 'medium' | 'low';
export type ResourceChangeKind =
  | 'state_transition'
  | 'activity'
  | 'restart'
  | 'config_update'
  | 'metric_anomaly'
  | 'relationship_change'
  | 'capability_change'
  | 'alert_fired'
  | 'alert_acknowledged'
  | 'alert_unacknowledged'
  | 'alert_snoozed'
  | 'alert_unsnoozed'
  | 'alert_resolved'
  | 'command_executed'
  | 'runbook_executed';
export type ResourceChangeSourceType =
  'platform_event' | 'pulse_diff' | 'heuristic' | 'user_action' | 'agent_action';
export type ResourceChangeSourceAdapter =
  | 'docker_adapter'
  | 'proxmox_adapter'
  | 'truenas_adapter'
  | 'vmware_adapter'
  | 'agent:ops-helper'
  | string;

export type ResourceFacetSourceAdapter =
  'docker_adapter' | 'proxmox_adapter' | 'truenas_adapter' | 'vmware_adapter' | 'agent:ops-helper';

export interface ResourceFacetCounts {
  recentChanges: number;
  availabilityChecks?: number;
  recentChangeKinds?: Partial<Record<ResourceChangeKind, number>>;
  recentChangeSourceTypes?: Partial<Record<ResourceChangeSourceType, number>>;
  recentChangeSourceAdapters?: Partial<Record<ResourceFacetSourceAdapter, number>>;
}

type ResourceRelationshipType =
  | 'runs_on'
  | 'depends_on'
  | 'mounted_to'
  | 'exposed_by'
  | 'owned_by'
  | 'attached_to'
  | 'checks'
  | 'hosted_by'
  | 'stores_on'
  | 'protected_by'
  | 'member_of'
  | 'communicates_with'
  | string;

export interface ResourceRelationship {
  sourceId: string;
  targetId: string;
  type: ResourceRelationshipType;
  confidence: number;
  active: boolean;
  discoverer: string;
  observedAt: string;
  lastSeenAt: string;
  metadata?: Record<string, unknown>;
}

interface ResourceCapabilityParam {
  name: string;
  type: string;
  required: boolean;
  enum?: string[];
  pattern?: string;
  defaultValue?: unknown;
  isSensitive: boolean;
  description?: string;
}

export interface ResourceCapability {
  name: string;
  type: string;
  description?: string;
  minimumApprovalLevel?: string;
  autoAuthorization?: 'never' | 'low_risk' | 'elevated';
  platform?: string;
  params?: ResourceCapabilityParam[];
}

export interface ResourceActionReadiness {
  name: string;
  available: boolean;
  reasonCode?: string;
  reason?: string;
}

interface ResourceSourceStatus {
  status?: string;
  lastSeen?: string;
  error?: string;
}

export interface ResourceChange {
  id: string;
  observedAt: string;
  occurredAt?: string;
  resourceId: string;
  kind: ResourceChangeKind;
  from?: string;
  to?: string;
  sourceType: ResourceChangeSourceType;
  sourceAdapter?: ResourceChangeSourceAdapter;
  confidence: ResourceChangeConfidence;
  actor?: string;
  relatedResources?: string[];
  reason?: string;
  metadata?: Record<string, unknown>;
}

export type MetricsHistoryTargetResourceType =
  | 'node'
  | 'agent'
  | 'vm'
  | 'system-container'
  | 'oci-container'
  | 'app-container'
  | 'storage'
  | 'docker-host'
  | 'k8s-cluster'
  | 'k8s-node'
  | 'k8s-deployment'
  | 'pod'
  | 'disk';

export interface ResourceMetricsTarget {
  resourceType: MetricsHistoryTargetResourceType;
  resourceId: string;
}

interface ResourceStorageConsumer {
  resourceId?: string;
  resourceType: ResourceType | string;
  name: string;
  diskCount?: number;
}

export interface ResourceStorageRiskReason {
  code: string;
  severity: string;
  summary: string;
}

export interface ResourceStorageRisk {
  level: string;
  reasons?: ResourceStorageRiskReason[];
}

export interface ResourcePoolHealth {
  scope: string;
  provider: string;
  nativeId?: string;
  canonicalState: string;
  nativeState?: string;
  severity: string;
  summary?: string;
  recommendation?: string;
  source?: string;
  evidenceCodes?: string[];
  observedAt?: string;
}

export interface ResourceStorageMeta {
  type?: string;
  content?: string;
  contentTypes?: string[];
  aliasIds?: string[];
  shared?: boolean;
  enabled?: boolean;
  isCeph?: boolean;
  isZfs?: boolean;
  platform?: string;
  /**
   * Closed discriminator vocabulary shared by every storage provider
   * ('pool' | 'dataset' | 'array' | 'datastore'). Resource identity keys off
   * it, so it never carries presentation detail — see `vdevLayout`.
   */
  topology?: string;
  /** ZFS data vdev layout for display ('mirror', 'raidz2', 'mirror+special'). */
  vdevLayout?: string;
  protection?: string;
  risk?: ResourceStorageRisk;
  riskSummary?: string;
  consumerCount?: number;
  consumerTypes?: string[];
  consumerIds?: string[];
  topConsumers?: ResourceStorageConsumer[];
  consumerImpactSummary?: string;
  postureSummary?: string;
  protectionReduced?: boolean;
  protectionSummary?: string;
  rebuildInProgress?: boolean;
  rebuildSummary?: string;
  poolHealth?: ResourcePoolHealth;
  nodes?: string[];
  pool?: string;
  path?: string;
  datastoreState?: string;
  backendType?: string;
  zfsPool?: ZFSPool;
  zfsPoolState?: string;
  zfsReadErrors?: number;
  zfsWriteErrors?: number;
  zfsChecksumErrors?: number;
  arrayState?: string;
  syncAction?: string;
  syncProgress?: number;
  numProtected?: number;
  numDisabled?: number;
  numInvalid?: number;
  numMissing?: number;
}

// A PBS datastore as reported on the live pbs resource payload. Distinct from
// api.ts `PBSDatastore` (backups-endpoint shape, uses `usage`/`free`): this is
// the resource-model shape the WebSocket sends, keyed `usagePercent`/`available`.
export interface ResourcePBSDatastore {
  name: string;
  total: number;
  used: number;
  available?: number;
  usagePercent?: number;
  status?: string;
  error?: string;
  deduplicationFactor?: number;
  /** "s3": the capacity is the bucket's local cache disk, not the bucket. */
  backendType?: string;
}

export interface ResourcePBSMeta {
  instanceId?: string;
  hostname?: string;
  nodeName?: string;
  linkedAgentId?: string;
  version?: string;
  uptimeSeconds?: number;
  datastoreCount?: number;
  datastores?: ResourcePBSDatastore[];
  backupJobCount?: number;
  syncJobCount?: number;
  verifyJobCount?: number;
  pruneJobCount?: number;
  garbageJobCount?: number;
  jobHealthEvidenceCount?: number;
  backupJobs?: PBSBackupJob[];
  syncJobs?: PBSSyncJob[];
  verifyJobs?: PBSVerifyJob[];
  pruneJobs?: PBSPruneJob[];
  garbageJobs?: PBSGarbageJob[];
  jobHealthEvidence?: PBSJobHealthEvidence[];
  connectionHealth?: string;
  affectedDatastoreCount?: number;
  affectedDatastores?: string[];
  affectedDatastoreSummary?: string;
  protectedWorkloadCount?: number;
  protectedWorkloadTypes?: string[];
  protectedWorkloadNames?: string[];
  protectedWorkloadSummary?: string;
  postureSummary?: string;
  storageRisk?: ResourceStorageRisk;
}

interface ResourcePhysicalDiskRisk {
  level: string;
  reasons?: ResourceStorageRiskReason[];
}

type PhysicalDiskFieldState = 'available' | 'unavailable' | 'unsupported' | 'missing';

export interface PhysicalDiskFieldStatus {
  state: PhysicalDiskFieldState;
  source?: string;
  reason?: string;
}

export interface PhysicalDiskCollectionStatus {
  serial?: PhysicalDiskFieldStatus;
  temperature?: PhysicalDiskFieldStatus;
  io?: PhysicalDiskFieldStatus;
  controller?: PhysicalDiskFieldStatus;
  pool?: PhysicalDiskFieldStatus;
}

interface ResourcePhysicalDiskIO {
  device?: string;
  readBytes?: number;
  writeBytes?: number;
  readOps?: number;
  writeOps?: number;
  readTimeMs?: number;
  writeTimeMs?: number;
  ioTimeMs?: number;
}

export interface ResourceCephPoolMeta {
  name: string;
  storedBytes: number;
  availableBytes: number;
  objects: number;
  percentUsed: number;
}

export interface ResourceCephServiceMeta {
  type: string;
  running: number;
  total: number;
}

export interface ResourceCephHealthCheckMeta {
  code: string;
  severity?: string;
  summary?: string;
}

export interface ResourceCephMeta {
  fsid?: string;
  healthStatus: string;
  healthMessage?: string;
  healthChecks?: ResourceCephHealthCheckMeta[];
  poolHealth?: ResourcePoolHealth;
  numMons: number;
  numMgrs: number;
  numOsds: number;
  numOsdsUp: number;
  numOsdsIn: number;
  numPGs: number;
  pools?: ResourceCephPoolMeta[];
  services?: ResourceCephServiceMeta[];
}

export interface ResourcePhysicalDiskMeta {
  devPath?: string;
  model?: string;
  vendor?: string;
  serial?: string;
  wwn?: string;
  diskType?: string;
  controller?: string;
  target?: string;
  sizeBytes?: number;
  health?: string;
  wearout?: number;
  temperature?: number;
  rpm?: number;
  used?: string;
  storageRole?: string;
  storageGroup?: string;
  storageState?: string;
  spunDown?: boolean;
  readCount?: number;
  writeCount?: number;
  errorCount?: number;
  io?: ResourcePhysicalDiskIO;
  collection?: PhysicalDiskCollectionStatus;
  smart?: {
    powerOnHours?: number;
    powerCycles?: number;
    reallocatedSectors?: number;
    pendingSectors?: number;
    offlineUncorrectable?: number;
    udmaCrcErrors?: number;
    percentageUsed?: number;
    availableSpare?: number;
    mediaErrors?: number;
    unsafeShutdowns?: number;
  };
  risk?: ResourcePhysicalDiskRisk;
}

interface ResourceAgentDisk {
  device?: string;
  mountpoint?: string;
  filesystem?: string;
  type?: string;
  total?: number;
  used?: number;
  free?: number;
}

export interface ResourceAgentUnraidDisk {
  name?: string;
  device?: string;
  role?: string;
  status?: string;
  rawStatus?: string;
  model?: string;
  serial?: string;
  filesystem?: string;
  transport?: string;
  sizeBytes?: number;
  usedBytes?: number;
  freeBytes?: number;
  temperature?: number;
  spunDown?: boolean;
  readCount?: number;
  writeCount?: number;
  errorCount?: number;
  slot?: number;
}

export interface ResourceAgentUnraidMeta {
  arrayStarted?: boolean;
  arrayState?: string;
  syncAction?: string;
  syncProgress?: number;
  syncErrors?: number;
  numProtected?: number;
  numDisabled?: number;
  numInvalid?: number;
  numMissing?: number;
  disks?: ResourceAgentUnraidDisk[];
  risk?: ResourceStorageRisk;
  riskSummary?: string;
  postureSummary?: string;
  protectionReduced?: boolean;
  protectionSummary?: string;
  rebuildInProgress?: boolean;
  rebuildSummary?: string;
}

export interface ResourceAgentMeta {
  agentId?: string;
  agentVersion?: string;
  /**
   * Set when the agent has stopped reporting even though the row may stay
   * online via another source (e.g. a Proxmox node still polled over the PVE
   * API). Lets the UI show the agent/version as not-reporting rather than a
   * healthy-looking stale value.
   */
  stale?: boolean;
  /** The agent's own last successful report time (RFC3339). */
  lastReportAt?: string;
  hostname?: string;
  platform?: string;
  hostProfile?: string;
  osName?: string;
  osVersion?: string;
  kernelVersion?: string;
  architecture?: string;
  uptimeSeconds?: number;
  cpuCount?: number;
  loadAverage?: number[];
  memory?: Partial<Memory>;
  networkInterfaces?: HostNetworkInterface[];
  /**
   * The IPv4 default routes the host agent read from the host's own route
   * table, lowest metric first. Missing when the agent did not report them,
   * which is unknown and never "no gateway".
   */
  defaultGateways?: Array<{ address: string; interface?: string }>;
  /** The resolver addresses the host is configured with. Missing when not reported. */
  dnsServers?: string[];
  diskIO?: HostDiskIO[];
  diskIo?: HostDiskIO[];
  disks?: ResourceAgentDisk[];
  sensors?: HostSensorSummary;
  raid?: HostRAIDArray[];
  unraid?: ResourceAgentUnraidMeta;
  storageRisk?: ResourceStorageRisk;
  storageRiskSummary?: string;
  storagePostureSummary?: string;
  protectionReduced?: boolean;
  protectionSummary?: string;
  rebuildInProgress?: boolean;
  rebuildSummary?: string;
  commandsEnabled?: boolean;
  /** The guest this agent runs in, by that guest's Proxmox sourceId. */
  linkedVmId?: string;
  linkedContainerId?: string;
  /** What the agent says about updating itself. Missing on agents that do not report it. */
  agentUpdate?: Agent['agentUpdate'];
  aptCheckState?: 'automatic' | 'enabled' | 'disabled' | 'disabled-after-upgrade' | 'unsupported';
  packageUpdates?: HostPackageUpdateStatus;
  storageCleanup?: HostStorageCleanupStatus;
  tokenId?: string;
  tokenName?: string;
  tokenHint?: string;
  tokenLastUsedAt?: number;
  // Set while the server sees reports from more than one machine folded into
  // this host identity (usually template-cloned machines sharing the same
  // /etc/machine-id).
  identityConflict?: {
    hostnames?: string[];
    reportIps?: string[];
    firstSeen?: string;
    lastSeen?: string;
  };
}

export interface ResourceProxmoxMeta {
  /** Raw provider identity used for stable metadata lookup. */
  sourceId?: string;
  /** Proxmox-authored VM/LXC power state, kept separate from collection freshness. */
  runtimeStatus?: string;
  /** Pulse-owned immutable identity for the node within one PVE connection. */
  nodeIdentity?: string;
  vmid?: number;
  node?: string;
  accelerators?: string[];
  nodeName?: string;
  nodeAliases?: string[];
  /** Preferred node label; nodeName remains the provider-native diagnostic key. */
  nodeDisplayName?: string;
  pool?: string;
  instance?: string;
  clusterName?: string;
  isClusterMember?: boolean;
  /** PVE API connection URL (json `host` on the backend ProxmoxData). */
  host?: string;
  /** Operator-set web interface URL override. */
  guestUrl?: string;
  /** Reachability of the Proxmox API source for this canonical node. */
  connectionHealth?: string;
  containerType?: string;
  cpus?: number;
  cpuInfo?: {
    cores?: number;
    sockets?: number;
    model?: string;
  };
  template?: boolean;
  temperature?: number;
  uptime?: number;
  lastBackup?: string;
  backupInProgress?: boolean;
  disks?: Disk[];
  diskStatusReason?: string;
  /** When the guest supplied a retained (`prev-`) disk reading. */
  diskObservedAt?: string;
  guestAgentStatus?: string;
  guestAgentExpected?: boolean;
  networkInterfaces?: HostNetworkInterface[];
  swapUsed?: number;
  swapTotal?: number;
  balloon?: number;
  /** Reclaimable buff/cache split out of the memory metric's free bytes. */
  memoryCache?: number;
  /** Raw capacity and explicit availability state when no canonical metric is projected. */
  memory?: Partial<Memory>;
  pendingUpdates?: number;
  isOci?: boolean;
  osTemplate?: string;
  osName?: string;
  osVersion?: string;
  agentVersion?: string;
  hasDocker?: boolean;
  dockerCheckedAt?: string;
  loadAverage?: number[];
  temperatureMonitoringEnabled?: boolean;
  pendingUpdatesCheckedAt?: string;
  /** What the agent on this LXC container's node found inside it. */
  packageUpdates?: HostPackageUpdateStatus;
  pendingUpdatesStatus?: 'checked' | 'stale' | 'unavailable' | 'not_checked';
  pendingUpdatesReason?:
    'permission_denied' | 'source_unavailable' | 'check_failed' | 'refresh_failed' | 'node_offline';
  lock?: string;
  haMaintenance?: boolean;
  haState?: string;
  pveVersion?: string;
  kernelVersion?: string;
  // Narrow projection of the node's temperature payload. `legacySensorsFormat`
  // marks SSH sensor setups from before v6.0.0-rc.6 (authorized_keys locked to
  // `sensors -j`), which can never deliver SATA/SAS disk temperatures.
  temperatureDetails?: {
    available?: boolean;
    legacySensorsFormat?: boolean;
  };
  // Registry-derived on Proxmox nodes: the legacy setup above is in use and a
  // SATA/SAS disk under the node has no current temperature. It arrives on the
  // node so the outdated sensor setup notice never needs the disk inventory.
  sensorSetupOutdated?: boolean;
}

export interface ResourceVirtualMachineMeta {
  runtimeState?: string;
  hypervisor?: string;
  vcpus?: number;
}

// Native filesystem counters at a resource mountpoint. These are not resource
// quotas. Failed observations omit usage, while measured zero stays numeric.
interface FilesystemObservation {
  mountpoint: string;
  source: string;
  observedAt: string;
  type?: string;
  usage?: {
    capacityBytes: number;
    freeBytes: number;
    availableBytes: number;
    inodes?: { capacity: number; free: number };
  };
  error?: string;
}

// Docker runtime, container, and Swarm service projection emitted by the
// canonical adapter. Host resources use the runtime fields on the Docker
// platform hosts table; `app-container` resources use the container fields
// on the Docker containers table; `docker-service` resources use the service
// fields on the Swarm services table.
// Why an unhealthy container's last health check failed. The agent derives
// `reason` from the probe output on the host and sends only the code.
type DockerHealthProbeReason =
  | 'connection_refused'
  | 'timeout'
  | 'name_not_resolved'
  | 'http_status'
  | 'tls'
  | 'command_missing'
  | 'other';

export interface DockerHealthProbe {
  reason: DockerHealthProbeReason | string;
  exitCode: number;
  failingStreak?: number;
  httpStatus?: number;
}

// The last few log lines of a container that has failed. A host sends them
// only when its operator turned that on (--enable-failure-logs); they are
// masked and cut short on the host. Render them as text, never as markup.
interface DockerFailureLog {
  reason: 'exited' | 'oom_killed' | 'restarting' | 'unhealthy' | string;
  lines: string[];
  truncated?: boolean;
  redactions?: number;
  capturedAt: string;
}

export interface ResourceDockerMeta {
  composeProject?: string;
  composeService?: string;
  composeSourceRegistered?: boolean;
  vpnStart?: 'waiting' | 'ready' | 'unavailable';
  networkUpdateBlock?: 'ca-selected' | 'ca-running' | 'ca-unknown';
  networkUpdate?: {
    revision: string;
    members: Array<{
      id: string;
      name: string;
      image: string;
      imageId: string;
      target?: string;
      running: boolean;
    }>;
  };
  composeUpdate?: {
    project: string;
    service: string;
    mode: 'local' | 'git';
    sourceHash: string;
    baseCommit?: string;
    baseBranch?: string;
    beforeImage: string;
    afterImage: string;
  };
  serviceId?: string;
  serviceName?: string;
  hostSourceId?: string;
  agentId?: string;
  containerId?: string;
  hostname?: string;
  displayName?: string;
  customDisplayName?: string;
  machineId?: string;
  temperature?: number;
  runtime?: string;
  runtimeVersion?: string;
  dockerVersion?: string;
  collectionMode?: string;
  cpus?: number;
  memory?: Partial<Memory>;
  networkInterfaces?: HostNetworkInterface[];
  os?: string;
  kernelVersion?: string;
  architecture?: string;
  agentVersion?: string;
  uptimeSeconds?: number;
  containerCount?: number;
  imageCount?: number;
  volumeCount?: number;
  networkCount?: number;
  nodeCount?: number;
  secretCount?: number;
  configCount?: number;
  updatesAvailableCount?: number;
  updatesLastCheckedAt?: string;
  imagesUsage?: DockerStorageUsageMeta;
  containersUsage?: DockerStorageUsageMeta;
  volumesUsage?: DockerStorageUsageMeta;
  buildCacheUsage?: DockerStorageUsageMeta;
  command?: DockerRuntimeCommand | Record<string, unknown>;
  security?: {
    authorizationPlugins?: string[];
    mutatingCommandsBlocked?: boolean;
    mutatingCommandsBlockedReason?: string;
  };
  // Set while the server sees reports from more than one machine folded into
  // this host identity (usually cloned VMs sharing the same /etc/machine-id).
  identityConflict?: {
    hostnames?: string[];
    machineIds?: string[];
    firstSeen?: string;
    lastSeen?: string;
  };
  image?: string;
  imageId?: string;
  repoTags?: string[];
  repoDigests?: string[];
  sizeBytes?: number;
  sharedSizeBytes?: number;
  imageContainers?: number;
  containerState?: string;
  health?: string;
  healthProbe?: DockerHealthProbe;
  liveLogsEnabled?: boolean;
  failureLog?: DockerFailureLog;
  restartCount?: number;
  exitCode?: number;
  cpuRawPercent?: number;
  cpuCapacityPercent?: number;
  cpuCapacityCores?: number;
  finishedAt?: string;
  blockIo?: {
    readBytes?: number;
    writeBytes?: number;
  };
  podman?: {
    podName?: string;
    podId?: string;
    infra?: boolean;
    composeProject?: string;
    composeService?: string;
    autoUpdatePolicy?: string;
    userNamespace?: string;
  };
  ports?: Array<{
    privatePort?: number;
    publicPort?: number;
    protocol?: string;
    ip?: string;
  }>;
  mounts?: Array<{
    type?: string;
    source?: string;
    destination?: string;
    mode?: string;
    rw?: boolean;
  }>;
  accelerators?: string[];
  filesystems?: FilesystemObservation[];
  networks?: Array<{
    name?: string;
    ipv4?: string;
    ipv6?: string;
  }>;
  /**
   * The runtime's network mode for a container: `bridge`, `host`, `none`, a
   * network name, or `container:<id>` when it uses another container's
   * network and so has no `networks` or `ports` of its own. Missing when the
   * agent did not report it.
   */
  networkMode?: string;
  updateStatus?: {
    updateAvailable?: boolean;
    currentDigest?: string;
    latestDigest?: string;
    lastChecked?: string;
    error?: string;
  };
  serviceUpdate?: {
    state?: string;
    message?: string;
    completedAt?: string;
  };
  stack?: string;
  mode?: string;
  desiredTasks?: number;
  runningTasks?: number;
  completedTasks?: number;
  endpointPorts?: Array<{
    protocol?: string;
    targetPort?: number;
    publishedPort?: number;
    publishMode?: string;
  }>;
  labels?: Record<string, string>;
  volumeName?: string;
  driver?: string;
  mountpoint?: string;
  scope?: string;
  createdAt?: string;
  refCount?: number;
  options?: Record<string, string>;
  networkId?: string;
  enableIpv4?: boolean;
  enableIpv6?: boolean;
  internal?: boolean;
  attachable?: boolean;
  ingress?: boolean;
  configOnly?: boolean;
  subnets?: Array<{
    subnet?: string;
    gateway?: string;
  }>;
  taskId?: string;
  nodeId?: string;
  nodeName?: string;
  nodeRole?: string;
  availability?: string;
  address?: string;
  managerReachability?: string;
  managerAddress?: string;
  leader?: boolean;
  engineVersion?: string;
  nanoCpus?: number;
  memoryBytes?: number;
  engineLabels?: Record<string, string>;
  secretId?: string;
  secretName?: string;
  configId?: string;
  configName?: string;
  templatingDriver?: string;
  objectCreatedAt?: string;
  objectUpdatedAt?: string;
  slot?: number;
  desiredState?: string;
  currentState?: string;
  error?: string;
  message?: string;
  startedAt?: string;
  completedAt?: string;
  swarm?: {
    clusterId?: string;
    clusterName?: string;
    nodeId?: string;
    nodeRole?: string;
    localState?: string;
    controlAvailable?: boolean;
    scope?: string;
    error?: string;
  };
}

export interface DockerStorageUsageMeta {
  totalCount?: number;
  activeCount?: number;
  totalSizeBytes?: number;
  reclaimableBytes?: number;
}

interface ResourceTrueNASAppHostPort {
  hostPort?: number;
  hostIp?: string;
}

export interface ResourceTrueNASAppPort {
  containerPort?: number;
  protocol?: string;
  hostPorts?: ResourceTrueNASAppHostPort[];
}

interface ResourceTrueNASAppVolume {
  source?: string;
  destination?: string;
  mode?: string;
  type?: string;
}

interface ResourceTrueNASAppContainer {
  id?: string;
  serviceName?: string;
  image?: string;
  state?: string;
  portConfig?: ResourceTrueNASAppPort[];
  volumeMounts?: ResourceTrueNASAppVolume[];
}

interface ResourceTrueNASAppNetwork {
  id?: string;
  name?: string;
  labels?: Record<string, string>;
}

interface ResourceTrueNASAppStats {
  intervalSeconds?: number;
  collectedAt?: string;
}

export interface ResourceTrueNASAppMeta {
  id?: string;
  name?: string;
  state?: string;
  version?: string;
  humanVersion?: string;
  customApp?: boolean;
  upgradeAvailable?: boolean;
  imageUpdatesAvailable?: boolean;
  notes?: string;
  containerCount?: number;
  usedHostIps?: string[];
  usedPorts?: ResourceTrueNASAppPort[];
  containers?: ResourceTrueNASAppContainer[];
  volumes?: ResourceTrueNASAppVolume[];
  images?: string[];
  networks?: ResourceTrueNASAppNetwork[];
  stats?: ResourceTrueNASAppStats;
}

export interface ResourceTrueNASVMMeta {
  id?: string;
  name?: string;
  description?: string;
  state?: string;
  domainState?: string;
  pid?: number;
  vcpus?: number;
  cores?: number;
  threads?: number;
  memoryBytes?: number;
  minMemoryBytes?: number;
  cpuMode?: string;
  cpuModel?: string;
  bootloader?: string;
  autostart?: boolean;
  suspendOnSnapshot?: boolean;
  trustedPlatformModule?: boolean;
  secureBoot?: boolean;
  time?: string;
  archType?: string;
  machineType?: string;
  uuid?: string;
  displayAvailable?: boolean;
  deviceCount?: number;
  diskCount?: number;
  nicCount?: number;
  displayCount?: number;
  cdromCount?: number;
  usbCount?: number;
  pciCount?: number;
}

export interface ResourceTrueNASShareMeta {
  id?: string;
  name?: string;
  protocol?: string;
  path?: string;
  dataset?: string;
  relativePath?: string;
  comment?: string;
  enabled?: boolean;
  readOnly?: boolean;
  browsable?: boolean;
  locked?: boolean;
  accessBasedEnumeration?: boolean;
  auditEnabled?: boolean;
  exposeSnapshots?: boolean;
  aliases?: string[];
  hosts?: string[];
  networks?: string[];
  security?: string[];
  mapRootUser?: string;
  mapRootGroup?: string;
  mapAllUser?: string;
  mapAllGroup?: string;
}

export interface ResourceTrueNASServiceMeta {
  id?: string;
  service?: string;
  enabled?: boolean;
  state?: string;
  pids?: number[];
}

export interface ResourceTrueNASUnreadMeta {
  kind:
    | 'boot-pool'
    | 'services'
    | 'apps'
    | 'vms'
    | 'smb-shares'
    | 'nfs-shares'
    | 'snapshots'
    | 'replication';
  accessDenied?: boolean;
}

export interface ResourceTrueNASMeta {
  hostname?: string;
  version?: string;
  uptimeSeconds?: number;
  storageRisk?: ResourceStorageRisk;
  storageRiskSummary?: string;
  storagePostureSummary?: string;
  protectionReduced?: boolean;
  protectionSummary?: string;
  rebuildInProgress?: boolean;
  rebuildSummary?: string;
  app?: ResourceTrueNASAppMeta;
  vm?: ResourceTrueNASVMMeta;
  share?: ResourceTrueNASShareMeta;
  services?: ResourceTrueNASServiceMeta[];
  /** Inventory the latest poll could not read, so an empty list is not "none". */
  unread?: ResourceTrueNASUnreadMeta[];
}

interface ResourceKubernetesMetricCapabilities {
  nodeCpuMemory?: boolean;
  nodeTelemetry?: boolean;
  podCpuMemory?: boolean;
  podNetwork?: boolean;
  podEphemeralDisk?: boolean;
  podDiskIo?: boolean;
}

export interface ResourceKubernetesPodContainerStatus {
  name?: string;
  image?: string;
  ready?: boolean;
  restartCount?: number;
  state?: string;
  reason?: string;
  message?: string;
}

interface ResourceKubernetesMeta {
  clusterId?: string;
  agentId?: string;
  agentVersion?: string;
  clusterName?: string;
  resourceUid?: string;
  resourceKind?: string;
  context?: string;
  nodeName?: string;
  namespace?: string;
  podName?: string;
  podUid?: string;
  uptimeSeconds?: number;
  temperature?: number;
  pendingUninstall?: boolean;
  metricCapabilities?: ResourceKubernetesMetricCapabilities;
  // Pod and workload-controller fields populated by the canonical
  // Kubernetes adapter. Surfaced on Kubernetes platform-page native tables
  // where CPU/memory/uptime/temperature columns from the generic
  // infrastructure table are not the meaningful operator columns.
  podPhase?: string;
  podReason?: string;
  podMessage?: string;
  podContainers?: ResourceKubernetesPodContainerStatus[];
  qosClass?: string;
  restarts?: number;
  ownerKind?: string;
  ownerName?: string;
  image?: string;
  labels?: Record<string, string>;
  deploymentUid?: string;
  replicaSetUid?: string;
  statefulSetUid?: string;
  daemonSetUid?: string;
  serviceUid?: string;
  jobUid?: string;
  cronJobUid?: string;
  ingressUid?: string;
  endpointSliceUid?: string;
  networkPolicyUid?: string;
  persistentVolumeUid?: string;
  persistentVolumeClaimUid?: string;
  storageClassUid?: string;
  configMapUid?: string;
  secretUid?: string;
  serviceAccountUid?: string;
  resourceQuotaUid?: string;
  limitRangeUid?: string;
  podDisruptionBudgetUid?: string;
  horizontalPodAutoscalerUid?: string;
  eventUid?: string;
  namespaceUid?: string;
  desiredReplicas?: number;
  updatedReplicas?: number;
  readyReplicas?: number;
  availableReplicas?: number;
  currentReplicas?: number;
  fullyLabeledReplicas?: number;
  observedGeneration?: number;
  desiredNumberScheduled?: number;
  currentNumberScheduled?: number;
  numberReady?: number;
  numberAvailable?: number;
  numberUnavailable?: number;
  numberMisscheduled?: number;
  serviceName?: string;
  serviceNames?: string[];
  serviceType?: string;
  clusterIp?: string;
  externalIps?: string[];
  servicePorts?: Array<{
    name?: string;
    protocol?: string;
    port?: number;
    targetPort?: string;
    nodePort?: number;
  }>;
  selector?: Record<string, string>;
  succeeded?: number;
  failed?: number;
  active?: number;
  schedule?: string;
  suspend?: boolean;
  lastScheduleTime?: string;
  lastSuccessfulTime?: string;
  startTime?: string;
  completionTime?: string;
  className?: string;
  hosts?: string[];
  addresses?: string[];
  addressType?: string;
  endpointCount?: number;
  readyEndpointCount?: number;
  endpointPorts?: Array<{
    name?: string;
    protocol?: string;
    port?: number;
    appProtocol?: string;
  }>;
  policyTypes?: string[];
  ingressRuleCount?: number;
  egressRuleCount?: number;
  phase?: string;
  storageClass?: string;
  provisioner?: string;
  volumeBindingMode?: string;
  allowVolumeExpansion?: boolean;
  parameterKeys?: string[];
  dataKeys?: string[];
  binaryDataKeys?: string[];
  immutable?: boolean;
  metadataOnly?: boolean;
  secretType?: string;
  automountServiceAccountToken?: boolean;
  secretCount?: number;
  imagePullSecrets?: string[];
  // RBAC inventory surfaced on the Kubernetes platform-page Configuration
  // tab. ruleCount is the number of PolicyRule entries on the (Cluster)Role;
  // subjectCount + subjectKinds describe how many subjects the
  // (Cluster)RoleBinding binds and which Kinds those subjects use (e.g.
  // ServiceAccount / Group / User). Individual subject names are not
  // surfaced — see KubernetesRole / KubernetesRoleBinding contracts.
  ruleCount?: number;
  roleKind?: string;
  roleName?: string;
  subjectCount?: number;
  subjectKinds?: string[];
  aggregationLabels?: Record<string, string>;
  hard?: Record<string, string>;
  used?: Record<string, string>;
  limitTypes?: string[];
  minAvailable?: string;
  maxUnavailable?: string;
  desiredHealthy?: number;
  currentHealthy?: number;
  disruptionsAllowed?: number;
  expectedPods?: number;
  targetKind?: string;
  targetName?: string;
  minReplicas?: number;
  maxReplicas?: number;
  metricTypes?: string[];
  capacityBytes?: number;
  requestedBytes?: number;
  accessModes?: string[];
  reclaimPolicy?: string;
  claimNamespace?: string;
  claimName?: string;
  volumeName?: string;
  eventType?: string;
  reason?: string;
  message?: string;
  involvedKind?: string;
  involvedName?: string;
  count?: number;
  firstSeen?: string;
  eventTime?: string;
  createdAt?: string;
  // Cluster-only fields surfaced on the Kubernetes platform-page
  // Clusters table for at-a-glance fleet posture.
  version?: string;
  server?: string;
  // Node-only fields surfaced on the Kubernetes platform-page Nodes
  // table. The canonical adapter populates these on `k8s-node` rows
  // and on `agent` rows whose linked host has been merged into a K8s
  // node by the backend registry.
  nodeUid?: string;
  kubeletVersion?: string;
  containerRuntimeVersion?: string;
  osImage?: string;
  architecture?: string;
  kernelVersion?: string;
  roles?: string[];
  ready?: boolean;
  unschedulable?: boolean;
  capacityCpuCores?: number;
  allocatableCpuCores?: number;
  capacityMemoryBytes?: number;
  allocatableMemoryBytes?: number;
  capacityPods?: number;
  allocatablePods?: number;
}

// Proxmox Mail Gateway projection emitted by the canonical adapter for
// `pmg` resources. Surfaced on the Proxmox platform-page Mail Gateway
// table where queue posture / spam / virus / quarantine counts are
// the operator columns, not generic CPU/Memory bars.
export interface ResourcePMGMeta {
  instanceId?: string;
  hostname?: string;
  version?: string;
  nodeCount?: number;
  uptimeSeconds?: number;
  connectionHealth?: string;
  mailCountTotal?: number;
  spamIn?: number;
  virusIn?: number;
  quarantine?: number;
  queueIncoming?: number;
  queueActive?: number;
  queueDeferred?: number;
  queueHold?: number;
  queueTotal?: number;
  lastUpdated?: string | number;
}

export interface ResourceVMwareSnapshot {
  snapshot?: string;
  name?: string;
  description?: string;
  id?: number;
  createdAt?: string | number;
  state?: string;
  quiesced?: boolean;
  replaySupported?: boolean;
  current?: boolean;
  children?: ResourceVMwareSnapshot[];
}

export interface ResourceVMwareNetworkAdapter {
  nic?: string;
  label?: string;
  type?: string;
  macType?: string;
  macAddress?: string;
  pciSlotNumber?: number;
  backingType?: string;
  networkId?: string;
  networkName?: string;
  distributedSwitchUuid?: string;
  distributedPort?: string;
  opaqueNetworkType?: string;
  opaqueNetworkId?: string;
  hostDevice?: string;
  state?: string;
  startConnected?: boolean;
  allowGuestControl?: boolean;
  wakeOnLanEnabled?: boolean;
  uptCompatibilityEnabled?: boolean;
  uptV2CompatibilityEnabled?: boolean;
}

export interface ResourceVMwareVirtualDisk {
  disk?: string;
  label?: string;
  type?: string;
  idePrimary?: boolean;
  ideMaster?: boolean;
  scsiBus?: number;
  scsiUnit?: number;
  sataBus?: number;
  sataUnit?: number;
  nvmeBus?: number;
  nvmeUnit?: number;
  backingType?: string;
  vmdkFile?: string;
  datastoreName?: string;
  capacityBytes?: number;
}

export interface ResourceVMwareTools {
  autoUpdateSupported?: boolean;
  installAttemptCount?: number;
  errorMessage?: string;
  versionNumber?: number;
  version?: string;
  upgradePolicy?: string;
  versionStatus?: string;
  installType?: string;
  runState?: string;
  guestRebootRequested?: boolean;
  guestRebootComponents?: string[];
  guestRebootRequestTime?: string | number;
}

interface ResourceVMwareBootDevice {
  type?: string;
  nic?: string;
  disks?: string[];
}

export interface ResourceVMwareHardware {
  guestOs?: string;
  instantCloneFrozen?: boolean;
  version?: string;
  upgradePolicy?: string;
  upgradeVersion?: string;
  upgradeStatus?: string;
  upgradeErrorMessage?: string;
  bootType?: string;
  efiLegacyBoot?: boolean;
  bootNetworkProtocol?: string;
  bootDelayMilliseconds?: number;
  bootRetry?: boolean;
  bootRetryDelayMilliseconds?: number;
  enterSetupMode?: boolean;
  bootDevices?: ResourceVMwareBootDevice[];
  cpuCoresPerSocket?: number;
  cpuHotAddEnabled?: boolean;
  cpuHotRemoveEnabled?: boolean;
  memoryHotAddEnabled?: boolean;
  memoryHotAddIncrementMib?: number;
  memoryHotAddLimitMib?: number;
}

export interface ResourceVMwareMeta {
  connectionId?: string;
  connectionName?: string;
  vcenterHost?: string;
  managedObjectId?: string;
  entityType?: string;
  hostUuid?: string;
  datacenterId?: string;
  datacenterName?: string;
  computeResourceId?: string;
  computeResourceName?: string;
  clusterId?: string;
  clusterName?: string;
  clusterHaEnabled?: boolean;
  clusterDrsEnabled?: boolean;
  folderId?: string;
  folderName?: string;
  resourcePoolId?: string;
  resourcePoolName?: string;
  runtimeHostId?: string;
  runtimeHostName?: string;
  connectionState?: string;
  powerState?: string;
  overallStatus?: string;
  cpuCount?: number;
  memorySizeMib?: number;
  datastoreType?: string;
  datastoreIds?: string[];
  datastoreNames?: string[];
  datastoreUrl?: string;
  datastoreAccessible?: boolean;
  multipleHostAccess?: boolean;
  maintenanceMode?: string;
  networkType?: string;
  networkHostIds?: string[];
  networkHostNames?: string[];
  networkVmIds?: string[];
  networkVmNames?: string[];
  instanceUuid?: string;
  biosUuid?: string;
  guestOsFamily?: string;
  guestHostname?: string;
  guestIpAddresses?: string[];
  activeAlarmCount?: number;
  activeAlarmSummary?: string;
  recentTaskCount?: number;
  recentTaskSummary?: string;
  snapshotCount?: number;
  currentSnapshotId?: string;
  snapshotTree?: ResourceVMwareSnapshot[];
  networkAdapters?: ResourceVMwareNetworkAdapter[];
  virtualDisks?: ResourceVMwareVirtualDisk[];
  tools?: ResourceVMwareTools;
  hardware?: ResourceVMwareHardware;
  tags?: ResourceVMwareTag[];
}

/**
 * One operator-authored vCenter tag.
 *
 * The flat `Resource.tags` keyword set carries these labels too, but it also
 * carries adapter provenance strings that are identical on every vSphere
 * resource. Per-row tag presentation reads this facet so it renders only what
 * the operator actually tagged in vCenter.
 */
export interface ResourceVMwareTag {
  tagId?: string;
  name: string;
  categoryId?: string;
  category?: string;
  description?: string;
  /** Flat `category:name` form used by tag search and tag filters. */
  label?: string;
}

export interface ResourceAvailabilityMeta {
  targetId?: string;
  linkedResourceId?: string;
  name?: string;
  targetKind?: 'machine' | 'service' | 'device' | string;
  address?: string;
  protocol?: string;
  probeOutcome?: string;
  transportOutcome?: string;
  applicationOutcome?: 'not_configured' | 'passed' | 'failed' | string;
  applicationStatusCode?: number;
  applicationFailureCode?: string;
  udpMode?: string;
  port?: number;
  path?: string;
  enabled?: boolean;
  available?: boolean;
  lastChecked?: string;
  lastSuccess?: string;
  latencyMillis?: number;
  consecutiveFailures?: number;
  lastError?: string;
  failureThreshold?: number;
  pollIntervalSeconds?: number;
  timeoutMillis?: number;
  certificateMonitoring?: boolean;
  certificateExpiryWarningDays?: number;
  certificate?: ResourceCertificateObservation;
  /**
   * Host agent that produced the latest observation. Absent when the check ran
   * on the Pulse server itself.
   */
  probeAgentId?: string;
  aggregateState?: 'healthy' | 'degraded' | 'unavailable' | 'unknown' | string;
  disagreement?: boolean;
  expectedLocations?: number;
  reportingLocations?: number;
  locations?: ResourceAvailabilityObservationLocation[];
  correlationState?: 'attached' | 'standalone' | 'ambiguous' | 'unresolved';
  correlationRule?: string;
  correlationReason?: string;
  correlationCandidates?: number;
  evidence?: EvidenceEnvelope;
}

interface ResourceAvailabilityObservationLocation {
  locationId: string;
  kind: 'pulse' | 'agent' | string;
  probeAgentId?: string;
  outcome?: string;
  transportOutcome?: string;
  applicationOutcome?: string;
  applicationStatusCode?: number;
  applicationFailureCode?: string;
  available?: boolean;
  lastChecked?: string;
  lastSuccess?: string;
  freshnessAt?: string;
  latencyMillis?: number;
  consecutiveFailures?: number;
  lastError?: string;
  stale?: boolean;
}

type ResourceCertificateTrustStatus =
  'trusted' | 'self-signed' | 'untrusted' | 'expired' | 'not-yet-valid';

export interface ResourceCertificateObservation {
  subject?: string;
  issuer?: string;
  serialNumber?: string;
  dnsNames?: string[];
  observedAt: string;
  notBefore: string;
  notAfter: string;
  fingerprintSha256: string;
  trustStatus: ResourceCertificateTrustStatus;
  chainValid: boolean;
  hostnameValid: boolean;
  selfSigned: boolean;
  trustError?: string;
}

/**
 * The core unified Resource type.
 * This is what the frontend receives from WebSocket state.resources[].
 */
export interface Resource {
  // Identity
  id: string;
  type: ResourceType;
  technology?: string; // Implementation detail: "qemu", "lxc", "docker", "podman", etc.
  name: string;
  displayName: string;

  // Platform/Source
  platformId: string;
  platformType: PlatformType;
  platformScopes?: string[];
  sourceType: SourceType;
  sources?: string[];

  // Hierarchy
  parentId?: string; // Parent resource (e.g., VM -> Node)
  parentName?: string; // Parent display identifier when available
  childCount?: number; // Backend-derived count of direct child resources
  clusterId?: string; // Cluster membership

  // Universal Metrics
  status: ResourceStatus;
  cpu?: ResourceMetric;
  memory?: ResourceMetric;
  disk?: ResourceMetric;
  network?: ResourceNetwork;
  diskIO?: ResourceDiskIO;
  temperature?: number;
  uptime?: number; // Seconds

  // Metadata
  tags?: string[];
  labels?: Record<string, string>;
  customUrl?: string;
  lastSeen: number; // Unix milliseconds
  health?: ResourceHealth;
  incidents?: ResourceIncident[];
  incidentCount?: number;
  incidentCode?: string;
  incidentSeverity?: string;
  incidentSummary?: string;
  incidentCategory?: string;
  incidentLabel?: string;
  incidentPriority?: number;
  incidentImpactSummary?: string;
  incidentUrgency?: string;
  incidentAction?: string;

  // Identity for deduplication
  identity?: ResourceIdentity;

  // Canonical discovery request coordinates from backend
  discoveryTarget?: ResourceDiscoveryTarget;

  // Metrics history query coordinates from backend
  metricsTarget?: ResourceMetricsTarget;

  // Backend-provided canonical identity contract for labels and stable aliases
  canonicalIdentity?: ResourceCanonicalIdentity;
  policy?: ResourcePolicy;
  aiSafeSummary?: string;
  capabilities?: ResourceCapability[];
  // Reference into the state payload's capabilityCatalog; the websocket store
  // expands it into `capabilities` at ingestion so consumers keep reading the
  // inline shape.
  capabilitiesRef?: string;
  // Reference into the state payload's actionReadinessCatalog; the websocket
  // store expands it into `actionReadiness`. A row without it refuses nothing.
  actionReadinessRef?: string;
  // References into the state payload's policyCatalog / aiSafeSummaryCatalog;
  // the websocket store expands them into `policy` / `aiSafeSummary` at
  // ingestion under the same contract.
  policyRef?: string;
  aiSafeSummaryRef?: string;
  actionReadiness?: ResourceActionReadiness[];
  sourceStatus?: Record<string, ResourceSourceStatus>;
  relationships?: ResourceRelationship[];
  recentChanges?: ResourceChange[];
  facetCounts?: ResourceFacetCounts;

  // Common source facets (optional; not all backends/state payloads include these).
  // Prefer these over casting `platformData` when available.
  agent?: ResourceAgentMeta;
  kubernetes?: ResourceKubernetesMeta;
  docker?: ResourceDockerMeta;
  truenas?: ResourceTrueNASMeta;
  pmg?: ResourcePMGMeta;
  vmware?: ResourceVMwareMeta;
  virtualMachine?: ResourceVirtualMachineMeta;
  proxmox?: ResourceProxmoxMeta;
  pbs?: ResourcePBSMeta;
  availability?: ResourceAvailabilityMeta;
  availabilityChecks?: ResourceAvailabilityMeta[];
  physicalDisk?: ResourcePhysicalDiskMeta;
  storage?: ResourceStorageMeta;
  ceph?: ResourceCephMeta;

  // Platform-specific data (varies by type)
  platformData?: Record<string, unknown>;
}

/**
 * Helper type guards
 */
export function isInfrastructure(r: Resource): boolean {
  return [
    'agent',
    'docker-host',
    'docker-swarm-node',
    'k8s-cluster',
    'k8s-node',
    'network-endpoint',
  ].includes(r.type);
}

export function isWorkload(r: Resource): boolean {
  return ['vm', 'system-container', 'app-container', 'oci-container', 'pod', 'jail'].includes(
    r.type,
  );
}

export function isStorage(r: Resource): boolean {
  return [
    'storage',
    'datastore',
    'pool',
    'dataset',
    'physical_disk',
    'network-share',
    'ceph',
  ].includes(r.type);
}

/**
 * Resource filtering options
 */
export interface ResourceFilter {
  types?: ResourceType[];
  platforms?: PlatformType[];
  statuses?: ResourceStatus[];
  parentId?: string;
  clusterId?: string;
  search?: string;
}

/**
 * Helper to get CPU percentage
 */
export function getCpuPercent(r: Resource): number {
  return r.cpu?.current ?? 0;
}

const isFiniteNumber = (value: unknown): value is number =>
  typeof value === 'number' && Number.isFinite(value);

// A valid byte pair is the measurement, including a measured zero: `used: 0`
// is not absence. Only when the pair is missing or invalid does the selected
// percentage stand in, and only within 0-100. Anything else is no reading.
const getResourceMetricPercent = (metric: ResourceMetric | undefined): number | undefined => {
  if (!metric) return undefined;
  const { used, total, current } = metric;
  if (isFiniteNumber(used) && isFiniteNumber(total) && used >= 0 && total > 0 && used <= total) {
    return (used / total) * 100;
  }
  return isFiniteNumber(current) && current >= 0 && current <= 100 ? current : undefined;
};

/**
 * Helper to get memory percentage; undefined when the resource has no valid reading.
 */
export function getMemoryPercent(r: Resource): number | undefined {
  return getResourceMetricPercent(r.memory);
}

/**
 * Helper to get disk percentage; undefined when the resource has no valid reading.
 */
export function getDiskPercent(r: Resource): number | undefined {
  // PBS leaves space only root can use out of its own percentage, so it wins.
  const reported = r.storage?.type === 'pbs-datastore' ? r.disk?.current : undefined;
  if (isFiniteNumber(reported) && reported > 0 && reported <= 100) return reported;
  return getResourceMetricPercent(r.disk);
}
