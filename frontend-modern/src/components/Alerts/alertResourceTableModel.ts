import type { AlertIntentSignal } from '@/api/alertIntentPolicies';
import type { Resource as UnifiedResource, ResourcePolicy } from '@/types/resource';
import type { PlatformTableColumnKind } from '@/features/platformPage/columnAlignment';
import { DEFAULT_DELAY_SECONDS } from '@/features/alerts/helpers';
import {
  ALERT_RESOURCE_TABLE_OFFLINE_STATE_ORDER,
  type AlertResourceTableOfflineState,
} from '@/utils/alertResourceTablePresentation';
import { getPreferredInfrastructureDisplayName } from '@/utils/resourceIdentity';
import { getPulseRelaxedGuestTrigger, type MetricType } from '@/utils/metricThresholds';
import {
  celsiusToFahrenheit,
  fahrenheitToCelsius,
  getTemperatureSymbol,
  temperatureStore,
} from '@/utils/temperature';

const COLUMN_TOOLTIP_LOOKUP: Record<string, string> = {
  'cpu %': 'Percent CPU utilization allowed before an alert fires.',
  'memory %': 'Percent memory usage threshold for triggering alerts.',
  'disk %': 'Percent disk usage threshold for this resource.',
  'disk r mb/s': 'Maximum sustained disk read throughput before alerting.',
  'disk w mb/s': 'Maximum sustained disk write throughput before alerting.',
  'net in mb/s': 'Inbound network throughput threshold for alerts.',
  'net out mb/s': 'Outbound network throughput threshold for alerts.',
  'usage %': 'Storage capacity usage percentage that triggers an alert.',
  'temp °c': 'CPU temperature limit for node alerts.',
  'temperature °c': 'CPU temperature limit for node alerts.',
  temperature: 'CPU temperature limit for node alerts.',
  'disk temp °c': 'Individual disk temperature threshold for agents.',
  'restart count': 'Maximum container restarts within the evaluation window.',
  'restart window': 'Time window used to evaluate the restart count threshold.',
  'restart window (s)': 'Time window used to evaluate the restart count threshold.',
  'memory warn %': 'Warning threshold for container memory usage.',
  'memory critical %': 'Critical threshold for container memory usage.',
  'queue warn': 'Early warning when total mail queue exceeds this message count.',
  'queue crit': 'Critical alert requiring urgent action when queue reaches this size.',
  'deferred warn':
    'Early warning for messages stuck in deferred queue (waiting to retry delivery).',
  'deferred crit': 'Critical threshold for deferred messages indicating serious delivery problems.',
  'hold warn': 'Early warning when administratively held messages exceed this count.',
  'hold crit': 'Critical alert for held messages requiring immediate moderation attention.',
  'oldest warn (min)': 'Early warning when oldest queued message exceeds this age in minutes.',
  'oldest crit (min)': 'Critical alert when message queue age indicates delivery has stalled.',
  'spam warn': 'Early warning for spam messages accumulating in quarantine.',
  'spam crit': 'Critical spam quarantine level requiring urgent intervention.',
  'virus warn': 'Early warning for virus-positive messages in quarantine.',
  'virus crit': 'Critical virus quarantine threshold indicating potential outbreak.',
  'growth warn %': 'Early warning when quarantine growth rate exceeds this percentage.',
  'growth warn min': 'Minimum new messages required before growth percentage triggers warning.',
  'growth crit %': 'Critical quarantine growth rate requiring immediate investigation.',
  'growth crit min':
    'Minimum new messages required before growth percentage triggers critical alert.',
  'warning size (gib)': 'Total snapshot size in GiB that raises a warning.',
  'critical size (gib)': 'Total snapshot size in GiB that raises a critical alert.',
};

export const ALERT_RESOURCE_TABLE_SLIDER_METRICS = new Set([
  'cpu',
  'memory',
  'disk',
  'temperature',
  'diskTemperature',
]);

export type AlertResourceThresholdMap = Record<string, number | undefined>;

export interface AlertResourceTableResourceLike {
  id: string;
  name: string;
  displayName?: string;
  policy?: ResourcePolicy;
  aiSafeSummary?: string;
  rawName?: string;
  qualifier?: string;
  type?: string;
  thresholds?: AlertResourceThresholdMap;
  defaults?: AlertResourceThresholdMap;
  note?: string;
  [key: string]: unknown;
}

export function flattenAlertResourceTableResources<T extends AlertResourceTableResourceLike>(
  resources?: T[],
  groupedResources?: Record<string, T[]>,
): T[] {
  if (groupedResources) {
    return Object.values(groupedResources).flat();
  }
  return resources ?? [];
}

export function hasAlertResourceTableRows<T extends AlertResourceTableResourceLike>(
  resources?: T[],
  groupedResources?: Record<string, T[]>,
  globalDefaults?: AlertResourceThresholdMap,
): boolean {
  if (flattenAlertResourceTableResources(resources, groupedResources).length > 0) {
    return true;
  }
  if (groupedResources && Object.keys(groupedResources).length > 0) {
    return true;
  }
  return Boolean(globalDefaults);
}

export function getAlertResourceColumnFactoryKeys(
  columns: readonly string[],
  factoryDefaults?: AlertResourceThresholdMap,
): string[] {
  if (!factoryDefaults) return [];
  const keys: string[] = [];
  for (const column of columns) {
    const metric = normalizeAlertResourceMetricKey(column);
    if (
      metric !== 'backup' &&
      metric !== 'snapshot' &&
      Object.prototype.hasOwnProperty.call(factoryDefaults, metric) &&
      !keys.includes(metric)
    ) {
      keys.push(metric);
    }
  }
  return keys;
}

export function hasCustomAlertResourceGlobalDefaults(
  globalDefaults?: AlertResourceThresholdMap,
  factoryDefaults?: AlertResourceThresholdMap,
  columns?: readonly string[],
): boolean {
  if (!globalDefaults || !factoryDefaults) {
    return false;
  }

  const keys = columns
    ? getAlertResourceColumnFactoryKeys(columns, factoryDefaults)
    : Object.keys(factoryDefaults);

  return keys.some((key) => {
    const current = globalDefaults[key];
    const factory = factoryDefaults[key];
    return current !== undefined && !alertResourceThresholdsEquivalent(current, factory);
  });
}

/**
 * Resets only the metric keys shown in this table back to their factory
 * defaults so tables sharing an underlying defaults object (for example,
 * Machines + SMART rules, Docker Containers + Swarm/Updates, TrueNAS
 * Systems + Pools, vSphere Hosts/VMs + Datastores, or Backups/Snapshots
 * toggles) never wipe unrelated sections.
 */
export function resetAlertResourceGlobalDefaults(
  current: AlertResourceThresholdMap,
  columns: readonly string[],
  factoryDefaults: AlertResourceThresholdMap,
): AlertResourceThresholdMap {
  const next: AlertResourceThresholdMap = { ...current };
  for (const key of getAlertResourceColumnFactoryKeys(columns, factoryDefaults)) {
    next[key] = factoryDefaults[key];
  }
  return next;
}

export function normalizeAlertResourceMetricKey(column: string): string {
  const key = column.trim().toLowerCase();
  const mapped = new Map<string, string>([
    ['cpu %', 'cpu'],
    ['memory %', 'memory'],
    ['disk %', 'disk'],
    ['disk r mb/s', 'diskRead'],
    ['disk w mb/s', 'diskWrite'],
    ['net in mb/s', 'networkIn'],
    ['net out mb/s', 'networkOut'],
    ['usage %', 'usage'],
    ['temp °c', 'temperature'],
    ['temperature °c', 'temperature'],
    ['temperature', 'temperature'],
    ['restart count', 'restartCount'],
    ['restart window', 'restartWindow'],
    ['restart window (s)', 'restartWindow'],
    ['memory warn %', 'memoryWarnPct'],
    ['memory critical %', 'memoryCriticalPct'],
    ['warning size (gib)', 'warningSizeGiB'],
    ['critical size (gib)', 'criticalSizeGiB'],
    ['disk temp °c', 'diskTemperature'],
    ['disk temp', 'diskTemperature'],
    ['backup', 'backup'],
    ['snapshot', 'snapshot'],
  ]).get(key);

  if (mapped) {
    return mapped;
  }

  return key
    .replace(' %', '')
    .replace(' °c', '')
    .replace(' mb/s', '')
    .replace('disk r', 'diskRead')
    .replace('disk w', 'diskWrite')
    .replace('net in', 'networkIn')
    .replace('net out', 'networkOut');
}

export function isAlertResourceTemperatureMetric(metric: string): boolean {
  return metric === 'temperature' || metric === 'diskTemperature';
}

export function formatAlertResourceColumnLabel(column: string): string {
  const symbol = getTemperatureSymbol();
  return symbol === '°C' ? column : column.replace(/°C/g, symbol);
}

export function toTemperatureDisplayValue(celsius: number): number {
  return temperatureStore.unit() === 'fahrenheit'
    ? Math.round(celsiusToFahrenheit(celsius))
    : celsius;
}

export function getTemperatureDisplayBounds(bounds: { min: number; max: number }): {
  min: number;
  max: number;
} {
  return temperatureStore.unit() === 'fahrenheit'
    ? {
        min: Math.round(celsiusToFahrenheit(bounds.min)),
        max: Math.round(celsiusToFahrenheit(bounds.max)),
      }
    : bounds;
}

export function fromTemperatureDisplayValue(
  displayValue: number,
  celsiusBounds: { min: number; max: number },
): number {
  const celsius =
    temperatureStore.unit() === 'fahrenheit'
      ? Math.round(fahrenheitToCelsius(displayValue))
      : displayValue;
  return Math.max(celsiusBounds.min, Math.min(celsiusBounds.max, celsius));
}

export function getAlertResourceMetricBounds(metric: string): { min: number; max: number } {
  if (isAlertResourceTemperatureMetric(metric)) {
    return { min: 1, max: 150 };
  }
  if (['diskRead', 'diskWrite', 'networkIn', 'networkOut'].includes(metric)) {
    return { min: 0.01, max: 10000 };
  }
  if (['cpu', 'memory', 'disk', 'usage', 'memoryWarnPct', 'memoryCriticalPct'].includes(metric)) {
    return { min: 1, max: 100 };
  }
  if (['warningSizeGiB', 'criticalSizeGiB'].includes(metric)) {
    return { min: 0.01, max: 100000 };
  }
  if (metric === 'restartCount') {
    return { min: 1, max: 50 };
  }
  if (metric === 'restartWindow') {
    return { min: 1, max: 86400 };
  }
  return { min: 1, max: 10000 };
}

export function getAlertResourceMetricStep(metric: string): string | number {
  if (['diskRead', 'diskWrite', 'networkIn', 'networkOut'].includes(metric)) {
    return 'any';
  }
  if (['warningSizeGiB', 'criticalSizeGiB'].includes(metric)) {
    return 'any';
  }
  return 1;
}

export function getAlertResourceEnabledDefault(metric: string): number {
  if (['diskRead', 'diskWrite', 'networkIn', 'networkOut'].includes(metric)) {
    return 100;
  }
  if (metric === 'temperature') {
    return 80;
  }
  if (metric === 'diskTemperature') {
    return 55;
  }
  if (metric === 'restartCount') {
    return 3;
  }
  if (metric === 'restartWindow') {
    return 300;
  }
  if (metric === 'memoryWarnPct') {
    return 90;
  }
  if (metric === 'memoryCriticalPct') {
    return 95;
  }
  return 80;
}

export const ALERT_RESOURCE_METRIC_OFF_VALUE = -1;

/**
 * Fresh and stale hours color backup ages and raise no alert. The server reads
 * a zero there as unset and applies 24 and 72, so there is no Off to offer.
 */
export function alertResourceMetricCanBeOff(metric: string): boolean {
  return metric !== 'fresh hours' && metric !== 'stale hours';
}

/**
 * The alert engine disables a metric whenever its trigger is `<= 0`
 * (`internal/alerts/canonical_metric.go`), so every editor surface has to read
 * `0` as Off too: older builds advertised `0` as the disable value and those
 * overrides are still on disk. Editors always stage the canonical `-1`; the
 * save payload writes an Off global default as `0`, because the backend reads
 * a negative default as unset.
 */
export function isAlertResourceMetricOff(
  value: number | undefined | null,
  inheritedDefault?: number,
): boolean {
  const effectiveValue = value ?? inheritedDefault;
  return (
    typeof effectiveValue === 'number' && Number.isFinite(effectiveValue) && effectiveValue <= 0
  );
}

/**
 * Whether two thresholds alert the same way. Every value `<= 0` is Off, and a
 * global default saves Off as `0` while the editors and factory defaults use
 * `-1`, so the two compare equal.
 */
export function alertResourceThresholdsEquivalent(
  left: number | undefined,
  right: number | undefined,
): boolean {
  return left === right || (isAlertResourceMetricOff(left) && isAlertResourceMetricOff(right));
}

/**
 * Value an override editor must stage when a metric is switched back on.
 * Clearing the override (`undefined`) only re-inherits the default, so it
 * re-enables nothing when the inherited default is itself off; in that case the
 * editor has to stage an explicit enabled threshold instead.
 */
export function resolveAlertResourceMetricEnableValue(
  inheritedDefault: number | undefined,
  metric: string,
): number | undefined {
  if (inheritedDefault === undefined || isAlertResourceMetricOff(inheritedDefault)) {
    return getAlertResourceEnabledDefault(metric);
  }
  return undefined;
}

/**
 * A global default that may stay unset because another setting decides it,
 * such as TrueNAS disk temperature following Disk temperature by type. Unset,
 * the cell is empty with `label` as its placeholder and `title` explaining
 * where the value comes from. `off` says the other setting is itself off, so
 * the unset cell reads Off and switching it on has to stage `enableValue`.
 */
export interface AlertResourceGlobalDefaultFallback {
  label: string;
  title: string;
  off?: boolean;
  enableValue?: number;
}

interface AlertResourceGlobalDefaultCell {
  /** Unset and decided by the fallback. */
  follows: boolean;
  isOff: boolean;
  /** Value staged when the cell is switched back on from Off. */
  enableValue: number | undefined;
}

/**
 * State of one Global Defaults metric cell. An unset default is Off, as the
 * alert engine reads it, unless the metric has a fallback; then it reads as
 * the fallback does. Switching it on from Off returns it to unset when the
 * fallback is on, and stages an explicit value when the fallback is off,
 * since unset would still be off.
 */
export function resolveAlertResourceGlobalDefaultCell(
  metric: string,
  value: number | undefined,
  fallback: AlertResourceGlobalDefaultFallback | undefined,
): AlertResourceGlobalDefaultCell {
  const follows = value === undefined && fallback !== undefined;
  const explicitEnableValue = fallback?.enableValue ?? getAlertResourceEnabledDefault(metric);
  return {
    follows,
    isOff: follows ? Boolean(fallback?.off) : isAlertResourceMetricOff(value ?? 0),
    enableValue: fallback && !fallback.off ? undefined : explicitEnableValue,
  };
}

/** Enter closes the row's fields, so the keyboard goes back to its edit button. */
export function focusAlertResourceEditButton(resourceId: string) {
  queueMicrotask(() => {
    [...document.querySelectorAll<HTMLElement>('button[data-edit-resource]')]
      .find((button) => button.dataset.editResource === resourceId)
      ?.focus();
  });
}

export function getAlertResourceMetricDelayOverride(
  metricDelaySeconds: Record<string, number> | undefined,
  metric: string,
): number | undefined {
  const normalized = metric.trim().toLowerCase();
  const value = metricDelaySeconds?.[normalized] ?? metricDelaySeconds?.[metric];
  if (typeof value !== 'number' || !Number.isFinite(value)) {
    return undefined;
  }
  return value;
}

// Matches defaultMetricStabilityDelay in internal/alerts/metric_runtime.go: while
// a type keeps the factory delay, these readings wait five minutes instead.
const STEADY_METRIC_DELAY_SECONDS = 300;
const STEADY_METRICS = new Set(['cpu', 'memory', 'temperature', 'disktemperature']);

// Mirrors CanonicalResourceTypeKeys in internal/alerts/config/identity.go: a
// type without its own wait for a metric uses the first of these that has one.
const INHERITED_DELAY_TYPES: Record<string, string[]> = {
  agent: ['node'],
  pbs: ['node'],
  'k8s-cluster': ['node'],
  'k8s-node': ['node'],
  'k8s-deployment': ['guest'],
  pod: ['guest'],
  'truenas-system': ['agent', 'node'],
  'truenas-pool': ['storage'],
  'truenas-dataset': ['storage'],
  'truenas-disk': ['physical_disk', 'disk', 'storage'],
  'vmware-host': ['agent', 'node'],
  'vmware-vm': ['vm', 'guest'],
  'vmware-datastore': ['storage'],
  'vmware-network': ['network'],
};

/** The metric waits a resource type takes from related types, nearest first. */
export function getAlertResourceInheritedMetricDelays(
  typeKey: string,
  metricDelays: Record<string, Record<string, number>>,
): Record<string, number> {
  const related = (INHERITED_DELAY_TYPES[typeKey] ?? []).map((key) => metricDelays[key] ?? {});
  return Object.assign({}, ...related.reverse());
}

/** The delay the server applies to a metric when its field is left empty. */
export function getAlertResourceMetricDefaultDelay(
  typeDelaySeconds: number | undefined,
  metric: string,
  inheritedMetricDelays?: Record<string, number>,
): number {
  const inherited = getAlertResourceMetricDelayOverride(inheritedMetricDelays, metric);
  if (inherited !== undefined) return inherited;
  const typeDelay = typeDelaySeconds ?? DEFAULT_DELAY_SECONDS;
  return typeDelay === DEFAULT_DELAY_SECONDS && STEADY_METRICS.has(metric.trim().toLowerCase())
    ? STEADY_METRIC_DELAY_SECONDS
    : typeDelay;
}

export function getAlertResourceColumnHeaderTooltip(column: string): string | undefined {
  const normalized = column.trim().toLowerCase();
  return COLUMN_TOOLTIP_LOOKUP[column] ?? COLUMN_TOOLTIP_LOOKUP[normalized];
}

export function getAlertResourceColumnKind(column: string): PlatformTableColumnKind {
  const metric = normalizeAlertResourceMetricKey(column);
  if (metric === 'backup' || metric === 'snapshot') {
    return 'badge';
  }
  return 'numeric-value';
}

export function getAlertResourceInitialEditMetric(columns: string[], resourceType?: string) {
  return columns
    .map(normalizeAlertResourceMetricKey)
    .find(
      (metric) =>
        metric !== 'backup' &&
        metric !== 'snapshot' &&
        alertResourceSupportsMetric(resourceType, metric),
    );
}

// The alert signal a row's delay action configures: its first threshold
// metric the resource supports, else its offline state.
export function getAlertResourcePreferredIntentSignal(
  columns: readonly string[],
  resourceType: string | undefined,
): AlertIntentSignal {
  for (const metric of ['cpu', 'memory', 'disk', 'temperature'] as const) {
    if (
      columns.some((column) => normalizeAlertResourceMetricKey(column) === metric) &&
      alertResourceSupportsMetric(resourceType, metric)
    ) {
      return `metric.${metric}`;
    }
  }
  return 'state.offline';
}

// How the delay panel names a row it may not list itself, such as a machine
// disk or sensor: the row's label and, when known, its machine or node.
export function getAlertResourceIntentTargetLabel(resource: {
  name: string;
  displayName?: string;
  node?: string;
  qualifier?: string;
}): string {
  const name = resource.displayName?.trim() || resource.name;
  const label = resource.qualifier ? `${name} (${resource.qualifier})` : name;
  const node = resource.node?.trim();
  return node && node !== name ? `${label} · ${node}` : label;
}

export function alertResourceSupportsMetric(
  resourceType: string | undefined,
  metric: string,
): boolean {
  if (!resourceType) return true;
  if (
    ['node', 'agent'].includes(resourceType) &&
    ['diskRead', 'diskWrite', 'networkIn', 'networkOut'].includes(metric)
  ) {
    return false;
  }
  if (resourceType === 'pbs') {
    return ['cpu', 'memory'].includes(metric);
  }
  if (resourceType === 'storage') {
    return metric === 'usage';
  }
  if (resourceType === 'agentDisk' || resourceType === 'guestDisk') {
    return metric === 'disk';
  }
  if (resourceType === 'agentSensor') {
    return metric === 'temperature';
  }
  if (resourceType === 'kubernetesNamespace') {
    return false;
  }
  if (
    resourceType === 'kubernetesCluster' ||
    resourceType === 'kubernetesDeployment' ||
    resourceType === 'kubernetesPod'
  ) {
    return ['cpu', 'memory', 'disk', 'diskRead', 'diskWrite', 'networkIn', 'networkOut'].includes(
      metric,
    );
  }
  if (resourceType === 'kubernetesNode') {
    return ['cpu', 'memory', 'disk'].includes(metric);
  }
  if (resourceType === 'truenasSystem') {
    return [
      'cpu',
      'memory',
      'disk',
      'diskRead',
      'diskWrite',
      'networkIn',
      'networkOut',
      'temperature',
    ].includes(metric);
  }
  if (resourceType === 'truenasPool' || resourceType === 'truenasDataset') {
    return metric === 'usage';
  }
  if (resourceType === 'truenasDisk') {
    return metric === 'temperature';
  }
  if (resourceType === 'vmwareHost') {
    return ['cpu', 'memory', 'diskRead', 'diskWrite', 'networkIn', 'networkOut'].includes(metric);
  }
  if (resourceType === 'vmwareVm') {
    return ['cpu', 'memory', 'disk', 'diskRead', 'diskWrite', 'networkIn', 'networkOut'].includes(
      metric,
    );
  }
  if (resourceType === 'vmwareDatastore') {
    return metric === 'usage';
  }
  if (resourceType === 'vmwareNetwork') {
    return false;
  }
  // A per-resource override stores only the metrics in the backend's
  // ThresholdConfig. Restart and memory-limit rules exist only as Docker
  // defaults, and PMG thresholds only as PMG defaults, so the backend dropped
  // per-container and per-server edits of them on save.
  if (resourceType === 'dockerContainer') {
    return ['cpu', 'memory'].includes(metric);
  }
  if (resourceType === 'pmg') {
    return false;
  }
  return true;
}

/** The row's name alone, for the name cell where any qualifier sits beside it. */
export function getAlertResourceName(resource: AlertResourceTableResourceLike): string {
  // Operator-local /alerts table; redaction is a transmission-boundary policy
  // (docs/PRIVACY.md). Use the raw infra display name to match /infrastructure.
  return getPreferredInfrastructureDisplayName(resource as unknown as UnifiedResource);
}

/** The row in words, for controls and dialogs where nothing sits beside the name. */
export function getAlertResourceLabel(resource: AlertResourceTableResourceLike): string {
  const name = getAlertResourceName(resource);
  return resource.qualifier ? `${name} (${resource.qualifier})` : name;
}

function parseAlertMetricNumber(value: unknown): number | undefined {
  if (value === undefined || value === null) return undefined;
  if (typeof value === 'number') return value;
  const parsed = Number(value);
  return Number.isFinite(parsed) ? parsed : undefined;
}

export function getAlertResourceMetricDisplayValue(
  resource: AlertResourceTableResourceLike,
  metric: string,
  editingThresholds?: AlertResourceThresholdMap,
  isEditing = false,
): number {
  const extract = (source: Record<string, unknown> | undefined) =>
    parseAlertMetricNumber(source?.[metric]);
  return (
    extract(isEditing ? editingThresholds : resource.thresholds) ?? extract(resource.defaults) ?? 0
  );
}

const RELAXED_TRIGGER_METRIC_LABELS: Record<MetricType, string> = {
  cpu: 'CPU',
  memory: 'Memory',
  disk: 'Disk',
};

export interface AlertResourceRelaxedTriggerSummary {
  /** Raised thresholds in metric order, e.g. "CPU 95%". */
  raised: string[];
  title: string;
}

/**
 * The alert thresholds a guest's pulse-relaxed tag raises above the values
 * its row shows, as the alert engine applies them, or null when the tag
 * raises none. Reads the values being edited, so the line follows an edit
 * before it is saved.
 */
export function getAlertResourceRelaxedTriggerSummary(
  resource: AlertResourceTableResourceLike,
  editingThresholds?: AlertResourceThresholdMap,
  isEditing = false,
): AlertResourceRelaxedTriggerSummary | null {
  if (resource.pulseRelaxed !== true || resource.disabled === true) {
    return null;
  }
  const rowThresholds = isEditing ? editingThresholds : resource.thresholds;
  const raised = (['cpu', 'memory', 'disk'] as const).flatMap((metric) => {
    const configured =
      parseAlertMetricNumber(rowThresholds?.[metric]) ??
      parseAlertMetricNumber(resource.defaults?.[metric]);
    const trigger = getPulseRelaxedGuestTrigger(metric, configured);
    if (trigger === null || (configured !== undefined && trigger <= configured)) {
      return [];
    }
    return [`${RELAXED_TRIGGER_METRIC_LABELS[metric]} ${trigger}%`];
  });
  if (raised.length === 0) {
    return null;
  }
  return {
    raised,
    title:
      'This guest is tagged pulse-relaxed in Proxmox, which raises these alert thresholds ' +
      'above the values in this row. Remove the tag in Proxmox to alert at the row values.',
  };
}

export function isAlertResourceMetricOverridden(
  resource: AlertResourceTableResourceLike,
  metric: string,
): boolean {
  return resource.thresholds?.[metric] !== undefined && resource.thresholds?.[metric] !== null;
}

export function buildAlertResourceEditPayload(resource: AlertResourceTableResourceLike) {
  return {
    thresholds: resource.thresholds ? { ...resource.thresholds } : {},
    defaults: resource.defaults ? { ...resource.defaults } : {},
    note: typeof resource.note === 'string' ? resource.note : undefined,
  };
}

export function isAlertResourceDelayMetric(metric: string): boolean {
  return metric !== 'backup' && metric !== 'snapshot';
}

export function parseAlertResourceDelayInput(
  raw: string,
  defaultDelay: number,
): { valid: boolean; value: number | null } {
  const trimmed = raw.trim();
  if (trimmed === '') return { valid: true, value: null };
  if (!/^\d+$/.test(trimmed)) return { valid: false, value: null };
  const parsed = Number.parseInt(trimmed, 10);
  return { valid: true, value: parsed === defaultDelay ? null : parsed };
}

export function nextAlertResourceOfflineState(
  state: AlertResourceTableOfflineState,
): AlertResourceTableOfflineState {
  const idx = ALERT_RESOURCE_TABLE_OFFLINE_STATE_ORDER.indexOf(state);
  return ALERT_RESOURCE_TABLE_OFFLINE_STATE_ORDER[
    (idx + 1) % ALERT_RESOURCE_TABLE_OFFLINE_STATE_ORDER.length
  ];
}

export function resolveAlertResourceGlobalOfflineState(
  defaultDisabled: boolean,
  defaultSeverity?: 'warning' | 'critical',
): AlertResourceTableOfflineState {
  if (defaultDisabled) return 'off';
  return defaultSeverity === 'critical' ? 'critical' : 'warning';
}

// A linked node supplies Offline only until the Machine has a policy of
// its own. Keep that fallback out of Custom badges and saved thresholds.
export function isRowOfflineDisabled(resource: {
  disableConnectivity?: boolean;
  linkedNodeOfflineDisabled?: boolean;
  hasOverride?: boolean;
}) {
  return Boolean(
    resource.disableConnectivity || (!resource.hasOverride && resource.linkedNodeOfflineDisabled),
  );
}

export function resolveAlertResourceRowOfflineState(
  resource: {
    disableConnectivity?: boolean;
    poweredOffSeverity?: 'warning' | 'critical';
  },
  defaultDisabled: boolean,
  defaultSeverity?: 'warning' | 'critical',
): AlertResourceTableOfflineState {
  if (resource.disableConnectivity) return 'off';
  if (resource.poweredOffSeverity) return resource.poweredOffSeverity;
  return resolveAlertResourceGlobalOfflineState(defaultDisabled, defaultSeverity);
}

/** The value a metric cell shows, which its accessible name repeats. */
export function formatAlertResourceMetricValueText(
  metric: string,
  value: number,
  formatMetricValue: (metric: string, value: number | undefined) => string,
): string {
  return value <= 0 ? 'Off' : formatMetricValue(metric, value);
}
