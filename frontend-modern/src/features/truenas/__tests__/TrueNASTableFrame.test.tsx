import { fireEvent, render, screen } from '@solidjs/testing-library';
import { createSignal } from 'solid-js';
import { expect, it, vi } from 'vitest';
import { createPlatformTableFilterState } from '@/features/platformPage/sharedPlatformPage';
import { TrueNASTableFrame } from '../TrueNASTableFrame';

it('releases the status count mode after a selection and unmount', async () => {
  const [precounted, setPrecounted] = createSignal(false);
  const readPrecounted = vi.fn(precounted);
  const [rows, setRows] = createSignal(['running', 'stopped']);
  const { unmount } = render(() => {
    const tableState = createPlatformTableFilterState({
      resources: rows,
      initialStatus: 'all' as 'all' | 'stopped',
      filter: (items, _, status) =>
        status === 'all' ? items : items.filter((item) => item === status),
    });
    return (
      <TrueNASTableFrame
        hasItems
        tableState={tableState}
        common={{ emptyIcon: null, emptyTitle: '', emptyDescription: '' }}
        searchPlaceholder="Search services"
        statusOptions={[
          { value: 'all', label: 'All', count: 2 },
          { value: 'stopped', label: 'Stopped', count: 1 },
        ]}
        precounted={readPrecounted()}
        rowNoun="services"
        title="Services"
        tableClass=""
        header={null}
        body={null}
      />
    );
  });

  await fireEvent.click(screen.getByRole('button', { name: 'Stopped, 1' }));
  expect(screen.getByText('1 of 2 services')).toBeInTheDocument();
  setRows(['running', 'running']);
  expect(screen.getByRole('button', { name: 'Stopped, 0' })).toHaveAttribute(
    'aria-pressed',
    'true',
  );
  await fireEvent.click(screen.getByRole('button', { name: 'Reset filters' }));
  expect(screen.getByRole('button', { name: 'All, 2' })).toHaveAttribute('aria-pressed', 'true');

  unmount();
  readPrecounted.mockClear();
  setPrecounted(true);
  expect(readPrecounted).not.toHaveBeenCalled();
});
