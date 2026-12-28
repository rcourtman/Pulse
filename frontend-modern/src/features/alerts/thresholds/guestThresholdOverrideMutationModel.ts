import type { RawOverrideConfig } from '@/types/alerts';
import type { Resource } from '@/types/resource';

import {
  dockerHostOverrideIdCandidates,
  dockerHostScopedOverrideId,
  hostScopedOverrideId,
} from '../alertOverridesModel';
import { getAlertResourceDisplayLabel } from '../helpers';
import { guestOverrideIdCandidates, guestOverrideStorageId } from '../guestOverrideIdentity';
import { hostOverrideIdCandidates, uniqueIds } from './thresholdsResourceModel';
import { upsertOverride } from './thresholdsOverrideMutationModel';
import type { Resource as TableResource } from './tableTypes';
import type { Override } from './types';

type OverrideIdentityResource = Pick<
  TableResource,
  'id' | 'type' | 'vmid' | 'node' | 'instance' | 'overrideIdCandidates' | 'overrideStorageId'
>;

const exactOverrideIdentity = (resource?: OverrideIdentityResource) => ({
  candidateIds:
    resource?.overrideIdCandidates && resource.overrideIdCandidates.length > 0
      ? resource.overrideIdCandidates
      : resource?.id
        ? [resource.id]
        : [],
  storageId: resource?.overrideStorageId || resource?.id || '',
});

export const getOverridePersistenceIdentity = (resource?: OverrideIdentityResource) => {
  if (!resource || resource.type !== 'guest') {
    return exactOverrideIdentity(resource);
  }

  const candidateIds = guestOverrideIdCandidates(resource);
  return {
    candidateIds: candidateIds.length > 0 ? candidateIds : [resource.id],
    storageId: guestOverrideStorageId(resource) || resource.id,
  };
};

export const findOverrideForResource = (
  overrides: Override[],
  resource?: OverrideIdentityResource,
): Override | undefined => {
  const { candidateIds } = getOverridePersistenceIdentity(resource);
  return overrides.find((override) => candidateIds.includes(override.id));
};

export const findRawOverrideConfigForResource = (
  rawOverridesConfig: Record<string, RawOverrideConfig>,
  resource?: OverrideIdentityResource,
): RawOverrideConfig | undefined => {
  const { candidateIds } = getOverridePersistenceIdentity(resource);
  return candidateIds
    .map((candidate) => rawOverridesConfig[candidate])
    .find((override): override is RawOverrideConfig => Boolean(override));
};

export const stripOverrideCandidates = (
  overrides: Override[],
  resource?: OverrideIdentityResource,
): Override[] => {
  const { candidateIds } = getOverridePersistenceIdentity(resource);
  if (candidateIds.length === 0) {
    return overrides;
  }
  return overrides.filter((override) => !candidateIds.includes(override.id));
};

export const stripRawOverrideCandidates = (
  rawOverridesConfig: Record<string, RawOverrideConfig>,
  resource?: OverrideIdentityResource,
): Record<string, RawOverrideConfig> => {
  const nextRawConfig = { ...rawOverridesConfig };
  const { candidateIds } = getOverridePersistenceIdentity(resource);
  candidateIds.forEach((candidate) => {
    delete nextRawConfig[candidate];
  });
  return nextRawConfig;
};

/**
 * Builds sibling Machine / Container Runtime identities from both the visible
 * rows and the unfiltered `props.agents` / `props.containerRuntimes` arrays so
 * active search or override filters cannot hide a shared sibling during a
 * legacy bare-key split (#7546).
 */
export const buildSharedHostDockerSiblings = (
  resource: TableResource,
  visibleSiblings: TableResource[],
  unfilteredProps?: { agents?: Resource[]; containerRuntimes?: Resource[] },
): TableResource[] => {
  if (resource.type !== 'agent' && resource.type !== 'dockerHost') {
    return [];
  }
  const seenStorageIds = new Set(
    visibleSiblings.map((entry) => getOverridePersistenceIdentity(entry).storageId),
  );
  const siblings = [...visibleSiblings];

  if (resource.type === 'dockerHost') {
    for (const agentResource of unfilteredProps?.agents ?? []) {
      const bareIds = hostOverrideIdCandidates(agentResource);
      const scopedIds = uniqueIds(...bareIds.map(hostScopedOverrideId));
      const rowId = bareIds[0] || agentResource.id;
      const storageId = scopedIds[0] || hostScopedOverrideId(rowId);
      if (!storageId || seenStorageIds.has(storageId)) continue;
      seenStorageIds.add(storageId);
      siblings.push({
        id: rowId,
        name: getAlertResourceDisplayLabel(agentResource),
        type: 'agent',
        resourceType: 'System',
        thresholds: {},
        overrideIdCandidates: uniqueIds(...scopedIds, ...bareIds),
        overrideStorageId: storageId,
      });
    }
  } else {
    for (const host of unfilteredProps?.containerRuntimes ?? []) {
      const bareIds = dockerHostOverrideIdCandidates(host);
      const scopedIds = uniqueIds(...bareIds.map(dockerHostScopedOverrideId));
      const storageId = scopedIds[0] || dockerHostScopedOverrideId(host.id);
      if (!storageId || seenStorageIds.has(storageId)) continue;
      seenStorageIds.add(storageId);
      siblings.push({
        id: storageId,
        name: getAlertResourceDisplayLabel(host),
        type: 'dockerHost',
        resourceType: 'Container Runtime',
        thresholds: {},
        overrideIdCandidates: uniqueIds(...scopedIds, ...bareIds),
        overrideStorageId: storageId,
      });
    }
  }

  return siblings;
};

/**
 * Splits any legacy bare-ID override shared between a Machine (`agent`) and a
 * Container Runtime (`dockerHost`) into their independent scoped keys
 * (`agent:<id>` and `docker:<id>`) before mutating either side (#7546).
 *
 * Machine keeps all machine fields (`disabled`, `disableConnectivity`,
 * thresholds, `note`, etc.); Container Runtime keeps only
 * `disableConnectivity` when it was enabled on the legacy bare entry.
 */
export const isolateSharedHostDockerLegacyOverrides = (
  overrides: Override[],
  rawOverridesConfig: Record<string, RawOverrideConfig>,
  resource: TableResource,
  siblingResources: TableResource[],
): { overrides: Override[]; rawOverridesConfig: Record<string, RawOverrideConfig> } => {
  if (resource.type !== 'agent' && resource.type !== 'dockerHost') {
    return { overrides, rawOverridesConfig };
  }
  const { candidateIds, storageId } = getOverridePersistenceIdentity(resource);
  const legacyCandidates = candidateIds.filter(
    (id) => id !== storageId && !id.startsWith('agent:') && !id.startsWith('docker:'),
  );
  if (legacyCandidates.length === 0) {
    return { overrides, rawOverridesConfig };
  }

  let nextOverrides = overrides;
  let nextRaw = rawOverridesConfig;
  let clonedRaw = false;

  const ensureAgentEntry = (
    agentRow: TableResource,
    agentStorageId: string,
    legacyRaw: RawOverrideConfig | undefined,
    legacyOverride: Override | undefined,
  ) => {
    if (!agentStorageId || nextRaw[agentStorageId]) return;
    if (legacyRaw && Object.keys(legacyRaw).length > 0) {
      nextRaw[agentStorageId] = { ...legacyRaw };
    }
    if (!nextOverrides.some((entry) => entry.id === agentStorageId)) {
      if (legacyOverride) {
        nextOverrides = upsertOverride(nextOverrides, {
          ...legacyOverride,
          id: agentStorageId,
          name: agentRow.name,
          type: 'agent',
          resourceType: agentRow.resourceType,
        });
      } else if (legacyRaw && Object.keys(legacyRaw).length > 0) {
        nextOverrides = upsertOverride(nextOverrides, {
          id: agentStorageId,
          name: agentRow.name,
          type: 'agent',
          resourceType: agentRow.resourceType,
          disabled: legacyRaw.disabled ?? false,
          disableConnectivity: legacyRaw.disableConnectivity ?? false,
          thresholds: {},
        });
      }
    }
  };

  const ensureDockerEntry = (
    dockerRow: TableResource,
    dockerStorageId: string,
    legacyRaw: RawOverrideConfig | undefined,
    legacyOverride: Override | undefined,
  ) => {
    if (
      !dockerStorageId ||
      nextRaw[dockerStorageId] ||
      !(legacyRaw?.disableConnectivity || legacyOverride?.disableConnectivity)
    ) {
      return;
    }
    nextRaw[dockerStorageId] = { disableConnectivity: true };
    if (!nextOverrides.some((entry) => entry.id === dockerStorageId)) {
      nextOverrides = upsertOverride(nextOverrides, {
        id: dockerStorageId,
        name: dockerRow.name,
        type: 'dockerHost',
        resourceType: dockerRow.resourceType,
        node: dockerRow.node,
        instance: dockerRow.instance,
        disabled: false,
        disableConnectivity: true,
        thresholds: {},
      });
    }
  };

  for (const legacyId of legacyCandidates) {
    const legacyRaw = nextRaw[legacyId];
    const legacyOverride = nextOverrides.find((entry) => entry.id === legacyId);
    if (!legacyRaw && !legacyOverride) continue;

    const sibling = siblingResources.find((entry) =>
      getOverridePersistenceIdentity(entry).candidateIds.includes(legacyId),
    );
    if (!sibling) continue;

    if (!clonedRaw) {
      nextRaw = { ...nextRaw };
      clonedRaw = true;
    }

    const siblingStorageId = getOverridePersistenceIdentity(sibling).storageId;
    if (resource.type === 'dockerHost') {
      ensureAgentEntry(sibling, siblingStorageId, legacyRaw, legacyOverride);
      ensureDockerEntry(resource, storageId, legacyRaw, legacyOverride);
    } else {
      ensureDockerEntry(sibling, siblingStorageId, legacyRaw, legacyOverride);
      ensureAgentEntry(resource, storageId, legacyRaw, legacyOverride);
    }

    delete nextRaw[legacyId];
    nextOverrides = nextOverrides.filter((entry) => entry.id !== legacyId);
  }

  return { overrides: nextOverrides, rawOverridesConfig: nextRaw };
};
