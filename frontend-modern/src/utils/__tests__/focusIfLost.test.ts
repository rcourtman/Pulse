import { afterEach, describe, expect, it } from 'vitest';
import { focusIfLost, keepButtonFocus } from '../focusIfLost';

const button = (name: string) => {
  const element = document.createElement('button');
  element.textContent = name;
  document.body.append(element);
  return element;
};

afterEach(() => document.body.replaceChildren());

describe('focusIfLost', () => {
  it('focuses the target only when nothing else has focus', async () => {
    const target = button('target');
    const other = button('other');
    other.focus();
    focusIfLost(() => target);
    await Promise.resolve();
    expect(other).toHaveFocus();
    other.remove();
    focusIfLost(() => target);
    await Promise.resolve();
    expect(target).toHaveFocus();
  });

  it('returns to the button after its action, or to the fallback when it has gone', async () => {
    const used = button('used');
    const fallback = button('fallback');
    used.focus();
    await keepButtonFocus(used, async () => used.blur());
    await Promise.resolve();
    expect(used).toHaveFocus();
    await keepButtonFocus(
      used,
      () => used.remove(),
      () => fallback,
    );
    await Promise.resolve();
    expect(fallback).toHaveFocus();
  });
});
