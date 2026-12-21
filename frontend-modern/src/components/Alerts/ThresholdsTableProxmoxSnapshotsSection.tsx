import { Show, createMemo } from 'solid-js';
import Camera from 'lucide-solid/icons/camera';

import { ResourceTable } from './ResourceTable';
import { CollapsibleSection } from './Thresholds/sections/CollapsibleSection';
import { ThresholdPairValidationBanner } from './Thresholds/ThresholdPairValidationBanner';
import {
  formatMetricValue,
  getWarningCriticalPairValidationError,
  type ThresholdPairIssue,
} from '@/features/alerts/thresholds/helpers';
import type { ThresholdsTableSectionProps } from '@/features/alerts/thresholds/thresholdsTableSectionProps';
import { getAlertThresholdsDefaultsSummary } from '@/utils/alertThresholdsSectionPresentation';

const SNAPSHOT_THRESHOLD_COLUMNS = [
  'Warning Days',
  'Critical Days',
  'Warning Size (GiB)',
  'Critical Size (GiB)',
];

export function ThresholdsTableProxmoxSnapshotsSection(props: ThresholdsTableSectionProps) {
  const { state, tableProps } = props;

  const snapshotPairIssues = createMemo<ThresholdPairIssue[]>(() => {
    const current = tableProps.snapshotDefaults();
    const issues: ThresholdPairIssue[] = [];
    const warnDays = current.warningDays ?? 0;
    const critDays = current.criticalDays ?? 0;
    const daysError = getWarningCriticalPairValidationError(
      'Snapshot age',
      'Warning Days',
      'Critical Days',
      warnDays,
      critDays,
      'd',
    );
    if (daysError) {
      issues.push({
        id: 'snapshot-days',
        message: daysError,
        quickFixes: [
          {
            label: `Set Critical Days to ${warnDays}`,
            apply: () =>
              state.updateSnapshotDefaults((prev) => ({ ...prev, criticalDays: warnDays })),
          },
          {
            label: `Set Warning Days to ${critDays}`,
            apply: () =>
              state.updateSnapshotDefaults((prev) => ({ ...prev, warningDays: critDays })),
          },
        ],
      });
    }
    const warnSize = current.warningSizeGiB ?? 0;
    const critSize = current.criticalSizeGiB ?? 0;
    const sizeError = getWarningCriticalPairValidationError(
      'Snapshot size',
      'Warning Size (GiB)',
      'Critical Size (GiB)',
      warnSize,
      critSize,
      ' GiB',
    );
    if (sizeError) {
      issues.push({
        id: 'snapshot-size',
        message: sizeError,
        quickFixes: [
          {
            label: `Set Critical Size to ${warnSize} GiB`,
            apply: () =>
              state.updateSnapshotDefaults((prev) => ({ ...prev, criticalSizeGiB: warnSize })),
          },
          {
            label: `Set Warning Size to ${critSize} GiB`,
            apply: () =>
              state.updateSnapshotDefaults((prev) => ({ ...prev, warningSizeGiB: critSize })),
          },
        ],
      });
    }
    return issues;
  });

  return (
    <Show when={state.hasSection('snapshots')}>
      <CollapsibleSection
        id="snapshots"
        title={state.sectionTitles.snapshots}
        defaultsSummary={getAlertThresholdsDefaultsSummary(
          SNAPSHOT_THRESHOLD_COLUMNS,
          state.snapshotDefaultsRecord(),
        )}
        collapsed={state.isCollapsed('snapshots')}
        onToggle={() => state.toggleSection('snapshots')}
        icon={<Camera class="w-5 h-5" />}
        isGloballyDisabled={!tableProps.snapshotDefaults().enabled}
        emptyMessage={state.SNAPSHOT_THRESHOLDS_EMPTY_STATE}
      >
        <div ref={state.registerSection('snapshots')} class="scroll-mt-24">
          <ResourceTable
            title=""
            readOnly={tableProps.canWritePolicy?.() === false}
            columns={SNAPSHOT_THRESHOLD_COLUMNS}
            activeAlerts={tableProps.activeAlerts}
            onEdit={state.startEditing}
            onSaveEdit={state.saveEdit}
            onCancelEdit={state.cancelEdit}
            onRemoveOverride={state.removeOverride}
            editingId={state.editingId}
            editingThresholds={state.editingThresholds}
            setEditingThresholds={state.setEditingThresholds}
            editingNote={state.editingNote}
            setEditingNote={state.setEditingNote}
            formatMetricValue={formatMetricValue}
            hasActiveAlert={state.hasActiveAlert}
            globalDefaults={state.snapshotDefaultsRecord()}
            setGlobalDefaults={(value) => {
              state.updateSnapshotDefaults((prev) => {
                const currentRecord = {
                  'warning days': prev.warningDays ?? 0,
                  'critical days': prev.criticalDays ?? 0,
                  warningSizeGiB: prev.warningSizeGiB ?? 0,
                  criticalSizeGiB: prev.criticalSizeGiB ?? 0,
                };
                const nextRecord =
                  typeof value === 'function'
                    ? value(currentRecord)
                    : { ...currentRecord, ...value };
                return {
                  ...prev,
                  warningDays:
                    typeof nextRecord['warning days'] === 'number'
                      ? nextRecord['warning days']
                      : currentRecord['warning days'],
                  criticalDays:
                    typeof nextRecord['critical days'] === 'number'
                      ? nextRecord['critical days']
                      : currentRecord['critical days'],
                  warningSizeGiB:
                    typeof nextRecord.warningSizeGiB === 'number'
                      ? nextRecord.warningSizeGiB
                      : currentRecord.warningSizeGiB,
                  criticalSizeGiB:
                    typeof nextRecord.criticalSizeGiB === 'number'
                      ? nextRecord.criticalSizeGiB
                      : currentRecord.criticalSizeGiB,
                };
              });
            }}
            setHasUnsavedChanges={tableProps.setHasUnsavedChanges}
            globalDisableFlag={() => !tableProps.snapshotDefaults().enabled}
            onToggleGlobalDisable={() =>
              state.updateSnapshotDefaults((prev) => ({
                ...prev,
                enabled: !prev.enabled,
              }))
            }
            factoryDefaults={state.snapshotFactoryDefaultsRecord()}
            onResetDefaults={() => {
              if (tableProps.resetSnapshotDefaults) {
                tableProps.resetSnapshotDefaults();
                tableProps.setHasUnsavedChanges(true);
              } else {
                state.updateSnapshotDefaults(state.snapshotFactoryConfig());
              }
            }}
          />
          <ThresholdPairValidationBanner
            issues={snapshotPairIssues()}
            hideQuickFixes={tableProps.canWritePolicy?.() === false}
          />
        </div>
      </CollapsibleSection>
    </Show>
  );
}
