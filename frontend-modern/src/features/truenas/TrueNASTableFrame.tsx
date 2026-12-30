import { Show, createMemo, type JSX } from 'solid-js';
import { Button } from '@/components/shared/Button';
import type { FilterDef } from '@/components/shared/FilterBar';
import { DisclosureNotice } from '@/components/shared/DisclosureNotice';
import { StatusDot } from '@/components/shared/StatusDot';
import {
  PlatformResponsiveTableLabel,
  PlatformTableEmptyState,
  PlatformTableShell,
  PlatformTableToolbar,
  formatPlatformTableTitleCaseValue,
  getPlatformTableFiniteMetric,
  type PlatformTableFilterOption,
  withPlatformStatusCounts,
} from '@/features/platformPage/sharedPlatformPage';
import {
  getPlatformInlineStateClass,
  getPlatformStatusTextToneClass,
} from '@/features/platformPage/platformStatusTone';
import {
  PlatformResourceDetailTableRow,
  PlatformResourceDetailToggleButton,
  createPlatformResourceDetailState,
  type PlatformResourceDetailState,
} from '@/features/platformPage/PlatformResourceDetailTableRow';
import {
  describeStaleSourceItems,
  type StaleSourceItem,
} from '@/features/platformPage/staleSourceSummary';
import type { Resource } from '@/types/resource';
import { useRelativeTimeNow } from '@/utils/relativeTimeClock';
import { asTrimmedString } from '@/utils/stringUtils';
import type { StatusIndicator, StatusIndicatorVariant } from '@/utils/status';
import {
  getTrueNASStaleCompactLabel,
  getTrueNASStaleNotice,
  type PartitionedTrueNASWarningSystems,
  type TrueNASStaleNotice,
} from './truenasPageModel';

export const createTrueNASDetailState = (idPrefix: string): PlatformResourceDetailState =>
  createPlatformResourceDetailState({ idPrefix });

export type TrueNASStateNote = {
  short: string | null;
  full: string;
  tone: 'danger' | 'warning';
};

// The inline state note names a failed collection as such; only a quiet source
// reads "not updated".
export const getTrueNASStaleNoteShort = (stale: Pick<TrueNASStaleNotice, 'kind'>): string =>
  stale.kind === 'collection-error' ? 'collection error' : 'not updated';

export const resolveTrueNASAttentionNote = (
  resource: Resource,
  rawState: string | undefined,
  nowMs?: number,
): TrueNASStateNote => {
  const stale = getTrueNASStaleNotice(resource, nowMs);
  if (stale) {
    return {
      short: getTrueNASStaleNoteShort(stale),
      full: stale.detail,
      tone: 'warning',
    };
  }
  const state = asTrimmedString(rawState);
  return {
    short: state ? null : 'not reported',
    full: state
      ? `TrueNAS reports ${formatPlatformTableTitleCaseValue(state)}`
      : 'TrueNAS has not reported a state',
    tone: 'warning',
  };
};

export const createTrueNASStaleNowReader = <T,>(
  items: () => readonly T[],
  getResource: (item: T) => Resource = (item) => item as Resource,
): (() => () => number | undefined) => {
  const hasLiveStaleAge = createMemo(() =>
    items().some(
      (item) => typeof getTrueNASStaleNotice(getResource(item))?.lastReadingMs === 'number',
    ),
  );
  return createMemo<() => number | undefined>(() =>
    hasLiveStaleAge() ? useRelativeTimeNow() : () => undefined,
  );
};

export type TrueNASInventoryFreshnessKind = 'services' | 'apps' | 'vms' | 'shares';

const TRUENAS_INVENTORY_FRESHNESS_COPY: Record<
  TrueNASInventoryFreshnessKind,
  readonly [noun: string, fields: string]
> = {
  services: ['service', 'service states, boot settings, and process details'],
  apps: ['app', 'app states, resource usage, container counts, and update indicators'],
  vms: ['VM', 'VM states and configuration details'],
  shares: ['share', 'share states, paths, access settings, and client rules'],
};

function TrueNASFreshnessDetail(props: { items: readonly StaleSourceItem[]; testId: string }) {
  const now = useRelativeTimeNow();
  const detail = () =>
    describeStaleSourceItems(props.items, now(), {
      sourceLabel: 'TrueNAS',
      moreNoun: ['more system', 'more systems'],
    });
  return (
    <Show when={detail()}>
      {(text) => (
        <p class="mt-1 text-xs font-medium leading-5" aria-live="off" data-testid={props.testId}>
          {text()}
        </p>
      )}
    </Show>
  );
}

export function TrueNASFreshnessNotices(props: {
  kind: TrueNASInventoryFreshnessKind;
  freshness: PartitionedTrueNASWarningSystems;
}) {
  const copy = () => TRUENAS_INVENTORY_FRESHNESS_COPY[props.kind];
  const renderBanner = (
    items: () => readonly StaleSourceItem[],
    bucket: 'collection' | 'stale',
  ) => (
    <Show when={items().length > 0}>
      <DisclosureNotice
        tone="warning"
        role="status"
        data-testid={`truenas-${props.kind}-${bucket}-notice`}
        headline={
          bucket === 'collection'
            ? `Some TrueNAS ${copy()[0]} collections failed.`
            : `Some TrueNAS ${copy()[0]} readings are stale.`
        }
      >
        {`Affected ${copy()[1]} reflect the last successful TrueNAS poll${
          bucket === 'collection'
            ? ` because Pulse could not refresh TrueNAS ${copy()[0]} data. Check the affected TrueNAS connections in Settings.`
            : ', not current conditions.'
        }`}
        <TrueNASFreshnessDetail
          items={items()}
          testId={`truenas-${props.kind}-${bucket}-notice-detail`}
        />
      </DisclosureNotice>
    </Show>
  );
  return (
    <>
      {renderBanner(() => props.freshness.collectionFailed, 'collection')}
      {renderBanner(() => props.freshness.stale, 'stale')}
    </>
  );
}

export function TrueNASStateNoteDetails(props: {
  note: TrueNASStateNote | null;
  labelClass: string;
  label: string;
  title?: string;
  dataAttr: 'service' | 'vm' | 'share';
  shareVariant?: StatusIndicatorVariant;
}) {
  return (
    <div
      class="inline-flex max-w-full min-w-0 items-center gap-1.5"
      title={props.title ?? props.note?.full}
      data-truenas-service-state-note={props.dataAttr === 'service' ? props.note?.tone : undefined}
      data-truenas-vm-state-note={props.dataAttr === 'vm' ? props.note?.tone : undefined}
      data-truenas-share-state={props.dataAttr === 'share' ? props.shareVariant : undefined}
    >
      <span class={props.labelClass}>{props.label}</span>
      <Show when={props.note?.short}>
        {(short) => (
          <span
            class={`min-w-0 truncate text-[11px] font-medium ${getPlatformStatusTextToneClass(props.note!.tone)}`}
          >
            {short()}
          </span>
        )}
      </Show>
      <Show when={props.note}>{(current) => <span class="sr-only">{current().full}</span>}</Show>
    </div>
  );
}

export function TrueNASPhoneStateNote(props: {
  note: TrueNASStateNote | null;
  stateLabel: string;
  dataAttr: 'service' | 'vm';
}) {
  const tone = () => (props.note ? props.note.tone : 'none');
  return (
    <span
      class={`platform-table-phone-only-inline text-[11px] ${getPlatformInlineStateClass(Boolean(props.note))} ${props.note ? getPlatformStatusTextToneClass(props.note.tone) : ''}`}
      data-truenas-service-state-phone={props.dataAttr === 'service' ? tone() : undefined}
      data-truenas-vm-state-phone={props.dataAttr === 'vm' ? tone() : undefined}
    >
      <span class="min-w-0 truncate">
        {[props.stateLabel, props.note?.short].filter(Boolean).join(' · ')}
      </span>
    </span>
  );
}

type TrueNASCommonTableProps = {
  emptyIcon: JSX.Element;
  emptyTitle: string;
  emptyDescription: string;
  showToolbar?: boolean;
};

export function TrueNASStaleBadge(props: {
  notice: TrueNASStaleNotice | null;
  attr: 'system' | 'storage' | 'protection';
}) {
  return (
    <Show when={props.notice}>
      {(notice) => (
        <span
          class="block text-[10px] leading-tight font-medium text-amber-800 dark:text-amber-300"
          title={notice().detail}
          data-truenas-system-stale={props.attr === 'system' ? 'true' : undefined}
          data-truenas-storage-stale={props.attr === 'storage' ? 'true' : undefined}
          data-truenas-protection-stale-cue={props.attr === 'protection' ? 'true' : undefined}
        >
          {/* The age wraps below the label rather than being clipped, so a
              narrow phone name column still shows how old the reading is. */}
          <Show when={notice().age} fallback={<span class="block truncate">{notice().badge}</span>}>
            {(age) => (
              <span class="flex flex-wrap items-baseline gap-x-1">
                <span class="min-w-0 truncate">
                  <PlatformResponsiveTableLabel
                    compact={getTrueNASStaleCompactLabel(notice())}
                    full={notice().badge}
                  />
                </span>{' '}
                <span class="shrink-0 whitespace-nowrap">· {age()}</span>
              </span>
            )}
          </Show>
        </span>
      )}
    </Show>
  );
}

export const getTrueNASMemoryPercentSortValue = (resource: Resource): number | null => {
  const total = getPlatformTableFiniteMetric(resource.memory?.total) ?? 0;
  if (total > 0) return ((getPlatformTableFiniteMetric(resource.memory?.used) ?? 0) / total) * 100;
  return getPlatformTableFiniteMetric(resource.memory?.current) ?? null;
};

export const getTrueNASMemoryDisplay = (resource: Resource) => {
  const total = getPlatformTableFiniteMetric(resource.memory?.total) ?? 0;
  const used = getPlatformTableFiniteMetric(resource.memory?.used) ?? 0;
  const percentOnly =
    total > 0 ? undefined : getPlatformTableFiniteMetric(resource.memory?.current);
  return { total, used, percentOnly, hasMetric: total > 0 || percentOnly !== undefined };
};

export function TrueNASRowLead<T extends { id: string }>(props: {
  item: T;
  drawer: PlatformResourceDetailState;
  label: string;
  variant: StatusIndicatorVariant;
  dotTitle: string;
  dotAriaLabel?: string;
  dotAriaHidden?: boolean;
  pulse?: boolean;
  class?: string;
  indentDepth?: number;
  children: JSX.Element;
}) {
  return (
    <div
      class={`flex min-w-0 items-center gap-2 ${props.class ?? ''}`}
      data-truenas-storage-indent-depth={props.indentDepth}
    >
      <PlatformResourceDetailToggleButton
        expanded={props.drawer.isExpanded(props.item)}
        resourceLabel={props.label}
        controlsId={props.drawer.detailRowId(props.item)}
        onToggle={() => props.drawer.toggle(props.item)}
      />
      <StatusDot
        size="sm"
        variant={props.variant}
        pulse={props.pulse}
        title={props.dotTitle}
        ariaLabel={props.dotAriaLabel}
        ariaHidden={props.dotAriaHidden}
      />
      {props.children}
    </div>
  );
}

export function TrueNASResourceDetailRow(props: {
  resource: Resource;
  indicator: StatusIndicator;
  drawer: PlatformResourceDetailState;
  colSpan: number;
  resolveResourceLabel: (resourceId: string) => string | undefined;
}) {
  return (
    <PlatformResourceDetailTableRow
      resource={props.resource}
      statusIndicator={props.indicator}
      open={props.drawer.isExpanded(props.resource)}
      detailRowId={props.drawer.detailRowId(props.resource)}
      colSpan={props.colSpan}
      resolveResourceLabel={props.resolveResourceLabel}
      onClose={() => props.drawer.close(props.resource)}
    />
  );
}

type TrueNASTableFilterState<TStatus extends string> = {
  search: () => string;
  setSearch: (value: string) => void;
  searchSuggestions: Parameters<typeof PlatformTableToolbar>[0]['searchSuggestions'];
  status: () => TStatus;
  setStatus: (value: TStatus) => void;
  filtered: () => readonly unknown[];
  countForStatus: (value: TStatus) => number;
  visible: () => number;
  total: () => number;
  hasActiveFilters?: () => boolean;
  resetFilters?: () => void;
};

export function TrueNASTableFrame<TStatus extends string>(props: {
  hasItems: boolean;
  tableState: TrueNASTableFilterState<TStatus>;
  common: TrueNASCommonTableProps;
  filteredEmptyTitle?: string;
  filteredEmptyDescription?: string;
  searchPlaceholder: string;
  statusOptions: PlatformTableFilterOption<TStatus>[];
  countForStatus?: (value: TStatus) => number;
  precounted?: boolean;
  filters?: FilterDef[];
  rowNoun: string;
  hasActiveFilters?: boolean;
  onResetFilters?: () => void;
  notice?: JSX.Element;
  freshnessKind?: TrueNASInventoryFreshnessKind;
  freshness?: PartitionedTrueNASWarningSystems;
  title: string;
  actions?: JSX.Element;
  tableClass: string;
  header: JSX.Element;
  body: JSX.Element;
}) {
  const noun = () => props.rowNoun;
  // The toolbar also reads these options on click. An inline JSX conditional
  // would create a Solid memo outside the component owner on every selection.
  const statusOptions = () =>
    props.precounted
      ? props.statusOptions
      : withPlatformStatusCounts(
          props.statusOptions,
          props.countForStatus ?? props.tableState.countForStatus,
        );
  const hasActiveFilters = () =>
    props.hasActiveFilters ?? props.tableState.hasActiveFilters?.() ?? false;
  const resetFilters = () => {
    if (props.onResetFilters) {
      props.onResetFilters();
      return;
    }
    props.tableState.resetFilters?.();
  };
  const canResetFilters = () => Boolean(props.onResetFilters || props.tableState.resetFilters);
  return (
    <Show
      when={props.hasItems}
      fallback={
        <PlatformTableEmptyState
          icon={props.common.emptyIcon}
          title={props.common.emptyTitle}
          description={props.common.emptyDescription}
        />
      }
    >
      <div class="space-y-3">
        {props.notice}
        <Show when={props.freshnessKind && props.freshness}>
          <TrueNASFreshnessNotices kind={props.freshnessKind!} freshness={props.freshness!} />
        </Show>
        <Show when={props.common.showToolbar !== false}>
          <PlatformTableToolbar
            search={props.tableState.search}
            onSearchChange={props.tableState.setSearch}
            searchPlaceholder={props.searchPlaceholder}
            searchSuggestions={props.tableState.searchSuggestions}
            status={props.tableState.status()}
            onStatusChange={props.tableState.setStatus}
            statusOptions={statusOptions()}
            filters={props.filters}
            visible={props.tableState.visible()}
            total={props.tableState.total()}
            rowNoun={noun()}
            hasActiveFilters={hasActiveFilters()}
            onResetFilters={canResetFilters() ? resetFilters : undefined}
          />
        </Show>

        <Show
          when={props.tableState.filtered().length > 0}
          fallback={
            <PlatformTableEmptyState
              icon={props.common.emptyIcon}
              title={props.filteredEmptyTitle ?? `No ${noun()} match current filters`}
              description={
                props.filteredEmptyDescription ??
                `Adjust the search or status filter to see more TrueNAS ${noun()}.`
              }
              actions={
                <Show when={canResetFilters()}>
                  <Button variant="secondary" size="sm" onClick={resetFilters}>
                    Reset filters
                  </Button>
                </Show>
              }
            />
          }
        >
          <PlatformTableShell
            title={props.title}
            actions={props.actions}
            tableClass={props.tableClass}
            header={props.header}
            body={props.body}
          />
        </Show>
      </div>
    </Show>
  );
}
