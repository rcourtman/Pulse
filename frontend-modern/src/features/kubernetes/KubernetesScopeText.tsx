import { Show, type Component } from 'solid-js';
import type { Resource } from '@/types/resource';
import { asTrimmedString } from '@/utils/stringUtils';
import {
  kubernetesClusterLabel,
  kubernetesScopeDisplayLabel,
  kubernetesScopeLabel,
} from './kubernetesPageModel';

/**
 * A Kubernetes scope cell. With one cluster in view it shows the namespace
 * alone (the cluster name would repeat on every row), keeps the full
 * cluster/namespace scope on the title, and gives assistive technology the full
 * scope in place of the shortened text.
 *
 * With several clusters both parts tell rows apart. When a narrow column cannot
 * hold both, the cluster gives way first but keeps its opening letters, so the
 * line reads "Develo…/services" instead of dropping the namespace.
 */
export const KubernetesScopeText: Component<{
  resource: Resource;
  singleCluster: boolean;
}> = (props) => {
  const full = () => kubernetesScopeLabel(props.resource);
  const shown = () => kubernetesScopeDisplayLabel(props.resource, props.singleCluster);
  const namespace = () => asTrimmedString(props.resource.kubernetes?.namespace);
  const cluster = () =>
    !props.singleCluster && namespace() ? kubernetesClusterLabel(props.resource) : '';
  return (
    <span class="flex min-w-0" title={full()} data-kubernetes-scope>
      <Show when={cluster()}>
        <span class={`truncate ${cluster().length > 5 ? 'min-w-[5ch] shrink-[1000]' : 'shrink-0'}`}>
          {cluster()}
        </span>
      </Show>
      <span class="truncate" aria-hidden={shown() !== full() ? 'true' : undefined}>
        {cluster() ? `/${namespace()}` : shown()}
      </span>
      <Show when={shown() !== full()}>
        <span class="sr-only">{full()}</span>
      </Show>
    </span>
  );
};

export default KubernetesScopeText;
