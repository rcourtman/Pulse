import type { ProtectionPosture, ProtectionPosturePolicy } from '@/types/recovery';
import type { WorkloadCoverageRow } from './proxmoxBackupRecoveryModel';
import { formatPostureWindow } from './proxmoxBackupsTablePresentation';

// The Backups page answers "is everything backed up?" with one sentence, then
// lists what is not, grouped by the server's posture reason so 700 guests with
// overdue verification read as one line instead of 700 amber rows.

export type BackupVerdictTone = 'protected' | 'attention' | 'unprotected' | 'unknown' | 'checking';
export type BackupExceptionTone = 'attention' | 'unprotected' | 'unknown';

export interface BackupExceptionGroup {
  /** The posture reason, or the bare state when the assessment named none. */
  key: string;
  label: string;
  tone: BackupExceptionTone;
  rows: WorkloadCoverageRow[];
}

export interface BackupVerdict {
  headline: string;
  tone: BackupVerdictTone;
  rated: number;
  protected: number;
  excluded?: number;
  checking: number;
  notEvaluated: number;
  exceptions: BackupExceptionGroup[];
}

// Short, plain words: on a phone the label shares one line with its count.
const reasonLabel = (reason: string, policy: ProtectionPosturePolicy | null): string | null => {
  switch (reason) {
    case 'source-failed':
      return 'Last backup failed';
    case 'backup-future-dated':
      return 'Backup dated in the future';
    case 'stale': {
      const seconds = policy?.freshnessWindowSeconds ?? 0;
      return Number.isFinite(seconds) && seconds > 0
        ? `No backup in ${formatPostureWindow(seconds)}`
        : 'Backup overdue';
    }
    case 'verification-future-dated':
      return 'Verification dated in the future';
    case 'verification-overdue':
      return 'Not verified recently';
    case 'history-partial':
      return 'Backup history partly unreadable';
    case 'history-unreadable':
      return 'Backup history unreadable';
    case 'no-history':
      return 'Backup status unknown';
    case 'snapshots-only':
      return 'Only guest snapshots';
    case 'no-backup':
      return 'No successful backup';
    default:
      return null;
  }
};

const STATE_FALLBACK_LABEL: Record<BackupExceptionTone, string> = {
  attention: 'Needs attention',
  unprotected: 'Not protected',
  unknown: 'Status unknown',
};

const isExceptionTone = (key: string): key is BackupExceptionTone =>
  key === 'attention' || key === 'unprotected' || key === 'unknown';

// Guests with their own backup age limit can share the overdue group with
// guests on the shared one. Name a limit only when it is true of every row.
const overdueGroupLabel = (
  rows: readonly WorkloadCoverageRow[],
  policy: ProtectionPosturePolicy | null,
): string => {
  const windows = new Set(
    rows.map(
      (row) => row.protectionPosture?.freshnessWindowSeconds ?? policy?.freshnessWindowSeconds ?? 0,
    ),
  );
  const [seconds] = windows;
  return windows.size === 1 && seconds > 0
    ? `No backup in ${formatPostureWindow(seconds)}`
    : 'Backup overdue';
};

/** A group's name even when no guest is in it, so a filter for it stays readable. */
export const backupExceptionGroupLabel = (
  key: string,
  policy: ProtectionPosturePolicy | null,
): string => reasonLabel(key, policy) ?? (isExceptionTone(key) ? STATE_FALLBACK_LABEL[key] : key);

// The task result and the currently listed restore points can both differ
// from the workload-wide assessment. Older assessments may supply only prose.
export const unprotectedBackupReason = (row: WorkloadCoverageRow): string | null => {
  if (row.posture !== 'unprotected') return null;
  const assessment = row.protectionPosture;
  return (
    reasonLabel(assessment?.reason ?? '', null) ??
    (assessment?.explanation?.trim() || 'Protection reason not reported')
  );
};

// Each server reason belongs to exactly one state. A reason this build does
// not know, or an assessment stored before reasons existed, falls back to a
// group per state rather than being dropped or guessed.
export const backupExceptionGroupKey = (row: WorkloadCoverageRow): string | null => {
  if (row.posture !== 'attention' && row.posture !== 'unprotected' && row.posture !== 'unknown') {
    return null;
  }
  const reason = row.protectionPosture?.reason;
  return reason && reasonLabel(reason, null) ? reason : row.posture;
};

// A phone row has room for a word or two. The full reason stays in the row's
// title and expansion, and Backup health names it in full.
const COMPACT_REASON_LABEL: Record<string, string> = {
  'source-failed': 'Failed',
  'backup-future-dated': 'Bad date',
  stale: 'Overdue',
  'verification-future-dated': 'Bad date',
  'verification-overdue': 'Verify late',
  'history-partial': 'Partial',
  'history-unreadable': "Can't read",
  'no-history': 'Unknown',
  'snapshots-only': 'Snapshots',
  'no-backup': 'No backup',
};

export const compactBackupReasonLabel = (row: WorkloadCoverageRow): string | null => {
  const key = backupExceptionGroupKey(row);
  return key ? (COMPACT_REASON_LABEL[key] ?? null) : null;
};

const TONE_ORDER: Record<BackupExceptionTone, number> = {
  unprotected: 0,
  attention: 1,
  unknown: 2,
};

export function buildBackupVerdict(
  rows: readonly WorkloadCoverageRow[],
  policy: ProtectionPosturePolicy | null,
): BackupVerdict {
  let protectedCount = 0;
  let excluded = 0;
  let checking = 0;
  let notEvaluated = 0;
  let hasUnprotected = false;
  let hasAttention = false;
  const groups = new Map<string, BackupExceptionGroup>();
  for (const row of rows) {
    if (row.isOrphaned) continue;
    if (row.posture === 'protected') protectedCount += 1;
    else if (row.posture === 'excluded') excluded += 1;
    else if (row.posture === 'checking') checking += 1;
    else if (row.posture === 'not-evaluated') notEvaluated += 1;
    const key = backupExceptionGroupKey(row);
    if (!key) continue;
    const tone = row.posture as BackupExceptionTone;
    hasUnprotected ||= tone === 'unprotected';
    hasAttention ||= tone === 'attention';
    let group = groups.get(key);
    if (!group) {
      group = {
        key,
        label: backupExceptionGroupLabel(key, policy),
        tone,
        rows: [],
      };
      groups.set(key, group);
    }
    group.rows.push(row);
  }

  const overdue = groups.get('stale');
  if (overdue) overdue.label = overdueGroupLabel(overdue.rows, policy);

  const exceptions = [...groups.values()].sort(
    (a, b) =>
      TONE_ORDER[a.tone] - TONE_ORDER[b.tone] ||
      b.rows.length - a.rows.length ||
      a.label.localeCompare(b.label),
  );
  for (const group of exceptions) {
    group.rows.sort((a, b) => a.workload.label.localeCompare(b.workload.label));
  }
  const exceptionCount = exceptions.reduce((sum, group) => sum + group.rows.length, 0);
  const rated = protectedCount + exceptionCount;
  const hasUnrated = checking > 0 || notEvaluated > 0;

  let headline: string;
  let tone: BackupVerdictTone;
  if (rated === 0) {
    headline =
      checking > 0
        ? 'Checking backups…'
        : excluded > 0 && notEvaluated === 0
          ? excluded === 1
            ? '1 excluded from coverage'
            : `All ${excluded} excluded`
          : 'Nothing to rate yet';
    tone = checking > 0 ? 'checking' : 'unknown';
  } else if (exceptionCount === 0 && !hasUnrated) {
    headline = rated === 1 ? '1 of 1 protected' : `All ${rated} protected`;
    tone = 'protected';
  } else {
    const scope = hasUnrated ? ` rated workload${rated === 1 ? '' : 's'}` : '';
    headline = `${protectedCount} of ${rated}${scope} protected`;
    // Pending work qualifies an otherwise healthy subset. It must not
    // downgrade a known exception or turn an unevaluated target into a fault.
    tone = hasUnprotected
      ? 'unprotected'
      : hasAttention
        ? 'attention'
        : exceptionCount === 0 && checking > 0
          ? 'checking'
          : 'unknown';
  }

  return {
    headline,
    tone,
    rated,
    protected: protectedCount,
    excluded,
    checking,
    notEvaluated,
    exceptions,
  };
}

export interface ProtectionSummary {
  headline: string;
  tone: BackupVerdictTone;
  protected: number;
  exceptions: Array<{ id: string; label: string; tone: BackupExceptionTone; count: number }>;
}

/** The Backups page's sentence from the server's assessments alone, for a page with no inventory. */
export function summarizeProtection(
  postures: readonly ProtectionPosture[],
  policy: ProtectionPosturePolicy | null,
): ProtectionSummary {
  // The verdict reads only these fields of a row.
  const rows = postures.map(
    (posture) =>
      ({
        posture: posture.state,
        protectionPosture: posture,
        isOrphaned: false,
        workload: { label: posture.subjectResourceId },
      }) as WorkloadCoverageRow,
  );
  const verdict = buildBackupVerdict(rows, policy);
  return {
    headline: verdict.headline,
    tone: verdict.tone,
    protected: verdict.protected,
    exceptions: verdict.exceptions.map(({ key, label, tone, rows: affected }) => ({
      id: key,
      label,
      tone,
      count: affected.length,
    })),
  };
}
