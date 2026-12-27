import { cleanup, fireEvent, render, screen } from '@solidjs/testing-library';
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest';

import type { Resource } from '@/types/resource';
import { DockerPageSurface } from '../DockerPageSurface';

const mocks = vi.hoisted(() => ({
  pathname: '/docker/overview',
  searchParams: {} as Record<string, string>,
  setSearchParams: vi.fn(),
  useUnifiedResources: vi.fn(),
  DockerHostsTable: vi.fn(
    (props: {
      resources: Resource[];
      showToolbar?: boolean;
      emptyTitle: string;
      actions?: unknown;
    }) => (
      <div
        data-testid="docker-hosts-table"
        data-resource-count={props.resources.length}
        data-show-toolbar={String(props.showToolbar)}
      >
        {props.emptyTitle}
        {props.actions as never}
      </div>
    ),
  ),
  DockerContainersTable: vi.fn(
    (props: {
      resources: Resource[];
      showToolbar?: boolean;
      emptyTitle: string;
      title?: unknown;
    }) => (
      <div
        data-testid="docker-containers-table"
        data-resource-count={props.resources.length}
        data-show-toolbar={String(props.showToolbar)}
      >
        {props.title as never}
        {props.emptyTitle}
      </div>
    ),
  ),
  DockerStorageUsageTable: vi.fn(
    (props: {
      hosts: Resource[];
      showToolbar?: boolean;
      externalSearch?: () => string;
      externalFilter?: () => string;
    }) => (
      <div
        data-testid="docker-storage-usage-table"
        data-host-count={props.hosts.length}
        data-show-toolbar={String(props.showToolbar)}
        data-external-search={props.externalSearch?.() ?? ''}
        data-external-status={props.externalFilter?.() ?? ''}
      />
    ),
  ),
  DockerVolumesTable: vi.fn(
    (props: {
      resources: Resource[];
      showToolbar?: boolean;
      externalSearch?: () => string;
      externalFilter?: () => string;
    }) => (
      <div
        data-testid="docker-volumes-table"
        data-resource-count={props.resources.length}
        data-show-toolbar={String(props.showToolbar)}
        data-external-search={props.externalSearch?.() ?? ''}
        data-external-status={props.externalFilter?.() ?? ''}
      />
    ),
  ),
}));

vi.mock('@/hooks/useUnifiedResources', () => ({
  useUnifiedResources: mocks.useUnifiedResources,
}));

vi.mock('@/stores/updates', () => ({
  updateStore: {
    versionInfo: () => ({
      version: '6.0.0-rc.6',
      agentUpdateTargetVersion: '6.0.0-rc.6',
    }),
  },
}));

vi.mock('@solidjs/router', () => ({
  A: (props: { href: string; children: unknown; class?: string }) => (
    <a href={props.href} class={props.class}>
      {props.children as never}
    </a>
  ),
  useLocation: () => ({
    get pathname() {
      return mocks.pathname;
    },
  }),
  useSearchParams: () => [mocks.searchParams, mocks.setSearchParams],
}));

vi.mock('../DockerContainersTable', () => ({
  DockerContainersTable: mocks.DockerContainersTable,
}));

vi.mock('../DockerHostsTable', () => ({
  DockerHostsStaleBanner: () => null,
  DockerHostsTable: mocks.DockerHostsTable,
}));

vi.mock('../DockerStorageUsageTable', () => ({
  DockerStorageUsageTable: mocks.DockerStorageUsageTable,
}));

vi.mock('../DockerVolumesTable', () => ({
  DockerVolumesTable: mocks.DockerVolumesTable,
}));

vi.mock('@/features/platformPage/sharedPlatformPage', async () => {
  const actual = await vi.importActual<typeof import('@/features/platformPage/sharedPlatformPage')>(
    '@/features/platformPage/sharedPlatformPage',
  );
  return {
    ...actual,
    PlatformSectionTabs: (props: {
      active: string;
      tabs: Array<{ id: string; label: string; path: string }>;
    }) => (
      <div
        data-testid="docker-section-tabs"
        data-active={props.active}
        data-tabs={props.tabs.map((tab) => tab.id).join(',')}
      />
    ),
    PlatformTableEmptyState: (props: { title: string; description: string; actions?: unknown }) => (
      <div data-testid="platform-table-empty-state" data-title={props.title}>
        {props.description}
        {props.actions as never}
      </div>
    ),
  };
});

const makeDockerHost = (overrides: Partial<Resource> = {}): Resource => ({
  id: 'agent:docker-01',
  name: 'docker-01',
  displayName: 'docker-01',
  platformId: 'lab',
  platformType: 'docker',
  sourceType: 'agent',
  status: 'online',
  type: 'agent',
  lastSeen: 1_700_000_000_000,
  docker: {
    runtime: 'docker',
    runtimeVersion: '27.5.1',
    containerCount: 4,
  } as NonNullable<Resource['docker']>,
  ...overrides,
});

const makeDockerContainer = (overrides: Partial<Resource> = {}): Resource => ({
  id: 'app-container:docker-01:web',
  name: 'web',
  displayName: 'web',
  platformId: 'lab',
  platformType: 'docker',
  sourceType: 'agent',
  status: 'running',
  type: 'app-container',
  lastSeen: 1_700_000_000_000,
  docker: {
    runtime: 'docker',
    hostname: 'docker-01',
    image: 'nginx:latest',
  } as NonNullable<Resource['docker']>,
  ...overrides,
});

const makeDockerVolume = (overrides: Partial<Resource> = {}): Resource => ({
  id: 'docker-volume:docker-01:checkout-data',
  name: 'checkout-data',
  displayName: 'checkout-data',
  platformId: 'lab',
  platformType: 'docker',
  sourceType: 'agent',
  status: 'online',
  type: 'docker-volume',
  lastSeen: 1_700_000_000_000,
  docker: {
    runtime: 'docker',
    driver: 'local',
  } as NonNullable<Resource['docker']>,
  ...overrides,
});

const makeDockerImage = (overrides: Partial<Resource> = {}): Resource => ({
  id: 'docker-image:docker-01:nginx',
  name: 'nginx:latest',
  displayName: 'nginx:latest',
  platformId: 'lab',
  platformType: 'docker',
  sourceType: 'agent',
  status: 'online',
  type: 'docker-image',
  lastSeen: 1_700_000_000_000,
  docker: {
    runtime: 'docker',
    image: 'nginx:latest',
  } as NonNullable<Resource['docker']>,
  ...overrides,
});

const makeDockerNetwork = (overrides: Partial<Resource> = {}): Resource => ({
  id: 'docker-network:docker-01:frontend',
  name: 'frontend',
  displayName: 'frontend',
  platformId: 'lab',
  platformType: 'docker',
  sourceType: 'agent',
  status: 'online',
  type: 'docker-network',
  lastSeen: 1_700_000_000_000,
  docker: {
    runtime: 'docker',
    driver: 'bridge',
  } as NonNullable<Resource['docker']>,
  ...overrides,
});

beforeEach(() => {
  mocks.pathname = '/docker/overview';
  mocks.searchParams = {};
  mocks.setSearchParams.mockReset();
  mocks.useUnifiedResources.mockReturnValue({
    error: () => null,
    loading: () => false,
    refetch: vi.fn(),
    resources: () => [makeDockerHost(), makeDockerContainer()],
  });
});

afterEach(() => {
  cleanup();
  vi.clearAllMocks();
});

describe('DockerPageSurface', () => {
  it('offers direct Docker or Podman onboarding when empty', () => {
    mocks.useUnifiedResources.mockReturnValue({
      error: () => null,
      loading: () => false,
      refetch: vi.fn(),
      resources: () => [],
    });

    render(() => <DockerPageSurface />);

    const emptyState = screen.getByTestId('platform-table-empty-state');
    expect(emptyState).toHaveAttribute('data-title', 'No Docker or Podman hosts');
    expect(emptyState).toHaveTextContent('Connect a runtime host with the Pulse agent');
    expect(emptyState).toHaveTextContent('enable guest Docker inventory for a Proxmox LXC');
    expect(emptyState).toHaveTextContent('Set up Docker or Podman');
  });

  it('scopes one same-named host by its ID and names it in the heading', () => {
    const sourceFor = (site: string) => `proxmox-lxc-docker:${site}:pve1:200`;
    const makeSameNamedHost = (site: string) =>
      makeDockerHost({
        id: `agent:${site}`,
        name: 'dock',
        displayName: 'dock',
        docker: {
          runtime: 'docker',
          hostname: 'dock',
          hostSourceId: sourceFor(site),
        } as NonNullable<Resource['docker']>,
      });
    mocks.searchParams = { host: sourceFor('lab') };
    mocks.useUnifiedResources.mockReturnValue({
      error: () => null,
      loading: () => false,
      refetch: vi.fn(),
      resources: () => [makeSameNamedHost('lab'), makeSameNamedHost('site')],
    });

    render(() => <DockerPageSurface />);

    const hostsProps = mocks.DockerHostsTable.mock.lastCall![0] as {
      resources: Resource[];
      containerScope?: {
        isSelected: (host: Resource) => boolean;
        onShow: (host: Resource) => void;
      };
    };
    const lab = hostsProps.resources.find((host) => host.id === 'agent:lab')!;
    const site = hostsProps.resources.find((host) => host.id === 'agent:site')!;
    expect(hostsProps.containerScope?.isSelected(lab)).toBe(true);
    expect(hostsProps.containerScope?.isSelected(site)).toBe(false);
    expect(screen.getByRole('heading', { name: 'Containers on dock (lab)' })).toBeInTheDocument();

    hostsProps.containerScope?.onShow(site);
    expect(mocks.setSearchParams).toHaveBeenCalledWith({ host: sourceFor('site') });
  });

  it('labels a bare hostname selecting several same-named hosts by that hostname', () => {
    const makeSameNamedHost = (site: string) =>
      makeDockerHost({
        id: `agent:${site}`,
        name: 'dock',
        displayName: 'dock',
        docker: {
          runtime: 'docker',
          hostname: 'dock',
          hostSourceId: `proxmox-lxc-docker:${site}:pve1:200`,
        } as NonNullable<Resource['docker']>,
      });
    mocks.searchParams = { host: 'dock' };
    mocks.useUnifiedResources.mockReturnValue({
      error: () => null,
      loading: () => false,
      refetch: vi.fn(),
      resources: () => [makeSameNamedHost('lab'), makeSameNamedHost('site')],
    });

    render(() => <DockerPageSurface />);

    expect(screen.getByRole('heading', { name: 'Containers on dock' })).toBeInTheDocument();
  });

  it('keeps overview focused on runtime hosts plus primary container workloads', () => {
    render(() => <DockerPageSurface />);

    expect(mocks.useUnifiedResources).toHaveBeenCalledWith(
      expect.objectContaining({
        query: expect.stringContaining('docker-swarm-node'),
      }),
    );
    expect(mocks.useUnifiedResources).toHaveBeenCalledWith(
      expect.objectContaining({
        query: expect.stringContaining('docker-secret'),
      }),
    );
    expect(mocks.useUnifiedResources).toHaveBeenCalledWith(
      expect.objectContaining({
        query: expect.stringContaining('docker-config'),
      }),
    );
    expect(mocks.useUnifiedResources).toHaveBeenCalledWith(
      expect.objectContaining({
        query: expect.stringContaining('&source=docker'),
      }),
    );
    expect(screen.getByTestId('docker-hosts-table')).toHaveAttribute('data-resource-count', '1');
    expect(screen.getByTestId('docker-hosts-table')).toHaveAttribute('data-show-toolbar', 'false');
    expect(screen.getByRole('link', { name: 'View all machines' })).toHaveAttribute(
      'href',
      '/standalone/machines',
    );
    expect(screen.getByTestId('docker-section-tabs')).toHaveAttribute(
      'data-tabs',
      'overview,updates,applications',
    );
    expect(screen.getByTestId('docker-containers-table')).toHaveAttribute(
      'data-resource-count',
      '1',
    );
    expect(screen.getByTestId('docker-containers-table')).toHaveAttribute(
      'data-show-toolbar',
      'undefined',
    );
  });

  it('keeps every host listed under the URL host scope and names it on the containers', () => {
    mocks.searchParams = { host: 'frigate.mist-stork.ts.net' };
    mocks.useUnifiedResources.mockReturnValue({
      error: () => null,
      loading: () => false,
      refetch: vi.fn(),
      resources: () => [
        makeDockerHost({
          id: 'agent:frigate',
          name: 'frigate',
          displayName: 'frigate',
          docker: {
            runtime: 'docker',
            runtimeVersion: '29.5.1',
            hostname: 'frigate.mist-stork.ts.net',
            containerCount: 2,
          } as NonNullable<Resource['docker']>,
        }),
        makeDockerHost({
          id: 'agent:tower',
          name: 'tower',
          displayName: 'tower',
          docker: {
            runtime: 'docker',
            runtimeVersion: '29.5.2',
            hostname: 'tower',
            containerCount: 1,
          } as NonNullable<Resource['docker']>,
        }),
        makeDockerContainer({
          id: 'app-container:frigate',
          docker: {
            runtime: 'docker',
            hostname: 'frigate.mist-stork.ts.net',
            image: 'ghcr.io/blakeblackshear/frigate:stable',
          } as NonNullable<Resource['docker']>,
        }),
      ],
    });

    render(() => <DockerPageSurface />);

    // Another host stays pickable; the scoped one is marked, as on Proxmox.
    expect(screen.getByTestId('docker-hosts-table')).toHaveAttribute('data-resource-count', '2');
    const hostsProps = mocks.DockerHostsTable.mock.lastCall![0] as {
      resources: Resource[];
      containerScope?: {
        sectionId: string;
        isSelected: (host: Resource) => boolean;
        onShow: (host: Resource) => void;
      };
    };
    const frigate = hostsProps.resources.find((host) => host.id === 'agent:frigate')!;
    const tower = hostsProps.resources.find((host) => host.id === 'agent:tower')!;
    expect(hostsProps.containerScope?.sectionId).toBe('docker-containers-section');
    expect(hostsProps.containerScope?.isSelected(frigate)).toBe(true);
    expect(hostsProps.containerScope?.isSelected(tower)).toBe(false);
    expect(screen.getByTestId('docker-containers-section')).toContainElement(
      screen.getByTestId('docker-containers-table'),
    );
    expect(screen.getByRole('heading', { name: 'Containers on frigate' })).toBeInTheDocument();

    // Clicking the scoped host clears it; another host scopes by its Docker hostname.
    hostsProps.containerScope?.onShow(frigate);
    expect(mocks.setSearchParams).toHaveBeenLastCalledWith({ host: null });
    hostsProps.containerScope?.onShow(tower);
    expect(mocks.setSearchParams).toHaveBeenLastCalledWith({ host: 'tower' });
    fireEvent.click(screen.getByRole('button', { name: 'Show all hosts' }));
    expect(mocks.setSearchParams).toHaveBeenLastCalledWith({ host: null });
  });

  it('titles the containers plainly until a host is picked', () => {
    render(() => <DockerPageSurface />);

    expect(screen.getByRole('heading', { name: 'Containers' })).toBeInTheDocument();
    expect(screen.queryByRole('button', { name: 'Show all hosts' })).not.toBeInTheDocument();
    const hostsProps = mocks.DockerHostsTable.mock.lastCall![0] as {
      resources: Resource[];
      containerScope?: { isSelected: (host: Resource) => boolean };
    };
    expect(hostsProps.containerScope?.isSelected(hostsProps.resources[0])).toBe(false);
  });

  it('does not link to Machines for provider-owned guest Docker inventory', () => {
    mocks.useUnifiedResources.mockReturnValue({
      error: () => null,
      loading: () => false,
      refetch: vi.fn(),
      resources: () => [
        makeDockerHost({
          sourceType: 'api',
          platformScopes: ['proxmox-pve', 'docker'],
        }),
      ],
    });

    render(() => <DockerPageSurface />);

    expect(screen.queryByRole('link', { name: 'View all machines' })).not.toBeInTheDocument();
  });

  it('routes stale agent notices to the agent install commands', () => {
    mocks.useUnifiedResources.mockReturnValue({
      error: () => null,
      loading: () => false,
      refetch: vi.fn(),
      resources: () => [
        makeDockerHost({
          name: 'docker-old-agent',
          agent: { agentId: 'agent-docker-old', agentVersion: 'v5.1.34' },
        }),
      ],
    });

    render(() => <DockerPageSurface />);

    expect(screen.getByRole('link', { name: 'Open agent upgrade commands' })).toHaveAttribute(
      'href',
      '/settings/infrastructure/agent-doctor?agents=agent%3Aagent-docker-old',
    );
  });

  it('warns when a host carries server-authored duplicate-identity evidence', () => {
    mocks.useUnifiedResources.mockReturnValue({
      error: () => null,
      loading: () => false,
      refetch: vi.fn(),
      resources: () => [
        makeDockerHost({
          name: 'clone-a',
          docker: {
            runtime: 'docker',
            identityConflict: { hostnames: ['clone-a', 'clone-b'] },
          } as NonNullable<Resource['docker']>,
        }),
      ],
    });

    render(() => <DockerPageSurface />);

    const notice = screen.getByTestId('docker-identity-conflict-notice');
    expect(notice).toHaveTextContent('Two machines appear to share the identity of clone-a');
    expect(notice).toHaveTextContent('clone-a, clone-b');
    expect(notice).toHaveTextContent('/etc/machine-id');
  });

  it('does not warn about identity conflicts on healthy hosts', () => {
    render(() => <DockerPageSurface />);

    expect(screen.queryByTestId('docker-identity-conflict-notice')).toBeNull();
  });

  it('shows Docker object tabs only when the matching inventory exists', () => {
    mocks.useUnifiedResources.mockReturnValue({
      error: () => null,
      loading: () => false,
      refetch: vi.fn(),
      resources: () => [
        makeDockerHost(),
        makeDockerContainer(),
        makeDockerImage(),
        makeDockerVolume(),
        makeDockerNetwork(),
      ],
    });

    render(() => <DockerPageSurface />);

    expect(screen.getByTestId('docker-section-tabs')).toHaveAttribute(
      'data-tabs',
      'overview,updates,applications,images,storage,networks',
    );
  });

  it('requests linked VM/LXC runtime carriers in every lazy workflow without broadening the source', () => {
    render(() => <DockerPageSurface />);
    expect(mocks.useUnifiedResources.mock.calls).toHaveLength(5);
    for (const [options] of mocks.useUnifiedResources.mock.calls) {
      const query = new URLSearchParams((options as { query: string }).query);
      expect(query.get('type')?.split(',')).toEqual(
        expect.arrayContaining(['vm', 'system-container']),
      );
      expect(query.get('source')).toBe('docker');
    }
    expect(
      mocks.useUnifiedResources.mock.calls.filter(([options]) =>
        (options as { enabled: () => boolean }).enabled(),
      ),
    ).toHaveLength(1);
  });

  it('hydrates only the active Docker workflow resource family', () => {
    mocks.pathname = '/docker/storage';
    mocks.useUnifiedResources.mockReturnValue({
      error: () => null,
      loading: () => false,
      refetch: vi.fn(),
      resources: () => [makeDockerHost(), makeDockerVolume()],
    });

    render(() => <DockerPageSurface />);

    const activeCall = mocks.useUnifiedResources.mock.calls.find(([options]) =>
      (options as { enabled: () => boolean }).enabled(),
    );
    expect(activeCall?.[0]).toEqual(
      expect.objectContaining({
        cacheKey: 'docker-storage',
        query: 'type=agent,docker-host,vm,system-container,docker-volume&source=docker',
      }),
    );
  });

  it('keeps the legacy containers route on the Overview landing surface', () => {
    mocks.pathname = '/docker/containers';

    render(() => <DockerPageSurface />);

    expect(screen.getByTestId('docker-section-tabs')).toHaveAttribute('data-active', 'overview');
    expect(screen.getByTestId('docker-hosts-table')).toHaveAttribute('data-resource-count', '1');
    expect(screen.getByTestId('docker-containers-table')).toHaveAttribute(
      'data-resource-count',
      '1',
    );
    expect(screen.getByTestId('docker-containers-table')).toHaveAttribute(
      'data-show-toolbar',
      'undefined',
    );
  });

  it('renders the Overview fallback when the router has not canonicalized a retired route', () => {
    mocks.pathname = '/docker/workloads';

    render(() => <DockerPageSurface />);

    expect(screen.getByTestId('docker-section-tabs')).toHaveAttribute('data-active', 'overview');
  });

  it('shows the Swarm tab only when Docker hosts report Swarm evidence', () => {
    mocks.useUnifiedResources.mockReturnValue({
      error: () => null,
      loading: () => false,
      refetch: vi.fn(),
      resources: () => [
        makeDockerHost({
          docker: {
            runtime: 'docker',
            swarm: {
              nodeId: 'node-1',
              nodeRole: 'manager',
              localState: 'active',
            },
          } as NonNullable<Resource['docker']>,
        }),
      ],
    });

    render(() => <DockerPageSurface />);

    expect(screen.getByTestId('docker-section-tabs')).toHaveAttribute(
      'data-tabs',
      'overview,updates,swarm',
    );
  });

  it('keeps the Swarm route useful when only host membership is available', () => {
    mocks.pathname = '/docker/swarm';
    mocks.useUnifiedResources.mockReturnValue({
      error: () => null,
      loading: () => false,
      refetch: vi.fn(),
      resources: () => [
        makeDockerHost({
          docker: {
            runtime: 'docker',
            swarm: {
              nodeId: 'node-1',
              nodeRole: 'manager',
              localState: 'active',
            },
          } as NonNullable<Resource['docker']>,
        }),
      ],
    });

    render(() => <DockerPageSurface />);

    expect(screen.getByTestId('docker-section-tabs')).toHaveAttribute('data-active', 'swarm');
    expect(screen.getByTestId('docker-hosts-table')).toHaveAttribute('data-resource-count', '1');
    expect(screen.getByTestId('platform-table-empty-state')).toHaveAttribute(
      'data-title',
      'No Swarm manager inventory',
    );
  });

  it('falls back to Overview when the Swarm route is requested without Swarm evidence', () => {
    mocks.pathname = '/docker/swarm';

    render(() => <DockerPageSurface />);

    expect(screen.getByTestId('docker-section-tabs')).toHaveAttribute('data-active', 'overview');
    expect(screen.getByTestId('docker-hosts-table')).toHaveAttribute('data-resource-count', '1');
  });

  it('renders only volume storage inventory when engine storage usage is absent', () => {
    mocks.pathname = '/docker/storage';
    mocks.useUnifiedResources.mockReturnValue({
      error: () => null,
      loading: () => false,
      refetch: vi.fn(),
      resources: () => [makeDockerHost(), makeDockerVolume()],
    });

    render(() => <DockerPageSurface />);

    expect(screen.queryByTestId('docker-storage-usage-table')).toBeNull();
    expect(screen.getByTestId('docker-volumes-table')).toHaveAttribute('data-resource-count', '1');
    expect(screen.queryByTestId('platform-table-empty-state')).toBeNull();
  });

  it('renders only engine storage usage when volume inventory is absent', () => {
    mocks.pathname = '/docker/storage';
    mocks.useUnifiedResources.mockReturnValue({
      error: () => null,
      loading: () => false,
      refetch: vi.fn(),
      resources: () => [
        makeDockerHost({
          docker: {
            runtime: 'docker',
            imagesUsage: {
              totalCount: 1,
              totalSizeBytes: 1024,
            },
          } as NonNullable<Resource['docker']>,
        }),
      ],
    });

    render(() => <DockerPageSurface />);

    expect(screen.getByTestId('docker-storage-usage-table')).toHaveAttribute(
      'data-host-count',
      '1',
    );
    expect(screen.queryByTestId('docker-volumes-table')).toBeNull();
    expect(screen.queryByTestId('platform-table-empty-state')).toBeNull();
  });

  it('uses one Storage toolbar to filter engine storage usage and volumes together', () => {
    mocks.pathname = '/docker/storage';
    mocks.useUnifiedResources.mockReturnValue({
      error: () => null,
      loading: () => false,
      refetch: vi.fn(),
      resources: () => [
        makeDockerHost({
          id: 'agent:docker-storage',
          name: 'engine-alpha',
          docker: {
            runtime: 'docker',
            imagesUsage: {
              totalCount: 2,
              totalSizeBytes: 2048,
            },
          } as NonNullable<Resource['docker']>,
        }),
        makeDockerVolume({
          id: 'docker-volume:docker-01:checkout-data',
          name: 'checkout-data',
          displayName: 'checkout-data',
          status: 'offline',
          docker: {
            runtime: 'docker',
            driver: 'local',
            mountpoint: '/var/lib/docker/volumes/checkout-data/_data',
          } as NonNullable<Resource['docker']>,
        }),
      ],
    });

    render(() => <DockerPageSurface />);

    const search = screen.getByPlaceholderText('Search storage usage and volumes');
    expect(screen.queryByPlaceholderText('Search storage usage')).toBeNull();
    expect(screen.queryByPlaceholderText('Search volumes')).toBeNull();
    expect(screen.getByText('2 rows')).toBeInTheDocument();

    expect(screen.getByTestId('docker-storage-usage-table')).toHaveAttribute(
      'data-show-toolbar',
      'false',
    );
    expect(screen.getByTestId('docker-volumes-table')).toHaveAttribute(
      'data-show-toolbar',
      'false',
    );
    expect(screen.getByTestId('docker-storage-usage-table')).toHaveAttribute(
      'data-external-status',
      'all',
    );
    expect(screen.getByTestId('docker-volumes-table')).toHaveAttribute(
      'data-external-status',
      'all',
    );

    fireEvent.input(search, { target: { value: 'checkout' } });

    expect(search).toHaveValue('checkout');
    expect(screen.getByText('1 of 2 rows')).toBeInTheDocument();
    expect(screen.getByTestId('docker-storage-usage-table')).toHaveAttribute(
      'data-external-search',
      'checkout',
    );
    expect(screen.getByTestId('docker-volumes-table')).toHaveAttribute(
      'data-external-search',
      'checkout',
    );

    fireEvent.click(screen.getByRole('button', { name: /^Reclaimable, \d+$/ }));

    expect(screen.getByText('1 of 2 rows')).toBeInTheDocument();
    expect(screen.getByTestId('docker-storage-usage-table')).toHaveAttribute(
      'data-external-status',
      'reclaimable',
    );
    expect(screen.getByTestId('docker-volumes-table')).toHaveAttribute(
      'data-external-status',
      'reclaimable',
    );

    fireEvent.click(screen.getByRole('button', { name: 'Clear filters' }));

    expect(search).toHaveValue('');
    expect(screen.getByText('2 rows')).toBeInTheDocument();
    expect(screen.getByTestId('docker-storage-usage-table')).toHaveAttribute(
      'data-external-status',
      'all',
    );
    expect(screen.getByTestId('docker-volumes-table')).toHaveAttribute(
      'data-external-status',
      'all',
    );
  });

  it('falls back to Overview when the Storage route is requested without storage evidence', () => {
    mocks.pathname = '/docker/storage';
    mocks.useUnifiedResources.mockReturnValue({
      error: () => null,
      loading: () => false,
      refetch: vi.fn(),
      resources: () => [makeDockerHost()],
    });

    render(() => <DockerPageSurface />);

    expect(screen.queryByTestId('docker-storage-usage-table')).toBeNull();
    expect(screen.queryByTestId('docker-volumes-table')).toBeNull();
    expect(screen.getByTestId('docker-section-tabs')).toHaveAttribute('data-active', 'overview');
    expect(screen.getByTestId('docker-hosts-table')).toHaveAttribute('data-resource-count', '1');
    expect(screen.getByTestId('docker-containers-table')).toHaveAttribute(
      'data-resource-count',
      '0',
    );
  });
});
