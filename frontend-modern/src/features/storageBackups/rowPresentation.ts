import type { StorageRecord } from './models';
import { getServerNow } from '@/utils/relativeTimeClock';
import type { StatusIndicator, StatusIndicatorVariant } from '@/utils/status';
import {
  getStorageRecordIssueSummary,
  getStorageRecordStatus,
  getStorageRecordZfsPool,
} from './recordPresentation';
import { formatStorageStaleRefreshSentence, resolveStorageStaleAge } from './storageStaleAge';

const titleize = (value: string): string =>
  value
    .split(/[\s_-]+/)
    .filter(Boolean)
    .map((part) => part.charAt(0).toUpperCase() + part.slice(1).toLowerCase())
    .join(' ');

const getRecordDetails = (record: StorageRecord): Record<string, unknown> =>
  (record.details || {}) as Record<string, unknown>;

const getRecordStringDetail = (record: StorageRecord, key: string): string => {
  const value = getRecordDetails(record)[key];
  return typeof value === 'string' ? value.trim() : '';
};

export function getStoragePoolProtectionTextClass(record: StorageRecord): string {
  const label = getCompactStoragePoolProtectionLabel(record).trim().toLowerCase();
  if (record.rebuildInProgress) {
    return 'text-blue-700 dark:text-blue-300';
  }
  if (label === 'no parity') {
    return 'text-base-content';
  }
  if (record.protectionReduced || record.incidentCategory === 'recoverability') {
    return 'text-red-700 dark:text-red-300';
  }
  return 'text-base-content';
}

export function getStoragePoolIssueTextClass(record: StorageRecord): string {
  const severity = (record.incidentSeverity || record.health || '').trim().toLowerCase();
  if (severity === 'critical' || severity === 'offline') {
    return 'text-red-700 dark:text-red-300';
  }
  if (severity === 'warning') {
    return 'text-amber-700 dark:text-amber-300';
  }
  return 'text-base-content';
}

type StoragePoolStateTone = 'danger' | 'warning' | 'ok' | 'unknown';

// 'unavail', 'suspended' and 'removed' are zpool's own words for a pool that
// cannot be used, which Proxmox passes on unchanged.
const DANGER_STATE_LABELS = new Set([
  'critical',
  'faulted',
  'failed',
  'offline',
  'unavailable',
  'unavail',
  'suspended',
  'removed',
]);
const WARNING_STATE_LABELS = new Set(['warning', 'warn', 'degraded']);

const toneForStateLabel = (label: string): StoragePoolStateTone => {
  const normalized = label.trim().toLowerCase();
  if (DANGER_STATE_LABELS.has(normalized)) return 'danger';
  if (WARNING_STATE_LABELS.has(normalized)) return 'warning';
  return !normalized || ['—', 'unknown', 'disabled'].includes(normalized) ? 'unknown' : 'ok';
};

// One judgement of the State cell's word: the cell's colour and the pool
// drawer's status dot both read it, so the two cannot disagree.
export function getStoragePoolStateTone(record: StorageRecord): StoragePoolStateTone {
  const tone = toneForStateLabel(getStoragePoolStateLabel(record));
  return record.freshness === 'stale' && tone !== 'danger' ? 'warning' : tone;
}

export function getStoragePoolStateTextClass(record: StorageRecord): string {
  const tone = getStoragePoolStateTone(record);
  if (tone === 'danger') return 'text-red-700 dark:text-red-300';
  if (tone === 'warning') return 'text-amber-700 dark:text-amber-300';
  return 'text-base-content';
}

const STORAGE_POOL_STATE_VARIANTS: Record<StoragePoolStateTone, StatusIndicatorVariant> = {
  danger: 'danger',
  warning: 'warning',
  ok: 'success',
  unknown: 'muted',
};

const STORAGE_POOL_POLL_FAILED = 'Poll failed';

const hasStoragePoolCollectionFailure = (record: StorageRecord): boolean =>
  record.freshness === 'stale' && record.freshnessWarning === 'collection';

/** Only replace the generic stale label, never the pool's own health verdict. */
export function getStoragePoolDisplayStateLabel(record: StorageRecord): string {
  const label = getStoragePoolStateLabel(record);
  return label === 'Stale' && hasStoragePoolCollectionFailure(record)
    ? STORAGE_POOL_POLL_FAILED
    : label;
}

export function getStoragePoolInlineStaleLabel(record: StorageRecord): string {
  return hasStoragePoolCollectionFailure(record) ? STORAGE_POOL_POLL_FAILED : 'Stale data';
}

/** The pool drawer's status dot: the State cell's word and its judgement. */
export function getStoragePoolStateIndicator(record: StorageRecord): StatusIndicator {
  const label = getStoragePoolDisplayStateLabel(record);
  return {
    variant: STORAGE_POOL_STATE_VARIANTS[getStoragePoolStateTone(record)],
    label: label === '—' ? 'Unknown' : label,
  };
}

// The rebuild summary the backend promotes into the protection label is a
// sentence ("ZFS pool tank is resilvering (45.2%)"). The protection column is
// a badge, so a ZFS scan reads as the activity word, derived from the pool's
// own scan state (the same source the backend keys its risk reason on); the
// sentence stays available as the cell title. Non-ZFS rebuilds keep the label
// their platform supplies.
function getStoragePoolRebuildLabel(record: StorageRecord): string {
  const pool = getStorageRecordZfsPool(record);
  if (!pool) return '';
  const scan = `${pool.scanDetails?.function || ''} ${pool.scan || ''}`.toLowerCase();
  const percentage = pool.scanDetails?.percentage;
  const progress =
    typeof percentage === 'number' && Number.isFinite(percentage) && percentage > 0
      ? ` ${Math.round(percentage)}%`
      : '';
  if (scan.includes('resilver')) return `Resilvering${progress}`;
  if (scan.includes('scrub')) return `Scrubbing${progress}`;
  return '';
}

export function getCompactStoragePoolProtectionLabel(record: StorageRecord): string {
  const label = (record.protectionLabel || '').trim();
  if (record.rebuildInProgress) {
    return getStoragePoolRebuildLabel(record) || label || '—';
  }
  if (record.protectionReduced) {
    return label || '—';
  }
  if (label && label.toLowerCase() !== 'healthy') {
    return label;
  }
  return '—';
}

export function getStoragePoolStateLabel(record: StorageRecord): string {
  const status = getRecordStringDetail(record, 'status');
  const poolState = getStorageRecordZfsPool(record)?.state;
  // A healthy pool does not make storage usable that Proxmox has offline or
  // switched off.
  const poolHidesOutage =
    poolState?.toUpperCase() === 'ONLINE' && ['offline', 'disabled'].includes(status.toLowerCase());
  const raw =
    getRecordStringDetail(record, 'arrayState') || (poolHidesOutage ? '' : poolState) || status;
  if (record.freshness === 'stale') {
    const explicit = raw || (record.statusLabel || '').trim();
    if (explicit) {
      const label = titleize(explicit);
      const tone = toneForStateLabel(label);
      if (tone === 'danger' || tone === 'warning') return label;
    } else if (record.health === 'critical' || record.health === 'offline') {
      return titleize(record.health);
    }
    return 'Stale';
  }
  const label = raw || getStorageRecordStatus(record);
  return label ? titleize(label) : '—';
}

export function getStoragePoolStaleAge(
  record: StorageRecord,
  nowMs = getServerNow(),
): string | null {
  if (record.freshness !== 'stale') return null;
  const rawObservedAt =
    record.freshnessObservedAt !== undefined ? record.freshnessObservedAt : record.observedAt;
  return resolveStorageStaleAge(rawObservedAt, record.freshnessReportedAge, nowMs);
}

export function getStoragePoolStaleDetail(record: StorageRecord, nowMs = getServerNow()): string {
  if (record.freshness !== 'stale') return '';
  const rawObservedAt =
    record.freshnessObservedAt !== undefined ? record.freshnessObservedAt : record.observedAt;
  const age = formatStorageStaleRefreshSentence(rawObservedAt, record.freshnessReportedAge, nowMs);
  const error = record.freshnessError?.trim() ? ` ${record.freshnessError.trim()}` : '';
  const failed = hasStoragePoolCollectionFailure(record) ? `${STORAGE_POOL_POLL_FAILED}. ` : '';
  return `${failed}Retained last-known storage values.${age}${error}`;
}

export function shouldShowStoragePoolInlineStaleCue(
  record: StorageRecord,
  hasAlertHeadline: boolean,
): boolean {
  return (
    record.freshness === 'stale' &&
    (hasAlertHeadline || getStoragePoolStateLabel(record).toLowerCase() !== 'stale')
  );
}

export function getStoragePoolStateTitle(record: StorageRecord, nowMs = getServerNow()): string {
  if (record.freshness === 'stale') {
    return getStoragePoolStaleDetail(record, nowMs);
  }
  const label = getStoragePoolStateLabel(record);
  const summary =
    getCompactStoragePoolIssueSummary(record).trim() || getStorageRecordIssueSummary(record).trim();
  if (summary && summary.toLowerCase() !== 'healthy' && label.toLowerCase() !== 'started') {
    return summary;
  }
  return label === '—' ? '' : label;
}

export function getCompactStoragePoolProtectionTitle(record: StorageRecord): string {
  const label = getCompactStoragePoolProtectionLabel(record);
  if (label === '—') return '';
  const protectionSummary = (record.protectionSummary || '').trim();
  if (protectionSummary && protectionSummary.toLowerCase() !== label.toLowerCase()) {
    return protectionSummary;
  }
  if (record.protectionReduced || record.rebuildInProgress) {
    const issueSummary = getStorageRecordIssueSummary(record).trim();
    if (issueSummary && issueSummary.toLowerCase() !== 'healthy') {
      return issueSummary;
    }
  }
  // When the badge shows a derived word, the platform's full label is the title.
  const fullLabel = (record.protectionLabel || '').trim();
  return fullLabel && fullLabel.toLowerCase() !== label.toLowerCase() ? fullLabel : label;
}

export function getCompactStoragePoolImpactLabel(record: StorageRecord): string {
  if (
    (record.consumerCount || 0) > 0 ||
    (record.protectedWorkloadCount || 0) > 0 ||
    (record.affectedDatastoreCount || 0) > 0
  ) {
    return (record.impactSummary || '').trim() || '—';
  }
  return '—';
}

export function getCompactStoragePoolIssueLabel(record: StorageRecord): string {
  const label = (record.issueLabel || '').trim();
  const protection = getCompactStoragePoolProtectionLabel(record).trim();
  if (label && label.toLowerCase() !== 'healthy') {
    if (protection && protection !== '—' && protection.toLowerCase() === label.toLowerCase()) {
      return '—';
    }
    return label;
  }
  const pool = getStorageRecordZfsPool(record);
  if (pool?.state && pool.state !== 'ONLINE') {
    return pool.state;
  }
  const normalizedStatus = (record.statusLabel || '').trim().toLowerCase();
  if (
    normalizedStatus &&
    !['online', 'available', 'running', 'healthy'].includes(normalizedStatus)
  ) {
    return record.statusLabel || 'Issue';
  }
  return '—';
}

export function getCompactStoragePoolIssueSummary(record: StorageRecord): string {
  if (getCompactStoragePoolIssueLabel(record) === '—') return '';
  const summary = getStorageRecordIssueSummary(record).trim();
  if (summary && summary.toLowerCase() !== 'healthy') {
    return summary;
  }
  const pool = getStorageRecordZfsPool(record);
  if (!pool) return '';
  const errorParts: string[] = [];
  if ((pool.readErrors || 0) > 0) errorParts.push(`${pool.readErrors} read`);
  if ((pool.writeErrors || 0) > 0) errorParts.push(`${pool.writeErrors} write`);
  if ((pool.checksumErrors || 0) > 0) errorParts.push(`${pool.checksumErrors} checksum`);
  return errorParts.length > 0 ? `${errorParts.join(', ')} errors` : '';
}
