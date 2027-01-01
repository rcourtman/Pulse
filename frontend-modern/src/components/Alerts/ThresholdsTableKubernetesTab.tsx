import Boxes from 'lucide-solid/icons/boxes';
import Network from 'lucide-solid/icons/network';
import Server from 'lucide-solid/icons/server';
import SquareStack from 'lucide-solid/icons/square-stack';
import Tags from 'lucide-solid/icons/tags';

import { ThresholdsTableResourceSection } from './ThresholdsTableResourceSection';
import type { ThresholdsTableSectionProps } from '@/features/alerts/thresholds/thresholdsTableSectionProps';

const KUBERNETES_WORKLOAD_COLUMNS = [
  'CPU %',
  'Memory %',
  'Disk %',
  'Disk R MB/s',
  'Disk W MB/s',
  'Net In MB/s',
  'Net Out MB/s',
];
const KUBERNETES_NODE_COLUMNS = ['CPU %', 'Memory %', 'Disk %'];
const KUBERNETES_EMPTY_MESSAGE = 'No Kubernetes alert targets match the current filters.';

export function ThresholdsTableKubernetesTab(props: ThresholdsTableSectionProps) {
  const defaults = () => props.tableProps.kubernetesDefaults ?? {};
  const toggleDisableAllKubernetes = () =>
    props.tableProps.setDisableAllKubernetes(!props.tableProps.disableAllKubernetes());

  return (
    <>
      <ThresholdsTableResourceSection
        {...props}
        id="kubernetesClusters"
        title="Clusters"
        resources={props.state.kubernetesClustersWithOverrides}
        columns={KUBERNETES_WORKLOAD_COLUMNS}
        icon={<Network class="w-5 h-5" />}
        typeKey="k8s-cluster"
        emptyMessage={KUBERNETES_EMPTY_MESSAGE}
        globalDisableFlag={props.tableProps.disableAllKubernetes}
        onToggleGlobalDisable={toggleDisableAllKubernetes}
        showOfflineAlertsColumn={true}
        globalDisableOfflineFlag={props.tableProps.disableAllKubernetesOffline}
        onToggleGlobalDisableOffline={() =>
          props.tableProps.setDisableAllKubernetesOffline(
            !props.tableProps.disableAllKubernetesOffline(),
          )
        }
        onToggleNodeConnectivity={props.state.toggleNodeConnectivity}
        defaults={defaults()}
        factoryDefaults={props.tableProps.factoryKubernetesDefaults}
        setGlobalDefaults={props.tableProps.setKubernetesDefaults}
      />
      <ThresholdsTableResourceSection
        {...props}
        id="kubernetesNodes"
        title="Nodes"
        resources={props.state.kubernetesNodesWithOverrides}
        columns={KUBERNETES_NODE_COLUMNS}
        icon={<Server class="w-5 h-5" />}
        typeKey="k8s-node"
        emptyMessage={KUBERNETES_EMPTY_MESSAGE}
        globalDisableFlag={props.tableProps.disableAllKubernetes}
        onToggleGlobalDisable={toggleDisableAllKubernetes}
        defaults={defaults()}
        factoryDefaults={props.tableProps.factoryKubernetesDefaults}
        setGlobalDefaults={props.tableProps.setKubernetesDefaults}
      />
      <ThresholdsTableResourceSection
        {...props}
        id="kubernetesNamespaces"
        title="Namespaces"
        resources={props.state.kubernetesNamespacesWithOverrides}
        columns={[]}
        icon={<Tags class="w-5 h-5" />}
        typeKey="k8s-namespace"
        emptyMessage={KUBERNETES_EMPTY_MESSAGE}
        globalDisableFlag={props.tableProps.disableAllKubernetes}
        onToggleGlobalDisable={toggleDisableAllKubernetes}
      />
      <ThresholdsTableResourceSection
        {...props}
        id="kubernetesDeployments"
        title="Deployments"
        resources={props.state.kubernetesDeploymentsWithOverrides}
        columns={KUBERNETES_WORKLOAD_COLUMNS}
        icon={<SquareStack class="w-5 h-5" />}
        typeKey="k8s-deployment"
        emptyMessage={KUBERNETES_EMPTY_MESSAGE}
        globalDisableFlag={props.tableProps.disableAllKubernetes}
        onToggleGlobalDisable={toggleDisableAllKubernetes}
        defaults={defaults()}
        factoryDefaults={props.tableProps.factoryKubernetesDefaults}
        setGlobalDefaults={props.tableProps.setKubernetesDefaults}
      />
      <ThresholdsTableResourceSection
        {...props}
        id="kubernetesPods"
        title="Pods"
        resources={props.state.kubernetesPodsWithOverrides}
        columns={KUBERNETES_WORKLOAD_COLUMNS}
        icon={<Boxes class="w-5 h-5" />}
        typeKey="pod"
        emptyMessage={KUBERNETES_EMPTY_MESSAGE}
        globalDisableFlag={props.tableProps.disableAllKubernetes}
        onToggleGlobalDisable={toggleDisableAllKubernetes}
        defaults={defaults()}
        factoryDefaults={props.tableProps.factoryKubernetesDefaults}
        setGlobalDefaults={props.tableProps.setKubernetesDefaults}
      />
    </>
  );
}
