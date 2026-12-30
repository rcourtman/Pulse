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
  listStableSpecFiles,
  parseShardArg,
  partitionStableSpecs,
  resolveWeightedStableShardArgs,
} from './e2e-stable-shards.mjs';

const execute = promisify(execFile);
const __dirname = path.dirname(fileURLToPath(import.meta.url));
const integrationRoot = path.resolve(__dirname, '..');
const testsRoot = path.join(integrationRoot, 'tests');
const weightsPath = path.join(integrationRoot, 'e2e-stable-seconds.json');

test('parseShardArg handles valid and invalid shard flags', () => {
  assert.deepEqual(parseShardArg(['--shard=2/4']), {
    index: 2,
    total: 4,
    remainingArgs: [],
  });
  assert.deepEqual(parseShardArg(['--reporter=list', '--shard', '3/4', '--retries=1']), {
    index: 3,
    total: 4,
    remainingArgs: ['--reporter=list', '--retries=1'],
  });
  assert.equal(parseShardArg(['--shard=0/4']), null);
  assert.equal(parseShardArg(['--shard=5/4']), null);
  assert.equal(parseShardArg(['--shard=1/1']), null);
  assert.equal(parseShardArg(['--shard=1/4', '--shard=2/4']), null);
  assert.equal(parseShardArg(['--shard']), null);
  assert.equal(parseShardArg(['--project=chromium']), null);
});

test('live repository stable specs partition exhaustively and balance across 2, 3, and 4 shards', async () => {
  const allStable = await listStableSpecFiles({
    testsRoot,
    probationSpecs: PROBATION_SPECS,
    quarantinedSpecs: QUARANTINED_SPECS,
  });
  assert.ok(allStable.length >= 10, `expected at least 10 stable specs, got ${allStable.length}`);

  const excluded = new Set(
    [...PROBATION_SPECS, ...QUARANTINED_SPECS].map((entry) => entry.replace(/^\*\*\//, '')),
  );
  for (const spec of allStable) {
    assert.equal(excluded.has(spec), false, `excluded spec leaked into stable list: ${spec}`);
  }

  for (const totalShards of [2, 3, 4]) {
    const seen = new Set();
    const loads = [];
    for (let i = 1; i <= totalShards; i += 1) {
      const resolved = await resolveWeightedStableShardArgs(
        [`--shard=${i}/${totalShards}`],
        { PULSE_E2E_TIER: 'stable' },
      );
      assert.equal(resolved.weighted, true, `expected weighted sharding for ${i}/${totalShards}`);
      assert.equal(resolved.shardIndex, i);
      assert.equal(resolved.totalShards, totalShards);
      assert.ok(resolved.specCount > 0);
      loads.push(resolved.estimatedSeconds);
      const specArgs = resolved.args.filter((arg) => !arg.startsWith('--workers='));
      if (totalShards === 4 && (i === 2 || i === 3 || i === 4)) {
        assert.equal(resolved.workers, 2);
        assert.ok(resolved.args.includes('--workers=2'), `expected --workers=2 on read-only parallel shard ${i}/4`);
      } else {
        assert.equal(resolved.workers, 1);
        assert.equal(resolved.args.some((arg) => arg.startsWith('--workers=')), false);
      }
      for (const arg of specArgs) {
        assert.match(arg, /^tests\/.+\.spec\.ts$/);
        const rel = arg.slice('tests/'.length);
        assert.equal(seen.has(rel), false, `duplicate spec across shards: ${rel}`);
        seen.add(rel);
      }
    }
    assert.deepEqual([...seen].sort(), allStable);
    if (totalShards === 4) {
      const spread = Math.max(...loads) - Math.min(...loads);
      assert.ok(
        spread <= 15,
        `expected tight ${totalShards}-shard balance (<=15s spread), got ${spread.toFixed(1)}s`,
      );
    }
  }
});

test('8-shard runs balance when all specs fit and fall back uniformly to native sharding when one spec outweighs an ideal shard', async () => {
  const liveWeights = JSON.parse(await fs.readFile(weightsPath, 'utf8'));
  const allStable = await listStableSpecFiles({
    testsRoot,
    probationSpecs: PROBATION_SPECS,
    quarantinedSpecs: QUARANTINED_SPECS,
  });

  // When every spec fits below totalLoad / 8, 8-shard runs balance cleanly
  // with weighted partitioning and zero overlap.
  const fittingEightWeights = {
    ...liveWeights,
    specs: {
      ...liveWeights.specs,
      '83-product-trust-accessibility.spec.ts': 95,
      'backup-availability.spec.ts': 95,
    },
  };
  const seen = new Set();
  const loads = [];
  for (let i = 1; i <= 8; i += 1) {
    const resolved = await resolveWeightedStableShardArgs(
      [`--shard=${i}/8`],
      { PULSE_E2E_TIER: 'stable' },
      { weightsData: fittingEightWeights },
    );
    assert.equal(resolved.weighted, true, `expected weighted sharding for fitting ${i}/8`);
    loads.push(resolved.estimatedSeconds);
    for (const arg of resolved.args) {
      const rel = arg.slice('tests/'.length);
      assert.equal(seen.has(rel), false, `duplicate spec across fitting 8 shards: ${rel}`);
      seen.add(rel);
    }
  }
  assert.deepEqual([...seen].sort(), allStable);
  const spread = Math.max(...loads) - Math.min(...loads);
  assert.ok(spread <= 15, `expected tight fitting 8-shard balance (<=15s spread), got ${spread.toFixed(1)}s`);

  // Live weights currently have maxWeight (83-product-trust-accessibility.spec.ts,
  // 171.0s) above totalLoad / 8 (~152.1s), so 8-shard runs fall back uniformly
  // to Playwright native sharding, which splits multi-project specs across shards.
  for (let i = 1; i <= 8; i += 1) {
    const resolved = await resolveWeightedStableShardArgs(
      [`--shard=${i}/8`],
      { PULSE_E2E_TIER: 'stable' },
    );
    assert.equal(resolved.weighted, false, `expected uniform native fallback for live ${i}/8`);
    assert.deepEqual(resolved.args, [`--shard=${i}/8`]);
  }

  const oversized = await resolveWeightedStableShardArgs(
    ['--shard=1/4'],
    { PULSE_E2E_TIER: 'stable' },
    {
      weightsData: {
        ...liveWeights,
        readOnlyParallel: undefined,
        specs: {
          ...liveWeights.specs,
          '83-product-trust-accessibility.spec.ts': 600,
        },
      },
    },
  );
  assert.equal(oversized.weighted, false);
  assert.deepEqual(oversized.args, ['--shard=1/4']);
});

test('readOnlyParallel isolates audited specs, respects explicit worker flags, and excludes new unlisted specs', async () => {
  const specs = ['ro-a.spec.ts', 'ro-b.spec.ts', 'mut-1.spec.ts', 'mut-2.spec.ts', 'new-unlisted.spec.ts'];
  const weightsData = {
    defaultSeconds: 15,
    readOnlyParallel: {
      totalShards: 2,
      shard: 1,
      workers: 2,
      specs: ['ro-a.spec.ts', 'ro-b.spec.ts'],
    },
    specs: {
      'ro-a.spec.ts': 60,
      'ro-b.spec.ts': 40,
      'mut-1.spec.ts': 25,
      'mut-2.spec.ts': 20,
    },
  };
  const { buckets, loads, shardWorkers } = partitionStableSpecs(specs, weightsData, 2);
  assert.deepEqual(buckets[0], ['ro-a.spec.ts', 'ro-b.spec.ts']);
  assert.deepEqual(buckets[1], ['mut-1.spec.ts', 'mut-2.spec.ts', 'new-unlisted.spec.ts']);
  assert.deepEqual(shardWorkers, [2, 1]);
  assert.deepEqual(loads, [50, 60]);

  const multiSpecs = ['ro-a.spec.ts', 'ro-b.spec.ts', 'ro-c.spec.ts', 'mut-1.spec.ts', 'mut-2.spec.ts', 'new-unlisted.spec.ts'];
  const multiWeights = {
    defaultSeconds: 15,
    fixedShardSeconds: { '2': 20 },
    readOnlyParallel: {
      totalShards: 4,
      shards: [2, 3],
      workers: 2,
      specs: ['ro-a.spec.ts', 'ro-b.spec.ts', 'ro-c.spec.ts'],
    },
    specs: {
      'ro-a.spec.ts': 100,
      'ro-b.spec.ts': 60,
      'ro-c.spec.ts': 40,
      'mut-1.spec.ts': 35,
      'mut-2.spec.ts': 25,
    },
  };
  const multi = partitionStableSpecs(multiSpecs, multiWeights, 4);
  assert.deepEqual(multi.shardWorkers, [1, 2, 2, 1]);
  assert.deepEqual([...multi.buckets[1], ...multi.buckets[2]].sort(), ['ro-a.spec.ts', 'ro-b.spec.ts', 'ro-c.spec.ts']);
  assert.deepEqual([...multi.buckets[0], ...multi.buckets[3]].sort(), ['mut-1.spec.ts', 'mut-2.spec.ts', 'new-unlisted.spec.ts']);

  const explicit = await resolveWeightedStableShardArgs(
    ['--shard=2/4', '--workers=1'],
    { PULSE_E2E_TIER: 'stable' },
  );
  assert.equal(explicit.weighted, true);
  assert.equal(explicit.workers, 1);
  assert.equal(explicit.args.filter((arg) => arg.startsWith('--workers=')).length, 1);
  assert.ok(explicit.args.includes('--workers=1'));
});

test('non-stable tiers, opt-out env, and filtered invocations pass through unchanged', async () => {
  const cases = [
    [['--shard=1/4'], {}],
    [['--shard=1/4'], { PULSE_E2E_TIER: 'probation' }],
    [['--shard=1/4'], { PULSE_E2E_TIER: 'stable', PULSE_E2E_DISABLE_WEIGHTED_SHARDS: '1' }],
    [['--shard=1/4', '--project=chromium'], { PULSE_E2E_TIER: 'stable' }],
    [['--shard=1/4', '--grep', 'auth'], { PULSE_E2E_TIER: 'stable' }],
    [['--shard=1/4', 'tests/00-diagnostic.spec.ts'], { PULSE_E2E_TIER: 'stable' }],
    [['--shard=1/4', '--list'], { PULSE_E2E_TIER: 'stable' }],
    [['--shard=1/4', '--config=fixture-readiness.config.ts'], { PULSE_E2E_TIER: 'stable' }],
  ];
  for (const [args, env] of cases) {
    const resolved = await resolveWeightedStableShardArgs(args, env);
    assert.equal(resolved.weighted, false, `expected passthrough for ${JSON.stringify(args)}`);
    assert.deepEqual(resolved.args, args);
  }
});

test('unlisted new specs receive defaultSeconds and are never dropped', () => {
  const specs = ['a.spec.ts', 'b.spec.ts', 'c.spec.ts', 'new-unlisted.spec.ts'];
  const weightsData = {
    defaultSeconds: 12.5,
    specs: { 'a.spec.ts': 30, 'b.spec.ts': 20, 'c.spec.ts': 10 },
  };
  const { buckets, loads } = partitionStableSpecs(specs, weightsData, 2);
  assert.deepEqual([...buckets[0], ...buckets[1]].sort(), specs);
  assert.equal(loads[0] + loads[1], 72.5);
});

test('fixedShardSeconds offsets shard-1 overhead and falls back uniformly if any shard would be empty', async () => {
  const specs = ['a.spec.ts', 'b.spec.ts', 'c.spec.ts', 'd.spec.ts'];
  const weightsData = {
    defaultSeconds: 10,
    fixedShardSeconds: { '1': 33 },
    specs: { 'a.spec.ts': 30, 'b.spec.ts': 25, 'c.spec.ts': 20, 'd.spec.ts': 15 },
  };
  const { buckets, loads, fixedLoads } = partitionStableSpecs(specs, weightsData, 2);
  assert.deepEqual([...buckets[0], ...buckets[1]].sort(), specs);
  assert.deepEqual(fixedLoads, [33, 0]);
  assert.ok(loads[0] - fixedLoads[0] < loads[1], 'shard 1 should carry fewer spec-seconds to absorb fixed overhead');
  assert.ok(Math.abs(loads[0] - loads[1]) <= 15, `expected balanced total loads, got ${JSON.stringify(loads)}`);

  const liveWeights = JSON.parse(await fs.readFile(weightsPath, 'utf8'));
  const extremeWeights = {
    ...liveWeights,
    fixedShardSeconds: { '1': 5000 },
  };
  for (const shard of ['1/4', '2/4']) {
    const resolved = await resolveWeightedStableShardArgs(
      [`--shard=${shard}`],
      { PULSE_E2E_TIER: 'stable' },
      { weightsData: extremeWeights },
    );
    assert.equal(resolved.weighted, false, `expected uniform native fallback for shard ${shard}`);
    assert.deepEqual(resolved.args, [`--shard=${shard}`]);
  }
});

test('weights file has valid positive numbers and covers all live stable specs', async () => {
  const weights = JSON.parse(await fs.readFile(weightsPath, 'utf8'));
  assert.equal(typeof weights.defaultSeconds, 'number');
  assert.ok(weights.defaultSeconds > 0);
  if (weights.fixedShardSeconds !== undefined) {
    assert.equal(typeof weights.fixedShardSeconds, 'object');
    assert.ok(weights.fixedShardSeconds !== null && !Array.isArray(weights.fixedShardSeconds));
    for (const [shardKey, seconds] of Object.entries(weights.fixedShardSeconds)) {
      assert.match(shardKey, /^[1-9]\d*$/, `invalid fixedShardSeconds shard key: ${shardKey}`);
      assert.equal(typeof seconds, 'number', `non-numeric fixedShardSeconds for shard ${shardKey}`);
      assert.ok(Number.isFinite(seconds) && seconds > 0, `invalid fixedShardSeconds for shard ${shardKey}: ${seconds}`);
    }
  }
  const liveStable = new Set(
    await listStableSpecFiles({
      testsRoot,
      probationSpecs: PROBATION_SPECS,
      quarantinedSpecs: QUARANTINED_SPECS,
    }),
  );
  for (const [spec, seconds] of Object.entries(weights.specs)) {
    assert.equal(typeof seconds, 'number', `non-numeric weight for ${spec}`);
    assert.ok(Number.isFinite(seconds) && seconds > 0, `invalid weight for ${spec}: ${seconds}`);
    assert.equal(liveStable.has(spec), true, `stale or non-stable spec in weights file: ${spec}`);
  }
  if (weights.readOnlyParallel !== undefined) {
    const cfg = weights.readOnlyParallel;
    assert.equal(typeof cfg, 'object');
    assert.ok(cfg !== null && !Array.isArray(cfg));
    assert.ok(Number.isInteger(cfg.totalShards) && cfg.totalShards >= 2);
    const configuredShards = Array.isArray(cfg.shards) ? cfg.shards : [cfg.shard];
    assert.ok(configuredShards.length >= 1 && configuredShards.length < cfg.totalShards);
    assert.equal(new Set(configuredShards).size, configuredShards.length);
    for (const shard of configuredShards) {
      assert.ok(Number.isInteger(shard) && shard >= 1 && shard <= cfg.totalShards);
    }
    assert.ok(Number.isInteger(cfg.workers) && cfg.workers >= 2);
    assert.ok(Array.isArray(cfg.specs) && cfg.specs.length > 0);
    for (const spec of cfg.specs) {
      assert.equal(liveStable.has(spec), true, `readOnlyParallel spec is not a live stable spec: ${spec}`);
      assert.equal(spec in weights.specs, true, `readOnlyParallel spec missing from weights.specs: ${spec}`);
    }
  }
});

test('run-playwright.mjs applies weighted stable sharding end-to-end and passes untiered invocations through', async (t) => {
  const stubDir = await fs.mkdtemp(path.join(os.tmpdir(), 'pulse-weighted-shard-'));
  t.after(() => fs.rm(stubDir, { recursive: true, force: true }));

  const recordFile = path.join(stubDir, 'npx-args.json');
  const stubNpx = path.join(stubDir, 'npx');
  await fs.writeFile(
    stubNpx,
    `#!${process.execPath}
import fs from 'node:fs';
fs.writeFileSync(${JSON.stringify(recordFile)}, JSON.stringify(process.argv.slice(2)));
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

  const parallelRun = await execute(
    process.execPath,
    ['./scripts/run-playwright.mjs', '--shard=2/4'],
    { cwd: integrationRoot, env: { ...baseEnv, PULSE_E2E_TIER: 'stable' }, timeout: 10000 },
  );
  assert.match(parallelRun.stdout, /\[integration\] stable shard 2\/4: \d+ weighted specs, 2 workers \(est \d+\.\ds\)/);
  const parallelArgs = JSON.parse(await fs.readFile(recordFile, 'utf8'));
  assert.equal(parallelArgs[0], 'playwright');
  assert.equal(parallelArgs[1], 'test');
  assert.equal(parallelArgs[2], '--workers=2');
  assert.ok(parallelArgs.slice(3).every((arg) => /^tests\/.+\.spec\.ts$/.test(arg)));

  const stableRun = await execute(
    process.execPath,
    ['./scripts/run-playwright.mjs', '--shard=1/4'],
    { cwd: integrationRoot, env: { ...baseEnv, PULSE_E2E_TIER: 'stable' }, timeout: 10000 },
  );
  assert.match(stableRun.stdout, /\[integration\] stable shard 1\/4: \d+ weighted specs \(est \d+\.\ds\)/);
  const stableArgs = JSON.parse(await fs.readFile(recordFile, 'utf8'));
  assert.equal(stableArgs[0], 'playwright');
  assert.equal(stableArgs[1], 'test');
  assert.equal(stableArgs.includes('--shard=1/4'), false);
  assert.equal(stableArgs.some((arg) => arg.startsWith('--workers=')), false);
  assert.ok(stableArgs.slice(2).every((arg) => /^tests\/.+\.spec\.ts$/.test(arg)));

  await execute(
    process.execPath,
    ['./scripts/run-playwright.mjs', '--shard=2/4'],
    { cwd: integrationRoot, env: { ...baseEnv, PULSE_E2E_TIER: '' }, timeout: 10000 },
  );
  const untieredArgs = JSON.parse(await fs.readFile(recordFile, 'utf8'));
  assert.deepEqual(untieredArgs, ['playwright', 'test', '--shard=2/4']);
});
