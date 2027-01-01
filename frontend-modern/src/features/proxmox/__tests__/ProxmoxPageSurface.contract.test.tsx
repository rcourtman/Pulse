import { cleanup, fireEvent, render, screen, waitFor } from '@solidjs/testing-library';
import { Route, Router } from '@solidjs/router';
import { batch, createSignal } from 'solid-js';
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest';
import type { UnifiedResourceFacets } from '@/hooks/useUnifiedResources';
import { eventBus } from '@/stores/events';
import type { Resource } from '@/types/resource';
import { ProxmoxPageSurface } from '../ProxmoxPageSurface';
import { ReplicationInventoryFormatError } from '../proxmoxReplicationInventory';

const mockUseUnifiedResources = vi.fn();
const mockPathname = vi.hoisted(() => vi.fn(() => '/proxmox/overview'));
const mockVersionInfo = vi.hoisted(() => vi.fn());
const mockStorageProps = vi.hoisted(() => vi.fn());
const mockTotalStats = vi.hoisted(() => vi.fn());
const mockNodesTableProps = vi.hoisted(() => vi.fn());
const mockBackupsTableProps = vi.hoisted(() => vi.fn());
const mockWorkloadSearch = vi.hoisted(() => vi.fn(() => ''));
const mockSelectedNode = vi.hoisted(() => vi.fn<() => string | null>(() => null));
const mockHandleNodeSelect = vi.hoisted(() => vi.fn());
const mockWorkloadsOptions = vi.hoisted(() => vi.fn());
const mockWorkloadsSurfaceProps = vi.hoisted(() => vi.fn());
const mockWorkloadsStateRef = vi.hoisted(() => ({ current: undefined as unknown }));
const mockWorkloadsReady = vi.hoisted(() => vi.fn(() => false));
const mockActiveAlerts = vi.hoisted(() => ({}) as Record<string, unknown>);
const mockFetchReplicationJobs = vi.hoisted(() =>
  vi.fn((_signal?: AbortSignal) => Promise.resolve([] as unknown[])),
);

const makeResource = (resource: Partial<Resource> & Pick<Resource, 'id' | 'type'>): Resource =>
  ({
    name: resource.id,
    displayName: resource.id,
    platformId: 'proxmox-1',
    platformType: 'proxmox-pve',
    sourceType: 'api',
    sources: ['agent', 'proxmox'],
    status: 'online',
    lastSeen: 1_700_000_000_000,
    ...resource,
  }) as Resource;

const setResources = (resources: Resource[]) => {
  mockUseUnifiedResources.mockReturnValue({
    resources: () => resources,
    loading: () => false,
    error: () => null,
    refetch: vi.fn(),
  });
};

const setResourcesSnapshot = (resources: Resource[] | undefined, loading = false) => {
  mockUseUnifiedResources.mockReturnValue({
    resources: () => resources as Resource[],
    loading: () => loading,
    error: () => null,
    refetch: vi.fn(),
  });
};

const mockGuests = vi.hoisted(() => ({ value: [{ id: 'vm-1' }] as object[] }));

vi.mock('@/contexts/appRuntime', () => ({
  useWebSocket: () => ({ activeAlerts: mockActiveAlerts }),
}));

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

vi.mock('@solidjs/router', async () => {
  const actual = await vi.importActual<typeof import('@solidjs/router')>('@solidjs/router');
  return {
    ...actual,
    useLocation: () => ({ pathname: mockPathname() }),
  };
});

vi.mock('@/components/Storage/Storage', () => ({
  default: (props: { forcedSourceFilter?: string }) => {
    mockStorageProps(props);
    return <div data-testid="storage-surface" />;
  },
}));

vi.mock('@/components/Workloads/WorkloadsFilter', () => ({
  WorkloadsFilter: () => <div data-testid="workloads-filter" />,
}));

vi.mock('@/components/Workloads/WorkloadsSurface', () => ({
  WorkloadsSurface: (props: Record<string, unknown>) => {
    mockWorkloadsSurfaceProps(props);
    return <div data-testid="workloads-surface" />;
  },
}));

vi.mock('@/components/Workloads/useWorkloadsState', () => ({
  useWorkloadsState: (options: unknown) => {
    mockWorkloadsOptions(options);
    const state = {
      surfaceConnected: mockWorkloadsReady,
      surfaceInitialDataReceived: mockWorkloadsReady,
      allGuests: () => (mockWorkloadsReady() ? mockGuests.value : []),
      guestParentNodeMap: () => ({}),
      selectedNode: mockSelectedNode,
      handleNodeSelect: mockHandleNodeSelect,
      selectedHostHint: () => null,
      totalStats: mockTotalStats,
      search: mockWorkloadSearch,
      setSearch: vi.fn(),
    };
    mockWorkloadsStateRef.current = state;
    return state;
  },
}));

vi.mock('@/features/platformPage/sharedPlatformPage', () => ({
  PlatformErrorState: () => <div data-testid="platform-error-state" />,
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
      {props.title}. {props.description}
    </div>
  ),
  PlatformTableLoadingState: () => <div data-testid="platform-table-loading-state" />,
}));

vi.mock('../ProxmoxBackupsTable', () => ({
  ProxmoxBackupsTable: (props: { workloads: Resource[]; servers: Resource[] }) => {
    mockBackupsTableProps(props);
    return <div data-testid="backups-table" />;
  },
}));

vi.mock('../ProxmoxCephTable', () => ({
  ProxmoxCephTable: () => <div data-testid="ceph-table" />,
}));

vi.mock('../ProxmoxMailGatewayTable', () => ({
  ProxmoxMailGatewayTable: () => <div data-testid="mail-table" />,
}));

vi.mock('../ProxmoxNodesTable', () => ({
  ProxmoxNodesTable: (props: { nodes: Resource[]; search?: () => string; topology?: unknown }) => {
    mockNodesTableProps(props);
    return (
      <div
        data-testid="nodes-table"
        data-rows={props.nodes.length}
        data-search={props.search?.() ?? ''}
      />
    );
  },
}));

vi.mock('../ProxmoxReplicationTable', () => ({
  ProxmoxReplicationTable: (props: {
    jobs?: unknown[];
    nodes?: Resource[];
    error?: unknown;
    onRetry: () => void;
  }) => (
    <div
      data-testid="replication-table"
      data-jobs={props.jobs === undefined ? 'loading' : props.jobs.length}
      data-nodes={props.nodes?.length ?? 0}
      data-error={props.error ? 'yes' : 'no'}
    >
      <button type="button" onClick={() => props.onRetry()}>
        Retry replication
      </button>
    </div>
  ),
  fetchReplicationJobs: (signal?: AbortSignal) => mockFetchReplicationJobs(signal),
}));

const renderSurface = () =>
  render(() => (
    <Router>
      <Route path="/" component={ProxmoxPageSurface} />
    </Router>
  ));

describe('ProxmoxPageSurface contract', () => {
  beforeEach(() => {
    mockWorkloadsOptions.mockClear();
    mockWorkloadsReady.mockReturnValue(false);
    mockSelectedNode.mockReturnValue(null);
    mockHandleNodeSelect.mockClear();
    mockPathname.mockReturnValue('/proxmox/overview');
    mockVersionInfo.mockReturnValue(null);
    mockTotalStats.mockReturnValue({
      total: 3,
      running: 1,
      degraded: 1,
      stopped: 1,
      vms: 3,
      containers: 0,
      appContainers: 0,
      pods: 0,
    });
    mockWorkloadSearch.mockReturnValue('');
  });

  it('passes the committed resource change metadata into the Workloads owner', () => {
    const change = { version: 3, changedIds: new Set(['vm-1']) };
    const resourceSnapshotChange = () => change;
    mockUseUnifiedResources.mockReturnValue({
      resources: () => [makeResource({ id: 'vm-1', type: 'vm' })],
      resourceSnapshotChange,
      loading: () => false,
      error: () => null,
      refetch: vi.fn(),
    });

    renderSurface();

    expect(mockWorkloadsOptions).toHaveBeenCalledWith(
      expect.objectContaining({ resourceSnapshotChange }),
    );
    // Guests and nodes reach the state only through that snapshot.
    const options = mockWorkloadsOptions.mock.lastCall?.[0] as Record<string, unknown>;
    for (const option of ['vms', 'containers', 'nodes', 'useWorkloads']) {
      expect(options, option).not.toHaveProperty(option);
    }
  });

  afterEach(() => {
    cleanup();
    vi.clearAllMocks();
  });

  it('scopes the storage tab to both PVE and PBS resources', () => {
    mockPathname.mockReturnValue('/proxmox/storage');
    setResources([
      makeResource({
        id: 'pbs-datastore-1',
        type: 'storage',
        platformType: 'proxmox-pbs',
        sources: ['pbs'],
      }),
    ]);

    renderSurface();

    expect(screen.getByTestId('storage-surface')).toBeInTheDocument();
    expect(mockStorageProps).toHaveBeenCalledWith(
      expect.objectContaining({ forcedSourceFilter: 'proxmox-all' }),
    );
  });

  it('tells the Storage surface whether its tab is the one showing', () => {
    // Storage stays mounted behind the other tabs; their ?resource= links
    // must not open a pool.
    mockPathname.mockReturnValue('/proxmox/storage');
    setResources([
      makeResource({
        id: 'pbs-datastore-1',
        type: 'storage',
        platformType: 'proxmox-pbs',
        sources: ['pbs'],
      }),
    ]);

    renderSurface();

    expect(screen.getByTestId('storage-surface')).toBeInTheDocument();
    const props = mockStorageProps.mock.lastCall?.[0] as { routeActive?: boolean };
    expect(props.routeActive).toBe(true);
  });

  it('surfaces stale agent-backed Proxmox nodes', () => {
    mockVersionInfo.mockReturnValue({
      version: 'v6.0.0-rc.6',
      agentUpdateTargetVersion: 'v6.0.0-rc.6',
    });
    setResources([
      makeResource({
        id: 'agent:delly',
        name: 'delly',
        displayName: 'delly',
        type: 'agent',
        proxmox: { nodeName: 'delly', clusterName: 'homelab' },
        agent: { agentId: 'agent-delly', agentVersion: 'v5.1.34' },
      }),
    ]);

    renderSurface();

    expect(screen.getByTestId('platform-section-tabs')).toHaveAttribute('data-active', 'overview');
    expect(screen.getByTestId('nodes-table')).toHaveAttribute('data-rows', '1');
    const notice = screen.getByTestId('platform-outdated-agent-notice');
    expect(notice).toHaveTextContent('delly runs an older Pulse agent (v5.1.34).');
    expect(notice).toHaveTextContent('latest fixes and node details');
    expect(screen.getByRole('link', { name: 'Open agent upgrade commands' })).toHaveAttribute(
      'href',
      '/settings/infrastructure/agent-doctor?agents=agent%3Aagent-delly',
    );
  });

  it.each(['agent', 'vm'] as const)(
    'qualifies retained Overview readings when a %s has a stale VE source',
    (type) => {
      const lastSeen = '2026-12-01T18:45:00Z';
      const row = makeResource({
        id: 've-row',
        type,
        proxmox: { nodeName: 'pve1', instance: 'lab' },
      });
      const [resources, setSnapshot] = createSignal<Resource[]>([row]);
      const applySourceStates = (proxmox: string, agent: string) =>
        setSnapshot([
          {
            ...row,
            sourceStatus: {
              proxmox: { status: proxmox, lastSeen },
              agent: { status: agent, lastSeen },
            },
          },
        ]);
      mockUseUnifiedResources.mockReturnValue({
        resources,
        loading: () => false,
        error: () => null,
        refetch: vi.fn(),
      });
      renderSurface();

      const notice = () => screen.queryByTestId('pve-overview-stale-notice');
      expect(notice()).not.toBeInTheDocument();
      applySourceStates('pending', 'online');
      expect(notice()).not.toBeInTheDocument();
      applySourceStates('stale', 'online');
      expect(notice()).toHaveTextContent('Some Proxmox VE readings are stale.');
      expect(screen.getByTestId('workloads-surface')).toBeVisible();
      expect(screen.getByTestId('nodes-table')).toBeVisible();
      applySourceStates('online', 'stale');
      expect(notice()).not.toBeInTheDocument();
    },
  );

  it('identifies same-named VE nodes across installations even with online linked agents', () => {
    const node = (instance: string, staleHours?: number) =>
      makeResource({
        id: `agent:${instance}-pve1`,
        name: 'pve1',
        type: 'agent',
        proxmox: { nodeName: 'pve1', instance },
        sourceStatus: {
          agent: { status: 'online', lastSeen: new Date().toISOString() },
          proxmox: {
            status: staleHours ? 'stale' : 'online',
            lastSeen: new Date(Date.now() - (staleHours ?? 0) * 3_600_000).toISOString(),
          },
        },
      });
    const [resources, setSnapshot] = createSignal([node('east', 10), node('west')]);
    mockUseUnifiedResources.mockReturnValue({
      resources,
      loading: () => false,
      error: () => null,
      refetch: vi.fn(),
    });
    renderSurface();

    const detail = () => screen.getByTestId('pve-overview-stale-detail');
    expect(detail().textContent).toBe('Last Proxmox VE reading: pve1 (east) 10 hours ago.');
    expect(screen.queryByTestId('pve-overview-collection-notice')).not.toBeInTheDocument();

    setSnapshot([node('west', 3), node('east', 10)]);
    expect(detail().textContent).toBe(
      'Last Proxmox VE reading: pve1 (east) 10 hours ago and pve1 (west) 3 hours ago.',
    );
  });

  it('calls an offline VE node offline, not stale, and does not count its guests again', () => {
    const lastSeen = new Date(Date.now() - 2.1 * 3_600_000).toISOString();
    const stale = { proxmox: { status: 'stale', lastSeen } };
    const node = (name: string, status: string) =>
      makeResource({
        id: `agent:${name}`,
        name,
        type: 'agent',
        status: status as Resource['status'],
        proxmox: { nodeName: name, instance: 'lab' },
        sourceStatus: stale,
      });
    const guest = makeResource({
      id: 'vm:100',
      type: 'vm',
      parentId: 'agent:pve1',
      proxmox: { nodeName: 'pve1', instance: 'lab' },
      sourceStatus: stale,
    });
    const [resources, setSnapshot] = createSignal<Resource[]>([node('pve1', 'offline'), guest]);
    mockUseUnifiedResources.mockReturnValue({
      resources,
      loading: () => false,
      error: () => null,
      refetch: vi.fn(),
    });
    renderSurface();

    const offline = () => screen.queryByTestId('pve-overview-offline-notice');
    expect(offline()).toHaveTextContent('pve1 is offline.');
    // The node is already named above, so the reading does not name it again.
    expect(offline()).toHaveTextContent('Current readings for its guests are not available.');
    expect(offline()).toHaveTextContent('Last Proxmox VE reading: 2 hours ago.');
    expect(screen.queryByTestId('pve-overview-stale-notice')).not.toBeInTheDocument();

    setSnapshot([node('pve1', 'offline'), node('pve2', 'offline'), node('pve3', 'online')]);
    expect(offline()).toHaveTextContent('2 Proxmox VE nodes are offline.');
    expect(offline()).toHaveTextContent('Current readings for their guests are not available.');
    expect(offline()).toHaveTextContent(
      'Last Proxmox VE reading: pve1 2 hours ago and pve2 2 hours ago.',
    );
    expect(screen.getByTestId('pve-overview-stale-detail')).toHaveTextContent(
      'Last Proxmox VE reading: pve3 2 hours ago.',
    );
  });

  it('keeps VE collection failures and stale readings separate as sources recover', () => {
    const node = makeResource({
      id: 'pve-node-1',
      type: 'agent',
      proxmox: { nodeName: 'pve1', instance: 'lab' },
    });
    const [resources, setSnapshot] = createSignal<Resource[]>([node]);
    mockUseUnifiedResources.mockReturnValue({
      resources,
      loading: () => false,
      error: () => null,
      refetch: vi.fn(),
    });
    renderSurface();

    const notice = () => screen.queryByTestId('pve-overview-stale-notice');
    const failure = () => screen.queryByTestId('pve-overview-collection-notice');
    expect(notice()).not.toBeInTheDocument();
    expect(failure()).not.toBeInTheDocument();

    const failed = {
      ...node,
      sourceStatus: {
        proxmox: { status: 'unauthorized', error: 'Proxmox API token rejected' },
        agent: { status: 'online' },
      },
    };
    setSnapshot([failed]);
    expect(failure()).toHaveTextContent('Some Proxmox VE collections failed.');
    expect(failure()).toHaveTextContent('may be missing or out of date');
    const failureDetail = () => screen.getByTestId('pve-overview-collection-detail');
    expect(failureDetail()).toHaveTextContent(
      'Last Proxmox VE reading: pve-node-1 (no reading time reported).',
    );
    expect(failureDetail().closest('[role="status"]')).toBeNull();
    expect(failure()?.querySelector('[role="status"]')).toHaveTextContent(
      'Some Proxmox VE collections failed.',
    );
    expect(notice()).not.toBeInTheDocument();

    const dateAgo = (hours: number) =>
      new Date(Date.now() - (hours + 0.1) * 3_600_000).toISOString();
    const quietNode = (name: string, lastSeen?: string) =>
      makeResource({
        id: `agent:${name}`,
        name,
        type: 'agent',
        proxmox: { nodeName: name, instance: 'lab' },
        sourceStatus: {
          proxmox: { status: 'stale', lastSeen },
          agent: { status: 'online', lastSeen: dateAgo(0) },
        },
      });
    const detail = () => screen.getByTestId('pve-overview-stale-detail');
    setSnapshot([
      failed,
      quietNode('pve2', dateAgo(2)),
      quietNode('pve3', dateAgo(10)),
      quietNode('pve4'),
    ]);
    expect(failure()).toBeVisible();
    expect(detail()).toHaveTextContent(
      'Last Proxmox VE reading: pve3 10 hours ago, pve2 2 hours ago and pve4 (no reading time reported).',
    );
    // The visible ticking detail is not part of the live status region.
    expect(detail().closest('[role="status"]')).toBeNull();
    expect(notice()?.querySelector('[role="status"]')).toHaveTextContent(
      'Some Proxmox VE readings are stale.',
    );

    setSnapshot([failed, ...[2, 3, 4, 5, 6].map((n) => quietNode(`pve${n}`, dateAgo(n)))]);
    expect(detail()).toHaveTextContent(
      'Last Proxmox VE reading: pve6 6 hours ago, pve5 5 hours ago, pve4 4 hours ago and 2 more nodes.',
    );

    const quietGuest = makeResource({
      id: 'quiet-guest',
      type: 'vm',
      sourceStatus: {
        proxmox: { status: 'stale', error: 'Older poll timed out' },
        agent: { status: 'online' },
      },
    });
    setSnapshot([failed, quietGuest]);
    expect(failure()).toBeVisible();
    expect(notice()).toHaveTextContent('Some Proxmox VE readings are stale.');
    expect(detail()).toHaveTextContent('Affected: 1 guest.');

    // VE is now online on the node. Linked agent staleness cannot keep the failure up.
    setSnapshot([
      {
        ...node,
        sourceStatus: { proxmox: { status: 'online' }, agent: { status: 'stale' } },
        health: {
          verdict: 'stale',
          reasons: [{ code: 'telemetry_stale', detail: '14m' }],
        },
      },
      quietGuest,
    ]);
    expect(failure()).not.toBeInTheDocument();
    expect(notice()).toBeVisible();

    // Backend health still qualifies readings when no connected or unrelated source refutes it.
    setSnapshot([
      {
        ...node,
        health: {
          verdict: 'stale',
          reasons: [{ code: 'telemetry_stale', detail: '14m' }],
        },
      },
    ]);
    expect(notice()).toBeVisible();
    expect(failure()).not.toBeInTheDocument();

    expect(detail()).toHaveTextContent(
      'Last Proxmox VE reading: pve-node-1 (no reading time reported).',
    );

    // Pending with no error isn't a failure, even while another source has never reported.
    setSnapshot([
      {
        ...node,
        sourceStatus: { proxmox: { status: 'pending' } },
      },
    ]);
    expect(notice()).not.toBeInTheDocument();
    expect(failure()).not.toBeInTheDocument();

    setSnapshot([
      { ...node, sourceStatus: { proxmox: { status: 'pending', error: 'Initial read failed' } } },
    ]);
    expect(failure()).toBeVisible();
    expect(notice()).not.toBeInTheDocument();

    // Older snapshots can report an explicit failure through connection health alone.
    setSnapshot([{ ...node, proxmox: { ...node.proxmox, connectionHealth: 'error' } }]);
    expect(failure()).toBeVisible();
    expect(notice()).not.toBeInTheDocument();
  });

  it('toggles only the node scope when the selected node is activated again', () => {
    const node = makeResource({
      id: 'agent:pve1',
      name: 'pve1',
      type: 'agent',
      proxmox: { nodeName: 'pve1', instance: 'lab' },
    });
    setResources([node]);
    renderSurface();
    const { onShowGuests } = mockNodesTableProps.mock.lastCall![0];
    const revealFrame = vi.spyOn(window, 'requestAnimationFrame');

    onShowGuests(node);
    expect(mockHandleNodeSelect).toHaveBeenLastCalledWith('node|lab|pve1', 'pve');
    expect(revealFrame).toHaveBeenCalledTimes(1);
    revealFrame.mockClear();
    mockSelectedNode.mockReturnValue('node|lab|pve1');
    onShowGuests(node);
    expect(mockHandleNodeSelect).toHaveBeenLastCalledWith(null, null);
    expect(revealFrame).not.toHaveBeenCalled();
    mockSelectedNode.mockReturnValue('node|lab|other');
    onShowGuests(node);
    expect(mockHandleNodeSelect).toHaveBeenLastCalledWith('node|lab|pve1', 'pve');
    expect(revealFrame).toHaveBeenCalledTimes(1);
    revealFrame.mockRestore();
  });

  it('passes committed workload search terms to the node table', () => {
    mockWorkloadSearch.mockReturnValue('reporting-api-01, wireguard-edge-01');
    setResources([
      makeResource({
        id: 'agent:pve1',
        type: 'agent',
        proxmox: { nodeName: 'pve1', clusterName: 'production' },
      }),
      makeResource({
        id: 'agent:pve2',
        type: 'agent',
        proxmox: { nodeName: 'pve2', clusterName: 'production' },
      }),
      makeResource({
        id: 'lxc:108',
        type: 'system-container',
        name: 'reporting-api-01',
        proxmox: { nodeName: 'pve1', vmid: 108 },
      }),
      makeResource({
        id: 'lxc:111',
        type: 'system-container',
        name: 'wireguard-edge-01',
        proxmox: { nodeName: 'pve2', vmid: 111 },
      }),
    ]);

    renderSurface();

    expect(screen.getByTestId('nodes-table')).toHaveAttribute('data-rows', '2');
    expect(screen.getByTestId('nodes-table')).toHaveAttribute(
      'data-search',
      'reporting-api-01, wireguard-edge-01',
    );
    expect(mockNodesTableProps).toHaveBeenCalledWith(
      expect.objectContaining({
        nodes: expect.arrayContaining([expect.any(Object)]),
        search: mockWorkloadSearch,
      }),
    );
  });

  it('shows the nodes that hold matching guests when the search reads a guest field', () => {
    const guest = (vmid: number, node: string, tags: string[], cpu: number) => ({
      id: `lab-${node}-${vmid}`,
      vmid,
      name: `guest-${vmid}`,
      type: 'qemu',
      status: 'running',
      instance: 'lab',
      node,
      tags,
      cpu,
    });
    mockWorkloadsReady.mockReturnValue(true);
    mockGuests.value = [guest(100, 'pve1', ['web'], 0.9), guest(101, 'pve2', ['db'], 0.1)];
    setResources(
      ['pve1', 'pve2'].map((nodeName) =>
        makeResource({
          id: `agent:${nodeName}`,
          name: nodeName,
          type: 'agent',
          proxmox: { nodeName, instance: 'lab' },
        }),
      ),
    );
    const nodeIdsFor = (search: string) => {
      mockWorkloadSearch.mockReturnValue(search);
      const view = renderSurface();
      const ids = mockNodesTableProps.mock.lastCall![0].fieldSearchNodeIds();
      view.unmount();
      return ids && [...ids];
    };

    expect(nodeIdsFor('tags:web')).toEqual(['agent:pve1']);
    expect(nodeIdsFor('cpu<50')).toEqual(['agent:pve2']);
    expect(nodeIdsFor('tags:none')).toEqual([]);
    expect(nodeIdsFor('pve1')).toBeNull();
    mockGuests.value = [{ id: 'vm-1' }];
  });

  it('does not call a retained version from a stopped Proxmox agent currently running', () => {
    mockVersionInfo.mockReturnValue({
      version: 'v6.0.0-rc.6',
      agentUpdateTargetVersion: 'v6.0.0-rc.6',
    });
    setResources([
      makeResource({
        id: 'agent:old-pi-agent',
        name: 'pi',
        displayName: 'pi',
        type: 'agent',
        status: 'online',
        proxmox: { nodeName: 'pi', clusterName: 'homelab' },
        agent: {
          agentId: 'old-pi-agent',
          agentVersion: 'v6.0.0-rc.5',
          stale: true,
          lastReportAt: '2026-08-08T23:05:41Z',
        },
      }),
    ]);

    renderSurface();

    expect(screen.getByTestId('nodes-table')).toHaveAttribute('data-rows', '1');
    expect(screen.queryByTestId('platform-outdated-agent-notice')).not.toBeInTheDocument();
  });

  it('shows the outdated sensor setup notice on Overview without hydrating disks', () => {
    const node = makeResource({
      id: 'agent:pve3',
      name: 'pve3',
      displayName: 'pve3',
      type: 'agent',
      proxmox: {
        nodeName: 'pve3',
        temperatureDetails: { available: true, legacySensorsFormat: true },
        sensorSetupOutdated: true,
      },
    });
    // Like production, the Overview query returns nodes and guests only: the
    // verdict has to arrive on the node, because no physical_disk rows do.
    mockUseUnifiedResources.mockImplementation((options: { cacheKey?: string }) => ({
      resources: () => (options.cacheKey === 'proxmox-overview' ? [node] : []),
      loading: () => false,
      error: () => null,
      refetch: vi.fn(),
    }));

    renderSurface();

    const overviewOptions = mockUseUnifiedResources.mock.calls
      .map(([options]) => options as { cacheKey?: string; query?: string })
      .find((options) => options.cacheKey === 'proxmox-overview');
    expect(overviewOptions?.query).toBeDefined();
    expect(overviewOptions?.query).not.toContain('physical_disk');
    expect(screen.getByTestId('platform-section-tabs')).toHaveAttribute('data-active', 'overview');
    expect(screen.getByTestId('platform-outdated-sensor-setup-notice')).toHaveTextContent(
      'pve3 cannot read SATA/SAS disk temperatures.',
    );
    expect(screen.getByRole('link', { name: 'Open Infrastructure settings' })).toHaveAttribute(
      'href',
      '/settings/infrastructure',
    );
  });

  it('folds estate topology into the existing nodes table header contract', () => {
    setResources([
      makeResource({
        id: 'agent:pve-1',
        type: 'agent',
        proxmox: { nodeName: 'pve-1', clusterName: 'homelab' },
      }),
      makeResource({
        id: 'vm-100',
        type: 'vm',
        status: 'running',
        proxmox: { nodeName: 'pve-1', vmid: 100 },
      }),
      makeResource({
        id: 'vm-101',
        type: 'vm',
        status: 'degraded',
        proxmox: { nodeName: 'pve-1', vmid: 101 },
      }),
      makeResource({
        id: 'vm-102',
        type: 'vm',
        status: 'stopped',
        proxmox: { nodeName: 'pve-1', vmid: 102 },
      }),
    ]);
    renderSurface();

    expect(mockNodesTableProps).toHaveBeenLastCalledWith(
      expect.objectContaining({
        topology: { clusters: 1, nodes: 1, standalone: 0 },
      }),
    );
  });

  it('shares workload search with the node inventory', () => {
    mockWorkloadSearch.mockReturnValue('pve-1');
    setResources([
      makeResource({
        id: 'agent:pve-1',
        type: 'agent',
        proxmox: { nodeName: 'pve-1', clusterName: 'homelab' },
      }),
    ]);

    renderSurface();

    expect(mockNodesTableProps).toHaveBeenLastCalledWith(
      expect.objectContaining({ search: mockWorkloadSearch }),
    );
  });

  it('hydrates only the active source-scoped resource family', () => {
    setResources([
      makeResource({
        id: 'agent:pve-1',
        type: 'agent',
        proxmox: { nodeName: 'pve-1', clusterName: 'homelab' },
      }),
    ]);

    renderSurface();

    const options = mockUseUnifiedResources.mock.calls.map(
      ([value]) =>
        value as {
          query: string;
          cacheKey: string;
          enabled?: () => boolean;
        },
    );
    expect(options.map((value) => value.cacheKey)).toEqual([
      'proxmox-tab-evidence',
      'proxmox-overview',
      'proxmox-storage-shell',
      'proxmox-replication-shell',
      'proxmox-backups-shell',
      'proxmox-ceph',
      'proxmox-mail',
    ]);
    expect(options.map((value) => value.query)).toEqual([
      'type=pmg&source=proxmox,pbs,pmg,agent',
      'type=agent,vm,system-container,oci-container&source=proxmox',
      'type=agent,pbs,storage,physical_disk,ceph&source=proxmox,pbs,agent',
      'type=agent&source=proxmox',
      'type=pbs,agent&source=pbs',
      'type=ceph&source=proxmox',
      'type=pmg&source=pmg',
    ]);
    expect(options[0].enabled).toBeUndefined();
    expect(options[1].enabled?.()).toBe(true);
    expect(options.slice(2).every((value) => value.enabled?.() === false)).toBe(true);
  });

  it('reuses guests and hydrates standalone PBS telemetry without duplicate candidates', () => {
    mockPathname.mockReturnValue('/proxmox/backups');
    const guest = makeResource({
      id: 'vm-100',
      type: 'vm',
      proxmox: { vmid: 100 },
      agent: { agentId: 'guest-agent', hostname: 'pbs-vm' },
    });
    const agent = makeResource({
      id: 'pbs-agent',
      type: 'agent',
      platformType: 'proxmox-pbs',
      sources: ['pbs', 'agent'],
      metricsTarget: { resourceType: 'agent', resourceId: 'pbs-agent' },
    });
    const server = makeResource({
      id: 'pbs-1',
      type: 'pbs',
      platformType: 'proxmox-pbs',
      sources: ['pbs'],
    });
    mockUseUnifiedResources.mockImplementation((options: { cacheKey: string }) => ({
      resources: () => {
        if (options.cacheKey === 'proxmox-overview') return [guest, agent];
        if (options.cacheKey === 'proxmox-backups-shell') return [server, agent];
        return [];
      },
      loading: () => false,
      error: () => null,
      refetch: vi.fn(),
    }));

    renderSurface();

    const options = mockUseUnifiedResources.mock.calls.map(
      ([value]) => value as { cacheKey: string; query: string; enabled?: () => boolean },
    );
    expect(options.map((value) => value.enabled?.() ?? true)).toEqual([
      true,
      true,
      false,
      false,
      true,
      false,
      false,
    ]);
    expect(options[4]).toMatchObject({
      cacheKey: 'proxmox-backups-shell',
      query: 'type=pbs,agent&source=pbs',
    });
    expect(mockBackupsTableProps).toHaveBeenCalledWith(
      expect.objectContaining({ workloads: [guest], servers: [guest, agent, server] }),
    );
  });

  it('waits for the guest list before judging backups when the backup servers arrive first', () => {
    mockPathname.mockReturnValue('/proxmox/backups');
    const guest = makeResource({ id: 'vm-100', type: 'vm', proxmox: { vmid: 100 } });
    const server = makeResource({
      id: 'pbs-1',
      type: 'pbs',
      platformType: 'proxmox-pbs',
      sources: ['pbs'],
    });
    const [guestsRead, setGuestsRead] = createSignal(false);
    mockUseUnifiedResources.mockImplementation(({ cacheKey }: { cacheKey: string }) =>
      cacheKey === 'proxmox-overview'
        ? {
            resources: () => (guestsRead() ? [guest] : []),
            hasSnapshot: guestsRead,
            loading: () => !guestsRead(),
            error: () => undefined,
            refetch: vi.fn(),
          }
        : {
            resources: () => (cacheKey === 'proxmox-backups-shell' ? [server] : []),
            hasSnapshot: () => true,
            loading: () => false,
            error: () => undefined,
            refetch: vi.fn(),
          },
    );
    renderSurface();

    // Without the guests every listed backup would read as unmatched.
    expect(screen.getByTestId('platform-table-loading-state')).toBeInTheDocument();
    expect(screen.queryByTestId('backups-table')).not.toBeInTheDocument();

    setGuestsRead(true);
    expect(screen.getByTestId('backups-table')).toBeInTheDocument();
    expect(mockBackupsTableProps.mock.lastCall?.[0].workloads).toEqual([guest]);
  });

  it.each(['workloads', 'servers'] as const)(
    'keeps the readable Backups snapshot mounted when the %s read fails',
    (scope) => {
      mockPathname.mockReturnValue('/proxmox/backups');
      const guest = makeResource({ id: 'vm-100', type: 'vm', proxmox: { vmid: 100 } });
      const server = makeResource({
        id: 'pbs-1',
        type: 'pbs',
        platformType: 'proxmox-pbs',
        sources: ['pbs'],
      });
      const [workloadError, setWorkloadError] = createSignal<Error>();
      const [serverError, setServerError] = createSignal<Error>();
      const retryWorkloads = vi.fn();
      const retryServers = vi.fn();
      mockUseUnifiedResources.mockImplementation(({ cacheKey }: { cacheKey: string }) => ({
        resources: () =>
          cacheKey === 'proxmox-overview'
            ? [guest]
            : cacheKey === 'proxmox-backups-shell'
              ? [server]
              : [],
        hasSnapshot: () => true,
        loading: () => false,
        error:
          cacheKey === 'proxmox-overview'
            ? workloadError
            : cacheKey === 'proxmox-backups-shell'
              ? serverError
              : () => undefined,
        refetch: cacheKey === 'proxmox-overview' ? retryWorkloads : retryServers,
      }));
      renderSurface();
      const table = screen.getByTestId('backups-table');
      const setError = scope === 'workloads' ? setWorkloadError : setServerError;
      setError(new Error('Snapshot unavailable'));

      expect(screen.queryByTestId('platform-error-state')).not.toBeInTheDocument();
      expect(screen.getByTestId('backups-table')).toBe(table);
      const props = mockBackupsTableProps.mock.lastCall?.[0];
      expect(props.workloads).toEqual(scope === 'workloads' ? [] : [guest]);
      expect(props.servers).toEqual(scope === 'workloads' ? [server] : [guest]);
      expect(props.resourceReadIssue).toMatchObject({
        scope,
        retry: scope === 'workloads' ? retryWorkloads : retryServers,
      });

      setError(undefined);
      expect(screen.getByTestId('backups-table')).toBe(table);
      expect(props.resourceReadIssue).toBeUndefined();
      expect(props.workloads).toEqual([guest]);
      expect(props.servers).toEqual([guest, server]);
    },
  );

  it.each([
    ['workloads', 'nonempty'],
    ['workloads', 'empty'],
    ['servers', 'nonempty'],
    ['servers', 'empty'],
  ] as const)(
    'keeps Backups mounted when %s fails, the peer is empty, and retry returns %s',
    async (scope, result) => {
      mockPathname.mockReturnValue('/proxmox/backups');
      const isWorkloads = scope === 'workloads';
      const cached = makeResource({
        id: 'discarded-cache',
        type: isWorkloads ? 'vm' : 'pbs',
        platformType: isWorkloads ? 'proxmox-pve' : 'proxmox-pbs',
      });
      const [rows, setRows] = createSignal([cached]);
      const [failure, setFailure] = createSignal<Error | undefined>(new Error('Read unavailable'));
      const [peerReady, setPeerReady] = createSignal(false);
      const [peerLoading, setPeerLoading] = createSignal(true);
      const [retrying, setRetrying] = createSignal(false);
      const [backupCount, setBackupCount] = createSignal(1);
      const retry = vi.fn(async () => setRetrying(true));
      const peerRefetch = vi.fn();
      const failed = {
        resources: rows,
        hasSnapshot: () => true,
        loading: retrying,
        error: failure,
        refetch: retry,
      };
      const peer = {
        resources: () => [],
        hasSnapshot: peerReady,
        loading: peerLoading,
        error: () => undefined,
        refetch: peerRefetch,
      };
      mockUseUnifiedResources.mockImplementation(({ cacheKey }: { cacheKey: string }) => {
        if (cacheKey === 'proxmox-overview') return isWorkloads ? failed : peer;
        if (cacheKey === 'proxmox-backups-shell') return isWorkloads ? peer : failed;
        return { ...peer, facets: () => ({ incidentCount: 0, byType: { pbs: backupCount() } }) };
      });

      renderSurface();
      expect(screen.getByTestId('platform-table-loading-state')).toBeInTheDocument();
      expect(screen.queryByTestId('backups-table')).not.toBeInTheDocument();

      // A read can be idle before it has ever returned, e.g. when enabling a tab.
      setPeerLoading(false);
      expect(screen.getByTestId('platform-error-state')).toBeInTheDocument();
      expect(screen.queryByTestId('backups-table')).not.toBeInTheDocument();

      setPeerReady(true);
      const table = screen.getByTestId('backups-table');
      expect(screen.queryByTestId('platform-error-state')).not.toBeInTheDocument();
      const props = mockBackupsTableProps.mock.lastCall?.[0];
      expect(props.workloads).toEqual([]);
      expect(props.servers).toEqual([]);
      expect(props.resourceReadIssue.scope).toBe(scope);

      await props.resourceReadIssue.retry();
      expect(retry).toHaveBeenCalledTimes(1);
      expect(peerRefetch).not.toHaveBeenCalled();
      expect(props.resourceReadIssue.loading()).toBe(true);
      expect(screen.getByTestId('backups-table')).toBe(table);
      expect(props.servers).toEqual([]);

      const fresh = { ...cached, id: 'fresh-resource' };
      const rowsAfterRetry = result === 'empty' ? [] : [fresh];
      batch(() => {
        setRows(rowsAfterRetry);
        setFailure(undefined);
      });
      setRetrying(false);
      expect(screen.getByTestId('backups-table')).toBe(table);
      expect(props.resourceReadIssue).toBeUndefined();
      expect(props.workloads).toEqual(isWorkloads ? rowsAfterRetry : []);
      expect(props.servers).toEqual(rowsAfterRetry);
      expect(peerRefetch).not.toHaveBeenCalled();

      if (result === 'empty') {
        setBackupCount(0);
        expect(screen.getByTestId('platform-section-tabs')).toHaveAttribute(
          'data-active',
          'overview',
        );
        expect(screen.queryByTestId('backups-table')).not.toBeInTheDocument();
        setBackupCount(1);
        expect(screen.getByTestId('platform-table-empty-state')).toBeInTheDocument();
        expect(screen.queryByTestId('backups-table')).not.toBeInTheDocument();
      }
    },
  );

  it.each([401, 403, 'both failures', 'organization change'] as const)(
    'discards partial Backups eligibility after %s',
    (reason) => {
      mockPathname.mockReturnValue('/proxmox/backups');
      const [workloadError, setWorkloadError] = createSignal<unknown>(new Error('Unavailable'));
      const [serverError, setServerError] = createSignal<unknown>();
      mockUseUnifiedResources.mockImplementation(({ cacheKey }: { cacheKey: string }) => ({
        resources: () => [],
        facets: () => ({ incidentCount: 0, byType: { pbs: 1 } }),
        hasSnapshot: () => true,
        loading: () => false,
        error:
          cacheKey === 'proxmox-overview'
            ? workloadError
            : cacheKey === 'proxmox-backups-shell'
              ? serverError
              : () => undefined,
        refetch: vi.fn(),
      }));

      renderSurface();
      expect(screen.getByTestId('backups-table')).toBeInTheDocument();

      if (reason === 'organization change') {
        setWorkloadError(undefined);
        expect(screen.getByTestId('backups-table')).toBeInTheDocument();
        eventBus.emit('org_switched', 'fixture-other-org');
      } else {
        if (reason === 'both failures') setServerError(new Error('Unavailable'));
        else setWorkloadError(Object.assign(new Error('Read denied'), { status: reason }));
        expect(screen.getByTestId('platform-error-state')).toBeInTheDocument();
        expect(screen.queryByTestId('backups-table')).not.toBeInTheDocument();
        batch(() => {
          setWorkloadError(undefined);
          setServerError(undefined);
        });
      }

      expect(screen.getByTestId('platform-table-empty-state')).toBeInTheDocument();
      expect(screen.queryByTestId('backups-table')).not.toBeInTheDocument();
    },
  );

  it.each([401, 403])(
    'does not open an empty Backups model after a resource access failure (%s)',
    (status) => {
      mockPathname.mockReturnValue('/proxmox/backups');
      mockUseUnifiedResources.mockImplementation(({ cacheKey }: { cacheKey: string }) => ({
        resources: () => [],
        facets: () => ({ incidentCount: 0, byType: { pbs: 1 } }),
        hasSnapshot: () => cacheKey !== 'proxmox-overview',
        loading: () => false,
        error: () =>
          cacheKey === 'proxmox-overview'
            ? Object.assign(new Error('Read denied'), { status })
            : null,
        refetch: vi.fn(),
      }));

      renderSurface();
      expect(screen.getByTestId('platform-error-state')).toBeInTheDocument();
      expect(screen.queryByTestId('backups-table')).not.toBeInTheDocument();
    },
  );

  it.each([true, false])(
    'keeps the ordinary empty state for two readable empty snapshots (Backups tab visible: %s)',
    (backupsTabVisible) => {
      mockPathname.mockReturnValue('/proxmox/backups');
      mockUseUnifiedResources.mockReturnValue({
        resources: () => [],
        facets: () => ({ incidentCount: 0, byType: { pbs: Number(backupsTabVisible) } }),
        hasSnapshot: () => true,
        loading: () => false,
        error: () => null,
        refetch: vi.fn(),
      });

      renderSurface();
      expect(screen.getByTestId('platform-section-tabs')).toHaveAttribute(
        'data-active',
        backupsTabVisible ? 'backups' : 'overview',
      );
      expect(screen.getByTestId('platform-table-empty-state')).toBeInTheDocument();
      expect(screen.queryByTestId('backups-table')).not.toBeInTheDocument();
    },
  );

  it('does not open Backups using only cached rows from failed resource reads', () => {
    mockPathname.mockReturnValue('/proxmox/backups');
    const guest = makeResource({ id: 'cached-vm', type: 'vm', proxmox: { vmid: 100 } });
    mockUseUnifiedResources.mockReturnValue({
      resources: () => [guest],
      hasSnapshot: () => true,
      loading: () => false,
      error: () => new Error('Snapshot unavailable'),
      refetch: vi.fn(),
    });

    renderSurface();

    expect(screen.getByTestId('platform-error-state')).toBeInTheDocument();
    expect(screen.queryByTestId('backups-table')).not.toBeInTheDocument();
  });

  it('hands the backups table a live alert lookup for datastore fill forecasts', () => {
    mockPathname.mockReturnValue('/proxmox/backups');
    const forecast = { id: 'a1', resourceId: 'pbs-main-store', level: 'warning' };
    mockActiveAlerts.a1 = forecast;
    mockActiveAlerts.a2 = { id: 'a2', resourceId: 'pbs-other-store', level: 'warning' };
    // The Backups tab mounts only once a PBS server is in the estate.
    const server = makeResource({
      id: 'pbs-1',
      type: 'pbs',
      platformType: 'proxmox-pbs',
      sources: ['pbs'],
    });
    mockUseUnifiedResources.mockImplementation((options: { cacheKey: string }) => ({
      resources: () => (options.cacheKey === 'proxmox-backups-shell' ? [server] : []),
      loading: () => false,
      error: () => null,
      refetch: vi.fn(),
    }));
    try {
      renderSurface();
      const props = mockBackupsTableProps.mock.calls.at(-1)?.[0] as {
        datastoreAlerts?: (ids: string[]) => unknown[];
      };
      expect(props.datastoreAlerts?.(['pbs-main-store'])).toEqual([forecast]);
    } finally {
      delete mockActiveAlerts.a1;
      delete mockActiveAlerts.a2;
    }
  });

  it('renders the one workload toolbar above the guests table once workload state is ready', () => {
    setResources([makeResource({ id: 'vm-1', type: 'vm' })]);

    renderSurface();
    expect(screen.queryByTestId('workloads-filter')).not.toBeInTheDocument();
    cleanup();

    mockWorkloadsReady.mockReturnValue(true);
    renderSurface();
    expect(screen.getAllByTestId('workloads-filter')).toHaveLength(1);
    expect(
      screen
        .getByTestId('workloads-filter')
        .compareDocumentPosition(screen.getByTestId('workloads-surface')) &
        Node.DOCUMENT_POSITION_FOLLOWING,
    ).toBeTruthy();
  });

  it('hands the guests table only its page-owned state and presentation props', () => {
    setResources([makeResource({ id: 'vm-1', type: 'vm' })]);
    renderSurface();

    const props = mockWorkloadsSurfaceProps.mock.lastCall?.[0] as Record<string, unknown>;
    expect(Object.keys(props).sort()).toEqual([
      'emptyStateDescription',
      'emptyStateTitle',
      'forcedPlatform',
      'state',
      'tableTitle',
    ]);
    expect(props.state).toBe(mockWorkloadsStateRef.current);
    const options = mockWorkloadsOptions.mock.lastCall?.[0] as { forcedPlatform?: string };
    expect(props.forcedPlatform).toBe(options.forcedPlatform);
    expect(options).toEqual(
      expect.objectContaining({
        excludedWorkloadTypes: ['app-container'],
        showNestedExcludedWorkloads: true,
      }),
    );
  });

  it('keeps Patrol coverage off the Proxmox overview', () => {
    setResources([
      makeResource({
        id: 'agent:pve-1',
        type: 'agent',
        proxmox: { nodeName: 'pve-1', clusterName: 'homelab' },
      }),
    ]);

    renderSurface();

    expect(screen.getByTestId('nodes-table')).toHaveAttribute('data-rows', '1');
    expect(screen.queryByRole('list', { name: 'Proxmox Patrol coverage' })).not.toBeInTheDocument();
    expect(screen.queryByText('Protection current')).not.toBeInTheDocument();
    expect(
      screen.queryByRole('list', { name: 'Patrol protection posture' }),
    ).not.toBeInTheDocument();
  });

  it('does not crash while Proxmox resources hydrate', () => {
    setResourcesSnapshot(undefined, true);

    renderSurface();

    expect(screen.getByTestId('platform-table-loading-state')).toBeInTheDocument();
    expect(screen.queryByRole('list', { name: 'Proxmox Patrol coverage' })).not.toBeInTheDocument();
  });

  it('does not advertise optional sections before resource counts arrive', () => {
    setResourcesSnapshot(undefined, true);

    renderSurface();

    expect(screen.getByTestId('platform-section-tabs')).toHaveAttribute(
      'data-tabs',
      'overview,updates',
    );
    expect(screen.getByTestId('platform-table-loading-state')).toBeInTheDocument();
  });

  it('points to the other tabs when only a Backup Server is connected', () => {
    mockUseUnifiedResources.mockReturnValue({
      resources: () => [],
      facets: () => ({ byType: { pbs: 1, storage: 3 } }),
      loading: () => false,
      error: () => null,
      refetch: vi.fn(),
    });

    renderSurface();

    expect(screen.getByTestId('platform-table-empty-state')).toHaveTextContent(
      'No Proxmox VE nodes or guests. What Pulse reads from your other Proxmox systems is under Storage and Backups.',
    );
  });

  it('hydrates a direct link while counts are unknown, then gates it on actual capabilities', async () => {
    mockPathname.mockReturnValue('/proxmox/mail');
    const [facets, setFacets] = createSignal<UnifiedResourceFacets | null>(null);
    const refetch = vi.fn(async () => []);
    mockUseUnifiedResources.mockReturnValue({
      resources: () => [],
      // Estate-wide counts include unrelated providers and must not unlock tabs.
      aggregations: () => ({ total: 5, byType: { storage: 1, vm: 1, ceph: 1, pmg: 1 } }),
      facets,
      loading: () => false,
      error: () => null,
      refetch,
    });

    renderSurface();

    const tabs = screen.getByTestId('platform-section-tabs');
    expect(tabs).toHaveAttribute('data-tabs', 'overview,updates');
    expect(tabs).toHaveAttribute('data-active', 'mail');
    const options = mockUseUnifiedResources.mock.calls.map(
      ([value]) => value as { cacheKey: string; enabled: () => boolean },
    );
    expect(options.find((option) => option.cacheKey === 'proxmox-mail')?.enabled()).toBe(true);
    await waitFor(() => expect(refetch).toHaveBeenCalledTimes(1));

    setFacets({ incidentCount: 0, byType: { pbs: 1, pmg: 1 } });
    await waitFor(() => {
      expect(tabs).toHaveAttribute('data-tabs', 'overview,updates,backups,mail');
      expect(tabs).toHaveAttribute('data-active', 'mail');
    });

    setFacets({ incidentCount: 0, byType: { pbs: 1 } });
    await waitFor(() => {
      expect(tabs).toHaveAttribute('data-tabs', 'overview,updates,backups');
      expect(tabs).toHaveAttribute('data-active', 'overview');
    });
  });

  it('re-reads replication jobs in the background and keeps the tab through a failed read', async () => {
    vi.useFakeTimers({ toFake: ['setInterval', 'clearInterval'] });
    mockPathname.mockReturnValue('/proxmox/replication');
    const node = makeResource({ id: 'node:pve1', type: 'agent', name: 'pve1' });
    mockUseUnifiedResources.mockReturnValue({
      resources: () => [node],
      facets: () => ({ incidentCount: 0, byType: {} }),
      loading: () => false,
      error: () => null,
      refetch: vi.fn(async () => []),
    });
    let resolveFirstRead: (jobs: unknown[]) => void = () => undefined;
    mockFetchReplicationJobs.mockReset();
    mockFetchReplicationJobs.mockReturnValueOnce(
      new Promise<unknown[]>((resolve) => {
        resolveFirstRead = resolve;
      }),
    );

    try {
      renderSurface();
      const tabs = screen.getByTestId('platform-section-tabs');
      // Counts are known but the first read is pending: a direct link stays put.
      expect(tabs).toHaveAttribute('data-active', 'replication');
      expect(screen.getByTestId('replication-table')).toHaveAttribute('data-jobs', 'loading');
      expect(screen.getByTestId('replication-table')).toHaveAttribute('data-nodes', '1');

      resolveFirstRead([{ id: 'job-1' }]);
      await waitFor(() =>
        expect(screen.getByTestId('replication-table')).toHaveAttribute('data-jobs', '1'),
      );
      expect(tabs).toHaveAttribute('data-tabs', 'overview,updates,replication');

      // The table's ages move on the shared clock, so its jobs are re-read in
      // the background rather than aging a snapshot taken at mount.
      mockFetchReplicationJobs.mockResolvedValueOnce([{ id: 'job-1' }, { id: 'job-2' }]);
      vi.advanceTimersByTime(30_000);
      await waitFor(() =>
        expect(screen.getByTestId('replication-table')).toHaveAttribute('data-jobs', '2'),
      );

      // A failed read reports the error but keeps the tab and the user on it.
      mockFetchReplicationJobs.mockRejectedValueOnce(new ReplicationInventoryFormatError());
      vi.advanceTimersByTime(30_000);
      await waitFor(() =>
        expect(screen.getByTestId('replication-table')).toHaveAttribute('data-error', 'yes'),
      );
      expect(tabs).toHaveAttribute('data-tabs', 'overview,updates,replication');
      expect(tabs).toHaveAttribute('data-active', 'replication');

      mockFetchReplicationJobs.mockResolvedValueOnce([{ id: 'job-1' }]);
      vi.advanceTimersByTime(30_000);
      await waitFor(() =>
        expect(screen.getByTestId('replication-table')).toHaveAttribute('data-error', 'no'),
      );
      expect(screen.getByTestId('replication-table')).toHaveAttribute('data-jobs', '1');
      expect(mockFetchReplicationJobs).toHaveBeenCalledTimes(4);
    } finally {
      vi.useRealTimers();
      mockFetchReplicationJobs.mockReset();
      mockFetchReplicationJobs.mockImplementation(() => Promise.resolve([]));
    }
  });

  it('holds a direct replication link on a failed first read and recovers on retry', async () => {
    mockPathname.mockReturnValue('/proxmox/replication');
    const node = makeResource({ id: 'node:pve1', type: 'agent', name: 'pve1' });
    mockUseUnifiedResources.mockReturnValue({
      resources: () => [node],
      facets: () => ({ incidentCount: 0, byType: {} }),
      loading: () => false,
      error: () => null,
      refetch: vi.fn(async () => []),
    });
    mockFetchReplicationJobs.mockReset();
    mockFetchReplicationJobs.mockRejectedValueOnce(new ReplicationInventoryFormatError());
    mockFetchReplicationJobs.mockResolvedValueOnce([{ id: 'job-1' }]);

    try {
      renderSurface();
      const tabs = screen.getByTestId('platform-section-tabs');
      // A failed read says nothing about whether replication exists, so the
      // link keeps its error and Retry instead of falling back to Overview.
      await waitFor(() =>
        expect(screen.getByTestId('replication-table')).toHaveAttribute('data-error', 'yes'),
      );
      expect(tabs).toHaveAttribute('data-active', 'replication');
      expect(tabs).toHaveAttribute('data-tabs', 'overview,updates');

      fireEvent.click(screen.getByRole('button', { name: 'Retry replication' }));
      await waitFor(() =>
        expect(screen.getByTestId('replication-table')).toHaveAttribute('data-jobs', '1'),
      );
      expect(screen.getByTestId('replication-table')).toHaveAttribute('data-error', 'no');
      expect(tabs).toHaveAttribute('data-tabs', 'overview,updates,replication');
      expect(tabs).toHaveAttribute('data-active', 'replication');
    } finally {
      mockFetchReplicationJobs.mockReset();
      mockFetchReplicationJobs.mockImplementation(() => Promise.resolve([]));
    }
  });

  it('keeps an empty replication answer through a failed poll instead of reopening the route', async () => {
    vi.useFakeTimers({ toFake: ['setInterval', 'clearInterval'] });
    mockPathname.mockReturnValue('/proxmox/replication');
    const node = makeResource({ id: 'node:pve1', type: 'agent', name: 'pve1' });
    mockUseUnifiedResources.mockReturnValue({
      resources: () => [node],
      facets: () => ({ incidentCount: 0, byType: {} }),
      loading: () => false,
      error: () => null,
      refetch: vi.fn(async () => []),
    });
    mockFetchReplicationJobs.mockReset();
    mockFetchReplicationJobs.mockResolvedValueOnce([]);
    mockFetchReplicationJobs.mockRejectedValueOnce(new Error('replication read failed'));
    mockFetchReplicationJobs.mockResolvedValueOnce([]);

    try {
      renderSurface();
      const tabs = screen.getByTestId('platform-section-tabs');
      // An empty answer means no replication: the link falls back to Overview.
      await waitFor(() => expect(tabs).toHaveAttribute('data-active', 'overview'));

      vi.advanceTimersByTime(30_000);
      await waitFor(() => expect(mockFetchReplicationJobs).toHaveBeenCalledTimes(2));
      await Promise.resolve();
      expect(tabs).toHaveAttribute('data-active', 'overview');
      expect(screen.queryByTestId('replication-table')).not.toBeInTheDocument();

      vi.advanceTimersByTime(30_000);
      await waitFor(() => expect(mockFetchReplicationJobs).toHaveBeenCalledTimes(3));
      expect(tabs).toHaveAttribute('data-active', 'overview');
    } finally {
      vi.useRealTimers();
      mockFetchReplicationJobs.mockReset();
      mockFetchReplicationJobs.mockImplementation(() => Promise.resolve([]));
    }
  });

  it('holds a direct replication link on an access denial that withdraws loaded jobs', async () => {
    vi.useFakeTimers({ toFake: ['setInterval', 'clearInterval'] });
    mockPathname.mockReturnValue('/proxmox/replication');
    const node = makeResource({ id: 'node:pve1', type: 'agent', name: 'pve1' });
    mockUseUnifiedResources.mockReturnValue({
      resources: () => [node],
      facets: () => ({ incidentCount: 0, byType: {} }),
      loading: () => false,
      error: () => null,
      refetch: vi.fn(async () => []),
    });
    mockFetchReplicationJobs.mockReset();
    mockFetchReplicationJobs.mockResolvedValueOnce([{ id: 'job-1' }]);
    mockFetchReplicationJobs.mockRejectedValueOnce(
      Object.assign(new Error('Insufficient permissions'), { status: 403 }),
    );

    try {
      renderSurface();
      const tabs = screen.getByTestId('platform-section-tabs');
      await waitFor(() =>
        expect(screen.getByTestId('replication-table')).toHaveAttribute('data-jobs', '1'),
      );

      vi.advanceTimersByTime(30_000);
      await waitFor(() =>
        expect(screen.getByTestId('replication-table')).toHaveAttribute('data-error', 'yes'),
      );
      // The denied jobs are withdrawn, so the tab goes; the link shows why.
      expect(tabs).toHaveAttribute('data-tabs', 'overview,updates');
      expect(tabs).toHaveAttribute('data-active', 'replication');
    } finally {
      vi.useRealTimers();
      mockFetchReplicationJobs.mockReset();
      mockFetchReplicationJobs.mockImplementation(() => Promise.resolve([]));
    }
  });

  it('cancels an in-flight replication read when the page unmounts', async () => {
    mockPathname.mockReturnValue('/proxmox/replication');
    setResources([makeResource({ id: 'node:pve1', type: 'agent', name: 'pve1' })]);
    mockFetchReplicationJobs.mockReset();
    mockFetchReplicationJobs.mockReturnValueOnce(new Promise<unknown[]>(() => undefined));

    try {
      const view = renderSurface();
      expect(mockFetchReplicationJobs).toHaveBeenCalledTimes(1);
      const signal = mockFetchReplicationJobs.mock.calls[0][0];
      expect(signal).toBeInstanceOf(AbortSignal);
      expect(signal?.aborted).toBe(false);

      view.unmount();
      expect(signal?.aborted).toBe(true);
    } finally {
      mockFetchReplicationJobs.mockReset();
      mockFetchReplicationJobs.mockImplementation(() => Promise.resolve([]));
    }
  });

  it('does not surface stale-agent notices for development builds without an agent target', () => {
    mockVersionInfo.mockReturnValue({
      version: '6.0.0-rc.6+git.172.g2c360f779.dirty',
      isDevelopment: true,
    });
    setResources([
      makeResource({
        id: 'agent:delly',
        name: 'delly',
        displayName: 'delly',
        type: 'agent',
        proxmox: { nodeName: 'delly', clusterName: 'homelab' },
        agent: { agentId: 'agent-delly', agentVersion: 'v5.1.34' },
      }),
    ]);

    renderSurface();

    expect(screen.queryByTestId('platform-outdated-agent-notice')).not.toBeInTheDocument();
  });
});
