import path from 'node:path';
import { ESLint } from 'eslint';
import { describe, expect, it } from 'vitest';

const frontendRoot = process.cwd();
const eslint = new ESLint({
  cwd: frontendRoot,
  overrideConfigFile: path.join(frontendRoot, 'eslint.config.js'),
});

async function lintSnippet(relativePath, code) {
  const [result] = await eslint.lintText(code, {
    filePath: path.join(frontendRoot, relativePath),
  });
  return result.messages.filter((message) => message.severity === 2);
}

describe('eslint UI safety and dark-mode contrast guardrails', () => {
  it('enforces UI safety and dark-mode contrast rules across src/features and src/utils', async () => {
    const featureErrors = await lintSnippet(
      'src/features/alerts/ExampleCard.tsx',
      `
        export function getBarColor() { return 'blue'; }
        export const ExampleCard = () => (
          <div class="min-h-screen bg-slate-100">
            <span class="bg-blue-50 text-blue-700 dark:bg-blue-500 dark:text-blue-300">Enabled</span>
            <button type="button" class="px-2 hover:bg-slate-100">Cancel</button>
            <div class="dark:bg-white">Bright</div>
            <div class="bg-base text-white">Low contrast</div>
            <div class="hover: bg-surface">Orphan prefix</div>
          </div>
        );
      `,
    );

    const messages = featureErrors.map((entry) => entry.message);
    expect(messages).toContainEqual(expect.stringContaining('@/utils/metricThresholds'));
    expect(messages).toContainEqual(expect.stringContaining('min-h-screen'));
    expect(messages).toContainEqual(expect.stringContaining('opaque dark:bg-*-400/500'));
    expect(messages).toContainEqual(expect.stringContaining('Light hover background'));
    expect(messages).toContainEqual(expect.stringContaining('dark:bg-white'));
    expect(messages).toContainEqual(expect.stringContaining('bg-base with text-white'));
    expect(messages).toContainEqual(expect.stringContaining('Orphaned CSS prefix'));

    const utilErrors = await lintSnippet(
      'src/utils/examplePresentation.ts',
      `
        export const badge = \`bg-blue-50 dark:bg-indigo-500 dark:text-indigo-200\`;
        export const action = \`px-2 hover:bg-gray-100\`;
      `,
    );

    const utilMessages = utilErrors.map((entry) => entry.message);
    expect(utilMessages).toContainEqual(expect.stringContaining('opaque dark:bg-*-400/500'));
    expect(utilMessages).toContainEqual(expect.stringContaining('Light hover background'));
  });

  it('allows WCAG-safe tinted dark badges, paired dark hovers, translucent fills, and dynamic templates', async () => {
    const errors = await lintSnippet(
      'src/features/alerts/AccessibleCard.tsx',
      `
        export const AccessibleCard = (props: { extra: string }) => (
          <div class="min-h-screen bg-base text-base-content">
            <span class="bg-blue-50 text-blue-700 dark:bg-blue-900/30 dark:text-blue-300">Tinted</span>
            <span class="dark:bg-blue-500/20 dark:text-blue-300">Translucent</span>
            <span class="bg-blue-600 text-white dark:bg-blue-500 dark:text-white">Primary</span>
            <span class="bg-amber-200 text-amber-900 dark:bg-amber-400 dark:text-slate-950">High contrast</span>
            <button type="button" class="hover:bg-slate-100 dark:hover:bg-slate-800">Paired</button>
            <button type="button" class="hover:bg-white/10">Translucent hover</button>
            <button type="button" class={\`hover:bg-slate-100 \${props.extra}\`}>Dynamic</button>
          </div>
        );
      `,
    );

    expect(errors).toEqual([]);
  });

  it('preserves shared UI safety and contrast checks in later platform-table and Proxmox-drawer blocks', async () => {
    const tableErrors = await lintSnippet(
      'src/features/docker/ExampleTable.tsx',
      `
        import { createSignal } from 'solid-js';
        export const ExampleTable = () => {
          const [search] = createSignal('');
          return (
            <div class="dark:bg-blue-500 dark:text-blue-300">
              <button type="button" class="hover:bg-slate-100">{search()}</button>
            </div>
          );
        };
      `,
    );

    const tableMessages = tableErrors.map((entry) => entry.message);
    expect(tableMessages).toContainEqual(expect.stringContaining('No bespoke search signal'));
    expect(tableMessages).toContainEqual(expect.stringContaining('opaque dark:bg-*-400/500'));
    expect(tableMessages).toContainEqual(expect.stringContaining('Light hover background'));

    const drawerErrors = await lintSnippet(
      'src/features/proxmox/ProxmoxCephClusterDrawer.tsx',
      `
        export const ProxmoxCephClusterDrawer = () => (
          <div class="bg-base text-white">
            <table><tbody><tr><td class="hover:bg-slate-100">Cell</td></tr></tbody></table>
          </div>
        );
      `,
    );

    const drawerMessages = drawerErrors.map((entry) => entry.message);
    expect(drawerMessages).toContainEqual(expect.stringContaining('No raw <table>'));
    expect(drawerMessages).toContainEqual(expect.stringContaining('bg-base with text-white'));
    expect(drawerMessages).toContainEqual(expect.stringContaining('Light hover background'));
  });

  it('keeps canonical utility owners exempt from helper-duplication rules while enforcing contrast rules', async () => {
    const allowedErrors = await lintSnippet(
      'src/utils/format.ts',
      `
        export function formatRelativeTime(ms: number) { return String(ms); }
        export const tone = 'bg-blue-50 text-blue-700 dark:bg-blue-900/30 dark:text-blue-300';
      `,
    );
    expect(allowedErrors).toEqual([]);

    const contrastErrors = await lintSnippet(
      'src/utils/format.ts',
      `
        export function formatRelativeTime(ms: number) { return String(ms); }
        export const bad = 'dark:bg-blue-500 dark:text-blue-300';
      `,
    );
    expect(contrastErrors.map((entry) => entry.message)).toContainEqual(
      expect.stringContaining('opaque dark:bg-*-400/500'),
    );
  });

  it('enforces legacy-gray and dark-mode contrast checks together on new components and pages', async () => {
    const errors = await lintSnippet(
      'src/components/Alerts/NewControl.tsx',
      `
        export const NewControl = () => (
          <div class="bg-slate-100">
            <span class="dark:bg-red-500 dark:text-red-200">Error</span>
            <button type="button" class="hover:bg-white">Close</button>
          </div>
        );
      `,
    );

    const messages = errors.map((entry) => entry.message);
    expect(messages).toContainEqual(expect.stringContaining('hardcoded tailwind grays'));
    expect(messages).toContainEqual(expect.stringContaining('opaque dark:bg-*-400/500'));
    expect(messages).toContainEqual(expect.stringContaining('Light hover background'));
  });
});
