import { renderHook } from '@solidjs/testing-library';
import { createSignal } from 'solid-js';
import { describe, expect, it, vi } from 'vitest';

import type { ThresholdsTableProps } from '@/features/alerts/thresholds/types';
import type { Resource as TableResource } from '@/features/alerts/thresholds/tableTypes';

import { useThresholdsAvailabilityMutations } from '../useThresholdsAvailabilityMutations';
import { useThresholdsOverrideMutations } from '../useThresholdsOverrideMutations';

const buildTableProps = (overridesSignal: ReturnType<typeof createSignal<any[]>>) => {
  const [overrides, setOverrides] = overridesSignal;
  const [rawOverridesConfig, setRawOverridesConfig] = createSignal<Record<string, any>>({});
  const [backupDefaults] = createSignal({
    enabled: false,
    warningDays: 7,
    criticalDays: 14,
  });
  const [snapshotDefaults] = createSignal({
    enabled: false,
    warningDays: 30,
    criticalDays: 45,
    warningSizeGiB: 0,
    criticalSizeGiB: 0,
  });
  const setHasUnsavedChanges = vi.fn();
  const removeAlerts = vi.fn();

  const props = {
    overrides,
    setOverrides,
    rawOverridesConfig,
    setRawOverridesConfig,
    backupDefaults,
    snapshotDefaults,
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

describe('useThresholdsOverrideMutations', () => {
  it.each(['single', 'bulk'])(
    'keeps linked Offline inheritance separate from a %s edit',
    (mode) => {
      const { props, rawOverridesConfig } = buildTableProps(createSignal<any[]>([]));
      const node = { disableConnectivity: true };
      const key = 'agent:box';
      props.setRawOverridesConfig({ node });
      const empty = () => [];
      const resources = {
        nodesWithOverrides: empty,
        agentDisksWithOverrides: empty,
        dockerHostsWithOverrides: empty,
        guestsFlat: empty,
        dockerContainersFlat: empty,
        pbsServersWithOverrides: empty,
        pmgServersWithOverrides: empty,
        storageWithOverrides: empty,
        agentsWithOverrides: () => [
          {
            id: 'box',
            name: 'box',
            type: 'agent',
            linkedMachine: true,
            linkedNodeOfflineDisabled: true,
            hasOverride: Boolean(props.overrides().length),
            overrideStorageId: key,
            overrideIdCandidates: [key],
          },
        ],
      };
      let draft = {};
      const { result } = renderHook(() => ({
        ...useThresholdsAvailabilityMutations({ props, resources }),
        ...useThresholdsOverrideMutations({
          props,
          resources,
          editingThresholds: () => draft,
          editingNote: () => '',
          bulkEditIds: () => ['box'],
          cancelEdit: vi.fn(),
        }),
      }));
      const save = () =>
        mode === 'single' ? result.saveEdit('box') : result.handleSaveBulkEdit(draft);
      result.toggleNodeConnectivity('box');
      expect(rawOverridesConfig()).toEqual({ node, [key]: { disableConnectivity: false } });
      props.setRawOverridesConfig({ node, [key]: {} });
      save();
      expect(rawOverridesConfig()).toEqual({ node, [key]: {} });
      result.removeOverride('box');
      expect(rawOverridesConfig()).toEqual({ node });
      draft = { cpu: 92 };
      save();
      expect(rawOverridesConfig()).toEqual({ node, [key]: { cpu: { trigger: 92, clear: 87 } } });
      result.removeOverride('box');
      expect(rawOverridesConfig()).toEqual({ node });
    },
  );

  it('stores a Machine default above a linked limit without pinning the sibling metric', () => {
    const { props, rawOverridesConfig } = buildTableProps(createSignal<any[]>([]));
    const node = { memory: { trigger: 75, clear: 69 }, cpu: { trigger: 82, clear: 77 } };
    const original = { cpu: { trigger: 82, clear: 73 } };
    props.setRawOverridesConfig({ node, 'agent:machine': original });
    const machine: TableResource = {
      id: 'machine',
      name: 'machine',
      type: 'agent',
      linkedMachine: true,
      hasOverride: true,
      defaults: { cpu: 82, memory: 75 },
      thresholds: { cpu: 82 },
      overrideIdCandidates: ['agent:machine'],
      overrideStorageId: 'agent:machine',
    };
    const empty = () => [];
    const { result } = renderHook(() =>
      useThresholdsOverrideMutations({
        props,
        resources: {
          nodesWithOverrides: empty,
          agentsWithOverrides: () => [machine],
          agentDisksWithOverrides: empty,
          dockerHostsWithOverrides: empty,
          guestsFlat: empty,
          dockerContainersFlat: empty,
          pbsServersWithOverrides: empty,
          pmgServersWithOverrides: empty,
          storageWithOverrides: empty,
        },
        editingThresholds: () => ({ cpu: 82, memory: 96 }),
        editingNote: () => '',
        bulkEditIds: () => ['machine'],
        cancelEdit: vi.fn(),
      }),
    );
    result.saveEdit('machine');
    expect(rawOverridesConfig()).toEqual({
      node,
      'agent:machine': { ...original, memory: { trigger: 96, clear: 91 } },
    });
    result.handleSaveBulkEdit({ memory: 75 });
    expect(rawOverridesConfig()).toEqual({ node, 'agent:machine': original });
    result.removeOverride('machine');
    expect(rawOverridesConfig()).toEqual({ node });
  });

  it('owns threshold override save persistence outside the table-state shell', () => {
    const overrideSignal = createSignal<any[]>([]);
    const { props, rawOverridesConfig, setHasUnsavedChanges } = buildTableProps(overrideSignal);
    const [editingThresholds] = createSignal<Record<string, number | undefined>>({ cpu: 95 });
    const [editingNote] = createSignal('Investigate host pressure');
    const [bulkEditIds] = createSignal<string[]>([]);
    const cancelEdit = vi.fn();
    const guestResource: TableResource = {
      id: 'cluster-a:node-2:100',
      name: 'db-01',
      type: 'guest',
      resourceType: 'VM',
      vmid: 100,
      node: 'node-2',
      instance: 'cluster-a',
      defaults: { cpu: 80 },
      thresholds: { cpu: 80 },
    };

    const { result } = renderHook(() =>
      useThresholdsOverrideMutations({
        props,
        resources: {
          nodesWithOverrides: () => [],
          agentsWithOverrides: () => [],
          agentDisksWithOverrides: () => [],
          dockerHostsWithOverrides: () => [],
          guestsFlat: () => [guestResource],
          dockerContainersFlat: () => [],
          pbsServersWithOverrides: () => [],
          pmgServersWithOverrides: () => [],
          storageWithOverrides: () => [],
        },
        editingThresholds,
        editingNote,
        bulkEditIds,
        cancelEdit,
      }),
    );

    result.saveEdit('cluster-a:node-2:100');

    expect(overrideSignal[0]()).toEqual([
      expect.objectContaining({
        id: 'guest:cluster-a:100',
        type: 'guest',
        note: 'Investigate host pressure',
        thresholds: { cpu: 95 },
      }),
    ]);
    expect(rawOverridesConfig()).toEqual({
      'guest:cluster-a:100': {
        cpu: {
          clear: 90,
          trigger: 95,
        },
        note: 'Investigate host pressure',
      },
    });
    expect(setHasUnsavedChanges).toHaveBeenCalledWith(true);
    expect(cancelEdit).toHaveBeenCalledTimes(1);
  });

  it('saves a machine sensor limit and drops the override when it is switched Off', () => {
    const overrideSignal = createSignal<any[]>([]);
    const { props, rawOverridesConfig } = buildTableProps(overrideSignal);
    const [editingThresholds, setEditingThresholds] = createSignal<
      Record<string, number | undefined>
    >({ temperature: 45 });
    const [editingNote] = createSignal('');
    const [bulkEditIds] = createSignal<string[]>([]);
    const cancelEdit = vi.fn();
    const sensorId = 'agent:host-1/sensor:6170706c65736d632d6973612d303330302f74656d7031';
    const [sensorRow, setSensorRow] = createSignal<TableResource>({
      id: sensorId,
      name: 'TB0T',
      type: 'agentSensor',
      resourceType: 'Machine Sensor',
      node: 'macbook-pve',
      instance: 'applesmc-isa-0300',
      defaults: { temperature: 0 },
      presentationDefaults: true,
      thresholds: {},
    });

    const { result } = renderHook(() =>
      useThresholdsOverrideMutations({
        props,
        resources: {
          nodesWithOverrides: () => [],
          agentsWithOverrides: () => [],
          agentDisksWithOverrides: () => [],
          agentSensorsWithOverrides: () => [sensorRow()],
          dockerHostsWithOverrides: () => [],
          guestsFlat: () => [],
          dockerContainersFlat: () => [],
          pbsServersWithOverrides: () => [],
          pmgServersWithOverrides: () => [],
          storageWithOverrides: () => [],
        },
        editingThresholds,
        editingNote,
        bulkEditIds,
        cancelEdit,
      }),
    );

    result.saveEdit(sensorId);

    expect(overrideSignal[0]()).toEqual([
      expect.objectContaining({
        id: sensorId,
        type: 'agentSensor',
        thresholds: { temperature: 45 },
      }),
    ]);
    expect(rawOverridesConfig()).toEqual({
      [sensorId]: { temperature: { trigger: 45, clear: 40 } },
    });

    setSensorRow((row) => ({ ...row, hasOverride: true, thresholds: { temperature: 45 } }));
    setEditingThresholds({ temperature: -1 });
    result.saveEdit(sensorId);

    expect(overrideSignal[0]()).toEqual([]);
    expect(rawOverridesConfig()).toEqual({});
  });

  it('keeps an explicit Off over an Off inherited default on ordinary rows', () => {
    const overrideSignal = createSignal<any[]>([]);
    const { props, rawOverridesConfig } = buildTableProps(overrideSignal);
    const [editingThresholds] = createSignal<Record<string, number | undefined>>({ cpu: -1 });
    const [editingNote] = createSignal('');
    const [bulkEditIds] = createSignal<string[]>([]);
    const machine: TableResource = {
      id: 'host-1',
      name: 'pve',
      type: 'agent',
      resourceType: 'System',
      defaults: { cpu: 0 },
      thresholds: {},
    };

    const { result } = renderHook(() =>
      useThresholdsOverrideMutations({
        props,
        resources: {
          nodesWithOverrides: () => [],
          agentsWithOverrides: () => [machine],
          agentDisksWithOverrides: () => [],
          dockerHostsWithOverrides: () => [],
          guestsFlat: () => [],
          dockerContainersFlat: () => [],
          pbsServersWithOverrides: () => [],
          pmgServersWithOverrides: () => [],
          storageWithOverrides: () => [],
        },
        editingThresholds,
        editingNote,
        bulkEditIds,
        cancelEdit: vi.fn(),
      }),
    );

    result.saveEdit('host-1');

    // The default may be switched back on later; the machine's Off must stay.
    expect(overrideSignal[0]()).toEqual([
      expect.objectContaining({ id: 'host-1', thresholds: { cpu: -1 } }),
    ]);
    expect(Object.keys(rawOverridesConfig())).toEqual(['host-1']);
  });

  it('bulk-saves guest filesystem thresholds under the stable override identity', () => {
    const overrideSignal = createSignal<any[]>([]);
    const { props, rawOverridesConfig } = buildTableProps(overrideSignal);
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
      defaults: { disk: 85 },
      thresholds: {},
    };

    const { result } = renderHook(() =>
      useThresholdsOverrideMutations({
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
          pmgServersWithOverrides: () => [],
          storageWithOverrides: () => [],
        },
        editingThresholds: () => ({}),
        editingNote: () => '',
        bulkEditIds: () => [filesystemResource.id],
        cancelEdit: vi.fn(),
      }),
    );

    result.handleSaveBulkEdit({ disk: 99 });

    expect(overrideSignal[0]()).toEqual([
      expect.objectContaining({
        id: 'guest-disk:guest:cluster-a:100/disk:boot-dev-vda1',
        thresholds: { disk: 99 },
        type: 'guestDisk',
      }),
    ]);
    expect(rawOverridesConfig()).toEqual({
      'guest-disk:guest:cluster-a:100/disk:boot-dev-vda1': {
        disk: {
          clear: 94,
          trigger: 99,
        },
      },
    });
  });

  it('saveEdit never persists staged backup/snapshot numbers as trigger/clear blocks', () => {
    const overrideSignal = createSignal<any[]>([]);
    const { props, rawOverridesConfig } = buildTableProps(overrideSignal);
    // The card layout used to stage backup/snapshot as numeric metrics; a
    // {trigger, clear} block under those keys reads back as an all-zero
    // disabled config on the backend (#1126).
    const [editingThresholds] = createSignal<Record<string, number | undefined>>({
      cpu: 95,
      backup: 11,
      snapshot: 12,
    });
    const guestResource: TableResource = {
      id: 'cluster-a:node-2:100',
      name: 'db-01',
      type: 'guest',
      resourceType: 'VM',
      vmid: 100,
      node: 'node-2',
      instance: 'cluster-a',
      defaults: { cpu: 80 },
      thresholds: { cpu: 80 },
    };

    const { result } = renderHook(() =>
      useThresholdsOverrideMutations({
        props,
        resources: {
          nodesWithOverrides: () => [],
          agentsWithOverrides: () => [],
          agentDisksWithOverrides: () => [],
          dockerHostsWithOverrides: () => [],
          guestsFlat: () => [guestResource],
          dockerContainersFlat: () => [],
          pbsServersWithOverrides: () => [],
          pmgServersWithOverrides: () => [],
          storageWithOverrides: () => [],
        },
        editingThresholds,
        editingNote: () => '',
        bulkEditIds: () => [],
        cancelEdit: vi.fn(),
      }),
    );

    result.saveEdit('cluster-a:node-2:100');

    expect(overrideSignal[0]()).toEqual([
      expect.objectContaining({
        id: 'guest:cluster-a:100',
        thresholds: { cpu: 95 },
      }),
    ]);
    expect(rawOverridesConfig()).toEqual({
      'guest:cluster-a:100': {
        cpu: {
          clear: 90,
          trigger: 95,
        },
      },
    });
  });

  it('handleSaveBulkEdit ignores backup/snapshot keys in the staged thresholds', () => {
    const overrideSignal = createSignal<any[]>([]);
    const { props, rawOverridesConfig } = buildTableProps(overrideSignal);
    const guestResource: TableResource = {
      id: 'cluster-a:node-2:100',
      name: 'db-01',
      type: 'guest',
      resourceType: 'VM',
      vmid: 100,
      node: 'node-2',
      instance: 'cluster-a',
      defaults: { cpu: 80 },
      thresholds: {},
    };

    const { result } = renderHook(() =>
      useThresholdsOverrideMutations({
        props,
        resources: {
          nodesWithOverrides: () => [],
          agentsWithOverrides: () => [],
          agentDisksWithOverrides: () => [],
          dockerHostsWithOverrides: () => [],
          guestsFlat: () => [],
          dockerContainersFlat: () => [],
          pbsServersWithOverrides: () => [],
          pmgServersWithOverrides: () => [],
          storageWithOverrides: () => [guestResource],
        },
        editingThresholds: () => ({}),
        editingNote: () => '',
        bulkEditIds: () => [guestResource.id],
        cancelEdit: vi.fn(),
      }),
    );

    result.handleSaveBulkEdit({ cpu: 90, backup: 11, snapshot: 12 });

    expect(rawOverridesConfig()).toEqual({
      'guest:cluster-a:100': {
        cpu: {
          clear: 85,
          trigger: 90,
        },
      },
    });
  });

  it('toggleBackup writes a sparse enabled-only override instead of freezing the globals', () => {
    const overrideSignal = createSignal<any[]>([]);
    const { props, rawOverridesConfig } = buildTableProps(overrideSignal);
    const guestResource: TableResource = {
      id: 'cluster-a:node-2:100',
      name: 'db-01',
      type: 'guest',
      resourceType: 'VM',
      vmid: 100,
      node: 'node-2',
      instance: 'cluster-a',
      defaults: { cpu: 80 },
      thresholds: { cpu: 80 },
    };

    const { result } = renderHook(() =>
      useThresholdsOverrideMutations({
        props,
        resources: {
          nodesWithOverrides: () => [],
          agentsWithOverrides: () => [],
          agentDisksWithOverrides: () => [],
          dockerHostsWithOverrides: () => [],
          guestsFlat: () => [guestResource],
          dockerContainersFlat: () => [],
          pbsServersWithOverrides: () => [],
          pmgServersWithOverrides: () => [],
          storageWithOverrides: () => [],
        },
        editingThresholds: () => ({}),
        editingNote: () => '',
        bulkEditIds: () => [],
        cancelEdit: vi.fn(),
      }),
    );

    result.toggleBackup(guestResource.id, true);

    // Zero-valued thresholds inherit the globals at evaluation time. A copy of
    // the global 7/14 here would freeze those values into the override (#1126).
    const rawEntries = Object.values(rawOverridesConfig());
    expect(rawEntries).toHaveLength(1);
    expect(rawEntries[0].backup).toEqual({
      enabled: true,
      warningDays: 0,
      criticalDays: 0,
    });
  });

  it('toggleBackup clears inheritEnabled on display overrides and flips from the effective global state', () => {
    const overrideSignal = createSignal<any[]>([
      {
        id: 'guest:cluster-a:100',
        name: 'db-01',
        type: 'guest',
        thresholds: {},
        backup: {
          inheritEnabled: true,
          enabled: true,
          warningDays: 0,
          criticalDays: 0,
          freshHours: 192,
          excludeFromCoverage: true,
        },
      },
    ]);
    const { props, rawOverridesConfig } = buildTableProps(overrideSignal);
    // Global backup alerts are OFF even though the display override still carries stale enabled=true.
    const propsWithGlobalOff = {
      ...props,
      backupDefaults: () => ({ enabled: false, warningDays: 7, criticalDays: 14 }),
    };
    const guestResource: TableResource = {
      id: 'cluster-a:node-2:100',
      name: 'db-01',
      type: 'guest',
      resourceType: 'VM',
      vmid: 100,
      node: 'node-2',
      instance: 'cluster-a',
      defaults: { cpu: 80 },
      thresholds: { cpu: 80 },
    };

    const { result } = renderHook(() =>
      useThresholdsOverrideMutations({
        props: propsWithGlobalOff,
        resources: {
          nodesWithOverrides: () => [],
          agentsWithOverrides: () => [],
          agentDisksWithOverrides: () => [],
          dockerHostsWithOverrides: () => [],
          guestsFlat: () => [guestResource],
          dockerContainersFlat: () => [],
          pbsServersWithOverrides: () => [],
          pmgServersWithOverrides: () => [],
          storageWithOverrides: () => [],
        },
        editingThresholds: () => ({}),
        editingNote: () => '',
        bulkEditIds: () => [],
        cancelEdit: vi.fn(),
      }),
    );

    // Clicking the toggle flips from the effective global state (false -> true) and clears inheritEnabled.
    result.toggleBackup(guestResource.id);

    const rawEntries = Object.values(rawOverridesConfig());
    expect(rawEntries).toHaveLength(1);
    expect(rawEntries[0].backup).toEqual({
      enabled: true,
      warningDays: 0,
      criticalDays: 0,
      freshHours: 192,
      excludeFromCoverage: true,
    });
    expect('inheritEnabled' in (rawEntries[0].backup ?? {})).toBe(false);
    expect(overrideSignal[0]()[0].backup).toEqual({
      enabled: true,
      warningDays: 0,
      criticalDays: 0,
      freshHours: 192,
      excludeFromCoverage: true,
    });
  });

  it('toggleSnapshot preserves explicit override thresholds while flipping enabled', () => {
    const overrideSignal = createSignal<any[]>([
      {
        id: 'cluster-a:node-2:100',
        name: 'db-01',
        type: 'guest',
        thresholds: {},
        snapshot: { enabled: false, warningDays: 5, criticalDays: 9 },
      },
    ]);
    const { props, rawOverridesConfig } = buildTableProps(overrideSignal);
    const guestResource: TableResource = {
      id: 'cluster-a:node-2:100',
      name: 'db-01',
      type: 'guest',
      resourceType: 'VM',
      vmid: 100,
      node: 'node-2',
      instance: 'cluster-a',
      defaults: { cpu: 80 },
      thresholds: { cpu: 80 },
    };

    const { result } = renderHook(() =>
      useThresholdsOverrideMutations({
        props,
        resources: {
          nodesWithOverrides: () => [],
          agentsWithOverrides: () => [],
          agentDisksWithOverrides: () => [],
          dockerHostsWithOverrides: () => [],
          guestsFlat: () => [guestResource],
          dockerContainersFlat: () => [],
          pbsServersWithOverrides: () => [],
          pmgServersWithOverrides: () => [],
          storageWithOverrides: () => [],
        },
        editingThresholds: () => ({}),
        editingNote: () => '',
        bulkEditIds: () => [],
        cancelEdit: vi.fn(),
      }),
    );

    result.toggleSnapshot(guestResource.id);

    const rawEntries = Object.values(rawOverridesConfig());
    expect(rawEntries).toHaveLength(1);
    expect(rawEntries[0].snapshot).toEqual({
      enabled: true,
      warningDays: 5,
      criticalDays: 9,
    });
  });

  it('handleSaveBulkEdit persists overrides for Proxmox guests and Docker containers', () => {
    const overrideSignal = createSignal<any[]>([]);
    const { props, rawOverridesConfig } = buildTableProps(overrideSignal);
    const guestResource: TableResource = {
      id: 'cluster-a:node-2:101',
      name: 'vm-web-01',
      type: 'guest',
      resourceType: 'VM',
      vmid: 101,
      node: 'node-2',
      instance: 'cluster-a',
      defaults: { cpu: 80, memory: 85 },
      thresholds: {},
    };
    const dockerResource: TableResource = {
      id: 'docker:host-1/nginx',
      overrideStorageId: 'docker:host-1/nginx',
      overrideIdCandidates: ['docker:host-1/nginx'],
      name: 'nginx',
      type: 'dockerContainer',
      resourceType: 'Container',
      defaults: { cpu: 80, memory: 85, disk: 85 },
      thresholds: {},
    };

    const { result } = renderHook(() =>
      useThresholdsOverrideMutations({
        props,
        resources: {
          nodesWithOverrides: () => [],
          agentsWithOverrides: () => [],
          agentDisksWithOverrides: () => [],
          dockerHostsWithOverrides: () => [],
          guestsFlat: () => [guestResource],
          dockerContainersFlat: () => [dockerResource],
          pbsServersWithOverrides: () => [],
          pmgServersWithOverrides: () => [],
          storageWithOverrides: () => [],
        },
        editingThresholds: () => ({}),
        editingNote: () => '',
        bulkEditIds: () => [guestResource.id, dockerResource.id],
        cancelEdit: vi.fn(),
      }),
    );

    result.handleSaveBulkEdit({ cpu: 92, disk: 94, temperature: 70 });

    expect(rawOverridesConfig()).toEqual({
      'guest:cluster-a:101': {
        cpu: { clear: 87, trigger: 92 },
        disk: { clear: 89, trigger: 94 },
        temperature: { clear: 65, trigger: 70 },
      },
      'docker:host-1/nginx': {
        cpu: { clear: 87, trigger: 92 },
      },
    });
  });

  it('handleSaveBulkEdit drops metrics unsupported by the target resource type', () => {
    const overrideSignal = createSignal<any[]>([]);
    const { props, rawOverridesConfig } = buildTableProps(overrideSignal);
    const agentDisk: TableResource = {
      id: 'agent-disk:host-1:/var/data',
      name: '/var/data',
      type: 'agentDisk',
      resourceType: 'System Disk',
      defaults: { disk: 90 },
      thresholds: {},
    };
    const pbsServer: TableResource = {
      id: 'pbs-primary',
      name: 'pbs-primary',
      type: 'pbs',
      resourceType: 'PBS Server',
      defaults: { cpu: 80, memory: 85 },
      thresholds: {},
    };

    const { result } = renderHook(() =>
      useThresholdsOverrideMutations({
        props,
        resources: {
          nodesWithOverrides: () => [],
          agentsWithOverrides: () => [],
          agentDisksWithOverrides: () => [agentDisk],
          dockerHostsWithOverrides: () => [],
          guestsFlat: () => [],
          dockerContainersFlat: () => [],
          pbsServersWithOverrides: () => [pbsServer],
          pmgServersWithOverrides: () => [],
          storageWithOverrides: () => [],
        },
        editingThresholds: () => ({}),
        editingNote: () => '',
        bulkEditIds: () => [agentDisk.id, pbsServer.id],
        cancelEdit: vi.fn(),
      }),
    );

    result.handleSaveBulkEdit({ cpu: 91, disk: 95, diskRead: 200 });

    expect(rawOverridesConfig()).toEqual({
      'agent-disk:host-1:/var/data': {
        disk: { clear: 90, trigger: 95 },
      },
      'pbs-primary': {
        cpu: { clear: 86, trigger: 91 },
      },
    });
  });

  // The row shows the mute it inherits from its Proxmox node. Saving a limit
  // stores an override for the Machine, which must not turn its alerts on.
  it('saveEdit keeps a Machine muted that inherits the mute from its node', () => {
    const harness = buildTableProps(createSignal<any[]>([]));
    const machine: TableResource = {
      id: 'agent-1',
      overrideStorageId: 'agent:agent-1',
      overrideIdCandidates: ['agent:agent-1'],
      name: 'pve1',
      type: 'agent',
      resourceType: 'System',
      defaults: { cpu: 80 },
      thresholds: {},
      linkedMachine: true,
      linkedNodeDisabled: true,
      hasOverride: false,
      disabled: true,
    };
    const { result } = renderHook(() =>
      useThresholdsOverrideMutations({
        props: harness.props,
        resources: {
          nodesWithOverrides: () => [],
          agentsWithOverrides: () => [machine],
          agentDisksWithOverrides: () => [],
          dockerHostsWithOverrides: () => [],
          guestsFlat: () => [],
          dockerContainersFlat: () => [],
          pbsServersWithOverrides: () => [],
          pmgServersWithOverrides: () => [],
          storageWithOverrides: () => [],
        },
        editingThresholds: () => ({ cpu: 92 }),
        editingNote: () => '',
        bulkEditIds: () => [],
        cancelEdit: vi.fn(),
      }),
    );

    result.saveEdit('agent-1');
    expect(harness.rawOverridesConfig()).toEqual({
      'agent:agent-1': { cpu: { clear: 87, trigger: 92 }, disabled: true },
    });
  });

  it('saveEdit uses dockerDisableConnectivity for Docker containers and avoids stamping disableConnectivity on threshold-only edits', () => {
    // Case 1: Docker offline alerts globally OFF, Proxmox guest offline alerts ON.
    // A Docker container with explicit poweredOffSeverity must keep disableConnectivity: false.
    const overrideSignal1 = createSignal<any[]>([]);
    const harness1 = buildTableProps(overrideSignal1);
    const props1 = {
      ...harness1.props,
      guestDisableConnectivity: () => false,
      dockerDisableConnectivity: () => true,
    };
    const dockerWithOwnSeverity: TableResource = {
      id: 'docker:host-1/postgres',
      overrideStorageId: 'docker:host-1/postgres',
      overrideIdCandidates: ['docker:host-1/postgres'],
      name: 'postgres',
      type: 'dockerContainer',
      resourceType: 'Container',
      defaults: { cpu: 80 },
      thresholds: {},
      poweredOffSeverity: 'critical',
    };
    const { result: result1 } = renderHook(() =>
      useThresholdsOverrideMutations({
        props: props1,
        resources: {
          nodesWithOverrides: () => [],
          agentsWithOverrides: () => [],
          agentDisksWithOverrides: () => [],
          dockerHostsWithOverrides: () => [],
          guestsFlat: () => [],
          dockerContainersFlat: () => [dockerWithOwnSeverity],
          pbsServersWithOverrides: () => [],
          pmgServersWithOverrides: () => [],
          storageWithOverrides: () => [],
        },
        editingThresholds: () => ({ cpu: 92 }),
        editingNote: () => '',
        bulkEditIds: () => [],
        cancelEdit: vi.fn(),
      }),
    );

    result1.saveEdit('docker:host-1/postgres');
    expect(harness1.rawOverridesConfig()).toEqual({
      'docker:host-1/postgres': {
        cpu: { clear: 87, trigger: 92 },
        disableConnectivity: false,
        poweredOffSeverity: 'critical',
      },
    });

    // Case 2: Proxmox guest offline alerts globally OFF, Docker offline alerts ON.
    // Threshold-only edits on either a guest or Docker container without a row-level
    // poweredOffSeverity must not stamp disableConnectivity: false.
    const overrideSignal2 = createSignal<any[]>([]);
    const harness2 = buildTableProps(overrideSignal2);
    const props2 = {
      ...harness2.props,
      guestDisableConnectivity: () => true,
      dockerDisableConnectivity: () => false,
    };
    const guestThresholdOnly: TableResource = {
      id: 'cluster-a:node-2:101',
      name: 'vm-web-01',
      type: 'guest',
      resourceType: 'VM',
      vmid: 101,
      node: 'node-2',
      instance: 'cluster-a',
      defaults: { cpu: 80 },
      thresholds: {},
    };
    const dockerThresholdOnly: TableResource = {
      id: 'docker:host-1/nginx',
      overrideStorageId: 'docker:host-1/nginx',
      overrideIdCandidates: ['docker:host-1/nginx'],
      name: 'nginx',
      type: 'dockerContainer',
      resourceType: 'Container',
      defaults: { cpu: 80 },
      thresholds: {},
    };
    const { result: result2 } = renderHook(() =>
      useThresholdsOverrideMutations({
        props: props2,
        resources: {
          nodesWithOverrides: () => [],
          agentsWithOverrides: () => [],
          agentDisksWithOverrides: () => [],
          dockerHostsWithOverrides: () => [],
          guestsFlat: () => [guestThresholdOnly],
          dockerContainersFlat: () => [dockerThresholdOnly],
          pbsServersWithOverrides: () => [],
          pmgServersWithOverrides: () => [],
          storageWithOverrides: () => [],
        },
        editingThresholds: () => ({ cpu: 95 }),
        editingNote: () => '',
        bulkEditIds: () => [],
        cancelEdit: vi.fn(),
      }),
    );

    result2.saveEdit('cluster-a:node-2:101');
    result2.saveEdit('docker:host-1/nginx');
    expect(harness2.rawOverridesConfig()).toEqual({
      'guest:cluster-a:101': { cpu: { clear: 90, trigger: 95 } },
      'docker:host-1/nginx': { cpu: { clear: 90, trigger: 95 } },
    });
  });
});
