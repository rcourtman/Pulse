import { batch, type Accessor } from 'solid-js';

import {
  alertResourceSupportsMetric,
  alertResourceThresholdsEquivalent,
} from '@/components/Alerts/alertResourceTableModel';
import type { RawOverrideConfig } from '@/types/alerts';
import type {
  Override,
  OverrideType,
  ThresholdsTableProps,
} from '@/features/alerts/thresholds/types';
import type { Resource as TableResource } from '@/features/alerts/thresholds/tableTypes';
import {
  buildSharedHostDockerSiblings,
  findOverrideForResource,
  findRawOverrideConfigForResource,
  getOverridePersistenceIdentity,
  isolateSharedHostDockerLegacyOverrides,
  stripOverrideCandidates,
  stripRawOverrideCandidates,
} from '@/features/alerts/thresholds/guestThresholdOverrideMutationModel';
import {
  applyGuestBackupFreshnessUpdate,
  type GuestBackupFreshnessTarget,
} from '@/features/alerts/thresholds/guestBackupFreshnessModel';
import {
  upsertOverride,
  withThresholdEntries,
} from '@/features/alerts/thresholds/thresholdsOverrideMutationModel';

interface ThresholdsOverrideMutationResources {
  nodesWithOverrides: Accessor<TableResource[]>;
  agentsWithOverrides: Accessor<TableResource[]>;
  agentDisksWithOverrides: Accessor<TableResource[]>;
  agentSensorsWithOverrides?: Accessor<TableResource[]>;
  guestDisksWithOverrides?: Accessor<TableResource[]>;
  dockerHostsWithOverrides: Accessor<TableResource[]>;
  guestsFlat: Accessor<TableResource[]>;
  dockerContainersFlat: Accessor<TableResource[]>;
  pbsServersWithOverrides: Accessor<TableResource[]>;
  pmgServersWithOverrides: Accessor<TableResource[]>;
  storageWithOverrides: Accessor<TableResource[]>;
  kubernetesClustersWithOverrides?: Accessor<TableResource[]>;
  kubernetesNodesWithOverrides?: Accessor<TableResource[]>;
  kubernetesNamespacesWithOverrides?: Accessor<TableResource[]>;
  kubernetesDeploymentsWithOverrides?: Accessor<TableResource[]>;
  kubernetesPodsWithOverrides?: Accessor<TableResource[]>;
  trueNASSystemsWithOverrides?: Accessor<TableResource[]>;
  trueNASPoolsWithOverrides?: Accessor<TableResource[]>;
  trueNASDatasetsWithOverrides?: Accessor<TableResource[]>;
  trueNASDisksWithOverrides?: Accessor<TableResource[]>;
  vmwareHostsWithOverrides?: Accessor<TableResource[]>;
  vmwareVMsWithOverrides?: Accessor<TableResource[]>;
  vmwareDatastoresWithOverrides?: Accessor<TableResource[]>;
  vmwareNetworksWithOverrides?: Accessor<TableResource[]>;
}

interface ThresholdsOverrideMutationProps {
  props: ThresholdsTableProps;
  resources: ThresholdsOverrideMutationResources;
  editingThresholds: Accessor<Record<string, number | undefined>>;
  editingNote: Accessor<string>;
  bulkEditIds: Accessor<string[]>;
  cancelEdit: () => void;
}

export function useThresholdsOverrideMutations({
  props,
  resources,
  editingThresholds,
  editingNote,
  bulkEditIds,
  cancelEdit,
}: ThresholdsOverrideMutationProps) {
  const optionalResources = (accessor?: Accessor<TableResource[]>): TableResource[] =>
    accessor?.() ?? [];

  const proxmoxResources = () => [
    ...resources.nodesWithOverrides(),
    ...resources.agentsWithOverrides(),
    ...resources.agentDisksWithOverrides(),
    ...optionalResources(resources.agentSensorsWithOverrides),
    ...optionalResources(resources.guestDisksWithOverrides),
    ...resources.dockerHostsWithOverrides(),
    ...resources.pbsServersWithOverrides(),
    ...resources.pmgServersWithOverrides(),
    ...resources.storageWithOverrides(),
    ...optionalResources(resources.kubernetesClustersWithOverrides),
    ...optionalResources(resources.kubernetesNodesWithOverrides),
    ...optionalResources(resources.kubernetesNamespacesWithOverrides),
    ...optionalResources(resources.kubernetesDeploymentsWithOverrides),
    ...optionalResources(resources.kubernetesPodsWithOverrides),
    ...optionalResources(resources.trueNASSystemsWithOverrides),
    ...optionalResources(resources.trueNASPoolsWithOverrides),
    ...optionalResources(resources.trueNASDatasetsWithOverrides),
    ...optionalResources(resources.trueNASDisksWithOverrides),
    ...optionalResources(resources.vmwareHostsWithOverrides),
    ...optionalResources(resources.vmwareVMsWithOverrides),
    ...optionalResources(resources.vmwareDatastoresWithOverrides),
    ...optionalResources(resources.vmwareNetworksWithOverrides),
  ];

  const guestLikeResources = () => [...resources.guestsFlat(), ...resources.dockerContainersFlat()];

  const allThresholdResources = () => [...proxmoxResources(), ...guestLikeResources()];
  const findThresholdResource = (resourceId: string) =>
    allThresholdResources().find((entry) => entry.id === resourceId);

  // An edited value that equals the row's default stores nothing. Where the
  // defaults are presentation-only (machine sensors, which have no default),
  // any Off value equals the Off default; elsewhere an explicit Off stays an
  // override, so it survives a later change to the inherited default.
  const matchesDefault = (
    resource: TableResource,
    value: number | undefined,
    defaultValue: number | undefined,
  ) =>
    resource.presentationDefaults
      ? alertResourceThresholdsEquivalent(value, defaultValue)
      : value === defaultValue;

  const siblingsFor = (resource?: TableResource): TableResource[] =>
    resource
      ? buildSharedHostDockerSiblings(
          resource,
          resource.type === 'dockerHost'
            ? resources.agentsWithOverrides()
            : resource.type === 'agent'
              ? resources.dockerHostsWithOverrides()
              : [],
          props,
        )
      : [];

  const removeOverride = (resourceId: string) => {
    const resource = findThresholdResource(resourceId);
    const isolated = resource
      ? isolateSharedHostDockerLegacyOverrides(
          props.overrides(),
          props.rawOverridesConfig(),
          resource,
          siblingsFor(resource),
        )
      : { overrides: props.overrides(), rawOverridesConfig: props.rawOverridesConfig() };
    props.setOverrides(stripOverrideCandidates(isolated.overrides, resource));
    props.setRawOverridesConfig(stripRawOverrideCandidates(isolated.rawOverridesConfig, resource));
    props.setHasUnsavedChanges(true);
  };

  const saveEdit = (resourceId: string) => {
    const resource = findThresholdResource(resourceId);
    if (!resource) return;

    const isolated = isolateSharedHostDockerLegacyOverrides(
      props.overrides(),
      props.rawOverridesConfig(),
      resource,
      siblingsFor(resource),
    );

    const editedThresholdMap = editingThresholds();
    const trimmedNote = editingNote().trim();
    const noteForOverride = trimmedNote.length > 0 ? trimmedNote : undefined;

    const defaultThresholds = (resource.defaults ?? {}) as Record<string, number | undefined>;
    const overrideThresholds: Record<string, number> = {};

    Object.keys(editedThresholdMap).forEach((key) => {
      // Backup and snapshot are day-based config blocks managed by their
      // dedicated toggles. A numeric entry here would persist {trigger, clear}
      // into the block, which the backend reads as an all-zero disabled
      // config (#1126), so they must never pass through as thresholds.
      if (key === 'backup' || key === 'snapshot') return;
      const editedValue = editedThresholdMap[key];
      const defaultValue = defaultThresholds[key];
      if (editedValue !== undefined && !matchesDefault(resource, editedValue, defaultValue)) {
        overrideThresholds[key] = editedValue;
      }
    });

    const { storageId } = getOverridePersistenceIdentity(resource);
    const existingOverride = findOverrideForResource(isolated.overrides, resource);
    const hasStateOnlyOverride = Boolean(
      resource.disabled ||
      resource.disableConnectivity ||
      resource.poweredOffSeverity !== undefined ||
      noteForOverride !== undefined ||
      existingOverride?.backup ||
      existingOverride?.snapshot,
    );

    if (Object.keys(overrideThresholds).length === 0 && !hasStateOnlyOverride) {
      if (resource.hasOverride) {
        removeOverride(resourceId);
      }
      cancelEdit();
      return;
    }

    const override: Override = {
      id: storageId,
      name: resource.name,
      type: resource.type as OverrideType,
      resourceType: resource.resourceType,
      vmid: 'vmid' in resource ? resource.vmid : undefined,
      node: 'node' in resource ? resource.node : undefined,
      instance: 'instance' in resource ? resource.instance : undefined,
      disabled: resource.disabled,
      disableConnectivity: resource.disableConnectivity,
      poweredOffSeverity: resource.poweredOffSeverity,
      note: noteForOverride,
      backup: existingOverride?.backup,
      snapshot: existingOverride?.snapshot,
      thresholds: overrideThresholds,
    };

    props.setOverrides(
      upsertOverride(stripOverrideCandidates(isolated.overrides, resource), override),
    );

    const previousRaw = findRawOverrideConfigForResource(isolated.rawOverridesConfig, resource);
    let hysteresisThresholds: RawOverrideConfig = {};

    if (previousRaw) {
      if (previousRaw.disabled !== undefined) hysteresisThresholds.disabled = previousRaw.disabled;
      if (previousRaw.disableConnectivity !== undefined) {
        hysteresisThresholds.disableConnectivity = previousRaw.disableConnectivity;
      }
      if (previousRaw.poweredOffSeverity) {
        hysteresisThresholds.poweredOffSeverity = previousRaw.poweredOffSeverity;
      }
      if (previousRaw.backup) hysteresisThresholds.backup = previousRaw.backup;
      if (previousRaw.snapshot) hysteresisThresholds.snapshot = previousRaw.snapshot;
    }

    hysteresisThresholds = withThresholdEntries(hysteresisThresholds, overrideThresholds);

    if (resource.disabled) {
      hysteresisThresholds.disabled = true;
    } else {
      delete hysteresisThresholds.disabled;
    }

    if (resource.disableConnectivity) {
      hysteresisThresholds.disableConnectivity = true;
      delete hysteresisThresholds.poweredOffSeverity;
    } else {
      if (
        (resource.type === 'guest' || resource.type === 'dockerContainer') &&
        props.guestDisableConnectivity()
      ) {
        hysteresisThresholds.disableConnectivity = false;
      } else {
        delete hysteresisThresholds.disableConnectivity;
      }
      if (resource.poweredOffSeverity) {
        hysteresisThresholds.poweredOffSeverity = resource.poweredOffSeverity;
      } else {
        delete hysteresisThresholds.poweredOffSeverity;
      }
    }

    if (noteForOverride) {
      hysteresisThresholds.note = noteForOverride;
    } else {
      delete hysteresisThresholds.note;
    }

    const nextRawConfig = stripRawOverrideCandidates(isolated.rawOverridesConfig, resource);
    nextRawConfig[storageId] = hysteresisThresholds;

    props.setRawOverridesConfig(nextRawConfig);
    props.setHasUnsavedChanges(true);
    cancelEdit();
  };

  const handleSaveBulkEdit = (thresholds: Record<string, number | undefined>) => {
    let nextOverrides = [...props.overrides()];
    let nextRawConfig = { ...props.rawOverridesConfig() };

    for (const id of bulkEditIds()) {
      const resource = findThresholdResource(id);
      if (!resource) continue;

      const isolated = isolateSharedHostDockerLegacyOverrides(
        nextOverrides,
        nextRawConfig,
        resource,
        siblingsFor(resource),
      );
      nextOverrides = [...isolated.overrides];
      nextRawConfig = { ...isolated.rawOverridesConfig };

      const { candidateIds, storageId } = getOverridePersistenceIdentity(resource);
      const defaultThresholds = (resource.defaults ?? {}) as Record<string, number | undefined>;
      const existingOverride = nextOverrides.find((override) => candidateIds.includes(override.id));
      const previousRaw = candidateIds
        .map((candidate) => nextRawConfig[candidate])
        .find((entry): entry is RawOverrideConfig => Boolean(entry));
      const newThresholds: Record<string, number | undefined> = {
        ...(existingOverride?.thresholds ?? {}),
      };

      Object.keys(thresholds).forEach((key) => {
        // Same guard as saveEdit: backup/snapshot are config blocks, not
        // trigger/clear thresholds (#1126), and unsupported per-resource metrics
        // must not be written onto overrides.
        if (key === 'backup' || key === 'snapshot') return;
        if (!alertResourceSupportsMetric(resource.type, key)) return;
        if (thresholds[key] !== undefined) {
          const value = thresholds[key];
          if (matchesDefault(resource, value, defaultThresholds[key])) {
            delete newThresholds[key];
          } else {
            newThresholds[key] = value as number;
          }
        }
      });

      const hasStateOnlyOverride = Boolean(
        resource.disabled ||
        resource.disableConnectivity ||
        resource.poweredOffSeverity !== undefined ||
        existingOverride?.note !== undefined ||
        existingOverride?.backup ||
        existingOverride?.snapshot,
      );

      if (Object.keys(newThresholds).length === 0 && !hasStateOnlyOverride) {
        for (let index = nextOverrides.length - 1; index >= 0; index -= 1) {
          if (candidateIds.includes(nextOverrides[index]!.id)) {
            nextOverrides.splice(index, 1);
          }
        }
        candidateIds.forEach((candidate) => delete nextRawConfig[candidate]);
        continue;
      }

      const override: Override = {
        id: storageId,
        name: resource.name,
        type: resource.type as OverrideType,
        resourceType: resource.resourceType,
        vmid: 'vmid' in resource ? resource.vmid : undefined,
        node: 'node' in resource ? resource.node : undefined,
        instance: 'instance' in resource ? resource.instance : undefined,
        disabled: resource.disabled,
        disableConnectivity: resource.disableConnectivity,
        poweredOffSeverity: resource.poweredOffSeverity,
        note: existingOverride?.note,
        backup: existingOverride?.backup,
        snapshot: existingOverride?.snapshot,
        thresholds: newThresholds,
      };

      const existingIndex = nextOverrides.findIndex((entry) => candidateIds.includes(entry.id));
      if (existingIndex >= 0) {
        nextOverrides[existingIndex] = override;
      } else {
        nextOverrides.push(override);
      }

      let hysteresisThresholds: RawOverrideConfig = {};
      if (previousRaw) {
        if (previousRaw.disabled !== undefined)
          hysteresisThresholds.disabled = previousRaw.disabled;
        if (previousRaw.disableConnectivity !== undefined) {
          hysteresisThresholds.disableConnectivity = previousRaw.disableConnectivity;
        }
        if (previousRaw.poweredOffSeverity !== undefined) {
          hysteresisThresholds.poweredOffSeverity = previousRaw.poweredOffSeverity;
        }
        if (previousRaw.note !== undefined) hysteresisThresholds.note = previousRaw.note;
        if (previousRaw.backup !== undefined) hysteresisThresholds.backup = previousRaw.backup;
        if (previousRaw.snapshot !== undefined) {
          hysteresisThresholds.snapshot = previousRaw.snapshot;
        }
      }

      candidateIds.forEach((candidate) => delete nextRawConfig[candidate]);
      nextRawConfig[storageId] = withThresholdEntries(hysteresisThresholds, newThresholds);
    }

    batch(() => {
      props.setHasUnsavedChanges(true);
      props.setOverrides(nextOverrides);
      props.setRawOverridesConfig(nextRawConfig);
    });
  };

  const toggleGuestProtection = (
    field: 'backup' | 'snapshot',
    resourceId: string,
    forceState?: boolean,
  ) => {
    const resource = guestLikeResources().find((entry) => entry.id === resourceId);
    if (!resource || (resource.type !== 'guest' && resource.type !== 'dockerContainer')) return;

    const { storageId } = getOverridePersistenceIdentity(resource);
    const existingOverride = findOverrideForResource(props.overrides(), resource);
    const previousRaw = findRawOverrideConfigForResource(props.rawOverridesConfig(), resource);
    // Zero-valued thresholds inherit the global defaults at evaluation time,
    // so a toggle-created override stores only the enabled flag. Copying the
    // globals here would freeze their current values into the override and
    // silently detach the guest from later global edits (#1126).
    const defaultEnabled =
      field === 'backup' ? props.backupDefaults().enabled : props.snapshotDefaults().enabled;
    const baseConfig = existingOverride?.[field] ?? {
      enabled: defaultEnabled,
      warningDays: 0,
      criticalDays: 0,
    };
    const currentEnabled =
      field === 'backup' && 'inheritEnabled' in baseConfig && baseConfig.inheritEnabled
        ? defaultEnabled
        : baseConfig.enabled;
    const nextConfig = {
      ...baseConfig,
      enabled: forceState !== undefined ? forceState : !currentEnabled,
    };
    if (field === 'backup' && 'inheritEnabled' in nextConfig) {
      delete nextConfig.inheritEnabled;
    }

    const override: Override = {
      ...(existingOverride || {
        id: storageId,
        instance: 'instance' in resource ? resource.instance : undefined,
        name: resource.name,
        node: 'node' in resource ? resource.node : undefined,
        thresholds: {},
        type: resource.type as OverrideType,
        vmid: 'vmid' in resource ? resource.vmid : undefined,
      }),
      id: storageId,
      [field]: nextConfig,
    };

    props.setOverrides(
      upsertOverride(stripOverrideCandidates(props.overrides(), resource), override),
    );
    const nextRawConfig = stripRawOverrideCandidates(props.rawOverridesConfig(), resource);
    nextRawConfig[storageId] = {
      ...(previousRaw || {}),
      [field]: nextConfig,
    };
    props.setRawOverridesConfig(nextRawConfig);
    props.setHasUnsavedChanges(true);
  };

  const toggleBackup = (resourceId: string, forceState?: boolean) =>
    toggleGuestProtection('backup', resourceId, forceState);

  const toggleSnapshot = (resourceId: string, forceState?: boolean) =>
    toggleGuestProtection('snapshot', resourceId, forceState);

  const updateGuestBackupFreshness = (
    target: GuestBackupFreshnessTarget,
    freshHours: number | undefined,
    staleHours: number | undefined,
  ) => {
    const next = applyGuestBackupFreshnessUpdate({
      overrides: props.overrides(),
      rawOverridesConfig: props.rawOverridesConfig(),
      backupDefaults: props.backupDefaults(),
      target,
      freshHours,
      staleHours,
    });
    batch(() => {
      props.setOverrides(next.overrides);
      props.setRawOverridesConfig(next.rawOverridesConfig);
      props.setHasUnsavedChanges(true);
    });
  };

  return {
    handleSaveBulkEdit,
    removeOverride,
    saveEdit,
    toggleBackup,
    toggleSnapshot,
    updateGuestBackupFreshness,
  } as const;
}
