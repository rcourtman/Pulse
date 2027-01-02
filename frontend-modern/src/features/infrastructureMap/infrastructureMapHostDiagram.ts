import {
  estimateTextWidth,
  formatAbsoluteTime,
  formatBytes,
  formatCompactSpeed,
} from '@/utils/format';
import { formatTemperature } from '@/utils/temperature';
import {
  drawPosterFooter,
  drawPosterHeader,
  fitMapName,
  fitMapText,
  mapHitMeta,
  mapTileLetters,
  tagMapNodesSince,
  type MapCursor,
  type MapGlyphKey,
  type MapHit,
  type MapInspectTarget,
  type MapLayoutOptions,
  type MapNetworkTone,
  type MapScene,
  type MapTone,
  type SceneNode,
} from './infrastructureMapLayout';
import {
  MAP_LINK_SATURATED_PERCENT,
  type MapHealth,
  type MapTrafficTier,
  memoryPressureOf,
} from './infrastructureMapModel';
import {
  DIAGRAM_MAX_NETWORKS,
  formatMapLatency,
  formatMapLinkSpeed,
  hostWorkloadLabel,
  type DiagramGroup,
  type DiagramHostFrame,
  type DiagramHostStack,
  type DiagramNetwork,
  type DiagramTile,
  type ServiceDiagram,
} from './infrastructureMapServices';

/**
 * Architectural host-framed layout for the Infrastructure Map.
 *
 * Reads top to bottom in four layers:
 *   1. Internet, ways in, and default gateways
 *   2. Named networks strip with link speeds and live throughput
 *   3. Architectural host frames containing Compose stacks, horizontal service
 *      cards (or compact icon tiles), and inline storage pool usage bars
 *   4. Bottom shared row for shared storage, backups, and standalone checks
 *
 * Every drawn mark uses Pulse's semantic theme tokens so the same scene renders
 * cleanly on the interactive page and in static SVG/PNG exports.
 */

const CARD_RADIUS = 8;
const INNER_RADIUS = 6;
const HOST_HEADER_H_NAMES = 52;
const HOST_HEADER_H_MARKS = 40;
const CLUSTER_HEADER_H = 24;
const CLUSTER_PAD = 10;
const CLUSTER_RADIUS = 10;
const CLUSTER_GAP = 12;
const CLUSTER_WRAP_GAP = 22;
const CATEGORY_SUBHEADER_H = 16;
const CATEGORY_GROUP_GAP = 8;
const GROUP_HEADER_H = 26;
const ROW_H = 44;
const ROW_GAP = 6;
const COL_GAP = 8;
const CARD_PAD = 10;
const STACK_HEADER_H = 22;
/** Columns of named tiles in a full host. */
const HOST_NAMED_COLUMNS = 3;
/**
 * A very full host may take one more column, where that makes the hosts
 * shorter on the page: a host that holds its guests and what they run is
 * otherwise the one tall card the whole map is scaled to.
 */
const HOST_WIDE_COLUMNS = 4;
const HOST_WIDE_MIN_TILES = 22;
/**
 * With names written out, a guest's box needs no title: the guest's own tile
 * heads it, and a title would say the name a third time.
 */
const namedStackHeaderH = (stack: DiagramHostStack): number =>
  stack.guestId ? STACK_PAD_BOTTOM : STACK_HEADER_H;
const STACK_PAD_X = 6;
const STACK_PAD_BOTTOM = 6;
const STACK_GAP = 8;
const POOL_BAR_H = 30;
const POOL_GAP = 6;
const DISK_STRIP_H = 22;
const OVERFLOW_BAR_H = 26;
const HOST_METER_BAR_W = 24;
const HOST_METER_INNER_GAP = 4;
const HOST_METER_PAIR_GAP = 8;
const HOST_ONE_COL_MAX_W = 360;

const COMPACT_SIZE = 40;
const COMPACT_ICON = 29;
const COMPACT_GAP = 4;

const GROUP_GAP = 16;
const LAYER_GAP = 44;
// A wrapped row's branch sits clear of the row above it, so it reads as a
// line feeding the row below and never as the upper row's bottom edge.
const FRAME_ROW_GAP = 60;
const BUS_DROP = 32;
const LOWER_ROW_GAP = 32;
const CHECK_NAMES_LIMIT = 8;
const GUTTER = 16;
const PILL_HEIGHT = 24;
const MIN_WIDTH = 300;

/**
 * Structure lines (the bus, a trunk, a collector) are thin and carry no live
 * flow. Flow shows on the drop into each host, which is the only place it says
 * something about one machine.
 */
const TRUNK_TONE: MapTone = 'accent';
// Short host cards stack into a column beside a tall one instead of each
// taking a full-height slot on the row. The rail down the column's left edge
// feeds every card in it.
const COLUMN_GAP = 10;
const COLUMN_RAIL_W = 18;

const NETWORK_TONES: readonly MapNetworkTone[] = ['net0', 'net1', 'net2', 'net3', 'net4', 'net5'];

const TRAFFIC_TIER_RANK: Record<MapTrafficTier, number> = {
  low: 1,
  medium: 2,
  high: 3,
};

const SPIKE_ABSOLUTE_BYTES = 2 * 1024 * 1024;
const SPIKE_RELATIVE_MIN_BYTES = 512 * 1024;
const SPIKE_DISK_ABSOLUTE_BYTES = 2 * 1024 * 1024;
const SPIKE_DISK_RELATIVE_MIN_BYTES = 1024 * 1024;
/**
 * How many tiles the map marks as spiking at once. A spike says which tiles
 * stand out, and on a busy estate nearly every active tile is over the line:
 * a thousand-resource estate marked 858 of its 966 active tiles. That many
 * marks point at nothing, and each one is two animations repainted on every
 * frame, which left the page too busy to answer a click. Past this many,
 * only the busiest are marked.
 */
export const MAP_MAX_SPIKING_TILES = 12;
const POOL_LOG_MIN = Math.log10(10 * 1024 ** 3); // 10 GiB
const POOL_LOG_MAX = Math.log10(100 * 1024 ** 4); // 100 TiB

/** Returns an elevated load tone only when CPU, memory, or temperature crosses warning/critical thresholds. */
export const elevatedLoadTone = (
  cpu?: number,
  memory?: number,
  temperatureC?: number,
): 'critical' | 'attention' | undefined => {
  const peakPct = Math.max(
    typeof cpu === 'number' && Number.isFinite(cpu) ? cpu : 0,
    typeof memory === 'number' && Number.isFinite(memory) ? memory : 0,
  );
  const temp = typeof temperatureC === 'number' && Number.isFinite(temperatureC) ? temperatureC : 0;
  if (peakPct >= 90 || temp >= 85) return 'critical';
  if (peakPct >= 75 || temp >= 75) return 'attention';
  return undefined;
};

/** Log-scales a storage pool's progress track width cleanly by total capacity within [minTrackW, maxTrackW]. */
export const proportionalStorageTrackWidth = (
  totalBytes: number | undefined,
  minTrackW: number,
  maxTrackW: number,
): number => {
  const lo = Math.min(minTrackW, maxTrackW);
  const hi = Math.max(minTrackW, maxTrackW);
  if (totalBytes === undefined || !Number.isFinite(totalBytes) || !(totalBytes > 0)) {
    return Math.round((lo + hi) / 2);
  }
  const t = Math.max(
    0,
    Math.min(1, (Math.log10(totalBytes) - POOL_LOG_MIN) / (POOL_LOG_MAX - POOL_LOG_MIN)),
  );
  return Math.round(lo + t * (hi - lo));
};

/** Highest live activity tier across a tile's network throughput and disk I/O. */
export const tileActivityTier = (tile: DiagramTile): MapTrafficTier | undefined =>
  maxTrafficTier(tile.trafficTier, tile.diskTier);

/**
 * How far over the line a tile's burst is, as its share of the estate's
 * busiest tile, or 0 when it is not a burst at all. Network and disk are each
 * measured against their own peak, and the larger share counts.
 */
const spikeStrength = (
  tile: DiagramTile,
  peakServiceBytes: number,
  peakDiskBytes: number,
): number => {
  let strength = 0;
  if (tile.trafficTier) {
    const netBytes = tile.netTotalBytes ?? 0;
    if (
      netBytes >= SPIKE_RELATIVE_MIN_BYTES &&
      (netBytes >= SPIKE_ABSOLUTE_BYTES ||
        (peakServiceBytes > 0 && netBytes >= peakServiceBytes * 0.7))
    ) {
      strength = peakServiceBytes > 0 ? Math.min(1, netBytes / peakServiceBytes) : 1;
    }
  }
  if (tile.diskTier) {
    const diskBytes = tile.diskTotalBytes ?? 0;
    if (
      diskBytes >= SPIKE_DISK_RELATIVE_MIN_BYTES &&
      (diskBytes >= SPIKE_DISK_ABSOLUTE_BYTES ||
        (peakDiskBytes > 0 && diskBytes >= peakDiskBytes * 0.7))
    ) {
      strength = Math.max(strength, peakDiskBytes > 0 ? Math.min(1, diskBytes / peakDiskBytes) : 1);
    }
  }
  return strength;
};

/** True when a workload tile is driving a clear live network or disk burst relative to the estate. */
export const isSpikingServiceTile = (
  tile: DiagramTile,
  peakServiceBytes: number,
  liveTraffic: boolean,
  peakDiskBytes = 0,
): boolean => liveTraffic && spikeStrength(tile, peakServiceBytes, peakDiskBytes) > 0;

const formatDirectionalNetPart = (tile: DiagramTile, compact = false): string | undefined => {
  if (!tile.trafficTier || tile.netTotalBytes === undefined || tile.netTotalBytes <= 0) {
    return undefined;
  }
  const rx = tile.netRxBytes ?? 0;
  const tx = tile.netTxBytes ?? 0;
  const suffix = compact ? '' : '/s';
  const gap = compact ? '' : ' ';
  if (tx > 0 && (rx <= 0 || tx >= rx * 3)) {
    return `↑${gap}${formatCompactSpeed(tx)}${suffix}`;
  }
  if (rx > 0 && (tx <= 0 || rx >= tx * 3)) {
    return `↓${gap}${formatCompactSpeed(rx)}${suffix}`;
  }
  if (rx > 0 && tx > 0) {
    return compact
      ? `↓${formatCompactSpeed(rx)} ↑${formatCompactSpeed(tx)}/s`
      : `↓${formatCompactSpeed(rx)}/s ↑${formatCompactSpeed(tx)}/s`;
  }
  return `${formatCompactSpeed(tile.netTotalBytes)}${suffix}`;
};

const formatDirectionalDiskPart = (tile: DiagramTile, compact = false): string | undefined => {
  if (!tile.diskTier || tile.diskTotalBytes === undefined || tile.diskTotalBytes <= 0) {
    return undefined;
  }
  const read = tile.diskReadBytes ?? 0;
  const write = tile.diskWriteBytes ?? 0;
  if (read > 0 && (write <= 0 || read >= write * 3)) {
    return compact ? `R${formatCompactSpeed(read)}/s` : `Read ${formatCompactSpeed(read)}/s`;
  }
  if (write > 0 && (read <= 0 || write >= read * 3)) {
    return compact ? `W${formatCompactSpeed(write)}/s` : `Write ${formatCompactSpeed(write)}/s`;
  }
  if (read > 0 && write > 0) {
    return compact
      ? `R${formatCompactSpeed(read)} W${formatCompactSpeed(write)}/s`
      : `R ${formatCompactSpeed(read)}/s W ${formatCompactSpeed(write)}/s`;
  }
  return compact
    ? `IO${formatCompactSpeed(tile.diskTotalBytes)}/s`
    : `Disk ${formatCompactSpeed(tile.diskTotalBytes)}/s`;
};

/** Formats concise directional live network and disk activity for an active workload tile. */
export const formatLiveActivitySubtitle = (
  tile: DiagramTile,
  maxWidth: number,
): string | undefined => {
  const fullNet = formatDirectionalNetPart(tile, false);
  const fullDisk = formatDirectionalDiskPart(tile, false);
  if (!fullNet && !fullDisk) return undefined;

  const fullCombined = [fullNet, fullDisk].filter(Boolean).join(' · ');
  if (textWidth(fullCombined, 10, 500) <= maxWidth) return fullCombined;

  if (fullNet && fullDisk) {
    const compactCombined = [
      formatDirectionalNetPart(tile, true),
      formatDirectionalDiskPart(tile, true),
    ]
      .filter(Boolean)
      .join(' · ');
    if (textWidth(compactCombined, 10, 500) <= maxWidth) return compactCombined;

    const dominant = (tile.netTotalBytes ?? 0) >= (tile.diskTotalBytes ?? 0) ? fullNet : fullDisk;
    if (textWidth(dominant, 10, 500) <= maxWidth) return dominant;
    return fitMapText(dominant, maxWidth, 10, 500);
  }

  const single = fullNet ?? fullDisk!;
  if (textWidth(single, 10, 500) <= maxWidth) return single;
  const compactSingle =
    (fullNet ? formatDirectionalNetPart(tile, true) : formatDirectionalDiskPart(tile, true)) ??
    single;
  return fitMapText(compactSingle, maxWidth, 10, 500);
};

/** Maps a reported interface speed (Mbps) to a connector stroke width. */
export const strokeWidthForLinkSpeed = (speedMbps?: number): number => {
  if (speedMbps === undefined || !(speedMbps > 0)) return 1.5;
  if (speedMbps >= 10000) return 2.75;
  if (speedMbps >= 2500) return 2.25;
  if (speedMbps >= 1000) return 1.75;
  return 1.25;
};

/** Platform-aware host workload count label for host frame headers. */
export const hostCountLabel = (
  platform: MapGlyphKey | undefined,
  count: number,
  frame?: DiagramHostFrame,
): string => {
  switch (platform) {
    case 'proxmox':
    case 'vmware':
      return `${count} ${count === 1 ? 'guest' : 'guests'}`;
    case 'docker':
      return `${count} ${count === 1 ? 'container' : 'containers'}`;
    case 'kubernetes':
      return `${count} ${count === 1 ? 'pod' : 'pods'}`;
    case 'truenas': {
      if (frame && frame.allTiles.length > 0) {
        const allApps = frame.allTiles.every((tile) => tile.runtimeKind === 'app');
        if (allApps) return `${count} ${count === 1 ? 'app' : 'apps'}`;
        const allVms = frame.allTiles.every((tile) => tile.runtimeKind === 'vm');
        if (allVms) return `${count} ${count === 1 ? 'VM' : 'VMs'}`;
        return `${count} ${count === 1 ? 'workload' : 'workloads'}`;
      }
      return `${count} ${count === 1 ? 'app' : 'apps'}`;
    }
    default: {
      if (frame) {
        const tiles = frame.allTiles;
        if (tiles.length > 0) {
          const allContainers = tiles.every((tile) => /\b(container|app)\b/i.test(tile.typeLabel));
          if (allContainers) return `${count} ${count === 1 ? 'container' : 'containers'}`;
          const allGuests = tiles.every((tile) => /\b(vm|lxc|guest)\b/i.test(tile.typeLabel));
          if (allGuests) return `${count} ${count === 1 ? 'guest' : 'guests'}`;
          return `${count} ${count === 1 ? 'workload' : 'workloads'}`;
        }
      }
      return `${count} ${count === 1 ? 'item' : 'items'}`;
    }
  }
};

const DISTINGUISHING_SUFFIX_RE = /([-_.][A-Za-z0-9]{1,5}|\d{1,3})$/;

/** Truncates overflowing card titles while keeping short distinguishing suffixes intact. */
export const fitCardTitle = (
  name: string,
  maxWidth: number,
  size: number,
  weight: 400 | 500 | 600 = 600,
): string => {
  if (textWidth(name, size, weight) <= maxWidth) return name;
  const suffixMatch = DISTINGUISHING_SUFFIX_RE.exec(name);
  if (suffixMatch) {
    const suffix = suffixMatch[0];
    const headRaw = name.slice(0, name.length - suffix.length);
    const suffixW = textWidth(`…${suffix}`, size, weight);
    if (headRaw.length >= 6 && maxWidth - suffixW >= textWidth(headRaw.slice(0, 6), size, weight)) {
      let lo = 6;
      let hi = headRaw.length;
      while (lo < hi) {
        const mid = Math.ceil((lo + hi) / 2);
        const candidate = `${headRaw.slice(0, mid).trimEnd()}…${suffix}`;
        if (textWidth(candidate, size, weight) <= maxWidth) lo = mid;
        else hi = mid - 1;
      }
      const trimmedHead = headRaw.slice(0, lo).replace(/[-_.\s]+$/, '');
      if (trimmedHead.length >= 4) {
        return `${trimmedHead}…${suffix}`;
      }
    }
  }
  return fitMapName(name, maxWidth, size, weight);
};

const textWidth = (text: string, size: number, weight: 400 | 500 | 600 = 600): number =>
  weight === 400
    ? estimateTextWidth('', { detail: text, fontPx: size })
    : estimateTextWidth(text, { fontPx: size });

const IPV4_RE = /\b(\d{1,3})\.(\d{1,3})\.(\d{1,3})\.(\d{1,3})\b/;

const extractLastOctet = (address?: string): string | undefined => {
  if (!address) return undefined;
  const match = IPV4_RE.exec(address);
  return match ? `.${match[4]}` : undefined;
};

const rightTopBadge = (tile: DiagramTile, inStack: boolean): string | undefined => {
  const baseType = tile.typeLabel.split(' · ').pop()?.trim() ?? '';
  if (tile.vmid !== undefined) {
    return `${baseType === 'VM' ? 'VM' : 'CT'} ${tile.vmid}`;
  }
  if (tile.runtimeKind === 'vm' || baseType === 'VM') return 'VM';
  if (tile.runtimeKind === 'lxc' || baseType === 'LXC' || baseType === 'Jail') return 'CT';
  if (tile.runtimeKind === 'pod' || baseType === 'Pod') return 'Pod';
  if (
    (tile.runtimeKind === 'docker' || baseType === 'Container') &&
    !inStack &&
    !/^Container\s+\d+$/.test(tile.name)
  ) {
    return tile.runtimeKind === 'app' ? 'App' : 'Docker';
  }
  if (tile.runtimeKind === 'app' && !inStack) return 'App';
  return undefined;
};

const maxTrafficTier = (
  ...tiers: Array<MapTrafficTier | undefined>
): MapTrafficTier | undefined => {
  let best: MapTrafficTier | undefined;
  let bestRank = 0;
  for (const tier of tiers) {
    if (!tier) continue;
    const rank = TRAFFIC_TIER_RANK[tier];
    if (rank > bestRank) {
      best = tier;
      bestRank = rank;
    }
  }
  return best;
};

const groupTrafficTier = (group: DiagramGroup | undefined): MapTrafficTier | undefined =>
  group
    ? maxTrafficTier(
        ...group.allTiles.map((tile) => tile.trafficTier),
        ...group.tiles.map((tile) => tile.trafficTier),
      )
    : undefined;

const groupTrafficBytes = (group: DiagramGroup | undefined): number | undefined => {
  if (!group) return undefined;
  let total = 0;
  for (const tile of group.allTiles) {
    if (tile.netTotalBytes && tile.netTotalBytes > 0) total += tile.netTotalBytes;
  }
  return total > 0 ? total : undefined;
};

type FlowDirection = 'in' | 'out' | 'both';

const resolveFlowDirection = (rx: number, tx: number): FlowDirection => {
  if (rx > 0 && (tx <= 0 || rx >= tx * 1.5)) return 'in';
  if (tx > 0 && (rx <= 0 || tx >= rx * 1.5)) return 'out';
  return 'both';
};

/**
 * Only the host's own measured network counters drive its physical uplink connector.
 * Guest traffic can stay intra-host between VMs/containers even when the host uplink is idle.
 */
const hostUplinkTier = (frame: DiagramHostFrame): MapTrafficTier | undefined =>
  frame.host.trafficTier;

const hostUplinkBytes = (frame: DiagramHostFrame): number | undefined => {
  const hostBytes = frame.host.netTotalBytes;
  return hostBytes !== undefined && hostBytes > 0 ? hostBytes : undefined;
};

const hostUplinkDirection = (frame: DiagramHostFrame): FlowDirection =>
  resolveFlowDirection(frame.host.netRxBytes ?? 0, frame.host.netTxBytes ?? 0);

const peakServiceTrafficBytes = (diagram: ServiceDiagram): number => {
  let peak = 0;
  for (const frame of diagram.hostFrames ?? []) {
    for (const tile of frame.allTiles) {
      if (tile.netTotalBytes && tile.netTotalBytes > peak) peak = tile.netTotalBytes;
    }
  }
  for (const tile of diagram.access?.allTiles ?? []) {
    if (tile.netTotalBytes && tile.netTotalBytes > peak) peak = tile.netTotalBytes;
  }
  return peak;
};

const peakServiceDiskBytes = (diagram: ServiceDiagram): number => {
  let peak = 0;
  for (const frame of diagram.hostFrames ?? []) {
    for (const tile of frame.allTiles) {
      if (tile.diskTotalBytes && tile.diskTotalBytes > peak) peak = tile.diskTotalBytes;
    }
  }
  for (const tile of diagram.access?.allTiles ?? []) {
    if (tile.diskTotalBytes && tile.diskTotalBytes > peak) peak = tile.diskTotalBytes;
  }
  return peak;
};

/**
 * The tiles to mark as spiking when more of the estate is over the line than
 * the map marks at once: the busiest few, by their share of the estate's
 * peak. Null when every tile over the line can be marked.
 */
export const busiestSpikingTileIds = (
  diagram: ServiceDiagram,
  peakServiceBytes: number,
  peakDiskBytes: number,
): ReadonlySet<string> | null => {
  const strengths = new Map<string, number>();
  const consider = (tile: DiagramTile) => {
    const strength = spikeStrength(tile, peakServiceBytes, peakDiskBytes);
    if (strength > (strengths.get(tile.id) ?? 0)) strengths.set(tile.id, strength);
  };
  for (const frame of diagram.hostFrames ?? []) frame.allTiles.forEach(consider);
  (diagram.access?.allTiles ?? []).forEach(consider);
  if (strengths.size <= MAP_MAX_SPIKING_TILES) return null;
  return new Set(
    [...strengths]
      // By id where two are as busy, so a redraw marks the same ones.
      .sort((a, b) => b[1] - a[1] || (a[0] < b[0] ? -1 : a[0] > b[0] ? 1 : 0))
      .slice(0, MAP_MAX_SPIKING_TILES)
      .map(([id]) => id),
  );
};

interface Box {
  x: number;
  y: number;
  w: number;
  h: number;
}

const centreX = (box: Box): number => box.x + box.w / 2;
const bottomOf = (box: Box): number => box.y + box.h;

interface HostPainter {
  out: MapCursor;
  density: MapLayoutOptions['density'];
  toneFor: (segmentId: string | undefined) => MapNetworkTone | undefined;
  liveTraffic: boolean;
  networkCount: number;
  peakServiceBytes: number;
  peakDiskBytes: number;
  /** Whether this tile is drawn as a spike. */
  spiking: (tile: DiagramTile) => boolean;
  /**
   * Only the size of the drawing is wanted (`measureHostDiagram`): every box
   * is placed where it would be drawn and nothing is drawn in it. A box's
   * place and size are settled before it is drawn (`sizeHostFrame`,
   * `sizeLayoutUnit`, `sizeGroupCard`), so nothing a draw function puts in
   * may move or resize the box it is given.
   */
  sizeOnly: boolean;
}

const buildHit = (
  tile: DiagramTile,
  options: {
    dashed?: boolean;
    groupKey?: string;
    inspectTarget?: MapInspectTarget;
    caption?: string;
    spiking?: boolean;
  } = {},
): MapHit => {
  const real = tile.navigable;
  const dashed = Boolean(options.dashed);
  const inspectTarget: MapInspectTarget | undefined =
    options.inspectTarget ??
    (!real && !dashed && options.groupKey
      ? tile.id === 'other:off'
        ? { kind: 'group', groupKey: 'other', initialFilter: 'off' }
        : tile.id.endsWith(':more')
          ? { kind: 'group', groupKey: options.groupKey }
          : undefined
      : undefined);
  const segmentIds = tile.segmentIds?.length
    ? tile.segmentIds
    : tile.segmentId
      ? [tile.segmentId]
      : undefined;
  return {
    id: tile.id,
    name: tile.name,
    meta: real
      ? mapHitMeta(tile, options.caption)
      : dashed
        ? tile.typeLabel
        : `${tile.name.replace('+', '')} ${tile.caption}`,
    health: tile.health,
    ...(tile.platformBadge ? { platformBadge: tile.platformBadge } : {}),
    ...(tile.hostName ? { hostName: tile.hostName } : {}),
    ...(options.spiking ? { spiking: true } : {}),
    ...(tile.attentionReasons?.length ? { attentionReasons: tile.attentionReasons } : {}),
    ...(tile.attentionPill ? { attentionPill: tile.attentionPill } : {}),
    ...(tile.lastSeenMs ? { lastSeenMs: tile.lastSeenMs } : {}),
    cpu: tile.cpu,
    memory: tile.memory,
    ...(tile.memoryMayIncludeCache ? { memoryMayIncludeCache: true } : {}),
    ...(tile.vmid !== undefined ? { vmid: tile.vmid } : {}),
    ...(tile.composeProject ? { composeProject: tile.composeProject } : {}),
    ...(tile.cpuCores !== undefined ? { cpuCores: tile.cpuCores } : {}),
    ...(tile.memoryTotalBytes !== undefined ? { memoryTotalBytes: tile.memoryTotalBytes } : {}),
    ...(tile.versionLabel ? { versionLabel: tile.versionLabel } : {}),
    ...(tile.usedPercent !== undefined ? { usedPercent: tile.usedPercent } : {}),
    ...(tile.sizeLabel ? { sizeLabel: tile.sizeLabel } : {}),
    ...(tile.vdevLayout ? { vdevLayout: tile.vdevLayout } : {}),
    ...(tile.netRxBytes !== undefined ? { netRxBytes: tile.netRxBytes } : {}),
    ...(tile.netTxBytes !== undefined ? { netTxBytes: tile.netTxBytes } : {}),
    ...(tile.diskReadBytes !== undefined ? { diskReadBytes: tile.diskReadBytes } : {}),
    ...(tile.diskWriteBytes !== undefined ? { diskWriteBytes: tile.diskWriteBytes } : {}),
    ...(tile.isWorkload ? { isWorkload: true } : {}),
    ...(tile.latencyMs !== undefined ? { latencyMs: tile.latencyMs } : {}),
    ...(tile.linkSpeedMbps !== undefined ? { linkSpeedMbps: tile.linkSpeedMbps } : {}),
    ...(tile.linkUtilizationPercent !== undefined
      ? { linkUtilizationPercent: tile.linkUtilizationPercent }
      : {}),
    ...(tile.linkDownCount !== undefined ? { linkDownCount: tile.linkDownCount } : {}),
    ...(tile.firewallEnabled ? { firewallEnabled: true } : {}),
    ...(tile.dockerNetworks?.length ? { dockerNetworks: tile.dockerNetworks } : {}),
    ...(tile.probeSummary ? { probeSummary: tile.probeSummary } : {}),
    ...(tile.certWarning ? { certWarning: tile.certWarning } : {}),
    ...(tile.temperatureC !== undefined ? { temperatureC: tile.temperatureC } : {}),
    ...(tile.gpuSummary ? { gpuSummary: tile.gpuSummary } : {}),
    ...(tile.gpuUtilPercent !== undefined ? { gpuUtilPercent: tile.gpuUtilPercent } : {}),
    ...(tile.gpuTempC !== undefined ? { gpuTempC: tile.gpuTempC } : {}),
    ...(tile.accelerators?.length ? { accelerators: tile.accelerators } : {}),
    ...(tile.diskSummary ? { diskSummary: tile.diskSummary } : {}),
    ...(tile.diskMaxTempC !== undefined ? { diskMaxTempC: tile.diskMaxTempC } : {}),
    ...(tile.unhealthyDiskCount !== undefined
      ? { unhealthyDiskCount: tile.unhealthyDiskCount }
      : {}),
    ...(tile.uptimeSeconds !== undefined ? { uptimeSeconds: tile.uptimeSeconds } : {}),
    ...(tile.pendingUpdates !== undefined ? { pendingUpdates: tile.pendingUpdates } : {}),
    ...(tile.lastBackupAt ? { lastBackupAt: tile.lastBackupAt } : {}),
    ...(tile.zfsState ? { zfsState: tile.zfsState } : {}),
    ...(tile.rebuildInProgress ? { rebuildInProgress: true } : {}),
    ...(tile.zfsErrorCount !== undefined ? { zfsErrorCount: tile.zfsErrorCount } : {}),
    ...(tile.memberIds ? { memberIds: tile.memberIds } : {}),
    ...(segmentIds ? { segmentIds } : {}),
    address: tile.address,
    detail: tile.detail,
    navigable: real,
    ...(tile.links?.length ? { links: tile.links } : {}),
    ...(tile.checkAddress ? { checkAddress: tile.checkAddress } : {}),
    ...(inspectTarget ? { inspectTarget } : {}),
  };
};

const drawHorizontalTile = (
  painter: HostPainter,
  tile: DiagramTile,
  x: number,
  y: number,
  w: number,
  options: { dashed?: boolean; inStack?: boolean; groupKey?: string } = {},
) => {
  if (painter.sizeOnly) return;
  const { out } = painter;
  const startIndex = out.nodes.length;
  const off = tile.health === 'off';
  const dashed = Boolean(options.dashed);
  const inStack = Boolean(options.inStack);

  if (dashed) {
    out.nodes.push({
      kind: 'rect',
      x,
      y,
      w,
      h: ROW_H,
      r: INNER_RADIUS,
      fill: 'none',
      stroke: 'border',
      dashed: true,
    });
  } else {
    out.nodes.push({
      kind: 'rect',
      x,
      y,
      w,
      h: ROW_H,
      r: INNER_RADIUS,
      fill: 'surfaceAlt',
      opacity: 0.45,
      stroke: 'border',
    });
    const activity = tileActivityTier(tile);
    if (painter.liveTraffic && activity) {
      const spiking = painter.spiking(tile);
      out.nodes.push({
        kind: 'rect',
        x,
        y,
        w,
        h: ROW_H,
        r: INNER_RADIUS,
        fill: 'none',
        activity,
        ...(spiking ? { spike: true } : {}),
      });
      const netRatio =
        tile.netTotalBytes !== undefined && tile.netTotalBytes > 0 && painter.peakServiceBytes > 0
          ? Math.sqrt(Math.min(1, tile.netTotalBytes / painter.peakServiceBytes))
          : 0;
      const diskRatio =
        tile.diskTotalBytes !== undefined && tile.diskTotalBytes > 0 && painter.peakDiskBytes > 0
          ? Math.sqrt(Math.min(1, tile.diskTotalBytes / painter.peakDiskBytes))
          : 0;
      const ratio = Math.max(netRatio, diskRatio);
      if (ratio > 0) {
        const maxBarW = Math.max(10, w - 12);
        const barW = Math.max(10, Math.round(maxBarW * ratio));
        out.nodes.push({
          kind: 'rect',
          x: x + 6,
          y: y + ROW_H - 3.5,
          w: barW,
          h: 2,
          r: 1,
          fill: 'accent',
          opacity: spiking ? 0.95 : 0.56,
        });
      }
    }
    if (!off) {
      const heatTone = elevatedLoadTone(tile.cpu, memoryPressureOf(tile));
      if (heatTone) {
        const peakLoad = Math.min(100, Math.max(tile.cpu ?? 0, memoryPressureOf(tile) ?? 0));
        const maxBarW = Math.max(14, w - 12);
        const barW = Math.max(14, Math.round((maxBarW * peakLoad) / 100));
        out.nodes.push({
          kind: 'rect',
          x: x + 6,
          y: y + 1.5,
          w: barW,
          h: 2,
          r: 1,
          fill: heatTone,
          opacity: heatTone === 'critical' ? 0.92 : 0.78,
        });
      }
    }
  }

  const tone = painter.toneFor(tile.segmentId);
  if (tone && !dashed) {
    out.nodes.push({
      kind: 'rect',
      x: x + 3,
      y: y + 4,
      w: 3.5,
      h: ROW_H - 8,
      r: 1.75,
      fill: tone,
    });
  }

  const iconSize = 26;
  const iconX = x + (tone && !dashed ? 10 : 8);
  const iconY = y + (ROW_H - iconSize) / 2;

  if (tile.platform) {
    const glyphSize = 20;
    out.nodes.push({
      kind: 'icon',
      x: iconX + (iconSize - glyphSize) / 2,
      y: iconY + (iconSize - glyphSize) / 2,
      size: glyphSize,
      platform: tile.platform,
    });
  } else {
    out.nodes.push({
      kind: 'app',
      x: iconX,
      y: iconY,
      size: iconSize,
      ...(tile.icon ? { icon: tile.icon } : {}),
      letters: mapTileLetters(tile.name),
      ...(off ? { dim: true } : {}),
    });
  }

  if (tile.navigable) {
    const dotX = iconX + iconSize - 1;
    const dotY = iconY + 1;
    out.nodes.push({ kind: 'rect', x: dotX - 5, y: dotY - 5, w: 10, h: 10, r: 5, fill: 'surface' });
    out.nodes.push({ kind: 'dot', x: dotX, y: dotY, r: 3.5, health: tile.health });
  }

  const rawTopBadge = dashed ? undefined : rightTopBadge(tile, inStack);
  const bottomBadge = dashed ? undefined : extractLastOctet(tile.address);
  const accelText =
    !dashed && tile.accelerators?.length
      ? tile.accelerators.length === 1
        ? tile.accelerators[0]
        : `${tile.accelerators[0]} +${tile.accelerators.length - 1}`
      : undefined;
  const useAccelTopPill = Boolean(accelText && (!rawTopBadge || rawTopBadge === 'App'));
  const useAccelBottomPill = Boolean(accelText && !useAccelTopPill && !bottomBadge);
  const topBadge = useAccelTopPill ? undefined : rawTopBadge;
  const accelPillW =
    accelText && (useAccelTopPill || useAccelBottomPill) ? textWidth(accelText, 9, 600) + 10 : 0;
  const rightX = x + w - 8;
  const rightColW = Math.max(
    topBadge ? textWidth(topBadge, 10, 500) : 0,
    bottomBadge ? textWidth(bottomBadge, 10, 400) : 0,
    accelPillW,
  );

  if (useAccelTopPill && accelText) {
    const px = rightX - accelPillW;
    const py = y + 7;
    out.nodes.push({
      kind: 'rect',
      x: px,
      y: py,
      w: accelPillW,
      h: 15,
      r: 3.5,
      fill: 'accent',
      opacity: off ? 0.08 : 0.14,
      stroke: 'accent',
      ...(off ? { dim: true } : {}),
    });
    out.nodes.push({
      kind: 'text',
      x: px + accelPillW / 2,
      y: py + 10.5,
      text: accelText,
      size: 9,
      weight: 600,
      fill: 'accent',
      anchor: 'middle',
      ...(off ? { dim: true } : {}),
    });
  } else if (topBadge) {
    out.nodes.push({
      kind: 'text',
      x: rightX,
      y: y + 18,
      text: topBadge,
      size: 10,
      weight: 500,
      fill: 'muted',
      anchor: 'end',
      ...(off ? { dim: true } : {}),
    });
  }
  if (useAccelBottomPill && accelText) {
    const px = rightX - accelPillW;
    const py = y + 23;
    out.nodes.push({
      kind: 'rect',
      x: px,
      y: py,
      w: accelPillW,
      h: 15,
      r: 3.5,
      fill: 'accent',
      opacity: off ? 0.08 : 0.14,
      stroke: 'accent',
      ...(off ? { dim: true } : {}),
    });
    out.nodes.push({
      kind: 'text',
      x: px + accelPillW / 2,
      y: py + 10.5,
      text: accelText,
      size: 9,
      weight: 600,
      fill: 'accent',
      anchor: 'middle',
      ...(off ? { dim: true } : {}),
    });
  } else if (bottomBadge) {
    out.nodes.push({
      kind: 'text',
      x: rightX,
      y: y + 32,
      text: bottomBadge,
      size: 10,
      weight: 400,
      fill: 'muted',
      anchor: 'end',
      ...(off ? { dim: true } : {}),
    });
  }

  const textX = iconX + iconSize + 8;
  const textMaxW = Math.max(36, rightX - textX - (rightColW > 0 ? rightColW + 6 : 0));

  const liveSpeedText =
    painter.liveTraffic && tileActivityTier(tile)
      ? formatLiveActivitySubtitle(tile, textMaxW)
      : undefined;

  let subText: string;
  let subAccent = false;
  if (tile.hasConnectionCaption) {
    if (liveSpeedText) {
      const combined = `${liveSpeedText} · ${tile.caption}`;
      if (textWidth(combined, 10, 500) <= textMaxW) {
        subText = combined;
      } else {
        subText = liveSpeedText;
      }
      subAccent = true;
    } else {
      subText = fitMapName(tile.caption, textMaxW, 10, 400);
    }
  } else if (liveSpeedText) {
    subText = liveSpeedText;
    subAccent = true;
  } else if (tile.probeSummary) {
    const checkSummary = [
      tile.probeSummary,
      tile.latencyMs !== undefined ? formatMapLatency(tile.latencyMs) : '',
      tile.certWarning ?? '',
    ]
      .filter(Boolean)
      .join(' · ');
    subText = fitMapText(checkSummary, textMaxW, 10, 400);
  } else {
    const fallbackCaption =
      tile.detail ||
      (tile.caption && tile.caption !== tile.hostName ? tile.caption : '') ||
      tile.dockerNetworks?.[0] ||
      '';
    subText = fallbackCaption ? fitMapName(fallbackCaption, textMaxW, 10, 400) : '';
  }

  if (
    options.groupKey === 'access' &&
    tile.hostName &&
    subText &&
    !subText.includes(tile.hostName)
  ) {
    const withHost = `${subText} · ${tile.hostName}`;
    if (textWidth(withHost, 10, subAccent ? 500 : 400) <= textMaxW) {
      subText = withHost;
    }
  } else if (options.groupKey === 'access' && tile.hostName && !subText) {
    subText = fitMapName(tile.hostName, textMaxW, 10, 400);
  }
  if (tile.detail && subText && !subText.includes(tile.detail)) {
    const withPort = `${subText} · ${tile.detail}`;
    if (textWidth(withPort, 10, subAccent ? 500 : 400) <= textMaxW) {
      subText = withPort;
    }
  }
  if (accelText && !useAccelTopPill && !useAccelBottomPill) {
    const candidate = subText ? `${subText} · ${accelText}` : accelText;
    if (textWidth(candidate, 10, subAccent ? 500 : 400) <= textMaxW) {
      subText = candidate;
    } else if (!subText) {
      subText = fitMapText(accelText, textMaxW, 10, 500);
    }
  }

  out.nodes.push({
    kind: 'text',
    x: textX,
    y: subText ? y + 18 : y + 26,
    text: fitCardTitle(tile.name, textMaxW, 12, 600),
    size: 12,
    weight: 600,
    fill: off ? 'muted' : 'text',
    ...(off ? { dim: true } : {}),
  });

  if (subText) {
    out.nodes.push({
      kind: 'text',
      x: textX,
      y: y + 32,
      text: subText,
      size: 10,
      weight: subAccent ? 500 : 400,
      fill: subAccent ? 'accent' : 'muted',
      ...(off && !subAccent ? { dim: true } : {}),
    });
  }

  tagMapNodesSince(out.nodes, startIndex, tile.id);

  if (dashed && !tile.links?.length && !tile.checkAddress) return;

  out.hits.push({
    kind: 'hit',
    x,
    y,
    w,
    h: ROW_H,
    r: INNER_RADIUS,
    iconCorner: { x: iconX + iconSize - 1, y: iconY + iconSize - 1 },
    hit: buildHit(tile, {
      dashed,
      groupKey: options.groupKey,
      spiking: painter.liveTraffic && Boolean(tileActivityTier(tile)) && painter.spiking(tile),
    }),
  });
};

const drawCompactTile = (
  painter: HostPainter,
  tile: DiagramTile,
  x: number,
  y: number,
  options: { dashed?: boolean; groupKey?: string } = {},
) => {
  if (painter.sizeOnly) return;
  const { out } = painter;
  const startIndex = out.nodes.length;
  const off = tile.health === 'off';
  const dashed = Boolean(options.dashed);
  const cx = x + COMPACT_SIZE / 2;
  const iconY = y + (COMPACT_SIZE - COMPACT_ICON) / 2;

  if (dashed) {
    out.nodes.push({
      kind: 'rect',
      x,
      y,
      w: COMPACT_SIZE,
      h: COMPACT_SIZE,
      r: INNER_RADIUS,
      fill: 'none',
      stroke: 'border',
      dashed: true,
    });
  } else if (painter.liveTraffic && tileActivityTier(tile)) {
    const activity = tileActivityTier(tile)!;
    const spiking = painter.spiking(tile);
    out.nodes.push({
      kind: 'rect',
      x,
      y,
      w: COMPACT_SIZE,
      h: COMPACT_SIZE,
      r: INNER_RADIUS,
      fill: 'none',
      activity,
      ...(spiking ? { spike: true } : {}),
    });
  }

  if (!dashed && !off) {
    const heatTone = elevatedLoadTone(tile.cpu, memoryPressureOf(tile));
    if (heatTone) {
      out.nodes.push({
        kind: 'rect',
        x: x + 6,
        y: y + 1.5,
        w: COMPACT_SIZE - 12,
        h: 2,
        r: 1,
        fill: heatTone,
        opacity: heatTone === 'critical' ? 0.92 : 0.8,
      });
    }
  }

  if (tile.platform) {
    const size = COMPACT_ICON - 10;
    out.nodes.push({
      kind: 'icon',
      x: cx - size / 2,
      y: iconY + 5,
      size,
      platform: tile.platform,
    });
  } else {
    out.nodes.push({
      kind: 'app',
      x: cx - COMPACT_ICON / 2,
      y: iconY,
      size: COMPACT_ICON,
      ...(tile.icon ? { icon: tile.icon } : {}),
      letters: mapTileLetters(tile.name, tile.vmid),
      ...(off ? { dim: true } : {}),
    });
  }

  const tone = painter.toneFor(tile.segmentId);
  if (tone && !dashed) {
    out.nodes.push({
      kind: 'rect',
      x: x + 1.5,
      y: y + 6,
      w: 3,
      h: 10,
      r: 1.5,
      fill: tone,
    });
  }

  if (dashed && !tile.links?.length && !tile.checkAddress) {
    tagMapNodesSince(out.nodes, startIndex, tile.id);
    return;
  }

  if (tile.navigable) {
    const dotX = cx + COMPACT_ICON / 2 - 1;
    const dotY = iconY + 1;
    out.nodes.push({ kind: 'rect', x: dotX - 6, y: dotY - 6, w: 12, h: 12, r: 6, fill: 'surface' });
    out.nodes.push({ kind: 'dot', x: dotX, y: dotY, r: 4, health: tile.health });
  }

  tagMapNodesSince(out.nodes, startIndex, tile.id);

  out.hits.push({
    kind: 'hit',
    x,
    y,
    w: COMPACT_SIZE,
    h: COMPACT_SIZE,
    r: 4,
    hit: buildHit(tile, {
      dashed,
      groupKey: options.groupKey,
      spiking: painter.liveTraffic && Boolean(tileActivityTier(tile)) && painter.spiking(tile),
    }),
  });
};

const drawOverflowBar = (
  out: MapCursor,
  x: number,
  y: number,
  w: number,
  count: number,
  groupKey: string,
  label?: string,
) => {
  const startIndex = out.nodes.length;
  const overflowId = `${groupKey}:more`;
  const text = label ?? `+${count.toLocaleString()} more`;
  out.nodes.push({
    kind: 'rect',
    x,
    y,
    w,
    h: OVERFLOW_BAR_H,
    r: INNER_RADIUS,
    fill: 'surfaceAlt',
    opacity: 0.45,
    stroke: 'border',
    dashed: true,
  });
  out.nodes.push({
    kind: 'text',
    x: x + w / 2,
    y: y + 17,
    text: fitMapText(text, w - 16, 11, 500),
    size: 11,
    weight: 500,
    fill: 'muted',
    anchor: 'middle',
  });
  tagMapNodesSince(out.nodes, startIndex, overflowId);
  out.hits.push({
    kind: 'hit',
    x,
    y,
    w,
    h: OVERFLOW_BAR_H,
    r: INNER_RADIUS,
    hit: {
      id: overflowId,
      name: `+${count}`,
      meta: `${count.toLocaleString()} more, click to inspect`,
      health: 'off',
      navigable: false,
      inspectTarget: { kind: 'group', groupKey },
    },
  });
};

const drawStorageBar = (
  painter: HostPainter,
  tile: DiagramTile,
  x: number,
  y: number,
  w: number,
  groupKey?: string,
) => {
  const { out } = painter;
  const startIndex = out.nodes.length;
  out.nodes.push({
    kind: 'rect',
    x,
    y,
    w,
    h: POOL_BAR_H,
    r: 5,
    fill: 'surfaceAlt',
    opacity: 0.45,
    stroke: 'border',
  });

  out.nodes.push({
    kind: 'icon',
    x: x + 8,
    y: y + 8,
    size: 14,
    platform: tile.platform ?? 'storage',
  });

  const zfsStateText = tile.zfsState?.trim();
  const anomalyPill: { text: string; tone: 'attention' | 'critical' } | undefined =
    tile.rebuildInProgress
      ? { text: 'REBUILD', tone: 'attention' }
      : zfsStateText
        ? {
            text: zfsStateText,
            tone: /FAULT|OFFLINE|UNAVAIL|FAIL/i.test(zfsStateText) ? 'critical' : 'attention',
          }
        : undefined;

  const hasPercent = tile.usedPercent !== undefined && Number.isFinite(tile.usedPercent);
  let rightReserved: number;

  if (hasPercent) {
    const pct = Math.max(0, Math.min(100, tile.usedPercent!));
    const pctText = `${Math.round(pct)}%`;
    const pctW = Math.max(24, textWidth(pctText, 10, 500));
    const minTrackW = w >= 260 ? 32 : 28;
    const maxTrackW = anomalyPill
      ? w >= 260
        ? 58
        : Math.max(32, Math.min(44, w - 132))
      : w >= 260
        ? 72
        : Math.max(36, Math.min(54, w - 132));
    const trackW = proportionalStorageTrackWidth(tile.totalBytes, minTrackW, maxTrackW);
    const trackX = x + w - 8 - pctW - 6 - trackW;
    const trackY = y + 12;

    out.nodes.push({
      kind: 'rect',
      x: trackX,
      y: trackY,
      w: trackW,
      h: 6,
      r: 3,
      fill: 'border',
    });

    if (pct > 0) {
      const fillW = Math.min(trackW, Math.max(3, (trackW * pct) / 100));
      const barTone: MapHealth =
        pct >= 90 || tile.health === 'critical' || anomalyPill?.tone === 'critical'
          ? 'critical'
          : pct >= 75 || tile.health === 'attention' || anomalyPill?.tone === 'attention'
            ? 'attention'
            : 'ok';
      out.nodes.push({
        kind: 'rect',
        x: trackX,
        y: trackY,
        w: fillW,
        h: 6,
        r: 3,
        fill: barTone,
      });
    }

    out.nodes.push({
      kind: 'text',
      x: x + w - 8,
      y: y + 19,
      text: pctText,
      size: 10,
      weight: 500,
      fill: 'muted',
      anchor: 'end',
    });

    rightReserved = x + w - trackX + 8;
  } else {
    const dotHealth: MapHealth =
      anomalyPill?.tone === 'critical'
        ? 'critical'
        : anomalyPill?.tone === 'attention' && tile.health === 'ok'
          ? 'attention'
          : tile.health;
    out.nodes.push({
      kind: 'dot',
      x: x + w - 12,
      y: y + 15,
      r: 3.5,
      health: dotHealth,
    });
    rightReserved = 24;
  }

  const textStart = x + 28;
  const textBudget = Math.max(40, w - 28 - rightReserved);
  const pillGap = 6;
  const pillW = anomalyPill ? textWidth(anomalyPill.text, 9, 600) + 8 : 0;
  const canShowPill = anomalyPill !== undefined && textBudget >= pillW + pillGap + 24;
  const nameBudget = canShowPill ? textBudget - pillW - pillGap : textBudget;
  const nameText = fitMapName(tile.name, nameBudget, 11, 600);
  out.nodes.push({
    kind: 'text',
    x: textStart,
    y: y + 19,
    text: nameText,
    size: 11,
    weight: 600,
    fill: tile.health === 'off' ? 'muted' : 'text',
    ...(tile.health === 'off' ? { dim: true } : {}),
  });

  let cursorX = textStart + textWidth(nameText, 11, 600);
  if (canShowPill && anomalyPill) {
    const pillX = cursorX + pillGap;
    if (pillX + pillW <= textStart + textBudget) {
      const pillH = 15;
      const pillY = y + (POOL_BAR_H - pillH) / 2;
      out.nodes.push({
        kind: 'rect',
        x: pillX,
        y: pillY,
        w: pillW,
        h: pillH,
        r: 3.5,
        fill: anomalyPill.tone,
        opacity: 0.18,
        stroke: anomalyPill.tone,
      });
      out.nodes.push({
        kind: 'text',
        x: pillX + pillW / 2,
        y: pillY + 10.5,
        text: anomalyPill.text,
        size: 9,
        weight: 600,
        fill: anomalyPill.tone,
        anchor: 'middle',
      });
      cursorX = pillX + pillW;
    }
  }

  // Two datastores with one name are told apart by their server, not their size.
  const metaParts =
    tile.datastoreServer ?? [tile.vdevLayout, tile.sizeLabel].filter(Boolean).join(' · ');
  const errText = (tile.zfsErrorCount ?? 0) > 0 ? `${tile.zfsErrorCount} ERR` : '';
  const errW = errText ? textWidth(errText, 9.5, 600) : 0;
  let remW = textStart + textBudget - cursorX - 6;

  if (metaParts) {
    const metaBudget = errText ? (remW >= errW + 6 + 24 ? remW - errW - 6 : 0) : remW;
    // Never chop a capacity string like "442 GB" into "442…": prefer full layout+size,
    // fall back to full sizeLabel intact, and only truncate non-size layout text.
    let metaText = '';
    if (metaBudget >= 24) {
      if (textWidth(metaParts, 10, 400) <= metaBudget) {
        metaText = metaParts;
      } else if (tile.datastoreServer) {
        metaText = fitMapName(tile.datastoreServer, metaBudget, 10, 400);
      } else if (tile.sizeLabel && textWidth(tile.sizeLabel, 10, 400) <= metaBudget) {
        metaText = tile.sizeLabel;
      } else if (tile.vdevLayout && !tile.sizeLabel) {
        metaText = fitMapText(tile.vdevLayout, metaBudget, 10, 400);
      }
    }
    if (metaText) {
      out.nodes.push({
        kind: 'text',
        x: cursorX + 6,
        y: y + 19,
        text: metaText,
        size: 10,
        weight: 400,
        fill: 'muted',
      });
      cursorX += 6 + textWidth(metaText, 10, 400);
      remW = textStart + textBudget - cursorX - 6;
    }
  }

  if (errText && remW >= errW) {
    out.nodes.push({
      kind: 'text',
      x: cursorX + 6,
      y: y + 19,
      text: errText,
      size: 9.5,
      weight: 600,
      fill: 'critical',
    });
  }

  tagMapNodesSince(out.nodes, startIndex, tile.id);

  out.hits.push({
    kind: 'hit',
    x,
    y,
    w,
    h: POOL_BAR_H,
    r: 5,
    iconCorner: { x: x + 22, y: y + 23 },
    hit: buildHit(tile, { groupKey }),
  });
};

const hostSpecParts = (frame: DiagramHostFrame): string => {
  if (frame.host.status === 'offline') {
    return frame.host.lastSeenMs
      ? `Last seen ${formatAbsoluteTime(frame.host.lastSeenMs)}`
      : 'Last report unknown';
  }
  const parts: string[] = [];
  if (frame.host.cpuCores !== undefined && frame.host.cpuCores > 0) {
    parts.push(`${frame.host.cpuCores}c`);
  }
  if (frame.host.memoryTotalBytes !== undefined && frame.host.memoryTotalBytes > 0) {
    parts.push(formatBytes(frame.host.memoryTotalBytes, 0));
  }
  const hasMeters = frame.host.cpu !== undefined || frame.host.memory !== undefined;
  const speed = frame.linkSpeedMbps ?? frame.host.linkSpeedMbps;
  if (!hasMeters && speed !== undefined && speed > 0) {
    parts.push(formatMapLinkSpeed(speed));
  }
  if (frame.host.versionLabel) {
    parts.push(frame.host.versionLabel);
  }
  return parts.join(' · ');
};

const hostGpuLabel = (host: DiagramTile): string => {
  if (!host.gpuSummary) return '';
  if (host.gpuUtilPercent !== undefined && host.gpuUtilPercent > 0) {
    return `GPU ${Math.round(host.gpuUtilPercent)}%`;
  }
  return host.gpuTempC !== undefined ? `GPU ${formatTemperature(host.gpuTempC)}` : 'GPU';
};

const hostHeaderH = (density: MapLayoutOptions['density']): number =>
  density === 'marks' ? HOST_HEADER_H_MARKS : HOST_HEADER_H_NAMES;

const hostSingleNetworkTone = (
  frame: DiagramHostFrame,
  networkCount: number,
  toneFor: (segmentId: string | undefined) => MapNetworkTone | undefined,
): MapNetworkTone | undefined => {
  if (networkCount <= 1) return undefined;
  const hostSegIds = frame.host.segmentIds?.length
    ? frame.host.segmentIds
    : frame.host.segmentId
      ? [frame.host.segmentId]
      : [];
  return hostSegIds.length === 1 ? toneFor(hostSegIds[0]) : undefined;
};

const meterTone = (pct: number): MapHealth =>
  pct >= 90 ? 'critical' : pct >= 75 ? 'attention' : 'ok';

const hostTempTone = (tempC: number): MapTone | MapHealth =>
  tempC >= 85 ? 'critical' : tempC >= 75 ? 'attention' : 'muted';

const diskTempTone = (tempC: number): MapTone | MapHealth =>
  tempC >= 65 ? 'critical' : tempC >= 55 ? 'attention' : 'muted';

const hostMetersOf = (frame: DiagramHostFrame): Array<{ label: string; pct: number }> => {
  const meters: Array<{ label: string; pct: number }> = [];
  if (frame.host.cpu !== undefined && Number.isFinite(frame.host.cpu)) {
    meters.push({ label: 'CPU', pct: Math.max(0, Math.min(100, Math.round(frame.host.cpu))) });
  }
  if (frame.host.memory !== undefined && Number.isFinite(frame.host.memory)) {
    meters.push({ label: 'MEM', pct: Math.max(0, Math.min(100, Math.round(frame.host.memory))) });
  }
  return meters;
};

const hostMetersWidth = (meters: ReadonlyArray<{ label: string; pct: number }>): number => {
  if (meters.length === 0) return 0;
  let total = 0;
  meters.forEach((meter, idx) => {
    const pctW = Math.max(19, textWidth(`${meter.pct}%`, 9.5, 400));
    const lblW = textWidth(meter.label, 9, 500);
    total += lblW + HOST_METER_INNER_GAP + HOST_METER_BAR_W + HOST_METER_INNER_GAP + pctW;
    if (idx > 0) total += HOST_METER_PAIR_GAP;
  });
  return total;
};

interface LooseCategoryGroup {
  label: string;
  tiles: DiagramTile[];
}

const RUNTIME_SECTION_RANK: Record<string, number> = {
  vm: 1,
  lxc: 2,
  docker: 3,
  app: 4,
  pod: 5,
};

const runtimeSectionLabel = (
  runtime: NonNullable<DiagramTile['runtimeKind']>,
  platform: MapGlyphKey | undefined,
): string => {
  switch (runtime) {
    case 'vm':
      return 'VMs';
    case 'lxc':
      return platform === 'proxmox' ? 'LXCs' : 'Containers';
    case 'docker':
      return 'Docker';
    case 'app':
      return 'Apps';
    case 'pod':
      return 'Pods';
  }
};

const groupLooseTilesByRuntime = (
  frame: DiagramHostFrame,
  looseTiles: DiagramTile[],
): LooseCategoryGroup[] | null => {
  if (looseTiles.length === 0) return null;
  const byRuntime = new Map<NonNullable<DiagramTile['runtimeKind']>, DiagramTile[]>();
  for (const tile of looseTiles) {
    const runtime = tile.runtimeKind;
    if (!runtime) continue;
    const bucket = byRuntime.get(runtime);
    if (bucket) bucket.push(tile);
    else byRuntime.set(runtime, [tile]);
  }
  if (byRuntime.size === 0) return null;
  const isHybridHost =
    frame.host.platform === 'unraid' ||
    frame.host.platform === 'machine' ||
    frame.host.platform === 'truenas';
  const showSingleRuntimeHeader = isHybridHost && (byRuntime.has('docker') || byRuntime.has('vm'));
  if (byRuntime.size < 2 && !showSingleRuntimeHeader) return null;
  return [...byRuntime.entries()]
    .sort(([a], [b]) => (RUNTIME_SECTION_RANK[a] ?? 9) - (RUNTIME_SECTION_RANK[b] ?? 9))
    .map(([runtime, tiles]) => ({
      label: runtimeSectionLabel(runtime, frame.host.platform),
      tiles,
    }));
};

const groupLooseTilesByCategory = (
  looseTiles: DiagramTile[],
  density: MapLayoutOptions['density'],
): LooseCategoryGroup[] | null => {
  if (density !== 'names' || looseTiles.length < 5) return null;
  const byCategory = new Map<string, DiagramTile[]>();
  for (const tile of looseTiles) {
    const label = tile.categoryLabel?.trim() || 'Other';
    const bucket = byCategory.get(label);
    if (bucket) bucket.push(tile);
    else byCategory.set(label, [tile]);
  }
  if (byCategory.size < 2) return null;
  return [...byCategory.entries()]
    .sort(([a], [b]) => {
      if (a === 'Other' && b !== 'Other') return 1;
      if (b === 'Other' && a !== 'Other') return -1;
      return a.localeCompare(b);
    })
    .map(([label, tiles]) => ({ label, tiles }));
};

interface PlacedStack {
  stack: DiagramHostStack;
  span: number;
  cols: number;
  w: number;
  h: number;
}

interface SizedHostFrame {
  frame: DiagramHostFrame;
  w: number;
  h: number;
  columns: number;
  colW: number;
  stackRows: PlacedStack[][];
  looseCategories: LooseCategoryGroup[] | null;
  poolColumns: number;
}

const packIntoRows = <T extends { w: number }>(
  items: T[],
  maxWidth: number,
  gap: number,
): T[][] => {
  const fill = (limit: number): T[][] => {
    const rows: T[][] = [];
    let row: T[] = [];
    let used = 0;
    for (const item of items) {
      const next = used === 0 ? item.w : used + gap + item.w;
      if (row.length > 0 && next > limit) {
        rows.push(row);
        row = [item];
        used = item.w;
      } else {
        row.push(item);
        used = next;
      }
    }
    if (row.length > 0) rows.push(row);
    return rows;
  };
  const rows = fill(maxWidth);
  if (rows.length < 2) return rows;
  let low = Math.max(...items.map((item) => item.w));
  let high = maxWidth;
  while (high - low > 4) {
    const middle = (low + high) / 2;
    if (fill(middle).length <= rows.length) high = middle;
    else low = middle;
  }
  return fill(high);
};

const sizeHostFrame = (
  frame: DiagramHostFrame,
  density: MapLayoutOptions['density'],
  inner: number,
  liveTraffic: boolean,
  inCluster = false,
  maxColumns = HOST_NAMED_COLUMNS,
): SizedHostFrame => {
  const headerH = hostHeaderH(density);
  const stackTileCount = frame.stacks.reduce((sum, stack) => sum + stack.tiles.length, 0);
  const displayedWorkloads = stackTileCount + frame.looseTiles.length;
  const specRaw = hostSpecParts(frame);
  const rateRaw =
    liveTraffic && frame.host.trafficTier && frame.host.netTotalBytes !== undefined
      ? `${formatCompactSpeed(frame.host.netTotalBytes)}/s`
      : '';
  const saturated =
    frame.host.linkUtilizationPercent !== undefined &&
    frame.host.linkUtilizationPercent >= MAP_LINK_SATURATED_PERCENT;
  const busyText = saturated ? `BUSY ${Math.round(frame.host.linkUtilizationPercent!)}%` : '';
  const downText =
    frame.host.linkDownCount !== undefined && frame.host.linkDownCount > 0
      ? frame.host.linkDownCount === 1
        ? '1 LINK DOWN'
        : `${frame.host.linkDownCount} LINKS DOWN`
      : '';
  const countLabel =
    frame.totalCount > 0
      ? density === 'marks'
        ? String(frame.totalCount)
        : hostCountLabel(frame.host.platform, frame.totalCount, frame)
      : '';
  const tempText =
    frame.host.temperatureC !== undefined && Number.isFinite(frame.host.temperatureC)
      ? formatTemperature(frame.host.temperatureC)
      : '';
  const tempHot = Boolean(tempText) && Math.round(frame.host.temperatureC!) >= 75;
  const attentionPillText =
    (frame.host.health === 'attention' || frame.host.health === 'critical') && !busyText && !tempHot
      ? (frame.host.attentionPill ?? '')
      : '';
  const gpuLabel = hostGpuLabel(frame.host);
  // Compact cards write the OS and GPU on a second line. A detailed card may
  // grow by its GPU label. Either way the label costs the name nothing.
  const compactGpu = Boolean(gpuLabel) && density === 'marks';
  const gpuW = gpuLabel && !compactGpu ? textWidth(gpuLabel, 9.5, 600) + 18 : 0;
  const rawHostBadge = !inCluster && !frame.clusterName ? (frame.host.platformBadge ?? '') : '';
  const hostBadgeText =
    rawHostBadge && !frame.host.name.toLowerCase().startsWith(rawHostBadge.toLowerCase())
      ? rawHostBadge
      : '';

  const row1DesiredW =
    42 +
    textWidth(frame.host.name, 13, 600) +
    18 +
    (hostBadgeText && !compactGpu ? textWidth(hostBadgeText, 9.5, 500) + 18 : 0) +
    (!inCluster && frame.clusterName ? textWidth(`· ${frame.clusterName}`, 10.5, 400) + 10 : 0) +
    (countLabel ? Math.max(22, textWidth(countLabel, 10, 500) + 12) + 8 : 0) +
    (rateRaw ? textWidth(rateRaw, 11, 600) + 8 : 0) +
    (busyText ? textWidth(busyText, 11, 600) + 18 : 0) +
    (downText ? textWidth(downText, 11, 600) + 18 : 0) +
    (attentionPillText ? textWidth(attentionPillText, 11, 600) + 18 : 0) +
    (tempText
      ? textWidth(tempText, tempHot ? 9.5 : 10, tempHot ? 600 : 500) + (tempHot ? 18 : 8)
      : 0) +
    gpuW;

  const meters = hostMetersOf(frame);
  const metersW = hostMetersWidth(meters);
  const specW = specRaw ? textWidth(specRaw, 10, 400) : 0;
  const row2DesiredW =
    density === 'names'
      ? specW > 0 && metersW > 0
        ? specW + metersW + 38
        : specW > 0
          ? specW + 24
          : metersW > 0
            ? metersW + 24
            : 0
      : 0;
  const diskStripDesiredW =
    density === 'names' && frame.host.diskSummary
      ? CARD_PAD * 2 +
        textWidth('DISKS', 9, 600) +
        'DISKS'.length * 0.6 +
        6 +
        textWidth(frame.host.diskSummary, 10, 400) +
        (frame.host.diskMaxTempC !== undefined && Number.isFinite(frame.host.diskMaxTempC)
          ? 8 + textWidth(`max ${formatTemperature(frame.host.diskMaxTempC)}`, 10, 500)
          : 0) +
        (frame.host.unhealthyDiskCount !== undefined && frame.host.unhealthyDiskCount > 0
          ? 8 + textWidth(`${frame.host.unhealthyDiskCount} WARN`, 10, 600)
          : 0)
      : 0;
  const poolStripDesiredW =
    density === 'names' && frame.pools.length > 0
      ? Math.max(
          0,
          ...frame.pools.map((pool) => {
            const pillText = pool.rebuildInProgress ? 'REBUILD' : pool.zfsState?.trim() || '';
            const hasErr = (pool.zfsErrorCount ?? 0) > 0;
            if (!pillText && !hasErr) return 0;
            return (
              CARD_PAD * 2 +
              28 +
              textWidth(pool.name, 11, 600) +
              (pillText ? 6 + textWidth(pillText, 9, 600) + 8 : 0) +
              (hasErr ? 6 + textWidth(`${pool.zfsErrorCount} ERR`, 9.5, 600) : 0) +
              114
            );
          }),
        )
      : 0;
  const headerDesiredW = Math.max(row1DesiredW, row2DesiredW, diskStripDesiredW, poolStripDesiredW);

  if (density === 'marks') {
    const pitch = COMPACT_SIZE + COMPACT_GAP;
    const maxCols = Math.max(1, Math.floor((inner - CARD_PAD * 2 + COMPACT_GAP) / pitch));
    const wanted =
      displayedWorkloads <= 6
        ? Math.max(4, displayedWorkloads)
        : Math.ceil(Math.sqrt(displayedWorkloads * 2.5));
    const columns = Math.max(1, Math.min(maxCols, wanted));
    const minCardW = Math.min(inner, Math.max(228, Math.min(340, headerDesiredW)));
    const bodyW = Math.max(columns * pitch - COMPACT_GAP, minCardW - CARD_PAD * 2);
    const cardW = Math.min(inner, bodyW + CARD_PAD * 2);
    const actualBodyW = cardW - CARD_PAD * 2;
    const actualCols = Math.max(1, Math.floor((actualBodyW + COMPACT_GAP) / pitch));

    const placedStacks: PlacedStack[] = frame.stacks.map((stack) => {
      const innerMaxCols = Math.max(
        1,
        Math.floor((actualBodyW - STACK_PAD_X * 2 + COMPACT_GAP) / pitch),
      );
      const stackCols = Math.max(1, Math.min(innerMaxCols, stack.tiles.length));
      const rows = Math.ceil(stack.tiles.length / stackCols);
      const titleW = textWidth(stack.label.toUpperCase(), 10, 600) + 32;
      const stackW = Math.min(
        actualBodyW,
        Math.max(stackCols * pitch - COMPACT_GAP + STACK_PAD_X * 2, titleW),
      );
      const stackH =
        STACK_HEADER_H +
        rows * COMPACT_SIZE +
        Math.max(0, rows - 1) * COMPACT_GAP +
        STACK_PAD_BOTTOM;
      return { stack, span: 1, cols: stackCols, w: stackW, h: stackH };
    });

    const stackRows = packIntoRows(placedStacks, actualBodyW, STACK_GAP);
    const compactLooseSections = groupLooseTilesByRuntime(frame, frame.looseTiles);
    let h = headerH;
    const hasWorkloads = displayedWorkloads > 0 || frame.overflowCount > 0;
    if (hasWorkloads) {
      h += CARD_PAD;
      if (stackRows.length > 0) {
        for (const row of stackRows) {
          h += Math.max(...row.map((entry) => entry.h)) + STACK_GAP;
        }
        if (frame.looseTiles.length === 0 && frame.overflowCount === 0) h -= STACK_GAP;
      }
      if (compactLooseSections) {
        compactLooseSections.forEach((section, idx) => {
          const sectionRows = Math.ceil(section.tiles.length / actualCols);
          h +=
            CATEGORY_SUBHEADER_H +
            sectionRows * COMPACT_SIZE +
            Math.max(0, sectionRows - 1) * COMPACT_GAP;
          if (idx < compactLooseSections.length - 1) h += CATEGORY_GROUP_GAP;
        });
        if (frame.overflowCount > 0) h += STACK_GAP;
      } else if (frame.looseTiles.length > 0) {
        const looseRows = Math.ceil(frame.looseTiles.length / actualCols);
        h += looseRows * COMPACT_SIZE + Math.max(0, looseRows - 1) * COMPACT_GAP;
        if (frame.overflowCount > 0) h += STACK_GAP;
      }
      if (frame.overflowCount > 0) {
        h += OVERFLOW_BAR_H;
      }
      h += CARD_PAD;
    }

    const poolColumns = frame.pools.length >= 2 && actualBodyW >= 440 ? 2 : 1;
    if (frame.pools.length > 0) {
      if (hasWorkloads) h += 1; // hairline divider
      h += 8 + 15; // top gap + STORAGE sub-label
      const poolRows = Math.ceil(frame.pools.length / poolColumns);
      h += poolRows * POOL_BAR_H + Math.max(0, poolRows - 1) * POOL_GAP + CARD_PAD;
    }

    return {
      frame,
      w: cardW,
      h,
      columns: actualCols,
      colW: COMPACT_SIZE,
      stackRows,
      looseCategories: compactLooseSections,
      poolColumns,
    };
  }

  // Named mode: dense horizontal service cards
  const baseRowW = inner < 520 ? Math.min(216, Math.max(180, inner - CARD_PAD * 2)) : 228;
  const maxFitCols = Math.max(
    1,
    Math.floor((inner - CARD_PAD * 2 + COL_GAP) / (baseRowW + COL_GAP)),
  );
  const desiredCols =
    displayedWorkloads >= HOST_WIDE_MIN_TILES && maxColumns > HOST_NAMED_COLUMNS
      ? maxColumns
      : displayedWorkloads >= 15
        ? HOST_NAMED_COLUMNS
        : displayedWorkloads >= 5
          ? 2
          : 1;
  const columns = Math.max(1, Math.min(maxFitCols, desiredCols));
  const rawBodyW = columns * baseRowW + (columns - 1) * COL_GAP;
  const minWForHeader =
    columns === 1
      ? Math.min(
          inner,
          Math.min(HOST_ONE_COL_MAX_W + gpuW, Math.max(baseRowW + CARD_PAD * 2, headerDesiredW)),
        )
      : 0;
  const cardW = Math.min(inner, Math.max(rawBodyW + CARD_PAD * 2, minWForHeader));
  const bodyW = cardW - CARD_PAD * 2;
  const colW = (bodyW - (columns - 1) * COL_GAP) / columns;
  const looseCategories =
    groupLooseTilesByRuntime(frame, frame.looseTiles) ??
    groupLooseTilesByCategory(frame.looseTiles, density);

  const stackRows: PlacedStack[][] = [];
  if (frame.stacks.length > 0) {
    let currentRow: PlacedStack[] = [];
    let usedSpan = 0;
    for (const stack of frame.stacks) {
      const span =
        columns === 1
          ? 1
          : stack.tiles.length > 6
            ? Math.min(columns, Math.ceil(stack.tiles.length / 5))
            : 1;
      const stackW = span * colW + (span - 1) * COL_GAP;
      const rows = Math.ceil(stack.tiles.length / span);
      const stackH =
        namedStackHeaderH(stack) +
        rows * ROW_H +
        Math.max(0, rows - 1) * ROW_GAP +
        STACK_PAD_BOTTOM;
      const entry: PlacedStack = { stack, span, cols: span, w: stackW, h: stackH };
      if (currentRow.length > 0 && usedSpan + span > columns) {
        stackRows.push(currentRow);
        currentRow = [entry];
        usedSpan = span;
      } else {
        currentRow.push(entry);
        usedSpan += span;
      }
    }
    if (currentRow.length > 0) stackRows.push(currentRow);
  }

  let h = headerH;
  const hasWorkloads = displayedWorkloads > 0 || frame.overflowCount > 0;
  if (hasWorkloads) {
    h += CARD_PAD;
    if (stackRows.length > 0) {
      for (const row of stackRows) {
        h += Math.max(...row.map((entry) => entry.h)) + STACK_GAP;
      }
      if (frame.looseTiles.length === 0 && frame.overflowCount === 0) h -= STACK_GAP;
    }
    if (looseCategories) {
      looseCategories.forEach((category, idx) => {
        const rows = Math.ceil(category.tiles.length / columns);
        h += CATEGORY_SUBHEADER_H + rows * ROW_H + Math.max(0, rows - 1) * ROW_GAP;
        if (idx < looseCategories.length - 1) h += CATEGORY_GROUP_GAP;
      });
      if (frame.overflowCount > 0) h += STACK_GAP;
    } else if (frame.looseTiles.length > 0) {
      const looseRows = Math.ceil(frame.looseTiles.length / columns);
      h += looseRows * ROW_H + Math.max(0, looseRows - 1) * ROW_GAP;
      if (frame.overflowCount > 0) h += STACK_GAP;
    }
    if (frame.overflowCount > 0) {
      h += OVERFLOW_BAR_H;
    }
    h += CARD_PAD;
  }

  const poolColumns = columns >= 2 && frame.pools.length >= 2 && bodyW >= 440 ? 2 : 1;
  if (frame.pools.length > 0) {
    if (hasWorkloads) h += 1;
    h += 8 + 15;
    const poolRows = Math.ceil(frame.pools.length / poolColumns);
    h += poolRows * POOL_BAR_H + Math.max(0, poolRows - 1) * POOL_GAP + CARD_PAD;
  }

  if (frame.host.diskSummary) {
    if (hasWorkloads || frame.pools.length > 0) h += 1;
    h += DISK_STRIP_H;
  }

  return {
    frame,
    w: cardW,
    h,
    columns,
    colW,
    stackRows,
    looseCategories,
    poolColumns,
  };
};

const drawHostFrame = (
  painter: HostPainter,
  sized: SizedHostFrame,
  x: number,
  y: number,
  inCluster = false,
  forcedH?: number,
): Box => {
  const { out } = painter;
  const { frame, w } = sized;
  const h = forcedH !== undefined ? Math.max(sized.h, forcedH) : sized.h;
  if (painter.sizeOnly) return { x, y, w, h };
  const headerH = hostHeaderH(painter.density);
  const isNamed = painter.density === 'names';
  const hasBody = h > headerH;

  // Outer architectural host card
  out.nodes.push({
    kind: 'rect',
    x,
    y,
    w,
    h,
    r: CARD_RADIUS,
    fill: 'surface',
    stroke: 'border',
  });

  // Header strip fill
  out.nodes.push({
    kind: 'rect',
    x: x + 0.5,
    y: y + 0.5,
    w: w - 1,
    h: headerH - (hasBody ? 0.5 : 1),
    r: CARD_RADIUS - 0.5,
    fill: 'surfaceAlt',
  });
  if (hasBody) {
    out.nodes.push({
      kind: 'rect',
      x: x + 0.5,
      y: y + headerH / 2,
      w: w - 1,
      h: headerH / 2,
      r: 0,
      fill: 'surfaceAlt',
    });
    out.nodes.push({
      kind: 'rect',
      x,
      y: y + headerH,
      w,
      h: 1,
      r: 0,
      fill: 'border',
    });
  }

  // Tag every visual node inside the host header with `frame.host.id` so hovering
  // any guest, pool, or network lights up the owning host header alongside it.
  const headerStart = out.nodes.length;

  // Elevated-only top load heat accent on host frames (quiet below 75% / 75°C)
  if (frame.host.health !== 'off') {
    const hostHeatTone = elevatedLoadTone(
      frame.host.cpu,
      frame.host.memory,
      frame.host.temperatureC,
    );
    if (hostHeatTone) {
      out.nodes.push({
        kind: 'rect',
        x: x + CARD_RADIUS,
        y: y + 0.5,
        w: Math.max(24, w - CARD_RADIUS * 2),
        h: 2,
        r: 1,
        fill: hostHeatTone,
        opacity: hostHeatTone === 'critical' ? 0.92 : 0.78,
      });
    }
  }

  // Left vertical network accent bar if host sits on a single named network
  const hostTone = hostSingleNetworkTone(frame, painter.networkCount, painter.toneFor);
  if (hostTone) {
    out.nodes.push({
      kind: 'rect',
      x: x + 1,
      y: y + 4,
      w: 3,
      h: headerH - 8,
      r: 1.5,
      fill: hostTone,
    });
  }

  const gpuLabel = hostGpuLabel(frame.host);
  const compactGpu = Boolean(gpuLabel) && !isNamed;
  const twoLines = isNamed || compactGpu;
  const row1IconY = twoLines ? y + 6 : y + 12;
  const row1TextY = twoLines ? y + 17 : y + 24;
  const row1DotY = twoLines ? y + 13 : y + 20;
  const row1PillY = twoLines ? y + 5 : y + 11.5;

  const iconX = x + (hostTone ? 11 : 10);
  out.nodes.push({
    kind: 'icon',
    x: iconX,
    y: row1IconY,
    size: 16,
    platform: frame.host.platform ?? 'machine',
  });

  const leftStart = iconX + 22;
  let rightCursor = x + w - 8;
  const nameW = textWidth(frame.host.name, 13, 600);
  const minNameReserve = Math.min(nameW, 56) + 16;

  // 1. Clickable workload count pill (always placed at far right; excluded from host header hit)
  const liveRate =
    painter.liveTraffic && frame.host.trafficTier && frame.host.netTotalBytes !== undefined
      ? `${formatCompactSpeed(frame.host.netTotalBytes)}/s`
      : undefined;
  const busyText =
    frame.host.linkUtilizationPercent !== undefined &&
    frame.host.linkUtilizationPercent >= MAP_LINK_SATURATED_PERCENT
      ? `BUSY ${Math.round(frame.host.linkUtilizationPercent)}%`
      : undefined;
  const downText =
    frame.host.linkDownCount !== undefined && frame.host.linkDownCount > 0
      ? frame.host.linkDownCount === 1
        ? '1 LINK DOWN'
        : `${frame.host.linkDownCount} LINKS DOWN`
      : undefined;
  const hostTempHot =
    frame.host.temperatureC !== undefined &&
    Number.isFinite(frame.host.temperatureC) &&
    Math.round(frame.host.temperatureC) >= 75;
  const attentionPillText =
    (frame.host.health === 'attention' || frame.host.health === 'critical') &&
    !busyText &&
    !hostTempHot
      ? frame.host.attentionPill
      : undefined;
  const tempReserveW =
    frame.host.temperatureC !== undefined && Number.isFinite(frame.host.temperatureC)
      ? textWidth(formatTemperature(frame.host.temperatureC), 10, 500) +
        (hostTempTone(Math.round(frame.host.temperatureC)) !== 'muted' ? 16 : 6)
      : 0;
  const priorityRightW =
    (liveRate ? textWidth(liveRate, 11, 600) + 6 : 0) +
    (busyText ? textWidth(busyText, 11, 600) + 16 : 0) +
    (downText ? textWidth(downText, 11, 600) + 16 : 0) +
    (attentionPillText ? textWidth(attentionPillText, 11, 600) + 16 : 0) +
    tempReserveW +
    (gpuLabel && !compactGpu ? textWidth(gpuLabel, 9.5, 600) + 16 : 0);

  // Beside a GPU label the word in `4 guests` gives way before the name does.
  // The 20 is the status dot and the gaps around it.
  // A live rate would take that room instead, so then the word stays.
  const countNameReserve = gpuLabel && !liveRate ? nameW + 20 : minNameReserve;

  let hitW = w;
  if (frame.totalCount > 0) {
    const fullLabel = hostCountLabel(frame.host.platform, frame.totalCount, frame);
    const fullPillW = Math.max(22, textWidth(fullLabel, 10, 500) + 12);
    const compactLabel = String(frame.totalCount);
    const compactPillW = Math.max(22, textWidth(compactLabel, 10, 500) + 12);
    const useFull =
      isNamed &&
      w >= 230 &&
      rightCursor - fullPillW - priorityRightW > leftStart + countNameReserve;
    const countLabel = useFull ? fullLabel : compactLabel;
    const pillW = useFull ? fullPillW : compactPillW;
    const pillH = 17;
    const pillX = rightCursor - pillW;
    if (pillX > leftStart + 44) {
      out.nodes.push({
        kind: 'rect',
        x: pillX,
        y: row1PillY,
        w: pillW,
        h: pillH,
        r: 4,
        fill: 'surface',
        stroke: 'border',
      });
      out.nodes.push({
        kind: 'text',
        x: pillX + pillW / 2,
        y: row1PillY + 12,
        text: countLabel,
        size: 10,
        weight: 500,
        fill: 'muted',
        anchor: 'middle',
      });
      out.inspects?.push({
        kind: 'inspect',
        x: pillX,
        y: row1PillY,
        w: pillW,
        h: pillH,
        r: 4,
        label: `Inspect ${frame.host.name} (${frame.totalCount})`,
        target: { kind: 'group', groupKey: `host:${frame.id}` },
      });
      hitW = Math.max(24, pillX - x - 2);
      rightCursor = pillX - 6;
    }
  }

  // 2. Live throughput readout
  if (liveRate && rightCursor - priorityRightW > leftStart + minNameReserve) {
    const rateW = textWidth(liveRate, 11, 600);
    if (rightCursor - rateW > leftStart + minNameReserve) {
      out.nodes.push({
        kind: 'text',
        x: rightCursor,
        y: row1TextY,
        text: liveRate,
        size: 11,
        weight: 600,
        fill: 'accent',
        anchor: 'end',
      });
      rightCursor -= rateW + 6;
    }
  }

  // 3. Inline amber BUSY pill when link utilization >= MAP_LINK_SATURATED_PERCENT
  if (busyText) {
    const busyW = textWidth(busyText, 11, 600) + 10;
    const busyH = 16;
    if (rightCursor - busyW > leftStart + minNameReserve) {
      const bx = rightCursor - busyW;
      out.nodes.push({
        kind: 'rect',
        x: bx,
        y: row1PillY,
        w: busyW,
        h: busyH,
        r: 4,
        fill: 'attention',
        opacity: 0.18,
        stroke: 'attention',
      });
      out.nodes.push({
        kind: 'text',
        x: bx + busyW / 2,
        y: row1PillY + 11.5,
        text: busyText,
        size: 11,
        weight: 600,
        fill: 'attention',
        anchor: 'middle',
      });
      rightCursor = bx - 6;
    }
  }

  // 3b. Inline amber/red warning pill when host health is degraded (prioritized over link-down)
  if (attentionPillText) {
    const warnW = textWidth(attentionPillText, 11, 600) + 10;
    const warnH = 16;
    if (rightCursor - warnW > leftStart + minNameReserve) {
      const wx = rightCursor - warnW;
      const warnTone: MapHealth = frame.host.health === 'critical' ? 'critical' : 'attention';
      out.nodes.push({
        kind: 'rect',
        x: wx,
        y: row1PillY,
        w: warnW,
        h: warnH,
        r: 4,
        fill: warnTone,
        opacity: 0.16,
        stroke: warnTone,
      });
      out.nodes.push({
        kind: 'text',
        x: wx + warnW / 2,
        y: row1PillY + 11.5,
        text: attentionPillText,
        size: 11,
        weight: 600,
        fill: warnTone,
        anchor: 'middle',
      });
      rightCursor = wx - 6;
    }
  }

  // 4. Host-wide link state includes spare ports and does not set health.
  if (downText) {
    const downW = textWidth(downText, 11, 600) + 10;
    const downH = 16;
    if (rightCursor - downW > leftStart + minNameReserve) {
      const dx = rightCursor - downW;
      out.nodes.push({
        kind: 'rect',
        x: dx,
        y: row1PillY,
        w: downW,
        h: downH,
        r: 4,
        fill: 'muted',
        opacity: 0.18,
        stroke: 'muted',
      });
      out.nodes.push({
        kind: 'text',
        x: dx + downW / 2,
        y: row1PillY + 11.5,
        text: downText,
        size: 11,
        weight: 600,
        fill: 'muted',
        anchor: 'middle',
      });
      rightCursor = dx - 6;
    }
  }

  // 5. Inline host thermal readout/badge when temperature telemetry is reported
  if (frame.host.temperatureC !== undefined && Number.isFinite(frame.host.temperatureC)) {
    const tempText = formatTemperature(frame.host.temperatureC);
    const tone = hostTempTone(Math.round(frame.host.temperatureC));
    if (tone !== 'muted') {
      const tempW = textWidth(tempText, 9.5, 600) + 10;
      const tempH = 16;
      if (rightCursor - tempW > leftStart + minNameReserve) {
        const tx = rightCursor - tempW;
        out.nodes.push({
          kind: 'rect',
          x: tx,
          y: row1PillY,
          w: tempW,
          h: tempH,
          r: 4,
          fill: tone,
          opacity: 0.18,
          stroke: tone,
        });
        out.nodes.push({
          kind: 'text',
          x: tx + tempW / 2,
          y: row1PillY + 11.5,
          text: tempText,
          size: 9.5,
          weight: 600,
          fill: tone,
          anchor: 'middle',
        });
        rightCursor = tx - 6;
      }
    } else {
      const tempW = textWidth(tempText, 10, 500);
      if (rightCursor - tempW > leftStart + minNameReserve) {
        out.nodes.push({
          kind: 'text',
          x: rightCursor,
          y: row1TextY,
          text: tempText,
          size: 10,
          weight: 500,
          fill: 'muted',
          anchor: 'end',
        });
        rightCursor -= tempW + 6;
      }
    }
  }

  // 6. Inline host GPU pill when host GPU sensors are reported
  if (gpuLabel && !compactGpu) {
    const gpuW = textWidth(gpuLabel, 9.5, 600) + 10;
    const gpuH = 16;
    if (rightCursor - gpuW > leftStart + minNameReserve) {
      const gx = rightCursor - gpuW;
      out.nodes.push({
        kind: 'rect',
        x: gx,
        y: row1PillY,
        w: gpuW,
        h: gpuH,
        r: 4,
        fill: 'accent',
        opacity: 0.14,
        stroke: 'accent',
      });
      out.nodes.push({
        kind: 'text',
        x: gx + gpuW / 2,
        y: row1PillY + 11.5,
        text: gpuLabel,
        size: 9.5,
        weight: 600,
        fill: 'accent',
        anchor: 'middle',
      });
      rightCursor = gx - 6;
    }
  }

  // Row 1 left: host name, status dot, platform/OS badge, and standalone cluster suffix
  const leftRoom = Math.max(40, rightCursor - leftStart);
  const rawHostBadge = !inCluster && !frame.clusterName ? frame.host.platformBadge : undefined;
  const hostBadgeText =
    rawHostBadge && !frame.host.name.toLowerCase().startsWith(rawHostBadge.toLowerCase())
      ? rawHostBadge
      : undefined;
  // Beside a GPU label the badge takes only the room the name leaves.
  const badgeReserve =
    hostBadgeText && !gpuLabel && leftRoom >= 110 ? textWidth(hostBadgeText, 9.5, 500) + 18 : 0;
  const fittedHostName = fitMapName(
    frame.host.name,
    Math.max(32, leftRoom - 14 - badgeReserve),
    13,
    600,
  );
  out.nodes.push({
    kind: 'text',
    x: leftStart,
    y: row1TextY,
    text: fittedHostName,
    size: 13,
    weight: 600,
    fill: frame.host.health === 'off' ? 'muted' : 'text',
    ...(frame.host.health === 'off' ? { dim: true } : {}),
  });

  const actualNameW = textWidth(fittedHostName, 13, 600);
  const dotX = leftStart + actualNameW + 8;
  out.nodes.push({
    kind: 'dot',
    x: dotX,
    y: row1DotY,
    r: 3.5,
    health: frame.host.health,
  });

  if (hostBadgeText && !compactGpu) {
    const badgeStart = dotX + 9;
    const badgeW = textWidth(hostBadgeText, 9.5, 500) + 10;
    const badgeH = 16;
    if (badgeStart + badgeW <= rightCursor - 4) {
      out.nodes.push({
        kind: 'rect',
        x: badgeStart,
        y: row1PillY,
        w: badgeW,
        h: badgeH,
        r: 4,
        fill: 'surface',
        stroke: 'border',
      });
      out.nodes.push({
        kind: 'text',
        x: badgeStart + badgeW / 2,
        y: row1PillY + 11.5,
        text: hostBadgeText,
        size: 9.5,
        weight: 500,
        fill: 'muted',
        anchor: 'middle',
      });
    }
  }

  if (!inCluster && frame.clusterName) {
    const clusterStart = dotX + 9;
    const clusterRoom = rightCursor - clusterStart - 4;
    if (clusterRoom >= 32) {
      out.nodes.push({
        kind: 'text',
        x: clusterStart,
        y: row1TextY,
        text: fitMapText(`· ${frame.clusterName}`, clusterRoom, 10.5, 400),
        size: 10.5,
        weight: 400,
        fill: 'muted',
      });
    }
  }

  // Row 2 (compact GPU hosts): the OS and the GPU, clear of the name
  if (compactGpu) {
    if (hostBadgeText) {
      out.nodes.push({
        kind: 'text',
        x: leftStart,
        y: y + 33,
        text: hostBadgeText,
        size: 10,
        weight: 400,
        fill: 'muted',
      });
    }
    out.nodes.push({
      kind: 'text',
      x: leftStart + (hostBadgeText ? textWidth(hostBadgeText, 10, 400) + 4 : 0),
      y: y + 33,
      text: gpuLabel,
      size: 10,
      weight: 600,
      fill: 'accent',
    });
  }

  // Row 2 (names mode): hardware specs on the left, live CPU & MEM micro-meters on the right
  if (isNamed) {
    const row2Y = y + 39;
    const row2Left = x + (hostTone ? 11 : 10);
    let row2Right = x + w - 8;

    const meters = hostMetersOf(frame);

    if (meters.length > 0) {
      if (w >= 250) {
        for (let idx = meters.length - 1; idx >= 0; idx -= 1) {
          const meter = meters[idx];
          const pctText = `${meter.pct}%`;
          const pctW = Math.max(19, textWidth(pctText, 9.5, 400));
          const barW = HOST_METER_BAR_W;
          const barH = 5;
          const lblW = textWidth(meter.label, 9, 500);
          const barX = row2Right - pctW - HOST_METER_INNER_GAP - barW;
          const barY = row2Y - 5.5;
          if (barX - HOST_METER_INNER_GAP - lblW < row2Left + 16) break;

          out.nodes.push({
            kind: 'text',
            x: row2Right,
            y: row2Y,
            text: pctText,
            size: 9.5,
            weight: 400,
            fill: 'muted',
            anchor: 'end',
          });
          out.nodes.push({
            kind: 'rect',
            x: barX,
            y: barY,
            w: barW,
            h: barH,
            r: 2.5,
            fill: 'border',
          });
          if (meter.pct > 0) {
            const fillW = Math.min(barW, Math.max(2.5, (barW * meter.pct) / 100));
            out.nodes.push({
              kind: 'rect',
              x: barX,
              y: barY,
              w: fillW,
              h: barH,
              r: 2.5,
              fill: meterTone(meter.pct),
            });
          }
          out.nodes.push({
            kind: 'text',
            x: barX - HOST_METER_INNER_GAP,
            y: row2Y,
            text: meter.label,
            size: 9,
            weight: 500,
            fill: 'muted',
            anchor: 'end',
          });
          row2Right = barX - HOST_METER_INNER_GAP - lblW - (idx > 0 ? HOST_METER_PAIR_GAP : 6);
        }
      } else {
        const compactMeters = meters.map((m) => `${m.label} ${m.pct}%`).join(' · ');
        const fittedMeters = fitMapText(compactMeters, Math.max(40, w - 24), 9.5, 400);
        if (fittedMeters) {
          out.nodes.push({
            kind: 'text',
            x: row2Right,
            y: row2Y,
            text: fittedMeters,
            size: 9.5,
            weight: 400,
            fill: 'muted',
            anchor: 'end',
          });
          row2Right -= textWidth(fittedMeters, 9.5, 400) + 8;
        }
      }
    }

    const specRaw = hostSpecParts(frame);
    const specBudget = row2Right - row2Left;
    if (specRaw && specBudget >= 28) {
      const specFitted = fitMapText(specRaw, specBudget, 10, 400);
      if (specFitted) {
        out.nodes.push({
          kind: 'text',
          x: row2Left,
          y: row2Y,
          text: specFitted,
          size: 10,
          weight: 400,
          fill: 'muted',
        });
      }
    }
  }

  tagMapNodesSince(out.nodes, headerStart, frame.host.id);

  // Clickable & hoverable host header hit (opens host inspector drawer showing warnings & details)
  out.hits.push({
    kind: 'hit',
    x,
    y,
    w: hitW,
    artworkWidth: w,
    iconCorner: { x: iconX + 16, y: row1IconY + 16 },
    h: headerH,
    r: CARD_RADIUS,
    hit: buildHit(frame.host, {
      caption: frame.allTiles.length > 0 ? hostWorkloadLabel(frame) : '',
      inspectTarget: { kind: 'group', groupKey: `host:${frame.id}` },
    }),
  });

  const bodyX = x + CARD_PAD;
  const bodyW = w - CARD_PAD * 2;
  let curY = y + headerH;
  const groupKey = `host:${frame.id}`;
  const hasWorkloads =
    frame.stacks.length > 0 || frame.looseTiles.length > 0 || frame.overflowCount > 0;

  if (hasWorkloads) {
    curY += CARD_PAD;

    if (painter.density === 'marks') {
      const pitch = COMPACT_SIZE + COMPACT_GAP;
      for (const stackRow of sized.stackRows) {
        const rowH = Math.max(...stackRow.map((entry) => entry.h));
        let sx = bodyX;
        for (const entry of stackRow) {
          out.nodes.push({
            kind: 'rect',
            x: sx,
            y: curY,
            w: entry.w,
            h: entry.h,
            r: INNER_RADIUS,
            fill: 'surface',
            stroke: 'border',
          });
          const countText = String(entry.stack.tiles.length);
          const countW = textWidth(countText, 10, 600);
          out.nodes.push({
            kind: 'text',
            x: sx + 7,
            y: curY + 14.5,
            text: fitMapText(entry.stack.label.toUpperCase(), entry.w - countW - 22, 10, 600),
            size: 10,
            weight: 600,
            fill: 'muted',
            caps: true,
          });
          out.nodes.push({
            kind: 'text',
            x: sx + entry.w - 7,
            y: curY + 14.5,
            text: countText,
            size: 10,
            weight: 600,
            fill: 'muted',
            anchor: 'end',
          });
          entry.stack.tiles.forEach((tile, index) => {
            drawCompactTile(
              painter,
              tile,
              sx + STACK_PAD_X + (index % entry.cols) * pitch,
              curY + STACK_HEADER_H + Math.floor(index / entry.cols) * pitch,
              { groupKey },
            );
          });
          sx += entry.w + STACK_GAP;
        }
        curY += rowH + STACK_GAP;
      }
      if (
        sized.stackRows.length > 0 &&
        frame.looseTiles.length === 0 &&
        frame.overflowCount === 0
      ) {
        curY -= STACK_GAP;
      }

      if (sized.looseCategories) {
        sized.looseCategories.forEach((section, secIdx) => {
          out.nodes.push({
            kind: 'text',
            x: bodyX,
            y: curY + 11,
            text: fitMapText(section.label.toUpperCase(), bodyW, 10, 600),
            size: 10,
            weight: 600,
            fill: 'muted',
            caps: true,
          });
          curY += CATEGORY_SUBHEADER_H;
          const sectionRows = Math.ceil(section.tiles.length / sized.columns);
          section.tiles.forEach((tile, index) => {
            drawCompactTile(
              painter,
              tile,
              bodyX + (index % sized.columns) * pitch,
              curY + Math.floor(index / sized.columns) * pitch,
              { groupKey },
            );
          });
          curY += sectionRows * COMPACT_SIZE + Math.max(0, sectionRows - 1) * COMPACT_GAP;
          if (secIdx < sized.looseCategories!.length - 1) curY += CATEGORY_GROUP_GAP;
        });
        if (frame.overflowCount > 0) curY += STACK_GAP;
      } else if (frame.looseTiles.length > 0) {
        const looseRows = Math.ceil(frame.looseTiles.length / sized.columns);
        frame.looseTiles.forEach((tile, index) => {
          drawCompactTile(
            painter,
            tile,
            bodyX + (index % sized.columns) * pitch,
            curY + Math.floor(index / sized.columns) * pitch,
            { groupKey },
          );
        });
        curY += looseRows * COMPACT_SIZE + Math.max(0, looseRows - 1) * COMPACT_GAP;
        if (frame.overflowCount > 0) curY += STACK_GAP;
      }
    } else {
      // Named mode: Compose stack sub-boxes + categorized or flat loose horizontal service rows
      for (const stackRow of sized.stackRows) {
        const rowH = Math.max(...stackRow.map((entry) => entry.h));
        let sx = bodyX;
        for (const entry of stackRow) {
          out.nodes.push({
            kind: 'rect',
            x: sx,
            y: curY,
            w: entry.w,
            h: entry.h,
            r: INNER_RADIUS,
            fill: 'surface',
            stroke: 'border',
          });
          const countText = String(entry.stack.tiles.length);
          const countW = textWidth(countText, 10, 600);
          if (!entry.stack.guestId) {
            out.nodes.push({
              kind: 'text',
              x: sx + 8,
              y: curY + 15,
              text: fitMapText(entry.stack.label.toUpperCase(), entry.w - countW - 24, 10, 600),
              size: 10,
              weight: 600,
              fill: 'muted',
              caps: true,
            });
            out.nodes.push({
              kind: 'text',
              x: sx + entry.w - 8,
              y: curY + 15,
              text: countText,
              size: 10,
              weight: 600,
              fill: 'muted',
              anchor: 'end',
            });
          }
          const innerTileW = (entry.w - STACK_PAD_X * 2 - (entry.cols - 1) * COL_GAP) / entry.cols;
          entry.stack.tiles.forEach((tile, index) => {
            const col = index % entry.cols;
            const row = Math.floor(index / entry.cols);
            drawHorizontalTile(
              painter,
              tile,
              sx + STACK_PAD_X + col * (innerTileW + COL_GAP),
              curY + namedStackHeaderH(entry.stack) + row * (ROW_H + ROW_GAP),
              innerTileW,
              { inStack: true, groupKey },
            );
          });
          sx += entry.w + COL_GAP;
        }
        curY += rowH + STACK_GAP;
      }
      if (
        sized.stackRows.length > 0 &&
        frame.looseTiles.length === 0 &&
        frame.overflowCount === 0
      ) {
        curY -= STACK_GAP;
      }

      if (sized.looseCategories) {
        sized.looseCategories.forEach((category, catIdx) => {
          out.nodes.push({
            kind: 'text',
            x: bodyX,
            y: curY + 11,
            text: fitMapText(category.label.toUpperCase(), bodyW, 10, 600),
            size: 10,
            weight: 600,
            fill: 'muted',
            caps: true,
          });
          curY += CATEGORY_SUBHEADER_H;
          const rows = Math.ceil(category.tiles.length / sized.columns);
          category.tiles.forEach((tile, index) => {
            const col = index % sized.columns;
            const row = Math.floor(index / sized.columns);
            drawHorizontalTile(
              painter,
              tile,
              bodyX + col * (sized.colW + COL_GAP),
              curY + row * (ROW_H + ROW_GAP),
              sized.colW,
              { groupKey },
            );
          });
          curY += rows * ROW_H + Math.max(0, rows - 1) * ROW_GAP;
          if (catIdx < sized.looseCategories!.length - 1) curY += CATEGORY_GROUP_GAP;
        });
        if (frame.overflowCount > 0) curY += STACK_GAP;
      } else if (frame.looseTiles.length > 0) {
        const looseRows = Math.ceil(frame.looseTiles.length / sized.columns);
        frame.looseTiles.forEach((tile, index) => {
          const col = index % sized.columns;
          const row = Math.floor(index / sized.columns);
          drawHorizontalTile(
            painter,
            tile,
            bodyX + col * (sized.colW + COL_GAP),
            curY + row * (ROW_H + ROW_GAP),
            sized.colW,
            { groupKey },
          );
        });
        curY += looseRows * ROW_H + Math.max(0, looseRows - 1) * ROW_GAP;
        if (frame.overflowCount > 0) curY += STACK_GAP;
      }
    }

    if (frame.overflowCount > 0) {
      drawOverflowBar(out, bodyX, curY, bodyW, frame.overflowCount, groupKey);
      curY += OVERFLOW_BAR_H;
    }

    curY += CARD_PAD;
  }

  // Inline storage / ZFS pool usage bar strip (anchored cleanly above DISKS when stretched in a cluster row)
  if (frame.pools.length > 0) {
    const poolRows = Math.ceil(frame.pools.length / sized.poolColumns);
    const poolsBlockH =
      (hasWorkloads ? 1 : 0) +
      8 +
      15 +
      poolRows * POOL_BAR_H +
      Math.max(0, poolRows - 1) * POOL_GAP +
      CARD_PAD;
    const disksBlockH = isNamed && frame.host.diskSummary ? 1 + DISK_STRIP_H : 0;
    if (forcedH !== undefined) {
      curY = Math.max(curY, y + h - poolsBlockH - disksBlockH);
    }
    if (hasWorkloads) {
      out.nodes.push({ kind: 'rect', x, y: curY, w, h: 1, r: 0, fill: 'border' });
      curY += 1;
    }
    curY += 8;
    out.nodes.push({
      kind: 'text',
      x: bodyX,
      y: curY + 9,
      text: 'STORAGE',
      size: 10,
      weight: 600,
      fill: 'muted',
      caps: true,
    });
    curY += 15;
    const poolColW = (bodyW - (sized.poolColumns - 1) * COL_GAP) / sized.poolColumns;
    frame.pools.forEach((pool, index) => {
      const col = index % sized.poolColumns;
      const row = Math.floor(index / sized.poolColumns);
      drawStorageBar(
        painter,
        pool,
        bodyX + col * (poolColW + COL_GAP),
        curY + row * (POOL_BAR_H + POOL_GAP),
        poolColW,
        groupKey,
      );
    });
    curY += poolRows * POOL_BAR_H + Math.max(0, poolRows - 1) * POOL_GAP + CARD_PAD;
  }

  // Automatic physical disk footer strip (names mode)
  if (isNamed && frame.host.diskSummary) {
    let stripTop = curY;
    if (hasWorkloads || frame.pools.length > 0) {
      const dividerY = Math.max(curY, y + h - DISK_STRIP_H - 1);
      out.nodes.push({ kind: 'rect', x, y: dividerY, w, h: 1, r: 0, fill: 'border' });
      stripTop = dividerY + 1;
    }
    const diskStart = out.nodes.length;
    const stripY = stripTop + 14.5;
    let stripRight = x + w - CARD_PAD;

    if (frame.host.unhealthyDiskCount !== undefined && frame.host.unhealthyDiskCount > 0) {
      const warnText = `${frame.host.unhealthyDiskCount} WARN`;
      const warnW = textWidth(warnText, 10, 600);
      if (stripRight - warnW > bodyX + 64) {
        out.nodes.push({
          kind: 'text',
          x: stripRight,
          y: stripY,
          text: warnText,
          size: 10,
          weight: 600,
          fill: 'attention',
          anchor: 'end',
        });
        stripRight -= warnW + 8;
      }
    }

    if (frame.host.diskMaxTempC !== undefined && Number.isFinite(frame.host.diskMaxTempC)) {
      const tempTone = diskTempTone(Math.round(frame.host.diskMaxTempC));
      const tempText = `max ${formatTemperature(frame.host.diskMaxTempC)}`;
      const tempWeight: 400 | 500 = tempTone === 'muted' ? 400 : 500;
      const tempW = textWidth(tempText, 10, tempWeight);
      if (stripRight - tempW > bodyX + 64) {
        out.nodes.push({
          kind: 'text',
          x: stripRight,
          y: stripY,
          text: tempText,
          size: 10,
          weight: tempWeight,
          fill: tempTone,
          anchor: 'end',
        });
        stripRight -= tempW + 8;
      }
    }

    out.nodes.push({
      kind: 'text',
      x: bodyX,
      y: stripY,
      text: 'DISKS',
      size: 9,
      weight: 600,
      fill: 'muted',
      caps: true,
    });
    const disksLabelW = textWidth('DISKS', 9, 600) + 'DISKS'.length * 0.6;
    const summaryX = bodyX + disksLabelW + 6;
    const summaryBudget = stripRight - summaryX;
    if (summaryBudget >= 24) {
      out.nodes.push({
        kind: 'text',
        x: summaryX,
        y: stripY,
        text: fitMapText(frame.host.diskSummary, summaryBudget, 10, 400),
        size: 10,
        weight: 400,
        fill: 'muted',
      });
    }
    tagMapNodesSince(out.nodes, diskStart, frame.host.id);
  }

  return { x, y, w, h };
};

type LayoutUnit =
  | { kind: 'host'; frame: DiagramHostFrame }
  | {
      kind: 'cluster';
      clusterId: string;
      clusterName: string;
      clusterTypeLabel: string;
      frames: DiagramHostFrame[];
      clusterPools: DiagramTile[];
    };

type SizedLayoutUnit =
  | { kind: 'host'; sized: SizedHostFrame; w: number; h: number }
  | {
      kind: 'cluster';
      clusterId: string;
      clusterName: string;
      clusterTypeLabel: string;
      frames: DiagramHostFrame[];
      clusterPools: DiagramTile[];
      childRows: SizedHostFrame[][];
      poolColumns: number;
      bodyW: number;
      w: number;
      h: number;
    };

interface HostDropTarget {
  box: Box;
  frame: DiagramHostFrame;
  tier?: MapTrafficTier;
  flowBytes?: number;
  direction?: FlowDirection;
  clusterLeftRailX?: number;
  /** The card sits in a column and is fed from a rail down its left edge. */
  sideRailX?: number;
}

interface SizedColumnUnit {
  kind: 'column';
  children: SizedHostFrame[];
  w: number;
  h: number;
}

type PackedUnit = SizedLayoutUnit | SizedColumnUnit;

/**
 * Stacks short host cards into columns when the row would otherwise wrap.
 *
 * A host with one container is a quarter the height of a Proxmox node. Given
 * a slot each, a handful of them push the row past the width, the hosts wrap
 * to a second row, and the whole map is scaled down to fit the screen. Stacked
 * to the height of the tallest card they take the room that was empty anyway,
 * the hosts stay on one bus, and the drawing stays larger. Order is kept, and
 * nothing is stacked while everything fits on one row as it is.
 */
const widenSizedHostFrame = (
  sized: SizedHostFrame,
  cardW: number,
  density: MapLayoutOptions['density'],
): SizedHostFrame => {
  if (sized.w >= cardW) return sized;
  if (density !== 'names') {
    return { ...sized, w: cardW };
  }
  const bodyW = cardW - CARD_PAD * 2;
  const colW = (bodyW - (sized.columns - 1) * COL_GAP) / sized.columns;
  const stackRows = sized.stackRows.map((row) =>
    row.map((entry) => ({
      ...entry,
      w: entry.span * colW + (entry.span - 1) * COL_GAP,
    })),
  );
  return { ...sized, w: cardW, colW, stackRows };
};

const stackShortUnits = (
  units: SizedLayoutUnit[],
  inner: number,
  density: MapLayoutOptions['density'],
): PackedUnit[] => {
  const totalW = units.reduce((sum, unit) => sum + unit.w, 0) + GROUP_GAP * (units.length - 1);
  if (units.length < 3 || totalW <= inner) return units;
  const tallest = Math.max(...units.map((unit) => unit.h));
  const packed: PackedUnit[] = [];
  let column: Array<Extract<SizedLayoutUnit, { kind: 'host' }>> = [];
  let columnH = 0;
  const flush = () => {
    if (column.length === 1) {
      packed.push(column[0]);
    } else if (column.length > 1) {
      const cardW = Math.max(...column.map((unit) => unit.w));
      packed.push({
        kind: 'column',
        children: column.map((unit) => widenSizedHostFrame(unit.sized, cardW, density)),
        w: cardW + COLUMN_RAIL_W,
        h: columnH,
      });
    }
    column = [];
    columnH = 0;
  };
  for (const unit of units) {
    if (unit.kind !== 'host' || unit.h * 2 + COLUMN_GAP > tallest) {
      flush();
      packed.push(unit);
      continue;
    }
    const next = column.length === 0 ? unit.h : columnH + COLUMN_GAP + unit.h;
    if (column.length > 0 && next > tallest) {
      flush();
      column = [unit];
      columnH = unit.h;
    } else {
      column.push(unit);
      columnH = next;
    }
  }
  flush();
  // A column only earns its rail where it can sit beside the tall card it was
  // measured against. On a narrow window every card has the row to itself.
  const tallestW = Math.max(...units.filter((unit) => unit.h === tallest).map((unit) => unit.w));
  const fits = packed.every(
    (unit) => unit.kind !== 'column' || tallestW + GROUP_GAP + unit.w <= inner,
  );
  return fits ? packed : units;
};

const partitionHostUnits = (hostFrames: DiagramHostFrame[]): LayoutUnit[] => {
  const counts = new Map<string, number>();
  for (const frame of hostFrames) {
    if (frame.clusterId) {
      counts.set(frame.clusterId, (counts.get(frame.clusterId) ?? 0) + 1);
    }
  }
  const seenClusters = new Set<string>();
  const units: LayoutUnit[] = [];
  for (const frame of hostFrames) {
    const cid = frame.clusterId;
    if (cid && (counts.get(cid) ?? 0) >= 2) {
      if (seenClusters.has(cid)) continue;
      seenClusters.add(cid);
      const members = hostFrames.filter((candidate) => candidate.clusterId === cid);
      const poolById = new Map<string, DiagramTile>();
      for (const member of members) {
        for (const pool of member.clusterPools ?? []) {
          if (!poolById.has(pool.id)) poolById.set(pool.id, pool);
        }
      }
      const primary = members[0];
      units.push({
        kind: 'cluster',
        clusterId: cid,
        clusterName: primary.clusterName || cid,
        clusterTypeLabel: primary.clusterTypeLabel || 'CLUSTER',
        frames: members,
        clusterPools: [...poolById.values()],
      });
    } else {
      units.push({ kind: 'host', frame });
    }
  }
  return units;
};

const sizeLayoutUnit = (
  unit: LayoutUnit,
  density: MapLayoutOptions['density'],
  inner: number,
  liveTraffic: boolean,
  maxColumns = HOST_NAMED_COLUMNS,
): SizedLayoutUnit => {
  if (unit.kind === 'host') {
    const sized = sizeHostFrame(unit.frame, density, inner, liveTraffic, false, maxColumns);
    return { kind: 'host', sized, w: sized.w, h: sized.h };
  }
  const clusterInner = Math.max(220, inner - CLUSTER_PAD * 2);
  const sizedChildren = unit.frames.map((frame) =>
    sizeHostFrame(frame, density, clusterInner, liveTraffic, true, maxColumns),
  );
  const childRows = packIntoRows(sizedChildren, clusterInner, CLUSTER_GAP);
  const maxRowW = Math.max(
    0,
    ...childRows.map(
      (row) => row.reduce((sum, entry) => sum + entry.w, 0) + CLUSTER_GAP * (row.length - 1),
    ),
  );
  const headerTitle = `${unit.clusterName.toUpperCase()} · ${unit.clusterTypeLabel.toUpperCase()} · ${unit.frames.length} NODES`;
  const headerDesiredW = Math.min(
    inner,
    textWidth(headerTitle, 10.5, 600) + headerTitle.length * 0.6 + 28,
  );
  const bodyW = Math.min(
    clusterInner,
    Math.max(maxRowW, Math.min(clusterInner, headerDesiredW - CLUSTER_PAD * 2)),
  );
  const w = Math.min(inner, bodyW + CLUSTER_PAD * 2);
  let h = CLUSTER_HEADER_H + CLUSTER_PAD;
  childRows.forEach((row, idx) => {
    h += Math.max(...row.map((entry) => entry.h));
    if (idx < childRows.length - 1) h += CLUSTER_WRAP_GAP;
  });
  const poolColumns = unit.clusterPools.length >= 2 && bodyW >= 440 ? 2 : 1;
  if (unit.clusterPools.length > 0) {
    h += CLUSTER_PAD + 1 + 8 + 15;
    const poolRows = Math.ceil(unit.clusterPools.length / poolColumns);
    h += poolRows * POOL_BAR_H + Math.max(0, poolRows - 1) * POOL_GAP + CLUSTER_PAD;
  } else {
    h += CLUSTER_PAD;
  }
  return {
    kind: 'cluster',
    clusterId: unit.clusterId,
    clusterName: unit.clusterName,
    clusterTypeLabel: unit.clusterTypeLabel,
    frames: unit.frames,
    clusterPools: unit.clusterPools,
    childRows,
    poolColumns,
    bodyW,
    w,
    h,
  };
};

const drawClusterUnit = (
  painter: HostPainter,
  sized: Extract<SizedLayoutUnit, { kind: 'cluster' }>,
  x: number,
  y: number,
  activeTier: (tier: MapTrafficTier | undefined) => MapTrafficTier | undefined,
): { box: Box; drops: HostDropTarget[]; tier?: MapTrafficTier } => {
  const { out } = painter;
  const { w, h, bodyW, childRows, clusterPools, poolColumns } = sized;
  if (painter.sizeOnly) return { box: { x, y, w, h }, drops: [] };

  // Subtle architectural dashed cluster container
  out.nodes.push({
    kind: 'rect',
    x,
    y,
    w,
    h,
    r: CLUSTER_RADIUS,
    fill: 'surface',
    opacity: 0.35,
    stroke: 'border',
    dashed: true,
  });

  // Left-aligned uppercase cluster header with clean backing so vertical drops never cut text
  const rawTitle = `${sized.clusterName.toUpperCase()} · ${sized.clusterTypeLabel.toUpperCase()} · ${sized.frames.length} NODES`;
  const fittedTitle = fitMapText(rawTitle, w - 24, 10.5, 600);
  const titleW = textWidth(fittedTitle, 10.5, 600) + fittedTitle.length * 0.6;
  out.nodes.push({
    kind: 'rect',
    x: x + 8,
    y: y + 4,
    w: Math.min(w - 16, titleW + 8),
    h: 16,
    r: 4,
    fill: 'surface',
  });
  out.nodes.push({
    kind: 'text',
    x: x + 12,
    y: y + 15.5,
    text: fittedTitle,
    size: 10.5,
    weight: 600,
    fill: 'muted',
    caps: true,
  });

  const drops: HostDropTarget[] = [];
  const tiers: Array<MapTrafficTier | undefined> = [];
  let curY = y + CLUSTER_HEADER_H + CLUSTER_PAD;

  childRows.forEach((row, rowIdx) => {
    const rowW = row.reduce((sum, entry) => sum + entry.w, 0) + CLUSTER_GAP * (row.length - 1);
    const rowMaxH = Math.max(...row.map((entry) => entry.h));
    let cx = x + CLUSTER_PAD + Math.max(0, (bodyW - rowW) / 2);
    for (const entry of row) {
      const childBox = drawHostFrame(painter, entry, cx, curY, true, rowMaxH);
      const childTier = activeTier(hostUplinkTier(entry.frame));
      const childFlowBytes = childTier ? hostUplinkBytes(entry.frame) : undefined;
      const childDirection = childTier ? hostUplinkDirection(entry.frame) : undefined;
      tiers.push(childTier);
      drops.push({
        box: childBox,
        frame: entry.frame,
        tier: childTier,
        ...(childFlowBytes !== undefined ? { flowBytes: childFlowBytes } : {}),
        ...(childDirection !== undefined ? { direction: childDirection } : {}),
        ...(rowIdx > 0 ? { clusterLeftRailX: x + 5 } : {}),
      });
      cx += entry.w + CLUSTER_GAP;
    }
    curY += rowMaxH;
    if (rowIdx < childRows.length - 1) curY += CLUSTER_WRAP_GAP;
  });

  if (clusterPools.length > 0) {
    curY += CLUSTER_PAD;
    out.nodes.push({ kind: 'rect', x, y: curY, w, h: 1, r: 0, fill: 'border' });
    curY += 1 + 8;
    const poolX = x + CLUSTER_PAD;
    out.nodes.push({
      kind: 'text',
      x: poolX,
      y: curY + 9,
      text: 'SHARED STORAGE',
      size: 10,
      weight: 600,
      fill: 'muted',
      caps: true,
    });
    curY += 15;
    const poolColW = (bodyW - (poolColumns - 1) * COL_GAP) / poolColumns;
    clusterPools.forEach((pool, index) => {
      const col = index % poolColumns;
      const row = Math.floor(index / poolColumns);
      drawStorageBar(
        painter,
        pool,
        poolX + col * (poolColW + COL_GAP),
        curY + row * (POOL_BAR_H + POOL_GAP),
        poolColW,
        'shared-storage',
      );
      tiers.push(activeTier(pool.trafficTier));
    });
  }

  return {
    box: { x, y, w, h },
    drops,
    tier: maxTrafficTier(...tiers),
  };
};

interface SizedGroupCard {
  group: DiagramGroup;
  mode: 'horizontal' | 'compact' | 'storage';
  columns: number;
  itemW: number;
  w: number;
  h: number;
  regularTiles: DiagramTile[];
  overflowTile?: DiagramTile;
}

const sizeGroupCard = (
  group: DiagramGroup,
  mode: 'horizontal' | 'compact' | 'storage',
  inner: number,
  maxColsCap = 3,
): SizedGroupCard => {
  const overflowTile = group.tiles.find((tile) => !tile.navigable && tile.id.endsWith(':more'));
  const regularTiles = overflowTile
    ? group.tiles.filter((tile) => tile !== overflowTile)
    : group.tiles;
  const titleText = group.label.toUpperCase();
  const countText = group.count.toLocaleString();
  const headerMinW = Math.min(
    inner,
    textWidth(titleText, 11, 600) + textWidth(countText, 11, 600) + 42,
  );

  if (mode === 'compact') {
    const pitch = COMPACT_SIZE + COMPACT_GAP;
    const maxCols = Math.max(1, Math.floor((inner - CARD_PAD * 2 + COMPACT_GAP) / pitch));
    const count = group.tiles.length;
    const wanted = count <= 5 ? count : Math.ceil(Math.sqrt(count * 3));
    const columns = Math.max(1, Math.min(count, maxCols, wanted));
    const rows = Math.ceil(count / columns);
    const w = Math.min(inner, Math.max(columns * pitch - COMPACT_GAP + CARD_PAD * 2, headerMinW));
    const h =
      GROUP_HEADER_H +
      CARD_PAD +
      rows * COMPACT_SIZE +
      Math.max(0, rows - 1) * COMPACT_GAP +
      CARD_PAD;
    return { group, mode, columns, itemW: COMPACT_SIZE, w, h, regularTiles: group.tiles };
  }

  if (mode === 'storage') {
    const baseBarW = inner < 520 ? Math.min(240, inner - CARD_PAD * 2) : 256;
    const maxCols = Math.max(
      1,
      Math.floor((inner - CARD_PAD * 2 + COL_GAP) / (baseBarW + COL_GAP)),
    );
    const count = regularTiles.length;
    const columns = Math.max(1, Math.min(maxCols, maxColsCap, count >= 4 ? 2 : 1));
    const rows = Math.ceil(Math.max(1, count) / columns);
    const w = Math.min(
      inner,
      Math.max(columns * baseBarW + (columns - 1) * COL_GAP + CARD_PAD * 2, headerMinW),
    );
    const bodyW = w - CARD_PAD * 2;
    const itemW = (bodyW - (columns - 1) * COL_GAP) / columns;
    let h =
      GROUP_HEADER_H + CARD_PAD + rows * POOL_BAR_H + Math.max(0, rows - 1) * POOL_GAP + CARD_PAD;
    if (overflowTile) h += POOL_GAP + OVERFLOW_BAR_H;
    return { group, mode, columns, itemW, w, h, regularTiles, overflowTile };
  }

  // Horizontal cards (WAYS IN or CHECKS)
  const preferredRowW = group.key === 'checks' ? 260 : 228;
  const baseRowW = inner < 520 ? Math.min(216, Math.max(180, inner - CARD_PAD * 2)) : preferredRowW;
  const maxCols = Math.max(1, Math.floor((inner - CARD_PAD * 2 + COL_GAP) / (baseRowW + COL_GAP)));
  const count = regularTiles.length;
  const desiredCols = count <= 3 ? count : count <= 8 ? 2 : 3;
  const columns = Math.max(1, Math.min(maxCols, maxColsCap, Math.max(1, desiredCols)));
  const rows = Math.ceil(Math.max(1, count) / columns);
  const w = Math.min(
    inner,
    Math.max(columns * baseRowW + (columns - 1) * COL_GAP + CARD_PAD * 2, headerMinW),
  );
  const bodyW = w - CARD_PAD * 2;
  const itemW = (bodyW - (columns - 1) * COL_GAP) / columns;
  let h = GROUP_HEADER_H + CARD_PAD + rows * ROW_H + Math.max(0, rows - 1) * ROW_GAP + CARD_PAD;
  if (overflowTile) h += ROW_GAP + OVERFLOW_BAR_H;
  return { group, mode, columns, itemW, w, h, regularTiles, overflowTile };
};

const drawGroupCard = (painter: HostPainter, sized: SizedGroupCard, x: number, y: number): Box => {
  const { out } = painter;
  const { group, w, h } = sized;
  if (painter.sizeOnly) return { x, y, w, h };
  out.nodes.push({
    kind: 'rect',
    x,
    y,
    w,
    h,
    r: CARD_RADIUS,
    fill: 'surface',
    stroke: 'border',
  });
  out.nodes.push({
    kind: 'rect',
    x: x + 0.5,
    y: y + 0.5,
    w: w - 1,
    h: GROUP_HEADER_H - 0.5,
    r: CARD_RADIUS - 0.5,
    fill: 'surfaceAlt',
  });
  out.nodes.push({
    kind: 'rect',
    x: x + 0.5,
    y: y + GROUP_HEADER_H / 2,
    w: w - 1,
    h: GROUP_HEADER_H / 2,
    r: 0,
    fill: 'surfaceAlt',
  });
  out.nodes.push({
    kind: 'rect',
    x,
    y: y + GROUP_HEADER_H,
    w,
    h: 1,
    r: 0,
    fill: 'border',
  });

  const title = group.label.toUpperCase();
  const count = group.count.toLocaleString();
  const fitted = fitMapText(title, w - 24 - textWidth(count, 11, 600) - 8, 11, 600);
  out.nodes.push({
    kind: 'text',
    x: x + 10,
    y: y + 17,
    text: fitted,
    size: 11,
    weight: 600,
    fill: 'muted',
    caps: true,
  });
  out.nodes.push({
    kind: 'text',
    x: x + 10 + textWidth(fitted, 11, 600) + fitted.length * 0.6 + 8,
    y: y + 17,
    text: count,
    size: 11,
    weight: 600,
    fill: 'text',
  });

  out.inspects?.push({
    kind: 'inspect',
    x,
    y,
    w,
    h: GROUP_HEADER_H,
    r: CARD_RADIUS,
    label: `Inspect ${group.label} (${count})`,
    target: { kind: 'group', groupKey: group.key },
  });

  const bodyX = x + CARD_PAD;
  const bodyW = w - CARD_PAD * 2;
  const bodyY = y + GROUP_HEADER_H + CARD_PAD;

  if (sized.mode === 'compact') {
    const pitch = COMPACT_SIZE + COMPACT_GAP;
    const tilesWidth = sized.columns * pitch - COMPACT_GAP;
    const left = x + (w - tilesWidth) / 2;
    sized.regularTiles.forEach((tile, index) => {
      drawCompactTile(
        painter,
        tile,
        left + (index % sized.columns) * pitch,
        bodyY + Math.floor(index / sized.columns) * pitch,
        { groupKey: group.key },
      );
    });
    return { x, y, w, h };
  }

  if (sized.mode === 'storage') {
    const rows = Math.ceil(Math.max(1, sized.regularTiles.length) / sized.columns);
    sized.regularTiles.forEach((tile, index) => {
      const col = index % sized.columns;
      const row = Math.floor(index / sized.columns);
      drawStorageBar(
        painter,
        tile,
        bodyX + col * (sized.itemW + COL_GAP),
        bodyY + row * (POOL_BAR_H + POOL_GAP),
        sized.itemW,
        group.key,
      );
    });
    if (sized.overflowTile) {
      const countNum = Number(sized.overflowTile.name.replace('+', '')) || 0;
      drawOverflowBar(
        out,
        bodyX,
        bodyY + rows * POOL_BAR_H + Math.max(0, rows - 1) * POOL_GAP + POOL_GAP,
        bodyW,
        countNum,
        group.key,
        `${sized.overflowTile.name} ${sized.overflowTile.caption}`,
      );
    }
    return { x, y, w, h };
  }

  const rows = Math.ceil(Math.max(1, sized.regularTiles.length) / sized.columns);
  sized.regularTiles.forEach((tile, index) => {
    const col = index % sized.columns;
    const row = Math.floor(index / sized.columns);
    drawHorizontalTile(
      painter,
      tile,
      bodyX + col * (sized.itemW + COL_GAP),
      bodyY + row * (ROW_H + ROW_GAP),
      sized.itemW,
      { groupKey: group.key },
    );
  });
  if (sized.overflowTile) {
    const countNum = Number(sized.overflowTile.name.replace('+', '')) || 0;
    drawOverflowBar(
      out,
      bodyX,
      bodyY + rows * ROW_H + Math.max(0, rows - 1) * ROW_GAP + ROW_GAP,
      bodyW,
      countNum,
      group.key,
      `${sized.overflowTile.name} ${sized.overflowTile.caption}`,
    );
  }
  return { x, y, w, h };
};

const addLine = (
  lines: SceneNode[],
  points: Array<[number, number]>,
  options: {
    tone?: MapTone | MapHealth;
    arrow?: boolean;
    dashed?: boolean;
    activity?: MapTrafficTier;
    flowBytes?: number;
    bidirectional?: boolean;
    strokeWidth?: number;
  } = {},
) => {
  lines.push({
    kind: 'line',
    points,
    tone: options.tone ?? 'accent',
    ...(options.strokeWidth !== undefined ? { strokeWidth: options.strokeWidth } : {}),
    ...(options.arrow ? { arrow: true } : {}),
    ...(options.dashed ? { dashed: true } : {}),
    ...(options.activity && !options.dashed ? { activity: options.activity } : {}),
    ...(options.activity && !options.dashed && options.flowBytes !== undefined
      ? { flowBytes: options.flowBytes }
      : {}),
    ...(options.activity && !options.dashed && options.bidirectional
      ? { bidirectional: true }
      : {}),
  });
};

const drawHorizontalBus = (
  lines: SceneNode[],
  leftX: number,
  rightX: number,
  busY: number,
  feedX: number,
  activeXs: number[],
  activity: MapTrafficTier | undefined,
  flowBytes?: number,
) => {
  if (!activity || activeXs.length === 0 || leftX >= rightX) {
    addLine(lines, [
      [leftX, busY],
      [rightX, busY],
    ]);
    return;
  }
  const activeMin = Math.max(leftX, Math.min(feedX, ...activeXs));
  const activeMax = Math.min(rightX, Math.max(feedX, ...activeXs));
  if (leftX < activeMin) {
    addLine(lines, [
      [leftX, busY],
      [activeMin, busY],
    ]);
  }
  if (activeMin < feedX) {
    addLine(
      lines,
      [
        [feedX, busY],
        [activeMin, busY],
      ],
      { activity, flowBytes, bidirectional: true },
    );
  }
  if (feedX < activeMax) {
    addLine(
      lines,
      [
        [feedX, busY],
        [activeMax, busY],
      ],
      { activity, flowBytes, bidirectional: true },
    );
  }
  if (activeMax < rightX) {
    addLine(lines, [
      [activeMax, busY],
      [rightX, busY],
    ]);
  }
};

const connectorLabel = (
  labels: SceneNode[],
  text: string,
  x: number,
  y: number,
  size: 10 | 11 = 11,
  fill: MapTone | MapHealth = 'muted',
) => {
  const h = size === 10 ? 14 : 16;
  const w = textWidth(text, size, 500) + 10;
  labels.push({
    kind: 'rect',
    x: x - w / 2,
    y: y - h / 2,
    w,
    h,
    r: 4,
    fill: 'surface',
  });
  labels.push({
    kind: 'text',
    x,
    y: y + (size === 10 ? 3.5 : 4),
    text,
    size,
    weight: size === 10 ? 500 : 400,
    fill,
    anchor: 'middle',
  });
};

const hostNetworkText = (network: DiagramNetwork): string => {
  const parts: string[] = [];
  if (network.kind === 'bridge') {
    parts.push(network.label);
    if (network.detail) parts.push(network.detail);
    parts.push(`${network.memberCount.toLocaleString()} connected`);
  } else {
    parts.push(
      `${network.label} · ${network.memberCount.toLocaleString()} ${
        network.memberCount === 1 ? 'address' : 'addresses'
      }`,
    );
  }
  if (network.linkSpeedMbps !== undefined && network.linkSpeedMbps > 0) {
    parts.push(formatMapLinkSpeed(network.linkSpeedMbps));
  }
  if (network.trafficTier && network.netTotalBytes !== undefined) {
    parts.push(`${formatCompactSpeed(network.netTotalBytes)}/s`);
  }
  return parts.join(' · ');
};

const drawNetworksStrip = (
  out: MapCursor,
  networks: DiagramNetwork[],
  left: number,
  width: number,
  y: number,
  toneOf: (network: DiagramNetwork) => MapTone,
  liveTraffic: boolean,
): number => {
  const shown = networks.slice(0, DIAGRAM_MAX_NETWORKS);
  const hidden = networks.length - shown.length;
  const pills: Array<{
    text: string;
    tone: MapTone;
    w: number;
    label: string;
    target: MapInspectTarget;
    activity?: MapTrafficTier;
  }> = shown.map((network) => {
    const text = fitMapText(hostNetworkText(network), width - 36, 12, 600);
    return {
      text,
      tone: toneOf(network),
      w: textWidth(text, 12, 600) + 36,
      label: `Inspect network ${[network.label, network.detail].filter(Boolean).join(', ')}`,
      target: { kind: 'network', networkId: network.id },
      ...(liveTraffic && network.trafficTier ? { activity: network.trafficTier } : {}),
    };
  });
  if (hidden > 0) {
    const text = `+${hidden} more`;
    const hiddenTier = liveTraffic
      ? maxTrafficTier(
          ...networks.slice(DIAGRAM_MAX_NETWORKS).map((network) => network.trafficTier),
        )
      : undefined;
    pills.push({
      text,
      tone: 'netOther',
      w: textWidth(text, 12, 600) + 36,
      label: `Inspect all ${networks.length.toLocaleString()} networks`,
      target: { kind: 'all-networks' },
      ...(hiddenTier ? { activity: hiddenTier } : {}),
    });
  }

  const rows: Array<typeof pills> = [];
  let row: typeof pills = [];
  let used = 0;
  for (const pill of pills) {
    const next = used === 0 ? pill.w : used + 8 + pill.w;
    if (row.length > 0 && next > width) {
      rows.push(row);
      row = [pill];
      used = pill.w;
    } else {
      row.push(pill);
      used = next;
    }
  }
  if (row.length > 0) rows.push(row);

  let top = y;
  for (const entries of rows) {
    const total = entries.reduce((sum, pill) => sum + pill.w, 0) + 8 * (entries.length - 1);
    let x = left + Math.max(0, (width - total) / 2);
    for (const pill of entries) {
      out.nodes.push({
        kind: 'rect',
        x,
        y: top,
        w: pill.w,
        h: PILL_HEIGHT,
        r: PILL_HEIGHT / 2,
        fill: 'surfaceAlt',
        stroke: 'border',
      });
      if (pill.activity) {
        out.nodes.push({
          kind: 'rect',
          x,
          y: top,
          w: pill.w,
          h: PILL_HEIGHT,
          r: PILL_HEIGHT / 2,
          fill: 'none',
          activity: pill.activity,
        });
      }
      out.nodes.push({
        kind: 'rect',
        x: x + 10,
        y: top + PILL_HEIGHT / 2 - 4,
        w: 8,
        h: 8,
        r: 4,
        fill: pill.tone,
      });
      out.nodes.push({
        kind: 'text',
        x: x + 24,
        y: top + 16,
        text: pill.text,
        size: 12,
        weight: 400,
        fill: 'text',
      });
      out.inspects?.push({
        kind: 'inspect',
        x,
        y: top,
        w: pill.w,
        h: PILL_HEIGHT,
        r: PILL_HEIGHT / 2,
        label: pill.label,
        target: pill.target,
      });
      x += pill.w + 8;
    }
    top += PILL_HEIGHT + 6;
  }
  return top - 6;
};

/** Lays out the service diagram inside architectural host frames. */
export function layoutHostDiagram(diagram: ServiceDiagram, options: MapLayoutOptions): MapScene {
  return placeHostDiagram(diagram, options, false);
}

/**
 * How large `layoutHostDiagram` would draw the diagram, without drawing it.
 * Fitting the map to a window tries dozens of widths and reads only the size
 * of each, and on an estate of a thousand resources drawing every tile for
 * each try was most of what a press cost. The boxes are placed by the same
 * code either way, so the two cannot disagree.
 */
export function measureHostDiagram(
  diagram: ServiceDiagram,
  options: MapLayoutOptions,
): { width: number; height: number } {
  const { width, height } = placeHostDiagram(diagram, options, true);
  return { width, height };
}

function placeHostDiagram(
  diagram: ServiceDiagram,
  options: MapLayoutOptions,
  sizeOnly: boolean,
): MapScene {
  const margin = options.header ? 28 : 0;
  const width = Math.max(MIN_WIDTH + margin * 2, Math.floor(options.width));
  const left = margin + GUTTER;
  const inner = width - (margin + GUTTER) * 2;
  const mid = width / 2;

  const out: MapCursor = { nodes: [], hits: [], inspects: [] };
  const lines: SceneNode[] = [];
  const labels: SceneNode[] = [];

  const toneByNetwork = new Map<string, MapNetworkTone>();
  for (const network of diagram.networks.slice(0, DIAGRAM_MAX_NETWORKS)) {
    toneByNetwork.set(
      network.id,
      network.colorIndex < 0
        ? 'netOther'
        : NETWORK_TONES[network.colorIndex % NETWORK_TONES.length],
    );
  }
  const liveTraffic = Boolean(options.liveTraffic);
  const activeTier = (tier: MapTrafficTier | undefined): MapTrafficTier | undefined =>
    liveTraffic ? tier : undefined;

  // Which tiles are busy changes how they are drawn, never where or how large.
  const marksTraffic = liveTraffic && !sizeOnly;
  const peakServiceBytes = marksTraffic ? peakServiceTrafficBytes(diagram) : 0;
  const peakDiskBytes = marksTraffic ? peakServiceDiskBytes(diagram) : 0;
  const busiest = marksTraffic
    ? busiestSpikingTileIds(diagram, peakServiceBytes, peakDiskBytes)
    : null;

  const painter: HostPainter = {
    out,
    density: options.density,
    toneFor: (segmentId) =>
      diagram.networks.length > 1 && segmentId ? toneByNetwork.get(segmentId) : undefined,
    liveTraffic,
    networkCount: diagram.networks.length,
    peakServiceBytes,
    peakDiskBytes,
    spiking: (tile) =>
      busiest
        ? busiest.has(tile.id)
        : isSpikingServiceTile(tile, peakServiceBytes, liveTraffic, peakDiskBytes),
    sizeOnly,
  };

  let y = drawPosterHeader(out, options.header, margin, width - margin * 2);
  let source: { x: number; y: number } | null = null;
  let lastBottom = 0;
  const besideGatewayBoxes: Box[] = [];

  // Layer 1: Internet, Ways in, and Default Gateways
  const isCompact = options.density === 'marks';
  const internetW = isCompact ? COMPACT_SIZE : Math.min(136, inner);
  const internetH = isCompact ? COMPACT_SIZE : ROW_H;
  const gatewayW = isCompact ? COMPACT_SIZE : Math.min(168, inner);
  const gatewayH = isCompact ? COMPACT_SIZE : ROW_H;
  const gatewayGap = isCompact ? COMPACT_GAP : COL_GAP;
  const gatewayPitch = gatewayW + gatewayGap;

  const drawGatewayCard = (gateway: DiagramTile, gx: number, gy: number) => {
    if (isCompact) {
      drawCompactTile(painter, gateway, gx, gy, { dashed: true });
    } else {
      drawHorizontalTile(painter, gateway, gx, gy, gatewayW, { dashed: true });
    }
  };

  const drawGatewayRows = (top: number): number => {
    const perRow = Math.max(1, Math.floor((inner + gatewayGap) / gatewayPitch));
    let rowTop = top;
    for (let start = 0; start < diagram.gateways.length; start += perRow) {
      const shown = diagram.gateways.slice(start, start + perRow);
      const rowWidth = shown.length * gatewayPitch - gatewayGap;
      const startX = mid - rowWidth / 2;
      shown.forEach((gateway, index) => {
        drawGatewayCard(gateway, startX + index * gatewayPitch, rowTop);
      });
      rowTop += gatewayH + gatewayGap;
    }
    return rowTop - gatewayGap;
  };

  const internetTile: DiagramTile = {
    id: 'internet',
    name: 'Internet',
    caption: 'not monitored',
    typeLabel: '',
    status: '',
    health: 'unknown',
    platform: 'internet',
    navigable: false,
  };

  const drawInternetCard = (ix: number, iy: number) => {
    if (isCompact) {
      drawCompactTile(painter, internetTile, ix, iy, { dashed: true });
    } else {
      drawHorizontalTile(painter, internetTile, ix, iy, internetW, { dashed: true });
    }
  };

  if (diagram.access) {
    const accessSized = sizeGroupCard(
      diagram.access,
      isCompact ? 'compact' : 'horizontal',
      inner,
      3,
    );
    const boxX = mid - accessSized.w / 2;
    const label = diagram.internet?.label ?? '';
    const reach = Math.max(68, textWidth(label, 11, 500) + 24);
    const beside = boxX - left >= internetW + reach;
    const internetAbove = diagram.internet !== undefined && !beside;
    const roomRight = Math.floor(
      (left + inner - (boxX + accessSized.w) - GROUP_GAP + gatewayGap) / gatewayPitch,
    );
    const gatewaysAbove = diagram.gateways.length > 0 && diagram.gateways.length > roomRight;

    if (internetAbove || gatewaysAbove) {
      let tileBottom = y;
      if (gatewaysAbove) {
        tileBottom = drawGatewayRows(y);
        if (internetAbove) y = tileBottom + gatewayGap;
      }
      if (internetAbove) {
        drawInternetCard(mid - internetW / 2, y);
        tileBottom = y + internetH;
      }
      y = tileBottom + 32;
      if (internetAbove) {
        addLine(
          lines,
          [
            [mid, tileBottom],
            [mid, y],
          ],
          { arrow: true, dashed: true },
        );
        if (label) connectorLabel(labels, label, mid, (tileBottom + y) / 2);
      }
    }

    const accessBox = drawGroupCard(painter, accessSized, boxX, y);
    if (diagram.internet && beside) {
      const tileX = boxX - reach - internetW;
      const lineY = accessBox.y + accessBox.h / 2;
      drawInternetCard(tileX, lineY - internetH / 2);
      addLine(
        lines,
        [
          [tileX + internetW, lineY],
          [boxX, lineY],
        ],
        { arrow: true, dashed: true },
      );
      if (label) connectorLabel(labels, label, tileX + internetW + reach / 2, lineY - 12);
    }
    if (!gatewaysAbove && diagram.gateways.length > 0) {
      const gx = boxX + accessSized.w + GROUP_GAP;
      const gy = accessBox.y + accessBox.h / 2 - gatewayH / 2;
      diagram.gateways.forEach((gateway, index) => {
        const cardX = gx + index * gatewayPitch;
        drawGatewayCard(gateway, cardX, gy);
        besideGatewayBoxes.push({ x: cardX, y: gy, w: gatewayW, h: gatewayH });
      });
    }

    lastBottom = Math.max(lastBottom, bottomOf(accessBox));
    source = { x: mid, y: bottomOf(accessBox) };
    y = bottomOf(accessBox) + 32;
  } else if (diagram.gateways.length > 0) {
    const gwBottom = drawGatewayRows(y);
    lastBottom = Math.max(lastBottom, gwBottom);
    y = gwBottom + 32;
  }

  const accessTier = activeTier(groupTrafficTier(diagram.access));
  const accessBytes = accessTier ? groupTrafficBytes(diagram.access) : undefined;

  // Layer 2: Networks strip
  if (diagram.networks.length > 0) {
    const bandBottom = drawNetworksStrip(
      out,
      diagram.networks,
      left,
      inner,
      y,
      (network) => toneByNetwork.get(network.id) ?? 'netOther',
      liveTraffic,
    );
    if (source) {
      // Ways in combines ingress and egress traffic across Internet and LAN peers;
      // scale glow/thickness without inventing a one-way directional arrow.
      addLine(
        lines,
        [
          [source.x, source.y],
          [mid, y],
        ],
        {
          arrow: !accessTier,
          activity: accessTier,
          flowBytes: accessBytes,
          bidirectional: true,
        },
      );
      if (besideGatewayBoxes.length > 0) {
        const joinY = source.y + Math.round((y - source.y) / 2);
        besideGatewayBoxes.forEach((gwBox) => {
          addLine(
            lines,
            [
              [centreX(gwBox), bottomOf(gwBox)],
              [centreX(gwBox), joinY],
              [mid, joinY],
            ],
            { dashed: true },
          );
        });
      }
    }
    lastBottom = Math.max(lastBottom, bandBottom);
    source = { x: mid, y: bandBottom };
    y = bandBottom + LAYER_GAP;
  }

  // Layer 3: Architectural Host Frames & Automatic Cluster Containers
  const hostFrames = diagram.hostFrames ?? [];
  const units = partitionHostUnits(hostFrames);
  const rowsHeight = (rows: PackedUnit[][]): number =>
    rows.reduce((sum, row) => sum + Math.max(...row.map((unit) => unit.h)), 0) +
    FRAME_ROW_GAP * Math.max(0, rows.length - 1);
  const arrangeHosts = (maxColumns: number): { rows: PackedUnit[][]; height: number } => {
    const plainUnits = units.map((unit) =>
      sizeLayoutUnit(unit, options.density, inner, liveTraffic, maxColumns),
    );
    const plainRows: PackedUnit[][] = packIntoRows(plainUnits, inner, GROUP_GAP);
    const stackedUnits = stackShortUnits(plainUnits, inner, options.density);
    const stackedRows =
      stackedUnits === plainUnits ? plainRows : packIntoRows(stackedUnits, inner, GROUP_GAP);
    // Columns are kept only where they make the hosts shorter on the page.
    const rows = rowsHeight(stackedRows) < rowsHeight(plainRows) ? stackedRows : plainRows;
    return { rows, height: rowsHeight(rows) };
  };
  // So is a wider full host.
  const usualHosts = arrangeHosts(HOST_NAMED_COLUMNS);
  const wideHosts = arrangeHosts(HOST_WIDE_COLUMNS);
  const unitRows = wideHosts.height < usualHosts.height ? wideHosts.rows : usualHosts.rows;
  const placedUnits: Box[][] = [];
  const placedDrops: HostDropTarget[][] = [];
  let rowTop = y;

  const hostDrop = (
    box: Box,
    frame: DiagramHostFrame,
    extra: Pick<HostDropTarget, 'sideRailX'> = {},
  ): HostDropTarget => {
    const tier = activeTier(hostUplinkTier(frame));
    const flowBytes = tier ? hostUplinkBytes(frame) : undefined;
    const direction = tier ? hostUplinkDirection(frame) : undefined;
    return {
      box,
      frame,
      tier,
      ...(flowBytes !== undefined ? { flowBytes } : {}),
      ...(direction !== undefined ? { direction } : {}),
      ...extra,
    };
  };

  for (const row of unitRows) {
    const totalW = row.reduce((sum, entry) => sum + entry.w, 0) + GROUP_GAP * (row.length - 1);
    let x = left + Math.max(0, (inner - totalW) / 2);
    const boxes: Box[] = [];
    const drops: HostDropTarget[] = [];
    for (const entry of row) {
      if (entry.kind === 'cluster') {
        const result = drawClusterUnit(painter, entry, x, rowTop, activeTier);
        boxes.push(result.box);
        drops.push(...result.drops);
      } else if (entry.kind === 'column') {
        const railX = x + 5;
        const cardX = x + COLUMN_RAIL_W;
        let cardTop = rowTop;
        const columnDrops = entry.children.map((child) => {
          const box = drawHostFrame(painter, child, cardX, cardTop, false);
          cardTop += child.h + COLUMN_GAP;
          return hostDrop(box, child.frame, { sideRailX: railX });
        });
        boxes.push({ x: cardX, y: rowTop, w: entry.w - COLUMN_RAIL_W, h: entry.h });
        drops.push(...columnDrops);
      } else {
        const box = drawHostFrame(painter, entry.sized, x, rowTop, false);
        const drop = hostDrop(box, entry.sized.frame);
        boxes.push(box);
        drops.push(drop);
      }
      x += entry.w + GROUP_GAP;
    }
    placedUnits.push(boxes);
    placedDrops.push(drops);
    const rowBottom = Math.max(...boxes.map(bottomOf));
    lastBottom = Math.max(lastBottom, rowBottom);
    rowTop = rowBottom + FRAME_ROW_GAP;
  }

  const singleHostRow = placedUnits.length === 1;
  const leftRail = margin + GUTTER / 2;

  const columnEntryY = (box: Box): number => box.y + hostHeaderH(options.density) / 2;

  const drawHostDrop = (drop: HostDropTarget, busY: number) => {
    const { box, frame, tier, flowBytes, direction, clusterLeftRailX, sideRailX } = drop;
    const speed = frame.linkSpeedMbps ?? frame.host.linkSpeedMbps;
    const strokeWidth = strokeWidthForLinkSpeed(speed);
    const utilPct = frame.host.linkUtilizationPercent;
    const saturated = utilPct !== undefined && utilPct >= MAP_LINK_SATURATED_PERCENT;
    const hostTone = hostSingleNetworkTone(frame, diagram.networks.length, painter.toneFor);
    const tone: MapTone | MapHealth = saturated ? 'attention' : (hostTone ?? 'accent');
    const pillText =
      saturated && speed !== undefined && speed > 0
        ? `${formatMapLinkSpeed(speed)} · ${Math.round(utilPct)}%`
        : saturated
          ? `${Math.round(utilPct)}%`
          : speed !== undefined && speed > 0
            ? formatMapLinkSpeed(speed)
            : undefined;
    const pillFill: MapTone | MapHealth = saturated ? 'attention' : 'muted';
    const outbound = Boolean(tier && direction === 'out');
    const balanced = Boolean(tier && direction === 'both');
    const draw = (points: Array<[number, number]>) =>
      addLine(lines, outbound ? [...points].reverse() : points, {
        tone,
        arrow: !balanced,
        activity: tier,
        flowBytes,
        bidirectional: balanced,
        strokeWidth,
      });

    if (sideRailX !== undefined) {
      // The column's rail is drawn once, as structure. Each card takes only
      // the short step across from it, beside its name.
      const entryY = columnEntryY(box);
      draw([
        [sideRailX, entryY],
        [box.x, entryY],
      ]);
      return;
    }

    if (clusterLeftRailX !== undefined) {
      const turnY = box.y - 12;
      draw([
        [clusterLeftRailX, busY],
        [clusterLeftRailX, turnY],
        [centreX(box), turnY],
        [centreX(box), box.y],
      ]);
      if (pillText) {
        connectorLabel(labels, pillText, centreX(box), turnY, 10, pillFill);
      }
      return;
    }

    draw([
      [centreX(box), busY],
      [centreX(box), box.y],
    ]);
    if (pillText) {
      connectorLabel(labels, pillText, centreX(box), busY + 13, 10, pillFill);
    }
  };

  const dropBusXs = (drops: HostDropTarget[]): number[] =>
    drops.map((drop) => drop.sideRailX ?? drop.clusterLeftRailX ?? centreX(drop.box));

  if (source && placedUnits.length > 0) {
    // One row hangs off one bus. Rows that wrap hang off a trunk down the
    // left edge, each from its own branch.
    const firstBus = placedUnits[0][0].y - BUS_DROP;
    const lastBus = placedUnits[placedUnits.length - 1][0].y - BUS_DROP;
    addLine(
      lines,
      [
        [source.x, source.y],
        [source.x, firstBus],
      ],
      { tone: TRUNK_TONE },
    );
    placedUnits.forEach((unitsRow, rowIndex) => {
      const drops = placedDrops[rowIndex];
      const busY = unitsRow[0].y - BUS_DROP;
      const xs = dropBusXs(drops);
      const feedX = rowIndex === 0 ? source!.x : leftRail;
      const busLeft = singleHostRow ? Math.min(feedX, ...xs) : leftRail;
      const busRight = Math.max(feedX, ...xs);
      if (busLeft < busRight) {
        addLine(
          lines,
          [
            [busLeft, busY],
            [busRight, busY],
          ],
          { tone: TRUNK_TONE },
        );
      }
      const railEnds = new Map<number, number>();
      for (const drop of drops) {
        if (drop.sideRailX === undefined) continue;
        railEnds.set(
          drop.sideRailX,
          Math.max(railEnds.get(drop.sideRailX) ?? busY, columnEntryY(drop.box)),
        );
      }
      railEnds.forEach((endY, railX) =>
        addLine(
          lines,
          [
            [railX, busY],
            [railX, endY],
          ],
          { tone: TRUNK_TONE },
        ),
      );
      drops.forEach((drop) => drawHostDrop(drop, busY));
    });
    if (!singleHostRow) {
      addLine(
        lines,
        [
          [leftRail, firstBus],
          [leftRail, lastBus],
        ],
        { tone: TRUNK_TONE },
      );
    }
  }

  const hostsBottom = placedUnits.length > 0 ? rowTop - FRAME_ROW_GAP : y - LAYER_GAP;
  y = placedUnits.length > 0 ? hostsBottom + LOWER_ROW_GAP : y;

  // Layer 4: Bottom shared row (Shared Storage, Backups, Checks)
  const lowerGroups = [diagram.sharedStorage, diagram.backups, diagram.checks].filter(
    (group): group is DiagramGroup => group !== undefined && group.tiles.length > 0,
  );
  const lowerTiers = lowerGroups.map((group) => activeTier(groupTrafficTier(group)));
  const anyLowerTier = maxTrafficTier(...lowerTiers);

  if (lowerGroups.length > 0) {
    const sizedLower = lowerGroups.map((group) => {
      // A handful of checks are written out even in Compact: a row of
      // identical marks says only how many there are.
      const marksOnly = isCompact && group.tiles.length > CHECK_NAMES_LIMIT;
      const mode = group.key === 'checks' ? (marksOnly ? 'compact' : 'horizontal') : 'storage';
      return sizeGroupCard(group, mode, inner, 2);
    });
    const lowerRows = packIntoRows(sizedLower, inner, GROUP_GAP);
    let lowerBoxes: Box[] = [];
    let top = y;
    for (const row of lowerRows) {
      const totalW = row.reduce((sum, entry) => sum + entry.w, 0) + GROUP_GAP * (row.length - 1);
      let x = left + Math.max(0, (inner - totalW) / 2);
      const boxes: Box[] = [];
      for (const entry of row) {
        boxes.push(drawGroupCard(painter, entry, x, top));
        x += entry.w + GROUP_GAP;
      }
      lowerBoxes = [...lowerBoxes, ...boxes];
      top = Math.max(...boxes.map(bottomOf)) + 32;
    }
    const lowerBottom = top - 32;
    lastBottom = Math.max(lastBottom, lowerBottom);
    const targets = lowerBoxes.filter((box) => box.y === y);

    // Backups and Checks are not wired to the hosts. A line from every host
    // to both said nothing about any one of them, and with the bus above it
    // boxed the row in. Their card headers say what they are.
    if (placedUnits.length === 0 && source && targets.length > 0) {
      // Checks-only and similar estates: no host frames, so the lower row
      // hangs straight off the network.
      const busY = targets[0].y - 18;
      addLine(
        lines,
        [
          [source.x, source.y],
          [source.x, busY],
        ],
        { activity: anyLowerTier },
      );
      const xs = [...targets.map(centreX), source.x];
      const activeXs = targets
        .map((box, index) => (lowerTiers[index] ? centreX(box) : undefined))
        .filter((value): value is number => value !== undefined);
      drawHorizontalBus(
        lines,
        Math.min(...xs),
        Math.max(...xs),
        busY,
        source.x,
        activeXs,
        anyLowerTier,
      );
      targets.forEach((box, index) => {
        addLine(
          lines,
          [
            [centreX(box), busY],
            [centreX(box), box.y],
          ],
          { arrow: true, activity: lowerTiers[index] },
        );
      });
    }

    y = lowerBottom + LAYER_GAP;
  } else if (placedUnits.length > 0) {
    y = hostsBottom + LAYER_GAP;
  }

  // Wire stated connections onto drawn hits so hover arcs, rings, and labels work identically
  const drawn = new Map(
    out.hits.flatMap((node) => (node.kind === 'hit' ? [[node.hit.id, node.hit] as const] : [])),
  );
  for (const link of diagram.hostLinks ?? diagram.links) {
    const from = drawn.get(link.fromId);
    const to = drawn.get(link.toId);
    if (!from || !to) continue;
    for (const [end, other] of [
      [from, to],
      [to, from],
    ] as const) {
      if (!end.linked?.includes(other.id)) end.linked = [...(end.linked ?? []), other.id];
      if (link.label && !end.linkLabels?.[other.id]) {
        end.linkLabels = { ...(end.linkLabels ?? {}), [other.id]: link.label };
      }
    }
  }

  // Leave room for the focus outline even if the map ends at an empty host header.
  if (!options.header && placedUnits.length) {
    lastBottom = Math.max(lastBottom, hostsBottom + GUTTER / 2);
  }
  const height = drawPosterFooter(out, options.header, margin, width, lastBottom);
  return {
    width,
    height: Math.ceil(height),
    nodes: [...lines, ...out.nodes, ...labels, ...(out.inspects ?? []), ...out.hits],
  };
}
