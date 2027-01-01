import { Show, createMemo, type Component } from 'solid-js';
import { filterChipStatusDot } from '@/components/shared/FilterBar';
import { TableCell, TableRow } from '@/components/shared/Table';
import {
  PlatformWindowedRows,
  PlatformResponsiveTableLabel,
  PlatformSortableTableHead,
  PlatformTableEmptyState,
  PlatformTableResetFiltersButton,
  PlatformTableToolbar,
  createPlatformTableFilterState,
  createPlatformTableSortState,
  getPlatformTableCellClassForKind,
  type PlatformTableFilterOption,
  PlatformTableShell,
  type PlatformTableSortValue,
  withPlatformStatusCounts,
} from '@/features/platformPage/sharedPlatformPage';
import {
  PlatformResourceDetailToggleButton,
  PlatformResourceDetailTableRow,
  createPlatformResourceDetailState,
  createPlatformResourceLabelResolver,
  getPlatformResourceDetailRowClass,
} from '@/features/platformPage/PlatformResourceDetailTableRow';
import {
  DockerResourceNameCell,
  DockerStaleDataCue,
  DockerStaleReadingsNotice,
  DockerStaleSourcesBanner,
  dockerByteValue,
  dockerResourceName,
  type DockerNativeTableProps,
  useDockerResourceFilter,
} from './DockerNativeTableShared';
import { dockerHostSortValue, useDockerHostIdentities } from './dockerHostIdentity';
import { DockerSplitText } from './DockerSplitText';
import { applyDockerSourceFreshness, getDockerStaleNotice } from './dockerPageModel';

type DockerImageFilter = 'all' | 'updates' | 'in-use' | 'unused';

const DOCKER_IMAGE_FILTER_OPTIONS: PlatformTableFilterOption<DockerImageFilter>[] = [
  { value: 'all', label: 'All' },
  {
    value: 'updates',
    label: 'Updates',
    tone: 'warning',
    leading: filterChipStatusDot('bg-amber-500'),
  },
  {
    value: 'in-use',
    label: 'In use',
    tone: 'success',
    leading: filterChipStatusDot('bg-emerald-500'),
  },
  {
    value: 'unused',
    label: 'Unused',
    leading: filterChipStatusDot('bg-slate-400'),
  },
];
import {
  getDockerImageOperationalPresentation,
  type DockerImageUpdateTone,
} from './dockerImagePresentation';
import type { Resource } from '@/types/resource';
import { getSimpleStatusIndicator } from '@/utils/status';
import { useDockerImageRemoval } from './useDockerImageRemoval';

const updateToneClass: Record<DockerImageUpdateTone, string> = {
  danger: 'bg-red-100 text-red-700 dark:bg-red-950/40 dark:text-red-300',
  warning: 'bg-amber-100 text-amber-700 dark:bg-amber-950/40 dark:text-amber-300',
  success: 'bg-emerald-100 text-emerald-700 dark:bg-emerald-950/40 dark:text-emerald-300',
  muted: 'bg-surface-hover text-muted',
};

const DOCKER_IMAGE_SORT_KEYS = ['image', 'host', 'usedBy', 'size', 'update'] as const;

// The Host column follows the table width, while the name cell stacks by
// viewport. Leave room for the image and freshness cue in a narrow pane.
const IMAGE_HOST_LAYOUT = [
  '[&_:has(>.platform-table-phone-only-inline)]:flex-wrap',
  '[&_:has(>.platform-table-phone-only-inline)]:gap-y-0.5',
  '[&_[data-docker-stale]]:whitespace-normal',
].join(' ');

type DockerImageSortKey = (typeof DOCKER_IMAGE_SORT_KEYS)[number];

export const DockerImagesTable: Component<
  DockerNativeTableProps & {
    relatedContainers?: Resource[];
    onImageRemovalSettled?: () => void | Promise<void>;
  }
> = (props) => {
  const removal = useDockerImageRemoval({
    images: () => props.resources,
    onSettled: () => props.onImageRemovalSettled?.(),
  });
  const images = createMemo(() => props.resources.filter((image) => !removal.isRemoved(image)));
  const hostIdentities = useDockerHostIdentities();
  const filterResources = useDockerResourceFilter();
  const filterImages = (
    resources: Resource[],
    search: string,
    filter: DockerImageFilter,
  ): Resource[] => {
    const matchingSearch = filterResources(resources, search, 'all');
    if (filter === 'all') return matchingSearch;
    const containers = props.relatedContainers ?? [];
    return matchingSearch.filter((resource) => {
      const presentation = getDockerImageOperationalPresentation(resource, containers);
      if (filter === 'updates') {
        return presentation.updateTone === 'warning' || presentation.updateTone === 'danger';
      }
      if (filter === 'in-use') return presentation.consumerCount > 0;
      return presentation.consumerCount === 0;
    });
  };
  const tableState = createPlatformTableFilterState({
    resources: images,
    initialStatus: 'all' as DockerImageFilter,
    filter: filterImages,
  });
  const drawer = createPlatformResourceDetailState({ idPrefix: 'docker-image-drawer' });
  const resolveResourceLabel = createPlatformResourceLabelResolver(images);
  const sort = createPlatformTableSortState({
    storageKey: 'dockerImages',
    sortKeys: DOCKER_IMAGE_SORT_KEYS,
    descendingFirst: ['size'],
  });
  // Closure rather than a module-level accessor: the operational columns
  // (Used by / Update check) derive from props.relatedContainers.
  const getImageSortValue = (
    resource: Resource,
    key: DockerImageSortKey,
  ): PlatformTableSortValue => {
    switch (key) {
      case 'image':
        return dockerResourceName(resource);
      case 'host':
        return dockerHostSortValue(resource, hostIdentities());
      case 'usedBy': {
        const summary = getDockerImageOperationalPresentation(
          resource,
          props.relatedContainers ?? [],
        ).consumerSummary;
        return summary && summary !== '—' ? summary : null;
      }
      case 'size':
        return typeof resource.docker?.sizeBytes === 'number' && resource.docker.sizeBytes > 0
          ? resource.docker.sizeBytes
          : null;
      case 'update':
        return getDockerImageOperationalPresentation(resource, props.relatedContainers ?? [])
          .updateLabel;
      default:
        key satisfies never;
        return null;
    }
  };
  const sortedRows = createMemo(() => sort.sortRows(tableState.filtered(), getImageSortValue));
  // Compare all filtered copies, even outside the rendered window. For names
  // on different hosts, only their common prefix can safely give way first.
  const sharedHostPrefixes = createMemo(() => {
    const firstHost = new Map<string, string>();
    const prefixes = new Map<string, string>();
    const identities = hostIdentities();
    for (const image of tableState.filtered()) {
      const name = dockerResourceName(image);
      const host = identities.labelFor(image);
      const first = firstHost.get(name);
      if (first === undefined) {
        firstHost.set(name, host);
      } else if (first !== host) {
        const prefix = prefixes.get(name) ?? first;
        let end = 0;
        for (const char of prefix) {
          if (!host.startsWith(char, end)) break;
          end += char.length;
        }
        prefixes.set(name, prefix.slice(0, end));
      }
    }
    return prefixes;
  });

  return (
    <Show
      when={images().length > 0 || removal.isReviewing()}
      fallback={
        <PlatformTableEmptyState
          icon={props.emptyIcon}
          title={props.emptyTitle}
          description={props.emptyDescription}
        />
      }
    >
      <div class="space-y-3">
        <removal.ReviewDialog />
        <Show when={props.showToolbar !== false}>
          <PlatformTableToolbar
            search={tableState.search}
            onSearchChange={tableState.setSearch}
            searchPlaceholder="Search image, host, or update state"
            searchSuggestions={tableState.searchSuggestions}
            status={tableState.status()}
            onStatusChange={tableState.setStatus}
            statusOptions={withPlatformStatusCounts(
              DOCKER_IMAGE_FILTER_OPTIONS,
              tableState.countForStatus,
            )}
            visible={tableState.visible()}
            total={tableState.total()}
            rowNoun="images"
            hasActiveFilters={tableState.hasActiveFilters()}
            onResetFilters={tableState.resetFilters}
          />
        </Show>

        <Show
          when={tableState.filtered().length > 0}
          fallback={
            <PlatformTableEmptyState
              icon={props.emptyIcon}
              title="No images match current filters"
              description="Adjust the search or status filter to see more Docker images."
              actions={<PlatformTableResetFiltersButton onReset={tableState.resetFilters} />}
            />
          }
        >
          <DockerStaleSourcesBanner
            resources={tableState.filtered()}
            collectionHeading="Some Docker image collections failed."
            heading="Some Docker image readings are stale."
            body="Image inventory, container usage, and update-check figures reflect the last successful Docker report, not current conditions."
            affectedNoun={['image', 'images']}
            testId="docker-images-stale-banner"
            collectionTestId="docker-images-collection-error-banner"
          />
          <PlatformTableShell
            title={props.title ?? 'Images'}
            tableClass="min-w-full table-fixed text-xs md:min-w-[880px]"
            header={
              <>
                {/*
                    The Update check badge needs about 122px with its cell
                    padding ("Update available", "Managed by Pulse"). An
                    equal tablet-band share gave it 100px at 600px, and 16%
                    at md gave it 111px at 768px, so the label was cut off.
                    Size values are short, so the band takes the extra room
                    from Size, and md takes a point each from Host, Used by
                    and Size, which had room to spare there.
                  */}
                <PlatformSortableTableHead
                  kind="name"
                  sort={sort}
                  sortKey="image"
                  class="platform-table-mobile-w-30 md:w-[30%]"
                  bandWidth={30}
                >
                  Image
                </PlatformSortableTableHead>
                <PlatformSortableTableHead
                  kind="text"
                  sort={sort}
                  sortKey="host"
                  class="platform-table-phone-hidden md:w-[17%]"
                  bandWidth={17.5}
                >
                  Host
                </PlatformSortableTableHead>
                <PlatformSortableTableHead
                  kind="text"
                  sort={sort}
                  sortKey="usedBy"
                  class="platform-table-phone-hidden md:w-[23%]"
                  bandWidth={17.5}
                >
                  Used by
                </PlatformSortableTableHead>
                <PlatformSortableTableHead
                  kind="numeric-value"
                  sort={sort}
                  sortKey="size"
                  class="platform-table-mobile-w-20 md:w-[11%]"
                  bandWidth={12}
                >
                  Size
                </PlatformSortableTableHead>
                <PlatformSortableTableHead
                  kind="badge"
                  sort={sort}
                  sortKey="update"
                  class="platform-table-mobile-w-25 md:w-[19%]"
                  bandWidth={23}
                >
                  <PlatformResponsiveTableLabel compact="Update" full="Update check" />
                </PlatformSortableTableHead>
              </>
            }
            body={
              <>
                <PlatformWindowedRows items={sortedRows} estimatedRowHeight={32}>
                  {(resource) => {
                    const operational = () =>
                      getDockerImageOperationalPresentation(
                        resource,
                        props.relatedContainers ?? [],
                      );
                    const staleNotice = () => getDockerStaleNotice(resource);
                    const indicator = () =>
                      applyDockerSourceFreshness(
                        resource,
                        getSimpleStatusIndicator(resource.status),
                      );
                    const updateBadgeTone = (): DockerImageUpdateTone => {
                      const tone = operational().updateTone;
                      return staleNotice() && tone === 'success' ? 'muted' : tone;
                    };
                    const updateBadgeTitle = () => {
                      const stale = staleNotice();
                      return stale
                        ? `${operational().updateDetail} ${stale.detail}`
                        : operational().updateDetail;
                    };
                    const sizeText = () => dockerByteValue(resource.docker?.sizeBytes);
                    const hasSize = () => sizeText() !== '—';
                    const consumerTitle = () => {
                      const stale = staleNotice();
                      return stale
                        ? `${operational().consumerSummary} — ${stale.detail}`
                        : operational().consumerSummary;
                    };
                    const detailRowId = () => drawer.detailRowId(resource);
                    const isExpanded = () => drawer.isExpanded(resource);
                    const hostLabel = () => hostIdentities().labelFor(resource);
                    const hostPrefix = () => sharedHostPrefixes().get(dockerResourceName(resource));
                    const hostHint = createMemo(() =>
                      hostPrefix() !== undefined
                        ? dockerHostSortValue(resource, hostIdentities())
                        : null,
                    );
                    const actionLabel = () => {
                      const name = dockerResourceName(resource);
                      const host = hostHint();
                      return host ? `${name} on ${host}` : name;
                    };
                    return (
                      <>
                        <TableRow
                          class={`${getPlatformResourceDetailRowClass(isExpanded())} text-[11px] sm:text-xs ${hostHint() ? IMAGE_HOST_LAYOUT : ''}`}
                          data-docker-image-row={resource.id}
                          onClick={() => drawer.toggle(resource)}
                        >
                          <DockerResourceNameCell
                            resource={resource}
                            indicator={indicator()}
                            imageReference
                            detail={
                              <>
                                <Show when={hostHint()}>
                                  {(host) => (
                                    <span class="platform-table-phone-only-inline max-w-full text-[10px] leading-tight whitespace-normal text-muted wrap-anywhere">
                                      {host()}
                                    </span>
                                  )}
                                </Show>
                                <DockerStaleDataCue notice={staleNotice()} scope="image" />
                              </>
                            }
                            stackDetailOnMobile={Boolean(hostHint() || staleNotice())}
                            detailToggle={
                              <PlatformResourceDetailToggleButton
                                expanded={isExpanded()}
                                resourceLabel={actionLabel()}
                                controlsId={detailRowId()}
                                onToggle={() => drawer.toggle(resource)}
                              />
                            }
                          />
                          <TableCell
                            class={`${getPlatformTableCellClassForKind('text')} text-base-content platform-table-phone-hidden`}
                            aria-label={hostHint() ?? undefined}
                          >
                            <Show when={hostPrefix()} fallback={hostLabel()}>
                              {(prefix) => (
                                <DockerSplitText
                                  class="[&>span]:whitespace-pre"
                                  text={hostLabel()}
                                  parts={{
                                    head: prefix(),
                                    tail: hostLabel().slice(prefix().length),
                                  }}
                                />
                              )}
                            </Show>
                          </TableCell>
                          <TableCell
                            class={`${getPlatformTableCellClassForKind('text')} text-base-content platform-table-phone-hidden`}
                          >
                            <div class="flex items-center justify-between gap-2">
                              <span
                                class={`block truncate min-w-0${staleNotice() ? ' opacity-50' : ''}`}
                                title={consumerTitle()}
                                data-consumers-reading={staleNotice() ? 'last-known' : 'current'}
                              >
                                {operational().consumerSummary}
                                <Show when={staleNotice()}>
                                  <span class="sr-only">, last known</span>
                                </Show>
                              </span>
                              <removal.RemoveButton
                                image={resource}
                                label={actionLabel()}
                                iconOnly
                              />
                            </div>
                          </TableCell>
                          <TableCell
                            class={`${getPlatformTableCellClassForKind('numeric-value')} text-base-content`}
                          >
                            <Show when={hasSize()} fallback="—">
                              <span
                                class={staleNotice() ? 'opacity-50' : undefined}
                                title={staleNotice()?.detail}
                                data-size-reading={staleNotice() ? 'last-known' : 'current'}
                              >
                                {sizeText()}
                                <Show when={staleNotice()}>
                                  <span class="sr-only">, last known</span>
                                </Show>
                              </span>
                            </Show>
                          </TableCell>
                          <TableCell class={getPlatformTableCellClassForKind('badge')}>
                            <Show
                              when={operational().updateTone === 'danger'}
                              fallback={
                                <span
                                  class={`inline-flex min-h-5 max-w-full items-center rounded-full px-2 py-0.5 text-[10px] leading-tight font-medium text-balance whitespace-normal ${updateToneClass[updateBadgeTone()]}${staleNotice() ? ' opacity-50' : ''}`}
                                  title={updateBadgeTitle()}
                                  data-docker-image-update-tone={updateBadgeTone()}
                                  data-update-reading={staleNotice() ? 'last-known' : 'current'}
                                >
                                  {operational().updateLabel}
                                  <Show when={staleNotice()}>
                                    <span class="sr-only">, last known</span>
                                  </Show>
                                </span>
                              }
                            >
                              <button
                                type="button"
                                class={`inline-flex min-h-9 max-w-full items-center rounded-full px-2 py-0.5 text-[10px] font-medium underline decoration-dotted underline-offset-2 focus-visible:outline-hidden focus-visible:ring-2 focus-visible:ring-sky-400/70 sm:min-h-0 ${updateToneClass[operational().updateTone]}`}
                                aria-label={`Check failed for ${actionLabel()}. Details`}
                                aria-expanded={isExpanded()}
                                aria-controls={detailRowId()}
                                title={updateBadgeTitle()}
                                data-update-reading={staleNotice() ? 'last-known' : 'current'}
                                onClick={(event) => {
                                  event.stopPropagation();
                                  drawer.toggle(resource);
                                }}
                              >
                                {operational().updateLabel}
                              </button>
                            </Show>
                          </TableCell>
                        </TableRow>
                        <PlatformResourceDetailTableRow
                          resource={resource}
                          statusIndicator={indicator()}
                          open={isExpanded()}
                          detailRowId={detailRowId()}
                          colSpan={5}
                          resolveResourceLabel={resolveResourceLabel}
                          context={
                            <>
                              <DockerStaleReadingsNotice notice={staleNotice()} class="mb-3" />
                              <removal.RemoveButton image={resource} label={actionLabel()} />
                            </>
                          }
                          onClose={() => drawer.close(resource)}
                        />
                      </>
                    );
                  }}
                </PlatformWindowedRows>
              </>
            }
          />
        </Show>
      </div>
    </Show>
  );
};
