import { describe, it, expect, beforeEach, afterEach, vi } from 'vitest';
import { render, fireEvent, screen, waitFor, cleanup } from '@solidjs/testing-library';
import { MemoryRouter, Route, createMemoryHistory } from '@solidjs/router';
import { createSignal } from 'solid-js';
import type { Resource } from '@/types/resource';
import { AvailabilityTargetsAPI, type AvailabilityTarget } from '@/api/availabilityTargets';
import { notificationStore } from '@/stores/notifications';
import { AvailabilityHistoryAPI } from '@/api/availabilityHistory';
import { syncSessionPresentationPolicy } from '@/stores/sessionPresentationPolicy';
import { syncSessionSettingsCapabilities } from '@/stores/sessionSettingsCapabilities';
import { WebSocketContext } from '@/contexts/appRuntime';
import { AvailabilityPageSurface } from '../AvailabilityPageSurface';

const [mockResources, setMockResources] = createSignal<Resource[]>([]);
const refetchMock = vi.fn(async () => undefined);

vi.mock('@/hooks/useUnifiedResources', () => ({
  useUnifiedResources: () => ({
    resources: mockResources,
    loading: () => false,
    error: () => null,
    refetch: refetchMock,
  }),
}));

vi.mock('@/components/Settings/ConnectionEditor/CredentialSlots/AvailabilityTargetSlot', () => ({
  AvailabilityTargetSlot: (props: {
    editingTargetId?: string | null;
    onCancel: () => void;
    onSaved: () => void;
  }) => (
    <div data-testid="mock-availability-target-slot">
      <span>editing:{props.editingTargetId ?? 'new'}</span>
      <button type="button" onClick={props.onSaved}>
        Save mock check
      </button>
      <button type="button" onClick={props.onCancel}>
        Cancel mock check
      </button>
    </div>
  ),
}));

const makeEndpointResource = (overrides: Partial<Resource> = {}): Resource =>
  ({
    id: 'availability:target-1',
    name: 'Jellyfin',
    displayName: 'Jellyfin',
    type: 'network-endpoint',
    platformId: 'target-1',
    platformType: 'availability',
    sourceType: 'api',
    sources: ['availability'],
    status: 'online',
    lastSeen: Date.now(),
    availability: {
      targetId: 'target-1',
      protocol: 'https',
      address: 'jellyfin.home.arpa',
      port: 443,
      available: true,
      aggregateState: 'healthy',
      latencyMillis: 18,
      lastChecked: Date.now(),
      lastSuccess: Date.now(),
      pollIntervalSeconds: 60,
      consecutiveFailures: 0,
      failureThreshold: 2,
    },
    ...overrides,
  }) as Resource;

const makeTarget = (overrides: Partial<AvailabilityTarget> = {}): AvailabilityTarget =>
  ({
    id: 'target-1',
    name: 'Jellyfin',
    targetKind: 'service',
    address: 'jellyfin.home.arpa',
    protocol: 'https',
    port: 443,
    enabled: true,
    pollIntervalSeconds: 60,
    timeoutMillis: 2000,
    failureThreshold: 2,
    ...overrides,
  }) as AvailabilityTarget;

const mockWsContext = {
  state: () => ({
    nodes: [],
    vms: [],
    containers: [],
    dockerHosts: [],
    kubernetesClusters: [],
    hosts: [],
    storage: [],
    pbs: [],
    pmg: [],
    resources: mockResources(),
    activeAlerts: [],
    recentlyResolved: [],
    lastUpdate: Date.now(),
  }),
  connected: () => true,
  reconnecting: () => false,
  reconnect: () => undefined,
  activeAlerts: {},
  initialDataReceived: () => true,
} as never;

const renderPage = (initialPath = '/availability') => {
  const history = createMemoryHistory();
  history.set({ value: initialPath });
  return render(() => (
    <WebSocketContext.Provider value={mockWsContext}>
      <MemoryRouter history={history} root={(props) => <>{props.children}</>}>
        <Route path="/availability" component={AvailabilityPageSurface} />
        <Route path="/availability/*" component={AvailabilityPageSurface} />
      </MemoryRouter>
    </WebSocketContext.Provider>
  ));
};

// The first drawer to open loads its code, which can take over a second.
const findDrawerControl = (testId: string) => screen.findByTestId(testId, {}, { timeout: 5000 });

describe('AvailabilityPageSurface', () => {
  beforeEach(() => {
    window.localStorage.clear();
    setMockResources([]);
    refetchMock.mockClear();
    syncSessionSettingsCapabilities({
      requiresAuth: false,
      settingsCapabilities: {
        availabilityRead: true,
      } as never,
    });
    vi.spyOn(AvailabilityTargetsAPI, 'list').mockResolvedValue([makeTarget()]);
    vi.spyOn(AvailabilityTargetsAPI, 'testSaved').mockResolvedValue({
      outcome: 'reachable',
      latencyMillis: 14,
    } as never);
    vi.spyOn(AvailabilityTargetsAPI, 'update').mockResolvedValue(makeTarget({ enabled: false }));
    vi.spyOn(AvailabilityHistoryAPI, 'batch').mockResolvedValue({
      range: '24h',
      bucketSeconds: 900,
      targets: [],
    } as never);
  });

  afterEach(() => {
    cleanup();
    syncSessionPresentationPolicy(null);
    vi.restoreAllMocks();
  });

  it('opens the inline Add check modal from the empty state', async () => {
    renderPage();

    const addButton = await screen.findByTestId('availability-add-check-button');
    fireEvent.click(addButton);

    expect(await screen.findByTestId('mock-availability-target-slot')).toHaveTextContent(
      'editing:new',
    );
  });

  it('hides mutating controls for read-only sessions without availability settings access', async () => {
    syncSessionSettingsCapabilities({
      requiresAuth: true,
      settingsCapabilities: {
        availabilityRead: false,
      } as never,
    });
    setMockResources([makeEndpointResource()]);

    renderPage();

    expect(await screen.findByText('Jellyfin')).toBeInTheDocument();
    expect(screen.queryByTestId('availability-posture-add-button')).toBeNull();
    expect(screen.queryByTestId('availability-add-check-button')).toBeNull();

    fireEvent.click(screen.getByText('Jellyfin'));
    expect(screen.queryByTestId('availability-drawer-edit-button')).toBeNull();
    expect(screen.queryByTestId('availability-drawer-test-button')).toBeNull();
    expect(screen.queryByTestId('availability-drawer-toggle-button')).toBeNull();
  });

  it('hides mutating controls on a read-only instance', async () => {
    syncSessionPresentationPolicy({
      settingsCapabilities: { availabilityRead: true },
      presentationPolicy: { readOnly: true },
    } as never);
    setMockResources([makeEndpointResource()]);

    renderPage();

    fireEvent.click(await screen.findByText('Jellyfin'));
    expect(await findDrawerControl('availability-probe-status')).toBeInTheDocument();
    expect(screen.queryByTestId('availability-posture-add-button')).toBeNull();
    expect(screen.queryByTestId('availability-drawer-edit-button')).toBeNull();
    expect(screen.queryByTestId('availability-drawer-test-button')).toBeNull();
    expect(screen.queryByTestId('availability-drawer-toggle-button')).toBeNull();
  });

  it('runs Test now, Pause, and Edit inline from the expanded check drawer', async () => {
    setMockResources([makeEndpointResource()]);

    renderPage();

    fireEvent.click(await screen.findByText('Jellyfin'));

    const testButton = await findDrawerControl('availability-drawer-test-button');
    fireEvent.click(testButton);
    await waitFor(() => {
      expect(AvailabilityTargetsAPI.testSaved).toHaveBeenCalledWith('target-1');
    });

    const toggleButton = await screen.findByTestId('availability-drawer-toggle-button');
    await waitFor(() => {
      expect(toggleButton).not.toBeDisabled();
    });
    fireEvent.click(toggleButton);
    await waitFor(() => {
      expect(AvailabilityTargetsAPI.update).toHaveBeenCalledWith('target-1', { enabled: false });
    });

    const editButton = await screen.findByTestId('availability-drawer-edit-button');
    await waitFor(() => {
      expect(editButton).not.toBeDisabled();
    });
    fireEvent.click(editButton);
    expect(await screen.findByTestId('mock-availability-target-slot')).toHaveTextContent(
      'editing:target-1',
    );
  });

  it('says how the test went, not only that it was warned about', async () => {
    const warning = vi.spyOn(notificationStore, 'warning');
    vi.mocked(AvailabilityTargetsAPI.testSaved).mockResolvedValue({
      success: true,
      outcome: 'indeterminate',
      latencyMillis: 2000,
    });
    setMockResources([makeEndpointResource()]);
    renderPage();

    fireEvent.click(await screen.findByText('Jellyfin'));
    fireEvent.click(await findDrawerControl('availability-drawer-test-button'));

    await waitFor(() =>
      expect(warning).toHaveBeenCalledWith(expect.stringMatching(/open or filtered/)),
    );
  });

  it('offers no test for a push check, which waits to be called', async () => {
    const resource = makeEndpointResource();
    setMockResources([
      { ...resource, availability: { ...resource.availability!, protocol: 'push' } },
    ]);
    renderPage();

    fireEvent.click(await screen.findByText('Jellyfin'));
    expect(await findDrawerControl('availability-drawer-edit-button')).toBeInTheDocument();
    expect(screen.queryByTestId('availability-drawer-test-button')).not.toBeInTheDocument();
  });

  it('remembers the selected Fleet presentation for small inventories', async () => {
    setMockResources([makeEndpointResource()]);

    const first = renderPage('/availability');
    const fleetButton = await screen.findByRole('button', { name: 'Fleet' });
    fireEvent.click(fleetButton);

    expect(await screen.findByTestId('availability-fleet-grid')).toBeInTheDocument();
    expect(window.localStorage.getItem('pulse_availability_checks_view_v1')).toBe('fleet');

    first.unmount();

    renderPage('/availability');
    expect(await screen.findByTestId('availability-fleet-grid')).toBeInTheDocument();
  });

  describe('grouping', () => {
    const makeCheck = (
      id: string,
      name: string,
      availability: object,
      overrides = {},
    ): Resource => {
      const base = makeEndpointResource();
      return makeEndpointResource({
        id: `availability:${id}`,
        name,
        displayName: name,
        platformId: id,
        availability: {
          ...base.availability!,
          targetId: id,
          lastChecked: new Date().toISOString(),
          ...availability,
        },
        ...overrides,
      });
    };
    const down = { available: false, aggregateState: 'unavailable', consecutiveFailures: 3 };
    const groupedChecks = () => [
      makeCheck('1', 'Jellyfin', { linkedTags: ['media', 'prod'] }),
      makeCheck('2', 'Sonarr', { group: 'Media' }),
      makeCheck('3', 'Router', { group: 'Network', ...down }, { status: 'offline' }),
      makeCheck('4', 'Blog', {}),
    ];
    const tableRows = () =>
      [
        ...document.querySelectorAll('[data-availability-group], [data-availability-check-row]'),
      ].map((row) => row.querySelector('span.truncate')?.textContent?.trim());
    const chooseLayout = async (name: 'Grouped' | 'List') => {
      fireEvent.click(await screen.findByRole('button', { name: /^View/ }));
      fireEvent.click(await screen.findByRole('button', { name }));
    };

    it('offers no grouping and changes nothing when no check has a group or a tag', async () => {
      window.localStorage.setItem('pulse_availability_checks_grouping_v1', 'grouped');
      setMockResources([makeEndpointResource()]);
      renderPage('/availability?grouping=grouped');

      expect(await screen.findByText('Jellyfin')).toBeInTheDocument();
      expect(screen.queryByRole('button', { name: /^View/ })).toBeNull();
      expect(document.querySelector('[data-availability-group]')).toBeNull();
    });

    it('stays a flat list until Grouped is chosen, then remembers it', async () => {
      setMockResources(groupedChecks());
      const first = renderPage();
      expect(await screen.findByText('Router')).toBeInTheDocument();
      expect(document.querySelector('[data-availability-group]')).toBeNull();

      await chooseLayout('Grouped');
      await waitFor(() =>
        expect(document.querySelectorAll('[data-availability-group]')).toHaveLength(3),
      );
      expect(window.localStorage.getItem('pulse_availability_checks_grouping_v1')).toBe('grouped');
      first.unmount();

      const second = renderPage();
      await waitFor(() =>
        expect(document.querySelectorAll('[data-availability-group]')).toHaveLength(3),
      );
      second.unmount();

      // A link to the flat list wins over what this browser remembers.
      renderPage('/availability?grouping=flat');
      expect(await screen.findByText('Router')).toBeInTheDocument();
      expect(document.querySelector('[data-availability-group]')).toBeNull();
    });

    it('shows each check once, under groups that lead with problems', async () => {
      setMockResources(groupedChecks());
      renderPage('/availability?grouping=grouped');
      await screen.findByText('Router');

      expect(tableRows()).toEqual([
        'Network',
        'Router',
        'Media',
        'Jellyfin',
        'Sonarr',
        'Ungrouped',
        'Blog',
      ]);
      const headings = [...document.querySelectorAll('[data-availability-group]')];
      expect(headings[0]).toHaveTextContent('1 check1 offline');
      expect(headings[1]).toHaveTextContent('2 checksAll healthy');
    });

    it('searches by the group names it shows, in both views', async () => {
      setMockResources(groupedChecks());
      renderPage('/availability?grouping=grouped&view=fleet&q=media');

      const group = await screen.findByRole('region', { name: /^Media/ });
      expect(group).toContainElement(screen.getByRole('button', { name: /Jellyfin/ }));
      expect(group).toContainElement(screen.getByRole('button', { name: /Sonarr/ }));
      expect(screen.queryByRole('region', { name: /^Network/ })).toBeNull();
    });
  });
});
