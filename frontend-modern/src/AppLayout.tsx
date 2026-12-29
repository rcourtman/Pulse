import {
  ErrorBoundary,
  For,
  Show,
  Suspense,
  createEffect,
  createMemo,
  createSignal,
  lazy,
  onCleanup,
} from 'solid-js';
import type { Component, JSX } from 'solid-js';
import { A, useLocation, useNavigate } from '@solidjs/router';
import ArrowLeftIcon from 'lucide-solid/icons/arrow-left';
import BellIcon from 'lucide-solid/icons/bell';
import LoaderCircleIcon from 'lucide-solid/icons/loader-circle';
import SettingsIcon from 'lucide-solid/icons/settings';
import Maximize2Icon from 'lucide-solid/icons/maximize-2';
import Minimize2Icon from 'lucide-solid/icons/minimize-2';
import { getPlatformIcon } from '@/features/platformPage/platformIcon';
import {
  MobileNavBar,
  type MobileNavBarPrimaryTab as PrimaryTab,
  type MobileNavBarUtilityTab as UtilityTab,
} from '@/components/shared/MobileNavBar';
import {
  getMobileNavTabAriaDescription,
  getMobileNavTabAriaLabel,
  type MobileNavBarIcon,
} from '@/components/shared/mobileNavBarModel';
import {
  createStableTabList,
  primaryNavTabEquals,
  utilityNavTabEquals,
} from '@/components/shared/stableNavTabs';
import {
  buildPrimaryPlatformNavigationVisibility,
  primaryPlatformNavigationIsVisible,
  selectFirstVisiblePrimaryPlatformNavigationId,
  type PlatformNavigationVisibility,
  type PrimaryPlatformNavId,
} from '@/features/platformNavigation/platformNavigationModel';
import { OrgSwitcher } from '@/components/OrgSwitcher';
import { ConnectionStatusNotice } from '@/components/ConnectionStatusNotice';
import { FittedTabBar } from '@/components/shared/FittedTabBar';
import { openWhatsNewDialog } from '@/components/WhatsNewCard';
import { normalizeReleaseVersion } from '@/components/updateVersion';
import { isReleaseVersion } from '@/components/updateVersion';
import { PulseBrandMark } from '@/components/Brand/PulseBrandMark';
import { DecorativePatrolIcon } from '@/components/Brand/PulsePatrolLogo';
import { MONITORING_READ_SCOPE, SETTINGS_READ_SCOPE } from '@/constants/apiScopes';
import type { Organization } from '@/api/orgs';
import type { VersionInfo } from '@/api/updates';
import type { Alert, State } from '@/types/api';
import { useKioskMode } from '@/hooks/useKioskMode';
import { getCloudPortalUrl, isHostedModeEnabled } from '@/stores/license';
import { layoutStore } from '@/utils/layout';
import { logger } from '@/utils/logger';
import { getActiveTabForPath } from '@/routing/navigation';
import { preloadRouteModule } from '@/routing/routePreload';
import {
  AVAILABILITY_PATH,
  DOCKER_PATH,
  INFRASTRUCTURE_MAP_PATH,
  START_PATH,
  SUMMARY_PATH,
  KUBERNETES_PATH,
  PROXMOX_PATH,
  STANDALONE_PATH,
  TRUENAS_PATH,
  VMWARE_PATH,
  buildAvailabilityPath,
  buildDockerPath,
  buildKubernetesPath,
  buildProxmoxPath,
  buildStandalonePath,
  buildTrueNASPath,
  buildVmwarePath,
  isStandaloneVmsRoute,
} from '@/routing/resourceLinks';
import { getKioskModePreference, setKioskMode } from '@/utils/url';
import { updateStore } from '@/stores/updates';
import { countPatrolNeedsYou, showsPatrolTab } from '@/features/patrol/patrolPresence';
import { patrolRoundsStore } from '@/stores/patrolRounds';
import { summaryListsNeeds } from '@/stores/patrolAvailability';
import { getActionApprovalBadgePresentation } from '@/features/actions/actionPresentation';
import { actionInboxStore } from '@/stores/actionInbox';
import { claimShellTitleOwnership, pageTitle } from '@/stores/pageTitle';
import { isPro } from '@/stores/licenseCommercial';
import { SettingsAPI } from '@/api/settings';
import {
  awaitingFirstSystem,
  runtimeBranding,
  updateRuntimeDisplayFromResponse,
} from '@/stores/systemSettings';
import { presentationPolicyHidesUpgradePrompts } from '@/stores/sessionPresentationPolicy';
import type { AppConnectionStatus, OrganizationListIssue } from '@/useAppRuntimeState';
import { buildInfrastructureWorkspacePath } from '@/components/Settings/infrastructureWorkspaceModel';
import {
  EstateNavEntry,
  estateSwitcherEntry,
} from '@/features/infrastructureMap/InfrastructureMapEntry';
import {
  FIRST_SYSTEM_SWITCHER_ENTRY,
  FirstSystemNavEntry,
} from '@/features/firstSystem/FirstSystemNavEntry';
import { startsWithFirstSystem } from '@/features/firstSystem/firstSystem';
import {
  offersExtras,
  pageWaitsToBeAdded,
  pageWasAdded,
} from '@/features/firstSystem/optionalPages';
import { PreviewTag } from '@/components/FeatureRelease';
import { isFeatureAvailable } from '@/utils/featureReleases';

// Few installs have an extra to offer, so the rest never download this.
const NextAddition = lazy(() =>
  import('@/features/firstSystem/NextAddition').then((m) => ({ default: m.NextAddition })),
);

const ROOT_PROXMOX_PATH = buildProxmoxPath();
const ROOT_DOCKER_PATH = buildDockerPath();
const ROOT_KUBERNETES_PATH = buildKubernetesPath();
const ROOT_TRUENAS_PATH = buildTrueNASPath();
const ROOT_VMWARE_PATH = buildVmwarePath();
const ROOT_STANDALONE_PATH = buildStandalonePath();
const ROOT_AVAILABILITY_PATH = buildAvailabilityPath();
const ROOT_INFRASTRUCTURE_SETTINGS_PATH = buildInfrastructureWorkspacePath();
const ROOT_ALERTS_PATH = '/alerts';
const PRIMARY_ROUTE_PREFIX_BY_ID: Record<PrimaryPlatformNavId, string> = {
  proxmox: PROXMOX_PATH,
  docker: DOCKER_PATH,
  kubernetes: KUBERNETES_PATH,
  truenas: TRUENAS_PATH,
  vmware: VMWARE_PATH,
  standalone: STANDALONE_PATH,
  availability: AVAILABILITY_PATH,
};
type PrimaryRouteMemory = Partial<Record<PrimaryPlatformNavId, string>>;
let primaryRouteMemory: PrimaryRouteMemory = {};

function resolveStandaloneSubTabTitle(pathname: string): string {
  const normalized = pathname.replace(/\/+$/, '');
  if (normalized === buildStandalonePath('availability')) return 'Availability checks';
  return 'Machines';
}

const isHeldStandaloneVmsRoute = (route: string) =>
  isStandaloneVmsRoute(route) && !isFeatureAvailable('standaloneVms');

const isLegacyStandaloneAvailabilityRoute = (route: string) =>
  route.split(/[?#]/, 1)[0]?.replace(/\/+$/, '') === buildStandalonePath('availability');

function routeBelongsToPrimaryTab(route: string, tabId: PrimaryPlatformNavId): boolean {
  // A guessed or retired address must not become the remembered Machines entry point.
  if (
    tabId === 'standalone' &&
    (isHeldStandaloneVmsRoute(route) || isLegacyStandaloneAvailabilityRoute(route))
  ) {
    return false;
  }
  const prefix = PRIMARY_ROUTE_PREFIX_BY_ID[tabId];
  const pathname = route.split(/[?#]/, 1)[0]?.replace(/\/+$/, '') || '/';
  return pathname === prefix || pathname.startsWith(`${prefix}/`);
}

function isPrimaryPlatformNavId(tabId: string | null | undefined): tabId is PrimaryPlatformNavId {
  return Boolean(tabId && tabId in PRIMARY_ROUTE_PREFIX_BY_ID);
}

function currentPrimaryRoute(pathname: string, search: string, hash: string): string {
  return `${pathname}${search}${hash}`;
}

function resolvePrimaryNavigationRoute(tab: PrimaryTab, routeMemory: PrimaryRouteMemory): string {
  if (!tab.enabled) {
    return tab.settingsRoute;
  }
  const remembered = routeMemory[tab.id as PrimaryPlatformNavId];
  if (remembered && routeBelongsToPrimaryTab(remembered, tab.id as PrimaryPlatformNavId)) {
    return remembered;
  }
  return tab.route;
}

export function resetPrimaryNavigationRouteMemory() {
  primaryRouteMemory = {};
}

/**
 * Whether this session is allowed to reach settings surfaces.
 *
 * Session/cookie auth carries no token scopes, so an absent or empty scope list
 * means "unrestricted". A scoped API token needs the wildcard or settings:read.
 * Kiosk tokens are minted with monitoring:read only, so they fail this check and
 * must never be handed a settings tab, a settings route, or a banner that links
 * into settings (#1650).
 */
export function sessionHasSettingsAccess(scopes: string[] | undefined): boolean {
  if (!scopes || scopes.length === 0) return true;
  return scopes.includes('*') || scopes.includes(SETTINGS_READ_SCOPE);
}
const NAV_TAB_ICON_CLASS = 'w-3.5 h-3.5 xl:w-4 xl:h-4 shrink-0';

const makeDecorativePlatformIcon = (
  key: Parameters<typeof getPlatformIcon>[0],
): MobileNavBarIcon => {
  const BaseIcon = getPlatformIcon(key) as Component<{ class?: string; title?: string }>;
  return (props) => <BaseIcon class={props.class} title="" />;
};

const PRIMARY_TAB_ICONS: Record<PrimaryPlatformNavId, MobileNavBarIcon> = {
  proxmox: makeDecorativePlatformIcon('proxmox'),
  docker: makeDecorativePlatformIcon('docker'),
  kubernetes: makeDecorativePlatformIcon('kubernetes'),
  truenas: makeDecorativePlatformIcon('truenas'),
  vmware: getPlatformIcon('vmware'),
  standalone: getPlatformIcon('standalone'),
  availability: getPlatformIcon('availability'),
};

interface AppLayoutProps {
  connectionStatus: () => AppConnectionStatus;
  lastUpdateText: () => string;
  versionInfo: () => VersionInfo | null;
  hasAuth: () => boolean;
  needsAuth: () => boolean;
  proxyAuthInfo: () => { username?: string; logoutURL?: string } | null;
  handleLogout: () => void;
  isLoggingOut?: () => boolean;
  state: () => State;
  platformVisibility?: () => PlatformNavigationVisibility;
  tokenScopes: () => string[] | undefined;
  organizations: () => Organization[];
  activeOrgID: () => string;
  orgsLoading: () => boolean;
  organizationListIssue: () => OrganizationListIssue | null;
  onRetryOrganizationList: () => void;
  showOrgSwitcher: () => boolean;
  onSwitchOrg: (orgID: string) => void;
  children?: JSX.Element;
}

export function ConnectionStatusBadge(props: {
  connectionStatus: () => AppConnectionStatus;
  class?: string;
}) {
  const status = () => props.connectionStatus();
  const showSpinner = () =>
    status().kind === 'sync-reconnecting' || status().kind === 'reconnecting';
  const showLabelByDefault = () => status().tone !== 'healthy';
  // A phone header has no room for the wording. Showing it wrapped the header
  // onto a second row, so the page jumped when the state changed and a tap
  // could land on the row below. Phones keep the dot at one size in every
  // state; ConnectionStatusNotice explains a lasting problem in the page.
  const containerClass = () => {
    if (status().tone === 'healthy') {
      return 'connected bg-green-200 dark:bg-green-900 text-green-900 dark:text-green-100 min-w-6 h-6 sm:group-hover:px-3';
    }
    if (status().tone === 'warning') {
      return 'degraded bg-amber-200 dark:bg-amber-900 text-amber-900 dark:text-amber-100 py-1 px-2';
    }
    if (status().kind === 'reconnecting') {
      return 'reconnecting bg-yellow-200 dark:bg-yellow-900 text-yellow-900 dark:text-yellow-100 py-1 px-2';
    }
    return 'disconnected bg-surface-hover text-base-content py-1 px-2';
  };
  const indicatorClass = () => {
    if (status().tone === 'healthy') {
      return 'bg-green-600 dark:bg-green-400';
    }
    if (status().tone === 'warning') {
      return 'bg-amber-600 dark:bg-amber-300';
    }
    return 'bg-slate-600';
  };

  return (
    <div
      class={`group status text-xs rounded-full flex items-center justify-center transition-all duration-500 ease-in-out max-sm:h-6 max-sm:w-6 max-sm:p-0 ${containerClass()} ${props.class ?? ''}`}
      title={status().detail}
      role="status"
      aria-label={status().detail}
    >
      <Show when={showSpinner()}>
        <svg class="animate-spin h-3 w-3 shrink-0" fill="none" viewBox="0 0 24 24">
          <circle
            class="opacity-25"
            cx="12"
            cy="12"
            r="10"
            stroke="currentColor"
            stroke-width="4"
          />
          <path
            class="opacity-75"
            fill="currentColor"
            d="M4 12a8 8 0 018-8V0C5.373 0 0 5.373 0 12h4zm2 5.291A7.962 7.962 0 014 12H0c0 3.042 1.135 5.824 3 7.938l3-2.647z"
          />
        </svg>
      </Show>
      <Show when={!showSpinner()}>
        <span class={`h-2.5 w-2.5 rounded-full shrink-0 ${indicatorClass()}`} />
      </Show>
      <span
        class={`whitespace-nowrap overflow-hidden transition-all duration-500 ${
          showLabelByDefault()
            ? 'max-w-0 opacity-0 sm:ml-2 sm:max-w-[170px] sm:opacity-100'
            : 'max-w-0 opacity-0 sm:group-hover:ml-2 sm:group-hover:mr-1 sm:group-hover:max-w-[120px] sm:group-hover:opacity-100'
        }`}
      >
        {status().label}
      </span>
    </div>
  );
}

export function AppLayout(props: AppLayoutProps) {
  const navigate = useNavigate();
  const location = useLocation();
  const kioskMode = useKioskMode();
  const brandMotionActive = createMemo(() => props.connectionStatus().tone === 'healthy');
  const customBrandLogo = createMemo(() =>
    runtimeBranding().enabled ? runtimeBranding().logoDataUrl : '',
  );
  const customBrandName = createMemo(() =>
    runtimeBranding().enabled ? runtimeBranding().displayName.trim() : '',
  );
  const browserBrandName = createMemo(() => customBrandName() || 'Pulse');
  const getNavigationActiveTab = () =>
    isHeldStandaloneVmsRoute(location.pathname) ? null : getActiveTabForPath(location.pathname);

  // With one workspace there is no useful picker to give up space. On phones,
  // let its full name share the height of the account controls and user name.
  const compactWorkspaceHeader = () =>
    props.hasAuth() &&
    !props.needsAuth() &&
    props.showOrgSwitcher() &&
    props.organizations().length === 1 &&
    !props.organizationListIssue() &&
    Boolean(props.proxyAuthInfo()?.username);

  const hasHeaderLeftSlot = () => isHostedModeEnabled() && Boolean(getCloudPortalUrl());

  // Until there is a system, only the way to add one and what needs somebody show.
  const firstSystemOnly = createMemo(() => startsWithFirstSystem(props.state().resources) === true);

  // Extras are offered where the systems are, one at a time, and never on a wall display.
  // An effect decides, because it waits until the home page has finished redirecting.
  // Mounted any earlier, the offer can miss the build's answer and never show.
  const [offersNextAddition, setOffersNextAddition] = createSignal(false);
  createEffect(() => {
    const onSystemsPage = isPrimaryPlatformNavId(getNavigationActiveTab());
    const extras = offersExtras();
    setOffersNextAddition(onSystemsPage && extras && !kioskMode() && !firstSystemOnly());
  });
  const showsEstate = () =>
    !firstSystemOnly() &&
    (isFeatureAvailable('summary') || isFeatureAvailable('infrastructureMap')) &&
    !pageWaitsToBeAdded('summary');

  // The server ends the wait when it is next asked, so ask once a system has reported.
  createEffect(() => {
    if (!awaitingFirstSystem() || (props.state().resources ?? []).length === 0) return;
    void SettingsAPI.getRuntimeDisplay()
      .then(updateRuntimeDisplayFromResponse)
      .catch((error) => logger.debug('Could not end the wait for a first system', error));
  });

  const [headerVisible, setHeaderVisible] = createSignal(true);
  const [primaryRouteMemoryVersion, setPrimaryRouteMemoryVersion] = createSignal(0);
  let headerEl: HTMLElement | undefined;
  let headerHideTimeout: ReturnType<typeof setTimeout> | undefined;

  const clearHeaderHideTimeout = () => {
    if (headerHideTimeout !== undefined) {
      clearTimeout(headerHideTimeout);
      headerHideTimeout = undefined;
    }
  };

  const showHeader = () => {
    clearHeaderHideTimeout();
    setHeaderVisible(true);
  };

  const scheduleHideHeader = (delayMs: number) => {
    clearHeaderHideTimeout();
    headerHideTimeout = setTimeout(() => {
      setHeaderVisible(false);
      headerHideTimeout = undefined;
    }, delayMs);
  };

  createEffect(() => {
    const scopes = props.tokenScopes();
    if (scopes && scopes.length === 1 && scopes[0] === MONITORING_READ_SCOPE) {
      const preference = getKioskModePreference();
      if (preference === null) {
        setKioskMode(true);
      }
    }
  });

  // Reflect the open page (or active section) in the browser tab title with the brand name.
  const tabTitleByActive: Record<NonNullable<ReturnType<typeof getActiveTabForPath>>, string> = {
    proxmox: 'Proxmox',
    docker: 'Docker',
    kubernetes: 'Kubernetes',
    truenas: 'TrueNAS',
    vmware: 'vSphere',
    standalone: 'Machines',
    availability: 'Availability',
    alerts: 'Alerts',
    ai: 'Patrol',
    settings: 'Settings',
  };
  onCleanup(claimShellTitleOwnership());

  createEffect(() => {
    const active = getNavigationActiveTab();
    const path = location.pathname.replace(/\/+$/, '');
    const section = active
      ? active === 'standalone'
        ? resolveStandaloneSubTabTitle(location.pathname)
        : tabTitleByActive[active]
      : path === INFRASTRUCTURE_MAP_PATH &&
          (isFeatureAvailable('infrastructureMap') || isFeatureAvailable('summary'))
        ? 'Map'
        : path === SUMMARY_PATH && isFeatureAvailable('summary')
          ? 'Summary'
          : path === START_PATH && isFeatureAvailable('simpleStart')
            ? 'Get started'
            : '';
    const title = pageTitle() || section;
    document.title = title ? `${title} · ${browserBrandName()}` : browserBrandName();
  });

  const toggleKioskMode = () => {
    setKioskMode(!kioskMode());
  };

  // Scope-limited sessions (kiosk API tokens) have no way back into the full
  // shell, so kiosk is not theirs to leave. Sessions that can reach settings
  // chose kiosk themselves and keep the escape hatch.
  const hasSettingsAccess = createMemo(() => sessionHasSettingsAccess(props.tokenScopes()));

  const platformNavigationVisibility = createMemo(
    () =>
      props.platformVisibility?.() ??
      buildPrimaryPlatformNavigationVisibility(props.state().resources || []),
  );
  const primaryInfrastructureRouteById: Record<PrimaryPlatformNavId, string> = {
    proxmox: ROOT_PROXMOX_PATH,
    docker: ROOT_DOCKER_PATH,
    kubernetes: ROOT_KUBERNETES_PATH,
    truenas: ROOT_TRUENAS_PATH,
    vmware: ROOT_VMWARE_PATH,
    standalone: ROOT_STANDALONE_PATH,
    availability: ROOT_AVAILABILITY_PATH,
  };
  const primaryWorkspacePath = createMemo(() => {
    const navId = selectFirstVisiblePrimaryPlatformNavigationId(platformNavigationVisibility());
    return navId ? primaryInfrastructureRouteById[navId] : ROOT_ALERTS_PATH;
  });

  createEffect(() => {
    const activeTab = getNavigationActiveTab();
    if (!isPrimaryPlatformNavId(activeTab)) return;
    const route = currentPrimaryRoute(location.pathname, location.search, location.hash);
    if (!routeBelongsToPrimaryTab(route, activeTab)) return;
    if (primaryRouteMemory[activeTab] === route) return;
    primaryRouteMemory = { ...primaryRouteMemory, [activeTab]: route };
    setPrimaryRouteMemoryVersion((version) => version + 1);
  });

  createEffect(() => {
    if (kioskMode()) {
      setHeaderVisible(true);
      scheduleHideHeader(1500);
    } else {
      clearHeaderHideTimeout();
      setHeaderVisible(true);
    }
  });

  createEffect(() => {
    if (!kioskMode()) return;

    const onKeyDown = (event: KeyboardEvent) => {
      if (event.key !== 'Escape') return;
      if (!hasSettingsAccess()) {
        // A kiosk-token session cannot exit kiosk: setKioskMode(false) is sticky
        // for the rest of the session and would strand the display on chrome it
        // has no authority to use. Give it the same temporary header peek the
        // hover and touch affordances give instead.
        showHeader();
        scheduleHideHeader(3000);
        return;
      }
      toggleKioskMode();
    };
    window.addEventListener('keydown', onKeyDown);
    onCleanup(() => window.removeEventListener('keydown', onKeyDown));
  });

  createEffect(() => {
    // Kiosk hides the navigation, but the redirect is not a kiosk decoration:
    // a session whose token cannot read settings must stay off these routes
    // whether or not kiosk is currently on (#1650).
    if (!kioskMode() && hasSettingsAccess()) return;
    const normalizedPath = location.pathname.replace(/\/+$/, '') || '/';
    const blockedPrefixes = ['/settings', '/patrol'];
    const isBlocked = blockedPrefixes.some(
      (prefix) => normalizedPath === prefix || normalizedPath.startsWith(prefix + '/'),
    );

    const isAlertsPath = normalizedPath === '/alerts' || normalizedPath.startsWith('/alerts/');
    const isAlertConfigTab =
      isAlertsPath &&
      normalizedPath !== '/alerts' &&
      normalizedPath !== '/alerts/overview' &&
      normalizedPath !== '/alerts/history' &&
      !normalizedPath.startsWith('/alerts/overview/') &&
      !normalizedPath.startsWith('/alerts/history/');

    const targetPath = primaryWorkspacePath();
    if ((isBlocked || isAlertConfigTab) && normalizedPath !== targetPath) {
      navigate(targetPath, { replace: true });
    }
  });

  createEffect(() => {
    if (!kioskMode()) return;

    const onPointerDown = (event: PointerEvent) => {
      if (event.pointerType !== 'touch') return;
      if (event.clientY > 60) return;
      showHeader();
      scheduleHideHeader(3000);
    };

    window.addEventListener('pointerdown', onPointerDown, { passive: true, capture: true });
    onCleanup(() => window.removeEventListener('pointerdown', onPointerDown, true));

    if (typeof (window as { PointerEvent?: unknown }).PointerEvent === 'undefined') {
      const onTouchStart = (event: TouchEvent) => {
        const touch = event.touches?.[0];
        if (!touch || touch.clientY > 60) return;
        showHeader();
        scheduleHideHeader(3000);
      };
      window.addEventListener('touchstart', onTouchStart, { passive: true, capture: true });
      onCleanup(() => window.removeEventListener('touchstart', onTouchStart, true));
    }
  });

  onCleanup(() => {
    clearHeaderHideTimeout();
  });

  const getActiveTabDesktop = getNavigationActiveTab;
  const actionApprovalBadge = createMemo(() =>
    getActionApprovalBadgePresentation(actionInboxStore.pendingActionCount),
  );
  // What needs somebody in Patrol, until Summary lists it. Alerts are counted on
  // the Alerts tab.
  patrolRoundsStore.use();
  const patrolFindingCount = createMemo(() => (summaryListsNeeds() ? 0 : countPatrolNeedsYou()));
  const patrolFindingCountLabel = createMemo(() => {
    const count = patrolFindingCount();
    if (count <= 0) return undefined;
    return `${count} ${count === 1 ? 'thing needs' : 'things need'} you in Patrol`;
  });

  // Platform/runtime nav is resource-admitted. A platform or runtime lens only
  // appears when the support manifest says the surface is supported and the
  // current resource snapshot proves that surface is actually present.
  const primaryTabsSource = createMemo<PrimaryTab[]>(() => {
    const visible = platformNavigationVisibility();
    const isVisible = (id: PrimaryTab['id']) =>
      primaryPlatformNavigationIsVisible(visible, id as PrimaryPlatformNavId);
    const allPrimaryTabs: PrimaryTab[] = [
      {
        id: 'proxmox',
        label: 'Proxmox',
        route: ROOT_PROXMOX_PATH,
        settingsRoute: ROOT_INFRASTRUCTURE_SETTINGS_PATH,
        tooltip: 'Proxmox VE, Backup Server, Mail Gateway, storage, backups, and guests',
        enabled: isVisible('proxmox'),
        live: isVisible('proxmox'),
        icon: PRIMARY_TAB_ICONS.proxmox,
        alwaysShow: false,
      },
      {
        id: 'docker',
        label: 'Docker',
        route: ROOT_DOCKER_PATH,
        settingsRoute: ROOT_INFRASTRUCTURE_SETTINGS_PATH,
        tooltip: 'Docker / Podman runtime lens: hosts, containers, and Swarm services',
        enabled: isVisible('docker'),
        live: isVisible('docker'),
        icon: PRIMARY_TAB_ICONS.docker,
        alwaysShow: false,
      },
      {
        id: 'kubernetes',
        label: 'Kubernetes',
        route: ROOT_KUBERNETES_PATH,
        settingsRoute: ROOT_INFRASTRUCTURE_SETTINGS_PATH,
        tooltip: 'Kubernetes clusters, nodes, pods, deployments, and services',
        enabled: isVisible('kubernetes'),
        live: isVisible('kubernetes'),
        icon: PRIMARY_TAB_ICONS.kubernetes,
        alwaysShow: false,
      },
      {
        id: 'truenas',
        label: 'TrueNAS',
        route: ROOT_TRUENAS_PATH,
        settingsRoute: ROOT_INFRASTRUCTURE_SETTINGS_PATH,
        tooltip: 'TrueNAS hosts, storage, and apps',
        enabled: isVisible('truenas'),
        live: isVisible('truenas'),
        icon: PRIMARY_TAB_ICONS.truenas,
        alwaysShow: false,
      },
      {
        id: 'vmware',
        label: 'vSphere',
        route: ROOT_VMWARE_PATH,
        settingsRoute: ROOT_INFRASTRUCTURE_SETTINGS_PATH,
        tooltip: 'VMware vSphere hosts, virtual machines, datastores, and networks',
        enabled: isVisible('vmware'),
        live: isVisible('vmware'),
        icon: PRIMARY_TAB_ICONS.vmware,
        alwaysShow: false,
      },
      {
        id: 'standalone',
        label: 'Machines',
        route: ROOT_STANDALONE_PATH,
        settingsRoute: ROOT_INFRASTRUCTURE_SETTINGS_PATH,
        tooltip: 'Pulse Agent machines and standalone virtual machines',
        enabled: isVisible('standalone'),
        live: isVisible('standalone'),
        icon: PRIMARY_TAB_ICONS.standalone,
        alwaysShow: false,
      },
      {
        id: 'availability',
        label: 'Availability',
        route: ROOT_AVAILABILITY_PATH,
        settingsRoute: ROOT_INFRASTRUCTURE_SETTINGS_PATH,
        tooltip: 'Website, service, device, and TLS certificate checks',
        enabled: isVisible('availability'),
        live: isVisible('availability'),
        icon: PRIMARY_TAB_ICONS.availability,
        alwaysShow: false,
      },
    ];

    return allPrimaryTabs.filter((tab) => tab.alwaysShow || tab.enabled);
  });

  // Both tab memos rebuild their arrays from live store reads (activeAlerts is
  // replaced wholesale on every websocket state message), so without identity
  // stabilization every reference-keyed <For> consumer recreates all nav
  // buttons each tick — dropping taps that land mid-rebuild.
  const primaryTabs = createStableTabList(primaryTabsSource, primaryNavTabEquals);

  // Phones have no tab bar, so the page about everything leads the page switcher.
  const leadingMobileEntry = () => {
    if (firstSystemOnly()) return FIRST_SYSTEM_SWITCHER_ENTRY;
    return showsEstate() ? estateSwitcherEntry() : undefined;
  };
  const mobilePrimaryTabs = createStableTabList(
    createMemo<PrimaryTab[]>(() => {
      const entry = leadingMobileEntry();
      if (!entry) return primaryTabs();
      const { id, label, route, title, icon } = entry;
      return [
        {
          id,
          label,
          route,
          settingsRoute: route,
          tooltip: title,
          enabled: true,
          live: true,
          icon,
          alwaysShow: true,
        },
        ...primaryTabs(),
      ];
    }),
    primaryNavTabEquals,
  );
  const getActiveTabMobile = () => {
    const entry = leadingMobileEntry();
    return entry?.paths.includes(location.pathname.replace(/\/+$/, ''))
      ? entry.id
      : getNavigationActiveTab();
  };

  const utilityTabsSource = createMemo<UtilityTab[]>(() => {
    const allAlerts = props.state().activeAlerts || [];
    const breakdown = allAlerts.reduce(
      (accumulator, alert: Alert) => {
        if (alert?.acknowledged) return accumulator;
        const level = String(alert?.level || '').toLowerCase();
        if (level === 'critical') {
          accumulator.critical += 1;
        } else {
          accumulator.warning += 1;
        }
        return accumulator;
      },
      { warning: 0, critical: 0 },
    );
    const activeAlertCount = breakdown.warning + breakdown.critical;

    const tabs: UtilityTab[] = [
      {
        id: 'alerts',
        label: 'Alerts',
        route: '/alerts',
        tooltip: 'Review active alerts, actions and alert rules',
        badge: null,
        count: activeAlertCount,
        breakdown,
        approvals: actionApprovalBadge() ?? undefined,
        icon: BellIcon,
      },
      // Without AI, and with nothing asked of it, Patrol needs no tab (#905). The
      // route itself stays reachable for links and the settings handoff.
      // A new install leaves it out until somebody adds it or it has found something.
      ...(hasSettingsAccess() &&
      (pageWaitsToBeAdded('patrol')
        ? patrolFindingCount() > 0
        : showsPatrolTab() || pageWasAdded('patrol'))
        ? [
            {
              id: 'ai' as const,
              label: 'Patrol',
              route: '/patrol',
              tooltip: 'See what Patrol looks after and what needs you',
              badge: null,
              count: patrolFindingCount() || undefined,
              countLabel: patrolFindingCountLabel(),
              breakdown: undefined,
              icon: DecorativePatrolIcon,
            },
          ]
        : []),
    ];

    if (hasSettingsAccess()) {
      tabs.push({
        id: 'settings',
        label: 'Settings',
        route: '/settings',
        tooltip: 'Configure Pulse preferences and integrations',
        badge: updateStore.isUpdateVisible() ? 'update' : null,
        count: undefined,
        breakdown: undefined,
        icon: SettingsIcon,
      });
    }

    return firstSystemOnly()
      ? tabs.filter((tab) => tab.id === 'settings' || Boolean(tab.count) || Boolean(tab.approvals))
      : tabs;
  });

  const utilityTabs = createStableTabList(utilityTabsSource, utilityNavTabEquals);

  const warmNavigationTarget = (route: string) => {
    void preloadRouteModule(route).catch((error) => {
      logger.warn('Failed to warm navigation target', {
        route,
        error: error instanceof Error ? error.message : String(error),
      });
    });
  };

  const handlePrimaryClick = (tab: PrimaryTab) => {
    const targetRoute = resolvePrimaryNavigationRoute(tab, primaryRouteMemory);
    warmNavigationTarget(targetRoute);
    navigate(targetRoute);
  };

  const handleUtilityClick = (tab: UtilityTab) => {
    warmNavigationTarget(tab.route);
    navigate(tab.route);
  };

  const getPrimaryTargetRoute = (tab: PrimaryTab) => {
    // Route memory lives across AppLayout remounts. Track local writes with a
    // signal so link hrefs update as users move within a platform, including
    // for native middle-click and context-menu navigation.
    void primaryRouteMemoryVersion();
    return resolvePrimaryNavigationRoute(tab, primaryRouteMemory);
  };

  const renderPrimaryNavigationTab = (tab: PrimaryTab) => {
    const isActive = () => getActiveTabDesktop() === tab.id;
    const needsSetup = () => !tab.enabled;
    const targetRoute = () => getPrimaryTargetRoute(tab);
    const Icon = tab.icon;
    const baseClasses =
      'tab relative px-1 xl:px-2 2xl:px-3 py-1.5 text-xs xl:text-sm font-medium flex items-center gap-1 2xl:gap-1.5 rounded-t border border-transparent transition-colors whitespace-nowrap cursor-pointer select-none focus-visible:outline-solid focus-visible:outline-2 focus-visible:-outline-offset-2 focus-visible:outline-blue-500';

    const className = () => {
      if (isActive()) {
        return `${baseClasses} bg-surface text-blue-600 dark:text-blue-400 border-border border-b border-b-surface shadow-xs font-semibold`;
      }
      if (needsSetup()) {
        return `${baseClasses} text-muted opacity-70 hover:bg-surface-hover`;
      }
      return `${baseClasses} text-muted hover:text-base-content hover:bg-surface-hover`;
    };

    const title = () =>
      needsSetup() ? `${tab.label} is not configured yet. Click to open settings.` : tab.tooltip;

    return (
      <A
        href={targetRoute()}
        class={className()}
        aria-label={tab.label}
        aria-current={isActive() ? 'page' : undefined}
        onMouseEnter={() => warmNavigationTarget(targetRoute())}
        onFocus={() => warmNavigationTarget(targetRoute())}
        title={title()}
      >
        <span aria-hidden="true" class="tab-icon inline-flex items-center justify-center">
          <Icon class={NAV_TAB_ICON_CLASS} />
        </span>
        <span class="inline-flex items-center gap-1">
          <span>{tab.label}</span>
          <Show when={tab.badge}>
            <span class="px-1.5 py-0.5 text-[10px] font-semibold uppercase tracking-wide text-muted bg-surface-hover rounded-sm">
              {tab.badge}
            </span>
          </Show>
        </span>
      </A>
    );
  };

  return (
    <div
      class={`pulse-shell ${layoutStore.isFullWidth() || kioskMode() ? 'pulse-shell--full-width' : ''} ${!kioskMode() ? 'pb-safe-or-14 lg:pb-0' : ''}`}
    >
      {/* The skip-to-content link renders in App ahead of the global
          banners; #main below is its target. */}
      <Show when={kioskMode()}>
        <div
          class="fixed top-0 left-0 right-0 z-40 h-4 bg-transparent"
          aria-hidden="true"
          onMouseEnter={() => {
            if (!kioskMode()) return;
            showHeader();
          }}
          onMouseLeave={() => {
            if (!kioskMode()) return;
            scheduleHideHeader(500);
          }}
        />
      </Show>
      <header
        class={`header mb-1 flex flex-wrap items-center gap-1 sm:flex-nowrap sm:mb-3 sm:gap-2 ${
          kioskMode()
            ? 'fixed top-0 left-0 right-0 z-50 justify-end bg-surface shadow-xs'
            : 'justify-between sm:grid sm:grid-cols-[1fr_auto_1fr] sm:items-center sm:gap-0'
        }`}
        style={
          kioskMode()
            ? {
                transform: headerVisible() ? 'translateY(0)' : 'translateY(-100%)',
                opacity: headerVisible() ? 1 : 0,
                transition: `transform ${headerVisible() ? 200 : 300}ms ease, opacity ${headerVisible() ? 200 : 300}ms ease`,
                'pointer-events': headerVisible() ? 'auto' : 'none',
              }
            : undefined
        }
        ref={(element) => {
          headerEl = element;
        }}
        onMouseEnter={() => {
          if (!kioskMode()) return;
          showHeader();
        }}
        onMouseLeave={() => {
          if (!kioskMode()) return;
          scheduleHideHeader(500);
        }}
        onFocusIn={() => {
          if (!kioskMode()) return;
          showHeader();
        }}
        onFocusOut={(event) => {
          if (!kioskMode()) return;
          const next = event.relatedTarget as Node | null;
          if (next && headerEl?.contains(next)) return;
          scheduleHideHeader(500);
        }}
      >
        <Show when={!kioskMode()}>
          <div
            data-testid="header-left-slot"
            class={`${hasHeaderLeftSlot() ? 'flex' : 'hidden sm:flex'} items-center gap-2 sm:col-start-1 sm:col-end-2 sm:justify-self-start`}
          >
            <Show when={isHostedModeEnabled() && getCloudPortalUrl()}>
              {(portalUrl) => (
                <a
                  href={portalUrl()}
                  class="inline-flex min-h-7 items-center gap-1.5 rounded-md border border-border bg-surface px-2.5 py-1 text-xs font-medium text-muted transition-colors hover:bg-surface-hover hover:text-base-content focus-visible:outline-solid focus-visible:outline-2 focus-visible:outline-offset-2 focus-visible:outline-blue-500"
                  title="Return to Pulse Account portal"
                >
                  <ArrowLeftIcon class="h-3.5 w-3.5 shrink-0" aria-hidden="true" />
                  <span>Portal</span>
                </a>
              )}
            </Show>
            {/* The slot stays so the brand mark remains centered across viewports. */}
          </div>
          <div class="flex items-center gap-1.5 sm:col-start-2 sm:col-end-3 sm:flex-initial sm:justify-self-center sm:gap-2">
            <div
              class={`pulse-brand-lockup flex items-center gap-1.5 sm:gap-2 ${!customBrandLogo() && brandMotionActive() ? 'animate-pulse-brand' : ''}`}
              data-testid="pulse-brand-lockup"
            >
              <Show when={customBrandLogo()} fallback={<PulseBrandMark class="h-5 w-5" />}>
                {(logoDataUrl) => (
                  <img
                    src={logoDataUrl()}
                    alt={customBrandName() ? `${customBrandName()} logo` : 'Custom logo'}
                    class="max-h-8 max-w-48 object-contain"
                    data-testid="custom-brand-logo"
                  />
                )}
              </Show>
              <Show when={customBrandName() || !customBrandLogo()}>
                <span class="pulse-brand-wordmark text-base font-medium text-base-content sm:text-lg">
                  {customBrandName() || 'Pulse'}
                </span>
              </Show>
              <Show when={props.versionInfo()?.channel === 'rc'}>
                <PreviewTag />
              </Show>
            </div>
          </div>
        </Show>
        <div
          class={`header-controls flex max-w-full flex-wrap items-center gap-1 sm:flex-nowrap sm:gap-2 ${kioskMode() ? '' : 'justify-end sm:col-start-3 sm:col-end-4 sm:w-auto sm:justify-end sm:justify-self-end'}`}
          classList={{
            'max-sm:grid max-sm:grid-cols-[minmax(0,1fr)_auto_auto_auto]': compactWorkspaceHeader(),
          }}
        >
          <Show when={props.hasAuth() && !props.needsAuth()}>
            <div
              class="flex min-w-0 items-center gap-1 sm:gap-2"
              classList={{ 'max-sm:contents': compactWorkspaceHeader() }}
            >
              <Show when={props.showOrgSwitcher()}>
                <OrgSwitcher
                  class={compactWorkspaceHeader() ? 'max-sm:col-start-1 max-sm:row-span-2' : ''}
                  orgs={props.organizations()}
                  selectedOrgId={props.activeOrgID()}
                  loading={props.orgsLoading()}
                  listIssue={props.organizationListIssue()}
                  onRetry={props.onRetryOrganizationList}
                  onChange={props.onSwitchOrg}
                />
              </Show>
              <button
                type="button"
                onClick={toggleKioskMode}
                class={`group relative flex h-9 w-9 shrink-0 items-center justify-center rounded-full text-xs transition focus-visible:outline-solid focus-visible:outline-2 focus-visible:outline-offset-2 focus-visible:outline-blue-500 sm:h-10 sm:w-10 ${
                  kioskMode()
                    ? 'bg-blue-100 text-blue-700 hover:bg-blue-200 dark:bg-blue-900/25 dark:text-blue-300 dark:hover:bg-blue-800'
                    : 'bg-surface-hover text-base-content hover:bg-border'
                }`}
                classList={{
                  'max-sm:col-start-2 max-sm:row-start-1': compactWorkspaceHeader(),
                  // Kiosk is for a wall display. A phone needs the room and the
                  // navigation, so it only gets the way out.
                  'max-sm:hidden': !kioskMode(),
                }}
                title={
                  kioskMode()
                    ? 'Exit kiosk mode (show navigation)'
                    : 'Enter kiosk mode (hide navigation)'
                }
                aria-label={kioskMode() ? 'Exit kiosk mode' : 'Enter kiosk mode'}
                aria-pressed={kioskMode()}
              >
                <Show when={kioskMode()} fallback={<Maximize2Icon class="h-4 w-4 shrink-0" />}>
                  <Minimize2Icon class="h-4 w-4 shrink-0" />
                </Show>
              </button>
              <Show when={props.proxyAuthInfo()?.username}>
                <span
                  class="min-w-0 px-2 py-1 text-xs text-muted [overflow-wrap:anywhere]"
                  classList={{
                    'max-sm:col-span-3 max-sm:col-start-2 max-sm:row-start-2 max-sm:px-0 max-sm:py-0 max-sm:text-right':
                      compactWorkspaceHeader(),
                  }}
                >
                  {props.proxyAuthInfo()?.username}
                </span>
              </Show>
              <button
                type="button"
                onClick={props.handleLogout}
                disabled={props.isLoggingOut?.()}
                aria-busy={props.isLoggingOut?.() || undefined}
                class="group relative flex h-9 w-9 shrink-0 items-center justify-center rounded-full bg-surface-hover text-xs text-base-content transition hover:bg-border focus-visible:outline-solid focus-visible:outline-2 focus-visible:outline-offset-2 focus-visible:outline-blue-500 disabled:cursor-wait disabled:opacity-60 sm:h-10 sm:w-10"
                classList={{ 'max-sm:col-start-3 max-sm:row-start-1': compactWorkspaceHeader() }}
                title={props.isLoggingOut?.() ? 'Signing out…' : 'Logout'}
                aria-label={props.isLoggingOut?.() ? 'Signing out…' : 'Logout'}
              >
                <Show
                  when={props.isLoggingOut?.()}
                  fallback={
                    <svg
                      class="h-4 w-4 shrink-0"
                      fill="none"
                      viewBox="0 0 24 24"
                      stroke="currentColor"
                      stroke-width="2"
                      aria-hidden="true"
                    >
                      <path
                        stroke-linecap="round"
                        stroke-linejoin="round"
                        d="M17 16l4-4m0 0l-4-4m4 4H7m6 4v1a3 3 0 01-3 3H6a3 3 0 01-3-3V7a3 3 0 013-3h4a3 3 0 013 3v1"
                      />
                    </svg>
                  }
                >
                  <LoaderCircleIcon class="h-4 w-4 animate-spin" aria-hidden="true" />
                </Show>
              </button>
            </div>
          </Show>
          <ConnectionStatusBadge
            connectionStatus={props.connectionStatus}
            class={`shrink-0 ${compactWorkspaceHeader() ? 'max-sm:col-start-4 max-sm:row-start-1' : ''}`}
          />
        </div>
      </header>

      <ConnectionStatusNotice
        connectionStatus={props.connectionStatus}
        lastUpdateText={props.lastUpdateText}
        class="mb-1 sm:mb-2"
      />

      <Show when={!kioskMode()}>
        <FittedTabBar
          class="mb-2 hidden lg:flex"
          label="Primary navigation"
          contents={() => [
            isFeatureAvailable('summary'),
            isFeatureAvailable('infrastructureMap'),
            firstSystemOnly(),
            showsEstate(),
            primaryTabs(),
            utilityTabs(),
            getActiveTabDesktop(),
          ]}
        >
          <Show when={firstSystemOnly()}>
            <FirstSystemNavEntry />
          </Show>
          <Show when={showsEstate()}>
            <div class="flex items-end gap-0.5 xl:gap-1" role="group" aria-label="Overview">
              <EstateNavEntry />
            </div>
            <Show when={primaryTabs().length > 0}>
              <span
                aria-hidden="true"
                data-testid="infrastructure-map-nav-divider"
                class="mb-1.5 h-4 w-px shrink-0 bg-border/80 xl:mx-0.5"
              />
            </Show>
          </Show>
          <div class="flex items-end gap-0.5 xl:gap-1" role="group" aria-label="Infrastructure">
            <For each={primaryTabs()}>{renderPrimaryNavigationTab}</For>
          </div>
          <div class="flex items-end gap-0.5 xl:gap-1 ml-auto" role="group" aria-label="System">
            <div class="flex items-end gap-0.5 xl:gap-1 pl-1 xl:pl-4">
              <For each={utilityTabs()}>
                {(tab) => {
                  const isActive = () => getActiveTabDesktop() === tab.id;
                  const Icon = tab.icon;
                  const baseClasses =
                    'tab relative px-1 xl:px-2 2xl:px-3 py-1.5 text-xs xl:text-sm font-medium flex items-center gap-1 2xl:gap-1.5 rounded-t border border-transparent transition-colors whitespace-nowrap cursor-pointer select-none focus-visible:outline-solid focus-visible:outline-2 focus-visible:-outline-offset-2 focus-visible:outline-blue-500';

                  const className = () => {
                    if (isActive()) {
                      return `${baseClasses} bg-surface text-blue-600 dark:text-blue-400 border-border border-b border-b-surface shadow-xs font-semibold`;
                    }
                    return `${baseClasses} text-muted hover:text-base-content hover:bg-surface-hover`;
                  };

                  return (
                    <A
                      href={tab.route}
                      class={className()}
                      aria-label={getMobileNavTabAriaLabel(tab)}
                      aria-description={getMobileNavTabAriaDescription(tab)}
                      aria-current={isActive() ? 'page' : undefined}
                      onMouseEnter={() => warmNavigationTarget(tab.route)}
                      onFocus={() => warmNavigationTarget(tab.route)}
                      title={tab.tooltip}
                    >
                      <span
                        aria-hidden="true"
                        class="tab-icon inline-flex items-center justify-center"
                      >
                        <Icon class={NAV_TAB_ICON_CLASS} />
                      </span>
                      <span class="flex items-center gap-1">
                        <span>{tab.label}</span>{' '}
                        {(() => {
                          const total = tab.count ?? 0;
                          if (total <= 0 && !tab.approvals) {
                            return null;
                          }
                          if (tab.id === 'alerts') {
                            return (
                              <span class="inline-flex items-center gap-1">
                                {tab.breakdown && tab.breakdown.critical > 0 && (
                                  <span class="inline-flex items-center justify-center min-w-[18px] h-[18px] px-1 text-[10px] font-bold text-white bg-red-600 rounded-full">
                                    {tab.breakdown.critical}{' '}
                                  </span>
                                )}
                                {tab.breakdown && tab.breakdown.warning > 0 && (
                                  <span class="inline-flex items-center justify-center min-w-[18px] h-[18px] px-1 text-[10px] font-semibold text-amber-800 dark:text-slate-900 bg-amber-200 dark:bg-amber-400 rounded-full">
                                    {tab.breakdown.warning}{' '}
                                  </span>
                                )}
                                {tab.approvals && (
                                  <span class="inline-flex items-center justify-center min-w-[18px] h-[18px] px-1 text-[10px] font-semibold text-white bg-blue-600 rounded-full">
                                    {tab.approvals.count}
                                  </span>
                                )}
                              </span>
                            );
                          }
                          return (
                            <span class="inline-flex items-center justify-center min-w-[18px] h-[18px] px-1 text-[10px] font-semibold text-amber-800 dark:text-slate-900 bg-amber-200 dark:bg-amber-400 rounded-full">
                              {total}
                            </span>
                          );
                        })()}
                      </span>
                      <Show when={tab.badge === 'update'}>
                        <span class="ml-1 flex items-center">
                          <span class="sr-only">Update available</span>
                          <span
                            aria-hidden="true"
                            class="block h-2 w-2 rounded-full bg-red-500 animate-pulse"
                          />
                        </span>
                      </Show>
                      <Show when={tab.badge === 'pro' && !presentationPolicyHidesUpgradePrompts()}>
                        <span class="ml-1.5 px-1.5 py-0.5 text-[10px] font-semibold uppercase tracking-wide text-blue-700 dark:text-blue-300 bg-blue-100 dark:bg-blue-900/25 rounded-sm">
                          Pro
                        </span>
                      </Show>
                    </A>
                  );
                }}
              </For>
            </div>
          </div>
        </FittedTabBar>
      </Show>

      <main
        id="main"
        tabindex="-1"
        class="tab-content mb-1 block rounded-b rounded-tl rounded-tr bg-surface shadow-sm sm:mb-2"
      >
        <div class="pulse-panel">
          <Show when={offersNextAddition()}>
            <ErrorBoundary fallback={null}>
              <Suspense>
                <NextAddition />
              </Suspense>
            </ErrorBoundary>
          </Show>
          <Suspense fallback={<div class="p-6 text-sm text-muted">Loading view...</div>}>
            {props.children}
          </Suspense>
        </div>
      </main>

      <Show when={!kioskMode()}>
        <MobileNavBar
          activeTab={getActiveTabMobile}
          primaryTabs={mobilePrimaryTabs}
          utilityTabs={utilityTabs}
          getPrimaryHref={getPrimaryTargetRoute}
          onPrimaryClick={handlePrimaryClick}
          onUtilityClick={handleUtilityClick}
        />
      </Show>

      <Show when={!kioskMode()}>
        <footer class="pulse-footer px-2 py-2 text-xs leading-relaxed text-muted sm:px-4 sm:py-4">
          <div class="text-center">
            <span>Pulse | Version: </span>
            <Show
              when={
                !props.versionInfo()?.isDevelopment &&
                !props.versionInfo()?.isSourceBuild &&
                isReleaseVersion(props.versionInfo()?.version ?? '')
              }
              fallback={
                <a
                  href="https://github.com/rcourtman/Pulse/releases"
                  target="_blank"
                  rel="noopener noreferrer"
                  class="inline-flex min-h-8 items-center break-all rounded-sm px-1 py-1 text-blue-600 hover:underline focus-visible:outline-solid focus-visible:outline-2 focus-visible:outline-offset-2 focus-visible:outline-blue-500 dark:text-blue-400 sm:min-h-9"
                >
                  {props.versionInfo()?.version || 'loading...'}
                </a>
              }
            >
              <button
                type="button"
                onClick={() => openWhatsNewDialog()}
                title={`See what's new in Pulse v${normalizeReleaseVersion(props.versionInfo()?.version)}`}
                aria-label={`${props.versionInfo()?.version}, see what's new`}
                class="inline-flex min-h-8 items-center break-all rounded-sm px-1 py-1 text-blue-600 hover:underline focus-visible:outline-solid focus-visible:outline-2 focus-visible:outline-offset-2 focus-visible:outline-blue-500 dark:text-blue-400 sm:min-h-9"
              >
                {props.versionInfo()?.version}
              </button>
            </Show>
            {props.versionInfo()?.isDevelopment && ' (Development)'}
            {props.versionInfo()?.isDocker && ' - Docker'}
          </div>
          <div class="mt-0.5 flex flex-wrap items-center justify-center gap-x-2 gap-y-1 text-center sm:mt-1">
            <Show when={props.lastUpdateText()}>
              <>
                <span>Last refresh: {props.lastUpdateText()}</span>
                <Show when={isPro()}>
                  <span aria-hidden="true">|</span>
                </Show>
              </>
            </Show>
            <Show when={isPro()}>
              <a
                href={`mailto:support@pulserelay.pro?subject=${encodeURIComponent(`Support Request - Pulse ${props.versionInfo()?.version || ''}`)}`}
                class="inline-flex min-h-8 items-center rounded-sm px-1 py-1 text-blue-600 hover:underline focus-visible:outline-solid focus-visible:outline-2 focus-visible:outline-offset-2 focus-visible:outline-blue-500 dark:text-blue-400 sm:min-h-9"
              >
                Get Support
              </a>
            </Show>
          </div>
        </footer>
      </Show>
    </div>
  );
}
