import { cleanup, render, screen } from '@solidjs/testing-library';
import { afterEach, beforeAll, beforeEach, describe, expect, it, vi } from 'vitest';
import { LazyGuestDrawerHistory } from '@/components/Workloads/LazyGuestDrawerHistory';
import type { GuestDrawerHistoryDeferredMetric } from '@/components/Workloads/guestDrawerModel';
import type { Resource } from '@/types/resource';
import { ResourceDetailDrawer } from '../ResourceDetailDrawer';

beforeAll(async () => {
  await Promise.all([LazyGuestDrawerHistory.preload()]);
}, 30_000);

const NOW_MS = Date.parse('2026-12-22T11:30:00Z');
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
      data-testid="proxmox-secondary-history"
      data-current-cpu={props.currentMetrics?.cpu ?? ''}
      data-current-memory={props.currentMetrics?.memory ?? ''}
      data-current-disk={props.currentMetrics?.disk ?? ''}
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

const makePBS = (overrides: Partial<Resource> = {}): Resource => ({
  id: 'pbs:pbs-main',
  type: 'pbs',
  name: 'pbs-main',
  displayName: 'pbs-main',
  platformId: 'pbs-main',
  platformType: 'proxmox-pbs',
  platformScopes: ['proxmox-pbs'],
  sourceType: 'api',
  sources: ['pbs'],
  status: 'online',
  lastSeen: NOW_MS - 60_000,
  cpu: { current: 24.5 },
  memory: { total: 32_000, used: 12_800, free: 19_200, current: 40.0 },
  disk: { total: 100_000, used: 62_000, free: 38_000, current: 62.0 },
  metricsTarget: { resourceType: 'agent', resourceId: 'pbs-main' },
  pbs: { connectionHealth: 'healthy', datastores: [] },
  ...overrides,
});

const makePMG = (overrides: Partial<Resource> = {}): Resource => ({
  id: 'pmg:mx-main',
  type: 'pmg',
  name: 'mx-main',
  displayName: 'mx-main',
  platformId: 'mx-main',
  platformType: 'proxmox-pmg',
  platformScopes: ['proxmox-pmg'],
  sourceType: 'api',
  sources: ['pmg'],
  status: 'online',
  lastSeen: NOW_MS - 60_000,
  cpu: { current: 18.0 },
  memory: { total: 16_000, used: 7_200, free: 8_800, current: 45.0 },
  metricsTarget: { resourceType: 'agent', resourceId: 'mx-main' },
  pmg: { instanceId: 'mx-main', nodeCount: 1 },
  ...overrides,
});

const makeCeph = (overrides: Partial<Resource> = {}): Resource => ({
  id: 'ceph:cluster-a',
  type: 'ceph',
  name: 'ceph-a',
  displayName: 'ceph-a',
  platformId: 'pve-a',
  platformType: 'proxmox-pve',
  platformScopes: ['proxmox-pve'],
  sourceType: 'api',
  sources: ['proxmox'],
  status: 'online',
  lastSeen: NOW_MS - 60_000,
  disk: { total: 100_000, used: 55_000, free: 45_000, current: 55.0 },
  metricsTarget: { resourceType: 'storage', resourceId: 'ceph-a' },
  ceph: {
    healthStatus: 'HEALTH_OK',
    numMons: 3,
    numMgrs: 2,
    numOsds: 6,
    numOsdsUp: 6,
    numOsdsIn: 6,
    numPGs: 128,
  },
  ...overrides,
});

describe('ResourceDetailDrawer Proxmox secondary freshness alignment', () => {
  beforeEach(() => {
    vi.useFakeTimers();
    vi.setSystemTime(NOW_MS);
  });

  afterEach(() => {
    cleanup();
    vi.useRealTimers();
  });

  it('defers stale PBS host metrics with live-ticking age and avoids false-green direct drawer status', async () => {
    const resource = makePBS({
      sourceStatus: {
        pbs: { status: 'stale', lastSeen: isoAgo(18) },
      },
    });

    render(() => <ResourceDetailDrawer resource={resource} onClose={() => {}} />);

    expect(screen.getByRole('img', { name: 'PBS data stale · 18m' })).toBeInTheDocument();
    const history = await screen.findByTestId('proxmox-secondary-history');
    expect(history).toHaveAttribute('data-current-cpu', '');
    expect(history).toHaveAttribute('data-current-memory', '');
    expect(history).toHaveAttribute('data-deferred-cpu', '24.5');
    expect(history).toHaveAttribute('data-deferred-memory', '40');
    expect(history.getAttribute('data-deferred-cpu-message')).toContain('Stale (18m).');

    vi.advanceTimersByTime(60_000);
    expect(history.getAttribute('data-deferred-cpu-message')).toContain('Stale (19m).');
  });

  it('preserves live Pulse Agent metrics on a hybrid PBS host when only PBS polling is stale', async () => {
    const resource = makePBS({
      sources: ['pbs', 'agent'],
      sourceStatus: {
        pbs: { status: 'stale', lastSeen: isoAgo(25) },
        agent: { status: 'online', lastSeen: isoAgo(1) },
      },
    });

    render(() => <ResourceDetailDrawer resource={resource} onClose={() => {}} />);

    const history = await screen.findByTestId('proxmox-secondary-history');
    expect(history).toHaveAttribute('data-current-cpu', '24.5');
    expect(history).toHaveAttribute('data-current-memory', '40');
    expect(history).toHaveAttribute('data-deferred-cpu', '');
  });

  it('defers stale/errored PMG host metrics with live-ticking age and avoids false-green direct drawer status', async () => {
    const resource = makePMG({
      sourceStatus: {
        pmg: { status: 'error', error: '503 Service Unavailable', lastSeen: isoAgo(14) },
      },
    });

    render(() => <ResourceDetailDrawer resource={resource} onClose={() => {}} />);

    expect(screen.getByRole('img', { name: 'Readings stale · 14m' })).toBeInTheDocument();
    const history = await screen.findByTestId('proxmox-secondary-history');
    expect(history).toHaveAttribute('data-current-cpu', '');
    expect(history).toHaveAttribute('data-current-memory', '');
    expect(history).toHaveAttribute('data-deferred-cpu', '18');
    expect(history.getAttribute('data-deferred-cpu-message')).toContain(
      'PMG collection error: 503 Service Unavailable (last report 14m ago).',
    );

    vi.advanceTimersByTime(60_000);
    expect(history.getAttribute('data-deferred-cpu-message')).toContain('(last report 15m ago).');
  });

  it('defers stale Ceph usage metrics with live-ticking age and avoids false-green direct drawer status', async () => {
    const resource = makeCeph({
      sourceStatus: {
        proxmox: { status: 'error', error: 'API timeout', lastSeen: isoAgo(20) },
      },
    });

    render(() => <ResourceDetailDrawer resource={resource} onClose={() => {}} />);

    expect(screen.getByRole('img', { name: 'Poll failed · 20m' })).toBeInTheDocument();
    const history = await screen.findByTestId('proxmox-secondary-history');
    expect(history).toHaveAttribute('data-current-usage', '');
    expect(Number(history.getAttribute('data-deferred-usage'))).toBeCloseTo(55, 5);
    expect(history.getAttribute('data-deferred-usage-message')).toContain(
      'Ceph collection error: API timeout (last report 20m ago).',
    );

    vi.advanceTimersByTime(60_000);
    expect(history.getAttribute('data-deferred-usage-message')).toContain('(last report 21m ago).');
  });
});
