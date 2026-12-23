import { A } from '@solidjs/router';
import { Show, createMemo, type Component } from 'solid-js';
import { buildResourcePagePath } from '@/features/platformNavigation/resourcePagePath';
import { useResources } from '@/hooks/useResources';

/**
 * Draws the name of something Patrol looks after, leading to it while it exists.
 * Call it once per panel: `useResources` is too heavy to run for every name.
 */
export function usePatrolResourceName(): Component<{ id?: string; name: string }> {
  const { resources } = useResources();
  const byId = createMemo(() => new Map(resources().map((item) => [item.id, item] as const)));
  return (props) => {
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
}
