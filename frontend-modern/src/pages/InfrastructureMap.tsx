import { Show } from 'solid-js';
import { InfrastructureMapSurface } from '@/features/infrastructureMap/InfrastructureMapSurface';
import { useMapNavigation } from '@/features/infrastructureMap/useMapNavigation';

export function InfrastructureMap() {
  const navigation = useMapNavigation();
  return (
    <Show when={navigation.visit()} keyed>
      {(_visit) => <InfrastructureMapSurface navigation={navigation} />}
    </Show>
  );
}

export default InfrastructureMap;
