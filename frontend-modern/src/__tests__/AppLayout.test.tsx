import { cleanup, fireEvent, render, screen, waitFor, within } from '@solidjs/testing-library';
import { Route, Router, useNavigate } from '@solidjs/router';
import { afterEach, beforeEach, describe, expect, it, onTestFinished, vi } from 'vitest';
import type { State } from '@/types/api';
import { createSignal, type Accessor } from 'solid-js';
import type { AppConnectionStatus } from '@/useAppRuntimeState';
import type { Resource } from '@/types/resource';
import {
  AppLayout,
  resetPrimaryNavigationRouteMemory,
  sessionHasSettingsAccess,
} from '@/AppLayout';
import { isKioskMode, setKioskMode } from '@/utils/url';
import type { PlatformNavigationVisibility } from '@/features/platformNavigation/platformNavigationModel';
import { aiAvailabilityStore } from '@/stores/aiAvailability';
import {
  clearRuntimeBranding,
  updateRuntimeBrandingFromResponse,
  updateRuntimeDisplayFromResponse,
} from '@/stores/systemSettings';
import { SettingsAPI } from '@/api/settings';
import { PageHeader } from '@/components/shared/PageHeader';
import * as featureReleases from '@/utils/featureReleases';

HTMLElement.prototype.scrollIntoView = vi.fn();
window.scrollTo = vi.fn();

function setViewportWidth(width: number) {
  Object.defineProperty(window, 'innerWidth', {
    value: width,
    writable: true,
    configurable: true,
  });
  window.dispatchEvent(new Event('resize'));
}

const patrolFindingMockState = vi.hoisted(() => ({
  openCount: 0,
}));
const actionInboxMockState = vi.hoisted(() => ({
  pendingActionCount: 0,
}));
const patrolRoundsMockState = vi.hoisted(() => ({
  on: false,
  asked: false,
  enabled: true,
  completed_at: '2026-12-24T10:00:00Z',
  total: 3,
  resources: [] as { resource_id: string; name: string; issues: object[] }[],
}));
const preloadRouteModuleMock = vi.hoisted(() => vi.fn(() => Promise.resolve()));

vi.mock('@/stores/aiIntelligence', () => ({
  aiIntelligenceStore: {
    get patrolFindings() {
      return Array.from({ length: patrolFindingMockState.openCount }, (_, i) => ({
        id: `finding-${i}`,
        resourceId: `resource-${i}`,
        category: 'general',
        severity: 'warning',
        status: 'active',
      }));
    },
  },
}));

vi.mock('@/stores/patrolRounds', () => ({
  patrolRoundsStore: {
    use: () => {},
    on: () => patrolRoundsMockState.on,
    asked: () => patrolRoundsMockState.asked,
    rounds: () => (patrolRoundsMockState.on ? patrolRoundsMockState : null),
  },
}));

vi.mock('@/stores/actionInbox', () => ({
  actionInboxStore: {
    get pendingActionCount() {
      return actionInboxMockState.pendingActionCount;
    },
  },
}));

vi.mock('@/routing/routePreload', () => ({
  preloadRouteModule: preloadRouteModuleMock,
}));

const makeResource = (overrides: Partial<Resource>): Resource =>
  ({
    id: overrides.id ?? 'resource-1',
    name: overrides.name ?? overrides.id ?? 'resource-1',
    displayName: overrides.displayName ?? overrides.name ?? overrides.id ?? 'resource-1',
    type: overrides.type ?? 'agent',
    platformId: overrides.platformId ?? 'platform-1',
    platformType: overrides.platformType ?? 'agent',
    sourceType: overrides.sourceType ?? 'api',
    status: overrides.status ?? 'online',
    lastSeen: overrides.lastSeen ?? 1_700_000_000_000,
    ...overrides,
  }) as Resource;

const renderLayout = (
  resources: Resource[] = [],
  initialPath = '/settings/infrastructure',
  platformVisibility?: PlatformNavigationVisibility,
  tokenScopes: string[] = ['settings:read'],
  connectionStatus: Accessor<AppConnectionStatus> = () => ({
    kind: 'connected',
    label: 'Connected',
    detail: 'Backend and live data stream are connected.',
    tone: 'healthy',
  }),
  loggingOut: Accessor<boolean> = () => false,
  stateFrame?: Accessor<State>,
) => {
  window.history.replaceState({}, '', initialPath);
  const RouteStateProbe = () => {
    const navigate = useNavigate();
    return (
      <button
        type="button"
        onClick={() => navigate('/proxmox/overview?status=running', { replace: true })}
      >
        Set Proxmox running filter
      </button>
    );
  };
  const LayoutRoute = () => (
    <AppLayout
      connectionStatus={connectionStatus}
      lastUpdateText={() => ''}
      versionInfo={() =>
        ({
          version: '6.0.0-rc.2',
          channel: 'rc',
          isDevelopment: false,
          isDocker: false,
        }) as never
      }
      hasAuth={() => true}
      needsAuth={() => false}
      proxyAuthInfo={() => null}
      handleLogout={() => {}}
      isLoggingOut={loggingOut}
      state={
        stateFrame ??
        (() =>
          ({
            activeAlerts: [{ id: 'alert-1', level: 'warning', acknowledged: false }],
            resources,
          }) as unknown as State)
      }
      platformVisibility={platformVisibility ? () => platformVisibility : undefined}
      tokenScopes={() => tokenScopes}
      organizations={() => []}
      activeOrgID={() => 'default'}
      orgsLoading={() => false}
      organizationListIssue={() => null}
      onRetryOrganizationList={() => {}}
      showOrgSwitcher={() => false}
      onSwitchOrg={() => {}}
    >
      <div>Infrastructure body</div>
      <RouteStateProbe />
    </AppLayout>
  );
  return render(() => (
    <Router>
      <Route path="/settings/infrastructure" component={LayoutRoute} />
      <Route path="/proxmox/overview" component={LayoutRoute} />
      <Route path="/docker/overview" component={LayoutRoute} />
      <Route path="/standalone/*" component={LayoutRoute} />
      <Route path="/alerts" component={LayoutRoute} />
      <Route path="/actions" component={LayoutRoute} />
      <Route path="/patrol" component={LayoutRoute} />
      <Route path="/map" component={LayoutRoute} />
      <Route path="/summary" component={LayoutRoute} />
      <Route path="/start" component={LayoutRoute} />
      <Route path="/software-updates" component={LayoutRoute} />
    </Router>
  ));
};

describe('AppLayout navigation icons', () => {
  beforeEach(() => {
    setViewportWidth(1440);
    window.history.replaceState({}, '', '/settings/infrastructure');
    resetPrimaryNavigationRouteMemory();
    patrolFindingMockState.openCount = 0;
    patrolRoundsMockState.on = false;
    patrolRoundsMockState.asked = false;
    patrolRoundsMockState.resources = [];
    actionInboxMockState.pendingActionCount = 0;
    preloadRouteModuleMock.mockReset();
    preloadRouteModuleMock.mockResolvedValue(undefined);
    clearRuntimeBranding();
    aiAvailabilityStore.setEnabled(true);
  });

  afterEach(() => {
    aiAvailabilityStore.setEnabled(false);
    clearRuntimeBranding();
    cleanup();
    vi.unstubAllEnvs();
  });

  const getInfrastructureLink = (name: string) => {
    const desktopNav = screen.getByRole('navigation', { name: 'Primary navigation' });
    const infrastructureGroup = desktopNav.querySelector('[aria-label="Infrastructure"]');
    expect(infrastructureGroup).toBeTruthy();
    return within(infrastructureGroup as HTMLElement).getByRole('link', { name });
  };

  const platformResources = () => [
    makeResource({ id: 'pve-1', type: 'agent', platformType: 'proxmox-pve' }),
    makeResource({ id: 'docker-1', type: 'docker-host', platformType: 'docker' }),
  ];

  it('remembers the released VMs view as a Machines entry in a release build', () => {
    vi.stubEnv('DEV', false);
    renderLayout(
      [makeResource({ id: 'agent-1', type: 'agent', platformType: 'agent' })],
      '/standalone/vms/?host=agent-1',
    );

    const machines = getInfrastructureLink('Machines');
    expect(machines).toHaveAttribute('href', '/standalone/vms/?host=agent-1');
    expect(machines).toHaveAttribute('aria-current', 'page');
    expect(document.title).toBe('Machines · Pulse');
  });

  it('shows a new install only the way to its first system, and Settings', async () => {
    onTestFinished(() => updateRuntimeDisplayFromResponse({}));
    updateRuntimeDisplayFromResponse({ awaitingFirstSystem: true });
    const [state, setState] = createSignal({ activeAlerts: [], resources: [] } as unknown as State);
    renderLayout([], '/start', undefined, undefined, undefined, undefined, state);

    const navigation = await screen.findByRole('navigation', { name: 'Primary navigation' });
    const links = () =>
      within(navigation)
        .getAllByRole('link')
        .map((link) => link.textContent?.trim());
    expect(links()).toEqual(['Get started', 'Settings']);
    expect(screen.queryByRole('link', { name: 'Software updates' })).not.toBeInTheDocument();

    // A problem brings its page back, even before there is a system.
    setState({
      activeAlerts: [{ id: 'alert-1', level: 'critical', acknowledged: false }],
      resources: [],
    } as unknown as State);
    await waitFor(() =>
      expect(within(navigation).getByRole('link', { name: 'Alerts 1' })).toBeInTheDocument(),
    );
  });

  it('shows every page once the first system reports, and tells the server', async () => {
    const getRuntimeDisplay = vi.spyOn(SettingsAPI, 'getRuntimeDisplay').mockResolvedValue({});
    onTestFinished(() => {
      getRuntimeDisplay.mockRestore();
      updateRuntimeDisplayFromResponse({});
    });
    updateRuntimeDisplayFromResponse({ awaitingFirstSystem: true });
    renderLayout([makeResource({ id: 'pve', platformType: 'proxmox-pve' })]);

    const navigation = await screen.findByRole('navigation', { name: 'Primary navigation' });
    expect(within(navigation).getByRole('link', { name: 'Proxmox' })).toBeInTheDocument();
    expect(within(navigation).getByRole('link', { name: 'Alerts 1' })).toBeInTheDocument();
    expect(within(navigation).queryByText('Get started')).not.toBeInTheDocument();
    await waitFor(() => expect(getRuntimeDisplay).toHaveBeenCalledTimes(1));
  });

  it('leaves the extras of a new install out until they are added', async () => {
    onTestFinished(() => updateRuntimeDisplayFromResponse({}));
    updateRuntimeDisplayFromResponse({
      addedPages: { patrol: false, summary: false },
    });
    renderLayout([makeResource({ id: 'pve', platformType: 'proxmox-pve' })]);

    const navigation = await screen.findByRole('navigation', { name: 'Primary navigation' });
    const has = (name: string) => within(navigation).queryByRole('link', { name }) !== null;
    expect(['Proxmox', 'Alerts 1', 'Settings'].filter((name) => !has(name))).toEqual([]);
    expect(['Summary', 'Patrol'].filter(has)).toEqual([]);

    updateRuntimeDisplayFromResponse({
      addedPages: { patrol: true, summary: true },
    });
    await waitFor(() => expect(has('Summary')).toBe(true));
    expect(has('Patrol')).toBe(true);
  });

  it('keeps released Map and AI Patrol tabs available when simpleStart is on but Summary and Patrol without AI are off', async () => {
    const spy = vi
      .spyOn(featureReleases, 'isFeatureAvailable')
      .mockImplementation(
        (feature) => feature === 'simpleStart' || feature === 'infrastructureMap',
      );
    onTestFinished(() => {
      spy.mockRestore();
      updateRuntimeDisplayFromResponse({});
    });

    aiAvailabilityStore.setEnabled(true);
    updateRuntimeDisplayFromResponse({
      addedPages: { patrol: false, summary: false },
    });
    renderLayout([makeResource({ id: 'pve', platformType: 'proxmox-pve' })]);

    const navigation = await screen.findByRole('navigation', { name: 'Primary navigation' });
    const has = (name: string) => within(navigation).queryByRole('link', { name }) !== null;
    expect(has('Map')).toBe(true);
    expect(has('Patrol')).toBe(true);

    // Persisted addedPages.patrol=true must not leak Patrol when AI and patrolWithoutAI are both off.
    aiAvailabilityStore.setEnabled(false);
    updateRuntimeDisplayFromResponse({
      addedPages: { patrol: true, summary: false },
    });
    await waitFor(() => expect(has('Patrol')).toBe(false));
    expect(has('Map')).toBe(true);
  });

  it('renders fresh utility icons for both desktop and mobile navigation trees', () => {
    const { container } = renderLayout();

    expect(container.querySelector('.pulse-shell')).toHaveClass('pb-safe-or-14', 'lg:pb-0');
    expect(container.querySelector('.pulse-shell')).not.toHaveClass('pb-safe-or-16');
    const header = container.querySelector('header.header');
    expect(header).toBeTruthy();
    expect(header).toHaveClass('mb-1', 'sm:mb-3');
    const main = container.querySelector('main');
    expect(main).toHaveClass('mb-1', 'sm:mb-2');
    expect(main).toHaveAttribute('id', 'main');
    expect(main).toHaveAttribute('tabindex', '-1');
    expect(screen.getByText('Preview')).toHaveClass('bg-orange-700', 'text-white');
    expect(screen.getByText('Preview')).not.toHaveClass('bg-orange-500');
    expect(container.querySelector('footer')).toHaveClass('pulse-footer', 'px-2', 'sm:px-4');

    const desktopNav = screen.getByRole('navigation', { name: 'Primary navigation' });
    expect(desktopNav).toHaveClass('lg:flex');
    expect(desktopNav).not.toHaveClass('overflow-y-hidden');
    const systemGroup = desktopNav.querySelector('[aria-label="System"]');
    expect(systemGroup).toBeTruthy();

    const desktopTabs = within(systemGroup as HTMLElement).getAllByRole('link');
    expect(desktopTabs).toHaveLength(3);
    desktopTabs.forEach((tab) => {
      expect(tab.tagName).toBe('A');
      expect(tab.querySelector('svg')).toBeTruthy();
      expect(tab.className).toContain('focus-visible:outline-blue-500');
      expect(tab.querySelector('[class~="xs:hidden"]')).toBeNull();
    });
    const desktopPatrolTab = within(systemGroup as HTMLElement).getByRole('link', {
      name: 'Patrol',
    });
    expect(desktopPatrolTab.querySelector('svg')).toHaveClass('text-patrol');
    expect(desktopPatrolTab.textContent?.trim()).toBe('Patrol');
    expect(
      within(systemGroup as HTMLElement).getByRole('link', { name: 'Alerts 1' }),
    ).toHaveAccessibleDescription('1 warning');
    expect(
      within(systemGroup as HTMLElement).queryByRole('link', {
        name: 'Pulse Patrol Patrol',
      }),
    ).toBeNull();
    expect(within(systemGroup as HTMLElement).queryByRole('link', { name: 'Patrol P' })).toBeNull();

    const mobileNav = screen.getByRole('navigation', { name: 'Mobile navigation' });
    ['alerts', 'ai', 'settings'].forEach((tabId) => {
      const button = mobileNav.querySelector<HTMLElement>(`[data-tab-id="${tabId}"]`);
      expect(button).toBeTruthy();
      expect(button?.querySelector('svg')).toBeTruthy();
    });
    const mobilePatrolTab = within(mobileNav).getByRole('link', {
      name: 'Patrol',
    });
    expect(mobilePatrolTab.querySelector('svg')).toHaveClass('text-patrol');
    expect(within(mobileNav).queryByRole('button', { name: 'More navigation' })).toBeNull();
    const mobileSettingsTab = within(mobileNav).getByRole('link', { name: 'Settings' });
    expect(mobileSettingsTab.querySelector('svg')).toBeTruthy();

    expect(container).toHaveTextContent('Infrastructure body');
  });

  it('retains navigation labels, icons and focus as backend health changes to sync reconnecting', async () => {
    // #1899: isolate the shell status transition from inventory changes. This
    // is not a reproduction of the reporter's socket/proxy or CSS environment.
    const [connectionStatus, setConnectionStatus] = createSignal<AppConnectionStatus>({
      kind: 'backend-healthy',
      label: 'Backend healthy',
      detail: 'Backend is healthy, but the live data stream is not connected.',
      tone: 'warning',
    });
    renderLayout(
      platformResources(),
      '/settings/infrastructure',
      undefined,
      ['settings:read'],
      connectionStatus,
    );
    const navigation = screen.getByRole('navigation', { name: 'Primary navigation' });
    const links = within(navigation).getAllByRole('link');
    const labels = links.map((link) => link.textContent);
    const proxmox = getInfrastructureLink('Proxmox');
    proxmox.focus();
    expect(proxmox).toHaveFocus();

    for (const status of [
      { kind: 'sync-reconnecting', label: 'Sync reconnecting', tone: 'warning' },
      { kind: 'connected', label: 'Connected', tone: 'healthy' },
      { kind: 'sync-reconnecting', label: 'Sync reconnecting', tone: 'warning' },
    ] as const) {
      setConnectionStatus({ ...status, detail: status.label });
      await waitFor(() => expect(screen.getByText(status.label)).toBeInTheDocument());
      expect(navigation).toBeInTheDocument();
      const currentLinks = within(navigation).getAllByRole('link');
      expect(currentLinks.map((link) => link.textContent)).toEqual(labels);
      currentLinks.forEach((link, index) => {
        expect(link).toBe(links[index]);
        expect(link.querySelector('svg')).toBeTruthy();
      });
      expect(proxmox).toHaveFocus();
    }
  });

  it('keeps the same navigation links mounted when a state frame replaces the active alerts', () => {
    // Active alerts are replaced wholesale by state frames, which rebuilds both
    // tab arrays. Reference-keyed consumers would otherwise recreate every nav
    // link and drop an in-flight tap.
    const frame = () =>
      ({
        activeAlerts: [{ id: 'alert-1', level: 'warning', acknowledged: false }],
        resources: platformResources(),
      }) as unknown as State;
    const [stateFrame, setStateFrame] = createSignal(frame());
    renderLayout(
      [],
      '/settings/infrastructure',
      undefined,
      ['settings:read'],
      undefined,
      undefined,
      stateFrame,
    );
    const desktopNav = screen.getByRole('navigation', { name: 'Primary navigation' });
    const links = within(desktopNav).getAllByRole('link');
    expect(links.length).toBeGreaterThan(4);

    setStateFrame(frame());

    const after = within(desktopNav).getAllByRole('link');
    expect(after).toHaveLength(links.length);
    after.forEach((link, index) => expect(link).toBe(links[index]));
  });

  // Until Summary is released, Patrol counts what needs somebody itself.
  const withoutSummary = () => {
    const isAvailable = featureReleases.isFeatureAvailable;
    const spy = vi
      .spyOn(featureReleases, 'isFeatureAvailable')
      .mockImplementation((id) => id !== 'summary' && isAvailable(id));
    onTestFinished(() => spy.mockRestore());
  };

  it('hides Patrol from both navigation bars when the session cannot open it', () => {
    onTestFinished(() => updateRuntimeDisplayFromResponse({}));
    patrolFindingMockState.openCount = 1;
    renderLayout([], '/docker/overview', undefined, ['monitoring:read', 'ai:execute']);
    const tabs = () => screen.queryAllByRole('link', { name: /^Patrol\b/ });
    expect(screen.getByRole('navigation', { name: 'Primary navigation' })).toBeInTheDocument();
    expect(tabs()).toHaveLength(0);

    updateRuntimeDisplayFromResponse({ addedPages: { patrol: false, summary: false } });
    expect(tabs()).toHaveLength(0);
    updateRuntimeDisplayFromResponse({ addedPages: { patrol: true, summary: false } });
    expect(tabs()).toHaveLength(0);
  });

  it('gives Patrol no count where Summary lists what needs you', () => {
    patrolFindingMockState.openCount = 2;
    renderLayout();
    const desktopNav = screen.getByRole('navigation', { name: 'Primary navigation' });
    expect(within(desktopNav).getByRole('link', { name: 'Patrol' }).textContent?.trim()).toBe(
      'Patrol',
    );
  });

  it('gives Patrol a tab without AI only once it has something to do', () => {
    aiAvailabilityStore.setEnabled(false);
    patrolRoundsMockState.on = true;
    renderLayout();
    const tab = () =>
      within(screen.getByRole('navigation', { name: 'Primary navigation' })).queryByRole('link', {
        name: 'Patrol',
      });
    expect(tab()).toBeNull();
    cleanup();
    patrolRoundsMockState.asked = true;
    renderLayout();
    expect(tab()).toHaveAttribute('href', '/patrol');
  });

  it('counts open Patrol findings without renaming Patrol', () => {
    withoutSummary();
    patrolFindingMockState.openCount = 2;
    renderLayout();

    const desktopNav = screen.getByRole('navigation', { name: 'Primary navigation' });
    const systemGroup = desktopNav.querySelector('[aria-label="System"]');
    expect(systemGroup).toBeTruthy();

    const desktopPatrolTab = within(systemGroup as HTMLElement).getByRole('link', {
      name: 'Patrol: 2 things need you in Patrol',
    });
    expect(desktopPatrolTab.textContent?.trim()).toBe('Patrol 2');
    expect(within(systemGroup as HTMLElement).queryByText('Needs Attention')).toBeNull();

    const mobileNav = screen.getByRole('navigation', { name: 'Mobile navigation' });
    const mobilePatrolTab = within(mobileNav).getByRole('link', {
      name: 'Patrol: 2 things need you in Patrol',
    });
    expect(mobilePatrolTab).toHaveTextContent('Patrol');
    expect(mobilePatrolTab).toHaveTextContent('2');
    // The visible label precedes the icon/badge wrapper in DOM order.
    expect(mobilePatrolTab.firstElementChild).toHaveClass('order-2');
    expect(mobilePatrolTab.firstElementChild?.textContent).toBe('Patrol ');
    expect(mobilePatrolTab.querySelector('[data-mobile-nav-badge="count"]')).toHaveTextContent(
      /^2$/,
    );
    expect(within(mobileNav).queryByText('Needs Attention')).toBeNull();
  });

  it('keeps the Patrol tab while AI is off when Patrol makes its rounds', () => {
    withoutSummary();
    aiAvailabilityStore.setEnabled(false);
    patrolRoundsMockState.on = true;
    const noBackup = { id: 'backup', state: 'attention', summary: 'It has no backup.' };
    patrolRoundsMockState.resources = [
      { resource_id: 'vm-1', name: 'vm-1', issues: [noBackup] },
      { resource_id: 'vm-2', name: 'vm-2', issues: [noBackup] },
      { resource_id: 'vm-3', name: 'vm-3', issues: [] },
    ];
    // Patrol lists the same problem on two machines as one thing.
    renderLayout();

    const desktopNav = screen.getByRole('navigation', { name: 'Primary navigation' });
    expect(
      within(desktopNav).getByRole('link', { name: 'Patrol: 1 thing needs you in Patrol' }),
    ).toHaveAttribute('href', '/patrol');
  });

  it("hides the Patrol tab on desktop and mobile while AI and Patrol's rounds are off (#905)", () => {
    aiAvailabilityStore.setEnabled(false);
    renderLayout();

    const desktopNav = screen.getByRole('navigation', { name: 'Primary navigation' });
    const systemGroup = desktopNav.querySelector('[aria-label="System"]');
    expect(systemGroup).toBeTruthy();
    expect(within(systemGroup as HTMLElement).queryByRole('link', { name: 'Patrol' })).toBeNull();
    expect(within(systemGroup as HTMLElement).getByRole('link', { name: 'Alerts 1' })).toBeTruthy();

    const mobileNav = screen.getByRole('navigation', { name: 'Mobile navigation' });
    expect(mobileNav.querySelector('[data-tab-id="ai"]')).toBeNull();
    expect(mobileNav.querySelector('[data-tab-id="alerts"]')).toBeTruthy();
  });

  it('keeps Actions under the Alerts tab and counts waiting approvals there', () => {
    actionInboxMockState.pendingActionCount = 3;
    renderLayout([], '/actions');

    const desktopNav = screen.getByRole('navigation', { name: 'Primary navigation' });
    const systemGroup = desktopNav.querySelector<HTMLElement>('[aria-label="System"]')!;
    expect(within(systemGroup).queryByRole('link', { name: /^Actions/ })).toBeNull();
    // One warning and three decisions stay two numbers, each named for what it counts.
    const alertsTab = within(systemGroup).getByRole('link', { name: 'Alerts 1 3' });
    expect(alertsTab).toHaveAccessibleDescription('1 warning, 3 actions await approval');
    expect(alertsTab).toHaveAttribute('href', '/alerts');
    expect(alertsTab).toHaveAttribute('aria-current', 'page');
    expect(alertsTab.textContent?.trim()).toBe('Alerts 1 3');

    const mobileNav = screen.getByRole('navigation', { name: 'Mobile navigation' });
    expect(mobileNav.querySelector('[data-tab-id="actions"]')).toBeNull();
    const mobileAlertsTab = within(mobileNav).getByRole('link', { name: 'Alerts 1 3' });
    expect(mobileAlertsTab).toHaveAttribute('aria-current', 'page');
    expect(mobileAlertsTab).toHaveAccessibleDescription('1 warning, 3 actions await approval');
  });

  it('commits utility navigation without waiting for a cold route preload', async () => {
    setViewportWidth(390);
    preloadRouteModuleMock.mockReturnValueOnce(new Promise<void>(() => undefined));
    renderLayout([], '/alerts');

    const mobileNav = screen.getByRole('navigation', { name: 'Mobile navigation' });
    fireEvent.click(within(mobileNav).getByRole('link', { name: 'Patrol' }));

    await waitFor(() => expect(window.location.pathname).toBe('/patrol'));
  });

  it('shows platform and runtime lens tabs with supported infrastructure evidence', () => {
    renderLayout([
      makeResource({ id: 'agent-1', type: 'agent', platformType: 'agent' }),
      makeResource({ id: 'pve-1', type: 'agent', platformType: 'proxmox-pve' }),
      makeResource({ id: 'docker-1', type: 'docker-host', platformType: 'docker' }),
      makeResource({ id: 'vcenter-1', type: 'vm', platformType: 'vmware-vsphere' }),
    ]);

    const desktopNav = screen.getByRole('navigation', { name: 'Primary navigation' });
    const infrastructureGroup = desktopNav.querySelector('[aria-label="Infrastructure"]');
    expect(infrastructureGroup).toBeTruthy();

    expect(
      within(infrastructureGroup as HTMLElement)
        .getAllByRole('link')
        .map((tab) => tab.getAttribute('aria-label')),
    ).toEqual(['Proxmox', 'Docker', 'vSphere', 'Machines']);
    expect(
      within(infrastructureGroup as HTMLElement).getByRole('link', { name: 'Machines' }),
    ).toBeTruthy();
    expect(
      within(infrastructureGroup as HTMLElement).getByRole('link', { name: 'Proxmox' }),
    ).toHaveAttribute('href', '/proxmox/overview');
    expect(
      within(infrastructureGroup as HTMLElement).getByRole('link', { name: 'Docker' }),
    ).toBeTruthy();
    expect(
      within(infrastructureGroup as HTMLElement).queryByRole('link', { name: 'Kubernetes' }),
    ).toBeNull();
    expect(
      within(infrastructureGroup as HTMLElement).queryByRole('link', { name: 'TrueNAS' }),
    ).toBeNull();
    expect(
      within(infrastructureGroup as HTMLElement).getByRole('link', { name: 'vSphere' }),
    ).toBeTruthy();

    const mobileNav = screen.getByRole('navigation', { name: 'Mobile navigation' });
    fireEvent.click(
      within(mobileNav).getByRole('button', { name: 'Switch platform, current Summary' }),
    );
    const platformMenu = screen.getByRole('menu', { name: 'Switch platform' });
    expect(
      within(platformMenu)
        .getAllByRole('menuitem')
        .map((item) => item.getAttribute('data-tab-id')),
    ).toEqual(['summary', 'proxmox', 'docker', 'vmware', 'standalone']);
  });

  it('shows Availability only once an availability check exists', () => {
    const machine = makeResource({ id: 'agent-1', type: 'agent', platformType: 'agent' });
    const infrastructureTabs = () =>
      within(
        screen
          .getByRole('navigation', { name: 'Primary navigation' })
          .querySelector<HTMLElement>('[aria-label="Infrastructure"]')!,
      )
        .getAllByRole('link')
        .map((tab) => tab.getAttribute('aria-label'));

    const first = renderLayout([machine]);
    expect(infrastructureTabs()).toEqual(['Machines']);
    first.unmount();

    renderLayout([
      machine,
      makeResource({ id: 'check-1', type: 'network-endpoint', platformType: 'availability' }),
    ]);
    expect(infrastructureTabs()).toEqual(['Machines', 'Availability']);
  });

  it('does not expose cached platform evidence before navigation admission resolves', () => {
    renderLayout(
      [makeResource({ id: 'docker-1', type: 'docker-host', platformType: 'docker' })],
      '/settings/infrastructure',
      {
        proxmox: false,
        docker: false,
        kubernetes: false,
        truenas: false,
        vmware: false,
        standalone: false,
        availability: false,
      },
    );

    const desktopNav = screen.getByRole('navigation', { name: 'Primary navigation' });
    const infrastructureGroup = desktopNav.querySelector('[aria-label="Infrastructure"]');
    expect(infrastructureGroup).toBeTruthy();
    expect(within(infrastructureGroup as HTMLElement).queryByRole('link')).toBeNull();
  });

  it('restores the previous Proxmox route state when returning from another platform tab', async () => {
    renderLayout(platformResources(), '/proxmox/overview?status=running');

    const mobileNav = screen.getByRole('navigation', { name: 'Mobile navigation' });
    fireEvent.click(
      within(mobileNav).getByRole('button', { name: 'Switch platform, current Proxmox' }),
    );
    const platformMenu = await screen.findByRole('menu', { name: 'Switch platform' });
    const rememberedMobileLink = within(platformMenu).getByRole('menuitem', { name: 'Proxmox' });
    expect(rememberedMobileLink.tagName).toBe('A');
    expect(rememberedMobileLink).toHaveAttribute('href', '/proxmox/overview?status=running');
    fireEvent.keyDown(rememberedMobileLink, { key: 'Escape' });

    await fireEvent.click(getInfrastructureLink('Docker'));
    await waitFor(() => {
      expect(window.location.pathname).toBe('/docker/overview');
      expect(window.location.search).toBe('');
    });

    await fireEvent.click(getInfrastructureLink('Proxmox'));
    await waitFor(() => {
      expect(window.location.pathname).toBe('/proxmox/overview');
      expect(window.location.search).toBe('?status=running');
    });
  });

  it('restores Proxmox route state changed after the page has loaded', async () => {
    renderLayout(platformResources(), '/proxmox/overview');

    await fireEvent.click(screen.getByRole('button', { name: 'Set Proxmox running filter' }));
    await waitFor(() => {
      expect(window.location.pathname).toBe('/proxmox/overview');
      expect(window.location.search).toBe('?status=running');
    });

    await fireEvent.click(getInfrastructureLink('Docker'));
    await waitFor(() => {
      expect(window.location.pathname).toBe('/docker/overview');
      expect(window.location.search).toBe('');
    });

    await fireEvent.click(getInfrastructureLink('Proxmox'));
    await waitFor(() => {
      expect(window.location.pathname).toBe('/proxmox/overview');
      expect(window.location.search).toBe('?status=running');
    });
  });

  it('keeps remembered route state scoped to the platform tab that owns it', async () => {
    renderLayout(platformResources(), '/docker/overview?host=docker-1');

    await fireEvent.click(getInfrastructureLink('Proxmox'));
    await waitFor(() => {
      expect(window.location.pathname).toBe('/proxmox/overview');
      expect(window.location.search).toBe('');
    });

    await fireEvent.click(getInfrastructureLink('Docker'));
    await waitFor(() => {
      expect(window.location.pathname).toBe('/docker/overview');
      expect(window.location.search).toBe('?host=docker-1');
    });
  });

  it('uses the canonical platform root route when there is no remembered route state', async () => {
    renderLayout(platformResources(), '/settings/infrastructure');

    await fireEvent.click(getInfrastructureLink('Proxmox'));
    await waitFor(() => {
      expect(window.location.pathname).toBe('/proxmox/overview');
      expect(window.location.search).toBe('');
    });
  });

  it('keeps connected brand motion on the logo while the wordmark stays static', () => {
    const { container } = renderLayout();

    const brandLockup = screen.getByTestId('pulse-brand-lockup');
    expect(brandLockup).toHaveClass('animate-pulse-brand');
    expect(brandLockup.querySelector('.pulse-brand-logo')).toBeTruthy();
    const wordmark = brandLockup.querySelector('.pulse-brand-wordmark');
    expect(wordmark).toHaveTextContent('Pulse');
    expect(wordmark).not.toHaveClass('animate-pulse-brand');
    expect(container.querySelector('.animate-pulse-logo')).toBeNull();
  });

  it('renders entitled custom branding and uses its name in the browser title', () => {
    updateRuntimeBrandingFromResponse({
      enabled: true,
      displayName: 'Acme Operations',
      logoDataUrl: 'data:image/png;base64,YWJj',
    });

    renderLayout();

    expect(screen.getByTestId('custom-brand-logo')).toHaveAttribute(
      'src',
      'data:image/png;base64,YWJj',
    );
    expect(screen.getByText('Acme Operations')).toBeInTheDocument();
    expect(screen.getByTestId('pulse-brand-lockup')).not.toHaveClass('animate-pulse-brand');
    expect(document.title).toBe('Settings · Acme Operations');
  });

  it('names the open page in the browser title, with the custom brand', () => {
    updateRuntimeBrandingFromResponse({
      enabled: true,
      displayName: 'Acme Operations',
      logoDataUrl: '',
    });
    renderLayout();

    const general = render(() => <PageHeader title="General" />);
    expect(document.title).toBe('General · Acme Operations');

    // Overlapping headers with the same or different titles keep the newest owner.
    const generalRemount = render(() => <PageHeader title="General" />);
    general.unmount();
    expect(document.title).toBe('General · Acme Operations');

    const network = render(() => <PageHeader title="Network" />);
    generalRemount.unmount();
    expect(document.title).toBe('Network · Acme Operations');

    network.unmount();
    expect(document.title).toBe('Settings · Acme Operations');
  });

  it('keeps the page name when its section becomes active after the header', async () => {
    renderLayout();
    render(() => <PageHeader title="Alert History" />);

    fireEvent.click(screen.getByRole('button', { name: 'Set Proxmox running filter' }));

    await waitFor(() => expect(window.location.pathname).toBe('/proxmox/overview'));
    expect(document.title).toBe('Alert History · Pulse');
  });

  it('falls back to the section title when a page header title becomes rich JSX or empty', () => {
    renderLayout();

    const rich = render(() => <PageHeader title={<span>Patrol</span>} />);
    expect(document.title).toBe('Settings · Pulse');
    rich.unmount();

    const blank = render(() => <PageHeader title="   " />);
    expect(document.title).toBe('Settings · Pulse');
    blank.unmount();
  });

  it('still titles public pages whose header mounts after AppLayout unmounts', () => {
    const layout = renderLayout();
    expect(document.title).toBe('Settings · Pulse');

    layout.unmount();
    const docs = render(() => <PageHeader title="Pulse documentation" />);
    expect(document.title).toBe('Pulse documentation · Pulse');
    docs.unmount();
  });

  it('titles /map and /summary when summary is enabled and when summary is disabled', () => {
    const withSummary = vi
      .spyOn(featureReleases, 'isFeatureAvailable')
      .mockImplementation((feature) => feature === 'summary' || feature === 'infrastructureMap');
    onTestFinished(() => withSummary.mockRestore());

    // Summary enabled (Preview/dev): Summary.tsx omits PageHeader on both /map and /summary.
    let layout = renderLayout([], '/map');
    expect(document.title).toBe('Map · Pulse');
    updateRuntimeBrandingFromResponse({
      enabled: true,
      displayName: 'Acme Operations',
      logoDataUrl: '',
    });
    expect(document.title).toBe('Map · Acme Operations');
    layout.unmount();

    layout = renderLayout([], '/summary');
    expect(document.title).toBe('Summary · Acme Operations');
    clearRuntimeBranding();
    expect(document.title).toBe('Summary · Pulse');
    layout.unmount();

    // Summary disabled (release): /map renders InfrastructureMapSurface (PageHeader "Map");
    // /summary falls through to NotFoundPage (PageHeader "Page not found").
    withSummary.mockImplementation((feature) => feature === 'infrastructureMap');

    layout = renderLayout([], '/map');
    expect(document.title).toBe('Map · Pulse');
    const mapHeader = render(() => <PageHeader title="Map" />);
    updateRuntimeBrandingFromResponse({
      enabled: true,
      displayName: 'Acme Operations',
      logoDataUrl: '',
    });
    expect(document.title).toBe('Map · Acme Operations');
    mapHeader.unmount();
    layout.unmount();

    clearRuntimeBranding();
    layout = renderLayout([], '/summary');
    expect(document.title).toBe('Pulse');
    const notFound = render(() => <PageHeader title="Page not found" />);
    expect(document.title).toBe('Page not found · Pulse');
    notFound.unmount();
    layout.unmount();
  });

  it('titles /software-updates via its page header with custom brand and NotFound when disabled', () => {
    const availability = vi
      .spyOn(featureReleases, 'isFeatureAvailable')
      .mockImplementation((feature) => feature === 'softwareUpdates');
    onTestFinished(() => availability.mockRestore());

    let layout = renderLayout([], '/software-updates');
    const updatesHeader = render(() => <PageHeader title="Software updates" />);
    expect(document.title).toBe('Software updates · Pulse');

    updateRuntimeBrandingFromResponse({
      enabled: true,
      displayName: 'Acme Operations',
      logoDataUrl: '',
    });
    expect(document.title).toBe('Software updates · Acme Operations');
    updatesHeader.unmount();
    layout.unmount();

    clearRuntimeBranding();
    availability.mockReturnValue(false);
    layout = renderLayout([], '/software-updates');
    const notFound = render(() => <PageHeader title="Page not found" />);
    expect(document.title).toBe('Page not found · Pulse');
    notFound.unmount();
    layout.unmount();
  });

  it('renders no Assistant launcher with AI enabled on desktop or phone', () => {
    renderLayout();
    expect(screen.queryByRole('button', { name: /Ask Pulse Assistant/ })).toBeNull();
    cleanup();

    setViewportWidth(390);
    renderLayout();
    expect(screen.queryByRole('button', { name: /Ask Pulse Assistant/ })).toBeNull();
  });

  it('allows mobile header controls to wrap without hiding organization or session actions', () => {
    setViewportWidth(320);
    const { container } = renderLayout();
    expect(container.querySelector('.header')).toHaveClass('flex-wrap', 'sm:flex-nowrap');
    expect(container.querySelector('.header-controls')).toHaveClass(
      'max-w-full',
      'flex-wrap',
      'sm:flex-nowrap',
    );
    expect(screen.getByRole('button', { name: 'Logout' })).toBeInTheDocument();
  });

  it('leaves no page buttons in the header, so the brand stays flush-left on mobile', () => {
    setViewportWidth(390);
    renderLayout();
    const leftSlot = screen.getByTestId('header-left-slot');
    expect(leftSlot).toHaveClass('hidden', 'sm:flex');
    expect(leftSlot).not.toHaveClass('flex');
    expect(within(leftSlot).queryAllByRole('link')).toEqual([]);
    // The page keeps its address. Nothing in the shell is named after it.
    expect(screen.queryByRole('link', { name: 'Software updates' })).toBeNull();
  });

  it.each(['/summary', '/software-updates'])(
    'names Summary in the phone switcher as the page somebody is on at %s',
    (path) => {
      setViewportWidth(390);
      renderLayout(
        [makeResource({ id: 'pve-1', type: 'agent', platformType: 'proxmox-pve' })],
        path,
      );
      const mobileNav = screen.getByRole('navigation', { name: 'Mobile navigation' });
      const trigger = within(mobileNav).getByRole('button', {
        name: 'Switch platform, current Summary',
      });
      expect(trigger).toHaveAttribute('aria-current', 'page');
      fireEvent.click(trigger);
      const entries = within(screen.getByRole('menu', { name: 'Switch platform' })).getAllByRole(
        'menuitem',
      );
      expect(entries.map((entry) => entry.getAttribute('href'))).toEqual([
        '/summary',
        '/proxmox/overview',
      ]);
    },
  );
});

describe('AppLayout Issue1650 kiosk scope containment', () => {
  const KIOSK_TOKEN_SCOPES = ['monitoring:read'];
  const DOCKER_ONLY_VISIBILITY: PlatformNavigationVisibility = {
    proxmox: false,
    docker: true,
    kubernetes: false,
    truenas: false,
    vmware: false,
    standalone: false,
    availability: false,
  };

  const header = (container: HTMLElement) => container.querySelector('.header') as HTMLElement;
  const headerIsRevealed = (container: HTMLElement) =>
    header(container).style.transform === 'translateY(0)';

  beforeEach(() => {
    window.history.replaceState({}, '', '/settings/infrastructure');
    resetPrimaryNavigationRouteMemory();
    patrolFindingMockState.openCount = 0;
    aiAvailabilityStore.setEnabled(false);
  });

  afterEach(() => {
    cleanup();
    vi.useRealTimers();
    setKioskMode(false);
    window.sessionStorage.clear();
  });

  it('treats a monitoring-only token as having no settings access', () => {
    expect(sessionHasSettingsAccess(KIOSK_TOKEN_SCOPES)).toBe(false);
    expect(sessionHasSettingsAccess(['monitoring:read', 'settings:read'])).toBe(true);
    expect(sessionHasSettingsAccess(['*'])).toBe(true);
    expect(sessionHasSettingsAccess([])).toBe(true);
    expect(sessionHasSettingsAccess(undefined)).toBe(true);
  });

  it('keeps kiosk on and peeks the header when a kiosk token presses Escape', () => {
    vi.useFakeTimers();
    setKioskMode(true);
    const { container } = renderLayout(
      [],
      '/docker/overview',
      DOCKER_ONLY_VISIBILITY,
      KIOSK_TOKEN_SCOPES,
    );

    // Kiosk shows the header briefly on entry, then hides it.
    vi.advanceTimersByTime(2000);
    expect(headerIsRevealed(container)).toBe(false);

    window.dispatchEvent(new KeyboardEvent('keydown', { key: 'Escape' }));

    expect(isKioskMode()).toBe(true);
    expect(screen.queryByRole('navigation', { name: 'Primary navigation' })).toBeNull();
    expect(headerIsRevealed(container)).toBe(true);

    // The peek is temporary, exactly like the hover and touch affordances.
    vi.advanceTimersByTime(3500);
    expect(headerIsRevealed(container)).toBe(false);
    expect(isKioskMode()).toBe(true);
  });

  it('offers a new install its extras on the desk, never on a wall display', async () => {
    onTestFinished(() => updateRuntimeDisplayFromResponse({}));
    updateRuntimeDisplayFromResponse({ addedPages: { patrol: false, summary: false } });
    renderLayout([], '/docker/overview', DOCKER_ONLY_VISIBILITY);
    expect(await screen.findByTestId('next-addition')).toBeInTheDocument();
    setKioskMode(true);
    await waitFor(() => expect(screen.queryByTestId('next-addition')).toBeNull());
  });

  it('offers a phone the way out of kiosk mode, not the way in', () => {
    renderLayout([], '/docker/overview', DOCKER_ONLY_VISIBILITY, ['settings:read']);
    expect(screen.getByTitle(/^Enter kiosk mode/)).toHaveClass('max-sm:hidden');
    cleanup();

    setKioskMode(true);
    renderLayout([], '/docker/overview', DOCKER_ONLY_VISIBILITY, ['settings:read']);
    expect(screen.getByTitle(/^Exit kiosk mode/)).not.toHaveClass('max-sm:hidden');
  });

  it('still exits kiosk on Escape for a session that can reach settings', () => {
    setKioskMode(true);
    renderLayout([], '/docker/overview', DOCKER_ONLY_VISIBILITY, ['settings:read']);

    window.dispatchEvent(new KeyboardEvent('keydown', { key: 'Escape' }));

    expect(isKioskMode()).toBe(false);
    expect(screen.getByRole('navigation', { name: 'Primary navigation' })).toBeTruthy();
  });

  it('keeps a stalled-updates notice on screen in kiosk mode, outside the hiding header', () => {
    setKioskMode(true);
    const { container } = renderLayout(
      [],
      '/docker/overview',
      DOCKER_ONLY_VISIBILITY,
      KIOSK_TOKEN_SCOPES,
      () => ({
        kind: 'state-stalled',
        label: 'Updates stalled',
        detail: 'Backend is reachable, but live dashboard state updates are stalled.',
        tone: 'warning',
      }),
    );

    const notice = screen.getByTestId('connection-status-notice');
    expect(notice).toHaveTextContent('Live updates have stalled.');
    expect(header(container).contains(notice)).toBe(false);
    expect(container.querySelector('main')?.contains(notice)).toBe(false);
  });

  it('redirects a scope-limited session away from settings even when kiosk is off', async () => {
    setKioskMode(false);
    renderLayout([], '/settings/infrastructure', DOCKER_ONLY_VISIBILITY, KIOSK_TOKEN_SCOPES);

    expect(isKioskMode()).toBe(false);
    await waitFor(() => {
      expect(window.location.pathname).toBe('/docker/overview');
    });
    const systemGroup = screen
      .getByRole('navigation', { name: 'Primary navigation' })
      .querySelector('[aria-label="System"]');
    expect(within(systemGroup as HTMLElement).queryByRole('link', { name: 'Settings' })).toBeNull();
  });

  it('redirects a scope-limited session away from Patrol even when kiosk is off', async () => {
    setKioskMode(false);
    renderLayout([], '/patrol', DOCKER_ONLY_VISIBILITY, KIOSK_TOKEN_SCOPES);

    expect(isKioskMode()).toBe(false);
    await waitFor(() => {
      expect(window.location.pathname).toBe('/docker/overview');
    });
  });

  it('leaves settings reachable with kiosk off for a session that has settings access', async () => {
    setKioskMode(false);
    renderLayout([], '/settings/infrastructure', DOCKER_ONLY_VISIBILITY, ['settings:read']);

    await waitFor(() => {
      expect(screen.getByRole('navigation', { name: 'Primary navigation' })).toBeTruthy();
    });
    expect(window.location.pathname).toBe('/settings/infrastructure');
  });
  it('names and disables the actual sign-out control while withdrawal is pending, and restores retry', async () => {
    const [loggingOut, setLoggingOut] = createSignal(false);
    renderLayout(
      [],
      '/settings/infrastructure',
      undefined,
      ['settings:read'],
      undefined,
      loggingOut,
    );
    expect(screen.getByRole('button', { name: 'Logout' })).not.toBeDisabled();
    setLoggingOut(true);
    const pending = screen.getByRole('button', { name: 'Signing out…' });
    expect(pending).toBeDisabled();
    expect(pending).toHaveAttribute('aria-busy', 'true');
    setLoggingOut(false);
    expect(screen.getByRole('button', { name: 'Logout' })).not.toBeDisabled();
  });
});

// What a build without Summary shows. Tests otherwise run as a development build.
const withoutSummary = () =>
  vi
    .spyOn(featureReleases, 'isFeatureAvailable')
    .mockImplementation((feature) => feature !== 'summary');

describe('AppLayout map entry', () => {
  let released: ReturnType<typeof withoutSummary>;
  beforeEach(() => {
    released = withoutSummary();
  });
  afterEach(() => {
    released.mockRestore();
    cleanup();
    setKioskMode(false);
    window.sessionStorage.clear();
  });

  it('places Map as the leftmost desktop tab before platform tabs and first in the phone switcher', () => {
    renderLayout(
      [makeResource({ id: 'pve-node-1', type: 'agent', platformType: 'proxmox-pve' })],
      '/proxmox/overview',
    );

    expect(screen.queryByTestId('infrastructure-map-edge-tab')).toBeNull();

    const tabs = screen.getByRole('navigation', { name: 'Primary navigation' });
    const navTab = within(tabs).getByTestId('infrastructure-map-nav-tab');
    const proxmoxTab = within(tabs).getByRole('link', { name: 'Proxmox' });
    expect(navTab).toHaveAttribute('href', '/map');
    expect(navTab).toHaveAccessibleName('Map');
    expect(navTab).toHaveTextContent('Map');
    expect(navTab).not.toHaveAttribute('aria-current');
    expect(
      Boolean(navTab.compareDocumentPosition(proxmoxTab) & Node.DOCUMENT_POSITION_FOLLOWING),
    ).toBe(true);
    expect(within(tabs).getByTestId('infrastructure-map-nav-divider')).toBeInTheDocument();

    const mobileNav = screen.getByRole('navigation', { name: 'Mobile navigation' });
    fireEvent.click(
      within(mobileNav).getByRole('button', { name: 'Switch platform, current Proxmox' }),
    );
    const entries = within(screen.getByRole('menu', { name: 'Switch platform' })).getAllByRole(
      'menuitem',
    );
    expect(entries.map((entry) => entry.getAttribute('data-tab-id'))).toEqual([
      'infrastructure-map',
      'proxmox',
    ]);
    expect(entries[0]).toHaveAttribute('href', '/map');
  });

  it('still renders the desktop Map tab without a trailing divider when no platform tabs are visible', () => {
    renderLayout([], '/settings/infrastructure');

    const tabs = screen.getByRole('navigation', { name: 'Primary navigation' });
    const navTab = within(tabs).getByTestId('infrastructure-map-nav-tab');
    expect(navTab).toHaveAttribute('href', '/map');
    expect(within(tabs).queryByTestId('infrastructure-map-nav-divider')).toBeNull();
  });

  it('marks Map as the current page on desktop and phones, and preloads it on hover/focus', () => {
    renderLayout([], '/map');

    const navTab = screen.getByTestId('infrastructure-map-nav-tab');
    expect(navTab).toHaveAttribute('aria-current', 'page');
    // With no systems yet it is the only page to switch to, so it is a plain link.
    const mobileNav = screen.getByRole('navigation', { name: 'Mobile navigation' });
    expect(within(mobileNav).getByRole('link', { name: 'Map' })).toHaveAttribute(
      'aria-current',
      'page',
    );

    for (const trigger of [() => fireEvent.mouseEnter(navTab), () => fireEvent.focus(navTab)]) {
      preloadRouteModuleMock.mockReset();
      preloadRouteModuleMock.mockResolvedValue(undefined);
      trigger();
      expect(preloadRouteModuleMock).toHaveBeenCalledTimes(1);
      expect(preloadRouteModuleMock).toHaveBeenCalledWith('/map');
    }
  });

  it('hides both map entries with the rest of the navigation in kiosk mode', () => {
    setKioskMode(true);
    renderLayout([], '/settings/infrastructure');

    expect(screen.queryByTestId('infrastructure-map-edge-tab')).toBeNull();
    expect(screen.queryByTestId('infrastructure-map-nav-tab')).toBeNull();
    expect(screen.queryByRole('navigation', { name: 'Mobile navigation' })).toBeNull();
  });

  it('omits a header command palette trigger and keeps decorative nav icons out of tab DOM text', () => {
    window.history.replaceState({}, '', '/proxmox/overview');
    const LayoutRoute = () => (
      <AppLayout
        connectionStatus={() => ({
          kind: 'connected',
          label: 'Connected',
          detail: 'Connected.',
          tone: 'healthy',
        })}
        lastUpdateText={() => ''}
        versionInfo={() => null}
        hasAuth={() => true}
        needsAuth={() => false}
        proxyAuthInfo={() => null}
        handleLogout={() => {}}
        state={() =>
          ({
            activeAlerts: [],
            resources: [
              makeResource({ id: 'pve-1', type: 'agent', platformType: 'proxmox-pve' }),
              makeResource({ id: 'docker-1', type: 'docker-host', platformType: 'docker' }),
            ],
          }) as unknown as State
        }
        tokenScopes={() => ['settings:read']}
        organizations={() => []}
        activeOrgID={() => 'default'}
        orgsLoading={() => false}
        organizationListIssue={() => null}
        onRetryOrganizationList={() => {}}
        showOrgSwitcher={() => false}
        onSwitchOrg={() => {}}
      >
        <div>Body</div>
      </AppLayout>
    );
    render(() => (
      <Router>
        <Route path="/proxmox/overview" component={LayoutRoute} />
      </Router>
    ));

    expect(screen.queryByTestId('command-palette-trigger')).toBeNull();

    const desktopNav = screen.getByRole('navigation', { name: 'Primary navigation' });
    const proxmoxLink = within(desktopNav).getByRole('link', { name: 'Proxmox' });
    expect(proxmoxLink.textContent?.trim()).toBe('Proxmox');
    const dockerLink = within(desktopNav).getByRole('link', { name: 'Docker' });
    expect(dockerLink.textContent?.trim()).toBe('Docker');
  });
});
