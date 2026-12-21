import { TrueNASPageSurface } from '@/features/truenas/TrueNASPageSurface';
import { PlatformPageHeading } from '@/features/platformPage/sharedPlatformPage';

export function TrueNAS() {
  return (
    <>
      <PlatformPageHeading title="TrueNAS" />
      <TrueNASPageSurface />
    </>
  );
}

export default TrueNAS;
