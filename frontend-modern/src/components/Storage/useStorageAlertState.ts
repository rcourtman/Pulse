import { Accessor, createMemo } from 'solid-js';
import type { StorageRecord } from '@/features/storageBackups/models';
import type { Alert } from '@/types/api';
import {
  asStorageAlertRecord,
  getAlertStorageId,
  EMPTY_STORAGE_ALERT_STATE,
  getStorageRecordAlertResourceIds,
  type StorageAlertRowState,
} from '@/features/storageBackups/storageAlertState';
import { getAlertStylesForAlerts } from '@/utils/alerts';
import {
  describeStorageAlertHeadline,
  pickStorageHeadlineAlert,
} from '@/features/storageBackups/storageRowAlertPresentation';

type UseStorageAlertStateOptions = {
  records: Accessor<StorageRecord[]>;
  activeAlerts: Accessor<unknown> | unknown;
  alertsEnabled: Accessor<boolean>;
};

const ALERT_LEVEL_RANK: Record<Alert['level'], number> = { critical: 0, warning: 1, info: 2 };

const sortAlertsBySeverity = (alerts: Alert[]): Alert[] =>
  [...alerts].sort(
    (a, b) =>
      (ALERT_LEVEL_RANK[a.level] ?? 3) - (ALERT_LEVEL_RANK[b.level] ?? 3) ||
      Date.parse(a.startTime) - Date.parse(b.startTime),
  );

export const useStorageAlertState = (options: UseStorageAlertStateOptions) => {
  // One match per row: the alerts that tint and explain a row are the alerts
  // its drawer lists under Needs attention.
  const alertsByRecordId = createMemo<Record<string, Alert[]>>(() => {
    const byRecordId: Record<string, Alert[]> = {};
    if (!options.alertsEnabled()) return byRecordId;
    const activeAlerts = asStorageAlertRecord(
      typeof options.activeAlerts === 'function'
        ? (options.activeAlerts as Accessor<unknown>)()
        : options.activeAlerts,
    );
    const alertsByStorageId = new Map<string, Alert[]>();
    for (const alert of Object.values(activeAlerts)) {
      const storageId = getAlertStorageId(alert);
      alertsByStorageId.set(storageId, [...(alertsByStorageId.get(storageId) ?? []), alert]);
    }
    for (const record of options.records()) {
      byRecordId[record.id] = sortAlertsBySeverity(
        getStorageRecordAlertResourceIds(record).flatMap((id) => alertsByStorageId.get(id) ?? []),
      );
    }
    return byRecordId;
  });

  const alertStateByRecordId = createMemo<Record<string, StorageAlertRowState>>(() => {
    const byRecordId: Record<string, StorageAlertRowState> = {};
    for (const [recordId, alerts] of Object.entries(alertsByRecordId())) {
      const styles = getAlertStylesForAlerts(alerts);
      const headlineAlert = pickStorageHeadlineAlert(alerts);
      byRecordId[recordId] = {
        hasAlert: styles.hasAlert,
        alertCount: styles.alertCount,
        severity: styles.severity,
        hasUnacknowledgedAlert: styles.hasUnacknowledgedAlert,
        unacknowledgedCount: styles.unacknowledgedCount,
        acknowledgedCount: styles.acknowledgedCount,
        hasAcknowledgedOnlyAlert: styles.hasAcknowledgedOnlyAlert,
        headline: headlineAlert ? describeStorageAlertHeadline(headlineAlert) : null,
        headlineCompact: headlineAlert
          ? describeStorageAlertHeadline(headlineAlert, { compact: true })
          : null,
      };
    }
    return byRecordId;
  });

  const getRecordAlertState = (recordId: string): StorageAlertRowState =>
    alertStateByRecordId()[recordId] || EMPTY_STORAGE_ALERT_STATE;

  const getRecordAlerts = (recordId: string): Alert[] => alertsByRecordId()[recordId] ?? [];

  return {
    alertStateByRecordId,
    getRecordAlertState,
    getRecordAlerts,
  };
};
