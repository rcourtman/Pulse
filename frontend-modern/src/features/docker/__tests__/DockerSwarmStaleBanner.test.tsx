import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest';
import { fireEvent, render, screen } from '@solidjs/testing-library';
import { Show, createSignal } from 'solid-js';
import type { Resource } from '@/types/resource';
import { DockerHostIdentitiesProvider, buildDockerHostIdentities } from '../dockerHostIdentity';
import { DockerConfigsTable } from '../DockerConfigsTable';
import { summarizeStaleDockerSources } from '../DockerNativeTableShared';
import { DockerSecretsTable } from '../DockerSecretsTable';
import { DockerServicesTable } from '../DockerServicesTable';
import { DockerSwarmNodesTable } from '../DockerSwarmNodesTable';
import { DockerTasksTable } from '../DockerTasksTable';

vi.mock('@solidjs/router', () => ({
  A: (props: { href: string; class?: string; children?: unknown }) => (
    <a href={props.href} class={props.class}>
      {props.children as never}
    </a>
  ),
  useNavigate: () => vi.fn(),
  useLocation: () => ({ pathname: '/docker/swarm', search: '' }),
  useSearchParams: () => [{}, vi.fn()],
}));

const FIXED_NOW = Date.parse('2026-12-05T12:00:00.000Z');
const emptyIcon = <span>icon</span>;

function makeSwarmHost(overrides: Partial<Resource> = {}): Resource {
  return {
    id: 'docker:mgr-1',
    type: 'docker-host',
    name: 'swarm-mgr-1',
    displayName: 'swarm-mgr-1',
    platformId: 'mgr-1',
    platformType: 'docker',
    sourceType: 'agent',
    status: 'online',
    lastSeen: FIXED_NOW,
    docker: {
      hostname: 'swarm-mgr-1',
      hostSourceId: 'mgr-1',
      swarm: { clusterName: 'prod-swarm', controlAvailable: true, nodeRole: 'manager' },
      ...overrides.docker,
    },
    ...overrides,
  };
}

function makeSwarmService(overrides: Partial<Resource> = {}): Resource {
  return {
    id: 'docker-service:1',
    type: 'docker-service',
    name: 'api-gateway',
    displayName: 'api-gateway',
    platformId: 'mgr-1',
    platformType: 'docker',
    sourceType: 'agent',
    status: 'online',
    lastSeen: FIXED_NOW,
    docker: {
      hostname: 'swarm-mgr-1',
      hostSourceId: 'mgr-1',
      serviceId: 'svc-1',
      serviceName: 'api-gateway',
      image: 'ghcr.io/acme/api:2.1',
      mode: 'replicated',
      desiredTasks: 3,
      runningTasks: 3,
      swarm: { clusterName: 'prod-swarm' },
      ...overrides.docker,
    },
    ...overrides,
  };
}

function makeSwarmTask(overrides: Partial<Resource> = {}): Resource {
  return {
    id: 'docker-task:1',
    type: 'docker-task',
    name: 'api-gateway.1',
    displayName: 'api-gateway.1',
    platformId: 'mgr-1',
    platformType: 'docker',
    sourceType: 'agent',
    status: 'running',
    lastSeen: FIXED_NOW,
    docker: {
      hostname: 'swarm-mgr-1',
      hostSourceId: 'mgr-1',
      taskId: 'task-1',
      serviceName: 'api-gateway',
      slot: 1,
      desiredState: 'running',
      currentState: 'running',
      nodeName: 'worker-01',
      swarm: { clusterName: 'prod-swarm' },
      ...overrides.docker,
    },
    ...overrides,
  };
}

function makeSwarmNode(overrides: Partial<Resource> = {}): Resource {
  return {
    id: 'docker-swarm-node:1',
    type: 'docker-swarm-node',
    name: 'worker-01',
    displayName: 'worker-01',
    platformId: 'mgr-1',
    platformType: 'docker',
    sourceType: 'agent',
    status: 'online',
    lastSeen: FIXED_NOW,
    docker: {
      hostname: 'swarm-mgr-1',
      hostSourceId: 'mgr-1',
      nodeId: 'node-1',
      nodeName: 'worker-01',
      nodeRole: 'worker',
      availability: 'active',
      currentState: 'ready',
      address: '10.10.0.11',
      swarm: { clusterName: 'prod-swarm' },
      ...overrides.docker,
    },
    ...overrides,
  };
}

function makeSwarmSecret(overrides: Partial<Resource> = {}): Resource {
  return {
    id: 'docker-secret:1',
    type: 'docker-secret',
    name: 'db_password',
    displayName: 'db_password',
    platformId: 'mgr-1',
    platformType: 'docker',
    sourceType: 'agent',
    status: 'online',
    lastSeen: FIXED_NOW,
    docker: {
      hostname: 'swarm-mgr-1',
      hostSourceId: 'mgr-1',
      secretId: 'sec-1',
      secretName: 'db_password',
      swarm: { clusterName: 'prod-swarm' },
      ...overrides.docker,
    },
    ...overrides,
  };
}

function makeSwarmConfig(overrides: Partial<Resource> = {}): Resource {
  return {
    id: 'docker-config:1',
    type: 'docker-config',
    name: 'nginx_conf',
    displayName: 'nginx_conf',
    platformId: 'mgr-1',
    platformType: 'docker',
    sourceType: 'agent',
    status: 'online',
    lastSeen: FIXED_NOW,
    docker: {
      hostname: 'swarm-mgr-1',
      hostSourceId: 'mgr-1',
      configId: 'cfg-1',
      configName: 'nginx_conf',
      swarm: { clusterName: 'prod-swarm' },
      ...overrides.docker,
    },
    ...overrides,
  };
}

describe('Docker Swarm stale-sources banner', () => {
  beforeEach(() => {
    vi.useFakeTimers();
    vi.setSystemTime(FIXED_NOW);
  });

  afterEach(() => {
    vi.useRealTimers();
  });

  it('renders one unified live-ticking banner across all five Swarm tables and reacts to per-table filters', () => {
    const services = [
      makeSwarmService({
        id: 'svc-stale-1',
        name: 'checkout-api',
        docker: { hostname: 'mgr-london', hostSourceId: 'h-lon', serviceName: 'checkout-api' },
        sourceStatus: {
          docker: { status: 'stale', lastSeen: '2026-12-05T11:18:00.000Z' },
          agent: { status: 'online', lastSeen: '2026-12-05T11:59:55.000Z' },
        },
      }),
      makeSwarmService({
        id: 'svc-fresh',
        name: 'billing-api',
        docker: { hostname: 'mgr-fresh', hostSourceId: 'h-fresh', serviceName: 'billing-api' },
        sourceStatus: { docker: { status: 'online', lastSeen: '2026-12-05T11:59:55.000Z' } },
      }),
    ];
    const tasks = [
      makeSwarmTask({
        id: 'task-stale-1',
        name: 'checkout-api.1',
        docker: { hostname: 'mgr-nyc', hostSourceId: 'h-nyc', serviceName: 'checkout-api' },
        sourceStatus: { docker: { status: 'stale', lastSeen: '2026-12-05T11:42:00.000Z' } },
      }),
    ];
    const nodes = [
      makeSwarmNode({
        id: 'node-stale-1',
        name: 'worker-eu-1',
        docker: { hostname: 'mgr-fra', hostSourceId: 'h-fra', nodeName: 'worker-eu-1' },
        sourceStatus: { docker: { status: 'stale', lastSeen: '2026-12-05T11:49:00.000Z' } },
      }),
    ];
    const secrets = [
      makeSwarmSecret({
        id: 'sec-stale-1',
        name: 'stripe_key',
        docker: { hostname: 'mgr-tok', hostSourceId: 'h-tok', secretName: 'stripe_key' },
        health: {
          verdict: 'stale',
          reasons: [{ code: 'telemetry_stale', detail: '9m' }],
        },
        sourceStatus: {
          docker: {
            status: 'stale',
            lastSeen: '0001-01-01T00:00:00Z',
          },
        },
      }),
      makeSwarmSecret({
        id: 'sec-err-1',
        name: 'vault_token',
        docker: { hostname: 'mgr-syd', hostSourceId: 'h-syd', secretName: 'vault_token' },
        sourceStatus: {
          docker: {
            status: 'error',
            lastSeen: '0001-01-01T00:00:00Z',
            error: 'docker daemon unreachable',
          },
        },
      }),
    ];
    const configs = [
      makeSwarmConfig({
        id: 'cfg-stale-1',
        name: 'caddy_v2',
        docker: { hostname: 'mgr-london', hostSourceId: 'h-lon', configName: 'caddy_v2' },
        sourceStatus: { docker: { status: 'stale', lastSeen: '2026-12-05T11:30:00.000Z' } },
      }),
    ];

    const identities = buildDockerHostIdentities([]);
    render(() => (
      <DockerHostIdentitiesProvider value={() => identities}>
        <DockerServicesTable
          resources={services}
          emptyIcon={emptyIcon}
          emptyTitle="No services"
          emptyDescription="Empty"
        />
        <DockerTasksTable
          resources={tasks}
          emptyIcon={emptyIcon}
          emptyTitle="No tasks"
          emptyDescription="Empty"
        />
        <DockerSwarmNodesTable
          resources={nodes}
          emptyIcon={emptyIcon}
          emptyTitle="No nodes"
          emptyDescription="Empty"
        />
        <DockerSecretsTable
          resources={secrets}
          emptyIcon={emptyIcon}
          emptyTitle="No secrets"
          emptyDescription="Empty"
        />
        <DockerConfigsTable
          resources={configs}
          emptyIcon={emptyIcon}
          emptyTitle="No configs"
          emptyDescription="Empty"
        />
      </DockerHostIdentitiesProvider>
    ));

    const collectionBanners = screen.getAllByTestId('docker-swarm-collection-error-banner');
    expect(collectionBanners).toHaveLength(1);
    expect(collectionBanners[0]).toHaveAttribute('role', 'status');
    expect(collectionBanners[0]).toHaveTextContent('Some Docker Swarm collections failed.');
    expect(screen.getByTestId('docker-swarm-collection-error-banner-detail')).toHaveTextContent(
      'Last Docker reading: mgr-syd (no reading time reported).',
    );

    const banners = screen.getAllByTestId('docker-swarm-stale-banner');
    expect(banners).toHaveLength(1);
    expect(banners[0]).toHaveAttribute('role', 'status');
    expect(banners[0]).toHaveTextContent('Some Docker Swarm readings are stale.');

    const detail = screen.getByTestId('docker-swarm-stale-banner-detail');
    expect(detail).toHaveAttribute('aria-live', 'off');
    expect(detail).toHaveTextContent(
      'Last Docker reading: mgr-london 42 mins ago, mgr-nyc 18 mins ago, mgr-fra 11 mins ago and 1 more host.',
    );

    vi.advanceTimersByTime(60_000);
    expect(detail).toHaveTextContent(
      'Last Docker reading: mgr-london 43 mins ago, mgr-nyc 19 mins ago, mgr-fra 12 mins ago and 1 more host.',
    );

    // Filtering Services down to 0 matches must keep both unified banners visible
    // for the remaining stale/failed rows in Tasks, Nodes, Secrets, and Configs.
    const servicesSearch = screen.getByPlaceholderText('Search Swarm services');
    fireEvent.input(servicesSearch, { target: { value: 'does-not-exist' } });
    expect(screen.getAllByTestId('docker-swarm-collection-error-banner')).toHaveLength(1);
    expect(screen.getAllByTestId('docker-swarm-stale-banner')).toHaveLength(1);
    expect(screen.getByTestId('docker-swarm-stale-banner-detail')).toHaveTextContent(
      'Last Docker reading: mgr-london 31 mins ago, mgr-nyc 19 mins ago, mgr-fra 12 mins ago and 1 more host.',
    );

    // Filtering out the remaining stale/failed rows hides both banners cleanly.
    fireEvent.input(screen.getByPlaceholderText('Search Swarm tasks'), {
      target: { value: 'none' },
    });
    fireEvent.input(screen.getByPlaceholderText('Search Swarm nodes'), {
      target: { value: 'none' },
    });
    fireEvent.input(screen.getByPlaceholderText('Search Swarm secrets'), {
      target: { value: 'none' },
    });
    fireEvent.input(screen.getByPlaceholderText('Search Swarm configs'), {
      target: { value: 'none' },
    });
    expect(screen.queryByTestId('docker-swarm-collection-error-banner')).not.toBeInTheDocument();
    expect(screen.queryByTestId('docker-swarm-stale-banner')).not.toBeInTheDocument();
  });

  it('hands banner ownership to the earliest active Swarm section when Services is absent or unmounts', () => {
    const [showServices, setShowServices] = createSignal(false);
    const service = makeSwarmService({
      id: 'svc-1',
      docker: { hostname: 'mgr-alpha', hostSourceId: 'h-a' },
      sourceStatus: { docker: { status: 'stale', lastSeen: '2026-12-05T11:45:00.000Z' } },
    });
    const node = makeSwarmNode({
      id: 'node-1',
      docker: { hostname: 'mgr-beta', hostSourceId: 'h-b' },
      sourceStatus: { docker: { status: 'stale', lastSeen: '2026-12-05T11:50:00.000Z' } },
    });
    const config = makeSwarmConfig({
      id: 'cfg-1',
      docker: { hostname: 'mgr-gamma', hostSourceId: 'h-c' },
      sourceStatus: { docker: { status: 'stale', lastSeen: '2026-12-05T11:52:00.000Z' } },
    });

    const identities = buildDockerHostIdentities([]);
    render(() => (
      <DockerHostIdentitiesProvider value={() => identities}>
        <Show when={showServices()}>
          <DockerServicesTable
            resources={[service]}
            emptyIcon={emptyIcon}
            emptyTitle="No services"
            emptyDescription="Empty"
          />
        </Show>
        <DockerSwarmNodesTable
          resources={[node]}
          emptyIcon={emptyIcon}
          emptyTitle="No nodes"
          emptyDescription="Empty"
        />
        <DockerConfigsTable
          resources={[config]}
          emptyIcon={emptyIcon}
          emptyTitle="No configs"
          emptyDescription="Empty"
        />
      </DockerHostIdentitiesProvider>
    ));

    expect(screen.getAllByTestId('docker-swarm-stale-banner')).toHaveLength(1);
    expect(screen.getByTestId('docker-swarm-stale-banner-detail')).toHaveTextContent(
      'Last Docker reading: mgr-beta 10 mins ago and mgr-gamma 8 mins ago.',
    );

    setShowServices(true);
    expect(screen.getAllByTestId('docker-swarm-stale-banner')).toHaveLength(1);
    expect(screen.getByTestId('docker-swarm-stale-banner-detail')).toHaveTextContent(
      'Last Docker reading: mgr-alpha 15 mins ago, mgr-beta 10 mins ago and mgr-gamma 8 mins ago.',
    );

    setShowServices(false);
    expect(screen.getAllByTestId('docker-swarm-stale-banner')).toHaveLength(1);
    expect(screen.getByTestId('docker-swarm-stale-banner-detail')).toHaveTextContent(
      'Last Docker reading: mgr-beta 10 mins ago and mgr-gamma 8 mins ago.',
    );
  });

  it('renders cleanly standalone outside DockerHostIdentitiesProvider and stays hidden when all rows are fresh', () => {
    const staleNode = makeSwarmNode({
      id: 'node-solo-stale',
      docker: { hostname: 'mgr-solo', hostSourceId: 'h-solo' },
      sourceStatus: { docker: { status: 'stale', lastSeen: '2026-12-05T11:48:00.000Z' } },
    });
    const freshNode = makeSwarmNode({
      id: 'node-solo-fresh',
      docker: { hostname: 'mgr-ok', hostSourceId: 'h-ok' },
      sourceStatus: { docker: { status: 'online', lastSeen: '2026-12-05T11:59:55.000Z' } },
    });

    const { unmount } = render(() => (
      <DockerSwarmNodesTable
        resources={[staleNode]}
        emptyIcon={emptyIcon}
        emptyTitle="No nodes"
        emptyDescription="Empty"
      />
    ));

    expect(screen.getByTestId('docker-swarm-stale-banner-detail')).toHaveTextContent(
      'Last Docker reading: mgr-solo 12 mins ago.',
    );
    unmount();

    render(() => (
      <DockerSwarmNodesTable
        resources={[freshNode]}
        emptyIcon={emptyIcon}
        emptyTitle="No nodes"
        emptyDescription="Empty"
      />
    ));
    expect(screen.queryByTestId('docker-swarm-stale-banner')).not.toBeInTheDocument();
  });

  it('disambiguates duplicate Swarm manager hostnames and falls back to clusterName when hostname is absent', () => {
    const hostA = makeSwarmHost({
      id: 'docker:mgr-a',
      name: 'swarm-mgr',
      docker: { hostname: 'swarm-mgr', hostSourceId: 'proxmox-lxc-docker:pve-a:node1:101' },
    });
    const hostB = makeSwarmHost({
      id: 'docker:mgr-b',
      name: 'swarm-mgr',
      docker: { hostname: 'swarm-mgr', hostSourceId: 'proxmox-lxc-docker:pve-b:node2:202' },
    });
    const identities = buildDockerHostIdentities([hostA, hostB]);

    const svcA = makeSwarmService({
      id: 'svc-a',
      docker: { hostname: 'swarm-mgr', hostSourceId: 'proxmox-lxc-docker:pve-a:node1:101' },
      sourceStatus: { docker: { status: 'stale', lastSeen: '2026-12-05T11:40:00.000Z' } },
    });
    const svcB = makeSwarmService({
      id: 'svc-b',
      docker: { hostname: 'swarm-mgr', hostSourceId: 'proxmox-lxc-docker:pve-b:node2:202' },
      sourceStatus: { docker: { status: 'stale', lastSeen: '2026-12-05T11:50:00.000Z' } },
    });
    const clusterOnlyTask = makeSwarmTask({
      id: 'task-cluster-only',
      docker: {
        hostname: '',
        hostSourceId: '',
        swarm: { clusterName: 'edge-swarm' },
      },
      sourceStatus: { docker: { status: 'stale', lastSeen: '2026-12-05T11:55:00.000Z' } },
    });

    const summary = summarizeStaleDockerSources([svcB, clusterOnlyTask, svcA], identities);
    expect(summary.staleCount).toBe(3);
    expect(summary.items.map((item) => item.name)).toEqual([
      'swarm-mgr (pve-a)',
      'swarm-mgr (pve-b)',
      'edge-swarm',
    ]);
  });
});
