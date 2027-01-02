import { cleanup, fireEvent, render, screen, waitFor, within } from '@solidjs/testing-library';
import { createSignal, Show } from 'solid-js';
import { createStore, reconcile } from 'solid-js/store';
import { beforeAll, afterEach, beforeEach, describe, expect, it, vi } from 'vitest';
import { LazyResourceDetailDrawer } from '@/components/Infrastructure/LazyResourceDetailDrawer';
import { LazyGuestDrawerHistory } from '@/components/Workloads/LazyGuestDrawerHistory';

beforeAll(async () => {
  await Promise.all([LazyResourceDetailDrawer.preload(), LazyGuestDrawerHistory.preload()]);
}, 30_000);

import { AgentMetadataAPI } from '@/api/agentMetadata';
import { MonitoringAPI } from '@/api/monitoring';
import { syncSessionPresentationPolicy } from '@/stores/sessionPresentationPolicy';
import type { Alert } from '@/types/api';
import type { Resource } from '@/types/resource';
import { STORAGE_KEYS } from '@/utils/localStorage';
import { RELATIVE_TIME_TICK_MS, useRelativeTimeNow } from '@/utils/relativeTimeClock';
import { RESOURCE_METADATA_CHANGED_EVENT } from '@/utils/resourceMetadataEvents';
import { AgentsMachinesTable } from '../AgentsMachinesTable';
import { buildStandalonePostureSummary } from '../standalonePageModel';

vi.mock('@/components/Infrastructure/ResourceDetailDrawer', () => ({
  ResourceDetailDrawer: (props: {
    initialShowAccessContext?: boolean;
    initialShowHostDetails?: boolean;
    headerActions?: unknown;
  }) => (
    <div
      data-testid="resource-detail-drawer"
      data-initial-show-access-context={String(props.initialShowAccessContext ?? false)}
      data-initial-show-host-details={String(props.initialShowHostDetails ?? true)}
    >
      {props.headerActions as never}
    </div>
  ),
}));

vi.mock('@/api/agentMetadata', () => ({
  AgentMetadataAPI: {
    getAllMetadata: vi.fn(async () => ({})),
    deleteMetadata: vi.fn(async () => undefined),
  },
}));

vi.mock('@/api/monitoring', () => ({
  MonitoringAPI: {
    deleteAgent: vi.fn(async () => undefined),
  },
}));

const temperatureThresholds = vi.hoisted(() => ({
  value: undefined as { warning: number; critical: number } | undefined,
}));

// The real alerts store, except that a test can pin the node temperature
// thresholds the way a user's alert settings would.
vi.mock('@/stores/alertsActivation', async (importOriginal) => {
  const actual = await importOriginal<typeof import('@/stores/alertsActivation')>();
  return {
    ...actual,
    useAlertsActivation: () => {
      const store = actual.useAlertsActivation();
      return {
        ...store,
        getMetricThresholds: (...args: Parameters<typeof store.getMetricThresholds>) =>
          args[1] === 'temperature' && temperatureThresholds.value
            ? temperatureThresholds.value
            : store.getMetricThresholds(...args),
      };
    },
  };
});

// The websocket's activeAlerts is a Solid store, so rows must follow it live.
const activeAlertsRef = vi.hoisted(() => ({ current: {} as Record<string, Alert> }));

vi.mock('@/contexts/appRuntime', () => ({
  useWebSocket: () => ({ activeAlerts: activeAlertsRef.current }),
}));

vi.mock('@/stores/notifications', () => ({
  notificationStore: {
    success: vi.fn(),
    error: vi.fn(),
    info: vi.fn(),
    warning: vi.fn(),
  },
}));

vi.mock('@/components/Workloads/EnhancedCPUBar', () => ({
  EnhancedCPUBar: (props: {
    usage: number;
    loadAverage?: number;
    cores?: number;
    resourceId?: string;
  }) => (
    <div
      data-testid="agent-machine-cpu-bar"
      data-usage={props.usage}
      data-load-average={props.loadAverage}
      data-cores={props.cores}
      data-resource-id={props.resourceId}
    />
  ),
}));

vi.mock('@/components/Workloads/MetricBar', () => ({
  MetricBar: (props: { value: number; label: string; resourceId?: string }) => (
    <div
      data-testid="agent-machine-gpu-bar"
      data-value={props.value}
      data-label={props.label}
      data-resource-id={props.resourceId}
    />
  ),
}));

vi.mock('@/components/Workloads/StackedMemoryBar', () => ({
  StackedMemoryBar: (props: {
    used: number;
    total: number;
    percentOnly?: number;
    balloon?: number;
    cache?: number;
    cacheInclusiveLabel?: string;
    swapUsed?: number;
    swapTotal?: number;
    resourceId?: string;
  }) => (
    <div
      data-testid="agent-machine-memory-bar"
      data-used={props.used}
      data-total={props.total}
      data-percent-only={props.percentOnly}
      data-balloon={props.balloon}
      data-cache={props.cache}
      data-cache-inclusive-label={props.cacheInclusiveLabel}
      data-swap-used={props.swapUsed}
      data-swap-total={props.swapTotal}
      data-resource-id={props.resourceId}
    />
  ),
}));

const resource = (overrides: Partial<Resource>): Resource =>
  ({
    id: overrides.id ?? 'machine-1',
    name: overrides.name ?? overrides.id ?? 'machine-1',
    displayName: overrides.displayName ?? overrides.name ?? overrides.id ?? 'machine-1',
    type: 'agent',
    platformId: 'agent',
    platformType: 'agent',
    sourceType: 'agent',
    status: 'online',
    lastSeen: 1_700_000_000_000,
    ...overrides,
  }) as Resource;

const [activeAlerts, setActiveAlerts] = createStore<Record<string, Alert>>({});
activeAlertsRef.current = activeAlerts;

const emptyIcon = <span data-testid="empty-icon" />;
const getAllAgentMetadataMock = vi.mocked(AgentMetadataAPI.getAllMetadata);
const deleteAgentMetadataMock = vi.mocked(AgentMetadataAPI.deleteMetadata);
const deleteAgentMock = vi.mocked(MonitoringAPI.deleteAgent);

const openMachineColumnPicker = async () => {
  const viewTrigger = screen.getByRole('button', { name: 'View' });
  await fireEvent.click(viewTrigger);
  const viewDialog = screen.getByRole('region', { name: 'View preferences' });
  await fireEvent.click(within(viewDialog).getByTitle('Choose which columns to display'));
  return viewDialog;
};

beforeEach(() => {
  getAllAgentMetadataMock.mockResolvedValue({});
  deleteAgentMetadataMock.mockResolvedValue(undefined);
  deleteAgentMock.mockResolvedValue(undefined);
  vi.stubGlobal(
    'ResizeObserver',
    class {
      observe = vi.fn();
      unobserve = vi.fn();
      disconnect = vi.fn();
    },
  );
});

afterEach(() => {
  temperatureThresholds.value = undefined;
  syncSessionPresentationPolicy({ requiresAuth: false });
  cleanup();
  setActiveAlerts(reconcile({}));
  window.localStorage.clear();
  vi.unstubAllGlobals();
  vi.clearAllMocks();
});

const agentAlert = (id: string, resourceId: string, overrides: Partial<Alert> = {}): Alert => ({
  id,
  type: 'memory',
  level: 'warning',
  resourceId,
  resourceName: id,
  node: id,
  instance: '',
  message: id,
  value: 91,
  threshold: 85,
  startTime: '2026-10-06T10:00:00Z',
  acknowledged: false,
  ...overrides,
});

describe('AgentsMachinesTable', () => {
  it('explains Last seen on its heading instead of above the table', () => {
    render(() => (
      <AgentsMachinesTable
        resources={[resource({ name: 'Agent host', lastSeen: Date.now() })]}
        emptyIcon={emptyIcon}
        emptyTitle="No machines"
        emptyDescription="Install Pulse Agent."
      />
    ));
    expect(screen.getByRole('button', { name: 'Sort by Last seen' })).toHaveAttribute(
      'title',
      expect.stringContaining('an agent can still be sending readings it collected earlier'),
    );
    expect(screen.queryByText(/readings it collected earlier/)).not.toBeInTheDocument();
  });

  it('shows the first-report wait beside the name and hides cached metric bars until reporting', () => {
    const [machine, setMachine] = createStore(
      resource({
        id: 'waiting',
        name: 'Waiting host',
        status: 'unknown',
        lastSeen: Date.now(),
        sourceStatus: { agent: { status: 'pending' } },
        cpu: { current: 12 },
      }),
    );
    render(() => (
      <AgentsMachinesTable
        resources={[machine]}
        emptyIcon={emptyIcon}
        emptyTitle="No machines"
        emptyDescription="Install Pulse Agent."
      />
    ));
    expect(screen.getByText('Waiting for first report')).toBeVisible();
    expect(screen.queryByTestId('agent-machine-cpu-bar')).not.toBeInTheDocument();
    expect(screen.getByRole('button', { name: 'Offline, 0' })).toBeInTheDocument();
    setMachine({ status: 'online', sourceStatus: { agent: { status: 'online' } } });
    expect(screen.queryByText('Waiting for first report')).not.toBeInTheDocument();
    expect(screen.getByTestId('agent-machine-cpu-bar')).toHaveAttribute('data-usage', '12');
  });
  it('keeps health counts and selected rows truthful for retained, arriving and withdrawn reports', () => {
    const start = Date.parse('2026-10-11T17:00:00Z');
    vi.useFakeTimers({ toFake: ['Date', 'setInterval', 'clearInterval'], now: start });
    try {
      const [machines, setMachines] = createStore([
        resource({ id: 'silent', lastSeen: start, cpu: { current: 24 }, agent: { stale: false } }),
      ]);
      const original = JSON.stringify(machines);
      const [search, setSearch] = createSignal('silent');
      const [status, setStatus] = createSignal<'all' | 'online' | 'degraded' | 'offline'>('all');
      const view = render(() => (
        <AgentsMachinesTable
          resources={machines}
          emptyIcon={emptyIcon}
          emptyTitle="No machines"
          emptyDescription="Install Pulse Agent."
          externalSearch={search}
          onExternalSearchChange={setSearch}
          externalStatus={status}
          onExternalStatusChange={setStatus}
        />
      ));
      const chip = (label: string, count: number) =>
        screen.getByRole('button', { name: `${label}, ${count}` });
      const rows = () => view.container.querySelectorAll('[data-agents-machine-row]');
      fireEvent.click(chip('Healthy', 1));
      const healthy = chip('Healthy', 1);
      healthy.focus();
      expect(rows()).toHaveLength(1);
      vi.advanceTimersByTime(5 * 60_000);
      expect(rows()).toHaveLength(1);
      expect(chip('Healthy', 1)).toHaveAttribute('aria-pressed', 'true');

      vi.advanceTimersByTime(RELATIVE_TIME_TICK_MS);
      expect(rows()).toHaveLength(0);
      expect(chip('Healthy', 0)).toHaveAttribute('aria-pressed', 'true');
      expect(chip('Attention', 1)).toBeInTheDocument();
      expect(chip('Offline', 0)).toBeInTheDocument();
      expect(document.activeElement).toBe(healthy);
      expect(search()).toBe('silent');
      expect(status()).toBe('online');
      expect(JSON.stringify(machines)).toBe(original);

      fireEvent.click(chip('Attention', 1));
      expect(rows()).toHaveLength(1);
      expect(rows()[0].querySelector('span[role="img"]')).toHaveClass('bg-amber-500');
      expect(screen.getByRole('img', { name: 'Stale' })).toHaveAttribute('title', 'Stale');
      expect(screen.getByTestId('agent-machine-cpu-bar')).toHaveAttribute('data-usage', '24');
      setMachines(0, 'lastSeen', Date.now());
      expect(rows()).toHaveLength(0);
      expect(chip('Attention', 0)).toHaveAttribute('aria-pressed', 'true');
      expect(chip('Healthy', 1)).toBeInTheDocument();

      fireEvent.click(chip('Healthy', 1));
      expect(rows()).toHaveLength(1);
      setMachines(0, 'lastSeen', 0);
      setMachines(0, 'agent', 'stale', true);
      expect(rows()).toHaveLength(0);
      fireEvent.click(chip('Attention', 1));
      expect(rows()).toHaveLength(1);
      expect(machines[0].status).toBe('online');

      setMachines(0, 'status', 'offline');
      expect(rows()).toHaveLength(0);
      expect(chip('Healthy', 0)).toBeInTheDocument();
      fireEvent.click(chip('Offline', 1));
      expect(rows()[0].querySelector('span[title="Offline"]')).toHaveClass('bg-red-500');
      expect(screen.queryByTestId('agent-machine-cpu-bar')).not.toBeInTheDocument();
      expect(search()).toBe('silent');
      expect(getAllAgentMetadataMock).toHaveBeenCalledTimes(1);
      expect(deleteAgentMock).not.toHaveBeenCalled();
      expect(deleteAgentMetadataMock).not.toHaveBeenCalled();
    } finally {
      cleanup();
      vi.useRealTimers();
    }
  });

  it('does not promote unknown status or missing freshness to Healthy or Offline', () => {
    const now = Date.now();
    const { container } = render(() => (
      <AgentsMachinesTable
        resources={[
          resource({ id: 'fresh', lastSeen: now }),
          resource({ id: 'unknown', status: 'unknown', lastSeen: now }),
          resource({ id: 'unclassified', status: undefined, lastSeen: 0 }),
          resource({ id: 'offline', status: 'offline', lastSeen: 0, agent: { stale: true } }),
        ]}
        emptyIcon={emptyIcon}
        emptyTitle="No machines"
        emptyDescription="Install Pulse Agent."
      />
    ));
    const ids = () =>
      [...container.querySelectorAll('[data-agents-machine-row]')].map((row) =>
        row.getAttribute('data-agents-machine-row'),
      );
    // Explicit Unknown already has a warning row; unclassified has a muted row.
    // Neither is promoted. All keeps the latter visible without claiming health.
    expect(ids()).toHaveLength(4);
    fireEvent.click(screen.getByRole('button', { name: 'Healthy, 1' }));
    expect(ids()).toEqual(['fresh']);
    fireEvent.click(screen.getByRole('button', { name: 'Attention, 1' }));
    expect(ids()).toEqual(['unknown']);
    fireEvent.click(screen.getByRole('button', { name: 'Offline, 1' }));
    expect(ids()).toEqual(['offline']);
    fireEvent.click(screen.getByRole('button', { name: 'All, 4' }));
    expect(ids()).toHaveLength(4);
  });

  it('keeps the retained row status in agreement with posture across the five-minute clock boundary', () => {
    const start = Date.parse('2026-10-11T17:00:00Z');
    vi.useFakeTimers({ toFake: ['Date', 'setInterval', 'clearInterval'], now: start });
    try {
      const [machines, setMachines] = createStore([
        resource({ id: 'silent', lastSeen: start, cpu: { current: 24 }, agent: { stale: false } }),
      ]);
      const original = JSON.stringify(machines);
      const [mounted, setMounted] = createSignal(true);
      const view = render(() => {
        const now = useRelativeTimeNow();
        return (
          <>
            <output data-testid="posture-attention">
              {buildStandalonePostureSummary(machines, now()).attention}
            </output>
            <Show when={mounted()}>
              <AgentsMachinesTable
                resources={machines}
                emptyIcon={emptyIcon}
                emptyTitle="No machines"
                emptyDescription="Install Pulse Agent."
              />
            </Show>
          </>
        );
      });
      const dot = () => view.container.querySelector('[data-agents-machine-row] span[role="img"]')!;
      const row = view.container.querySelector('[data-agents-machine-row]');
      const cpu = screen.getByTestId('agent-machine-cpu-bar');
      expect(dot()).toHaveClass('bg-emerald-500');
      vi.advanceTimersByTime(5 * 60_000);
      expect(dot()).toHaveClass('bg-emerald-500');
      expect(screen.getByTestId('posture-attention')).toHaveTextContent('0');

      vi.advanceTimersByTime(RELATIVE_TIME_TICK_MS);
      expect(screen.getByTestId('posture-attention')).toHaveTextContent('1');
      expect(dot()).toHaveClass('bg-amber-500');
      expect(view.container.querySelector('[data-agents-machine-row]')).toBe(row);
      expect(screen.getByTestId('agent-machine-cpu-bar')).toBe(cpu);
      expect(cpu).toHaveAttribute('data-usage', '24');
      expect(JSON.stringify(machines)).toBe(original);
      expect(deleteAgentMock).not.toHaveBeenCalled();
      expect(deleteAgentMetadataMock).not.toHaveBeenCalled();
      expect(getAllAgentMetadataMock).toHaveBeenCalledTimes(1);

      setMounted(false);
      setMounted(true);
      expect(dot()).toHaveClass('bg-amber-500');
      setMachines(0, 'lastSeen', Date.now());
      expect(dot()).toHaveClass('bg-emerald-500');
      expect(screen.getByTestId('posture-attention')).toHaveTextContent('0');
      setMachines(0, 'status', 'offline');
      expect(
        view.container.querySelector('[data-agents-machine-row] span[title="Offline"]'),
      ).toHaveClass('bg-red-500');
      expect(screen.queryByTestId('agent-machine-cpu-bar')).not.toBeInTheDocument();
    } finally {
      cleanup();
      vi.useRealTimers();
    }
  });

  it('keeps disk and last-seen telemetry in the phone column set', () => {
    const { container } = render(() => (
      <AgentsMachinesTable
        resources={[resource({ id: 'tower', name: 'Tower' })]}
        emptyIcon={emptyIcon}
        emptyTitle="No machines"
        emptyDescription="Install Pulse Agent."
      />
    ));

    const headers = [...container.querySelectorAll('thead th')];
    expect(headers.find((header) => header.textContent?.includes('Machine'))).toHaveClass(
      'w-[30%]',
    );
    expect(headers.find((header) => header.textContent?.includes('Disk'))).toHaveClass('w-[15%]');
    expect(headers.find((header) => header.textContent?.includes('Seen'))).toHaveClass('w-[15%]');
  });

  it('delegates controlled filter resets once to the route owner', () => {
    const onExternalSearchChange = vi.fn();
    const onExternalStatusChange = vi.fn();
    const onResetFilters = vi.fn();

    render(() => (
      <AgentsMachinesTable
        resources={[resource({ id: 'tower', name: 'Tower' })]}
        emptyIcon={emptyIcon}
        emptyTitle="No machines"
        emptyDescription="Install Pulse Agent."
        externalSearch={() => 'Tower'}
        onExternalSearchChange={onExternalSearchChange}
        externalStatus={() => 'online'}
        onExternalStatusChange={onExternalStatusChange}
        onResetFilters={onResetFilters}
      />
    ));

    fireEvent.click(screen.getByRole('button', { name: 'Clear filters' }));

    expect(onResetFilters).toHaveBeenCalledTimes(1);
    expect(onExternalSearchChange).not.toHaveBeenCalled();
    expect(onExternalStatusChange).not.toHaveBeenCalled();
  });

  it('counts a machine with an open alert under Attention, not Healthy', () => {
    const machine = (id: string, status = 'online') =>
      resource({
        id,
        name: id,
        status,
        lastSeen: Date.now(),
        agent: { agentId: id },
      } as Partial<Resource>);
    const { container } = render(() => (
      <AgentsMachinesTable
        resources={[machine('tower'), machine('pi'), machine('nas', 'offline')]}
        emptyIcon={emptyIcon}
        emptyTitle="No machines"
        emptyDescription="Install Pulse Agent."
      />
    ));
    const chip = (name: string) => screen.getByRole('button', { name });
    expect(chip('Healthy, 2')).toBeInTheDocument();

    setActiveAlerts({
      memory: agentAlert('memory', 'agent:tower'),
      acked: agentAlert('acked', 'agent:pi', { acknowledged: true }),
      offline: agentAlert('offline', 'agent:nas', { level: 'critical' }),
    });
    expect(chip('Healthy, 1')).toBeInTheDocument();
    expect(chip('Offline, 1')).toBeInTheDocument();
    fireEvent.click(chip('Attention, 1'));
    expect(container.querySelectorAll('[data-agents-machine-row]')).toHaveLength(1);
    expect(screen.getByText('tower')).toBeInTheDocument();

    setActiveAlerts('memory', 'acknowledged', true);
    expect(chip('Attention, 0')).toBeInTheDocument();
    expect(chip('Healthy, 2')).toBeInTheDocument();
  });

  it('tints a machine row for the open alerts its drawer lists', () => {
    // Agent alerts are keyed "agent:<agentId>", never the row's resource id.
    setActiveAlerts({
      memory: agentAlert('memory', 'agent:host-tower'),
      disk: agentAlert('disk', 'agent:host-nas/disk:data', { type: 'disk', level: 'critical' }),
      acked: agentAlert('acked', 'agent:host-pi', { acknowledged: true }),
    });
    const machine = (id: string, agentId: string) =>
      resource({ id, name: id, agent: { agentId } } as Partial<Resource>);

    render(() => (
      <AgentsMachinesTable
        resources={[
          machine('tower', 'host-tower'),
          machine('nas', 'host-nas'),
          machine('pi', 'host-pi'),
          machine('laptop', 'host-laptop'),
        ]}
        emptyIcon={emptyIcon}
        emptyTitle="No machines"
        emptyDescription="Install Pulse Agent."
      />
    ));

    const row = (id: string) => document.querySelector(`[data-agents-machine-row="${id}"]`)!;
    expect(row('tower')).toHaveClass('bg-yellow-50');
    expect(row('nas')).toHaveClass('bg-red-50');
    // An acknowledged alert stays in the drawer but no longer tints the row.
    for (const id of ['pi', 'laptop']) {
      expect(row(id)).not.toHaveClass('bg-yellow-50');
      expect(row(id)).not.toHaveClass('bg-red-50');
    }

    // The tint follows the live alert store without a re-render: acknowledging
    // clears it, escalation turns it red, and resolution clears it.
    setActiveAlerts('memory', 'acknowledged', true);
    expect(row('tower')).not.toHaveClass('bg-yellow-50');
    setActiveAlerts('memory', { acknowledged: false, level: 'critical' });
    expect(row('tower')).toHaveClass('bg-red-50');
    setActiveAlerts(reconcile({}));
    expect(row('tower')).not.toHaveClass('bg-red-50');
    expect(row('nas')).not.toHaveClass('bg-red-50');
  });

  it('explains active alerts and degraded health on the StatusDot tooltip without adding inline prose to the row', () => {
    const machine = (id: string, agentId: string, overrides: Partial<Resource> = {}) =>
      resource({
        id,
        name: 'Tower',
        sourceType: 'agent',
        lastSeen: Date.now(),
        agent: { agentId, unraid: { arrayState: 'STARTED' } },
        ...overrides,
      });
    const assessment: Alert = {
      id: 'array-assessment',
      type: 'storage-topology',
      level: 'warning',
      resourceId: 'agent:host-tower/storage:unraid-array',
      resourceName: 'Tower - Unraid Array',
      node: 'tower',
      instance: 'unraid',
      message: 'Unraid array is running without parity protection',
      value: 0,
      threshold: 0,
      startTime: '2026-11-19T16:17:51Z',
      acknowledged: false,
      metadata: { numMissing: 0 },
    };
    render(() => (
      <AgentsMachinesTable
        resources={[
          machine('owner', 'host-tower', {
            status: 'warning',
            agent: {
              agentId: 'host-tower',
              unraid: {
                arrayState: 'STARTED',
                riskSummary: 'Unraid array is running without parity protection',
              },
            },
          }),
          machine('namesake', 'foreign-host'),
        ]}
        emptyIcon={emptyIcon}
        emptyTitle="No machines"
        emptyDescription="Install Pulse Agent."
      />
    ));
    const rowEl = (id: string) =>
      document.querySelector<HTMLElement>(`[data-agents-machine-row="${id}"]`)!;
    const dot = (id: string) => rowEl(id).querySelector<HTMLElement>('span[role="img"]')!;

    // Health risk fallback is exposed on the StatusDot without cluttering the row.
    expect(dot('owner')).toHaveAttribute(
      'title',
      'Warning · Unraid array is running without parity protection',
    );
    expect(dot('owner')).toHaveAttribute(
      'aria-label',
      'Warning · Unraid array is running without parity protection',
    );
    expect(dot('namesake')).toHaveAttribute('title', 'Online');
    expect(rowEl('owner').querySelector('[data-unraid-array-alert]')).toBeNull();
    expect(
      within(rowEl('owner')).queryByText(/Unraid array is running without parity protection/),
    ).toBeNull();

    // Active unacknowledged alerts override the tooltip and tint only on the owning machine.
    setActiveAlerts({
      assessment: {
        ...assessment,
        level: 'critical',
        message: 'Unraid array reports 1 missing disk(s)',
      },
    });
    expect(dot('owner')).toHaveAttribute(
      'title',
      'Critical · Unraid array reports 1 missing disk(s)',
    );
    expect(dot('namesake')).toHaveAttribute('title', 'Online');
    expect(rowEl('owner').querySelector('[data-unraid-array-alert]')).toBeNull();
    expect(within(rowEl('owner')).queryByText(/missing disk/)).toBeNull();
    expect(rowEl('owner')).toHaveClass('bg-red-50');
    expect(within(rowEl('namesake')).queryByText(/missing disk/)).toBeNull();
    expect(rowEl('namesake')).not.toHaveClass('bg-red-50');

    // Acknowledging falls back to the underlying health risk summary.
    setActiveAlerts('assessment', 'acknowledged', true);
    expect(rowEl('owner')).not.toHaveClass('bg-red-50');
    expect(dot('owner')).toHaveAttribute(
      'title',
      'Warning · Unraid array is running without parity protection',
    );
    setActiveAlerts(reconcile({}));
    expect(rowEl('owner')).not.toHaveClass('bg-red-50');
    expect(dot('owner')).toHaveAttribute(
      'title',
      'Warning · Unraid array is running without parity protection',
    );

    setActiveAlerts({
      cache: {
        ...assessment,
        id: 'cache',
        resourceId: 'agent:host-tower/storage:unraid-cache:cache',
        message: 'Cache pool issue',
      },
    });
    expect(dot('owner')).toHaveAttribute('title', 'Warning · Cache pool issue');
    expect(rowEl('owner').querySelector('[data-unraid-array-alert]')).toBeNull();
  });

  it('keeps the column picker inside the shared View preferences disclosure', async () => {
    render(() => (
      <AgentsMachinesTable
        resources={[resource({ id: 'tower', name: 'Tower' })]}
        emptyIcon={emptyIcon}
        emptyTitle="No machines"
        emptyDescription="Install Pulse Agent."
      />
    ));

    const search = screen.getByPlaceholderText('Search machines');
    const viewTrigger = screen.getByRole('button', { name: 'View' });
    const filterBar = viewTrigger.closest('.filter-bar');

    expect(filterBar).not.toBeNull();
    expect(filterBar).toContainElement(search);
    expect(screen.queryByTitle('Choose which columns to display')).not.toBeInTheDocument();

    const viewDialog = await openMachineColumnPicker();
    expect(within(viewDialog).getByText('Table')).toBeInTheDocument();
    expect(within(viewDialog).getByLabelText('IP')).toBeInTheDocument();
    expect(within(viewDialog).queryByLabelText('GPU')).not.toBeInTheDocument();
    expect(screen.queryByRole('button', { name: 'Sort by GPU' })).not.toBeInTheDocument();
  });

  it('keeps identity primary while exposing disk and recency on narrow screens', () => {
    render(() => (
      <AgentsMachinesTable
        resources={[resource({ id: 'tower', name: 'Tower' })]}
        emptyIcon={emptyIcon}
        emptyTitle="No machines"
        emptyDescription="Install Pulse Agent."
      />
    ));

    const machineHead = screen.getByRole('button', { name: 'Sort by Machine' }).closest('th');
    const diskHead = screen.getByRole('button', { name: 'Sort by Disk' }).closest('th');

    expect(machineHead).toHaveClass('platform-table-mobile-w-30', 'w-[30%]', 'sm:w-[28%]');
    expect(diskHead).toHaveClass('w-[15%]', 'sm:w-[20%]');
    expect(diskHead).not.toHaveClass('hidden');
    expect(screen.getByRole('button', { name: 'Sort by CPU' }).closest('th')).toHaveClass(
      'w-[15%]',
      'sm:w-[20%]',
    );
  });

  it('surfaces machine-native monitoring columns for agent machines', async () => {
    render(() => (
      <AgentsMachinesTable
        resources={[
          resource({
            id: 'tower',
            name: 'Tower',
            cpu: { current: 12 },
            memory: { current: 32, total: 100, used: 32, free: 68 },
            disk: { current: 45, total: 100, used: 45, free: 55 },
            network: { rxBytes: 1024, txBytes: 2048 },
            diskIO: { readRate: 4096, writeRate: 8192 },
            temperature: 52,
            uptime: 86_400,
            identity: { ips: ['192.168.0.10'] },
            agent: {
              agentVersion: '6.0.0',
              osName: 'Unraid',
              osVersion: '7.2.2',
              architecture: 'x86_64',
              kernelVersion: '6.12.24',
              memory: {
                total: 100,
                used: 32,
                cache: 10,
              },
              networkInterfaces: [
                {
                  name: 'br0',
                  mac: 'aa:bb:cc:dd:ee:ff',
                  addresses: ['192.168.0.10'],
                  rxBytes: 1024,
                  txBytes: 2048,
                  speedMbps: 1000,
                },
              ],
              raid: [
                {
                  device: '/dev/md0',
                  level: 'raid1',
                  state: 'clean',
                  totalDevices: 2,
                  activeDevices: 2,
                  workingDevices: 2,
                  failedDevices: 0,
                  spareDevices: 0,
                  devices: [],
                  rebuildPercent: 0,
                },
              ],
              sensors: {
                gpu: [
                  {
                    id: '0',
                    name: 'NVIDIA RTX A6000',
                    utilizationPercent: 67,
                    memoryUsedBytes: 12 * 1024 ** 3,
                    memoryTotalBytes: 48 * 1024 ** 3,
                    temperatureCelsius: 71,
                  },
                ],
              },
            },
          }),
        ]}
        emptyIcon={emptyIcon}
        emptyTitle="No machines"
        emptyDescription="Install Pulse Agent."
      />
    ));

    expect(screen.queryByRole('button', { name: 'Sort by Net I/O' })).not.toBeInTheDocument();
    expect(screen.queryByRole('button', { name: 'Sort by Disk I/O' })).not.toBeInTheDocument();
    await openMachineColumnPicker();
    await fireEvent.click(screen.getByLabelText('Net I/O'));
    await fireEvent.click(screen.getByLabelText('Disk I/O'));

    expect(screen.getByRole('button', { name: 'Sort by Net I/O' })).toBeInTheDocument();
    expect(screen.getByRole('button', { name: 'Sort by Disk I/O' })).toBeInTheDocument();
    expect(screen.getByRole('button', { name: 'Sort by GPU' })).toBeInTheDocument();
    expect(screen.getByText('1.00 KB/s')).toBeInTheDocument();
    expect(screen.getByText('8.00 KB/s')).toBeInTheDocument();
    expect(screen.getByTestId('agent-machine-gpu-bar')).toHaveAttribute('data-value', '67');
    expect(
      screen.getByTitle('NVIDIA RTX A6000: 67% load, 12.0 GB / 48.0 GB VRAM, 71°C'),
    ).toBeInTheDocument();

    expect(screen.queryByRole('button', { name: 'Sort by IP' })).not.toBeInTheDocument();
    expect(screen.getByTitle('Tower · 192.168.0.10')).toBeInTheDocument();
    await fireEvent.click(screen.getByLabelText('IP'));
    await fireEvent.click(screen.getByLabelText('RAID'));

    expect(screen.getByRole('button', { name: 'Sort by IP' })).toBeInTheDocument();
    // The compact identity stays one line; the selected IP column owns the
    // visible value while the identity tooltip retains the same context.
    expect(screen.getAllByText('192.168.0.10').length).toBeGreaterThanOrEqual(1);
    expect(screen.getByText('1 clean')).toBeInTheDocument();
    const memoryBar = screen.getByTestId('agent-machine-memory-bar');
    expect(memoryBar).toHaveAttribute('data-cache', '10');
    expect(memoryBar).not.toHaveAttribute('data-cache-inclusive-label', 'Shown in Proxmox');
  });

  it('keeps hostname and primary IP in the single-line machine identity context', () => {
    render(() => (
      <AgentsMachinesTable
        resources={[
          resource({
            id: 'mac-mini',
            name: 'Mac Mini',
            identity: { hostname: 'richard-mac-mini.local', ips: ['192.168.0.98'] },
          }),
        ]}
        emptyIcon={emptyIcon}
        emptyTitle="No machines"
        emptyDescription="Install Pulse Agent."
      />
    ));

    expect(
      screen.getByTitle('Mac Mini · richard-mac-mini.local | 192.168.0.98'),
    ).toBeInTheDocument();
  });

  it('normalizes canonical OS labels from platform fallback values', () => {
    render(() => (
      <AgentsMachinesTable
        resources={[
          resource({
            id: 'mac-mini',
            name: 'Mac Mini',
            agent: {
              agentVersion: '6.0.0',
              platform: 'macos',
            },
          }),
          resource({
            id: 'linux-server',
            name: 'Linux Server',
            agent: {
              agentVersion: '6.0.0',
              osName: 'Proxmox VE',
              osVersion: '8.3.3',
            },
          }),
        ]}
        emptyIcon={emptyIcon}
        emptyTitle="No machines"
        emptyDescription="Install Pulse Agent."
      />
    ));

    expect(screen.getAllByText('macOS').length).toBeGreaterThanOrEqual(1);
    expect(screen.getAllByText('Proxmox VE 8.3.3').length).toBeGreaterThanOrEqual(1);
  });

  it('explains missing telemetry when the agent version is behind the server', () => {
    render(() => (
      <AgentsMachinesTable
        resources={[
          resource({
            id: 'old-agent',
            name: 'Old Agent',
            cpu: { current: 3 },
            agent: {
              agentVersion: 'v6.0.0-rc.5',
              platform: 'macos',
            },
          }),
        ]}
        targetAgentVersion="v6.0.0-rc.6"
        emptyIcon={emptyIcon}
        emptyTitle="No machines"
        emptyDescription="Install Pulse Agent."
      />
    ));

    expect(screen.getAllByText('old agent').length).toBeGreaterThanOrEqual(2);
    expect(
      screen.getAllByTitle(
        'Update this agent from v6.0.0-rc.5 to v6.0.0-rc.6 for full machine telemetry.',
      ).length,
    ).toBeGreaterThanOrEqual(2);
  });

  it('flags a non-reporting agent version as stale even when the row stays online', () => {
    render(() => (
      <AgentsMachinesTable
        resources={[
          resource({
            id: 'omv',
            name: 'omv',
            status: 'online',
            agent: {
              agentVersion: '6.0.2',
              stale: true,
              lastReportAt: '2026-07-08T09:00:00Z',
            },
          }),
        ]}
        emptyIcon={emptyIcon}
        emptyTitle="No machines"
        emptyDescription="Install Pulse Agent."
      />
    ));

    expect(screen.getByText('(stale)')).toBeInTheDocument();
    expect(screen.getByTitle(/Agent has stopped reporting/)).toBeInTheDocument();
  });

  it('marks in the Agent column which reporting agents the older-agent notice counts', () => {
    const machines = [
      resource({
        id: 'behind',
        name: 'Behind',
        lastSeen: Date.now(),
        agent: { agentVersion: '6.10.0' },
      }),
      resource({
        id: 'current',
        name: 'Current',
        lastSeen: Date.now(),
        agent: { agentVersion: 'v6.11.0-beta.6' },
      }),
      resource({
        id: 'silent',
        name: 'Silent',
        status: 'online',
        agent: { agentVersion: '6.9.0', stale: true, lastReportAt: '2026-07-08T09:00:00Z' },
      }),
    ];
    const { unmount } = render(() => (
      <AgentsMachinesTable
        resources={machines}
        targetAgentVersion="6.11.0-beta.6"
        emptyIcon={emptyIcon}
        emptyTitle="No machines"
        emptyDescription="Install Pulse Agent."
      />
    ));

    const cues = screen.getAllByTestId('agent-machine-older-agent');
    expect(cues).toHaveLength(1);
    expect(cues[0]).toHaveTextContent('older agent');
    expect(cues[0].parentElement).toHaveTextContent('6.10.0older agent');
    expect(cues[0].parentElement).toHaveAttribute(
      'title',
      'This agent (v6.10.0) is older than v6.11.0-beta.6. Update it for the latest fixes and machine details.',
    );
    // A non-reporting agent keeps its stale verdict instead of an update cue.
    expect(screen.getByText('(stale)')).toBeInTheDocument();
    unmount();

    // Read-only sessions hide the notice, so they hide its row cue too.
    syncSessionPresentationPolicy({
      presentationPolicy: {
        demoMode: true,
        readOnly: true,
        hideCommercial: true,
        hideUpgrade: true,
      },
    });
    render(() => (
      <AgentsMachinesTable
        resources={machines}
        targetAgentVersion="6.11.0-beta.6"
        emptyIcon={emptyIcon}
        emptyTitle="No machines"
        emptyDescription="Install Pulse Agent."
      />
    ));
    expect(screen.queryByTestId('agent-machine-older-agent')).not.toBeInTheDocument();
  });

  it('renders multi-disk machine usage as vertical mini-bars', () => {
    const { container } = render(() => (
      <AgentsMachinesTable
        resources={[
          resource({
            id: 'multi-disk',
            name: 'Multi Disk',
            agent: {
              agentVersion: '6.0.0',
              osName: 'Linux',
              disks: [
                {
                  device: '/dev/sda1',
                  mountpoint: '/',
                  type: 'ext4',
                  total: 1000,
                  used: 250,
                  free: 750,
                },
                {
                  device: '/dev/sdb1',
                  mountpoint: '/data',
                  type: 'xfs',
                  total: 1000,
                  used: 910,
                  free: 90,
                },
              ],
            },
          }),
        ]}
        emptyIcon={emptyIcon}
        emptyTitle="No machines"
        emptyDescription="Install Pulse Agent."
      />
    ));

    expect(container.querySelectorAll('[data-stacked-disk-fill="vertical"]')).toHaveLength(2);
    expect(screen.queryByText('max')).not.toBeInTheDocument();
    expect(screen.queryByText('2 disks')).not.toBeInTheDocument();
  });

  it('searches machine-native fields and exposes host-style search affordances', async () => {
    render(() => (
      <AgentsMachinesTable
        resources={[
          resource({
            id: 'mac-mini',
            name: 'Mac Mini',
            identity: { hostname: 'richard-mac-mini.local', ips: ['192.168.0.98'] },
            agent: {
              osName: 'macOS',
              osVersion: '15.5',
              architecture: 'arm64',
              kernelVersion: 'Darwin 24.5.0',
              networkInterfaces: [
                {
                  name: 'en0',
                  mac: '10:20:30:40:50:60',
                  addresses: ['10.0.0.98'],
                },
              ],
            },
          }),
          resource({
            id: 'windows-runner',
            name: 'Windows Runner',
            identity: { ips: ['192.168.0.49'] },
            agent: {
              osName: 'Windows',
              osVersion: '11 Pro',
              architecture: 'x86_64',
              kernelVersion: '10.0.22631',
            },
          }),
        ]}
        emptyIcon={emptyIcon}
        emptyTitle="No machines"
        emptyDescription="Install Pulse Agent."
      />
    ));

    const search = screen.getByPlaceholderText('Search machines');

    await fireEvent.input(search, { target: { value: 'macos' } });
    expect(screen.getByText('Mac Mini')).toBeInTheDocument();
    expect(screen.queryByText('Windows Runner')).not.toBeInTheDocument();

    await fireEvent.keyDown(search, { key: 'Enter' });
    expect(window.localStorage.getItem(STORAGE_KEYS.MACHINES_SEARCH_HISTORY)).toContain('macos');

    await fireEvent.input(search, { target: { value: '10.0.0.98' } });
    expect(screen.getByText('Mac Mini')).toBeInTheDocument();
    expect(screen.queryByText('Windows Runner')).not.toBeInTheDocument();

    const historyToggle = screen.getByTitle('Show recent searches');
    await fireEvent.click(historyToggle);
    expect(screen.getByRole('menuitem', { name: 'macos' })).toBeInTheDocument();

    const tipsButton = screen.getByRole('button', { name: 'Search tips' });
    await fireEvent.click(tipsButton);
    expect(screen.getByRole('dialog', { name: 'Search tips' })).toBeInTheDocument();
    expect(screen.getByText(/Search standalone machines/)).toBeInTheDocument();
    expect(screen.getByText('arm64')).toBeInTheDocument();
    expect(
      screen.getByText('Hidden columns such as IP, RAID, Arch, and Kernel are still searchable.'),
    ).toBeInTheDocument();
  });

  it('resets active filters from the Machines empty state', async () => {
    render(() => (
      <AgentsMachinesTable
        resources={[
          resource({ id: 'mac-mini', name: 'Mac Mini', status: 'online' }),
          resource({ id: 'windows-runner', name: 'Windows Runner', status: 'offline' }),
        ]}
        emptyIcon={emptyIcon}
        emptyTitle="No machines"
        emptyDescription="Install Pulse Agent."
      />
    ));

    const search = screen.getByPlaceholderText('Search machines') as HTMLInputElement;

    await fireEvent.input(search, { target: { value: 'does-not-exist' } });

    expect(screen.getByText('No machines match current filters')).toBeInTheDocument();
    expect(screen.getByText(/Proxmox, TrueNAS, or another platform/)).toBeInTheDocument();
    expect(screen.queryByText('Mac Mini')).not.toBeInTheDocument();
    expect(screen.queryByText('Windows Runner')).not.toBeInTheDocument();

    await fireEvent.click(screen.getAllByRole('button', { name: 'Reset filters' })[0]);

    expect(search.value).toBe('');
    expect(screen.queryByText('No machines match current filters')).not.toBeInTheDocument();
    expect(screen.getByText('Mac Mini')).toBeInTheDocument();
    expect(screen.getByText('Windows Runner')).toBeInTheDocument();
  });

  it('suggests changing status only when it would reveal a matching machine', () => {
    render(() => (
      <AgentsMachinesTable
        resources={[resource({ id: 'tower', name: 'Tower', lastSeen: Date.now() })]}
        emptyIcon={emptyIcon}
        emptyTitle="No machines"
        emptyDescription="Install Pulse Agent."
        externalStatus={() => 'offline'}
      />
    ));

    const search = screen.getByPlaceholderText('Search machines');
    expect(screen.getByText(/Change the status filter/)).toBeInTheDocument();
    fireEvent.input(search, { target: { value: 'Tower' } });
    expect(screen.getByText(/Change the status filter/)).toBeInTheDocument();
    expect(screen.queryByText(/Proxmox/)).not.toBeInTheDocument();

    fireEvent.input(search, { target: { value: 'elsewhere' } });
    expect(screen.getByText(/Proxmox, TrueNAS, or another platform/)).toBeInTheDocument();
    expect(screen.queryByText(/Change the status filter/)).not.toBeInTheDocument();
    expect(screen.getByRole('button', { name: 'Reset filters' })).toBeInTheDocument();
  });

  it('preserves last-seen context in the single-line machine identity when that column is hidden', async () => {
    vi.spyOn(Date, 'now').mockReturnValue(1_700_000_600_000);

    render(() => (
      <AgentsMachinesTable
        resources={[
          resource({
            id: 'recent-machine',
            name: 'Recent Machine',
            lastSeen: 1_700_000_300_000,
            identity: { ips: ['192.168.0.21'] },
          }),
        ]}
        emptyIcon={emptyIcon}
        emptyTitle="No machines"
        emptyDescription="Install Pulse Agent."
      />
    ));

    expect(screen.queryByText('192.168.0.21 | seen 5m ago')).not.toBeInTheDocument();

    await openMachineColumnPicker();
    await fireEvent.click(screen.getByLabelText('Last seen'));

    expect(screen.getByTitle('Recent Machine · 192.168.0.21 | seen 5m ago')).toBeInTheDocument();
  });

  it('shows a row expansion affordance for machine details', async () => {
    const { container } = render(() => (
      <AgentsMachinesTable
        resources={[resource({ id: 'expandable-machine', name: 'Expandable Machine' })]}
        emptyIcon={emptyIcon}
        emptyTitle="No machines"
        emptyDescription="Install Pulse Agent."
      />
    ));

    expect(
      screen.getByRole('button', { name: 'Expand details for Expandable Machine' }),
    ).toHaveAttribute('aria-expanded', 'false');
    expect(screen.queryByTestId('resource-detail-drawer')).not.toBeInTheDocument();

    const row = container.querySelector('[data-agents-machine-row="expandable-machine"]');
    expect(row).not.toBeNull();
    if (!row) return;

    await fireEvent.click(row);

    expect(
      screen.getByRole('button', { name: 'Collapse details for Expandable Machine' }),
    ).toHaveAttribute('aria-expanded', 'true');
    expect(screen.getByTestId('resource-detail-drawer')).toHaveAttribute(
      'data-initial-show-host-details',
      'false',
    );
  });

  it('removes agent machines through row actions with confirmation', async () => {
    render(() => (
      <AgentsMachinesTable
        resources={[
          resource({
            id: 'removable-row',
            name: 'Removable Machine',
            availability: { targetKind: 'machine', protocol: 'icmp' },
            agent: { agentVersion: '6.0.0' },
          }),
        ]}
        emptyIcon={emptyIcon}
        emptyTitle="No machines"
        emptyDescription="Install Pulse Agent."
      />
    ));

    // The 28px desktop actions button overhangs the row instead of setting
    // 37px rows; phones keep the 44px target.
    expect(
      screen.getByRole('button', { name: 'Machine actions for Removable Machine' }),
    ).toHaveClass('-my-2', 'min-h-11', 'sm:-my-0.5', 'sm:min-h-0');
    await fireEvent.click(
      screen.getByRole('button', { name: 'Machine actions for Removable Machine' }),
    );

    await fireEvent.click(
      screen.getByRole('menuitem', { name: 'Remove from Pulse: Removable Machine' }),
    );

    expect(deleteAgentMock).not.toHaveBeenCalled();
    expect(screen.getByText('Click again to confirm')).toBeInTheDocument();
    expect(
      screen.getByText(/Pulse will forget this machine and any Docker containers on it\./),
    ).toBeInTheDocument();

    await fireEvent.click(
      screen.getByRole('menuitem', {
        name: 'Click again to confirm: remove Removable Machine from Pulse',
      }),
    );

    await waitFor(() => {
      expect(deleteAgentMock).toHaveBeenCalledWith('removable-row');
    });
    expect(deleteAgentMetadataMock).toHaveBeenCalledWith('removable-row');
    await waitFor(() => {
      expect(screen.queryByText('Removable Machine')).not.toBeInTheDocument();
    });
  });

  it('opens saved agent web interface URLs beside the machine name', async () => {
    getAllAgentMetadataMock.mockResolvedValueOnce({
      'web-host': { id: 'web-host', customUrl: 'https://web-host.local:9443' },
    });

    render(() => (
      <AgentsMachinesTable
        resources={[
          resource({
            id: 'web-host-row',
            name: 'Web Host',
            agent: { agentId: 'web-host' },
          }),
        ]}
        emptyIcon={emptyIcon}
        emptyTitle="No machines"
        emptyDescription="Install Pulse Agent."
      />
    ));

    const link = await screen.findByRole('link', { name: 'Open web interface for Web Host' });
    expect(link).toHaveAttribute('href', 'https://web-host.local:9443');
    expect(link).toHaveTextContent('');
    expect(screen.getByText('Web Host').closest('a')).toBeNull();
    expect(screen.queryByRole('columnheader', { name: 'Web' })).not.toBeInTheDocument();
    expect(
      screen.queryByRole('button', { name: 'Add web interface URL for Web Host' }),
    ).not.toBeInTheDocument();
  });

  it('keeps machine name web links in sync when detail metadata changes', async () => {
    render(() => (
      <AgentsMachinesTable
        resources={[
          resource({
            id: 'event-host-row',
            name: 'Event Host',
            agent: { agentId: 'event-host' },
          }),
        ]}
        emptyIcon={emptyIcon}
        emptyTitle="No machines"
        emptyDescription="Install Pulse Agent."
      />
    ));

    window.dispatchEvent(
      new CustomEvent(RESOURCE_METADATA_CHANGED_EVENT, {
        detail: {
          metadataKind: 'agent',
          metadataId: 'event-host',
          customUrl: 'http://event-host.local:8080',
        },
      }),
    );

    const link = await screen.findByRole('link', { name: 'Open web interface for Event Host' });
    expect(link).toHaveAttribute('href', 'http://event-host.local:8080');
  });

  it('shows a name saved in Pulse with the reported hostname and keeps the web link', async () => {
    vi.mocked(AgentMetadataAPI.getAllMetadata).mockResolvedValueOnce({
      'agent-a': {
        id: 'agent-a',
        customDisplayName: 'Basement NAS',
        customUrl: 'https://nas.local:5001',
      },
    });
    const [search, setSearch] = createSignal('');
    render(() => (
      <AgentsMachinesTable
        resources={[
          resource({
            id: 'row-a',
            name: 'debian-12',
            identity: { hostname: 'debian-12' },
            agent: { agentId: 'agent-a', hostname: 'debian-12' },
          }),
          resource({ id: 'row-b', name: 'other-host', agent: { agentId: 'agent-b' } }),
        ]}
        emptyIcon={emptyIcon}
        emptyTitle="No machines"
        emptyDescription="Install Pulse Agent."
        externalSearch={search}
        onExternalSearchChange={setSearch}
      />
    ));

    expect(await screen.findByText('Basement NAS')).toBeInTheDocument();
    expect(screen.getByTitle(/^Basement NAS · debian-12\b/)).toBeInTheDocument();

    // Both the new name and the reported hostname find the machine.
    for (const term of ['basement', 'debian-12']) {
      setSearch(term);
      await waitFor(() => expect(screen.queryByText('other-host')).not.toBeInTheDocument());
      expect(screen.getByText('Basement NAS')).toBeInTheDocument();
      setSearch('');
      await screen.findByText('other-host');
    }

    window.dispatchEvent(
      new CustomEvent(RESOURCE_METADATA_CHANGED_EVENT, {
        detail: { metadataKind: 'agent', metadataId: 'agent-a', customDisplayName: '' },
      }),
    );
    await waitFor(() => expect(screen.queryByText('Basement NAS')).not.toBeInTheDocument());
    expect(screen.getByRole('link', { name: 'Open web interface for debian-12' })).toHaveAttribute(
      'href',
      'https://nas.local:5001',
    );
  });

  it('shows structured agent network interface details from the Net I/O value', async () => {
    const { container } = render(() => (
      <AgentsMachinesTable
        resources={[
          resource({
            id: 'network-host',
            name: 'Network Host',
            network: { rxBytes: 1024, txBytes: 2048 },
            agent: {
              networkInterfaces: [
                {
                  name: 'en0',
                  mac: '10:20:30:40:50:60',
                  addresses: ['192.168.0.20', 'fe80::1'],
                  rxBytes: 1024,
                  txBytes: 2048,
                  speedMbps: 1000,
                },
              ],
            },
          }),
        ]}
        emptyIcon={emptyIcon}
        emptyTitle="No machines"
        emptyDescription="Install Pulse Agent."
      />
    ));

    await openMachineColumnPicker();
    await fireEvent.click(screen.getByLabelText('Net I/O'));
    const trigger = container.querySelector('[data-agent-machine-network-trigger="true"]');
    expect(trigger).not.toBeNull();
    if (!trigger) return;

    await fireEvent.mouseEnter(trigger);

    expect(await screen.findByText('Network Interfaces')).toBeInTheDocument();
    expect(screen.getByText('en0')).toBeInTheDocument();
    expect(screen.getByText('10:20:30:40:50:60')).toBeInTheDocument();
    expect(screen.getAllByText('192.168.0.20').length).toBeGreaterThan(0);
    expect(screen.getByText('fe80::1')).toBeInTheDocument();
    expect(screen.getByText('RX')).toBeInTheDocument();
    expect(screen.getByText('TX')).toBeInTheDocument();
    expect(screen.getAllByText('1.00 KB/s').length).toBeGreaterThan(0);
    expect(screen.getAllByText('2.00 KB/s').length).toBeGreaterThan(0);
    expect(screen.getByText('1000 Mbps')).toBeInTheDocument();
  });

  it('shows structured agent IP details from the IP value', async () => {
    const { container } = render(() => (
      <AgentsMachinesTable
        resources={[
          resource({
            id: 'ip-host',
            name: 'IP Host',
            identity: { ips: ['192.168.0.20', '10.0.0.20'] },
            agent: {
              networkInterfaces: [
                {
                  name: 'en0',
                  mac: '10:20:30:40:50:60',
                  addresses: ['192.168.0.20', 'fe80::1'],
                },
              ],
            },
          }),
        ]}
        emptyIcon={emptyIcon}
        emptyTitle="No machines"
        emptyDescription="Install Pulse Agent."
      />
    ));

    await openMachineColumnPicker();
    await fireEvent.click(screen.getByLabelText('IP'));

    const trigger = container.querySelector('[data-agent-machine-ip-trigger="true"]');
    expect(trigger).not.toBeNull();
    if (!trigger) return;

    expect(trigger).toHaveTextContent('192.168.0.20');
    expect(trigger).toHaveTextContent('+2');

    await fireEvent.mouseEnter(trigger);

    expect(await screen.findByText('IP Addresses')).toBeInTheDocument();
    expect(screen.getAllByText('192.168.0.20').length).toBeGreaterThan(0);
    expect(screen.getByText('10.0.0.20')).toBeInTheDocument();
    expect(screen.getAllByText('fe80::1').length).toBeGreaterThan(0);
    expect(screen.getByText('Network Interfaces')).toBeInTheDocument();
    expect(screen.getByText('en0')).toBeInTheDocument();
    expect(screen.getByText('10:20:30:40:50:60')).toBeInTheDocument();
  });

  it('shows structured agent disk I/O details from the Disk I/O value', async () => {
    const { container } = render(() => (
      <AgentsMachinesTable
        resources={[
          resource({
            id: 'diskio-host',
            name: 'Disk I/O Host',
            diskIO: { readRate: 4096, writeRate: 8192 },
            agent: {
              diskIO: [
                {
                  device: '/dev/sda',
                  readBytes: 1_048_576,
                  writeBytes: 2_097_152,
                  readOps: 120,
                  writeOps: 240,
                  ioTimeMs: 360,
                },
              ],
            },
          }),
        ]}
        emptyIcon={emptyIcon}
        emptyTitle="No machines"
        emptyDescription="Install Pulse Agent."
      />
    ));

    await openMachineColumnPicker();
    await fireEvent.click(screen.getByLabelText('Disk I/O'));
    const trigger = container.querySelector('[data-agent-machine-diskio-trigger="true"]');
    expect(trigger).not.toBeNull();
    if (!trigger) return;

    await fireEvent.mouseEnter(trigger);

    expect((await screen.findAllByText('Disk I/O')).length).toBeGreaterThan(1);
    expect(screen.getByText('/dev/sda')).toBeInTheDocument();
    expect(screen.getAllByText('4.00 KB/s').length).toBeGreaterThan(0);
    expect(screen.getAllByText('8.00 KB/s').length).toBeGreaterThan(0);
    expect(screen.getByText('1.00 MB')).toBeInTheDocument();
    expect(screen.getByText('2.00 MB')).toBeInTheDocument();
    expect(screen.getByText('120')).toBeInTheDocument();
    expect(screen.getByText('240')).toBeInTheDocument();
    expect(screen.getByText('360 ms')).toBeInTheDocument();
  });

  it('gives each RAID operation its own line without splitting the accessible label and styles maintenance checks neutrally', async () => {
    const raid = ['check', 'recovery'].map((operation, i) => ({
      device: `/dev/md${i}`,
      level: 'raid1',
      state: 'clean',
      totalDevices: 2,
      activeDevices: 2,
      workingDevices: 2,
      failedDevices: 0,
      spareDevices: 0,
      operation,
      rebuildPercent: operation === 'check' ? 68 : 20,
    }));
    const { container } = render(() => (
      <AgentsMachinesTable
        resources={[resource({ agent: { raid } })]}
        emptyIcon={emptyIcon}
        emptyTitle="No machines"
        emptyDescription="Install Pulse Agent."
      />
    ));
    await openMachineColumnPicker();
    await fireEvent.click(screen.getByLabelText('RAID'));
    const trigger = container.querySelector('[data-agent-machine-raid-trigger]');
    expect(trigger).toHaveAttribute('aria-label', 'RAID details: 1/2 rebuilding · 1/2 checking');
    expect(trigger?.querySelector('[data-raid-reading]')?.textContent).toBe(
      '1/2 rebuilding\n1/2 checking',
    );

    if (!trigger) return;
    await fireEvent.mouseEnter(trigger);
    expect(await screen.findByText('Checking')).toHaveClass('text-base-content');
    expect(screen.getByText('Rebuilding')).toHaveClass('text-amber-600');
  });

  it('shows structured agent RAID array details from the RAID value', async () => {
    const { container } = render(() => (
      <AgentsMachinesTable
        resources={[
          resource({
            id: 'raid-host',
            name: 'RAID Host',
            agent: {
              raid: [
                {
                  device: '/dev/md0',
                  name: 'media',
                  level: 'raid6',
                  state: 'recovering',
                  totalDevices: 6,
                  activeDevices: 5,
                  workingDevices: 5,
                  failedDevices: 1,
                  spareDevices: 1,
                  devices: [
                    { device: '/dev/sda', state: 'active', slot: 0 },
                    { device: '/dev/sdb', state: 'faulty', slot: 1 },
                    { device: '/dev/sdc', state: 'spare', slot: 2 },
                  ],
                  rebuildPercent: 37.2,
                  rebuildSpeed: '120 MB/s',
                },
              ],
            },
          }),
        ]}
        emptyIcon={emptyIcon}
        emptyTitle="No machines"
        emptyDescription="Install Pulse Agent."
      />
    ));

    await openMachineColumnPicker();
    await fireEvent.click(screen.getByLabelText('RAID'));

    const trigger = container.querySelector('[data-agent-machine-raid-trigger="true"]');
    expect(trigger).not.toBeNull();
    if (!trigger) return;

    await fireEvent.mouseEnter(trigger);

    expect(await screen.findByText('RAID Arrays')).toBeInTheDocument();
    expect(screen.getByText('media')).toBeInTheDocument();
    expect(screen.getByText('raid6')).toBeInTheDocument();
    expect(screen.getByText('recovering')).toBeInTheDocument();
    expect(screen.getByText('/dev/md0')).toBeInTheDocument();
    expect(screen.getByText('/dev/sda')).toBeInTheDocument();
    expect(screen.getByText('/dev/sdb')).toBeInTheDocument();
    expect(screen.getByText('/dev/sdc')).toBeInTheDocument();
    expect(screen.getByText('37%')).toBeInTheDocument();
    expect(screen.getByText('120 MB/s')).toBeInTheDocument();
  });

  it("reads a silent agent's RAID arrays as last known, without live colour or rebuild progress", async () => {
    const { container } = render(() => (
      <AgentsMachinesTable
        resources={[
          resource({
            id: 'silent-raid-host',
            name: 'Silent RAID Host',
            status: 'offline',
            agent: {
              stale: true,
              raid: [
                {
                  device: '/dev/md0',
                  name: 'media',
                  level: 'raid6',
                  state: 'recovering',
                  totalDevices: 6,
                  activeDevices: 5,
                  workingDevices: 5,
                  failedDevices: 1,
                  spareDevices: 1,
                  devices: [
                    { device: '/dev/sda', state: 'active sync', slot: 0 },
                    { device: '/dev/sdb', state: 'faulty', slot: 1 },
                    { device: '/dev/sdc', state: 'spare', slot: 2 },
                  ],
                  rebuildPercent: 37.2,
                  rebuildSpeed: '120 MB/s',
                },
              ],
            },
          }),
        ]}
        emptyIcon={emptyIcon}
        emptyTitle="No machines"
        emptyDescription="Install Pulse Agent."
      />
    ));

    await openMachineColumnPicker();
    await fireEvent.click(screen.getByLabelText('RAID'));

    const trigger = container.querySelector('[data-agent-machine-raid-trigger="true"]');
    expect(trigger).not.toBeNull();
    if (!trigger) return;
    // The summary keeps the evidence but drops to muted text.
    const summary = trigger.querySelector('[data-raid-reading]');
    expect(summary).toHaveAttribute('data-raid-reading', 'last-known');
    expect(summary).toHaveClass('text-muted');
    expect(summary).not.toHaveClass('text-base-content');
    expect(summary).toHaveTextContent('1/1 degraded, last known');

    await fireEvent.mouseEnter(trigger);

    expect(await screen.findByText('RAID Arrays (last known)')).toBeInTheDocument();
    const state = screen.getByText('recovering');
    expect(state).toHaveClass('text-muted');
    expect(state.className).not.toMatch(/amber|emerald|red/);
    expect(state.parentElement).toHaveAttribute(
      'title',
      'Last known reading, not current: host agent stopped reporting',
    );
    expect(state.parentElement?.querySelector('span[aria-hidden="true"]')).toHaveClass(
      'bg-slate-400',
    );
    expect(screen.getByText('Rebuild was at 37%')).toBeInTheDocument();
    expect(screen.queryByText('Rebuilding')).not.toBeInTheDocument();
    const tooltip = document.querySelector('[data-agent-machine-raid-tooltip="true"]');
    expect(tooltip?.innerHTML).not.toMatch(/(text|bg|border)-(emerald|amber|red)-\d/);
    expect(tooltip?.querySelector('[style*="width"]')).toBeNull();
    expect(screen.queryByText('120 MB/s')).not.toBeInTheDocument();
    // Badges lose their colour, so a member that was not healthy names its state.
    for (const label of ['/dev/sda', '/dev/sdb · faulty', '/dev/sdc · spare']) {
      const badge = screen.getByText(label);
      expect(badge.className).not.toMatch(/amber|emerald|red/);
      expect(badge).toHaveClass('text-muted');
    }
    const failedCount = screen
      .getByText((_, element) => element?.tagName === 'SPAN' && element.textContent === 'Failed 1')
      .querySelector('.font-mono');
    expect(failedCount).toHaveClass('text-base-content');
    expect(failedCount?.className).not.toMatch(/red/);
  });

  it('sorts machines by operational metrics from the column headers', async () => {
    const { container } = render(() => (
      <AgentsMachinesTable
        resources={[
          resource({ id: 'alpha', name: 'Alpha', cpu: { current: 3 } }),
          resource({ id: 'zulu', name: 'Zulu', cpu: { current: 80 } }),
        ]}
        emptyIcon={emptyIcon}
        emptyTitle="No machines"
        emptyDescription="Install Pulse Agent."
      />
    ));

    expect(
      Array.from(container.querySelectorAll('[data-agents-machine-row]')).map((row) =>
        row.getAttribute('data-agents-machine-row'),
      ),
    ).toEqual(['alpha', 'zulu']);

    await fireEvent.click(screen.getByRole('button', { name: 'Sort by CPU' }));

    expect(
      Array.from(container.querySelectorAll('[data-agents-machine-row]')).map((row) =>
        row.getAttribute('data-agents-machine-row'),
      ),
    ).toEqual(['zulu', 'alpha']);
  });

  it('names the compact memory sort and activates the whole header once per click', async () => {
    vi.stubGlobal('innerWidth', 393);
    const { container } = render(() => (
      <AgentsMachinesTable
        resources={[
          resource({ id: 'alpha', memory: { current: 10 } }),
          resource({ id: 'zulu', memory: { current: 80 } }),
        ]}
        emptyIcon={emptyIcon}
        emptyTitle="No machines"
        emptyDescription="Install Pulse Agent."
      />
    ));

    const button = screen.getByRole('button', { name: 'Sort by Mem (Memory)' });
    const header = button.closest('th')!;
    const first = () => container.querySelector('[data-agents-machine-row]');
    expect(button).toHaveTextContent('Mem');
    expect(button).toHaveClass('w-full', 'justify-center');
    for (const child of button.children) expect(child).toHaveClass('pointer-events-none');
    fireEvent.click(header);
    expect(header).toHaveAttribute('aria-sort', 'descending');
    expect(first()).toHaveAttribute('data-agents-machine-row', 'zulu');

    button.focus();
    fireEvent.click(button);
    expect(header).toHaveAttribute('aria-sort', 'ascending');
    expect(first()).toHaveAttribute('data-agents-machine-row', 'alpha');
    vi.stubGlobal('innerWidth', 900);
    fireEvent.resize(window);
    await waitFor(() => expect(button).toHaveAccessibleName('Sort by Memory'));
    expect(button).toHaveFocus();
    expect(button).toHaveTextContent('Memory');
  });

  it('keeps deep identity columns available through the column picker', async () => {
    render(() => (
      <AgentsMachinesTable
        resources={[
          resource({
            id: 'mac-mini',
            name: 'Mac Mini',
            agent: {
              architecture: 'arm64',
              kernelVersion: 'Darwin 25.5.0',
            },
          }),
        ]}
        emptyIcon={emptyIcon}
        emptyTitle="No machines"
        emptyDescription="Install Pulse Agent."
      />
    ));

    expect(screen.queryByText('arm64')).not.toBeInTheDocument();

    await openMachineColumnPicker();
    await fireEvent.click(screen.getByLabelText('Arch'));

    expect(screen.getByText('arm64')).toBeInTheDocument();
  });

  it('preserves agent CPU load and memory swap details in row metrics', () => {
    render(() => (
      <AgentsMachinesTable
        resources={[
          resource({
            id: 'workstation',
            name: 'Workstation',
            cpu: { current: 48 },
            memory: { current: 61 },
            agent: {
              cpuCount: 12,
              loadAverage: [2.45, 2.1, 1.9],
              memory: {
                used: 6_000,
                total: 12_000,
                free: 6_000,
                usage: 50,
                balloon: 8_000,
                swapUsed: 1_024,
                swapTotal: 2_048,
              },
            },
          }),
        ]}
        emptyIcon={emptyIcon}
        emptyTitle="No machines"
        emptyDescription="Install Pulse Agent."
      />
    ));

    expect(screen.getByTestId('agent-machine-cpu-bar')).toHaveAttribute(
      'data-load-average',
      '2.45',
    );
    expect(screen.getByTestId('agent-machine-cpu-bar')).toHaveAttribute('data-cores', '12');
    expect(screen.getByTestId('agent-machine-memory-bar')).toHaveAttribute(
      'data-swap-used',
      '1024',
    );
    expect(screen.getByTestId('agent-machine-memory-bar')).toHaveAttribute(
      'data-swap-total',
      '2048',
    );
    expect(screen.getByTestId('agent-machine-memory-bar')).toHaveAttribute('data-balloon', '8000');
  });

  it('shows structured agent temperature details from the table value', async () => {
    const { container } = render(() => (
      <AgentsMachinesTable
        resources={[
          resource({
            id: 'thermal-host',
            name: 'Thermal Host',
            agent: {
              sensors: {
                temperatureCelsius: { 'cpu.package': 61 },
                fanRpm: { cpu_fan: 1_400 },
                additional: { nvme0: 42 },
                smart: [
                  { device: '/dev/sda', model: 'Cold Standby', temperature: 33, standby: true },
                  { device: '/dev/sdb', model: 'Archive HDD', temperature: 38 },
                ],
              },
            },
          }),
        ]}
        emptyIcon={emptyIcon}
        emptyTitle="No machines"
        emptyDescription="Install Pulse Agent."
      />
    ));

    await openMachineColumnPicker();
    await fireEvent.click(screen.getByLabelText('Temp'));
    const trigger = container.querySelector('[data-agent-machine-temperature-trigger="true"]');
    expect(trigger).not.toBeNull();
    if (!trigger) return;

    await fireEvent.mouseEnter(trigger);

    expect(await screen.findByText('Temperatures')).toBeInTheDocument();
    expect(screen.getByText('Disk Temperatures')).toBeInTheDocument();
    expect(screen.getByText('Fan Speeds')).toBeInTheDocument();
    expect(screen.getByText('Other Sensors')).toBeInTheDocument();
    expect(screen.getByText('Disk /dev/sdb Archive HDD')).toBeInTheDocument();
    expect(screen.getByText('Disk /dev/sda Cold Standby')).toBeInTheDocument();
    expect(screen.getByText('standby')).toBeInTheDocument();
    expect(screen.getByText('1400 RPM')).toBeInTheDocument();
  });

  it('colors the machine temperature from the alert thresholds that apply to it', async () => {
    temperatureThresholds.value = { warning: 50, critical: 60 };
    const { container } = render(() => (
      <AgentsMachinesTable
        resources={[
          resource({
            id: 'warm-host',
            name: 'Warm Host',
            agent: { sensors: { temperatureCelsius: { 'cpu.package': 61 } } },
          }),
        ]}
        emptyIcon={emptyIcon}
        emptyTitle="No machines"
        emptyDescription="Install Pulse Agent."
      />
    ));

    await openMachineColumnPicker();
    await fireEvent.click(screen.getByLabelText('Temp'));
    const trigger = container.querySelector(
      '[data-agents-machine-row="warm-host"] [data-agent-machine-temperature-trigger="true"]',
    ) as HTMLElement;
    // 61°C is below the default critical level, so the red text comes from
    // the configured thresholds.
    expect(within(trigger).getByText('61°C')).toHaveClass('text-red-700', 'dark:text-red-300');
  });

  it('holds open temperature and diskTemperature alert tone on cooling machine readings', async () => {
    setActiveAlerts({
      cpuTemp: agentAlert('cpuTemp', 'agent:cooling-cpu', {
        type: 'temperature',
        level: 'warning',
        message: 'CPU temperature is 72°C (recovering)',
        value: 72,
        threshold: 80,
      }),
      diskTemp: agentAlert('diskTemp', 'agent:cooling-disk/disk_temp:dev-sda', {
        type: 'diskTemperature',
        level: 'critical',
        resourceName: '/dev/sda',
        message: 'Disk /dev/sda temperature is 48°C (recovering)',
        value: 48,
        threshold: 55,
      }),
      ackedTemp: agentAlert('ackedTemp', 'agent:acked-cpu', {
        type: 'temperature',
        level: 'critical',
        message: 'CPU temperature is 72°C',
        value: 72,
        threshold: 80,
        acknowledged: true,
      }),
    });
    const { container } = render(() => (
      <AgentsMachinesTable
        resources={[
          resource({
            id: 'agent:cooling-cpu',
            name: 'Cooling CPU',
            agent: {
              agentId: 'cooling-cpu',
              sensors: { temperatureCelsius: { 'cpu.package': 72 } },
            },
          }),
          resource({
            id: 'agent:cooling-disk',
            name: 'Cooling Disk',
            agent: {
              agentId: 'cooling-disk',
              sensors: {
                smart: [{ device: '/dev/sda', model: 'Archive HDD', temperature: 48 }],
              },
            },
          }),
          resource({
            id: 'agent:acked-cpu',
            name: 'Acked CPU',
            agent: {
              agentId: 'acked-cpu',
              sensors: { temperatureCelsius: { 'cpu.package': 72 } },
            },
          }),
        ]}
        emptyIcon={emptyIcon}
        emptyTitle="No machines"
        emptyDescription="Install Pulse Agent."
      />
    ));

    await openMachineColumnPicker();
    await fireEvent.click(screen.getByLabelText('Temp'));

    const cpuTrigger = container.querySelector(
      '[data-agents-machine-row="agent:cooling-cpu"] [data-agent-machine-temperature-trigger="true"]',
    ) as HTMLElement;
    const diskTrigger = container.querySelector(
      '[data-agents-machine-row="agent:cooling-disk"] [data-agent-machine-temperature-trigger="true"]',
    ) as HTMLElement;
    const ackedTrigger = container.querySelector(
      '[data-agents-machine-row="agent:acked-cpu"] [data-agent-machine-temperature-trigger="true"]',
    ) as HTMLElement;

    expect(within(cpuTrigger).getByText('72°C')).toHaveClass(
      'text-amber-700',
      'dark:text-amber-300',
    );
    expect(within(diskTrigger).getByText('48°C')).toHaveClass('text-red-700', 'dark:text-red-300');
    expect(within(ackedTrigger).getByText('72°C')).toHaveClass(
      'text-green-700',
      'dark:text-green-300',
    );
  });

  it('shows a retained disk temperature as last known, never as a current reading', async () => {
    // A reporting agent whose SMART probe returned no temperature keeps the
    // last reading with a non-available collection state. (A host agent past
    // its lease is offline, and its row shows no temperature at all.)
    const stoppedReporting = {
      temperature: {
        state: 'unavailable' as const,
        source: 'smartctl',
        reason: 'SMART probe returned no usable temperature data',
      },
    };
    const { container } = render(() => (
      <AgentsMachinesTable
        resources={[
          resource({
            id: 'silent-nas',
            name: 'Silent NAS',
            agent: {
              sensors: {
                smart: [
                  { device: '/dev/sda', model: 'Archive HDD', temperature: 71 },
                  { device: '/dev/sdb', model: 'Parity HDD', temperature: 66 },
                ].map((disk) => ({ ...disk, collection: stoppedReporting })),
              },
            },
          }),
          resource({
            id: 'mixed-host',
            name: 'Mixed Host',
            agent: {
              sensors: {
                smart: [
                  {
                    device: '/dev/sda',
                    model: 'Retained HDD',
                    temperature: 69,
                    collection: stoppedReporting,
                  },
                  { device: '/dev/nvme0', model: 'Fast SSD', temperature: 44 },
                ],
              },
            },
          }),
        ]}
        emptyIcon={emptyIcon}
        emptyTitle="No machines"
        emptyDescription="Install Pulse Agent."
      />
    ));

    await openMachineColumnPicker();
    await fireEvent.click(screen.getByLabelText('Temp'));

    const triggerFor = (id: string) =>
      container.querySelector(
        `[data-agents-machine-row="${id}"] [data-agent-machine-temperature-trigger="true"]`,
      ) as HTMLElement | null;

    // Nothing is collected now, so the cell keeps the hottest retained value
    // without a threshold colour and says it is last known.
    const silent = triggerFor('silent-nas');
    expect(silent).not.toBeNull();
    if (!silent) return;
    const retained = silent.querySelector('[data-temperature-reading="last-known"]');
    expect(retained).not.toBeNull();
    expect(retained).toHaveTextContent('71°C, last known');
    expect(retained).toHaveClass('underline', 'decoration-dotted', 'text-muted');
    expect(retained?.className).not.toMatch(/text-(green|yellow|red)-/);

    await fireEvent.mouseEnter(silent);
    const tooltip = await waitFor(() => {
      const element = document.querySelector('[data-agent-machine-temperature-tooltip="true"]');
      expect(element).not.toBeNull();
      return element as HTMLElement;
    });
    expect(within(tooltip).getByText('71°C (last known)')).toHaveClass('text-muted');
    expect(within(tooltip).getByText('66°C (last known)')).toHaveClass('text-muted');
    await fireEvent.mouseLeave(silent);

    // A disk collected now leads the cell even when a retained one is hotter.
    const mixed = triggerFor('mixed-host');
    expect(mixed).not.toBeNull();
    if (!mixed) return;
    expect(mixed).toHaveTextContent('44°C');
    expect(mixed.querySelector('[data-temperature-reading="last-known"]')).toBeNull();
    expect(within(mixed).queryByText('69°C')).toBeNull();
  });

  it("blanks an offline machine's retained readings, temperature and uptime included", async () => {
    // A host agent past its reporting lease is offline: CPU, memory, disk and
    // the sensors, uptime and disks it last reported are not current.
    const stoppedReporting = {
      temperature: {
        state: 'unavailable' as const,
        source: 'smartctl',
        reason: 'host agent stopped reporting',
      },
    };
    const lastReport: Partial<Resource> = {
      cpu: { current: 32 },
      memory: { total: 100, used: 73, free: 27, current: 73 },
      disk: { total: 100, used: 80, free: 20, current: 80 },
    };
    const sensors = {
      temperatureCelsius: { 'cpu.package': 45 },
      thermalState: { pressure: 'serious' },
      smart: [
        {
          device: '/dev/sda',
          model: 'Archive HDD',
          temperature: 41,
          collection: stoppedReporting,
        },
      ],
    };
    const { container } = render(() => (
      <AgentsMachinesTable
        resources={[
          resource({
            id: 'silent-host',
            name: 'Silent Host',
            status: 'offline',
            uptime: 2_500_000,
            ...lastReport,
            agent: { stale: true, uptimeSeconds: 2_500_000, sensors },
          }),
          resource({
            id: 'live-host',
            name: 'Live Host',
            uptime: 2_500_000,
            ...lastReport,
            agent: {
              uptimeSeconds: 2_500_000,
              sensors: { temperatureCelsius: { 'cpu.package': 45 } },
            },
          }),
        ]}
        emptyIcon={emptyIcon}
        emptyTitle="No machines"
        emptyDescription="Install Pulse Agent."
      />
    ));

    await openMachineColumnPicker();
    await fireEvent.click(screen.getByLabelText('Temp'));
    await fireEvent.click(screen.getByLabelText('Uptime'));
    expect(screen.getByRole('button', { name: 'Sort by Up (Uptime)' })).toHaveTextContent('Up');

    const cells = (id: string) => {
      const row = container.querySelector(`[data-agents-machine-row="${id}"]`) as HTMLElement;
      const headers = Array.from(container.querySelectorAll('thead th')).map((th) =>
        (th.textContent ?? '').replace(/[▲▼]/g, '').trim(),
      );
      const values = Array.from(row.querySelectorAll('td')).map((td) =>
        (td.textContent ?? '').trim(),
      );
      return (label: string) => values[headers.indexOf(label)];
    };

    const silent = cells('silent-host');
    expect(silent('CPU')).toBe('—');
    expect(silent('Up')).toBe('—');
    expect(silent('Temp')).toBe('—');
    expect(
      container.querySelector(
        '[data-agents-machine-row="silent-host"] [data-agent-machine-temperature-trigger="true"]',
      ),
    ).toBeNull();

    const live = cells('live-host');
    expect(live('CPU')).not.toBe('—');
    expect(live('Up')).toBe('28d');
    expect(live('Temp')).toBe('45°C');
  });

  it('moves a machine temperature between current and last known as its disk reports change', async () => {
    // Fresh objects per update, like parsed API payloads: the store reconciles
    // into the objects it was given, so a reused fixture would be rewritten.
    const collected = () => ({ temperature: { state: 'available' as const, source: 'smartctl' } });
    const stoppedReporting = () => ({
      temperature: {
        state: 'unavailable' as const,
        source: 'smartctl',
        reason: 'host agent stopped reporting',
      },
    });
    const nas = (
      temperature: number,
      collection?: ReturnType<typeof collected> | ReturnType<typeof stoppedReporting>,
    ) =>
      resource({
        id: 'nas',
        name: 'NAS',
        agent: {
          sensors: { smart: [{ device: '/dev/sda', type: 'sata', temperature, collection }] },
        },
      });
    const [resources, setResources] = createSignal<Resource[]>([nas(52, collected())]);
    const { container } = render(() => (
      <AgentsMachinesTable
        resources={resources()}
        emptyIcon={emptyIcon}
        emptyTitle="No machines"
        emptyDescription="Install Pulse Agent."
      />
    ));

    await openMachineColumnPicker();
    await fireEvent.click(screen.getByLabelText('Temp'));
    const cell = () =>
      container.querySelector(
        '[data-agents-machine-row="nas"] [data-agent-machine-temperature-trigger="true"]',
      ) as HTMLElement;
    const lastKnown = () => cell().querySelector('[data-temperature-reading="last-known"]');

    expect(cell()).toHaveTextContent('52°C');
    expect(lastKnown()).toBeNull();

    setResources([nas(52, stoppedReporting())]);
    await waitFor(() => expect(lastKnown()).not.toBeNull());
    expect(cell()).toHaveTextContent('52°C, last known');

    setResources([nas(47, collected())]);
    await waitFor(() => expect(lastKnown()).toBeNull());
    expect(cell()).toHaveTextContent('47°C');
    expect(cell().querySelector('.decoration-dotted')).toBeNull();
    expect(cell()).not.toHaveTextContent('last known');

    setResources([nas(0)]);
    await waitFor(() => expect(cell()).toHaveTextContent('—'));
    expect(lastKnown()).toBeNull();
  });

  it('shows thermal pressure when macOS reports no Celsius temperature', async () => {
    render(() => (
      <AgentsMachinesTable
        resources={[
          resource({
            id: 'mac-agent',
            name: 'RICHARD-MAC-MINI.local',
            temperature: undefined,
            agent: {
              agentVersion: 'v6.0.0',
              sensors: {
                thermalState: {
                  source: 'pmset',
                  pressure: 'nominal',
                },
              },
            },
          }),
        ]}
        emptyIcon={emptyIcon}
        emptyTitle="No machines"
        emptyDescription="Install Pulse Agent."
      />
    ));

    await openMachineColumnPicker();
    await fireEvent.click(screen.getByLabelText('Temp'));
    const pressure = await screen.findByText('Nominal');

    expect(pressure).toBeInTheDocument();
    expect(pressure.closest('[data-agent-machine-temperature-trigger="true"]')).toHaveAttribute(
      'title',
      'Thermal pressure nominal via pmset',
    );
  });

  it("keeps a silent machine's seen and last-report ages moving while its data does not change", async () => {
    const start = Date.parse('2026-07-08T09:05:00Z');
    vi.useFakeTimers({ toFake: ['Date', 'setInterval', 'clearInterval'], now: start });

    try {
      render(() => (
        <AgentsMachinesTable
          resources={[
            resource({
              id: 'omv',
              name: 'omv',
              lastSeen: Date.parse('2026-07-08T09:00:00Z'),
              identity: { ips: ['192.168.0.21'] },
              agent: {
                agentVersion: '6.0.2',
                stale: true,
                lastReportAt: '2026-07-08T09:00:00Z',
              },
            }),
          ]}
          emptyIcon={emptyIcon}
          emptyTitle="No machines"
          emptyDescription="Install Pulse Agent."
        />
      ));
      await openMachineColumnPicker();
      await fireEvent.click(screen.getByLabelText('Last seen'));

      expect(screen.getByTitle('omv · 192.168.0.21 | seen 5m ago')).toBeInTheDocument();
      expect(
        screen.getByTitle(/Agent has stopped reporting\. Last report 5m ago\./),
      ).toBeInTheDocument();

      // The agent stays silent: no new data arrives and only the clock moves.
      vi.setSystemTime(start + 3 * 60 * 60 * 1000);
      vi.advanceTimersByTime(RELATIVE_TIME_TICK_MS);

      expect(screen.getByTitle('omv · 192.168.0.21 | seen 3h ago')).toBeInTheDocument();
      expect(
        screen.getByTitle(/Agent has stopped reporting\. Last report 3h ago\./),
      ).toBeInTheDocument();
    } finally {
      vi.useRealTimers();
    }
  });

  it('shows a single-line VM count pill only for hosts with VMs and opens host VMs without expanding the row', async () => {
    const tower = resource({ id: 'agent:tower', name: 'Tower' });
    const mac = resource({ id: 'agent:mac', name: 'Mac-Mini' });
    const onOpenHostVms = vi.fn();

    render(() => (
      <AgentsMachinesTable
        resources={[tower, mac]}
        vmCountByMachineId={() => new Map([['agent:tower', 2]])}
        onOpenHostVms={onOpenHostVms}
        emptyIcon={emptyIcon}
        emptyTitle="No machines"
        emptyDescription="Install Pulse Agent."
      />
    ));

    const pill = screen.getByRole('button', { name: 'View 2 VMs on Tower' });
    expect(pill).toHaveTextContent('2 VMs');
    expect(pill).toHaveClass(
      'bg-surface-alt',
      'hover:border-blue-500',
      'hover:bg-blue-50',
      'hover:text-blue-700',
      'dark:hover:border-blue-400',
      'dark:hover:bg-blue-900/25',
      'dark:hover:text-blue-300',
      'focus-visible:outline-hidden',
      'focus-visible:ring-blue-500/60',
    );
    expect(pill).not.toHaveClass(
      'bg-base-200/70',
      'hover:border-primary/40',
      'hover:bg-primary/10',
      'hover:text-primary',
      'focus-visible:ring-primary/40',
    );
    expect(
      screen.queryByRole('button', { name: /View .* VMs? on Mac-Mini/i }),
    ).not.toBeInTheDocument();

    await fireEvent.click(pill);
    expect(onOpenHostVms).toHaveBeenCalledTimes(1);
    expect(onOpenHostVms).toHaveBeenCalledWith(tower);
    expect(screen.queryByTestId('resource-detail-drawer')).not.toBeInTheDocument();
  });

  it('hides machine removal controls in read-only sessions and omits dead action buttons on agentless rows', async () => {
    const agentHost = resource({
      id: 'agent:readonly-host',
      name: 'Readonly Host',
      platformId: 'host-ro-1',
    });
    const agentlessHost = resource({
      id: 'availability:ping-only',
      name: 'Ping Host',
      type: 'network-endpoint',
      platformId: 'ping-only',
      platformType: 'availability',
      sourceType: 'api',
      availability: { targetKind: 'machine' },
    });

    const { unmount } = render(() => (
      <AgentsMachinesTable
        resources={[agentHost, agentlessHost]}
        emptyIcon={emptyIcon}
        emptyTitle="No machines"
        emptyDescription="Install Pulse Agent."
      />
    ));

    expect(
      screen.getByRole('button', { name: 'Machine actions for Readonly Host' }),
    ).toBeInTheDocument();
    expect(
      screen.queryByRole('button', { name: 'Machine actions for Ping Host' }),
    ).not.toBeInTheDocument();
    unmount();

    syncSessionPresentationPolicy({
      presentationPolicy: {
        demoMode: false,
        readOnly: true,
        hideCommercial: false,
        hideUpgrade: true,
      },
    });

    render(() => (
      <AgentsMachinesTable
        resources={[agentHost]}
        vmCountByMachineId={() => new Map([['agent:readonly-host', 2]])}
        onOpenHostVms={vi.fn()}
        emptyIcon={emptyIcon}
        emptyTitle="No machines"
        emptyDescription="Install Pulse Agent."
      />
    ));

    expect(screen.queryByRole('columnheader', { name: 'Actions' })).not.toBeInTheDocument();
    expect(
      screen.queryByRole('button', { name: 'Machine actions for Readonly Host' }),
    ).not.toBeInTheDocument();

    await fireEvent.click(screen.getByText('Readonly Host'));
    const drawer = screen.getByTestId('resource-detail-drawer');
    expect(drawer).toBeInTheDocument();
    expect(
      within(drawer).getByRole('button', { name: 'View 2 VMs on Readonly Host' }),
    ).toBeInTheDocument();
    expect(
      within(drawer).queryByRole('button', { name: 'Remove from Pulse: Readonly Host' }),
    ).not.toBeInTheDocument();
  });

  it('manages Actions menu focus with APG keyboard semantics and flips upward near the bottom of the viewport', async () => {
    const originalInnerHeight = window.innerHeight;
    Object.defineProperty(window, 'innerHeight', { configurable: true, value: 600 });

    try {
      render(() => (
        <AgentsMachinesTable
          resources={[
            resource({
              id: 'agent:bottom-host',
              name: 'Bottom Host',
              platformId: 'host-bottom-1',
            }),
          ]}
          emptyIcon={emptyIcon}
          emptyTitle="No machines"
          emptyDescription="Install Pulse Agent."
        />
      ));

      const trigger = screen.getByRole('button', { name: 'Machine actions for Bottom Host' });
      vi.spyOn(trigger, 'getBoundingClientRect').mockReturnValue({
        x: 900,
        y: 560,
        top: 560,
        bottom: 588,
        left: 900,
        right: 928,
        width: 28,
        height: 28,
        toJSON: () => ({}),
      });

      await fireEvent.click(trigger);

      const menu = screen.getByRole('menu');
      const menuItem = within(menu).getByRole('menuitem', {
        name: 'Remove from Pulse: Bottom Host',
      });
      expect(trigger).toHaveAttribute('aria-controls', menu.id);
      expect(menu).toHaveAttribute('aria-labelledby', trigger.id);

      await waitFor(() => {
        expect(document.activeElement).toBe(menuItem);
      });

      const topPx = Number.parseFloat(menu.style.top);
      expect(topPx).toBeLessThan(560);

      fireEvent.keyDown(menu, { key: 'Escape' });
      await waitFor(() => {
        expect(screen.queryByRole('menu')).not.toBeInTheDocument();
        expect(document.activeElement).toBe(trigger);
      });
    } finally {
      Object.defineProperty(window, 'innerHeight', {
        configurable: true,
        value: originalInnerHeight,
      });
    }
  });

  it('exposes VM navigation and two-step removal in the expanded drawer, collapses on Escape, and re-shows a re-enrolled host', async () => {
    const tower = resource({
      id: 'agent:tower-drawer',
      name: 'Tower Drawer',
      platformId: 'host-tower-drawer',
    });
    const onOpenHostVms = vi.fn();
    const [resources, setResources] = createSignal<Resource[]>([tower]);

    render(() => (
      <AgentsMachinesTable
        resources={resources()}
        vmCountByMachineId={() => new Map([['agent:tower-drawer', 3]])}
        onOpenHostVms={onOpenHostVms}
        emptyIcon={emptyIcon}
        emptyTitle="No machines"
        emptyDescription="Install Pulse Agent."
      />
    ));

    // Open row detail drawer, verify Escape stays suppressed while Actions menu is open.
    await fireEvent.click(screen.getByText('Tower Drawer'));
    expect(screen.getByTestId('resource-detail-drawer')).toBeInTheDocument();

    const menuTrigger = screen.getByRole('button', { name: 'Machine actions for Tower Drawer' });
    await fireEvent.click(menuTrigger);
    expect(screen.getByRole('menu')).toBeInTheDocument();
    // First Escape closes only the Actions menu and leaves the expanded drawer open.
    fireEvent.keyDown(document, { key: 'Escape' });
    expect(screen.queryByRole('menu')).not.toBeInTheDocument();
    expect(screen.getByTestId('resource-detail-drawer')).toBeInTheDocument();

    // Second Escape collapses the expanded machine drawer.
    fireEvent.keyDown(document, { key: 'Escape' });
    expect(screen.queryByTestId('resource-detail-drawer')).not.toBeInTheDocument();

    // Re-open drawer, test VM action and two-step inline remove with cancel and confirm.
    await fireEvent.click(screen.getByText('Tower Drawer'));
    const drawer = screen.getByTestId('resource-detail-drawer').closest('[data-inline-detail-row]');
    expect(drawer).toBeTruthy();

    await fireEvent.click(
      within(drawer as HTMLElement).getByRole('button', { name: 'View 3 VMs on Tower Drawer' }),
    );
    expect(onOpenHostVms).toHaveBeenCalledWith(tower);

    const removeButton = within(drawer as HTMLElement).getByRole('button', {
      name: 'Remove from Pulse: Tower Drawer',
    });
    removeButton.focus();
    await fireEvent.click(removeButton);
    expect(
      within(drawer as HTMLElement).getByRole('button', {
        name: 'Confirm remove Tower Drawer from Pulse',
      }),
    ).toHaveFocus();
    const cancelButton = within(drawer as HTMLElement).getByRole('button', { name: 'Cancel' });
    cancelButton.focus();
    await fireEvent.click(cancelButton);
    expect(removeButton).toHaveFocus();
    expect(
      within(drawer as HTMLElement).queryByRole('button', {
        name: 'Confirm remove Tower Drawer from Pulse',
      }),
    ).not.toBeInTheDocument();

    await fireEvent.click(
      within(drawer as HTMLElement).getByRole('button', {
        name: 'Remove from Pulse: Tower Drawer',
      }),
    );
    await fireEvent.click(
      within(drawer as HTMLElement).getByRole('button', {
        name: 'Confirm remove Tower Drawer from Pulse',
      }),
    );

    await waitFor(() => {
      expect(deleteAgentMock).toHaveBeenCalledWith('agent:tower-drawer');
      expect(screen.queryByText('Tower Drawer')).not.toBeInTheDocument();
    });

    // Backend confirms deletion, then host re-enrolls with the same resource ID.
    setResources([]);
    setResources([tower]);

    await waitFor(() => {
      expect(screen.getByText('Tower Drawer')).toBeInTheDocument();
    });
  });

  it('uses WCAG AA amber styling for stale agent versions and dismisses metric tooltips on Escape', async () => {
    render(() => (
      <AgentsMachinesTable
        resources={[
          resource({
            id: 'agent:stale-tooltip',
            name: 'Stale Tooltip Host',
            platformId: 'host-stale-tooltip',
            agent: {
              agentVersion: '6.0.2',
              stale: true,
              lastReportAt: '2026-07-08T09:00:00Z',
            },
            identity: {
              ips: ['10.0.0.10', '10.0.0.11'],
            },
          }),
        ]}
        emptyIcon={emptyIcon}
        emptyTitle="No machines"
        emptyDescription="Install Pulse Agent."
      />
    ));

    const versionSpan = screen.getByText(/6\.0\.2/);
    expect(versionSpan).toHaveClass('text-amber-800', 'dark:text-amber-300');

    await openMachineColumnPicker();
    await fireEvent.click(screen.getByLabelText('IP'));

    const ipTrigger = document.querySelector('[data-agent-machine-ip-trigger="true"]');
    expect(ipTrigger).toBeTruthy();
    await fireEvent.focus(ipTrigger!);
    expect(document.querySelector('[data-agent-machine-ip-tooltip="true"]')).toBeInTheDocument();

    fireEvent.keyDown(document, { key: 'Escape' });
    await waitFor(() => {
      expect(
        document.querySelector('[data-agent-machine-ip-tooltip="true"]'),
      ).not.toBeInTheDocument();
    });
  });

  it('hides machine removal controls for non-admin viewers and tokens without settings:write', async () => {
    const box = resource({
      id: 'agent:scoped-box',
      name: 'Scoped Box',
      platformId: 'host-scoped-box',
    });

    // Non-admin browser viewer
    syncSessionPresentationPolicy({
      requiresAuth: true,
      settingsCapabilities: { infrastructureRead: false } as never,
    });
    render(() => (
      <AgentsMachinesTable
        resources={[box]}
        emptyIcon={emptyIcon}
        emptyTitle="No machines"
        emptyDescription="Install Pulse Agent."
      />
    ));
    expect(screen.queryByRole('button', { name: 'Machine actions for Scoped Box' })).toBeNull();
    await fireEvent.click(screen.getByText('Scoped Box'));
    expect(screen.getByTestId('resource-detail-drawer')).toBeInTheDocument();
    expect(screen.queryByRole('button', { name: 'Remove from Pulse: Scoped Box' })).toBeNull();

    // settings:read-only API token (no settings:write)
    syncSessionPresentationPolicy({
      requiresAuth: true,
      tokenScopes: ['monitoring:read', 'settings:read'],
      settingsCapabilities: { infrastructureRead: true } as never,
    });
    expect(screen.queryByRole('button', { name: 'Machine actions for Scoped Box' })).toBeNull();
    expect(screen.queryByRole('button', { name: 'Remove from Pulse: Scoped Box' })).toBeNull();

    // API token with settings:write restores both controls
    syncSessionPresentationPolicy({
      requiresAuth: true,
      tokenScopes: ['monitoring:read', 'settings:write'],
      settingsCapabilities: { infrastructureRead: false } as never,
    });
    expect(
      screen.getByRole('button', { name: 'Machine actions for Scoped Box' }),
    ).toBeInTheDocument();
    expect(
      screen.getByRole('button', { name: 'Remove from Pulse: Scoped Box' }),
    ).toBeInTheDocument();
  });
});
