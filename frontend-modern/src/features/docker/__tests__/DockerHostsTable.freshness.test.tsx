import { cleanup, render, screen, within } from '@solidjs/testing-library';
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest';

import type { Alert, Disk } from '@/types/api';
import type { Resource } from '@/types/resource';
import type { MetricDisplayThresholds } from '@/utils/metricThresholds';

import { DockerHostsTable } from '../DockerHostsTable';

const NOW_MS = Date.parse('2026-12-21T12:15:00Z');
const isoAgo = (minutes: number) => new Date(NOW_MS - minutes * 60_000).toISOString();

const activeAlertsMock = vi.hoisted(() => ({}) as Record<string, Alert>);

vi.mock('@/components/shared/responsive', () => ({
  ResponsiveMetricCell: (props: {
    type: string;
    isRunning?: boolean;
    resourceId?: string;
    thresholds?: MetricDisplayThresholds | null;
  }) => (
    <div
      data-testid={`responsive-${props.type}-metric`}
      data-resource-id={props.resourceId ?? ''}
      data-running={String(props.isRunning)}
    />
  ),
}));

vi.mock('@/contexts/appRuntime', () => ({
  useWebSocket: () => ({ activeAlerts: activeAlertsMock }),
}));

vi.mock('@/stores/alertsActivation', () => ({
  useAlertsActivation: () => ({
    detectionEnabled: () => true,
    getMetricThresholds: () => ({ warning: 80, critical: 90 }),
  }),
}));

vi.mock('@/components/Workloads/StackedMemoryBar', () => ({
  StackedMemoryBar: (props: { used: number; total: number }) => (
    <div
      data-testid="stacked-memory-bar"
      data-used={String(props.used)}
      data-total={String(props.total)}
    />
  ),
}));

vi.mock('@/components/Workloads/StackedDiskBar', () => ({
  StackedDiskBar: (props: { disks?: Disk[]; aggregateDisk?: Disk }) => (
    <div data-testid="stacked-disk-bar" data-disks={String(props.disks?.length ?? 0)} />
  ),
}));

const makeDockerHost = (overrides: Partial<Resource> = {}): Resource => ({
  id: 'agent:docker-01',
  name: 'docker-01',
  displayName: 'docker-01',
  platformId: 'homelab',
  platformType: 'docker',
  sourceType: 'hybrid',
  status: 'online',
  type: 'agent',
  lastSeen: NOW_MS - 15_000,
  uptime: 432_000,
  temperature: 48,
  cpu: { current: 28 },
  memory: { total: 16_000, used: 6_400, free: 9_600, current: 40 },
  disk: { total: 100_000, used: 42_000, free: 58_000, current: 42 },
  docker: {
    hostname: 'docker-01',
    runtimeVersion: '27.5.1',
    containerCount: 8,
  } as NonNullable<Resource['docker']> & { runtimeVersion?: string; containerCount?: number },
  ...overrides,
});

beforeEach(() => {
  vi.useFakeTimers();
  vi.setSystemTime(NOW_MS);
});

afterEach(() => {
  cleanup();
  vi.useRealTimers();
  vi.clearAllMocks();
});

describe('DockerHostsTable multi-source freshness', () => {
  it('renders collection-error and stale banners, amber dots, inline cues, and dimmed metrics while keeping unrelated-stale hosts green', () => {
    const hosts: Resource[] = [
      makeDockerHost({
        id: 'agent:docker-error',
        name: 'docker-error',
        displayName: 'docker-error',
        docker: {
          hostname: 'docker-error',
          runtimeVersion: '27.5.1',
          containerCount: 5,
        } as Resource['docker'],
        sourceStatus: {
          docker: {
            status: 'error',
            lastSeen: isoAgo(12),
            error: 'Cannot connect to Docker daemon socket',
          },
          agent: { status: 'connected', lastSeen: isoAgo(1) },
        },
      }),
      makeDockerHost({
        id: 'agent:docker-stale',
        name: 'docker-stale',
        displayName: 'docker-stale',
        docker: {
          hostname: 'docker-stale',
          runtimeVersion: '27.5.1',
          containerCount: 4,
        } as Resource['docker'],
        sourceStatus: {
          docker: { status: 'stale', lastSeen: isoAgo(25) },
          agent: { status: 'connected', lastSeen: isoAgo(1) },
        },
      }),
      makeDockerHost({
        id: 'agent:docker-pve-stale',
        name: 'docker-pve-stale',
        displayName: 'docker-pve-stale',
        docker: {
          hostname: 'docker-pve-stale',
          runtimeVersion: '27.5.1',
          containerCount: 9,
        } as Resource['docker'],
        health: { verdict: 'stale', reasons: [{ code: 'telemetry_stale', detail: '30m' }] },
        sourceStatus: {
          docker: { status: 'connected', lastSeen: isoAgo(1) },
          agent: { status: 'connected', lastSeen: isoAgo(1) },
          proxmox: { status: 'stale', lastSeen: isoAgo(30) },
        },
      }),
    ];

    render(() => (
      <DockerHostsTable
        resources={hosts}
        emptyIcon={<span />}
        emptyTitle="No hosts"
        emptyDescription="No hosts"
        showToolbar={false}
      />
    ));

    // Separate top banners name the errored and stale Docker hosts and exclude the healthy one.
    const collectionBanner = screen.getByTestId('docker-hosts-collection-error-banner');
    expect(collectionBanner).toHaveTextContent('Some Docker host collections failed.');
    expect(collectionBanner).toHaveTextContent('docker-error');
    expect(collectionBanner).not.toHaveTextContent('docker-pve-stale');

    const staleBanner = screen.getByTestId('docker-hosts-stale-banner');
    expect(staleBanner).toHaveTextContent('Some Docker host readings are stale.');
    expect(staleBanner).toHaveTextContent('docker-stale');
    expect(staleBanner).not.toHaveTextContent('docker-pve-stale');

    // Collection-error row: amber dot (not green), inline cue, error tooltip, dimmed bars & temp.
    const errorRow = document.querySelector(
      '[data-docker-host-row="agent:docker-error"]',
    ) as HTMLElement;
    expect(errorRow.querySelector('[title="Collection error"]')).toBeInTheDocument();
    const errorCue = errorRow.querySelector('[data-docker-stale="host"]');
    expect(errorCue).toHaveTextContent('Collection error');
    expect(errorCue).toHaveTextContent('12m');
    expect(errorCue).toHaveAttribute(
      'title',
      expect.stringContaining('Cannot connect to Docker daemon socket'),
    );
    expect(errorRow.querySelectorAll('td.last-known-reading')).toHaveLength(3);
    expect(errorRow.querySelector('[data-docker-host-stale] .sr-only')).toHaveTextContent(
      'Docker collection error, no report for 12m',
    );

    // Stale row: amber dot, inline cue with live age, dimmed metrics.
    const staleRow = document.querySelector(
      '[data-docker-host-row="agent:docker-stale"]',
    ) as HTMLElement;
    expect(staleRow.querySelector('[title="Stale data"]')).toBeInTheDocument();
    const staleCue = staleRow.querySelector('[data-docker-stale="host"]');
    expect(staleCue).toHaveTextContent('Stale');
    expect(staleCue).toHaveTextContent('25m');
    expect(staleRow.querySelectorAll('td.last-known-reading')).toHaveLength(3);
    expect(staleRow.querySelector('[data-docker-host-stale] .sr-only')).toHaveTextContent(
      'No report for 25m',
    );

    // Unified host with healthy Docker + agent and unrelated stale Proxmox source stays green Online.
    const healthyRow = document.querySelector(
      '[data-docker-host-row="agent:docker-pve-stale"]',
    ) as HTMLElement;
    expect(healthyRow.querySelector('[title="Online"]')).toBeInTheDocument();
    expect(healthyRow.querySelector('[data-docker-stale="host"]')).toBeNull();
    expect(healthyRow.querySelector('[data-docker-host-stale]')).toBeNull();
    expect(healthyRow.querySelectorAll('td.last-known-reading')).toHaveLength(0);
    expect(within(healthyRow).getByText('5d')).toBeInTheDocument();
  });

  it('omits the top host stale banner when showStaleBanner is false and keeps offline rows red without duplicate name cue', () => {
    render(() => (
      <DockerHostsTable
        resources={[
          makeDockerHost({
            id: 'agent:docker-offline',
            name: 'docker-offline',
            displayName: 'docker-offline',
            status: 'offline',
            health: {
              verdict: 'critical',
              reasons: [
                { code: 'offline', detail: '' },
                { code: 'telemetry_stale', detail: '14m' },
              ],
            },
          }),
        ]}
        emptyIcon={<span />}
        emptyTitle="No hosts"
        emptyDescription="No hosts"
        showToolbar={false}
        showStaleBanner={false}
      />
    ));

    expect(screen.queryByTestId('docker-hosts-stale-banner')).not.toBeInTheDocument();
    expect(screen.queryByTestId('docker-hosts-collection-error-banner')).not.toBeInTheDocument();

    const offlineRow = document.querySelector(
      '[data-docker-host-row="agent:docker-offline"]',
    ) as HTMLElement;
    expect(offlineRow.querySelector('[title="Offline"]')).toBeInTheDocument();
    expect(offlineRow.querySelector('[data-docker-stale="host"]')).toBeNull();
    expect(offlineRow.querySelector('[data-docker-host-stale] .sr-only')).toHaveTextContent(
      'No report for 14m',
    );
  });
});
