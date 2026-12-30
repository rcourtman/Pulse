import type { Resource, ResourceAvailabilityMeta } from '@/types/resource';
import {
  getAvailabilityProbePresentation,
  isPushCheckWaiting,
} from '@/utils/availabilityProbePresentation';
import {
  getAgentFirstReportStatusIndicator,
  isPulseAgentPlatformResource,
} from '@/utils/agentResources';
import { getSimpleStatusIndicator } from '@/utils/status';
import { buildStandalonePath, STANDALONE_VMS_PATH } from '@/routing/resourceLinks';
import { getResourceStaleness } from '@/features/platformPage/resourceStaleness';
import {
  getResourceSourceStatus,
  hasUnrelatedImpairedSourceFor,
} from '@/utils/resourceSourceHealth';
import { asTrimmedString } from '@/utils/stringUtils';
import { isFeatureAvailable } from '@/utils/featureReleases';
import { compareNatural } from '@/utils/naturalCompare';

export type StandaloneTabId = 'machines' | 'updates' | 'vms' | 'availability';

export type StandaloneVMStatusFilter = 'all' | 'running' | 'attention' | 'stopped';

export const normalizeStandaloneVMStatusFilter = (
  value: string | string[] | undefined,
): StandaloneVMStatusFilter => {
  const raw = (Array.isArray(value) ? value[0] : value)?.trim().toLowerCase();
  if (raw === 'running' || raw === 'attention' || raw === 'stopped') return raw;
  return 'all';
};

interface StandaloneTabSpec {
  id: StandaloneTabId;
  label: string;
  path: string;
}

interface StandalonePageModel {
  machines: Resource[];
  vms: Resource[];
  availabilityChecks: Resource[];
  resources: Resource[];
}

export interface StandalonePostureSummary {
  attention: number;
  critical: number;
  latestUpdateAt?: number;
  normal: number;
  /** Checks an operator paused. Set only when there are any. */
  paused?: number;
  total: number;
  unknown: number;
  warning: number;
}

const PROVIDER_OWNED_VM_SOURCES = new Set([
  'proxmox-pve',
  'vmware-vsphere',
  'truenas',
  'kubernetes',
]);

const isStandaloneMachineResource = (resource: Resource): boolean =>
  isPulseAgentPlatformResource(resource);

const isStandaloneVirtualMachineResource = (resource: Resource): boolean => {
  if (resource.type !== 'vm') return false;
  if (PROVIDER_OWNED_VM_SOURCES.has(resource.platformType)) return false;
  const sources = resource.sources ?? [];
  if (sources.some((source) => PROVIDER_OWNED_VM_SOURCES.has(source))) return false;
  return true;
};

export const isAgentlessAvailabilityResource = (resource: Resource): boolean =>
  resource.type === 'network-endpoint' || resource.platformType === 'availability';

export const getStandaloneTabSpecs = (
  hasVms: boolean,
  activeTab: StandaloneTabId,
): readonly StandaloneTabSpec[] => {
  const tabs: StandaloneTabSpec[] = [
    { id: 'machines', label: 'Machines', path: buildStandalonePath('machines') },
  ];
  if (isFeatureAvailable('softwareUpdates')) {
    tabs.push({ id: 'updates', label: 'Updates', path: buildStandalonePath('updates') });
  }
  if (hasVms || activeTab === 'vms') {
    tabs.push({ id: 'vms', label: 'VMs', path: STANDALONE_VMS_PATH });
  }
  return tabs;
};

export const buildStandaloneMachineVmCounts = (
  machines: readonly Resource[],
  vms: readonly Resource[],
): Map<string, number> => {
  const counts = new Map<string, number>();
  if (machines.length === 0 || vms.length === 0) return counts;
  const machineIdSet = new Set(machines.map((machine) => machine.id));
  const machineIdByName = new Map<string, string>();
  for (const machine of machines) {
    for (const candidate of [machine.name, machine.displayName, machine.agent?.hostname]) {
      const normalized = candidate?.trim().toLowerCase();
      if (normalized && !machineIdByName.has(normalized)) {
        machineIdByName.set(normalized, machine.id);
      }
    }
  }
  for (const vm of vms) {
    const parentId = vm.parentId?.trim();
    let ownerId = parentId && machineIdSet.has(parentId) ? parentId : undefined;
    if (!ownerId) {
      const parentName = vm.parentName?.trim().toLowerCase();
      if (parentName) ownerId = machineIdByName.get(parentName);
    }
    if (!ownerId) continue;
    counts.set(ownerId, (counts.get(ownerId) ?? 0) + 1);
  }
  return counts;
};

const AGENT_REPORT_STALE_AFTER_MS = 5 * 60 * 1000;
const MIN_VALID_AGENT_TIMESTAMP_MS = Date.UTC(2000, 0, 1);
const HEALTHY_AGENT_SOURCE_STATUSES = new Set(['online', 'running', 'healthy', 'connected', 'ok']);
const QUIET_AGENT_SOURCE_STATUSES = new Set(['pending', 'unknown']);
const COLLECTION_ERROR_AGENT_SOURCE_STATUSES = new Set(['error', 'failed', 'unauthorized']);

const parseAgentReportMs = (value: unknown): number | null => {
  if (typeof value === 'number') {
    return Number.isFinite(value) && value >= MIN_VALID_AGENT_TIMESTAMP_MS ? value : null;
  }
  const trimmed = asTrimmedString(value);
  if (!trimmed) return null;
  const ms = Date.parse(trimmed);
  return Number.isFinite(ms) && ms >= MIN_VALID_AGENT_TIMESTAMP_MS ? ms : null;
};

const getStandaloneAgentFreshnessIndicator = (resource: Resource, nowMs: number) => {
  const agentSource = getResourceSourceStatus(resource, 'agent') ?? resource.sourceStatus?.agent;
  const sourceStatus = (asTrimmedString(agentSource?.status) ?? '').toLowerCase();
  const sourceError = asTrimmedString(agentSource?.error);
  const agentConnected =
    Boolean(agentSource) && !sourceError && HEALTHY_AGENT_SOURCE_STATUSES.has(sourceStatus);
  const sourceImpaired =
    Boolean(sourceError) ||
    (Boolean(sourceStatus) &&
      !HEALTHY_AGENT_SOURCE_STATUSES.has(sourceStatus) &&
      !QUIET_AGENT_SOURCE_STATUSES.has(sourceStatus) &&
      sourceStatus !== 'offline');
  const agentHealthStale =
    Boolean(getResourceStaleness(resource)) &&
    !agentConnected &&
    !hasUnrelatedImpairedSourceFor(resource, 'agent', { countSourceErrors: true });
  const clockReferenceMs =
    parseAgentReportMs(resource.agent?.lastReportAt) ??
    parseAgentReportMs(agentSource?.lastSeen) ??
    parseAgentReportMs(resource.lastSeen);
  const clockStale =
    clockReferenceMs !== null && nowMs - clockReferenceMs > AGENT_REPORT_STALE_AFTER_MS;

  if (!agentHealthStale && !sourceImpaired && resource.agent?.stale !== true && !clockStale) {
    return null;
  }
  const explicitCollectionError =
    COLLECTION_ERROR_AGENT_SOURCE_STATUSES.has(sourceStatus) ||
    (Boolean(sourceError) &&
      resource.agent?.stale !== true &&
      !agentHealthStale &&
      !clockStale &&
      (sourceStatus === '' || QUIET_AGENT_SOURCE_STATUSES.has(sourceStatus)));
  return {
    variant: 'warning' as const,
    label: explicitCollectionError ? 'Collection error' : 'Stale',
  };
};

/** True for an availability check an operator paused. */
export const isPausedAvailabilityCheck = (resource: Resource): boolean =>
  isAgentlessAvailabilityResource(resource) &&
  (
    resource.availability ??
    (resource.platformData?.availability as ResourceAvailabilityMeta | undefined)
  )?.enabled === false;

export const getStandaloneResourceStatusIndicator = (resource: Resource, nowMs = Date.now()) => {
  // Pulse is not looking at a paused check, so it is neither up nor a problem.
  if (isPausedAvailabilityCheck(resource)) return { variant: 'muted' as const, label: 'Paused' };
  // Nor is a push check whose job has not run yet, which can take weeks.
  if (isPushCheckWaiting(resource.availability)) {
    return { variant: 'muted' as const, label: 'Waiting for ping' };
  }
  const waiting = getAgentFirstReportStatusIndicator(resource);
  if (waiting) return waiting;
  const indicator = getSimpleStatusIndicator(resource.status);
  if (indicator.variant === 'danger') return indicator;
  const availability = getAvailabilityProbePresentation(resource, new Date(nowMs));
  if (
    availability?.freshnessLabel === 'stale' ||
    availability?.freshnessLabel === 'freshness unknown' ||
    resource.availability?.correlationState === 'ambiguous' ||
    resource.availability?.correlationState === 'unresolved'
  ) {
    return {
      variant: 'warning' as const,
      label:
        availability?.freshnessLabel === 'stale'
          ? 'Stale'
          : availability?.freshnessLabel === 'freshness unknown'
            ? 'Freshness unknown'
            : 'Identity unresolved',
    };
  }
  if (resource.type === 'agent') {
    const agentFreshness = getStandaloneAgentFreshnessIndicator(resource, nowMs);
    if (agentFreshness) return agentFreshness;
  }
  return indicator;
};

export function buildStandalonePostureSummary(
  resources: readonly Resource[],
  nowMs = Date.now(),
): StandalonePostureSummary {
  const summary: StandalonePostureSummary = {
    attention: 0,
    critical: 0,
    normal: 0,
    total: resources.length,
    unknown: 0,
    warning: 0,
  };

  for (const resource of resources) {
    if (isPausedAvailabilityCheck(resource)) {
      summary.paused = (summary.paused ?? 0) + 1;
      continue;
    }
    const variant = getStandaloneResourceStatusIndicator(resource, nowMs).variant;
    if (variant === 'success') {
      summary.normal += 1;
    } else if (variant === 'danger') {
      summary.critical += 1;
      summary.attention += 1;
    } else if (variant === 'warning') {
      summary.warning += 1;
      summary.attention += 1;
    } else {
      summary.unknown += 1;
    }

    if (
      Number.isFinite(resource.lastSeen) &&
      resource.lastSeen > 0 &&
      (!summary.latestUpdateAt || resource.lastSeen > summary.latestUpdateAt)
    ) {
      summary.latestUpdateAt = resource.lastSeen;
    }
  }

  return summary;
}

const ATTENTION_SORT_PRIORITY = {
  danger: 0,
  warning: 1,
  muted: 2,
  info: 2,
  success: 3,
} as const;

export function sortStandaloneResourcesByAttention(
  resources: readonly Resource[],
  nowMs = Date.now(),
): Resource[] {
  // Clock ticks can re-sort retained resources. Classify each once for this
  // sort, not twice per comparison, without caching across source updates.
  const priority = new Map<Resource, number>();
  for (const resource of resources) {
    priority.set(
      resource,
      ATTENTION_SORT_PRIORITY[getStandaloneResourceStatusIndicator(resource, nowMs).variant],
    );
  }
  return [...resources].sort((left, right) => {
    const leftPriority = priority.get(left)!;
    const rightPriority = priority.get(right)!;
    if (leftPriority !== rightPriority) return leftPriority - rightPriority;
    return compareNatural(left.displayName, right.displayName);
  });
}

export function buildStandalonePageModel(resources: readonly Resource[]): StandalonePageModel {
  const machines = resources.filter(isStandaloneMachineResource);
  const vms = resources.filter(isStandaloneVirtualMachineResource);
  const availabilityChecks = resources.filter(isAgentlessAvailabilityResource);
  return {
    machines,
    vms,
    availabilityChecks,
    resources: machines,
  };
}
