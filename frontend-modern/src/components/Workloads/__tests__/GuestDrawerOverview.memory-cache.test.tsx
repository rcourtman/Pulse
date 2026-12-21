import { cleanup, render, screen } from '@solidjs/testing-library';
import { createSignal, type ComponentProps } from 'solid-js';
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest';
import { GuestDrawerOverview } from '../GuestDrawerOverview';
import type { WorkloadGuest } from '@/types/workloads';

vi.mock('../GuestPhysicalDisks', () => ({ GuestPhysicalDisks: () => null }));

const observedAt = '2026-10-04T13:00:00Z';

const guest = (source: string, overrides: Partial<WorkloadGuest> = {}): WorkloadGuest => ({
  id: 'lab:pve-a:101',
  vmid: 101,
  name: 'memory-guest',
  node: 'pve-a',
  instance: 'lab',
  status: 'running',
  type: 'qemu',
  cpu: 0.1,
  cpus: 2,
  memory: {
    total: 1024 ** 3,
    used: 960 * 1024 ** 2,
    free: 64 * 1024 ** 2,
    usage: 94,
    observation: { state: 'current', source, observedAt },
  },
  disk: { total: 10 * 1024 ** 3, used: 5 * 1024 ** 3, usage: 50 },
  networkIn: 0,
  networkOut: 0,
  diskRead: 0,
  diskWrite: 0,
  uptime: 3600,
  template: false,
  tags: [],
  lock: '',
  lastBackup: 0,
  lastSeen: '2026-10-04T14:00:00Z',
  ...overrides,
});

const overviewProps = (value: WorkloadGuest): ComponentProps<typeof GuestDrawerOverview> => ({
  guest: value,
  guestOsSummary: 'Linux',
  agentHeading: 'Guest agent',
  agentLabel: '',
  agentTitle: '',
  hasAgentInfo: false,
  hasFilesystemDetails: false,
  hasNetworkInterfaces: false,
  hasOsInfo: true,
  hasWorkloadActionAgent: false,
  showInGuestAgentInstallCue: false,
  ipAddresses: [],
  networkInterfaces: [],
  normalizedTags: [],
  backupPresentation: null,
  workloadActionAgentTitle: '',
});

beforeEach(() => {
  vi.spyOn(Date, 'now').mockReturnValue(Date.parse('2026-10-04T14:00:00Z'));
});
afterEach(() => {
  cleanup();
  vi.restoreAllMocks();
});

describe('guest drawer cache-inclusive memory note', () => {
  it('explains a cache-inclusive VM reading as visible text with the fix', () => {
    render(() => <GuestDrawerOverview {...overviewProps(guest('status-mem'))} />);
    expect(screen.getByText('Memory reading').closest('tr')).toHaveTextContent(
      'Current · Proxmox (may include cache)',
    );
    const note = screen.getByText('About this reading').closest('tr')!;
    // Stacked, so the long note spans the card instead of a 7rem value column.
    expect(screen.getByText('About this reading').closest('td')).toHaveAttribute('colspan', '2');
    expect(screen.getByText('Memory reading').closest('td')).not.toHaveAttribute('colspan');
    expect(note).toHaveTextContent('a high percentage alone does not mean it is short of memory');
    expect(note).toHaveTextContent('Pulse agent in the VM');
    expect(note).toHaveTextContent('QEMU guest agent on a Linux VM');
    expect(note).toHaveTextContent(
      'Defer agent setup, restarts and live guest-agent probes during backups or a guest incident.',
    );
  });

  it('follows the guest when a better source replaces the cache-inclusive one', () => {
    const [value, setValue] = createSignal(guest('status-mem'));
    render(() => <GuestDrawerOverview {...overviewProps(value())} />);
    expect(screen.getByText('About this reading')).toBeInTheDocument();
    setValue(guest('agent'));
    expect(screen.queryByText('About this reading')).not.toBeInTheDocument();
    expect(screen.getByText('Memory reading').closest('tr')).not.toHaveTextContent('cache');
    setValue(guest('status-mem', { type: 'lxc' }));
    expect(screen.getByText('About this reading').closest('tr')).toHaveTextContent('container');
    // The container's own listing value already excludes page cache.
    setValue(guest('cluster-resources', { type: 'lxc' }));
    expect(screen.queryByText('About this reading')).not.toBeInTheDocument();
    expect(screen.getByText('Memory reading').closest('tr')).not.toHaveTextContent('cache');
  });

  it('keeps the caveat on a retained reading', () => {
    const retained = guest('status-mem');
    retained.memory = {
      ...retained.memory,
      observation: { state: 'last-known', source: 'status-mem', observedAt },
    };
    render(() => <GuestDrawerOverview {...overviewProps(retained)} />);
    expect(screen.getByText('Memory reading').closest('tr')).toHaveTextContent(
      'Last known · Proxmox (may include cache)',
    );
    expect(screen.getByText('About this reading')).toBeInTheDocument();
  });

  it('does not call a container listing reading cache-inclusive', () => {
    render(() => (
      <GuestDrawerOverview {...overviewProps(guest('cluster-resources', { type: 'lxc' }))} />
    ));
    expect(screen.getByText('Memory reading').closest('tr')).toHaveTextContent('Current · Proxmox');
    expect(screen.getByText('Memory reading').closest('tr')).not.toHaveTextContent('cache');
    expect(screen.queryByText('About this reading')).not.toBeInTheDocument();
    expect(screen.queryByText(/may include cache/)).not.toBeInTheDocument();
  });

  it('gives a container the Pulse agent only', () => {
    render(() => <GuestDrawerOverview {...overviewProps(guest('status-mem', { type: 'lxc' }))} />);
    const note = screen.getByText('About this reading').closest('tr')!;
    expect(note).toHaveTextContent('Pulse agent in the container');
    expect(note).not.toHaveTextContent('QEMU');
    expect(note).toHaveTextContent('during backups or a guest incident');
  });

  it('does not remove the setup precaution when a backup ends or the reading becomes retained', () => {
    const [value, setValue] = createSignal(
      guest('status-mem', { backupInProgress: true, diskStatusReason: 'prev-vm-locked' }),
    );
    render(() => <GuestDrawerOverview {...overviewProps(value())} />);
    const note = () => screen.getByText('About this reading').closest('tr')!;
    expect(note()).toHaveTextContent('during backups or a guest incident');
    setValue(guest('status-mem'));
    expect(note()).toHaveTextContent('during backups or a guest incident');
    const retained = guest('status-mem');
    retained.memory.observation!.state = 'last-known';
    setValue(retained);
    expect(note()).toHaveTextContent('during backups or a guest incident');
    expect(screen.getByText('Memory reading').closest('tr')).toHaveTextContent('Last known');
  });

  it.each(['guest-agent-meminfo', 'agent', 'truenas'])(
    'adds no note to a cache-aware %s reading',
    (source) => {
      render(() => <GuestDrawerOverview {...overviewProps(guest(source))} />);
      expect(screen.getByText('Memory reading').closest('tr')).not.toHaveTextContent('cache');
      expect(screen.queryByText('About this reading')).not.toBeInTheDocument();
    },
  );

  it('labels current and retained TrueNAS API readings with reclaimable cache and no unknown source', () => {
    const truenasVm = guest('truenas', {
      memory: {
        total: 64 * 1024 ** 3,
        used: 20 * 1024 ** 3,
        cache: 36 * 1024 ** 3,
        free: 8 * 1024 ** 3,
        usage: 31.25,
        observation: { state: 'current', source: 'truenas', observedAt },
      },
    });
    const [value, setValue] = createSignal(truenasVm);
    render(() => <GuestDrawerOverview {...overviewProps(value())} />);

    const memoryReadingRow = () => screen.getByText('Memory reading').closest('tr')!;
    expect(memoryReadingRow()).toHaveTextContent('Current · TrueNAS API · 2026-10-04 13:00:00 UTC');
    expect(memoryReadingRow()).not.toHaveTextContent('Unknown source');
    expect(screen.queryByText('About this reading')).not.toBeInTheDocument();
    expect(screen.getByText('Reclaimable cache').closest('tr')).toHaveTextContent('36.0 GB');

    setValue({
      ...truenasVm,
      memory: {
        ...truenasVm.memory,
        observation: { state: 'last-known', source: 'truenas', observedAt },
      },
    });
    expect(memoryReadingRow()).toHaveTextContent(
      'Last known · TrueNAS API · 2026-10-04 13:00:00 UTC',
    );
    expect(memoryReadingRow()).not.toHaveTextContent('Unknown source');
  });
});
