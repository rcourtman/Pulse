import fs from 'node:fs';
import os from 'node:os';
import path from 'node:path';
import { expect, it } from 'vitest';
import { createCliRunner } from './cli-test-runner.mjs';

it('keeps bulk edit copy canonical without treating image status as alert settings', async () => {
  const root = fs.mkdtempSync(path.join(os.tmpdir(), 'pulse-platform-audit-'));
  const cwd = path.join(root, 'frontend-modern');
  function put(file, content) {
    const target = path.join(cwd, file);
    fs.mkdirSync(path.dirname(target), { recursive: true });
    fs.writeFileSync(target, content);
  }
  try {
    for (const file of [
      '../docs/release-control/v6/internal/PLATFORM_SUPPORT_MANIFEST.json',
      'src/utils/platformSupportManifest.generated.ts',
    ]) {
      put(file, fs.readFileSync(path.resolve(file)));
    }
    for (const file of [
      '../internal/api/diagnostics.go',
      '../internal/api/router_routes_licensing.go',
      '../internal/api/system_settings.go',
      '../internal/config/config.go',
      '../internal/config/persistence.go',
      '../pkg/server/server.go',
      'src/stores/systemSettings.ts',
      'src/types/config.ts',
      'src/components/Settings/DiagnosticsResultsPanel.tsx',
      'src/components/Settings/diagnosticsModel.ts',
    ]) {
      put(file, '');
    }
    put('src/features/images/Status.tsx', "export const label = 'Unchanged';");
    put('src/components/Alerts/Options.tsx', "export const label = 'Unchanged';");
    put('src/components/Editor.tsx', "const label = selectedIds.length && 'Unchanged';");
    put('src/components/Settings.tsx', "const title = 'Bulk Edit Settings';");
    const run = createCliRunner();
    const result = await run([path.resolve('scripts/canonical-platform-audit.mjs')], { cwd });
    expect(result.status).toBe(1);
    for (const file of ['Alerts/Options', 'Editor', 'Settings']) {
      expect(result.stderr).toContain(file + '.tsx:1 [canonical-alerts/no-local-bulk-edit-copy]');
    }
    expect(result.stderr).not.toContain('images/Status.tsx');
  } finally {
    fs.rmSync(root, { recursive: true, force: true });
  }
});
