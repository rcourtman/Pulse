import { cleanup, render, screen } from '@solidjs/testing-library';
import { createSignal, For, Show } from 'solid-js';
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest';
import { rescueFocus, showRest } from '../focusRescue';

const tick = () => new Promise((resolve) => setTimeout(resolve, 5));
// The first tick lets the change be noticed, which starts the timer that moves
// focus. The second starts after that timer, so it always ends later.
const settle = async () => {
  await tick();
  await tick();
};

describe('rescueFocus', () => {
  afterEach(cleanup);

  function List() {
    const [rows, setRows] = createSignal(['one', 'two', 'three']);
    const [busy, setBusy] = createSignal(false);
    return (
      <div>
        <div ref={rescueFocus}>
          <ul>
            <For each={rows()}>
              {(row) => (
                <li>
                  <button type="button" disabled={busy()}>
                    {row}
                  </button>
                </li>
              )}
            </For>
          </ul>
          <input aria-label="Name" />
        </div>
        <span data-testid="drop" ref={(el) => Object.assign(el, { drop: setRows, setBusy })} />
      </div>
    );
  }
  const controls = () =>
    screen.getByTestId('drop') as unknown as {
      drop: (rows: string[]) => void;
      setBusy: (busy: boolean) => void;
    };

  it('moves to the row before the one that was removed', async () => {
    render(() => <List />);
    screen.getByRole('button', { name: 'two' }).focus();
    controls().drop(['one', 'three']);
    await settle();
    expect(screen.getByRole('button', { name: 'one' })).toHaveFocus();
  });

  it('moves to the next row when the first was removed', async () => {
    render(() => <List />);
    screen.getByRole('button', { name: 'one' }).focus();
    controls().drop(['two', 'three']);
    await settle();
    expect(screen.getByRole('button', { name: 'two' })).toHaveFocus();
  });

  it('stays with a control that a refresh moved', async () => {
    render(() => <List />);
    screen.getByRole('button', { name: 'one' }).focus();
    controls().drop(['three', 'two', 'one']);
    await settle();
    expect(screen.getByRole('button', { name: 'one' })).toHaveFocus();
  });

  it('returns to a button once it can be used again', async () => {
    render(() => <List />);
    const button = screen.getByRole('button', { name: 'two' });
    button.focus();
    controls().setBusy(true);
    await settle();
    button.blur();
    controls().setBusy(false);
    await settle();
    expect(button).toHaveFocus();
  });

  it('leaves focus alone when it is somewhere else or was given up with a press', async () => {
    render(() => <List />);
    screen.getByRole('button', { name: 'two' }).focus();
    screen.getByLabelText('Name').focus();
    controls().drop(['one', 'three']);
    await settle();
    expect(screen.getByLabelText('Name')).toHaveFocus();

    const button = screen.getByRole('button', { name: 'three' });
    button.focus();
    document.body.dispatchEvent(new Event('pointerdown', { bubbles: true }));
    button.blur();
    controls().drop(['one']);
    await settle();
    expect(document.body).toHaveFocus();
  });
});

describe('showRest', () => {
  beforeEach(() => vi.useRealTimers());
  afterEach(cleanup);

  it('continues at the first row that was hidden', async () => {
    const rows = ['a', 'b', 'c', 'd'];
    render(() => {
      const [all, setAll] = createSignal(false);
      let list: HTMLUListElement | undefined;
      return (
        <div>
          <ul ref={list}>
            <For each={all() ? rows : rows.slice(0, 2)}>
              {(row) => (
                <li>
                  <button type="button">{row}</button>
                </li>
              )}
            </For>
          </ul>
          <Show when={!all()}>
            <button type="button" onClick={() => showRest(list, () => setAll(true))}>
              Show all
            </button>
          </Show>
        </div>
      );
    });
    screen.getByRole('button', { name: 'Show all' }).click();
    await settle();
    expect(screen.getByRole('button', { name: 'c' })).toHaveFocus();
  });
});
