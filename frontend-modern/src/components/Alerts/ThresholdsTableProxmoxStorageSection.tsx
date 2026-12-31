import HardDrive from 'lucide-solid/icons/hard-drive';

import { ThresholdsTableResourceSection } from './ThresholdsTableResourceSection';
import type { ThresholdsTableSectionProps } from '@/features/alerts/thresholds/thresholdsTableSectionProps';

const STORAGE_THRESHOLD_COLUMNS = ['Usage %'];

export function ThresholdsTableProxmoxStorageSection(props: ThresholdsTableSectionProps) {
  const { state, tableProps } = props;

  return (
    <ThresholdsTableResourceSection
      {...props}
      id="storage"
      title={state.sectionTitles.storage}
      groupedResources={state.storageGroupedByNode}
      groupHeaderMeta={state.guestGroupHeaderMeta}
      resourceCount={() => state.storageWithOverrides().length}
      columns={STORAGE_THRESHOLD_COLUMNS}
      icon={<HardDrive class="w-5 h-5" />}
      typeKey="storage"
      emptyMessage={state.STORAGE_THRESHOLDS_FILTER_EMPTY_STATE}
      sectionEmptyMessage={
        state.hasActiveFilters()
          ? state.STORAGE_THRESHOLDS_FILTER_EMPTY_STATE
          : state.STORAGE_THRESHOLDS_EMPTY_STATE
      }
      globalDisableFlag={tableProps.disableAllStorage}
      onToggleGlobalDisable={() => tableProps.setDisableAllStorage(!tableProps.disableAllStorage())}
      defaults={{ usage: tableProps.storageDefault() }}
      factoryDefaults={
        tableProps.factoryStorageDefault !== undefined
          ? { usage: tableProps.factoryStorageDefault }
          : undefined
      }
      setGlobalDefaults={(value) => {
        const next =
          typeof value === 'function' ? value({ usage: tableProps.storageDefault() }) : value;
        tableProps.setStorageDefault(next.usage ?? 85);
      }}
    />
  );
}
