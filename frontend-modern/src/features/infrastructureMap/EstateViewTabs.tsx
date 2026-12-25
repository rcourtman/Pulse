import { A } from '@solidjs/router';
import LayoutGridIcon from 'lucide-solid/icons/layout-grid';
import MapIcon from 'lucide-solid/icons/map';
import { For, Show } from 'solid-js';
import { useKioskMode } from '@/hooks/useKioskMode';
import { preloadRouteModule } from '@/routing/routePreload';
import { isFeatureAvailable } from '@/utils/featureReleases';
import { ESTATE_VIEW_PATHS, chooseEstateView, type EstateView } from './estateView';

const VIEWS = [
  { id: 'cards', label: 'Cards', icon: LayoutGridIcon },
  { id: 'map', label: 'Map', icon: MapIcon },
] as const;

/** False in a build without Summary, where the map keeps its own tab and title. */
export const hasEstateViews = () =>
  isFeatureAvailable('summary') && isFeatureAvailable('infrastructureMap');

const warm = (view: EstateView) =>
  void preloadRouteModule(ESTATE_VIEW_PATHS[view]).catch(() => undefined);

/**
 * Switches how Summary draws the systems. Each view keeps its own address, so
 * these are links: a bookmark, a new tab and Back all work.
 */
export function EstateViewTabs(props: { active: EstateView }) {
  const kioskMode = useKioskMode();
  return (
    <Show when={hasEstateViews() && !kioskMode()}>
      <nav
        aria-label="Show systems as"
        class="inline-flex shrink-0 rounded-lg border border-border bg-surface-alt p-0.5"
        data-testid="summary-view"
      >
        <For each={VIEWS}>
          {({ id, label, icon: Icon }) => (
            <A
              href={ESTATE_VIEW_PATHS[id]}
              class={`inline-flex min-h-10 items-center gap-1.5 rounded-md px-3 text-[13px] font-medium transition-colors focus-visible:outline-solid focus-visible:outline-2 focus-visible:outline-blue-500 sm:min-h-8 ${
                props.active === id
                  ? 'bg-surface text-blue-700 shadow-xs dark:bg-slate-700 dark:text-blue-200'
                  : 'text-muted hover:text-base-content'
              }`}
              aria-current={props.active === id ? 'page' : undefined}
              onClick={() => chooseEstateView(id)}
              onMouseEnter={() => warm(id)}
              onFocus={() => warm(id)}
            >
              <Icon class="h-4 w-4 shrink-0" aria-hidden="true" />
              {label}
            </A>
          )}
        </For>
      </nav>
    </Show>
  );
}
