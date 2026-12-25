import { usePersistentSignal } from '@/hooks/usePersistentSignal';
import { STORAGE_KEYS } from '@/utils/localStorage';

import {
  WORKLOAD_TABLE_HISTORY_DEFAULT_RANGE,
  isWorkloadTableMetricHistoryRange,
  type WorkloadTableMetricHistoryRange,
} from './workloadMetricHistoryModel';
import {
  DEFAULT_WORKLOADS_METRIC_HOVER_MODE,
  type WorkloadsMetricHoverMode,
} from './workloadsFilterModel';

/** The saved Row hover choice, shared by every table that previews history. */
export const useMetricHoverModePreference = () =>
  usePersistentSignal<WorkloadsMetricHoverMode>(
    STORAGE_KEYS.WORKLOADS_METRIC_HOVER_MODE,
    DEFAULT_WORKLOADS_METRIC_HOVER_MODE,
    {
      deserialize: (raw) =>
        raw === 'details' || raw === 'history' ? raw : DEFAULT_WORKLOADS_METRIC_HOVER_MODE,
    },
  );

/** The saved history range, shared by those tables. */
export const useMetricHistoryRangePreference = () =>
  usePersistentSignal<WorkloadTableMetricHistoryRange>(
    STORAGE_KEYS.WORKLOADS_METRIC_HISTORY_RANGE,
    WORKLOAD_TABLE_HISTORY_DEFAULT_RANGE,
    {
      deserialize: (raw) =>
        isWorkloadTableMetricHistoryRange(raw) ? raw : WORKLOAD_TABLE_HISTORY_DEFAULT_RANGE,
    },
  );
