/**
 * Centralized metric threshold definitions and color utilities.
 *
 * ALL metric color/threshold logic MUST live here.
 * Do NOT define threshold constants or color- functions
 * in components — import from this module instead.
 */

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
import { hasImpairedResourceSource } from '@/utils/resourceSourceHealth';
import type {
  AlertConfig,
  AlertThresholds,
  DockerThresholdConfig,
  HysteresisThreshold,
  RawOverrideConfig,
} from '@/types/alerts';
import {
  FACTORY_AGENT_DEFAULTS,
  FACTORY_DISK_TEMP_BY_TYPE,
  FACTORY_DOCKER_DEFAULTS,
  FACTORY_GUEST_DEFAULTS,
  FACTORY_KUBERNETES_DEFAULTS,
  FACTORY_NODE_DEFAULTS,
  FACTORY_PBS_DEFAULTS,
  FACTORY_STORAGE_DEFAULT,
  FACTORY_TRUENAS_DEFAULTS,
  FACTORY_VMWARE_DEFAULTS,
} from '@/utils/alertThresholdDefaults';

export type MetricType = 'cpu' | 'memory' | 'disk';
export type DisplayMetricType = MetricType | 'temperature' | 'diskTemperature' | 'usage';
export type AlertThresholdScope =
  'guest' | 'node' | 'pbs' | 'agent' | 'docker' | 'storage' | 'kubernetes' | 'truenas' | 'vmware';

export interface MetricDisplayThresholds {
  warning: number;
  critical: number;
}

export type DiskThresholdsResolver =
  | MetricDisplayThresholds
  | ((disk: Disk) => MetricDisplayThresholds | null | undefined)
  | null
  | undefined;

/** Explicit disabled-alert sentinel: renders normal/non-alerting rather than falling back to defaults. */
export const DISABLED_METRIC_THRESHOLDS: MetricDisplayThresholds = {
  warning: Number.POSITIVE_INFINITY,
  critical: Number.POSITIVE_INFINITY,
};

export const resolveDiskDisplayThresholds = (
  thresholds: DiskThresholdsResolver,
  disk?: Disk,
): MetricDisplayThresholds | null | undefined =>
  typeof thresholds === 'function' ? (disk ? thresholds(disk) : undefined) : thresholds;

export const METRIC_THRESHOLDS: Record<MetricType, MetricDisplayThresholds> = {
  cpu: { warning: 80, critical: 90 },
  memory: { warning: 75, critical: 85 },
  disk: { warning: 80, critical: 90 },
};

export type MetricSeverity = 'normal' | 'warning' | 'critical';

const DEFAULT_GENERIC_THRESHOLDS: MetricDisplayThresholds = {
  warning: 75,
  critical: 90,
};

const DEFAULT_HYSTERESIS_MARGIN = 5;

/**
 * Proxmox guest tag that lifts the guest's CPU, memory and disk alert triggers
 * to a floor, mirroring `applyRelaxedGuestThresholds` in
 * `internal/alerts/guest.go`. The alert engine reads Pulse control tags only
 * from Proxmox VMs and LXCs, so callers pass a guest's tags only for those.
 */
const PULSE_RELAXED_GUEST_TAG = 'pulse-relaxed';

const PULSE_RELAXED_GUEST_TRIGGER_FLOORS: Readonly<Record<MetricType, number>> = {
  cpu: 95,
  memory: 92,
  disk: 95,
};

// The backend fills a missing clear point with a fixed 5-point margin, not
// the configured hysteresis margin.
const RELAXED_GUEST_CLEAR_MARGIN = 5;

export const hasPulseRelaxedGuestTag = (tags?: readonly unknown[] | null): boolean =>
  (tags ?? []).some(
    (tag) => typeof tag === 'string' && tag.trim().toLowerCase() === PULSE_RELAXED_GUEST_TAG,
  );

const isRelaxedGuestMetric = (metric: DisplayMetricType): metric is MetricType =>
  metric === 'cpu' || metric === 'memory' || metric === 'disk';

/**
 * The alert trigger a pulse-relaxed guest uses for `metric`, given the
 * trigger its configuration resolves to. Unset gets the floor, a trigger
 * below the floor is raised to it, and Off (`<= 0`) stays Off (null): the
 * tag never turns on an alert the configuration switched off.
 */
export const getPulseRelaxedGuestTrigger = (
  metric: MetricType,
  configuredTrigger: number | undefined,
): number | null => {
  const floor = PULSE_RELAXED_GUEST_TRIGGER_FLOORS[metric];
  if (configuredTrigger === undefined) {
    return floor;
  }
  if (!Number.isFinite(configuredTrigger) || configuredTrigger <= 0) {
    return null;
  }
  return Math.max(configuredTrigger, floor);
};

// Applies the relaxed floor to one resolved threshold value, step for step
// with the backend: a missing clear point (or a legacy bare trigger number)
// is filled five below the configured trigger before the trigger is lifted,
// and the clear only moves when it would reach the lifted trigger.
const relaxGuestThresholdValue = (
  metric: MetricType,
  value: number | HysteresisThreshold | undefined,
): number | HysteresisThreshold | undefined => {
  if (value === undefined) {
    const floor = PULSE_RELAXED_GUEST_TRIGGER_FLOORS[metric];
    return { trigger: floor, clear: floor - RELAXED_GUEST_CLEAR_MARGIN };
  }
  const configuredTrigger = toFiniteNumber(isHysteresisThreshold(value) ? value.trigger : value);
  if (configuredTrigger === null || configuredTrigger <= 0) {
    return value;
  }
  let clear = isHysteresisThreshold(value) ? toFiniteNumber(value.clear) : null;
  if (clear === null || clear <= 0) {
    clear = configuredTrigger - RELAXED_GUEST_CLEAR_MARGIN;
  }
  const trigger = getPulseRelaxedGuestTrigger(metric, configuredTrigger) ?? configuredTrigger;
  if (clear >= trigger) {
    clear = trigger - RELAXED_GUEST_CLEAR_MARGIN;
  }
  return { trigger, clear: Math.max(0, clear) };
};

const DISPLAY_METRIC_DEFAULT_SCOPES: Record<DisplayMetricType, AlertThresholdScope> = {
  cpu: 'guest',
  memory: 'guest',
  disk: 'guest',
  temperature: 'node',
  diskTemperature: 'agent',
  usage: 'storage',
};

const SCOPE_DEFAULTS: Record<
  Exclude<AlertThresholdScope, 'storage'>,
  Partial<Record<DisplayMetricType, number>>
> = {
  guest: FACTORY_GUEST_DEFAULTS,
  node: FACTORY_NODE_DEFAULTS,
  pbs: FACTORY_PBS_DEFAULTS,
  agent: FACTORY_AGENT_DEFAULTS,
  docker: FACTORY_DOCKER_DEFAULTS,
  kubernetes: FACTORY_KUBERNETES_DEFAULTS,
  truenas: FACTORY_TRUENAS_DEFAULTS,
  vmware: FACTORY_VMWARE_DEFAULTS,
};

const toFiniteNumber = (value: unknown): number | null => {
  if (typeof value !== 'number' || !Number.isFinite(value)) {
    return null;
  }
  return value;
};

const normalizeMargin = (value: number | undefined): number => {
  const numeric = toFiniteNumber(value);
  if (numeric === null) {
    return DEFAULT_HYSTERESIS_MARGIN;
  }
  return Math.max(0, numeric);
};

const isHysteresisThreshold = (value: unknown): value is HysteresisThreshold => {
  return value !== null && typeof value === 'object' && 'trigger' in value;
};

const getScopeThresholds = (
  config: AlertConfig | null,
  scope: AlertThresholdScope,
): AlertThresholds | DockerThresholdConfig | HysteresisThreshold | undefined => {
  switch (scope) {
    case 'guest':
      return config?.guestDefaults;
    case 'node':
      return config?.nodeDefaults;
    case 'pbs':
      return config?.pbsDefaults;
    case 'agent':
      return config?.agentDefaults;
    case 'docker':
      return config?.dockerDefaults;
    case 'storage':
      return config?.storageDefault;
    case 'kubernetes':
      return config?.kubernetesDefaults;
    case 'truenas':
      return config?.truenasDefaults;
    case 'vmware':
      return config?.vmwareDefaults;
  }
};

const normalizeResourceIds = (resourceIds?: string | string[]): string[] => {
  const ids = Array.isArray(resourceIds) ? resourceIds : [resourceIds];
  const result: string[] = [];
  const seen = new Set<string>();
  ids.forEach((value) => {
    const normalized = (value || '').trim();
    if (!normalized || seen.has(normalized)) return;
    seen.add(normalized);
    result.push(normalized);
  });
  return result;
};

// Machine overrides are stored under scoped `agent:<hostID>` keys with legacy
// bare-key fallback, matching `hostThresholdOverrideNoLock` in `internal/alerts/host.go` (#7546).
const expandAgentOverrideIds = (resourceIds?: string | string[]): string[] => {
  const ids = normalizeResourceIds(resourceIds);
  const scoped = ids.map((id) => (id.startsWith('agent:') ? id : `agent:${id}`));
  return normalizeResourceIds([...scoped, ...ids]);
};

const findOverride = (
  overrides: AlertConfig['overrides'] | undefined,
  resourceIds?: string | string[],
): RawOverrideConfig | undefined => {
  if (!overrides) {
    return undefined;
  }
  for (const resourceId of normalizeResourceIds(resourceIds)) {
    const override = overrides[resourceId];
    if (override) {
      return override;
    }
  }
  return undefined;
};

const getOverrideValue = (
  override: RawOverrideConfig | undefined,
  metric: DisplayMetricType,
): number | HysteresisThreshold | undefined => {
  const value = override?.[metric];
  if (typeof value === 'number' || isHysteresisThreshold(value)) {
    return value;
  }
  if (metric === 'disk') {
    const usageValue = override?.usage;
    if (typeof usageValue === 'number' || isHysteresisThreshold(usageValue)) {
      return usageValue;
    }
  }
  return undefined;
};

const getBaseThresholdValue = (
  thresholds: AlertThresholds | DockerThresholdConfig | HysteresisThreshold | undefined,
  metric: DisplayMetricType,
): number | HysteresisThreshold | undefined => {
  if (!thresholds) {
    return undefined;
  }
  if (isHysteresisThreshold(thresholds)) {
    return metric === 'disk' || metric === 'usage' ? thresholds : undefined;
  }
  const value = (thresholds as Partial<Record<DisplayMetricType, number | HysteresisThreshold>>)[
    metric
  ];
  if (typeof value === 'number' || isHysteresisThreshold(value)) {
    return value;
  }
  return undefined;
};

const getFallbackCritical = (
  scope: AlertThresholdScope,
  metric: DisplayMetricType,
): number | undefined => {
  if (scope === 'storage') {
    return metric === 'disk' || metric === 'usage' ? FACTORY_STORAGE_DEFAULT : undefined;
  }
  return SCOPE_DEFAULTS[scope][metric];
};

const resolveThreshold = (
  value: number | HysteresisThreshold | undefined,
  fallbackCritical: number | undefined,
  margin: number,
): MetricDisplayThresholds | null => {
  if (isHysteresisThreshold(value)) {
    const critical = toFiniteNumber(value.trigger);
    if (critical === null || critical <= 0) {
      return null;
    }
    const clear = toFiniteNumber(value.clear);
    const warning =
      clear === null ? Math.max(0, critical - margin) : Math.max(0, Math.min(clear, critical));
    return { warning, critical };
  }

  const numeric = toFiniteNumber(value);
  if (numeric !== null) {
    if (numeric <= 0) {
      return null;
    }
    return {
      warning: Math.max(0, numeric - margin),
      critical: numeric,
    };
  }

  if (!fallbackCritical || fallbackCritical <= 0) {
    return null;
  }

  return {
    warning: Math.max(0, fallbackCritical - margin),
    critical: fallbackCritical,
  };
};

export const getDefaultDisplayMetricThresholds = (
  metric: DisplayMetricType,
  scope: AlertThresholdScope = DISPLAY_METRIC_DEFAULT_SCOPES[metric],
): MetricDisplayThresholds | null =>
  resolveThreshold(undefined, getFallbackCritical(scope, metric), DEFAULT_HYSTERESIS_MARGIN);

/**
 * Resolve display thresholds the way the alert engine resolves the trigger:
 * the per-resource override, then the scope default, then the factory
 * default. `guestTags` are the tags the engine reads for a guest-scope
 * resource; a `pulse-relaxed` tag lifts CPU, memory and disk to the relaxed
 * floor, so the bar turns critical where the alert would fire.
 */
export const resolveMetricDisplayThresholds = (
  config: AlertConfig | null,
  scope: AlertThresholdScope,
  metric: DisplayMetricType,
  resourceIds?: string | string[],
  guestTags?: readonly string[] | null,
): MetricDisplayThresholds | null => {
  const margin = normalizeMargin(config?.hysteresisMargin);
  const scopeThresholds = getScopeThresholds(config, scope);
  const override = findOverride(
    config?.overrides,
    scope === 'agent' ? expandAgentOverrideIds(resourceIds) : resourceIds,
  );
  const overrideValue = getOverrideValue(override, metric);
  const baseValue = getBaseThresholdValue(scopeThresholds, metric);
  let value = overrideValue ?? baseValue;
  if (scope === 'guest' && isRelaxedGuestMetric(metric) && hasPulseRelaxedGuestTag(guestTags)) {
    value = relaxGuestThresholdValue(metric, value);
  }
  return resolveThreshold(value, getFallbackCritical(scope, metric), margin);
};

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
  const machine = findOverride(config.overrides, expandAgentOverrideIds(agentId));
  const linked = findOverride(config.overrides, nodeIds);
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
    getOverrideValue(active.machine, metric) ??
    getOverrideValue(inherited, metric) ??
    getBaseThresholdValue(config!.agentDefaults, metric);
  return (
    resolveThreshold(
      value,
      getFallbackCritical('agent', metric),
      normalizeMargin(config!.hysteresisMargin),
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
  const override = findOverride(config?.overrides, overrideIds);
  if (override?.disabled) return disabledFallback;
  const val = getOverrideValue(override, 'disk');
  return val !== undefined
    ? (resolveThreshold(val, undefined, margin) ?? disabledFallback)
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
    ? (resolveThreshold(byType, undefined, margin) ?? disabledFallback)
    : undefined;
};

/** Mirrors `hostDiskUsageThresholdNoLock`: per-mount override, else `diskFillByType`, else host disk limit. */
export function resolveHostFilesystemDiskThresholds(
  config: AlertConfig | null,
  resourceIds: string | string[],
  disk: Pick<Disk, 'mountpoint' | 'device'>,
): MetricDisplayThresholds | null {
  const margin = normalizeMargin(config?.hysteresisMargin);
  const ids = normalizeResourceIds(resourceIds);
  const explicit = resolveExplicitDiskOverride(
    config,
    ids.map((id) => hostDiskOverrideResourceId(id, disk)),
    margin,
    DISABLED_METRIC_THRESHOLDS,
  );
  if (explicit !== undefined) return explicit;

  const hostThresholds = resolveMetricDisplayThresholds(config, 'agent', 'disk', ids);
  const hostOverride = findOverride(config?.overrides, expandAgentOverrideIds(ids));
  if (hostThresholds !== null && getOverrideValue(hostOverride, 'disk') === undefined) {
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
  const margin = normalizeMargin(config!.hysteresisMargin);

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
    getOverrideValue(active.machine, 'disk') ?? getOverrideValue(inherited, 'disk');
  const hostDiskResolved = resolveThreshold(
    hostDiskOverride ?? getBaseThresholdValue(config!.agentDefaults, 'disk'),
    getFallbackCritical('agent', 'disk'),
    margin,
  );
  if (hostDiskResolved === null) return disabledFallback();
  if (hostDiskOverride === undefined) {
    const byType = resolveDiskFillByType(config, disk.device, margin, disabledFallback());
    if (byType !== undefined) return byType;
  }
  return hostDiskResolved;
}

/** Mirrors `guestDiskUsageThresholdNoLock`: per-filesystem override (beating `pulse-relaxed`), else guest disk limit. */
export function resolveGuestFilesystemDiskThresholds(
  config: AlertConfig | null,
  guest: Parameters<typeof guestOverrideIdCandidates>[0],
  disk: Pick<Disk, 'mountpoint' | 'device'>,
  guestTags?: readonly string[] | null,
): MetricDisplayThresholds | null {
  const explicit = resolveExplicitDiskOverride(
    config,
    guestDiskOverrideIdCandidates(guest, disk.mountpoint, disk.device),
    normalizeMargin(config?.hysteresisMargin),
    DISABLED_METRIC_THRESHOLDS,
  );
  if (explicit !== undefined) return explicit;
  return resolveMetricDisplayThresholds(
    config,
    'guest',
    'disk',
    guestOverrideIdCandidates(guest),
    guestTags,
  );
}

const DEFAULT_BACKUP_FRESH_HOURS = 24;
const DEFAULT_BACKUP_STALE_HOURS = 72;

const positiveHours = (value: unknown): number | null => {
  const numeric = toFiniteNumber(value);
  return numeric !== null && numeric > 0 ? numeric : null;
};

export interface BackupDisplayThresholds {
  freshHours: number;
  staleHours: number;
  freshHoursFromOverride: boolean;
  staleHoursFromOverride: boolean;
}

/**
 * Resolve the age limits that colour a guest's backup the way the alert
 * engine resolves the guest's backup config (`mergeBackupOverride` in
 * `internal/alerts/backup_snapshot.go`): a positive Fresh or Stale Hours on
 * the guest's own override wins, and anything unset there inherits the
 * global Recovery default. Like the backend's normalisation of the global
 * pair, Stale Hours never ends below Fresh Hours, so a guest given a weekly
 * Fresh Hours is not reported past Stale Hours on its third day (#5915).
 * `resourceIds` are the guest's alert override keys, in lookup order.
 */
export const resolveBackupDisplayThresholds = (
  config: AlertConfig | null,
  resourceIds?: string | string[],
): BackupDisplayThresholds => {
  const defaultFresh =
    positiveHours(config?.backupDefaults?.freshHours) ?? DEFAULT_BACKUP_FRESH_HOURS;
  const defaultStale =
    positiveHours(config?.backupDefaults?.staleHours) ?? DEFAULT_BACKUP_STALE_HOURS;
  const backupOverride = findOverride(config?.overrides, resourceIds)?.backup;
  const overrideFresh = positiveHours(backupOverride?.freshHours);
  const overrideStale = positiveHours(backupOverride?.staleHours);
  const freshHours = overrideFresh ?? defaultFresh;
  return {
    freshHours,
    staleHours: Math.max(overrideStale ?? defaultStale, freshHours),
    freshHoursFromOverride: overrideFresh !== null,
    staleHoursFromOverride: overrideStale !== null,
  };
};

// The disk temperature policy for a disk type, with no host override: the
// type's diskTempByType entry, else the agent Disk Temp default. A switched-off
// Disk Temp default switches every type off.
const resolveDiskTemperatureTypePolicy = (
  config: AlertConfig | null,
  normalizedType: string,
  margin: number,
): MetricDisplayThresholds | null => {
  const baseValue = getBaseThresholdValue(config?.agentDefaults, 'diskTemperature');
  if (baseValue !== undefined && resolveThreshold(baseValue, undefined, margin) === null) {
    return null;
  }

  const byTypeFallback = normalizedType ? FACTORY_DISK_TEMP_BY_TYPE[normalizedType] : undefined;
  if (normalizedType) {
    const byType = config?.diskTempByType?.[normalizedType];
    if (isHysteresisThreshold(byType)) {
      return resolveThreshold(byType, byTypeFallback, margin);
    }
  }

  return resolveThreshold(
    baseValue,
    byTypeFallback ?? FACTORY_AGENT_DEFAULTS.diskTemperature,
    margin,
  );
};

/**
 * Resolve display thresholds for a physical disk's SMART temperature.
 * Mirrors the backend precedence: an explicit diskTemperature override on the
 * host (or inherited linked resource) wins, then the per-type map
 * (diskTempByType: nvme/sas/sata), then the global agent default. A
 * switched-off agent default switches every type off, as disk temperature
 * alerts do, and so does an override (or agent default) that switches the
 * host's alerts off. Null means disk temperature alerting is off for this
 * disk. `resourceIds` are the alert override keys of the machine whose agent
 * reports the disk, in the order the backend reads them.
 */
export const resolveDiskTemperatureDisplayThresholds = (
  config: AlertConfig | null,
  diskType: string | null | undefined,
  resourceIds?: string | string[],
): MetricDisplayThresholds | null => {
  const margin = normalizeMargin(config?.hysteresisMargin);
  const normalizedType = (diskType ?? '').trim().toLowerCase();

  const override = findOverride(config?.overrides, expandAgentOverrideIds(resourceIds));
  if (override?.disabled || config?.agentDefaults?.disabled === true) {
    return null;
  }
  const overrideValue = getOverrideValue(override, 'diskTemperature');
  if (overrideValue !== undefined) {
    return resolveThreshold(overrideValue, FACTORY_AGENT_DEFAULTS.diskTemperature, margin);
  }

  return resolveDiskTemperatureTypePolicy(config, normalizedType, margin);
};

/**
 * Resolve display thresholds for a TrueNAS disk's temperature by the tiers its
 * temperature alert resolves (backend `trueNASDiskTemperatureDefaultNoLock`
 * under `effectiveAlertPolicyNoLock`): the disk's own temperature override,
 * stored under its resource ID, then a TrueNAS-wide value saved under TrueNAS
 * Disks, then the disk temperature policy for its type. An override or a
 * TrueNAS Disks default that switches alerts off, or a value of 0 at either
 * explicit tier, means off (null). No host agent reports a TrueNAS disk, so
 * host overrides and the agent default's alert switch do not reach it; only
 * the agent Disk Temp value does, through the per-type tier.
 */
export const resolveTrueNASDiskTemperatureDisplayThresholds = (
  config: AlertConfig | null,
  diskType: string | null | undefined,
  resourceId: string | null | undefined,
): MetricDisplayThresholds | null => {
  const margin = normalizeMargin(config?.hysteresisMargin);

  const override = findOverride(config?.overrides, resourceId ?? undefined);
  if (override?.disabled || config?.truenasDiskDefaults?.disabled === true) {
    return null;
  }
  const overrideValue = getOverrideValue(override, 'temperature');
  if (overrideValue !== undefined) {
    return resolveThreshold(overrideValue, undefined, margin);
  }

  const trueNASWideValue = getBaseThresholdValue(config?.truenasDiskDefaults, 'temperature');
  if (trueNASWideValue !== undefined) {
    return resolveThreshold(trueNASWideValue, undefined, margin);
  }

  return resolveDiskTemperatureTypePolicy(config, (diskType ?? '').trim().toLowerCase(), margin);
};

const getFallbackSeverityThresholds = (metric: DisplayMetricType): MetricDisplayThresholds => {
  if (metric === 'cpu' || metric === 'memory' || metric === 'disk') {
    return METRIC_THRESHOLDS[metric];
  }
  return getDefaultDisplayMetricThresholds(metric) ?? DEFAULT_GENERIC_THRESHOLDS;
};

/** Determine severity level from a metric value and display thresholds. */
export function getMetricSeverity(
  value: number,
  metric: DisplayMetricType,
  thresholds?: MetricDisplayThresholds | null,
): MetricSeverity {
  const t = thresholds ?? getFallbackSeverityThresholds(metric);
  if (value >= t.critical) return 'critical';
  if (value >= t.warning) return 'warning';
  return 'normal';
}

// -- Tailwind background classes (progress bars) --

const BG_CLASSES: Record<MetricSeverity, string> = {
  critical: 'bg-metric-critical-bg dark:bg-metric-critical-bg',
  warning: 'bg-metric-warning-bg dark:bg-metric-warning-bg',
  normal: 'bg-metric-normal-bg dark:bg-metric-normal-bg',
};

export function getMetricColorClass(
  value: number,
  metric: DisplayMetricType,
  thresholds?: MetricDisplayThresholds | null,
): string {
  return BG_CLASSES[getMetricSeverity(value, metric, thresholds)];
}

// -- RGBA colors (canvas rendering, inline styles) --

const RGBA_COLORS: Record<MetricSeverity, string> = {
  critical: 'rgba(239, 68, 68, 0.6)',
  warning: 'rgba(234, 179, 8, 0.6)',
  normal: 'rgba(34, 197, 94, 0.6)',
};

export function getMetricColorRgba(
  value: number,
  metric: DisplayMetricType,
  thresholds?: MetricDisplayThresholds | null,
): string {
  return RGBA_COLORS[getMetricSeverity(value, metric, thresholds)];
}

// -- Text color classes (labels, percentage text) --

const TEXT_CLASSES: Record<MetricSeverity, string> = {
  critical: 'text-red-600 dark:text-red-400',
  warning: 'text-yellow-600 dark:text-yellow-400',
  normal: 'text-muted',
};

const SEVERITY_RANK: Record<MetricSeverity, number> = { normal: 0, warning: 1, critical: 2 };

/** Highest severity across measured filesystems under per-disk thresholds. */
export function getWorstDiskSeverity(
  disks: readonly Disk[],
  thresholds: DiskThresholdsResolver,
): MetricSeverity {
  let worst: MetricSeverity = 'normal';
  for (const disk of disks) {
    const percent = getFilesystemByteUsagePercent(disk);
    if (percent === null) continue;
    const severity = getMetricSeverity(
      percent,
      'disk',
      resolveDiskDisplayThresholds(thresholds, disk),
    );
    if (SEVERITY_RANK[severity] > SEVERITY_RANK[worst]) {
      worst = severity;
      if (worst === 'critical') break;
    }
  }
  return worst;
}

export const getMetricSeverityColorRgba = (severity: MetricSeverity): string =>
  RGBA_COLORS[severity];

export const getMetricSeverityTextClass = (severity: MetricSeverity): string =>
  TEXT_CLASSES[severity];

export function getMetricTextColorClass(
  value: number,
  metric: DisplayMetricType,
  thresholds?: MetricDisplayThresholds | null,
): string {
  return TEXT_CLASSES[getMetricSeverity(value, metric, thresholds)];
}
