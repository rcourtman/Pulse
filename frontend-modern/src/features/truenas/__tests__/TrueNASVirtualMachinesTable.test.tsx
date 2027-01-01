import { cleanup, fireEvent, render, screen } from '@solidjs/testing-library';
import { batch } from 'solid-js';
import { createStore, reconcile } from 'solid-js/store';
import { afterEach, describe, expect, it, vi } from 'vitest';

import { TrueNASVirtualMachinesTable } from '@/features/truenas/TrueNASVirtualMachinesTable';
import type { Resource } from '@/types/resource';
import { observeServerClockSample, resetServerClockOffset } from '@/utils/relativeTimeClock';

const makeVM = (
  id: string,
  vm: NonNullable<NonNullable<Resource['truenas']>['vm']>,
  overrides: Partial<Resource> = {},
): Resource =>
  ({
    id,
    type: 'vm',
    name: id,
    displayName: id,
    status: vm.state === 'RUNNING' ? 'online' : 'offline',
    platformType: 'truenas',
    platformScopes: ['truenas'],
    truenas: { vm: { name: id, ...vm } },
    ...overrides,
  }) as Resource;

afterEach(() => {
  cleanup();
  resetServerClockOffset();
  vi.useRealTimers();
});

describe('TrueNASVirtualMachinesTable', () => {
  it('shows every CPU the guest gets, not only its sockets', () => {
    const vms = [
      makeVM('backup-server', { state: 'RUNNING', vcpus: 1, cores: 4, threads: 1 }),
      makeVM('build-box', { state: 'RUNNING', vcpus: 2, cores: 2, threads: 2 }),
      makeVM('no-topology', { state: 'RUNNING', vcpus: 3 }),
    ];
    render(() => (
      <TrueNASVirtualMachinesTable
        vms={vms}
        scope={vms}
        emptyIcon={<span />}
        emptyTitle="No VMs"
        emptyDescription="No VMs"
        showToolbar={false}
      />
    ));

    const rowFor = (name: string) => screen.getByText(name).closest('tr');
    expect(rowFor('backup-server')).toHaveTextContent('4 vCPU');
    expect(rowFor('build-box')).toHaveTextContent('8 vCPU');
    expect(rowFor('no-topology')).toHaveTextContent('3 vCPU');
  });

  it('flags only the stopped VMs nobody chose to stop and keeps configuration in the drawer', () => {
    const vms = [
      makeVM('windows-lab', {
        state: 'RUNNING',
        autostart: true,
        bootloader: 'UEFI',
        diskCount: 1,
        nicCount: 1,
      }),
      makeVM('ubuntu-build', { state: 'STOPPED', bootloader: 'UEFI', diskCount: 1 }),
      makeVM('router', { state: 'STOPPED', autostart: true, bootloader: 'UEFI' }),
      makeVM('lab-paused', { state: 'PAUSED' }),
    ];
    const { container } = render(() => (
      <TrueNASVirtualMachinesTable
        vms={vms}
        scope={vms}
        emptyIcon={<span />}
        emptyTitle="No VMs"
        emptyDescription="No VMs"
        showToolbar={false}
      />
    ));

    const noteFor = (name: string) =>
      screen.getByText(name).closest('tr')?.querySelector('[data-truenas-vm-state-note]');

    expect(noteFor('router')).toHaveTextContent('Stoppedshould be running');
    expect(noteFor('router')).toHaveAttribute('title', 'Set to start at boot but stopped');
    // A phone hides State, so the state and its note join the name on its line.
    const routerPhone = screen
      .getByText('router')
      .closest('td')
      ?.querySelector('[data-truenas-vm-state-phone]');
    expect(routerPhone).toHaveTextContent('Stopped · should be running');
    expect(routerPhone).not.toHaveClass('sr-only');
    expect(routerPhone?.parentElement).toHaveClass('items-center');
    // A running VM reads in its green dot; screen readers keep the words.
    expect(
      screen.getByText('windows-lab').closest('td')?.querySelector('[data-truenas-vm-state-phone]'),
    ).toHaveClass('sr-only');
    expect(noteFor('ubuntu-build')).toBeNull();
    expect(noteFor('windows-lab')).toBeNull();
    expect(noteFor('lab-paused')).toHaveAttribute('title', 'TrueNAS reports Paused');

    const headers = [...container.querySelectorAll('thead th')].map((th) => th.textContent?.trim());
    expect(headers).not.toContain('Boot');
    expect(headers).not.toContain('Devices');
    expect(container.querySelector('tbody')).not.toHaveTextContent('UEFI');
  });

  it('surfaces top-level sourceStatus staleness on VMs and clears it on live recovery', () => {
    const vms = [
      makeVM('stale-vm', { state: 'RUNNING' }, { sourceStatus: { truenas: { status: 'stale' } } }),
      makeVM(
        'recovered-vm',
        { state: 'RUNNING' },
        {
          sourceStatus: { truenas: { status: 'online' } },
          platformData: { sourceStatus: { truenas: { status: 'stale' } } },
        },
      ),
    ];

    render(() => (
      <TrueNASVirtualMachinesTable
        vms={vms}
        scope={vms}
        emptyIcon={<span />}
        emptyTitle="No VMs"
        emptyDescription="No VMs"
        showToolbar={false}
      />
    ));

    const staleNote = screen
      .getByText('stale-vm')
      .closest('tr')
      ?.querySelector('[data-truenas-vm-state-note]');
    expect(staleNote).toHaveTextContent('Runningnot updated');
    expect(staleNote).toHaveAttribute('title', 'TrueNAS has not updated this recently');

    const recoveredNote = screen
      .getByText('recovered-vm')
      .closest('tr')
      ?.querySelector('[data-truenas-vm-state-note]');
    expect(recoveredNote).toBeNull();
  });

  it('separates collection-failed and stale VM banners with filter awareness, server-clock ages, and live recovery', async () => {
    vi.useFakeTimers();
    const serverNow = Date.parse('2026-12-15T17:00:00Z');
    vi.setSystemTime(serverNow + 60 * 60_000);
    observeServerClockSample(serverNow, { responseReceivedAtMs: serverNow + 60 * 60_000 });

    const errorVm = makeVM(
      'error-vm',
      { state: 'RUNNING', vcpus: 4 },
      {
        parentId: 'sys-error',
        parentName: 'nas-error',
        truenas: { hostname: 'nas-error', vm: { name: 'error-vm', state: 'RUNNING', vcpus: 4 } },
        sourceStatus: {
          truenas: {
            status: 'error',
            error: 'API timeout',
            lastSeen: new Date(serverNow - 90 * 60_000).toISOString(),
          },
        },
      },
    );
    const staleVm = makeVM(
      'stale-vm',
      { state: 'RUNNING', vcpus: 2 },
      {
        parentId: 'sys-quiet',
        parentName: 'nas-quiet',
        truenas: { hostname: 'nas-quiet', vm: { name: 'stale-vm', state: 'RUNNING', vcpus: 2 } },
        sourceStatus: {
          truenas: {
            status: 'stale',
            lastSeen: new Date(serverNow - 25 * 60_000).toISOString(),
          },
        },
      },
    );
    const freshVm = makeVM(
      'fresh-vm',
      { state: 'RUNNING', vcpus: 2 },
      { sourceStatus: { truenas: { status: 'online' } } },
    );
    const [store, setStore] = createStore<{ vms: Resource[] }>({
      vms: [errorVm, staleVm, freshVm],
    });

    render(() => (
      <TrueNASVirtualMachinesTable
        vms={store.vms}
        scope={store.vms}
        emptyIcon={<span />}
        emptyTitle="No VMs"
        emptyDescription="No VMs"
      />
    ));

    const collectionNotice = screen.getByTestId('truenas-vms-collection-notice');
    expect(collectionNotice).toHaveAttribute('role', 'status');
    expect(collectionNotice).toHaveTextContent(
      'Some TrueNAS VM collections failed. Affected VM states and configuration details reflect the last successful TrueNAS poll because Pulse could not refresh TrueNAS VM data. Check the affected TrueNAS connections in Settings.',
    );
    expect(screen.getByTestId('truenas-vms-collection-notice-detail')).toHaveTextContent(
      'Last TrueNAS reading: nas-error 1 hour ago.',
    );

    const staleNotice = screen.getByTestId('truenas-vms-stale-notice');
    expect(staleNotice).toHaveAttribute('role', 'status');
    expect(staleNotice).toHaveTextContent(
      'Some TrueNAS VM readings are stale. Affected VM states and configuration details reflect the last successful TrueNAS poll, not current conditions.',
    );
    expect(screen.getByTestId('truenas-vms-stale-notice-detail')).toHaveTextContent(
      'Last TrueNAS reading: nas-quiet 25 mins ago.',
    );

    await fireEvent.click(screen.getByRole('button', { name: /^Running/i }));
    expect(screen.queryByTestId('truenas-vms-collection-notice')).not.toBeInTheDocument();
    expect(screen.queryByTestId('truenas-vms-stale-notice')).not.toBeInTheDocument();

    await fireEvent.click(screen.getByRole('button', { name: /^Attention/i }));
    expect(screen.getByTestId('truenas-vms-collection-notice')).toBeInTheDocument();
    expect(screen.getByTestId('truenas-vms-stale-notice')).toBeInTheDocument();

    await fireEvent.click(screen.getByRole('button', { name: /^All/i }));
    const searchInput = screen.getByPlaceholderText('Search TrueNAS VMs');
    await fireEvent.input(searchInput, { target: { value: 'error-vm' } });
    expect(screen.getByTestId('truenas-vms-collection-notice')).toBeInTheDocument();
    expect(screen.queryByTestId('truenas-vms-stale-notice')).not.toBeInTheDocument();

    await fireEvent.input(searchInput, { target: { value: 'stale-vm' } });
    expect(screen.queryByTestId('truenas-vms-collection-notice')).not.toBeInTheDocument();
    expect(screen.getByTestId('truenas-vms-stale-notice')).toBeInTheDocument();

    await fireEvent.input(searchInput, { target: { value: 'fresh-vm' } });
    expect(screen.queryByTestId('truenas-vms-collection-notice')).not.toBeInTheDocument();
    expect(screen.queryByTestId('truenas-vms-stale-notice')).not.toBeInTheDocument();

    await fireEvent.input(searchInput, { target: { value: '' } });
    batch(() => {
      setStore(
        'vms',
        reconcile([
          makeVM(
            'error-vm',
            { state: 'RUNNING', vcpus: 4 },
            { sourceStatus: { truenas: { status: 'online' } } },
          ),
          makeVM(
            'stale-vm',
            { state: 'RUNNING', vcpus: 2 },
            { sourceStatus: { truenas: { status: 'online' } } },
          ),
          freshVm,
        ]),
      );
    });
    expect(screen.queryByTestId('truenas-vms-collection-notice')).not.toBeInTheDocument();
    expect(screen.queryByTestId('truenas-vms-stale-notice')).not.toBeInTheDocument();
  });

  it('omits VM freshness banners when all TrueNAS VMs are current', () => {
    const vms = [
      makeVM('fresh-vm', { state: 'RUNNING' }, { sourceStatus: { truenas: { status: 'online' } } }),
    ];

    render(() => (
      <TrueNASVirtualMachinesTable
        vms={vms}
        scope={vms}
        emptyIcon={<span />}
        emptyTitle="No VMs"
        emptyDescription="No VMs"
      />
    ));

    expect(screen.queryByTestId('truenas-vms-collection-notice')).not.toBeInTheDocument();
    expect(screen.queryByTestId('truenas-vms-stale-notice')).not.toBeInTheDocument();
  });
});
