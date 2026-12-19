import fs from 'node:fs/promises';
import path from 'node:path';
import { fileURLToPath } from 'node:url';

import { hasDisqualifyingArg, parseShardArg } from './e2e-stable-shards.mjs';

const __dirname = path.dirname(fileURLToPath(import.meta.url));
const defaultIntegrationRoot = path.resolve(__dirname, '..');

const TRUTHY_VALUES = new Set(['1', 'true', 'yes', 'on']);

export const PROBATION_PROJECTS = [
  {
    name: 'chromium',
    includesSpec: (spec) => spec !== '04-mobile.spec.ts',
  },
  {
    name: 'mobile-chrome',
    includesSpec: (spec) => !spec.startsWith('journeys/') && spec !== '99-visual-crawl.spec.ts',
  },
  {
    name: 'mobile-safari',
    includesSpec: (spec) => !spec.startsWith('journeys/') && spec !== '99-visual-crawl.spec.ts',
  },
];

function isTruthy(value) {
  return TRUTHY_VALUES.has(String(value || '').trim().toLowerCase());
}

export async function listProbationSpecFiles({ testsRoot, probationSpecs, quarantinedSpecs }) {
  const probationSet = new Set(
    probationSpecs.map((entry) => String(entry).replace(/^\*\*\//, '')),
  );
  const quarantinedSet = new Set(
    quarantinedSpecs.map((entry) => String(entry).replace(/^\*\*\//, '')),
  );
  const specs = [];

  async function walk(directory, relativeDirectory = '') {
    const entries = await fs.readdir(directory, { withFileTypes: true });
    for (const entry of entries) {
      if (entry.isDirectory()) {
        await walk(path.join(directory, entry.name), `${relativeDirectory}${entry.name}/`);
      } else if (entry.name.endsWith('.spec.ts')) {
        const rel = `${relativeDirectory}${entry.name}`;
        if (probationSet.has(rel) && !quarantinedSet.has(rel)) {
          specs.push(rel);
        }
      }
    }
  }

  await walk(testsRoot);
  return specs.sort();
}

export async function listProbationProjectSpecs({ testsRoot, probationSpecs, quarantinedSpecs }) {
  const specs = await listProbationSpecFiles({ testsRoot, probationSpecs, quarantinedSpecs });
  const units = [];

  for (const project of PROBATION_PROJECTS) {
    for (const spec of specs) {
      if (!project.includesSpec(spec)) continue;
      units.push({
        project: project.name,
        spec,
        key: `${project.name}:${spec}`,
      });
    }
  }

  units.sort((a, b) => a.key.localeCompare(b.key));
  return units;
}

export function partitionProbationProjectSpecs(units, weightsData, totalShards) {
  const rawDefault = Number(weightsData?.defaultSeconds);
  const defaultSeconds = Number.isFinite(rawDefault) && rawDefault > 0 ? rawDefault : 10.0;
  const projectWeights =
    weightsData?.projectSpecs && typeof weightsData.projectSpecs === 'object'
      ? weightsData.projectSpecs
      : {};

  const weighted = units.map((unit) => {
    const raw = Number(projectWeights[unit.key]);
    const weight = Number.isFinite(raw) && raw > 0 ? raw : defaultSeconds;
    return { ...unit, weight };
  });

  weighted.sort((a, b) => (b.weight !== a.weight ? b.weight - a.weight : a.key.localeCompare(b.key)));

  const buckets = Array.from({ length: totalShards }, () => []);
  const loads = Array.from({ length: totalShards }, () => 0);
  let totalWeight = 0;
  let maxWeight = 0;

  for (const item of weighted) {
    totalWeight += item.weight;
    if (item.weight > maxWeight) maxWeight = item.weight;

    let bestIndex = 0;
    for (let i = 1; i < totalShards; i += 1) {
      if (
        loads[i] < loads[bestIndex] ||
        (loads[i] === loads[bestIndex] && buckets[i].length < buckets[bestIndex].length)
      ) {
        bestIndex = i;
      }
    }
    buckets[bestIndex].push({ project: item.project, spec: item.spec, key: item.key });
    loads[bestIndex] += item.weight;
  }

  for (const bucket of buckets) {
    bucket.sort((a, b) => a.key.localeCompare(b.key));
  }

  return { buckets, loads, totalWeight, maxWeight };
}

export function groupBucketByProject(bucket) {
  const grouped = {};
  for (const item of bucket) {
    if (!grouped[item.project]) {
      grouped[item.project] = [];
    }
    grouped[item.project].push(item.spec);
  }
  for (const specs of Object.values(grouped)) {
    specs.sort();
  }
  return grouped;
}

export async function resolveWeightedProbationShardArgs(args, env = process.env, options = {}) {
  const tier = String(env.PULSE_E2E_TIER || '').trim().toLowerCase();
  if (tier !== 'probation' || isTruthy(env.PULSE_E2E_DISABLE_WEIGHTED_SHARDS)) {
    return { weighted: false, args };
  }

  const shard = parseShardArg(args);
  if (!shard || hasDisqualifyingArg(shard.remainingArgs)) {
    return { weighted: false, args };
  }

  const integrationRoot = options.integrationRoot || defaultIntegrationRoot;
  const testsRoot = options.testsRoot || path.join(integrationRoot, 'tests');
  const weightsPath = options.weightsPath || path.join(integrationRoot, 'e2e-probation-seconds.json');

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

  const units = await listProbationProjectSpecs({ testsRoot, probationSpecs, quarantinedSpecs });
  if (units.length < shard.total) {
    return { weighted: false, args };
  }

  const { buckets, loads } = partitionProbationProjectSpecs(units, weightsData, shard.total);
  if (buckets.some((bucket) => bucket.length === 0)) {
    return { weighted: false, args };
  }

  const selected = buckets[shard.index - 1];
  const projectSpecs = groupBucketByProject(selected);

  return {
    weighted: true,
    args: shard.remainingArgs,
    envPatch: {
      PULSE_E2E_PROJECT_SPECS_JSON: JSON.stringify(projectSpecs),
    },
    projectSpecs,
    shardIndex: shard.index,
    totalShards: shard.total,
    unitCount: selected.length,
    projectCount: Object.keys(projectSpecs).length,
    estimatedSeconds: loads[shard.index - 1],
  };
}
