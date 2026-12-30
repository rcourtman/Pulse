import { Route, Router } from '@solidjs/router';
import { cleanup, fireEvent, render, screen, waitFor } from '@solidjs/testing-library';
import { createSignal } from 'solid-js';
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest';
import type { Resource } from '@/types/resource';
import { KubernetesPageSurface } from '../KubernetesPageSurface';

// Generated Kubernetes names render as a truncating head and a kept tail, so
// the full name is the text of the name wrapper rather than of one text node.
const kubernetesName =
  (name: string) =>
  (_content: string, element: Element | null): boolean =>
    element?.hasAttribute('data-kubernetes-name') === true && element.textContent === name;

// URL-backed shared-toolbar filters: the workloads / services / configuration
// tabs read search (q) and status from the URL so bookmarks capture -term
// exclusions, mirroring the Docker containers table. These tests render the
// real surface with a real router; only the data hooks are mocked.

const mockUseUnifiedResources = vi.fn();
const mockVersionInfo = vi.hoisted(() => vi.fn());

vi.mock('@/hooks/useUnifiedResources', () => ({
  useUnifiedResources: (...args: unknown[]) => mockUseUnifiedResources(...args),
}));

// The overview names nodes that are not Ready through the real nodes table.
vi.mock('@/contexts/appRuntime', () => ({
  useWebSocket: () => ({ activeAlerts: [] }),
}));

vi.mock('@/stores/alertsActivation', () => ({
  useAlertsActivation: () => ({
    detectionEnabled: () => true,
    getMetricThresholds: () => ({ warning: 80, critical: 85 }),
  }),
}));

vi.mock('@/stores/updates', () => ({
  updateStore: {
    versionInfo: mockVersionInfo,
  },
}));

const makeResource = (resource: Partial<Resource> & Pick<Resource, 'id' | 'type'>): Resource => ({
  name: resource.id,
  displayName: resource.id,
  platformId: 'cluster-1',
  platformType: 'kubernetes',
  sourceType: 'agent',
  sources: ['kubernetes'],
  status: 'online',
  lastSeen: 1_700_000_000_000,
  kubernetes: {
    clusterId: 'cluster-1',
    clusterName: 'Cluster 1',
    namespace: 'default',
  },
  ...resource,
});

const setResources = (resources: Resource[]) => {
  mockUseUnifiedResources.mockReturnValue({
    resources: () => resources,
    loading: () => false,
    error: () => null,
    refetch: vi.fn(),
  });
};

const renderSurfaceAt = (url: string) => {
  window.history.pushState({}, '', url);
  return render(() => (
    <Router>
      <Route path="/kubernetes/:section?" component={KubernetesPageSurface} />
    </Router>
  ));
};

afterEach(() => {
  cleanup();
  vi.clearAllMocks();
});

beforeEach(() => {
  mockVersionInfo.mockReturnValue(undefined);
  window.history.pushState({}, '', '/kubernetes');
});

describe('Kubernetes URL-backed shared toolbar filters', () => {
  it('keeps routine workload attention compact and local to the workload toolbar', () => {
    setResources([
      makeResource({ id: 'cluster-1', type: 'k8s-cluster' }),
      makeResource({
        id: 'pending-pod',
        type: 'pod',
        kubernetes: {
          clusterId: 'cluster-1',
          clusterName: 'Cluster 1',
          namespace: 'default',
          podPhase: 'Pending',
        },
      }),
    ]);

    renderSurfaceAt('/kubernetes/overview');

    expect(screen.queryByRole('region', { name: 'Kubernetes attention' })).not.toBeInTheDocument();
    expect(
      screen
        .getAllByRole('status')
        .find((status) => status.textContent?.includes('1 workload needs attention')),
    ).toBeInTheDocument();
    expect(screen.getByRole('link', { name: 'Review' })).toHaveAttribute(
      'href',
      '/kubernetes/workloads?status=degraded',
    );
  });

  it('surfaces node availability in the clusters table when a node is not ready', () => {
    setResources([
      makeResource({ id: 'cluster-1', type: 'k8s-cluster' }),
      makeResource({
        id: 'unavailable-node',
        type: 'k8s-node',
        kubernetes: {
          clusterId: 'cluster-1',
          clusterName: 'Cluster 1',
          nodeName: 'unavailable-node',
          ready: false,
        },
      }),
    ]);

    renderSurfaceAt('/kubernetes/overview');

    // The dedicated attention banner was folded into the canonical tables:
    // node availability now reads as a warning-toned ready/total ratio on the
    // cluster row instead of a standalone summary region.
    expect(screen.queryByRole('region', { name: 'Kubernetes attention' })).not.toBeInTheDocument();
    // The node itself is named once, in the attention table above the clusters.
    expect(screen.getByText('Nodes needing attention')).toBeInTheDocument();
    expect(
      document.querySelector(
        '[data-kubernetes-nodes-needing-attention] [data-kubernetes-node-row]',
      ),
    ).not.toBeNull();
    const clusterRow = screen
      .getAllByText('Cluster 1')
      .map((cell) => cell.closest('tr'))
      .find((row) => !row?.hasAttribute('data-kubernetes-node-row'))!;
    expect(clusterRow).not.toBeNull();
    expect(clusterRow).toHaveTextContent('0/1');
    const degradedCount = clusterRow!.querySelector('.text-amber-700');
    expect(degradedCount).not.toBeNull();
    expect(degradedCount).toHaveTextContent('0');
  });

  it('applies the URL search filter, including -term exclusions, on the workloads tab', () => {
    setResources([
      makeResource({ id: 'checkout-api', type: 'k8s-deployment' }),
      makeResource({ id: 'cache-worker', type: 'k8s-deployment' }),
    ]);

    renderSurfaceAt('/kubernetes/workloads?q=-cache');

    expect(screen.getByText('checkout-api')).toBeInTheDocument();
    expect(screen.queryByText('cache-worker')).not.toBeInTheDocument();
  });

  it('opens one node from a link, and shows all of them after a reset', async () => {
    setResources([
      makeResource({ id: 'worker-1', type: 'k8s-node' }),
      makeResource({ id: 'worker-2', type: 'k8s-node', status: 'offline' }),
    ]);

    renderSurfaceAt('/kubernetes/nodes?q=worker-2&status=offline');

    const rows = () => document.querySelectorAll('[data-kubernetes-node-row]');
    expect(rows()).toHaveLength(1);
    expect(rows()[0]).toHaveTextContent('worker-2');

    fireEvent.click(screen.getByRole('button', { name: /reset|clear filters/i }));
    await waitFor(() => expect(rows()).toHaveLength(2));
    expect(window.location.search).toBe('');
  });

  it('applies the URL status filter on the workloads tab', () => {
    setResources([
      makeResource({ id: 'checkout-api', type: 'k8s-deployment', status: 'online' }),
      makeResource({ id: 'batch-runner', type: 'k8s-deployment', status: 'offline' }),
    ]);

    renderSurfaceAt('/kubernetes/workloads?status=offline');

    expect(screen.getByText('batch-runner')).toBeInTheDocument();
    expect(screen.queryByText('checkout-api')).not.toBeInTheDocument();
  });

  it('applies the URL cluster filter across workload sections', () => {
    setResources([
      makeResource({
        id: 'west-api',
        type: 'k8s-deployment',
        kubernetes: { clusterId: 'cluster-west', clusterName: 'West', namespace: 'prod' },
      }),
      makeResource({
        id: 'east-api',
        type: 'k8s-deployment',
        kubernetes: { clusterId: 'cluster-east', clusterName: 'East', namespace: 'prod' },
      }),
      makeResource({
        id: 'west-pod',
        type: 'pod',
        kubernetes: { clusterId: 'cluster-west', clusterName: 'West', namespace: 'prod' },
      }),
      makeResource({
        id: 'east-pod',
        type: 'pod',
        kubernetes: { clusterId: 'cluster-east', clusterName: 'East', namespace: 'prod' },
      }),
    ]);

    renderSurfaceAt('/kubernetes/workloads?cluster=cluster-west');

    expect(screen.getByText('west-api')).toBeInTheDocument();
    expect(screen.getByText(kubernetesName('west-pod'))).toBeInTheDocument();
    expect(screen.queryByText('east-api')).not.toBeInTheDocument();
    expect(screen.queryByText(kubernetesName('east-pod'))).not.toBeInTheDocument();
  });

  it('scopes the Overview workload inventory when a cluster name is selected', async () => {
    setResources([
      makeResource({
        id: 'cluster-west',
        type: 'k8s-cluster',
        name: 'West',
        kubernetes: { clusterId: 'cluster-west', clusterName: 'West' },
      }),
      makeResource({
        id: 'cluster-east',
        type: 'k8s-cluster',
        name: 'East',
        kubernetes: { clusterId: 'cluster-east', clusterName: 'East' },
      }),
      makeResource({
        id: 'west-api',
        type: 'k8s-deployment',
        kubernetes: { clusterId: 'cluster-west', clusterName: 'West', namespace: 'prod' },
      }),
      makeResource({
        id: 'east-api',
        type: 'k8s-deployment',
        kubernetes: { clusterId: 'cluster-east', clusterName: 'East', namespace: 'prod' },
      }),
    ]);

    renderSurfaceAt('/kubernetes/overview');
    fireEvent.click(screen.getByRole('button', { name: 'Show workloads for West' }));

    await waitFor(() => expect(window.location.search).toBe('?cluster=cluster-west'));
    expect(screen.getByText('west-api')).toBeInTheDocument();
    expect(screen.queryByText('east-api')).not.toBeInTheDocument();
  });

  it('restores a bookmarked cluster and toggles scope without losing the shared search', async () => {
    setResources([
      makeResource({
        id: 'cluster-west',
        type: 'k8s-cluster',
        name: 'West',
        kubernetes: { clusterId: 'cluster-west', clusterName: 'West' },
      }),
      makeResource({
        id: 'cluster-east',
        type: 'k8s-cluster',
        name: 'East',
        kubernetes: { clusterId: 'cluster-east', clusterName: 'East' },
      }),
      makeResource({
        id: 'west-api',
        type: 'k8s-deployment',
        kubernetes: { clusterId: 'cluster-west', clusterName: 'West', namespace: 'prod' },
      }),
      makeResource({
        id: 'east-api',
        type: 'k8s-deployment',
        kubernetes: { clusterId: 'cluster-east', clusterName: 'East', namespace: 'prod' },
      }),
    ]);

    renderSurfaceAt('/kubernetes/overview?cluster=cluster-west&namespace=prod&q=-cache');

    const west = screen.getByRole('button', { name: 'Show workloads for West' });
    const east = screen.getByRole('button', { name: 'Show workloads for East' });
    expect(west).toHaveAttribute('aria-pressed', 'true');
    expect(east).toHaveAttribute('aria-pressed', 'false');
    expect(screen.queryByText('east-api')).not.toBeInTheDocument();

    fireEvent.click(west);
    await waitFor(() => expect(window.location.search).toBe('?q=-cache'));
    expect(west).toHaveAttribute('aria-pressed', 'false');
    expect(screen.getByText('east-api')).toBeInTheDocument();

    fireEvent.click(east);
    await waitFor(() => {
      expect(new URLSearchParams(window.location.search).get('cluster')).toBe('cluster-east');
      expect(east).toHaveAttribute('aria-pressed', 'true');
    });
    expect(new URLSearchParams(window.location.search).get('namespace')).toBeNull();
    expect(new URLSearchParams(window.location.search).get('q')).toBe('-cache');
    expect(west).toHaveAttribute('aria-pressed', 'false');
    expect(screen.queryByText('west-api')).not.toBeInTheDocument();
    expect(screen.getByText('east-api')).toBeInTheDocument();
  });

  it('scopes to the cluster when a link names it by its Pulse resource id', () => {
    const inCluster = (id: string, type: Resource['type'], cluster: string) =>
      makeResource({
        id,
        type,
        kubernetes: { clusterId: `k8s-${cluster}`, clusterName: cluster, namespace: 'prod' },
      });
    setResources([
      inCluster('k8s-cluster-bf822f63', 'k8s-cluster', 'west'),
      inCluster('k8s-cluster-0a4be1d7', 'k8s-cluster', 'east'),
      inCluster('west-api', 'k8s-deployment', 'west'),
      inCluster('east-api', 'k8s-deployment', 'east'),
    ]);

    renderSurfaceAt('/kubernetes/overview?cluster=k8s-cluster-bf822f63');

    expect(screen.getByRole('button', { name: 'Show workloads for west' })).toHaveAttribute(
      'aria-pressed',
      'true',
    );
    expect(screen.getByText('west-api')).toBeInTheDocument();
    expect(screen.queryByText('east-api')).not.toBeInTheDocument();
  });

  it('applies the URL search filter on the services tab', () => {
    setResources([
      makeResource({ id: 'checkout-svc', type: 'k8s-service' }),
      makeResource({ id: 'cache-svc', type: 'k8s-service' }),
    ]);

    renderSurfaceAt('/kubernetes/services?q=-cache');

    expect(screen.getByText('checkout-svc')).toBeInTheDocument();
    expect(screen.queryByText('cache-svc')).not.toBeInTheDocument();
  });

  it.each([
    ['storage', 'k8s-persistent-volume-claim'],
    ['events', 'k8s-event'],
  ] as const)('applies and clears the URL search filter on the %s tab', async (tab, type) => {
    setResources([
      makeResource({ id: 'postgres-data', type }),
      makeResource({ id: 'media-library', type }),
    ]);

    renderSurfaceAt(`/kubernetes/${tab}?q=postgres-data`);

    expect(
      screen.getByRole('button', { name: 'Expand details for postgres-data' }),
    ).toBeInTheDocument();
    expect(
      screen.queryByRole('button', { name: 'Expand details for media-library' }),
    ).not.toBeInTheDocument();

    fireEvent.click(screen.getByRole('button', { name: 'Remove search term postgres-data' }));
    await waitFor(() => expect(window.location.search).toBe(''));
    expect(
      screen.getByRole('button', { name: 'Expand details for media-library' }),
    ).toBeInTheDocument();
  });

  it('applies the URL search filter on the configuration tab', () => {
    setResources([
      makeResource({ id: 'app-settings', type: 'k8s-configmap' }),
      makeResource({ id: 'cache-settings', type: 'k8s-configmap' }),
    ]);

    renderSurfaceAt('/kubernetes/config?q=-cache');

    expect(screen.getByText('app-settings')).toBeInTheDocument();
    expect(screen.queryByText('cache-settings')).not.toBeInTheDocument();
  });

  it('clears search, status, cluster, and namespace in one navigation on reset', async () => {
    setResources([
      makeResource({
        id: 'checkout-api',
        type: 'k8s-deployment',
        kubernetes: { clusterId: 'cluster-1', clusterName: 'Cluster 1', namespace: 'prod' },
      }),
      makeResource({
        id: 'cache-worker',
        type: 'k8s-deployment',
        status: 'offline',
        kubernetes: { clusterId: 'cluster-1', clusterName: 'Cluster 1', namespace: 'staging' },
      }),
    ]);

    renderSurfaceAt(
      '/kubernetes/workloads?q=-cache&status=offline&cluster=cluster-1&namespace=prod',
    );

    fireEvent.click(screen.getByLabelText('Clear filters'));

    // A multi-write reset would leave earlier-cleared params resurrected by
    // later writes (each merges against the pre-navigation URL); the settled
    // URL must lose all four params.
    await waitFor(() => expect(window.location.search).toBe(''));
    expect(screen.getByText('checkout-api')).toBeInTheDocument();
    expect(screen.getByText('cache-worker')).toBeInTheDocument();
  });

  it('hides zero-match stacked workload tables when filtering by status or search and shows one empty state on zero total matches', () => {
    setResources([
      makeResource({ id: 'cluster-1', type: 'k8s-cluster' }),
      makeResource({
        id: 'web-frontend',
        name: 'web-frontend',
        type: 'k8s-deployment',
        status: 'online',
        kubernetes: { clusterId: 'cluster-1', clusterName: 'Cluster 1', namespace: 'apps' },
      }),
      makeResource({
        id: 'worker-crash',
        name: 'worker-crash',
        type: 'pod',
        status: 'degraded',
        kubernetes: {
          clusterId: 'cluster-1',
          clusterName: 'Cluster 1',
          namespace: 'apps',
          podPhase: 'CrashLoopBackOff',
        },
      }),
    ]);

    renderSurfaceAt('/kubernetes/workloads?status=degraded');

    expect(screen.getByText(kubernetesName('worker-crash'))).toBeInTheDocument();
    expect(screen.queryByText('No deployments reported')).not.toBeInTheDocument();
    expect(screen.queryByText('web-frontend')).not.toBeInTheDocument();

    cleanup();
    renderSurfaceAt('/kubernetes/workloads?q=definitely-does-not-exist');
    expect(screen.getByText('No workloads match current filters')).toBeInTheDocument();
    expect(screen.getByRole('button', { name: 'Reset filters' })).toBeInTheDocument();
  });

  it('preserves active cluster and namespace scope in the Overview Review degraded link', () => {
    setResources([
      makeResource({ id: 'cluster-1', type: 'k8s-cluster' }),
      makeResource({
        id: 'pending-pod',
        type: 'pod',
        status: 'degraded',
        kubernetes: {
          clusterId: 'cluster-1',
          clusterName: 'Cluster 1',
          namespace: 'apps',
          podPhase: 'Pending',
        },
      }),
    ]);

    renderSurfaceAt('/kubernetes/overview?cluster=cluster-1&namespace=apps');

    expect(screen.getByRole('link', { name: 'Review' })).toHaveAttribute(
      'href',
      '/kubernetes/workloads?cluster=cluster-1&namespace=apps&status=degraded',
    );
  });

  it.each(['worker', '-batch', 'api+db&cache=#1 -batch'])(
    'reviews only the workloads counted for the current search %s',
    async (query) => {
      setResources([
        makeResource({ id: 'cluster-1', type: 'k8s-cluster' }),
        ...['west-worker', 'east-batch'].map((id) =>
          makeResource({
            id,
            type: 'pod',
            status: 'degraded',
            kubernetes: {
              clusterId: 'cluster-1',
              namespace: 'apps',
              podPhase: 'Pending',
              podMessage: 'api+db&cache=#1',
            },
          }),
        ),
      ]);
      renderSurfaceAt('/kubernetes/overview?cluster=cluster-1&namespace=apps&status=online');

      fireEvent.input(screen.getByRole('textbox', { name: 'Search workload inventory' }), {
        target: { value: query },
      });
      expect(await screen.findByText('1 workload needs attention')).toBeInTheDocument();
      fireEvent.click(screen.getByRole('link', { name: 'Review' }));

      await waitFor(() => expect(window.location.pathname).toBe('/kubernetes/workloads'));
      expect(Object.fromEntries(new URLSearchParams(window.location.search))).toEqual({
        cluster: 'cluster-1',
        namespace: 'apps',
        q: query,
        status: 'degraded',
      });
      expect(screen.getByText(kubernetesName('west-worker'))).toBeInTheDocument();
      expect(screen.queryByText(kubernetesName('east-batch'))).not.toBeInTheDocument();
    },
  );

  it('keeps the counted kind when reviewing mixed workloads and clears it with the other filters', async () => {
    const kubernetes = { clusterId: 'cluster-1', namespace: 'apps', message: 'api+db&cache=#1' };
    setResources([
      makeResource({ id: 'cluster-1', type: 'k8s-cluster' }),
      makeResource({ id: 'web', type: 'k8s-deployment', status: 'degraded', kubernetes }),
      makeResource({ id: 'worker', type: 'pod', status: 'offline', kubernetes }),
      makeResource({ id: 'batch', type: 'pod', status: 'degraded', kubernetes }),
    ]);
    const q = 'api+db&cache=#1 -batch';
    const params = new URLSearchParams({ cluster: 'cluster-1', namespace: 'apps', q });
    renderSurfaceAt('/kubernetes/overview?' + params);

    expect(screen.getByText('2 workloads need attention')).toBeInTheDocument();
    const pods = screen.getByRole('option', { name: 'Kind: Pods' }) as HTMLOptionElement;
    fireEvent.change(screen.getByRole('combobox', { name: 'Filter' }), {
      target: { value: pods.value },
    });
    expect(await screen.findByText('1 workload needs attention')).toBeInTheDocument();
    fireEvent.click(screen.getByRole('link', { name: 'Review' }));

    await waitFor(() => expect(window.location.pathname).toBe('/kubernetes/workloads'));
    expect(Object.fromEntries(new URLSearchParams(window.location.search))).toEqual({
      cluster: 'cluster-1',
      namespace: 'apps',
      q,
      kind: 'pods',
      status: 'degraded',
    });
    expect(screen.getByText(kubernetesName('worker'))).toBeInTheDocument();
    expect(screen.queryByText('web')).not.toBeInTheDocument();
    expect(screen.queryByText(kubernetesName('batch'))).not.toBeInTheDocument();

    fireEvent.click(screen.getByRole('button', { name: 'Clear filters' }));
    await waitFor(() => expect(window.location.search).toBe(''));
    expect(screen.getByText('web')).toBeInTheDocument();
    expect(screen.getByText(kubernetesName('batch'))).toBeInTheDocument();
  });

  it('keeps a saved kind with no matches until reset and ignores unknown kinds', async () => {
    setResources([
      makeResource({ id: 'cluster-1', type: 'k8s-cluster' }),
      makeResource({ id: 'web', type: 'k8s-deployment', status: 'degraded' }),
    ]);
    renderSurfaceAt('/kubernetes/workloads?kind=pods');
    expect(screen.getByText('No workloads match current filters')).toBeInTheDocument();
    fireEvent.click(screen.getByRole('button', { name: 'Reset filters' }));
    expect(await screen.findByText('web')).toBeInTheDocument();
    expect(window.location.search).toBe('');

    cleanup();
    renderSurfaceAt('/kubernetes/overview?kind=unknown');
    expect(screen.getByText('web')).toBeInTheDocument();
    expect(screen.getByRole('link', { name: 'Review' })).toHaveAttribute(
      'href',
      '/kubernetes/workloads?status=degraded',
    );
  });

  it('offers scope filters that become available after the page is open', () => {
    const deployment = (id: string, namespace: string) =>
      makeResource({
        id,
        type: 'k8s-deployment',
        kubernetes: { clusterId: 'cluster-1', clusterName: 'Cluster 1', namespace },
      });
    const cluster = makeResource({ id: 'cluster-1', type: 'k8s-cluster' });
    const [resources, updateResources] = createSignal([cluster, deployment('web', 'apps')]);
    mockUseUnifiedResources.mockReturnValue({
      resources,
      loading: () => false,
      error: () => null,
      refetch: vi.fn(),
    });

    renderSurfaceAt('/kubernetes/workloads');
    expect(screen.queryByRole('combobox', { name: 'Filter' })).not.toBeInTheDocument();

    updateResources([cluster, deployment('web', 'apps'), deployment('db', 'data')]);
    expect(screen.getByRole('option', { name: 'Namespace: data' })).toBeInTheDocument();

    updateResources([cluster, deployment('web', 'apps')]);
    expect(screen.queryByRole('combobox', { name: 'Filter' })).not.toBeInTheDocument();
  });

  it('offers a Kind scope filter on Workloads when multiple workload kinds exist', async () => {
    setResources([
      makeResource({ id: 'cluster-1', type: 'k8s-cluster' }),
      makeResource({
        id: 'web-frontend',
        type: 'k8s-deployment',
        kubernetes: { clusterId: 'cluster-1', clusterName: 'Cluster 1', namespace: 'apps' },
      }),
      makeResource({
        id: 'worker-pod',
        type: 'pod',
        kubernetes: { clusterId: 'cluster-1', clusterName: 'Cluster 1', namespace: 'apps' },
      }),
    ]);

    renderSurfaceAt('/kubernetes/workloads');

    const addFilter = screen.getByRole('combobox', { name: 'Filter' });
    const podsOption = screen.getByRole('option', { name: 'Kind: Pods' }) as HTMLOptionElement;
    fireEvent.change(addFilter, { target: { value: podsOption.value } });

    await waitFor(() => expect(window.location.search).toBe('?kind=pods'));
    expect(screen.getByText(kubernetesName('worker-pod'))).toBeInTheDocument();
    expect(screen.queryByText('web-frontend')).not.toBeInTheDocument();

    fireEvent.click(screen.getByRole('button', { name: 'Remove Kind filter' }));
    await waitFor(() => expect(window.location.search).toBe(''));
    expect(screen.getByText('web-frontend')).toBeInTheDocument();
  });
});
