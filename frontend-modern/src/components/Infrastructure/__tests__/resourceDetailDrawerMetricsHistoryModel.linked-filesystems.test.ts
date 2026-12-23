import { describe, expect, it } from 'vitest';
import type { Resource } from '@/types/resource';
import { guestDiskDeferrals } from '@/components/Workloads/__fixtures__/guestDiskDeferrals';
import {
  getResourceMetricsHistoryCurrentMetrics as current,
  getResourceMetricsHistoryDeferredMetrics as deferred,
} from '../resourceDetailDrawerMetricsHistoryModel';

const agentDisk = { mountpoint: '/', total: 100, used: 62, free: 38 };
const guest = (patch: Partial<Resource> = {}): Resource => ({
  id: 'site-a:pve1:105',
  type: 'vm',
  name: 'Linked guest',
  displayName: 'Linked guest',
  platformId: 'site-a',
  platformType: 'proxmox-pve',
  sourceType: 'hybrid',
  status: 'online',
  lastSeen: Date.parse('2026-10-12T01:00:00Z'),
  cpu: { current: 10 },
  memory: {
    current: 0,
    observation: { state: 'current', source: 'agent', observedAt: '2026-10-12T00:00:00Z' },
  },
  disk: { current: 62, total: 100, used: 62 },
  network: { rxBytes: 0, txBytes: 200 },
  proxmox: { runtimeStatus: 'running', diskStatusReason: 'agent-not-running' },
  agent: { agentId: 'in-guest', stale: false, disks: [agentDisk] },
  ...patch,
});

describe('canonical History filesystem source ownership', () => {
  it.each([
    'agent-not-running',
    'agent-error',
    'permission-denied',
    ...guestDiskDeferrals.map(([r]) => r),
  ])('uses the live linked agent instead of the unrelated QGA %s read failure', (reason) => {
    const value = guest({ proxmox: { runtimeStatus: 'running', diskStatusReason: reason } });
    expect(current(value)).toMatchObject({ disk: 62, usage: 62, cpu: 10, memory: 0, netin: 0 });
    expect(deferred(value).disk).toBeUndefined();
    value.proxmox!.diskStatusReason = `prev-${reason}`;
    expect(current(value).disk).toBe(62);
    expect(deferred(value).disk).toBeUndefined();
  });

  it.each(['vm', 'system-container'] as const)(
    'qualifies a silent linked agent on an online %s',
    (type) => {
      const value = guest({ type, agent: { stale: true, disks: [agentDisk] } });
      expect(current(value)).toMatchObject({
        disk: undefined,
        usage: undefined,
        cpu: 10,
        memory: undefined,
      });
      expect(deferred(value).memory.lastKnownValue).toBe(0);
      expect(deferred(value).memory.message).toContain('stopped reporting');
      expect(deferred(value).memory.message).toContain('2026-10-12 00:00:00 UTC');
      expect(deferred(value).disk).toEqual({
        lastKnownValue: 62,
        message: 'Using last known disk stats. The Pulse Agent in this guest stopped reporting.',
      });
      value.lastSeen += 3600000;
      value.proxmox!.diskStatusReason = '';
      expect(current(value).disk).toBeUndefined();
      expect(deferred(value).disk.lastKnownValue).toBe(62);
      expect(current(value).memory).toBeUndefined();
      // Independent current QGA/PVE memory does not inherit this Pulse
      // agent's silence or filesystem state, including measured zero.
      value.memory!.observation!.source = type === 'vm' ? 'guest-agent-meminfo' : 'available-field';
      expect(current(value).memory).toBe(0);
      expect(deferred(value).memory).toBeUndefined();
      expect(current(value).disk).toBeUndefined();
    },
  );

  it.each(['stopped', ' STOPPED ', 'offline'])(
    'native %s wins over a live or silent linked agent',
    (runtimeStatus) => {
      for (const stale of [false, true]) {
        const value = guest({ proxmox: { runtimeStatus }, agent: { stale, disks: [agentDisk] } });
        expect(current(value).disk).toBeUndefined();
        expect(deferred(value).disk).toEqual({
          lastKnownValue: undefined,
          message: 'Guest filesystem stats unavailable while the VM is stopped.',
        });
      }
    },
  );

  it.each([{ disks: [] }, { disks: [agentDisk] }])(
    'does not borrow an agent when the platform owns disks (%j)',
    ({ disks }) => {
      const value = guest({
        proxmox: { runtimeStatus: 'running', disks, diskStatusReason: 'prev-vm-locked' },
      });
      expect(current(value).disk).toBeUndefined();
      expect(deferred(value).disk.message).toContain('VM operation lock');
      value.agent!.stale = true;
      value.proxmox!.diskStatusReason = '';
      expect(current(value).disk).toBe(62);
      expect(deferred(value).disk).toBeUndefined();
    },
  );

  it('does not infer filesystem ownership from a mere agent identity', () => {
    const value = guest({ agent: { agentId: 'in-guest', stale: false } });
    expect(current(value).disk).toBeUndefined();
    expect(deferred(value).disk.lastKnownValue).toBeUndefined();
  });

  it('preserves current linked-agent zero and does not fabricate an absent aggregate', () => {
    const value = guest({ disk: { current: 0, used: 0, total: 100 } });
    expect(current(value)).toMatchObject({ disk: 0, usage: 0 });
    expect(deferred(value).disk).toBeUndefined();
    value.disk = undefined;
    expect(current(value).disk).toBeUndefined();
    value.agent!.stale = true;
    expect(deferred(value).disk.lastKnownValue).toBeUndefined();
  });

  it('retains LXC platform storage while stopped, but not its in-guest agent reading', () => {
    const value = guest({
      type: 'system-container',
      proxmox: { runtimeStatus: 'stopped', disks: [agentDisk] },
    });
    expect(current(value)).toMatchObject({ disk: 62, usage: 62 });
    expect(deferred(value).disk).toBeUndefined();
    value.proxmox!.disks = undefined;
    expect(current(value).disk).toBeUndefined();
    expect(deferred(value).disk).toEqual({
      lastKnownValue: undefined,
      message: 'Filesystem usage is unavailable.',
    });
  });

  it.each(['vm', 'system-container'] as const)(
    'keeps a linked-only %s in Proxmox scopes qualified',
    (type) => {
      const value = guest({
        type,
        platformType: 'agent',
        platformScopes: ['agent', 'proxmox-pve'],
        agent: { stale: true, disks: [agentDisk] },
      });
      expect(current(value).disk).toBeUndefined();
      expect(deferred(value).disk.lastKnownValue).toBe(62);
    },
  );

  it('does not impose QGA read metadata on a vSphere-only VM', () => {
    const value = guest({ platformType: 'vmware-vsphere', platformScopes: ['vmware-vsphere'] });
    expect(current(value)).toMatchObject({ disk: 62, usage: 62 });
    expect(deferred(value).disk).toBeUndefined();
  });

  it('defers stale TrueNAS system, pool, and disk drawer history while keeping live hybrid agent metrics', () => {
    const staleApiSystem = {
      id: 'truenas:nas-archive',
      type: 'agent',
      name: 'nas-archive',
      status: 'online',
      platformType: 'truenas',
      platformScopes: ['truenas'],
      sources: ['truenas'],
      cpu: { current: 18 },
      memory: { current: 50, used: 16, total: 32 },
      disk: { current: 50, used: 10, total: 20 },
      temperature: 39,
      truenas: { hostname: 'nas-archive' },
      health: { verdict: 'stale', reasons: [{ code: 'telemetry_stale', detail: '19m' }] },
    } as Resource;
    expect(current(staleApiSystem)).toMatchObject({
      cpu: undefined,
      memory: undefined,
      disk: undefined,
      temperature: undefined,
    });
    expect(deferred(staleApiSystem)).toMatchObject({
      cpu: {
        lastKnownValue: 18,
        message: 'No TrueNAS report for 19m — showing the last values received.',
      },
      memory: { lastKnownValue: 50 },
      disk: { lastKnownValue: 50 },
      temperature: { lastKnownValue: 39 },
    });

    const hybridWithLiveAgent = {
      ...staleApiSystem,
      id: 'truenas:nas-hybrid',
      sources: ['agent', 'truenas'],
      health: undefined,
      sourceStatus: {
        agent: { status: 'online' },
        truenas: { status: 'error', error: 'API key unauthorized' },
      },
    } as Resource;
    expect(current(hybridWithLiveAgent)).toMatchObject({ cpu: 18, memory: 50 });
    expect(deferred(hybridWithLiveAgent).cpu).toBeUndefined();

    const stalePool = {
      id: 'truenas:pool:tank',
      type: 'storage',
      name: 'tank',
      status: 'online',
      platformType: 'truenas',
      platformScopes: ['truenas'],
      sources: ['truenas'],
      disk: { current: 50, used: 12, total: 24 },
      storage: { topology: 'pool', platform: 'truenas', zfsPoolState: 'ONLINE' },
      health: { verdict: 'stale', reasons: [{ code: 'telemetry_stale', detail: '19m' }] },
    } as Resource;
    expect(current(stalePool)).toMatchObject({ usage: undefined, disk: undefined });
    expect(deferred(stalePool).usage).toEqual({
      lastKnownValue: 50,
      message: 'No TrueNAS report for 19m — showing the last values received.',
    });

    const erroredDisk = {
      id: 'truenas:disk:nvme0n1',
      type: 'physical_disk',
      name: 'nvme0n1',
      displayName: 'nvme0n1',
      status: 'online',
      platformId: 'truenas-1',
      platformType: 'truenas',
      platformScopes: ['truenas'],
      sourceType: 'api',
      sources: ['truenas'],
      lastSeen: 1_700_000_000_000,
      sourceStatus: { truenas: { status: 'error', error: 'API key unauthorized' } },
      physicalDisk: { devPath: '/dev/nvme0n1', temperature: 38, health: 'PASSED' },
    } as Resource;
    expect(current(erroredDisk)).toMatchObject({ smart_temp: undefined, temperature: undefined });
    expect(deferred(erroredDisk).smart_temp).toEqual({
      lastKnownValue: 38,
      message: 'TrueNAS collection error: API key unauthorized.',
    });

    const staleProxmoxStorage = {
      id: 'pve:storage:local-zfs',
      type: 'storage',
      name: 'local-zfs',
      status: 'online',
      platformType: 'proxmox-pve',
      platformScopes: ['proxmox-pve'],
      sources: ['proxmox-pve'],
      disk: { current: 61, used: 61, total: 100 },
      health: { verdict: 'stale', reasons: [{ code: 'telemetry_stale', detail: '19m' }] },
    } as Resource;
    expect(deferred(staleProxmoxStorage).usage).toBeUndefined();
  });

  it('defers stale standalone Pulse Agent machine and VM drawer metrics without affecting live agents', () => {
    const staleMachine = {
      id: 'agent:edge-nas',
      type: 'agent',
      name: 'edge-nas',
      displayName: 'edge-nas',
      platformId: 'agent-1',
      platformType: 'agent',
      sourceType: 'agent',
      sources: ['agent'],
      status: 'online',
      lastSeen: Date.parse('2026-11-28T04:44:00Z'),
      cpu: { current: 42 },
      memory: { current: 68, used: 68, total: 100 },
      disk: { current: 50, used: 50, total: 100 },
      network: { rxBytes: 1200, txBytes: 3400 },
      diskIO: { readRate: 512, writeRate: 1024 },
      temperature: 63,
      health: { verdict: 'stale', reasons: [{ code: 'telemetry_stale', detail: '16m' }] },
      sourceStatus: {
        agent: {
          status: 'stale',
          lastSeen: '2026-11-28T04:44:00Z',
          error: 'heartbeat timed out',
        },
      },
      agent: {
        agentId: 'edge-nas',
        stale: true,
        sensors: {
          gpu: [
            {
              name: 'RTX 4000',
              utilizationPercent: 31,
              memoryUsedBytes: 45,
              memoryTotalBytes: 100,
              temperatureCelsius: 58,
            },
          ],
        },
      },
    } as Resource;

    expect(current(staleMachine)).toMatchObject({
      cpu: undefined,
      memory: undefined,
      disk: undefined,
      usage: undefined,
      netin: undefined,
      netout: undefined,
      diskread: undefined,
      diskwrite: undefined,
      temperature: undefined,
      gpu: undefined,
      gpu_memory: undefined,
      gpu_temperature: undefined,
    });
    expect(deferred(staleMachine)).toMatchObject({
      cpu: {
        lastKnownValue: 42,
        message: expect.stringContaining('Last error: heartbeat timed out.'),
      },
      memory: { lastKnownValue: 68 },
      disk: { lastKnownValue: 50 },
      netin: { lastKnownValue: 1200 },
      netout: { lastKnownValue: 3400 },
      diskread: { lastKnownValue: 512 },
      diskwrite: { lastKnownValue: 1024 },
      temperature: { lastKnownValue: 63 },
      gpu: { lastKnownValue: 31 },
      gpu_memory: { lastKnownValue: 45 },
      gpu_temperature: { lastKnownValue: 58 },
    });

    // Live agent with an unrelated stale availability check keeps live metrics flowing
    const liveAgentWithStaleProbe = {
      ...staleMachine,
      agent: { ...staleMachine.agent, stale: false },
      sourceStatus: {
        agent: { status: 'online' },
        availability: { status: 'stale' },
      },
    } as Resource;
    expect(current(liveAgentWithStaleProbe)).toMatchObject({
      cpu: 42,
      memory: 68,
      disk: 50,
      temperature: 63,
      gpu: 31,
    });
    expect(deferred(liveAgentWithStaleProbe).cpu).toBeUndefined();

    // Never-polled unknown agent status (no error) stays live/un-deferred
    const unknownAgent = {
      ...staleMachine,
      health: undefined,
      agent: { ...staleMachine.agent, stale: false },
      sourceStatus: { agent: { status: 'unknown' } },
    } as Resource;
    expect(current(unknownAgent)).toMatchObject({ cpu: 42, memory: 68 });
    expect(deferred(unknownAgent).cpu).toBeUndefined();

    // Stale standalone agent VM defers live metrics and recovers cleanly
    const staleVm = {
      id: 'agent:lab-unraid:libvirt:kvm-billing',
      type: 'vm',
      name: 'kvm-billing',
      displayName: 'kvm-billing',
      platformId: 'agent-1',
      platformType: 'agent',
      sourceType: 'agent',
      sources: ['agent'],
      status: 'running',
      lastSeen: Date.parse('2026-11-28T04:46:00Z'),
      cpu: { current: 24 },
      memory: { current: 51, used: 51, total: 100 },
      network: { rxBytes: 800, txBytes: 900 },
      diskIO: { readRate: 200, writeRate: 400 },
      health: { verdict: 'stale', reasons: [{ code: 'telemetry_stale', detail: '14m' }] },
      sourceStatus: { agent: { status: 'stale' } },
    } as Resource;
    expect(current(staleVm)).toMatchObject({
      cpu: undefined,
      memory: undefined,
      netin: undefined,
      netout: undefined,
      diskread: undefined,
      diskwrite: undefined,
    });
    expect(deferred(staleVm)).toMatchObject({
      cpu: {
        lastKnownValue: 24,
        message: expect.stringContaining('Host agent has not reported recently (14m ago).'),
      },
      memory: { lastKnownValue: 51 },
      netin: { lastKnownValue: 800 },
      netout: { lastKnownValue: 900 },
      diskread: { lastKnownValue: 200 },
      diskwrite: { lastKnownValue: 400 },
    });

    const recoveredVm = {
      ...staleVm,
      health: { verdict: 'ok', reasons: [] },
      sourceStatus: { agent: { status: 'online' } },
    } as Resource;
    expect(current(recoveredVm)).toMatchObject({ cpu: 24, memory: 51 });
    expect(deferred(recoveredVm).cpu).toBeUndefined();
  });
});

describe('physical disk History temperature', () => {
  const disk = (temperature: number, sourceStatus?: Resource['sourceStatus']) =>
    ({
      id: 'truenas:disk:sda',
      type: 'physical_disk',
      name: 'sda',
      displayName: 'sda',
      status: 'online',
      platformId: 'truenas-1',
      platformType: 'truenas',
      platformScopes: ['truenas'],
      sourceType: 'api',
      sources: ['truenas'],
      lastSeen: Date.now(),
      sourceStatus,
      physicalDisk: { devPath: '/dev/sda', temperature, health: 'PASSED' },
    }) as Resource;

  it('shows a reading and never presents a missing one as 0 °C', () => {
    expect(current(disk(36)).smart_temp).toBe(36);
    expect(current(disk(0)).smart_temp).toBeUndefined();

    const failed = { truenas: { status: 'error', error: 'API key unauthorized' } };
    expect(deferred(disk(36, failed)).smart_temp?.lastKnownValue).toBe(36);
    expect(deferred(disk(0, failed)).smart_temp).toBeUndefined();
  });
});
