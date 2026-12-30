import { createEffect, createMemo, createSignal, onCleanup, type Accessor } from 'solid-js';
import { unwrap } from 'solid-js/store';

import { AlertsAPI } from '@/api/alerts';
import { t } from '@/i18n';
import { eventBus } from '@/stores/events';
import { notificationStore } from '@/stores/notifications';
import type { Alert, AlertDeliveryDiagnosis } from '@/types/api';
import type { OperationalRecord } from '@/types/operationalTrust';
import { getAlertOverviewSnoozeFailureNotification } from '@/utils/alertOverviewPresentation';
import { getOrgID } from '@/utils/apiClient';
import { logger } from '@/utils/logger';
import { getServerNow } from '@/utils/relativeTimeClock';

import { getCanonicalAlertId } from './identity';

function recordForSnooze(alert: Alert, until: string, now: string): OperationalRecord {
  const existing = alert.operationalRecord;
  const id = getCanonicalAlertId(alert);
  return {
    ...existing,
    id: existing?.id ?? `alert:${id}`,
    canonicalSpecId: existing?.canonicalSpecId ?? alert.type,
    subjectResourceId: existing?.subjectResourceId ?? alert.resourceId,
    state: 'suppressed',
    severity: existing?.severity ?? alert.level ?? 'unknown',
    firstObservedAt: existing?.firstObservedAt ?? alert.startTime,
    lastObservedAt: existing?.lastObservedAt ?? alert.lastSeen ?? alert.startTime,
    stateChangedAt: now,
    suppression: { at: now, by: 'current-user', reason: 'user_snooze', expiresAt: until },
    evidenceIds: existing?.evidenceIds ?? [],
    causeKey: existing?.causeKey ?? id,
    relatedResourceIds: existing?.relatedResourceIds ?? [],
  };
}

export function isAlertSnoozed(alert: Alert, now = getServerNow()): boolean {
  const suppression = alert.operationalRecord?.suppression;
  if (alert.operationalRecord?.state !== 'suppressed' || !suppression?.expiresAt) return false;
  const expiry = Date.parse(suppression.expiresAt);
  return Number.isFinite(expiry) && expiry > now;
}

// Live updates carry no operational record, so an alert they rewrote no longer
// says whether it is snoozed. Its delivery diagnosis still does.
function withDiagnosedSnooze(alert: Alert, diagnosis: AlertDeliveryDiagnosis | undefined): Alert {
  if (alert.operationalRecord || diagnosis?.reason !== 'snoozed' || !diagnosis.suppressedUntil) {
    return alert;
  }
  return {
    ...alert,
    operationalRecord: recordForSnooze(alert, diagnosis.suppressedUntil, alert.startTime),
  };
}

export type SnoozeResult = { kind: 'success' | 'error'; message: string };
type ReportInPlace = (result: SnoozeResult) => boolean;

export function useAlertSnoozeState(props: {
  alerts: Accessor<Alert[]>;
  deliveryDiagnoses?: Accessor<Record<string, AlertDeliveryDiagnosis>>;
  // Reads the diagnoses again once the server has accepted a change.
  refreshDeliveryDiagnoses?: () => Promise<void>;
  updateAlert: (alertIdentifier: string, updates: Partial<Alert>) => void;
}) {
  type SnoozeOverride = { record?: OperationalRecord; baseline?: OperationalRecord };
  const [overrides, setOverrides] = createSignal<Record<string, SnoozeOverride>>({});
  const [processing, setProcessing] = createSignal<Set<string>>(new Set());

  // Responses from a retired scope (organization switch or view unmount) must
  // neither mutate the replacement scope's shared alert store nor surface stale
  // notifications, since distinct organizations can share alert identifiers.
  let disposed = false;
  let scopeVersion = 0;
  const unsubscribeOrgSwitched = eventBus.on('org_switched', () => {
    scopeVersion += 1;
    setOverrides({});
    setProcessing(new Set<string>());
  });
  onCleanup(() => {
    disposed = true;
    scopeVersion += 1;
    unsubscribeOrgSwitched();
  });

  const effectiveAlerts = createMemo(() =>
    props.alerts().map((alert) => {
      const id = getCanonicalAlertId(alert);
      return Object.prototype.hasOwnProperty.call(overrides(), id)
        ? { ...alert, operationalRecord: overrides()[id].record }
        : withDiagnosedSnooze(alert, props.deliveryDiagnoses?.()[id]);
    }),
  );

  // The optimistic record only bridges the request to the shared alert-state
  // update. Once that source advances beyond the baseline, it resumes sole
  // ownership so websocket expiry and server-normalized actor data cannot be
  // masked by a stale local override.
  createEffect(() => {
    const incoming = props.alerts();
    const current = overrides();
    let next: Record<string, SnoozeOverride> | undefined;
    for (const [id, override] of Object.entries(current)) {
      const alert = incoming.find((candidate) => getCanonicalAlertId(candidate) === id);
      if (alert && alert.operationalRecord !== override.baseline) {
        next ??= { ...current };
        delete next[id];
      }
    }
    if (next) setOverrides(next);
  });

  const setProcessingAlert = (id: string, value: boolean) => {
    setProcessing((current) => {
      const next = new Set(current);
      value ? next.add(id) : next.delete(id);
      return next;
    });
  };

  const applyTransition = async (alert: Alert, until?: Date, reportInPlace?: ReportInPlace) => {
    // A row can collapse or leave the visible window during a save.
    // Use the global notice only when the caller can no longer show it.
    const report = (kind: SnoozeResult['kind'], message: string) => {
      if (!reportInPlace?.({ kind, message })) notificationStore[kind](message);
    };
    if (disposed) return;
    const id = getCanonicalAlertId(alert);
    const org = getOrgID() || 'default';
    const version = scopeVersion;
    const isCurrentScope = () =>
      !disposed && version === scopeVersion && (getOrgID() || 'default') === org;
    const current = () =>
      props.alerts().find((candidate) => getCanonicalAlertId(candidate) === id)?.operationalRecord;
    const previous = alert.operationalRecord;
    const baseline = current();
    // Snapshot before updateAlert: setStore merges objects in place on proxies.
    const restore = baseline
      ? { suppression: undefined, ...structuredClone(unwrap(baseline)) }
      : undefined;
    const now = new Date(getServerNow()).toISOString();
    const untilISO = until?.toISOString();
    const optimistic = untilISO
      ? recordForSnooze(alert, untilISO, now)
      : previous && {
          ...previous,
          state: alert.acknowledged ? ('acknowledged' as const) : ('open' as const),
          stateChangedAt: now,
          suppression: undefined,
        };
    setProcessingAlert(id, true);
    setOverrides((entries) => ({
      ...entries,
      [id]: { record: optimistic, baseline },
    }));
    props.updateAlert(id, { operationalRecord: optimistic });
    // The store clones local writes and reconciles incoming records in place.
    // Only undo our own write, never a newer suppression or resumption.
    const written = current();
    const snapshot = JSON.stringify(written);
    const requestOptions = { expectedOrgID: org, retry: false } as const;
    try {
      await (untilISO
        ? AlertsAPI.snooze(id, untilISO, requestOptions)
        : AlertsAPI.unsnooze(id, requestOptions));
      if (!isCurrentScope()) return;
      await props.refreshDeliveryDiagnoses?.();
      if (!isCurrentScope()) return;
      report(
        'success',
        until
          ? t('alerts.overview.notification.snoozed', { until: until.toLocaleString() })
          : t('alerts.overview.notification.resumed'),
      );
    } catch (error) {
      logger.error(until ? 'Failed to snooze alert:' : 'Failed to resume alert:', error);
      if (!isCurrentScope()) return;
      setOverrides((entries) => {
        const next = { ...entries };
        delete next[id];
        return next;
      });
      if (current() === written && JSON.stringify(written) === snapshot) {
        props.updateAlert(id, { operationalRecord: restore });
      }
      report('error', getAlertOverviewSnoozeFailureNotification(!until));
      throw error;
    } finally {
      if (isCurrentScope()) setProcessingAlert(id, false);
    }
  };

  return {
    effectiveAlerts,
    processing,
    handleSnooze: (alert: Alert, until: Date, reportInPlace?: ReportInPlace) =>
      applyTransition(alert, until, reportInPlace),
    handleUnsnooze: (alert: Alert, reportInPlace?: ReportInPlace) =>
      applyTransition(alert, undefined, reportInPlace),
  };
}
