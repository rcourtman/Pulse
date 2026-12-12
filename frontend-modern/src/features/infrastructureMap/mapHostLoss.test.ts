import { describe, expect, it } from 'vitest';
import type { Resource } from '@/types/resource';
import { hostLossInventory, routeImpact, withPlannedMove } from './mapHostLossModel';

const now = 1800000000000;
function resource(id: string, type: Resource['type'], parentId?: string): Resource {
  return {
    id,
    name: id,
    displayName: id,
    type,
    parentId,
    platformType: 'proxmox-pve',
    platformId: id,
    sourceType: 'api',
    status: 'online',
    lastSeen: now,
  } as Resource;
}
function estate() {
  const a = resource('one', 'agent');
  const b = resource('two', 'agent');
  const photos = resource('photos', 'vm', a.id);
  const vm = resource('server', 'vm', b.id);
  const pbs = resource('pbs', 'pbs');
  const pool = resource('pool', 'storage', pbs.id);
  pool.storage = {
    platform: 'pbs',
    topology: 'datastore',
    topConsumers: [{ resourceId: photos.id, name: 'photos', resourceType: 'vm' }],
  };
  return { a, b, photos, vm, pbs, pool, rows: [a, b, photos, vm, pbs, pool] };
}

describe('host loss projection', () => {
  it('compares a proposed move on the same connection without rewriting live evidence', () => {
    const { a, b, rows, photos, vm } = estate();
    a.proxmox = b.proxmox = photos.proxmox = { instance: 'lab' };
    const live = hostLossInventory(rows, b.id, now)!;
    const planned = withPlannedMove(live, photos.id);
    expect(routeImpact(live, live.routes[0], vm.id).affected).toEqual([]);
    expect(routeImpact(planned, planned.routes[0], vm.id).affected).toEqual([photos]);
    expect(live.placements.get(photos.id)?.host.id).toBe(a.id);
    expect(photos.parentId).toBe(a.id);
    photos.proxmox = { instance: 'different' };
    expect(hostLossInventory(rows, b.id, now)?.incoming).toEqual([]);
  });
  it('changes the shared exposure only after the move and keeps assumptions local', () => {
    const { rows, a, b, photos, vm, pbs } = estate();
    const first = hostLossInventory(rows, a.id, now)!;
    expect(routeImpact(first, first.routes[0]).sameHost).toBeUndefined();
    expect(routeImpact(first, first.routes[0], vm.id)).toMatchObject({
      sameHost: false,
      hypothetical: true,
    });
    photos.parentId = b.id;
    const next = hostLossInventory(rows, b.id, now)!;
    expect(routeImpact(next, next.routes[0], vm.id)).toMatchObject({
      sameHost: true,
      hypothetical: true,
      affected: [photos],
    });
    expect(pbs.parentId).toBeUndefined();
    expect(routeImpact(next, next.routes[0]).sameHost).toBeUndefined();
    expect(hostLossInventory(rows, a.id, now)?.local).toEqual([]);
  });
  it('respects a known server parent and refuses to replace a missing one', () => {
    const { rows, a, vm, photos, pbs } = estate();
    pbs.parentId = vm.id;
    const known = hostLossInventory(rows, a.id, now)!;
    expect(routeImpact(known, known.routes[0], photos.id)).toMatchObject({
      sameHost: false,
      hypothetical: false,
    });
    const missing = hostLossInventory(
      rows.filter((r) => r !== vm),
      a.id,
      now,
    )!;
    expect(routeImpact(missing, missing.routes[0], photos.id).sameHost).toBeUndefined();
  });
  it('uses the attributed ID even with matching VM IDs and identical host names', () => {
    const { rows, a, b, vm, photos, pool } = estate();
    b.name = a.name;
    vm.proxmox = photos.proxmox = { vmid: 101 };
    const inv = hostLossInventory(rows, b.id, now)!;
    expect(routeImpact(inv, inv.routes[0], vm.id).affected).toEqual([]);
    pool.storage!.platform = 'pve';
    expect(hostLossInventory(rows, a.id, now)?.routes).toEqual([]);
  });
  it('does not invent a relationship from an ambiguous ID or a partial consumer list', () => {
    const { rows, a, photos, pool } = estate();
    const ambiguous = hostLossInventory([...rows, { ...photos }], a.id, now)!;
    expect(ambiguous.routes).toEqual([]);
    pool.storage!.topConsumers = [];
    expect(hostLossInventory(rows, a.id, now)?.routes).toEqual([]);
  });
  it('withholds expired and stopped evidence, never counts templates or powered-off guests', () => {
    const { rows, a, b, photos, vm, pool } = estate();
    pool.lastSeen = now - 120000;
    expect(hostLossInventory(rows, a.id, now)?.routes).toEqual([]);
    photos.status = 'stopped';
    vm.proxmox = { template: true };
    expect(hostLossInventory(rows, a.id, now)?.local).toEqual([]);
    expect(hostLossInventory(rows, b.id, now)?.local).toEqual([]);
    a.health = { verdict: 'stale' } as Resource['health'];
    expect(hostLossInventory(rows, a.id, now)).toBeNull();
    expect(hostLossInventory(rows, b.id, now + 120000)).toBeNull();
  });
  it('groups distinct stores of one PBS without double counting a guest', () => {
    const { rows, a, pool } = estate();
    const inv = hostLossInventory([...rows, { ...pool, id: 'second' }], a.id, now)!;
    expect(inv.routes).toHaveLength(1);
    expect(inv.routes[0].stores.size).toBe(2);
    expect(inv.routes[0].consumers.size).toBe(1);
  });
});
