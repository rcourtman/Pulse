import { Show, type JSX } from 'solid-js';
import { PlatformSectionTabs } from '@/features/platformPage/sharedPlatformPage';
import { useKioskMode } from '@/hooks/useKioskMode';
import { INFRASTRUCTURE_MAP_PATH, SUMMARY_PATH } from '@/routing/resourceLinks';
import { isFeatureAvailable } from '@/utils/featureReleases';

const VIEWS = [
  { id: 'summary', label: 'Summary', path: SUMMARY_PATH },
  { id: 'map', label: 'Map', path: INFRASTRUCTURE_MAP_PATH },
] as const;

/** False in a build without Summary, where the map keeps its own tab and title. */
export const hasEstateViews = () =>
  isFeatureAvailable('summary') && isFeatureAvailable('infrastructureMap');

/** Summary and the map are two views of the whole estate behind one tab. */
export function EstateViewTabs(props: {
  active: (typeof VIEWS)[number]['id'];
  actions?: JSX.Element;
}) {
  const kioskMode = useKioskMode();
  return (
    <Show when={hasEstateViews() && !kioskMode()}>
      <div class="-mt-1 mb-2 flex items-stretch sm:-mt-3">
        <div class="flex min-w-0 flex-1 flex-col justify-end sm:[&_nav_a]:min-h-8">
          <PlatformSectionTabs tabs={VIEWS} active={props.active} ariaLabel="Summary and Map" />
        </div>
        <div class="flex shrink-0 items-center gap-2 border-b border-border pb-1 sm:pb-0.5">
          {props.actions}
        </div>
      </div>
    </Show>
  );
}
