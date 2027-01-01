import { Show } from 'solid-js';
import Gpu from 'lucide-solid/icons/gpu';

import { ResourceTable } from './ResourceTable';
import { CollapsibleSection } from './Thresholds/sections/CollapsibleSection';
import { formatMetricValue } from '@/features/alerts/thresholds/helpers';
import type { ThresholdsTableSectionProps } from '@/features/alerts/thresholds/thresholdsTableSectionProps';

const AGENT_GPU_THRESHOLD_COLUMNS = ['Temp °C', 'GPU %', 'Memory %'];
const AGENT_GPU_COLUMN_TOOLTIPS = {
  'Temp °C': 'GPU temperature that raises an alert. Off until you set a limit.',
  'GPU %': 'GPU utilization that raises an alert. Off until you set a limit.',
  'Memory %': 'GPU memory use that raises an alert. Off until you set a limit.',
};

// One row per GPU under its machine, shown once a machine reports one. Like a
// machine sensor, a GPU alerts only on its own limits, so there is no defaults
// row and no separate Alerts toggle.
export function ThresholdsTableAgentGPUsSection(props: ThresholdsTableSectionProps) {
  const { state, tableProps } = props;

  return (
    <Show when={state.hasSection('agentGPUs')}>
      <CollapsibleSection
        id="agentGPUs"
        title={state.sectionTitles.agentGPUs}
        defaultsSummary="Off until a GPU has its own limit"
        resourceCount={state.agentGPUsWithOverrides().length}
        collapsed={state.isCollapsed('agentGPUs')}
        onToggle={() => state.toggleSection('agentGPUs')}
        icon={<Gpu class="h-5 w-5" />}
        isGloballyDisabled={tableProps.disableAllAgents()}
        emptyMessage={state.AGENT_GPUS_FILTER_EMPTY_STATE}
        onClearFilters={state.hasActiveFilters() ? state.clearFilters : undefined}
      >
        <div ref={state.registerSection('agentGPUs')} class="scroll-mt-24">
          <ResourceTable
            title=""
            readOnly={tableProps.canWritePolicy?.() === false}
            onConfigureResourceIntent={tableProps.onConfigureResourceIntent}
            groupedResources={state.agentGPUsGroupedByAgent()}
            groupHeaderMeta={state.agentGroupHeaderMeta()}
            columns={AGENT_GPU_THRESHOLD_COLUMNS}
            columnTooltips={AGENT_GPU_COLUMN_TOOLTIPS}
            activeAlerts={tableProps.activeAlerts}
            emptyMessage={state.AGENT_GPUS_FILTER_EMPTY_STATE}
            onEdit={state.startEditing}
            onSaveEdit={state.saveEdit}
            onCancelEdit={state.cancelEdit}
            onRemoveOverride={state.removeOverride}
            showAlertsColumn={false}
            showOfflineAlertsColumn={false}
            globalDisableFlag={tableProps.disableAllAgents}
            editingId={state.editingId}
            editingThresholds={state.editingThresholds}
            setEditingThresholds={state.setEditingThresholds}
            editingNote={state.editingNote}
            setEditingNote={state.setEditingNote}
            onBulkEdit={(ids) => state.handleBulkEdit(ids, AGENT_GPU_THRESHOLD_COLUMNS)}
            formatMetricValue={formatMetricValue}
            hasActiveAlert={state.hasActiveAlert}
            setHasUnsavedChanges={tableProps.setHasUnsavedChanges}
          />
        </div>
      </CollapsibleSection>
    </Show>
  );
}
