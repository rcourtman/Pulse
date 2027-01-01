import { describe, expect, it } from 'vitest';
import type { State } from '@/types/api';
import type { Resource, ResourceStatus } from '@/types/resource';
import { resolveStoragePlatformFamily } from '@/features/storageBackups/storageAdapterCore';
import { buildStorageRecords } from '@/features/storageBackups/storageAdapters';
import {
  getStoragePoolStateIndicator,
  getStoragePoolStateTextClass,
} from '@/features/storageBackups/rowPresentation';
import { buildStoragePoolDetailConfigRows } from '@/features/storageBackups/storagePoolDetailPresentation';
import { getStoragePoolDrawerFacts } from '@/features/storageBackups/storagePoolDrawerPresentation';
import { getStorageRecordStats } from '@/features/storageBackups/recordPresentation';

const baseState = (overrides: Partial<State> = {}): State => ({
  connectedInfrastructure: [],
  metrics: [],
  performance: {
    apiCallDuration: {},
    lastPollDuration: 0,
    pollingStartTime: '',
    totalApiCalls: 0,
    failedApiCalls: 0,
    cacheHits: 0,
    cacheMisses: 0,
  },
  connectionHealth: {},
  stats: { startTime: '', uptime: 0, pollingCycles: 0, webSocketClients: 0, version: 'dev' },
  activeAlerts: [],
  recentlyResolved: [],
  lastUpdate: 0,
  resources: [],
  ...overrides,
  pveTagColors: overrides.pveTagColors ?? {},
  pveTagStyles: overrides.pveTagStyles ?? {},
});

const makeResourceStorage = (overrides: Partial<Resource> = {}): Resource =>
  ({
    id: 'resource-storage-1',
    type: 'storage',
    name: 'local-zfs',
    displayName: 'local-zfs',
    platformId: 'cluster-a',
    platformType: 'proxmox-pve',
    sourceType: 'api',
    status: 'online',
    disk: { current: 40, total: 1000, used: 400, free: 600 },
    lastSeen: 1731000000000,
    platformData: {
      type: 'zfspool',
      node: 'pve1',
      instance: 'cluster-a',
      shared: false,
    },
    ...overrides,
  }) as Resource;

describe('storageAdapters', () => {
  it('derives storage platform families from the governed platform manifest', () => {
    expect(resolveStoragePlatformFamily('docker')).toBe('container');
    expect(resolveStoragePlatformFamily('vmware-vsphere')).toBe('virtualization');
    expect(resolveStoragePlatformFamily('aws')).toBe('cloud');
  });

  it('returns no records when unified resources are absent', () => {
    const state = baseState();
    const records = buildStorageRecords({ state, resources: [] });
    expect(records).toHaveLength(0);
  });

  it('shows storage switched off in Proxmox as disabled, not offline', () => {
    const [record] = buildStorageRecords({
      state: baseState(),
      resources: [
        makeResourceStorage({
          status: 'unknown',
          disk: undefined,
          storage: { type: 'nfs', shared: true, enabled: false },
        }),
      ],
    });
    expect(record.health).toBe('unknown');
    expect(getStoragePoolStateIndicator(record)).toEqual({ variant: 'muted', label: 'Disabled' });
    expect(getStoragePoolStateTextClass(record)).toBe('text-base-content');
  });

  it.each([
    ['unknown', false, 'Disabled'],
    ['offline', true, 'Offline'],
  ] as const)('does not let an ONLINE pool hide %s storage', (status, enabled, label) => {
    const [record] = buildStorageRecords({
      state: baseState(),
      resources: [
        makeResourceStorage({
          status,
          storage: {
            type: 'zfspool',
            enabled,
            zfsPool: {
              name: 'rpool',
              state: 'ONLINE',
              status: '',
              scan: 'none',
              readErrors: 0,
              writeErrors: 0,
              checksumErrors: 0,
              devices: [],
            },
          },
        }),
      ],
    });
    expect(getStoragePoolStateIndicator(record).label).toBe(label);
  });

  it('carries failed-poll freshness into the storage presentation record', () => {
    const records = buildStorageRecords({
      state: baseState(),
      resources: [
        makeResourceStorage({
          sourceStatus: {
            proxmox: {
              status: 'stale',
              lastSeen: '2026-08-25T18:00:00Z',
              error: 'Datastore.Audit permission denied',
            },
          },
        }),
      ],
    });

    expect(records[0]).toMatchObject({
      observedAt: 1731000000000,
      health: 'warning',
      freshness: 'stale',
      freshnessError: 'Datastore.Audit permission denied',
    });
  });

  it('derives stale freshness from backend telemetry_stale health and platformData.sourceStatus without downgrading critical/offline health', () => {
    const records = buildStorageRecords({
      state: baseState(),
      resources: [
        makeResourceStorage({
          id: 'health-stale',
          name: 'health-stale-pool',
          status: 'online',
          health: {
            verdict: 'stale',
            reasons: [{ code: 'telemetry_stale', detail: '14m' }],
          },
        }),
        makeResourceStorage({
          id: 'platform-data-stale',
          name: 'platform-stale-pool',
          status: 'offline',
          platformData: {
            type: 'zfspool',
            node: 'pve1',
            instance: 'cluster-a',
            shared: false,
            sourceStatus: {
              proxmox: { status: 'error', error: 'PVE API timed out' },
            },
          },
        }),
        makeResourceStorage({
          id: 'availability-only-stale',
          name: 'availability-pool',
          status: 'online',
          sourceStatus: {
            availability: { status: 'error', error: 'probe failed' },
            proxmox: { status: 'online' },
          },
        }),
      ],
    });

    expect(records.find((r) => r.id === 'health-stale')).toMatchObject({
      health: 'warning',
      freshness: 'stale',
      freshnessError: 'No report for 14m',
    });
    expect(records.find((r) => r.id === 'platform-data-stale')).toMatchObject({
      health: 'offline',
      freshness: 'stale',
      freshnessError: 'PVE API timed out',
    });
    expect(records.find((r) => r.id === 'availability-only-stale')).toMatchObject({
      health: 'healthy',
      freshness: 'fresh',
    });
  });

  it('preserves stale freshness and warning promotion when merging duplicate storage records', () => {
    const records = buildStorageRecords({
      state: baseState(),
      resources: [
        makeResourceStorage({
          id: 'dup-fresh',
          name: 'shared-zfs',
          status: 'online',
          incidentPriority: 2,
          sourceStatus: { proxmox: { status: 'online' } },
        }),
        makeResourceStorage({
          id: 'dup-stale',
          name: 'shared-zfs',
          status: 'online',
          incidentPriority: 0,
          sourceStatus: {
            proxmox: { status: 'stale', error: 'Collection stalled' },
          },
        }),
      ],
    });

    expect(records).toHaveLength(1);
    expect(records[0]).toMatchObject({
      health: 'warning',
      freshness: 'stale',
      freshnessError: 'Collection stalled',
    });
  });

  it('prefers enriched storage metadata over platformData inference', () => {
    const enriched = {
      ...makeResourceStorage({
        platformData: {
          type: 'dir',
          node: 'pve1',
          instance: 'cluster-a',
          content: 'images',
          shared: true,
        },
      }),
      storage: {
        type: 'rbd',
        content: '',
        contentTypes: ['images', 'rootdir'],
        shared: false,
        isCeph: true,
        isZfs: false,
      },
    } as Resource;

    const records = buildStorageRecords({ state: baseState(), resources: [enriched] });

    expect(records).toHaveLength(1);
    expect(records[0].details?.type).toBe('rbd');
    expect(records[0].details?.content).toBe('images,rootdir');
    expect(records[0].details?.shared).toBe(false);
    expect(records[0].details?.isCeph).toBe(true);
    expect(records[0].category).toBe('pool');
    expect(records[0].capabilities).toContain('replication');
  });

  it('preserves parent node labels and node hints for storage resources', () => {
    const records = buildStorageRecords({
      state: baseState(),
      resources: [
        makeResourceStorage({
          id: 'resource-storage-parent-name',
          parentId: 'agent-123',
          parentName: 'pve1',
          platformData: {
            type: 'dir',
            proxmox: { nodeName: 'pve1' },
          },
        }),
      ],
    });

    expect(records).toHaveLength(1);
    expect(records[0].location.label).toBe('pve1');
    expect(records[0].details?.node).toBe('pve1');
    expect(records[0].details?.parentName).toBe('pve1');
    expect(records[0].details?.nodeHints).toEqual(
      expect.arrayContaining(['pve1', 'agent-123', 'cluster-a']),
    );
  });

  it('presents a node override while retaining native storage routing hints', () => {
    const records = buildStorageRecords({
      state: baseState(),
      resources: [
        makeResourceStorage({
          id: 'resource-storage-custom-node',
          parentId: 'production-pve1',
          parentName: 'Render East',
          platformData: {
            type: 'dir',
            proxmox: {
              nodeIdentity: 'production-pve1',
              nodeName: 'pve1',
              nodeAliases: ['pve-old'],
              nodeDisplayName: 'Render East',
            },
          },
        }),
      ],
    });

    expect(records).toHaveLength(1);
    expect(records[0].location.label).toBe('Render East');
    expect(records[0].details?.node).toBe('pve1');
    expect(records[0].details?.nodeHints).toEqual(
      expect.arrayContaining(['Render East', 'pve1', 'pve-old', 'production-pve1']),
    );
  });

  it('collapses duplicate resource records by canonical identity and merges capabilities/details', () => {
    const resources: Resource[] = [
      makeResourceStorage({
        id: 'resource-storage-a',
        status: 'online',
        disk: { current: 40, total: 1000, used: 400, free: 600 },
        platformData: {
          type: 'zfspool',
          node: 'pve1',
          instance: 'cluster-a',
          shared: false,
        },
      }),
      makeResourceStorage({
        id: 'resource-storage-b',
        status: 'online',
        disk: { current: 55, total: 1000, used: 550, free: 450 },
        platformData: {
          type: 'zfspool',
          node: 'pve1',
          instance: 'cluster-a',
          shared: false,
        },
        storage: {
          type: 'zfspool',
          // Add a capability-bearing hint to ensure merge doesn't duplicate entries
          isZfs: true,
        } as any,
      }),
    ];

    const records = buildStorageRecords({ state: baseState(), resources });

    expect(records).toHaveLength(1);
    expect(records[0].id).toBe('resource-storage-a');
    expect(records[0].source.origin).toBe('resource');
    expect(records[0].health).toBe('healthy');
    expect(records[0].capacity.usedBytes).toBe(400);
    expect(records[0].details?.shared).toBe(false);
    expect(
      records[0].capabilities.filter((capability) => capability === 'compression'),
    ).toHaveLength(1);
  });

  it.each(['pve1', 'cluster'])(
    'preserves namesake PVE pools at the same %s location in different storage instances',
    (node) => {
      const pool = (id: string, instance: string, status: ResourceStatus, used: number) =>
        makeResourceStorage({
          id,
          status,
          disk: { current: used / 10, total: 1000, used, free: 1000 - used },
          proxmox: { instance, nodeName: node, sourceId: id },
          platformData: { type: 'zfspool', shared: node === 'cluster' },
        });
      const healthy = pool('pool-east', 'east', 'online', 200);
      const offline = pool('pool-west', 'west', 'offline', 700);
      const duplicate = pool('pool-east-copy', 'east', 'online', 200);

      const records = buildStorageRecords({
        state: baseState(),
        resources: [healthy, duplicate, offline],
      });

      expect(records).toMatchObject([
        { id: 'pool-east', health: 'healthy', capacity: { usedBytes: 200 } },
        { id: 'pool-west', health: 'offline', capacity: { usedBytes: 700 } },
      ]);
      expect(getStorageRecordStats(records)).toMatchObject({
        totalBytes: 2000,
        usedBytes: 900,
        byHealth: { healthy: 1, offline: 1 },
      });
    },
  );

  it.each(['truenas', 'unraid'] as const)(
    'keeps the pools of two %s servers that share a name',
    (platformType) => {
      const pool = (id: string, parentId: string, status: ResourceStatus, used: number) =>
        makeResourceStorage({
          id,
          name: 'tank',
          displayName: 'tank',
          platformType,
          platformId: 'tank',
          parentId,
          parentName: 'nas',
          status,
          disk: { current: used / 10, total: 1000, used, free: 1000 - used },
          storage: { type: 'zfs-pool', platform: platformType, topology: 'pool' },
          platformData: {},
        });

      const records = buildStorageRecords({
        state: baseState(),
        resources: [
          pool('storage-a', 'agent-a', 'online', 200),
          pool('storage-b', 'agent-b', 'offline', 700),
        ],
      });

      expect(records).toMatchObject([
        { id: 'storage-a', health: 'healthy', capacity: { usedBytes: 200 } },
        { id: 'storage-b', health: 'offline', capacity: { usedBytes: 700 } },
      ]);
      expect(getStorageRecordStats(records)).toMatchObject({ totalBytes: 2000, usedBytes: 900 });
    },
  );

  it('counts shared datastores with the same name in two vCenters once each', () => {
    const datastore = (id: string, connectionId: string, host: string, used: number) =>
      makeResourceStorage({
        id,
        name: 'nfs-backup',
        displayName: 'nfs-backup',
        platformType: 'vmware-vsphere',
        platformId: 'nfs-backup',
        disk: { current: used / 10, total: 1000, used, free: 1000 - used },
        storage: {
          type: 'nfs',
          platform: 'vmware-vsphere',
          topology: 'datastore',
          shared: true,
          nodes: [host],
        },
        vmware: { entityType: 'datastore', connectionId, managedObjectId: 'datastore-11' },
        platformData: {},
      });

    const records = buildStorageRecords({
      state: baseState(),
      resources: [
        datastore('storage-a', 'vc-1', 'esxi-01.london.example', 200),
        datastore('storage-b', 'vc-2', 'esxi-01.paris.example', 700),
      ],
    });

    expect(records).toHaveLength(2);
    expect(getStorageRecordStats(records)).toMatchObject({ totalBytes: 2000, usedBytes: 900 });
  });

  it('keeps records separate when canonical identities differ', () => {
    const resources: Resource[] = [
      makeResourceStorage({
        id: 'resource-storage-a',
        name: 'local-zfs',
        platformData: {
          type: 'zfspool',
          node: 'pve1',
          instance: 'cluster-a',
          shared: false,
        },
      }),
      makeResourceStorage({
        id: 'resource-storage-b',
        name: 'local-zfs-2',
        platformData: {
          type: 'zfspool',
          node: 'pve2',
          instance: 'cluster-a',
          shared: false,
        },
      }),
    ];

    const records = buildStorageRecords({ state: baseState(), resources });

    expect(records).toHaveLength(2);
    expect(new Set(records.map((record) => record.name))).toEqual(
      new Set(['local-zfs', 'local-zfs-2']),
    );
  });

  it('maps a TrueNAS pool to StorageRecord with zfs metadata and healthy health', () => {
    const truenasPool = {
      ...makeResourceStorage({
        id: 'truenas-pool-1',
        name: 'tank',
        displayName: 'tank',
        platformId: 'truenas-1',
        platformType: 'truenas',
        status: 'online',
        tags: ['truenas', 'pool', 'zfs', 'health:online'],
        disk: { current: 42, total: 2000, used: 840, free: 1160 },
      }),
      storage: {
        type: 'zfs-pool',
        isZfs: true,
      },
    } as Resource;

    const records = buildStorageRecords({ state: baseState(), resources: [truenasPool] });

    expect(records).toHaveLength(1);
    expect(records[0].health).toBe('healthy');
    expect(records[0].details?.type).toBe('zfs-pool');
    expect(records[0].details?.isZfs).toBe(true);
  });

  it('maps a TrueNAS degraded pool to warning health', () => {
    const truenasPoolDegraded = {
      ...makeResourceStorage({
        id: 'truenas-pool-2',
        name: 'tank-degraded',
        displayName: 'tank-degraded',
        platformId: 'truenas-1',
        platformType: 'truenas',
        status: 'warning' as Resource['status'],
        tags: ['truenas', 'pool', 'zfs', 'health:degraded'],
      }),
      storage: {
        type: 'zfs-pool',
        isZfs: true,
      },
    } as Resource;

    const records = buildStorageRecords({ state: baseState(), resources: [truenasPoolDegraded] });

    expect(records).toHaveLength(1);
    expect(records[0].health).toBe('warning');
    expect(records[0].details?.type).toBe('zfs-pool');
    expect(records[0].details?.isZfs).toBe(true);
  });

  it('maps a TrueNAS faulted pool to critical or offline health', () => {
    const truenasPoolFaulted = {
      ...makeResourceStorage({
        id: 'truenas-pool-3',
        name: 'tank-faulted',
        displayName: 'tank-faulted',
        platformId: 'truenas-1',
        platformType: 'truenas',
        status: 'offline',
        tags: ['truenas', 'pool', 'zfs', 'health:faulted'],
      }),
      storage: {
        type: 'zfs-pool',
        isZfs: true,
      },
    } as Resource;

    const records = buildStorageRecords({ state: baseState(), resources: [truenasPoolFaulted] });

    expect(records).toHaveLength(1);
    expect(['critical', 'offline']).toContain(records[0].health);
    expect(records[0].details?.type).toBe('zfs-pool');
    expect(records[0].details?.isZfs).toBe(true);
  });

  it('keeps Unraid no-parity as protection metadata instead of degraded storage health', () => {
    const records = buildStorageRecords({
      state: baseState(),
      resources: [
        makeResourceStorage({
          id: 'tower-array',
          name: 'Tower Array',
          platformId: 'tower',
          platformType: 'unraid',
          status: 'degraded',
          incidentSeverity: 'warning',
          storage: {
            type: 'unraid-array',
            platform: 'unraid',
            topology: 'array',
            protection: 'none',
            protectionReduced: true,
            protectionSummary: 'Unraid array is running without parity protection',
            arrayState: 'STARTED',
            risk: {
              level: 'warning',
              reasons: [
                {
                  code: 'unraid_no_parity',
                  severity: 'warning',
                  summary: 'Unraid array is running without parity protection',
                },
              ],
            },
          },
        } as Partial<Resource>),
      ],
    });

    expect(records[0].health).toBe('healthy');
    expect(records[0].issueLabel).toBe('Healthy');
    expect(records[0].protectionLabel).toBe('No parity');
    expect(records[0].details?.status).toBe('STARTED');
  });

  it('maps a TrueNAS dataset with mounted state and zfs metadata', () => {
    const truenasDataset = {
      ...makeResourceStorage({
        id: 'truenas-dataset-1',
        name: 'tank/ds1',
        displayName: 'tank/ds1',
        platformId: 'truenas-1',
        platformType: 'truenas',
        tags: ['truenas', 'dataset', 'zfs', 'state:mounted'],
      }),
      storage: {
        type: 'zfs-dataset',
        isZfs: true,
      },
    } as Resource;

    const records = buildStorageRecords({ state: baseState(), resources: [truenasDataset] });

    expect(records).toHaveLength(1);
    expect(records[0].details?.type).toBe('zfs-dataset');
    expect(records[0].details?.isZfs).toBe(true);
  });

  it('maps canonical posture, impact, and action fields from unified resources', () => {
    const records = buildStorageRecords({
      state: baseState(),
      resources: [
        makeResourceStorage({
          id: 'pbs-datastore-1',
          type: 'datastore',
          name: 'pbs-fast',
          platformId: 'pbs-1',
          platformType: 'proxmox-pbs',
          parentId: 'pbs-parent-1',
          parentName: 'pbs01',
          status: 'degraded',
          incidentCategory: 'recoverability',
          incidentSeverity: 'critical',
          incidentPriority: 95,
          incidentLabel: 'Backup Coverage At Risk',
          incidentSummary: 'Datastore is unavailable to backup jobs.',
          incidentImpactSummary: 'Puts backups for 3 protected workloads at risk.',
          incidentAction: 'Restore backup target health immediately',
          storage: {
            type: 'pbs',
            platform: 'pbs',
            topology: 'datastore',
            protection: 'backup',
            protectionReduced: true,
            protectionSummary: 'Backup target unavailable',
            postureSummary: 'Recoverability degraded',
            riskSummary: 'Datastore unavailable',
          },
          pbs: {
            protectedWorkloadCount: 3,
            affectedDatastoreCount: 1,
            protectedWorkloadSummary: '3 protected workloads',
          },
        }),
      ],
    });

    expect(records).toHaveLength(1);
    expect(records[0].platformLabel).toBe('PBS');
    expect(records[0].hostLabel).toBe('pbs01');
    expect(records[0].topologyLabel).toBe('Datastore');
    expect(records[0].protectionLabel).toBe('Backup target unavailable');
    expect(records[0].issueLabel).toBe('Backup Coverage At Risk');
    expect(records[0].issueSummary).toBe('Datastore is unavailable to backup jobs.');
    expect(records[0].impactSummary).toBe('Puts backups for 3 protected workloads at risk.');
    expect(records[0].actionSummary).toBe('Restore backup target health immediately');
    expect(records[0].incidentPriority).toBe(95);
    expect(records[0].protectedWorkloadCount).toBe(3);
    expect(records[0].details?.platformLabel).toBe('PBS');
    expect(records[0].details?.protectionReduced).toBe(true);
  });

  it.each([
    ['not_mounted', 'Not mounted'],
    ['maintenance', 'In maintenance'],
  ])('names a PBS datastore closed as %s', (datastoreState, label) => {
    const [record] = buildStorageRecords({
      state: baseState(),
      resources: [
        makeResourceStorage({
          id: 'pbs-datastore-1',
          name: 'archive',
          platformType: 'proxmox-pbs',
          status: 'warning' as ResourceStatus,
          disk: undefined,
          storage: { type: 'pbs-datastore', platform: 'pbs', datastoreState },
        }),
      ],
    });

    expect(getStoragePoolStateIndicator(record)).toEqual({ variant: 'warning', label });
    expect(getStoragePoolStateTextClass(record)).toContain('amber');
    expect(buildStoragePoolDetailConfigRows(record)).toContainEqual({
      label: 'Status',
      value: label,
    });
    // It stays among the warnings when the page is filtered.
    expect(record.health).toBe('warning');
  });

  it('says the capacity of an S3 PBS datastore is its local cache', () => {
    const [record] = buildStorageRecords({
      state: baseState(),
      resources: [
        makeResourceStorage({
          platformType: 'proxmox-pbs',
          disk: { current: 40, used: 400, free: 600, total: 1000 },
          storage: { type: 'pbs-datastore', platform: 'pbs', backendType: 's3' },
        }),
      ],
    });

    expect(buildStoragePoolDetailConfigRows(record)).toContainEqual({
      label: 'Capacity',
      value: 'Local cache, not the S3 bucket',
    });
    expect(getStoragePoolDrawerFacts(record)).toContain('400 B of 1000 B local cache used');
  });

  it('prefers the owning node over raw resource ids for unnamed backup repositories', () => {
    const records = buildStorageRecords({
      state: baseState(),
      resources: [
        makeResourceStorage({
          id: 'pve-pbs-storage',
          name: 'backup-vault-a',
          parentId: 'agent-0b42c3198bcaa645',
          parentName: undefined,
          platformData: {
            type: 'pbs',
            node: 'pve1',
            instance: 'cluster-a',
            shared: true,
          },
          storage: {
            type: 'pbs',
            topology: 'datastore',
            protection: 'backup',
          } as Resource['storage'],
        }),
      ],
    });

    expect(records).toHaveLength(1);
    expect(records[0].hostLabel).toBe('pve1');
  });

  it('labels a poller-merged shared storage as shared with its node count', () => {
    const records = buildStorageRecords({
      state: baseState(),
      resources: [
        makeResourceStorage({
          id: 'cluster-a-cluster-nfs-iso',
          name: 'nfs-iso',
          parentName: 'cluster',
          platformData: { type: 'nfs', node: 'cluster', instance: 'cluster-a', shared: true },
          storage: {
            type: 'nfs',
            shared: true,
            nodes: ['pve1', 'pve2', 'pve3'],
          } as Resource['storage'],
        }),
        makeResourceStorage({
          id: 'pve2-local-lvm',
          name: 'local-lvm',
          parentName: 'pve2',
          platformData: { type: 'lvmthin', node: 'pve2', instance: 'cluster-a', shared: false },
          storage: { type: 'lvmthin', shared: false } as Resource['storage'],
        }),
      ],
    });

    // The poller folds a shared storage into one entry on the synthetic
    // "cluster" node; a node-local storage keeps its node name.
    expect(records.map((record) => record.hostLabel)).toEqual(['Shared · 3 nodes', 'pve2']);
    expect(records.map((record) => record.topologyLabel)).toEqual(['NFS', 'LVM-Thin']);
  });

  it('keeps dependency impact separate from healthy storage primary issues', () => {
    const records = buildStorageRecords({
      state: baseState(),
      resources: [
        makeResourceStorage({
          id: 'storage-with-consumers',
          name: 'storage1',
          status: 'online',
          storage: {
            type: 'zfspool',
            platform: 'proxmox-pve',
            topology: 'pool',
            consumerCount: 2,
            consumerImpactSummary: 'Affects 2 dependent resources: pulse, tailscale-pve3',
            postureSummary: 'Affects 2 dependent resources: pulse, tailscale-pve3',
          },
        }),
      ],
    });

    expect(records).toHaveLength(1);
    expect(records[0].health).toBe('healthy');
    expect(records[0].issueLabel).toBe('Healthy');
    expect(records[0].issueSummary).toBe('');
    expect(records[0].impactSummary).toBe('Affects 2 dependent resources: pulse, tailscale-pve3');
  });

  it('maps VMware datastores as shared storage inventory instead of backup repositories', () => {
    const records = buildStorageRecords({
      state: baseState(),
      resources: [
        makeResourceStorage({
          id: 'vmware-datastore-1',
          name: 'shared-vmfs',
          displayName: 'shared-vmfs',
          platformId: 'datastore-11',
          platformType: 'vmware-vsphere',
          sourceType: 'api',
          parentId: '',
          parentName: '',
          storage: {
            type: 'vmfs',
            platform: 'vmware-vsphere',
            topology: 'datastore',
            shared: true,
            nodes: ['esxi-01.lab.local', 'esxi-02.lab.local'],
          },
          vmware: {
            entityType: 'datastore',
            connectionId: 'vc-1',
            connectionName: 'vc.lab.local',
            datastoreAccessible: true,
            multipleHostAccess: true,
          },
          platformData: {
            sources: ['vmware-vsphere'],
          },
        }),
      ],
    });

    expect(records).toHaveLength(1);
    expect(records[0].category).toBe('datastore');
    expect(records[0].platformLabel).toBe('vSphere');
    expect(records[0].topologyLabel).toBe('Datastore');
    expect(records[0].protectionLabel).toBe('Healthy');
    expect(records[0].location.label).toBe('esxi-01.lab.local');
    expect(records[0].location.scope).toBe('cluster');
    expect(records[0].capabilities).toEqual(
      expect.arrayContaining(['capacity', 'health', 'multi-node']),
    );
    expect(records[0].capabilities).not.toEqual(
      expect.arrayContaining(['backup-repository', 'deduplication', 'namespaces']),
    );
    expect(records[0].details?.platform).toBe('vmware-vsphere');
    expect(records[0].details?.topology).toBe('datastore');
  });

  it('normalizes storage source and platform keys to canonical v6 platform types', () => {
    const records = buildStorageRecords({
      state: baseState(),
      resources: [
        makeResourceStorage({
          id: 'pbs-datastore-1',
          type: 'datastore',
          name: 'archive',
          platformId: 'pbs-1',
          platformType: 'proxmox-pbs',
          storage: {
            type: 'pbs',
            platform: 'pbs',
            topology: 'datastore',
          },
        }),
        makeResourceStorage({
          id: 'pve-storage-1',
          name: 'local-zfs',
          platformId: 'cluster-a',
          platformType: 'proxmox-pve',
          storage: {
            type: 'zfspool',
            platform: 'proxmox',
            topology: 'pool',
          } as any,
        }),
      ],
    });

    expect(records).toHaveLength(2);

    const byName = new Map(records.map((record) => [record.name, record]));
    expect(byName.get('archive')?.source.platform).toBe('proxmox-pbs');
    expect(byName.get('archive')?.platformKey).toBe('proxmox-pbs');
    expect(byName.get('archive')?.platformLabel).toBe('PBS');

    expect(byName.get('local-zfs')?.source.platform).toBe('proxmox-pve');
    expect(byName.get('local-zfs')?.platformKey).toBe('proxmox-pve');
    expect(byName.get('local-zfs')?.platformLabel).toBe('PVE');
  });

  it('preserves canonical storage metrics targets across merged duplicate records', () => {
    const records = buildStorageRecords({
      state: baseState(),
      resources: [
        makeResourceStorage({
          id: 'resource-storage-raw',
          name: 'tank',
          platformId: 'truenas-1',
          platformType: 'truenas',
          incidentPriority: 80,
          incidentLabel: 'Protection Reduced',
          status: 'degraded',
          platformData: {
            type: 'zfs-pool',
            node: 'truenas01',
            shared: false,
          },
          storage: {
            type: 'zfs-pool',
            isZfs: true,
          },
        }),
        makeResourceStorage({
          id: 'resource-storage-canonical',
          name: 'tank',
          platformId: 'truenas-1',
          platformType: 'truenas',
          status: 'online',
          metricsTarget: {
            resourceType: 'storage',
            resourceId: 'pool:tank',
          },
          platformData: {
            type: 'zfs-pool',
            node: 'truenas01',
            shared: false,
          },
          storage: {
            type: 'zfs-pool',
            isZfs: true,
          },
        }),
      ],
    });

    expect(records).toHaveLength(1);
    expect(records[0].metricsTarget).toEqual({
      resourceType: 'storage',
      resourceId: 'pool:tank',
    });
    expect(records[0].refs?.resourceId).toBe('pool:tank');
  });

  it('carries the full ZFS pool payload from storage meta into record details', () => {
    const zfsPool = {
      name: 'rpool',
      state: 'DEGRADED',
      status: 'Degraded',
      scan: 'resilver in progress',
      readErrors: 0,
      writeErrors: 0,
      checksumErrors: 2,
      devices: [
        {
          name: 'sda2',
          type: 'disk',
          state: 'ONLINE',
          readErrors: 0,
          writeErrors: 0,
          checksumErrors: 0,
        },
        {
          name: 'sdb2',
          type: 'disk',
          state: 'FAULTED',
          readErrors: 3,
          writeErrors: 0,
          checksumErrors: 0,
        },
      ],
    };
    const state = baseState();
    const records = buildStorageRecords({
      state,
      resources: [
        makeResourceStorage({
          storage: {
            type: 'zfspool',
            isZfs: true,
            zfsPool,
          } as Resource['storage'],
        }),
      ],
    });

    expect(records).toHaveLength(1);
    expect(records[0].details?.zfsPool).toEqual(zfsPool);
  });

  it('labels a TrueNAS pool by its vdev layout while keeping the pool discriminator', () => {
    // Regression guard for 599c8e634: the layout must ride in `vdevLayout`, not
    // in `topology`. `topology` identifies the resource as a pool; publishing a
    // layout there dropped every pool off the TrueNAS page on real hardware.
    const state = baseState();
    const records = buildStorageRecords({
      state,
      resources: [
        makeResourceStorage({
          storage: {
            type: 'zfs-pool',
            isZfs: true,
            platform: 'truenas',
            topology: 'pool',
            vdevLayout: 'mirror',
          } as Resource['storage'],
        }),
      ],
    });

    expect(records).toHaveLength(1);
    expect(records[0].topologyLabel).toBe('Mirror');
  });

  it('falls back to the topology discriminator when no vdev layout is reported', () => {
    const state = baseState();
    const records = buildStorageRecords({
      state,
      resources: [
        makeResourceStorage({
          storage: {
            type: 'zfs-pool',
            isZfs: true,
            platform: 'truenas',
            topology: 'pool',
          } as Resource['storage'],
        }),
      ],
    });

    expect(records).toHaveLength(1);
    expect(records[0].topologyLabel).toBe('Pool');
  });

  it('distinguishes collection failures from stale sources and preserves collection precedence across merges', () => {
    const state = baseState();
    const staleAt = '2026-12-10T07:00:00Z';
    const failedAt = '2026-12-10T07:45:00Z';

    const records = buildStorageRecords({
      state,
      resources: [
        makeResourceStorage({
          id: 'pool-stale',
          name: 'archive',
          platformData: { type: 'zfspool', node: 'pve-stale', shared: false },
          sourceStatus: {
            proxmox: { status: 'stale', lastSeen: staleAt },
          },
        }),
        makeResourceStorage({
          id: 'pool-failed',
          name: 'fast-nvme',
          platformData: { type: 'zfspool', node: 'pve-failed', shared: false },
          sourceStatus: {
            agent: { status: 'stale', lastSeen: staleAt },
            proxmox: { status: 'unauthorized', lastSeen: failedAt, error: '401 Unauthorized' },
          },
        }),
        makeResourceStorage({
          id: 'resource-merge-preferred-stale',
          name: 'shared-zfs',
          platformId: 'truenas-merge',
          platformType: 'truenas',
          incidentPriority: 50,
          platformData: { type: 'zfs-pool', node: 'truenas-01', shared: false },
          storage: { type: 'zfs-pool', isZfs: true },
          sourceStatus: {
            truenas: { status: 'stale', lastSeen: staleAt },
          },
        }),
        makeResourceStorage({
          id: 'resource-merge-secondary-failed',
          name: 'shared-zfs',
          platformId: 'truenas-merge',
          platformType: 'truenas',
          incidentPriority: 10,
          platformData: { type: 'zfs-pool', node: 'truenas-01', shared: false },
          storage: { type: 'zfs-pool', isZfs: true },
          sourceStatus: {
            truenas: { status: 'error', lastSeen: failedAt, error: 'API connection refused' },
          },
        }),
      ],
    });

    const byName = new Map(records.map((record) => [record.name, record]));
    expect(byName.get('archive')).toMatchObject({
      freshness: 'stale',
      freshnessWarning: 'stale',
    });
    expect(byName.get('fast-nvme')).toMatchObject({
      freshness: 'stale',
      freshnessWarning: 'collection',
      freshnessError: '401 Unauthorized',
      freshnessObservedAt: Date.parse(failedAt),
    });
    expect(byName.get('shared-zfs')).toMatchObject({
      freshness: 'stale',
      freshnessWarning: 'collection',
      freshnessError: 'API connection refused',
    });
  });

  it('preserves and merges storage.aliasIds onto record details', () => {
    const [record] = buildStorageRecords({
      state: baseState(),
      resources: [
        makeResourceStorage({
          id: 'homelab-ceph-pool-bulk',
          name: 'bulk',
          platformId: 'homelab',
          platformData: { type: 'ceph', node: 'cluster', instance: 'homelab', shared: true },
          storage: {
            type: 'ceph',
            isCeph: true,
            shared: true,
            aliasIds: ['agent:homelab-ceph-pool-bulk'],
          },
        }),
        makeResourceStorage({
          id: 'homelab-ceph-pool-bulk-dup',
          name: 'bulk',
          platformId: 'homelab',
          platformData: { type: 'ceph', node: 'cluster', instance: 'homelab', shared: true },
          storage: {
            type: 'ceph',
            isCeph: true,
            shared: true,
            aliasIds: ['legacy-ceph-bulk'],
          },
        }),
      ],
    });
    expect(record.details?.aliasIds).toEqual(['agent:homelab-ceph-pool-bulk', 'legacy-ceph-bulk']);
  });
});
