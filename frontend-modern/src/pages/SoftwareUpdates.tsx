import { A } from '@solidjs/router';
import { For, Match, Show, Switch, createMemo, createSignal } from 'solid-js';
import { useResources } from '@/hooks/useResources';
import { UpdateCoverage } from '@/features/softwareUpdates/UpdateCoverage';
import { FilterActionButton } from '@/components/shared/FilterToolbar';
import { Card } from '@/components/shared/Card';
import { FeaturePreviewTag } from '@/components/FeatureRelease';
import { PageHeader } from '@/components/shared/PageHeader';
import RotateCcw from 'lucide-solid/icons/rotate-ccw';
import ShieldAlert from 'lucide-solid/icons/shield-alert';
import { SearchField } from '@/components/shared/SearchField';
import { EmptyState } from '@/components/shared/EmptyState';
import { SoftwareUpdatesIntroduction } from '@/features/softwareUpdates/SoftwareUpdatesIntroduction';
import { UpdateSetup } from '@/features/softwareUpdates/UpdateSetup';
import { TableCard } from '@/components/shared/TableCard';
import { patrolUpdatesStore } from '@/stores/patrolUpdates';
import { rescueFocus } from '@/utils/focusRescue';
import { useRelativeTimeNow } from '@/utils/relativeTimeClock';
import {
  matchesCoverage,
  updateCoverage,
  groupUpdates,
  matchesUpdate,
  primarySections,
  coverageSections,
  softwareUpdateRows,
  updatesHeadline,
  updatesPageFor,
  type UpdateRow,
  type CoverageFilter,
  type Section,
  type UpdatesPage,
} from '@/features/softwareUpdates/model';
import { UpdateReviewProvider } from '@/features/softwareUpdates/UpdateReview';
import { UpdateGroup } from '@/features/softwareUpdates/UpdateGroup';
import { UpdateProgress } from '@/features/softwareUpdates/UpdateProgressTable';
import { SOFTWARE_UPDATES_PATH } from '@/routing/resourceLinks';

/** Every system, or as a section of a page only the systems that page is about. */
export default function SoftwareUpdates(props: { page?: UpdatesPage }) {
  const { resources, loading, error, refetch } = useResources(undefined, { retainReadError: true });
  const now = useRelativeTimeNow();
  patrolUpdatesStore.use();
  const [filter, setFilter] = createSignal<CoverageFilter>();
  const [search, setSearch] = createSignal('');
  const [expanded, setExpanded] = createSignal<string>();
  const [collapsed, setCollapsed] = createSignal(new Map<Section, boolean>());
  const inventory = createMemo(() => {
    if (props.page) return resources();
    // Match the unified resource loader's first record per ID before linking agents to guests.
    const seen = new Set<string>();
    return resources().filter(({ id }) => {
      if (!id || seen.has(id)) return false;
      seen.add(id);
      return true;
    });
  });
  const allRows = createMemo(() => softwareUpdateRows(inventory(), now()));
  const rows = createMemo(() =>
    props.page ? allRows().filter((row) => updatesPageFor(row) === props.page) : allRows(),
  );
  const elsewhere = () => allRows().length - rows().length;
  const byId = createMemo(() => new Map(rows().map((row) => [row.id, row] as const)));
  const query = createMemo(() => search().trim().toLowerCase());
  const searched = createMemo(() => rows().filter((row) => matchesUpdate(row, query())));
  const coverage = createMemo(() => updateCoverage(searched()));
  const setupKind = () => {
    const selected = filter();
    if (typeof selected === 'object') return selected.kind;
    const scope = searched().length ? searched() : rows();
    return scope.some((row) => row.kind === 'machines') ? 'machines' : 'images';
  };
  const visible = createMemo(() => searched().filter((row) => matchesCoverage(row, filter())));
  const groups = createMemo(() => groupUpdates(visible()));
  const hasAptCount = (row: UpdateRow) =>
    row.checks.some((check) => check.source === 'APT' && check.count !== undefined);
  const partial = () => {
    const selected = filter();
    if (typeof selected === 'object' && selected.kind === 'images') return false;
    return rows().some((row) =>
      row.checks.some(
        (check) =>
          check.source !== 'Image registry' &&
          (check.count ?? 0) >
            (row.checks.find(
              (source) => source.source === 'APT' && source.fromNode === check.fromNode,
            )?.packages?.length ?? 0),
      ),
    );
  };
  function select(key: CoverageFilter, value = search()) {
    setFilter(key);
    setSearch(value);
    setExpanded(undefined);
    setCollapsed(new Map());
  }
  const group = (section: Section) => (
    <UpdateGroup
      section={section}
      rows={groups().get(section) ?? []}
      byId={byId()}
      now={now()}
      query={query()}
      filtered={!!query() || !!filter()}
      collapsed={collapsed().get(section)}
      onCollapse={(value) => setCollapsed((prev) => new Map(prev).set(section, value))}
      expanded={expanded()}
      standalone={!props.page}
      onExpand={setExpanded}
    />
  );
  return (
    <section
      ref={rescueFocus}
      class="space-y-1 text-base-content sm:space-y-3"
      aria-label="Software updates"
    >
      <Show when={!props.page}>
        <PageHeader
          title="Software updates"
          titleMeta={<FeaturePreviewTag feature="softwareUpdates" />}
          class="max-sm:[&>div>div]:flex-wrap max-sm:[&>div>div]:gap-y-1"
        />
      </Show>
      <Switch>
        <Match when={error?.()}>
          <div role="alert">
            Unable to load software updates.{' '}
            <button
              type="button"
              class="underline"
              onClick={() => void refetch().catch(() => undefined)}
            >
              Try again
            </button>
          </div>
        </Match>
        <Match when={loading() && !rows().length}>
          <p role="status">Loading update checks…</p>
        </Match>
        <Match when={!rows().length}>
          <EmptyState
            headingLevel={2}
            title="No machines or containers to check yet."
            description="Connect a machine or container host to see updates. You can turn package checks on or off for each machine. Checks never install updates."
            actions={<UpdateSetup />}
          />
        </Match>
        <Match when={rows().length}>
          <UpdateReviewProvider>
            <div class="flex flex-wrap items-center gap-x-3 gap-y-1">
              <p
                class={props.page ? 'text-base' : 'text-sm font-medium sm:text-base'}
                data-testid="updates-headline"
              >
                {updatesHeadline(rows(), props.page)}
              </p>
              <Show when={props.page}>
                <FeaturePreviewTag feature="softwareUpdates" />
              </Show>
              <Show when={props.page && elsewhere()}>
                <A
                  href={SOFTWARE_UPDATES_PATH}
                  class="text-sm text-blue-700 hover:underline dark:text-blue-300"
                >
                  All software updates
                </A>
              </Show>
            </div>
            <Show when={!props.page}>
              <SoftwareUpdatesIntroduction rows={rows()} />
            </Show>
            <UpdateProgress
              standalone={!props.page}
              now={now()}
              query={query()}
              lists={(id) => !props.page || byId().has(id)}
            />
            <Card padding="sm" class="space-y-1 max-sm:p-1 sm:space-y-2">
              <div
                class="flex flex-wrap gap-1 sm:items-center sm:gap-2
                  max-sm:[&>button]:flex-[1_0_5rem] max-sm:[&>button]:justify-center
                  max-sm:[&>button]:p-1 max-sm:[&>button]:text-balance max-sm:[&>button>svg]:hidden"
              >
                <div class="w-full sm:min-w-80 sm:flex-1">
                  <SearchField
                    role="searchbox"
                    title="Search systems, packages or images"
                    placeholder="Search systems, packages or images"
                    value={search()}
                    class="w-full max-[22rem]:[&>svg]:hidden"
                    inputClass="max-sm:placeholder-shown:pr-2 max-sm:placeholder-shown:text-ellipsis max-[22rem]:pl-2"
                    clearOnFocusedEscape
                    onChange={(value) => select(filter(), value)}
                  />
                </div>
                <Show when={coverage().security || filter() === 'security'}>
                  <FilterActionButton
                    active={filter() === 'security'}
                    aria-pressed={filter() === 'security'}
                    onClick={() => select(filter() === 'security' ? undefined : 'security')}
                  >
                    <ShieldAlert class="size-3.5" aria-hidden="true" />
                    Security updates {coverage().security}
                  </FilterActionButton>
                </Show>
                <Show when={coverage().reboot || filter() === 'reboot'}>
                  <FilterActionButton
                    active={filter() === 'reboot'}
                    aria-pressed={filter() === 'reboot'}
                    onClick={() => select(filter() === 'reboot' ? undefined : 'reboot')}
                  >
                    <RotateCcw class="size-3.5" aria-hidden="true" />
                    Restart required {coverage().reboot}
                  </FilterActionButton>
                </Show>
                <Show when={filter() || query()}>
                  <FilterActionButton onClick={() => select(undefined, '')}>
                    Clear filters
                  </FilterActionButton>
                </Show>
                <UpdateSetup defaultKind={setupKind()} />
              </div>
              <UpdateCoverage coverage={coverage()} filter={filter()} onSelect={select} />
            </Card>
            <Show when={visible().some(hasAptCount)}>
              <p class="text-xs text-muted">
                APT counts use lists stored on each machine. “None reported” requires a refresh in
                the last 2 days.
              </p>
            </Show>
            <Show when={query() && partial()}>
              <p class="text-xs text-muted">
                Package search covers reported names only. Some lists are incomplete.
              </p>
            </Show>
            <p role="status" class="sr-only">
              {(filter() || query()) && visible().length
                ? `${visible().length} matching ${visible().length === 1 ? 'check' : 'checks'}`
                : ''}
            </p>
            <Show when={groups().size} fallback={<p role="status">No matching checks.</p>}>
              <For each={primarySections.filter((key) => groups().has(key))}>
                {(key) => <TableCard>{group(key)}</TableCard>}
              </For>
              <Show when={coverageSections.some((key) => groups().has(key))}>
                <TableCard class="divide-y divide-border">
                  <For each={coverageSections.filter((key) => groups().has(key))}>{group}</For>
                </TableCard>
              </Show>
            </Show>
          </UpdateReviewProvider>
        </Match>
      </Switch>
    </section>
  );
}
