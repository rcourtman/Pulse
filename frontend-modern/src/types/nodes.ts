import type { Temperature } from '@/types/api';

type TemperatureTransport = 'disabled' | 'socket-proxy' | 'https-proxy' | 'ssh' | 'ssh-blocked';

// Node configuration types

export interface ClusterEndpoint {
  nodeId: string;
  nodeIdentity?: string;
  nativeNodeId?: number;
  nodeName: string;
  nativeName?: string;
  nativeAliases?: string[];
  displayName?: string;
  host: string;
  guestURL?: string;
  ip: string;
  ipOverride?: string;
  fingerprint?: string;
  tlsEndpoint?: string;
  usesPrimaryTLS?: boolean;
  tlsFirstUse?: boolean;
  online: boolean; // Proxmox's view: is the node online in the cluster?
  lastSeen: string;
  pulseReachable?: boolean | null; // Pulse's view: can Pulse reach this endpoint? null/undefined = not yet checked
  lastPulseCheck?: string | null;
  pulseError?: string; // Last error Pulse encountered connecting to this endpoint
  // Local editor state only. Evidence and TLS fields still describe the last read.
  awaitingAddressReadback?: boolean;
}

// Write-only PUT payload entry: sets or clears the connection address Pulse
// uses for one cluster member (ClusterEndpoint.ipOverride). The discovered
// host and IP are rebuilt on every cluster re-discovery, so ipOverride is the
// only durable user-editable endpoint field. Empty string clears it.
export interface ClusterEndpointOverridePayload {
  nodeName: string;
  ipOverride: string;
}

// Write-only PUT payload entry. The empty displayName clears the override and
// restores the provider's native node name.
export interface ClusterNodeDisplayNameOverridePayload {
  nodeIdentity: string;
  displayName: string;
}

// One existing runtime endpoint, never an inferred cluster-wide trust edit.
export interface ClusterEndpointTrustOverridePayload {
  endpoint: string;
  fingerprint: string;
}

export interface PVENodeConfig {
  id: string;
  name: string;
  host: string;
  guestURL?: string;
  user: string;
  hasPassword?: boolean;
  hasToken?: boolean;
  tokenName?: string;
  tokenValue?: string;
  password?: string;
  verifySSL: boolean;
  monitorVMs: boolean;
  monitorContainers: boolean;
  monitorStorage: boolean;
  monitorBackups: boolean;
  monitorPhysicalDisks: boolean;
  physicalDiskPollingMinutes?: number;
  // Read physical disks only from linked Pulse Agents, never Proxmox disks/list (#4504).
  physicalDiskAgentOnly?: boolean;
  // Read nothing through the QEMU guest agent on this connection (#2439).
  disableGuestAgentReads?: boolean;
  // Optional per-connection cluster node filtering (#2756).
  // When includeNodes is non-empty, only matching nodes are monitored.
  // excludeNodes omits matching nodes and takes precedence over includeNodes.
  includeNodes?: string[];
  excludeNodes?: string[];
  temperatureMonitoringEnabled?: boolean | null;
  // Cluster information
  isCluster?: boolean;
  clusterName?: string;
  clusterEndpoints?: ClusterEndpoint[];
  // Write-only: per-member connection address overrides included in PUT
  // payloads; never returned by the API.
  clusterEndpointOverrides?: ClusterEndpointOverridePayload[];
  clusterEndpointTrustOverrides?: ClusterEndpointTrustOverridePayload[];
  // Write-only presentation overrides keyed by immutable node identity.
  clusterNodeDisplayNameOverrides?: ClusterNodeDisplayNameOverridePayload[];
  // Optional connected Pulse Agent ID for outbound read-only API proxying (#5087).
  proxyAgentId?: string;
}

interface PBSNodeConfig {
  id: string;
  name: string;
  host: string;
  guestURL?: string;
  user: string;
  hasPassword?: boolean;
  hasToken?: boolean;
  tokenName?: string;
  tokenValue?: string;
  password?: string;
  fingerprint?: string;
  verifySSL: boolean;
  temperatureMonitoringEnabled?: boolean | null;
  monitorBackups?: boolean;
  monitorDatastores: boolean;
  monitorSyncJobs: boolean;
  monitorVerifyJobs: boolean;
  monitorPruneJobs: boolean;
  monitorGarbageJobs: boolean;
  verificationExpected?: boolean;
  excludeDatastores: string[];
  // Optional connected Pulse Agent ID for outbound read-only API proxying (#5087).
  proxyAgentId?: string;
}

interface PMGNodeConfig {
  id: string;
  name: string;
  host: string;
  guestURL?: string;
  user: string;
  hasPassword?: boolean;
  hasToken?: boolean;
  tokenName?: string;
  tokenValue?: string;
  password?: string;
  fingerprint?: string;
  verifySSL: boolean;
  temperatureMonitoringEnabled?: boolean | null;
  monitorMailStats: boolean;
  monitorQueues: boolean;
  monitorQuarantine: boolean;
  monitorDomainStats: boolean;
}

export type NodeConfig = (PVENodeConfig | PBSNodeConfig | PMGNodeConfig) & {
  type: 'pve' | 'pbs' | 'pmg';
  status?: 'connected' | 'disconnected' | 'offline' | 'error' | 'pending';
  temperature?: Temperature;
  displayName?: string;
  temperatureTransport?: TemperatureTransport;
  source?: 'agent' | 'script' | ''; // How this node was registered
};

export type NodeConfigWithStatus = NodeConfig & {
  hasPassword?: boolean;
  hasToken?: boolean;
  status: 'connected' | 'disconnected' | 'offline' | 'error' | 'pending';
};
