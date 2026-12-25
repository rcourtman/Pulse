import { cleanup, fireEvent, render, screen } from '@solidjs/testing-library';
import { afterEach, describe, expect, it, vi } from 'vitest';

import { TrueNASStorageTopologyTable } from '@/features/truenas/TrueNASStorageTopologyTable';
import type { Resource } from '@/types/resource';

// The capacity bar observes its container size; jsdom has no ResizeObserver,
// and this suite only asserts row order.
vi.mock('@/components/shared/responsive', () => ({
  ResponsiveMetricCell: (props: { type: string }) => (
    <div data-testid={`responsive-${props.type}-metric`} />
  ),
}));

const makeStorageResource = (overrides: Partial<Resource> & Pick<Resource, 'id'>): Resource =>
  ({
    type: 'storage',
    name: overrides.id,
    displayName: overrides.id,
    status: 'online',
    platformType: 'truenas',
    platformScopes: ['truenas'],
    sourceType: 'api',
    storage: { topology: 'dataset', platform: 'truenas' },
    ...overrides,
  }) as Resource;

// Two pools with root datasets so both levels of the topology are sortable:
// the pools against each other and the datasets within each pool's subtree.
const FIXTURE: Resource[] = [
  makeStorageResource({
    id: 'pool-alpha',
    name: 'alpha',
    displayName: 'alpha',
    disk: { current: 50 } as Resource['disk'],
    storage: { topology: 'pool', platform: 'truenas', path: 'alpha' },
  }),
  makeStorageResource({
    id: 'dataset-zeta',
    name: 'alpha/zeta',
    displayName: 'alpha/zeta',
    disk: { current: 10 } as Resource['disk'],
    storage: { topology: 'dataset', platform: 'truenas', path: '/mnt/alpha/zeta' },
  }),
  makeStorageResource({
    id: 'dataset-mike',
    name: 'alpha/mike',
    displayName: 'alpha/mike',
    disk: { current: 80 } as Resource['disk'],
    storage: { topology: 'dataset', platform: 'truenas', path: '/mnt/alpha/mike' },
  }),
  // No disk metric: must sink to the bottom of its sibling group when the
  // user sorts on Usage / Size.
  makeStorageResource({
    id: 'dataset-bravo',
    name: 'alpha/bravo',
    displayName: 'alpha/bravo',
    storage: { topology: 'dataset', platform: 'truenas', path: '/mnt/alpha/bravo' },
  }),
  makeStorageResource({
    id: 'pool-zulu',
    name: 'zulu',
    displayName: 'zulu',
    disk: { current: 70 } as Resource['disk'],
    storage: { topology: 'pool', platform: 'truenas', path: 'zulu' },
  }),
  makeStorageResource({
    id: 'dataset-data',
    name: 'zulu/data',
    displayName: 'zulu/data',
    disk: { current: 30 } as Resource['disk'],
    storage: { topology: 'dataset', platform: 'truenas', path: '/mnt/zulu/data' },
  }),
];

const renderTable = () =>
  render(() => (
    <TrueNASStorageTopologyTable
      resources={FIXTURE}
      scope={FIXTURE}
      emptyIcon={<span />}
      emptyTitle="No storage"
      emptyDescription="No storage"
      showToolbar={false}
    />
  ));

const visibleRowOrder = (container: HTMLElement): string[] =>
  Array.from(container.querySelectorAll('tr[data-truenas-storage-row]')).map(
    (row) => row.getAttribute('data-truenas-storage-row') ?? '',
  );

const headerFor = (label: string): HTMLElement => {
  const header = screen
    .getAllByRole('columnheader')
    .find((th) => th.textContent?.trim().startsWith(label));
  if (!header) throw new Error(`No column header labelled ${label}`);
  return header;
};

afterEach(() => {
  window.localStorage.clear();
  cleanup();
});

describe('TrueNASStorageTopologyTable user sorting', () => {
  it('sorts sibling groups without tearing subtrees from their pools', () => {
    const { container } = renderTable();

    // Built-in order: pools alphabetically, each with its datasets below it.
    expect(visibleRowOrder(container)).toEqual([
      'pool:pool-alpha',
      'dataset:dataset-bravo',
      'dataset:dataset-mike',
      'dataset:dataset-zeta',
      'pool:pool-zulu',
      'dataset:dataset-data',
    ]);

    fireEvent.click(headerFor('Resource'));
    expect(headerFor('Resource')).toHaveAttribute('aria-sort', 'ascending');
    expect(visibleRowOrder(container)).toEqual([
      'pool:pool-alpha',
      'dataset:dataset-bravo',
      'dataset:dataset-mike',
      'dataset:dataset-zeta',
      'pool:pool-zulu',
      'dataset:dataset-data',
    ]);

    // Descending re-orders the pools AND the datasets within each pool, but
    // every dataset stays directly below its own pool.
    fireEvent.click(headerFor('Resource'));
    expect(headerFor('Resource')).toHaveAttribute('aria-sort', 'descending');
    expect(visibleRowOrder(container)).toEqual([
      'pool:pool-zulu',
      'dataset:dataset-data',
      'pool:pool-alpha',
      'dataset:dataset-zeta',
      'dataset:dataset-mike',
      'dataset:dataset-bravo',
    ]);

    // Third click clears back to the built-in topology order.
    fireEvent.click(headerFor('Resource'));
    expect(headerFor('Resource')).not.toHaveAttribute('aria-sort');
    expect(visibleRowOrder(container)).toEqual([
      'pool:pool-alpha',
      'dataset:dataset-bravo',
      'dataset:dataset-mike',
      'dataset:dataset-zeta',
      'pool:pool-zulu',
      'dataset:dataset-data',
    ]);
  });

  it('sorts Usage / Size descending first with missing values last in each subtree', () => {
    const { container } = renderTable();

    fireEvent.click(headerFor('Usage'));
    expect(headerFor('Usage')).toHaveAttribute('aria-sort', 'descending');
    // Pools order on their own usage (zulu 70 > alpha 50); alpha's datasets
    // order 80 > 10 with the metric-less bravo sinking to the bottom of its
    // sibling group.
    expect(visibleRowOrder(container)).toEqual([
      'pool:pool-zulu',
      'dataset:dataset-data',
      'pool:pool-alpha',
      'dataset:dataset-mike',
      'dataset:dataset-zeta',
      'dataset:dataset-bravo',
    ]);
  });

  it('sorts Health by severity rank rather than label text', () => {
    const resources: Resource[] = [
      makeStorageResource({
        id: 'pool-alpha',
        name: 'alpha',
        displayName: 'alpha',
        storage: { topology: 'pool', platform: 'truenas', path: 'alpha' },
      }),
      makeStorageResource({
        id: 'dataset-healthy',
        name: 'alpha/healthy',
        displayName: 'alpha/healthy',
        storage: { topology: 'dataset', platform: 'truenas', path: '/mnt/alpha/healthy' },
      }),
      makeStorageResource({
        id: 'dataset-offline',
        name: 'alpha/offline',
        displayName: 'alpha/offline',
        status: 'offline',
        storage: { topology: 'dataset', platform: 'truenas', path: '/mnt/alpha/offline' },
      }),
      makeStorageResource({
        id: 'dataset-warning',
        name: 'alpha/warning',
        displayName: 'alpha/warning',
        status: 'warning',
        storage: { topology: 'dataset', platform: 'truenas', path: '/mnt/alpha/warning' },
      }),
    ];
    const { container } = render(() => (
      <TrueNASStorageTopologyTable
        resources={resources}
        scope={resources}
        emptyIcon={<span />}
        emptyTitle="No storage"
        emptyDescription="No storage"
        showToolbar={false}
      />
    ));

    // Alphabetical labels would put Healthy before Offline. Severity puts
    // Attention first, then Offline, with healthy rows last.
    fireEvent.click(screen.getByRole('columnheader', { name: /Health/ }));
    expect(screen.getByRole('columnheader', { name: /Health/ })).toHaveAttribute(
      'aria-sort',
      'ascending',
    );
    expect(visibleRowOrder(container)).toEqual([
      'pool:pool-alpha',
      'dataset:dataset-warning',
      'dataset:dataset-offline',
      'dataset:dataset-healthy',
    ]);

    fireEvent.click(screen.getByRole('columnheader', { name: /Health/ }));
    expect(screen.getByRole('columnheader', { name: /Health/ })).toHaveAttribute(
      'aria-sort',
      'descending',
    );
    expect(visibleRowOrder(container)).toEqual([
      'pool:pool-alpha',
      'dataset:dataset-healthy',
      'dataset:dataset-offline',
      'dataset:dataset-warning',
    ]);
  });

  it('persists the chosen sort across a remount', () => {
    const first = renderTable();
    fireEvent.click(headerFor('Resource'));
    fireEvent.click(headerFor('Resource'));
    expect(window.localStorage.getItem('truenasStorageSortKey')).toBe('resource');
    expect(window.localStorage.getItem('truenasStorageSortDirection')).toBe('desc');
    expect(visibleRowOrder(first.container)[0]).toBe('pool:pool-zulu');

    cleanup();

    const second = renderTable();
    expect(headerFor('Resource')).toHaveAttribute('aria-sort', 'descending');
    expect(visibleRowOrder(second.container)[0]).toBe('pool:pool-zulu');
  });

  it('says which system a pool is on when there are several', () => {
    const makeResource = (resource: Partial<Resource>): Resource =>
      ({
        displayName: resource.name,
        platformId: 'lab',
        platformType: 'truenas',
        sourceType: 'api',
        status: 'online',
        lastSeen: Date.now(),
        ...resource,
      }) as Resource;
    const pool = (nas: string) =>
      makeResource({
        id: `${nas}-tank`,
        type: 'storage',
        name: 'tank',
        displayName: 'tank',
        parentId: nas,
        parentName: nas,
        storage: { type: 'zfs-pool', topology: 'pool', platform: 'truenas' },
      });
    const system = (id: string) => makeResource({ id, type: 'agent', name: id });
    const show = (resources: Resource[]) =>
      render(() => (
        <TrueNASStorageTopologyTable
          resources={resources}
          scope={resources}
          emptyIcon={<span />}
          emptyTitle="No storage"
          emptyDescription="No storage"
          showToolbar={false}
        />
      ));
    const one = show([system('nas-a'), pool('nas-a')]);
    expect(one.container).not.toHaveTextContent('tank on');
    one.unmount();
    const two = show([system('nas-a'), pool('nas-a'), system('nas-b'), pool('nas-b')]);
    expect(two.container).toHaveTextContent('tank on nas-a');
    expect(two.container).toHaveTextContent('tank on nas-b');
  });
});
