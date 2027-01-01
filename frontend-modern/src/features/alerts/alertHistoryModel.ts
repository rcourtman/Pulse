import type { Alert } from '@/types/api';
import type { Resource } from '@/types/resource';
import { t } from '@/i18n';
import {
  getAlertHistoryResolutionStatus,
  getAlertResolutionDetail,
} from '@/utils/alertIncidentPresentation';
import { isPulseSystemAlert } from '@/utils/alertScope';
import { getServerNow } from '@/utils/relativeTimeClock';

import { alertTypeDisplayLabel, unifiedTypeToAlertDisplayType } from './helpers';
import { getMetricAlertPresentation } from './metricAlertPresentation';

export const MS_PER_HOUR = 60 * 60 * 1000;

export type AlertHistoryRange = '24h' | '7d' | '30d' | 'all';
export type AlertSeverityFilter = 'all' | 'info' | 'warning' | 'critical';

export interface HistoryItem {
  id: string;
  source: 'alert' | 'ai';
  status: string;
  startTime: string;
  endTime?: string;
  // No duration is established until Pulse can verify this firing.
  duration: string | null;
  resourceName: string;
  resourceType: string;
  resourceId?: string;
  node?: string;
  nodeDisplayName?: string;
  severity: string;
  title: string;
  rawAlertType?: string;
  description?: string;
  // The description without its subject ("Running 1 of 3 desired tasks"), for
  // a table row whose Resource cell already names it.
  summary?: string;
  // Set when the alert closed without recovering: what happened instead.
  closeDetail?: string;
  acknowledged?: boolean;
  systemAlert?: boolean;
  /**
   * The open alert behind an active row, so the row can describe a threshold
   * alert held below its trigger from its live reading. Closed rows have none.
   */
  liveAlert?: Pick<Alert, 'type' | 'value' | 'lastSeen' | 'metricStatus' | 'metadata'>;
}

interface AlertHistoryRowCopy {
  /** What the row leads with. */
  text: string;
  /** What clears an open threshold alert from here. */
  detail?: string;
  /** The last reading that met the trigger, once the live one differs. */
  lastBreach?: string;
  /** The full copy, for hover where the row truncates. */
  title: string;
}

export interface AlertTrendSeries {
  buckets: number[];
  max: number;
  bucketSize: number;
  bucketTimes: number[];
  rangeStart: number;
  rangeHours: number;
}

export interface AlertSeverityCounts {
  critical: number;
  warning: number;
  info: number;
}

/**
 * The frequency chart's series: each period's alerts by severity as well as
 * in total, so a busy period shows how bad it was.
 */
interface AlertFrequencySeries extends AlertTrendSeries {
  severityBuckets: AlertSeverityCounts[];
}

// The closed alert vocabulary: legacy `error` is critical, and an empty or
// unknown value fails safe to warning rather than reading as information.
export const alertSeverityCountKey = (severity: string | undefined): keyof AlertSeverityCounts => {
  const normalized = (severity ?? '').trim().toLowerCase();
  if (normalized === 'critical' || normalized === 'error') return 'critical';
  return normalized === 'info' ? 'info' : 'warning';
};

interface AlertAxisTick {
  position: number;
  label: string;
  align: 'start' | 'center' | 'end';
}

export function buildAlertHistoryParams(range: AlertHistoryRange, now = getServerNow()) {
  const params: { limit?: number; startTime?: string } = {};

  switch (range) {
    case '24h':
      params.limit = 2000;
      params.startTime = new Date(now - 24 * MS_PER_HOUR).toISOString();
      break;
    case '7d':
      params.limit = 10000;
      params.startTime = new Date(now - 7 * 24 * MS_PER_HOUR).toISOString();
      break;
    case '30d':
      params.limit = 10000;
      params.startTime = new Date(now - 30 * 24 * MS_PER_HOUR).toISOString();
      break;
    case 'all':
      params.limit = 0;
      break;
    default:
      params.limit = 1000;
  }

  return params;
}

export function formatAlertHistoryDuration(
  startTime: string,
  endTime?: string,
  now = getServerNow(),
) {
  const start = new Date(startTime).getTime();
  const end = endTime ? new Date(endTime).getTime() : now;
  const duration = end - start;

  if (duration < 0) return '0m';

  const minutes = Math.floor(duration / 60000);
  const hours = Math.floor(minutes / 60);
  const days = Math.floor(hours / 24);

  if (days > 0) return `${days}d ${hours % 24}h`;
  if (hours > 0) return `${hours}h ${minutes % 60}m`;
  return `${minutes}m`;
}

// Open alerts (unacknowledged or acknowledged while still firing) stay live in
// History, so their ongoing duration ticks and notification links prefer them.
export const isOpenAlertHistoryItem = (
  item: Pick<HistoryItem, 'status' | 'endTime' | 'duration'>,
): boolean =>
  item.status === 'active' ||
  (item.status === 'acknowledged' && item.endTime === undefined && item.duration !== null);

// Open rows stay live while History is viewed, so their ongoing duration ticks
// from the shared clock instead of freezing at mount time. Closed and unsettled
// rows keep their recorded span without reading the clock.
export function resolveAlertHistoryRowDuration(
  item: Pick<HistoryItem, 'status' | 'startTime' | 'endTime' | 'duration'>,
  now: () => number = getServerNow,
): string | null {
  if (!isOpenAlertHistoryItem(item)) return item.duration;
  if (!item.startTime || item.startTime.startsWith('0001-')) return item.duration;
  const start = new Date(item.startTime).getTime();
  if (!Number.isFinite(start)) return item.duration;
  return formatAlertHistoryDuration(item.startTime, undefined, now());
}

export function formatAlertBucketRange(startMs: number, endMs: number, locale: string) {
  const start = new Date(startMs);
  const end = new Date(endMs);
  const sameDay =
    start.getFullYear() === end.getFullYear() &&
    start.getMonth() === end.getMonth() &&
    start.getDate() === end.getDate();

  const startDay = start.toLocaleDateString(locale, {
    month: 'short',
    day: 'numeric',
    year: start.getFullYear() !== end.getFullYear() ? 'numeric' : undefined,
  });
  const endDay = end.toLocaleDateString(locale, {
    month: 'short',
    day: 'numeric',
    year: 'numeric',
  });
  const timeFormatter: Intl.DateTimeFormatOptions = {
    hour: 'numeric',
    minute: '2-digit',
  };

  const startTimeStr = start.toLocaleTimeString(locale, timeFormatter);
  const endTimeStr = end.toLocaleTimeString(locale, timeFormatter);

  if (sameDay) {
    return `${startDay}, ${startTimeStr} – ${endTimeStr}`;
  }

  return `${startDay}, ${startTimeStr} → ${endDay}, ${endTimeStr}`;
}

export function resolveAlertHistoryResourceType({
  resourceName,
  metadata,
  resourceId,
  alertId,
  getResource,
  allResources,
}: {
  resourceName: string;
  metadata?: Record<string, unknown>;
  resourceId?: string;
  alertId?: string;
  getResource: (resourceId: string) => Resource | undefined;
  allResources: Resource[];
}) {
  if (isPulseSystemAlert({ id: alertId || '', metadata })) return 'Pulse';
  const metadataType =
    typeof metadata?.resourceType === 'string' ? (metadata.resourceType as string) : undefined;
  if (metadataType && metadataType.trim().length > 0) {
    return metadataType;
  }

  if (resourceId) {
    const resource = getResource(resourceId);
    if (resource) {
      return unifiedTypeToAlertDisplayType(resource.type);
    }
  }

  const byName = allResources.find(
    (resource) => resource.name === resourceName || resource.displayName === resourceName,
  );
  if (byName) {
    return unifiedTypeToAlertDisplayType(byName.type);
  }

  return 'Unknown';
}

export function buildAlertHistoryItems({
  activeAlerts,
  activeAlertsSettled = true,
  alertHistory,
  getResource,
  allResources,
  now = getServerNow(),
}: {
  activeAlerts: Record<string, Alert>;
  activeAlertsSettled?: boolean;
  alertHistory: Alert[];
  getResource: (resourceId: string) => Resource | undefined;
  allResources: Resource[];
  now?: number;
}) {
  const items: HistoryItem[] = [];
  const toHistoryItem = (
    alert: Alert,
    fields: Pick<HistoryItem, 'status' | 'duration' | 'acknowledged'> &
      Partial<Pick<HistoryItem, 'endTime' | 'closeDetail' | 'liveAlert'>>,
  ): HistoryItem => {
    const systemScoped = isPulseSystemAlert(alert);
    const { liveAlert, ...rest } = fields;
    return {
      id: alert.id,
      source: 'alert',
      startTime: alert.startTime,
      resourceName: alert.resourceName,
      resourceType: resolveAlertHistoryResourceType({
        alertId: alert.id,
        resourceName: alert.resourceName,
        metadata: alert.metadata,
        resourceId: alert.resourceId,
        getResource,
        allResources,
      }),
      resourceId: systemScoped ? '' : alert.resourceId,
      node: systemScoped ? undefined : alert.node,
      nodeDisplayName: systemScoped ? undefined : alert.nodeDisplayName,
      ...(systemScoped ? { systemAlert: true } : {}),
      severity: alert.level,
      title: alertTypeDisplayLabel(alert.type),
      rawAlertType: alert.type,
      description: alert.message,
      ...(alert.summary ? { summary: alert.summary } : {}),
      ...rest,
      ...(liveAlert && !systemScoped ? { liveAlert } : {}),
    };
  };

  Object.values(activeAlerts).forEach((alert) => {
    items.push(
      toHistoryItem(alert, {
        status: alert.acknowledged ? 'acknowledged' : 'active',
        duration: formatAlertHistoryDuration(alert.startTime, undefined, now),
        acknowledged: Boolean(alert.acknowledged),
        liveAlert: alert,
      }),
    );
  });

  // History also records the firing in progress, which the active row already
  // shows. An alert keeps its ID each time it fires, so only the start time
  // tells that firing from earlier ones, and those stay listed.
  alertHistory.forEach((alert) => {
    const activeAlert = activeAlerts[alert.id];
    if (activeAlert && Date.parse(activeAlert.startTime) === Date.parse(alert.startTime)) return;
    // A close that was not a recovery must not read as "resolved", and each
    // non-recovery reason keeps its own status instead of claiming it moved.
    const closeDetail = getAlertResolutionDetail(alert.resolution);
    const closeStatus = getAlertHistoryResolutionStatus(alert.resolution);
    // Saved history includes alerts still firing. Without the live list,
    // lastSeen proves neither when the alert ended nor that it recovered.
    const closed = activeAlertsSettled || closeStatus !== undefined;

    items.push(
      toHistoryItem(alert, {
        status:
          closeStatus ?? (alert.acknowledged ? 'acknowledged' : closed ? 'resolved' : 'unknown'),
        endTime: closed ? alert.lastSeen : undefined,
        duration: closed ? formatAlertHistoryDuration(alert.startTime, alert.lastSeen, now) : null,
        ...(closeDetail ? { closeDetail } : {}),
        acknowledged: alert.acknowledged,
      }),
    );
  });

  return items;
}

// The open row is the one occurrence still in progress. A threshold alert can
// stay open below its trigger while its message keeps the last breach, so the
// row leads with the reading Pulse is evaluating now, as the Alerts card does.
// Closed rows, and open ones without a live status, keep the recorded message,
// which search also reads. The clock is read only for open rows, so closed rows
// do not re-render on every tick.
// A table row passes `subjectFree` because its Resource cell already names the
// resource: it leads with the alert's summary ("Offline") when the message has
// one, and keeps the full message as the title. Cards keep the full message.
export function getAlertHistoryRowCopy(
  item: Pick<HistoryItem, 'description' | 'liveAlert' | 'summary'>,
  now: () => number = getServerNow,
  options: { subjectFree?: boolean } = {},
): AlertHistoryRowCopy {
  const recorded = item.description ?? '';
  const presentation = item.liveAlert ? getMetricAlertPresentation(item.liveAlert, now()) : null;
  if (!presentation) {
    const summary = options.subjectFree ? item.summary?.trim() : undefined;
    return { text: summary || recorded, title: recorded };
  }
  return {
    text: presentation.summary,
    detail: presentation.detail,
    lastBreach: presentation.lastBreach,
    title: [presentation.summary, presentation.detail, presentation.lastBreach]
      .filter(Boolean)
      .join('\n'),
  };
}

// Names the host after the message wherever the Node column is not shown, by the
// same rule as the Alerts card: nothing when the host is the alert's resource.
export function getAlertHistoryHostText(
  item: Pick<HistoryItem, 'node' | 'nodeDisplayName' | 'resourceName'>,
): string | undefined {
  const node = item.nodeDisplayName || item.node;
  return node && node !== item.resourceName ? t('alerts.overview.nodePrefix', { node }) : undefined;
}

export function filterAlertHistoryItems(
  items: HistoryItem[],
  severityFilter: AlertSeverityFilter,
  searchTerm: string,
) {
  let filtered = items;

  if (severityFilter !== 'all') {
    filtered = filtered.filter((item) => item.severity === severityFilter);
  }

  const normalizedSearch = searchTerm.trim().toLowerCase();
  if (normalizedSearch) {
    filtered = filtered.filter((item) => {
      const name = item.resourceName?.toLowerCase() ?? '';
      const title = item.title?.toLowerCase() ?? '';
      const description = item.description?.toLowerCase() ?? '';
      const nodeName = item.node?.toLowerCase() ?? '';
      const nodeDisplayName = item.nodeDisplayName?.toLowerCase() ?? '';
      return (
        name.includes(normalizedSearch) ||
        title.includes(normalizedSearch) ||
        description.includes(normalizedSearch) ||
        nodeName.includes(normalizedSearch) ||
        nodeDisplayName.includes(normalizedSearch)
      );
    });
  }

  return filtered;
}

export function buildAlertTrends(
  filteredAlerts: HistoryItem[],
  timeFilter: AlertHistoryRange,
  now = getServerNow(),
): AlertFrequencySeries {
  const niceBucketSizes = [1, 2, 3, 6, 12, 24, 48, 72, 168, 336, 720, 1440];
  const maxBuckets = 30;

  let bucketSizeHours: number;
  let computedRangeHours: number;
  let startTime: number;

  if (timeFilter === '24h') {
    bucketSizeHours = 1;
    computedRangeHours = 24;
    startTime = now - computedRangeHours * MS_PER_HOUR;
  } else if (timeFilter === '7d') {
    bucketSizeHours = 6;
    computedRangeHours = 7 * 24;
    startTime = now - computedRangeHours * MS_PER_HOUR;
  } else if (timeFilter === '30d') {
    bucketSizeHours = 24;
    computedRangeHours = 30 * 24;
    startTime = now - computedRangeHours * MS_PER_HOUR;
  } else if (!filteredAlerts.length) {
    bucketSizeHours = 24;
    computedRangeHours = 24;
    startTime = now - computedRangeHours * MS_PER_HOUR;
  } else {
    const earliest = filteredAlerts.reduce((min, alert) => {
      const alertTime = new Date(alert.startTime).getTime();
      return Math.min(min, alertTime);
    }, now);
    const rawRangeHours = Math.max(1, Math.ceil((now - earliest) / MS_PER_HOUR));
    const rawBucketSize = Math.max(1, Math.ceil(rawRangeHours / maxBuckets));
    bucketSizeHours = niceBucketSizes.find((size) => size >= rawBucketSize) ?? rawBucketSize;
    computedRangeHours = Math.max(rawRangeHours, bucketSizeHours);
    const bucketsNeeded = Math.min(
      Math.max(1, Math.ceil(computedRangeHours / bucketSizeHours)),
      maxBuckets,
    );
    startTime = now - bucketsNeeded * bucketSizeHours * MS_PER_HOUR;
  }

  const bucketCount = Math.min(
    Math.max(1, Math.ceil(computedRangeHours / bucketSizeHours)),
    maxBuckets,
  );
  startTime = Math.min(startTime, now - bucketCount * bucketSizeHours * MS_PER_HOUR);

  const buckets = new Array(bucketCount).fill(0);
  const severityBuckets: AlertSeverityCounts[] = Array.from({ length: bucketCount }, () => ({
    critical: 0,
    warning: 0,
    info: 0,
  }));
  const bucketTimes = new Array(bucketCount)
    .fill(0)
    .map((_, index) => startTime + index * bucketSizeHours * MS_PER_HOUR);

  const windowStart = startTime;
  const windowEnd = now;

  filteredAlerts.forEach((alert) => {
    const alertTime = new Date(alert.startTime).getTime();
    if (alertTime < windowStart || alertTime > windowEnd) return;

    const rawIndex = Math.floor((alertTime - windowStart) / (bucketSizeHours * MS_PER_HOUR));
    const bucketIndex = Math.min(bucketCount - 1, Math.max(0, rawIndex));
    if (bucketIndex >= 0 && bucketIndex < bucketCount) {
      buckets[bucketIndex]++;
      severityBuckets[bucketIndex][alertSeverityCountKey(alert.severity)]++;
    }
  });

  return {
    buckets,
    severityBuckets,
    max: Math.max(...buckets, 1),
    bucketSize: bucketSizeHours,
    bucketTimes,
    rangeStart: windowStart,
    rangeHours: bucketCount * bucketSizeHours,
  };
}

export function applyAlertHistoryWindow({
  filteredItems,
  timeFilter,
  selectedBarIndex,
  trends,
  now = getServerNow(),
}: {
  filteredItems: HistoryItem[];
  timeFilter: AlertHistoryRange;
  selectedBarIndex: number | null;
  trends: AlertTrendSeries;
  now?: number;
}) {
  let filtered = filteredItems;

  if (selectedBarIndex !== null) {
    const bucketStart = trends.bucketTimes[selectedBarIndex];
    if (bucketStart === undefined) return [];
    const bucketEnd = bucketStart + trends.bucketSize * MS_PER_HOUR;
    const isLastBucket = selectedBarIndex === trends.bucketTimes.length - 1;

    filtered = filtered.filter((alert) => {
      const alertTime = new Date(alert.startTime).getTime();
      return (
        alertTime >= bucketStart && (isLastBucket ? alertTime <= bucketEnd : alertTime < bucketEnd)
      );
    });
  } else if (timeFilter !== 'all') {
    const cutoffMap: Record<'24h' | '7d' | '30d', number> = {
      '24h': now - 24 * 60 * 60 * 1000,
      '7d': now - 7 * 24 * 60 * 60 * 1000,
      '30d': now - 30 * 24 * 60 * 60 * 1000,
    };
    const cutoff = cutoffMap[timeFilter];
    if (cutoff) {
      filtered = filtered.filter((alert) => new Date(alert.startTime).getTime() > cutoff);
    }
  }

  // Stable id tiebreaker: alerts fired in the same polling cycle share a
  // startTime and would otherwise scramble visually on re-render (#1218).
  return [...filtered].sort((a, b) => {
    const timeDiff = new Date(b.startTime).getTime() - new Date(a.startTime).getTime();
    if (timeDiff !== 0) return timeDiff;
    return a.id < b.id ? -1 : a.id > b.id ? 1 : 0;
  });
}

const MONTH_NAMES = [
  'January',
  'February',
  'March',
  'April',
  'May',
  'June',
  'July',
  'August',
  'September',
  'October',
  'November',
  'December',
];

export function getAlertHistoryDaySuffix(day: number) {
  if (day >= 11 && day <= 13) return 'th';
  return (['th', 'st', 'nd', 'rd'] as const)[day % 10] ?? 'th';
}

export function formatAlertHistoryGroupLabel(
  date: Date,
  todayStart: number,
  yesterdayStart: number,
) {
  const month = MONTH_NAMES[date.getMonth()];
  const day = date.getDate();
  const suffix = getAlertHistoryDaySuffix(day);
  const absoluteDate = `${month} ${day}${suffix}`;

  if (date.getTime() === todayStart) return `Today (${absoluteDate})`;
  if (date.getTime() === yesterdayStart) return `Yesterday (${absoluteDate})`;
  return absoluteDate;
}

export function getIncidentRowKey(alert: Pick<HistoryItem, 'id' | 'startTime'>) {
  return `${alert.id}::${alert.startTime}`;
}

export function groupAlertHistoryItems(alertData: HistoryItem[], nowMs = getServerNow()) {
  const now = new Date(nowMs);
  const todayDate = new Date(now.getFullYear(), now.getMonth(), now.getDate());
  const todayStart = todayDate.getTime();
  const yesterdayDate = new Date(todayDate);
  yesterdayDate.setDate(yesterdayDate.getDate() - 1);
  const yesterdayStart = yesterdayDate.getTime();

  const groups = new Map<
    number,
    {
      date: Date;
      label: string;
      fullLabel: string;
      alerts: HistoryItem[];
    }
  >();

  alertData.forEach((alert) => {
    const alertDate = new Date(alert.startTime);
    const dateOnly = new Date(alertDate.getFullYear(), alertDate.getMonth(), alertDate.getDate());
    const dateKey = dateOnly.getTime();

    if (!groups.has(dateKey)) {
      groups.set(dateKey, {
        date: dateOnly,
        label: formatAlertHistoryGroupLabel(dateOnly, todayStart, yesterdayStart),
        // Viewer's locale, not en-US: this is the day header a reader scrolls
        // past in the history, so it has to read in their own date order.
        fullLabel: dateOnly.toLocaleDateString(undefined, {
          weekday: 'long',
          year: 'numeric',
          month: 'long',
          day: 'numeric',
        }),
        alerts: [],
      });
    }

    groups.get(dateKey)!.alerts.push(alert);
  });

  return Array.from(groups.values()).sort((a, b) => b.date.getTime() - a.date.getTime());
}

export function getAlertBucketDurationLabel(bucketHours: number) {
  if (!Number.isFinite(bucketHours) || bucketHours <= 0) return '—';
  if (bucketHours % 24 === 0) {
    const days = bucketHours / 24;
    return `${days} day${days === 1 ? '' : 's'}`;
  }
  return `${bucketHours} hour${bucketHours === 1 ? '' : 's'}`;
}

// Whether an axis label at this scale names a time of day as well as a date.
const axisLabelShowsTime = (bucketHours: number, totalHours: number): boolean =>
  totalHours <= 48 || (totalHours <= 24 * 90 && (bucketHours <= 12 || totalHours <= 24 * 14));

/**
 * The first round local time at or after `timestamp` that an axis label can
 * name exactly: the next whole step of `bucketHours` within the day when the
 * label shows a time, otherwise the next local midnight. Bucket edges follow
 * the window start (now minus the range), so labelling them directly printed
 * times such as "11:50" and dated a day bar from its noon-ish edge.
 */
export function nextAlertAxisBoundary(
  timestamp: number,
  bucketHours: number,
  totalHours: number,
): number {
  const date = new Date(timestamp);
  const stepHours =
    axisLabelShowsTime(bucketHours, totalHours) && bucketHours < 24 && 24 % bucketHours === 0
      ? bucketHours
      : 24;
  const midnight = new Date(date.getFullYear(), date.getMonth(), date.getDate());
  for (let hour = 0; hour <= 24; hour += stepHours) {
    const boundary = new Date(
      midnight.getFullYear(),
      midnight.getMonth(),
      midnight.getDate(),
      hour,
    ).getTime();
    if (boundary >= timestamp) return boundary;
  }
  return new Date(midnight.getFullYear(), midnight.getMonth(), midnight.getDate() + 1).getTime();
}

export function formatAlertAxisTickLabel({
  timestamp,
  bucketHours,
  totalHours,
  locale,
  isEnd = false,
  now = getServerNow(),
}: {
  timestamp: number;
  bucketHours: number;
  totalHours: number;
  locale: string;
  isEnd?: boolean;
  now?: number;
}) {
  if (!Number.isFinite(timestamp)) return '—';

  if (isEnd && Math.abs(now - timestamp) < bucketHours * MS_PER_HOUR * 0.75) {
    return 'Now';
  }

  const date = new Date(timestamp);
  const options: Intl.DateTimeFormatOptions = {};

  if (totalHours <= 24 * 90) {
    options.month = 'short';
    options.day = 'numeric';
    if (axisLabelShowsTime(bucketHours, totalHours)) {
      // Minutes make the hour read as a time: 24-hour locales render a
      // bare hour as "8 Oct, 11", which looks like a stray number.
      options.hour = '2-digit';
      options.minute = '2-digit';
    }
  } else {
    options.year = 'numeric';
    options.month = 'short';
    options.day = 'numeric';
  }

  return date.toLocaleString(locale, options);
}

export function buildAlertRangeSummary(
  trends: AlertTrendSeries,
  locale: string,
  now = getServerNow(),
) {
  if (!trends.bucketTimes.length || trends.bucketSize <= 0) return null;

  const bucketHours = trends.bucketSize;
  const totalHours = Math.max(trends.rangeHours ?? bucketHours, bucketHours);
  const start = trends.bucketTimes[0];
  const end = start + trends.buckets.length * bucketHours * MS_PER_HOUR;

  return {
    startLabel: formatAlertAxisTickLabel({
      timestamp: start,
      bucketHours,
      totalHours,
      locale,
      now,
    }),
    endLabel: formatAlertAxisTickLabel({
      timestamp: end,
      bucketHours,
      totalHours,
      locale,
      isEnd: true,
      now,
    }),
  };
}

export function buildAlertAxisTicks(
  trends: AlertTrendSeries,
  locale: string,
  now = getServerNow(),
): AlertAxisTick[] {
  if (!trends.bucketTimes.length || trends.bucketSize <= 0) {
    return [];
  }

  const bucketHours = trends.bucketSize;
  const totalHours = Math.max(trends.rangeHours ?? bucketHours, bucketHours);
  const start = trends.bucketTimes[0];
  const totalDurationMs = Math.max(
    trends.buckets.length * bucketHours * MS_PER_HOUR,
    bucketHours * MS_PER_HOUR,
  );
  const end = start + totalDurationMs;
  const desiredTicks = Math.min(5, trends.bucketTimes.length + 1);
  const step = Math.max(1, Math.round(trends.bucketTimes.length / Math.max(1, desiredTicks - 1)));
  const formatTick = (timestamp: number, isEnd = false) =>
    formatAlertAxisTickLabel({ timestamp, bucketHours, totalHours, locale, isEnd, now });
  const ticks: Array<{ position: number; label: string }> = [];

  for (let index = 0; index < trends.bucketTimes.length; index += step) {
    // Inner ticks sit at the round time they name, at its true position; the
    // first tick below keeps the exact window start the range line shows.
    const ts =
      index === 0
        ? trends.bucketTimes[index]
        : nextAlertAxisBoundary(trends.bucketTimes[index], bucketHours, totalHours);
    const position = Math.min(1, Math.max(0, (ts - start) / (totalDurationMs || 1)));
    // Two edges can snap to one boundary when a clock change repeats an hour;
    // keep inner ticks clear of each other and of the end tick.
    const previous = ticks.at(-1)?.position ?? -1;
    if (index > 0 && (position >= 0.97 || position <= previous + 0.02)) continue;
    ticks.push({ position, label: formatTick(ts) });
  }

  const startTick = { position: 0, label: formatTick(start) };
  if (!ticks.length || ticks[0].position > 0.01) ticks.unshift(startTick);
  else ticks[0] = startTick;

  const endTick = { position: 1, label: formatTick(end, true) };
  const lastTick = ticks[ticks.length - 1];
  if (!lastTick || Math.abs(lastTick.position - 1) > 0.01) ticks.push(endTick);
  else ticks[ticks.length - 1] = endTick;

  return ticks.map((tick, index, array) => ({
    position: tick.position,
    label: tick.label,
    align: index === 0 ? 'start' : index === array.length - 1 ? 'end' : 'center',
  }));
}

export function buildSelectedBucketDetails(
  selectedBarIndex: number | null,
  trends: AlertTrendSeries,
  locale: string,
) {
  if (selectedBarIndex === null) return null;

  const bucketStart = trends.bucketTimes[selectedBarIndex];
  if (bucketStart === undefined) return null;
  const bucketEnd = bucketStart + trends.bucketSize * MS_PER_HOUR;
  return {
    rangeLabel: formatAlertBucketRange(bucketStart, bucketEnd, locale),
    start: bucketStart,
    end: bucketEnd,
  };
}
