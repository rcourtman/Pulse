// @vitest-environment node

import { describe, expect, it, vi } from 'vitest';

const enableVitestCompileCacheMock = vi.hoisted(() => vi.fn(() => '/tmp/vitest-compile-cache'));

const partitionVitestFilesMock = vi.hoisted(() =>
  vi.fn(() => ({
    nodeFiles: ['src/a.test.ts', 'src/b.test.ts'],
    nodeSharedFiles: ['src/a.test.ts'],
    nodeIsolatedFiles: ['src/b.test.ts'],
    jsdomSharedFiles: ['src/c.test.ts'],
    jsdomSolidSharedFiles: ['src/d.test.tsx'],
  })),
);

vi.mock('../../vitest.projects', () => ({
  enableVitestCompileCache: enableVitestCompileCacheMock,
  partitionVitestFiles: partitionVitestFilesMock,
  stripSolidAutoJestDom: (plugin) => plugin,
}));

import viteConfig from '../../vite.config';

describe('vite.config.ts Vitest projects', () => {
  it('defines all five inline projects without extends:true so Vitest does not re-execute vite.config.ts per project', async () => {
    enableVitestCompileCacheMock.mockClear();
    partitionVitestFilesMock.mockClear();

    const resolved = await (typeof viteConfig === 'function'
      ? viteConfig({ command: 'serve', mode: 'test', isSsrBuild: false, isPreview: false })
      : viteConfig);

    expect(enableVitestCompileCacheMock).toHaveBeenCalledTimes(1);
    expect(partitionVitestFilesMock).toHaveBeenCalledTimes(1);
    expect(resolved?.test?.globalSetup).toEqual(['./vitest.installed-packages.ts']);
    const projects = resolved?.test?.projects ?? [];
    expect(projects.map((project) => project.test?.name)).toEqual([
      'node-shared',
      'node',
      'jsdom-shared',
      'jsdom-solid-shared',
      'jsdom',
    ]);

    for (const project of projects) {
      expect(project.extends).toBeUndefined();
      expect(Array.isArray(project.plugins)).toBe(true);
      expect(project.plugins.length).toBe(2);
      expect(project.resolve).toMatchObject({
        conditions: ['import', 'browser', 'default'],
      });
      expect(project.test).toMatchObject({
        pool: 'threads',
        css: false,
        globals: true,
      });
    }
  });

  it('does not enable the Vitest compile cache or partition projects outside test mode', async () => {
    enableVitestCompileCacheMock.mockClear();
    partitionVitestFilesMock.mockClear();

    const resolved = await (typeof viteConfig === 'function'
      ? viteConfig({ command: 'build', mode: 'production', isSsrBuild: false, isPreview: false })
      : viteConfig);

    expect(enableVitestCompileCacheMock).not.toHaveBeenCalled();
    expect(partitionVitestFilesMock).not.toHaveBeenCalled();
    expect(resolved?.test?.projects).toBeUndefined();
  });
});
