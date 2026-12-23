import { PlatformPageHeading } from '@/features/platformPage/sharedPlatformPage';
import { SummarySurface } from '@/features/summary/SummarySurface';

export default function Summary() {
  return (
    <>
      <PlatformPageHeading title="Summary" />
      <SummarySurface />
    </>
  );
}
