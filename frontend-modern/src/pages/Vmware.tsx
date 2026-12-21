import { VmwarePageSurface } from '@/features/vmware/VmwarePageSurface';
import { PlatformPageHeading } from '@/features/platformPage/sharedPlatformPage';

export function Vmware() {
  return (
    <>
      <PlatformPageHeading title="vSphere" />
      <VmwarePageSurface />
    </>
  );
}

export default Vmware;
