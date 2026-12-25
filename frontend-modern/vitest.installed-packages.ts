import fs from 'node:fs';
import path from 'node:path';

interface LockedPackage {
  version?: string;
  integrity?: string;
  optional?: boolean;
  devOptional?: boolean;
  os?: string[];
  cpu?: string[];
  libc?: string[];
}

function readPackages(file: string): Record<string, LockedPackage> | null {
  try {
    const { packages = {} } = JSON.parse(fs.readFileSync(file, 'utf8')) as {
      packages?: Record<string, LockedPackage>;
    };
    delete packages['']; // The project itself.
    return packages;
  } catch {
    return null;
  }
}

/**
 * Compare npm's own record of what it installed with the lockfile. Returns
 * nothing when either is absent, such as an install another tool made.
 */
export function installedPackageMismatches(
  projectDir: string,
  platform: string = process.platform,
  arch: string = process.arch,
): string[] {
  const locked = readPackages(path.join(projectDir, 'package-lock.json'));
  const installed = readPackages(path.join(projectDir, 'node_modules', '.package-lock.json'));
  if (!locked || !installed) return [];

  const label = (name: string) => name.replace(/^node_modules\//, '');
  const mismatches: string[] = [];
  for (const [name, entry] of Object.entries(locked)) {
    const have = installed[name];
    if (!have) {
      // npm skips optional packages for other platforms, and what only they need.
      const optional = entry.optional || entry.devOptional;
      const forThisHost = entry.os?.includes(platform) && entry.cpu?.includes(arch) && !entry.libc;
      if (!optional || forThisHost) {
        mismatches.push(`${label(name)} missing, ${entry.version} locked`);
      }
    } else if (have.version !== entry.version || have.integrity !== entry.integrity) {
      mismatches.push(`${label(name)} ${have.version} installed, ${entry.version} locked`);
    }
  }
  for (const [name, entry] of Object.entries(installed)) {
    if (!locked[name]) mismatches.push(`${label(name)} ${entry.version} installed, not locked`);
  }
  return mismatches;
}

export function staleInstallWarning(projectDir: string, mismatches: string[]): string {
  const modules = path.join(projectDir, 'node_modules');
  // `npm ci` through a link empties the install it points to, for everyone.
  const linked = fs.lstatSync(modules).isSymbolicLink();
  const shown = mismatches.slice(0, 5).map((line) => `  ${line}`);
  if (mismatches.length > shown.length) {
    shown.push(`  and ${mismatches.length - shown.length} more`);
  }
  return [
    '',
    `Installed packages do not match package-lock.json (${mismatches.length} differ). Failures in this run may not be real.`,
    ...shown,
    linked
      ? `node_modules links to ${fs.realpathSync(modules)}. Refresh it there, or remove the link and run "npm ci" here.`
      : `Run "npm ci" in ${projectDir}.`,
    '',
  ].join('\n');
}

/**
 * Vitest global setup. An old install fails tests that pass on the versions
 * Pulse ships, and reads as a broken main branch. The warning is repeated when
 * the run ends, beside the failures it explains.
 */
export default function reportStaleInstall(): (() => void) | undefined {
  const projectDir = __dirname;
  const mismatches = installedPackageMismatches(projectDir);
  if (mismatches.length === 0) return undefined;
  const warning = staleInstallWarning(projectDir, mismatches);
  console.warn(warning);
  return () => console.warn(warning);
}
