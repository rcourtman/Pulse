import { Show, createMemo } from 'solid-js';
import Archive from 'lucide-solid/icons/archive';

import { Card } from '@/components/shared/Card';
import Toggle from '@/components/shared/Toggle';
import { TagInput } from '@/components/shared/TagInput';
import { BackupGuestFreshnessOverridesCard } from './BackupGuestFreshnessOverridesCard';
import { ResourceTable } from './ResourceTable';
import { CollapsibleSection } from './Thresholds/sections/CollapsibleSection';
import { ThresholdPairValidationBanner } from './Thresholds/ThresholdPairValidationBanner';
import {
  DEFAULT_BACKUP_FRESH_HOURS,
  DEFAULT_BACKUP_STALE_HOURS,
} from '@/features/alerts/thresholds/constants';
import {
  formatMetricValue,
  getBackupFreshStaleValidationError,
  getWarningCriticalPairValidationError,
  type ThresholdPairIssue,
} from '@/features/alerts/thresholds/helpers';
import type { ThresholdsTableSectionProps } from '@/features/alerts/thresholds/thresholdsTableSectionProps';
import {
  ALERT_THRESHOLDS_SECTION_DISABLED_LABEL,
  getAlertThresholdsDefaultsSummary,
} from '@/utils/alertThresholdsSectionPresentation';
import { ALERT_THRESHOLDS_DIMMED_CLASS } from '@/utils/alertResourceTablePresentation';

const BACKUP_THRESHOLD_COLUMNS = ['Fresh Hours', 'Stale Hours', 'Warning Days', 'Critical Days'];
// Fresh and stale hours only colour the dashboard; the alert fires on days.
const BACKUP_ALERT_SUMMARY_COLUMNS = ['Warning Days', 'Critical Days'];

export function ThresholdsTableProxmoxBackupsSection(props: ThresholdsTableSectionProps) {
  const { state, tableProps } = props;
  const isReadOnly = () => tableProps.canWritePolicy?.() === false;

  const backupPairIssues = createMemo<ThresholdPairIssue[]>(() => {
    const current = tableProps.backupDefaults();
    const issues: ThresholdPairIssue[] = [];
    const fresh = current.freshHours ?? DEFAULT_BACKUP_FRESH_HOURS;
    const stale = current.staleHours ?? DEFAULT_BACKUP_STALE_HOURS;
    const freshnessError = getBackupFreshStaleValidationError(fresh, stale);
    if (freshnessError) {
      issues.push({
        id: 'backup-fresh-stale',
        message: freshnessError,
        quickFixes: [
          {
            label: `Set Stale Hours to ${fresh}`,
            apply: () => state.updateBackupDefaults((prev) => ({ ...prev, staleHours: fresh })),
          },
          {
            label: `Set Fresh Hours to ${stale}`,
            apply: () => state.updateBackupDefaults((prev) => ({ ...prev, freshHours: stale })),
          },
        ],
      });
    }
    const warnDays = current.warningDays ?? 0;
    const critDays = current.criticalDays ?? 0;
    const daysError = getWarningCriticalPairValidationError(
      'Backup age',
      'Warning Days',
      'Critical Days',
      warnDays,
      critDays,
      'd',
    );
    if (daysError) {
      issues.push({
        id: 'backup-days',
        message: daysError,
        quickFixes: [
          {
            label: `Set Critical Days to ${warnDays}`,
            apply: () =>
              state.updateBackupDefaults((prev) => ({ ...prev, criticalDays: warnDays })),
          },
          {
            label: `Set Warning Days to ${critDays}`,
            apply: () => state.updateBackupDefaults((prev) => ({ ...prev, warningDays: critDays })),
          },
        ],
      });
    }
    return issues;
  });

  return (
    <Show when={state.hasSection('backups')}>
      <CollapsibleSection
        id="backups"
        title={state.sectionTitles.backups}
        defaultsSummary={getAlertThresholdsDefaultsSummary(
          BACKUP_ALERT_SUMMARY_COLUMNS,
          state.backupDefaultsRecord(),
        )}
        collapsed={state.isCollapsed('backups')}
        onToggle={() => state.toggleSection('backups')}
        icon={<Archive class="w-5 h-5" />}
        isGloballyDisabled={!tableProps.backupDefaults().enabled}
        emptyMessage={state.BACKUP_THRESHOLDS_EMPTY_STATE}
      >
        <div ref={state.registerSection('backups')} class="scroll-mt-24">
          <ResourceTable
            title=""
            readOnly={isReadOnly()}
            columns={BACKUP_THRESHOLD_COLUMNS}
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
            globalDefaults={state.backupDefaultsRecord()}
            setGlobalDefaults={(value) => {
              state.updateBackupDefaults((prev) => {
                const currentRecord = {
                  'fresh hours': prev.freshHours ?? DEFAULT_BACKUP_FRESH_HOURS,
                  'stale hours': prev.staleHours ?? DEFAULT_BACKUP_STALE_HOURS,
                  'warning days': prev.warningDays ?? 0,
                  'critical days': prev.criticalDays ?? 0,
                };
                const nextRecord =
                  typeof value === 'function'
                    ? value(currentRecord)
                    : { ...currentRecord, ...value };
                return {
                  ...prev,
                  freshHours:
                    typeof nextRecord['fresh hours'] === 'number'
                      ? nextRecord['fresh hours']
                      : prev.freshHours,
                  staleHours:
                    typeof nextRecord['stale hours'] === 'number'
                      ? nextRecord['stale hours']
                      : prev.staleHours,
                  warningDays:
                    typeof nextRecord['warning days'] === 'number'
                      ? nextRecord['warning days']
                      : currentRecord['warning days'],
                  criticalDays:
                    typeof nextRecord['critical days'] === 'number'
                      ? nextRecord['critical days']
                      : currentRecord['critical days'],
                };
              });
            }}
            setHasUnsavedChanges={tableProps.setHasUnsavedChanges}
            globalDisableFlag={() => !tableProps.backupDefaults().enabled}
            onToggleGlobalDisable={() =>
              state.updateBackupDefaults((prev) => ({
                ...prev,
                enabled: !prev.enabled,
              }))
            }
            factoryDefaults={state.backupFactoryDefaultsRecord()}
          />

          <ThresholdPairValidationBanner
            issues={backupPairIssues()}
            hideQuickFixes={isReadOnly()}
          />

          <Show when={state.guestBackupFreshnessState}>
            {(freshnessStateAccessor) => {
              const freshness = () => freshnessStateAccessor()();
              return (
                <BackupGuestFreshnessOverridesCard
                  globalFreshHours={freshness().globalFreshHours}
                  globalStaleHours={freshness().globalStaleHours}
                  rows={freshness().rows}
                  availableCandidates={freshness().availableCandidates}
                  readOnly={isReadOnly()}
                  onAddDraft={(storageId) => state.addDraftGuestBackupFreshness?.(storageId)}
                  onUpdateFreshness={(target, freshHours, staleHours) =>
                    state.updateGuestBackupFreshness?.(target, freshHours, staleHours)
                  }
                  onResetFreshness={(target) => state.resetGuestBackupFreshness?.(target)}
                />
              );
            }}
          </Show>

          <Card
            padding="md"
            tone="card"
            class={`mt-6 ${!tableProps.backupDefaults().enabled ? `bg-surface-alt/60 ${ALERT_THRESHOLDS_DIMMED_CLASS}` : ''}`.trim()}
          >
            <div class="flex flex-col gap-3 sm:flex-row sm:items-center sm:justify-between">
              <div>
                <div class="flex flex-wrap items-center gap-2">
                  <h3 class="text-sm font-semibold text-base-content">
                    {state.backupOrphanedPresentation.title}
                  </h3>
                  <Show when={!tableProps.backupDefaults().enabled}>
                    <span class="rounded bg-amber-100 px-1.5 py-0.5 text-[10px] font-medium text-amber-800 dark:bg-amber-900/40 dark:text-amber-200">
                      {ALERT_THRESHOLDS_SECTION_DISABLED_LABEL}
                    </span>
                  </Show>
                </div>
                <p class="mt-1 text-xs text-muted">
                  {state.backupOrphanedPresentation.description}
                </p>
              </div>
              <Toggle
                checked={tableProps.backupDefaults().alertOrphaned ?? true}
                disabled={isReadOnly()}
                onToggle={() => {
                  if (isReadOnly()) return;
                  state.updateBackupDefaults((prev) => ({
                    ...prev,
                    alertOrphaned: !(prev.alertOrphaned ?? true),
                  }));
                }}
                label={
                  <span class="text-sm font-medium text-base-content">
                    {state.backupOrphanedPresentation.toggleLabel}
                  </span>
                }
                description={
                  <span class="text-xs text-muted">
                    {state.backupOrphanedPresentation.toggleDescription}
                  </span>
                }
                size="sm"
              />
            </div>
            <Show when={!tableProps.backupDefaults().enabled}>
              <p
                role="status"
                class="mt-3 rounded-md border border-amber-300 bg-amber-50 px-3 py-2 text-xs text-amber-900 dark:border-amber-800 dark:bg-amber-950/30 dark:text-amber-200"
              >
                Orphaned backup alerts are paused while Backup alerts are disabled.
              </p>
            </Show>
            <div class="mt-4">
              <span class="text-xs font-medium uppercase tracking-wide text-muted">
                {state.backupOrphanedPresentation.ignoreVmidsLabel}
              </span>
              <p class="mt-1 text-xs text-muted">
                {state.backupOrphanedPresentation.ignoreVmidsDescription}
              </p>
              <TagInput
                tags={tableProps.backupDefaults().ignoreVMIDs ?? []}
                label={state.backupOrphanedPresentation.ignoreVmidsLabel}
                disabled={isReadOnly()}
                onChange={(tags) => {
                  if (isReadOnly()) return;
                  state.updateBackupDefaults((prev) => ({ ...prev, ignoreVMIDs: tags }));
                  tableProps.setHasUnsavedChanges(true);
                }}
                placeholder={state.backupOrphanedPresentation.ignoreVmidsPlaceholder}
              />
            </div>
          </Card>
        </div>
      </CollapsibleSection>
    </Show>
  );
}
