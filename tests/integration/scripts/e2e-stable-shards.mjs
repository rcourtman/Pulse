import fs from 'node:fs/promises';
import path from 'node:path';
import { fileURLToPath } from 'node:url';

const __dirname = path.dirname(fileURLToPath(import.meta.url));
const defaultIntegrationRoot = path.resolve(__dirname, '..');

const TRUTHY_VALUES = new Set(['1', 'true', 'yes', 'on']);

const DISQUALIFYING_FLAGS = new Set([
  '--config',
  '-c',
  '--debug',
  '--grep',
  '-g',
  '--grep-invert',
  '--headed',
  '--last-failed',
  '--list',
  '--only-changed',
  '--project',
  '--test-list',
  '--ui',
]);

const VALUE_TAKING_PASSTHROUGH_FLAGS = new Set([
  '--global-timeout',
  '--max-failures',
  '--output',
  '--repeat-each',
  '--reporter',
  '--retries',
  '--timeout',
  '--trace',
  '--workers',
  '-j',
  '-x',
]);

function isTruthy(value) {
  return TRUTHY_VALUES.has(String(value || '').trim().toLowerCase());
}

export function parseShardArg(args) {
  let parsed = null;
  const remainingArgs = [];

  for (let i = 0; i < args.length; i += 1) {
    const arg = args[i];
    let rawSpec = null;

    if (arg === '--shard') {
      if (i + 1 >= args.length) return null;
      rawSpec = args[i + 1];
      i += 1;
    } else if (arg.startsWith('--shard=')) {
      rawSpec = arg.slice('--shard='.length);
    } else {
      remainingArgs.push(arg);
      continue;
    }

    if (parsed !== null) return null;
    const match = /^(\d+)\/(\d+)$/.exec(String(rawSpec).trim());
    if (!match) return null;
    const index = Number(match[1]);
    const total = Number(match[2]);
    if (!Number.isInteger(index) || !Number.isInteger(total) || total < 2 || index < 1 || index > total) {
      return null;
    }
    parsed = { index, total };
  }

  if (!parsed) return null;
  return { ...parsed, remainingArgs };
}

export function hasDisqualifyingArg(args) {
  for (let i = 0; i < args.length; i += 1) {
    const arg = args[i];
    if (arg === '--') return true;
    if (!arg.startsWith('-')) return true;

    const eqIdx = arg.indexOf('=');
    const flag = eqIdx === -1 ? arg : arg.slice(0, eqIdx);
    if (DISQUALIFYING_FLAGS.has(flag)) return true;

    if (eqIdx === -1 && VALUE_TAKING_PASSTHROUGH_FLAGS.has(flag)) {
      i += 1;
    }
  }
  return false;
}

export async function listStableSpecFiles({ testsRoot, probationSpecs, quarantinedSpecs }) {
  const excluded = new Set(
    [...probationSpecs, ...quarantinedSpecs].map((entry) => String(entry).replace(/^\*\*\//, '')),
  );
  const specs = [];

  async function walk(directory, relativeDirectory = '') {
    const entries = await fs.readdir(directory, { withFileTypes: true });
    for (const entry of entries) {
      if (entry.isDirectory()) {
        await walk(path.join(directory, entry.name), `${relativeDirectory}${entry.name}/`);
      } else if (entry.name.endsWith('.spec.ts')) {
        const rel = `${relativeDirectory}${entry.name}`;
        if (!excluded.has(rel)) {
          specs.push(rel);
        }
      }
    }
  }

  await walk(testsRoot);
  return specs.sort();
}

function hasExplicitWorkersArg(args) {
  for (let i = 0; i < args.length; i += 1) {
    const arg = args[i];
    if (arg === '--workers' || arg.startsWith('--workers=') || arg === '-j' || arg.startsWith('-j=')) {
      return true;
    }
  }
  return false;
}

function resolveReadOnlyParallelConfig(weightsData, specs, totalShards) {
  const cfg = weightsData?.readOnlyParallel;
  if (!cfg || typeof cfg !== 'object' || Array.isArray(cfg)) return null;

  const targetTotalShards = Number(cfg.totalShards);
  const workers = Number(cfg.workers);
  const specList = Array.isArray(cfg.specs) ? cfg.specs : [];
  const rawShards = Array.isArray(cfg.shards)
    ? cfg.shards
    : cfg.shard !== undefined
      ? [cfg.shard]
      : [];

  if (
    !Number.isInteger(targetTotalShards) ||
    targetTotalShards !== totalShards ||
    !Number.isInteger(workers) ||
    workers < 2 ||
    rawShards.length === 0 ||
    rawShards.length >= totalShards ||
    specList.length === 0
  ) {
    return null;
  }

  const shardIndices = [];
  const shardIndexSet = new Set();
  for (const rawShard of rawShards) {
    const shard = Number(rawShard);
    if (!Number.isInteger(shard) || shard < 1 || shard > totalShards || shardIndexSet.has(shard - 1)) {
      return null;
    }
    shardIndexSet.add(shard - 1);
    shardIndices.push(shard - 1);
  }
  shardIndices.sort((a, b) => a - b);

  const specSet = new Set(specs);
  const readOnlySet = new Set();
  for (const spec of specList) {
    if (typeof spec !== 'string' || !specSet.has(spec)) {
      return null;
    }
    readOnlySet.add(spec);
  }
  if (readOnlySet.size < shardIndices.length || readOnlySet.size >= specs.length) {
    return null;
  }
  return { shardIndices, shardIndexSet, workers, readOnlySet };
}

export function partitionStableSpecs(specs, weightsData, totalShards) {
  const rawDefault = Number(weightsData?.defaultSeconds);
  const defaultSeconds = Number.isFinite(rawDefault) && rawDefault > 0 ? rawDefault : 10.0;
  const specWeights = weightsData?.specs && typeof weightsData.specs === 'object' ? weightsData.specs : {};
  const rawFixed =
    weightsData?.fixedShardSeconds && typeof weightsData.fixedShardSeconds === 'object'
      ? weightsData.fixedShardSeconds
      : {};

  const weighted = specs.map((spec) => {
    const raw = Number(specWeights[spec]);
    const weight = Number.isFinite(raw) && raw > 0 ? raw : defaultSeconds;
    return { spec, weight };
  });

  weighted.sort((a, b) => (b.weight !== a.weight ? b.weight - a.weight : a.spec.localeCompare(b.spec)));

  const buckets = Array.from({ length: totalShards }, () => []);
  const shardWorkers = Array.from({ length: totalShards }, () => 1);
  const fixedLoads = Array.from({ length: totalShards }, (_, index) => {
    const raw = Number(rawFixed[String(index + 1)]);
    return Number.isFinite(raw) && raw > 0 ? raw : 0;
  });
  const loads = [...fixedLoads];
  let totalWeight = 0;
  let maxWeight = 0;

  const parallelCfg = resolveReadOnlyParallelConfig(weightsData, specs, totalShards);
  if (parallelCfg) {
    for (const shardIndex of parallelCfg.shardIndices) {
      shardWorkers[shardIndex] = parallelCfg.workers;
    }
  }

  for (const item of weighted) {
    if (parallelCfg && parallelCfg.readOnlySet.has(item.spec)) {
      const effectiveWeight = item.weight / parallelCfg.workers;
      totalWeight += effectiveWeight;
      if (effectiveWeight > maxWeight) maxWeight = effectiveWeight;
      let bestIndex = -1;
      for (const i of parallelCfg.shardIndices) {
        if (
          bestIndex === -1 ||
          loads[i] < loads[bestIndex] ||
          (loads[i] === loads[bestIndex] && buckets[i].length < buckets[bestIndex].length)
        ) {
          bestIndex = i;
        }
      }
      buckets[bestIndex].push(item.spec);
      loads[bestIndex] += effectiveWeight;
      continue;
    }

    totalWeight += item.weight;
    if (item.weight > maxWeight) maxWeight = item.weight;

    let bestIndex = -1;
    for (let i = 0; i < totalShards; i += 1) {
      if (parallelCfg && parallelCfg.shardIndexSet.has(i)) continue;
      if (
        bestIndex === -1 ||
        loads[i] < loads[bestIndex] ||
        (loads[i] === loads[bestIndex] && buckets[i].length < buckets[bestIndex].length)
      ) {
        bestIndex = i;
      }
    }
    buckets[bestIndex].push(item.spec);
    loads[bestIndex] += item.weight;
  }

  for (const bucket of buckets) {
    bucket.sort();
  }

  const totalLoad = loads.reduce((sum, value) => sum + value, 0);
  return { buckets, loads, fixedLoads, shardWorkers, totalWeight, totalLoad, maxWeight };
}

export async function resolveWeightedStableShardArgs(args, env = process.env, options = {}) {
  const tier = String(env.PULSE_E2E_TIER || '').trim().toLowerCase();
  if (tier !== 'stable' || isTruthy(env.PULSE_E2E_DISABLE_WEIGHTED_SHARDS)) {
    return { weighted: false, args };
  }

  const shard = parseShardArg(args);
  if (!shard || hasDisqualifyingArg(shard.remainingArgs)) {
    return { weighted: false, args };
  }

  const integrationRoot = options.integrationRoot || defaultIntegrationRoot;
  const testsRoot = options.testsRoot || path.join(integrationRoot, 'tests');
  const weightsPath = options.weightsPath || path.join(integrationRoot, 'e2e-stable-seconds.json');

  let probationSpecs = options.probationSpecs;
  let quarantinedSpecs = options.quarantinedSpecs;
  if (!probationSpecs || !quarantinedSpecs) {
    const tiering = await import(new URL('../e2e-tiering.mjs', import.meta.url));
    probationSpecs = tiering.PROBATION_SPECS;
    quarantinedSpecs = tiering.QUARANTINED_SPECS;
  }

  let weightsData = options.weightsData;
  if (!weightsData) {
    weightsData = JSON.parse(await fs.readFile(weightsPath, 'utf8'));
  }

  const specs = await listStableSpecFiles({ testsRoot, probationSpecs, quarantinedSpecs });
  if (specs.length < shard.total) {
    return { weighted: false, args };
  }

  const { buckets, loads, fixedLoads, shardWorkers, totalWeight, totalLoad, maxWeight } = partitionStableSpecs(
    specs,
    weightsData,
    shard.total,
  );

  // If a single spec outweighs an ideal shard (for example, 8-shard main runs
  // where Playwright's native sharding splits one multi-project spec across
  // shards) or a fixed shard offset would leave any shard empty or dominate
  // the entire suite, fall back uniformly to native --shard=i/N so we never
  // worsen peak load or drop specs.
  if (
    maxWeight > totalLoad / shard.total ||
    Math.max(...fixedLoads) >= totalWeight ||
    buckets.some((bucket) => bucket.length === 0)
  ) {
    return { weighted: false, args };
  }

  const selected = buckets[shard.index - 1];
  const configuredWorkers = shardWorkers[shard.index - 1];
  const applyWorkers = configuredWorkers > 1 && !hasExplicitWorkersArg(shard.remainingArgs);
  const workerArgs = applyWorkers ? [`--workers=${configuredWorkers}`] : [];

  return {
    weighted: true,
    args: [...shard.remainingArgs, ...workerArgs, ...selected.map((spec) => `tests/${spec}`)],
    shardIndex: shard.index,
    totalShards: shard.total,
    specCount: selected.length,
    workers: applyWorkers ? configuredWorkers : 1,
    estimatedSeconds: loads[shard.index - 1],
    fixedSeconds: fixedLoads[shard.index - 1],
  };
}
