import { createRoot, createSignal } from 'solid-js';
import { describe, expect, it, vi } from 'vitest';

import { buildProjectedOverrides } from '@/features/alerts/alertOverridesModel';
import type { RawOverrideConfig } from '@/types/alerts';
import type { Resource } from '@/types/resource';
import type { Override, ThresholdsTableProps } from '../../types';
import { useThresholdsAvailabilityMutations } from '../useThresholdsAvailabilityMutations';
import { useThresholdsDockerData } from '../useThresholdsDockerData';
import { useThresholdsHostData } from '../useThresholdsHostData';
import { useThresholdsOverrideMutations } from '../useThresholdsOverrideMutations';

const SHARED_ID = 'unified-box-1';

const unifiedAgentResource = (): Resource =>
  ({
    id: `agent:${SHARED_ID}`,
    name: 'unified-box',
    displayName: 'Unified Box',
    type: 'agent',
    status: 'online',
    platformType: 'agent',
    sourceType: 'agent',
    lastSeen: 1000,
    agent: { agentId: SHARED_ID, hostname: 'unified-box', platform: 'linux' },
    platformData: { agent: { agentId: SHARED_ID, platform: 'linux' } },
  }) as unknown as Resource;

const unifiedDockerHostResource = (): Resource =>
  ({
    id: `docker-host:${SHARED_ID}`,
    name: 'unified-box',
    displayName: 'Unified Box',
    type: 'docker-host',
    status: 'online',
    platformType: 'docker',
    sourceType: 'agent',
    lastSeen: 1000,
    docker: { hostSourceId: SHARED_ID, agentId: SHARED_ID, hostname: 'unified-box' },
    platformData: { docker: { hostSourceId: SHARED_ID, platform: 'linux' } },
  }) as unknown as Resource;

const projectFromRaw = (rawConfig: Record<string, RawOverrideConfig>): Override[] => {
  const agent = unifiedAgentResource();
  const dockerHost = unifiedDockerHostResource();
  return buildProjectedOverrides({
    rawConfig,
    nodeResources: [],
    pbsInstanceById: new Map(),
    vmResources: [],
    containerResources: [],
    storageResources: [],
    containerRuntimeResources: [dockerHost],
    agentResourceList: [agent],
    allResources: [agent, dockerHost],
    getChildren: () => [],
  });
};

const createHarness = (
  initialRaw: Record<string, RawOverrideConfig>,
  options: { hideVisibleMachineRow?: boolean; hideVisibleDockerRow?: boolean } = {},
) => {
  let disposeRoot = () => {};
  const result = createRoot((dispose) => {
    disposeRoot = dispose;
    const agent = unifiedAgentResource();
    const dockerHost = unifiedDockerHostResource();
    const [rawOverridesConfig, setRawOverridesConfig] =
      createSignal<Record<string, RawOverrideConfig>>(initialRaw);
    const [overrides, setOverrides] = createSignal<Override[]>(projectFromRaw(initialRaw));
    const setHasUnsavedChanges = vi.fn();

    const props = {
      agents: [agent],
      nodes: [],
      containerRuntimes: [dockerHost],
      allResources: [agent, dockerHost],
      overrides,
      setOverrides,
      rawOverridesConfig,
      setRawOverridesConfig,
      setHasUnsavedChanges,
      agentDefaults: { cpu: 80, memory: 85, disk: 90 },
      nodeDefaults: { cpu: 80, memory: 85, temperature: 80 },
      dockerDefaults: { cpu: 80, memory: 85, disk: 85 },
      guestDisableConnectivity: () => false,
      guestPoweredOffSeverity: () => 'warning' as const,
      dockerDisableConnectivity: () => false,
      dockerPoweredOffSeverity: () => 'warning' as const,
      backupDefaults: () => ({ enabled: false }),
      snapshotDefaults: () => ({ enabled: false }),
    } as unknown as ThresholdsTableProps;

    const hostData = useThresholdsHostData({
      props,
      editingId: () => null,
      searchTerm: () => '',
    });
    const dockerData = useThresholdsDockerData({
      props,
      editingId: () => null,
      searchTerm: () => '',
    });

    const resources = {
      nodesWithOverrides: hostData.nodesWithOverrides,
      agentsWithOverrides: options.hideVisibleMachineRow ? () => [] : hostData.agentsWithOverrides,
      agentDisksWithOverrides: hostData.agentDisksWithOverrides,
      dockerHostsWithOverrides: options.hideVisibleDockerRow
        ? () => []
        : dockerData.dockerHostsWithOverrides,
      guestsFlat: () => [],
      dockerContainersFlat: dockerData.dockerContainersFlat,
      pbsServersWithOverrides: () => [],
      pmgServersWithOverrides: () => [],
      storageWithOverrides: () => [],
    };

    const availability = useThresholdsAvailabilityMutations({ props, resources });
    const overrideMutations = useThresholdsOverrideMutations({
      props,
      resources,
      editingThresholds: () => ({}),
      editingNote: () => '',
      bulkEditIds: () => [],
      cancelEdit: () => {},
    });

    const reloadFromSavedRaw = () => {
      const persisted = JSON.parse(JSON.stringify(rawOverridesConfig())) as Record<
        string,
        RawOverrideConfig
      >;
      setRawOverridesConfig(persisted);
      setOverrides(projectFromRaw(persisted));
    };

    return {
      rawOverridesConfig,
      overrides,
      allMachineRows: hostData.agentsWithOverrides,
      allDockerRows: dockerData.dockerHostsWithOverrides,
      machineRow: () => hostData.agentsWithOverrides()[0]!,
      dockerRow: () => dockerData.dockerHostsWithOverrides()[0]!,
      toggleDisabled: availability.toggleDisabled,
      toggleNodeConnectivity: availability.toggleNodeConnectivity,
      removeOverride: overrideMutations.removeOverride,
      reloadFromSavedRaw,
    };
  });

  return { ...result, dispose: disposeRoot };
};

describe('shared host and Docker runtime alert override isolation (#7546)', () => {
  it('toggles Machine Offline Alerts independently of Docker Container Runtime and survives reload', () => {
    const h = createHarness({});
    try {
      h.toggleNodeConnectivity(h.machineRow().id);

      expect(h.rawOverridesConfig()).toEqual({
        [`agent:${SHARED_ID}`]: { disableConnectivity: true },
      });
      expect(h.machineRow().disableConnectivity).toBe(true);
      expect(h.dockerRow().disableConnectivity).toBe(false);

      h.reloadFromSavedRaw();

      expect(h.allMachineRows()).toHaveLength(1);
      expect(h.allDockerRows()).toHaveLength(1);
      expect(h.machineRow().disableConnectivity).toBe(true);
      expect(h.dockerRow().disableConnectivity).toBe(false);
    } finally {
      h.dispose();
    }
  });

  it('toggles Docker Container Runtime Offline Alerts independently of Machine Offline Alerts and survives reload', () => {
    const h = createHarness({});
    try {
      h.toggleNodeConnectivity(h.dockerRow().id);

      expect(h.rawOverridesConfig()).toEqual({
        [`docker:${SHARED_ID}`]: { disableConnectivity: true },
      });
      expect(h.dockerRow().disableConnectivity).toBe(true);
      expect(h.machineRow().disableConnectivity).toBe(false);
      expect(h.machineRow().disabled).toBe(false);

      h.reloadFromSavedRaw();

      expect(h.allMachineRows()).toHaveLength(1);
      expect(h.allDockerRows()).toHaveLength(1);
      expect(h.dockerRow().disableConnectivity).toBe(true);
      expect(h.machineRow().disableConnectivity).toBe(false);
      expect(h.machineRow().disabled).toBe(false);
    } finally {
      h.dispose();
    }
  });

  it('keeps Docker Offline Alerts enabled when Machine general Alerts is turned off', () => {
    const h = createHarness({});
    try {
      h.toggleDisabled(h.machineRow().id);

      expect(h.rawOverridesConfig()).toEqual({
        [`agent:${SHARED_ID}`]: { disabled: true },
      });
      expect(h.machineRow().disabled).toBe(true);
      expect(h.dockerRow().disableConnectivity).toBe(false);

      h.reloadFromSavedRaw();

      expect(h.machineRow().disabled).toBe(true);
      expect(h.dockerRow().disableConnectivity).toBe(false);
    } finally {
      h.dispose();
    }
  });

  it('reads legacy bare Disabled override as Machine-only and splits cleanly when Docker Offline Alerts changes', () => {
    const h = createHarness({
      [SHARED_ID]: { disabled: true, cpu: { trigger: 88, clear: 83 } },
    });
    try {
      expect(h.machineRow().disabled).toBe(true);
      expect(h.machineRow().thresholds).toEqual({ cpu: 88 });
      expect(h.dockerRow().disableConnectivity).toBe(false);
      expect(h.dockerRow().hasOverride).toBe(false);

      h.toggleNodeConnectivity(h.dockerRow().id);

      expect(h.rawOverridesConfig()).toEqual({
        [`agent:${SHARED_ID}`]: { disabled: true, cpu: { trigger: 88, clear: 83 } },
        [`docker:${SHARED_ID}`]: { disableConnectivity: true },
      });
      expect(h.machineRow().disabled).toBe(true);
      expect(h.machineRow().thresholds).toEqual({ cpu: 88 });
      expect(h.dockerRow().disableConnectivity).toBe(true);

      h.reloadFromSavedRaw();
      expect(h.machineRow().disabled).toBe(true);
      expect(h.dockerRow().disableConnectivity).toBe(true);
    } finally {
      h.dispose();
    }
  });

  it('preserves sibling legacy override even when the sibling row is filtered out of the visible list', () => {
    const h = createHarness(
      { [SHARED_ID]: { disabled: true, cpu: { trigger: 88, clear: 83 } } },
      { hideVisibleMachineRow: true },
    );
    try {
      h.toggleNodeConnectivity(h.dockerRow().id);

      expect(h.rawOverridesConfig()).toEqual({
        [`agent:${SHARED_ID}`]: { disabled: true, cpu: { trigger: 88, clear: 83 } },
        [`docker:${SHARED_ID}`]: { disableConnectivity: true },
      });
    } finally {
      h.dispose();
    }

    const h2 = createHarness(
      { [SHARED_ID]: { disableConnectivity: true, cpu: { trigger: 88, clear: 83 } } },
      { hideVisibleDockerRow: true },
    );
    try {
      h2.toggleNodeConnectivity(h2.machineRow().id);

      expect(h2.rawOverridesConfig()).toEqual({
        [`agent:${SHARED_ID}`]: { cpu: { trigger: 88, clear: 83 } },
        [`docker:${SHARED_ID}`]: { disableConnectivity: true },
      });
    } finally {
      h2.dispose();
    }
  });

  it('splits legacy bare DisableConnectivity override when re-enabling Docker without losing Machine settings', () => {
    const h = createHarness({
      [SHARED_ID]: { disableConnectivity: true, cpu: { trigger: 88, clear: 83 } },
    });
    try {
      expect(h.machineRow().disableConnectivity).toBe(true);
      expect(h.dockerRow().disableConnectivity).toBe(true);

      h.toggleNodeConnectivity(h.dockerRow().id);

      expect(h.rawOverridesConfig()).toEqual({
        [`agent:${SHARED_ID}`]: { disableConnectivity: true, cpu: { trigger: 88, clear: 83 } },
      });
      expect(h.machineRow().disableConnectivity).toBe(true);
      expect(h.machineRow().thresholds).toEqual({ cpu: 88 });
      expect(h.dockerRow().disableConnectivity).toBe(false);
    } finally {
      h.dispose();
    }
  });

  it('splits legacy bare DisableConnectivity override when re-enabling or resetting Machine without losing Docker setting', () => {
    const h = createHarness({
      [SHARED_ID]: { disableConnectivity: true },
    });
    try {
      h.toggleNodeConnectivity(h.machineRow().id);

      expect(h.rawOverridesConfig()).toEqual({
        [`docker:${SHARED_ID}`]: { disableConnectivity: true },
      });
      expect(h.machineRow().disableConnectivity).toBe(false);
      expect(h.dockerRow().disableConnectivity).toBe(true);
    } finally {
      h.dispose();
    }

    const h2 = createHarness({
      [SHARED_ID]: { disableConnectivity: true, cpu: { trigger: 88, clear: 83 } },
    });
    try {
      h2.removeOverride(h2.machineRow().id);

      expect(h2.rawOverridesConfig()).toEqual({
        [`docker:${SHARED_ID}`]: { disableConnectivity: true },
      });
      expect(h2.machineRow().disableConnectivity).toBe(false);
      expect(h2.dockerRow().disableConnectivity).toBe(true);
    } finally {
      h2.dispose();
    }
  });
});
