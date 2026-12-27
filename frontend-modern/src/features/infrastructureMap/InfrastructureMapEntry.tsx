import { A, useLocation } from '@solidjs/router';
import type { LucideIcon } from 'lucide-solid';
import LayoutListIcon from 'lucide-solid/icons/layout-list';
import MapIcon from 'lucide-solid/icons/map';
import { Show } from 'solid-js';
import {
  INFRASTRUCTURE_MAP_PATH,
  SOFTWARE_UPDATES_PATH,
  SUMMARY_PATH,
} from '@/routing/resourceLinks';
import { ESTATE_VIEW_PATHS, chosenEstateView } from './estateView';
import { preloadRouteModule } from '@/routing/routePreload';
import { isFeatureAvailable } from '@/utils/featureReleases';

/**
 * The one way into the page about the whole estate. Summary draws the systems as
 * cards or as the map, and this opens the one last chosen. A build without
 * Summary has only the map. On desktop (`lg` and above) it sits at the leftmost position of the
 * primary navigation bar so whole-estate overview leads into individual
 * platforms. On narrower screens (`< lg`, where bottom navigation takes over) it
 * is the first entry in the page switcher, named like every other page.
 */

interface EstatePage {
  /** Where it opens, and every address that is this page. */
  path: () => string;
  paths: readonly string[];
  label: string;
  title: string;
  icon: LucideIcon;
  id: 'summary' | 'infrastructure-map';
}

const MAP: EstatePage = {
  path: () => INFRASTRUCTURE_MAP_PATH,
  paths: [INFRASTRUCTURE_MAP_PATH],
  label: 'Map',
  title: 'Map of everything Pulse monitors',
  icon: MapIcon,
  id: 'infrastructure-map',
};

const SUMMARY: EstatePage = {
  path: () => ESTATE_VIEW_PATHS[chosenEstateView()],
  // Software updates has no tab of its own. Summary leads to it.
  paths: [SUMMARY_PATH, INFRASTRUCTURE_MAP_PATH, SOFTWARE_UPDATES_PATH],
  label: 'Summary',
  title: 'Everything Pulse monitors, and what needs you',
  icon: LayoutListIcon,
  id: 'summary',
};

const entryPage = () => (isFeatureAvailable('summary') ? SUMMARY : MAP);

const warm = (path: string) => void preloadRouteModule(path).catch(() => undefined);

const useCurrent = ({ paths }: EstatePage) => {
  const location = useLocation();
  return () => (paths.includes(location.pathname.replace(/\/+$/, '')) ? 'page' : undefined);
};

const DESKTOP_TAB_BASE_CLASSES =
  'tab relative px-1 xl:px-2 2xl:px-3 py-1.5 text-xs xl:text-sm font-medium flex items-center gap-1 2xl:gap-1.5 rounded-t border border-transparent transition-colors whitespace-nowrap cursor-pointer select-none focus-visible:outline-solid focus-visible:outline-2 focus-visible:-outline-offset-2 focus-visible:outline-blue-500';

function EstateNavTab(props: { page: EstatePage }) {
  // The page a control opens never changes while it is mounted.
  const { path, label, title, icon: Icon, id } = props.page;
  const current = useCurrent(props.page);
  return (
    <A
      href={path()}
      class={`${DESKTOP_TAB_BASE_CLASSES} ${
        current()
          ? 'bg-surface text-blue-600 dark:text-blue-400 border-border border-b border-b-surface shadow-xs font-semibold'
          : 'text-muted hover:text-base-content hover:bg-surface-hover'
      }`}
      aria-current={current()}
      title={title}
      onMouseEnter={() => warm(path())}
      onFocus={() => warm(path())}
      data-testid={`${id}-nav-tab`}
    >
      <Icon class="tab-icon w-4 h-4 shrink-0" aria-hidden="true" />
      <span>{label}</span>
    </A>
  );
}

export const EstateNavEntry = () => (
  <Show when={entryPage()} keyed>
    {(page) => <EstateNavTab page={page} />}
  </Show>
);
/** The same page for the phone's page switcher, which lists it before the systems. */
export const estateSwitcherEntry = () => {
  const { path, paths, label, title, icon, id } = entryPage();
  return { id, label, title, icon, route: path(), paths };
};
