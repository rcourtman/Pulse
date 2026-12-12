import type { StorageRecord } from './models';
import type { StorageCapacityDeltaPresentation } from './storageCapacityDeltaPresentation';
import {
  getStorageRecordHostLabel,
  getStorageRecordTopologyLabel,
  getStorageRecordZfsPool,
} from './recordPresentation';
import {
  getCompactStoragePoolProtectionLabel,
  getCompactStoragePoolProtectionTitle,
  getStoragePoolDisplayStateLabel,
  getStoragePoolInlineStaleLabel,
  getStoragePoolStaleAge,
  getStoragePoolStaleDetail,
  getStoragePoolStateLabel,
  getStoragePoolStateTextClass,
  getStoragePoolStateTitle,
} from './rowPresentation';

export interface StoragePoolRowModel {
  zfsPool: ReturnType<typeof getStorageRecordZfsPool>;
  totalBytes: number;
  usedBytes: number;
  freeBytes: number;
  hostLabel: string;
  topologyLabel: string;
  compactProtection: string;
  compactProtectionTitle: string;
  showAgeInState: boolean;
  staleAge: string | null;
  staleDetail: string;
  staleCueLabel: string;
  stateLabel: string;
  stateTitle: string;
  stateToneClass: string;
  capacityDeltaLabel: string;
  capacityDeltaTitle: string;
  capacityDeltaToneClass: string;
}

export const STORAGE_POOL_ROW_CLASS = 'group cursor-pointer';
export const STORAGE_POOL_ROW_HEIGHT_CLASS = 'h-[32px]';
export const STORAGE_POOL_ROW_EXPANDED_CLASS = 'bg-surface-alt';
export const STORAGE_POOL_ROW_NAME_CELL_CLASS =
  'overflow-hidden px-1.5 sm:px-2 py-1 align-middle text-base-content';
export const STORAGE_POOL_ROW_NAME_TEXT_CLASS = 'block truncate text-[12px] font-semibold';
export const STORAGE_POOL_ROW_TYPE_CELL_CLASS =
  'overflow-hidden px-2 py-1 align-middle text-[11px] text-base-content';
export const STORAGE_POOL_ROW_HOST_CELL_CLASS =
  'overflow-hidden px-1.5 sm:px-2 py-1 align-middle text-[11px] text-base-content';
export const STORAGE_POOL_ROW_TEXT_TRUNCATE_CLASS = 'block truncate';
export const STORAGE_POOL_ROW_PROTECTION_CELL_CLASS =
  'overflow-hidden px-1.5 sm:px-2 py-1 align-middle text-[11px]';
export const STORAGE_POOL_ROW_PROTECTION_TEXT_CLASS = 'block truncate font-semibold';
export const STORAGE_POOL_ROW_USAGE_CELL_CLASS = 'overflow-hidden px-1.5 sm:px-2 py-1 align-middle';
export const STORAGE_POOL_ROW_USAGE_WRAP_CLASS = 'flex items-center whitespace-nowrap text-[11px]';
export const STORAGE_POOL_ROW_USAGE_BAR_WRAP_CLASS = 'min-w-0 flex-1';
export const STORAGE_POOL_ROW_GROWTH_CELL_CLASS =
  'overflow-hidden px-2 py-1 align-middle text-[11px]';
export const STORAGE_POOL_ROW_GROWTH_TEXT_CLASS = 'block truncate font-mono font-semibold';
export const STORAGE_POOL_ROW_ISSUE_CELL_CLASS =
  'overflow-hidden px-1.5 sm:px-2 py-1 align-middle text-[11px]';
export const STORAGE_POOL_ROW_ISSUE_TEXT_CLASS = 'block truncate text-[11px] font-semibold';
export const STORAGE_POOL_ROW_STALE_CUE_CLASS =
  'block truncate text-[10px] font-medium leading-tight text-amber-800 dark:text-amber-300';
export const STORAGE_POOL_ROW_PLACEHOLDER_CLASS = 'text-muted';
export const STORAGE_POOL_ROW_USAGE_FALLBACK_CLASS = 'text-[11px] text-muted';

export const buildStoragePoolRowModel = (
  record: StorageRecord,
  capacityDelta: StorageCapacityDeltaPresentation | null = null,
  nowMs?: number,
): StoragePoolRowModel => {
  const totalBytes = record.capacity.totalBytes || 0;
  const usedBytes = record.capacity.usedBytes || 0;
  const freeBytes =
    record.capacity.freeBytes ?? (totalBytes > 0 ? Math.max(totalBytes - usedBytes, 0) : 0);

  return {
    zfsPool: getStorageRecordZfsPool(record),
    totalBytes,
    usedBytes,
    freeBytes,
    hostLabel: getStorageRecordHostLabel(record),
    topologyLabel: getStorageRecordTopologyLabel(record),
    compactProtection: getCompactStoragePoolProtectionLabel(record),
    compactProtectionTitle: getCompactStoragePoolProtectionTitle(record),
    showAgeInState: record.freshness === 'stale' && getStoragePoolStateLabel(record) === 'Stale',
    staleAge: getStoragePoolStaleAge(record, nowMs),
    staleDetail: getStoragePoolStaleDetail(record, nowMs),
    staleCueLabel: getStoragePoolInlineStaleLabel(record),
    stateLabel: getStoragePoolDisplayStateLabel(record),
    stateTitle: getStoragePoolStateTitle(record, nowMs),
    stateToneClass: getStoragePoolStateTextClass(record),
    capacityDeltaLabel: capacityDelta?.label ?? '—',
    capacityDeltaTitle: capacityDelta?.title ?? 'No used-capacity change history available.',
    capacityDeltaToneClass: capacityDelta?.toneClass ?? STORAGE_POOL_ROW_PLACEHOLDER_CLASS,
  };
};
