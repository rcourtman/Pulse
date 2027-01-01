import { onCleanup } from 'solid-js';

const FOCUSABLE =
  'a[href],button:not([disabled]),summary,[tabindex]:not([tabindex="-1"]):not(input):not(select):not(textarea)';

const isVisible = (element: HTMLElement) => element.checkVisibility?.() ?? true;

const firstFocusable = (root: Node): HTMLElement | undefined => {
  if (!(root instanceof HTMLElement)) return undefined;
  if (root.matches(FOCUSABLE) && isVisible(root)) return root;
  return Array.from(root.querySelectorAll<HTMLElement>(FOCUSABLE)).find(isVisible);
};

const search = (start: Node | null, next: (node: Node) => Node | null) => {
  for (let node = start; node; node = next(node)) {
    const found = firstFocusable(node);
    if (found) return found;
  }
  return undefined;
};

const before = (node: Node | null) => search(node, (current) => current.previousSibling);
const after = (node: Node | null) => search(node, (current) => current.nextSibling);

/** A ref for the control to start from in something that opens in place, such as Cancel in a confirmation. */
export const focusWhenShown = (element: HTMLElement) =>
  queueMicrotask(() => {
    if (element.isConnected) element.focus();
  });

/** A ref for a form that opens in place, to start at its first field. */
export const focusFirstField = (form: HTMLFormElement) =>
  queueMicrotask(() => {
    if (form.isConnected) form.querySelector<HTMLElement>('input,select,textarea')?.focus();
  });

/** Shows the rest of a list and continues at the first row that was hidden, as the button goes away. */
export const showRest = (list: HTMLElement | undefined, show: () => void) => {
  const index = list?.children.length ?? 0;
  show();
  queueMicrotask(() => {
    const row = list?.children[index];
    if (row) firstFocusable(row)?.focus({ preventScroll: true });
  });
};

const removalOf = (records: MutationRecord[], node: Node) =>
  records.find((record) => Array.from(record.removedNodes).some((gone) => gone.contains(node)));

/**
 * Keeps the keyboard in place when a save or a refresh removes, moves or
 * disables the control that has focus. Without this the browser drops focus to
 * the page, and a screen reader loses its place.
 *
 * Use it as a ref. It acts only when nothing else took focus, and never moves
 * to a text field on its own, which would open the keyboard on a phone.
 */
export function rescueFocus(root: HTMLElement) {
  if (typeof MutationObserver === 'undefined') return;
  let last: HTMLElement | undefined;
  let wasDisabled = false;
  let timer: ReturnType<typeof setTimeout> | undefined;

  const onFocusIn = (event: FocusEvent) => {
    const target = event.target;
    last = target instanceof HTMLElement && root.contains(target) ? target : undefined;
    wasDisabled = false;
  };
  // A press elsewhere on the page gives focus up on purpose.
  const onPointerDown = (event: Event) => {
    if (last && !(event.target instanceof Node && last.contains(event.target))) last = undefined;
  };

  // Let a handler that knows better move focus first.
  const focusLater = (lost: HTMLElement, find: () => HTMLElement | undefined) => {
    clearTimeout(timer);
    timer = setTimeout(() => {
      if (last !== lost || document.activeElement !== document.body) return;
      find()?.focus({ preventScroll: true });
    }, 0);
  };

  const observer = new MutationObserver((records) => {
    const lost = last;
    if (!lost) return;
    if (root.contains(lost)) {
      if (lost.matches(':disabled')) {
        wasDisabled = true;
      } else if (wasDisabled || removalOf(records, lost)) {
        wasDisabled = false;
        focusLater(lost, () => lost);
      }
      return;
    }
    // The control can go inside something that is then removed as well.
    let removal = removalOf(records, lost);
    while (removal && !root.contains(removal.target)) removal = removalOf(records, removal.target);
    if (!removal) return;
    const { target, previousSibling, nextSibling } = removal;
    const replacement = Array.from(removal.addedNodes);
    const parents: Node[] = [];
    for (let node: Node | null = target; node && node !== root; node = node.parentNode) {
      parents.push(node);
    }
    focusLater(lost, () => {
      let found = replacement.map(firstFocusable).find(Boolean);
      found ??= before(previousSibling) ?? after(nextSibling);
      for (const parent of parents) {
        if (found) break;
        if (root.contains(parent)) {
          found = before(parent.previousSibling) ?? after(parent.nextSibling);
        }
      }
      return found;
    });
  });

  document.addEventListener('focusin', onFocusIn);
  document.addEventListener('pointerdown', onPointerDown, true);
  observer.observe(root, {
    childList: true,
    subtree: true,
    attributes: true,
    attributeFilter: ['disabled'],
  });
  onCleanup(() => {
    clearTimeout(timer);
    observer.disconnect();
    document.removeEventListener('focusin', onFocusIn);
    document.removeEventListener('pointerdown', onPointerDown, true);
  });
}
