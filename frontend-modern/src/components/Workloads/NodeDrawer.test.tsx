import { cleanup, fireEvent, render, screen, waitFor, within } from '@solidjs/testing-library';
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest';
import { createSignal } from 'solid-js';

import type { AlertConfig } from '@/types/alerts';
import type { Alert, Node } from '@/types/api';
import { resetAIRuntimeState } from '@/stores/aiRuntimeState';
import { resolveMetricDisplayThresholds } from '@/utils/metricThresholds';

const alertsActivationMock = vi.hoisted(() => ({ config: null as AlertConfig | null }));

vi.mock('@/stores/alertsActivation', async (original) => {
  const actual = await original<typeof import('@/stores/alertsActivation')>();
  return {
    ...actual,
    useAlertsActivation: () => {
      const store = actual.useAlertsActivation();
      return {
        ...store,
        config: () => alertsActivationMock.config ?? store.config(),
        getMetricThresholds: (
          scope: Parameters<typeof resolveMetricDisplayThresholds>[1],
          metric: Parameters<typeof resolveMetricDisplayThresholds>[2],
          resourceIds?: string | string[],
          guestTags?: readonly string[] | null,
        ) =>
          resolveMetricDisplayThresholds(
            alertsActivationMock.config ?? store.config(),
            scope,
            metric,
            resourceIds,
            guestTags,
          ),
      };
    },
  };
});

const chartsApiMocks = vi.hoisted(() => ({
  getMetricsHistory: vi.fn(),
}));

vi.mock('@/api/charts', async () => {
  const actual = await vi.importActual<typeof import('@/api/charts')>('@/api/charts');
  return {
    ...actual,
    ChartsAPI: {
      getMetricsHistory: chartsApiMocks.getMetricsHistory,
    },
  };
});

const patrol = vi.hoisted(() => ({ looks: false }));
vi.mock('@/stores/patrolRounds', () => ({
  patrolRoundsStore: { forResource: () => (patrol.looks ? {} : undefined) },
}));
vi.mock('@/stores/sessionCapabilities', async (original) => ({
  ...(await original<typeof import('@/stores/sessionCapabilities')>()),
  sessionCanExecuteAI: () => false,
}));
vi.mock('@/features/patrol/ResourcePatrolSection', () => ({
  ResourcePatrolSection: (props: { resourceId: string; resourceName: string }) => (
    <p>
      Patrol on {props.resourceName} ({props.resourceId})
    </p>
  ),
}));

vi.mock('@/stores/license', () => ({
  loadRuntimeCapabilities: vi.fn(),
}));

import { NodeDrawer } from './NodeDrawer';
// Overview loads its charts lazily; warm the module so a cold transform does
// not outlast the tests' waits.
import './GuestDrawerHistory';

// Details is closed by default; a warning row is lifted out of it into
// Worth checking, so read the whole Overview with Details open.
const openTechnicalDetails = () => {
  const details = screen.getByTestId('node-technical-details') as HTMLDetailsElement;
  details.open = true;
  return within(screen.getByTestId('node-drawer-overview'));
};

const makeHistoryPoints = (base: number) => [
  { timestamp: 1, value: base, min: base, max: base },
  { timestamp: 2, value: base + 5, min: base + 5, max: base + 5 },
  { timestamp: 3, value: base + 10, min: base + 10, max: base + 10 },
];

function makeNode(overrides: Partial<Node> = {}): Node {
  return {
    id: 'agent:pve-node-1',
    name: 'pve-node-1',
    instance: 'homelab',
    host: 'pve-node-1',
    status: 'online',
    type: 'agent',
    cpu: 0.42,
    memory: { total: 8000, used: 3200, free: 4800, usage: 40 },
    disk: { total: 10000, used: 4500, free: 5500, usage: 45 },
    networkIn: 1200,
    networkOut: 800,
    diskRead: 400,
    diskWrite: 300,
    uptime: 3600,
    loadAverage: [0.5],
    kernelVersion: '6.8.0',
    pveVersion: 'pve-manager/9.1.9',
    cpuInfo: { model: 'Ryzen', cores: 8, sockets: 1, mhz: '3200' },
    temperature: {
      cpuPackage: 62.5,
      cpuMax: 65,
      cpuMin: 40,
      cpuMaxRecord: 72,
      available: true,
      hasCPU: true,
      lastUpdate: new Date().toISOString(),
    },
    cpuTemperature: 65,
    temperatureMonitoringEnabled: true,
    lastSeen: new Date().toISOString(),
    connectionHealth: 'online',
    isClusterMember: true,
    clusterName: 'homelab',
    linkedAgentId: '',
    ...overrides,
  };
}

function makeAlert(overrides: Partial<Alert> = {}): Alert {
  return {
    id: 'alert-memory',
    type: 'memory',
    level: 'warning',
    resourceId: 'agent:pve-node-1',
    resourceName: 'pve-node-1',
    node: 'pve-node-1',
    instance: 'homelab',
    message: 'Node memory at 90.1%',
    value: 90.1,
    threshold: 90,
    startTime: new Date().toISOString(),
    acknowledged: false,
    ...overrides,
  };
}

beforeEach(() => {
  resetAIRuntimeState();
  chartsApiMocks.getMetricsHistory.mockResolvedValue({
    resourceType: 'agent',
    resourceId: 'pve-node-1',
    range: '24h',
    start: 1,
    end: 3,
    metrics: {
      cpu: makeHistoryPoints(10),
      memory: makeHistoryPoints(20),
      disk: makeHistoryPoints(30),
      netin: makeHistoryPoints(1000),
      netout: makeHistoryPoints(2000),
      diskread: makeHistoryPoints(3000),
      diskwrite: makeHistoryPoints(4000),
    },
    source: 'store',
  });
});

afterEach(() => {
  cleanup();
  resetAIRuntimeState();
  vi.clearAllMocks();
});

describe('NodeDrawer', () => {
  it('collapses from the full shared drawer header surface', async () => {
    const onClose = vi.fn();
    render(() => <NodeDrawer node={makeNode()} onClose={onClose} />);

    await fireEvent.click(screen.getByRole('button', { name: 'Collapse pve-node-1 details' }));

    expect(onClose).toHaveBeenCalledTimes(1);
  });

  it('opens the node web interface from the header, like the guest drawer', () => {
    const onClose = vi.fn();
    render(() => (
      <NodeDrawer
        node={makeNode()}
        onClose={onClose}
        webInterfaceUrl="https://pve-node-1.example:8006"
      />
    ));

    const open = screen.getByRole('link', { name: 'Open web interface for pve-node-1' });
    expect(open).toHaveAttribute('href', 'https://pve-node-1.example:8006');
    expect(open).toHaveTextContent('Open');
    fireEvent.click(open);
    expect(onClose).not.toHaveBeenCalled();
  });

  it('shows no Open action when the node has no web interface', () => {
    render(() => <NodeDrawer node={makeNode()} onClose={vi.fn()} webInterfaceUrl=" " />);
    expect(screen.queryByRole('link', { name: /Open web interface/ })).toBeNull();
  });

  it('shows a guest-drawer style Proxmox node overview with detailed node context', () => {
    render(() => (
      <NodeDrawer
        node={makeNode({
          networkInterfaces: [
            { name: 'eno1', addresses: [] },
            {
              name: 'vmbr0',
              addresses: ['192.168.10.21/24', 'fd42:7065:6c73::21/64'],
            },
          ],
        })}
      />
    ));
    const technical = openTechnicalDetails();

    expect(screen.getByText('Overview')).toBeInTheDocument();
    expect(screen.queryByRole('tab', { name: 'History' })).toBeNull();
    expect(screen.getByText('Manage')).toBeInTheDocument();
    expect(technical.queryByText('System')).toBeNull();
    expect(technical.getAllByText('Platform').length).toBeGreaterThan(0);
    expect(technical.getByText('Hardware')).toBeInTheDocument();
    expect(technical.getByText('Telemetry')).toBeInTheDocument();
    const inventory = within(technical.getByTestId('node-drawer-hardware'));
    expect(inventory.getByText('eno1')).toBeVisible();
    const network = within(technical.getByText('Network').closest('tbody')!);
    expect(network.getByText('eno1')).toBeInTheDocument();
    expect(network.getByText('vmbr0')).toBeInTheDocument();
    expect(network.getByText('192.168.10.21/24 / fd42:7065:6c73::21/64')).toBeInTheDocument();
    expect(technical.getAllByText('Ryzen').length).toBeGreaterThan(0);
    expect(technical.getByText('6.8.0')).toBeInTheDocument();
    expect(technical.getByText('8')).toBeInTheDocument();
    expect(screen.getAllByText('PVE 9.1.9').length).toBeGreaterThan(0);
    expect(technical.getByText('CPU low')).toBeInTheDocument();
    expect(technical.getByText('CPU record')).toBeInTheDocument();
    expect(technical.getByText('Temp monitor')).toBeInTheDocument();
  });

  it('colors an operator-significant thermal row from configured thresholds', () => {
    render(() => (
      <NodeDrawer
        node={makeNode({
          temperature: {
            cpuPackage: 86,
            cpuMax: 86,
            cpuMin: 50,
            cpuMaxRecord: 86,
            available: true,
            hasCPU: true,
            lastUpdate: new Date().toISOString(),
          },
        })}
        temperatureThresholds={{ warning: 80, critical: 85 }}
      />
    ));

    expect(openTechnicalDetails().getAllByText('86°C')[0].closest('td')).toHaveClass(
      'text-rose-700',
    );
  });

  it('ignores bare linked-agent overrides when resolving fallback node temperature thresholds', () => {
    alertsActivationMock.config = {
      enabled: true,
      guestDefaults: {},
      nodeDefaults: { temperature: { trigger: 80, clear: 75 } },
      storageDefault: { trigger: 85, clear: 80 },
      overrides: {
        'pve-agent': { cpu: { trigger: 90, clear: 85 } },
        'agent:pve-node-1': { temperature: { trigger: 92, clear: 87 } },
      },
    };
    try {
      render(() => (
        <NodeDrawer
          node={makeNode({
            linkedAgentId: 'pve-agent',
            temperature: {
              cpuPackage: 84,
              cpuMax: 84,
              cpuMin: 50,
              cpuMaxRecord: 84,
              available: true,
              hasCPU: true,
              lastUpdate: new Date().toISOString(),
            },
          })}
        />
      ));

      const tempCell = openTechnicalDetails().getAllByText('84°C')[0].closest('td');
      expect(tempCell).not.toHaveClass('text-rose-700');
      expect(tempCell).not.toHaveClass('text-amber-700');
    } finally {
      alertsActivationMock.config = null;
    }
  });

  it('lifts warning-band and open-alert temperatures into Worth checking, but withholds stale or offline readings', () => {
    // Warning-band reading (77 C against 75/80) uses amber classes and must
    // appear under Worth checking rather than being dropped.
    render(() => (
      <NodeDrawer
        node={makeNode({ cpuTemperature: 77, temperature: undefined })}
        temperatureThresholds={{ warning: 75, critical: 80 }}
      />
    ));
    const warnCell = within(screen.getByTestId('node-drawer-exceptions'))
      .getByText('77°C')
      .closest('td');
    expect(warnCell).toHaveClass('text-amber-700');
    cleanup();

    // Cooling reading (72 C) holds warning tone while an unacknowledged
    // temperature alert remains open, and drops once acknowledged.
    const tempAlert = makeAlert({
      id: 'node-temp-open',
      type: 'temperature',
      level: 'warning',
      resourceId: 'homelab-pve-node-1',
      value: 72,
      threshold: 80,
      acknowledged: false,
    });
    render(() => (
      <NodeDrawer
        node={makeNode({ cpuTemperature: 72, temperature: undefined })}
        temperatureThresholds={{ warning: 75, critical: 80 }}
        alerts={[tempAlert]}
        ownAlerts={[tempAlert]}
      />
    ));
    expect(
      within(screen.getByTestId('node-drawer-exceptions')).getByText('72°C').closest('td'),
    ).toHaveClass('text-amber-700');
    cleanup();

    render(() => (
      <NodeDrawer
        node={makeNode({ cpuTemperature: 72, temperature: undefined })}
        temperatureThresholds={{ warning: 75, critical: 80 }}
        alerts={[{ ...tempAlert, acknowledged: true }]}
        ownAlerts={[{ ...tempAlert, acknowledged: true }]}
      />
    ));
    expect(screen.queryByTestId('node-drawer-exceptions')).toBeNull();
    cleanup();

    // Offline, last-known, and stale-sensor nodes must not lift old hot
    // temperatures or CPU records as live Worth checking exceptions.
    const hotTemperature = {
      cpuPackage: 86,
      cpuMax: 86,
      cpuMin: 45,
      cpuMaxRecord: 88,
      available: true,
      hasCPU: true,
      lastUpdate: new Date().toISOString(),
    };
    for (const props of [
      { node: makeNode({ status: 'offline', cpuTemperature: 86, temperature: hotTemperature }) },
      {
        node: makeNode({ cpuTemperature: 86, temperature: hotTemperature }),
        readingState: { variant: 'warning' as const, label: 'Stale', lastKnown: true },
      },
      {
        node: makeNode({ sensorsStale: true, cpuTemperature: 86, temperature: hotTemperature }),
      },
    ]) {
      render(() => <NodeDrawer {...props} temperatureThresholds={{ warning: 75, critical: 80 }} />);
      expect(screen.queryByTestId('node-drawer-exceptions')).toBeNull();
      const recordCell = openTechnicalDetails().getByText('88°C').closest('td');
      expect(recordCell).not.toHaveClass('text-rose-700');
      expect(recordCell).not.toHaveClass('text-amber-700');
      cleanup();
    }
  });

  it('shows typed NVIDIA telemetry reported by the linked PVE agent', () => {
    render(() => (
      <NodeDrawer
        node={makeNode({
          linkedAgentId: 'pve-agent',
          sensors: {
            temperatureCelsius: { gpu_nvidia_0: 63 },
            gpu: [
              {
                id: '0',
                name: 'NVIDIA RTX A6000',
                temperatureCelsius: 63,
                utilizationPercent: 42,
                memoryUsedBytes: 8 * 1024 * 1024 * 1024,
                memoryTotalBytes: 48 * 1024 * 1024 * 1024,
              },
            ],
          },
        })}
      />
    ));

    // GPU readings stay visible in Sensors rather than inside closed Details.
    const sensors = within(screen.getByTestId('node-drawer-sensors'));
    expect(sensors.getByText('Sensors')).toBeInTheDocument();
    expect(sensors.getByText('GPU 0')).toBeInTheDocument();
    expect(
      sensors.getByText('NVIDIA RTX A6000 · 63°C · 42% · 8.00 GB / 48.0 GB'),
    ).toBeInTheDocument();
  });

  it('shows linked-agent RAPL watts under Hardware in node Details, without inventing heat', () => {
    render(() => (
      <NodeDrawer
        node={makeNode({
          temperature: undefined,
          cpuTemperature: undefined,
          sensors: {
            powerWatts: { cpu_core: 6.1511, cpu_package: 12.87716, dram: 1.74011 },
          },
        })}
      />
    ));

    const details = screen.getByTestId('node-technical-details') as HTMLDetailsElement;
    expect(details).not.toHaveAttribute('open');
    expect(within(details).getByText('12.9 W')).not.toBeVisible();
    fireEvent.click(within(details).getByText('Details'));
    const hardware = within(details).getByText('Hardware').closest('tbody')!;
    expect(hardware).toHaveTextContent('CPU Core Power6.2 W');
    expect(hardware).toHaveTextContent('CPU Package Power12.9 W');
    expect(hardware).toHaveTextContent('DRAM Power1.7 W');
    expect(within(details).queryByText(/°[CF]/)).toBeNull();
    expect(within(details).getByText('12.9 W')).toBeVisible();
  });

  it('shows measured zero power but omits non-finite and absent readings', () => {
    render(() => (
      <NodeDrawer
        node={makeNode({
          sensors: {
            powerWatts: { cpu_core: 0, cpu_package: Number.NaN, dram: Number.POSITIVE_INFINITY },
          },
        })}
      />
    ));

    const details = openTechnicalDetails();
    expect(details.getByText('CPU Core Power')).toBeVisible();
    expect(details.getByText('0.0 W')).toBeVisible();
    expect(details.queryByText('CPU Package Power')).toBeNull();
    expect(details.queryByText('DRAM Power')).toBeNull();
  });

  it('refreshes power, qualifies a silent agent, and withdraws missing sensors in the open drawer', () => {
    const [node, setNode] = createSignal(
      makeNode({ sensors: { powerWatts: { cpu_package: 12.9 } } }),
    );
    render(() => <NodeDrawer node={node()} />);
    const details = screen.getByTestId('node-technical-details') as HTMLDetailsElement;
    details.open = true;
    expect(within(details).getByText('12.9 W')).toBeVisible();

    setNode({ ...node(), sensors: { powerWatts: { cpu_package: 9.5 } } });
    expect(within(details).queryByText('12.9 W')).toBeNull();
    expect(within(details).getByText('9.5 W')).toBeVisible();

    // Proxmox can stay online after its linked host agent stops reporting.
    setNode({ ...node(), sensorsStale: true });
    expect(within(details).getByText('9.5 W (last known)')).toHaveAttribute(
      'title',
      'Last known reading, not current: host agent stopped reporting',
    );
    setNode({ ...node(), sensorsStale: false });
    expect(within(details).getByText('9.5 W')).toBeVisible();
    expect(within(details).queryByText(/last known/)).toBeNull();

    setNode({ ...node(), sensors: undefined });
    expect(within(details).queryByText('CPU Package Power')).toBeNull();
    expect(screen.getByTestId('node-technical-details')).toBe(details);
    expect(details.open).toBe(true);
  });

  it('puts the active alert problem before context and visible inventory', () => {
    render(() => (
      <NodeDrawer
        node={makeNode()}
        alerts={[
          {
            id: 'alert-disk',
            type: 'disk',
            level: 'warning',
            resourceId: 'agent:pve-node-1',
            resourceName: 'pve-node-1',
            node: 'pve-node-1',
            instance: 'homelab',
            message: 'Root disk usage is above 85%',
            value: 88,
            threshold: 85,
            startTime: new Date().toISOString(),
            acknowledged: false,
          },
        ]}
      />
    ));

    expect(screen.getByText('Needs attention')).toBeInTheDocument();
    expect(screen.getByText('Root disk usage is above 85%')).toBeInTheDocument();
    expect(screen.getAllByText('PVE 9.1.9').length).toBeGreaterThan(0);
    expect(screen.getByTestId('node-technical-details').querySelector('table')).toBeTruthy();
  });

  it('identifies child resources and reveals every active alert in place', async () => {
    render(() => (
      <NodeDrawer
        node={makeNode()}
        alerts={[
          makeAlert(),
          makeAlert({
            id: 'alert-vm-memory',
            resourceId: 'homelab-pve-node-1-100',
            resourceName: 'media-vm',
            message: 'VM memory at 90.2%',
            value: 90.2,
          }),
          makeAlert({
            id: 'alert-vm-disk',
            type: 'disk',
            resourceId: 'homelab-pve-node-1-100-c',
            resourceName: 'media-vm (C:)',
            message: 'VM disk at 90.2%',
            value: 90.2,
          }),
          makeAlert({
            id: 'alert-backup',
            type: 'backup-age',
            level: 'info',
            resourceId: 'homelab-pve-node-1-101',
            resourceName: 'archive-vm',
            message: 'Latest backup is 8 days old',
            value: 8,
            threshold: 7,
          }),
        ]}
      />
    ));

    const attention = within(screen.getByTestId('drawer-attention-section'));
    expect(attention.getByText('4 active')).toBeInTheDocument();
    expect(attention.getByText('pve-node-1')).toBeInTheDocument();
    expect(attention.getByText('media-vm')).toBeInTheDocument();
    expect(attention.getByText('media-vm (C:)')).toBeInTheDocument();
    expect(attention.queryByText('archive-vm')).not.toBeInTheDocument();

    const revealButton = attention.getByRole('button', { name: 'Show 1 more alert' });
    expect(revealButton).toHaveAttribute('aria-expanded', 'false');
    await fireEvent.click(revealButton);

    expect(attention.getByText('archive-vm')).toBeInTheDocument();
    expect(attention.getByText('Backup Age')).toBeInTheDocument();
    expect(attention.getByText('Info')).toBeInTheDocument();
    expect(attention.getByRole('button', { name: 'Show fewer alerts' })).toHaveAttribute(
      'aria-expanded',
      'true',
    );
  });

  it('uses canonical history coordinates instead of the display resource identity', async () => {
    render(() => (
      <NodeDrawer
        node={makeNode({
          id: 'agent-canonical-id',
          linkedAgentId: '',
          metricsTarget: { resourceType: 'node', resourceId: 'cluster-pve-native' },
        })}
      />
    ));
    await waitFor(() =>
      expect(chartsApiMocks.getMetricsHistory).toHaveBeenCalledWith(
        expect.objectContaining({
          resourceType: 'node',
          resourceId: 'cluster-pve-native',
          range: '24h',
        }),
      ),
    );
    expect(
      screen.getAllByTestId('guest-history-group-chart').map((chart) => chart.dataset.historyGroup),
    ).toEqual(['utilization', 'network', 'thermals']);
  });

  it('renders API-only node history without unavailable disk throughput', async () => {
    render(() => (
      <NodeDrawer
        node={makeNode({
          id: 'homelab-pve-node-1',
          type: 'node',
          linkedAgentId: '',
        })}
      />
    ));

    await waitFor(() => {
      expect(chartsApiMocks.getMetricsHistory).toHaveBeenCalledWith(
        expect.objectContaining({
          resourceType: 'node',
          resourceId: 'homelab-pve-node-1',
          range: '24h',
        }),
      );
    });

    const charts = screen.getAllByTestId('guest-history-group-chart');
    expect(charts).toHaveLength(3);
    expect(charts.map((chart) => chart.dataset.historyGroup)).toEqual([
      'utilization',
      'network',
      'thermals',
    ]);

    const thermalChart = charts[2];
    expect(within(thermalChart).getByText('Thermals')).toBeInTheDocument();
    expect(thermalChart).toHaveTextContent('65°C');
    expect(screen.getByTestId('guest-history-range-control')).toBeInTheDocument();
  });

  it('keeps agent history and disk throughput when a Unified Agent is linked', async () => {
    render(() => <NodeDrawer node={makeNode({ linkedAgentId: 'agent:pve-node-1' })} />);

    await waitFor(() => {
      expect(chartsApiMocks.getMetricsHistory).toHaveBeenCalledWith(
        expect.objectContaining({
          resourceType: 'agent',
          resourceId: 'pve-node-1',
          range: '24h',
        }),
      );
    });

    const charts = screen.getAllByTestId('guest-history-group-chart');
    expect(charts.map((chart) => chart.dataset.historyGroup)).toEqual([
      'utilization',
      'network',
      'disk-io',
      'thermals',
    ]);
  });
});

const EMPTY_HISTORY = {
  resourceType: 'agent',
  resourceId: 'pve-node-1',
  range: '24h',
  start: 1,
  end: 3,
  metrics: {},
  source: 'store',
};

const utilizationChart = async () =>
  (await screen.findAllByTestId('guest-history-group-chart')).find(
    (chart) => chart.dataset.historyGroup === 'utilization',
  )!;

describe('NodeDrawer Overview charts', () => {
  it('lists Worth checking as one line under the alerts line, above the charts', async () => {
    render(() => (
      <NodeDrawer
        node={makeNode({
          pendingUpdatesStatus: 'unavailable',
          pendingUpdatesReason: 'source_unavailable',
        })}
      />
    ));
    const chart = await utilizationChart();
    const worth = screen.getByTestId('node-drawer-exceptions');
    expect(
      worth.compareDocumentPosition(chart) & window.Node.DOCUMENT_POSITION_FOLLOWING,
    ).toBeTruthy();
    const row = within(worth).getByText('Updates').closest('tr')!;
    expect(row).toHaveTextContent('Unavailable · Proxmox source unavailable');
    expect(
      within(row)
        .getByText(/Proxmox source unavailable/)
        .closest('td'),
    ).toHaveClass('text-amber-700');
  });

  const guestAlert = makeAlert({
    id: 'guest-memory',
    resourceId: 'qemu-281',
    resourceName: 'msp-eval-lab',
    message: 'VM memory at 85.4%',
    threshold: 85,
  });

  it("draws an alert line only for the node's own alert, not a guest's on the same node", async () => {
    render(() => <NodeDrawer node={makeNode()} alerts={[guestAlert]} />);
    const chart = await utilizationChart();
    // The guest's alert is still listed under Needs attention.
    expect(screen.getByText('VM memory at 85.4%')).toBeInTheDocument();
    expect(chart.querySelector('[data-history-threshold]')).toBeNull();
  });

  it("draws the node's own memory alert on the utilization chart", async () => {
    render(() => <NodeDrawer node={makeNode()} alerts={[makeAlert(), guestAlert]} />);
    const chart = await utilizationChart();
    const line = chart.querySelector('[data-history-threshold="memory"]');
    expect(line).toHaveClass('text-amber-500');
    expect(line).toHaveTextContent('Memory alert at 90.0%');
  });

  it("does not present an offline node's last readings as live", async () => {
    chartsApiMocks.getMetricsHistory.mockResolvedValue(EMPTY_HISTORY);
    render(() => <NodeDrawer node={makeNode({ status: 'offline', cpuTemperature: 65 })} />);
    await waitFor(() => expect(chartsApiMocks.getMetricsHistory).toHaveBeenCalled());
    expect(screen.getByTestId('node-drawer-readings-withheld')).toHaveTextContent(
      'Node is offline. Showing its history only.',
    );
    await screen.findAllByText('No stored history in this range');
    expect(document.querySelector('[data-history-current]')).toBeNull();
    expect(document.querySelector('[data-history-last-known]')).toBeNull();
  });

  it('keeps NVMe and GPU sensor readings visible rather than inside closed Details', () => {
    render(() => (
      <NodeDrawer
        node={makeNode({
          temperature: {
            ...makeNode().temperature!,
            nvme: [{ device: 'nvme0', temp: 71 }],
          },
        })}
      />
    ));
    const sensors = screen.getByTestId('node-drawer-sensors');
    expect(sensors.closest('details')).toBeNull();
    expect(within(sensors).getByText(/nvme0 71/)).toBeInTheDocument();
  });

  it("uses the table's own-alert list when its id differs from the node record", async () => {
    // Proxmox node alerts are keyed on the cluster-qualified id (homelab-pve-node-1),
    // not the drawer node's id, so the table supplies the node's own alerts.
    const nodeAlert = makeAlert({
      resourceId: 'homelab-pve-node-1',
      level: 'critical',
      threshold: 95,
    });
    render(() => <NodeDrawer node={makeNode()} alerts={[nodeAlert]} ownAlerts={[nodeAlert]} />);
    const chart = await utilizationChart();
    expect(chart.querySelector('[data-history-threshold="memory"]')).toHaveClass('text-red-500');
  });

  it('states only the RAM size in the facts strip for retained node memory', () => {
    render(() => (
      <NodeDrawer
        node={makeNode({
          memory: {
            total: 8000,
            used: 3200,
            free: 4800,
            usage: 40,
            observation: { state: 'last-known', source: 'node-meminfo' },
          },
        })}
      />
    ));
    const facts = screen.getByTestId('node-drawer-facts');
    expect(facts).toHaveTextContent('RAM');
    expect(facts.textContent).not.toMatch(/ of .*RAM/);
  });

  it('keeps retained VE values visible but not current across a poll stall and recovery', async () => {
    chartsApiMocks.getMetricsHistory.mockResolvedValue(EMPTY_HISTORY);
    const [silent, setSilent] = createSignal(false);
    render(() => (
      <NodeDrawer
        node={makeNode({ cpu: 37, status: 'degraded', connectionHealth: 'healthy' })}
        readingState={
          silent()
            ? { variant: 'warning', label: 'Stale', lastKnown: true }
            : { variant: 'success', label: 'Online' }
        }
      />
    ));
    const chart = await utilizationChart();
    await within(chart).findByText('No stored history in this range');
    expect(chart.querySelector('[data-history-current="cpu"]')).toHaveTextContent('37.0%');
    setSilent(true);
    expect(screen.getByRole('img', { name: 'Stale' })).toHaveClass('bg-amber-500');
    expect(chart.querySelector('[data-history-current]')).toBeNull();
    for (const metric of ['cpu', 'memory', 'disk']) {
      expect(chart.querySelector(`[data-history-last-known="${metric}"]`)).toHaveTextContent(
        'last known',
      );
    }
    const facts = screen.getByTestId('node-drawer-facts');
    expect(facts).toHaveTextContent('Last known:');
    setSilent(false);
    expect(screen.getByRole('img', { name: 'Online' })).toHaveClass('bg-emerald-500');
    expect(chart.querySelector('[data-history-current="cpu"]')).toHaveTextContent('37.0%');
    expect(facts).not.toHaveTextContent('Last known:');
  });

  it('labels retained node memory as last known instead of live', async () => {
    chartsApiMocks.getMetricsHistory.mockResolvedValue(EMPTY_HISTORY);
    render(() => (
      <NodeDrawer
        node={makeNode({
          memory: {
            total: 8000,
            used: 3200,
            free: 4800,
            usage: 40,
            observation: { state: 'last-known', source: 'node-meminfo' },
          },
        })}
      />
    ));
    const chart = await utilizationChart();
    await within(chart).findByText('No stored history in this range');
    expect(chart.querySelector('[data-history-last-known="memory"]')).toHaveTextContent(
      'Memory40.0%last known',
    );
    expect(chart.querySelector('[data-history-current="memory"]')).toBeNull();
  });

  it('names the measured mount in the facts and storage details, including retained readings', () => {
    const disk = { mountpoint: '/var/log', total: 1024, used: 768, free: 256, usage: 75 };
    const [mount, setMount] = createSignal('/var/log');
    render(() => (
      <NodeDrawer
        node={makeNode({ disk: { ...disk, mountpoint: mount() } })}
        readingState={{ variant: 'warning', label: 'Stale', lastKnown: true }}
      />
    ));
    const facts = screen.getByTestId('node-drawer-facts');
    const details = openTechnicalDetails();
    expect(facts).toHaveTextContent('Last known: 768 B of 1.00 KB on /var/log');
    expect(details.getByText('/var/log')).toBeVisible();
    expect(details.getByText('256 B')).toBeVisible();
    expect(details.queryByText('Root free')).toBeNull();
    setMount('/');
    expect(facts).toHaveTextContent('Last known: 768 B of 1.00 KB root disk');
    expect(details.getByText('Root free')).toBeVisible();
    expect(details.queryByText('/var/log')).toBeNull();
  });

  it('does not show a filled-in zero for a node with no disk measurement', async () => {
    chartsApiMocks.getMetricsHistory.mockResolvedValue(EMPTY_HISTORY);
    render(() => (
      <NodeDrawer node={makeNode({ disk: { total: 0, used: 0, free: 0, usage: 0 } })} />
    ));
    const chart = await utilizationChart();
    await within(chart).findByText('No stored history in this range');
    expect(chart).toHaveTextContent('Disk-');
    expect(chart).not.toHaveTextContent('Disk0.0%');
    expect(screen.getByTestId('node-drawer-facts')).not.toHaveTextContent('root disk');
  });

  it("charts the backend's primary CPU temperature, the reading its history records", async () => {
    // The details carry a hotter core than the backend's primary reading. The
    // chart must fall back to the backend value: its history is recorded under
    // the backend rule, so a recomputed reading would disagree with it.
    chartsApiMocks.getMetricsHistory.mockResolvedValue(EMPTY_HISTORY);
    render(() => (
      <NodeDrawer
        node={makeNode({
          cpuTemperature: 44,
          temperature: {
            cpuPackage: 44,
            cpuMax: 51,
            cores: [{ core: 0, temp: 51 }],
            available: true,
            hasCPU: true,
            lastUpdate: new Date().toISOString(),
          },
        })}
      />
    ));
    const charts = await screen.findAllByTestId('guest-history-group-chart');
    const thermals = charts.find((chart) => chart.dataset.historyGroup === 'thermals')!;
    await within(thermals).findByText('No stored history in this range');
    const reading = thermals.querySelector('[data-history-current="temperature"]');
    expect(reading).toHaveTextContent('44°C');
    expect(reading?.textContent).not.toContain('51');
  });

  it('shows live readings on a healthy node before any history is stored', async () => {
    chartsApiMocks.getMetricsHistory.mockResolvedValue(EMPTY_HISTORY);
    render(() => (
      <NodeDrawer
        node={makeNode({
          cpu: 37,
          memory: { total: 8000, used: 4000, free: 4000, usage: 50 },
          disk: { total: 1000, used: 250, free: 750, usage: 25 },
        })}
      />
    ));
    const chart = await utilizationChart();
    await within(chart).findByText('No stored history in this range');
    expect(chart.querySelector('[data-history-current="cpu"]')).toHaveTextContent(
      'CPU37.0%current',
    );
    expect(chart.querySelector('[data-history-current="disk"]')).toHaveTextContent(
      'Disk25.0%current',
    );
    const facts = screen.getByTestId('node-drawer-facts');
    expect(facts).toHaveTextContent(/of 7\.81 KB RAM/);
    expect(facts).toHaveTextContent(/250 B of 1000 B root disk/);
  });

  it("states only an offline node's capacity, not a used amount that reads as live", async () => {
    render(() => <NodeDrawer node={makeNode({ status: 'offline' })} />);
    const facts = screen.getByTestId('node-drawer-facts');
    expect(facts).toHaveTextContent('RAM');
    expect(facts.textContent).not.toMatch(/ of .*RAM/);
  });

  it('tones a reading for an alert that carries no numeric trigger, without a line', async () => {
    const nodeAlert = makeAlert({ threshold: undefined, level: 'critical' });
    render(() => <NodeDrawer node={makeNode()} alerts={[nodeAlert]} ownAlerts={[nodeAlert]} />);
    const chart = await utilizationChart();
    await waitFor(() => expect(chart.querySelector('path[data-history-series]')).not.toBeNull());
    expect(chart.querySelector('[data-history-threshold]')).toBeNull();
    const memoryReading = chart.querySelector('span[class*="text-red-700"]');
    expect(memoryReading).not.toBeNull();
  });

  it('describes an alert trigger to assistive technology, not only in an SVG title', async () => {
    render(() => <NodeDrawer node={makeNode()} alerts={[makeAlert()]} ownAlerts={[makeAlert()]} />);
    const chart = await utilizationChart();
    const plot = within(chart).getByRole('img', { name: 'Utilization history' });
    await waitFor(() =>
      expect(plot).toHaveAccessibleDescription(/Memory warning alert at 90\.0%\./),
    );
  });

  it('opens the charts on 24 hours with the range picker beside them', async () => {
    render(() => <NodeDrawer node={makeNode()} />);
    await utilizationChart();
    expect(screen.getByTestId('guest-history-range-control')).toHaveValue('24h');
    fireEvent.change(screen.getByTestId('guest-history-range-control'), {
      target: { value: '7d' },
    });
    await waitFor(() =>
      expect(chartsApiMocks.getMetricsHistory.mock.calls.map(([params]) => params.range)).toEqual([
        '24h',
        '7d',
      ]),
    );
  });

  it('reads history once while Overview shows and stops reading behind Manage', async () => {
    vi.useFakeTimers({ shouldAdvanceTime: true });
    try {
      render(() => <NodeDrawer node={makeNode()} />);
      await utilizationChart();
      await waitFor(() => expect(chartsApiMocks.getMetricsHistory).toHaveBeenCalledTimes(1));
      expect(chartsApiMocks.getMetricsHistory.mock.calls[0][0]).toMatchObject({ range: '24h' });
      fireEvent.click(screen.getByRole('tab', { name: 'Manage' }));
      await vi.advanceTimersByTimeAsync(120_000);
      expect(chartsApiMocks.getMetricsHistory).toHaveBeenCalledTimes(1);
    } finally {
      vi.useRealTimers();
    }
  });

  it('shows what Patrol checks on the node once Patrol looks at it', () => {
    patrol.looks = false;
    const { unmount } = render(() => <NodeDrawer node={makeNode()} />);
    expect(screen.queryByRole('tab', { name: 'Patrol' })).toBeNull();
    unmount();
    patrol.looks = true;
    render(() => <NodeDrawer node={makeNode()} />);
    fireEvent.click(screen.getByRole('tab', { name: 'Patrol' }));
    expect(screen.getByText('Patrol on pve-node-1 (agent:pve-node-1)')).toBeInTheDocument();
    patrol.looks = false;
  });

  it('shows the read-only Proxmox HA maintenance notice on the Manage tab when haMaintenance is active', () => {
    render(() => <NodeDrawer node={makeNode({ haMaintenance: true, haState: 'maintenance' })} />);
    fireEvent.click(screen.getByRole('tab', { name: 'Manage' }));
    const notice = screen.getByTestId('node-ha-maintenance-notice');
    expect(notice).toHaveTextContent('Proxmox HA maintenance mode active');
    expect(notice).toHaveTextContent(
      'Node alerts and Patrol findings are suppressed automatically',
    );
  });

  it('omits the Proxmox HA maintenance notice when haMaintenance is false', () => {
    render(() => <NodeDrawer node={makeNode({ haMaintenance: false })} />);
    fireEvent.click(screen.getByRole('tab', { name: 'Manage' }));
    expect(screen.queryByTestId('node-ha-maintenance-notice')).toBeNull();
  });
});
