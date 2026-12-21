/**
 * Tests for resource type guards and helper functions
 */
import { describe, expect, it } from 'vitest';
import {
  PLATFORM_TYPES,
  isInfrastructure,
  isWorkload,
  isStorage,
  getCpuPercent,
  getMemoryPercent,
  getDiskPercent,
  type ResourceChangeKind,
  type ResourceAgentMeta,
  type ResourceAgentUnraidDisk,
  type ResourceDockerMeta,
  type ResourcePhysicalDiskMeta,
  type ResourceProxmoxMeta,
  type ResourceVMwareMeta,
  type Resource,
  type ResourceType,
} from '@/types/resource';
import {
  ADMITTED_PLATFORM_IDS,
  PRESENTATION_ONLY_PLATFORM_IDS,
  SOURCE_PLATFORM_CANONICAL_PROJECTIONS,
  SUPPORTED_PLATFORM_IDS,
} from '@/utils/platformSupportManifest.generated';
import { getPreferredResourceDisplayName } from '@/utils/resourceIdentity';

// Helper to create a minimal resource for testing
function createResource(overrides: Partial<Resource> = {}): Resource {
  return {
    id: 'test-1',
    type: 'vm',
    name: 'test-resource',
    displayName: '',
    platformId: 'platform-1',
    platformType: 'proxmox-pve',
    sourceType: 'api',
    status: 'running',
    lastSeen: Date.now(),
    ...overrides,
  };
}

describe('Resource Type Guards', () => {
  it('keeps mount exhaustion and unavailable observations separate from aggregate disk usage', () => {
    const resource = createResource({
      type: 'app-container',
      disk: { current: 20 },
      docker: {
        filesystems: [
          {
            mountpoint: '/cache',
            source: 'linux-proc-root-statfs',
            observedAt: '2026-09-07T08:00:00Z',
            type: 'tmpfs',
            usage: { capacityBytes: 8388608, freeBytes: 0, availableBytes: 0 },
          },
          {
            mountpoint: '/restricted',
            source: 'linux-proc-root-statfs',
            observedAt: '2026-09-07T08:00:00Z',
            error: 'namespace access unavailable',
          },
        ],
      },
    });

    expect(getDiskPercent(resource)).toBe(20);
    const observations = resource.docker?.filesystems;
    expect(observations?.[0].usage?.availableBytes).toBe(0);
    expect(observations?.[1].usage).toBeUndefined();
    expect(observations?.[1].error).toBe('namespace access unavailable');
  });

  it('retains Docker helper collection completeness on the host facet', () => {
    const resource = createResource({
      type: 'docker-host',
      docker: {
        hostSourceId: 'docker-host-1',
        collectionMode: 'typed-helper-summary',
      },
    });

    expect(resource.docker?.collectionMode).toBe('typed-helper-summary');
    expect(resource.docker?.hostSourceId).toBe('docker-host-1');
  });

  it('preserves storage alias IDs as compatibility metadata', () => {
    const resource = createResource({
      type: 'storage',
      storage: {
        aliasIds: ['legacy-storage-id'],
        shared: false,
      },
    });

    expect(resource.storage?.aliasIds).toEqual(['legacy-storage-id']);
    expect(resource.id).toBe('test-1');
  });

  it('retains canonical host identity evidence on frontend resource consumers', () => {
    const resource = createResource({
      type: 'agent',
      identity: {
        hostnames: ['pve', 'pve.example.test'],
        machineId: 'machine-provider-a',
        dmiUuid: 'dmi-provider-a',
      },
    });

    expect(resource.identity).toEqual({
      hostnames: ['pve', 'pve.example.test'],
      machineId: 'machine-provider-a',
      dmiUuid: 'dmi-provider-a',
    });
  });

  it('keeps agent discovery coordinates without the removed AI Discovery readiness', () => {
    const resource = createResource({
      discoveryTarget: { resourceType: 'vm', agentId: 'agent-pve1', resourceId: '101' },
    });

    expect(resource.discoveryTarget).toEqual({
      resourceType: 'vm',
      agentId: 'agent-pve1',
      resourceId: '101',
    });
    // @ts-expect-error AI Discovery readiness left the resource contract with AI Discovery.
    expect(resource.discoveryReadiness).toBeUndefined();
  });

  it('retains three-state UDP availability evidence on canonical resources', () => {
    const resource = createResource({
      type: 'network-endpoint',
      availability: {
        protocol: 'udp',
        probeOutcome: 'indeterminate',
        udpMode: 'open_or_filtered',
        available: false,
      },
    });

    expect(resource.availability).toMatchObject({
      protocol: 'udp',
      probeOutcome: 'indeterminate',
      udpMode: 'open_or_filtered',
      available: false,
    });
  });

  it('keeps host maintenance posture scoped to agent metadata', () => {
    const resource = createResource({
      type: 'agent',
      agent: {
        packageUpdates: {
          supported: true,
          manager: 'apt',
          inventoryHash: `sha256:${'a'.repeat(64)}`,
          pendingCount: 2,
          checkedAt: '2026-07-11T00:00:00Z',
          aptRefreshMarkerAt: '2026-07-10T23:00:00Z',
          rebootRequired: false,
        },
        storageCleanup: {
          supported: true,
          provider: 'apt-package-cache',
          fingerprint: `sha256:${'b'.repeat(64)}`,
          reclaimableBytes: 536_870_912,
          checkedAt: '2026-07-11T00:00:00Z',
        },
      },
    });

    expect(resource.agent?.packageUpdates).toEqual(
      expect.objectContaining({
        manager: 'apt',
        pendingCount: 2,
        aptRefreshMarkerAt: '2026-07-10T23:00:00Z',
      }),
    );
    expect(resource.agent?.storageCleanup).toEqual(
      expect.objectContaining({ provider: 'apt-package-cache', reclaimableBytes: 536_870_912 }),
    );
    expect(resource).not.toHaveProperty('packageUpdates');
    expect(resource).not.toHaveProperty('storageCleanup');
  });

  it('keeps platform types aligned with the governed platform manifest projection', () => {
    expect(PLATFORM_TYPES).toEqual([...SUPPORTED_PLATFORM_IDS, ...ADMITTED_PLATFORM_IDS]);
    for (const platform of PRESENTATION_ONLY_PLATFORM_IDS) {
      expect(PLATFORM_TYPES).not.toContain(platform as any);
    }
  });

  it('keeps TrueNAS native VM support in the governed platform projection', () => {
    expect(SOURCE_PLATFORM_CANONICAL_PROJECTIONS.truenas).toEqual([
      'agent',
      'vm',
      'app-container',
      'network-share',
      'storage',
      'physical-disk',
    ]);
  });

  it('keeps Kubernetes native API sections in the governed platform projection', () => {
    expect(SOURCE_PLATFORM_CANONICAL_PROJECTIONS.kubernetes).toEqual([
      'k8s-cluster',
      'k8s-node',
      'pod',
      'k8s-deployment',
      'k8s-replicaset',
      'k8s-statefulset',
      'k8s-daemonset',
      'k8s-service',
      'k8s-job',
      'k8s-cronjob',
      'k8s-ingress',
      'k8s-endpoint-slice',
      'k8s-network-policy',
      'k8s-persistent-volume',
      'k8s-persistent-volume-claim',
      'k8s-storage-class',
      'k8s-namespace',
      'k8s-configmap',
      'k8s-secret',
      'k8s-serviceaccount',
      'k8s-resource-quota',
      'k8s-limit-range',
      'k8s-pod-disruption-budget',
      'k8s-horizontal-pod-autoscaler',
      'k8s-event',
    ]);
  });

  describe('isInfrastructure', () => {
    const infrastructureTypes: ResourceType[] = [
      'agent',
      'docker-host',
      'docker-swarm-node',
      'k8s-node',
      'k8s-cluster',
      'network-endpoint',
    ];
    const nonInfrastructureTypes: ResourceType[] = [
      'vm',
      'system-container',
      'app-container',
      'pod',
      'jail',
      'storage',
      'network',
    ];

    it.each(infrastructureTypes)('returns true for %s', (type) => {
      const resource = createResource({ type });
      expect(isInfrastructure(resource)).toBe(true);
    });

    it.each(nonInfrastructureTypes)('returns false for %s', (type) => {
      const resource = createResource({ type });
      expect(isInfrastructure(resource)).toBe(false);
    });
  });

  describe('isWorkload', () => {
    const workloadTypes: ResourceType[] = [
      'vm',
      'system-container',
      'app-container',
      'pod',
      'jail',
    ];
    const nonWorkloadTypes: ResourceType[] = [
      'agent',
      'docker-host',
      'docker-swarm-node',
      'docker-secret',
      'docker-config',
      'network-endpoint',
      'network',
      'storage',
      'pbs',
    ];

    it.each(workloadTypes)('returns true for %s', (type) => {
      const resource = createResource({ type });
      expect(isWorkload(resource)).toBe(true);
    });

    it.each(nonWorkloadTypes)('returns false for %s', (type) => {
      const resource = createResource({ type });
      expect(isWorkload(resource)).toBe(false);
    });
  });

  describe('isStorage', () => {
    const storageTypes: ResourceType[] = [
      'storage',
      'datastore',
      'pool',
      'dataset',
      'network-share',
    ];
    const nonStorageTypes: ResourceType[] = [
      'vm',
      'agent',
      'system-container',
      'docker-host',
      'network-endpoint',
      'network',
    ];

    it.each(storageTypes)('returns true for %s', (type) => {
      const resource = createResource({ type });
      expect(isStorage(resource)).toBe(true);
    });

    it.each(nonStorageTypes)('returns false for %s', (type) => {
      const resource = createResource({ type });
      expect(isStorage(resource)).toBe(false);
    });
  });
});

describe('Resource Helper Functions', () => {
  describe('ResourceProxmoxMeta', () => {
    it('accepts guest-agent outage metadata and availability incidents on VM resources', () => {
      const proxmox: ResourceProxmoxMeta = {
        vmid: 101,
        nodeName: 'pve-a',
        instance: 'cluster-a',
        runtimeStatus: 'running',
        diskStatusReason: 'agent-not-running',
        guestAgentStatus: 'expected-unreachable',
        guestAgentExpected: true,
      };
      const resource: Resource = createResource({
        type: 'vm',
        proxmox,
        incidents: [
          {
            provider: 'proxmox',
            nativeId: 'cluster-a:pve-a:101',
            source: 'qemu-guest-agent',
            code: 'availability_unreachable',
            severity: 'warning',
            summary: 'QEMU guest agent stopped responding while the VM is still running',
            startedAt: '2026-07-02T22:45:00Z',
          },
        ],
      });

      expect(resource.proxmox?.guestAgentStatus).toBe('expected-unreachable');
      expect(resource.proxmox?.guestAgentExpected).toBe(true);
      expect(resource.proxmox?.runtimeStatus).toBe('running');
      expect(resource.proxmox?.diskStatusReason).toBe('agent-not-running');
      expect(resource.incidents?.[0]?.source).toBe('qemu-guest-agent');
    });
  });

  describe('Proxmox guest device placement', () => {
    it('lists bridge, VLAN and firewall on a guest interface', () => {
      const proxmox: ResourceProxmoxMeta = {
        vmid: 100,
        networkInterfaces: [
          {
            name: 'ens18',
            mac: 'BC:24:11:00:00:01',
            addresses: ['10.30.4.7'],
            bridge: 'vmbr0',
            vlan: 30,
            firewall: true,
          },
          // No guest agent: the configured device has a place and no address.
          { name: 'net1', addresses: [], bridge: 'vmbr1' },
        ],
      };

      expect(proxmox.networkInterfaces?.[0]).toMatchObject({
        bridge: 'vmbr0',
        vlan: 30,
        firewall: true,
      });
      expect(proxmox.networkInterfaces?.[1].vlan).toBeUndefined();
    });

    it('lists the core count and interfaces a Docker host already sends', () => {
      const docker: ResourceDockerMeta = {
        hostname: 'docker-01',
        cpus: 8,
        networkInterfaces: [{ name: 'eth0', addresses: ['192.168.1.20/24'] }],
      };

      expect(docker.cpus).toBe(8);
      expect(docker.networkInterfaces?.[0].addresses).toEqual(['192.168.1.20/24']);
    });
  });

  describe('Docker container network mode', () => {
    it('lists the mode that names whose network a container uses', () => {
      const vpnId = 'ab'.repeat(32);
      // A download client behind a VPN container: no networks or ports of
      // its own, only the mode.
      const shared: ResourceDockerMeta = {
        hostname: 'tower',
        containerId: 'c-torrent',
        containerState: 'running',
        networkMode: `container:${vpnId}`,
      };
      const older: ResourceDockerMeta = { hostname: 'tower', containerId: 'c-old' };

      expect(shared.networkMode).toBe(`container:${vpnId}`);
      expect(shared.networks).toBeUndefined();
      expect(shared.ports).toBeUndefined();
      // An agent that predates the field reports nothing, which is not "none".
      expect(older.networkMode).toBeUndefined();
    });
  });

  describe('Host default gateway and DNS servers', () => {
    it('lists what the host agent read from the host', () => {
      const agent: ResourceAgentMeta = {
        hostname: 'tower',
        defaultGateways: [{ address: '192.168.0.1', interface: 'eth0' }],
        dnsServers: ['192.168.0.53', '1.1.1.1'],
      };
      const older: ResourceAgentMeta = { hostname: 'mac-mini' };

      expect(agent.defaultGateways?.[0]).toEqual({ address: '192.168.0.1', interface: 'eth0' });
      expect(agent.dnsServers).toEqual(['192.168.0.53', '1.1.1.1']);
      // Not reported is unknown, which is not the same as having none.
      expect(older.defaultGateways).toBeUndefined();
      expect(older.dnsServers).toBeUndefined();
    });
  });

  describe('ResourceDockerMeta', () => {
    it('accepts Docker host runtime and Swarm evidence in the canonical resource contract', () => {
      const docker: ResourceDockerMeta = {
        hostname: 'tower',
        runtime: 'docker',
        runtimeVersion: '27.5.1',
        dockerVersion: '27.5.1',
        os: 'Unraid OS',
        kernelVersion: 'Linux 6.1.106-Unraid',
        architecture: 'x86_64',
        agentVersion: '6.0.0',
        uptimeSeconds: 13_046_400,
        temperature: 51.9,
        containerCount: 12,
        updatesAvailableCount: 2,
        updatesLastCheckedAt: '2026-05-17T18:00:00Z',
        command: { restartContainer: true },
        startedAt: '2026-06-11T13:15:30Z',
        finishedAt: '2026-06-11T14:00:30Z',
        blockIo: { readBytes: 9_876_543, writeBytes: 1_234_567 },
        podman: {
          podName: 'edge-pod',
          podId: 'pod-123',
          infra: true,
          composeProject: 'orion',
          composeService: 'web',
          autoUpdatePolicy: 'registry',
          userNamespace: 'keep-id',
        },
        stack: 'shop',
        swarm: {
          clusterId: 'swarm-1',
          clusterName: 'homelab',
          nodeId: 'node-1',
          nodeRole: 'manager',
          localState: 'active',
          controlAvailable: true,
        },
      };

      expect(docker.runtimeVersion).toBe('27.5.1');
      expect(docker.containerCount).toBe(12);
      expect(docker.podman?.composeProject).toBe('orion');
      expect(docker.blockIo?.readBytes).toBe(9_876_543);
      expect(docker.stack).toBe('shop');
      expect(docker.swarm?.localState).toBe('active');
      expect(docker.swarm?.controlAvailable).toBe(true);
    });
  });

  describe('ResourceAgentUnraidDisk', () => {
    it('accepts native Unraid disk metadata in the resource contract', () => {
      const disk: ResourceAgentUnraidDisk = {
        name: 'disk1',
        device: '/dev/sdc',
        role: 'data',
        status: 'online',
        rawStatus: 'DISK_OK',
        model: 'WDC WD60EFRX',
        serial: 'SERIAL-DATA',
        filesystem: 'xfs',
        transport: 'sata',
        sizeBytes: 6_000_000_000_000,
        usedBytes: 4_000,
        freeBytes: 2_000,
        temperature: 31,
        spunDown: true,
        readCount: 11,
        writeCount: 12,
        errorCount: 16,
        slot: 1,
      };

      expect(disk.model).toBe('WDC WD60EFRX');
      expect(disk.usedBytes).toBe(4_000);
      expect(disk.errorCount).toBe(16);
    });
  });

  describe('ResourcePhysicalDiskMeta', () => {
    it('accepts native UnRAID media state on physical disks', () => {
      const disk: ResourcePhysicalDiskMeta = {
        devPath: '/dev/sdc',
        model: 'WDC WD60EFRX',
        storageRole: 'data',
        storageGroup: 'unraid-array',
        storageState: 'online',
        spunDown: true,
        readCount: 11,
        writeCount: 12,
        errorCount: 16,
      };

      expect(disk.storageGroup).toBe('unraid-array');
      expect(disk.spunDown).toBe(true);
      expect(disk.errorCount).toBe(16);
    });
  });

  describe('ResourceProxmoxMeta', () => {
    it('accepts Proxmox pool membership in the canonical resource contract', () => {
      const proxmox: ResourceProxmoxMeta = {
        nodeName: 'pve-a',
        instance: 'cluster-a',
        pool: 'prod-vms',
        pveVersion: 'pve-manager/9.1.9/ee7bad0a3d1546c9',
        kernelVersion: 'Linux 6.8.12-10-pve',
      };

      expect(proxmox.pool).toBe('prod-vms');
      expect(proxmox.pveVersion).toBe('pve-manager/9.1.9/ee7bad0a3d1546c9');
      expect(proxmox.kernelVersion).toBe('Linux 6.8.12-10-pve');
    });
  });

  describe('ResourceVMwareMeta', () => {
    it('accepts VMware signal metadata on canonical resources', () => {
      const vmware: ResourceVMwareMeta = {
        connectionId: 'vc-1',
        connectionName: 'Lab VC',
        vcenterHost: 'vc.lab.local',
        managedObjectId: 'vm-101',
        entityType: 'vm',
        datacenterName: 'DC1',
        clusterName: 'Production Cluster',
        clusterHaEnabled: true,
        clusterDrsEnabled: false,
        folderName: 'Workloads',
        resourcePoolName: 'Tier 1',
        runtimeHostName: 'esxi-01.lab.local',
        overallStatus: 'yellow',
        datastoreNames: ['primary-vmfs'],
        networkType: 'STANDARD_PORTGROUP',
        networkHostNames: ['esxi-01.lab.local'],
        networkVmNames: ['app-01'],
        instanceUuid: 'vm-instance-101',
        guestHostname: 'app-01.internal',
        guestIpAddresses: ['10.0.0.21'],
        activeAlarmCount: 2,
        activeAlarmSummary: 'CPU ready alarm; snapshot age warning',
        recentTaskCount: 1,
        recentTaskSummary: 'Clone VM task finished',
        snapshotCount: 3,
        currentSnapshotId: 'snapshot-103',
        networkAdapters: [
          {
            nic: '4000',
            label: 'Network adapter 1',
            type: 'VMXNET3',
            macAddress: '00:50:56:aa:bb:cc',
            backingType: 'STANDARD_PORTGROUP',
            networkId: 'network-101',
            networkName: 'VM Network',
            state: 'CONNECTED',
            startConnected: true,
            allowGuestControl: true,
          },
        ],
        virtualDisks: [
          {
            disk: '2000',
            label: 'Hard disk 1',
            type: 'SCSI',
            scsiBus: 0,
            scsiUnit: 1,
            backingType: 'VMDK_FILE',
            vmdkFile: '[primary-vmfs] app-01/app-01.vmdk',
            datastoreName: 'primary-vmfs',
            capacityBytes: 107374182400,
          },
        ],
        tools: {
          runState: 'RUNNING',
          versionStatus: 'CURRENT',
          version: '12.4.0',
          versionNumber: 12352,
          installType: 'OPEN_VM_TOOLS',
          upgradePolicy: 'MANUAL',
          autoUpdateSupported: true,
          installAttemptCount: 1,
          guestRebootRequested: true,
          guestRebootComponents: ['drivers'],
          guestRebootRequestTime: '2026-03-30T18:20:00Z',
        },
        hardware: {
          guestOs: 'UBUNTU_64',
          instantCloneFrozen: false,
          version: 'VMX_20',
          upgradePolicy: 'AFTER_CLEAN_SHUTDOWN',
          upgradeVersion: 'VMX_21',
          upgradeStatus: 'PENDING',
          bootType: 'EFI',
          efiLegacyBoot: false,
          bootNetworkProtocol: 'IPV4',
          bootDelayMilliseconds: 5000,
          bootRetry: true,
          bootRetryDelayMilliseconds: 10000,
          enterSetupMode: false,
          bootDevices: [
            { type: 'DISK', disks: ['2000'] },
            { type: 'ETHERNET', nic: '4000' },
          ],
          cpuCoresPerSocket: 2,
          cpuHotAddEnabled: true,
          cpuHotRemoveEnabled: false,
          memoryHotAddEnabled: true,
          memoryHotAddIncrementMib: 256,
          memoryHotAddLimitMib: 16384,
        },
        snapshotTree: [
          {
            snapshot: 'snapshot-101',
            name: 'baseline',
            createdAt: '2026-03-30T18:10:00Z',
            state: 'poweredOn',
            quiesced: true,
            children: [
              {
                snapshot: 'snapshot-103',
                name: 'post-upgrade',
                current: true,
                quiesced: false,
              },
            ],
          },
        ],
      };

      expect(vmware.overallStatus).toBe('yellow');
      expect(vmware.clusterName).toBe('Production Cluster');
      expect(vmware.clusterHaEnabled).toBe(true);
      expect(vmware.clusterDrsEnabled).toBe(false);
      expect(vmware.runtimeHostName).toBe('esxi-01.lab.local');
      expect(vmware.datastoreNames).toEqual(['primary-vmfs']);
      expect(vmware.networkType).toBe('STANDARD_PORTGROUP');
      expect(vmware.networkHostNames).toEqual(['esxi-01.lab.local']);
      expect(vmware.networkVmNames).toEqual(['app-01']);
      expect(vmware.guestIpAddresses).toEqual(['10.0.0.21']);
      expect(vmware.activeAlarmCount).toBe(2);
      expect(vmware.recentTaskSummary).toBe('Clone VM task finished');
      expect(vmware.snapshotCount).toBe(3);
      expect(vmware.currentSnapshotId).toBe('snapshot-103');
      expect(vmware.networkAdapters?.[0]?.networkName).toBe('VM Network');
      expect(vmware.virtualDisks?.[0]?.vmdkFile).toBe('[primary-vmfs] app-01/app-01.vmdk');
      expect(vmware.virtualDisks?.[0]?.capacityBytes).toBe(107374182400);
      expect(vmware.tools?.runState).toBe('RUNNING');
      expect(vmware.tools?.versionStatus).toBe('CURRENT');
      expect(vmware.tools?.version).toBe('12.4.0');
      expect(vmware.tools?.guestRebootComponents).toEqual(['drivers']);
      expect(vmware.hardware?.version).toBe('VMX_20');
      expect(vmware.hardware?.upgradeStatus).toBe('PENDING');
      expect(vmware.hardware?.bootDevices?.[1]?.nic).toBe('4000');
      expect(vmware.hardware?.memoryHotAddLimitMib).toBe(16384);
      expect(vmware.snapshotTree?.[0]?.children?.[0]?.current).toBe(true);
    });

    // Operator-authored vCenter tags ride their own facet rather than the flat
    // `Resource.tags` keyword set, which also carries adapter provenance
    // strings identical on every vSphere resource. Per-row tag presentation
    // reads this facet, so its shape is part of the consumer contract.
    it('carries operator-authored vCenter tags with their category', () => {
      const vmware: ResourceVMwareMeta = {
        entityType: 'vm',
        managedObjectId: 'vm-201',
        tags: [
          {
            tagId: 'urn:vmomi:InventoryServiceTag:env-prod:GLOBAL',
            name: 'Production',
            categoryId: 'urn:vmomi:InventoryServiceCategory:environment:GLOBAL',
            category: 'Environment',
            description: 'Customer-facing workloads',
            label: 'Environment:Production',
          },
          { name: 'Nightly', category: 'Backup', label: 'Backup:Nightly' },
        ],
      };

      expect(vmware.tags).toHaveLength(2);
      expect(vmware.tags?.[0]?.category).toBe('Environment');
      expect(vmware.tags?.[0]?.name).toBe('Production');
      // vCenter tag names are unique only inside their category, so the flat
      // label a consumer renders has to carry both.
      expect(vmware.tags?.[0]?.label).toBe('Environment:Production');
      expect(vmware.tags?.[1]?.label).toBe('Backup:Nightly');
      expect(vmware.tags?.[1]?.tagId).toBeUndefined();
    });

    it('treats vCenter tags as optional so untagged estates stay valid', () => {
      const vmware: ResourceVMwareMeta = { entityType: 'vm', managedObjectId: 'vm-202' };
      expect(vmware.tags).toBeUndefined();
    });
  });

  describe('getPreferredResourceDisplayName', () => {
    it('returns displayName when set', () => {
      const resource = createResource({ name: 'machine-1', displayName: 'Production Server' });
      expect(getPreferredResourceDisplayName(resource)).toBe('Production Server');
    });

    it('returns name when displayName is empty', () => {
      const resource = createResource({ name: 'machine-1', displayName: '' });
      expect(getPreferredResourceDisplayName(resource)).toBe('machine-1');
    });

    it('returns name when displayName is undefined', () => {
      const resource = createResource({ name: 'machine-1' });
      // Force displayName to be falsy
      (resource as any).displayName = undefined;
      expect(getPreferredResourceDisplayName(resource)).toBe('machine-1');
    });

    it('returns the safe label for governed resources', () => {
      const resource = createResource({
        name: 'secret-vm-1',
        displayName: 'secret-vm-1',
        policy: {
          sensitivity: 'restricted',
          routing: { scope: 'local-only', redact: ['hostname'] },
        },
        aiSafeSummary: 'Production VM',
      } as Partial<Resource>);

      expect(getPreferredResourceDisplayName(resource)).toBe('Production VM');
    });

    it('condenses generated governed summaries into concise UI labels', () => {
      const resource = createResource({
        name: 'pbs-secret',
        displayName: 'PBS Secret',
        type: 'pbs',
        policy: {
          sensitivity: 'sensitive',
          routing: { scope: 'local-first', redact: ['hostname', 'platform-id'] },
        },
        aiSafeSummary:
          'backup server resource; status online; sources pbs; 1 child resources; redacted for cloud summary',
      } as Partial<Resource>);

      expect(getPreferredResourceDisplayName(resource)).toBe('backup server (online)');
    });

    it('falls back to the redacted policy label when the safe summary is missing', () => {
      const resource = createResource({
        name: 'secret-vm-1',
        displayName: 'secret-vm-1',
        policy: {
          sensitivity: 'restricted',
          routing: { scope: 'local-only', redact: ['hostname'] },
        },
      } as Partial<Resource>);

      expect(getPreferredResourceDisplayName(resource)).toBe('redacted by policy');
    });
  });

  describe('getCpuPercent', () => {
    it('returns current CPU value when available', () => {
      const resource = createResource({ cpu: { current: 75.5 } });
      expect(getCpuPercent(resource)).toBe(75.5);
    });

    it('returns 0 when cpu is undefined', () => {
      const resource = createResource({});
      expect(getCpuPercent(resource)).toBe(0);
    });

    it('returns 0 when cpu.current is undefined', () => {
      const resource = createResource({ cpu: {} as any });
      expect(getCpuPercent(resource)).toBe(0);
    });
  });

  describe('getMemoryPercent', () => {
    it('calculates percentage from used/total when available', () => {
      const resource = createResource({
        memory: { current: 0, total: 1000, used: 250 },
      });
      expect(getMemoryPercent(resource)).toBe(25);
    });

    it('returns current when used/total not available', () => {
      const resource = createResource({
        memory: { current: 45.5 },
      });
      expect(getMemoryPercent(resource)).toBe(45.5);
    });

    it('returns undefined when memory is undefined', () => {
      const resource = createResource({});
      expect(getMemoryPercent(resource)).toBeUndefined();
    });

    it('handles zero total gracefully', () => {
      const resource = createResource({
        memory: { current: 50, total: 0, used: 0 },
      });
      // A zero total is not a valid pair, so the percentage stands in.
      expect(getMemoryPercent(resource)).toBe(50);
    });

    it('reads a measured zero from a valid pair instead of the percentage', () => {
      const resource = createResource({
        memory: { current: 99, total: 1000, used: 0 },
      });
      expect(getMemoryPercent(resource)).toBe(0);
    });

    it.each([
      ['used above total', { used: 2000, total: 1000 }],
      ['negative used', { used: -1, total: 1000 }],
      ['negative total', { used: 10, total: -1000 }],
      ['non-finite used', { used: Number.NaN, total: 1000 }],
      ['non-finite total', { used: 10, total: Number.POSITIVE_INFINITY }],
    ])('keeps a valid percentage when the pair is invalid (%s)', (_label, pair) => {
      const resource = createResource({ memory: { current: 42, ...pair } });
      expect(getMemoryPercent(resource)).toBe(42);
    });

    it('returns undefined when neither the pair nor the percentage is valid', () => {
      for (const current of [Number.NaN, -5, 101, Number.POSITIVE_INFINITY]) {
        const resource = createResource({ memory: { current, total: 1000, used: 2000 } });
        expect(getMemoryPercent(resource)).toBeUndefined();
      }
    });
  });

  describe('getDiskPercent', () => {
    it('calculates percentage from used/total when available', () => {
      const resource = createResource({
        disk: { current: 0, total: 1000000000, used: 500000000 },
      });
      expect(getDiskPercent(resource)).toBe(50);
    });

    it('returns current when used/total not available', () => {
      const resource = createResource({
        disk: { current: 80.2 },
      });
      expect(getDiskPercent(resource)).toBe(80.2);
    });

    it('returns undefined when disk is undefined', () => {
      const resource = createResource({});
      expect(getDiskPercent(resource)).toBeUndefined();
    });

    it('reads a measured zero and ignores an invalid pair, as memory does', () => {
      expect(getDiskPercent(createResource({ disk: { current: 70, total: 500, used: 0 } }))).toBe(
        0,
      );
      expect(getDiskPercent(createResource({ disk: { current: 70, total: 500, used: 900 } }))).toBe(
        70,
      );
      expect(
        getDiskPercent(createResource({ disk: { current: 170, total: 500, used: 900 } })),
      ).toBeUndefined();
    });
  });
});

describe('Resource Interface', () => {
  it('supports canonical incident timeline change kinds', () => {
    const kinds: ResourceChangeKind[] = [
      'alert_fired',
      'alert_acknowledged',
      'alert_unacknowledged',
      'alert_snoozed',
      'alert_unsnoozed',
      'alert_resolved',
      'command_executed',
      'runbook_executed',
    ];

    expect(kinds).toEqual([
      'alert_fired',
      'alert_acknowledged',
      'alert_unacknowledged',
      'alert_snoozed',
      'alert_unsnoozed',
      'alert_resolved',
      'command_executed',
      'runbook_executed',
    ]);
  });

  it('allows all valid resource types', () => {
    const types: ResourceType[] = [
      'agent',
      'docker-host',
      'k8s-cluster',
      'k8s-node',
      'vm',
      'system-container',
      'app-container',
      'oci-container',
      'pod',
      'jail',
      'docker-service',
      'docker-image',
      'docker-volume',
      'docker-network',
      'docker-task',
      'docker-swarm-node',
      'docker-secret',
      'docker-config',
      'k8s-deployment',
      'k8s-replicaset',
      'k8s-service',
      'k8s-namespace',
      'k8s-statefulset',
      'k8s-daemonset',
      'k8s-job',
      'k8s-cronjob',
      'k8s-ingress',
      'k8s-endpoint-slice',
      'k8s-network-policy',
      'k8s-persistent-volume',
      'k8s-persistent-volume-claim',
      'k8s-storage-class',
      'k8s-configmap',
      'k8s-secret',
      'k8s-serviceaccount',
      'k8s-resource-quota',
      'k8s-limit-range',
      'k8s-pod-disruption-budget',
      'k8s-horizontal-pod-autoscaler',
      'k8s-event',
      'storage',
      'datastore',
      'pool',
      'dataset',
      'pbs',
      'pmg',
    ];

    types.forEach((type) => {
      const resource = createResource({ type });
      expect(resource.type).toBe(type);
    });
  });

  it('supports hierarchy with parentId and clusterId', () => {
    const vm = createResource({
      type: 'vm',
      parentId: 'node-1',
      clusterId: 'pve-cluster-1',
    });

    expect(vm.parentId).toBe('node-1');
    expect(vm.clusterId).toBe('pve-cluster-1');
  });

  it('supports tags and labels', () => {
    const resource = createResource({
      tags: ['production', 'web'],
      labels: { env: 'prod', role: 'frontend' },
    });

    expect(resource.tags).toEqual(['production', 'web']);
    expect(resource.labels).toEqual({ env: 'prod', role: 'frontend' });
  });

  it('supports identity for deduplication', () => {
    const resource = createResource({
      identity: {
        hostname: 'server-1',
        machineId: 'abc-123',
        ips: ['192.168.1.10', '10.0.0.5'],
      },
    });

    expect(resource.identity?.hostname).toBe('server-1');
    expect(resource.identity?.machineId).toBe('abc-123');
    expect(resource.identity?.ips).toHaveLength(2);
  });

  it('supports platformData for type-specific data', () => {
    const dockerContainer = createResource({
      type: 'app-container',
      platformData: {
        image: 'nginx:latest',
        health: 'healthy',
        restartCount: 0,
        ports: [{ hostPort: 8080, containerPort: 80 }],
      },
    });

    expect((dockerContainer.platformData as any).image).toBe('nginx:latest');
  });

  it('supports policy metadata and aiSafeSummary', () => {
    const resource = createResource({
      policy: {
        sensitivity: 'restricted',
        routing: {
          scope: 'local-only',
          redact: ['hostname', 'ip-address', 'platform-id', 'alias'],
        },
      },
      aiSafeSummary: 'virtual machine resource; status running; local-only context',
    });

    expect(resource.policy?.sensitivity).toBe('restricted');
    expect(resource.policy?.routing.scope).toBe('local-only');
    expect(resource.policy?.routing.redact).toContain('hostname');
    expect(resource.aiSafeSummary).toContain('local-only context');
  });

  it('pins the platformAdmission aggregation the resource list contract publishes', () => {
    // The backend answers which primary platform pages an estate admits, so the
    // app shell does not have to classify a full-state payload to build its
    // navigation. This pins the wire shape the shell will read; the field names
    // are the contract, and a rename here is a navigation regression.
    const aggregations = {
      platformAdmission: {
        proxmox: true,
        docker: false,
        kubernetes: false,
        truenas: true,
        vmware: false,
        // A provider-owned host reports through the agent source, so this stays
        // false unless a genuine Pulse agent or an availability check exists.
        standalone: false,
      },
    };

    expect(Object.keys(aggregations.platformAdmission).sort()).toEqual([
      'docker',
      'kubernetes',
      'proxmox',
      'standalone',
      'truenas',
      'vmware',
    ]);
    expect(aggregations.platformAdmission.standalone).toBe(false);
    expect(aggregations.platformAdmission.truenas).toBe(true);
  });
});
