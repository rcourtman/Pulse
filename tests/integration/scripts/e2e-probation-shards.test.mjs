import assert from 'node:assert/strict';
import { execFile } from 'node:child_process';
import fs from 'node:fs/promises';
import os from 'node:os';
import path from 'node:path';
import { fileURLToPath } from 'node:url';
import { promisify } from 'node:util';
import test from 'node:test';

import { PROBATION_SPECS, QUARANTINED_SPECS } from '../e2e-tiering.mjs';
import {
  PROBATION_PROJECTS,
  groupBucketByProject,
  listProbationProjectSpecs,
  listProbationSpecFiles,
  partitionProbationProjectSpecs,
  resolveWeightedProbationShardArgs,
} from './e2e-probation-shards.mjs';

const execute = promisify(execFile);
const __dirname = path.dirname(fileURLToPath(import.meta.url));
const integrationRoot = path.resolve(__dirname, '..');
const testsRoot = path.join(integrationRoot, 'tests');
const weightsPath = path.join(integrationRoot, 'e2e-probation-seconds.json');

test('live repository probation project-specs partition exhaustively and balance across 2, 4, and 8 shards', async () => {
  const allUnits = await listProbationProjectSpecs({
    testsRoot,
    probationSpecs: PROBATION_SPECS,
    quarantinedSpecs: QUARANTINED_SPECS,
  });
  assert.ok(allUnits.length >= 30, `expected at least 30 probation project-specs, got ${allUnits.length}`);

  const quarantined = new Set(
    QUARANTINED_SPECS.map((entry) => entry.replace(/^\*\*\//, '')),
  );
  for (const unit of allUnits) {
    assert.equal(quarantined.has(unit.spec), false, `quarantined spec leaked: ${unit.key}`);
    if (unit.project === 'chromium') {
      assert.notEqual(unit.spec, '04-mobile.spec.ts');
    }
    if (unit.project.startsWith('mobile-')) {
      assert.equal(unit.spec.startsWith('journeys/'), false);
      assert.notEqual(unit.spec, '99-visual-crawl.spec.ts');
    }
  }

  for (const totalShards of [2, 4, 8]) {
    const seen = new Set();
    const loads = [];
    for (let i = 1; i <= totalShards; i += 1) {
      const resolved = await resolveWeightedProbationShardArgs(
        [`--shard=${i}/${totalShards}`, '--pass-with-no-tests', '--max-failures=5', '--global-timeout=600000'],
        { PULSE_E2E_TIER: 'probation' },
      );
      assert.equal(resolved.weighted, true, `expected weighted sharding for ${i}/${totalShards}`);
      assert.equal(resolved.shardIndex, i);
      assert.equal(resolved.totalShards, totalShards);
      assert.ok(resolved.unitCount > 0);
      assert.deepEqual(resolved.args, ['--pass-with-no-tests', '--max-failures=5', '--global-timeout=600000']);
      loads.push(resolved.estimatedSeconds);

      const envJson = JSON.parse(resolved.envPatch.PULSE_E2E_PROJECT_SPECS_JSON);
      assert.deepEqual(envJson, resolved.projectSpecs);
      for (const [project, specs] of Object.entries(envJson)) {
        for (const spec of specs) {
          const key = `${project}:${spec}`;
          assert.equal(seen.has(key), false, `duplicate probation unit across shards: ${key}`);
          seen.add(key);
        }
      }
    }
    assert.deepEqual([...seen].sort(), allUnits.map((unit) => unit.key).sort());

    if (totalShards === 8) {
      assert.ok(
        Math.max(...loads) <= 300,
        `expected peak 8-shard probation load <= 300s (well below 600s global timeout), got ${Math.max(...loads).toFixed(1)}s`,
      );
      const nonPeak = [...loads].sort((a, b) => b - a).slice(1);
      const spread = Math.max(...nonPeak) - Math.min(...nonPeak);
      assert.ok(
        spread <= 15,
        `expected tight non-peak 8-shard balance (<=15s spread), got ${spread.toFixed(1)}s`,
      );
    }
  }
});

test('non-probation tiers, opt-out env, and filtered invocations pass through unchanged', async () => {
  const passthroughCases = [
    [['--shard=1/8'], { PULSE_E2E_TIER: 'stable' }],
    [['--shard=1/8'], {}],
    [['--shard=1/8'], { PULSE_E2E_TIER: 'probation', PULSE_E2E_DISABLE_WEIGHTED_SHARDS: '1' }],
    [['--shard=1/8', '--project=chromium'], { PULSE_E2E_TIER: 'probation' }],
    [['--shard=1/8', '--grep=login'], { PULSE_E2E_TIER: 'probation' }],
    [['--shard=1/8', '--list'], { PULSE_E2E_TIER: 'probation' }],
    [['--shard=1/8', 'tests/01-core-e2e.spec.ts'], { PULSE_E2E_TIER: 'probation' }],
    [['--max-failures=5'], { PULSE_E2E_TIER: 'probation' }],
  ];
  for (const [args, env] of passthroughCases) {
    const resolved = await resolveWeightedProbationShardArgs(args, env);
    assert.equal(resolved.weighted, false, `expected passthrough for ${JSON.stringify({ args, env })}`);
    assert.deepEqual(resolved.args, args);
    assert.equal(resolved.envPatch, undefined);
  }
});

test('unlisted new probation specs receive defaultSeconds and are never dropped', () => {
  const units = [
    { project: 'chromium', spec: 'known.spec.ts', key: 'chromium:known.spec.ts' },
    { project: 'chromium', spec: 'brand-new.spec.ts', key: 'chromium:brand-new.spec.ts' },
    { project: 'mobile-chrome', spec: 'brand-new.spec.ts', key: 'mobile-chrome:brand-new.spec.ts' },
  ];
  const weightsData = {
    defaultSeconds: 12.5,
    projectSpecs: { 'chromium:known.spec.ts': 40 },
  };
  const { buckets, loads } = partitionProbationProjectSpecs(units, weightsData, 2);
  const allKeys = [...buckets[0], ...buckets[1]].map((item) => item.key).sort();
  assert.deepEqual(allKeys, units.map((item) => item.key).sort());
  assert.equal(loads[0] + loads[1], 65);
  assert.deepEqual(groupBucketByProject(buckets[0]), { chromium: ['known.spec.ts'] });
  assert.deepEqual(groupBucketByProject(buckets[1]), {
    chromium: ['brand-new.spec.ts'],
    'mobile-chrome': ['brand-new.spec.ts'],
  });
});

test('probation weights file has valid positive numbers and covers all live probation project-specs', async () => {
  const weights = JSON.parse(await fs.readFile(weightsPath, 'utf8'));
  assert.equal(typeof weights.defaultSeconds, 'number');
  assert.ok(weights.defaultSeconds > 0);

  const liveUnits = new Set(
    (
      await listProbationProjectSpecs({
        testsRoot,
        probationSpecs: PROBATION_SPECS,
        quarantinedSpecs: QUARANTINED_SPECS,
      })
    ).map((unit) => unit.key),
  );
  const liveSpecs = await listProbationSpecFiles({
    testsRoot,
    probationSpecs: PROBATION_SPECS,
    quarantinedSpecs: QUARANTINED_SPECS,
  });
  assert.equal(liveSpecs.length, PROBATION_SPECS.length);

  const validProjects = new Set(PROBATION_PROJECTS.map((project) => project.name));
  for (const [key, seconds] of Object.entries(weights.projectSpecs)) {
    const colon = key.indexOf(':');
    assert.ok(colon > 0, `invalid project:spec key ${key}`);
    const project = key.slice(0, colon);
    assert.equal(validProjects.has(project), true, `unknown project in weights file: ${project}`);
    assert.equal(typeof seconds, 'number', `non-numeric weight for ${key}`);
    assert.ok(Number.isFinite(seconds) && seconds > 0, `invalid weight for ${key}: ${seconds}`);
    assert.equal(liveUnits.has(key), true, `stale or non-probation entry in weights file: ${key}`);
  }
  for (const key of liveUnits) {
    assert.equal(
      Object.prototype.hasOwnProperty.call(weights.projectSpecs, key),
      true,
      `missing live probation unit from weights file: ${key}`,
    );
  }
});

test('run-playwright.mjs applies weighted probation sharding end-to-end and supports opt-out', async (t) => {
  const stubDir = await fs.mkdtemp(path.join(os.tmpdir(), 'pulse-probation-shard-'));
  t.after(() => fs.rm(stubDir, { recursive: true, force: true }));

  const recordFile = path.join(stubDir, 'npx-call.json');
  const stubNpx = path.join(stubDir, 'npx');
  await fs.writeFile(
    stubNpx,
    `#!${process.execPath}
import fs from 'node:fs';
fs.writeFileSync(${JSON.stringify(recordFile)}, JSON.stringify({
  args: process.argv.slice(2),
  projectSpecsJson: process.env.PULSE_E2E_PROJECT_SPECS_JSON ?? null,
}));
`,
    { mode: 0o755 },
  );

  const baseEnv = {
    ...process.env,
    PATH: `${stubDir}:${process.env.PATH || ''}`,
    PULSE_E2E_SKIP_DOCKER: 'true',
    PULSE_E2E_SKIP_PLAYWRIGHT_INSTALL: 'true',
    PULSE_E2E_USE_HOT_DEV: 'false',
  };

  const probRun = await execute(
    process.execPath,
    ['./scripts/run-playwright.mjs', '--shard=1/8', '--pass-with-no-tests', '--max-failures=5', '--global-timeout=600000'],
    { cwd: integrationRoot, env: { ...baseEnv, PULSE_E2E_TIER: 'probation' }, timeout: 10000 },
  );
  assert.match(
    probRun.stdout,
    /\[integration\] probation shard 1\/8: \d+ weighted project-specs across \d+ project\(s\) \(est \d+\.\ds\)/,
  );
  const call = JSON.parse(await fs.readFile(recordFile, 'utf8'));
  assert.deepEqual(call.args, [
    'playwright',
    'test',
    '--pass-with-no-tests',
    '--max-failures=5',
    '--global-timeout=600000',
  ]);
  const parsedMap = JSON.parse(call.projectSpecsJson);
  assert.deepEqual(parsedMap, { chromium: ['100-interaction-stability.spec.ts'] });

  await execute(
    process.execPath,
    ['./scripts/run-playwright.mjs', '--shard=1/8'],
    {
      cwd: integrationRoot,
      env: { ...baseEnv, PULSE_E2E_TIER: 'probation', PULSE_E2E_DISABLE_WEIGHTED_SHARDS: '1' },
      timeout: 10000,
    },
  );
  const optOutCall = JSON.parse(await fs.readFile(recordFile, 'utf8'));
  assert.deepEqual(optOutCall.args, ['playwright', 'test', '--shard=1/8']);
  assert.equal(optOutCall.projectSpecsJson, null);
});
