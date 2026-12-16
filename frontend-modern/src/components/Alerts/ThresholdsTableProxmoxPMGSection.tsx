import { Show, createMemo } from 'solid-js';
import Mail from 'lucide-solid/icons/mail';

import { ResourceTable } from './ResourceTable';
import { CollapsibleSection } from './Thresholds/sections/CollapsibleSection';
import { ThresholdPairValidationBanner } from './Thresholds/ThresholdPairValidationBanner';
import {
  formatMetricValue,
  getPMGThresholdValidationIssues,
  type ThresholdPairIssue,
} from '@/features/alerts/thresholds/helpers';
import type { ThresholdsTableSectionProps } from '@/features/alerts/thresholds/thresholdsTableSectionProps';
import { getAlertThresholdsDefaultsSummary } from '@/utils/alertThresholdsSectionPresentation';

const PMG_THRESHOLD_TABLE_COLUMNS = [
  'Queue Warn',
  'Queue Crit',
  'Deferred Warn',
  'Deferred Crit',
  'Hold Warn',
  'Hold Crit',
  'Oldest Warn (min)',
  'Oldest Crit (min)',
  'Spam Warn',
  'Spam Crit',
  'Virus Warn',
  'Virus Crit',
  'Growth Warn %',
  'Growth Warn Min',
  'Growth Crit %',
  'Growth Crit Min',
];

export function ThresholdsTableProxmoxPMGSection(props: ThresholdsTableSectionProps) {
  const { state, tableProps } = props;

  const pmgPairIssues = createMemo<ThresholdPairIssue[]>(() =>
    getPMGThresholdValidationIssues(tableProps.pmgThresholds()).map(
      ({ pair, warning, critical, message }) => ({
        id: pair.id,
        message,
        quickFixes: [
          {
            label: `Set ${pair.criticalLabel} to ${warning}`,
            apply: () => {
              tableProps.setPMGThresholds((prev) => ({
                ...prev,
                [pair.criticalKey]: warning,
              }));
              tableProps.setHasUnsavedChanges(true);
            },
          },
          {
            label: `Set ${pair.warningLabel} to ${critical}`,
            apply: () => {
              tableProps.setPMGThresholds((prev) => ({
                ...prev,
                [pair.warningKey]: critical,
              }));
              tableProps.setHasUnsavedChanges(true);
            },
          },
        ],
      }),
    ),
  );

  return (
    <Show when={state.hasSection('pmg')}>
      <CollapsibleSection
        id="pmg"
        title={state.sectionTitles.pmg}
        defaultsSummary={getAlertThresholdsDefaultsSummary(
          PMG_THRESHOLD_TABLE_COLUMNS,
          state.pmgGlobalDefaults(),
        )}
        resourceCount={state.pmgServersWithOverrides().length}
        collapsed={state.isCollapsed('pmg')}
        onToggle={() => state.toggleSection('pmg')}
        icon={<Mail class="w-5 h-5" />}
        isGloballyDisabled={tableProps.disableAllPMG()}
        emptyMessage={
          pmgPairIssues().length > 0
            ? undefined
            : state.hasActiveFilters()
              ? state.PMG_THRESHOLDS_FILTER_EMPTY_STATE
              : state.PMG_THRESHOLDS_EMPTY_STATE
        }
        onClearFilters={state.hasActiveFilters() ? state.clearFilters : undefined}
      >
        <div id="threshold-section-pmg" ref={state.registerSection('pmg')} class="scroll-mt-24">
          <ThresholdPairValidationBanner
            issues={pmgPairIssues()}
            class="mb-3"
            hideQuickFixes={tableProps.canWritePolicy?.() === false}
          />
          <ResourceTable
            title=""
            readOnly={tableProps.canWritePolicy?.() === false}
            onConfigureResourceIntent={tableProps.onConfigureResourceIntent}
            resources={state.pmgServersWithOverrides()}
            columns={PMG_THRESHOLD_TABLE_COLUMNS}
            activeAlerts={tableProps.activeAlerts}
            emptyMessage={state.PMG_THRESHOLDS_FILTER_EMPTY_STATE}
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
            formatMetricValue={formatMetricValue}
            hasActiveAlert={state.hasActiveAlert}
            globalDefaults={state.pmgGlobalDefaults()}
            setGlobalDefaults={state.setPMGGlobalDefaults}
            setHasUnsavedChanges={tableProps.setHasUnsavedChanges}
            globalDisableFlag={tableProps.disableAllPMG}
            onToggleGlobalDisable={() => tableProps.setDisableAllPMG(!tableProps.disableAllPMG())}
            globalDisableOfflineFlag={tableProps.disableAllPMGOffline}
            onToggleGlobalDisableOffline={() =>
              tableProps.setDisableAllPMGOffline(!tableProps.disableAllPMGOffline())
            }
          />
        </div>
      </CollapsibleSection>
    </Show>
  );
}
