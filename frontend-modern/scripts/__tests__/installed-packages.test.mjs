// @vitest-environment node

import fs from 'node:fs';
import os from 'node:os';
import path from 'node:path';
import { afterEach, beforeEach, describe, expect, it } from 'vitest';
import { installedPackageMismatches, staleInstallWarning } from '../../vitest.installed-packages';

const LOCKED = {
  '': { name: 'pulse-frontend' },
  'node_modules/solid-js': { version: '1.9.17', integrity: 'sha512-new' },
  'node_modules/native-linux': {
    version: '2.0.0',
    optional: true,
    os: ['linux'],
    cpu: ['x64'],
  },
  'node_modules/native-musl': {
    version: '2.0.0',
    optional: true,
    os: ['linux'],
    cpu: ['x64'],
    libc: ['musl'],
  },
  'node_modules/only-for-native': { version: '3.0.0', optional: true },
};
const SOLID = { 'node_modules/solid-js': LOCKED['node_modules/solid-js'] };

describe('installed packages check', () => {
  let project;

  const write = (file, packages) => {
    fs.mkdirSync(path.dirname(path.join(project, file)), { recursive: true });
    fs.writeFileSync(path.join(project, file), JSON.stringify({ packages }));
  };
  const install = (packages) => write('node_modules/.package-lock.json', packages);

  beforeEach(() => {
    project = fs.mkdtempSync(path.join(os.tmpdir(), 'pulse-installed-packages-'));
    write('package-lock.json', LOCKED);
  });
  afterEach(() => fs.rmSync(project, { recursive: true, force: true }));

  it('accepts a matching install without packages meant for other platforms', () => {
    install(SOLID);
    expect(installedPackageMismatches(project, 'darwin', 'arm64')).toEqual([]);
  });

  it('names packages that are older, missing or no longer locked', () => {
    install({
      'node_modules/solid-js': { version: '1.9.15', integrity: 'sha512-old' },
      'node_modules/left-over': { version: '4.0.0' },
    });
    expect(installedPackageMismatches(project, 'linux', 'x64')).toEqual([
      'solid-js 1.9.15 installed, 1.9.17 locked',
      'native-linux missing, 2.0.0 locked',
      'left-over 4.0.0 installed, not locked',
    ]);
  });

  it('says nothing about an install npm did not record', () => {
    fs.mkdirSync(path.join(project, 'node_modules'));
    expect(installedPackageMismatches(project)).toEqual([]);
  });

  it('never suggests npm ci through a link, which would empty the shared install', () => {
    const shared = path.join(project, 'shared');
    fs.mkdirSync(shared);
    fs.symlinkSync(shared, path.join(project, 'node_modules'));
    const mismatches = Array.from({ length: 7 }, (_, index) => `package-${index}`);
    const linked = staleInstallWarning(project, mismatches);
    expect(linked).toContain('(7 differ)');
    expect(linked).toContain('and 2 more');
    expect(linked).toContain(`links to ${fs.realpathSync(shared)}`);
    expect(linked).toContain('remove the link and run "npm ci" here');

    fs.unlinkSync(path.join(project, 'node_modules'));
    fs.mkdirSync(path.join(project, 'node_modules'));
    expect(staleInstallWarning(project, mismatches)).toContain(`Run "npm ci" in ${project}.`);
  });
});
