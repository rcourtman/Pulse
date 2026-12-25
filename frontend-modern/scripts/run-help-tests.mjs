#!/usr/bin/env node
/**
 * Run every unit suite that pins shipped Help guide text.
 *
 * Documentation-only changes skip Build and Test's frontend unit job, so the
 * Public docs workflow and Build and Test's mirrored Help proof are the only
 * checks that exercise guide wording before it reaches main. Suites outside
 * src/features/docs/__tests__ also read docs/*.md or their public mirrors
 * (for example src/utils/__tests__/webhookRetryHelp.test.ts). Running only the
 * docs directory let a guide edit land green and fail the next code change's
 * unit job. Discover those readers from source instead of a hand list.
 *
 * Usage: node scripts/run-help-tests.mjs [--list]
 */
import { spawnSync } from 'node:child_process';
import fs from 'node:fs';
import path from 'node:path';
import { pathToFileURL } from 'node:url';

export const HELP_SUITE_DIRECTORY = 'src/features/docs/__tests__';
// These suites render whole guides. On a busy runner several take about five
// seconds, Vitest's default limit, and one timed out on main while passing on
// the next commit. A test's own longer limit still applies.
const TEST_TIMEOUT_MS = 30_000;
const TEST_FILE = /\.test\.tsx?$/;
const READS_FILES = /\breadFileSync\b/;
// A guide path written directly, via a template, or as path segments.
const GUIDE_REFERENCE =
  /(?:public\/docs\b|['"`/]docs\/[^'"`\s]*\.md\b|['"`]docs['"`]\s*,|['"`]docs\/['"`])/;

/** True when a test source reads files and names a shipped guide location. */
export function readsShippedGuides(source) {
  return READS_FILES.test(source) && GUIDE_REFERENCE.test(source);
}

function walk(directory, found) {
  for (const entry of fs.readdirSync(directory, { withFileTypes: true })) {
    if (entry.name === 'node_modules') continue;
    const full = path.join(directory, entry.name);
    if (entry.isDirectory()) walk(full, found);
    else if (entry.isFile() && TEST_FILE.test(entry.name)) found.push(full);
  }
}

/** Sorted frontend-relative suites outside the Help directory that read guides. */
export function findGuideReadingTests(frontendRoot) {
  const files = [];
  walk(path.join(frontendRoot, 'src'), files);
  return files
    .map((file) => path.relative(frontendRoot, file).split(path.sep).join('/'))
    .filter((relative) => !relative.startsWith(`${HELP_SUITE_DIRECTORY}/`))
    .filter((relative) => readsShippedGuides(fs.readFileSync(path.join(frontendRoot, relative), 'utf8')))
    .sort();
}

/** Complete vitest selection: the Help directory plus every guide reader. */
export function helpTestSelection(frontendRoot) {
  const readers = findGuideReadingTests(frontendRoot);
  if (!fs.statSync(path.join(frontendRoot, HELP_SUITE_DIRECTORY)).isDirectory() || readers.length === 0) {
    throw new Error('Help test discovery found no guide-reading suites; refusing a partial proof.');
  }
  return [HELP_SUITE_DIRECTORY, ...readers];
}

function main(argv) {
  const frontendRoot = process.cwd();
  let selection;
  try {
    selection = helpTestSelection(frontendRoot);
  } catch (error) {
    console.error(error instanceof Error ? error.message : String(error));
    return 2;
  }
  if (argv.includes('--list')) {
    process.stdout.write(`${selection.join('\n')}\n`);
    return 0;
  }
  console.log(`Running ${selection.length} Help selections:\n  ${selection.join('\n  ')}`);
  const vitest = path.join(frontendRoot, 'node_modules', 'vitest', 'vitest.mjs');
  const result = spawnSync(
    process.execPath,
    [vitest, 'run', `--testTimeout=${TEST_TIMEOUT_MS}`, ...selection],
    { stdio: 'inherit' },
  );
  if (result.error) {
    console.error(`Could not start vitest: ${result.error.message}`);
    return 2;
  }
  return result.status ?? 1;
}

if (process.argv[1] && pathToFileURL(path.resolve(process.argv[1])).href === import.meta.url) {
  process.exitCode = main(process.argv.slice(2));
}
