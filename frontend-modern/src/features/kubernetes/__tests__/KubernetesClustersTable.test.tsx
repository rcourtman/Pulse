import { cleanup, fireEvent, render, screen, within } from '@solidjs/testing-library';
import { createSignal } from 'solid-js';
import { afterEach, describe, expect, it, vi } from 'vitest';

import type { Resource } from '@/types/resource';
import { KubernetesClustersTable } from '../KubernetesClustersTable';

vi.mock('@/contexts/appRuntime', async (importOriginal) => ({
  ...(await importOriginal<typeof import('@/contexts/appRuntime')>()),
  useWebSocket: () => ({ activeAlerts: {} }),
}));

vi.mock('@/api/resources', () => ({
  ResourceAPI: {
    getFacetBundle: vi.fn().mockResolvedValue({
      capabilities: [],
      relationships: [],
      recentChanges: [],
    }),
  },
}));

vi.mock('@/components/shared/responsive', () => ({
  ResponsiveMetricCell: () => <div data-testid="responsive-metric-cell" />,
}));

vi.mock('@/components/Workloads/StackedMemoryBar', () => ({
  StackedMemoryBar: () => <div data-testid="stacked-memory-bar" />,
}));

const makeClusterResource = (overrides: Partial<Resource> = {}): Resource => ({
  id: 'cluster:prod-west',
  name: 'prod-west',
  displayName: 'prod-west',
  platformId: 'homelab',
  platformType: 'kubernetes',
  sourceType: 'hybrid',
  status: 'online',
  type: 'k8s-cluster',
  lastSeen: 1_700_000_000_000,
  cpu: { current: 42 },
  memory: { total: 32_000, used: 20_000, free: 12_000, current: 62.5 },
  kubernetes: {
    clusterId: 'prod-west',
    clusterName: 'prod-west',
    context: 'prod-west-admin',
    version: 'v1.31.3',
    server: 'https://prod-west.example.invalid',
  },
  ...overrides,
});

afterEach(() => {
  cleanup();
  vi.clearAllMocks();
});

describe('KubernetesClustersTable', () => {
  it('renders canonical CPU and memory metric primitives for cluster rows', () => {
    const cluster = makeClusterResource({ customUrl: 'https://kubernetes.internal' });

    render(() => (
      <KubernetesClustersTable
        clusters={[cluster]}
        scope={[
          cluster,
          {
            ...makeClusterResource({
              id: 'node-1',
              type: 'k8s-node',
              name: 'node-1',
              kubernetes: {
                clusterId: 'prod-west',
                clusterName: 'prod-west',
              },
            }),
          },
        ]}
        emptyIcon={<span />}
        emptyTitle="No clusters"
        emptyDescription="No clusters"
        showToolbar={false}
      />
    ));

    expect(screen.getByText('prod-west')).toBeInTheDocument();
    expect(screen.getByTestId('responsive-metric-cell')).toBeInTheDocument();
    expect(screen.getByTestId('stacked-memory-bar')).toBeInTheDocument();
    expect(screen.queryByText('Pending uninstall')).toBeNull();
    expect(screen.getByRole('link', { name: 'Open web interface for prod-west' })).toHaveAttribute(
      'href',
      'https://kubernetes.internal',
    );
    expect(screen.getByText('prod-west').closest('a')).toBeNull();
  });

  it('renders child counts through the shared count-ratio primitive', () => {
    const cluster = makeClusterResource();

    const { container } = render(() => (
      <KubernetesClustersTable
        clusters={[cluster]}
        scope={[
          cluster,
          {
            ...makeClusterResource({
              id: 'node-ready',
              type: 'k8s-node',
              name: 'node-ready',
              status: 'online',
              kubernetes: {
                clusterId: 'prod-west',
                clusterName: 'prod-west',
                ready: true,
              },
            }),
          },
          {
            ...makeClusterResource({
              id: 'node-not-ready',
              type: 'k8s-node',
              name: 'node-not-ready',
              status: 'offline',
              kubernetes: {
                clusterId: 'prod-west',
                clusterName: 'prod-west',
                ready: false,
              },
            }),
          },
        ]}
        emptyIcon={<span />}
        emptyTitle="No clusters"
        emptyDescription="No clusters"
        showToolbar={false}
      />
    ));

    const row = container.querySelector('[data-kubernetes-cluster-row="cluster:prod-west"]');
    expect(row?.textContent).toContain('1/2');
    expect(row?.querySelector('.text-amber-700')?.textContent).toBe('1');
    // The words stay for a screen reader; a phone's narrow column shows the ratio.
    const words = [...(row?.querySelectorAll('.max-sm\\:sr-only') ?? [])].map((e) => e.textContent);
    expect(words).toEqual(expect.arrayContaining(['healthy', '1 to check']));
    expect(row?.querySelectorAll('.tabular-nums').length).toBeGreaterThanOrEqual(2);
  });

  it('does not count unknown or scaled-down children as healthy or in need of attention', () => {
    const cluster = makeClusterResource();
    const node = makeClusterResource({
      id: 'unreported-node',
      type: 'k8s-node',
      status: 'unknown',
    });
    const stalePod = makeClusterResource({
      id: 'stale-pod',
      type: 'pod',
      sourceStatus: { kubernetes: { status: 'stale' } },
      kubernetes: { clusterId: 'prod-west', podPhase: 'Running' },
    });
    const scaledDown = makeClusterResource({
      id: 'scaled-deployment',
      type: 'k8s-deployment',
      kubernetes: { clusterId: 'prod-west', desiredReplicas: 0 },
    });
    const unreportedDeployment = makeClusterResource({
      id: 'unreported-deployment',
      type: 'k8s-deployment',
      kubernetes: { clusterId: 'prod-west' },
    });
    const [scope, setScope] = createSignal([
      cluster,
      node,
      stalePod,
      scaledDown,
      unreportedDeployment,
    ]);
    render(() => (
      <KubernetesClustersTable
        clusters={[cluster]}
        scope={scope()}
        emptyIcon={<span />}
        emptyTitle="No clusters"
        emptyDescription="No clusters"
        showToolbar={false}
      />
    ));
    const [nodes, pods, deployments] = within(screen.getByRole('row', { name: /prod-west/ }))
      .getAllByRole('cell')
      .slice(-3);
    expect(nodes).toHaveTextContent(/0\/1\s*healthy\s*1 unknown/);
    expect(nodes).not.toHaveTextContent('to check');
    expect(pods).toHaveTextContent(/0\/1\s*healthy\s*1 to check/);
    expect(deployments).toHaveTextContent(/0\/2\s*healthy\s*2 unknown or scaled down/);
    expect(deployments).not.toHaveTextContent('to check');

    setScope([cluster, node, { ...stalePod, sourceStatus: {} }, scaledDown, unreportedDeployment]);
    expect(pods).toHaveTextContent(/1\/1\s*healthy/);
    expect(pods).not.toHaveTextContent('to check');
  });

  it('badges clusters whose agent is pending uninstall', () => {
    const cluster = makeClusterResource({
      kubernetes: {
        clusterId: 'prod-west',
        clusterName: 'prod-west',
        pendingUninstall: true,
      },
    });

    render(() => (
      <KubernetesClustersTable
        clusters={[cluster]}
        scope={[cluster]}
        emptyIcon={<span />}
        emptyTitle="No clusters"
        emptyDescription="No clusters"
        showToolbar={false}
      />
    ));

    expect(screen.getByText('Pending uninstall')).toBeInTheDocument();
  });

  it('lets the overview scope workload inventory from the cluster name', () => {
    const cluster = makeClusterResource();
    const unnamedCluster = makeClusterResource({
      id: 'cluster:unnamed',
      name: 'unnamed',
      kubernetes: { clusterId: '', clusterName: '' },
    });
    const onSelectCluster = vi.fn();

    const { container } = render(() => (
      <KubernetesClustersTable
        clusters={[cluster, unnamedCluster]}
        scope={[cluster, unnamedCluster]}
        emptyIcon={<span />}
        emptyTitle="No clusters"
        emptyDescription="No clusters"
        showToolbar={false}
        selectedClusterId="prod-west"
        onSelectCluster={onSelectCluster}
      />
    ));

    const selectedRow = container.querySelector(
      '[data-kubernetes-cluster-row="cluster:prod-west"]',
    );
    expect(selectedRow).toHaveClass('bg-blue-50/70', 'dark:bg-blue-950/30');
    expect(selectedRow?.querySelector('[data-kubernetes-cluster-filtered]')).toHaveTextContent(
      'Filtered',
    );

    const selector = screen.getByRole('button', { name: 'Show workloads for prod-west' });
    expect(selector).toHaveAttribute('aria-pressed', 'true');
    expect(selector).toHaveClass('text-blue-700', 'dark:text-blue-300');
    fireEvent.click(selector);
    expect(onSelectCluster).toHaveBeenCalledWith(cluster);

    const unnamedRow = container.querySelector('[data-kubernetes-cluster-row="cluster:unnamed"]');
    expect(unnamedRow?.querySelector('[data-kubernetes-cluster-filtered]')).toBeNull();

    const headers = Array.from(container.querySelectorAll('thead th'));
    expect(headers.find((th) => th.textContent?.includes('Nodes'))).toHaveClass(
      'platform-table-mobile-w-15',
    );
    expect(headers.find((th) => th.textContent?.includes('Pods'))).toHaveClass(
      'platform-table-mobile-w-15',
    );
  });

  it('does not falsely select a cluster with empty scope identity when selectedClusterId is empty', () => {
    const unnamedCluster = makeClusterResource({
      id: 'cluster:unnamed',
      name: 'unnamed',
      kubernetes: { clusterId: '', clusterName: '' },
    });

    const { container } = render(() => (
      <KubernetesClustersTable
        clusters={[unnamedCluster]}
        scope={[unnamedCluster]}
        emptyIcon={<span />}
        emptyTitle="No clusters"
        emptyDescription="No clusters"
        showToolbar={false}
        selectedClusterId=""
        onSelectCluster={vi.fn()}
      />
    ));

    const row = container.querySelector('[data-kubernetes-cluster-row="cluster:unnamed"]');
    expect(row?.querySelector('[data-kubernetes-cluster-filtered]')).toBeNull();
    expect(screen.getByRole('button', { name: 'Show workloads for unnamed' })).toHaveAttribute(
      'aria-pressed',
      'false',
    );
  });

  it('marks stale Kubernetes cluster readings without hiding retained metrics or offline severity', () => {
    const staleCluster = makeClusterResource({
      id: 'cluster:stale-eu',
      name: 'stale-eu',
      status: 'online',
      sourceStatus: {
        kubernetes: {
          status: 'stale',
          lastSeen: '2026-11-26T10:00:00Z',
          error: 'agent heartbeat timed out',
        },
        availability: { status: 'online', lastSeen: '2026-11-26T12:00:00Z' },
      },
      kubernetes: {
        clusterId: 'stale-eu',
        clusterName: 'stale-eu',
        context: 'stale-eu-admin',
        version: 'v1.31.3',
      },
    });
    const offlineStaleCluster = makeClusterResource({
      id: 'cluster:offline-us',
      name: 'offline-us',
      status: 'offline',
      sourceStatus: {
        kubernetes: { status: 'stale', lastSeen: '2026-11-26T09:00:00Z' },
      },
      kubernetes: {
        clusterId: 'offline-us',
        clusterName: 'offline-us',
      },
    });

    const { container } = render(() => (
      <KubernetesClustersTable
        clusters={[staleCluster, offlineStaleCluster]}
        scope={[staleCluster, offlineStaleCluster]}
        emptyIcon={<span />}
        emptyTitle="No clusters"
        emptyDescription="No clusters"
        showToolbar={true}
      />
    ));

    const staleRow = container.querySelector('[data-kubernetes-cluster-row="cluster:stale-eu"]');
    expect(staleRow?.querySelector('[data-kubernetes-stale="cluster"]')).toHaveTextContent(
      'Stale data',
    );
    expect(staleRow?.querySelector('[title="Stale data"]')).toHaveClass('bg-amber-500');
    expect(staleRow?.querySelector('[data-testid="responsive-metric-cell"]')).not.toBeNull();

    // Offline clusters preserve red severity while still noting stale readings.
    const offlineRow = container.querySelector(
      '[data-kubernetes-cluster-row="cluster:offline-us"]',
    );
    expect(offlineRow?.querySelector('[title="Offline"]')).toHaveClass('bg-red-500');
    expect(offlineRow?.querySelector('[data-kubernetes-stale="cluster"]')).toHaveTextContent(
      'Stale data',
    );

    // Expanding the stale cluster explains why its readings are retained.
    fireEvent.click(staleRow as HTMLElement);
    const notice = screen.getByTestId('kubernetes-stale-readings-notice');
    expect(notice).toHaveTextContent('Stale data.');
    expect(notice).toHaveTextContent('agent heartbeat timed out');
  });

  it('ticks Kubernetes cluster stale row badges and open drawers live from sourceStatus.kubernetes.lastSeen and ignores Go zero-time', () => {
    vi.useFakeTimers();
    try {
      const now = Date.UTC(2026, 11, 6, 12, 0, 0);
      vi.setSystemTime(now);
      const staleCluster = makeClusterResource({
        id: 'cluster:prod-eu',
        name: 'prod-eu',
        status: 'online',
        sourceStatus: {
          agent: { status: 'online', lastSeen: new Date(now - 5_000).toISOString() },
          kubernetes: { status: 'stale', lastSeen: new Date(now - 25 * 60_000).toISOString() },
        },
        kubernetes: { clusterId: 'prod-eu', clusterName: 'prod-eu' },
      });
      const zeroTimeCluster = makeClusterResource({
        id: 'cluster:zero-time',
        name: 'zero-time',
        status: 'online',
        sourceStatus: {
          kubernetes: { status: 'stale', lastSeen: '0001-01-01T00:00:00Z' },
        },
        kubernetes: { clusterId: 'zero-time', clusterName: 'zero-time' },
      });

      const { container } = render(() => (
        <KubernetesClustersTable
          clusters={[staleCluster, zeroTimeCluster]}
          scope={[staleCluster, zeroTimeCluster]}
          emptyIcon={<span />}
          emptyTitle="No clusters"
          emptyDescription="No clusters"
          showToolbar={false}
        />
      ));

      const prodRow = container.querySelector('[data-kubernetes-cluster-row="cluster:prod-eu"]')!;
      const zeroRow = container.querySelector('[data-kubernetes-cluster-row="cluster:zero-time"]')!;
      expect(prodRow.querySelector('[data-kubernetes-stale="cluster"]')).toHaveTextContent(
        'Stale data · 25m',
      );
      expect(zeroRow.querySelector('[data-kubernetes-stale="cluster"]')?.textContent?.trim()).toBe(
        'Stale data',
      );

      fireEvent.click(prodRow as HTMLElement);
      const notice = screen.getByTestId('kubernetes-stale-readings-notice');
      expect(notice).toHaveTextContent('No Kubernetes report for 25m');

      vi.advanceTimersByTime(60_000);
      expect(prodRow.querySelector('[data-kubernetes-stale="cluster"]')).toHaveTextContent(
        'Stale data · 26m',
      );
      expect(notice).toHaveTextContent('No Kubernetes report for 26m');
    } finally {
      vi.useRealTimers();
    }
  });

  it('shows live-aged Collection error and Collection degraded labels, status dots, and drawer notices on clusters', () => {
    vi.useFakeTimers();
    try {
      const now = Date.UTC(2026, 11, 6, 12, 0, 0);
      vi.setSystemTime(now);
      const errorCluster = makeClusterResource({
        id: 'cluster:err-eu',
        name: 'err-eu',
        status: 'online',
        health: { verdict: 'stale', reasons: [{ code: 'telemetry_stale', detail: '55m' }] },
        sourceStatus: {
          agent: { status: 'online', lastSeen: new Date(now - 5_000).toISOString() },
          kubernetes: {
            status: 'error',
            lastSeen: new Date(now - 18 * 60_000).toISOString(),
            error: 'dial tcp 10.0.0.10:6443: i/o timeout',
          },
        },
        kubernetes: { clusterId: 'err-eu', clusterName: 'err-eu' },
      });
      const degradedCluster = makeClusterResource({
        id: 'cluster:deg-us',
        name: 'deg-us',
        status: 'online',
        sourceStatus: {
          kubernetes: {
            status: 'degraded',
            lastSeen: new Date(now - 12 * 60_000).toISOString(),
            error: 'metrics.k8s.io unavailable',
          },
        },
        kubernetes: { clusterId: 'deg-us', clusterName: 'deg-us' },
      });

      const { container } = render(() => (
        <KubernetesClustersTable
          clusters={[errorCluster, degradedCluster]}
          scope={[errorCluster, degradedCluster]}
          emptyIcon={<span />}
          emptyTitle="No clusters"
          emptyDescription="No clusters"
          showToolbar={false}
        />
      ));

      const errRow = container.querySelector('[data-kubernetes-cluster-row="cluster:err-eu"]')!;
      const degRow = container.querySelector('[data-kubernetes-cluster-row="cluster:deg-us"]')!;
      expect(errRow.querySelector('[data-kubernetes-stale="cluster"]')).toHaveTextContent(
        'Collection error · 18m',
      );
      expect(errRow.querySelector('[title="Collection error"]')).toHaveClass('bg-amber-500');
      expect(degRow.querySelector('[data-kubernetes-stale="cluster"]')).toHaveTextContent(
        'Collection degraded · 12m',
      );
      expect(degRow.querySelector('[title="Collection degraded"]')).toHaveClass('bg-amber-500');

      fireEvent.click(errRow as HTMLElement);
      const notice = screen.getByTestId('kubernetes-stale-readings-notice');
      expect(notice).toHaveTextContent('Collection error.');
      expect(notice).toHaveTextContent('Last Kubernetes report: 18m ago.');
      expect(notice).not.toHaveTextContent('55m');

      vi.advanceTimersByTime(60_000);
      expect(errRow.querySelector('[data-kubernetes-stale="cluster"]')).toHaveTextContent(
        'Collection error · 19m',
      );
      expect(notice).toHaveTextContent('Last Kubernetes report: 19m ago.');
    } finally {
      vi.useRealTimers();
    }
  });

  it('dims retained CPU, Memory, and child health count cells on stale clusters while keeping healthy clusters full brightness', () => {
    const healthyCluster = makeClusterResource({
      id: 'cluster:healthy-us',
      name: 'healthy-us',
      sourceStatus: { kubernetes: { status: 'connected' } },
      kubernetes: { clusterId: 'healthy-us', clusterName: 'healthy-us' },
    });
    const staleCluster = makeClusterResource({
      id: 'cluster:stale-eu',
      name: 'stale-eu',
      sourceStatus: { kubernetes: { status: 'stale', lastSeen: '2026-12-22T06:00:00Z' } },
      kubernetes: { clusterId: 'stale-eu', clusterName: 'stale-eu' },
    });

    const { container } = render(() => (
      <KubernetesClustersTable
        clusters={[healthyCluster, staleCluster]}
        scope={[healthyCluster, staleCluster]}
        emptyIcon={<span />}
        emptyTitle="No clusters"
        emptyDescription="No clusters"
        showToolbar={false}
      />
    ));

    const healthyRow = container.querySelector(
      '[data-kubernetes-cluster-row="cluster:healthy-us"]',
    )!;
    const staleRow = container.querySelector('[data-kubernetes-cluster-row="cluster:stale-eu"]')!;

    const healthyCells = within(healthyRow as HTMLElement).getAllByRole('cell');
    const staleCells = within(staleRow as HTMLElement).getAllByRole('cell');

    // Columns: Cluster(0), Context(1), Version(2), CPU(3), Memory(4), Nodes(5), Pods(6), Deployments(7)
    for (const idx of [3, 4, 5, 6, 7]) {
      expect(healthyCells[idx]).not.toHaveClass('last-known-reading');
      expect(staleCells[idx]).toHaveClass('last-known-reading');
    }
    expect(staleCells[0]).not.toHaveClass('last-known-reading');
  });
});
