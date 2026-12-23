import { A } from '@solidjs/router';
import { Show, type Component } from 'solid-js';
import { buildResourcePagePath } from '@/features/platformNavigation/resourcePagePath';
import { useResources } from '@/hooks/useResources';

/** The name of something Patrol looks after, leading to it while it exists. */
export const PatrolResourceName: Component<{ id?: string; name: string }> = (props) => {
  const { resources } = useResources();
  const href = () => {
    const resource = props.id && resources().find((item) => item.id === props.id);
    return resource ? buildResourcePagePath({ id: resource.id, resource }) : null;
  };
  return (
    <Show when={href()} fallback={props.name}>
      {(to) => (
        <A href={to()} class="text-blue-600 underline-offset-2 hover:underline dark:text-blue-400">
          {props.name}
        </A>
      )}
    </Show>
  );
};
