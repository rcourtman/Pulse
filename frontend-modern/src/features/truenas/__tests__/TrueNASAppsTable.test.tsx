import { cleanup, fireEvent, render, screen, within } from '@solidjs/testing-library';
import { batch } from 'solid-js';
import { createStore, reconcile } from 'solid-js/store';
import { afterEach, beforeAll, describe, expect, it, vi } from 'vitest';

import { TrueNASAppsTable } from '@/features/truenas/TrueNASAppsTable';
import type { Resource } from '@/types/resource';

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

  it('shows a filter-aware stale-readings banner for stale apps and clears on live recovery', async () => {
    const staleApp = makeApp('nextcloud', 'RUNNING', {
      sourceStatus: { truenas: { status: 'stale' } },
    });
    const freshApp = makeApp('jellyfin', 'RUNNING', {
      sourceStatus: { truenas: { status: 'online' } },
    });
    const [store, setStore] = createStore<{ apps: Resource[] }>({
      apps: [staleApp, freshApp],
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

    const notice = screen.getByTestId('truenas-apps-stale-notice');
    expect(notice).toHaveAttribute('role', 'status');
    expect(notice).toHaveTextContent(
      'Some TrueNAS app readings are stale. Affected app states, resource usage, container counts, and update indicators reflect the last successful TrueNAS poll, not current conditions.',
    );

    await fireEvent.click(screen.getByRole('button', { name: /^Running/i }));
    expect(screen.queryByTestId('truenas-apps-stale-notice')).not.toBeInTheDocument();

    await fireEvent.click(screen.getByRole('button', { name: /^Attention/i }));
    expect(screen.getByTestId('truenas-apps-stale-notice')).toBeInTheDocument();

    await fireEvent.click(screen.getByRole('button', { name: /^All/i }));
    const searchInput = screen.getByPlaceholderText('Search TrueNAS apps');
    await fireEvent.input(searchInput, { target: { value: 'jellyfin' } });
    expect(screen.queryByTestId('truenas-apps-stale-notice')).not.toBeInTheDocument();
    await fireEvent.input(searchInput, { target: { value: 'nonexistent-app' } });
    expect(screen.queryByTestId('truenas-apps-stale-notice')).not.toBeInTheDocument();
    await fireEvent.input(searchInput, { target: { value: '' } });
    expect(screen.getByTestId('truenas-apps-stale-notice')).toBeInTheDocument();

    batch(() => {
      setStore(
        'apps',
        reconcile([
          makeApp('nextcloud', 'RUNNING', { sourceStatus: { truenas: { status: 'online' } } }),
          freshApp,
        ]),
      );
    });
    expect(screen.queryByTestId('truenas-apps-stale-notice')).not.toBeInTheDocument();
  });

  it('omits the stale-readings banner when all TrueNAS apps are current', () => {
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

    expect(screen.queryByTestId('truenas-apps-stale-notice')).not.toBeInTheDocument();
  });
});
