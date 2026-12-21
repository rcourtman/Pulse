// @vitest-environment node

import fs from 'node:fs';
import os from 'node:os';
import path from 'node:path';
import { fileURLToPath } from 'node:url';
import { afterAll, beforeAll, describe, expect, it } from 'vitest';
import {
  createCliRunner,
  warmModuleCompileCache,
} from '../../../scripts/__tests__/cli-test-runner.mjs';

const fixture = fileURLToPath(new URL('./solidSerialization.fixture.cjs', import.meta.url));
const frontendRoot = fileURLToPath(new URL('../../..', import.meta.url));
const lock = JSON.parse(
  fs.readFileSync(new URL('../../../package-lock.json', import.meta.url), 'utf8'),
) as { packages: Record<string, { version: string }> };
const runNodeCli = createCliRunner();
const compileCache = fs.mkdtempSync(path.join(os.tmpdir(), 'pulse-solid-serialization-bytecode-'));
const childEnv: NodeJS.ProcessEnv = { ...process.env, NODE_COMPILE_CACHE: compileCache };
const SOLID_WARMUP_SCRIPT = [
  "import { createRequire } from 'node:module';",
  'const req = createRequire(import.meta.url);',
  "const { JSDOM } = req('jsdom');",
  "const dom = new JSDOM('<!doctype html><script></script>');",
  "dom.window.document.querySelectorAll('script');",
  'dom.window.close();',
  "req('solid-js');",
  "const server = req('solid-js/web');",
  "server.renderToString(() => 'ok');",
].join('\n');

beforeAll(async () => {
  await warmModuleCompileCache(frontendRoot, childEnv, SOLID_WARMUP_SCRIPT, 20_000);
}, 25_000);

afterAll(() => {
  fs.rmSync(compileCache, { recursive: true, force: true });
});

// vite-plugin-solid deliberately adds browser conditions to Vitest workers,
// even node-environment tests. A plain Node child exercises the actual server
// export without changing the app/test resolver or mocking its Serializer.
// Each case asserts the installed tuple as well as the real consumer result.
describe('actual Solid resource serialization consumer', { timeout: 20_000 }, () => {
  it.concurrent.each([
    'exact-installed-graph',
    'lock-edge-oracle',
    'synchronous-resource',
    'async-suspense',
    'late-stream',
    'script-boundary',
    'script-boundary-uppercase',
    'script-boundary-mixed-case',
    'script-oracle-uppercase',
    'script-oracle-mixed-case',
    'script-oracle-quoted-attribute',
    'script-oracle-comment',
    'script-oracle-rejects-additional-tags',
    'render-scopes',
    'no-scripts',
  ])('preserves %s on the exact committed graph', async (name) => {
    const run = await runNodeCli([fixture, name], {
      cwd: frontendRoot,
      env: childEnv,
      timeout: 15_000,
    });
    expect(run.error, run.stderr).toBeUndefined();
    expect(run.signal, run.stderr).toBeNull();
    expect(run.status, run.stderr).toBe(0);
    const result = JSON.parse(run.stdout) as {
      case: string;
      passed: boolean;
      versions: Record<string, string>;
    };
    expect(result.case).toBe(name);
    expect(result.passed).toBe(true);
    for (const dependency of ['solid-js', 'seroval', 'seroval-plugins']) {
      expect(result.versions[dependency]).toBe(lock.packages[`node_modules/${dependency}`].version);
    }
  });
});
