import {
  kubernetesNodePressureLabel,
  mapKubernetesAutoscalerStatus,
  mapKubernetesDaemonSetStatus,
  mapKubernetesDeploymentStatus,
  mapKubernetesJobStatus,
  mapKubernetesPodStatus,
} from '@/features/kubernetes/kubernetesPageModel';
import type { Resource } from '@/types/resource';

const KUBERNETES_STATUS: Partial<
  Record<Resource['type'], (resource: Resource) => { variant: string; label: string }>
> = {
  pod: mapKubernetesPodStatus,
  'k8s-deployment': mapKubernetesDeploymentStatus,
  'k8s-replicaset': mapKubernetesDeploymentStatus,
  'k8s-statefulset': mapKubernetesDeploymentStatus,
  'k8s-daemonset': mapKubernetesDaemonSetStatus,
  'k8s-job': mapKubernetesJobStatus,
  'k8s-horizontal-pod-autoscaler': mapKubernetesAutoscalerStatus,
};

/** True when the server marks a resource without a word on why. */
export const isPlainlyDegraded = (resource: Resource | undefined): boolean => {
  const reasons = resource?.health?.reasons ?? [];
  return reasons.length > 0 && reasons.every((reason) => reason.code === 'degraded');
};

/**
 * What "degraded" means for this resource, in the words its own page uses, or
 * undefined when nothing it reports says more.
 */
export const describeDegraded = (resource: Resource): string | undefined => {
  const kubernetes = KUBERNETES_STATUS[resource.type]?.(resource);
  if (kubernetes) {
    return kubernetes.variant === 'warning' || kubernetes.variant === 'danger'
      ? kubernetes.label
      : undefined;
  }
  const pressure = resource.type === 'k8s-node' ? kubernetesNodePressureLabel(resource) : '';
  if (pressure) return pressure;
  if (resource.type === 'k8s-node' && resource.kubernetes?.unschedulable) {
    return 'Takes no new pods';
  }
  const state = resource.virtualMachine?.runtimeState?.trim();
  if (state && !/^running$/i.test(state)) return state.charAt(0).toUpperCase() + state.slice(1);
  const { locations, aggregateState } = resource.availability ?? {};
  if (aggregateState === 'degraded' && locations && locations.length > 1) {
    const answered = locations.filter((location) => location.available === true).length;
    return `Answers from ${answered} of ${locations.length} places`;
  }
  return undefined;
};
