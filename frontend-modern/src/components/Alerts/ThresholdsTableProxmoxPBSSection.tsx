import Database from 'lucide-solid/icons/database';

import { ThresholdsTableResourceSection } from './ThresholdsTableResourceSection';
import type { ThresholdsTableSectionProps } from '@/features/alerts/thresholds/thresholdsTableSectionProps';

const PBS_THRESHOLD_COLUMNS = ['CPU %', 'Memory %'];

export function ThresholdsTableProxmoxPBSSection(props: ThresholdsTableSectionProps) {
  const { state, tableProps } = props;

  return (
    <ThresholdsTableResourceSection
      {...props}
      id="pbs"
      containerId="threshold-section-pbs"
      title={state.sectionTitles.pbs}
      resources={state.pbsServersWithOverrides}
      columns={PBS_THRESHOLD_COLUMNS}
      icon={<Database class="w-5 h-5" />}
      typeKey="pbs"
      emptyMessage={state.PBS_THRESHOLDS_FILTER_EMPTY_STATE}
      sectionEmptyMessage={
        state.hasActiveFilters()
          ? state.PBS_THRESHOLDS_FILTER_EMPTY_STATE
          : state.PBS_THRESHOLDS_EMPTY_STATE
      }
      globalDisableFlag={tableProps.disableAllPBS}
      onToggleGlobalDisable={() => tableProps.setDisableAllPBS(!tableProps.disableAllPBS())}
      showOfflineAlertsColumn={true}
      globalDisableOfflineFlag={tableProps.disableAllPBSOffline}
      onToggleGlobalDisableOffline={() =>
        tableProps.setDisableAllPBSOffline(!tableProps.disableAllPBSOffline())
      }
      onToggleNodeConnectivity={state.toggleNodeConnectivity}
      defaults={tableProps.pbsDefaults ?? { cpu: 80, memory: 85 }}
      factoryDefaults={tableProps.factoryPBSDefaults}
      setGlobalDefaults={tableProps.setPBSDefaults}
    />
  );
}
