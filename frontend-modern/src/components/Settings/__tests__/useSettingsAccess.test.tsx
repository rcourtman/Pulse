import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest';
import { cleanup, fireEvent, render, renderHook, screen, waitFor } from '@solidjs/testing-library';
import { createSignal } from 'solid-js';
import { getActiveLocale, setActiveLocale } from '@/i18n';
import { useSettingsAccess } from '../useSettingsAccess';
import { SettingsPageShell } from '../SettingsPageShell';
import { useSettingsShellState } from '../useSettingsShellState';
import type { SettingsTab } from '../settingsNavigationModel';

const hasFeatureMock = vi.fn();
const runtimeCapabilitiesLoadedMock = vi.fn();
const isHostedModeEnabledMock = vi.fn();
const presentationPolicyHidesCommercialSurfacesMock = vi.fn();
const presentationPolicyHidesOrganizationSurfacesMock = vi.fn();
const presentationPolicyHidesUpgradePromptsMock = vi.fn();
const presentationPolicyIsDemoModeMock = vi.fn();
const presentationPolicyIsReadOnlyMock = vi.fn();
const sessionPresentationPolicyResolvedMock = vi.fn();
const shouldHideSettingsNavItemMock = vi.fn();
const shouldBlockSettingsRouteItemMock = vi.fn();
const apiFetchMock = vi.fn();

vi.mock('@/stores/license', () => ({
  hasFeature: (...args: unknown[]) => hasFeatureMock(...args),
  isHostedModeEnabled: (...args: unknown[]) => isHostedModeEnabledMock(...args),
  runtimeCapabilitiesLoaded: (...args: unknown[]) => runtimeCapabilitiesLoadedMock(...args),
  getRuntimeCapabilityBlock: () => undefined,
  isRuntimeCapabilityBlocked: () => false,
}));

vi.mock('@/stores/sessionPresentationPolicy', () => ({
  presentationPolicyHidesCommercialSurfaces: (...args: unknown[]) =>
    presentationPolicyHidesCommercialSurfacesMock(...args),
  presentationPolicyHidesOrganizationSurfaces: (...args: unknown[]) =>
    presentationPolicyHidesOrganizationSurfacesMock(...args),
  presentationPolicyHidesUpgradePrompts: (...args: unknown[]) =>
    presentationPolicyHidesUpgradePromptsMock(...args),
  presentationPolicyIsDemoMode: (...args: unknown[]) => presentationPolicyIsDemoModeMock(...args),
  presentationPolicyIsReadOnly: (...args: unknown[]) => presentationPolicyIsReadOnlyMock(...args),
  sessionPresentationPolicyResolved: (...args: unknown[]) =>
    sessionPresentationPolicyResolvedMock(...args),
  syncSessionPresentationPolicy: vi.fn(),
}));

vi.mock('../settingsNavVisibility', () => ({
  canMountSettingsPanel: (tab: string) =>
    ![
      'infrastructure-systems',
      'monitoring-availability',
      'system-ai',
      'system-ai-patrol',
      'system-ai-agents',
      'support-diagnostics',
      'support-reporting',
      'support-logs',
      'system-network',
      'system-updates',
      'system-recovery',
      'api',
      'security-auth',
      'security-sso',
      'security-roles',
      'security-users',
      'security-audit',
      'security-webhooks',
      'system-relay',
    ].includes(tab),
  shouldBlockSettingsRouteItem: (...args: unknown[]) => shouldBlockSettingsRouteItemMock(...args),
  shouldHideSettingsNavItem: (...args: unknown[]) => shouldHideSettingsNavItemMock(...args),
}));

vi.mock('@/utils/logger', () => ({
  logger: {
    debug: vi.fn(),
    error: vi.fn(),
  },
}));

vi.mock('@/utils/apiClient', () => ({
  apiFetch: (...args: unknown[]) => apiFetchMock(...args),
}));

function renderHarness(setActiveTabSpy: (tab: string) => void, initialTab = 'organization-access') {
  return render(() => {
    const [activeTab, setActiveTab] = createSignal(initialTab as never);
    useSettingsAccess({
      activeTab,
      setActiveTab: (tab) => {
        setActiveTabSpy(tab);
        setActiveTab(tab as never);
      },
      searchQuery: () => '',
    });
    return null;
  });
}

function renderSettingsSearch() {
  const [searchQuery, setSearchQuery] = createSignal('');
  const { result } = renderHook(() => {
    const [activeTab, setActiveTab] = createSignal<SettingsTab>('system-general');
    return useSettingsAccess({ activeTab, setActiveTab, searchQuery });
  });
  return (query: string) => {
    setSearchQuery(query);
    return result.filteredTabGroups().flatMap((group) => group.items.map((item) => item.id));
  };
}

describe('useSettingsAccess', () => {
  beforeEach(() => {
    hasFeatureMock.mockReset();
    runtimeCapabilitiesLoadedMock.mockReset();
    isHostedModeEnabledMock.mockReset();
    presentationPolicyHidesCommercialSurfacesMock.mockReset();
    presentationPolicyHidesOrganizationSurfacesMock.mockReset();
    presentationPolicyHidesUpgradePromptsMock.mockReset();
    presentationPolicyIsDemoModeMock.mockReset();
    presentationPolicyIsReadOnlyMock.mockReset();
    sessionPresentationPolicyResolvedMock.mockReset();
    shouldHideSettingsNavItemMock.mockReset();
    shouldBlockSettingsRouteItemMock.mockReset();
    apiFetchMock.mockReset();

    hasFeatureMock.mockImplementation((feature: string) => feature === 'multi_tenant');
    runtimeCapabilitiesLoadedMock.mockReturnValue(true);
    isHostedModeEnabledMock.mockReturnValue(false);
    presentationPolicyHidesCommercialSurfacesMock.mockReturnValue(false);
    presentationPolicyHidesOrganizationSurfacesMock.mockReturnValue(false);
    presentationPolicyHidesUpgradePromptsMock.mockReturnValue(true);
    presentationPolicyIsDemoModeMock.mockReturnValue(false);
    presentationPolicyIsReadOnlyMock.mockReturnValue(false);
    sessionPresentationPolicyResolvedMock.mockReturnValue(true);
    shouldHideSettingsNavItemMock.mockImplementation(
      (tab: string) => tab === 'organization-access',
    );
    shouldBlockSettingsRouteItemMock.mockReturnValue(false);
    apiFetchMock.mockResolvedValue({
      ok: true,
      json: async () => ({ settingsCapabilities: {} }),
    });
  });

  afterEach(() => {
    cleanup();
  });

  it('keeps a pressed nav item through refreshed capabilities and visibility', async () => {
    const [revision, setRevision] = createSignal(0);
    shouldHideSettingsNavItemMock.mockImplementation(
      (tab: string) => revision() >= 2 && tab === 'organization-billing',
    );
    hasFeatureMock.mockReturnValue(true);
    let menuOpen!: () => boolean;
    render(() => {
      const [activeTab, setActiveTab] = createSignal<SettingsTab>('organization-billing');
      const shell = useSettingsShellState({ activeTab });
      const access = useSettingsAccess({ activeTab, setActiveTab, searchQuery: shell.searchQuery });
      shell.setIsMobileMenuOpen(true);
      menuOpen = shell.isMobileMenuOpen;
      return (
        <SettingsPageShell
          headerMeta={shell.headerMeta}
          hasUnsavedChanges={() => false}
          activeTabSaveBehavior={() => undefined}
          saveSettings={vi.fn()}
          discardChanges={vi.fn()}
          isMobileMenuOpen={shell.isMobileMenuOpen}
          setIsMobileMenuOpen={shell.setIsMobileMenuOpen}
          sidebarCollapsed={shell.sidebarCollapsed}
          setSidebarCollapsed={shell.setSidebarCollapsed}
          searchQuery={shell.searchQuery}
          setSearchQuery={shell.setSearchQuery}
          filteredTabGroups={access.filteredTabGroups}
          flatTabs={access.flatTabs}
          activeTab={activeTab}
          setActiveTab={setActiveTab}
          isPro={() => true}
        >
          <div>Billing panel</div>
        </SettingsPageShell>
      );
    });
    const billing = await screen.findByRole('button', { name: 'Billing', current: 'page' });
    expect(billing).not.toBeDisabled();
    billing.focus();
    fireEvent.mouseDown(billing);

    setRevision(1);

    await waitFor(() => {
      expect(screen.getByRole('button', { name: 'Billing', current: 'page' })).toBe(billing);
    });
    expect(billing).toHaveFocus();
    fireEvent.mouseUp(billing);
    fireEvent.click(billing);
    expect(menuOpen()).toBe(false);

    setRevision(2);
    fireEvent.click(screen.getByRole('button', { name: 'Settings' }));
    expect(menuOpen()).toBe(true);
    await waitFor(() => {
      expect(screen.queryByRole('button', { name: 'Billing', current: 'page' })).toBeNull();
    });
  });

  it('keeps an explicit organization route active when the tab contract still allows it', async () => {
    const setActiveTabSpy = vi.fn();

    renderHarness(setActiveTabSpy);

    await waitFor(() => {
      expect(setActiveTabSpy).not.toHaveBeenCalled();
    });
  });

  it('falls back to General while the default capability is unresolved', async () => {
    const setActiveTabSpy = vi.fn();
    hasFeatureMock.mockReturnValue(false);
    shouldBlockSettingsRouteItemMock.mockImplementation(
      (tab: string) => tab === 'organization-access',
    );

    renderHarness(setActiveTabSpy);

    await waitFor(() => {
      expect(setActiveTabSpy).toHaveBeenCalledWith('system-general');
    });
  });

  it('prefers General over catalog order when admin-only routes are blocked', async () => {
    const setActiveTabSpy = vi.fn();
    hasFeatureMock.mockReturnValue(false);
    const blockedForNonAdmin = new Set([
      'organization-access',
      'infrastructure-systems',
      'monitoring-availability',
      'system-ai',
      'system-ai-patrol',
      'system-ai-agents',
      'support-diagnostics',
      'support-reporting',
      'support-logs',
      'system-network',
      'system-updates',
      'system-recovery',
      'api',
      'security-auth',
      'security-sso',
      'security-roles',
      'security-users',
      'security-audit',
      'security-webhooks',
      'system-relay',
    ]);
    shouldBlockSettingsRouteItemMock.mockImplementation((tab: string) =>
      blockedForNonAdmin.has(tab),
    );

    renderHarness(setActiveTabSpy);

    await waitFor(() => {
      expect(setActiveTabSpy).toHaveBeenCalledWith('system-general');
    });
    expect(setActiveTabSpy).not.toHaveBeenCalledWith('system-billing');
  });

  it('treats a failed security-status request as a resolved denial', async () => {
    const setActiveTabSpy = vi.fn();
    apiFetchMock.mockResolvedValue({ ok: false, status: 503 });
    shouldBlockSettingsRouteItemMock.mockImplementation(
      (tab: string, context: { settingsCapabilitiesResolved?: boolean }) =>
        tab === 'infrastructure-systems' && context.settingsCapabilitiesResolved === true,
    );

    renderHarness(setActiveTabSpy, 'infrastructure-systems');

    await waitFor(() => {
      expect(setActiveTabSpy).toHaveBeenCalledWith('system-general');
    });
  });

  it('deduplicates concurrent security-status loads', async () => {
    let resolveFetch!: (value: { ok: boolean; json: () => Promise<unknown> }) => void;
    apiFetchMock.mockReturnValue(
      new Promise((resolve) => {
        resolveFetch = resolve;
      }),
    );
    let access!: ReturnType<typeof useSettingsAccess>;
    render(() => {
      const [activeTab, setActiveTab] = createSignal('system-general' as never);
      access = useSettingsAccess({
        activeTab,
        setActiveTab: setActiveTab as never,
        searchQuery: () => '',
      });
      return null;
    });

    await waitFor(() => expect(apiFetchMock).toHaveBeenCalledTimes(1));
    const first = access.loadSecurityStatus();
    const second = access.loadSecurityStatus();
    expect(apiFetchMock).toHaveBeenCalledTimes(1);

    resolveFetch({ ok: true, json: async () => ({ settingsCapabilities: {} }) });
    await Promise.all([first, second]);
  });

  it('keeps direct feature-gated routes active when the panel owns the locked state', async () => {
    const setActiveTabSpy = vi.fn();
    hasFeatureMock.mockReturnValue(false);
    shouldHideSettingsNavItemMock.mockImplementation((tab: string) => tab === 'support-reporting');
    shouldBlockSettingsRouteItemMock.mockReturnValue(false);

    renderHarness(setActiveTabSpy, 'support-reporting');

    await waitFor(() => {
      expect(setActiveTabSpy).not.toHaveBeenCalled();
    });
  });

  it.each([
    ['Temperature unit', ['system-general']],
    ['unit temperature', ['system-general']],
    ['Dark theme', ['system-general']],
    ['Theme preference', ['system-general']],
    ['Diagnostics Health', ['support-diagnostics']],
    ['Availability   checks', ['monitoring-availability']],
    ['  CHECKS\tping  ', ['monitoring-availability']],
    ['cadence dark', ['system-general']],
    ['polling interval', ['system-general', 'system-recovery']],
    ['custom polling interval', ['system-general']],
    ['backup polling interval', ['system-recovery']],
    ['reverse proxy', ['system-network']],
    ['temperature proxy', []],
    ['dark theme missingword', []],
  ])('matches all terms of %j on the same visible page', (query, expected) => {
    expect(renderSettingsSearch()(query)).toEqual(expected);
  });

  it('cannot recover hidden pages by searching their labels or aliases', () => {
    shouldHideSettingsNavItemMock.mockImplementation((tab) => tab === 'system-recovery');
    const search = renderSettingsSearch();
    expect(search('polling interval')).toEqual(['system-general']);
    expect(search('backup polling interval')).toEqual([]);
    expect(search('privacy redaction')).toEqual([]);
  });

  it('uses localized labels alongside existing aliases when the locale changes', () => {
    const original = getActiveLocale();
    const search = renderSettingsSearch();
    try {
      setActiveLocale('es');
      expect(search('salud DIAGNÓSTICO')).toEqual(['support-diagnostics']);
      expect(search('Unidad de temperatura')).toEqual(['system-general']);
      expect(search('tema oscuro')).toEqual(['system-general']);
      expect(search('dark theme')).toEqual(['system-general']);
    } finally {
      setActiveLocale(original);
    }
  });

  it.each(['mcp', 'claude', 'opencode', 'connector', 'external agent'])(
    'sidebar search %j surfaces the Assistant page hosting the external-agent connector setup',
    async (query) => {
      shouldHideSettingsNavItemMock.mockReturnValue(false);
      let access!: ReturnType<typeof useSettingsAccess>;
      render(() => {
        const [activeTab, setActiveTab] = createSignal('system-ai-agents' as never);
        access = useSettingsAccess({
          activeTab,
          setActiveTab: setActiveTab as never,
          searchQuery: () => query,
        });
        return null;
      });

      await waitFor(() => {
        const matchedIds = access
          .filteredTabGroups()
          .flatMap((group) => group.items.map((item) => item.id));
        expect(matchedIds).toContain('system-ai-agents');
      });
    },
  );
});
