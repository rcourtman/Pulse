import { cleanup, render, screen, waitFor } from '@solidjs/testing-library';
import { createSignal } from 'solid-js';
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest';

import { NodeDrawerOverview } from '@/components/Workloads/NodeDrawerOverview';
import { resetCreateNonSuspendingQueryCacheForTest } from '@/hooks/createNonSuspendingQuery';
import type { Node } from '@/types/api';

const chartsApiMocks = vi.hoisted(() => ({
  getMetricsHistory: vi.fn(),
}));

vi.mock('@/api/charts', async (importOriginal) => {
  const actual = await importOriginal<typeof import('@/api/charts')>();
  return {
    ...actual,
    ChartsAPI: {
      ...actual.ChartsAPI,
      getMetricsHistory: chartsApiMocks.getMetricsHistory,
    },
  };
});

const GiB = 1024 ** 3;
const LIVE_HISTORY_REPLY = {
  resourceType: 'node',
  resourceId: 'pve-node-1',
  range: '1h',
  start: Date.parse('2026-12-14T17:00:00Z'),
  end: Date.parse('2026-12-14T18:00:00Z'),
  source: 'live' as const,
  metrics: {
    cpu: [{ timestamp: Date.parse('2026-12-14T17:59:00Z'), value: 42.5 }],
    memory: [{ timestamp: Date.parse('2026-12-14T17:59:00Z'), value: 28.75 }],
    disk: [{ timestamp: Date.parse('2026-12-14T17:59:00Z'), value: 22.6 }],
  },
};

const makeNode = (overrides: Partial<Node> = {}): Node => ({
  id: 'pve-node-1',
  name: 'pve-node-1',
  instance: 'prod',
  host: 'https://pve-node-1.local:8006',
  type: 'node',
  status: 'online',
  connectionHealth: 'online',
  cpu: 42.5,
  memory: { total: 64 * GiB, used: 18.4 * GiB, free: 45.6 * GiB, usage: 28.75 },
  disk: { total: 200 * GiB, used: 45.2 * GiB, free: 154.8 * GiB, usage: 22.6 },
  uptime: 86400,
  loadAverage: [0.6, 0.5, 0.4],
  kernelVersion: '6.8.12-4-pve',
  pveVersion: 'pve-manager/8.3.2',
  cpuInfo: { model: 'EPYC', cores: 16, sockets: 1, mhz: '3000' },
  cpuTemperature: 54,
  lastSeen: '2026-12-14T17:38:00Z',
  isClusterMember: true,
  clusterName: 'prod',
  linkedAgentId: '',
  ...overrides,
});

beforeEach(() => {
  vi.clearAllMocks();
  resetCreateNonSuspendingQueryCacheForTest();
  chartsApiMocks.getMetricsHistory.mockResolvedValue(LIVE_HISTORY_REPLY);
});

afterEach(() => {
  cleanup();
  resetCreateNonSuspendingQueryCacheForTest();
});

describe('NodeDrawerOverview collection-failure and stale live-reading withholding', () => {
  it.each([
    {
      connectionHealth: 'failed',
      heading: 'Collection error',
      detail: 'Proxmox collection error for this node. Showing its history only.',
    },
    {
      connectionHealth: 'error',
      heading: 'Collection error',
      detail: 'Proxmox collection error for this node. Showing its history only.',
    },
    {
      connectionHealth: 'unauthorized',
      heading: 'Collection error',
      detail: 'Proxmox authentication failed for this node. Showing its history only.',
    },
    {
      connectionHealth: 'stale',
      heading: 'Readings are stale',
      detail: 'Proxmox readings for this node are stale. Showing its history only.',
    },
    {
      connectionHealth: 'degraded',
      heading: 'Readings are stale',
      detail: 'Proxmox readings for this node are stale. Showing its history only.',
    },
  ])(
    'withholds live readings, withdraws live-sourced history snapshots, and keeps capacity-only facts for connectionHealth="$connectionHealth"',
    async ({ connectionHealth, heading, detail }) => {
      const [node, setNode] = createSignal(makeNode({ connectionHealth }));
      render(() => (
        <NodeDrawerOverview
          node={node()}
          historyTarget={{ resourceType: 'node', resourceId: 'pve-node-1' }}
          currentMetrics={{ temperature: 54 }}
        />
      ));

      const notice = screen.getByTestId('node-drawer-readings-withheld');
      expect(notice).toHaveAttribute('role', 'status');
      expect(notice).toHaveTextContent(heading);
      expect(notice).toHaveTextContent(detail);

      const facts = screen.getByTestId('node-drawer-facts');
      expect(facts).toHaveTextContent('64.0 GB RAM');
      expect(facts).not.toHaveTextContent('of 64.0 GB RAM');
      expect(facts).toHaveTextContent('200 GB root disk');
      expect(facts).not.toHaveTextContent('of 200 GB root disk');

      await waitFor(() => expect(chartsApiMocks.getMetricsHistory).toHaveBeenCalled());
      await screen.findAllByText('No stored history in this range');
      expect(document.querySelector('[data-history-current]')).toBeNull();

      // Recovery restores live readings and usage facts reactively.
      setNode(makeNode({ connectionHealth: 'online' }));
      expect(screen.queryByTestId('node-drawer-readings-withheld')).not.toBeInTheDocument();
      expect(facts).toHaveTextContent('18.4 GB of 64.0 GB RAM');
      expect(facts).toHaveTextContent('45.2 GB of 200 GB root disk');
    },
  );

  it('withdraws live-sourced history snapshots on offline nodes and renders withheld notices even without a history target', async () => {
    const view = render(() => (
      <NodeDrawerOverview
        node={makeNode({ status: 'offline', connectionHealth: 'offline' })}
        historyTarget={{ resourceType: 'node', resourceId: 'pve-node-1' }}
      />
    ));

    expect(screen.getByTestId('node-drawer-readings-withheld')).toHaveTextContent(
      'Node is offline. Showing its history only.',
    );
    await waitFor(() => expect(chartsApiMocks.getMetricsHistory).toHaveBeenCalled());
    await screen.findAllByText('No stored history in this range');
    expect(document.querySelector('[data-history-current]')).toBeNull();
    view.unmount();

    render(() => (
      <NodeDrawerOverview
        node={makeNode({ connectionHealth: 'failed' })}
        historyTarget={null}
      />
    ));
    expect(screen.getByTestId('node-drawer-readings-withheld')).toHaveTextContent(
      'Proxmox collection error for this node. Showing its history only.',
    );
  });
});
