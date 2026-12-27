import { cleanup, fireEvent, render, screen } from '@solidjs/testing-library';
import { createSignal } from 'solid-js';
import { afterEach, describe, expect, it } from 'vitest';
import { createBoundedIntegerInputHandlers } from '../boundedIntegerInput';

function renderInput(initial: number) {
  const [value, setValue] = createSignal(initial);
  const handlers = createBoundedIntegerInputHandlers({
    min: 10,
    max: 3600,
    current: value,
    commit: setValue,
  });
  render(() => (
    <input
      aria-label="Seconds"
      type="number"
      value={value()}
      onInput={handlers.onInput}
      onChange={handlers.onChange}
    />
  ));
  const input = screen.getByLabelText<HTMLInputElement>('Seconds');
  const type = (text: string) => {
    for (const character of text) {
      fireEvent.input(input, { target: { value: input.value + character } });
    }
  };
  const clear = () => fireEvent.input(input, { target: { value: '' } });
  return { value, input, type, clear };
}

describe('createBoundedIntegerInputHandlers', () => {
  afterEach(cleanup);

  it('keeps the typed number after the field is cleared', () => {
    const { value, input, type, clear } = renderInput(30);
    clear();
    expect(input.value).toBe('');
    type('120');
    fireEvent.change(input);
    expect(input.value).toBe('120');
    expect(value()).toBe(120);
  });

  it.each([
    ['5', 10],
    ['9999', 3600],
    ['45.7', 45],
  ])('corrects %s to %i on leaving the field', (typed, expected) => {
    const { value, input } = renderInput(30);
    fireEvent.input(input, { target: { value: typed } });
    fireEvent.change(input);
    expect(value()).toBe(expected);
    expect(input.value).toBe(String(expected));
  });

  it('restores the current value when the field is left empty', () => {
    const { value, input, clear } = renderInput(30);
    clear();
    fireEvent.change(input);
    expect(value()).toBe(30);
    expect(input.value).toBe('30');
  });
});
