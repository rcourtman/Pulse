import { cleanup, render, screen, waitFor } from '@solidjs/testing-library';
import { afterEach, beforeAll, beforeEach, describe, expect, it, vi } from 'vitest';
import { LazyGuestDrawerHistory } from '@/components/Workloads/LazyGuestDrawerHistory';
import type { GuestDrawerHistoryDeferredMetric } from '@/components/Workloads/guestDrawerModel';
import type { Resource } from '@/types/resource';
import { ResourceDetailDrawer } from '../ResourceDetailDrawer';

const getResourceMock = vi.fn();

beforeAll(async () => {
  await Promise.all([LazyGuestDrawerHistory.preload()]);
}, 30_000);

const NOW_MS = Date.parse('2026-12-23T09:30:00Z');
const isoAgo = (minutes: number) => new Date(NOW_MS - minutes * 60_000).toISOString();

vi.mock('@/contexts/appRuntime', async (importOriginal) => ({
  ...(await importOriginal<typeof import('@/contexts/appRuntime')>()),
  useWebSocket: () => ({ activeAlerts: {} }),
}));

vi.mock('@/api/resources', () => ({
  ResourceAPI: {
    getResource: (...args: unknown[]) => getResourceMock(...args),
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
      data-testid="standalone-history"
      data-current-cpu={props.currentMetrics?.cpu ?? ''}
      data-current-memory={props.currentMetrics?.memory ?? ''}
      data-deferred-cpu={props.deferredMetrics?.cpu?.lastKnownValue ?? ''}
      data-deferred-cpu-message={props.deferredMetrics?.cpu?.message ?? ''}
      data-deferred-memory={props.deferredMetrics?.memory?.lastKnownValue ?? ''}
    />
  ),
  GuestDrawerHistoryRangeSelect: () => <div data-testid="range-select" />,
}));

const makeStandaloneHost = (overrides: Partial<Resource> = {}): Resource => ({
  id: 'agent:kvm-host-1',
  type: 'agent',
  name: 'kvm-host-1',
  displayName: 'kvm-host-1',
  platformId: 'agent',
  platformType: 'agent',
  sourceType: 'agent',
  sources: ['agent'],
  status: 'online',
  lastSeen: NOW_MS - 15 * 60_000,
  cpu: { current: 22 },
  memory: { total: 32 * 1024 ** 3, used: 16 * 1024 ** 3, free: 16 * 1024 ** 3, current: 50 },
  ...overrides,
});

const makeStandaloneVm = (overrides: Partial<Resource> = {}): Resource => ({
  id: 'agent:kvm-host-1:libvirt:app-vm',
  type: 'vm',
  name: 'app-vm',
  displayName: 'app-vm',
  parentId: 'agent:kvm-host-1',
  parentName: 'kvm-host-1',
  platformId: 'agent',
  platformType: 'agent',
  sourceType: 'agent',
  sources: ['agent'],
  status: 'online',
  lastSeen: NOW_MS - 15 * 60_000,
  cpu: { current: 34 },
  memory: { total: 8 * 1024 ** 3, used: 4 * 1024 ** 3, free: 4 * 1024 ** 3, current: 50 },
  metricsTarget: {
    resourceType: 'vm',
    resourceId: 'agent:kvm-host-1:libvirt:app-vm',
  },
  virtualMachine: {
    runtimeState: 'running',
    hypervisor: 'libvirt',
    vcpus: 4,
  },
  ...overrides,
});

beforeEach(() => {
  vi.useFakeTimers();
  vi.setSystemTime(NOW_MS);
  getResourceMock.mockReset();
  getResourceMock.mockResolvedValue(null);
});

afterEach(() => {
  cleanup();
  vi.useRealTimers();
});

describe('ResourceDetailDrawer standalone and availability freshness', () => {
  it('elevates directly opened stale and collection-errored standalone machines out of false-green Online', () => {
    const staleMachine = makeStandaloneHost({
      sourceStatus: {
        agent: { status: 'stale', lastSeen: isoAgo(15) },
      },
    });
    const { unmount } = render(() => (
      <ResourceDetailDrawer presentation="table-row" resource={staleMachine} />
    ));

    expect(screen.getByRole('img', { name: 'Stale' })).toHaveClass('bg-amber-500');
    unmount();

    const erroredMachine = makeStandaloneHost({
      id: 'agent:kvm-host-err',
      sourceStatus: {
        agent: { status: 'error', error: 'connection refused', lastSeen: isoAgo(10) },
      },
    });
    render(() => <ResourceDetailDrawer presentation="table-row" resource={erroredMachine} />);
    expect(screen.getByRole('img', { name: 'Collection error' })).toHaveClass('bg-amber-500');
  });

  it('titles a renamed machine with its saved name beside the reported hostname', () => {
    render(() => (
      <ResourceDetailDrawer
        presentation="table-row"
        resource={makeStandaloneHost()}
        machineNaming={{
          metadataId: 'kvm-host-1',
          customName: 'Lab hypervisor',
          reportedName: 'kvm-host-1',
        }}
      />
    ));

    expect(screen.getByRole('heading', { name: 'Lab hypervisor' })).toBeInTheDocument();
    expect(screen.getByTitle('Reported hostname')).toHaveTextContent('kvm-host-1');
  });

  it('uses parentHost staleness for standalone VM status and live-ticking deferred history when passed or resolved by parentId', async () => {
    const staleParent = makeStandaloneHost({
      sourceStatus: {
        agent: { status: 'stale', lastSeen: isoAgo(15) },
      },
    });
    const vmWithoutOwnStaleFlag = makeStandaloneVm();

    const { unmount } = render(() => (
      <ResourceDetailDrawer
        presentation="table-row"
        resource={vmWithoutOwnStaleFlag}
        parentHost={staleParent}
      />
    ));

    expect(screen.getByRole('img', { name: 'Stale' })).toHaveClass('bg-amber-500');
    const history = screen.getByTestId('standalone-history');
    expect(history).toHaveAttribute('data-current-cpu', '');
    expect(history).toHaveAttribute('data-current-memory', '');
    expect(history).toHaveAttribute('data-deferred-cpu', '34');
    expect(history).toHaveAttribute('data-deferred-memory', '50');
    expect(history).toHaveAttribute(
      'data-deferred-cpu-message',
      'Host agent has not reported recently (15m ago). Showing last known VM state and metrics.',
    );

    vi.advanceTimersByTime(60_000);
    expect(history).toHaveAttribute(
      'data-deferred-cpu-message',
      'Host agent has not reported recently (16m ago). Showing last known VM state and metrics.',
    );
    unmount();

    // Direct open without parentHost prop resolves parentHost via ResourceAPI.getResource(parentId).
    vi.setSystemTime(NOW_MS);
    getResourceMock.mockResolvedValueOnce(staleParent);
    render(() => (
      <ResourceDetailDrawer presentation="table-row" resource={vmWithoutOwnStaleFlag} />
    ));

    await waitFor(() => {
      expect(screen.getByRole('img', { name: 'Stale' })).toHaveClass('bg-amber-500');
      expect(screen.getByTestId('standalone-history')).toHaveAttribute('data-current-cpu', '');
      expect(screen.getByTestId('standalone-history')).toHaveAttribute('data-deferred-cpu', '34');
    });
    expect(getResourceMock).toHaveBeenCalledWith('agent:kvm-host-1', expect.any(Object));
  });

  it('elevates directly opened stale availability checks out of false-green Online while keeping fresh checks green', () => {
    const makeAvailabilityCheck = (overrides: Partial<Resource> = {}): Resource => ({
      id: 'availability:api-health',
      type: 'network-endpoint',
      name: 'API Health',
      displayName: 'API Health',
      platformId: 'availability',
      platformType: 'availability',
      sourceType: 'api',
      sources: ['availability'],
      status: 'online',
      lastSeen: NOW_MS - 15 * 60_000,
      availability: {
        targetId: 'api-health',
        address: 'https://api.example.test/health',
        protocol: 'https',
        enabled: true,
        available: true,
        latencyMillis: 24,
        pollIntervalSeconds: 60,
        lastChecked: isoAgo(15),
      },
      ...overrides,
    });

    const { unmount } = render(() => (
      <ResourceDetailDrawer presentation="table-row" resource={makeAvailabilityCheck()} />
    ));
    expect(screen.getByRole('img', { name: 'Stale' })).toHaveClass('bg-amber-500');
    unmount();

    const freshCheck = makeAvailabilityCheck({
      id: 'availability:api-fresh',
      lastSeen: NOW_MS - 10_000,
      availability: {
        targetId: 'api-fresh',
        address: 'https://api.example.test/health',
        protocol: 'https',
        enabled: true,
        available: true,
        latencyMillis: 24,
        pollIntervalSeconds: 60,
        lastChecked: new Date(NOW_MS - 10_000).toISOString(),
      },
    });
    render(() => <ResourceDetailDrawer presentation="table-row" resource={freshCheck} />);
    expect(screen.getByRole('img', { name: 'Online' })).toHaveClass('bg-emerald-500');
  });
});
