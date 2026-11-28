// @vitest-environment node

import {
  chmodSync,
  mkdirSync,
  mkdtempSync,
  readFileSync,
  rmSync,
  statSync,
  writeFileSync,
} from 'node:fs';
import os from 'node:os';
import path from 'node:path';
import { afterEach, describe, expect, it } from 'vitest';

import { CORE_SHIPPED_DOCS, resolveDocSourcePath, syncPublicDocs } from '../sync-public-docs.mjs';

const tempDirs = [];

function createFixture() {
  const root = mkdtempSync(path.join(os.tmpdir(), 'pulse-sync-docs-'));
  tempDirs.push(root);
  const targetDocsDir = path.join(root, 'frontend-modern', 'public', 'docs');

  for (const rel of CORE_SHIPPED_DOCS) {
    const source = resolveDocSourcePath(rel, root);
    mkdirSync(path.dirname(source), { recursive: true });
    writeFileSync(source, `# ${rel}\n`);
  }

  return { root, targetDocsDir };
}

afterEach(() => {
  while (tempDirs.length > 0) {
    const dir = tempDirs.pop();
    try {
      // Restore write permission on any read-only test file before cleanup.
      const readme = path.join(dir, 'frontend-modern', 'public', 'docs', 'README.md');
      chmodSync(readme, 0o644);
    } catch {
      // Ignore missing files.
    }
    rmSync(dir, { recursive: true, force: true });
  }
});

describe('sync-public-docs', () => {
  it('seeds core shipped docs and updates all mirrored docs including root-sourced and nested docs', async () => {
    const { root, targetDocsDir } = createFixture();

    // Add extra mirrored docs (both docs/-sourced, nested, and root-sourced)
    // with stale copies under public/docs.
    const extraFiles = [
      {
        source: path.join(root, 'docs', 'ALERTING.md'),
        mirror: path.join(targetDocsDir, 'ALERTING.md'),
        fresh: '# Fresh Alerting\n',
      },
      {
        source: path.join(root, 'docs', 'guides', 'WEBHOOKS.md'),
        mirror: path.join(targetDocsDir, 'guides', 'WEBHOOKS.md'),
        fresh: '# Fresh Webhooks\n',
      },
      {
        source: path.join(root, 'ARCHITECTURE.md'),
        mirror: path.join(targetDocsDir, 'ARCHITECTURE.md'),
        fresh: '# Fresh Architecture\n',
      },
      {
        source: path.join(root, 'CONTRIBUTING.md'),
        mirror: path.join(targetDocsDir, 'CONTRIBUTING.md'),
        fresh: '# Fresh Contributing\n',
      },
    ];
    for (const item of extraFiles) {
      mkdirSync(path.dirname(item.source), { recursive: true });
      writeFileSync(item.source, item.fresh);
      mkdirSync(path.dirname(item.mirror), { recursive: true });
      writeFileSync(item.mirror, '# Stale copy\n');
    }

    const first = await syncPublicDocs({ repoRoot: root, targetDocsDir });
    expect(first.total).toBe(CORE_SHIPPED_DOCS.length + extraFiles.length);
    expect(first.updated).toBe(first.total);
    expect(first.unchanged).toBe(0);

    for (const item of extraFiles) {
      expect(readFileSync(item.mirror, 'utf8')).toBe(item.fresh);
    }
    expect(readFileSync(path.join(targetDocsDir, 'SECURITY.md'), 'utf8')).toBe('# SECURITY.md\n');
  });

  it('skips byte-identical targets without rewriting or failing on read-only unchanged mirrors', async () => {
    const { root, targetDocsDir } = createFixture();

    const first = await syncPublicDocs({ repoRoot: root, targetDocsDir });
    expect(first.updated).toBe(CORE_SHIPPED_DOCS.length);

    const readmeMirror = path.join(targetDocsDir, 'README.md');
    chmodSync(readmeMirror, 0o444);
    const beforeMtimeMs = statSync(readmeMirror).mtimeMs;

    const second = await syncPublicDocs({ repoRoot: root, targetDocsDir });
    expect(second.updated).toBe(0);
    expect(second.unchanged).toBe(CORE_SHIPPED_DOCS.length);
    expect(statSync(readmeMirror).mtimeMs).toBe(beforeMtimeMs);
    expect(readFileSync(readmeMirror, 'utf8')).toBe('# README.md\n');
  });

  it('fails clearly when a mirrored doc has no repository source', async () => {
    const { root, targetDocsDir } = createFixture();
    mkdirSync(targetDocsDir, { recursive: true });
    writeFileSync(path.join(targetDocsDir, 'ORPHAN.md'), '# Missing source\n');

    await expect(syncPublicDocs({ repoRoot: root, targetDocsDir })).rejects.toThrow(/ORPHAN\.md/);
  });
});
