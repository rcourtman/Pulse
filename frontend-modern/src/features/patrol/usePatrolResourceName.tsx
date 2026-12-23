import { A } from '@solidjs/router';
import { Show, createMemo, type Component } from 'solid-js';
import { buildResourcePagePath } from '@/features/platformNavigation/resourcePagePath';
import { useResources } from '@/hooks/useResources';

/**
 * What a panel shows about the things Patrol looks after: their name, leading to
 * them while they exist, and whether they run Proxmox itself, which Patrol
 * doesn't update. Call it once per panel: `useResources` is too heavy to run for
 * every name.
 */
export function usePatrolResources(): {
  Name: Component<{ id?: string; name: string }>;
  runsProxmox: (id: string) => boolean;
} {
  const { resources } = useResources();
  const byId = createMemo(() => new Map(resources().map((item) => [item.id, item] as const)));
  const runsProxmox = (id: string) => {
    const resource = byId().get(id);
    return Boolean(
      resource?.type === 'agent' && (resource.proxmox || resource.pbs || resource.pmg),
    );
  };
  const Name: Component<{ id?: string; name: string }> = (props) => {
    const href = () => {
      const resource = byId().get(props.id ?? '');
      return resource ? buildResourcePagePath({ id: resource.id, resource }) : null;
    };
    return (
      <Show when={href()} fallback={props.name}>
        {(to) => (
          <A
            href={to()}
            class="text-blue-600 underline-offset-2 hover:underline dark:text-blue-400"
          >
            {props.name}
          </A>
        )}
      </Show>
    );
  };
  return { Name, runsProxmox };
}

export const usePatrolResourceName = () => usePatrolResources().Name;
