import { Show } from 'solid-js';
import Server from 'lucide-solid/icons/server';

import { ResourceTable } from './ResourceTable';
import { CollapsibleSection } from './Thresholds/sections/CollapsibleSection';
import { formatMetricValue } from '@/features/alerts/thresholds/helpers';
import type { ThresholdsTableSectionProps } from '@/features/alerts/thresholds/thresholdsTableSectionProps';
import { getAlertThresholdsDefaultsSummary } from '@/utils/alertThresholdsSectionPresentation';

const NODE_THRESHOLD_COLUMNS = ['CPU %', 'Memory %', 'Disk %', 'Temp °C'];

export function ThresholdsTableProxmoxNodesSection(props: ThresholdsTableSectionProps) {
  const { state, tableProps } = props;

  return (
    <Show when={state.hasSection('nodes')}>
      <CollapsibleSection
        id="nodes"
        title={state.sectionTitles.nodes}
        defaultsSummary={getAlertThresholdsDefaultsSummary(
          NODE_THRESHOLD_COLUMNS,
          tableProps.nodeDefaults,
        )}
        resourceCount={state.nodesWithOverrides().length}
        collapsed={state.isCollapsed('nodes')}
        onToggle={() => state.toggleSection('nodes')}
        icon={<Server class="w-5 h-5" />}
        isGloballyDisabled={tableProps.disableAllNodes()}
        emptyMessage={state.NODE_THRESHOLDS_FILTER_EMPTY_STATE}
        onClearFilters={state.hasActiveFilters() ? state.clearFilters : undefined}
      >
        <div ref={state.registerSection('nodes')} class="scroll-mt-24">
          <Show when={state.nodesWithOverrides().some((node) => node.subtitle)}>
            <p class="mb-2 text-sm text-muted">
              For linked agents, each CPU or memory limit in Machines takes priority over that limit
              here. The agent uses this host’s custom disk limit only if it has no Machine override.
            </p>
          </Show>
          <ResourceTable
            title=""
            readOnly={tableProps.canWritePolicy?.() === false}
            onConfigureResourceIntent={tableProps.onConfigureResourceIntent}
            resources={state.nodesWithOverrides()}
            columns={NODE_THRESHOLD_COLUMNS}
            activeAlerts={tableProps.activeAlerts}
            emptyMessage={state.NODE_THRESHOLDS_FILTER_EMPTY_STATE}
            onEdit={state.startEditing}
            onSaveEdit={state.saveEdit}
            onCancelEdit={state.cancelEdit}
            onRemoveOverride={state.removeOverride}
            onToggleDisabled={state.toggleDisabled}
            onToggleNodeConnectivity={state.toggleNodeConnectivity}
            showOfflineAlertsColumn={true}
            editingId={state.editingId}
            editingThresholds={state.editingThresholds}
            setEditingThresholds={state.setEditingThresholds}
            editingNote={state.editingNote}
            setEditingNote={state.setEditingNote}
            onBulkEdit={(ids) =>
              state.handleBulkEdit(ids, ['CPU %', 'Memory %', 'Disk %', 'Temp °C'])
            }
            formatMetricValue={formatMetricValue}
            hasActiveAlert={state.hasActiveAlert}
            globalDefaults={tableProps.nodeDefaults}
            setGlobalDefaults={tableProps.setNodeDefaults}
            setHasUnsavedChanges={tableProps.setHasUnsavedChanges}
            globalDisableFlag={tableProps.disableAllNodes}
            onToggleGlobalDisable={() =>
              tableProps.setDisableAllNodes(!tableProps.disableAllNodes())
            }
            globalDisableOfflineFlag={tableProps.disableAllNodesOffline}
            onToggleGlobalDisableOffline={() =>
              tableProps.setDisableAllNodesOffline(!tableProps.disableAllNodesOffline())
            }
            showDelayColumn={true}
            globalDelaySeconds={tableProps.timeThresholds().node}
            metricDelaySeconds={tableProps.metricTimeThresholds().node ?? {}}
            onMetricDelayChange={(metric, value) => state.updateMetricDelay('node', metric, value)}
            factoryDefaults={tableProps.factoryNodeDefaults}
          />
        </div>
      </CollapsibleSection>
    </Show>
  );
}
