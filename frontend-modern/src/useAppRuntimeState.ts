import {
  batch,
  createEffect,
  createMemo,
  createSignal,
  getOwner,
  on,
  onCleanup,
  onMount,
  runWithOwner,
} from 'solid-js';
import { getGlobalWebSocketStore, shutdownGlobalWebSocketStore } from '@/stores/websocket-global';
import { createEmptyWebSocketState } from '@/stores/websocket';
import { logger } from '@/utils/logger';
import {
  PRIMARY_PLATFORM_NAV_IDS,
  type PlatformNavigationVisibility,
} from '@/features/platformNavigation/platformNavigationModel';
import { SESSION_STORAGE_KEYS, STORAGE_KEYS } from '@/utils/localStorage';
import type { VersionInfo } from '@/api/updates';
import type { Organization } from '@/api/orgs';
import { OrgsAPI } from '@/api/orgs';
import type { SecurityStatus } from '@/types/config';
import type { State } from '@/types/api';
import { SettingsAPI } from '@/api/settings';
import {
  apiFetch,
  apiFetchJSON,
  clearAuth,
  getOrgID as getSelectedOrgID,
  hasAuth as hasStoredAuthSession,
  setOrgID as setSelectedOrgID,
} from '@/utils/apiClient';
import { eventBus } from '@/stores/events';
import { confirmOrganizationSwitch } from '@/components/shared/useUnsavedChangesGuard';
import { isOrgSuspended } from '@/utils/orgUtils';
import { showToast } from '@/utils/toast';
import { updateStore } from '@/stores/updates';
import { useAlertsActivation } from '@/stores/alertsActivation';
import { actionInboxStore } from '@/stores/actionInbox';
import { aiIntelligenceStore } from '@/stores/aiIntelligence';
import { patrolAttentionStore } from '@/stores/patrolAttention';
import {
  applyThemeClass,
  computeIsDark,
  getStoredThemePreference,
  hasStoredThemePreference,
  normalizeThemePreference,
  persistThemePreference,
  type ThemePreference,
} from '@/utils/theme';
import { initKioskMode, getPulseWebSocketUrl } from '@/utils/url';
import { ORGANIZATION_LINK_PARAM } from '@/routing/resourceLinks';
import { syncKioskMode } from '@/hooks/useKioskMode';
import {
  isHostedModeEnabled,
  isMultiTenantEnabled,
  runtimeCapabilitiesLoaded,
  loadRuntimeCapabilities,
} from '@/stores/license';
import { patrolRoundsStore } from '@/stores/patrolRounds';
import { aiAvailabilityStore } from '@/stores/aiAvailability';
import { loadCommercialPosture } from '@/stores/licenseCommercial';
import { sessionCanReadSettings, sessionCanWriteSettings } from '@/stores/sessionCapabilities';
import {
  presentationPolicyHidesOrganizationSurfaces,
  presentationPolicyHidesUpgradePrompts,
  presentationPolicyIsReadOnly,
  syncSessionPresentationPolicy,
} from '@/stores/sessionPresentationPolicy';
import {
  sessionCanApproveActions,
  sessionCanReadSystemSettings,
  sessionSettingsCapabilities,
} from '@/stores/sessionSettingsCapabilities';
import { layoutStore } from '@/utils/layout';
import {
  loadRuntimeBranding,
  markSystemSettingsLoadedWithDefaults,
  updateRuntimeDisplayFromResponse,
} from '@/stores/systemSettings';

type EnhancedStore = ReturnType<typeof getGlobalWebSocketStore>;

export type AppConnectionStatus = {
  kind:
    | 'connected'
    | 'state-stalled'
    | 'waiting-for-data'
    | 'sync-reconnecting'
    | 'backend-healthy'
    | 'reconnecting'
    | 'disconnected';
  label: string;
  detail: string;
  tone: 'healthy' | 'warning' | 'offline';
};

const CONNECTION_STATUSES: Record<AppConnectionStatus['kind'], AppConnectionStatus> = {
  connected: {
    kind: 'connected',
    label: 'Connected',
    detail: 'Live updates are connected. Source readings may be older.',
    tone: 'healthy',
  },
  'state-stalled': {
    kind: 'state-stalled',
    label: 'Updates stalled',
    detail: 'Backend is reachable, but live dashboard state updates are stalled.',
    tone: 'warning',
  },
  'waiting-for-data': {
    kind: 'waiting-for-data',
    label: 'Waiting for data',
    detail: 'Live updates are connected. Waiting for the first dashboard snapshot.',
    tone: 'warning',
  },
  'sync-reconnecting': {
    kind: 'sync-reconnecting',
    label: 'Sync reconnecting',
    detail: 'Backend is healthy. Live updates are reconnecting.',
    tone: 'warning',
  },
  'backend-healthy': {
    kind: 'backend-healthy',
    label: 'Backend healthy',
    detail: 'Backend is healthy, but the live data stream is not connected.',
    tone: 'warning',
  },
  reconnecting: {
    kind: 'reconnecting',
    label: 'Reconnecting...',
    detail: 'Attempting to reconnect to the backend and live data stream.',
    tone: 'offline',
  },
  disconnected: {
    kind: 'disconnected',
    label: 'Disconnected',
    detail: 'Backend and live data stream are unavailable.',
    tone: 'offline',
  },
};

export type OrganizationListIssue = 'unavailable' | 'empty';

const isPreAuthLoginBootstrapPath = (pathname: string): boolean =>
  pathname === '/' || pathname === '/login';

const isRecord = (value: unknown): value is Record<string, unknown> =>
  typeof value === 'object' && value !== null;

const isOrganizationList = (value: unknown): value is Organization[] => {
  if (!Array.isArray(value)) return false;
  const ids = new Set<string>();
  return value.every((item: unknown) => {
    if (
      !isRecord(item) ||
      typeof item.id !== 'string' ||
      !/^[A-Za-z0-9._-]{1,64}$/.test(item.id) ||
      item.id === '.' ||
      item.id === '..' ||
      ids.has(item.id) ||
      typeof item.displayName !== 'string'
    ) {
      return false;
    }
    ids.add(item.id);
    return true;
  });
};

export const useAppRuntimeState = () => {
  initKioskMode();
  syncKioskMode();

  const owner = getOwner();
  const acquireWsStore = (): EnhancedStore => {
    const store = owner
      ? runWithOwner(owner, () => getGlobalWebSocketStore())
      : getGlobalWebSocketStore();
    return store || getGlobalWebSocketStore();
  };

  const alertsActivation = useAlertsActivation();
  let hasFetchedVersionInfo = false;

  const hasLocalAuthBootstrapHint = (): boolean => {
    if (hasStoredAuthSession()) {
      return true;
    }

    if (typeof window === 'undefined') {
      return false;
    }

    try {
      if (window.sessionStorage.getItem(STORAGE_KEYS.AUTH_USER)) {
        return true;
      }
    } catch {
      // Fall through to the remember-me hint below.
    }

    // A remembered login username means this browser signed in with
    // "remember me", so an HttpOnly session cookie may still be valid even
    // though every per-tab artifact died with the tab. Without this hint the
    // pre-auth short-circuit pins the user back to the login page and the
    // 30-day session never gets a chance to authenticate (issue #1531).
    try {
      return Boolean(window.localStorage.getItem(STORAGE_KEYS.REMEMBERED_LOGIN_USERNAME));
    } catch {
      return false;
    }
  };

  // A completed SSO redirect (?oidc=success / ?saml=success) means a session
  // cookie may exist even though no local-auth artifacts do, so the pre-auth
  // bootstrap short-circuit below must not pin the user to the login page
  // before the /api/state probe runs (issue #1574).
  const hasSSOCallbackSuccessHint = (): boolean => {
    if (typeof window === 'undefined') {
      return false;
    }
    try {
      const params = new URLSearchParams(window.location.search);
      return params.get('oidc') === 'success' || params.get('saml') === 'success';
    } catch {
      return false;
    }
  };

  const fallbackState: State = createEmptyWebSocketState('0.0.0');
  const [isLoading, setIsLoading] = createSignal(true);
  const [bootstrapFailed, setBootstrapFailed] = createSignal(false);
  const [needsAuth, setNeedsAuth] = createSignal(false);
  const [hasAuth, setHasAuth] = createSignal(false);
  const [organizations, setOrganizations] = createSignal<Organization[]>([
    { id: 'default', displayName: 'Default Organization' },
  ]);
  const [activeOrgID, setActiveOrgID] = createSignal(getSelectedOrgID() ?? '');
  const [orgsLoading, setOrgsLoading] = createSignal(false);
  const [organizationListIssue, setOrganizationListIssue] =
    createSignal<OrganizationListIssue | null>(null);
  let organizationListRead = 0;
  onCleanup(() => {
    organizationListRead += 1;
  });
  const [securityStatus, setSecurityStatus] = createSignal<SecurityStatus | null>(null);
  const [proxyAuthInfo, setProxyAuthInfo] = createSignal<{
    username?: string;
    logoutURL?: string;
  } | null>(null);
  const [wsStore, setWsStore] = createSignal<EnhancedStore | null>(null);
  // Which primary platform pages this estate admits, as reported by the
  // canonical resource contract. Null means the server did not report it, in
  // which case navigation falls back to classifying the runtime state payload.
  const [platformAdmission, setPlatformAdmission] =
    createSignal<PlatformNavigationVisibility | null>(null);
  const [backendHealthy, setBackendHealthy] = createSignal(false);
  const [websocketStateStalled, setWebsocketStateStalled] = createSignal(false);
  let healthCheckRead = 0;
  let healthCheckController: AbortController | undefined;
  const cancelHealthCheck = () => {
    // Retire the result before aborting: a late rejection from this reader
    // must not clear the replacement reader's health or stalled warning.
    healthCheckRead += 1;
    const controller = healthCheckController;
    healthCheckController = undefined;
    controller?.abort();
  };
  onCleanup(cancelHealthCheck);
  const runtimeStateResolved = (): boolean => {
    const store = wsStore();
    // Alert REST recovery can populate state before the first resource frame.
    // It must not replace valid admission with an invented empty estate.
    return Boolean(store?.resourceSnapshotReceived()) || (store?.state.resources.length ?? 0) > 0;
  };
  // Expose partial state to callers; only runtimeStateResolved determines
  // whether the resource snapshot has arrived.
  const state = (): State => wsStore()?.state ?? fallbackState;
  const connected = () => wsStore()?.connected() || false;
  const reconnecting = () => wsStore()?.reconnecting() || false;
  const lastUpdateText = createMemo(() => {
    // This is a dashboard refresh clock, not the age of a source reading.
    const timestamp = state().lastUpdate;
    if (!runtimeStateResolved() || !(timestamp > 0)) return '';
    // Keep the viewer's locale, including their 12/24-hour clock (#1279).
    return new Date(timestamp).toLocaleTimeString(undefined, {
      hour: 'numeric',
      minute: '2-digit',
      second: '2-digit',
    });
  });
  const [versionInfo, setVersionInfo] = createSignal<VersionInfo | null>(null);
  const connectionStatus = createMemo<AppConnectionStatus>(() => {
    if (websocketStateStalled() && (connected() || backendHealthy())) {
      return CONNECTION_STATUSES['state-stalled'];
    }
    if (connected()) {
      return CONNECTION_STATUSES[runtimeStateResolved() ? 'connected' : 'waiting-for-data'];
    }
    if (backendHealthy()) {
      return CONNECTION_STATUSES[reconnecting() ? 'sync-reconnecting' : 'backend-healthy'];
    }
    return CONNECTION_STATUSES[reconnecting() ? 'reconnecting' : 'disconnected'];
  });
  const showOrgSwitcher = createMemo(() => {
    if (!isMultiTenantEnabled()) {
      return false;
    }
    // GET /api/orgs enforces settings:read; API tokens without it cannot list or switch orgs.
    if (!sessionCanReadSettings()) {
      return false;
    }
    return !presentationPolicyHidesOrganizationSurfaces();
  });

  const initialThemePreference = getStoredThemePreference();
  const [themePreference, setThemePreference] =
    createSignal<ThemePreference>(initialThemePreference);
  const [, setHasLoadedServerTheme] = createSignal(false);
  const [darkMode, setDarkMode] = createSignal(computeIsDark(initialThemePreference));
  applyThemeClass(darkMode());

  const applyThemePreferenceLocally = (preference: ThemePreference) => {
    setThemePreference(preference);
    persistThemePreference(preference);
    const isDark = computeIsDark(preference);
    setDarkMode(isDark);
    applyThemeClass(isDark);
  };

  const applyServerThemeIfAllowed = (theme?: string) => {
    if (!hasStoredThemePreference() && theme && theme !== '') {
      applyThemePreferenceLocally(normalizeThemePreference(theme));
    }
  };

  const normalizePlatformAdmission = (value: unknown): PlatformNavigationVisibility | null => {
    if (!isRecord(value)) return null;
    const flags = PRIMARY_PLATFORM_NAV_IDS.map((navId) => [navId, value[navId]] as const);
    // Partial payloads are rejected outright: a missing flag would read as a
    // hidden platform, which is indistinguishable from a real absence.
    if (flags.some(([, flag]) => typeof flag !== 'boolean')) return null;
    return Object.fromEntries(flags) as PlatformNavigationVisibility;
  };

  let platformAdmissionRequest = 0;
  const loadPlatformAdmission = async () => {
    const request = ++platformAdmissionRequest;
    try {
      // One resource is enough: the aggregations describe the whole set, so
      // this resolves navigation without reading an estate-sized payload.
      const payload = await apiFetchJSON<{ aggregations?: { platformAdmission?: unknown } }>(
        '/api/resources?page=1&limit=1',
      );
      // A tenant switch or newer refresh supersedes this response, even if
      // that newer request failed. Never restore an outgoing tenant facet.
      if (request !== platformAdmissionRequest) return;
      setPlatformAdmission(normalizePlatformAdmission(payload?.aggregations?.platformAdmission));
    } catch (error) {
      // A failed refresh says nothing about which platforms still exist.
      // Keep the last valid facet until a successful response replaces it.
      // First-load failures remain unresolved; org switches clear it before
      // requesting the new tenant, so this cannot retain outgoing admission.
      logger.debug('[useAppRuntimeState] platform admission unavailable', error);
    }
  };

  const loadRuntimeDisplayAndLayout = async () => {
    try {
      // Bootstrap runs for every authenticated role. Read only the explicit
      // session-tier display projection; /api/system/settings remains admin-only.
      const display = await SettingsAPI.getRuntimeDisplay();
      updateRuntimeDisplayFromResponse(display);
      applyServerThemeIfAllowed(display.theme);
      setHasLoadedServerTheme(true);
      // Apply the server's canonical full-width mode using the settings we just
      // fetched, so it is honored after auth even if a stale localStorage
      // preference exists (#1130).
      layoutStore.applyServerMode(display.fullWidthMode);
    } catch (error) {
      logger.error('Failed to load runtime display settings from server', error);
      markSystemSettingsLoadedWithDefaults();
    }
  };

  const applySecurityStatus = (securityData: SecurityStatus | null) => {
    if (securityData) {
      syncSessionPresentationPolicy(securityData);
    }
    setSecurityStatus(securityData);
    aiAvailabilityStore.setEnabled(securityData?.sessionCapabilities?.assistantEnabled === true);
  };

  // Probes the session against the same auth and scope checks as `/api/state`
  // without pulling an estate-sized payload through them. The shell used to
  // read the full state here purely to find out whether it was authenticated
  // and to have something to render before the socket connected; navigation now
  // resolves from the platform admission facet, and everything else the shell
  // shows comes from the socket. `/api/state` itself is untouched: it is the
  // recovery path for a snapshot too large for a websocket frame.
  const loadAuthenticatedBootstrapState = async (): Promise<boolean> => {
    const summaryResponse = await apiFetch('/api/state/summary', {
      recoverDefaultOrg: true,
      headers: {
        'X-Requested-With': 'XMLHttpRequest',
        Accept: 'application/json',
      },
    });

    if (summaryResponse.status === 401) {
      setNeedsAuth(true);
      return false;
    }

    if (!summaryResponse.ok) {
      throw new Error(`Session check failed with status ${summaryResponse.status}`);
    }

    return true;
  };

  const beginAuthenticatedRuntime = async (): Promise<boolean> => {
    if (!(await loadAuthenticatedBootstrapState())) {
      return false;
    }

    setNeedsAuth(false);
    await loadOrganizations();
    setWsStore(acquireWsStore());
    setBackendHealthy(true);
    await Promise.all([
      loadRuntimeDisplayAndLayout(),
      loadRuntimeBranding(),
      loadPlatformAdmission(),
    ]);
    // Shared commercial posture stays off ordinary self-hosted app shells.
    if (!presentationPolicyHidesUpgradePrompts()) {
      void loadCommercialPosture();
    }
    return true;
  };

  const checkBackendHealth = async () => {
    // A slow response (including its JSON body) must not accumulate behind
    // subsequent polls. Keep the existing cadence and latest-result policy.
    cancelHealthCheck();
    const read = healthCheckRead;
    const controller = new AbortController();
    healthCheckController = controller;
    try {
      const response = await apiFetch('/api/health', {
        cache: 'no-store',
        signal: controller.signal,
      });
      let stalled: boolean | undefined;
      try {
        const payload: unknown = await response.json();
        if (isRecord(payload)) {
          const flag = payload.websocketStateStalled;
          if (flag === true) {
            stalled = true;
          } else if (
            response.ok &&
            (flag === false ||
              // The server omits a false flag from its normal health payload.
              (flag === undefined &&
                payload.status === 'healthy' &&
                isRecord(payload.dependencies) &&
                payload.dependencies.websocket === true))
          ) {
            stalled = false;
          }
        }
      } catch {
        // A gateway response or unreadable body cannot confirm recovery.
      }
      if (read !== healthCheckRead) return response.ok;
      batch(() => {
        setBackendHealthy(response.ok);
        if (stalled !== undefined) setWebsocketStateStalled(stalled);
      });
      return response.ok;
    } catch {
      if (read !== healthCheckRead) return false;
      setBackendHealthy(false);
      return false;
    } finally {
      if (healthCheckController === controller) healthCheckController = undefined;
    }
  };

  const activateOrganization = (orgID: string) => {
    const changed = orgID !== activeOrgID();
    setSelectedOrgID(orgID);
    setActiveOrgID(orgID);
    if (!changed) return;

    const store = wsStore();
    if (!store) {
      // The bootstrap security status preceded the selected workspace.
      void aiAvailabilityStore.refreshEnabledFromServer();
      return;
    }

    // Both an explicit choice and a replacement from a valid list retire
    // outgoing reads and snapshots. The cookie can change while /ws stays
    // the same URL, so a URL equality check is not a scope check.
    platformAdmissionRequest += 1;
    setPlatformAdmission(null);
    aiAvailabilityStore.clear();
    patrolRoundsStore.clear();

    try {
      localStorage.removeItem(STORAGE_KEYS.GUEST_METADATA);
      localStorage.removeItem(STORAGE_KEYS.DOCKER_METADATA);
      localStorage.removeItem(STORAGE_KEYS.DOCKER_METADATA + '_hosts');
    } catch {
      // Ignore storage errors.
    }

    store.switchUrl(getPulseWebSocketUrl(), { organizationChanged: true });
    eventBus.emit('org_switched', orgID);
    void loadPlatformAdmission();
    void aiAvailabilityStore.refreshEnabledFromServer();
  };

  const takeLinkedOrganization = (): string | null => {
    const url = new URL(window.location.href);
    const linked = url.searchParams.get(ORGANIZATION_LINK_PARAM);
    if (linked === null) return null;
    url.searchParams.delete(ORGANIZATION_LINK_PARAM);
    window.history.replaceState(window.history.state, '', url);
    // The router read the address before this. Without the event its next
    // change to the query puts the parameter back.
    window.dispatchEvent(new PopStateEvent('popstate', { state: window.history.state }));
    return linked;
  };

  const loadOrganizations = async () => {
    const read = ++organizationListRead;
    const isCurrent = () => read === organizationListRead && !needsAuth();
    const showListIssue = (issue: OrganizationListIssue) =>
      batch(() => {
        // Bootstrap may have recovered a stale default successfully by
        // dropping the binding. Display that absence; do not persist a guess.
        if (!wsStore()) setActiveOrgID(getSelectedOrgID() ?? '');
        setOrganizations([]);
        setOrganizationListIssue(issue);
      });
    const applyChoices = (choices: Organization[], orgID: string) =>
      batch(() => {
        setOrganizations(choices);
        setOrganizationListIssue(null);
        activateOrganization(orgID);
      });

    setOrgsLoading(true);
    try {
      if (!runtimeCapabilitiesLoaded()) await loadRuntimeCapabilities();
      if (!isCurrent()) return;

      if (!sessionCanReadSettings()) {
        // Without settings:read (e.g., scoped monitoring API tokens), /api/orgs
        // returns 403. Preserve an explicit stored org binding, or leave the
        // selection unbound when nothing is stored so the server resolves an
        // org-bound token to its own organization instead of rejecting
        // X-Pulse-Org-ID: default.
        const storedOrgID = getSelectedOrgID();
        if (storedOrgID) {
          applyChoices(
            [
              {
                id: storedOrgID,
                displayName: storedOrgID === 'default' ? 'Default Organization' : storedOrgID,
              },
            ],
            storedOrgID,
          );
        } else {
          batch(() => {
            if (!wsStore()) setActiveOrgID('');
            setOrganizations([]);
            setOrganizationListIssue(null);
          });
        }
        return;
      }

      if (presentationPolicyHidesOrganizationSurfaces()) {
        const storedOrgID = getSelectedOrgID();
        const hiddenOrgID = isHostedModeEnabled() && storedOrgID ? storedOrgID : 'default';
        applyChoices(
          [
            {
              id: hiddenOrgID,
              displayName: hiddenOrgID === 'default' ? 'Default Organization' : hiddenOrgID,
            },
          ],
          hiddenOrgID,
        );
        return;
      }

      if (!isMultiTenantEnabled() && !isHostedModeEnabled()) {
        applyChoices([{ id: 'default', displayName: 'Default Organization' }], 'default');
        return;
      }

      const fetched: unknown = await OrgsAPI.list();
      if (
        !isCurrent() ||
        presentationPolicyHidesOrganizationSurfaces() ||
        !sessionCanReadSettings()
      ) {
        return;
      }
      if (!isOrganizationList(fetched)) throw new Error('Invalid organization list');
      if (!fetched.length) {
        showListIssue('empty');
        return;
      }

      // The server lists its landing workspace first, including for Community
      // clients on hosted runtimes. Prefer the current selection if listed.
      // A notification link names the organization it is about, once: later
      // switches and reloads keep the reader's own choice.
      const linked = takeLinkedOrganization();
      const current = wsStore() ? activeOrgID() : getSelectedOrgID();
      const selected = fetched.some((org) => org.id === linked) ? linked : current;
      const target =
        fetched.find((org) => org.id === selected) ??
        fetched.find((org) => !isOrgSuspended(org)) ??
        fetched[0];
      applyChoices(fetched, target.id);
    } catch (error) {
      if (!isCurrent()) return;
      logger.warn('Failed to load organization list', error);
      showListIssue('unavailable');
    } finally {
      if (read === organizationListRead) setOrgsLoading(false);
    }
  };

  const retryOrganizationList = () => {
    if (!orgsLoading() && !needsAuth() && !isLoggingOut() && sessionCanReadSettings()) {
      void loadOrganizations();
    }
  };

  const handleOrgSwitch = (nextOrgID: string) => {
    if (orgsLoading() || organizationListIssue() || nextOrgID === activeOrgID()) return;

    if (!organizations().some((org) => org.id === nextOrgID)) {
      showToast('error', 'Organization no longer exists');
      return;
    }
    if (organizations().some((org) => org.id === nextOrgID && isOrgSuspended(org))) {
      showToast('error', 'That organization is suspended and cannot be opened');
      return;
    }
    if (!confirmOrganizationSwitch()) return;

    try {
      batch(() => activateOrganization(nextOrgID));
      showToast('success', 'Organization switched');
    } catch (error) {
      logger.error('Failed to switch organization', error);
      showToast('error', 'Failed to switch organization');
    }
  };

  const syncVersionInfoFromUpdateStore = async () => {
    const cachedVersion = updateStore.versionInfo();
    if (cachedVersion) {
      setVersionInfo(cachedVersion);
    }

    await updateStore.checkForUpdates();

    const resolvedVersion = updateStore.versionInfo();
    if (resolvedVersion) {
      setVersionInfo(resolvedVersion);
    }
  };

  createEffect(() => {
    if (isLoading() || needsAuth() || hasFetchedVersionInfo) {
      return;
    }
    hasFetchedVersionInfo = true;
    void syncVersionInfoFromUpdateStore();
  });

  const alertReaderReady = () => !isLoading() && !needsAuth();
  // The first successful socket in a new workspace isn't a reconnect. Read
  // its alert policy after the selection batch has retired the previous one.
  createEffect(
    on([alertReaderReady, activeOrgID], ([ready]) => {
      if (ready) void alertsActivation.refreshConfig();
    }),
  );

  createEffect(() => {
    activeOrgID();
    const canApprove = sessionCanApproveActions();
    const ready = !isLoading() && !needsAuth();
    if (!ready) return;

    const refreshOpenWorkBadges = () => {
      const tasks: Promise<unknown>[] = [
        aiIntelligenceStore.loadPatrolFindings(),
        patrolAttentionStore.loadSummary(),
      ];
      if (canApprove) {
        tasks.push(
          aiIntelligenceStore.loadPendingApprovals(),
          actionInboxStore.loadPendingActionCount(),
        );
      }
      void Promise.allSettled(tasks);
    };

    refreshOpenWorkBadges();
    const interval = window.setInterval(refreshOpenWorkBadges, 30000);
    onCleanup(() => {
      window.clearInterval(interval);
    });
  });

  createEffect(() => {
    if (isLoading() || needsAuth() || bootstrapFailed() || !hasAuth()) {
      cancelHealthCheck();
      batch(() => {
        setBackendHealthy(false);
        setWebsocketStateStalled(false);
      });
      return;
    }

    const isConnected = connected();
    const resolved = runtimeStateResolved();
    if (isConnected) {
      setBackendHealthy(true);
    }

    void checkBackendHealth();
    const interval = window.setInterval(
      () => {
        void checkBackendHealth();
      },
      isConnected ? (resolved ? 30000 : 15000) : reconnecting() ? 5000 : 15000,
    );

    onCleanup(() => {
      window.clearInterval(interval);
      cancelHealthCheck();
    });
  });

  const handleThemeChange = async (newPreference: ThemePreference) => {
    applyThemePreferenceLocally(newPreference);
    logger.info('Theme changed', {
      pref: newPreference,
      active: computeIsDark(newPreference) ? 'dark' : 'light',
    });

    // /api/system/settings/update requires RequireAdmin + settings:write. Keep
    // local theme toggles working for every role without firing guaranteed 403s.
    if (
      !needsAuth() &&
      !presentationPolicyIsReadOnly() &&
      sessionCanWriteSettings() &&
      (sessionSettingsCapabilities() === null || sessionCanReadSystemSettings())
    ) {
      try {
        await SettingsAPI.updateSystemSettings({ theme: newPreference });
        logger.info('Theme preference saved to server');
      } catch (error) {
        logger.error('Failed to save theme preference to server', error);
      }
    }
  };

  onMount(() => {
    const mediaQuery = window.matchMedia('(prefers-color-scheme: dark)');
    const systemThemeListener = (event: MediaQueryListEvent) => {
      if (themePreference() === 'system') {
        const isDark = event.matches;
        setDarkMode(isDark);
        applyThemeClass(isDark);
      }
    };
    mediaQuery.addEventListener('change', systemThemeListener);

    const handleRemoteThemeChange = (theme?: string) => {
      if (!theme) return;
      logger.info('Received theme change from another browser instance', { theme });
      applyThemePreferenceLocally(normalizeThemePreference(theme));
    };

    const handleWebSocketReconnected = () => {
      logger.info('WebSocket reconnected, refreshing alert configuration');
      if (alertReaderReady()) void alertsActivation.refreshConfig();
      // The estate can gain or lose a platform while the socket is down.
      void loadPlatformAdmission();
    };

    const handleOrganizationsChanged = () => {
      if (!wsStore() || needsAuth() || !sessionCanReadSettings()) return;
      logger.info('Organization membership changed, refreshing organization list');
      void loadOrganizations();
    };

    const handleSelectionRequested = async (orgID?: string) => {
      if (!orgID || !wsStore() || needsAuth()) return;
      // A new organization is not a choice until the list has been read again.
      if (!organizations().some((org) => org.id === orgID) || orgsLoading()) {
        await loadOrganizations();
      }
      handleOrgSwitch(orgID);
    };

    eventBus.on('theme_changed', handleRemoteThemeChange);
    eventBus.on('websocket_reconnected', handleWebSocketReconnected);
    eventBus.on('organizations_changed', handleOrganizationsChanged);
    eventBus.on('organization_selection_requested', handleSelectionRequested);

    onCleanup(() => {
      mediaQuery.removeEventListener('change', systemThemeListener);
      eventBus.off('theme_changed', handleRemoteThemeChange);
      eventBus.off('websocket_reconnected', handleWebSocketReconnected);
      eventBus.off('organizations_changed', handleOrganizationsChanged);
      eventBus.off('organization_selection_requested', handleSelectionRequested);
    });
  });

  onMount(async () => {
    logger.debug('[App] Starting auth check...');
    const justLoggedOut = localStorage.getItem('just_logged_out');

    try {
      const securityResponse = await apiFetch('/api/security/status', {
        recoverDefaultOrg: true,
      });

      if (securityResponse.status === 401) {
        logger.warn(
          '[App] Security status request returned 401. Clearing stored credentials and showing login.',
        );
        try {
          clearAuth();
        } catch (clearError) {
          logger.warn('[App] Failed to clear stored auth after 401', clearError);
        }
        aiAvailabilityStore.setEnabled(false);
        setHasAuth(false);
        setNeedsAuth(true);
        setIsLoading(false);
        return;
      }

      if (!securityResponse.ok) {
        throw new Error(`Security status request failed with status ${securityResponse.status}`);
      }

      const securityData = (await securityResponse.json()) as SecurityStatus & {
        hasAuthentication?: boolean;
        hasProxyAuth?: boolean;
        proxyAuthUsername?: string;
        proxyAuthLogoutURL?: string;
        ssoEnabled?: boolean;
        ssoSessionUsername?: string;
        ssoSessionDisplayName?: string;
        ssoLogoutURL?: string;
      };
      if (!isRecord(securityData) || typeof securityData.hasAuthentication !== 'boolean') {
        throw new Error('Authentication discovery is incomplete');
      }
      logger.debug('[App] Security status fetched', securityData);
      applySecurityStatus(securityData);

      if (justLoggedOut) {
        localStorage.removeItem('just_logged_out');
        logger.debug('[App] User logged out, showing login page');
        setHasAuth(true);
        setNeedsAuth(true);
        return;
      }

      const authConfigured = securityData.hasAuthentication;
      setHasAuth(authConfigured);

      const completeDelegatedSession = async (username: string, logoutURL?: string) => {
        setProxyAuthInfo({ username, logoutURL });
        if (!(await beginAuthenticatedRuntime())) {
          setIsLoading(false);
          return;
        }
        void syncVersionInfoFromUpdateStore();
        setIsLoading(false);
      };

      if (securityData.hasProxyAuth && securityData.proxyAuthUsername) {
        logger.info('[App] Proxy auth detected', { user: securityData.proxyAuthUsername });
        await completeDelegatedSession(
          securityData.proxyAuthUsername,
          securityData.proxyAuthLogoutURL,
        );
        return;
      }

      if (securityData.ssoEnabled && securityData.ssoSessionUsername) {
        const ssoDisplayName =
          securityData.ssoSessionDisplayName || securityData.ssoSessionUsername;
        logger.info('[App] SSO session detected', { user: ssoDisplayName });
        setHasAuth(true);
        await completeDelegatedSession(ssoDisplayName, securityData.ssoLogoutURL);
        return;
      }

      if (!authConfigured) {
        logger.info('[App] No auth configured, showing Login/FirstRunSetup');
        setNeedsAuth(true);
        setIsLoading(false);
        return;
      }

      // The status response names a user only for a signed-in session. A portal
      // handoff sets nothing but HttpOnly cookies, so no local hint can exist for it.
      if (
        !securityData.currentUsername &&
        isPreAuthLoginBootstrapPath(window.location.pathname) &&
        !hasLocalAuthBootstrapHint() &&
        !hasSSOCallbackSuccessHint()
      ) {
        logger.debug('[App] Public login bootstrap has no local auth hint yet', {
          pathname: window.location.pathname,
        });
        setNeedsAuth(true);
        return;
      }

      await beginAuthenticatedRuntime();
    } catch (error) {
      logger.error('Auth check error', error);
      // A transport, discovery or permission failure is not an expired session.
      // Keep the saved credentials and tenant for an explicit connection retry,
      // but admit neither the authenticated shell nor first-run setup.
      setBootstrapFailed(true);
      aiAvailabilityStore.setEnabled(false);
      setHasAuth(false);
      setNeedsAuth(true);
    } finally {
      setIsLoading(false);
    }
  });

  const handleLogin = () => {
    window.location.reload();
  };

  const [isLoggingOut, setIsLoggingOut] = createSignal(false);
  let logoutController: AbortController | undefined;
  let logoutDisposed = false;
  onCleanup(() => {
    logoutDisposed = true;
    logoutController?.abort();
  });

  const handleLogout = async () => {
    if (logoutDisposed || isLoggingOut()) return;
    setIsLoggingOut(true);
    const destination = proxyAuthInfo()?.logoutURL || '/';
    const controller = new AbortController();
    logoutController = controller;
    const aborted = new Promise<never>((_resolve, reject) => {
      controller.signal.addEventListener('abort', () => reject(new Error('Sign-out aborted')), {
        once: true,
      });
    });
    const timeout = window.setTimeout(() => controller.abort(), 15_000);

    const raceAbort = <T>(promise: Promise<T>): Promise<T> => Promise.race([promise, aborted]);
    try {
      const response = await raceAbort(
        apiFetch('/api/logout', {
          method: 'POST',
          // Keep normal credentials and CSRF, including token-only browsers.
          // The endpoint ends only the cookie session; it does not revoke tokens.
          skipOrgContext: true,
          // Also stops a late CSRF preparation from dispatching after abort.
          retry: false,
          redirect: 'error',
          signal: controller.signal,
        }),
      );
      const acknowledgement = response.ok ? await raceAbort(response.json()) : null;
      if (acknowledgement?.success !== true) {
        throw new Error('Pulse did not acknowledge sign-out');
      }
      controller.signal.throwIfAborted();

      organizationListRead += 1;
      // One blocked storage operation must not prevent the remaining cleanup.
      let cleanupFailed = false;
      const clean = (operation: () => void) => {
        try {
          operation();
        } catch {
          cleanupFailed = true;
        }
      };
      clean(clearAuth);
      // Older Workloads versions persisted an org-only copy of server
      // metadata. New owners never read/write it; remove every legacy scope
      // only after withdrawal is acknowledged. Snapshot keys before removal.
      const guestMetadataKeys = new Set<string>([STORAGE_KEYS.GUEST_METADATA]);
      clean(() => {
        for (let index = 0; index < localStorage.length; index += 1) {
          const key = localStorage.key(index);
          if (key?.startsWith(`${STORAGE_KEYS.GUEST_METADATA}.`)) guestMetadataKeys.add(key);
        }
      });
      for (const key of [
        STORAGE_KEYS.AUTH,
        ...guestMetadataKeys,
        STORAGE_KEYS.DOCKER_METADATA,
        STORAGE_KEYS.DOCKER_METADATA + '_hosts',
      ]) {
        clean(() => localStorage.removeItem(key));
      }
      clean(() => sessionStorage.clear());
      clean(() => sessionStorage.setItem(SESSION_STORAGE_KEYS.DEMO_AUTO_LOGIN, 'suppressed'));
      clean(() => localStorage.setItem('just_logged_out', 'true'));
      aiAvailabilityStore.setEnabled(false);
      clean(shutdownGlobalWebSocketStore);
      setWsStore(null);
      setNeedsAuth(true);

      if (cleanupFailed) {
        showToast(
          'error',
          'Browser cleanup incomplete',
          'Pulse ended this session, but could not finish browser cleanup. Close this tab. Your proxy or identity-provider session may still be active.',
        );
        return;
      }
      // Provider logout is still required for upstream sessions. Navigate only
      // after Pulse has acknowledged local withdrawal and browser cleanup.
      window.location.href = destination;
    } catch {
      if (!logoutDisposed) {
        showToast(
          'error',
          'Sign-out not confirmed',
          'Your session may still be active. Check your connection and try signing out again.',
        );
      }
    } finally {
      window.clearTimeout(timeout);
      logoutController = undefined;
      if (!logoutDisposed) setIsLoggingOut(false);
    }
  };

  const enhancedStore = () => wsStore();

  return {
    isLoading,
    bootstrapFailed,
    needsAuth,
    hasAuth,
    organizations,
    activeOrgID,
    orgsLoading,
    organizationListIssue,
    retryOrganizationList,
    securityStatus,
    proxyAuthInfo,
    state,
    runtimeStateResolved,
    platformAdmission,
    connected,
    backendHealthy,
    connectionStatus,
    reconnecting,
    lastUpdateText,
    versionInfo,
    showOrgSwitcher,
    themePreference,
    darkMode,
    handleThemeChange,
    handleOrgSwitch,
    handleLogin,
    handleLogout,
    isLoggingOut,
    enhancedStore,
  };
};
