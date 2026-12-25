import { createSignal } from 'solid-js';
import { render, screen } from '@solidjs/testing-library';
import { describe, expect, it } from 'vitest';

import { NodeGroupHeader } from '@/components/shared/NodeGroupHeader';
import type { Node } from '@/types/api';

const makeNode = (overrides: Partial<Node> = {}): Node => ({
  id: 'cluster-a-pve1',
  name: 'pve1',
  displayName: 'pve1',
  instance: 'cluster-a',
  host: 'https://pve1:8006',
  status: 'online',
  type: 'pve',
  cpu: 0,
  memory: { total: 1, used: 0, free: 1, usage: 0 },
  disk: { total: 1, used: 0, free: 1, usage: 0 },
  uptime: 7200,
  loadAverage: [0, 0, 0],
  kernelVersion: '6.8.0',
  pveVersion: 'pve-manager/9.1.9/test',
  cpuInfo: { model: 'test', cores: 1, sockets: 1, mhz: '1' },
  temperature: {
    available: true,
    cpuPackage: 62,
    lastUpdate: '2026-01-01T00:00:00Z',
  },
  lastSeen: '2026-01-01T00:00:00Z',
  connectionHealth: 'online',
  isClusterMember: true,
  clusterName: 'homelab',
  ...overrides,
});

describe('NodeGroupHeader', () => {
  it('renders node identity in the grouped workload header', () => {
    render(() => <NodeGroupHeader node={makeNode()} />);

    expect(screen.getByText('pve1')).toBeInTheDocument();
    expect(screen.getByText('homelab')).toBeInTheDocument();

    const link = screen.getByRole('link', { name: 'Open web interface for pve1' });
    expect(link).toHaveAttribute('href', 'https://pve1:8006');
    expect(link).toHaveAttribute('target', '_blank');
    expect(link).toHaveAttribute('rel', 'noopener noreferrer');
  });

  it('shows the whole name on a phone and drops the agent badge there', () => {
    render(() => <NodeGroupHeader node={makeNode({ linkedAgentId: 'agent-1' })} />);

    expect(screen.getByText('Agent')).toHaveClass('max-sm:hidden');
    expect(screen.getByText('pve1')).toHaveClass('max-sm:[overflow-wrap:anywhere]');
  });

  it('spans the table in one cell and leaves host stats to the platform host table', () => {
    const { container } = render(() => (
      <table>
        <tbody>
          <NodeGroupHeader node={makeNode()} renderAs="tr" colspan={9} />
        </tbody>
      </table>
    ));

    const cells = container.querySelectorAll('tr > td');
    expect(cells).toHaveLength(1);
    expect(cells[0]).toHaveAttribute('colspan', '9');
    expect(cells[0]).toHaveTextContent('pve1');
    expect(screen.queryByText('PVE 9.1.9')).not.toBeInTheDocument();
    expect(screen.queryByText(/°[CF]/)).not.toBeInTheDocument();
    expect(screen.queryByText('2h')).not.toBeInTheDocument();
  });

  it('keeps identity and stale warnings readable through lost and recovered telemetry', () => {
    const [health, setHealth] = createSignal('stale');
    const { container } = render(() => (
      <NodeGroupHeader
        node={makeNode({
          status: health() === 'online' ? 'online' : 'degraded',
          connectionHealth: health(),
          linkedAgentId: 'agent-pve1',
        })}
      />
    ));

    for (const value of ['stale', 'error', 'failed', 'unauthorized', 'offline', 'online']) {
      setHealth(value);
      expect(
        screen.getByRole('img', { name: value[0].toUpperCase() + value.slice(1) }),
      ).toBeInTheDocument();
      expect(screen.getByText('pve1')).toBeInTheDocument();
      expect(screen.getByText('homelab')).toBeInTheDocument();
      expect(screen.getByText('Agent')).toBeInTheDocument();
      expect(container.querySelector('.opacity-60')).toBeNull();
      expect(screen.queryByText('Stale data') !== null).toBe(value === 'stale');
      expect(screen.queryByText('Collection error') !== null).toBe(
        value === 'error' || value === 'failed' || value === 'unauthorized',
      );
      expect(screen.getByRole('link', { name: 'Open web interface for pve1' })).toHaveAttribute(
        'href',
        'https://pve1:8006',
      );
    }
  });

  it('does not show a green Online dot when an otherwise online node has unauthorized connection health', () => {
    render(() => (
      <NodeGroupHeader
        node={makeNode({
          status: 'online',
          connectionHealth: 'unauthorized',
          uptime: 7200,
        })}
      />
    ));

    expect(screen.getByRole('img', { name: 'Unauthorized' })).toBeInTheDocument();
    expect(screen.queryByRole('img', { name: 'Online' })).not.toBeInTheDocument();
    expect(screen.getByText('Collection error')).toBeInTheDocument();
  });

  it('keeps hardware inventory off the grouped workload header', () => {
    render(() => (
      <NodeGroupHeader
        node={makeNode({
          cpuInfo: {
            model: 'Intel(R) Core(TM) i5-10600 CPU @ 3.30GHz',
            cores: 12,
            sockets: 1,
            mhz: '3300',
          },
          memory: { total: 15.3 * 1024 ** 3, used: 0, free: 0, usage: 0 },
          networkInterfaces: [
            { name: 'eno1', addresses: [] },
            { name: 'vmbr0', addresses: ['192.168.0.5/24'] },
          ],
        })}
      />
    ));

    expect(screen.getByText('pve1')).toBeInTheDocument();
    expect(screen.getByText('homelab')).toBeInTheDocument();
    expect(screen.queryByText(/i5-10600|16 GB|eno1/)).not.toBeInTheDocument();
  });
});
