// Read-only admission for the built JavaScript/CSS bytes and their browser controls.
// Shared by the bundle checker and BOTH pre-promotion build/embed boundaries.
// Parsing never executes scripts or loads resources; only owned inventory files
// are hashed. Valid output is read, not rewritten.
import { lstatSync, readdirSync, readFileSync, realpathSync } from 'node:fs';
import { createHash } from 'node:crypto';
import { createRequire } from 'node:module';
import { join, posix } from 'node:path';

// Resolve parse5 and WHATWG byte-encoding helpers through the already-locked
// jsdom devDependency graph rather than booting full JSDOM Window/CSSOM/WebIDL
// environments. This preserves the exact same WHATWG HTML5 parser and encoding
// sniffer with zero script/resource runtime and zero package.json changes.
const localRequire = createRequire(import.meta.url);
const jsdomRequire = createRequire(realpathSync(localRequire.resolve('jsdom/package.json')));
const { parse: parseHTML } = jsdomRequire('parse5');
const sniffHTMLEncoding = jsdomRequire('html-encoding-sniffer');
const whatwgEncoding = jsdomRequire('whatwg-encoding');

const XHTML_NS = 'http://www.w3.org/1999/xhtml';

const asciiLower = (value) =>
  (value ?? '').replace(/[A-Z]/g, (character) => character.toLowerCase());

const attrQualifiedName = (attr) => (attr.prefix ? `${attr.prefix}:${attr.name}` : attr.name);

const findAttr = (element, lowerName) =>
  element.attrs?.find((attr) => asciiLower(attrQualifiedName(attr)) === lowerName);

const getAttr = (element, lowerName) => findAttr(element, lowerName)?.value ?? null;

const hasAttr = (element, lowerName) => findAttr(element, lowerName) !== undefined;

const textContentOf = (node) => {
  let text = '';
  for (const child of node.childNodes ?? []) {
    if (child.nodeName === '#text') {
      text += child.value;
    } else if (child.childNodes) {
      text += textContentOf(child);
    }
  }
  return text;
};

// Walk active document elements in document order without descending into
// inert <template> content fragments (matching DOM querySelectorAll('*')).
function collectElements(root) {
  const elements = [];
  const stack = [...(root.childNodes ?? [])].reverse();
  while (stack.length > 0) {
    const node = stack.pop();
    if (typeof node.tagName === 'string') {
      elements.push(node);
    }
    if (node.childNodes && node.childNodes.length > 0) {
      for (let i = node.childNodes.length - 1; i >= 0; i -= 1) {
        stack.push(node.childNodes[i]);
      }
    }
  }
  return elements;
}

/**
 * Verify the deployment-installability preload, CSP, and SRI invariants against
 * the built dist/ tree and index.html (see the subsystem contract clause on
 * modulepreload posture):
 *   - dist/ contains only regular directories/files (no symlinks or irregular
 *     entries) and no leaked source map (.map) files;
 *   - the import map contains only an integrity block covering every JS asset
 *     in dist/assets (no imports/scopes remapping, no stale or off-inventory
 *     entries), and its values plus entry, modulepreload, and stylesheet
 *     integrity attributes match the actual bytes;
 *   - no unexpected non-module external scripts, inline module scripts,
 *     un-nonced/extra/non-classic inline scripts, un-nonced/extra/unsafe inline
 *     styles, foreign-namespace (SVG/MathML) script or style tags, inline event
 *     handlers, srcdoc or dangerous URL attributes, embedded frame/plugin tags
 *     (iframe/object/embed/applet), <base> tags, meta refresh/CSP/set-cookie
 *     overrides, unverified preload/prefetch/preconnect/dns-prefetch links, or
 *     off-origin <link> hrefs are present;
 *   - modulepreload links reference only the entry chunk's static imports —
 *     preloading lazy route chunks (preloadDynamicChunks: true) would fetch
 *     the whole app at cold start and defeat route-level code splitting.
 * Returns a list of violation messages (empty on pass).
 */
export function checkPreloadPosture(distDir) {
  const distAssets = join(distDir, 'assets');
  const errors = [];
  let html;
  try {
    html = readFileSync(join(distDir, 'index.html'));
  } catch {
    errors.push('dist/index.html not found. Run "npx vite build" first.');
    return errors;
  }

  // Only inventory filenames may be read, never a path supplied by HTML.
  // Hash raw bytes: decoding a chunk as UTF-8 can replace invalid sequences.
  const assets = new Map();
  const cssAssets = new Map();
  function readAssets(directory, prefix = '') {
    if (!lstatSync(directory).isDirectory()) throw new Error('irregular asset directory');
    for (const entry of readdirSync(directory, { withFileTypes: true })) {
      const relative = `${prefix}${entry.name}`;
      const file = join(directory, entry.name);
      if (entry.isDirectory()) readAssets(file, `${relative}/`);
      else if (!entry.isFile()) throw new Error('irregular asset entry');
      else if (entry.name.endsWith('.js')) assets.set(relative, readFileSync(file));
      else if (entry.name.endsWith('.css')) cssAssets.set(relative, readFileSync(file));
    }
  }
  try {
    readAssets(distAssets);
  } catch {
    errors.push('dist/assets/ JavaScript/CSS inventory is missing, unreadable or irregular');
    return errors;
  }
  // Go embeds all of dist/ and serves it unauthenticated. Reject irregular
  // entries (such as symlinks) and leaked source maps anywhere in dist/.
  let hasSourceMaps = false;
  function auditDistTree(directory) {
    if (!lstatSync(directory).isDirectory()) throw new Error('irregular dist directory');
    for (const entry of readdirSync(directory, { withFileTypes: true })) {
      const fullPath = join(directory, entry.name);
      if (entry.isDirectory()) auditDistTree(fullPath);
      else if (!entry.isFile()) throw new Error('irregular dist entry');
      else if (entry.name.toLowerCase().endsWith('.map')) hasSourceMaps = true;
    }
  }
  try {
    auditDistTree(distDir);
  } catch {
    errors.push('dist/ contains an unreadable or irregular entry');
    return errors;
  }
  if (hasSourceMaps) {
    errors.push('dist/ must not contain source map (.map) files');
  }
  const hashes = new Map();
  function checkAssetIntegrity(inventory, kind, file, value, context) {
    if (!inventory.has(file)) {
      errors.push(`${context} references a missing or invalid ${kind} asset`);
      return;
    }
    const tokens = typeof value === 'string' && value.trim() ? value.trim().split(/\s+/) : [];
    if (
      tokens.length === 0 ||
      tokens.some((token) => !/^(sha256|sha384|sha512)-[A-Za-z0-9+/]+={0,2}$/.test(token))
    ) {
      errors.push(`${context} has invalid or unsupported integrity metadata`);
      return;
    }
    // Generated output uses one digest. If it ever supplies alternatives,
    // require all of them to match, not just a weaker matching algorithm.
    // This deliberately validates a strict subset of browser SRI metadata.
    for (const token of tokens) {
      const algorithm = token.slice(0, token.indexOf('-'));
      const key = `${kind}:${file}:${algorithm}`;
      if (!hashes.has(key)) {
        hashes.set(
          key,
          `${algorithm}-${createHash(algorithm).update(inventory.get(file)).digest('base64')}`,
        );
      }
      if (token !== hashes.get(key)) {
        errors.push(`${context} integrity mismatch against built asset bytes`);
        return;
      }
    }
  }
  function checkIntegrity(file, value, context) {
    checkAssetIntegrity(assets, 'JS', file, value, context);
  }

  // Parse elements, never rewritten HTML. Deleting or masking comments can
  // invent tags/attributes, and regexes can mistake inert text for controls.
  // parse5 produces an inert HTML5 tree with no script execution or resource
  // loader, and emits no parser diagnostics containing build-source text.
  // Verify scripting-enabled tokenization explicitly instead of silently
  // counting controls hidden inside <noscript> after a parser update.
  const parserOptions = {
    scriptingEnabled: true,
  };
  const probe = parseHTML('<noscript><p></p></noscript>', parserOptions);
  if (
    collectElements(probe).some(
      (element) => element.namespaceURI === XHTML_NS && element.tagName === 'p',
    )
  ) {
    errors.push('HTML parser scripting mode is unsupported; build controls are unverified');
    return errors;
  }
  const encoding = sniffHTMLEncoding(html, { defaultEncoding: 'UTF-8' });
  const document = parseHTML(whatwgEncoding.decode(html, encoding), parserOptions);
  const allElements = collectElements(document);
  let importmaps;
  let entries;
  let inlineModuleScripts;
  let inlineClassicScripts;
  let unexpectedExternalScripts;
  let preloads;
  let stylesheets;
  let inlineStyles;
  let hasBaseElement = false;
  let hasForbiddenMeta = false;
  let hasSetCookieMeta = false;
  let hasInlineEventHandler = false;
  let hasSrcdocAttribute = false;
  let hasDangerousUrlAttribute = false;
  let hasForeignActiveElement = false;
  let hasForbiddenEmbeddedElement = false;
  let hasUnnoncedInlineScript = false;
  let hasUnexpectedInlineScriptType = false;
  let hasUnnoncedInlineStyle = false;
  let hasUnsafeInlineStyle = false;
  let hasForbiddenLinkRel = false;
  let hasInvalidLinkHref = false;
  {
    const htmlElements = (tag) =>
      allElements.filter(
        (element) => element.namespaceURI === XHTML_NS && element.tagName === tag,
      );
    // Declarative shadow DOM is unsupported by this parser. It is absent
    // from Vite output: do not silently ignore potentially active controls.
    if (
      allElements.some(
        (element) =>
          asciiLower(element.tagName) === 'template' && hasAttr(element, 'shadowrootmode'),
      )
    ) {
      errors.push('index.html declarative shadow DOM controls are unverified');
      return errors;
    }
    const scripts = htmlElements('script');
    const styles = htmlElements('style');
    const links = htmlElements('link');
    const trimAscii = (value) =>
      (value ?? '').replace(/^[\t\n\f\r ]+|[\t\n\f\r ]+$/g, '');
    const scriptType = (element) => trimAscii(asciiLower(getAttr(element, 'type')));
    const classicScriptTypes = new Set([
      '',
      'text/javascript',
      'application/javascript',
      'text/ecmascript',
      'application/ecmascript',
      'text/x-javascript',
      'application/x-javascript',
    ]);
    const forbiddenEmbeddedTags = new Set(['iframe', 'object', 'embed', 'applet']);
    const urlAttributeNames = new Set([
      'href',
      'src',
      'action',
      'formaction',
      'data',
      'xlink:href',
      'poster',
      'background',
    ]);
    const hasDangerousUrlScheme = (rawValue) => {
      const normalized = asciiLower(rawValue).replace(/[\x00-\x20]+/g, '');
      return (
        normalized.startsWith('javascript:') ||
        normalized.startsWith('vbscript:') ||
        normalized.startsWith('data:')
      );
    };
    const isUnsafeStyleText = (rawCss) => {
      const withoutComments = (rawCss ?? '').replace(/\/\*[\s\S]*?\*\//g, '');
      if (/@import\b/i.test(withoutComments)) return true;
      for (const match of withoutComments.matchAll(/\burl\s*\(\s*(['"]?)([^)'"]*)\1\s*\)/gi)) {
        const target = asciiLower(match[2]).replace(/[\x00-\x20]+/g, '');
        if (
          target.startsWith('http:') ||
          target.startsWith('https:') ||
          target.startsWith('//') ||
          target.startsWith('javascript:') ||
          target.startsWith('vbscript:') ||
          target.startsWith('data:')
        ) {
          return true;
        }
      }
      return false;
    };
    hasBaseElement = htmlElements('base').length > 0;
    for (const element of htmlElements('meta')) {
      const equiv = trimAscii(asciiLower(getAttr(element, 'http-equiv')));
      if (
        equiv === 'refresh' ||
        equiv === 'content-security-policy' ||
        equiv === 'content-security-policy-report-only'
      ) {
        hasForbiddenMeta = true;
      } else if (equiv === 'set-cookie') {
        hasSetCookieMeta = true;
      }
    }
    for (const element of allElements) {
      const localName = asciiLower(element.tagName);
      if (
        element.namespaceURI !== XHTML_NS &&
        (localName === 'script' || localName === 'style')
      ) {
        hasForeignActiveElement = true;
      }
      if (forbiddenEmbeddedTags.has(localName)) {
        hasForbiddenEmbeddedElement = true;
      }
      for (const attribute of element.attrs ?? []) {
        const attrName = asciiLower(attrQualifiedName(attribute));
        if (/^on[a-z]/.test(attrName)) {
          hasInlineEventHandler = true;
        }
        if (attrName === 'srcdoc') {
          hasSrcdocAttribute = true;
        }
        if (urlAttributeNames.has(attrName) && hasDangerousUrlScheme(attribute.value)) {
          hasDangerousUrlAttribute = true;
        }
      }
    }
    importmaps = scripts
      .filter((element) => scriptType(element) === 'importmap')
      .map((element) => ({ text: textContentOf(element), external: hasAttr(element, 'src') }));
    entries = scripts
      .filter((element) => scriptType(element) === 'module' && hasAttr(element, 'src'))
      .map((element) => ({
        src: getAttr(element, 'src'),
        integrity: getAttr(element, 'integrity'),
      }));
    inlineModuleScripts = scripts.filter(
      (element) => scriptType(element) === 'module' && !hasAttr(element, 'src'),
    );
    inlineClassicScripts = [];
    for (const element of scripts) {
      if (hasAttr(element, 'src')) continue;
      const type = scriptType(element);
      if (type === 'importmap' || type === 'module') continue;
      if (!classicScriptTypes.has(type)) {
        hasUnexpectedInlineScriptType = true;
        continue;
      }
      inlineClassicScripts.push(element);
      if (getAttr(element, 'nonce') !== '__CSP_NONCE__') {
        hasUnnoncedInlineScript = true;
      }
    }
    inlineStyles = styles;
    for (const style of styles) {
      if (getAttr(style, 'nonce') !== '__CSP_NONCE__') {
        hasUnnoncedInlineStyle = true;
      }
      if (isUnsafeStyleText(textContentOf(style))) {
        hasUnsafeInlineStyle = true;
      }
    }
    unexpectedExternalScripts = scripts.filter((element) => {
      if (!hasAttr(element, 'src')) return false;
      const type = scriptType(element);
      return type !== 'module' && type !== 'importmap';
    });
    const relTokens = (element) =>
      asciiLower(getAttr(element, 'rel'))
        .split(/[\t\n\f\r ]+/)
        .filter(Boolean);
    const forbiddenLinkRels = new Set([
      'preload',
      'prefetch',
      'preconnect',
      'dns-prefetch',
      'prerender',
    ]);
    const isSafeSameOriginHref = (rawHref) => {
      const trimmed = trimAscii(rawHref);
      if (!/^\/(?!\/)/.test(trimmed)) return false;
      if (/[\x00-\x1f\\]/.test(trimmed)) return false;
      const pathPart = trimmed.split(/[?#]/, 1)[0];
      return !pathPart.split('/').some((segment) => segment === '.' || segment === '..');
    };
    preloads = [];
    stylesheets = [];
    for (const link of links) {
      const tokens = relTokens(link);
      if (tokens.some((token) => forbiddenLinkRels.has(token))) {
        hasForbiddenLinkRel = true;
      }
      const isModulePreload = tokens.includes('modulepreload');
      const isStylesheet = tokens.includes('stylesheet');
      if (isModulePreload) {
        preloads.push({
          href: getAttr(link, 'href'),
          integrity: getAttr(link, 'integrity'),
        });
      }
      if (isStylesheet) {
        stylesheets.push({
          href: getAttr(link, 'href'),
          integrity: getAttr(link, 'integrity'),
        });
      }
      if (!isModulePreload && !isStylesheet && hasAttr(link, 'href')) {
        if (!isSafeSameOriginHref(getAttr(link, 'href'))) {
          hasInvalidLinkHref = true;
        }
      }
    }
  }
  if (hasBaseElement) {
    errors.push("index.html must not contain a <base> element (violates CSP base-uri 'none')");
  }
  if (hasForbiddenMeta) {
    errors.push(
      'index.html must not contain http-equiv refresh or content-security-policy meta tags',
    );
  }
  if (hasSetCookieMeta) {
    errors.push('index.html must not contain http-equiv set-cookie meta tags');
  }
  if (hasForeignActiveElement) {
    errors.push('index.html must not contain foreign-namespace script or style elements');
  }
  if (hasForbiddenEmbeddedElement) {
    errors.push(
      'index.html must not contain embedded frame or plugin elements (iframe, object, embed, applet)',
    );
  }
  if (hasInlineEventHandler) {
    errors.push('index.html must not contain inline event handler attributes');
  }
  if (hasSrcdocAttribute) {
    errors.push('index.html must not contain srcdoc attributes');
  }
  if (hasDangerousUrlAttribute) {
    errors.push('index.html must not contain javascript:, vbscript:, or data: URL attributes');
  }
  if (inlineModuleScripts.length > 0) {
    errors.push('index.html must not contain inline module script tags');
  }
  if (hasUnexpectedInlineScriptType) {
    errors.push('index.html must not contain unexpected inline script types');
  }
  if (hasUnnoncedInlineScript) {
    errors.push('index.html inline bootstrap script must carry nonce="__CSP_NONCE__"');
  }
  if (inlineClassicScripts.length > 1) {
    errors.push('index.html must contain at most one inline bootstrap script');
  }
  if (hasUnnoncedInlineStyle) {
    errors.push('index.html inline style elements must carry nonce="__CSP_NONCE__"');
  }
  if (inlineStyles.length > 1) {
    errors.push('index.html must contain at most one inline style block');
  }
  if (hasUnsafeInlineStyle) {
    errors.push(
      'index.html inline style must not contain @import or external/dangerous url() references',
    );
  }
  if (unexpectedExternalScripts.length > 0) {
    errors.push('index.html must not contain non-module external script tags');
  }
  if (hasForbiddenLinkRel) {
    errors.push(
      'index.html must not contain unverified preload, prefetch, preconnect, dns-prefetch, or prerender links',
    );
  }
  if (hasInvalidLinkHref) {
    errors.push('index.html link elements must use same-origin root-relative href paths');
  }
  for (const stylesheet of stylesheets) {
    const href = stylesheet.href?.match(/^\/assets\/(.+\.css)$/);
    if (!href) {
      errors.push('stylesheet link with unrecognized href in index.html');
      continue;
    }
    if (!cssAssets.has(href[1])) {
      errors.push('stylesheet link references a missing or invalid CSS asset');
      continue;
    }
    checkAssetIntegrity(
      cssAssets,
      'CSS',
      href[1],
      stylesheet.integrity,
      `stylesheet /assets/${href[1]}`,
    );
  }
  let integrity = null;
  if (importmaps.length === 0) {
    errors.push('importmap script block missing from index.html (dynamic-import SRI unenforced)');
  } else if (importmaps.length !== 1) {
    errors.push('index.html must contain exactly one importmap script block');
  } else if (importmaps[0].external) {
    errors.push('index.html importmap must be inline, not an external script');
  } else {
    let parsed;
    try {
      parsed = JSON.parse(importmaps[0].text);
    } catch {
      errors.push('importmap block in index.html is not valid JSON');
    }
    if (parsed !== undefined) {
      if (
        !parsed ||
        typeof parsed !== 'object' ||
        Array.isArray(parsed) ||
        !parsed.integrity ||
        typeof parsed.integrity !== 'object' ||
        Array.isArray(parsed.integrity) ||
        Object.keys(parsed.integrity).length === 0
      ) {
        errors.push(
          'importmap in index.html has no integrity block (dynamic-import SRI unenforced)',
        );
      } else {
        if (Object.keys(parsed).some((key) => key !== 'integrity')) {
          errors.push('importmap in index.html must only contain an integrity block');
        }
        integrity = parsed.integrity;
      }
    }
  }
  if (integrity) {
    for (const file of assets.keys()) {
      if (!Object.hasOwn(integrity, `/assets/${file}`)) {
        errors.push(`importmap integrity missing entry for /assets/${file}`);
      } else {
        checkIntegrity(file, integrity[`/assets/${file}`], `importmap /assets/${file}`);
      }
    }
    for (const key of Object.keys(integrity)) {
      const match = key.match(/^\/assets\/(.+\.js)$/);
      if (!match || !assets.has(match[1])) {
        errors.push('importmap integrity references a missing or invalid JS asset');
      }
    }
  }

  if (entries.length !== 1) {
    errors.push('index.html must contain exactly one external module entry script');
    return errors;
  }
  const entryMatch = entries[0].src.match(/^\/assets\/(.+\.js)$/);
  if (!entryMatch) {
    errors.push('module entry script not found in index.html');
    return errors;
  }
  const entryFile = entryMatch[1];
  checkIntegrity(
    entryFile,
    entries[0].integrity,
    `entry script /assets/${entryFile}`,
  );

  if (!assets.has(entryFile)) {
    errors.push(`entry chunk ${entryFile} not found in dist/assets/`);
    return errors;
  }
  const entrySource = assets.get(entryFile).toString('utf8');

  // Static imports/re-exports in Rollup output: import ... from"./x.js",
  // import"./x.js", export ... from"./x.js". Dynamic imports never match:
  // their specifier follows an opening parenthesis, not the keyword.
  const staticImportRe =
    /\b(?:import|export)\s*(?:[\w$*{},\s]+?\s*from\s*)?["']\.\/([^"']+\.js)["']/g;
  function staticImportsOf(source, importer) {
    const specifiers = [];
    let m;
    while ((m = staticImportRe.exec(source))) {
      specifiers.push(posix.join(posix.dirname(importer), m[1]));
    }
    return specifiers;
  }

  // Vite preloads the entry's TRANSITIVE static import graph, so walk it:
  // a chunk is preloadable iff it is reachable from the entry through static
  // imports alone. Lazy route chunks are only reachable dynamically and stay
  // excluded, as do their own static-only dependencies.
  const allowedPreloads = new Set([entryFile]);
  const queue = staticImportsOf(entrySource, entryFile);
  while (queue.length > 0) {
    const file = queue.pop();
    if (allowedPreloads.has(file)) continue;
    allowedPreloads.add(file);
    if (!assets.has(file)) {
      errors.push(`statically imported chunk ${file} not found in dist/assets/`);
      continue;
    }
    queue.push(...staticImportsOf(assets.get(file).toString('utf8'), file));
  }

  for (const preload of preloads) {
    const href = preload.href?.match(/^\/assets\/(.+)$/);
    if (!href) {
      errors.push('modulepreload link with unrecognized href in index.html');
      continue;
    }
    if (!allowedPreloads.has(href[1])) {
      errors.push(
        `modulepreload of lazy chunk /assets/${href[1]} — only the entry's static imports may be preloaded (keep preloadDynamicChunks: false in vite.config.ts)`,
      );
    }
    checkIntegrity(
      href[1],
      preload.integrity,
      `modulepreload of /assets/${href[1]}`,
    );
  }

  return errors;
}
