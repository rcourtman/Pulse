import { createMemo, onCleanup, onMount, Show } from 'solid-js';
import { useNavigate } from '@solidjs/router';

import { Card } from '@/components/shared/Card';
import { useResources } from '@/hooks/useResources';
import {
  ALERT_CONFIG_LOADING,
  ALERT_CONFIG_RELOAD_LABEL,
  ALERT_CONFIG_SAVE_FAILURE,
  ALERT_CONFIG_UNSAVED_CHANGES,
  getAlertConfigDiscardLabel,
  getAlertConfigSaveChangesLabel,
  getBackupAlertPreviewLabel,
} from '@/utils/alertConfigPresentation';
import { logger } from '@/utils/logger';
import { notificationStore } from '@/stores/notifications';
import { presentationPolicyIsReadOnly } from '@/stores/sessionPresentationPolicy';
import { isAlertsConfigurationTab } from '@/utils/alertTabsPresentation';

import { DestinationsTab } from './tabs/DestinationsTab';
import { ScheduleTab } from './tabs/ScheduleTab';
import { ThresholdsTab } from './tabs/ThresholdsTab';
import {
  useAlertsConfigurationState,
  type AlertsConfigurationSurfaceProps,
} from './useAlertsConfigurationState';

// Scroll targets must clear the whole fixed bar, including any wrapped
// validation message. A spacer alone only helps at the end of the page.
function reserveSaveBarSpace(bar: HTMLDivElement) {
  onMount(() => {
    const shell = bar.closest<HTMLElement>('.app-scroll-shell');
    if (!shell) return;
    const measure = () => {
      const inset = shell.getBoundingClientRect().bottom - bar.getBoundingClientRect().top;
      shell.style.setProperty('--pulse-alert-actions-inset', `${Math.max(0, Math.ceil(inset))}px`);
    };
    measure();
    const observer = new ResizeObserver(measure);
    observer.observe(bar);
    observer.observe(shell);
    window.addEventListener('resize', measure);
    onCleanup(() => {
      observer.disconnect();
      window.removeEventListener('resize', measure);
      shell.style.removeProperty('--pulse-alert-actions-inset');
    });
  });
}

export function AlertsConfigurationSurface(
  props: AlertsConfigurationSurfaceProps & { requestedRehearsalID?: () => string | undefined },
) {
  const state = useAlertsConfigurationState(props);
  let navigate: ReturnType<typeof useNavigate> | undefined;
  try {
    navigate = useNavigate();
  } catch {
    navigate = undefined;
  }
  const blockedValidationIssue = () => state.blockedThresholdValidationIssue?.() ?? null;
  const saveError = () => state.saveError?.() ?? null;
  const openValidationIssue = (path: string) => {
    navigate?.(path);
    const hashIndex = path.indexOf('#');
    if (hashIndex !== -1) {
      const targetId = path.slice(hashIndex + 1);
      queueMicrotask(() => {
        const target = document.getElementById(targetId);
        if (target?.isConnected) {
          target.scrollIntoView?.({ block: 'start' });
          if (!target.hasAttribute('tabindex')) target.setAttribute('tabindex', '-1');
          target.focus({ preventScroll: true });
        }
      });
    }
  };
  const unifiedResources = useResources();
  const resourcesLoading = () =>
    props.resourcesLoading
      ? props.resourcesLoading()
      : props.allResources().length === 0 && unifiedResources.loading();
  const canWritePolicy = () => state.canWritePolicy?.() !== false;
  const canSaveAnyConfiguration = () => state.canSaveAnyConfiguration?.() !== false;
  const guardedPolicySetHasUnsavedChanges = (value: boolean) => {
    if (value && !canWritePolicy()) return;
    state.guardedSetHasUnsavedChanges(value);
  };
  const showUnsavedChangesBar = () =>
    props.hasUnsavedChanges() &&
    canSaveAnyConfiguration() &&
    isAlertsConfigurationTab(props.activeTab());
  const canManageDestinations = () => props.canManageDestinations?.() !== false;
  const scheduleDestinationsStatus = (): 'ready' | 'loading' | 'error' | 'restricted' => {
    if (!canManageDestinations()) return 'restricted';
    if (state.destConfigLoadError()) return 'error';
    if (state.isLoadingDestinations()) return 'loading';
    return 'ready';
  };
  const scheduleDestinationsAvailable = () => scheduleDestinationsStatus() === 'ready';
  const escalationDestinations = createMemo(() =>
    scheduleDestinationsAvailable()
      ? [
          {
            id: 'email',
            label: 'Email',
            kind: 'email' as const,
            enabled: state.emailConfig().enabled,
          },
          {
            id: 'apprise',
            label: 'Apprise',
            kind: 'apprise' as const,
            enabled: state.appriseConfig().enabled,
          },
          ...state.webhooks().map((webhook) => ({
            id: `webhook:${webhook.id}`,
            label: webhook.name || webhook.id,
            kind: 'webhook' as const,
            enabled: webhook.enabled,
          })),
        ]
      : [],
  );

  // Saving or discarding removes the bar with the button in use. Go back to the
  // control the user came from, or to the settings.
  let wrapper: HTMLDivElement | undefined;
  let beforeBar: HTMLElement | undefined;
  const leaveBar = () => {
    queueMicrotask(() => {
      if (document.activeElement !== document.body) return;
      const target = beforeBar?.isConnected ? beforeBar : wrapper;
      target?.focus({ preventScroll: true });
      if (document.activeElement === document.body) wrapper?.focus({ preventScroll: true });
    });
  };

  return (
    // Keep a real wrapper element instead of a fragment so each <Show> owns a
    // static DOM anchor; mounting the unsaved-changes bar ahead of a tab in a
    // fragment triggers SolidJS array reconciliation and blurs focused inputs.
    <div ref={wrapper} tabIndex={-1} class="outline-hidden">
      <Show
        when={
          !state.isConfigLoaded() &&
          (props.activeTab() === 'thresholds' ||
            props.activeTab() === 'schedule' ||
            props.activeTab() === 'destinations')
        }
      >
        <Card tone={state.configLoadError() ? 'danger' : 'muted'} padding="sm" class="sm:p-4">
          <div class="flex flex-col gap-3 sm:flex-row sm:items-center sm:justify-between">
            <p
              role={state.configLoadError() ? 'alert' : 'status'}
              class="text-sm text-base-content"
            >
              {state.configLoadError() || ALERT_CONFIG_LOADING}
            </p>
            <Show when={state.configLoadError()}>
              <button
                type="button"
                class="min-h-11 shrink-0 rounded-md border border-border px-4 py-2 text-sm text-base-content hover:bg-surface-hover focus:outline-hidden focus-visible:ring-2 focus-visible:ring-blue-500 sm:min-h-0"
                onClick={() => void state.loadAlertConfiguration()}
              >
                {ALERT_CONFIG_RELOAD_LABEL}
              </button>
            </Show>
          </div>
        </Card>
      </Show>

      <Show when={showUnsavedChangesBar()}>
        <div
          ref={(bar) => {
            reserveSaveBarSpace(bar);
            onCleanup(leaveBar);
          }}
          onFocusIn={(event) => {
            const from = event.relatedTarget;
            if (from instanceof HTMLElement && !event.currentTarget.contains(from)) {
              beforeBar = from;
            }
          }}
          data-testid="alerts-unsaved-changes-bar"
          data-fixed-bottom-actions=""
          class="fixed inset-x-3 bottom-20 z-30 mx-auto max-w-4xl sm:inset-x-6 xl:bottom-4"
        >
          <Card
            tone="warning"
            padding="sm"
            class="border-2 border-yellow-400 bg-yellow-50/95 shadow-lg backdrop-blur-xs dark:border-yellow-700 dark:bg-yellow-950/95 sm:p-3.5"
          >
            <Show when={blockedValidationIssue()}>
              {(issue) => (
                <div
                  role="alert"
                  data-testid="alerts-save-validation-alert"
                  class="mb-3 flex flex-col items-start gap-2 rounded-md border border-red-200 bg-red-50 px-3 py-2 text-xs text-red-900 dark:border-red-800 dark:bg-red-950/60 dark:text-red-100"
                >
                  <p class="min-w-0 break-words leading-5">{issue().message}</p>
                  <Show when={navigate}>
                    <button
                      type="button"
                      class="min-h-11 shrink-0 rounded-md border border-red-300 bg-surface px-3 py-1.5 text-xs font-medium text-red-900 transition-colors hover:bg-red-100 focus:outline-hidden focus-visible:ring-2 focus-visible:ring-red-500 dark:border-red-700 dark:bg-red-950/80 dark:text-red-100 dark:hover:bg-red-900/60 sm:min-h-0"
                      onClick={() => openValidationIssue(issue().path)}
                    >
                      Open {issue().locationLabel}
                    </button>
                  </Show>
                </div>
              )}
            </Show>
            <Show when={!blockedValidationIssue() && saveError()}>
              {(message) => (
                <div
                  role="alert"
                  data-testid="alerts-save-error-alert"
                  class="mb-3 flex flex-col items-start justify-between gap-2 rounded-md border border-red-200 bg-red-50 px-3 py-2 text-xs text-red-900 sm:flex-row sm:items-center dark:border-red-800 dark:bg-red-950/60 dark:text-red-100"
                >
                  <p class="min-w-0 flex-1 break-words leading-5">{message()}</p>
                  <Show when={state.clearSaveError}>
                    <button
                      type="button"
                      class="min-h-11 shrink-0 rounded-md border border-red-300 bg-surface px-3 py-1.5 text-xs font-medium text-red-900 transition-colors hover:bg-red-100 focus:outline-hidden focus-visible:ring-2 focus-visible:ring-red-500 dark:border-red-700 dark:bg-red-950/80 dark:text-red-100 dark:hover:bg-red-900/60 sm:min-h-0"
                      onClick={() => state.clearSaveError?.()}
                    >
                      Dismiss
                    </button>
                  </Show>
                </div>
              )}
            </Show>
            <div class="flex flex-col gap-3 sm:flex-row sm:items-center sm:justify-between">
              <div class="flex items-center gap-2 text-yellow-800 dark:text-yellow-200">
                <svg
                  width="16"
                  height="16"
                  viewBox="0 0 24 24"
                  fill="none"
                  stroke="currentColor"
                  stroke-width="2"
                  aria-hidden="true"
                >
                  <circle cx="12" cy="12" r="10"></circle>
                  <line x1="12" y1="8" x2="12" y2="12"></line>
                  <line x1="12" y1="16" x2="12.01" y2="16"></line>
                </svg>
                <div class="min-w-0">
                  <span class="text-sm font-medium">{ALERT_CONFIG_UNSAVED_CHANGES}</span>
                  <Show when={state.newBackupAlerts?.()}>
                    {(count) => (
                      <p role="status" class="text-xs leading-5">
                        {getBackupAlertPreviewLabel(count())}
                      </p>
                    )}
                  </Show>
                </div>
              </div>
              <div class="flex w-full gap-2 sm:w-auto">
                <button
                  type="button"
                  class="min-h-11 flex-1 rounded-md bg-blue-600 px-4 py-2 text-sm font-medium text-white transition-colors hover:bg-blue-700 focus:outline-hidden focus-visible:ring-2 focus-visible:ring-blue-500 focus-visible:ring-offset-1 disabled:cursor-not-allowed disabled:opacity-60 sm:min-h-0 sm:flex-initial"
                  disabled={
                    !state.isConfigLoaded() ||
                    state.isReloadingConfig() ||
                    state.isSavingConfig() ||
                    (canManageDestinations() &&
                      (state.isLoadingDestinations() || !!state.destConfigLoadError()))
                  }
                  aria-busy={state.isSavingConfig()}
                  onClick={async () => {
                    try {
                      props.openEdit?.()?.();
                      await state.saveAlertConfiguration();
                    } catch (error) {
                      logger.error('Failed to save configuration:', error);
                      notificationStore.error(
                        state.saveError?.() ||
                          (error instanceof Error ? error.message : ALERT_CONFIG_SAVE_FAILURE),
                      );
                    }
                  }}
                >
                  {getAlertConfigSaveChangesLabel(state.isSavingConfig())}
                </button>
                <button
                  type="button"
                  class="min-h-11 flex-1 rounded-md border border-border bg-surface px-4 py-2 text-sm text-base-content transition-colors hover:bg-surface-hover focus:outline-hidden focus-visible:ring-2 focus-visible:ring-blue-500 disabled:cursor-not-allowed disabled:opacity-60 sm:min-h-0 sm:flex-initial"
                  disabled={state.isReloadingConfig() || state.isSavingConfig()}
                  onClick={async () => {
                    await state.loadAlertConfiguration({ notify: true });
                  }}
                >
                  {getAlertConfigDiscardLabel(state.isReloadingConfig())}
                </button>
              </div>
            </div>
          </Card>
        </div>
      </Show>

      <Show
        when={
          state.isConfigLoaded() &&
          !canWritePolicy() &&
          (props.activeTab() === 'thresholds' || props.activeTab() === 'schedule')
        }
      >
        <div
          role="status"
          data-testid="alerts-policy-readonly-notice"
          class="mb-4 rounded-md border border-border bg-surface-alt px-3.5 py-2.5 text-xs leading-5 text-muted"
        >
          <Show
            when={!presentationPolicyIsReadOnly()}
            fallback="This read-only session can view alert thresholds and schedule settings, but cannot save changes."
          >
            This session can view alert thresholds and schedule settings, but saving changes
            requires <code class="font-mono text-base-content">monitoring:write</code>.
          </Show>
        </div>
      </Show>

      <Show when={props.activeTab() === 'thresholds' && state.isConfigLoaded()}>
        <ThresholdsTab
          canWritePolicy={canWritePolicy}
          overrides={state.overrides}
          setOverrides={state.setOverrides}
          rawOverridesConfig={state.rawOverridesConfig}
          setRawOverridesConfig={state.setRawOverridesConfig}
          allGuests={state.allGuests}
          pbsInstances={state.pbsInstances()}
          pmgInstances={state.pmgInstances()}
          containerRuntimes={state.containerRuntimeResources()}
          nodes={state.virtualizationHostResources()}
          agents={state.agentResources()}
          storage={props
            .allResources()
            .filter((resource) => resource.type === 'storage' || resource.type === 'datastore')}
          dockerHosts={props.byType('docker-host')}
          allResources={props.allResources()}
          resourcesLoading={resourcesLoading}
          guestDefaults={state.guestDefaults}
          guestDisableConnectivity={state.guestDisableConnectivity}
          setGuestDefaults={state.setGuestDefaults}
          setGuestDisableConnectivity={state.setGuestDisableConnectivity}
          guestPoweredOffSeverity={state.guestPoweredOffSeverity}
          setGuestPoweredOffSeverity={state.setGuestPoweredOffSeverity}
          nodeDefaults={state.nodeDefaults}
          setNodeDefaults={state.setNodeDefaults}
          agentDefaults={state.agentDefaults}
          setAgentDefaults={state.setAgentDefaults}
          diskTempByType={state.diskTempByType}
          setDiskTempByType={state.setDiskTempByType}
          pbsDefaults={state.pbsDefaults}
          setPBSDefaults={state.setPBSDefaults}
          kubernetesDefaults={state.kubernetesDefaults}
          setKubernetesDefaults={state.setKubernetesDefaults}
          trueNASDefaults={state.trueNASDefaults}
          setTrueNASDefaults={state.setTrueNASDefaults}
          trueNASDiskDefaults={state.trueNASDiskDefaults}
          setTrueNASDiskDefaults={state.setTrueNASDiskDefaults}
          vmwareDefaults={state.vmwareDefaults}
          setVMwareDefaults={state.setVMwareDefaults}
          dockerDefaults={state.dockerDefaults}
          dockerDisableConnectivity={state.dockerDisableConnectivity}
          setDockerDisableConnectivity={state.setDockerDisableConnectivity}
          dockerPoweredOffSeverity={state.dockerPoweredOffSeverity}
          setDockerPoweredOffSeverity={state.setDockerPoweredOffSeverity}
          setDockerDefaults={state.setDockerDefaults}
          dockerMutedContainerHosts={state.dockerMutedContainerHosts}
          setDockerMutedContainerHosts={state.setDockerMutedContainerHosts}
          dockerIgnoredPrefixes={state.dockerIgnoredPrefixes}
          setDockerIgnoredPrefixes={state.setDockerIgnoredPrefixes}
          ignoredGuestPrefixes={state.ignoredGuestPrefixes}
          setIgnoredGuestPrefixes={state.setIgnoredGuestPrefixes}
          vmMemoryAlertsIncludeCache={state.vmMemoryAlertsIncludeCache}
          setVmMemoryAlertsIncludeCache={state.setVmMemoryAlertsIncludeCache}
          guestTagWhitelist={state.guestTagWhitelist}
          setGuestTagWhitelist={state.setGuestTagWhitelist}
          guestTagBlacklist={state.guestTagBlacklist}
          setGuestTagBlacklist={state.setGuestTagBlacklist}
          storageDefault={state.storageDefault}
          setStorageDefault={state.setStorageDefault}
          timeThresholds={state.timeThresholds}
          metricTimeThresholds={state.metricTimeThresholds}
          setMetricTimeThresholds={state.setMetricTimeThresholds}
          packageUpdateMinimum={state.packageUpdateMinimum}
          setPackageUpdateMinimum={state.setPackageUpdateMinimum}
          securityUpdateAlerts={state.securityUpdateAlerts}
          setSecurityUpdateAlerts={state.setSecurityUpdateAlerts}
          metricEvaluationWindows={state.metricEvaluationWindows}
          setMetricEvaluationWindows={state.setMetricEvaluationWindows}
          backupDefaults={state.backupDefaults}
          setBackupDefaults={state.setBackupDefaults}
          snapshotDefaults={state.snapshotDefaults}
          setSnapshotDefaults={state.setSnapshotDefaults}
          pmgThresholds={state.pmgThresholds}
          setPMGThresholds={state.setPMGThresholds}
          activeAlerts={props.activeAlerts}
          setHasUnsavedChanges={guardedPolicySetHasUnsavedChanges}
          setOpenEdit={props.setOpenEdit}
          removeAlerts={props.removeAlerts}
          disableAllNodes={state.disableAllNodes}
          setDisableAllNodes={state.setDisableAllNodes}
          disableAllGuests={state.disableAllGuests}
          setDisableAllGuests={state.setDisableAllGuests}
          disableAllAgents={state.disableAllAgents}
          setDisableAllAgents={state.setDisableAllAgents}
          disableAllStorage={state.disableAllStorage}
          setDisableAllStorage={state.setDisableAllStorage}
          disableAllPBS={state.disableAllPBS}
          setDisableAllPBS={state.setDisableAllPBS}
          disableAllPMG={state.disableAllPMG}
          setDisableAllPMG={state.setDisableAllPMG}
          disableAllDockerHosts={state.disableAllDockerHosts}
          setDisableAllDockerHosts={state.setDisableAllDockerHosts}
          disableAllDockerServices={state.disableAllDockerServices}
          setDisableAllDockerServices={state.setDisableAllDockerServices}
          disableAllDockerContainers={state.disableAllDockerContainers}
          setDisableAllDockerContainers={state.setDisableAllDockerContainers}
          disableAllKubernetes={state.disableAllKubernetes}
          setDisableAllKubernetes={state.setDisableAllKubernetes}
          disableAllTrueNAS={state.disableAllTrueNAS}
          setDisableAllTrueNAS={state.setDisableAllTrueNAS}
          disableAllVMware={state.disableAllVMware}
          setDisableAllVMware={state.setDisableAllVMware}
          disableAllNodesOffline={state.disableAllNodesOffline}
          setDisableAllNodesOffline={state.setDisableAllNodesOffline}
          disableAllGuestsOffline={state.disableAllGuestsOffline}
          setDisableAllGuestsOffline={state.setDisableAllGuestsOffline}
          disableAllAgentsOffline={state.disableAllAgentsOffline}
          setDisableAllAgentsOffline={state.setDisableAllAgentsOffline}
          disableAllPBSOffline={state.disableAllPBSOffline}
          setDisableAllPBSOffline={state.setDisableAllPBSOffline}
          disableAllPMGOffline={state.disableAllPMGOffline}
          setDisableAllPMGOffline={state.setDisableAllPMGOffline}
          disableAllDockerHostsOffline={state.disableAllDockerHostsOffline}
          setDisableAllDockerHostsOffline={state.setDisableAllDockerHostsOffline}
          resetDockerIgnoredPrefixes={state.resetDockerIgnoredPrefixes}
          factoryGuestDefaults={state.factoryGuestDefaults}
          factoryNodeDefaults={state.factoryNodeDefaults}
          factoryPBSDefaults={state.factoryPBSDefaults}
          factoryKubernetesDefaults={state.factoryKubernetesDefaults}
          factoryTrueNASDefaults={state.factoryTrueNASDefaults}
          factoryTrueNASDiskDefaults={state.factoryTrueNASDiskDefaults}
          factoryVMwareDefaults={state.factoryVMwareDefaults}
          factoryAgentDefaults={state.factoryAgentDefaults}
          factoryDockerDefaults={state.factoryDockerDefaults}
          factoryStorageDefault={state.factoryStorageDefault}
          snapshotFactoryDefaults={state.snapshotFactoryDefaults}
          backupFactoryDefaults={state.backupFactoryDefaults}
        />
      </Show>

      <Show
        when={
          canManageDestinations() && props.activeTab() === 'destinations' && state.isConfigLoaded()
        }
      >
        <DestinationsTab
          requestedRehearsalID={props.requestedRehearsalID}
          hasUnsavedChanges={props.hasUnsavedChanges}
          setHasUnsavedChanges={state.guardedSetHasUnsavedChanges}
          deadManPingUrl={state.deadManPingUrl}
          setDeadManPingUrl={state.setDeadManPingUrl}
          deadManSavedConfigured={state.deadManSavedConfigured}
          deadManStatusRefreshVersion={state.deadManStatusRefreshVersion}
          pushMinimumSeverity={state.pushMinimumSeverity}
          setPushMinimumSeverity={state.setPushMinimumSeverity}
          emailConfig={state.emailConfig}
          setEmailConfig={state.setEmailConfig}
          appriseConfig={state.appriseConfig}
          setAppriseConfig={state.setAppriseConfig}
          configLoadError={state.destConfigLoadError}
          isRetrying={state.isReloadingConfig}
          isLoadingDestinations={state.isLoadingDestinations}
          onRetryLoad={() => void state.loadAlertConfiguration()}
          webhooks={state.webhooks}
          setWebhooks={state.setWebhooks}
        />
      </Show>

      <Show when={props.activeTab() === 'schedule' && state.isConfigLoaded()}>
        <ScheduleTab
          setHasUnsavedChanges={guardedPolicySetHasUnsavedChanges}
          quietHours={state.scheduleQuietHours}
          setQuietHours={state.setScheduleQuietHours}
          cooldown={state.scheduleCooldown}
          setCooldown={state.setScheduleCooldown}
          grouping={state.scheduleGrouping}
          setGrouping={state.setScheduleGrouping}
          initialNotify={state.initialNotify}
          setInitialNotify={state.setInitialNotify}
          notifyOnResolve={state.notifyOnResolve}
          setNotifyOnResolve={state.setNotifyOnResolve}
          escalation={state.scheduleEscalation}
          setEscalation={state.setScheduleEscalation}
          escalationDestinations={escalationDestinations}
          destinationsAvailable={scheduleDestinationsAvailable}
          destinationsStatus={scheduleDestinationsStatus}
          canWritePolicy={canWritePolicy}
        />
      </Show>

      <Show when={showUnsavedChangesBar()}>
        <div
          data-testid="alerts-unsaved-changes-spacer"
          class="h-52 min-h-(--pulse-alert-actions-inset) sm:h-40 xl:h-28"
          aria-hidden="true"
        />
      </Show>
    </div>
  );
}
