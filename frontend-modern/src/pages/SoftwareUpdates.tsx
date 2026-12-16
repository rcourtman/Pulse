import { For, Match, Show, Switch, createMemo, createSignal } from 'solid-js';
import { useResources } from '@/hooks/useResources';
import { StatusDot } from '@/components/shared/StatusDot';
import { Card } from '@/components/shared/Card';
import { PageHeader } from '@/components/shared/PageHeader';
import { FilterButtonGroup } from '@/components/shared/FilterButtonGroup';
import { SearchField } from '@/components/shared/SearchField';
import { AptPermission } from '@/components/AptChecks';
import { TableCard } from '@/components/shared/TableCard';
import { useRelativeTimeNow } from '@/utils/relativeTimeClock';
import {
  bucketFor,
  groupUpdates,
  matchesUpdate,
  primarySections,
  coverageSections,
  softwareUpdateRows,
  type Bucket,
  type Section,
  type UpdateRow,
} from '@/features/softwareUpdates/model';
import { UpdateGroup } from '@/features/softwareUpdates/UpdateGroup';

type Filter = Bucket | 'all' | 'reboot';
const filters = [
  ['all', 'All', 'All', ''],
  ['pending', 'Updates available', 'Updates', 'info'],
  ['reported', 'No updates reported', 'None reported', 'success'],
  ['unknown', 'Needs checking', 'Needs checking', 'warning'],
  ['excluded', 'Off or excluded', 'Excluded', 'muted'],
  ['reboot', 'Restart required', 'Restart', ''],
] as const;

function includes(row: UpdateRow, key: Filter) {
  if (key === 'all') return true;
  return key === 'reboot' ? row.reboot : bucketFor(row) === key;
}

export default function SoftwareUpdates() {
  const { resources, loading, error, refetch } = useResources(undefined, { retainReadError: true });
  const now = useRelativeTimeNow();
  const [filter, setFilter] = createSignal<Filter>('all');
  const [search, setSearch] = createSignal('');
  const [expanded, setExpanded] = createSignal<string>();
  const [collapsed, setCollapsed] = createSignal(new Map<Section, boolean>());
  const rows = createMemo(() => softwareUpdateRows(resources(), now()));
  const byId = createMemo(() => new Map(rows().map((row) => [row.id, row] as const)));
  const query = createMemo(() => search().trim().toLowerCase());
  const searched = createMemo(() => rows().filter((row) => matchesUpdate(row, query())));
  const count = (key: Filter) => searched().filter((row) => includes(row, key)).length;
  const groups = createMemo(() =>
    groupUpdates(searched().filter((row) => includes(row, filter()))),
  );
  const partial = () =>
    rows().some((row) =>
      row.checks.some(
        (check) =>
          check.source !== 'Image registry' &&
          (check.count ?? 0) >
            (row.checks.find((source) => source.source === 'APT')?.packages?.length ?? 0),
      ),
    );
  function select(key: Filter, value = search()) {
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
      filtered={!!query() || filter() !== 'all'}
      collapsed={collapsed().get(section)}
      onCollapse={(value) => setCollapsed((prev) => new Map(prev).set(section, value))}
      expanded={expanded()}
      onExpand={setExpanded}
    />
  );
  return (
    <section class="space-y-3 text-base-content" aria-label="Software updates">
      <PageHeader title="Software updates" class="sr-only" updateDocumentTitle={false} />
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
          <p role="status">No machines or containers to check yet.</p>
        </Match>
        <Match when={rows().length}>
          <Card padding="sm" class="space-y-2">
            <SearchField
              role="searchbox"
              title="Search systems, packages or images"
              placeholder="Search systems, packages or images"
              value={search()}
              class="w-full"
              clearOnFocusedEscape
              onChange={(value) => select(filter(), value)}
            />
            <div class="flex flex-wrap items-center justify-between gap-2">
              <FilterButtonGroup<Filter>
                ariaLabel="Filter checks"
                variant="compact"
                class="max-w-full flex-wrap"
                value={filter()}
                onChange={(key) => select(key === filter() ? 'all' : key)}
                options={filters.map(([value, label, compactLabel, tone]) => {
                  const total = count(value);
                  return {
                    value,
                    label,
                    compactLabel,
                    count: total,
                    ariaLabel: label + ' ' + total,
                    leading: tone ? <StatusDot variant={tone} size="xs" /> : undefined,
                  };
                })}
              />
              <Show when={filter() !== 'all' || query()}>
                <button
                  type="button"
                  class="rounded-md px-2 py-1 text-xs font-medium text-muted hover:bg-surface-hover hover:text-base-content"
                  onClick={() => select('all', '')}
                >
                  Clear filters
                </button>
              </Show>
            </div>
          </Card>
          <p class="text-xs text-muted">
            APT counts need a check and list refresh within 24 hours. Some repositories may still be
            out of date. Security fixes are not classified.
          </p>
          <Show when={query() && partial()}>
            <p class="text-xs text-muted">
              Package search covers reported names only. Some lists are incomplete.
            </p>
          </Show>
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
        </Match>
      </Switch>
      <AptPermission>
        <p>
          With APT checks enabled, development agents check local package list names, sizes and
          refresh times. Pulse and configured observers receive the recorded refresh time or a
          reason it could not be verified. This check never refreshes the lists.
        </p>
      </AptPermission>
    </section>
  );
}
