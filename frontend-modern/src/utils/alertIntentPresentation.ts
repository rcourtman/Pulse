import type {
  AlertIntentPolicyDocument,
  AlertIntentPolicyPreview,
} from '@/api/alertIntentPolicies';

const SECONDS_PER_MINUTE = 60;
const SECONDS_PER_HOUR = 60 * SECONDS_PER_MINUTE;
const SECONDS_PER_DAY = 24 * SECONDS_PER_HOUR;

export interface IntentPreviewTimestamp {
  raw: string;
  display: string;
  utcTitle: string;
}

export interface IntentPreviewContextItem {
  label: string;
  expiresAt?: IntentPreviewTimestamp;
}

export interface AlertIntentPreviewPresentation {
  tone: 'danger' | 'info' | 'warning';
  title: string;
  summaryLine: string;
  contexts: IntentPreviewContextItem[];
  warnings: string[];
}

const PREVIEW_STATUS_TITLES: Record<AlertIntentPolicyPreview['status'], string> = {
  would_activate: 'Would activate alert',
  pending_grace: 'Waiting in grace period',
  expected_transient: 'Suppressed as expected transient',
  clear: 'Condition clear',
};

const PREVIEW_REASON_LABELS: Record<string, string> = {
  condition_clear: 'Alert condition is currently clear',
  operator_maintenance: 'Active maintenance window',
  operator_retired: 'Resource is retired from monitoring',
  operator_muted: 'Resource alerts are muted',
  operator_expected_offline: 'Resource is marked expected offline',
  backup_active: 'Backup is active',
  backup_grace_cap_exceeded: 'Backup deferral cap exceeded',
  grace_period: 'Inside grace window',
  eligible: 'Grace period satisfied',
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
    return explicit === false ? 'No explicit grace policy configured' : 'Policy evaluated';
  }
  const known = PREVIEW_REASON_LABELS[normalized];
  if (known) {
    return known;
  }
  const spaced = normalized.replace(/_/g, ' ');
  return spaced.charAt(0).toUpperCase() + spaced.slice(1);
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
  const parts = [reasonLabel, `${formatIntentDuration(preview.effective.graceSeconds)} grace`];
  if (preview.remainingSeconds && preview.remainingSeconds > 0) {
    parts.push(`${formatIntentDuration(preview.remainingSeconds)} remaining`);
  }

  const contexts: IntentPreviewContextItem[] = [];
  for (const context of preview.contexts ?? []) {
    if (!context.active) continue;
    const evidence = context.evidence?.trim();
    const expiresAt = formatIntentPreviewTimestamp(context.expiresAt) ?? undefined;
    if (context.kind === 'operator_state') {
      contexts.push({
        label: evidence ? `Operator state: ${evidence}` : 'Active operator state',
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
  const offline =
    document.resourceTypes?.guest?.['state.offline'] ?? document.defaults?.['state.offline'] ?? {};
  const availability = document.defaults?.['incident.availability'] ?? {};

  if (offline.graceSeconds !== undefined) {
    parts.push(`Guest offline grace ${formatIntentDuration(offline.graceSeconds)}`);
  }
  if (availability.graceSeconds !== undefined) {
    parts.push(`Availability grace ${formatIntentDuration(availability.graceSeconds)}`);
  }
  if (offline.honorOperatorState) {
    parts.push('Honors operator state');
  }
  if (offline.backupOffline?.enabled) {
    parts.push('Backup-aware deferral');
  }
  const overrideCount = countAlertIntentResourceOverrides(document);
  if (overrideCount > 0) {
    parts.push(`${overrideCount} resource ${overrideCount === 1 ? 'override' : 'overrides'}`);
  }
  return parts.length > 0 ? parts.join(' · ') : 'Using inherited alert behavior';
}
