import { cleanup, render, screen } from '@solidjs/testing-library';
import { afterEach, beforeAll, beforeEach, describe, expect, it, vi } from 'vitest';
import { LazyGuestDrawerHistory } from '@/components/Workloads/LazyGuestDrawerHistory';
import type { GuestDrawerHistoryDeferredMetric } from '@/components/Workloads/guestDrawerModel';
import type { Resource } from '@/types/resource';
import { ResourceDetailDrawer } from '../ResourceDetailDrawer';

beforeAll(async () => {
  await Promise.all([LazyGuestDrawerHistory.preload()]);
}, 30_000);

const NOW_MS = Date.parse('2026-12-21T12:15:00Z');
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
      data-testid="container-history"
      data-current-cpu={props.currentMetrics?.cpu ?? ''}
      data-current-memory={props.currentMetrics?.memory ?? ''}
      data-deferred-cpu={props.deferredMetrics?.cpu?.lastKnownValue ?? ''}
      data-deferred-cpu-message={props.deferredMetrics?.cpu?.message ?? ''}
      data-deferred-memory={props.deferredMetrics?.memory?.lastKnownValue ?? ''}
    />
  ),
  GuestDrawerHistoryRangeSelect: () => <div data-testid="range-select" />,
}));

const makeContainer = (overrides: Partial<Resource> = {}): Resource => ({
  id: 'app-container-web',
  type: 'app-container',
  name: 'edge-web',
  displayName: 'edge-web',
  platformId: 'homelab',
  platformType: 'docker',
  sourceType: 'agent',
  status: 'running',
  lastSeen: NOW_MS - 60_000,
  cpu: { current: 24.5 },
  memory: { total: 1_000, used: 500, free: 500, current: 50 },
  metricsTarget: {
    resourceType: 'app-container',
    resourceId: 'docker-host-1/container/abc123def456',
  },
  docker: {
    hostSourceId: 'docker-host-1',
    hostname: 'docker-01',
    containerId: 'abc123def456',
    containerState: 'running',
    image: 'nginx:1.27',
    ...overrides.docker,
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

describe('ResourceDetailDrawer Docker container freshness', () => {
  it('shows amber header status, live-aged stale notice, and deferred last-known chart metrics when Docker is stale', () => {
    render(() => (
      <ResourceDetailDrawer
        presentation="table-row"
        resource={makeContainer({
          sourceStatus: {
            docker: { status: 'stale', lastSeen: isoAgo(25) },
          },
        })}
      />
    ));

    expect(screen.getByRole('img', { name: 'Stale data' })).toHaveClass('bg-amber-500');
    const notice = screen.getByTestId('docker-stale-readings-notice');
    expect(notice).toHaveTextContent('Stale data.');
    expect(notice).toHaveTextContent('No Docker report for 25m');

    const history = screen.getByTestId('container-history');
    expect(history).toHaveAttribute('data-current-cpu', '');
    expect(history).toHaveAttribute('data-current-memory', '');
    expect(history).toHaveAttribute('data-deferred-cpu', '24.5');
    expect(history).toHaveAttribute('data-deferred-memory', '50');
    expect(history).toHaveAttribute(
      'data-deferred-cpu-message',
      expect.stringContaining('No Docker report for 25m'),
    );

    vi.advanceTimersByTime(60_000);
    expect(screen.getByTestId('docker-stale-readings-notice')).toHaveTextContent(
      'No Docker report for 26m',
    );
    expect(screen.getByTestId('container-history')).toHaveAttribute(
      'data-deferred-cpu-message',
      expect.stringContaining('No Docker report for 26m'),
    );
  });

  it('inherits Docker collection errors from parentHost and defers container metrics', () => {
    const erroredHost: Resource = {
      id: 'agent:docker-01',
      type: 'agent',
      name: 'docker-01',
      displayName: 'docker-01',
      platformId: 'homelab',
      platformType: 'docker',
      sourceType: 'hybrid',
      status: 'online',
      lastSeen: NOW_MS - 30_000,
      sourceStatus: {
        docker: {
          status: 'error',
          lastSeen: isoAgo(12),
          error: 'Cannot connect to Docker daemon socket',
        },
        agent: { status: 'connected', lastSeen: isoAgo(1) },
      },
    };

    render(() => (
      <ResourceDetailDrawer
        presentation="table-row"
        resource={makeContainer({ parentId: erroredHost.id })}
        parentHost={erroredHost}
      />
    ));

    expect(screen.getByRole('img', { name: 'Collection error' })).toHaveClass('bg-amber-500');
    const notice = screen.getByTestId('docker-stale-readings-notice');
    expect(notice).toHaveTextContent('Collection error.');
    expect(notice).toHaveTextContent('Cannot connect to Docker daemon socket');

    const history = screen.getByTestId('container-history');
    expect(history).toHaveAttribute('data-current-cpu', '');
    expect(history).toHaveAttribute('data-deferred-cpu', '24.5');
    expect(history).toHaveAttribute(
      'data-deferred-cpu-message',
      expect.stringContaining('Cannot connect to Docker daemon socket'),
    );
  });

  it('keeps live current metrics and green header status when Docker is connected and an unrelated source is stale', () => {
    const unifiedHealthyHost: Resource = {
      id: 'agent:docker-unified',
      type: 'agent',
      name: 'docker-unified',
      displayName: 'docker-unified',
      platformId: 'homelab',
      platformType: 'docker',
      sourceType: 'hybrid',
      status: 'online',
      lastSeen: NOW_MS - 15_000,
      health: {
        verdict: 'stale',
        reasons: [{ code: 'telemetry_stale', detail: '22m' }],
      },
      sourceStatus: {
        docker: { status: 'connected', lastSeen: isoAgo(1) },
        agent: { status: 'connected', lastSeen: isoAgo(1) },
        proxmox: { status: 'stale', lastSeen: isoAgo(22) },
      },
    };

    render(() => (
      <ResourceDetailDrawer
        presentation="table-row"
        resource={makeContainer({
          parentId: unifiedHealthyHost.id,
          health: {
            verdict: 'stale',
            reasons: [{ code: 'telemetry_stale', detail: '22m' }],
          },
          sourceStatus: {
            docker: { status: 'connected', lastSeen: isoAgo(1) },
            proxmox: { status: 'stale', lastSeen: isoAgo(22) },
          },
        })}
        parentHost={unifiedHealthyHost}
      />
    ));

    expect(screen.getByRole('img', { name: 'Running' })).toHaveClass('bg-emerald-500');
    expect(screen.queryByTestId('docker-stale-readings-notice')).toBeNull();
    const history = screen.getByTestId('container-history');
    expect(history).toHaveAttribute('data-current-cpu', '24.5');
    expect(history).toHaveAttribute('data-current-memory', '50');
    expect(history).toHaveAttribute('data-deferred-cpu', '');
  });
});
