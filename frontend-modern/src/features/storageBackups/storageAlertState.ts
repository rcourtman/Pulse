import type { Alert } from '@/types/api';
import type { StorageRecord } from './models';

export type StorageAlertRowState = {
  hasAlert: boolean;
  alertCount: number;
  severity: 'critical' | 'warning' | 'info' | null;
  hasUnacknowledgedAlert: boolean;
  unacknowledgedCount: number;
  acknowledgedCount: number;
  hasAcknowledgedOnlyAlert: boolean;
  // Why the row is highlighted, from its most severe open alert, so the
  // colour on the row always comes with a reason.
  headline?: string | null;
  headlineCompact?: string | null;
};

export const EMPTY_STORAGE_ALERT_STATE: StorageAlertRowState = {
  hasAlert: false,
  alertCount: 0,
  severity: null,
  hasUnacknowledgedAlert: false,
  unacknowledgedCount: 0,
  acknowledgedCount: 0,
  hasAcknowledgedOnlyAlert: false,
  headline: null,
  headlineCompact: null,
};

export const asStorageAlertRecord = (value: unknown): Record<string, Alert> => {
  if (!value) return {};

  if (Array.isArray(value)) {
    return value.reduce<Record<string, Alert>>((acc, alert) => {
      if (alert && typeof alert === 'object' && typeof (alert as Alert).id === 'string') {
        acc[(alert as Alert).id] = alert as Alert;
      }
      return acc;
    }, {});
  }

  if (typeof value !== 'object') return {};
  return value as Record<string, Alert>;
};

export const storageAlertSeverityWeight = (
  value: 'critical' | 'warning' | 'info' | null,
): number => {
  if (value === 'critical') return 3;
  if (value === 'warning') return 2;
  if (value === 'info') return 1;
  return 0;
};

// ZFS alerts name the pool or device inside the storage they are about:
// "<storage id>/zfs-pool:<pool>/device:<device>" (internal/alerts/storage.go).
export const getAlertStorageId = (alert: Alert): string =>
  alert.resourceId?.split('/zfs-pool:')[0] ?? '';

export const getStorageRecordAlertResourceIds = (record: StorageRecord): string[] => {
  const refs = record.refs || {};
  const details = (record.details || {}) as Record<string, unknown>;
  const detailNode = typeof details.node === 'string' ? details.node.trim() : '';
  const detailInstance =
    typeof refs.platformEntityId === 'string' ? refs.platformEntityId.trim() : '';
  const derivedLegacyId =
    detailInstance && detailNode && record.name
      ? `${detailInstance}-${detailNode}-${record.name}`
      : '';

  return Array.from(
    new Set(
      [record.id, refs.resourceId, derivedLegacyId, ...(record.absorbedAlertResourceIds ?? [])]
        .filter((value): value is string => typeof value === 'string')
        .map((value) => value.trim())
        .filter((value) => value.length > 0),
    ),
  );
};
