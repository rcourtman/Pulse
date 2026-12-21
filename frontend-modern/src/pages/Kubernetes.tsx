import { KubernetesPageSurface } from '@/features/kubernetes/KubernetesPageSurface';
import { PlatformPageHeading } from '@/features/platformPage/sharedPlatformPage';

export function Kubernetes() {
  return (
    <>
      <PlatformPageHeading title="Kubernetes" />
      <KubernetesPageSurface />
    </>
  );
}

export default Kubernetes;
