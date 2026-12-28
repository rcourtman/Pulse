import { cleanup, fireEvent, render, screen } from '@solidjs/testing-library';
import { Route, Router } from '@solidjs/router';
import type { JSX } from 'solid-js';
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest';

import type { Resource } from '@/types/resource';
import { STORAGE_KEYS } from '@/utils/localStorage';

import { DockerContainersTable } from '../DockerContainersTable';
import { DockerHostsTable } from '../DockerHostsTable';
import { createDockerHistoryLens } from '../dockerRowHistoryLens';

const getMetricsHistory = vi.hoisted(() => vi.fn());
const viewport = vi.hoisted(() => ({ mobile: false }));

vi.mock('@/api/charts', async (importOriginal) => {
  const original = await importOriginal<typeof import('@/api/charts')>();
  return { ...original, ChartsAPI: { ...original.ChartsAPI, getMetricsHistory } };
});
vi.mock('@/api/monitoring', () => ({ MonitoringAPI: {} }));
vi.mock('@/stores/systemSettings', () => ({
  areSystemSettingsLoaded: () => true,
  addedPages: () => ({}),
  shouldHideDockerUpdateActions: () => false,
}));
vi.mock('@/contexts/appRuntime', () => ({
  useWebSocket: () => ({ activeAlerts: {} }),
}));
vi.mock('@/stores/alertsActivation', () => ({
  useAlertsActivation: () => ({
    detectionEnabled: () => true,
    getMetricThresholds: () => ({ warning: 80, critical: 90 }),
  }),
}));
vi.mock('@/hooks/useBreakpoint', async (importOriginal) => {
  const original = await importOriginal<typeof import('@/hooks/useBreakpoint')>();
  return {
    ...original,
    useBreakpoint: () => ({ ...original.useBreakpoint(), isMobile: () => viewport.mobile }),
  };
});

const host = (id: string, overrides: Partial<Resource> = {}): Resource => ({
  id: `agent:${id}`,
  name: id,
  displayName: id,
  platformId: 'homelab',
  platformType: 'docker',
  sourceType: 'agent',
  status: 'online',
  type: 'agent',
  lastSeen: Date.now(),
  cpu: { current: 42 },
  memory: { total: 8_000, used: 3_200, free: 4_800, current: 40 },
  disk: { total: 20_000, used: 12_500, free: 7_500, current: 62.5 },
  temperature: 61,
  ...overrides,
});

const container = (name: string, overrides: Partial<Resource> = {}): Resource => ({
  id: `docker-01/${name}`,
  name,
  displayName: name,
  platformId: 'homelab',
  platformType: 'docker',
  sourceType: 'agent',
  status: 'running',
  type: 'app-container',
  lastSeen: Date.now(),
  cpu: { current: 12 },
  memory: { total: 1_000, used: 250, free: 750, current: 25 },
  metricsTarget: { resourceType: 'app-container', resourceId: `docker-01:${name}` },
  docker: { hostname: 'docker-01', containerState: 'running', image: 'nginx:latest' },
  ...overrides,
});

const stale: Partial<Resource> = {
  health: { verdict: 'stale', reasons: [{ code: 'telemetry_stale', detail: '1h' }] },
};

const Empty = { emptyIcon: <span />, emptyTitle: 'None', emptyDescription: 'None' };

const renderRouted = (children: () => JSX.Element) =>
  render(() => (
    <Router>
      <Route path="*" component={children} />
    </Router>
  ));

const renderHosts = (resources: Resource[]) =>
  renderRouted(() => (
    <DockerHostsTable
      resources={resources}
      {...Empty}
      showToolbar={false}
      historyLens={createDockerHistoryLens()}
    />
  ));

const renderContainers = (resources: Resource[]) =>
  renderRouted(() => (
    <DockerContainersTable
      resources={resources}
      hosts={[host('docker-01')]}
      {...Empty}
      historyLens={createDockerHistoryLens()}
    />
  ));

const row = (kind: 'host' | 'container', id: string) =>
  document.querySelector(`[data-docker-${kind}-row="${id}"]`) as HTMLElement;
const hover = (element: HTMLElement) => fireEvent.pointerEnter(element, { pointerType: 'mouse' });
const settle = () => new Promise((resolve) => setTimeout(resolve, 20));

beforeEach(() => {
  // jsdom has no ResizeObserver; the resting bars measure their width with one.
  vi.stubGlobal(
    'ResizeObserver',
    class {
      observe() {}
      unobserve() {}
      disconnect() {}
    },
  );
  localStorage.clear();
  viewport.mobile = false;
  const points = [
    { timestamp: 1, value: 10 },
    { timestamp: 2, value: 20 },
  ];
  getMetricsHistory.mockReset();
  getMetricsHistory.mockImplementation(async (request: object) => ({
    ...request,
    start: 0,
    end: 2,
    metrics: { cpu: points, memory: points, disk: points, temperature: points },
  }));
});

afterEach(() => {
  cleanup();
  vi.restoreAllMocks();
  vi.unstubAllGlobals();
});

describe('Docker row history hover', () => {
  it("reads nothing until a host is hovered, then only that host's history", async () => {
    renderHosts([host('docker-01'), host('docker-02')]);
    await settle();
    expect(getMetricsHistory).not.toHaveBeenCalled();

    const target = row('host', 'agent:docker-02');
    hover(target);
    for (const metric of ['CPU', 'memory', 'disk', 'temperature']) {
      expect(
        await screen.findByRole('img', { name: new RegExp(`docker-02 ${metric} history`) }),
      ).toBeInTheDocument();
    }
    expect(target).toHaveAttribute('data-history-lens-active', 'true');
    await settle();
    expect(getMetricsHistory.mock.calls.map(([request]) => request)).toEqual([
      expect.objectContaining({ resourceType: 'agent', resourceId: 'docker-02', range: '1h' }),
    ]);

    fireEvent.pointerLeave(target, { pointerType: 'mouse' });
    expect(target).not.toHaveAttribute('data-history-lens-active');
    expect(screen.queryByRole('img', { name: /history/ })).not.toBeInTheDocument();
  });

  it("previews a running container from that container's own history", async () => {
    renderContainers([container('web', { cpu: { current: 6.54 } }), container('db')]);
    await settle();
    expect(getMetricsHistory).not.toHaveBeenCalled();

    hover(row('container', 'docker-01/web'));
    expect(
      await screen.findByRole('img', { name: /web CPU history, current 6\.5%/ }),
    ).toBeInTheDocument();
    expect(screen.getByRole('img', { name: /web memory history/ })).toBeInTheDocument();
    await settle();
    expect(getMetricsHistory.mock.calls.map(([request]) => request.resourceId)).toEqual([
      'docker-01:web',
    ]);
  });

  it('reads a row again only when it is hovered over a minute later', async () => {
    renderHosts([host('docker-01')]);
    const target = row('host', 'agent:docker-01');
    const revisit = async () => {
      fireEvent.pointerLeave(target, { pointerType: 'mouse' });
      hover(target);
      // The earlier line shows at once, whether or not a new read is under way.
      expect(target).toHaveAttribute('data-history-lens-active', 'true');
      await settle();
    };
    hover(target);
    await screen.findByRole('img', { name: /docker-01 CPU history/ });
    await revisit();
    expect(getMetricsHistory).toHaveBeenCalledTimes(1);

    const later = Date.now() + 61_000;
    vi.spyOn(Date, 'now').mockReturnValue(later);
    await revisit();
    expect(getMetricsHistory).toHaveBeenCalledTimes(2);
    await revisit();
    expect(getMetricsHistory).toHaveBeenCalledTimes(2);
  });

  it('keeps the bars and reads nothing in Details', async () => {
    localStorage.setItem(STORAGE_KEYS.WORKLOADS_METRIC_HOVER_MODE, 'details');
    renderHosts([host('docker-01')]);
    const target = row('host', 'agent:docker-01');
    hover(target);
    await settle();
    expect(target).not.toHaveAttribute('data-history-lens-active');
    expect(getMetricsHistory).not.toHaveBeenCalled();
  });

  it.each([
    ['stale', stale],
    ['offline', { status: 'offline' } as Partial<Resource>],
  ])('leaves a %s host on what it last reported', async (_state, overrides) => {
    renderHosts([host('docker-01', overrides)]);
    const target = row('host', 'agent:docker-01');
    const resting = target.textContent;
    hover(target);
    await settle();
    expect(target.textContent).toBe(resting);
    expect(target).not.toHaveAttribute('data-history-lens-active');
    expect(getMetricsHistory).not.toHaveBeenCalled();
  });

  it.each([
    ['stale', stale],
    [
      'stopped',
      {
        status: 'stopped',
        docker: { hostname: 'docker-01', containerState: 'exited', image: 'nginx:latest' },
      } as Partial<Resource>,
    ],
  ])('leaves a %s container on what it last reported', async (_state, overrides) => {
    renderContainers([container('web', overrides)]);
    hover(row('container', 'docker-01/web'));
    await settle();
    expect(getMetricsHistory).not.toHaveBeenCalled();
  });

  it('offers the hover choices in View, with the range only in History', async () => {
    renderContainers([container('web')]);
    fireEvent.click(await screen.findByRole('button', { name: /view/i }));
    expect(screen.getByText('Row hover')).toBeInTheDocument();
    expect(screen.getByText('History range')).toBeInTheDocument();
    fireEvent.click(screen.getByRole('button', { name: 'Details' }));
    expect(screen.queryByText('History range')).not.toBeInTheDocument();
  });

  it('has no hover choices and no history reads on a phone', async () => {
    viewport.mobile = true;
    renderContainers([container('web')]);
    hover(row('container', 'docker-01/web'));
    await settle();
    expect(screen.queryByRole('button', { name: /^view/i })).not.toBeInTheDocument();
    expect(getMetricsHistory).not.toHaveBeenCalled();
  });
});
