import { createRoot } from 'solid-js';
import { describe, expect, it } from 'vitest';

import type { Resource } from '@/types/resource';

import type { ThresholdsDataInputs } from '../../thresholdsResourceModel';
import { useThresholdsGuestData } from '../useThresholdsGuestData';
import { useThresholdsHostData } from '../useThresholdsHostData';
import { useThresholdsInfrastructureData } from '../useThresholdsInfrastructureData';

const read = (
  props: { agents?: Resource[]; storage?: Resource[] },
  searchTerm = '',
): ReturnType<typeof useThresholdsHostData> & ReturnType<typeof useThresholdsInfrastructureData> =>
  createRoot((dispose) => {
    const inputs = {
      editingId: () => null,
      searchTerm: () => searchTerm,
      props: {
        agents: [],
        storage: [],
        overrides: () => [],
        agentDefaults: { disk: 90 },
        storageDefault: () => 85,
        pmgThresholds: () => ({}),
        ...props,
      },
    } as unknown as ThresholdsDataInputs;
    const data = { ...useThresholdsHostData(inputs), ...useThresholdsInfrastructureData(inputs) };
    dispose();
    return data;
  });

const machine = (id: string, name: string, ip?: string): Resource =>
  ({
    id,
    name,
    displayName: name,
    type: 'agent',
    status: 'online',
    identity: { hostname: name, ips: ip ? [ip] : [] },
    agent: {
      agentId: `agent-${id}`,
      disks: [{ device: '/dev/sda1', mountpoint: '/', total: 100, used: 40 }],
      sensors: {
        native: [
          {
            id: 'chip/temp1',
            chip: 'chip',
            channel: 'temp1',
            label: 'CPU',
            kind: 'temperature',
            unit: 'celsius',
            value: 40,
            status: 'ok',
          },
        ],
      },
    },
  }) as unknown as Resource;

const storage = (id: string, node: string, instance: string, parentId?: string): Resource =>
  ({
    id,
    name: 'local',
    type: 'storage',
    status: 'online',
    parentId,
    platformData: { node, instance },
  }) as unknown as Resource;

describe('machines that share a name on Alert Thresholds', () => {
  const sameNamed = [machine('a', 'pve', '10.0.1.5'), machine('b', 'pve', '10.0.2.5')];

  it('keeps each machine its own Machine Disks group', () => {
    const data = read({ agents: [...sameNamed, machine('c', 'nas', '10.0.3.5')] });
    const groups = data.agentDisksGroupedByAgent();

    expect(Object.keys(groups).sort()).toEqual(['nas', 'pve (10.0.1.5)', 'pve (10.0.2.5)']);
    expect(groups['pve (10.0.1.5)'].map((disk) => disk.id)).toEqual(['agent:agent-a/disk:unknown']);
    expect(groups['pve (10.0.2.5)'].map((disk) => disk.id)).toEqual(['agent:agent-b/disk:unknown']);
  });

  it('says which machine a disk or sensor group and a Machines row belong to', () => {
    const data = read({ agents: sameNamed });
    const meta = data.agentGroupHeaderMeta();

    expect(Object.keys(data.agentSensorsGroupedByAgent()).map((key) => meta[key])).toMatchObject([
      { displayName: 'pve (10.0.1.5)' },
      { displayName: 'pve (10.0.2.5)' },
    ]);
    expect(meta['pve (10.0.2.5)']).toMatchObject({ type: 'agent', displayName: 'pve (10.0.2.5)' });
    expect(data.agentsWithOverrides()).toMatchObject([
      { name: 'pve', qualifier: '10.0.1.5' },
      { name: 'pve', qualifier: '10.0.2.5' },
    ]);
  });

  // A cluster's `pve` keeps that name; the other site's `pve` is shown by its connection.
  it.each([false, true])('heads disks by shown name, not hostname (reversed: %s)', (reversed) => {
    const other = machine('b', 'pve.office.lan', '10.0.2.5');
    other.identity = { ...other.identity, hostname: 'pve' };
    const agents = [machine('a', 'pve', '10.0.1.5'), other];
    if (reversed) agents.reverse();
    const data = read({ agents });
    const meta = data.agentGroupHeaderMeta();

    expect(
      Object.entries(data.agentDisksGroupedByAgent())
        .map(([key, [disk]]) => [meta[key].displayName, disk.id])
        .sort(),
    ).toEqual([
      ['pve', 'agent:agent-a/disk:unknown'],
      ['pve.office.lan', 'agent:agent-b/disk:unknown'],
    ]);
  });

  it('falls back to the agent ID when the machines report nothing else that differs', () => {
    const groups = read({
      agents: [machine('a', 'pve', '172.17.0.1'), machine('b', 'pve', '172.17.0.1')],
    }).agentDisksGroupedByAgent();

    expect(Object.keys(groups).sort()).toEqual(['pve (agent-a)', 'pve (agent-b)']);
  });

  it('finds one of them by what tells it apart', () => {
    const groups = read({ agents: sameNamed }, '10.0.2.5').agentDisksGroupedByAgent();
    expect(Object.keys(groups)).toEqual(['pve (10.0.2.5)']);
  });
});

describe('Proxmox nodes that share a name on Alert Thresholds', () => {
  // Both nodes call themselves `pve`; Pulse names the second connection by address.
  it.each([false, true])('heads each group with its own node (reversed: %s)', (reversed) => {
    const nodes = [
      { id: 'n1', name: 'pve', displayName: 'pve', type: 'agent', status: 'online' },
      { id: 'n2', name: 'pve', displayName: 'pve (10.0.2.5)', type: 'agent', status: 'online' },
    ];
    if (reversed) nodes.reverse();

    const meta = createRoot((dispose) => {
      const result = useThresholdsGuestData({
        editingId: () => null,
        searchTerm: () => '',
        props: { allGuests: () => [], overrides: () => [], nodes, guestDefaults: {} },
      } as unknown as ThresholdsDataInputs).guestGroupHeaderMeta();
      dispose();
      return result;
    });

    expect(meta['pve'].displayName).toBe('pve');
    expect(meta['pve (10.0.2.5)'].displayName).toBe('pve (10.0.2.5)');
  });

  // A shortened name must not make two sites read alike.
  it('keeps full names on headers and rows when shortening makes them the same', () => {
    const node = (id: string, displayName: string) =>
      ({ id, name: 'pve', displayName, type: 'agent', status: 'online' }) as unknown as Resource;
    const readNames = (nodes: Resource[]) =>
      createRoot((dispose) => {
        const inputs = {
          editingId: () => null,
          searchTerm: () => '',
          props: { allGuests: () => [], overrides: () => [], nodes, nodeDefaults: {} },
        } as unknown as ThresholdsDataInputs;
        const meta = useThresholdsGuestData(inputs).guestGroupHeaderMeta();
        const rows = useThresholdsHostData(inputs).nodesWithOverrides();
        dispose();
        return {
          headers: nodes.map(({ displayName }) => meta[displayName].displayName),
          rows: rows.map(({ name }) => name),
        };
      });

    const names = ['pve.home.lan', 'pve.office.lan'];
    expect(readNames([node('n1', names[0]), node('n2', names[1])])).toEqual({
      headers: names,
      rows: names,
    });
    expect(readNames([node('n1', names[0])])).toEqual({ headers: ['pve'], rows: ['pve'] });
  });

  // Until live data arrives, a storage row names its node only under `proxmox`.
  it('groups storage by node before live data arrives', () => {
    const served = (id: string, instance: string) =>
      ({
        id,
        name: 'local',
        type: 'storage',
        status: 'online',
        proxmox: { nodeName: 'pve', instance },
      }) as unknown as Resource;

    expect(Object.keys(read({ storage: [served('s1', 'home')] }).storageGroupedByNode())).toEqual([
      'pve',
    ]);
    expect(
      Object.keys(
        read({
          storage: [served('s1', 'pve.home.lan'), served('s2', 'pve.office.lan')],
        }).storageGroupedByNode(),
      ).sort(),
    ).toEqual(['pve.home.lan', 'pve.office.lan']);
  });

  const sameNamed = [
    storage('s1', 'pve', 'home'),
    storage('s2', 'pve', 'office'),
    storage('s3', 'pve2', 'home'),
  ];

  it('keeps each node its own Storage group, named by its connection', () => {
    const groups = read({ storage: sameNamed }).storageGroupedByNode();

    expect(Object.keys(groups).sort()).toEqual(['pve (home)', 'pve (office)', 'pve2']);
    expect(groups['pve (home)'].map((row) => row.id)).toEqual(['s1']);
    expect(groups['pve (office)'].map((row) => row.id)).toEqual(['s2']);
  });

  it('keeps the label when a search leaves only one of them', () => {
    const groups = read({ storage: sameNamed }, 'office').storageGroupedByNode();
    expect(Object.keys(groups)).toEqual(['pve (office)']);
  });

  // Adding a second connection with a used name saves it as `pve (10.0.2.5)`.
  it('does not repeat the node name a connection name already starts with', () => {
    const groups = read({
      storage: [storage('s1', 'pve', 'pve'), storage('s2', 'pve', 'pve (10.0.2.5)')],
    }).storageGroupedByNode();

    expect(Object.keys(groups).sort()).toEqual(['pve', 'pve (10.0.2.5)']);
  });

  it('keeps pools of one NAS together, whose instance is only their own ID', () => {
    const groups = read({
      storage: [
        storage('pool-1', 'truenas', 'pool-1', 'nas-1'),
        storage('pool-2', 'truenas', 'pool-2', 'nas-1'),
      ],
    }).storageGroupedByNode();

    expect(Object.keys(groups)).toEqual(['truenas']);
    expect(groups.truenas).toHaveLength(2);
  });
});
