import { Show } from 'solid-js';
import { EstateViewTabs, hasEstateViews } from '@/features/infrastructureMap/EstateViewTabs';
import { InfrastructureMapSurface } from '@/features/infrastructureMap/InfrastructureMapSurface';
import { useMapNavigation } from '@/features/infrastructureMap/useMapNavigation';
import { PlatformPageHeading } from '@/features/platformPage/sharedPlatformPage';

export function InfrastructureMap() {
  const navigation = useMapNavigation();
  return (
    <>
      <Show when={hasEstateViews()}>
        <PlatformPageHeading title="Map" />
        <EstateViewTabs active="map" />
      </Show>
      <Show when={navigation.visit()} keyed>
        {(_visit) => <InfrastructureMapSurface navigation={navigation} />}
      </Show>
    </>
  );
}

export default InfrastructureMap;
