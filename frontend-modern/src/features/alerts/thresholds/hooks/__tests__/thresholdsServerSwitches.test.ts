import { createRoot, createSignal } from 'solid-js';
import { describe, expect, it, vi } from 'vitest';

import { buildProjectedOverrides } from '@/features/alerts/alertOverridesModel';
import type { Override, ThresholdsTableProps } from '@/features/alerts/thresholds/types';
import type { RawOverrideConfig } from '@/types/alerts';
import type { Resource } from '@/types/resource';
import { pbsInstanceFromResource, pmgInstanceFromResource } from '@/utils/resourceStateAdapters';

import { useThresholdsAvailabilityMutations } from '../useThresholdsAvailabilityMutations';
import { useThresholdsHostData } from '../useThresholdsHostData';
import { useThresholdsInfrastructureData } from '../useThresholdsInfrastructureData';

const node = {
  id: 'pve1-node1',
  type: 'agent',
  name: 'node1',
  platformId: 'pve1',
  platformType: 'proxmox-pve',
  status: 'online',
  proxmox: { nodeName: 'node1', instance: 'pve1' },
} as unknown as Resource;
const dockerChild = {
  id: 'container-1',
  type: 'app-container',
  name: 'web',
  platformType: 'docker',
} as unknown as Resource;
const pbs = {
  id: 'pbs-resource',
  type: 'pbs',
  name: 'backup1',
  platformId: 'https://backup1:8007',
  platformData: { pbs: { instanceId: 'pbs-backup1' } },
} as unknown as Resource;
const pmg = {
  id: 'pmg-resource',
  type: 'pmg',
  name: 'mail1',
  platformId: 'https://mail1:8006',
  platformData: { pmg: { instanceId: 'pmg-mail1' } },
} as unknown as Resource;

// The Thresholds page's own row, projection and switch code around one of
// each server, starting from a saved config.
function openThresholds(stored: Record<string, RawOverrideConfig>, runsDocker = false) {
  const pbsInstances = [pbsInstanceFromResource(pbs)!];
  const project = (rawConfig: Record<string, RawOverrideConfig>) =>
    buildProjectedOverrides({
      rawConfig,
      nodeResources: [node],
      vmResources: [],
      containerResources: [],
      storageResources: [],
      agentResourceList: [],
      containerRuntimeResources: runsDocker ? [node] : [],
      getChildren: () => (runsDocker ? [dockerChild] : []),
      pbsInstanceById: new Map(pbsInstances.map((instance) => [instance.id, instance])),
      allResources: [node, pbs, pmg],
    });
  const [rawOverridesConfig, setRawOverridesConfig] = createSignal(stored);
  const [overrides, setOverrides] = createSignal<Override[]>(project(stored));
  const props = {
    nodes: [node],
    pbsInstances,
    pmgInstances: [pmgInstanceFromResource(pmg)!],
    overrides,
    setOverrides,
    rawOverridesConfig,
    setRawOverridesConfig,
    nodeDefaults: {},
    pmgThresholds: () => ({}),
    setHasUnsavedChanges: vi.fn(),
  } as unknown as ThresholdsTableProps;
  const inputs = { props, editingId: () => null, searchTerm: () => '' };
  const { nodesWithOverrides } = useThresholdsHostData(inputs);
  const infrastructure = useThresholdsInfrastructureData(inputs);
  const switches = useThresholdsAvailabilityMutations({
    props,
    resources: {
      nodesWithOverrides,
      agentsWithOverrides: () => [],
      agentDisksWithOverrides: () => [],
      dockerHostsWithOverrides: () => [],
      guestsFlat: () => [],
      dockerContainersFlat: () => [],
      pbsServersWithOverrides: infrastructure.pbsServersWithOverrides,
      pmgServersWithOverrides: infrastructure.pmgServersWithOverrides,
      storageWithOverrides: () => [],
    },
  });
  const row = (id: string) =>
    [
      ...nodesWithOverrides(),
      ...infrastructure.pbsServersWithOverrides(),
      ...infrastructure.pmgServersWithOverrides(),
    ].find((entry) => entry.id === id);
  return { row, switches, saved: rawOverridesConfig };
}

const inRoot = (run: () => void) =>
  createRoot((dispose) => {
    run();
    dispose();
  });

describe.each([
  ['Proxmox node', 'pve1-node1'],
  ['PBS server', 'pbs-backup1'],
  ['mail gateway', 'pmg-mail1'],
])('%s row switches', (_label, id) => {
  it.each([
    ['Alerts', 'toggleDisabled', 'disabled'],
    ['Offline alerts', 'toggleNodeConnectivity', 'disableConnectivity'],
  ] as const)('%s turns off, still reads off after a reload, and turns on', (_name, flip, key) => {
    inRoot(() => {
      const first = openThresholds({});
      first.switches[flip](id);
      expect(first.saved()).toEqual({ [id]: { [key]: true } });
      expect(first.row(id)).toMatchObject({ [key]: true, hasOverride: true });

      const reloaded = openThresholds(first.saved());
      expect(reloaded.row(id)).toMatchObject({ [key]: true, hasOverride: true });
      reloaded.switches[flip](id);
      expect(reloaded.saved()).toEqual({});
      expect(reloaded.row(id)).toMatchObject({ [key]: false, hasOverride: false });
    });
  });
});

it('keeps the Alerts switch off for a Proxmox node that runs Docker itself', () => {
  inRoot(() => {
    const first = openThresholds({}, true);
    first.switches.toggleDisabled('pve1-node1');
    const reloaded = openThresholds(first.saved(), true);
    expect(reloaded.row('pve1-node1')).toMatchObject({ disabled: true, hasOverride: true });
    reloaded.switches.toggleDisabled('pve1-node1');
    expect(reloaded.saved()).toEqual({});
  });
});
