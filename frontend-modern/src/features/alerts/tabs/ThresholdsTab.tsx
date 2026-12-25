import { createSignal, For, Show } from 'solid-js';
import ChevronRight from 'lucide-solid/icons/chevron-right';
import { ThresholdsTable } from '@/components/Alerts/ThresholdsTable';
import { FormSelect } from '@/components/shared/FormSelect';
import { isFeatureAvailable } from '@/utils/featureReleases';
import { PackageUpdateAlerts } from '../PackageUpdateAlerts';
import {
  AlertIntentPolicyPanel,
  type AlertIntentPolicySelectionTarget,
} from '../AlertIntentPolicyPanel';
import type { AlertIntentSignal } from '@/api/alertIntentPolicies';

import type { ThresholdsTabProps } from '../thresholds/thresholdsTabModel';

export function ThresholdsTab(props: ThresholdsTabProps) {
  const canWritePolicy = () => props.canWritePolicy?.() !== false;
  const [intentSelectionTarget, setIntentSelectionTarget] =
    createSignal<AlertIntentPolicySelectionTarget | null>(null);
  let intentSelectionRequest = 0;

  const configureResourceIntent = (
    resourceId: string,
    signal: AlertIntentSignal,
    label?: string,
  ) => {
    if (!canWritePolicy()) return;
    intentSelectionRequest += 1;
    setIntentSelectionTarget({
      resourceId,
      signal,
      label,
      requestId: intentSelectionRequest,
    });
  };

  const evaluationProfiles = [
    { key: 'all', label: 'All resources', inheritsFrom: [] },
    { key: 'guest', label: 'All workloads', inheritsFrom: ['all'] },
    { key: 'vm', label: 'Virtual machines', inheritsFrom: ['guest', 'all'] },
    {
      key: 'app-container',
      label: 'Application containers',
      inheritsFrom: ['guest', 'all'],
    },
    { key: 'node', label: 'Infrastructure nodes', inheritsFrom: ['all'] },
    { key: 'agent', label: 'Pulse agents', inheritsFrom: ['node', 'all'] },
    { key: 'k8s-node', label: 'Kubernetes nodes', inheritsFrom: ['node', 'all'] },
    {
      key: 'truenas-system',
      label: 'TrueNAS systems',
      inheritsFrom: ['agent', 'node', 'all'],
    },
    {
      key: 'vmware-host',
      label: 'VMware hosts',
      inheritsFrom: ['agent', 'node', 'all'],
    },
    { key: 'pbs', label: 'Proxmox Backup Servers', inheritsFrom: ['node', 'all'] },
  ] as const;
  const evaluationLabel = (seconds: number) => {
    if (seconds === 0) return 'Current value';
    if (seconds < 60) return `${seconds} seconds`;
    return `${seconds / 60} minute${seconds === 60 ? '' : 's'}`;
  };
  const inheritedCPUWindow = (profile: (typeof evaluationProfiles)[number]) => {
    const windows = props.metricEvaluationWindows?.() ?? {};
    for (const parent of profile.inheritsFrom) {
      const configured = windows[parent]?.cpu;
      if (configured !== undefined) return configured;
    }
    return 300;
  };
  const updateCPUWindow = (profile: string, rawValue: string) => {
    if (!canWritePolicy() || !props.setMetricEvaluationWindows) return;
    props.setMetricEvaluationWindows((previous) => {
      const next = structuredClone(previous);
      if (rawValue === 'inherit') {
        if (next[profile]) {
          delete next[profile].cpu;
          if (Object.keys(next[profile]).length === 0) delete next[profile];
        }
        return next;
      }
      next[profile] = { ...(next[profile] ?? {}), cpu: Number(rawValue) };
      return next;
    });
    props.setHasUnsavedChanges(true);
  };
  const averageLabel = (seconds: number) => {
    if (seconds === 0) return 'Current value, no averaging';
    if (seconds < 60) return `${seconds}-second average`;
    return `${seconds / 60}-minute average`;
  };
  const cpuWindowSummary = () => {
    const windows = props.metricEvaluationWindows?.() ?? {};
    const lead = averageLabel(windows.all?.cpu ?? 300);
    // Count every configured profile, including ones only the API sets (such
    // as pod), so the line never claims one window for every resource.
    const overrides = Object.entries(windows).filter(
      ([key, profile]) => key !== 'all' && profile?.cpu !== undefined,
    ).length;
    return overrides === 0
      ? `${lead} for every resource`
      : `${lead}, ${overrides} platform override${overrides === 1 ? '' : 's'}`;
  };
  const evaluationProfileControl = (profile: (typeof evaluationProfiles)[number]) => {
    const configured = () => props.metricEvaluationWindows?.()[profile.key]?.cpu;
    return (
      <FormSelect
        label={profile.label}
        aria-label={`${profile.label} CPU averaging`}
        fieldClass="rounded-md border border-border p-3"
        density="compact"
        disabled={!canWritePolicy()}
        value={
          profile.key === 'all'
            ? String(configured() ?? 300)
            : configured() === undefined
              ? 'inherit'
              : String(configured())
        }
        onInput={(event) => updateCPUWindow(profile.key, event.currentTarget.value)}
      >
        <Show when={profile.key !== 'all'}>
          <option value="inherit">Inherit ({evaluationLabel(inheritedCPUWindow(profile))})</option>
        </Show>
        <option value="0">Current value</option>
        <option value="60">1-minute average</option>
        <option value="300">5-minute average</option>
        <option value="900">15-minute average</option>
      </FormSelect>
    );
  };

  return (
    <div class="space-y-3">
      <div class="space-y-2">
        <Show
          when={
            isFeatureAvailable('softwareUpdates') &&
            props.packageUpdateMinimum &&
            props.setPackageUpdateMinimum
          }
        >
          <PackageUpdateAlerts
            minimum={props.packageUpdateMinimum?.() ?? 0}
            disabled={!canWritePolicy()}
            onChange={(value) => {
              if (!canWritePolicy()) return;
              props.setPackageUpdateMinimum?.(value);
              props.setHasUnsavedChanges(true);
            }}
            security={props.securityUpdateAlerts?.() ?? false}
            onSecurityChange={(value) => {
              if (!canWritePolicy()) return;
              props.setSecurityUpdateAlerts?.(value);
              props.setHasUnsavedChanges(true);
            }}
          />
        </Show>
        <AlertIntentPolicyPanel
          resources={props.allResources}
          selectionTarget={intentSelectionTarget()}
        />
        {/*
          CPU averaging is tuning, not the page's answer. It stays one line that
          states the effective setting, so the default limits below lead and the
          ten per-platform selects open only for someone changing them.
        */}
        <Show when={props.metricEvaluationWindows && props.setMetricEvaluationWindows}>
          <details class="group rounded-md border border-border bg-surface" data-cpu-averaging>
            <summary class="flex min-h-10 cursor-pointer list-none items-center gap-2 px-3.5 py-2 text-sm focus-visible:outline-solid focus-visible:outline-2 focus-visible:-outline-offset-2 focus-visible:outline-blue-500 [&::-webkit-details-marker]:hidden">
              <ChevronRight
                class="h-4 w-4 shrink-0 text-muted transition-transform group-open:rotate-90"
                aria-hidden="true"
              />
              <span class="shrink-0 font-semibold text-base-content">CPU averaging</span>
              <span
                class="min-w-0 text-xs text-muted sm:truncate sm:text-sm"
                data-cpu-averaging-summary
              >
                {cpuWindowSummary()}
              </span>
            </summary>
            <div class="space-y-3 border-t border-border px-4 py-3">
              <p class="text-sm text-muted">
                Pulse averages CPU over time before applying trigger and recovery thresholds. This
                filters harmless bursts without delaying a sustained incident or splitting its
                timeline.
              </p>
              <div class="grid gap-3 sm:grid-cols-2 xl:grid-cols-3">
                <For each={evaluationProfiles}>
                  {(profile) => evaluationProfileControl(profile)}
                </For>
              </div>
              <p class="text-xs text-muted">
                A rolling rule waits for enough recent, gap-free samples. If history is incomplete,
                Pulse holds the existing incident state instead of firing or resolving on weak data.
              </p>
            </div>
          </details>
        </Show>
      </div>
      <ThresholdsTable
        canWritePolicy={props.canWritePolicy}
        onConfigureResourceIntent={canWritePolicy() ? configureResourceIntent : undefined}
        overrides={props.overrides}
        setOverrides={props.setOverrides}
        rawOverridesConfig={props.rawOverridesConfig}
        setRawOverridesConfig={props.setRawOverridesConfig}
        allGuests={props.allGuests}
        nodes={props.nodes}
        agents={props.agents}
        storage={props.storage}
        containerRuntimes={props.containerRuntimes}
        dockerHosts={props.dockerHosts}
        allResources={props.allResources}
        resourcesLoading={props.resourcesLoading}
        pbsInstances={props.pbsInstances}
        pmgInstances={props.pmgInstances}
        pmgThresholds={props.pmgThresholds}
        setPMGThresholds={props.setPMGThresholds}
        guestDefaults={props.guestDefaults()}
        setGuestDefaults={props.setGuestDefaults}
        guestDisableConnectivity={props.guestDisableConnectivity}
        setGuestDisableConnectivity={props.setGuestDisableConnectivity}
        guestPoweredOffSeverity={props.guestPoweredOffSeverity}
        setGuestPoweredOffSeverity={props.setGuestPoweredOffSeverity}
        nodeDefaults={props.nodeDefaults()}
        pbsDefaults={props.pbsDefaults()}
        kubernetesDefaults={props.kubernetesDefaults()}
        trueNASDefaults={props.trueNASDefaults()}
        trueNASDiskDefaults={props.trueNASDiskDefaults()}
        vmwareDefaults={props.vmwareDefaults()}
        agentDefaults={props.agentDefaults()}
        diskTempByType={props.diskTempByType()}
        setDiskTempByType={props.setDiskTempByType}
        setNodeDefaults={props.setNodeDefaults}
        setPBSDefaults={props.setPBSDefaults}
        setKubernetesDefaults={props.setKubernetesDefaults}
        setTrueNASDefaults={props.setTrueNASDefaults}
        setTrueNASDiskDefaults={props.setTrueNASDiskDefaults}
        setVMwareDefaults={props.setVMwareDefaults}
        setAgentDefaults={props.setAgentDefaults}
        dockerDefaults={props.dockerDefaults()}
        dockerDisableConnectivity={props.dockerDisableConnectivity}
        setDockerDisableConnectivity={props.setDockerDisableConnectivity}
        dockerPoweredOffSeverity={props.dockerPoweredOffSeverity}
        setDockerPoweredOffSeverity={props.setDockerPoweredOffSeverity}
        setDockerDefaults={props.setDockerDefaults}
        dockerMutedContainerHosts={props.dockerMutedContainerHosts}
        setDockerMutedContainerHosts={props.setDockerMutedContainerHosts}
        dockerIgnoredPrefixes={props.dockerIgnoredPrefixes}
        setDockerIgnoredPrefixes={props.setDockerIgnoredPrefixes}
        ignoredGuestPrefixes={props.ignoredGuestPrefixes}
        setIgnoredGuestPrefixes={props.setIgnoredGuestPrefixes}
        vmMemoryAlertsIncludeCache={props.vmMemoryAlertsIncludeCache}
        setVmMemoryAlertsIncludeCache={props.setVmMemoryAlertsIncludeCache}
        guestTagWhitelist={props.guestTagWhitelist}
        setGuestTagWhitelist={props.setGuestTagWhitelist}
        guestTagBlacklist={props.guestTagBlacklist}
        setGuestTagBlacklist={props.setGuestTagBlacklist}
        storageDefault={props.storageDefault}
        setStorageDefault={props.setStorageDefault}
        resetGuestDefaults={props.resetGuestDefaults}
        resetNodeDefaults={props.resetNodeDefaults}
        resetPBSDefaults={props.resetPBSDefaults}
        resetKubernetesDefaults={props.resetKubernetesDefaults}
        resetTrueNASDefaults={props.resetTrueNASDefaults}
        resetTrueNASDiskDefaults={props.resetTrueNASDiskDefaults}
        resetVMwareDefaults={props.resetVMwareDefaults}
        resetAgentDefaults={props.resetAgentDefaults}
        resetDockerDefaults={props.resetDockerDefaults}
        resetDockerIgnoredPrefixes={props.resetDockerIgnoredPrefixes}
        resetStorageDefault={props.resetStorageDefault}
        factoryGuestDefaults={props.factoryGuestDefaults}
        factoryNodeDefaults={props.factoryNodeDefaults}
        factoryPBSDefaults={props.factoryPBSDefaults}
        factoryKubernetesDefaults={props.factoryKubernetesDefaults}
        factoryTrueNASDefaults={props.factoryTrueNASDefaults}
        factoryTrueNASDiskDefaults={props.factoryTrueNASDiskDefaults}
        factoryVMwareDefaults={props.factoryVMwareDefaults}
        factoryAgentDefaults={props.factoryAgentDefaults}
        factoryDockerDefaults={props.factoryDockerDefaults}
        factoryStorageDefault={props.factoryStorageDefault}
        timeThresholds={props.timeThresholds}
        metricTimeThresholds={props.metricTimeThresholds}
        setMetricTimeThresholds={props.setMetricTimeThresholds}
        snapshotDefaults={props.snapshotDefaults}
        setSnapshotDefaults={props.setSnapshotDefaults}
        snapshotFactoryDefaults={props.snapshotFactoryDefaults}
        resetSnapshotDefaults={props.resetSnapshotDefaults}
        backupDefaults={props.backupDefaults}
        setBackupDefaults={props.setBackupDefaults}
        backupFactoryDefaults={props.backupFactoryDefaults}
        resetBackupDefaults={props.resetBackupDefaults}
        setHasUnsavedChanges={props.setHasUnsavedChanges}
        setOpenEdit={props.setOpenEdit}
        activeAlerts={props.activeAlerts}
        removeAlerts={props.removeAlerts}
        disableAllNodes={props.disableAllNodes}
        setDisableAllNodes={props.setDisableAllNodes}
        disableAllGuests={props.disableAllGuests}
        setDisableAllGuests={props.setDisableAllGuests}
        disableAllAgents={props.disableAllAgents}
        setDisableAllAgents={props.setDisableAllAgents}
        disableAllStorage={props.disableAllStorage}
        setDisableAllStorage={props.setDisableAllStorage}
        disableAllPBS={props.disableAllPBS}
        setDisableAllPBS={props.setDisableAllPBS}
        disableAllPMG={props.disableAllPMG}
        setDisableAllPMG={props.setDisableAllPMG}
        disableAllDockerHosts={props.disableAllDockerHosts}
        setDisableAllDockerHosts={props.setDisableAllDockerHosts}
        disableAllDockerServices={props.disableAllDockerServices}
        setDisableAllDockerServices={props.setDisableAllDockerServices}
        disableAllDockerContainers={props.disableAllDockerContainers}
        setDisableAllDockerContainers={props.setDisableAllDockerContainers}
        disableAllKubernetes={props.disableAllKubernetes}
        setDisableAllKubernetes={props.setDisableAllKubernetes}
        disableAllTrueNAS={props.disableAllTrueNAS}
        setDisableAllTrueNAS={props.setDisableAllTrueNAS}
        disableAllVMware={props.disableAllVMware}
        setDisableAllVMware={props.setDisableAllVMware}
        disableAllNodesOffline={props.disableAllNodesOffline}
        setDisableAllNodesOffline={props.setDisableAllNodesOffline}
        disableAllGuestsOffline={props.disableAllGuestsOffline}
        setDisableAllGuestsOffline={props.setDisableAllGuestsOffline}
        disableAllAgentsOffline={props.disableAllAgentsOffline}
        setDisableAllAgentsOffline={props.setDisableAllAgentsOffline}
        disableAllPBSOffline={props.disableAllPBSOffline}
        setDisableAllPBSOffline={props.setDisableAllPBSOffline}
        disableAllPMGOffline={props.disableAllPMGOffline}
        setDisableAllPMGOffline={props.setDisableAllPMGOffline}
        disableAllDockerHostsOffline={props.disableAllDockerHostsOffline}
        setDisableAllDockerHostsOffline={props.setDisableAllDockerHostsOffline}
      />
    </div>
  );
}
