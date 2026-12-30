import { Show } from 'solid-js';
import Server from 'lucide-solid/icons/server';

import { ThresholdsTableResourceSection } from './ThresholdsTableResourceSection';
import type { ThresholdsTableSectionProps } from '@/features/alerts/thresholds/thresholdsTableSectionProps';

const NODE_THRESHOLD_COLUMNS = ['CPU %', 'Memory %', 'Disk %', 'Temp °C'];

export function ThresholdsTableProxmoxNodesSection(props: ThresholdsTableSectionProps) {
  const { state, tableProps } = props;

  return (
    <ThresholdsTableResourceSection
      {...props}
      id="nodes"
      title={state.sectionTitles.nodes}
      resources={state.nodesWithOverrides}
      columns={NODE_THRESHOLD_COLUMNS}
      icon={<Server class="w-5 h-5" />}
      typeKey="node"
      emptyMessage={state.NODE_THRESHOLDS_FILTER_EMPTY_STATE}
      globalDisableFlag={tableProps.disableAllNodes}
      onToggleGlobalDisable={() => tableProps.setDisableAllNodes(!tableProps.disableAllNodes())}
      showOfflineAlertsColumn={true}
      globalDisableOfflineFlag={tableProps.disableAllNodesOffline}
      onToggleGlobalDisableOffline={() =>
        tableProps.setDisableAllNodesOffline(!tableProps.disableAllNodesOffline())
      }
      onToggleNodeConnectivity={state.toggleNodeConnectivity}
      defaults={tableProps.nodeDefaults}
      factoryDefaults={tableProps.factoryNodeDefaults}
      setGlobalDefaults={tableProps.setNodeDefaults}
      beforeTable={
        <Show when={state.nodesWithOverrides().some((node) => node.subtitle)}>
          <p class="mb-2 text-sm text-muted">
            For linked agents, each CPU or memory limit in Machines takes priority over that limit
            here. The agent uses this host’s custom disk limit only if it has no Machine override.
          </p>
        </Show>
      }
    />
  );
}
