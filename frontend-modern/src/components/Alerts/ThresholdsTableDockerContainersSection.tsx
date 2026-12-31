import { Show, createMemo } from 'solid-js';
import Boxes from 'lucide-solid/icons/boxes';

import { ResourceTable } from './ResourceTable';
import { CollapsibleSection } from './Thresholds/sections/CollapsibleSection';
import { ThresholdPairValidationBanner } from './Thresholds/ThresholdPairValidationBanner';
import {
  formatMetricValue,
  getDockerMemoryLimitValidationError,
  type ThresholdPairIssue,
} from '@/features/alerts/thresholds/helpers';
import type { ThresholdsTableSectionProps } from '@/features/alerts/thresholds/thresholdsTableSectionProps';
import {
  getAlertThresholdsDefaultsSummary,
  getDockerContainerRuleSummaryItems,
} from '@/utils/alertThresholdsSectionPresentation';
import { ALERT_THRESHOLDS_DOCKER_CONTAINERS_DISABLED_BY_HOSTS_NOTICE } from '@/utils/alertThresholdsPresentation';

const DOCKER_CONTAINER_THRESHOLD_COLUMNS = [
  'CPU %',
  'Memory %',
  'Disk %',
  'Restart Count',
  'Restart Window (s)',
  'Memory Warn %',
  'Memory Critical %',
];

// Restart and memory-limit columns are summarized as whole rules instead.
const DOCKER_CONTAINER_METRIC_SUMMARY_COLUMNS = ['CPU %', 'Memory %', 'Disk %'];
// Per-container overrides persist only CPU and Memory (matching alertResourceSupportsMetric).
const DOCKER_CONTAINER_BULK_EDIT_COLUMNS = ['CPU %', 'Memory %'];

export function ThresholdsTableDockerContainersSection(props: ThresholdsTableSectionProps) {
  const { state, tableProps } = props;
  const hostsDisabled = () => tableProps.disableAllDockerHosts?.() ?? false;
  const effectivelyDisabled = () => tableProps.disableAllDockerContainers() || hostsDisabled();
  const containerDefaults = () => ({
    cpu: tableProps.dockerDefaults.cpu,
    memory: tableProps.dockerDefaults.memory,
    disk: tableProps.dockerDefaults.disk,
    restartCount: tableProps.dockerDefaults.restartCount,
    restartWindow: tableProps.dockerDefaults.restartWindow,
    memoryWarnPct: tableProps.dockerDefaults.memoryWarnPct,
    memoryCriticalPct: tableProps.dockerDefaults.memoryCriticalPct,
  });

  const memoryPairIssues = createMemo<ThresholdPairIssue[]>(() => {
    const warn = tableProps.dockerDefaults.memoryWarnPct;
    const crit = tableProps.dockerDefaults.memoryCriticalPct;
    const message = getDockerMemoryLimitValidationError(warn, crit);
    if (!message) return [];
    return [
      {
        id: 'docker-memory-limit',
        message,
        quickFixes: [
          {
            label: `Set critical to ${warn}%`,
            apply: () => {
              tableProps.setDockerDefaults((prev) => ({ ...prev, memoryCriticalPct: warn }));
              tableProps.setHasUnsavedChanges(true);
            },
          },
          {
            label: `Set warning to ${crit}%`,
            apply: () => {
              tableProps.setDockerDefaults((prev) => ({ ...prev, memoryWarnPct: crit }));
              tableProps.setHasUnsavedChanges(true);
            },
          },
        ],
      },
    ];
  });

  return (
    <Show when={state.hasSection('dockerContainers')}>
      <CollapsibleSection
        id="dockerContainers"
        title={state.sectionTitles.dockerContainers}
        defaultsSummary={getAlertThresholdsDefaultsSummary(
          DOCKER_CONTAINER_METRIC_SUMMARY_COLUMNS,
          containerDefaults(),
          { ruleItems: getDockerContainerRuleSummaryItems(containerDefaults()) },
        )}
        resourceCount={state.dockerContainersFlat().length}
        collapsed={state.isCollapsed('dockerContainers')}
        onToggle={() => state.toggleSection('dockerContainers')}
        icon={<Boxes class="h-5 w-5" />}
        isGloballyDisabled={effectivelyDisabled()}
        emptyMessage={
          memoryPairIssues().length > 0 || hostsDisabled()
            ? undefined
            : state.CONTAINERS_FILTER_EMPTY_STATE
        }
        onClearFilters={state.hasActiveFilters() ? state.clearFilters : undefined}
      >
        <div ref={state.registerSection('dockerContainers')} class="scroll-mt-24">
          <Show when={hostsDisabled()}>
            <p
              role="status"
              class="mb-3 rounded-md border border-amber-300 bg-amber-50 px-3 py-2 text-xs text-amber-900 dark:border-amber-800 dark:bg-amber-950/30 dark:text-amber-200"
            >
              {ALERT_THRESHOLDS_DOCKER_CONTAINERS_DISABLED_BY_HOSTS_NOTICE}
            </p>
          </Show>
          <ThresholdPairValidationBanner
            issues={memoryPairIssues()}
            class="mb-3"
            hideQuickFixes={tableProps.canWritePolicy?.() === false}
          />
          <ResourceTable
            title=""
            readOnly={tableProps.canWritePolicy?.() === false}
            onConfigureResourceIntent={tableProps.onConfigureResourceIntent}
            groupedResources={state.dockerContainersGroupedByHost()}
            groupHeaderMeta={state.dockerHostGroupMeta()}
            columns={DOCKER_CONTAINER_THRESHOLD_COLUMNS}
            activeAlerts={tableProps.activeAlerts}
            emptyMessage={state.CONTAINERS_FILTER_EMPTY_STATE}
            onEdit={state.startEditing}
            onSaveEdit={state.saveEdit}
            onCancelEdit={state.cancelEdit}
            onRemoveOverride={state.removeOverride}
            onToggleDisabled={state.toggleDisabled}
            showOfflineAlertsColumn={true}
            editingId={state.editingId}
            editingThresholds={state.editingThresholds}
            setEditingThresholds={state.setEditingThresholds}
            editingNote={state.editingNote}
            setEditingNote={state.setEditingNote}
            onBulkEdit={(ids) => state.handleBulkEdit(ids, DOCKER_CONTAINER_BULK_EDIT_COLUMNS)}
            formatMetricValue={formatMetricValue}
            hasActiveAlert={state.hasActiveAlert}
            globalDefaults={containerDefaults()}
            setGlobalDefaults={(value) => {
              const current = {
                cpu: tableProps.dockerDefaults.cpu,
                memory: tableProps.dockerDefaults.memory,
                disk: tableProps.dockerDefaults.disk,
                restartCount: tableProps.dockerDefaults.restartCount,
                restartWindow: tableProps.dockerDefaults.restartWindow,
                memoryWarnPct: tableProps.dockerDefaults.memoryWarnPct,
                memoryCriticalPct: tableProps.dockerDefaults.memoryCriticalPct,
              };
              const next = typeof value === 'function' ? value(current) : { ...current, ...value };

              tableProps.setDockerDefaults((prev) => ({
                ...prev,
                cpu: next.cpu ?? prev.cpu,
                memory: next.memory ?? prev.memory,
                disk: next.disk ?? prev.disk,
                restartCount: next.restartCount ?? prev.restartCount,
                restartWindow: next.restartWindow ?? prev.restartWindow,
                memoryWarnPct: next.memoryWarnPct ?? prev.memoryWarnPct,
                memoryCriticalPct: next.memoryCriticalPct ?? prev.memoryCriticalPct,
              }));
            }}
            setHasUnsavedChanges={tableProps.setHasUnsavedChanges}
            globalDisableFlag={effectivelyDisabled}
            onToggleGlobalDisable={
              hostsDisabled()
                ? undefined
                : () =>
                    tableProps.setDisableAllDockerContainers(
                      !tableProps.disableAllDockerContainers(),
                    )
            }
            globalDisableOfflineFlag={() => tableProps.dockerDisableConnectivity()}
            onToggleGlobalDisableOffline={() =>
              tableProps.setDockerDisableConnectivity(!tableProps.dockerDisableConnectivity())
            }
            showDelayColumn={true}
            globalDelaySeconds={tableProps.timeThresholds().guest}
            metricDelaySeconds={tableProps.metricTimeThresholds().guest ?? {}}
            onMetricDelayChange={(metric, value) => state.updateMetricDelay('guest', metric, value)}
            globalOfflineSeverity={tableProps.dockerPoweredOffSeverity()}
            onSetGlobalOfflineState={(nextState) => {
              if (nextState === 'off') {
                tableProps.setDockerDisableConnectivity(true);
              } else {
                tableProps.setDockerDisableConnectivity(false);
                tableProps.setDockerPoweredOffSeverity(
                  nextState === 'critical' ? 'critical' : 'warning',
                );
              }
              tableProps.setHasUnsavedChanges(true);
            }}
            onSetOfflineState={state.setOfflineState}
            factoryDefaults={tableProps.factoryDockerDefaults}
          />
        </div>
      </CollapsibleSection>
    </Show>
  );
}
