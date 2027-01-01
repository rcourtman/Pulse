import { isRowOfflineDisabled } from '@/components/Alerts/alertResourceTableModel';
import { matchesAlertIdentifier } from '@/features/alerts/identity';

import type {
  OfflineState,
  Override,
  OverrideType,
  ThresholdsTableProps,
} from '@/features/alerts/thresholds/types';
import type { Resource as TableResource } from '@/features/alerts/thresholds/tableTypes';
import type { RawOverrideConfig } from '@/types/alerts';
import { upsertOverride } from '@/features/alerts/thresholds/thresholdsOverrideMutationModel';
import {
  buildSharedHostDockerSiblings,
  findOverrideForResource,
  findRawOverrideConfigForResource,
  getOverridePersistenceIdentity,
  isolateSharedHostDockerLegacyOverrides,
  stripOverrideCandidates,
  stripRawOverrideCandidates,
} from '@/features/alerts/thresholds/guestThresholdOverrideMutationModel';

interface ThresholdsAvailabilityMutationResources {
  nodesWithOverrides: () => TableResource[];
  agentsWithOverrides: () => TableResource[];
  agentDisksWithOverrides: () => TableResource[];
  agentSensorsWithOverrides?: () => TableResource[];
  agentGPUsWithOverrides?: () => TableResource[];
  guestDisksWithOverrides?: () => TableResource[];
  dockerHostsWithOverrides: () => TableResource[];
  guestsFlat: () => TableResource[];
  dockerContainersFlat: () => TableResource[];
  pbsServersWithOverrides: () => TableResource[];
  pmgServersWithOverrides?: () => TableResource[];
  storageWithOverrides: () => TableResource[];
  kubernetesClustersWithOverrides?: () => TableResource[];
  kubernetesNodesWithOverrides?: () => TableResource[];
  kubernetesNamespacesWithOverrides?: () => TableResource[];
  kubernetesDeploymentsWithOverrides?: () => TableResource[];
  kubernetesPodsWithOverrides?: () => TableResource[];
  trueNASSystemsWithOverrides?: () => TableResource[];
  trueNASPoolsWithOverrides?: () => TableResource[];
  trueNASDatasetsWithOverrides?: () => TableResource[];
  trueNASDisksWithOverrides?: () => TableResource[];
  vmwareHostsWithOverrides?: () => TableResource[];
  vmwareVMsWithOverrides?: () => TableResource[];
  vmwareDatastoresWithOverrides?: () => TableResource[];
  vmwareNetworksWithOverrides?: () => TableResource[];
}

interface ThresholdsAvailabilityMutationProps {
  props: ThresholdsTableProps;
  resources: ThresholdsAvailabilityMutationResources;
}

export function useThresholdsAvailabilityMutations({
  props,
  resources,
}: ThresholdsAvailabilityMutationProps) {
  const guestLikeResources = () => [...resources.guestsFlat(), ...resources.dockerContainersFlat()];
  const optionalResources = (accessor?: () => TableResource[]): TableResource[] =>
    accessor?.() ?? [];

  // Changes only the switches passed in, where undefined means inherit. The
  // rest of the saved override (thresholds, backup and snapshot settings, the
  // other switches, the note) stays as it is, and an override with nothing
  // left in it is removed.
  const applyAvailability = (
    resource: TableResource,
    changes: Pick<RawOverrideConfig, 'disabled' | 'disableConnectivity' | 'poweredOffSeverity'>,
  ) => {
    const visibleSiblings =
      resource.type === 'dockerHost'
        ? resources.agentsWithOverrides()
        : resource.type === 'agent'
          ? resources.dockerHostsWithOverrides()
          : [];
    const isolated = isolateSharedHostDockerLegacyOverrides(
      props.overrides(),
      props.rawOverridesConfig(),
      resource,
      buildSharedHostDockerSiblings(resource, visibleSiblings, props),
    );
    const { storageId } = getOverridePersistenceIdentity(resource);
    const rawOverride = Object.fromEntries(
      Object.entries({
        ...(resource.disabled ? { disabled: true } : {}),
        ...findRawOverrideConfigForResource(isolated.rawOverridesConfig, resource),
        ...changes,
      }).filter(([, value]) => value !== undefined),
    ) as RawOverrideConfig;
    const existingOverride = findOverrideForResource(isolated.overrides, resource);
    const nextOverrides = stripOverrideCandidates(isolated.overrides, resource);
    const nextRawConfig = stripRawOverrideCandidates(isolated.rawOverridesConfig, resource);

    if (Object.keys(rawOverride).length === 0) {
      props.setOverrides(nextOverrides);
    } else {
      nextRawConfig[storageId] = rawOverride;
      const override: Override = {
        ...existingOverride,
        id: storageId,
        name: resource.name,
        type: resource.type as OverrideType,
        resourceType: resource.resourceType,
        vmid: resource.vmid,
        node: resource.node,
        instance: resource.instance,
        disabled: rawOverride.disabled ?? false,
        disableConnectivity: rawOverride.disableConnectivity ?? false,
        poweredOffSeverity: rawOverride.poweredOffSeverity,
        thresholds: existingOverride?.thresholds ?? {},
      };
      props.setOverrides(upsertOverride(nextOverrides, override));
    }
    props.setRawOverridesConfig(nextRawConfig);
    props.setHasUnsavedChanges(true);
  };

  const clearDockerHostConnectivityAlerts = (resourceId: string) => {
    if (!props.removeAlerts) return;

    const bareId = resourceId.startsWith('docker:')
      ? resourceId.slice('docker:'.length)
      : resourceId;
    const offlineId = `docker-host-offline-${bareId}`;
    const resourceKey = `docker:${bareId}`;
    props.removeAlerts(
      (alert) => matchesAlertIdentifier(alert, offlineId) || alert.resourceId === resourceKey,
    );
  };

  const toggleDisabled = (resourceId: string, forceState?: boolean) => {
    const resource = [
      ...guestLikeResources(),
      ...resources.storageWithOverrides(),
      ...resources.nodesWithOverrides(),
      ...resources.pbsServersWithOverrides(),
      ...optionalResources(resources.pmgServersWithOverrides),
      ...resources.agentsWithOverrides(),
      ...resources.agentDisksWithOverrides(),
      ...optionalResources(resources.agentSensorsWithOverrides),
      ...optionalResources(resources.agentGPUsWithOverrides),
      ...optionalResources(resources.guestDisksWithOverrides),
      ...optionalResources(resources.kubernetesClustersWithOverrides),
      ...optionalResources(resources.kubernetesNodesWithOverrides),
      ...optionalResources(resources.kubernetesNamespacesWithOverrides),
      ...optionalResources(resources.kubernetesDeploymentsWithOverrides),
      ...optionalResources(resources.kubernetesPodsWithOverrides),
      ...optionalResources(resources.trueNASSystemsWithOverrides),
      ...optionalResources(resources.trueNASPoolsWithOverrides),
      ...optionalResources(resources.trueNASDatasetsWithOverrides),
      ...optionalResources(resources.trueNASDisksWithOverrides),
      ...optionalResources(resources.vmwareHostsWithOverrides),
      ...optionalResources(resources.vmwareVMsWithOverrides),
      ...optionalResources(resources.vmwareDatastoresWithOverrides),
      ...optionalResources(resources.vmwareNetworksWithOverrides),
    ].find((entry) => entry.id === resourceId);

    if (
      !resource ||
      (resource.type !== 'guest' &&
        resource.type !== 'storage' &&
        resource.type !== 'pbs' &&
        resource.type !== 'pmg' &&
        resource.type !== 'dockerContainer' &&
        resource.type !== 'agent' &&
        resource.type !== 'agentDisk' &&
        resource.type !== 'agentSensor' &&
        resource.type !== 'agentGPU' &&
        resource.type !== 'guestDisk' &&
        resource.type !== 'kubernetesCluster' &&
        resource.type !== 'kubernetesNode' &&
        resource.type !== 'kubernetesNamespace' &&
        resource.type !== 'kubernetesDeployment' &&
        resource.type !== 'kubernetesPod' &&
        resource.type !== 'truenasSystem' &&
        resource.type !== 'truenasPool' &&
        resource.type !== 'truenasDataset' &&
        resource.type !== 'truenasDisk' &&
        resource.type !== 'vmwareHost' &&
        resource.type !== 'vmwareVm' &&
        resource.type !== 'vmwareDatastore' &&
        resource.type !== 'vmwareNetwork')
    ) {
      return;
    }

    const newDisabledState = forceState ?? !resource.disabled;
    // An empty Machine row is meaningful over a disabled linked node.
    applyAvailability(resource, {
      disabled: newDisabledState || (resource.linkedNodeDisabled ? false : undefined),
    });

    if (newDisabledState && props.removeAlerts) {
      if (resource.type === 'guest') {
        props.removeAlerts(
          (alert) => alert.resourceId === resourceId && alert.type === 'powered-off',
        );
      } else if (resource.type === 'guestDisk') {
        props.removeAlerts((alert) => alert.resourceId === resourceId && alert.type === 'disk');
      } else if (resource.type === 'pbs') {
        const offlineId = `pbs-offline-${resourceId}`;
        props.removeAlerts(
          (alert) =>
            alert.resourceId === resourceId &&
            (matchesAlertIdentifier(alert, offlineId) || alert.type === 'offline'),
        );
      } else if (resource.type === 'dockerContainer') {
        // Active docker alerts are keyed by the runtime container ID, which
        // may differ from the stable row id; match any known candidate.
        const alertResourceIds = resource.overrideIdCandidates?.length
          ? resource.overrideIdCandidates
          : [resourceId];
        props.removeAlerts(
          (alert) =>
            alertResourceIds.includes(alert.resourceId) &&
            (alert.type === 'docker-container-state' || alert.type === 'docker-container-health'),
        );
      }
    }
  };

  const toggleNodeConnectivity = (resourceId: string, forceState?: boolean) => {
    const resource = [
      ...resources.nodesWithOverrides(),
      ...resources.pbsServersWithOverrides(),
      ...optionalResources(resources.pmgServersWithOverrides),
      ...resources.guestsFlat(),
      ...resources.agentsWithOverrides(),
      ...resources.dockerHostsWithOverrides(),
    ].find((entry) => entry.id === resourceId);

    if (
      !resource ||
      (resource.type !== 'agent' &&
        resource.type !== 'pbs' &&
        resource.type !== 'pmg' &&
        resource.type !== 'guest' &&
        resource.type !== 'dockerHost')
    ) {
      return;
    }

    const mute = forceState ?? !isRowOfflineDisabled(resource);
    applyAvailability(resource, {
      disableConnectivity: mute || (resource.linkedNodeOfflineDisabled ? false : undefined),
    });

    if (resource.type === 'dockerHost') {
      clearDockerHostConnectivityAlerts(resourceId);
    }
  };

  const setOfflineState = (resourceId: string, state: OfflineState) => {
    const resource = guestLikeResources().find((entry) => entry.id === resourceId);
    if (!resource) return;

    const isDockerContainer = resource.type === 'dockerContainer';
    const defaultDisabled = isDockerContainer
      ? props.dockerDisableConnectivity()
      : props.guestDisableConnectivity();
    const defaultSeverity = isDockerContainer
      ? props.dockerPoweredOffSeverity()
      : props.guestPoweredOffSeverity();

    const newDisableConnectivity = state === 'off';
    // A row turned back on from its own Off keeps the chosen level as its own.
    const wasOff = findOverrideForResource(props.overrides(), resource)?.disableConnectivity;
    const matchesDefault = newDisableConnectivity
      ? defaultDisabled
      : !defaultDisabled && state === defaultSeverity && !wasOff;

    applyAvailability(resource, {
      disableConnectivity: matchesDefault
        ? undefined
        : newDisableConnectivity || (defaultDisabled ? false : undefined),
      poweredOffSeverity: matchesDefault || state === 'off' ? undefined : state,
    });

    if (props.removeAlerts && newDisableConnectivity) {
      if (resource.type === 'guest') {
        props.removeAlerts(
          (alert) => alert.resourceId === resourceId && alert.type === 'powered-off',
        );
      } else if (resource.type === 'dockerContainer') {
        const alertResourceIds = resource.overrideIdCandidates?.length
          ? resource.overrideIdCandidates
          : [resourceId];
        props.removeAlerts(
          (alert) =>
            alertResourceIds.includes(alert.resourceId) &&
            (alert.type === 'docker-container-state' || alert.type === 'docker-container-health'),
        );
      }
    }
  };

  return {
    setOfflineState,
    toggleDisabled,
    toggleNodeConnectivity,
  } as const;
}
