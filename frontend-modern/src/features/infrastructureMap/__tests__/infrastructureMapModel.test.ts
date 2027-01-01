import { describe, expect, it } from 'vitest';
import type { Resource } from '@/types/resource';
import {
  MAP_LINK_SATURATED_PERCENT,
  MAP_LIVE_SAMPLE_MAX_AGE_MS,
  MAP_TRAFFIC_ACTIVE_BYTES,
  anonymizeInfrastructureMapModel,
  buildInfrastructureMapModel,
  computeMapLinkUtilizationPercent,
  getMapCollectionError,
  hasCollectionErrorMapResourceTelemetry,
  hasStaleMapResourceTelemetry,
  hasStaleMapSourceStatus,
  resolveMapHealth,
  resolveMapTrafficTier,
  type MapBlock,
  type MapHost,
} from '../infrastructureMapModel';
import { buildServiceDiagram } from '../infrastructureMapServices';

const resource = (partial: Partial<Resource> & Pick<Resource, 'id' | 'type' | 'name'>): Resource =>
  ({
    displayName: partial.name,
    platformId: partial.id,
    platformType: 'generic',
    sourceType: 'api',
    status: 'online',
    lastSeen: 1,
    ...partial,
  }) as Resource;

const GIB = 1024 ** 3;

const estate = (): Resource[] => [
  resource({
    id: 'node-b',
    type: 'agent',
    name: 'pve-b',
    platformType: 'proxmox-pve',
    clusterId: 'homelab',
    proxmox: { isClusterMember: true, pveVersion: '8.2.4' },
    agent: { cpuCount: 8 },
    memory: { current: 50, total: 32 * GIB, used: 16 * GIB },
    cpu: { current: 12.4 },
    health: { verdict: 'ok', reasons: [] },
  }),
  resource({
    id: 'node-a',
    type: 'agent',
    name: 'pve-a',
    platformType: 'proxmox-pve',
    clusterId: 'homelab',
    proxmox: { isClusterMember: true },
    health: { verdict: 'ok', reasons: [] },
  }),
  resource({
    id: 'node-solo',
    type: 'agent',
    name: 'pve-solo',
    platformType: 'proxmox-pve',
    clusterId: 'pve-solo',
    proxmox: { isClusterMember: false },
  }),
  resource({
    id: 'vm-10',
    type: 'vm',
    name: 'nextcloud',
    platformType: 'proxmox-pve',
    parentId: 'node-a',
    status: 'running',
    health: { verdict: 'attention', reasons: [{ code: 'backup_stale' }] },
  }),
  resource({
    id: 'vm-2',
    type: 'vm',
    name: 'haos',
    platformType: 'proxmox-pve',
    parentId: 'node-a',
    status: 'running',
  }),
  resource({
    id: 'ct-1',
    type: 'system-container',
    name: 'pihole',
    platformType: 'proxmox-pve',
    parentId: 'node-a',
    status: 'stopped',
  }),
  resource({
    id: 'local-zfs',
    type: 'storage',
    name: 'local-zfs',
    platformType: 'proxmox-pve',
    parentId: 'node-a',
    disk: { current: 40, total: 100 * GIB, used: 40 * GIB },
  }),
  resource({
    id: 'nfs',
    type: 'storage',
    name: 'nas-nfs',
    platformType: 'proxmox-pve',
    proxmox: { instance: 'homelab' },
    disk: { current: 91, total: 200 * GIB, used: 182 * GIB },
  }),
  resource({ id: 'ceph', type: 'ceph', name: 'ceph', platformType: 'proxmox-pve' }),
  resource({
    id: 'docker-1',
    type: 'docker-host',
    name: 'apps',
    platformType: 'docker',
    docker: { runtime: 'podman', runtimeVersion: '5.1' },
  }),
  resource({
    id: 'c-1',
    type: 'app-container',
    name: 'jellyfin',
    platformType: 'docker',
    parentId: 'docker-1',
    status: 'running',
  }),
  resource({
    id: 'image-1',
    type: 'docker-image',
    name: 'jellyfin:latest',
    platformType: 'docker',
    parentId: 'docker-1',
  }),
  resource({ id: 'k8s', type: 'k8s-cluster', name: 'k3s', platformType: 'kubernetes' }),
  resource({
    id: 'k8s-node',
    type: 'agent',
    name: 'k3s-1',
    platformType: 'agent',
    parentId: 'k8s',
  }),
  resource({
    id: 'pod-1',
    type: 'pod',
    name: 'traefik-abc',
    platformType: 'kubernetes',
    parentId: 'k8s',
    status: 'running',
    kubernetes: { namespace: 'kube-system' },
  }),
  resource({ id: 'nas', type: 'agent', name: 'truenas', platformType: 'truenas' }),
  resource({
    id: 'tank',
    type: 'storage',
    name: 'tank',
    platformType: 'truenas',
    parentId: 'nas',
  }),
  resource({
    id: 'disk-1',
    type: 'physical_disk',
    name: 'WD Red',
    platformType: 'truenas',
    parentId: 'tank',
    status: 'unknown',
  }),
  resource({
    id: 'app-1',
    type: 'app-container',
    name: 'immich',
    platformType: 'truenas',
    parentId: 'nas',
    status: 'running',
  }),
  resource({ id: 'pbs', type: 'pbs', name: 'backups', platformType: 'proxmox-pbs' }),
  resource({
    id: 'ds',
    type: 'storage',
    name: 'main',
    platformType: 'proxmox-pbs',
    parentId: 'pbs',
  }),
  resource({
    id: 'check-1',
    type: 'network-endpoint',
    name: 'opnsense-edge',
    status: 'offline',
    availability: { targetKind: 'router' },
  }),
  resource({ id: 'mini', type: 'agent', name: 'mini-pc', platformType: 'agent' }),
];

const hostsOf = (blocks: MapBlock[]): MapHost[] =>
  blocks.flatMap((block) => (block.kind === 'group' ? block.group.hosts : [block.host]));

const hostNamed = (blocks: MapBlock[], name: string): MapHost => {
  const host = hostsOf(blocks).find((candidate) => candidate.name === name);
  if (!host) throw new Error(`no host named ${name}`);
  return host;
};

describe('buildInfrastructureMapModel', () => {
  it('draws nothing for an empty estate', () => {
    const model = buildInfrastructureMapModel([]);
    expect(model.isEmpty).toBe(true);
    expect(model.blocks).toEqual([]);
    expect(model.totals).toEqual([]);
  });

  it('frames cluster members together and leaves a standalone node on its own', () => {
    const model = buildInfrastructureMapModel(estate());
    const groups = model.blocks.flatMap((block) => (block.kind === 'group' ? [block.group] : []));
    expect(groups).toHaveLength(1);
    expect(groups[0]).toMatchObject({ name: 'homelab', typeLabel: 'Proxmox cluster' });
    expect(groups[0].hosts.map((host) => host.name)).toEqual(['pve-a', 'pve-b']);

    const loose = model.blocks.flatMap((block) => (block.kind === 'host' ? [block.host.name] : []));
    expect(loose).toContain('pve-solo');
  });

  it('orders blocks by platform, clusters before single hosts', () => {
    const model = buildInfrastructureMapModel(estate());
    const names = model.blocks.map((block) =>
      block.kind === 'group' ? block.group.name : block.host.name,
    );
    expect(names).toEqual([
      'homelab',
      'pve-solo',
      'k3s',
      'apps',
      'truenas',
      'backups',
      'mini-pc',
      'Shared storage',
      'Availability checks',
    ]);
  });

  it('nests guests under the node the registry parents them to', () => {
    const node = hostNamed(buildInfrastructureMapModel(estate()).blocks, 'pve-a');
    expect(
      node.sections.map((section) => [section.label, section.items.map((i) => i.name)]),
    ).toEqual([
      ['VMs', ['haos', 'nextcloud']],
      ['LXCs', ['pihole']],
    ]);
    expect(node.pools.map((pool) => pool.name)).toEqual(['local-zfs']);
    expect(node.pools[0]).toMatchObject({ usedPercent: 40, sizeLabel: '100 GB' });
  });

  it('shows a PBS datastore as full as PBS says, leaving out space only root can use', () => {
    const model = buildInfrastructureMapModel([
      resource({ id: 'pbs', type: 'pbs', name: 'pbs', platformType: 'proxmox-pbs' }),
      resource({
        id: 'store',
        type: 'storage',
        name: 'tank',
        platformType: 'proxmox-pbs',
        parentId: 'pbs',
        // 50 of 1000 are kept back for root.
        disk: { current: (760 / 950) * 100, total: 1000, used: 760, free: 190 },
        storage: { type: 'pbs-datastore', platform: 'pbs', content: 'backup' },
      }),
    ]);
    const pools = hostsOf(model.blocks).flatMap((host) => host.pools);
    expect(pools.map((pool) => pool.usedPercent)).toEqual([80]);
  });

  it('retires healthy dots across the entire snapshot without losing failures or off states', () => {
    const lastSeen = Date.parse('2026-12-15T12:00:00Z');
    const snapshot = [
      ...estate(),
      resource({ id: 'site', type: 'network-endpoint', name: 'website' }),
    ].map((entry) => ({ ...entry, lastSeen }));
    const deadline = lastSeen + MAP_LIVE_SAMPLE_MAX_AGE_MS;
    const fresh = buildInfrastructureMapModel(snapshot, { nowMs: deadline - 1 });
    const expired = buildInfrastructureMapModel(snapshot, { nowMs: deadline });
    expect(hostNamed(fresh.blocks, 'pve-a').health).toBe('ok');
    expect(expired.attentionCount).toBe(fresh.attentionCount);
    const node = hostNamed(expired.blocks, 'pve-a');
    expect(node.health).toBe('stale');
    expect(node.pools[0].health).toBe('stale');
    expect(hostNamed(expired.blocks, 'Shared storage').pools[0].health).toBe('stale');
    const items = hostsOf(expired.blocks).flatMap((host) =>
      host.sections.flatMap((section) => section.items),
    );
    expect(Object.fromEntries(items.map((item) => [item.id, item.health]))).toMatchObject({
      'vm-10': 'attention',
      'vm-2': 'stale',
      'ct-1': 'off',
      'check-1': 'critical',
      site: 'stale',
    });
    expect(
      hostsOf(anonymizeInfrastructureMapModel(expired).blocks).some((host) => host.health === 'ok'),
    ).toBe(false);
    expect(
      hostNamed(buildInfrastructureMapModel(snapshot, { nowMs: deadline - 1 }).blocks, 'pve-a')
        .health,
    ).toBe('ok');
  });

  it('describes a host by what kind of thing it is and how it is doing', () => {
    const blocks = buildInfrastructureMapModel(estate()).blocks;
    expect(hostNamed(blocks, 'pve-b')).toMatchObject({ typeLabel: 'Proxmox node', health: 'ok' });
    expect(hostNamed(blocks, 'pve-b').cpu).toBeCloseTo(12.4);
    expect(hostNamed(blocks, 'apps').typeLabel).toBe('Docker host');
    expect(hostNamed(blocks, 'backups').typeLabel).toBe('Backup server');
  });

  it('keeps only what a reader would call a workload inside a Docker host', () => {
    const docker = hostNamed(buildInfrastructureMapModel(estate()).blocks, 'apps');
    expect(docker.sections).toHaveLength(1);
    expect(docker.sections[0]).toMatchObject({ label: 'Containers' });
    expect(docker.sections[0].items.map((item) => item.name)).toEqual(['jellyfin']);
  });

  it('puts namespaced pods inside their cluster and draws no node as a host of its own', () => {
    const blocks = buildInfrastructureMapModel(estate()).blocks;
    const cluster = hostNamed(blocks, 'k3s');
    expect(cluster.sections.map((section) => section.label)).toEqual(['kube-system']);
    expect(hostsOf(blocks).map((host) => host.name)).not.toContain('k3s-1');
  });

  it('gives a TrueNAS system its apps and pools and leaves single disks out', () => {
    const nas = hostNamed(buildInfrastructureMapModel(estate()).blocks, 'truenas');
    expect(nas.sections.map((section) => section.label)).toEqual(['Apps']);
    expect(nas.pools.map((pool) => pool.name)).toEqual(['tank']);
  });

  it('attaches shared storage to the cluster that reports it and guesses nothing else', () => {
    const model = buildInfrastructureMapModel(estate());
    const group = model.blocks.flatMap((block) => (block.kind === 'group' ? [block.group] : []))[0];
    expect(group.pools.map((pool) => pool.name)).toEqual(['nas-nfs']);
    const shared = hostNamed(model.blocks, 'Shared storage');
    expect(shared.isResource).toBe(false);
    expect(shared.pools.map((pool) => pool.name)).toEqual(['ceph']);
  });

  it('keeps availability checks together, apart from any host', () => {
    const checks = hostNamed(buildInfrastructureMapModel(estate()).blocks, 'Availability checks');
    expect(checks.isResource).toBe(false);
    expect(checks.health).toBe('critical');
    expect(checks.sections[0].items.map((item) => item.name)).toEqual(['opnsense-edge']);
    // Its owner typed it a router, which is what the diagram draws it as.
    expect(checks.sections[0].items[0].checkKind).toBe('router');
  });

  it('counts what it drew and what needs attention', () => {
    const model = buildInfrastructureMapModel(estate());
    expect(Object.fromEntries(model.totals.map((total) => [total.label, total.count]))).toEqual({
      Hosts: 8,
      VMs: 2,
      LXCs: 1,
      Containers: 2,
      Pods: 1,
      Storage: 5,
      Checks: 1,
    });
    expect(model.totals.find((total) => total.key === 'vms')).toMatchObject({ singular: 'VM' });
    // The stale-backup VM and the failed check.
    expect(model.attentionCount).toBe(2);
  });
});

describe('resolveMapHealth', () => {
  it('draws storage somebody switched off as off, and unread storage as unknown', () => {
    const storage = (enabled: boolean, extra: Partial<Resource> = {}) =>
      resource({
        id: 's',
        type: 'storage',
        name: 'old-nfs',
        status: 'unknown',
        storage: { enabled },
        ...extra,
      });
    const unknown = { health: { verdict: 'unknown', reasons: [{ code: 'status_unknown' }] } };
    expect(resolveMapHealth(storage(false, unknown as Partial<Resource>))).toBe('off');
    expect(resolveMapHealth(storage(false))).toBe('off');
    expect(resolveMapHealth(storage(true, unknown as Partial<Resource>))).toBe('unknown');
    const stale = { health: { verdict: 'stale', reasons: [{ code: 'telemetry_stale' }] } };
    expect(resolveMapHealth(storage(false, stale as Partial<Resource>))).toBe('stale');
  });

  it('trusts the registry verdict over the raw status', () => {
    expect(
      resolveMapHealth(
        resource({
          id: 'a',
          type: 'vm',
          name: 'a',
          status: 'running',
          health: { verdict: 'critical', reasons: [] },
        }),
      ),
    ).toBe('critical');
  });

  it('draws what the page around it counts as off as off, and leaves the rest marked', () => {
    const marked = (id: string) =>
      resource({
        id,
        type: 'vm',
        name: id,
        parentId: 'node-1',
        health: { verdict: 'attention', reasons: [{ code: 'degraded' }] },
      });
    const estate = [
      resource({ id: 'node-1', type: 'agent', name: 'alpha' }),
      marked('left'),
      marked('failing'),
    ];
    const healthIn = (options?: Parameters<typeof buildInfrastructureMapModel>[1]) => {
      const model = buildInfrastructureMapModel(estate, options);
      const [block] = model.blocks;
      const host = block.kind === 'group' ? block.group.hosts[0] : block.host;
      const items = host.sections.flatMap((section) => section.items);
      return [
        model.attentionCount,
        ...['left', 'failing'].map((id) => items.find((item) => item.id === id)?.health),
      ];
    };
    expect(healthIn()).toEqual([2, 'attention', 'attention']);
    expect(healthIn({ resting: new Set(['left']) })).toEqual([1, 'off', 'attention']);
  });

  it('reads a stopped guest as off, not as a failure', () => {
    expect(resolveMapHealth(resource({ id: 'a', type: 'vm', name: 'a', status: 'stopped' }))).toBe(
      'off',
    );
    expect(resolveMapHealth(resource({ id: 'a', type: 'vm', name: 'a', status: 'offline' }))).toBe(
      'critical',
    );
    expect(resolveMapHealth(resource({ id: 'a', type: 'vm', name: 'a', status: 'degraded' }))).toBe(
      'attention',
    );
  });
});

describe('anonymizeInfrastructureMapModel', () => {
  it('replaces every reported name and keeps structure, health and facts', () => {
    const model = buildInfrastructureMapModel(estate());
    const anonymous = anonymizeInfrastructureMapModel(model);
    // Ids and section keys are lookups; neither is ever drawn. What app a
    // thing is stays on purpose, so it is left out of the search for names.
    const text = JSON.stringify(anonymous, (key, value) =>
      key === 'id' || key === 'key' || key === 'app' || key === 'category' ? undefined : value,
    );
    for (const name of [
      'homelab',
      'pve-a',
      'nextcloud',
      'pihole',
      'jellyfin',
      'kube-system',
      'traefik-abc',
      'tank',
      'nas-nfs',
      'opnsense',
      'mini-pc',
    ]) {
      expect(text).not.toContain(name);
    }

    const node = hostsOf(anonymous.blocks)[0];
    expect(node.name).toBe('Proxmox 1');
    // A guest the catalogue knows is named for its app, in the app's own
    // spelling. Anything else is numbered.
    expect(node.sections[0].items.map((item) => item.name)).toEqual([
      'Home Assistant',
      'Nextcloud',
    ]);
    expect(
      hostsOf(
        anonymizeInfrastructureMapModel(
          buildInfrastructureMapModel([
            ...estate(),
            resource({
              id: 'vm-99',
              type: 'vm',
              name: 'accounts-box',
              platformType: 'proxmox-pve',
              parentId: 'node-solo',
              status: 'running',
            }),
          ]),
        ).blocks,
      )
        .flatMap((host) => host.sections)
        .flatMap((section) => section.items)
        .map((item) => item.name),
    ).toContain('VM 1');
    expect(node.sections[0].items[1].health).toBe('attention');
    expect(anonymous.totals).toEqual(model.totals);
    // A check on network gear keeps what it is on and loses what it was called.
    expect(hostNamed(anonymous.blocks, 'Availability checks').sections[0].items[0]).toMatchObject({
      name: 'Router 1',
      checkKind: 'router',
    });
  });

  it('gives pools that share a name one stand-in, so they stay one tile on the map', () => {
    const local = (node: string): Resource =>
      resource({
        id: `local-${node}`,
        type: 'storage',
        name: 'local',
        platformType: 'proxmox-pve',
        parentId: node,
      });
    const anonymous = anonymizeInfrastructureMapModel(
      buildInfrastructureMapModel([
        ...estate(),
        local('node-a'),
        local('node-b'),
        resource({
          id: 'fast',
          type: 'storage',
          name: 'fast-nvme',
          platformType: 'proxmox-pve',
          parentId: 'node-a',
        }),
      ]),
    );
    const pools = hostsOf(anonymous.blocks).flatMap((host) => host.pools);
    const standIn = (id: string) => pools.find((pool) => pool.id === id)?.name;
    expect(standIn('local-node-a')).toMatch(/^Pool \d+$/);
    expect(standIn('local-node-b')).toBe(standIn('local-node-a'));
    expect(standIn('fast')).toMatch(/^Pool \d+$/);
    expect(standIn('fast')).not.toBe(standIn('local-node-a'));
    expect(JSON.stringify(pools)).not.toContain('fast-nvme');
  });

  it('preserves numeric and boolean network telemetry while removing names and addresses', () => {
    const model = buildInfrastructureMapModel([
      resource({
        id: 'pve-1',
        type: 'agent',
        name: 'secret-pve',
        platformType: 'proxmox-pve',
        network: { rxBytes: 5_000_000, txBytes: 2_000_000 },
        agent: {
          networkInterfaces: [
            { name: 'enp1s0', addresses: ['10.20.30.10/24'], speedMbps: 10000, linkUp: true },
            { name: 'enp2s0', addresses: [], speedMbps: 1000, linkUp: false },
          ],
        },
      }),
      resource({
        id: 'vm-1',
        type: 'vm',
        name: 'secret-vm',
        platformType: 'proxmox-pve',
        parentId: 'pve-1',
        status: 'running',
        network: { rxBytes: 1_500_000, txBytes: 500_000 },
        proxmox: {
          networkInterfaces: [
            { name: 'net0', addresses: ['10.20.30.50'], bridge: 'vmbr0', firewall: true },
          ],
        },
      }),
      resource({
        id: 'check-gw',
        type: 'network-endpoint',
        name: 'secret-router',
        status: 'online',
        availability: {
          address: '10.20.30.1',
          targetKind: 'router',
          available: true,
          latencyMillis: 1.8,
        },
      }),
    ]);

    const anonymous = anonymizeInfrastructureMapModel(model);
    const host = hostsOf(anonymous.blocks).find((entry) => entry.id === 'pve-1')!;
    expect(host).toMatchObject({
      name: 'Proxmox 1',
      netRxBytes: 5_000_000,
      netTxBytes: 2_000_000,
      linkSpeedMbps: 10000,
      linkDownCount: 1,
    });
    expect(host.address).toBeUndefined();

    const vm = host.sections[0].items[0];
    expect(vm).toMatchObject({
      name: 'VM 1',
      netRxBytes: 1_500_000,
      netTxBytes: 500_000,
      firewallEnabled: true,
    });
    expect(vm.address).toBeUndefined();

    const router = hostNamed(anonymous.blocks, 'Availability checks').sections[0].items[0];
    expect(router).toMatchObject({
      name: 'Router 1',
      latencyMs: 1.8,
    });
    expect(router.address).toBeUndefined();
  });
});

describe('resolveMapTrafficTier', () => {
  it('classifies live bytes per second into truthful tiers', () => {
    expect(MAP_TRAFFIC_ACTIVE_BYTES).toBe(10 * 1024);
    expect(resolveMapTrafficTier(undefined)).toBeUndefined();
    expect(resolveMapTrafficTier(Number.NaN)).toBeUndefined();
    expect(resolveMapTrafficTier(Number.POSITIVE_INFINITY)).toBeUndefined();
    expect(resolveMapTrafficTier(-5)).toBeUndefined();
    expect(resolveMapTrafficTier(0)).toBeUndefined();
    expect(resolveMapTrafficTier(MAP_TRAFFIC_ACTIVE_BYTES - 1)).toBeUndefined();
    expect(resolveMapTrafficTier(MAP_TRAFFIC_ACTIVE_BYTES)).toBe('low');
    expect(resolveMapTrafficTier(1024 * 1024 - 1)).toBe('low');
    expect(resolveMapTrafficTier(1024 * 1024)).toBe('medium');
    expect(resolveMapTrafficTier(25 * 1024 * 1024 - 1)).toBe('medium');
    expect(resolveMapTrafficTier(25 * 1024 * 1024)).toBe('high');
    expect(resolveMapTrafficTier(100 * 1024 * 1024)).toBe('high');
  });
});

describe('live network telemetry extraction', () => {
  it('extracts truthful rates, link speed, link-down count, firewall, and check latency', () => {
    const model = buildInfrastructureMapModel([
      resource({
        id: 'pve-live',
        type: 'agent',
        name: 'pve-live',
        platformType: 'proxmox-pve',
        status: 'online',
        network: { rxBytes: 0, txBytes: 12_500 },
        agent: {
          networkInterfaces: [
            // Host-local interfaces are ignored for speed and link-down counts.
            { name: 'lo', speedMbps: 40000, linkUp: false },
            { name: 'docker0', speedMbps: 25000, linkUp: false },
            { name: 'podman0', speedMbps: 25000, linkUp: false },
            { name: 'br-0123456789ab', speedMbps: 25000, linkUp: false },
            { name: 'veth9a8b', speedMbps: 10000, linkUp: false },
            { name: 'virbr0', speedMbps: 10000, linkUp: false },
            { name: 'cni0', speedMbps: 10000, linkUp: false },
            { name: 'flannel.1', speedMbps: 10000, linkUp: false },
            { name: 'cali1234', speedMbps: 10000, linkUp: false },
            { name: 'kube-ipvs0', speedMbps: 10000, linkUp: false },
            // Real NICs are inspected.
            { name: 'eno1', speedMbps: 2500, linkUp: true, rxBytes: 999_999_999 },
            { name: 'eno2', speedMbps: 1000, linkUp: false },
          ],
        },
        docker: {
          networkInterfaces: [
            // Duplicate NIC name across facets should not double-count link-down.
            { name: 'eno2', speedMbps: 1000, linkUp: false },
          ],
        },
      }),
      resource({
        id: 'pve-offline',
        type: 'agent',
        name: 'pve-offline',
        platformType: 'proxmox-pve',
        status: 'offline',
        agent: {
          networkInterfaces: [
            // Cumulative counters here are never treated as live rates.
            {
              name: 'eno1',
              speedMbps: 1000,
              linkUp: false,
              rxBytes: 800_000_000,
              txBytes: 900_000,
            },
          ],
        },
      }),
      resource({
        id: 'vm-fw',
        type: 'vm',
        name: 'fw-guest',
        platformType: 'proxmox-pve',
        parentId: 'pve-live',
        status: 'running',
        network: { rxBytes: -10, txBytes: Number.NaN },
        proxmox: {
          networkInterfaces: [
            { name: 'net0', bridge: 'vmbr0', firewall: true },
            { name: 'net1', bridge: 'vmbr1', firewall: false },
          ],
        },
      }),
      resource({
        id: 'check-up',
        type: 'network-endpoint',
        name: 'core-router',
        status: 'online',
        availability: { targetKind: 'router', available: true, latencyMillis: 2.4 },
      }),
      resource({
        id: 'check-down',
        type: 'network-endpoint',
        name: 'down-router',
        status: 'offline',
        availability: { targetKind: 'router', available: false, latencyMillis: 2.4 },
      }),
    ]);

    const liveHost = hostNamed(model.blocks, 'pve-live');
    expect(liveHost).toMatchObject({
      netRxBytes: 0,
      netTxBytes: 12_500,
      linkSpeedMbps: 2500,
      linkDownCount: 1,
    });

    const offlineHost = hostNamed(model.blocks, 'pve-offline');
    expect(offlineHost.netRxBytes).toBeUndefined();
    expect(offlineHost.netTxBytes).toBeUndefined();
    expect(offlineHost.linkSpeedMbps).toBe(1000);
    expect(offlineHost.linkDownCount).toBeUndefined();

    const vm = liveHost.sections[0].items[0];
    expect(vm.netRxBytes).toBeUndefined();
    expect(vm.netTxBytes).toBeUndefined();
    expect(vm.firewallEnabled).toBe(true);

    const checkItems = hostNamed(model.blocks, 'Availability checks').sections[0].items;
    expect(checkItems.find((item) => item.id === 'check-up')?.latencyMs).toBe(2.4);
    expect(checkItems.find((item) => item.id === 'check-down')?.latencyMs).toBeUndefined();
  });

  it('extracts user-defined Docker networks, check link targets, probe summaries, and certificate warnings', () => {
    const soonIso = new Date(Date.now() + 5 * 86_400_000).toISOString();
    const model = buildInfrastructureMapModel([
      resource({ id: 'dock-1', type: 'docker-host', name: 'dock-1', platformType: 'docker' }),
      resource({
        id: 'c-user-nets',
        type: 'app-container',
        name: 'jellyfin',
        platformType: 'docker',
        parentId: 'dock-1',
        status: 'running',
        docker: {
          networks: [
            { name: 'bridge' },
            { name: 'host' },
            { name: 'none' },
            { name: 'ingress' },
            { name: 'docker_gwbridge' },
            { name: 'media_net' },
            { name: 'proxy_net' },
            { name: 'media_net' },
          ],
        },
      }),
      resource({
        id: 'c-default-only',
        type: 'app-container',
        name: 'redis',
        platformType: 'docker',
        parentId: 'dock-1',
        status: 'running',
        docker: { networks: [{ name: 'bridge' }] },
      }),
      resource({
        id: 'chk-https',
        type: 'network-endpoint',
        name: 'App HTTPS',
        availability: {
          linkedResourceId: '  c-user-nets  ',
          protocol: 'https',
          applicationStatusCode: 200,
          certificate: {
            observedAt: '2026-11-27T00:00:00Z',
            notBefore: '2026-01-01T00:00:00Z',
            notAfter: '2027-01-01T00:00:00Z',
            fingerprintSha256: 'abc',
            trustStatus: 'expired',
            chainValid: false,
            hostnameValid: true,
            selfSigned: false,
          },
        },
      }),
      resource({
        id: 'chk-http-err',
        type: 'network-endpoint',
        name: 'API HTTP',
        availability: {
          protocol: 'http',
          applicationStatusCode: 503,
          certificate: {
            observedAt: '2026-11-27T00:00:00Z',
            notBefore: '2026-01-01T00:00:00Z',
            notAfter: '2027-01-01T00:00:00Z',
            fingerprintSha256: 'abc',
            trustStatus: 'untrusted',
            chainValid: false,
            hostnameValid: true,
            selfSigned: false,
          },
        },
      }),
      resource({
        id: 'chk-hostname-bad',
        type: 'network-endpoint',
        name: 'Bad Hostname',
        availability: {
          protocol: 'https',
          certificate: {
            observedAt: '2026-11-27T00:00:00Z',
            notBefore: '2026-01-01T00:00:00Z',
            notAfter: '2027-01-01T00:00:00Z',
            fingerprintSha256: 'abc',
            trustStatus: 'trusted',
            chainValid: true,
            hostnameValid: false,
            selfSigned: false,
          },
        },
      }),
      resource({
        id: 'chk-expiring',
        type: 'network-endpoint',
        name: 'Expiring Cert',
        availability: {
          protocol: 'https',
          certificateMonitoring: true,
          certificateExpiryWarningDays: 30,
          certificate: {
            observedAt: '2026-11-27T00:00:00Z',
            notBefore: '2026-01-01T00:00:00Z',
            notAfter: soonIso,
            fingerprintSha256: 'abc',
            trustStatus: 'trusted',
            chainValid: true,
            hostnameValid: true,
            selfSigned: false,
          },
        },
      }),
      resource({
        id: 'chk-tcp',
        type: 'network-endpoint',
        name: 'DB Port',
        availability: { protocol: 'tcp', port: 443 },
      }),
      resource({
        id: 'chk-icmp',
        type: 'network-endpoint',
        name: 'Router Ping',
        availability: { protocol: 'icmp' },
      }),
      resource({
        id: 'chk-push',
        type: 'network-endpoint',
        name: 'Cron Heartbeat',
        availability: { protocol: 'push' },
      }),
    ]);

    const dock = hostNamed(model.blocks, 'dock-1');
    const jf = dock.sections[0].items.find((item) => item.id === 'c-user-nets');
    const redis = dock.sections[0].items.find((item) => item.id === 'c-default-only');
    expect(jf?.dockerNetworks).toEqual(['media_net', 'proxy_net']);
    expect(redis?.dockerNetworks).toBeUndefined();

    const checks = hostNamed(model.blocks, 'Availability checks').sections[0].items;
    const byId = (id: string) => checks.find((item) => item.id === id);
    expect(byId('chk-https')).toMatchObject({
      linkedResourceId: 'c-user-nets',
      probeSummary: 'HTTPS 200',
      certWarning: 'Cert expired',
    });
    expect(byId('chk-http-err')).toMatchObject({
      probeSummary: 'HTTP 503',
      certWarning: 'Cert untrusted',
    });
    expect(byId('chk-hostname-bad')).toMatchObject({
      probeSummary: 'HTTPS',
      certWarning: 'Cert invalid',
    });
    expect(byId('chk-expiring')).toMatchObject({
      probeSummary: 'HTTPS',
      certWarning: 'Cert expiring soon',
    });
    expect(byId('chk-tcp')?.probeSummary).toBe('TCP :443');
    expect(byId('chk-icmp')?.probeSummary).toBe('ICMP');
    expect(byId('chk-push')?.probeSummary).toBe('Push');

    // Anonymization strips user-defined Docker networks while preserving opaque link IDs and factual probe/cert state.
    const anonymous = anonymizeInfrastructureMapModel(model);
    const anonDock = hostsOf(anonymous.blocks).find((host) => host.id === 'dock-1')!;
    const anonJf = anonDock.sections[0].items.find((item) => item.id === 'c-user-nets');
    expect(anonJf?.dockerNetworks).toBeUndefined();
    expect(JSON.stringify(anonymous)).not.toContain('media_net');
    expect(JSON.stringify(anonymous)).not.toContain('proxy_net');

    const anonCheck = hostNamed(anonymous.blocks, 'Availability checks').sections[0].items.find(
      (item) => item.id === 'chk-https',
    );
    expect(anonCheck).toMatchObject({
      linkedResourceId: 'c-user-nets',
      probeSummary: 'HTTPS 200',
      certWarning: 'Cert expired',
    });
  });

  it('computes full-duplex link utilization, omitting sub-1% noise and clamping at 100%', () => {
    expect(MAP_LINK_SATURATED_PERCENT).toBe(80);
    expect(computeMapLinkUtilizationPercent(undefined, undefined, 1000)).toBeUndefined();
    expect(computeMapLinkUtilizationPercent(50_000_000, 0, undefined)).toBeUndefined();
    expect(computeMapLinkUtilizationPercent(50_000_000, 0, 0)).toBeUndefined();
    expect(computeMapLinkUtilizationPercent(50_000_000, 0, -1000)).toBeUndefined();
    expect(
      computeMapLinkUtilizationPercent(Number.NaN, Number.POSITIVE_INFINITY, 1000),
    ).toBeUndefined();
    expect(computeMapLinkUtilizationPercent(0, 0, 1000)).toBeUndefined();
    // Sub-1% on 10G (12 MB/s = 0.96%) and 1G (1 MB/s = 0.8%) stays omitted.
    expect(computeMapLinkUtilizationPercent(12_000_000, 5_000_000, 10000)).toBeUndefined();
    expect(computeMapLinkUtilizationPercent(1_000_000, 0, 1000)).toBeUndefined();
    // Exact 1% boundary on 10G: 12.5 MB/s.
    expect(computeMapLinkUtilizationPercent(12_500_000, 0, 10000)).toBe(1);
    // Full-duplex peak uses max(rx, tx), never rx + tx.
    expect(computeMapLinkUtilizationPercent(50_000_000, 50_000_000, 1000)).toBe(40);
    // Saturated threshold at 80% (100 MB/s on 1G).
    expect(computeMapLinkUtilizationPercent(100_000_000, 10_000_000, 1000)).toBe(80);
    // Clamps above line rate to 100%.
    expect(computeMapLinkUtilizationPercent(0, 150_000_000, 1000)).toBe(100);

    const model = buildInfrastructureMapModel([
      resource({
        id: 'pve-busy',
        type: 'agent',
        name: 'busy-host',
        platformType: 'proxmox-pve',
        network: { rxBytes: 105_000_000, txBytes: 20_000_000 },
        agent: {
          networkInterfaces: [{ name: 'eno1', speedMbps: 1000, linkUp: true }],
        },
      }),
      resource({
        id: 'vm-busy',
        type: 'vm',
        name: 'busy-vm',
        platformType: 'proxmox-pve',
        parentId: 'pve-busy',
        status: 'running',
        network: { rxBytes: 25_000_000, txBytes: 62_500_000 },
        proxmox: {
          networkInterfaces: [{ name: 'net0', speedMbps: 1000, linkUp: true }],
        },
      }),
    ]);

    const host = hostNamed(model.blocks, 'busy-host');
    expect(host.linkUtilizationPercent).toBe(84);
    expect(host.sections[0].items[0].linkUtilizationPercent).toBe(50);

    // Anonymization preserves numeric utilization percentage.
    const anonymous = anonymizeInfrastructureMapModel(model);
    const anonHost = hostsOf(anonymous.blocks).find((entry) => entry.id === 'pve-busy')!;
    expect(anonHost.linkUtilizationPercent).toBe(84);
    expect(anonHost.sections[0].items[0].linkUtilizationPercent).toBe(50);
  });

  it('extracts published ports from Docker containers, Swarm endpointPorts, and TrueNAS apps', () => {
    const model = buildInfrastructureMapModel([
      resource({ id: 'dock-1', type: 'docker-host', name: 'dock-1', platformType: 'docker' }),
      resource({
        id: 'c-swarm',
        type: 'app-container',
        name: 'gateway-svc',
        platformType: 'docker',
        parentId: 'dock-1',
        status: 'running',
        docker: {
          ports: [{ publicPort: 8080, privatePort: 80 }],
          endpointPorts: [
            { publishedPort: 443, targetPort: 443, protocol: 'tcp' },
            { publishedPort: 8080, targetPort: 8080, protocol: 'tcp' },
          ],
        },
      }),
      resource({ id: 'nas-1', type: 'agent', name: 'truenas-box', platformType: 'truenas' }),
      resource({
        id: 'tn-app',
        type: 'app-container',
        name: 'immich',
        platformType: 'truenas',
        parentId: 'nas-1',
        status: 'running',
        truenas: {
          app: {
            usedPorts: [
              { containerPort: 2283, hostPorts: [{ hostPort: 30041, hostIp: '0.0.0.0' }] },
              { containerPort: 80, hostPorts: [{ hostPort: 8081 }] },
            ],
            containers: [
              {
                serviceName: 'server',
                portConfig: [
                  { containerPort: 443, hostPorts: [{ hostPort: 8443 }, { hostPort: 30041 }] },
                  { containerPort: 9090, hostPorts: [{ hostPort: 9090 }] },
                ],
              },
            ],
          },
        },
      }),
    ]);

    const dock = hostNamed(model.blocks, 'dock-1');
    expect(dock.sections[0].items[0].detail).toBe(':443, 8080');

    const nas = hostNamed(model.blocks, 'truenas-box');
    expect(nas.sections[0].items[0].detail).toBe(':8081, 8443, 9090 +1');

    // Numeric published ports stay preserved when names are hidden.
    const anonymous = anonymizeInfrastructureMapModel(model);
    const anonNas = hostsOf(anonymous.blocks).find((entry) => entry.id === 'nas-1')!;
    expect(anonNas.sections[0].items[0].detail).toBe(':8081, 8443, 9090 +1');
  });

  it('matches Kubernetes Services and Ingresses factually by cluster, namespace, and selector, and strips Ingress hosts when anonymized', () => {
    const model = buildInfrastructureMapModel([
      resource({ id: 'k8s-a', type: 'k8s-cluster', name: 'prod-k8s', platformType: 'kubernetes' }),
      resource({
        id: 'k8s-b',
        type: 'k8s-cluster',
        name: 'staging-k8s',
        platformType: 'kubernetes',
      }),
      resource({
        id: 'pod-web',
        type: 'pod',
        name: 'web-7c9d',
        platformType: 'kubernetes',
        parentId: 'k8s-a',
        status: 'running',
        kubernetes: {
          namespace: 'apps',
          labels: { app: 'web', tier: 'frontend' },
        },
      }),
      resource({
        id: 'pod-partial',
        type: 'pod',
        name: 'web-worker-1',
        platformType: 'kubernetes',
        parentId: 'k8s-a',
        status: 'running',
        kubernetes: {
          namespace: 'apps',
          labels: { app: 'web' },
        },
      }),
      resource({
        id: 'pod-default-ns',
        type: 'pod',
        name: 'metrics-0',
        platformType: 'kubernetes',
        parentId: 'k8s-a',
        status: 'running',
        kubernetes: {
          labels: { app: 'metrics' },
        },
      }),
      resource({
        id: 'pod-other-cluster',
        type: 'pod',
        name: 'web-staging',
        platformType: 'kubernetes',
        parentId: 'k8s-b',
        status: 'running',
        kubernetes: {
          namespace: 'apps',
          labels: { app: 'web', tier: 'frontend' },
        },
      }),
      // LoadBalancer service matching pod-web (externalIps must never leak into detail).
      resource({
        id: 'svc-web-lb',
        type: 'k8s-service',
        name: 'web-svc',
        platformType: 'kubernetes',
        parentId: 'k8s-a',
        kubernetes: {
          namespace: 'apps',
          serviceType: 'LoadBalancer',
          externalIps: ['203.0.113.42'],
          servicePorts: [
            { port: 443, targetPort: '8443', nodePort: 31443 },
            { port: 80, targetPort: '8080', nodePort: 31080 },
          ],
          selector: { app: 'web', tier: 'frontend' },
        },
      }),
      // ClusterIP service matching pod-web (no published ports, but matched by Ingress).
      resource({
        id: 'svc-web-internal',
        type: 'k8s-service',
        name: 'web-internal',
        platformType: 'kubernetes',
        parentId: 'k8s-a',
        kubernetes: {
          namespace: 'apps',
          serviceType: 'ClusterIP',
          servicePorts: [{ port: 9000, targetPort: '9000' }],
          selector: { app: 'web', tier: 'frontend' },
        },
      }),
      // NodePort service in default namespace matching pod-default-ns.
      resource({
        id: 'svc-metrics-np',
        type: 'k8s-service',
        name: 'metrics-np',
        platformType: 'kubernetes',
        parentId: 'k8s-a',
        kubernetes: {
          serviceType: 'NodePort',
          servicePorts: [{ port: 9090, nodePort: 30090 }],
          selector: { app: 'metrics' },
        },
      }),
      // Ingress routing to web-internal in same cluster + namespace.
      resource({
        id: 'ing-web',
        type: 'k8s-ingress',
        name: 'web-ingress',
        platformType: 'kubernetes',
        parentId: 'k8s-a',
        kubernetes: {
          namespace: 'apps',
          serviceName: 'web-internal',
          hosts: ['WWW.Shop.Example.Test', 'shop.example.test', 'shop.example.test', '*'],
        },
      }),
      // Ingress in another namespace must NOT match pod-web.
      resource({
        id: 'ing-wrong-ns',
        type: 'k8s-ingress',
        name: 'other-ingress',
        platformType: 'kubernetes',
        parentId: 'k8s-a',
        kubernetes: {
          namespace: 'other',
          serviceName: 'web-internal',
          hosts: ['wrong-ns.example.test'],
        },
      }),
    ]);

    const prod = hostNamed(model.blocks, 'prod-k8s');
    const appsSection = prod.sections.find((section) => section.label === 'apps')!;
    const defaultSection = prod.sections.find((section) => section.label === 'default')!;
    const webPod = appsSection.items.find((item) => item.id === 'pod-web')!;
    const partialPod = appsSection.items.find((item) => item.id === 'pod-partial')!;
    const metricsPod = defaultSection.items.find((item) => item.id === 'pod-default-ns')!;

    expect(webPod.detail).toBe(':80, 443');
    expect(webPod.detail).not.toContain('203.0.113.42');
    expect(webPod.ingressHosts).toEqual(['shop.example.test', 'www.shop.example.test']);
    expect(partialPod.detail).toBeUndefined();
    expect(partialPod.ingressHosts).toBeUndefined();
    expect(metricsPod.detail).toBe(':30090');
    expect(metricsPod.ingressHosts).toBeUndefined();

    const staging = hostNamed(model.blocks, 'staging-k8s');
    const stagingPod = staging.sections[0].items[0];
    expect(stagingPod.detail).toBeUndefined();
    expect(stagingPod.ingressHosts).toBeUndefined();

    // Anonymization strips Ingress hostnames while preserving numeric Service ports.
    const anonymous = anonymizeInfrastructureMapModel(model);
    const anonProd = hostsOf(anonymous.blocks).find((host) => host.id === 'k8s-a')!;
    const anonWebPod = anonProd.sections
      .flatMap((section) => section.items)
      .find((item) => item.id === 'pod-web')!;
    expect(anonWebPod.ingressHosts).toBeUndefined();
    expect(anonWebPod.detail).toBe(':80, 443');
    expect(JSON.stringify(anonymous)).not.toContain('shop.example.test');
    expect(JSON.stringify(anonymous)).not.toContain('203.0.113.42');
  });

  it('extracts host hardware specs, version labels, VMIDs, Compose projects, and pool metadata, and strips names under Hide names', () => {
    const model = buildInfrastructureMapModel([
      resource({
        id: 'pve-node',
        type: 'agent',
        name: 'rack-pve',
        platformType: 'proxmox-pve',
        proxmox: {
          cpus: 16,
          pveVersion: 'pve-manager/8.3.1/c1689ccb1065a83b',
          memory: { total: 64 * GIB },
        },
        agent: { cpuCount: 8, memory: { total: 32 * GIB } },
      }),
      resource({
        id: 'vm-102',
        type: 'vm',
        name: 'gitlab-runner',
        platformType: 'proxmox-pve',
        parentId: 'pve-node',
        status: 'running',
        proxmox: { vmid: 102 },
      }),
      resource({
        id: 'ct-bad-vmid',
        type: 'system-container',
        name: 'scratch',
        platformType: 'proxmox-pve',
        parentId: 'pve-node',
        status: 'running',
        proxmox: { vmid: 0 },
      }),
      resource({
        id: 'nvme-pool',
        type: 'storage',
        name: 'nvme-pool',
        platformType: 'proxmox-pve',
        parentId: 'pve-node',
        disk: { current: 62, total: 4000 * GIB, used: 2480 * GIB },
        storage: { vdevLayout: 'mirror', type: 'zfspool' },
      }),
      resource({
        id: 'dock-host',
        type: 'docker-host',
        name: 'docker-box',
        platformType: 'docker',
        docker: {
          cpus: 12,
          dockerVersion: '27.3.1',
          memory: { total: 32 * GIB },
        },
      }),
      resource({
        id: 'c-media-1',
        type: 'app-container',
        name: 'sonarr',
        platformType: 'docker',
        parentId: 'dock-host',
        status: 'running',
        docker: { composeProject: '  media-stack  ' },
      }),
      resource({
        id: 'c-blank-project',
        type: 'app-container',
        name: 'redis',
        platformType: 'docker',
        parentId: 'dock-host',
        status: 'running',
        docker: { composeProject: '   ' },
      }),
      resource({
        id: 'pbs-box',
        type: 'pbs',
        name: 'pbs-main',
        platformType: 'proxmox-pbs',
        pbs: { version: '3.2.7' },
        memory: { current: 25, total: 16 * GIB, used: 4 * GIB },
      }),
      resource({
        id: 'linux-box',
        type: 'agent',
        name: 'edge-linux',
        platformType: 'agent',
        agent: {
          cpuCount: 4,
          osName: 'Debian GNU/Linux',
          osVersion: '12 (bookworm)',
          memory: { total: 8 * GIB },
        },
      }),
      resource({
        id: 'long-os-box',
        type: 'agent',
        name: 'enterprise-box',
        platformType: 'agent',
        agent: {
          osName: 'Red Hat Enterprise Linux',
          osVersion: '9.4',
        },
      }),
    ]);

    const pve = hostNamed(model.blocks, 'rack-pve');
    expect(pve).toMatchObject({
      cpuCores: 16,
      memoryTotalBytes: 64 * GIB,
      versionLabel: 'PVE 8.3',
    });
    expect(pve.sections[0].items[0].vmid).toBe(102);
    expect(pve.sections[1].items[0].vmid).toBeUndefined();
    expect(pve.pools[0]).toMatchObject({
      vdevLayout: 'mirror',
      storageType: 'zfspool',
    });

    const dock = hostNamed(model.blocks, 'docker-box');
    expect(dock).toMatchObject({
      cpuCores: 12,
      memoryTotalBytes: 32 * GIB,
      versionLabel: 'Docker 27.3',
    });
    expect(dock.sections[0].items.find((item) => item.id === 'c-media-1')?.composeProject).toBe(
      'media-stack',
    );
    expect(
      dock.sections[0].items.find((item) => item.id === 'c-blank-project')?.composeProject,
    ).toBeUndefined();

    expect(hostNamed(model.blocks, 'pbs-main')).toMatchObject({
      memoryTotalBytes: 16 * GIB,
      versionLabel: 'PBS 3.2',
    });
    expect(hostNamed(model.blocks, 'edge-linux')).toMatchObject({
      cpuCores: 4,
      memoryTotalBytes: 8 * GIB,
      versionLabel: 'Debian 12',
    });
    const longOsLabel = hostNamed(model.blocks, 'enterprise-box').versionLabel;
    expect(longOsLabel).toBeDefined();
    expect(longOsLabel!.length).toBeLessThanOrEqual(18);

    // Hide names strips composeProject and vmid while preserving hardware specs, versions, and pool layouts.
    const anonymous = anonymizeInfrastructureMapModel(model);
    const anonPve = hostsOf(anonymous.blocks).find((host) => host.id === 'pve-node')!;
    const anonDock = hostsOf(anonymous.blocks).find((host) => host.id === 'dock-host')!;
    expect(anonPve).toMatchObject({
      cpuCores: 16,
      memoryTotalBytes: 64 * GIB,
      versionLabel: 'PVE 8.3',
    });
    expect(anonPve.sections[0].items[0].vmid).toBeUndefined();
    expect(anonPve.pools[0]).toMatchObject({
      vdevLayout: 'mirror',
      storageType: 'zfspool',
    });
    expect(
      anonDock.sections[0].items.find((item) => item.id === 'c-media-1')?.composeProject,
    ).toBeUndefined();
    expect(JSON.stringify(anonymous)).not.toContain('media-stack');
  });

  it('extracts host temperature across Proxmox, Docker, universal, and agent sensors while ignoring invalid values', () => {
    const model = buildInfrastructureMapModel([
      resource({
        id: 'pve-temp',
        type: 'agent',
        name: 'pve-hot',
        platformType: 'proxmox-pve',
        proxmox: { temperature: 48.4 },
      }),
      resource({
        id: 'dock-temp',
        type: 'docker-host',
        name: 'docker-hot',
        platformType: 'docker',
        docker: { temperature: 61.6 },
      }),
      resource({
        id: 'agent-temp',
        type: 'agent',
        name: 'linux-sensors',
        platformType: 'agent',
        proxmox: { temperature: 0 },
        agent: {
          sensors: {
            temperatureCelsius: {
              cpu_package: 54.2,
              core_0: 57.6,
              cold: 0,
              sub_one: 0.5,
              wild: 151,
              broken: Number.NaN,
            },
          },
        },
      }),
      resource({
        id: 'universal-temp',
        type: 'agent',
        name: 'universal-box',
        platformType: 'agent',
        temperature: 43.3,
      }),
      resource({
        id: 'invalid-temp',
        type: 'agent',
        name: 'bad-sensors',
        platformType: 'proxmox-pve',
        proxmox: { temperature: Number.POSITIVE_INFINITY },
        temperature: -4,
        agent: {
          sensors: {
            temperatureCelsius: { zero: 0, negative: -10, over: 160, nan: Number.NaN },
          },
        },
      }),
    ]);

    expect(hostNamed(model.blocks, 'pve-hot').temperatureC).toBe(48);
    expect(hostNamed(model.blocks, 'docker-hot').temperatureC).toBe(62);
    expect(hostNamed(model.blocks, 'linux-sensors').temperatureC).toBe(58);
    expect(hostNamed(model.blocks, 'universal-box').temperatureC).toBe(43);
    expect(hostNamed(model.blocks, 'bad-sensors').temperatureC).toBeUndefined();
  });

  it('summarizes child physical disks, max disk temperature, and unhealthy count, and marks the hosts that need attention', () => {
    const model = buildInfrastructureMapModel([
      resource({
        id: 'pve-1',
        type: 'agent',
        name: 'secret-pve',
        platformType: 'proxmox-pve',
        proxmox: { temperature: 51.2 },
      }),
      resource({
        id: 'disk-nvme-1',
        type: 'physical_disk',
        name: 'Samsung 990 Pro',
        platformType: 'proxmox-pve',
        parentId: 'pve-1',
        status: 'online',
        physicalDisk: {
          diskType: 'NVMe',
          model: 'Samsung-990-PRO-Secret',
          serial: 'SN-SECRET-001',
          temperature: 46.6,
          health: 'PASSED',
        },
      }),
      resource({
        id: 'disk-nvme-2',
        type: 'physical_disk',
        name: 'WD Black',
        platformType: 'proxmox-pve',
        parentId: 'pve-1',
        status: 'online',
        physicalDisk: { diskType: 'nvme', temperature: 121, health: 'OK' },
      }),
      ...Array.from({ length: 4 }, (_, index) =>
        resource({
          id: `disk-hdd-${index}`,
          type: 'physical_disk',
          name: `Seagate Exos ${index}`,
          platformType: 'proxmox-pve',
          parentId: 'pve-1',
          status: index === 0 ? 'degraded' : 'online',
          physicalDisk: {
            diskType: index % 2 === 0 ? 'HDD' : 'hdd',
            temperature: index === 1 ? 39.2 : 0,
            health: index === 2 ? 'PREFAIL' : 'PASSED',
          },
        }),
      ),
      resource({
        id: 'nas-1',
        type: 'agent',
        name: 'generic-nas',
        platformType: 'truenas',
      }),
      resource({
        id: 'pool-1',
        type: 'storage',
        name: 'tank',
        platformType: 'truenas',
        parentId: 'nas-1',
      }),
      resource({
        id: 'generic-1',
        type: 'physical_disk',
        name: 'sda',
        platformType: 'truenas',
        parentId: 'pool-1',
        status: 'online',
        physicalDisk: { diskType: 'sata', temperature: 34, health: 'PASSED' },
      }),
      resource({
        id: 'generic-2',
        type: 'physical_disk',
        name: 'sdb',
        platformType: 'truenas',
        parentId: 'pool-1',
        status: 'online',
        physicalDisk: { diskType: 'sas', temperature: 36.4, health: 'warning' },
      }),
      resource({
        id: 'generic-3',
        type: 'physical_disk',
        name: 'sdc',
        platformType: 'truenas',
        parentId: 'nas-1',
        status: 'online',
        physicalDisk: { temperature: Number.NaN },
      }),
      resource({
        id: 'mixed-host',
        type: 'agent',
        name: 'mixed-box',
        platformType: 'agent',
      }),
      resource({
        id: 'mix-ssd',
        type: 'physical_disk',
        name: 'ssd-0',
        parentId: 'mixed-host',
        physicalDisk: { diskType: 'ssd', health: 'OK' },
      }),
      resource({
        id: 'mix-other',
        type: 'physical_disk',
        name: 'raw-0',
        parentId: 'mixed-host',
        physicalDisk: { diskType: 'usb', health: 'OK' },
      }),
    ]);

    const pve = hostNamed(model.blocks, 'secret-pve');
    expect(pve).toMatchObject({
      temperatureC: 51,
      diskSummary: '2× NVMe · 4× HDD',
      diskMaxTempC: 47,
      unhealthyDiskCount: 2,
    });
    expect(pve.sections).toEqual([]);

    const nas = hostNamed(model.blocks, 'generic-nas');
    expect(nas).toMatchObject({
      diskSummary: '3 disks',
      diskMaxTempC: 36,
      unhealthyDiskCount: 1,
    });

    const mixed = hostNamed(model.blocks, 'mixed-box');
    expect(mixed.diskSummary).toBe('1× SSD · 1× Disk');
    expect(mixed.diskMaxTempC).toBeUndefined();
    expect(mixed.unhealthyDiskCount).toBeUndefined();

    // Disks add nothing to the totals; each host with an unhealthy one needs attention.
    expect(Object.fromEntries(model.totals.map((total) => [total.label, total.count]))).toEqual({
      Hosts: 3,
      Storage: 1,
    });
    expect(model.attentionCount).toBe(2);

    // Anonymization preserves generic thermal and disk summaries while revealing no names or serials.
    const anonymous = anonymizeInfrastructureMapModel(model);
    const anonPve = hostsOf(anonymous.blocks).find((host) => host.id === 'pve-1')!;
    const anonNas = hostsOf(anonymous.blocks).find((host) => host.id === 'nas-1')!;
    expect(anonPve).toMatchObject({
      name: 'Proxmox 1',
      temperatureC: 51,
      diskSummary: '2× NVMe · 4× HDD',
      diskMaxTempC: 47,
      unhealthyDiskCount: 2,
    });
    expect(anonNas).toMatchObject({
      name: 'TrueNAS 1',
      diskSummary: '3 disks',
      diskMaxTempC: 36,
      unhealthyDiskCount: 1,
    });
    const serialized = JSON.stringify(anonymous);
    expect(serialized).not.toContain('secret-pve');
    expect(serialized).not.toContain('Samsung-990-PRO-Secret');
    expect(serialized).not.toContain('SN-SECRET-001');
  });

  it('extracts uptime, pending updates, backup recency, and ZFS pool anomalies while preserving them under Hide names', () => {
    const backupIso = '2026-11-26T03:30:00Z';
    const model = buildInfrastructureMapModel([
      resource({
        id: 'pve-up',
        type: 'agent',
        name: 'secret-pve-1',
        platformType: 'proxmox-pve',
        status: 'online',
        proxmox: { uptime: 1_209_600.6, pendingUpdates: 7 },
      }),
      resource({
        id: 'pve-down',
        type: 'agent',
        name: 'pve-offline',
        platformType: 'proxmox-pve',
        status: 'offline',
        proxmox: { uptime: 86_400, pendingUpdates: 0 },
      }),
      resource({
        id: 'dock-up',
        type: 'docker-host',
        name: 'secret-docker',
        platformType: 'docker',
        status: 'online',
        docker: { uptimeSeconds: 7_200.4, updatesAvailableCount: 4 },
      }),
      resource({
        id: 'agent-up',
        type: 'agent',
        name: 'linux-agent',
        platformType: 'agent',
        status: 'online',
        agent: {
          uptimeSeconds: 172_800.2,
          packageUpdates: { supported: true, pendingCount: 12 },
        },
      }),
      resource({
        id: 'agent-unsupported',
        type: 'agent',
        name: 'unsupported-agent',
        platformType: 'agent',
        status: 'online',
        agent: {
          uptimeSeconds: -10,
          packageUpdates: { supported: false, pendingCount: 9 },
        },
      }),
      resource({
        id: 'pbs-up',
        type: 'pbs',
        name: 'pbs-vault',
        platformType: 'proxmox-pbs',
        status: 'online',
        pbs: { uptimeSeconds: 43_200 },
      }),
      resource({
        id: 'vm-running',
        type: 'vm',
        name: 'secret-db',
        platformType: 'proxmox-pve',
        parentId: 'pve-up',
        status: 'running',
        proxmox: {
          uptime: 345_600.4,
          pendingUpdates: 3,
          lastBackup: `  ${backupIso}  `,
        },
      }),
      resource({
        id: 'vm-stopped',
        type: 'vm',
        name: 'stopped-vm',
        platformType: 'proxmox-pve',
        parentId: 'pve-up',
        status: 'stopped',
        proxmox: {
          uptime: 9_999,
          pendingUpdates: 1.5,
          lastBackup: 'not-a-valid-date',
        },
      }),
      resource({
        id: 'vm-critical',
        type: 'vm',
        name: 'critical-vm',
        platformType: 'proxmox-pve',
        parentId: 'pve-up',
        status: 'running',
        health: { verdict: 'critical', reasons: [{ code: 'unreachable' }] },
        proxmox: { uptime: 12_345, lastBackup: '   ' },
      }),
      resource({
        id: 'c-update',
        type: 'app-container',
        name: 'grafana',
        platformType: 'docker',
        parentId: 'dock-up',
        status: 'running',
        docker: {
          uptimeSeconds: 14_400.7,
          updateStatus: { updateAvailable: true },
        },
      }),
      resource({
        id: 'pool-healthy',
        type: 'storage',
        name: 'tank-ok',
        platformType: 'proxmox-pve',
        parentId: 'pve-up',
        storage: {
          type: 'zfspool',
          zfsPoolState: 'online',
          syncAction: 'scrub',
          zfsReadErrors: 0,
          zfsWriteErrors: 0,
          zfsChecksumErrors: 0,
        },
      }),
      resource({
        id: 'pool-degraded',
        type: 'storage',
        name: 'secret-tank-deg',
        platformType: 'proxmox-pve',
        parentId: 'pve-up',
        storage: {
          type: 'zfspool',
          zfsPoolState: ' degraded ',
          rebuildInProgress: true,
          zfsReadErrors: 1,
          zfsWriteErrors: 2,
          zfsChecksumErrors: 4,
        },
      }),
      resource({
        id: 'pool-array-recover',
        type: 'storage',
        name: 'array-rebuild',
        platformType: 'proxmox-pve',
        parentId: 'pve-up',
        storage: {
          arrayState: 'faulted',
          syncAction: 'Resilvering',
          zfsReadErrors: -5,
          zfsWriteErrors: Number.NaN,
          zfsChecksumErrors: 3,
        },
      }),
      resource({
        id: 'pool-array-healthy',
        type: 'storage',
        name: 'array-started',
        platformType: 'proxmox-pve',
        parentId: 'pve-up',
        storage: {
          arrayState: 'Started',
          syncAction: 'idle',
        },
      }),
    ]);

    const pveUp = hostNamed(model.blocks, 'secret-pve-1');
    expect(pveUp.uptimeSeconds).toBe(1_209_601);
    expect(pveUp.pendingUpdates).toBe(7);

    const pveDown = hostNamed(model.blocks, 'pve-offline');
    expect(pveDown.uptimeSeconds).toBeUndefined();
    expect(pveDown.pendingUpdates).toBeUndefined();

    const dockUp = hostNamed(model.blocks, 'secret-docker');
    expect(dockUp.uptimeSeconds).toBe(7_200);
    expect(dockUp.pendingUpdates).toBe(4);

    const agentUp = hostNamed(model.blocks, 'linux-agent');
    expect(agentUp.uptimeSeconds).toBe(172_800);
    expect(agentUp.pendingUpdates).toBe(12);

    const agentUnsupported = hostNamed(model.blocks, 'unsupported-agent');
    expect(agentUnsupported.uptimeSeconds).toBeUndefined();
    expect(agentUnsupported.pendingUpdates).toBeUndefined();

    expect(hostNamed(model.blocks, 'pbs-vault').uptimeSeconds).toBe(43_200);

    const vmRunning = pveUp.sections[0].items.find((item) => item.id === 'vm-running')!;
    expect(vmRunning).toMatchObject({
      uptimeSeconds: 345_600,
      pendingUpdates: 3,
      lastBackupAt: backupIso,
    });

    const vmStopped = pveUp.sections[0].items.find((item) => item.id === 'vm-stopped')!;
    expect(vmStopped.uptimeSeconds).toBeUndefined();
    expect(vmStopped.pendingUpdates).toBeUndefined();
    expect(vmStopped.lastBackupAt).toBeUndefined();

    const vmCritical = pveUp.sections[0].items.find((item) => item.id === 'vm-critical')!;
    expect(vmCritical.uptimeSeconds).toBeUndefined();
    expect(vmCritical.lastBackupAt).toBeUndefined();

    // Go zero time and Unix epoch sentinels are absent backups, not historical dates (#7657).
    const sentinelModel = buildInfrastructureMapModel([
      resource({ id: 'pve-s', type: 'agent', name: 'pve-s', platformType: 'proxmox-pve' }),
      resource({
        id: 'ct-zero',
        type: 'system-container',
        name: 'ct-zero',
        platformType: 'proxmox-pve',
        parentId: 'pve-s',
        status: 'running',
        proxmox: { lastBackup: '0001-01-01T00:00:00Z' },
      }),
      resource({
        id: 'ct-zero-offset',
        type: 'system-container',
        name: 'ct-zero-offset',
        platformType: 'proxmox-pve',
        parentId: 'pve-s',
        status: 'running',
        proxmox: { lastBackup: '0001-01-01T00:00:00+00:00' },
      }),
      resource({
        id: 'ct-epoch',
        type: 'system-container',
        name: 'ct-epoch',
        platformType: 'proxmox-pve',
        parentId: 'pve-s',
        status: 'running',
        proxmox: { lastBackup: '1970-01-01T00:00:00Z' },
      }),
      resource({
        id: 'ct-invalid-cal',
        type: 'system-container',
        name: 'ct-invalid-cal',
        platformType: 'proxmox-pve',
        parentId: 'pve-s',
        status: 'running',
        proxmox: { lastBackup: '2026-09-31T00:00:00Z' },
      }),
      resource({
        id: 'ct-valid',
        type: 'system-container',
        name: 'ct-valid',
        platformType: 'proxmox-pve',
        parentId: 'pve-s',
        status: 'running',
        proxmox: { lastBackup: backupIso },
      }),
    ]);
    const sentinelItems = hostNamed(sentinelModel.blocks, 'pve-s').sections[0].items;
    expect(sentinelItems.find((item) => item.id === 'ct-zero')?.lastBackupAt).toBeUndefined();
    expect(
      sentinelItems.find((item) => item.id === 'ct-zero-offset')?.lastBackupAt,
    ).toBeUndefined();
    expect(sentinelItems.find((item) => item.id === 'ct-epoch')?.lastBackupAt).toBeUndefined();
    expect(
      sentinelItems.find((item) => item.id === 'ct-invalid-cal')?.lastBackupAt,
    ).toBeUndefined();
    expect(sentinelItems.find((item) => item.id === 'ct-valid')?.lastBackupAt).toBe(backupIso);

    const container = dockUp.sections[0].items.find((item) => item.id === 'c-update')!;
    expect(container.uptimeSeconds).toBe(14_401);
    expect(container.pendingUpdates).toBe(1);

    const poolById = (id: string) => pveUp.pools.find((pool) => pool.id === id)!;
    expect(poolById('pool-healthy').zfsState).toBeUndefined();
    expect(poolById('pool-healthy').rebuildInProgress).toBeUndefined();
    expect(poolById('pool-healthy').zfsErrorCount).toBeUndefined();

    expect(poolById('pool-array-healthy').zfsState).toBeUndefined();
    expect(poolById('pool-array-healthy').rebuildInProgress).toBeUndefined();

    expect(poolById('pool-degraded')).toMatchObject({
      zfsState: 'DEGRADED',
      rebuildInProgress: true,
      zfsErrorCount: 7,
    });

    expect(poolById('pool-array-recover')).toMatchObject({
      zfsState: 'FAULTED',
      rebuildInProgress: true,
      zfsErrorCount: 3,
    });

    // Anonymization preserves all operational telemetry while stripping names.
    const anonymous = anonymizeInfrastructureMapModel(model);
    const anonPve = hostsOf(anonymous.blocks).find((host) => host.id === 'pve-up')!;
    expect(anonPve).toMatchObject({
      uptimeSeconds: 1_209_601,
      pendingUpdates: 7,
    });
    expect(anonPve.sections[0].items.find((item) => item.id === 'vm-running')).toMatchObject({
      uptimeSeconds: 345_600,
      pendingUpdates: 3,
      lastBackupAt: backupIso,
    });
    expect(anonPve.pools.find((pool) => pool.id === 'pool-degraded')).toMatchObject({
      zfsState: 'DEGRADED',
      rebuildInProgress: true,
      zfsErrorCount: 7,
    });
    const serialized = JSON.stringify(anonymous);
    expect(serialized).not.toContain('secret-pve-1');
    expect(serialized).not.toContain('secret-db');
    expect(serialized).not.toContain('secret-tank-deg');
  });

  it('normalizes raw darwin OS names to macOS in host version labels', () => {
    const model = buildInfrastructureMapModel([
      resource({
        id: 'mac-mini',
        type: 'agent',
        name: 'mac-mini.local',
        platformType: 'generic',
        agent: { osName: 'darwin', osVersion: '27.0.1' },
      }),
    ]);
    expect(hostNamed(model.blocks, 'mac-mini.local').versionLabel).toBe('macOS');
  });

  it('extracts host GPU telemetry and workload hardware accelerators and anonymizes GPU model names', () => {
    const model = buildInfrastructureMapModel([
      resource({
        id: 'gpu-host',
        type: 'agent',
        name: 'ai-box',
        platformType: 'generic',
        agent: {
          sensors: {
            gpu: [
              {
                id: 'gpu0',
                name: 'NVIDIA GeForce RTX 4090',
                utilizationPercent: 64,
                temperatureCelsius: 68.4,
              },
            ],
          },
        },
      }),
      resource({
        id: 'c-frigate',
        type: 'app-container',
        name: 'frigate',
        parentId: 'gpu-host',
        platformType: 'docker',
        docker: {
          accelerators: ['TPU'],
          mounts: [
            { type: 'bind', source: '/dev/dri/renderD128', destination: '/dev/dri/renderD128' },
          ],
        },
      }),
      resource({
        id: 'vm-ollama',
        type: 'vm',
        name: 'ollama-vm',
        parentId: 'gpu-host',
        platformType: 'proxmox-pve',
        proxmox: { vmid: 210, accelerators: ['GPU'] },
      }),
    ]);

    const host = hostNamed(model.blocks, 'ai-box');
    expect(host.gpuSummary).toBe('RTX 4090');
    expect(host.gpuUtilPercent).toBe(64);
    expect(host.gpuTempC).toBe(68);
    const items = host.sections.flatMap((section) => section.items);
    expect(items.find((item) => item.id === 'c-frigate')?.accelerators).toEqual(['iGPU', 'TPU']);
    expect(items.find((item) => item.id === 'vm-ollama')?.accelerators).toEqual(['GPU']);

    const anon = anonymizeInfrastructureMapModel(model);
    const anonHost =
      anon.blocks[0].kind === 'host' ? anon.blocks[0].host : anon.blocks[0].group.hosts[0];
    expect(anonHost.gpuSummary).toBe('GPU');
    expect(anonHost.gpuUtilPercent).toBe(64);
    expect(anonHost.gpuTempC).toBe(68);
    expect(JSON.stringify(anon)).not.toContain('RTX 4090');
  });

  it('drops live network and disk rates for stopped, stale, unknown, or expired telemetry samples', () => {
    const nowMs = Date.parse('2026-11-27T21:00:00Z');
    const freshTs = nowMs - 15_000;
    const expiredTs = nowMs - MAP_LIVE_SAMPLE_MAX_AGE_MS - 30_000;

    const mixedModel = buildInfrastructureMapModel(
      [
        resource({
          id: 'host-fresh',
          type: 'agent',
          name: 'fresh-host',
          platformType: 'proxmox-pve',
          status: 'online',
          lastSeen: freshTs,
          network: { rxBytes: 25_000_000, txBytes: 5_000_000 },
          agent: {
            networkInterfaces: [{ name: 'eno1', addresses: ['10.1.0.10/24'], speedMbps: 1000 }],
          },
        }),
        resource({
          id: 'vm-fresh',
          type: 'vm',
          name: 'fresh-vm',
          platformType: 'proxmox-pve',
          parentId: 'host-fresh',
          status: 'running',
          lastSeen: freshTs,
          network: { rxBytes: 10_000_000, txBytes: 1_000_000 },
          diskIO: { readRate: 8_000_000, writeRate: 500_000 },
        }),
        resource({
          id: 'vm-expired',
          type: 'vm',
          name: 'expired-vm',
          platformType: 'proxmox-pve',
          parentId: 'host-fresh',
          status: 'running',
          lastSeen: expiredTs,
          network: { rxBytes: 50_000_000, txBytes: 2_000_000 },
          diskIO: { readRate: 15_000_000, writeRate: 1_000_000 },
        }),
        resource({
          id: 'vm-stale-health',
          type: 'vm',
          name: 'stale-health-vm',
          platformType: 'proxmox-pve',
          parentId: 'host-fresh',
          status: 'running',
          health: { verdict: 'stale', reasons: [] },
          lastSeen: freshTs,
          network: { rxBytes: 40_000_000, txBytes: 0 },
          diskIO: { readRate: 12_000_000, writeRate: 0 },
        }),
        resource({
          id: 'vm-stopped',
          type: 'vm',
          name: 'stopped-vm',
          platformType: 'proxmox-pve',
          parentId: 'host-fresh',
          status: 'stopped',
          lastSeen: freshTs,
          network: { rxBytes: 20_000_000, txBytes: 0 },
          diskIO: { readRate: 9_000_000, writeRate: 0 },
        }),
      ],
      { nowMs },
    );

    expect(mixedModel.latestSampleAtMs).toBe(freshTs);
    expect(mixedModel.liveSamplesExpired).toBeUndefined();
    const host = hostNamed(mixedModel.blocks, 'fresh-host');
    expect(host.netRxBytes).toBe(25_000_000);
    const items = host.sections.flatMap((section) => section.items);
    const freshVm = items.find((item) => item.id === 'vm-fresh')!;
    expect(freshVm.netRxBytes).toBe(10_000_000);
    expect(freshVm.diskReadBytes).toBe(8_000_000);

    for (const id of ['vm-expired', 'vm-stale-health', 'vm-stopped']) {
      const dropped = items.find((item) => item.id === id)!;
      expect(dropped.netRxBytes).toBeUndefined();
      expect(dropped.netTxBytes).toBeUndefined();
      expect(dropped.diskReadBytes).toBeUndefined();
      expect(dropped.diskWriteBytes).toBeUndefined();
    }

    // When every real timestamp is older than MAP_LIVE_SAMPLE_MAX_AGE_MS, the model flags liveSamplesExpired.
    const expiredModel = buildInfrastructureMapModel(
      [
        resource({
          id: 'host-old',
          type: 'agent',
          name: 'old-host',
          platformType: 'proxmox-pve',
          status: 'online',
          lastSeen: expiredTs,
          network: { rxBytes: 80_000_000, txBytes: 0 },
        }),
      ],
      { nowMs },
    );
    expect(expiredModel.latestSampleAtMs).toBe(expiredTs);
    expect(expiredModel.liveSamplesExpired).toBe(true);
    expect(hostNamed(expiredModel.blocks, 'old-host').netRxBytes).toBeUndefined();

    // A fresh TX or Write sample never revives an expired RX or Read sample on the same resource.
    const splitRateModel = buildInfrastructureMapModel(
      [
        resource({
          id: 'host-split',
          type: 'agent',
          name: 'split-host',
          platformType: 'proxmox-pve',
          status: 'online',
          lastSeen: freshTs,
          network: {
            rxBytes: 80_000_000,
            txBytes: 2_048,
            rxObservedAt: expiredTs,
            txObservedAt: freshTs,
          },
          diskIO: {
            readRate: 50_000_000,
            writeRate: 4_096,
            readObservedAt: expiredTs,
            writeObservedAt: freshTs,
          },
        }),
      ],
      { nowMs },
    );
    const splitHost = hostNamed(splitRateModel.blocks, 'split-host');
    expect(splitHost.netRxBytes).toBeUndefined();
    expect(splitHost.netTxBytes).toBe(2_048);
    expect(splitHost.diskReadBytes).toBeUndefined();
    expect(splitHost.diskWriteBytes).toBe(4_096);
  });

  it('prevents false green health when sourceStatus is stale while preserving stronger failure verdicts', () => {
    const nowMs = Date.parse('2026-12-02T17:50:00Z');
    const freshTs = nowMs - 10_000;

    const freshIso = new Date(freshTs).toISOString();

    const topLevelStale = resource({
      id: 'pve-stale',
      type: 'agent',
      name: 'pve-stale',
      platformType: 'proxmox-pve',
      status: 'online',
      lastSeen: freshTs,
      sourceStatus: {
        proxmox: { status: 'stale', lastSeen: freshIso },
        agent: { status: 'online', lastSeen: freshIso },
      },
      network: { rxBytes: 20_000_000, txBytes: 1_000_000 },
    });
    const nestedStaleWithOkVerdict = resource({
      id: 'vm-nested-stale',
      type: 'vm',
      name: 'vm-nested-stale',
      platformType: 'proxmox-pve',
      parentId: 'pve-stale',
      status: 'running',
      health: { verdict: 'ok', reasons: [] },
      lastSeen: freshTs,
      platformData: {
        sourceStatus: { proxmox: { status: 'STALE' } },
      },
    });
    const criticalWithStaleReason = resource({
      id: 'vm-critical-stale',
      type: 'vm',
      name: 'vm-critical-stale',
      platformType: 'proxmox-pve',
      parentId: 'pve-stale',
      status: 'running',
      health: {
        verdict: 'critical',
        reasons: [
          { code: 'critical_alert', detail: 'cpu' },
          { code: 'telemetry_stale', detail: '15m' },
        ],
      },
      sourceStatus: { proxmox: { status: 'stale' } },
    });
    const offlineWithStaleSource = resource({
      id: 'host-offline-stale',
      type: 'agent',
      name: 'host-offline-stale',
      platformType: 'proxmox-pve',
      status: 'offline',
      sourceStatus: { proxmox: { status: 'stale' } },
    });
    const healthyCurrent = resource({
      id: 'host-current',
      type: 'agent',
      name: 'host-current',
      platformType: 'proxmox-pve',
      status: 'online',
      health: { verdict: 'ok', reasons: [] },
      sourceStatus: { proxmox: { status: 'online' } },
    });

    expect(hasStaleMapSourceStatus(topLevelStale)).toBe(true);
    expect(hasStaleMapSourceStatus(nestedStaleWithOkVerdict)).toBe(true);
    expect(hasStaleMapSourceStatus(healthyCurrent)).toBe(false);

    expect(resolveMapHealth(topLevelStale)).toBe('stale');
    expect(resolveMapHealth(nestedStaleWithOkVerdict)).toBe('stale');
    expect(resolveMapHealth(criticalWithStaleReason)).toBe('critical');
    expect(resolveMapHealth(offlineWithStaleSource)).toBe('critical');
    expect(resolveMapHealth(healthyCurrent)).toBe('ok');

    expect(hasStaleMapResourceTelemetry(topLevelStale)).toBe(true);
    expect(hasStaleMapResourceTelemetry(nestedStaleWithOkVerdict)).toBe(true);
    expect(hasStaleMapResourceTelemetry(criticalWithStaleReason)).toBe(true);
    expect(hasStaleMapResourceTelemetry(offlineWithStaleSource)).toBe(true);
    expect(hasStaleMapResourceTelemetry(healthyCurrent)).toBe(false);

    const model = buildInfrastructureMapModel([topLevelStale, nestedStaleWithOkVerdict], { nowMs });
    const host = hostNamed(model.blocks, 'pve-stale');
    expect(host.health).toBe('stale');
    expect(host.netRxBytes).toBeUndefined();
    expect(host.sections[0].items[0].health).toBe('stale');
  });

  it('says which Proxmox guest a Docker host is only on the id Pulse probed it by', () => {
    const pve = resource({ id: 'pve', type: 'agent', name: 'delly', platformType: 'proxmox-pve' });
    const lxc = (id: string, name: string, sourceId: string): Resource =>
      resource({
        id,
        type: 'system-container',
        name,
        platformType: 'proxmox-pve',
        parentId: 'pve',
        status: 'running',
        proxmox: { sourceId },
      });
    const docker = (id: string, name: string, hostSourceId: string): Resource =>
      resource({ id, type: 'docker-host', name, platformType: 'docker', docker: { hostSourceId } });
    const insideOf = (resources: Resource[], name: string) =>
      hostsOf(buildInfrastructureMapModel(resources).blocks).find(
        (host) => host.platform === 'docker' && host.name === name,
      )?.insideGuestId;

    const frigate = lxc('ct-105', 'frigate', 'homelab:delly:105');
    // Found by probing container 105: the id names the guest.
    expect(
      insideOf(
        [pve, frigate, docker('dock-a', 'frigate', 'proxmox-lxc-docker:homelab:delly:105')],
        'frigate',
      ),
    ).toBe('ct-105');
    // The same name on a machine with its own agent is another machine.
    expect(insideOf([pve, frigate, docker('dock-b', 'frigate', 'machine-4f2a')], 'frigate')).toBe(
      undefined,
    );
    // A probed id that no monitored guest carries places nothing.
    expect(
      insideOf(
        [pve, frigate, docker('dock-c', 'frigate', 'proxmox-lxc-docker:homelab:delly:999')],
        'frigate',
      ),
    ).toBe(undefined);
    // Nor does one that two guests claim.
    expect(
      insideOf(
        [
          pve,
          frigate,
          lxc('ct-105-twin', 'frigate-copy', 'homelab:delly:105'),
          docker('dock-d', 'frigate', 'proxmox-lxc-docker:homelab:delly:105'),
        ],
        'frigate',
      ),
    ).toBe(undefined);
  });

  it('recognizes Unraid host identity, preserves OS version over Docker, resolves standalone VMs, and explains host warnings', () => {
    const tower = resource({
      id: 'agent:tower',
      type: 'agent',
      name: 'Tower',
      platformType: 'docker',
      sources: ['agent', 'docker'],
      status: 'warning',
      health: { verdict: 'attention', reasons: [{ code: 'degraded' }] },
      canonicalIdentity: {
        primaryId: 'agent:tower',
        supersededIds: ['agent:tower-legacy'],
      },
      agent: {
        hostProfile: 'unraid',
        hostname: 'Tower',
        osName: 'Unraid',
        osVersion: '7.0.1',
        storageRiskSummary: 'Tower Array usage above warning threshold',
      },
      docker: {
        dockerVersion: '27.3.1',
      },
    });
    const macMini = resource({
      id: 'agent:mac',
      type: 'agent',
      name: 'RICHARD-MAC-MINI.local',
      platformType: 'agent',
      agent: {
        platform: 'darwin',
        osName: 'darwin',
        osVersion: '15.2',
      },
    });
    const towerArray = resource({
      id: 'storage:tower-array',
      type: 'storage',
      name: 'Tower Array',
      parentId: 'agent:tower',
      status: 'warning',
      disk: {
        current: 82,
        total: 30_000_000_000_000,
        used: 24_600_000_000_000,
        free: 5_400_000_000_000,
      },
    });
    const container = resource({
      id: 'docker:tower/plex',
      type: 'app-container',
      name: 'plex',
      platformType: 'docker',
      parentId: 'agent:tower',
      status: 'running',
      docker: { image: 'lscr.io/linuxserver/plex:latest' },
    });
    // Standalone VM linked via retired canonical ID and another via parentName fallback.
    const vmBySuperseded = resource({
      id: 'vm:tower-haos',
      type: 'vm',
      name: 'HomeAssistant-VM',
      platformType: 'agent',
      parentId: 'agent:tower-legacy',
      status: 'online',
      virtualMachine: { hypervisor: 'libvirt', runtimeState: 'running', vcpus: 4 },
    });
    const vmByParentName = resource({
      id: 'vm:tower-ubuntu',
      type: 'vm',
      name: 'ubuntu-dev',
      platformType: 'agent',
      parentName: 'Tower',
      status: 'online',
      virtualMachine: { hypervisor: 'libvirt', runtimeState: 'running', vcpus: 2 },
    });

    const model = buildInfrastructureMapModel([
      tower,
      macMini,
      towerArray,
      container,
      vmBySuperseded,
      vmByParentName,
    ]);

    const towerHost = hostNamed(model.blocks, 'Tower');
    expect(towerHost.platform).toBe('unraid');
    expect(towerHost.typeLabel).toBe('Unraid server');
    expect(towerHost.platformBadge).toBe('Unraid');
    expect(towerHost.versionLabel).toBe('Unraid 7.0');
    expect(towerHost.attentionPill).toBe('DISK 82%');
    expect(towerHost.attentionReasons).toContain('Tower Array usage above warning threshold');

    const macHost = hostNamed(model.blocks, 'RICHARD-MAC-MINI.local');
    expect(macHost.platform).toBe('machine');
    expect(macHost.platformBadge).toBe('macOS');
    expect(macHost.versionLabel).toBe('macOS');

    // Both standalone VMs and the Docker container must sit under Tower with explicit runtimes.
    const vmSection = towerHost.sections.find((s) => s.key === 'vms');
    const containerSection = towerHost.sections.find((s) => s.key === 'containers');
    expect(vmSection?.items.map((item) => item.name)).toEqual(['HomeAssistant-VM', 'ubuntu-dev']);
    expect(vmSection?.items.every((item) => item.runtimeKind === 'vm')).toBe(true);
    expect(containerSection?.items.map((item) => item.name)).toEqual(['plex']);
    expect(containerSection?.items[0].runtimeKind).toBe('docker');

    // Hide names must redact pool/host names from attentionReasons while keeping safe storage status.
    const hidden = anonymizeInfrastructureMapModel(model);
    const anonTower = hostsOf(hidden.blocks).find((h) => h.id === 'agent:tower')!;
    expect(anonTower.name).toBe('Unraid 1');
    expect(anonTower.platformBadge).toBe('Unraid');
    expect(anonTower.attentionReasons).toEqual(['Storage warning']);
    expect(JSON.stringify(anonTower.attentionReasons)).not.toContain('Tower Array');
  });

  it('resolves shutoff VMs as off, keeps online critical host telemetry, and surfaces availability probe failures', () => {
    const host = resource({
      id: 'agent:critical-host',
      type: 'agent',
      name: 'prod-box',
      platformType: 'agent',
      status: 'online',
      health: { verdict: 'critical', reasons: [{ code: 'alert_critical', detail: 'cpu' }] },
      agent: {
        osName: 'Ubuntu',
        uptimeSeconds: 86_400,
        networkInterfaces: [
          { name: 'eth0', addresses: ['192.168.10.20/24'], speedMbps: 1000, linkUp: true },
          { name: 'eth1', addresses: [], speedMbps: 1000, linkUp: false },
        ],
      },
    });
    const shutoffVm = resource({
      id: 'vm:shutoff',
      type: 'vm',
      name: 'windows-lab',
      platformType: 'agent',
      parentId: 'agent:critical-host',
      status: 'offline',
      virtualMachine: { hypervisor: 'libvirt', runtimeState: 'shutoff', vcpus: 4 },
    });
    const failedCheck = resource({
      id: 'check:nas',
      type: 'network-endpoint',
      name: 'nas:443',
      platformType: 'availability',
      status: 'degraded',
      health: { verdict: 'attention', reasons: [] },
      availability: {
        address: '192.168.10.99',
        protocol: 'https',
        available: false,
        applicationFailureCode: 'tls_handshake_failed',
      },
    });

    const model = buildInfrastructureMapModel([host, shutoffVm, failedCheck]);
    const prodHost = hostNamed(model.blocks, 'prod-box');
    expect(prodHost.health).toBe('critical');
    expect(prodHost.uptimeSeconds).toBe(86_400);
    expect(prodHost.linkDownCount).toBe(1);

    const vmItem = prodHost.sections.flatMap((s) => s.items).find((i) => i.id === 'vm:shutoff')!;
    expect(vmItem.health).toBe('off');

    const checksHost = hostNamed(model.blocks, 'Availability checks');
    const checkItem = checksHost.sections
      .flatMap((s) => s.items)
      .find((c) => c.id === 'check:nas')!;
    expect(checkItem.attentionReasons).toContain('Probe failed (HTTPS, tls handshake failed)');
  });

  it('places Swarm services, Podman hosts, XCP-ng pools, coalesced Docker-in-VM containers, and clusterId Proxmox shared storage', () => {
    const podmanHost = resource({
      id: 'podman:1',
      type: 'docker-host',
      name: 'podman-box',
      platformType: 'docker',
      status: 'online',
      docker: { runtime: 'podman', dockerVersion: '5.1.0' },
    });
    const podmanContainer = resource({
      id: 'podman:1/caddy',
      type: 'app-container',
      name: 'caddy',
      platformType: 'docker',
      parentId: 'podman:1',
      status: 'running',
      docker: {
        image: 'caddy:2',
        networks: [{ name: 'podman' }, { name: 'edge_net' }],
      },
    });
    const swarmService = resource({
      id: 'swarm:1/api',
      type: 'docker-service',
      name: 'api-svc',
      platformType: 'docker',
      parentId: 'podman:1',
      status: 'running',
      docker: {
        image: 'ghcr.io/example/api:latest',
        ports: [{ publicPort: 8080, privatePort: 8080 }],
      },
    });
    const xcp1 = resource({
      id: 'xcp:1',
      type: 'agent',
      name: 'xcp-01',
      platformType: 'agent',
      agent: { platform: 'xcp-ng' },
      clusterId: 'homelab-pool',
      status: 'online',
    });
    const xcp2 = resource({
      id: 'xcp:2',
      type: 'agent',
      name: 'xcp-02',
      platformType: 'agent',
      agent: { platform: 'xcp-ng' },
      clusterId: 'homelab-pool',
      status: 'online',
    });
    const pve1 = resource({
      id: 'pve:1',
      type: 'agent',
      name: 'pve-1',
      platformType: 'proxmox-pve',
      clusterId: 'homelab',
      proxmox: { isClusterMember: true, nodeName: 'pve-1' },
      status: 'online',
    });
    const pve2 = resource({
      id: 'pve:2',
      type: 'agent',
      name: 'pve-2',
      platformType: 'proxmox-pve',
      clusterId: 'homelab',
      proxmox: { isClusterMember: true, nodeName: 'pve-2' },
      status: 'online',
    });
    const cephPool = resource({
      id: 'storage:ceph',
      type: 'storage',
      name: 'ceph-vmdata',
      platformType: 'proxmox-pve',
      clusterId: 'homelab',
      storage: { type: 'rbd', shared: true },
      disk: { current: 54, total: 4_000_000_000_000, used: 2_160_000_000_000 },
    });
    const guestVm = resource({
      id: 'vm:pve1/105',
      type: 'vm',
      name: 'docker-vm',
      platformType: 'proxmox-pve',
      parentId: 'pve:1',
      status: 'running',
      proxmox: { sourceId: 'homelab:pve-1:105' },
    });
    const nestedContainer = resource({
      id: 'docker:vm105/redis',
      type: 'app-container',
      name: 'redis',
      platformType: 'docker',
      parentId: 'vm:pve1/105',
      status: 'running',
      docker: { image: 'redis:7' },
    });
    const hiddenDockerHost = resource({
      id: 'dock:hidden',
      type: 'docker-host',
      name: 'docker-vm',
      platformType: 'docker',
      status: 'degraded',
      health: { verdict: 'attention', reasons: [{ code: 'degraded' }] },
      docker: { hostSourceId: 'proxmox-lxc-docker:homelab:pve-1:105' },
    });

    const model = buildInfrastructureMapModel([
      podmanHost,
      podmanContainer,
      swarmService,
      xcp1,
      xcp2,
      pve1,
      pve2,
      cephPool,
      guestVm,
      nestedContainer,
      hiddenDockerHost,
    ]);

    const podman = hostNamed(model.blocks, 'podman-box');
    expect(podman.platformBadge).toBe('Podman');
    const podmanItems = podman.sections.flatMap((s) => s.items);
    expect(podmanItems.find((i) => i.id === 'podman:1/caddy')?.dockerNetworks).toEqual([
      'edge_net',
    ]);
    const swarmItem = podmanItems.find((i) => i.id === 'swarm:1/api');
    expect(swarmItem?.typeLabel).toBe('Swarm service');
    expect(swarmItem?.detail).toContain('8080');

    const groups = model.blocks.flatMap((b) => (b.kind === 'group' ? [b.group] : []));
    const xcpGroup = groups.find((g) => g.id === 'map:group:xcpng:homelab-pool');
    expect(xcpGroup?.typeLabel).toBe('XCP-ng pool');
    expect(xcpGroup?.hosts.map((h) => h.name)).toEqual(['xcp-01', 'xcp-02']);

    const pveGroup = groups.find((g) => g.id === 'map:group:proxmox:homelab');
    expect(pveGroup?.pools.map((p) => p.id)).toEqual(['storage:ceph']);

    const pve1Host = hostNamed(model.blocks, 'pve-1');
    const redisItem = pve1Host.sections
      .flatMap((s) => s.items)
      .find((i) => i.id === 'docker:vm105/redis');
    expect(redisItem?.parentGuestId).toBe('vm:pve1/105');

    // Hidden insideGuestId Docker host must not inflate summary attentionCount.
    expect(model.attentionCount).toBe(0);
  });

  it('puts a Swarm service on the manager that reported it, not on the first host of the Swarm', () => {
    const node = (id: string, name: string): Resource =>
      resource({
        id,
        type: 'docker-host',
        name,
        platformType: 'docker',
        clusterId: 'edge-swarm',
        docker: { hostSourceId: `${name}-source` },
      });
    const model = buildInfrastructureMapModel([
      node('dock-1', 'app-worker'),
      node('dock-2', 'swarm-manager'),
      resource({
        id: 'svc-web',
        type: 'docker-service',
        name: 'web',
        platformType: 'docker',
        clusterId: 'edge-swarm',
        docker: { hostSourceId: 'swarm-manager-source' },
      }),
    ]);
    const ids = (name: string) =>
      hostNamed(model.blocks, name).sections.flatMap((s) => s.items.map((item) => item.id));
    expect(ids('swarm-manager')).toEqual(['svc-web']);
    expect(ids('app-worker')).toEqual([]);
  });

  it('covers second-audit wire, workload state, template, K8s multi-service ingress, and gateway ownership invariants', () => {
    const pve = resource({
      id: 'pve-node-1',
      type: 'agent',
      name: 'pve-agentless',
      platformType: 'proxmox-pve',
      status: 'online',
      proxmox: { cpuInfo: { cores: 16 } },
    });
    const lxcWithTypeMount = resource({
      id: 'lxc-media',
      type: 'system-container',
      name: 'media-lxc',
      parentId: 'pve-node-1',
      platformType: 'proxmox-pve',
      status: 'running',
      proxmox: {
        vmid: 101,
        disks: [
          {
            device: '/mnt/media',
            mountpoint: '/media',
            type: 'mp0',
            total: 2_000_000_000,
            used: 800_000_000,
            free: 1_200_000_000,
            usage: 40,
          },
        ],
      },
    });
    const templateVm = resource({
      id: 'vm-template',
      type: 'vm',
      name: 'ubuntu-24-template',
      parentId: 'pve-node-1',
      platformType: 'proxmox-pve',
      status: 'stopped',
      proxmox: { vmid: 9000, template: true },
    });
    const stoppedDocker = resource({
      id: 'c-exited',
      type: 'app-container',
      name: 'backup-runner',
      parentId: 'pve-node-1',
      platformType: 'docker',
      status: 'offline',
      docker: { containerState: 'exited' },
    });
    const poweredOffVmware = resource({
      id: 'vmware-off',
      type: 'vm',
      name: 'win-test',
      parentId: 'pve-node-1',
      platformType: 'vmware-vsphere',
      status: 'offline',
      vmware: { powerState: 'poweredOff' },
    });

    // K8s cluster with node-parented pod + multi-service ingress + succeeded job pod
    const k8sCluster = resource({
      id: 'k8s-cluster-1',
      type: 'k8s-cluster',
      name: 'k3s-prod',
      platformType: 'kubernetes',
      status: 'online',
    });
    const k8sNode = resource({
      id: 'k8s-node-1',
      type: 'k8s-node',
      name: 'k3s-worker-1',
      parentId: 'k8s-cluster-1',
      platformType: 'kubernetes',
      status: 'online',
    });
    const k8sService = resource({
      id: 'k8s-svc-api',
      type: 'k8s-service',
      name: 'api-svc',
      parentId: 'k8s-cluster-1',
      platformType: 'kubernetes',
      status: 'online',
      kubernetes: {
        namespace: 'prod',
        serviceName: 'api-svc',
        serviceType: 'ClusterIP',
        selector: { app: 'api' },
      },
    });
    const k8sIngress = resource({
      id: 'k8s-ing-shared',
      type: 'k8s-ingress',
      name: 'shared-ingress',
      parentId: 'k8s-cluster-1',
      platformType: 'kubernetes',
      status: 'online',
      kubernetes: {
        namespace: 'prod',
        serviceName: 'web-svc',
        serviceNames: ['web-svc', 'api-svc'],
        hosts: ['api.lab.example'],
      },
    });
    const k8sPod = resource({
      id: 'k8s-pod-api',
      type: 'pod',
      name: 'api-0',
      parentId: 'k8s-node-1',
      platformType: 'kubernetes',
      status: 'running',
      kubernetes: {
        namespace: 'prod',
        podPhase: 'Running',
        labels: { app: 'api' },
      },
    });
    const k8sJobPod = resource({
      id: 'k8s-pod-job',
      type: 'pod',
      name: 'db-migrate-1',
      parentId: 'k8s-node-1',
      platformType: 'kubernetes',
      status: 'offline',
      kubernetes: {
        namespace: 'prod',
        podPhase: 'Succeeded',
      },
    });

    // Gateway IP answered by both a monitored router VM and an availability check on that IP
    const routerVm = resource({
      id: 'vm-opnsense',
      type: 'vm',
      name: 'opnsense',
      parentId: 'pve-node-1',
      platformType: 'proxmox-pve',
      status: 'running',
      identity: { ips: ['192.168.10.1'] },
    });
    const routerCheck = resource({
      id: 'check-router',
      type: 'network-endpoint',
      name: 'Gateway ICMP',
      platformType: 'availability',
      status: 'online',
      availability: { targetKind: 'router', address: '192.168.10.1', available: true },
    });
    const clientHost = resource({
      id: 'agent-client',
      type: 'agent',
      name: 'workstation',
      platformType: 'agent',
      status: 'online',
      agent: {
        networkInterfaces: [{ name: 'eth0', addresses: ['192.168.10.50/24'] }],
        defaultGateways: [{ address: '192.168.10.1', interface: 'eth0' }],
      },
    });

    const model = buildInfrastructureMapModel([
      pve,
      lxcWithTypeMount,
      templateVm,
      stoppedDocker,
      poweredOffVmware,
      k8sCluster,
      k8sNode,
      k8sService,
      k8sIngress,
      k8sPod,
      k8sJobPod,
      routerVm,
      routerCheck,
      clientHost,
    ]);

    const pveHost = hostNamed(model.blocks, 'pve-agentless');
    expect(pveHost.cpuCores).toBe(16);
    const pveItems = pveHost.sections.flatMap((s) => s.items);
    expect(pveItems.find((i) => i.id === 'lxc-media')?.mounts).toEqual([
      { total: 2_000_000_000, used: 800_000_000 },
    ]);
    expect(pveItems.find((i) => i.id === 'vm-template')).toBeUndefined();
    expect(pveItems.find((i) => i.id === 'c-exited')?.health).toBe('off');
    expect(pveItems.find((i) => i.id === 'vmware-off')?.health).toBe('off');

    const k8sHost = hostNamed(model.blocks, 'k3s-prod');
    const k8sItems = k8sHost.sections.flatMap((s) => s.items);
    expect(k8sItems.find((i) => i.id === 'k8s-pod-api')?.ingressHosts).toEqual(['api.lab.example']);
    expect(k8sItems.find((i) => i.id === 'k8s-pod-job')).toBeUndefined();

    expect(model.connections.gateways).toEqual([
      expect.objectContaining({ address: '192.168.10.1', resourceId: 'vm-opnsense' }),
    ]);
  });

  it('redacts item accelerators, classifies backup-only storage, groups agent Swarm nodes, and guards non-finite pool bytes', () => {
    const swarm1 = resource({
      id: 'agent:swarm-1',
      type: 'agent',
      name: 'swarm-node-1',
      platformType: 'agent',
      clusterId: 'prod-swarm',
      status: 'online',
      docker: { swarm: { nodeId: 'node-1', clusterId: 'prod-swarm' }, dockerVersion: '27.3.1' },
    });
    const swarm2 = resource({
      id: 'agent:swarm-2',
      type: 'agent',
      name: 'swarm-node-2',
      platformType: 'agent',
      clusterId: 'prod-swarm',
      status: 'online',
      docker: { swarm: { nodeId: 'node-2', clusterId: 'prod-swarm' }, dockerVersion: '27.3.1' },
    });
    const aiContainer = resource({
      id: 'docker:swarm-1/frigate',
      type: 'app-container',
      name: 'frigate',
      parentId: 'agent:swarm-1',
      platformType: 'docker',
      status: 'running',
      docker: { accelerators: ['NVIDIA RTX 4090 (secret-lab)', 'Coral USB TPU'] },
    });
    const backupDir = resource({
      id: 'storage:swarm-1:backups',
      type: 'storage',
      name: 'nfs-backups',
      parentId: 'agent:swarm-1',
      platformType: 'proxmox-pve',
      status: 'online',
      storage: { type: 'nfs', content: 'backup' },
      disk: { current: 50, total: Number.POSITIVE_INFINITY, used: Number.NaN },
    });

    const model = buildInfrastructureMapModel([swarm1, swarm2, aiContainer, backupDir]);
    const groups = model.blocks.flatMap((b) => (b.kind === 'group' ? [b.group] : []));
    const swarmGroup = groups.find((g) => g.id === 'map:group:docker:prod-swarm');
    expect(swarmGroup?.hosts.map((h) => h.name)).toEqual(['swarm-node-1', 'swarm-node-2']);
    expect(swarmGroup?.typeLabel).toBe('Swarm');

    const pool = swarmGroup?.hosts[0].pools.find((p) => p.id === 'storage:swarm-1:backups');
    expect(pool?.backup).toBe(true);
    expect(pool?.sizeLabel).toBeUndefined();
    expect(pool?.totalBytes).toBeUndefined();

    const anon = anonymizeInfrastructureMapModel(model);
    const anonText = JSON.stringify(anon);
    expect(anonText).not.toContain('RTX 4090');
    expect(anonText).not.toContain('secret-lab');
    const anonGroup = anon.blocks.find((b) => b.kind === 'group');
    const anonItems =
      anonGroup?.kind === 'group'
        ? anonGroup.group.hosts.flatMap((h) => h.sections.flatMap((s) => s.items))
        : [];
    expect(anonItems.find((i) => i.id === 'docker:swarm-1/frigate')?.accelerators).toEqual([
      'TPU',
      'GPU',
    ]);
  });

  it('derives DISK pill for non-keyword pool names, WARN fallback for bare attention, and pool attentionReasons', () => {
    const host = resource({
      id: 'agent:cache-node',
      type: 'agent',
      name: 'nas-box',
      platformType: 'agent',
      status: 'degraded',
      health: { verdict: 'attention', reasons: [] },
    });
    const hotPool = resource({
      id: 'storage:cachepool',
      type: 'storage',
      name: 'cachepool',
      parentId: 'agent:cache-node',
      platformType: 'agent',
      status: 'online',
      disk: { current: 83, total: 1000, used: 830 },
    });
    const alertPool = resource({
      id: 'storage:nvme0',
      type: 'storage',
      name: 'nvme0',
      parentId: 'agent:cache-node',
      platformType: 'agent',
      status: 'degraded',
      health: { verdict: 'attention', reasons: [] },
      disk: { current: 45, total: 1000, used: 450 },
    });
    const bareWarnHost = resource({
      id: 'agent:bare-warn',
      type: 'agent',
      name: 'bare-warn',
      platformType: 'agent',
      status: 'degraded',
      health: { verdict: 'attention', reasons: [] },
    });
    const alerts = {
      'alert:nvme0': {
        id: 'alert:nvme0',
        type: 'smart',
        level: 'warning' as const,
        resourceId: 'storage:nvme0',
        resourceName: 'nvme0',
        node: 'nas-box',
        instance: 'nas-box',
        message: 'SMART wear warning on nvme0',
        value: 80,
        threshold: 75,
        startTime: new Date().toISOString(),
        acknowledged: false,
      },
    };
    const model = buildInfrastructureMapModel([host, hotPool, alertPool, bareWarnHost], {
      activeAlerts: alerts,
    });
    const nas = hostNamed(model.blocks, 'nas-box');
    expect(nas.attentionPill).toBe('DISK 83%');
    const nvme = nas.pools.find((p) => p.id === 'storage:nvme0')!;
    expect(nvme.attentionReasons).toContain('SMART wear warning on nvme0');
    const bare = hostNamed(model.blocks, 'bare-warn');
    expect(bare.attentionPill).toBe('WARN');
    expect(bare.hasActiveAlert).toBeUndefined();
    const withAlert = buildInfrastructureMapModel([bareWarnHost], {
      activeAlerts: {
        incident: {
          ...alerts['alert:nvme0'],
          resourceId: bareWarnHost.id,
          resourceName: bareWarnHost.name,
        },
      },
    });
    expect(hostNamed(withAlert.blocks, 'bare-warn').hasActiveAlert).toBe(true);

    const anon = anonymizeInfrastructureMapModel(model);
    const anonNas = anon.blocks
      .flatMap((b) => (b.kind === 'host' ? [b.host] : b.group.hosts))
      .find((h) => h.id === 'agent:cache-node')!;
    const anonNvme = anonNas.pools.find((p) => p.id === 'storage:nvme0')!;
    expect(JSON.stringify(anonNvme.attentionReasons ?? [])).not.toContain('nvme0');
  });

  it('prevents false green on explicit collection errors, keeps stronger verdicts ahead, and redacts raw errors under Hide names', () => {
    const pveErrHost = resource({
      id: 'pve:err-host',
      type: 'agent',
      name: 'pve-err',
      platformType: 'proxmox-pve',
      status: 'online',
      health: { verdict: 'ok', reasons: [] },
      sourceStatus: {
        proxmox: {
          status: 'error',
          error: 'dial tcp 192.168.42.10:8006: 401 Unauthorized',
        },
        agent: { status: 'online' },
      },
    });
    const pbsConnErr = resource({
      id: 'pbs:err',
      type: 'pbs',
      name: 'pbs-offsite',
      platformType: 'proxmox-pbs',
      status: 'online',
      pbs: { connectionHealth: 'unhealthy' },
    });
    const staleWithOldError = resource({
      id: 'pve:stale-only',
      type: 'agent',
      name: 'pve-stale-only',
      platformType: 'proxmox-pve',
      status: 'online',
      proxmox: { connectionHealth: 'error' },
      sourceStatus: {
        proxmox: { status: 'stale', error: 'older timeout before silence' },
      },
    });
    const criticalWithErr = resource({
      id: 'k8s:crit',
      type: 'k8s-cluster',
      name: 'prod-k8s',
      platformType: 'kubernetes',
      status: 'online',
      health: { verdict: 'critical', reasons: [{ code: 'critical_alert', detail: 'cpu' }] },
      sourceStatus: {
        kubernetes: { status: 'unauthorized', error: 'token expired' },
      },
    });
    const poweredOffWithErr = resource({
      id: 'vm:off',
      type: 'vm',
      name: 'vm-off',
      parentId: 'pve:err-host',
      platformType: 'proxmox-pve',
      status: 'stopped',
      health: { verdict: 'off', reasons: [] },
      sourceStatus: {
        proxmox: { status: 'error', error: 'API poll failed' },
      },
    });
    const poolWithErr = resource({
      id: 'storage:tank',
      type: 'storage',
      name: 'tank',
      parentId: 'pve:err-host',
      platformType: 'proxmox-pve',
      status: 'online',
      disk: { current: 42, total: 1000, used: 420 },
      sourceStatus: {
        proxmox: { status: 'failed', error: 'storage pool query timed out on 192.168.42.10' },
      },
    });

    expect(hasCollectionErrorMapResourceTelemetry(pveErrHost)).toBe(true);
    expect(getMapCollectionError(pveErrHost)).toEqual({
      sourceLabel: 'Proxmox VE',
      error: 'dial tcp 192.168.42.10:8006: 401 Unauthorized',
    });
    expect(resolveMapHealth(pveErrHost)).toBe('attention');

    expect(hasCollectionErrorMapResourceTelemetry(pbsConnErr)).toBe(true);
    expect(resolveMapHealth(pbsConnErr)).toBe('attention');

    // Explicit source staleness stays quiet stale even with an old retained error or connectionHealth.
    expect(hasCollectionErrorMapResourceTelemetry(staleWithOldError)).toBe(false);
    expect(hasStaleMapSourceStatus(staleWithOldError)).toBe(true);
    expect(resolveMapHealth(staleWithOldError)).toBe('stale');

    // Stronger critical and intentional off verdicts stay ahead of collection errors.
    expect(resolveMapHealth(criticalWithErr)).toBe('critical');
    expect(resolveMapHealth(poweredOffWithErr)).toBe('off');

    const model = buildInfrastructureMapModel([
      pveErrHost,
      pbsConnErr,
      staleWithOldError,
      criticalWithErr,
      poweredOffWithErr,
      poolWithErr,
    ]);
    const pveHost = hostNamed(model.blocks, 'pve-err');
    expect(pveHost.health).toBe('attention');
    expect(pveHost.hasCollectionError).toBe(true);
    expect(pveHost.attentionPill).toBe('POLL ERR');
    expect(pveHost.attentionReasons?.[0]).toContain('Proxmox VE collection error');
    expect(pveHost.attentionReasons?.[0]).toContain('401 Unauthorized');

    const tankPool = pveHost.pools.find((pool) => pool.id === 'storage:tank')!;
    expect(tankPool.health).toBe('attention');
    expect(tankPool.hasCollectionError).toBe(true);
    expect(tankPool.attentionReasons?.[0]).toContain('Proxmox VE collection error');

    const pbsHost = hostNamed(model.blocks, 'pbs-offsite');
    expect(pbsHost.health).toBe('attention');
    expect(pbsHost.hasCollectionError).toBe(true);
    expect(pbsHost.attentionPill).toBe('POLL ERR');
    expect(pbsHost.attentionReasons).toEqual(['PBS collection error']);

    const k8sHost = hostNamed(model.blocks, 'prod-k8s');
    expect(k8sHost.health).toBe('critical');
    expect(k8sHost.hasCollectionError).toBe(true);
    expect(k8sHost.attentionReasons).toContain('Kubernetes collection error: token expired');

    const anon = anonymizeInfrastructureMapModel(model);
    const anonPve = anon.blocks
      .flatMap((b) => (b.kind === 'host' ? [b.host] : b.group.hosts))
      .find((h) => h.id === 'pve:err-host')!;
    expect(anonPve.attentionPill).toBe('POLL ERR');
    expect(anonPve.attentionReasons).toEqual(['Collection error']);
    expect(JSON.stringify(anonPve.attentionReasons)).not.toContain('192.168.42.10');
    const anonTank = anonPve.pools.find((pool) => pool.id === 'storage:tank')!;
    expect(anonTank.attentionReasons).toEqual(['Collection error']);
    expect(JSON.stringify(anonTank.attentionReasons)).not.toContain('192.168.42.10');
  });

  it('links all storage and PBS datastore consumers from storage.consumerIds beyond the 5-item topConsumers cap', () => {
    const pveNode = resource({
      id: 'pve:node1',
      type: 'agent',
      name: 'pve1',
      platformType: 'proxmox-pve',
      status: 'online',
      proxmox: { instance: 'cluster1', nodeName: 'pve1' },
    });
    const pbsNode = resource({
      id: 'pbs:backup01',
      type: 'pbs',
      name: 'pbs-backup',
      platformType: 'proxmox-pbs',
      status: 'online',
    });

    const guests = Array.from({ length: 11 }, (_, idx) => {
      const n = idx + 1;
      const padded = String(n).padStart(2, '0');
      return resource({
        id: `pve:node1:${100 + n}`,
        type: n <= 4 ? 'system-container' : 'vm',
        name: `guest-${padded}`,
        platformType: 'proxmox-pve',
        parentId: 'pve:node1',
        status: 'running',
        proxmox: { instance: 'cluster1', node: 'pve1', vmid: 100 + n },
      });
    });

    const allGuestIds = guests.map((g) => g.id);
    const firstFiveTopConsumers = guests.slice(0, 5).map((g) => ({
      resourceId: g.id,
      resourceType: g.type,
      name: g.name,
      diskCount: 1,
    }));

    const pbsDatastore = resource({
      id: 'pbs:backup01:store-main',
      type: 'datastore',
      name: 'store-main',
      platformType: 'proxmox-pbs',
      parentId: 'pbs:backup01',
      status: 'online',
      disk: { current: 55, total: 4000 * GIB, used: 2200 * GIB },
      storage: {
        type: 'pbs-datastore',
        content: 'backup',
        consumerCount: 11,
        // Include whitespace, a duplicate, and a self-reference to prove sanitization.
        consumerIds: [
          ` ${allGuestIds[0]} `,
          allGuestIds[0],
          'pbs:backup01:store-main',
          '',
          '   ',
          ...allGuestIds.slice(1),
        ],
        topConsumers: firstFiveTopConsumers,
      },
    });

    const pvePool = resource({
      id: 'storage:pve:node1:nvme-pool',
      type: 'storage',
      name: 'nvme-pool',
      platformType: 'proxmox-pve',
      parentId: 'pve:node1',
      status: 'online',
      disk: { current: 42, total: 2000 * GIB, used: 840 * GIB },
      storage: {
        type: 'zfspool',
        content: 'images,rootdir',
        consumerCount: 7,
        consumerIds: allGuestIds.slice(0, 7),
        topConsumers: firstFiveTopConsumers,
      },
    });

    const model = buildInfrastructureMapModel([pveNode, pbsNode, ...guests, pbsDatastore, pvePool]);
    const pbsHost = hostNamed(model.blocks, 'pbs-backup');
    const pveHost = hostNamed(model.blocks, 'pve1');

    const pbsPool = pbsHost.pools.find((pool) => pool.id === 'pbs:backup01:store-main');
    expect(pbsPool?.consumerIds).toEqual(allGuestIds);

    const localPool = pveHost.pools.find((pool) => pool.id === 'storage:pve:node1:nvme-pool');
    expect(localPool?.consumerIds).toEqual(allGuestIds.slice(0, 7));

    const diagram = buildServiceDiagram(model);
    const allLinks = diagram.hostLinks ?? diagram.links;

    const backupLinks = allLinks.filter(
      (link) =>
        link.label === 'backups' &&
        link.toId === 'pbs:backup01:store-main' &&
        link.fromId !== 'pbs:backup01',
    );
    expect(backupLinks.map((link) => link.fromId).sort()).toEqual([...allGuestIds].sort());

    const storageLinks = allLinks.filter(
      (link) =>
        link.label === 'storage' &&
        link.toId === 'storage:pve:node1:nvme-pool' &&
        link.fromId !== 'pve:node1',
    );
    expect(storageLinks.map((link) => link.fromId).sort()).toEqual(
      [...allGuestIds.slice(0, 7)].sort(),
    );

    const backupTiles = [
      ...(diagram.backups?.tiles ?? []),
      ...diagram.hostFrames.flatMap((frame) => frame.pools ?? []),
    ];
    const pbsTile = backupTiles.find((tile) => tile.id === 'pbs:backup01:store-main');
    expect(pbsTile?.links).toContain('Holds backups of guest-01, guest-02, guest-03 +8');

    const eleventhGuestTile = diagram.hostFrames
      .flatMap((frame) => frame.allTiles)
      .find((tile) => tile.id === allGuestIds[10]);
    expect(eleventhGuestTile?.links).toContain('Backed up to store-main');
  });

  it('falls back to storage.topConsumers when storage.consumerIds is absent or blank', () => {
    const pveNode = resource({
      id: 'pve:node1',
      type: 'agent',
      name: 'pve1',
      platformType: 'proxmox-pve',
      status: 'online',
      proxmox: { instance: 'cluster1', nodeName: 'pve1' },
    });
    const legacyOmitted = resource({
      id: 'storage:pve:node1:legacy-omitted',
      type: 'storage',
      name: 'legacy-omitted',
      platformType: 'proxmox-pve',
      parentId: 'pve:node1',
      status: 'online',
      storage: {
        type: 'dir',
        topConsumers: [
          { resourceId: ' pve:node1:101 ', resourceType: 'vm', name: 'vm-101' },
          { resourceId: 'pve:node1:101', resourceType: 'vm', name: 'vm-101' },
          { resourceId: 'storage:pve:node1:legacy-omitted', resourceType: 'storage', name: 'self' },
          { resourceId: 'pve:node1:102', resourceType: 'vm', name: 'vm-102' },
        ],
      },
    });
    const blankConsumerIds = resource({
      id: 'storage:pve:node1:blank-ids',
      type: 'storage',
      name: 'blank-ids',
      platformType: 'proxmox-pve',
      parentId: 'pve:node1',
      status: 'online',
      storage: {
        type: 'dir',
        consumerIds: ['', '   ', 'storage:pve:node1:blank-ids'],
        topConsumers: [{ resourceId: 'pve:node1:103', resourceType: 'vm', name: 'vm-103' }],
      },
    });

    const model = buildInfrastructureMapModel([pveNode, legacyOmitted, blankConsumerIds]);
    const pveHost = hostNamed(model.blocks, 'pve1');

    expect(
      pveHost.pools.find((p) => p.id === 'storage:pve:node1:legacy-omitted')?.consumerIds,
    ).toEqual(['pve:node1:101', 'pve:node1:102']);
    expect(pveHost.pools.find((p) => p.id === 'storage:pve:node1:blank-ids')?.consumerIds).toEqual([
      'pve:node1:103',
    ]);
  });
});
