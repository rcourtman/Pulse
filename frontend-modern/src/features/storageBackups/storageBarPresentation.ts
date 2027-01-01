import type { ZFSPool } from '@/types/api';
import { formatBytes, formatFullPercent } from '@/utils/format';
import { getZfsErrorSummary, hasZfsPoolErrors } from './storagePoolDetailPresentation';

type StorageBarTooltipRow = {
  label: string;
  value: string;
  bordered?: boolean;
};

type StorageBarZfsSummary = {
  hasErrors: boolean;
  isScrubbing: boolean;
  isResilvering: boolean;
  state: string;
  scan: string;
  errorSummary: string;
};

export const STORAGE_BAR_ROOT_CLASS = 'metric-text w-full h-5 flex items-center min-w-0';
export const STORAGE_BAR_STALE_CLASS = 'opacity-50';
export const STORAGE_BAR_PROGRESS_CLASS = 'h-full';
export const STORAGE_BAR_PULSE_OVERLAY_CLASS = 'absolute inset-0 w-full h-full animate-pulse';
export const STORAGE_BAR_LABEL_WRAP_CLASS =
  'absolute inset-0 flex items-center justify-center text-[10px] font-medium text-base-content leading-none pointer-events-none min-w-0 overflow-hidden';
export const STORAGE_BAR_LABEL_TEXT_CLASS =
  'max-w-full min-w-0 whitespace-nowrap overflow-hidden text-ellipsis px-0.5 text-center';
export const STORAGE_BAR_TOOLTIP_WRAP_CLASS = 'min-w-[160px]';
export const STORAGE_BAR_TOOLTIP_TITLE_CLASS =
  'font-medium mb-1 text-base-content border-b border-border pb-1';
export const STORAGE_BAR_TOOLTIP_LABEL_CLASS = 'text-muted';
export const STORAGE_BAR_TOOLTIP_VALUE_CLASS = 'text-base-content';
export const STORAGE_BAR_TOOLTIP_STALE_CLASS =
  'mt-1 pt-1 border-t border-border text-[11px] font-medium text-amber-800 dark:text-amber-300 max-w-[240px] wrap-break-word';
export const STORAGE_BAR_ZFS_SECTION_CLASS = 'mt-1 pt-1 border-t border-border';
export const STORAGE_BAR_ZFS_HEADING_CLASS = 'font-medium mb-0.5 text-blue-700 dark:text-blue-300';
export const STORAGE_BAR_ZFS_STATE_ROW_CLASS = 'flex justify-between gap-3 py-0.5';
export const STORAGE_BAR_ZFS_STATE_LABEL_CLASS = 'text-muted';

// A platform's own percentage wins over used/total: on PBS the total includes
// space that only root can use.
export const getStorageBarUsagePercent = (
  used: number,
  total: number,
  reportedPercent?: number | null,
): number => {
  if (total <= 0) return 0;
  if (typeof reportedPercent === 'number' && reportedPercent > 0) return reportedPercent;
  return (used / total) * 100;
};

// Phone-width tables only have room for the percentage inside the bar; the
// used/total sublabel stays in the tooltip and in the wider projections.
export const getStorageBarCompactLabel = (
  used: number,
  total: number,
  reportedPercent?: number | null,
): string => formatFullPercent(getStorageBarUsagePercent(used, total, reportedPercent));

export const getStorageBarLabel = (
  used: number,
  total: number,
  reportedPercent?: number | null,
  localCache = false,
): string =>
  `${getStorageBarCompactLabel(used, total, reportedPercent)} (${formatBytes(used)}/${formatBytes(total)}${localCache ? ' local cache' : ''})`;

export const getStorageBarTooltipTitle = (localCache = false): string =>
  localCache ? 'Local cache, not the S3 bucket' : 'Storage Details';

export const getStorageBarTooltipRowClass = (bordered = false): string =>
  `flex justify-between gap-3 py-0.5 ${bordered ? 'border-t border-border mt-0.5 pt-0.5' : ''}`;

export const getStorageBarZfsHeadingLabel = (): string => 'ZFS Status';

export const getStorageBarTooltipRows = (
  used: number,
  free: number,
  total: number,
): StorageBarTooltipRow[] => [
  { label: 'Used', value: formatBytes(used) },
  { label: 'Free', value: formatBytes(free) },
  { label: 'Total', value: formatBytes(total), bordered: true },
];

export const getStorageBarZfsSummary = (zfsPool?: ZFSPool): StorageBarZfsSummary | null => {
  if (!zfsPool) return null;

  const scan = zfsPool.scan || '';
  // The line stays after a scan ends: "scrub repaired 0B in 00:10:05 with 0
  // errors on ...", "resilvered 1.2G in ...", "scrub canceled on ...".
  const scanInProgress = /\b(in[ _]?progress|scanning|running)\b/i.test(scan);
  const hasErrors = hasZfsPoolErrors(zfsPool);

  return {
    hasErrors,
    isScrubbing: scanInProgress && scan.toLowerCase().includes('scrub'),
    isResilvering: scanInProgress && scan.toLowerCase().includes('resilver'),
    state: zfsPool.state,
    scan: scan && scan !== 'none' ? scan : '',
    errorSummary: hasErrors
      ? getZfsErrorSummary(
          zfsPool.readErrors || 0,
          zfsPool.writeErrors || 0,
          zfsPool.checksumErrors || 0,
          zfsPool.dataErrors || 0,
        )
      : '',
  };
};
