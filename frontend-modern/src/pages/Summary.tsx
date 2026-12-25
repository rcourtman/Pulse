import { useLocation } from '@solidjs/router';
import { PlatformPageHeading } from '@/features/platformPage/sharedPlatformPage';
import { SummarySurface } from '@/features/summary/SummarySurface';
import { INFRASTRUCTURE_MAP_PATH } from '@/routing/resourceLinks';

/** One page at two addresses, so what needs you stays put while the systems change shape. */
export default function Summary() {
  const location = useLocation();
  const onMap = () => location.pathname.replace(/\/+$/, '') === INFRASTRUCTURE_MAP_PATH;
  return (
    <>
      <PlatformPageHeading title={onMap() ? 'Map' : 'Summary'} />
      <SummarySurface view={onMap() ? 'map' : 'cards'} />
    </>
  );
}
