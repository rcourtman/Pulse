import { cleanup, render, screen } from '@solidjs/testing-library';
import { createSignal } from 'solid-js';
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest';
import type { Resource } from '@/types/resource';
import { TrueNASPageSurface } from '../TrueNASPageSurface';

const mockUseUnifiedResources = vi.fn();
const mockUseRecoveryPoints = vi.fn();
const mockPathname = vi.hoisted(() => vi.fn(() => '/truenas/overview'));
const mockVersionInfo = vi.hoisted(() => vi.fn());
const mockSearchParams = vi.hoisted(() => ({ value: {} as Record<string, string> }));
const mockSetSearchParams = vi.hoisted(() => vi.fn());

const makeResource = (resource: Partial<Resource> & Pick<Resource, 'id' | 'type'>): Resource =>
  ({
    name: resource.id,
    displayName: resource.id,
    platformId: 'truenas-1',
    platformType: 'truenas',
    sourceType: 'agent',
    sources: ['agent', 'truenas'],
    status: 'online',
    lastSeen: 1_700_000_000_000,
    ...resource,
  }) as Resource;

const recoveryQueries = () =>
  mockUseRecoveryPoints.mock.calls.map(([query]) => (query as () => unknown)()).filter(Boolean);

const setResources = (resources: Resource[]) => {
  mockUseUnifiedResources.mockReturnValue({
    resources: () => resources,
    loading: () => false,
    error: () => null,
    refetch: vi.fn(),
  });
};

vi.mock('@/hooks/useUnifiedResources', () => ({
  useUnifiedResources: (...args: unknown[]) => mockUseUnifiedResources(...args),
}));

vi.mock('@/hooks/useRecoveryPoints', () => ({
  useRecoveryPoints: (...args: unknown[]) => mockUseRecoveryPoints(...args),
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
    A: (props: { href: string; children: import('solid-js').JSX.Element }) => (
      <a href={props.href}>{props.children}</a>
    ),
    useLocation: () => ({ pathname: mockPathname() }),
    useSearchParams: () => [mockSearchParams.value, mockSetSearchParams],
  };
});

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
  PlatformTableEmptyState: () => <div data-testid="platform-table-empty-state" />,
  PlatformTableLoadingState: () => <div data-testid="platform-table-loading-state" />,
}));

vi.mock('../TrueNASAlertsTable', () => ({
  TrueNASAlertsTable: (props: { incidents: unknown[] }) => (
    <div data-testid="alerts-table" data-rows={props.incidents.length} />
  ),
}));

vi.mock('../TrueNASAppsTable', () => ({
  TrueNASAppsTable: (props: { apps: Resource[]; emptyTitle: string }) => (
    <div data-testid="apps-table" data-rows={props.apps.length} data-empty={props.emptyTitle} />
  ),
}));

vi.mock('../TrueNASNetworkSharesTable', () => ({
  TrueNASNetworkSharesTable: (props: { shares: Resource[] }) => (
    <div data-testid="shares-table" data-rows={props.shares.length} />
  ),
}));

vi.mock('../TrueNASProtectionTable', () => ({
  TrueNASProtectionTable: (props: { points: unknown[]; systems?: Resource[] }) => (
    <div
      data-testid="protection-table"
      data-rows={props.points.length}
      data-systems={props.systems?.length ?? 0}
    />
  ),
}));

vi.mock('../TrueNASServicesTable', () => ({
  TrueNASServicesTable: (props: { services: unknown[] }) => (
    <div data-testid="services-table" data-rows={props.services.length} />
  ),
}));

vi.mock('../TrueNASStorageTopologyTable', () => ({
  TrueNASStorageTopologyTable: (props: {
    resources: Resource[];
    kindFilter: string;
    onKindFilterChange: (value: string) => void;
    search?: () => string;
    onSearchChange?: (value: string) => void;
  }) => (
    <div
      data-testid="storage-table"
      data-rows={props.resources.length}
      data-kind-filter={props.kindFilter}
      data-search={props.search?.() ?? ''}
    >
      <button type="button" onClick={() => props.onKindFilterChange('disks')}>
        Show physical disks
      </button>
      <button type="button" onClick={() => props.onSearchChange?.('')}>
        Clear search
      </button>
    </div>
  ),
}));

vi.mock('../TrueNASSystemsTable', () => ({
  TrueNASSystemsTable: (props: { systems: Resource[] }) => (
    <div data-testid="systems-table" data-rows={props.systems.length} />
  ),
}));

vi.mock('../TrueNASVirtualMachinesTable', () => ({
  TrueNASVirtualMachinesTable: (props: { vms: Resource[] }) => (
    <div data-testid="vms-table" data-rows={props.vms.length} />
  ),
}));

describe('TrueNASPageSurface contract', () => {
  beforeEach(() => {
    mockPathname.mockReturnValue('/truenas/overview');
    mockSearchParams.value = {};
    mockVersionInfo.mockReturnValue(null);
    mockUseRecoveryPoints.mockReturnValue({
      points: () => [],
      response: { loading: false, error: null },
      refetch: vi.fn(),
    });
  });

  afterEach(() => {
    cleanup();
    vi.clearAllMocks();
  });

  it('says which inventory could not be read instead of showing none', () => {
    const nas = makeResource({
      id: 'nas',
      type: 'agent',
      truenas: { unread: [{ kind: 'apps', accessDenied: true }, { kind: 'nfs-shares' }] },
    });
    setResources([nas, makeResource({ id: 'nas-2', type: 'agent', truenas: {} })]);

    const overview = render(() => <TrueNASPageSurface />);
    expect(screen.getByTestId('truenas-unread-notice')).toHaveTextContent(
      'Pulse could not read apps and NFS shares on nas. The account Pulse uses is not allowed to read apps.',
    );
    // The empty lists keep their tabs. VMs were read, so having none hides theirs.
    expect(screen.getByTestId('platform-section-tabs')).toHaveAttribute(
      'data-tabs',
      'overview,apps,shares,protection',
    );
    overview.unmount();

    mockPathname.mockReturnValue('/truenas/apps');
    render(() => <TrueNASPageSurface />);
    expect(screen.getByTestId('truenas-unread-notice')).toHaveTextContent(
      'Pulse could not read apps on nas. The account Pulse uses is not allowed to read them.',
    );
    expect(screen.getByTestId('apps-table')).toHaveAttribute('data-empty', 'TrueNAS apps not read');
  });

  it('keeps the empty tabs and their notice away when everything was read', () => {
    setResources([makeResource({ id: 'nas', type: 'agent', truenas: {} })]);
    render(() => <TrueNASPageSurface />);
    expect(screen.queryByTestId('truenas-unread-notice')).not.toBeInTheDocument();
    expect(screen.getByTestId('platform-section-tabs')).toHaveAttribute(
      'data-tabs',
      'overview,protection',
    );
  });

  it('warns on stale TrueNAS collection even with an online agent and clears on fresh readings', () => {
    const system = makeResource({ id: 'nas', type: 'agent' });
    const peer = makeResource({ id: 'nas-peer', type: 'agent' });
    const [resources, setRows] = createSignal([system, peer]);
    mockUseUnifiedResources.mockReturnValue({
      resources,
      loading: () => false,
      error: () => null,
      refetch: vi.fn(),
    });
    render(() => <TrueNASPageSurface />);

    const warning = () => screen.queryByText('Some TrueNAS readings are stale.');
    expect(warning()).not.toBeInTheDocument();
    setRows([
      { ...system, sourceStatus: { agent: { status: 'online' }, truenas: { status: 'stale' } } },
      peer,
    ]);
    expect(warning()).toBeInTheDocument();
    expect(screen.getByTestId('systems-table')).toHaveAttribute('data-rows', '2');
    setRows([
      {
        ...system,
        sourceStatus: { agent: { status: 'stale' }, truenas: { status: 'online' } },
        platformData: { sourceStatus: { truenas: { status: 'stale' } } },
      },
      peer,
    ]);
    expect(warning()).not.toBeInTheDocument();
  });

  it('qualifies a stale health alert without hiding the incident or counting unrelated rows', () => {
    const system = makeResource({
      id: 'nas',
      type: 'agent',
      sourceStatus: { truenas: { status: 'pending' } },
    });
    const disk = makeResource({
      id: 'disk',
      type: 'physical_disk',
      sourceStatus: { truenas: { status: 'stale' } },
    });
    const [resources, setRows] = createSignal([system, disk]);
    mockUseUnifiedResources.mockReturnValue({
      resources,
      loading: () => false,
      error: () => null,
      refetch: vi.fn(),
    });
    render(() => <TrueNASPageSurface />);

    const warning = () => screen.queryByText('Some TrueNAS readings are stale.');
    expect(warning()).not.toBeInTheDocument();
    setRows([
      system,
      { ...disk, incidents: [{ code: 'disk_fault', summary: 'Disk fault', severity: 'critical' }] },
    ]);
    expect(warning()).toBeInTheDocument();
    expect(screen.getByTestId('alerts-table')).toHaveAttribute('data-rows', '1');
  });

  it('shows confirmed collection failure and stale readings independently until each recovers', () => {
    const healthy = makeResource({ id: 'nas-quiet', type: 'agent' });
    const stale = {
      ...healthy,
      sourceStatus: { truenas: { status: 'online' } },
      health: {
        verdict: 'stale' as const,
        reasons: [{ code: 'telemetry_stale', detail: '19m' }],
      },
    };
    const recovered = makeResource({
      id: 'nas-failed',
      type: 'agent',
      sourceStatus: { truenas: { status: 'online' } },
      platformData: { sourceStatus: { truenas: { status: 'error' } } },
    });
    const failed = {
      ...recovered,
      sourceStatus: {
        agent: { status: 'online' },
        truenas: { status: 'unauthorized', error: 'API key unauthorized' },
      },
    };
    const [resources, setRows] = createSignal<Resource[]>([stale, failed]);
    mockUseUnifiedResources.mockReturnValue({
      resources,
      loading: () => false,
      error: () => null,
      refetch: vi.fn(),
    });
    render(() => <TrueNASPageSurface />);

    const staleNotice = () => screen.queryByTestId('truenas-overview-stale-notice');
    const collectionNotice = () => screen.queryByTestId('truenas-overview-collection-notice');
    expect(staleNotice()).toHaveTextContent('nas-quiet (no report for 19m)');
    expect(staleNotice()).not.toHaveTextContent('nas-failed');
    expect(collectionNotice()).toHaveTextContent('TrueNAS collection failed');
    expect(collectionNotice()).toHaveTextContent('nas-failed (no reading time reported)');
    expect(collectionNotice()).not.toHaveTextContent('nas-quiet');
    expect(screen.getByRole('link', { name: 'How to check TrueNAS polling' })).toHaveAttribute(
      'href',
      '/docs/TRUENAS#stale-truenas-data',
    );

    setRows([healthy, failed]);
    expect(staleNotice()).not.toBeInTheDocument();
    expect(collectionNotice()).toBeInTheDocument();

    setRows([healthy, recovered]);
    expect(staleNotice()).not.toBeInTheDocument();
    expect(collectionNotice()).not.toBeInTheDocument();
  });

  it('says collection failed when the readings went stale because TrueNAS refused the key', () => {
    const error = 'TrueNAS refused the sign-in or API key';
    const nas = makeResource({ id: 'nas', type: 'agent' });
    const [resources, setRows] = createSignal<Resource[]>([
      { ...nas, sourceStatus: { truenas: { status: 'stale', error } } },
    ]);
    mockUseUnifiedResources.mockReturnValue({
      resources,
      loading: () => false,
      error: () => null,
      refetch: vi.fn(),
    });
    render(() => <TrueNASPageSurface />);

    expect(screen.getByTestId('truenas-overview-collection-notice')).toHaveTextContent(
      'TrueNAS collection failed',
    );
    expect(screen.queryByTestId('truenas-overview-stale-notice')).not.toBeInTheDocument();

    // One failed poll does not make readings that are still current a problem.
    setRows([{ ...nas, sourceStatus: { truenas: { status: 'online', error } } }]);
    expect(screen.queryByTestId('truenas-overview-collection-notice')).not.toBeInTheDocument();
  });

  it('names stale systems with the age of their last TrueNAS reading and keeps it ticking', () => {
    vi.useFakeTimers();
    vi.setSystemTime(Date.UTC(2026, 11, 4, 12, 0, 0));
    try {
      const at = (msAgo: number) => new Date(Date.now() - msAgo).toISOString();
      setResources([
        makeResource({
          id: 'nas01',
          type: 'agent',
          sourceStatus: {
            agent: { status: 'online', lastSeen: at(0) },
            truenas: { status: 'stale', lastSeen: at(2 * 3_600_000) },
          },
        }),
        makeResource({ id: 'nas02', type: 'agent' }),
      ]);
      render(() => <TrueNASPageSurface />);

      const notice = screen.getByTestId('truenas-overview-stale-notice');
      const detail = screen.getByTestId('truenas-overview-stale-detail');
      expect(notice).toContainElement(detail);
      expect(detail).toHaveAttribute('aria-live', 'off');
      expect(detail).toHaveTextContent('Last TrueNAS reading: nas01 2 hours ago.');
      expect(detail).not.toHaveTextContent('nas02');

      vi.advanceTimersByTime(3_600_000);
      expect(detail).toHaveTextContent('Last TrueNAS reading: nas01 3 hours ago.');
    } finally {
      vi.useRealTimers();
    }
  });

  it('ranks never-read and longer reported-age systems ahead of shorter timestamped silence', () => {
    vi.useFakeTimers();
    vi.setSystemTime(Date.UTC(2026, 11, 5, 12, 0, 0));
    try {
      const at = (msAgo: number) => new Date(Date.now() - msAgo).toISOString();
      setResources([
        makeResource({
          id: 'nas-lab',
          name: 'nas-lab',
          type: 'agent',
          sourceStatus: { truenas: { status: 'stale', lastSeen: at(8 * 60_000) } },
        }),
        makeResource({
          id: 'nas-edge',
          name: 'nas-edge',
          type: 'agent',
          sourceStatus: { truenas: { status: 'stale', lastSeen: at(12 * 60_000) } },
        }),
        makeResource({
          id: 'nas-archive',
          name: 'nas-archive',
          type: 'agent',
          sourceStatus: { truenas: { status: 'stale', lastSeen: '0001-01-01T00:00:00Z' } },
          health: { verdict: 'stale', reasons: [{ code: 'telemetry_stale', detail: '25m' }] },
        }),
        makeResource({
          id: 'nas-vault',
          name: 'nas-vault',
          type: 'agent',
          sourceStatus: { truenas: { status: 'stale', lastSeen: at(42 * 60_000) } },
        }),
        makeResource({
          id: 'nas-auth-failed',
          name: 'nas-auth-failed',
          type: 'agent',
          sourceStatus: {
            truenas: {
              status: 'error',
              lastSeen: '0001-01-01T00:00:00Z',
              error: 'API key unauthorized',
            },
          },
        }),
      ]);
      render(() => <TrueNASPageSurface />);

      expect(screen.getByTestId('truenas-overview-stale-detail')).toHaveTextContent(
        'Last TrueNAS reading: nas-vault 42 mins ago, nas-archive (no report for 25m), nas-edge 12 mins ago and 1 more system.',
      );
      expect(screen.getByTestId('truenas-overview-collection-detail')).toHaveTextContent(
        'Last TrueNAS reading: nas-auth-failed (no reading time reported).',
      );
    } finally {
      vi.useRealTimers();
    }
  });

  it('counts stale alerts when no system is stale', () => {
    setResources([
      makeResource({ id: 'nas', type: 'agent', sourceStatus: { truenas: { status: 'pending' } } }),
      makeResource({
        id: 'disk',
        type: 'physical_disk',
        sourceStatus: { truenas: { status: 'stale' } },
        incidents: [{ code: 'disk_fault', summary: 'Disk fault', severity: 'critical' }],
      }),
    ]);
    render(() => <TrueNASPageSurface />);

    expect(screen.getByTestId('truenas-overview-stale-detail')).toHaveTextContent(
      'Affected: 1 alert.',
    );
  });

  it('surfaces stale agent-backed TrueNAS systems', () => {
    mockVersionInfo.mockReturnValue({
      version: 'v6.0.0-rc.6',
      agentUpdateTargetVersion: 'v6.0.0-rc.6',
    });
    setResources([
      makeResource({
        id: 'agent:truenas-scale',
        name: 'truenas-scale',
        type: 'agent',
        agent: { agentId: 'agent-truenas-scale', agentVersion: 'v5.1.34' },
      }),
    ]);

    render(() => <TrueNASPageSurface />);

    expect(mockUseUnifiedResources).toHaveBeenCalledWith(
      expect.objectContaining({
        query: 'source=truenas&type=agent,vm,app-container,network-share,storage,physical_disk',
      }),
    );
    // Overview reads the replication runs alone, not the Protection inventory.
    expect(recoveryQueries()).toEqual([
      { platform: 'truenas', mode: 'remote', page: 1, limit: 200 },
    ]);
    expect(screen.getByTestId('platform-section-tabs')).toHaveAttribute('data-active', 'overview');
    expect(screen.getByTestId('platform-section-tabs')).toHaveAttribute(
      'data-tabs',
      'overview,protection',
    );
    expect(screen.getByTestId('systems-table')).toHaveAttribute('data-rows', '1');
    const notice = screen.getByTestId('platform-outdated-agent-notice');
    expect(notice).toHaveTextContent('truenas-scale runs an older Pulse agent (v5.1.34).');
    expect(notice).toHaveTextContent('latest fixes and system details');
    expect(screen.getByRole('link', { name: 'Open agent upgrade commands' })).toHaveAttribute(
      'href',
      '/settings/infrastructure/agent-doctor?agents=agent%3Aagent-truenas-scale',
    );
  });

  it('loads recovery inventory only on the Protection route', () => {
    mockPathname.mockReturnValue('/truenas/protection');
    setResources([
      makeResource({
        id: 'agent:truenas-scale',
        type: 'agent',
      }),
    ]);

    render(() => <TrueNASPageSurface />);

    expect(recoveryQueries()).toEqual([{ platform: 'truenas', page: 1, limit: 200 }]);
    expect(screen.getByTestId('platform-section-tabs')).toHaveAttribute(
      'data-active',
      'protection',
    );
    expect(screen.getByTestId('protection-table')).toBeInTheDocument();
    expect(screen.getByTestId('protection-table')).toHaveAttribute('data-systems', '1');
  });

  it('hydrates only the active TrueNAS workflow resource family', () => {
    mockPathname.mockReturnValue('/truenas/storage');
    setResources([
      makeResource({ id: 'truenas-system', type: 'agent' }),
      makeResource({
        id: 'pool:tank',
        type: 'storage',
        storage: { topology: 'pool', platform: 'truenas' },
      }),
    ]);

    render(() => <TrueNASPageSurface />);

    const activeCall = mockUseUnifiedResources.mock.calls.find(([options]) =>
      (options as { enabled: () => boolean }).enabled(),
    );
    expect(activeCall?.[0]).toEqual(
      expect.objectContaining({
        cacheKey: 'truenas-storage',
        query: 'source=truenas&type=agent,storage,physical_disk',
      }),
    );
  });

  it('round-trips the storage kind scope through the route query', () => {
    mockPathname.mockReturnValue('/truenas/storage');
    mockSearchParams.value = { kind: 'volumes' };
    setResources([
      makeResource({
        id: 'pool:tank',
        type: 'storage',
        storage: { topology: 'pool', platform: 'truenas' },
      }),
    ]);

    render(() => <TrueNASPageSurface />);

    expect(screen.getByTestId('storage-table')).toHaveAttribute('data-kind-filter', 'volumes');
    screen.getByRole('button', { name: 'Show physical disks' }).click();
    expect(mockSetSearchParams).toHaveBeenCalledWith({ kind: 'disks' }, { replace: true });
  });

  // A drawer's "Open <name>" link lands on a tab already narrowed to the
  // pool or dataset it names; the table's own search box shows and clears it.
  it('round-trips the tab table search through the route query', () => {
    mockPathname.mockReturnValue('/truenas/storage');
    mockSearchParams.value = { q: 'tank/apps' };
    setResources([
      makeResource({
        id: 'pool:tank',
        type: 'storage',
        storage: { topology: 'pool', platform: 'truenas' },
      }),
    ]);

    render(() => <TrueNASPageSurface />);

    expect(screen.getByTestId('storage-table')).toHaveAttribute('data-search', 'tank/apps');
    screen.getByRole('button', { name: 'Clear search' }).click();
    expect(mockSetSearchParams).toHaveBeenCalledWith({ q: null }, { replace: true });
  });

  it('ignores unrelated stale agents on Overview and does not borrow their silence age onto failed TrueNAS connections', () => {
    const hybridHealthyTrueNAS = makeResource({
      id: 'nas-agent-stale',
      type: 'agent',
      sourceStatus: {
        truenas: { status: 'online', lastSeen: '2026-12-21T15:54:45Z' },
        agent: { status: 'stale', lastSeen: '2026-12-21T15:36:00Z' },
      },
      health: {
        verdict: 'stale',
        reasons: [{ code: 'telemetry_stale', detail: '19m' }],
      },
    });
    const failedZeroTimeWithStaleAgent = makeResource({
      id: 'nas-auth-err',
      type: 'agent',
      sourceStatus: {
        truenas: {
          status: 'unauthorized',
          lastSeen: '0001-01-01T00:00:00Z',
          error: 'API key unauthorized',
        },
        agent: { status: 'stale', lastSeen: '2026-12-21T15:12:00Z' },
      },
      health: {
        verdict: 'stale',
        reasons: [{ code: 'telemetry_stale', detail: '43m' }],
      },
    });

    setResources([hybridHealthyTrueNAS, failedZeroTimeWithStaleAgent]);
    render(() => <TrueNASPageSurface />);

    expect(screen.queryByTestId('truenas-overview-stale-notice')).not.toBeInTheDocument();
    const collectionNotice = screen.getByTestId('truenas-overview-collection-notice');
    expect(collectionNotice).toHaveTextContent('nas-auth-err (no reading time reported)');
    expect(collectionNotice).not.toHaveTextContent('43m');
  });
});
