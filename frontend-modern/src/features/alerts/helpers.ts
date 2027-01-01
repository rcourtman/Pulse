import type { EmailConfig } from '@/api/notifications';
import {
  toNotificationMinimumSeverity,
  type NotificationMinimumSeverity,
} from '@/utils/notificationMinimumSeverity';
import type { Resource, ResourceType } from '@/types/resource';
import type { RawOverrideConfig, HysteresisThreshold } from '@/types/alerts';
import { getResourceTypeLabel } from '@/utils/resourceTypePresentation';
import { getPreferredInfrastructureDisplayName } from '@/utils/resourceIdentity';
import {
  MAX_ALERTS_MIN,
  MAX_ALERTS_MAX,
  MAX_ALERTS_DEFAULT,
  COOLDOWN_DEFAULT_MINUTES,
  GROUPING_WINDOW_DEFAULT_MINUTES,
} from './types';
import { unwrap } from 'solid-js/store';
import type {
  QuietHoursConfig,
  CooldownConfig,
  GroupingConfig,
  UIAppriseConfig,
  UIEmailConfig,
  EscalationConfig,
} from './types';

export const clampMaxAlertsPerHour = (value?: number): number => {
  const numericValue = typeof value === 'number' ? value : Number.NaN;
  if (!Number.isFinite(numericValue)) {
    return MAX_ALERTS_MIN;
  }
  return Math.min(MAX_ALERTS_MAX, Math.max(MAX_ALERTS_MIN, numericValue));
};

export const fallbackMaxAlertsPerHour = (value?: number): number => {
  const numericValue = typeof value === 'number' ? value : Number.NaN;
  if (!Number.isFinite(numericValue) || numericValue <= 0) {
    return MAX_ALERTS_DEFAULT;
  }
  return clampMaxAlertsPerHour(numericValue);
};

export const ESCALATION_DELAY_MIN_MINUTES = 5;
export const ESCALATION_DELAY_MAX_MINUTES = 180;

export const clampEscalationDelayMinutes = (value: number, fallback: number): number => {
  const candidate = Number.isFinite(value) ? value : fallback;
  if (!Number.isFinite(candidate)) return ESCALATION_DELAY_MIN_MINUTES;
  return Math.min(ESCALATION_DELAY_MAX_MINUTES, Math.max(ESCALATION_DELAY_MIN_MINUTES, candidate));
};

export const getLocalTimezone = () => Intl.DateTimeFormat().resolvedOptions().timeZone || 'UTC';

const QUIET_HOURS_TIME_PATTERN = /^([01]\d|2[0-3]):[0-5]\d$/;

export const isValidQuietHoursTime = (value: string | null | undefined): boolean =>
  typeof value === 'string' && QUIET_HOURS_TIME_PATTERN.test(value.trim());

const hasSelectedQuietHoursDay = (days: QuietHoursConfig['days'] | undefined): boolean =>
  Boolean(days && Object.values(days).some(Boolean));

export const getQuietHoursValidationError = (quietHours: QuietHoursConfig): string | null => {
  if (!quietHours.enabled) return null;
  if (!isValidQuietHoursTime(quietHours.start) || !isValidQuietHoursTime(quietHours.end)) {
    return 'Start and end times are required for quiet hours.';
  }
  if (!hasSelectedQuietHoursDay(quietHours.days)) {
    return 'Select at least one quiet day, or disable quiet hours.';
  }
  return null;
};

export const createDefaultQuietHours = (): QuietHoursConfig => ({
  enabled: false,
  start: '22:00',
  end: '08:00',
  timezone: getLocalTimezone(),
  days: {
    monday: true,
    tuesday: true,
    wednesday: true,
    thursday: true,
    friday: true,
    saturday: false,
    sunday: false,
  },
  suppress: {
    performance: false,
    storage: false,
    offline: false,
  },
});

export const createDefaultCooldown = (): CooldownConfig => ({
  enabled: true,
  minutes: COOLDOWN_DEFAULT_MINUTES,
  maxAlerts: MAX_ALERTS_DEFAULT,
});

export const createDefaultGrouping = (): GroupingConfig => ({
  enabled: true,
  window: GROUPING_WINDOW_DEFAULT_MINUTES,
  byNode: true,
  byGuest: false,
});

export const createDefaultResolveNotifications = (): boolean => true;

export const createDefaultAppriseConfig = (): UIAppriseConfig => ({
  enabled: false,
  mode: 'cli',
  targetsText: '',
  cliPath: 'apprise',
  timeoutSeconds: 15,
  serverUrl: '',
  configKey: '',
  apiKey: '',
  apiKeyHeader: 'X-API-KEY',
  skipTlsVerify: false,
  hasApiKey: false,
  minimumSeverity: 'all',
});

export const createDefaultEmailConfig = (): UIEmailConfig => ({
  enabled: false,
  provider: '',
  server: '',
  port: 587,
  username: '',
  password: '',
  from: '',
  to: [],
  tls: false,
  startTLS: true,
  rateLimit: 60,
  tagFilter: [],
  tagFilterMode: 'all',
  minimumSeverity: 'all',
  subjectPrefix: '',
  brandName: '',
  footerNote: '',
});

export const readStringValue = (value: unknown, fallback = ''): string =>
  typeof value === 'string' ? value : fallback;

export const readBooleanValue = (value: unknown, fallback = false): boolean =>
  typeof value === 'boolean' ? value : fallback;

export const readNumberValue = (value: unknown, fallback: number): number =>
  typeof value === 'number' && Number.isFinite(value) ? value : fallback;

export const readStringArrayValue = (value: unknown): string[] =>
  Array.isArray(value) ? value.filter((entry): entry is string => typeof entry === 'string') : [];

export const normalizeNotificationMinimumSeverity = (value: unknown): NotificationMinimumSeverity =>
  toNotificationMinimumSeverity(value);

export const normalizeEmailConfigFromAPI = (
  value: Partial<EmailConfig> | null | undefined,
): UIEmailConfig => {
  const defaults = createDefaultEmailConfig();
  const server = readStringValue(value?.server, defaults.server);
  const port = readNumberValue(value?.port, defaults.port);
  const password = readStringValue(value?.password, defaults.password);
  const tls = readBooleanValue(value?.tls, defaults.tls);
  const startTLS = readBooleanValue(value?.startTLS, defaults.startTLS);

  return {
    ...defaults,
    enabled: readBooleanValue(value?.enabled, defaults.enabled),
    provider: readStringValue(value?.provider, defaults.provider),
    server,
    port,
    username: readStringValue(value?.username, defaults.username),
    password,
    hasPassword: readBooleanValue(value?.hasPassword, Boolean(password)),
    savedServer: server,
    savedPort: port,
    savedTls: tls,
    savedStartTLS: startTLS,
    from: readStringValue(value?.from, defaults.from),
    to: readStringArrayValue(value?.to),
    tls,
    startTLS,
    rateLimit: readNumberValue(value?.rateLimit, defaults.rateLimit),
    tagFilter: readStringArrayValue(value?.tagFilter),
    tagFilterMode: value?.tagFilterMode === 'any' ? 'any' : 'all',
    minimumSeverity: normalizeNotificationMinimumSeverity(value?.minimumSeverity),
    subjectPrefix: readStringValue(value?.subjectPrefix, defaults.subjectPrefix),
    brandName: readStringValue(value?.brandName, defaults.brandName),
    footerNote: readStringValue(value?.footerNote, defaults.footerNote),
  };
};

export const parseAppriseTargets = (value: string): string[] =>
  value
    .split(/\r?\n|,/)
    .map((entry) => entry.trim())
    .filter((entry, index, arr) => entry.length > 0 && arr.indexOf(entry) === index);

export const formatAppriseTargets = (targets: string[] | undefined | null): string =>
  targets && targets.length > 0 ? targets.join('\n') : '';

export const normalizeMetricDelayMap = (
  input: Record<string, Record<string, number>> | undefined | null,
): Record<string, Record<string, number>> => {
  if (!input) return {};
  const normalized: Record<string, Record<string, number>> = {};

  Object.entries(input).forEach(([rawType, metrics]) => {
    if (!metrics) return;
    const typeKey = rawType.trim().toLowerCase();
    if (!typeKey) return;

    const entries: Record<string, number> = {};
    Object.entries(metrics).forEach(([rawMetric, value]) => {
      if (typeof value !== 'number' || Number.isNaN(value) || value < 0) return;
      const metricKey = rawMetric.trim().toLowerCase();
      if (!metricKey) return;
      entries[metricKey] = Math.round(value);
    });

    if (Object.keys(entries).length > 0) {
      normalized[typeKey] = entries;
    }
  });

  return normalized;
};

export const createDefaultEscalation = (): EscalationConfig => ({
  enabled: false,
  levels: [],
  repeatCritical: false,
  repeatEvery: 30,
});

export const getTriggerValue = (
  threshold: number | boolean | HysteresisThreshold | undefined,
): number => {
  if (typeof threshold === 'number') {
    return threshold; // Legacy format
  }
  if (typeof threshold === 'boolean') {
    return 0;
  }
  if (threshold && typeof threshold === 'object' && 'trigger' in threshold) {
    return threshold.trigger; // New hysteresis format
  }
  return 0; // Default fallback
};

export const extractTriggerValues = (thresholds: RawOverrideConfig): Record<string, number> => {
  const result: Record<string, number> = {};
  Object.entries(thresholds).forEach(([key, value]) => {
    // Skip non-threshold fields
    if (
      key === 'disabled' ||
      key === 'disableConnectivity' ||
      key === 'poweredOffSeverity' ||
      key === 'note' ||
      key === 'backup' ||
      key === 'snapshot'
    )
      return;
    if (typeof value === 'string') return;
    result[key] = getTriggerValue(value as any);
  });
  return result;
};

export const DEFAULT_DELAY_SECONDS = 5;

/**
 * Maps a unified resource type to the display string used in alerts.
 * Exported for testing.
 */
export function unifiedTypeToAlertDisplayType(type: ResourceType): string {
  return getResourceTypeLabel(type) || type;
}

/**
 * Maps raw backend alert type strings to human-readable display labels.
 * Falls back to title-casing with hyphens replaced by spaces for unknown types.
 */
export function alertTypeDisplayLabel(type: string): string {
  switch (type) {
    // Standard metric types
    case 'cpu':
      return 'CPU';
    case 'memory':
      return 'Memory';
    case 'disk':
    case 'disk-usage':
      return 'Disk';
    case 'usage':
      return 'Usage';
    case 'diskRead':
      return 'Disk Read';
    case 'diskWrite':
      return 'Disk Write';
    case 'networkIn':
      return 'Network In';
    case 'networkOut':
      return 'Network Out';
    case 'network':
      return 'Network';
    case 'io':
      return 'I/O';
    case 'swap':
      return 'Swap';
    case 'load':
      return 'Load';
    case 'temperature':
    case 'disk_temperature':
    case 'diskTemperature':
      return 'Temperature';

    // Container/Docker alert types
    case 'docker-container-oom-kill':
      return 'OOM Kill';
    case 'docker-container-restart-loop':
      return 'Restart Loop';
    case 'docker-container-health':
      return 'Container Health';
    case 'docker-container-state':
      return 'Container State';
    case 'docker-container-memory-limit':
      return 'Memory Limit';
    case 'docker-container-cpu':
      return 'Container CPU';
    case 'docker-container-disk':
      return 'Container Disk';
    case 'docker-container-update':
      return 'Update Available';
    case 'docker-service-health':
      return 'Service Health';
    case 'docker-host-offline':
      return 'Host Offline';

    // What somebody asked Patrol to look out for on one resource
    case 'requested-down':
      return 'Stopped';
    case 'requested-disk':
      return 'Disk';
    case 'requested-disk-forecast':
      return 'Disk filling up';
    case 'requested-cpu':
      return 'CPU';
    case 'requested-memory':
      return 'Memory';
    case 'requested-temperature':
      return 'Temperature';
    case 'requested-app':
      return 'App';

    // Infrastructure alert types
    case 'host-offline':
      return 'Agent Not Reporting';
    case 'offline':
      return 'Offline';
    case 'powered-off':
      return 'Powered Off';
    case 'connectivity':
      return 'Connectivity';
    case 'connection-degraded':
      return 'Connection Degraded';
    case 'external-probe-unavailable':
      return 'Availability Check';
    case 'custom-sensor':
      return 'Custom Sensor';
    case 'node':
      return 'Node';

    // Pulse system alert types
    case 'deadman-monitoring-stalled':
      return 'Monitoring stalled';
    case 'deadman-delivery':
      return 'Watchdog Delivery';
    case 'deadman-interruption':
      return 'Monitoring Interruption';
    case 'deadman-state':
      return 'Watchdog State';
    case 'notification-delivery':
      return 'Notification Delivery';
    case 'backup-evaluation':
      return 'Backup Evaluation';
    case 'metrics-persistence':
      return 'Metrics Persistence';
    case 'alert-settings':
      return 'Alert Settings';

    // Storage/backup alert types
    case 'snapshot-age':
      return 'Snapshot Age';
    case 'backup-age':
      return 'Backup Age';
    case 'zfs-pool-state':
      return 'Pool State';
    case 'zfs-pool-errors':
      return 'Pool Errors';
    case 'zfs-device':
      return 'ZFS Device';
    case 'disk-health':
      return 'Disk Health';
    case 'disk-wearout':
      return 'Disk Wearout';
    case 'raid':
      return 'RAID';
    case 'storage-topology':
      return 'Storage Topology';
    case 'resource-incident':
      return 'Resource Health';

    // Other
    case 'pbs':
      return 'PBS';
    case 'message-age':
      return 'Message Age';

    default:
      // Title-case with hyphens/underscores replaced by spaces
      return type.replace(/[-_]/g, ' ').replace(/\b\w/g, (c) => c.toUpperCase());
  }
}

// Shared adapters for guest resource details used by ThresholdsTable.
export const platformData = (r: Resource): Record<string, unknown> | undefined =>
  r.platformData ? (unwrap(r.platformData) as Record<string, unknown>) : undefined;

export const guessNumericId = (value: string): number => {
  const match = value.match(/(\d+)\s*$/);
  return match ? parseInt(match[1], 10) : 0;
};

export const getAlertResourceDisplayLabel = (resource: Resource, fallback?: string): string =>
  (() => {
    // Alert threshold tables, override pickers, and incident panels are operator-facing
    // local UI. Per docs/PRIVACY.md, resource-policy redaction applies before non-local
    // model requests leave the instance — not to the operator's own browser. Use the
    // raw infrastructure display name so a Tower-policied row reads "Tower" here, the
    // same as on /infrastructure and /storage.
    const preferred = getPreferredInfrastructureDisplayName(resource);
    if (preferred && preferred !== resource.id) {
      return preferred;
    }
    return fallback || preferred || resource.id;
  })();
