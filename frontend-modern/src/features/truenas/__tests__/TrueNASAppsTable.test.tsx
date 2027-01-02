import { cleanup, fireEvent, render, screen, within } from '@solidjs/testing-library';
import { batch } from 'solid-js';
import { createStore, reconcile } from 'solid-js/store';
import { afterEach, beforeAll, describe, expect, it, vi } from 'vitest';

import { TrueNASAppsTable } from '@/features/truenas/TrueNASAppsTable';
import type { Resource } from '@/types/resource';
import { observeServerClockSample, resetServerClockOffset } from '@/utils/relativeTimeClock';

vi.mock('@/stores/alertsActivation', () => ({
  useAlertsActivation: () => ({
    getMetricThresholds: () => null,
  }),
}));

beforeAll(() => {
  if (typeof globalThis.ResizeObserver === 'undefined') {
    globalThis.ResizeObserver = class {
      observe() {}
      unobserve() {}
      disconnect() {}
    } as typeof ResizeObserver;
  }
});

const makeApp = (id: string, state: string, overrides: Partial<Resource> = {}): Resource =>
  ({
    id,
    type: 'app-container',
    name: id,
    displayName: id,
    parentName: 'truenas-main',
    status: state === 'RUNNING' ? 'online' : state === 'STOPPED' ? 'offline' : 'degraded',
    platformType: 'truenas',
    platformScopes: ['truenas'],
    cpu: { current: 12 },
    memory: { used: 512 * 1024 * 1024, total: 2 * 1024 * 1024 * 1024 },
    truenas: {
      hostname: 'truenas-main',
      app: {
        id,
        name: id,
        state,
        humanVersion: '29.0.7',
        containerCount: 2,
      },
    },
    ...overrides,
  }) as Resource;

afterEach(() => {
  cleanup();
  resetServerClockOffset();
  vi.useRealTimers();
});

describe('TrueNASAppsTable', () => {
  it('labels stale running apps as Stale data, failed collections as Collection error, and preserves Crashed state', () => {
    const staleRunning = makeApp('nextcloud', 'RUNNING', {
      sourceStatus: { truenas: { status: 'stale' } },
    });
    const staleCrashed = makeApp('immich', 'CRASHED', {
      sourceStatus: { truenas: { status: 'error', error: 'WebSocket read timed out' } },
    });
    const recoveredRunning = makeApp('jellyfin', 'RUNNING', {
      sourceStatus: { truenas: { status: 'online' } },
      platformData: { sourceStatus: { truenas: { status: 'stale' } } },
    });

    const apps = [staleRunning, staleCrashed, recoveredRunning];
    const { container } = render(() => (
      <TrueNASAppsTable
        apps={apps}
        scope={apps}
        emptyIcon={<span />}
        emptyTitle="No apps"
        emptyDescription="No apps"
        showToolbar={false}
      />
    ));

    const row = (id: string) =>
      within(container.querySelector(`[data-truenas-app-row="${id}"]`) as HTMLElement);

    const nextcloudState = row('nextcloud')
      .getByText('Stale data')
      .closest('[data-truenas-app-state]');
    expect(nextcloudState).toHaveAttribute('data-truenas-app-state', 'warning');
    expect(nextcloudState).toHaveAttribute(
      'title',
      'Last reported Running · TrueNAS has not updated this recently',
    );
    expect(nextcloudState).not.toHaveTextContent('Running');

    const immichState = row('immich')
      .getByText('Crashed · Collection error')
      .closest('[data-truenas-app-state]');
    expect(immichState).toHaveAttribute('data-truenas-app-state', 'danger');
    // The label stacks under the name at every width: an inline name and
    // "Crashed · Collection error" share a 17% desktop column and both clip.
    expect(immichState?.parentElement).not.toHaveClass('sm:flex');
    expect(immichState?.parentElement?.firstElementChild).toHaveTextContent('immich');
    expect(immichState).toHaveAttribute(
      'title',
      'Last reported Crashed · TrueNAS collection error: WebSocket read timed out',
    );

    const jellyfinState = container.querySelector(
      '[data-truenas-app-row="jellyfin"] [data-truenas-app-state]',
    );
    expect(jellyfinState).toHaveAttribute('data-truenas-app-state', 'success');
    expect(jellyfinState).toHaveClass('sr-only');
    expect(screen.queryByText('Stale data')).toBeInTheDocument();
  });

  it('separates collection-failed and stale app banners with filter awareness, server-clock ages, and live recovery', async () => {
    vi.useFakeTimers();
    const serverNow = Date.parse('2026-12-15T17:00:00Z');
    vi.setSystemTime(serverNow + 60 * 60_000);
    observeServerClockSample(serverNow, { responseReceivedAtMs: serverNow + 60 * 60_000 });

    const errorApp = makeApp('immich', 'RUNNING', {
      parentId: 'sys-error',
      parentName: 'nas-error',
      truenas: {
        hostname: 'nas-error',
        app: { id: 'immich', name: 'immich', state: 'RUNNING', containerCount: 2 },
      },
      sourceStatus: {
        truenas: {
          status: 'error',
          error: 'API timeout',
          lastSeen: new Date(serverNow - 3 * 60 * 60_000).toISOString(),
        },
      },
    });
    const staleApp = makeApp('nextcloud', 'RUNNING', {
      parentId: 'sys-quiet',
      parentName: 'nas-quiet',
      truenas: {
        hostname: 'nas-quiet',
        app: { id: 'nextcloud', name: 'nextcloud', state: 'RUNNING', containerCount: 3 },
      },
      sourceStatus: {
        truenas: {
          status: 'stale',
          lastSeen: new Date(serverNow - 20 * 60_000).toISOString(),
        },
      },
    });
    const freshApp = makeApp('jellyfin', 'RUNNING', {
      sourceStatus: { truenas: { status: 'online' } },
    });
    const [store, setStore] = createStore<{ apps: Resource[] }>({
      apps: [errorApp, staleApp, freshApp],
    });

    render(() => (
      <TrueNASAppsTable
        apps={store.apps}
        scope={store.apps}
        emptyIcon={<span />}
        emptyTitle="No apps"
        emptyDescription="No apps"
      />
    ));

    const collectionNotice = screen.getByTestId('truenas-apps-collection-notice');
    expect(collectionNotice).toHaveAttribute('role', 'status');
    expect(collectionNotice).toHaveTextContent(
      'Some TrueNAS app collections failed. Affected app states, resource usage, container counts, and update indicators reflect the last successful TrueNAS poll because Pulse could not refresh TrueNAS app data. Check the affected TrueNAS connections in Settings.',
    );
    expect(screen.getByTestId('truenas-apps-collection-notice-detail')).toHaveTextContent(
      'Last TrueNAS reading: nas-error 3 hours ago.',
    );

    const staleNotice = screen.getByTestId('truenas-apps-stale-notice');
    expect(staleNotice).toHaveAttribute('role', 'status');
    expect(staleNotice).toHaveTextContent(
      'Some TrueNAS app readings are stale. Affected app states, resource usage, container counts, and update indicators reflect the last successful TrueNAS poll, not current conditions.',
    );
    expect(screen.getByTestId('truenas-apps-stale-notice-detail')).toHaveTextContent(
      'Last TrueNAS reading: nas-quiet 20 mins ago.',
    );

    await fireEvent.click(screen.getByRole('button', { name: /^Running/i }));
    expect(screen.queryByTestId('truenas-apps-collection-notice')).not.toBeInTheDocument();
    expect(screen.queryByTestId('truenas-apps-stale-notice')).not.toBeInTheDocument();

    await fireEvent.click(screen.getByRole('button', { name: /^Attention/i }));
    expect(screen.getByTestId('truenas-apps-collection-notice')).toBeInTheDocument();
    expect(screen.getByTestId('truenas-apps-stale-notice')).toBeInTheDocument();

    await fireEvent.click(screen.getByRole('button', { name: /^All/i }));
    const searchInput = screen.getByPlaceholderText('Search TrueNAS apps');
    await fireEvent.input(searchInput, { target: { value: 'immich' } });
    expect(screen.getByTestId('truenas-apps-collection-notice')).toBeInTheDocument();
    expect(screen.queryByTestId('truenas-apps-stale-notice')).not.toBeInTheDocument();

    await fireEvent.input(searchInput, { target: { value: 'nextcloud' } });
    expect(screen.queryByTestId('truenas-apps-collection-notice')).not.toBeInTheDocument();
    expect(screen.getByTestId('truenas-apps-stale-notice')).toBeInTheDocument();

    await fireEvent.input(searchInput, { target: { value: 'jellyfin' } });
    expect(screen.queryByTestId('truenas-apps-collection-notice')).not.toBeInTheDocument();
    expect(screen.queryByTestId('truenas-apps-stale-notice')).not.toBeInTheDocument();

    await fireEvent.input(searchInput, { target: { value: '' } });
    batch(() => {
      setStore(
        'apps',
        reconcile([
          makeApp('immich', 'RUNNING', { sourceStatus: { truenas: { status: 'online' } } }),
          makeApp('nextcloud', 'RUNNING', { sourceStatus: { truenas: { status: 'online' } } }),
          freshApp,
        ]),
      );
    });
    expect(screen.queryByTestId('truenas-apps-collection-notice')).not.toBeInTheDocument();
    expect(screen.queryByTestId('truenas-apps-stale-notice')).not.toBeInTheDocument();
  });

  it('omits app freshness banners when all TrueNAS apps are current', () => {
    const apps = [
      makeApp('jellyfin', 'RUNNING', { sourceStatus: { truenas: { status: 'online' } } }),
    ];

    render(() => (
      <TrueNASAppsTable
        apps={apps}
        scope={apps}
        emptyIcon={<span />}
        emptyTitle="No apps"
        emptyDescription="No apps"
      />
    ));

    expect(screen.queryByTestId('truenas-apps-collection-notice')).not.toBeInTheDocument();
    expect(screen.queryByTestId('truenas-apps-stale-notice')).not.toBeInTheDocument();
  });

  it('dims retained CPU, Memory, Containers, and Updates on stale/errored apps with live ages and clears on recovery', () => {
    vi.useFakeTimers();
    const serverNow = Date.parse('2026-12-15T17:00:00Z');
    vi.setSystemTime(serverNow);
    observeServerClockSample(serverNow, { responseReceivedAtMs: serverNow });

    const errorApp = makeApp('immich', 'RUNNING', {
      sourceStatus: {
        truenas: {
          status: 'error',
          error: 'API timeout',
          lastSeen: new Date(serverNow - 15 * 60_000).toISOString(),
        },
      },
    });
    const staleApp = makeApp('nextcloud', 'RUNNING', {
      sourceStatus: {
        truenas: {
          status: 'stale',
          lastSeen: new Date(serverNow - 25 * 60_000).toISOString(),
        },
      },
    });
    const liveApp = makeApp('jellyfin', 'RUNNING', {
      sourceStatus: {
        truenas: { status: 'online', lastSeen: new Date(serverNow - 10_000).toISOString() },
      },
    });

    const [store, setStore] = createStore<{ apps: Resource[] }>({
      apps: [errorApp, staleApp, liveApp],
    });

    const { container } = render(() => (
      <TrueNASAppsTable
        apps={store.apps}
        scope={store.apps}
        emptyIcon={<span />}
        emptyTitle="No apps"
        emptyDescription="No apps"
        showToolbar={false}
      />
    ));

    const immichRow = container.querySelector('[data-truenas-app-row="immich"]') as HTMLElement;
    expect(immichRow).toHaveAttribute('data-truenas-app-metrics-stale', 'true');
    expect(immichRow.querySelector('[data-truenas-app-state="warning"]')).toHaveTextContent(
      'Collection error · 15m',
    );
    expect(immichRow.querySelector('[data-cpu-reading="last-known"]')).toHaveClass(
      'last-known-reading',
    );
    expect(immichRow.querySelector('[data-cpu-reading="last-known"]')).toHaveTextContent(
      ', last known',
    );
    expect(immichRow.querySelector('[data-memory-reading="last-known"]')).toHaveClass(
      'last-known-reading',
    );
    expect(immichRow.querySelector('[data-containers-reading="last-known"]')).toHaveClass(
      'last-known-reading',
    );
    expect(immichRow.querySelector('[data-updates-reading="last-known"]')).toHaveClass(
      'last-known-reading',
    );

    const nextcloudRow = container.querySelector(
      '[data-truenas-app-row="nextcloud"]',
    ) as HTMLElement;
    expect(nextcloudRow).toHaveAttribute('data-truenas-app-metrics-stale', 'true');
    expect(nextcloudRow.querySelector('[data-truenas-app-state="warning"]')).toHaveTextContent(
      'Stale data · 25m',
    );

    const jellyfinRow = container.querySelector('[data-truenas-app-row="jellyfin"]') as HTMLElement;
    expect(jellyfinRow).not.toHaveAttribute('data-truenas-app-metrics-stale');
    expect(jellyfinRow.querySelector('[data-cpu-reading="last-known"]')).toBeNull();
    expect(jellyfinRow.querySelector('[data-memory-reading="last-known"]')).toBeNull();
    expect(jellyfinRow.querySelector('[data-containers-reading="last-known"]')).toBeNull();
    expect(jellyfinRow.querySelector('[data-updates-reading="last-known"]')).toBeNull();

    // Live recovery restores full opacity on immich.
    batch(() => {
      setStore(
        'apps',
        reconcile([
          makeApp('immich', 'RUNNING', { sourceStatus: { truenas: { status: 'online' } } }),
          staleApp,
          liveApp,
        ]),
      );
    });
    const recoveredImmich = container.querySelector(
      '[data-truenas-app-row="immich"]',
    ) as HTMLElement;
    expect(recoveredImmich).not.toHaveAttribute('data-truenas-app-metrics-stale');
    expect(recoveredImmich.querySelector('[data-cpu-reading="last-known"]')).toBeNull();
    expect(recoveredImmich.querySelector('[data-memory-reading="last-known"]')).toBeNull();
    expect(recoveredImmich.querySelector('[data-containers-reading="last-known"]')).toBeNull();
    expect(recoveredImmich.querySelector('[data-updates-reading="last-known"]')).toBeNull();
  });
});
