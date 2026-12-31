import {
  compactDetailRows,
  compactDetailSections,
  makeDetailRow,
  type DetailRow,
  type DetailSection,
  type DetailValueTone,
} from '@/components/shared/detailSectionModel';
import { buildDrawerDiskListItems } from './DrawerDiskListCard';
import type { Alert, Disk } from '@/types/api';
import type { ResourceAvailabilityMeta } from '@/types/resource';
import { getAvailabilityProbePresentation } from '@/utils/availabilityProbePresentation';
import { normalizeDiskArray } from '@/utils/format';
import type { DiskThresholdsResolver } from '@/utils/metricThresholds';

export interface DrawerOverviewRow {
  label: string;
  value: string;
  valueClass?: string;
  title?: string;
}

export const cleanDrawerText = (value: string | null | undefined): string => {
  const trimmed = (value || '').trim();
  return trimmed && trimmed.toLowerCase() !== 'unknown' ? trimmed : '';
};

export const stripAgentPrefix = (value: string): string =>
  value.startsWith('agent:') ? value.slice('agent:'.length) : value;

export const getDetailTone = (valueClass: string | undefined): DetailValueTone => {
  if (valueClass?.includes('red') || valueClass?.includes('rose')) return 'danger';
  if (valueClass?.includes('yellow') || valueClass?.includes('amber')) return 'warning';
  if (valueClass?.includes('green') || valueClass?.includes('emerald')) return 'success';
  if (valueClass?.includes('blue') || valueClass?.includes('cyan')) return 'accent';
  return 'default';
};

export const toWrappedDetailRows = (rows: readonly DrawerOverviewRow[]): DetailRow[] =>
  compactDetailRows(
    rows.map((row) =>
      // Details is where a reader goes for the full value; wrap rather than
      // cut it off behind an ellipsis and a hover-only title.
      makeDetailRow(row.label, row.value, {
        title: row.title,
        tone: getDetailTone(row.valueClass),
        wrap: true,
      }),
    ),
  );

export const toStorageDetailRows = (
  disks: readonly Disk[] | null | undefined,
  thresholds: DiskThresholdsResolver | undefined,
  fallbackRows: readonly DrawerOverviewRow[],
): DetailRow[] => {
  const normalized = normalizeDiskArray(disks as Disk[] | undefined) ?? [];
  if (normalized.length < 2) return toWrappedDetailRows(fallbackRows);
  return compactDetailRows(
    buildDrawerDiskListItems(normalized, thresholds).map((disk) =>
      makeDetailRow(disk.label, disk.usageText, {
        title: disk.device ? `${disk.label} · ${disk.device}` : disk.label,
        tone: disk.percent === null ? 'muted' : getDetailTone(disk.textClass),
        wrap: true,
      }),
    ),
  );
};

interface DrawerMetricAlert {
  severity: 'warning' | 'critical';
  threshold?: number;
}

// An active alert on a charted metric tones that metric's reading and draws
// the alert's own trigger. The most severe active alert wins.
export const getDrawerMetricAlert = (
  alerts: readonly Alert[] | undefined,
  metric: string | readonly string[],
  options?: { unacknowledgedOnly?: boolean },
): DrawerMetricAlert | undefined => {
  const matches = (type: string) =>
    typeof metric === 'string' ? type === metric : metric.includes(type);
  let result: DrawerMetricAlert | undefined;
  for (const alert of alerts ?? []) {
    if (
      (options?.unacknowledgedOnly && alert.acknowledged) ||
      !matches(alert.type.trim().toLowerCase()) ||
      alert.level === 'info'
    ) {
      continue;
    }
    const severity = alert.level === 'critical' ? 'critical' : 'warning';
    if (result?.severity === 'critical' && severity === 'warning') continue;
    const threshold =
      typeof alert.threshold === 'number' && Number.isFinite(alert.threshold)
        ? alert.threshold
        : undefined;
    if (
      result &&
      result.severity === severity &&
      result.threshold !== undefined &&
      threshold === undefined
    ) {
      continue;
    }
    result = { severity, threshold };
  }
  return result;
};

// Alert types the Overview charts draw, keyed by chart metric. The alert engine
// judges I/O rates in MiB/s while the charts plot bytes per second, so those
// triggers are converted before they meet a chart scale.
const DRAWER_CHART_ALERT_TYPES: ReadonlyArray<{
  types: readonly string[];
  metric: string;
  scale: number;
}> = [
  { types: ['cpu', 'requested-cpu'], metric: 'cpu', scale: 1 },
  {
    types: ['memory', 'requested-memory', 'docker-container-memory-limit'],
    metric: 'memory',
    scale: 1,
  },
  { types: ['disk', 'disk-usage', 'requested-disk'], metric: 'disk', scale: 1 },
  { types: ['temperature', 'requested-temperature'], metric: 'temperature', scale: 1 },
  // A physical disk charts its temperature as smart_temp; Proxmox disks alert
  // as temperature and agent/TrueNAS disks as diskTemperature / disk_temperature.
  {
    types: [
      'temperature',
      'disktemperature',
      'disk_temperature',
      'disk-temperature',
      'requested-temperature',
    ],
    metric: 'smart_temp',
    scale: 1,
  },
  // Storage pools chart their capacity as usage, the alert's own metric.
  { types: ['usage', 'disk-usage', 'requested-disk'], metric: 'usage', scale: 1 },
  { types: ['diskread'], metric: 'diskread', scale: 1024 * 1024 },
  { types: ['diskwrite'], metric: 'diskwrite', scale: 1024 * 1024 },
  { types: ['networkin'], metric: 'netin', scale: 1024 * 1024 },
  { types: ['networkout'], metric: 'netout', scale: 1024 * 1024 },
];

interface DrawerChartAlert {
  severity: DrawerMetricAlert['severity'];
  /** The trigger in the chart's own unit; absent when the alert carries none. */
  value?: number;
}

// Active alerts on the Overview charts' metrics, keyed by chart metric. Every
// alert tones its reading; only one with a numeric trigger draws a line.
export const getDrawerChartAlerts = (
  alerts: readonly Alert[] | undefined,
  metrics: readonly string[],
): Record<string, DrawerChartAlert> => {
  const result: Record<string, DrawerChartAlert> = {};
  for (const { types, metric, scale } of DRAWER_CHART_ALERT_TYPES) {
    if (!metrics.includes(metric)) continue;
    const alert = getDrawerMetricAlert(alerts, types);
    if (!alert) continue;
    result[metric] = {
      severity: alert.severity,
      ...(typeof alert.threshold === 'number' ? { value: alert.threshold * scale } : {}),
    };
  }
  return result;
};

const isExceptionRow = (row: DetailRow): boolean =>
  row.tone === 'warning' || row.tone === 'danger' || row.lift === true;

// The drawer demotes inventory to a collapsed Details section, but a fact that
// says something is wrong or untrustworthy must stay in front whichever section
// owns it. Detail rows already carry that judgement as a warning/danger tone.
export const collectDrawerExceptionRows = (sections: readonly DetailSection[]): DetailRow[] => {
  const seen = new Set<string>();
  const rows: DetailRow[] = [];
  for (const section of sections) {
    for (const row of section.rows) {
      if (!isExceptionRow(row)) continue;
      const key = `${row.label}\u0000${row.value}`;
      if (seen.has(key)) continue;
      seen.add(key);
      rows.push(row);
    }
  }
  return rows;
};

// Lifted rows move rather than repeat: each fact appears once in the drawer.
export const withoutDrawerExceptionRows = (sections: readonly DetailSection[]): DetailSection[] =>
  compactDetailSections(
    sections.map((section) => ({
      ...section,
      rows: section.rows.filter((row) => !isExceptionRow(row)),
    })),
  );

// An active alert states these rows' condition already, at its own severity.
// The row then stays in Details rather than repeating the alert in front.
const ALERT_STATED_ROW_LABELS: Record<string, string> = {
  'docker-container-health': 'Health check',
  'docker-container-state': 'Observed state',
  'docker-container-exit': 'Observed state',
  'docker-container-restart-loop': 'Restarts',
  // An update alert reports availability. The Image update row also carries
  // the review control or the steps for a manual update, so keep it in front.
  'docker-host-offline': 'Observed state',
  'host-offline': 'Observed state',
  offline: 'Observed state',
  'disk-health': 'Health',
  'disk-wearout': 'Health',
  temperature: 'Temperature',
  diskTemperature: 'Temperature',
  disk_temperature: 'Temperature',
  'disk-temperature': 'Temperature',
  'requested-temperature': 'Temperature',
};

export const getAlertStatedRowLabels = (alerts: readonly { type: string }[]): Set<string> =>
  new Set(alerts.map((alert) => ALERT_STATED_ROW_LABELS[alert.type]).filter(Boolean));

/**
 * Splits inventory into rows lifted in front and the sections left for
 * Details. A warning, danger or actionable row is lifted unless one of the
 * resource's own alerts already states it, in which case it stays in Details.
 */
export const partitionDrawerExceptionRows = (
  sections: readonly DetailSection[],
  statedByAlerts: ReadonlySet<string> = new Set(),
): { lifted: DetailRow[]; details: DetailSection[] } => {
  const lifts = (row: DetailRow) => isExceptionRow(row) && !statedByAlerts.has(row.label);
  return {
    lifted: collectDrawerExceptionRows(sections).filter(lifts),
    details: compactDetailSections(
      sections.map((section) => ({ ...section, rows: section.rows.filter((row) => !lifts(row)) })),
    ),
  };
};

// "Passing" needs a healthy result that is still fresh. A success whose
// evidence has expired, or whose freshness is unknown, is not summarised away:
// its card stays in front, where it says Stale.
export const isDrawerAvailabilityHealthy = (
  check: ResourceAvailabilityMeta,
  now: number,
): boolean => {
  const up = check.aggregateState ? check.aggregateState === 'healthy' : check.available === true;
  if (!up) return false;
  const presentation = getAvailabilityProbePresentation(
    {
      type: 'network-endpoint',
      platformType: 'availability',
      status: 'online',
      availability: check,
    },
    new Date(now),
  );
  return presentation?.freshnessLabel === 'fresh';
};
