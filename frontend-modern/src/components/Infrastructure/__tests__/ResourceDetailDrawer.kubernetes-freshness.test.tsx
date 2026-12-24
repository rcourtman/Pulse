import { cleanup, render, screen } from '@solidjs/testing-library';
import { afterEach, beforeAll, beforeEach, describe, expect, it, vi } from 'vitest';
import { LazyGuestDrawerHistory } from '@/components/Workloads/LazyGuestDrawerHistory';
import type { GuestDrawerHistoryDeferredMetric } from '@/components/Workloads/guestDrawerModel';
import type { Resource } from '@/types/resource';
import { ResourceDetailDrawer } from '../ResourceDetailDrawer';

beforeAll(async () => {
  await Promise.all([LazyGuestDrawerHistory.preload()]);
}, 30_000);

const NOW_MS = Date.parse('2026-12-22T06:30:00Z');
const isoAgo = (minutes: number) => new Date(NOW_MS - minutes * 60_000).toISOString();

vi.mock('@/contexts/appRuntime', async (importOriginal) => ({
  ...(await importOriginal<typeof import('@/contexts/appRuntime')>()),
  useWebSocket: () => ({ activeAlerts: {} }),
}));

vi.mock('@/components/Workloads/GuestDrawerHistory', () => ({
  GuestDrawerHistory: (props: {
    currentMetrics?: Record<string, number | undefined>;
    deferredMetrics?: Record<string, GuestDrawerHistoryDeferredMetric>;
  }) => (
    <div
      data-testid="k8s-history"
      data-current-cpu={props.currentMetrics?.cpu ?? ''}
      data-current-memory={props.currentMetrics?.memory ?? ''}
      data-deferred-cpu={props.deferredMetrics?.cpu?.lastKnownValue ?? ''}
      data-deferred-cpu-message={props.deferredMetrics?.cpu?.message ?? ''}
      data-deferred-memory={props.deferredMetrics?.memory?.lastKnownValue ?? ''}
    />
  ),
  GuestDrawerHistoryRangeSelect: () => <div data-testid="range-select" />,
}));

const makeK8sCluster = (overrides: Partial<Resource> = {}): Resource => ({
  id: 'cluster:prod-eu',
  type: 'k8s-cluster',
  name: 'prod-eu',
  displayName: 'prod-eu',
  platformId: 'prod-eu',
  platformType: 'kubernetes',
  sourceType: 'hybrid',
  status: 'online',
  lastSeen: NOW_MS - 60_000,
  cpu: { current: 38.5 },
  memory: { total: 64_000, used: 40_000, free: 24_000, current: 62.5 },
  metricsTarget: {
    resourceType: 'k8s-cluster',
    resourceId: 'prod-eu',
  },
  kubernetes: {
    clusterId: 'prod-eu',
    clusterName: 'prod-eu',
    context: 'prod-eu-admin',
    version: 'v1.31.3',
    server: 'https://prod-eu.example.invalid:6443',
  },
  ...overrides,
});

const makeK8sNode = (overrides: Partial<Resource> = {}): Resource => ({
  id: 'k8s:prod-eu:node:worker-01',
  type: 'k8s-node',
  name: 'worker-01',
  displayName: 'worker-01',
  platformId: 'prod-eu',
  platformType: 'kubernetes',
  sourceType: 'agent',
  status: 'online',
  lastSeen: NOW_MS - 60_000,
  cpu: { current: 44 },
  memory: { total: 32_000, used: 16_000, free: 16_000, current: 50 },
  metricsTarget: {
    resourceType: 'k8s-node',
    resourceId: 'prod-eu/worker-01',
  },
  kubernetes: {
    clusterId: 'prod-eu',
    clusterName: 'prod-eu',
    nodeName: 'worker-01',
    ready: true,
    kubeletVersion: 'v1.31.3',
  },
  ...overrides,
});

const makePod = (overrides: Partial<Resource> = {}): Resource => ({
  id: 'pod:prod-eu:apps:api-0',
  type: 'pod',
  name: 'api-0',
  displayName: 'api-0',
  platformId: 'prod-eu',
  platformType: 'kubernetes',
  sourceType: 'agent',
  status: 'running',
  lastSeen: NOW_MS - 60_000,
  cpu: { current: 17.5 },
  memory: { total: 1_000, used: 300, free: 700, current: 30 },
  metricsTarget: { resourceType: 'pod', resourceId: 'prod-eu/apps/api-0' },
  kubernetes: {
    clusterId: 'prod-eu',
    clusterName: 'prod-eu',
    namespace: 'apps',
    podName: 'api-0',
    podPhase: 'Running',
  },
  ...overrides,
});

beforeEach(() => {
  vi.useFakeTimers();
  vi.setSystemTime(NOW_MS);
});

afterEach(() => {
  cleanup();
  vi.useRealTimers();
});

describe('ResourceDetailDrawer Kubernetes freshness', () => {
  it('offers no history charts for clusters, nodes and deployments, which have none stored', () => {
    const resources = [
      makeK8sCluster({ sourceStatus: { kubernetes: { status: 'stale', lastSeen: isoAgo(25) } } }),
      makeK8sNode({ sourceStatus: { kubernetes: { status: 'stale', lastSeen: isoAgo(25) } } }),
      makeK8sNode({
        type: 'k8s-deployment',
        metricsTarget: { resourceType: 'k8s-deployment', resourceId: 'prod-eu:deployment:api' },
        sourceStatus: { kubernetes: { status: 'stale', lastSeen: isoAgo(25) } },
      }),
    ];
    for (const resource of resources) {
      const { unmount } = render(() => (
        <ResourceDetailDrawer presentation="table-row" resource={resource} />
      ));
      expect(screen.getByRole('img', { name: 'Stale data' })).toHaveClass('bg-amber-500');
      expect(screen.queryByTestId('k8s-history')).not.toBeInTheDocument();
      unmount();
    }
  });

  it('defers pod chart metrics with a live-ticking age while its cluster is stale', () => {
    render(() => (
      <ResourceDetailDrawer
        presentation="table-row"
        resource={makePod({
          sourceStatus: { kubernetes: { status: 'stale', lastSeen: isoAgo(25) } },
        })}
      />
    ));

    const history = screen.getByTestId('k8s-history');
    expect(history).toHaveAttribute('data-current-memory', '');
    expect(history).toHaveAttribute('data-deferred-memory', '30');
    expect(history).toHaveAttribute(
      'data-deferred-cpu-message',
      expect.stringContaining('No Kubernetes report for 25m'),
    );

    vi.advanceTimersByTime(60_000);
    expect(screen.getByTestId('k8s-history')).toHaveAttribute(
      'data-deferred-cpu-message',
      expect.stringContaining('No Kubernetes report for 26m'),
    );
  });

  it('shows the Collection error header dot and reason on nodes, clusters and pod charts', () => {
    const node = render(() => (
      <ResourceDetailDrawer
        presentation="table-row"
        resource={makeK8sNode({
          sourceStatus: {
            kubernetes: {
              status: 'error',
              lastSeen: isoAgo(18),
              error: 'dial tcp 10.0.0.10:6443: i/o timeout',
            },
          },
        })}
      />
    ));
    expect(screen.getByRole('img', { name: 'Collection error' })).toHaveClass('bg-amber-500');
    node.unmount();

    const pending = {
      kubernetes: { status: 'pending', error: '403 Forbidden: clusterrole missing' },
    };
    const cluster = render(() => (
      <ResourceDetailDrawer
        presentation="table-row"
        resource={makeK8sCluster({ sourceStatus: pending })}
      />
    ));
    expect(screen.getByRole('img', { name: 'Collection error' })).toHaveClass('bg-amber-500');
    cluster.unmount();

    render(() => (
      <ResourceDetailDrawer
        presentation="table-row"
        resource={makePod({ sourceStatus: pending })}
      />
    ));
    expect(screen.getByTestId('k8s-history')).toHaveAttribute('data-current-cpu', '');
    expect(screen.getByTestId('k8s-history')).toHaveAttribute(
      'data-deferred-cpu-message',
      expect.stringContaining('403 Forbidden: clusterrole missing'),
    );
  });

  it('preserves live Pulse Agent host metrics on hybrid k8s nodes while agent is connected, and defers when agent is not connected', () => {
    const { unmount } = render(() => (
      <ResourceDetailDrawer
        presentation="table-row"
        resource={makeK8sNode({
          id: 'agent:worker-hybrid-01',
          type: 'agent',
          sources: ['agent', 'kubernetes'],
          metricsTarget: { resourceType: 'agent', resourceId: 'host-hybrid-01' },
          sourceStatus: {
            agent: { status: 'connected', lastSeen: isoAgo(1) },
            kubernetes: { status: 'stale', lastSeen: isoAgo(20) },
          },
        })}
      />
    ));

    const liveHistory = screen.getByTestId('k8s-history');
    expect(liveHistory).toHaveAttribute('data-current-cpu', '44');
    expect(liveHistory).toHaveAttribute('data-current-memory', '50');
    expect(liveHistory).toHaveAttribute('data-deferred-cpu', '');
    unmount();

    render(() => (
      <ResourceDetailDrawer
        presentation="table-row"
        resource={makeK8sNode({
          id: 'agent:worker-hybrid-02',
          type: 'agent',
          sources: ['agent', 'kubernetes'],
          metricsTarget: { resourceType: 'agent', resourceId: 'host-hybrid-02' },
          sourceStatus: {
            kubernetes: { status: 'stale', lastSeen: isoAgo(20) },
          },
        })}
      />
    ));

    const deferredHistory = screen.getByTestId('k8s-history');
    expect(deferredHistory).toHaveAttribute('data-current-cpu', '');
    expect(deferredHistory).toHaveAttribute('data-deferred-cpu', '44');
    expect(deferredHistory).toHaveAttribute(
      'data-deferred-cpu-message',
      expect.stringContaining('No Kubernetes report for 20m'),
    );
  });

  it('defers stale pod history metrics and keeps healthy pod metrics live', () => {
    const { unmount } = render(() => (
      <ResourceDetailDrawer
        presentation="table-row"
        resource={makePod({
          sourceStatus: {
            kubernetes: { status: 'stale', lastSeen: isoAgo(14) },
          },
        })}
      />
    ));

    expect(screen.getByRole('img', { name: 'Stale data' })).toHaveClass('bg-amber-500');
    expect(screen.getByTestId('k8s-history')).toHaveAttribute('data-current-cpu', '');
    expect(screen.getByTestId('k8s-history')).toHaveAttribute('data-deferred-cpu', '17.5');
    unmount();

    render(() => (
      <ResourceDetailDrawer
        presentation="table-row"
        resource={makePod({
          sourceStatus: {
            kubernetes: { status: 'connected', lastSeen: isoAgo(1) },
          },
        })}
      />
    ));

    expect(screen.getByRole('img', { name: 'Online' })).toHaveClass('bg-emerald-500');
    expect(screen.getByTestId('k8s-history')).toHaveAttribute('data-current-cpu', '17.5');
    expect(screen.getByTestId('k8s-history')).toHaveAttribute('data-deferred-cpu', '');
  });
});
