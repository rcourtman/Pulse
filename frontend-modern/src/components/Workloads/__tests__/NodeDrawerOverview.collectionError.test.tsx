import { cleanup, render, screen } from '@solidjs/testing-library';
import { afterEach, describe, expect, it, vi } from 'vitest';

import { NodeDrawerOverview } from '@/components/Workloads/NodeDrawerOverview';
import type { Node } from '@/types/api';

vi.mock('../GuestDrawerHistory', () => ({
  GuestDrawerHistory: (props: {
    currentMetrics?: Record<string, number | undefined>;
    groups?: Array<{ id: string; fact?: string }>;
  }) => (
    <div
      data-testid="mock-node-history"
      data-has-live-metrics={String(Boolean(props.currentMetrics))}
      data-facts={(props.groups ?? []).map((group) => group.fact ?? '').join(' | ')}
    />
  ),
}));

const makeNode = (overrides: Partial<Node> = {}): Node =>
  ({
    id: 'homelab-pve1',
    name: 'pve1',
    instance: 'homelab',
    status: 'online',
    type: 'node',
    cpu: 0.42,
    memory: { total: 64 * 1024 ** 3, used: 32 * 1024 ** 3, free: 32 * 1024 ** 3, usage: 50 },
    disk: { total: 500 * 1024 ** 3, used: 125 * 1024 ** 3, free: 375 * 1024 ** 3, usage: 25 },
    uptime: 7200,
    loadAverage: [0.5, 0.4, 0.3],
    kernelVersion: '6.8.12',
    pveVersion: 'pve-manager/9.0.1',
    cpuInfo: { model: 'CPU', cores: 8, sockets: 1, mhz: '2400' },
    lastSeen: '2026-12-13T14:55:00Z',
    connectionHealth: 'online',
    ...overrides,
  }) as unknown as Node;

afterEach(() => {
  cleanup();
});

describe('NodeDrawerOverview collection-error reading withholding', () => {
  it.each(['error', 'failed', 'unauthorized'] as const)(
    'withholds live readings with collection-failed notice when connectionHealth is %s',
    async (connectionHealth) => {
      render(() => (
        <NodeDrawerOverview
          node={makeNode({ connectionHealth })}
          historyTarget={{ resourceType: 'node', resourceId: 'homelab-pve1' }}
        />
      ));

      const notice = screen.getByTestId('node-drawer-readings-withheld');
      expect(notice).toHaveTextContent(
        'Proxmox collection failed for this node. Showing its history only.',
      );

      const history = await screen.findByTestId('mock-node-history');
      expect(history).toHaveAttribute('data-has-live-metrics', 'false');
      expect(history.getAttribute('data-facts')).not.toContain(' / ');
    },
  );

  it('keeps quiet stale and offline notices distinct and leaves healthy nodes live', async () => {
    render(() => (
      <NodeDrawerOverview
        node={makeNode({ connectionHealth: 'stale' })}
        historyTarget={{ resourceType: 'node', resourceId: 'homelab-pve1' }}
      />
    ));
    expect(screen.getByTestId('node-drawer-readings-withheld')).toHaveTextContent(
      'Proxmox readings for this node are stale. Showing its history only.',
    );

    cleanup();
    render(() => (
      <NodeDrawerOverview
        node={makeNode({ status: 'offline', uptime: 0, connectionHealth: 'offline' })}
        historyTarget={{ resourceType: 'node', resourceId: 'homelab-pve1' }}
      />
    ));
    expect(screen.getByTestId('node-drawer-readings-withheld')).toHaveTextContent(
      'Node is offline. Showing its history only.',
    );

    cleanup();
    render(() => (
      <NodeDrawerOverview
        node={makeNode({ connectionHealth: 'online' })}
        historyTarget={{ resourceType: 'node', resourceId: 'homelab-pve1' }}
      />
    ));
    expect(screen.queryByTestId('node-drawer-readings-withheld')).toBeNull();
    const history = await screen.findByTestId('mock-node-history');
    expect(history).toHaveAttribute('data-has-live-metrics', 'true');
  });
});
