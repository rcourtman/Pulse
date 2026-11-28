import { spawnSync } from 'node:child_process';
import fs from 'node:fs';
import os from 'node:os';
import path from 'node:path';

import { afterEach, describe, expect, it } from 'vitest';

const auditPath = path.join(process.cwd(), 'scripts', 'theme-audit.mjs');
const temporaryRoots = [];

const makeFrontendRoot = () => {
  const frontendRoot = fs.mkdtempSync(path.join(os.tmpdir(), 'pulse-theme-audit-'));
  temporaryRoots.push(frontendRoot);
  fs.mkdirSync(path.join(frontendRoot, 'src'), { recursive: true });
  return frontendRoot;
};

const writeFile = (frontendRoot, relativePath, content) => {
  const fullPath = path.join(frontendRoot, relativePath);
  fs.mkdirSync(path.dirname(fullPath), { recursive: true });
  fs.writeFileSync(fullPath, content);
};

const runAudit = (frontendRoot) =>
  spawnSync(process.execPath, [auditPath], { cwd: frontendRoot, encoding: 'utf8' });

afterEach(() => {
  while (temporaryRoots.length > 0) {
    fs.rmSync(temporaryRoots.pop(), { force: true, recursive: true });
  }
});

describe('theme audit', () => {
  it('accepts min-h-screen shells using semantic bg-page, bg-surface, and bg-surface-alt', () => {
    const frontendRoot = makeFrontendRoot();
    writeFile(
      frontendRoot,
      'src/Shell.tsx',
      `export const Shell = () => (
        <>
          <div class="min-h-screen bg-page text-base-content" />
          <div class="min-h-screen bg-surface" />
          <div class="min-h-screen bg-surface-alt" />
        </>
      );`,
    );

    const result = runAudit(frontendRoot);
    expect(result.status).toBe(0);
    expect(result.stdout).toContain('Theme audit passed with no findings.');
  });

  it('rejects dead bg-base and hardcoded palette backgrounds on min-h-screen wrappers', () => {
    const frontendRoot = makeFrontendRoot();
    writeFile(
      frontendRoot,
      'src/BrokenShell.tsx',
      `export const BrokenShell = () => (
        <>
          <div class="min-h-screen bg-base text-base-content" />
          <div class="min-h-screen bg-slate-100" />
        </>
      );`,
    );

    const result = runAudit(frontendRoot);
    expect(result.status).toBe(1);
    expect(result.stderr).toContain('theme-shell/dead-bg-base');
    expect(result.stderr).toContain('theme-shell/semantic-background');
    expect(result.stderr).toContain('bg-page/bg-surface/bg-surface-alt');
  });

  it('rejects dead bg-base paired with a hardcoded background instead of treating bg-base as semantic', () => {
    const frontendRoot = makeFrontendRoot();
    writeFile(
      frontendRoot,
      'src/MixedShell.tsx',
      `export const MixedShell = () => <div class="min-h-screen bg-base bg-slate-100" />;`,
    );

    const result = runAudit(frontendRoot);
    expect(result.status).toBe(1);
    expect(result.stderr).toContain('theme-shell/dead-bg-base');
    expect(result.stderr).toContain('theme-shell/semantic-background');
  });
});
