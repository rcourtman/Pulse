import type { Disk } from '@/types/api';

import { getFilesystemByteUsagePercent } from '@/utils/filesystemByteUsage';
import { formatBytes } from '@/utils/format';
import {
  getMetricColorClass,
  resolveDiskDisplayThresholds,
  type DiskThresholdsResolver,
} from '@/utils/metricThresholds';

interface WorkloadsDiskPresentation {
  key: string;
  label: string;
  labelTitle?: string;
  progressClass: string;
  progressValue: number | null;
  progressWidth: string;
  typeLabel: string;
  usageText: string;
  usagePercentLabel: string;
}

const hasCapacity = (disk: Disk): disk is Disk & { total: number } =>
  typeof disk.total === 'number' && Number.isFinite(disk.total) && disk.total > 0;

// The poller reports usage -1 for mounts it can only see in the container
// config (capacity may be known, live usage is not). Capacity alone is not
// a measurement: omitted `used` must not become a healthy empty filesystem.
export const getWorkloadsDiskUsagePercent = (disk: Disk): number | null => {
  if (
    !hasCapacity(disk) ||
    typeof disk.used !== 'number' ||
    !Number.isFinite(disk.used) ||
    disk.used < 0 ||
    (typeof disk.usage === 'number' && (!Number.isFinite(disk.usage) || disk.usage < 0))
  ) {
    return null;
  }
  return getFilesystemByteUsagePercent(disk);
};

export const buildWorkloadsDiskPresentation = (
  disk: Disk,
  index: number,
  thresholds?: DiskThresholdsResolver,
  readState: 'current' | 'last-known' | 'unavailable' = 'current',
): WorkloadsDiskPresentation => {
  const label = disk.mountpoint || disk.device || 'Unknown';
  // Retention preserves identity and capacity, not a current utilization
  // measurement. Only an explicitly retained read may display old used bytes.
  const reading = readState === 'unavailable' ? { ...disk, used: undefined } : disk;
  const percent = getWorkloadsDiskUsagePercent(reading);
  const percentLabel = percent === null ? '—' : `${percent.toFixed(0)}%`;
  const usageText = !hasCapacity(reading)
    ? 'Usage unavailable'
    : `${percent === null || typeof reading.used !== 'number' ? '?' : formatBytes(reading.used)}/${formatBytes(reading.total)}`;

  return {
    key: `${disk.mountpoint ?? ''}:${disk.device ?? ''}:${index}`,
    label,
    labelTitle: label !== 'Unknown' ? label : undefined,
    progressClass:
      readState === 'current' && percent !== null
        ? getMetricColorClass(percent, 'disk', resolveDiskDisplayThresholds(thresholds, reading))
        : 'bg-surface-hover',
    progressValue: readState === 'current' ? percent : null,
    progressWidth:
      readState === 'current' && percent !== null ? `${Math.min(percent, 100)}%` : '0%',
    typeLabel: disk.type?.toUpperCase() ?? '',
    usageText,
    usagePercentLabel:
      readState === 'current'
        ? percentLabel
        : percentLabel === '—'
          ? 'Usage unavailable'
          : `Last known ${percentLabel}`,
  };
};
