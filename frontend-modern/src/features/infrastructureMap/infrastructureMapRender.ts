import { DOCKER_ICON_PATH } from '@/components/icons/DockerIcon';
import { KUBERNETES_ICON_PATH } from '@/components/icons/KubernetesIcon';
import { PROXMOX_ICON_PATH } from '@/components/icons/ProxmoxIcon';
import { TRUENAS_ICON_PATH } from '@/components/icons/TrueNASIcon';
import { estimateTextWidth } from '@/utils/format';
import { resolveMapAppLogo } from './infrastructureMapCatalogue';
import {
  MAP_PATROL_BADGE_RADIUS,
  type MapGlyphKey,
  type MapHit,
  type MapScene,
  type MapTone,
  type SceneNode,
} from './infrastructureMapLayout';
import type { MapHealth, MapTrafficTier } from './infrastructureMapModel';

/**
 * What the page and the exported image share: the colours, one glyph per
 * platform, and the text of an SVG file built from a laid-out scene.
 */

type LabelTone = 'accent' | 'attention' | 'critical' | 'ok';
export type MapPalette = Record<
  MapTone | MapHealth | 'none' | 'patrol' | `${LabelTone}Text`,
  string
>;

// A label can sit over a tint of its own colour. Use separate foregrounds
// so improving contrast never darkens the underlying badge or traffic wash.
export const MAP_PALETTES: { light: MapPalette; dark: MapPalette } = {
  light: {
    none: 'none',
    base: '#f1f5f9',
    surface: '#ffffff',
    surfaceAlt: '#f1f5f9',
    border: '#e2e8f0',
    text: '#0f172a',
    muted: '#475569',
    accent: '#2563eb',
    accentText: '#1e40af',
    attentionText: '#92400e',
    criticalText: '#991b1b',
    okText: '#065f46',
    net0: '#2563eb',
    net1: '#7c3aed',
    net2: '#db2777',
    net3: '#0891b2',
    net4: '#4f46e5',
    net5: '#0f766e',
    netOther: '#64748b',
    patrol: '#c026d3',
    ok: '#059669',
    attention: '#b45309',
    critical: '#b91c1c',
    off: '#64748b',
    stale: '#64748b',
    unknown: '#64748b',
  },
  dark: {
    none: 'none',
    base: '#0f172a',
    surface: '#1e293b',
    surfaceAlt: '#1e293b',
    border: '#334155',
    text: '#f1f5f9',
    muted: '#cbd5e1',
    accent: '#60a5fa',
    accentText: '#93c5fd',
    attentionText: '#fcd34d',
    criticalText: '#fca5a5',
    okText: '#6ee7b7',
    net0: '#60a5fa',
    net1: '#a78bfa',
    net2: '#f472b6',
    net3: '#22d3ee',
    net4: '#818cf8',
    net5: '#2dd4bf',
    netOther: '#94a3b8',
    patrol: '#e879f9',
    ok: '#34d399',
    attention: '#fbbf24',
    critical: '#f87171',
    off: '#94a3b8',
    stale: '#94a3b8',
    unknown: '#94a3b8',
  },
};

// On the page the structure is drawn with references to the theme's own
// variables, so it follows the theme like any other surface. Each is written
// out whole, so a search for a token's variable finds the map. The stylesheet
// only defines variables for the semantic tokens, so status and accent
// colours stay the literal values above.
const pagePalette = (literal: MapPalette): MapPalette => ({
  ...literal,
  base: 'var(--color-bg-base)',
  surface: 'var(--color-bg-surface)',
  surfaceAlt: 'var(--color-bg-surface-alt)',
  border: 'var(--color-border-base)',
  text: 'var(--color-text-base)',
  muted: 'var(--color-text-muted)',
});

export const MAP_PAGE_PALETTES: { light: MapPalette; dark: MapPalette } = {
  light: pagePalette(MAP_PALETTES.light),
  dark: pagePalette(MAP_PALETTES.dark),
};

// The product's own sans stack, written out for a saved image. On the page
// the drawing inherits it.
const MAP_FONT_FAMILY = 'ui-sans-serif, system-ui, sans-serif';

interface MapGlyph {
  d: string;
  /** Brand marks are filled shapes; the generic glyphs are 2px outlines. */
  mode: 'fill' | 'stroke';
}

// Every glyph sits in a 24-unit box. Brand marks are the ones the platform
// tabs use; the rest are plain outlines drawn for this map.
const MAP_GLYPHS: Record<MapGlyphKey, MapGlyph> = {
  proxmox: { d: PROXMOX_ICON_PATH, mode: 'fill' },
  docker: { d: DOCKER_ICON_PATH, mode: 'fill' },
  kubernetes: { d: KUBERNETES_ICON_PATH, mode: 'fill' },
  // Unraid stepped bars mark in a 24-unit box.
  unraid: {
    d: 'M2 10.5h2v3H2zM5.6 7.5h2v6h-2zM9.2 4.5h2v9h-2zM11 10.5h2v3h-2zM12.8 10.5h2v9h-2zM16.4 10.5h2v6h-2zM20 10.5h2v3h-2z',
    mode: 'fill',
  },
  truenas: { d: TRUENAS_ICON_PATH, mode: 'fill' },
  vmware: {
    d: 'M6 6h12v12H6zM9.5 9.5h5v5h-5zM9 2v4M15 2v4M9 18v4M15 18v4M2 9h4M2 15h4M18 9h4M18 15h4',
    mode: 'stroke',
  },
  machine: {
    d: 'M4 4h16a2 2 0 0 1 2 2v3a2 2 0 0 1-2 2H4a2 2 0 0 1-2-2V6a2 2 0 0 1 2-2zM4 13h16a2 2 0 0 1 2 2v3a2 2 0 0 1-2 2H4a2 2 0 0 1-2-2v-3a2 2 0 0 1 2-2zM6 7.5h.01M6 16.5h.01',
    mode: 'stroke',
  },
  backup: {
    d: 'M3 4h18v4H3zM5 8v10a2 2 0 0 0 2 2h10a2 2 0 0 0 2-2V8M10 12h4',
    mode: 'stroke',
  },
  mail: {
    d: 'M4 5h16a2 2 0 0 1 2 2v10a2 2 0 0 1-2 2H4a2 2 0 0 1-2-2V7a2 2 0 0 1 2-2zM22 7l-10 6L2 7',
    mode: 'stroke',
  },
  storage: {
    d: 'M3 5c0-1.7 4-3 9-3s9 1.3 9 3-4 3-9 3-9-1.3-9-3zM3 5v14c0 1.7 4 3 9 3s9-1.3 9-3V5M3 12c0 1.7 4 3 9 3s9-1.3 9-3',
    mode: 'stroke',
  },
  checks: { d: 'M22 12h-4l-3 9L9 3l-3 9H2', mode: 'stroke' },
  internet: {
    d: 'M12 2a10 10 0 1 0 0 20 10 10 0 0 0 0-20zM2 12h20M12 2c2.8 3 4.2 6.3 4.2 10s-1.4 7-4.2 10c-2.8-3-4.2-6.3-4.2-10S9.2 5 12 2z',
    mode: 'stroke',
  },
  // A router: a box with two aerials and its status lights.
  gateway: {
    d: 'M4 13h16a2 2 0 0 1 2 2v3a2 2 0 0 1-2 2H4a2 2 0 0 1-2-2v-3a2 2 0 0 1 2-2zM7 13V6M17 13V6M6 16.5h.01M10 16.5h.01',
    mode: 'stroke',
  },
  // A switch: a low box with a row of ports.
  switch: {
    d: 'M3 8h18a1 1 0 0 1 1 1v6a1 1 0 0 1-1 1H3a1 1 0 0 1-1-1V9a1 1 0 0 1 1-1zM6 12h.01M10 12h.01M14 12h.01M18 12h.01',
    mode: 'stroke',
  },
  // An access point: the radio waves over it.
  'access-point': {
    d: 'M12 20h.01M2 8.82a15 15 0 0 1 20 0M5 12.86a10 10 0 0 1 14 0M8.5 16.43a5 5 0 0 1 7 0',
    mode: 'stroke',
  },
};

const escapeXml = (value: string): string =>
  value.replace(/&/g, '&amp;').replace(/</g, '&lt;').replace(/>/g, '&gt;').replace(/"/g, '&quot;');

const n = (value: number): string => String(Math.round(value * 100) / 100);

// A logo is drawn in white on its brand colour, or in near-black when the
// brand colour is too light for white to read on.
const readsDarkOn = (hex: string): boolean => {
  const channel = (start: number) => parseInt(hex.slice(start, start + 2), 16) / 255;
  return 0.2126 * channel(0) + 0.7152 * channel(2) + 0.0722 * channel(4) > 0.62;
};

// The tile of a thing with no logo: slate, the product's own colour, solid
// like a logo's tile so its initials read as a mark and not as a gap. The
// same in both themes, as brand colours are.
const MONOGRAM_TILE = '#475569';
const MONOGRAM_EDGE = '#64748b';
const MONOGRAM_LETTERS = '#f8fafc';

const monogramFontSize = (size: number, letters: string): number => {
  if (letters.length >= 4) return size * 0.34;
  if (letters.length === 3) return size * 0.39;
  return size * 0.45;
};

export const MAP_TILE_NODE_ATTRIBUTE = 'data-map-tile';
export const MAP_SPOTLIGHT_CLASS = 'pulse-map-spotlight';
export const MAP_SPOTLIGHT_LIT_CLASS = 'pulse-map-spotlight-lit';

/**
 * Deterministic opaque DOM token for `data-map-tile` when Hide names is on,
 * keeping spotlight highlighting working without exposing raw resource IDs.
 */
const anonymizeMapTileId = (id: string): string => {
  let hash = 0x811c9dc5;
  for (let i = 0; i < id.length; i += 1) {
    hash ^= id.charCodeAt(i);
    hash = Math.imul(hash, 0x01000193);
  }
  return `tile-${(hash >>> 0).toString(36)}`;
};

const resolveTileAttrId = (id: string, anonymizeTileIds?: boolean): string =>
  anonymizeTileIds ? anonymizeMapTileId(id) : id;

const tileAttr = (node: SceneNode, live: boolean, anonymizeTileIds?: boolean): string =>
  live && 'tileId' in node && node.tileId
    ? ` ${MAP_TILE_NODE_ATTRIBUTE}="${escapeXml(resolveTileAttrId(node.tileId, anonymizeTileIds))}"`
    : '';

// A known app is its logo on its brand colour. Anything else is its initials
// on a slate tile, so the logos are the only colour that is not the product's.
const appToSvg = (
  node: Extract<SceneNode, { kind: 'app' }>,
  palette: MapPalette,
  live: boolean,
  anonymizeTileIds?: boolean,
): string => {
  const logo = resolveMapAppLogo(node.icon);
  const corner = n(node.size * 0.2);
  const background = logo ? `#${logo.hex}` : node.dim ? palette.surfaceAlt : MONOGRAM_TILE;
  const square = `<rect x="${n(node.x)}" y="${n(node.y)}" width="${n(node.size)}" height="${n(node.size)}" rx="${corner}" fill="${background}" stroke="${logo ? palette.border : MONOGRAM_EDGE}"/>`;
  const inset = node.size * 0.21;
  const mark = logo
    ? `<path transform="translate(${n(node.x + inset)} ${n(node.y + inset)}) scale(${n((node.size - inset * 2) / 24)})" d="${logo.d}" fill="${readsDarkOn(logo.hex) ? '#0f172a' : '#ffffff'}"/>`
    : `<text x="${n(node.x + node.size / 2)}" y="${n(node.y + node.size * 0.65)}" font-size="${n(monogramFontSize(node.size, node.letters))}" font-weight="700" text-anchor="middle" fill="${node.dim ? palette.muted : MONOGRAM_LETTERS}">${escapeXml(node.letters)}</text>`;
  const attr = tileAttr(node, live, anonymizeTileIds);
  if (node.dim && logo && attr) return `<g${attr}><g opacity="0.45">${square}${mark}</g></g>`;
  if (node.dim && logo) return `<g opacity="0.45">${square}${mark}</g>`;
  if (attr) return `<g${attr}>${square}${mark}</g>`;
  return square + mark;
};

const ARROW_LENGTH = 7;
const ARROW_HALF_WIDTH = 3.5;

/** Live throughput threshold (5 MB/s) at which active connectors emit a soft outer glow. */
export const MAP_FLOW_GLOW_MIN_BYTES = 5 * 1024 * 1024;

type MapFlowIntensity = 'trickle' | 'stream' | 'heavy' | 'massive';

interface MapFlowVisualProfile {
  intensity: MapFlowIntensity;
  flowWidth: number;
  flowOpacity: number;
  dashArray: string;
  dashDuration: number;
  glowExtraWidth: number;
  glowOpacity: number;
  packetCount: number;
  packetRadius: number;
  packetSpeedPxPerSec: number;
}

/**
 * Resolves line width, glow, dash cadence, and traveling packet parameters from
 * live bytes/sec so light background chatter stays quiet while heavy and massive
 * transfers visibly thicken, brighten, and race along the path.
 */
export const resolveFlowVisualProfile = (
  bytesPerSec?: number,
  fallbackTier?: MapTrafficTier,
): MapFlowVisualProfile => {
  const bytes =
    bytesPerSec !== undefined && Number.isFinite(bytesPerSec) && bytesPerSec > 0
      ? bytesPerSec
      : fallbackTier === 'high'
        ? 30 * 1024 * 1024
        : fallbackTier === 'medium'
          ? 3 * 1024 * 1024
          : 50 * 1024;

  if (bytes >= 50 * 1024 * 1024) {
    return {
      intensity: 'massive',
      flowWidth: 4.4,
      flowOpacity: 1,
      dashArray: '10 9',
      dashDuration: 0.55,
      glowExtraWidth: 6.5,
      glowOpacity: 0.34,
      packetCount: 3,
      packetRadius: 3.9,
      packetSpeedPxPerSec: 255,
    };
  }
  if (bytes >= 10 * 1024 * 1024) {
    return {
      intensity: 'heavy',
      flowWidth: 3.4,
      flowOpacity: 0.94,
      dashArray: '8 10',
      dashDuration: 0.92,
      glowExtraWidth: 4.8,
      glowOpacity: 0.26,
      packetCount: 2,
      packetRadius: 3.2,
      packetSpeedPxPerSec: 165,
    };
  }
  if (bytes >= 512 * 1024) {
    const t = Math.min(
      1,
      (Math.log10(bytes) - Math.log10(512 * 1024)) /
        (Math.log10(10 * 1024 * 1024) - Math.log10(512 * 1024)),
    );
    return {
      intensity: 'stream',
      flowWidth: Number((2.2 + t * 0.6).toFixed(2)),
      flowOpacity: Number((0.72 + t * 0.14).toFixed(2)),
      dashArray: '6 11',
      dashDuration: Number((2.1 - t * 0.65).toFixed(2)),
      glowExtraWidth: bytes >= MAP_FLOW_GLOW_MIN_BYTES ? 3.4 : 0,
      glowOpacity: bytes >= MAP_FLOW_GLOW_MIN_BYTES ? 0.2 : 0,
      packetCount: bytes >= 2 * 1024 * 1024 ? 2 : 1,
      packetRadius: Number((2.3 + t * 0.5).toFixed(2)),
      packetSpeedPxPerSec: Math.round(62 + t * 48),
    };
  }
  return {
    intensity: 'trickle',
    flowWidth: 1.5,
    flowOpacity: 0.42,
    dashArray: '3 14',
    dashDuration: 3.6,
    glowExtraWidth: 0,
    glowOpacity: 0,
    packetCount: 0,
    packetRadius: 0,
    packetSpeedPxPerSec: 0,
  };
};

const MAP_FLOW_DURATION_STEPS = [
  0.45, 0.6, 0.8, 1.0, 1.25, 1.5, 1.8, 2.1, 2.45, 2.8, 3.2, 3.6,
] as const;

/** Maps live throughput (bytes/sec) smoothly onto a CSS dash animation duration in seconds. */
export const flowDurationForBytes = (bytesPerSec?: number): number | undefined => {
  if (bytesPerSec === undefined || !Number.isFinite(bytesPerSec) || bytesPerSec < 10_000) {
    return undefined;
  }
  const normalized = Math.max(0, Math.min(1, (Math.log10(bytesPerSec) - 4) / 4));
  return Math.round((3.4 - normalized * 2.95) * 100) / 100;
};

/**
 * Resolves a dash animation duration onto a CSP-safe stylesheet class so live
 * flow connectors never emit inline `style` attributes blocked by `style-src`.
 */
export const flowDurationClassForSeconds = (seconds: number): string => {
  const value = Number.isFinite(seconds) ? seconds : 1.8;
  let bestIndex = 0;
  let bestDelta = Math.abs(value - MAP_FLOW_DURATION_STEPS[0]);
  for (let index = 1; index < MAP_FLOW_DURATION_STEPS.length; index += 1) {
    const delta = Math.abs(value - MAP_FLOW_DURATION_STEPS[index]);
    if (delta < bestDelta) {
      bestDelta = delta;
      bestIndex = index;
    }
  }
  return `pulse-map-flow-dur-${bestIndex}`;
};

const linePath = (points: Array<[number, number]>, originX = 0, originY = 0) =>
  points
    .map(([x, y], index) => `${index === 0 ? 'M' : 'L'}${n(x - originX)} ${n(y - originY)}`)
    .join('');

const renderTravelingPackets = (
  points: Array<[number, number]>,
  colour: string,
  coreColour: string,
  profile: MapFlowVisualProfile,
): string => {
  const pathLength = polylineLength(points);
  if (profile.packetCount <= 0 || profile.packetSpeedPxPerSec <= 0 || pathLength < 24) {
    return '';
  }
  // Cap packet density on short paths so dots stay cleanly separated.
  const maxForLength = Math.max(1, Math.floor(pathLength / 55));
  const count = Math.min(profile.packetCount, maxForLength);
  const dur = Math.max(0.35, Math.min(5.5, pathLength / profile.packetSpeedPxPerSec));
  const r = profile.packetRadius;
  const haloR = r + 1.8;
  const coreR = Math.max(1.1, r * 0.46);
  // WebKit can paint a frame before animateMotion takes effect. Put the
  // origin at the connection's start so the dots stay on their own line
  // even on the first frame after a redraw.
  const [x, y] = points[0];
  const d = linePath(points, x, y);
  const parts: string[] = [];
  for (let i = 0; i < count; i += 1) {
    const begin = -((i / count) * dur);
    parts.push(
      `<g class="pulse-map-packet pulse-map-packet-${profile.intensity}">` +
        `<animateMotion path="${d}" dur="${n(dur)}s" begin="${n(begin)}s" repeatCount="indefinite"/>` +
        `<circle r="${n(haloR)}" fill="${colour}" fill-opacity="0.28"/>` +
        `<circle r="${n(r)}" fill="${colour}" fill-opacity="0.96"/>` +
        `<circle r="${n(coreR)}" fill="${coreColour}" fill-opacity="0.92"/>` +
        `</g>`,
    );
  }
  return `<g transform="translate(${n(x)} ${n(y)})">${parts.join('')}</g>`;
};

const polylineLength = (points: Array<[number, number]>): number => {
  let total = 0;
  for (let i = 1; i < points.length; i += 1) {
    total += Math.hypot(points[i][0] - points[i - 1][0], points[i][1] - points[i - 1][1]);
  }
  return total;
};

const ACTIVITY_FILL_OPACITY: Record<MapTrafficTier, string> = {
  low: '0.07',
  medium: '0.1',
  high: '0.14',
};

const ACTIVITY_STROKE_OPACITY: Record<MapTrafficTier, string> = {
  low: '0.35',
  medium: '0.55',
  high: '0.8',
};

const lineToSvg = (
  node: Extract<SceneNode, { kind: 'line' }>,
  palette: MapPalette,
  live: boolean,
  still: boolean,
): string => {
  if (node.points.length < 2) return '';
  const colour = palette[node.tone];
  const d = linePath(node.points);
  const strokeWidth = node.strokeWidth ?? 1.5;
  const profile =
    live && node.activity && !node.dashed
      ? resolveFlowVisualProfile(node.flowBytes, node.activity)
      : undefined;
  const flowWidth = profile ? Math.max(strokeWidth + 0.25, profile.flowWidth) : strokeWidth;
  const duration = flowDurationForBytes(node.flowBytes);
  const glow =
    profile && profile.glowExtraWidth > 0
      ? `<path d="${d}" fill="none" stroke="${colour}" stroke-width="${n(flowWidth + profile.glowExtraWidth)}" stroke-opacity="${n(profile.glowOpacity)}" stroke-linecap="round" stroke-linejoin="round" class="pulse-map-flow-glow"/>`
      : '';
  const pathWidth =
    profile && node.bidirectional
      ? Math.max(strokeWidth, Math.min(flowWidth, strokeWidth + 1.5))
      : strokeWidth;
  const path = `<path d="${d}" fill="none" stroke="${colour}" stroke-width="${n(pathWidth)}" stroke-linejoin="round"${
    node.dashed ? ' stroke-dasharray="5 4"' : ''
  }/>`;
  const flowDurationClass = flowDurationClassForSeconds(duration ?? profile?.dashDuration ?? 1.8);
  const flow =
    profile && node.activity && !node.bidirectional
      ? `<path d="${d}" fill="none" stroke="${colour}" stroke-width="${n(flowWidth)}" stroke-opacity="${n(profile.flowOpacity)}" stroke-dasharray="${profile.dashArray}" stroke-linecap="round" stroke-linejoin="round" class="pulse-map-flow pulse-map-flow-${node.activity} pulse-map-flow-${profile.intensity} ${flowDurationClass}"/>`
      : '';
  const packets =
    // Left out, not hidden: the browser works out where a hidden one is, too.
    profile && !node.bidirectional && !still
      ? renderTravelingPackets(node.points, colour, palette.surface, profile)
      : '';
  if (!node.arrow) return glow + path + flow + packets;
  const [tipX, tipY] = node.points[node.points.length - 1];
  const [fromX, fromY] = node.points[node.points.length - 2];
  const length = Math.hypot(tipX - fromX, tipY - fromY) || 1;
  const ux = (tipX - fromX) / length;
  const uy = (tipY - fromY) / length;
  const baseX = tipX - ux * ARROW_LENGTH;
  const baseY = tipY - uy * ARROW_LENGTH;
  const head = `<path d="M${n(tipX)} ${n(tipY)}L${n(baseX - uy * ARROW_HALF_WIDTH)} ${n(baseY + ux * ARROW_HALF_WIDTH)}L${n(baseX + uy * ARROW_HALF_WIDTH)} ${n(baseY - ux * ARROW_HALF_WIDTH)}z" fill="${colour}"/>`;
  return glow + path + flow + packets + head;
};

const labelColour = (node: Extract<SceneNode, { kind: 'text' }>, palette: MapPalette) => {
  const { fill } = node;
  if (node.dim || fill === 'off' || fill === 'stale' || fill === 'unknown') return palette.muted;
  if (fill === 'accent' || fill === 'attention' || fill === 'critical' || fill === 'ok') {
    return palette[`${fill}Text`];
  }
  return palette[fill];
};

const nodeToSvg = (
  node: SceneNode,
  palette: MapPalette,
  live: boolean,
  anonymizeTileIds?: boolean,
  still = false,
): string => {
  const attr = tileAttr(node, live, anonymizeTileIds);
  switch (node.kind) {
    case 'rect':
      if (node.activity) {
        if (!live) {
          if (node.fill === 'none' && !node.stroke) return '';
          return `<rect x="${n(node.x)}" y="${n(node.y)}" width="${n(node.w)}" height="${n(node.h)}" rx="${n(node.r)}" fill="${palette[node.fill]}"${
            node.stroke ? ` stroke="${palette[node.stroke]}"` : ''
          }${node.dashed ? ' stroke-dasharray="4 3"' : ''}/>`;
        }
        const fillOpacity = node.spike ? '0.22' : ACTIVITY_FILL_OPACITY[node.activity];
        const strokeOpacity = node.spike ? '0.96' : ACTIVITY_STROKE_OPACITY[node.activity];
        const strokeW = node.spike ? '2' : '1.25';
        const spikeClass = node.spike ? ' pulse-map-spike' : '';
        const halo = node.spike
          ? `<rect x="${n(node.x - 1.5)}" y="${n(node.y - 1.5)}" width="${n(node.w + 3)}" height="${n(node.h + 3)}" rx="${n(node.r + 1.5)}" fill="none" stroke="${palette.accent}" stroke-opacity="0.34" stroke-width="3" class="pulse-map-spike-halo"/>`
          : '';
        return `${halo}<rect x="${n(node.x)}" y="${n(node.y)}" width="${n(node.w)}" height="${n(node.h)}" rx="${n(node.r)}" fill="${palette.accent}" fill-opacity="${fillOpacity}" stroke="${palette.accent}" stroke-opacity="${strokeOpacity}" stroke-width="${strokeW}" class="pulse-map-active pulse-map-active-${node.activity}${spikeClass}"${attr}/>`;
      }
      return `<rect x="${n(node.x)}" y="${n(node.y)}" width="${n(node.w)}" height="${n(node.h)}" rx="${n(node.r)}" fill="${palette[node.fill]}"${
        node.opacity !== undefined ? ` fill-opacity="${n(node.opacity)}"` : ''
      }${node.stroke ? ` stroke="${palette[node.stroke]}"` : ''}${
        node.dashed ? ' stroke-dasharray="4 3"' : ''
      }${attr}/>`;
    case 'text':
      return `<text x="${n(node.x)}" y="${n(node.y)}" font-size="${n(node.size)}" font-weight="${node.weight}" fill="${labelColour(node, palette)}"${
        node.anchor === 'end'
          ? ' text-anchor="end"'
          : node.anchor === 'middle'
            ? ' text-anchor="middle"'
            : ''
      }${node.caps ? ' letter-spacing="0.6"' : ''}${attr}>${escapeXml(node.text)}</text>`;
    case 'app':
      return appToSvg(node, palette, live, anonymizeTileIds);
    case 'line':
      return lineToSvg(node, palette, live, still);
    case 'dot':
      return node.health === 'off'
        ? `<circle cx="${n(node.x)}" cy="${n(node.y)}" r="${n(node.r - 0.75)}" fill="none" stroke="${palette.off}" stroke-width="1.5"${attr}/>`
        : `<circle cx="${n(node.x)}" cy="${n(node.y)}" r="${n(node.r)}" fill="${palette[node.health]}"${attr}/>`;
    case 'icon': {
      const glyph = MAP_GLYPHS[node.platform];
      const paint =
        glyph.mode === 'fill'
          ? `fill="${palette.muted}"`
          : `fill="none" stroke="${palette.muted}" stroke-width="2" stroke-linecap="round" stroke-linejoin="round"`;
      return `<path transform="translate(${n(node.x)} ${n(node.y)}) scale(${n(node.size / 24)})" d="${glyph.d}" ${paint}${attr}/>`;
    }
    case 'inspect':
    case 'hit':
      return '';
  }
};

export const MAP_HIT_ATTRIBUTE = 'data-map-hit';
/** Clickable group header or network pill target that opens the map inspector drawer. */
export const MAP_INSPECT_ATTRIBUTE = 'data-map-inspect';
/** The layer the page fills with rings while a tile is pointed at or focused. */
export const MAP_RINGS_ATTRIBUTE = 'data-map-rings';

// The hover and focus treatment of everything on the map that answers the
// pointer. Kept as one literal so the stylesheet build can see the classes.
// A tile that is a link takes the focus on the link, so its rect is styled
// through the link (`group`). The ring keeps its width however small the map
// is drawn. Without it Safari shows a keyboard user no focus at all. There is
// no stroke at rest: even a transparent one takes the pointer, a pixel past
// the tile's edge, and neighbours are little more than a pixel apart.
const HIT_BASE_CLASS =
  'fill-transparent stroke-2 [vector-effect:non-scaling-stroke] outline-none transition-colors hover:fill-slate-400/15 focus-visible:fill-slate-400/15 focus-visible:stroke-blue-500 group-focus-visible:fill-slate-400/15 group-focus-visible:stroke-blue-500';
const HIT_CLASS = `cursor-pointer ${HIT_BASE_CLASS}`;
const HIT_STATIC_CLASS = `cursor-default ${HIT_BASE_CLASS}`;
const INSPECT_CLASS =
  'cursor-pointer fill-transparent stroke-2 [vector-effect:non-scaling-stroke] outline-none transition-colors hover:fill-slate-400/12 focus-visible:fill-slate-400/15 focus-visible:stroke-blue-500';
const LINK_CLASS = 'group outline-none';

export type MapPatrolTone = 'ok' | 'attention' | 'idle' | 'round';

/**
 * Marks a tile Patrol looks after, at its bottom right corner.
 * The other corners carry the status dot and the traffic mark. The badge keeps
 * Patrol's colour. A problem adds a warning dot, and it is fainter where nobody
 * gave Patrol an instruction. The circle behind it stays unseen until Patrol
 * finishes a round, when it spreads from one tile after the other. Its delay is a
 * step in the stylesheet, because `style-src` blocks inline styles.
 */
const patrolBadgeToSvg = (
  node: HitSceneNode,
  tone: MapPatrolTone,
  palette: MapPalette,
  order: number,
): string => {
  const radius = Math.min(MAP_PATROL_BADGE_RADIUS, node.h / 3) * (tone === 'round' ? 0.75 : 1);
  // A wide tile ends in a reading, so there the badge sits on the edge.
  const wide = node.w > node.h * 1.5;
  const cx = node.x + node.w - (wide ? 0 : radius - 1);
  const cy = node.y + node.h - (wide ? 0 : radius - 1);
  // Patrol's own mark is drawn on a 24 unit grid.
  const scale = (radius * 1.7) / 24;
  const warning =
    tone === 'attention'
      ? `<circle cx="${n(cx + radius * 0.7)}" cy="${n(cy - radius * 0.7)}" r="${n(radius * 0.4)}" fill="${palette.attention}" stroke="${palette.surface}"/>`
      : '';
  return (
    `<circle data-map-patrol-look="${Math.min(order >> 1, 20)}" cx="${n(cx)}" cy="${n(cy)}" r="${n(radius)}" fill="${palette.patrol}" opacity="0"/>` +
    `<g data-map-patrol="${tone}"${tone === 'idle' || tone === 'round' ? ' opacity="0.6"' : ''}><circle cx="${n(cx)}" cy="${n(cy)}" r="${n(radius)}" fill="${palette.surface}" stroke="${palette.patrol}"/>` +
    `<path transform="translate(${n(cx - 12 * scale)} ${n(cy - 12 * scale)}) scale(${scale.toFixed(3)})" d="M12 12c-2-2.67-4-4-6-4a4 4 0 1 0 0 8c2 0 4-1.33 6-4Zm0 0c2 2.67 4 4 6 4a4 4 0 1 0 0-8c-2 0-4 1.33-6 4Z" fill="none" stroke="${palette.patrol}" stroke-width="2.6"/>${warning}</g>`
  );
};

/**
 * How many things a drawing can hold and still have moving traffic lines. One
 * moving line makes the browser paint the whole drawing again on every frame:
 * past about this many that takes most of the page's time for as long as the
 * map is open, and at the size such a map is shown the movement is barely
 * visible. Past it the lines keep their colour, width and glow, and hold still.
 */
export const MAP_MOTION_MAX_NODES = 5_000;

/** A drawing for the page, in the pieces `drawMapSceneBody` compares one by one. */
export interface MapSceneMarkup {
  /** The artwork, one entry for each thing drawn. An entry can be several elements. */
  marks: string[];
  /** What the pointer and the keyboard land on, one element each, drawn over the marks. */
  targets: string[];
  /** Nothing in it moves: it is too large, or the reader asked for less motion. */
  still: boolean;
}

/**
 * The inside of the on-page map: the drawn marks, then one target per
 * resource on top. A target the page can open is a link to that resource's
 * own page; overflow tiles, group headers and network pills open the
 * inspector drawer; the rest still answer hover and focus with their details.
 */
export function renderMapSceneMarkup(
  scene: MapScene,
  palette: MapPalette,
  hrefFor: (hitIndex: number) => string | null,
  options?: {
    anonymizeTileIds?: boolean;
    linkClipId?: string;
    patrolFor?: (hit: MapHit) => { tone: MapPatrolTone; label: string } | null;
    reducedMotion?: boolean;
  },
): MapSceneMarkup {
  const still = options?.reducedMotion || scene.nodes.length > MAP_MOTION_MAX_NODES;
  const anonymizeTileIds = options?.anonymizeTileIds ?? false;
  let hitIndex = 0;
  let inspectIndex = 0;
  let looked = 0;
  // The named targets describe the drawing. Exposing its individual paths and
  // text fragments as well makes readers traverse the entire map twice.
  const marks: string[] = [];
  const targets: string[] = [];
  // Keep the centre of every tile clear, even when an arc to a distant
  // peer has to pass behind it. One compound path per drawing, not one
  // mask per connection or pointer movement.
  const interiors: string[] = [];
  for (const node of scene.nodes) {
    if (node.kind === 'inspect') {
      const index = inspectIndex;
      inspectIndex += 1;
      const label = escapeXml(node.label);
      targets.push(
        `<rect x="${n(node.x)}" y="${n(node.y)}" width="${n(node.w)}" height="${n(node.h)}" rx="${n(node.r)}" pointer-events="all" class="${INSPECT_CLASS}" ${MAP_INSPECT_ATTRIBUTE}="${index}" tabindex="-1" role="button" aria-label="${label}"/>`,
      );
      continue;
    }
    if (node.kind !== 'hit') {
      marks.push(nodeToSvg(node, palette, true, anonymizeTileIds, still));
      continue;
    }
    const index = hitIndex;
    hitIndex += 1;
    const href = node.hit.navigable || node.hit.checkAddress ? hrefFor(index) : null;
    const width = node.artworkWidth ?? node.w;
    if (options?.linkClipId && width > 6 && node.h > 6) {
      interiors.push(
        `M${n(node.x + 3)} ${n(node.y + 3)}h${n(width - 6)}v${n(node.h - 6)}h-${n(width - 6)}Z`,
      );
    }
    const patrol = options?.patrolFor?.(node.hit);
    const hitTileAttr = ` ${MAP_TILE_NODE_ATTRIBUTE}="${escapeXml(resolveTileAttrId(node.hit.id, anonymizeTileIds))}"`;
    if (patrol) {
      marks.push(`<g${hitTileAttr}>${patrolBadgeToSvg(node, patrol.tone, palette, looked++)}</g>`);
    }
    // Said only where the tile does lead to the form that adds one.
    const adds = Boolean(node.hit.checkAddress) && href !== null;
    const label = escapeXml(
      [node.hit.name, node.hit.meta, patrol?.label, adds ? 'add a check' : '']
        .filter(Boolean)
        .join(', '),
    );
    const interactive = Boolean(href || node.hit.inspectTarget);
    const rect = `x="${n(node.x)}" y="${n(node.y)}" width="${n(node.w)}" height="${n(node.h)}" rx="${n(node.r)}" pointer-events="all" class="${interactive ? HIT_CLASS : HIT_STATIC_CLASS}"`;
    if (href) {
      targets.push(
        `<a href="${escapeXml(href)}" class="${LINK_CLASS}" ${MAP_HIT_ATTRIBUTE}="${index}"${hitTileAttr} aria-label="${label}"><rect ${rect} aria-hidden="true"/></a>`,
      );
      continue;
    }
    const role = node.hit.inspectTarget ? 'button' : 'img';
    targets.push(
      `<rect ${rect} ${MAP_HIT_ATTRIBUTE}="${index}"${hitTileAttr} tabindex="0" role="${role}" aria-label="${label}"/>`,
    );
  }
  if (options?.linkClipId) {
    const viewport = `M0 0H${n(scene.width)}V${n(scene.height)}H0Z`;
    marks.push(
      `<defs><clipPath id="${escapeXml(options.linkClipId)}"><path clip-rule="evenodd" d="${viewport}${interiors.join('')}"/></clipPath></defs>`,
    );
  }
  return { marks: marks.filter(Boolean), targets, still };
}

const sceneBody = ({ marks, targets }: MapSceneMarkup, between: string): string =>
  `<g aria-hidden="true">${marks.join(between)}</g>${targets.join('')}` +
  `<g ${MAP_RINGS_ATTRIBUTE}="" aria-hidden="true" pointer-events="none"></g>`;

/** The same drawing as one piece of markup. */
export const renderMapSceneBody = (...args: Parameters<typeof renderMapSceneMarkup>): string =>
  sceneBody(renderMapSceneMarkup(...args), '');

const MAP_STILL_CLASS = 'pulse-map-still';
const SVG_NAMESPACE = 'http://www.w3.org/2000/svg';

// The same target in the same place in the order: the same tile's, or the
// same header's or pill's.
const isSameMapTarget = (kept: Element, fresh: Element): boolean =>
  kept.tagName === fresh.tagName &&
  kept.getAttribute(MAP_HIT_ATTRIBUTE) === fresh.getAttribute(MAP_HIT_ATTRIBUTE) &&
  kept.getAttribute(MAP_TILE_NODE_ATTRIBUTE) === fresh.getAttribute(MAP_TILE_NODE_ATTRIBUTE) &&
  kept.getAttribute(MAP_INSPECT_ATTRIBUTE) === fresh.getAttribute(MAP_INSPECT_ATTRIBUTE);

// Makes the element on the page read exactly as the fresh one does, without
// replacing it. False where the two are not the same shape.
const adoptMapTarget = (kept: Element, fresh: Element): boolean => {
  if (kept.tagName !== fresh.tagName || kept.childElementCount !== fresh.childElementCount) {
    return false;
  }
  for (const name of kept.getAttributeNames()) {
    if (!fresh.hasAttribute(name)) kept.removeAttribute(name);
  }
  for (const name of fresh.getAttributeNames()) {
    const value = fresh.getAttribute(name) ?? '';
    if (kept.getAttribute(name) !== value) kept.setAttribute(name, value);
  }
  for (let index = 0; index < kept.children.length; index += 1) {
    if (!adoptMapTarget(kept.children[index], fresh.children[index])) return false;
  }
  return true;
};

// Between two marks while they are read, so that each mark's elements can be told
// from the next one's. Taken out before anything reaches the page.
const MARK_END = '<!---->';

const takeMarks = (group: Element): Element[][] => {
  const marks: Element[][] = [[]];
  for (const node of [...group.childNodes]) {
    if (node.nodeType === Node.COMMENT_NODE) {
      node.remove();
      marks.push([]);
    } else {
      marks[marks.length - 1].push(node as Element);
    }
  }
  return marks;
};

const readSvg = (svg: SVGSVGElement, markup: string): Element => {
  const read = svg.ownerDocument.createElementNS(SVG_NAMESPACE, 'svg');
  read.innerHTML = markup;
  return read;
};

interface DrawnScene {
  markup: MapSceneMarkup;
  group: Element;
  marks: Element[][];
  targets: Element[];
}

const drawnScenes = new WeakMap<SVGSVGElement, DrawnScene>();

const drawWhole = (svg: SVGSVGElement, markup: MapSceneMarkup): void => {
  const [group, ...targets] = readSvg(svg, sceneBody(markup, MARK_END)).children;
  const marks = takeMarks(group);
  svg.replaceChildren(group, ...targets);
  // The last one is the layer the page draws rings in.
  drawnScenes.set(svg, { markup, group, marks, targets: targets.slice(0, -1) });
};

const redrawMarks = (svg: SVGSVGElement, drawn: DrawnScene, next: string[]): void => {
  const old = drawn.markup.marks;
  let from = 0;
  let oldTo = old.length;
  let nextTo = next.length;
  // Where marks came or went, those before and after them can still be the same.
  if (oldTo !== nextTo) {
    while (from < oldTo && from < nextTo && old[from] === next[from]) from += 1;
    while (oldTo > from && nextTo > from && old[oldTo - 1] === next[nextTo - 1]) {
      oldTo -= 1;
      nextTo -= 1;
    }
  }
  const changed: number[] = [];
  for (let index = from; index < nextTo; index += 1) {
    if (index >= oldTo || old[index] !== next[index]) changed.push(index);
  }
  const fresh = changed.length
    ? takeMarks(readSvg(svg, changed.map((index) => next[index]).join(MARK_END)))
    : [];
  const after = drawn.marks[oldTo]?.[0] ?? null;
  const middle = drawn.marks.slice(from, oldTo);
  const added: Element[] = [];
  changed.forEach((index, at) => {
    const was = middle[index - from];
    if (was) {
      was[0].before(...fresh[at]);
      for (const element of was) element.remove();
    } else {
      added.push(...fresh[at]);
    }
    middle[index - from] = fresh[at];
  });
  for (const gone of middle.splice(nextTo - from)) for (const element of gone) element.remove();
  for (const element of added) drawn.group.insertBefore(element, after);
  drawn.marks = [...drawn.marks.slice(0, from), ...middle, ...drawn.marks.slice(oldTo)];
};

const redrawTargets = (svg: SVGSVGElement, drawn: DrawnScene, next: string[]): void => {
  const changed = next.flatMap((markup, index) =>
    markup === drawn.markup.targets[index] ? [] : [index],
  );
  if (changed.length === 0) return;
  const fresh = [...readSvg(svg, changed.map((index) => next[index]).join('')).children];
  changed.forEach((index, at) => {
    const kept = drawn.targets[index];
    if (isSameMapTarget(kept, fresh[at]) && adoptMapTarget(kept, fresh[at])) return;
    kept.replaceWith(fresh[at]);
    drawn.targets[index] = fresh[at];
  });
};

/**
 * Puts a drawing from `renderMapSceneMarkup` into the page's SVG, or empties it.
 *
 * Only what has changed since the last drawing is read and put in. Most of a
 * large map is the same from one refresh to the next, and the browser reads,
 * measures and paints again everything that is replaced.
 *
 * A target is kept where the new drawing has the same target in the same
 * place, and takes its position, label and link: a refresh that changes
 * readings, which is most of them, then leaves the element under the pointer
 * or the keyboard where it is. Replacing every target on every refresh dropped
 * a press that a refresh landed in the middle of, and a hover that had not
 * finished had nothing left to finish on. A target whose resource has changed
 * is replaced, and a drawing with a different number of targets is replaced
 * whole.
 */
export function drawMapSceneBody(svg: SVGSVGElement, markup: MapSceneMarkup | null): void {
  if (!markup) {
    svg.replaceChildren();
    drawnScenes.delete(svg);
    return;
  }
  svg.classList.toggle(MAP_STILL_CLASS, markup.still);
  const drawn = drawnScenes.get(svg);
  if (
    !drawn ||
    drawn.group.parentNode !== svg ||
    drawn.markup.targets.length !== markup.targets.length
  ) {
    drawWhole(svg, markup);
    return;
  }
  redrawMarks(svg, drawn, markup.marks);
  redrawTargets(svg, drawn, markup.targets);
  drawn.markup = markup;
}

/**
 * Toggles spotlight dimming on an interactive map SVG without re-rendering markup.
 * Passing `null` or an empty set restores every tile to full brightness.
 */
export function applyMapSpotlight(
  svg: SVGSVGElement | undefined,
  highlightedIds: ReadonlySet<string> | null,
  options?: { anonymizeTileIds?: boolean },
): void {
  if (!svg) return;
  const active = highlightedIds !== null && highlightedIds.size > 0;
  const anonymizeTileIds = options?.anonymizeTileIds ?? false;
  const keys =
    active && anonymizeTileIds
      ? new Set([...highlightedIds].map((id) => anonymizeMapTileId(id)))
      : highlightedIds;
  // Nothing is lit, and nothing was: there is no mark to change.
  if (!active && !svg.classList.contains(MAP_SPOTLIGHT_CLASS)) return;
  svg.classList.toggle(MAP_SPOTLIGHT_CLASS, active);
  const tagged = svg.querySelectorAll(`[${MAP_TILE_NODE_ATTRIBUTE}]`);
  for (const el of tagged) {
    const id = el.getAttribute(MAP_TILE_NODE_ATTRIBUTE);
    el.classList.toggle(MAP_SPOTLIGHT_LIT_CLASS, Boolean(active && id && keys?.has(id)));
  }
}

/** Maximum number of curved connection arcs drawn when hovering or focusing one tile. */
export const MAP_MAX_LINK_ARCS = 16;

type HitSceneNode = Extract<SceneNode, { kind: 'hit' }>;

type LabelBox = { x: number; y: number; w: number; h: number };

// Hit boxes cover the tile artwork. Section headings and other standalone
// captions also need room, but the enclosing host frames can carry labels.
function linkLabelObstacles(scene: MapScene): LabelBox[] {
  const boxes: LabelBox[] = [];
  for (const node of scene.nodes) {
    if (node.kind === 'hit' && node.artworkWidth) {
      boxes.push({ x: node.x, y: node.y, w: node.artworkWidth, h: node.h });
    } else if (node.kind === 'hit' || node.kind === 'inspect') {
      boxes.push(node);
    } else if (node.kind === 'text' && !node.tileId) {
      const w =
        estimateTextWidth(node.text, { fontPx: node.size }) +
        (node.caps ? node.text.length * 0.6 : 0);
      const x = node.x - (node.anchor === 'end' ? w : node.anchor === 'middle' ? w / 2 : 0);
      boxes.push({ x, y: node.y - node.size, w, h: node.size * 1.3 });
    }
  }
  return boxes;
}

// Route along the outside of a row or column. A centre-to-centre curve
// crosses the very names and icons that the user is trying to trace.
// Where the tiles share neither axis, use the facing edges across the gap.
function linkArc(scene: MapScene, from: HitSceneNode, to: HitSceneNode, reverse = false) {
  let sx = from.x + from.w / 2;
  let sy = from.y + from.h / 2;
  let tx = to.x + to.w / 2;
  let ty = to.y + to.h / 2;
  const dx = tx - sx;
  const dy = ty - sy;
  const bend = reverse ? 64 : Math.min(48, Math.max(18, Math.hypot(dx, dy) * 0.18));
  const columnGap = Math.abs(dx) - (from.w + to.w) / 2;
  const rowGap = Math.abs(dy) - (from.h + to.h) / 2;
  let cx = (sx + tx) / 2;
  let cy = (sy + ty) / 2;
  if (rowGap < 0) {
    const above = Math.min(from.y, to.y);
    const below = scene.height - Math.max(from.y + from.h, to.y + to.h);
    const top = (above >= 16 || above >= below) !== reverse;
    sy = top ? from.y : from.y + from.h;
    ty = top ? to.y : to.y + to.h;
    // A shallow arc fits between the top edge and the group heading.
    const lift = reverse ? bend : Math.min(22, Math.max(8, Math.abs(dx) * 0.075));
    cy = top ? Math.min(sy, ty) - lift : Math.max(sy, ty) + lift;
  } else if (columnGap < 0 && (rowGap >= 32 || Math.abs(dx) < Math.min(from.w, to.w) / 2)) {
    const left = Math.min(from.x, to.x);
    const right = scene.width - Math.max(from.x + from.w, to.x + to.w);
    // On a grid, leave the gap between adjacent columns free.
    const countOnRight = (from.artworkWidth ?? from.w) > from.w || (to.artworkWidth ?? to.w) > to.w;
    const useRight = !countOnRight && (dx === 0 ? left >= right : dx > 0) !== reverse;
    sx = useRight ? from.x + from.w : from.x;
    tx = useRight ? to.x + to.w : to.x;
    cx = useRight ? Math.max(sx, tx) + bend : Math.min(sx, tx) - bend;
  } else {
    sy += (Math.sign(dy) * from.h) / 2;
    ty -= (Math.sign(dy) * to.h) / 2;
    cy = (sy + ty) / 2;
    if (columnGap >= 0 && columnGap < 16) {
      // Two adjacent columns can have another tile directly below the
      // source. Use the gutter between them to reach a more distant row.
      sx += Math.sign(dx) * (from.w / 2 - 8);
      tx -= Math.sign(dx) * (to.w / 2 - 8);
      cx = (sx + tx) / 2;
      cy = reverse ? sy : ty;
    } else {
      cx += Math.sign(dx) * (reverse ? -bend : bend);
    }
  }
  return {
    sx,
    sy,
    tx,
    ty,
    cx: Math.max(0, Math.min(scene.width, cx)),
    cy: Math.max(0, Math.min(scene.height, cy)),
  };
}

function placeLinkLabel(
  scene: MapScene,
  occupied: LabelBox[],
  text: string,
  paths: ReturnType<typeof linkArc>[],
) {
  const w = Math.max(36, estimateTextWidth(text, { fontPx: 9.5 }) + 12);
  const h = 15;
  const gap = 2;
  // Follow the curve from its midpoint out. Try the opposite side only
  // when the label will not fit on the short path.
  for (const path of paths) {
    const { sx, sy, tx, ty, cx, cy } = path;
    for (let step = 0; step < 15; step++) {
      const t = 0.5 + ((step % 2 ? -1 : 1) * Math.ceil(step / 2)) / 16;
      const u = 1 - t;
      const mid = u * u * sx + 2 * u * t * cx + t * t * tx;
      const y = u * u * sy + 2 * u * t * cy + t * t * ty - h / 2;
      if (y < gap || y + h + gap > scene.height) continue;
      // The arc must pass through the pill, even for a long route name.
      // Leave the rounded ends clear when the centre is obstructed.
      for (const x of [mid - w / 2, mid - 6, mid - w + 6]) {
        if (x < gap || x + w + gap > scene.width) continue;
        if (
          occupied.some(
            (box) =>
              x < box.x + box.w + gap &&
              x + w + gap > box.x &&
              y < box.y + box.h + gap &&
              y + h + gap > box.y,
          )
        )
          continue;
        occupied.push({ x, y, w, h });
        return { x, y, w, h, path, text };
      }
    }
  }
  return undefined;
}

/**
 * A ring round every tile that a connection joins to the given one, paired with
 * static curved arcs from the hovered or focused tile to its linked peers
 * (capped at MAP_MAX_LINK_ARCS so busy hosts stay legible). Configured
 * relationships are always drawn as static lines because per-edge throughput is
 * not measured separately from each resource's own counters. Shown only
 * interactively while a tile is pointed at or focused, never in static exports.
 */
export function renderMapLinkRings(
  scene: MapScene,
  of: MapHit,
  palette: MapPalette,
  linkClipId?: string,
): string {
  const linked = new Set(of.linked ?? []);
  if (linked.size === 0) return '';
  let source: HitSceneNode | undefined;
  const targets: HitSceneNode[] = [];
  const captioned = new Set<string>();
  for (const node of scene.nodes) {
    if (node.kind === 'text' && node.tileId) {
      const label = of.linkLabels?.[node.tileId];
      // A live rate can share the caption with the full relationship.
      if (label && (node.text === label || node.text.endsWith(` · ${label}`)))
        captioned.add(node.tileId);
    }
    if (node.kind !== 'hit') continue;
    if (node.hit.id === of.id) source = node;
    if (linked.has(node.hit.id)) targets.push(node);
  }
  if (targets.length === 0) return '';

  const halos: string[] = [];
  const arcs: string[] = [];
  const dots = new Set<string>();
  const labelPills: string[] = [];
  if (source) {
    const drawnTargets = targets.slice(0, MAP_MAX_LINK_ARCS);
    const occupied =
      drawnTargets.length <= 6 && of.linkLabels ? linkLabelObstacles(scene) : undefined;
    for (const target of drawnTargets) {
      const path = linkArc(scene, source, target);
      const rawLabel = of.linkLabels?.[target.hit.id]?.trim();
      const text =
        rawLabel && rawLabel.length > 24 ? `${rawLabel.slice(0, 23).trimEnd()}…` : rawLabel;
      const label =
        occupied && text && !captioned.has(target.hit.id)
          ? placeLinkLabel(scene, occupied, text, [path, linkArc(scene, source, target, true)])
          : undefined;
      const { sx, sy, tx, ty, cx, cy } = label?.path ?? path;
      const d = `M${n(sx)} ${n(sy)} Q${n(cx)} ${n(cy)} ${n(tx)} ${n(ty)}`;
      halos.push(
        `<path d="${d}" fill="none" stroke="${palette.surface}" stroke-width="4" stroke-opacity="0.72" class="pulse-map-link-halo"/>`,
      );
      arcs.push(
        `<path d="${d}" fill="none" stroke="${palette.accent}" stroke-width="1.5" stroke-opacity="0.65" class="pulse-map-link-arc"/>`,
      );
      for (const [x, y] of [
        [sx, sy],
        [tx, ty],
      ]) {
        dots.add(
          `<circle cx="${n(x)}" cy="${n(y)}" r="2.5" fill="${palette.accent}" fill-opacity="0.85"/>`,
        );
      }
      if (label) {
        const { x, y, w, h } = label;
        labelPills.push(
          `<g class="pulse-map-link-label">` +
            `<rect x="${n(x)}" y="${n(y)}" width="${n(w)}" height="${h}" rx="4" fill="${palette.surface}" stroke="${palette.accent}" stroke-opacity="0.55" stroke-width="1"/>` +
            `<text x="${n(x + w / 2)}" y="${n(y + h / 2 + 3.2)}" font-size="9.5" font-weight="500" text-anchor="middle" fill="${palette.text}">${escapeXml(label.text)}</text>` +
            `</g>`,
        );
      }
    }
  }

  const rings = targets
    .map(
      (node) =>
        `<rect x="${n(node.x)}" y="${n(node.y)}" width="${n(node.w)}" height="${n(node.h)}" rx="${n(node.r)}" fill="${palette.accent}" fill-opacity="0.06" stroke="${palette.accent}" stroke-width="1.5"/>`,
    )
    .join('');

  const lines = halos.join('') + arcs.join('');
  const clipped = linkClipId ? `<g clip-path="url(#${escapeXml(linkClipId)})">${lines}</g>` : lines;
  return `${clipped}${[...dots].join('')}${rings}${labelPills.join('')}`;
}

/**
 * A ring round every tile attached to the given planned network. Shown only
 * interactively while a network pill is pointed at or focused, never in static
 * exports.
 */
export function renderMapNetworkRings(scene: MapScene, networkId: string, color: string): string {
  if (!networkId) return '';
  const paint = escapeXml(color);
  return scene.nodes
    .filter(
      (node): node is HitSceneNode =>
        node.kind === 'hit' && Boolean(node.hit.segmentIds?.includes(networkId)),
    )
    .map(
      (node) =>
        `<rect x="${n(node.x)}" y="${n(node.y)}" width="${n(node.w)}" height="${n(node.h)}" rx="${n(node.r)}" fill="${paint}" fill-opacity="0.08" stroke="${paint}" stroke-width="2" class="pulse-map-network-ring"/>`,
    )
    .join('');
}

/**
 * The tile a tap chose, shaded and outlined. A pointer shows which tile its
 * card is about by resting on it. A finger has gone by the time the card is
 * read, so the tile is marked instead.
 */
export function renderMapTappedTile(scene: MapScene, of: MapHit, palette: MapPalette): string {
  const node = scene.nodes.find(
    (candidate) => candidate.kind === 'hit' && candidate.hit.id === of.id,
  );
  return node?.kind === 'hit'
    ? `<rect x="${n(node.x)}" y="${n(node.y)}" width="${n(node.w)}" height="${n(node.h)}" rx="${n(node.r)}" fill="${palette.muted}" fill-opacity="0.2" stroke="${palette.text}" stroke-width="1.5"/>`
    : '';
}

/** A complete, self-contained SVG document for a scene. */
export function renderMapSceneToSvg(scene: MapScene, palette: MapPalette): string {
  const body = scene.nodes.map((node) => nodeToSvg(node, palette, false)).join('');
  return (
    `<svg xmlns="http://www.w3.org/2000/svg" width="${scene.width}" height="${scene.height}" ` +
    `viewBox="0 0 ${scene.width} ${scene.height}" font-family="${escapeXml(MAP_FONT_FAMILY)}">` +
    `<rect width="${scene.width}" height="${scene.height}" fill="${palette.surface}"/>${body}</svg>`
  );
}
