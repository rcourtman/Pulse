import { cleanup, fireEvent, render, screen, within } from '@solidjs/testing-library';
import { batch } from 'solid-js';
import { createStore, reconcile } from 'solid-js/store';
import { afterEach, describe, expect, it } from 'vitest';

import { TrueNASNetworkSharesTable } from '@/features/truenas/TrueNASNetworkSharesTable';
import type { Resource } from '@/types/resource';

const makeShare = (
  id: string,
  overrides: Partial<Resource> = {},
  shareOverrides: Partial<NonNullable<NonNullable<Resource['truenas']>['share']>> = {},
): Resource =>
  ({
    id,
    type: 'network-share',
    name: id,
    displayName: id,
    parentName: 'truenas-main',
    status: 'online',
    platformType: 'truenas',
    platformScopes: ['truenas'],
    truenas: {
      hostname: 'truenas-main',
      share: {
        id,
        name: id,
        protocol: 'smb',
        path: `/mnt/tank/${id}`,
        enabled: true,
        ...shareOverrides,
      },
    },
    ...overrides,
  }) as Resource;

afterEach(() => {
  cleanup();
});

describe('TrueNASNetworkSharesTable', () => {
  it('distinguishes Locked shares from stale Active shares and clears staleness on live recovery', () => {
    const staleActive = makeShare('media', {
      sourceStatus: { truenas: { status: 'stale' } },
    });
    const freshLocked = makeShare('vault', {}, { locked: true });
    const staleLocked = makeShare(
      'archive',
      { sourceStatus: { truenas: { status: 'error', error: 'API timeout' } } },
      { locked: true },
    );
    const recoveredActive = makeShare('backups', {
      sourceStatus: { truenas: { status: 'online' } },
      platformData: { sourceStatus: { truenas: { status: 'stale' } } },
    });

    const shares = [staleActive, freshLocked, staleLocked, recoveredActive];
    const { container } = render(() => (
      <TrueNASNetworkSharesTable
        shares={shares}
        scope={shares}
        emptyIcon={<span />}
        emptyTitle="No shares"
        emptyDescription="No shares"
        showToolbar={false}
      />
    ));

    const desktopState = (id: string) =>
      container.querySelector(
        `[data-truenas-share-row="${id}"] [data-truenas-share-state]`,
      ) as HTMLElement;
    const phoneState = (id: string) =>
      container.querySelector(
        `[data-truenas-share-row="${id}"] [data-truenas-share-state-phone]`,
      ) as HTMLElement;

    expect(desktopState('media')).toHaveTextContent('Active');
    expect(desktopState('media')).toHaveTextContent('not updated');
    expect(desktopState('media')).toHaveAttribute('title', 'TrueNAS has not updated this recently');
    expect(phoneState('media')).toHaveTextContent('Stale data');
    expect(phoneState('media')).not.toHaveClass('sr-only');

    expect(desktopState('vault')).toHaveTextContent('Locked');
    expect(desktopState('vault')).not.toHaveTextContent('not updated');
    expect(desktopState('vault')).toHaveAttribute('title', 'Encrypted dataset is locked');
    expect(phoneState('vault')).toHaveTextContent('Locked');
    expect(phoneState('vault')).not.toHaveClass('sr-only');

    expect(desktopState('archive')).toHaveTextContent('Locked');
    expect(desktopState('archive')).toHaveTextContent('collection error');
    expect(desktopState('archive')).not.toHaveTextContent('not updated');
    expect(desktopState('archive')).toHaveAttribute(
      'title',
      'TrueNAS collection error: API timeout',
    );
    expect(phoneState('archive')).toHaveTextContent('Locked · Collection error');

    expect(desktopState('backups')).toHaveTextContent('Active');
    expect(desktopState('backups')).not.toHaveTextContent('not updated');
    expect(within(desktopState('backups')).queryByText('not updated')).toBeNull();
    expect(phoneState('backups')).toHaveClass('sr-only');
  });

  it('shows a filter-aware stale-readings banner for stale shares and clears on live recovery', async () => {
    const staleShare = makeShare('media', {
      sourceStatus: { truenas: { status: 'stale' } },
    });
    const freshShare = makeShare('backups', {
      sourceStatus: { truenas: { status: 'online' } },
    });
    const [store, setStore] = createStore<{ shares: Resource[] }>({
      shares: [staleShare, freshShare],
    });

    render(() => (
      <TrueNASNetworkSharesTable
        shares={store.shares}
        scope={store.shares}
        emptyIcon={<span />}
        emptyTitle="No shares"
        emptyDescription="No shares"
      />
    ));

    const notice = screen.getByTestId('truenas-shares-stale-notice');
    expect(notice).toHaveAttribute('role', 'status');
    expect(notice).toHaveTextContent(
      'Some TrueNAS share readings are stale. Affected share states, lock status, and access settings reflect the last successful TrueNAS poll, not current conditions.',
    );

    await fireEvent.click(screen.getByRole('button', { name: /^Active/i }));
    expect(screen.queryByTestId('truenas-shares-stale-notice')).not.toBeInTheDocument();

    await fireEvent.click(screen.getByRole('button', { name: /^Attention/i }));
    expect(screen.getByTestId('truenas-shares-stale-notice')).toBeInTheDocument();

    await fireEvent.click(screen.getByRole('button', { name: /^All/i }));
    const searchInput = screen.getByPlaceholderText('Search TrueNAS shares');
    await fireEvent.input(searchInput, { target: { value: 'backups' } });
    expect(screen.queryByTestId('truenas-shares-stale-notice')).not.toBeInTheDocument();
    await fireEvent.input(searchInput, { target: { value: 'no-share' } });
    expect(screen.queryByTestId('truenas-shares-stale-notice')).not.toBeInTheDocument();
    await fireEvent.input(searchInput, { target: { value: '' } });
    expect(screen.getByTestId('truenas-shares-stale-notice')).toBeInTheDocument();

    batch(() => {
      setStore(
        'shares',
        reconcile([
          makeShare('media', { sourceStatus: { truenas: { status: 'online' } } }),
          freshShare,
        ]),
      );
    });
    expect(screen.queryByTestId('truenas-shares-stale-notice')).not.toBeInTheDocument();
  });

  it('omits the stale-readings banner when all TrueNAS shares are current', () => {
    const shares = [makeShare('backups', { sourceStatus: { truenas: { status: 'online' } } })];

    render(() => (
      <TrueNASNetworkSharesTable
        shares={shares}
        scope={shares}
        emptyIcon={<span />}
        emptyTitle="No shares"
        emptyDescription="No shares"
      />
    ));

    expect(screen.queryByTestId('truenas-shares-stale-notice')).not.toBeInTheDocument();
  });
});
