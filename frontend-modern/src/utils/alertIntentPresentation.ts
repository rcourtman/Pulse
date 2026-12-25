import type {
  AlertIntentPolicyDocument,
  AlertIntentPolicyPreview,
  AlertIntentRule,
} from '@/api/alertIntentPolicies';

import type { Resource } from '@/types/resource';
import { getPreferredInfrastructureDisplayName } from '@/utils/resourceIdentity';

const SECONDS_PER_MINUTE = 60;
const SECONDS_PER_HOUR = 60 * SECONDS_PER_MINUTE;
const SECONDS_PER_DAY = 24 * SECONDS_PER_HOUR;

const DEFAULT_BACKUP_POST_GRACE_SECONDS = 60;
const DEFAULT_BACKUP_MAX_DEFERRAL_SECONDS = 3600;

interface IntentPreviewTimestamp {
  raw: string;
  display: string;
  utcTitle: string;
}

interface IntentPreviewContextItem {
  label: string;
  expiresAt?: IntentPreviewTimestamp;
}

interface AlertIntentPreviewPresentation {
  tone: 'danger' | 'info' | 'warning';
  title: string;
  summaryLine: string;
  sourceSummary: string | null;
  contexts: IntentPreviewContextItem[];
  warnings: string[];
}

export interface ResolvedAlertIntentDefaults {
  offlineGraceSeconds?: number;
  availabilityGraceSeconds?: number;
  /** Effective checkbox value matching backend factory default (true). */
  honorOperatorState: boolean;
  /** Explicit guest offline honorOperatorState when configured in document. */
  explicitOfflineHonorOperatorState?: boolean;
  /** Explicit availability honorOperatorState when configured in document. */
  explicitAvailabilityHonorOperatorState?: boolean;
  backupOffline: {
    enabled: boolean;
    postGraceSeconds: number;
    maxDeferralSeconds: number;
  };
}

export interface SavedAlertIntentOverrideItem {
  resourceId: string;
  signal: string;
  signalLabel: string;
  rule: AlertIntentRule;
  summary: string;
}

const SIGNAL_LABELS: Record<string, string> = {
  '*': 'All signals',
  'state.offline': 'Offline / powered off',
  'incident.availability': 'Availability incident',
  'metric.cpu': 'CPU threshold',
  'metric.memory': 'Memory threshold',
  'metric.disk': 'Disk threshold',
  'metric.temperature': 'Temperature threshold',
};

const PREVIEW_STATUS_TITLES: Record<AlertIntentPolicyPreview['status'], string> = {
  would_activate: 'Would activate alert',
  pending_grace: 'Would wait before alerting',
  expected_transient: 'Held back as expected',
  clear: 'Condition clear',
};

const PREVIEW_REASON_LABELS: Record<string, string> = {
  condition_clear: 'Alert condition is currently clear',
  operator_maintenance: 'Active maintenance window',
  operator_retired: 'Resource is retired from monitoring',
  operator_muted: 'Resource alerts are muted',
  operator_expected_offline: 'Resource is marked expected offline',
  backup_active: 'Backup is active',
  backup_grace_cap_exceeded: 'Longest backup wait exceeded',
  grace_period: 'Wait applies',
  eligible: 'Wait is over',
};

function formatUtcTimestamp(date: Date): string {
  const pad = (value: number) => String(value).padStart(2, '0');
  return `${date.getUTCFullYear()}-${pad(date.getUTCMonth() + 1)}-${pad(date.getUTCDate())} ${pad(date.getUTCHours())}:${pad(date.getUTCMinutes())}:${pad(date.getUTCSeconds())} UTC`;
}

export function formatIntentDuration(seconds: number): string {
  if (!Number.isFinite(seconds) || seconds <= 0) {
    return '0s';
  }
  const total = Math.round(seconds);
  if (total < SECONDS_PER_MINUTE) {
    return `${total}s`;
  }
  if (total < SECONDS_PER_HOUR) {
    const minutes = Math.floor(total / SECONDS_PER_MINUTE);
    const remSeconds = total % SECONDS_PER_MINUTE;
    return remSeconds > 0 ? `${minutes}m ${remSeconds}s` : `${minutes}m`;
  }
  if (total < SECONDS_PER_DAY) {
    const hours = Math.floor(total / SECONDS_PER_HOUR);
    const remMinutes = Math.floor((total % SECONDS_PER_HOUR) / SECONDS_PER_MINUTE);
    const remSeconds = total % SECONDS_PER_MINUTE;
    if (remSeconds > 0) {
      return `${hours}h ${remMinutes}m ${remSeconds}s`;
    }
    return remMinutes > 0 ? `${hours}h ${remMinutes}m` : `${hours}h`;
  }
  const days = Math.floor(total / SECONDS_PER_DAY);
  const remHours = Math.floor((total % SECONDS_PER_DAY) / SECONDS_PER_HOUR);
  const remMinutes = Math.floor((total % SECONDS_PER_HOUR) / SECONDS_PER_MINUTE);
  if (remMinutes > 0) {
    return `${days}d ${remHours}h ${remMinutes}m`;
  }
  return remHours > 0 ? `${days}d ${remHours}h` : `${days}d`;
}

export function formatIntentPreviewTimestamp(value?: string): IntentPreviewTimestamp | null {
  const trimmed = value?.trim();
  if (!trimmed || trimmed.startsWith('0001-')) {
    return null;
  }
  const parsed = new Date(trimmed);
  if (Number.isNaN(parsed.getTime()) || parsed.getUTCFullYear() <= 1) {
    return null;
  }
  return {
    raw: trimmed,
    display: parsed.toLocaleString(),
    utcTitle: formatUtcTimestamp(parsed),
  };
}

export function formatIntentPreviewReason(reason?: string, explicit?: boolean): string {
  const normalized = (reason ?? '').trim().toLowerCase();
  if (!normalized) {
    return explicit === false ? 'No delay override' : 'Policy evaluated';
  }
  const known = PREVIEW_REASON_LABELS[normalized];
  if (known) {
    return known;
  }
  const spaced = normalized.replace(/_/g, ' ');
  return spaced.charAt(0).toUpperCase() + spaced.slice(1);
}

function mergeAlertIntentRules(
  ...rules: ReadonlyArray<AlertIntentRule | undefined>
): AlertIntentRule {
  const merged: AlertIntentRule = {};
  for (const rule of rules) {
    if (!rule) continue;
    if (rule.graceSeconds !== undefined) merged.graceSeconds = rule.graceSeconds;
    if (rule.honorOperatorState !== undefined) merged.honorOperatorState = rule.honorOperatorState;
    if (rule.backupOffline !== undefined) merged.backupOffline = { ...rule.backupOffline };
  }
  return merged;
}

/**
 * Resolve the effective default fields for AlertIntentPolicyPanel following
 * backend inheritance (`defaults['*']` → `defaults[signal]` →
 * `resourceTypes.guest['*']` → `resourceTypes.guest['state.offline']`).
 * Backend factory default for `honorOperatorState` is `true`
 * (`internal/alerts/intent_policy.go`).
 */
export function resolveAlertIntentDefaults(
  document: AlertIntentPolicyDocument | null,
): ResolvedAlertIntentDefaults {
  const offline = mergeAlertIntentRules(
    document?.defaults?.['*'],
    document?.defaults?.['state.offline'],
    document?.resourceTypes?.guest?.['*'],
    document?.resourceTypes?.guest?.['state.offline'],
  );
  const availability = mergeAlertIntentRules(
    document?.defaults?.['*'],
    document?.defaults?.['incident.availability'],
  );
  const honorOperatorState = offline.honorOperatorState ?? availability.honorOperatorState ?? true;

  return {
    offlineGraceSeconds: offline.graceSeconds,
    availabilityGraceSeconds: availability.graceSeconds,
    honorOperatorState,
    explicitOfflineHonorOperatorState: offline.honorOperatorState,
    explicitAvailabilityHonorOperatorState: availability.honorOperatorState,
    backupOffline: {
      enabled: offline.backupOffline?.enabled ?? false,
      postGraceSeconds:
        offline.backupOffline?.postGraceSeconds ?? DEFAULT_BACKUP_POST_GRACE_SECONDS,
      maxDeferralSeconds:
        offline.backupOffline?.maxDeferralSeconds ?? DEFAULT_BACKUP_MAX_DEFERRAL_SECONDS,
    },
  };
}

export function getAlertIntentSignalLabel(signal: string): string {
  const normalized = signal.trim().toLowerCase();
  if (!normalized) return signal;
  const known = SIGNAL_LABELS[normalized];
  if (known) return known;
  if (normalized.startsWith('metric.')) {
    const metric = normalized.slice('metric.'.length).replace(/[_-]+/g, ' ').trim();
    if (metric) {
      return `${metric.charAt(0).toUpperCase()}${metric.slice(1)} threshold`;
    }
  }
  return signal;
}

export function summarizeAlertIntentRule(rule: AlertIntentRule, signal?: string): string {
  const parts: string[] = [];
  if (rule.graceSeconds !== undefined) {
    parts.push(`Wait ${formatIntentDuration(rule.graceSeconds)}`);
  }
  if (rule.honorOperatorState === true) {
    parts.push('Quiet during maintenance');
  } else if (rule.honorOperatorState === false) {
    parts.push('Alerts during maintenance');
  }
  const supportsBackup = signal === undefined || signal === 'state.offline' || signal === '*';
  if (supportsBackup && rule.backupOffline !== undefined) {
    if (rule.backupOffline.enabled) {
      const post = formatIntentDuration(
        rule.backupOffline.postGraceSeconds ?? DEFAULT_BACKUP_POST_GRACE_SECONDS,
      );
      const max = formatIntentDuration(
        rule.backupOffline.maxDeferralSeconds ?? DEFAULT_BACKUP_MAX_DEFERRAL_SECONDS,
      );
      parts.push(`Wait longer during backups (${post} post, ${max} max)`);
    } else {
      parts.push('No extra wait during backups');
    }
  }
  return parts.length > 0 ? parts.join(' · ') : 'Custom override';
}

export function listAlertIntentResourceOverrides(
  document: AlertIntentPolicyDocument | null,
): SavedAlertIntentOverrideItem[] {
  if (!document?.resources) return [];
  const items: SavedAlertIntentOverrideItem[] = [];
  for (const [resourceId, signals] of Object.entries(document.resources)) {
    if (!resourceId.trim() || !signals) continue;
    for (const [signal, rule] of Object.entries(signals)) {
      if (!signal.trim() || !rule) continue;
      items.push({
        resourceId,
        signal,
        signalLabel: getAlertIntentSignalLabel(signal),
        rule,
        summary: summarizeAlertIntentRule(rule, signal),
      });
    }
  }
  return items.sort(
    (left, right) =>
      left.resourceId.localeCompare(right.resourceId) ||
      left.signalLabel.localeCompare(right.signalLabel),
  );
}

export function formatAlertIntentPolicySource(source?: string): string | null {
  const trimmed = source?.trim();
  if (!trimmed) return null;
  if (trimmed === 'factory' || trimmed.startsWith('factory.')) return 'built-in default';
  if (trimmed.startsWith('resources.')) return 'resource override';
  if (trimmed.startsWith('resourceTypes.')) {
    const typeKey = trimmed.slice('resourceTypes.'.length).split('.')[0]?.trim();
    if (!typeKey) return 'type default';
    return `${typeKey.replace(/[_-]+/g, ' ')} default`;
  }
  if (trimmed.startsWith('defaults.')) return 'global default';
  if (trimmed.startsWith('legacy')) return 'legacy timing rule';
  return trimmed.replace(/[_]+/g, ' ');
}

function intentPreviewSecondsToAlert(preview: AlertIntentPolicyPreview): number {
  const start = Date.parse(preview.firstMatchedAt ?? '');
  const eligible = Date.parse(preview.eligibleAt ?? '');
  return Number.isNaN(start) || Number.isNaN(eligible) ? 0 : Math.round((eligible - start) / 1000);
}

export function getAlertIntentPreviewPresentation(
  preview: AlertIntentPolicyPreview,
): AlertIntentPreviewPresentation {
  const tone: AlertIntentPreviewPresentation['tone'] =
    preview.status === 'would_activate'
      ? 'danger'
      : preview.status === 'pending_grace'
        ? 'warning'
        : 'info';

  const title = PREVIEW_STATUS_TITLES[preview.status] ?? preview.status.replace(/_/g, ' ');
  const reasonLabel = formatIntentPreviewReason(preview.reason, preview.effective.explicit);
  const parts = [reasonLabel, `${formatIntentDuration(preview.effective.graceSeconds)} wait`];
  // The preview starts its clock when it is asked, whatever is open right now,
  // so it says how long after a start it would alert, not a countdown.
  const alertsAfter = intentPreviewSecondsToAlert(preview);
  if (alertsAfter > preview.effective.graceSeconds) {
    parts.push(`alerts ${formatIntentDuration(alertsAfter)} after it starts`);
  }

  const provenanceParts: string[] = [];
  const graceSource = formatAlertIntentPolicySource(preview.effective.sources?.graceSeconds);
  if (graceSource) {
    provenanceParts.push(`Wait from ${graceSource}`);
  }
  const operatorSource = formatAlertIntentPolicySource(
    preview.effective.sources?.honorOperatorState,
  );
  if (preview.effective.honorOperatorState === false) {
    provenanceParts.push(
      operatorSource
        ? `Alerts during maintenance (${operatorSource})`
        : 'Alerts during maintenance',
    );
  } else if (operatorSource && operatorSource !== 'built-in default') {
    provenanceParts.push(`Quiet during maintenance (${operatorSource})`);
  }
  const backupSource = formatAlertIntentPolicySource(preview.effective.sources?.backupOffline);
  if (preview.effective.backupOffline && backupSource) {
    provenanceParts.push(
      `${preview.effective.backupOffline.enabled ? 'Longer backup wait on' : 'Longer backup wait off'} (${backupSource})`,
    );
  }

  const contexts: IntentPreviewContextItem[] = [];
  for (const context of preview.contexts ?? []) {
    if (!context.active) continue;
    const evidence = context.evidence?.trim();
    const expiresAt = formatIntentPreviewTimestamp(context.expiresAt) ?? undefined;
    if (context.kind === 'operator_state') {
      contexts.push({
        label: evidence ? `Monitoring mode: ${evidence}` : 'Monitoring mode is set',
        expiresAt,
      });
    } else if (context.kind === 'backup') {
      contexts.push({
        label:
          evidence === 'preview'
            ? 'Backup active (simulated preview)'
            : evidence
              ? `Backup active (${evidence})`
              : 'Backup active',
        expiresAt,
      });
    } else {
      const kindLabel = context.kind.replace(/_/g, ' ');
      const capitalized = kindLabel.charAt(0).toUpperCase() + kindLabel.slice(1);
      contexts.push({
        label: evidence ? `${capitalized}: ${evidence}` : capitalized,
        expiresAt,
      });
    }
  }

  const warnings = (preview.warnings ?? [])
    .map((warning) => warning.trim())
    .filter((warning) => warning.length > 0);

  return {
    tone,
    title,
    summaryLine: parts.join(' · '),
    sourceSummary: provenanceParts.length > 0 ? provenanceParts.join(' · ') : null,
    contexts,
    warnings,
  };
}

export function countAlertIntentResourceOverrides(
  document: AlertIntentPolicyDocument | null,
): number {
  if (!document?.resources) return 0;
  let total = 0;
  for (const signals of Object.values(document.resources)) {
    if (!signals) continue;
    total += Object.keys(signals).length;
  }
  return total;
}

export function getAlertIntentPolicySummary(document: AlertIntentPolicyDocument | null): string {
  if (!document) return '';
  const parts: string[] = [];
  const defaults = resolveAlertIntentDefaults(document);

  if (defaults.offlineGraceSeconds !== undefined) {
    parts.push(`Guests wait ${formatIntentDuration(defaults.offlineGraceSeconds)}`);
  }
  if (defaults.availabilityGraceSeconds !== undefined) {
    parts.push(`Availability waits ${formatIntentDuration(defaults.availabilityGraceSeconds)}`);
  }
  if (defaults.explicitOfflineHonorOperatorState === false) {
    parts.push('Alerts during maintenance');
  } else if (defaults.explicitOfflineHonorOperatorState === true) {
    parts.push('Quiet during maintenance');
  } else if (defaults.explicitAvailabilityHonorOperatorState === true) {
    parts.push('Quiet during maintenance');
  }
  if (
    defaults.explicitAvailabilityHonorOperatorState === false &&
    defaults.explicitOfflineHonorOperatorState !== false
  ) {
    parts.push('Availability alerts during maintenance');
  }
  if (defaults.backupOffline.enabled) {
    parts.push('Waits longer during backups');
  }
  const overrideCount = countAlertIntentResourceOverrides(document);
  if (overrideCount > 0) {
    parts.push(`${overrideCount} resource ${overrideCount === 1 ? 'override' : 'overrides'}`);
  }
  return parts.length > 0 ? parts.join(' · ') : 'Using the built-in delays';
}

export interface AlertIntentResourceOption {
  id: string;
  label: string;
}

const repeatedLabels = (options: readonly AlertIntentResourceOption[]): Set<string> => {
  const seen = new Set<string>();
  const repeated = new Set<string>();
  for (const { label } of options) (seen.has(label) ? repeated : seen).add(label);
  return repeated;
};

/**
 * Label every resource so no two options read the same: by the resource it
 * belongs to, then its cluster, and last the end of its id.
 */
export function buildAlertIntentResourceOptions(
  resources: readonly Resource[],
  qualifierFor: (resource: Resource) => string | null,
): AlertIntentResourceOption[] {
  let options = resources.map((resource) => {
    const qualifier = qualifierFor(resource);
    const name = getPreferredInfrastructureDisplayName(resource);
    return {
      id: resource.id,
      label: `${qualifier ? `${name} (${qualifier})` : name} · ${resource.type}`,
    };
  });
  const qualifiers: ReadonlyArray<(resource: Resource) => string | undefined> = [
    (resource) => resource.parentName,
    (resource) => resource.clusterId,
    (resource) => resource.id.slice(-6),
  ];
  for (const qualify of qualifiers) {
    const repeated = repeatedLabels(options);
    if (repeated.size === 0) break;
    options = options.map((option, index) => {
      const suffix = repeated.has(option.label) ? qualify(resources[index])?.trim() : '';
      return suffix ? { ...option, label: `${option.label} · ${suffix}` } : option;
    });
  }
  return options;
}
