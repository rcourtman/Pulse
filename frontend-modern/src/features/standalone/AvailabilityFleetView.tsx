import { useRelativeTimeNow } from '@/utils/relativeTimeClock';
import {
  createComputed,
  For,
  Show,
  createEffect,
  Suspense,
  createMemo,
  createSignal,
  onCleanup,
  type Component,
  type JSX,
} from 'solid-js';
import { createStore, reconcile } from 'solid-js/store';
import RefreshCwIcon from 'lucide-solid/icons/refresh-cw';
import { LazyResourceDetailDrawer } from '@/components/Infrastructure/LazyResourceDetailDrawer';
import { Button } from '@/components/shared/Button';
import { FilterSegmentedControl } from '@/components/shared/FilterToolbar';
import { MetadataBadge } from '@/components/shared/MetadataBadge';
import { StatusDot } from '@/components/shared/StatusDot';
import type {
  AvailabilityHistoryBucket,
  AvailabilityHistoryRange,
  AvailabilityHistoryTarget,
} from '@/api/availabilityHistory';
import { getAvailabilityConfigChanges } from '@/api/availabilityHistory';
import {
  AVAILABILITY_HISTORY_RANGE_OPTIONS,
  AVAILABILITY_STATE_PRESENTATION,
  classifyAvailabilityBucket,
  formatAvailabilityObservedDuration,
  formatAvailabilityPercent,
  getAvailabilityHistoryRangeMeta,
  getAvailabilityUptimeCell,
  getAvailabilityUptimeVerdict,
  type AvailabilityHistoryBucketState as AvailabilityFleetHistoryState,
  type AvailabilityHistoryRangeMeta,
} from '@/utils/availabilityHistoryPresentation';
export {
  AVAILABILITY_HISTORY_RANGE_OPTIONS,
  getAvailabilityHistoryRangeMeta,
  getAvailabilityUptimeCell,
  type AvailabilityHistoryRangeMeta,
};
import type { Resource } from '@/types/resource';
import { formatRelativeTime } from '@/utils/format';
import {
  getAvailabilityProbeEndpointLabel,
  getAvailabilityProbePresentation,
} from '@/utils/availabilityProbePresentation';
import { type ProbeAgentOption } from '@/utils/availabilityProbeAgents';
import {
  availabilityFor,
  formatAvailabilityAttentionCueLabel,
  getAvailabilityCheckAttentionCue,
  getAvailabilityCheckResultToneClassName,
  getAvailabilityCheckStatusIndicator,
  getAvailabilityProbeSourceLabel,
  type AvailabilityCheckGroup,
} from './availabilityViewPresentation';
import { AvailabilityCheckStaleNotice } from './AvailabilityCheckStaleNotice';
import { AvailabilityGroupHeading } from './AvailabilityGroupHeading';

const AVAILABILITY_FLEET_DETAIL_ID = 'availability-fleet-detail';
const FLEET_TILE = '[data-availability-fleet-tile]';
const FLEET_TILES = '[data-availability-fleet-tiles]';

function recoverWithdrawnTileFocus(
  tile: HTMLButtonElement,
  detail: HTMLDivElement | undefined,
  getFallback: () => HTMLElement | undefined,
) {
  const doc = tile.ownerDocument;
  const focused = doc.activeElement;
  // Spans every group, so focus can move on when a group's last tile goes.
  const grid = tile.closest(FLEET_TILES);
  if (!grid || !focused || (!tile.contains(focused) && !detail?.contains(focused))) return;

  const tiles = Array.from(grid.querySelectorAll<HTMLButtonElement>(FLEET_TILE));
  const index = tiles.indexOf(tile);
  const nearestTile = () => {
    if (!grid.isConnected) return undefined;
    // Use the order the operator was navigating, not the new sort order.
    for (let offset = 1; offset < tiles.length; offset++) {
      const next = tiles[index + offset];
      if (next && grid.contains(next)) return next;
      const previous = tiles[index - offset];
      if (previous && grid.contains(previous)) return previous;
    }
    return grid.querySelector<HTMLButtonElement>(FLEET_TILE) ?? undefined;
  };
  let focusMoved = false;
  const noteFocus = () => (focusMoved = true);
  doc.addEventListener('focusin', noteFocus, true);
  queueMicrotask(() => {
    doc.removeEventListener('focusin', noteFocus, true);
    // Wait for both the old tile and any replacement empty state to settle.
    // An intervening focus choice still wins if it was subsequently blurred.
    if (focusMoved || focused.isConnected || doc.activeElement !== doc.body) return;
    const target = nearestTile() ?? getFallback();
    if (target?.isConnected) target.focus();
  });
}

const statePresentation = AVAILABILITY_STATE_PRESENTATION;
const historyState = classifyAvailabilityBucket;

const availabilityText = (
  history: AvailabilityHistoryTarget | undefined,
  range: AvailabilityHistoryRange = '24h',
): string => {
  if (!history?.summary) return 'History unavailable';
  const verdict = getAvailabilityUptimeVerdict(history.summary);
  if (verdict.kind === 'thin') {
    return `Insufficient coverage · ${formatAvailabilityObservedDuration(verdict.observedMinutes, range)} observed`;
  }
  if (verdict.kind === 'inconclusive') return 'Mostly inconclusive results';
  return `${formatAvailabilityPercent(verdict.percent)} available · ${formatAvailabilityPercent(history.summary.coveragePercent)} observed`;
};

const latencyPaths = (
  buckets: readonly AvailabilityHistoryBucket[],
): { path: string; label: string }[] => {
  const values = buckets
    .map((bucket) => bucket.latencyMillis?.average)
    .filter((value): value is number => typeof value === 'number' && Number.isFinite(value));
  if (values.length === 0) return [];
  const min = Math.min(...values);
  const max = Math.max(...values);
  const spread = Math.max(1, max - min);
  const denominator = Math.max(1, buckets.length - 1);
  const paths: { path: string; label: string }[] = [];
  let points: string[] = [];
  const flush = () => {
    if (points.length > 0) {
      paths.push({ path: points.join(' '), label: `${min}–${max} ms reachable latency` });
      points = [];
    }
  };
  buckets.forEach((bucket, index) => {
    const latency = bucket.latencyMillis?.average;
    if (typeof latency !== 'number' || !Number.isFinite(latency)) {
      flush();
      return;
    }
    const x = (index / denominator) * 100;
    const y = 22 - ((latency - min) / spread) * 18;
    points.push(`${x.toFixed(2)},${y.toFixed(2)}`);
  });
  flush();
  return paths;
};

const AvailabilityStateStrip: Component<{
  buckets: readonly AvailabilityHistoryBucket[];
  evidenceLabel: string;
}> = (props) => {
  const states = createMemo(() => props.buckets.map(historyState));
  const description = createMemo(() => {
    const counts = new Map<AvailabilityFleetHistoryState, number>();
    for (const state of states()) counts.set(state, (counts.get(state) ?? 0) + 1);
    return (Object.keys(statePresentation) as AvailabilityFleetHistoryState[])
      .filter((state) => (counts.get(state) ?? 0) > 0)
      .map((state) => `${counts.get(state)} ${statePresentation[state].label.toLowerCase()}`)
      .join(', ');
  });
  return (
    <div
      class="flex h-3 w-full overflow-hidden rounded-xs bg-slate-200 dark:bg-slate-700"
      role="img"
      aria-label={`${props.evidenceLabel} state history: ${description() || 'no observations'}`}
      data-testid="availability-state-strip"
    >
      <For each={states()}>
        {(state) => (
          <span
            class={`min-w-px flex-1 ${statePresentation[state].className}`}
            title={statePresentation[state].label}
          />
        )}
      </For>
    </div>
  );
};

const AvailabilityLatencyLine: Component<{ buckets: readonly AvailabilityHistoryBucket[] }> = (
  props,
) => {
  const paths = createMemo(() => latencyPaths(props.buckets));
  return (
    <Show
      when={paths().length > 0}
      fallback={
        <div class="flex h-7 items-center text-[10px] text-muted">No reachable latency</div>
      }
    >
      <svg
        viewBox="0 0 100 26"
        preserveAspectRatio="none"
        class="h-7 w-full overflow-visible"
        role="img"
        aria-label={paths()[0]?.label ?? 'Reachable latency'}
        data-testid="availability-latency-line"
      >
        <For each={paths()}>
          {(path) => (
            <polyline
              points={path.path}
              fill="none"
              stroke="currentColor"
              stroke-width="1.75"
              vector-effect="non-scaling-stroke"
              class="text-sky-500 dark:text-sky-300"
            />
          )}
        </For>
      </svg>
    </Show>
  );
};

export const AvailabilityFleetView: Component<{
  resources: readonly Resource[];
  /** The same checks split into groups. Absent, the fleet is one grid. */
  groups?: readonly AvailabilityCheckGroup[];
  historyByTarget: ReadonlyMap<string, AvailabilityHistoryTarget>;
  historyLoading: boolean;
  historyError?: string;
  historyRange?: AvailabilityHistoryRange;
  onHistoryRangeChange?: (range: AvailabilityHistoryRange) => void;
  probeAgentOptions?: readonly ProbeAgentOption[];
  onRetryHistory?: () => void;
  getFocusFallback?: () => HTMLElement | undefined;
  headerActions?: JSX.Element;
  renderDetailActions?: (resource: Resource) => JSX.Element;
}> = (props) => {
  const now = useRelativeTimeNow();
  const range = () => props.historyRange ?? '24h';
  const rangeMeta = () => getAvailabilityHistoryRangeMeta(range());
  // Live snapshots replace resource objects. Reconciled by id, each tile (and
  // an open drawer) keeps its identity and updates in place instead of
  // remounting, and losing the drawer's tab, on every poll.
  const [fleet, setFleet] = createStore<Resource[]>([]);
  createComputed(() => setFleet(reconcile([...props.resources], { key: 'id' })));
  const [selectedResourceId, setSelectedResourceId] = createSignal<string>();
  const selectedResource = createMemo(() =>
    props.resources.find((resource) => resource.id === selectedResourceId()),
  );
  // A removed check is no longer evidence for the open detail. Clear its
  // selection as well, so a later reappearance cannot silently reopen it.
  createEffect(() => {
    if (selectedResourceId() && !selectedResource()) setSelectedResourceId(undefined);
  });
  const resolveResourceLabel = (resourceId: string): string | undefined =>
    props.resources.find((resource) => resource.id === resourceId)?.name;
  // Tiles are disclosures for one drawer: a second click on the open tile
  // closes it, as a second click on a table row does.
  const toggleResource = (resourceId: string) =>
    setSelectedResourceId((current) => (current === resourceId ? undefined : resourceId));
  // Closing from the drawer's header removes the focused control, so focus
  // returns to the tile that opened it, as a table drawer returns it to its row.
  const closeResource = (tile: HTMLButtonElement) => {
    setSelectedResourceId(undefined);
    queueMicrotask(() => {
      if (tile.isConnected) tile.focus({ preventScroll: true });
    });
  };

  const groupById = createMemo(() => new Map(props.groups?.map((group) => [group.id, group])));
  const groupIds = createMemo(() => [...groupById().keys()]);
  // Tiles come from the reconciled fleet, so a group's update does not remount them.
  const groupTiles = (groupId: string) => {
    const tiles = new Map(fleet.map((resource) => [resource.id, resource]));
    return (groupById().get(groupId)?.checks ?? []).flatMap(({ id }) => tiles.get(id) ?? []);
  };

  const renderTile = (resource: Resource) => {
    let tile!: HTMLButtonElement;
    let detail: HTMLDivElement | undefined;
    // The keyed tile is still attached during disposal, even when the
    // Fleet view itself gives way to an empty state or the table.
    onCleanup(() => {
      if (tile) recoverWithdrawnTileFocus(tile, detail, () => props.getFocusFallback?.());
    });
    const tileData = createMemo(() => {
      const nowMs = now();
      const availability = availabilityFor(resource);
      const probe = getAvailabilityProbePresentation(resource, new Date(nowMs));
      const indicator = getAvailabilityCheckStatusIndicator(resource, nowMs, probe);
      const attentionCue = getAvailabilityCheckAttentionCue(resource, probe, nowMs);
      const latencyValue = availability?.latencyMillis;
      return {
        availability,
        probe,
        indicator,
        attentionCue,
        resultToneClass: getAvailabilityCheckResultToneClassName(
          probe,
          indicator,
          availability,
          'text-muted',
          attentionCue?.kind === 'stale',
        ),
        source:
          getAvailabilityProbeSourceLabel(availability, props.probeAgentOptions ?? []) ??
          'Local Pulse',
        endpoint:
          (availability && getAvailabilityProbeEndpointLabel(availability)) || resource.name,
        checked: availability?.lastChecked
          ? `Checked ${formatRelativeTime(availability.lastChecked, { compact: true, now: nowMs })}`
          : availability?.enabled === false
            ? ''
            : 'Not checked yet',
        latency:
          typeof latencyValue === 'number' && Number.isFinite(latencyValue) && latencyValue > 0
            ? `${latencyValue.toLocaleString()} ms`
            : undefined,
        targetID: availability?.targetId ?? resource.platformId ?? resource.id,
      };
    });
    const history = () => props.historyByTarget.get(tileData().targetID);
    const buckets = () => history()?.buckets ?? [];
    const isSelected = () => selectedResourceId() === resource.id;

    return (
      <>
        <button
          ref={tile}
          type="button"
          class="group min-w-0 rounded-md border bg-surface p-3 text-left shadow-xs transition hover:border-blue-400/60 hover:bg-surface-hover focus-visible:outline-solid focus-visible:outline-2 focus-visible:outline-offset-2 focus-visible:outline-blue-500"
          classList={{
            'border-border': !isSelected(),
            'border-blue-500 bg-surface-hover ring-1 ring-blue-500/40': isSelected(),
          }}
          aria-label={`Open details for ${resource.name}`}
          aria-expanded={isSelected()}
          aria-controls={AVAILABILITY_FLEET_DETAIL_ID}
          data-availability-fleet-tile={resource.id}
          onClick={() => toggleResource(resource.id)}
        >
          <div class="flex items-start justify-between gap-3">
            <div class="min-w-0">
              <div class="flex min-w-0 items-center gap-2">
                <StatusDot
                  size="sm"
                  variant={tileData().indicator.variant}
                  title={tileData().indicator.label}
                  ariaHidden
                />
                <span
                  class="truncate text-sm font-semibold text-base-content"
                  title={resource.name}
                >
                  {resource.name}
                </span>
              </div>
              <div class="mt-1 truncate text-[11px] text-muted" title={tileData().endpoint}>
                {tileData().endpoint}
              </div>
            </div>
            <div class="flex shrink-0 flex-col items-end text-right">
              <span class={tileData().resultToneClass} title={tileData().probe?.detailLabel}>
                {tileData().probe?.resultLabel ?? tileData().indicator.label}
              </span>
              <Show when={tileData().attentionCue}>
                {(cue) => (
                  <span
                    class="text-[10px] font-medium leading-tight text-amber-700 dark:text-amber-300"
                    title={cue().title}
                    data-availability-attention-cue={cue().kind}
                  >
                    {formatAvailabilityAttentionCueLabel(cue())}
                  </span>
                )}
              </Show>
            </div>
          </div>

          <div class="mt-2 flex flex-wrap items-center gap-1.5 text-[10px] text-muted">
            <MetadataBadge tone="muted" size="xs" appearance="outline">
              {tileData().probe?.methodLabel ?? tileData().availability?.protocol ?? 'Probe'}
            </MetadataBadge>
            <MetadataBadge tone="muted" size="xs" appearance="outline">
              {tileData().source}
            </MetadataBadge>
            <Show when={tileData().checked}>{(checked) => <span>{checked()}</span>}</Show>
            <Show when={tileData().latency}>{(value) => <span>{value()}</span>}</Show>
          </div>

          <div class="mt-3 space-y-1.5">
            <Show
              when={!props.historyLoading}
              fallback={
                <div
                  class="h-3 animate-pulse rounded-xs bg-surface-hover"
                  aria-label="Loading history"
                />
              }
            >
              <AvailabilityStateStrip
                buckets={buckets()}
                evidenceLabel={rangeMeta().evidenceLabel}
              />
            </Show>
            <AvailabilityLatencyLine buckets={buckets()} />
            <div class="flex items-center justify-between gap-2 text-[10px] text-muted">
              <span>{availabilityText(history(), range())}</span>
              <Show when={getAvailabilityConfigChanges(history()).length}>
                <span title="The check configuration changed during this window">
                  {getAvailabilityConfigChanges(history()).length} revision
                  {getAvailabilityConfigChanges(history()).length === 1 ? '' : 's'}
                </span>
              </Show>
            </div>
          </div>
        </button>
        {/* The same check reads the same here as in the table view: the
          table-row drawer, headed by the dot its tile shows. Keyed by
          id, so switching tiles resets the drawer's tabs. */}
        <Show when={isSelected()}>
          <div
            ref={detail}
            id={AVAILABILITY_FLEET_DETAIL_ID}
            data-testid="availability-fleet-detail"
            class="col-span-full rounded-sm border border-border bg-surface px-2 py-3 sm:px-4 sm:py-4"
          >
            <AvailabilityCheckStaleNotice cue={tileData().attentionCue} />
            <Suspense>
              <LazyResourceDetailDrawer
                resource={resource}
                statusIndicator={tileData().indicator}
                presentation="table-row"
                resolveResourceLabel={resolveResourceLabel}
                headerActions={props.renderDetailActions?.(resource)}
                onClose={() => closeResource(tile)}
              />
            </Suspense>
          </div>
        </Show>
      </>
    );
  };

  // The open check's drawer is a full-width grid item right after its tile.
  // Dense packing lets the rest of that tile's row fill in first, so the
  // drawer opens directly beneath the tile at every column count instead of
  // below the whole fleet.
  const renderGrid = (resources: () => readonly Resource[]) => (
    <div
      class="grid grid-flow-row-dense grid-cols-1 gap-2 sm:grid-cols-2 xl:grid-cols-3 2xl:grid-cols-4"
      data-testid="availability-fleet-grid"
    >
      <For each={resources()}>{renderTile}</For>
    </div>
  );

  return (
    <section aria-label="Availability fleet" class="space-y-3">
      <div class="flex flex-wrap items-center justify-between gap-2 rounded-md border border-border px-3 py-2 text-xs text-muted">
        <div class="flex flex-wrap items-center gap-x-3 gap-y-1" aria-label="State history legend">
          <For each={Object.values(statePresentation)}>
            {(presentation) => (
              <span class="inline-flex items-center gap-1.5">
                <span
                  class={`h-2.5 w-2.5 rounded-xs ${presentation.className}`}
                  aria-hidden="true"
                />
                {presentation.label}
              </span>
            )}
          </For>
          <span class="text-[10px]">
            {rangeMeta().evidenceLabel} evidence · reachable latency only
          </span>
        </div>
        <div class="flex flex-wrap items-center gap-2">
          <Show when={props.onHistoryRangeChange}>
            {(onChange) => (
              <FilterSegmentedControl
                aria-label="History window"
                value={range()}
                onChange={(value) => onChange()(value as AvailabilityHistoryRange)}
                options={[...AVAILABILITY_HISTORY_RANGE_OPTIONS]}
              />
            )}
          </Show>
          {props.headerActions}
          <Show when={props.historyError}>
            <div
              role="alert"
              data-testid="availability-fleet-history-error"
              class="flex flex-wrap items-center gap-2 rounded-md border border-amber-300 bg-amber-50 px-2.5 py-1.5 text-amber-900 dark:border-amber-700/80 dark:bg-amber-950/35 dark:text-amber-100"
            >
              <span>History unavailable. Current health is unchanged.</span>
              <Show when={props.onRetryHistory}>
                <Button
                  type="button"
                  size="xs"
                  variant="secondary"
                  class="min-h-11 gap-1.5 sm:min-h-0"
                  disabled={props.historyLoading}
                  onClick={props.onRetryHistory}
                >
                  <RefreshCwIcon class="h-3 w-3" aria-hidden="true" />
                  Retry
                </Button>
              </Show>
            </div>
          </Show>
        </div>
      </div>

      <div data-availability-fleet-tiles class="space-y-4">
        <Show when={props.groups} fallback={renderGrid(() => fleet)}>
          <For each={groupIds()}>
            {(groupId, index) => {
              const headingId = () => `availability-fleet-group-${index()}`;
              return (
                <section aria-labelledby={headingId()} class="space-y-2">
                  <h2 id={headingId()} class="text-sm font-semibold text-base-content">
                    <Show when={groupById().get(groupId)}>
                      {(group) => <AvailabilityGroupHeading heading={group().heading} />}
                    </Show>
                  </h2>
                  {renderGrid(() => groupTiles(groupId))}
                </section>
              );
            }}
          </For>
        </Show>
      </div>
    </section>
  );
};

export default AvailabilityFleetView;
