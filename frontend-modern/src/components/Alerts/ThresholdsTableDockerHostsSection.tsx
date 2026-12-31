import { HelpNote } from '@/components/shared/HelpNote';
import { For, Show, createMemo } from 'solid-js';
import Server from 'lucide-solid/icons/server';

import { buildThresholdsDockerHostLabels } from '@/features/alerts/thresholds/thresholdsResourceModel';
import { ResourceTable } from './ResourceTable';
import { CollapsibleSection } from './Thresholds/sections/CollapsibleSection';
import { formatMetricValue } from '@/features/alerts/thresholds/helpers';
import type { ThresholdsTableSectionProps } from '@/features/alerts/thresholds/thresholdsTableSectionProps';
import {
  ALERT_THRESHOLDS_DOCKER_HOSTS_DISABLED_NOTICE,
  ALERT_THRESHOLDS_DOCKER_REENABLE_LABEL,
} from '@/utils/alertThresholdsPresentation';

export function ThresholdsTableDockerHostsSection(props: ThresholdsTableSectionProps) {
  const { state, tableProps } = props;
  const isReadOnly = () => tableProps.canWritePolicy?.() === false;

  const runtimes = createMemo(() => {
    const hosts = tableProps.containerRuntimes ?? [];
    const labelFor = buildThresholdsDockerHostLabels(hosts);
    const labels = new Map<string, string>();
    for (const host of hosts) {
      const id = host.docker?.hostSourceId;
      if (id) labels.set(id, labelFor(host).groupKey);
    }
    for (const id of tableProps.dockerMutedContainerHosts?.() ?? []) {
      if (!labels.has(id)) labels.set(id, id);
    }
    return [...labels].sort((left, right) => left[1].localeCompare(right[1]));
  });
  const setMuted = (id: string, mute: boolean) => {
    if (isReadOnly()) return;
    const previous = tableProps.dockerMutedContainerHosts?.() ?? [];
    const next = new Set(previous);
    if (mute) next.add(id);
    else next.delete(id);
    tableProps.setDockerMutedContainerHosts?.([...next]);
    tableProps.setHasUnsavedChanges(true);
  };

  return (
    <Show when={state.hasSection('dockerHosts')}>
      <CollapsibleSection
        id="dockerHosts"
        title={state.sectionTitles.dockerHosts}
        resourceCount={state.dockerHostsWithOverrides().length}
        collapsed={state.isCollapsed('dockerHosts')}
        onToggle={() => state.toggleSection('dockerHosts')}
        icon={<Server class="h-5 w-5" />}
        isGloballyDisabled={tableProps.disableAllDockerHosts()}
        emptyMessage={
          tableProps.disableAllDockerHosts()
            ? undefined
            : state.CONTAINER_RUNTIMES_FILTER_EMPTY_STATE
        }
        onClearFilters={state.hasActiveFilters() ? state.clearFilters : undefined}
      >
        <div ref={state.registerSection('dockerHosts')} class="scroll-mt-24">
          <Show when={tableProps.disableAllDockerHosts()}>
            <div
              role="status"
              class="mb-3 flex flex-wrap items-center justify-between gap-2 rounded-md border border-amber-300 bg-amber-50 px-3 py-2 text-xs text-amber-900 dark:border-amber-800 dark:bg-amber-950/30 dark:text-amber-200"
            >
              <span>{ALERT_THRESHOLDS_DOCKER_HOSTS_DISABLED_NOTICE}</span>
              <Show
                when={!isReadOnly() && typeof tableProps.setDisableAllDockerHosts === 'function'}
              >
                <button
                  type="button"
                  onClick={() => {
                    tableProps.setDisableAllDockerHosts(false);
                    tableProps.setHasUnsavedChanges(true);
                  }}
                  class="inline-flex min-h-11 items-center rounded-md border border-amber-400 bg-surface px-2.5 py-1 text-xs font-medium text-amber-900 transition-colors hover:bg-amber-100 focus-visible:outline-hidden focus-visible:ring-2 focus-visible:ring-blue-500 focus-visible:ring-offset-1 sm:min-h-0 dark:border-amber-700 dark:text-amber-100 dark:hover:bg-amber-900/40 dark:focus-visible:ring-offset-surface"
                >
                  {ALERT_THRESHOLDS_DOCKER_REENABLE_LABEL}
                </button>
              </Show>
            </div>
          </Show>
          <HelpNote
            class="mb-3 text-xs text-muted"
            title="Container runtimes"
            more="You can also mute container alerts on an individual runtime. Machine alerts, Swarm services and endpoint checks keep their own settings."
          >
            Offline Alerts covers a runtime that disconnects.
          </HelpNote>
          <Show when={runtimes().length && tableProps.setDockerMutedContainerHosts}>
            <fieldset class="mb-4 space-y-1">
              <legend class="mb-1 text-sm font-semibold">Mute current and future containers</legend>
              <For each={runtimes()}>
                {([id, label]) => (
                  <label class="flex min-h-11 items-center gap-2 text-sm sm:min-h-9">
                    <input
                      type="checkbox"
                      checked={tableProps.dockerMutedContainerHosts?.().includes(id) ?? false}
                      disabled={isReadOnly()}
                      onChange={(event) => setMuted(id, event.currentTarget.checked)}
                    />
                    <span>{label}</span>
                    <Show when={label !== id}>
                      <span class="break-all text-xs text-muted">{id}</span>
                    </Show>
                  </label>
                )}
              </For>
            </fieldset>
          </Show>
          <ResourceTable
            title=""
            readOnly={isReadOnly()}
            onConfigureResourceIntent={tableProps.onConfigureResourceIntent}
            resources={state.dockerHostsWithOverrides()}
            columns={[]}
            activeAlerts={tableProps.activeAlerts}
            emptyMessage={state.CONTAINER_RUNTIMES_FILTER_EMPTY_STATE}
            onEdit={state.startEditing}
            onSaveEdit={state.saveEdit}
            onCancelEdit={state.cancelEdit}
            onRemoveOverride={state.removeOverride}
            showAlertsColumn={false}
            onToggleNodeConnectivity={state.toggleNodeConnectivity}
            showOfflineAlertsColumn={true}
            editingId={state.editingId}
            editingThresholds={state.editingThresholds}
            setEditingThresholds={state.setEditingThresholds}
            editingNote={state.editingNote}
            setEditingNote={state.setEditingNote}
            formatMetricValue={formatMetricValue}
            hasActiveAlert={state.hasActiveAlert}
            globalDefaults={{}}
            setGlobalDefaults={() => {}}
            setHasUnsavedChanges={tableProps.setHasUnsavedChanges}
            globalDisableFlag={tableProps.disableAllDockerHosts}
            globalDisableOfflineFlag={tableProps.disableAllDockerHostsOffline}
            onToggleGlobalDisableOffline={() =>
              tableProps.setDisableAllDockerHostsOffline(!tableProps.disableAllDockerHostsOffline())
            }
          />
        </div>
      </CollapsibleSection>
    </Show>
  );
}
