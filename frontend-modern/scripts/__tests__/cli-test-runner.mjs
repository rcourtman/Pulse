import { execFile } from 'node:child_process';
import os from 'node:os';

const DEFAULT_MAX_BUFFER = 10 * 1024 * 1024;

export function defaultCliConcurrency() {
  const cpus = typeof os.availableParallelism === 'function'
    ? os.availableParallelism()
    : os.cpus().length;
  return Math.max(2, Math.min(4, cpus || 2));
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
