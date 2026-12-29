import { describe, expect, it, vi } from 'vitest';
import type { Resource } from '@/types/resource';
import {
  buildStandaloneMachineVmCounts,
  buildStandalonePageModel,
  buildStandalonePostureSummary,
  getStandaloneResourceStatusIndicator,
  getStandaloneTabSpecs,
  sortStandaloneResourcesByAttention,
} from '../standalonePageModel';

const resource = (overrides: Partial<Resource>): Resource =>
  ({
    id: overrides.id ?? 'agent-1',
    name: overrides.name ?? overrides.id ?? 'agent-1',
    displayName: overrides.displayName ?? overrides.name ?? overrides.id ?? 'agent-1',
    type: overrides.type ?? 'agent',
    platformId: overrides.platformId ?? 'agent-1',
    platformType: overrides.platformType ?? 'agent',
    sourceType: overrides.sourceType ?? 'agent',
    status: overrides.status ?? 'online',
    lastSeen: overrides.lastSeen ?? 1_700_000_000_000,
    ...overrides,
  }) as Resource;

describe('standalonePageModel', () => {
  it('keeps startup waiting out of the outage and attention counts, then follows recovery or expiry', () => {
    const saved = resource({ status: 'unknown', sourceStatus: { agent: { status: 'pending' } } });
    expect(getStandaloneResourceStatusIndicator(saved)).toEqual({
      variant: 'info',
      label: 'Waiting for first report',
    });
    expect(buildStandalonePostureSummary([saved])).toMatchObject({
      total: 1,
      unknown: 1,
      critical: 0,
      attention: 0,
    });
    const now = Date.now();
    const online = resource({
      status: 'online',
      lastSeen: now,
      sourceStatus: { agent: { status: 'online' } },
    });
    expect(getStandaloneResourceStatusIndicator(online, now).label).toBe('Online');
    const expired = resource({ status: 'offline', sourceStatus: { agent: { status: 'stale' } } });
    expect(getStandaloneResourceStatusIndicator(expired).variant).toBe('danger');
  });
  it('classifies each resource once per attention sort and reclassifies on the next call', () => {
    const now = 1_700_000_030_000;
    let firstStatus: Resource['status'] = 'online';
    const reads = Array.from({ length: 120 }, (_, index) =>
      vi.fn(() => (index === 0 ? firstStatus : 'online')),
    );
    const resources = reads.map((read, index) => {
      const value = resource({ id: `host-${index}`, displayName: `Host ${119 - index}` });
      Object.defineProperty(value, 'status', { get: read });
      return value;
    });
    const original = [...resources];
    const sorted = sortStandaloneResourcesByAttention(resources, now);
    expect(sorted.map((value) => value.displayName)).toEqual(
      Array.from({ length: 120 }, (_, index) => `Host ${index}`),
    );
    for (const read of reads) expect(read).toHaveBeenCalledTimes(1);
    expect(resources).toEqual(original);

    firstStatus = 'offline';
    expect(sortStandaloneResourcesByAttention(resources, now)[0]).toBe(resources[0]);
    for (const read of reads) expect(read).toHaveBeenCalledTimes(2);
    expect(sortStandaloneResourcesByAttention([], now)).toEqual([]);
  });

  it('summarizes normal, attention, unknown, and freshness posture from canonical status', () => {
    const summary = buildStandalonePostureSummary(
      [
        resource({ id: 'online', status: 'online', lastSeen: 1_700_000_000_000 }),
        resource({ id: 'warning', status: 'degraded', lastSeen: 1_700_000_010_000 }),
        resource({ id: 'offline', status: 'offline', lastSeen: 1_700_000_020_000 }),
        resource({ id: 'unknown', status: 'unknown', lastSeen: 1_700_000_005_000 }),
      ],
      1_700_000_030_000,
    );

    expect(summary).toEqual({
      attention: 3,
      critical: 1,
      latestUpdateAt: 1_700_000_020_000,
      normal: 1,
      total: 4,
      unknown: 0,
      warning: 2,
    });
  });

  it('counts a paused check on its own, not as a problem', () => {
    const check = (id: string, enabled: boolean, status: Resource['status']) =>
      resource({
        id,
        type: 'network-endpoint',
        platformType: 'availability',
        status,
        availability: { enabled, available: enabled },
      });
    const paused = check('paused', false, 'unknown');
    expect(getStandaloneResourceStatusIndicator(paused)).toEqual({
      variant: 'muted',
      label: 'Paused',
    });
    expect(buildStandalonePostureSummary([paused, check('down', true, 'offline')])).toMatchObject({
      total: 2,
      paused: 1,
      attention: 1,
      critical: 1,
      unknown: 0,
    });
  });

  it('does not call a push check a problem before its job first reports', () => {
    const waiting = resource({
      id: 'waiting',
      type: 'network-endpoint',
      platformType: 'availability',
      status: 'unknown',
      availability: { protocol: 'push', enabled: true, available: false },
    });
    expect(getStandaloneResourceStatusIndicator(waiting)).toEqual({
      variant: 'muted',
      label: 'Waiting for ping',
    });
    expect(buildStandalonePostureSummary([waiting])).toMatchObject({ attention: 0, unknown: 1 });
  });

  it('treats an online agent that stopped reporting as attention', () => {
    const summary = buildStandalonePostureSummary(
      [resource({ id: 'stale-agent', status: 'online', lastSeen: 1_700_000_000_000 })],
      1_700_000_600_001,
    );

    expect(summary.attention).toBe(1);
    expect(summary.warning).toBe(1);
    expect(summary.normal).toBe(0);
  });

  it('orders attention before unknown and healthy resources', () => {
    const ordered = sortStandaloneResourcesByAttention(
      [
        resource({ id: 'healthy', displayName: 'Healthy', status: 'online' }),
        resource({ id: 'unknown-b', displayName: 'Unknown B', status: 'unknown' }),
        resource({ id: 'warning', displayName: 'Warning', status: 'degraded' }),
        resource({ id: 'offline', displayName: 'Offline', status: 'offline' }),
        resource({ id: 'unknown-a', displayName: 'Unknown A', status: 'unknown' }),
      ],
      1_700_000_030_000,
    );

    expect(ordered.map((item) => item.id)).toEqual([
      'offline',
      'unknown-a',
      'unknown-b',
      'warning',
      'healthy',
    ]);
  });

  it('projects standalone agent machine resources without admitting provider-owned host rows', () => {
    const model = buildStandalonePageModel([
      resource({ id: 'mac-mini', platformType: 'agent', type: 'agent', sources: ['agent'] }),
      resource({
        id: 'linux-docker-host',
        platformType: 'agent',
        platformScopes: ['agent', 'docker'],
        type: 'agent',
        sourceType: 'hybrid',
        sources: ['agent', 'docker'],
      }),
      resource({
        id: 'pve-node',
        platformType: 'proxmox-pve',
        type: 'agent',
        sourceType: 'hybrid',
        sources: ['proxmox', 'agent'],
      }),
      resource({
        id: 'esxi-host',
        platformType: 'vmware-vsphere',
        platformScopes: ['agent', 'vmware-vsphere'],
        type: 'agent',
        sourceType: 'api',
        sources: ['vmware'],
        agent: { agentId: 'vc-host-101', platform: 'vmware-vsphere' },
      }),
      resource({ id: 'k8s-pod', platformType: 'agent', type: 'pod', sources: ['agent'] }),
      resource({
        id: 'docker-host',
        platformType: 'docker',
        type: 'docker-host',
        sources: ['agent'],
      }),
    ]);

    expect(model.resources.map((item) => item.id)).toEqual(['mac-mini', 'linux-docker-host']);
  });

  it('keeps legacy source-less agent platform rows visible', () => {
    const model = buildStandalonePageModel([
      resource({ id: 'legacy-agent', platformType: 'agent', type: 'agent', sources: undefined }),
    ]);

    expect(model.resources.map((item) => item.id)).toEqual(['legacy-agent']);
    expect(model.machines.map((item) => item.id)).toEqual(['legacy-agent']);
    expect(model.availabilityChecks).toEqual([]);
  });

  it('keeps agentless availability checks out of standalone machines', () => {
    const model = buildStandalonePageModel([
      resource({ id: 'mac-mini', platformType: 'agent', type: 'agent', sources: ['agent'] }),
      resource({
        id: 'router-ping',
        platformType: 'availability',
        type: 'network-endpoint',
        sources: ['availability'],
        availability: { targetKind: 'machine' },
      }),
      resource({
        id: 'endpoint-1',
        platformType: 'availability',
        type: 'network-endpoint',
        sources: ['availability'],
        availability: { targetKind: 'service' },
      }),
    ]);

    expect(model.machines.map((item) => item.id)).toEqual(['mac-mini']);
    expect(model.availabilityChecks.map((item) => item.id)).toEqual(['router-ping', 'endpoint-1']);
    expect(model.resources.map((item) => item.id)).toEqual(['mac-mini']);
  });

  it('shows every source-owned check while keeping attached host facets out of the inventory', () => {
    const model = buildStandalonePageModel([
      resource({
        id: 'agent:docker-trust',
        platformType: 'docker',
        type: 'agent',
        sources: ['agent', 'docker', 'availability'],
        availability: {
          targetId: 'tower-api',
          correlationState: 'attached',
          available: true,
        },
      }),
      resource({
        id: 'availability:tower-api',
        platformType: 'availability',
        type: 'network-endpoint',
        sources: ['availability'],
        availability: {
          targetId: 'tower-api',
          correlationState: 'attached',
          available: true,
        },
      }),
      resource({
        id: 'availability:tower-grafana',
        platformType: 'availability',
        type: 'network-endpoint',
        sources: ['availability'],
        availability: {
          targetId: 'tower-grafana',
          correlationState: 'attached',
          available: true,
        },
      }),
      resource({
        id: 'availability:public-api',
        platformType: 'availability',
        type: 'network-endpoint',
        sources: ['availability'],
        availability: {
          targetId: 'public-api',
          correlationState: 'standalone',
          available: true,
        },
      }),
      resource({
        id: 'availability:router',
        platformType: 'availability',
        type: 'network-endpoint',
        sources: ['availability'],
        availability: {
          targetId: 'router',
          correlationState: 'standalone',
          available: true,
        },
      }),
    ]);

    expect(model.availabilityChecks.map((item) => item.id)).toEqual([
      'availability:tower-api',
      'availability:tower-grafana',
      'availability:public-api',
      'availability:router',
    ]);
    expect(model.machines.map((item) => item.id)).toEqual(['agent:docker-trust']);
  });

  it('treats stale or unobserved availability evidence as attention', () => {
    const now = Date.parse('2026-07-19T04:00:00Z');
    const summary = buildStandalonePostureSummary(
      [
        resource({
          id: 'availability:stale',
          platformType: 'availability',
          type: 'network-endpoint',
          availability: {
            targetId: 'stale',
            available: true,
            lastChecked: '2026-07-19T03:50:00Z',
            pollIntervalSeconds: 60,
          },
        }),
        resource({
          id: 'availability:unobserved',
          platformType: 'availability',
          type: 'network-endpoint',
          availability: { targetId: 'unobserved' },
        }),
      ],
      now,
    );

    expect(summary.attention).toBe(2);
    expect(summary.warning).toBe(2);
    expect(summary.normal).toBe(0);
  });

  it('admits standalone agent VMs, excludes provider-owned VMs, counts VMs per host, and gates the VMs tab', () => {
    const tower = resource({ id: 'agent:tower', name: 'Tower', type: 'agent', sources: ['agent'] });
    const mac = resource({ id: 'agent:mac', name: 'Mac', type: 'agent', sources: ['agent'] });
    const libvirtVm = resource({
      id: 'agent:tower:libvirt:domain-1',
      name: 'pulse-dev',
      type: 'vm',
      parentId: 'agent:tower',
      platformType: 'agent',
      sources: ['agent'],
      technology: 'libvirt',
    });
    const pveVm = resource({
      id: 'pve-vm-100',
      name: 'proxmox-guest',
      type: 'vm',
      platformType: 'proxmox-pve',
      sources: ['proxmox-pve', 'agent'],
    });
    const model = buildStandalonePageModel([tower, mac, libvirtVm, pveVm]);
    expect(model.vms.map((vm) => vm.id)).toEqual(['agent:tower:libvirt:domain-1']);
    const counts = buildStandaloneMachineVmCounts(model.machines, model.vms);
    expect(counts.get('agent:tower')).toBe(1);
    expect(counts.get('agent:mac')).toBeUndefined();
    expect(getStandaloneTabSpecs(false, 'machines').map((tab) => tab.id)).toEqual([
      'machines',
      'updates',
    ]);
    expect(getStandaloneTabSpecs(true, 'machines').map((tab) => tab.id)).toEqual([
      'machines',
      'updates',
      'vms',
    ]);
    expect(getStandaloneTabSpecs(false, 'vms').map((tab) => tab.id)).toEqual([
      'machines',
      'updates',
      'vms',
    ]);
  });
});
