import { onCleanup } from 'solid-js';

const SEARCH_FIELD_SELECTOR = 'input[placeholder^="Search"]';

const findSearchFieldFor = (element: Element): HTMLInputElement | undefined => {
  for (let scope = element.parentElement; scope; scope = scope.parentElement) {
    const fields = Array.from(scope.querySelectorAll<HTMLInputElement>(SEARCH_FIELD_SELECTOR));
    if (fields.length === 0) continue;
    // A page can hold several tables, each below its own search field.
    const preceding = fields.filter(
      (field) => element.compareDocumentPosition(field) & Node.DOCUMENT_POSITION_PRECEDING,
    );
    return preceding.at(-1) ?? fields[0];
  }
  return undefined;
};

/**
 * Ref for a "no matches" message that holds its own Reset filters button.
 * Resetting removes the button, so a keyboard press moves focus to the table's
 * search field. A tap or click leaves focus alone: it must not open the
 * on-screen keyboard.
 */
export const returnFocusToSearchField = (element: HTMLElement): void => {
  let searchField: HTMLInputElement | undefined;
  element.addEventListener(
    'click',
    (event) => {
      searchField = event.detail === 0 ? findSearchFieldFor(element) : undefined;
    },
    true,
  );
  onCleanup(() => {
    const field = searchField;
    if (!field) return;
    queueMicrotask(() => {
      const active = document.activeElement;
      if (field.isConnected && (!active || active === document.body)) {
        field.focus({ preventScroll: true });
      }
    });
  });
};
