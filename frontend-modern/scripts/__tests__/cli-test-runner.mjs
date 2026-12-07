import { execFile, spawn } from 'node:child_process';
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

function execProcessWithInput(
  command,
  args,
  { cwd, env, input, timeout = 15_000, maxBuffer = DEFAULT_MAX_BUFFER, detached = false },
) {
  return new Promise((resolve) => {
    const child = spawn(command, args, {
      cwd,
      env,
      detached,
      stdio: ['pipe', 'pipe', 'pipe'],
    });
    const stdoutChunks = [];
    const stderrChunks = [];
    let stdoutBytes = 0;
    let stderrBytes = 0;
    let settled = false;
    let timedOut = false;
    let maxBufferErr;

    const killChild = (sig = 'SIGTERM') => {
      try {
        if (detached && child.pid) {
          process.kill(-child.pid, sig);
        } else {
          child.kill(sig);
        }
      } catch {
        // Process already exited.
      }
    };

    const timer = timeout > 0
      ? setTimeout(() => {
          timedOut = true;
          killChild('SIGTERM');
          setTimeout(() => killChild('SIGKILL'), 1_000).unref();
        }, timeout)
      : null;

    const finish = ({ status, signal, error }) => {
      if (settled) return;
      settled = true;
      if (timer) clearTimeout(timer);
      const stdout = Buffer.concat(stdoutChunks).toString('utf8');
      const stderr = Buffer.concat(stderrChunks).toString('utf8');
      resolve({ status, signal, error, stdout, stderr });
    };

    child.stdout.on('data', (chunk) => {
      stdoutBytes += chunk.length;
      if (stdoutBytes > maxBuffer) {
        maxBufferErr = new Error(`stdout maxBuffer length (${maxBuffer}) exceeded`);
        killChild('SIGKILL');
        return;
      }
      stdoutChunks.push(chunk);
    });

    child.stderr.on('data', (chunk) => {
      stderrBytes += chunk.length;
      if (stderrBytes > maxBuffer) {
        maxBufferErr = new Error(`stderr maxBuffer length (${maxBuffer}) exceeded`);
        killChild('SIGKILL');
        return;
      }
      stderrChunks.push(chunk);
    });

    child.on('error', (error) => {
      finish({ status: null, signal: null, error });
    });

    child.on('close', (code, signal) => {
      if (maxBufferErr) {
        finish({ status: code, signal, error: maxBufferErr });
        return;
      }
      if (timedOut) {
        const err = new Error(`Command timed out after ${timeout}ms: ${command}`);
        err.code = 'ETIMEDOUT';
        finish({ status: code, signal: signal ?? 'SIGTERM', error: err });
        return;
      }
      finish({ status: code, signal, error: undefined });
    });

    child.stdin.on('error', () => {
      // Child may exit before consuming stdin.
    });
    if (input !== undefined) {
      child.stdin.end(input);
    } else {
      child.stdin.end();
    }
  });
}

function execProcess(
  command,
  args,
  { cwd, env, input, timeout = 15_000, maxBuffer = DEFAULT_MAX_BUFFER, detached = false } = {},
) {
  if (input !== undefined || detached) {
    return execProcessWithInput(command, args, { cwd, env, input, timeout, maxBuffer, detached });
  }
  return new Promise((resolve) => {
    execFile(
      command,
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
// multiple children do not simultaneously compile and flush heavy module graphs
// into an empty cache directory.
export async function warmModuleCompileCache(frontendRoot, env, script, timeout = 15_000) {
  const result = await execProcess(process.execPath, ['--input-type=module', '-e', script], {
    cwd: frontendRoot,
    env,
    timeout,
  });
  if (result.error || result.signal || result.status !== 0) {
    throw new Error(
      `Failed to warm module compile cache (status=${result.status}, signal=${result.signal}): ${result.stderr || result.error?.message || 'unknown error'}`,
    );
  }
}

export async function warmJsdomCompileCache(frontendRoot, env, timeout = 15_000) {
  return warmModuleCompileCache(frontendRoot, env, JSDOM_WARMUP_SCRIPT, timeout);
}

function createSemaphore(maxConcurrency) {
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

  return { acquire, release };
}

// Bound simultaneous child processes per test file so concurrent suites
// saturate available cores without oversubscribing CI runners or starving
// per-child timeouts.
export function createProcessRunner(maxConcurrency = defaultCliConcurrency()) {
  const { acquire, release } = createSemaphore(maxConcurrency);
  return async function runProcess(command, args, options = {}) {
    await acquire();
    try {
      return await execProcess(command, args, options);
    } finally {
      release();
    }
  };
}

export function createCliRunner(maxConcurrency = defaultCliConcurrency()) {
  const runProcess = createProcessRunner(maxConcurrency);
  return function runNodeCli(args, options = {}) {
    return runProcess(process.execPath, args, options);
  };
}
