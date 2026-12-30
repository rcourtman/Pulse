import { createEffect, createMemo, createSignal, onCleanup } from 'solid-js';
import type { Accessor } from 'solid-js';

import { AlertsAPI } from '@/api/alerts';
import { eventBus } from '@/stores/events';
import type { AlertAcknowledgementRequests } from '@/stores/alertAcknowledgementRequests';
import type { Alert, AlertDeliveryDiagnosis } from '@/types/api';
import { getOrgID } from '@/utils/apiClient';
import { useRelativeTimeNow } from '@/utils/relativeTimeClock';
import { buildAlertHistoryParams, getIncidentRowKey } from './alertHistoryModel';
import { getCanonicalAlertId } from './identity';
import type { Override } from './types';
import { useAlertAcknowledgementState } from './useAlertAcknowledgementState';
import { useAlertSnoozeState } from './useAlertSnoozeState';

export interface AlertGroup {
  key: string;
  primary: Alert;
  related: Alert[];
  correlated: boolean;
}

function computeAlertGroupKey(alert: Alert): string {
  const correlation = alert.correlation;
  if (
    (correlation?.kind === 'shared-system' || correlation?.kind === 'infrastructure-incident') &&
    correlation.key.trim() !== ''
  ) {
    return `correlation:${correlation.kind}:${correlation.key.trim()}`;
  }
  const resourceId = alert.resourceId?.trim();
  return resourceId ? `resource:${resourceId}` : `alert:${alert.id}`;
}

interface UseAlertOverviewStateProps {
  activeAlerts: Accessor<Record<string, Alert>>;
  overrides: Accessor<Override[]>;
  showAcknowledged: Accessor<boolean>;
  updateAlert: (alertIdentifier: string, updates: Partial<Alert>) => void;
  acknowledgementRequests: AlertAcknowledgementRequests;
}

export type AlertOverviewSeverityFilter = 'all' | 'critical' | 'warning' | 'info';

const matchesAlertOverviewSearch = (alert: Alert, query: string): boolean => {
  const normalized = query.trim().toLowerCase();
  if (!normalized) return true;
  const fields = [
    alert.resourceName,
    alert.resourceId,
    alert.nodeDisplayName,
    alert.node,
    alert.type,
    alert.message,
    alert.instance,
  ];
  return fields.some(
    (field) => typeof field === 'string' && field.toLowerCase().includes(normalized),
  );
};

/**
 * Which rows are open for their detail. It lives above the rows because one can
 * be rebuilt while open, when its group changes or it scrolls out of the window.
 */
export function createOpenAlertRows() {
  const [openAlerts, setOpenAlerts] = createSignal<ReadonlySet<string>>(new Set<string>());
  const setAlertOpen = (alertKey: string, open: boolean) =>
    setOpenAlerts((current) => {
      const next = new Set(current);
      if (open) next.add(alertKey);
      else next.delete(alertKey);
      return next;
    });
  return { openAlerts, setAlertOpen };
}

export function useAlertOverviewState(props: UseAlertOverviewStateProps) {
  const now = useRelativeTimeNow();
  const activeAlerts = createMemo(() => Object.values(props.activeAlerts()));
  const [searchTerm, setSearchTerm] = createSignal('');
  const [severityFilter, setSeverityFilter] = createSignal<AlertOverviewSeverityFilter>('all');
  const activeFilterCount = createMemo(
    () => (searchTerm().trim() ? 1 : 0) + (severityFilter() !== 'all' ? 1 : 0),
  );
  const clearFilters = () => {
    setSearchTerm('');
    setSeverityFilter('all');
  };
  // A saved change is already visible on the row and in the counts.
  // Announce it once. Keep a failure with the operation that needs attention.
  type Failure = {
    alerts: Map<string, string>;
    message: string;
    single: boolean;
    groupKey?: string;
  };
  const [acknowledgementStatus, setAcknowledgementStatus] = createSignal<string>();
  const [failures, setFailures] = createSignal<Failure[]>([]);
  const acknowledgementError = (alert: Alert) =>
    failures().find((item) => item.single && item.alerts.has(getCanonicalAlertId(alert)))?.message;
  const bulkAcknowledgementErrors = createMemo(() => failures().filter((item) => !item.single));
  const stateKey = (alert: Alert) => getIncidentRowKey(alert) + '/' + Boolean(alert.acknowledged);
  // A removal, a new occurrence or another session fixing the problem
  // makes that request's error obsolete, even without a local retry.
  createEffect(() => {
    const previous = failures();
    if (!previous.length) return;
    const current = new Map(
      activeAlerts().map((a) => [getCanonicalAlertId(a), stateKey(a)] as const),
    );
    const next = previous.filter((item) =>
      Array.from(item.alerts).every(([id, key]) => current.get(id) === key),
    );
    if (next.length !== previous.length) setFailures(next);
  });
  let disposed = false;
  const {
    unacknowledgedAlerts,
    processingAlerts,
    bulkAckProcessing,
    handleAlertAcknowledgement,
    handleBulkAcknowledge,
    handleGroupAcknowledge,
  } = useAlertAcknowledgementState({
    alerts: activeAlerts,
    updateAlert: props.updateAlert,
    acknowledgementRequests: props.acknowledgementRequests,
    refreshDeliveryDiagnoses: () => refreshDeliveryDiagnoses(),
    allowRestore: true,
    beginFeedback: (request) => {
      const requested = new Set(request.alertIdentifiers);
      const original = new Map<string, string>();
      // A partial change can promote a different member to the first row.
      // The result stays with the group even when only one alert remains.
      let groupKey: string | undefined;
      for (const alert of activeAlerts()) {
        const id = getCanonicalAlertId(alert);
        if (!requested.has(id)) continue;
        original.set(id, stateKey(alert));
        if (request.kind === 'group') groupKey ??= computeAlertGroupKey(alert);
      }
      setAcknowledgementStatus(undefined);
      setFailures((previous) =>
        previous.filter((item) => !request.alertIdentifiers.some((id) => item.alerts.has(id))),
      );
      return (result) => {
        if (disposed) return false;
        if ('success' in result) {
          setAcknowledgementStatus(result.success);
          return true;
        }
        const alerts = new Map<string, string>();
        for (const id of result.failed ?? request.alertIdentifiers) {
          const key = original.get(id);
          if (key) alerts.set(id, key);
        }
        if (!alerts.size) return false;
        // A partial result also stops being current if someone undoes
        // a successful member. Remember those rows after the update.
        if (result.failed && alerts.size < requested.size) {
          for (const alert of activeAlerts()) {
            const id = getCanonicalAlertId(alert);
            if (requested.has(id) && !alerts.has(id)) alerts.set(id, stateKey(alert));
          }
        }
        const failure = {
          alerts,
          single: request.kind === 'alert',
          groupKey,
          message: result.error,
        };
        setFailures((previous) => [...previous, failure]);
        return true;
      };
    },
  });
  // Delivery diagnoses answer "did/will this alert notify?" per card. One
  // bulk request covers every active alert; a failed refresh keeps the last
  // snapshot and the card simply shows no delivery line for unknown alerts.
  const [deliveryDiagnoses, setDeliveryDiagnoses] = createSignal<
    Record<string, AlertDeliveryDiagnosis>
  >({});
  let diagnosisRequestVersion = 0;
  onCleanup(() => {
    disposed = true;
  });
  const refreshDeliveryDiagnoses = async () => {
    // A slower previous refresh must not replace a newer notification state.
    // Increment even for an empty alert set to invalidate outstanding requests.
    const requestVersion = ++diagnosisRequestVersion;
    const expectedOrg = getOrgID() || 'default';
    if (activeAlerts().length === 0) {
      setDeliveryDiagnoses({});
      return;
    }
    try {
      const list = await AlertsAPI.getDeliveryDiagnoses({ expectedOrgID: expectedOrg });
      if (
        disposed ||
        requestVersion !== diagnosisRequestVersion ||
        (getOrgID() || 'default') !== expectedOrg
      )
        return;
      const next: Record<string, AlertDeliveryDiagnosis> = {};
      for (const diagnosis of list) {
        next[diagnosis.alertIdentifier || diagnosis.alertId] = diagnosis;
      }
      setDeliveryDiagnoses(next);
    } catch {
      // Silent degrade: no diagnosis, no delivery line.
    }
  };

  const {
    effectiveAlerts,
    processing: snoozeProcessingAlerts,
    handleSnooze,
    handleUnsnooze,
  } = useAlertSnoozeState({
    alerts: activeAlerts,
    deliveryDiagnoses,
    refreshDeliveryDiagnoses,
    updateAlert: props.updateAlert,
  });

  // Alerts that already closed are only in history. Until the first read
  // succeeds the 24-hour total is unknown rather than the open alerts alone;
  // a failed refresh keeps the last snapshot.
  const [recentHistory, setRecentHistory] = createSignal<Alert[] | null>(null);
  let historyRequestVersion = 0;
  const refreshRecentHistory = async () => {
    const requestVersion = ++historyRequestVersion;
    const expectedOrg = getOrgID() || 'default';
    try {
      const history = await AlertsAPI.getHistory(buildAlertHistoryParams('24h'), {
        expectedOrgID: expectedOrg,
      });
      if (
        disposed ||
        requestVersion !== historyRequestVersion ||
        (getOrgID() || 'default') !== expectedOrg
      )
        return;
      setRecentHistory(history ?? []);
    } catch {
      // Keep the last snapshot, or the unknown total.
    }
  };
  const unsubscribeOrgSwitched = eventBus.on('org_switched', () => {
    setAcknowledgementStatus(undefined);
    setFailures([]);
    setDeliveryDiagnoses({});
    setRecentHistory(null);
    void refreshDeliveryDiagnoses();
    void refreshRecentHistory();
  });
  onCleanup(unsubscribeOrgSwitched);

  const activeAlertIdsKey = createMemo(() =>
    activeAlerts()
      .map((alert) => alert.id)
      .sort()
      .join('\n'),
  );
  createEffect(() => {
    // Refresh when the active alert set changes.
    activeAlertIdsKey();
    void refreshDeliveryDiagnoses();
    void refreshRecentHistory();
  });
  // And once a minute, so time-based holds (cooldown, quiet hours) stay
  // current. This is a server read, so it keeps its own minute rather than
  // following the 30-second clock the ages read.
  const diagnosisInterval = setInterval(() => {
    void refreshDeliveryDiagnoses();
    void refreshRecentHistory();
  }, 60_000);
  onCleanup(() => {
    clearInterval(diagnosisInterval);
  });

  const alertStats = createMemo(() => {
    const alerts = effectiveAlerts();
    const isRecent = (alert: Alert) => {
      const ts = new Date(alert.startTime).getTime();
      if (Number.isNaN(ts)) return true;
      const age = now() - ts;
      return age >= 0 && age < 86_400_000;
    };
    const history = recentHistory();
    const active = props.activeAlerts();
    // History also records the firing in progress. An alert keeps its ID each
    // time it fires, so the start time tells that firing from earlier ones, as
    // on the History tab.
    const closed = history?.filter((alert) => {
      const open = active[alert.id];
      return !open || Date.parse(open.startTime) !== Date.parse(alert.startTime);
    });
    const unacknowledged = alerts.filter((alert) => !alert.acknowledged);
    return {
      active: unacknowledged.length,
      activeCritical: unacknowledged.filter((alert) => alert.level === 'critical').length,
      activeWarning: unacknowledged.filter((alert) => alert.level === 'warning').length,
      acknowledged: alerts.filter((alert) => alert.acknowledged).length,
      total24h: closed ? [...alerts, ...closed].filter(isRecent).length : null,
      overrides: props.overrides().length,
    };
  });

  const searchMatchedAlerts = createMemo(() =>
    effectiveAlerts().filter(
      (alert) =>
        (props.showAcknowledged() || !alert.acknowledged) &&
        matchesAlertOverviewSearch(alert, searchTerm()),
    ),
  );

  const countForSeverity = (level: AlertOverviewSeverityFilter): number => {
    const matched = searchMatchedAlerts();
    if (level === 'all') return matched.length;
    return matched.filter((alert) => alert.level === level).length;
  };

  const filteredAlerts = createMemo(() => {
    const selectedSeverity = severityFilter();
    return searchMatchedAlerts()
      .filter((alert) => selectedSeverity === 'all' || alert.level === selectedSeverity)
      .sort((a, b) => {
        if (a.acknowledged !== b.acknowledged) {
          return a.acknowledged ? 1 : -1;
        }
        const severityRank = (level: string) =>
          level === 'critical' ? 0 : level === 'warning' ? 1 : 2;
        const severityDiff = severityRank(a.level) - severityRank(b.level);
        if (severityDiff !== 0) return severityDiff;
        const timeDiff = new Date(b.startTime).getTime() - new Date(a.startTime).getTime();
        if (timeDiff !== 0) return timeDiff;
        return a.id < b.id ? -1 : a.id > b.id ? 1 : 0;
      });
  });

  const groupedAlerts = createMemo<AlertGroup[]>((previous) => {
    const previousByKey = new Map(previous.map((group) => [group.key, group]));
    const sorted = filteredAlerts();
    const groups = new Map<string, Alert[]>();
    for (const alert of sorted) {
      const key = computeAlertGroupKey(alert);
      const existing = groups.get(key);
      if (existing) {
        existing.push(alert);
      } else {
        groups.set(key, [alert]);
      }
    }
    const result: AlertGroup[] = [];
    for (const [key, alerts] of groups) {
      const primaryIndex = alerts.findIndex((alert) => alert.correlation?.role === 'primary');
      const primary = primaryIndex >= 0 ? alerts[primaryIndex] : alerts[0];
      const related = alerts.filter((alert) => alert !== primary);
      // Rows stay mounted by occurrence. Reuse unchanged group snapshots
      // so a change elsewhere does not refresh all their bindings.
      const before = previousByKey.get(key);
      const unchanged =
        before?.primary === primary &&
        before.related.length === related.length &&
        before.related.every((alert, index) => alert === related[index]);
      result.push(
        unchanged ? before : { key, primary, related, correlated: key.startsWith('correlation:') },
      );
    }
    return result;
  }, []);

  const { openAlerts, setAlertOpen } = createOpenAlertRows();

  return {
    alertStats,
    searchTerm,
    setSearchTerm,
    severityFilter,
    setSeverityFilter,
    activeFilterCount,
    clearFilters,
    countForSeverity,
    filteredAlerts,
    groupedAlerts,
    openAlerts,
    setAlertOpen,
    unacknowledgedAlerts,
    processingAlerts,
    acknowledgementStatus,
    acknowledgementError,
    bulkAcknowledgementErrors,
    snoozeProcessingAlerts,
    bulkAckProcessing,
    deliveryDiagnoses,
    refreshDeliveryDiagnoses,
    handleAlertAcknowledgement,
    handleBulkAcknowledge,
    handleGroupAcknowledge,
    handleSnooze,
    handleUnsnooze,
  };
}

export type AlertOverviewState = ReturnType<typeof useAlertOverviewState>;
