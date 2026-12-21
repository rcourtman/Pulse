export interface CliRunOptions {
  cwd?: string;
  env?: NodeJS.ProcessEnv;
  timeout?: number;
  maxBuffer?: number;
}

export interface CliRunResult {
  status: number | null;
  signal: NodeJS.Signals | null;
  error: Error | undefined;
  stdout: string;
  stderr: string;
}

export interface ConcurrencySemaphore {
  acquire(): Promise<void>;
  release(): void;
}

export function defaultCliConcurrency(): number;
export function createSemaphore(maxConcurrency: number): ConcurrencySemaphore;
export function warmModuleCompileCache(
  frontendRoot: string,
  env: NodeJS.ProcessEnv,
  script: string,
  timeout?: number,
): Promise<void>;
export function warmBuildIntegrityCompileCache(
  frontendRoot: string,
  env: NodeJS.ProcessEnv,
  timeout?: number,
): Promise<void>;
export function warmJsdomCompileCache(
  frontendRoot: string,
  env: NodeJS.ProcessEnv,
  timeout?: number,
): Promise<void>;
export function createCliRunner(
  maxConcurrency?: number,
): (args: string[], options?: CliRunOptions) => Promise<CliRunResult>;
