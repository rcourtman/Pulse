import { Show, createSignal } from 'solid-js';
import { cleanup, fireEvent, render, screen, within } from '@solidjs/testing-library';
import { afterEach, beforeAll, describe, expect, it, vi } from 'vitest';
import type { Resource } from '@/types/resource';
import { StandaloneVirtualMachinesTable } from '../StandaloneVirtualMachinesTable';

beforeAll(() => {
  if (typeof globalThis.ResizeObserver === 'undefined') {
    globalThis.ResizeObserver = class ResizeObserver {
      observe() {}
      unobserve() {}
      disconnect() {}
    };
  }
});

vi.mock('@/features/platformPage/PlatformResourceDetailTableRow', async () => {
  const actual = await vi.importActual<
    typeof import('@/features/platformPage/PlatformResourceDetailTableRow')
  >('@/features/platformPage/PlatformResourceDetailTableRow');
  return {
    ...actual,
    PlatformResourceDetailTableRow: (props: {
      resource: Resource;
      parentHost?: Resource;
      open: boolean;
      detailRowId: string;
    }) => (
      <Show when={props.open}>
        <tr
          id={props.detailRowId}
          data-testid={`vm-drawer-${props.resource.id}`}
          data-parent-host-id={props.parentHost?.id ?? ''}
        >
          <td colSpan={7}>Drawer for {props.resource.name}</td>
        </tr>
      </Show>
    ),
  };
});

const makeResource = (overrides: Partial<Resource>): Resource =>
  ({
    id: overrides.id ?? 'vm-1',
    name: overrides.name ?? 'pulse-dev',
    displayName: overrides.displayName ?? overrides.name ?? 'pulse-dev',
    type: overrides.type ?? 'vm',
    platformId: overrides.platformId ?? 'agent',
    platformType: overrides.platformType ?? 'agent',
    sourceType: overrides.sourceType ?? 'agent',
    sources: overrides.sources ?? ['agent'],
    status: overrides.status ?? 'online',
    lastSeen: overrides.lastSeen ?? 1_700_000_000_000,
    ...overrides,
  }) as Resource;

afterEach(() => {
  cleanup();
});

describe('StandaloneVirtualMachinesTable', () => {
  const tower = makeResource({ id: 'agent:tower', name: 'Tower', type: 'agent' });
  const workstation = makeResource({ id: 'agent:box', name: 'LinuxBox', type: 'agent' });
  const pulseDev = makeResource({
    id: 'agent:tower:libvirt:domain-1',
    name: 'pulse-dev',
    parentId: 'agent:tower',
    parentName: 'Tower',
    technology: 'libvirt',
    virtualMachine: { runtimeState: 'running', hypervisor: 'libvirt', vcpus: 8 },
    cpu: { current: 14 },
    memory: { current: 25, used: 5 * 1024 ** 3, total: 20 * 1024 ** 3 },
    diskIO: { readRate: 1024 * 512, writeRate: 1024 * 256 },
    network: { rxBytes: 1024 * 128, txBytes: 1024 * 64 },
  });
  const win11 = makeResource({
    id: 'agent:box:libvirt:domain-2',
    name: 'win11',
    parentId: 'agent:box',
    parentName: 'LinuxBox',
    status: 'offline',
    technology: 'libvirt',
    virtualMachine: { runtimeState: 'shutoff', hypervisor: 'libvirt', vcpus: 4 },
    memory: { current: 0, used: 0, total: 16 * 1024 ** 3 },
  });

  it('renders VMs, narrows by host scope, clears host scope, and opens the VM detail drawer', () => {
    const onClearHostScope = vi.fn();
    render(() => (
      <StandaloneVirtualMachinesTable
        vms={[pulseDev, win11]}
        machines={[tower, workstation]}
        selectedHostId={() => 'agent:tower'}
        onClearHostScope={onClearHostScope}
        emptyIcon={<span />}
        emptyTitle="No virtual machines"
        emptyDescription="Empty"
      />
    ));

    expect(screen.getByText('Virtual Machines on Tower')).toBeInTheDocument();
    expect(screen.getByText('pulse-dev')).toBeInTheDocument();
    expect(screen.queryByText('win11')).not.toBeInTheDocument();

    fireEvent.click(screen.getByRole('button', { name: 'Show all hosts' }));
    expect(onClearHostScope).toHaveBeenCalledTimes(1);

    fireEvent.click(screen.getByText('pulse-dev'));
    expect(screen.getByTestId('vm-drawer-agent:tower:libvirt:domain-1')).toBeInTheDocument();
  });

  it('shows only the size of a running VM whose memory use nobody measured', () => {
    render(() => (
      <StandaloneVirtualMachinesTable
        vms={[
          makeResource({
            ...pulseDev,
            cpu: undefined,
            memory: {
              current: 0,
              total: 20 * 1024 ** 3,
              observation: { state: 'unavailable', source: 'hypervisor' },
            },
          }),
        ]}
        machines={[tower]}
        emptyIcon={<span />}
        emptyTitle="No virtual machines"
        emptyDescription="Empty"
      />
    ));

    expect(screen.getByTitle('20 GB configured')).toHaveTextContent('20 GB');
    expect(screen.queryByText('0%')).not.toBeInTheDocument();
  });

  it('renders crashed and paused states cleanly without duplicate state text', () => {
    const crashed = makeResource({
      id: 'agent:box:libvirt:crashed',
      name: 'kvm-legacy-erp',
      parentId: 'agent:box',
      parentName: 'LinuxBox',
      status: 'degraded',
      technology: 'libvirt',
      virtualMachine: { runtimeState: 'crashed', hypervisor: 'libvirt', vcpus: 4 },
    });
    const paused = makeResource({
      id: 'agent:box:libvirt:paused',
      name: 'kvm-build-runner',
      parentId: 'agent:box',
      parentName: 'LinuxBox',
      status: 'degraded',
      technology: 'libvirt',
      virtualMachine: { runtimeState: 'paused', hypervisor: 'libvirt', vcpus: 4 },
    });

    render(() => (
      <StandaloneVirtualMachinesTable
        vms={[crashed, paused]}
        machines={[workstation]}
        emptyIcon={<span />}
        emptyTitle="No virtual machines"
        emptyDescription="Empty"
      />
    ));

    const crashedRow = document.querySelector(
      '[data-standalone-vm-row="agent:box:libvirt:crashed"]',
    );
    expect(crashedRow?.textContent).toContain('Crashed');
    expect(crashedRow?.textContent).not.toContain('Crashedcrashed');
    expect(crashedRow?.textContent).not.toContain('Crashed crashed');

    const pausedRow = document.querySelector('[data-standalone-vm-row="agent:box:libvirt:paused"]');
    expect(pausedRow?.textContent).toContain('Paused');
  });

  it('keeps the last shutdown visible without counting it as stopped until fresh evidence', () => {
    const retained = {
      ...win11,
      id: 'agent:box:libvirt:retained',
      name: 'archive-vm',
      displayName: 'archive-vm',
      cpu: { current: 0 },
      diskIO: { readRate: 1024, writeRate: 0 },
    };
    const [vms, setVms] = createSignal<Resource[]>([
      pulseDev,
      win11,
      { ...retained, sourceStatus: { agent: { status: 'stale' } } },
    ]);

    render(() => (
      <StandaloneVirtualMachinesTable
        vms={vms()}
        machines={[tower, workstation]}
        emptyIcon={<span />}
        emptyTitle="No virtual machines"
        emptyDescription="Empty"
      />
    ));

    const archiveRow = () => screen.getByText('archive-vm').closest('tr')!;
    expect(within(archiveRow()).getByLabelText('Shutoff · Stale')).toBeInTheDocument();
    expect(
      within(archiveRow()).getByText('Host agent has not reported recently'),
    ).toBeInTheDocument();
    expect(archiveRow()).not.toHaveTextContent('0%');
    expect(archiveRow()).toHaveTextContent('16 GB');
    expect(screen.getByRole('button', { name: 'Stopped, 1' })).toBeInTheDocument();
    fireEvent.click(screen.getByRole('button', { name: 'Attention, 1' }));
    expect(screen.getByText('archive-vm')).toBeInTheDocument();
    expect(screen.queryByText('win11')).not.toBeInTheDocument();
    expect(screen.queryByText('pulse-dev')).not.toBeInTheDocument();

    setVms([pulseDev, win11, retained]);
    expect(screen.queryByText('archive-vm')).not.toBeInTheDocument();
    fireEvent.click(screen.getByRole('button', { name: 'Stopped, 2' }));
    expect(screen.getByText('win11')).toBeInTheDocument();
    expect(within(archiveRow()).getByLabelText('Shutoff')).toBeInTheDocument();
    expect(within(archiveRow()).queryByText('Host agent has not reported recently')).toBeNull();
  });

  it('closes an open VM detail drawer on Escape while ignoring Escape from dialogs and toolbar search', () => {
    render(() => (
      <StandaloneVirtualMachinesTable
        vms={[pulseDev, win11]}
        machines={[tower, workstation]}
        emptyIcon={<span />}
        emptyTitle="No virtual machines"
        emptyDescription="Empty"
      />
    ));

    fireEvent.click(screen.getByText('pulse-dev'));
    expect(screen.getByTestId('vm-drawer-agent:tower:libvirt:domain-1')).toBeInTheDocument();

    // Escape inside toolbar search should not collapse the drawer.
    const searchInput = screen.getByPlaceholderText(/Search VMs/i);
    fireEvent.keyDown(searchInput, { key: 'Escape' });
    expect(screen.getByTestId('vm-drawer-agent:tower:libvirt:domain-1')).toBeInTheDocument();

    // Escape inside a nested dialog should be left to the dialog.
    const dialog = document.createElement('div');
    dialog.setAttribute('role', 'dialog');
    document.body.appendChild(dialog);
    try {
      fireEvent.keyDown(dialog, { key: 'Escape' });
      expect(screen.getByTestId('vm-drawer-agent:tower:libvirt:domain-1')).toBeInTheDocument();
    } finally {
      dialog.remove();
    }

    // Escape from the table or drawer collapses the open detail row.
    fireEvent.keyDown(document, { key: 'Escape' });
    expect(screen.queryByTestId('vm-drawer-agent:tower:libvirt:domain-1')).not.toBeInTheDocument();
  });

  it('announces full attention state reasons for screen readers', () => {
    const crashed = makeResource({
      id: 'agent:box:libvirt:crashed-sr',
      name: 'kvm-legacy-erp',
      parentId: 'agent:box',
      parentName: 'LinuxBox',
      status: 'degraded',
      technology: 'libvirt',
      virtualMachine: { runtimeState: 'crashed', hypervisor: 'libvirt', vcpus: 4 },
    });
    const stale = makeResource({
      id: 'agent:box:libvirt:stale-sr',
      name: 'kvm-stale-host',
      parentId: 'agent:box',
      parentName: 'LinuxBox',
      status: 'degraded',
      technology: 'libvirt',
      sourceStatus: { agent: { status: 'stale' } },
      virtualMachine: { runtimeState: 'running', hypervisor: 'libvirt', vcpus: 2 },
    });

    render(() => (
      <StandaloneVirtualMachinesTable
        vms={[crashed, stale]}
        machines={[workstation]}
        emptyIcon={<span />}
        emptyTitle="No virtual machines"
        emptyDescription="Empty"
      />
    ));

    expect(screen.getByText('Hypervisor reports this VM crashed')).toBeInTheDocument();
    expect(screen.getByText('Host agent has not reported recently')).toBeInTheDocument();
  });

  it('shows the empty state when no standalone VMs are reported', () => {
    render(() => (
      <StandaloneVirtualMachinesTable
        vms={[]}
        machines={[tower]}
        emptyIcon={<span />}
        emptyTitle="No virtual machines"
        emptyDescription="Libvirt and XCP-ng VMs appear here."
      />
    ));

    expect(screen.getByText('No virtual machines')).toBeInTheDocument();
  });

  it('renders titleMeta inline beside the Virtual Machines heading', () => {
    render(() => (
      <StandaloneVirtualMachinesTable
        titleMeta={<span data-testid="preview-meta">Preview</span>}
        vms={[makeResource({ id: 'vm-preview', name: 'kvm-app-01' })]}
        machines={[]}
        emptyIcon={<span />}
        emptyTitle="No virtual machines"
        emptyDescription="Empty"
      />
    ));

    const heading = screen.getByRole('heading', { name: 'Virtual Machines' });
    expect(screen.getByTestId('preview-meta')).toBeTruthy();
    expect(
      heading.closest('div')?.parentElement?.querySelector('[data-testid="preview-meta"]'),
    ).toBeTruthy();
  });

  it('shows a toolbar Reset control when search, status, or host filters are active and clears them', async () => {
    const vm1 = makeResource({
      id: 'agent:tower:libvirt:vm-alpha',
      name: 'vm-alpha',
      parentId: 'agent:tower',
      parentName: 'Tower',
      status: 'running',
      virtualMachine: { runtimeState: 'running', hypervisor: 'libvirt', vcpus: 2 },
    });
    const vm2 = makeResource({
      id: 'agent:workstation:libvirt:vm-beta',
      name: 'vm-beta',
      parentId: 'agent:workstation',
      parentName: 'Workstation',
      status: 'stopped',
      virtualMachine: { runtimeState: 'stopped', hypervisor: 'libvirt', vcpus: 4 },
    });

    render(() => (
      <StandaloneVirtualMachinesTable
        vms={[vm1, vm2]}
        machines={[tower, workstation]}
        emptyIcon={<span />}
        emptyTitle="No virtual machines"
        emptyDescription="Empty"
      />
    ));

    expect(screen.queryByRole('button', { name: 'Clear filters' })).not.toBeInTheDocument();

    const searchInput = screen.getByPlaceholderText(
      'Search VMs by name, host, hypervisor, or state',
    );
    await fireEvent.input(searchInput, { target: { value: 'alpha' } });
    expect(screen.getByText('vm-alpha')).toBeInTheDocument();
    expect(screen.queryByText('vm-beta')).not.toBeInTheDocument();

    const resetButton = screen.getByRole('button', { name: 'Clear filters' });
    await fireEvent.click(resetButton);

    expect(searchInput).toHaveValue('');
    expect(screen.getByText('vm-alpha')).toBeInTheDocument();
    expect(screen.getByText('vm-beta')).toBeInTheDocument();
    expect(screen.queryByRole('button', { name: 'Clear filters' })).not.toBeInTheDocument();
  });

  it('dims retained VM metrics when the host agent is stale, keeps live rows crisp, and forwards parentHost to the drawer', () => {
    const staleHost = makeResource({
      id: 'agent:stale-box',
      name: 'StaleBox',
      type: 'agent',
      sourceStatus: { agent: { status: 'stale' } },
    });
    const staleVm = makeResource({
      id: 'agent:stale-box:libvirt:domain-stale',
      name: 'kvm-stale',
      parentId: 'agent:stale-box',
      parentName: 'StaleBox',
      technology: 'libvirt',
      virtualMachine: { runtimeState: 'running', hypervisor: 'libvirt', vcpus: 4 },
      cpu: { current: 42 },
      memory: { current: 64, used: 8 * 1024 ** 3, total: 12 * 1024 ** 3 },
      diskIO: { readRate: 1024 * 1024, writeRate: 1024 * 512 },
      network: { rxBytes: 1024 * 256, txBytes: 1024 * 128 },
    });

    render(() => (
      <StandaloneVirtualMachinesTable
        vms={[pulseDev, staleVm]}
        machines={[tower, staleHost]}
        emptyIcon={<span />}
        emptyTitle="No virtual machines"
        emptyDescription="Empty"
      />
    ));

    const liveRow = document.querySelector(
      '[data-standalone-vm-row="agent:tower:libvirt:domain-1"]',
    )!;
    expect(liveRow.querySelectorAll('[data-standalone-vm-reading="last-known"]')).toHaveLength(0);
    expect(liveRow.querySelectorAll('.last-known-reading')).toHaveLength(0);

    const staleRow = document.querySelector(
      '[data-standalone-vm-row="agent:stale-box:libvirt:domain-stale"]',
    )!;
    const dimmedReadings = staleRow.querySelectorAll('[data-standalone-vm-reading="last-known"]');
    expect(dimmedReadings).toHaveLength(4);
    for (const node of dimmedReadings) {
      expect(node).toHaveClass('last-known-reading');
      expect(node).toHaveTextContent(', last known');
    }
    // Name, host, and stale cue stay at full opacity.
    expect(
      within(staleRow as HTMLElement)
        .getByText('kvm-stale')
        .closest('.last-known-reading'),
    ).toBeNull();
    expect(
      within(staleRow as HTMLElement)
        .getByText('StaleBox')
        .closest('.last-known-reading'),
    ).toBeNull();
    expect(
      within(staleRow as HTMLElement)
        .getByLabelText('Running · Stale')
        .closest('.last-known-reading'),
    ).toBeNull();
    expect(
      within(staleRow as HTMLElement)
        .getByText(/^stale(?:\s·|$)/i)
        .closest('.last-known-reading'),
    ).toBeNull();

    // Expanding the VM drawer passes the resolved parentHost so drawer history sees parent staleness.
    fireEvent.click(within(staleRow as HTMLElement).getByText('kvm-stale'));
    expect(screen.getByTestId('vm-drawer-agent:stale-box:libvirt:domain-stale')).toHaveAttribute(
      'data-parent-host-id',
      'agent:stale-box',
    );
  });
});
