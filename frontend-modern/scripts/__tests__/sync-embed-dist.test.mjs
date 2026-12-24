// @vitest-environment node

import { spawn } from 'node:child_process';
import {
  chmodSync,
  cpSync,
  existsSync,
  mkdirSync,
  mkdtempSync,
  readdirSync,
  readFileSync,
  readlinkSync,
  rmSync,
  symlinkSync,
  writeFileSync,
} from 'node:fs';
import os from 'node:os';
import path from 'node:path';
import { fileURLToPath, pathToFileURL } from 'node:url';
import { afterAll, beforeAll, describe, expect, it } from 'vitest';
import { completeBuild } from './build-output-fixture.mjs';
import { createCliRunner, warmBuildIntegrityCompileCache } from './cli-test-runner.mjs';

const repository = fileURLToPath(new URL('../../../', import.meta.url));
const frontendRoot = path.join(repository, 'frontend-modern');
const runNodeCli = createCliRunner();
// Keep every invocation a fresh process running the real CLI/helper, but do
// not recompile the HTML parser dependency graph for every fixture. Node's
// cache contains bytecode, never module state or validation results. Start it
// empty for this suite and remove it after all children have settled.
const compileCache = mkdtempSync(path.join(os.tmpdir(), 'pulse-embed-bytecode-'));
const childEnv = { ...process.env, NODE_COMPILE_CACHE: compileCache };
// Each case runs one or two real CLI/helper children, each bounded at 15
// seconds. Vitest's 5-second default timed out healthy children under parallel
// load before that bound applied, so give each case the children's own budget
// plus margin.
const cliCaseTimeout = 35_000;
const oldFiles = completeBuild({
  'assets/previous.js': 'console.log("previous frontend");\n',
  'docs/retained.md': 'Previously usable help.\n',
}, { entry: 'previous.js' });
const validFiles = completeBuild({
  'assets/app.js': 'import "./vendor.js"; import("./lazy.js"); console.log("current frontend");\n',
  'assets/vendor.js': 'export const vendor = true;\n',
  'assets/lazy.js': 'export const lazy = true;\n',
  'assets/app.css': 'body { color: black; }\n',
  'docs/current.md': 'Current help.\n',
}, { entry: 'app.js', preloads: ['vendor.js'], styles: ['app.css'] });

function writeFiles(directory, files) {
  for (const [name, content] of Object.entries(files)) {
    const file = path.join(directory, name);
    mkdirSync(path.dirname(file), { recursive: true });
    writeFileSync(file, content);
  }
}

function tree(directory, prefix = '') {
  if (!existsSync(directory)) return null;
  const files = {};
  for (const entry of readdirSync(directory, { withFileTypes: true })) {
    const relative = path.join(prefix, entry.name);
    if (entry.isDirectory()) Object.assign(files, tree(path.join(directory, entry.name), relative));
    else if (entry.isSymbolicLink())
      files[relative] = { link: readlinkSync(path.join(directory, entry.name)) };
    else files[relative] = readFileSync(path.join(directory, entry.name));
  }
  return files;
}

function fixture(files, { previous = true, failure } = {}) {
  const root = mkdtempSync(path.join(os.tmpdir(), 'pulse-embed-sync-'));
  // Execute the unmodified production CLI/helper at their real relative paths,
  // but own every file it can replace inside this disposable fixture repository.
  for (const name of [
    'frontend-modern/scripts/sync-embed-dist.mjs',
    'frontend-modern/scripts/build-integrity.mjs',
    'scripts/exclusive-lock.mjs',
  ]) {
    const destination = path.join(root, name);
    mkdirSync(path.dirname(destination), { recursive: true });
    cpSync(path.join(repository, name), destination);
  }
  // The production validator uses the already-locked inert HTML parser.
  // Keep Vite's fixture path writable while resolving jsdom's real dependency graph.
  const modules = path.join(root, 'frontend-modern', 'node_modules');
  mkdirSync(modules, { recursive: true });
  symlinkSync(path.join(repository, 'frontend-modern', 'node_modules', 'jsdom'), path.join(modules, 'jsdom'), 'junction');
  const source = path.join(root, 'frontend-modern', 'dist');
  const target = path.join(root, 'internal', 'api', 'frontend-modern', 'dist');
  mkdirSync(source, { recursive: true });
  writeFiles(source, files);
  if (previous) writeFiles(target, oldFiles);
  const script = path.join(root, 'frontend-modern', 'scripts', 'sync-embed-dist.mjs');
  const operationsFile = path.join(root, 'observed-operations.json');
  const preload = path.join(root, 'publication-failure.mjs');
  if (failure) {
    writeFileSync(preload, `
import fs from 'node:fs';
import path from 'node:path';
import { syncBuiltinESMExports } from 'node:module';
const failure = ${JSON.stringify(failure)};
const target = ${JSON.stringify(target)};
const operations = [];
const record = (operation, from, to) => {
  operations.push({ operation, from, to });
  fs.writeFileSync(${JSON.stringify(operationsFile)}, JSON.stringify(operations));
};
const fail = (operation) => {
  throw Object.assign(new Error('Synthetic filesystem failure: ' + operation), { code: 'EACCES' });
};
const rename = fs.promises.rename;
fs.promises.rename = async (from, to) => {
  const operation = from === target ? 'backup' : to === target
    ? (from.endsWith('.backup') ? 'restore' : 'promote') : 'otherRename';
  record(operation, from, to);
  if (failure[operation]) fail(operation);
  return rename(from, to);
};
const rm = fs.promises.rm;
fs.promises.rm = async (file, options) => {
  // Pre-copy removals have no output to remove. Inject only real cleanup,
  // never the preparation of a path that the production script will own.
  if (fs.existsSync(file) && path.dirname(file) === path.dirname(target)
      && (file.endsWith('.staging') || file.endsWith('.backup'))) {
    const operation = file.endsWith('.staging') ? 'stageCleanup' : 'backupCleanup';
    record(operation, file);
    if (failure[operation]) fail(operation);
  }
  return rm(file, options);
};
const cp = fs.promises.cp;
fs.promises.cp = async (from, to, options) => {
  record('copy', from, to);
  if (failure.copy) {
    // Leave an actual partial copy before returning a deterministic error.
    await fs.promises.mkdir(to, { recursive: true });
    await fs.promises.copyFile(path.join(from, 'index.html'), path.join(to, 'index.html'));
    fail('copy');
  }
  return cp(from, to, options);
};
syncBuiltinESMExports();
`);
  }
  const run = (mode = 'CLI') =>
    runNodeCli(
      [...(failure ? ['--import', pathToFileURL(preload).href] : []), ...(mode === 'CLI'
        ? [script]
        : [
            '--input-type=module',
            '-e',
            `import { syncEmbedDir } from ${JSON.stringify(pathToFileURL(script).href)}; await syncEmbedDir({ lock: false });`,
          ])],
      { cwd: root, env: childEnv, timeout: 15_000 },
    );
  return {
    root, source, target, run,
    operations: () => JSON.parse(readFileSync(operationsFile, 'utf8')),
  };
}

async function withFixture(files, optionsOrFn, maybeFn) {
  const options = typeof optionsOrFn === 'function' ? undefined : optionsOrFn;
  const fn = typeof optionsOrFn === 'function' ? optionsOrFn : maybeFn;
  const f = fixture(files, options);
  try {
    return await fn(f);
  } finally {
    rmSync(f.root, { recursive: true, force: true });
  }
}

function expectNoDebris(f) {
  expect(readdirSync(path.dirname(f.target)).sort()).toEqual(existsSync(f.target) ? ['dist'] : []);
  expect(existsSync(path.join(f.root, 'tmp', 'locks', 'frontend-embed-sync.lock'))).toBe(false);
  expect(existsSync(path.join(f.root, 'tmp', 'locks', 'frontend-embed-build.lock'))).toBe(false);
}

function startNode(root, args) {
  const child = spawn(process.execPath, args, {
    cwd: root, env: childEnv, stdio: ['ignore', 'pipe', 'pipe'],
  });
  const result = { code: null, signal: null, error: null, stdout: '', stderr: '' };
  let settled = false;
  child.stdout.on('data', (data) => (result.stdout += data));
  child.stderr.on('data', (data) => (result.stderr += data));
  const done = new Promise((resolve) => {
    child.on('error', (error) => (result.error = error));
    child.on('close', (code, signal) => {
      clearTimeout(timeout);
      settled = true;
      Object.assign(result, { code, signal });
      resolve(result);
    });
  });
  const timeout = setTimeout(() => child.kill('SIGKILL'), 15_000);
  return { done, result, settled: () => settled };
}

async function waitForMarker(file, command) {
  const deadline = Date.now() + 5_000;
  while (!existsSync(file) && !command.settled() && Date.now() < deadline) {
    await new Promise((resolve) => setTimeout(resolve, 10));
  }
  expect(command.result.error).toBeNull();
  expect(existsSync(file), JSON.stringify(command.result)).toBe(true);
}

function prepareGatedCompiler(f, { initial, fail }) {
  for (const name of ['build-embed-assets.mjs', 'sync-public-docs.mjs']) {
    cpSync(
      path.join(repository, 'frontend-modern', 'scripts', name),
      path.join(f.root, 'frontend-modern', 'scripts', name),
    );
  }
  // Use the real docs producer too. Only Vite is replaced: a gated compiler
  // makes the normally fleeting, partially written output deterministic.
  writeFiles(
    f.root,
    Object.fromEntries(
      [
        'docs/README.md',
        'docs/MIGRATION_UNIFIED_NAV.md',
        'docs/PRIVACY.md',
        'docs/CONFIGURATION.md',
        'docs/UNIFIED_AGENT.md',
        'docs/AGENT_SECURITY.md',
        'docs/PROXY_AUTH.md',
        'docs/TRUENAS.md',
        'SECURITY.md',
        'TERMS.md',
      ].map((name) => [name, `Synthetic local help for ${name}\n`]),
    ),
  );
  const started = path.join(f.root, 'compiler-started');
  const release = path.join(f.root, 'compiler-continue');
  const blocked = path.join(f.root, 'sync-observed-build-lock');
  const partialFiles = { ...validFiles, 'assets/app.js': 'console.log("unfinished compiler");\n' };
  const finalFiles = fail
    ? { 'assets/app.js': 'console.log("failed compiler without an entry");\n' }
    : validFiles;
  writeFiles(f.root, {
    'compiler-fixture.json': JSON.stringify({
      source: f.source,
      started,
      release,
      initialFiles: initial === 'present' ? partialFiles : {},
      finalFiles,
      fail,
    }),
    'frontend-modern/node_modules/vite/bin/vite.js': `
const fs = require('node:fs');
const path = require('node:path');
const config = JSON.parse(fs.readFileSync(path.join(process.cwd(), '..', 'compiler-fixture.json')));
// Honor the real Vite CLI's output selection, including staged producer builds.
const outDirIndex = process.argv.indexOf('--outDir');
config.source = outDirIndex === -1 ? config.source : process.argv[outDirIndex + 1];
const write = (files) => {
  fs.rmSync(config.source, { recursive: true, force: true });
  for (const [name, content] of Object.entries(files)) {
    const file = path.join(config.source, name);
    fs.mkdirSync(path.dirname(file), { recursive: true });
    fs.writeFileSync(file, content);
  }
};
(async () => {
  write(config.initialFiles);
  // Rename a finished file into place: the test reads this marker as soon as it
  // exists, and a direct write exists before it has any content.
  fs.writeFileSync(config.started + '.partial', JSON.stringify({ output: config.source }));
  fs.renameSync(config.started + '.partial', config.started);
  const deadline = Date.now() + 10000;
  while (!fs.existsSync(config.release)) {
    if (Date.now() > deadline) throw new Error('Fixture compiler gate timed out');
    await new Promise(resolve => setTimeout(resolve, 10));
  }
  write(config.finalFiles);
  process.exitCode = config.fail ? 17 : 0;
})();
`,
    // Observe the real filesystem refusal; never supply a fake lock result
    // or run a second selection algorithm. --import leaves the actual CLI
    // entry point, process.argv and its lock helper unchanged.
    'observe-build-lock.mjs': `
import fs from 'node:fs';
import { syncBuiltinESMExports } from 'node:module';
const mkdir = fs.promises.mkdir;
fs.promises.mkdir = async (...args) => {
  try { return await mkdir(...args); }
  catch (error) {
    if (args[0] === ${JSON.stringify(path.join(f.root, 'tmp', 'locks', 'frontend-embed-build.lock'))}
        && error.code === 'EEXIST') {
      fs.writeFileSync(${JSON.stringify(blocked)}, 'observed EEXIST from the occupied production build lock');
    }
    throw error;
  }
};
syncBuiltinESMExports();
`,
  });
  return {
    started,
    release,
    blocked,
    builder: path.join(f.root, 'frontend-modern', 'scripts', 'build-embed-assets.mjs'),
    sync: path.join(f.root, 'frontend-modern', 'scripts', 'sync-embed-dist.mjs'),
    observer: path.join(f.root, 'observe-build-lock.mjs'),
  };
}

beforeAll(async () => {
  await warmBuildIntegrityCompileCache(frontendRoot, childEnv);
}, cliCaseTimeout);

afterAll(() => {
  rmSync(compileCache, { recursive: true, force: true });
});

const invalidBuilds = [
  { name: 'empty directory', files: {}, reason: /index\.html/ },
  {
    name: 'missing index',
    files: { 'assets/app.js': validFiles['assets/app.js'] },
    reason: /index\.html/,
  },
  { name: 'empty index', files: { ...validFiles, 'index.html': '' }, reason: /index\.html/ },
  {
    name: 'index directory',
    files: { 'index.html/child': 'not an index', 'assets/app.js': validFiles['assets/app.js'] },
    reason: /index\.html/,
  },
  { name: 'missing assets', files: { 'index.html': validFiles['index.html'] }, reason: /assets/ },
  {
    name: 'assets file',
    files: { 'index.html': validFiles['index.html'], assets: 'not a directory' },
    reason: /assets/,
  },
  {
    name: 'CSS without a script reference',
    files: {
      'index.html': '<link href="/assets/app.css">',
      'assets/app.css': validFiles['assets/app.css'],
    },
    reason: /JavaScript/,
  },
  {
    name: 'unreferenced JavaScript',
    files: { ...validFiles, 'index.html': '<!doctype html><p>No entry script</p>' },
    reason: /JavaScript/,
  },
  {
    name: 'empty JavaScript',
    files: { ...validFiles, 'assets/app.js': '' },
    reason: /assets\/app\.js/,
  },
  {
    name: 'JavaScript directory',
    files: { 'index.html': validFiles['index.html'], 'assets/app.js/child': 'not JavaScript' },
    reason: /assets\/app\.js/,
  },
  ...['app.css', 'vendor.js', 'lazy.js'].map((asset) => ({
    name: `missing advertised ${asset}`,
    files: Object.fromEntries(
      Object.entries(validFiles).filter(([name]) => name !== `assets/${asset}`),
    ),
    reason: new RegExp(asset.replace('.', '\\.')),
  })),
  ...['app.js', 'vendor.js', 'lazy.js', 'app.css'].map((asset) => ({
    name: `stale integrity for ${asset}`,
    files: { ...validFiles, [`assets/${asset}`]: 'export const changedBytes = true;\n' },
    reason: /integrity mismatch against built asset bytes/,
  })),
  {
    name: 'unhashed stylesheet link',
    files: {
      ...validFiles,
      'index.html': validFiles['index.html'].replace(
        /<link rel="stylesheet" href="\/assets\/app\.css" integrity="[^"]+">/,
        '<link rel="stylesheet" href="/assets/app.css">',
      ),
    },
    reason: /stylesheet \/assets\/app\.css has invalid or unsupported integrity/,
  },
  {
    name: 'external stylesheet link',
    files: {
      ...validFiles,
      'index.html':
        validFiles['index.html'] +
        '<link rel="stylesheet" href="https://cdn.example.invalid/app.css">',
    },
    reason: /stylesheet link with unrecognized href/,
  },
  {
    name: 'non-JS import map integrity entry',
    files: {
      ...validFiles,
      'index.html': validFiles['index.html'].replace(
        '"integrity":{',
        '"integrity":{"/assets/app.css":"sha384-AAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAA",',
      ),
    },
    reason: /importmap integrity references a missing or invalid JS asset/,
  },
  {
    name: 'non-module external script',
    files: {
      ...validFiles,
      'index.html': validFiles['index.html'] + '<script src="/assets/app.js"></script>',
    },
    reason: /must not contain non-module external script tags/,
  },
  {
    name: 'import map with imports remapping',
    files: {
      ...validFiles,
      'index.html': validFiles['index.html'].replace(
        '"integrity":{',
        '"imports":{"solid-js":"https://cdn.example.invalid/hijack.js"},"integrity":{',
      ),
    },
    reason: /importmap in index\.html must only contain an integrity block/,
  },
  {
    name: 'inline module script',
    files: {
      ...validFiles,
      'index.html': validFiles['index.html'] + '<script type="module">import("/assets/lazy.js");</script>',
    },
    reason: /must not contain inline module script tags/,
  },
  {
    name: 'base element violating CSP base-uri none',
    files: {
      ...validFiles,
      'index.html': '<base href="https://evil.invalid/">\n' + validFiles['index.html'],
    },
    reason: /must not contain a <base> element/,
  },
  {
    name: 'inline event handler attribute',
    files: {
      ...validFiles,
      'index.html': validFiles['index.html'] + '<img src="/logo.svg" onerror="alert(1)">',
    },
    reason: /must not contain inline event handler attributes/,
  },
  {
    name: 'foreign-namespace SVG script',
    files: {
      ...validFiles,
      'index.html': validFiles['index.html'] + '<svg><script>alert(1)</script></svg>',
    },
    reason: /must not contain foreign-namespace script or style elements/,
  },
  {
    name: 'un-nonced inline classic script',
    files: {
      ...validFiles,
      'index.html': validFiles['index.html'] + '<script>window.__injected = true;</script>',
    },
    reason: /inline bootstrap script must carry nonce="__CSP_NONCE__"/,
  },
  {
    name: 'un-nonced inline style',
    files: {
      ...validFiles,
      'index.html': validFiles['index.html'] + '<style>body { color: red; }</style>',
    },
    reason: /inline style elements must carry nonce="__CSP_NONCE__"/,
  },
  {
    name: 'embedded iframe element',
    files: {
      ...validFiles,
      'index.html': validFiles['index.html'] + '<iframe src="/frame"></iframe>',
    },
    reason: /must not contain embedded frame or plugin elements/,
  },
  {
    name: 'dangerous javascript: href attribute',
    files: {
      ...validFiles,
      'index.html': validFiles['index.html'] + '<a href="javascript:alert(1)">go</a>',
    },
    reason: /must not contain javascript:, vbscript:, or data: URL attributes/,
  },
  {
    name: 'off-origin icon link',
    files: {
      ...validFiles,
      'index.html': validFiles['index.html'] + '<link rel="icon" href="https://cdn.example.invalid/icon.svg">',
    },
    reason: /link elements must use same-origin root-relative href paths/,
  },
  {
    name: 'leaked source map file in dist',
    files: {
      ...validFiles,
      'assets/app.js.map': '{"version":3,"sources":["src/index.tsx"]}\n',
    },
    reason: /must not contain source map \(\.map\) files/,
  },
  {
    name: 'missing import map',
    files: { ...validFiles, 'index.html': validFiles['index.html'].replace(/<script type="importmap">.*?<\/script>/, '') },
    reason: /importmap script block missing/,
  },
  {
    name: 'empty entry integrity',
    files: { ...validFiles, 'index.html': validFiles['index.html'].replace(/(src="\/assets\/app.js" integrity=")[^"]+/, '$1') },
    reason: /entry script.*invalid or unsupported integrity/,
  },
  {
    name: 'duplicate import map',
    files: { ...validFiles, 'index.html': validFiles['index.html'] + '<script type="importmap">{}</script>' },
    reason: /exactly one importmap/,
  },
  ...['../outside.js', 'nested/../../outside.js', 'nested\\outside.js'].map((asset) => ({
    name: `invalid asset path ${asset}`,
    files: { ...validFiles, 'index.html': `<script src="/assets/${asset}"></script>` },
    reason: /invalid \/assets\/ reference/,
  })),
];

describe.concurrent.each(['CLI', 'builder'])('%s embed publication preserves usable output', { timeout: cliCaseTimeout }, (mode) => {
  it.each(invalidBuilds)(
    'rejects $name without replacing or leaving staging files',
    async ({ files, reason }) => {
      await withFixture(files, async (f) => {
        const previous = tree(f.target);
        const source = tree(f.source);
        const result = await f.run(mode);
        expect(result.error).toBeUndefined();
        expect(result.status).toBe(1);
        expect(result.stderr).toContain('frontend build output incomplete');
        expect(result.stderr).toMatch(reason);
        expect(result.stdout).not.toContain('Synced frontend embed assets');
        expect(tree(f.target)).toEqual(previous);
        expect(tree(f.source)).toEqual(source);
        expectNoDebris(f);
      });
    },
  );

  it('replaces a valid tree byte-exactly, including help, and removes obsolete files', async () => {
    await withFixture(validFiles, async (f) => {
      const source = tree(f.source);
      const result = await f.run(mode);
      expect(result.error).toBeUndefined();
      expect(result.status, result.stderr).toBe(0);
      expect(result.stdout).toContain('Synced frontend embed assets');
      expect(tree(f.target)).toEqual(source);
      expect(tree(f.source)).toEqual(source);
      expectNoDebris(f);
    });
  });

  it('accepts single-quoted and nested generated asset references', async () => {
    const files = completeBuild({
      'assets/nested/entry.js': 'import "./vendor.js"; export const nested = true;\n',
      'assets/nested/vendor.js': 'export const nestedVendor = true;\n',
    }, { entry: 'nested/entry.js', preloads: ['nested/vendor.js'] });
    files['index.html'] = files['index.html'].replace('src="/assets/nested/entry.js"', "src='/assets/nested/entry.js'");
    await withFixture(files, async (f) => {
      const result = await f.run(mode);
      expect(result.status, result.stderr).toBe(0);
      expect(tree(f.target)).toEqual(tree(f.source));
      expectNoDebris(f);
    });
  });

  // These are independent first-publication states, each running a real CLI.
  // Keep their default deadlines independent too, rather than charging the
  // successful publication for the time already spent on a rejected build.
  it('never creates the first embed from an incomplete build', async () => {
    await withFixture({}, { previous: false }, async (rejected) => {
      expect((await rejected.run(mode)).status).toBe(1);
      expect(tree(rejected.target)).toBeNull();
      expectNoDebris(rejected);
    });
  });

  it('creates the first embed from a valid build', async () => {
    await withFixture(validFiles, { previous: false }, async (accepted) => {
      expect((await accepted.run(mode)).status).toBe(0);
      expect(tree(accepted.target)).toEqual(tree(accepted.source));
      expectNoDebris(accepted);
    });
  });
});

describe.concurrent.each(['CLI', 'builder'])('%s publication failure recovery', { timeout: cliCaseTimeout }, (mode) => {
  function expectFailed(result, f) {
    expect(result.error).toBeUndefined();
    expect(result.signal).toBeNull();
    expect(result.status).toBe(1);
    expect(result.stdout).not.toContain('Synced frontend embed assets');
    expect(existsSync(path.join(f.root, 'tmp', 'locks', 'frontend-embed-build.lock'))).toBe(false);
  }

  it.each(['copy', 'backup', 'promote'])('preserves both trees after a %s failure', async (operation) => {
    await withFixture(validFiles, { failure: { [operation]: true } }, async (f) => {
      const previous = tree(f.target);
      const source = tree(f.source);
      const result = await f.run(mode);
      expectFailed(result, f);
      expect(result.stderr).toContain(`Synthetic filesystem failure: ${operation}`);
      expect(tree(f.target)).toEqual(previous);
      expect(tree(f.source)).toEqual(source);
      if (operation === 'promote') {
        expect(f.operations().map((entry) => entry.operation)).toEqual([
          'copy', 'backup', 'promote', 'restore', 'stageCleanup',
        ]);
      }
      expectNoDebris(f);
    });
  });

  it.each(['copy', 'validation', 'backup', 'promote'])(
    'keeps the %s error and restores usable output even when staging cleanup fails',
    async (operation) => {
      await withFixture(
        operation === 'validation' ? { 'index.html': validFiles['index.html'] } : validFiles,
        { failure: { [operation]: true, stageCleanup: true } },
        async (f) => {
          const previous = tree(f.target);
          const source = tree(f.source);
          const result = await f.run(mode);
          expectFailed(result, f);
          expect(result.stderr).toContain(operation === 'validation'
            ? 'frontend build output incomplete'
            : `Synthetic filesystem failure: ${operation}`);
          expect(result.stderr).toContain('Synthetic filesystem failure: stageCleanup');
          const operations = f.operations();
          const staging = operations.find((entry) => entry.operation === 'stageCleanup').from;
          expect(result.stderr).toContain(`staging cleanup failed at ${staging}`);
          expect(existsSync(staging)).toBe(true);
          expect(tree(f.source)).toEqual(source);
          expect(tree(f.target)).toEqual(previous);
          expect(readdirSync(path.dirname(f.target)).sort()).toEqual(['dist', path.basename(staging)].sort());
          if (operation === 'promote') {
            expect(operations.map((entry) => entry.operation)).toEqual([
              'copy', 'backup', 'promote', 'restore', 'stageCleanup',
            ]);
          }
        },
      );
    },
  );

  it.each([false, true])('names and preserves the old backup on restore failure (cleanup failure: %s)', async (stageCleanup) => {
    await withFixture(validFiles, { failure: { promote: true, restore: true, stageCleanup } }, async (f) => {
      const previous = tree(f.target);
      const source = tree(f.source);
      const result = await f.run(mode);
      expectFailed(result, f);
      expect(result.stderr).toContain('Synthetic filesystem failure: promote');
      expect(result.stderr).toContain('Synthetic filesystem failure: restore');
      const operations = f.operations();
      const backup = operations.find((entry) => entry.operation === 'backup').to;
      const staging = operations.find((entry) => entry.operation === 'stageCleanup').from;
      expect(result.stderr).toContain(`previous embedded build could not be restored; backup at ${backup}`);
      if (stageCleanup) {
        expect(result.stderr).toContain(`staging cleanup failed at ${staging}`);
        expect(result.stderr).toContain('Synthetic filesystem failure: stageCleanup');
      }
      expect(tree(f.source)).toEqual(source);
      expect(tree(f.target)).toBeNull();
      expect(tree(backup)).toEqual(previous);
      expect(existsSync(staging)).toBe(stageCleanup);
      expect(readdirSync(path.dirname(f.target)).sort()).toEqual([
        path.basename(backup), ...(stageCleanup ? [path.basename(staging)] : []),
      ].sort());
      expect(operations.map((entry) => entry.operation)).toEqual([
        'copy', 'backup', 'promote', 'restore', 'stageCleanup',
      ]);
    });
  });

  it.each([false, true])('does not invent an old embed on first-publication failure (cleanup failure: %s)', async (stageCleanup) => {
    await withFixture(validFiles, { previous: false, failure: { promote: true, stageCleanup } }, async (f) => {
      const source = tree(f.source);
      const result = await f.run(mode);
      expectFailed(result, f);
      expect(result.stderr).toContain('Synthetic filesystem failure: promote');
      expect(tree(f.source)).toEqual(source);
      expect(tree(f.target)).toBeNull();
      expect(f.operations().some((entry) => entry.operation === 'restore')).toBe(false);
      if (stageCleanup) {
        const staging = f.operations().find((entry) => entry.operation === 'stageCleanup').from;
        expect(result.stderr).toContain(`staging cleanup failed at ${staging}`);
        expect(readdirSync(path.dirname(f.target))).toEqual([path.basename(staging)]);
      } else {
        expectNoDebris(f);
      }
    });
  });

  it('reports already-published output separately from a failed backup cleanup', async () => {
    await withFixture(validFiles, { failure: { backupCleanup: true } }, async (f) => {
      const previous = tree(f.target);
      const source = tree(f.source);
      const result = await f.run(mode);
      expectFailed(result, f);
      const backup = f.operations().find((entry) => entry.operation === 'backup').to;
      expect(result.stderr).toContain(`Frontend embed published at ${f.target}, but backup cleanup failed at ${backup}`);
      expect(result.stderr).toContain('Synthetic filesystem failure: backupCleanup');
      expect(tree(f.target)).toEqual(source);
      expect(tree(f.source)).toEqual(source);
      expect(tree(backup)).toEqual(previous);
      expect(readdirSync(path.dirname(f.target)).sort()).toEqual(['dist', path.basename(backup)].sort());
    });
  });
});

describe.concurrent('copy failures and irregular staged output', { timeout: cliCaseTimeout }, () => {
  it.skipIf(process.platform === 'win32' || process.getuid?.() === 0)(
    'cleans its own partial copy without changing the previous target',
    async () => {
      await withFixture(validFiles, async (f) => {
        const previous = tree(f.target);
        const unreadable = path.join(f.source, 'assets', 'unreadable.js');
        writeFileSync(unreadable, 'synthetic unreadable asset');
        chmodSync(unreadable, 0o000);
        try {
          const result = await f.run();
          expect(result.error).toBeUndefined();
          expect(result.status).toBe(1);
          expect(result.stderr).toContain('EACCES');
          expect(tree(f.target)).toEqual(previous);
          expectNoDebris(f);
        } finally {
          chmodSync(unreadable, 0o600);
        }
      });
    },
  );

  it.skipIf(process.platform === 'win32').each([
    'index',
    'asset',
    'asset directory',
    'non-code asset',
    'doc',
  ])(
    'rejects a symbolic %s rather than following it out of its stage',
    async (kind) => {
      await withFixture(
        kind === 'index'
          ? { 'assets/app.js': validFiles['assets/app.js'] }
          : kind === 'non-code asset' || kind === 'doc'
            ? validFiles
            : { 'index.html': '<script src="/assets/app.js"></script>' },
        async (f) => {
          const previous = tree(f.target);
          const outside = path.join(f.root, 'fixture-outside-stage');
          if (kind === 'asset directory') {
            mkdirSync(outside);
            writeFileSync(path.join(outside, 'app.js'), validFiles['assets/app.js']);
            symlinkSync(outside, path.join(f.source, 'assets'), 'dir');
          } else {
            writeFileSync(
              outside,
              kind === 'index'
                ? validFiles['index.html']
                : kind === 'doc'
                  ? '# Outside secret doc\n'
                  : kind === 'non-code asset'
                    ? '<svg></svg>\n'
                    : validFiles['assets/app.js'],
            );
            const link =
              kind === 'index'
                ? path.join(f.source, 'index.html')
                : kind === 'doc'
                  ? path.join(f.source, 'docs', 'escaped.md')
                  : kind === 'non-code asset'
                    ? path.join(f.source, 'assets', 'icon.svg')
                    : path.join(f.source, 'assets', 'app.js');
            mkdirSync(path.dirname(link), { recursive: true });
            symlinkSync(outside, link);
          }
          const source = tree(f.source);
          const result = await f.run();
          expect(result.status).toBe(1);
          expect(result.stderr).toContain('frontend build output incomplete');
          expect(tree(f.target)).toEqual(previous);
          expect(tree(f.source)).toEqual(source);
          expectNoDebris(f);
        },
      );
    },
  );
});

// Keep these 3 two-process lock-contention cases serial: each spawns both a
// gated compiler and a competing sync observer guarded by a 5-second marker
// deadline, so running them serially avoids CPU starvation under CI load.
describe('standalone sync waits for its actual build producer', { timeout: cliCaseTimeout }, () => {
  it.each(['present', 'absent'])(
    'does not inspect or publish %s intermediate output while Vite owns the build lock',
    async (initial) => {
      await withFixture(validFiles, async (f) => {
        const previous = tree(f.target);
        const completedSource = tree(f.source);
        const gate = prepareGatedCompiler(f, { initial, fail: false });
        const build = startNode(f.root, [gate.builder]);
        let sync;
        try {
          await waitForMarker(gate.started, build);
          const { output } = JSON.parse(readFileSync(gate.started, 'utf8'));
          expect(existsSync(output)).toBe(initial === 'present');
          expect(tree(f.source)).toEqual(completedSource);
          sync = startNode(f.root, ['--import', pathToFileURL(gate.observer).href, gate.sync]);
          await waitForMarker(gate.blocked, sync);
          expect(sync.settled()).toBe(false);
          expect(tree(f.target)).toEqual(previous);
          expect(readdirSync(path.dirname(f.target))).toEqual(['dist']);
        } finally {
          writeFileSync(gate.release, 'finish the owned fixture compiler');
          await Promise.all([build.done, sync?.done]);
        }
        expect(build.result).toMatchObject({ code: 0, signal: null, error: null });
        expect(sync.result).toMatchObject({ code: 0, signal: null, error: null });
        expect(build.result.stdout).toContain('Synced frontend embed assets');
        expect(sync.result.stdout).toContain('Synced frontend embed assets');
        expect(tree(f.target)).toEqual(tree(f.source));
        expect(readFileSync(path.join(f.target, 'assets', 'app.js'), 'utf8')).toBe(
          validFiles['assets/app.js'],
        );
        expectNoDebris(f);
      });
    },
    20_000,
  );

  it('retains the usable embed when the held compiler fails and leaves incomplete output', async () => {
    await withFixture(oldFiles, async (f) => {
      const previous = tree(f.target);
      const gate = prepareGatedCompiler(f, { initial: 'present', fail: true });
      const build = startNode(f.root, [gate.builder]);
      let sync;
      try {
        await waitForMarker(gate.started, build);
        sync = startNode(f.root, ['--import', pathToFileURL(gate.observer).href, gate.sync]);
        await waitForMarker(gate.blocked, sync);
        expect(sync.settled()).toBe(false);
        expect(tree(f.target)).toEqual(previous);
      } finally {
        writeFileSync(gate.release, 'finish the failing owned fixture compiler');
        await Promise.all([build.done, sync?.done]);
      }
      expect(build.result).toMatchObject({ code: 1, signal: null, error: null });
      expect(build.result.stderr).toContain('exited with code 17');
      // The failed producer never replaced dist. A waiting standalone sync may
      // still use that last successful build, rather than failed compiler bytes.
      expect(sync.result).toMatchObject({ code: 0, signal: null, error: null });
      expect(sync.result.stderr).toBe('');
      expect(build.result.stdout).not.toContain('Synced frontend embed assets');
      expect(sync.result.stdout).toContain('Synced frontend embed assets');
      expect(tree(f.target)).toEqual(previous);
      expect(tree(f.source)).toEqual(previous);
      expectNoDebris(f);
    });
  }, 20_000);
});
