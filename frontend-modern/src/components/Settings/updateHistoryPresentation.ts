import type { UpdateHistoryEntry } from '@/api/updates';

export type UpdateHistoryFailureCategory =
  | 'interrupted'
  | 'disk_space'
  | 'download'
  | 'signature'
  | 'checksum'
  | 'extract'
  | 'validation'
  | 'backup'
  | 'apply'
  | 'staging'
  | 'restart'
  | 'unknown';

export interface UpdateHistoryFailurePresentation {
  category: UpdateHistoryFailureCategory;
  /** Short stage/cause badge label, or null when unclassifiable so we do not invent a stage. */
  label: string | null;
  /** Server-recorded failure explanation to render inline. */
  message: string;
  /** Optional extra diagnostic details when distinct from the primary message. */
  details?: string;
}

const FAILURE_CATEGORY_LABELS: Record<Exclude<UpdateHistoryFailureCategory, 'unknown'>, string> = {
  interrupted: 'Interrupted',
  disk_space: 'Disk space',
  download: 'Download',
  signature: 'Signature check',
  checksum: 'Checksum check',
  extract: 'Extraction',
  validation: 'Pre-install check',
  backup: 'Backup',
  apply: 'Install',
  staging: 'Staging',
  restart: 'Restart',
};

// Mirrors internal/telemetry/update_failure_category.go so the operator UI and
// telemetry classify updater stage wrappers identically.
const UPDATE_FAILURE_STAGE_PREFIXES: readonly {
  prefix: string;
  category: Exclude<UpdateHistoryFailureCategory, 'interrupted' | 'restart' | 'unknown'>;
}[] = [
  { prefix: 'failed to create temp directory:', category: 'staging' },
  { prefix: 'failed to download update:', category: 'download' },
  { prefix: 'signature verification failed:', category: 'signature' },
  { prefix: 'checksum verification failed:', category: 'checksum' },
  { prefix: 'failed to size update archive:', category: 'extract' },
  { prefix: 'insufficient disk space for update extraction:', category: 'disk_space' },
  { prefix: 'failed to extract update:', category: 'extract' },
  { prefix: 'new binary failed pre-install validation:', category: 'validation' },
  { prefix: 'failed to create backup:', category: 'backup' },
  { prefix: 'failed to apply update:', category: 'apply' },
];

const FREE_SPACE_SHORTFALL_PATTERN = /\bneeds? [0-9]+(?:\.[0-9]+)? (?:b|kib|mib|gib|tib) free\b/;

function showsDiskExhaustion(lowerText: string): boolean {
  return (
    lowerText.includes('no space left on device') ||
    lowerText.includes('disk quota exceeded') ||
    lowerText.includes('insufficient disk space') ||
    lowerText.includes('not enough disk space') ||
    FREE_SPACE_SHORTFALL_PATTERN.test(lowerText)
  );
}

function classifyUnstagedFailureText(lowerText: string): UpdateHistoryFailureCategory {
  if (lowerText.includes('signature')) return 'signature';
  if (lowerText.includes('checksum')) return 'checksum';
  if (lowerText.includes('download')) return 'download';
  if (lowerText.includes('disk space') || lowerText.includes('insufficient disk')) {
    return 'disk_space';
  }
  if (lowerText.includes('extract') || lowerText.includes('archive')) return 'extract';
  if (lowerText.includes('backup')) return 'backup';
  if (lowerText.includes('apply')) return 'apply';
  if (lowerText.includes('restart')) return 'restart';
  return 'unknown';
}

function classifyUpdateHistoryFailureCategory(
  code: string,
  message: string,
  details: string,
): UpdateHistoryFailureCategory {
  if (code.toLowerCase() === 'interrupted') {
    return 'interrupted';
  }

  const lowerMessage = message.toLowerCase();
  const messageDiskExhausted = showsDiskExhaustion(lowerMessage);
  for (const stage of UPDATE_FAILURE_STAGE_PREFIXES) {
    if (!lowerMessage.startsWith(stage.prefix)) continue;
    return messageDiskExhausted ? 'disk_space' : stage.category;
  }

  const combinedLower = [code, message, details].filter(Boolean).join(' ').toLowerCase();
  if (showsDiskExhaustion(combinedLower)) {
    return 'disk_space';
  }
  return classifyUnstagedFailureText(combinedLower);
}

export function describeUpdateHistoryFailure(
  entry: Pick<UpdateHistoryEntry, 'action' | 'error'>,
): UpdateHistoryFailurePresentation | null {
  const error = entry.error;
  if (!error) return null;

  const code = error.code?.trim() ?? '';
  const rawMessage = error.message?.trim() ?? '';
  const rawDetails = error.details?.trim() ?? '';

  if (!rawMessage && !rawDetails && !code) {
    return null;
  }

  const fallbackMessage =
    code.toLowerCase() === 'interrupted'
      ? entry.action === 'rollback'
        ? 'Pulse stopped before this rollback finished.'
        : 'Pulse stopped before this update finished.'
      : code;

  const message = rawMessage || rawDetails || fallbackMessage;
  const details = rawMessage && rawDetails && rawDetails !== rawMessage ? rawDetails : undefined;
  const category = classifyUpdateHistoryFailureCategory(code, rawMessage, rawDetails);

  return {
    category,
    label: category === 'unknown' ? null : FAILURE_CATEGORY_LABELS[category],
    message,
    details,
  };
}
