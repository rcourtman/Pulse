import { Show, type Component } from 'solid-js';
import { InfrastructureMapSurface } from './InfrastructureMapSurface';
import { useMapNavigation } from './useMapNavigation';

/**
 * The map with its place in the browser's history: filters, panels and scroll.
 * Inside Summary, `lead` starts the one line of controls above the drawing.
 */
export function EstateMap(props: { lead?: Component }) {
  const navigation = useMapNavigation();
  return (
    <Show when={navigation.visit()} keyed>
      {(_visit) => <InfrastructureMapSurface navigation={navigation} lead={props.lead} />}
    </Show>
  );
}

export default EstateMap;
