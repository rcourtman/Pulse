import { cleanup, fireEvent, render, screen, within } from '@solidjs/testing-library';
import { batch } from 'solid-js';
import { createStore, reconcile } from 'solid-js/store';
import { afterEach, describe, expect, it, vi } from 'vitest';

import { TrueNASNetworkSharesTable } from '@/features/truenas/TrueNASNetworkSharesTable';
import type { Resource } from '@/types/resource';
import { observeServerClockSample, resetServerClockOffset } from '@/utils/relativeTimeClock';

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
  resetServerClockOffset();
  vi.useRealTimers();
});

describe('TrueNASNetworkSharesTable', () => {
  it('labels a hidden SMB share, whose browsable flag Pulse leaves out when false', () => {
    const shares = [
      makeShare('open', {}, { readOnly: false, browsable: true }),
      makeShare('secret', {}, { readOnly: false }),
      makeShare('exported', {}, { protocol: 'nfs', readOnly: false }),
    ];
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
    const row = (id: string) => container.querySelector(`[data-truenas-share-row="${id}"]`);
    expect(row('open')).toHaveTextContent('Browsable');
    expect(row('secret')).toHaveTextContent('Hidden');
    expect(row('exported')).not.toHaveTextContent('Hidden');
  });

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

  it('separates collection-failed and stale share banners with filter awareness, server-clock ages, and live recovery', async () => {
    vi.useFakeTimers();
    const serverNow = Date.parse('2026-12-15T17:00:00Z');
    vi.setSystemTime(serverNow + 60 * 60_000);
    observeServerClockSample(serverNow, { responseReceivedAtMs: serverNow + 60 * 60_000 });

    const errorShare = makeShare('archive', {
      parentId: 'sys-error',
      parentName: 'nas-error',
      truenas: {
        hostname: 'nas-error',
        share: {
          id: 'archive',
          name: 'archive',
          protocol: 'smb',
          path: '/mnt/tank/archive',
          enabled: true,
        },
      },
      sourceStatus: {
        truenas: {
          status: 'unauthorized',
          lastSeen: new Date(serverNow - 4 * 60 * 60_000).toISOString(),
        },
      },
    });
    const staleShare = makeShare('media', {
      parentId: 'sys-quiet',
      parentName: 'nas-quiet',
      truenas: {
        hostname: 'nas-quiet',
        share: {
          id: 'media',
          name: 'media',
          protocol: 'nfs',
          path: '/mnt/tank/media',
          enabled: true,
        },
      },
      sourceStatus: {
        truenas: {
          status: 'stale',
          lastSeen: new Date(serverNow - 35 * 60_000).toISOString(),
        },
      },
    });
    const freshShare = makeShare('backups', {
      sourceStatus: { truenas: { status: 'online' } },
    });
    const [store, setStore] = createStore<{ shares: Resource[] }>({
      shares: [errorShare, staleShare, freshShare],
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

    const collectionNotice = screen.getByTestId('truenas-shares-collection-notice');
    expect(collectionNotice).toHaveAttribute('role', 'status');
    expect(collectionNotice).toHaveTextContent(
      'Some TrueNAS share collections failed. Affected share states, paths, access settings, and client rules reflect the last successful TrueNAS poll because Pulse could not refresh TrueNAS share data. Check the affected TrueNAS connections in Settings.',
    );
    expect(screen.getByTestId('truenas-shares-collection-notice-detail')).toHaveTextContent(
      'Last TrueNAS reading: nas-error 4 hours ago.',
    );

    const staleNotice = screen.getByTestId('truenas-shares-stale-notice');
    expect(staleNotice).toHaveAttribute('role', 'status');
    expect(staleNotice).toHaveTextContent(
      'Some TrueNAS share readings are stale. Affected share states, paths, access settings, and client rules reflect the last successful TrueNAS poll, not current conditions.',
    );
    expect(screen.getByTestId('truenas-shares-stale-notice-detail')).toHaveTextContent(
      'Last TrueNAS reading: nas-quiet 35 mins ago.',
    );

    await fireEvent.click(screen.getByRole('button', { name: /^Active/i }));
    expect(screen.queryByTestId('truenas-shares-collection-notice')).not.toBeInTheDocument();
    expect(screen.queryByTestId('truenas-shares-stale-notice')).not.toBeInTheDocument();

    await fireEvent.click(screen.getByRole('button', { name: /^Attention/i }));
    expect(screen.getByTestId('truenas-shares-collection-notice')).toBeInTheDocument();
    expect(screen.getByTestId('truenas-shares-stale-notice')).toBeInTheDocument();

    await fireEvent.click(screen.getByRole('button', { name: /^All/i }));
    const searchInput = screen.getByPlaceholderText('Search TrueNAS shares');
    await fireEvent.input(searchInput, { target: { value: 'archive' } });
    expect(screen.getByTestId('truenas-shares-collection-notice')).toBeInTheDocument();
    expect(screen.queryByTestId('truenas-shares-stale-notice')).not.toBeInTheDocument();

    await fireEvent.input(searchInput, { target: { value: 'media' } });
    expect(screen.queryByTestId('truenas-shares-collection-notice')).not.toBeInTheDocument();
    expect(screen.getByTestId('truenas-shares-stale-notice')).toBeInTheDocument();

    await fireEvent.input(searchInput, { target: { value: 'backups' } });
    expect(screen.queryByTestId('truenas-shares-collection-notice')).not.toBeInTheDocument();
    expect(screen.queryByTestId('truenas-shares-stale-notice')).not.toBeInTheDocument();

    await fireEvent.input(searchInput, { target: { value: '' } });
    batch(() => {
      setStore(
        'shares',
        reconcile([
          makeShare('archive', { sourceStatus: { truenas: { status: 'online' } } }),
          makeShare('media', { sourceStatus: { truenas: { status: 'online' } } }),
          freshShare,
        ]),
      );
    });
    expect(screen.queryByTestId('truenas-shares-collection-notice')).not.toBeInTheDocument();
    expect(screen.queryByTestId('truenas-shares-stale-notice')).not.toBeInTheDocument();
  });

  it('omits share freshness banners when all TrueNAS shares are current', () => {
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

    expect(screen.queryByTestId('truenas-shares-collection-notice')).not.toBeInTheDocument();
    expect(screen.queryByTestId('truenas-shares-stale-notice')).not.toBeInTheDocument();
  });
});
