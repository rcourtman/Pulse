import { createRoot } from 'solid-js';
import { waitFor } from '@solidjs/testing-library';
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest';
import type { State } from '@/types/api';
import type { Resource } from '@/types/resource';

type AnyMock = ReturnType<typeof vi.fn<(...args: unknown[]) => unknown>>;

const mocks = vi.hoisted(() => ({
  apiFetch: vi.fn<(url: string, options?: { recoverDefaultOrg?: boolean }) => Promise<Response>>(),
  apiFetchJSON: vi.fn<(url: string) => Promise<unknown>>(),
  orgsList: vi.fn() as AnyMock,
  loadLicenseStatus: vi.fn() as AnyMock,
  loadCommercialPosture: vi.fn() as AnyMock,
  isMultiTenantEnabled: vi.fn() as AnyMock,
  isHostedModeEnabled: vi.fn() as AnyMock,
  getOrgID: vi.fn() as AnyMock,
  hasStoredAuthSession: vi.fn() as AnyMock,
  setOrgID: vi.fn<(org: string) => unknown>(),
  clearAuth: vi.fn() as AnyMock,
  shutdownGlobalWebSocketStore: vi.fn() as AnyMock,
  switchSocket: vi.fn() as AnyMock,
  showToast: vi.fn() as AnyMock,
  aiAvailabilitySetEnabled: vi.fn() as AnyMock,
  aiAvailabilityRefresh: vi.fn() as AnyMock,
  aiAvailabilityClear: vi.fn() as AnyMock,
  refreshAlertConfig: vi.fn() as AnyMock,
  getSystemSettings: vi.fn() as AnyMock,
  getRuntimeDisplay: vi.fn() as AnyMock,
  updateSystemSettings: vi.fn() as AnyMock,
  applyServerMode: vi.fn() as AnyMock,
  updateRuntimeDisplayFromResponse: vi.fn() as AnyMock,
  markSystemSettingsLoadedWithDefaults: vi.fn() as AnyMock,
  loadRuntimeBranding: vi.fn() as AnyMock,
  runtimeCapabilitiesLoaded: vi.fn() as AnyMock,
  versionInfo: vi.fn() as AnyMock,
  checkForUpdates: vi.fn() as AnyMock,
  logger: {
    debug: vi.fn(),
    info: vi.fn(),
    warn: vi.fn(),
    error: vi.fn(),
  },
  eventBus: {
    on: vi.fn(),
    off: vi.fn(),
    emit: vi.fn(),
  },
  theme: {
    applyThemeClass: vi.fn(),
    computeIsDark: vi.fn(),
    getStoredThemePreference: vi.fn(),
    hasStoredThemePreference: vi.fn(),
    normalizeThemePreference: vi.fn(),
    persistThemePreference: vi.fn(),
  },
  url: {
    initKioskMode: vi.fn(),
    getPulseWebSocketUrl: vi.fn(),
  },
  syncKioskMode: vi.fn(),
  getWebsocketStore: () => ({}) as Record<string, unknown>,
}));

vi.mock('@/stores/websocket-global', () => ({
  shutdownGlobalWebSocketStore: (...args: unknown[]) => mocks.shutdownGlobalWebSocketStore(...args),
  getGlobalWebSocketStore: () => mocks.getWebsocketStore(),
}));

vi.mock('@/utils/logger', () => ({
  logger: mocks.logger,
}));

vi.mock('@/constants', () => ({
  POLLING_INTERVALS: { DATA_FLASH: 50 },
}));

vi.mock('@/utils/localStorage', () => ({
  SESSION_STORAGE_KEYS: { DEMO_AUTO_LOGIN: 'pulse_demo_auto_login' },
  STORAGE_KEYS: {
    AUTH: 'auth',
    AUTH_USER: 'pulse_auth_user',
    REMEMBERED_LOGIN_USERNAME: 'pulse_remembered_login_username',
    ORG_ID: 'org_id',
    GUEST_METADATA: 'guest_metadata',
    DOCKER_METADATA: 'docker_metadata',
  },
}));

vi.mock('@/api/orgs', () => ({
  OrgsAPI: {
    list: (...args: unknown[]) => mocks.orgsList(...args),
  },
}));

vi.mock('@/api/settings', () => ({
  SettingsAPI: {
    getSystemSettings: (...args: unknown[]) => mocks.getSystemSettings(...args),
    getRuntimeDisplay: (...args: unknown[]) => mocks.getRuntimeDisplay(...args),
    updateSystemSettings: (...args: unknown[]) => mocks.updateSystemSettings(...args),
  },
}));

vi.mock('@/utils/apiClient', () => ({
  apiFetch: (...args: [string, { recoverDefaultOrg?: boolean }?]) => mocks.apiFetch(...args),
  apiFetchJSON: (...args: [string]) => mocks.apiFetchJSON(...args),
  getOrgID: (...args: unknown[]) => mocks.getOrgID(...args),
  hasAuth: (...args: unknown[]) => mocks.hasStoredAuthSession(...args),
  setOrgID: (org: string) => mocks.setOrgID(org),
  clearAuth: (...args: unknown[]) => mocks.clearAuth(...args),
}));

const { PulseUnreachableError } =
  await vi.importActual<typeof import('@/utils/apiClient')>('@/utils/apiClient');

vi.mock('@/stores/events', () => ({
  eventBus: mocks.eventBus,
}));

vi.mock('@/utils/toast', () => ({
  showToast: (...args: unknown[]) => mocks.showToast(...args),
}));

vi.mock('@/stores/updates', () => ({
  updateStore: {
    versionInfo: (...args: unknown[]) => mocks.versionInfo(...args),
    checkForUpdates: (...args: unknown[]) => mocks.checkForUpdates(...args),
  },
}));

vi.mock('@/stores/alertsActivation', () => ({
  useAlertsActivation: () => ({
    refreshConfig: (...args: unknown[]) => mocks.refreshAlertConfig(...args),
  }),
}));

vi.mock('@/utils/theme', () => ({
  applyThemeClass: (...args: unknown[]) => mocks.theme.applyThemeClass(...args),
  computeIsDark: (...args: unknown[]) => mocks.theme.computeIsDark(...args),
  getStoredThemePreference: (...args: unknown[]) => mocks.theme.getStoredThemePreference(...args),
  hasStoredThemePreference: (...args: unknown[]) => mocks.theme.hasStoredThemePreference(...args),
  normalizeThemePreference: (...args: unknown[]) => mocks.theme.normalizeThemePreference(...args),
  persistThemePreference: (...args: unknown[]) => mocks.theme.persistThemePreference(...args),
}));

vi.mock('@/utils/url', () => ({
  initKioskMode: (...args: unknown[]) => mocks.url.initKioskMode(...args),
  getPulseWebSocketUrl: (...args: unknown[]) => mocks.url.getPulseWebSocketUrl(...args),
}));

vi.mock('@/hooks/useKioskMode', () => ({
  syncKioskMode: (...args: unknown[]) => mocks.syncKioskMode(...args),
}));

vi.mock('@/stores/license', () => ({
  isHostedModeEnabled: (...args: unknown[]) => mocks.isHostedModeEnabled(...args),
  isMultiTenantEnabled: (...args: unknown[]) => mocks.isMultiTenantEnabled(...args),
  runtimeCapabilitiesLoaded: (...args: unknown[]) => mocks.runtimeCapabilitiesLoaded(...args),
  loadRuntimeCapabilities: (...args: unknown[]) => mocks.loadLicenseStatus(...args),
}));

vi.mock('@/stores/aiAvailability', () => ({
  aiAvailabilityStore: {
    setEnabled: (...args: unknown[]) => mocks.aiAvailabilitySetEnabled(...args),
    refreshEnabledFromServer: (...args: unknown[]) => mocks.aiAvailabilityRefresh(...args),
    clear: (...args: unknown[]) => mocks.aiAvailabilityClear(...args),
  },
}));

vi.mock('@/stores/licenseCommercial', () => ({
  loadCommercialPosture: (...args: unknown[]) => mocks.loadCommercialPosture(...args),
}));

vi.mock('@/utils/layout', () => ({
  layoutStore: {
    applyServerMode: (...args: unknown[]) => mocks.applyServerMode(...args),
  },
}));

vi.mock('@/stores/systemSettings', () => ({
  loadRuntimeBranding: (...args: unknown[]) => mocks.loadRuntimeBranding(...args),
  markSystemSettingsLoadedWithDefaults: (...args: unknown[]) =>
    mocks.markSystemSettingsLoadedWithDefaults(...args),
  updateRuntimeDisplayFromResponse: (...args: unknown[]) =>
    mocks.updateRuntimeDisplayFromResponse(...args),
}));

import { useAppRuntimeState } from '@/useAppRuntimeState';
import { syncSessionPresentationPolicy } from '@/stores/sessionPresentationPolicy';

type UseAppRuntimeStateModule = typeof import('@/useAppRuntimeState');

const flushAsync = async () => {
  for (let i = 0; i < 8; i += 1) {
    await Promise.resolve();
  }
};

const makeWebSocketState = (overrides: Partial<State> = {}): State => ({
  connectedInfrastructure: [],
  metrics: [],
  performance: {
    apiCallDuration: {},
    lastPollDuration: 0,
    pollingStartTime: '',
    totalApiCalls: 0,
    failedApiCalls: 0,
    cacheHits: 0,
    cacheMisses: 0,
  },
  connectionHealth: {},
  stats: {
    startTime: new Date().toISOString(),
    uptime: 0,
    pollingCycles: 0,
    webSocketClients: 0,
    version: '0.0.0',
  },
  activeAlerts: [],
  recentlyResolved: [],
  lastUpdate: 0,
  pveTagColors: {},
  resources: [],
  ...overrides,
});

const makeTrueNASResource = (id = 'truenas-1'): Resource => ({
  id,
  name: id,
  displayName: id,
  type: 'agent',
  platformId: id,
  platformType: 'truenas',
  sourceType: 'api',
  sources: ['truenas'],
  status: 'online',
  lastSeen: 1_700_000_000_000,
});

describe('useAppRuntimeState', () => {
  let apiFetchMock: ReturnType<
    typeof vi.fn<(url: string, options?: { recoverDefaultOrg?: boolean }) => Promise<Response>>
  >;
  let orgsListMock: AnyMock;
  let loadLicenseStatusMock: AnyMock;
  let loadCommercialPostureMock: AnyMock;
  let isMultiTenantEnabledMock: AnyMock;
  let isHostedModeEnabledMock: AnyMock;
  let getOrgIDMock: AnyMock;
  let hasStoredAuthSessionMock: AnyMock;
  let setOrgIDMock: ReturnType<typeof vi.fn<(org: string) => unknown>>;
  let clearAuthMock: AnyMock;
  let shutdownGlobalWebSocketStoreMock: AnyMock;
  let switchSocketMock: AnyMock;
  let showToastMock: AnyMock;
  let aiAvailabilitySetEnabledMock: AnyMock;
  let aiAvailabilityRefreshMock: AnyMock;
  let aiAvailabilityClearMock: AnyMock;
  let refreshAlertConfigMock: AnyMock;
  let getSystemSettingsMock: AnyMock;
  let getRuntimeDisplayMock: AnyMock;
  let applyServerModeMock: AnyMock;
  let updateRuntimeDisplayFromResponseMock: AnyMock;
  let markSystemSettingsLoadedWithDefaultsMock: AnyMock;
  let apiFetchJSONMock: ReturnType<typeof vi.fn<(url: string) => Promise<unknown>>>;
  let websocketState: State;
  let websocketConnected: boolean;
  let websocketReconnecting: boolean;
  let websocketInitialDataReceived: boolean;
  let websocketResourceSnapshotReceived: boolean | undefined;
  let onStoreAcquired: (() => void) | undefined;
  const mountedRoots = new Set<() => void>();

  beforeEach(() => {
    window.history.replaceState({}, '', '/');
    window.sessionStorage.clear();
    window.localStorage.removeItem('just_logged_out');

    Object.defineProperty(window, 'matchMedia', {
      writable: true,
      configurable: true,
      value: vi.fn().mockReturnValue({
        matches: false,
        media: '(prefers-color-scheme: dark)',
        addEventListener: vi.fn(),
        removeEventListener: vi.fn(),
      }),
    });

    apiFetchMock = vi.fn(async (url: string) => {
      if (url === '/api/state/summary') {
        return new Response(
          JSON.stringify({ activeAlerts: 0, nodes: 0, vms: 0, containers: 0, dockerHosts: [] }),
          { status: 200 },
        );
      }
      if (url === '/api/security/status') {
        return new Response(JSON.stringify({ hasAuthentication: true }), { status: 200 });
      }
      if (url === '/api/state') {
        return new Response('{}', { status: 200 });
      }
      if (url === '/api/health') {
        return new Response('{}', { status: 200 });
      }
      throw new Error(`Unhandled apiFetch URL: ${url}`);
    });
    apiFetchJSONMock = vi.fn(async (url: string) => {
      if (url.startsWith('/api/resources')) {
        return {
          aggregations: {
            platformAdmission: {
              proxmox: true,
              docker: false,
              kubernetes: false,
              truenas: false,
              vmware: false,
              standalone: false,
              availability: false,
            },
          },
        };
      }
      throw new Error(`Unhandled apiFetchJSON URL: ${url}`);
    });
    orgsListMock = vi.fn().mockResolvedValue([{ id: 'acme', displayName: 'Acme' }]);
    loadLicenseStatusMock = vi.fn().mockResolvedValue(undefined);
    loadCommercialPostureMock = vi.fn().mockResolvedValue(undefined);
    isMultiTenantEnabledMock = vi.fn().mockReturnValue(false);
    isHostedModeEnabledMock = vi.fn().mockReturnValue(false);
    getOrgIDMock = vi.fn().mockReturnValue('default');
    hasStoredAuthSessionMock = vi.fn().mockReturnValue(true);
    setOrgIDMock = vi.fn();
    clearAuthMock = vi.fn(() => {
      window.sessionStorage.removeItem('auth');
      window.sessionStorage.removeItem('pulse_auth_user');
      window.localStorage.removeItem('org_id');
    });
    shutdownGlobalWebSocketStoreMock = vi.fn();
    switchSocketMock = vi.fn();
    showToastMock = vi.fn();
    aiAvailabilitySetEnabledMock = vi.fn();
    aiAvailabilityRefreshMock = vi.fn().mockResolvedValue(undefined);
    aiAvailabilityClearMock = vi.fn();
    refreshAlertConfigMock = vi.fn().mockResolvedValue(undefined);
    getSystemSettingsMock = vi.fn().mockResolvedValue({ theme: '' });
    getRuntimeDisplayMock = vi.fn().mockResolvedValue({ theme: '', fullWidthMode: false });
    applyServerModeMock = vi.fn();
    updateRuntimeDisplayFromResponseMock = vi.fn();
    markSystemSettingsLoadedWithDefaultsMock = vi.fn();
    websocketState = makeWebSocketState();
    websocketConnected = false;
    websocketReconnecting = false;
    websocketInitialDataReceived = false;
    websocketResourceSnapshotReceived = undefined;
    onStoreAcquired = undefined;

    mocks.apiFetch = apiFetchMock;
    mocks.apiFetchJSON = apiFetchJSONMock;
    mocks.orgsList = orgsListMock;
    mocks.loadLicenseStatus = loadLicenseStatusMock;
    mocks.loadCommercialPosture = loadCommercialPostureMock;
    mocks.isMultiTenantEnabled = isMultiTenantEnabledMock;
    mocks.isHostedModeEnabled = isHostedModeEnabledMock;
    mocks.getOrgID = getOrgIDMock;
    mocks.hasStoredAuthSession = hasStoredAuthSessionMock;
    mocks.setOrgID = setOrgIDMock;
    mocks.clearAuth = clearAuthMock;
    mocks.shutdownGlobalWebSocketStore = shutdownGlobalWebSocketStoreMock;
    mocks.switchSocket = switchSocketMock;
    mocks.showToast = showToastMock;
    mocks.aiAvailabilitySetEnabled = aiAvailabilitySetEnabledMock;
    mocks.aiAvailabilityRefresh = aiAvailabilityRefreshMock;
    mocks.aiAvailabilityClear = aiAvailabilityClearMock;
    mocks.refreshAlertConfig = refreshAlertConfigMock;
    mocks.getSystemSettings = getSystemSettingsMock;
    mocks.getRuntimeDisplay = getRuntimeDisplayMock;
    mocks.updateSystemSettings = vi.fn();
    mocks.applyServerMode = applyServerModeMock;
    mocks.updateRuntimeDisplayFromResponse = updateRuntimeDisplayFromResponseMock;
    mocks.markSystemSettingsLoadedWithDefaults = markSystemSettingsLoadedWithDefaultsMock;
    mocks.loadRuntimeBranding = vi.fn().mockResolvedValue(undefined);
    mocks.runtimeCapabilitiesLoaded = vi.fn().mockReturnValue(true);
    mocks.versionInfo = vi.fn().mockReturnValue(null);
    mocks.checkForUpdates = vi.fn().mockResolvedValue(undefined);
    mocks.logger.debug.mockReset();
    mocks.logger.info.mockReset();
    mocks.logger.warn.mockReset();
    mocks.logger.error.mockReset();
    mocks.eventBus.on.mockReset();
    mocks.eventBus.off.mockReset();
    mocks.eventBus.emit.mockReset();
    mocks.theme.applyThemeClass.mockReset();
    mocks.theme.computeIsDark.mockReset().mockReturnValue(false);
    mocks.theme.getStoredThemePreference.mockReset().mockReturnValue('system');
    mocks.theme.hasStoredThemePreference.mockReset().mockReturnValue(false);
    mocks.theme.normalizeThemePreference.mockReset().mockImplementation((value: string) => value);
    mocks.theme.persistThemePreference.mockReset();
    mocks.url.initKioskMode.mockReset();
    mocks.url.getPulseWebSocketUrl.mockReset().mockReturnValue('ws://127.0.0.1/ws');
    mocks.syncKioskMode.mockReset();
    mocks.getWebsocketStore = () => {
      const store = {
        state: websocketState,
        connected: () => websocketConnected,
        reconnecting: () => websocketReconnecting,
        initialDataReceived: () => websocketInitialDataReceived,
        resourceSnapshotReceived: () =>
          websocketResourceSnapshotReceived ?? websocketInitialDataReceived,
        reconnect: vi.fn(),
        switchUrl: switchSocketMock,
      };
      onStoreAcquired?.();
      return store;
    };

    // Reset the sessionPresentationPolicy signal to its defaults so a prior
    // test's demo-mode mutation cannot leak into the loadOrganizations branch
    // selection inside useAppRuntimeState.
    syncSessionPresentationPolicy(null);
  });

  afterEach(() => {
    // A failed assertion must not leave a root/interval alive in the next case.
    for (const dispose of mountedRoots) dispose();
    mountedRoots.clear();
    onStoreAcquired = undefined;
    vi.useRealTimers();
    vi.restoreAllMocks();
    vi.clearAllMocks();
    window.localStorage.removeItem('org_id');
    window.localStorage.removeItem('just_logged_out');
    for (const key of ['auth', 'guest_metadata', 'docker_metadata', 'docker_metadata_hosts']) {
      window.localStorage.removeItem(key);
    }
    syncSessionPresentationPolicy(null);
  });

  const mountHook = () => {
    let dispose = () => {};
    let hookState: ReturnType<UseAppRuntimeStateModule['useAppRuntimeState']>;

    createRoot((d) => {
      dispose = () => {
        d();
        mountedRoots.delete(dispose);
      };
      mountedRoots.add(dispose);
      hookState = useAppRuntimeState();
    });

    return { dispose, hookState: hookState! };
  };

  it.each([
    'unavailable',
    'forbidden',
    'network',
    'invalid-json',
    'null',
    'missing-flag',
    'string-flag',
  ])('retains saved access without admitting a runtime after %s discovery', async (scenario) => {
    const fallbackFetch = apiFetchMock.getMockImplementation()!;
    apiFetchMock.mockImplementation(async (url: string) => {
      if (url !== '/api/security/status') return fallbackFetch(url);
      if (scenario === 'network') throw new TypeError('Offline');
      if (scenario === 'unavailable') return new Response('Unavailable', { status: 503 });
      if (scenario === 'forbidden') return new Response('Forbidden', { status: 403 });
      const bodies: Record<string, string> = {
        'invalid-json': '<html>Temporary gateway page</html>',
        null: 'null',
        'missing-flag': '{}',
        'string-flag': '{"hasAuthentication":"false"}',
      };
      return new Response(bodies[scenario], { status: 200 });
    });
    window.sessionStorage.setItem('auth', 'synthetic-saved-token');
    window.sessionStorage.setItem('pulse_auth_user', 'synthetic-operator');
    window.localStorage.setItem('org_id', 'acme');
    getOrgIDMock.mockReturnValue('acme');

    const { hookState, dispose } = mountHook();
    await waitFor(() => expect(hookState.isLoading()).toBe(false));

    expect(clearAuthMock).not.toHaveBeenCalled();
    expect(hookState.enhancedStore()).toBeNull();
    expect(hookState.securityStatus()).toBeNull();
    expect(hookState.bootstrapFailed()).toBe(true);
    expect(hookState.needsAuth()).toBe(true);
    expect(hookState.backendHealthy()).toBe(false);
    expect(hookState.activeOrgID()).toBe('acme');
    expect(window.sessionStorage.getItem('auth')).toBe('synthetic-saved-token');
    expect(window.sessionStorage.getItem('pulse_auth_user')).toBe('synthetic-operator');
    expect(window.localStorage.getItem('org_id')).toBe('acme');
    expect(setOrgIDMock).not.toHaveBeenCalled();
    expect(getRuntimeDisplayMock).not.toHaveBeenCalled();
    expect(apiFetchMock.mock.calls.map(([url]) => url)).toEqual(['/api/security/status']);
    dispose();
  });

  it.each([403, 429, 500, 502, 503, 'network'])(
    'does not treat a %s protected session check as authenticated or expired',
    async (status) => {
      const fallbackFetch = apiFetchMock.getMockImplementation()!;
      apiFetchMock.mockImplementation(async (url: string) => {
        if (url !== '/api/state/summary') return fallbackFetch(url);
        if (status === 'network') throw new TypeError('Offline');
        return new Response('{}', { status: status as number });
      });

      const { hookState, dispose } = mountHook();
      await waitFor(() => expect(hookState.isLoading()).toBe(false));

      expect(hookState.enhancedStore()).toBeNull();
      expect(hookState.bootstrapFailed()).toBe(true);
      expect(hookState.needsAuth()).toBe(true);
      expect(hookState.backendHealthy()).toBe(false);
      expect(clearAuthMock).not.toHaveBeenCalled();
      expect(setOrgIDMock).not.toHaveBeenCalled();
      expect(getRuntimeDisplayMock).not.toHaveBeenCalled();
      expect(apiFetchMock.mock.calls.map(([url]) => url)).toEqual([
        '/api/security/status',
        '/api/state/summary',
      ]);
      dispose();
    },
  );

  it.each(['/api/security/status', '/api/state/summary'])(
    'starts the app when the connection is lost twice while it reads %s',
    async (lostUrl) => {
      const fallbackFetch = apiFetchMock.getMockImplementation()!;
      let losses = 2;
      apiFetchMock.mockImplementation(async (url: string) => {
        if (url === lostUrl && losses-- > 0) throw new PulseUnreachableError('GET', undefined);
        return fallbackFetch(url);
      });

      const { hookState, dispose } = mountHook();
      await waitFor(() => expect(hookState.isLoading()).toBe(false));

      expect(hookState.bootstrapFailed()).toBe(false);
      expect(hookState.needsAuth()).toBe(false);
      expect(hookState.enhancedStore()).not.toBeNull();
      dispose();
    },
  );

  it('leaves no startup request open behind it', async () => {
    const fallbackFetch = apiFetchMock.getMockImplementation()!;
    const answers: Record<string, Response> = {};
    apiFetchMock.mockImplementation(
      async (url: string) => (answers[url] = await fallbackFetch(url)),
    );

    const { hookState, dispose } = mountHook();
    await waitFor(() => expect(hookState.isLoading()).toBe(false));

    expect(answers['/api/security/status'].bodyUsed).toBe(true);
    expect(answers['/api/state/summary'].bodyUsed).toBe(true);
    dispose();
  });

  it('reports a connection that stays lost', async () => {
    apiFetchMock.mockRejectedValue(new PulseUnreachableError('GET', undefined));

    const { hookState, dispose } = mountHook();
    await waitFor(() => expect(hookState.isLoading()).toBe(false));

    expect(hookState.bootstrapFailed()).toBe(true);
    expect(clearAuthMock).not.toHaveBeenCalled();
    expect(apiFetchMock).toHaveBeenCalledTimes(3);
    dispose();
  });

  it('keeps genuine security-status 401 handling and clears rejected stored access', async () => {
    apiFetchMock.mockResolvedValue(new Response('{}', { status: 401 }));
    window.sessionStorage.setItem('auth', 'synthetic-rejected-token');

    const { hookState, dispose } = mountHook();
    await waitFor(() => expect(hookState.isLoading()).toBe(false));

    expect(hookState.bootstrapFailed()).toBe(false);
    expect(hookState.needsAuth()).toBe(true);
    expect(hookState.enhancedStore()).toBeNull();
    expect(clearAuthMock).toHaveBeenCalledOnce();
    expect(window.sessionStorage.getItem('auth')).toBeNull();
    dispose();
  });

  it('keeps a genuine summary 401 on the login path, not the connection-error path', async () => {
    const fallbackFetch = apiFetchMock.getMockImplementation()!;
    apiFetchMock.mockImplementation(async (url: string) =>
      url === '/api/state/summary' ? new Response('{}', { status: 401 }) : fallbackFetch(url),
    );

    const { hookState, dispose } = mountHook();
    await waitFor(() => expect(hookState.isLoading()).toBe(false));

    expect(hookState.bootstrapFailed()).toBe(false);
    expect(hookState.needsAuth()).toBe(true);
    expect(hookState.enhancedStore()).toBeNull();
    expect(getRuntimeDisplayMock).not.toHaveBeenCalled();
    dispose();
  });

  it('requires explicit no-auth discovery before first-run setup', async () => {
    apiFetchMock.mockResolvedValue(new Response('{"hasAuthentication":false}', { status: 200 }));

    const { hookState, dispose } = mountHook();
    await waitFor(() => expect(hookState.isLoading()).toBe(false));

    expect(hookState.bootstrapFailed()).toBe(false);
    expect(hookState.hasAuth()).toBe(false);
    expect(hookState.needsAuth()).toBe(true);
    expect(hookState.securityStatus()?.hasAuthentication).toBe(false);
    expect(hookState.enhancedStore()).toBeNull();
    expect(clearAuthMock).not.toHaveBeenCalled();
    dispose();
  });

  it('starts the signed-in runtime at the root for a session with no local hint', async () => {
    const fallbackFetch = apiFetchMock.getMockImplementation()!;
    const statusFor = (body: string) =>
      apiFetchMock.mockImplementation(async (url: string) =>
        url === '/api/security/status' ? new Response(body, { status: 200 }) : fallbackFetch(url),
      );
    window.history.pushState({}, '', '/');
    hasStoredAuthSessionMock.mockReturnValue(false);
    window.sessionStorage.clear();
    try {
      statusFor('{"hasAuthentication":true}');
      const signedOut = mountHook();
      await waitFor(() => expect(signedOut.hookState.isLoading()).toBe(false));
      expect(signedOut.hookState.needsAuth()).toBe(true);
      signedOut.dispose();

      statusFor('{"hasAuthentication":true,"currentUsername":"portal-user"}');
      const signedIn = mountHook();
      await waitFor(() => expect(signedIn.hookState.isLoading()).toBe(false));
      expect(signedIn.hookState.needsAuth()).toBe(false);
      signedIn.dispose();
    } finally {
      window.history.pushState({}, '', '/');
    }
  });

  it('retains explicit logout intent until discovery succeeds', async () => {
    window.localStorage.setItem('just_logged_out', 'true');
    apiFetchMock.mockResolvedValue(new Response('Unavailable', { status: 503 }));

    const { hookState, dispose } = mountHook();
    await waitFor(() => expect(hookState.isLoading()).toBe(false));

    expect(hookState.bootstrapFailed()).toBe(true);
    expect(window.localStorage.getItem('just_logged_out')).toBe('true');
    expect(hookState.enhancedStore()).toBeNull();
    dispose();
    window.localStorage.removeItem('just_logged_out');
  });

  it('recovers with the saved tenant after a fresh connection attempt succeeds', async () => {
    const fallbackFetch = apiFetchMock.getMockImplementation()!;
    apiFetchMock.mockRejectedValue(new TypeError('Offline'));
    getOrgIDMock.mockReturnValue('acme');
    isMultiTenantEnabledMock.mockReturnValue(true);

    const first = mountHook();
    await waitFor(() => expect(first.hookState.bootstrapFailed()).toBe(true));
    expect(clearAuthMock).not.toHaveBeenCalled();
    first.dispose();

    apiFetchMock.mockImplementation(fallbackFetch);
    const second = mountHook();
    await waitFor(() => expect(second.hookState.isLoading()).toBe(false));
    expect(second.hookState.bootstrapFailed()).toBe(false);
    expect(second.hookState.needsAuth()).toBe(false);
    expect(second.hookState.activeOrgID()).toBe('acme');
    expect(second.hookState.enhancedStore()).not.toBeNull();
    expect(setOrgIDMock).toHaveBeenCalledWith('acme');
    expect(clearAuthMock).not.toHaveBeenCalled();
    second.dispose();
  });

  it('loads bootstrap display settings from the authenticated runtime projection', async () => {
    getRuntimeDisplayMock.mockResolvedValue({
      theme: 'dark',
      fullWidthMode: true,
      disableDockerUpdateActions: true,
      reduceProUpsellNoise: false,
    });
    const { dispose } = mountHook();

    await waitFor(() => {
      expect(getRuntimeDisplayMock).toHaveBeenCalled();
    });

    expect(getSystemSettingsMock).not.toHaveBeenCalled();
    expect(updateRuntimeDisplayFromResponseMock).toHaveBeenCalledWith(
      expect.objectContaining({ disableDockerUpdateActions: true }),
    );
    expect(applyServerModeMock).toHaveBeenCalledWith(true);
    expect(markSystemSettingsLoadedWithDefaultsMock).not.toHaveBeenCalled();

    dispose();
  });

  it('falls back to client defaults when runtime display settings are unavailable', async () => {
    getRuntimeDisplayMock.mockRejectedValue(new Error('404'));
    const { dispose } = mountHook();

    await waitFor(() => {
      expect(markSystemSettingsLoadedWithDefaultsMock).toHaveBeenCalled();
    });

    expect(getSystemSettingsMock).not.toHaveBeenCalled();

    dispose();
  });

  it('stays on the default organization path when multi-tenant is not enabled', async () => {
    isMultiTenantEnabledMock.mockReturnValue(false);
    const { hookState, dispose } = mountHook();

    await waitFor(() => {
      expect(setOrgIDMock).toHaveBeenCalledWith('default');
    });

    expect(orgsListMock).not.toHaveBeenCalled();
    expect(hookState.organizations()).toEqual([
      { id: 'default', displayName: 'Default Organization' },
    ]);
    expect(hookState.activeOrgID()).toBe('default');
    expect(hookState.showOrgSwitcher()).toBe(false);
    expect(showToastMock).not.toHaveBeenCalledWith(
      'error',
      'Failed to load organizations. Using default.',
    );

    dispose();
  });

  it('opens a hosted client workspace on a fresh session without a stored selection', async () => {
    // A provider client on Community fallback has no multi-tenant capability,
    // and a new browser session has neither the org cookie nor the tab's
    // stored selection. The server lists the client's workspace first.
    isHostedModeEnabledMock.mockReturnValue(true);
    getOrgIDMock.mockReturnValue(null);
    orgsListMock.mockResolvedValue([
      { id: 't-client', displayName: 'Client' },
      { id: 'default', displayName: 'Default Organization' },
    ]);
    const { hookState, dispose } = mountHook();

    await waitFor(() => {
      expect(setOrgIDMock).toHaveBeenCalledWith('t-client');
    });
    expect(setOrgIDMock).not.toHaveBeenCalledWith('default');
    expect(hookState.activeOrgID()).toBe('t-client');
    expect(hookState.showOrgSwitcher()).toBe(false);

    dispose();
  });

  it('keeps the stored hosted workspace when the organization list is unavailable', async () => {
    isHostedModeEnabledMock.mockReturnValue(true);
    getOrgIDMock.mockReturnValue('t-client');
    orgsListMock.mockRejectedValue(new Error('subscription_required'));
    const { hookState, dispose } = mountHook();

    await waitFor(() => {
      expect(hookState.organizationListIssue()).toBe('unavailable');
    });
    expect(setOrgIDMock).not.toHaveBeenCalled();
    expect(hookState.activeOrgID()).toBe('t-client');
    expect(hookState.organizations()).toEqual([]);
    expect(showToastMock).not.toHaveBeenCalledWith(
      'error',
      'Failed to load organizations. Using default.',
    );

    dispose();
  });

  it('stores no fallback when a fresh hosted session cannot read the organization list', async () => {
    isHostedModeEnabledMock.mockReturnValue(true);
    getOrgIDMock.mockReturnValue(null);
    orgsListMock.mockRejectedValueOnce(new Error('network'));
    const first = mountHook();
    await waitFor(() => expect(orgsListMock).toHaveBeenCalledOnce());
    await waitFor(() => expect(first.hookState.orgsLoading()).toBe(false));
    expect(setOrgIDMock).not.toHaveBeenCalled();
    expect(first.hookState.activeOrgID()).toBe('');
    first.dispose();

    // The next load reads the list again and lands in the client workspace.
    orgsListMock.mockResolvedValueOnce([
      { id: 't-client', displayName: 'Client' },
      { id: 'default', displayName: 'Default Organization' },
    ]);
    const second = mountHook();
    await waitFor(() => expect(setOrgIDMock).toHaveBeenCalledWith('t-client'));
    expect(second.hookState.activeOrgID()).toBe('t-client');
    second.dispose();
  });

  it.each([
    { list: [], issue: 'empty' },
    { list: null, issue: 'unavailable' },
    { list: [{ id: 'acme' }], issue: 'unavailable' },
    { list: [{ id: '..', displayName: 'Broken identity' }], issue: 'unavailable' },
    {
      list: [
        { id: 'acme', displayName: 'One' },
        { id: 'acme', displayName: 'Two' },
      ],
      issue: 'unavailable',
    },
  ])(
    'keeps a selected workspace when choices settle as $issue ($list)',
    async ({ list, issue }) => {
      isMultiTenantEnabledMock.mockReturnValue(true);
      getOrgIDMock.mockReturnValue('acme');
      orgsListMock.mockResolvedValue(list);
      const acquired = vi.fn(() => expect(setOrgIDMock).not.toHaveBeenCalled());
      onStoreAcquired = acquired;
      const { hookState, dispose } = mountHook();
      await waitFor(() => expect(hookState.isLoading()).toBe(false));
      expect(hookState.activeOrgID()).toBe('acme');
      expect(hookState.organizationListIssue()).toBe(issue);
      expect(hookState.organizations()).toEqual([]);
      expect(acquired).toHaveBeenCalledOnce();
      hookState.handleOrgSwitch('default');
      expect(setOrgIDMock).not.toHaveBeenCalled();
      expect(switchSocketMock).not.toHaveBeenCalled();
      expect(clearAuthMock).not.toHaveBeenCalled();
      dispose();
    },
  );

  it('preserves the unbound bootstrap recovery if the next list read fails', async () => {
    isMultiTenantEnabledMock.mockReturnValue(true);
    orgsListMock.mockRejectedValue(new Error('503'));
    const originalFetch = apiFetchMock.getMockImplementation()!;
    apiFetchMock.mockImplementation((url, options) => {
      if (url === '/api/state/summary') getOrgIDMock.mockReturnValue(null);
      return originalFetch(url, options);
    });
    const { hookState, dispose } = mountHook();
    await waitFor(() => expect(hookState.isLoading()).toBe(false));
    expect(hookState.activeOrgID()).toBe('');
    expect(hookState.organizationListIssue()).toBe('unavailable');
    expect(setOrgIDMock).not.toHaveBeenCalled();
    dispose();
  });

  it('refreshes unavailable choices without reopening the current monitoring stream', async () => {
    isMultiTenantEnabledMock.mockReturnValue(true);
    getOrgIDMock.mockReturnValue('acme');
    orgsListMock.mockRejectedValueOnce(new Error('503'));
    const { hookState, dispose } = mountHook();
    await waitFor(() => expect(hookState.isLoading()).toBe(false));
    const originalAdmission = hookState.platformAdmission();
    expect(originalAdmission).not.toBeNull();
    expect(hookState.organizationListIssue()).toBe('unavailable');
    expect(setOrgIDMock).not.toHaveBeenCalled();
    let finish!: (value: unknown) => void;
    orgsListMock.mockImplementationOnce(() => new Promise((resolve) => (finish = resolve)));
    hookState.retryOrganizationList();
    hookState.retryOrganizationList();
    expect(hookState.orgsLoading()).toBe(true);
    expect(hookState.platformAdmission()).toBe(originalAdmission);
    expect(hookState.organizationListIssue()).toBe('unavailable');
    expect(orgsListMock).toHaveBeenCalledTimes(2);
    finish([
      { id: 'default', displayName: 'Default' },
      { id: 'acme', displayName: 'Acme' },
    ]);
    await waitFor(() => expect(hookState.organizationListIssue()).toBeNull());
    expect(hookState.orgsLoading()).toBe(false);
    expect(hookState.activeOrgID()).toBe('acme');
    expect(setOrgIDMock).toHaveBeenCalledExactlyOnceWith('acme');
    expect(switchSocketMock).not.toHaveBeenCalled();
    expect(refreshAlertConfigMock).toHaveBeenCalledOnce();
    expect(hookState.platformAdmission()).toBe(originalAdmission);
    dispose();
  });

  it('withdraws old choices on a failed live refresh without changing the selected reader', async () => {
    isMultiTenantEnabledMock.mockReturnValue(true);
    getOrgIDMock.mockReturnValue('acme');
    orgsListMock.mockResolvedValue([
      { id: 'acme', displayName: 'Acme' },
      { id: 'other', displayName: 'Other' },
    ]);
    const { eventBus } = await import('@/stores/events');
    const { hookState, dispose } = mountHook();
    await waitFor(() => expect(hookState.isLoading()).toBe(false));
    const originalAdmission = hookState.platformAdmission();
    const changed = (eventBus.on as ReturnType<typeof vi.fn>).mock.calls.find(
      ([event]) => event === 'organizations_changed',
    )![1] as () => void;
    setOrgIDMock.mockClear();
    orgsListMock.mockRejectedValueOnce(new Error('503'));
    changed();
    hookState.handleOrgSwitch('other');
    await waitFor(() => expect(hookState.organizationListIssue()).toBe('unavailable'));
    expect(hookState.organizations()).toEqual([]);
    expect(hookState.activeOrgID()).toBe('acme');
    expect(hookState.platformAdmission()).toBe(originalAdmission);
    hookState.handleOrgSwitch('other');
    expect(setOrgIDMock).not.toHaveBeenCalled();
    expect(switchSocketMock).not.toHaveBeenCalled();
    expect(eventBus.emit).not.toHaveBeenCalledWith('org_switched', expect.any(String));
    dispose();
  });

  it('ignores an older organization refresh and rebinds only to the latest valid list', async () => {
    isMultiTenantEnabledMock.mockReturnValue(true);
    getOrgIDMock.mockReturnValue('acme');
    const { eventBus } = await import('@/stores/events');
    const { hookState, dispose } = mountHook();
    await waitFor(() => expect(hookState.isLoading()).toBe(false));
    const changed = (eventBus.on as ReturnType<typeof vi.fn>).mock.calls.find(
      ([event]) => event === 'organizations_changed',
    )![1] as () => void;
    let first!: (value: unknown) => void;
    orgsListMock.mockImplementationOnce(() => new Promise((resolve) => (first = resolve)));
    changed();
    expect(hookState.orgsLoading()).toBe(true);
    orgsListMock.mockResolvedValueOnce([{ id: 'north', displayName: 'North' }]);
    changed();
    await waitFor(() => expect(hookState.activeOrgID()).toBe('north'));
    expect(setOrgIDMock).toHaveBeenLastCalledWith('north');
    expect(switchSocketMock).toHaveBeenCalledExactlyOnceWith(expect.any(String), {
      organizationChanged: true,
    });
    expect(eventBus.emit).toHaveBeenCalledWith('org_switched', 'north');
    first([{ id: 'default', displayName: 'Default' }]);
    await flushAsync();
    expect(hookState.organizations()).toEqual([{ id: 'north', displayName: 'North' }]);
    expect(hookState.activeOrgID()).toBe('north');
    expect(hookState.organizationListIssue()).toBeNull();
    expect(hookState.orgsLoading()).toBe(false);
    expect(switchSocketMock).toHaveBeenCalledTimes(1);
    expect(refreshAlertConfigMock).toHaveBeenCalledTimes(2);
    dispose();
  });

  it.each(['choice', 'membership'] as const)(
    'reloads the alert policy after a %s switch without waiting for a reconnect',
    async (reason) => {
      isMultiTenantEnabledMock.mockReturnValue(true);
      let selected = 'acme';
      getOrgIDMock.mockImplementation(() => selected);
      setOrgIDMock.mockImplementation((org: string) => (selected = org));
      const acme = { id: 'acme', displayName: 'Acme' };
      const other = { id: 'other', displayName: 'Other' };
      orgsListMock.mockResolvedValue([acme, other]);
      const boundary: string[] = [];
      const { eventBus } = await import('@/stores/events');
      vi.mocked(eventBus.emit).mockImplementation((event) => {
        if (event === 'org_switched') boundary.push(`retire:${selected}`);
      });
      refreshAlertConfigMock.mockImplementation(async () => {
        boundary.push(`read:${selected}`);
      });

      const { hookState, dispose } = mountHook();
      await waitFor(() => expect(hookState.isLoading()).toBe(false));
      expect(boundary).toEqual(['read:acme']);

      if (reason === 'choice') {
        hookState.handleOrgSwitch(other.id);
      } else {
        orgsListMock.mockResolvedValueOnce([other]);
        const changed = vi
          .mocked(eventBus.on)
          .mock.calls.find(([event]) => event === 'organizations_changed')![1] as () => void;
        changed();
      }
      await waitFor(() => expect(hookState.activeOrgID()).toBe(other.id));
      expect(boundary).toEqual(['read:acme', 'retire:other', 'read:other']);
      expect(hookState.connected()).toBe(false);

      const reconnect = vi
        .mocked(eventBus.on)
        .mock.calls.find(([event]) => event === 'websocket_reconnected')![1] as () => void;
      reconnect();
      expect(boundary).toEqual(['read:acme', 'retire:other', 'read:other', 'read:other']);
      dispose();
    },
  );

  it('opts into unbound default recovery then activates membership before acquiring the socket', async () => {
    isMultiTenantEnabledMock.mockReturnValue(true);
    const fallbackFetch = apiFetchMock.getMockImplementation()!;
    apiFetchMock.mockImplementation(async (url, options) => {
      if (url !== '/api/state/summary') return fallbackFetch(url);
      expect(options?.recoverDefaultOrg).toBe(true);
      // The API client owns the tested clear/retry. The hook must discard the
      // summary body, then activate the actual membership before live data.
      getOrgIDMock.mockReturnValue(null);
      return new Response('{}', { status: 200 });
    });
    const acquired = vi.fn(() => expect(setOrgIDMock).toHaveBeenLastCalledWith('acme'));
    onStoreAcquired = acquired;
    const { hookState, dispose } = mountHook();
    await waitFor(() => expect(hookState.isLoading()).toBe(false));
    expect(hookState.bootstrapFailed()).toBe(false);
    expect(hookState.activeOrgID()).toBe('acme');
    expect(hookState.needsAuth()).toBe(false);
    expect(acquired).toHaveBeenCalledOnce();
    expect(clearAuthMock).not.toHaveBeenCalled();
    dispose();
  });

  it('does not acquire monitoring when the unbound summary still denies every organization', async () => {
    const fallbackFetch = apiFetchMock.getMockImplementation()!;
    apiFetchMock.mockImplementation(async (url, options) => {
      if (url !== '/api/state/summary') return fallbackFetch(url);
      expect(options?.recoverDefaultOrg).toBe(true);
      return new Response(JSON.stringify({ error: 'default_org_access_denied' }), { status: 403 });
    });
    const acquired = vi.fn();
    onStoreAcquired = acquired;
    const { hookState, dispose } = mountHook();
    await waitFor(() => expect(hookState.isLoading()).toBe(false));
    expect(hookState.bootstrapFailed()).toBe(true);
    expect(hookState.enhancedStore()).toBeNull();
    expect(acquired).not.toHaveBeenCalled();
    expect(orgsListMock).not.toHaveBeenCalled();
    expect(clearAuthMock).not.toHaveBeenCalled();
    dispose();
  });

  it('loads organizations from the org API when multi-tenant is enabled', async () => {
    isMultiTenantEnabledMock.mockReturnValue(true);
    getOrgIDMock.mockReturnValue('acme');
    const { hookState, dispose } = mountHook();

    await waitFor(() => {
      expect(orgsListMock).toHaveBeenCalledOnce();
    });

    expect(setOrgIDMock).toHaveBeenCalledWith('acme');
    expect(hookState.organizations()).toEqual([{ id: 'acme', displayName: 'Acme' }]);
    expect(hookState.activeOrgID()).toBe('acme');
    expect(hookState.showOrgSwitcher()).toBe(true);

    dispose();
  });

  it('syncs demo mode from security status session capabilities during bootstrap', async () => {
    isMultiTenantEnabledMock.mockReturnValue(true);
    apiFetchMock.mockImplementation(async (url: string) => {
      if (url === '/api/state/summary') {
        return new Response(
          JSON.stringify({ activeAlerts: 0, nodes: 0, vms: 0, containers: 0, dockerHosts: [] }),
          { status: 200 },
        );
      }
      if (url === '/api/security/status') {
        return new Response(
          JSON.stringify({
            hasAuthentication: true,
            sessionCapabilities: { demoMode: true, assistantEnabled: true },
          }),
          { status: 200 },
        );
      }
      if (url === '/api/state') {
        return new Response('{}', { status: 200 });
      }
      throw new Error(`Unhandled apiFetch URL: ${url}`);
    });

    const presentationPolicyModule = await import('@/stores/sessionPresentationPolicy');
    const { hookState, dispose } = mountHook();

    await flushAsync();
    await flushAsync();

    expect(presentationPolicyModule.sessionPresentationPolicyResolved()).toBe(true);
    expect(presentationPolicyModule.presentationPolicyIsDemoMode()).toBe(true);
    expect(aiAvailabilitySetEnabledMock).toHaveBeenCalledWith(true);
    expect(orgsListMock).not.toHaveBeenCalled();
    expect(hookState.organizations()).toEqual([
      { id: 'default', displayName: 'Default Organization' },
    ]);
    expect(hookState.showOrgSwitcher()).toBe(false);

    dispose();
  });

  it('uses the SSO display name while bootstrapping TrueNAS state before websocket data', async () => {
    const principal = 'sso:oidc:test-oidc:stable-principal';
    const bootstrapResource = makeTrueNASResource('truenas-sso');
    apiFetchMock.mockImplementation(async (url: string) => {
      if (url === '/api/state/summary') {
        return new Response(
          JSON.stringify({ activeAlerts: 0, nodes: 0, vms: 0, containers: 0, dockerHosts: [] }),
          { status: 200 },
        );
      }
      if (url === '/api/security/status') {
        return new Response(
          JSON.stringify({
            hasAuthentication: true,
            ssoEnabled: true,
            ssoSessionUsername: principal,
            ssoSessionDisplayName: 'alice@example.com',
            ssoLogoutURL: 'https://idp.example.test/logout',
          }),
          { status: 200 },
        );
      }
      if (url === '/api/state') {
        return new Response(
          JSON.stringify({
            resources: [bootstrapResource],
            lastUpdate: 1_700_000_000_000,
          }),
          { status: 200 },
        );
      }
      if (url === '/api/health') {
        return new Response('{}', { status: 200 });
      }
      throw new Error(`Unhandled apiFetch URL: ${url}`);
    });

    const { hookState, dispose } = mountHook();

    await waitFor(() => {
      expect(hookState.proxyAuthInfo()).toEqual({
        username: 'alice@example.com',
        logoutURL: 'https://idp.example.test/logout',
      });
      expect(hookState.platformAdmission()).not.toBeNull();
    });

    expect(hookState.securityStatus()?.ssoSessionUsername).toBe(principal);
    expect(hookState.hasAuth()).toBe(true);
    expect(hookState.needsAuth()).toBe(false);
    expect(hookState.enhancedStore()?.initialDataReceived()).toBe(false);
    // The shell carries no estate before the socket connects; navigation comes
    // from the admission facet instead of a full-state payload.
    expect(hookState.state().resources).toEqual([]);
    expect(hookState.runtimeStateResolved()).toBe(false);
    expect(apiFetchMock.mock.calls.filter(([url]) => url === '/api/state/summary')).toHaveLength(1);
    expect(apiFetchMock.mock.calls.filter(([url]) => url === '/api/state')).toHaveLength(0);

    dispose();
  });

  it('bootstraps proxy-auth TrueNAS state before websocket data', async () => {
    const bootstrapResource = makeTrueNASResource('truenas-proxy');
    apiFetchMock.mockImplementation(async (url: string) => {
      if (url === '/api/state/summary') {
        return new Response(
          JSON.stringify({ activeAlerts: 0, nodes: 0, vms: 0, containers: 0, dockerHosts: [] }),
          { status: 200 },
        );
      }
      if (url === '/api/security/status') {
        return new Response(
          JSON.stringify({
            hasAuthentication: true,
            hasProxyAuth: true,
            proxyAuthUsername: 'proxy-operator',
            proxyAuthLogoutURL: '/proxy/logout',
          }),
          { status: 200 },
        );
      }
      if (url === '/api/state') {
        return new Response(
          JSON.stringify({
            resources: [bootstrapResource],
            lastUpdate: 1_700_000_000_000,
          }),
          { status: 200 },
        );
      }
      if (url === '/api/health') {
        return new Response('{}', { status: 200 });
      }
      throw new Error(`Unhandled apiFetch URL: ${url}`);
    });

    const { hookState, dispose } = mountHook();

    await waitFor(() => {
      expect(hookState.platformAdmission()).not.toBeNull();
    });

    // No estate before the socket connects; navigation comes from the facet.
    expect(hookState.state().resources).toEqual([]);
    expect(hookState.runtimeStateResolved()).toBe(false);
    expect(hookState.proxyAuthInfo()).toEqual({
      username: 'proxy-operator',
      logoutURL: '/proxy/logout',
    });
    expect(hookState.needsAuth()).toBe(false);
    expect(hookState.enhancedStore()?.initialDataReceived()).toBe(false);
    expect(apiFetchMock.mock.calls.filter(([url]) => url === '/api/state/summary')).toHaveLength(1);
    expect(apiFetchMock.mock.calls.filter(([url]) => url === '/api/state')).toHaveLength(0);

    dispose();
  });

  const mountLogout = async (mode: 'local' | 'proxy' | 'sso' = 'proxy') => {
    const fallback = apiFetchMock.getMockImplementation()!;
    apiFetchMock.mockImplementation(async (url: string) => {
      if (url === '/api/security/status') {
        return new Response(
          JSON.stringify({
            hasAuthentication: true,
            ...(mode === 'proxy'
              ? {
                  hasProxyAuth: true,
                  proxyAuthUsername: 'synthetic-proxy',
                  proxyAuthLogoutURL: '/#proxy-logout',
                }
              : mode === 'sso'
                ? {
                    ssoEnabled: true,
                    ssoSessionUsername: 'synthetic-sso',
                    ssoLogoutURL: '/#sso-logout',
                  }
                : {}),
          }),
          { status: 200 },
        );
      }
      return fallback(url);
    });
    const mounted = mountHook();
    await waitFor(() => expect(mounted.hookState.isLoading()).toBe(false));
    expect(mounted.hookState.needsAuth()).toBe(false);
    return mounted;
  };

  it.each(['local', 'proxy', 'sso'] as const)(
    'logout acknowledges the local session before %s navigation and cleanup',
    async (mode) => {
      const { hookState } = await mountLogout(mode);
      for (const key of ['auth', 'guest_metadata', 'docker_metadata', 'docker_metadata_hosts']) {
        localStorage.setItem(key, 'synthetic-cache');
      }
      const scopedMetadataKeys = ['guest_metadata.default', 'guest_metadata.ops%2Feu'];
      for (const key of scopedMetadataKeys) localStorage.setItem(key, 'synthetic-scoped-cache');
      localStorage.setItem('guest_metadataTheme', 'keep-near-prefix');
      localStorage.setItem('workloadsHiddenColumns', '["tags"]');
      sessionStorage.setItem('auth', 'synthetic-browser-token');
      sessionStorage.setItem('pulse_auth_user', 'synthetic-user');
      let finish!: (value: Response) => void;
      const fallback = apiFetchMock.getMockImplementation()!;
      apiFetchMock.mockImplementation((url: string) =>
        url === '/api/logout'
          ? new Promise<Response>((resolve) => {
              finish = resolve;
            })
          : fallback(url),
      );
      const pending = hookState.handleLogout();
      await waitFor(() => expect(finish).toBeDefined());
      expect(hookState.isLoggingOut()).toBe(true);
      expect(clearAuthMock).not.toHaveBeenCalled();
      expect(shutdownGlobalWebSocketStoreMock).not.toHaveBeenCalled();
      expect(localStorage.getItem('auth')).toBe('synthetic-cache');
      for (const key of scopedMetadataKeys)
        expect(localStorage.getItem(key)).toBe('synthetic-scoped-cache');
      expect(window.location.hash).toBe('');
      await hookState.handleLogout();
      expect(apiFetchMock.mock.calls.filter(([url]) => url === '/api/logout')).toHaveLength(1);
      expect(apiFetchMock).toHaveBeenCalledWith(
        '/api/logout',
        expect.objectContaining({
          method: 'POST',
          retry: false,
          skipOrgContext: true,
          redirect: 'error',
          signal: expect.any(AbortSignal),
        }),
      );
      finish(new Response('{"success":true}', { status: 200 }));
      await pending;
      expect(clearAuthMock).toHaveBeenCalledOnce();
      expect(shutdownGlobalWebSocketStoreMock).toHaveBeenCalledOnce();
      for (const key of ['auth', 'guest_metadata', 'docker_metadata', 'docker_metadata_hosts']) {
        expect(localStorage.getItem(key)).toBeNull();
      }
      for (const key of scopedMetadataKeys) expect(localStorage.getItem(key)).toBeNull();
      expect(localStorage.getItem('guest_metadataTheme')).toBe('keep-near-prefix');
      expect(localStorage.getItem('workloadsHiddenColumns')).toBe('["tags"]');
      expect(sessionStorage.getItem('auth')).toBeNull();
      expect(sessionStorage.getItem('pulse_auth_user')).toBeNull();
      expect(sessionStorage.getItem('pulse_demo_auto_login')).toBe('suppressed');
      expect(localStorage.getItem('just_logged_out')).toBe('true');
      expect(hookState.enhancedStore()).toBeNull();
      expect(hookState.needsAuth()).toBe(true);
      expect(aiAvailabilitySetEnabledMock).toHaveBeenLastCalledWith(false);
      expect(hookState.isLoggingOut()).toBe(false);
      expect(showToastMock).not.toHaveBeenCalled();
      if (mode !== 'local') expect(window.location.hash).toBe(`#${mode}-logout`);
    },
  );

  it.each(['401', '403', '503', 'network', 'html', 'null', 'false', 'redirect'])(
    'logout keeps uncertain %s visible without clearing or redirecting, and permits deliberate retry',
    async (failure) => {
      const { hookState } = await mountLogout();
      sessionStorage.setItem('auth', 'saved-browser-credential');
      const fallback = apiFetchMock.getMockImplementation()!;
      let attempts = 0;
      apiFetchMock.mockImplementation(async (url: string) => {
        if (url !== '/api/logout') return fallback(url);
        attempts++;
        if (attempts > 1) return new Response('{"success":true}');
        if (failure === 'network') throw new TypeError('Synthetic lost response');
        if (/^\d+$/.test(failure)) return new Response('refused', { status: Number(failure) });
        const bodies: Record<string, string> = {
          html: '<html>proxy login</html>',
          null: 'null',
          false: '{"success":false}',
          redirect: '',
        };
        return new Response(bodies[failure], { status: failure === 'redirect' ? 302 : 200 });
      });
      await hookState.handleLogout();
      expect(attempts).toBe(1);
      expect(hookState.isLoggingOut()).toBe(false);
      expect(hookState.needsAuth()).toBe(false);
      expect(clearAuthMock).not.toHaveBeenCalled();
      expect(shutdownGlobalWebSocketStoreMock).not.toHaveBeenCalled();
      expect(sessionStorage.getItem('auth')).toBe('saved-browser-credential');
      expect(localStorage.getItem('just_logged_out')).toBeNull();
      expect(window.location.hash).toBe('');
      expect(showToastMock).toHaveBeenCalledWith(
        'error',
        'Sign-out not confirmed',
        expect.stringContaining('may still be active'),
      );
      await hookState.handleLogout();
      expect(attempts).toBe(2);
      expect(clearAuthMock).toHaveBeenCalledOnce();
      expect(shutdownGlobalWebSocketStoreMock).toHaveBeenCalledOnce();
      expect(window.location.hash).toBe('#proxy-logout');
    },
  );

  it.each(['transport', 'body'])(
    'logout bounds an unanswered %s even when it ignores abort',
    async (phase) => {
      const { hookState } = await mountLogout();
      const fallback = apiFetchMock.getMockImplementation()!;
      apiFetchMock.mockImplementation((url: string) => {
        if (url !== '/api/logout') return fallback(url);
        if (phase === 'body') return Promise.resolve(new Response(new ReadableStream()));
        return new Promise<Response>(() => {});
      });
      vi.useFakeTimers();
      const pending = hookState.handleLogout();
      await flushAsync();
      await vi.advanceTimersByTimeAsync(15_000);
      await pending;
      expect(clearAuthMock).not.toHaveBeenCalled();
      expect(shutdownGlobalWebSocketStoreMock).not.toHaveBeenCalled();
      expect(hookState.isLoggingOut()).toBe(false);
      expect(window.location.hash).toBe('');
      expect(showToastMock).toHaveBeenCalledWith(
        'error',
        'Sign-out not confirmed',
        expect.any(String),
      );
    },
  );

  it('logout cannot clear or navigate a disposed runtime after its response arrives', async () => {
    const { hookState, dispose } = await mountLogout();
    const fallback = apiFetchMock.getMockImplementation()!;
    let finish!: (value: Response) => void;
    apiFetchMock.mockImplementation((url: string) =>
      url === '/api/logout'
        ? new Promise<Response>((resolve) => {
            finish = resolve;
          })
        : fallback(url),
    );
    const pending = hookState.handleLogout();
    await waitFor(() => expect(finish).toBeDefined());
    dispose();
    finish(new Response('{"success":true}'));
    await pending;
    expect(clearAuthMock).not.toHaveBeenCalled();
    expect(shutdownGlobalWebSocketStoreMock).not.toHaveBeenCalled();
    expect(showToastMock).not.toHaveBeenCalled();
    expect(window.location.hash).toBe('');
  });

  it('logout attempts remaining browser cleanup when one storage operation fails, without hiding the gap', async () => {
    const { hookState } = await mountLogout();
    localStorage.setItem('docker_metadata', 'synthetic-cache');
    const remove = localStorage.removeItem.bind(localStorage);
    vi.spyOn(localStorage, 'removeItem').mockImplementation((key: string) => {
      if (key === 'guest_metadata')
        throw new DOMException('Synthetic storage refusal', 'SecurityError');
      remove(key);
    });
    const fallback = apiFetchMock.getMockImplementation()!;
    apiFetchMock.mockImplementation(async (url: string) =>
      url === '/api/logout' ? new Response('{"success":true}') : fallback(url),
    );
    await hookState.handleLogout();
    expect(clearAuthMock).toHaveBeenCalledOnce();
    expect(shutdownGlobalWebSocketStoreMock).toHaveBeenCalledOnce();
    expect(localStorage.getItem('docker_metadata')).toBeNull();
    expect(hookState.needsAuth()).toBe(true);
    expect(hookState.enhancedStore()).toBeNull();
    expect(window.location.hash).toBe('');
    expect(showToastMock).toHaveBeenCalledWith(
      'error',
      'Browser cleanup incomplete',
      expect.stringContaining('proxy or identity-provider session may still be active'),
    );
  });

  it.each(['scoped-key', 'enumeration'])(
    'logout reports legacy metadata %s cleanup failure but still tears down the authenticated shell',
    async (failure) => {
      const { hookState } = await mountLogout();
      localStorage.setItem('guest_metadata.default', 'synthetic-cache');
      localStorage.setItem('guest_metadata.other', 'synthetic-cache');
      const remove = Storage.prototype.removeItem;
      const spy =
        failure === 'scoped-key'
          ? vi.spyOn(Storage.prototype, 'removeItem').mockImplementation(function (
              this: Storage,
              key: string,
            ) {
              if (key === 'guest_metadata.default') throw new Error('Synthetic blocked cache');
              remove.call(this, key);
            })
          : vi.spyOn(Storage.prototype, 'key').mockImplementation(() => {
              throw new Error('Synthetic blocked enumeration');
            });
      const fallback = apiFetchMock.getMockImplementation()!;
      apiFetchMock.mockImplementation(async (url: string) =>
        url === '/api/logout' ? new Response('{"success":true}') : fallback(url),
      );
      await hookState.handleLogout();
      spy.mockRestore();
      if (failure === 'scoped-key') {
        expect(localStorage.getItem('guest_metadata.default')).toBe('synthetic-cache');
        expect(localStorage.getItem('guest_metadata.other')).toBeNull();
      }
      expect(shutdownGlobalWebSocketStoreMock).toHaveBeenCalledOnce();
      expect(hookState.enhancedStore()).toBeNull();
      expect(hookState.needsAuth()).toBe(true);
      expect(window.location.hash).toBe('');
      expect(showToastMock).toHaveBeenCalledWith(
        'error',
        'Browser cleanup incomplete',
        expect.stringContaining('could not finish browser cleanup'),
      );
    },
  );

  it.each(['auth', 'socket'])('logout keeps %s cleanup failure explicit', async (failure) => {
    const { hookState } = await mountLogout();
    sessionStorage.setItem('auth', 'synthetic-browser-credential');
    const fail = () => {
      throw new Error('Synthetic cleanup failure');
    };
    if (failure === 'auth') clearAuthMock.mockImplementation(fail);
    else shutdownGlobalWebSocketStoreMock.mockImplementation(fail);
    const fallback = apiFetchMock.getMockImplementation()!;
    apiFetchMock.mockImplementation(async (url: string) =>
      url === '/api/logout' ? new Response('{"success":true}') : fallback(url),
    );
    await hookState.handleLogout();
    expect(clearAuthMock).toHaveBeenCalledOnce();
    expect(shutdownGlobalWebSocketStoreMock).toHaveBeenCalledOnce();
    expect(sessionStorage.getItem('auth')).toBeNull();
    expect(hookState.enhancedStore()).toBeNull();
    expect(hookState.needsAuth()).toBe(true);
    expect(window.location.hash).toBe('');
    expect(showToastMock).toHaveBeenCalledWith(
      'error',
      'Browser cleanup incomplete',
      expect.stringContaining('could not finish browser cleanup'),
    );
  });

  it('does not start the proxy-auth runtime when protected state rejects the session', async () => {
    apiFetchMock.mockImplementation(async (url: string) => {
      if (url === '/api/state/summary') {
        return new Response('{}', { status: 401 });
      }
      if (url === '/api/security/status') {
        return new Response(
          JSON.stringify({
            hasAuthentication: true,
            hasProxyAuth: true,
            proxyAuthUsername: 'proxy-operator',
          }),
          { status: 200 },
        );
      }
      if (url === '/api/state') {
        return new Response('{}', { status: 401 });
      }
      throw new Error(`Unhandled apiFetch URL: ${url}`);
    });

    const { hookState, dispose } = mountHook();

    await waitFor(() => {
      expect(hookState.isLoading()).toBe(false);
    });

    expect(hookState.needsAuth()).toBe(true);
    expect(hookState.enhancedStore()).toBeNull();
    expect(orgsListMock).not.toHaveBeenCalled();
    expect(apiFetchMock.mock.calls.filter(([url]) => url === '/api/state/summary')).toHaveLength(1);
    expect(apiFetchMock.mock.calls.filter(([url]) => url === '/api/state')).toHaveLength(0);

    dispose();
  });

  it('resolves navigation before websocket data without pulling the full state', async () => {
    const bootstrapResource: Resource = {
      id: 'pve-1',
      name: 'pve-1',
      displayName: 'pve-1',
      type: 'agent',
      platformId: 'pve-1',
      platformType: 'proxmox-pve',
      sourceType: 'api',
      sources: ['proxmox'],
      status: 'online',
      lastSeen: 1_700_000_000_000,
    };
    apiFetchMock.mockImplementation(async (url: string) => {
      if (url === '/api/state/summary') {
        return new Response(
          JSON.stringify({ activeAlerts: 0, nodes: 0, vms: 0, containers: 0, dockerHosts: [] }),
          { status: 200 },
        );
      }
      if (url === '/api/security/status') {
        return new Response(JSON.stringify({ hasAuthentication: true }), { status: 200 });
      }
      if (url === '/api/state') {
        return new Response(
          JSON.stringify({
            resources: [bootstrapResource],
            lastUpdate: 1_700_000_000_000,
          }),
          { status: 200 },
        );
      }
      if (url === '/api/health') {
        return new Response('{}', { status: 200 });
      }
      throw new Error(`Unhandled apiFetch URL: ${url}`);
    });

    const { hookState, dispose } = mountHook();

    await waitFor(() => {
      expect(hookState.platformAdmission()).not.toBeNull();
    });
    // The shell used to render this window from a full-state payload. It now
    // resolves navigation from the admission facet and holds no estate of its
    // own until the socket delivers one.
    expect(hookState.state().resources).toEqual([]);
    expect(hookState.runtimeStateResolved()).toBe(false);
    expect(hookState.enhancedStore()?.initialDataReceived()).toBe(false);
    expect(apiFetchMock.mock.calls.filter(([url]) => url === '/api/state/summary')).toHaveLength(1);
    expect(apiFetchMock.mock.calls.filter(([url]) => url === '/api/state')).toHaveLength(0);

    dispose();
  });

  it.each([
    [false, 'waiting-for-data', 'warning'],
    [true, 'connected', 'healthy'],
  ] as const)(
    'treats an open socket with stats and resources=[] as resolved only when the resource snapshot has arrived (%s)',
    async (snapshotReceived, kind, tone) => {
      const tick = 1_700_000_000_000;
      websocketState = makeWebSocketState({ lastUpdate: tick });
      websocketConnected = true;
      websocketInitialDataReceived = true;
      websocketResourceSnapshotReceived = snapshotReceived;
      const { hookState, dispose } = mountHook();

      await waitFor(() => expect(hookState.connected()).toBe(true));
      expect(hookState.runtimeStateResolved()).toBe(snapshotReceived);
      expect(hookState.connectionStatus()).toMatchObject({ kind, tone });
      expect(hookState.state().lastUpdate).toBe(tick);
      expect(Boolean(hookState.lastUpdateText())).toBe(snapshotReceived);
      dispose();
    },
  );

  it('keeps retained server resource state available during a transient WebSocket reconnect', async () => {
    const retainedResource: Resource = {
      id: 'truenas-1',
      name: 'truenas-1',
      displayName: 'truenas-1',
      type: 'agent',
      platformId: 'truenas-1',
      platformType: 'truenas',
      sourceType: 'api',
      sources: ['truenas'],
      status: 'online',
      lastSeen: 1_700_000_000_000,
    };
    websocketState = makeWebSocketState({
      resources: [retainedResource],
      lastUpdate: 1_700_000_000_000,
    });
    websocketConnected = false;
    websocketReconnecting = true;
    websocketInitialDataReceived = false;
    apiFetchMock.mockImplementation(async (url: string) => {
      if (url === '/api/state/summary') {
        return new Response(
          JSON.stringify({ activeAlerts: 0, nodes: 0, vms: 0, containers: 0, dockerHosts: [] }),
          { status: 200 },
        );
      }
      if (url === '/api/security/status') {
        return new Response(
          JSON.stringify({
            hasAuthentication: true,
            ssoEnabled: true,
            ssoSessionUsername: 'sso:oidc:test:operator',
          }),
          { status: 200 },
        );
      }
      if (url === '/api/state') {
        return new Response('{}', { status: 200 });
      }
      if (url === '/api/health') {
        return new Response('{}', { status: 200 });
      }
      throw new Error(`Unhandled apiFetch URL: ${url}`);
    });

    // This hook-only fixture has no DOM transition to poll. Wait for its
    // actual acquisition boundary, then check every retained-state contract.
    // A bootstrap that never acquires the store still hits the normal deadline.
    const acquired = new Promise<void>((resolve) => {
      onStoreAcquired = resolve;
    });
    const { hookState, dispose } = mountHook();
    await acquired;

    expect(hookState.needsAuth()).toBe(false);
    expect(hookState.reconnecting()).toBe(true);
    expect(hookState.enhancedStore()?.initialDataReceived()).toBe(false);
    expect(hookState.runtimeStateResolved()).toBe(true);
    expect(hookState.state().resources).toEqual([retainedResource]);
    expect(apiFetchMock.mock.calls.filter(([url]) => url === '/api/state/summary')).toHaveLength(1);
    expect(apiFetchMock.mock.calls.filter(([url]) => url === '/api/state')).toHaveLength(0);

    dispose();
  });

  it('does not mistake alert-only reconnect recovery for an empty resource snapshot', async () => {
    websocketState = makeWebSocketState({
      activeAlerts: [{ id: 'recovered-alert' } as State['activeAlerts'][number]],
    });
    websocketConnected = false;
    websocketReconnecting = true;
    websocketInitialDataReceived = false;
    const { hookState, dispose } = mountHook();
    await waitFor(() => expect(hookState.enhancedStore()).not.toBeNull());
    expect(hookState.state().activeAlerts).toHaveLength(1);
    expect(hookState.runtimeStateResolved()).toBe(false);
    dispose();
  });

  it('distinguishes an evidence-free first load from an authenticated empty estate', async () => {
    // The distinction still matters: an estate with nothing in it must resolve
    // to "no platform pages", not sit unresolved forever. It is now answered by
    // the admission facet rather than by a full-state payload arriving.
    let resolveAdmission: ((value: unknown) => void) | undefined;
    const pendingAdmission = new Promise((resolve) => {
      resolveAdmission = resolve;
    });
    apiFetchJSONMock.mockImplementation(async (url: string) => {
      if (url.startsWith('/api/resources')) {
        return pendingAdmission;
      }
      throw new Error(`Unhandled apiFetchJSON URL: ${url}`);
    });

    const { hookState, dispose } = mountHook();

    await waitFor(() => {
      expect(apiFetchMock.mock.calls.some(([url]) => url === '/api/state/summary')).toBe(true);
    });
    // Nothing has answered yet: no estate, and no admission to navigate by.
    expect(hookState.runtimeStateResolved()).toBe(false);
    expect(hookState.platformAdmission()).toBeNull();

    resolveAdmission?.({
      aggregations: {
        platformAdmission: {
          proxmox: false,
          docker: false,
          kubernetes: false,
          truenas: false,
          vmware: false,
          standalone: false,
          availability: false,
        },
      },
    });

    await waitFor(() => {
      expect(hookState.platformAdmission()).not.toBeNull();
      expect(hookState.isLoading()).toBe(false);
    });
    // An authenticated empty estate: admitted nothing, which is a resolved
    // answer rather than an absent one.
    expect(Object.values(hookState.platformAdmission()!)).toEqual([
      false,
      false,
      false,
      false,
      false,
      false,
      false,
    ]);
    expect(hookState.state().resources).toEqual([]);

    dispose();
  });

  it('skips commercial posture bootstrap when upgrade prompts are hidden', async () => {
    apiFetchMock.mockImplementation(async (url: string) => {
      if (url === '/api/state/summary') {
        return new Response(
          JSON.stringify({ activeAlerts: 0, nodes: 0, vms: 0, containers: 0, dockerHosts: [] }),
          { status: 200 },
        );
      }
      if (url === '/api/security/status') {
        return new Response(
          JSON.stringify({
            hasAuthentication: true,
            presentationPolicy: {
              demoMode: false,
              readOnly: false,
              hideCommercial: false,
              hideUpgrade: true,
            },
          }),
          { status: 200 },
        );
      }
      if (url === '/api/state') {
        return new Response('{}', { status: 200 });
      }
      if (url === '/api/health') {
        return new Response('{}', { status: 200 });
      }
      throw new Error(`Unhandled apiFetch URL: ${url}`);
    });

    const { dispose } = mountHook();

    await flushAsync();
    await flushAsync();

    expect(loadCommercialPostureMock).not.toHaveBeenCalled();

    dispose();
  });

  it('loads commercial posture during bootstrap when upgrade prompts are allowed', async () => {
    apiFetchMock.mockImplementation(async (url: string) => {
      if (url === '/api/state/summary') {
        return new Response(
          JSON.stringify({ activeAlerts: 0, nodes: 0, vms: 0, containers: 0, dockerHosts: [] }),
          { status: 200 },
        );
      }
      if (url === '/api/security/status') {
        return new Response(
          JSON.stringify({
            hasAuthentication: true,
            presentationPolicy: {
              demoMode: false,
              readOnly: false,
              hideCommercial: false,
              hideUpgrade: false,
            },
          }),
          { status: 200 },
        );
      }
      if (url === '/api/state') {
        return new Response('{}', { status: 200 });
      }
      if (url === '/api/health') {
        return new Response('{}', { status: 200 });
      }
      throw new Error(`Unhandled apiFetch URL: ${url}`);
    });

    const { dispose } = mountHook();

    await waitFor(() => {
      expect(loadCommercialPostureMock).toHaveBeenCalledOnce();
    });

    dispose();
  });

  it('reads platform admission from the canonical resource contract during bootstrap', async () => {
    const { dispose, hookState } = mountHook();

    await waitFor(() => {
      expect(hookState.platformAdmission()).not.toBeNull();
    });

    // A one-resource request answers it: navigation must not need an
    // estate-sized payload to know which platform pages exist.
    expect(apiFetchJSONMock).toHaveBeenCalledWith('/api/resources?page=1&limit=1');
    expect(hookState.platformAdmission()).toMatchObject({ proxmox: true, standalone: false });

    dispose();
  });

  it('rejects a partial admission payload rather than hiding platforms', async () => {
    apiFetchJSONMock.mockResolvedValue({
      aggregations: { platformAdmission: { proxmox: true, docker: false } },
    });
    const { dispose, hookState } = mountHook();

    await waitFor(() => {
      expect(apiFetchJSONMock).toHaveBeenCalled();
    });
    await flushAsync();

    // A missing flag would read as a hidden platform, which is
    // indistinguishable from a real absence, so the facet is discarded.
    expect(hookState.platformAdmission()).toBeNull();

    dispose();
  });

  it('drops the previous tenant admission when the organization changes', async () => {
    isMultiTenantEnabledMock.mockReturnValue(true);
    orgsListMock.mockResolvedValue([
      { id: 'default', displayName: 'Default' },
      { id: 'acme', displayName: 'Acme' },
    ]);
    const { dispose, hookState } = mountHook();

    await waitFor(() => {
      expect(hookState.platformAdmission()).not.toBeNull();
    });

    apiFetchJSONMock.mockImplementation(async () => ({
      aggregations: {
        platformAdmission: {
          proxmox: false,
          docker: true,
          kubernetes: false,
          truenas: false,
          vmware: false,
          standalone: false,
          availability: false,
        },
      },
    }));

    await waitFor(() => {
      expect(hookState.organizations().some((org) => org.id === 'acme')).toBe(true);
    });

    // Switch to whichever tenant is not already active, so this exercises a
    // real switch rather than the no-op early return.
    const nextOrg = hookState.activeOrgID() === 'acme' ? 'default' : 'acme';
    aiAvailabilityRefreshMock.mockClear();
    hookState.handleOrgSwitch(nextOrg);

    // Cleared synchronously, before the replacement can arrive: anything that
    // renders between the switch and the refetch must not see the outgoing
    // tenant's platform tabs.
    expect(hookState.platformAdmission()).toBeNull();
    // The incoming tenant decides whether Patrol entry points show, and the
    // outgoing tenant's answer is dropped first.
    expect(aiAvailabilityClearMock).toHaveBeenCalledTimes(1);
    expect(aiAvailabilityRefreshMock).toHaveBeenCalledTimes(1);

    await waitFor(() => {
      expect(hookState.platformAdmission()).toMatchObject({ docker: true, proxmox: false });
    });

    dispose();
  });

  it('retains valid admission after a failed reconnect refresh and accepts later empty admission', async () => {
    const eventsModule = await import('@/stores/events');
    const { dispose, hookState } = mountHook();
    await waitFor(() => expect(hookState.platformAdmission()).not.toBeNull());
    const admitted = hookState.platformAdmission();
    const reconnect = (eventsModule.eventBus.on as ReturnType<typeof vi.fn>).mock.calls.find(
      ([event]) => event === 'websocket_reconnected',
    )![1] as () => void;
    apiFetchJSONMock.mockRejectedValue(new Error('503 admission unavailable'));
    reconnect();
    await flushAsync();
    expect(hookState.platformAdmission()).toEqual(admitted);

    const empty = {
      proxmox: false,
      docker: false,
      kubernetes: false,
      truenas: false,
      vmware: false,
      standalone: false,
      availability: false,
    };
    apiFetchJSONMock.mockResolvedValue({ aggregations: { platformAdmission: empty } });
    reconnect();
    await waitFor(() => expect(hookState.platformAdmission()).toEqual(empty));
    dispose();
  });

  it('does not retain outgoing tenant admission if the new tenant request fails', async () => {
    isMultiTenantEnabledMock.mockReturnValue(true);
    orgsListMock.mockResolvedValue([
      { id: 'default', displayName: 'Default' },
      { id: 'acme', displayName: 'Acme' },
    ]);
    const { dispose, hookState } = mountHook();
    await waitFor(() => {
      expect(hookState.platformAdmission()).not.toBeNull();
      expect(hookState.organizations().some((org) => org.id === 'acme')).toBe(true);
    });
    apiFetchJSONMock.mockRejectedValue(new Error('503 admission unavailable'));
    hookState.handleOrgSwitch(hookState.activeOrgID() === 'acme' ? 'default' : 'acme');
    expect(hookState.platformAdmission()).toBeNull();
    await flushAsync();
    expect(hookState.platformAdmission()).toBeNull();
    dispose();
  });

  it.each(['failed', 'successful', 'pending'] as const)(
    'ignores an outgoing tenant refresh after a %s tenant switch request',
    async (completion) => {
      isMultiTenantEnabledMock.mockReturnValue(true);
      orgsListMock.mockResolvedValue([
        { id: 'default', displayName: 'Default' },
        { id: 'acme', displayName: 'Acme' },
      ]);
      const eventsModule = await import('@/stores/events');
      const { dispose, hookState } = mountHook();
      await waitFor(() => {
        expect(hookState.platformAdmission()).not.toBeNull();
        expect(hookState.organizations().some((org) => org.id === 'acme')).toBe(true);
      });
      const outgoing = hookState.platformAdmission();
      const admissionPath = '/api/resources?page=1&limit=1';
      const admissionReadCount = () =>
        apiFetchJSONMock.mock.calls.filter(([path]) => path === admissionPath).length;
      const initialReads = admissionReadCount();
      let finishOutgoing!: (value: unknown) => void;
      apiFetchJSONMock.mockImplementationOnce(
        () =>
          new Promise((resolve) => {
            finishOutgoing = resolve;
          }),
      );
      const reconnect = (eventsModule.eventBus.on as ReturnType<typeof vi.fn>).mock.calls.find(
        ([event]) => event === 'websocket_reconnected',
      )![1] as () => void;
      reconnect();
      expect(admissionReadCount()).toBe(initialReads + 1);
      const emptyAdmission = Object.fromEntries(Object.keys(outgoing!).map((key) => [key, false]));
      let finishIncoming: ((value: unknown) => void) | undefined;
      const originalRead = apiFetchJSONMock.getMockImplementation()!;
      apiFetchJSONMock.mockImplementation((url: string) => {
        if (url !== admissionPath) return originalRead(url);
        if (completion === 'failed') return Promise.reject(new Error('503 admission unavailable'));
        if (completion === 'successful')
          return Promise.resolve({ aggregations: { platformAdmission: emptyAdmission } });
        return new Promise((resolve) => {
          finishIncoming = resolve;
        });
      });
      hookState.handleOrgSwitch(hookState.activeOrgID() === 'acme' ? 'default' : 'acme');
      expect(admissionReadCount()).toBe(initialReads + 2);
      await flushAsync();
      expect(hookState.platformAdmission()).toEqual(
        completion === 'successful' ? emptyAdmission : null,
      );
      finishOutgoing({ aggregations: { platformAdmission: outgoing } });
      await flushAsync();
      expect(hookState.platformAdmission()).toEqual(
        completion === 'successful' ? emptyAdmission : null,
      );
      if (completion === 'pending') {
        expect(finishIncoming).toBeTypeOf('function');
        finishIncoming?.({ aggregations: { platformAdmission: emptyAdmission } });
        await waitFor(() => expect(hookState.platformAdmission()).toEqual(emptyAdmission));
      }
      dispose();
    },
  );

  it('leaves admission unresolved when the first request fails', async () => {
    apiFetchJSONMock.mockRejectedValue(new Error('503 admission unavailable'));
    const { dispose, hookState } = mountHook();
    await waitFor(() => expect(apiFetchJSONMock).toHaveBeenCalled());
    await flushAsync();
    expect(hookState.platformAdmission()).toBeNull();
    dispose();
  });

  it('refreshes admission when the websocket reconnects', async () => {
    const eventsModule = await import('@/stores/events');
    const { dispose } = mountHook();

    await waitFor(() => {
      expect(apiFetchJSONMock).toHaveBeenCalled();
    });

    const reconnectHandler = (eventsModule.eventBus.on as ReturnType<typeof vi.fn>).mock.calls.find(
      ([event]) => event === 'websocket_reconnected',
    )?.[1] as (() => void) | undefined;
    expect(reconnectHandler).toBeTypeOf('function');

    const before = apiFetchJSONMock.mock.calls.length;
    // The estate can gain or lose a platform while the socket is down.
    reconnectHandler!();
    await waitFor(() => {
      expect(apiFetchJSONMock.mock.calls.length).toBeGreaterThan(before);
    });

    dispose();
  });

  it('skips the protected state bootstrap probe on the login route until a local auth hint exists', async () => {
    window.history.replaceState({}, '', '/login');
    hasStoredAuthSessionMock.mockReturnValue(false);

    const { hookState, dispose } = mountHook();

    await flushAsync();
    await flushAsync();

    expect(apiFetchMock.mock.calls.some(([url]) => url === '/api/state/summary')).toBe(false);
    expect(hookState.needsAuth()).toBe(true);

    dispose();
  });

  it('skips the protected state bootstrap probe on the root login entrypoint until a local auth hint exists', async () => {
    window.history.replaceState({}, '', '/');
    hasStoredAuthSessionMock.mockReturnValue(false);

    const { hookState, dispose } = mountHook();

    await flushAsync();
    await flushAsync();

    expect(apiFetchMock.mock.calls.some(([url]) => url === '/api/state/summary')).toBe(false);
    expect(hookState.needsAuth()).toBe(true);

    dispose();
  });

  it('keeps the protected state bootstrap probe on the login route once a local auth hint exists', async () => {
    window.history.replaceState({}, '', '/login');
    hasStoredAuthSessionMock.mockReturnValue(false);
    window.sessionStorage.setItem('pulse_auth_user', 'demo');

    const { dispose } = mountHook();

    await flushAsync();
    await flushAsync();

    expect(apiFetchMock.mock.calls.some(([url]) => url === '/api/state/summary')).toBe(true);

    dispose();
  });

  it('keeps the protected state bootstrap probe on the login route for a remembered login after the tab closed', async () => {
    // Remember-me sessions ride an HttpOnly cookie with no per-tab artifacts, so
    // the remembered username is the only hint left (issue #1531).
    window.history.replaceState({}, '', '/login');
    hasStoredAuthSessionMock.mockReturnValue(false);
    window.localStorage.setItem('pulse_remembered_login_username', 'demo');

    try {
      const { dispose } = mountHook();

      await flushAsync();
      await flushAsync();

      expect(apiFetchMock.mock.calls.some(([url]) => url === '/api/state/summary')).toBe(true);

      dispose();
    } finally {
      window.localStorage.removeItem('pulse_remembered_login_username');
    }
  });

  it('surfaces a stalled-updates warning when /api/health reports websocketStateStalled while connected and recovers when cleared', async () => {
    vi.useFakeTimers();
    try {
      let stalled = false;
      websocketState = makeWebSocketState({ lastUpdate: 1_700_000_000_000 });
      websocketConnected = true;
      websocketInitialDataReceived = true;
      websocketResourceSnapshotReceived = true;
      apiFetchMock.mockImplementation(async (url: string) => {
        if (url === '/api/state/summary') {
          return new Response(
            JSON.stringify({ activeAlerts: 0, nodes: 0, vms: 0, containers: 0, dockerHosts: [] }),
            { status: 200 },
          );
        }
        if (url === '/api/security/status') {
          return new Response(JSON.stringify({ hasAuthentication: true }), { status: 200 });
        }
        if (url === '/api/health') {
          return new Response(
            JSON.stringify({
              status: 'healthy',
              dependencies: { monitor: true, scheduler: true, websocket: true },
              ...(stalled ? { websocketStateStalled: true } : {}),
            }),
            { status: 200 },
          );
        }
        throw new Error(`Unhandled apiFetch URL: ${url}`);
      });

      const { hookState, dispose } = mountHook();
      await flushAsync();
      await flushAsync();

      expect(hookState.connectionStatus()).toMatchObject({
        kind: 'connected',
        label: 'Connected',
        tone: 'healthy',
      });

      stalled = true;
      await vi.advanceTimersByTimeAsync(30_000);
      await flushAsync();

      expect(hookState.connectionStatus()).toEqual({
        kind: 'state-stalled',
        label: 'Updates stalled',
        detail: 'Backend is reachable, but live dashboard state updates are stalled.',
        tone: 'warning',
      });

      stalled = false;
      await vi.advanceTimersByTimeAsync(30_000);
      await flushAsync();

      expect(hookState.connectionStatus()).toMatchObject({
        kind: 'connected',
        label: 'Connected',
        tone: 'healthy',
      });

      dispose();
    } finally {
      vi.useRealTimers();
    }
  });

  it.each([
    { connected: true, snapshotReceived: false, reconnecting: false, label: 'waiting for data' },
    { connected: false, snapshotReceived: false, reconnecting: true, label: 'reconnecting' },
    {
      connected: false,
      snapshotReceived: false,
      reconnecting: false,
      label: 'disconnected socket',
    },
  ])(
    'prefers the stalled-updates warning over $label when /api/health reports websocketStateStalled',
    async ({ connected, snapshotReceived, reconnecting }) => {
      websocketState = makeWebSocketState();
      websocketConnected = connected;
      websocketReconnecting = reconnecting;
      websocketInitialDataReceived = snapshotReceived;
      websocketResourceSnapshotReceived = snapshotReceived;
      apiFetchMock.mockImplementation(async (url: string) => {
        if (url === '/api/state/summary') {
          return new Response(
            JSON.stringify({ activeAlerts: 0, nodes: 0, vms: 0, containers: 0, dockerHosts: [] }),
            { status: 200 },
          );
        }
        if (url === '/api/security/status') {
          return new Response(JSON.stringify({ hasAuthentication: true }), { status: 200 });
        }
        if (url === '/api/health') {
          return new Response(JSON.stringify({ status: 'healthy', websocketStateStalled: true }), {
            status: 200,
          });
        }
        throw new Error(`Unhandled apiFetch URL: ${url}`);
      });

      const { hookState, dispose } = mountHook();
      await waitFor(() => {
        expect(hookState.connectionStatus()).toMatchObject({
          kind: 'state-stalled',
          label: 'Updates stalled',
          tone: 'warning',
        });
      });
      dispose();
    },
  );

  it('keeps offline states ahead of stalled when /api/health returns 503', async () => {
    websocketState = makeWebSocketState();
    websocketConnected = false;
    websocketReconnecting = true;
    apiFetchMock.mockImplementation(async (url: string) => {
      if (url === '/api/state/summary') {
        return new Response(
          JSON.stringify({ activeAlerts: 0, nodes: 0, vms: 0, containers: 0, dockerHosts: [] }),
          { status: 200 },
        );
      }
      if (url === '/api/security/status') {
        return new Response(JSON.stringify({ hasAuthentication: true }), { status: 200 });
      }
      if (url === '/api/health') {
        return new Response(JSON.stringify({ status: 'unhealthy', websocketStateStalled: true }), {
          status: 503,
        });
      }
      throw new Error(`Unhandled apiFetch URL: ${url}`);
    });

    const { hookState, dispose } = mountHook();
    await waitFor(() => {
      expect(hookState.backendHealthy()).toBe(false);
      expect(hookState.connectionStatus()).toMatchObject({
        kind: 'reconnecting',
        tone: 'offline',
      });
    });
    dispose();
  });

  describe.each([false, true])('health payload after stalled=%s', (previouslyStalled) => {
    it.each([
      { label: 'HTML gateway body', body: '<html>Temporary gateway page</html>' },
      { label: 'empty body', body: '' },
      { label: 'null', body: 'null' },
      { label: 'primitive', body: 'true' },
      { label: 'array', body: '[]' },
      { label: 'missing flag', body: '{}' },
      { label: 'generic healthy response', body: '{"status":"healthy"}' },
      { label: 'no hub', body: '{"status":"healthy","dependencies":{"websocket":false}}' },
      { label: 'explicit false', body: '{"websocketStateStalled":false}', recovery: true },
      { label: 'string true', body: '{"websocketStateStalled":"true"}' },
      { label: 'numeric true', body: '{"websocketStateStalled":1}' },
      { label: 'object flag', body: '{"websocketStateStalled":{}}' },
      { label: 'failed HTTP read', body: '{"websocketStateStalled":false}', status: 503 },
      { label: 'transport failure', body: '', transportFailure: true },
    ])(
      'does not infer a stall or recovery from $label',
      async ({ body, recovery, status = 200, transportFailure }) => {
        vi.useFakeTimers();
        const original = apiFetchMock.getMockImplementation()!;
        let healthReads = 0;
        websocketConnected = true;
        websocketInitialDataReceived = true;
        websocketResourceSnapshotReceived = true;
        apiFetchMock.mockImplementation((url, options) => {
          if (url !== '/api/health') return original(url, options);
          healthReads += 1;
          if (healthReads === 2 && transportFailure) {
            return Promise.reject(new TypeError('Network unavailable'));
          }
          return Promise.resolve(
            new Response(
              healthReads === 1
                ? JSON.stringify({ websocketStateStalled: previouslyStalled })
                : body,
              { status: healthReads === 1 ? 200 : status },
            ),
          );
        });
        const { hookState, dispose } = mountHook();
        try {
          // Let the whole startup finish, however many promises it chains.
          await vi.advanceTimersByTimeAsync(0);
          // Establish the previous state before changing the response. Otherwise
          // a default false could make this pass without reading either body.
          expect(healthReads).toBe(1);
          expect(hookState.connectionStatus().kind).toBe(
            previouslyStalled ? 'state-stalled' : 'connected',
          );
          await vi.advanceTimersByTimeAsync(30_000);
          expect(healthReads).toBe(2);
          expect(hookState.backendHealthy()).toBe(status === 200 && !transportFailure);
          expect(hookState.connectionStatus().kind).toBe(
            previouslyStalled && !recovery ? 'state-stalled' : 'connected',
          );
          // A readable, explicit stall still wins on the following poll. The
          // malformed-body fallback must not disable later warnings altogether.
          apiFetchMock.mockImplementation((url, options) =>
            url === '/api/health'
              ? Promise.resolve(new Response('{"websocketStateStalled":true}', { status: 200 }))
              : original(url, options),
          );
          await vi.advanceTimersByTimeAsync(30_000);
          expect(hookState.connectionStatus()).toMatchObject({
            kind: 'state-stalled',
            tone: 'warning',
          });
        } finally {
          dispose();
          vi.useRealTimers();
        }
      },
    );
  });

  it('ignores a late stalled /api/health response that resolves after sign-out', async () => {
    let resolveHealth!: (response: Response) => void;
    websocketState = makeWebSocketState({ lastUpdate: 1_700_000_000_000 });
    websocketConnected = true;
    websocketInitialDataReceived = true;
    websocketResourceSnapshotReceived = true;
    apiFetchMock.mockImplementation(async (url: string) => {
      if (url === '/api/state/summary') {
        return new Response(
          JSON.stringify({ activeAlerts: 0, nodes: 0, vms: 0, containers: 0, dockerHosts: [] }),
          { status: 200 },
        );
      }
      if (url === '/api/security/status') {
        return new Response(JSON.stringify({ hasAuthentication: true }), { status: 200 });
      }
      if (url === '/api/logout') {
        return new Response(JSON.stringify({ success: true }), { status: 200 });
      }
      if (url === '/api/health') {
        return new Promise<Response>((resolve) => {
          resolveHealth = resolve;
        });
      }
      throw new Error(`Unhandled apiFetch URL: ${url}`);
    });

    const { hookState, dispose } = mountHook();
    await waitFor(() => expect(resolveHealth).toBeTypeOf('function'));

    await hookState.handleLogout();
    resolveHealth(
      new Response(JSON.stringify({ status: 'healthy', websocketStateStalled: true }), {
        status: 200,
      }),
    );
    await flushAsync();

    expect(hookState.needsAuth()).toBe(true);
    expect(hookState.backendHealthy()).toBe(false);
    expect(hookState.connectionStatus()).toMatchObject({
      kind: 'disconnected',
      tone: 'offline',
    });

    dispose();
  });

  it('cancels an unfinished health request before the next poll and on disposal', async () => {
    vi.useFakeTimers();
    try {
      const signals: AbortSignal[] = [];
      const original = apiFetchMock.getMockImplementation()!;
      websocketConnected = true;
      websocketResourceSnapshotReceived = true;
      apiFetchMock.mockImplementation((url, options) => {
        if (url !== '/api/health') return original(url, options);
        signals.push((options as RequestInit).signal!);
        return new Promise<Response>(() => {});
      });
      const { dispose } = mountHook();
      await flushAsync();
      await flushAsync();
      expect(signals).toHaveLength(1);
      expect(signals[0]?.aborted).toBe(false);
      await vi.advanceTimersByTimeAsync(30_000);
      expect(signals).toHaveLength(2);
      expect(signals[0]?.aborted).toBe(true);
      expect(signals[1]?.aborted).toBe(false);
      dispose();
      expect(signals[1]?.aborted).toBe(true);
      await vi.advanceTimersByTimeAsync(60_000);
      expect(signals).toHaveLength(2);
    } finally {
      vi.useRealTimers();
    }
  });

  it('cancels a pending health body and ignores its late result without cancelling the replacement', async () => {
    vi.useFakeTimers();
    try {
      const signals: AbortSignal[] = [];
      let resolveBody!: (body: unknown) => void;
      let resolveReplacement!: (response: Response) => void;
      const original = apiFetchMock.getMockImplementation()!;
      websocketConnected = true;
      websocketResourceSnapshotReceived = true;
      apiFetchMock.mockImplementation((url, options) => {
        if (url !== '/api/health') return original(url, options);
        signals.push((options as RequestInit).signal!);
        if (signals.length === 1) {
          const response = new Response('{}', { status: 200 });
          vi.spyOn(response, 'json').mockImplementation(
            () =>
              new Promise((resolve) => {
                resolveBody = resolve;
              }),
          );
          return Promise.resolve(response);
        }
        return new Promise<Response>((resolve) => {
          resolveReplacement = resolve;
        });
      });
      const { hookState, dispose } = mountHook();
      await flushAsync();
      await flushAsync();
      expect(resolveBody).toBeTypeOf('function');
      await vi.advanceTimersByTimeAsync(30_000);
      expect(signals[0]?.aborted).toBe(true);
      resolveBody({ websocketStateStalled: true });
      await flushAsync();
      expect(hookState.connectionStatus().kind).toBe('connected');
      expect(signals[1]?.aborted).toBe(false);
      resolveReplacement(new Response(JSON.stringify({ websocketStateStalled: true })));
      await flushAsync();
      expect(hookState.connectionStatus().kind).toBe('state-stalled');
      dispose();
    } finally {
      vi.useRealTimers();
    }
  });

  it('aborts the health reader when sign-out retires the authenticated runtime', async () => {
    const signals: AbortSignal[] = [];
    const original = apiFetchMock.getMockImplementation()!;
    apiFetchMock.mockImplementation((url, options) => {
      if (url === '/api/health') {
        signals.push((options as RequestInit).signal!);
        return new Promise<Response>(() => {});
      }
      if (url === '/api/logout')
        return Promise.resolve(new Response(JSON.stringify({ success: true })));
      return original(url, options);
    });
    const { hookState, dispose } = mountHook();
    await waitFor(() => expect(signals).toHaveLength(1));
    await hookState.handleLogout();
    await flushAsync();
    expect(signals[0]?.aborted).toBe(true);
    dispose();
  });

  it('switches theme locally without calling /api/system/settings/update for non-admin, settings:read-only, or read-only sessions', async () => {
    const { hookState, dispose } = mountHook();
    await flushAsync();
    mocks.updateSystemSettings.mockClear();

    // 1. Org manager without instance systemSettingsRead
    syncSessionPresentationPolicy({
      requiresAuth: true,
      settingsCapabilities: { infrastructureRead: true, systemSettingsRead: false } as never,
    });
    await hookState.handleThemeChange('dark');
    expect(mocks.theme.persistThemePreference).toHaveBeenCalledWith('dark');
    expect(mocks.updateSystemSettings).not.toHaveBeenCalled();

    // 2. settings:read-only API token
    syncSessionPresentationPolicy({
      requiresAuth: true,
      tokenScopes: ['monitoring:read', 'settings:read'],
      settingsCapabilities: { systemSettingsRead: true } as never,
    });
    await hookState.handleThemeChange('light');
    expect(mocks.theme.persistThemePreference).toHaveBeenCalledWith('light');
    expect(mocks.updateSystemSettings).not.toHaveBeenCalled();

    // 3. Read-only presentation session
    syncSessionPresentationPolicy({
      requiresAuth: true,
      presentationPolicy: {
        readOnly: true,
        demoMode: true,
        hideCommercial: true,
        hideUpgrade: true,
      },
      settingsCapabilities: { systemSettingsRead: true } as never,
    });
    await hookState.handleThemeChange('system');
    expect(mocks.theme.persistThemePreference).toHaveBeenCalledWith('system');
    expect(mocks.updateSystemSettings).not.toHaveBeenCalled();

    // 4. Instance admin still persists theme to the server
    syncSessionPresentationPolicy({
      requiresAuth: true,
      presentationPolicy: {
        readOnly: false,
        demoMode: false,
        hideCommercial: false,
        hideUpgrade: false,
      },
      settingsCapabilities: { systemSettingsRead: true } as never,
    });
    await hookState.handleThemeChange('dark');
    expect(mocks.updateSystemSettings).toHaveBeenCalledTimes(1);
    expect(mocks.updateSystemSettings).toHaveBeenCalledWith({ theme: 'dark' });

    syncSessionPresentationPolicy(null);
    dispose();
  });

  it('skips /api/orgs, hides OrgSwitcher, and preserves stored org for API tokens lacking settings:read', async () => {
    isMultiTenantEnabledMock.mockReturnValue(true);
    getOrgIDMock.mockReturnValue('acme-prod');
    orgsListMock.mockRejectedValue(new Error('403 Forbidden'));
    apiFetchMock.mockImplementation((url) => {
      if (url === '/api/security/status') {
        return Promise.resolve(
          new Response(
            JSON.stringify({
              detailLevel: 'authenticated',
              hasAuthentication: true,
              requiresAuth: true,
              currentUsername: 'kiosk-token',
              tokenScopes: ['monitoring:read'],
              settingsCapabilities: {
                infrastructureRead: false,
                systemSettingsRead: false,
              },
            }),
          ),
        );
      }
      if (url === '/api/state/summary') {
        return Promise.resolve(new Response(JSON.stringify({ status: 'ok' })));
      }
      if (url === '/api/health') {
        return Promise.resolve(
          new Response(JSON.stringify({ status: 'healthy', dependencies: { websocket: true } })),
        );
      }
      return Promise.resolve(new Response(JSON.stringify({})));
    });

    const { hookState, dispose } = mountHook();
    await waitFor(() => expect(hookState.isLoading()).toBe(false));
    await flushAsync();

    expect(orgsListMock).not.toHaveBeenCalled();
    expect(setOrgIDMock).not.toHaveBeenCalledWith('default');
    expect(hookState.showOrgSwitcher()).toBe(false);
    expect(hookState.organizationListIssue()).toBeNull();
    expect(hookState.activeOrgID()).toBe('acme-prod');
    expect(hookState.organizations()).toEqual([{ id: 'acme-prod', displayName: 'acme-prod' }]);

    // Explicit retry and organizations_changed events must also stay silent without settings:read.
    hookState.retryOrganizationList();
    const orgsChangedHandler = mocks.eventBus.on.mock.calls.find(
      (call) => call[0] === 'organizations_changed',
    )?.[1] as (() => void) | undefined;
    orgsChangedHandler?.();
    await flushAsync();
    expect(orgsListMock).not.toHaveBeenCalled();
    expect(setOrgIDMock).not.toHaveBeenCalledWith('default');
    expect(hookState.organizationListIssue()).toBeNull();

    syncSessionPresentationPolicy(null);
    dispose();
  });

  it('leaves org selection unbound when getOrgID returns null for API tokens lacking settings:read', async () => {
    isMultiTenantEnabledMock.mockReturnValue(true);
    getOrgIDMock.mockReturnValue(null);
    orgsListMock.mockRejectedValue(new Error('403 Forbidden'));
    apiFetchMock.mockImplementation((url) => {
      if (url === '/api/security/status') {
        return Promise.resolve(
          new Response(
            JSON.stringify({
              detailLevel: 'authenticated',
              hasAuthentication: true,
              requiresAuth: true,
              currentUsername: 'kiosk-token',
              tokenScopes: ['monitoring:read'],
              settingsCapabilities: {
                infrastructureRead: false,
                systemSettingsRead: false,
              },
            }),
          ),
        );
      }
      if (url === '/api/state/summary') {
        return Promise.resolve(new Response(JSON.stringify({ status: 'ok' })));
      }
      if (url === '/api/health') {
        return Promise.resolve(
          new Response(JSON.stringify({ status: 'healthy', dependencies: { websocket: true } })),
        );
      }
      return Promise.resolve(new Response(JSON.stringify({})));
    });

    const { hookState, dispose } = mountHook();
    await waitFor(() => expect(hookState.isLoading()).toBe(false));
    await flushAsync();

    expect(orgsListMock).not.toHaveBeenCalled();
    expect(setOrgIDMock).not.toHaveBeenCalledWith('default');
    expect(setOrgIDMock).not.toHaveBeenCalled();
    expect(hookState.showOrgSwitcher()).toBe(false);
    expect(hookState.organizationListIssue()).toBeNull();
    expect(hookState.activeOrgID()).toBe('');
    expect(hookState.organizations()).toEqual([]);

    // Explicit retry and organizations_changed events must keep selection unbound and silent.
    hookState.retryOrganizationList();
    const orgsChangedHandler = mocks.eventBus.on.mock.calls.find(
      (call) => call[0] === 'organizations_changed',
    )?.[1] as (() => void) | undefined;
    orgsChangedHandler?.();
    await flushAsync();
    expect(orgsListMock).not.toHaveBeenCalled();
    expect(setOrgIDMock).not.toHaveBeenCalledWith('default');
    expect(setOrgIDMock).not.toHaveBeenCalled();
    expect(hookState.activeOrgID()).toBe('');
    expect(hookState.organizationListIssue()).toBeNull();

    syncSessionPresentationPolicy(null);
    dispose();
  });
});
