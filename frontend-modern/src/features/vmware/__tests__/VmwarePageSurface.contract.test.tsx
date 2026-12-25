import { createSignal, type JSX } from 'solid-js';
import { cleanup, fireEvent, render, screen, within } from '@solidjs/testing-library';
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest';
import type { Resource } from '@/types/resource';
import { workloadNodeScopeId } from '@/components/Workloads/workloadTopology';
import { VmwarePageSurface } from '../VmwarePageSurface';

const mockUseUnifiedResources = vi.fn();
const mockPathname = vi.hoisted(() => vi.fn(() => '/vmware/overview'));
const mockVersionInfo = vi.hoisted(() => vi.fn());
const mockGetGlobalTimeline = vi.hoisted(() => vi.fn());
const mockListInventorySources = vi.hoisted(() => vi.fn());
const mockUseWorkloadsState = vi.hoisted(() => vi.fn());

const makeResource = (resource: Partial<Resource> & Pick<Resource, 'id' | 'type'>): Resource =>
  ({
    name: resource.id,
    displayName: resource.id,
    platformId: 'vmware-1',
    platformType: 'vmware-vsphere',
    sourceType: 'api',
    status: 'online',
    lastSeen: 1_700_000_000_000,
    ...resource,
  }) as Resource;

const setResources = (
  resources: Resource[],
  options: { loading?: boolean; error?: Error; refetch?: ReturnType<typeof vi.fn> } = {},
) => {
  const refetch = options.refetch ?? vi.fn().mockResolvedValue(resources);
  mockUseUnifiedResources.mockImplementation(() => ({
    resources: () => resources,
    loading: () => options.loading ?? false,
    error: () => options.error ?? null,
    refetch,
  }));
  return refetch;
};

vi.mock('@/hooks/useUnifiedResources', () => ({
  useUnifiedResources: (...args: unknown[]) => mockUseUnifiedResources(...args),
}));

vi.mock('@/hooks/usePersistentSignal', () => ({
  usePersistentSignal: (_key: string, initial: unknown) => [() => initial, vi.fn()],
}));

vi.mock('@/stores/updates', () => ({
  updateStore: {
    versionInfo: mockVersionInfo,
  },
}));

vi.mock('@/api/resources', () => ({
  ResourceAPI: {
    getGlobalTimeline: (...args: unknown[]) => mockGetGlobalTimeline(...args),
  },
}));

vi.mock('@/api/runtimeInventorySources', () => ({
  RuntimeInventorySourcesAPI: {
    list: (...args: unknown[]) => mockListInventorySources(...args),
  },
}));

vi.mock('@solidjs/router', async () => {
  const actual = await vi.importActual<typeof import('@solidjs/router')>('@solidjs/router');
  return {
    ...actual,
    useLocation: () => ({ pathname: mockPathname() }),
  };
});

vi.mock('@/components/Workloads/WorkloadsFilter', () => ({
  WorkloadsFilter: () => <div data-testid="workloads-filter" />,
}));

vi.mock('@/components/Workloads/WorkloadsSurface', () => ({
  WorkloadsSurface: (props: {
    tableTitle?: JSX.Element;
    emptyStateDescription?: string;
    state: { allGuests: () => unknown[] };
  }) => (
    <div data-testid="workloads-surface">
      {props.tableTitle}
      {props.state.allGuests().length === 0 && <p>{props.emptyStateDescription}</p>}
    </div>
  ),
}));

vi.mock('@/components/Workloads/useWorkloadsState', () => ({
  // No host is picked unless a test says so.
  useWorkloadsState: (...args: unknown[]) => ({
    selectedNode: () => null,
    selectedHostHint: () => null,
    handleNodeSelect: vi.fn(),
    hostFilterConfig: () => undefined,
    ...mockUseWorkloadsState(...args),
  }),
}));

vi.mock('@/features/platformPage/sharedPlatformPage', () => ({
  PlatformErrorState: (props: { title: string; description: string; onRefresh: () => void }) => (
    <div data-testid="platform-error-state">
      <h3>{props.title}</h3>
      <p>{props.description}</p>
      <button type="button" onClick={props.onRefresh}>
        Refresh
      </button>
    </div>
  ),
  PlatformSectionTabs: (props: {
    active: string;
    tabs: Array<{ id: string; label: string; path: string }>;
  }) => (
    <div
      data-testid="platform-section-tabs"
      data-active={props.active}
      data-tabs={props.tabs.map((tab) => tab.id).join(',')}
    />
  ),
  PlatformTableEmptyState: (props: { title: string; description: string }) => (
    <div data-testid="platform-table-empty-state">
      <h3>{props.title}</h3>
      <p>{props.description}</p>
    </div>
  ),
  PlatformTableLoadingState: () => <div data-testid="platform-table-loading-state" />,
}));

vi.mock('../VsphereActivityTable', () => ({
  VsphereActivityTable: () => <div data-testid="activity-table" />,
}));

vi.mock('../VsphereAlertsTable', () => ({
  VsphereAlertsTable: (props: {
    incidents: Array<{ summary: string }>;
    emptyTitle: string;
    emptyDescription: string;
  }) => (
    <div data-testid="alerts-table">
      {props.incidents.length > 0 ? (
        props.incidents.map((incident) => incident.summary)
      ) : (
        <>
          <h3>{props.emptyTitle}</h3>
          <p>{props.emptyDescription}</p>
        </>
      )}
    </div>
  ),
}));

vi.mock('../VsphereDatastoresTable', () => ({
  VsphereDatastoresTable: () => <div data-testid="datastores-table" />,
}));

vi.mock('../VsphereHostsTable', () => ({
  VsphereHostsTable: (props: {
    hosts: Resource[];
    emptyDescription: string;
    vmScope?: {
      sectionId: string;
      selectedHostId: () => string | null;
      onShow: (host: Resource) => void;
    };
  }) => (
    <div data-testid="hosts-table" data-rows={props.hosts.length}>
      {props.hosts.length === 0 && <p>{props.emptyDescription}</p>}
      {props.hosts.map((host) => (
        <button
          type="button"
          data-scope-section={props.vmScope?.sectionId}
          aria-pressed={props.vmScope?.selectedHostId() === host.id}
          onClick={() => props.vmScope?.onShow(host)}
        >
          {`host ${host.id}`}
        </button>
      ))}
    </div>
  ),
}));

vi.mock('../VsphereNetworksTable', () => ({
  VsphereNetworksTable: () => <div data-testid="networks-table" />,
}));

describe('VmwarePageSurface contract', () => {
  beforeEach(() => {
    mockPathname.mockReturnValue('/vmware/overview');
    mockVersionInfo.mockReturnValue(null);
    mockGetGlobalTimeline.mockResolvedValue({ recentChanges: [] });
    mockListInventorySources.mockResolvedValue({ sources: [] });
    mockUseWorkloadsState.mockReturnValue({
      surfaceConnected: () => false,
      surfaceInitialDataReceived: () => false,
      allGuests: () => [],
      filteredGuests: () => [],
      search: () => '',
      setSearch: vi.fn(),
    });
    setResources([]);
  });

  afterEach(() => {
    cleanup();
    vi.clearAllMocks();
  });

  it('warns on the overview even when a stale datastore has no reported alarms', () => {
    const host = makeResource({ id: 'esxi-01', type: 'agent' });
    const datastore = makeResource({
      id: 'store-01',
      type: 'storage',
      vmware: { entityType: 'datastore' },
      sourceStatus: { vmware: { status: 'stale' } },
    });
    const [healthSnapshot, setHealthSnapshot] = createSignal([
      host,
      { ...datastore, sourceStatus: { vmware: { status: 'pending' } } },
    ]);
    setResources([host]);
    const defaults = mockUseUnifiedResources.getMockImplementation()!;
    mockUseUnifiedResources.mockImplementation((options: { cacheKey: string }) => ({
      ...defaults(),
      ...(options.cacheKey === 'vmware-health' ? { resources: healthSnapshot } : {}),
    }));

    render(() => <VmwarePageSurface />);

    expect(screen.queryByRole('status')).not.toBeInTheDocument();
    setHealthSnapshot([host, { ...datastore, sourceStatus: { vmware: { status: 'unknown' } } }]);
    expect(screen.queryByRole('status')).not.toBeInTheDocument();

    setHealthSnapshot([host, datastore]);
    expect(screen.getByRole('status')).toHaveTextContent('New alarms may be missing');
    expect(screen.queryByTestId('alerts-table')).not.toBeInTheDocument();

    const alarm = {
      code: 'vmware_alarm_state',
      summary: 'Datastore degraded',
      severity: 'critical',
    };
    setHealthSnapshot([host, { ...datastore, incidents: [alarm] }]);
    expect(screen.getByRole('status')).toHaveTextContent('health readings are stale');
    expect(screen.getByTestId('alerts-table')).toHaveTextContent('Datastore degraded');

    setHealthSnapshot([
      host,
      {
        ...datastore,
        incidents: [alarm],
        sourceStatus: { vmware: { status: 'online' } },
      },
    ]);
    expect(screen.queryByRole('status')).not.toBeInTheDocument();
    expect(screen.getByTestId('alerts-table')).toHaveTextContent('Datastore degraded');
  });

  it('qualifies collection-errored and backend health-stale resources on Overview and Health without blaming agent-only staleness', async () => {
    mockPathname.mockReturnValue('/vmware/health');
    const erroredHost = makeResource({
      id: 'esxi-err',
      type: 'agent',
      sourceStatus: {
        vmware: { status: 'error', error: 'dial tcp 10.0.0.5:443: i/o timeout' },
      },
    });
    const healthStaleHost = makeResource({
      id: 'esxi-health-stale',
      type: 'agent',
      health: { verdict: 'stale', reasons: [{ code: 'telemetry_stale', detail: '14m' }] },
    });
    const hybridFreshVcenterHost = makeResource({
      id: 'esxi-hybrid',
      type: 'agent',
      sourceStatus: { vmware: { status: 'online' }, agent: { status: 'stale' } },
      health: { verdict: 'stale', reasons: [{ code: 'telemetry_stale', detail: '14m' }] },
    });
    const [healthSnapshot, setHealthSnapshot] = createSignal<Resource[]>([erroredHost]);
    setResources([erroredHost]);
    const defaults = mockUseUnifiedResources.getMockImplementation()!;
    mockUseUnifiedResources.mockImplementation((options: { cacheKey: string }) => ({
      ...defaults(),
      facets: () => ({ byType: { agent: 1 }, incidentCount: 1 }),
      ...(options.cacheKey === 'vmware-health' ? { resources: healthSnapshot } : {}),
    }));

    render(() => <VmwarePageSurface />);

    expect(screen.getByTestId('vmware-health-freshness-banner')).toHaveTextContent(
      'Some vSphere collections failed',
    );
    expect(await screen.findByTestId('alerts-table')).toHaveTextContent(
      'No vSphere health signals in the available readings',
    );
    expect(screen.getByTestId('alerts-table')).toHaveTextContent(
      'Pulse cannot confirm whether there are new alarms.',
    );

    setHealthSnapshot([healthStaleHost]);
    expect(screen.getByTestId('vmware-health-freshness-banner')).toHaveTextContent(
      'Some vSphere health readings are stale',
    );
    expect(screen.getByTestId('alerts-table')).toHaveTextContent(
      'No vSphere health signals in the available readings',
    );

    setHealthSnapshot([hybridFreshVcenterHost]);
    expect(screen.queryByTestId('vmware-health-freshness-banner')).not.toBeInTheDocument();
    expect(screen.getByTestId('alerts-table')).toHaveTextContent(
      'No active vSphere health signals',
    );
  });

  it.each(['overview', 'health'])(
    'distinguishes failed, degraded and stale vCenter readings until each recovers on %s',
    (tab) => {
      mockPathname.mockReturnValue(`/vmware/${tab}`);
      const stale = makeResource({
        id: 'esxi-west',
        type: 'agent',
        sourceStatus: { vmware: { status: 'stale' } },
      });
      const failed = makeResource({
        id: 'esxi-east',
        type: 'agent',
        sourceStatus: { vmware: { status: 'unauthorized' } },
      });
      const degraded = makeResource({
        id: 'store-south',
        type: 'storage',
        sourceStatus: { vmware: { status: 'degraded' } },
      });
      const pending = makeResource({
        id: 'esxi-pending',
        type: 'agent',
        sourceStatus: { vmware: { status: 'pending' } },
      });
      const recover = (host: Resource): Resource => ({
        ...host,
        sourceStatus: { vmware: { status: 'online' } },
      });
      const alarmHost = makeResource({
        id: 'esxi-north',
        type: 'agent',
        sourceStatus: { vmware: { status: 'online' } },
        incidents: [{ code: 'vmware_alarm', summary: 'Host fan alarm', severity: 'critical' }],
      });
      const [healthSnapshot, setHealthSnapshot] = createSignal([
        stale,
        failed,
        degraded,
        pending,
        alarmHost,
      ]);
      setResources(healthSnapshot());
      const defaults = mockUseUnifiedResources.getMockImplementation()!;
      mockUseUnifiedResources.mockImplementation((options: { cacheKey: string }) => ({
        ...defaults(),
        facets: () => ({ byType: { agent: 4 }, incidentCount: 1 }),
        ...(options.cacheKey === 'vmware-health' ? { resources: healthSnapshot } : {}),
      }));

      render(() => <VmwarePageSurface />);
      expect(screen.getByTestId('platform-section-tabs')).toHaveAttribute('data-active', tab);
      const banner = () => screen.getByTestId('vmware-health-freshness-banner');
      const staleHeading = 'Some vSphere health readings are stale';
      const failedHeading = 'Some vSphere collections failed';
      const degradedHeading = 'Some vSphere collection sources are degraded';

      expect(banner()).toHaveTextContent(staleHeading);
      expect(banner()).toHaveTextContent(failedHeading);
      expect(banner()).toHaveTextContent(degradedHeading);
      expect(
        within(banner())
          .getAllByTestId('vmware-health-freshness-detail')
          .map((detail) => detail.textContent),
      ).toEqual([
        'Last vCenter reading: esxi-east (no reading time reported).',
        'Last vCenter reading: store-south (no reading time reported).',
        'Last vCenter reading: esxi-west (no reading time reported).',
      ]);

      setHealthSnapshot([stale, recover(failed), degraded, pending, alarmHost]);
      expect(banner()).toHaveTextContent(staleHeading);
      expect(banner()).not.toHaveTextContent(failedHeading);
      expect(banner()).toHaveTextContent(degradedHeading);
      expect(banner()).not.toHaveTextContent('esxi-east');

      setHealthSnapshot([recover(stale), failed, degraded, pending, alarmHost]);
      expect(banner()).toHaveTextContent(degradedHeading);
      expect(banner()).not.toHaveTextContent(staleHeading);
      expect(banner()).not.toHaveTextContent('esxi-west');

      setHealthSnapshot([recover(stale), recover(failed), recover(degraded), pending, alarmHost]);
      expect(screen.queryByTestId('vmware-health-freshness-banner')).not.toBeInTheDocument();
      expect(screen.getByTestId('alerts-table')).toHaveTextContent('Host fan alarm');
    },
  );

  it('warns when the separate Health read fails and leaves the host overview available', async () => {
    const host = makeResource({ id: 'esxi-01', type: 'agent' });
    const [readError, setReadError] = createSignal<Error | null>(new Error('internal read detail'));
    const retryHealth = vi
      .fn()
      .mockRejectedValueOnce(new Error('still unavailable'))
      .mockImplementationOnce(async () => {
        setReadError(null);
        return [host];
      });
    const retryOverview = setResources([host]);
    const defaults = mockUseUnifiedResources.getMockImplementation()!;
    mockUseUnifiedResources.mockImplementation((options: { cacheKey: string }) => ({
      ...defaults(),
      ...(options.cacheKey === 'vmware-health' ? { error: readError, refetch: retryHealth } : {}),
    }));

    render(() => <VmwarePageSurface />);
    expect(mockUseUnifiedResources).toHaveBeenCalledWith(
      expect.objectContaining({ cacheKey: 'vmware-health', retainReadError: true }),
    );
    expect(screen.getByTestId('hosts-table')).toHaveAttribute('data-rows', '1');
    expect(screen.getByRole('status')).toHaveTextContent(
      'Could not refresh vSphere health signals',
    );
    expect(screen.queryByText('internal read detail')).not.toBeInTheDocument();

    const retry = screen.getByRole('button', { name: 'Retry health read' });
    await fireEvent.click(retry);
    expect(screen.getByRole('status')).toHaveTextContent('New alarms may be missing');
    await fireEvent.click(retry);
    expect(screen.queryByRole('status')).not.toBeInTheDocument();
    expect(retryHealth).toHaveBeenCalledTimes(2);
    expect(retryOverview).not.toHaveBeenCalled();
  });

  it('keeps retained Health alarms visible when refreshing the Health tab fails', () => {
    mockPathname.mockReturnValue('/vmware/health');
    const alarmed = makeResource({
      id: 'esxi-01',
      type: 'agent',
      incidents: [{ code: 'vmware_alarm', severity: 'critical', summary: 'Datastore degraded' }],
    });
    setResources([alarmed], { error: new Error('health read failed') });

    render(() => <VmwarePageSurface />);
    expect(screen.getByTestId('platform-section-tabs')).toHaveAttribute('data-active', 'health');
    expect(screen.getByTestId('alerts-table')).toHaveTextContent('Datastore degraded');
    expect(screen.getByRole('status')).toHaveTextContent('New alarms may be missing');
    expect(screen.queryByTestId('platform-error-state')).not.toBeInTheDocument();
  });

  it('renders the one workload toolbar above the VM table once workload state is ready', () => {
    setResources([makeResource({ id: 'vm-app-01', type: 'vm' })]);

    render(() => <VmwarePageSurface />);
    expect(screen.queryByTestId('workloads-filter')).not.toBeInTheDocument();
    cleanup();

    mockUseWorkloadsState.mockReturnValue({
      surfaceConnected: () => true,
      surfaceInitialDataReceived: () => true,
      allGuests: () => [{ id: 'vm-app-01' }],
      filteredGuests: () => [{ id: 'vm-app-01' }],
      search: () => '',
      setSearch: vi.fn(),
    });
    render(() => <VmwarePageSurface />);
    expect(screen.getAllByTestId('workloads-filter')).toHaveLength(1);
    expect(
      screen
        .getByTestId('workloads-filter')
        .compareDocumentPosition(screen.getByTestId('workloads-surface')) &
        Node.DOCUMENT_POSITION_FOLLOWING,
    ).toBeTruthy();
  });

  it.each(['hosts', 'VMs'] as const)(
    'does not promise pending enumeration for absent %s with an unknown collection scope',
    (absent) => {
      // Viewer-safe runtime diagnostics do not expose saved host/VM scope flags.
      // Empty inventory alone must not imply disabled monitoring or a future poll.
      const resource = makeResource({
        id: absent === 'hosts' ? 'vm-app-01' : 'esxi-01',
        type: absent === 'hosts' ? 'vm' : 'agent',
        vmware: {
          entityType: absent === 'hosts' ? 'vm' : 'host',
          managedObjectId: absent === 'hosts' ? 'vm-1' : 'host-1',
          connectionId: 'vc-1',
        },
      });
      setResources([resource]);
      mockUseWorkloadsState.mockReturnValue({
        surfaceConnected: () => false,
        surfaceInitialDataReceived: () => false,
        filteredGuests: () => [],
        search: () => '',
        setSearch: vi.fn(),
        allGuests: () => (absent === 'hosts' ? [{ id: resource.id }] : []),
      });

      render(() => <VmwarePageSurface />);

      const emptyTable = screen.getByTestId(
        absent === 'hosts' ? 'hosts-table' : 'workloads-surface',
      );
      expect(emptyTable).toHaveTextContent(
        "Check the vCenter connection's collection scope and status in Settings.",
      );
      expect(
        screen.queryByText(/once the vCenter connection enumerates them/),
      ).not.toBeInTheDocument();
      expect(screen.getByTestId('hosts-table')).toHaveAttribute(
        'data-rows',
        absent === 'hosts' ? '0' : '1',
      );
      const stateOptions = mockUseWorkloadsState.mock.calls[0]?.[0] as {
        resourceSnapshot: () => Resource[];
      };
      expect(stateOptions.resourceSnapshot()).toEqual([resource]);
    },
  );

  it('keeps unavailable diagnostics separate from neutral empty inventory guidance', async () => {
    mockListInventorySources.mockRejectedValue(new Error('diagnostics unavailable'));
    setResources([
      makeResource({
        id: 'esxi-01',
        type: 'agent',
        vmware: { entityType: 'host', managedObjectId: 'host-1' },
      }),
    ]);

    render(() => <VmwarePageSurface />);

    const notice = await screen.findByTestId('vmware-inventory-completeness-notice');
    expect(notice).toHaveTextContent('vSphere inventory completeness is unavailable');
    expect(notice).toHaveTextContent(
      'cannot confirm that the current vCenter inventory is complete',
    );
    expect(screen.getByTestId('workloads-surface')).toHaveTextContent(
      "Check the vCenter connection's collection scope and status in Settings.",
    );
    expect(within(notice).getByRole('button', { name: 'Retry' })).toBeInTheDocument();
  });

  it('keeps failed reads and refresh controls distinct from absent monitoring', () => {
    const refetch = setResources([], { error: new Error('resource read failed') });

    render(() => <VmwarePageSurface />);

    expect(screen.getByTestId('platform-error-state')).toHaveTextContent(
      'Could not load VMware resources',
    );
    expect(screen.queryByTestId('hosts-table')).not.toBeInTheDocument();
    expect(screen.queryByTestId('workloads-surface')).not.toBeInTheDocument();
    fireEvent.click(screen.getByRole('button', { name: 'Refresh' }));
    expect(refetch).toHaveBeenCalledTimes(1);
  });

  it('preserves connection-setup guidance when the entire resource snapshot is empty', () => {
    render(() => <VmwarePageSurface />);

    expect(screen.getByTestId('platform-table-empty-state')).toHaveTextContent(
      'Add a vCenter connection in Settings to populate this page.',
    );
    expect(screen.queryByTestId('hosts-table')).not.toBeInTheDocument();
    expect(screen.queryByTestId('workloads-surface')).not.toBeInTheDocument();
  });

  it('narrows the VM table to a host picked in the hosts table, as Proxmox does', () => {
    setResources([
      makeResource({
        id: 'esxi-01',
        type: 'agent',
        vmware: {
          entityType: 'host',
          managedObjectId: 'host-1',
          connectionId: 'vc-1',
          clusterName: 'Production',
        },
      }),
      makeResource({
        id: 'vm-app-01',
        type: 'vm',
        vmware: {
          runtimeHostId: 'host-1',
          runtimeHostName: 'esxi-01',
          connectionId: 'vc-1',
          clusterName: 'Production',
        },
      }),
    ]);
    const [selected, setSelected] = createSignal<string | null>(null);
    const handleNodeSelect = vi.fn((scope: string | null) => setSelected(scope));
    mockUseWorkloadsState.mockReturnValue({
      surfaceConnected: () => true,
      surfaceInitialDataReceived: () => true,
      // The workload table's own placement for the host's VM.
      allGuests: () => [
        { id: 'vm-app-01', node: 'esxi-01.lab', instance: 'Production Cluster' },
        { id: 'vm-app-02', node: 'esxi-02.lab', instance: 'Production Cluster' },
      ],
      filteredGuests: () => [{ id: 'vm-app-01' }],
      search: () => '',
      setSearch: vi.fn(),
      selectedNode: selected,
      handleNodeSelect,
    });

    render(() => <VmwarePageSurface />);
    const hostButton = () => screen.getByRole('button', { name: 'host esxi-01' });
    const heading = () =>
      within(screen.getByTestId('workloads-surface')).getByRole('heading', { level: 2 });
    expect(hostButton()).toHaveAttribute('data-scope-section', 'vsphere-vms-section');
    expect(screen.getByTestId('vsphere-vms-section')).toContainElement(
      screen.getByTestId('workloads-surface'),
    );

    // The scope is the one the table gave the host's own VM.
    fireEvent.click(hostButton());
    expect(handleNodeSelect).toHaveBeenLastCalledWith(
      workloadNodeScopeId({ instance: 'Production Cluster', node: 'esxi-01.lab' }),
      'pve',
    );
    expect(hostButton()).toHaveAttribute('aria-pressed', 'true');
    expect(heading()).toHaveTextContent(/^VMs on esxi-01\s*1$/);

    // A second click on the host, or Show all hosts, clears it.
    fireEvent.click(hostButton());
    expect(handleNodeSelect).toHaveBeenLastCalledWith(null, null);
    fireEvent.click(hostButton());
    fireEvent.click(screen.getByRole('button', { name: 'Show all hosts' }));
    expect(handleNodeSelect).toHaveBeenLastCalledWith(null, null);
    expect(heading()).toHaveTextContent(/^VMs\s*1$/);
  });

  it('titles the VM table through the tableTitle slot and counts the filtered rows', () => {
    setResources([makeResource({ id: 'vm-app-01', type: 'vm' })]);
    const [ready, setReady] = createSignal(false);
    const [filtered, setFiltered] = createSignal([{ id: 'vm-app-01' }, { id: 'vm-app-02' }]);
    mockUseWorkloadsState.mockReturnValue({
      surfaceConnected: ready,
      surfaceInitialDataReceived: ready,
      allGuests: () => [{ id: 'vm-app-01' }, { id: 'vm-app-02' }, { id: 'vm-app-03' }],
      filteredGuests: filtered,
      search: () => 'app',
      setSearch: vi.fn(),
    });

    // The mocked surface renders the slot unconditionally; the real one renders
    // it with the table or the empty card. Kiosk unmounts the filter bar that
    // otherwise introduces the table, so the title has to carry the name.
    render(() => <VmwarePageSurface />);
    const heading = () =>
      within(screen.getByTestId('workloads-surface')).getByRole('heading', { level: 2 });
    expect(heading()).toHaveTextContent(/^VMs$/);

    // Once the toolbar is ready the count is the filtered rows (2), not the
    // inventory (3), and it keeps following them.
    setReady(true);
    expect(heading()).toHaveTextContent(/^VMs\s*2$/);
    setFiltered([{ id: 'vm-app-01' }]);
    expect(heading()).toHaveTextContent(/^VMs\s*1$/);
    setFiltered([]);
    expect(heading()).toHaveTextContent(/^VMs\s*0$/);
    expect(screen.getAllByRole('heading', { level: 2 })).toHaveLength(1);
  });

  it('surfaces stale in-guest agents on correlated vSphere VMs', () => {
    mockVersionInfo.mockReturnValue({
      version: 'v6.0.0-rc.6',
      agentUpdateTargetVersion: 'v6.0.0-rc.6',
    });
    setResources([
      makeResource({
        id: 'esxi-host-1',
        name: 'esxi-host-1',
        displayName: 'esxi-host-1',
        type: 'agent',
        agent: { osVersion: 'VMware ESXi 8.0.3' },
        vmware: { entityType: 'host', managedObjectId: 'host-1' },
      }),
      makeResource({
        id: 'vm-app-01',
        name: 'app-01',
        displayName: 'app-01',
        type: 'vm',
        agent: { agentId: 'agent-app-01', agentVersion: 'v5.1.34' },
        vmware: { entityType: 'vm', managedObjectId: 'vm-1', runtimeHostName: 'esxi-host-1' },
      }),
    ]);

    render(() => <VmwarePageSurface />);

    expect(screen.getByTestId('platform-section-tabs')).toHaveAttribute('data-active', 'overview');
    expect(screen.getByTestId('hosts-table')).toHaveAttribute('data-rows', '1');
    const notice = screen.getByTestId('platform-outdated-agent-notice');
    expect(notice).toHaveTextContent('app-01 runs an older Pulse agent (v5.1.34).');
    expect(notice).toHaveTextContent('latest fixes and VM details.');
    expect(screen.getByRole('link', { name: 'Open agent upgrade commands' })).toHaveAttribute(
      'href',
      '/settings/infrastructure/agent-doctor?agents=agent%3Aagent-app-01',
    );
  });

  it('leads the overview with vCenter health signals only when vCenter reports any', () => {
    const host = makeResource({
      id: 'esxi-host-1',
      type: 'agent',
      vmware: { entityType: 'host', managedObjectId: 'host-1' },
    });
    const alarmedDatastore = makeResource({
      id: 'datastore-1',
      type: 'storage',
      vmware: { entityType: 'datastore', managedObjectId: 'datastore-1' },
      incidents: [{ code: 'vmware_alarm', severity: 'warning', summary: 'Datastore latency' }],
    } as Partial<Resource> & Pick<Resource, 'id' | 'type'>);
    // Each query gets its own fixture so the test proves the signals come
    // from the Health query while the overview model keeps its own resources.
    const byCacheKey = (healthResources: Resource[]) =>
      mockUseUnifiedResources.mockImplementation((options: { cacheKey?: string }) => {
        const resources = options.cacheKey === 'vmware-health' ? healthResources : [host];
        return {
          resources: () => resources,
          loading: () => false,
          error: () => null,
          refetch: vi.fn().mockResolvedValue(resources),
        };
      });

    byCacheKey([host]);
    const { unmount } = render(() => <VmwarePageSurface />);
    expect(screen.queryByTestId('alerts-table')).not.toBeInTheDocument();
    unmount();

    byCacheKey([host, alarmedDatastore]);
    render(() => <VmwarePageSurface />);
    expect(screen.getByTestId('platform-section-tabs')).toHaveAttribute('data-active', 'overview');
    expect(screen.getByTestId('alerts-table')).toBeInTheDocument();
    expect(screen.getByTestId('hosts-table')).toHaveAttribute('data-rows', '1');
    expect(
      mockUseUnifiedResources.mock.calls.some(
        ([options]) =>
          (options as { cacheKey?: string }).cacheKey === 'vmware-health' &&
          (options as { enabled: () => boolean }).enabled(),
      ),
    ).toBe(true);
  });

  it('reuses the source-scoped page snapshot for the vSphere workload surface', async () => {
    const refetch = vi.fn().mockResolvedValue([]);
    const resources = [
      makeResource({
        id: 'esxi-host-1',
        type: 'agent',
        vmware: { entityType: 'host', managedObjectId: 'host-1' },
      }),
      makeResource({
        id: 'vm-app-01',
        type: 'vm',
        vmware: { entityType: 'vm', managedObjectId: 'vm-1' },
      }),
      makeResource({
        id: 'other-platform-vm',
        type: 'vm',
        platformType: 'proxmox-pve',
        vmware: undefined,
      }),
    ];
    setResources(resources, { refetch });

    render(() => <VmwarePageSurface />);

    expect(mockUseUnifiedResources).toHaveBeenCalledWith(
      expect.objectContaining({
        query: 'type=agent,vm&source=vmware-vsphere',
        cacheKey: 'vmware-overview',
      }),
    );
    const stateOptions = mockUseWorkloadsState.mock.calls[0]?.[0] as {
      resourceSnapshot: () => Resource[] | undefined;
      resourceSnapshotRefetch: () => Promise<unknown>;
    };
    expect(stateOptions.resourceSnapshot()?.map((resource) => resource.id)).toEqual([
      'esxi-host-1',
      'vm-app-01',
    ]);

    await stateOptions.resourceSnapshotRefetch();
    expect(refetch).toHaveBeenCalledTimes(1);
  });

  it('hydrates only the active vSphere workflow resource family', () => {
    mockPathname.mockReturnValue('/vmware/networks');
    setResources([
      makeResource({
        id: 'esxi-host-1',
        type: 'agent',
        vmware: { entityType: 'host', managedObjectId: 'host-1' },
      }),
      makeResource({
        id: 'network-1',
        type: 'network',
        vmware: { entityType: 'network', managedObjectId: 'network-1' },
      }),
    ]);

    render(() => <VmwarePageSurface />);

    const activeCall = mockUseUnifiedResources.mock.calls.find(([options]) =>
      (options as { enabled: () => boolean }).enabled(),
    );
    expect(activeCall?.[0]).toEqual(
      expect.objectContaining({
        cacheKey: 'vmware-networks',
        query: 'type=agent,network&source=vmware-vsphere',
      }),
    );
  });

  it('does not treat vSphere ESXi API host resources as Pulse agent update targets', () => {
    mockVersionInfo.mockReturnValue({
      version: 'v6.0.0-rc.6',
      agentUpdateTargetVersion: 'v6.0.0-rc.6',
    });
    setResources([
      makeResource({
        id: 'esxi-host-1',
        name: 'esxi-host-1',
        displayName: 'esxi-host-1',
        type: 'agent',
        agent: { agentId: 'esxi-host-1', agentVersion: 'v5.1.34', osVersion: 'VMware ESXi 8.0.3' },
        vmware: { entityType: 'host', managedObjectId: 'host-1' },
      }),
      makeResource({
        id: 'vm-app-01',
        name: 'app-01',
        displayName: 'app-01',
        type: 'vm',
        vmware: { entityType: 'vm', managedObjectId: 'vm-1', runtimeHostName: 'esxi-host-1' },
      }),
    ]);

    render(() => <VmwarePageSurface />);

    expect(screen.getByTestId('hosts-table')).toHaveAttribute('data-rows', '1');
    expect(screen.queryByTestId('platform-outdated-agent-notice')).not.toBeInTheDocument();
  });

  it('does not surface stale-agent notices for development builds without an agent target', () => {
    mockVersionInfo.mockReturnValue({
      version: '6.0.0-rc.6+git.172.g2c360f779.dirty',
      isDevelopment: true,
    });
    setResources([
      makeResource({
        id: 'vm-app-01',
        name: 'app-01',
        displayName: 'app-01',
        type: 'vm',
        agent: { agentId: 'agent-app-01', agentVersion: 'v5.1.34' },
        vmware: { entityType: 'vm', managedObjectId: 'vm-1', runtimeHostName: 'esxi-host-1' },
      }),
    ]);

    render(() => <VmwarePageSurface />);

    expect(screen.queryByTestId('platform-outdated-agent-notice')).not.toBeInTheDocument();
  });

  it('surfaces viewer-safe vCenter collection completeness diagnostics', async () => {
    mockListInventorySources.mockResolvedValue({
      sources: [
        {
          type: 'vmware',
          name: 'Production vCenter',
          state: 'active',
          surfaces: ['vms'],
          completeness: {
            state: 'degraded',
            issueCount: 3,
            issues: [{ stage: 'tags', category: 'permission', occurrences: 3 }],
          },
        },
      ],
    });
    setResources([
      makeResource({
        id: 'esxi-host-1',
        type: 'agent',
        vmware: { entityType: 'host', managedObjectId: 'host-1' },
      }),
    ]);

    render(() => <VmwarePageSurface />);

    const notice = await screen.findByTestId('vmware-inventory-completeness-notice');
    expect(notice).toHaveTextContent('Some vSphere inventory details are incomplete');
    expect(notice).toHaveTextContent(
      'Production vCenter: the last successful collection reported 3 optional read issues.',
    );
  });

  it('names stale ESXi hosts longest silence first using vCenter lastSeen and ticks live with aria-live="off"', () => {
    vi.useFakeTimers();
    try {
      const now = Date.UTC(2026, 11, 5, 12, 0, 0);
      vi.setSystemTime(now);
      const agoIso = (ms: number) => new Date(now - ms).toISOString();
      const MIN = 60_000;
      const HOUR = 3_600_000;

      const resources: Resource[] = [
        makeResource({
          id: 'esxi-fresh',
          name: 'esxi-fresh',
          type: 'agent',
          sourceStatus: { vmware: { status: 'online', lastSeen: agoIso(5_000) } },
        }),
        makeResource({
          id: 'esxi-02',
          name: 'esxi-02',
          type: 'agent',
          lastSeen: now - 5_000,
          sourceStatus: {
            vmware: { status: 'stale', lastSeen: agoIso(2 * HOUR) },
            agent: { status: 'online', lastSeen: agoIso(5_000) },
          },
        }),
        makeResource({
          id: 'esxi-01',
          name: 'esxi-01',
          type: 'agent',
          lastSeen: now - 5_000,
          sourceStatus: {
            vmware: { status: 'stale', lastSeen: agoIso(6 * HOUR) },
            agent: { status: 'online', lastSeen: agoIso(5_000) },
          },
        }),
        makeResource({
          id: 'esxi-03',
          name: 'esxi-03',
          type: 'agent',
          sourceStatus: { vmware: { status: 'stale', lastSeen: agoIso(45 * MIN) } },
        }),
        makeResource({
          id: 'esxi-04',
          name: 'esxi-04',
          type: 'agent',
          sourceStatus: { vmware: { status: 'stale', lastSeen: agoIso(15 * MIN) } },
        }),
      ];
      setResources(resources);

      render(() => <VmwarePageSurface />);

      const detail = screen.getByTestId('vmware-health-freshness-detail');
      expect(detail).toHaveAttribute('aria-live', 'off');
      expect(detail).toHaveTextContent(
        'Last vCenter reading: esxi-01 6 hours ago, esxi-02 2 hours ago, esxi-03 45 mins ago and 1 more host.',
      );
      expect(detail).not.toHaveTextContent('esxi-fresh');

      vi.advanceTimersByTime(61 * MIN);
      expect(detail).toHaveTextContent(
        'Last vCenter reading: esxi-01 7 hours ago, esxi-02 3 hours ago, esxi-03 1 hour ago and 1 more host.',
      );
    } finally {
      vi.useRealTimers();
    }
  });

  it('names failed and degraded hosts independently on the Health tab and falls back cleanly on missing or zero timestamps', async () => {
    vi.useFakeTimers();
    try {
      const now = Date.UTC(2026, 11, 5, 12, 0, 0);
      vi.setSystemTime(now);
      mockPathname.mockReturnValue('/vmware/health');

      const alarmHost = makeResource({
        id: 'esxi-north',
        type: 'agent',
        sourceStatus: { vmware: { status: 'online' } },
        incidents: [{ code: 'vmware_alarm', summary: 'Host fan alarm', severity: 'critical' }],
      });
      const initialHosts: Resource[] = [
        alarmHost,
        makeResource({
          id: 'esxi-err',
          name: 'esxi-err',
          type: 'agent',
          sourceStatus: {
            vmware: {
              status: 'error',
              error: 'dial tcp 10.0.0.5:443: i/o timeout',
              lastSeen: new Date(now - 25 * 60_000).toISOString(),
            },
          },
        }),
        makeResource({
          id: 'esxi-zero',
          name: 'esxi-zero',
          type: 'agent',
          sourceStatus: {
            vmware: {
              status: 'degraded',
              lastSeen: '0001-01-01T00:00:00Z',
            },
          },
          health: { verdict: 'stale', reasons: [{ code: 'telemetry_stale', detail: '14m' }] },
        }),
      ];
      const [healthSnapshot, setHealthSnapshot] = createSignal<Resource[]>(initialHosts);
      const facets = { byType: { agent: 3 }, incidentCount: 1 };
      setResources(initialHosts);
      const defaults = mockUseUnifiedResources.getMockImplementation()!;
      mockUseUnifiedResources.mockImplementation((options: { cacheKey: string }) => ({
        ...defaults(),
        facets: () => facets,
        ...(options.cacheKey === 'vmware-health' ? { resources: healthSnapshot } : {}),
      }));

      render(() => <VmwarePageSurface />);
      await Promise.resolve();
      expect(screen.getByTestId('platform-section-tabs')).toHaveAttribute('data-active', 'health');

      expect(screen.getByTestId('vmware-health-freshness-banner')).toHaveTextContent(
        'Some vSphere collection sources are degraded',
      );
      expect(screen.getByTestId('vmware-health-freshness-banner')).toHaveTextContent(
        'Some vSphere collections failed',
      );
      expect(
        screen.getAllByTestId('vmware-health-freshness-detail').map((el) => el.textContent),
      ).toEqual([
        'Last vCenter reading: esxi-err 25 mins ago.',
        'Last vCenter reading: esxi-zero (no report for 14m).',
      ]);

      setHealthSnapshot([
        alarmHost,
        makeResource({
          id: 'esxi-no-time',
          name: 'esxi-no-time',
          type: 'agent',
          sourceStatus: { vmware: { status: 'stale' } },
        }),
      ]);
      expect(screen.getByTestId('vmware-health-freshness-detail')).toHaveTextContent(
        'Last vCenter reading: esxi-no-time (no reading time reported).',
      );
    } finally {
      cleanup();
      vi.useRealTimers();
    }
  });

  it('names affected non-host vSphere resources when all ESXi hosts are fresh', () => {
    const host = makeResource({
      id: 'esxi-01',
      name: 'esxi-01',
      type: 'agent',
      sourceStatus: { vmware: { status: 'online' } },
    });
    const staleDatastore = makeResource({
      id: 'store-01',
      name: 'store-01',
      type: 'storage',
      vmware: { entityType: 'datastore' },
      sourceStatus: { vmware: { status: 'stale' } },
    });
    const staleVm = makeResource({
      id: 'vm-app-01',
      name: 'vm-app-01',
      type: 'vm',
      vmware: { entityType: 'vm' },
      sourceStatus: { vmware: { status: 'stale' } },
    });
    const [healthSnapshot, setHealthSnapshot] = createSignal<Resource[]>([host, staleDatastore]);
    setResources([host]);
    const defaults = mockUseUnifiedResources.getMockImplementation()!;
    mockUseUnifiedResources.mockImplementation((options: { cacheKey: string }) => ({
      ...defaults(),
      ...(options.cacheKey === 'vmware-health' ? { resources: healthSnapshot } : {}),
    }));

    render(() => <VmwarePageSurface />);

    expect(screen.getByTestId('vmware-health-freshness-detail')).toHaveTextContent(
      'Last vCenter reading: store-01 (no reading time reported).',
    );

    setHealthSnapshot([host, staleDatastore, staleVm]);
    expect(screen.getByTestId('vmware-health-freshness-detail')).toHaveTextContent(
      'Last vCenter reading: store-01 (no reading time reported) and vm-app-01 (no reading time reported).',
    );
  });

  it('keeps tabs and inventory visible when the activity timeline request fails and lets Activity show its own error', async () => {
    const host = makeResource({
      id: 'esxi-01',
      name: 'esxi-01',
      type: 'agent',
      vmware: { entityType: 'host', managedObjectId: 'host-1' },
    });
    const vm = makeResource({
      id: 'vm-app-01',
      name: 'app-01',
      type: 'vm',
      vmware: { entityType: 'vm', managedObjectId: 'vm-1', runtimeHostName: 'esxi-01' },
    });
    setResources([host, vm]);
    const defaults = mockUseUnifiedResources.getMockImplementation()!;
    mockUseUnifiedResources.mockImplementation(() => ({
      ...defaults(),
      facets: () => ({ byType: { agent: 1, vm: 1, storage: 1 }, incidentCount: 0 }),
    }));
    mockGetGlobalTimeline.mockRejectedValue(new Error('timeline unavailable'));

    render(() => <VmwarePageSurface />);

    await vi.waitFor(() => {
      expect(screen.getByTestId('platform-section-tabs')).toHaveAttribute(
        'data-tabs',
        'overview,storage,activity',
      );
    });
    expect(mockGetGlobalTimeline).toHaveBeenCalledTimes(1);
    expect(screen.getByTestId('hosts-table')).toHaveAttribute('data-rows', '1');
    expect(screen.queryByTestId('platform-error-state')).not.toBeInTheDocument();

    cleanup();
    mockPathname.mockReturnValue('/vmware/activity');
    mockGetGlobalTimeline.mockReset();
    mockGetGlobalTimeline
      .mockRejectedValueOnce(new Error('timeline probe unavailable'))
      .mockRejectedValueOnce(new Error('timeline unavailable'))
      .mockResolvedValueOnce({
        recentChanges: [
          {
            id: 'evt-1',
            resourceId: 'vm-app-01',
            resourceName: 'app-01',
            resourceType: 'vm',
            kind: 'activity',
            sourceType: 'platform_event',
            sourceAdapter: 'vmware_adapter',
            title: 'VM powered on',
            eventType: 'VmPoweredOnEvent',
            state: 'success',
            observedAt: '2026-12-24T13:58:00Z',
          },
        ],
      });

    render(() => <VmwarePageSurface />);

    expect(await screen.findByTestId('platform-error-state')).toHaveTextContent(
      'Could not load vSphere activity',
    );
    expect(screen.getByTestId('platform-section-tabs')).toHaveAttribute('data-active', 'activity');
    expect(screen.getByTestId('platform-section-tabs')).toHaveAttribute(
      'data-tabs',
      'overview,storage,activity',
    );

    fireEvent.click(screen.getByRole('button', { name: 'Refresh' }));
    expect(await screen.findByTestId('activity-table')).toBeInTheDocument();
  });

  it('keeps an open Activity tab up to date and keeps its rows when a refresh fails', async () => {
    vi.useFakeTimers();
    try {
      mockPathname.mockReturnValue('/vmware/activity');
      setResources([
        makeResource({
          id: 'esxi-01',
          type: 'agent',
          vmware: { entityType: 'host', managedObjectId: 'host-1' },
        }),
      ]);
      const event = {
        id: 'evt-1',
        resourceId: 'esxi-01',
        kind: 'activity',
        sourceType: 'platform_event',
        sourceAdapter: 'vmware_adapter',
        observedAt: '2026-12-24T13:58:00Z',
      };
      mockGetGlobalTimeline.mockImplementation(async (query: { limit: number }) => ({
        recentChanges: query.limit === 1 ? [event] : [],
      }));
      const reads = () =>
        mockGetGlobalTimeline.mock.calls.filter(([query]) => query.limit === 100).length;

      render(() => <VmwarePageSurface />);
      await vi.advanceTimersByTimeAsync(100);
      expect(reads()).toBe(1);

      mockGetGlobalTimeline.mockResolvedValue({ recentChanges: [event] });
      await vi.advanceTimersByTimeAsync(30_000);
      expect(reads()).toBe(2);
      expect(screen.queryByText('Could not refresh vSphere activity')).not.toBeInTheDocument();

      mockGetGlobalTimeline.mockRejectedValue(new Error('timeline unavailable'));
      await vi.advanceTimersByTimeAsync(30_000);
      expect(screen.getByTestId('activity-table')).toBeInTheDocument();
      expect(screen.getByText('Could not refresh vSphere activity')).toBeInTheDocument();
    } finally {
      cleanup();
      vi.useRealTimers();
    }
  });
});
