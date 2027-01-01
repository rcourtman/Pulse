import { createMemo } from 'solid-js';

import { getAlertResourceDisplayLabel } from '@/features/alerts/helpers';
import { buildKubernetesPageModel } from '@/features/kubernetes/kubernetesPageModel';
import { buildTrueNASPageModel } from '@/features/truenas/truenasPageModel';
import { buildVmwarePageModel } from '@/features/vmware/vmwarePageModel';
import type { Resource } from '@/types/resource';

import type { Resource as TableResource } from '../tableTypes';
import type { Override } from '../types';
import type { ThresholdsDataInputs } from '../thresholdsResourceModel';
import { resolveTrueNASDiskTemperatureDefault } from '../trueNASDiskTemperature';
import {
  createOverridesMap,
  findOverrideByCandidates,
  hasThresholdDiff,
  readString,
  uniqueIds,
} from '../thresholdsResourceModel';

type AlertPlatformResourceType =
  | 'kubernetesCluster'
  | 'kubernetesNode'
  | 'kubernetesNamespace'
  | 'kubernetesDeployment'
  | 'kubernetesPod'
  | 'truenasSystem'
  | 'truenasPool'
  | 'truenasDataset'
  | 'truenasDisk'
  | 'vmwareHost'
  | 'vmwareVm'
  | 'vmwareDatastore'
  | 'vmwareNetwork';

const resourceAlertIdCandidates = (resource: Resource): string[] =>
  uniqueIds(
    resource.id,
    ...(resource.canonicalIdentity?.supersededIds ?? []),
    resource.metricsTarget?.resourceId,
    resource.discoveryTarget?.resourceId,
    resource.platformId,
  );

const resourceAlertActionId = (resource: Resource): string =>
  resourceAlertIdCandidates(resource)[0] || resource.id;

const searchResource = (resource: TableResource, search: string): boolean => {
  if (!search) return true;
  return [
    resource.name,
    resource.displayName,
    resource.rawName,
    resource.node,
    resource.instance,
    resource.resourceType,
  ].some((value) => typeof value === 'string' && value.toLowerCase().includes(search));
};

const metricPercent = (
  resource: Resource,
  metric: 'cpu' | 'memory' | 'disk',
): number | undefined => {
  const value = resource[metric]?.current;
  return typeof value === 'number' ? value : undefined;
};

const kubernetesClusterName = (resource: Resource): string =>
  readString(resource.kubernetes?.clusterName) ||
  readString(resource.kubernetes?.context) ||
  readString(resource.kubernetes?.clusterId) ||
  readString(resource.clusterId) ||
  '';

const kubernetesNamespace = (resource: Resource): string =>
  readString(resource.kubernetes?.namespace) || '';

const trueNASSystemName = (resource: Resource): string =>
  readString(resource.truenas?.hostname) || readString(resource.parentName) || '';

const vmwareConnectionName = (resource: Resource): string =>
  readString(resource.vmware?.connectionName) ||
  readString(resource.vmware?.vcenterHost) ||
  'vSphere';

const vmwareNodeName = (resource: Resource): string =>
  readString(resource.vmware?.runtimeHostName) ||
  readString(resource.parentName) ||
  readString(resource.vmware?.clusterName) ||
  readString(resource.vmware?.datacenterName) ||
  readString(resource.vmware?.vcenterHost) ||
  '';

const toTableResource = ({
  resource,
  type,
  resourceType,
  defaults,
  candidates = resourceAlertIdCandidates(resource),
  overridesMap,
  node,
  instance,
}: {
  resource: Resource;
  type: AlertPlatformResourceType;
  resourceType: string;
  defaults: Record<string, number | undefined>;
  candidates?: string[];
  overridesMap: Map<string, Override>;
  node?: string;
  instance?: string;
}): TableResource => {
  const override = findOverrideByCandidates(overridesMap, candidates);
  const hasCustomThresholds = hasThresholdDiff(override, defaults);
  const note = typeof override?.note === 'string' ? override.note : undefined;

  return {
    id: resourceAlertActionId(resource),
    overrideIdCandidates: candidates,
    overrideStorageId: resource.id,
    name: getAlertResourceDisplayLabel(resource),
    displayName: getAlertResourceDisplayLabel(resource),
    rawName: resource.name,
    type,
    resourceType,
    node,
    instance,
    status: resource.status,
    cpu: metricPercent(resource, 'cpu'),
    memory: metricPercent(resource, 'memory'),
    hasOverride:
      hasCustomThresholds ||
      Boolean(override?.disabled) ||
      Boolean(override?.disableConnectivity) ||
      Boolean(note && note.trim()),
    disabled: override?.disabled || false,
    disableConnectivity: override?.disableConnectivity || false,
    thresholds: override?.thresholds || {},
    defaults,
    clusterName: kubernetesClusterName(resource) || undefined,
    note,
  };
};

export function useThresholdsPlatformData(inputs: ThresholdsDataInputs) {
  const { props, editingId, searchTerm } = inputs;

  const allResources = () => props.allResources ?? [];
  const kubernetesDefaults = () => props.kubernetesDefaults ?? {};
  const trueNASDefaults = () => props.trueNASDefaults ?? {};
  const trueNASDiskDefaults = () => props.trueNASDiskDefaults ?? {};
  const vmwareDefaults = () => props.vmwareDefaults ?? {};

  const searchLower = createMemo(() => searchTerm().toLowerCase());
  const overridesMapMemo = createMemo(() => createOverridesMap(props.overrides()));
  const kubernetesModel = createMemo(() => buildKubernetesPageModel(allResources()));
  const trueNASModel = createMemo(() => buildTrueNASPageModel(allResources()));
  const vmwareModel = createMemo(() => buildVmwarePageModel(allResources()));

  const createPlatformList = (
    source: () => Resource[],
    type: AlertPlatformResourceType,
    resourceType: string,
    getDefaults: (resource: Resource) => Record<string, number | undefined>,
    getNode: (resource: Resource) => string,
    getInstance: (resource: Resource) => string,
  ) => {
    const allItems = createMemo<TableResource[]>((prev = []) => {
      if (editingId()) return prev;
      const overridesMap = overridesMapMemo();
      return source().map((resource) =>
        toTableResource({
          resource,
          type,
          resourceType,
          defaults: getDefaults(resource),
          overridesMap,
          node: getNode(resource),
          instance: getInstance(resource),
        }),
      );
    }, []);

    return createMemo<TableResource[]>((prev = []) => {
      if (editingId()) return prev;
      const search = searchLower();
      const items = allItems();
      return search ? items.filter((resource) => searchResource(resource, search)) : items;
    }, []);
  };

  const emptyDefaults = () => ({});
  const trueNASInstance = () => 'TrueNAS';
  const trueNASUsageDefaults = () => ({ usage: trueNASDefaults().usage ?? 85 });
  const vmwareUsageDefaults = () => ({ usage: vmwareDefaults().usage ?? 85 });

  return {
    platformTotals: {
      kubernetesClusters: () => kubernetesModel().clusters.length,
      kubernetesNodes: () => kubernetesModel().nodes.length,
      kubernetesNamespaces: () => kubernetesModel().namespaces.length,
      kubernetesDeployments: () => kubernetesModel().deployments.length,
      kubernetesPods: () => kubernetesModel().pods.length,
      trueNASSystems: () => trueNASModel().systems.length,
      trueNASPools: () => trueNASModel().pools.length,
      trueNASDatasets: () => trueNASModel().datasets.length,
      trueNASDisks: () => trueNASModel().disks.length,
      vmwareHosts: () => vmwareModel().hosts.length,
      vmwareVMs: () => vmwareModel().vms.length,
      vmwareDatastores: () => vmwareModel().datastores.length,
      vmwareNetworks: () => vmwareModel().networks.length,
    },
    kubernetesClustersWithOverrides: createPlatformList(
      () => kubernetesModel().clusters,
      'kubernetesCluster',
      'Kubernetes Cluster',
      kubernetesDefaults,
      kubernetesClusterName,
      kubernetesClusterName,
    ),
    kubernetesNodesWithOverrides: createPlatformList(
      () => kubernetesModel().nodes,
      'kubernetesNode',
      'Kubernetes Node',
      kubernetesDefaults,
      (resource) => readString(resource.kubernetes?.nodeName) || resource.name,
      kubernetesClusterName,
    ),
    kubernetesNamespacesWithOverrides: createPlatformList(
      () => kubernetesModel().namespaces,
      'kubernetesNamespace',
      'Kubernetes Namespace',
      emptyDefaults,
      kubernetesClusterName,
      kubernetesClusterName,
    ),
    kubernetesDeploymentsWithOverrides: createPlatformList(
      () => kubernetesModel().deployments,
      'kubernetesDeployment',
      'Kubernetes Deployment',
      kubernetesDefaults,
      kubernetesNamespace,
      kubernetesClusterName,
    ),
    kubernetesPodsWithOverrides: createPlatformList(
      () => kubernetesModel().pods,
      'kubernetesPod',
      'Kubernetes Pod',
      kubernetesDefaults,
      (resource) => readString(resource.kubernetes?.nodeName) || kubernetesNamespace(resource),
      kubernetesClusterName,
    ),
    trueNASSystemsWithOverrides: createPlatformList(
      () => trueNASModel().systems,
      'truenasSystem',
      'TrueNAS System',
      trueNASDefaults,
      trueNASSystemName,
      trueNASInstance,
    ),
    trueNASPoolsWithOverrides: createPlatformList(
      () => trueNASModel().pools,
      'truenasPool',
      'TrueNAS Pool',
      trueNASUsageDefaults,
      trueNASSystemName,
      trueNASInstance,
    ),
    trueNASDatasetsWithOverrides: createPlatformList(
      () => trueNASModel().datasets,
      'truenasDataset',
      'TrueNAS Dataset',
      trueNASUsageDefaults,
      trueNASSystemName,
      trueNASInstance,
    ),
    trueNASDisksWithOverrides: createPlatformList(
      () => trueNASModel().disks,
      'truenasDisk',
      'TrueNAS Disk',
      // Each disk inherits the trigger saving would apply to it: the
      // TrueNAS-wide value, else its type's disk temperature trigger.
      (resource) => ({
        temperature: resolveTrueNASDiskTemperatureDefault(
          trueNASDiskDefaults().temperature,
          {
            agentDiskTemperature: props.agentDefaults?.diskTemperature,
            diskTempByType: props.diskTempByType ?? {},
          },
          resource.physicalDisk?.diskType,
        ),
      }),
      trueNASSystemName,
      (resource) => readString(resource.physicalDisk?.diskType) || 'TrueNAS',
    ),
    vmwareHostsWithOverrides: createPlatformList(
      () => vmwareModel().hosts,
      'vmwareHost',
      'vSphere Host',
      vmwareDefaults,
      vmwareNodeName,
      vmwareConnectionName,
    ),
    vmwareVMsWithOverrides: createPlatformList(
      () => vmwareModel().vms,
      'vmwareVm',
      'vSphere VM',
      vmwareDefaults,
      vmwareNodeName,
      vmwareConnectionName,
    ),
    vmwareDatastoresWithOverrides: createPlatformList(
      () => vmwareModel().datastores,
      'vmwareDatastore',
      'vSphere Datastore',
      vmwareUsageDefaults,
      vmwareNodeName,
      vmwareConnectionName,
    ),
    vmwareNetworksWithOverrides: createPlatformList(
      () => vmwareModel().networks,
      'vmwareNetwork',
      'vSphere Network',
      emptyDefaults,
      vmwareNodeName,
      vmwareConnectionName,
    ),
  };
}

export { resourceAlertIdCandidates, resourceAlertActionId };
