import fs from 'node:fs';
import os from 'node:os';
import path from 'node:path';

import { afterEach, describe, expect, it } from 'vitest';

import {
  HELP_SUITE_DIRECTORY,
  findGuideReadingTests,
  helpTestSelection,
  readsShippedGuides,
} from '../run-help-tests.mjs';

const roots = [];
const fixture = (files) => {
  const root = fs.mkdtempSync(path.join(os.tmpdir(), 'pulse-help-tests-'));
  roots.push(root);
  for (const [relative, source] of Object.entries(files)) {
    fs.mkdirSync(path.dirname(path.join(root, relative)), { recursive: true });
    fs.writeFileSync(path.join(root, relative), source);
  }
  return root;
};

afterEach(() => {
  for (const root of roots.splice(0)) fs.rmSync(root, { recursive: true, force: true });
});

describe('Help test discovery', () => {
  it('recognises each way a suite names a shipped guide', () => {
    const read = "import { readFileSync } from 'node:fs';\n";
    expect(readsShippedGuides(`${read}read('docs/TROUBLESHOOTING.md')`)).toBe(true);
    expect(readsShippedGuides(`${read}read(\`docs/\${name}.md\`)`)).toBe(true);
    expect(readsShippedGuides(`${read}path.join(repoRoot, 'docs', 'PRIVACY.md')`)).toBe(true);
    expect(readsShippedGuides(`${read}read('frontend-modern/public/docs/WEBHOOKS.md')`)).toBe(true);
    // A route string or a source-only reader does not pin guide text.
    expect(readsShippedGuides("expect(url).toBe('/docs/PRIVACY')")).toBe(false);
    expect(readsShippedGuides(`${read}read('src/components/App.tsx')`)).toBe(false);
  });

  it('selects every guide reader outside the Help directory exactly once', () => {
    const root = fixture({
      [`${HELP_SUITE_DIRECTORY}/guide.test.ts`]: "readFileSync('docs/A.md')",
      'src/utils/__tests__/zHelp.test.ts': "readFileSync(`docs/${n}.md`)",
      'src/stores/__tests__/settings.test.tsx': "readFileSync(path.join(root, 'docs', 'B.md'))",
      'src/utils/__tests__/plain.test.ts': "expect('/docs/B').toBeTruthy()",
      'src/utils/helper.ts': "readFileSync('docs/C.md')",
    });
    expect(findGuideReadingTests(root)).toEqual([
      'src/stores/__tests__/settings.test.tsx',
      'src/utils/__tests__/zHelp.test.ts',
    ]);
    expect(helpTestSelection(root)).toEqual([
      HELP_SUITE_DIRECTORY,
      'src/stores/__tests__/settings.test.tsx',
      'src/utils/__tests__/zHelp.test.ts',
    ]);
  });

  it('refuses a selection that would silently drop every guide reader', () => {
    const root = fixture({ [`${HELP_SUITE_DIRECTORY}/guide.test.ts`]: '' });
    expect(() => helpTestSelection(root)).toThrow(/refusing a partial proof/);
  });

  it('covers the repository suites that pin recovery and privacy wording', () => {
    const selection = helpTestSelection(process.cwd());
    expect(selection[0]).toBe(HELP_SUITE_DIRECTORY);
    for (const suite of [
      'src/utils/__tests__/docsLinks.test.ts',
      'src/utils/__tests__/webhookRetryHelp.test.ts',
      'src/stores/__tests__/systemSettings.test.ts',
    ]) {
      expect(selection).toContain(suite);
    }
  });
});
