import {
  For,
  Show,
  batch,
  createEffect,
  createMemo,
  createSignal,
  createUniqueId,
  on,
  onCleanup,
  onMount,
  untrack,
  useContext,
  type Component,
} from 'solid-js';
import { Dynamic } from 'solid-js/web';
import ActivityIcon from 'lucide-solid/icons/activity';
import CircleCheckIcon from 'lucide-solid/icons/circle-check';
import DownloadIcon from 'lucide-solid/icons/download';
import EyeOffIcon from 'lucide-solid/icons/eye-off';
import GlobeIcon from 'lucide-solid/icons/globe';
import MapIcon from 'lucide-solid/icons/map';
import NetworkIcon from 'lucide-solid/icons/network';
import PinIcon from 'lucide-solid/icons/pin';
import SearchIcon from 'lucide-solid/icons/search';
import TriangleAlertIcon from 'lucide-solid/icons/triangle-alert';
import XIcon from 'lucide-solid/icons/x';
import ZoomInIcon from 'lucide-solid/icons/zoom-in';
import ZoomOutIcon from 'lucide-solid/icons/zoom-out';
import { A } from '@solidjs/router';
import {
  recordInfrastructureMapExport,
  recordInfrastructureMapOpen,
} from '@/api/infrastructureMapActivity';
import { Button, ButtonLink } from '@/components/shared/Button';
import { EmptyState } from '@/components/shared/EmptyState';
import { FilterButtonGroup } from '@/components/shared/FilterButtonGroup';
import { FeaturePreviewTag } from '@/components/FeatureRelease';
import { InlineNotice } from '@/components/shared/InlineNotice';
import { PageHeader } from '@/components/shared/PageHeader';
import { StatusDot } from '@/components/shared/StatusDot';
import { hideTooltip, showPressedTooltip } from '@/components/shared/Tooltip';
import { buildAvailabilityTargetAddPath } from '@/components/Settings/availabilitySettingsModel';
import { buildInfrastructureWorkspacePath } from '@/components/Settings/infrastructureWorkspaceModel';
import { useDarkMode, WebSocketContext } from '@/contexts/appRuntime';
import { useBreakpoint } from '@/hooks/useBreakpoint';
import { useKioskMode } from '@/hooks/useKioskMode';
import {
  patrolPresenceFor,
  patrolPresenceForAny,
  showsPatrolTab,
  usePatrolPresence,
  type PatrolPresence,
} from '@/features/patrol/patrolPresence';
import { buildPatrolWorkspacePath } from '@/features/patrol/patrolWorkspaceRouting';
import { buildResourcePagePath } from '@/features/platformNavigation/resourcePagePath';
import { useObservedElementWidth } from '@/hooks/useObservedElementWidth';
import { REDUCED_MOTION_QUERY } from '@/components/shared/animatedNumberModel';
import { useResources } from '@/hooks/useResources';
import { sessionCanReadSettings } from '@/stores/sessionCapabilities';
import { presentationPolicyIsReadOnly } from '@/stores/sessionPresentationPolicy';
import {
  sessionCanReadAvailabilitySettings,
  sessionCanReadInfrastructureSettings,
} from '@/stores/sessionSettingsCapabilities';
import { MAP_DOC_URL } from '@/utils/docsLinks';
import type { Resource } from '@/types/resource';
import { formatBytes, formatRelativeTime, formatSpeed } from '@/utils/format';
import {
  getServerNow,
  useRelativeTimeNow,
  useServerClockOffsetMs,
} from '@/utils/relativeTimeClock';
import type { StatusIndicatorVariant } from '@/utils/status';
import { formatTemperature } from '@/utils/temperature';
import { showError, showSuccess } from '@/utils/toast';
import {
  MapInspectorBar,
  type MapInspectorField,
  type MapInspectorSummary,
} from './MapInspectorBar';
import { MapOptionsMenu, type MapOptionGroup } from './MapOptionsMenu';
import type { MapNavigation } from './useMapNavigation';
import './infrastructureMap.css';
import {
  formatBackupAge,
  formatCompactUptime,
  InfrastructureMapDrawer,
} from './InfrastructureMapDrawer';
import {
  type FitMemory,
  fitServiceDiagram,
  fitServiceDiagramToWidth,
  flowServiceDiagram,
  MAP_READABLE_SCALE,
} from './infrastructureMapDiagram';
import {
  downloadMapImage,
  resolveDiagramTileLimit,
  resolveMapPalette,
} from './infrastructureMapExport';
import { formatLiveActivitySubtitle, tileActivityTier } from './infrastructureMapHostDiagram';
import {
  isMapMoveKey,
  MAP_NAMES_ITEM_LIMIT,
  nextMapHitIndex,
  resolveDefaultMapDensity,
  type MapDensity,
  type MapHit,
  type MapInspectTarget,
  type MapLayoutMode,
  type MapNetworkTone,
} from './infrastructureMapLayout';
import {
  anonymizeInfrastructureMapModel,
  buildInfrastructureMapModel,
  hasCollectionErrorMapResourceTelemetry,
  hasStaleMapResourceTelemetry,
  isSampleTimestampExpired,
  MAP_LINK_SATURATED_PERCENT,
  MAP_LIVE_SAMPLE_MAX_AGE_MS,
  MAP_TRAFFIC_ACTIVE_BYTES,
  formatMapMemory,
  memoryPressureOf,
} from './infrastructureMapModel';
import {
  applyMapSpotlight,
  drawMapSceneBody,
  MAP_HIT_ATTRIBUTE,
  MAP_INSPECT_ATTRIBUTE,
  MAP_PAGE_PALETTES,
  MAP_PATROL_MARK,
  MAP_RINGS_ATTRIBUTE,
  renderMapLinkRings,
  renderMapNetworkRings,
  renderMapSceneMarkup,
  renderMapTappedTile,
} from './infrastructureMapRender';
import {
  buildServiceDiagram,
  collectActiveTrafficTiles,
  collectDiagramGroups,
  countDiagramResources,
  mapConnectionPreview,
  formatMapLatency,
  formatMapLinkSpeed,
  type DiagramNetwork,
  type DiagramTile,
  type ServiceDiagram,
  type ServiceDiagramFilter,
} from './infrastructureMapServices';

// The same dots the tiles carry, drawn with the shared status dot.
const LEGEND: Array<[StatusIndicatorVariant, string]> = [
  ['success', 'Healthy'],
  ['warning', 'Needs attention'],
  ['danger', 'Critical'],
  ['muted', 'Not reporting'],
];

const DENSITY_OPTIONS: Array<{ value: MapDensity; label: string; title: string }> = [
  // "Detailed", not "Names": beside it sits Hide names, which is about
  // sharing the picture, and two controls with "names" in them read as one.
  { value: 'names', label: 'Detailed', title: 'Write the name of every guest and container' },
  { value: 'marks', label: 'Compact', title: 'Draw each guest and container as its icon only' },
];

const LAYOUT_OPTIONS: Array<{
  value: MapLayoutMode;
  label: string;
  compactLabel: string;
  title: string;
}> = [
  {
    value: 'hosts',
    label: 'By host',
    compactLabel: 'By host',
    title: 'Group guests, stacks, and storage inside each host',
  },
  {
    value: 'roles',
    label: 'By role',
    compactLabel: 'By role',
    title: 'Group services by purpose across the estate',
  },
];

// What the page keeps below the drawing: the panel's padding and one line of
// legend. The navigation bar fixed to the bottom of a window that is not
// wide, and any further lines the legend wraps to, are measured.
const SPACE_BELOW = 60;
const LEGEND_LINE = 16;
// The bar publishes its own height, and 0 where it is not shown.
const NAV_HEIGHT_VARIABLE = '--pulse-mobile-nav-height';
const MIN_MAP_HEIGHT = 240;
// Narrower than this is a phone. There the map is drawn at full size in one
// column and the page scrolls, as every page on a phone does: fitted to one
// screen, a large estate's tiles are 13px and its text 4px.
const PHONE_WINDOW = 768;
// On a window too short to hold the map at a readable size on one screen, the
// page scrolls. Half a screen more is tried first. Past that the map is
// fitted to the width at a size comfortable to read, on a page of a few
// screens at most. An estate that would need more stays on one screen, an
// overview to zoom into: twenty screens of tiles is a list, not a map.
const MAP_SCROLL_FIRST_SCREENS = 1.5;
const MAP_NAMED_SCREENS = 2;
const MAP_SCROLL_SCALE = 1;
const MAP_SCROLL_MAX_SCREENS = 4;
const MAP_SCROLL_AREA_SLACK = 1.5;

const MIN_ZOOM = 1;
const MAX_ZOOM = 4;
const ZOOM_STEP = 0.25;
const MAX_WHEEL_STEP = 22;
const DRAG_THRESHOLD_PX = 4;

// The name a new check for the gateway starts with. The owner can change it.
const UNMONITORED_CHECK_NAME = 'Gateway';

export const INFRASTRUCTURE_MAP_PREFS_KEY = 'pulse.infrastructureMap.prefs';

interface InfrastructureMapPrefs {
  layoutMode?: MapLayoutMode;
  density?: MapDensity;
  liveTraffic?: boolean;
}

const readInitialMapPrefs = (): {
  layoutMode: MapLayoutMode;
  densityChoice: MapDensity | null;
  liveTraffic: boolean;
} => {
  const defaults = {
    layoutMode: 'hosts' as MapLayoutMode,
    densityChoice: null as MapDensity | null,
    liveTraffic: true,
  };
  if (typeof localStorage === 'undefined') return defaults;
  try {
    const raw = localStorage.getItem(INFRASTRUCTURE_MAP_PREFS_KEY);
    if (!raw) return defaults;
    const parsed: unknown = JSON.parse(raw);
    if (!parsed || typeof parsed !== 'object') return defaults;
    const record = parsed as Record<string, unknown>;
    return {
      layoutMode:
        record.layoutMode === 'hosts' || record.layoutMode === 'roles'
          ? record.layoutMode
          : defaults.layoutMode,
      densityChoice:
        record.density === 'names' || record.density === 'marks'
          ? record.density
          : defaults.densityChoice,
      liveTraffic:
        typeof record.liveTraffic === 'boolean' ? record.liveTraffic : defaults.liveTraffic,
    };
  } catch {
    return defaults;
  }
};

const countVisibleFreshnessIssues = (
  diagram: ServiceDiagram | null,
  layoutMode: MapLayoutMode,
  byId: ReadonlyMap<string, Resource>,
): { collectionError: number; stale: number } => {
  if (!diagram) return { collectionError: 0, stale: 0 };
  const seen = new Set<string>();
  let collectionError = 0;
  let stale = 0;
  const visit = (tile: DiagramTile) => {
    if (seen.has(tile.id)) return;
    seen.add(tile.id);
    const resource = byId.get(tile.id);
    if (tile.hasCollectionError || hasCollectionErrorMapResourceTelemetry(resource)) {
      collectionError += 1;
      return;
    }
    if (tile.health === 'stale' || hasStaleMapResourceTelemetry(resource)) {
      stale += 1;
    }
  };
  for (const tile of diagram.gateways) visit(tile);
  if (layoutMode === 'hosts') {
    for (const tile of diagram.access?.allTiles ?? []) visit(tile);
    for (const frame of diagram.hostFrames) {
      visit(frame.host);
      for (const tile of frame.allTiles) visit(tile);
      for (const pool of frame.pools) visit(pool);
      for (const pool of frame.clusterPools ?? []) visit(pool);
    }
    for (const tile of diagram.sharedStorage?.allTiles ?? []) visit(tile);
    for (const tile of diagram.backups?.allTiles ?? []) visit(tile);
    for (const tile of diagram.checks?.allTiles ?? []) visit(tile);
    return { collectionError, stale };
  }
  for (const group of collectDiagramGroups(diagram)) {
    for (const tile of group.allTiles) visit(tile);
  }
  return { collectionError, stale };
};

const formatNetTelemetry = (rxBytes?: number, txBytes?: number): string => {
  if (rxBytes === undefined && txBytes === undefined) return '';
  const rx = rxBytes ?? 0;
  const tx = txBytes ?? 0;
  const total = rx + tx;
  if (total <= 0) return '';
  if (total < 1024) return 'Net <1 KB/s';
  return `Net ↓ ${formatSpeed(rx)} ↑ ${formatSpeed(tx)}`;
};

const formatDiskTelemetry = (readBytes?: number, writeBytes?: number): string => {
  if (readBytes === undefined && writeBytes === undefined) return '';
  const read = readBytes ?? 0;
  const write = writeBytes ?? 0;
  const total = read + write;
  if (total <= 0) return '';
  if (total < 1024) return 'Disk <1 KB/s';
  if (read > 0 && write > 0) return `Disk R ${formatSpeed(read)} W ${formatSpeed(write)}`;
  if (read > 0) return `Disk R ${formatSpeed(read)}`;
  return `Disk W ${formatSpeed(write)}`;
};

const formatDockerNetworks = (networks?: string[]): string => {
  if (!networks?.length) return '';
  const shown = networks.slice(0, 2).join(', ');
  const extra = networks.length > 2 ? ` +${networks.length - 2}` : '';
  return `Docker net: ${shown}${extra}`;
};

const formatProbeAndLatency = (probeSummary?: string, latencyMs?: number): string => {
  const latency = latencyMs !== undefined ? formatMapLatency(latencyMs) : '';
  if (probeSummary && latency) return `${probeSummary} · ${latency}`;
  if (probeSummary) return probeSummary;
  return latency ? `Latency ${latency}` : '';
};

const NETWORK_TONES: readonly MapNetworkTone[] = ['net0', 'net1', 'net2', 'net3', 'net4', 'net5'];

const networkTone = (colorIndex: number): MapNetworkTone => NETWORK_TONES[colorIndex] ?? 'netOther';

const formatHitLinkSpeed = (speedMbps?: number, utilizationPercent?: number): string => {
  if (!speedMbps) return '';
  if (utilizationPercent === undefined) return `Link ${formatMapLinkSpeed(speedMbps)}`;
  const base = `Link ${formatMapLinkSpeed(speedMbps)} (${utilizationPercent}%)`;
  return utilizationPercent >= MAP_LINK_SATURATED_PERCENT ? `${base} · Link busy` : base;
};

const formatHostRam = (bytes?: number): string => {
  if (!bytes || bytes <= 0) return '';
  const formatted = formatBytes(bytes).replace(/(\.\d*?[1-9])0+(?=\s)|\.0+(?=\s)/, '$1');
  return `${formatted} RAM`;
};

const formatHostSpecs = (hit: MapHit): string =>
  [
    hit.cpuCores && hit.cpuCores > 0
      ? `${hit.cpuCores} ${hit.cpuCores === 1 ? 'core' : 'cores'}`
      : '',
    formatHostRam(hit.memoryTotalBytes),
    hit.versionLabel ?? '',
  ]
    .filter(Boolean)
    .join(' · ');

const formatHitGpuSummary = (hit: MapHit): string => {
  if (!hit.gpuSummary) return '';
  return [
    `GPU: ${hit.gpuSummary}`,
    hit.gpuUtilPercent !== undefined ? `${Math.round(hit.gpuUtilPercent)}%` : '',
    hit.gpuTempC !== undefined ? formatTemperature(hit.gpuTempC) : '',
  ]
    .filter(Boolean)
    .join(' · ');
};

const formatHitVmid = (hit: MapHit): string => {
  if (hit.vmid === undefined) return '';
  const isContainer = /\b(container|lxc)\b/i.test(hit.meta);
  const label = `${isContainer ? 'CT' : 'VM'} ${hit.vmid}`;
  return hit.meta.includes(label) ? '' : label;
};

const formatHitStoragePool = (hit: MapHit): string => {
  if (hit.usedPercent === undefined) return '';
  const summary = [
    hit.vdevLayout ?? '',
    hit.sizeLabel ?? '',
    `${Math.round(hit.usedPercent)}% used`,
  ]
    .filter(Boolean)
    .join(' · ');
  return hit.meta.includes(summary) ? '' : summary;
};

const formatHitPoolAnomalies = (hit: MapHit): string =>
  [
    hit.zfsState && !(hit.rebuildInProgress && /^(rebuild|resilver)/i.test(hit.zfsState))
      ? hit.zfsState
      : '',
    hit.rebuildInProgress ? 'Rebuilding' : '',
    hit.zfsErrorCount && hit.zfsErrorCount > 0
      ? `${hit.zfsErrorCount.toLocaleString()} ${hit.zfsErrorCount === 1 ? 'ZFS error' : 'ZFS errors'}`
      : '',
  ]
    .filter(Boolean)
    .join(' · ');

const healthToDot = (
  health: MapHit['health'],
): { dotVariant?: StatusIndicatorVariant; dotHollow?: boolean } => {
  switch (health) {
    case 'ok':
      return { dotVariant: 'success' };
    case 'attention':
      return { dotVariant: 'warning' };
    case 'critical':
      return { dotVariant: 'danger' };
    case 'off':
      return { dotHollow: true };
    default:
      return { dotVariant: 'muted' };
  }
};

const isCriticalZfsAnomaly = (hit: MapHit): boolean =>
  Boolean(
    (hit.zfsErrorCount && hit.zfsErrorCount > 0) ||
    (hit.zfsState && /^(fault|offline|unavail|fail)/i.test(hit.zfsState)),
  );

// Priority-ordered fields for the fixed-height bottom inspector bar so critical
// anomalies and live telemetry always sit ahead of lower-priority metadata.
const buildHitInspectorSummary = (
  hit: MapHit,
  options: {
    density: MapDensity;
    canAddCheck: boolean;
    showArrowHint: boolean;
    patrol: PatrolPresence | null;
    now?: number;
  },
): MapInspectorSummary => {
  const anomalies: MapInspectorField[] = [];
  const fields: MapInspectorField[] = [];
  const pushAnomaly = (text: string, tone: 'warning' | 'danger') => {
    if (text) anomalies.push({ text, tone });
  };
  const push = (text: string, tone: MapInspectorField['tone'] = 'default') => {
    if (text) fields.push({ text, tone });
  };

  if (options.patrol?.tone === 'attention') pushAnomaly(options.patrol.label, 'warning');

  // Keep the reason a resource needs attention beside its identity.
  const poolAnomalies = formatHitPoolAnomalies(hit);
  if (poolAnomalies) {
    pushAnomaly(poolAnomalies, isCriticalZfsAnomaly(hit) ? 'danger' : 'warning');
  }
  if (hit.unhealthyDiskCount && hit.unhealthyDiskCount > 0) {
    pushAnomaly(`${hit.unhealthyDiskCount} unhealthy`, 'danger');
  }
  if (hit.linkDownCount && hit.linkDownCount > 0) {
    push(`${hit.linkDownCount} ${hit.linkDownCount === 1 ? 'link' : 'links'} down`);
  }
  const linkSpeed = formatHitLinkSpeed(hit.linkSpeedMbps, hit.linkUtilizationPercent);
  const linkBusy =
    hit.linkUtilizationPercent !== undefined &&
    hit.linkUtilizationPercent >= MAP_LINK_SATURATED_PERCENT;
  if (linkSpeed && linkBusy) {
    pushAnomaly(linkSpeed, 'warning');
  }
  if (hit.certWarning) {
    const certCritical = /^(expired|invalid|untrusted)/i.test(hit.certWarning);
    pushAnomaly(hit.certWarning, certCritical ? 'danger' : 'warning');
  }
  if (hit.attentionReasons?.length) {
    const anomalyTone = hit.health === 'critical' ? 'danger' : 'warning';
    const existingLower = new Set(anomalies.map((entry) => entry.text.toLowerCase()));
    for (const reason of hit.attentionReasons.slice(0, 2)) {
      if (!existingLower.has(reason.toLowerCase())) {
        pushAnomaly(reason, anomalyTone);
        existingLower.add(reason.toLowerCase());
      }
    }
  }
  const hasAnomalyMatching = (pattern: RegExp) =>
    anomalies.some((entry) => pattern.test(entry.text));
  if (
    hit.usedPercent !== undefined &&
    hit.usedPercent >= 75 &&
    !hasAnomalyMatching(/storage|pool|disk|full|usage|capacity|space/i)
  ) {
    pushAnomaly(
      `Storage ${Math.round(hit.usedPercent)}% full`,
      hit.usedPercent >= 90 ? 'danger' : 'warning',
    );
  }
  if (
    hit.temperatureC !== undefined &&
    hit.temperatureC >= 75 &&
    !hasAnomalyMatching(/temp|°[cf]|thermal|hot|overheat/i)
  ) {
    pushAnomaly(
      `Temperature ${formatTemperature(hit.temperatureC)}`,
      hit.temperatureC >= 85 ? 'danger' : 'warning',
    );
  }
  if (hit.cpu !== undefined && hit.cpu >= 75 && !hasAnomalyMatching(/\bcpu\b/i)) {
    pushAnomaly(
      `Map load: high CPU (${Math.round(hit.cpu)}%)`,
      hit.cpu >= 90 ? 'danger' : 'warning',
    );
  }
  const memoryPressure = memoryPressureOf(hit);
  if (
    memoryPressure !== undefined &&
    memoryPressure >= 75 &&
    !hasAnomalyMatching(/\bmem(ory)?\b|\bram\b/i)
  ) {
    pushAnomaly(
      `Map load: high memory (${Math.round(memoryPressure)}%)`,
      memoryPressure >= 90 ? 'danger' : 'warning',
    );
  }

  // The dedicated connection line comes before telemetry. For a lost
  // machine, the last contact is more useful than its old load readings.
  if (hit.lastSeenMs)
    push(
      `Last seen ${formatRelativeTime(hit.lastSeenMs, { compact: true, now: options.now })}`,
      'metric',
    );
  // Priority 2: Live utilization, transfer rates, pool usage, and probe latency.
  const metrics = [
    hit.spiking ? 'Peak activity' : '',
    hit.cpu !== undefined ? `CPU ${Math.round(hit.cpu)}%` : '',
    formatMapMemory('Memory', hit),
    hit.temperatureC !== undefined ? formatTemperature(hit.temperatureC) : '',
    formatNetTelemetry(hit.netRxBytes, hit.netTxBytes),
    formatDiskTelemetry(hit.diskReadBytes, hit.diskWriteBytes),
    formatHitStoragePool(hit),
    formatProbeAndLatency(hit.probeSummary, hit.latencyMs),
  ].filter(Boolean);
  for (const metric of metrics) push(metric, 'metric');

  // Priority 3: Identity, networking, hardware specs, lifecycle, and links.
  const contextParts = [
    formatHitVmid(hit),
    hit.hostName && !hit.meta.includes(hit.hostName) ? `On ${hit.hostName}` : '',
    hit.composeProject ? `Stack ${hit.composeProject}` : '',
    hit.address && !hit.meta.includes(hit.address) ? hit.address : '',
    hit.detail ? `Published ${hit.detail}` : '',
    formatDockerNetworks(hit.dockerNetworks),
    linkSpeed && !linkBusy ? linkSpeed : '',
    hit.firewallEnabled ? 'NIC firewall flag' : '',
    formatHostSpecs(hit),
    formatHitGpuSummary(hit),
    hit.accelerators?.length ? `Hardware: ${hit.accelerators.join(', ')}` : '',
    hit.diskSummary
      ? [
          `Disks: ${hit.diskSummary}`,
          hit.diskMaxTempC !== undefined ? `max ${formatTemperature(hit.diskMaxTempC)}` : '',
        ]
          .filter(Boolean)
          .join(' · ')
      : '',
    formatCompactUptime(hit.uptimeSeconds),
    formatBackupAge(hit.lastBackupAt),
    hit.pendingUpdates && hit.pendingUpdates > 0
      ? `${hit.pendingUpdates.toLocaleString()} ${hit.pendingUpdates === 1 ? 'update' : 'updates'}`
      : '',
  ].filter(Boolean);
  for (const part of contextParts) push(part, 'default');
  if (options.patrol && options.patrol.tone !== 'attention') push(options.patrol.label);

  const hint = options.showArrowHint
    ? 'Arrow keys move between tiles'
    : hit.checkAddress && options.canAddCheck
      ? 'Click to add a check'
      : hit.inspectTarget
        ? hit.inspectTarget.kind === 'group' && hit.inspectTarget.groupKey.startsWith('host:')
          ? hit.health === 'attention' || hit.health === 'critical'
            ? 'Click to inspect warnings'
            : 'Click to inspect host'
          : 'Click to browse all items'
        : hit.id.endsWith(':more') && options.density === 'names'
          ? 'Compact draws more of them'
          : undefined;

  return {
    name: hit.name,
    meta: hit.meta,
    ...healthToDot(hit.health),
    links: hit.links,
    anomalies,
    fields,
    hint,
  };
};

const buildNetworkInspectorSummary = (
  network: DiagramNetwork,
  dotColor: string,
): MapInspectorSummary => {
  const count =
    network.kind === 'bridge'
      ? `${network.memberCount.toLocaleString()} connected`
      : `${network.memberCount.toLocaleString()} ${network.memberCount === 1 ? 'address' : 'addresses'}`;
  const anomalies: MapInspectorField[] = [];
  const fields: MapInspectorField[] = [];
  if (network.linkDownCount && network.linkDownCount > 0) {
    anomalies.push({
      text: `${network.linkDownCount} ${network.linkDownCount === 1 ? 'link' : 'links'} down`,
      tone: 'danger',
    });
  }
  if (network.netTotalBytes !== undefined && network.netTotalBytes >= 1024) {
    fields.push({ text: `Traffic ${formatSpeed(network.netTotalBytes)}`, tone: 'metric' });
  }
  if (network.linkSpeedMbps) {
    fields.push({ text: `${formatMapLinkSpeed(network.linkSpeedMbps)} link`, tone: 'metric' });
  }
  return {
    name: network.label,
    meta: [network.detail, count].filter(Boolean).join(' · '),
    dotColor,
    anomalies,
    fields,
    hint: 'Click to inspect or filter',
  };
};

const buildInspectLabelSummary = (label: string): MapInspectorSummary => ({
  name: label,
  anomalies: [],
  fields: [],
  hint: 'Click to inspect',
});

const formatSampleAge = (sampleAtMs: number, nowMs: number): string => {
  const diffSeconds = Math.max(0, Math.floor((nowMs - sampleAtMs) / 1000));
  if (diffSeconds < 60) return `${diffSeconds}s ago`;
  if (diffSeconds < 3600) return `${Math.floor(diffSeconds / 60)}m ago`;
  if (diffSeconds < 86400) return `${Math.floor(diffSeconds / 3600)}h ago`;
  return `${Math.floor(diffSeconds / 86400)}d ago`;
};

// The least time between two redraws that are only for samples that expired.
const MAP_EXPIRY_REDRAW_INTERVAL_MS = 5_000;

// The layouts the page last settled on (`FitMemory`). Kept outside the
// component so coming back to the map does not search for its layout again.
const fitChoices: FitMemory['choices'] = new Map();

export function InfrastructureMapSurface(
  props: {
    navigation?: MapNavigation;
    /**
     * Given inside Summary, which names the page and says what needs attention.
     * The map then keeps to one line of controls, and `lead` starts that line.
     */
    lead?: Component;
    /** Containers somebody stopped and left that way, which Summary counts as off. */
    resting?: ReadonlySet<string>;
  } = {},
) {
  usePatrolPresence();
  const navigation = props.navigation;
  const visit = navigation?.visit();
  const saved = visit?.filters;
  const { snapshot, loading, error, refetch } = useResources();
  const loadError = () => error?.();
  const darkMode = useDarkMode();
  const kioskMode = useKioskMode();
  const { isAtLeast } = useBreakpoint();
  const observed = useObservedElementWidth();
  // The page offers no Settings destination this session cannot open, and
  // none at all in kiosk mode or read-only presentation mode.
  const canAddCheck = () =>
    !kioskMode() && !presentationPolicyIsReadOnly() && sessionCanReadAvailabilitySettings();
  const canAddSystem = () =>
    !kioskMode() && !presentationPolicyIsReadOnly() && sessionCanReadInfrastructureSettings();

  const initialPrefs = readInitialMapPrefs();
  const [densityChoice, setDensityChoice] = createSignal<MapDensity | null>(
    initialPrefs.densityChoice,
  );
  const [layoutMode, setLayoutMode] = createSignal<MapLayoutMode>(initialPrefs.layoutMode);
  const [liveTraffic, setLiveTraffic] = createSignal(initialPrefs.liveTraffic);
  const [namesHidden, setNamesHidden] = createSignal(saved?.namesHidden ?? false);
  const [exporting, setExporting] = createSignal(false);
  const [attentionOnly, setAttentionOnly] = createSignal(saved?.attentionOnly ?? false);
  const [activeTrafficOnly, setActiveTrafficOnly] = createSignal(saved?.activeTrafficOnly ?? false);
  const [searchQuery, setSearchQuery] = createSignal(saved?.searchQuery ?? '');
  const [networkFilter, setNetworkFilter] = createSignal<string | null>(
    saved?.networkFilter ?? null,
  );
  const [dockedTarget, setDockedTarget] = createSignal<MapInspectTarget | null>(null);
  const drawerTarget = () => navigation?.panel()?.target ?? dockedTarget();

  if (visit) {
    createEffect(() => {
      visit.filters = {
        attentionOnly: attentionOnly(),
        activeTrafficOnly: activeTrafficOnly(),
        searchQuery: searchQuery(),
        networkFilter: networkFilter(),
        namesHidden: namesHidden(),
      };
    });
  }
  const [zoom, setZoom] = createSignal(MIN_ZOOM);
  const [pan, setPan] = createSignal({ x: 0, y: 0 });
  const [dragging, setDragging] = createSignal(false);
  const [hover, setHover] = createSignal<string | null>(null);
  const [hoveredNetwork, setHoveredNetwork] = createSignal<string | null>(null);
  const [hoveredInspectLabel, setHoveredInspectLabel] = createSignal<string | null>(null);
  const [focusedHitId, setFocusedHitId] = createSignal<string | null>(null);
  const [focusInspectorDismissed, setFocusInspectorDismissed] = createSignal(false);
  const [legendHasFocus, setLegendHasFocus] = createSignal(false);
  // A pin holds the current hit id. Resolve the hit afresh on every redraw so
  // its status, relationships and navigation never come from a stale card.
  const [pinned, setPinned] = createSignal(false);
  let inspectorRef: HTMLElement | undefined;
  const [pillSpotlightId, setPillSpotlightId] = createSignal<string | null>(null);
  // The tile a tap on a touch screen is showing, by its id.
  const [armed, setArmed] = createSignal<string | null>(null);
  // Whether the card on show was reached with the keyboard, and whether an
  // arrow key has moved between tiles yet. Until one has, that card says
  // the arrow keys do, because Tab no longer walks the tiles.
  const [byKeys, setByKeys] = createSignal(false);
  const [arrowsUsed, setArrowsUsed] = createSignal(false);

  createEffect(
    on(
      [layoutMode, densityChoice, liveTraffic],
      ([mode, chosenDensity, traffic]) => {
        if (typeof localStorage === 'undefined') return;
        try {
          const payload: InfrastructureMapPrefs = {
            layoutMode: mode,
            ...(chosenDensity ? { density: chosenDensity } : {}),
            liveTraffic: traffic,
          };
          localStorage.setItem(INFRASTRUCTURE_MAP_PREFS_KEY, JSON.stringify(payload));
        } catch {
          // Ignore unavailable storage or quota errors.
        }
      },
      { defer: true },
    ),
  );

  // Counted once per browser session. Nothing on the map is sent.
  onMount(recordInfrastructureMapOpen);

  const serverClockOffsetMs = useServerClockOffsetMs();
  const [freshnessNowMs, setFreshnessNowMs] = createSignal(getServerNow());
  createEffect(
    on(
      serverClockOffsetMs,
      () => {
        setFreshnessNowMs(getServerNow());
      },
      { defer: true },
    ),
  );
  const wsContext = useContext(WebSocketContext);
  const resourceById = createMemo(
    // Plain rows: the map asks this about everything it draws, on every update.
    () => new Map(snapshot().map((resource) => [resource.id, resource] as const)),
  );
  const attentionLabel = () => {
    const count = liveModel().attentionCount;
    return `${count.toLocaleString()} ${count === 1 ? 'needs' : 'need'} attention`;
  };
  const liveModel = createMemo(() => {
    const alerts = wsContext?.activeAlerts;
    const activeAlerts = alerts ? { ...alerts } : undefined;
    return buildInfrastructureMapModel(snapshot(), {
      nowMs: freshnessNowMs(),
      activeAlerts,
      resting: props.resting,
    });
  });
  const nextExpiryDeadlineMs = createMemo<number | undefined>(() => {
    const now = freshnessNowMs();
    let earliest: number | undefined;
    const considerSample = (sampleAtMs: number | undefined) => {
      if (
        typeof sampleAtMs !== 'number' ||
        !Number.isFinite(sampleAtMs) ||
        sampleAtMs < 1_000_000_000_000
      ) {
        return;
      }
      if (isSampleTimestampExpired(sampleAtMs, now)) return;
      const deadline = sampleAtMs + MAP_LIVE_SAMPLE_MAX_AGE_MS;
      if (earliest === undefined || deadline < earliest) {
        earliest = deadline;
      }
    };
    for (const resource of snapshot()) {
      if (resource.network !== undefined) {
        if ((resource.network.rxBytes ?? 0) > 0) {
          considerSample(
            resource.network.rxObservedAt ?? resource.network.observedAt ?? resource.lastSeen,
          );
        }
        if ((resource.network.txBytes ?? 0) > 0) {
          considerSample(
            resource.network.txObservedAt ?? resource.network.observedAt ?? resource.lastSeen,
          );
        }
      }
      if (resource.diskIO !== undefined) {
        if ((resource.diskIO.readRate ?? 0) > 0) {
          considerSample(
            resource.diskIO.readObservedAt ?? resource.diskIO.observedAt ?? resource.lastSeen,
          );
        }
        if ((resource.diskIO.writeRate ?? 0) > 0) {
          considerSample(
            resource.diskIO.writeObservedAt ?? resource.diskIO.observedAt ?? resource.lastSeen,
          );
        }
      }
    }
    // A directional rate may be newer than the last estate sample. Neither
    // deadline should postpone the other.
    considerSample(liveModel().latestSampleAtMs);
    return earliest;
  });

  const model = createMemo(() =>
    namesHidden() ? anonymizeInfrastructureMapModel(liveModel()) : liveModel(),
  );
  const isEstateStale = createMemo(() => Boolean(liveModel().liveSamplesExpired));
  // Schedule the next single-shot expiry transition only when the earliest unexpired deadline
  // or the synced server clock offset changes.
  let expiredAtMs = 0;
  createEffect(() => {
    serverClockOffsetMs();
    const deadline = nextExpiryDeadlineMs();
    if (deadline === undefined) return;
    // When a large estate stops reporting, its samples expire one after another,
    // and each expiry works out and draws the whole map again. Those that follow
    // soon after another are taken together.
    const sinceLastMs = Math.max(0, Date.now() - expiredAtMs);
    const delay = Math.max(
      50,
      deadline - getServerNow() + 50,
      MAP_EXPIRY_REDRAW_INTERVAL_MS - sinceLastMs,
    );
    const timer = setTimeout(() => {
      expiredAtMs = Date.now();
      setFreshnessNowMs(getServerNow());
    }, delay);
    onCleanup(() => clearTimeout(timer));
  });
  // Keep the stale-sample age badge ticking undisturbed across metadata updates while the estate stays stale.
  createEffect(() => {
    if (!isEstateStale()) return;
    const interval = setInterval(() => setFreshnessNowMs(getServerNow()), 15_000);
    onCleanup(() => clearInterval(interval));
  });
  const toggleNamesHidden = () => {
    const next = !namesHidden();
    // As one change: each of these alone fits and draws the whole map again.
    batch(() => {
      setNamesHidden(next);
      if (next) {
        // Clear search terms, open tooltips, and active network filters so hostnames or folded
        // bridge IDs cannot remain visible after redaction.
        hideTooltip();
        setSearchQuery('');
        setNetworkFilter(null);
        setHoveredNetwork(null);
        setHoveredInspectLabel(null);
        setHover(null);
        setPinned(false);
        setArmed(null);
        if (drawerTarget()?.kind === 'network') {
          closeDrawer();
        }
      }
    });
  };
  // On the page every colour is a reference to the theme's own variable.
  const palette = createMemo(() => (darkMode() ? MAP_PAGE_PALETTES.dark : MAP_PAGE_PALETTES.light));

  const hasActiveFilter = createMemo(
    () =>
      attentionOnly() ||
      activeTrafficOnly() ||
      searchQuery().trim().length > 0 ||
      networkFilter() !== null,
  );
  const activeFilter = createMemo<ServiceDiagramFilter | undefined>(() => {
    const query = searchQuery().trim();
    const net = networkFilter();
    if (!attentionOnly() && !activeTrafficOnly() && !query && !net) return undefined;
    return {
      ...(attentionOnly() ? { attentionOnly: true } : {}),
      ...(activeTrafficOnly() ? { activeTrafficOnly: true } : {}),
      ...(query ? { query } : {}),
      ...(net ? { networkId: net } : {}),
    };
  });

  // Fit the available space below the toolbar before allowing a longer page.
  let stageRef: HTMLDivElement | undefined;
  let frameRef: HTMLDivElement | undefined;
  let viewportRef: HTMLDivElement | undefined;
  let legendRef: HTMLUListElement | undefined;
  let toolbarRef: HTMLDivElement | undefined;
  let controlsRef: HTMLDivElement | undefined;
  let searchInputRef: HTMLInputElement | undefined;
  // Remeasure the open menu on each layout change, even if only its
  // button moved (for example, when the list of issues wraps).
  const [viewportBottom, setViewportBottom] = createSignal(0, { equals: false });
  const [space, setSpace] = createSignal<{
    width: number;
    height: number;
    phone: boolean;
  } | null>(null);
  const measure = () => {
    const width = observed.width();
    if (!frameRef || !width) return;
    // Where the map starts when nothing is scrolled. The app scrolls inside
    // its own shell, not the document, so every box above is counted.
    let top = frameRef.getBoundingClientRect().top;
    for (let box = frameRef.parentElement; box; box = box.parentElement) top += box.scrollTop;
    const navigation =
      Number.parseFloat(
        getComputedStyle(document.documentElement).getPropertyValue(NAV_HEIGHT_VARIABLE),
      ) || 0;
    const legendWrap = Math.max(0, (legendRef?.offsetHeight ?? 0) - LEGEND_LINE);
    const bottom = window.innerHeight - navigation;
    setViewportBottom(bottom);
    const height = Math.max(MIN_MAP_HEIGHT, Math.floor(bottom - top - SPACE_BELOW - legendWrap));
    const phone = window.innerWidth < PHONE_WINDOW;
    setSpace((was) =>
      was?.width === width && was.height === height && was.phone === phone
        ? was
        : { width, height, phone },
    );
  };
  createEffect(
    on([observed.width, hasActiveFilter], ([width], previous) => {
      if (!width) return;
      // Read the first width immediately. Later widths arrive during resize
      // delivery, when refitting the diagram would resize its own container.
      if (!previous?.[0] || typeof requestAnimationFrame === 'undefined') {
        measure();
        return;
      }
      const frame = requestAnimationFrame(measure);
      onCleanup(() => cancelAnimationFrame(frame));
    }),
  );
  onMount(() => {
    const resize = () => {
      const focused = document.activeElement;
      measure();
      if (!focused || !controlsRef?.contains(focused)) return;
      // Rotating a phone can move a whole row of actions into Options or
      // remove the menu. Keep Tab on the map if its old button disappeared.
      requestAnimationFrame(() => {
        if (!controlsRef?.isConnected || document.activeElement !== document.body) return;
        const options = controlsRef.querySelector<HTMLButtonElement>('[aria-haspopup="menu"]');
        const layout = controlsRef.querySelector<HTMLButtonElement>(
          '[role="group"] [aria-pressed="true"]',
        );
        (options ?? layout ?? searchInputRef)?.focus();
      });
    };
    window.addEventListener('resize', resize);
    onCleanup(() => window.removeEventListener('resize', resize));
    // A banner that appears or is dismissed above the page moves the map
    // without changing its width or the window. Whatever takes room or gives
    // it back resizes one of the boxes the map sits in, so each is watched.
    if (!frameRef || typeof ResizeObserver === 'undefined') return;
    let queued = 0;
    // Measured on the next frame: redrawing inside the observer's own
    // delivery makes the browser report a resize loop.
    const observer = new ResizeObserver(() => {
      cancelAnimationFrame(queued);
      queued = requestAnimationFrame(measure);
    });
    if (toolbarRef) observer.observe(toolbarRef);
    for (let box = frameRef.parentElement; box; box = box.parentElement) observer.observe(box);
    // The navigation bar publishes its height on the document element. A
    // change there alone, with every box the same size, is watched too.
    const published = new MutationObserver(() => {
      cancelAnimationFrame(queued);
      queued = requestAnimationFrame(measure);
    });
    published.observe(document.documentElement, {
      attributes: true,
      attributeFilter: ['style'],
    });
    onCleanup(() => {
      cancelAnimationFrame(queued);
      observer.disconnect();
      published.disconnect();
    });
  });

  const fitted = createMemo(() => {
    const room = space();
    if (!room || model().isEmpty) return null;
    const filter = activeFilter();
    const traffic = liveTraffic() && !model().liveSamplesExpired;
    const mode = layoutMode();
    // The layout each drawing last settled on is kept, by filter, so a
    // refresh of the same things in the same places is laid out once.
    const drawing = {
      liveTraffic: traffic,
      layoutMode: mode,
      memory: { key: JSON.stringify(filter ?? null), choices: fitChoices },
    };
    const fit = (chosen: MapDensity) => {
      const diagram = buildServiceDiagram(model(), {
        maxTilesPerGroup: resolveDiagramTileLimit(chosen),
        ...(filter ? { filter } : {}),
      });
      return {
        density: chosen,
        diagram,
        ...(room.phone
          ? flowServiceDiagram(diagram, room.width, chosen, drawing)
          : fitServiceDiagram(
              diagram,
              { width: room.width, height: room.height },
              chosen,
              drawing,
            )),
      };
    };
    // A window too short to hold the map at a size worth reading lets the
    // page scroll, as it does on a phone: one screen of 6px text answers
    // nothing. Half a screen more is tried first, so the map stays close to
    // one view, and only when that is not enough is it fitted to the width
    // alone. Scrolling has to buy a map that can be read within a few
    // screens. Where it cannot, the map stays the one-screen overview it was.
    const readable = (one: ReturnType<typeof fit>, preferNames = false): ReturnType<typeof fit> => {
      if (room.phone || one.scale >= MAP_READABLE_SCALE) return one;
      // An estate far too large for a few screens is not laid out again to
      // find that out: on a thousand resources each layout is a long wait,
      // and this runs on every refresh. At the readable size the map covers
      // about this much. Half as much again is allowed for a layout that
      // packs better, and past that no page of a few screens can hold it.
      const longest = room.height * (preferNames ? MAP_NAMED_SCREENS : MAP_SCROLL_MAX_SCREENS);
      const covers = one.scene.width * one.scene.height * MAP_READABLE_SCALE ** 2;
      if (covers > room.width * longest * MAP_SCROLL_AREA_SLACK) return one;
      const longer = fitServiceDiagram(
        one.diagram,
        {
          width: room.width,
          height: preferNames ? longest : room.height * MAP_SCROLL_FIRST_SCREENS,
        },
        one.density,
        drawing,
      );
      if (longer.scale >= MAP_READABLE_SCALE) return { ...one, ...longer };
      if (preferNames) return one;
      const long = fitServiceDiagramToWidth(
        one.diagram,
        room.width,
        one.density,
        MAP_SCROLL_SCALE,
        drawing,
      );
      if (long.scale >= MAP_READABLE_SCALE && long.scene.height * long.scale <= longest) {
        return { ...one, ...long };
      }
      const capped = fitServiceDiagram(
        one.diagram,
        { width: room.width, height: longest },
        one.density,
        drawing,
      );
      return capped.scale >= MAP_READABLE_SCALE ? { ...one, ...capped } : one;
    };
    const chosen = densityChoice();
    if (chosen) return readable(fit(chosen));
    // An unfiltered phone starts with icons. Once a search has narrowed the
    // drawing, name the results unless the user chose a density explicitly.
    if (room.phone && !filter) return fit('marks');
    // When filtering narrows a large estate to a readable subset, try names first
    // so search results and attention views surface labels immediately.
    const defaultDensity: MapDensity = filter ? 'names' : resolveDefaultMapDensity(liveModel());
    const preferred = fit(defaultDensity);
    if (room.phone && countDiagramResources(preferred.diagram) > resolveDiagramTileLimit('names')) {
      return fit('marks');
    }
    if (filter && countDiagramResources(preferred.diagram) > MAP_NAMES_ITEM_LIMIT) {
      return readable(fit('marks'));
    }
    if (preferred.density === 'marks') return readable(preferred);
    if (preferred.scale >= MAP_READABLE_SCALE) return preferred;
    // Keep names if a short scroll buys legibility. Leave long inventories
    // as an overview, with Detailed still available on demand.
    const named = readable(preferred, true);
    if (named.scale >= MAP_READABLE_SCALE) return named;
    return readable(fit('marks'));
  });
  const density = createMemo<MapDensity>(
    () => fitted()?.density ?? densityChoice() ?? resolveDefaultMapDensity(liveModel()),
  );
  const activeDiagram = createMemo(() => fitted()?.diagram ?? null);
  // Full unfiltered diagram for inspecting networks, estate traffic, and total counts while a filter is active.
  const fullDiagram = createMemo(() => {
    if (!hasActiveFilter()) return activeDiagram();
    if (model().isEmpty) return null;
    return buildServiceDiagram(model(), {
      maxTilesPerGroup: resolveDiagramTileLimit(density()),
    });
  });
  const estateTrafficBytes = createMemo(() => fullDiagram()?.estateTrafficBytes ?? 0);
  const topActiveMover = createMemo<{
    tile: DiagramTile;
    otherCount: number;
    metricText: string;
  } | null>(() => {
    const diagram = hasActiveFilter() ? activeDiagram() : fullDiagram();
    if (!diagram || model().liveSamplesExpired) return null;
    // Share the exact active-resource ordering used by the Live traffic drawer so
    // the headline workload always appears in the drawer it opens.
    const activeWorkloads = collectActiveTrafficTiles(diagram)
      .map(({ tile }) => tile)
      .filter((tile) => tile.isWorkload && tileActivityTier(tile) !== undefined);
    if (activeWorkloads.length === 0) return null;
    const top = activeWorkloads[0];
    const topNet = top.netTotalBytes ?? 0;
    const topDisk = top.diskTotalBytes ?? 0;
    if (topNet < 100 * 1024 && topDisk < 256 * 1024) return null;
    const metricText = formatLiveActivitySubtitle(top, 160) ?? '';
    if (!metricText) return null;
    return { tile: top, otherCount: activeWorkloads.length - 1, metricText };
  });
  const exposedCount = createMemo(() => fullDiagram()?.exposed.length ?? 0);
  const networkCount = createMemo(() => fullDiagram()?.networks.length ?? 0);
  const matchedResourceCount = createMemo(() => {
    const diagram = activeDiagram();
    if (!diagram) return 0;
    const count = countDiagramResources(diagram);
    if (!hasActiveFilter()) return count;
    const total = totalResourceCount();
    return total > 0 ? Math.min(count, total) : count;
  });
  const relatedCount = () => activeDiagram()?.relatedResourceCount ?? 0;
  const directCount = () => Math.max(0, matchedResourceCount() - relatedCount());
  const totalResourceCount = createMemo(() => {
    const diagram = fullDiagram();
    return diagram ? countDiagramResources(diagram) : 0;
  });
  const drawerDiagram = createMemo(() => {
    const target = drawerTarget();
    if (!target) return null;
    return target.kind === 'group' ? activeDiagram() : fullDiagram();
  });
  const activeNetworkLabel = createMemo(() => {
    const id = networkFilter();
    if (!id) return null;
    const list = fullDiagram()?.networks ?? activeDiagram()?.networks ?? [];
    return list.find((network) => network.id === id)?.label ?? 'Selected network';
  });

  const onlyAttention = () =>
    attentionOnly() && !activeTrafficOnly() && !networkFilter() && !searchQuery().trim();
  const hasVisibleMatches = createMemo(() => {
    const diagram = activeDiagram();
    if (!diagram) return false;
    if (
      layoutMode() === 'hosts' &&
      (diagram.hostFrames.length > 0 || (diagram.sharedStorage?.allTiles.length ?? 0) > 0)
    ) {
      return true;
    }
    return matchedResourceCount() > 0 || diagram.gateways.length > 0;
  });
  const visibleFreshnessIssues = createMemo(() =>
    countVisibleFreshnessIssues(activeDiagram(), layoutMode(), resourceById()),
  );
  const staleNotice = createMemo<{ headline: string; detail: string } | null>(() => {
    if (liveModel().isEmpty || !hasVisibleMatches()) return null;
    const { collectionError, stale } = visibleFreshnessIssues();
    if (isEstateStale()) {
      if (collectionError > 0) {
        const subject =
          collectionError === 1
            ? '1 resource in this view reported a collection error, and no'
            : `${collectionError.toLocaleString()} resources in this view reported collection errors, and no`;
        return {
          headline: 'Map readings are stale and some collections failed.',
          detail: `${subject} fresh telemetry has arrived recently. Shown status and metrics reflect the last received report, not current conditions.`,
        };
      }
      return {
        headline: 'Map readings are stale.',
        detail:
          'No fresh telemetry has arrived recently. Shown status and metrics reflect the last received report, not current conditions.',
      };
    }
    if (collectionError > 0 && stale > 0) {
      const errorSubject =
        collectionError === 1
          ? '1 resource in this view reported a collection error'
          : `${collectionError.toLocaleString()} resources in this view reported collection errors`;
      const staleSubject =
        stale === 1
          ? '1 has stopped reporting.'
          : `${stale.toLocaleString()} have stopped reporting.`;
      return {
        headline: 'Some map collections failed and other readings are stale.',
        detail: `${errorSubject} and ${staleSubject} Shown status and metrics reflect the last received report, not current conditions.`,
      };
    }
    if (collectionError > 0) {
      const subject =
        collectionError === 1
          ? '1 resource in this view reported a collection error.'
          : `${collectionError.toLocaleString()} resources in this view reported collection errors.`;
      return {
        headline: 'Some map collections failed.',
        detail: `${subject} Shown status and metrics reflect the last received report, not current conditions.`,
      };
    }
    if (stale <= 0) return null;
    const subject =
      stale === 1
        ? '1 resource in this view has stopped reporting.'
        : `${stale.toLocaleString()} resources in this view have stopped reporting.`;
    return {
      headline: 'Some map readings are stale.',
      detail: `${subject} Shown status and metrics reflect the last received report, not current conditions.`,
    };
  });
  /** The same inside Summary, which already lists what stopped reporting. */
  const readingsInBrief = () => {
    if (isEstateStale())
      return 'Nothing has reported recently, so the map shows the last readings.';
    const { collectionError, stale } = visibleFreshnessIssues();
    const count = collectionError + stale;
    const things = `${count.toLocaleString()} ${count === 1 ? 'thing' : 'things'}`;
    const last = `the map shows ${count === 1 ? 'its' : 'their'} last readings`;
    return collectionError > 0
      ? `Pulse could not fully read ${things}, so ${last}.`
      : `${things} stopped reporting, so ${last}.`;
  };
  createEffect(
    on(
      () => Boolean(staleNotice()),
      () => {
        if (typeof requestAnimationFrame !== 'undefined') {
          requestAnimationFrame(measure);
        }
      },
      { defer: true },
    ),
  );
  const scene = createMemo(() => (hasVisibleMatches() ? (fitted()?.scene ?? null) : null));
  const hitNodes = createMemo(() => scene()?.nodes.filter((node) => node.kind === 'hit') ?? []);
  const hits = createMemo(() => hitNodes().map((node) => node.hit));
  const inspectTargets = createMemo(() => {
    const out: Array<{ target: MapInspectTarget; label: string }> = [];
    for (const node of scene()?.nodes ?? []) {
      if (node.kind === 'inspect') out.push({ target: node.target, label: node.label });
    }
    return out;
  });
  const hrefForResourceId = (id: string): string | null => {
    if (namesHidden() || kioskMode()) return null;
    const resource = resourceById().get(id);
    if (!resource) return null;
    const parent = resource.parentId ? resourceById().get(resource.parentId) : undefined;
    const enriched =
      parent && (!resource.parentName || (!resource.platformType && !resource.sources?.length))
        ? {
            ...resource,
            parentName: resource.parentName || parent.name,
            platformType: resource.platformType || parent.platformType,
            sources: resource.sources?.length ? resource.sources : parent.sources,
          }
        : resource;
    return buildResourcePagePath({ id: enriched.id, resource: enriched });
  };
  const hrefForHit = (index: number): string | null => {
    if (namesHidden() || kioskMode()) return null;
    const hit = hits()[index];
    // A thing nothing monitors has no page. Its tile leads to the form that
    // adds a check for it, which is the one thing there is to do about it.
    if (hit?.checkAddress) {
      if (!canAddCheck()) return null;
      return buildAvailabilityTargetAddPath('router', {
        name: UNMONITORED_CHECK_NAME,
        address: hit.checkAddress,
        from: 'map',
      });
    }
    if (!hit) return null;
    // A tile that stands for several opens the one its Patrol mark is about.
    const flagged = hit.memberIds?.find((id) => patrolPresenceFor(id)?.tone === 'attention');
    return (flagged && hrefForResourceId(flagged)) || hrefForResourceId(hit.id);
  };
  const patrolFor = (hit: MapHit) => {
    const presence = patrolPresenceForAny(hit.memberIds ?? [hit.id]);
    if (!presence) return null;
    // Findings can name a resource. Only the mark and generic state belong in a shared view.
    if (namesHidden() && presence.tone === 'attention') {
      return { tone: presence.tone, label: 'Patrol needs attention' };
    }
    if (presence.tone === 'round' && (hit.health === 'critical' || hit.health === 'attention')) {
      return { tone: presence.tone, label: 'Checked by Patrol' };
    }
    return presence;
  };
  const motionQuery = window.matchMedia?.(REDUCED_MOTION_QUERY);
  const [reducedMotion, setReducedMotion] = createSignal(Boolean(motionQuery?.matches));
  onMount(() => {
    const read = () => setReducedMotion(Boolean(motionQuery?.matches));
    motionQuery?.addEventListener?.('change', read);
    onCleanup(() => motionQuery?.removeEventListener?.('change', read));
  });
  const linkClipId = `map-links-${createUniqueId()}`;
  const body = createMemo(() => {
    const current = scene();
    return current
      ? renderMapSceneMarkup(current, palette(), hrefForHit, {
          anonymizeTileIds: namesHidden(),
          linkClipId,
          patrolFor,
          reducedMotion: reducedMotion(),
        })
      : null;
  });

  const showPatrolLink = () =>
    !props.lead &&
    !kioskMode() &&
    !namesHidden() &&
    !presentationPolicyIsReadOnly() &&
    sessionCanReadSettings() &&
    showsPatrolTab() &&
    body()?.hasPatrolAttention;

  const hoveredNode = createMemo(() => {
    const id = hover();
    return id ? hitNodes().find((node) => node.hit.id === id) : undefined;
  });
  const hoveredHit = () => hoveredNode()?.hit ?? null;

  const hoveredNetworkInfo = createMemo<DiagramNetwork | null>(() => {
    const networkId = hoveredNetwork();
    if (!networkId) return null;
    const list = activeDiagram()?.networks ?? fullDiagram()?.networks ?? [];
    return list.find((network) => network.id === networkId) ?? null;
  });

  const showHoverInspector = createMemo(
    () =>
      armed() === null &&
      !legendHasFocus() &&
      (hoveredHit() !== null || hoveredNetworkInfo() !== null || hoveredInspectLabel() !== null),
  );
  // Keep the mouse action on the tile. Crossing a neighbour on the way to
  // a footer button would change the very connection the user meant to pin.
  const [pointerTile, setPointerTile] = createSignal<{ id: string; left: boolean }>();
  const pinPosition = createMemo(() => {
    const node = hoveredNode();
    const pointer = pointerTile();
    const current = fitted();
    if (
      !node ||
      node.hit.inspectTarget ||
      !current ||
      pointer?.id !== node.hit.id ||
      !showHoverInspector() ||
      byKeys() ||
      pinned()
    )
      return null;
    const scale = current.scale * zoom();
    const width = node.w * scale;
    const height = node.h * scale;
    // Keep the centre clear for the resource link. At overview scales a
    // button would cover several tiles. Space and zoom still work there.
    if (height < 24 || width < 30) return null;
    const inset = node.w < 64 ? Math.min(9, width / 2 - 13) : 1;
    const left = (node.x - current.scene.width / 2) * scale + pan().x;
    const x = left + (pointer.left ? inset : width - inset) - 12;
    // Only part of a row may be visible above the sticky inspector or
    // inside a zoomed map. Keep the entire button within that visible part.
    const top = node.y * scale + pan().y;
    const viewport = viewportRef?.getBoundingClientRect();
    const limit = viewport?.height
      ? Math.min(
          viewport.bottom,
          window.innerHeight,
          legendRef?.getBoundingClientRect().top ?? Infinity,
        ) - viewport.top
      : Infinity;
    const y = Math.min(top + height, limit) - 24;
    if (y < top || (viewport && viewport.top + y < 0)) return null;
    return {
      left: `clamp(0px, calc(50% + ${x}px), 100% - 24px)`,
      top: `clamp(0px, ${y}px, 100% - 24px)`,
    };
  });
  const inspectionClock = createMemo(() =>
    hoveredHit()?.lastSeenMs ? useRelativeTimeNow() : undefined,
  );
  const summarizeHit = (hit: MapHit, showArrowHint: boolean) =>
    buildHitInspectorSummary(hit, {
      density: density(),
      canAddCheck: canAddCheck(),
      showArrowHint,
      patrol: patrolFor(hit),
      now: inspectionClock()?.(),
    });
  const inspectorSummary = createMemo<MapInspectorSummary | null>(() => {
    const hit = hoveredHit();
    if (hit) {
      return summarizeHit(hit, byKeys() && !arrowsUsed() && hits().length > 1);
    }
    const network = hoveredNetworkInfo();
    if (network) {
      return buildNetworkInspectorSummary(network, palette()[networkTone(network.colorIndex)]);
    }
    const label = hoveredInspectLabel();
    if (label) {
      return buildInspectLabelSummary(label);
    }
    return null;
  });

  const clampPan = (next: { x: number; y: number }, scaleValue: number) => {
    if (scaleValue <= MIN_ZOOM) return { x: 0, y: 0 };
    const current = fitted();
    const width = current ? Math.floor(current.scene.width * current.scale) : 0;
    const height = current ? Math.floor(current.scene.height * current.scale) : 0;
    const maxX = Math.max(0, ((scaleValue - 1) * width) / 2 + 80);
    const maxY = Math.max(0, (scaleValue - 1) * height + 80);
    return {
      x: Math.min(maxX, Math.max(-maxX, next.x)),
      y: Math.min(80, Math.max(-maxY, next.y)),
    };
  };
  // The middle of the part of the map that is on the screen.
  const visibleCentre = () => {
    const box = viewportRef?.getBoundingClientRect();
    if (!box) return undefined;
    const top = Math.max(box.top, 0);
    const bottom = Math.min(box.bottom, window.innerHeight);
    return {
      x: (box.left + box.right) / 2,
      y: bottom > top ? (top + bottom) / 2 : (box.top + box.bottom) / 2,
    };
  };
  /** Zooms, leaving what is drawn at `at` (window coordinates) where it is. */
  const setZoomClamped = (nextZoom: number, at = visibleCentre()) => {
    const was = zoom();
    let next = Math.min(MAX_ZOOM, Math.max(MIN_ZOOM, nextZoom));
    // A pinch ends near the full view, not exactly on it.
    if (next < was && next < MIN_ZOOM + 0.01) next = MIN_ZOOM;
    if (next === was) return;
    const box = viewportRef?.getBoundingClientRect();
    // The drawing grows from the middle of its top edge.
    const x = box && at ? at.x - (box.left + box.right) / 2 : 0;
    const y = box && at ? at.y - box.top : 0;
    const ratio = next / was;
    const from = pan();
    batch(() => {
      setZoom(next);
      setPan(clampPan({ x: x - (x - from.x) * ratio, y: y - (y - from.y) * ratio }, next));
    });
  };
  // A large estate can fit only as an overview. Let one press reach the
  // normal text size without running another layout or losing the overview.
  const overviewZoom = createMemo(() => {
    const scale = fitted()?.scale;
    if (!scale || scale >= MAP_READABLE_SCALE || space()?.phone || !scene()) return null;
    return Math.min(MAX_ZOOM, Math.ceil(1 / scale / ZOOM_STEP) * ZOOM_STEP);
  });
  const zoomLabel = () => `${Math.round(zoom() * 100)}%`;
  const resetZoom = () => {
    clearSuppressedClick();
    setZoom(MIN_ZOOM);
    setPan({ x: 0, y: 0 });
  };
  createEffect(() => {
    if (space()?.phone && zoom() > MIN_ZOOM) {
      resetZoom();
    }
  });
  // The same pan on a new layout can put the search result outside the
  // viewport. Only a user change to the drawing resets it, never a live sample.
  createEffect(
    on(
      [activeFilter, layoutMode, densityChoice, namesHidden],
      () => {
        if (zoom() > MIN_ZOOM) resetZoom();
      },
      { defer: true },
    ),
  );
  // Each of these buttons goes away with the filter it clears. A mouse press
  // has nothing to lose, and on a phone this would open the keyboard.
  const focusSearchAfter = (event: MouseEvent, clear: () => void) => {
    clear();
    if (event.detail === 0) queueMicrotask(() => searchInputRef?.focus());
  };
  const clearFilters = () => {
    // As one change. Cleared one after another, each filter that was on
    // fitted and drew the whole map again with the rest still applied.
    batch(() => {
      setAttentionOnly(false);
      setActiveTrafficOnly(false);
      setSearchQuery('');
      setNetworkFilter(null);
      resetZoom();
    });
  };

  // Drag-to-pan state when zoomed in.
  let dragStart: { x: number; y: number; panX: number; panY: number; pointerId: number } | null =
    null;
  let suppressNextClick = false;
  let clearSuppressClickTimer: number | undefined;
  const clearSuppressedClick = () => {
    suppressNextClick = false;
    if (clearSuppressClickTimer !== undefined) {
      window.clearTimeout(clearSuppressClickTimer);
      clearSuppressClickTimer = undefined;
    }
  };
  onCleanup(clearSuppressedClick);
  const handleViewportPointerDown = (event: PointerEvent) => {
    clearSuppressedClick();
    if (
      zoom() <= MIN_ZOOM ||
      event.button !== 0 ||
      (event.pointerType === 'touch' && space()?.phone)
    ) {
      return;
    }
    dragStart = {
      x: event.clientX,
      y: event.clientY,
      panX: pan().x,
      panY: pan().y,
      pointerId: event.pointerId,
    };
  };
  const handleViewportPointerMove = (event: PointerEvent) => {
    if (!dragStart || event.pointerId !== dragStart.pointerId) return;
    // Released before the drag began, somewhere the map could not hear it.
    if (event.pointerType === 'mouse' && event.buttons === 0) {
      endViewportDrag(event);
      return;
    }
    const dx = event.clientX - dragStart.x;
    const dy = event.clientY - dragStart.y;
    if (!dragging() && Math.hypot(dx, dy) < DRAG_THRESHOLD_PX) return;
    if (!dragging()) {
      setDragging(true);
      setHover(null);
      setHoveredNetwork(null);
      setHoveredInspectLabel(null);
      suppressNextClick = true;
      // Keep hearing the pointer outside the map, or a button released out
      // there leaves the map stuck to the pointer when it comes back.
      try {
        viewportRef?.setPointerCapture?.(event.pointerId);
      } catch {
        // The pointer went away between the browser's event and this one.
      }
    }
    setPan(clampPan({ x: dragStart.panX + dx, y: dragStart.panY + dy }, zoom()));
  };
  const endViewportDrag = (event: PointerEvent) => {
    if (!dragStart || event.pointerId !== dragStart.pointerId) return;
    dragStart = null;
    if (dragging()) {
      setDragging(false);
    }
    // WebKit/Safari and off-target drag releases do not always fire a synthetic
    // click after pointerup. Clear the suppression on the next macrotask so it
    // never swallows the user's next intentional click on a tile or header.
    if (suppressNextClick && typeof window !== 'undefined') {
      clearSuppressClickTimer = window.setTimeout(() => {
        suppressNextClick = false;
        clearSuppressClickTimer = undefined;
      }, 0);
    }
  };
  const handleViewportWheel = (event: WheelEvent) => {
    // A phone-width map does not zoom, so the browser's own zoom is left alone.
    if ((!event.ctrlKey && !event.metaKey) || space()?.phone) return;
    event.preventDefault();
    // A trackpad pinch arrives as dozens of small steps and a mouse wheel as
    // a few large ones. Follow the pinch, and hold a notch to about a quarter.
    const moved = event.deltaMode === WheelEvent.DOM_DELTA_PIXEL ? event.deltaY : event.deltaY * 16;
    const step = Math.min(MAX_WHEEL_STEP, Math.max(-MAX_WHEEL_STEP, moved));
    setZoomClamped(zoom() * Math.exp(-step / 100), { x: event.clientX, y: event.clientY });
  };

  const [svgElement, setSvgElement] = createSignal<SVGSVGElement>();
  // The shell outlives the page. Capture while it still contains the map,
  // and restore once the drawing has given it its full scrollable height.
  if (visit && navigation?.shell) {
    const shell = navigation.shell;
    const top = visit.scrollTop;
    let restored = false;
    createEffect(() => {
      if (restored || !svgElement()) return;
      const frame = requestAnimationFrame(() => {
        shell.scrollTop = top;
        restored = true;
      });
      onCleanup(() => cancelAnimationFrame(frame));
    });
    const remember = () => {
      if (restored) visit.scrollTop = shell.scrollTop;
    };
    shell.addEventListener('scroll', remember);
    onCleanup(() => shell.removeEventListener('scroll', remember));
  }
  // The map is one stop for the Tab key, not one for every tile: with 190
  // tiles that was 190 presses to get past it. The stop is the tile that
  // last had focus, or the first one drawn, and the arrow keys move from
  // there (`handleKey`). Kept by resource, so it survives a redraw.
  let tabStopId: string | undefined;
  let focusedHeader: MapInspectTarget | undefined;
  const headerIndex = (target: MapInspectTarget) =>
    inspectTargets().findIndex(({ target: other }) => {
      if (target.kind === 'network') {
        return other.kind === 'network' && other.networkId === target.networkId;
      }
      if (target.kind === 'group') {
        return other.kind === 'group' && other.groupKey === target.groupKey;
      }
      return other.kind === target.kind;
    });
  let redrawingSvg = false;
  let restoringDismissedFocus = false;
  const lastTileIndex = () => {
    const index = hits().findIndex((hit) => hit.id === tabStopId);
    return Math.max(index, 0);
  };
  const setTabStop = (svg: SVGSVGElement) => {
    const header = focusedHeader ? headerIndex(focusedHeader) : -1;
    if (header < 0) focusedHeader = undefined;
    const stop = String(header >= 0 ? -1 : lastTileIndex());
    const headerStop = String(header < 0 && hits().length === 0 ? 0 : header);
    for (const element of svg.querySelectorAll(`[${MAP_INSPECT_ATTRIBUTE}]`)) {
      element.setAttribute(
        'tabindex',
        element.getAttribute(MAP_INSPECT_ATTRIBUTE) === headerStop ? '0' : '-1',
      );
    }
    for (const element of svg.querySelectorAll(`[${MAP_HIT_ATTRIBUTE}]`)) {
      element.setAttribute(
        'tabindex',
        element.getAttribute(MAP_HIT_ATTRIBUTE) === stop ? '0' : '-1',
      );
    }
  };
  const syncSvgOverlay = (svg: SVGSVGElement | undefined) => {
    const current = scene();
    const shown = hoveredHit();
    const hoveredNet = hoveredNetworkInfo();
    const pillId = pillSpotlightId();
    const spotlightOptions = { anonymizeTileIds: namesHidden() };
    const layer = svg?.querySelector(`[${MAP_RINGS_ATTRIBUTE}]`);
    if (!layer) {
      applyMapSpotlight(svg, null, spotlightOptions);
      return;
    }
    if (!current) {
      layer.innerHTML = '';
      applyMapSpotlight(svg, null, spotlightOptions);
      return;
    }
    if (shown) {
      // A tapped tile is marked as well: no pointer rests on it to show which
      // tile the card is about.
      layer.innerHTML =
        (armed() === null && !pinned() ? '' : renderMapTappedTile(current, shown, palette())) +
        renderMapLinkRings(current, shown, palette(), linkClipId);
      if (shown.linked?.length) {
        applyMapSpotlight(svg, new Set([shown.id, ...shown.linked]), spotlightOptions);
      } else {
        applyMapSpotlight(svg, null, spotlightOptions);
      }
      return;
    }
    if (hoveredNet) {
      const color = palette()[networkTone(hoveredNet.colorIndex)];
      layer.innerHTML = renderMapNetworkRings(current, hoveredNet.id, color);
      const highlighted = new Set<string>();
      for (const hit of hits()) {
        if (hit.segmentIds?.includes(hoveredNet.id)) {
          highlighted.add(hit.id);
        }
      }
      applyMapSpotlight(svg, highlighted.size > 0 ? highlighted : null, spotlightOptions);
      return;
    }
    if (pillId) {
      const pillHit = hits().find((hit) => hit.id === pillId);
      if (pillHit) {
        layer.innerHTML = renderMapLinkRings(current, pillHit, palette());
        applyMapSpotlight(svg, new Set([pillHit.id, ...(pillHit.linked ?? [])]), spotlightOptions);
        return;
      }
    }
    layer.innerHTML = '';
    applyMapSpotlight(svg, null, spotlightOptions);
  };

  // The drawing is brought up to date on every refresh. A tile's target stays the
  // element it was where the same resource is still drawn in the same place
  // (`drawMapSceneBody`), and is a new one where the map has changed shape.
  // Either way a keyboard user's place is kept by handing focus back to the
  // same resource afterwards. Watch the element as well as the markup: the
  // drawing can be ready before Show mounts the SVG on entry or when the
  // first inventory arrives.
  createEffect(
    on([body, svgElement], ([markup, svg], _previous, previousHits: MapHit[] | undefined) => {
      if (!svg) return;
      const focused = svg.contains(document.activeElement)
        ? document.activeElement?.closest(`[${MAP_HIT_ATTRIBUTE}]`)
        : null;
      const headerHadFocus = svg.contains(document.activeElement) && focusedHeader;
      const focusedAt = focused ? Number(focused.getAttribute(MAP_HIT_ATTRIBUTE)) : -1;
      const focusedId = focused ? previousHits?.[focusedAt]?.id : undefined;
      const wasDismissedForFocusedId =
        focusInspectorDismissed() && Boolean(focusedId) ? focusedId : null;
      redrawingSvg = true;
      try {
        drawMapSceneBody(svg, markup);
        if (focused && hits().length > 0) {
          // The same resource where it is still drawn. Where it has gone, the
          // tile now in its place: replacing the drawing would otherwise drop
          // the focus off the map, back to the top of the page.
          const same = focusedId ? hits().findIndex((hit) => hit.id === focusedId) : -1;
          const index = same >= 0 ? same : Math.min(Math.max(focusedAt, 0), hits().length - 1);
          tabStopId = hits()[index].id;
          setTabStop(svg);
          restoringDismissedFocus =
            wasDismissedForFocusedId !== null && hits()[index].id === wasDismissedForFocusedId;
          svg
            .querySelector<SVGElement>(`[${MAP_HIT_ATTRIBUTE}="${index}"]`)
            ?.focus({ preventScroll: true });
        } else {
          setTabStop(svg);
          if (headerHadFocus) {
            svg.querySelector<SVGElement>('[tabindex="0"]')?.focus({ preventScroll: true });
          }
        }
        // Re-apply link arcs and spotlight classes onto the freshly replaced SVG
        // marks synchronously so a resize or redraw never leaves the SVG dimmed
        // with empty rings when the spotlight effect ran earlier in the flush.
        untrack(() => syncSvgOverlay(svg));
      } finally {
        restoringDismissedFocus = false;
        redrawingSvg = false;
      }
      return hits();
    }),
  );

  // The map draws no permanent lines between tiles. While one is pointed at or
  // focused, the tiles its connections join it to are ringed with curved
  // connection arcs, and its card says what each connection is. While a network
  // pill is pointed at or focused, every member tile on that network is ringed
  // in the network's own colour.
  createEffect(() => {
    body();
    syncSvgOverlay(svgElement());
  });

  // Keep aria-describedby in sync on the focused map tile while the bottom
  // inspector bar is showing (pointing at the unlabelled content container so
  // the tile's accessible description contains the readout text, not the section
  // aria-label), and mark the hidden legend inert while swapped.
  createEffect(() => {
    const inspecting = showHoverInspector();
    if (legendRef) {
      legendRef.inert = inspecting && !legendRef.contains(document.activeElement);
    }
    body();
    const svg = svgElement();
    if (!svg) return;
    const shown = inspecting ? hoveredHit() : null;
    const focusedId = focusedHitId();
    for (const el of svg.querySelectorAll(`[${MAP_HIT_ATTRIBUTE}][aria-describedby]`)) {
      el.removeAttribute('aria-describedby');
    }
    if (!shown || !focusedId || shown.id !== focusedId) return;
    const focused = svg.contains(document.activeElement)
      ? document.activeElement?.closest(`[${MAP_HIT_ATTRIBUTE}]`)
      : null;
    const focusedAt = focused ? Number(focused.getAttribute(MAP_HIT_ATTRIBUTE)) : -1;
    if (focused && hits()[focusedAt]?.id === shown.id) {
      focused.setAttribute('aria-describedby', 'infrastructure-map-inspector-content');
    }
  });

  const clearInspection = () => {
    setPinned(false);
    setPointerTile(undefined);
    setHover(null);
    setHoveredNetwork(null);
    setHoveredInspectLabel(null);
    if (legendRef) {
      legendRef.inert = false;
    }
  };
  createEffect(() => {
    if (!pinned() || hoveredHit()) return;
    // Show may have already removed the focused bar. Restore a lost focus
    // without interrupting someone who has moved on to another control.
    const focused = document.activeElement;
    const restore = inspectorRef?.contains(focused) || focused === document.body;
    clearInspection();
    if (restore) searchInputRef?.focus();
  });
  const dismissPin = () => {
    const restore = inspectorRef?.contains(document.activeElement);
    const index = hits().findIndex((hit) => hit.id === hover());
    if (restore && index >= 0) {
      svgElement()
        ?.querySelector<SVGElement>(`[${MAP_HIT_ATTRIBUTE}="${index}"]`)
        ?.focus({ preventScroll: true });
    }
    if (focusedHitId() !== null) setFocusInspectorDismissed(true);
    clearInspection();
  };
  const isElementInViewport = (element: Element): boolean => {
    if (typeof window === 'undefined') return true;
    const box = element.getBoundingClientRect();
    if (
      box.bottom < 0 ||
      box.top > window.innerHeight ||
      box.right < 0 ||
      box.left > window.innerWidth
    ) {
      return false;
    }
    if (zoom() > MIN_ZOOM && viewportRef?.isConnected) {
      const clip = viewportRef.getBoundingClientRect();
      if (
        clip.width > 0 &&
        clip.height > 0 &&
        (box.bottom <= clip.top ||
          box.top >= clip.bottom ||
          box.right <= clip.left ||
          box.left >= clip.right)
      ) {
        return false;
      }
    }
    return true;
  };
  const clearPointerInspection = () => {
    if (pinned()) return;
    const focusedId = focusedHitId();
    const svg = svgElement();
    const focusedEl =
      focusedId && svg?.contains(document.activeElement)
        ? document.activeElement?.closest(`[${MAP_HIT_ATTRIBUTE}]`)
        : null;
    if (focusedEl && !focusInspectorDismissed() && isElementInViewport(focusedEl)) {
      setHoveredNetwork(null);
      setHoveredInspectLabel(null);
      setHover(focusedId);
      return;
    }
    clearInspection();
  };
  const hitFromEvent = (event: Event): { hit: MapHit; element: Element } | null => {
    const element = (event.target as Element | null)?.closest?.(`[${MAP_HIT_ATTRIBUTE}]`);
    if (!element) return null;
    const hit = hits()[Number(element.getAttribute(MAP_HIT_ATTRIBUTE))];
    return hit ? { hit, element } : null;
  };
  const inspectHitFromEvent = (
    event: Event,
  ): { target: MapInspectTarget; label: string; element: Element } | null => {
    const element = (event.target as Element | null)?.closest?.(`[${MAP_INSPECT_ATTRIBUTE}]`);
    if (!element) return null;
    const entry = inspectTargets()[Number(element.getAttribute(MAP_INSPECT_ATTRIBUTE))];
    return entry ? { target: entry.target, label: entry.label, element } : null;
  };
  const point = (found: { hit: MapHit; element: Element }) => {
    setHoveredNetwork(null);
    setHoveredInspectLabel(null);
    setHover(found.hit.id);
  };
  const pointNetwork = (networkId: string) => {
    setHover(null);
    setHoveredInspectLabel(null);
    setHoveredNetwork(networkId);
  };
  const pointInspectLabel = (label: string) => {
    setHover(null);
    setHoveredNetwork(null);
    setHoveredInspectLabel(label);
  };
  const isTouch = (event: Event): boolean => (event as PointerEvent).pointerType === 'touch';
  const showFor = (event: Event) => {
    // A finger is not a pointer that hovers. What it touched is said on the
    // tap, below.
    if (isTouch(event) || dragging()) return;
    if (pinned() && event.type !== 'focusin') return;
    // Never let pointer movement swap out the legend while a keyboard user has
    // focus inside it (for example on "How the map works").
    if (
      event.type !== 'focusin' &&
      (legendHasFocus() || Boolean(legendRef?.contains(document.activeElement)))
    ) {
      return;
    }
    const found = hitFromEvent(event);
    if (found) {
      if (event.type === 'pointerover' || event.type === 'pointermove') {
        // Place the button away from the entry point, so it cannot steal a click.
        if (pointerTile()?.id !== found.hit.id) {
          const box = found.element.getBoundingClientRect();
          const { clientX } = event as PointerEvent;
          setPointerTile({
            id: found.hit.id,
            left: clientX > box.right - Math.min(21, box.width / 2 - 1),
          });
        }
      }
      point(found);
      return;
    }
    const inspected = inspectHitFromEvent(event);
    if (inspected) {
      if (inspected.target.kind === 'network') {
        pointNetwork(inspected.target.networkId);
      } else {
        pointInspectLabel(inspected.label);
      }
      return;
    }
    // Retain the active hover readout while crossing empty canvas space toward
    // the bottom inspector bar (WCAG 1.4.13 hoverability); leaving the combined
    // map + footer stage clears it.
  };
  // Firefox can focus a child of an SVG without scrolling its enclosing
  // page. Move only as far as needed to clear the sticky inspector. A
  // zoomed drawing clips its own contents before the shell scrolls.
  const revealMapTarget = (element: Element, passes = 3) => {
    const shell = navigation?.shell;
    if (!shell || !element.isConnected) return;
    const box = element.getBoundingClientRect();
    if (!box.width || !box.height) return;
    const gap = 4;
    const shift = (start: number, end: number, low: number, high: number) => {
      if (end - start > high - low - 2 * gap) return (low + high - start - end) / 2;
      if (start < low + gap) return low + gap - start;
      if (end > high - gap) return high - gap - end;
      return 0;
    };
    const frame = shell.getBoundingClientRect();
    const bottom = Math.min(
      frame.bottom,
      viewportBottom() || window.innerHeight,
      (pinned() ? inspectorRef : legendRef)?.getBoundingClientRect().top ?? Infinity,
    );
    const top = Math.max(frame.top, 0);
    const clip = zoom() > MIN_ZOOM ? viewportRef?.getBoundingClientRect() : undefined;
    // A pin rings the resource and all its visible peers. Reveal that whole
    // group where it fits, otherwise keep the resource itself in view.
    const rings = pinned()
      ? svgElement()?.querySelector(`[${MAP_RINGS_ATTRIBUTE}]`)?.getBoundingClientRect()
      : undefined;
    const vertical =
      rings?.height && rings.height + 2 * gap <= Math.min(bottom - top, clip?.height ?? Infinity)
        ? rings
        : box;
    let movedY = 0;
    if (clip) {
      const horizontal = rings?.width && rings.width + 2 * gap <= clip.width ? rings : box;
      const current = pan();
      const next = clampPan(
        {
          x: current.x + shift(horizontal.left, horizontal.right, clip.left, clip.right),
          y: current.y + shift(vertical.top, vertical.bottom, clip.top, clip.bottom),
        },
        zoom(),
      );
      movedY = next.y - current.y;
      if (movedY || next.x !== current.x) setPan(next);
    }
    if (bottom > top)
      shell.scrollTop -= shift(vertical.top + movedY, vertical.bottom + movedY, top, bottom);
    // At the top of the drawing the inspector moves with the page, and can
    // still cover the tile after the first step.
    if (passes > 1 && Math.abs(element.getBoundingClientRect().top - box.top - movedY) > 1)
      revealMapTarget(element, passes - 1);
  };
  const pinDetails = () => {
    setPinned(true);
    // The expanded inspector can be taller than the legend. Leave the
    // pinned resource in view even if it was on the last visible row.
    requestAnimationFrame(() => {
      if (!pinned()) return;
      const index = hits().findIndex((hit) => hit.id === hover());
      const tile = svgElement()?.querySelector(`[${MAP_HIT_ATTRIBUTE}="${index}"]`);
      if (tile) revealMapTarget(tile);
    });
  };
  const handleFocusIn = (event: FocusEvent) => {
    const found = hitFromEvent(event);
    const svg = svgElement();
    if (pinned() && found?.hit.id !== hover()) setPinned(false);
    focusedHeader = inspectHitFromEvent(event)?.target;
    if (restoringDismissedFocus && found && svg) {
      tabStopId = found.hit.id;
      setFocusedHitId(found.hit.id);
      setTabStop(svg);
      return;
    }
    setFocusInspectorDismissed(false);
    if (found && svg) {
      tabStopId = found.hit.id;
      setFocusedHitId(found.hit.id);
    } else {
      setFocusedHitId(null);
    }
    if (svg) setTabStop(svg);
    setByKeys(keyedLast);
    showFor(event);
    if (keyedLast && !redrawingSvg && event.target instanceof Element) {
      const target = event.target;
      requestAnimationFrame(() => {
        if (document.activeElement === target) revealMapTarget(target);
      });
    }
  };
  // Remember which tile or control opened the drawer so focus returns cleanly
  // on Escape or Close, including for SVG tiles that survive live redraws.
  let drawerReturnHitId: string | null = null;
  let drawerReturnElement: HTMLElement | SVGElement | null = null;
  const openDrawer = (target: MapInspectTarget, returnHitId?: string) => {
    drawerReturnHitId = returnHitId ?? null;
    const active = typeof document !== 'undefined' ? document.activeElement : null;
    drawerReturnElement =
      active instanceof HTMLElement || active instanceof SVGElement ? active : null;
    clearInspection();
    if (!navigation?.inspect(target)) setDockedTarget(target);
  };
  const dismissDrawer = () => {
    const returnHitId = drawerReturnHitId;
    const returnEl = drawerReturnElement;
    drawerReturnHitId = null;
    drawerReturnElement = null;
    setDockedTarget(null);
    if (typeof requestAnimationFrame === 'undefined') return;
    requestAnimationFrame(() => {
      const svg = svgElement();
      if (returnHitId && svg) {
        const index = hits().findIndex((hit) => hit.id === returnHitId);
        if (index >= 0) {
          tabStopId = returnHitId;
          setTabStop(svg);
          svg
            .querySelector<SVGElement>(`[${MAP_HIT_ATTRIBUTE}="${index}"]`)
            ?.focus({ preventScroll: true });
          return;
        }
      }
      if (returnEl instanceof SVGElement && svg && focusedHeader) {
        svg.querySelector<SVGElement>('[tabindex="0"]')?.focus({ preventScroll: true });
        return;
      }
      if (returnEl && document.contains(returnEl)) {
        returnEl.focus({ preventScroll: true });
      }
    });
  };

  const closeDrawer = () => {
    if (navigation?.panel()) navigation.close();
    else dismissDrawer();
  };
  if (navigation) {
    createEffect(
      on(navigation.panel, (panel, previous) => {
        if (!panel && previous) dismissDrawer();
      }),
    );
  }

  // An arrow key, Home or End moves the focus to another tile. Enter/Space on
  // an overflow tile opens the group drawer. Escape dismisses an open tooltip.
  // A key that moves nowhere is left to the page, which scrolls with it.
  const handleKey = (event: KeyboardEvent) => {
    // Restore the legend before native Tab traversal resolves the next focus
    // stop, so forward Tab lands on "How the map works" and Shift+Tab returns
    // directly to the roving tile.
    if (event.key === 'Tab' && !event.altKey && !event.ctrlKey && !event.metaKey) {
      if (pinned() && !event.shiftKey) return;
      clearInspection();
      return;
    }
    if (event.altKey || event.ctrlKey || event.metaKey || event.shiftKey) return;
    if (event.key === 'Escape') {
      if (
        hover() !== null ||
        hoveredNetwork() !== null ||
        hoveredInspectLabel() !== null ||
        armed() !== null
      ) {
        event.preventDefault();
        if (focusedHitId() !== null) {
          setFocusInspectorDismissed(true);
        }
        clearInspection();
        disarm();
      }
      return;
    }
    if (event.key === 'Enter' || event.key === ' ') {
      const inspected = inspectHitFromEvent(event);
      if (inspected) {
        event.preventDefault();
        openDrawer(inspected.target);
        return;
      }
      const found = hitFromEvent(event);
      if (found?.hit.inspectTarget) {
        event.preventDefault();
        openDrawer(found.hit.inspectTarget, found.hit.id);
      }
      return;
    }
    if (!isMapMoveKey(event.key)) return;
    const current = scene();
    const found = hitFromEvent(event);
    if (!current) return;
    // Headers form a row above the resources. Keep the last resource so
    // ArrowDown can return there without adding a Tab stop per group.
    const header = inspectHitFromEvent(event);
    const count = inspectTargets().length;
    if (header && (event.key === 'ArrowLeft' || event.key === 'ArrowRight')) {
      const index = Number(header.element.getAttribute(MAP_INSPECT_ATTRIBUTE));
      const next = (index + (event.key === 'ArrowRight' ? 1 : -1) + count) % count;
      event.preventDefault();
      svgElement()?.querySelector<SVGElement>(`[${MAP_INSPECT_ATTRIBUTE}="${next}"]`)?.focus();
      return;
    }
    if (header && event.key === 'ArrowUp') return;
    if (!header && !found) return;
    const from = found ? Number(found.element.getAttribute(MAP_HIT_ATTRIBUTE)) : -1;
    const to = header
      ? event.key === 'End'
        ? hits().length - 1
        : event.key === 'Home'
          ? 0
          : lastTileIndex()
      : nextMapHitIndex(current, from, event.key);
    if (found && event.key === 'ArrowUp' && count > 0 && (from === 0 || to === null)) {
      event.preventDefault();
      svgElement()?.querySelector<SVGElement>(`[${MAP_INSPECT_ATTRIBUTE}="0"]`)?.focus();
      return;
    }
    if (to === null || !hits()[to]) return;
    event.preventDefault();
    if (event.key.startsWith('Arrow')) setArrowsUsed(true);
    svgElement()?.querySelector<SVGElement>(`[${MAP_HIT_ATTRIBUTE}="${to}"]`)?.focus();
  };

  // A touch screen has no hover, and a tile is a link, so a tap would open
  // the tile before anyone could read what it is. There the first tap says
  // what the tile is and rings what it is connected to, as pointing does,
  // and a second tap on the same tile opens it.
  let pressedWith = '';
  // Whether a key was the last thing pressed, so that a tile which takes
  // focus next was reached with the keyboard. Kept apart from `pressedWith`:
  // a key pressed between a finger's touch and its click must not change
  // what that tap does.
  let keyedLast = false;
  let armedAtPress: string | null = null;
  // A live update above the drawing can change scrollTop while the browser
  // keeps the very same tile under the finger. The card and its second tap
  // must agree about whether the tile actually moved, even after a redraw.
  let pressedBounds: DOMRect | undefined;
  const pressedTileInPlace = () => {
    const id = armed();
    if (!id || !pressedBounds?.width || !pressedBounds.height) return false;
    const index = hits().findIndex((hit) => hit.id === id);
    const tile = svgElement()?.querySelector(`[${MAP_HIT_ATTRIBUTE}="${index}"]`);
    const box = tile?.getBoundingClientRect();
    return Boolean(
      box &&
      box.width === pressedBounds.width &&
      box.height === pressedBounds.height &&
      Math.abs(box.left - pressedBounds.left) < 1 &&
      Math.abs(box.top - pressedBounds.top) < 1,
    );
  };
  const disarm = () => {
    if (armed() === null) return;
    setArmed(null);
    hideTooltip();
    clearInspection();
  };
  onMount(() => {
    // The next press anywhere, or a scroll, ends what a tap showed. The
    // press remembers the tile first, so a tap on it again can open it.
    const press = (event: PointerEvent) => {
      pressedWith = event.pointerType;
      keyedLast = false;
      armedAtPress = armed();
      if (pinned() && !inspectorRef?.contains(event.target as Node)) clearInspection();
      disarm();
    };
    const typed = (event: KeyboardEvent) => {
      keyedLast = true;
      if (event.key === 'Escape' && pinned()) {
        event.preventDefault();
        event.stopPropagation();
        dismissPin();
        return;
      }
      if (
        event.key === 'Escape' &&
        !drawerTarget() &&
        (hover() !== null ||
          hoveredNetwork() !== null ||
          hoveredInspectLabel() !== null ||
          armed() !== null)
      ) {
        if (focusedHitId() !== null) {
          setFocusInspectorDismissed(true);
        }
        clearInspection();
        disarm();
        return;
      }
      if (
        liveModel().isEmpty ||
        event.ctrlKey ||
        event.metaKey ||
        event.altKey ||
        drawerTarget() !== null
      ) {
        return;
      }
      const target = event.target as HTMLElement | null;
      const tagName = target?.tagName?.toUpperCase();
      if (
        tagName === 'INPUT' ||
        tagName === 'TEXTAREA' ||
        tagName === 'SELECT' ||
        Boolean(target?.isContentEditable)
      ) {
        return;
      }
      if (event.key === ' ' && !event.shiftKey && armed() === null && !event.repeat) {
        const focused = hitFromEvent(event);
        // Keep Space on an inspector target equivalent to Enter. On a link
        // Enter opens the resource and Space can hold its details here.
        const hit = focused?.hit ?? (target === document.body ? hoveredHit() : null);
        if (hit && !hit.inspectTarget) {
          event.preventDefault();
          if (pinned()) dismissPin();
          else {
            if (focused) point(focused);
            pinDetails();
          }
          return;
        }
      }
      if (event.key === '/') {
        if (searchInputRef) {
          event.preventDefault();
          searchInputRef.focus();
          searchInputRef.select();
        }
        return;
      }
      if (event.key === '+' || event.key === '=') {
        event.preventDefault();
        setZoomClamped(zoom() + ZOOM_STEP);
        return;
      }
      if (event.key === '-') {
        event.preventDefault();
        setZoomClamped(zoom() - ZOOM_STEP);
        return;
      }
      if (event.key === '0' && zoom() > MIN_ZOOM) {
        event.preventDefault();
        resetZoom();
      }
    };
    // A card is placed where its tile was. On a page that scrolls, the tile
    // moves: a card for the tile with keyboard focus goes with it, leaves
    // while the tile is off the screen and comes back with it, and one for a
    // tile a pointer was resting on ends until the pointer moves. A scroll
    // of something that does not hold the map, a menu's list, moves no tile.
    let scrolledAway: string | null = null;
    const scrolled = (event: Event) => {
      if (pinned() || pressedTileInPlace()) return;
      disarm();
      const within = event.target;
      if (within instanceof Element && frameRef && !within.contains(frameRef)) return;
      if (hoveredNetwork() !== null) setHoveredNetwork(null);
      if (hoveredInspectLabel() !== null) setHoveredInspectLabel(null);
      const shown = hoveredHit();
      const focused = document.activeElement?.closest?.(`[${MAP_HIT_ATTRIBUTE}]`);
      const held = focused ? hits()[Number(focused.getAttribute(MAP_HIT_ATTRIBUTE))] : undefined;
      if (!focused || !held || (shown ? shown.id !== held.id : scrolledAway !== held.id)) {
        scrolledAway = null;
        if (hover()) setHover(null);
        return;
      }
      if (!isElementInViewport(focused)) {
        scrolledAway = held.id;
        setHover(null);
      } else {
        scrolledAway = null;
        point({ hit: held, element: focused });
      }
    };
    document.addEventListener('pointerdown', press, true);
    document.addEventListener('keydown', typed, true);
    window.addEventListener('scroll', scrolled, true);
    onCleanup(() => {
      document.removeEventListener('pointerdown', press, true);
      document.removeEventListener('keydown', typed, true);
      window.removeEventListener('scroll', scrolled, true);
    });
  });
  const handleSvgClick = (event: MouseEvent) => {
    if (suppressNextClick) {
      clearSuppressedClick();
      event.preventDefault();
      event.stopPropagation();
      return;
    }
    const inspected = inspectHitFromEvent(event);
    if (inspected) {
      event.preventDefault();
      openDrawer(inspected.target);
      return;
    }
    const found = hitFromEvent(event);
    if (!found) return;
    if (found.hit.inspectTarget) {
      event.preventDefault();
      openDrawer(found.hit.inspectTarget, found.hit.id);
      return;
    }
    if (pressedWith !== 'touch') return;
    const opens = found.element.hasAttribute('href');
    if (opens && armedAtPress === found.hit.id) return;
    event.preventDefault();
    point(found);
    setArmed(found.hit.id);
    pressedBounds = found.element.getBoundingClientRect();
    // Use the same priority order on the first tap as on hover and focus.
    const summary = summarizeHit(found.hit, false);
    showPressedTooltip(
      [
        summary.name,
        summary.meta,
        summary.anomalies
          .map(({ text }) => (text.length > 96 ? `${text.slice(0, 95).trimEnd()}…` : text))
          .join(' · '),
        ...(summary.links?.map(mapConnectionPreview) ?? []),
        summary.fields.map((field) => field.text).join(' · '),
        !opens ? '' : found.hit.checkAddress ? 'Tap again to add a check' : 'Tap again to open',
      ]
        .filter(Boolean)
        .join('\n'),
      found.element,
      pressedTileInPlace,
    );
  };

  const handleDownload = async () => {
    if (exporting()) return;
    setExporting(true);
    // Whether names were hidden when Save was pressed, not once it has saved.
    const saved = { namesHidden: namesHidden() };
    try {
      const format = await downloadMapImage(model(), {
        title: 'Infrastructure map',
        visibleCollectionErrorCount: visibleFreshnessIssues().collectionError,
        visibleStaleCount: visibleFreshnessIssues().stale,
        density: density(),
        layoutMode: layoutMode(),
        palette: resolveMapPalette(palette(), darkMode()),
        ...(activeFilter() ? { filter: activeFilter() } : {}),
      });
      recordInfrastructureMapExport(saved);
      showSuccess(
        'Map image saved',
        format === 'png'
          ? undefined
          : 'This map is too large for a PNG, so it was saved as an SVG instead.',
      );
    } catch {
      showError('The map image could not be saved');
    } finally {
      setExporting(false);
    }
  };

  // Both headers use Options on a phone. Without Summary's issue list,
  // a tablet also has space for detail controls and a laptop fits every
  // action. Remount the menu when whole groups change places.
  const menuLayout = createMemo(() => {
    if (!isAtLeast('sm')) return 'phone';
    if (!props.lead) return isAtLeast('lg') ? null : 'wide';
    return isAtLeast('xl') ? 'wide' : 'compact';
  });
  const options = (): MapOptionGroup[] => [
    {
      label: 'Group by',
      // Wider than a phone these have their own buttons.
      options:
        menuLayout() !== 'phone'
          ? []
          : LAYOUT_OPTIONS.map((one) => ({
              label: one.label,
              title: one.title,
              checked: layoutMode() === one.value,
              oneOf: true,
              choose: () => setLayoutMode(one.value),
            })),
    },
    {
      label: 'Show',
      options: [
        {
          label: 'Live traffic',
          title: 'Show live network and disk activity on what is busy',
          checked: liveTraffic(),
          id: 'infrastructure-map-live-traffic',
          choose: () => setLiveTraffic((active) => !active),
        },
        {
          label: 'Hide names',
          title: 'Replace every name with what the thing is, so the image is safe to post',
          checked: namesHidden(),
          choose: toggleNamesHidden,
        },
      ],
    },
    {
      label: 'Tiles',
      options:
        menuLayout() === 'wide'
          ? []
          : DENSITY_OPTIONS.map((one) => ({
              label: one.label,
              title: one.title,
              checked: density() === one.value,
              oneOf: true,
              choose: () => setDensityChoice(one.value),
            })),
    },
    {
      label: 'Look at',
      options: !props.lead
        ? []
        : [
            ...(estateTrafficBytes() >= MAP_TRAFFIC_ACTIVE_BYTES || topActiveMover() !== null
              ? [
                  {
                    label: 'What is busiest',
                    id: 'infrastructure-map-traffic-summary',
                    choose: () => openDrawer({ kind: 'traffic' }),
                  },
                ]
              : []),
            ...(exposedCount() > 0
              ? [
                  {
                    label: `Published and routed (${exposedCount().toLocaleString()})`,
                    title: 'Reverse-proxied hostnames and published ports',
                    id: 'infrastructure-map-exposed-summary',
                    choose: () => openDrawer({ kind: 'exposed' }),
                  },
                ]
              : []),
            ...(networkCount() >= 2
              ? [
                  {
                    label: `Networks (${networkCount().toLocaleString()})`,
                    id: 'infrastructure-map-networks-summary',
                    choose: () => openDrawer({ kind: 'all-networks' }),
                  },
                ]
              : []),
          ],
    },
    {
      label: 'Share',
      options: [
        {
          label: 'Save image',
          title: 'Save this map as an image file',
          choose: () => void handleDownload(),
        },
      ],
    },
  ];

  return (
    // On a phone the page scrolls, and its last line would end under the
    // navigation bar by the few pixels the shell leaves every page short.
    <div class="flex flex-col gap-3 pb-2 md:pb-0" data-testid="infrastructure-map">
      <div ref={toolbarRef} class="flex flex-wrap items-center gap-x-3 gap-y-2 max-sm:gap-x-1.5">
        <Show
          when={!props.lead}
          fallback={
            // It names systems, so it goes with the names on the map.
            <Show when={!namesHidden()}>
              <div class="min-w-0 flex-1 basis-64">
                <Dynamic component={props.lead} />
              </div>
            </Show>
          }
        >
          {/* Keep phone page-header spacing off the controls on the same line. */}
          <div class="contents">
            <PageHeader title="Map" titleMeta={<FeaturePreviewTag feature="infrastructureMap" />} />
          </div>
        </Show>
        <Show when={!props.lead && (liveModel().attentionCount > 0 || attentionOnly())}>
          <button
            type="button"
            aria-pressed={attentionOnly()}
            title="Filter map to resources needing attention (Critical and Warning/Degraded). Click to toggle."
            data-testid="infrastructure-map-attention-filter"
            class={`inline-flex min-h-11 items-center gap-1.5 rounded-full border px-3 py-1.5 text-xs font-medium whitespace-nowrap transition-colors focus-visible:outline-solid focus-visible:outline-2 focus-visible:outline-offset-2 focus-visible:outline-amber-500 sm:min-h-0 sm:px-2.5 sm:py-0.5 ${
              attentionOnly()
                ? 'border-amber-700 bg-amber-700 text-white hover:bg-amber-800 dark:border-amber-500 dark:bg-amber-500 dark:text-slate-950 dark:hover:bg-amber-400'
                : 'border-amber-300 bg-amber-100 text-amber-900 hover:bg-amber-200/80 dark:border-amber-700/80 dark:bg-amber-900/30 dark:text-amber-200 dark:hover:bg-amber-900/50'
            }`}
            onClick={() => setAttentionOnly((active) => !active)}
          >
            <TriangleAlertIcon class="h-3.5 w-3.5 shrink-0" aria-hidden="true" />
            <span>{attentionLabel()}</span>
            <Show when={attentionOnly()}>
              <XIcon class="h-3 w-3 shrink-0" aria-hidden="true" />
            </Show>
          </button>
        </Show>
        <Show
          when={
            !props.lead &&
            (estateTrafficBytes() >= MAP_TRAFFIC_ACTIVE_BYTES ||
              topActiveMover() !== null ||
              (liveModel().liveSamplesExpired && liveModel().latestSampleAtMs !== undefined) ||
              exposedCount() > 0 ||
              networkCount() >= 2)
          }
        >
          <div class="flex w-full flex-wrap items-center gap-1.5 max-sm:contents md:contents max-sm:[&>button]:px-2">
            <Show
              when={estateTrafficBytes() >= MAP_TRAFFIC_ACTIVE_BYTES || topActiveMover() !== null}
            >
              <button
                type="button"
                title={
                  topActiveMover()
                    ? `Top active workload: ${topActiveMover()!.tile.name} (${topActiveMover()!.metricText}). Hover to spotlight, click to inspect live traffic.`
                    : 'Inspect active network and disk activity across the estate'
                }
                data-testid="infrastructure-map-traffic-summary"
                class="inline-flex min-h-11 max-w-[calc(100vw-2rem)] min-w-0 shrink-0 items-center gap-1.5 rounded-full border border-blue-300 bg-blue-50 px-3 py-1.5 text-xs font-medium text-blue-700 tabular-nums transition-colors hover:bg-blue-100 focus-visible:outline-solid focus-visible:outline-2 focus-visible:outline-offset-2 focus-visible:outline-blue-500 dark:border-blue-700/80 dark:bg-blue-950/50 dark:text-blue-300 dark:hover:bg-blue-900/50 sm:min-h-0 sm:px-2.5 sm:py-0.5 md:max-w-full md:shrink"
                onClick={() => openDrawer({ kind: 'traffic' })}
                onMouseEnter={() => setPillSpotlightId(topActiveMover()?.tile.id ?? null)}
                onMouseLeave={() => setPillSpotlightId(null)}
                onFocus={() => setPillSpotlightId(topActiveMover()?.tile.id ?? null)}
                onBlur={() => setPillSpotlightId(null)}
              >
                <ActivityIcon class="h-3.5 w-3.5 shrink-0" aria-hidden="true" />
                <span class="md:hidden">Traffic</span>
                <span class="hidden truncate md:inline">
                  {topActiveMover()
                    ? `Busiest: ${topActiveMover()!.tile.name} · ${topActiveMover()!.metricText}${
                        topActiveMover()!.otherCount > 0
                          ? ` · ${topActiveMover()!.otherCount.toLocaleString()} more active`
                          : ''
                      }`
                    : `Network: ${formatSpeed(estateTrafficBytes())}`}
                </span>
              </button>
            </Show>
            <Show
              when={
                liveModel().liveSamplesExpired &&
                liveModel().latestSampleAtMs !== undefined &&
                estateTrafficBytes() < MAP_TRAFFIC_ACTIVE_BYTES &&
                topActiveMover() === null
              }
            >
              <span
                data-testid="infrastructure-map-stale-samples"
                title="Live traffic indicators are paused because the latest telemetry sample is older than 2 minutes."
                class="inline-flex shrink-0 items-center gap-1.5 rounded-full border border-border bg-surface-alt px-2.5 py-0.5 text-xs font-medium whitespace-nowrap text-muted tabular-nums"
              >
                <ActivityIcon class="h-3.5 w-3.5 shrink-0 opacity-60" aria-hidden="true" />
                <span>
                  Last sample {formatSampleAge(liveModel().latestSampleAtMs!, freshnessNowMs())}
                </span>
              </span>
            </Show>
            <Show when={exposedCount() > 0}>
              <button
                type="button"
                title="Inspect reverse-proxied hostnames and published ports across the estate"
                data-testid="infrastructure-map-exposed-summary"
                class="inline-flex min-h-11 shrink-0 items-center gap-1.5 rounded-full border border-indigo-300 bg-indigo-50 px-3 py-1.5 text-xs font-medium whitespace-nowrap text-indigo-700 tabular-nums transition-colors hover:bg-indigo-100 focus-visible:outline-solid focus-visible:outline-2 focus-visible:outline-offset-2 focus-visible:outline-indigo-500 dark:border-indigo-700/80 dark:bg-indigo-950/50 dark:text-indigo-300 dark:hover:bg-indigo-900/50 sm:min-h-0 sm:px-2.5 sm:py-0.5"
                onClick={() => openDrawer({ kind: 'exposed' })}
              >
                <GlobeIcon class="h-3.5 w-3.5 shrink-0" aria-hidden="true" />
                <span>{exposedCount().toLocaleString()} published &amp; routed</span>
              </button>
            </Show>
            <Show when={networkCount() >= 2}>
              <button
                type="button"
                title="Inspect all networks, VLANs, link speeds, and throughput"
                data-testid="infrastructure-map-networks-summary"
                class="inline-flex min-h-11 shrink-0 items-center gap-1.5 rounded-full border border-teal-300 bg-teal-50 px-3 py-1.5 text-xs font-medium whitespace-nowrap text-teal-700 tabular-nums transition-colors hover:bg-teal-100 focus-visible:outline-solid focus-visible:outline-2 focus-visible:outline-offset-2 focus-visible:outline-teal-500 dark:border-teal-700/80 dark:bg-teal-950/50 dark:text-teal-300 dark:hover:bg-teal-900/50 sm:min-h-0 sm:px-2.5 sm:py-0.5"
                onClick={() => openDrawer({ kind: 'all-networks' })}
              >
                <NetworkIcon class="h-3.5 w-3.5 shrink-0" aria-hidden="true" />
                <span>{networkCount().toLocaleString()} networks</span>
              </button>
            </Show>
          </div>
        </Show>
        {/* Use only spare space before the controls. Offset the extra flex gap so
            a warning arriving or clearing cannot push the map down a row. */}
        <Show when={showPatrolLink()}>
          <div class="@container relative -mr-1.5 min-w-0 flex-1 self-stretch sm:-mr-3">
            <A
              href={buildPatrolWorkspacePath('inbox')}
              data-testid="infrastructure-map-patrol"
              class="absolute top-1/2 left-0 hidden h-11 -translate-y-1/2 items-center text-xs font-medium whitespace-nowrap text-blue-700 underline underline-offset-2 hover:no-underline focus-visible:outline-solid focus-visible:outline-2 focus-visible:outline-offset-2 focus-visible:outline-blue-500 sm:h-full @min-[4.5rem]:inline-flex dark:text-blue-300"
            >
              Open Patrol
            </A>
          </div>
        </Show>
        <Show when={!liveModel().isEmpty}>
          <div
            ref={controlsRef}
            class="flex w-full min-w-0 flex-wrap items-center gap-1.5 sm:ml-auto sm:w-auto"
          >
            <div
              class={`relative min-w-0 flex-1 sm:w-40 sm:flex-none ${props.lead ? '' : 'xl:w-52'}`}
            >
              <SearchIcon
                class="pointer-events-none absolute top-1/2 left-2.5 h-3.5 w-3.5 -translate-y-1/2 text-muted"
                aria-hidden="true"
              />
              <input
                ref={(element) => {
                  searchInputRef = element;
                }}
                type="text"
                inputMode="search"
                value={searchQuery()}
                onInput={(event) => setSearchQuery(event.currentTarget.value)}
                on:keydown={(event) => {
                  if (event.key === 'Escape' && searchQuery().length > 0) {
                    event.preventDefault();
                    event.stopPropagation();
                    setSearchQuery('');
                  }
                }}
                placeholder="Search map..."
                aria-label="Search map resources"
                aria-keyshortcuts="/"
                title="Search across all resources on the map, including grouped overflow items. Press / to focus."
                data-testid="infrastructure-map-search"
                class="h-11 w-full rounded-md border border-border bg-surface pr-10 pl-8 text-xs text-base-content placeholder:text-muted focus:border-blue-500 focus:ring-2 focus:ring-blue-500/30 focus:outline-none sm:h-8 sm:pr-8"
              />
              <Show when={searchQuery().length > 0}>
                <button
                  type="button"
                  class="absolute top-1/2 right-1 inline-flex h-9 w-9 -translate-y-1/2 items-center justify-center rounded-full text-muted hover:bg-surface-hover hover:text-base-content focus-visible:outline-solid focus-visible:outline-2 focus-visible:outline-blue-500 sm:h-6 sm:w-6"
                  aria-label="Clear map search"
                  onClick={() => {
                    setSearchQuery('');
                    searchInputRef?.focus();
                  }}
                >
                  <XIcon class="h-3.5 w-3.5 sm:h-3 sm:w-3" aria-hidden="true" />
                </button>
              </Show>
            </div>
            <Show when={props.lead && (liveModel().attentionCount > 0 || attentionOnly())}>
              <button
                type="button"
                data-testid="infrastructure-map-attention-filter"
                aria-pressed={attentionOnly()}
                title="Show only critical resources and warnings"
                class={`inline-flex h-11 min-w-11 shrink-0 items-center justify-center gap-1.5 rounded-md border px-2 text-xs font-medium transition-colors focus-visible:outline-solid focus-visible:outline-2 focus-visible:outline-offset-2 focus-visible:outline-amber-500 sm:h-8 ${
                  attentionOnly()
                    ? 'border-amber-700 bg-amber-700 text-white hover:bg-amber-800 dark:border-amber-500 dark:bg-amber-500 dark:text-slate-950 dark:hover:bg-amber-400'
                    : 'border-border bg-surface text-base-content hover:bg-surface-hover'
                }`}
                onClick={() => setAttentionOnly((active) => !active)}
              >
                <TriangleAlertIcon
                  class={`h-3.5 w-3.5 ${attentionOnly() ? '' : 'text-amber-700 dark:text-amber-400'}`}
                  aria-hidden="true"
                />
                <span class="hidden sm:inline">Needs attention</span>
                <span class="max-[360px]:sr-only sm:hidden">Issues</span>
              </button>
            </Show>
            <Show when={menuLayout() !== 'phone'}>
              <FilterButtonGroup
                variant="compact"
                ariaLabel="Map layout"
                data-testid="infrastructure-map-layout"
                options={LAYOUT_OPTIONS}
                value={layoutMode()}
                onChange={(value) => setLayoutMode(value)}
              />
            </Show>
            <Show when={!menuLayout() || menuLayout() === 'wide'}>
              <FilterButtonGroup
                variant="compact"
                ariaLabel="Map detail"
                options={DENSITY_OPTIONS}
                value={density()}
                onChange={(value) => setDensityChoice(value)}
              />
            </Show>
            <div
              class="hidden items-center rounded-md border border-border bg-surface shadow-xs md:inline-flex"
              role="group"
              aria-label="Map zoom"
            >
              <button
                type="button"
                class="inline-flex min-h-11 min-w-11 items-center justify-center rounded-l-md text-muted transition-colors hover:bg-surface-hover hover:text-base-content focus-visible:outline-solid focus-visible:outline-2 focus-visible:-outline-offset-2 focus-visible:outline-blue-500 disabled:cursor-not-allowed disabled:opacity-40 sm:h-8 sm:min-h-0 sm:w-7 sm:min-w-0"
                aria-label="Zoom out"
                title="Zoom out"
                disabled={zoom() <= MIN_ZOOM}
                onClick={() => setZoomClamped(zoom() - ZOOM_STEP)}
              >
                <ZoomOutIcon class="h-3.5 w-3.5" aria-hidden="true" />
              </button>
              <button
                type="button"
                class="inline-flex h-8 w-[4.5rem] items-center justify-center gap-1 border-x border-border text-xs font-medium text-base-content tabular-nums transition-colors enabled:hover:bg-surface-hover focus-visible:outline-solid focus-visible:outline-2 focus-visible:-outline-offset-2 focus-visible:outline-blue-500"
                aria-label={
                  zoom() > MIN_ZOOM ? 'Fit' : overviewZoom() ? 'Enlarge map' : 'Zoom 100%'
                }
                aria-description={`Current zoom ${zoomLabel()}`}
                title={
                  zoom() > MIN_ZOOM
                    ? 'Reset zoom and pan to fit'
                    : overviewZoom()
                      ? 'Enlarge the map to read the labels. Drag to pan.'
                      : 'Use Ctrl+scroll or click + to zoom in'
                }
                data-testid="infrastructure-map-zoom-reset"
                disabled={zoom() === MIN_ZOOM && !overviewZoom()}
                onClick={() => {
                  const enlarge = overviewZoom();
                  if (zoom() === MIN_ZOOM && enlarge) setZoomClamped(enlarge);
                  else resetZoom();
                }}
              >
                {zoom() > MIN_ZOOM
                  ? `Fit ${zoomLabel()}`
                  : overviewZoom()
                    ? 'Enlarge'
                    : zoomLabel()}
              </button>
              <button
                type="button"
                class="inline-flex min-h-11 min-w-11 items-center justify-center rounded-r-md text-muted transition-colors hover:bg-surface-hover hover:text-base-content focus-visible:outline-solid focus-visible:outline-2 focus-visible:-outline-offset-2 focus-visible:outline-blue-500 disabled:cursor-not-allowed disabled:opacity-40 sm:h-8 sm:min-h-0 sm:w-7 sm:min-w-0"
                aria-label="Zoom in"
                title="Zoom in"
                disabled={zoom() >= MAX_ZOOM}
                onClick={() => setZoomClamped(zoom() + ZOOM_STEP)}
              >
                <ZoomInIcon class="h-3.5 w-3.5" aria-hidden="true" />
              </button>
            </div>
            <Show
              keyed
              when={menuLayout()}
              fallback={
                <>
                  <Button
                    variant={liveTraffic() && !isEstateStale() ? 'primaryFlat' : 'secondary'}
                    size="sm"
                    class="gap-1.5"
                    aria-pressed={liveTraffic()}
                    data-testid="infrastructure-map-live-traffic"
                    title={
                      isEstateStale()
                        ? 'Live traffic motion is paused while map readings are stale.'
                        : 'Show live network and disk activity on active workloads and network connectors.'
                    }
                    onClick={() => setLiveTraffic((active) => !active)}
                  >
                    <ActivityIcon class="h-3.5 w-3.5" aria-hidden="true" />
                    Live traffic
                  </Button>
                  <Button
                    variant={namesHidden() ? 'primaryFlat' : 'secondary'}
                    size="sm"
                    class="gap-1.5"
                    aria-pressed={namesHidden()}
                    title="Replace every name with what the thing is, so the image is safe to post"
                    onClick={toggleNamesHidden}
                  >
                    <EyeOffIcon class="h-3.5 w-3.5" aria-hidden="true" />
                    Hide names
                  </Button>
                  <Button
                    variant="secondary"
                    size="sm"
                    class="gap-1.5"
                    disabled={exporting()}
                    title="Save this map as an image file"
                    onClick={() => void handleDownload()}
                  >
                    <DownloadIcon class="h-3.5 w-3.5" aria-hidden="true" />
                    Save image
                  </Button>
                </>
              }
            >
              <MapOptionsMenu
                groups={options()}
                active={namesHidden()}
                viewportBottom={viewportBottom()}
              />
            </Show>
          </div>
        </Show>
      </div>

      <Show when={hasActiveFilter() && !liveModel().isEmpty}>
        <div
          class="flex flex-wrap items-center gap-x-2 gap-y-1 rounded-md border border-border bg-surface-alt/60 px-2 py-0.5 text-xs text-muted sm:px-3 sm:py-1.5"
          data-testid="infrastructure-map-filter-bar"
        >
          <span role="status" aria-atomic="true">
            <Show
              when={relatedCount() > 0}
              fallback={
                <>
                  Showing{' '}
                  <strong class="font-semibold text-base-content">
                    {matchedResourceCount().toLocaleString()}
                  </strong>{' '}
                  of {totalResourceCount().toLocaleString()} resources
                </>
              }
            >
              <Show when={directCount() > 0}>
                <strong class="font-semibold text-base-content">
                  {directCount().toLocaleString()} {directCount() === 1 ? 'match' : 'matches'}
                </strong>
                {' + '}
              </Show>
              {relatedCount().toLocaleString()} connected
              <span class="max-sm:sr-only">
                {' '}
                {relatedCount() === 1 ? 'container' : 'containers'}
              </span>
            </Show>
          </span>
          <Show when={attentionOnly()}>
            <span
              class="inline-flex items-center gap-1 rounded-full border border-amber-300 bg-amber-100/80 px-2.5 py-0.5 text-[11px] font-medium text-amber-900 dark:border-amber-700/70 dark:bg-amber-900/30 dark:text-amber-200 sm:px-2"
              classList={{ 'max-sm:hidden': !!props.lead }}
            >
              Critical &amp; Warning
              <button
                type="button"
                aria-label="Clear attention filter"
                class="relative -mr-1 inline-flex h-7 w-7 items-center justify-center rounded-full text-amber-900 hover:bg-amber-200/70 focus-visible:outline-solid focus-visible:outline-2 focus-visible:outline-amber-600 dark:text-amber-200 dark:hover:bg-amber-900/60 sm:h-4 sm:w-4 sm:after:absolute sm:after:-inset-1"
                onClick={(event) => focusSearchAfter(event, () => setAttentionOnly(false))}
              >
                <XIcon class="h-3 w-3" aria-hidden="true" />
              </button>
            </span>
          </Show>
          <Show when={activeTrafficOnly()}>
            <span class="inline-flex items-center gap-1 rounded-full border border-blue-300 bg-blue-50 px-2.5 py-0.5 text-[11px] font-medium text-blue-700 dark:border-blue-700 dark:bg-blue-950/60 dark:text-blue-300 sm:px-2">
              Active traffic
              <button
                type="button"
                aria-label="Clear active traffic filter"
                class="relative -mr-1 inline-flex h-7 w-7 items-center justify-center rounded-full hover:bg-blue-100/80 hover:text-blue-900 focus-visible:outline-solid focus-visible:outline-2 focus-visible:outline-blue-500 dark:hover:bg-blue-900/60 dark:hover:text-blue-100 sm:h-4 sm:w-4 sm:after:absolute sm:after:-inset-1"
                onClick={(event) => focusSearchAfter(event, () => setActiveTrafficOnly(false))}
              >
                <XIcon class="h-3 w-3" aria-hidden="true" />
              </button>
            </span>
          </Show>
          <Show when={activeNetworkLabel()}>
            {(label) => (
              <span class="inline-flex items-center gap-1 rounded-full border border-blue-300 bg-blue-50 px-2.5 py-0.5 text-[11px] font-medium text-blue-700 dark:border-blue-700 dark:bg-blue-950/60 dark:text-blue-300 sm:px-2">
                Network: {label()}
                <button
                  type="button"
                  aria-label="Clear network filter"
                  class="relative -mr-1 inline-flex h-7 w-7 items-center justify-center rounded-full hover:bg-blue-100/80 hover:text-blue-900 focus-visible:outline-solid focus-visible:outline-2 focus-visible:outline-blue-500 dark:hover:bg-blue-900/60 dark:hover:text-blue-100 sm:h-4 sm:w-4 sm:after:absolute sm:after:-inset-1"
                  onClick={(event) => focusSearchAfter(event, () => setNetworkFilter(null))}
                >
                  <XIcon class="h-3 w-3" aria-hidden="true" />
                </button>
              </span>
            )}
          </Show>
          <Show when={hasVisibleMatches()}>
            <button
              type="button"
              class="ml-auto inline-flex min-h-11 items-center rounded-sm px-2 font-medium text-blue-700 hover:underline focus-visible:outline-solid focus-visible:outline-2 focus-visible:outline-blue-500 dark:text-blue-300 sm:min-h-6 sm:px-1"
              aria-label="Clear filters"
              onClick={(event) => focusSearchAfter(event, clearFilters)}
            >
              <span>
                Clear<span class="max-sm:sr-only"> filters</span>
              </span>
            </button>
          </Show>
        </div>
      </Show>

      <Show when={staleNotice()}>
        {(notice) => (
          <Show
            when={!props.lead}
            fallback={
              <p
                role="status"
                class="px-2.5 text-xs text-amber-800 dark:text-amber-300"
                data-testid="infrastructure-map-stale-notice"
              >
                {readingsInBrief()}
              </p>
            }
          >
            <InlineNotice
              tone="warning"
              role="status"
              icon={<TriangleAlertIcon class="h-4 w-4" aria-hidden="true" />}
              data-testid="infrastructure-map-stale-notice"
            >
              <strong>{notice().headline}</strong> {notice().detail}
            </InlineNotice>
          </Show>
        )}
      </Show>

      <div class="flex min-w-0 flex-col gap-3 lg:flex-row lg:items-start">
        <div
          ref={(element) => {
            stageRef = element;
          }}
          class="flex min-w-0 flex-1 flex-col gap-3"
          data-testid="infrastructure-map-stage"
          onPointerLeave={(event) => {
            if (!isTouch(event)) {
              clearPointerInspection();
            }
          }}
        >
          <div
            ref={(element) => {
              frameRef = element;
              observed.setElement(element);
            }}
            class="min-w-0"
          >
            <Show
              when={fitted()}
              fallback={
                <Show
                  when={!loading() && liveModel().isEmpty}
                  fallback={
                    <div role="status" class="p-6 text-sm text-muted">
                      Drawing the map...
                    </div>
                  }
                >
                  <Show
                    when={Boolean(loadError())}
                    fallback={
                      <EmptyState
                        headingLevel={2}
                        icon={<MapIcon class="h-6 w-6" aria-hidden="true" />}
                        title="Nothing to draw yet"
                        description={
                          canAddSystem()
                            ? 'The map draws itself from the systems Pulse monitors. Add one and it appears here.'
                            : 'The map draws itself from the systems Pulse monitors. None has been added yet. Ask a Pulse administrator to add one.'
                        }
                        actions={
                          <Show when={canAddSystem()}>
                            <ButtonLink
                              href={buildInfrastructureWorkspacePath()}
                              variant="secondary"
                              size="sm"
                            >
                              Add a system
                            </ButtonLink>
                          </Show>
                        }
                      />
                    }
                  >
                    <EmptyState
                      headingLevel={2}
                      icon={
                        <TriangleAlertIcon
                          class="h-6 w-6 text-amber-700 dark:text-amber-300"
                          aria-hidden="true"
                        />
                      }
                      title="Could not load the map"
                      description="Pulse could not load your monitored resources. Check the connection and try again."
                      actions={
                        <Button variant="secondary" size="sm" onClick={() => void refetch?.()}>
                          Try again
                        </Button>
                      }
                    />
                  </Show>
                </Show>
              }
            >
              {(current) => (
                <Show
                  when={hasVisibleMatches()}
                  fallback={
                    <EmptyState
                      headingLevel={2}
                      icon={
                        onlyAttention() ? (
                          <CircleCheckIcon
                            class="h-6 w-6 text-green-700 dark:text-green-400"
                            aria-hidden="true"
                          />
                        ) : (
                          <SearchIcon class="h-6 w-6" aria-hidden="true" />
                        )
                      }
                      title={onlyAttention() ? 'Nothing needs attention' : 'No matching resources'}
                      description={
                        onlyAttention()
                          ? 'There are no critical resources or warnings on the map.'
                          : 'Try another search or clear the filters to see the whole map.'
                      }
                      actions={
                        <Button
                          variant="secondary"
                          size="sm"
                          onClick={(event) => focusSearchAfter(event, clearFilters)}
                        >
                          Clear filters
                        </Button>
                      }
                    />
                  }
                >
                  <div
                    ref={(element) => {
                      viewportRef = element;
                    }}
                    data-testid="infrastructure-map-viewport"
                    class={
                      zoom() > MIN_ZOOM
                        ? `relative overflow-hidden rounded-lg border border-border/70 bg-surface/40 ${
                            space()?.phone ? '' : 'touch-none '
                          }${dragging() ? 'cursor-grabbing' : 'cursor-grab'}`
                        : 'relative'
                    }
                    style={
                      zoom() > MIN_ZOOM && !space()?.phone
                        ? { height: `${Math.floor(current().scene.height * current().scale)}px` }
                        : undefined
                    }
                    onPointerDown={handleViewportPointerDown}
                    onPointerMove={handleViewportPointerMove}
                    onPointerUp={endViewportDrag}
                    onPointerCancel={endViewportDrag}
                    onLostPointerCapture={endViewportDrag}
                    onWheel={handleViewportWheel}
                  >
                    <div
                      style={
                        zoom() > MIN_ZOOM
                          ? {
                              transform: `translate3d(${pan().x}px, ${pan().y}px, 0) scale(${zoom()})`,
                              'transform-origin': 'center top',
                            }
                          : undefined
                      }
                    >
                      <svg
                        ref={(element) => {
                          setSvgElement(element);
                          // In the capture phase, so it runs before the router's own
                          // click handler, which follows links.
                          element.addEventListener('click', handleSvgClick, true);
                          onCleanup(() => {
                            element.removeEventListener('click', handleSvgClick, true);
                            setSvgElement(undefined);
                          });
                        }}
                        class="mx-auto block max-w-full select-none"
                        width={Math.floor(current().scene.width * current().scale)}
                        height={Math.floor(current().scene.height * current().scale)}
                        viewBox={`0 0 ${current().scene.width} ${current().scene.height}`}
                        role="group"
                        aria-label="Infrastructure map"
                        aria-describedby="infrastructure-map-keys"
                        onPointerOver={(event) => {
                          // Docking the drawer can move another tile under a stationary
                          // pointer. Wait for actual movement before inspecting a new tile.
                          if (drawerTarget()) return;
                          if (!isTouch(event)) setByKeys(false);
                          showFor(event);
                        }}
                        onPointerMove={(event) => {
                          if (!drawerTarget() || isTouch(event)) return;
                          setByKeys(false);
                          showFor(event);
                        }}
                        onPointerLeave={(event) => {
                          if (isTouch(event)) return;
                          const next = event.relatedTarget;
                          if (next instanceof Node && stageRef?.contains(next)) return;
                          clearPointerInspection();
                        }}
                        onKeyDown={handleKey}
                        onFocusIn={handleFocusIn}
                        onFocusOut={(event) => {
                          if (redrawingSvg) return;
                          const next = event.relatedTarget;
                          if (next instanceof Node && svgElement()?.contains(next)) return;
                          setFocusedHitId(null);
                          setFocusInspectorDismissed(false);
                          if (next instanceof Node && inspectorRef?.contains(next)) return;
                          if (armed() === null) {
                            clearInspection();
                          }
                        }}
                      />
                    </div>
                    <Show when={pinPosition()}>
                      {(position) => (
                        <button
                          type="button"
                          tabindex={-1}
                          aria-label="Pin details"
                          title={`Pin details for ${hoveredHit()?.name}`}
                          class="group absolute inline-flex h-6 w-6 items-center justify-center rounded-full"
                          style={position()}
                          onPointerDown={(event) => {
                            event.preventDefault();
                            event.stopPropagation();
                          }}
                          onClick={() => {
                            pinDetails();
                            inspectorRef?.querySelector('button')?.focus({ preventScroll: true });
                          }}
                        >
                          <span class="pointer-events-none inline-flex h-5 w-5 items-center justify-center rounded-full border border-blue-500 bg-surface text-blue-700 shadow-sm group-hover:bg-blue-600 group-hover:text-white dark:text-blue-300 dark:group-hover:text-white">
                            <PinIcon class="h-3 w-3" aria-hidden="true" />
                          </span>
                        </button>
                      )}
                    </Show>
                  </div>
                </Show>
              )}
            </Show>
            <Show when={fitted() && hasVisibleMatches()}>
              <p id="infrastructure-map-keys" class="sr-only">
                Arrow keys move between tiles. Home and End go to the first and last. From the first
                tile press Up for groups and networks. Use Left and Right to browse, Enter to
                inspect and Down to return. On a resource link, Space pins details and Escape closes
                them. Tab leaves the map.
              </p>
            </Show>
          </div>

          <Show when={scene()}>
            {/* A tap opens details beside the tile, so the phone legend can
              scroll away. A pointer or keyboard still needs the inspector
              in view on a narrow screen. Offset the shell's py-1 / sm:py-6
              to sit directly above the measured navigation bar. */}
            <div
              class={`sticky z-10 grid min-w-0 grid-cols-1 bg-surface bottom-[calc(var(--pulse-mobile-nav-height,0px)-0.25rem)] sm:bottom-[calc(var(--pulse-mobile-nav-height,0px)-1.5rem)] ${
                showHoverInspector()
                  ? ''
                  : 'max-md:pointer-coarse:relative max-md:pointer-coarse:bottom-auto max-md:pointer-coarse:z-auto'
              }`}
              data-testid="infrastructure-map-footer"
            >
              <ul
                ref={(element) => {
                  legendRef = element;
                  // The legend arrives after the first drawing, and wraps to more
                  // lines as the window narrows. Either way the map gets less room.
                  // Keeping it in normal flow (visibility: hidden while inspecting)
                  // guarantees hover/focus never changes footer height or resizes the map.
                  if (typeof ResizeObserver === 'undefined') return;
                  const observer = new ResizeObserver(() => requestAnimationFrame(measure));
                  observer.observe(element);
                  onCleanup(() => {
                    observer.disconnect();
                    legendRef = undefined;
                  });
                }}
                class={`col-start-1 row-start-1 flex min-h-12 flex-wrap items-center gap-x-4 gap-y-1 self-center text-xs text-muted ${
                  showHoverInspector() ? 'invisible pointer-events-none' : ''
                }`}
                aria-label="Legend"
                aria-hidden={showHoverInspector() ? 'true' : undefined}
                onFocusIn={() => {
                  setLegendHasFocus(true);
                  clearInspection();
                }}
                onFocusOut={(event) => {
                  const next = event.relatedTarget;
                  if (!(next instanceof Node && legendRef?.contains(next))) {
                    setLegendHasFocus(false);
                  }
                }}
              >
                <For each={LEGEND}>
                  {([variant, label]) => (
                    <li class="inline-flex items-center gap-1.5">
                      <StatusDot variant={variant} size="sm" />
                      {label}
                    </li>
                  )}
                </For>
                <li class="inline-flex items-center gap-1.5">
                  <span
                    class="inline-block h-2 w-2 shrink-0 rounded-full border-[1.5px] border-slate-400"
                    aria-hidden="true"
                  />
                  Off
                </li>
                <Show when={body()?.hasPatrolAttention}>
                  <li class="inline-flex items-center gap-1.5">
                    <svg class="h-2.5 w-4 shrink-0" viewBox="0 0 16 10" aria-hidden="true">
                      <rect {...MAP_PATROL_MARK.rect} />
                      <path {...MAP_PATROL_MARK.path} />
                    </svg>
                    Patrol finding
                  </li>
                </Show>
                <li>
                  CPU and memory: amber at 75%, red at 90%. These are load levels, not alert limits.
                </li>
                <Show when={liveTraffic() && !model().liveSamplesExpired}>
                  <li
                    class="inline-flex items-center gap-1.5"
                    data-testid="infrastructure-map-legend-traffic"
                    title={
                      body()?.still
                        ? 'Blue glow and line width scale with live transfer rate on active network links'
                        : 'Blue glow, line width, and moving packets scale with live transfer rate on active network links'
                    }
                  >
                    <span class="inline-flex items-center gap-1" aria-hidden="true">
                      <span class="inline-block w-3 shrink-0 border-t-[1.5px] border-dashed border-blue-600/50 dark:border-blue-400/50" />
                      <span class="text-[10px]">→</span>
                      <span class="inline-flex items-center">
                        <span class="inline-block h-[3px] w-3.5 rounded-full bg-blue-600/85 dark:bg-blue-400/90" />
                        <span class="-ml-1.5 inline-block h-2 w-2 rounded-full bg-blue-600 ring-2 ring-blue-500/35 dark:bg-blue-300 dark:ring-blue-400/40" />
                      </span>
                    </span>
                    Live flow: light → heavy
                  </li>
                </Show>
                <Show when={activeDiagram()?.hasLinkSpeeds}>
                  <li
                    class="inline-flex items-center gap-1.5"
                    data-testid="infrastructure-map-legend-speed"
                    title="Base connector line width reflects reported physical NIC speed"
                  >
                    <span class="inline-flex items-center gap-1" aria-hidden="true">
                      <span class="inline-block h-[3px] w-3.5 rounded-full bg-slate-400 dark:bg-slate-500" />
                      <span class="text-[10px]">10G</span>
                      <span class="inline-block h-[1.5px] w-3.5 rounded-full bg-slate-400 dark:bg-slate-500" />
                      <span class="text-[10px]">1G</span>
                    </span>
                    Link speed
                  </li>
                </Show>
                <li class="ml-auto">
                  <span class="hidden md:inline">Hover or focus a tile to see connections.</span>
                  <span class="md:hidden">Tap a tile for details.</span>
                  <Show when={!kioskMode()}>
                    {' '}
                    <a
                      href={MAP_DOC_URL}
                      title="Built passively from monitored data (no network scanning)."
                      class="underline underline-offset-2 hover:text-base-content"
                    >
                      How the map works
                    </a>
                  </Show>
                </li>
              </ul>
              <Show when={showHoverInspector() ? inspectorSummary() : null}>
                {(summary) => (
                  <MapInspectorBar
                    ref={(element) => {
                      inspectorRef = element;
                    }}
                    summary={summary()}
                    spaceToPin={
                      !!hoveredHit() &&
                      !hoveredHit()?.inspectTarget &&
                      (byKeys() || document.activeElement === document.body)
                    }
                    pinned={pinned()}
                    href={
                      pinned() && hoveredHit()?.navigable
                        ? hrefForHit(hits().findIndex((hit) => hit.id === hover()))
                        : null
                    }
                    hrefForResource={hrefForResourceId}
                    onDismiss={dismissPin}
                    onLeave={clearInspection}
                  />
                )}
              </Show>
            </div>
          </Show>
        </div>

        <InfrastructureMapDrawer
          target={drawerTarget()}
          dockedHeight={space()?.height}
          diagram={drawerDiagram()}
          activeNetworkId={networkFilter()}
          activeTrafficOnly={activeTrafficOnly()}
          namesHidden={namesHidden()}
          kioskMode={kioskMode()}
          hrefForResourceId={hrefForResourceId}
          panel={navigation?.panel()}
          onSelectTarget={(next) => {
            if (!navigation?.inspect(next)) setDockedTarget(next);
          }}
          onFilterByNetwork={(next) => setNetworkFilter(next)}
          onFilterByActiveTraffic={(active) => setActiveTrafficOnly(active)}
          onClose={closeDrawer}
        />
      </div>
    </div>
  );
}
