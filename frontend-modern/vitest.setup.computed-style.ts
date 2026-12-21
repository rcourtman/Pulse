const INSTALLED_MARKER = Symbol.for('pulse.vitest.lazyJsdomComputedStyle');

// Fast-path style attribute guards. Any element whose inline style mentions
// the queried property, CSS `all`, or a CSS escape sequence falls back to
// JSDOM's native getComputedStyle so shorthand/cascade/syntax edge cases stay
// 100% identical to JSDOM.
const STYLE_DISPLAY_RE = /(?:display|\ball\b|\\)/i;
const STYLE_VISIBILITY_RE = /(?:visibility|\ball\b|\\)/i;
const STYLE_OPACITY_RE = /(?:opacity|\ball\b|\\)/i;

// Exact user-agent `display` values from JSDOM's bundled default-stylesheet.js
// (excluding conditional selectors handled explicitly below: `input[type="hidden"]`,
// `dialog:not([open])`, `ruby > rp`, `ruby > rt`, and `[hidden]`).
// Note: JSDOM's `default-stylesheet.js` has no `visibility` or `opacity` rules,
// and its leading `@namespace ...; html` rule does not match `<html>`, so `html`
// resolves to `""` in JSDOM and is deliberately omitted here.
const JSDOM_UA_DISPLAY: Record<string, string> = Object.assign(Object.create(null), {
  // display: none
  head: 'none',
  meta: 'none',
  title: 'none',
  link: 'none',
  style: 'none',
  script: 'none',
  datalist: 'none',
  param: 'none',
  noframes: 'none',
  template: 'none',
  // display: block
  body: 'block',
  p: 'block',
  div: 'block',
  layer: 'block',
  article: 'block',
  aside: 'block',
  footer: 'block',
  header: 'block',
  hgroup: 'block',
  main: 'block',
  nav: 'block',
  section: 'block',
  address: 'block',
  blockquote: 'block',
  figcaption: 'block',
  figure: 'block',
  center: 'block',
  hr: 'block',
  h1: 'block',
  h2: 'block',
  h3: 'block',
  h4: 'block',
  h5: 'block',
  h6: 'block',
  ul: 'block',
  menu: 'block',
  dir: 'block',
  ol: 'block',
  dd: 'block',
  dl: 'block',
  dt: 'block',
  form: 'block',
  legend: 'block',
  fieldset: 'block',
  optgroup: 'block',
  option: 'block',
  pre: 'block',
  xmp: 'block',
  plaintext: 'block',
  listing: 'block',
  frameset: 'block',
  frame: 'block',
  details: 'block',
  summary: 'block',
  // display: inline-block
  marquee: 'inline-block',
  textarea: 'inline-block',
  select: 'inline-block',
  button: 'inline-block',
  meter: 'inline-block',
  progress: 'inline-block',
  // display: inline
  q: 'inline',
  map: 'inline',
  area: 'inline',
  output: 'inline',
  // table / list display values
  table: 'table',
  thead: 'table-header-group',
  tbody: 'table-row-group',
  tfoot: 'table-footer-group',
  col: 'table-column',
  colgroup: 'table-column-group',
  tr: 'table-row',
  td: 'table-cell',
  th: 'table-cell',
  caption: 'table-caption',
  li: 'list-item',
});

type DocumentWithAdoptedSheets = Document & {
  adoptedStyleSheets?: readonly unknown[];
};

type WindowWithLazyMarker = Window &
  typeof globalThis & {
    [INSTALLED_MARKER]?: boolean;
  };

function fastDisplay(elt: Element, resolve: () => CSSStyleDeclaration): string {
  const styleAttr = elt.getAttribute('style');
  if (styleAttr !== null && STYLE_DISPLAY_RE.test(styleAttr)) {
    return resolve().display;
  }
  if (elt.hasAttribute('hidden')) {
    return 'none';
  }
  const tag = elt.localName;
  if (tag === 'input') {
    return elt.getAttribute('type')?.toLowerCase() === 'hidden' ? 'none' : 'inline-block';
  }
  if (tag === 'dialog') {
    return elt.hasAttribute('open') ? '' : 'none';
  }
  if (tag === 'rp') {
    return elt.parentElement?.localName === 'ruby' ? 'none' : '';
  }
  if (tag === 'rt') {
    return elt.parentElement?.localName === 'ruby' ? 'block' : '';
  }
  return JSDOM_UA_DISPLAY[tag] ?? '';
}

function fastVisibility(elt: Element, resolve: () => CSSStyleDeclaration): string {
  let current: Element | null = elt;
  while (current !== null) {
    const styleAttr = current.getAttribute('style');
    if (styleAttr !== null && STYLE_VISIBILITY_RE.test(styleAttr)) {
      return resolve().visibility;
    }
    current = current.parentElement;
  }
  return 'visible';
}

function fastOpacity(elt: Element, resolve: () => CSSStyleDeclaration): string {
  const styleAttr = elt.getAttribute('style');
  if (styleAttr !== null && STYLE_OPACITY_RE.test(styleAttr)) {
    return resolve().opacity;
  }
  return '';
}

/**
 * Wrap JSDOM's eager `window.getComputedStyle` so accessibility queries such as
 * `@testing-library/dom`'s `queryAllByRole`/`isInaccessible` (which only inspect
 * `display` and `visibility` with `css: false` and empty `document.styleSheets`)
 * do not pay to compute all 14 resolved CSS color/style properties on every
 * element. Any stylesheet, pseudo-element, matching inline style, or other
 * CSS property transparently delegates to native `window.getComputedStyle`.
 */
export function installLazyJsdomComputedStyle(win: Window): () => void {
  const markedWin = win as WindowWithLazyMarker;
  const nativeGetComputedStyle = win.getComputedStyle.bind(win);
  if (markedWin[INSTALLED_MARKER]) {
    return () => {};
  }
  markedWin[INSTALLED_MARKER] = true;

  const original = win.getComputedStyle;
  const wrapped: typeof win.getComputedStyle = function getComputedStyle(
    elt: Element,
    pseudoElt?: string | null,
  ): CSSStyleDeclaration {
    if (
      (pseudoElt !== undefined && pseudoElt !== null && pseudoElt !== '') ||
      !(elt instanceof markedWin.Element)
    ) {
      return nativeGetComputedStyle(elt, pseudoElt);
    }

    const doc = elt.ownerDocument as DocumentWithAdoptedSheets | null;
    if (
      !doc ||
      doc !== win.document ||
      doc.styleSheets.length > 0 ||
      (doc.adoptedStyleSheets && doc.adoptedStyleSheets.length > 0)
    ) {
      return nativeGetComputedStyle(elt, pseudoElt);
    }

    let resolved: CSSStyleDeclaration | null = null;
    const resolve = (): CSSStyleDeclaration => {
      if (resolved === null) {
        resolved = nativeGetComputedStyle(elt);
      }
      return resolved;
    };

    const getPropertyValue = (property: string): string => {
      if (resolved === null) {
        if (property === 'display') return fastDisplay(elt, resolve);
        if (property === 'visibility') return fastVisibility(elt, resolve);
        if (property === 'opacity') return fastOpacity(elt, resolve);
      }
      return resolve().getPropertyValue(property);
    };

    return new Proxy({} as CSSStyleDeclaration, {
      get(_target, prop) {
        if (resolved === null) {
          if (prop === 'display') return fastDisplay(elt, resolve);
          if (prop === 'visibility') return fastVisibility(elt, resolve);
          if (prop === 'opacity') return fastOpacity(elt, resolve);
          if (prop === 'getPropertyValue') return getPropertyValue;
        }
        const real = resolve();
        const value = Reflect.get(real, prop, real);
        return typeof value === 'function' ? value.bind(real) : value;
      },
      has(_target, prop) {
        return Reflect.has(resolve(), prop);
      },
      ownKeys() {
        return Reflect.ownKeys(resolve());
      },
      getOwnPropertyDescriptor(_target, prop) {
        const desc = Reflect.getOwnPropertyDescriptor(resolve(), prop);
        if (!desc) return undefined;
        return desc.configurable ? desc : { ...desc, configurable: true };
      },
      getPrototypeOf() {
        return Reflect.getPrototypeOf(resolve());
      },
      set(_target, prop, value) {
        return Reflect.set(resolve(), prop, value);
      },
      deleteProperty(_target, prop) {
        return Reflect.deleteProperty(resolve(), prop);
      },
      defineProperty(_target, prop, descriptor) {
        return Reflect.defineProperty(resolve(), prop, descriptor);
      },
      isExtensible() {
        return Reflect.isExtensible(resolve());
      },
      preventExtensions() {
        return Reflect.preventExtensions(resolve());
      },
      setPrototypeOf(_target, proto) {
        return Reflect.setPrototypeOf(resolve(), proto);
      },
    });
  };

  Object.defineProperty(win, 'getComputedStyle', {
    value: wrapped,
    writable: true,
    configurable: true,
  });

  return () => {
    delete markedWin[INSTALLED_MARKER];
    Object.defineProperty(win, 'getComputedStyle', {
      value: original,
      writable: true,
      configurable: true,
    });
  };
}
