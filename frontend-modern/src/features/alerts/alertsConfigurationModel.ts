import { isFeatureAvailable } from '@/utils/featureReleases';
import type {
  AlertConfig,
  BackupAlertConfig,
  HysteresisThreshold,
  SnapshotAlertConfig,
} from '@/types/alerts';
import {
  FACTORY_AGENT_DEFAULTS,
  FACTORY_BACKUP_DEFAULTS,
  FACTORY_DISK_TEMP_BY_TYPE,
  FACTORY_DOCKER_DEFAULTS,
  FACTORY_DOCKER_STATE_DISABLE_CONNECTIVITY,
  FACTORY_DOCKER_STATE_SEVERITY,
  FACTORY_GUEST_DEFAULTS,
  FACTORY_KUBERNETES_DEFAULTS,
  FACTORY_NODE_DEFAULTS,
  FACTORY_PBS_DEFAULTS,
  FACTORY_SNAPSHOT_DEFAULTS,
  FACTORY_STORAGE_DEFAULT,
  FACTORY_TRUENAS_DEFAULTS,
  FACTORY_TRUENAS_DISK_DEFAULTS,
  FACTORY_VMWARE_DEFAULTS,
} from '@/utils/alertThresholdDefaults';

import {
  clampMaxAlertsPerHour,
  createDefaultCooldown,
  createDefaultEscalation,
  createDefaultGrouping,
  createDefaultQuietHours,
  createDefaultResolveNotifications,
  DEFAULT_DELAY_SECONDS,
  fallbackMaxAlertsPerHour,
  getQuietHoursValidationError,
  getTriggerValue,
  normalizeMetricDelayMap,
} from './helpers';
import {
  getBackupFreshStaleValidationError,
  getDockerMemoryLimitValidationError,
  getPMGThresholdValidationIssues,
  getSMARTBelowPairValidationError,
  getWarningCriticalPairValidationError,
} from './thresholds/helpers';
import { getGuestBackupFreshnessOverrideValidationError } from './thresholds/guestBackupFreshnessModel';
import type {
  CooldownConfig,
  EscalationConfig,
  EscalationNotifyTarget,
  GroupingConfig,
  NotificationDeliveryTarget,
  QuietHoursConfig,
} from './types';
import { GROUPING_WINDOW_DEFAULT_SECONDS, clampCooldownMinutes } from './types';

export {
  FACTORY_AGENT_DEFAULTS,
  FACTORY_BACKUP_DEFAULTS,
  FACTORY_DISK_TEMP_BY_TYPE,
  FACTORY_DOCKER_DEFAULTS,
  FACTORY_DOCKER_STATE_DISABLE_CONNECTIVITY,
  FACTORY_DOCKER_STATE_SEVERITY,
  FACTORY_GUEST_DEFAULTS,
  FACTORY_KUBERNETES_DEFAULTS,
  FACTORY_NODE_DEFAULTS,
  FACTORY_PBS_DEFAULTS,
  FACTORY_SNAPSHOT_DEFAULTS,
  FACTORY_STORAGE_DEFAULT,
  FACTORY_TRUENAS_DEFAULTS,
  FACTORY_TRUENAS_DISK_DEFAULTS,
  FACTORY_VMWARE_DEFAULTS,
} from '@/utils/alertThresholdDefaults';

const TIME_THRESHOLD_KEYS = [
  'guest',
  'node',
  'storage',
  'pbs',
  'agent',
  'k8s-cluster',
  'k8s-node',
  'k8s-deployment',
  'k8s-namespace',
  'pod',
  'truenas-system',
  'truenas-pool',
  'truenas-dataset',
  'truenas-disk',
  'vmware-host',
  'vmware-vm',
  'vmware-datastore',
  'vmware-network',
] as const;

type TimeThresholdKey = (typeof TIME_THRESHOLD_KEYS)[number];

const DISABLE_ALL_KEYS = [
  'disableAllNodes',
  'disableAllGuests',
  'disableAllAgents',
  'disableAllStorage',
  'disableAllPBS',
  'disableAllPMG',
  'disableAllDockerHosts',
  'disableAllDockerServices',
  'disableAllDockerContainers',
  'disableAllKubernetes',
  'disableAllTrueNAS',
  'disableAllVMware',
  'disableAllNodesOffline',
  'disableAllGuestsOffline',
  'disableAllAgentsOffline',
  'disableAllPBSOffline',
  'disableAllPMGOffline',
  'disableAllDockerHostsOffline',
] as const;

type DisableAllKey = (typeof DISABLE_ALL_KEYS)[number];

const FACTORY_PMG_THRESHOLDS = {
  queueTotalWarning: 500,
  queueTotalCritical: 1000,
  oldestMessageWarnMins: 30,
  oldestMessageCritMins: 60,
  deferredQueueWarn: 200,
  deferredQueueCritical: 500,
  holdQueueWarn: 100,
  holdQueueCritical: 300,
  quarantineSpamWarn: 2000,
  quarantineSpamCritical: 5000,
  quarantineVirusWarn: 2000,
  quarantineVirusCritical: 5000,
  quarantineGrowthWarnPct: 25,
  quarantineGrowthWarnMin: 250,
  quarantineGrowthCritPct: 50,
  quarantineGrowthCritMin: 500,
};

const QUIET_HOUR_WEEKDAYS = [
  'sunday',
  'monday',
  'tuesday',
  'wednesday',
  'thursday',
  'friday',
  'saturday',
] as const;

// Editors expose triggers only. Keep their paired recovery levels from the
// last successful load or save, not from an earlier version of the draft.
export function savedThresholds(config: Omit<AlertConfig, 'enabled'>) {
  return {
    guestDefaults: config.guestDefaults,
    nodeDefaults: config.nodeDefaults,
    agentDefaults: config.agentDefaults,
    dockerDefaults: config.dockerDefaults,
    pbsDefaults: config.pbsDefaults,
    kubernetesDefaults: config.kubernetesDefaults,
    truenasDefaults: config.truenasDefaults,
    truenasDiskDefaults: config.truenasDiskDefaults,
    vmwareDefaults: config.vmwareDefaults,
    storageDefault: config.storageDefault,
    diskTempByType: Object.fromEntries(
      Object.entries(config.diskTempByType ?? {}).map(([key, value]) => [
        key.trim().toLowerCase(),
        value,
      ]),
    ),
  };
}

export interface AlertsConfigurationSnapshot extends Record<DisableAllKey, boolean> {
  savedThresholds?: ReturnType<typeof savedThresholds>;
  identitySchemaVersion: number;
  packageUpdateMinimum: number;
  securityUpdateAlerts: boolean;
  scheduleQuietHours: QuietHoursConfig;
  scheduleCooldown: CooldownConfig;
  scheduleGrouping: GroupingConfig;
  scheduleEscalation: EscalationConfig;
  initialNotify: NotificationDeliveryTarget;
  notifyOnResolve: boolean;
  guestDefaults: Record<string, number | undefined>;
  guestDisableConnectivity: boolean;
  guestPoweredOffSeverity: 'warning' | 'critical';
  nodeDefaults: Record<string, number | undefined>;
  pbsDefaults: Record<string, number | undefined>;
  kubernetesDefaults: Record<string, number | undefined>;
  trueNASDefaults: Record<string, number | undefined>;
  trueNASDiskDefaults: Record<string, number | undefined>;
  vmwareDefaults: Record<string, number | undefined>;
  agentDefaults: Record<string, number | undefined>;
  diskTempByType: Record<string, number>;
  diskFillByType: Record<string, HysteresisThreshold>;
  dockerDefaults: typeof FACTORY_DOCKER_DEFAULTS;
  dockerDisableConnectivity: boolean;
  dockerPoweredOffSeverity: 'warning' | 'critical';
  dockerMutedContainerHosts: string[];
  dockerIgnoredPrefixes: string[];
  ignoredGuestPrefixes: string[];
  vmMemoryAlertsIncludeCache: boolean;
  guestTagWhitelist: string[];
  guestTagBlacklist: string[];
  storageDefault: number;
  backupDefaults: BackupAlertConfig;
  timeThresholds: Record<TimeThresholdKey, number>;
  metricTimeThresholds: Record<string, Record<string, number>>;
  metricEvaluationWindows: Record<string, Record<string, number>>;
  snapshotDefaults: SnapshotAlertConfig;
  pmgThresholds: typeof FACTORY_PMG_THRESHOLDS;
}

interface BuildAlertsConfigurationPayloadArgs {
  snapshot: AlertsConfigurationSnapshot;
  rawOverridesConfig: AlertConfig['overrides'];
}

export const ALERT_DOCKER_GAP_VALIDATION_ERROR =
  'Swarm service critical gap must be greater than or equal to the warning gap when enabled.';

const cloneDays = (days: QuietHoursConfig['days']): QuietHoursConfig['days'] => ({ ...days });

const cloneBackupDefaults = (backupDefaults: BackupAlertConfig): BackupAlertConfig => ({
  ...backupDefaults,
  ignoreVMIDs: [...(backupDefaults.ignoreVMIDs ?? [])],
});

// Off is written as 0. The editors stage -1 for Off, but the backend reads a
// negative default trigger as unset and restores the factory threshold, so a
// saved -1 came back On.
const createHysteresisThreshold = (trigger: number | undefined, saved?: unknown) => {
  const normalized = typeof trigger === 'number' && trigger > 0 ? trigger : 0;
  return {
    trigger: normalized,
    clear:
      normalized > 0 &&
      saved &&
      typeof saved === 'object' &&
      'trigger' in saved &&
      saved.trigger === normalized &&
      'clear' in saved &&
      typeof saved.clear === 'number'
        ? saved.clear
        : Math.max(0, normalized - 5),
  };
};

const readTriggerDefaults = (
  source: Record<string, unknown>,
  factory: Record<string, number>,
): Record<string, number | undefined> => {
  const out: Record<string, number | undefined> = {};
  for (const [key, fallback] of Object.entries(factory)) {
    out[key] = getTriggerValue(source[key] as HysteresisThreshold | number | undefined) ?? fallback;
  }
  return out;
};

const buildHysteresisDefaults = (
  values: Record<string, number | undefined>,
  factory: Record<string, number>,
  saved?: Record<string, unknown>,
): Record<string, HysteresisThreshold> => {
  const out: Record<string, HysteresisThreshold> = {};
  for (const key of Object.keys(factory)) {
    out[key] = createHysteresisThreshold(values[key], saved?.[key]);
  }
  return out;
};

const readNumberDefaults = <T extends Record<string, number>>(
  source: Partial<T>,
  factory: T,
): T => {
  const out = {} as T;
  for (const key of Object.keys(factory) as (keyof T)[]) {
    out[key] = (source[key] ?? factory[key]) as T[keyof T];
  }
  return out;
};

const buildTimeThresholds = (
  source?: Partial<Record<TimeThresholdKey, number>>,
): Record<TimeThresholdKey, number> => {
  // Keep delays this page does not know, such as "all": a save replaces the set.
  const out = { ...source } as Record<TimeThresholdKey, number>;
  for (const key of TIME_THRESHOLD_KEYS) {
    out[key] = source?.[key] ?? DEFAULT_DELAY_SECONDS;
  }
  return out;
};

// Unset leaves TrueNAS disks on Disk temperature by type, so it is omitted
// rather than written as a trigger. Off is written as 0: the backend reads a
// negative trigger as unset.
const buildTrueNASDiskDefaultsConfig = (
  temperature: number | undefined,
  saved?: HysteresisThreshold,
) => {
  if (temperature === undefined) return {};
  return { temperature: createHysteresisThreshold(temperature, saved) };
};

const normalizeGap = (value: unknown, fallback: number) => {
  const numeric = Number(value);
  if (!Number.isFinite(numeric)) {
    return fallback;
  }
  return Math.max(0, Math.min(100, numeric));
};

// -1 disables update alerts; the backend treats 0 as unset and resets it to 24,
// so never emit 0. Anything non-finite or non-positive falls back to the factory delay.
const normalizeUpdateAlertDelayHours = (value: unknown): number => {
  const numeric = Number(value);
  if (!Number.isFinite(numeric)) {
    return FACTORY_DOCKER_DEFAULTS.updateAlertDelayHours;
  }
  if (numeric < 0) {
    return -1;
  }
  const rounded = Math.round(numeric);
  return rounded > 0 ? rounded : FACTORY_DOCKER_DEFAULTS.updateAlertDelayHours;
};

const normalizeWarningCriticalPair = (
  warning: number | undefined,
  critical: number | undefined,
): { warning: number; critical: number } => {
  const normalizedWarning = Math.max(0, warning ?? 0);
  const safeCritical = Math.max(0, critical ?? 0);
  const finalWarning =
    safeCritical > 0 && normalizedWarning > safeCritical ? safeCritical : normalizedWarning;
  const finalCritical = safeCritical > 0 ? Math.max(safeCritical, finalWarning) : finalWarning;
  return {
    warning: finalWarning,
    critical: finalCritical,
  };
};

// Backup and snapshot ages, as the backend reads them: each level is Off at 0
// (the editor's Off toggle stages -1), and a warning above a set critical
// drops to it. Unlike sizes, a critical age left Off stays Off; raising it to
// the warning age made backups go critical at the warning age.
const normalizeAgeWarningCriticalPair = (
  warning: number | undefined,
  critical: number | undefined,
): { warning: number; critical: number } => {
  const safeWarning = Math.max(0, warning ?? 0);
  const safeCritical = Math.max(0, critical ?? 0);
  return {
    warning: safeCritical > 0 && safeWarning > safeCritical ? safeCritical : safeWarning,
    critical: safeCritical,
  };
};

const normalizeStringList = (values: string[] | undefined): string[] =>
  (values ?? []).map((value) => value.trim()).filter((value) => value.length > 0);

const normalizeNotificationDeliveryTarget = (
  value: string | undefined,
): NotificationDeliveryTarget => {
  switch (value?.trim().toLowerCase()) {
    case 'email':
      return 'email';
    case 'webhook':
    case 'webhooks':
      return 'webhook';
    case 'apprise':
      return 'apprise';
    default:
      return 'all';
  }
};

export function createDefaultAlertsConfigurationSnapshot(): AlertsConfigurationSnapshot {
  const disableAll = {} as Record<DisableAllKey, boolean>;
  for (const key of DISABLE_ALL_KEYS) {
    disableAll[key] = false;
  }

  return {
    ...disableAll,
    identitySchemaVersion: 0,
    packageUpdateMinimum: 0,
    securityUpdateAlerts: false,
    scheduleQuietHours: createDefaultQuietHours(),
    scheduleCooldown: createDefaultCooldown(),
    scheduleGrouping: createDefaultGrouping(),
    scheduleEscalation: createDefaultEscalation(),
    initialNotify: 'all',
    notifyOnResolve: createDefaultResolveNotifications(),
    guestDefaults: { ...FACTORY_GUEST_DEFAULTS },
    guestDisableConnectivity: false,
    guestPoweredOffSeverity: 'warning',
    nodeDefaults: { ...FACTORY_NODE_DEFAULTS },
    pbsDefaults: { ...FACTORY_PBS_DEFAULTS },
    kubernetesDefaults: { ...FACTORY_KUBERNETES_DEFAULTS },
    trueNASDefaults: { ...FACTORY_TRUENAS_DEFAULTS },
    trueNASDiskDefaults: { ...FACTORY_TRUENAS_DISK_DEFAULTS },
    vmwareDefaults: { ...FACTORY_VMWARE_DEFAULTS },
    agentDefaults: { ...FACTORY_AGENT_DEFAULTS },
    diskTempByType: { ...FACTORY_DISK_TEMP_BY_TYPE },
    diskFillByType: {},
    dockerDefaults: { ...FACTORY_DOCKER_DEFAULTS },
    dockerDisableConnectivity: FACTORY_DOCKER_STATE_DISABLE_CONNECTIVITY,
    dockerPoweredOffSeverity: FACTORY_DOCKER_STATE_SEVERITY,
    dockerMutedContainerHosts: [],
    dockerIgnoredPrefixes: [],
    ignoredGuestPrefixes: [],
    vmMemoryAlertsIncludeCache: false,
    guestTagWhitelist: [],
    guestTagBlacklist: [],
    storageDefault: FACTORY_STORAGE_DEFAULT,
    backupDefaults: cloneBackupDefaults(FACTORY_BACKUP_DEFAULTS),
    timeThresholds: buildTimeThresholds(),
    metricTimeThresholds: {},
    metricEvaluationWindows: { all: { cpu: 300 } },
    snapshotDefaults: { ...FACTORY_SNAPSHOT_DEFAULTS },
    pmgThresholds: { ...FACTORY_PMG_THRESHOLDS },
  };
}

export function readAlertsConfigurationSnapshot(config: AlertConfig): AlertsConfigurationSnapshot {
  const snapshot = createDefaultAlertsConfigurationSnapshot();

  snapshot.savedThresholds = savedThresholds(config);
  snapshot.packageUpdateMinimum = config.packageUpdateMinimum ?? 0;
  snapshot.securityUpdateAlerts = config.securityUpdateAlerts ?? false;
  snapshot.identitySchemaVersion = Math.max(0, Math.trunc(config.identitySchemaVersion ?? 0));

  if (config.guestDefaults) {
    snapshot.guestDefaults = readTriggerDefaults(
      config.guestDefaults as Record<string, unknown>,
      FACTORY_GUEST_DEFAULTS,
    );
    snapshot.guestDisableConnectivity = Boolean(config.guestDefaults.disableConnectivity);
    snapshot.guestPoweredOffSeverity =
      config.guestDefaults.poweredOffSeverity === 'critical' ? 'critical' : 'warning';
  }

  if (config.nodeDefaults) {
    snapshot.nodeDefaults = readTriggerDefaults(
      config.nodeDefaults as Record<string, unknown>,
      FACTORY_NODE_DEFAULTS,
    );
  }

  if (config.pbsDefaults) {
    snapshot.pbsDefaults = readTriggerDefaults(
      config.pbsDefaults as Record<string, unknown>,
      FACTORY_PBS_DEFAULTS,
    );
  }

  if (config.kubernetesDefaults) {
    snapshot.kubernetesDefaults = readTriggerDefaults(
      config.kubernetesDefaults as Record<string, unknown>,
      FACTORY_KUBERNETES_DEFAULTS,
    );
  }

  if (config.truenasDefaults) {
    snapshot.trueNASDefaults = readTriggerDefaults(
      config.truenasDefaults as Record<string, unknown>,
      FACTORY_TRUENAS_DEFAULTS,
    );
  }

  if (config.truenasDiskDefaults) {
    // Unset means each TrueNAS disk follows Disk temperature by type.
    const temperature = config.truenasDiskDefaults.temperature;
    snapshot.trueNASDiskDefaults = {
      temperature: temperature === undefined ? undefined : getTriggerValue(temperature),
    };
  }

  if (config.vmwareDefaults) {
    snapshot.vmwareDefaults = readTriggerDefaults(
      config.vmwareDefaults as Record<string, unknown>,
      FACTORY_VMWARE_DEFAULTS,
    );
  }

  if (config.agentDefaults) {
    const rawAgentDefaults = config.agentDefaults as Record<string, unknown>;
    const agentDefaults: Record<string, number | undefined> = {};
    for (const [key, fallback] of Object.entries(FACTORY_AGENT_DEFAULTS)) {
      agentDefaults[key] = key.startsWith('smart')
        ? ((rawAgentDefaults[key] as number | undefined) ?? fallback)
        : (getTriggerValue(rawAgentDefaults[key] as HysteresisThreshold | number | undefined) ??
          fallback);
    }
    snapshot.agentDefaults = agentDefaults;
  }

  if (config.diskTempByType) {
    const diskTempByType: Record<string, number> = { ...FACTORY_DISK_TEMP_BY_TYPE };
    Object.entries(config.diskTempByType).forEach(([key, value]) => {
      const normalizedKey = key.trim().toLowerCase();
      const trigger = getTriggerValue(value);
      if (normalizedKey && trigger > 0) {
        diskTempByType[normalizedKey] = trigger;
      }
    });
    snapshot.diskTempByType = diskTempByType;
  }

  if (config.diskFillByType) {
    snapshot.diskFillByType = { ...config.diskFillByType };
  }

  if (config.dockerDefaults) {
    const serviceWarnGap = normalizeGap(
      config.dockerDefaults.serviceWarnGapPercent,
      FACTORY_DOCKER_DEFAULTS.serviceWarnGapPercent,
    );
    let serviceCriticalGap = normalizeGap(
      config.dockerDefaults.serviceCriticalGapPercent,
      FACTORY_DOCKER_DEFAULTS.serviceCriticalGapPercent,
    );
    if (serviceCriticalGap > 0 && serviceWarnGap > serviceCriticalGap) {
      serviceCriticalGap = serviceWarnGap;
    }

    snapshot.dockerDefaults = {
      cpu: getTriggerValue(config.dockerDefaults.cpu) ?? FACTORY_DOCKER_DEFAULTS.cpu,
      memory: getTriggerValue(config.dockerDefaults.memory) ?? FACTORY_DOCKER_DEFAULTS.memory,
      disk: getTriggerValue(config.dockerDefaults.disk) ?? FACTORY_DOCKER_DEFAULTS.disk,
      restartCount: config.dockerDefaults.restartCount ?? FACTORY_DOCKER_DEFAULTS.restartCount,
      restartWindow: config.dockerDefaults.restartWindow ?? FACTORY_DOCKER_DEFAULTS.restartWindow,
      memoryWarnPct: config.dockerDefaults.memoryWarnPct ?? FACTORY_DOCKER_DEFAULTS.memoryWarnPct,
      memoryCriticalPct:
        config.dockerDefaults.memoryCriticalPct ?? FACTORY_DOCKER_DEFAULTS.memoryCriticalPct,
      serviceWarnGapPercent: serviceWarnGap,
      serviceCriticalGapPercent: serviceCriticalGap,
      updateAlertDelayHours: normalizeUpdateAlertDelayHours(
        config.dockerDefaults.updateAlertDelayHours,
      ),
    };
    snapshot.dockerDisableConnectivity = Boolean(config.dockerDefaults.stateDisableConnectivity);
    snapshot.dockerPoweredOffSeverity =
      config.dockerDefaults.statePoweredOffSeverity === 'critical' ? 'critical' : 'warning';
  }

  snapshot.dockerMutedContainerHosts = Object.entries(config.dockerMutedContainerHosts ?? {})
    .filter(([, muted]) => muted)
    .map(([id]) => id);
  snapshot.dockerIgnoredPrefixes = [...(config.dockerIgnoredContainerPrefixes ?? [])];
  snapshot.ignoredGuestPrefixes = [...(config.ignoredGuestPrefixes ?? [])];
  snapshot.vmMemoryAlertsIncludeCache = config.vmMemoryAlertsIncludeCache === true;
  snapshot.guestTagWhitelist = [...(config.guestTagWhitelist ?? [])];
  snapshot.guestTagBlacklist = [...(config.guestTagBlacklist ?? [])];

  if (config.storageDefault) {
    snapshot.storageDefault = getTriggerValue(config.storageDefault) ?? FACTORY_STORAGE_DEFAULT;
  }
  if (config.timeThresholds) {
    snapshot.timeThresholds = buildTimeThresholds(config.timeThresholds);
  }
  if (config.metricTimeThresholds) {
    snapshot.metricTimeThresholds = normalizeMetricDelayMap(config.metricTimeThresholds);
  }
  if (config.metricEvaluationWindows) {
    snapshot.metricEvaluationWindows = normalizeMetricDelayMap(config.metricEvaluationWindows);
  }

  if (config.backupDefaults) {
    const normalizedPair = normalizeAgeWarningCriticalPair(
      config.backupDefaults.warningDays,
      config.backupDefaults.criticalDays,
    );
    snapshot.backupDefaults = {
      enabled: Boolean(config.backupDefaults.enabled),
      warningDays: normalizedPair.warning,
      criticalDays: normalizedPair.critical,
      freshHours: config.backupDefaults.freshHours ?? FACTORY_BACKUP_DEFAULTS.freshHours,
      staleHours: config.backupDefaults.staleHours ?? FACTORY_BACKUP_DEFAULTS.staleHours,
      alertOrphaned:
        config.backupDefaults.alertOrphaned ?? FACTORY_BACKUP_DEFAULTS.alertOrphaned ?? true,
      ignoreVMIDs: Array.from(
        new Set(
          normalizeStringList(
            config.backupDefaults.ignoreVMIDs ?? FACTORY_BACKUP_DEFAULTS.ignoreVMIDs,
          ),
        ),
      ),
    };
  }

  if (config.snapshotDefaults) {
    const normalizedPair = normalizeAgeWarningCriticalPair(
      config.snapshotDefaults.warningDays,
      config.snapshotDefaults.criticalDays,
    );
    const normalizedSizePair = normalizeWarningCriticalPair(
      config.snapshotDefaults.warningSizeGiB,
      config.snapshotDefaults.criticalSizeGiB,
    );
    snapshot.snapshotDefaults = {
      enabled: Boolean(config.snapshotDefaults.enabled),
      warningDays: normalizedPair.warning,
      criticalDays: normalizedPair.critical,
      warningSizeGiB: normalizedSizePair.warning,
      criticalSizeGiB: normalizedSizePair.critical,
    };
  }

  if (config.pmgDefaults) {
    snapshot.pmgThresholds = readNumberDefaults(config.pmgDefaults, FACTORY_PMG_THRESHOLDS);
  }

  for (const key of DISABLE_ALL_KEYS) {
    snapshot[key] = config[key] ?? false;
  }

  if (config.schedule) {
    snapshot.initialNotify = normalizeNotificationDeliveryTarget(config.schedule.initialNotify);

    if (config.schedule.quietHours) {
      const quietHours = config.schedule.quietHours;
      const rawDays = quietHours.days;
      const days = Array.isArray(rawDays)
        ? Object.fromEntries(QUIET_HOUR_WEEKDAYS.map((day, idx) => [day, rawDays.includes(idx)]))
        : (rawDays as Record<string, boolean>) || createDefaultQuietHours().days;
      snapshot.scheduleQuietHours = {
        enabled: quietHours.enabled || false,
        start: quietHours.start || '22:00',
        end: quietHours.end || '08:00',
        timezone: quietHours.timezone || Intl.DateTimeFormat().resolvedOptions().timeZone || 'UTC',
        days,
        suppress: {
          performance: quietHours.suppress?.performance ?? false,
          storage: quietHours.suppress?.storage ?? false,
          offline: quietHours.suppress?.offline ?? false,
        },
      };
    }

    if (config.schedule.cooldown !== undefined) {
      const rawCooldown = config.schedule.cooldown;
      const cooldownEnabled = rawCooldown > 0;
      snapshot.scheduleCooldown = {
        enabled: cooldownEnabled,
        minutes: cooldownEnabled ? clampCooldownMinutes(rawCooldown) : 0,
        maxAlerts: fallbackMaxAlertsPerHour(config.schedule.maxAlertsHour),
      };
    }

    if (config.schedule.grouping) {
      const groupingConfig = config.schedule.grouping;
      const rawGroupingWindowSeconds =
        typeof groupingConfig.window === 'number'
          ? groupingConfig.window
          : GROUPING_WINDOW_DEFAULT_SECONDS;
      const normalizedGroupingWindowSeconds = Math.max(0, rawGroupingWindowSeconds);
      snapshot.scheduleGrouping = {
        enabled:
          groupingConfig.enabled !== undefined
            ? Boolean(groupingConfig.enabled)
            : normalizedGroupingWindowSeconds > 0,
        window: normalizedGroupingWindowSeconds / 60,
        byNode: groupingConfig.byNode !== undefined ? groupingConfig.byNode : true,
        byGuest: groupingConfig.byGuest !== undefined ? groupingConfig.byGuest : false,
      };
    }

    if (config.schedule.notifyOnResolve !== undefined) {
      snapshot.notifyOnResolve = Boolean(config.schedule.notifyOnResolve);
    }

    if (config.schedule.escalation) {
      snapshot.scheduleEscalation = {
        enabled: Boolean(config.schedule.escalation.enabled),
        repeatCritical: Boolean(config.schedule.escalation.repeatCritical),
        repeatEvery:
          typeof config.schedule.escalation.repeatEvery === 'number'
            ? config.schedule.escalation.repeatEvery
            : 30,
        levels: (config.schedule.escalation.levels || []).map((level) => ({
          after: typeof level.after === 'number' ? level.after : 15,
          notify: normalizeNotificationDeliveryTarget(level.notify) as EscalationNotifyTarget,
          ...(Array.isArray(level.destinationIds)
            ? { destinationIds: level.destinationIds.filter((id) => typeof id === 'string') }
            : {}),
        })),
      };
    }
  }

  return snapshot;
}

const roundSnapshotSize = (value: number | undefined): number =>
  Math.round(Math.max(0, value ?? 0) * 10) / 10;

export interface ThresholdsConfigurationValidationIssue {
  readonly message: string;
  readonly locationLabel: string;
  readonly path: string;
}

export function getThresholdsConfigurationValidationIssue(
  snapshot: AlertsConfigurationSnapshot,
  rawOverridesConfig?: AlertConfig['overrides'],
): ThresholdsConfigurationValidationIssue | undefined {
  const dockerMemoryError = getDockerMemoryLimitValidationError(
    snapshot.dockerDefaults.memoryWarnPct,
    snapshot.dockerDefaults.memoryCriticalPct,
  );
  if (dockerMemoryError) {
    return {
      message: dockerMemoryError,
      locationLabel: 'Thresholds → Docker (Containers)',
      path: '/alerts/thresholds/docker#dockerContainers',
    };
  }

  const backupFreshStaleError = getBackupFreshStaleValidationError(
    snapshot.backupDefaults.freshHours,
    snapshot.backupDefaults.staleHours,
  );
  if (backupFreshStaleError) {
    return {
      message: backupFreshStaleError,
      locationLabel: 'Thresholds → Proxmox (Recovery)',
      path: '/alerts/thresholds/proxmox#backups',
    };
  }

  const guestBackupFreshStaleError =
    getGuestBackupFreshnessOverrideValidationError(rawOverridesConfig);
  if (guestBackupFreshStaleError) {
    return {
      message: guestBackupFreshStaleError,
      locationLabel: 'Thresholds → Proxmox (Recovery)',
      path: '/alerts/thresholds/proxmox#backups',
    };
  }

  const backupAgeError = getWarningCriticalPairValidationError(
    'Backup age',
    'Warning Days',
    'Critical Days',
    snapshot.backupDefaults.warningDays,
    snapshot.backupDefaults.criticalDays,
    'd',
  );
  if (backupAgeError) {
    return {
      message: backupAgeError,
      locationLabel: 'Thresholds → Proxmox (Recovery)',
      path: '/alerts/thresholds/proxmox#backups',
    };
  }

  const snapshotAgeError = getWarningCriticalPairValidationError(
    'Snapshot age',
    'Warning Days',
    'Critical Days',
    snapshot.snapshotDefaults.warningDays,
    snapshot.snapshotDefaults.criticalDays,
    'd',
  );
  if (snapshotAgeError) {
    return {
      message: snapshotAgeError,
      locationLabel: 'Thresholds → Proxmox (Snapshot Age)',
      path: '/alerts/thresholds/proxmox#snapshots',
    };
  }

  const snapshotSizeError = getWarningCriticalPairValidationError(
    'Snapshot size',
    'Warning Size (GiB)',
    'Critical Size (GiB)',
    snapshot.snapshotDefaults.warningSizeGiB,
    snapshot.snapshotDefaults.criticalSizeGiB,
    ' GiB',
  );
  if (snapshotSizeError) {
    return {
      message: snapshotSizeError,
      locationLabel: 'Thresholds → Proxmox (Snapshot Age)',
      path: '/alerts/thresholds/proxmox#snapshots',
    };
  }

  const pmgError = getPMGThresholdValidationIssues(snapshot.pmgThresholds)[0]?.message;
  if (pmgError) {
    return {
      message: pmgError,
      locationLabel: 'Thresholds → Proxmox (Mail Gateways)',
      path: '/alerts/thresholds/proxmox#pmg',
    };
  }

  const smartError =
    getSMARTBelowPairValidationError(
      'Life remaining',
      snapshot.agentDefaults.smartLifeWarning,
      snapshot.agentDefaults.smartLifeCritical,
    ) ??
    getSMARTBelowPairValidationError(
      'NVMe spare',
      snapshot.agentDefaults.smartSpareWarning,
      snapshot.agentDefaults.smartSpareCritical,
    );
  if (smartError) {
    return {
      message: smartError,
      locationLabel: 'Thresholds → Machines (SMART alert rules)',
      path: '/alerts/thresholds/systems#smart',
    };
  }

  return undefined;
}

// Whether alerting is on and the notification delivery state are not edited
// here, so a save leaves them out and the server keeps what it has stored.
export function buildAlertsConfigurationPayload({
  snapshot,
  rawOverridesConfig,
}: BuildAlertsConfigurationPayloadArgs): {
  alertConfig?: Omit<AlertConfig, 'enabled'>;
  dockerValidationError?: string;
  thresholdValidationError?: string;
  thresholdValidationIssue?: ThresholdsConfigurationValidationIssue;
  quietHoursValidationError?: string;
} {
  if (
    snapshot.dockerDefaults.serviceCriticalGapPercent > 0 &&
    snapshot.dockerDefaults.serviceWarnGapPercent >
      snapshot.dockerDefaults.serviceCriticalGapPercent
  ) {
    return {
      dockerValidationError: ALERT_DOCKER_GAP_VALIDATION_ERROR,
      thresholdValidationIssue: {
        message: ALERT_DOCKER_GAP_VALIDATION_ERROR,
        locationLabel: 'Thresholds → Docker (Swarm Services)',
        path: '/alerts/thresholds/docker#dockerServiceGap',
      },
    };
  }

  const thresholdValidationIssue = getThresholdsConfigurationValidationIssue(
    snapshot,
    rawOverridesConfig,
  );
  if (thresholdValidationIssue) {
    return {
      thresholdValidationError: thresholdValidationIssue.message,
      thresholdValidationIssue,
    };
  }

  const quietHoursValidationError = getQuietHoursValidationError(snapshot.scheduleQuietHours);
  if (quietHoursValidationError) {
    return {
      quietHoursValidationError,
    };
  }

  const normalizedCooldownMinutes = snapshot.scheduleCooldown.enabled
    ? clampCooldownMinutes(snapshot.scheduleCooldown.minutes)
    : 0;
  const normalizedMaxAlertsHour = clampMaxAlertsPerHour(snapshot.scheduleCooldown.maxAlerts);
  // The draft holds minutes and the server whole seconds. An untouched window,
  // the 30-second default included, must save as it was read.
  const groupingWindowSeconds = Math.max(0, Math.round(snapshot.scheduleGrouping.window * 60));
  const groupingEnabled = snapshot.scheduleGrouping.enabled && groupingWindowSeconds > 0;

  const disableAllFlags = {} as Record<DisableAllKey, boolean>;
  for (const key of DISABLE_ALL_KEYS) {
    disableAllFlags[key] = snapshot[key];
  }

  const saved = snapshot.savedThresholds;
  const agentDefaultsPayload: Record<string, HysteresisThreshold | number | undefined> = {};
  for (const key of Object.keys(FACTORY_AGENT_DEFAULTS)) {
    agentDefaultsPayload[key] = key.startsWith('smart')
      ? snapshot.agentDefaults[key]
      : createHysteresisThreshold(snapshot.agentDefaults[key], saved?.agentDefaults?.[key]);
  }

  const snapshotWarningSizeGiB = roundSnapshotSize(snapshot.snapshotDefaults.warningSizeGiB);
  const rawSnapshotCriticalSizeGiB = roundSnapshotSize(snapshot.snapshotDefaults.criticalSizeGiB);
  const snapshotCriticalSizeGiB =
    rawSnapshotCriticalSizeGiB === 0 && snapshotWarningSizeGiB > 0
      ? snapshotWarningSizeGiB
      : rawSnapshotCriticalSizeGiB;

  return {
    alertConfig: {
      identitySchemaVersion: snapshot.identitySchemaVersion || undefined,
      ...(isFeatureAvailable('softwareUpdates')
        ? {
            packageUpdateMinimum: snapshot.packageUpdateMinimum,
            securityUpdateAlerts: snapshot.securityUpdateAlerts,
          }
        : {}),
      ...disableAllFlags,
      guestDefaults: {
        ...buildHysteresisDefaults(
          snapshot.guestDefaults,
          FACTORY_GUEST_DEFAULTS,
          saved?.guestDefaults,
        ),
        disableConnectivity: snapshot.guestDisableConnectivity,
        poweredOffSeverity: snapshot.guestPoweredOffSeverity,
      },
      nodeDefaults: buildHysteresisDefaults(
        snapshot.nodeDefaults,
        FACTORY_NODE_DEFAULTS,
        saved?.nodeDefaults,
      ),
      agentDefaults: agentDefaultsPayload as AlertConfig['agentDefaults'],
      diskTempByType: Object.fromEntries(
        Object.entries(snapshot.diskTempByType).map(([key, trigger]) => [
          key,
          createHysteresisThreshold(trigger, saved?.diskTempByType[key]),
        ]),
      ),
      diskFillByType: { ...snapshot.diskFillByType },
      pbsDefaults: buildHysteresisDefaults(
        snapshot.pbsDefaults,
        FACTORY_PBS_DEFAULTS,
        saved?.pbsDefaults,
      ),
      kubernetesDefaults: buildHysteresisDefaults(
        snapshot.kubernetesDefaults,
        FACTORY_KUBERNETES_DEFAULTS,
        saved?.kubernetesDefaults,
      ),
      truenasDefaults: buildHysteresisDefaults(
        snapshot.trueNASDefaults,
        FACTORY_TRUENAS_DEFAULTS,
        saved?.truenasDefaults,
      ),
      truenasDiskDefaults: buildTrueNASDiskDefaultsConfig(
        snapshot.trueNASDiskDefaults.temperature,
        saved?.truenasDiskDefaults?.temperature,
      ),
      truenasDiskTemperatureByType: true,
      vmwareDefaults: buildHysteresisDefaults(
        snapshot.vmwareDefaults,
        FACTORY_VMWARE_DEFAULTS,
        saved?.vmwareDefaults,
      ),
      dockerDefaults: {
        cpu: createHysteresisThreshold(snapshot.dockerDefaults.cpu, saved?.dockerDefaults?.cpu),
        memory: createHysteresisThreshold(
          snapshot.dockerDefaults.memory,
          saved?.dockerDefaults?.memory,
        ),
        disk: createHysteresisThreshold(snapshot.dockerDefaults.disk, saved?.dockerDefaults?.disk),
        restartCount: snapshot.dockerDefaults.restartCount,
        restartWindow: snapshot.dockerDefaults.restartWindow,
        memoryWarnPct: Math.max(0, Math.round(snapshot.dockerDefaults.memoryWarnPct)),
        memoryCriticalPct: Math.max(0, Math.round(snapshot.dockerDefaults.memoryCriticalPct)),
        serviceWarnGapPercent: snapshot.dockerDefaults.serviceWarnGapPercent,
        serviceCriticalGapPercent: snapshot.dockerDefaults.serviceCriticalGapPercent,
        updateAlertDelayHours: normalizeUpdateAlertDelayHours(
          snapshot.dockerDefaults.updateAlertDelayHours,
        ),
        stateDisableConnectivity: snapshot.dockerDisableConnectivity,
        statePoweredOffSeverity: snapshot.dockerPoweredOffSeverity,
      },
      dockerMutedContainerHosts: Object.fromEntries(
        snapshot.dockerMutedContainerHosts.map((id) => [id, true]),
      ),
      dockerIgnoredContainerPrefixes: normalizeStringList(snapshot.dockerIgnoredPrefixes),
      ignoredGuestPrefixes: normalizeStringList(snapshot.ignoredGuestPrefixes),
      vmMemoryAlertsIncludeCache: snapshot.vmMemoryAlertsIncludeCache,
      guestTagWhitelist: normalizeStringList(snapshot.guestTagWhitelist),
      guestTagBlacklist: normalizeStringList(snapshot.guestTagBlacklist),
      storageDefault: createHysteresisThreshold(snapshot.storageDefault, saved?.storageDefault),
      timeThresholds: { ...snapshot.timeThresholds },
      metricTimeThresholds: normalizeMetricDelayMap(snapshot.metricTimeThresholds),
      metricEvaluationWindows: normalizeMetricDelayMap(snapshot.metricEvaluationWindows),
      snapshotDefaults: {
        enabled: snapshot.snapshotDefaults.enabled,
        warningDays: Math.max(0, Math.round(snapshot.snapshotDefaults.warningDays ?? 0)),
        criticalDays: Math.max(0, Math.round(snapshot.snapshotDefaults.criticalDays ?? 0)),
        warningSizeGiB: snapshotWarningSizeGiB,
        criticalSizeGiB: snapshotCriticalSizeGiB,
      },
      backupDefaults: {
        enabled: snapshot.backupDefaults.enabled,
        warningDays: Math.max(0, Math.round(snapshot.backupDefaults.warningDays ?? 0)),
        criticalDays: Math.max(0, Math.round(snapshot.backupDefaults.criticalDays ?? 0)),
        freshHours: snapshot.backupDefaults.freshHours ?? 24,
        staleHours: snapshot.backupDefaults.staleHours ?? 72,
        alertOrphaned: snapshot.backupDefaults.alertOrphaned ?? true,
        ignoreVMIDs: normalizeStringList(snapshot.backupDefaults.ignoreVMIDs),
      },
      pmgDefaults: { ...snapshot.pmgThresholds },
      overrides: rawOverridesConfig,
      schedule: {
        quietHours: {
          ...snapshot.scheduleQuietHours,
          days: cloneDays(snapshot.scheduleQuietHours.days),
        },
        cooldown: normalizedCooldownMinutes,
        initialNotify: snapshot.initialNotify,
        notifyOnResolve: snapshot.notifyOnResolve,
        maxAlertsHour: normalizedMaxAlertsHour,
        escalation: {
          enabled: snapshot.scheduleEscalation.enabled,
          repeatCritical: snapshot.scheduleEscalation.repeatCritical,
          repeatEvery: snapshot.scheduleEscalation.repeatEvery,
          levels: snapshot.scheduleEscalation.levels.map((level) => ({
            ...level,
            ...(level.destinationIds ? { destinationIds: [...level.destinationIds] } : {}),
          })),
        },
        grouping: {
          enabled: groupingEnabled,
          window: groupingWindowSeconds,
          byNode: snapshot.scheduleGrouping.byNode,
          byGuest: snapshot.scheduleGrouping.byGuest,
        },
      },
    },
  };
}
