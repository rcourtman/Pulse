import { createSignal } from 'solid-js';
import { cleanup, fireEvent, render, screen } from '@solidjs/testing-library';
import { afterEach, describe, expect, it, vi } from 'vitest';
import type { StorageGroupedRecords } from '../useStorageModel';
import { StorageGroupRow } from '../StorageGroupRow';

const makeGroup = (): StorageGroupedRecords => ({
  key: 'tower',
  items: [{ id: 'pool-1' }, { id: 'pool-2' }] as any[],
  stats: {
    totalBytes: 1000,
    usedBytes: 400,
    usagePercent: 40,
    byHealth: {
      healthy: 1,
      warning: 1,
      critical: 1,
      offline: 1,
      unknown: 1,
    },
  },
});

afterEach(() => {
  cleanup();
});

describe('StorageGroupRow', () => {
  it('renders grouped health dots from the canonical storage health presentation', () => {
    const onToggle = vi.fn();
    const { container } = render(() => (
      <table>
        <tbody>
          <StorageGroupRow
            group={makeGroup()}
            summaryGroupId={null}
            expanded={false}
            onToggle={onToggle}
          />
        </tbody>
      </table>
    ));

    expect(screen.getByText('tower')).toBeInTheDocument();
    expect(screen.getByText('tower').closest('tr')).toHaveClass('grouped-table-row');
    expect(screen.getByText('2 storage items')).toBeInTheDocument();
    expect(container.querySelector('[data-group-usage-reading]')).toHaveTextContent('40%');
    expect(container.querySelector('.bg-green-500')).toBeInTheDocument();
    expect(container.querySelector('.bg-yellow-500')).toBeInTheDocument();
    expect(container.querySelector('.bg-red-500')).toBeInTheDocument();
    expect(container.querySelector('.bg-slate-400')).toBeInTheDocument();
    expect(container.querySelector('.bg-slate-300')).toBeInTheDocument();
  });

  it('lets the whole group row own disclosure and nothing else', () => {
    const onToggle = vi.fn();

    render(() => (
      <table>
        <tbody>
          <StorageGroupRow
            group={makeGroup()}
            summaryGroupId="storage:node:tower"
            expanded={false}
            onToggle={onToggle}
          />
        </tbody>
      </table>
    ));

    const row = screen.getByText('tower').closest('tr');
    expect(row).not.toBeNull();
    if (!row) {
      return;
    }
    expect(row).toHaveAttribute('data-summary-group-id', 'storage:node:tower');
    expect(row).not.toHaveAttribute('data-summary-row-active');
    expect(row).not.toHaveAttribute('data-summary-group-series-count');
    expect(
      screen.queryByRole('button', {
        name: 'Pin summary scope for tower',
      }),
    ).not.toBeInTheDocument();

    fireEvent.click(row);
    expect(onToggle).toHaveBeenCalledTimes(1);

    const toggleButton = screen.getByRole('button', { name: 'Expand tower' });
    expect(toggleButton).toHaveClass('sr-only');
    expect(toggleButton).toHaveClass('sm:not-sr-only');
    fireEvent.click(toggleButton);
    expect(onToggle).toHaveBeenCalledTimes(2);
  });

  it('dims group aggregate usage only when every pool in the group is stale', () => {
    const staleGroup: StorageGroupedRecords = {
      ...makeGroup(),
      items: [
        { id: 'pool-1', freshness: 'stale', freshnessWarning: 'collection' },
        { id: 'pool-2', freshness: 'stale', freshnessWarning: 'collection' },
      ] as any[],
    };

    const [group, setGroup] = createSignal(staleGroup);
    const { container } = render(() => (
      <table>
        <tbody>
          <StorageGroupRow
            group={group()}
            summaryGroupId={null}
            expanded={false}
            onToggle={() => {}}
          />
        </tbody>
      </table>
    ));

    expect(screen.getByText('2 stale')).toBeVisible();
    expect(container.querySelector('[data-usage-reading="last-known"]')).toHaveClass(
      'last-known-reading',
    );
    const label = container.querySelector('[data-group-usage-reading="last-known"]');
    expect(label).toHaveAttribute(
      'title',
      'Poll failed. Retained last-known storage values for every item in this group.',
    );
    expect(label).toHaveClass('last-known-reading');
    expect(label).toHaveTextContent('40%, last known');

    const recovered = makeGroup();
    setGroup({ ...recovered, items: [staleGroup.items[0], recovered.items[1]] });
    expect(screen.getByText('1 stale')).toBeVisible();
    const mixed = container.querySelector('[data-usage-reading="mixed"]');
    expect(mixed).not.toHaveClass('last-known-reading');
    expect(container.querySelector('[data-group-usage-reading="mixed"]')).toHaveTextContent('40%');
    fireEvent.mouseEnter(mixed!.firstElementChild!, { clientX: 120, clientY: 80 });
    expect(screen.getByTestId('storage-bar-stale-note')).toHaveTextContent(
      'Some readings are stale.',
    );

    setGroup(recovered);
    expect(screen.queryByText('1 stale')).not.toBeInTheDocument();
    expect(screen.queryByTestId('storage-bar-stale-note')).not.toBeInTheDocument();
    expect(container.querySelector('[data-usage-reading="current"]')).toBeInTheDocument();
  });
});
