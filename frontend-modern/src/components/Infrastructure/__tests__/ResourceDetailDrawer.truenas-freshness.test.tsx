import { cleanup, render, screen } from '@solidjs/testing-library';
import { afterEach, beforeAll, beforeEach, describe, expect, it, vi } from 'vitest';
import { LazyGuestDrawerHistory } from '@/components/Workloads/LazyGuestDrawerHistory';
import type { GuestDrawerHistoryDeferredMetric } from '@/components/Workloads/guestDrawerModel';
import type { Resource } from '@/types/resource';
import { ResourceDetailDrawer } from '../ResourceDetailDrawer';

beforeAll(async () => {
  await Promise.all([LazyGuestDrawerHistory.preload()]);
}, 30_000);

const NOW_MS = Date.parse('2026-12-23T01:30:00Z');
const isoAgo = (minutes: number) => new Date(NOW_MS - minutes * 60_000).toISOString();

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

vi.mock('@/components/Workloads/GuestDrawerHistory', () => ({
  GuestDrawerHistory: (props: {
    currentMetrics?: Record<string, number | undefined>;
    deferredMetrics?: Record<string, GuestDrawerHistoryDeferredMetric>;
  }) => (
    <div
      data-testid="truenas-history"
      data-current-cpu={props.currentMetrics?.cpu ?? ''}
      data-current-memory={props.currentMetrics?.memory ?? ''}
      data-current-usage={props.currentMetrics?.usage ?? ''}
      data-deferred-cpu={props.deferredMetrics?.cpu?.lastKnownValue ?? ''}
      data-deferred-cpu-message={props.deferredMetrics?.cpu?.message ?? ''}
      data-deferred-memory={props.deferredMetrics?.memory?.lastKnownValue ?? ''}
      data-deferred-usage={props.deferredMetrics?.usage?.lastKnownValue ?? ''}
      data-deferred-usage-message={props.deferredMetrics?.usage?.message ?? ''}
    />
  ),
  GuestDrawerHistoryRangeSelect: () => <div data-testid="range-select" />,
}));

const makeTrueNASApp = (overrides: Partial<Resource> = {}): Resource => ({
  id: 'truenas:app:nextcloud',
  type: 'app-container',
  name: 'nextcloud',
  displayName: 'Nextcloud',
  platformId: 'truenas-main',
  platformType: 'truenas',
  platformScopes: ['truenas'],
  sources: ['truenas'],
  sourceType: 'api',
  status: 'online',
  lastSeen: NOW_MS - 15 * 60_000,
  cpu: { current: 18.5 },
  memory: { total: 4 * 1024 ** 3, used: 2 * 1024 ** 3, free: 2 * 1024 ** 3, current: 50 },
  metricsTarget: {
    resourceType: 'app-container',
    resourceId: 'system:truenas-main/app:nextcloud',
  },
  // TrueNAS apps can also carry a docker metadata facet from the provider.
  docker: {
    containerState: 'running',
    labels: { 'truenas.app_id': 'nextcloud' },
  },
  truenas: {
    hostname: 'truenas-main',
    app: {
      id: 'nextcloud',
      name: 'nextcloud',
      state: 'RUNNING',
      humanVersion: '29.0.7',
      containerCount: 2,
    },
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

describe('ResourceDetailDrawer TrueNAS freshness', () => {
  it('keeps stale TrueNAS apps out of Docker container handling, elevates header status, and defers history metrics with live ticking age', () => {
    render(() => (
      <ResourceDetailDrawer
        presentation="table-row"
        resource={makeTrueNASApp({
          sourceStatus: {
            truenas: {
              status: 'error',
              error: 'WebSocket read timed out',
              lastSeen: isoAgo(15),
            },
          },
        })}
      />
    ));

    // Direct-open drawer elevates out of false-green Online without misattributing to Docker.
    expect(screen.getByRole('img', { name: 'Collection error' })).toHaveClass('bg-amber-500');
    expect(screen.queryByTestId('docker-stale-readings-notice')).toBeNull();

    const history = screen.getByTestId('truenas-history');
    expect(history).toHaveAttribute('data-current-cpu', '');
    expect(history).toHaveAttribute('data-current-memory', '');
    expect(history).toHaveAttribute('data-deferred-cpu', '18.5');
    expect(history).toHaveAttribute('data-deferred-memory', '50');
    expect(history).toHaveAttribute(
      'data-deferred-cpu-message',
      'TrueNAS collection error: WebSocket read timed out (last report 15m ago).',
    );

    vi.advanceTimersByTime(60_000);
    expect(history).toHaveAttribute(
      'data-deferred-cpu-message',
      'TrueNAS collection error: WebSocket read timed out (last report 16m ago).',
    );
  });

  it('elevates directly opened stale TrueNAS pool and VM drawers out of false-green Online and defers history', () => {
    const stalePool: Resource = {
      id: 'truenas:storage:tank',
      type: 'storage',
      name: 'tank',
      displayName: 'tank',
      platformId: 'truenas-main',
      platformType: 'truenas',
      platformScopes: ['truenas'],
      sources: ['truenas'],
      sourceType: 'api',
      status: 'online',
      lastSeen: NOW_MS - 25 * 60_000,
      disk: { total: 1000 * 1024 ** 3, used: 620 * 1024 ** 3, free: 380 * 1024 ** 3, current: 62 },
      metricsTarget: { resourceType: 'storage', resourceId: 'system:truenas-main/pool:tank' },
      storage: { topology: 'pool', platform: 'truenas', zfsPoolState: 'ONLINE' },
      sourceStatus: { truenas: { status: 'stale', lastSeen: isoAgo(25) } },
    };

    const { unmount } = render(() => (
      <ResourceDetailDrawer presentation="table-row" resource={stalePool} />
    ));

    expect(screen.getByRole('img', { name: 'Stale data' })).toHaveClass('bg-amber-500');
    const poolHistory = screen.getByTestId('truenas-history');
    expect(poolHistory).toHaveAttribute('data-current-usage', '');
    expect(poolHistory).toHaveAttribute('data-deferred-usage', '62');
    expect(poolHistory).toHaveAttribute(
      'data-deferred-usage-message',
      'TrueNAS has not updated this recently (last report 25m ago).',
    );
    unmount();

    const staleVM: Resource = {
      id: 'truenas:vm:router',
      type: 'vm',
      name: 'router',
      displayName: 'router',
      platformId: 'truenas-main',
      platformType: 'truenas',
      platformScopes: ['truenas'],
      sources: ['truenas'],
      sourceType: 'api',
      status: 'online',
      lastSeen: NOW_MS - 20 * 60_000,
      cpu: { current: 11 },
      memory: { total: 4 * 1024 ** 3, used: 1 * 1024 ** 3, free: 3 * 1024 ** 3, current: 25 },
      metricsTarget: { resourceType: 'vm', resourceId: 'system:truenas-main/vm:router' },
      truenas: {
        hostname: 'truenas-main',
        vm: { id: '1', name: 'router', state: 'RUNNING', vcpus: 2, memoryBytes: 4 * 1024 ** 3 },
      },
      sourceStatus: { truenas: { status: 'stale', lastSeen: isoAgo(20) } },
    };

    render(() => <ResourceDetailDrawer presentation="table-row" resource={staleVM} />);
    expect(screen.getByRole('img', { name: 'Stale data' })).toHaveClass('bg-amber-500');
    const vmHistory = screen.getByTestId('truenas-history');
    expect(vmHistory).toHaveAttribute('data-current-cpu', '');
    expect(vmHistory).toHaveAttribute('data-deferred-cpu', '11');
    expect(vmHistory).toHaveAttribute('data-deferred-memory', '25');
  });

  it('preserves live header status and current chart metrics on healthy TrueNAS apps', () => {
    render(() => (
      <ResourceDetailDrawer
        presentation="table-row"
        resource={makeTrueNASApp({
          sourceStatus: {
            truenas: { status: 'online', lastSeen: isoAgo(1) },
          },
        })}
      />
    ));

    expect(screen.getByRole('img', { name: 'Online' })).toHaveClass('bg-emerald-500');
    expect(screen.queryByTestId('docker-stale-readings-notice')).toBeNull();
    const history = screen.getByTestId('truenas-history');
    expect(history).toHaveAttribute('data-current-cpu', '18.5');
    expect(history).toHaveAttribute('data-current-memory', '50');
    expect(history).toHaveAttribute('data-deferred-cpu', '');
    expect(history).toHaveAttribute('data-deferred-memory', '');
  });
});
