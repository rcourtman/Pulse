import { Accessor, createMemo } from 'solid-js';
import type { ZFSPool } from '@/types/api';
import { getMetricColorClass } from '@/utils/metricThresholds';
import type { MetricDisplayThresholds } from '@/utils/metricThresholds';
import {
  getStorageBarCompactLabel,
  getStorageBarLabel,
  getStorageBarTooltipRows,
  getStorageBarUsagePercent,
  getStorageBarZfsSummary,
} from '@/features/storageBackups/storageBarPresentation';

type UseEnhancedStorageBarModelOptions = {
  used: Accessor<number>;
  total: Accessor<number>;
  free: Accessor<number>;
  reportedPercent?: Accessor<number | null | undefined>;
  localCache?: Accessor<boolean | undefined>;
  zfsPool: Accessor<ZFSPool | undefined>;
  thresholds?: Accessor<MetricDisplayThresholds | null | undefined>;
};

export const useEnhancedStorageBarModel = (options: UseEnhancedStorageBarModelOptions) => {
  const usagePercent = createMemo(() =>
    getStorageBarUsagePercent(options.used(), options.total(), options.reportedPercent?.()),
  );
  const barColor = createMemo(() =>
    getMetricColorClass(usagePercent(), 'disk', options.thresholds?.()),
  );
  const label = createMemo(() =>
    getStorageBarLabel(
      options.used(),
      options.total(),
      options.reportedPercent?.(),
      options.localCache?.(),
    ),
  );
  const compactLabel = createMemo(() =>
    getStorageBarCompactLabel(options.used(), options.total(), options.reportedPercent?.()),
  );
  const tooltipRows = createMemo(() =>
    getStorageBarTooltipRows(options.used(), options.free(), options.total()),
  );
  const zfsSummary = createMemo(() => getStorageBarZfsSummary(options.zfsPool()));

  return {
    usagePercent,
    barColor,
    label,
    compactLabel,
    tooltipRows,
    zfsSummary,
  };
};
