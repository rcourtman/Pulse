import { cleanup, fireEvent, render, screen } from '@solidjs/testing-library';
import { Show, createSignal } from 'solid-js';
import { afterEach, describe, expect, it } from 'vitest';

import { PlatformTableEmptyState } from '../sharedPlatformPage';

afterEach(cleanup);

const renderFilteredTable = () =>
  render(() => {
    const [query, setQuery] = createSignal('zzz');
    return (
      <div>
        <input placeholder="Search nodes" value={query()} />
        <Show when={query()} fallback={<p>All nodes</p>}>
          <PlatformTableEmptyState
            title="No nodes match"
            description="Change the search."
            actions={<button onClick={() => setQuery('')}>Reset filters</button>}
          />
        </Show>
      </div>
    );
  });

describe('returnFocusToSearchField', () => {
  it('moves keyboard focus to the search field when the reset button goes away', async () => {
    renderFilteredTable();
    const reset = screen.getByRole('button', { name: 'Reset filters' });
    reset.focus();
    await fireEvent.click(reset, { detail: 0 });
    expect(screen.getByText('All nodes')).toBeInTheDocument();
    expect(screen.getByPlaceholderText('Search nodes')).toHaveFocus();
  });

  it('leaves focus alone after a pointer press', async () => {
    renderFilteredTable();
    await fireEvent.click(screen.getByRole('button', { name: 'Reset filters' }), { detail: 1 });
    expect(screen.getByText('All nodes')).toBeInTheDocument();
    expect(screen.getByPlaceholderText('Search nodes')).not.toHaveFocus();
  });
});
