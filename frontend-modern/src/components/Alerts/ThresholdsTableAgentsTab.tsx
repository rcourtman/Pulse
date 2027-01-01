import { ThresholdsTableAgentGPUsSection } from './ThresholdsTableAgentGPUsSection';
import { ThresholdsTableAgentSensorsSection } from './ThresholdsTableAgentSensorsSection';
import { ThresholdsTableAgentsResourcesSection } from './ThresholdsTableAgentsResourcesSection';
import { ThresholdsTableDisksSection } from './ThresholdsTableDisksSection';
import { ThresholdsTableSMARTDefaultsCard } from './ThresholdsTableSMARTDefaultsCard';
import type { ThresholdsTableSectionProps } from '@/features/alerts/thresholds/thresholdsTableSectionProps';

export function ThresholdsTableAgentsTab(props: ThresholdsTableSectionProps) {
  return (
    <>
      {/* The groups and their default limits lead; disk health rules follow. */}
      <ThresholdsTableAgentsResourcesSection {...props} />
      <ThresholdsTableDisksSection
        {...props}
        id="agentDisks"
        title={props.state.sectionTitles.agentDisks}
        resourceCount={() => props.state.agentDisksWithOverrides().length}
        groupedResources={props.state.agentDisksGroupedByAgent}
        groupHeaderMeta={props.state.agentGroupHeaderMeta}
        globalDisableFlag={props.tableProps.disableAllAgents}
        diskDefault={() => props.tableProps.agentDefaults.disk}
        setDiskDefault={(disk) => props.tableProps.setAgentDefaults((prev) => ({ ...prev, disk }))}
        emptyMessage={props.state.AGENT_DISKS_EMPTY_STATE}
        filterEmptyMessage={props.state.AGENT_DISKS_FILTER_EMPTY_STATE}
      />
      <ThresholdsTableAgentSensorsSection {...props} />
      <ThresholdsTableAgentGPUsSection {...props} />
      <ThresholdsTableSMARTDefaultsCard {...props} />
    </>
  );
}
