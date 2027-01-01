import { formatFullPercent } from '@/utils/format';
import {
  getGroupedTableRowCellClass,
  getInteractiveGroupedTableRowClass,
} from '@/components/shared/groupedTableRowPresentation';
import type { NormalizedHealth } from './models';
import type { StorageGroupedRecords } from '@/components/Storage/useStorageModel';
import { getStorageHealthPresentation } from './healthPresentation';

interface StorageGroupHealthCountPresentation {
  health: NormalizedHealth;
  count: number;
  label: string;
  dotClass: string;
  countClass: string;
}

export type StorageUsageReading = 'current' | 'mixed' | 'last-known';

interface StorageGroupRowPresentation {
  label: string;
  showUsage: boolean;
  reading: StorageUsageReading;
  staleCount: number;
  staleSummary: string;
  usagePercentLabel: string;
  poolCountLabel: string;
  healthCounts: StorageGroupHealthCountPresentation[];
}

export const STORAGE_GROUP_ROW_CLASS = getInteractiveGroupedTableRowClass('border-b border-border');
export const STORAGE_GROUP_ROW_CELL_CLASS = getGroupedTableRowCellClass();
export const STORAGE_GROUP_ROW_CONTENT_CLASS = 'flex flex-wrap items-center gap-x-3 gap-y-1';
export const STORAGE_GROUP_ROW_LABEL_CLASS =
  'text-[11px] font-semibold text-base-content w-[140px] shrink-0 truncate';
export const STORAGE_GROUP_ROW_USAGE_WRAP_CLASS = 'w-48 shrink-0 hidden sm:block';
export const STORAGE_GROUP_ROW_USAGE_LABEL_CLASS =
  'text-xs font-medium text-muted hidden sm:inline';
export const STORAGE_GROUP_ROW_POOL_COUNT_CLASS =
  'flex flex-wrap gap-x-2 text-xs text-muted whitespace-nowrap';
export const STORAGE_GROUP_ROW_HEALTH_WRAP_CLASS = 'flex items-center gap-1.5 ml-auto';
export const STORAGE_GROUP_ROW_HEALTH_ITEM_CLASS = 'flex items-center gap-0.5';
export const STORAGE_GROUP_ROW_HEALTH_COUNT_CLASS = 'text-[10px]';
export const STORAGE_GROUP_ROW_HEALTH_DOT_CLASS = 'w-2 h-2 rounded-full';

const STORAGE_GROUP_HEALTH_ORDER: NormalizedHealth[] = [
  'healthy',
  'warning',
  'critical',
  'offline',
  'unknown',
];

export const getStorageGroupPoolCountLabel = (count: number): string =>
  `${count} ${count === 1 ? 'storage item' : 'storage items'}`;

export const getStorageGroupHealthCountPresentation = (
  byHealth: Record<NormalizedHealth, number>,
): StorageGroupHealthCountPresentation[] =>
  STORAGE_GROUP_HEALTH_ORDER.flatMap((health) => {
    const count = byHealth[health] || 0;
    if (count <= 0) return [];
    const presentation = getStorageHealthPresentation(health);
    return [
      {
        health,
        count,
        label: presentation.label,
        dotClass: presentation.dotClass,
        countClass: presentation.countClass,
      },
    ];
  });

export const buildStorageGroupRowPresentation = (
  group: StorageGroupedRecords,
): StorageGroupRowPresentation => {
  const staleCount = group.items.reduce((n, item) => n + Number(item.freshness === 'stale'), 0);
  let reading: StorageUsageReading = 'current';
  let staleSummary = '';
  if (staleCount && staleCount === group.items.length) {
    reading = 'last-known';
    const failed = group.items.every((item) => item.freshnessWarning === 'collection');
    staleSummary = `${failed ? 'Poll failed. ' : ''}Retained last-known storage values for every item in this group.`;
  } else if (staleCount) {
    reading = 'mixed';
    staleSummary = 'Some readings are stale. Check each storage item for its last update.';
  }
  return {
    label: group.key,
    showUsage: group.stats.totalBytes > 0,
    reading,
    staleCount,
    staleSummary,
    usagePercentLabel: formatFullPercent(group.stats.usagePercent),
    poolCountLabel: getStorageGroupPoolCountLabel(group.items.length),
    healthCounts: getStorageGroupHealthCountPresentation(group.stats.byHealth),
  };
};
