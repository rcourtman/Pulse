import { mkdir, readdir, readFile, writeFile } from 'node:fs/promises';
import path from 'node:path';
import { fileURLToPath, pathToFileURL } from 'node:url';

const __filename = fileURLToPath(import.meta.url);
const __dirname = path.dirname(__filename);
const defaultFrontendRoot = path.resolve(__dirname, '..');
const defaultRepoRoot = path.resolve(defaultFrontendRoot, '..');
const defaultTargetDocsDir = path.join(defaultFrontendRoot, 'public', 'docs');

// Shipped from the repository root rather than docs/. Matches
// scripts/check_docs_mirror.py and docsLinks.test.ts.
export const ROOT_SOURCED_DOCS = new Set([
  'SECURITY.md',
  'TERMS.md',
  'ARCHITECTURE.md',
  'CONTRIBUTING.md',
]);

// Baseline docs seeded even when public/docs does not yet exist (e.g. minimal
// build fixtures). Existing markdown files under public/docs are discovered
// dynamically so all shipped mirrors stay in sync with repo docs.
export const CORE_SHIPPED_DOCS = [
  'README.md',
  'MIGRATION_UNIFIED_NAV.md',
  'PRIVACY.md',
  'CONFIGURATION.md',
  'UNIFIED_AGENT.md',
  'AGENT_SECURITY.md',
  'PROXY_AUTH.md',
  'TRUENAS.md',
  'SECURITY.md',
  'TERMS.md',
];

export function resolveDocSourcePath(relativeTarget, repoRoot = defaultRepoRoot) {
  const normalized = relativeTarget.split(path.sep).join('/');
  if (ROOT_SOURCED_DOCS.has(normalized)) {
    return path.join(repoRoot, normalized);
  }
  return path.join(repoRoot, 'docs', ...normalized.split('/'));
}

async function collectMirroredMarkdown(dir, prefix = '') {
  let entries;
  try {
    entries = await readdir(dir, { withFileTypes: true });
  } catch (error) {
    if (error?.code === 'ENOENT') return [];
    throw error;
  }

  const found = [];
  for (const entry of entries) {
    const relative = prefix ? `${prefix}/${entry.name}` : entry.name;
    if (entry.isDirectory()) {
      found.push(...(await collectMirroredMarkdown(path.join(dir, entry.name), relative)));
    } else if (entry.isFile() && entry.name.endsWith('.md')) {
      found.push(relative);
    }
  }
  return found;
}

export async function syncPublicDocs({
  repoRoot = defaultRepoRoot,
  targetDocsDir = defaultTargetDocsDir,
} = {}) {
  await mkdir(targetDocsDir, { recursive: true });

  const discovered = await collectMirroredMarkdown(targetDocsDir);
  const targets = Array.from(new Set([...CORE_SHIPPED_DOCS, ...discovered])).sort();

  let updated = 0;
  let unchanged = 0;

  for (const relativeTarget of targets) {
    const sourcePath = resolveDocSourcePath(relativeTarget, repoRoot);
    const targetPath = path.join(targetDocsDir, ...relativeTarget.split('/'));
    const sourceBytes = await readFile(sourcePath);

    let existingBytes = null;
    try {
      existingBytes = await readFile(targetPath);
    } catch (error) {
      if (error?.code !== 'ENOENT') throw error;
    }

    if (existingBytes !== null && existingBytes.equals(sourceBytes)) {
      unchanged += 1;
      continue;
    }

    await mkdir(path.dirname(targetPath), { recursive: true });
    await writeFile(targetPath, sourceBytes);
    updated += 1;
  }

  console.log(
    `Synced shipped docs to ${targetDocsDir} (${updated} updated, ${unchanged} unchanged)`,
  );
  return { updated, unchanged, total: targets.length };
}

const isMainModule = process.argv[1]
  ? pathToFileURL(process.argv[1]).href === import.meta.url
  : false;

if (isMainModule) {
  syncPublicDocs().catch((error) => {
    console.error(error instanceof Error ? error.message : String(error));
    process.exit(1);
  });
}
