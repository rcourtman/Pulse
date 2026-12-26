import { cleanup, render, screen } from '@solidjs/testing-library';
import { createSignal } from 'solid-js';
import { afterEach, describe, expect, it } from 'vitest';
import type { Agent, Node } from '@/types/api';
import { HardwareCard } from '../HardwareCard';

afterEach(() => {
  cleanup();
});

const rowText = (label: string): string => {
  const labelEl = screen.getByText(label);
  return labelEl.parentElement?.textContent ?? '';
};

describe('HardwareCard', () => {
  it('updates the open host card when TrueNAS and agent reports replace one another', () => {
    const [agent, setAgent] = createSignal({ cpuCount: 4 } as Agent);
    render(() => <HardwareCard variant="agent" agent={agent()} />);

    expect(rowText('Logical CPUs')).toBe('Logical CPUs4');
    setAgent({ ...agent(), cpuCount: 28 });
    expect(rowText('Logical CPUs')).toBe('Logical CPUs28');
    setAgent({ ...agent(), cpuCount: 4 });
    expect(rowText('Logical CPUs')).toBe('Logical CPUs4');
  });

  it('names an agent host CPU count as logical CPUs, matching the drawer Overview', () => {
    const agent = {
      cpuCount: 28,
      memory: { total: 64 * 1024 ** 3 },
      agentVersion: '6.10.0',
    } as unknown as Agent;
    render(() => <HardwareCard variant="agent" agent={agent} />);

    expect(rowText('Logical CPUs')).toBe('Logical CPUs28');
    expect(screen.queryByText(/Cores/)).toBeNull();
  });

  it('says Unknown rather than "undefined" when an agent reports no CPU count', () => {
    const agent = { memory: { total: 0 }, agentVersion: '6.10.0' } as unknown as Agent;
    const { container } = render(() => <HardwareCard variant="agent" agent={agent} />);

    expect(rowText('Logical CPUs')).toBe('Logical CPUsUnknown');
    expect(container.textContent).not.toContain('undefined');
  });

  it('names a Proxmox node CPU count (maxcpu) as logical CPUs', () => {
    const node = {
      cpuInfo: { model: 'AMD EPYC 7302P', cores: 32, sockets: 1, mhz: '3000' },
      memory: { total: 128 * 1024 ** 3 },
    } as unknown as Node;
    render(() => <HardwareCard variant="node" node={node} />);

    expect(rowText('Logical CPUs')).toBe('Logical CPUs32');
    expect(rowText('CPU Model')).toBe('CPU ModelAMD EPYC 7302P');
  });

  it('says Unknown rather than 0 when a node has no CPU count yet', () => {
    const node = { cpuInfo: { model: '', cores: 0, sockets: 0, mhz: '' } } as unknown as Node;
    render(() => <HardwareCard variant="node" node={node} />);

    expect(rowText('Logical CPUs')).toBe('Logical CPUsUnknown');
  });
});
