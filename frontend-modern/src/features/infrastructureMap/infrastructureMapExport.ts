import { layoutServiceDiagram } from './infrastructureMapDiagram';
import type { MapDensity, MapLayoutMode, MapScene } from './infrastructureMapLayout';
import { formatMapTotalLabel, type InfrastructureMapModel } from './infrastructureMapModel';
import { MAP_PALETTES, renderMapSceneToSvg, type MapPalette } from './infrastructureMapRender';
import {
  buildServiceDiagram,
  countDiagramResources,
  DIAGRAM_MAX_TILES_PER_GROUP,
  type ServiceDiagramFilter,
} from './infrastructureMapServices';

/**
 * The shareable image: the same model the page draws, laid out at a poster
 * width of its own with a title above it. Nothing leaves the browser; the
 * file is built and saved locally.
 */

// The diagram reads best wide: its boxes sit side by side in a row. The image
// is as wide as it takes to keep the layers from wrapping, within these.
const EXPORT_WIDTHS = [1480, 1640, 1800, 1960] as const;
// A wider image has to be this much shorter to be worth its width.
const EXPORT_WIDER_GAIN = 0.92;
const EXPORT_SCALE = 2;
// Browsers refuse canvases past roughly 16k pixels a side; beyond that the
// image is still saved, as the SVG it was drawn from.
const MAX_CANVAS_SIDE = 16000;

export interface MapExportOptions {
  title: string;
  density: MapDensity;
  palette: MapPalette;
  layoutMode?: MapLayoutMode;
  filter?: ServiceDiagramFilter;
  visibleCollectionErrorCount?: number;
  visibleStaleCount?: number;
  now?: Date;
}

/** Small tiles hold twice as many to a box before the rest fold into one. */
export const resolveDiagramTileLimit = (density: MapDensity): number =>
  density === 'marks' ? DIAGRAM_MAX_TILES_PER_GROUP * 2 : DIAGRAM_MAX_TILES_PER_GROUP;

/**
 * The page draws with references to the theme's variables. A saved file has
 * no theme to refer to, so each reference is read off the page into the
 * literal colour it currently stands for.
 */
export const resolveMapPalette = (palette: MapPalette, dark: boolean): MapPalette => {
  const fallback = dark ? MAP_PALETTES.dark : MAP_PALETTES.light;
  if (typeof document === 'undefined') return fallback;
  const style = getComputedStyle(document.documentElement);
  const resolved = { ...fallback };
  for (const key of Object.keys(palette) as Array<keyof MapPalette>) {
    let candidate = palette[key].trim();
    for (let depth = 0; depth < 4; depth += 1) {
      const match = /^var\(\s*(--[\w-]+)(?:\s*,\s*([^)]+))?\s*\)$/.exec(candidate);
      if (!match) break;
      const next = style.getPropertyValue(match[1]).trim();
      candidate = next || (match[2]?.trim() ?? '');
      if (!candidate) break;
    }
    if (candidate && !candidate.includes('var(')) resolved[key] = candidate;
  }
  return resolved;
};

const resolveExportDate = (now?: Date): string => {
  const candidate = now && Number.isFinite(now.getTime()) ? now : new Date();
  return candidate.toISOString().slice(0, 10);
};

export function buildMapExportSvg(
  model: InfrastructureMapModel,
  options: MapExportOptions,
): { svg: string; width: number; height: number } {
  const date = resolveExportDate(options.now);
  const diagram = buildServiceDiagram(model, {
    maxTilesPerGroup: resolveDiagramTileLimit(options.density),
    ...(options.filter ? { filter: options.filter } : {}),
  });
  // The picture can travel without the page. Never include raw search
  // strings, resource identifiers or network names in its scope.
  const filters = [
    options.filter?.attentionOnly && 'Critical & warning',
    options.filter?.activeTrafficOnly && 'Active traffic',
    options.filter?.networkId && 'Network filter',
    options.filter?.query?.trim() && 'Search results',
  ].filter(Boolean);
  const latest = model.latestSampleAtMs && new Date(model.latestSampleAtMs);
  const facts = [
    model.liveSamplesExpired
      ? options.visibleCollectionErrorCount
        ? 'Collections failed and readings are stale'
        : 'Stale readings'
      : options.visibleCollectionErrorCount && options.visibleStaleCount
        ? 'Some collections failed and other readings are stale'
        : options.visibleCollectionErrorCount
          ? 'Some collections failed'
          : options.visibleStaleCount
            ? 'Some readings are stale'
            : '',
    latest && Number.isFinite(latest.getTime())
      ? 'Latest sample ' + latest.toISOString().slice(0, 16).replace('T', ' ') + ' UTC'
      : '',
  ].filter(Boolean);
  if (filters.length) {
    const total = countDiagramResources(buildServiceDiagram(model));
    const shown = Math.min(countDiagramResources(diagram), total);
    facts.push(
      'Filtered (' + filters.join(', ') + ')',
      'Showing ' + shown.toLocaleString() + ' of ' + total.toLocaleString() + ' resources',
    );
  } else {
    facts.push(
      ...model.totals.map(
        (total) => `${total.count.toLocaleString()} ${formatMapTotalLabel(total)}`,
      ),
    );
  }
  const header = {
    title: options.title,
    facts,
    footer: `Drawn by Pulse · ${date}`,
    ...(diagram.hasLinkSpeeds ? { showLinkSpeedKey: true } : {}),
  };
  // Nobody can hover a saved image, so every name is written out, on two
  // lines when it needs them.
  const layoutAt = (width: number): MapScene =>
    layoutServiceDiagram(diagram, {
      width,
      density: options.density,
      header,
      wrapNames: true,
      liveTraffic: false,
      ...(options.layoutMode ? { layoutMode: options.layoutMode } : {}),
    });
  let scene = layoutAt(EXPORT_WIDTHS[0]);
  for (const width of EXPORT_WIDTHS.slice(1)) {
    const wider = layoutAt(width);
    if (wider.height <= scene.height * EXPORT_WIDER_GAIN) scene = wider;
  }
  return {
    svg: renderMapSceneToSvg(scene, options.palette),
    width: scene.width,
    height: scene.height,
  };
}

const saveBlob = (blob: Blob, filename: string): void => {
  const url = URL.createObjectURL(blob);
  const link = document.createElement('a');
  link.href = url;
  link.download = filename;
  document.body.appendChild(link);
  link.click();
  link.remove();
  // The download reads the URL after the click returns.
  window.setTimeout(() => URL.revokeObjectURL(url), 10_000);
};

const svgToPngBlob = (svg: string, width: number, height: number): Promise<Blob> =>
  new Promise((resolve, reject) => {
    const url = URL.createObjectURL(new Blob([svg], { type: 'image/svg+xml;charset=utf-8' }));
    const image = new Image();
    image.onload = () => {
      URL.revokeObjectURL(url);
      const canvas = document.createElement('canvas');
      canvas.width = width * EXPORT_SCALE;
      canvas.height = height * EXPORT_SCALE;
      const context = canvas.getContext('2d');
      if (!context) {
        reject(new Error('No drawing context'));
        return;
      }
      context.drawImage(image, 0, 0, canvas.width, canvas.height);
      canvas.toBlob(
        (blob) => (blob ? resolve(blob) : reject(new Error('Image encoding failed'))),
        'image/png',
      );
    };
    image.onerror = () => {
      URL.revokeObjectURL(url);
      reject(new Error('Image rendering failed'));
    };
    image.src = url;
  });

export type MapExportFormat = 'png' | 'svg';

/** Saves the map as an image and reports which format was written. */
export async function downloadMapImage(
  model: InfrastructureMapModel,
  options: MapExportOptions,
): Promise<MapExportFormat> {
  const { svg, width, height } = buildMapExportSvg(model, options);
  const date = resolveExportDate(options.now);
  const basename = `pulse-map-${date}`;
  const fits = width * EXPORT_SCALE <= MAX_CANVAS_SIDE && height * EXPORT_SCALE <= MAX_CANVAS_SIDE;
  if (fits) {
    try {
      saveBlob(await svgToPngBlob(svg, width, height), `${basename}.png`);
      return 'png';
    } catch {
      // Fall through: the SVG is the same picture and always saves.
    }
  }
  saveBlob(new Blob([svg], { type: 'image/svg+xml;charset=utf-8' }), `${basename}.svg`);
  return 'svg';
}
