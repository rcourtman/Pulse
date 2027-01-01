import type { Alert, MetricAlertPhase, MetricAlertStatus } from '@/types/api';
import { formatRelativeTime } from '@/utils/format';
import { formatTemperature } from '@/utils/temperature';
import { alertTypeDisplayLabel } from './helpers';

/**
 * A live status older than this is no longer "now": the resource stopped
 * reporting, or Pulse stopped evaluating it. Generous enough for the slowest
 * poll intervals.
 */
export const METRIC_ALERT_STATUS_STALE_MS = 10 * 60 * 1000;

interface MetricAlertPresentation {
  phase: MetricAlertPhase;
  /** The live status is too old to describe as the current reading. */
  stale: boolean;
  /** Leads with the reading Pulse is evaluating now and where it stands. */
  summary: string;
  /** A shorter version only when the reading still meets the trigger. */
  breachReading?: string;
  /** What clears the alert from here. */
  detail: string;
  /** Short state for compact cells and badges. */
  phaseLabel: string;
  /** The last reading that met the trigger, once the live one differs. */
  lastBreach?: string;
  /** The level that opens the alert, in the metric's unit. */
  alertLevel: string;
  /** The level the reading must reach before the alert can clear. */
  clearLevel: string;
}

const formatMetricValue = (value: number, unit: string | undefined): string => {
  if (unit === '°C') return formatTemperature(value);
  if (unit === '%') {
    return `${Math.abs(value) >= 10 ? Math.round(value) : Number(value.toFixed(1))}%`;
  }
  const rounded = Number(value.toFixed(1));
  return unit ? `${rounded} ${unit}` : String(rounded);
};

const formatSeconds = (seconds: number): string => {
  if (seconds < 60) return `${seconds} ${seconds === 1 ? 'second' : 'seconds'}`;
  if (seconds < 3600) {
    const minutes = Math.round(seconds / 60);
    return `${minutes} ${minutes === 1 ? 'minute' : 'minutes'}`;
  }
  const hours = Number((seconds / 3600).toFixed(1));
  return `${hours} ${hours === 1 ? 'hour' : 'hours'}`;
};

// Progress rounds down, so a run four minutes and fifty seconds into a five
// minute delay does not read as finished while the alert is still open.
const formatElapsed = (seconds: number): string => {
  if (seconds < 60) return formatSeconds(seconds);
  if (seconds < 3600) return formatSeconds(Math.floor(seconds / 60) * 60);
  return formatSeconds(Math.floor(seconds / 360) * 360);
};

const describeReading = (label: string, status: MetricAlertStatus): string => {
  const value = formatMetricValue(status.value, status.unit);
  const window = status.evaluationWindowSeconds ?? 0;
  if (window <= 0) return `${label} ${value}`;
  const latest =
    typeof status.rawValue === 'number' && Number.isFinite(status.rawValue)
      ? `, latest ${formatMetricValue(status.rawValue, status.unit)}`
      : '';
  return `${label} averaged ${value} over ${formatSeconds(window)}${latest}`;
};

const describeClearRule = (status: MetricAlertStatus, lead: string): string => {
  const recovery = formatMetricValue(status.recovery, status.unit);
  const delay = status.recoveryDelaySeconds ?? 0;
  return delay > 0
    ? `${lead} ${recovery} or lower and stays there for ${formatSeconds(delay)}.`
    : `${lead} ${recovery} or lower.`;
};

const isDiskUsageAlertType = (type: string): boolean =>
  type === 'disk' || type === 'disk-usage' || type === 'requested-disk';

// A GPU alert shares the machine's metric types, so it names the GPU: "Memory
// 97%" would read as the machine's own memory.
const GPU_METRIC_LABELS: Record<string, string> = {
  temperature: 'GPU temperature',
  gpu: 'GPU utilization',
  memory: 'GPU memory',
};

const metricLabel = (alert: Pick<Alert, 'type' | 'metadata'>): string =>
  (alert.metadata?.resourceType === 'agent-gpu' ? GPU_METRIC_LABELS[alert.type] : undefined) ??
  alertTypeDisplayLabel(alert.type);

// A guest raises one disk alert per disk, all named after the guest, so the
// reading names the disk the way the alert message does ("VM disk (/var)").
const readingLabel = (alert: Pick<Alert, 'type' | 'metadata'>): string => {
  const label = metricLabel(alert);
  const disk = isDiskUsageAlertType(alert.type) ? alert.metadata?.label : undefined;
  return typeof disk === 'string' && disk.trim() ? `${label} (${disk.trim()})` : label;
};

const isUsableStatus = (status: MetricAlertStatus | undefined): status is MetricAlertStatus =>
  !!status &&
  Number.isFinite(status.value) &&
  Number.isFinite(status.trigger) &&
  Number.isFinite(status.recovery) &&
  (status.phase === 'breaching' || status.phase === 'latched' || status.phase === 'recovering');

const isReadingStale = (observedAt: number, now: number): boolean =>
  !Number.isFinite(observedAt) || now - observedAt > METRIC_ALERT_STATUS_STALE_MS;

/** The open alert and its evaluated reading, short enough for a resource name cell. */
export function getCompactAlertReason(
  alert: Pick<Alert, 'type' | 'level' | 'metadata' | 'metricStatus' | 'message'>,
  now: () => number,
): string {
  const isDisk = isDiskUsageAlertType(alert.type);
  const mount = isDisk ? alert.metadata?.mountpoint || alert.metadata?.label : undefined;
  const subject =
    mount === '/'
      ? 'Root disk'
      : typeof mount === 'string' && mount.trim()
        ? `Disk (${mount.trim()})`
        : metricLabel(alert);
  const level = alert.level === 'info' ? 'alert' : alert.level;
  const label = `${subject} ${level}`;
  const status = alert.metricStatus;
  if (!isUsableStatus(status)) return alert.message.trim() || label;
  if (isReadingStale(Date.parse(status.observedAt), now())) return `${label} · No recent reading`;
  const value = formatMetricValue(status.value, status.unit);
  const qualifier = status.evaluationWindowSeconds
    ? ' average'
    : isDisk && status.unit === '%'
      ? ' used'
      : '';
  return `${label} · ${value}${qualifier}`;
}

/**
 * The date of Alert.value, shared by visible copy and Assistant evidence.
 * New servers expose it in the live status; legacy clients may carry lastSeen.
 * Neither occurrence start nor the latest evaluation dates a retained breach.
 */
function getMetricAlertLastBreachAt(
  alert: Pick<Alert, 'lastSeen' | 'metricStatus'>,
): string | undefined {
  for (const value of [alert.metricStatus?.lastBreachAt, alert.lastSeen]) {
    if (typeof value !== 'string') continue;
    const text = value.trim();
    // Wire dates are timezone-qualified ISO timestamps, not JavaScript's
    // permissive date-only/numeric parses or Go's unknown zero time.
    if (
      !/^\d{4}-\d{2}-\d{2}T\d{2}:\d{2}:\d{2}(?:\.\d+)?(?:Z|[+-]\d{2}:\d{2})$/.test(text) ||
      text.startsWith('0001-01-01')
    )
      continue;
    const timestamp = Date.parse(text);
    if (!Number.isFinite(timestamp)) continue;
    // Date.parse normalises impossible calendar dates such as 30 February.
    const calendarDate = new Date(`${text.slice(0, 10)}T00:00:00Z`);
    if (calendarDate.toISOString().slice(0, 10) !== text.slice(0, 10)) continue;
    return new Date(timestamp).toISOString();
  }
  return undefined;
}

/**
 * Describes an open threshold alert from the backend's live evaluation, so
 * every surface says what the reading is now and why the alert is still open
 * instead of repeating the last breach. Returns null when the alert carries
 * no live status (non-threshold alerts, or the moments after a restart).
 */
export function getMetricAlertPresentation(
  alert: Pick<Alert, 'type' | 'value' | 'lastSeen' | 'metricStatus' | 'metadata'>,
  now: number,
): MetricAlertPresentation | null {
  const status = alert.metricStatus;
  if (!isUsableStatus(status)) return null;

  const reading = describeReading(readingLabel(alert), status);
  const trigger = formatMetricValue(status.trigger, status.unit);
  const recovery = formatMetricValue(status.recovery, status.unit);
  const observedAt = Date.parse(status.observedAt);
  const stale = isReadingStale(observedAt, now);

  let summary: string;
  let detail: string;
  let phaseLabel: string;
  switch (status.phase) {
    case 'breaching':
      summary = `${reading}, above the ${trigger} alert level`;
      detail = describeClearRule(status, 'Clears once it drops to');
      phaseLabel = `Above ${trigger}`;
      break;
    case 'latched':
      summary = `${reading} now, back under the ${trigger} alert level`;
      detail = describeClearRule(status, 'Stays open until it reaches');
      phaseLabel = 'Alert still open';
      break;
    case 'recovering': {
      const delay = status.recoveryDelaySeconds ?? 0;
      const elapsed = status.recoveryElapsedSeconds ?? 0;
      summary = `${reading} now, recovering`;
      detail =
        delay > 0
          ? `Clears after ${formatSeconds(delay)} at ${recovery} or lower${
              elapsed > 0 ? `, ${formatElapsed(Math.min(elapsed, delay))} so far` : ''
            }.`
          : `Clears at ${recovery} or lower.`;
      phaseLabel = 'Recovering';
      break;
    }
  }

  if (stale) {
    summary = `Last reading: ${reading}${
      Number.isFinite(observedAt) ? `, ${formatRelativeTime(observedAt, { now })}` : ''
    }`;
    phaseLabel = 'No recent reading';
  }

  let lastBreach: string | undefined;
  if (status.phase !== 'breaching' && Number.isFinite(alert.value)) {
    const lastBreachAt = getMetricAlertLastBreachAt(alert);
    const when = lastBreachAt ? `, ${formatRelativeTime(lastBreachAt, { now })}` : '';
    lastBreach = `Last reading at or above ${trigger}: ${formatMetricValue(alert.value, status.unit)}${when}`;
  }

  return {
    phase: status.phase,
    stale,
    summary,
    breachReading: !stale && status.phase === 'breaching' ? reading : undefined,
    detail,
    phaseLabel,
    lastBreach,
    alertLevel: trigger,
    clearLevel: recovery,
  };
}

export interface AlertAttentionCopy {
  message: string;
  detail?: string;
  title?: string;
}

/** Copy for an alert row in a drawer's "Needs attention" list. */
export function getAlertAttentionCopy(
  alert: Pick<Alert, 'type' | 'message' | 'value' | 'lastSeen' | 'metricStatus' | 'metadata'>,
  now: number | (() => number),
): AlertAttentionCopy {
  // Legacy/non-metric alerts do not subscribe their copy to the shared tick.
  const presentation = isUsableStatus(alert.metricStatus)
    ? getMetricAlertPresentation(alert, typeof now === 'function' ? now() : now)
    : null;
  if (!presentation) return { message: alert.message };
  return {
    message: presentation.summary,
    detail: presentation.detail,
    title: [presentation.summary, presentation.detail, presentation.lastBreach]
      .filter(Boolean)
      .join('\n'),
  };
}
