import { createRoot } from 'solid-js';
import { describe, expect, it } from 'vitest';

import { guestDiskOverrideStorageId } from '@/features/alerts/guestOverrideIdentity';
import { agentDiskResourceId, type ThresholdsDataInputs } from '../../thresholdsResourceModel';
import { useThresholdsDockerData } from '../useThresholdsDockerData';
import { useThresholdsGuestData } from '../useThresholdsGuestData';
import { useThresholdsHostData } from '../useThresholdsHostData';
import { useThresholdsInfrastructureData } from '../useThresholdsInfrastructureData';

function makeInputs(overrides: Partial<ThresholdsDataInputs['props']> = {}): ThresholdsDataInputs {
  return {
    editingId: () => null,
    searchTerm: () => '',
    props: {
      allGuests: () => [],
      nodes: [],
      agents: [],
      storage: [],
      containerRuntimes: [],
      dockerHosts: [],
      allResources: [],
      pbsInstances: [],
      pmgInstances: [],
      overrides: () => [],
      guestDefaults: { cpu: 80, memory: 85, disk: 90 },
      nodeDefaults: { cpu: 80, memory: 85, disk: 90, temperature: 80 },
      agentDefaults: { cpu: 80, memory: 85, disk: 90, diskTemperature: 55 },
      dockerDefaults: { cpu: 80, memory: 85, disk: 85 },
      pbsDefaults: { cpu: 80, memory: 85 },
      storageDefault: () => 85,
      backupDefaults: () => ({ enabled: false }),
      snapshotDefaults: () => ({ enabled: false }),
      pmgThresholds: () => ({}),
      ...overrides,
    } as unknown as ThresholdsDataInputs['props'],
  };
}

describe('Alert Thresholds data hooks preserve saved override notes', () => {
  it('propagates note and hasOverride for guests, guest disks, containers, agents, agent disks, PBS, PMG, and storage', () => {
    createRoot((dispose) => {
      const inputs = makeInputs({
        allGuests: () =>
          [
            {
              id: 'pve1:pve-node-1:101',
              name: 'vm-web-01',
              type: 'vm',
              platformId: 'pve1',
              platformType: 'proxmox-pve',
              status: 'running',
              proxmox: {
                instance: 'pve1',
                nodeName: 'pve-node-1',
                vmid: 101,
                disks: [
                  {
                    device: '/dev/sda1',
                    mountpoint: '/var/data',
                    total: 100 * 1024 ** 3,
                    used: 40 * 1024 ** 3,
                    usage: 40,
                  },
                ],
              },
            },
          ] as any,
        containerRuntimes: [
          {
            id: 'docker:docker-host-1',
            name: 'docker-01',
            type: 'docker-host',
            platformType: 'docker',
            status: 'online',
            docker: { hostSourceId: 'docker-host-1', hostname: 'docker-01' },
          },
        ] as any,
        allResources: [
          {
            id: 'docker:docker-host-1/abcdef123456',
            parentId: 'docker:docker-host-1',
            name: 'nginx-proxy',
            type: 'app-container',
            platformType: 'docker',
            status: 'running',
            docker: {
              hostSourceId: 'docker-host-1',
              containerId: 'abcdef1234567890',
              containerName: 'nginx-proxy',
            },
          },
        ] as any,
        agents: [
          {
            id: 'agent-1',
            name: 'app-host-01',
            type: 'agent',
            status: 'online',
            agent: {
              agentId: 'agent-1',
              disks: [{ device: '/dev/nvme0n1p2', mountpoint: '/', total: 100, used: 40 }],
            },
          },
        ] as any,
        pbsInstances: [
          { id: 'pbs-1', name: 'pbs-primary', host: '10.0.0.50', status: 'online' },
        ] as any,
        pmgInstances: [
          { id: 'pmg-1', name: 'pmg-primary', host: '10.0.0.60', status: 'online' },
        ] as any,
        storage: [
          {
            id: 'pve1:pve-node-1:local-zfs',
            name: 'local-zfs',
            node: 'pve-node-1',
            instance: 'pve1',
            status: 'available',
          },
        ] as any,
        overrides: () => [
          {
            id: 'pve1:pve-node-1:101',
            name: 'vm-web-01',
            type: 'guest',
            thresholds: {},
            note: 'VM failover note',
          },
          {
            id: guestDiskOverrideStorageId(
              {
                id: 'pve1:pve-node-1:101',
                proxmox: { instance: 'pve1', nodeName: 'pve-node-1', vmid: 101 },
              },
              '/var/data',
              '/dev/sda1',
            ),
            name: '/var/data',
            type: 'guestDisk',
            thresholds: {},
            note: 'Guest disk note',
          },
          {
            id: 'docker:docker-host-1/nginx-proxy',
            name: 'nginx-proxy',
            type: 'dockerContainer',
            thresholds: {},
            note: 'Container note',
          },
          {
            id: 'agent-1',
            name: 'app-host-01',
            type: 'agent',
            thresholds: {},
            note: 'Agent host note',
          },
          {
            id: agentDiskResourceId('agent-1', '/', '/dev/nvme0n1p2'),
            name: '/',
            type: 'agentDisk',
            thresholds: {},
            note: 'Agent disk note',
          },
          { id: 'pbs-1', name: 'pbs-primary', type: 'pbs', thresholds: {}, note: 'PBS note' },
          { id: 'pmg-1', name: 'pmg-primary', type: 'pmg', thresholds: {}, note: 'PMG note' },
          {
            id: 'pve1:pve-node-1:local-zfs',
            name: 'local-zfs',
            type: 'storage',
            thresholds: {},
            note: 'Storage note',
          },
        ],
      });

      const guestData = useThresholdsGuestData(inputs);
      const dockerData = useThresholdsDockerData(inputs);
      const hostData = useThresholdsHostData(inputs);
      const infraData = useThresholdsInfrastructureData(inputs);

      const vm = guestData.guestsFlat()[0];
      expect(vm.note).toBe('VM failover note');
      expect(vm.hasOverride).toBe(true);

      const guestDisk = guestData.guestDisksWithOverrides()[0];
      expect(guestDisk.note).toBe('Guest disk note');
      expect(guestDisk.hasOverride).toBe(true);

      const container = dockerData.dockerContainersFlat()[0];
      expect(container.note).toBe('Container note');
      expect(container.hasOverride).toBe(true);

      const agent = hostData.agentsWithOverrides()[0];
      expect(agent.note).toBe('Agent host note');
      expect(agent.hasOverride).toBe(true);

      const agentDisk = hostData.agentDisksWithOverrides()[0];
      expect(agentDisk.note).toBe('Agent disk note');
      expect(agentDisk.hasOverride).toBe(true);

      const pbs = infraData.pbsServersWithOverrides()[0];
      expect(pbs.note).toBe('PBS note');
      expect(pbs.hasOverride).toBe(true);

      const pmg = infraData.pmgServersWithOverrides()[0];
      expect(pmg.note).toBe('PMG note');
      expect(pmg.hasOverride).toBe(true);

      const storage = infraData.storageWithOverrides()[0];
      expect(storage.note).toBe('Storage note');
      expect(storage.hasOverride).toBe(true);

      dispose();
    });
  });
});
