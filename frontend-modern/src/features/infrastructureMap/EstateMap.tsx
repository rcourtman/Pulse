import { Show, type Component } from 'solid-js';
import { InfrastructureMapSurface } from './InfrastructureMapSurface';
import { useMapNavigation } from './useMapNavigation';

/**
 * The map with its place in the browser's history: filters, panels and scroll.
 * Inside Summary, `lead` starts the one line of controls above the drawing, and
 * `resting` is what the page counts as off, so both views say the same of it.
 */
export function EstateMap(props: { lead?: Component; resting?: ReadonlySet<string> }) {
  const navigation = useMapNavigation();
  return (
    <Show when={navigation.visit()} keyed>
      {(_visit) => (
        <InfrastructureMapSurface
          navigation={navigation}
          lead={props.lead}
          resting={props.resting}
        />
      )}
    </Show>
  );
}

export default EstateMap;
