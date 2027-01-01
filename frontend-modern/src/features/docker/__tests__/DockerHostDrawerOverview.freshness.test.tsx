import { cleanup, render, screen, within } from '@solidjs/testing-library';
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest';

import type { Resource } from '@/types/resource';

import { DockerHostDrawerOverview } from '../DockerHostDrawerOverview';

const NOW_MS = Date.parse('2026-12-21T12:15:00Z');
const isoAgo = (minutes: number) => new Date(NOW_MS - minutes * 60_000).toISOString();

vi.mock('@/contexts/appRuntime', () => ({
  useWebSocket: () => ({ activeAlerts: {} }),
}));

vi.mock('@/stores/alertsActivation', () => ({
  useAlertsActivation: () => ({
    detectionEnabled: () => true,
    getMetricThresholds: () => ({ warning: 80, critical: 90 }),
  }),
}));

vi.mock('@/components/Workloads/GuestDrawerHistory', () => ({
  GuestDrawerHistory: (props: { liveReadingsAvailable?: boolean; currentMetrics?: unknown }) => (
    <div
      data-testid="mock-guest-drawer-history"
      data-live={String(props.liveReadingsAvailable)}
      data-has-current={String(Boolean(props.currentMetrics))}
    />
  ),
}));

const makeHost = (overrides: Partial<Resource> = {}): Resource => ({
  id: 'agent:docker-unified',
  name: 'docker-unified',
  displayName: 'docker-unified',
  platformId: 'homelab',
  platformType: 'docker',
  sourceType: 'hybrid',
  status: 'online',
  type: 'agent',
  lastSeen: NOW_MS - 10_000,
  cpu: { current: 19.8 },
  memory: { total: 34_359_738_368, used: 17_179_869_184, free: 17_179_869_184, current: 50 },
  disk: { total: 500_000_000_000, used: 210_000_000_000, free: 290_000_000_000, current: 42 },
  docker: {
    hostname: 'docker-unified',
    runtimeVersion: '27.5.1',
  } as Resource['docker'],
  ...overrides,
});

beforeEach(() => {
  vi.useFakeTimers({ toFake: ['Date'] });
  vi.setSystemTime(NOW_MS);
});

afterEach(() => {
  cleanup();
  vi.useRealTimers();
  vi.clearAllMocks();
});

describe('DockerHostDrawerOverview multi-source freshness', () => {
  it.each([
    ['online', 'online'],
    ['in warning', 'warning'],
  ] as const)(
    'keeps live readings on a host that is %s when only an unrelated source is stale',
    async (_, status) => {
      const host = makeHost({
        status,
        health: {
          verdict: 'stale',
          reasons: [{ code: 'telemetry_stale', detail: '30m' }],
        },
        sourceStatus: {
          docker: { status: 'connected', lastSeen: isoAgo(1) },
          agent: { status: 'connected', lastSeen: isoAgo(1) },
          proxmox: { status: 'stale', lastSeen: isoAgo(30) },
        },
      });

      render(() => (
        <DockerHostDrawerOverview
          host={host}
          historyTarget={{ resourceType: 'docker-host', resourceId: host.id }}
          currentMetrics={{ cpu: 19.8, memory: 50, disk: 42 }}
        />
      ));

      expect(screen.queryByTestId('docker-stale-readings-notice')).not.toBeInTheDocument();
      expect(screen.queryByTestId('docker-host-drawer-readings-withheld')).not.toBeInTheDocument();
      const history = await screen.findByTestId('mock-guest-drawer-history');
      expect(history).toHaveAttribute('data-live', 'true');
      expect(history).toHaveAttribute('data-has-current', 'true');
      expect(screen.getByTestId('docker-host-drawer-facts')).toHaveTextContent(
        '16.0 GB of 32.0 GB RAM',
      );
    },
  );

  it('withholds live readings with error detail when Docker collection fails', async () => {
    const host = makeHost({
      sourceStatus: {
        docker: {
          status: 'error',
          lastSeen: isoAgo(12),
          error: 'Cannot connect to Docker daemon',
        },
        agent: { status: 'connected', lastSeen: isoAgo(1) },
      },
    });

    render(() => (
      <DockerHostDrawerOverview
        host={host}
        historyTarget={{ resourceType: 'docker-host', resourceId: host.id }}
        currentMetrics={{ cpu: 41.5, memory: 50, disk: 42 }}
      />
    ));

    expect(screen.getByTestId('docker-stale-readings-notice')).toHaveTextContent(
      'Cannot connect to Docker daemon',
    );
    expect(screen.getByTestId('docker-host-drawer-readings-withheld')).toHaveTextContent(
      'Docker collection error. Showing its history only.',
    );
    const history = await screen.findByTestId('mock-guest-drawer-history');
    expect(history).toHaveAttribute('data-live', 'false');
    expect(history).toHaveAttribute('data-has-current', 'false');
    expect(screen.getByTestId('docker-host-drawer-facts')).not.toHaveTextContent(
      '16.0 GB of 32.0 GB RAM',
    );
    expect(screen.getByTestId('docker-host-drawer-facts')).toHaveTextContent('32.0 GB RAM');
  });

  it('advances the withheld-readings silence age live and keeps stale hot temperatures inside Details', async () => {
    vi.useRealTimers();
    vi.useFakeTimers({ toFake: ['Date', 'setInterval', 'clearInterval'], now: NOW_MS });

    const host = makeHost({
      temperature: 94,
      health: {
        verdict: 'stale',
        reasons: [{ code: 'telemetry_stale', detail: '12m' }],
      },
      sourceStatus: {
        docker: { status: 'stale', lastSeen: isoAgo(12) },
      },
    });

    render(() => (
      <DockerHostDrawerOverview
        host={host}
        historyTarget={{ resourceType: 'docker-host', resourceId: host.id }}
        currentMetrics={{ temperature: 94 }}
      />
    ));

    expect(screen.getByTestId('docker-host-drawer-readings-withheld')).toHaveTextContent(
      'No report for 12m. Showing its history only.',
    );
    expect(screen.getByTestId('docker-stale-readings-notice')).toHaveTextContent(
      'No Docker report for 12m',
    );
    // Stale retained temperature must not be lifted out of Details as a live critical exception.
    expect(screen.queryByTestId('docker-host-drawer-exceptions')).toBeNull();
    const details = screen.getByTestId('docker-host-technical-details');
    expect(within(details).getByText('CPU temp')).toBeInTheDocument();
    expect(within(details).getByText(/^94\s*°C$/)).toBeInTheDocument();

    vi.advanceTimersByTime(6 * 60_000);

    expect(screen.getByTestId('docker-host-drawer-readings-withheld')).toHaveTextContent(
      'No report for 18m. Showing its history only.',
    );
    expect(screen.getByTestId('docker-stale-readings-notice')).toHaveTextContent(
      'No Docker report for 18m',
    );
  });
});
