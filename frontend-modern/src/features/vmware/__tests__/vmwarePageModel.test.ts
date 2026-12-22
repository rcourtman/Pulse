import { describe, expect, it, vi } from 'vitest';
import type { Resource } from '@/types/resource';
import { workloadNodeScopeId } from '@/components/Workloads/workloadTopology';
import {
  VMWARE_TAB_SPECS,
  buildVmwareHealthPosture,
  buildVmwarePageModel,
  filterVmwareActivity,
  filterVmwareDatastores,
  filterVmwareIncidents,
  filterVmwareNetworks,
  filterVmwareVirtualMachines,
  getVmwarePageTabSpecs,
  getVmwareResourceDisplayStatus,
  getVsphereHostWorkloadScope,
  isSingleVmwareVcenter,
  mapVmwareActivityStateBucket,
  mapVmwareDatastoreStatus,
  mapVmwareIncidentSeverity,
  mapVmwareNetworkStatus,
  mapVmwareVirtualMachineStatus,
  summarizeStaleVmwareSources,
} from '../vmwarePageModel';

const makeResource = (resource: Partial<Resource> & Pick<Resource, 'id' | 'type'>): Resource => ({
  name: resource.id,
  displayName: resource.id,
  platformId: 'lab',
  platformType: 'vmware-vsphere',
  sourceType: 'api',
  status: 'online',
  lastSeen: 1_700_000_000_000,
  ...resource,
});

describe('vmwarePageModel', () => {
  it('declares the vSphere section set', () => {
    expect(VMWARE_TAB_SPECS.map((tab) => tab.id)).toEqual([
      'overview',
      'storage',
      'networks',
      'health',
      'activity',
    ]);
    expect(VMWARE_TAB_SPECS.map((tab) => tab.label)).toEqual([
      'Overview',
      'Datastores',
      'Networks',
      'Health',
      'Activity',
    ]);
  });

  it('shows vSphere workflow tabs only when their inventory or signal exists', () => {
    const hostOnlyModel = buildVmwarePageModel([
      makeResource({ id: 'esxi-host-1', type: 'agent' }),
    ]);
    const fullModel = buildVmwarePageModel(
      [
        makeResource({ id: 'esxi-host-1', type: 'agent' }),
        makeResource({
          id: 'datastore-1',
          type: 'storage',
          storage: { topology: 'datastore', platform: 'vmware-vsphere' },
          vmware: { entityType: 'datastore' },
        }),
        makeResource({
          id: 'network-1',
          type: 'network',
          vmware: { entityType: 'network', networkType: 'STANDARD_PORTGROUP' },
        }),
        makeResource({
          id: 'alarm-1',
          type: 'vm',
          incidents: [
            {
              code: 'alarm-1',
              severity: 'warning',
              summary: 'Triggered alarm',
              startedAt: '2026-05-20T00:00:00Z',
            },
          ],
        }),
      ],
      [
        {
          id: 'task-1',
          resourceId: 'esxi-host-1',
          observedAt: '2026-05-20T00:00:00Z',
          sourceType: 'platform_event',
          sourceAdapter: 'vmware_adapter',
          confidence: 'high',
          kind: 'activity',
          metadata: {
            activity_title: 'vCenter task',
            activity_message: 'Task completed',
          },
        },
      ],
    );

    expect(getVmwarePageTabSpecs(hostOnlyModel).map((tab) => tab.id)).toEqual(['overview']);
    expect(getVmwarePageTabSpecs(fullModel).map((tab) => tab.id)).toEqual([
      'overview',
      'storage',
      'networks',
      'health',
      'activity',
    ]);
  });

  it('keeps vSphere workflow tabs visible from scoped facets on partial routes', () => {
    const activeRouteModel = buildVmwarePageModel([
      makeResource({ id: 'esxi-host-1', type: 'agent' }),
    ]);

    expect(
      getVmwarePageTabSpecs(activeRouteModel, {
        typeCounts: { storage: 2, network: 3 },
        incidentCount: 1,
        hasActivityInventory: true,
      }).map((tab) => tab.id),
    ).toEqual(['overview', 'storage', 'networks', 'health', 'activity']);
  });

  it('buckets canonical vSphere hosts, VMs, datastores, and networks', () => {
    const model = buildVmwarePageModel([
      makeResource({ id: 'esxi-host-1', type: 'agent' }),
      makeResource({ id: 'vsphere-vm-1', type: 'vm' }),
      makeResource({
        id: 'datastore-1',
        type: 'storage',
        storage: { topology: 'datastore', platform: 'vmware-vsphere' },
        vmware: { entityType: 'datastore' },
      }),
      makeResource({
        id: 'network-1',
        type: 'network',
        vmware: { entityType: 'network', networkType: 'STANDARD_PORTGROUP' },
      }),
      makeResource({ id: 'legacy-provider-datastore', type: 'datastore' }),
      makeResource({ id: 'pve-vm', type: 'vm', platformType: 'proxmox-pve' }),
    ]);

    expect(model.hosts.map((r) => r.id)).toEqual(['esxi-host-1']);
    expect(model.vms.map((r) => r.id)).toEqual(['vsphere-vm-1']);
    expect(model.datastores.map((r) => r.id)).toEqual(['datastore-1']);
    expect(model.networks.map((r) => r.id)).toEqual(['network-1']);
    expect(model.resources.map((r) => r.id).sort()).toEqual(
      ['datastore-1', 'esxi-host-1', 'network-1', 'vsphere-vm-1'].sort(),
    );
  });

  it('filters vSphere datastores using vCenter datastore metadata', () => {
    const accessible = makeResource({
      id: 'ds-accessible',
      type: 'storage',
      name: 'nvme-primary',
      storage: {
        topology: 'datastore',
        platform: 'vmware-vsphere',
        type: 'vmfs',
        nodes: ['esxi-01.lab.local'],
        consumerCount: 2,
        topConsumers: [{ resourceType: 'vm', name: 'warehouse-api-01' }],
      },
      vmware: {
        entityType: 'datastore',
        datastoreAccessible: true,
        datastoreType: 'VMFS',
        datacenterName: 'Primary DC',
      },
    });
    const inaccessible = makeResource({
      id: 'ds-inaccessible',
      type: 'storage',
      name: 'edge-cold-iscsi',
      status: 'offline',
      storage: { topology: 'datastore', platform: 'vmware-vsphere', nodes: ['esxi-06.lab.local'] },
      vmware: {
        entityType: 'datastore',
        datastoreAccessible: false,
        datastoreType: 'VMFS',
        datacenterName: 'Edge DC',
      },
    });
    const maintenance = makeResource({
      id: 'ds-maintenance',
      type: 'storage',
      name: 'maintenance-nfs',
      storage: { topology: 'datastore', platform: 'vmware-vsphere', nodes: ['esxi-07.lab.local'] },
      vmware: {
        entityType: 'datastore',
        datastoreAccessible: true,
        datastoreType: 'NFS41',
        maintenanceMode: 'IN_MAINTENANCE',
      },
    });

    expect(mapVmwareDatastoreStatus(accessible)).toBe('accessible');
    expect(mapVmwareDatastoreStatus(inaccessible)).toBe('inaccessible');
    expect(mapVmwareDatastoreStatus(maintenance)).toBe('maintenance');
    expect(
      filterVmwareDatastores(
        [accessible, inaccessible, maintenance],
        'warehouse',
        'accessible',
      ).map((resource) => resource.id),
    ).toEqual(['ds-accessible']);
    expect(
      filterVmwareDatastores([accessible, inaccessible, maintenance], 'esxi-06', 'all').map(
        (resource) => resource.id,
      ),
    ).toEqual(['ds-inaccessible']);

    const staleConnection = makeResource({
      id: 'ds-stale-vcenter',
      type: 'storage',
      storage: { topology: 'datastore', platform: 'vmware-vsphere' },
      vmware: { entityType: 'datastore', datastoreAccessible: true },
      platformData: { sourceStatus: { vmware: { status: 'stale' } } },
    });

    expect(getVmwareResourceDisplayStatus(staleConnection)).toBe('degraded');
    expect(mapVmwareDatastoreStatus(staleConnection)).toBe('attention');
    expect(
      filterVmwareDatastores([accessible, staleConnection], '', 'accessible').map(
        (resource) => resource.id,
      ),
    ).toEqual(['ds-accessible']);
    expect(
      filterVmwareDatastores([accessible, staleConnection], '', 'attention').map(
        (resource) => resource.id,
      ),
    ).toEqual(['ds-stale-vcenter']);
  });

  it('filters vSphere networks using vCenter network topology', () => {
    const healthy = makeResource({
      id: 'network-healthy',
      type: 'network',
      name: 'VM Network',
      vmware: {
        entityType: 'network',
        networkType: 'STANDARD_PORTGROUP',
        datacenterName: 'Primary DC',
        networkHostNames: ['esxi-01.lab.local'],
        networkVmNames: ['warehouse-api-01'],
        overallStatus: 'green',
      },
    });
    const attention = makeResource({
      id: 'network-attention',
      type: 'network',
      name: 'Edge Stateful',
      status: 'degraded',
      vmware: {
        entityType: 'network',
        networkType: 'DISTRIBUTED_PORTGROUP',
        datacenterName: 'Edge DC',
        networkHostNames: ['esxi-06.lab.local'],
        networkVmNames: ['mariadb-replica-01'],
        activeAlarmCount: 1,
      },
    });

    expect(mapVmwareNetworkStatus(healthy)).toBe('healthy');
    expect(mapVmwareNetworkStatus(attention)).toBe('attention');
    expect(
      filterVmwareNetworks([healthy, attention], 'warehouse', 'healthy').map(
        (resource) => resource.id,
      ),
    ).toEqual(['network-healthy']);
    expect(
      filterVmwareNetworks([healthy, attention], 'distributed', 'attention').map(
        (resource) => resource.id,
      ),
    ).toEqual(['network-attention']);

    const staleConnection = makeResource({
      id: 'network-stale-vcenter',
      type: 'network',
      vmware: { entityType: 'network', overallStatus: 'green' },
      platformData: { sourceStatus: { 'vmware-vsphere': { status: 'offline' } } },
    });

    expect(mapVmwareNetworkStatus(staleConnection)).toBe('attention');

    const offlineStaleHost = makeResource({
      id: 'esxi-offline-stale',
      type: 'agent',
      status: 'offline',
      sourceStatus: { vmware: { status: 'stale' } },
    });
    expect(getVmwareResourceDisplayStatus(offlineStaleHost)).toBe('offline');

    const recoveredNetwork = makeResource({
      id: 'network-recovered',
      type: 'network',
      vmware: { entityType: 'network', overallStatus: 'green' },
      sourceStatus: { vmware: { status: 'online' } },
      platformData: { sourceStatus: { 'vmware-vsphere': { status: 'stale' } } },
    });
    expect(getVmwareResourceDisplayStatus(recoveredNetwork)).toBe('online');
    expect(mapVmwareNetworkStatus(recoveredNetwork)).toBe('healthy');
  });

  it('filters vSphere VMs using vCenter VM metadata', () => {
    const poweredOn = makeResource({
      id: 'vm-powered-on',
      type: 'vm',
      name: 'warehouse-api-01',
      vmware: {
        entityType: 'vm',
        powerState: 'POWERED_ON',
        runtimeHostName: 'esxi-01.lab.local',
        clusterName: 'Production Cluster',
        resourcePoolName: 'Tier 1',
        guestHostname: 'warehouse-api-01.internal',
        guestIpAddresses: ['10.42.10.21'],
        datastoreNames: ['nvme-primary'],
        hardware: {
          guestOs: 'UBUNTU_64',
          version: 'VMX_20',
          upgradeStatus: 'PENDING',
          bootDevices: [{ type: 'ETHERNET', nic: '4000' }],
        },
      },
    });
    const attention = makeResource({
      id: 'vm-attention',
      type: 'vm',
      name: 'warehouse-db-01',
      status: 'degraded',
      vmware: {
        entityType: 'vm',
        powerState: 'POWERED_ON',
        overallStatus: 'yellow',
        activeAlarmCount: 1,
        activeAlarmSummary: 'Snapshot age warning',
        runtimeHostName: 'esxi-02.lab.local',
      },
    });
    const poweredOff = makeResource({
      id: 'vm-powered-off',
      type: 'vm',
      name: 'cold-archive-01',
      status: 'stopped',
      vmware: {
        entityType: 'vm',
        powerState: 'poweredOff',
        runtimeHostName: 'esxi-03.lab.local',
      },
    });

    expect(mapVmwareVirtualMachineStatus(poweredOn)).toBe('powered-on');
    expect(mapVmwareVirtualMachineStatus(attention)).toBe('attention');
    expect(mapVmwareVirtualMachineStatus(poweredOff)).toBe('powered-off');
    expect(
      filterVmwareVirtualMachines([poweredOn, attention, poweredOff], 'tier 1', 'powered-on').map(
        (resource) => resource.id,
      ),
    ).toEqual(['vm-powered-on']);
    expect(
      filterVmwareVirtualMachines([poweredOn, attention, poweredOff], 'snapshot', 'attention').map(
        (resource) => resource.id,
      ),
    ).toEqual(['vm-attention']);
    expect(
      filterVmwareVirtualMachines([poweredOn, attention, poweredOff], 'esxi-03', 'all').map(
        (resource) => resource.id,
      ),
    ).toEqual(['vm-powered-off']);
    expect(
      filterVmwareVirtualMachines([poweredOn, attention, poweredOff], 'vmx 20', 'all').map(
        (resource) => resource.id,
      ),
    ).toEqual(['vm-powered-on']);

    const staleConnection = makeResource({
      id: 'vm-stale-vcenter',
      type: 'vm',
      vmware: { entityType: 'vm', powerState: 'POWERED_ON' },
      platformData: { sourceStatus: { vmware: { status: 'error' } } },
    });

    expect(mapVmwareVirtualMachineStatus(staleConnection)).toBe('attention');
  });

  it('builds and filters vSphere health signals from resource incidents', () => {
    const hostAlarm = makeResource({
      id: 'host-alarm',
      type: 'agent',
      name: 'esxi-01.lab.local',
      displayName: 'esxi-01.lab.local',
      status: 'degraded',
      vmware: {
        entityType: 'host',
        managedObjectId: 'host-101',
        connectionName: 'lab-vcenter',
        vcenterHost: 'vcsa.lab.local',
        datacenterName: 'Primary DC',
        clusterName: 'Production Cluster',
      },
      incidents: [
        {
          provider: 'vmware',
          nativeId: 'alarm-401',
          code: 'vmware_alarm_state',
          severity: 'critical',
          source: 'vmware',
          summary: 'Host host-101 has VMware alarm Host connection and power state (red)',
          startedAt: '2026-05-21T14:30:00Z',
        },
      ],
    });
    const datastoreHealth = makeResource({
      id: 'datastore-health',
      type: 'storage',
      name: 'edge-cold-iscsi',
      status: 'degraded',
      incidentSeverity: 'yellow',
      incidentCode: 'vmware_health_state',
      incidentSummary: 'Datastore datastore-304 has VMware overall status yellow',
      storage: { topology: 'datastore', platform: 'vmware-vsphere' },
      vmware: {
        entityType: 'datastore',
        managedObjectId: 'datastore-304',
        activeAlarmSummary: 'Datastore usage on disk',
      },
    });

    const rows = buildVmwarePageModel([datastoreHealth, hostAlarm]).incidents;

    expect(mapVmwareIncidentSeverity('red')).toBe('critical');
    expect(mapVmwareIncidentSeverity('yellow')).toBe('warning');
    expect(rows.map((row) => row.id)).toEqual([
      'host-alarm:incident:alarm-401:0',
      'datastore-health:incident:rollup',
    ]);
    expect(rows[0]).toMatchObject({
      resourceName: 'esxi-01.lab.local',
      entityType: 'host',
      managedObjectId: 'host-101',
      severityBucket: 'critical',
      label: 'vSphere Alarm',
    });
    expect(
      filterVmwareIncidents(rows, 'datastore-304', 'warning').map((row) => row.resourceId),
    ).toEqual(['datastore-health']);
    expect(
      filterVmwareIncidents(rows, 'production', 'critical').map((row) => row.resourceId),
    ).toEqual(['host-alarm']);
    expect(filterVmwareIncidents(rows, '', 'attention')).toHaveLength(2);
    expect(buildVmwareHealthPosture(rows)).toEqual({
      critical: 1,
      warning: 1,
      info: 0,
      attention: 2,
      affectedResources: 2,
    });
  });

  it('builds and filters vSphere activity from VMware resource changes', () => {
    const vm = makeResource({
      id: 'vm-201',
      type: 'vm',
      name: 'warehouse-api-01',
      displayName: 'warehouse-api-01',
      canonicalIdentity: {
        primaryId: 'vc-1:vm:vm-201',
        aliases: ['vc-1:vm:vm-201', 'vm-201'],
      },
      vmware: {
        connectionId: 'vc-1',
        entityType: 'vm',
        managedObjectId: 'vm-201',
        connectionName: 'lab-vcenter',
        vcenterHost: 'vcsa.lab.local',
        datacenterName: 'Primary DC',
        clusterName: 'Production Cluster',
      },
    });
    const activityChanges = [
      {
        id: 'activity-task-reconfigure',
        observedAt: '2026-05-21T10:15:00Z',
        occurredAt: '2026-05-21T10:15:00Z',
        resourceId: 'vc-1:vm:vm-201',
        kind: 'activity',
        sourceType: 'platform_event',
        sourceAdapter: 'vmware_adapter',
        confidence: 'high',
        reason: 'Reconfigure virtual machine (error)',
        metadata: {
          activity_type: 'vmware_task',
          activity_native_id: 'task-901',
          activity_title: 'Reconfigure virtual machine',
          activity_state: 'error',
          activity_message: 'Permission denied while reconfiguring VM',
          vmwareConnectionId: 'vc-1',
          vmwareTaskDescription: 'Reconfigure virtual machine CPU reservation',
          vmwareManagedObjectId: 'vm-201',
          vmwareEntityType: 'vm',
        },
      },
      {
        id: 'activity-event-powered-on',
        observedAt: '2026-05-21T10:05:00Z',
        occurredAt: '2026-05-21T10:05:00Z',
        resourceId: 'vc-1:vm:vm-201',
        kind: 'activity',
        sourceType: 'platform_event',
        sourceAdapter: 'vmware_adapter',
        confidence: 'high',
        actor: 'administrator@vsphere.local',
        reason: 'VmPoweredOnEvent',
        metadata: {
          activity_type: 'vmware_event',
          activity_native_id: 'event-501',
          activity_title: 'VmPoweredOnEvent',
          activity_message: 'Virtual machine warehouse-api-01 was powered on',
          vmwareConnectionId: 'vc-1',
          vmwareEventType: 'VmPoweredOnEvent',
          vmwareEventMessage: 'Virtual machine warehouse-api-01 was powered on',
          vmwareEventUser: 'administrator@vsphere.local',
          vmwareManagedObjectId: 'vm-201',
          vmwareEntityType: 'vm',
        },
      },
      {
        id: 'activity-agent',
        observedAt: '2026-05-21T10:20:00Z',
        resourceId: 'vc-1:vm:vm-201',
        kind: 'activity',
        sourceType: 'agent_action',
        sourceAdapter: 'agent:ops-helper',
        confidence: 'high',
        reason: 'Agent note',
      },
    ] as const;

    const rows = buildVmwarePageModel([vm], [...activityChanges]).activity;

    expect(mapVmwareActivityStateBucket('error')).toBe('failed');
    expect(mapVmwareActivityStateBucket('success')).toBe('success');
    // An event reads as vCenter's message even when its stored title is the
    // event class; the class stays on the row for search and the drawer.
    expect(rows.map((row) => row.title)).toEqual([
      'Reconfigure virtual machine',
      'Virtual machine warehouse-api-01 was powered on',
    ]);
    expect(rows[1]?.eventType).toBe('VmPoweredOnEvent');
    expect(rows[0]).toMatchObject({
      resourceName: 'warehouse-api-01',
      activityKind: 'task',
      stateBucket: 'failed',
      nativeId: 'task-901',
      managedObjectId: 'vm-201',
    });
    expect(filterVmwareActivity(rows, 'permission', 'failed').map((row) => row.nativeId)).toEqual([
      'task-901',
    ]);
    expect(
      filterVmwareActivity(rows, 'administrator', 'events').map((row) => row.nativeId),
    ).toEqual(['event-501']);
  });
  it('counts vCenter connections across the whole inventory', () => {
    const at = (vmware: Record<string, string>) =>
      ({ id: JSON.stringify(vmware), vmware }) as never;
    expect(isSingleVmwareVcenter([])).toBe(true);
    expect(
      isSingleVmwareVcenter([
        at({ connectionId: 'vc-1', connectionName: 'Lab vCenter' }),
        at({ connectionId: 'vc-1', vcenterHost: 'vcsa.lab.local' }),
      ]),
    ).toBe(true);
    expect(
      isSingleVmwareVcenter([at({ connectionId: 'vc-1' }), at({ connectionId: 'vc-2' })]),
    ).toBe(false);
    // A resource without the connection ID still matches its connection by
    // name or host, so one vCenter is not counted twice.
    expect(
      isSingleVmwareVcenter([
        at({ connectionId: 'vc-1', connectionName: 'Lab', vcenterHost: 'vcsa.lab.local' }),
        at({ connectionName: 'Lab', vcenterHost: 'vcsa.lab.local' }),
        at({ vcenterHost: 'vcsa.lab.local' }),
      ]),
    ).toBe(true);
    // Without connection ids, the name or host still tells connections apart.
    expect(
      isSingleVmwareVcenter([
        at({ vcenterHost: 'vcsa.lab.local' }),
        at({ vcenterHost: 'vcsa-edge.lab.local' }),
      ]),
    ).toBe(false);
  });

  it('scopes a host row to the scope the workload table gave its own VMs, per vCenter', () => {
    // Two vCenters can both call a host `host-12`.
    const labHost = makeResource({
      id: 'lab-host',
      type: 'agent',
      name: 'esxi-a.lab.local',
      vmware: { managedObjectId: 'host-12', connectionId: 'vc-1', clusterName: 'Production' },
    });
    const edgeHost = makeResource({
      id: 'edge-host',
      type: 'agent',
      name: 'esxi-b.edge.local',
      vmware: { managedObjectId: 'host-12', connectionId: 'vc-2', clusterName: 'Edge' },
    });
    const edgeVm = makeResource({
      id: 'edge-vm',
      type: 'vm',
      vmware: {
        runtimeHostId: 'host-12',
        runtimeHostName: 'esxi-b',
        connectionId: 'vc-2',
        clusterName: 'Edge Services',
      },
    });
    const resources = [labHost, edgeHost, edgeVm];
    // The VM's row scope as the workload table built it.
    const vmScope = workloadNodeScopeId({ instance: 'Edge Services', node: 'esxi-b' });
    const workloadScopes = new Map([['edge-vm', vmScope]]);

    expect(getVsphereHostWorkloadScope(edgeHost, resources, workloadScopes)).toBe(vmScope);
    // The other vCenter's host-12 has no VMs: a scope that names it and matches none.
    expect(getVsphereHostWorkloadScope(labHost, resources, workloadScopes)).toBe(
      workloadNodeScopeId({ instance: 'Production', node: 'esxi-a.lab.local' }),
    );
  });

  it('deduplicates stale vSphere resources by vCenter connection, keeps oldest vCenter lastSeen, and handles aliases and fallbacks', () => {
    const now = Date.UTC(2026, 11, 5, 12, 0, 0);
    const agoIso = (minutes: number) => new Date(now - minutes * 60_000).toISOString();

    expect(summarizeStaleVmwareSources([])).toEqual({ items: [], hasResourceFallback: false });

    const summary = summarizeStaleVmwareSources([
      makeResource({
        id: 'ds-lab-host-only',
        type: 'storage',
        vmware: { vcenterHost: 'vcsa-lab.local' },
        sourceStatus: {
          vmware: { status: 'stale', lastSeen: agoIso(40) },
          agent: { status: 'online', lastSeen: agoIso(1) },
        },
        lastSeen: now - 5_000,
      }),
      makeResource({
        id: 'ds-lab-full',
        type: 'storage',
        vmware: {
          connectionId: 'vc-lab',
          connectionName: 'Lab vCenter',
          vcenterHost: 'vcsa-lab.local',
        },
        sourceStatus: {
          vmware: { status: 'stale', lastSeen: agoIso(180) },
        },
      }),
      makeResource({
        id: 'ds-edge-zero',
        type: 'storage',
        vmware: { connectionId: 'vc-edge', connectionName: 'Edge vCenter' },
        sourceStatus: {
          vmware: { status: 'stale', lastSeen: '0001-01-01T00:00:00Z' },
        },
        health: { verdict: 'stale', reasons: [{ code: 'telemetry_stale', detail: '22m' }] },
      }),
      makeResource({
        id: 'ds-orphan',
        type: 'storage',
        name: 'standalone-ds',
        displayName: 'standalone-ds',
        vmware: { entityType: 'datastore' },
        sourceStatus: {
          vmware: { status: 'stale', lastSeen: agoIso(90) },
        },
      }),
    ]);

    expect(summary.hasResourceFallback).toBe(true);
    expect(summary.items).toEqual([
      {
        id: 'vcenter:vc-lab',
        name: 'Lab vCenter',
        lastReadingMs: now - 180 * 60_000,
        reportedAge: null,
      },
      {
        id: 'resource:ds-orphan',
        name: 'standalone-ds',
        lastReadingMs: now - 90 * 60_000,
        reportedAge: null,
      },
      {
        id: 'vcenter:vc-edge',
        name: 'Edge vCenter',
        lastReadingMs: null,
        reportedAge: '22m',
      },
    ]);
  });

  it('ranks never-read vCenters first, interleaves reported ages by duration, and keeps the longer reportedAge across duplicate rows', () => {
    vi.useFakeTimers();
    const now = Date.UTC(2026, 11, 5, 12, 0, 0);
    vi.setSystemTime(now);
    const agoIso = (minutes: number) => new Date(now - minutes * 60_000).toISOString();
    try {
      const summary = summarizeStaleVmwareSources([
        makeResource({
          id: 'ds-recent',
          type: 'storage',
          vmware: { connectionId: 'vc-recent', connectionName: 'Recent vCenter' },
          sourceStatus: { vmware: { status: 'stale', lastSeen: agoIso(8) } },
        }),
        makeResource({
          id: 'ds-edge-short',
          type: 'storage',
          vmware: { connectionId: 'vc-edge', connectionName: 'Edge vCenter' },
          sourceStatus: { vmware: { status: 'stale', lastSeen: '0001-01-01T00:00:00Z' } },
          health: { verdict: 'stale', reasons: [{ code: 'telemetry_stale', detail: '5m' }] },
        }),
        makeResource({
          id: 'ds-edge-long',
          type: 'storage',
          vmware: { connectionId: 'vc-edge', connectionName: 'Edge vCenter' },
          sourceStatus: { vmware: { status: 'stale', lastSeen: '0001-01-01T00:00:00Z' } },
          health: { verdict: 'stale', reasons: [{ code: 'telemetry_stale', detail: '22m' }] },
        }),
        makeResource({
          id: 'ds-never',
          type: 'storage',
          vmware: { connectionId: 'vc-never', connectionName: 'Never-Read vCenter' },
          sourceStatus: {
            vmware: { status: 'error', lastSeen: '0001-01-01T00:00:00Z', error: 'auth failed' },
          },
        }),
        makeResource({
          id: 'ds-oldest',
          type: 'storage',
          vmware: { connectionId: 'vc-oldest', connectionName: 'Oldest vCenter' },
          sourceStatus: { vmware: { status: 'stale', lastSeen: agoIso(45) } },
        }),
      ]);

      expect(summary.items.map((item) => [item.name, item.reportedAge])).toEqual([
        ['Never-Read vCenter', null],
        ['Oldest vCenter', null],
        ['Edge vCenter', '22m'],
        ['Recent vCenter', null],
      ]);
    } finally {
      vi.useRealTimers();
    }
  });

  it('does not borrow an unrelated impaired source telemetry_stale age into vCenter stale summaries', () => {
    const summary = summarizeStaleVmwareSources([
      makeResource({
        id: 'ds-edge-hybrid',
        type: 'storage',
        vmware: { connectionId: 'vc-edge', connectionName: 'Edge vCenter' },
        sourceStatus: {
          vmware: { status: 'pending', error: 'vCenter session expired' },
          agent: { status: 'stale' },
        },
        health: { verdict: 'stale', reasons: [{ code: 'telemetry_stale', detail: '47m' }] },
      }),
    ]);

    expect(summary.items).toEqual([
      {
        id: 'vcenter:vc-edge',
        name: 'Edge vCenter',
        lastReadingMs: null,
        reportedAge: null,
      },
    ]);
  });
});
