import { describe, expect, it } from 'vitest';
import type { Alert } from '@/types/api';
import type { LXCMemoryReading, Resource } from '@/types/resource';
import { mergeCanonicalResource } from '@/utils/resourceStateAdapters';
import { hostMemoryShares, hostGuestsByNode, hostBreakdown } from '../proxmoxMemoryBreakdownModel';

const now = Date.now();
const sample: LXCMemoryReading = {
  usedBytes: 7500,
  limitBytes: 8000,
  swapBytes: 1023,
  swapLimitBytes: 1024,
  oomKills: 3,
  observedAt: new Date(now - 5000).toISOString(),
  expiresAt: new Date(now + 50000).toISOString(),
};
const guest = (changes: Partial<Resource> = {}): Resource => ({
  id: 'ct-130',
  name: 'studio',
  displayName: 'studio',
  type: 'system-container',
  status: 'running',
  parentId: 'node-a',
  platformId: 'site',
  platformType: 'proxmox-pve',
  sourceType: 'api',
  lastSeen: now,
  proxmox: { vmid: 130, runtimeStatus: 'running', lxcMemory: sample },
  ...changes,
});
const issue = (row: Resource) => hostGuestsByNode([row], {}, true, now).get('node-a')?.[0]?.issue;
const reading = (patch: Partial<LXCMemoryReading>) =>
  guest({ proxmox: { vmid: 130, lxcMemory: { ...sample, ...patch } } });

describe('Proxmox host memory', () => {
  it('uses current host samples and exact healthy parent capacity for both bars', () => {
    const node = guest({
      type: 'agent',
      status: 'online',
      id: 'node-a',
      memory: { total: 15000, used: 12000, current: 80 },
    });
    const rows = hostGuestsByNode(
      [guest(), guest({ id: 'no-measure', proxmox: { vmid: 2 } })],
      {},
      true,
      now,
    );
    const shares = hostMemoryShares([node], rows);
    expect(shares.get('ct-130')).toMatchObject({
      bytes: 7500,
      capacity: 15000,
      guestPercent: 93.75,
      warning: 'Swap nearly full',
    });
    expect(shares.size).toBe(1);
    for (const bad of [
      { id: 'another' },
      { status: 'offline' as const },
      { memory: undefined },
      { proxmox: { connectionHealth: 'stale' } },
      { memory: { total: 7000, current: 0 } },
    ]) {
      expect(hostMemoryShares([{ ...node, ...bad }], rows).size).toBe(0);
    }
  });
  it('ranks healthy guests by host usage and does not count guest usage or allocations', () => {
    const vm = guest({
      id: 'vm-262',
      type: 'vm',
      memory: { used: 680, total: 11000, current: 6 },
      proxmox: { vmid: 262, hostMemory: { ...sample, usedBytes: 11100 } },
    });
    const small = reading({ usedBytes: 500 });
    const missing = guest({ id: 'vm-263', type: 'vm', proxmox: { vmid: 263 } });
    const other = guest({ id: 'a', parentId: 'node-b' });
    const rows = hostGuestsByNode([small, missing, vm, other], {}, false, now).get('node-a')!;
    expect(rows.map((item) => item.bytes)).toEqual([11100, 500, undefined]);
    // A current host footprint cannot make a missing guest observation green.
    expect(rows[0].guestPercent).toBeUndefined();
    expect(rows[1].guestPercent).toBe(6.25);
    expect(hostBreakdown(rows, 13200)).toMatchObject({ remainder: 1600, missing: 1, issues: [] });
    expect(hostBreakdown(rows, 10000).remainder).toBeUndefined();
    expect(hostBreakdown(rows, undefined).remainder).toBeUndefined();
    const expired = hostGuestsByNode([vm], {}, true, now + 60000).get('node-a')!;
    expect(expired[0].bytes).toBeUndefined();
    const fullPoll = { ...vm, proxmox: { vmid: 262, runtimeStatus: 'running' } };
    expect(mergeCanonicalResource(fullPoll, vm).proxmox?.hostMemory).toBeUndefined();
    const thin = { ...vm, proxmox: { vmid: 262 } };
    expect(mergeCanonicalResource(thin, vm).proxmox?.hostMemory?.usedBytes).toBe(11100);
  });
  it('uses the provider reading when the richer LXC observation expires without adding the two', () => {
    const row = guest({
      proxmox: {
        vmid: 130,
        lxcMemory: sample,
        hostMemory: { ...sample, usedBytes: 5900, expiresAt: new Date(now + 90000).toISOString() },
      },
    });
    const read = (at: number) => hostGuestsByNode([row], {}, true, at).get('node-a')![0];
    expect(read(now).bytes).toBe(7500);
    expect(read(now + 60000).bytes).toBe(5900);
    expect(read(now + 60000).issue).toBeUndefined();
  });
  it('keeps the host reading separate from guest utilisation and earlier kills', () => {
    expect(issue(guest())?.percent).toBe(93.75);
    expect(issue(guest())?.detail).toContain('3 out-of-memory kills');
    expect(issue(reading({ oomKills: 0 }))?.detail).not.toContain('kill');
    expect(issue(reading({ swapLimitBytes: 0, swapBytes: 0, usedBytes: 7600 }))?.reason).toBe(
      'No swap',
    );
  });
  it.each([
    reading({ usedBytes: 6000 }),
    reading({ swapBytes: 500 }),
    reading({ limitBytes: 0 }),
    reading({ usedBytes: NaN }),
    reading({ swapBytes: 1025 }),
    reading({ expiresAt: new Date(now).toISOString() }),
    reading({ observedAt: 'invalid' }),
    guest({ status: 'stopped' }),
    guest({ parentId: undefined }),
    guest({ sourceStatus: { proxmox: { status: 'stale' } } }),
    guest({ type: 'vm' }),
    guest({ proxmox: { runtimeStatus: 'stopped', lxcMemory: sample } }),
  ])('ignores healthy, invalid, stale and unrelated readings %#', (row) =>
    expect(issue(row)).toBeUndefined(),
  );
  it('withdraws an omitted sample on a full poll but retains it across thin deltas', () => {
    const incoming = guest({ proxmox: { vmid: 130, runtimeStatus: 'running' } });
    expect(issue(mergeCanonicalResource(incoming, guest()))).toBeUndefined();
    expect(issue(mergeCanonicalResource(guest({ proxmox: { vmid: 130 } }), guest()))).toBeDefined();
  });
  it('takes a current VM breach only from its own alert, never its host or a held alert', () => {
    const vm = guest({
      id: 'vm-262',
      type: 'vm',
      proxmox: { vmid: 262, runtimeStatus: 'running' },
    });
    const alert = {
      id: 'a',
      resourceId: vm.id,
      type: 'memory',
      level: 'warning',
      metricStatus: {
        unit: '%',
        phase: 'breaching',
        value: 91,
        trigger: 85,
        recovery: 80,
        observedAt: sample.observedAt,
      },
    } as Alert;
    const select = (event: Alert, enabled = true) =>
      hostGuestsByNode([vm], { a: event }, enabled, now).get('node-a')?.[0]?.issue;
    expect(select(alert)?.detail).toContain('91%');
    expect(select({ ...alert, resourceId: 'node-a' })).toBeUndefined();
    expect(select({ ...alert, acknowledged: true })).toBeUndefined();
    expect(select(alert, false)).toBeUndefined();
    expect(
      select({ ...alert, metricStatus: { ...alert.metricStatus!, phase: 'recovering' } }),
    ).toBeUndefined();
    expect(
      select({
        ...alert,
        metricStatus: { ...alert.metricStatus!, observedAt: new Date(now - 3600000).toISOString() },
      }),
    ).toBeUndefined();
  });
});
