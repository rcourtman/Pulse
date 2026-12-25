import type { VM, Container, DockerContainerUpdateStatus, HostRAIDArray } from './api';
import type {
  ResourceActionReadiness,
  ResourceDockerMeta,
  ResourceAvailabilityMeta,
  ResourceDiscoveryTarget,
  ResourceMetricsTarget,
} from './resource';

export type WorkloadType = 'vm' | 'system-container' | 'app-container' | 'pod';
export type WorkloadContainerViewMode = 'container' | 'system-container' | 'app-container';
export type ViewMode = 'all' | 'vm' | WorkloadContainerViewMode | 'pod';

interface WorkloadTelemetryAvailability {
  cpu: boolean;
  memory: boolean;
  disk: boolean;
  networkIO: boolean;
  diskIO: boolean;
  uptime: boolean;
}

export type WorkloadTelemetryStaleKind = 'stale' | 'collection-error';

export interface WorkloadTelemetryStaleNotice {
  /** Compact inline cue shown in the workload row (e.g. "Stale data" or "Collection error"). */
  label: string;
  /** Full stale explanation including provider, optional age, and optional error. */
  detail: string;
  /** Distinguishes explicit provider collection failures from quiet staleness. */
  kind?: WorkloadTelemetryStaleKind;
  /** Backend-formatted staleness age from `telemetry_stale`, e.g. "18m". */
  age?: string;
  /** Provider collection error supplied by `sourceStatus`, when present. */
  error?: string;
  /** Unix ms of the primary provider's last delivery, when valid (>= year 2000). */
  lastReadingMs?: number;
}

export type WorkloadGuest = (VM | Container) & {
  workloadType?: WorkloadType;
  /** Backend identities that may own active alerts for this canonical workload. */
  alertResourceIds?: string[];
  /** Exact unified-resource identity, also used as the canonical workload row ID. */
  canonicalResourceId?: string;
  /** Exact unified parent identity, independent of provider display labels. */
  parentResourceId?: string;
  /** Backend-owned coordinates for metrics history; distinct from the stable workload row id. */
  metricsTarget?: ResourceMetricsTarget;
  /** Canonical unified-resource health, kept separate from runtime power state in `status`. */
  resourceStatus?: string;
  /** The unified-resource health names an open warning or critical alert. */
  hasOpenAlert?: boolean;
  /** Set when the workload's primary provider poll is stale or errored. */
  telemetryStale?: WorkloadTelemetryStaleNotice;
  displayId?: string;
  image?: string;
  // Provider/runtime-native identifier for app-container actions such as Docker image updates.
  // Canonical workload identity remains `id`.
  containerId?: string;
  namespace?: string;
  contextLabel?: string;
  /** Cluster name from Proxmox (for badge display in workloads table). */
  clusterName?: string;
  platformType?: string;
  // Canonical platform-page membership. A runtime workload may belong to more
  // than one platform scope, e.g. Docker inside a Proxmox LXC.
  platformScopes?: string[];
  /**
   * Records which values were actually present on the unified-resource API.
   * A reported zero is available; an absent field is not. Legacy callers that
   * do not supply this facet retain their existing presentation.
   */
  telemetryAvailability?: WorkloadTelemetryAvailability;
  // For app-container workloads, this is underlying runtime telemetry
  // ("docker", "podman", etc.), not the owning platform.
  containerRuntime?: string;
  /**
   * QEMU guest-agent version Proxmox reports for a VM. Independent of
   * agentVersion, which a linked Pulse agent supplies.
   */
  qemuAgentVersion?: string;
  /** Identifies the producer of agentVersion instead of inferring it from VM type. */
  agentKind?: 'pulse' | 'qemu-guest';
  /** ID of the Pulse agent running in this guest, the key of its alert overrides. */
  agentId?: string;
  /** RAID arrays reported by the linked Pulse agent, not Proxmox virtual disks. */
  agentRaid?: HostRAIDArray[];
  /**
   * Set when the linked Pulse agent is past its reporting lease. Its RAID,
   * network and filesystem readings are then its last report, not current.
   */
  agentStale?: boolean;
  /**
   * Set when `disks` came from the linked Pulse agent because the platform
   * reported no guest filesystems, so the rows follow that agent's freshness.
   */
  disksFromAgent?: boolean;
  /**
   * Set when `diskRead` and `diskWrite` are the linked Pulse agent's rates. It
   * also sees disks passed through to the VM, which Proxmox does not count.
   */
  diskIOFromAgent?: boolean;
  /**
   * Producer of the selected interface list. False means Proxmox, so a
   * silent linked agent cannot mark those platform details last known.
   * Legacy callers without this field keep the agent freshness behaviour.
   */
  networkInterfacesFromAgent?: boolean;
  updateStatus?: DockerContainerUpdateStatus;
  networkUpdate?: ResourceDockerMeta['networkUpdate'];
  composeUpdate?: ResourceDockerMeta['composeUpdate'];
  // Server-evaluated capability refusals from the unified resource. The
  // update button reads this to disable itself with the refusal reason
  // (agent disconnected, agent too old, stale inventory) before the click.
  actionReadiness?: ResourceActionReadiness[];
  // Agent-managed Docker runtime host ID for Docker-specific update actions.
  // API-backed platforms such as TrueNAS must not populate this field.
  dockerHostId?: string;
  // Docker/Podman host label used by the Docker runtime page's host facet.
  dockerHostName?: string;
  // Kubernetes agent ID (when available) — preferred for actionable operations.
  kubernetesAgentId?: string;
  // Stable Kubernetes cluster identity used with namespace, kind, and name
  // for persisted workload metadata. Runtime pod UIDs remain separate.
  kubernetesClusterId?: string;
  // Canonical agent coordinates the unified resource contract supplies.
  discoveryTarget?: ResourceDiscoveryTarget;
  // vSphere placement context surfaced in the workload drawer's vSphere
  // card. Only populated for resources with platformScopes containing
  // `vmware-vsphere`. Kept narrow on purpose — operational state like
  // Tools / snapshots / disks lives in the unified resource payload and
  // hasn't been mapped onto WorkloadGuest because the workload drawer
  // hasn't asked for it yet.
  vmware?: {
    connectionName?: string;
    vcenterHost?: string;
    datacenterName?: string;
    clusterName?: string;
  };
  /** Availability probe facet from the unified resource model. */
  availability?: ResourceAvailabilityMeta;
  /** Complete availability facet set; availability is its compatibility summary. */
  availabilityChecks?: ResourceAvailabilityMeta[];
};
