import { ThresholdsTableDisksSection } from './ThresholdsTableDisksSection';
import { ThresholdsTableProxmoxBackupsSection } from './ThresholdsTableProxmoxBackupsSection';
import { ThresholdsTableProxmoxGuestFilteringSection } from './ThresholdsTableProxmoxGuestFilteringSection';
import { ThresholdsTableProxmoxGuestsSection } from './ThresholdsTableProxmoxGuestsSection';
import { ThresholdsTableProxmoxNodesSection } from './ThresholdsTableProxmoxNodesSection';
import { ThresholdsTableProxmoxPBSSection } from './ThresholdsTableProxmoxPBSSection';
import { ThresholdsTableProxmoxPMGSection } from './ThresholdsTableProxmoxPMGSection';
import { ThresholdsTableProxmoxSnapshotsSection } from './ThresholdsTableProxmoxSnapshotsSection';
import { ThresholdsTableProxmoxStorageSection } from './ThresholdsTableProxmoxStorageSection';
import { ThresholdsTableProxmoxVMMemorySection } from './ThresholdsTableProxmoxVMMemorySection';
import type { ThresholdsTableSectionProps } from '@/features/alerts/thresholds/thresholdsTableSectionProps';

export function ThresholdsTableProxmoxTab(props: ThresholdsTableSectionProps) {
  return (
    <>
      <ThresholdsTableProxmoxNodesSection {...props} />
      <ThresholdsTableProxmoxVMMemorySection {...props} />
      <ThresholdsTableProxmoxGuestsSection {...props} />
      <ThresholdsTableDisksSection
        {...props}
        id="guestDisks"
        title={props.state.sectionTitles.guestDisks}
        resourceCount={() => props.state.guestDisksWithOverrides().length}
        groupedResources={props.state.guestDisksGroupedByGuest}
        globalDisableFlag={props.tableProps.disableAllGuests}
        diskDefault={() => props.tableProps.guestDefaults.disk}
        setDiskDefault={(disk) => props.tableProps.setGuestDefaults((prev) => ({ ...prev, disk }))}
        emptyMessage={props.state.GUEST_DISKS_EMPTY_STATE}
        filterEmptyMessage={props.state.GUEST_DISKS_FILTER_EMPTY_STATE}
      />
      <ThresholdsTableProxmoxGuestFilteringSection {...props} />
      <ThresholdsTableProxmoxBackupsSection {...props} />
      <ThresholdsTableProxmoxSnapshotsSection {...props} />
      <ThresholdsTableProxmoxStorageSection {...props} />
      <ThresholdsTableProxmoxPBSSection {...props} />
      <ThresholdsTableProxmoxPMGSection {...props} />
    </>
  );
}
