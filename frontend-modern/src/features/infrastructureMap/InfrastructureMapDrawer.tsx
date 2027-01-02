import {
  For,
  Match,
  Show,
  Switch,
  createEffect,
  createMemo,
  createSignal,
  on,
  onCleanup,
  onMount,
  type JSX,
} from 'solid-js';
import { Portal } from 'solid-js/web';
import ArrowLeftIcon from 'lucide-solid/icons/arrow-left';
import ChevronRightIcon from 'lucide-solid/icons/chevron-right';
import ExternalLinkIcon from 'lucide-solid/icons/external-link';
import GlobeIcon from 'lucide-solid/icons/globe';
import NetworkIcon from 'lucide-solid/icons/network';
import SearchIcon from 'lucide-solid/icons/search';
import TriangleAlertIcon from 'lucide-solid/icons/triangle-alert';
import XIcon from 'lucide-solid/icons/x';
import { Button } from '@/components/shared/Button';
import { MetadataBadge } from '@/components/shared/MetadataBadge';
import { StatusDot } from '@/components/shared/StatusDot';
import { useDialogState } from '@/components/shared/useDialogState';
import { parseBackupTimestampMs } from '@/utils/backupTimestamp';
import { formatRelativeTime, formatSpeed } from '@/utils/format';
import { getServerNow, useRelativeTimeNow } from '@/utils/relativeTimeClock';
import type { StatusIndicatorVariant } from '@/utils/status';
import { formatTemperature } from '@/utils/temperature';
import { MAP_DOCKED_QUERY } from './useMapNavigation';
import { mapTileType, type MapInspectTarget } from './infrastructureMapLayout';
import {
  MAP_LINK_SATURATED_PERCENT,
  formatMapMemory,
  type MapHealth,
} from './infrastructureMapModel';
import {
  collectActiveTrafficTiles,
  collectExposedEntries,
  collectNetworkTiles,
  compareDiagramTilesByAttention,
  compareDiagramTilesByTraffic,
  findDiagramGroup,
  findDiagramHostFrame,
  formatMapLatency,
  mapConnectionPreview,
  formatMapLinkSpeed,
  hostWorkloadLabel,
  isDiagramTileActive,
  isDiagramTileAttention,
  matchesDiagramTileQuery,
  tileActivityBytes,
  type DiagramExposedEntry,
  type DiagramNetwork,
  type DiagramTile,
  type ServiceDiagram,
} from './infrastructureMapServices';

type DrawerHealthFilter = 'all' | 'attention' | 'stale' | 'ok' | 'off' | 'unknown';
type DrawerExposedFilter = 'all' | 'proxied' | 'ports';
type DrawerSortMode = 'attention' | 'traffic';

interface DrawerEntry {
  tile: DiagramTile;
  groupLabel?: string;
}

interface DrawerView {
  query: string;
  healthFilter: DrawerHealthFilter;
  exposedFilter: DrawerExposedFilter;
  sortMode: DrawerSortMode;
}

export interface MapInspectorPanel {
  target: MapInspectTarget;
  view?: DrawerView;
  scrollTop: number;
}

interface InfrastructureMapDrawerProps {
  panel?: MapInspectorPanel;
  /** The measured drawing area below the toolbar. Portalled overlays use the full window. */
  dockedHeight?: number;
  target: MapInspectTarget | null;
  diagram: ServiceDiagram | null;
  activeNetworkId: string | null;
  activeTrafficOnly?: boolean;
  namesHidden?: boolean;
  kioskMode?: boolean;
  hrefForResourceId: (id: string) => string | null;
  onSelectTarget: (target: MapInspectTarget) => void;
  onFilterByNetwork: (networkId: string | null) => void;
  onFilterByActiveTraffic?: (active: boolean) => void;
  onClose: () => void;
}

const healthVariant = (health: MapHealth): StatusIndicatorVariant => {
  switch (health) {
    case 'ok':
      return 'success';
    case 'attention':
      return 'warning';
    case 'critical':
      return 'danger';
    default:
      return 'muted';
  }
};

const healthBadge = (
  health: MapHealth,
): { label: string; tone: 'danger' | 'warning' | 'neutral' } | null => {
  switch (health) {
    case 'critical':
      return { label: 'Critical', tone: 'danger' };
    case 'attention':
      return { label: 'Needs attention', tone: 'warning' };
    case 'stale':
      return { label: 'Not reporting', tone: 'neutral' };
    case 'off':
      return { label: 'Off', tone: 'neutral' };
    default:
      return null;
  }
};

const formatDrawerNet = (tile: DiagramTile): string => {
  if (tile.netRxBytes === undefined && tile.netTxBytes === undefined) return '';
  const rx = tile.netRxBytes ?? 0;
  const tx = tile.netTxBytes ?? 0;
  const total = tile.netTotalBytes ?? rx + tx;
  if (total <= 0) return '';
  if (total < 1024) return 'Net <1 KB/s';
  return `Net ↓ ${formatSpeed(rx)} ↑ ${formatSpeed(tx)}`;
};

const formatDrawerDisk = (tile: DiagramTile): string => {
  if (tile.diskReadBytes === undefined && tile.diskWriteBytes === undefined) return '';
  const read = tile.diskReadBytes ?? 0;
  const write = tile.diskWriteBytes ?? 0;
  const total = tile.diskTotalBytes ?? read + write;
  if (total <= 0) return '';
  if (total < 1024) return 'Disk <1 KB/s';
  const parts: string[] = [];
  if (read > 0) parts.push(`R ${formatSpeed(read)}`);
  if (write > 0) parts.push(`W ${formatSpeed(write)}`);
  return `Disk ${parts.join(' ')}`;
};

const networkSubtitle = (network: DiagramNetwork): string => {
  const count =
    network.kind === 'bridge'
      ? `${network.memberCount.toLocaleString()} connected`
      : `${network.memberCount.toLocaleString()} ${network.memberCount === 1 ? 'address' : 'addresses'}`;
  const throughput =
    network.netTotalBytes !== undefined && network.netTotalBytes >= 1024
      ? formatSpeed(network.netTotalBytes)
      : '';
  const linkSpeed = network.linkSpeedMbps ? formatMapLinkSpeed(network.linkSpeedMbps) : '';
  return [network.detail, count, throughput, linkSpeed].filter(Boolean).join(' · ');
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

const certWarningTone = (warning: string): 'danger' | 'warning' =>
  warning === 'Cert expired' || warning === 'Cert invalid' ? 'danger' : 'warning';

const zfsStateTone = (state: string): 'danger' | 'warning' =>
  /FAULT|OFFLINE|UNAVAIL|FAIL/i.test(state) ? 'danger' : 'warning';

export const formatCompactUptime = (seconds?: number): string => {
  if (seconds === undefined || !Number.isFinite(seconds) || seconds <= 0) return '';
  if (seconds < 3600) return `Up ${Math.max(1, Math.floor(seconds / 60))}m`;
  if (seconds < 86400) return `Up ${Math.floor(seconds / 3600)}h`;
  return `Up ${Math.floor(seconds / 86400)}d`;
};

export const formatBackupAge = (iso?: string, nowMs = getServerNow()): string => {
  if (!iso) return '';
  const parsed = parseBackupTimestampMs(iso.trim());
  if (parsed === undefined || parsed <= 0) return '';
  const diffSeconds = Math.floor((nowMs - parsed) / 1000);
  if (diffSeconds < 0) return '';
  if (diffSeconds < 3600) return 'Backed up <1h ago';
  if (diffSeconds < 86400) return `Backed up ${Math.floor(diffSeconds / 3600)}h ago`;
  return `Backed up ${Math.floor(diffSeconds / 86400)}d ago`;
};

const tileSubtitle = (entry: DrawerEntry, host?: string): string =>
  [
    entry.groupLabel,
    mapTileType(entry.tile),
    entry.tile.hostName &&
    entry.tile.hostName !== host &&
    entry.tile.hostName !== entry.groupLabel &&
    entry.tile.hostName !== entry.tile.caption &&
    !entry.tile.caption.includes(entry.tile.hostName)
      ? `On ${entry.tile.hostName}`
      : '',
    entry.tile.caption === host || entry.tile.caption === entry.tile.typeLabel
      ? ''
      : entry.tile.caption,
    entry.tile.address && !entry.tile.caption.includes(entry.tile.address)
      ? entry.tile.address
      : '',
    entry.tile.detail ? `Published ${entry.tile.detail}` : '',
    entry.tile.diskSummary ? `Disks: ${entry.tile.diskSummary}` : '',
    formatDockerNetworks(entry.tile.dockerNetworks),
  ]
    .filter(Boolean)
    .join(' · ');

const formatDrawerLinkSpeed = (tile: DiagramTile): string => {
  if (!tile.linkSpeedMbps) return '';
  return tile.linkUtilizationPercent !== undefined
    ? `${formatMapLinkSpeed(tile.linkSpeedMbps)} link (${tile.linkUtilizationPercent}%)`
    : `${formatMapLinkSpeed(tile.linkSpeedMbps)} link`;
};

const formatDrawerGpu = (tile: DiagramTile): string => {
  if (!tile.gpuSummary) return '';
  return [
    `GPU ${tile.gpuSummary}`,
    tile.gpuUtilPercent !== undefined ? `${Math.round(tile.gpuUtilPercent)}%` : '',
    tile.gpuTempC !== undefined ? formatTemperature(tile.gpuTempC) : '',
  ]
    .filter(Boolean)
    .join(' · ');
};

const tileMetrics = (tile: DiagramTile, nowMs?: number): string =>
  [
    tile.usedPercent !== undefined ? `${Math.round(tile.usedPercent)}% used` : '',
    tile.sizeLabel && !tile.caption.includes(tile.sizeLabel) ? tile.sizeLabel : '',
    tile.vdevLayout ?? '',
    tile.cpu !== undefined ? `CPU ${Math.round(tile.cpu)}%` : '',
    formatMapMemory('Mem', tile),
    tile.temperatureC !== undefined ? formatTemperature(tile.temperatureC) : '',
    formatDrawerGpu(tile),
    formatDrawerNet(tile),
    formatDrawerDisk(tile),
    formatProbeAndLatency(tile.probeSummary, tile.latencyMs),
    formatDrawerLinkSpeed(tile),
    formatCompactUptime(tile.uptimeSeconds),
    formatBackupAge(tile.lastBackupAt, nowMs),
    tile.pendingUpdates && tile.pendingUpdates > 0
      ? `${tile.pendingUpdates.toLocaleString()} ${tile.pendingUpdates === 1 ? 'update' : 'updates'}`
      : '',
  ]
    .filter(Boolean)
    .join(' · ');

const exposedEntrySubtitle = (entry: DiagramExposedEntry): string =>
  [
    entry.groupLabel,
    entry.tile.hostName && entry.tile.hostName !== entry.groupLabel ? entry.tile.hostName : '',
    entry.tile.typeLabel,
  ]
    .filter(Boolean)
    .join(' · ');

/**
 * Rows that stay the same elements while a refresh changes what they read.
 * Every refresh makes new entries, and a list of those would put new elements
 * in place of the one with the keyboard focus or under a finger.
 */
const createSteadyRows = <T,>(entries: () => readonly T[], idOf: (entry: T) => string) => {
  const byId = createMemo(() => new Map(entries().map((entry) => [idOf(entry), entry] as const)));
  let focused: Element | null = null;
  const ids = createMemo(() => {
    focused = document.activeElement;
    return [...byId().keys()];
  });
  // The browser takes the focus off a row that moves to another place.
  createEffect(
    on(
      ids,
      () => {
        if (
          document.activeElement === document.body &&
          focused instanceof HTMLElement &&
          focused.isConnected
        ) {
          focused.focus({ preventScroll: true });
        }
        focused = null;
      },
      { defer: true },
    ),
  );
  return {
    ids,
    // An entry that has gone reads as it last did until its row is taken out.
    entry: (id: string): (() => T) =>
      createMemo<T>((last) => byId().get(id) ?? last, byId().get(id)!),
  };
};

// Keep a focused row clear of wrapped filters. On a short screen where
// the filters would take most of the list, let them scroll away too.
function keepFiltersVisible(filters: HTMLDivElement) {
  onMount(() => {
    const scroller = filters.parentElement;
    if (!scroller) return;
    const measure = () => {
      const height = filters.offsetHeight;
      const sticky = height <= scroller.clientHeight / 2;
      filters.style.position = sticky ? 'sticky' : 'static';
      scroller.style.scrollPaddingTop = sticky ? `${height}px` : '';
    };
    measure();
    if (typeof ResizeObserver === 'undefined') return;
    const observer = new ResizeObserver(measure);
    observer.observe(filters);
    observer.observe(scroller);
    onCleanup(() => {
      observer.disconnect();
      scroller.style.scrollPaddingTop = '';
    });
  });
}

function MoreHostWarnings(props: { label: string; reasons: string[] }) {
  return (
    <details>
      <summary class="w-fit cursor-pointer py-2 font-medium underline-offset-2 hover:underline focus-visible:outline-solid focus-visible:outline-2 sm:py-1">
        {props.label}
      </summary>
      <ul class="list-disc space-y-0.5 pl-4">
        <For each={props.reasons}>{(reason) => <li>{reason}</li>}</For>
      </ul>
    </details>
  );
}

interface MapDrawerTileListItemProps {
  tile: DiagramTile;
  href: string | null | undefined;
  extendedBadges?: boolean;
  trafficBarPercent?: number;
  children: JSX.Element;
}

const MapDrawerTileListItem = (props: MapDrawerTileListItemProps) => {
  const badge = () => {
    if (
      props.tile.hasCollectionError &&
      props.tile.health === 'attention' &&
      !props.tile.hasActiveAlert
    ) {
      return { label: 'Collection error', tone: 'warning' as const };
    }
    return healthBadge(props.tile.health);
  };
  const showSecondaryCollectionErrorBadge = () =>
    Boolean(
      props.tile.hasCollectionError &&
      (props.tile.health !== 'attention' || props.tile.hasActiveAlert),
    );
  const rowContent = () => (
    <>
      <span class="mt-1 shrink-0">
        <Show
          when={props.tile.health !== 'off'}
          fallback={
            <span
              class="inline-block h-2 w-2 rounded-full border-[1.5px] border-slate-400"
              aria-hidden="true"
            />
          }
        >
          <StatusDot variant={healthVariant(props.tile.health)} size="sm" />
        </Show>
      </span>
      <div class="min-w-0 flex-1">
        <div class="flex flex-wrap items-center gap-1.5">
          <span class="truncate text-xs font-medium text-base-content">{props.tile.name}</span>
          <Show when={badge()}>
            {(item) => (
              <MetadataBadge tone={item().tone} size="xs" shape="rounded">
                {item().label}
              </MetadataBadge>
            )}
          </Show>
          <Show when={showSecondaryCollectionErrorBadge()}>
            <MetadataBadge tone="warning" size="xs" shape="rounded">
              Collection error
            </MetadataBadge>
          </Show>
          <Show when={(props.tile.linkDownCount ?? 0) > 0}>
            <MetadataBadge tone="neutral" size="xs" shape="rounded">
              {props.tile.linkDownCount === 1
                ? 'Link down'
                : `Link down (${props.tile.linkDownCount})`}
            </MetadataBadge>
          </Show>
          <Show
            when={
              props.tile.linkUtilizationPercent !== undefined &&
              props.tile.linkUtilizationPercent >= MAP_LINK_SATURATED_PERCENT
            }
          >
            <MetadataBadge tone="warning" size="xs" shape="rounded">
              Link busy ({props.tile.linkUtilizationPercent}%)
            </MetadataBadge>
          </Show>
          <Show when={props.extendedBadges && (props.tile.unhealthyDiskCount ?? 0) > 0}>
            <MetadataBadge tone="warning" size="xs" shape="rounded">
              {props.tile.unhealthyDiskCount === 1
                ? '1 disk unhealthy'
                : `${props.tile.unhealthyDiskCount} disks unhealthy`}
            </MetadataBadge>
          </Show>
          <Show when={props.extendedBadges && props.tile.rebuildInProgress}>
            <MetadataBadge tone="warning" size="xs" shape="rounded">
              Rebuilding
            </MetadataBadge>
          </Show>
          <Show
            when={
              props.extendedBadges &&
              props.tile.zfsState &&
              !(props.tile.rebuildInProgress && /^(rebuild|resilver)/i.test(props.tile.zfsState))
            }
          >
            <MetadataBadge tone={zfsStateTone(props.tile.zfsState!)} size="xs" shape="rounded">
              {props.tile.zfsState}
            </MetadataBadge>
          </Show>
          <Show when={props.extendedBadges && (props.tile.zfsErrorCount ?? 0) > 0}>
            <MetadataBadge tone="danger" size="xs" shape="rounded">
              {props.tile.zfsErrorCount === 1
                ? '1 ZFS error'
                : `${props.tile.zfsErrorCount!.toLocaleString()} ZFS errors`}
            </MetadataBadge>
          </Show>
          <Show when={props.extendedBadges}>
            <For each={props.tile.accelerators ?? []}>
              {(accel) => (
                <MetadataBadge tone="info" size="xs" shape="rounded">
                  {accel}
                </MetadataBadge>
              )}
            </For>
          </Show>
          <Show when={props.extendedBadges && props.tile.firewallEnabled}>
            <MetadataBadge
              tone="neutral"
              size="xs"
              shape="rounded"
              title="Proxmox guest interface firewall flag is enabled"
            >
              NIC firewall
            </MetadataBadge>
          </Show>
          <Show when={props.tile.certWarning}>
            {(warning) => (
              <MetadataBadge tone={certWarningTone(warning())} size="xs" shape="rounded">
                {warning()}
              </MetadataBadge>
            )}
          </Show>
        </div>
        {props.children}
      </div>
      <Show when={(props.trafficBarPercent ?? 0) > 0}>
        <div
          class="mt-1.5 h-1.5 w-14 shrink-0 overflow-hidden rounded-xs bg-border/60"
          data-testid="infrastructure-map-traffic-bar"
          aria-hidden="true"
        >
          <div
            class="h-full rounded-xs bg-blue-500/80 dark:bg-blue-400/80"
            style={{ width: `${props.trafficBarPercent}%` }}
          />
        </div>
      </Show>
      <Show when={props.href}>
        <ChevronRightIcon class="mt-0.5 h-3.5 w-3.5 shrink-0 text-muted/70" aria-hidden="true" />
      </Show>
    </>
  );
  return (
    <li>
      <Show
        when={props.href}
        fallback={<div class="flex items-start gap-2 px-3 py-1.5">{rowContent()}</div>}
      >
        {(url) => (
          <a
            href={url()}
            class="flex items-start gap-2 px-3 py-1.5 transition-colors hover:bg-surface-hover focus-visible:outline-solid focus-visible:outline-2 focus-visible:-outline-offset-2 focus-visible:outline-blue-500"
          >
            {rowContent()}
          </a>
        )}
      </Show>
    </li>
  );
};

export function InfrastructureMapDrawer(props: InfrastructureMapDrawerProps) {
  // Match Tailwind's lg breakpoint. Only the narrow overlay must escape the app
  // scroll shell's stacking context; the wide panel belongs in the map layout.
  const dockedMedia =
    typeof window === 'undefined' ? undefined : window.matchMedia?.(MAP_DOCKED_QUERY);
  const [docked, setDocked] = createSignal(dockedMedia?.matches ?? true);
  const updateDocked = () => setDocked(dockedMedia?.matches ?? true);
  dockedMedia?.addEventListener('change', updateDocked);
  onCleanup(() => dockedMedia?.removeEventListener('change', updateDocked));

  const [query, setQuery] = createSignal('');
  const [healthFilter, setHealthFilter] = createSignal<DrawerHealthFilter>('all');
  const [exposedFilter, setExposedFilter] = createSignal<DrawerExposedFilter>('all');
  const [sortMode, setSortMode] = createSignal<DrawerSortMode>('attention');
  // Scope the shared relative-time clock strictly to an open drawer so backup
  // ages tick live without keeping a timer subscribed while closed.
  const readNow = createMemo<() => number | undefined>(() =>
    props.target !== null ? useRelativeTimeNow() : () => undefined,
  );

  createEffect(() => {
    if (props.namesHidden) {
      setQuery('');
    }
  });

  let listRef: HTMLDivElement | undefined;
  createEffect(
    on(
      () => props.target,
      (current) => {
        const panel = props.panel;
        const saved = panel?.view;
        setQuery(props.namesHidden ? '' : (saved?.query ?? ''));
        setExposedFilter(saved?.exposedFilter ?? 'all');
        setSortMode(saved?.sortMode ?? (current?.kind === 'traffic' ? 'traffic' : 'attention'));
        setHealthFilter(
          saved?.healthFilter ??
            (current?.kind === 'group' ? current.initialFilter : undefined) ??
            'all',
        );
        const top = panel?.scrollTop ?? 0;
        if (current) {
          const frame = requestAnimationFrame(() => {
            if (listRef) listRef.scrollTop = top;
          });
          onCleanup(() => cancelAnimationFrame(frame));
        }
        // Capture the outgoing panel before the next target resets its fields.
        // List and detail have independent searches even when the DOM is reused.
        if (panel) {
          onCleanup(() => {
            panel.view = {
              query: query(),
              healthFilter: healthFilter(),
              exposedFilter: exposedFilter(),
              sortMode: sortMode(),
            };
          });
        }
      },
    ),
  );

  const activeHostFrame = createMemo(() => {
    const current = props.target;
    const diagram = props.diagram;
    if (!current || current.kind !== 'group' || !diagram) return null;
    return findDiagramHostFrame(diagram, current.groupKey) ?? null;
  });

  const activeHostPools = createMemo(() => {
    const frame = activeHostFrame();
    if (!frame) return [];
    const seen = new Set<string>();
    const out: Array<{ pool: DiagramTile; shared: boolean }> = [];
    for (const pool of frame.pools) {
      seen.add(pool.id);
      out.push({ pool, shared: false });
    }
    for (const pool of frame.clusterPools ?? []) {
      if (seen.has(pool.id)) continue;
      seen.add(pool.id);
      out.push({ pool, shared: true });
    }
    return out;
  });

  const activeHostConnections = createMemo(() => {
    const host = activeHostFrame()?.host;
    return (
      host?.links?.map(mapConnectionPreview).filter((sentence) => sentence !== host.runsSummary) ??
      []
    );
  });

  const activeHostHref = createMemo(() => {
    const frame = activeHostFrame();
    return frame ? props.hrefForResourceId(frame.host.id) : null;
  });

  const hostNeedsAttention = createMemo(() => {
    const frame = activeHostFrame();
    return frame && isDiagramTileAttention(frame.host.health);
  });
  const activeHostWarnings = createMemo(() => {
    const frame = activeHostFrame();
    if (!frame) return [];
    const reasons: string[] = [];
    const seen = new Set<string>();
    const add = (value: string | undefined) => {
      const text = value?.trim();
      if (!text) return;
      const key = text.toLowerCase();
      if (seen.has(key)) return;
      seen.add(key);
      reasons.push(text);
    };
    for (const reason of frame.host.attentionReasons ?? []) add(reason);
    if (
      frame.host.linkUtilizationPercent !== undefined &&
      frame.host.linkUtilizationPercent >= MAP_LINK_SATURATED_PERCENT
    ) {
      add(`Network link saturated (${Math.round(frame.host.linkUtilizationPercent)}%)`);
    }
    if ((frame.host.unhealthyDiskCount ?? 0) > 0) {
      add(
        frame.host.unhealthyDiskCount === 1
          ? '1 physical disk unhealthy'
          : `${frame.host.unhealthyDiskCount} physical disks unhealthy`,
      );
    }
    for (const pool of frame.pools) {
      const poolLower = pool.name.trim().toLowerCase();
      if (poolLower && reasons.some((existing) => existing.toLowerCase().includes(poolLower))) {
        continue;
      }
      if (pool.rebuildInProgress) add(`${pool.name} rebuilding`);
      else if (pool.zfsState) add(`${pool.name} ${pool.zfsState.toLowerCase()}`);
      else if ((pool.zfsErrorCount ?? 0) > 0) {
        add(
          `${pool.name}: ${pool.zfsErrorCount} storage ${pool.zfsErrorCount === 1 ? 'error' : 'errors'}`,
        );
      } else if (pool.attentionReasons?.length) {
        for (const reason of pool.attentionReasons) add(reason);
      } else if (
        pool.health === 'critical' ||
        pool.health === 'attention' ||
        (pool.usedPercent !== undefined && pool.usedPercent >= 80)
      ) {
        add(
          pool.usedPercent !== undefined && pool.usedPercent >= 80
            ? `${pool.name} at ${Math.round(pool.usedPercent)}%`
            : `${pool.name} needs attention`,
        );
      }
    }
    return reasons;
  });

  // Keep a storage observation or a saturated link out of the alert list.
  // Use the number of distinct messages so two identical alerts cannot
  // accidentally promote an unrelated warning into that list.
  const alertSummary = () => activeHostFrame()?.host.alertSummary;
  const primaryWarnings = createMemo(() =>
    activeHostWarnings().slice(0, alertSummary()?.reasonCount),
  );
  const otherWarnings = createMemo(() => {
    const summary = alertSummary();
    return summary ? activeHostWarnings().slice(summary.reasonCount) : [];
  });
  const warningTitle = () => {
    const host = activeHostFrame()?.host;
    const alerts = alertSummary()?.count;
    const critical = host?.health === 'critical';
    if (alerts) {
      const label = alerts === 1 ? '1 active alert' : `${alerts.toLocaleString()} active alerts`;
      return critical ? `Host critical · ${label}` : label;
    }
    if (critical) return 'Host critical';
    if (host?.hasCollectionError && !host.hasActiveAlert) return 'Collection error';
    return hostNeedsAttention() ? 'Host needs attention' : 'Host details';
  };
  const moreWarningsLabel = () => {
    const count = primaryWarnings().length - 3;
    const summary = alertSummary();
    const noun = !summary ? 'reason' : summary.reasonCount === summary.count ? 'alert' : 'message';
    return `${count.toLocaleString()} more ${noun}${count === 1 ? '' : 's'}`;
  };

  const activeGroup = createMemo(() => {
    const current = props.target;
    const diagram = props.diagram;
    if (!current || current.kind !== 'group' || !diagram) return null;
    return findDiagramGroup(diagram, current.groupKey) ?? null;
  });

  const activeNetwork = createMemo(() => {
    const current = props.target;
    const diagram = props.diagram;
    if (!current || current.kind !== 'network' || !diagram) return null;
    return diagram.networks.find((network) => network.id === current.networkId) ?? null;
  });

  const allEntries = createMemo<DrawerEntry[]>(() => {
    const current = props.target;
    const diagram = props.diagram;
    if (!current || !diagram) return [];
    if (current.kind === 'group') {
      const group = activeGroup();
      if (!group) return [];
      return [...group.allTiles].sort(compareDiagramTilesByAttention).map((tile) => ({ tile }));
    }
    if (current.kind === 'network') {
      return collectNetworkTiles(diagram, current.networkId);
    }
    if (current.kind === 'traffic') {
      return collectActiveTrafficTiles(diagram);
    }
    return [];
  });

  const counts = createMemo(() => {
    const entries = allEntries();
    let attention = 0;
    let stale = 0;
    let ok = 0;
    let off = 0;
    let unknown = 0;
    for (const { tile } of entries) {
      if (isDiagramTileAttention(tile.health)) attention += 1;
      else if (tile.health === 'stale') stale += 1;
      else if (tile.health === 'ok') ok += 1;
      else if (tile.health === 'off') off += 1;
      else if (tile.health === 'unknown') unknown += 1;
    }
    return { all: entries.length, attention, stale, ok, off, unknown };
  });

  const hasTrafficEntries = createMemo(() =>
    allEntries().some((entry) => isDiagramTileActive(entry.tile)),
  );

  const filteredEntries = createMemo(() => {
    const filter = healthFilter();
    const search = query().trim();
    const filtered = allEntries().filter((entry) => {
      if (filter === 'attention' && !isDiagramTileAttention(entry.tile.health)) return false;
      if (filter === 'stale' && entry.tile.health !== 'stale') return false;
      if (filter === 'ok' && entry.tile.health !== 'ok') return false;
      if (filter === 'off' && entry.tile.health !== 'off') return false;
      if (filter === 'unknown' && entry.tile.health !== 'unknown') return false;
      if (!search) return true;
      return matchesDiagramTileQuery(entry.tile, search, entry.groupLabel ?? '');
    });
    if (sortMode() === 'traffic' && hasTrafficEntries()) {
      return [...filtered].sort((a, b) => compareDiagramTilesByTraffic(a.tile, b.tile));
    }
    if (props.target?.kind === 'traffic') {
      return [...filtered].sort((a, b) => compareDiagramTilesByAttention(a.tile, b.tile));
    }
    return filtered;
  });

  const maxEntryTrafficBytes = createMemo(() => {
    const showBars =
      props.target?.kind === 'traffic' || (sortMode() === 'traffic' && hasTrafficEntries());
    if (!showBars) return 0;
    let max = 0;
    for (const entry of filteredEntries()) {
      const bytes = tileActivityBytes(entry.tile);
      if (bytes > max) max = bytes;
    }
    return max;
  });

  const exposedEntries = createMemo<DiagramExposedEntry[]>(() => {
    const current = props.target;
    const diagram = props.diagram;
    if (!current || current.kind !== 'exposed' || !diagram) return [];
    return collectExposedEntries(diagram);
  });

  const exposedCounts = createMemo(() => {
    const entries = exposedEntries();
    let proxied = 0;
    let ports = 0;
    let attention = 0;
    for (const entry of entries) {
      if (entry.hostnames.length > 0) proxied += 1;
      if (entry.ports) ports += 1;
      if (isDiagramTileAttention(entry.tile.health)) attention += 1;
    }
    return { all: entries.length, proxied, ports, attention };
  });

  const filteredExposedEntries = createMemo(() => {
    const filter = exposedFilter();
    const search = query().trim();
    return exposedEntries().filter((entry) => {
      if (filter === 'proxied' && entry.hostnames.length === 0) return false;
      if (filter === 'ports' && !entry.ports) return false;
      if (!search) return true;
      const extra = [
        entry.groupLabel ?? '',
        entry.tile.hostName ?? '',
        ...entry.hostnames,
        entry.ports ?? '',
        entry.proxyName ?? '',
      ]
        .filter(Boolean)
        .join(' ');
      return matchesDiagramTileQuery(entry.tile, search, extra);
    });
  });

  const exposedFilterOptions = createMemo<
    Array<{ value: DrawerExposedFilter; label: string; count: number }>
  >(() => {
    const c = exposedCounts();
    if (c.proxied === 0 || c.ports === 0) return [];
    return [
      { value: 'all', label: 'All', count: c.all },
      { value: 'proxied', label: 'Proxied', count: c.proxied },
      { value: 'ports', label: 'Published ports', count: c.ports },
    ];
  });

  // Alerts, host symptoms and affected workloads count different things.
  // A host's alert count comes from the same matches as its map badge.
  const headerAttentionCount = createMemo(() =>
    props.target?.kind === 'exposed' ? exposedCounts().attention : counts().attention,
  );

  const filteredNetworks = createMemo(() => {
    const diagram = props.diagram;
    if (!diagram) return [];
    const tokens = query().trim().toLowerCase().split(/\s+/).filter(Boolean);
    if (tokens.length === 0) return diagram.networks;
    return diagram.networks.filter((network) => {
      const text = [network.label, network.detail, network.kind]
        .filter(Boolean)
        .join(' ')
        .toLowerCase();
      return tokens.every((token) => text.includes(token));
    });
  });

  const entryRows = createSteadyRows(filteredEntries, (entry) => entry.tile.id);
  const exposedRows = createSteadyRows(filteredExposedEntries, (entry) => entry.tile.id);
  const networkRows = createSteadyRows(filteredNetworks, (network) => network.id);
  const poolRows = createSteadyRows(activeHostPools, ({ pool }) => pool.id);

  const hasRows = () => {
    if (props.target?.kind === 'all-networks') return filteredNetworks().length > 0;
    if (props.target?.kind === 'exposed') return filteredExposedEntries().length > 0;
    return filteredEntries().length > 0;
  };

  const maxNetworkTrafficBytes = createMemo(() => {
    let max = 0;
    for (const network of filteredNetworks()) {
      const bytes = network.netTotalBytes ?? 0;
      if (bytes > max) max = bytes;
    }
    return max;
  });

  const title = createMemo(() => {
    const current = props.target;
    if (!current) return '';
    if (current.kind === 'group') return activeGroup()?.label ?? 'Group';
    if (current.kind === 'network') return activeNetwork()?.label ?? 'Network';
    if (current.kind === 'traffic') return 'Live traffic';
    if (current.kind === 'exposed') return 'Published & routed';
    return 'Networks';
  });

  const subtitle = createMemo(() => {
    const current = props.target;
    if (!current) return '';
    if (current.kind === 'group') {
      const hostFrame = activeHostFrame();
      const total = counts().all;
      const resourceText = `${total.toLocaleString()} ${total === 1 ? 'resource' : 'resources'}`;
      if (hostFrame) {
        if (hostFrame.host.status === 'offline') {
          const lastSeen = hostFrame.host.lastSeenMs;
          return lastSeen
            ? `Last seen ${formatRelativeTime(lastSeen, { compact: true, now: readNow()() })}`
            : 'Last report unknown';
        }
        const hostParts = [
          hostFrame.host.versionLabel || hostFrame.host.typeLabel,
          hostFrame.host.temperatureC !== undefined
            ? formatTemperature(hostFrame.host.temperatureC)
            : '',
          hostFrame.host.cpu !== undefined ? `CPU ${Math.round(hostFrame.host.cpu)}%` : '',
          hostFrame.host.memory !== undefined ? `Mem ${Math.round(hostFrame.host.memory)}%` : '',
          formatDrawerGpu(hostFrame.host),
          hostFrame.host.linkDownCount
            ? hostFrame.host.linkDownCount === 1
              ? '1 network interface down'
              : `${hostFrame.host.linkDownCount} network interfaces down`
            : '',
        ].filter(Boolean);
        return hostParts.join(' · ');
      }
      return resourceText;
    }
    if (current.kind === 'network') {
      const network = activeNetwork();
      return network ? networkSubtitle(network) : '';
    }
    if (current.kind === 'traffic') {
      const total = allEntries().length;
      if (total === 0) return 'No active network or disk activity reported';
      const estateBytes = props.diagram?.estateTrafficBytes;
      const totalRate = estateBytes && estateBytes > 0 ? ` · ${formatSpeed(estateBytes)} net` : '';
      return `${total.toLocaleString()} active ${total === 1 ? 'resource' : 'resources'}${totalRate}`;
    }
    if (current.kind === 'exposed') {
      const c = exposedCounts();
      if (c.all === 0) return 'No proxied hostnames or published ports reported';
      const base = `${c.all.toLocaleString()} ${c.all === 1 ? 'service' : 'services'}`;
      if (c.proxied > 0 && c.ports > 0) {
        return `${base} · ${c.proxied.toLocaleString()} proxied · ${c.ports.toLocaleString()} with published ports`;
      }
      return base;
    }
    const total = props.diagram?.networks.length ?? 0;
    return `${total.toLocaleString()} ${total === 1 ? 'network' : 'networks'} across the estate`;
  });

  const isFilteredToCurrentNetwork = createMemo(() => {
    const current = props.target;
    return current?.kind === 'network' && props.activeNetworkId === current.networkId;
  });

  const filterOptions = createMemo<
    Array<{ value: DrawerHealthFilter; label: string; count: number }>
  >(() => {
    const c = counts();
    const opts: Array<{ value: DrawerHealthFilter; label: string; count: number }> = [
      { value: 'all', label: 'All', count: c.all },
    ];
    if (c.attention > 0) {
      opts.push({ value: 'attention', label: 'Needs attention', count: c.attention });
    }
    if (c.stale > 0) {
      opts.push({ value: 'stale', label: 'Not reporting', count: c.stale });
    }
    if (c.ok > 0) {
      opts.push({ value: 'ok', label: 'Healthy', count: c.ok });
    }
    if (c.off > 0) {
      opts.push({ value: 'off', label: 'Off', count: c.off });
    }
    if (c.unknown > 0) {
      opts.push({ value: 'unknown', label: 'Unknown', count: c.unknown });
    }
    return opts;
  });

  createEffect(() => {
    const current = healthFilter();
    if (current !== 'all' && !filterOptions().some((option) => option.value === current)) {
      setHealthFilter('all');
    }
  });

  createEffect(() => {
    const current = exposedFilter();
    const options = exposedFilterOptions();
    if (
      current !== 'all' &&
      (options.length === 0 || !options.some((option) => option.value === current))
    ) {
      setExposedFilter('all');
    }
  });

  let panelRef: HTMLElement | undefined;
  let searchInputRef: HTMLInputElement | undefined;

  createEffect(
    on([() => props.target, docked], ([target, isDocked]) => {
      if (target === null) return;
      queueMicrotask(() => {
        if (panelRef?.isConnected && !panelRef.contains(document.activeElement)) {
          panelRef.focus({ preventScroll: true });
        }
      });
      if (!isDocked) return;
      const handleKeyDown = (event: KeyboardEvent) => {
        if (event.key !== 'Escape' || event.defaultPrevented) return;
        event.preventDefault();
        props.onClose();
      };
      document.addEventListener('keydown', handleKeyDown);
      onCleanup(() => {
        document.removeEventListener('keydown', handleKeyDown);
      });
    }),
  );

  // Alerts, storage and rows share one scroll position. The title and
  // close button stay outside it, even with every warning expanded.
  const HostDetails = () => (
    <>
      <Show when={activeHostFrame() && (activeHostWarnings().length > 0 || hostNeedsAttention())}>
        <div
          data-testid="infrastructure-map-drawer-host-warnings"
          class={`border-b border-border px-3 py-2 text-xs ${
            activeHostFrame()?.host.health === 'critical'
              ? 'bg-red-500/10 text-red-700 dark:text-red-300'
              : hostNeedsAttention()
                ? 'bg-amber-500/10 text-amber-800 dark:text-amber-300'
                : 'bg-surface-alt text-base-content'
          }`}
        >
          <div class="flex items-center justify-between gap-2">
            <div class="flex items-center gap-1.5 font-semibold">
              <Show when={hostNeedsAttention()}>
                <TriangleAlertIcon class="h-3.5 w-3.5 shrink-0" aria-hidden="true" />
              </Show>
              <span>{warningTitle()}</span>
            </div>
            <Show
              when={
                activeHostFrame()?.host.hasActiveAlert && !props.namesHidden && !props.kioskMode
              }
            >
              <a
                href="/alerts"
                class="shrink-0 text-[11px] font-medium underline underline-offset-2 hover:opacity-80"
              >
                View alerts
              </a>
            </Show>
          </div>
          <Show
            when={activeHostWarnings().length > 0}
            fallback={
              <p class="mt-1 text-[11px] opacity-90">
                This host is currently reporting a warning or degraded status.
              </p>
            }
          >
            <div class="mt-1 text-[11px] [overflow-wrap:anywhere]">
              <ul class="list-disc space-y-0.5 pl-4">
                <For each={primaryWarnings().slice(0, 3)}>{(reason) => <li>{reason}</li>}</For>
              </ul>
              <Show when={primaryWarnings().length > 3}>
                <MoreHostWarnings
                  label={moreWarningsLabel()}
                  reasons={primaryWarnings().slice(3)}
                />
              </Show>
              <Show when={otherWarnings().length > 0}>
                <MoreHostWarnings
                  label={`${otherWarnings().length.toLocaleString()} other ${otherWarnings().length === 1 ? 'warning' : 'warnings'}`}
                  reasons={otherWarnings()}
                />
              </Show>
            </div>
          </Show>
        </div>
      </Show>

      <Show when={activeHostConnections().length > 0}>
        <div
          data-testid="infrastructure-map-drawer-host-connections"
          class="border-b border-border bg-surface-alt/40 px-3 py-2"
        >
          <div class="mb-1 text-[10px] font-semibold uppercase tracking-wide text-muted">
            Connections
          </div>
          <ul class="max-h-40 space-y-1 overflow-y-auto text-xs text-base-content">
            <For each={activeHostConnections()}>
              {(sentence) => <li class="break-words">{sentence}</li>}
            </For>
          </ul>
        </div>
      </Show>

      <Show when={activeHostPools().length > 0}>
        <div
          data-testid="infrastructure-map-drawer-host-pools"
          class="border-b border-border bg-surface-alt/40 px-3 py-2"
        >
          <div class="mb-1 text-[10px] font-semibold uppercase tracking-wide text-muted">
            Storage pools
          </div>
          <ul class="space-y-1">
            <For each={poolRows.ids()}>
              {(id) => {
                const row = poolRows.entry(id);
                const pool = () => row().pool;
                const poolHref = () => props.hrefForResourceId(pool().id);
                const pct = () =>
                  pool().usedPercent !== undefined ? Math.round(pool().usedPercent!) : undefined;
                const pctTone = () =>
                  pct() !== undefined && pct()! >= 90
                    ? 'danger'
                    : pct() !== undefined && pct()! >= 75
                      ? 'warning'
                      : 'neutral';
                const inner = () => (
                  <div class="flex min-w-0 flex-1 items-center justify-between gap-2">
                    <div class="flex min-w-0 items-center gap-1.5">
                      <StatusDot variant={healthVariant(pool().health)} size="sm" />
                      <span class="truncate text-xs font-medium text-base-content">
                        {pool().name}
                      </span>
                      <Show when={row().shared}>
                        <MetadataBadge tone="neutral" size="xs" shape="rounded">
                          Shared
                        </MetadataBadge>
                      </Show>
                      <Show when={pool().sizeLabel}>
                        {(size) => <span class="text-[11px] text-muted">{size()}</span>}
                      </Show>
                    </div>
                    <div class="flex shrink-0 items-center gap-1">
                      <Show when={pool().hasCollectionError}>
                        <MetadataBadge tone="warning" size="xs" shape="rounded">
                          Collection error
                        </MetadataBadge>
                      </Show>
                      <Show when={pool().rebuildInProgress}>
                        <MetadataBadge tone="warning" size="xs" shape="rounded">
                          Rebuilding
                        </MetadataBadge>
                      </Show>
                      <Show when={!pool().rebuildInProgress ? pool().zfsState : undefined}>
                        {(state) => (
                          <MetadataBadge tone={zfsStateTone(state())} size="xs" shape="rounded">
                            {state()}
                          </MetadataBadge>
                        )}
                      </Show>
                      <Show when={pct() !== undefined}>
                        <MetadataBadge tone={pctTone()} size="xs" shape="rounded">
                          {pct()}%
                        </MetadataBadge>
                      </Show>
                    </div>
                  </div>
                );
                return (
                  <li>
                    <Show
                      when={poolHref()}
                      fallback={
                        <div class="flex items-center rounded-xs px-1.5 py-1">{inner()}</div>
                      }
                    >
                      {(href) => (
                        <a
                          href={href()}
                          class="flex items-center rounded-xs px-1.5 py-1 transition-colors hover:bg-surface-hover"
                        >
                          {inner()}
                        </a>
                      )}
                    </Show>
                  </li>
                );
              }}
            </For>
          </ul>
        </div>
      </Show>
    </>
  );

  const ListControls = () => (
    <Show when={!activeHostFrame() || allEntries().length > 0}>
      <div ref={keepFiltersVisible} class="top-0 z-10 bg-surface">
        <div class="flex flex-col gap-1.5 border-b border-border bg-surface px-3 py-2">
          <Show when={activeHostFrame()}>
            {(frame) => <span class="text-xs font-semibold">{hostWorkloadLabel(frame())}</span>}
          </Show>
          <div class="relative">
            <SearchIcon
              class="pointer-events-none absolute top-1/2 left-2 h-3.5 w-3.5 -translate-y-1/2 text-muted"
              aria-hidden="true"
            />
            <input
              ref={searchInputRef}
              type="text"
              inputMode="search"
              value={query()}
              onInput={(event) => setQuery(event.currentTarget.value)}
              on:keydown={(event) => {
                if (event.key === 'Escape' && query().length > 0) {
                  event.preventDefault();
                  event.stopPropagation();
                  setQuery('');
                }
              }}
              placeholder={
                props.target?.kind === 'all-networks'
                  ? 'Search networks, VLANs, subnets...'
                  : props.target?.kind === 'exposed'
                    ? 'Search hostnames, ports, services...'
                    : activeHostFrame()
                      ? 'Search workloads...'
                      : 'Search resources by name, type, host, IP...'
              }
              aria-label={
                props.target?.kind === 'all-networks'
                  ? 'Search networks'
                  : props.target?.kind === 'exposed'
                    ? 'Search published and routed services'
                    : 'Search resources in drawer'
              }
              data-testid="infrastructure-map-drawer-search"
              class="h-8 w-full rounded-sm border border-border bg-surface pr-8 pl-7 text-xs text-base-content placeholder:text-muted focus:border-blue-500 focus:ring-1 focus:ring-blue-500/40 focus:outline-none sm:h-7"
            />
            <Show when={query().length > 0}>
              <button
                type="button"
                class="absolute top-1/2 right-1 inline-flex h-7 w-7 -translate-y-1/2 items-center justify-center rounded-sm text-muted hover:bg-surface-hover hover:text-base-content focus-visible:outline-solid focus-visible:outline-2 focus-visible:outline-blue-500 sm:h-6 sm:w-6"
                aria-label="Clear drawer search"
                onClick={() => {
                  setQuery('');
                  searchInputRef?.focus();
                }}
              >
                <XIcon class="h-3 w-3" aria-hidden="true" />
              </button>
            </Show>
          </div>

          <Show when={props.target?.kind === 'exposed' && exposedFilterOptions().length > 1}>
            <div
              class="flex flex-wrap items-center gap-1"
              role="group"
              aria-label="Exposure filter"
              data-testid="infrastructure-map-exposed-filter"
            >
              <For each={exposedFilterOptions()}>
                {(option) => (
                  <button
                    type="button"
                    aria-pressed={exposedFilter() === option.value}
                    class={`inline-flex min-h-8 items-center gap-1 rounded-sm border px-2 py-0.5 text-[11px] font-medium transition-colors focus-visible:outline-solid focus-visible:outline-2 focus-visible:outline-offset-1 focus-visible:outline-blue-500 sm:min-h-6 ${
                      exposedFilter() === option.value
                        ? 'border-blue-500/60 bg-blue-500/12 text-blue-700 dark:border-blue-400/60 dark:text-blue-300'
                        : 'border-border bg-surface-alt/50 text-muted hover:bg-surface-hover hover:text-base-content'
                    }`}
                    onClick={() => setExposedFilter(option.value)}
                  >
                    <span>{option.label}</span>
                    <span class="tabular-nums">{option.count.toLocaleString()}</span>
                  </button>
                )}
              </For>
            </div>
          </Show>

          <Show
            when={
              props.target?.kind !== 'all-networks' &&
              props.target?.kind !== 'exposed' &&
              (filterOptions().length > 1 || hasTrafficEntries())
            }
          >
            <div class="flex flex-wrap items-center justify-between gap-1.5">
              <Show when={filterOptions().length > 1}>
                <div
                  class="flex flex-wrap items-center gap-1"
                  role="group"
                  aria-label="Status filter"
                >
                  <For each={filterOptions()}>
                    {(option) => (
                      <button
                        type="button"
                        aria-pressed={healthFilter() === option.value}
                        class={`inline-flex min-h-8 items-center gap-1 rounded-sm border px-2 py-0.5 text-[11px] font-medium transition-colors focus-visible:outline-solid focus-visible:outline-2 focus-visible:outline-offset-1 focus-visible:outline-blue-500 sm:min-h-6 ${
                          healthFilter() === option.value
                            ? 'border-blue-500/60 bg-blue-500/12 text-blue-700 dark:border-blue-400/60 dark:text-blue-300'
                            : 'border-border bg-surface-alt/50 text-muted hover:bg-surface-hover hover:text-base-content'
                        }`}
                        onClick={() => setHealthFilter(option.value)}
                      >
                        <span>{option.label}</span>
                        <span class="tabular-nums">{option.count.toLocaleString()}</span>
                      </button>
                    )}
                  </For>
                </div>
              </Show>
              <Show when={hasTrafficEntries()}>
                <div
                  class="ml-auto inline-flex items-center rounded-sm border border-border bg-surface-alt/50 p-0.5 text-[11px]"
                  role="group"
                  aria-label="Sort resources"
                  data-testid="infrastructure-map-drawer-sort"
                >
                  <button
                    type="button"
                    aria-pressed={sortMode() === 'attention'}
                    class={`min-h-8 rounded-xs px-2 py-0.5 font-medium transition-colors focus-visible:outline-solid focus-visible:outline-2 focus-visible:outline-blue-500 sm:min-h-6 ${
                      sortMode() === 'attention'
                        ? 'bg-surface text-base-content shadow-xs'
                        : 'text-muted hover:text-base-content'
                    }`}
                    onClick={() => setSortMode('attention')}
                  >
                    Attention
                  </button>
                  <button
                    type="button"
                    aria-pressed={sortMode() === 'traffic'}
                    class={`min-h-8 rounded-xs px-2 py-0.5 font-medium transition-colors focus-visible:outline-solid focus-visible:outline-2 focus-visible:outline-blue-500 sm:min-h-6 ${
                      sortMode() === 'traffic'
                        ? 'bg-surface text-base-content shadow-xs'
                        : 'text-muted hover:text-base-content'
                    }`}
                    onClick={() => setSortMode('traffic')}
                  >
                    Traffic
                  </button>
                </div>
              </Show>
            </div>
          </Show>
        </div>
        <Show when={hasRows()}>
          <div class="flex items-center justify-between border-b border-border bg-surface-alt px-3 py-1 text-[10px] font-semibold uppercase tracking-wide text-muted">
            <Switch
              fallback={
                <>
                  <span>Resource</span>
                  <Show when={maxEntryTrafficBytes() > 0}>
                    <span class="pr-4">Activity</span>
                  </Show>
                </>
              }
            >
              <Match when={props.target?.kind === 'exposed'}>
                <span>Service & endpoints</span>
              </Match>
              <Match when={props.target?.kind === 'all-networks'}>
                <span>Network</span>
                <span class="pr-[76px]">Traffic</span>
              </Match>
            </Switch>
          </div>
        </Show>
      </div>
    </Show>
  );

  const Inspector = (inspector: { setPanelRef?: (panel: HTMLElement) => void }) => {
    return (
      <section
        ref={(element) => {
          panelRef = element;
          inspector.setPanelRef?.(element);
        }}
        tabIndex={-1}
        role={inspector.setPanelRef ? 'dialog' : 'complementary'}
        aria-modal={inspector.setPanelRef ? 'true' : undefined}
        aria-labelledby="infrastructure-map-drawer-title"
        data-testid="infrastructure-map-drawer"
        style={{
          'max-height': docked() && props.dockedHeight ? `${props.dockedHeight}px` : undefined,
        }}
        class="fixed inset-y-0 right-0 flex w-full max-w-md flex-col overflow-hidden border-l border-border bg-surface text-base-content shadow-lg outline-hidden lg:sticky lg:top-3 lg:inset-auto lg:h-auto lg:w-[430px] lg:max-w-none lg:shrink-0 lg:rounded-md lg:border lg:shadow-xs xl:w-[460px]"
      >
        <header class="flex shrink-0 items-start justify-between gap-2 border-b border-border bg-surface-alt/70 px-3 py-2">
          <div class="min-w-0 flex-1">
            <Show
              when={props.target?.kind === 'network' && (props.diagram?.networks.length ?? 0) > 1}
            >
              <button
                type="button"
                class="-ml-1 mb-0.5 inline-flex min-h-8 items-center gap-1 rounded-xs px-1 text-[11px] font-medium text-muted hover:text-base-content focus-visible:outline-solid focus-visible:outline-2 focus-visible:outline-blue-500 sm:ml-0 sm:min-h-6 sm:px-0"
                onClick={() => props.onSelectTarget({ kind: 'all-networks' })}
              >
                <ArrowLeftIcon class="h-3 w-3" aria-hidden="true" />
                All networks
              </button>
            </Show>
            <div class="flex flex-wrap items-center gap-1.5">
              <h2
                id="infrastructure-map-drawer-title"
                class="m-0 truncate text-[13px] font-semibold text-base-content"
              >
                {title()}
              </h2>
              <Show when={activeHostFrame()?.host.platformBadge}>
                {(badge) => (
                  <MetadataBadge tone="neutral" size="xs" shape="rounded">
                    {badge()}
                  </MetadataBadge>
                )}
              </Show>
              <Show
                when={
                  !activeHostFrame() &&
                  props.target?.kind !== 'all-networks' &&
                  headerAttentionCount() > 0
                }
              >
                <MetadataBadge tone="warning" size="xs" shape="rounded">
                  {headerAttentionCount().toLocaleString()}{' '}
                  {headerAttentionCount() === 1 ? 'needs' : 'need'} attention
                </MetadataBadge>
              </Show>
              <Show
                when={props.target?.kind === 'network' && (activeNetwork()?.linkDownCount ?? 0) > 0}
              >
                <MetadataBadge tone="warning" size="xs" shape="rounded">
                  {activeNetwork()!.linkDownCount === 1
                    ? 'Link down'
                    : `Link down (${activeNetwork()!.linkDownCount})`}
                </MetadataBadge>
              </Show>
            </div>
            <p class="mt-0.5 text-[11px] tabular-nums text-muted">{subtitle()}</p>
          </div>
          <div class="flex shrink-0 items-center gap-1.5">
            <Show when={activeHostHref()}>
              {(href) => (
                <a
                  href={href()}
                  class="inline-flex h-6 items-center gap-1 rounded-sm border border-border bg-surface px-2 text-[11px] font-medium text-base-content transition-colors hover:bg-surface-hover focus-visible:outline-solid focus-visible:outline-2 focus-visible:outline-blue-500"
                >
                  Open
                  <ExternalLinkIcon class="h-3 w-3 text-muted" aria-hidden="true" />
                </a>
              )}
            </Show>
            <Show when={props.target?.kind === 'network' && activeNetwork()}>
              {(network) => (
                <Button
                  variant={isFilteredToCurrentNetwork() ? 'primaryFlat' : 'secondary'}
                  size="xs"
                  onClick={() => {
                    props.onFilterByNetwork(isFilteredToCurrentNetwork() ? null : network().id);
                    props.onClose();
                  }}
                >
                  {isFilteredToCurrentNetwork() ? 'Show all' : 'Filter map'}
                </Button>
              )}
            </Show>
            <Show
              when={
                props.target?.kind === 'traffic' &&
                props.onFilterByActiveTraffic &&
                (allEntries().length > 0 || props.activeTrafficOnly)
              }
            >
              <Button
                variant={props.activeTrafficOnly ? 'primaryFlat' : 'secondary'}
                size="xs"
                onClick={() => {
                  props.onFilterByActiveTraffic?.(!props.activeTrafficOnly);
                  props.onClose();
                }}
              >
                {props.activeTrafficOnly ? 'Show all' : 'Filter map'}
              </Button>
            </Show>
            <button
              type="button"
              class="inline-flex h-9 w-9 items-center justify-center rounded-sm text-muted transition-colors hover:bg-surface-hover hover:text-base-content focus-visible:outline-solid focus-visible:outline-2 focus-visible:outline-blue-500 sm:h-6 sm:w-6"
              aria-label="Close drawer"
              onClick={() => props.onClose()}
            >
              <XIcon class="h-3.5 w-3.5" aria-hidden="true" />
            </button>
          </div>
        </header>

        <div
          ref={listRef}
          class="min-h-0 flex-1 overflow-y-auto"
          onScroll={(event) => {
            // The portal is already detached by the time its effects clean up.
            const panel = props.panel;
            if (panel) panel.scrollTop = event.currentTarget.scrollTop;
          }}
        >
          <HostDetails />
          <ListControls />
          <Switch
            fallback={
              <Show
                when={filteredEntries().length > 0}
                fallback={
                  <div class="flex flex-col items-center justify-center gap-2 px-4 py-10 text-center">
                    <p class="text-xs text-muted">
                      {props.target?.kind === 'group' && !activeGroup()
                        ? 'This group is no longer visible in the current view.'
                        : props.target?.kind === 'network' && !activeNetwork()
                          ? 'This network is no longer visible in the current view.'
                          : activeHostFrame() &&
                              allEntries().length === 0 &&
                              query().length === 0 &&
                              healthFilter() === 'all'
                            ? activeHostFrame()?.unfilteredWorkloadCount
                              ? 'No workloads match the map filters on this host.'
                              : activeHostPools().length > 0
                                ? 'No workloads reported on this host. Storage pools are listed above.'
                                : 'No workloads reported on this host.'
                            : 'No matching resources in this view.'}
                    </p>
                    <Show
                      when={
                        (props.target?.kind === 'group' && !activeGroup()) ||
                        (props.target?.kind === 'network' && !activeNetwork())
                      }
                    >
                      <Button variant="secondary" size="xs" onClick={() => props.onClose()}>
                        Close drawer
                      </Button>
                    </Show>
                    <Show when={query().length > 0 || healthFilter() !== 'all'}>
                      <Button
                        variant="secondary"
                        size="xs"
                        onClick={() => {
                          setQuery('');
                          setHealthFilter('all');
                        }}
                      >
                        Reset drawer filters
                      </Button>
                    </Show>
                  </div>
                }
              >
                <ul class="divide-y divide-border/60" data-testid="infrastructure-map-drawer-list">
                  <For each={entryRows.ids()}>
                    {(id) => {
                      const entry = entryRows.entry(id);
                      const href = () => props.hrefForResourceId(entry().tile.id);
                      const metrics = () => tileMetrics(entry().tile, readNow()());
                      const trafficBarPercent = () => {
                        const maxBytes = maxEntryTrafficBytes();
                        const bytes = tileActivityBytes(entry().tile);
                        if (maxBytes <= 0 || bytes <= 0) return 0;
                        return Math.min(100, Math.max(4, Math.round((bytes / maxBytes) * 100)));
                      };
                      return (
                        <MapDrawerTileListItem
                          tile={entry().tile}
                          href={href()}
                          extendedBadges
                          trafficBarPercent={trafficBarPercent()}
                        >
                          <p class="truncate text-[11px] leading-snug text-muted">
                            {tileSubtitle(entry(), activeHostFrame()?.host.name)}
                          </p>
                          <Show when={entry().tile.attentionReasons?.[0]}>
                            {(reason) => (
                              <p
                                class={`truncate text-[11px] leading-snug font-medium ${
                                  entry().tile.health === 'critical'
                                    ? 'text-red-700 dark:text-red-400'
                                    : 'text-amber-800 dark:text-amber-300'
                                }`}
                              >
                                {reason()}
                              </p>
                            )}
                          </Show>
                          <Show when={metrics()}>
                            <p class="truncate text-[11px] leading-snug tabular-nums text-muted">
                              {metrics()}
                            </p>
                          </Show>
                        </MapDrawerTileListItem>
                      );
                    }}
                  </For>
                </ul>
              </Show>
            }
          >
            <Match when={props.target?.kind === 'exposed'}>
              <Show
                when={filteredExposedEntries().length > 0}
                fallback={
                  <div class="flex flex-col items-center justify-center gap-2 px-4 py-10 text-center">
                    <p class="text-xs text-muted">No matching published or routed services.</p>
                    <Show when={query().length > 0 || exposedFilter() !== 'all'}>
                      <Button
                        variant="secondary"
                        size="xs"
                        onClick={() => {
                          setQuery('');
                          setExposedFilter('all');
                        }}
                      >
                        Reset drawer filters
                      </Button>
                    </Show>
                  </div>
                }
              >
                <ul class="divide-y divide-border/60" data-testid="infrastructure-map-exposed-list">
                  <For each={exposedRows.ids()}>
                    {(id) => {
                      const entry = exposedRows.entry(id);
                      const href = () => props.hrefForResourceId(entry().tile.id);
                      const meta = () => exposedEntrySubtitle(entry());
                      return (
                        <MapDrawerTileListItem tile={entry().tile} href={href()}>
                          <Show when={meta()}>
                            <p class="truncate text-[11px] leading-snug text-muted">{meta()}</p>
                          </Show>
                          <div class="mt-1 flex flex-wrap items-center gap-1">
                            <For each={entry().hostnames}>
                              {(hostname) => (
                                <MetadataBadge
                                  tone="indigo"
                                  appearance="outline"
                                  size="xs"
                                  shape="rounded"
                                  wrap
                                >
                                  <GlobeIcon class="h-3 w-3 shrink-0" aria-hidden="true" />
                                  <span>{hostname}</span>
                                </MetadataBadge>
                              )}
                            </For>
                            <Show when={entry().proxyName}>
                              {(proxy) => <span class="text-[11px] text-muted">via {proxy()}</span>}
                            </Show>
                            <Show when={entry().ports}>
                              {(ports) => (
                                <MetadataBadge
                                  tone="neutral"
                                  appearance="outline"
                                  size="xs"
                                  shape="rounded"
                                  class="font-mono"
                                >
                                  {ports()}
                                </MetadataBadge>
                              )}
                            </Show>
                          </div>
                        </MapDrawerTileListItem>
                      );
                    }}
                  </For>
                </ul>
              </Show>
            </Match>
            <Match when={props.target?.kind === 'all-networks'}>
              <Show
                when={filteredNetworks().length > 0}
                fallback={
                  <div class="flex flex-col items-center justify-center gap-2 px-4 py-10 text-center">
                    <p class="text-xs text-muted">
                      {query().trim().length > 0
                        ? 'No networks match your search.'
                        : 'No networks reported in this view.'}
                    </p>
                    <Show when={query().trim().length > 0}>
                      <Button variant="secondary" size="xs" onClick={() => setQuery('')}>
                        Clear search
                      </Button>
                    </Show>
                  </div>
                }
              >
                <ul class="divide-y divide-border/60" data-testid="infrastructure-map-network-list">
                  <For each={networkRows.ids()}>
                    {(id) => {
                      const network = networkRows.entry(id);
                      const isActive = () => props.activeNetworkId === network().id;
                      const trafficBarPercent = () => {
                        const maxBytes = maxNetworkTrafficBytes();
                        const bytes = network().netTotalBytes ?? 0;
                        if (maxBytes <= 0 || bytes <= 0) return 0;
                        return Math.min(100, Math.max(4, Math.round((bytes / maxBytes) * 100)));
                      };
                      return (
                        <li class="flex items-center gap-1.5 px-1.5 py-0.5 transition-colors hover:bg-surface-hover/50">
                          <button
                            type="button"
                            class="flex min-h-9 min-w-0 flex-1 items-center gap-2 rounded-xs px-1.5 py-1 text-left transition-colors hover:bg-surface-hover focus-visible:outline-solid focus-visible:outline-2 focus-visible:outline-blue-500 sm:min-h-6"
                            onClick={() =>
                              props.onSelectTarget({ kind: 'network', networkId: network().id })
                            }
                          >
                            <NetworkIcon
                              class="h-3.5 w-3.5 shrink-0 text-muted"
                              aria-hidden="true"
                            />
                            <div class="min-w-0 flex-1">
                              <div class="flex flex-wrap items-center gap-1.5">
                                <span class="truncate text-xs font-medium text-base-content">
                                  {network().label}
                                </span>
                                <Show when={(network().linkDownCount ?? 0) > 0}>
                                  <MetadataBadge tone="warning" size="xs" shape="rounded">
                                    {network().linkDownCount === 1
                                      ? 'Link down'
                                      : `Link down (${network().linkDownCount})`}
                                  </MetadataBadge>
                                </Show>
                              </div>
                              <div class="truncate text-[11px] leading-snug tabular-nums text-muted">
                                {networkSubtitle(network())}
                              </div>
                            </div>
                            <Show when={trafficBarPercent() > 0}>
                              <div
                                class="h-1.5 w-14 shrink-0 overflow-hidden rounded-xs bg-border/60"
                                data-testid="infrastructure-map-network-traffic-bar"
                                aria-hidden="true"
                              >
                                <div
                                  class="h-full rounded-xs bg-teal-500/80 dark:bg-teal-400/80"
                                  style={{ width: `${trafficBarPercent()}%` }}
                                />
                              </div>
                            </Show>
                            <ChevronRightIcon
                              class="h-3.5 w-3.5 shrink-0 text-muted/70"
                              aria-hidden="true"
                            />
                          </button>
                          <Button
                            variant={isActive() ? 'primaryFlat' : 'secondary'}
                            size="xs"
                            class="min-h-8 shrink-0 px-2 py-0.5 text-[11px] sm:min-h-6"
                            aria-label={
                              isActive()
                                ? `Clear ${network().label} network filter`
                                : `Filter map by ${network().label}`
                            }
                            aria-pressed={isActive()}
                            onClick={(event) => {
                              event.stopPropagation();
                              props.onFilterByNetwork(isActive() ? null : network().id);
                              props.onClose();
                            }}
                          >
                            {isActive() ? 'Active' : 'Filter'}
                          </Button>
                        </li>
                      );
                    }}
                  </For>
                </ul>
              </Show>
            </Match>
          </Switch>
        </div>
      </section>
    );
  };

  const Overlay = () => {
    const dialog = useDialogState({ isOpen: true, onClose: () => props.onClose() });
    return (
      <Portal>
        <div ref={dialog.setLayerRef} class="fixed inset-0 z-1000" data-dialog-layer>
          <div
            class="absolute inset-0 cursor-pointer bg-black/40"
            aria-hidden="true"
            data-dialog-backdrop
            on:click={dialog.handleBackdropClick}
          />
          <Inspector setPanelRef={dialog.setPanelRef} />
        </div>
      </Portal>
    );
  };

  return (
    <Show when={props.target !== null}>
      <Show when={docked()} fallback={<Overlay />}>
        <Inspector />
      </Show>
    </Show>
  );
}
