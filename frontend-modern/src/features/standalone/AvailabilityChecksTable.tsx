import { useRelativeTimeNow } from '@/utils/relativeTimeClock';
import { A } from '@solidjs/router';
import {
  Show,
  Suspense,
  createEffect,
  createMemo,
  createResource,
  createSignal,
  lazy,
  onCleanup,
  onMount,
  type Component,
  type JSX,
} from 'solid-js';
import PlusIcon from 'lucide-solid/icons/plus';
import RefreshCwIcon from 'lucide-solid/icons/refresh-cw';
import { Button } from '@/components/shared/Button';
import { DisclosureNotice } from '@/components/shared/DisclosureNotice';
import {
  GroupedTableModeSegmentedControl,
  type GroupedTableMode,
} from '@/components/shared/GroupedTableModeSegmentedControl';
import {
  getGroupedTableRowCellClass,
  getGroupedTableRowClass,
} from '@/components/shared/groupedTableRowPresentation';
import { createVisibleTableColumnSpan } from '@/components/shared/tableVisibleColumnSpan';
import { InlineNotice } from '@/components/shared/InlineNotice';
import { MetadataBadge } from '@/components/shared/MetadataBadge';
import { FilterSegmentedControl } from '@/components/shared/FilterToolbar';
import { StatusDot } from '@/components/shared/StatusDot';
import { TableCell, TableRow } from '@/components/shared/Table';
import { describeStaleSourceItems } from '@/features/platformPage/staleSourceSummary';
import {
  PLATFORM_HEALTH_FILTER_OPTIONS,
  PlatformResponsiveTableLabel,
  PlatformTableDurationValue,
  PlatformTableEmptyState,
  PlatformSortableTableHead,
  createPlatformTableSortState,
  getPlatformTableStatusSortValue,
  type PlatformTableSortValue,
  getPlatformTableDateTimeSortValue,
  PlatformTableRelativeTimeValue,
  PlatformTableResetFiltersButton,
  PlatformTableToolbar,
  createPlatformTableFilterState,
  filterPlatformResources,
  getPlatformTableCellClassForKind,
  type PlatformResourceStatusFilter,
  PlatformTableShell,
  PlatformWindowedRows,
  withPlatformStatusCounts,
} from '@/features/platformPage/sharedPlatformPage';
import {
  PlatformResourceDetailTableRow,
  PlatformResourceDetailToggleButton,
  createPlatformResourceDetailState,
  createPlatformResourceLabelResolver,
  getPlatformResourceDetailRowInteractionProps,
  useEscapeToClosePlatformResourceDetail,
} from '@/features/platformPage/PlatformResourceDetailTableRow';
import { eventBus } from '@/stores/events';
import type { Resource, ResourceAvailabilityMeta } from '@/types/resource';
import { AvailabilityHistoryAPI, type AvailabilityHistoryRange } from '@/api/availabilityHistory';
import {
  getAvailabilityProbeEndpointLabel,
  getAvailabilityProbePresentation,
} from '@/utils/availabilityProbePresentation';
import { type ProbeAgentOption } from '@/utils/availabilityProbeAgents';
import { buildAvailabilityTargetAddPath } from '@/components/Settings/availabilitySettingsModel';
import {
  availabilityFor,
  formatAvailabilityAttentionCueLabel,
  getAvailabilityCheckAttentionCue,
  getAvailabilityCheckGroupLabel,
  getAvailabilityCheckResultToneClassName,
  getAvailabilityCheckStatusIndicator,
  getAvailabilityProbeSourceLabel,
  groupAvailabilityChecks,
  summarizeStaleAvailabilityChecks,
  type AvailabilityCheckGroupHeading,
} from './availabilityViewPresentation';
import { AvailabilityCheckStaleNotice } from './AvailabilityCheckStaleNotice';
import { AvailabilityGroupHeading } from './AvailabilityGroupHeading';
import { sortStandaloneResourcesByAttention } from './standalonePageModel';
import {
  AVAILABILITY_HISTORY_RANGE_OPTIONS,
  getAvailabilityHistoryRangeMeta,
  getAvailabilityUptimeCell,
  getAvailabilityUptimeVerdict,
} from '@/utils/availabilityHistoryPresentation';

// Loaded only when Fleet view is selected so Table view does not ship the fleet grid chunk.
const AvailabilityFleetView = lazy(() => import('./AvailabilityFleetView'));

export type AvailabilityChecksView = 'table' | 'fleet';

// The fleet presentation exists to keep an estate-sized availability list
// scannable. Small inventories still benefit from the table's extra columns,
// while 20+ checks match the first scale at which operators have reported the
// table becoming difficult to scan. An explicit route value always wins so a
// chosen presentation remains shareable and stable across refreshes.
const AVAILABILITY_FLEET_DEFAULT_MIN_CHECKS = 20;
const AVAILABILITY_VIEW_STORAGE_KEY = 'pulse_availability_checks_view_v1';

const isAvailabilityChecksView = (value: unknown): value is AvailabilityChecksView =>
  value === 'table' || value === 'fleet';

export const readSavedAvailabilityChecksView = (): AvailabilityChecksView | undefined => {
  try {
    const raw = window.localStorage.getItem(AVAILABILITY_VIEW_STORAGE_KEY);
    return isAvailabilityChecksView(raw) ? raw : undefined;
  } catch {
    return undefined;
  }
};

export const saveAvailabilityChecksView = (view: AvailabilityChecksView): void => {
  try {
    window.localStorage.setItem(AVAILABILITY_VIEW_STORAGE_KEY, view);
  } catch {
    // Ignore storage access restrictions.
  }
};

export const resolveAvailabilityChecksView = (
  routeValue: string | string[] | undefined,
  checkCount: number,
  savedPreference?: AvailabilityChecksView,
): AvailabilityChecksView => {
  const selectedValue = Array.isArray(routeValue) ? routeValue[0] : routeValue;
  if (isAvailabilityChecksView(selectedValue)) return selectedValue;
  if (isAvailabilityChecksView(savedPreference)) return savedPreference;
  return checkCount >= AVAILABILITY_FLEET_DEFAULT_MIN_CHECKS ? 'fleet' : 'table';
};

export const resolveAvailabilityGroupingMode = (
  routeValue: string | string[] | undefined,
  savedPreference: GroupedTableMode,
): GroupedTableMode => {
  const selectedValue = Array.isArray(routeValue) ? routeValue[0] : routeValue;
  return selectedValue === 'grouped' || selectedValue === 'flat' ? selectedValue : savedPreference;
};

type AvailabilityGroupRow = { id: string; heading: AvailabilityCheckGroupHeading };

const isGroupRow = (row: Resource | AvailabilityGroupRow): row is AvailabilityGroupRow =>
  'heading' in row;

const AvailabilityGroupTableRow: Component<{ heading: AvailabilityCheckGroupHeading }> = (
  props,
) => {
  const [row, setRow] = createSignal<HTMLTableRowElement>();
  const columnSpan = createVisibleTableColumnSpan(row);
  return (
    <TableRow ref={setRow} class={getGroupedTableRowClass()} data-availability-group>
      <TableCell colspan={columnSpan()} class={getGroupedTableRowCellClass()}>
        <AvailabilityGroupHeading heading={props.heading} />
      </TableCell>
    </TableRow>
  );
};

const settingsLinkClass =
  'inline-flex min-h-11 sm:min-h-8 items-center justify-center gap-1.5 rounded-md border border-border bg-surface px-2.5 py-1 text-xs font-medium text-base-content transition-colors hover:bg-surface-hover focus-visible:outline-solid focus-visible:outline-2 focus-visible:outline-offset-2 focus-visible:outline-blue-500';

const textCellClass = getPlatformTableCellClassForKind('text');
const numericCellClass = getPlatformTableCellClassForKind('numeric-value');

const formatTarget = (resource: Resource): string => {
  const availability = availabilityFor(resource);
  if (!availability) return resource.name;
  return getAvailabilityProbeEndpointLabel(availability) || resource.name;
};

// "3/2" read as a fraction. Say what it counts and, on hover, when it turns
// into offline.
const formatFailures = (
  availability: ResourceAvailabilityMeta | undefined,
): { label: string; title?: string } => {
  const failures = availability?.consecutiveFailures;
  if (typeof failures !== 'number' || !Number.isFinite(failures) || failures <= 0) {
    return { label: '—' };
  }
  const threshold = availability?.failureThreshold;
  const title =
    typeof threshold === 'number' && Number.isFinite(threshold) && threshold > 0
      ? `${failures} failed ${failures === 1 ? 'check' : 'checks'} in a row. It counts as offline after ${threshold}.`
      : undefined;
  return { label: `${failures} in a row`, title };
};

const AVAILABILITY_SORT_KEYS = [
  'check',
  'method',
  'target',
  'result',
  'uptime',
  'checked',
  'lastHealthy',
  'failures',
  'interval',
] as const;

type AvailabilitySortKey = (typeof AVAILABILITY_SORT_KEYS)[number];

const AVAILABILITY_HISTORY_REFRESH_MS = 5 * 60 * 1000;
const AVAILABILITY_SEARCH_LABEL = 'Search availability checks';

const UPTIME_TONE_CLASS = {
  default: 'text-base-content',
  warning: 'text-amber-700 dark:text-amber-300',
  danger: 'text-red-700 dark:text-red-300',
  muted: 'text-muted',
} as const;

export const AvailabilityChecksTable: Component<{
  resources: Resource[];
  emptyIcon: JSX.Element;
  emptyTitle: string;
  emptyDescription: string;
  /** Connected agent hosts, used to name the source of probe-reported results. */
  probeAgentOptions?: readonly ProbeAgentOption[];
  view?: AvailabilityChecksView;
  onViewChange?: (view: AvailabilityChecksView) => void;
  groupingMode?: GroupedTableMode;
  onGroupingModeChange?: (mode: GroupedTableMode) => void;
  /** A check a link asked for by id: its detail opens once it has loaded. */
  focusCheckId?: string;
  externalSearch?: () => string;
  onExternalSearchChange?: (value: string) => void;
  externalStatus?: () => PlatformResourceStatusFilter;
  onExternalStatusChange?: (status: PlatformResourceStatusFilter) => void;
  onResetFilters?: () => void;
  /** When false, hides mutating add controls (for read-only/kiosk sessions). Defaults to true. */
  canManage?: boolean;
  /** Hides the secondary Add button inside populated table/fleet headers when the page posture bar owns the primary Add CTA. */
  hideHeaderAddCheck?: boolean;
  /** Opens the inline Add check modal instead of navigating to Settings. */
  onAddCheck?: () => void;
  /** Optional header action buttons rendered inside each expanded check drawer. */
  renderDetailActions?: (resource: Resource) => JSX.Element;
  /** Incrementing this counter triggers an immediate availability history refresh. */
  historyRefreshToken?: number;
}> = (props) => {
  const now = useRelativeTimeNow();
  const canManage = () => props.canManage !== false;
  let checks: HTMLDivElement | undefined;
  let addCheck: HTMLElement | undefined;
  const getFleetFocusFallback = () => {
    if (addCheck?.isConnected) return addCheck;
    if (checks?.isConnected) {
      return (
        checks.querySelector<HTMLInputElement>(
          `input[aria-label="${AVAILABILITY_SEARCH_LABEL}"]`,
        ) ?? undefined
      );
    }
  };
  // The choice is offered only when some check has a group to show.
  const isGroupable = createMemo(() =>
    props.resources.some((resource) => getAvailabilityCheckGroupLabel(resource) !== ''),
  );
  const isGrouped = () => isGroupable() && props.groupingMode === 'grouped';
  const tableState = createPlatformTableFilterState({
    resources: () => props.resources,
    initialStatus: 'all' as PlatformResourceStatusFilter,
    filter: (resources, search, status) =>
      filterPlatformResources(
        resources,
        search,
        status,
        (resource) => {
          const variant = getAvailabilityCheckStatusIndicator(resource, now()).variant;
          if (variant === 'success') return 'online';
          if (variant === 'danger') return 'offline';
          // A paused check is listed under All, not as a problem.
          if (variant === 'muted') return 'unknown';
          return 'degraded';
        },
        // A heading on screen is a word people search for.
        (resource) => (isGrouped() ? [getAvailabilityCheckGroupLabel(resource)] : []),
      ),
    externalSearch: props.externalSearch,
    onExternalSearchChange: props.onExternalSearchChange,
    externalStatus: props.externalStatus,
    onExternalStatusChange: props.onExternalStatusChange,
  });
  const resetFilters = () => {
    if (props.onResetFilters) {
      props.onResetFilters();
      return;
    }
    tableState.resetFilters();
  };
  const orderedChecks = createMemo(() => {
    const sorted = sortStandaloneResourcesByAttention(tableState.filtered(), now());
    // A check a link asked for leads the table, so its row is on screen and
    // inside the window of rows that are drawn at all.
    const asked = props.focusCheckId;
    const index = asked ? sorted.findIndex((resource) => resource.id === asked) : -1;
    if (index <= 0) return sorted;
    return [sorted[index], ...sorted.slice(0, index), ...sorted.slice(index + 1)];
  });
  const staleChecks = createMemo(() =>
    summarizeStaleAvailabilityChecks(tableState.filtered(), now(), props.probeAgentOptions ?? []),
  );
  const staleBannerDetail = createMemo(() =>
    describeStaleSourceItems(staleChecks(), now(), {
      sourceLabel: 'availability check',
      moreNoun: ['more check', 'more checks'],
    }),
  );
  const [historyRange, setHistoryRange] = createSignal<AvailabilityHistoryRange>('24h');
  const [orgVersion, setOrgVersion] = createSignal(0);
  const historyRangeMeta = createMemo(() => getAvailabilityHistoryRangeMeta(historyRange()));
  const historyTargetIDs = createMemo(() =>
    props.resources
      .map((resource) => availabilityFor(resource)?.targetId)
      .filter((targetID): targetID is string => Boolean(targetID)),
  );
  // The table's Uptime column and the fleet view read the same history window.
  const historySource = createMemo(() =>
    historyTargetIDs().length > 0
      ? `${orgVersion()}\u0000${historyRange()}\u0000${props.historyRefreshToken ?? 0}\u0000${historyTargetIDs().join('\u0000')}`
      : undefined,
  );
  const [history, historyActions] = createResource(historySource, async () => {
    const range = historyRange();
    try {
      return {
        response: await AvailabilityHistoryAPI.batch(historyTargetIDs(), range),
        error: undefined,
      };
    } catch (error) {
      return {
        response: undefined,
        error: error instanceof Error ? error.message : 'Availability history is unavailable',
      };
    }
  });
  const unsubscribeOrg = eventBus.on('org_switched', () => {
    historyActions.mutate(undefined);
    setOrgVersion((n) => n + 1);
  });
  onCleanup(unsubscribeOrg);
  // Uptime moves as probes run, and a failed read should not stick: refresh
  // the shared history on a slow cadence while the table is mounted.
  onMount(() => {
    const timer = window.setInterval(() => {
      if (historySource()) void historyActions.refetch();
    }, AVAILABILITY_HISTORY_REFRESH_MS);
    onCleanup(() => window.clearInterval(timer));
  });
  const historyByTarget = createMemo(
    () =>
      new Map(
        (history()?.response?.targets ?? [])
          .filter((target) => Boolean(target && typeof target.targetId === 'string'))
          .map((target) => [target.targetId, target]),
      ),
  );
  const getCheckSortValue = (check: Resource, key: AvailabilitySortKey): PlatformTableSortValue => {
    const availability = availabilityFor(check);
    switch (key) {
      case 'check':
        return check.name;
      case 'method':
        return (
          getAvailabilityProbePresentation(check)?.methodLabel ?? availability?.protocol ?? null
        );
      case 'target':
        return formatTarget(check);
      case 'result':
        return getPlatformTableStatusSortValue(
          getAvailabilityCheckStatusIndicator(check, now()).variant,
        );
      case 'uptime': {
        const summary = historyByTarget().get(availability?.targetId ?? '')?.summary;
        const verdict = summary && getAvailabilityUptimeVerdict(summary);
        return verdict && 'percent' in verdict ? verdict.percent : null;
      }
      case 'checked':
        return getPlatformTableDateTimeSortValue(availability?.lastChecked);
      case 'lastHealthy':
        return getPlatformTableDateTimeSortValue(availability?.lastSuccess);
      case 'failures':
        return availability?.consecutiveFailures || null;
      case 'interval':
        return availability?.pollIntervalSeconds ?? null;
      default:
        key satisfies never;
        return null;
    }
  };
  const sort = createPlatformTableSortState({
    storageKey: 'availabilityChecks',
    sortKeys: AVAILABILITY_SORT_KEYS,
    descendingFirst: ['checked', 'lastHealthy', 'failures'],
  });
  // Until a header is pressed, checks that need attention lead.
  const sortedChecks = createMemo(() => sort.sortRows(orderedChecks(), getCheckSortValue));
  const tableRows = createMemo<readonly (Resource | AvailabilityGroupRow)[]>(() =>
    isGrouped()
      ? groupAvailabilityChecks(sortedChecks(), now(), props.focusCheckId).flatMap(
          ({ id, heading, checks }) => [{ id, heading }, ...checks],
        )
      : sortedChecks(),
  );
  const drawer = createPlatformResourceDetailState({ idPrefix: 'availability-check-detail' });
  useEscapeToClosePlatformResourceDetail(drawer);
  const resolveResourceLabel = createPlatformResourceLabelResolver(() => props.resources);
  // A link from the map or an alert names one check. Open it once, when it
  // has arrived, and leave the owner free to close it afterwards.
  let focusedCheckId = '';
  createEffect(() => {
    const id = props.focusCheckId;
    if (!id) {
      // The link is gone from the address, so the same one can be followed again.
      focusedCheckId = '';
      return;
    }
    if (id === focusedCheckId) return;
    // Only a check among the rows shown has a detail to open. One a filter
    // hides waits here until the filter lets it through.
    const check = orderedChecks().find((resource) => resource.id === id);
    if (!check) return;
    focusedCheckId = id;
    drawer.open(check);
    // It leads the table, so the top of the table is where it is. A page
    // that was already scrolled is brought back there, where its row is
    // among the ones drawn.
    queueMicrotask(() => {
      document
        .querySelector('[data-availability-check-row]')
        ?.closest('table')
        ?.scrollIntoView?.({ block: 'start' });
    });
  });

  const renderAddCheckControl = (withRef = false) => {
    const setRef = (el: HTMLElement) => {
      if (withRef) addCheck = el;
    };
    const label = (
      <>
        <PlusIcon class="h-3.5 w-3.5" aria-hidden="true" />
        Add check
      </>
    );
    return (
      <Show when={canManage()}>
        <Show
          when={props.onAddCheck}
          fallback={
            <A
              ref={setRef}
              href={buildAvailabilityTargetAddPath('service')}
              class={settingsLinkClass}
            >
              {label}
            </A>
          }
        >
          {(onAddCheck) => (
            <button
              ref={setRef}
              type="button"
              class={settingsLinkClass}
              onClick={() => onAddCheck()()}
              data-testid="availability-add-check-button"
            >
              {label}
            </button>
          )}
        </Show>
      </Show>
    );
  };

  return (
    <Show
      when={props.resources.length > 0}
      fallback={
        <PlatformTableEmptyState
          icon={props.emptyIcon}
          title={props.emptyTitle}
          description={props.emptyDescription}
          actions={renderAddCheckControl(true)}
        />
      }
    >
      <div ref={checks} class="space-y-3">
        <PlatformTableToolbar
          search={tableState.search}
          onSearchChange={tableState.setSearch}
          searchPlaceholder={AVAILABILITY_SEARCH_LABEL}
          searchSuggestions={tableState.searchSuggestions}
          status={tableState.status()}
          onStatusChange={tableState.setStatus}
          statusOptions={withPlatformStatusCounts(
            PLATFORM_HEALTH_FILTER_OPTIONS,
            tableState.countForStatus,
          )}
          visible={tableState.visible()}
          total={tableState.total()}
          rowNoun="checks"
          hasActiveFilters={tableState.hasActiveFilters()}
          onResetFilters={resetFilters}
          leadingControls={
            <FilterSegmentedControl
              aria-label="Availability presentation"
              value={props.view ?? 'table'}
              onChange={(value) => props.onViewChange?.(value as AvailabilityChecksView)}
              options={[
                { value: 'table', label: 'Table' },
                { value: 'fleet', label: 'Fleet' },
              ]}
            />
          }
          viewOptions={
            isGroupable() && props.onGroupingModeChange ? (
              <div>
                <div class="mb-1.5 text-[10px] font-semibold uppercase tracking-wide text-muted">
                  Layout
                </div>
                <GroupedTableModeSegmentedControl
                  value={props.groupingMode ?? 'flat'}
                  onChange={props.onGroupingModeChange}
                />
              </div>
            ) : undefined
          }
        />

        <Show when={staleChecks().length > 0}>
          <DisclosureNotice
            tone="warning"
            role="status"
            data-testid="availability-checks-stale-banner"
            headline="Some availability check readings are stale."
          >
            Affected checks show the last result received before polling stopped. Newer outages or
            recoveries may be missing.
            <Show when={staleBannerDetail()}>
              {(text) => (
                <p
                  class="mt-1 text-xs font-medium leading-5"
                  aria-live="off"
                  data-testid="availability-checks-stale-banner-detail"
                >
                  {text()}
                </p>
              )}
            </Show>
          </DisclosureNotice>
        </Show>

        <Show
          when={tableState.filtered().length > 0}
          fallback={
            <PlatformTableEmptyState
              icon={props.emptyIcon}
              title="No checks match current filters"
              description="Adjust the search or health filter to see more availability checks."
              actions={<PlatformTableResetFiltersButton onReset={resetFilters} />}
            />
          }
        >
          <Show
            when={(props.view ?? 'table') === 'table'}
            fallback={
              <Suspense fallback={<div class="h-48" aria-hidden="true" />}>
                <AvailabilityFleetView
                  resources={orderedChecks()}
                  groups={
                    isGrouped()
                      ? groupAvailabilityChecks(orderedChecks(), now(), props.focusCheckId)
                      : undefined
                  }
                  historyByTarget={historyByTarget()}
                  historyLoading={history.loading}
                  historyError={history()?.error}
                  historyRange={historyRange()}
                  onHistoryRangeChange={setHistoryRange}
                  probeAgentOptions={props.probeAgentOptions}
                  onRetryHistory={() => void historyActions.refetch()}
                  getFocusFallback={getFleetFocusFallback}
                  headerActions={props.hideHeaderAddCheck ? undefined : renderAddCheckControl()}
                  renderDetailActions={props.renderDetailActions}
                />
              </Suspense>
            }
          >
            <Show when={history()?.error}>
              <InlineNotice
                tone="warning"
                role="alert"
                data-testid="availability-table-history-error"
              >
                <div class="flex flex-wrap items-center justify-between gap-2">
                  <span>History unavailable. Current health is unchanged.</span>
                  <Button
                    type="button"
                    size="xs"
                    variant="secondary"
                    class="min-h-11 shrink-0 gap-1.5 sm:min-h-0"
                    disabled={history.loading}
                    onClick={() => void historyActions.refetch()}
                  >
                    <RefreshCwIcon class="h-3 w-3" aria-hidden="true" />
                    Retry
                  </Button>
                </div>
              </InlineNotice>
            </Show>
            <PlatformTableShell
              title="Availability checks"
              actions={
                <div class="flex flex-wrap items-center justify-end gap-2">
                  <FilterSegmentedControl
                    aria-label="History window"
                    value={historyRange()}
                    onChange={(value) => setHistoryRange(value as AvailabilityHistoryRange)}
                    options={[...AVAILABILITY_HISTORY_RANGE_OPTIONS]}
                  />
                  <Show when={!props.hideHeaderAddCheck}>{renderAddCheckControl()}</Show>
                </div>
              }
              tableClass="min-w-full table-fixed text-xs md:min-w-[900px]"
              header={
                <>
                  <PlatformSortableTableHead
                    kind="name"
                    sort={sort}
                    sortKey="check"
                    class="platform-table-mobile-w-30 md:w-[20%]"
                  >
                    Check
                  </PlatformSortableTableHead>
                  <PlatformSortableTableHead
                    kind="text"
                    sort={sort}
                    sortKey="method"
                    class="platform-table-phone-hidden platform-table-mobile-w-15 md:w-[12%]"
                  >
                    Method
                  </PlatformSortableTableHead>
                  <PlatformSortableTableHead
                    kind="text"
                    sort={sort}
                    sortKey="target"
                    class="platform-table-phone-hidden platform-table-mobile-w-25 md:w-[22%]"
                  >
                    Target
                  </PlatformSortableTableHead>
                  <PlatformSortableTableHead
                    kind="numeric-value"
                    sort={sort}
                    sortKey="result"
                    class="platform-table-mobile-w-15 md:w-[12%]"
                  >
                    Result
                  </PlatformSortableTableHead>
                  <PlatformSortableTableHead
                    kind="numeric-value"
                    sort={sort}
                    sortKey="uptime"
                    class="hidden lg:table-cell lg:w-[9%]"
                    title={historyRangeMeta().headerTitle}
                  >
                    {historyRangeMeta().columnLabel}
                  </PlatformSortableTableHead>
                  <PlatformSortableTableHead
                    kind="numeric-value"
                    sort={sort}
                    sortKey="checked"
                    class="platform-table-mobile-w-15 md:w-[10%]"
                  >
                    <PlatformResponsiveTableLabel compact="Seen" full="Checked" />
                  </PlatformSortableTableHead>
                  <PlatformSortableTableHead
                    kind="numeric-value"
                    sort={sort}
                    sortKey="lastHealthy"
                    class="hidden lg:table-cell lg:w-[10%]"
                  >
                    Last healthy
                  </PlatformSortableTableHead>
                  <PlatformSortableTableHead
                    kind="numeric-value"
                    sort={sort}
                    sortKey="failures"
                    class="hidden lg:table-cell lg:w-[8%]"
                  >
                    Failures
                  </PlatformSortableTableHead>
                  <PlatformSortableTableHead
                    kind="numeric-value"
                    sort={sort}
                    sortKey="interval"
                    class="hidden 2xl:table-cell 2xl:w-[7%]"
                  >
                    Interval
                  </PlatformSortableTableHead>
                </>
              }
              body={
                <PlatformWindowedRows items={tableRows} estimatedRowHeight={32}>
                  {(item) => {
                    if (isGroupRow(item)) {
                      return <AvailabilityGroupTableRow heading={item.heading} />;
                    }
                    const check = item;
                    const row = createMemo(() => {
                      const nowMs = now();
                      const availability = availabilityFor(check);
                      const probe = getAvailabilityProbePresentation(check, new Date(nowMs));
                      const indicator = getAvailabilityCheckStatusIndicator(check, nowMs, probe);
                      const attentionCue = getAvailabilityCheckAttentionCue(check, probe, nowMs);
                      return {
                        availability,
                        probe,
                        indicator,
                        method: probe?.methodLabel ?? availability?.protocol ?? 'Probe',
                        result: probe?.resultLabel ?? indicator.label,
                        attentionCue,
                        resultToneClass: getAvailabilityCheckResultToneClassName(
                          probe,
                          indicator,
                          availability,
                          '',
                          attentionCue?.kind === 'stale',
                        ),
                        target: formatTarget(check),
                        probeSource: getAvailabilityProbeSourceLabel(
                          availability,
                          props.probeAgentOptions ?? [],
                        ),
                      };
                    });
                    const detailRowId = () => drawer.detailRowId(check);
                    const isExpanded = () => drawer.isExpanded(check);

                    return (
                      <>
                        <TableRow
                          data-availability-check-row={check.id}
                          {...getPlatformResourceDetailRowInteractionProps({
                            expanded: isExpanded(),
                            onToggle: () => drawer.toggle(check),
                            class: 'text-[11px] sm:text-xs',
                          })}
                        >
                          <TableCell class={getPlatformTableCellClassForKind('name')}>
                            <div class="flex min-w-0 items-center gap-2">
                              <PlatformResourceDetailToggleButton
                                expanded={isExpanded()}
                                resourceLabel={check.name}
                                controlsId={detailRowId()}
                                onToggle={() => drawer.toggle(check)}
                              />
                              <StatusDot
                                size="sm"
                                variant={row().indicator.variant}
                                title={row().indicator.label}
                                ariaHidden
                              />
                              <div class="min-w-0 flex-1">
                                <span
                                  class="block truncate font-semibold text-base-content"
                                  title={check.name}
                                >
                                  {check.name}
                                </span>
                                <Show when={row().attentionCue}>
                                  {(cue) => (
                                    <span
                                      class="block truncate text-[10px] font-medium leading-tight text-amber-700 dark:text-amber-300"
                                      title={cue().title}
                                      data-availability-attention-cue={cue().kind}
                                    >
                                      {formatAvailabilityAttentionCueLabel(cue())}
                                    </span>
                                  )}
                                </Show>
                              </div>
                            </div>
                          </TableCell>
                          {/* On a phone the check name needs the room; the method
                              and target stay in the row drawer. */}
                          <TableCell
                            class={`${textCellClass} platform-table-phone-hidden text-base-content`}
                          >
                            <span class="block truncate" title={row().method}>
                              {row().method}
                            </span>
                          </TableCell>
                          <TableCell
                            class={`${textCellClass} platform-table-phone-hidden text-base-content`}
                          >
                            <span class="block truncate" title={row().target}>
                              {row().target}
                            </span>
                          </TableCell>
                          <TableCell class={`${numericCellClass} text-base-content`}>
                            {/* One line, as the table windows rows at a single
                                height: the result stays whole at the right edge
                                and the probe source takes what room is left,
                                truncating with its full text on hover. */}
                            <div class="flex min-w-0 items-center justify-end gap-1">
                              <Show when={row().probeSource}>
                                {(sourceLabel) => (
                                  <MetadataBadge
                                    tone="muted"
                                    size="xs"
                                    appearance="outline"
                                    class="min-w-0"
                                    title={sourceLabel()}
                                    data-availability-probe-source={
                                      row().availability?.probeAgentId
                                    }
                                  >
                                    <span class="truncate">{sourceLabel()}</span>
                                  </MetadataBadge>
                                )}
                              </Show>
                              <span
                                class={`shrink-0 ${row().resultToneClass}`}
                                title={row().probe?.detailLabel}
                              >
                                {row().result}
                              </span>
                            </div>
                          </TableCell>
                          <TableCell
                            class={`${numericCellClass} hidden tabular-nums lg:table-cell`}
                          >
                            {(() => {
                              const uptime = getAvailabilityUptimeCell(
                                historyByTarget().get(row().availability?.targetId ?? ''),
                                historyRange(),
                              );
                              return (
                                <span
                                  class={UPTIME_TONE_CLASS[uptime.tone]}
                                  title={uptime.title}
                                  data-availability-uptime
                                >
                                  {uptime.label}
                                </span>
                              );
                            })()}
                          </TableCell>
                          <TableCell class={`${numericCellClass} text-base-content`}>
                            <PlatformTableRelativeTimeValue
                              value={row().availability?.lastChecked}
                              emptyText={
                                row().availability?.enabled === false ? '—' : 'Not checked'
                              }
                            />
                          </TableCell>
                          <TableCell
                            class={`${numericCellClass} hidden text-base-content lg:table-cell`}
                          >
                            <PlatformTableRelativeTimeValue
                              value={row().availability?.lastSuccess}
                              emptyText={row().availability?.enabled === false ? '—' : 'Never'}
                            />
                          </TableCell>
                          <TableCell
                            class={`${numericCellClass} hidden text-base-content lg:table-cell`}
                          >
                            <span title={formatFailures(row().availability).title}>
                              {formatFailures(row().availability).label}
                            </span>
                          </TableCell>
                          <TableCell
                            class={`${numericCellClass} hidden text-base-content 2xl:table-cell`}
                          >
                            <PlatformTableDurationValue
                              seconds={row().availability?.pollIntervalSeconds}
                            />
                          </TableCell>
                        </TableRow>
                        <PlatformResourceDetailTableRow
                          resource={check}
                          statusIndicator={row().indicator}
                          open={isExpanded()}
                          detailRowId={detailRowId()}
                          colSpan={9}
                          resolveResourceLabel={resolveResourceLabel}
                          headerActions={props.renderDetailActions?.(check)}
                          context={<AvailabilityCheckStaleNotice cue={row().attentionCue} />}
                          onClose={() => drawer.close(check)}
                        />
                      </>
                    );
                  }}
                </PlatformWindowedRows>
              }
            />
          </Show>
        </Show>
      </div>
    </Show>
  );
};

export default AvailabilityChecksTable;
