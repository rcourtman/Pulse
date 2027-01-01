// Type-safe formatting utilities
import type { Disk } from '@/types/api';
import { parseBackupTimestampMs } from './backupTimestamp';
import { getServerNow } from './relativeTimeClock';
import { getFilesystemByteUsagePercent } from './filesystemByteUsage';

type DiskInput = {
  device?: string;
  mountpoint?: string;
  filesystem?: string;
  type?: string;
  total?: number;
  used?: number;
  free?: number;
  usage?: number;
};

const NON_OPERATIONAL_DISK_MOUNT_PREFIXES = [
  '/System/Volumes/',
  '/Library/Developer/CoreSimulator/Volumes/',
];

const NON_OPERATIONAL_DISK_MOUNTPOINTS = new Set([
  '/boot/efi',
  '/boot/firmware',
  '/etc/pve',
  'System Reserved',
]);

function shouldDisplayDisk(disk: DiskInput): boolean {
  const mountpoint = disk.mountpoint?.trim() ?? '';
  if (!mountpoint) return true;
  if (NON_OPERATIONAL_DISK_MOUNTPOINTS.has(mountpoint)) return false;
  if (mountpoint.includes('System Reserved')) return false;
  return !NON_OPERATIONAL_DISK_MOUNT_PREFIXES.some((prefix) => mountpoint.startsWith(prefix));
}

/**
 * Format bytes to human-readable string with dynamic precision.
 * @param bytes - Number of bytes to format
 * @param decimals - Number of decimal places, or 'auto' for dynamic precision:
 *   - Values < 10: 2 decimals (e.g., "5.94 GB")
 *   - Values 10-100: 1 decimal (e.g., "45.2 GB")
 *   - Values >= 100: 0 decimals (e.g., "256 GB")
 *   - Plain bytes: 0 decimals (e.g., "5 B")
 */
export function formatBytes(bytes: number, decimals: number | 'auto' = 'auto'): string {
  if (!Number.isFinite(bytes) || bytes <= 0) return '0 B';

  const k = 1024;
  const sizes = ['B', 'KB', 'MB', 'GB', 'TB', 'PB'];
  let i = Math.min(Math.max(0, Math.floor(Math.log(bytes) / Math.log(k))), sizes.length - 1);

  const formatIn = (unit: number): string => {
    const value = bytes / Math.pow(k, unit);
    if (decimals !== 'auto') return value.toFixed(decimals);
    if (unit === 0 || value >= 100) return value.toFixed(0);
    return value.toFixed(value < 10 ? 2 : 1);
  };

  let text = formatIn(i);
  // Rounding can reach the next unit: 1023.9 KB is "1.00 MB", not "1024 KB".
  if (Number(text) >= k && i < sizes.length - 1) {
    i += 1;
    text = formatIn(i);
  }

  return `${text} ${sizes[i]}`;
}

export function formatSpeed(bytesPerSecond: number, decimals: number | 'auto' = 'auto'): string {
  if (!bytesPerSecond || bytesPerSecond < 0) return '0 B/s';
  return `${formatBytes(bytesPerSecond, decimals)}/s`;
}

const COMPACT_SPEED_UNITS = ['K', 'M', 'G', 'T', 'P', 'E'];

/**
 * Transfer rate for a dense cell that shares its width with a chart: binary
 * unit letter, no "/s", one decimal below 10 ("3.3M", "512K"). Sub-kilobyte
 * rates read "<1K" so idle chatter is not dressed up as a measurement.
 */
export function formatCompactSpeed(bytesPerSecond: number): string {
  if (!Number.isFinite(bytesPerSecond) || bytesPerSecond <= 0) return '0';
  if (bytesPerSecond < 1024) return '<1K';

  let value = bytesPerSecond / 1024;
  let unit = 0;
  while (value >= 1024 && unit < COMPACT_SPEED_UNITS.length - 1) {
    value /= 1024;
    unit += 1;
  }
  // Exabytes per second is already a wrapped counter, not a measurement; keep
  // anything beyond it to the slot's width rather than printing an exponent.
  if (unit === COMPACT_SPEED_UNITS.length - 1 && value >= 1023.5) return '>1023E';
  if (value < 9.95) return `${value.toFixed(1)}${COMPACT_SPEED_UNITS[unit]}`;

  const rounded = Math.round(value);
  if (rounded >= 1024 && unit < COMPACT_SPEED_UNITS.length - 1) {
    return `1.0${COMPACT_SPEED_UNITS[unit + 1]}`;
  }
  return `${rounded}${COMPACT_SPEED_UNITS[unit]}`;
}

export function formatObservedSpeed(bytesPerSecond: number | null | undefined): string {
  return typeof bytesPerSecond === 'number' &&
    Number.isFinite(bytesPerSecond) &&
    bytesPerSecond >= 0
    ? formatSpeed(bytesPerSecond)
    : '-';
}

export function formatPercent(value: number): string {
  if (!Number.isFinite(value)) return '0%';
  const abs = Math.abs(value);
  if (abs === 0) return '0%';
  if (abs < 0.5) {
    return '0%';
  }
  return `${Math.round(value)}%`;
}

/** How full something is: never rounded up to 100% while some space is left. */
export function formatFullPercent(value: number): string {
  if (value >= 99.5 && value < 100) return `${(Math.floor(value * 10) / 10).toFixed(1)}%`;
  return formatPercent(value);
}

/** Keep small observed CPU readings distinct from an actual zero. */
export function formatCpuPercent(value: number): string {
  if (!Number.isFinite(value)) return '—';
  if (value > 0 && value < 0.1) return '<0.1%';
  if (value > 0 && value < 10) return `${value.toFixed(1).replace(/\.0$/, '')}%`;
  return formatPercent(value);
}

export function formatNumber(value: number): string {
  if (!Number.isFinite(value)) return '0';
  return value.toLocaleString();
}

export function formatUptime(seconds: number, condensed = false): string {
  if (!seconds || seconds < 0) return '0s';

  const days = Math.floor(seconds / 86400);
  const hours = Math.floor((seconds % 86400) / 3600);
  const minutes = Math.floor((seconds % 3600) / 60);

  if (days > 0) {
    return condensed ? `${days}d` : `${days}d ${hours}h`;
  } else if (hours > 0) {
    return condensed ? `${hours}h` : `${hours}h ${minutes}m`;
  } else {
    return `${minutes}m`;
  }
}

export function formatAbsoluteTime(timestamp: number | undefined): string {
  if (typeof timestamp !== 'number' || !Number.isFinite(timestamp) || timestamp <= 0) return '';
  const date = new Date(timestamp);

  const months = [
    'Jan',
    'Feb',
    'Mar',
    'Apr',
    'May',
    'Jun',
    'Jul',
    'Aug',
    'Sep',
    'Oct',
    'Nov',
    'Dec',
  ];

  const month = months[date.getMonth()];
  const day = date.getDate();
  const hours = date.getHours().toString().padStart(2, '0');
  const minutes = date.getMinutes().toString().padStart(2, '0');

  return `${day} ${month} ${hours}:${minutes}`;
}

function relativeTimeInputMs(timestamp: number | string | Date): number {
  if (typeof timestamp === 'number') return timestamp;
  if (typeof timestamp === 'string') return new Date(timestamp).getTime();
  return timestamp.getTime();
}

/**
 * Format a timestamp as a human-readable relative age ("5m ago").
 * ALL relative ages MUST use this function. It is past-only: a time ahead of
 * `now` is clock skew on something already observed and reads as "just now".
 * A time meant to be in the future (an expiry, a reminder, a schedule) uses
 * formatTimeUntil instead.
 *
 * @param timestamp - Unix ms number, ISO date string, Date object, or undefined
 * @param options.compact - Use short format: "5m ago" instead of "5 mins ago"
 * @param options.emptyText - Text for falsy input (default: '')
 * @param options.now - The time to measure from (default: Date.now()). A cell
 *   that must keep its age current passes the shared relative-time clock.
 */
export function formatRelativeTime(
  timestamp: number | string | Date | undefined,
  options?: { compact?: boolean; emptyText?: string; now?: number },
): string {
  if (!timestamp) return options?.emptyText ?? '';

  const inputMs = relativeTimeInputMs(timestamp);
  // Reject unparseable inputs, Unix epoch 0 ("1970-01-01T00:00:00Z"), and
  // Go's unset time.Time zero value ("0001-01-01T00:00:00Z", negative ms).
  if (!Number.isFinite(inputMs) || inputMs <= 0) {
    return options?.emptyText ?? '';
  }

  const diffMs = (options?.now ?? getServerNow()) - inputMs;
  return formatTimeDiff(diffMs, options?.compact);
}

/**
 * Format a future timestamp as a countdown: "in 3h" (compact) or "in 3 hours".
 * ALL relative future times (expiries, reminders, schedules) MUST use this
 * function, because formatRelativeTime reads any future time as "just now".
 *
 * Unlike an age, a countdown rounds to the nearest unit, so a 24-hour
 * suppression set a moment ago reads "in 1d" rather than "in 23h".
 *
 * @param timestamp - Unix ms number, ISO date string, Date object, or undefined
 * @param options.compact - Use short format: "in 5m" instead of "in 5 mins"
 * @param options.emptyText - Text for falsy or unparseable input (default: '')
 * @param options.dueText - Text once the time has arrived or passed (default: 'now')
 * @param options.now - The time to count down from (default: server-anchored now). A
 *   countdown that must keep moving passes the shared relative-time clock.
 */
export function formatTimeUntil(
  timestamp: number | string | Date | undefined,
  options?: { compact?: boolean; emptyText?: string; dueText?: string; now?: number },
): string {
  if (!timestamp) return options?.emptyText ?? '';

  const remainingMs = relativeTimeInputMs(timestamp) - (options?.now ?? getServerNow());
  if (!Number.isFinite(remainingMs)) return options?.emptyText ?? '';
  if (remainingMs <= 0) return options?.dueText ?? 'now';
  if (remainingMs < 60_000) return 'in under a minute';

  const compact = options?.compact;
  const inUnits = (value: number, short: string, singular: string, plural: string) =>
    compact ? `in ${value}${short}` : `in ${value} ${value === 1 ? singular : plural}`;

  const minutes = Math.round(remainingMs / 60_000);
  if (minutes < 60) return inUnits(minutes, 'm', 'min', 'mins');
  const hours = Math.round(remainingMs / 3_600_000);
  if (hours < 24) return inUnits(hours, 'h', 'hour', 'hours');
  const days = Math.round(remainingMs / 86_400_000);
  if (compact || days < 30) return inUnits(days, 'd', 'day', 'days');
  const months = Math.round(remainingMs / (30 * 86_400_000));
  if (months < 12) return inUnits(months, '', 'month', 'months');
  return inUnits(Math.round(remainingMs / (365 * 86_400_000)), '', 'year', 'years');
}

/**
 * Formats a time difference in milliseconds to a human-readable string.
 * Internal helper used by formatRelativeTime and formatBackupAge.
 */
function formatTimeDiff(diffMs: number, compact?: boolean): string {
  // Handle invalid or future timestamps
  if (isNaN(diffMs) || !isFinite(diffMs)) return '';
  if (diffMs < 0) return compact ? 'just now' : '0s ago';

  const diffSeconds = Math.floor(diffMs / 1000);
  const diffMinutes = Math.floor(diffSeconds / 60);
  const diffHours = Math.floor(diffMinutes / 60);
  const diffDays = Math.floor(diffHours / 24);
  const diffMonths = Math.floor(diffDays / 30);
  const diffYears = Math.floor(diffDays / 365);

  if (compact) {
    if (diffSeconds < 60) return 'just now';
    if (diffMinutes < 60) return `${diffMinutes}m ago`;
    if (diffHours < 24) return `${diffHours}h ago`;
    return `${diffDays}d ago`;
  }

  if (diffSeconds < 60) {
    return `${diffSeconds}s ago`;
  } else if (diffMinutes < 60) {
    return diffMinutes === 1 ? '1 min ago' : `${diffMinutes} mins ago`;
  } else if (diffHours < 24) {
    return diffHours === 1 ? '1 hour ago' : `${diffHours} hours ago`;
  } else if (diffDays < 30) {
    return diffDays === 1 ? '1 day ago' : `${diffDays} days ago`;
  } else if (diffDays < 365) {
    // Twelve 30-day months end five days before a year does.
    const months = Math.min(diffMonths, 11);
    return months === 1 ? '1 month ago' : `${months} months ago`;
  } else {
    return diffYears === 1 ? '1 year ago' : `${diffYears} years ago`;
  }
}

export type BackupStatus = 'fresh' | 'stale' | 'overdue' | 'never' | 'unknown';

export interface BackupInfo {
  status: BackupStatus;
  ageMs: number | null;
  ageFormatted: string;
}

// Both the table disclosure and guest drawer must identify the same instant,
// even when the browser's local date differs from the provider's. This only
// formats a timestamp; callers still admit completed evidence with getBackupInfo.
export function formatBackupCompletionTime(
  timestamp: string | number | Date,
): { completedAt: string; dateLabel: string } | null {
  const ms =
    typeof timestamp === 'string'
      ? parseBackupTimestampMs(timestamp)
      : timestamp instanceof Date
        ? timestamp.getTime()
        : timestamp;
  if (ms === undefined || !Number.isFinite(ms) || ms <= 0) return null;
  const date = new Date(ms);
  if (!Number.isFinite(date.getTime())) return null;
  const completedAt = date.toISOString();
  return {
    completedAt,
    dateLabel: completedAt.replace('T', ' ').replace(/\.\d{3}Z$/, ' UTC'),
  };
}

// Default thresholds (used when no config is provided)
const DEFAULT_FRESH_HOURS = 24;
const DEFAULT_STALE_HOURS = 72;

export interface BackupThresholds {
  freshHours?: number;
  staleHours?: number;
  /** The guest's own backup override set Fresh Hours, not the global default. */
  freshHoursFromOverride?: boolean;
  /** The guest's own backup override set Stale Hours, not the global default. */
  staleHoursFromOverride?: boolean;
}

/** The fresh and stale limits a backup is judged by, defaults filled in. */
export function resolveBackupThresholds(thresholds?: BackupThresholds): {
  freshHours: number;
  staleHours: number;
} {
  return {
    freshHours: thresholds?.freshHours ?? DEFAULT_FRESH_HOURS,
    staleHours: thresholds?.staleHours ?? DEFAULT_STALE_HOURS,
  };
}

/**
 * Analyzes backup freshness for a guest.
 * @param lastBackup - ISO timestamp string or Unix timestamp (ms)
 * @param thresholds - Optional thresholds for fresh/stale determination (in hours)
 * @param now - Optional current time override for deterministic consumers and tests
 * @returns BackupInfo with status and formatted age
 */
export function getBackupInfo(
  lastBackup: string | number | null | undefined,
  thresholds?: BackupThresholds,
  now: number | Date = getServerNow(),
): BackupInfo {
  // These sentinels mean the current inventory reports no completion time,
  // not that no backup exists or that this guest has never been backed up.
  // Keep the legacy 'never' key distinct from a present, unusable timestamp.
  if (lastBackup === null || lastBackup === undefined || lastBackup === '' || lastBackup === 0) {
    return { status: 'never', ageMs: null, ageFormatted: 'No completed backup reported' };
  }

  const timestamp =
    typeof lastBackup === 'string' ? parseBackupTimestampMs(lastBackup) : lastBackup;

  if (
    timestamp === undefined ||
    !Number.isFinite(timestamp) ||
    timestamp <= 0 ||
    !Number.isFinite(new Date(timestamp).getTime())
  ) {
    return {
      status: 'unknown',
      ageMs: null,
      ageFormatted: 'Backup time unavailable: invalid timestamp.',
    };
  }

  const nowMs = typeof now === 'number' ? now : now.getTime();
  if (!Number.isFinite(nowMs) || !Number.isFinite(new Date(nowMs).getTime())) {
    return {
      status: 'unknown',
      ageMs: null,
      ageFormatted: 'Backup age unavailable: invalid current time.',
    };
  }
  if (timestamp > nowMs) {
    return {
      status: 'unknown',
      ageMs: null,
      ageFormatted:
        'Backup time unavailable: timestamp is in the future. Check the Proxmox and browser clocks.',
    };
  }
  const ageMs = nowMs - timestamp;

  const { freshHours, staleHours } = resolveBackupThresholds(thresholds);
  const freshThresholdMs = freshHours * 60 * 60 * 1000;
  const staleThresholdMs = staleHours * 60 * 60 * 1000;

  let status: BackupStatus;
  if (ageMs <= freshThresholdMs) {
    status = 'fresh';
  } else if (ageMs <= staleThresholdMs) {
    status = 'stale';
  } else {
    status = 'overdue';
  }

  return {
    status,
    ageMs,
    ageFormatted: formatTimeDiff(ageMs),
  };
}

/**
 * Format disk power-on hours into a human-readable duration.
 * ALL power-on-hours formatting MUST use this function.
 */
export function formatPowerOnHours(hours: number, condensed = false): string {
  if (hours >= 8760) {
    const years = (hours / 8760).toFixed(1);
    return condensed ? `${years}y` : `${years} years`;
  }
  if (hours >= 24) {
    const days = Math.round(hours / 24);
    return condensed ? `${days}d` : `${days} ${days === 1 ? 'day' : 'days'}`;
  }
  return condensed ? `${hours}h` : `${hours} ${hours === 1 ? 'hour' : 'hours'}`;
}

// Metric bar labels are set at text-[10px]: the value semibold (with tabular
// digits while it animates), any detail after it at normal weight. Glyph
// widths in that type vary too much for a per-character constant (a digit is
// more than twice as wide as a full stop), so label widths are summed from
// per-glyph advances of the font the browser actually renders. A hidden probe
// carrying the label's own type classes measures them once.
const LABEL_FONT_PX = 10;
const LABEL_PROBE_FIRST_CODE = 0x20;
const LABEL_PROBE_LAST_CODE = 0x7e;
const LABEL_PROBE_REPEAT = 16;

interface LabelGlyphAdvances {
  // Semibold; a digit takes the wider of its proportional and tabular advance.
  value: readonly number[];
  // Normal weight.
  detail: readonly number[];
}

// Advances in px for U+0020..U+007E as the probe reads them in Chrome with the
// macOS system font (2026-10-03). They stand in wherever layout is
// unavailable, such as unit tests.
const FALLBACK_LABEL_GLYPH_ADVANCES: LabelGlyphAdvances = {
  value: [
    2.78, 3.54, 5.51, 6.7, 6.7, 10.11, 7.46, 3.43, 4.25, 4.25, 4.92, 6.7, 3.43, 4.92, 3.43, 3.37,
    6.79, 6.7, 6.7, 6.7, 6.85, 6.7, 6.8, 6.7, 6.88, 6.8, 3.43, 3.43, 6.7, 6.7, 6.7, 5.55, 9.36,
    7.25, 6.93, 7.45, 7.52, 6.25, 6.01, 7.68, 7.82, 3.13, 5.92, 7.05, 5.98, 9.08, 7.71, 7.93, 6.73,
    7.93, 6.93, 6.75, 6.64, 7.65, 7.18, 10.08, 7.25, 7.03, 6.83, 4.25, 3.37, 4.25, 6.7, 5.88, 5.12,
    5.89, 6.51, 5.9, 6.51, 6.03, 4.08, 6.46, 6.3, 2.86, 2.86, 5.94, 2.93, 9.24, 6.25, 6.22, 6.47,
    6.47, 4.35, 5.55, 4.11, 6.25, 5.82, 8.35, 5.74, 5.91, 5.69, 4.25, 2.98, 4.25, 6.7,
  ],
  detail: [
    2.93, 3.23, 4.9, 6.42, 6.42, 9.38, 7.24, 3.09, 3.94, 3.94, 4.84, 6.42, 3.09, 4.84, 3.09, 3.17,
    6.42, 4.76, 6.16, 6.39, 6.56, 6.3, 6.49, 6, 6.51, 6.49, 3.09, 3.09, 6.42, 6.42, 6.42, 5.25, 9.3,
    6.86, 6.69, 7.28, 7.39, 6.08, 5.84, 7.59, 7.54, 2.8, 5.5, 6.71, 5.8, 8.86, 7.54, 7.84, 6.47,
    7.84, 6.66, 6.49, 6.46, 7.5, 6.86, 9.8, 6.91, 6.67, 6.74, 3.94, 3.17, 3.94, 6.42, 5.59, 5.12,
    5.64, 6.26, 5.72, 6.26, 5.84, 3.74, 6.22, 6.01, 2.59, 2.59, 5.55, 2.65, 8.82, 5.96, 6.03, 6.23,
    6.22, 4.02, 5.27, 3.75, 5.96, 5.54, 7.87, 5.37, 5.55, 5.51, 3.94, 2.71, 3.94, 6.42,
  ],
};

let labelGlyphAdvances: LabelGlyphAdvances | undefined;
let labelGlyphAdvancesPixelRatio = 0;

function measureLabelGlyphAdvances(): LabelGlyphAdvances | null {
  if (typeof document === 'undefined' || !document.body) return null;

  const probe = document.createElement('div');
  probe.setAttribute('aria-hidden', 'true');
  probe.className =
    'pointer-events-none invisible fixed left-0 top-0 whitespace-pre font-sans text-[10px] leading-none';
  const addGroup = (className: string, firstCode: number, lastCode: number) => {
    const group = document.createElement('div');
    group.className = className;
    for (let code = firstCode; code <= lastCode; code++) {
      const cell = document.createElement('div');
      cell.className = 'w-max';
      cell.textContent = String.fromCharCode(code).repeat(LABEL_PROBE_REPEAT);
      group.appendChild(cell);
    }
    probe.appendChild(group);
    return group;
  };
  const semiboldGroup = addGroup('font-semibold', LABEL_PROBE_FIRST_CODE, LABEL_PROBE_LAST_CODE);
  const tabularGroup = addGroup('font-semibold tabular-nums', 0x30, 0x39);
  const normalGroup = addGroup('font-normal', LABEL_PROBE_FIRST_CODE, LABEL_PROBE_LAST_CODE);

  document.body.appendChild(probe);
  const read = (group: HTMLElement) =>
    Array.from(group.children, (cell) => cell.getBoundingClientRect().width / LABEL_PROBE_REPEAT);
  const semibold = read(semiboldGroup);
  const tabular = read(tabularGroup);
  const normal = read(normalGroup);
  probe.remove();

  // No layout (jsdom), or a stubbed one that reports every box alike.
  const at = (advances: number[], glyph: string) =>
    advances[glyph.charCodeAt(0) - LABEL_PROBE_FIRST_CODE];
  if (!(at(normal, '.') > 0 && at(normal, 'M') > at(normal, '.'))) return null;

  const firstDigit = 0x30 - LABEL_PROBE_FIRST_CODE;
  tabular.forEach((advance, digit) => {
    semibold[firstDigit + digit] = Math.max(semibold[firstDigit + digit], advance);
  });
  return { value: semibold, detail: normal };
}

function getLabelGlyphAdvances(): LabelGlyphAdvances {
  // Zoom changes how glyph advances round, so the table is per pixel ratio.
  const pixelRatio = typeof window === 'undefined' ? 1 : window.devicePixelRatio || 1;
  if (!labelGlyphAdvances || pixelRatio !== labelGlyphAdvancesPixelRatio) {
    labelGlyphAdvances = measureLabelGlyphAdvances() ?? FALLBACK_LABEL_GLYPH_ADVANCES;
    labelGlyphAdvancesPixelRatio = pixelRatio;
  }
  return labelGlyphAdvances;
}

function sumLabelGlyphAdvances(text: string, advances: readonly number[]): number {
  let width = 0;
  for (let index = 0; index < text.length; index++) {
    // A glyph outside the measured range counts as a full em.
    width += advances[text.charCodeAt(index) - LABEL_PROBE_FIRST_CODE] ?? LABEL_FONT_PX;
  }
  return width;
}

interface EstimateTextWidthOptions {
  /** Text that follows at normal weight, such as ` (265 GB/440 GB)`. */
  detail?: string;
  /** Label font size in px when it is not the bar label's 10px. */
  fontPx?: number;
}

/**
 * Estimate the rendered width in px of a metric bar label: `text` semibold,
 * `options.detail` after it at normal weight. The result is the text alone,
 * rounded up; callers add the padding their label sits in.
 * Used for determining if labels fit inside metric bars.
 * ALL text-width estimation MUST use this function.
 */
export function estimateTextWidth(text: string, options: EstimateTextWidthOptions = {}): number {
  const advances = getLabelGlyphAdvances();
  const width =
    sumLabelGlyphAdvances(text, advances.value) +
    sumLabelGlyphAdvances(options.detail ?? '', advances.detail);
  return Math.ceil((width * (options.fontPx ?? LABEL_FONT_PX)) / LABEL_FONT_PX);
}

/**
 * Format anomaly ratio for display in metric bars.
 * Returns null if no meaningful anomaly, or a short indicator string.
 * ALL anomaly ratio formatting MUST use this function.
 */
/** CSS class for anomaly severity badge text color. */
export const ANOMALY_SEVERITY_CLASS: Record<string, string> = {
  critical: 'text-red-700 dark:text-red-400',
  high: 'text-orange-700 dark:text-orange-400',
  medium: 'text-amber-700 dark:text-yellow-400',
  low: 'text-blue-700 dark:text-blue-400',
};

export function formatAnomalyRatio(
  anomaly: { baseline_mean: number; current_value: number } | null | undefined,
): string | null {
  if (!anomaly || anomaly.baseline_mean === 0) return null;
  const ratio = anomaly.current_value / anomaly.baseline_mean;
  if (ratio >= 2) return `${ratio.toFixed(1)}x`;
  if (ratio >= 1.5) return '↑↑';
  if (ratio < 1) return '↓';
  return '↑';
}

/**
 * Shorten image registry URLs to the image leaf plus tag.
 * e.g., "ghcr.io/rcourtman/pulse:latest" -> "pulse:latest"
 */
export function getShortImageName(fullImage: string | undefined): string {
  if (!fullImage) return '—';
  // Handle case with @sha256: digests
  const cleanImage = fullImage.split('@')[0];
  const parts = cleanImage.split('/');
  return parts.at(-1) || cleanImage || '—';
}

/**
 * A Disk whose numeric fields are guaranteed present. The wire type leaves
 * them optional (the unified resources payload omits zero values); these
 * helpers compute and default them so consumers can render without guards.
 */
export type NormalizedDisk = Disk & {
  total: number;
  used: number;
  free: number;
  usage: number;
  filesystem?: string;
};

/**
 * Normalize raw disk objects (from API/agent) into proper Disk[].
 * Settles `usage` as every disk reading shows it and defaults missing fields.
 */
export function normalizeDiskArray(disks?: DiskInput[]): NormalizedDisk[] | undefined {
  if (!disks || disks.length === 0) return undefined;
  const normalized = disks.filter(shouldDisplayDisk).map((d) => {
    const total = d.total ?? 0;
    const used = d.used ?? 0;
    const free = d.free ?? (total > 0 ? Math.max(0, total - used) : 0);
    // usage < 0 is the poller's "usage unknown" sentinel (e.g. LXC mounts
    // known only from the guest config, #1477) — preserve it rather than
    // fabricating a computed percent.
    const usage =
      typeof d.usage === 'number' && d.usage < 0
        ? -1
        : (getFilesystemByteUsagePercent({ total, used, usage: d.usage }) ?? 0);
    return {
      total,
      used,
      free,
      usage,
      mountpoint: d.mountpoint,
      type: d.filesystem ?? d.type,
      ...(d.filesystem ? { filesystem: d.filesystem } : {}),
      device: d.device,
    };
  });
  return normalized.length > 0 ? normalized : undefined;
}
