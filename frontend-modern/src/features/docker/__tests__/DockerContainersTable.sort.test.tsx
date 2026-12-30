import { cleanup, fireEvent, render, screen, waitFor } from '@solidjs/testing-library';
import { Route, Router } from '@solidjs/router';
import { createSignal, type JSX } from 'solid-js';
import { createStore, reconcile } from 'solid-js/store';
import { afterEach, describe, expect, it, vi } from 'vitest';

import type { Resource } from '@/types/resource';
import type { Alert } from '@/types/api';
import { DockerContainersTable } from '../DockerContainersTable';

const [activeAlerts, setActiveAlerts] = createStore<Record<string, Alert>>({});
vi.mock('@/contexts/appRuntime', async (importOriginal) => ({
  ...(await importOriginal<typeof import('@/contexts/appRuntime')>()),
  useWebSocket: () => ({ activeAlerts }),
}));

vi.mock('@/api/monitoring', () => ({
  MonitoringAPI: {},
}));

vi.mock('@/stores/notifications', () => ({
  notificationStore: {
    success: vi.fn(),
    error: vi.fn(),
  },
}));

vi.mock('@/stores/containerUpdates', () => ({
  clearContainerUpdateState: vi.fn(),
  getContainerUpdateState: vi.fn(() => undefined),
  markContainerQueued: vi.fn(),
  markContainerUpdateError: vi.fn(),
  markContainerUpdateSuccess: vi.fn(),
  updateStates: vi.fn(() => ({})),
}));

vi.mock('@/stores/systemSettings', () => ({
  areSystemSettingsLoaded: () => true,
  addedPages: () => ({}),
  shouldHideDockerUpdateActions: () => false,
}));

vi.mock('@/components/shared/responsive', () => ({
  ResponsiveMetricCell: (props: { type: string; resourceId?: string }) => (
    <div
      data-testid={`responsive-${props.type}-metric`}
      data-resource-id={props.resourceId ?? ''}
    />
  ),
}));

vi.mock('@/components/Workloads/StackedMemoryBar', () => ({
  StackedMemoryBar: () => <div data-testid="stacked-memory-bar" />,
}));

const makeContainer = ({
  id,
  host,
  ...overrides
}: Partial<Resource> & { id: string; host: string }): Resource => ({
  id,
  name: id,
  displayName: id,
  platformId: 'docker-1',
  platformType: 'docker',
  sourceType: 'agent',
  sources: ['docker'],
  status: 'running',
  type: 'app-container',
  lastSeen: 1_700_000_000_000,
  ...overrides,
  docker: {
    agentId: `agent-${host}`,
    hostname: host,
    containerState: 'running',
    image: 'nginx:latest',
    ...(overrides.docker ?? {}),
  },
});

// Two hosts with mixed statuses so both the attention-first default order and
// the within-group user sort are observable.
const FIXTURE: Resource[] = [
  makeContainer({ id: 'alpha', host: 'host-a', cpu: { current: 20 } }),
  makeContainer({
    id: 'zulu',
    host: 'host-a',
    status: 'stopped',
    cpu: undefined,
    docker: { agentId: 'agent-host-a', hostname: 'host-a', containerState: 'exited', exitCode: 1 },
  }),
  makeContainer({ id: 'mike', host: 'host-a', cpu: { current: 80 } }),
  makeContainer({ id: 'bravo', host: 'host-b', cpu: { current: 10 } }),
  makeContainer({ id: 'yankee', host: 'host-b', cpu: { current: 55 } }),
];

const renderTable = (resources = FIXTURE, showToolbar = false) =>
  render(() => (
    <Router>
      <Route
        path="/"
        component={
          (() => (
            <DockerContainersTable
              resources={resources}
              emptyIcon={<span />}
              emptyTitle="No containers"
              emptyDescription="No containers"
              showToolbar={showToolbar}
            />
          )) as () => JSX.Element
        }
      />
    </Router>
  ));

// Row order including group boundaries: group header rows render as
// `group:<host>`, container rows as their id.
const visibleRowOrder = (container: HTMLElement): string[] =>
  Array.from(
    container.querySelectorAll('tr[data-docker-container-row], tr[data-docker-host-group]'),
  ).map((row) =>
    row.hasAttribute('data-docker-host-group')
      ? `group:${row.getAttribute('data-docker-host-group')}`
      : (row.getAttribute('data-docker-container-row') ?? ''),
  );

const headerFor = (label: string): HTMLElement => {
  const header = screen
    .getAllByRole('columnheader')
    .find((th) => th.textContent?.trim().startsWith(label));
  if (!header) throw new Error(`No column header labelled ${label}`);
  return header;
};

afterEach(() => {
  window.history.pushState({}, '', '/');
  window.localStorage.clear();
  cleanup();
  setActiveAlerts(reconcile({}));
  vi.clearAllMocks();
});

it('keeps update alerts in the active filter without repeating a visible update warning', async () => {
  const [rows, setRows] = createStore([
    makeContainer({
      id: 'vpn',
      host: 'east',
      docker: {
        hostSourceId: 'east',
        containerId: 'vpn-id',
        containerState: 'running',
        updateStatus: { updateAvailable: true, lastChecked: '2026-12-01T00:00:00Z' },
      },
    }),
  ]);
  const alert: Alert = {
    id: 'image',
    type: 'docker-container-update',
    level: 'warning',
    resourceId: 'docker:east/vpn-id',
    resourceName: 'vpn',
    node: 'east',
    instance: 'Docker',
    value: 1,
    threshold: 0,
    message: 'Update available',
    acknowledged: false,
    startTime: '2026-12-01T00:00:00Z',
  };
  setActiveAlerts({ image: alert });
  const { container } = renderTable(rows, true);
  fireEvent.click(screen.getByRole('button', { name: 'Active alerts' }));
  await waitFor(() => expect(visibleRowOrder(container)).toContain('vpn'));
  expect(container.querySelector('.docker-container-update-cell')).toBeVisible();
  expect(screen.queryByRole('button', { name: /Warning · Update Available/ })).toBeNull();
  setActiveAlerts({ cpu: { ...alert, id: 'cpu', type: 'cpu', level: 'critical' } });
  expect(screen.getByRole('button', { name: 'Critical · CPU' })).toBeVisible();
  setRows(0, 'docker', 'updateStatus', { updateAvailable: false, error: 'Registry offline' });
  expect(
    screen.getByRole('button', { name: /Critical · CPU, Warning · Update Available/ }),
  ).toBeVisible();
  setRows(0, 'docker', 'updateStatus', { updateAvailable: true, error: undefined });
  expect(screen.getByRole('button', { name: 'Critical · CPU' })).toBeVisible();
  setActiveAlerts(reconcile({ image: { ...alert, level: 'critical' } }));
  expect(screen.getByRole('button', { name: 'Critical · Update Available' })).toBeVisible();
});

it('keeps Docker health visible while filtering containers by live, host-scoped alerts', async () => {
  const resources = ['east', 'west'].map((host) =>
    makeContainer({
      id: host,
      host,
      name: 'db',
      docker: {
        hostSourceId: host,
        containerId: 'db-id',
        containerState: 'running',
        health: 'healthy',
      },
    }),
  );
  const alert: Alert = {
    id: 'memory',
    type: 'docker-container-memory-limit',
    level: 'warning',
    resourceId: 'docker:east/db-id',
    resourceName: 'db',
    node: 'east',
    instance: 'Docker',
    value: 91,
    threshold: 90,
    message: 'Memory above limit',
    startTime: '2026-12-01T00:00:00Z',
    acknowledged: true,
  };
  const { container } = renderTable(resources, true);
  const toggle = screen.getByRole('button', { name: 'Active alerts' });
  fireEvent.click(toggle);
  await waitFor(() =>
    expect(screen.getByText('No containers match current filters')).toBeVisible(),
  );
  await waitFor(() => expect(window.location.search).toContain('alerts=active'));
  setActiveAlerts({ memory: alert, cpu: { ...alert, id: 'cpu', type: 'cpu', level: 'critical' } });
  await waitFor(() => expect(visibleRowOrder(container)).toContain('east'));
  expect(visibleRowOrder(container)).not.toContain('west');
  const row = container.querySelector('[data-docker-container-row="east"]');
  const marker = screen.getByRole('button', { name: 'Critical · CPU, Warning · Memory Limit' });
  expect(marker).toHaveTextContent('2');
  expect(row).not.toHaveTextContent('Critical · CPU');
  fireEvent.click(marker);
  expect(container.querySelector('[data-inline-detail-row]')).toBeNull();
  expect(row).toHaveTextContent('Healthy');
  setActiveAlerts(reconcile({ memory: alert }));
  expect(screen.getByRole('button', { name: 'Warning · Memory Limit' }).textContent).toBe('');
  expect(row).not.toHaveTextContent('Warning · Memory Limit');
  setActiveAlerts(reconcile({}));
  expect(screen.getByText('No containers match current filters')).toBeVisible();
  fireEvent.click(screen.getByRole('button', { name: 'Clear filters' }));
  await waitFor(() => expect(visibleRowOrder(container)).toContain('west'));
  await waitFor(() => expect(window.location.search).toBe(''));
});

describe('DockerContainersTable host groups', () => {
  it('names the engine and a silent host once on the group header, not per row', () => {
    const resources = FIXTURE.map((resource) => ({
      ...resource,
      docker: { ...resource.docker, runtime: 'docker', runtimeVersion: '27.5.1' },
    })) as Resource[];
    const staleHost = {
      id: 'agent:host-a',
      name: 'host-a',
      displayName: 'host-a',
      type: 'docker-host',
      platformType: 'docker',
      status: 'degraded',
      health: { verdict: 'stale', reasons: [{ code: 'telemetry_stale', detail: '1h' }] },
      docker: { hostname: 'host-a' },
    } as unknown as Resource;
    const { container } = render(() => (
      <Router>
        <Route
          path="/"
          component={
            (() => (
              <DockerContainersTable
                resources={resources}
                hosts={[staleHost]}
                emptyIcon={<span />}
                emptyTitle="No containers"
                emptyDescription="No containers"
                showToolbar={false}
              />
            )) as () => JSX.Element
          }
        />
      </Router>
    ));

    const hostA = container.querySelector('tr[data-docker-host-group="host-a"]')!;
    const hostB = container.querySelector('tr[data-docker-host-group="host-b"]')!;
    expect(hostA).toHaveTextContent('docker 27.5.1');
    expect(hostA.querySelector('[data-docker-host-group-stale]')).toHaveTextContent(
      'Stale data · 1h',
    );
    expect(hostB.querySelector('[data-docker-host-group-stale]')).toBeNull();
    expect(screen.queryByRole('columnheader', { name: /^Host/ })).not.toBeInTheDocument();
    expect(screen.queryByRole('columnheader', { name: /^Engine/ })).not.toBeInTheDocument();
  });
});

describe('DockerContainersTable grouped sorting', () => {
  it('ignores a saved engine sort while grouped, where the engine column is hidden', () => {
    const rows = [
      makeContainer({
        id: 'alpha',
        host: 'host-a',
        docker: { agentId: 'agent-host-a', hostname: 'host-a', runtime: 'podman' },
      }),
      makeContainer({
        id: 'zulu',
        host: 'host-a',
        status: 'stopped',
        docker: {
          agentId: 'agent-host-a',
          hostname: 'host-a',
          runtime: 'docker',
          containerState: 'exited',
          exitCode: 1,
        },
      }),
      makeContainer({
        id: 'mike',
        host: 'host-a',
        docker: { agentId: 'agent-host-a', hostname: 'host-a', runtime: 'docker' },
      }),
      makeContainer({ id: 'bravo', host: 'host-b' }),
    ];
    const renderRows = () =>
      render(() => (
        <Router>
          <Route
            path="/"
            component={
              (() => (
                <DockerContainersTable
                  resources={rows}
                  emptyIcon={<span />}
                  emptyTitle="No containers"
                  emptyDescription="No containers"
                  showToolbar={false}
                />
              )) as () => JSX.Element
            }
          />
        </Router>
      ));

    // A sort saved in flat mode on a column grouped mode hides must not
    // silently reorder the grouped rows (podman would otherwise lead).
    window.localStorage.setItem('dockerContainersSortKey', 'runtime');
    window.localStorage.setItem('dockerContainersSortDirection', 'desc');
    const { container } = renderRows();
    expect(visibleRowOrder(container)).toEqual([
      'group:host-a',
      'zulu',
      'alpha',
      'mike',
      'group:host-b',
      'bravo',
    ]);
  });

  it('names every engine a host group reports when the host has no engine metadata', () => {
    const mixed = [
      makeContainer({
        id: 'one',
        host: 'host-a',
        docker: {
          agentId: 'agent-host-a',
          hostname: 'host-a',
          runtime: 'docker',
          runtimeVersion: '27.5.1',
        },
      }),
      makeContainer({
        id: 'two',
        host: 'host-a',
        docker: {
          agentId: 'agent-host-a',
          hostname: 'host-a',
          runtime: 'podman',
          runtimeVersion: '5.2.1',
        },
      }),
      makeContainer({ id: 'three', host: 'host-b' }),
    ];
    const { container } = render(() => (
      <Router>
        <Route
          path="/"
          component={
            (() => (
              <DockerContainersTable
                resources={mixed}
                emptyIcon={<span />}
                emptyTitle="No containers"
                emptyDescription="No containers"
                showToolbar={false}
              />
            )) as () => JSX.Element
          }
        />
      </Router>
    ));
    expect(container.querySelector('tr[data-docker-host-group="host-a"]')).toHaveTextContent(
      'docker 27.5.1, podman 5.2.1',
    );
  });
});

describe('DockerContainersTable user sorting', () => {
  it('keeps a column that live data added until a filter changes', async () => {
    window.history.replaceState(null, '', '/');
    const alpha = (docker: Resource['docker'] = {}) =>
      makeContainer({ id: 'alpha', host: 'host-a', docker: { uptimeSeconds: 3600, ...docker } });
    const bravo = makeContainer({ id: 'bravo', host: 'host-a', docker: { uptimeSeconds: 3600 } });
    const [resources, setResources] = createSignal<Resource[]>([alpha(), bravo]);
    render(() => (
      <Router>
        <Route
          path="/"
          component={() => (
            <DockerContainersTable
              resources={resources()}
              emptyIcon={<span />}
              emptyTitle="No containers"
              emptyDescription="No containers"
              showToolbar
            />
          )}
        />
      </Router>
    ));
    const headers = () => screen.getAllByRole('columnheader').map((header) => header.textContent);
    const calm = headers();
    expect(calm.some((label) => label?.includes('State'))).toBe(false);

    setResources([alpha({ health: 'starting' }), bravo]);
    const checking = headers();
    expect(checking.some((label) => label?.includes('State'))).toBe(true);

    setResources([alpha({ health: 'healthy' }), bravo]);
    expect(headers()).toEqual(checking);

    fireEvent.input(screen.getByPlaceholderText(/search/i), { target: { value: 'bravo' } });
    await waitFor(() => expect(headers()).toEqual(calm));
  });

  it('sorts within host groups without changing the group order', () => {
    const { container } = renderTable();

    // Built-in order: attention first (zulu exited non-zero), then names.
    expect(visibleRowOrder(container)).toEqual([
      'group:host-a',
      'zulu',
      'alpha',
      'mike',
      'group:host-b',
      'bravo',
      'yankee',
    ]);

    fireEvent.click(headerFor('Container'));
    expect(headerFor('Container')).toHaveAttribute('aria-sort', 'ascending');
    expect(visibleRowOrder(container)).toEqual([
      'group:host-a',
      'alpha',
      'mike',
      'zulu',
      'group:host-b',
      'bravo',
      'yankee',
    ]);

    fireEvent.click(headerFor('Container'));
    expect(headerFor('Container')).toHaveAttribute('aria-sort', 'descending');
    expect(visibleRowOrder(container)).toEqual([
      'group:host-a',
      'zulu',
      'mike',
      'alpha',
      'group:host-b',
      'yankee',
      'bravo',
    ]);

    // Third click clears back to the built-in attention-first order.
    fireEvent.click(headerFor('Container'));
    expect(headerFor('Container')).not.toHaveAttribute('aria-sort');
    expect(visibleRowOrder(container)).toEqual([
      'group:host-a',
      'zulu',
      'alpha',
      'mike',
      'group:host-b',
      'bravo',
      'yankee',
    ]);
  });

  it('sorts metric columns descending first with missing values last', () => {
    const { container } = renderTable();

    fireEvent.click(headerFor('CPU'));
    expect(headerFor('CPU')).toHaveAttribute('aria-sort', 'descending');
    // zulu reports no CPU metric, so it sinks to the bottom of its group.
    expect(visibleRowOrder(container)).toEqual([
      'group:host-a',
      'mike',
      'alpha',
      'zulu',
      'group:host-b',
      'yankee',
      'bravo',
    ]);
  });

  it('persists the chosen sort across a remount', () => {
    const first = renderTable();
    fireEvent.click(headerFor('Container'));
    expect(visibleRowOrder(first.container)).toEqual([
      'group:host-a',
      'alpha',
      'mike',
      'zulu',
      'group:host-b',
      'bravo',
      'yankee',
    ]);
    expect(window.localStorage.getItem('dockerContainersSortKey')).toBe('container');
    expect(window.localStorage.getItem('dockerContainersSortDirection')).toBe('asc');

    cleanup();

    const second = renderTable();
    expect(headerFor('Container')).toHaveAttribute('aria-sort', 'ascending');
    expect(visibleRowOrder(second.container)).toEqual([
      'group:host-a',
      'alpha',
      'mike',
      'zulu',
      'group:host-b',
      'bravo',
      'yankee',
    ]);
  });
});

describe('DockerContainersTable host filter', () => {
  const alpha = makeContainer({ id: 'alpha', host: 'host-a' });
  const bravo = makeContainer({ id: 'bravo', host: 'host-b' });
  const charlie = makeContainer({ id: 'charlie', host: 'host-c' });
  const addFilter = () => screen.queryByRole('combobox', { name: 'Filter' });

  it('follows the second host as it arrives and leaves', () => {
    const [rows, setRows] = createStore([alpha]);
    renderTable(rows, true);
    expect(addFilter()).not.toBeInTheDocument();

    setRows([alpha, bravo]);
    expect(addFilter()).toBeInTheDocument();
    expect(screen.getByRole('option', { name: 'Host: host-b' })).toBeInTheDocument();

    setRows(reconcile([alpha]));
    expect(addFilter()).not.toBeInTheDocument();
  });

  it('keeps an open value list and its typed query through resource updates', async () => {
    const [rows, setRows] = createStore([alpha, bravo]);
    renderTable(rows, true);
    fireEvent.change(addFilter()!, {
      target: {
        value: screen.getByRole<HTMLOptionElement>('option', { name: 'Host: host-a' }).value,
      },
    });
    fireEvent.click(await screen.findByRole('button', { name: /^Host:/ }));
    const query = screen.getByRole('combobox', { name: 'Filter Host values' });
    fireEvent.input(query, { target: { value: 'host-' } });

    setRows([alpha, bravo, charlie]);

    expect(screen.getByRole('combobox', { name: 'Filter Host values' })).toBe(query);
    expect(query).toHaveValue('host-');
    expect(screen.getByRole('option', { name: 'host-c' })).toBeInTheDocument();
  });

  it('keeps a selected host removable when it is the only host left', async () => {
    const [rows, setRows] = createStore([alpha, bravo]);
    const { container } = renderTable(rows, true);
    fireEvent.change(addFilter()!, {
      target: {
        value: screen.getByRole<HTMLOptionElement>('option', { name: 'Host: host-a' }).value,
      },
    });
    await screen.findByRole('button', { name: 'Remove Host filter' });

    setRows(reconcile([bravo]));
    expect(visibleRowOrder(container)).not.toContain('bravo');

    fireEvent.click(screen.getByRole('button', { name: 'Remove Host filter' }));
    await waitFor(() => expect(visibleRowOrder(container)).toContain('bravo'));
    expect(addFilter()).not.toBeInTheDocument();
  });
});
