import { createMemo } from 'solid-js';
import { unwrap } from 'solid-js/store';
import { useWebSocket } from '@/contexts/appRuntime';
import { getCompactAlertReason } from '@/features/alerts/metricAlertPresentation';
import { useAlertsActivation } from '@/stores/alertsActivation';
import type { Alert } from '@/types/api';
import type { Resource } from '@/types/resource';
import { formatAlertSeverityLabel } from '@/utils/alertSeverityPresentation';
import { getAlertsForUnifiedResource, getUnifiedResourceAlertResourceIds } from '@/utils/alerts';
import type { StatusIndicator } from '@/utils/status';
import { asTrimmedString } from '@/utils/stringUtils';

type HostRowAlertAccent = 'critical' | 'warning' | 'acknowledged';

interface HostRowAlertPresentation {
  // The row's coloured left edge (`data-workload-alert-accent` on `.host-row`).
  accent: HostRowAlertAccent | undefined;
  backgroundClass: string;
  // Why the row is tinted: its worst open alert and how many more there are.
  // Rows are one line, so this is the status dot's tooltip and spoken label.
  reason: string | undefined;
}

// These alerts already name their disk, pool or device.
const SELF_NAMING_ALERT_TYPE = /^(?:disk|disk-usage|zfs-.+)$/;

// A host row also answers for its containers, disks and storage. A reason that
// belongs to one of those names it, so a container's memory is never read as
// the host's.
const describeHostRowAlert = (host: Resource, alert: Alert, now: () => number): string => {
  const reason = getCompactAlertReason(alert, now);
  const component = asTrimmedString(alert.resourceName);
  if (
    !component ||
    SELF_NAMING_ALERT_TYPE.test(alert.type) ||
    reason.toLowerCase().includes(component.toLowerCase()) ||
    getUnifiedResourceAlertResourceIds(host).includes(alert.resourceId)
  ) {
    return reason;
  }
  return `${component}: ${reason}`;
};

/** How a host table marks a row for its open alerts, and why. */
export const getHostRowAlertPresentation = (
  host: Resource,
  alerts: readonly Alert[],
  now: () => number,
): HostRowAlertPresentation => {
  const open = alerts.filter((alert) => !alert.acknowledged);
  if (open.length === 0) {
    return {
      accent: alerts.length > 0 ? 'acknowledged' : undefined,
      backgroundClass: '',
      reason: undefined,
    };
  }
  const worst = open.find((alert) => alert.level === 'critical') ?? open[0];
  const isCritical = worst.level === 'critical';
  // A metric reason already says its level ("Memory critical · 96%").
  const severity = worst.metricStatus ? '' : `${formatAlertSeverityLabel(worst.level)} · `;
  const more = open.length > 1 ? ` (+${open.length - 1} more)` : '';
  return {
    accent: isCritical ? 'critical' : 'warning',
    backgroundClass: isCritical
      ? 'bg-red-50 dark:bg-red-950/25'
      : 'bg-yellow-50 dark:bg-yellow-950/25',
    reason: `${severity}${describeHostRowAlert(host, worst, now)}${more}`,
  };
};

/**
 * The status dot's words. An alert on a healthy host replaces "Online"; a host
 * that is offline or stale keeps saying so first.
 */
export const describeHostRowStatus = (
  status: Pick<StatusIndicator, 'variant' | 'label'>,
  alertReason: string | undefined,
): string => {
  if (!alertReason) return status.label;
  return status.variant === 'success' ? alertReason : `${status.label} · ${alertReason}`;
};

/**
 * Worst unacknowledged temperature alert on the host (ignoring child disk or
 * sensor alerts for CPU temperature), so a cooling reading holds its tone
 * until clear.
 */
const matchesHostTemperatureAlertType = (
  alertType: string,
  metric: 'temperature' | 'diskTemperature',
): boolean => {
  const normalized = alertType.trim().toLowerCase();
  return metric === 'temperature'
    ? normalized === 'temperature' || normalized === 'requested-temperature'
    : normalized === 'disktemperature' ||
        normalized === 'disk_temperature' ||
        normalized === 'disk-temperature';
};

export const getHostOpenTemperatureAlertSeverity = (
  host: Resource,
  alerts: readonly Alert[],
  metric: 'temperature' | 'diskTemperature' = 'temperature',
): 'warning' | 'critical' | null => {
  const ownIds = metric === 'temperature' ? getUnifiedResourceAlertResourceIds(host) : null;
  let severity: 'warning' | 'critical' | null = null;
  for (const alert of alerts) {
    if (
      alert.acknowledged ||
      alert.level === 'info' ||
      !matchesHostTemperatureAlertType(alert.type, metric) ||
      (ownIds && !ownIds.includes(alert.resourceId))
    ) {
      continue;
    }
    if (alert.level === 'critical') return 'critical';
    severity = 'warning';
  }
  return severity;
};

/**
 * Whether a host has an unacknowledged alert, for tables whose status filter
 * must not call a row healthy while it is marked for one.
 */
export const createHostOpenAlertCheck = (hosts: () => readonly Resource[]) => {
  const { activeAlerts } = useWebSocket();
  const { detectionEnabled } = useAlertsActivation();
  // Read the store once: matching every host through its proxy is slow on
  // large setups.
  const openAlerts = createMemo(() =>
    Object.fromEntries(
      Object.entries(activeAlerts)
        .filter(([, alert]) => !alert.acknowledged)
        .map(([id, alert]) => [id, unwrap(alert)]),
    ),
  );
  const alertingHostIds = createMemo(() => {
    const alerts = openAlerts();
    const enabled = detectionEnabled();
    return new Set(
      hosts()
        .filter((host) => getAlertsForUnifiedResource(host, alerts, enabled).length > 0)
        .map((host) => host.id),
    );
  });
  return (host: Resource) => alertingHostIds().has(host.id);
};
