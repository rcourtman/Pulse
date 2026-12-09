import { formatTemperature } from '@/utils/temperature';
import type { PMGThresholdDefaults } from '@/types/alerts';

export const normalizeThresholdLabel = (label: string): string =>
  label
    .trim()
    .toLowerCase()
    .replace(' %', '')
    .replace(' °c', '')
    .replace(' mb/s', '')
    .replace('disk r', 'diskRead')
    .replace('disk w', 'diskWrite')
    .replace('net in', 'networkIn')
    .replace('net out', 'networkOut')
    .replace('disk temp', 'diskTemperature');

export const pmgColumn = (key: keyof PMGThresholdDefaults, label: string) => ({
  key,
  label,
  normalized: normalizeThresholdLabel(label),
});

export interface ThresholdPairQuickFix {
  readonly label: string;
  readonly apply: () => void;
}

export interface ThresholdPairIssue {
  readonly id: string;
  readonly message: string;
  readonly quickFixes: readonly ThresholdPairQuickFix[];
}

export interface PMGWarningCriticalPair {
  readonly id: string;
  readonly label: string;
  readonly warningKey: keyof PMGThresholdDefaults;
  readonly criticalKey: keyof PMGThresholdDefaults;
  readonly warningLabel: string;
  readonly criticalLabel: string;
  readonly unit?: string;
}

export const PMG_WARNING_CRITICAL_PAIRS: readonly PMGWarningCriticalPair[] = [
  {
    id: 'pmg-queue-total',
    label: 'Mail queue',
    warningKey: 'queueTotalWarning',
    criticalKey: 'queueTotalCritical',
    warningLabel: 'Queue Warn',
    criticalLabel: 'Queue Crit',
  },
  {
    id: 'pmg-deferred-queue',
    label: 'Deferred queue',
    warningKey: 'deferredQueueWarn',
    criticalKey: 'deferredQueueCritical',
    warningLabel: 'Deferred Warn',
    criticalLabel: 'Deferred Crit',
  },
  {
    id: 'pmg-hold-queue',
    label: 'Hold queue',
    warningKey: 'holdQueueWarn',
    criticalKey: 'holdQueueCritical',
    warningLabel: 'Hold Warn',
    criticalLabel: 'Hold Crit',
  },
  {
    id: 'pmg-oldest-message',
    label: 'Oldest message',
    warningKey: 'oldestMessageWarnMins',
    criticalKey: 'oldestMessageCritMins',
    warningLabel: 'Oldest Warn (min)',
    criticalLabel: 'Oldest Crit (min)',
    unit: ' min',
  },
  {
    id: 'pmg-quarantine-spam',
    label: 'Spam quarantine',
    warningKey: 'quarantineSpamWarn',
    criticalKey: 'quarantineSpamCritical',
    warningLabel: 'Spam Warn',
    criticalLabel: 'Spam Crit',
  },
  {
    id: 'pmg-quarantine-virus',
    label: 'Virus quarantine',
    warningKey: 'quarantineVirusWarn',
    criticalKey: 'quarantineVirusCritical',
    warningLabel: 'Virus Warn',
    criticalLabel: 'Virus Crit',
  },
  {
    id: 'pmg-quarantine-growth-pct',
    label: 'Quarantine growth %',
    warningKey: 'quarantineGrowthWarnPct',
    criticalKey: 'quarantineGrowthCritPct',
    warningLabel: 'Growth Warn %',
    criticalLabel: 'Growth Crit %',
    unit: '%',
  },
  {
    id: 'pmg-quarantine-growth-min',
    label: 'Quarantine growth min',
    warningKey: 'quarantineGrowthWarnMin',
    criticalKey: 'quarantineGrowthCritMin',
    warningLabel: 'Growth Warn Min',
    criticalLabel: 'Growth Crit Min',
  },
];

const formatPairValue = (value: number, unit?: string): string =>
  unit ? `${value}${unit}` : String(value);

export const getWarningCriticalPairValidationError = (
  pairLabel: string,
  warningLabel: string,
  criticalLabel: string,
  warning: number | undefined,
  critical: number | undefined,
  unit?: string,
): string | undefined => {
  const warn = warning ?? 0;
  const crit = critical ?? 0;
  if (warn > 0 && crit > 0 && warn > crit) {
    return `${pairLabel}: ${criticalLabel} (${formatPairValue(crit, unit)}) must be greater than or equal to ${warningLabel} (${formatPairValue(warn, unit)}).`;
  }
  return undefined;
};

export const getDockerMemoryLimitValidationError = (
  warning: number | undefined,
  critical: number | undefined,
): string | undefined => {
  const warn = warning ?? 0;
  const crit = critical ?? 0;
  if (warn > 0 && crit > 0 && warn > crit) {
    return `Container memory limit: Memory Critical % (${crit}%) must be greater than or equal to Memory Warn % (${warn}%), or memory-limit alerts will not fire.`;
  }
  return undefined;
};

export const getBackupFreshStaleValidationError = (
  freshHours: number | undefined,
  staleHours: number | undefined,
): string | undefined => {
  const fresh = freshHours ?? 0;
  const stale = staleHours ?? 0;
  if (fresh > 0 && stale > 0 && fresh > stale) {
    return `Backup freshness: Stale Hours (${stale}h) must be greater than or equal to Fresh Hours (${fresh}h).`;
  }
  return undefined;
};

export const getSMARTBelowPairValidationError = (
  label: string,
  warning: number | undefined,
  critical: number | undefined,
): string | undefined => {
  const warn = warning ?? 0;
  const crit = critical ?? 0;
  if (warn > 0 && crit > warn) {
    return `${label}: warning (${warn}%) must be greater than or equal to critical (${crit}%) because SMART alerts fire as remaining health drops.`;
  }
  return undefined;
};

export interface PMGThresholdValidationIssue {
  readonly pair: PMGWarningCriticalPair;
  readonly warning: number;
  readonly critical: number;
  readonly message: string;
}

export const getPMGThresholdValidationIssues = (
  pmg: Partial<PMGThresholdDefaults>,
): PMGThresholdValidationIssue[] => {
  const issues: PMGThresholdValidationIssue[] = [];
  for (const pair of PMG_WARNING_CRITICAL_PAIRS) {
    const warning = pmg[pair.warningKey] ?? 0;
    const critical = pmg[pair.criticalKey] ?? 0;
    const message = getWarningCriticalPairValidationError(
      pair.label,
      pair.warningLabel,
      pair.criticalLabel,
      warning,
      critical,
      pair.unit,
    );
    if (message) {
      issues.push({ pair, warning, critical, message });
    }
  }
  return issues;
};

export const normalizeDockerIgnoredInput = (value: string): string[] =>
  value
    .split('\n')
    .map((entry) => entry.trim())
    .filter((entry) => entry.length > 0);

export const formatMetricValue = (metric: string, value: number | undefined): string => {
  if (value === undefined || value === null) return '0';

  // Show "Off" for disabled thresholds (0 or negative values)
  if (value <= 0) return 'Off';

  // Percentage-based metrics
  if (
    metric === 'cpu' ||
    metric === 'memory' ||
    metric === 'disk' ||
    metric === 'usage' ||
    metric === 'memoryWarnPct' ||
    metric === 'memoryCriticalPct'
  ) {
    return `${value}%`;
  }

  // Temperature
  if (metric === 'temperature' || metric === 'diskTemperature') {
    return formatTemperature(value);
  }

  if (metric === 'restartWindow') {
    return `${value}s`;
  }

  if (metric === 'restartCount') {
    return String(value);
  }

  if (metric === 'warningSizeGiB' || metric === 'criticalSizeGiB') {
    const rounded = Math.round(value * 10) / 10;
    return `${rounded} GiB`;
  }

  // MB/s metrics
  if (
    metric === 'diskRead' ||
    metric === 'diskWrite' ||
    metric === 'networkIn' ||
    metric === 'networkOut'
  ) {
    return `${value} MB/s`;
  }

  return String(value);
};
