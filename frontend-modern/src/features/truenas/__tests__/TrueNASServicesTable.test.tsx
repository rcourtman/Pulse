import { cleanup, fireEvent, render, screen, within } from '@solidjs/testing-library';
import { batch } from 'solid-js';
import { createStore, reconcile } from 'solid-js/store';
import { afterEach, describe, expect, it, vi } from 'vitest';

import { TrueNASServicesTable } from '@/features/truenas/TrueNASServicesTable';
import {
  buildTrueNASServiceRows,
  filterTrueNASServices,
} from '@/features/truenas/truenasPageModel';
import type { Resource } from '@/types/resource';
import { observeServerClockSample, resetServerClockOffset } from '@/utils/relativeTimeClock';

const makeSystem = (overrides: Partial<Resource> = {}): Resource =>
  ({
    id: 'system-primary',
    type: 'agent',
    name: 'nas-primary',
    displayName: 'nas-primary',
    status: 'online',
    platformType: 'truenas',
    platformScopes: ['truenas'],
    truenas: {
      hostname: 'nas-primary',
      version: 'TrueNAS-SCALE-24.10.2',
      services: [{ id: '1', service: 'smb', enabled: true, state: 'RUNNING', pids: [2418, 2420] }],
    },
    ...overrides,
  }) as Resource;

afterEach(() => {
  cleanup();
  resetServerClockOffset();
  vi.useRealTimers();
});

describe('TrueNASServicesTable', () => {
  it('opens inline native service details for TrueNAS service rows', async () => {
    const rows = buildTrueNASServiceRows([makeSystem()]);

    render(() => (
      <TrueNASServicesTable
        services={rows}
        emptyIcon={<span />}
        emptyTitle="No services"
        emptyDescription="No services"
        showToolbar={false}
      />
    ));

    const row = screen.getByText('SMB').closest('tr');
    expect(row).toBeTruthy();
    expect(row).not.toHaveAttribute('aria-expanded');
    expect(row?.querySelector('[data-row-action="true"]')).toHaveAttribute(
      'aria-expanded',
      'false',
    );

    await fireEvent.click(row!);

    expect(row).not.toHaveAttribute('aria-expanded');
    expect(row?.querySelector('[data-row-action="true"]')).toHaveAttribute('aria-expanded', 'true');
    const detail = within(screen.getByTestId('truenas-service-detail'));
    expect(detail.getByRole('heading', { level: 2 })).toHaveTextContent('SMB');
    expect(detail.getByText('Service')).toBeInTheDocument();
    expect(detail.getByText('Runtime')).toBeInTheDocument();
    expect(detail.getByText('Host')).toBeInTheDocument();
    expect(detail.getByText('TrueNAS ID')).toBeInTheDocument();
    expect(detail.getByText('1')).toBeInTheDocument();
    expect(detail.getByText('PIDs')).toBeInTheDocument();
    expect(detail.getByText('2418, 2420')).toBeInTheDocument();
    expect(detail.getByText('TrueNAS-SCALE-24.10.2')).toBeInTheDocument();

    await fireEvent.click(detail.getByRole('button', { name: 'Collapse SMB details' }));

    expect(screen.queryByTestId('truenas-service-detail')).not.toBeInTheDocument();
    expect(row).not.toHaveAttribute('aria-expanded');
    expect(row?.querySelector('[data-row-action="true"]')).toHaveAttribute(
      'aria-expanded',
      'false',
    );
  });

  it('names the services TrueNAS calls cifs, iscsitarget and nvmet, and finds them by that name', () => {
    const rows = buildTrueNASServiceRows([
      makeSystem({
        truenas: {
          hostname: 'nas-primary',
          services: ['cifs', 'iscsitarget', 'nvmet'].map((service, index) => ({
            id: String(index + 1),
            service,
            enabled: true,
            state: 'RUNNING',
          })),
        },
      }),
    ]);
    render(() => (
      <TrueNASServicesTable
        services={rows}
        emptyIcon={<span />}
        emptyTitle="No services"
        emptyDescription="No services"
      />
    ));
    for (const name of ['SMB', 'iSCSI', 'NVMe-oF']) {
      expect(screen.getByText(name)).toBeInTheDocument();
    }
    expect(filterTrueNASServices(rows, 'smb', 'all')).toHaveLength(1);
  });

  it('says why a service is red and keeps process IDs in the drawer', async () => {
    const rows = buildTrueNASServiceRows([
      makeSystem({
        truenas: {
          hostname: 'nas-primary',
          services: [
            { id: '1', service: 'smb', enabled: true, state: 'RUNNING', pids: [2418] },
            { id: '2', service: 'smartd', enabled: true, state: 'STOPPED' },
            { id: '3', service: 'ssh', enabled: false, state: 'STOPPED' },
            { id: '4', service: 'nfs', enabled: true, state: 'CRASHED' },
          ],
        },
      } as Partial<Resource>),
    ]);
    const { container } = render(() => (
      <TrueNASServicesTable
        services={rows}
        emptyIcon={<span />}
        emptyTitle="No services"
        emptyDescription="No services"
        showToolbar={false}
      />
    ));

    const noteFor = (name: string) =>
      screen.getByText(name).closest('tr')?.querySelector('[data-truenas-service-state-note]');

    // Stopped while set to start at boot is the state the red dot alone cannot
    // explain. The note sits in the State cell so the row stays single-line.
    expect(noteFor('SMART')).toHaveTextContent('Stoppedshould be running');
    expect(noteFor('SMART')).toHaveAttribute('title', 'Set to start at boot but not running');
    expect(noteFor('SMART')).toHaveAttribute('data-truenas-service-state-note', 'danger');
    // Stopped because boot start is off is a choice, not a fault.
    expect(noteFor('SSH')).toBeNull();
    expect(noteFor('SMB')).toBeNull();
    expect(noteFor('NFS')).toHaveAttribute('title', 'TrueNAS reports Crashed');
    expect(noteFor('NFS')).toHaveAttribute('data-truenas-service-state-note', 'warning');
    // On desktop the name cell stays single-line: the note under the name is
    // the phone line alone, shown where the State column is hidden.
    const smartNameCell = screen.getByText('SMART').closest('td')!;
    const smartPhoneLine = smartNameCell.querySelector('[data-truenas-service-state-phone]');
    expect(smartPhoneLine).toHaveClass('platform-table-phone-only-inline', 'text-red-600');
    expect(smartPhoneLine).toHaveTextContent('Stopped · should be running');
    // The words join the name on its line rather than stacking under it.
    expect(smartPhoneLine).toHaveClass('min-w-0', 'truncate');
    expect(smartPhoneLine?.parentElement).toHaveClass('items-center');
    expect(smartPhoneLine?.parentElement).not.toHaveClass('flex-col');
    // A chosen stop needs no words on a phone; the grey dot says it.
    expect(
      screen.getByText('SSH').closest('td')?.querySelector('[data-truenas-service-state-phone]'),
    ).toHaveClass('sr-only');
    const smartNameText = smartNameCell.cloneNode(true) as HTMLElement;
    smartNameText.querySelector('[data-truenas-service-state-phone]')?.remove();
    expect(smartNameText).not.toHaveTextContent('should be running');

    const headers = [...container.querySelectorAll('thead th')].map((th) => th.textContent?.trim());
    expect(headers).toEqual(['Service', 'State', 'Boot', 'System']);
    expect(container).not.toHaveTextContent('2418');

    // The drawer carries the full condition too.
    await fireEvent.click(screen.getByText('SMART').closest('tr')!);
    const detail = within(screen.getByTestId('truenas-service-detail'));
    expect(detail.getByText('Condition')).toBeInTheDocument();
    expect(detail.getByText('Should be running')).toBeInTheDocument();
  });

  it('uses top-level sourceStatus for stale service notices and clears staleness on live recovery', () => {
    const staleRows = buildTrueNASServiceRows([
      makeSystem({
        id: 'sys-stale',
        name: 'nas-stale',
        displayName: 'nas-stale',
        sourceStatus: { truenas: { status: 'error', error: 'connection refused' } },
        truenas: {
          hostname: 'nas-stale',
          services: [{ id: '1', service: 'smb', enabled: true, state: 'RUNNING' }],
        },
      }),
      makeSystem({
        id: 'sys-fresh',
        name: 'nas-fresh',
        displayName: 'nas-fresh',
        sourceStatus: { truenas: { status: 'online' } },
        platformData: { sourceStatus: { truenas: { status: 'stale' } } },
        truenas: {
          hostname: 'nas-fresh',
          services: [{ id: '2', service: 'nfs', enabled: true, state: 'RUNNING' }],
        },
      }),
    ]);

    render(() => (
      <TrueNASServicesTable
        services={staleRows}
        emptyIcon={<span />}
        emptyTitle="No services"
        emptyDescription="No services"
        showToolbar={false}
      />
    ));

    const smbNote = screen
      .getByText('SMB')
      .closest('tr')
      ?.querySelector('[data-truenas-service-state-note]');
    expect(smbNote).toHaveTextContent('Runningcollection error');
    expect(smbNote).toHaveAttribute('title', 'TrueNAS collection error: connection refused');

    const nfsNote = screen
      .getByText('NFS')
      .closest('tr')
      ?.querySelector('[data-truenas-service-state-note]');
    expect(nfsNote).toBeNull();
  });

  it('separates collection-failed and stale service banners with filter awareness, server-clock ages, and live recovery', async () => {
    vi.useFakeTimers();
    const serverNow = Date.parse('2026-12-15T17:00:00Z');
    // Browser clock skewed +1h ahead of Pulse server wall clock.
    vi.setSystemTime(serverNow + 60 * 60_000);
    observeServerClockSample(serverNow, { responseReceivedAtMs: serverNow + 60 * 60_000 });

    const errorSystem = makeSystem({
      id: 'sys-error',
      name: 'nas-error',
      displayName: 'nas-error',
      sourceStatus: {
        truenas: {
          status: 'error',
          error: 'API timeout',
          lastSeen: new Date(serverNow - 2 * 60 * 60_000).toISOString(),
        },
      },
      truenas: {
        hostname: 'nas-error',
        services: [{ id: '1', service: 'smb', enabled: true, state: 'RUNNING' }],
      },
    });
    const staleSystem = makeSystem({
      id: 'sys-stale',
      name: 'nas-quiet',
      displayName: 'nas-quiet',
      sourceStatus: {
        truenas: {
          status: 'stale',
          lastSeen: new Date(serverNow - 15 * 60_000).toISOString(),
        },
      },
      truenas: {
        hostname: 'nas-quiet',
        services: [{ id: '2', service: 'nfs', enabled: true, state: 'RUNNING' }],
      },
    });
    const freshSystem = makeSystem({
      id: 'sys-fresh',
      name: 'nas-fresh',
      displayName: 'nas-fresh',
      sourceStatus: { truenas: { status: 'online' } },
      truenas: {
        hostname: 'nas-fresh',
        services: [{ id: '3', service: 'ssh', enabled: true, state: 'RUNNING' }],
      },
    });
    const [store, setStore] = createStore<{ systems: Resource[] }>({
      systems: [errorSystem, staleSystem, freshSystem],
    });

    render(() => (
      <TrueNASServicesTable
        services={buildTrueNASServiceRows(store.systems)}
        emptyIcon={<span />}
        emptyTitle="No services"
        emptyDescription="No services"
      />
    ));

    const collectionNotice = screen.getByTestId('truenas-services-collection-notice');
    expect(collectionNotice).toHaveAttribute('role', 'status');
    expect(collectionNotice).toHaveTextContent(
      'Some TrueNAS service collections failed. Affected service states, boot settings, and process details reflect the last successful TrueNAS poll because Pulse could not refresh TrueNAS service data. Check the affected TrueNAS connections in Settings.',
    );
    expect(screen.getByTestId('truenas-services-collection-notice-detail')).toHaveTextContent(
      'Last TrueNAS reading: nas-error 2 hours ago.',
    );

    const staleNotice = screen.getByTestId('truenas-services-stale-notice');
    expect(staleNotice).toHaveAttribute('role', 'status');
    expect(staleNotice).toHaveTextContent(
      'Some TrueNAS service readings are stale. Affected service states, boot settings, and process details reflect the last successful TrueNAS poll, not current conditions.',
    );
    expect(screen.getByTestId('truenas-services-stale-notice-detail')).toHaveTextContent(
      'Last TrueNAS reading: nas-quiet 15 mins ago.',
    );

    await fireEvent.click(screen.getByRole('button', { name: /^Running/i }));
    expect(screen.queryByTestId('truenas-services-collection-notice')).not.toBeInTheDocument();
    expect(screen.queryByTestId('truenas-services-stale-notice')).not.toBeInTheDocument();

    await fireEvent.click(screen.getByRole('button', { name: /^Attention/i }));
    expect(screen.getByTestId('truenas-services-collection-notice')).toBeInTheDocument();
    expect(screen.getByTestId('truenas-services-stale-notice')).toBeInTheDocument();

    await fireEvent.click(screen.getByRole('button', { name: /^All/i }));
    const searchInput = screen.getByPlaceholderText('Search TrueNAS services');
    await fireEvent.input(searchInput, { target: { value: 'nas-error' } });
    expect(screen.getByTestId('truenas-services-collection-notice')).toBeInTheDocument();
    expect(screen.queryByTestId('truenas-services-stale-notice')).not.toBeInTheDocument();

    await fireEvent.input(searchInput, { target: { value: 'nas-quiet' } });
    expect(screen.queryByTestId('truenas-services-collection-notice')).not.toBeInTheDocument();
    expect(screen.getByTestId('truenas-services-stale-notice')).toBeInTheDocument();

    await fireEvent.input(searchInput, { target: { value: 'nas-fresh' } });
    expect(screen.queryByTestId('truenas-services-collection-notice')).not.toBeInTheDocument();
    expect(screen.queryByTestId('truenas-services-stale-notice')).not.toBeInTheDocument();

    await fireEvent.input(searchInput, { target: { value: '' } });
    expect(screen.getByTestId('truenas-services-collection-notice')).toBeInTheDocument();
    expect(screen.getByTestId('truenas-services-stale-notice')).toBeInTheDocument();

    batch(() => {
      setStore(
        'systems',
        reconcile([
          makeSystem({
            id: 'sys-error',
            name: 'nas-error',
            displayName: 'nas-error',
            sourceStatus: { truenas: { status: 'online' } },
            truenas: {
              hostname: 'nas-error',
              services: [{ id: '1', service: 'smb', enabled: true, state: 'RUNNING' }],
            },
          }),
          staleSystem,
          freshSystem,
        ]),
      );
    });
    expect(screen.queryByTestId('truenas-services-collection-notice')).not.toBeInTheDocument();
    expect(screen.getByTestId('truenas-services-stale-notice')).toBeInTheDocument();
    expect(
      screen.getByText('SMB').closest('tr')?.querySelector('[data-truenas-service-state-note]'),
    ).toBeNull();

    batch(() => {
      setStore(
        'systems',
        reconcile([
          makeSystem({
            id: 'sys-error',
            name: 'nas-error',
            displayName: 'nas-error',
            sourceStatus: { truenas: { status: 'online' } },
            truenas: {
              hostname: 'nas-error',
              services: [{ id: '1', service: 'smb', enabled: true, state: 'RUNNING' }],
            },
          }),
          makeSystem({
            id: 'sys-stale',
            name: 'nas-quiet',
            displayName: 'nas-quiet',
            sourceStatus: { truenas: { status: 'online' } },
            truenas: {
              hostname: 'nas-quiet',
              services: [{ id: '2', service: 'nfs', enabled: true, state: 'RUNNING' }],
            },
          }),
          freshSystem,
        ]),
      );
    });
    expect(screen.queryByTestId('truenas-services-collection-notice')).not.toBeInTheDocument();
    expect(screen.queryByTestId('truenas-services-stale-notice')).not.toBeInTheDocument();
  });

  it('omits service freshness banners when all TrueNAS services are current', () => {
    const rows = buildTrueNASServiceRows([
      makeSystem({ sourceStatus: { truenas: { status: 'online' } } }),
    ]);

    render(() => (
      <TrueNASServicesTable
        services={rows}
        emptyIcon={<span />}
        emptyTitle="No services"
        emptyDescription="No services"
      />
    ));

    expect(screen.queryByTestId('truenas-services-collection-notice')).not.toBeInTheDocument();
    expect(screen.queryByTestId('truenas-services-stale-notice')).not.toBeInTheDocument();
  });
});
