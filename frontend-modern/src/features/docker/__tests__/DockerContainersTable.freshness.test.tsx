import { Route, Router } from '@solidjs/router';
import { cleanup, render, screen, within } from '@solidjs/testing-library';
import type { JSX } from 'solid-js';
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest';

import type { Alert } from '@/types/api';
import type { Resource } from '@/types/resource';
import type { MetricDisplayThresholds } from '@/utils/metricThresholds';

import { DockerContainersTable } from '../DockerContainersTable';
import { DockerHostIdentitiesProvider, buildDockerHostIdentities } from '../dockerHostIdentity';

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

const makeHost = (id: string, hostname: string, overrides: Partial<Resource> = {}): Resource => ({
  id,
  name: hostname,
  displayName: hostname,
  platformId: 'homelab',
  platformType: 'docker',
  sourceType: 'hybrid',
  status: 'online',
  type: 'agent',
  lastSeen: NOW_MS - 30_000,
  docker: {
    hostname,
    hostSourceId: id,
    runtime: 'docker',
    runtimeVersion: '27.5.1',
  } as Resource['docker'],
  ...overrides,
});

const makeContainer = (
  id: string,
  name: string,
  host: Resource,
  overrides: Partial<Resource> = {},
): Resource => ({
  id,
  name,
  displayName: name,
  parentId: host.id,
  platformId: 'homelab',
  platformType: 'docker',
  sourceType: 'agent',
  status: 'running',
  type: 'app-container',
  lastSeen: NOW_MS - 30_000,
  cpu: { current: 18 },
  memory: { total: 1_073_741_824, used: 268_435_456, free: 805_306_368, current: 25 },
  docker: {
    hostname: host.docker?.hostname ?? host.name,
    hostSourceId: host.id,
    containerId: `cid-${id}`,
    containerState: 'running',
    image: `ghcr.io/example/${name}:1.0`,
    restartCount: 2,
    uptimeSeconds: 86_400,
    runtime: 'docker',
    runtimeVersion: '27.5.1',
    ...overrides.docker,
  },
  ...overrides,
});

const renderTable = (containers: Resource[], hosts: Resource[]) => {
  const identities = () => buildDockerHostIdentities(hosts);
  return render(() => (
    <Router>
      <Route
        path="/"
        component={
          (() => (
            <DockerHostIdentitiesProvider value={identities}>
              <DockerContainersTable
                resources={containers}
                hosts={hosts}
                emptyIcon={<span />}
                emptyTitle="No containers"
                emptyDescription="No containers"
              />
            </DockerHostIdentitiesProvider>
          )) as () => JSX.Element
        }
      />
    </Router>
  ));
};

beforeEach(() => {
  vi.useFakeTimers();
  vi.setSystemTime(NOW_MS);
  window.localStorage.clear();
  window.history.replaceState({}, '', '/');
});

afterEach(() => {
  cleanup();
  vi.useRealTimers();
  vi.clearAllMocks();
});

describe('DockerContainersTable multi-source freshness and stale dimming', () => {
  it('aligns host group headers, container dots, inline cues, live ages, and dimmed metrics without false stale on unified hosts', () => {
    const unifiedLiveHost = makeHost('agent:docker-unified', 'docker-unified', {
      health: {
        verdict: 'stale',
        reasons: [{ code: 'telemetry_stale', detail: '22m' }],
      },
      sourceStatus: {
        docker: { status: 'connected', lastSeen: isoAgo(1) },
        agent: { status: 'connected', lastSeen: isoAgo(1) },
        proxmox: { status: 'stale', lastSeen: isoAgo(22) },
      },
    });
    const staleHost = makeHost('agent:docker-stale', 'docker-stale', {
      status: 'online',
      sourceStatus: {
        docker: { status: 'stale', lastSeen: isoAgo(25) },
        agent: { status: 'connected', lastSeen: isoAgo(1) },
      },
    });
    const errorHost = makeHost('agent:docker-error', 'docker-error', {
      status: 'online',
      sourceStatus: {
        docker: {
          status: 'error',
          lastSeen: isoAgo(12),
          error: 'Cannot connect to Docker daemon socket',
        },
        agent: { status: 'connected', lastSeen: isoAgo(1) },
      },
    });

    const liveContainer = makeContainer('ct:live', 'caddy', unifiedLiveHost, {
      health: {
        verdict: 'stale',
        reasons: [{ code: 'telemetry_stale', detail: '22m' }],
      },
      sourceStatus: {
        docker: { status: 'connected', lastSeen: isoAgo(1) },
        proxmox: { status: 'stale', lastSeen: isoAgo(22) },
      },
    });
    const staleContainer = makeContainer('ct:stale', 'postgres', staleHost, {
      sourceStatus: {
        docker: { status: 'stale', lastSeen: isoAgo(25) },
      },
    });
    const unhealthyStaleContainer = makeContainer('ct:stale-unhealthy', 'worker', staleHost, {
      sourceStatus: {
        docker: { status: 'stale', lastSeen: isoAgo(25) },
      },
      docker: {
        hostname: 'docker-stale',
        hostSourceId: staleHost.id,
        containerId: 'cid-worker',
        containerState: 'running',
        health: 'unhealthy',
        image: 'ghcr.io/example/worker:1.0',
        restartCount: 3,
        uptimeSeconds: 7_200,
      },
    });
    const errorContainer = makeContainer('ct:error', 'redis', errorHost);

    const { container } = renderTable(
      [liveContainer, staleContainer, unhealthyStaleContainer, errorContainer],
      [unifiedLiveHost, staleHost, errorHost],
    );

    // Unified live host: Docker is connected while Proxmox is stale -> stays green, not stale.
    const liveGroup = container.querySelector<HTMLElement>(
      'tr[data-docker-host-group="docker-unified"]',
    )!;
    expect(liveGroup.querySelector('[data-docker-host-group-stale]')).toBeNull();
    expect(liveGroup.querySelector('[title="Online"]')).not.toBeNull();

    const liveRow = container.querySelector<HTMLElement>(
      'tr[data-docker-container-row="ct:live"]',
    )!;
    expect(liveRow.querySelector('[title="Running"]')).not.toBeNull();
    expect(liveRow.querySelector('[data-docker-stale="container"]')).toBeNull();
    expect(within(liveRow).getByTestId('responsive-cpu-metric').closest('td')).not.toHaveClass(
      'last-known-reading',
    );
    expect(within(liveRow).getByTestId('stacked-memory-bar').closest('td')).not.toHaveClass(
      'last-known-reading',
    );

    // Stale host: amber group dot + live-ticking stale cue; running container turns amber and dims.
    const staleGroup = container.querySelector<HTMLElement>(
      'tr[data-docker-host-group="docker-stale"]',
    )!;
    expect(staleGroup.querySelector('[title="Stale data"]')).not.toBeNull();
    expect(staleGroup.querySelector('[data-docker-host-group-stale]')).toHaveTextContent(
      'Stale data · 25m',
    );

    const staleRow = container.querySelector<HTMLElement>(
      'tr[data-docker-container-row="ct:stale"]',
    )!;
    expect(staleRow.querySelector('[title="Stale data"]')).not.toBeNull();
    expect(staleRow.querySelector('[title="Running"]')).toBeNull();
    expect(staleRow.querySelector('[data-docker-stale="container"]')).toHaveTextContent(
      'Stale data · 25m',
    );
    expect(within(staleRow).getByTestId('responsive-cpu-metric').closest('td')).toHaveClass(
      'last-known-reading',
    );
    expect(within(staleRow).getByTestId('stacked-memory-bar').closest('td')).toHaveClass(
      'last-known-reading',
    );
    expect(within(staleRow).getByText('2').closest('td')).toHaveClass('last-known-reading');
    expect(within(staleRow).getByText('1d').closest('td')).toHaveClass('last-known-reading');
    // Identity stays crisp.
    expect(within(staleRow).getByText('postgres').closest('td')).not.toHaveClass(
      'last-known-reading',
    );

    // Unhealthy container on stale host keeps its danger dot while still showing stale cue and dimming.
    const unhealthyRow = container.querySelector<HTMLElement>(
      'tr[data-docker-container-row="ct:stale-unhealthy"]',
    )!;
    expect(unhealthyRow.querySelector('[title="Unhealthy"]')).not.toBeNull();
    expect(unhealthyRow.querySelector('[data-docker-stale="container"]')).toHaveTextContent(
      'Stale data · 25m',
    );
    expect(within(unhealthyRow).getByTestId('responsive-cpu-metric').closest('td')).toHaveClass(
      'last-known-reading',
    );

    // Collection-error host: amber group dot + Collection error cue; container inherits host error.
    const errorGroup = container.querySelector<HTMLElement>(
      'tr[data-docker-host-group="docker-error"]',
    )!;
    expect(errorGroup.querySelector('[title="Collection error"]')).not.toBeNull();
    const errorGroupCue = errorGroup.querySelector('[data-docker-host-group-stale]')!;
    expect(errorGroupCue).toHaveTextContent('Collection error · 12m');
    expect(errorGroup.querySelector('[data-docker-stale="host-group"]')).toHaveAttribute(
      'title',
      expect.stringContaining('Cannot connect to Docker daemon socket'),
    );

    const errorRow = container.querySelector<HTMLElement>(
      'tr[data-docker-container-row="ct:error"]',
    )!;
    expect(errorRow.querySelector('[title="Collection error"]')).not.toBeNull();
    expect(errorRow.querySelector('[data-docker-stale="container"]')).toHaveTextContent(
      'Collection error · 12m',
    );
    expect(within(errorRow).getByTestId('responsive-cpu-metric').closest('td')).toHaveClass(
      'last-known-reading',
    );

    // Live relative-time clock ticks both group header and container cues together.
    vi.advanceTimersByTime(60_000);
    expect(staleGroup.querySelector('[data-docker-host-group-stale]')).toHaveTextContent(
      'Stale data · 26m',
    );
    expect(staleRow.querySelector('[data-docker-stale="container"]')).toHaveTextContent(
      'Stale data · 26m',
    );
    expect(errorGroup.querySelector('[data-docker-host-group-stale]')).toHaveTextContent(
      'Collection error · 13m',
    );
    expect(errorRow.querySelector('[data-docker-stale="container"]')).toHaveTextContent(
      'Collection error · 13m',
    );
  });

  it('surfaces inline cues, dimmed metrics, and Attention filtering in flat single-host mode', () => {
    const soloHost = makeHost('agent:solo-docker', 'solo-docker', {
      status: 'online',
      sourceStatus: {
        docker: {
          status: 'error',
          lastSeen: isoAgo(14),
          error: 'permission denied on /var/run/docker.sock',
        },
        agent: { status: 'connected', lastSeen: isoAgo(1) },
      },
    });
    const soloContainer = makeContainer('ct:solo', 'homepage', soloHost);

    const { container } = renderTable([soloContainer], [soloHost]);

    // Single-host mode is flat (no host group header), so the container row carries the cue itself.
    expect(container.querySelector('[data-docker-host-group]')).toBeNull();
    const row = container.querySelector<HTMLElement>('tr[data-docker-container-row="ct:solo"]')!;
    expect(row.querySelector('[title="Collection error"]')).not.toBeNull();
    expect(row.querySelector('[data-docker-stale="container"]')).toHaveTextContent(
      'Collection error · 14m',
    );
    expect(within(row).getByTestId('responsive-cpu-metric').closest('td')).toHaveClass(
      'last-known-reading',
    );

    // Toolbar status chips agree with the row: Degraded 1, Healthy 0.
    expect(screen.getByRole('button', { name: /Attention,\s*1/i })).toBeInTheDocument();
    expect(screen.getByRole('button', { name: /Healthy,\s*0/i })).toBeInTheDocument();
  });

  it('puts a problem state under the name in the phone layout, and a healthy one nowhere', () => {
    vi.spyOn(HTMLElement.prototype, 'clientWidth', 'get').mockReturnValue(300);
    const host = makeHost('agent:solo-docker', 'solo-docker');
    const bad = makeContainer('ct:bad', 'document-ingest-worker', host, {
      docker: { health: 'unhealthy' } as Resource['docker'],
    });
    const good = makeContainer('ct:good', 'homepage', host);

    const { container } = renderTable([bad, good], [host]);
    const nameCell = (id: string) =>
      container.querySelector(`tr[data-docker-container-row="${id}"] td`) as HTMLElement;
    expect(nameCell('ct:bad')).toHaveTextContent(/Unhealthy/);
    expect(nameCell('ct:good')).not.toHaveTextContent(/Healthy/);
  });

  it('sorts parent-host stale/errored containers ahead of healthy unified-host containers in flat mode', () => {
    window.localStorage.setItem('dockerContainersGroupingMode', 'flat');

    const unifiedHealthyHost = makeHost('agent:docker-unified', 'docker-unified', {
      status: 'online',
      health: {
        verdict: 'stale',
        reasons: [{ code: 'telemetry_stale', detail: '22m' }],
      },
      sourceStatus: {
        docker: { status: 'connected', lastSeen: isoAgo(1) },
        agent: { status: 'connected', lastSeen: isoAgo(1) },
        proxmox: { status: 'stale', lastSeen: isoAgo(22) },
      },
    });
    const staleHost = makeHost('agent:docker-stale', 'docker-stale', {
      status: 'online',
      health: {
        verdict: 'stale',
        reasons: [{ code: 'telemetry_stale', detail: '25m' }],
      },
      sourceStatus: {
        docker: { status: 'stale', lastSeen: isoAgo(25) },
        agent: { status: 'connected', lastSeen: isoAgo(1) },
      },
    });
    const erroredHost = makeHost('agent:docker-error', 'docker-error', {
      status: 'online',
      sourceStatus: {
        docker: {
          status: 'error',
          lastSeen: isoAgo(12),
          error: 'Cannot connect to Docker daemon socket',
        },
        agent: { status: 'connected', lastSeen: isoAgo(1) },
      },
    });

    // Alphabetically earlier live container on a unified host whose Proxmox source is stale,
    // plus alphabetically later containers inheriting Docker staleness/error from parentHost.
    const alphaLive = makeContainer('ct:alpha-live', 'alpha-live', unifiedHealthyHost, {
      health: {
        verdict: 'stale',
        reasons: [{ code: 'telemetry_stale', detail: '22m' }],
      },
      sourceStatus: {
        docker: { status: 'connected', lastSeen: isoAgo(1) },
        proxmox: { status: 'stale', lastSeen: isoAgo(22) },
      },
    });
    const omegaStale = makeContainer('ct:omega-stale', 'omega-stale', staleHost);
    const zetaError = makeContainer('ct:zeta-error', 'zeta-error', erroredHost);

    const { container } = renderTable(
      [alphaLive, omegaStale, zetaError],
      [unifiedHealthyHost, staleHost, erroredHost],
    );

    expect(container.querySelector('[data-docker-host-group]')).toBeNull();
    const renderedIds = Array.from(container.querySelectorAll('tr[data-docker-container-row]')).map(
      (row) => row.getAttribute('data-docker-container-row'),
    );
    expect(renderedIds).toEqual(['ct:omega-stale', 'ct:zeta-error', 'ct:alpha-live']);
  });
});
