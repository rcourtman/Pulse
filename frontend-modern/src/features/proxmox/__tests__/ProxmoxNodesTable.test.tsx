import { cleanup, fireEvent, render, screen } from '@solidjs/testing-library';
import { createSignal, type JSX } from 'solid-js';
import { createStore } from 'solid-js/store';
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest';

import type { Resource } from '@/types/resource';
import { getTemperatureTextClass } from '@/utils/temperature';
import { ProxmoxNodesTable } from '../ProxmoxNodesTable';

const nodeDrawerMock = vi.hoisted(() => vi.fn());
const activeAlertsMock = vi.hoisted(() => ({ value: {} as Record<string, unknown> }));
const config = vi.hoisted(() => vi.fn());
const getMetricThresholdsMock = vi.hoisted(() => vi.fn());
const temperatureGaugeMock = vi.hoisted(() => vi.fn());
const metricHistoryMock = vi.hoisted(() => vi.fn());
const nodeMetricSeriesMock = vi.hoisted(() =>
  vi.fn((_node: unknown, _metric: string): unknown[] => []),
);

const patrolRoundsMock = vi.hoisted(() => ({ issues: [] as unknown[] }));

vi.mock('@/stores/patrolRounds', () => ({
  patrolRoundsStore: {
    use: () => {},
    rounds: () => null,
    forResource: (id: string) =>
      id === 'agent:pve-node-1'
        ? {
            state: patrolRoundsMock.issues.length > 0 ? 'attention' : 'ok',
            issues: patrolRoundsMock.issues,
          }
        : undefined,
  },
}));

vi.mock('@/hooks/useBreakpoint', () => ({
  useBreakpoint: () => ({
    width: () => 1280,
  }),
}));

vi.mock('@/contexts/appRuntime', () => ({
  useWebSocket: () => ({ activeAlerts: activeAlertsMock.value }),
}));

vi.mock('@/stores/alertsActivation', () => ({
  useAlertsActivation: () => ({
    config,
    detectionEnabled: () => true,
    getMetricThresholds: getMetricThresholdsMock,
  }),
}));

vi.mock('@/components/shared/responsive', () => ({
  ResponsiveMetricCell: () => <div data-testid="responsive-metric-cell" />,
}));

vi.mock('@/components/Workloads/StackedDiskBar', () => ({
  StackedDiskBar: (props: {
    mode?: string;
    summaryStrategy?: string;
    disks?: Array<{ mountpoint?: string; device?: string }>;
    aggregateDisk?: { usage?: number; used?: number; total?: number };
    formatAggregatePercent?: (value: number) => string;
    thresholds?:
      | { warning: number; critical: number }
      | ((disk: {
          mountpoint?: string;
          device?: string;
        }) => { warning: number; critical: number } | null | undefined)
      | null;
  }) => {
    const resolved = () =>
      typeof props.thresholds === 'function'
        ? props.thresholds(props.disks?.[0] ?? { mountpoint: '/' })
        : props.thresholds;
    return (
      <div
        data-testid="stacked-disk-bar"
        data-mode={props.mode}
        data-summary-strategy={props.summaryStrategy}
        data-usage={props.aggregateDisk?.usage}
        data-used={props.aggregateDisk?.used}
        data-total={props.aggregateDisk?.total}
        data-warning={resolved()?.warning}
        data-critical={resolved()?.critical}
      >
        {props.aggregateDisk?.usage !== undefined && props.aggregateDisk.usage >= 0
          ? props.formatAggregatePercent?.(props.aggregateDisk.usage)
          : null}
      </div>
    );
  },
}));

vi.mock('@/components/Workloads/MetricMiniSparkline', () => ({
  MetricMiniSparkline: (props: {
    series: readonly unknown[];
    title?: string;
    unit?: string;
    valueContent?: JSX.Element;
    valueLabel?: string;
  }) => (
    <div
      data-testid="metric-mini-sparkline"
      data-title={props.title}
      data-unit={props.unit}
      data-value-label={props.valueLabel}
      data-series-count={props.series.length}
    >
      {props.valueContent}
    </div>
  ),
}));

vi.mock('@/components/shared/TemperatureGauge', () => ({
  TemperatureGauge: (props: {
    value: number;
    thresholds?: unknown;
    alertSeverity?: string | null;
    title?: string;
  }) => {
    temperatureGaugeMock({
      value: props.value,
      thresholds: props.thresholds,
      alertSeverity: props.alertSeverity,
      title: props.title,
    });
    return <div data-testid="temperature-gauge" />;
  },
}));

vi.mock('@/components/Workloads/useWorkloadTableMetricHistory', () => ({
  useWorkloadTableMetricHistory: (options: unknown) => {
    metricHistoryMock(options);
    return {
      getNodeMetricSeries: nodeMetricSeriesMock,
    };
  },
}));

vi.mock('@/components/Workloads/NodeDrawer', () => ({
  NodeDrawer: (props: { node: { name: string }; temperatureThresholds?: unknown }) => {
    nodeDrawerMock(props);
    return <div data-testid="node-drawer">{props.node.name}</div>;
  },
}));

const makeNodeResource = (overrides: Partial<Resource> = {}): Resource => ({
  id: 'agent:pve-node-1',
  name: 'pve-node-1',
  displayName: 'pve-node-1',
  platformId: 'homelab',
  platformType: 'proxmox-pve',
  sourceType: 'hybrid',
  status: 'online',
  type: 'agent',
  lastSeen: 1_700_000_000_000,
  cpu: { current: 42 },
  memory: { total: 8_000, used: 3_200, free: 4_800, current: 40 },
  disk: { total: 10_000, used: 4_500, free: 5_500, current: 45 },
  proxmox: {
    clusterName: 'homelab',
    nodeName: 'pve-node-1',
    pveVersion: 'pve-manager/9.1.9/ee7bad0a3d1546c9',
  },
  ...overrides,
});

const makeNodeResources = (count: number): Resource[] =>
  Array.from({ length: count }, (_, index) =>
    makeNodeResource({
      id: `agent:pve-node-${index + 1}`,
      name: `pve-node-${index + 1}`,
      displayName: `pve-node-${index + 1}`,
      proxmox: {
        clusterName: 'homelab',
        nodeName: `pve-node-${index + 1}`,
      },
    }),
  );

beforeEach(() => {
  vi.clearAllMocks();
  vi.stubGlobal(
    'ResizeObserver',
    class {
      observe() {}
      unobserve() {}
      disconnect() {}
    },
  );
  nodeMetricSeriesMock.mockImplementation(() => []);
  config.mockReturnValue(null);
  getMetricThresholdsMock.mockReturnValue({ warning: 80, critical: 85 });
  activeAlertsMock.value = {};
});

afterEach(() => {
  // The header sort persists per table via localStorage; clear it so one
  // test's sort choice cannot leak into the next render.
  window.localStorage.clear();
  cleanup();
  vi.unstubAllGlobals();
});

describe('ProxmoxNodesTable', () => {
  it('marks the nodes Patrol looks after, and says what is wrong', () => {
    patrolRoundsMock.issues = [
      { id: 'os_support', state: 'attention', summary: 'Proxmox VE 8 is no longer supported.' },
    ];
    render(() => (
      <ProxmoxNodesTable
        nodes={makeNodeResources(2)}
        guests={[]}
        emptyIcon={<span />}
        emptyTitle="No Proxmox VE nodes"
        emptyDescription="No nodes"
      />
    ));
    const mark = screen.getByTestId('patrol-watch-mark');
    expect(mark.closest('tr')).toHaveTextContent('pve-node-1');
    expect(mark).toHaveAttribute('title', 'Patrol: Proxmox VE 8 is no longer supported.');
    patrolRoundsMock.issues = [];
  });

  it.each([
    {
      name: 'prefers the published node history target over the native fallback',
      metricsTarget: { resourceType: 'node', resourceId: 'recorded-pve-member-231' },
      linkedAgentId: undefined,
      expected: { resourceType: 'node', resourceId: 'recorded-pve-member-231' },
    },
    {
      name: 'uses a node-typed native fallback for an API-only row without a target',
      metricsTarget: undefined,
      linkedAgentId: undefined,
      expected: { resourceType: 'node', resourceId: 'native-pve-member-232' },
    },
    {
      name: 'retains the agent target for a linked row',
      metricsTarget: { resourceType: 'agent', resourceId: 'linked-agent' },
      linkedAgentId: 'linked-agent',
      expected: { resourceType: 'agent', resourceId: 'linked-agent' },
    },
    {
      name: 'retains the linked agent path even without a published target',
      metricsTarget: undefined,
      linkedAgentId: 'linked-agent',
      expected: undefined,
    },
  ] as const)('$name', ({ metricsTarget, linkedAgentId, expected }) => {
    const node = makeNodeResource({
      name: 'Renamed member',
      sourceType: linkedAgentId ? 'hybrid' : 'api',
      metricsTarget,
      agent: linkedAgentId ? { agentId: linkedAgentId } : undefined,
      proxmox: { instance: 'North cluster', nodeName: 'native', sourceId: 'native-pve-member-232' },
    });
    render(() => (
      <ProxmoxNodesTable
        nodes={[node]}
        guests={[]}
        metricDisplayMode={() => 'sparklines'}
        emptyIcon={<span />}
        emptyTitle="No Proxmox VE nodes"
        emptyDescription="No nodes"
      />
    ));

    expect(nodeMetricSeriesMock).toHaveBeenCalledWith(
      expect.objectContaining({ id: node.id, metricsTarget: expected, linkedAgentId }),
      'disk',
    );
  });

  it.each([
    [0, 0, '0%', '0.0%'],
    [49, 49, '0.49%', '0.49%'],
    [88, 88, '0.88%', '0.88%'],
    [100, 100, '1%', '1%'],
    [113, 1.13, '1.13%', '1.13%'],
    [10_000, 100, '100%', '100.0%'],
  ])('uses %i measured disk bytes in bars and History', (used, current, bar, history) => {
    const [mode, setMode] = createSignal<'bars' | 'sparklines'>('bars');
    const { container } = render(() => (
      <ProxmoxNodesTable
        nodes={[
          makeNodeResource({ disk: { total: 10_000, used, current }, cpu: { current: 12.5 } }),
        ]}
        guests={[]}
        metricDisplayMode={mode}
        metricHoverMode={() => 'details'}
        emptyIcon={<span />}
        emptyTitle="No Proxmox VE nodes"
        emptyDescription="No nodes"
      />
    ));
    const diskBar = screen.getByTestId('stacked-disk-bar');
    expect(diskBar).toHaveTextContent(bar);
    expect(diskBar).toHaveAttribute('data-used', String(used));
    expect(diskBar).toHaveAttribute('data-total', '10000');

    setMode('sparklines');
    expect(container.querySelector('[data-title="pve-node-1 disk history"]')).toHaveAttribute(
      'data-value-label',
      history,
    );
    expect(container.querySelector('[data-title="pve-node-1 CPU history"]')).toHaveAttribute(
      'data-value-label',
      '12.5%',
    );
  });

  it('orders measured disk use ahead of unknown and keeps percentage-only readings', async () => {
    const { container } = render(() => (
      <ProxmoxNodesTable
        nodes={[
          makeNodeResource({ disk: { total: 10_000, used: 88, current: 88 } }),
          makeNodeResource({
            id: 'agent:pve-node-2',
            name: 'pve-node-2',
            disk: { current: 1.13 },
          }),
          makeNodeResource({
            id: 'agent:pve-node-3',
            name: 'pve-node-3',
            disk: { total: 10_000, current: -1 },
          }),
        ]}
        guests={[]}
        metricDisplayMode={() => 'sparklines'}
        emptyIcon={<span />}
        emptyTitle="No Proxmox VE nodes"
        emptyDescription="No nodes"
      />
    ));
    await fireEvent.click(screen.getByRole('button', { name: 'Disk' }));
    const rows = Array.from(container.querySelectorAll('[data-proxmox-host-row]'));
    expect(rows.map((row) => row.getAttribute('data-proxmox-host-row'))).toEqual([
      'agent:pve-node-2',
      'agent:pve-node-1',
      'agent:pve-node-3',
    ]);
    const diskLabel = (name: string) =>
      container
        .querySelector(`[data-title="${name} disk history"]`)
        ?.getAttribute('data-value-label');
    expect(diskLabel('pve-node-2')).toBe('1.13%');
    expect(diskLabel('pve-node-3')).toBeNull();
  });

  it.each([
    [0, { total: 10_000, used: 0, current: 0 }, '0.0%', '0.0%'],
    [0.004, { current: 0.004 }, '<0.01%', '<0.01%'],
    [0.62, { total: 10_000, used: 88, current: 88 }, '0.62%', '0.88%'],
    [1, { total: 10_000, used: 100, current: 100 }, '1%', '1%'],
    [1.13, { current: 1.24 }, '1.13%', '1.24%'],
    [46.25, { total: 10_000, used: 4_080, current: 40.8 }, '46.3%', '40.8%'],
  ])(
    'shows %s CPU and memory in Trends without rescaling',
    (cpu, memory, cpuLabel, memoryLabel) => {
      const { container } = render(() => (
        <ProxmoxNodesTable
          nodes={[makeNodeResource({ cpu: { current: cpu }, memory })]}
          guests={[]}
          metricDisplayMode={() => 'sparklines'}
          emptyIcon={<span />}
          emptyTitle="No Proxmox VE nodes"
          emptyDescription="No nodes"
        />
      ));

      expect(container.querySelector('[data-title="pve-node-1 CPU history"]')).toHaveAttribute(
        'data-value-label',
        cpuLabel,
      );
      expect(container.querySelector('[data-title="pve-node-1 memory history"]')).toHaveAttribute(
        'data-value-label',
        memoryLabel,
      );
    },
  );

  it.each([
    [{ total: 10_000, used: 62, current: 0.62 }, '0.62%'],
    [{ total: 10_000, used: 88, current: 88 }, '0.88%'],
    [{ current: 1.13 }, '1.13%'],
    [{ current: 0.004 }, '<0.01%'],
    [{ total: 10_000, used: 0, current: 0 }, '0%'],
    [{ total: 10_000, used: 1_640, current: 16.4 }, '16%'],
    [undefined, '—'],
  ])('labels memory Bars for reading %j as %s', (memory, label) => {
    const { container } = render(() => (
      <ProxmoxNodesTable
        nodes={[makeNodeResource({ memory })]}
        guests={[]}
        metricDisplayMode={() => 'bars'}
        emptyIcon={<span />}
        emptyTitle="No Proxmox VE nodes"
        emptyDescription="No nodes"
      />
    ));
    const index = screen.getByRole('button', { name: 'Memory' }).closest('th')!.cellIndex;
    const cell =
      container.querySelector<HTMLTableRowElement>('[data-proxmox-host-row]')!.cells[index];
    const value = cell.querySelector('[data-animated-number]');
    if (memory) {
      expect(value).toHaveTextContent(label);
      expect(value).toHaveAttribute('aria-label', label);
    } else {
      expect(cell.textContent?.trim()).toBe('—');
      expect(value).toBeNull();
    }
  });

  it('keeps the nodes named by a field search that no node text matches', () => {
    render(() => (
      <ProxmoxNodesTable
        nodes={[
          makeNodeResource({
            proxmox: { nodeName: 'pve-node-1', pendingUpdates: 1 } as Resource['proxmox'],
          }),
          makeNodeResource({ id: 'agent:pve-node-2', name: 'pve-node-2' }),
        ]}
        guests={[]}
        search={() => 'tags:web'}
        fieldSearchNodeIds={() => new Set(['agent:pve-node-1'])}
        emptyIcon={<span />}
        emptyTitle="No Proxmox VE nodes"
        emptyDescription="No nodes"
      />
    ));

    expect(screen.getByText('pve-node-1')).toBeInTheDocument();
    expect(screen.queryByText('pve-node-2')).not.toBeInTheDocument();
    expect(screen.getByTitle('1 pending apt update')).toHaveTextContent(/^1 update$/);
  });

  it('uses the shared workload search to narrow the host preview and count', () => {
    render(() => (
      <ProxmoxNodesTable
        nodes={makeNodeResources(10)}
        guests={[]}
        search={() => 'pve-node-9'}
        emptyIcon={<span />}
        emptyTitle="No Proxmox VE nodes"
        emptyDescription="No nodes"
      />
    ));

    expect(screen.getByText('Nodes').parentElement).toHaveTextContent('Nodes1of 10');
    expect(screen.getByText('pve-node-9')).toBeInTheDocument();
    expect(screen.queryByText('pve-node-1')).not.toBeInTheDocument();
    expect(screen.queryByRole('button', { name: 'Show all 10 nodes' })).not.toBeInTheDocument();
  });

  it('keeps large estates bounded until the operator expands the node preview', () => {
    render(() => (
      <ProxmoxNodesTable
        nodes={makeNodeResources(14)}
        guests={[]}
        emptyIcon={<span />}
        emptyTitle="No Proxmox VE nodes"
        emptyDescription="No nodes"
      />
    ));

    expect(screen.getAllByRole('row')).toHaveLength(13);
    const showAll = screen.getByRole('button', { name: 'Show all 14 nodes' });
    expect(showAll).toHaveAttribute('aria-expanded', 'false');
    expect(showAll.closest('[data-platform-table-preview-footer]')).toBeInTheDocument();
    expect(showAll.parentElement).toHaveTextContent('2 more below');
    expect(
      screen.getByRole('table').compareDocumentPosition(showAll) & Node.DOCUMENT_POSITION_FOLLOWING,
    ).toBeTruthy();

    fireEvent.click(showAll);
    expect(screen.getAllByRole('row')).toHaveLength(15);
    expect(screen.getByRole('button', { name: 'Show fewer nodes' })).toHaveAttribute(
      'aria-expanded',
      'true',
    );

    fireEvent.click(screen.getByRole('button', { name: 'Show fewer nodes' }));
    expect(screen.getAllByRole('row')).toHaveLength(13);
  });

  const renderedNodeNames = () =>
    screen.getAllByText(/^pve-node-\d+$/).map((name) => name.textContent);

  it('puts nodes with problems inside the capped preview, worst first', () => {
    const nodes = makeNodeResources(16);
    nodes[13] = { ...nodes[13], status: 'degraded' };
    nodes[15] = { ...nodes[15], status: 'offline' };
    activeAlertsMock.value = {
      disk: {
        id: 'disk',
        resourceId: nodes[14].id,
        level: 'critical',
        type: 'disk',
        message: 'Disk at 97%',
        acknowledged: false,
      },
    };
    render(() => (
      <ProxmoxNodesTable
        nodes={nodes}
        guests={[]}
        emptyIcon={<span />}
        emptyTitle="No Proxmox VE nodes"
        emptyDescription="No nodes"
      />
    ));

    expect(renderedNodeNames().slice(0, 5)).toEqual([
      'pve-node-16',
      'pve-node-15',
      'pve-node-14',
      'pve-node-1',
      'pve-node-2',
    ]);

    fireEvent.click(screen.getByRole('columnheader', { name: /^Node/ }));
    expect(renderedNodeNames().slice(0, 2)).toEqual(['pve-node-1', 'pve-node-2']);
  });

  it('leaves the order alone when every node is already visible', () => {
    const nodes = makeNodeResources(3);
    nodes[2] = { ...nodes[2], status: 'offline' };
    render(() => (
      <ProxmoxNodesTable
        nodes={nodes}
        guests={[]}
        emptyIcon={<span />}
        emptyTitle="No Proxmox VE nodes"
        emptyDescription="No nodes"
      />
    ));

    expect(renderedNodeNames()).toEqual(['pve-node-1', 'pve-node-2', 'pve-node-3']);
  });

  it('shows a threshold-sized estate without a continuation control', () => {
    render(() => (
      <ProxmoxNodesTable
        nodes={makeNodeResources(12)}
        guests={[]}
        emptyIcon={<span />}
        emptyTitle="No Proxmox VE nodes"
        emptyDescription="No nodes"
      />
    ));

    expect(screen.getAllByRole('row')).toHaveLength(13);
    expect(screen.queryByRole('button', { name: 'Show all 12 nodes' })).not.toBeInTheDocument();
  });

  it('keeps the phone preview to six rows with its reveal control available', () => {
    render(() => (
      <ProxmoxNodesTable
        nodes={makeNodeResources(8)}
        guests={[]}
        layoutWidth={() => 390}
        emptyIcon={<span />}
        emptyTitle="No Proxmox VE nodes"
        emptyDescription="No nodes"
      />
    ));

    expect(screen.getAllByRole('row')).toHaveLength(7);
    expect(screen.getByRole('button', { name: 'Show all 8 nodes' })).toBeVisible();
    expect(screen.getByText('2 more below')).toBeVisible();
  });

  it('names a single cluster once instead of repeating it in a column, even while searching', () => {
    render(() => (
      <ProxmoxNodesTable
        nodes={makeNodeResources(3)}
        guests={[]}
        topology={{ nodes: 3, clusters: 1, standalone: 0 }}
        search={() => 'pve-node-2'}
        inventoryCountsVisible={() => false}
        emptyIcon={<span />}
        emptyTitle="No Proxmox VE nodes"
        emptyDescription="No nodes"
      />
    ));

    expect(screen.getByTestId('proxmox-single-cluster-label')).toHaveTextContent('Cluster homelab');
    expect(screen.queryByRole('columnheader', { name: /cluster/i })).not.toBeInTheDocument();
  });

  it('hides node and topology totals through the page-owned inventory preference', () => {
    render(() => (
      <ProxmoxNodesTable
        nodes={makeNodeResources(14)}
        guests={[]}
        topology={{ nodes: 14, clusters: 1, standalone: 0 }}
        inventoryCountsVisible={() => false}
        emptyIcon={<span />}
        emptyTitle="No Proxmox VE nodes"
        emptyDescription="No nodes"
      />
    ));

    expect(screen.getByText('Nodes').parentElement).toHaveTextContent(/^Nodes$/);
    expect(screen.queryByText('1 cluster')).not.toBeInTheDocument();
    expect(screen.getByRole('button', { name: 'Show all nodes' })).toBeVisible();
    expect(screen.queryByRole('button', { name: 'Show all 14 nodes' })).not.toBeInTheDocument();
  });

  it('links each node to its PVE web interface without hijacking the row click', () => {
    render(() => (
      <ProxmoxNodesTable
        nodes={[
          makeNodeResource({
            proxmox: {
              clusterName: 'homelab',
              nodeName: 'pve-node-1',
              guestUrl: 'https://pve.example.com:8006',
            },
          }),
        ]}
        guests={[]}
        emptyIcon={<span />}
        emptyTitle="No Proxmox VE nodes"
        emptyDescription="No nodes"
      />
    ));

    const link = screen.getByRole('link', { name: 'Open web interface for pve-node-1' });
    expect(link).toHaveAttribute('href', 'https://pve.example.com:8006');
    expect(link).toHaveAttribute('target', '_blank');
    expect(link).toHaveTextContent('');
    expect(screen.getByText('pve-node-1').closest('a')).toBeNull();
    expect(screen.queryByRole('columnheader', { name: 'Web' })).not.toBeInTheDocument();
    expect(screen.queryByTestId('proxmox-host-web-link')).not.toBeInTheDocument();
    expect(screen.queryByTestId('node-drawer')).not.toBeInTheDocument();
  });

  it('builds the canonical :8006 link when no URL metadata is present', () => {
    render(() => (
      <ProxmoxNodesTable
        nodes={[makeNodeResource()]}
        guests={[]}
        emptyIcon={<span />}
        emptyTitle="No Proxmox VE nodes"
        emptyDescription="No nodes"
      />
    ));

    expect(screen.getByRole('link', { name: 'Open web interface for pve-node-1' })).toHaveAttribute(
      'href',
      'https://pve-node-1:8006',
    );
  });

  it('shows the configured display name without using it as the native web target', () => {
    render(() => (
      <ProxmoxNodesTable
        nodes={[
          makeNodeResource({
            id: 'production-pve1',
            name: 'Render East',
            displayName: 'Render East',
            proxmox: {
              clusterName: 'production',
              nodeIdentity: 'production-pve1',
              nodeName: 'pve1',
              nodeAliases: ['pve-old'],
              nodeDisplayName: 'Render East',
            },
          }),
        ]}
        guests={[]}
        emptyIcon={<span />}
        emptyTitle="No Proxmox VE nodes"
        emptyDescription="No nodes"
      />
    ));

    const link = screen.getByRole('link', { name: 'Open web interface for Render East' });
    expect(screen.getByText('Render East')).toBeInTheDocument();
    expect(link).toHaveAttribute('href', 'https://pve1:8006');
  });

  it('keeps provider-native node identity without adding a phone subtitle', () => {
    render(() => (
      <ProxmoxNodesTable
        nodes={[
          makeNodeResource({
            id: 'production-pve1',
            name: 'West Production A',
            displayName: 'West Production A',
            proxmox: {
              clusterName: 'production',
              nodeIdentity: 'production-pve1',
              nodeName: 'pve1',
              nodeDisplayName: 'West Production A',
            },
          }),
        ]}
        guests={[]}
        layoutWidth={() => 390}
        emptyIcon={<span />}
        emptyTitle="No Proxmox VE nodes"
        emptyDescription="No nodes"
      />
    ));

    expect(screen.getByText('West Production A')).toBeInTheDocument();
    expect(screen.getByTitle('West Production A · Proxmox node pve1')).toBeInTheDocument();
  });

  it('tells same-named nodes apart on a narrow row', () => {
    const narrowLabels = (nodes: Parameters<typeof makeNodeResource>[0][]) => {
      const { unmount } = render(() => (
        <ProxmoxNodesTable
          nodes={nodes.map((node) => makeNodeResource(node))}
          guests={[]}
          layoutWidth={() => 340}
          emptyIcon={<span />}
          emptyTitle="No Proxmox VE nodes"
          emptyDescription="No nodes"
        />
      ));
      const labels = nodes
        .map((node) => node?.id ?? '')
        .map(
          (id) =>
            screen.getByRole('button', {
              name: new RegExp(`^Show guests on ${nodes.find((n) => n?.id === id)?.name}`),
            }).textContent,
        );
      unmount();
      return labels;
    };

    // A unique native name stays the short label.
    expect(
      narrowLabels([
        {
          id: 'a',
          name: 'West Production A',
          displayName: 'West Production A',
          proxmox: { instance: 'west', nodeName: 'pve1' },
        },
        {
          id: 'b',
          name: 'East Production A',
          displayName: 'East Production A',
          proxmox: { instance: 'east', nodeName: 'pve2' },
        },
      ]),
    ).toEqual(['pve1', 'pve2']);

    // A shared native name gives way to the name Pulse knows each node by.
    expect(
      narrowLabels([
        {
          id: 'home',
          name: 'pmx1',
          displayName: 'pmx1',
          proxmox: { clusterName: 'Home', instance: 'Home', nodeName: 'pmx1' },
        },
        {
          id: 'hetzner',
          name: 'Hetzner pmx1',
          displayName: 'Hetzner pmx1',
          proxmox: { instance: 'Hetzner pmx1', nodeName: 'pmx1' },
        },
      ]),
    ).toEqual(['pmx1', 'Hetzner pmx1']);
  });

  it('colours the linked memory reading against Machines and leaves the API-only row alone', () => {
    config.mockReturnValue({
      nodeDefaults: { memory: { trigger: 95, clear: 90 } },
      overrides: {
        registry: { memory: { trigger: 97, clear: 92 } },
        'agent:machine': { memory: { trigger: 55, clear: 50 } },
      },
    });
    const { container } = render(() => (
      <ProxmoxNodesTable
        nodes={[
          makeNodeResource({
            id: 'registry',
            agent: { agentId: 'machine' },
            memory: { current: 60, used: 60, total: 100 },
          }),
          makeNodeResource({
            id: 'control',
            name: 'second',
            sourceType: 'api',
            memory: { current: 60, used: 60, total: 100 },
          }),
        ]}
        guests={[]}
        emptyIcon={<span />}
        emptyTitle="No Proxmox VE nodes"
        emptyDescription="No nodes"
      />
    ));
    expect(
      Array.from(container.querySelectorAll('[data-stacked-memory-segment]'), (el) =>
        el.getAttribute('fill'),
      ),
    ).toEqual(['rgba(239, 68, 68, 0.6)', 'rgba(34, 197, 94, 0.6)']);
  });

  it('colours the linked disk bar against Machines when the agent reports disks and falls back otherwise', () => {
    config.mockReturnValue({
      agentDefaults: { disk: { trigger: 85, clear: 80 } },
      nodeDefaults: { disk: { trigger: 80, clear: 75 } },
      overrides: {
        'linked-override': { disk: { trigger: 70, clear: 65 } },
        'agent:machine-override': { disk: { trigger: 95, clear: 90 } },
        'linked-partial': { disk: { trigger: 95, clear: 90 } },
        'agent:machine-partial': { cpu: { trigger: 92, clear: 87 } },
        'linked-no-disks': { disk: { trigger: 96, clear: 91 } },
        'agent:machine-no-disks': { disk: { trigger: 65, clear: 60 } },
      },
    });
    const { container } = render(() => (
      <ProxmoxNodesTable
        nodes={[
          makeNodeResource({
            id: 'linked-override',
            name: 'pve-a',
            agent: {
              agentId: 'machine-override',
              disks: [{ mountpoint: '/', device: '/dev/sda2', total: 100, used: 88 }],
            },
            disk: { total: 100, used: 88, free: 12, current: 88 },
          }),
          makeNodeResource({
            id: 'linked-partial',
            name: 'pve-b',
            agent: {
              agentId: 'machine-partial',
              disks: [{ mountpoint: '/', device: '/dev/sda2', total: 100, used: 88 }],
            },
            disk: { total: 100, used: 88, free: 12, current: 88 },
          }),
          makeNodeResource({
            id: 'linked-no-disks',
            name: 'pve-c',
            agent: { agentId: 'machine-no-disks', disks: [] },
            disk: { total: 100, used: 88, free: 12, current: 88 },
          }),
          makeNodeResource({
            id: 'api-only',
            name: 'pve-d',
            sourceType: 'api',
            disk: { total: 100, used: 88, free: 12, current: 88 },
          }),
        ]}
        guests={[]}
        emptyIcon={<span />}
        emptyTitle="No Proxmox VE nodes"
        emptyDescription="No nodes"
      />
    ));
    expect(
      Array.from(container.querySelectorAll('[data-testid="stacked-disk-bar"]'), (el) =>
        el.getAttribute('data-critical'),
      ),
    ).toEqual(['95', '85', '96', '80']);
  });

  it('passes alert-backed temperature thresholds into the node temperature gauge', () => {
    render(() => (
      <ProxmoxNodesTable
        nodes={[makeNodeResource({ temperature: 76 })]}
        guests={[]}
        emptyIcon={<span />}
        emptyTitle="No Proxmox VE nodes"
        emptyDescription="No nodes"
      />
    ));

    expect(getMetricThresholdsMock).toHaveBeenCalledWith(
      'node',
      'temperature',
      expect.arrayContaining(['agent:pve-node-1']),
    );
    expect(temperatureGaugeMock).toHaveBeenCalledWith(
      expect.objectContaining({
        value: 76,
        thresholds: { warning: 80, critical: 85 },
      }),
    );
  });

  it('resolves node CPU temperature thresholds from node IDs without linked Machine aliases', () => {
    render(() => (
      <ProxmoxNodesTable
        nodes={[
          makeNodeResource({
            id: 'registry-pve-1',
            temperature: 84,
            proxmox: { sourceId: 'cluster-pve-1' },
            agent: { agentId: 'machine-1' },
          }),
        ]}
        guests={[]}
        emptyIcon={<span />}
        emptyTitle="No Proxmox VE nodes"
        emptyDescription="No nodes"
      />
    ));

    expect(getMetricThresholdsMock).toHaveBeenCalledWith('node', 'temperature', [
      'cluster-pve-1',
      'registry-pve-1',
    ]);
  });

  it('keeps an open temperature alert visible on a reading that dipped under its trigger', () => {
    // minipc on 2026-10-06: the row warned "80.0°C" while the cell read a green 72°C.
    activeAlertsMock.value = {
      'cpu-alert': {
        id: 'cpu-alert',
        resourceId: 'agent:pve-node-1',
        type: 'cpu',
        level: 'critical',
        message: 'Node cpu at 97.0%',
        value: 97,
        acknowledged: false,
      },
      'temperature-alert': {
        id: 'temperature-alert',
        resourceId: 'agent:pve-node-1',
        type: 'temperature',
        level: 'warning',
        message: 'Node temperature at 80.0°C',
        value: 80,
        acknowledged: false,
        metricStatus: {
          phase: 'recovering',
          value: 72,
          unit: '°C',
          observedAt: new Date().toISOString(),
          trigger: 80,
          recovery: 75,
          recoveryDelaySeconds: 300,
        },
      },
    };

    render(() => (
      <ProxmoxNodesTable
        nodes={[makeNodeResource({ temperature: 72 })]}
        guests={[]}
        emptyIcon={<span />}
        emptyTitle="No Proxmox VE nodes"
        emptyDescription="No nodes"
      />
    ));

    // The node's own temperature alert sets the tone; its CPU alert does not.
    expect(temperatureGaugeMock).toHaveBeenLastCalledWith(
      expect.objectContaining({
        value: 72,
        alertSeverity: 'warning',
        title: 'Temperature 72°C now, recovering. Clears after 5 minutes at 75°C or lower.',
      }),
    );
  });

  it('leaves the temperature tone to the reading once the alert is acknowledged', () => {
    activeAlertsMock.value = {
      'temperature-alert': {
        id: 'temperature-alert',
        resourceId: 'agent:pve-node-1',
        type: 'temperature',
        level: 'warning',
        message: 'Node temperature at 80.0°C',
        value: 80,
        acknowledged: true,
      },
    };

    render(() => (
      <ProxmoxNodesTable
        nodes={[makeNodeResource({ temperature: 72 })]}
        guests={[]}
        emptyIcon={<span />}
        emptyTitle="No Proxmox VE nodes"
        emptyDescription="No nodes"
      />
    ));

    expect(temperatureGaugeMock).toHaveBeenLastCalledWith(
      expect.objectContaining({ alertSeverity: null, title: 'Node temperature at 80.0°C' }),
    );
  });

  it('keeps the Proxmox cache-inclusive memory comparison label on node rows', async () => {
    const { container } = render(() => (
      <ProxmoxNodesTable
        nodes={[
          makeNodeResource({
            memory: {
              total: 8_000,
              used: 3_200,
              free: 3_800,
              current: 40,
            },
            proxmox: { nodeName: 'pve-node-1', memoryCache: 1_000 },
          }),
        ]}
        guests={[]}
        metricHoverMode={() => 'details'}
        emptyIcon={<span />}
        emptyTitle="No Proxmox VE nodes"
        emptyDescription="No nodes"
      />
    ));

    await fireEvent.mouseEnter(container.querySelector<HTMLElement>('.metric-text')!);
    expect(screen.getByText('Shown in Proxmox').nextElementSibling).toHaveTextContent('53%');
  });

  it('restores the v5 row signals: alert accent, pending updates badge, full uptime, offline dimming', () => {
    activeAlertsMock.value = {
      'alert-1': {
        id: 'alert-1',
        resourceId: 'agent:pve-node-1',
        level: 'critical',
        type: 'cpu',
        message: 'CPU at 97%',
        acknowledged: false,
      },
    };

    render(() => (
      <ProxmoxNodesTable
        nodes={[
          makeNodeResource({
            uptime: 187_200, // 2d 4h
            proxmox: {
              clusterName: 'homelab',
              nodeName: 'pve-node-1',
              pendingUpdates: 12,
            } as Resource['proxmox'],
          }),
          makeNodeResource({
            id: 'agent:pve-node-2',
            name: 'pve-node-2',
            displayName: 'pve-node-2',
            status: 'offline',
            proxmox: { clusterName: 'homelab', nodeName: 'pve-node-2' },
          }),
        ]}
        guests={[]}
        emptyIcon={<span />}
        emptyTitle="No Proxmox VE nodes"
        emptyDescription="No nodes"
      />
    ));

    const alertedRow = screen.getByText('pve-node-1').closest('tr');
    expect(alertedRow).toHaveAttribute('data-workload-alert-accent', 'critical');
    expect(screen.getByTitle('12 pending apt updates')).toHaveTextContent('12 updates');
    expect(screen.getByText('2d 4h')).toBeInTheDocument();

    const offlineRow = screen.getByText('pve-node-2').closest('tr');
    expect(offlineRow?.className).toContain('last-known-reading');
    expect(offlineRow).not.toHaveAttribute('data-workload-alert-accent');
    expect(offlineRow).toHaveTextContent('Offline');
  });

  it("accents a node row for its own disks' alerts, not for its guests' alerts", () => {
    const nodeAlert = (id: string, resourceId: string) => ({
      id,
      resourceId,
      node: 'pve-node-1',
      level: 'critical',
      type: 'disk-health',
      message: 'Disk health check failed: FAILED',
      acknowledged: false,
    });
    const renderNode = () =>
      render(() => (
        <ProxmoxNodesTable
          nodes={[
            makeNodeResource({
              proxmox: { clusterName: 'homelab', instance: 'homelab', nodeName: 'pve-node-1' },
            }),
          ]}
          guests={[]}
          emptyIcon={<span />}
          emptyTitle="No Proxmox VE nodes"
          emptyDescription="No nodes"
        />
      ));

    // A guest on the node shares its node name; its row carries that alert.
    activeAlertsMock.value = { guest: nodeAlert('guest', 'homelab:pve-node-1:101') };
    renderNode();
    expect(screen.getByText('pve-node-1').closest('tr')).not.toHaveAttribute(
      'data-workload-alert-accent',
    );
    cleanup();

    activeAlertsMock.value = { disk: nodeAlert('disk', 'homelab:pve-node-1:disk:/dev/sda') };
    renderNode();
    expect(screen.getByText('pve-node-1').closest('tr')).toHaveAttribute(
      'data-workload-alert-accent',
      'critical',
    );
    // The row stays one line, so the status dot says why it is marked.
    expect(
      screen.getByRole('img', { name: 'Critical · Disk health check failed: FAILED' }),
    ).toBeInTheDocument();
    cleanup();

    // Its own storage lives on the Storage tab; the row is the Overview's only sign of it.
    activeAlertsMock.value = {
      storage: {
        ...nodeAlert('storage', 'homelab-pve-node-1-local-zfs'),
        type: 'usage',
        instance: 'homelab',
        metadata: { resourceType: 'storage' },
      },
    };
    renderNode();
    expect(screen.getByText('pve-node-1').closest('tr')).toHaveAttribute(
      'data-workload-alert-accent',
      'critical',
    );
  });

  it("lists only its own guests' alerts when another installation reuses the node name", async () => {
    const guestAlert = (id: string, instance: string) => ({
      id,
      resourceId: `${instance}:pmx1:100`,
      node: 'pmx1',
      instance,
      level: 'critical',
      type: 'memory',
      acknowledged: false,
    });
    activeAlertsMock.value = {
      home: guestAlert('home', 'home'),
      hetzner: guestAlert('hetzner', 'hetzner'),
    };

    render(() => (
      <ProxmoxNodesTable
        nodes={[
          makeNodeResource({
            id: 'node-home',
            name: 'pmx1',
            displayName: 'pmx1',
            proxmox: { clusterName: 'Home', instance: 'home', nodeName: 'pmx1' },
          }),
          // Named in Pulse; its alerts still carry the provider's node name.
          makeNodeResource({
            id: 'node-hetzner',
            name: 'Hetzner pmx1',
            displayName: 'Hetzner pmx1',
            proxmox: { instance: 'hetzner', nodeName: 'pmx1' },
          }),
        ]}
        guests={[]}
        emptyIcon={<span />}
        emptyTitle="No Proxmox VE nodes"
        emptyDescription="No nodes"
      />
    ));

    const drawerAlertIds = () =>
      (nodeDrawerMock.mock.lastCall?.[0] as { alerts: { id: string }[] }).alerts.map(
        (alert) => alert.id,
      );

    await fireEvent.click(screen.getByRole('button', { name: 'Expand details for pmx1' }));
    expect(drawerAlertIds()).toEqual(['home']);

    await fireEvent.click(screen.getByRole('button', { name: 'Expand details for Hetzner pmx1' }));
    expect(drawerAlertIds()).toEqual(['hetzner']);
  });

  it('does not present a retained stale update count as current in the node row', () => {
    render(() => (
      <ProxmoxNodesTable
        nodes={[
          makeNodeResource({
            proxmox: {
              clusterName: 'homelab',
              nodeName: 'pve-node-1',
              pendingUpdates: 12,
              pendingUpdatesStatus: 'stale',
              pendingUpdatesReason: 'source_unavailable',
            },
          }),
        ]}
        guests={[]}
        emptyIcon={<span />}
        emptyTitle="No Proxmox VE nodes"
        emptyDescription="No nodes"
      />
    ));

    expect(screen.queryByTitle('12 pending apt updates')).not.toBeInTheDocument();
  });

  it('does not show a node without a CPU reading as idle', () => {
    render(() => (
      <ProxmoxNodesTable
        nodes={[makeNodeResource({ cpu: undefined })]}
        guests={[]}
        metricDisplayMode={() => 'sparklines'}
        emptyIcon={<span />}
        emptyTitle="No Proxmox VE nodes"
        emptyDescription="No nodes"
      />
    ));

    const titles = screen
      .getAllByTestId('metric-mini-sparkline')
      .map((element) => element.getAttribute('data-title'));
    expect(titles).toContain('pve-node-1 memory history');
    expect(titles).not.toContain('pve-node-1 CPU history');
  });

  it('marks an online node with a degraded Proxmox connection as a warning', () => {
    render(() => (
      <ProxmoxNodesTable
        nodes={[
          makeNodeResource({
            status: 'online',
            uptime: 187_200,
            temperature: 76,
            proxmox: {
              clusterName: 'homelab',
              nodeName: 'pve-node-1',
              connectionHealth: 'degraded',
            },
          }),
        ]}
        guests={[]}
        metricDisplayMode={() => 'sparklines'}
        emptyIcon={<span />}
        emptyTitle="No Proxmox VE nodes"
        emptyDescription="No nodes"
      />
    ));

    const row = screen.getByText('pve-node-1').closest('tr');
    expect(screen.getByText('Stale · Degraded')).toBeVisible();
    expect(screen.getByTitle('Stale · Degraded')).toHaveClass('bg-amber-500');
    expect(screen.queryByRole('img', { name: 'Online' })).not.toBeInTheDocument();
    expect(row).toHaveTextContent('—');
    expect(row?.className).toContain('last-known-reading');
    expect(screen.queryByTestId('metric-mini-sparkline')).not.toBeInTheDocument();
    expect(screen.queryByTestId('temperature-gauge')).not.toBeInTheDocument();
  });

  it('reads node history only, and only while Trends is on', () => {
    const [mode, setMode] = createSignal<'bars' | 'sparklines'>('bars');
    render(() => (
      <ProxmoxNodesTable
        nodes={[makeNodeResource()]}
        guests={[]}
        metricDisplayMode={mode}
        emptyIcon={<span />}
        emptyTitle="No Proxmox VE nodes"
        emptyDescription="No nodes"
      />
    ));

    expect(metricHistoryMock).toHaveBeenCalledTimes(1);
    const options = metricHistoryMock.mock.calls[0][0] as {
      enabled: () => boolean;
      selectedNode?: unknown;
      series: string;
    };
    // Guest history belongs to the workloads table below; a second guest
    // reader here would poll the workloads route for rows it never draws.
    expect(options.series).toBe('nodes');
    expect(options.selectedNode).toBeUndefined();
    expect(options.enabled()).toBe(false);
    setMode('sparklines');
    expect(options.enabled()).toBe(true);
  });

  it('previews node history, temperature included, on row hover in History hover mode', () => {
    const [hoverMode, setHoverMode] = createSignal<'details' | 'history'>('history');
    nodeMetricSeriesMock.mockImplementation((_node: unknown, metric: string) => [
      {
        id: metric,
        label: metric,
        color: '#000',
        points: [
          { timestamp: 1, value: 60 },
          { timestamp: 2, value: 70 },
        ],
      },
    ]);
    const { container } = render(() => (
      <ProxmoxNodesTable
        nodes={[makeNodeResource({ temperature: 76 })]}
        guests={[]}
        metricDisplayMode={() => 'bars'}
        metricHoverMode={hoverMode}
        emptyIcon={<span />}
        emptyTitle="No Proxmox VE nodes"
        emptyDescription="No nodes"
      />
    ));
    const options = metricHistoryMock.mock.calls[0][0] as { enabled: () => boolean };
    const row = container.querySelector('[data-proxmox-host-row]') as HTMLElement;

    const disk = screen.getByTestId('stacked-disk-bar');
    const cpu = screen.getByTestId('responsive-metric-cell');

    // No history is read until someone hovers a row.
    expect(options.enabled()).toBe(false);
    expect(screen.queryByTestId('metric-mini-sparkline')).not.toBeInTheDocument();

    fireEvent.pointerEnter(row, { pointerType: 'mouse' });
    expect(options.enabled()).toBe(true);
    expect(row).toHaveAttribute('data-history-lens-active', 'true');
    for (const bar of [cpu, disk]) {
      expect(bar).toBeInTheDocument();
      expect(bar.parentElement).toHaveClass('invisible');
      expect(bar.parentElement?.inert).toBe(true);
    }
    expect(
      screen.getAllByTestId('metric-mini-sparkline').map((el) => el.getAttribute('data-title')),
    ).toEqual([
      'pve-node-1 CPU history',
      'pve-node-1 memory history',
      'pve-node-1 disk history',
      'pve-node-1 temperature history',
    ]);
    // Without a unit the chart scales and labels a percentage as a bare number.
    expect(
      screen.getAllByTestId('metric-mini-sparkline').map((el) => el.getAttribute('data-unit')),
    ).toEqual(['%', '%', '%', '°C']);
    expect(screen.queryByTestId('temperature-gauge')).not.toBeInTheDocument();

    fireEvent.pointerLeave(row, { pointerType: 'mouse' });
    expect(screen.queryByTestId('metric-mini-sparkline')).not.toBeInTheDocument();
    expect(screen.getByTestId('temperature-gauge')).toBeInTheDocument();
    expect(screen.getByTestId('stacked-disk-bar')).toBe(disk);
    expect(screen.getByTestId('responsive-metric-cell')).toBe(cpu);
    for (const bar of [cpu, disk]) {
      expect(bar.parentElement).not.toHaveClass('invisible');
      expect(bar.parentElement?.inert).toBe(false);
    }

    setHoverMode('details');
    fireEvent.pointerEnter(row, { pointerType: 'mouse' });
    expect(screen.queryByTestId('metric-mini-sparkline')).not.toBeInTheDocument();
    expect(options.enabled()).toBe(false);
  });

  it('keeps the threshold tone on the temperature value beside its sparkline', () => {
    nodeMetricSeriesMock.mockImplementation((_node: unknown, metric: string) => [
      {
        id: metric,
        label: metric,
        color: '#000',
        points: [
          { timestamp: 1, value: 60 },
          { timestamp: 2, value: 90 },
        ],
      },
    ]);
    const { container } = render(() => (
      <ProxmoxNodesTable
        nodes={[makeNodeResource({ temperature: 90 })]}
        guests={[]}
        metricDisplayMode={() => 'sparklines'}
        emptyIcon={<span />}
        emptyTitle="No Proxmox VE nodes"
        emptyDescription="No nodes"
      />
    ));

    const value = container.querySelector('[data-temperature-sparkline-value]');
    expect(value).not.toBeNull();
    expect(value?.className).toBe(
      getTemperatureTextClass(90, { warning: 80, critical: 85 }, 'temperature', null),
    );
    expect(value?.className).not.toBe(
      getTemperatureTextClass(40, { warning: 80, critical: 85 }, 'temperature', null),
    );
  });

  it('updates every availability signal when a live row becomes offline', () => {
    const [state, setState] = createStore({
      nodes: [makeNodeResource({ uptime: 187_200, temperature: 76 })],
    });

    render(() => (
      <ProxmoxNodesTable
        nodes={state.nodes}
        guests={[]}
        emptyIcon={<span />}
        emptyTitle="No Proxmox VE nodes"
        emptyDescription="No nodes"
      />
    ));

    const row = screen.getByText('pve-node-1').closest('tr');
    expect(row).toHaveTextContent('2d 4h');
    expect(screen.getByTestId('temperature-gauge')).toBeInTheDocument();

    setState('nodes', 0, 'status', 'offline');
    setState('nodes', 0, 'proxmox', 'connectionHealth', 'error');

    expect(row).toHaveTextContent('Offline');
    expect(row?.querySelector('.bg-red-500')).toBeInTheDocument();
    expect(row).toHaveTextContent('—');
    expect(row).not.toHaveTextContent('2d 4h');
    expect(row?.className).toContain('last-known-reading');
    expect(screen.queryByTestId('temperature-gauge')).not.toBeInTheDocument();
  });

  it('shows a Proxmox API error without saying that the node is offline', () => {
    render(() => (
      <ProxmoxNodesTable
        nodes={[
          makeNodeResource({
            status: 'online',
            uptime: 187_200,
            proxmox: {
              clusterName: 'homelab',
              nodeName: 'pve-node-1',
              connectionHealth: 'error',
            },
          }),
        ]}
        guests={[]}
        emptyIcon={<span />}
        emptyTitle="No Proxmox VE nodes"
        emptyDescription="No nodes"
      />
    ));

    const row = screen.getByText('pve-node-1').closest('tr');
    expect(screen.getByText('Stale · API error')).toBeVisible();
    expect(screen.getByTitle('Stale · API error')).toHaveClass('bg-amber-500');
    expect(row).not.toHaveTextContent('Offline');
    expect(row).toHaveTextContent('—');
  });

  it('names a silent VE poll without hiding a linked agent’s readings, then clears on recovery', async () => {
    const [state, setState] = createStore({
      nodes: [
        makeNodeResource({
          uptime: 187_200,
          sourceStatus: { proxmox: { status: 'online' }, agent: { status: 'online' } },
        }),
      ],
    });
    render(() => (
      <ProxmoxNodesTable
        nodes={state.nodes}
        guests={[]}
        emptyIcon={<span />}
        emptyTitle="No Proxmox VE nodes"
        emptyDescription="No nodes"
      />
    ));
    await fireEvent.click(screen.getByRole('button', { name: 'Expand details for pve-node-1' }));
    const drawer = nodeDrawerMock.mock.calls[0][0];
    const row = screen.getAllByText('pve-node-1')[0].closest('tr');
    setState('nodes', 0, 'sourceStatus', 'proxmox', 'status', 'stale');
    expect(screen.getByText('VE stale')).toBeVisible();
    expect(row).toHaveTextContent('2d 4h');
    expect(drawer.readingState).toMatchObject({ variant: 'warning', lastKnown: false });
    setState('nodes', 0, 'sourceStatus', 'proxmox', 'status', 'error');
    expect(screen.getByText('API error')).toBeVisible();
    expect(row).toHaveTextContent('2d 4h');
    setState('nodes', 0, 'sourceStatus', 'proxmox', 'status', 'online');
    setState('nodes', 0, 'sourceStatus', 'agent', 'status', 'stale');
    expect(drawer.readingState).toMatchObject({ variant: 'success', label: 'Online' });
    expect(screen.getByRole('img', { name: 'Online' })).toBeVisible();
  });

  it('uses stale Proxmox evidence on a degraded row without showing its old readings', () => {
    const [state, setState] = createStore({
      nodes: [
        makeNodeResource({
          uptime: 187_200,
          sourceType: 'api',
          proxmox: { nodeName: 'pve-node-1', connectionHealth: 'healthy' },
          sourceStatus: {
            proxmox: { status: 'online' },
          },
        }),
      ],
    });
    render(() => (
      <ProxmoxNodesTable
        nodes={state.nodes}
        guests={[]}
        emptyIcon={<span />}
        emptyTitle="No Proxmox VE nodes"
        emptyDescription="No nodes"
      />
    ));
    const row = screen.getByText('pve-node-1').closest('tr');
    expect(screen.getByRole('img', { name: 'Online' })).toHaveClass('bg-emerald-500');

    setState('nodes', 0, 'status', 'degraded');
    expect(screen.getByText('Degraded')).toBeVisible();
    // Something is wrong with the node, but it still reports.
    expect(row).toHaveTextContent('2d 4h');
    expect(row?.className).not.toContain('last-known-reading');

    setState('nodes', 0, 'sourceStatus', 'proxmox', 'status', 'stale');
    expect(screen.getByText('Stale')).toBeVisible();
    expect(screen.queryByText('Degraded')).not.toBeInTheDocument();
    expect(row?.querySelector('.bg-amber-500')).toBeInTheDocument();
    expect(screen.queryByRole('img', { name: 'Online' })).not.toBeInTheDocument();
    expect(row).not.toHaveTextContent('2d 4h');
    expect(row?.className).toContain('last-known-reading');

    setState('nodes', 0, 'sourceStatus', 'proxmox', 'status', 'online');
    setState('nodes', 0, 'status', 'online');
    expect(screen.queryByText('Stale')).not.toBeInTheDocument();
    expect(screen.getByRole('img', { name: 'Online' })).toBeInTheDocument();
    expect(row).toHaveTextContent('2d 4h');
  });

  it('keeps live agent readings on a warning node while Proxmox is silent', () => {
    render(() => (
      <ProxmoxNodesTable
        nodes={[
          makeNodeResource({
            status: 'warning',
            uptime: 187_200,
            sourceStatus: { proxmox: { status: 'stale' }, agent: { status: 'online' } },
          }),
        ]}
        guests={[]}
        emptyIcon={<span />}
        emptyTitle=""
        emptyDescription=""
      />
    ));
    expect(screen.getByText('VE stale')).toBeVisible();
    expect(screen.getByText('pve-node-1').closest('tr')).toHaveTextContent('2d 4h');
  });

  it('counts a guest only for its listed parent even without a connection name', () => {
    const nodes = ['east', 'west'].map((id) =>
      makeNodeResource({ id, clusterId: 'production', proxmox: { instance: id, nodeName: 'pve' } }),
    );
    const vm = makeNodeResource({
      id: 'billing',
      type: 'vm',
      parentId: 'west',
      clusterId: 'production',
      proxmox: { nodeName: 'pve', vmid: 100 },
    });
    render(() => (
      <ProxmoxNodesTable
        nodes={nodes}
        guests={[vm]}
        emptyIcon={<span />}
        emptyTitle=""
        emptyDescription=""
      />
    ));
    expect(
      Array.from(document.querySelectorAll('[data-proxmox-vm-count]'), (el) => el.textContent),
    ).toEqual(['0', '1']);
  });

  // A real server sends the node name as platformId for both sites (#891).
  it.each([
    ['connection names', 'site-a', 'site-b'],
    ['the shared node name', 'pve-1', 'pve-1'],
  ])('counts same-named-node guests by provider when platformId holds %s', (_, siteA, siteB) => {
    render(() => (
      <ProxmoxNodesTable
        nodes={[
          makeNodeResource({
            id: 'site-a-node',
            platformId: siteA,
            proxmox: {
              instance: 'site-a',
              clusterName: 'production',
              nodeName: 'pve-1',
            },
          }),
          makeNodeResource({
            id: 'site-b-node',
            platformId: siteB,
            proxmox: {
              instance: 'site-b',
              clusterName: 'production',
              nodeName: 'pve-1',
            },
          }),
        ]}
        guests={[
          {
            id: 'site-b-vm',
            type: 'vm',
            name: 'site-b-vm',
            displayName: 'site-b-vm',
            platformId: siteB,
            platformType: 'proxmox-pve',
            sourceType: 'api',
            status: 'running',
            lastSeen: 1_700_000_000_000,
            proxmox: { instance: 'site-b', nodeName: 'pve-1', vmid: 101 },
          },
        ]}
        emptyIcon={<span />}
        emptyTitle="No Proxmox VE nodes"
        emptyDescription="No nodes"
      />
    ));

    const siteARow = document.querySelector('[data-proxmox-host-row="site-a-node"]');
    const siteBRow = document.querySelector('[data-proxmox-host-row="site-b-node"]');
    expect(siteARow?.querySelector('[data-proxmox-vm-count]')).toHaveTextContent('0');
    expect(siteBRow?.querySelector('[data-proxmox-vm-count]')).toHaveTextContent('1');
  });

  it('sorts rows from the column headers with metric columns defaulting to descending', async () => {
    render(() => (
      <ProxmoxNodesTable
        nodes={[
          makeNodeResource({ cpu: { current: 10 } }),
          makeNodeResource({
            id: 'agent:pve-node-2',
            name: 'pve-node-2',
            displayName: 'pve-node-2',
            cpu: { current: 80 },
            proxmox: { clusterName: 'homelab', nodeName: 'pve-node-2' },
          }),
        ]}
        guests={[]}
        emptyIcon={<span />}
        emptyTitle="No Proxmox VE nodes"
        emptyDescription="No nodes"
      />
    ));

    const rowNames = () =>
      screen
        .getAllByText(/pve-node-\d/)
        .map((el) => el.textContent)
        .filter((text) => text === 'pve-node-1' || text === 'pve-node-2');

    expect(rowNames()).toEqual(['pve-node-1', 'pve-node-2']);

    const cpuHeader = screen.getByText('CPU');
    await fireEvent.click(cpuHeader);
    expect(cpuHeader.closest('th')).toHaveAttribute('aria-sort', 'descending');
    expect(rowNames()).toEqual(['pve-node-2', 'pve-node-1']);

    await fireEvent.click(cpuHeader);
    expect(cpuHeader.closest('th')).toHaveAttribute('aria-sort', 'ascending');
    expect(rowNames()).toEqual(['pve-node-1', 'pve-node-2']);

    // Third click returns to the default (unsorted) order.
    await fireEvent.click(cpuHeader);
    expect(cpuHeader.closest('th')).not.toHaveAttribute('aria-sort');
    expect(rowNames()).toEqual(['pve-node-1', 'pve-node-2']);
  });

  it('selects guests from the row and reserves the chevron for node details', async () => {
    const onShowGuests = vi.fn();
    render(() => (
      <ProxmoxNodesTable
        nodes={[makeNodeResource()]}
        guests={[]}
        onShowGuests={onShowGuests}
        emptyIcon={<span />}
        emptyTitle="No Proxmox VE nodes"
        emptyDescription="No nodes"
      />
    ));

    const row = screen.getByText('pve-node-1').closest('tr');
    expect(row).toBeTruthy();
    expect(row).not.toHaveAttribute('aria-expanded');
    expect(row?.querySelector('[data-row-action="true"]')).toHaveAttribute(
      'aria-expanded',
      'false',
    );
    expect(screen.queryByTestId('node-drawer')).not.toBeInTheDocument();

    await fireEvent.click(row!);
    expect(onShowGuests).toHaveBeenCalledTimes(1);
    expect(screen.queryByTestId('node-drawer')).not.toBeInTheDocument();
    await fireEvent.click(screen.getByRole('button', { name: 'Expand details for pve-node-1' }));
    expect(onShowGuests).toHaveBeenCalledTimes(1);

    expect(row).not.toHaveAttribute('aria-expanded');
    expect(row?.querySelector('[data-row-action="true"]')).toHaveAttribute('aria-expanded', 'true');
    expect(screen.getByTestId('node-drawer')).toHaveTextContent('pve-node-1');
    expect(nodeDrawerMock).toHaveBeenCalledWith(
      expect.objectContaining({
        node: expect.objectContaining({ name: 'pve-node-1' }),
        temperatureThresholds: { warning: 80, critical: 85 },
        // The drawer header opens the same web interface as the row link.
        webInterfaceUrl: 'https://pve-node-1:8006',
      }),
    );
    // The standard detail-row marker the shared focus helpers look for.
    expect(
      screen.getByTestId('node-drawer').closest('[data-inline-detail-for="agent:pve-node-1"]'),
    ).not.toBeNull();

    await fireEvent.click(screen.getByRole('button', { name: 'Collapse details for pve-node-1' }));
    expect(onShowGuests).toHaveBeenCalledTimes(1);

    expect(row).not.toHaveAttribute('aria-expanded');
    expect(row?.querySelector('[data-row-action="true"]')).toHaveAttribute(
      'aria-expanded',
      'false',
    );
    expect(screen.queryByTestId('node-drawer')).not.toBeInTheDocument();
  });

  it('uses consistent aggregate horizontal disk bars for single-disk and multi-disk nodes and derives disk history percent from agent disks when top-level disk is absent', () => {
    const [mode, setMode] = createSignal<'bars' | 'sparklines'>('bars');
    const multiDiskNode = makeNodeResource({
      id: 'agent:analytics-a',
      name: 'Analytics A',
      disk: undefined,
      agent: {
        disks: [
          { device: 'rpool', mountpoint: '/', total: 1000, used: 200, free: 800 },
          { device: '/dev/sdb1', mountpoint: '/data', total: 1000, used: 600, free: 400 },
        ],
      },
    });
    const singleDiskNode = makeNodeResource({
      id: 'agent:analytics-b',
      name: 'Analytics B',
      disk: undefined,
      agent: {
        disks: [{ device: 'rpool', mountpoint: '/', total: 1000, used: 250, free: 750 }],
      },
    });

    const { container } = render(() => (
      <ProxmoxNodesTable
        nodes={[multiDiskNode, singleDiskNode]}
        guests={[]}
        layoutWidth={() => 1440}
        metricDisplayMode={mode}
        metricHoverMode={() => 'details'}
        emptyIcon={<span />}
        emptyTitle="No Proxmox VE nodes"
        emptyDescription="No nodes"
      />
    ));

    const bars = screen.getAllByTestId('stacked-disk-bar');
    expect(bars).toHaveLength(2);
    for (const bar of bars) {
      expect(bar).toHaveAttribute('data-mode', 'aggregate');
      expect(bar).toHaveAttribute('data-summary-strategy', 'total');
    }

    setMode('sparklines');
    expect(container.querySelector('[data-title="Analytics A disk history"]')).toHaveAttribute(
      'data-value-label',
      '40.0%',
    );
    expect(container.querySelector('[data-title="Analytics B disk history"]')).toHaveAttribute(
      'data-value-label',
      '25.0%',
    );
  });

  it('shows a Maintenance badge for Proxmox nodes in HA maintenance mode and passes haMaintenance to NodeDrawer', async () => {
    const baseNode = makeNodeResource({
      id: 'agent:pve-maint',
      name: 'pve-maint',
    });
    const maintenanceNode = {
      ...baseNode,
      proxmox: {
        ...baseNode.proxmox,
        haMaintenance: true,
        haState: 'maintenance',
      },
    };
    const normalNode = makeNodeResource({
      id: 'agent:pve-active',
      name: 'pve-active',
    });

    render(() => (
      <ProxmoxNodesTable
        nodes={[maintenanceNode, normalNode]}
        guests={[]}
        layoutWidth={() => 1440}
        metricDisplayMode={() => 'bars'}
        metricHoverMode={() => 'details'}
        emptyIcon={<span />}
        emptyTitle="No Proxmox VE nodes"
        emptyDescription="No nodes"
      />
    ));

    const badges = screen.getAllByTestId('proxmox-node-ha-maintenance-badge');
    expect(badges).toHaveLength(1);
    expect(badges[0]).toHaveTextContent('Maintenance');

    await fireEvent.click(screen.getByRole('button', { name: 'Expand details for pve-maint' }));
    expect(nodeDrawerMock).toHaveBeenCalledWith(
      expect.objectContaining({
        node: expect.objectContaining({
          id: 'agent:pve-maint',
          haMaintenance: true,
          haState: 'maintenance',
        }),
      }),
    );
  });
});
