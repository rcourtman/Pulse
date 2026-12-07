export interface CliRunOptions {
  cwd?: string;
  env?: NodeJS.ProcessEnv;
  input?: string | Buffer;
  timeout?: number;
  maxBuffer?: number;
  detached?: boolean;
}

export interface CliRunResult {
  status: number | null;
  signal: NodeJS.Signals | null;
  error: Error | undefined;
  stdout: string;
  stderr: string;
}

export function defaultCliConcurrency(): number;
export function warmModuleCompileCache(
  frontendRoot: string,
  env: NodeJS.ProcessEnv,
  script: string,
  timeout?: number,
): Promise<void>;
export function warmJsdomCompileCache(
  frontendRoot: string,
  env: NodeJS.ProcessEnv,
  timeout?: number,
): Promise<void>;
export function createProcessRunner(
  maxConcurrency?: number,
): (command: string, args: string[], options?: CliRunOptions) => Promise<CliRunResult>;
export function createCliRunner(
  maxConcurrency?: number,
): (args: string[], options?: CliRunOptions) => Promise<CliRunResult>;
