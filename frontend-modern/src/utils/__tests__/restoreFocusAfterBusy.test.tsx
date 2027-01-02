import { cleanup, fireEvent, render, screen, waitFor } from '@solidjs/testing-library';
import { createSignal, Show } from 'solid-js';
import { afterEach, describe, expect, it } from 'vitest';
import { focusFirstEmptyRequired, restoreFocusAfterBusy } from '../focusIfLost';

const renderForm = (options: { removeWhenDone?: boolean } = {}) => {
  const [busy, setBusy] = createSignal(false);
  const [done, setDone] = createSignal(false);
  render(() => {
    let fallback: HTMLInputElement | undefined;
    restoreFocusAfterBusy(busy, () => fallback);
    return (
      <>
        <input ref={fallback} aria-label="Name" />
        <Show when={!(options.removeWhenDone && done())}>
          <button type="button" disabled={busy()} onClick={() => setBusy(true)}>
            Test
          </button>
        </Show>
      </>
    );
  });
  const button = screen.getByRole('button', { name: 'Test' });
  button.focus();
  fireEvent.click(button);
  // Browsers drop focus from a disabled button. jsdom does not.
  button.removeAttribute('disabled');
  button.blur();
  button.setAttribute('disabled', '');
  return {
    button,
    finish: () => {
      setDone(true);
      setBusy(false);
    },
  };
};

describe('restoreFocusAfterBusy', () => {
  afterEach(cleanup);

  it('returns to the pressed button once it can be used again', async () => {
    const { button, finish } = renderForm();
    expect(document.body).toHaveFocus();
    finish();
    await waitFor(() => expect(button).toHaveFocus());
  });

  it('goes to the fallback when the pressed button is gone', async () => {
    const { finish } = renderForm({ removeWhenDone: true });
    finish();
    await waitFor(() => expect(screen.getByRole('textbox', { name: 'Name' })).toHaveFocus());
  });

  it('leaves focus alone when the person has moved on', async () => {
    const { button, finish } = renderForm();
    screen.getByRole('textbox', { name: 'Name' }).focus();
    finish();
    await Promise.resolve();
    expect(screen.getByRole('textbox', { name: 'Name' })).toHaveFocus();
    expect(button).not.toHaveFocus();
  });
});

describe('focusFirstEmptyRequired', () => {
  afterEach(cleanup);

  it('goes to the first required field that is empty', () => {
    let form: HTMLDivElement | undefined;
    render(() => (
      <div ref={form}>
        <input aria-label="Name" />
        <input aria-label="Host" aria-required="true" value="nas.local" />
        <input aria-label="Username" aria-required="true" value=" " />
        <input aria-label="Password" aria-required="true" />
      </div>
    ));
    focusFirstEmptyRequired(form);
    expect(screen.getByRole('textbox', { name: 'Username' })).toHaveFocus();
  });
});
