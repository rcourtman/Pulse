import {
  getAvailabilityTargetKindInfo,
  isNetworkGearKind,
  type AvailabilityNetworkGearKind,
} from '@/utils/availabilityTargetKinds';
import {
  MAP_CATEGORY_LABEL,
  MAP_CATEGORY_ORDER,
  type MapAppRole,
  type MapCategoryId,
} from './infrastructureMapCatalogue';
import { mapRouteLabel } from './infrastructureMapConnections';
import type { MapGlyphKey } from './infrastructureMapLayout';
import {
  resolveMapDiskTier,
  resolveMapTrafficTier,
  type InfrastructureMapModel,
  type MapHealth,
  type MapHost,
  type MapItem,
  type MapMount,
  type MapPool,
  type MapTrafficTier,
  type MapWorkloadRuntime,
} from './infrastructureMapModel';
import {
  OTHER_SEGMENT_ID,
  type MapSegment,
  type MapSegmentKind,
} from './infrastructureMapNetworks';

/**
 * The estate as a service diagram: what it runs, boxed by what each thing is
 * for, between how traffic gets in at the top and the storage and hardware
 * underneath. It is a second reading of the same map model, so it draws only
 * what Pulse monitors. Two drawn things are not monitored: the Internet
 * itself, shown only when an app whose whole job is to reach it (a tunnel, a
 * VPN, a reverse proxy) is running, and a default gateway that machines name
 * in their own route tables and Pulse knows only by its address.
 *
 * A link between two tiles is a connection a collected value states: a
 * container that uses another container's network, a reverse proxy and a
 * container it routes, a machine and what runs on it, a host and the storage
 * set up on it, or a guest and the pool its disk or a mount is on. No line is
 * drawn for one. It is written under the tile or on its hover, and the layout
 * tells each end the other. Where both ends are not drawn there is no link.
 *
 * A mount and a pool are one filesystem only when they are the same size and
 * as full to within a twentieth of a percent, which two separate filesystems
 * with anything on them almost never are. Nothing else on the diagram is matched.
 */

/** A provider keeps the full, projected list. Previews can shorten it, while
 * a pinned inspector can link directly to each affected resource. */
export type MapConnectionNote =
  | string
  | {
      label: string;
      clients: Array<{ id: string | null; name: string }>;
    };

export interface DiagramTile {
  /** A resource id, or a made-up key for a tile that stands for several. */
  id: string;
  name: string;
  caption: string;
  typeLabel: string;
  runtimeKind?: MapWorkloadRuntime;
  platformBadge?: string;
  status: string;
  health: MapHealth;
  attentionReasons?: string[];
  attentionPill?: string;
  hasActiveAlert?: boolean;
  alertSummary?: MapHost['alertSummary'];
  lastSeenMs?: number;
  hasCollectionError?: boolean;
  /** A logo key for an app the catalogue knows. */
  icon?: string;
  /** An outline glyph, for hardware, storage and the Internet. */
  platform?: MapGlyphKey;
  /** The first network the thing is on, as an id into `networks`. */
  segmentId?: string;
  /** Networks for filtering and inspection. A workload with no network of
   * its own is included with its host. Only a direct address sets segmentId. */
  segmentIds?: string[];
  /** True when the tile caption states a collected connection (`via` container or route). */
  hasConnectionCaption?: boolean;
  /** The catalogue role stays available even when a route replaces the caption. */
  appRole?: MapAppRole;
  /** Human-readable purpose category for workload tiles (e.g. `Media`, `Monitoring`, `Other`). */
  categoryLabel?: string;
  /** True when targeted by a reverse proxy route or Kubernetes Ingress. */
  isRouted?: boolean;
  vmid?: number;
  composeProject?: string;
  hostId?: string;
  hostName?: string;
  /** Cluster name (when the host or workload belongs to a cluster) for search parity across views. */
  clusterName?: string;
  /** Parent guest resource ID when a Docker container runs inside a coalesced VM/LXC guest. */
  parentGuestId?: string;
  cpuCores?: number;
  memoryTotalBytes?: number;
  versionLabel?: string;
  temperatureC?: number;
  gpuSummary?: string;
  gpuUtilPercent?: number;
  gpuTempC?: number;
  accelerators?: string[];
  diskSummary?: string;
  diskMaxTempC?: number;
  unhealthyDiskCount?: number;
  usedPercent?: number;
  totalBytes?: number;
  sizeLabel?: string;
  vdevLayout?: string;
  storageType?: string;
  uptimeSeconds?: number;
  pendingUpdates?: number;
  lastBackupAt?: string;
  zfsState?: string;
  rebuildInProgress?: boolean;
  zfsErrorCount?: number;
  /** Every resource a merged tile stands for, where that is more than its own id. */
  memberIds?: string[];
  /** The backup server a datastore is on, when another has one of that name. */
  datastoreServer?: string;
  cpu?: number;
  memory?: number;
  memoryMayIncludeCache?: boolean;
  netRxBytes?: number;
  netTxBytes?: number;
  netTotalBytes?: number;
  trafficTier?: MapTrafficTier;
  diskReadBytes?: number;
  diskWriteBytes?: number;
  diskTotalBytes?: number;
  diskTier?: MapTrafficTier;
  /** True for guest, container, and pod workload tiles (as opposed to hosts, pools, or checks). */
  isWorkload?: boolean;
  latencyMs?: number;
  linkSpeedMbps?: number;
  linkUtilizationPercent?: number;
  linkDownCount?: number;
  firewallEnabled?: boolean;
  dockerNetworks?: string[];
  probeSummary?: string;
  certWarning?: string;
  address?: string;
  detail?: string;
  /** One note per connection or group of clients. */
  links?: MapConnectionNote[];
  /** The one of `links` that counts what a host runs, which is not a connection. */
  runsSummary?: string;
  /** False for a tile that stands for several things and opens none. */
  navigable: boolean;
  /**
   * The address of a thing the map draws and nothing monitors. Its tile opens
   * the form that adds a check for it, with the address filled in.
   */
  checkAddress?: string;
}

/** A stated connection between two drawn tiles. No line is drawn for it. */
interface DiagramLink {
  fromId: string;
  toId: string;
  /** Short factual relationship label shown on hover connection arcs when <= 6 arcs are drawn. */
  label?: string;
}

export interface DiagramGroup {
  key: string;
  label: string;
  /** How many things the box holds, including any folded into one tile. */
  count: number;
  tiles: DiagramTile[];
  /** Every individual resource tile in this group before capping or folding. */
  allTiles: DiagramTile[];
  /** How many tiles in this group have critical or attention health. */
  attentionCount: number;
}

export interface DiagramNetwork {
  id: string;
  label: string;
  /** What the network was read from: a Proxmox bridge counts what is plugged in. */
  kind: MapSegmentKind;
  /** The subnet a bridge carries, whose bridge it is, or the VLANs folded into it. */
  detail?: string;
  memberCount: number;
  colorIndex: number;
  netTotalBytes?: number;
  trafficTier?: MapTrafficTier;
  linkSpeedMbps?: number;
  linkDownCount?: number;
}

export interface DiagramHostStack {
  key: string;
  label: string;
  tiles: DiagramTile[];
  /** Set when the box is a guest and what runs inside it. The guest's tile is first. */
  guestId?: string;
}

export interface DiagramHostFrame {
  id: string;
  host: DiagramTile;
  clusterId?: string;
  clusterName?: string;
  clusterTypeLabel?: string;
  clusterPools?: DiagramTile[];
  stacks: DiagramHostStack[];
  looseTiles: DiagramTile[];
  pools: DiagramTile[];
  allTiles: DiagramTile[];
  attentionCount: number;
  totalCount: number;
  /** All workload rows in this host drawer before map filters, when narrowed. */
  unfilteredWorkloadCount?: number;
  overflowCount: number;
  trafficTier?: MapTrafficTier;
  linkSpeedMbps?: number;
}

export interface DiagramExposedEntry {
  tile: DiagramTile;
  groupLabel?: string;
  hostnames: string[];
  ports?: string;
  proxyName?: string;
}

/**
 * How many networks the diagram names. Each one has a colour of its own, and
 * a tile is marked only with the colour of a network that is named, so two
 * unrelated networks never share a mark.
 */
export const DIAGRAM_MAX_NETWORKS = 6;

export interface ServiceDiagram {
  /** Set when something running exists to reach the Internet. */
  internet?: { label: string };
  /** Default gateways no monitored thing answers on, known only by address. */
  gateways: DiagramTile[];
  access?: DiagramGroup;
  /** Connections between tiles visible in the capped role groups. */
  links: DiagramLink[];
  /** Full set for host frames when role grouping has hidden an endpoint. */
  hostLinks?: DiagramLink[];
  networks: DiagramNetwork[];
  groups: DiagramGroup[];
  hostFrames: DiagramHostFrame[];
  sharedStorage?: DiagramGroup;
  checks?: DiagramGroup;
  exposed: DiagramExposedEntry[];
  storage?: DiagramGroup;
  backups?: DiagramGroup;
  hardware?: DiagramGroup;
  serviceCount: number;
  /** Workloads found only through their network provider, included in the filtered groups. */
  relatedResourceCount?: number;
  /** Aggregate live estate network throughput in bytes per second, avoiding host/guest double-counting. */
  estateTrafficBytes?: number;
  /** True when any drawn host frame, hardware tile, or network reports a positive physical link speed. */
  hasLinkSpeeds?: boolean;
}

export interface ServiceDiagramFilter {
  /** Keep only resources whose health is critical or attention. */
  attentionOnly?: boolean;
  /** Keep only resources with active live network traffic (> 0 B/s). */
  activeTrafficOnly?: boolean;
  /** Case-insensitive search query matched across names, types, hosts, addresses, and groups. */
  query?: string;
  /** Keep only resources belonging to this planned network id. */
  networkId?: string;
}

interface ServiceDiagramOptions {
  /** The most tiles one group draws before the rest fold into one. */
  maxTilesPerGroup?: number;
  /** Optional filter applied across the full inventory before per-group capping. */
  filter?: ServiceDiagramFilter;
}

export const DIAGRAM_MAX_TILES_PER_GROUP = 24;
/** The most gateway tiles drawn. An estate has one or two. */
const DIAGRAM_MAX_GATEWAYS = 3;

const SERVICE_SECTION = /^(vms|lxcs|containers|ns:.*)$/;
// Remote desktop is a way in without being a path to the Internet.
const INTERNET_ROLES: readonly MapAppRole[] = ['tunnel', 'VPN', 'reverse proxy'];

const HEALTH_RANK: Record<MapHealth, number> = {
  critical: 5,
  attention: 4,
  stale: 3,
  unknown: 2,
  ok: 1,
  off: 0,
};
const worst = (a: MapHealth, b: MapHealth): MapHealth => (HEALTH_RANK[a] >= HEALTH_RANK[b] ? a : b);

const collator = new Intl.Collator(undefined, { numeric: true, sensitivity: 'base' });

const plural = (count: number, one: string, many: string): string =>
  `${count.toLocaleString()} ${count === 1 ? one : many}`;

// Up to three names, then how many more: enough to recognise a short list
// and short enough for one line of a hover.
const shortNameList = (sorted: string[]): string =>
  sorted.length <= 3 ? sorted.join(', ') : `${sorted.slice(0, 3).join(', ')} +${sorted.length - 3}`;

const nameList = (names: string[]): string => shortNameList([...names].sort(collator.compare));

export const mapConnectionPreview = (note: MapConnectionNote): string =>
  typeof note === 'string'
    ? note
    : `${note.label} (${shortNameList(note.clients.map((client) => client.name))})`;

const hostsOf = (model: InfrastructureMapModel): MapHost[] =>
  model.blocks.flatMap((block) => (block.kind === 'group' ? block.group.hosts : [block.host]));

export const formatMapLinkSpeed = (speedMbps: number): string => {
  if (!Number.isFinite(speedMbps) || speedMbps <= 0) return '';
  return speedMbps >= 1000
    ? `${Number((speedMbps / 1000).toFixed(1))}G`
    : `${Math.round(speedMbps)}M`;
};

export const formatMapLatency = (latencyMs: number): string => {
  if (!Number.isFinite(latencyMs) || latencyMs < 0) return '';
  if (latencyMs < 1) return '<1 ms';
  if (latencyMs < 10) return `${Math.round(latencyMs * 10) / 10} ms`;
  return `${Math.round(latencyMs)} ms`;
};

const tileNetworkTelemetry = (
  source: Pick<
    MapHost,
    | 'netRxBytes'
    | 'netTxBytes'
    | 'diskReadBytes'
    | 'diskWriteBytes'
    | 'linkSpeedMbps'
    | 'linkUtilizationPercent'
    | 'linkDownCount'
  > & {
    latencyMs?: number;
    firewallEnabled?: boolean;
  },
): Pick<
  DiagramTile,
  | 'netRxBytes'
  | 'netTxBytes'
  | 'netTotalBytes'
  | 'trafficTier'
  | 'diskReadBytes'
  | 'diskWriteBytes'
  | 'diskTotalBytes'
  | 'diskTier'
  | 'latencyMs'
  | 'linkSpeedMbps'
  | 'linkUtilizationPercent'
  | 'linkDownCount'
  | 'firewallEnabled'
> => {
  const hasNet = source.netRxBytes !== undefined || source.netTxBytes !== undefined;
  const netTotalBytes = hasNet ? (source.netRxBytes ?? 0) + (source.netTxBytes ?? 0) : undefined;
  const trafficTier = resolveMapTrafficTier(netTotalBytes);
  const hasDisk = source.diskReadBytes !== undefined || source.diskWriteBytes !== undefined;
  const diskTotalBytes = hasDisk
    ? (source.diskReadBytes ?? 0) + (source.diskWriteBytes ?? 0)
    : undefined;
  const diskTier = resolveMapDiskTier(diskTotalBytes);
  return {
    ...(source.netRxBytes !== undefined ? { netRxBytes: source.netRxBytes } : {}),
    ...(source.netTxBytes !== undefined ? { netTxBytes: source.netTxBytes } : {}),
    ...(netTotalBytes !== undefined ? { netTotalBytes } : {}),
    ...(trafficTier !== undefined ? { trafficTier } : {}),
    ...(source.diskReadBytes !== undefined ? { diskReadBytes: source.diskReadBytes } : {}),
    ...(source.diskWriteBytes !== undefined ? { diskWriteBytes: source.diskWriteBytes } : {}),
    ...(diskTotalBytes !== undefined ? { diskTotalBytes } : {}),
    ...(diskTier !== undefined ? { diskTier } : {}),
    ...(source.latencyMs !== undefined ? { latencyMs: source.latencyMs } : {}),
    ...(source.linkSpeedMbps !== undefined ? { linkSpeedMbps: source.linkSpeedMbps } : {}),
    ...(source.linkUtilizationPercent !== undefined
      ? { linkUtilizationPercent: source.linkUtilizationPercent }
      : {}),
    ...(source.linkDownCount !== undefined ? { linkDownCount: source.linkDownCount } : {}),
    ...(source.firewallEnabled ? { firewallEnabled: true } : {}),
  };
};

const annotateNetworkMetrics = (
  model: InfrastructureMapModel,
  networks: DiagramNetwork[],
  networkOf: (segmentId: string | undefined) => string | undefined,
): DiagramNetwork[] => {
  const statsByNetwork = new Map<
    string,
    {
      hasWorkloadNet: boolean;
      workloadNetSum: number;
      hasHostNet: boolean;
      hostNetSum: number;
      maxLinkSpeed: number;
      linkDownCount: number;
    }
  >();
  const statsFor = (id: string) => {
    let stats = statsByNetwork.get(id);
    if (!stats) {
      stats = {
        hasWorkloadNet: false,
        workloadNetSum: 0,
        hasHostNet: false,
        hostNetSum: 0,
        maxLinkSpeed: 0,
        linkDownCount: 0,
      };
      statsByNetwork.set(id, stats);
    }
    return stats;
  };
  const plannedIds = (segmentIds: readonly string[] | undefined): string[] => [
    ...new Set(
      (segmentIds ?? [])
        .map((segmentId) => networkOf(segmentId))
        .filter((id): id is string => Boolean(id)),
    ),
  ];

  for (const host of hostsOf(model)) {
    if (host.isResource) {
      const hostHasNet = host.netRxBytes !== undefined || host.netTxBytes !== undefined;
      const hostTotal = hostHasNet ? (host.netRxBytes ?? 0) + (host.netTxBytes ?? 0) : 0;
      const hostNetworkIds = plannedIds(host.ownSegmentIds);
      const singleHostNetwork = hostNetworkIds.length === 1;
      for (const id of hostNetworkIds) {
        const stats = statsFor(id);
        if (hostHasNet && singleHostNetwork) {
          stats.hasHostNet = true;
          stats.hostNetSum += hostTotal;
        }
      }
      for (const link of host.networkLinks ?? []) {
        for (const id of plannedIds(link.segmentIds)) {
          const stats = statsFor(id);
          stats.maxLinkSpeed = Math.max(stats.maxLinkSpeed, link.speedMbps ?? 0);
          if (link.down) stats.linkDownCount += 1;
        }
      }
    }
    for (const section of host.sections) {
      if (!SERVICE_SECTION.test(section.key)) continue;
      for (const item of section.items) {
        const itemHasNet = item.netRxBytes !== undefined || item.netTxBytes !== undefined;
        if (!itemHasNet) continue;
        const itemNetworkIds = plannedIds(item.segmentIds);
        // Only attribute resource-total traffic when it belongs to one planned network.
        // Dual-homed workloads report combined NIC counters, not per-network splits.
        if (itemNetworkIds.length !== 1) continue;
        const itemTotal = (item.netRxBytes ?? 0) + (item.netTxBytes ?? 0);
        const stats = statsFor(itemNetworkIds[0]);
        stats.hasWorkloadNet = true;
        stats.workloadNetSum += itemTotal;
      }
    }
  }

  return networks.map((network) => {
    const stats = statsByNetwork.get(network.id);
    if (!stats) return network;
    const netTotalBytes = stats.hasWorkloadNet
      ? stats.workloadNetSum
      : stats.hasHostNet
        ? stats.hostNetSum
        : undefined;
    const trafficTier = resolveMapTrafficTier(netTotalBytes);
    return {
      ...network,
      ...(netTotalBytes !== undefined ? { netTotalBytes } : {}),
      ...(trafficTier !== undefined ? { trafficTier } : {}),
      ...(stats.maxLinkSpeed > 0 ? { linkSpeedMbps: stats.maxLinkSpeed } : {}),
      ...(stats.linkDownCount > 0 ? { linkDownCount: stats.linkDownCount } : {}),
    };
  });
};

interface NetworkPlan {
  networks: DiagramNetwork[];
  /** The named network a tile on a segment is marked with. */
  networkOf: (segmentId: string | undefined) => string | undefined;
  /** The address a tile answers on, with the bridge or port group it is on. */
  where: (
    address: string | undefined,
    segmentIds: readonly string[] | undefined,
    onBridge?: boolean,
  ) => string | undefined;
}

// The tags a bridge carries, short enough for a pill. The bridge's own name
// already stands for its untagged network.
const vlanPhrase = (vlans: number[]): string => {
  const tags = vlans.filter((vlan) => vlan > 0).sort((a, b) => a - b);
  if (tags.length === 0) return '';
  const shown = tags.slice(0, 4).join(', ') + (tags.length > 4 ? ` +${tags.length - 4}` : '');
  return `${tags.length === 1 ? 'VLAN' : 'VLANs'} ${shown}`;
};

/**
 * Which networks the diagram names. Up to the cap, each network is one. Past
 * it, the VLANs of one Proxmox bridge are named together, the way its owner
 * says it ("vmbr0, VLANs 20, 30 and 40"), and what still does not fit is left
 * to the "+N more" pill, unmarked. A tile's hover always names the exact
 * bridge and VLAN, so folding hides nothing.
 */
const planNetworks = (model: InfrastructureMapModel): NetworkPlan => {
  const segments = model.segments.filter((segment) => segment.id !== OTHER_SEGMENT_ID);
  // A subnet or range only repeats the address beside it.
  const names = new Map(
    segments
      .filter((segment) => segment.kind === 'bridge' || segment.kind === 'portgroup')
      .map((segment) => [segment.id, segment.label]),
  );
  const where: NetworkPlan['where'] = (address, segmentIds, onBridge = true) => {
    const on = onBridge ? (segmentIds ?? []).flatMap((id) => names.get(id) ?? []) : [];
    return (
      [address, on.length > 0 ? `on ${on.join(' and ')}` : ''].filter(Boolean).join(' ') ||
      undefined
    );
  };
  const plain = ({ id, label, kind, detail, memberCount, colorIndex }: MapSegment) => ({
    id,
    label,
    kind,
    ...(detail ? { detail } : {}),
    memberCount,
    colorIndex,
  });
  if (segments.length <= DIAGRAM_MAX_NETWORKS) {
    const networkOf: NetworkPlan['networkOf'] = (segmentId) => segmentId;
    return {
      networks: annotateNetworkMetrics(model, segments.map(plain), networkOf),
      networkOf,
      where,
    };
  }

  // Fold the networks of one bridge. A bridge with a single network gains
  // nothing from it and keeps its own name.
  const byBridge = new Map<string, MapSegment[]>();
  for (const segment of segments) {
    if (!segment.bridge) continue;
    const key = `bridge:${segment.bridge.scope}:${segment.bridge.name}`;
    byBridge.set(key, [...(byBridge.get(key) ?? []), segment]);
  }
  const foldOf = new Map<string, string>();
  for (const [key, members] of byBridge) {
    if (members.length < 2) continue;
    for (const member of members) foldOf.set(member.id, key);
  }
  // A guest on two VLANs of one bridge is connected to that bridge once.
  const connected = new Map<string, Set<string>>();
  const count = (id: string, segmentIds: readonly string[] | undefined) => {
    for (const segmentId of segmentIds ?? []) {
      const fold = foldOf.get(segmentId);
      if (!fold) continue;
      connected.set(fold, (connected.get(fold) ?? new Set<string>()).add(id));
    }
  };
  for (const host of hostsOf(model)) {
    count(host.id, host.ownSegmentIds);
    for (const section of host.sections) {
      for (const item of section.items) count(item.id, item.segmentIds);
    }
  }
  const folded: DiagramNetwork[] = [...byBridge]
    .filter(([, members]) => members.length > 1)
    .map(([key, members]) => ({
      id: key,
      label: members[0].bridge?.name ?? members[0].label,
      kind: 'bridge' as const,
      detail: vlanPhrase(members.map((member) => member.bridge?.vlan ?? 0)),
      memberCount:
        connected.get(key)?.size ?? members.reduce((sum, member) => sum + member.memberCount, 0),
      colorIndex: 0,
    }));
  const scopeOf = new Map(
    [...byBridge].map(([key, members]) => [key, members[0].bridge?.scope ?? '']),
  );
  const kept = segments.filter((segment) => !foldOf.has(segment.id)).map(plain);
  // Two clusters can both have a `vmbr0`; say whose each one is.
  const uses = new Map<string, number>();
  for (const network of [...folded, ...kept]) {
    uses.set(network.label, (uses.get(network.label) ?? 0) + 1);
  }
  const networks = [
    ...folded.map((network) => {
      // One fact per pill: whose bridge it is where that tells two apart,
      // otherwise the tags. A tile's hover has the exact VLAN either way.
      const whose = (uses.get(network.label) ?? 0) > 1 ? scopeOf.get(network.id) : '';
      const { detail: tags, ...rest } = network;
      const detail = whose || tags;
      return { ...rest, ...(detail ? { detail } : {}) };
    }),
    ...kept,
  ]
    .sort((a, b) => b.memberCount - a.memberCount || collator.compare(a.label, b.label))
    .map((network, index) => ({ ...network, colorIndex: index }));
  const networkOf: NetworkPlan['networkOf'] = (segmentId) =>
    foldOf.get(segmentId ?? '') ?? segmentId;
  return {
    networks: annotateNetworkMetrics(model, networks, networkOf),
    networkOf,
    where,
  };
};

const plannedTileNetworks = (
  segmentIds: readonly string[] | undefined,
  plan: NetworkPlan,
): { segmentId?: string; segmentIds?: string[] } => {
  if (!segmentIds?.length) return {};
  const mapped = [
    ...new Set(
      segmentIds.map((id) => plan.networkOf(id)).filter((id): id is string => Boolean(id)),
    ),
  ];
  if (mapped.length === 0) return {};
  return { segmentId: mapped[0], segmentIds: mapped };
};

const serviceTile = (item: MapItem, host: MapHost, plan: NetworkPlan): DiagramTile => {
  const ingressHosts = item.ingressHosts?.length ? item.ingressHosts : undefined;
  return {
    id: item.id,
    name: item.name,
    caption: ingressHosts ? mapRouteLabel(ingressHosts) : (item.app?.role ?? host.name),
    typeLabel: item.app ? `${item.app.label} · ${item.typeLabel}` : item.typeLabel,
    ...(item.runtimeKind ? { runtimeKind: item.runtimeKind } : {}),
    status: item.status,
    health: item.health,
    ...(item.hasActiveAlert ? { hasActiveAlert: true } : {}),
    ...(item.hasCollectionError ? { hasCollectionError: true } : {}),
    ...(item.attentionReasons?.length ? { attentionReasons: item.attentionReasons } : {}),
    ...(item.attentionPill ? { attentionPill: item.attentionPill } : {}),
    ...(item.app?.icon ? { icon: item.app.icon } : {}),
    ...(item.app?.role ? { appRole: item.app.role } : {}),
    ...plannedTileNetworks(item.segmentIds, plan),
    ...(ingressHosts ? { hasConnectionCaption: true } : {}),
    categoryLabel: MAP_CATEGORY_LABEL[item.category ?? 'other'],
    ...(item.vmid !== undefined ? { vmid: item.vmid } : {}),
    ...(item.composeProject ? { composeProject: item.composeProject } : {}),
    ...(item.parentGuestId ? { parentGuestId: item.parentGuestId } : {}),
    ...(host.isResource ? { hostId: host.id, hostName: host.name } : {}),
    cpu: item.cpu,
    memory: item.memory,
    ...(item.memoryMayIncludeCache ? { memoryMayIncludeCache: true } : {}),
    ...(item.uptimeSeconds !== undefined ? { uptimeSeconds: item.uptimeSeconds } : {}),
    ...(item.pendingUpdates !== undefined ? { pendingUpdates: item.pendingUpdates } : {}),
    ...(item.lastBackupAt ? { lastBackupAt: item.lastBackupAt } : {}),
    ...tileNetworkTelemetry(item),
    isWorkload: true,
    ...(item.accelerators?.length ? { accelerators: item.accelerators } : {}),
    ...(item.dockerNetworks?.length ? { dockerNetworks: item.dockerNetworks } : {}),
    address: plan.where(item.address, item.segmentIds, Boolean(item.onBridge)),
    detail: item.detail,
    ...(ingressHosts ? { links: [`Ingress: ${ingressHosts.join(', ')}`] } : {}),
    navigable: true,
  };
};

const GEAR_GLYPH: Record<AvailabilityNetworkGearKind, MapGlyphKey> = {
  router: 'gateway',
  switch: 'switch',
  access_point: 'access-point',
};

// A check on a router, a switch or an access point. It is drawn as the
// device and says which, where a plain check says its address.
const gearTile = (
  item: MapItem,
  kind: AvailabilityNetworkGearKind,
  plan: NetworkPlan,
): DiagramTile => {
  const noun = getAvailabilityTargetKindInfo(kind)?.noun ?? kind;
  return {
    id: item.id,
    name: item.name,
    caption: item.latencyMs !== undefined ? `${noun} · ${formatMapLatency(item.latencyMs)}` : noun,
    typeLabel: item.typeLabel,
    status: item.status,
    health: item.health,
    ...(item.hasActiveAlert ? { hasActiveAlert: true } : {}),
    ...(item.hasCollectionError ? { hasCollectionError: true } : {}),
    ...(item.attentionReasons?.length ? { attentionReasons: item.attentionReasons } : {}),
    ...(item.attentionPill ? { attentionPill: item.attentionPill } : {}),
    platform: GEAR_GLYPH[kind],
    ...plannedTileNetworks(item.segmentIds, plan),
    address: plan.where(item.address, item.segmentIds, Boolean(item.onBridge)),
    ...tileNetworkTelemetry(item),
    ...(item.probeSummary ? { probeSummary: item.probeSummary } : {}),
    ...(item.certWarning ? { certWarning: item.certWarning } : {}),
    navigable: true,
  };
};

const serviceItemsOf = (host: MapHost): MapItem[] =>
  host.sections.filter((section) => SERVICE_SECTION.test(section.key)).flatMap((s) => s.items);

// Whether a container is the app its guest was made to run. The catalogue
// decides where it knows both. Where it knows neither, the same name does.
const isGuestsOwnApp = (guest: MapItem, container: MapItem): boolean => {
  if (guest.app || container.app) return guest.app?.id === container.app?.id;
  if (container.matchesGuestName) return true;
  return guest.name.trim().toLowerCase() === container.name.trim().toLowerCase();
};

const foldTile = (key: string, name: string, caption: string): DiagramTile => ({
  id: key,
  name,
  caption,
  typeLabel: caption,
  status: '',
  health: 'off',
  navigable: false,
});

export const isDiagramTileAttention = (health: MapHealth): boolean =>
  health === 'critical' || health === 'attention';

/** Sort tiles with Critical first, then Needs attention, then Stale/Unknown, Healthy, Off, then name. */
export const compareDiagramTilesByAttention = (a: DiagramTile, b: DiagramTile): number =>
  HEALTH_RANK[b.health] - HEALTH_RANK[a.health] || collator.compare(a.name, b.name);

/** Combined live network + disk throughput (bytes/sec) for one tile, or 0 when idle. */
export const tileActivityBytes = (tile: DiagramTile): number =>
  (tile.netTotalBytes ?? 0) + (tile.diskTotalBytes ?? 0);

/** True when a tile reports any positive live network or disk throughput. */
export const isDiagramTileActive = (tile: DiagramTile): boolean =>
  (tile.netTotalBytes !== undefined && tile.netTotalBytes > 0) ||
  (tile.diskTotalBytes !== undefined && tile.diskTotalBytes > 0);

const measuredActivityBytes = (tile: DiagramTile): number =>
  tile.netTotalBytes !== undefined || tile.diskTotalBytes !== undefined
    ? tileActivityBytes(tile)
    : -1;

/** Sort tiles by combined live network and disk throughput descending, then attention and name. */
export const compareDiagramTilesByTraffic = (a: DiagramTile, b: DiagramTile): number =>
  measuredActivityBytes(b) - measuredActivityBytes(a) || compareDiagramTilesByAttention(a, b);

/** Multi-term case-insensitive search matcher across a tile's visible and contextual metadata. */
export const matchesDiagramTileQuery = (
  tile: DiagramTile,
  query: string,
  extraText = '',
): boolean => {
  const tokens = query.trim().toLowerCase().split(/\s+/).filter(Boolean);
  if (tokens.length === 0) return true;
  const haystack = [
    tile.name,
    tile.caption,
    tile.typeLabel,
    tile.appRole,
    tile.platformBadge,
    tile.runtimeKind === 'docker' ? 'docker' : undefined,
    tile.status,
    tile.health,
    ...(tile.attentionReasons ?? []),
    tile.vmid !== undefined ? String(tile.vmid) : undefined,
    tile.composeProject,
    tile.hostName,
    tile.clusterName,
    tile.versionLabel,
    tile.gpuSummary,
    ...(tile.accelerators ?? []),
    tile.diskSummary,
    tile.sizeLabel,
    tile.vdevLayout,
    tile.storageType,
    tile.zfsState,
    tile.rebuildInProgress ? 'rebuilding' : undefined,
    tile.address,
    tile.detail,
    ...(tile.dockerNetworks ?? []),
    tile.probeSummary,
    tile.certWarning,
    extraText,
  ]
    .filter(Boolean)
    .join(' ')
    .toLowerCase();
  return tokens.every((token) => haystack.includes(token));
};

/** Return every populated group in a service diagram in visual order. */
export const collectDiagramGroups = (diagram: ServiceDiagram): DiagramGroup[] =>
  [diagram.access, ...diagram.groups, diagram.storage, diagram.backups, diagram.hardware].filter(
    (group): group is DiagramGroup => group !== undefined,
  );

/** Find a host frame by its `host:<id>` group key. */
export const findDiagramHostFrame = (
  diagram: ServiceDiagram,
  groupKey: string,
): DiagramHostFrame | undefined => {
  if (!groupKey.startsWith('host:')) return undefined;
  return diagram.hostFrames.find((candidate) => `host:${candidate.id}` === groupKey);
};

/** Find a group by key, including shared storage, checks, and `host:<id>` host frames. */
export const findDiagramGroup = (
  diagram: ServiceDiagram,
  groupKey: string,
): DiagramGroup | undefined => {
  const direct = collectDiagramGroups(diagram).find((group) => group.key === groupKey);
  if (direct) return direct;
  if (diagram.sharedStorage?.key === groupKey) return diagram.sharedStorage;
  if (diagram.checks?.key === groupKey) return diagram.checks;
  const frame = findDiagramHostFrame(diagram, groupKey);
  if (frame) {
    return {
      key: `host:${frame.id}`,
      label: frame.host.name,
      count: frame.allTiles.length,
      tiles: [...frame.stacks.flatMap((stack) => stack.tiles), ...frame.looseTiles],
      allTiles: frame.allTiles,
      attentionCount: frame.attentionCount,
    };
  }
  return undefined;
};

/** The host readout and its drawer describe the same workload rows. */
export const hostWorkloadLabel = (frame: DiagramHostFrame): string => {
  const total = frame.unfilteredWorkloadCount ?? frame.allTiles.length;
  const label = plural(total, 'workload', 'workloads');
  return frame.unfilteredWorkloadCount
    ? `${frame.allTiles.length.toLocaleString()} of ${label}`
    : label;
};

/** Return every exposed service (reverse-proxied hostnames or published ports) in the diagram. */
export const collectExposedEntries = (diagram: ServiceDiagram): DiagramExposedEntry[] =>
  diagram.exposed;

/** Count all individual resources represented across every group in a service diagram. */
export const countDiagramResources = (diagram: ServiceDiagram): number =>
  collectDiagramGroups(diagram).reduce((sum, group) => sum + group.allTiles.length, 0);

const tileNetworkIds = (tile: DiagramTile): readonly string[] =>
  tile.segmentIds?.length ? tile.segmentIds : tile.segmentId ? [tile.segmentId] : [];

/** Return every individual resource tile attached to the given planned network id, sorted by attention. */
export const collectNetworkTiles = (
  diagram: ServiceDiagram,
  networkId: string,
): Array<{ tile: DiagramTile; groupLabel: string }> => {
  const seen = new Set<string>();
  const out: Array<{ tile: DiagramTile; groupLabel: string }> = [];
  for (const group of collectDiagramGroups(diagram)) {
    for (const tile of group.allTiles) {
      if (seen.has(tile.id) || !tileNetworkIds(tile).includes(networkId)) continue;
      seen.add(tile.id);
      out.push({ tile, groupLabel: group.label });
    }
  }
  return out.sort((a, b) => compareDiagramTilesByAttention(a.tile, b.tile));
};

/** Return every unique navigable tile across the diagram with live network or disk activity (> 0 B/s), busiest first. */
export const collectActiveTrafficTiles = (
  diagram: ServiceDiagram,
): Array<{ tile: DiagramTile; groupLabel: string }> => {
  const seen = new Set<string>();
  const out: Array<{ tile: DiagramTile; groupLabel: string }> = [];
  for (const group of collectDiagramGroups(diagram)) {
    for (const tile of group.allTiles) {
      if (!tile.navigable || seen.has(tile.id)) continue;
      if (isDiagramTileActive(tile)) {
        seen.add(tile.id);
        out.push({ tile, groupLabel: group.label });
      }
    }
  }
  return out.sort((a, b) => compareDiagramTilesByTraffic(a.tile, b.tile));
};

// Running things first, then by name, so the tiles that fold away when a
// group is large are the ones that are switched off.
const byRunningThenName = (a: DiagramTile, b: DiagramTile): number =>
  Number(a.health === 'off') - Number(b.health === 'off') || collator.compare(a.name, b.name);

const capTiles = (key: string, tiles: DiagramTile[], max: number): DiagramTile[] => {
  if (tiles.length <= max) return tiles;
  const rest = tiles.length - (max - 1);
  return [...tiles.slice(0, max - 1), foldTile(`${key}:more`, `+${rest}`, 'more')];
};

// A box of tiles, cut to size, that still knows how many things it stands for.
const box = (
  key: string,
  label: string,
  tiles: DiagramTile[],
  max: number,
  foldedTiles: DiagramTile[] = [],
): DiagramGroup => {
  const allTiles = [...tiles.filter((tile) => tile.navigable), ...foldedTiles];
  return {
    key,
    label,
    count: allTiles.length,
    tiles: capTiles(key, tiles, max),
    allTiles,
    attentionCount: allTiles.filter((tile) => isDiagramTileAttention(tile.health)).length,
  };
};

interface PoolEntry {
  pool: MapPool;
  /** What the pool belongs to when no host is named: its cluster. */
  owner: string;
  /** The hosts the pool is on or set up on. */
  hostIds: readonly string[];
  /** The host that owns this local pool, when it is not shared storage. */
  localHostId?: string;
  /** The cluster that shares the pool, when one does. */
  clusterId?: string;
}

/** A drawn pool tile and every pool it stands for. */
interface PoolTile {
  tile: DiagramTile;
  pools: MapPool[];
  hostIds: Set<string>;
}

const poolTiles = (
  pools: PoolEntry[],
  platform: MapGlyphKey,
  hostName: (id: string) => string | undefined,
): PoolTile[] => {
  // Host-local pools stay separate per host so two machines with the same
  // pool name (such as `local-zfs`) keep distinct readings, health, links,
  // and navigation targets. Shared storage stays scoped by cluster so two
  // clusters sharing a name stay distinct. A backup target that several nodes
  // mount is one tile, but a datastore belongs to its own backup server.
  const byKey = new Map<
    string,
    {
      pool: MapPool;
      cluster?: string;
      localHostId?: string;
      pools: MapPool[];
      owners: Set<string>;
      hostIds: Set<string>;
      health: MapHealth;
    }
  >();
  const clustersByName = new Map<string, Set<string>>();
  const serversByDatastore = new Map<string, Set<string>>();
  for (const { pool, owner, hostIds, localHostId: ownHostId, clusterId } of pools) {
    const localHostId =
      pool.backup && pool.storageType?.toLowerCase() !== 'pbs-datastore' ? undefined : ownHostId;
    // Hosts Pulse draws say more than the cluster they are in.
    const named = hostIds.map(hostName).filter((name): name is string => Boolean(name));
    const owners = named.length > 0 ? named : owner ? [owner] : [];
    const scope = localHostId ? `host:${localHostId}` : pool.backup ? '' : (clusterId ?? '');
    if (!pool.backup && !localHostId) {
      clustersByName.set(pool.name, (clustersByName.get(pool.name) ?? new Set()).add(scope));
    }
    if (pool.backup && localHostId) {
      serversByDatastore.set(
        pool.name,
        (serversByDatastore.get(pool.name) ?? new Set()).add(localHostId),
      );
    }
    const key = `${scope}\n${pool.name}`;
    const entry = byKey.get(key);
    if (entry) {
      for (const name of owners) entry.owners.add(name);
      for (const id of hostIds) entry.hostIds.add(id);
      entry.pools.push(pool);
      entry.health = worst(entry.health, pool.health);
    } else {
      byKey.set(key, {
        pool,
        ...(clusterId && !pool.backup ? { cluster: owner } : {}),
        ...(localHostId ? { localHostId } : {}),
        pools: [pool],
        owners: new Set(owners),
        hostIds: new Set(hostIds),
        health: pool.health,
      });
    }
  }
  return [...byKey.values()]
    .map(({ pool, cluster, localHostId, pools: members, owners, hostIds, health }): PoolTile => {
      const localHostName = localHostId ? hostName(localHostId) : undefined;
      const caption =
        cluster && (clustersByName.get(pool.name)?.size ?? 0) > 1
          ? cluster
          : owners.size > 1
            ? plural(owners.size, 'host', 'hosts')
            : ([...owners][0] ?? 'Shared');
      const usedPercent = members.reduce<number | undefined>(
        (acc, member) =>
          member.usedPercent === undefined
            ? acc
            : acc === undefined
              ? member.usedPercent
              : Math.max(acc, member.usedPercent),
        undefined,
      );
      const totalBytes = members.reduce<number | undefined>((maxBytes, member) => {
        if (member.totalBytes === undefined || !(member.totalBytes > 0)) return maxBytes;
        return maxBytes === undefined || member.totalBytes > maxBytes
          ? member.totalBytes
          : maxBytes;
      }, undefined);
      const sizeLabel = members.find((member) => member.sizeLabel)?.sizeLabel;
      const vdevLayout = members.find((member) => member.vdevLayout)?.vdevLayout;
      const storageType = members.find((member) => member.storageType)?.storageType;
      const zfsState =
        members.find(
          (member) => member.zfsState && /FAULT|OFFLINE|UNAVAIL|FAIL/i.test(member.zfsState),
        )?.zfsState ?? members.find((member) => member.zfsState)?.zfsState;
      const rebuildInProgress = members.some((member) => member.rebuildInProgress === true);
      const zfsErrorTotal = members.reduce((sum, member) => sum + (member.zfsErrorCount ?? 0), 0);
      const attentionReasons: string[] = [];
      const seenReasons = new Set<string>();
      for (const member of members) {
        for (const reason of member.attentionReasons ?? []) {
          const key = reason.trim().toLowerCase();
          if (!key || seenReasons.has(key) || attentionReasons.length >= 3) continue;
          seenReasons.add(key);
          attentionReasons.push(reason.trim());
        }
      }
      // Ceph reports its own record of a pool beside Proxmox's storage of the
      // same name, and only the storage has a row to open.
      const opens = members.find((member) => member.storageType?.toLowerCase() !== 'ceph') ?? pool;
      return {
        tile: {
          id: opens.id,
          name: pool.name,
          caption,
          typeLabel: [pool.backup ? 'Backup target' : 'Storage', sizeLabel]
            .filter(Boolean)
            .join(' · '),
          status: usedPercent === undefined ? '' : `${Math.round(usedPercent)}% used`,
          health,
          ...(localHostId ? { hostId: localHostId } : {}),
          ...(localHostName ? { hostName: localHostName } : {}),
          ...(localHostName && (serversByDatastore.get(pool.name)?.size ?? 0) > 1
            ? { datastoreServer: localHostName }
            : {}),
          ...(members.some((member) => member.hasCollectionError)
            ? { hasCollectionError: true }
            : {}),
          ...(attentionReasons.length > 0 ? { attentionReasons } : {}),
          platform,
          ...(usedPercent !== undefined ? { usedPercent } : {}),
          ...(totalBytes !== undefined ? { totalBytes } : {}),
          ...(sizeLabel ? { sizeLabel } : {}),
          ...(vdevLayout ? { vdevLayout } : {}),
          ...(storageType ? { storageType } : {}),
          ...(zfsState ? { zfsState } : {}),
          ...(rebuildInProgress ? { rebuildInProgress: true } : {}),
          ...(zfsErrorTotal > 0 ? { zfsErrorCount: zfsErrorTotal } : {}),
          ...(members.length > 1 ? { memberIds: members.map((member) => member.id) } : {}),
          navigable: true,
        },
        pools: members,
        hostIds,
      };
    })
    .sort(
      (a, b) =>
        collator.compare(a.tile.name, b.tile.name) ||
        collator.compare(a.tile.caption, b.tile.caption) ||
        collator.compare(a.tile.id, b.tile.id),
    );
};

const localPoolTile = (
  pool: MapPool,
  host: MapHost,
  drawn: ReadonlyMap<string, DiagramTile>,
  allTilesById: ReadonlyMap<string, DiagramTile>,
): DiagramTile => {
  const existing = drawn.get(pool.id);
  let links = existing?.links;
  if (!links && pool.consumerIds?.length) {
    const consumerNames = [
      ...new Set(
        pool.consumerIds
          .map((id) => allTilesById.get(id)?.name)
          .filter((name): name is string => Boolean(name)),
      ),
    ];
    if (consumerNames.length > 0) links = [`Used by ${nameList(consumerNames)}`];
  }
  return {
    id: pool.id,
    name: pool.name,
    caption: host.name,
    typeLabel: ['Storage', pool.sizeLabel].filter(Boolean).join(' · '),
    status: pool.usedPercent === undefined ? '' : `${Math.round(pool.usedPercent)}% used`,
    health: pool.health,
    ...(pool.hasCollectionError ? { hasCollectionError: true } : {}),
    ...(pool.attentionReasons?.length ? { attentionReasons: pool.attentionReasons } : {}),
    platform: 'storage',
    hostId: host.id,
    hostName: host.name,
    ...(pool.usedPercent !== undefined ? { usedPercent: pool.usedPercent } : {}),
    ...(pool.totalBytes !== undefined && pool.totalBytes > 0
      ? { totalBytes: pool.totalBytes }
      : {}),
    ...(pool.sizeLabel ? { sizeLabel: pool.sizeLabel } : {}),
    ...(pool.vdevLayout ? { vdevLayout: pool.vdevLayout } : {}),
    ...(pool.storageType ? { storageType: pool.storageType } : {}),
    ...(pool.zfsState ? { zfsState: pool.zfsState } : {}),
    ...(pool.rebuildInProgress ? { rebuildInProgress: true } : {}),
    ...(pool.zfsErrorCount !== undefined ? { zfsErrorCount: pool.zfsErrorCount } : {}),
    ...(links?.length ? { links: [...links] } : {}),
    navigable: true,
  };
};

/**
 * How close two readings of one filesystem have to be. A share is read by
 * the guest that mounts it and by the machine that holds it, at different
 * moments and with different rounding, so the bytes never match exactly; a
 * filesystem being written to moves between two polls too. Two different
 * filesystems the same size are told apart by what is on them, so a nearly
 * empty one is never matched.
 */
const SAME_FILESYSTEM_TOLERANCE = 0.0005;
const SAME_FILESYSTEM_MIN_USED = 0.01;

/** The most guests sharing an unknown filesystem that are joined pair by pair. */
const SHARED_MOUNT_MAX_JOINED = 6;

const isSameFilesystem = (a: MapMount, b: MapMount): boolean => {
  const size = Math.max(a.total, b.total);
  if (!(size > 0)) return false;
  if (Math.abs(a.total - b.total) > size * SAME_FILESYSTEM_TOLERANCE) return false;
  if (Math.min(a.used, b.used) < size * SAME_FILESYSTEM_MIN_USED) return false;
  return Math.abs(a.used - b.used) <= size * SAME_FILESYSTEM_TOLERANCE;
};

const poolBytes = (pool: MapPool): MapMount | undefined =>
  pool.totalBytes === undefined || pool.usedBytes === undefined
    ? undefined
    : { total: pool.totalBytes, used: pool.usedBytes };

// The one drawn pool a filesystem is on, or none when two could be.
const poolHolding = (mounts: readonly MapMount[], candidates: readonly PoolTile[]) => {
  const matches = candidates.filter(({ pools }) =>
    pools.some((pool) => {
      const bytes = poolBytes(pool);
      return bytes !== undefined && mounts.some((mount) => isSameFilesystem(mount, bytes));
    }),
  );
  return matches.length === 1 ? matches[0] : undefined;
};

// A container that carries other containers' networks is drawn first, then
// those containers, so the ones that share a network sit together in a box.
const withNetworkRuns = (
  tiles: DiagramTile[],
  providerOf: ReadonlyMap<string, string>,
): DiagramTile[] => {
  const here = new Set(tiles.map((tile) => tile.id));
  const placed = new Set<string>();
  const ordered: DiagramTile[] = [];
  // Running things stay ahead of switched-off ones, which are the ones a
  // full box folds away: a switched-off container keeps its place at the
  // back, beside nothing, and a running one never follows a switched-off one.
  const off = (tile: DiagramTile) => tile.health === 'off';
  const byId = new Map(tiles.map((tile) => [tile.id, tile]));
  const usersOf = new Map<string, DiagramTile[]>();
  for (const tile of tiles) {
    const provider = providerOf.get(tile.id);
    if (provider === undefined) continue;
    const users = usersOf.get(provider);
    if (users) users.push(tile);
    else usersOf.set(provider, [tile]);
  }
  const follows = (user: DiagramTile, provider: DiagramTile | undefined) =>
    provider !== undefined && here.has(provider.id) && off(user) === off(provider);
  for (const tile of tiles) {
    if (placed.has(tile.id)) continue;
    if (follows(tile, byId.get(providerOf.get(tile.id) ?? ''))) continue;
    ordered.push(tile);
    placed.add(tile.id);
    for (const user of usersOf.get(tile.id) ?? []) {
      if (follows(user, tile) && !placed.has(user.id)) {
        ordered.push(user);
        placed.add(user.id);
      }
    }
  }
  // A container whose provider is in the box but never placed (a loop of
  // two) still has to be drawn.
  for (const tile of tiles) if (!placed.has(tile.id)) ordered.push(tile);
  return ordered;
};

export function buildServiceDiagram(
  model: InfrastructureMapModel,
  options: ServiceDiagramOptions = {},
): ServiceDiagram {
  const max = Math.max(2, options.maxTilesPerGroup ?? DIAGRAM_MAX_TILES_PER_GROUP);
  const attentionOnly = Boolean(options.filter?.attentionOnly);
  const activeTrafficOnly = Boolean(options.filter?.activeTrafficOnly);
  const query = (options.filter?.query ?? '').trim();
  const networkId = options.filter?.networkId?.trim() || undefined;
  const hasFilter = attentionOnly || activeTrafficOnly || query.length > 0 || Boolean(networkId);
  const byCategory = new Map<MapCategoryId, DiagramTile[]>();
  const pools: PoolEntry[] = [];
  interface ClusterMeta {
    id: string;
    name: string;
    typeLabel: string;
    poolEntries: PoolEntry[];
  }
  const clusterMetaById = new Map<string, ClusterMeta>();
  const hostClusterById = new Map<string, ClusterMeta>();
  const standaloneSharedPoolEntries: PoolEntry[] = [];
  const hardware: DiagramTile[] = [];
  const backupServers: DiagramTile[] = [];
  const checks: DiagramTile[] = [];
  const hostIds = new Set<string>();
  const hostResources: MapHost[] = [];
  const hostTilesById = new Map<string, DiagramTile>();
  const hostWorkloads = new Map<string, Array<{ tile: DiagramTile; category: MapCategoryId }>>();
  const ingressHostsById = new Map<string, string[]>();
  const allTilesById = new Map<string, DiagramTile>();
  const checkTargets = new Map<string, string>();
  const mountsOf = new Map<string, MapMount[]>();
  let serviceCount = 0;
  const foldedOffTiles: DiagramTile[] = [];
  const plan = planNetworks(model);
  const networkSearchText = new Map(
    plan.networks.map((network) => [
      network.id,
      [network.label, network.detail].filter(Boolean).join(' '),
    ]),
  );
  const hostNames = new Map<string, string>();
  for (const host of hostsOf(model)) if (host.isResource) hostNames.set(host.id, host.name);
  const hostName = (id: string) => hostNames.get(id);

  for (const block of model.blocks) {
    if (block.kind === 'group') {
      const nonBackupEntries: PoolEntry[] = [];
      for (const pool of block.group.pools) {
        const entry: PoolEntry = {
          pool,
          owner: block.group.name,
          hostIds: pool.hostIds ?? [],
          clusterId: block.group.id,
        };
        pools.push(entry);
        if (!pool.backup) nonBackupEntries.push(entry);
      }
      const meta: ClusterMeta = {
        id: block.group.id,
        name: block.group.name,
        typeLabel: block.group.typeLabel,
        poolEntries: nonBackupEntries,
      };
      clusterMetaById.set(meta.id, meta);
      for (const host of block.group.hosts) {
        if (host.isResource) hostClusterById.set(host.id, meta);
      }
    }
  }
  // A guest made to run one app, with that app as a container inside it, is
  // one thing to the reader. The container gets no tile beside the guest: the
  // guest's tile stands for both and carries what only the container knew. A
  // container in a different state from its guest keeps its own tile, so the
  // difference is seen, and a filter draws what it matched as it is.
  const standsFor = new Map<string, string>();
  const absorbed = new Map<string, MapItem>();
  if (!hasFilter) {
    const guestHome = new Map<string, { item: MapItem; hostId: string }>();
    for (const host of hostsOf(model)) {
      if (!host.isResource) continue;
      for (const item of serviceItemsOf(host)) guestHome.set(item.id, { item, hostId: host.id });
    }
    for (const inner of hostsOf(model)) {
      const home = inner.insideGuestId ? guestHome.get(inner.insideGuestId) : undefined;
      if (!inner.isResource || !home || home.hostId === inner.id) continue;
      if (absorbed.has(home.item.id)) continue;
      const own = serviceItemsOf(inner).filter((item) => isGuestsOwnApp(home.item, item));
      if (own.length !== 1) continue;
      const [container] = own;
      if (container.health !== 'ok' && container.health !== home.item.health) continue;
      standsFor.set(container.id, home.item.id);
      absorbed.set(home.item.id, container);
    }
  }
  const shownAs = (id: string): string => standsFor.get(id) ?? id;

  for (const host of hostsOf(model)) {
    const hostClusterName = hostClusterById.get(host.id)?.name;
    const workloadsForHost: Array<{ tile: DiagramTile; category: MapCategoryId }> = [];
    for (const section of host.sections) {
      if (!SERVICE_SECTION.test(section.key)) continue;
      for (const item of section.items) {
        if (standsFor.has(item.id)) continue;
        const category = item.category ?? 'other';
        const tile = serviceTile(item, host, plan);
        if (hostClusterName) tile.clusterName = hostClusterName;
        allTilesById.set(tile.id, tile);
        if (item.ingressHosts?.length) ingressHostsById.set(tile.id, item.ingressHosts);
        workloadsForHost.push({ tile, category });
        // Something switched off that the catalogue cannot name says nothing
        // on an unfiltered diagram of what the estate does, so those fold into
        // one tile while staying searchable and inspectable in allTiles.
        if (category === 'other' && !item.app && item.health === 'off') {
          foldedOffTiles.push(tile);
          continue;
        }
        const list = byCategory.get(category) ?? [];
        list.push(tile);
        byCategory.set(category, list);
        if (item.mounts?.length) mountsOf.set(item.id, item.mounts);
      }
    }
    const services = workloadsForHost.length;
    if (host.isResource) {
      hostResources.push(host);
      hostWorkloads.set(host.id, workloadsForHost);
    }
    serviceCount += services;
    // What Pulse probes from outside (a site, a printer) is not a service on
    // any host here, so each check is a tile in a box of its own. Network
    // gear is the exception: it is how traffic gets in and around, so it
    // sits with the ways in, where an unmonitored gateway is drawn too. A
    // machine check stays a check here as it does everywhere: only a Pulse
    // agent makes a machine.
    if (host.platform === 'checks' && !host.isResource) {
      for (const section of host.sections) {
        for (const item of section.items) {
          if (item.linkedResourceId) checkTargets.set(item.id, item.linkedResourceId);
          if (isNetworkGearKind(item.checkKind)) {
            const list = byCategory.get('access') ?? [];
            const gear = gearTile(item, item.checkKind, plan);
            allTilesById.set(gear.id, gear);
            list.push(gear);
            byCategory.set('access', list);
            continue;
          }
          const checkTile: DiagramTile = {
            id: item.id,
            name: item.name,
            caption: item.address ?? 'check',
            typeLabel: item.typeLabel,
            status: item.status,
            health: item.health,
            ...(item.hasActiveAlert ? { hasActiveAlert: true } : {}),
            ...(item.hasCollectionError ? { hasCollectionError: true } : {}),
            ...(item.attentionReasons?.length ? { attentionReasons: item.attentionReasons } : {}),
            ...(item.attentionPill ? { attentionPill: item.attentionPill } : {}),
            platform: 'checks',
            ...plannedTileNetworks(item.segmentIds, plan),
            address: plan.where(item.address, item.segmentIds),
            ...tileNetworkTelemetry(item),
            ...(item.probeSummary ? { probeSummary: item.probeSummary } : {}),
            ...(item.certWarning ? { certWarning: item.certWarning } : {}),
            navigable: true,
          };
          allTilesById.set(checkTile.id, checkTile);
          checks.push(checkTile);
        }
      }
    }
    for (const pool of host.pools) {
      const entry: PoolEntry = {
        pool,
        owner: host.isResource ? host.name : '',
        hostIds: host.isResource ? [host.id] : (pool.hostIds ?? []),
        ...(host.isResource ? { localHostId: host.id } : {}),
      };
      pools.push(entry);
      if (!host.isResource && host.platform === 'storage' && !pool.backup) {
        standaloneSharedPoolEntries.push(entry);
      }
    }
    if (!host.isResource) continue;
    hostIds.add(host.id);
    const tile: DiagramTile = {
      id: host.id,
      name: host.name,
      caption: services > 0 ? plural(services, 'service', 'services') : host.typeLabel,
      typeLabel: host.typeLabel,
      ...(host.platformBadge ? { platformBadge: host.platformBadge } : {}),
      status: host.status,
      health: host.health,
      ...(host.hasActiveAlert ? { hasActiveAlert: true } : {}),
      ...(host.alertSummary ? { alertSummary: host.alertSummary } : {}),
      ...(host.lastSeenMs ? { lastSeenMs: host.lastSeenMs } : {}),
      ...(host.hasCollectionError ? { hasCollectionError: true } : {}),
      ...(host.attentionReasons?.length ? { attentionReasons: host.attentionReasons } : {}),
      ...(host.attentionPill ? { attentionPill: host.attentionPill } : {}),
      platform: host.platform,
      ...plannedTileNetworks(host.ownSegmentIds, plan),
      ...(host.cpuCores !== undefined ? { cpuCores: host.cpuCores } : {}),
      ...(host.memoryTotalBytes !== undefined ? { memoryTotalBytes: host.memoryTotalBytes } : {}),
      ...(host.versionLabel ? { versionLabel: host.versionLabel } : {}),
      ...(host.temperatureC !== undefined ? { temperatureC: host.temperatureC } : {}),
      ...(host.gpuSummary ? { gpuSummary: host.gpuSummary } : {}),
      ...(host.gpuUtilPercent !== undefined ? { gpuUtilPercent: host.gpuUtilPercent } : {}),
      ...(host.gpuTempC !== undefined ? { gpuTempC: host.gpuTempC } : {}),
      ...(host.diskSummary ? { diskSummary: host.diskSummary } : {}),
      ...(host.diskMaxTempC !== undefined ? { diskMaxTempC: host.diskMaxTempC } : {}),
      ...(host.unhealthyDiskCount !== undefined
        ? { unhealthyDiskCount: host.unhealthyDiskCount }
        : {}),
      ...(host.uptimeSeconds !== undefined ? { uptimeSeconds: host.uptimeSeconds } : {}),
      ...(host.pendingUpdates !== undefined ? { pendingUpdates: host.pendingUpdates } : {}),
      cpu: host.cpu,
      memory: host.memory,
      ...tileNetworkTelemetry(host),
      address: plan.where(host.address, host.ownSegmentIds, Boolean(host.onBridge)),
      navigable: true,
    };
    if (hostClusterName) tile.clusterName = hostClusterName;
    hostTilesById.set(host.id, tile);
    allTilesById.set(tile.id, tile);
    const backupHostRendersFrame =
      host.platform === 'backup' &&
      ((hostWorkloads.get(host.id) ?? []).some(
        ({ category }) => category !== 'access' && category !== 'backup',
      ) ||
        host.pools.some((pool) => !pool.backup));
    (host.platform === 'backup' && !backupHostRendersFrame ? backupServers : hardware).push(tile);
  }

  // A Docker host Pulse found by probing a Proxmox guest is that guest, so the
  // machine is on the map once. By host, its containers are drawn with the
  // guest on the host the guest runs on, and it gets no frame of its own. By
  // role, it gets no hardware tile, and the guest's tile speaks for it.
  const guestOwnerHostId = new Map<string, string>();
  for (const [ownerId, entries] of hostWorkloads) {
    for (const { tile } of entries) guestOwnerHostId.set(tile.id, ownerId);
  }
  const insideGuests = new Map<string, Array<{ guestId: string; inner: MapHost }>>();
  const guestOfDockerHost = new Map<string, string>();
  for (const inner of hostResources) {
    const guestId = inner.insideGuestId;
    const ownerId = guestId ? guestOwnerHostId.get(guestId) : undefined;
    if (!guestId || !ownerId || ownerId === inner.id || !hostTilesById.has(ownerId)) continue;
    guestOfDockerHost.set(inner.id, guestId);
    const list = insideGuests.get(ownerId) ?? [];
    list.push({ guestId, inner });
    insideGuests.set(ownerId, list);
  }

  // A workload without its own reported address belongs with its host for
  // filtering and inspection. Resolve that once, before either layout and the
  // network drawer choose their members. Leave address and segmentId alone.
  for (const [hostId, entries] of hostWorkloads) {
    const hostNetworks = hostTilesById.get(hostId)?.segmentIds;
    const innerGuest = guestOfDockerHost.get(hostId);
    for (const { tile } of entries) {
      if (tile.segmentIds?.length || tile.segmentId) continue;
      const guest = tile.parentGuestId ?? innerGuest;
      const guestNetworks = guest ? allTilesById.get(guest)?.segmentIds : undefined;
      const owner = guest ? guestOwnerHostId.get(guest) : undefined;
      const networks =
        guestNetworks ?? hostNetworks ?? (owner && hostTilesById.get(owner)?.segmentIds);
      if (networks) tile.segmentIds = networks;
    }
  }

  // The guest's tile says what only its container knew: that it is Docker,
  // the ports it publishes, the names it is routed by, and its updates.
  for (const [guestId, container] of absorbed) {
    const tile = allTilesById.get(guestId);
    if (!tile) continue;
    allTilesById.set(container.id, tile);
    tile.memberIds = [guestId, container.id];
    tile.links = [...(tile.links ?? []), `Runs in Docker as ${container.name}`];
    if (!tile.detail && container.detail) tile.detail = container.detail;
    if (container.ingressHosts?.length && !ingressHostsById.has(guestId)) {
      ingressHostsById.set(guestId, container.ingressHosts);
      tile.caption = mapRouteLabel(container.ingressHosts);
      tile.hasConnectionCaption = true;
      tile.links.push(`Ingress: ${container.ingressHosts.join(', ')}`);
    }
    const updates = (tile.pendingUpdates ?? 0) + (container.pendingUpdates ?? 0);
    if (updates > 0) tile.pendingUpdates = updates;
    if (!tile.dockerNetworks?.length && container.dockerNetworks?.length) {
      tile.dockerNetworks = container.dockerNetworks;
    }
    if (!tile.accelerators?.length && container.accelerators?.length) {
      tile.accelerators = container.accelerators;
    }
  }

  // A container that carries other containers' networks is there for them,
  // so it is drawn in the box most of them are in, and they follow it.
  const categoryOf = new Map<string, MapCategoryId>();
  for (const [category, tiles] of byCategory) {
    for (const tile of tiles) categoryOf.set(tile.id, category);
  }
  const providerOf = new Map<string, string>();
  const usersOf = new Map<string, string[]>();
  for (const link of model.connections.links) {
    if (link.kind === 'route' && link.hosts.length > 0) {
      // Make the published hostname searchable before either layout is filtered.
      const target = allTilesById.get(link.toId);
      if (target && allTilesById.has(link.fromId)) {
        target.caption = mapRouteLabel(link.hosts);
        target.hasConnectionCaption = true;
      }
    }
    if (link.kind !== 'network') continue;
    providerOf.set(link.fromId, link.toId);
    if (!categoryOf.has(link.fromId) || !categoryOf.has(link.toId)) continue;
    usersOf.set(link.toId, [...(usersOf.get(link.toId) ?? []), link.fromId]);
  }
  // The ways in and the backups are what a thing is, not what it serves.
  const fixed = (category: MapCategoryId) => category === 'access' || category === 'backup';
  for (const [provider, users] of usersOf) {
    const own = categoryOf.get(provider);
    if (!own || fixed(own)) continue;
    const counts = new Map<MapCategoryId, number>();
    for (const user of users) {
      const category = categoryOf.get(user);
      if (category && !fixed(category)) counts.set(category, (counts.get(category) ?? 0) + 1);
    }
    const most = Math.max(0, ...counts.values());
    if (most === 0 || counts.get(own) === most) continue;
    const to = MAP_CATEGORY_ORDER.find((category) => counts.get(category) === most);
    const from = byCategory.get(own);
    const index = from?.findIndex((tile) => tile.id === provider) ?? -1;
    if (!to || !from || index < 0) continue;
    const [tile] = from.splice(index, 1);
    if (from.length === 0) byCategory.delete(own);
    byCategory.set(to, [...(byCategory.get(to) ?? []), tile]);
    categoryOf.set(provider, to);
  }

  // Both views search the same tile and its network provider. Count a
  // connected container only once, in the same groups as countDiagramResources.
  const match = (tile: DiagramTile, groupLabel: string): 'direct' | 'connected' | null => {
    if (attentionOnly && !isDiagramTileAttention(tile.health)) return null;
    if (activeTrafficOnly && !isDiagramTileActive(tile)) return null;
    const netIds = tileNetworkIds(tile);
    if (networkId && !netIds.includes(networkId)) return null;
    if (!query) return 'direct';
    const netText = netIds
      .map((id) => networkSearchText.get(id) ?? '')
      .filter(Boolean)
      .join(' ');
    const direct = `${groupLabel} ${netText}`;
    if (matchesDiagramTileQuery(tile, query, direct)) return 'direct';
    const providerId = providerOf.get(tile.id);
    const provider = providerId && allTilesById.get(providerId);
    return provider && matchesDiagramTileQuery(tile, query, `${direct} via ${provider.name}`)
      ? 'connected'
      : null;
  };
  let relatedResourceCount = 0;
  const matchedWorkloads = new Set<string>();
  const filterTiles = (tiles: DiagramTile[], groupLabel: string): DiagramTile[] =>
    hasFilter
      ? tiles
          .filter((tile) => {
            const result = match(tile, groupLabel);
            if (result && tile.isWorkload) matchedWorkloads.add(tile.id);
            if (result === 'connected') relatedResourceCount += 1;
            return result !== null;
          })
          .sort(compareDiagramTilesByAttention)
      : tiles;

  const categoryTiles = (category: MapCategoryId): DiagramTile[] =>
    withNetworkRuns([...(byCategory.get(category) ?? [])].sort(byRunningThenName), providerOf);

  const group = (category: MapCategoryId): DiagramGroup | undefined => {
    const label = MAP_CATEGORY_LABEL[category];
    const base = categoryTiles(category);
    const extraOff = category === 'other' ? foldedOffTiles : [];
    if (hasFilter) {
      const matched = filterTiles([...base, ...extraOff], label);
      if (matched.length === 0) return undefined;
      return box(category, label, matched, max);
    }
    const tiles = [...base];
    if (extraOff.length > 0)
      tiles.push(foldTile('other:off', `+${extraOff.length}`, 'switched off'));
    if (tiles.length === 0) return undefined;
    return box(category, label, tiles, max, extraOff);
  };

  const groups: DiagramGroup[] = [];
  for (const category of MAP_CATEGORY_ORDER) {
    if (category === 'access' || category === 'backup') continue;
    const built = group(category);
    if (built) groups.push(built);
  }
  const visibleChecks = filterTiles(checks, 'Checks');
  const checksBox =
    visibleChecks.length > 0 ? box('checks', 'Checks', visibleChecks, max) : undefined;
  if (checksBox) groups.push(checksBox);

  const storagePools = poolTiles(
    pools.filter(({ pool }) => !pool.backup),
    'storage',
    hostName,
  );
  const backupPools = poolTiles(
    pools.filter(({ pool }) => pool.backup),
    'backup',
    hostName,
  );
  const storageTilesAll = storagePools.map(({ tile }) => tile);
  const storageTiles = filterTiles(storageTilesAll, 'Storage');

  const backupTilesAll = [
    ...backupServers,
    ...categoryTiles('backup'),
    ...backupPools.map(({ tile }) => tile),
  ];
  const backupTiles = filterTiles(backupTilesAll, 'Backups');

  const hardwareSorted = hardware
    .filter((tile) => !guestOfDockerHost.has(tile.id))
    .sort((a, b) => collator.compare(a.name, b.name));
  const hardwareTiles = filterTiles(hardwareSorted, 'Hardware');

  const access = group('access');
  // A remote-desktop-only search must not inherit a proxy or VPN from a filtered-out tile.
  const internetRoles = INTERNET_ROLES.filter((role) =>
    access?.allTiles.some((tile) => tile.appRole === role && tile.health !== 'off'),
  );

  // Everything drawn as a tile of its own, by id, so a connection can find
  // both of its ends and say something on each.
  const drawn = new Map<string, DiagramTile>();
  const storageBox =
    storageTiles.length > 0 ? box('storage', 'Storage', storageTiles, max) : undefined;
  const backupBox =
    backupTiles.length > 0 ? box('backups', 'Backups', backupTiles, max) : undefined;
  const hardwareBox =
    hardwareTiles.length > 0 ? box('hardware', 'Hardware', hardwareTiles, max) : undefined;
  const boxes = [access, ...groups, storageBox, backupBox, hardwareBox];
  for (const entry of boxes) {
    if (!entry) continue;
    for (const tile of entry.tiles) if (tile.navigable) drawn.set(tile.id, tile);
  }
  // What is said about a container its guest stands for is said about the guest.
  for (const [containerId, guestId] of standsFor) {
    const tile = drawn.get(guestId);
    if (tile) drawn.set(containerId, tile);
  }
  // By host draws machines and guests a full role group folds away. What is
  // stated about those is still said, and each layout keeps the ends it draws.
  const tileFor = (id: string) => drawn.get(id) ?? allTilesById.get(id);
  const say = (tile: DiagramTile, sentence: string) => {
    tile.links = [...(tile.links ?? []), sentence];
  };

  const linkLabelRank = (label: string | undefined): number => {
    if (!label) return 0;
    if (label === 'runs on') return 1;
    if (label === 'storage') return 2;
    if (label === 'mounts' || label === 'shared mount' || label === 'backups') return 3;
    if (label === 'shared volume' || label.startsWith('vol ')) return 4;
    if (label === 'DNS') return 5;
    if (label === 'gateway') return 6;
    if (label === 'checks') return 7;
    if (label === 'depends on' || label.startsWith('uses ')) return 8;
    if (label.startsWith('talks')) return 9;
    if (label === 'routes') return 10;
    if (label.startsWith('via ')) return 11;
    return 12;
  };
  const links: DiagramLink[] = [];
  const linkByPair = new Map<string, DiagramLink>();
  const tie = (from: string, to: string, label?: string) => {
    const fromId = shownAs(from);
    const toId = shownAs(to);
    if (fromId === toId) return;
    const trimmed = label?.trim() || undefined;
    const key = fromId < toId ? `${fromId}>${toId}` : `${toId}>${fromId}`;
    const existing = linkByPair.get(key);
    if (existing) {
      if (trimmed && linkLabelRank(trimmed) > linkLabelRank(existing.label)) {
        existing.label = trimmed;
      }
      return;
    }
    const entry: DiagramLink = trimmed ? { fromId, toId, label: trimmed } : { fromId, toId };
    linkByPair.set(key, entry);
    links.push(entry);
  };

  // A role group can fold either end while both are visible in By host.
  for (const [hostId, entries] of hostWorkloads) {
    const ownerId = guestOfDockerHost.get(hostId) ?? hostId;
    for (const { tile } of entries) tie(ownerId, tile.id, 'runs on');
  }
  const drawnPools = (list: PoolTile[]) => list.filter(({ tile }) => drawn.has(tile.id));
  for (const { tile, hostIds } of drawnPools(storagePools)) {
    for (const hostId of hostIds) tie(hostId, tile.id, 'storage');
  }
  for (const { tile, hostIds } of drawnPools(backupPools)) {
    for (const hostId of hostIds) tie(hostId, tile.id, 'backups');
  }
  // Backup storage on a host that runs things is where that host writes
  // its backups. A backup server's own datastores are where others write,
  // which the server cannot say.
  const backupsOf = new Map<string, string[]>();
  for (const { tile, hostIds } of drawnPools(backupPools)) {
    const writers = [...hostIds].filter((id) => {
      const host = drawn.get(id);
      return host !== undefined && host.platform !== 'backup';
    });
    if (writers.length === 0) continue;
    say(tile, `Backup storage of ${nameList(writers.map((id) => drawn.get(id)?.name ?? ''))}`);
    for (const id of writers) backupsOf.set(id, [...(backupsOf.get(id) ?? []), tile.name]);
  }
  for (const [hostId, targets] of backupsOf) {
    const tile = drawn.get(hostId);
    if (tile) say(tile, `Backs up to ${nameList(targets)}`);
  }

  // Where a guest keeps its data: a disk the platform reports on a pool, or
  // a filesystem it mounts that is the same size and as full as one drawn.
  const usedBy = new Map<string, string[]>();
  const uses = (guest: DiagramTile, pool: DiagramTile, sentence: string, label: string) => {
    say(guest, sentence);
    tie(guest.id, pool.id, label);
    usedBy.set(pool.id, [...(usedBy.get(pool.id) ?? []), guest.name]);
  };
  // A backup target's consumers are the guests it holds backups of, which
  // is not where they keep their data, so only storage pools count here.
  const placedOn = new Set<string>();
  for (const { tile: pool, pools: members } of drawnPools(storagePools)) {
    const consumers = new Set(members.flatMap((member) => member.consumerIds ?? []));
    for (const id of consumers) {
      const guest = drawn.get(id);
      if (!guest || placedOn.has(`${id}>${pool.id}`)) continue;
      placedOn.add(`${id}>${pool.id}`);
      uses(guest, pool, `Data on ${pool.name}`, 'storage');
    }
  }
  // Backup targets (e.g. PBS datastores) name the guests they hold backups of,
  // linked as backups rather than live storage data.
  for (const { tile: pool, pools: members } of drawnPools(backupPools)) {
    const consumers = new Set(members.flatMap((member) => member.consumerIds ?? []));
    const backedUpNames: string[] = [];
    for (const id of consumers) {
      const guest = drawn.get(id);
      if (!guest) continue;
      say(guest, `Backed up to ${pool.name}`);
      tie(guest.id, pool.id, 'backups');
      backedUpNames.push(guest.name);
    }
    if (backedUpNames.length > 0) {
      say(pool, `Holds backups of ${nameList(backedUpNames)}`);
    }
  }
  // Each mount is matched on its own: two folders from two pools are two
  // joins, and a mount no pool holds is left for the next step.
  const unplaced: Array<[DiagramTile, MapMount[]]> = [];
  for (const [id, mounts] of mountsOf) {
    const guest = drawn.get(id);
    if (!guest) continue;
    const loose: MapMount[] = [];
    for (const mount of mounts) {
      const holder = poolHolding([mount], drawnPools(storagePools));
      if (!holder) {
        loose.push(mount);
        continue;
      }
      if (placedOn.has(`${id}>${holder.tile.id}`)) continue;
      placedOn.add(`${id}>${holder.tile.id}`);
      uses(guest, holder.tile, `Mounts ${holder.tile.name}`, 'mounts');
    }
    if (loose.length > 0) unplaced.push([guest, loose]);
  }
  for (const [poolId, names] of usedBy) {
    const pool = drawn.get(poolId);
    if (pool) say(pool, `Used by ${nameList(names)}`);
  }
  // Guests that mount one filesystem nothing drawn holds say so to each
  // other: the map cannot name where it is, only that they share it. A few
  // are joined pair by pair; past that every guest would ring every other.
  const sharing: Array<Array<[DiagramTile, MapMount[]]>> = [];
  for (const entry of unplaced) {
    const [, mounts] = entry;
    const set = sharing.find((members) =>
      members.some(([, theirs]) =>
        mounts.some((mount) => theirs.some((their) => isSameFilesystem(mount, their))),
      ),
    );
    if (set) set.push(entry);
    else sharing.push([entry]);
  }
  for (const members of sharing) {
    if (members.length < 2) continue;
    for (const [guest] of members) {
      const others = members.filter(([other]) => other.id !== guest.id).map(([other]) => other);
      say(guest, `Shares a filesystem with ${nameList(others.map((other) => other.name))}`);
      if (members.length > SHARED_MOUNT_MAX_JOINED) continue;
      for (const other of others) if (guest.id < other.id) tie(guest.id, other.id, 'mounts');
    }
  }
  // A backup target that is the same size and as full as a drawn pool is
  // kept on it: a backup server's datastore on a disk Pulse watches.
  const keptOn = new Map<string, string[]>();
  for (const { tile, pools: members } of drawnPools(backupPools)) {
    const bytes = members.map(poolBytes).filter((value): value is MapMount => Boolean(value));
    const holder = bytes.length > 0 ? poolHolding(bytes, drawnPools(storagePools)) : undefined;
    if (!holder) continue;
    say(tile, `Stored on ${holder.tile.name}`);
    tie(tile.id, holder.tile.id, 'backups');
    keptOn.set(holder.tile.id, [...(keptOn.get(holder.tile.id) ?? []), tile.name]);
  }
  for (const [poolId, names] of keptOn) {
    const pool = drawn.get(poolId);
    if (pool) say(pool, `Holds ${nameList(names)}`);
  }
  const poolTileByMemberId = new Map<string, DiagramTile>();
  for (const { tile, pools: members } of drawnPools(storagePools)) {
    poolTileByMemberId.set(tile.id, tile);
    for (const member of members) poolTileByMemberId.set(member.id, tile);
  }
  type ClientLists = Map<string, Map<string, string>>;
  const carried: ClientLists = new Map();
  const routedBy: ClientLists = new Map();
  const recordClient = (lists: ClientLists, owner: DiagramTile, client: DiagramTile) => {
    const clients = lists.get(owner.id) ?? new Map<string, string>();
    clients.set(client.id, client.name);
    lists.set(owner.id, clients);
  };
  const peerLabelFor = (detail: string | undefined): { arc: string; verb: string; rev: string } => {
    if (!detail || detail === 'communicates_with') {
      return { arc: 'talks to', verb: 'Talks to', rev: 'Receives traffic from' };
    }
    if (detail.startsWith(':')) {
      return {
        arc: `talks ${detail}`,
        verb: `Talks (${detail}) to`,
        rev: `Receives (${detail}) from`,
      };
    }
    switch (detail) {
      case 'depends_on':
        return { arc: 'depends on', verb: 'Depends on', rev: 'Used by' };
      case 'stores_on':
        return { arc: 'storage', verb: 'Data on', rev: 'Used by' };
      case 'protected_by':
        return { arc: 'backups', verb: 'Protected by', rev: 'Protects' };
      case 'mounted_to':
        return { arc: 'mounts', verb: 'Mounted to', rev: 'Mounts' };
      case 'exposed_by':
        return { arc: 'routes', verb: 'Exposed by', rev: 'Exposes' };
      default:
        return { arc: detail.replace(/_/g, ' '), verb: 'Connected to', rev: 'Connected to' };
    }
  };
  for (const link of model.connections.links) {
    if (link.kind === 'storage') {
      const from = drawn.get(link.fromId);
      const to = drawn.get(link.toId) ?? poolTileByMemberId.get(link.toId);
      if (!from || !to) continue;
      if (placedOn.has(`${from.id}>${to.id}`)) continue;
      placedOn.add(`${from.id}>${to.id}`);
      uses(from, to, `Data on ${to.name}`, 'storage');
      continue;
    }
    const from = tileFor(link.fromId);
    const to = tileFor(link.toId);
    if (!from || !to) continue;
    if (link.kind === 'network') {
      say(from, `Uses the network of ${to.name}`);
      recordClient(carried, to, from);
      tie(link.fromId, link.toId, `via ${to.name}`);
    } else if (link.kind === 'route') {
      say(
        to,
        link.hosts.length > 0
          ? `Routed by ${from.name} at ${link.hosts.join(', ')}`
          : `Routed by ${from.name}`,
      );
      recordClient(routedBy, from, to);
      tie(link.fromId, link.toId, link.hosts.length > 0 ? mapRouteLabel(link.hosts) : 'routes');
    } else if (link.kind === 'volume') {
      const volPhrase = link.detail ? `volume ${link.detail}` : 'a shared volume';
      say(from, `Shares ${volPhrase} with ${to.name}`);
      say(to, `Shares ${volPhrase} with ${from.name}`);
      tie(link.fromId, link.toId, link.detail ? `vol ${link.detail}` : 'shared volume');
    } else if (link.kind === 'mount') {
      say(from, `Shares host mount with ${to.name}`);
      say(to, `Shares host mount with ${from.name}`);
      tie(link.fromId, link.toId, 'shared mount');
    } else if (link.kind === 'stack') {
      say(from, `Uses ${to.name}`);
      say(to, `Used by ${from.name}`);
      tie(link.fromId, link.toId, `uses ${to.name}`);
    } else if (link.kind === 'peer') {
      const labels = peerLabelFor(link.detail);
      say(from, `${labels.verb} ${to.name}`);
      say(to, `${labels.rev} ${from.name}`);
      tie(link.fromId, link.toId, labels.arc);
    }
  }
  // Lead with the affected services. Use the projected names so redaction
  // applies to the list just as it does to the tiles themselves.
  const describeClients = (lists: ClientLists, action: string) => {
    for (const [id, names] of lists) {
      const tile = tileFor(id);
      if (!tile) continue;
      const clients = Array.from(names, ([id, name]) => ({
        id: model.namesHidden ? null : id,
        name,
      })).sort((a, b) => collator.compare(a.name, b.name));
      const label = `${action} ${plural(clients.length, 'container', 'containers')}`;
      tile.links = [{ label, clients }, ...(tile.links ?? [])];
    }
  };
  describeClients(carried, 'Network for');
  describeClients(routedBy, 'Routes traffic to');

  for (const [checkId, targetId] of checkTargets) {
    if (checkId === targetId) continue;
    const check = tileFor(checkId);
    const target = tileFor(targetId);
    if (!check || !target) continue;
    tie(check.id, target.id, 'checks');
    say(check, `Checks ${target.name}`);
    say(
      target,
      check.latencyMs !== undefined
        ? `Checked by ${check.name} · ${formatMapLatency(check.latencyMs)}`
        : `Checked by ${check.name}`,
    );
  }

  const machineNames = (ids: string[]): string[] =>
    ids.map((id) => drawn.get(id)?.name).filter((name): name is string => Boolean(name));
  const gateways: DiagramTile[] = [];
  const gatewayTiles = new Map<number, DiagramTile>();
  const gatewayLinks = new Map<string, Array<{ machineId: string; label: string }>>();
  model.connections.gateways.forEach((gateway, index) => {
    const names = machineNames(gateway.machineIds);
    // A gateway only machines that are not drawn point at says nothing here.
    if (names.length === 0) return;
    const owner = gateway.resourceId ? drawn.get(gateway.resourceId) : undefined;
    if (owner) {
      say(owner, `Default gateway of ${nameList(names)}`);
      for (const machineId of gateway.machineIds) {
        if (machineId !== owner.id) tie(owner.id, machineId, 'gateway');
      }
      return;
    }
    const tile: DiagramTile = {
      id: `gateway:${index}`,
      name: gateway.address || 'Gateway',
      caption: 'default gateway',
      typeLabel: 'Default gateway, not monitored',
      status: '',
      health: 'unknown',
      platform: 'gateway',
      links: [`Used by ${nameList(names)}`],
      navigable: false,
      // With names hidden the address is gone, and so is the link that
      // would carry it.
      ...(gateway.address ? { checkAddress: gateway.address } : {}),
    };
    gateways.push(tile);
    gatewayTiles.set(index, tile);
    gatewayLinks.set(
      tile.id,
      gateway.machineIds.map((machineId) => ({ machineId, label: 'gateway' })),
    );
  });
  // A resolver is only said where it is already on the map: a monitored
  // thing, or a gateway with the same address. An address nothing else
  // names would be one more box of nothing.
  for (const resolver of model.connections.resolvers) {
    const owner =
      (resolver.resourceId ? drawn.get(resolver.resourceId) : undefined) ??
      (resolver.gateway === undefined ? undefined : gatewayTiles.get(resolver.gateway));
    const machineIds = resolver.machineIds.filter((id) => id !== resolver.resourceId);
    const names = machineNames(machineIds);
    if (owner && names.length > 0) {
      say(owner, `Resolves names for ${nameList(names)}`);
      if (resolver.resourceId && drawn.has(owner.id)) {
        for (const machineId of machineIds) {
          if (machineId !== owner.id) tie(owner.id, machineId, 'DNS');
        }
      } else if (resolver.gateway !== undefined) {
        const existing = gatewayLinks.get(owner.id) ?? [];
        gatewayLinks.set(owner.id, [
          ...existing,
          ...machineIds.map((machineId) => ({ machineId, label: 'DNS' })),
        ]);
      }
    }
  }

  const visibleGateways = (
    hasFilter ? gateways.filter((tile) => match(tile, 'Gateway')) : gateways
  ).slice(0, DIAGRAM_MAX_GATEWAYS);
  for (const gatewayTile of visibleGateways) {
    drawn.set(gatewayTile.id, gatewayTile);
    for (const { machineId, label } of gatewayLinks.get(gatewayTile.id) ?? []) {
      tie(gatewayTile.id, machineId, label);
    }
  }

  // Aggregate live network throughput across the estate without double-counting
  // hosts alongside their reporting workloads: for each host, contribute the
  // sum of its reporting children when any report traffic, otherwise the host's
  // own rate. Include any standalone reporting workloads not counted under a host.
  const allNavigable = new Map<string, DiagramTile>();
  for (const entry of boxes) {
    if (!entry) continue;
    for (const tile of entry.allTiles) {
      if (tile.navigable && !allNavigable.has(tile.id)) allNavigable.set(tile.id, tile);
    }
  }
  const countedTrafficIds = new Set<string>();
  // Avoid double-counting non-absorbed containers inside a probed Proxmox LXC
  // Docker host when the enclosing Proxmox LXC is already counted under its node.
  for (const [innerDockerHostId, guestId] of guestOfDockerHost) {
    const guestTile = allNavigable.get(guestId);
    if (guestTile && guestTile.netTotalBytes !== undefined && guestTile.netTotalBytes > 0) {
      for (const { tile } of hostWorkloads.get(innerDockerHostId) ?? []) {
        countedTrafficIds.add(tile.id);
      }
    }
  }
  let estateTrafficSum = 0;
  for (const hostId of hostIds) {
    const hostTile = allNavigable.get(hostId);
    if (!hostTile) continue;
    countedTrafficIds.add(hostId);
    let childrenReporting = 0;
    let childrenSum = 0;
    for (const { tile } of hostWorkloads.get(hostId) ?? []) {
      const child = allNavigable.get(tile.id);
      if (!child || countedTrafficIds.has(tile.id)) continue;
      countedTrafficIds.add(tile.id);
      if (child.netTotalBytes !== undefined && child.netTotalBytes > 0) {
        childrenReporting += 1;
        childrenSum += child.netTotalBytes;
      }
    }
    if (childrenReporting > 0) {
      estateTrafficSum += childrenSum;
    } else if (hostTile.netTotalBytes !== undefined && hostTile.netTotalBytes > 0) {
      estateTrafficSum += hostTile.netTotalBytes;
    }
  }
  for (const [id, tile] of allNavigable) {
    if (countedTrafficIds.has(id)) continue;
    if (tile.netTotalBytes !== undefined && tile.netTotalBytes > 0) {
      estateTrafficSum += tile.netTotalBytes;
    }
  }

  const routeInfoByTarget = new Map<string, { hosts: Set<string>; proxyNames: Set<string> }>();
  for (const link of model.connections.links) {
    if (link.kind !== 'route') continue;
    const targetId = shownAs(link.toId);
    const entry = routeInfoByTarget.get(targetId) ?? {
      hosts: new Set<string>(),
      proxyNames: new Set<string>(),
    };
    for (const host of link.hosts) {
      const normalized = host.trim().toLowerCase();
      if (normalized) entry.hosts.add(normalized);
    }
    const proxyTile = allTilesById.get(link.fromId);
    if (proxyTile?.name) entry.proxyNames.add(proxyTile.name);
    routeInfoByTarget.set(targetId, entry);
  }
  for (const targetId of routeInfoByTarget.keys()) {
    const tile = allTilesById.get(targetId);
    if (tile) tile.isRouted = true;
  }
  for (const [tileId, hosts] of ingressHostsById) {
    if (hosts.length === 0) continue;
    const tile = allTilesById.get(tileId);
    if (tile) tile.isRouted = true;
  }

  // The role view describes everything on the machine. A host drawer counts
  // its own rows, excluding Ways in and Backups and including nested guests.
  // Give each view the breakdown of the same workloads as its header.
  const describeWorkloads = (owner: DiagramTile, workloads: readonly DiagramTile[]) => {
    if (!workloads.length) return;
    const kinds = new Map<MapCategoryId, number>();
    for (const tile of workloads) {
      // Uncatalogued switched-off tiles have no individual role box.
      const kind = categoryOf.get(tile.id) ?? 'other';
      kinds.set(kind, (kinds.get(kind) ?? 0) + 1);
    }
    const summary = [...kinds]
      .sort(
        ([a, countA], [b, countB]) =>
          countB - countA || MAP_CATEGORY_ORDER.indexOf(a) - MAP_CATEGORY_ORDER.indexOf(b),
      )
      .map(([category, count]) => `${MAP_CATEGORY_LABEL[category]} ${count.toLocaleString()}`)
      .join(' · ');
    owner.runsSummary = summary;
    owner.links = [summary, ...(owner.links ?? [])];
  };

  const hostFrames: DiagramHostFrame[] = [];
  for (const host of hostResources) {
    const hostTile = hostTilesById.get(host.id);
    if (!hostTile || guestOfDockerHost.has(host.id)) continue;
    const clusterMeta = hostClusterById.get(host.id);
    const clusterName = clusterMeta?.name;
    const rawWorkloads = (hostWorkloads.get(host.id) ?? []).filter(
      ({ category }) => category !== 'access' && category !== 'backup',
    );
    // Tile id to the guest it is drawn with: the guest itself and what runs in it.
    const guestOf = new Map<string, string>();
    for (const { tile } of rawWorkloads) {
      if (tile.parentGuestId) {
        guestOf.set(tile.parentGuestId, tile.parentGuestId);
        guestOf.set(tile.id, tile.parentGuestId);
      }
    }
    for (const { guestId, inner } of insideGuests.get(host.id) ?? []) {
      guestOf.set(guestId, guestId);
      for (const entry of hostWorkloads.get(inner.id) ?? []) {
        if (entry.category === 'access' || entry.category === 'backup') continue;
        rawWorkloads.push(entry);
        guestOf.set(entry.tile.id, guestId);
      }
    }
    const rawPools = host.pools
      .filter((pool) => !pool.backup)
      .map((pool) => localPoolTile(pool, host, drawn, allTilesById));
    // Backup servers (e.g. PBS) with no workloads or local non-backup pools already
    // render in the Backups band; skip drawing a redundant empty Layer 3 frame.
    if (host.platform === 'backup' && rawWorkloads.length === 0 && rawPools.length === 0) {
      continue;
    }

    let visibleWorkloads: DiagramTile[];
    let visiblePools: DiagramTile[];
    if (hasFilter) {
      const hostContext = clusterName ? `${clusterName} Hardware` : 'Hardware';
      const hostMatches = match(hostTile, hostContext);
      visibleWorkloads = rawWorkloads
        .filter(({ tile }) => matchedWorkloads.has(tile.id))
        .map(({ tile }) => tile);
      visiblePools = rawPools.filter((poolTile) =>
        match(poolTile, `${host.name} ${clusterName ?? ''} Storage`),
      );
      if (!hostMatches && visibleWorkloads.length === 0 && visiblePools.length === 0) continue;
    } else {
      visibleWorkloads = rawWorkloads.map(({ tile }) => tile);
      visiblePools = rawPools;
    }

    const frameAllTiles = [...visibleWorkloads].sort(compareDiagramTilesByAttention);
    // What runs inside a guest does not use up the host's room for guests.
    const insideCount = frameAllTiles.filter(
      (tile) => (guestOf.get(tile.id) ?? tile.id) !== tile.id,
    ).length;
    const displayed = frameAllTiles.slice(0, max + insideCount);
    const overflowCount = Math.max(0, frameAllTiles.length - displayed.length);

    const byGuest = new Map<string, DiagramTile[]>();
    for (const tile of displayed) {
      const guestId = guestOf.get(tile.id);
      if (!guestId) continue;
      const list = byGuest.get(guestId) ?? [];
      list.push(tile);
      byGuest.set(guestId, list);
    }
    const byProject = new Map<string, DiagramTile[]>();
    for (const tile of displayed) {
      if (!tile.composeProject || guestOf.has(tile.id)) continue;
      const list = byProject.get(tile.composeProject) ?? [];
      list.push(tile);
      byProject.set(tile.composeProject, list);
    }
    const stacks: DiagramHostStack[] = [];
    const stackedIds = new Set<string>();
    for (const [project, members] of byProject) {
      if (members.length < 2) continue;
      for (const member of members) stackedIds.add(member.id);
      stacks.push({
        key: `${host.id}:stack:${project}`,
        label: project,
        tiles: [...members].sort(compareDiagramTilesByAttention),
      });
    }
    for (const [guestId, members] of byGuest) {
      const guestTile = members.find((member) => member.id === guestId);
      // A guest drawn without its containers, or a container whose guest a
      // filter hides, stays a plain tile.
      if (!guestTile || members.length < 2) continue;
      for (const member of members) stackedIds.add(member.id);
      stacks.push({
        key: `${host.id}:guest:${guestId}`,
        label: guestTile.name,
        guestId,
        tiles: [
          guestTile,
          ...members.filter((member) => member.id !== guestId).sort(compareDiagramTilesByAttention),
        ],
      });
    }
    stacks.sort((a, b) => collator.compare(a.label, b.label));
    const looseTiles = displayed
      .filter((tile) => !stackedIds.has(tile.id))
      .sort(compareDiagramTilesByAttention);

    let childTrafficSum = 0;
    for (const { tile } of hostWorkloads.get(host.id) ?? []) {
      if (tile.netTotalBytes !== undefined && tile.netTotalBytes > 0) {
        childTrafficSum += tile.netTotalBytes;
      }
    }
    const frameTrafficBytes = Math.max(hostTile.netTotalBytes ?? 0, childTrafficSum);
    const trafficTier = resolveMapTrafficTier(
      frameTrafficBytes > 0 ? frameTrafficBytes : undefined,
    );

    const frameHost = { ...hostTile };
    describeWorkloads(frameHost, frameAllTiles);
    hostFrames.push({
      id: host.id,
      host: frameHost,
      ...(clusterMeta
        ? {
            clusterId: clusterMeta.id,
            clusterName: clusterMeta.name,
            clusterTypeLabel: clusterMeta.typeLabel,
          }
        : {}),
      stacks,
      looseTiles,
      pools: visiblePools,
      allTiles: frameAllTiles,
      ...(rawWorkloads.length > frameAllTiles.length
        ? { unfilteredWorkloadCount: rawWorkloads.length }
        : {}),
      attentionCount: frameAllTiles.filter((tile) => isDiagramTileAttention(tile.health)).length,
      // What runs inside a guest is not another guest of the host.
      totalCount: frameAllTiles.filter((tile) => (guestOf.get(tile.id) ?? tile.id) === tile.id)
        .length,
      overflowCount,
      ...(trafficTier !== undefined ? { trafficTier } : {}),
      ...(hostTile.linkSpeedMbps !== undefined ? { linkSpeedMbps: hostTile.linkSpeedMbps } : {}),
    });
  }

  for (const [hostId, entries] of hostWorkloads) {
    const owner = drawn.get(guestOfDockerHost.get(hostId) ?? hostId);
    if (owner)
      describeWorkloads(
        owner,
        entries.map(({ tile }) => tile),
      );
  }

  const buildSharedPoolTiles = (entries: PoolEntry[]): DiagramTile[] =>
    poolTiles(entries, 'storage', hostName).map(({ tile, pools: members }) => {
      const drawnTile = drawn.get(tile.id);
      if (drawnTile?.links?.length) {
        return { ...tile, links: [...drawnTile.links] };
      }
      const consumerNames = [
        ...new Set(
          members.flatMap((member) =>
            (member.consumerIds ?? [])
              .map((id) => allTilesById.get(id)?.name)
              .filter((name): name is string => Boolean(name)),
          ),
        ),
      ];
      return consumerNames.length > 0
        ? { ...tile, links: [`Used by ${nameList(consumerNames)}`] }
        : tile;
    });

  const visibleFramesByCluster = new Map<string, DiagramHostFrame[]>();
  for (const frame of hostFrames) {
    if (!frame.clusterId) continue;
    const list = visibleFramesByCluster.get(frame.clusterId) ?? [];
    list.push(frame);
    visibleFramesByCluster.set(frame.clusterId, list);
  }

  const sharedPoolEntriesForBand: PoolEntry[] = [...standaloneSharedPoolEntries];
  for (const meta of clusterMetaById.values()) {
    const clusterFrames = visibleFramesByCluster.get(meta.id) ?? [];
    if (meta.poolEntries.length > 0 && clusterFrames.length > 0) {
      const rawClusterPools = buildSharedPoolTiles(meta.poolEntries);
      const visibleClusterPools = hasFilter
        ? rawClusterPools.filter((poolTile) => match(poolTile, `${meta.name} Storage`))
        : rawClusterPools;
      if (visibleClusterPools.length > 0) {
        for (const frame of clusterFrames) {
          frame.clusterPools = visibleClusterPools;
        }
      }
    }
    if (clusterFrames.length < 2) {
      sharedPoolEntriesForBand.push(...meta.poolEntries);
    }
  }

  const sharedStorageTilesAll = buildSharedPoolTiles(sharedPoolEntriesForBand);
  const sharedStorageTiles = filterTiles(sharedStorageTilesAll, 'Storage');
  const sharedStorageBox =
    sharedStorageTiles.length > 0
      ? box('shared-storage', 'Shared storage', sharedStorageTiles, max)
      : undefined;

  const seenExposed = new Set<string>();
  const exposed: DiagramExposedEntry[] = [];
  for (const entry of [access, ...groups, backupBox]) {
    if (!entry) continue;
    for (const tile of entry.allTiles) {
      if (!tile.navigable || seenExposed.has(tile.id)) continue;
      const routeInfo = routeInfoByTarget.get(tile.id);
      const ingress = ingressHostsById.get(tile.id);
      const ports = tile.detail;
      if (!routeInfo && !ingress?.length && !ports) continue;
      const hostSet = new Set<string>();
      for (const host of routeInfo?.hosts ?? []) hostSet.add(host);
      for (const host of ingress ?? []) {
        const normalized = host.trim().toLowerCase();
        if (normalized) hostSet.add(normalized);
      }
      const hostnames = [...hostSet].sort(collator.compare);
      const proxyName =
        routeInfo && routeInfo.proxyNames.size > 0
          ? [...routeInfo.proxyNames].sort(collator.compare).join(', ')
          : undefined;
      seenExposed.add(tile.id);
      exposed.push({
        tile,
        groupLabel: entry.label,
        hostnames,
        ...(ports ? { ports } : {}),
        ...(proxyName ? { proxyName } : {}),
      });
    }
  }
  exposed.sort(
    (a, b) =>
      Number(b.hostnames.length > 0 || Boolean(b.proxyName)) -
        Number(a.hostnames.length > 0 || Boolean(a.proxyName)) ||
      collator.compare(a.tile.name, b.tile.name),
  );

  // A "via" caption describes a connection, not a direct search hit. Apply
  // it after filtering both views so the same query has the same meaning.
  for (const [id, providerId] of providerOf) {
    const client = tileFor(id);
    const provider = tileFor(providerId);
    if (!client || !provider) continue;
    client.caption = `via ${provider.name}`;
    client.hasConnectionCaption = true;
  }

  const roleLinks = links.filter(({ fromId, toId }) => drawn.has(fromId) && drawn.has(toId));
  const hasLinkSpeeds =
    hostFrames.some((frame) => frame.linkSpeedMbps !== undefined && frame.linkSpeedMbps > 0) ||
    (hardwareBox?.tiles ?? []).some(
      (tile) => tile.linkSpeedMbps !== undefined && tile.linkSpeedMbps > 0,
    ) ||
    plan.networks.some(
      (network) => network.linkSpeedMbps !== undefined && network.linkSpeedMbps > 0,
    );

  return {
    ...(internetRoles.length > 0 ? { internet: { label: internetRoles.join(' · ') } } : {}),
    gateways: visibleGateways,
    ...(access ? { access } : {}),
    links: roleLinks,
    ...(roleLinks.length < links.length ? { hostLinks: links } : {}),
    networks: plan.networks,
    groups,
    hostFrames,
    ...(sharedStorageBox ? { sharedStorage: sharedStorageBox } : {}),
    ...(checksBox ? { checks: checksBox } : {}),
    exposed,
    ...(storageBox ? { storage: storageBox } : {}),
    ...(backupBox ? { backups: backupBox } : {}),
    ...(hardwareBox ? { hardware: hardwareBox } : {}),
    serviceCount,
    ...(relatedResourceCount ? { relatedResourceCount } : {}),
    ...(estateTrafficSum > 0 ? { estateTrafficBytes: estateTrafficSum } : {}),
    ...(hasLinkSpeeds ? { hasLinkSpeeds: true } : {}),
  };
}
