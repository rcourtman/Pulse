// @vitest-environment node

// @ts-expect-error jsdom ships no TypeScript declarations.
import { JSDOM } from 'jsdom';
import { describe, expect, it, vi } from 'vitest';
import { installLazyJsdomComputedStyle } from '../../../vitest.setup.computed-style';

const ALL_TAGS = [
  'html',
  'head',
  'body',
  'meta',
  'title',
  'link',
  'style',
  'script',
  'noscript',
  'div',
  'span',
  'p',
  'a',
  'button',
  'input',
  'textarea',
  'select',
  'option',
  'optgroup',
  'label',
  'fieldset',
  'legend',
  'form',
  'datalist',
  'output',
  'meter',
  'progress',
  'table',
  'thead',
  'tbody',
  'tfoot',
  'tr',
  'td',
  'th',
  'caption',
  'col',
  'colgroup',
  'ul',
  'ol',
  'li',
  'dl',
  'dt',
  'dd',
  'menu',
  'dir',
  'h1',
  'h2',
  'h3',
  'h4',
  'h5',
  'h6',
  'header',
  'footer',
  'main',
  'nav',
  'section',
  'article',
  'aside',
  'hgroup',
  'address',
  'blockquote',
  'figure',
  'figcaption',
  'pre',
  'hr',
  'center',
  'layer',
  'marquee',
  'q',
  'map',
  'area',
  'param',
  'noframes',
  'frameset',
  'frame',
  'details',
  'summary',
  'template',
  'dialog',
  'slot',
  'ruby',
  'rt',
  'rp',
  'img',
  'canvas',
  'iframe',
  'video',
  'audio',
  'code',
  'strong',
  'em',
  'small',
  'br',
  'b',
  'i',
  'u',
  's',
  'sub',
  'sup',
  'xmp',
  'plaintext',
  'listing',
  'custom-widget',
];

function createObservedWindow() {
  const dom = new JSDOM('<!doctype html><html><body></body></html>');
  const win = dom.window as unknown as Window & typeof globalThis;
  const nativeSpy = vi.fn(win.getComputedStyle.bind(win));
  Object.defineProperty(win, 'getComputedStyle', {
    value: nativeSpy,
    writable: true,
    configurable: true,
  });
  const restore = installLazyJsdomComputedStyle(win);
  return { dom, win, doc: win.document, nativeSpy, restore };
}

describe('installLazyJsdomComputedStyle', () => {
  it('matches native JSDOM display, visibility, and opacity across every HTML, SVG, and conditional tag without invoking native getComputedStyle', () => {
    const { dom, win, doc, nativeSpy } = createObservedWindow();
    try {
      const compare = (label: string, el: Element) => {
        const expected = nativeSpy(el);
        nativeSpy.mockClear();

        const actual = win.getComputedStyle(el);
        expect(actual.display, `${label} .display`).toBe(expected.display);
        expect(actual.visibility, `${label} .visibility`).toBe(expected.visibility);
        expect(actual.opacity, `${label} .opacity`).toBe(expected.opacity);
        expect(actual.getPropertyValue('display'), `${label} getPropertyValue(display)`).toBe(
          expected.getPropertyValue('display'),
        );
        expect(actual.getPropertyValue('visibility'), `${label} getPropertyValue(visibility)`).toBe(
          expected.getPropertyValue('visibility'),
        );
        expect(actual.getPropertyValue('opacity'), `${label} getPropertyValue(opacity)`).toBe(
          expected.getPropertyValue('opacity'),
        );
        expect(nativeSpy, `${label} stayed on fast path`).not.toHaveBeenCalled();
      };

      compare('documentElement', doc.documentElement);

      for (const tag of ALL_TAGS) {
        const el = doc.createElement(tag);
        // Appending a `<style>` element registers a sheet in `doc.styleSheets`,
        // which intentionally forces native fallback; check `<style>` detached.
        if (tag !== 'style') {
          doc.body.appendChild(el);
        }
        compare(`<${tag}>`, el);
        el.remove();
      }

      const hiddenDiv = doc.createElement('div');
      hiddenDiv.hidden = true;
      doc.body.appendChild(hiddenDiv);
      compare('div[hidden]', hiddenDiv);
      hiddenDiv.remove();

      for (const type of ['hidden', 'HIDDEN', 'text', 'hidden ']) {
        const input = doc.createElement('input');
        input.setAttribute('type', type);
        doc.body.appendChild(input);
        compare(`input[type="${type}"]`, input);
        input.remove();
      }

      const openDialog = doc.createElement('dialog');
      openDialog.setAttribute('open', '');
      doc.body.appendChild(openDialog);
      compare('dialog[open]', openDialog);
      openDialog.remove();

      const ruby = doc.createElement('ruby');
      const rp = doc.createElement('rp');
      const rt = doc.createElement('rt');
      ruby.append(rp, rt);
      doc.body.appendChild(ruby);
      compare('ruby > rp', rp);
      compare('ruby > rt', rt);
      ruby.remove();

      for (const svgTag of ['svg', 'path', 'title', 'style']) {
        const el = doc.createElementNS('http://www.w3.org/2000/svg', svgTag);
        doc.body.appendChild(el);
        compare(`svg:${svgTag}`, el);
        el.remove();
      }

      // Unrelated inline styles (such as dynamic table column widths) remain fast.
      const styledWidth = doc.createElement('td');
      styledWidth.setAttribute('style', 'width: 48%; min-width: 120px;');
      doc.body.appendChild(styledWidth);
      compare('td[style=width]', styledWidth);
      styledWidth.remove();
    } finally {
      dom.window.close();
    }
  });

  it('falls back to native getComputedStyle for inline display/visibility/opacity/all, inherited visibility, stylesheets, pseudo-elements, and other CSS properties', () => {
    const { dom, win, doc, nativeSpy } = createObservedWindow();
    try {
      const parent = doc.createElement('div');
      parent.style.visibility = 'hidden';
      const child = doc.createElement('button');
      child.textContent = 'Action';
      const visibleGrandchild = doc.createElement('span');
      visibleGrandchild.style.visibility = 'visible';
      child.appendChild(visibleGrandchild);
      parent.appendChild(child);
      doc.body.appendChild(parent);

      expect(win.getComputedStyle(child).visibility).toBe('hidden');
      expect(nativeSpy).toHaveBeenCalledTimes(1);

      nativeSpy.mockClear();
      expect(win.getComputedStyle(visibleGrandchild).visibility).toBe('visible');
      expect(nativeSpy).toHaveBeenCalledTimes(1);

      // Inline display overrides [hidden].
      const overridden = doc.createElement('div');
      overridden.hidden = true;
      overridden.style.display = 'flex';
      doc.body.appendChild(overridden);
      nativeSpy.mockClear();
      expect(win.getComputedStyle(overridden).display).toBe('flex');
      expect(nativeSpy).toHaveBeenCalledTimes(1);

      // Inline opacity delegates to native.
      const transparent = doc.createElement('div');
      transparent.style.opacity = '0';
      doc.body.appendChild(transparent);
      nativeSpy.mockClear();
      expect(win.getComputedStyle(transparent).opacity).toBe('0');
      expect(nativeSpy).toHaveBeenCalledTimes(1);

      // Non-fast-path properties, custom properties, prototype, and ownKeys delegate cleanly.
      const boxed = doc.createElement('div');
      boxed.style.paddingRight = '16px';
      boxed.style.setProperty('--nav-height', '56px');
      doc.body.appendChild(boxed);
      nativeSpy.mockClear();
      const computed = win.getComputedStyle(boxed);
      expect(computed.display).toBe('block');
      expect(nativeSpy).not.toHaveBeenCalled();
      expect(computed.paddingRight).toBe('16px');
      expect(computed.getPropertyValue('--nav-height')).toBe('56px');
      expect(computed instanceof win.CSSStyleDeclaration).toBe(true);
      expect(Object.keys(computed).length).toBeGreaterThan(0);
      expect(nativeSpy).toHaveBeenCalledTimes(1);

      // Stylesheets bypass the fast path completely.
      const sheet = doc.createElement('style');
      sheet.textContent = '.secret { display: none; visibility: hidden; }';
      doc.head.appendChild(sheet);
      const styled = doc.createElement('div');
      styled.className = 'secret';
      doc.body.appendChild(styled);
      nativeSpy.mockClear();
      expect(win.getComputedStyle(styled).display).toBe('none');
      expect(win.getComputedStyle(styled).visibility).toBe('hidden');
      expect(nativeSpy).toHaveBeenCalledTimes(2);
      sheet.remove();

      // Invalid argument throws native TypeError.
      expect(() => win.getComputedStyle(null as unknown as Element)).toThrow(TypeError);
    } finally {
      dom.window.close();
    }
  });

  it('is idempotent and restores the original getComputedStyle cleanly', () => {
    const { dom, win, doc, nativeSpy, restore } = createObservedWindow();
    try {
      const noopRestore = installLazyJsdomComputedStyle(win);
      noopRestore();

      const div = doc.createElement('div');
      doc.body.appendChild(div);
      expect(win.getComputedStyle(div).display).toBe('block');
      expect(nativeSpy).not.toHaveBeenCalled();

      restore();
      expect(win.getComputedStyle(div).display).toBe('block');
      expect(nativeSpy).toHaveBeenCalledTimes(1);
    } finally {
      dom.window.close();
    }
  });
});
