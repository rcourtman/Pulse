import { execFile } from 'node:child_process';
import os from 'node:os';

const DEFAULT_MAX_BUFFER = 10 * 1024 * 1024;
const JSDOM_WARMUP_SCRIPT = [
  "import { JSDOM, VirtualConsole } from 'jsdom';",
  'const dom = new JSDOM(',
  '  \'<!doctype html><noscript><p></p></noscript><script type="importmap">{"integrity":{}}</script>\',',
  '  { includeNodeLocations: true, virtualConsole: new VirtualConsole() },',
  ');',
  "dom.window.document.querySelectorAll('*');",
  'dom.window.close();',
].join('\n');

export function defaultCliConcurrency() {
  const cpus = typeof os.availableParallelism === 'function'
    ? os.availableParallelism()
    : os.cpus().length;
  // Vitest runs multiple test files concurrently across worker threads; cap
  // each CLI suite to half the host's parallelism (bounded to [2, 4]) so
  // overlapping files do not oversubscribe 4-vCPU CI runners.
  return Math.max(2, Math.min(4, Math.floor((cpus || 2) / 2)));
}

function execNodeProcess(args, { cwd, env, timeout = 15_000, maxBuffer = DEFAULT_MAX_BUFFER }) {
  return new Promise((resolve) => {
    execFile(
      process.execPath,
      args,
      { cwd, env, encoding: 'utf8', timeout, maxBuffer },
      (err, stdout, stderr) => {
        if (!err) {
          resolve({ status: 0, signal: null, error: undefined, stdout, stderr });
          return;
        }
        const isNormalNonZeroExit =
          typeof err.code === 'number' && !err.killed && err.signal == null;
        if (isNormalNonZeroExit) {
          resolve({ status: err.code, signal: null, error: undefined, stdout, stderr });
          return;
        }
        resolve({
          status: typeof err.code === 'number' ? err.code : null,
          signal: err.signal ?? null,
          error: err,
          stdout: stdout ?? '',
          stderr: stderr ?? '',
        });
      },
    );
  });
}

// Populate NODE_COMPILE_CACHE once serially before concurrent tests spawn so
// multiple children do not simultaneously compile and flush jsdom's lazy
// module graph into an empty cache directory.
export async function warmJsdomCompileCache(frontendRoot, env, timeout = 15_000) {
  const result = await execNodeProcess(['--input-type=module', '-e', JSDOM_WARMUP_SCRIPT], {
    cwd: frontendRoot,
    env,
    timeout,
  });
  if (result.error || result.signal || result.status !== 0) {
    throw new Error(
      `Failed to warm jsdom compile cache (status=${result.status}, signal=${result.signal}): ${result.stderr || result.error?.message || 'unknown error'}`,
    );
  }
}

// Bound simultaneous Node child processes per test file so concurrent CLI
// suites saturate available cores without oversubscribing CI runners or
// starving per-child 15-second timeouts.
export function createCliRunner(maxConcurrency = defaultCliConcurrency()) {
  const limit = Math.max(1, maxConcurrency);
  let active = 0;
  const waiters = [];

  const acquire = () => {
    if (active < limit) {
      active += 1;
      return Promise.resolve();
    }
    return new Promise((resolve) => {
      waiters.push(() => {
        active += 1;
        resolve();
      });
    });
  };

  const release = () => {
    active -= 1;
    const next = waiters.shift();
    if (next) next();
  };

  return async function runNodeCli(args, options) {
    await acquire();
    try {
      return await execNodeProcess(args, options);
    } finally {
      release();
    }
  };
}
