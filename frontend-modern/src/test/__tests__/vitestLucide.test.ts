import fs from 'node:fs';
import os from 'node:os';
import path from 'node:path';
import { afterEach, describe, expect, it } from 'vitest';
import { createLucideTestPlugin, loadLucideIconMap } from '../../../vitest.lucide';

const roots: string[] = [];
function fixture() {
  const root = fs.mkdtempSync(path.join(os.tmpdir(), 'pulse-lucide-test-'));
  roots.push(root);
  const barrel = path.join(root, 'node_modules/lucide-solid/dist/esm/lucide-solid.js');
  fs.mkdirSync(path.dirname(barrel), { recursive: true });
  fs.writeFileSync(
    barrel,
    `export { default as Check, default as CheckIcon, default as LucideCheck } from './icons/check.js';
export { default as ActivitySquare, default as SquareActivity } from './icons/square-activity.js';
export { default as Icon } from './Icon.js';
export { index as icons };
`,
  );
  return createLucideTestPlugin(root);
}

afterEach(() => {
  for (const root of roots.splice(0)) fs.rmSync(root, { recursive: true, force: true });
});

describe('test-only Lucide imports', () => {
  it('maps installed icon aliases, not utility exports or guessed kebab-case names', () => {
    fixture();
    const icons = loadLucideIconMap(roots[0]);
    expect(icons.get('Check')).toBe('lucide-solid/icons/check');
    expect(icons.get('CheckIcon')).toBe(icons.get('LucideCheck'));
    expect(icons.get('ActivitySquare')).toBe('lucide-solid/icons/square-activity');
    expect(icons.has('Icon')).toBe(false);
    expect(icons.has('icons')).toBe(false);
  });

  it('rewrites real multiline imports and aliases while preserving other bindings and code', () => {
    const plugin = fixture();
    const result = plugin.transform(
      `// Keep this comment
import {
  Check /* icon comment */ as StatusCheck,
  CheckIcon,
  ActivitySquare,
  Icon,
  type IconProps,
} from 'lucide-solid';
export const value = StatusCheck;
import { SquareActivity as Activity } from "lucide-solid";`,
      '/workspace/src/consumer.tsx',
    );
    expect(result?.code).toBe(`// Keep this comment
import StatusCheck from 'lucide-solid/icons/check';
import CheckIcon from 'lucide-solid/icons/check';
import ActivitySquare from 'lucide-solid/icons/square-activity';
import { Icon, type IconProps } from 'lucide-solid';
export const value = StatusCheck;
import Activity from 'lucide-solid/icons/square-activity';`);
  });

  it('never rewrites text that only looks like an import', () => {
    const plugin = fixture();
    const code = [
      '/*',
      "import { Check } from 'lucide-solid';",
      '*/',
      'const example = `',
      "import { Check } from 'lucide-solid';",
      '`;',
      '// import { Check } from "lucide-solid";',
    ].join('\n');
    expect(plugin.transform(code, '/workspace/src/example.ts')).toBeNull();
    const result = plugin.transform(
      code + '\nimport { Check } from "lucide-solid";',
      '/workspace/src/example.ts',
    );
    expect(result?.code).toBe(code + "\nimport Check from 'lucide-solid/icons/check';");
  });

  it.each([
    "import type { Check } from 'lucide-solid';",
    "import { type Check } from 'lucide-solid';",
    "import * as Lucide from 'lucide-solid';",
    "import Default, { Check } from 'lucide-solid';",
    "import 'lucide-solid';",
    "export { Check } from 'lucide-solid';",
    "const icons = import('lucide-solid');",
    "import { Icon, Unknown } from 'lucide-solid';",
    "import Check from 'lucide-solid/icons/check';",
    "import { Check } from 'lucide-solid' with { type: 'json' };",
  ])('preserves unsupported, non-icon and type-only forms: %s', (code) => {
    expect(fixture().transform(code, '/workspace/src/consumer.ts')).toBeNull();
  });

  it.each([
    '/workspace/node_modules/consumer/index.ts',
    'C:\\workspace\\node_modules\\consumer\\index.ts',
    '/workspace/src/example.md',
  ])('does not transform dependency or resource reads: %s', (id) => {
    expect(fixture().transform("import { Check } from 'lucide-solid';", id)).toBeNull();
  });

  it.each(['raw', 'url', 'other'])('does not transform resource query IDs: %s', (query) => {
    // These are synthetic transform IDs, not raw-source imports or file reads.
    const id = `/workspace/src/consumer.ts?${query}`;
    expect(fixture().transform("import { Check } from 'lucide-solid';", id)).toBeNull();
  });

  it('falls back to the original module when the package is missing or its format changes', () => {
    const plugin = fixture();
    fs.writeFileSync(
      path.join(roots[0], 'node_modules/lucide-solid/dist/esm/lucide-solid.js'),
      'export const Check = () => null;',
    );
    expect(plugin.transform("import { Check } from 'lucide-solid';", '/test.ts')).toBeNull();
    expect(loadLucideIconMap(path.join(roots[0], 'missing')).size).toBe(0);
  });
});
