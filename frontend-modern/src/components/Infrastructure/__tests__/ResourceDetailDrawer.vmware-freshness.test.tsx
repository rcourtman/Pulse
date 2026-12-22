import { cleanup, render, screen } from '@solidjs/testing-library';
import { afterEach, beforeAll, beforeEach, describe, expect, it, vi } from 'vitest';
import { LazyGuestDrawerHistory } from '@/components/Workloads/LazyGuestDrawerHistory';
import type { GuestDrawerHistoryDeferredMetric } from '@/components/Workloads/guestDrawerModel';
import type { Resource } from '@/types/resource';
import { ResourceDetailDrawer } from '../ResourceDetailDrawer';

beforeAll(async () => {
  await Promise.all([LazyGuestDrawerHistory.preload()]);
}, 30_000);

const NOW_MS = Date.parse('2026-12-22T08:30:00Z');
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
      data-testid="vmware-history"
      data-current-cpu={props.currentMetrics?.cpu ?? ''}
      data-current-memory={props.currentMetrics?.memory ?? ''}
      data-current-disk={props.currentMetrics?.disk ?? ''}
      data-current-usage={props.currentMetrics?.usage ?? ''}
      data-deferred-cpu={props.deferredMetrics?.cpu?.lastKnownValue ?? ''}
      data-deferred-cpu-message={props.deferredMetrics?.cpu?.message ?? ''}
      data-deferred-memory={props.deferredMetrics?.memory?.lastKnownValue ?? ''}
      data-deferred-disk={props.deferredMetrics?.disk?.lastKnownValue ?? ''}
      data-deferred-usage={props.deferredMetrics?.usage?.lastKnownValue ?? ''}
      data-deferred-usage-message={props.deferredMetrics?.usage?.message ?? ''}
    />
  ),
  GuestDrawerHistoryRangeSelect: () => <div data-testid="range-select" />,
}));

const makeVmwareHost = (overrides: Partial<Resource> = {}): Resource => ({
  id: 'vmware:vc-prod:host:host-101',
  type: 'agent',
  name: 'esxi-01.lab.local',
  displayName: 'esxi-01.lab.local',
  platformId: 'vc-prod',
  platformType: 'vmware-vsphere',
  platformScopes: ['vmware-vsphere'],
  sourceType: 'api',
  sources: ['vmware-vsphere'],
  status: 'online',
  lastSeen: NOW_MS - 60_000,
  cpu: { current: 48.5 },
  memory: { total: 64_000, used: 40_000, free: 24_000, current: 62.5 },
  metricsTarget: {
    resourceType: 'agent',
    resourceId: 'vmware:vc-prod:host:host-101',
  },
  vmware: {
    entityType: 'host',
    managedObjectId: 'host-101',
    connectionName: 'Prod vCenter',
    vcenterHost: 'vcsa-prod.lab.local',
    powerState: 'poweredOn',
  },
  ...overrides,
});

const makeVmwareVM = (overrides: Partial<Resource> = {}): Resource => ({
  id: 'vmware:vc-prod:vm:vm-1002',
  type: 'vm',
  name: 'warehouse-etl-01',
  displayName: 'warehouse-etl-01',
  platformId: 'vc-prod',
  platformType: 'vmware-vsphere',
  platformScopes: ['vmware-vsphere'],
  sourceType: 'api',
  sources: ['vmware-vsphere'],
  status: 'running',
  lastSeen: NOW_MS - 60_000,
  cpu: { current: 52.0 },
  memory: { total: 16_000, used: 10_240, free: 5_760, current: 64.0 },
  disk: { total: 100_000, used: 42_000, free: 58_000, current: 42.0 },
  metricsTarget: {
    resourceType: 'vm',
    resourceId: 'vmware:vc-prod:vm:vm-1002',
  },
  vmware: {
    entityType: 'vm',
    managedObjectId: 'vm-1002',
    connectionName: 'Prod vCenter',
    vcenterHost: 'vcsa-prod.lab.local',
    runtimeHostName: 'esxi-01.lab.local',
    powerState: 'poweredOn',
  },
  ...overrides,
});

const makeVmwareDatastore = (overrides: Partial<Resource> = {}): Resource => ({
  id: 'vmware:vc-prod:datastore:ds-2',
  type: 'storage',
  name: 'archive-stale',
  displayName: 'archive-stale',
  platformId: 'vc-prod',
  platformType: 'vmware-vsphere',
  platformScopes: ['vmware-vsphere'],
  sourceType: 'api',
  sources: ['vmware-vsphere'],
  status: 'online',
  lastSeen: NOW_MS - 60_000,
  disk: { total: 20_000, used: 15_600, free: 4_400, current: 78.0 },
  metricsTarget: {
    resourceType: 'storage',
    resourceId: 'vmware:vc-prod:datastore:ds-2',
  },
  vmware: {
    entityType: 'datastore',
    managedObjectId: 'ds-2',
    connectionName: 'Prod vCenter',
    vcenterHost: 'vcsa-prod.lab.local',
    datastoreAccessible: true,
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

describe('ResourceDetailDrawer VMware freshness', () => {
  it('shows amber Stale data dot and live-ticking deferred chart metrics on directly opened stale vSphere VMs', () => {
    render(() => (
      <ResourceDetailDrawer
        presentation="table-row"
        resource={makeVmwareVM({
          sourceStatus: {
            vmware: { status: 'stale', lastSeen: isoAgo(25) },
          },
        })}
      />
    ));

    expect(screen.getByRole('img', { name: 'Stale data' })).toHaveClass('bg-amber-500');
    const history = screen.getByTestId('vmware-history');
    expect(history).toHaveAttribute('data-current-cpu', '');
    expect(history).toHaveAttribute('data-current-memory', '');
    expect(history).toHaveAttribute('data-current-disk', '');
    expect(history).toHaveAttribute('data-deferred-cpu', '52');
    expect(history).toHaveAttribute('data-deferred-memory', '64');
    expect(history).toHaveAttribute('data-deferred-disk', '42');
    expect(history).toHaveAttribute(
      'data-deferred-cpu-message',
      'vCenter has not updated this VM recently (last report 25m ago).',
    );

    vi.advanceTimersByTime(60_000);
    expect(screen.getByTestId('vmware-history')).toHaveAttribute(
      'data-deferred-cpu-message',
      'vCenter has not updated this VM recently (last report 26m ago).',
    );
  });

  it('shows Collection error dot and deferred error message for pending-with-error vSphere VMs without borrowing unrelated stale ages', () => {
    render(() => (
      <ResourceDetailDrawer
        presentation="table-row"
        resource={makeVmwareVM({
          sourceStatus: {
            vmware: { status: 'pending', error: 'dial tcp 10.0.0.5:443: connection refused' },
            agent: { status: 'stale', lastSeen: isoAgo(47) },
          },
          health: {
            verdict: 'stale',
            reasons: [{ code: 'telemetry_stale', detail: '47m' }],
          },
        })}
      />
    ));

    expect(screen.getByRole('img', { name: 'Collection error' })).toHaveClass('bg-amber-500');
    const history = screen.getByTestId('vmware-history');
    expect(history).toHaveAttribute('data-current-cpu', '');
    expect(history).toHaveAttribute('data-deferred-cpu', '52');
    expect(history).toHaveAttribute(
      'data-deferred-cpu-message',
      'vCenter collection error: dial tcp 10.0.0.5:443: connection refused.',
    );
  });

  it('preserves live Pulse Agent metrics on hybrid vSphere VMs and hosts while agent is connected, and defers when agent is absent', () => {
    const { unmount } = render(() => (
      <ResourceDetailDrawer
        presentation="table-row"
        resource={makeVmwareVM({
          sources: ['vmware-vsphere', 'agent'],
          sourceStatus: {
            vmware: { status: 'stale', lastSeen: isoAgo(20) },
            agent: { status: 'connected', lastSeen: isoAgo(1) },
          },
          agent: { stale: false },
        })}
      />
    ));

    const liveVmHistory = screen.getByTestId('vmware-history');
    expect(liveVmHistory).toHaveAttribute('data-current-cpu', '52');
    expect(liveVmHistory).toHaveAttribute('data-current-memory', '64');
    expect(liveVmHistory).toHaveAttribute('data-deferred-cpu', '');
    unmount();

    render(() => (
      <ResourceDetailDrawer
        presentation="table-row"
        resource={makeVmwareHost({
          sourceStatus: {
            vmware: { status: 'stale', lastSeen: isoAgo(18) },
          },
        })}
      />
    ));

    expect(screen.getByRole('img', { name: 'Stale data' })).toHaveClass('bg-amber-500');
    const hostHistory = screen.getByTestId('vmware-history');
    expect(hostHistory).toHaveAttribute('data-current-cpu', '');
    expect(hostHistory).toHaveAttribute('data-deferred-cpu', '48.5');
    expect(hostHistory).toHaveAttribute(
      'data-deferred-cpu-message',
      'vCenter has not updated this host recently (last report 18m ago).',
    );
  });

  it('defers stale vSphere datastore usage and keeps healthy vSphere resources green and live', () => {
    const { unmount } = render(() => (
      <ResourceDetailDrawer
        presentation="table-row"
        resource={makeVmwareDatastore({
          sourceStatus: {
            vmware: { status: 'stale', lastSeen: isoAgo(22) },
          },
        })}
      />
    ));

    expect(screen.getByRole('img', { name: 'Stale data' })).toHaveClass('bg-amber-500');
    const staleStorage = screen.getByTestId('vmware-history');
    expect(staleStorage).toHaveAttribute('data-current-usage', '');
    expect(staleStorage).toHaveAttribute('data-deferred-usage', '78');
    expect(staleStorage).toHaveAttribute(
      'data-deferred-usage-message',
      'vCenter has not updated this datastore recently (last report 22m ago).',
    );
    unmount();

    render(() => (
      <ResourceDetailDrawer
        presentation="table-row"
        resource={makeVmwareVM({
          sourceStatus: {
            vmware: { status: 'online', lastSeen: isoAgo(1) },
          },
        })}
      />
    ));

    expect(screen.getByRole('img', { name: 'Online' })).toHaveClass('bg-emerald-500');
    expect(screen.getByTestId('vmware-history')).toHaveAttribute('data-current-cpu', '52');
    expect(screen.getByTestId('vmware-history')).toHaveAttribute('data-deferred-cpu', '');
  });
});
