import fs from 'node:fs';
import os from 'node:os';
import path from 'node:path';
import { afterEach, describe, expect, it } from 'vitest';
import {
  enableVitestCompileCache,
  needsJestDomForSource,
  needsNonEnglishLocalesForSource,
  partitionVitestFiles,
  stripSolidAutoJestDom,
} from '../../../vitest.projects';
import { needsFastWaitForForSource } from '../../../vitest.setup.helpers';

const tempDirs: string[] = [];

function createFixtureRoot(files: Record<string, string>): string {
  const root = fs.mkdtempSync(path.join(os.tmpdir(), 'pulse-vitest-projects-'));
  tempDirs.push(root);
  for (const [relPath, content] of Object.entries(files)) {
    const fullPath = path.join(root, relPath);
    fs.mkdirSync(path.dirname(fullPath), { recursive: true });
    fs.writeFileSync(fullPath, content, 'utf8');
  }
  return root;
}

describe('vitest project partitioning and conditional setup helpers', () => {
  afterEach(() => {
    while (tempDirs.length > 0) {
      const dir = tempDirs.pop()!;
      fs.rmSync(dir, { recursive: true, force: true });
    }
  });

  it('classifies pure .test.ts files as node while keeping DOM, TSX, and unresolved imports in jsdom', () => {
    const root = createFixtureRoot({
      'src/utils/pure.ts': 'export const add = (a: number, b: number) => a + b;\n',
      'src/utils/domHelper.ts':
        'export type DomState = { ready: boolean };\nexport const readTitle = () => document.title;\n',
      'src/utils/__tests__/pure.test.ts':
        "import { add } from '@/utils/pure';\nimport type { DomState } from '@/utils/domHelper';\nexport const state: DomState = { ready: add(1, 2) === 3 };\n",
      'src/utils/__tests__/directDom.test.ts': 'export const title = window.location.href;\n',
      'src/utils/__tests__/transitiveDom.test.ts':
        "import { readTitle } from '@/utils/domHelper';\nexport const value = readTitle();\n",
      'src/utils/__tests__/explicitEnv.test.ts':
        '// @vitest-environment node\nexport const ok = true;\n',
      'src/utils/__tests__/unresolvedImport.test.ts':
        "import { missing } from '@/utils/doesNotExist';\nexport const value = missing;\n",
      'src/components/__tests__/Widget.test.tsx': "export const Widget = () => 'ok';\n",
    });

    const { nodeFiles } = partitionVitestFiles(root);
    expect(nodeFiles).toEqual(['src/utils/__tests__/pure.test.ts']);
  });

  it('ignores multi-line and inline type-only edges without skipping mixed or adjacent runtime imports', () => {
    const root = createFixtureRoot({
      'src/utils/domHelper.ts':
        'export type DomState = { ready: boolean };\nexport type DomMode = "a" | "b";\nexport const readTitle = () => document.title;\n',
      'src/utils/__tests__/multilineTypeOnly.test.ts': [
        'import type {',
        '  DomMode,',
        '  DomState,',
        "} from '@/utils/domHelper';",
        'export const state: DomState = { ready: true };',
        'export const mode: DomMode = "a";',
      ].join('\n'),
      'src/utils/__tests__/inlineTypeOnly.test.ts':
        "import { type DomState, type DomMode } from '@/utils/domHelper';\nexport const ok: [DomState, DomMode] = [{ ready: true }, 'a'];\n",
      'src/utils/__tests__/mixedTypeAndRuntime.test.ts':
        "import { type DomState, readTitle } from '@/utils/domHelper';\nexport const state: DomState = { ready: Boolean(readTitle()) };\n",
      'src/utils/__tests__/unterminatedExportTypeBeforeRuntime.test.ts':
        "export type LocalFlag = boolean\nimport { readTitle } from '@/utils/domHelper'\nexport const title = readTitle()\n",
    });

    const { nodeFiles } = partitionVitestFiles(root);
    expect(nodeFiles).toEqual([
      'src/utils/__tests__/inlineTypeOnly.test.ts',
      'src/utils/__tests__/multilineTypeOnly.test.ts',
    ]);
  });

  it('skips local DOM modules replaced by top-level zero-arg factory vi.mock unless unmock/importActual is present', () => {
    const root = createFixtureRoot({
      'src/utils/domClient.ts': 'export const readCookie = () => document.cookie;\n',
      'src/api/clientConsumer.ts':
        "import { readCookie } from '@/utils/domClient';\nexport const getToken = () => readCookie();\n",
      'src/api/__tests__/factoryMocked.test.ts': [
        "import { vi } from 'vitest';",
        "vi.mock('@/utils/domClient', () => ({ readCookie: () => 'tok' }));",
        "import { getToken } from '../clientConsumer';",
        'export const value = getToken();',
      ].join('\n'),
      'src/api/__tests__/automocked.test.ts': [
        "import { vi } from 'vitest';",
        "vi.mock('@/utils/domClient');",
        "import { getToken } from '../clientConsumer';",
        'export const value = getToken();',
      ].join('\n'),
      'src/api/__tests__/partialMock.test.ts': [
        "import { vi } from 'vitest';",
        "vi.mock('@/utils/domClient', async (importOriginal) => ({ ...(await importOriginal()) }));",
        "import { getToken } from '../clientConsumer';",
        'export const value = getToken();',
      ].join('\n'),
      'src/api/__tests__/doMocked.test.ts': [
        "import { vi } from 'vitest';",
        "vi.doMock('@/utils/domClient', () => ({ readCookie: () => 'tok' }));",
        "import { getToken } from '../clientConsumer';",
        'export const value = getToken();',
      ].join('\n'),
      'src/api/__tests__/resetModulesMock.test.ts': [
        "import { vi } from 'vitest';",
        "vi.mock('@/utils/domClient', () => ({ readCookie: () => 'tok' }));",
        'vi.resetModules();',
        "import { getToken } from '../clientConsumer';",
        'export const value = getToken();',
      ].join('\n'),
    });

    const { nodeFiles } = partitionVitestFiles(root);
    expect(nodeFiles).toEqual(['src/api/__tests__/factoryMocked.test.ts']);
  });

  it('detects jest-dom matcher and waitFor usage from source across both TS and TSX files', () => {
    expect(needsJestDomForSource('src/components/Foo.test.tsx', 'expect(1).toBe(1)')).toBe(false);
    expect(
      needsJestDomForSource('src/components/Foo.test.tsx', 'expect(el).toBeInTheDocument()'),
    ).toBe(true);
    expect(needsJestDomForSource('src/utils/bar.test.ts', 'expect(el).toBeInTheDocument()')).toBe(
      true,
    );
    expect(needsJestDomForSource('src/utils/bar.test.ts', 'expect(add(1, 2)).toBe(3)')).toBe(false);

    expect(
      needsFastWaitForForSource(
        'src/components/Foo.test.tsx',
        "import { render, screen } from '@solidjs/testing-library';\nexpect(screen.getByText('ok')).toBeTruthy();",
      ),
    ).toBe(false);
    expect(
      needsFastWaitForForSource(
        'src/components/Foo.test.tsx',
        'await waitFor(() => expect(ready()).toBe(true));',
      ),
    ).toBe(true);
    expect(
      needsFastWaitForForSource(
        'src/components/Foo.test.tsx',
        "await screen.findByText('Loaded');",
      ),
    ).toBe(true);
    expect(
      needsFastWaitForForSource(
        'src/utils/bar.test.ts',
        'await waitForElementToBeRemoved(() => el);',
      ),
    ).toBe(true);
  });

  it('detects non-English locale tests while skipping English-only tests', () => {
    expect(needsNonEnglishLocalesForSource("setActiveLocale('de-DE')")).toBe(true);
    expect(needsNonEnglishLocalesForSource("expect(t('key', {}, 'fr')).toBe('Oui')")).toBe(true);
    expect(needsNonEnglishLocalesForSource('navigator.language')).toBe(true);
    expect(needsNonEnglishLocalesForSource("expect(formatBytes(1024)).toBe('1 KB')")).toBe(false);
  });

  it('classifies static asset query imports and prose comments without false jsdom fallbacks', () => {
    const rawQuery = ['?', 'raw'].join('');
    const root = createFixtureRoot({
      'src/components/Card.tsx': 'export const Card = () => <div>{document.title}</div>;\n',
      'src/utils/docs.ts':
        '// URL for a shipped document. Handles jsdom fallback prose.\nexport const docUrl = (name: string) => `/docs/${name}`;\n',
      'src/utils/__tests__/rawAsset.test.ts': `import cardSource from '@/components/Card.tsx${rawQuery}';\nexport const len = cardSource.length;\n`,
      'src/utils/__tests__/missingRawAsset.test.ts': `import missingSource from '@/components/Missing.tsx${rawQuery}';\nexport const len = missingSource.length;\n`,
      'src/utils/__tests__/commentProse.test.ts':
        "import { docUrl } from '@/utils/docs';\n// Checks the shipped document. link\nexport const url = docUrl('API.md');\n",
    });

    const { nodeFiles } = partitionVitestFiles(root);
    expect(nodeFiles).toEqual([
      'src/utils/__tests__/commentProse.test.ts',
      'src/utils/__tests__/rawAsset.test.ts',
    ]);
  });

  it('tracks export-level DOM reachability and module top-level init conservatively', () => {
    const root = createFixtureRoot({
      'src/utils/mixed.ts': [
        'export const pureFormat = (n: number) => `${n}%`;',
        'export const readViewport = () => window.innerWidth;',
        "export const checkBrowser = () => typeof window !== 'undefined';",
      ].join('\n'),
      'src/utils/initDom.ts': [
        'const initialTitle = document.title;',
        'export const PURE_CONSTANT = "ok";',
        'export const getTitle = () => initialTitle;',
      ].join('\n'),
      'src/utils/routerDep.ts': [
        "import { A } from '@solidjs/router';",
        'export const PURE_LABEL = "route";',
        'export const LinkComponent = A;',
      ].join('\n'),
      'src/utils/__tests__/pureExportOnly.test.ts':
        "import { pureFormat } from '@/utils/mixed';\nexport const out = pureFormat(42);\n",
      'src/utils/__tests__/domExportUsed.test.ts':
        "import { readViewport } from '@/utils/mixed';\nexport const out = readViewport();\n",
      'src/utils/__tests__/typeofWindowExportUsed.test.ts':
        "import { checkBrowser } from '@/utils/mixed';\nexport const out = checkBrowser();\n",
      'src/utils/__tests__/initDomImported.test.ts':
        "import { PURE_CONSTANT } from '@/utils/initDom';\nexport const out = PURE_CONSTANT;\n",
      'src/utils/__tests__/routerDepImported.test.ts':
        "import { PURE_LABEL } from '@/utils/routerDep';\nexport const out = PURE_LABEL;\n",
    });

    const { nodeFiles } = partitionVitestFiles(root);
    expect(nodeFiles).toEqual(['src/utils/__tests__/pureExportOnly.test.ts']);
  });

  it('strips vite-plugin-solid auto-injected jest-dom setup entries while preserving other test config', async () => {
    const wrapped = stripSolidAutoJestDom({
      async config(_userConfig: unknown, _env: unknown) {
        return {
          test: {
            server: { deps: { external: [/solid-js/] } },
            setupFiles: ['@testing-library/jest-dom/vitest', './custom-setup.ts'],
          },
        };
      },
    });
    const resolved = (await wrapped.config?.({}, {})) as {
      test?: { server?: { deps?: { external?: RegExp[] } }; setupFiles?: string[] };
    };
    expect(resolved.test?.setupFiles).toEqual(['./custom-setup.ts']);
    expect(resolved.test?.server?.deps?.external).toEqual([/solid-js/]);

    const realSolid = (await import('vite-plugin-solid')).default;
    const wrappedReal = stripSolidAutoJestDom(
      realSolid({ hot: false }) as {
        config?: (userConfig: unknown, env: unknown) => Promise<unknown> | unknown;
      },
    );
    const realResolved = (await wrappedReal.config?.(
      { mode: 'test', test: { setupFiles: ['./vitest.setup.ts'] } },
      { mode: 'test', command: 'serve' },
    )) as { test?: { setupFiles?: unknown[] } } | null;
    const realSetupFiles = realResolved?.test?.setupFiles ?? [];
    expect(
      realSetupFiles.some((entry) => typeof entry === 'string' && /jest-dom/.test(entry)),
    ).toBe(false);
  });

  it('splits stateless node tests into nodeSharedFiles while isolating mocks, env, stores, and script tests', () => {
    const root = createFixtureRoot({
      'src/utils/pureMath.ts': 'export const double = (n: number) => n * 2;\n',
      'src/stores/session.ts': 'export let activeUser = "anon";\n',
      'src/utils/__tests__/stateless.test.ts':
        "import { double } from '@/utils/pureMath';\nexport const out = double(21);\n",
      'src/utils/__tests__/withSpy.test.ts':
        "import { vi } from 'vitest';\nimport { double } from '@/utils/pureMath';\nexport const spy = vi.spyOn(Math, 'max');\nexport const out = double(2);\n",
      'src/utils/__tests__/withStubGlobal.test.ts':
        "import { vi } from 'vitest';\nvi.stubGlobal('fetch', vi.fn());\nexport const ok = true;\n",
      'src/utils/__tests__/withEnv.test.ts': 'export const flag = process.env.PULSE_TEST;\n',
      'src/utils/__tests__/withStore.test.ts':
        "import { activeUser } from '@/stores/session';\nexport const who = activeUser;\n",
      'scripts/__tests__/pureScript.test.mjs': 'export const ok = true;\n',
      'scripts/__tests__/domScript.test.mjs': 'export const title = document.title;\n',
      'scripts/__tests__/explicitScript.test.mjs':
        '// @vitest-environment node\nexport const ok = true;\n',
    });

    const { nodeFiles, nodeSharedFiles, nodeIsolatedFiles } = partitionVitestFiles(root);
    expect(nodeSharedFiles).toEqual([
      'src/utils/__tests__/stateless.test.ts',
      'src/utils/__tests__/withSpy.test.ts',
    ]);
    expect(nodeIsolatedFiles).toEqual([
      'scripts/__tests__/pureScript.test.mjs',
      'src/utils/__tests__/withEnv.test.ts',
      'src/utils/__tests__/withStore.test.ts',
      'src/utils/__tests__/withStubGlobal.test.ts',
    ]);
    expect(nodeFiles).toEqual([...nodeSharedFiles, ...nodeIsolatedFiles].sort());
  });

  it('splits stateless detached-DOM tests into jsdomSharedFiles while isolating global DOM mutation, mocks, env writes, and Solid UI tests', () => {
    const root = createFixtureRoot({
      'src/utils/docRender.ts': 'export const render = (s: string) => `<p>${s}</p>`;\n',
      'src/stores/app.ts': 'export let active = false;\n',
      'src/utils/__tests__/detachedDom.test.ts': [
        "import { render } from '@/utils/docRender';",
        'const envInput = process.env.PULSE_GUIDE_INPUT;',
        'const el = document.createElement("article");',
        'el.innerHTML = render(envInput ?? "ok");',
        'export const text = el.textContent;',
      ].join('\n'),
      'src/utils/__tests__/mutatesBody.test.ts':
        'document.body.innerHTML = "<div />";\nexport const ok = true;\n',
      'src/utils/__tests__/mutatesWindow.test.ts': 'export const href = window.location.href;\n',
      'src/utils/__tests__/writesEnv.test.ts':
        'process.env.PULSE_GUIDE_INPUT = "/tmp/x";\nconst el = document.createElement("div");\nexport const tag = el.tagName;\n',
      'src/utils/__tests__/usesJestDom.test.ts':
        'const el = document.createElement("div");\nexpect(el).toBeInTheDocument();\n',
      'src/utils/__tests__/usesSolid.test.ts':
        'import { render } from "@solidjs/testing-library";\nexport const r = render;\n',
      'src/utils/__tests__/usesStore.test.ts':
        'import { active } from "@/stores/app";\nconst el = document.createElement("div");\nexport const out = [active, el.tagName];\n',
      'src/utils/globalSanitizer.ts':
        'import DOMPurify from "dompurify";\nDOMPurify.addHook("afterSanitizeAttributes", () => {});\nexport const clean = (s: string) => DOMPurify.sanitize(s);\n',
      'src/utils/__tests__/usesGlobalSanitizer.test.ts':
        'import { clean } from "@/utils/globalSanitizer";\nconst el = document.createElement("div");\nel.innerHTML = clean("<p>hi</p>");\nexport const out = el.textContent;\n',
      'src/utils/__tests__/unresolvedDep.test.ts':
        'import { missing } from "@/utils/nope";\nconst el = document.createElement("div");\nexport const out = [missing, el.tagName];\n',
    });

    const { nodeFiles, jsdomSharedFiles, jsdomSolidSharedFiles } = partitionVitestFiles(root);
    expect(nodeFiles).toEqual([]);
    expect(jsdomSharedFiles).toEqual(['src/utils/__tests__/detachedDom.test.ts']);
    expect(jsdomSolidSharedFiles).toEqual([
      'src/utils/__tests__/usesJestDom.test.ts',
      'src/utils/__tests__/usesSolid.test.ts',
    ]);
  });

  it('shares jsdom and Solid tests using resettable spies, fake timers, or direct storage while keeping mocks and storage deps isolated', () => {
    const root = createFixtureRoot({
      'src/utils/docRender.ts': 'export const render = (s: string) => `<p>${s}</p>`;\n',
      'src/components/Badge.tsx':
        'export function Badge(props: { label: string }) { return <span>{props.label}</span>; }\n',
      'src/utils/__tests__/detachedSpy.test.ts': [
        "import { vi } from 'vitest';",
        "import { render } from '@/utils/docRender';",
        'vi.useFakeTimers();',
        "const spy = vi.spyOn(Date, 'now').mockReturnValue(123);",
        "localStorage.setItem('k', 'v');",
        'const el = document.createElement("div");',
        'el.innerHTML = render(String(spy()));',
        'export const out = el.textContent;',
      ].join('\n'),
      'src/utils/__tests__/detachedStubGlobal.test.ts': [
        "import { vi } from 'vitest';",
        "vi.stubGlobal('fetch', vi.fn());",
        'const el = document.createElement("div");',
        'export const out = el.tagName;',
      ].join('\n'),
      'src/components/__tests__/BadgeSpy.test.tsx': [
        "import { render, screen } from '@solidjs/testing-library';",
        "import { vi } from 'vitest';",
        "import { Badge } from '../Badge';",
        'export const check = () => {',
        '  vi.useFakeTimers();',
        "  localStorage.setItem('mode', 'compact');",
        "  vi.spyOn(Date, 'now').mockReturnValue(42);",
        '  render(() => <Badge label="ok" />);',
        '  return screen.getByText("ok");',
        '};',
      ].join('\n'),
      'src/components/__tests__/BadgeStubGlobal.test.tsx': [
        "import { vi } from 'vitest';",
        "import { Badge } from '../Badge';",
        "vi.stubGlobal('matchMedia', vi.fn());",
        'export const out = Badge;',
      ].join('\n'),
    });

    const { nodeFiles, jsdomSharedFiles, jsdomSolidSharedFiles } = partitionVitestFiles(root);
    expect(nodeFiles).toEqual([]);
    expect(jsdomSharedFiles).toEqual(['src/utils/__tests__/detachedSpy.test.ts']);
    expect(jsdomSolidSharedFiles).toEqual(['src/components/__tests__/BadgeSpy.test.tsx']);
  });

  it('splits stateless Solid render tests into jsdomSolidSharedFiles while isolating mocks, router, global DOM/storage, stores, apiClient, and top-level reactive state', () => {
    const root = createFixtureRoot({
      'src/i18n/index.ts':
        'import { createSignal } from "solid-js";\nexport const [locale] = createSignal("en");\nexport const t = (k: string) => k;\n',
      'src/stores/app.ts': 'export let active = false;\n',
      'src/utils/apiClient.ts': 'export const apiFetch = async () => null;\n',
      'src/utils/clock.ts':
        'import { createSignal } from "solid-js";\nexport const [nowTick] = createSignal(0);\n',
      'src/utils/storagePref.ts': 'export const readPref = () => localStorage.getItem("pref");\n',
      'src/components/Badge.tsx':
        'import { createSignal } from "solid-js";\nimport { t } from "@/i18n";\nexport function Badge() { const [open] = createSignal(false); return <span>{open() ? t("a") : t("b")}</span>; }\n',
      'src/components/__tests__/Badge.test.tsx': [
        'import { render, screen } from "@solidjs/testing-library";',
        'import { Badge } from "../Badge";',
        'export const check = () => { render(() => <Badge />); return screen.getByText("b"); };',
      ].join('\n'),
      'src/components/__tests__/BadgeMocked.test.tsx': [
        'import { vi } from "vitest";',
        'vi.mock("../Badge", () => ({ Badge: () => <span /> }));',
        'export const ok = true;',
      ].join('\n'),
      'src/components/__tests__/BadgeRouter.test.tsx': [
        'import { A } from "@solidjs/router";',
        'export const link = A;',
      ].join('\n'),
      'src/components/__tests__/BadgeStore.test.tsx': [
        'import { active } from "@/stores/app";',
        'export const out = active;',
      ].join('\n'),
      'src/components/__tests__/BadgeApiClient.test.tsx': [
        'import { apiFetch } from "@/utils/apiClient";',
        'export const out = apiFetch;',
      ].join('\n'),
      'src/components/__tests__/BadgeTopLevelSignal.test.tsx': [
        'import { nowTick } from "@/utils/clock";',
        'export const out = nowTick();',
      ].join('\n'),
      'src/components/__tests__/BadgeStorageDep.test.tsx': [
        'import { readPref } from "@/utils/storagePref";',
        'export const out = readPref();',
      ].join('\n'),
      'src/components/__tests__/BadgeLocale.test.tsx': [
        'import { Badge } from "../Badge";',
        'export const label = "de-DE";',
        'export const fn = Badge;',
      ].join('\n'),
      'src/components/__tests__/BadgeWindow.test.tsx': [
        'import { Badge } from "../Badge";',
        'export const w = window.innerWidth;',
        'export const fn = Badge;',
      ].join('\n'),
      'src/components/__tests__/BadgeUnresolved.test.tsx': [
        'import { missing } from "@/components/Missing";',
        'export const out = missing;',
      ].join('\n'),
    });

    const { nodeFiles, jsdomSharedFiles, jsdomSolidSharedFiles } = partitionVitestFiles(root);
    expect(nodeFiles).toEqual([]);
    expect(jsdomSharedFiles).toEqual([]);
    expect(jsdomSolidSharedFiles).toEqual(['src/components/__tests__/Badge.test.tsx']);
  });

  it('ignores lexically shadowed local DOM-global names while catching real global reads and globalThis access', () => {
    const root = createFixtureRoot({
      'src/utils/shadowed.ts': [
        'export function describeWindow(seconds?: number): string {',
        '  const window = seconds ?? 0;',
        '  return window > 0 ? `${window}s` : "now";',
        '}',
        'export function formatNode(node: string): string {',
        '  return node.trim();',
        '}',
        'export function readBeforeShadow(): number {',
        '  const window = globalThis.window.innerWidth;',
        '  return window;',
        '}',
        'export function readWindowInInit(): number {',
        '  const width = window.innerWidth;',
        '  return width;',
        '}',
        'export function shadowOwnInit(): number {',
        '  const window = window.innerWidth;',
        '  return window;',
        '}',
      ].join('\n'),
      'src/utils/__tests__/shadowedLocal.test.ts':
        "import { describeWindow, formatNode } from '@/utils/shadowed';\nexport const out = [describeWindow(30), formatNode(' a ')];\n",
      'src/utils/__tests__/globalThisRead.test.ts':
        "import { readBeforeShadow } from '@/utils/shadowed';\nexport const out = readBeforeShadow();\n",
      'src/utils/__tests__/realWindowRead.test.ts':
        "import { readWindowInInit } from '@/utils/shadowed';\nexport const out = readWindowInInit();\n",
      'src/utils/__tests__/shadowOwnInit.test.ts':
        "import { shadowOwnInit } from '@/utils/shadowed';\nexport const out = shadowOwnInit();\n",
    });

    const { nodeFiles } = partitionVitestFiles(root);
    expect(nodeFiles).toEqual(['src/utils/__tests__/shadowedLocal.test.ts']);
  });

  it('shares read-only temperature and self-cleaning relativeTimeClock deps while isolating temperatureStore mutations', () => {
    const root = createFixtureRoot({
      'src/utils/localStorage.ts':
        'export const STORAGE_KEYS = { TEMPERATURE_UNIT: "temp" };\nexport const read = () => localStorage.getItem("temp");\n',
      'src/utils/temperature.ts': [
        'import { createRoot, createSignal } from "solid-js";',
        'import { STORAGE_KEYS } from "./localStorage";',
        'export const temperatureStore = createRoot(() => { const [unit, setUnit] = createSignal("celsius"); return { unit, setUnit }; });',
        'export const formatTemperature = (c: number) => `${c}°C (${STORAGE_KEYS.TEMPERATURE_UNIT})`;',
      ].join('\n'),
      'src/utils/relativeTimeClock.ts': [
        'import { createSignal, onCleanup } from "solid-js";',
        'const [tick] = createSignal(0);',
        'export const useRelativeTimeNow = () => { onCleanup(() => {}); return () => tick(); };',
      ].join('\n'),
      'src/utils/tempPanel.ts': [
        'import { temperatureStore } from "./temperature";',
        'export const switchUnit = () => temperatureStore.setUnit("fahrenheit");',
      ].join('\n'),
      'src/utils/__tests__/readOnlyTemp.test.ts':
        "import { formatTemperature } from '@/utils/temperature';\nexport const out = formatTemperature(42);\n",
      'src/utils/__tests__/mutatesTemp.test.ts':
        "import { temperatureStore } from '@/utils/temperature';\ntemperatureStore.setUnit('fahrenheit');\n",
      'src/utils/__tests__/callsTempMutator.test.ts':
        "import { switchUnit } from '@/utils/tempPanel';\nexport const out = switchUnit;\n",
      'src/components/TempBadge.tsx': [
        'import { formatTemperature } from "@/utils/temperature";',
        'import { useRelativeTimeNow } from "@/utils/relativeTimeClock";',
        'export function TempBadge() { const now = useRelativeTimeNow(); return <span>{formatTemperature(now())}</span>; }',
      ].join('\n'),
      'src/components/__tests__/TempBadge.test.tsx': [
        'import { render, screen } from "@solidjs/testing-library";',
        'import { TempBadge } from "../TempBadge";',
        'export const check = () => { render(() => <TempBadge />); return screen.getByText(/°C/); };',
      ].join('\n'),
      'src/components/__tests__/TempBadgeMutates.test.tsx': [
        'import { render } from "@solidjs/testing-library";',
        'import { temperatureStore } from "@/utils/temperature";',
        'import { TempBadge } from "../TempBadge";',
        'export const check = () => { temperatureStore.setUnit("fahrenheit"); render(() => <TempBadge />); };',
      ].join('\n'),
    });

    const { nodeSharedFiles, nodeIsolatedFiles, jsdomSolidSharedFiles } =
      partitionVitestFiles(root);
    expect(nodeSharedFiles).toEqual(['src/utils/__tests__/readOnlyTemp.test.ts']);
    expect(nodeIsolatedFiles).toEqual([
      'src/utils/__tests__/callsTempMutator.test.ts',
      'src/utils/__tests__/mutatesTemp.test.ts',
    ]);
    expect(jsdomSolidSharedFiles).toEqual(['src/components/__tests__/TempBadge.test.tsx']);
  });

  it('ignores comments and non-browser localStorage field names while still isolating browser storage API calls', () => {
    const root = createFixtureRoot({
      'src/utils/alerts.ts': [
        '// Mentioning localStorage in a comment does not mutate browser storage.',
        'export interface AlertKeys { localStorage?: { node: string; instances: string[] } }',
        'export function getAlertKeys(node: string): AlertKeys {',
        '  const localStorage = { node, instances: [] };',
        '  return { localStorage };',
        '}',
      ].join('\n'),
      'src/utils/realStorage.ts': 'export const readFlag = () => localStorage.getItem("flag");\n',
      'src/utils/__tests__/alertsKeys.test.ts':
        "import { getAlertKeys } from '@/utils/alerts';\nexport const out = getAlertKeys('pve1');\n",
      'src/utils/__tests__/realStorage.test.ts':
        "import { readFlag } from '@/utils/realStorage';\nexport const out = readFlag();\n",
    });

    const { nodeSharedFiles, nodeIsolatedFiles } = partitionVitestFiles(root);
    expect(nodeSharedFiles).toEqual(['src/utils/__tests__/alertsKeys.test.ts']);
    expect(nodeIsolatedFiles).toEqual(['src/utils/__tests__/realStorage.test.ts']);
  });

  it('routes read-only guarded i18n consumers to node-shared while keeping DOM locale helpers in jsdom and mutators isolated', () => {
    const root = createFixtureRoot({
      'src/i18n/index.ts': [
        'function getDefaultStorage() { return typeof window === "undefined" ? null : window.localStorage; }',
        'function getNavigatorLocales() { return typeof navigator === "undefined" ? [] : [navigator.language]; }',
        'export function detectBrowserLocale() { return getNavigatorLocales()[0] ?? "en"; }',
        'const initial = getDefaultStorage() ? "en" : "en";',
        'export function t(key: string) { return `${initial}:${key}`; }',
        'export function setActiveLocale(next: string) { return next; }',
      ].join('\n'),
      'src/utils/label.ts': "import { t } from '@/i18n';\nexport const label = () => t('hello');\n",
      'src/utils/__tests__/label.test.ts':
        "import { label } from '@/utils/label';\nexport const out = label();\n",
      'src/utils/__tests__/browserLocale.test.ts':
        "import { detectBrowserLocale } from '@/i18n';\nexport const out = detectBrowserLocale();\n",
      'src/utils/__tests__/mutatesLocale.test.ts':
        "import { setActiveLocale } from '@/i18n';\nexport const out = setActiveLocale('de');\n",
    });

    const { nodeSharedFiles, nodeIsolatedFiles, jsdomSharedFiles, jsdomSolidSharedFiles } =
      partitionVitestFiles(root);
    expect(nodeSharedFiles).toEqual(['src/utils/__tests__/label.test.ts']);
    expect(nodeIsolatedFiles).toEqual(['src/utils/__tests__/mutatesLocale.test.ts']);
    expect(jsdomSharedFiles).toEqual(['src/utils/__tests__/browserLocale.test.ts']);
    expect(jsdomSolidSharedFiles).toEqual([]);
  });

  it('shares self-cleaning breakpoint/kiosk/storage hooks while isolating kiosk mutators', () => {
    const root = createFixtureRoot({
      'src/hooks/useBreakpoint.ts': [
        'import { createSignal } from "solid-js";',
        'const width = typeof window !== "undefined" ? window.innerWidth : 0;',
        'const [viewport] = createSignal(width);',
        'export const useBreakpoint = () => viewport;',
      ].join('\n'),
      'src/hooks/useKioskMode.ts': [
        'import { createSignal } from "solid-js";',
        'const initial = typeof window !== "undefined" && window.sessionStorage.getItem("k") === "1";',
        'const [kiosk] = createSignal(initial);',
        'export const useKioskMode = () => kiosk;',
        'export const syncKioskMode = () => {};',
      ].join('\n'),
      'src/hooks/usePersistentSignal.ts': [
        'import { createSignal } from "solid-js";',
        'export const usePersistentSignal = (k: string, d: string) => { const s = typeof window !== "undefined" ? window.localStorage.getItem(k) : null; return createSignal(s ?? d); };',
      ].join('\n'),
      'src/utils/url.ts': [
        'export const setKioskMode = (v: boolean) => { window.sessionStorage.setItem("k", String(v)); };',
        'export const buildUrl = (p: string) => p;',
      ].join('\n'),
      'src/components/ShellCard.tsx': [
        'import { useBreakpoint } from "@/hooks/useBreakpoint";',
        'import { useKioskMode } from "@/hooks/useKioskMode";',
        'import { usePersistentSignal } from "@/hooks/usePersistentSignal";',
        'import { buildUrl } from "@/utils/url";',
        'export function ShellCard() { const bp = useBreakpoint(); const k = useKioskMode(); const [v] = usePersistentSignal("a", "b"); return <div>{bp()}{String(k())}{v()}{buildUrl("/")}</div>; }',
      ].join('\n'),
      'src/components/__tests__/ShellCard.test.tsx': [
        'import { render } from "@solidjs/testing-library";',
        'import { ShellCard } from "../ShellCard";',
        'export const check = () => render(() => <ShellCard />);',
      ].join('\n'),
      'src/components/__tests__/ShellCardKioskMutate.test.tsx': [
        'import { render } from "@solidjs/testing-library";',
        'import { setKioskMode } from "@/utils/url";',
        'import { ShellCard } from "../ShellCard";',
        'export const check = () => { setKioskMode(true); render(() => <ShellCard />); };',
      ].join('\n'),
    });

    const { jsdomSolidSharedFiles } = partitionVitestFiles(root);
    expect(jsdomSolidSharedFiles).toEqual(['src/components/__tests__/ShellCard.test.tsx']);
  });

  it('shares self-cleaning localStorage.ts consumers and ignores unsafe tokens in test comments while honoring @vitest-environment pragmas', () => {
    const root = createFixtureRoot({
      'src/utils/localStorage.ts': [
        'export const STORAGE_KEYS = { MODE: "mode" } as const;',
        'export function readMode() { return localStorage.getItem(STORAGE_KEYS.MODE); }',
      ].join('\n'),
      'src/components/ModeBadge.tsx': [
        'import { STORAGE_KEYS } from "@/utils/localStorage";',
        'export function ModeBadge() { return <span>{STORAGE_KEYS.MODE}</span>; }',
      ].join('\n'),
      'src/components/__tests__/ModeBadge.test.tsx': [
        '// Mentions window.location and vi.mock in prose only.',
        'import { render } from "@solidjs/testing-library";',
        'import { ModeBadge } from "../ModeBadge";',
        'export const check = () => render(() => <ModeBadge />);',
      ].join('\n'),
      'src/components/__tests__/ModeBadgeExplicitEnv.test.tsx': [
        '// @vitest-environment jsdom',
        'import { render } from "@solidjs/testing-library";',
        'import { ModeBadge } from "../ModeBadge";',
        'export const check = () => render(() => <ModeBadge />);',
      ].join('\n'),
      'src/utils/__tests__/storageKeysComment.test.ts': [
        '// Prose mentions process.env and vi.mock.',
        'import { STORAGE_KEYS } from "@/utils/localStorage";',
        'export const key = STORAGE_KEYS.MODE;',
      ].join('\n'),
    });

    const { nodeSharedFiles, jsdomSolidSharedFiles } = partitionVitestFiles(root);
    expect(nodeSharedFiles).toEqual(['src/utils/__tests__/storageKeysComment.test.ts']);
    expect(jsdomSolidSharedFiles).toEqual(['src/components/__tests__/ModeBadge.test.tsx']);
  });

  it('enables Node compile cache for Vitest workers while honoring explicit overrides and opt-out', () => {
    const enabledDirs: string[] = [];
    const defaultEnv: NodeJS.ProcessEnv = {};
    expect(
      enableVitestCompileCache(defaultEnv, '/tmp/default-vitest-cc', (dir) => {
        enabledDirs.push(dir);
      }),
    ).toBe('/tmp/default-vitest-cc');
    expect(defaultEnv.NODE_COMPILE_CACHE).toBe('/tmp/default-vitest-cc');
    expect(enabledDirs).toEqual(['/tmp/default-vitest-cc']);

    const explicitEnv: NodeJS.ProcessEnv = { NODE_COMPILE_CACHE: '/tmp/custom-vitest-cc' };
    expect(
      enableVitestCompileCache(explicitEnv, '/tmp/default-vitest-cc', (dir) => {
        enabledDirs.push(dir);
      }),
    ).toBe('/tmp/custom-vitest-cc');
    expect(explicitEnv.NODE_COMPILE_CACHE).toBe('/tmp/custom-vitest-cc');
    expect(enabledDirs).toEqual(['/tmp/default-vitest-cc', '/tmp/custom-vitest-cc']);

    const disabledEnv: NodeJS.ProcessEnv = { NODE_DISABLE_COMPILE_CACHE: '1' };
    expect(
      enableVitestCompileCache(disabledEnv, '/tmp/default-vitest-cc', (dir) => {
        enabledDirs.push(dir);
      }),
    ).toBeNull();
    expect(disabledEnv.NODE_COMPILE_CACHE).toBeUndefined();

    const failingEnv: NodeJS.ProcessEnv = {};
    expect(
      enableVitestCompileCache(failingEnv, '/tmp/readonly-vitest-cc', () => {
        throw new Error('EACCES');
      }),
    ).toBe('/tmp/readonly-vitest-cc');
    expect(failingEnv.NODE_COMPILE_CACHE).toBe('/tmp/readonly-vitest-cc');
  });

  it('admits function-scoped reactive hook tests to shared pools while isolating top-level reactive state and apiClient', () => {
    const root = createFixtureRoot({
      'src/hooks/useCounter.ts': [
        'import { createSignal } from "solid-js";',
        'export function useCounter() {',
        '  const [count, setCount] = createSignal(0);',
        '  return { count, inc: () => setCount((n) => n + 1) };',
        '}',
      ].join('\n'),
      'src/hooks/moduleSignal.ts': [
        'import { createSignal } from "solid-js";',
        'export const [',
        '  sharedCount,',
        '  setSharedCount,',
        '] = createSignal(0);',
      ].join('\n'),
      'src/utils/apiClient.ts': 'export const apiFetch = async () => null;\n',
      'src/hooks/__tests__/useCounter.test.ts': [
        'import { createRoot, createSignal } from "solid-js";',
        'import { useCounter } from "../useCounter";',
        'export const run = () => createRoot((dispose) => {',
        '  const [step] = createSignal(1);',
        '  const counter = useCounter();',
        '  dispose();',
        '  return counter.count() + step();',
        '});',
      ].join('\n'),
      'src/hooks/__tests__/detachedReactive.test.ts': [
        'import { createSignal } from "solid-js";',
        'export const run = () => {',
        '  const [label] = createSignal("ok");',
        '  const el = document.createElement("div");',
        '  el.textContent = label();',
        '  return el.textContent;',
        '};',
      ].join('\n'),
      'src/hooks/__tests__/topLevelSignal.test.ts': [
        'import { createSignal } from "solid-js";',
        'const [',
        '  leaked,',
        '  setLeaked,',
        '] = createSignal(0);',
        'export const out = [leaked, setLeaked];',
      ].join('\n'),
      'src/hooks/__tests__/topLevelBareRoot.test.ts': [
        'import { createRoot } from "solid-js";',
        'createRoot(() => {});',
      ].join('\n'),
      'src/hooks/__tests__/importsModuleSignal.test.ts': [
        'import { sharedCount } from "../moduleSignal";',
        'export const out = sharedCount();',
      ].join('\n'),
      'src/hooks/__tests__/importsApiClient.test.ts': [
        'import { apiFetch } from "@/utils/apiClient";',
        'export const out = apiFetch;',
      ].join('\n'),
    });

    const { nodeSharedFiles, nodeIsolatedFiles, jsdomSharedFiles } = partitionVitestFiles(root);
    expect(nodeSharedFiles).toEqual(['src/hooks/__tests__/useCounter.test.ts']);
    expect(jsdomSharedFiles).toEqual(['src/hooks/__tests__/detachedReactive.test.ts']);
    expect(nodeIsolatedFiles).toEqual([
      'src/hooks/__tests__/importsApiClient.test.ts',
      'src/hooks/__tests__/importsModuleSignal.test.ts',
      'src/hooks/__tests__/topLevelBareRoot.test.ts',
      'src/hooks/__tests__/topLevelSignal.test.ts',
    ]);
  });
});
