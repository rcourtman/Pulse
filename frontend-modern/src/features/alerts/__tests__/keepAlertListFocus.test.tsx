import { cleanup, fireEvent, render, screen, waitFor } from '@solidjs/testing-library';
import { For, createSignal } from 'solid-js';
import { afterEach, describe, expect, it } from 'vitest';
import { keepAlertListFocus } from '../keepAlertListFocus';

afterEach(cleanup);

function renderList() {
  const [alerts, setAlerts] = createSignal(['disk', 'cpu', 'memory']);
  render(() => (
    <div ref={keepAlertListFocus} tabIndex={-1} data-testid="list">
      <For each={alerts()}>
        {(name) => (
          <div data-alert-row="open">
            <button type="button">More about {name}</button>
            <button
              type="button"
              data-alert-acknowledge
              onClick={() => setAlerts((all) => all.filter((item) => item !== name))}
            >
              Acknowledge {name}
            </button>
          </div>
        )}
      </For>
    </div>
  ));
  return setAlerts;
}

const acknowledge = (name: string) => {
  const button = screen.getByRole('button', { name: `Acknowledge ${name}` });
  button.focus();
  fireEvent.click(button);
};

describe('keepAlertListFocus', () => {
  it('moves to the alert that takes the place of an acknowledged one', async () => {
    renderList();
    acknowledge('cpu');
    await waitFor(() =>
      expect(screen.getByRole('button', { name: 'More about memory' })).toHaveFocus(),
    );
    acknowledge('memory');
    await waitFor(() =>
      expect(screen.getByRole('button', { name: 'More about disk' })).toHaveFocus(),
    );
    acknowledge('disk');
    await waitFor(() => expect(screen.getByTestId('list')).toHaveFocus());
  });

  it('leaves focus alone when another alert goes away', async () => {
    const setAlerts = renderList();
    const button = screen.getByRole('button', { name: 'More about memory' });
    button.focus();
    setAlerts(['memory']);
    await Promise.resolve();
    expect(button).toHaveFocus();
  });

  it('does not take focus when nothing in the list had it', async () => {
    const setAlerts = renderList();
    setAlerts(['disk']);
    await Promise.resolve();
    expect(document.body).toHaveFocus();
  });
});
