import { ThresholdsTableProxmoxBackupsSection } from './ThresholdsTableProxmoxBackupsSection';
import { ThresholdsTableProxmoxGuestFilteringSection } from './ThresholdsTableProxmoxGuestFilteringSection';
import { ThresholdsTableProxmoxGuestDisksSection } from './ThresholdsTableProxmoxGuestDisksSection';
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
      <ThresholdsTableProxmoxGuestDisksSection {...props} />
      <ThresholdsTableProxmoxGuestFilteringSection {...props} />
      <ThresholdsTableProxmoxBackupsSection {...props} />
      <ThresholdsTableProxmoxSnapshotsSection {...props} />
      <ThresholdsTableProxmoxStorageSection {...props} />
      <ThresholdsTableProxmoxPBSSection {...props} />
      <ThresholdsTableProxmoxPMGSection {...props} />
    </>
  );
}
