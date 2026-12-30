import { Show, type JSX } from 'solid-js';

import { ResourceTable } from './ResourceTable';
import { CollapsibleSection } from './Thresholds/sections/CollapsibleSection';
import { formatMetricValue } from '@/features/alerts/thresholds/helpers';
import type { ThresholdsTableSectionProps } from '@/features/alerts/thresholds/thresholdsTableSectionProps';
import type { Resource } from '@/features/alerts/thresholds/tableTypes';
import type { AlertResourceGlobalDefaultFallback } from './alertResourceTableModel';
import { getAlertThresholdsDefaultsSummary } from '@/utils/alertThresholdsSectionPresentation';

type ThresholdsPlatformResourceTypeKey =
  | 'node'
  | 'pbs'
  | 'agent'
  | 'truenas-system'
  | 'truenas-pool'
  | 'truenas-dataset'
  | 'truenas-disk'
  | 'vmware-host'
  | 'vmware-vm'
  | 'vmware-datastore'
  | 'vmware-network'
  | 'k8s-cluster'
  | 'k8s-node'
  | 'k8s-namespace'
  | 'k8s-deployment'
  | 'pod';

interface ThresholdsTableResourceSectionProps extends ThresholdsTableSectionProps {
  id: string;
  title: string;
  resources: () => Resource[];
  columns: string[];
  icon: JSX.Element;
  typeKey: ThresholdsPlatformResourceTypeKey;
  emptyMessage: string;
  sectionEmptyMessage?: string;
  containerId?: string;
  globalDisableFlag: () => boolean;
  onToggleGlobalDisable: () => void;
  showOfflineAlertsColumn?: boolean;
  globalDisableOfflineFlag?: () => boolean;
  onToggleGlobalDisableOffline?: () => void;
  onToggleNodeConnectivity?: (id: string) => void;
  defaults?: Record<string, number | undefined>;
  factoryDefaults?: Record<string, number | undefined>;
  setGlobalDefaults?: (
    value:
      | Record<string, number | undefined>
      | ((prev: Record<string, number | undefined>) => Record<string, number | undefined>),
  ) => void;
  defaultsSummary?: string;
  globalDefaultFallbacks?: Record<string, AlertResourceGlobalDefaultFallback>;
  columnTooltips?: Record<string, string>;
  note?: string;
  beforeTable?: JSX.Element;
  afterTable?: JSX.Element;
}

export function ThresholdsTableResourceSection(props: ThresholdsTableResourceSectionProps) {
  const { state, tableProps } = props;

  return (
    <Show when={state.hasSection(props.id)}>
      <CollapsibleSection
        id={props.id}
        title={props.title}
        defaultsSummary={
          props.defaultsSummary ?? getAlertThresholdsDefaultsSummary(props.columns, props.defaults)
        }
        resourceCount={props.resources().length}
        collapsed={state.isCollapsed(props.id)}
        onToggle={() => state.toggleSection(props.id)}
        icon={props.icon}
        isGloballyDisabled={props.globalDisableFlag()}
        emptyMessage={props.sectionEmptyMessage ?? props.emptyMessage}
        onClearFilters={state.hasActiveFilters() ? state.clearFilters : undefined}
      >
        <div id={props.containerId} ref={state.registerSection(props.id)} class="scroll-mt-24">
          <Show when={props.note}>
            <p class="mb-3 text-xs text-muted">{props.note}</p>
          </Show>
          {props.beforeTable}
          <ResourceTable
            title=""
            readOnly={tableProps.canWritePolicy?.() === false}
            onConfigureResourceIntent={tableProps.onConfigureResourceIntent}
            resources={props.resources()}
            columns={props.columns}
            activeAlerts={tableProps.activeAlerts}
            emptyMessage={props.emptyMessage}
            onEdit={state.startEditing}
            onSaveEdit={state.saveEdit}
            onCancelEdit={state.cancelEdit}
            onRemoveOverride={state.removeOverride}
            onToggleDisabled={state.toggleDisabled}
            onToggleNodeConnectivity={props.onToggleNodeConnectivity}
            showOfflineAlertsColumn={props.showOfflineAlertsColumn ?? false}
            editingId={state.editingId}
            editingThresholds={state.editingThresholds}
            setEditingThresholds={state.setEditingThresholds}
            editingNote={state.editingNote}
            setEditingNote={state.setEditingNote}
            onBulkEdit={
              props.columns.length > 0
                ? (ids) => state.handleBulkEdit(ids, props.columns)
                : undefined
            }
            formatMetricValue={formatMetricValue}
            hasActiveAlert={state.hasActiveAlert}
            globalDefaults={props.defaults}
            globalDefaultFallbacks={props.globalDefaultFallbacks}
            columnTooltips={props.columnTooltips}
            setGlobalDefaults={props.setGlobalDefaults}
            setHasUnsavedChanges={tableProps.setHasUnsavedChanges}
            globalDisableFlag={props.globalDisableFlag}
            onToggleGlobalDisable={props.onToggleGlobalDisable}
            globalDisableOfflineFlag={props.globalDisableOfflineFlag}
            onToggleGlobalDisableOffline={props.onToggleGlobalDisableOffline}
            showDelayColumn={props.columns.length > 0}
            globalDelaySeconds={tableProps.timeThresholds()[props.typeKey]}
            metricDelaySeconds={tableProps.metricTimeThresholds()[props.typeKey] ?? {}}
            onMetricDelayChange={(metric, value) =>
              state.updateMetricDelay(props.typeKey, metric, value)
            }
            factoryDefaults={props.factoryDefaults}
          />
          {props.afterTable}
        </div>
      </CollapsibleSection>
    </Show>
  );
}
