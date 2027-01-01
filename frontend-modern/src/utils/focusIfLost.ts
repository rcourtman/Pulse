import { createEffect, on, type Accessor } from 'solid-js';

/** Call after an action that can remove the control in use. */
export function focusIfLost(target: () => HTMLElement | null | undefined) {
  queueMicrotask(() => {
    const active = document.activeElement;
    if (!active || active === document.body) target()?.focus();
  });
}

/**
 * Runs an action whose button is disabled meanwhile, which drops focus. Returns
 * to the button, or to the fallback when the button has gone.
 */
export async function keepButtonFocus(
  button: HTMLButtonElement,
  action: () => unknown,
  fallback?: () => HTMLElement | null | undefined,
) {
  await action();
  focusIfLost(() => (button.isConnected && !button.disabled ? button : fallback?.()));
}

/**
 * Browsers drop focus from a control that becomes disabled and do not give it
 * back. Call this with the signal that disables a form while it works, so the
 * person returns to the control they pressed instead of the top of the page.
 * `fallback` is where to go when the finished work removed that control.
 */
export function restoreFocusAfterBusy(
  busy: Accessor<boolean>,
  fallback?: Accessor<HTMLElement | null | undefined>,
) {
  let pressed: HTMLElement | null = null;
  createEffect(
    on(busy, (isBusy, wasBusy) => {
      if (isBusy && !wasBusy) {
        pressed = document.activeElement instanceof HTMLElement ? document.activeElement : null;
      } else if (!isBusy && wasBusy) {
        const target = pressed;
        pressed = null;
        focusIfLost(() => (target?.isConnected ? target : fallback?.()));
      }
    }),
  );
}

/** After a refused save, goes to the first required field that is still empty. */
export function focusFirstEmptyRequired(form: HTMLElement | undefined) {
  Array.from(form?.querySelectorAll<HTMLInputElement>('input[aria-required="true"]') ?? [])
    .find((field) => !field.value.trim())
    ?.focus();
}
