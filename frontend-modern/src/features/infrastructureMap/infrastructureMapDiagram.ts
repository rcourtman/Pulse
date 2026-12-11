import { estimateTextWidth, formatCompactSpeed } from '@/utils/format';
import {
  formatLiveActivitySubtitle,
  layoutHostDiagram,
  measureHostDiagram,
  strokeWidthForLinkSpeed,
  tileActivityTier,
} from './infrastructureMapHostDiagram';
import {
  drawPosterFooter,
  drawPosterHeader,
  fitMapName,
  fitMapText,
  mapHitMeta,
  tagMapNodesSince,
  wrapMapText,
  type MapCursor,
  type MapInspectTarget,
  type MapLayoutMode,
  type MapLayoutOptions,
  type MapNetworkTone,
  type MapScene,
  type MapTone,
  type SceneNode,
} from './infrastructureMapLayout';
import type { MapTrafficTier } from './infrastructureMapModel';
import {
  DIAGRAM_MAX_NETWORKS,
  type DiagramGroup,
  type DiagramNetwork,
  type DiagramTile,
  type ServiceDiagram,
} from './infrastructureMapServices';

/**
 * Lays the service diagram out in layers that read from the top down: the
 * Internet, the ways in, the networks, what runs (one box per purpose), then
 * storage and backups, then hardware. Connectors run between layers, never
 * between single tiles, so the picture stays readable at any size and every
 * line states something Pulse knows. A connection between two tiles is said
 * under the tile and on its hover, and each tile carries which tiles it is
 * joined to, so the page can mark them while one is pointed at.
 *
 * The boxes are drawn the way the rest of the product draws a section: a
 * bordered card with a small uppercase header strip and its count, in the
 * theme's own colours.
 */

interface Metrics {
  tileW: number;
  tileH: number;
  icon: number;
  gap: number;
  pad: number;
  named: boolean;
  /** How many lines a name may take. */
  nameLines: 1 | 2;
}

const NAME_LINE = 13;
const NAMED: Metrics = {
  tileW: 92,
  tileH: 72,
  icon: 34,
  gap: 4,
  pad: 8,
  named: true,
  nameLines: 1,
};
// A little wider and one line of text taller, so a name is written out where
// one line would cut it short and leave the rest to hover: the saved image,
// a phone, and the page where the map has the height for it
// (`fitServiceDiagram`, which tries wider one-line tiles first).
const NAMED_WRAPPED: Metrics = {
  ...NAMED,
  tileW: 104,
  tileH: NAMED.tileH + NAME_LINE,
  nameLines: 2,
};
const COMPACT: Metrics = {
  tileW: 40,
  tileH: 40,
  icon: 29,
  gap: 4,
  pad: 8,
  named: false,
  nameLines: 1,
};

const HEADER = 26;
const CARD_RADIUS = 6;
const GROUP_GAP = 16;
const LAYER_GAP = 32;
const ROW_GAP = 32;
const BUS_DROP = 18;
const GUTTER = 16;
const PILL_HEIGHT = 24;
const MAX_COLUMNS = 8;
const MIN_WIDTH = 300;
const NETWORK_TONES: readonly MapNetworkTone[] = ['net0', 'net1', 'net2', 'net3', 'net4', 'net5'];
const LOWER_LABEL: Record<string, string> = {
  storage: 'disks and volumes',
  backups: 'backups',
  hardware: 'runs on',
};
// Fitting to a screen: how much wider than the screen the drawing may be laid
// out before it is scaled down, in how many tries, and how small it may get.
const FIT_MAX_STRETCH = 3;
const FIT_STEPS = 24;
const FIT_MIN_SCALE = 0.3;
/** Below this, names are too small to read and icons alone say more. */
export const MAP_READABLE_SCALE = 0.62;

const labelWidth = (text: string, size: number): number =>
  estimateTextWidth(text, { fontPx: size });

// Two letters that stand for a name with no logo: the initials of its first
// two words, or its first two letters when it is one word.
const lettersOf = (name: string): string => {
  if (name.startsWith('+')) {
    // `+1047` does not fit an icon, and its first four characters are a
    // different number.
    const folded = /^\+\d+$/.test(name) ? Number(name.slice(1)) : 0;
    return folded >= 1000 ? `+${Math.floor(folded / 1000)}k` : name.slice(0, 4);
  }
  const parts = name.split(/[^A-Za-z0-9]+/).filter(Boolean);
  if (parts.length === 0) return '?';
  if (parts.length === 1) return parts[0].slice(0, 2).replace(/^./, (first) => first.toUpperCase());
  return (parts[0][0] + parts[1][0]).toUpperCase();
};

interface Box {
  x: number;
  y: number;
  w: number;
  h: number;
}
const centreX = (box: Box): number => box.x + box.w / 2;
const bottomOf = (box: Box): number => box.y + box.h;

interface Sized {
  group: DiagramGroup;
  columns: number;
  w: number;
  h: number;
}

const headerText = (group: DiagramGroup): { title: string; count: string } => ({
  title: group.label.toUpperCase(),
  count: group.count.toLocaleString(),
});

const sizeGroup = (group: DiagramGroup, metrics: Metrics, maxWidth: number): Sized => {
  const count = group.tiles.length;
  const { title, count: total } = headerText(group);
  const titleWidth = Math.min(maxWidth, labelWidth(title, 11) + labelWidth(total, 11) + 36);
  if (count === 0) {
    return {
      group,
      columns: 1,
      w: titleWidth,
      h: HEADER + metrics.pad * 2,
    };
  }
  const pitch = metrics.tileW + metrics.gap;
  const fit = Math.max(1, Math.floor((maxWidth - metrics.pad * 2 + metrics.gap) / pitch));
  // A handful sits in one line. More than that makes a block several times
  // wider than it is tall, because the screen it has to fit on is wide and
  // every extra row of tiles pushes the rest of the map down.
  const wanted = count <= 5 ? count : Math.ceil(Math.sqrt(count * (metrics.named ? 3 : 4)));
  const most = Math.max(1, Math.min(count, fit, MAX_COLUMNS * (metrics.named ? 1 : 2), wanted));
  const rows = Math.ceil(count / most);
  // The same number of rows with the tiles shared out evenly, so the last
  // row is not left with one tile.
  const columns = Math.ceil(count / rows);
  const tilesWidth = columns * pitch - metrics.gap;
  return {
    group,
    columns,
    w: Math.max(tilesWidth + metrics.pad * 2, titleWidth),
    h: HEADER + metrics.pad + rows * (metrics.tileH + metrics.gap) - metrics.gap + metrics.pad,
  };
};

interface Painter {
  out: MapCursor;
  metrics: Metrics;
  toneFor: (segmentId: string | undefined) => MapNetworkTone | undefined;
  liveTraffic: boolean;
  /**
   * Only the size of the drawing is wanted (`measureServiceDiagram`): every
   * box is placed where it would be drawn and nothing is drawn in it. A box's
   * size is settled before it is drawn (`sizeGroup`), so nothing drawn in a
   * box may move or resize it.
   */
  sizeOnly: boolean;
}

const TRAFFIC_TIER_RANK: Record<MapTrafficTier, number> = {
  low: 1,
  medium: 2,
  high: 3,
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

const drawTile = (
  painter: Painter,
  tile: DiagramTile,
  x: number,
  y: number,
  dashed = false,
  groupKey?: string,
) => {
  if (painter.sizeOnly) return;
  const { out, metrics } = painter;
  const startIndex = out.nodes.length;
  const off = tile.health === 'off';
  const cx = x + metrics.tileW / 2;
  // What stands for several things, or for something Pulse does not monitor,
  // has one line of text and no page of its own.
  const real = tile.navigable;
  if (dashed) {
    out.nodes.push({
      kind: 'rect',
      x,
      y,
      w: metrics.tileW,
      h: metrics.tileH,
      r: CARD_RADIUS,
      fill: 'none',
      stroke: 'border',
      dashed: true,
    });
  } else if (painter.liveTraffic && tileActivityTier(tile)) {
    out.nodes.push({
      kind: 'rect',
      x,
      y,
      w: metrics.tileW,
      h: metrics.tileH,
      r: CARD_RADIUS,
      fill: 'none',
      activity: tileActivityTier(tile)!,
    });
  }
  const iconY = metrics.named ? y + 7 : y + (metrics.tileH - metrics.icon) / 2;
  if (tile.platform) {
    const size = metrics.icon - 10;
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
      x: cx - metrics.icon / 2,
      y: iconY,
      size: metrics.icon,
      ...(tile.icon ? { icon: tile.icon } : {}),
      letters: lettersOf(tile.name),
      ...(off ? { dim: true } : {}),
    });
  }
  if (metrics.named) {
    const name = real || dashed ? tile.name : tile.caption;
    const nameLines =
      metrics.nameLines === 2
        ? wrapMapText(name, metrics.tileW - 6, 12, 500)
        : [fitMapName(name, metrics.tileW - 6, 12, 500)];
    nameLines.forEach((text, index) => {
      out.nodes.push({
        kind: 'text',
        x: cx,
        y: y + 53 + index * NAME_LINE,
        text,
        size: 12,
        weight: 500,
        fill: off ? 'muted' : 'text',
        anchor: 'middle',
        ...(off ? { dim: true } : {}),
      });
    });
    if (real || dashed) {
      const liveSpeed =
        painter.liveTraffic && tileActivityTier(tile) && !tile.hasConnectionCaption
          ? formatLiveActivitySubtitle(tile, metrics.tileW - 6)
          : undefined;
      out.nodes.push({
        kind: 'text',
        x: cx,
        // The caption follows the name's last line.
        y: y + 66 + (nameLines.length - 1) * NAME_LINE,
        text: liveSpeed ?? fitMapName(tile.caption, metrics.tileW - 6, 10, 400),
        size: 10,
        weight: liveSpeed ? 500 : 400,
        fill: liveSpeed ? 'accent' : 'muted',
        anchor: 'middle',
        ...(off && !liveSpeed ? { dim: true } : {}),
      });
    }
  }
  const tone = painter.toneFor(tile.segmentId);
  if (tone) {
    out.nodes.push({
      kind: 'rect',
      x: metrics.named ? x + 4 : x + 1.5,
      y: y + 6,
      w: 3,
      h: 10,
      r: 1.5,
      fill: tone,
    });
  }
  // A dashed tile is a place, not a thing: only one with something to say
  // about its connections can be pointed at.
  if (dashed && !tile.links?.length) {
    tagMapNodesSince(out.nodes, startIndex, tile.id);
    return;
  }
  if (real) {
    // Elevated load top heat strip (matching By host thresholds: >=75% CPU/mem or >=75°C).
    if (!off) {
      const heatCritical =
        (tile.cpu !== undefined && tile.cpu >= 90) ||
        (tile.memory !== undefined && tile.memory >= 90) ||
        (tile.temperatureC !== undefined && tile.temperatureC >= 85);
      const heatAttention =
        !heatCritical &&
        ((tile.cpu !== undefined && tile.cpu >= 75) ||
          (tile.memory !== undefined && tile.memory >= 75) ||
          (tile.temperatureC !== undefined && tile.temperatureC >= 75));
      if (heatCritical || heatAttention) {
        const stripW = Math.max(12, metrics.tileW - 16);
        out.nodes.push({
          kind: 'rect',
          x: x + (metrics.tileW - stripW) / 2,
          y: y + 1.5,
          w: stripW,
          h: 2.5,
          r: 1.25,
          fill: heatCritical ? 'critical' : 'attention',
        });
      }
    }
    // Inline storage/backup usage progress bar at the foot of pool tiles.
    if (tile.usedPercent !== undefined) {
      const pct = Math.max(0, Math.min(100, tile.usedPercent));
      const trackW = Math.max(16, metrics.tileW - 12);
      const barX = x + (metrics.tileW - trackW) / 2;
      const barY = y + metrics.tileH - 4;
      const fillTone = pct >= 90 ? 'critical' : pct >= 75 ? 'attention' : 'ok';
      out.nodes.push({
        kind: 'rect',
        x: barX,
        y: barY,
        w: trackW,
        h: 3,
        r: 1.5,
        fill: 'border',
        opacity: 0.6,
      });
      if (pct > 0) {
        out.nodes.push({
          kind: 'rect',
          x: barX,
          y: barY,
          w: Math.max(3, (trackW * pct) / 100),
          h: 3,
          r: 1.5,
          fill: fillTone,
        });
      }
    }
    // The status dot sits on the icon's corner, ringed in the card's colour,
    // the way a badge sits on an avatar.
    const dotX = cx + metrics.icon / 2 - 1;
    const dotY = iconY + 1;
    out.nodes.push({ kind: 'rect', x: dotX - 6, y: dotY - 6, w: 12, h: 12, r: 6, fill: 'surface' });
    out.nodes.push({ kind: 'dot', x: dotX, y: dotY, r: 4, health: tile.health });
  }
  tagMapNodesSince(out.nodes, startIndex, tile.id);
  const inspectTarget: MapInspectTarget | undefined =
    !real && !dashed && groupKey
      ? tile.id === 'other:off'
        ? { kind: 'group', groupKey: 'other', initialFilter: 'off' }
        : tile.id.endsWith(':more')
          ? { kind: 'group', groupKey }
          : undefined
      : undefined;
  const segmentIds = tile.segmentIds?.length
    ? tile.segmentIds
    : tile.segmentId
      ? [tile.segmentId]
      : undefined;
  out.hits.push({
    kind: 'hit',
    x,
    y,
    w: metrics.tileW,
    h: metrics.tileH,
    r: 4,
    hit: {
      id: tile.id,
      name: tile.name,
      meta: real
        ? [mapHitMeta(tile.typeLabel, tile.status, tile.health), tile.caption]
            .filter(Boolean)
            .join(' · ')
        : dashed
          ? tile.typeLabel
          : `${tile.name.replace('+', '')} ${tile.caption}`,
      health: tile.health,
      ...(tile.platformBadge ? { platformBadge: tile.platformBadge } : {}),
      ...(tile.hostName ? { hostName: tile.hostName } : {}),
      ...(tile.attentionReasons?.length ? { attentionReasons: tile.attentionReasons } : {}),
      ...(tile.attentionPill ? { attentionPill: tile.attentionPill } : {}),
      cpu: tile.cpu,
      memory: tile.memory,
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
      ...(segmentIds ? { segmentIds } : {}),
      address: tile.address,
      detail: tile.detail,
      navigable: real,
      ...(tile.links?.length ? { links: tile.links } : {}),
      ...(tile.checkAddress ? { checkAddress: tile.checkAddress } : {}),
      ...(inspectTarget ? { inspectTarget } : {}),
    },
  });
};

// A section card: border, header strip, uppercase label and count, as a
// table section is drawn elsewhere in the product.
const drawGroup = (painter: Painter, sized: Sized, x: number, y: number): Box => {
  if (painter.sizeOnly) return { x, y, w: sized.w, h: sized.h };
  const { out, metrics } = painter;
  out.nodes.push({
    kind: 'rect',
    x,
    y,
    w: sized.w,
    h: sized.h,
    r: CARD_RADIUS,
    fill: 'surface',
    stroke: 'border',
  });
  // The strip is rounded with the card at the top and square where it meets
  // the body, so it is drawn as a rounded piece with its lower half squared.
  out.nodes.push({
    kind: 'rect',
    x: x + 0.5,
    y: y + 0.5,
    w: sized.w - 1,
    h: HEADER - 0.5,
    r: CARD_RADIUS - 0.5,
    fill: 'surfaceAlt',
  });
  out.nodes.push({
    kind: 'rect',
    x: x + 0.5,
    y: y + HEADER / 2,
    w: sized.w - 1,
    h: HEADER / 2,
    r: 0,
    fill: 'surfaceAlt',
  });
  out.nodes.push({ kind: 'rect', x, y: y + HEADER, w: sized.w, h: 1, r: 0, fill: 'border' });
  const { title, count } = headerText(sized.group);
  const fitted = fitMapText(title, sized.w - 24 - labelWidth(count, 11) - 8, 11, 600);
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
    // Tracked-out capitals run wider than the plain estimate.
    x: x + 10 + labelWidth(fitted, 11) + fitted.length * 0.6 + 8,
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
    w: sized.w,
    h: HEADER,
    r: CARD_RADIUS,
    label: `Inspect ${sized.group.label} (${count})`,
    target: { kind: 'group', groupKey: sized.group.key },
  });
  const pitchX = metrics.tileW + metrics.gap;
  const pitchY = metrics.tileH + metrics.gap;
  const tilesWidth = sized.columns * pitchX - metrics.gap;
  const left = x + (sized.w - tilesWidth) / 2;
  sized.group.tiles.forEach((tile, index) => {
    drawTile(
      painter,
      tile,
      left + (index % sized.columns) * pitchX,
      y + HEADER + metrics.pad + Math.floor(index / sized.columns) * pitchY,
      false,
      sized.group.key,
    );
  });
  return { x, y, w: sized.w, h: sized.h };
};

const fillRows = (sized: Sized[], width: number): Sized[][] => {
  const rows: Sized[][] = [];
  let row: Sized[] = [];
  let used = 0;
  for (const entry of sized) {
    const next = used === 0 ? entry.w : used + GROUP_GAP + entry.w;
    if (row.length > 0 && next > width) {
      rows.push(row);
      row = [entry];
      used = entry.w;
    } else {
      row.push(entry);
      used = next;
    }
  }
  if (row.length > 0) rows.push(row);
  return rows;
};

// Groups in reading order, as many to a row as fit. When they need several
// rows the rows are evened out, so the last one is not left with a single box.
const packRows = (sized: Sized[], width: number): Sized[][] => {
  const rows = fillRows(sized, width);
  if (rows.length < 2) return rows;
  let low = Math.max(...sized.map((entry) => entry.w));
  let high = width;
  while (high - low > 4) {
    const middle = (low + high) / 2;
    if (fillRows(sized, middle).length <= rows.length) high = middle;
    else low = middle;
  }
  return fillRows(sized, high);
};

const placeRow = (
  painter: Painter,
  row: Sized[],
  left: number,
  width: number,
  y: number,
): Box[] => {
  const total = row.reduce((sum, entry) => sum + entry.w, 0) + GROUP_GAP * (row.length - 1);
  let x = left + Math.max(0, (width - total) / 2);
  return row.map((entry) => {
    const box = drawGroup(painter, entry, x, y);
    x += entry.w + GROUP_GAP;
    return box;
  });
};

const line = (
  lines: SceneNode[],
  points: Array<[number, number]>,
  options: {
    arrow?: boolean;
    dashed?: boolean;
    activity?: MapTrafficTier;
    bidirectional?: boolean;
    strokeWidth?: number;
  } = {},
) => {
  lines.push({
    kind: 'line',
    points,
    tone: 'accent',
    ...(options.strokeWidth !== undefined ? { strokeWidth: options.strokeWidth } : {}),
    ...(options.arrow ? { arrow: true } : {}),
    ...(options.dashed ? { dashed: true } : {}),
    ...(options.activity && !options.dashed ? { activity: options.activity } : {}),
    ...(options.activity && !options.dashed && options.bidirectional
      ? { bidirectional: true }
      : {}),
  });
};

const maxLinkSpeedMbps = (items: ReadonlyArray<{ linkSpeedMbps?: number }>): number | undefined => {
  let maxSpeed: number | undefined;
  for (const item of items) {
    if (item.linkSpeedMbps !== undefined && item.linkSpeedMbps > 0) {
      maxSpeed =
        maxSpeed === undefined ? item.linkSpeedMbps : Math.max(maxSpeed, item.linkSpeedMbps);
    }
  }
  return maxSpeed;
};

// Draws a horizontal bus segment, splitting out only the sub-range that feeds
// active targets so idle branches stay calm and flow moves outward from feedX.
const drawHorizontalBus = (
  lines: SceneNode[],
  leftX: number,
  rightX: number,
  busY: number,
  feedX: number,
  activeXs: number[],
  activity: MapTrafficTier | undefined,
) => {
  if (!activity || activeXs.length === 0 || leftX >= rightX) {
    line(lines, [
      [leftX, busY],
      [rightX, busY],
    ]);
    return;
  }
  const activeMin = Math.max(leftX, Math.min(feedX, ...activeXs));
  const activeMax = Math.min(rightX, Math.max(feedX, ...activeXs));
  if (leftX < activeMin) {
    line(lines, [
      [leftX, busY],
      [activeMin, busY],
    ]);
  }
  if (activeMin < feedX) {
    line(
      lines,
      [
        [feedX, busY],
        [activeMin, busY],
      ],
      { activity, bidirectional: true },
    );
  }
  if (feedX < activeMax) {
    line(
      lines,
      [
        [feedX, busY],
        [activeMax, busY],
      ],
      { activity, bidirectional: true },
    );
  }
  if (activeMax < rightX) {
    line(lines, [
      [activeMax, busY],
      [rightX, busY],
    ]);
  }
};

const connectorLabel = (labels: SceneNode[], text: string, x: number, y: number) => {
  const w = labelWidth(text, 11) + 12;
  labels.push({ kind: 'rect', x: x - w / 2, y: y - 8, w, h: 16, r: 4, fill: 'surface' });
  labels.push({
    kind: 'text',
    x,
    y: y + 4,
    text,
    size: 11,
    weight: 400,
    fill: 'muted',
    anchor: 'middle',
  });
};

// A Proxmox bridge counts what is plugged into it, since a guest there may
// report no address at all. Its detail is the subnet it carries, or whose
// bridge it is when two clusters both have a `vmbr0`.
const networkText = (network: DiagramNetwork): string => {
  const base =
    network.kind === 'bridge'
      ? [network.label, network.detail, `${network.memberCount.toLocaleString()} connected`]
          .filter(Boolean)
          .join(' · ')
      : `${network.label} · ${network.memberCount.toLocaleString()} ${
          network.memberCount === 1 ? 'address' : 'addresses'
        }`;
  if (network.trafficTier && network.netTotalBytes !== undefined) {
    return `${base} · ${formatCompactSpeed(network.netTotalBytes)}/s`;
  }
  return base;
};

// One pill per network, centred and wrapped. Returns the bottom of the row.
const drawNetworks = (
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
    // Cut by the measure the pill is sized with, so a long label ends in an
    // ellipsis inside the row and never makes a pill wider than the drawing.
    const text = fitMapText(networkText(network), width - 36, 12, 600);
    return {
      text,
      tone: toneOf(network),
      w: labelWidth(text, 12) + 36,
      label: `Inspect network ${network.label}`,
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
      w: labelWidth(text, 12) + 36,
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
    let x = left + (width - total) / 2;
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

export function layoutServiceDiagram(diagram: ServiceDiagram, options: MapLayoutOptions): MapScene {
  if (options.layoutMode === 'hosts') {
    return layoutHostDiagram(diagram, options);
  }
  return placeServiceDiagram(diagram, options, false);
}

/**
 * How large `layoutServiceDiagram` would draw the diagram, without drawing it.
 * Fitting the map to a window tries dozens of widths and reads only the size
 * of each (`fitServiceDiagram`). The boxes are placed by the same code either
 * way, so the two cannot disagree.
 */
export function measureServiceDiagram(
  diagram: ServiceDiagram,
  options: MapLayoutOptions,
): { width: number; height: number } {
  if (options.layoutMode === 'hosts') {
    return measureHostDiagram(diagram, options);
  }
  const { width, height } = placeServiceDiagram(diagram, options, true);
  return { width, height };
}

function placeServiceDiagram(
  diagram: ServiceDiagram,
  options: MapLayoutOptions,
  sizeOnly: boolean,
): MapScene {
  const named = options.wrapNames ? NAMED_WRAPPED : NAMED;
  const metrics =
    options.density === 'marks'
      ? COMPACT
      : { ...named, tileW: Math.max(named.tileW, Math.round(options.nameWidth ?? 0)) };
  const margin = options.header ? 28 : 0;
  const width = Math.max(MIN_WIDTH + margin * 2, Math.floor(options.width));
  const left = margin + GUTTER;
  const inner = width - (margin + GUTTER) * 2;
  const out: MapCursor = { nodes: [], hits: [], inspects: [] };
  const lines: SceneNode[] = [];
  const labels: SceneNode[] = [];
  const mid = width / 2;

  // Only a network with a pill has a colour. A tile on any other network is
  // left unmarked, so a recycled colour never claims two networks are one.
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
  const painter: Painter = {
    out,
    metrics,
    // With one network every tile is on it, so the mark would say nothing.
    toneFor: (segmentId) =>
      diagram.networks.length > 1 && segmentId ? toneByNetwork.get(segmentId) : undefined,
    liveTraffic,
    sizeOnly,
  };

  let y = drawPosterHeader(out, options.header, margin, width - margin * 2);
  /** Where the next layer's connector starts: the bottom of the layer above. */
  let source: { x: number; y: number } | null = null;

  // A gateway that machines name in their route tables. No line is drawn to
  // it: which machines use it is said on its hover, and a line from each
  // would cross the whole map.
  const gatewayPitch = metrics.tileW + metrics.gap;
  const drawGateways = (tiles: DiagramTile[], x: number, top: number) => {
    tiles.forEach((gateway, index) => {
      drawTile(painter, gateway, x + index * gatewayPitch, top, true);
    });
  };
  // Every gateway, centred on the map: as many to a row as the width holds, on
  // as many rows as that takes. None is left out because a narrow window has
  // room for one. Returns where the last row ends.
  const drawGatewayRows = (top: number): number => {
    const perRow = Math.max(1, Math.floor((inner + metrics.gap) / gatewayPitch));
    let rowTop = top;
    for (let start = 0; start < diagram.gateways.length; start += perRow) {
      const shown = diagram.gateways.slice(start, start + perRow);
      drawGateways(shown, mid - (shown.length * gatewayPitch - metrics.gap) / 2, rowTop);
      rowTop += metrics.tileH + metrics.gap;
    }
    return rowTop - metrics.gap;
  };

  if (diagram.access) {
    const sized = sizeGroup(diagram.access, metrics, inner);
    const boxX = mid - sized.w / 2;
    const internet: DiagramTile = {
      id: 'internet',
      name: 'Internet',
      caption: 'not monitored',
      typeLabel: '',
      status: '',
      health: 'unknown',
      platform: 'internet',
      navigable: false,
    };
    const label = diagram.internet?.label ?? '';
    // The Internet sits beside the ways in when there is room, so the map
    // spends its height on what runs. Gateways take the other side.
    const reach = Math.max(72, labelWidth(label, 11) + 28);
    const beside = boxX - left >= metrics.tileW + reach;
    const internetAbove = diagram.internet !== undefined && !beside;
    const roomRight = Math.floor(
      (left + inner - (boxX + sized.w) - GROUP_GAP + metrics.gap) / gatewayPitch,
    );
    const gatewaysAbove = diagram.gateways.length > 0 && diagram.gateways.length > roomRight;
    if (internetAbove || gatewaysAbove) {
      // Where the last row drawn above the box ends.
      let tileBottom = y;
      if (gatewaysAbove) {
        // Gateways always centre cleanly in their own row(s) above the Internet
        // icon, so the top icons never lean right on narrow viewports.
        tileBottom = drawGatewayRows(y);
        if (internetAbove) y = tileBottom + metrics.gap;
      }
      if (internetAbove) {
        drawTile(painter, internet, mid - metrics.tileW / 2, y, true);
        tileBottom = y + metrics.tileH;
      }
      y = tileBottom + LAYER_GAP;
      if (internetAbove) {
        line(
          lines,
          [
            [mid, tileBottom],
            [mid, y],
          ],
          { arrow: true, dashed: true },
        );
        connectorLabel(labels, label, mid, (tileBottom + y) / 2);
      }
    }
    const box = drawGroup(painter, sized, boxX, y);
    if (diagram.internet && beside) {
      const tileX = boxX - reach - metrics.tileW;
      const lineY = box.y + box.h / 2;
      drawTile(painter, internet, tileX, lineY - metrics.tileH / 2, true);
      line(
        lines,
        [
          [tileX + metrics.tileW, lineY],
          [boxX, lineY],
        ],
        { arrow: true, dashed: true },
      );
      connectorLabel(labels, label, tileX + metrics.tileW + reach / 2, lineY - 12);
    }
    if (!gatewaysAbove) {
      drawGateways(
        diagram.gateways,
        boxX + sized.w + GROUP_GAP,
        box.y + box.h / 2 - metrics.tileH / 2,
      );
    }
    source = { x: mid, y: bottomOf(box) };
    y = bottomOf(box) + LAYER_GAP;
  } else if (diagram.gateways.length > 0) {
    // No ways in to sit beside: the gateways are the top of the map.
    y = drawGatewayRows(y) + LAYER_GAP;
  }

  const accessTier = activeTier(groupTrafficTier(diagram.access));

  const networkMaxSpeed = maxLinkSpeedMbps(diagram.networks);
  const networkStrokeWidth =
    networkMaxSpeed !== undefined ? strokeWidthForLinkSpeed(networkMaxSpeed) : undefined;

  if (diagram.networks.length > 0) {
    const bandBottom = drawNetworks(
      out,
      diagram.networks,
      left,
      inner,
      y,
      (network) => toneByNetwork.get(network.id) ?? 'netOther',
      liveTraffic,
    );
    if (source) {
      line(
        lines,
        [
          [source.x, source.y],
          [mid, y],
        ],
        {
          arrow: !accessTier,
          activity: accessTier,
          bidirectional: true,
          ...(networkStrokeWidth !== undefined ? { strokeWidth: networkStrokeWidth } : {}),
        },
      );
    }
    source = { x: mid, y: bandBottom };
    y = bandBottom + LAYER_GAP;
  }

  // What runs: one box per purpose, wrapped into rows.
  const rows = packRows(
    diagram.groups.map((group) => sizeGroup(group, metrics, inner)),
    inner,
  );
  const placed: Box[][] = [];
  const placedTiers: Array<Array<MapTrafficTier | undefined>> = [];
  let rowTop = y;
  for (const row of rows) {
    const boxes = placeRow(painter, row, left, inner, rowTop);
    placed.push(boxes);
    placedTiers.push(row.map((entry) => activeTier(groupTrafficTier(entry.group))));
    rowTop = Math.max(...boxes.map(bottomOf)) + ROW_GAP;
  }
  const single = placed.length === 1;
  const leftRail = margin + GUTTER / 2;
  const rightRail = width - margin - GUTTER / 2;
  const rowMaxTiers = placedTiers.map((tiers) => maxTrafficTier(...tiers));
  const allGroupsTier = maxTrafficTier(...rowMaxTiers);

  if (source && placed.length > 0) {
    if (single) {
      const boxes = placed[0];
      const tiers = placedTiers[0];
      const busY = boxes[0].y - BUS_DROP;
      line(
        lines,
        [
          [source.x, source.y],
          [source.x, busY],
        ],
        { activity: allGroupsTier, bidirectional: true },
      );
      const xs = [...boxes.map(centreX), source.x];
      const activeXs = boxes
        .map((box, index) => (tiers[index] ? centreX(box) : undefined))
        .filter((value): value is number => value !== undefined);
      drawHorizontalBus(
        lines,
        Math.min(...xs),
        Math.max(...xs),
        busY,
        source.x,
        activeXs,
        allGroupsTier,
      );
      boxes.forEach((box, index) =>
        line(
          lines,
          [
            [centreX(box), busY],
            [centreX(box), box.y],
          ],
          { arrow: !tiers[index], activity: tiers[index], bidirectional: true },
        ),
      );
    } else {
      // Several rows: a bus above each row, joined by a rail down the left edge.
      const firstBus = placed[0][0].y - BUS_DROP;
      const lastBus = placed[placed.length - 1][0].y - BUS_DROP;
      const lowerRowsTier = maxTrafficTier(...rowMaxTiers.slice(1));
      let lastActiveRow = -1;
      for (let rowIndex = 1; rowIndex < rowMaxTiers.length; rowIndex += 1) {
        if (rowMaxTiers[rowIndex]) lastActiveRow = rowIndex;
      }
      line(
        lines,
        [
          [source.x, source.y],
          [source.x, firstBus],
        ],
        { activity: allGroupsTier, bidirectional: true },
      );
      if (lastActiveRow > 0 && lowerRowsTier) {
        const activeRailBottom = placed[lastActiveRow][0].y - BUS_DROP;
        line(
          lines,
          [
            [leftRail, firstBus],
            [leftRail, activeRailBottom],
          ],
          { activity: lowerRowsTier, bidirectional: true },
        );
        if (activeRailBottom < lastBus) {
          line(lines, [
            [leftRail, activeRailBottom],
            [leftRail, lastBus],
          ]);
        }
      } else {
        line(lines, [
          [leftRail, firstBus],
          [leftRail, lastBus],
        ]);
      }
      placed.forEach((boxes, rowIndex) => {
        const tiers = placedTiers[rowIndex];
        const busY = boxes[0].y - BUS_DROP;
        const reach = busY === firstBus ? source.x : 0;
        const busRight = Math.max(reach, ...boxes.map(centreX));
        const activeXs = boxes
          .map((box, index) => (tiers[index] ? centreX(box) : undefined))
          .filter((value): value is number => value !== undefined);
        if (rowIndex === 0) {
          const row0Targets = lastActiveRow > 0 ? [leftRail, ...activeXs] : activeXs;
          drawHorizontalBus(
            lines,
            leftRail,
            busRight,
            busY,
            source.x,
            row0Targets,
            maxTrafficTier(rowMaxTiers[0], lowerRowsTier),
          );
        } else {
          drawHorizontalBus(
            lines,
            leftRail,
            busRight,
            busY,
            leftRail,
            activeXs,
            rowMaxTiers[rowIndex],
          );
        }
        boxes.forEach((box, index) =>
          line(
            lines,
            [
              [centreX(box), busY],
              [centreX(box), box.y],
            ],
            { arrow: !tiers[index], activity: tiers[index], bidirectional: true },
          ),
        );
      });
    }
  }

  const appsBottom = placed.length > 0 ? rowTop - ROW_GAP : y - LAYER_GAP;
  y = placed.length > 0 ? appsBottom + LAYER_GAP + 14 : y;

  // What everything sits on shares the bottom layer: storage, backups and
  // hardware, each reached by a connector that says what it carries.
  const lower = [diagram.storage, diagram.backups, diagram.hardware].filter(
    (group): group is DiagramGroup => group !== undefined,
  );
  const lowerTiers = lower.map((group) => activeTier(groupTrafficTier(group)));
  const anyLowerTier = maxTrafficTier(...lowerTiers);
  let lowerBoxes: Box[] = [];
  if (lower.length > 0) {
    const sized = lower.map((group) => sizeGroup(group, metrics, inner));
    const lowerRows = packRows(sized, inner);
    let top = y;
    for (const row of lowerRows) {
      const boxes = placeRow(painter, row, left, inner, top);
      lowerBoxes = [...lowerBoxes, ...boxes];
      top = Math.max(...boxes.map(bottomOf)) + ROW_GAP;
    }
    const lowerBottom = top - ROW_GAP;
    const targets = lowerBoxes.filter((box) => box.y === y);
    if (placed.length > 0 && targets.length > 0) {
      const collectY = appsBottom + BUS_DROP;
      const wrapped = lowerBoxes.slice(targets.length);
      const targetTiers = targets.map((_, index) => lowerTiers[index]);
      const wrappedTiers = wrapped.map((_, index) => lowerTiers[targets.length + index]);
      const wrappedMaxTier = maxTrafficTier(...wrappedTiers);
      const bridgeTier =
        allGroupsTier && anyLowerTier ? maxTrafficTier(allGroupsTier, anyLowerTier) : undefined;
      if (single) {
        const boxes = placed[0];
        const tiers = placedTiers[0];
        boxes.forEach((box, index) =>
          line(
            lines,
            [
              [centreX(box), bottomOf(box)],
              [centreX(box), collectY],
            ],
            { activity: anyLowerTier ? tiers[index] : undefined, bidirectional: true },
          ),
        );
        const xs = [...boxes.map(centreX), ...targets.map(centreX)];
        const minX = Math.min(...xs);
        const maxX = Math.max(...xs);
        if (bridgeTier) {
          const activeSourceXs = boxes
            .map((box, index) => (tiers[index] ? centreX(box) : undefined))
            .filter((value): value is number => value !== undefined);
          const activeTargetXs = [
            ...targets
              .map((box, index) => (targetTiers[index] ? centreX(box) : undefined))
              .filter((value): value is number => value !== undefined),
            ...(wrappedMaxTier ? [maxX] : []),
          ];
          const minAct = Math.min(...activeSourceXs, ...activeTargetXs);
          const maxAct = Math.max(...activeSourceXs, ...activeTargetXs);
          if (minX < minAct) {
            line(lines, [
              [minX, collectY],
              [minAct, collectY],
            ]);
          }
          if (minAct < maxAct) {
            line(
              lines,
              [
                [minAct, collectY],
                [maxAct, collectY],
              ],
              { activity: bridgeTier, bidirectional: true },
            );
          }
          if (maxAct < maxX) {
            line(lines, [
              [maxAct, collectY],
              [maxX, collectY],
            ]);
          }
        } else {
          line(lines, [
            [minX, collectY],
            [maxX, collectY],
          ]);
        }
      } else {
        // Each row drains from its last box to a rail down the right edge.
        let railTop = collectY;
        let firstActiveTickY: number | undefined;
        placed.forEach((boxes, rowIndex) => {
          const last = boxes[boxes.length - 1];
          const tickY = last.y + last.h / 2;
          const rowActivity = anyLowerTier ? rowMaxTiers[rowIndex] : undefined;
          if (rowActivity && (firstActiveTickY === undefined || tickY < firstActiveTickY)) {
            firstActiveTickY = tickY;
          }
          line(
            lines,
            [
              [last.x + last.w, tickY],
              [rightRail, tickY],
            ],
            { activity: rowActivity, bidirectional: true },
          );
          railTop = Math.min(railTop, tickY);
        });
        if (bridgeTier && firstActiveTickY !== undefined) {
          if (railTop < firstActiveTickY) {
            line(lines, [
              [rightRail, railTop],
              [rightRail, firstActiveTickY],
            ]);
          }
          line(
            lines,
            [
              [rightRail, firstActiveTickY],
              [rightRail, collectY],
            ],
            { activity: bridgeTier, bidirectional: true },
          );
        } else {
          line(lines, [
            [rightRail, railTop],
            [rightRail, collectY],
          ]);
        }
        const activeTargetXs = targets
          .map((box, index) => (targetTiers[index] ? centreX(box) : undefined))
          .filter((value): value is number => value !== undefined);
        drawHorizontalBus(
          lines,
          Math.min(...targets.map(centreX)),
          rightRail,
          collectY,
          rightRail,
          activeTargetXs,
          bridgeTier ? maxTrafficTier(...targetTiers) : undefined,
        );
      }
      targets.forEach((box, index) => {
        const group = lower[index];
        const hwSpeed =
          group.key === 'hardware'
            ? maxLinkSpeedMbps([...group.allTiles, ...group.tiles])
            : undefined;
        line(
          lines,
          [
            [centreX(box), collectY],
            [centreX(box), box.y],
          ],
          {
            arrow: !targetTiers[index],
            activity: targetTiers[index],
            bidirectional: true,
            ...(hwSpeed !== undefined ? { strokeWidth: strokeWidthForLinkSpeed(hwSpeed) } : {}),
          },
        );
        connectorLabel(labels, LOWER_LABEL[group.key], centreX(box), (collectY + box.y) / 2 + 3);
      });
      // A bottom layer too wide for one row wraps. The boxes on its later
      // rows are reached down the right edge, so none is left unconnected.
      if (wrapped.length > 0) {
        const reach = Math.max(...wrapped.map((box) => box.y)) - BUS_DROP;
        const maxTargetX = Math.max(...targets.map(centreX));
        let lastActiveWrapped = -1;
        for (let index = 0; index < wrappedTiers.length; index += 1) {
          if (wrappedTiers[index]) lastActiveWrapped = index;
        }
        if (lastActiveWrapped >= 0 && wrappedMaxTier && allGroupsTier) {
          const activeReach = wrapped[lastActiveWrapped].y - BUS_DROP;
          line(
            lines,
            [
              [maxTargetX, collectY],
              [rightRail, collectY],
              [rightRail, activeReach],
            ],
            { activity: maxTrafficTier(allGroupsTier, wrappedMaxTier), bidirectional: true },
          );
          if (activeReach < reach) {
            line(lines, [
              [rightRail, activeReach],
              [rightRail, reach],
            ]);
          }
        } else {
          line(lines, [
            [maxTargetX, collectY],
            [rightRail, collectY],
            [rightRail, reach],
          ]);
        }
        wrapped.forEach((box, index) => {
          const busY = box.y - BUS_DROP;
          const group = lower[targets.length + index];
          const hwSpeed =
            group.key === 'hardware'
              ? maxLinkSpeedMbps([...group.allTiles, ...group.tiles])
              : undefined;
          line(
            lines,
            [
              [rightRail, busY],
              [centreX(box), busY],
              [centreX(box), box.y],
            ],
            {
              arrow: !wrappedTiers[index],
              activity: wrappedTiers[index],
              bidirectional: true,
              ...(hwSpeed !== undefined ? { strokeWidth: strokeWidthForLinkSpeed(hwSpeed) } : {}),
            },
          );
          connectorLabel(labels, LOWER_LABEL[group.key], centreX(box), busY);
        });
      }
    }
    y = lowerBottom + LAYER_GAP;
  } else if (placed.length > 0) {
    y = appsBottom + LAYER_GAP;
  }

  // No line is drawn for a link between two tiles. Each end is told the
  // other, and only when both are drawn: an end folded into a `+N` tile has
  // no place to point at.
  const drawn = new Map(
    out.hits.flatMap((node) => (node.kind === 'hit' ? [[node.hit.id, node.hit] as const] : [])),
  );
  for (const link of diagram.links) {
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

  const height = drawPosterFooter(out, options.header, margin, width, Math.max(0, y - LAYER_GAP));
  return {
    width,
    height: Math.ceil(height),
    nodes: [...lines, ...out.nodes, ...labels, ...(out.inspects ?? []), ...out.hits],
  };
}

export interface FittedDiagram {
  scene: MapScene;
  /** How much the scene is shrunk to be drawn, from 1 (not at all) down. */
  scale: number;
  /** How many layouts were tried to settle on this one. */
  layouts?: number;
  /** How many of those were drawn. The rest were tried by their size alone. */
  drawn?: number;
}

/**
 * The layouts `fitServiceDiagram` last settled on, so that a refresh which
 * changes readings and nothing else is laid out once, not searched for again.
 * `key` tells apart the drawings one page asks for (a filter, say), and each
 * entry is checked against the drawing it is used for.
 */
export interface FitMemory {
  key: string;
  choices: Map<string, FitChoice>;
}
interface FitChoice {
  step: number;
  names: NameRoom;
  places: string;
}
// How many choices one page keeps: a few windows and filters, not a history.
const FIT_MEMORY_LIMIT = 12;

// Which tiles a scene draws, where, and under what names, as one short text:
// two scenes that agree on it were laid out from the same things.
const placesOf = (scene: MapScene): string => {
  let hash = 2166136261;
  const mix = (text: string) => {
    for (let index = 0; index < text.length; index += 1) {
      hash ^= text.charCodeAt(index);
      hash = Math.imul(hash, 16777619);
    }
  };
  let tiles = 0;
  for (const node of scene.nodes) {
    if (node.kind === 'hit') {
      tiles += 1;
      mix(`${node.hit.id}:${node.x},${node.y},${node.w},${node.h}|`);
    } else if (node.kind === 'text' && node.size === 12 && node.weight === 500) {
      mix(`${node.text}|`);
    }
  }
  return `${scene.width}x${scene.height}/${tiles}/${hash >>> 0}`;
};

/**
 * The diagram laid out to be seen whole in the space given, with nothing
 * below the fold. A map read by scrolling is not a map, so when the drawing
 * is taller than the space it is laid out wider, which puts more boxes on a
 * row and makes it shorter, and then scaled down to fit. Of the widths tried,
 * the one that leaves the drawing largest wins.
 *
 * Names are written on one line of a 92px tile and cut where they are too
 * long, the rest left to hover. That was the whole rule, and on a desktop it
 * cut most names on most maps: 68 of 78 labels on a 78-tile estate at 1920 by
 * 1080. A map of names nobody can read is not doing its job, so when any
 * label is cut, wider tiles and then two-line names are tried as well, and
 * the layout that cuts the fewest labels is kept. Names may cost the drawing
 * up to a tenth of its size for that (`NAME_ROOM_COST`), and never take it
 * below the size at which names are worth drawing at all
 * (`MAP_READABLE_SCALE`). It is still one screen, and still nearly as large
 * as it can be.
 *
 * The search is up to 25 layouts and then five more for each way of giving
 * names room, and the page fits on every refresh. On an estate of a thousand
 * resources that was 300 to 660ms of every refresh, to arrive at the layout it
 * had the time before. Given a `memory`, the layout last settled on is made
 * first, and where it draws the same tiles in the same places under the same
 * names it is the answer: what the search weighs is the sizes of the boxes,
 * and those have not changed. Anything else is searched for as before.
 *
 * The search reads only how large each layout comes out, so it asks for that
 * and nothing else (`measureServiceDiagram`). A layout is drawn where the
 * drawing itself is wanted: the one settled on, and each of the few whose cut
 * names have to be counted. Drawing every tile for every width tried was most
 * of what a first change of detail or filter cost on a large estate.
 */
export function fitServiceDiagram(
  diagram: ServiceDiagram,
  space: { width: number; height: number },
  density: MapLayoutOptions['density'],
  options?: { liveTraffic?: boolean; layoutMode?: MapLayoutMode; memory?: FitMemory },
): FittedDiagram {
  const liveTraffic = options?.liveTraffic;
  const layoutMode = options?.layoutMode;
  const memory = options?.memory;
  const remembered = memory
    ? `${memory.key}|${space.width}x${space.height}|${density}|${liveTraffic ? 1 : 0}|${layoutMode ?? ''}`
    : '';
  let layouts = 0;
  let drawn = 0;
  const widthAt = (step: number): number =>
    space.width * (1 + (step / FIT_STEPS) * (FIT_MAX_STRETCH - 1));
  const layoutAt = (step: number, names: NameRoom): MapLayoutOptions => ({
    width: widthAt(step),
    density,
    ...(liveTraffic ? { liveTraffic: true } : {}),
    ...(layoutMode ? { layoutMode } : {}),
    ...names,
  });
  const scaleOf = (size: { width: number; height: number }): number =>
    size.height > 0 ? Math.min(1, space.width / size.width, space.height / size.height) : 1;
  // How large a layout would be drawn, from its size alone.
  const scaleAt = (step: number, names: NameRoom): number => {
    layouts += 1;
    return scaleOf(measureServiceDiagram(diagram, layoutAt(step, names)));
  };
  const drawnAt = (step: number, names: NameRoom): FittedDiagram => {
    drawn += 1;
    const scene = layoutServiceDiagram(diagram, layoutAt(step, names));
    return { scene, scale: scaleOf(scene) };
  };

  const last = memory?.choices.get(remembered);
  if (last) {
    layouts += 1;
    const again = drawnAt(last.step, last.names);
    if (placesOf(again.scene) === last.places) {
      return { scene: again.scene, scale: Math.max(FIT_MIN_SCALE, again.scale), layouts, drawn };
    }
  }

  let plainScale = 0;
  let plainStep = 0;
  for (let step = 0; step <= FIT_STEPS; step += 1) {
    const tried = scaleAt(step, {});
    if (step === 0 || tried > plainScale + 0.001) {
      plainScale = tried;
      plainStep = step;
    }
    if (tried >= 1) break;
  }
  let best = drawnAt(plainStep, {});
  let bestStep = plainStep;
  let bestNames: NameRoom = {};
  // Only cut names start the search: a caption or a pill too long for any
  // tile would otherwise run it on every refresh for nothing. A map already
  // at the smallest it is drawn runs past the screen as it is.
  if (layoutMode !== 'hosts' && density === 'names' && best.scale >= FIT_MIN_SCALE) {
    let fewest = cutLabels(best.scene);
    // The smallest the drawing may get for its names: a tenth off, but not
    // across the line below which the page stops choosing names. A map
    // already below that line gives up nothing.
    const smallest = Math.max(
      FIT_MIN_SCALE,
      best.scale >= MAP_READABLE_SCALE
        ? Math.max(best.scale * (1 - NAME_ROOM_COST), MAP_READABLE_SCALE)
        : best.scale - 0.001,
    );
    // Each way of giving names more room is tried where the one-line layout
    // settled and a few steps wider, not across every width again: a wider
    // tile needs a wider layout to keep its rows, and that is all the search
    // it needs. Fitting runs on every refresh, so it has to stay cheap.
    const widest = Math.min(FIT_STEPS, plainStep + NAME_ROOM_REACH);
    for (const names of NAME_ROOM) {
      if (fewest.names === 0) break;
      let largestScale: number | null = null;
      let largestStep = plainStep;
      for (let step = plainStep; step <= widest; step += 1) {
        const tried = scaleAt(step, names);
        if (tried >= smallest && (largestScale === null || tried > largestScale + 0.001)) {
          largestScale = tried;
          largestStep = step;
        }
      }
      if (largestScale === null) continue;
      // Names first, then everything else that is cut. What is cut is read
      // off the drawing, so the largest of each kind is drawn to count it.
      const largest = drawnAt(largestStep, names);
      const cut = cutLabels(largest.scene);
      if (cut.names < fewest.names || (cut.names === fewest.names && cut.others < fewest.others)) {
        best = largest;
        bestStep = largestStep;
        bestNames = names;
        fewest = cut;
      }
    }
  }
  if (memory) {
    // The newest choice goes last, and the oldest makes way for it.
    memory.choices.delete(remembered);
    memory.choices.set(remembered, {
      step: bestStep,
      names: bestNames,
      places: placesOf(best.scene),
    });
    while (memory.choices.size > FIT_MEMORY_LIMIT) {
      const oldest = memory.choices.keys().next();
      if (oldest.done) break;
      memory.choices.delete(oldest.value);
    }
  }
  return { scene: best.scene, scale: Math.max(FIT_MIN_SCALE, best.scale), layouts, drawn };
}

type NameRoom = Pick<MapLayoutOptions, 'nameWidth' | 'wrapNames'>;
// The ways a named tile is given more room for its name, in the order they
// are tried: wider first, because width is what a desktop map has spare, then
// a second line. A later one replaces an earlier only by cutting fewer labels.
const NAME_ROOM: readonly NameRoom[] = [
  { nameWidth: 108 },
  { nameWidth: 124 },
  { nameWidth: 140 },
  { wrapNames: true },
  { wrapNames: true, nameWidth: 124 },
];
// How many layout widths past the one-line layout's own each of them is tried at.
const NAME_ROOM_REACH = 4;
// How much of its size the drawing may give up to write names out.
const NAME_ROOM_COST = 0.1;

// How many names on the drawing are cut short, and how many other labels. A
// name is the 12px medium line under a tile; cut short, it may keep the
// number it ends in (`paperle… 12`), so the ellipsis is looked for anywhere.
const cutLabels = (scene: MapScene): { names: number; others: number } => {
  const cut = { names: 0, others: 0 };
  for (const node of scene.nodes) {
    if (node.kind !== 'text' || !node.text.includes('…')) continue;
    if (node.size === 12 && node.weight === 500) cut.names += 1;
    else cut.others += 1;
  }
  return cut;
};

/**
 * The diagram for a window too short to hold it on one screen at a size that
 * can be read: fitted to the width, with the page left to scroll. Of the
 * layouts that stay at `minScale` or larger, the one that makes the shortest
 * page is kept, so the map stays as close to one view as it can. Where no
 * layout reaches `minScale`, the largest is kept.
 */
export function fitServiceDiagramToWidth(
  diagram: ServiceDiagram,
  width: number,
  density: MapLayoutOptions['density'],
  minScale: number,
  options?: { liveTraffic?: boolean; layoutMode?: MapLayoutMode; memory?: FitMemory },
): FittedDiagram {
  let shortest: number | undefined;
  let largest: { scale: number; height: number } | undefined;
  for (let step = 0; step <= FIT_STEPS; step += 1) {
    // Only the size of each is read, so none is drawn here.
    const size = measureServiceDiagram(diagram, {
      width: width * (1 + (step / FIT_STEPS) * (FIT_MAX_STRETCH - 1)),
      density,
      ...(options?.liveTraffic ? { liveTraffic: true } : {}),
      ...(options?.layoutMode ? { layoutMode: options.layoutMode } : {}),
    });
    const scale = size.width > 0 ? Math.min(1, width / size.width) : 1;
    const height = size.height * scale;
    if (!largest || scale > largest.scale + 0.001) largest = { scale, height };
    if (scale >= minScale && (shortest === undefined || height < shortest)) shortest = height;
  }
  // The page length is settled here. Drawing it is the one-screen fit's job,
  // names and all, with that length as its screen.
  const height = Math.ceil(shortest ?? largest?.height ?? 0) + 1;
  return fitServiceDiagram(diagram, { width, height }, density, options);
}

/**
 * The diagram for a phone: laid out at the width given, at full size, and left
 * to run as long as it needs. A phone cannot hold the whole map on one screen
 * at a size that can be read or tapped, and every page on a phone scrolls.
 * Names are written out on two lines, as in the saved image, because there is
 * no pointer to hover a cut name with. Only a window too narrow for the
 * narrowest layout is scaled down.
 */
export function flowServiceDiagram(
  diagram: ServiceDiagram,
  width: number,
  density: MapLayoutOptions['density'],
  options?: { liveTraffic?: boolean; layoutMode?: MapLayoutMode },
): FittedDiagram {
  const scene = layoutServiceDiagram(diagram, {
    width,
    density,
    wrapNames: density === 'names',
    ...(options?.liveTraffic ? { liveTraffic: true } : {}),
    ...(options?.layoutMode ? { layoutMode: options.layoutMode } : {}),
  });
  return { scene, scale: scene.width > 0 ? Math.min(1, width / scene.width) : 1 };
}
