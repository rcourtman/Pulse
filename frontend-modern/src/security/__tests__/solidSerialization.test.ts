// @vitest-environment node

import { execFileSync } from 'node:child_process';
import { mkdtempSync, readFileSync, rmSync } from 'node:fs';
import os from 'node:os';
import path from 'node:path';
import { fileURLToPath } from 'node:url';
import { afterAll, describe, expect, it } from 'vitest';

const fixture = fileURLToPath(new URL('./solidSerialization.fixture.cjs', import.meta.url));
const compileCache = mkdtempSync(path.join(os.tmpdir(), 'pulse-solid-ser-bytecode-'));
const childEnv = { ...process.env, NODE_COMPILE_CACHE: compileCache };
const lock = JSON.parse(
  readFileSync(new URL('../../../package-lock.json', import.meta.url), 'utf8'),
) as { packages: Record<string, { version: string }> };

afterAll(() => {
  rmSync(compileCache, { recursive: true, force: true });
});

// vite-plugin-solid deliberately adds browser conditions to Vitest workers,
// even node-environment tests. A plain Node child exercises the actual server
// export without changing the app/test resolver or mocking its Serializer.
// Each case asserts the installed tuple as well as the real consumer result.
describe('actual Solid resource serialization consumer', () => {
  it.each([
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
  ])('preserves %s on the exact committed graph', (name) => {
    const result = JSON.parse(
      execFileSync(process.execPath, [fixture, name], {
        encoding: 'utf8',
        env: childEnv,
        timeout: 10_000,
      }),
    ) as { case: string; passed: boolean; versions: Record<string, string> };
    expect(result.case).toBe(name);
    expect(result.passed).toBe(true);
    for (const dependency of ['solid-js', 'seroval', 'seroval-plugins']) {
      expect(result.versions[dependency]).toBe(lock.packages[`node_modules/${dependency}`].version);
    }
  });
});
