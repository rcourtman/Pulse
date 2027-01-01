import Monitor from 'lucide-solid/icons/monitor';

import { ThresholdsTableResourceSection } from './ThresholdsTableResourceSection';
import type { ThresholdsTableSectionProps } from '@/features/alerts/thresholds/thresholdsTableSectionProps';

const GUEST_THRESHOLD_COLUMNS = [
  'CPU %',
  'Memory %',
  'Disk %',
  'Backup',
  'Snapshot',
  'Disk R MB/s',
  'Disk W MB/s',
  'Net In MB/s',
  'Net Out MB/s',
];

const GUEST_BULK_EDIT_COLUMNS = [
  'CPU %',
  'Memory %',
  'Disk %',
  'Disk R MB/s',
  'Disk W MB/s',
  'Net In MB/s',
  'Net Out MB/s',
];

export function ThresholdsTableProxmoxGuestsSection(props: ThresholdsTableSectionProps) {
  const { state, tableProps } = props;

  return (
    <ThresholdsTableResourceSection
      {...props}
      id="guests"
      title={state.sectionTitles.guests}
      groupedResources={state.guestsGroupedByNode}
      groupHeaderMeta={state.guestGroupHeaderMeta}
      resourceCount={() => state.guestsFlat().length}
      columns={GUEST_THRESHOLD_COLUMNS}
      bulkEditColumns={GUEST_BULK_EDIT_COLUMNS}
      icon={<Monitor class="w-5 h-5" />}
      typeKey="guest"
      emptyMessage={state.GUEST_THRESHOLDS_FILTER_EMPTY_STATE}
      sectionEmptyMessage={
        state.hasActiveFilters()
          ? state.GUEST_THRESHOLDS_FILTER_EMPTY_STATE
          : state.GUEST_THRESHOLDS_EMPTY_STATE
      }
      globalDisableFlag={tableProps.disableAllGuests}
      onToggleGlobalDisable={() => tableProps.setDisableAllGuests(!tableProps.disableAllGuests())}
      showOfflineAlertsColumn={true}
      globalDisableOfflineFlag={() =>
        tableProps.disableAllGuestsOffline() || tableProps.guestDisableConnectivity()
      }
      hardGlobalDisableOfflineFlag={tableProps.disableAllGuestsOffline}
      onToggleGlobalDisableOffline={() => {
        if (tableProps.disableAllGuestsOffline() || tableProps.guestDisableConnectivity()) {
          tableProps.setDisableAllGuestsOffline(false);
          tableProps.setGuestDisableConnectivity(false);
        } else {
          tableProps.setGuestDisableConnectivity(true);
        }
      }}
      globalOfflineSeverity={tableProps.guestPoweredOffSeverity()}
      onSetGlobalOfflineState={(nextState) => {
        if (nextState === 'off') {
          tableProps.setGuestDisableConnectivity(true);
        } else {
          tableProps.setDisableAllGuestsOffline(false);
          tableProps.setGuestDisableConnectivity(false);
          tableProps.setGuestPoweredOffSeverity(nextState === 'critical' ? 'critical' : 'warning');
        }
        tableProps.setHasUnsavedChanges(true);
      }}
      onSetOfflineState={state.setOfflineState}
      onToggleNodeConnectivity={state.toggleNodeConnectivity}
      onToggleBackup={state.toggleBackup}
      onToggleSnapshot={state.toggleSnapshot}
      defaults={tableProps.guestDefaults}
      factoryDefaults={tableProps.factoryGuestDefaults}
      setGlobalDefaults={tableProps.setGuestDefaults}
    />
  );
}
