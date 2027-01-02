/**
 * Centralized metric threshold definitions and color utilities.
 *
 * ALL metric color/threshold logic MUST live here.
 * Do NOT define threshold constants or color- functions
 * in components — import from this module instead.
 */

import { agentSensorResourceId } from '@/features/alerts/agentSensorIdentity';
import type { Disk } from '@/types/api';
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

export const toFiniteNumber = (value: unknown): number | null => {
  if (typeof value !== 'number' || !Number.isFinite(value)) {
    return null;
  }
  return value;
};

export const normalizeThresholdMargin = (value: number | undefined): number => {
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

export const normalizeResourceIds = (resourceIds?: string | string[]): string[] => {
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
export const expandAgentOverrideIds = (resourceIds?: string | string[]): string[] => {
  const ids = normalizeResourceIds(resourceIds);
  const scoped = ids.map((id) => (id.startsWith('agent:') ? id : `agent:${id}`));
  return normalizeResourceIds([...scoped, ...ids]);
};

export const findMetricOverride = (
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

export const getOverrideMetricValue = (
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

export const getBaseMetricThresholdValue = (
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

export const getScopeFallbackCritical = (
  scope: AlertThresholdScope,
  metric: DisplayMetricType,
): number | undefined => {
  if (scope === 'storage') {
    return metric === 'disk' || metric === 'usage' ? FACTORY_STORAGE_DEFAULT : undefined;
  }
  return SCOPE_DEFAULTS[scope][metric];
};

export const resolveThresholdValue = (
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
  resolveThresholdValue(
    undefined,
    getScopeFallbackCritical(scope, metric),
    DEFAULT_HYSTERESIS_MARGIN,
  );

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
  const margin = normalizeThresholdMargin(config?.hysteresisMargin);
  const scopeThresholds = getScopeThresholds(config, scope);
  const override = findMetricOverride(
    config?.overrides,
    scope === 'agent' ? expandAgentOverrideIds(resourceIds) : resourceIds,
  );
  const overrideValue = getOverrideMetricValue(override, metric);
  const baseValue = getBaseMetricThresholdValue(scopeThresholds, metric);
  let value = overrideValue ?? baseValue;
  if (scope === 'guest' && isRelaxedGuestMetric(metric) && hasPulseRelaxedGuestTag(guestTags)) {
    value = relaxGuestThresholdValue(metric, value);
  }
  return resolveThresholdValue(value, getScopeFallbackCritical(scope, metric), margin);
};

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
  /** Someone left this guest out of Recovery Coverage on purpose. */
  excludedFromCoverage?: boolean;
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
  const backupOverride = findMetricOverride(config?.overrides, resourceIds)?.backup;
  const overrideFresh = positiveHours(backupOverride?.freshHours);
  const overrideStale = positiveHours(backupOverride?.staleHours);
  const freshHours = overrideFresh ?? defaultFresh;
  return {
    freshHours,
    staleHours: Math.max(overrideStale ?? defaultStale, freshHours),
    freshHoursFromOverride: overrideFresh !== null,
    staleHoursFromOverride: overrideStale !== null,
    ...(backupOverride?.excludeFromCoverage ? { excludedFromCoverage: true } : {}),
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
  const baseValue = getBaseMetricThresholdValue(config?.agentDefaults, 'diskTemperature');
  if (baseValue !== undefined && resolveThresholdValue(baseValue, undefined, margin) === null) {
    return null;
  }

  const byTypeFallback = normalizedType ? FACTORY_DISK_TEMP_BY_TYPE[normalizedType] : undefined;
  if (normalizedType) {
    const byType = config?.diskTempByType?.[normalizedType];
    if (isHysteresisThreshold(byType)) {
      return resolveThresholdValue(byType, byTypeFallback, margin);
    }
  }

  return resolveThresholdValue(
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
  if (config?.disableAllAgents === true || config?.agentDefaults?.disabled === true) {
    return null;
  }
  const margin = normalizeThresholdMargin(config?.hysteresisMargin);
  const normalizedType = (diskType ?? '').trim().toLowerCase();

  const override = findMetricOverride(config?.overrides, expandAgentOverrideIds(resourceIds));
  if (override?.disabled) {
    return null;
  }
  const overrideValue = getOverrideMetricValue(override, 'diskTemperature');
  if (overrideValue !== undefined) {
    return resolveThresholdValue(overrideValue, FACTORY_AGENT_DEFAULTS.diskTemperature, margin);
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
export type TrueNASPhysicalDiskCandidate = {
  id: string;
  platformType?: string | null;
  sources?: string[];
  platformScopes?: string[];
  sourceStatus?: Record<string, unknown>;
  truenas?: unknown;
  platformData?: Record<string, unknown>;
  physicalDisk?: { diskType?: string | null };
};

const hasTrueNASSourceEntry = (value: unknown): boolean =>
  Array.isArray(value)
    ? value.some((item) => typeof item === 'string' && item.trim().toLowerCase() === 'truenas')
    : Boolean(
        value &&
        typeof value === 'object' &&
        Object.keys(value).some((key) => key.trim().toLowerCase() === 'truenas'),
      );

/** Mirrors backend `unifiedAlertResourceType` for `truenas-disk` resources. */
export const isTrueNASPhysicalDiskResource = (disk: TrueNASPhysicalDiskCandidate): boolean => {
  const platformData = disk.platformData as
    | { truenas?: unknown; sources?: unknown; platformScopes?: unknown; sourceStatus?: unknown }
    | undefined;
  return (
    disk.truenas != null ||
    platformData?.truenas != null ||
    (disk.platformType ?? '').trim().toLowerCase() === 'truenas' ||
    hasTrueNASSourceEntry(disk.sources) ||
    hasTrueNASSourceEntry(disk.sourceStatus) ||
    hasTrueNASSourceEntry(disk.platformScopes) ||
    hasTrueNASSourceEntry(platformData?.sources) ||
    hasTrueNASSourceEntry(platformData?.platformScopes) ||
    hasTrueNASSourceEntry(platformData?.sourceStatus)
  );
};

export const resolveTrueNASDiskTemperatureDisplayThresholds = (
  config: AlertConfig | null,
  diskType: string | null | undefined,
  resourceId: string | null | undefined,
): MetricDisplayThresholds | null => {
  if (config?.disableAllTrueNAS === true || config?.truenasDiskDefaults?.disabled === true) {
    return null;
  }
  const margin = normalizeThresholdMargin(config?.hysteresisMargin);

  const override = findMetricOverride(config?.overrides, resourceId ?? undefined);
  if (override?.disabled) {
    return null;
  }
  const overrideValue = getOverrideMetricValue(override, 'temperature');
  if (overrideValue !== undefined) {
    return resolveThresholdValue(overrideValue, undefined, margin);
  }

  const trueNASWideValue = getBaseMetricThresholdValue(config?.truenasDiskDefaults, 'temperature');
  if (trueNASWideValue !== undefined) {
    return resolveThresholdValue(trueNASWideValue, undefined, margin);
  }

  return resolveDiskTemperatureTypePolicy(config, (diskType ?? '').trim().toLowerCase(), margin);
};

// A native host sensor alerts only on its own override ("agent:<host>/sensor:<hex>")
// while the host itself is evaluated, matching `CheckHost` + `hostNativeSensorThresholdNoLock`.
export const resolveAgentSensorTemperatureThresholds = (
  config: AlertConfig | null,
  hostId: string | null | undefined,
  sensorId: string | null | undefined,
): MetricDisplayThresholds | null => {
  const host = (hostId ?? '').trim().replace(/^agent:/, '');
  const sensor = (sensorId ?? '').trim();
  if (
    !host ||
    !sensor ||
    config?.disableAllAgents === true ||
    config?.agentDefaults?.disabled === true ||
    findMetricOverride(config?.overrides, expandAgentOverrideIds(host))?.disabled
  ) {
    return null;
  }
  const override = config?.overrides?.[agentSensorResourceId(host, sensor)];
  if (!override || override.disabled) return null;
  return resolveThresholdValue(
    getOverrideMetricValue(override, 'temperature'),
    undefined,
    normalizeThresholdMargin(config?.hysteresisMargin),
  );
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
