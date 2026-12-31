/**
 * Resource-aware and per-filesystem metric display threshold resolvers.
 *
 * Kept separate from `@/utils/metricThresholds` so route/drawer-only disk and
 * linked-node resolution (and guest override identity) stay out of the eager
 * `index` startup bundle.
 */

import type { AlertConfig } from '@/types/alerts';
import type { Disk } from '@/types/api';
import type { Resource } from '@/types/resource';
import {
  guestDiskOverrideIdCandidates,
  guestOverrideIdCandidates,
} from '@/features/alerts/guestOverrideIdentity';
import {
  getActionableAgentIdFromResource,
  hasPulseAgentSourceEvidence,
} from '@/utils/agentResources';
import { getFilesystemByteUsagePercent } from '@/utils/filesystemByteUsage';
import {
  DISABLED_METRIC_THRESHOLDS,
  expandAgentOverrideIds,
  findMetricOverride,
  getBaseMetricThresholdValue,
  getOverrideMetricValue,
  getScopeFallbackCritical,
  normalizeResourceIds,
  normalizeThresholdMargin,
  resolveMetricDisplayThresholds,
  resolveThresholdValue,
  toFiniteNumber,
  type MetricDisplayThresholds,
  type MetricType,
} from '@/utils/metricThresholds';
import { hasImpairedResourceSource } from '@/utils/resourceSourceHealth';

const findAgentSummaryDisk = (node: Resource): Disk | undefined => {
  const disks = node.agent?.disks?.filter((d) => (toFiniteNumber(d.total) ?? 0) > 0);
  return disks?.find((d) => d.mountpoint?.trim() === '/') ?? disks?.[0];
};

const getActiveProxmoxLinkedAgent = (config: AlertConfig | null, node: Resource) => {
  const agentId = hasPulseAgentSourceEvidence(node) && getActionableAgentIdFromResource(node);
  const nodeIds = [node.proxmox?.sourceId ?? '', node.id];
  if (
    !agentId ||
    !config ||
    config.disableAllAgents ||
    config.agentDefaults?.disabled ||
    node.agent?.stale ||
    hasImpairedResourceSource(node, 'agent')
  ) {
    return null;
  }
  const machine = findMetricOverride(config.overrides, expandAgentOverrideIds(agentId));
  const linked = findMetricOverride(config.overrides, nodeIds);
  if (machine?.disabled || (!machine && linked?.disabled)) return null;
  return { agentId, nodeIds, machine, linked };
};

// CheckNode hands CPU, memory and disk to CheckHost independently. Use the
// node's own policy when the agent no longer evaluates this metric.
export function resolveProxmoxUsageThresholds(
  config: AlertConfig | null,
  node: Resource,
  metric: MetricType,
  resourceIds: string[],
): MetricDisplayThresholds | null {
  const agentId = hasPulseAgentSourceEvidence(node) && getActionableAgentIdFromResource(node);
  if (!agentId) return resolveMetricDisplayThresholds(config, 'node', metric, resourceIds);

  // Keep Machine aliases out of the node fallback, even when the agent is off.
  const nodeIds = [node.proxmox?.sourceId ?? '', node.id];
  const nodeLimit = () => resolveMetricDisplayThresholds(config, 'node', metric, nodeIds);
  const active = getActiveProxmoxLinkedAgent(config, node);
  const observation = node.memory?.observation;
  if (
    !active ||
    (metric === 'memory' &&
      observation &&
      (observation.state !== 'current' || observation.source !== 'agent')) ||
    (metric === 'disk' &&
      (() => {
        const summary = findAgentSummaryDisk(node);
        return summary === undefined || getFilesystemByteUsagePercent(summary) === null;
      })())
  )
    return nodeLimit();

  // Match hostThresholdOverrideNoLock: the scoped (or legacy bare) Machine
  // row wins. Absent CPU/memory inherit the linked node; disk does not mix.
  const inherited =
    active.linked?.disabled || (metric === 'disk' && active.machine) ? undefined : active.linked;
  const value =
    getOverrideMetricValue(active.machine, metric) ??
    getOverrideMetricValue(inherited, metric) ??
    getBaseMetricThresholdValue(config!.agentDefaults, metric);
  return (
    resolveThresholdValue(
      value,
      getScopeFallbackCritical('agent', metric),
      normalizeThresholdMargin(config!.hysteresisMargin),
    ) ?? nodeLimit()
  );
}

/** Matches `hostDiskResourceID` in `internal/alerts/host.go`. */
export const hostDiskOverrideResourceId = (
  hostId: string,
  disk: Pick<Disk, 'mountpoint' | 'device'>,
): string => {
  const trimmed = hostId.trim();
  const bare = trimmed.startsWith('agent:') ? trimmed.slice('agent:'.length) : trimmed;
  const label = (disk.mountpoint?.trim() || disk.device?.trim() || 'disk')
    .toLowerCase()
    .replace(/[^a-z0-9]+/g, '-')
    .replace(/^-|-$/g, '');
  return `agent:${bare}/disk:${label || 'unknown'}`;
};

const resolveExplicitDiskOverride = (
  config: AlertConfig | null,
  overrideIds: string[],
  margin: number,
  disabledFallback: MetricDisplayThresholds | null,
): MetricDisplayThresholds | null | undefined => {
  const override = findMetricOverride(config?.overrides, overrideIds);
  if (override?.disabled) return disabledFallback;
  const val = getOverrideMetricValue(override, 'disk');
  return val !== undefined
    ? (resolveThresholdValue(val, undefined, margin) ?? disabledFallback)
    : undefined;
};

const resolveDiskFillByType = (
  config: AlertConfig | null,
  device: string | undefined,
  margin: number,
  disabledFallback: MetricDisplayThresholds | null,
): MetricDisplayThresholds | null | undefined => {
  const byType = (device ?? '').toLowerCase().includes('nvme')
    ? config?.diskFillByType?.nvme
    : undefined;
  return byType !== undefined
    ? (resolveThresholdValue(byType, undefined, margin) ?? disabledFallback)
    : undefined;
};

/** Mirrors `CheckHost` + `hostDiskUsageThresholdNoLock`: host disablement, else per-mount override, else `diskFillByType`, else host disk limit. */
export function resolveHostFilesystemDiskThresholds(
  config: AlertConfig | null,
  resourceIds: string | string[],
  disk: Pick<Disk, 'mountpoint' | 'device'>,
): MetricDisplayThresholds | null {
  const ids = normalizeResourceIds(resourceIds);
  const hostOverride = findMetricOverride(config?.overrides, expandAgentOverrideIds(ids));
  if (config?.disableAllAgents || config?.agentDefaults?.disabled || hostOverride?.disabled) {
    return DISABLED_METRIC_THRESHOLDS;
  }
  const margin = normalizeThresholdMargin(config?.hysteresisMargin);
  const explicit = resolveExplicitDiskOverride(
    config,
    ids.map((id) => hostDiskOverrideResourceId(id, disk)),
    margin,
    DISABLED_METRIC_THRESHOLDS,
  );
  if (explicit !== undefined) return explicit;

  const hostThresholds = resolveMetricDisplayThresholds(config, 'agent', 'disk', ids);
  if (hostThresholds !== null && getOverrideMetricValue(hostOverride, 'disk') === undefined) {
    const byType = resolveDiskFillByType(config, disk.device, margin, DISABLED_METRIC_THRESHOLDS);
    if (byType !== undefined) return byType;
  }
  return hostThresholds;
}

/** Mirrors `CheckHost` + `CheckNode` summary-disk handoff for one filesystem on a Proxmox node. */
export function resolveProxmoxFilesystemDiskThresholds(
  config: AlertConfig | null,
  node: Resource,
  resourceIds: string[],
  disk: Pick<Disk, 'mountpoint' | 'device'>,
): MetricDisplayThresholds | null {
  const nodeIds = [node.proxmox?.sourceId ?? '', node.id];
  const nodeLimit = () => resolveMetricDisplayThresholds(config, 'node', 'disk', nodeIds);
  const active = getActiveProxmoxLinkedAgent(config, node);
  if (!active || !node.agent?.disks?.length) return nodeLimit();

  const summary = findAgentSummaryDisk(node);
  const isSummary = summary
    ? hostDiskOverrideResourceId(active.agentId, summary) ===
      hostDiskOverrideResourceId(active.agentId, disk)
    : disk.mountpoint?.trim() === '/';
  if (isSummary && (!summary || getFilesystemByteUsagePercent(summary) === null)) {
    return nodeLimit();
  }
  const disabledFallback = () => (isSummary ? nodeLimit() : DISABLED_METRIC_THRESHOLDS);
  const margin = normalizeThresholdMargin(config!.hysteresisMargin);

  const explicit = resolveExplicitDiskOverride(
    config,
    normalizeResourceIds([active.agentId, ...resourceIds]).map((id) =>
      hostDiskOverrideResourceId(id, disk),
    ),
    margin,
    disabledFallback(),
  );
  if (explicit !== undefined) return explicit;

  const inherited = active.linked?.disabled || active.machine ? undefined : active.linked;
  const hostDiskOverride =
    getOverrideMetricValue(active.machine, 'disk') ?? getOverrideMetricValue(inherited, 'disk');
  const hostDiskResolved = resolveThresholdValue(
    hostDiskOverride ?? getBaseMetricThresholdValue(config!.agentDefaults, 'disk'),
    getScopeFallbackCritical('agent', 'disk'),
    margin,
  );
  if (hostDiskResolved === null) return disabledFallback();
  if (hostDiskOverride === undefined) {
    const byType = resolveDiskFillByType(config, disk.device, margin, disabledFallback());
    if (byType !== undefined) return byType;
  }
  return hostDiskResolved;
}

/** Mirrors `CheckGuest` + `guestDiskUsageThresholdNoLock`: guest disablement, else per-filesystem override (beating `pulse-relaxed`), else guest disk limit. */
export function resolveGuestFilesystemDiskThresholds(
  config: AlertConfig | null,
  guest: Parameters<typeof guestOverrideIdCandidates>[0],
  disk: Pick<Disk, 'mountpoint' | 'device'>,
  guestTags?: readonly string[] | null,
): MetricDisplayThresholds | null {
  const guestIds = guestOverrideIdCandidates(guest);
  const guestOverride = findMetricOverride(config?.overrides, guestIds);
  if (config?.disableAllGuests || config?.guestDefaults?.disabled || guestOverride?.disabled) {
    return DISABLED_METRIC_THRESHOLDS;
  }
  const explicit = resolveExplicitDiskOverride(
    config,
    guestDiskOverrideIdCandidates(guest, disk.mountpoint, disk.device),
    normalizeThresholdMargin(config?.hysteresisMargin),
    DISABLED_METRIC_THRESHOLDS,
  );
  if (explicit !== undefined) return explicit;
  return resolveMetricDisplayThresholds(config, 'guest', 'disk', guestIds, guestTags);
}
