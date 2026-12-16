import { For, Match, Show, Switch, createMemo, createSignal } from 'solid-js';
import ChevronRight from 'lucide-solid/icons/chevron-right';
import { useResources } from '@/hooks/useResources';
import { PageHeader } from '@/components/shared/PageHeader';
import { SearchField } from '@/components/shared/SearchField';
import { AptPermission } from '@/components/AptChecks';
import { formatRelativeTime } from '@/utils/format';
import { useRelativeTimeNow } from '@/utils/relativeTimeClock';
import {
  softwareUpdateRows,
  type UpdateCheck,
  type UpdateRow,
} from '@/features/softwareUpdates/model';

const filters = [
  ['all', 'All'],
  ['pending', 'Updates available'],
  ['reboot', 'Restart required'],
  ['unknown', 'Needs checking'],
] as const;
type Filter = (typeof filters)[number][0];

function status(row: UpdateRow, check: UpdateCheck) {
  if (row.conflict) return 'Reports disagree';
  if (check.problem) return check.problem;
  const source = row.checks.some((item) => item.problem) ? `${check.source} · ` : '';
  if (check.source === 'APT' && check.count === 0)
    return `${source}No updates found in local lists`;
  if (!check.count) return `${source}No updates reported`;
  return check.source === 'Image registry'
    ? 'Image update'
    : `${source}${check.count} ${check.count === 1 ? 'package' : 'packages'}`;
}

function CheckDetails(props: { check: UpdateCheck }) {
  const check = () => props.check;
  const omitted = () => (check().count ?? 0) - (check().packages?.length ?? 0);
  return (
    <section class="min-w-0 space-y-2 break-words text-sm">
      <h2 class="font-semibold">{check().source}</h2>
      <Show when={check().checkedAt}>
        {(when) => (
          <p class="text-muted">
            Checked{' '}
            <time dateTime={new Date(when()).toISOString()}>
              {new Date(when()).toLocaleString()}
            </time>
          </p>
        )}
      </Show>
      <Show
        when={check().problem}
        fallback={
          <Show
            when={check().source !== 'Image registry'}
            fallback={
              <p>
                {check().count
                  ? 'The registry reports a different image.'
                  : 'No image update reported.'}
              </p>
            }
          >
            <p>
              {check().count} pending {check().count === 1 ? 'package' : 'packages'} reported.
            </p>
          </Show>
        }
      >
        <p>{check().problem}</p>
      </Show>
      <Show when={check().source === 'APT' && check().count !== undefined}>
        <Show when={check().problem}>
          <p>
            The agent last reported {check().count} pending{' '}
            {check().count === 1 ? 'package' : 'packages'}.
          </p>
        </Show>
        <Show
          when={check().aptRefreshMarkerAt}
          fallback={
            <p class="text-muted">
              {check().metadataDetail ??
                'The agent could not confirm when the local package lists were refreshed.'}
            </p>
          }
        >
          {(when) => (
            <p class="text-muted">
              APT recorded a list refresh on{' '}
              <time dateTime={new Date(when()).toISOString()}>
                {new Date(when()).toLocaleString()}
              </time>
              . Some repositories may have failed to refresh.
            </p>
          )}
        </Show>
        <Show when={check().problem && !check().metadataDetail}>
          <p>Check the package lists on this machine before relying on this count.</p>
        </Show>
      </Show>
      <Show when={check().image}>
        <p class="[overflow-wrap:anywhere]">{check().image}</p>
      </Show>
      <Show when={check().installed}>
        <p class="[overflow-wrap:anywhere]">
          Installed digest <code>{check().installed}</code>
        </p>
      </Show>
      <Show when={check().available}>
        <p class="[overflow-wrap:anywhere]">
          Available digest <code>{check().available}</code>
        </p>
      </Show>
      <Show when={check().packages?.length}>
        <h3 class="font-medium">
          {check().problem ? 'Previously reported packages' : 'Package versions'}
        </h3>
        <ul class="divide-y divide-border">
          <For each={check().packages}>
            {(pkg) => (
              <li class="grid gap-1 py-2 [overflow-wrap:anywhere] sm:grid-cols-3 sm:gap-4">
                <strong class="font-medium">{pkg.name}</strong>
                <span>
                  <span class="text-muted">Installed </span>
                  {pkg.installedVersion || 'unknown'}
                </span>
                <span>
                  <span class="text-muted">Available </span>
                  {pkg.availableVersion || 'unknown'}
                </span>
              </li>
            )}
          </For>
        </ul>
      </Show>
      <Show when={check().source !== 'Image registry' && omitted() > 0}>
        <p class="text-muted">
          Version details unavailable for {omitted()} {omitted() === 1 ? 'package' : 'packages'}.
        </p>
      </Show>
    </section>
  );
}

export default function SoftwareUpdates() {
  const { resources, loading, error, refetch } = useResources(undefined, { retainReadError: true });
  const now = useRelativeTimeNow();
  const [filter, setFilter] = createSignal<Filter>('all');
  const [search, setSearch] = createSignal('');
  const [expanded, setExpanded] = createSignal<string>();
  const rows = createMemo(() => softwareUpdateRows(resources(), now()));
  const byId = createMemo(() => new Map(rows().map((row) => [row.id, row] as const)));
  const searched = createMemo(() => {
    const query = search().trim().toLowerCase();
    if (!query) return rows();
    const matches = (text?: string) => text?.toLowerCase().includes(query);
    return rows().filter(
      (row) =>
        matches(row.name) ||
        matches(row.parent) ||
        row.checks.some(
          (check) => matches(check.image) || check.packages?.some((pkg) => matches(pkg.name)),
        ),
    );
  });
  function includes(row: UpdateRow, key: Filter) {
    if (key === 'all') return true;
    if (key === 'reboot') return row.reboot;
    return row.state === key;
  }
  const visible = createMemo(() =>
    searched()
      .filter((row) => includes(row, filter()))
      .map((row) => row.id),
  );
  return (
    <section
      class="mx-auto max-w-6xl space-y-4 py-4 text-base-content"
      aria-label="Software updates"
    >
      <PageHeader
        title="Software updates"
        description="APT counts require a check and a recorded list refresh within 24 hours. Some repositories may still be out of date. Security fixes are not classified."
        descriptionVisibility="always"
        updateDocumentTitle={false}
      />
      <AptPermission>
        <p>
          With APT checks enabled, development agents check local package list names, sizes and
          refresh times. Pulse and configured observers receive the recorded refresh time or a
          reason it could not be verified. This check never refreshes the lists.
        </p>
      </AptPermission>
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
          <div class="flex flex-wrap items-center justify-between gap-3">
            <div role="group" aria-label="Filter checks" class="flex flex-wrap gap-1.5">
              <For each={filters}>
                {([key, label]) => (
                  <button
                    type="button"
                    aria-pressed={filter() === key}
                    class="rounded-md border border-border bg-surface px-2.5 py-2 text-sm hover:bg-surface-hover focus-visible:outline-2 focus-visible:outline-blue-500 aria-pressed:border-blue-500 aria-pressed:font-semibold"
                    onClick={() => {
                      setFilter(key);
                      setExpanded(undefined);
                    }}
                  >
                    {label}{' '}
                    <span class="tabular-nums">
                      {searched().filter((row) => includes(row, key)).length}
                    </span>
                  </button>
                )}
              </For>
            </div>
            <SearchField
              role="searchbox"
              title="Search systems, packages or images"
              placeholder="System, package or image"
              value={search()}
              class="sm:w-72"
              clearOnFocusedEscape
              onChange={(value) => {
                setSearch(value);
                setExpanded(undefined);
              }}
            />
          </div>
          <Show
            when={visible().length}
            fallback={
              <p role="status">
                No matching checks.{' '}
                <button
                  type="button"
                  class="underline"
                  onClick={() => {
                    setFilter('all');
                    setSearch('');
                  }}
                >
                  Clear filters
                </button>
              </p>
            }
          >
            <ul class="divide-y divide-border rounded-lg border border-border bg-surface">
              <For each={visible()}>
                {(id) => {
                  const row = () => byId().get(id)!;
                  const open = () => expanded() === id;
                  const primary = () =>
                    row().checks.find((check) => !check.problem) ?? row().checks[0];
                  const refresh = () => {
                    const check = primary();
                    if (row().conflict || check.problem || check.source !== 'APT') return;
                    return check.aptRefreshMarkerAt;
                  };
                  return (
                    <li>
                      <button
                        type="button"
                        aria-expanded={open()}
                        onClick={() => setExpanded(open() ? undefined : id)}
                        class="grid w-full grid-cols-[auto_minmax(0,1fr)] items-center gap-x-3 gap-y-1 px-4 py-3 text-left text-sm hover:bg-surface-hover focus-visible:outline-2 focus-visible:-outline-offset-2 focus-visible:outline-blue-500 md:grid-cols-[auto_2fr_2fr_1fr]"
                      >
                        <ChevronRight
                          class={open() ? 'size-4 rotate-90 text-muted' : 'size-4 text-muted'}
                          aria-hidden="true"
                        />
                        <span class="min-w-0 [overflow-wrap:anywhere]">
                          <strong class="block font-semibold">{row().name}</strong>
                          <span class="text-xs text-muted">
                            {row()
                              .checks.map((check) => check.source)
                              .join(' + ')}
                            {row().parent ? ' · ' + row().parent : ''}
                          </span>
                        </span>
                        <span class="col-start-2 min-w-0 md:col-start-auto">
                          <span class="flex flex-wrap items-center gap-2">
                            <span
                              classList={{
                                'font-semibold': row().state === 'pending',
                                'text-muted': row().state === 'reported',
                              }}
                            >
                              {status(row(), primary())}
                            </span>
                            <Show when={row().reboot}>
                              <span class="rounded border border-border px-1.5 text-xs font-medium">
                                Restart required
                              </span>
                            </Show>
                          </span>
                          <Show when={refresh()}>
                            {(stamp) => (
                              <time
                                class="block text-xs text-muted"
                                dateTime={new Date(stamp()).toISOString()}
                                title={new Date(stamp()).toLocaleString()}
                              >
                                APT list refresh recorded{' '}
                                {formatRelativeTime(stamp(), { compact: true, now: now() })}
                              </time>
                            )}
                          </Show>
                        </span>
                        <span class="col-start-2 text-xs text-muted md:col-start-auto md:text-right">
                          <Show when={primary().checkedAt} fallback="No check time">
                            {(time) => (
                              <time dateTime={new Date(time()).toISOString()}>
                                Checked {new Date(time()).toLocaleString()}
                              </time>
                            )}
                          </Show>
                        </span>
                      </button>
                      <Show when={open()}>
                        <div class="space-y-4 border-t border-border px-4 py-4 sm:pl-11">
                          <For each={row().checks}>{(check) => <CheckDetails check={check} />}</For>
                        </div>
                      </Show>
                    </li>
                  );
                }}
              </For>
            </ul>
          </Show>
        </Match>
      </Switch>
    </section>
  );
}
