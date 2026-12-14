import fs from 'node:fs';
import nodeModule, { createRequire } from 'node:module';
import os from 'node:os';
import path from 'node:path';
import {
  JEST_DOM_MATCHER_RE,
  NON_ENGLISH_LOCALE_RE,
  needsJestDomForSource,
  needsNonEnglishLocalesForSource,
} from './vitest.setup.helpers';

export {
  JEST_DOM_MATCHER_RE,
  NON_ENGLISH_LOCALE_RE,
  needsJestDomForSource,
  needsNonEnglishLocalesForSource,
};

export interface SolidConfigPluginLike {
  config?: (userConfig: unknown, env: unknown) => Promise<unknown> | unknown;
}

/**
 * Enable Node's built-in V8 bytecode compile cache for Vitest's isolated worker
 * threads. Under `pool: 'threads'` with `isolate: true`, Vitest spawns a fresh
 * worker thread per isolated test file (~600+ files), re-parsing `jsdom`,
 * `vitest`, `solid-js`, and `@testing-library/*` from scratch each time. Setting
 * `NODE_COMPILE_CACHE` before Vitest creates its worker pool propagates to every
 * worker thread so bytecode is compiled once and reused across files without
 * weakening per-file isolation.
 */
export function enableVitestCompileCache(
  env: NodeJS.ProcessEnv = process.env,
  cacheDir: string = path.join(os.tmpdir(), 'pulse-vitest-compile-cache'),
  enableInProcess: ((dir: string) => unknown) | undefined = (
    nodeModule as unknown as { enableCompileCache?: (dir: string) => unknown }
  ).enableCompileCache,
): string | null {
  if (env.NODE_DISABLE_COMPILE_CACHE === '1') {
    return null;
  }
  const resolvedDir = env.NODE_COMPILE_CACHE?.trim() || cacheDir;
  if (!resolvedDir) {
    return null;
  }
  if (!env.NODE_COMPILE_CACHE) {
    env.NODE_COMPILE_CACHE = resolvedDir;
  }
  try {
    enableInProcess?.(resolvedDir);
  } catch {
    // Ignore unsupported Node versions or read-only cache directories.
  }
  return resolvedDir;
}

/**
 * Wrap a vite-plugin-solid plugin in test mode so its `config()` hook does not
 * unconditionally inject `@testing-library/jest-dom/vitest` into
 * `test.setupFiles`. `vitest.setup.ts` owns conditional jest-dom loading for
 * DOM tests, avoiding jest-dom initialization on pure Node tests and duplicate
 * loading on TSX tests.
 */
export function stripSolidAutoJestDom<T extends SolidConfigPluginLike>(plugin: T): T {
  const originalConfig = typeof plugin.config === 'function' ? plugin.config.bind(plugin) : null;
  if (!originalConfig) {
    return plugin;
  }
  return {
    ...plugin,
    async config(userConfig: unknown, env: unknown) {
      const result = (await originalConfig(userConfig, env)) as {
        test?: { setupFiles?: unknown };
      } | null;
      if (result?.test && Array.isArray(result.test.setupFiles)) {
        result.test.setupFiles = result.test.setupFiles.filter(
          (entry) => typeof entry !== 'string' || !/jest-dom/.test(entry),
        );
      }
      return result;
    },
  };
}

const DIRECT_DOM_RE = new RegExp(
  [
    '@solidjs/testing-library',
    '@solidjs/router',
    '@testing-library/',
    'solid-js/web',
    '\\bjsdom\\b',
    '\\bhappy-dom\\b',
    '@vitest-environment',
    '\\b(?:document|window|navigator|sessionStorage)\\s*(?:\\.|\\[|\\?\\.)',
    '\\bglobalThis\\.(?:document|window|navigator|sessionStorage|HTMLElement|Element|Node|CustomEvent|MouseEvent|KeyboardEvent|ResizeObserver|IntersectionObserver|MutationObserver|matchMedia|getComputedStyle|requestAnimationFrame|cancelAnimationFrame|DOMParser|XMLSerializer|CSSStyleSheet|FileReader|CanvasRenderingContext2D)\\b',
    '\\b(?:HTMLElement|HTMLInputElement|HTMLButtonElement|HTMLDivElement|HTMLSelectElement|HTMLTextAreaElement|HTMLFormElement|HTMLAnchorElement|SVGElement|DocumentFragment|ShadowRoot|DOMParser|XMLSerializer|CSSStyleSheet|FileReader|CanvasRenderingContext2D|ResizeObserver|IntersectionObserver|MutationObserver|MediaQueryList)\\b',
    '\\b(?:CustomEvent|MouseEvent|KeyboardEvent|PointerEvent|FocusEvent|InputEvent|ClipboardEvent|DragEvent|TouchEvent|WheelEvent|UIEvent|StorageEvent|PopStateEvent|HashChangeEvent)\\b',
    '\\b(?:matchMedia|getComputedStyle|requestAnimationFrame|cancelAnimationFrame)\\s*\\(',
    JEST_DOM_MATCHER_RE.source,
  ].join('|'),
);

const DOM_GLOBALS = new Set([
  'document',
  'window',
  'navigator',
  'sessionStorage',
  'HTMLElement',
  'HTMLInputElement',
  'HTMLButtonElement',
  'HTMLDivElement',
  'HTMLSelectElement',
  'HTMLTextAreaElement',
  'HTMLFormElement',
  'HTMLAnchorElement',
  'SVGElement',
  'DocumentFragment',
  'ShadowRoot',
  'DOMParser',
  'XMLSerializer',
  'CSSStyleSheet',
  'FileReader',
  'CanvasRenderingContext2D',
  'ResizeObserver',
  'IntersectionObserver',
  'MutationObserver',
  'MediaQueryList',
  'CustomEvent',
  'MouseEvent',
  'KeyboardEvent',
  'PointerEvent',
  'FocusEvent',
  'InputEvent',
  'ClipboardEvent',
  'DragEvent',
  'TouchEvent',
  'WheelEvent',
  'UIEvent',
  'StorageEvent',
  'PopStateEvent',
  'HashChangeEvent',
  'Element',
  'Node',
  'matchMedia',
  'getComputedStyle',
  'requestAnimationFrame',
  'cancelAnimationFrame',
]);

// Packages that require DOM globals at import time or render DOM nodes.
const DOM_PACKAGES = new Set([
  'solid-js/web',
  '@solidjs/router',
  '@solidjs/testing-library',
  'dompurify',
  'jsdom',
  'happy-dom',
  'lucide-solid',
]);

const TYPE_ONLY_IMPORT_RE =
  /^\s*import\s+type\s+(?:\*\s+as\s+[A-Za-z_$][\w$]*|[A-Za-z_$][\w$]*(?:\s*,\s*\{[^}]*\})?|\{[^}]*\})\s+from\s+['"][^'"]+['"]\s*;?/gm;
const TYPE_ONLY_EXPORT_RE =
  /^\s*export\s+type\s+(?:\*(?:\s+as\s+[A-Za-z_$][\w$]*)?|\{[^}]*\})\s+from\s+['"][^'"]+['"]\s*;?/gm;
const NAMED_TYPE_IMPORT_EXPORT_RE =
  /^\s*(?:import|export)\s*\{([^}]+)\}\s+from\s+['"][^'"]+['"]\s*;?/gm;
const IMPORT_SPECIFIER_RE =
  /(?:from\s+|import\s*\(\s*|vi\.(?:mock|doMock|importActual|importMock)\s*\(\s*|require\s*\(\s*|^\s*import\s+)['"]([^'"]+)['"]/gm;
const HOISTED_FACTORY_MOCK_RE =
  /^vi\.mock\s*\(\s*['"]([^'"]+)['"]\s*,\s*(?:async\s*)?\(\s*\)\s*=>/gm;
const DYNAMIC_MOCK_ESCAPE_RE = /\b(?:importOriginal|importActual|doUnmock|unmock|resetModules)\b/;
const STATIC_ASSET_QUERY_RE = /\?(?:raw|url)$/;
const SHARED_NODE_UNSAFE_RE =
  /\b(?:vi\.(?:mock|doMock|unmock|doUnmock|resetModules|stubEnv|stubGlobal|hoisted|importActual|importMock)|process\.env|globalThis|global|Object\.defineProperty|console\.|setActiveLocale|setLocalePreference|loadLocaleCatalog|temperatureStore|setKioskMode|initKioskMode|syncKioskMode|createSignal|createRoot|createStore|mkdtempSync)\b|['"]node:child_process['"]|@vitest-environment/;
const SHARED_JSDOM_UNSAFE_RE =
  /\b(?:vi\.(?:mock|doMock|unmock|doUnmock|resetModules|stubEnv|stubGlobal|hoisted|importActual|importMock)|globalThis|global|Object\.defineProperty|console\.|setActiveLocale|setLocalePreference|loadLocaleCatalog|temperatureStore|setKioskMode|initKioskMode|syncKioskMode|createSignal|createRoot|createStore|mkdtempSync|fetch|WebSocket|EventSource|XMLHttpRequest|ResizeObserver|IntersectionObserver|MutationObserver|matchMedia|requestAnimationFrame|cancelAnimationFrame|history\.|location\.|navigator\.|window\.|document\.(?:cookie|title|documentElement|head|body)|addEventListener|removeEventListener|dispatchEvent|customElements|DOMPurify\.(?:addHook|removeHook|removeAllHooks|setConfig)|marked\.(?:setOptions|use))\b|process\.env\s*(?:\.[A-Za-z_$][\w$]*|\[[^\]]+\])\s*=|\bdelete\s+process\.env\b|['"](?:node:child_process|@solidjs\/testing-library|@solidjs\/router|solid-js\/web)['"]|@vitest-environment/;
const SHARED_SOLID_UNSAFE_RE =
  /\b(?:vi\.(?:mock|doMock|unmock|doUnmock|resetModules|stubEnv|stubGlobal|hoisted|importActual|importMock)|globalThis|global|Object\.defineProperty|console\.|setActiveLocale|setLocalePreference|loadLocaleCatalog|temperatureStore|setKioskMode|initKioskMode|syncKioskMode|mkdtempSync|fetch|WebSocket|EventSource|XMLHttpRequest|ResizeObserver|IntersectionObserver|MutationObserver|matchMedia|requestAnimationFrame|cancelAnimationFrame|history\.|location\.|navigator\.|window\.|document\.(?:cookie|title|documentElement|head|body)|addEventListener|removeEventListener|dispatchEvent|customElements|DOMPurify\.(?:addHook|removeHook|removeAllHooks|setConfig)|marked\.(?:setOptions|use))\b|process\.env\s*(?:\.[A-Za-z_$][\w$]*|\[[^\]]+\])\s*=|\bdelete\s+process\.env\b|['"](?:node:child_process|@solidjs\/router)['"]|@vitest-environment/;
const BROWSER_STORAGE_ACCESS_PATTERN =
  '(?:localStorage|sessionStorage)\\.(?:getItem|setItem|removeItem|clear|key|length)|(?:window|globalThis)\\.(?:localStorage|sessionStorage)';
const SHARED_NODE_DEP_STATE_RE = new RegExp(
  `\\b(?:createSignal|createStore|${BROWSER_STORAGE_ACCESS_PATTERN}|setActiveLocale|setLocalePreference|loadLocaleCatalog|temperatureStore\\.setUnit|setKioskMode|initKioskMode|syncKioskMode|process\\.env|DOMPurify\\.(?:addHook|removeHook|removeAllHooks|setConfig)|marked\\.(?:setOptions|use))\\b`,
);
const SHARED_SOLID_DEP_STATE_RE = new RegExp(
  `\\b(?:${BROWSER_STORAGE_ACCESS_PATTERN}|setActiveLocale|setLocalePreference|loadLocaleCatalog|temperatureStore\\.setUnit|setKioskMode|initKioskMode|syncKioskMode|process\\.env|DOMPurify\\.(?:addHook|removeHook|removeAllHooks|setConfig)|marked\\.(?:setOptions|use))\\b`,
);
const TOP_LEVEL_REACTIVE_RE =
  /^(?:export\s+)?(?:const|let|var)\s+[^\n]*\b(?:createSignal|createStore|createRoot)\s*[<(]/m;

// Modules whose top-level initialization guards browser globals with
// `typeof window` so importing pure helpers (such as `t()`) does not require
// JSDOM. Individual exported functions that reference DOM globals are still
// checked by `symbolNeedsDom` when called directly.
const NODE_SAFE_GUARDED_INIT_MODULES = new Set([
  'src/i18n/index.ts',
  'src/hooks/useBreakpoint.ts',
  'src/hooks/useKioskMode.ts',
]);

// Pure i18n runtime exports whose internal signal initialization guards
// `window`/`navigator` with `typeof ... === 'undefined'`. Browser-reading
// helpers (`detectBrowserLocale`, `getStoredLocalePreference`,
// `getInitialLocalePreference`, `setLocalePreference`) stay outside this set
// so tests calling them directly remain in JSDOM.
const NODE_SAFE_I18N_EXPORTS = new Set([
  't',
  'translateMessage',
  'activeLocale',
  'getActiveLocale',
  'setActiveLocale',
  'isLocaleCatalogLoaded',
  'loadLocaleCatalog',
]);

// Strip JS/TS comments while preserving quoted strings and template literals so
// comments mentioning `localStorage` do not falsely disqualify shared worker pools.
function stripCommentsForStateScan(source: string): string {
  let out = '';
  let i = 0;
  const len = source.length;
  while (i < len) {
    const ch = source[i];
    const next = i + 1 < len ? source[i + 1] : '';
    if (ch === '/' && next === '/') {
      i += 2;
      while (i < len && source[i] !== '\n') i += 1;
      continue;
    }
    if (ch === '/' && next === '*') {
      i += 2;
      while (i + 1 < len && !(source[i] === '*' && source[i + 1] === '/')) {
        if (source[i] === '\n') out += '\n';
        i += 1;
      }
      i += 2;
      continue;
    }
    if (ch === "'" || ch === '"' || ch === '`') {
      const quote = ch;
      out += ch;
      i += 1;
      while (i < len) {
        const cur = source[i];
        out += cur;
        i += 1;
        if (cur === '\\' && i < len) {
          out += source[i];
          i += 1;
          continue;
        }
        if (cur === quote) break;
      }
      continue;
    }
    out += ch;
    i += 1;
  }
  return out;
}

const SKIP_DIRS = new Set(['node_modules', 'dist', 'coverage', '.git']);
const NON_RUNTIME_LOCAL_EXTS = new Set(['.json', '.md', '.txt']);

// Structural subset of the TypeScript compiler AST API used lazily by
// partitionVitestFiles. Keeping this structural avoids loading typescript.d.ts
// into the project-wide `tsc --noEmit` type-check graph.
interface TsNode {
  readonly kind: number;
  readonly parent?: TsNode;
}
interface TsIdentifier extends TsNode {
  readonly text: string;
}
interface TsStringLiteral extends TsNode {
  readonly text: string;
}
interface TsSourceFile extends TsNode {
  readonly statements: readonly TsNode[];
}
interface TsPropertyAccessExpression extends TsNode {
  readonly expression: TsNode;
  readonly name: TsIdentifier;
}
interface TsCallExpression extends TsNode {
  readonly expression: TsNode;
  readonly arguments: readonly TsNode[];
}
interface TsNamedSpecifier extends TsNode {
  readonly isTypeOnly?: boolean;
  readonly name: TsIdentifier;
  readonly propertyName?: TsIdentifier;
}
interface TsNamespaceBinding extends TsNode {
  readonly name: TsIdentifier;
}
interface TsNamedBindings extends TsNode {
  readonly elements: readonly TsNamedSpecifier[];
}
interface TsImportDeclaration extends TsNode {
  readonly moduleSpecifier: TsNode;
  readonly importClause?: {
    readonly isTypeOnly?: boolean;
    readonly name?: TsIdentifier;
    readonly namedBindings?: TsNode;
  };
}
interface TsExportDeclaration extends TsNode {
  readonly isTypeOnly?: boolean;
  readonly moduleSpecifier?: TsNode;
  readonly exportClause?: TsNode;
}
interface TsNamedDeclaration extends TsNode {
  readonly name?: TsIdentifier;
}
interface TsEnumDeclaration extends TsNode {
  readonly name: TsIdentifier;
}
interface TsVariableDeclaration extends TsNode {
  readonly name: TsNode;
  readonly initializer?: TsNode;
}
interface TsVariableStatement extends TsNode {
  readonly declarationList: { readonly declarations: readonly TsVariableDeclaration[] };
}
interface TsExportAssignment extends TsNode {
  readonly expression: TsNode;
}
interface TsLabeledNode extends TsNode {
  readonly label?: TsIdentifier;
}
interface TsBindingElement extends TsNode {
  readonly name: TsNode;
  readonly propertyName?: TsNode;
  readonly initializer?: TsNode;
}
interface TsBindingPattern extends TsNode {
  readonly elements: readonly TsNode[];
}
interface TsParameterDeclaration extends TsNode {
  readonly name: TsNode;
  readonly initializer?: TsNode;
}
interface TsFunctionLike extends TsNode {
  readonly name?: TsIdentifier;
  readonly parameters: readonly TsParameterDeclaration[];
  readonly body?: TsNode;
}
interface TsBlock extends TsNode {
  readonly statements: readonly TsNode[];
}
interface TsCatchClause extends TsNode {
  readonly variableDeclaration?: TsVariableDeclaration;
  readonly block: TsBlock;
}
interface TsForLike extends TsNode {
  readonly initializer?: TsNode;
  readonly condition?: TsNode;
  readonly incrementor?: TsNode;
  readonly expression?: TsNode;
  readonly statement: TsNode;
}
interface TsModule {
  readonly ScriptTarget: { readonly Latest: number };
  readonly SyntaxKind: {
    readonly ImportKeyword: number;
    readonly ExportKeyword: number;
    readonly DefaultKeyword: number;
  };
  createSourceFile(
    fileName: string,
    sourceText: string,
    languageVersion: number,
    setParentNodes?: boolean,
  ): TsSourceFile;
  forEachChild<T>(node: TsNode, cbNode: (node: TsNode) => T | undefined): T | undefined;
  canHaveModifiers(node: TsNode): boolean;
  getModifiers(node: TsNode): readonly TsNode[] | undefined;
  isTypeNode(node: TsNode): boolean;
  isInterfaceDeclaration(node: TsNode): boolean;
  isTypeAliasDeclaration(node: TsNode): boolean;
  isImportTypeNode(node: TsNode): boolean;
  isJsxElement(node: TsNode): boolean;
  isJsxSelfClosingElement(node: TsNode): boolean;
  isJsxFragment(node: TsNode): boolean;
  isCallExpression(node: TsNode): node is TsCallExpression;
  isStringLiteral(node: TsNode): node is TsStringLiteral;
  isIdentifier(node: TsNode): node is TsIdentifier;
  isPropertyAccessExpression(node: TsNode): node is TsPropertyAccessExpression;
  isPropertyAssignment(node: TsNode): node is TsNamedDeclaration;
  isMethodDeclaration(node: TsNode): node is TsFunctionLike;
  isPropertyDeclaration(node: TsNode): node is TsNamedDeclaration;
  isGetAccessorDeclaration(node: TsNode): node is TsFunctionLike;
  isSetAccessorDeclaration(node: TsNode): node is TsFunctionLike;
  isParameter(node: TsNode): node is TsParameterDeclaration;
  isBindingElement(node: TsNode): node is TsBindingElement;
  isObjectBindingPattern(node: TsNode): node is TsBindingPattern;
  isArrayBindingPattern(node: TsNode): node is TsBindingPattern;
  isVariableDeclaration(node: TsNode): node is TsVariableDeclaration;
  isFunctionDeclaration(node: TsNode): node is TsFunctionLike;
  isClassDeclaration(node: TsNode): node is TsNamedDeclaration;
  isEnumDeclaration(node: TsNode): node is TsEnumDeclaration;
  isEnumMember(node: TsNode): node is TsNamedDeclaration;
  isLabeledStatement(node: TsNode): node is TsLabeledNode;
  isBreakOrContinueStatement(node: TsNode): node is TsLabeledNode;
  isImportDeclaration(node: TsNode): node is TsImportDeclaration;
  isNamespaceImport(node: TsNode): node is TsNamespaceBinding;
  isNamedImports(node: TsNode): node is TsNamedBindings;
  isExportDeclaration(node: TsNode): node is TsExportDeclaration;
  isNamespaceExport(node: TsNode): node is TsNamespaceBinding;
  isNamedExports(node: TsNode): node is TsNamedBindings;
  isVariableStatement(node: TsNode): node is TsVariableStatement;
  isArrowFunction(node: TsNode): node is TsFunctionLike;
  isFunctionExpression(node: TsNode): node is TsFunctionLike;
  isBlock(node: TsNode): node is TsBlock;
  isCatchClause(node: TsNode): node is TsCatchClause;
  isForStatement(node: TsNode): node is TsForLike;
  isForInStatement(node: TsNode): node is TsForLike;
  isForOfStatement(node: TsNode): node is TsForLike;
  isLiteralExpression(node: TsNode): boolean;
  isNoSubstitutionTemplateLiteral(node: TsNode): boolean;
  isExportAssignment(node: TsNode): node is TsExportAssignment;
}

type ImportRef = {
  from: string;
  importedName: string;
};

type DeclScan = {
  hasDom: boolean;
  idents: Set<string>;
  dynImports: string[];
};

type ModuleAnalysis =
  | { wholeDom: true }
  | {
      wholeDom: false;
      imports: Map<string, ImportRef>;
      reExports: Map<string, ImportRef>;
      starReExports: string[];
      decls: Map<string, DeclScan>;
      exportedNames: Map<string, string>;
      moduleInitDom: boolean;
      moduleInitIdents: Set<string>;
      runtimeImportTargets: Set<string>;
    };

let cachedTypeScript: TsModule | null | undefined;

function loadTypeScript(): TsModule | null {
  if (cachedTypeScript !== undefined) return cachedTypeScript;
  try {
    const req = createRequire(import.meta.url);
    cachedTypeScript = req('typescript') as TsModule;
  } catch {
    cachedTypeScript = null;
  }
  return cachedTypeScript;
}

function stripTypeOnlyModuleEdges(source: string): string {
  return source
    .replace(TYPE_ONLY_IMPORT_RE, '')
    .replace(TYPE_ONLY_EXPORT_RE, '')
    .replace(NAMED_TYPE_IMPORT_EXPORT_RE, (full, body: string) => {
      const specifiers = body
        .split(',')
        .map((item) => item.trim())
        .filter(Boolean);
      if (specifiers.length > 0 && specifiers.every((item) => /^type\s+[A-Za-z_$]/.test(item))) {
        return '';
      }
      return full;
    });
}

function walkTestTsFiles(dir: string, out: string[] = []): string[] {
  if (!fs.existsSync(dir)) return out;
  for (const entry of fs.readdirSync(dir, { withFileTypes: true })) {
    if (entry.isDirectory()) {
      if (!SKIP_DIRS.has(entry.name)) {
        walkTestTsFiles(path.join(dir, entry.name), out);
      }
    } else if (entry.isFile() && entry.name.endsWith('.test.ts')) {
      out.push(path.join(dir, entry.name));
    }
  }
  return out;
}

function resolveLocalModule(srcRoot: string, fromFile: string, specifier: string): string | null {
  const isStaticAssetQuery = STATIC_ASSET_QUERY_RE.test(specifier);
  const cleanSpecifier = isStaticAssetQuery
    ? specifier.replace(STATIC_ASSET_QUERY_RE, '')
    : specifier;

  let target: string;
  if (cleanSpecifier.startsWith('@/')) {
    target = path.join(srcRoot, cleanSpecifier.slice(2));
  } else if (cleanSpecifier.startsWith('.')) {
    target = path.resolve(path.dirname(fromFile), cleanSpecifier);
  } else {
    return null;
  }

  if (isStaticAssetQuery) {
    try {
      if (fs.statSync(target).isFile()) return '';
    } catch {
      // Unresolved asset stays conservative.
    }
    return null;
  }

  const ext = path.extname(target);
  if (NON_RUNTIME_LOCAL_EXTS.has(ext)) {
    return '';
  }

  const candidates = [
    target,
    `${target}.ts`,
    `${target}.tsx`,
    `${target}.js`,
    `${target}.mjs`,
    `${target}.cjs`,
    path.join(target, 'index.ts'),
    path.join(target, 'index.tsx'),
    path.join(target, 'index.js'),
  ];
  for (const candidate of candidates) {
    try {
      if (fs.statSync(candidate).isFile()) return candidate;
    } catch {
      // Try next candidate.
    }
  }
  return null;
}

function isDomPackage(specifier: string): boolean {
  return DOM_PACKAGES.has(specifier) || specifier.startsWith('@testing-library/');
}

function isNonValueIdentifier(ts: TsModule, node: TsIdentifier): boolean {
  const parent = node.parent;
  if (!parent) return false;
  return (
    (ts.isPropertyAssignment(parent) && parent.name === node) ||
    (ts.isPropertyAccessExpression(parent) && parent.name === node) ||
    (ts.isMethodDeclaration(parent) && parent.name === node) ||
    (ts.isPropertyDeclaration(parent) && parent.name === node) ||
    (ts.isGetAccessorDeclaration(parent) && parent.name === node) ||
    (ts.isSetAccessorDeclaration(parent) && parent.name === node) ||
    (ts.isParameter(parent) && parent.name === node) ||
    (ts.isBindingElement(parent) && parent.propertyName === node) ||
    (ts.isVariableDeclaration(parent) && parent.name === node) ||
    (ts.isFunctionDeclaration(parent) && parent.name === node) ||
    (ts.isClassDeclaration(parent) && parent.name === node) ||
    (ts.isEnumDeclaration(parent) && parent.name === node) ||
    (ts.isEnumMember(parent) && parent.name === node) ||
    (ts.isLabeledStatement(parent) && parent.label === node) ||
    (ts.isBreakOrContinueStatement(parent) && parent.label === node)
  );
}

function walkTestTsxFiles(dir: string, out: string[] = []): string[] {
  if (!fs.existsSync(dir)) return out;
  for (const entry of fs.readdirSync(dir, { withFileTypes: true })) {
    if (entry.isDirectory()) {
      if (!SKIP_DIRS.has(entry.name)) {
        walkTestTsxFiles(path.join(dir, entry.name), out);
      }
    } else if (entry.isFile() && entry.name.endsWith('.test.tsx')) {
      out.push(path.join(dir, entry.name));
    }
  }
  return out;
}

function walkScriptTestMjsFiles(dir: string, out: string[] = []): string[] {
  if (!fs.existsSync(dir)) return out;
  for (const entry of fs.readdirSync(dir, { withFileTypes: true })) {
    if (entry.isDirectory()) {
      if (!SKIP_DIRS.has(entry.name)) {
        walkScriptTestMjsFiles(path.join(dir, entry.name), out);
      }
    } else if (entry.isFile() && entry.name.endsWith('.test.mjs')) {
      out.push(path.join(dir, entry.name));
    }
  }
  return out;
}

/**
 * Partition `src/**\/*.test.ts`, `src/**\/*.test.tsx`, and `scripts/**\/*.test.mjs`
 * files into provably DOM-free unit tests (`node`, `node-shared`), stateless
 * detached-DOM tests (`jsdom-shared`), and stateless Solid render tests
 * (`jsdom-solid-shared`) while keeping tests with mocks, env/global/storage
 * access, router usage, subprocesses, or stateful dependencies isolated.
 */
export function partitionVitestFiles(frontendRoot: string): {
  nodeFiles: string[];
  nodeSharedFiles: string[];
  nodeIsolatedFiles: string[];
  jsdomSharedFiles: string[];
  jsdomSolidSharedFiles: string[];
} {
  const srcRoot = path.join(frontendRoot, 'src');
  const testFiles = walkTestTsFiles(srcRoot).sort();
  const testTsxFiles = walkTestTsxFiles(srcRoot).sort();

  const sourceCache = new Map<string, string>();
  const directDomCache = new Map<string, boolean>();
  const depsCache = new Map<
    string,
    { unresolvedOrDom: boolean; hasUnresolvedLocal: boolean; localDeps: string[] }
  >();
  const astModuleCache = new Map<string, ModuleAnalysis>();

  const readSource = (filePath: string): string => {
    let cached = sourceCache.get(filePath);
    if (cached === undefined) {
      cached = fs.readFileSync(filePath, 'utf8');
      sourceCache.set(filePath, cached);
    }
    return cached;
  };

  const hasDirectDom = (filePath: string): boolean => {
    let cached = directDomCache.get(filePath);
    if (cached === undefined) {
      cached = DIRECT_DOM_RE.test(readSource(filePath));
      directDomCache.set(filePath, cached);
    }
    return cached;
  };

  const getRuntimeDeps = (
    filePath: string,
  ): { unresolvedOrDom: boolean; hasUnresolvedLocal: boolean; localDeps: string[] } => {
    let cached = depsCache.get(filePath);
    if (cached !== undefined) return cached;

    const stripped = stripTypeOnlyModuleEdges(readSource(filePath));
    const localDeps: string[] = [];
    let unresolvedOrDom = false;
    let hasUnresolvedLocal = false;

    IMPORT_SPECIFIER_RE.lastIndex = 0;
    let match: RegExpExecArray | null;
    while ((match = IMPORT_SPECIFIER_RE.exec(stripped)) !== null) {
      const specifier = match[1];
      if (isDomPackage(specifier)) {
        unresolvedOrDom = true;
        continue;
      }
      if (specifier.startsWith('@/') || specifier.startsWith('.')) {
        const resolved = resolveLocalModule(srcRoot, filePath, specifier);
        if (resolved === null) {
          unresolvedOrDom = true;
          hasUnresolvedLocal = true;
          continue;
        }
        if (resolved !== '') {
          localDeps.push(resolved);
        }
      }
    }

    cached = { unresolvedOrDom, hasUnresolvedLocal, localDeps };
    depsCache.set(filePath, cached);
    return cached;
  };

  const getHoistedFactoryMockedLocalDeps = (entryFile: string): Set<string> => {
    const mocked = new Set<string>();
    const source = readSource(entryFile);
    if (DYNAMIC_MOCK_ESCAPE_RE.test(source)) {
      return mocked;
    }
    HOISTED_FACTORY_MOCK_RE.lastIndex = 0;
    let match: RegExpExecArray | null;
    while ((match = HOISTED_FACTORY_MOCK_RE.exec(source)) !== null) {
      const specifier = match[1];
      if (specifier.startsWith('@/') || specifier.startsWith('.')) {
        const resolved = resolveLocalModule(srcRoot, entryFile, specifier);
        if (resolved) {
          mocked.add(resolved);
        }
      }
    }
    return mocked;
  };

  const fastRequiresJsdom = (entryFile: string, mockedLocalDeps: Set<string>): boolean => {
    const visited = new Set<string>([entryFile]);
    const stack = [entryFile];
    while (stack.length > 0) {
      const current = stack.pop()!;
      if (hasDirectDom(current)) return true;
      const { unresolvedOrDom, localDeps } = getRuntimeDeps(current);
      if (unresolvedOrDom) return true;
      for (const dep of localDeps) {
        if (mockedLocalDeps.has(dep)) continue;
        if (!visited.has(dep)) {
          visited.add(dep);
          stack.push(dep);
        }
      }
    }
    return false;
  };

  const analyzeModuleAst = (ts: TsModule, filePath: string): ModuleAnalysis => {
    const cached = astModuleCache.get(filePath);
    if (cached !== undefined) return cached;

    const text = readSource(filePath);
    if (/@vitest-environment/.test(text) || JEST_DOM_MATCHER_RE.test(text)) {
      const result: ModuleAnalysis = { wholeDom: true };
      astModuleCache.set(filePath, result);
      return result;
    }

    let sourceFile: TsSourceFile;
    try {
      sourceFile = ts.createSourceFile(filePath, text, ts.ScriptTarget.Latest, true);
    } catch {
      const result: ModuleAnalysis = { wholeDom: true };
      astModuleCache.set(filePath, result);
      return result;
    }

    const imports = new Map<string, ImportRef>();
    const reExports = new Map<string, ImportRef>();
    const starReExports: string[] = [];
    const decls = new Map<string, DeclScan>();
    const exportedNames = new Map<string, string>();
    let moduleInitDom = false;
    const moduleInitIdents = new Set<string>();
    const runtimeImportTargets = new Set<string>();

    const resolveImportSource = (specifier: string): string => {
      if (isDomPackage(specifier)) return 'DOM';
      if (specifier.startsWith('@/') || specifier.startsWith('.')) {
        const resolved = resolveLocalModule(srcRoot, filePath, specifier);
        return resolved === null ? 'UNRESOLVED' : resolved === '' ? 'ASSET' : resolved;
      }
      return 'EXTERNAL';
    };

    const recordRuntimeImportTarget = (from: string): void => {
      if (from === 'DOM' || from === 'UNRESOLVED') {
        moduleInitDom = true;
      } else if (from !== 'EXTERNAL' && from !== 'ASSET') {
        runtimeImportTargets.add(from);
      }
    };

    const scanNode = (node: TsNode): DeclScan => {
      let hasDom = false;
      const idents = new Set<string>();
      const dynImports: string[] = [];

      const collectBindingNames = (
        binding: TsNode,
        target: Set<string>,
        shadowed: ReadonlySet<string>,
      ): void => {
        if (ts.isIdentifier(binding)) {
          target.add(binding.text);
          return;
        }
        if (ts.isObjectBindingPattern(binding) || ts.isArrayBindingPattern(binding)) {
          for (const element of binding.elements) {
            if (ts.isBindingElement(element)) {
              if (element.initializer) visit(element.initializer, shadowed);
              collectBindingNames(element.name, target, shadowed);
            }
          }
        }
      };

      const visit = (current: TsNode, shadowed: ReadonlySet<string>): void => {
        if (hasDom) return;
        if (
          ts.isTypeNode(current) ||
          ts.isInterfaceDeclaration(current) ||
          ts.isTypeAliasDeclaration(current) ||
          ts.isImportTypeNode(current)
        ) {
          return;
        }
        if (
          ts.isJsxElement(current) ||
          ts.isJsxSelfClosingElement(current) ||
          ts.isJsxFragment(current)
        ) {
          hasDom = true;
          return;
        }
        if (
          ts.isFunctionDeclaration(current) ||
          ts.isFunctionExpression(current) ||
          ts.isArrowFunction(current) ||
          ts.isMethodDeclaration(current) ||
          ts.isGetAccessorDeclaration(current) ||
          ts.isSetAccessorDeclaration(current)
        ) {
          const nextShadowed = new Set(shadowed);
          for (const param of current.parameters) {
            if (param.initializer) visit(param.initializer, nextShadowed);
            collectBindingNames(param.name, nextShadowed, nextShadowed);
          }
          if (current.body) visit(current.body, nextShadowed);
          return;
        }
        if (ts.isBlock(current)) {
          const blockShadowed = new Set(shadowed);
          for (const stmt of current.statements) {
            if (ts.isVariableStatement(stmt)) {
              for (const decl of stmt.declarationList.declarations) {
                if (decl.initializer) visit(decl.initializer, blockShadowed);
                collectBindingNames(decl.name, blockShadowed, blockShadowed);
              }
            } else {
              if (ts.isFunctionDeclaration(stmt) && stmt.name) {
                blockShadowed.add(stmt.name.text);
              }
              visit(stmt, blockShadowed);
            }
            if (hasDom) return;
          }
          return;
        }
        if (ts.isCatchClause(current)) {
          const catchShadowed = new Set(shadowed);
          if (current.variableDeclaration) {
            collectBindingNames(current.variableDeclaration.name, catchShadowed, catchShadowed);
          }
          visit(current.block, catchShadowed);
          return;
        }
        if (
          ts.isForStatement(current) ||
          ts.isForInStatement(current) ||
          ts.isForOfStatement(current)
        ) {
          const loopShadowed = new Set(shadowed);
          if (current.expression) visit(current.expression, loopShadowed);
          if (current.initializer) {
            if ('declarations' in current.initializer) {
              const declList = current.initializer as {
                readonly declarations: readonly TsVariableDeclaration[];
              };
              for (const decl of declList.declarations) {
                if (decl.initializer) visit(decl.initializer, loopShadowed);
                collectBindingNames(decl.name, loopShadowed, loopShadowed);
              }
            } else {
              visit(current.initializer, loopShadowed);
            }
          }
          if (current.condition) visit(current.condition, loopShadowed);
          if (current.incrementor) visit(current.incrementor, loopShadowed);
          visit(current.statement, loopShadowed);
          return;
        }
        if (ts.isCallExpression(current)) {
          if (current.expression.kind === ts.SyntaxKind.ImportKeyword) {
            const arg = current.arguments[0];
            if (arg && ts.isStringLiteral(arg)) {
              dynImports.push(arg.text);
            } else {
              hasDom = true;
              return;
            }
          } else if (ts.isIdentifier(current.expression) && current.expression.text === 'require') {
            const arg = current.arguments[0];
            if (arg && ts.isStringLiteral(arg)) {
              dynImports.push(arg.text);
            } else {
              hasDom = true;
              return;
            }
          } else if (
            ts.isPropertyAccessExpression(current.expression) &&
            ts.isIdentifier(current.expression.expression) &&
            current.expression.expression.text === 'vi'
          ) {
            const method = current.expression.name.text;
            if (method === 'doMock' || method === 'importActual' || method === 'importMock') {
              const arg = current.arguments[0];
              if (arg && ts.isStringLiteral(arg)) {
                dynImports.push(arg.text);
              } else {
                hasDom = true;
                return;
              }
            } else if (method === 'mock') {
              const arg = current.arguments[0];
              if (!arg || !ts.isStringLiteral(arg)) {
                hasDom = true;
                return;
              }
              if (current.arguments.length === 1) {
                // Automock loads the real module to inspect its exports.
                dynImports.push(arg.text);
              }
            }
          }
        }
        if (ts.isPropertyAccessExpression(current)) {
          if (
            ts.isIdentifier(current.expression) &&
            current.expression.text === 'globalThis' &&
            DOM_GLOBALS.has(current.name.text)
          ) {
            hasDom = true;
            return;
          }
          visit(current.expression, shadowed);
          return;
        }
        if (ts.isIdentifier(current)) {
          if (isNonValueIdentifier(ts, current)) return;
          if (shadowed.has(current.text)) return;
          if (DOM_GLOBALS.has(current.text)) {
            hasDom = true;
            return;
          }
          idents.add(current.text);
          return;
        }
        ts.forEachChild(current, (child) => visit(child, shadowed));
      };

      visit(node, new Set());
      return { hasDom, idents, dynImports };
    };

    for (const stmt of sourceFile.statements) {
      if (ts.isInterfaceDeclaration(stmt) || ts.isTypeAliasDeclaration(stmt)) continue;

      if (ts.isImportDeclaration(stmt)) {
        if (stmt.importClause?.isTypeOnly) continue;
        if (!ts.isStringLiteral(stmt.moduleSpecifier)) {
          moduleInitDom = true;
          continue;
        }
        const from = resolveImportSource(stmt.moduleSpecifier.text);
        if (!stmt.importClause) {
          recordRuntimeImportTarget(from);
          continue;
        }
        const clause = stmt.importClause;
        let hasRuntimeBinding = false;
        if (clause.name) {
          imports.set(clause.name.text, { from, importedName: 'default' });
          hasRuntimeBinding = true;
        }
        if (clause.namedBindings) {
          if (ts.isNamespaceImport(clause.namedBindings)) {
            imports.set(clause.namedBindings.name.text, { from, importedName: '*' });
            hasRuntimeBinding = true;
          } else if (ts.isNamedImports(clause.namedBindings)) {
            for (const element of clause.namedBindings.elements) {
              if (element.isTypeOnly) continue;
              imports.set(element.name.text, {
                from,
                importedName: (element.propertyName ?? element.name).text,
              });
              hasRuntimeBinding = true;
            }
          }
        }
        if (hasRuntimeBinding) {
          recordRuntimeImportTarget(from);
        }
        continue;
      }

      if (ts.isExportDeclaration(stmt)) {
        if (stmt.isTypeOnly) continue;
        if (stmt.moduleSpecifier && ts.isStringLiteral(stmt.moduleSpecifier)) {
          const from = resolveImportSource(stmt.moduleSpecifier.text);
          if (!stmt.exportClause) {
            starReExports.push(from);
            recordRuntimeImportTarget(from);
          } else if (ts.isNamespaceExport(stmt.exportClause)) {
            reExports.set(stmt.exportClause.name.text, { from, importedName: '*' });
            recordRuntimeImportTarget(from);
          } else if (ts.isNamedExports(stmt.exportClause)) {
            let hasRuntime = false;
            for (const element of stmt.exportClause.elements) {
              if (element.isTypeOnly) continue;
              reExports.set(element.name.text, {
                from,
                importedName: (element.propertyName ?? element.name).text,
              });
              hasRuntime = true;
            }
            if (hasRuntime) {
              recordRuntimeImportTarget(from);
            }
          }
        } else if (stmt.exportClause && ts.isNamedExports(stmt.exportClause)) {
          for (const element of stmt.exportClause.elements) {
            if (element.isTypeOnly) continue;
            exportedNames.set(element.name.text, (element.propertyName ?? element.name).text);
          }
        }
        continue;
      }

      const modifiers = ts.canHaveModifiers(stmt) ? ts.getModifiers(stmt) : undefined;
      const isExported = Boolean(
        modifiers?.some((modifier) => modifier.kind === ts.SyntaxKind.ExportKeyword),
      );
      const isDefault = Boolean(
        modifiers?.some((modifier) => modifier.kind === ts.SyntaxKind.DefaultKeyword),
      );

      if (ts.isFunctionDeclaration(stmt) || ts.isClassDeclaration(stmt)) {
        const info = scanNode(stmt);
        const localName = stmt.name ? stmt.name.text : '__default__';
        decls.set(localName, info);
        if (isExported) {
          exportedNames.set(isDefault ? 'default' : localName, localName);
        }
        continue;
      }

      if (ts.isEnumDeclaration(stmt)) {
        const info = scanNode(stmt);
        decls.set(stmt.name.text, info);
        if (isExported) {
          exportedNames.set(stmt.name.text, stmt.name.text);
        }
        continue;
      }

      if (ts.isVariableStatement(stmt)) {
        for (const decl of stmt.declarationList.declarations) {
          const info = scanNode(decl.initializer ?? decl);
          const init = decl.initializer;
          const isLazyOrLiteral =
            !init ||
            ts.isArrowFunction(init) ||
            ts.isFunctionExpression(init) ||
            ts.isLiteralExpression(init) ||
            ts.isNoSubstitutionTemplateLiteral(init);
          if (ts.isIdentifier(decl.name)) {
            decls.set(decl.name.text, info);
            if (isExported) {
              exportedNames.set(decl.name.text, decl.name.text);
            }
            if (!isLazyOrLiteral) {
              if (info.hasDom) moduleInitDom = true;
              for (const ident of info.idents) moduleInitIdents.add(ident);
              for (const dynImport of info.dynImports) {
                recordRuntimeImportTarget(resolveImportSource(dynImport));
              }
            }
          } else {
            if (info.hasDom) moduleInitDom = true;
            for (const ident of info.idents) moduleInitIdents.add(ident);
            for (const dynImport of info.dynImports) {
              recordRuntimeImportTarget(resolveImportSource(dynImport));
            }
          }
        }
        continue;
      }

      if (ts.isExportAssignment(stmt)) {
        const info = scanNode(stmt.expression);
        decls.set('__default__', info);
        exportedNames.set('default', '__default__');
        if (
          !ts.isArrowFunction(stmt.expression) &&
          !ts.isFunctionExpression(stmt.expression) &&
          !ts.isIdentifier(stmt.expression)
        ) {
          if (info.hasDom) moduleInitDom = true;
          for (const ident of info.idents) moduleInitIdents.add(ident);
          for (const dynImport of info.dynImports) {
            recordRuntimeImportTarget(resolveImportSource(dynImport));
          }
        }
        continue;
      }

      const info = scanNode(stmt);
      if (info.hasDom) moduleInitDom = true;
      for (const ident of info.idents) moduleInitIdents.add(ident);
      for (const dynImport of info.dynImports) {
        recordRuntimeImportTarget(resolveImportSource(dynImport));
      }
    }

    const result: ModuleAnalysis = {
      wholeDom: false,
      imports,
      reExports,
      starReExports,
      decls,
      exportedNames,
      moduleInitDom,
      moduleInitIdents,
      runtimeImportTargets,
    };
    astModuleCache.set(filePath, result);
    return result;
  };

  const astRequiresJsdom = (
    ts: TsModule,
    entryFile: string,
    mockedLocalDeps: Set<string>,
  ): boolean => {
    const visiting = new Set<string>();

    const checkDynImport = (fromFile: string, specifier: string): boolean => {
      if (isDomPackage(specifier)) return true;
      if (specifier.startsWith('@/') || specifier.startsWith('.')) {
        const resolved = resolveLocalModule(srcRoot, fromFile, specifier);
        if (resolved === null) return true;
        if (resolved === '') return false;
        return symbolNeedsDom(resolved, '*');
      }
      return false;
    };

    const checkImportRef = (from: string, importedName: string): boolean => {
      if (from === 'DOM' || from === 'UNRESOLVED') return true;
      if (from === 'EXTERNAL' || from === 'ASSET') return false;
      return symbolNeedsDom(from, importedName);
    };

    const identNeedsDom = (
      filePath: string,
      mod: Extract<ModuleAnalysis, { wholeDom: false }>,
      name: string,
    ): boolean => {
      const key = `${filePath}@${name}`;
      if (visiting.has(key)) return false;
      visiting.add(key);

      const imported = mod.imports.get(name);
      if (imported) {
        return checkImportRef(imported.from, imported.importedName);
      }
      const decl = mod.decls.get(name);
      if (decl) {
        if (decl.hasDom) return true;
        for (const dynImport of decl.dynImports) {
          if (checkDynImport(filePath, dynImport)) return true;
        }
        for (const ident of decl.idents) {
          if (identNeedsDom(filePath, mod, ident)) return true;
        }
      }
      return false;
    };

    const checkModuleInit = (filePath: string): boolean => {
      if (mockedLocalDeps.has(filePath)) return false;
      const initKey = `${filePath}::INIT`;
      if (visiting.has(initKey)) return false;
      visiting.add(initKey);

      const rel = path.relative(frontendRoot, filePath).split(path.sep).join('/');
      if (
        NODE_SAFE_GUARDED_INIT_MODULES.has(rel) &&
        /\btypeof\s+window\b/.test(readSource(filePath))
      ) {
        return false;
      }

      const mod = analyzeModuleAst(ts, filePath);
      if (mod.wholeDom || mod.moduleInitDom) return true;
      for (const target of mod.runtimeImportTargets) {
        if (checkModuleInit(target)) return true;
      }
      for (const ident of mod.moduleInitIdents) {
        if (identNeedsDom(filePath, mod, ident)) return true;
      }
      return false;
    };

    const symbolNeedsDom = (filePath: string, symbol: string): boolean => {
      if (mockedLocalDeps.has(filePath)) return false;
      if (checkModuleInit(filePath)) return true;

      if (symbol !== '*') {
        const rel = path.relative(frontendRoot, filePath).split(path.sep).join('/');
        if (
          rel === 'src/i18n/index.ts' &&
          NODE_SAFE_I18N_EXPORTS.has(symbol) &&
          /\btypeof\s+window\b/.test(readSource(filePath))
        ) {
          return false;
        }
      }

      const key = `${filePath}#${symbol}`;
      if (visiting.has(key)) return false;
      visiting.add(key);

      const mod = analyzeModuleAst(ts, filePath);
      if (mod.wholeDom) return true;

      if (symbol === '*') {
        for (const decl of mod.decls.values()) {
          if (decl.hasDom) return true;
          for (const ident of decl.idents) {
            if (identNeedsDom(filePath, mod, ident)) return true;
          }
          for (const dynImport of decl.dynImports) {
            if (checkDynImport(filePath, dynImport)) return true;
          }
        }
        for (const ref of mod.imports.values()) {
          if (checkImportRef(ref.from, ref.importedName)) return true;
        }
        for (const ref of mod.reExports.values()) {
          if (checkImportRef(ref.from, ref.importedName)) return true;
        }
        for (const from of mod.starReExports) {
          if (checkImportRef(from, '*')) return true;
        }
        return false;
      }

      const localName = mod.exportedNames.get(symbol);
      if (localName !== undefined) {
        return identNeedsDom(filePath, mod, localName);
      }
      const reExported = mod.reExports.get(symbol);
      if (reExported) {
        return checkImportRef(reExported.from, reExported.importedName);
      }
      if (mod.starReExports.length > 0) {
        for (const from of mod.starReExports) {
          if (checkImportRef(from, symbol)) return true;
        }
      }
      if (mod.decls.has(symbol)) {
        return identNeedsDom(filePath, mod, symbol);
      }
      // Conservative fallback for unknown or destructured exports.
      return symbolNeedsDom(filePath, '*');
    };

    return symbolNeedsDom(entryFile, '*');
  };

  let tsModule: TsModule | null | undefined;
  const nodeSharedFiles: string[] = [];
  const nodeIsolatedFiles: string[] = [];
  const jsdomSharedFiles: string[] = [];
  const jsdomSolidSharedFiles: string[] = [];
  const statefulDepCache = new Map<string, boolean>();
  const statefulSolidDepCache = new Map<string, boolean>();

  const hasStatefulSharedDep = (entryFile: string): boolean => {
    const entryDeps = getRuntimeDeps(entryFile);
    if (entryDeps.hasUnresolvedLocal) return true;
    const visited = new Set<string>();
    const queue = [...entryDeps.localDeps];
    while (queue.length > 0) {
      const current = queue.pop()!;
      if (visited.has(current)) continue;
      visited.add(current);

      const rel = path.relative(frontendRoot, current).split(path.sep).join('/');
      // src/i18n/ and temperature.ts are read-only unless a test/dep calls their
      // guarded mutators; relativeTimeClock.ts disposes its shared tick via onCleanup;
      // localStorage.ts has no module-level mutable state and cleans up its window
      // listeners via onCleanup while shared-reset/solid-shared clear storage in afterAll.
      if (
        rel.startsWith('src/i18n/') ||
        rel === 'src/utils/temperature.ts' ||
        rel === 'src/utils/relativeTimeClock.ts' ||
        rel === 'src/utils/localStorage.ts'
      ) {
        continue;
      }

      let cached = statefulDepCache.get(current);
      if (cached === undefined) {
        const depSource = stripCommentsForStateScan(readSource(current));
        cached = rel.startsWith('src/stores/') || SHARED_NODE_DEP_STATE_RE.test(depSource);
        statefulDepCache.set(current, cached);
      }
      if (cached) return true;

      const nextDeps = getRuntimeDeps(current);
      if (nextDeps.hasUnresolvedLocal) return true;
      for (const next of nextDeps.localDeps) {
        if (!visited.has(next)) {
          queue.push(next);
        }
      }
    }
    return false;
  };

  const hasStatefulSolidDep = (entryFile: string): boolean => {
    const entryDeps = getRuntimeDeps(entryFile);
    if (entryDeps.hasUnresolvedLocal) return true;
    const visited = new Set<string>();
    const queue = [...entryDeps.localDeps];
    while (queue.length > 0) {
      const current = queue.pop()!;
      if (visited.has(current)) continue;
      visited.add(current);

      const rel = path.relative(frontendRoot, current).split(path.sep).join('/');
      // Read-only, self-cleaning (onCleanup), or storage-resettable (cleared in
      // vitest.setup.solid-shared.ts afterAll) shared modules whose mutators are
      // guarded above.
      if (
        rel.startsWith('src/i18n/') ||
        rel === 'src/utils/temperature.ts' ||
        rel === 'src/utils/relativeTimeClock.ts' ||
        rel === 'src/utils/localStorage.ts' ||
        rel === 'src/hooks/useBreakpoint.ts' ||
        rel === 'src/hooks/useKioskMode.ts' ||
        rel === 'src/utils/url.ts' ||
        rel === 'src/hooks/usePersistentSignal.ts' ||
        rel === 'src/utils/searchHistory.ts'
      ) {
        continue;
      }

      let cached = statefulSolidDepCache.get(current);
      if (cached === undefined) {
        const depSource = stripCommentsForStateScan(readSource(current));
        cached =
          rel.startsWith('src/stores/') ||
          rel === 'src/utils/apiClient.ts' ||
          SHARED_SOLID_DEP_STATE_RE.test(depSource) ||
          TOP_LEVEL_REACTIVE_RE.test(depSource);
        statefulSolidDepCache.set(current, cached);
      }
      if (cached) return true;

      const nextDeps = getRuntimeDeps(current);
      if (nextDeps.hasUnresolvedLocal) return true;
      for (const next of nextDeps.localDeps) {
        if (!visited.has(next)) {
          queue.push(next);
        }
      }
    }
    return false;
  };

  const canShareNodeIsolate = (filePath: string): boolean => {
    const source = readSource(filePath);
    if (/@vitest-environment/.test(source) || needsNonEnglishLocalesForSource(source)) {
      return false;
    }
    if (SHARED_NODE_UNSAFE_RE.test(stripCommentsForStateScan(source))) {
      return false;
    }
    return !hasStatefulSharedDep(filePath);
  };

  const canShareJsdomIsolate = (filePath: string): boolean => {
    const source = readSource(filePath);
    if (
      /@vitest-environment/.test(source) ||
      needsJestDomForSource(filePath, source) ||
      needsNonEnglishLocalesForSource(source)
    ) {
      return false;
    }
    if (SHARED_JSDOM_UNSAFE_RE.test(stripCommentsForStateScan(source))) {
      return false;
    }
    return !hasStatefulSharedDep(filePath);
  };

  const canShareSolidJsdomIsolate = (filePath: string): boolean => {
    const source = readSource(filePath);
    if (/@vitest-environment/.test(source) || needsNonEnglishLocalesForSource(source)) {
      return false;
    }
    const stripped = stripCommentsForStateScan(source);
    if (SHARED_SOLID_UNSAFE_RE.test(stripped) || TOP_LEVEL_REACTIVE_RE.test(stripped)) {
      return false;
    }
    return !hasStatefulSolidDep(filePath);
  };

  for (const filePath of testFiles) {
    const mockedLocalDeps = getHoistedFactoryMockedLocalDeps(filePath);
    let isNode = !fastRequiresJsdom(filePath, mockedLocalDeps);

    if (!isNode) {
      const entrySource = readSource(filePath);
      if (!/@vitest-environment/.test(entrySource) && !JEST_DOM_MATCHER_RE.test(entrySource)) {
        if (tsModule === undefined) {
          tsModule = loadTypeScript();
        }
        if (tsModule && !astRequiresJsdom(tsModule, filePath, mockedLocalDeps)) {
          isNode = true;
        }
      }
    }

    const relPath = path.relative(frontendRoot, filePath).split(path.sep).join('/');
    if (!isNode) {
      if (canShareJsdomIsolate(filePath)) {
        jsdomSharedFiles.push(relPath);
      } else if (canShareSolidJsdomIsolate(filePath)) {
        jsdomSolidSharedFiles.push(relPath);
      }
      continue;
    }

    if (canShareNodeIsolate(filePath)) {
      nodeSharedFiles.push(relPath);
    } else {
      nodeIsolatedFiles.push(relPath);
    }
  }

  for (const filePath of testTsxFiles) {
    if (canShareSolidJsdomIsolate(filePath)) {
      jsdomSolidSharedFiles.push(path.relative(frontendRoot, filePath).split(path.sep).join('/'));
    }
  }

  const scriptsTestsRoot = path.join(frontendRoot, 'scripts', '__tests__');
  for (const filePath of walkScriptTestMjsFiles(scriptsTestsRoot).sort()) {
    const source = readSource(filePath);
    if (/@vitest-environment/.test(source) || DIRECT_DOM_RE.test(source)) {
      continue;
    }
    nodeIsolatedFiles.push(path.relative(frontendRoot, filePath).split(path.sep).join('/'));
  }

  nodeSharedFiles.sort();
  nodeIsolatedFiles.sort();
  jsdomSharedFiles.sort();
  jsdomSolidSharedFiles.sort();
  const nodeFiles = [...nodeSharedFiles, ...nodeIsolatedFiles].sort();

  return {
    nodeFiles,
    nodeSharedFiles,
    nodeIsolatedFiles,
    jsdomSharedFiles,
    jsdomSolidSharedFiles,
  };
}
