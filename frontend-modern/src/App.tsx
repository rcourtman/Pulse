import { Show, createSignal, createEffect, createMemo, onCleanup, onMount } from 'solid-js';
import type { JSX } from 'solid-js';
import { Router, Route, useNavigate, useLocation } from '@solidjs/router';
import { ToastContainer } from './components/Toast/Toast';
import { ErrorBoundary, RouteErrorBoundary } from './components/ErrorBoundary';
import { SecurityWarning } from './components/SecurityWarning';
import { Login } from './components/Login';
import { lazy } from './utils/lazyView';
import { logger } from './utils/logger';
import { UpdateBanner } from './components/UpdateBanner';
import { SkipToContentLink } from './components/shared/SkipToContentLink';
import { ContainerUpdateReviewProvider } from './components/shared/ContainerUpdateReviewProvider';
import { WhatsNewCard } from './components/WhatsNewCard';
import { DemoBanner } from './components/DemoBanner';
import { CommercialMigrationBanner } from './components/CommercialMigrationBanner';
import { PaymentFailedBanner } from './components/PaymentFailedBanner';
import { GitHubStarBanner } from './components/GitHubStarBanner';
// Modals are only mounted when opened, so their code can stay out of the
// entry bundle until first use.
const KeyboardShortcutsModal = lazy(() =>
  import('./components/shared/KeyboardShortcutsModal').then((m) => ({
    default: m.KeyboardShortcutsModal,
  })),
);
const CommandPaletteModal = lazy(() =>
  import('./components/shared/CommandPaletteModal').then((m) => ({
    default: m.CommandPaletteModal,
  })),
);
import { createTooltipSystem } from './components/shared/Tooltip';
const TokenRevealDialog = lazy(() =>
  import('./components/TokenRevealDialog').then((m) => ({ default: m.TokenRevealDialog })),
);
import { tokenRevealStore } from './stores/tokenReveal';
const UpdateProgressModal = lazy(() =>
  import('./components/UpdateProgressModal').then((m) => ({ default: m.UpdateProgressModal })),
);
import { UpdatesAPI, type UpdateStatus } from './api/updates';
import { showsPatrolTab } from '@/features/patrol/patrolPresence';
import { useKeyboardShortcuts } from './hooks/useKeyboardShortcuts';
import { useKioskMode } from '@/hooks/useKioskMode';
import { getStartPage } from '@/utils/startPage';
import { setKioskMode } from '@/utils/url';
import {
  AVAILABILITY_PATH,
  DOCKER_PATH,
  INFRASTRUCTURE_MAP_PATH,
  SUMMARY_PATH,
  KUBERNETES_PATH,
  PATROL_PATH,
  PROXMOX_PATH,
  STANDALONE_PATH,
  STANDALONE_VMS_PATH,
  START_PATH,
  TRUENAS_PATH,
  VMWARE_PATH,
  buildAvailabilityPath,
  buildDockerPath,
  buildKubernetesPath,
  buildProxmoxPath,
  buildStandalonePath,
  buildTrueNASPath,
  buildVmwarePath,
} from './routing/resourceLinks';
import { APP_SHELL_ROUTE_PRELOAD_PATHS, preloadRouteModule } from '@/routing/routePreload';
import { AppLayout, sessionHasSettingsAccess } from '@/AppLayout';
import RuntimeHomePage from '@/pages/RuntimeHome';
import { startsWithFirstSystem } from '@/features/firstSystem/firstSystem';
import { useAppRuntimeState } from '@/useAppRuntimeState';
import {
  clearPendingAppShellRestoreTop,
  readPendingAppShellRestoreTop,
} from '@/utils/appShellScrollRestoration';
import { useAppShellScrollMemory } from '@/utils/useAppShellScrollMemory';
import { DarkModeContext, WebSocketContext, useWebSocket } from '@/contexts/appRuntime';
import {
  buildPrimaryPlatformNavigationVisibility,
  createEmptyPlatformNavigationVisibility,
  selectFirstVisiblePrimaryPlatformNavigationId,
  type PlatformNavigationVisibility,
  type PrimaryPlatformNavId,
} from '@/features/platformNavigation/platformNavigationModel';
import type { Resource } from '@/types/resource';
import type { SecurityStatusSettingsCapabilities } from '@/types/config';
import { AppBootstrapStatus } from '@/components/AppBootstrapStatus';
import { readSSOReturnError } from '@/components/SSOReturnError';
import { featureReleaseRoute } from '@/components/FeatureRelease';
import { getFeatureAvailability } from '@/utils/featureReleases';
import { hasEstateViews } from '@/features/infrastructureMap/EstateViewTabs';
import { ESTATE_VIEW_PATHS, chosenEstateView } from '@/features/infrastructureMap/estateView';

function isPublicRoutePath(pathname: string): boolean {
  // Public routes must be viewable without authentication.
  // Keep the list small and explicit.
  //
  // Shipped documentation is included because the underlying markdown is
  // already served unauthenticated at /docs/<name>.md. Gating the rendered
  // view would make the readable form less reachable than its own source.
  return (
    pathname === '/pricing' ||
    pathname === '/preview/setup-complete' ||
    pathname === '/docs' ||
    pathname.startsWith('/docs/')
  );
}

function isWorkspaceEntryRoutePath(pathname: string): boolean {
  const normalizedPath = pathname.replace(/\/+$/, '') || '/';
  return (
    normalizedPath === '/' || normalizedPath === '/login' || normalizedPath === '/infrastructure'
  );
}

const AlertsPage = lazy(() =>
  import('./pages/Alerts').then((module) => ({ default: module.Alerts })),
);
const SettingsPage = lazy(() => import('./components/Settings/Settings'));
const ProxmoxPage = lazy(() => import('./pages/Proxmox'));
const DockerPage = lazy(() => import('./pages/Docker'));
const KubernetesPage = lazy(() => import('./pages/Kubernetes'));
const TrueNASPage = lazy(() => import('./pages/TrueNAS'));
const VmwarePage = lazy(() => import('./pages/Vmware'));
const StandalonePage = lazy(() => import('./pages/Standalone'));
const AvailabilityPage = lazy(() => import('./pages/Availability'));
const AIIntelligencePage = lazy(() =>
  import('./pages/AIIntelligence').then((module) => ({ default: module.AIIntelligence })),
);
const InfrastructureMapPage = lazy(() => import('./pages/InfrastructureMap'));
const NotFoundPage = lazy(() => import('./pages/NotFound'));
const SoftwareUpdatesRoute = featureReleaseRoute(
  'softwareUpdates',
  lazy(() => import('./pages/SoftwareUpdates')),
  NotFoundPage,
);
// The map is not in every build yet: where it is off, its address is an unknown one.
const InfrastructureMapRoute = featureReleaseRoute(
  'infrastructureMap',
  InfrastructureMapPage,
  NotFoundPage,
);
const SummaryRoute = featureReleaseRoute(
  'summary',
  lazy(() => import('./pages/Summary')),
  NotFoundPage,
);
/** Summary shows the map as one of its two views. Without Summary the map is a page of its own. */
const EstateRoute = () => {
  const location = useLocation();
  const onMap = () => location.pathname.replace(/\/+$/, '') === INFRASTRUCTURE_MAP_PATH;
  return (
    <Show when={onMap() && getFeatureAvailability('summary') === 'off'} fallback={<SummaryRoute />}>
      <InfrastructureMapRoute />
    </Show>
  );
};
const FirstSystemRoute = featureReleaseRoute(
  'simpleStart',
  lazy(() => import('./pages/FirstSystem')),
  NotFoundPage,
);
const StandaloneVmsRoute = featureReleaseRoute('standaloneVms', StandalonePage, NotFoundPage);
const DocsPage = lazy(() => import('./pages/Docs'));
const PricingHandoffPage = lazy(() => import('./pages/PricingHandoff'));
const SetupCompletionPreviewPage = lazy(() =>
  import('./components/SetupWizard/SetupCompletionPreview').then((module) => ({
    default: module.SetupCompletionPreview,
  })),
);
const ROOT_PATROL_PATH = PATROL_PATH;

const PRIMARY_INFRASTRUCTURE_ROUTE_BY_ID: Record<PrimaryPlatformNavId, string> = {
  proxmox: buildProxmoxPath(),
  docker: buildDockerPath(),
  kubernetes: buildKubernetesPath(),
  truenas: buildTrueNASPath(),
  vmware: buildVmwarePath(),
  standalone: buildStandalonePath(),
  availability: buildAvailabilityPath(),
};

export function resolvePlatformNavigationAdmission(
  resources: readonly Resource[],
  runtimeStateResolved: boolean,
  platformAdmission?: PlatformNavigationVisibility | null,
): {
  resolved: boolean;
  visibility: PlatformNavigationVisibility;
} {
  // The canonical resource contract reports which platform pages the estate
  // admits, so navigation can resolve from a one-resource request instead of
  // waiting for an estate-sized runtime payload to arrive and classifying it
  // here. Once that payload does arrive it stays authoritative, because it
  // tracks the live estate; the two agree by construction, so the handover is
  // not visible. Servers that do not report the facet keep the old behaviour.
  if (runtimeStateResolved) {
    return {
      resolved: true,
      visibility: buildPrimaryPlatformNavigationVisibility(resources),
    };
  }
  if (platformAdmission) {
    return { resolved: true, visibility: platformAdmission };
  }
  return {
    resolved: false,
    visibility: createEmptyPlatformNavigationVisibility(),
  };
}

export function getDefaultWorkspaceRoute(
  visibility: PlatformNavigationVisibility,
  hasSettingsAccess: boolean,
): string {
  const navId = selectFirstVisiblePrimaryPlatformNavigationId(visibility);
  if (navId) return PRIMARY_INFRASTRUCTURE_ROUTE_BY_ID[navId];
  return hasSettingsAccess ? '/settings/infrastructure' : '/alerts';
}

/**
 * Mirrors the RequireAdmin + settings:read gate on /api/updates/status.
 * Auth-free installations remain allowed because RequireAdmin intentionally
 * leaves their update routes reachable even though security status is public.
 */
export function sessionCanReadUpdateStatus(
  status:
    | {
        requiresAuth: boolean;
        settingsCapabilities?: Pick<
          SecurityStatusSettingsCapabilities,
          'systemSettingsRead'
        > | null;
      }
    | null
    | undefined,
): boolean {
  if (!status || !status.requiresAuth) return true;
  return status.settingsCapabilities?.systemSettingsRead === true;
}

async function preloadAppShellRoutes() {
  await Promise.all(
    APP_SHELL_ROUTE_PRELOAD_PATHS.map(async (route) => {
      try {
        await preloadRouteModule(route);
      } catch (error) {
        logger.warn('Failed to preload app shell route', {
          route,
          error: error instanceof Error ? error.message : String(error),
        });
      }
    }),
  );
}

// Helper to detect if an update is actively in progress (not just checking for updates)
// Mirrors the stage names emitted by internal/updates/manager.go updateStatus:
// the apply pipeline plus 'restoring' from the rollback path.
function isUpdateInProgress(status: string | undefined): boolean {
  if (!status) return false;
  const inProgressStates = [
    'downloading',
    'verifying',
    'extracting',
    'backing-up',
    'applying',
    'restoring',
    'restarting',
  ];
  return inProgressStates.includes(status);
}

// Global update progress watcher - shows modal in ALL tabs when an update is running
function GlobalUpdateProgressWatcher() {
  const wsContext = useWebSocket();
  const navigate = useNavigate();
  const [showProgressModal, setShowProgressModal] = createSignal(false);
  const [hasAutoOpened, setHasAutoOpened] = createSignal(false);
  let pollInterval: number | undefined;

  // Fallback polling in case WebSocket events are missed
  const pollUpdateStatus = async () => {
    try {
      const status = await UpdatesAPI.getUpdateStatus();
      const inProgress = isUpdateInProgress(status.status);

      if (inProgress && !showProgressModal() && !hasAutoOpened()) {
        logger.info('Update in progress detected via polling fallback, showing progress modal', {
          status: status.status,
          message: status.message,
        });
        setShowProgressModal(true);
        setHasAutoOpened(true);
      } else if (!inProgress && hasAutoOpened()) {
        setHasAutoOpened(false);
      }
    } catch (_error) {
      // Silently ignore polling errors
    }
  };

  // Watch for update progress events from WebSocket (primary mechanism)
  createEffect(() => {
    const progress = wsContext?.updateProgress?.() as UpdateStatus | null;

    if (!progress) {
      // Reset when no progress data
      setHasAutoOpened(false);
      return;
    }

    const inProgress = isUpdateInProgress(progress.status);

    if (inProgress && !showProgressModal() && !hasAutoOpened()) {
      // Update is starting - auto-open the modal in this tab
      logger.info('Update in progress detected via WebSocket, showing progress modal', {
        status: progress.status,
        message: progress.message,
      });
      setShowProgressModal(true);
      setHasAutoOpened(true);
    } else if (!inProgress && hasAutoOpened()) {
      // Update finished - allow the modal to be dismissed
      setHasAutoOpened(false);
    }
  });

  // Start fallback polling on mount, stop on cleanup
  onMount(() => {
    // Poll every 5 seconds as a safety net
    pollInterval = setInterval(pollUpdateStatus, 5000) as unknown as number;
  });

  onCleanup(() => {
    if (pollInterval) {
      clearInterval(pollInterval);
    }
  });

  return (
    <Show when={showProgressModal()}>
      <UpdateProgressModal
        isOpen={showProgressModal()}
        onClose={() => setShowProgressModal(false)}
        onViewHistory={() => {
          setShowProgressModal(false);
          navigate('/settings/system-updates');
        }}
        connected={wsContext?.connected}
        reconnecting={wsContext?.reconnecting}
      />
    </Show>
  );
}

function App() {
  const kioskMode = useKioskMode();
  const TooltipRoot = createTooltipSystem();
  const runtime = useAppRuntimeState();

  // V2 is GA - always serve V2 at canonical routes.

  const SettingsRoute = () => (
    <SettingsPage
      darkMode={runtime.darkMode}
      themePreference={runtime.themePreference}
      setThemePreference={runtime.handleThemeChange}
    />
  );

  const AlertsRoute = () => <AlertsPage securityStatus={runtime.securityStatus()} />;

  // Root layout component for Router
  const RootLayout = (props: { children?: JSX.Element }) => {
    const [shortcutsOpen, setShortcutsOpen] = createSignal(false);
    const [commandPaletteOpen, setCommandPaletteOpen] = createSignal(false);
    const [appScrollShellRef, setAppScrollShellRef] = createSignal<HTMLDivElement | undefined>(
      undefined,
    );
    const [pendingAppShellRestoreTop, setPendingAppShellRestoreTop] = createSignal<number | null>(
      null,
    );
    useAppShellScrollMemory(appScrollShellRef, setPendingAppShellRestoreTop);
    const navigate = useNavigate();
    const location = useLocation();
    const isPublicRoute = createMemo(() => isPublicRoutePath(location.pathname));
    const platformNavigationAdmission = createMemo(() =>
      resolvePlatformNavigationAdmission(
        runtime.state().resources || [],
        runtime.runtimeStateResolved(),
        runtime.platformAdmission(),
      ),
    );
    const platformNavigationResolved = () => platformNavigationAdmission().resolved;
    const platformNavigationVisibility = () => platformNavigationAdmission().visibility;
    const hasSettingsAccess = createMemo(() =>
      sessionHasSettingsAccess(runtime.securityStatus()?.tokenScopes),
    );
    const patrolShortcutVisible = () => !kioskMode() && hasSettingsAccess() && showsPatrolTab();
    const canReadUpdateStatus = createMemo(() =>
      sessionCanReadUpdateStatus(runtime.securityStatus()),
    );
    let appShellRoutePreloadCleanup: (() => void) | undefined;
    let appShellRoutesPreloadScheduled = false;
    let workspaceRedirectPending = false;

    createEffect(() => {
      location.pathname;
      location.search;
      const pendingRestoreTop = readPendingAppShellRestoreTop();
      if (pendingRestoreTop !== null) {
        setPendingAppShellRestoreTop(pendingRestoreTop);
      }
    });

    createEffect(() => {
      if (runtime.isLoading() || runtime.needsAuth() || isPublicRoute()) return;
      if (!isWorkspaceEntryRoutePath(location.pathname)) {
        workspaceRedirectPending = false;
        return;
      }
      if (!platformNavigationResolved()) return;
      if (workspaceRedirectPending) return;
      const startPage = getStartPage();
      if (startPage === 'pending') return;
      const firstSystem = startsWithFirstSystem(runtime.state().resources);
      if (firstSystem === 'pending') return;
      workspaceRedirectPending = true;
      navigate(
        firstSystem
          ? START_PATH
          : startPage === 'summary'
            ? ESTATE_VIEW_PATHS[hasEstateViews() ? chosenEstateView() : 'cards']
            : getDefaultWorkspaceRoute(platformNavigationVisibility(), hasSettingsAccess()),
        { replace: true },
      );
    });

    createEffect(() => {
      const shell = appScrollShellRef();
      const restoreTop = pendingAppShellRestoreTop();
      if (!shell || restoreTop === null) {
        return;
      }
      if (Math.abs(shell.scrollTop - restoreTop) <= 2) {
        clearPendingAppShellRestoreTop();
        setPendingAppShellRestoreTop(null);
        return;
      }

      let settled = false;
      let rafId: number | undefined;
      let timeoutId: number | undefined;

      const finish = () => {
        if (settled) return;
        settled = true;
        if (rafId !== undefined) {
          window.cancelAnimationFrame(rafId);
        }
        if (timeoutId !== undefined) {
          window.clearTimeout(timeoutId);
        }
      };

      const attemptRestore = (remainingFrames: number) => {
        if (settled) return;
        const maxScrollTop = Math.max(0, shell.scrollHeight - shell.clientHeight);
        if (restoreTop <= maxScrollTop) {
          shell.scrollTop = restoreTop;
          if (Math.abs(shell.scrollTop - restoreTop) <= 2) {
            clearPendingAppShellRestoreTop();
            setPendingAppShellRestoreTop(null);
            finish();
            return;
          }
        }
        if (remainingFrames <= 0) {
          clearPendingAppShellRestoreTop();
          setPendingAppShellRestoreTop(null);
          finish();
          return;
        }
        rafId = window.requestAnimationFrame(() => attemptRestore(remainingFrames - 1));
      };

      rafId = window.requestAnimationFrame(() => attemptRestore(90));
      timeoutId = window.setTimeout(() => {
        const maxScrollTop = Math.max(0, shell.scrollHeight - shell.clientHeight);
        shell.scrollTop = Math.min(restoreTop, maxScrollTop);
        clearPendingAppShellRestoreTop();
        setPendingAppShellRestoreTop(null);
        finish();
      }, 1500);

      onCleanup(finish);
    });

    createEffect(() => {
      if (
        runtime.isLoading() ||
        runtime.needsAuth() ||
        isPublicRoute() ||
        appShellRoutesPreloadScheduled
      ) {
        return;
      }

      appShellRoutesPreloadScheduled = true;
      const startPreload = () => {
        appShellRoutePreloadCleanup = undefined;
        void preloadAppShellRoutes();
      };

      const timeoutId = window.setTimeout(() => {
        startPreload();
      }, 150);
      appShellRoutePreloadCleanup = () => window.clearTimeout(timeoutId);
    });

    useKeyboardShortcuts({
      // Public pages show neither overlay, so a shortcut there would do nothing
      // until the overlay opened over the next page.
      enabled: () => !runtime.needsAuth() && !isPublicRoute(),
      platformVisibility: platformNavigationVisibility,
      patrolVisible: patrolShortcutVisible,
      isShortcutsOpen: shortcutsOpen,
      isCommandPaletteOpen: commandPaletteOpen,
      onToggleShortcuts: () => {
        setCommandPaletteOpen(false);
        setShortcutsOpen((prev) => !prev);
      },
      onCloseShortcuts: () => setShortcutsOpen(false),
      onToggleCommandPalette: () => {
        setShortcutsOpen(false);
        setCommandPaletteOpen((prev) => !prev);
      },
      onCloseCommandPalette: () => setCommandPaletteOpen(false),
    });

    onCleanup(() => {
      appShellRoutePreloadCleanup?.();
    });

    return (
      <Show
        when={!runtime.isLoading() && (!runtime.bootstrapFailed() || isPublicRoute())}
        fallback={
          <AppBootstrapStatus
            failed={runtime.bootstrapFailed()}
            ssoReturnError={
              isPublicRoute() ? undefined : readSSOReturnError(new URLSearchParams(location.search))
            }
          />
        }
      >
        <Show
          when={isPublicRoute()}
          fallback={
            <Show
              when={!runtime.needsAuth()}
              fallback={
                <Login
                  onLogin={runtime.handleLogin}
                  hasAuth={runtime.hasAuth()}
                  securityStatus={runtime.securityStatus() ?? undefined}
                />
              }
            >
              <ErrorBoundary>
                <Show
                  when={runtime.enhancedStore()}
                  fallback={
                    <div class="min-h-screen flex items-center justify-center">
                      <div class="text-muted">Initializing...</div>
                    </div>
                  }
                >
                  <WebSocketContext.Provider value={runtime.enhancedStore()!}>
                    <DarkModeContext.Provider value={runtime.darkMode}>
                      {/* First focusable element in the document: the skip link
                          has to precede the banners below, or Tab from the page
                          start lands on a banner control instead. */}
                      <SkipToContentLink />
                      {/* Global banners deep-link into settings (security
                          hardening, telemetry preferences, license management),
                          so they are for sessions that can actually reach those
                          surfaces. Kiosk hides them; a scope-limited token has
                          no business seeing them even outside kiosk (#1650). */}
                      {/* The app is exactly a window tall: the banners, then the
                          content area, which takes what is left and scrolls on
                          its own. The banners used to sit above a content area
                          that was a window tall by itself, so a banner pushed
                          the app past the foot of the window by its own height.
                          The window then scrolled as well as the page, and
                          whatever took focus near the foot of the page came to
                          rest below the window or behind the navigation bar.
                          The content area keeps most of the window whatever a
                          banner unfolds to; past that the window scrolls, as it
                          used to. */}
                      <div class="flex h-dvh flex-col">
                        <Show when={!kioskMode() && hasSettingsAccess()}>
                          <SecurityWarning />
                          <DemoBanner />
                          <CommercialMigrationBanner />
                          <PaymentFailedBanner />
                          <UpdateBanner />
                          <GitHubStarBanner />
                          <Show when={canReadUpdateStatus()}>
                            <GlobalUpdateProgressWatcher />
                          </Show>
                        </Show>
                        <Show when={!kioskMode()}>
                          <WhatsNewCard hasSettingsAccess={hasSettingsAccess()} />
                        </Show>
                        {/* Main layout container: the content area scrolls independently */}
                        <div class="flex min-h-[60vh] flex-1 overflow-hidden">
                          <div
                            ref={setAppScrollShellRef}
                            class={`app-scroll-shell isolate flex-1 min-w-0 overflow-y-scroll text-base-content font-sans py-1 sm:py-6 transition-all duration-300`}
                          >
                            <AppLayout
                              connectionStatus={runtime.connectionStatus}
                              lastUpdateText={runtime.lastUpdateText}
                              versionInfo={runtime.versionInfo}
                              hasAuth={runtime.hasAuth}
                              needsAuth={runtime.needsAuth}
                              proxyAuthInfo={runtime.proxyAuthInfo}
                              handleLogout={runtime.handleLogout}
                              isLoggingOut={runtime.isLoggingOut}
                              state={runtime.state}
                              platformVisibility={platformNavigationVisibility}
                              tokenScopes={() => runtime.securityStatus()?.tokenScopes}
                              organizations={runtime.organizations}
                              activeOrgID={runtime.activeOrgID}
                              orgsLoading={runtime.orgsLoading}
                              organizationListIssue={runtime.organizationListIssue}
                              onRetryOrganizationList={runtime.retryOrganizationList}
                              showOrgSwitcher={runtime.showOrgSwitcher}
                              onSwitchOrg={runtime.handleOrgSwitch}
                            >
                              <RouteErrorBoundary>
                                <ContainerUpdateReviewProvider>
                                  {props.children}
                                </ContainerUpdateReviewProvider>
                              </RouteErrorBoundary>
                            </AppLayout>
                          </div>
                        </div>
                      </div>
                      <Show when={shortcutsOpen()}>
                        <KeyboardShortcutsModal
                          isOpen={shortcutsOpen()}
                          onClose={() => setShortcutsOpen(false)}
                          platformVisibility={platformNavigationVisibility}
                          patrolVisible={patrolShortcutVisible}
                        />
                      </Show>
                      <Show when={commandPaletteOpen()}>
                        <CommandPaletteModal
                          isOpen={commandPaletteOpen()}
                          onClose={() => setCommandPaletteOpen(false)}
                          platformVisibility={platformNavigationVisibility}
                          themePreference={runtime.themePreference}
                          onSetTheme={(pref) => {
                            void runtime.handleThemeChange(pref);
                          }}
                          kioskMode={kioskMode}
                          onToggleKioskMode={() => setKioskMode(!kioskMode())}
                          hasSettingsAccess={hasSettingsAccess}
                        />
                      </Show>
                      <Show when={tokenRevealStore.state() !== null}>
                        <TokenRevealDialog />
                      </Show>
                      <TooltipRoot />
                    </DarkModeContext.Provider>
                  </WebSocketContext.Provider>
                </Show>
              </ErrorBoundary>
            </Show>
          }
        >
          <main class="min-h-screen text-base-content font-sans">
            <div class="mx-auto w-full max-w-6xl px-4 py-6 sm:px-6">{props.children}</div>
          </main>
        </Show>
        <ToastContainer />
      </Show>
    );
  };

  // Use Router with routes
  return (
    <Router root={RootLayout}>
      <Route path="/pricing" component={PricingHandoffPage} />
      <Route path="/preview/setup-complete" component={SetupCompletionPreviewPage} />
      <Route path="/login" component={RuntimeHomePage} />
      <Route path="/" component={RuntimeHomePage} />
      <Route path="/infrastructure" component={RuntimeHomePage} />
      <Route path={PROXMOX_PATH} component={ProxmoxPage} />
      <Route path={`${PROXMOX_PATH}/*`} component={ProxmoxPage} />
      <Route path={DOCKER_PATH} component={DockerPage} />
      <Route path={`${DOCKER_PATH}/*`} component={DockerPage} />
      <Route path={KUBERNETES_PATH} component={KubernetesPage} />
      <Route path={`${KUBERNETES_PATH}/*`} component={KubernetesPage} />
      <Route path={TRUENAS_PATH} component={TrueNASPage} />
      <Route path={`${TRUENAS_PATH}/*`} component={TrueNASPage} />
      <Route path={VMWARE_PATH} component={VmwarePage} />
      <Route path={`${VMWARE_PATH}/*`} component={VmwarePage} />
      <Route path={STANDALONE_PATH} component={StandalonePage} />
      <Route path={STANDALONE_VMS_PATH} component={StandaloneVmsRoute} />
      <Route path={`${STANDALONE_PATH}/*`} component={StandalonePage} />
      <Route path={AVAILABILITY_PATH} component={AvailabilityPage} />
      <Route path={`${AVAILABILITY_PATH}/*`} component={AvailabilityPage} />

      {/* Not in every build yet: utils/featureReleases says which builds show it. */}
      <Route path={[SUMMARY_PATH, INFRASTRUCTURE_MAP_PATH]} component={EstateRoute} />
      <Route path={START_PATH} component={FirstSystemRoute} />
      <Route path="/software-updates" component={SoftwareUpdatesRoute} />

      {/* One route, so the Alerts page stays mounted when its Actions section opens. */}
      <Route path={['/alerts/*', '/actions/*']} component={AlertsRoute} />
      <Route path={`${ROOT_PATROL_PATH}/*`} component={AIIntelligencePage} />
      <Route path="/settings/*" component={SettingsRoute} />
      <Route path="/docs" component={DocsPage} />
      <Route path="/docs/*docPath" component={DocsPage} />
      <Route path="*all" component={NotFoundPage} />
    </Router>
  );
}

export default App; // Test hot-reload comment $(date)
