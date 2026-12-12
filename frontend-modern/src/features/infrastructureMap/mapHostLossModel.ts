import type { Resource } from '@/types/resource';
import {
  hasStaleMapResourceTelemetry,
  isSampleTimestampExpired,
  resolveMapHealth,
} from './infrastructureMapModel';

export const isScenarioHost = (r: Resource | undefined) =>
  r?.type === 'agent' && r.platformType === 'proxmox-pve';

export const scenarioName = (r: Resource) => r.displayName || r.name || r.id;

function current(r: Resource, now: number) {
  return (
    Number.isFinite(r.lastSeen) &&
    r.lastSeen >= 1e12 &&
    r.lastSeen <= now + 5000 &&
    !isSampleTimestampExpired(r.lastSeen, now) &&
    !hasStaleMapResourceTelemetry(r)
  );
}

function running(r: Resource, now: number) {
  const power = r.proxmox?.runtimeStatus?.trim().toLowerCase();
  return (
    current(r, now) &&
    (!guest(r) || !power || power === 'running') &&
    (r.status === 'running' || r.status === 'online') &&
    !['off', 'unknown'].includes(resolveMapHealth(r))
  );
}

function guest(r: Resource) {
  return (
    r.platformType === 'proxmox-pve' &&
    !r.proxmox?.template &&
    (r.type === 'vm' || r.type === 'system-container' || r.type === 'oci-container')
  );
}

export interface BackupRoute {
  server: Resource;
  stores: Map<string, Resource>;
  consumers: Set<string>;
}

export interface Placement {
  guest: Resource;
  host: Resource;
}

// Project a single inventory generation. A storage mount, matching name or
// similar filesystem size is never evidence of where the PBS process runs.
export function hostLossInventory(resources: readonly Resource[], hostId: string, now: number) {
  const byId = new Map<string, Resource | null>();
  for (const r of resources) {
    if (r.id) byId.set(r.id, byId.has(r.id) ? null : r);
  }
  const host = byId.get(hostId);
  if (!host || !isScenarioHost(host) || !running(host, now)) return null;
  const placements = new Map<string, Placement>();
  const local: Resource[] = [];
  let uncertain = 0;
  for (const r of resources) {
    if (!guest(r)) continue;
    const parent = r.parentId && byId.get(r.parentId);
    if (!parent || !isScenarioHost(parent)) continue;
    if (!running(r, now) || !running(parent, now) || byId.get(r.id) !== r) {
      if (parent === host && (!current(r, now) || resolveMapHealth(r) !== 'off')) uncertain++;
      continue;
    }
    placements.set(r.id, { guest: r, host: parent });
    if (parent === host) local.push(r);
  }
  const servers = new Map<string, BackupRoute>();
  for (const store of byId.values()) {
    if (
      !store ||
      store.type !== 'storage' ||
      store.storage?.platform !== 'pbs' ||
      store.storage.topology !== 'datastore' ||
      !current(store, now)
    )
      continue;
    const server = store.parentId && byId.get(store.parentId);
    if (!server || server.type !== 'pbs' || !running(server, now)) continue;
    // Only PBS datastore consumers come from attributed backup records.
    // This list is capped. Absence cannot establish a missing backup.
    for (const consumer of store.storage.topConsumers ?? []) {
      const id = consumer.resourceId;
      if (!id || !placements.has(id)) continue;
      const route: BackupRoute = servers.get(server.id) ?? {
        server,
        stores: new Map(),
        consumers: new Set(),
      };
      route.stores.set(store.id, store);
      route.consumers.add(id);
      servers.set(server.id, route);
    }
  }
  const byName = (a: Resource, b: Resource) =>
    scenarioName(a).localeCompare(scenarioName(b)) || a.id.localeCompare(b.id);
  local.sort(byName);
  const routes = Array.from(servers.values()).sort((a, b) => byName(a.server, b.server));
  const candidates = Array.from(placements.values())
    .filter((p) => p.guest.type === 'vm')
    .sort((a, b) => byName(a.host, b.host) || byName(a.guest, b.guest));
  const incoming = Array.from(placements.values())
    .filter(
      (p) =>
        p.host.id !== host.id &&
        !!host.proxmox?.instance &&
        p.host.proxmox?.instance === host.proxmox.instance &&
        p.guest.proxmox?.instance === host.proxmox.instance,
    )
    .sort((a, b) => byName(a.guest, b.guest));
  return { host, placements, local, uncertain, routes, candidates, incoming };
}

export type HostLossInventory = NonNullable<ReturnType<typeof hostLossInventory>>;

// A planned move changes exposure in this projection alone. It says nothing
// about whether PVE will admit a migration, or restart the guest elsewhere.
export function withPlannedMove(inventory: HostLossInventory, id: string): HostLossInventory {
  const move = inventory.incoming.find((p) => p.guest.id === id);
  if (!move) return inventory;
  const placements = new Map(inventory.placements);
  placements.set(id, { guest: move.guest, host: inventory.host });
  return { ...inventory, placements, local: [move.guest, ...inventory.local] };
}

// The hypothetical server placement lasts only while this inspector is open.
// Never promote a selection into an observed relationship.
export function routeImpact(inventory: HostLossInventory, route: BackupRoute, assumedVM?: string) {
  const parent = route.server.parentId;
  const placement = inventory.placements.get(parent || assumedVM || '');
  const valid = parent || placement?.guest.type === 'vm' ? placement : undefined;
  const sameHost = valid ? valid.host.id === inventory.host.id : undefined;
  const affected = inventory.local.filter((r) => route.consumers.has(r.id));
  return { placement: valid, sameHost, hypothetical: !parent && !!valid, affected };
}
