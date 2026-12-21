import { AvailabilityPageSurface } from '@/features/availability/AvailabilityPageSurface';
import { PlatformPageHeading } from '@/features/platformPage/sharedPlatformPage';

export default function AvailabilityPage() {
  return (
    <>
      <PlatformPageHeading title="Availability" />
      <AvailabilityPageSurface />
    </>
  );
}
