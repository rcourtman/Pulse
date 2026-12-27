interface BoundedIntegerInputOptions {
  min: number;
  max: number;
  /** The value to go back to when the field is left empty. */
  current: () => number;
  commit: (value: number) => void;
}

type NumberInputEvent = { currentTarget: HTMLInputElement };

/**
 * Handlers for a typed whole number with limits. Correcting the text on every
 * keystroke changes a number that is still being typed: clearing a field with
 * a minimum of 10 put "10" back, so typing 120 gave 1020. Only a value within
 * the limits is taken while typing. The rest is corrected on leaving the field.
 */
export function createBoundedIntegerInputHandlers(options: BoundedIntegerInputOptions) {
  return {
    onInput: (event: NumberInputEvent) => {
      const text = event.currentTarget.value;
      const value = Number(text);
      if (text !== '' && Number.isInteger(value) && value >= options.min && value <= options.max) {
        options.commit(value);
      }
    },
    onChange: (event: NumberInputEvent) => {
      const text = event.currentTarget.value;
      if (text !== '' && Number.isFinite(Number(text))) {
        const value = Math.min(options.max, Math.max(options.min, Math.floor(Number(text))));
        if (value !== options.current()) options.commit(value);
      }
      event.currentTarget.value = String(options.current());
    },
  };
}
