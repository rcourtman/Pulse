import { StandalonePageSurface } from '@/features/standalone/StandalonePageSurface';
import { PlatformPageHeading } from '@/features/platformPage/sharedPlatformPage';

export function Standalone() {
  return (
    <>
      <PlatformPageHeading title="Machines" />
      <StandalonePageSurface />
    </>
  );
}

export default Standalone;
