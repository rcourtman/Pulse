import { renderHook } from '@solidjs/testing-library';
import { createSignal } from 'solid-js';
import { describe, expect, it, vi } from 'vitest';

import { buildProjectedOverrides } from '@/features/alerts/alertOverridesModel';
import type { ThresholdsTableProps } from '@/features/alerts/thresholds/types';
import type { Resource as TableResource } from '@/features/alerts/thresholds/tableTypes';
import type { RawOverrideConfig } from '@/types/alerts';
import type { Resource } from '@/types/resource';

import { useThresholdsPlatformData } from '../useThresholdsPlatformData';
import { useThresholdsAvailabilityMutations } from '../useThresholdsAvailabilityMutations';

const buildTableProps = (overridesSignal: ReturnType<typeof createSignal<any[]>>) => {
  const [overrides, setOverrides] = overridesSignal;
  const [rawOverridesConfig, setRawOverridesConfig] = createSignal<Record<string, any>>({});
  const setHasUnsavedChanges = vi.fn();
  const removeAlerts = vi.fn();

  const props = {
    overrides,
    setOverrides,
    rawOverridesConfig,
    setRawOverridesConfig,
    guestDisableConnectivity: () => false,
    guestPoweredOffSeverity: () => 'warning' as const,
    dockerDisableConnectivity: () => false,
    dockerPoweredOffSeverity: () => 'warning' as const,
    setHasUnsavedChanges,
    removeAlerts,
  } as unknown as ThresholdsTableProps;

  return {
    props,
    rawOverridesConfig,
    setHasUnsavedChanges,
    removeAlerts,
  };
};

describe('useThresholdsAvailabilityMutations', () => {
  it('owns powered-off severity and disable-connectivity persistence for guest resources', () => {
    const overrideSignal = createSignal<any[]>([]);
    const { props, rawOverridesConfig, setHasUnsavedChanges, removeAlerts } =
      buildTableProps(overrideSignal);
    const guestResource: TableResource = {
      id: 'cluster-a:node-2:100',
      name: 'db-01',
      type: 'guest',
      resourceType: 'VM',
      vmid: 100,
      node: 'node-2',
      instance: 'cluster-a',
      thresholds: {},
    };

    const { result } = renderHook(() =>
      useThresholdsAvailabilityMutations({
        props,
        resources: {
          nodesWithOverrides: () => [],
          agentsWithOverrides: () => [],
          agentDisksWithOverrides: () => [],
          dockerHostsWithOverrides: () => [],
          guestsFlat: () => [guestResource],
          dockerContainersFlat: () => [],
          pbsServersWithOverrides: () => [],
          storageWithOverrides: () => [],
        },
      }),
    );

    result.setOfflineState('cluster-a:node-2:100', 'critical');

    expect(overrideSignal[0]()).toEqual([
      expect.objectContaining({
        id: 'guest:cluster-a:100',
        disableConnectivity: false,
        poweredOffSeverity: 'critical',
      }),
    ]);
    expect(rawOverridesConfig()).toEqual({
      'guest:cluster-a:100': {
        poweredOffSeverity: 'critical',
      },
    });
    expect(setHasUnsavedChanges).toHaveBeenCalledWith(true);
    expect(removeAlerts).not.toHaveBeenCalled();
  });

  it('turns offline alerts off and on for one Kubernetes cluster', () => {
    const overrideSignal = createSignal<any[]>([]);
    const { props, rawOverridesConfig } = buildTableProps(overrideSignal);
    const cluster = {
      id: 'k8s-cluster-1',
      name: 'prod',
      type: 'k8s-cluster',
      platformType: 'kubernetes',
      kubernetes: { clusterId: 'c1', clusterName: 'prod' },
    } as unknown as Resource;
    Object.assign(props, { allResources: [cluster], kubernetesDefaults: {} });

    const { result } = renderHook(() => {
      const { kubernetesClustersWithOverrides } = useThresholdsPlatformData({
        props,
        editingId: () => null,
        searchTerm: () => '',
      } as unknown as Parameters<typeof useThresholdsPlatformData>[0]);
      const mutations = useThresholdsAvailabilityMutations({
        props,
        resources: {
          nodesWithOverrides: () => [],
          agentsWithOverrides: () => [],
          agentDisksWithOverrides: () => [],
          dockerHostsWithOverrides: () => [],
          guestsFlat: () => [],
          dockerContainersFlat: () => [],
          pbsServersWithOverrides: () => [],
          storageWithOverrides: () => [],
          kubernetesClustersWithOverrides,
        },
      });
      return { ...mutations, row: () => kubernetesClustersWithOverrides()[0] };
    });
    const row = () => result.row();

    result.toggleNodeConnectivity(row().id);
    expect(rawOverridesConfig()).toEqual({ 'k8s-cluster-1': { disableConnectivity: true } });
    expect(row()).toMatchObject({ disableConnectivity: true, hasOverride: true });
    // The saved choice is read back after a reload.
    expect(
      buildProjectedOverrides({
        rawConfig: rawOverridesConfig(),
        allResources: [cluster],
        nodeResources: [],
        vmResources: [],
        containerResources: [],
        storageResources: [],
        agentResourceList: [],
        containerRuntimeResources: [],
        getChildren: () => [],
        pbsInstanceById: new Map(),
      } as unknown as Parameters<typeof buildProjectedOverrides>[0]),
    ).toEqual([expect.objectContaining({ id: 'k8s-cluster-1', disableConnectivity: true })]);

    result.toggleNodeConnectivity(row().id);
    expect(rawOverridesConfig()).toEqual({});
  });

  it('persists guest filesystem disables under the stable override identity', () => {
    const overrideSignal = createSignal<any[]>([]);
    const { props, rawOverridesConfig, removeAlerts } = buildTableProps(overrideSignal);
    const filesystemResource: TableResource = {
      id: 'cluster-a:node-2:100-disk-boot-dev-vda1',
      overrideIdCandidates: [
        'guest-disk:guest:cluster-a:100/disk:boot-dev-vda1',
        'guest-disk:cluster-a:node-2:100/disk:boot-dev-vda1',
      ],
      overrideStorageId: 'guest-disk:guest:cluster-a:100/disk:boot-dev-vda1',
      name: '/boot',
      type: 'guestDisk',
      resourceType: 'Guest Filesystem',
      thresholds: {},
    };

    const { result } = renderHook(() =>
      useThresholdsAvailabilityMutations({
        props,
        resources: {
          nodesWithOverrides: () => [],
          agentsWithOverrides: () => [],
          agentDisksWithOverrides: () => [],
          guestDisksWithOverrides: () => [filesystemResource],
          dockerHostsWithOverrides: () => [],
          guestsFlat: () => [],
          dockerContainersFlat: () => [],
          pbsServersWithOverrides: () => [],
          storageWithOverrides: () => [],
        },
      }),
    );

    result.toggleDisabled(filesystemResource.id, true);

    expect(overrideSignal[0]()).toEqual([
      expect.objectContaining({
        id: 'guest-disk:guest:cluster-a:100/disk:boot-dev-vda1',
        disabled: true,
        type: 'guestDisk',
      }),
    ]);
    expect(rawOverridesConfig()).toEqual({
      'guest-disk:guest:cluster-a:100/disk:boot-dev-vda1': {
        disabled: true,
      },
    });

    const removePredicate = removeAlerts.mock.calls[0]?.[0] as
      ((alert: { resourceId: string; type: string }) => boolean) | undefined;
    expect(removePredicate).toBeTypeOf('function');
    expect(
      removePredicate?.({
        resourceId: filesystemResource.id,
        type: 'disk',
      }),
    ).toBe(true);
  });

  // One guest whose saved override holds more than the switches can show.
  const setupGuest = (raw: RawOverrideConfig, defaultDisabled = false) => {
    const storageId = 'guest:cluster-a:100';
    const vm = {
      id: 'cluster-a:node-2:100',
      name: 'db-01',
      type: 'vm',
      platformId: 'cluster-a',
      proxmox: { vmid: 100, node: 'node-2', instance: 'cluster-a' },
    } as unknown as Resource;
    const project = (rawConfig: Record<string, RawOverrideConfig>) =>
      buildProjectedOverrides({
        rawConfig,
        nodeResources: [],
        vmResources: [vm],
        containerResources: [],
        storageResources: [],
        agentResourceList: [],
        containerRuntimeResources: [],
        getChildren: () => [],
        pbsInstanceById: new Map(),
      });
    const { props, rawOverridesConfig } = buildTableProps(
      createSignal<any[]>(project({ [storageId]: raw })),
    );
    props.setRawOverridesConfig({ [storageId]: raw });
    props.guestDisableConnectivity = () => defaultDisabled;
    const row = (): TableResource => {
      const override = props.overrides()[0];
      return {
        id: vm.id,
        name: vm.name,
        type: 'guest',
        resourceType: 'VM',
        vmid: 100,
        node: 'node-2',
        instance: 'cluster-a',
        disabled: override?.disabled,
        disableConnectivity: override?.disableConnectivity,
        thresholds: override?.thresholds ?? {},
      };
    };
    const { result } = renderHook(() =>
      useThresholdsAvailabilityMutations({
        props,
        resources: {
          nodesWithOverrides: () => [],
          agentsWithOverrides: () => [],
          agentDisksWithOverrides: () => [],
          dockerHostsWithOverrides: () => [],
          guestsFlat: () => [row()],
          dockerContainersFlat: () => [],
          pbsServersWithOverrides: () => [],
          storageWithOverrides: () => [],
        },
      }),
    );
    // What is saved must also be what the open editor shows.
    const saved = () => {
      const [shown] = props.overrides();
      const [reloaded] = project(rawOverridesConfig());
      expect(shown?.disabled || false).toBe(reloaded?.disabled || false);
      expect(shown?.disableConnectivity || false).toBe(reloaded?.disableConnectivity || false);
      expect(shown?.poweredOffSeverity).toBe(reloaded?.poweredOffSeverity);
      expect(shown?.note).toBe(reloaded?.note);
      expect(shown?.backup).toEqual(reloaded?.backup);
      return rawOverridesConfig()[storageId];
    };
    return { result, id: vm.id, saved };
  };

  const backup = {
    enabled: true,
    warningDays: 7,
    criticalDays: 14,
    excludeFromCoverage: true,
  } as unknown as RawOverrideConfig['backup'];

  it('keeps backup settings, offline choice and note when alerts go off and back on', () => {
    const stored: RawOverrideConfig = { backup, disableConnectivity: true, note: 'lab box' };
    const { result, id, saved } = setupGuest(stored);

    result.toggleDisabled(id, true);
    expect(saved()).toEqual({ ...stored, disabled: true });

    result.toggleDisabled(id, false);
    expect(saved()).toEqual(stored);
  });

  it('keeps everything else when the offline level is changed', () => {
    const stored: RawOverrideConfig = { backup, note: 'lab box' };
    const { result, id, saved } = setupGuest(stored);

    result.setOfflineState(id, 'critical');
    expect(saved()).toEqual({ ...stored, poweredOffSeverity: 'critical' });
    result.setOfflineState(id, 'warning');
    expect(saved()).toEqual(stored);
    result.setOfflineState(id, 'off');
    expect(saved()).toEqual({ ...stored, disableConnectivity: true });
    result.setOfflineState(id, 'warning');
    expect(saved()).toEqual({ ...stored, poweredOffSeverity: 'warning' });
  });

  it('keeps alerts off when offline alerts are switched back on', () => {
    const stored: RawOverrideConfig = { disabled: true, backup, note: 'lab box' };
    const { result, id, saved } = setupGuest({ ...stored, disableConnectivity: true });

    result.toggleNodeConnectivity(id, false);
    expect(saved()).toEqual(stored);
  });

  it('turns offline alerts on for one guest while the default is off', () => {
    const { result, id, saved } = setupGuest({ backup }, true);

    result.setOfflineState(id, 'warning');
    expect(saved()).toEqual({ backup, disableConnectivity: false, poweredOffSeverity: 'warning' });
    result.setOfflineState(id, 'off');
    expect(saved()).toEqual({ backup });
  });

  it('removes the override once nothing is left in it', () => {
    const { result, id, saved } = setupGuest({ disabled: true });

    result.toggleDisabled(id, false);
    expect(saved()).toBeUndefined();
  });
});
