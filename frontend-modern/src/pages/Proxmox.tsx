import { ProxmoxPageSurface } from '@/features/proxmox/ProxmoxPageSurface';
import { PlatformPageHeading } from '@/features/platformPage/sharedPlatformPage';

export function Proxmox() {
  return (
    <>
      <PlatformPageHeading title="Proxmox" />
      <ProxmoxPageSurface />
    </>
  );
}

export default Proxmox;
