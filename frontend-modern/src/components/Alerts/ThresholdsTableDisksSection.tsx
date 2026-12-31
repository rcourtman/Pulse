import { Show } from 'solid-js';
import HardDrive from 'lucide-solid/icons/hard-drive';

import { ResourceTable } from './ResourceTable';
import { CollapsibleSection } from './Thresholds/sections/CollapsibleSection';
import { formatMetricValue } from '@/features/alerts/thresholds/helpers';
import type { GroupHeaderMeta, Resource } from '@/features/alerts/thresholds/tableTypes';
import type { ThresholdsTableSectionProps } from '@/features/alerts/thresholds/thresholdsTableSectionProps';
import { getAlertThresholdsDefaultsSummary } from '@/utils/alertThresholdsSectionPresentation';

const DISK_THRESHOLD_COLUMNS = ['Disk %'];

interface ThresholdsTableDisksSectionProps extends ThresholdsTableSectionProps {
  id: 'agentDisks' | 'guestDisks';
  title: string;
  resourceCount: () => number;
  groupedResources: () => Record<string, Resource[]>;
  groupHeaderMeta?: () => Record<string, GroupHeaderMeta>;
  globalDisableFlag: () => boolean;
  diskDefault: () => number | undefined;
  setDiskDefault: (disk: number | undefined) => void;
  emptyMessage: string;
  filterEmptyMessage: string;
}

export function ThresholdsTableDisksSection(props: ThresholdsTableDisksSectionProps) {
  const { state, tableProps } = props;

  return (
    <Show when={state.hasSection(props.id)}>
      <CollapsibleSection
        id={props.id}
        title={props.title}
        defaultsSummary={getAlertThresholdsDefaultsSummary(DISK_THRESHOLD_COLUMNS, {
          disk: props.diskDefault(),
        })}
        resourceCount={props.resourceCount()}
        collapsed={state.isCollapsed(props.id)}
        onToggle={() => state.toggleSection(props.id)}
        icon={<HardDrive class="w-5 h-5" />}
        isGloballyDisabled={props.globalDisableFlag()}
        emptyMessage={state.hasActiveFilters() ? props.filterEmptyMessage : props.emptyMessage}
        onClearFilters={state.hasActiveFilters() ? state.clearFilters : undefined}
      >
        <div ref={state.registerSection(props.id)} class="scroll-mt-24">
          <ResourceTable
            title=""
            readOnly={tableProps.canWritePolicy?.() === false}
            onConfigureResourceIntent={tableProps.onConfigureResourceIntent}
            groupedResources={props.groupedResources()}
            groupHeaderMeta={props.groupHeaderMeta?.()}
            columns={DISK_THRESHOLD_COLUMNS}
            activeAlerts={tableProps.activeAlerts}
            emptyMessage={props.filterEmptyMessage}
            onEdit={state.startEditing}
            onSaveEdit={state.saveEdit}
            onCancelEdit={state.cancelEdit}
            onRemoveOverride={state.removeOverride}
            onToggleDisabled={state.toggleDisabled}
            showOfflineAlertsColumn={false}
            globalDisableFlag={props.globalDisableFlag}
            editingId={state.editingId}
            editingThresholds={state.editingThresholds}
            setEditingThresholds={state.setEditingThresholds}
            editingNote={state.editingNote}
            setEditingNote={state.setEditingNote}
            onBulkEdit={(ids) => state.handleBulkEdit(ids, DISK_THRESHOLD_COLUMNS)}
            formatMetricValue={formatMetricValue}
            hasActiveAlert={state.hasActiveAlert}
            globalDefaults={{ disk: props.diskDefault() }}
            setGlobalDefaults={(value) => {
              const next =
                typeof value === 'function' ? value({ disk: props.diskDefault() }) : value;
              props.setDiskDefault(next.disk);
            }}
            setHasUnsavedChanges={tableProps.setHasUnsavedChanges}
          />
        </div>
      </CollapsibleSection>
    </Show>
  );
}
