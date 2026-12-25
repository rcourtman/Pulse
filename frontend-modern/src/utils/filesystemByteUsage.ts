import type { Disk } from '@/types/api';

// A capacity or explicit unknown sentinel is not a healthy empty filesystem.
// DiskInfo omits genuine zero used bytes; retain that wire contract while
// requiring finite non-negative used bytes and a finite positive capacity.
export const getFilesystemByteUsagePercent = (disk: Disk): number | null => {
  if (typeof disk.usage === 'number' && disk.usage < 0) return null;
  const total = disk.total;
  const used = disk.used ?? 0;
  if (
    typeof total !== 'number' ||
    !Number.isFinite(total) ||
    total <= 0 ||
    !Number.isFinite(used) ||
    used < 0
  ) {
    return null;
  }
  const percent = (used / total) * 100;
  if (!Number.isFinite(percent)) return null;
  // Filesystems can hold space back from ordinary use. Agents then report the
  // fuller figure that df shows, and disk alerts fire on it, so show that one.
  const reported = disk.usage;
  return typeof reported === 'number' && reported <= 100 ? Math.max(percent, reported) : percent;
};

export const getFullestDiskPercent = (disks: Disk[] | undefined): number | undefined => {
  const percents = (disks ?? [])
    .map(getFilesystemByteUsagePercent)
    .filter((percent) => percent !== null);
  return percents.length > 0 ? Math.max(...percents) : undefined;
};
