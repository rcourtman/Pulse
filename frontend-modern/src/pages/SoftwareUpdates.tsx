import { For, Match, Show, Switch, createMemo, createSignal, onCleanup, onMount } from 'solid-js';
import ChevronRight from 'lucide-solid/icons/chevron-right';
import { useResources } from '@/hooks/useResources';
import { PageHeader } from '@/components/shared/PageHeader';
import { SearchField } from '@/components/shared/SearchField';
import { TechnicalDetailsDisclosure } from '@/components/shared/TechnicalDetailsDisclosure';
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

function status(row: UpdateRow) {
  if (row.conflict) return 'Reports disagree';
  const check = row.checks.find((item) => !item.problem);
  if (!check) return row.checks[0].problem;
  if (!check.count) return 'No updates reported';
  return check.source === 'Image registry'
    ? 'Image update'
    : `${check.count} ${check.count === 1 ? 'package' : 'packages'}`;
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
        <p class="text-muted">
          The agent checked the local package list. Its last refresh time is unknown.
        </p>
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

function AptPermission() {
  return (
    <TechnicalDetailsDisclosure
      title="How to allow or stop APT checks"
      subtitle="Controlled on each machine"
      dataTestId="apt-permission"
      class="rounded-lg border border-border bg-surface px-4 py-3"
    >
      <div class="max-w-3xl space-y-3 text-sm [overflow-wrap:anywhere]">
        <p>
          Older agents may check automatically. Upgrade the agent first. Checks then stay off unless
          you opt in. Opening this page never starts a check.
        </p>
        <p>
          <strong>What runs</strong> <code>apt-get -s -o Debug::NoLocking=1 upgrade</code> on the
          first report after startup and at most every 30 minutes thereafter. This uses local
          package lists without refreshing them, installing packages or restarting services.
        </p>
        <p>
          <strong>What leaves the machine</strong> Pulse and any configured observers receive the
          update count, names and versions for up to 200 packages, an inventory fingerprint, check
          time, error status and whether a restart is needed.
        </p>
        <div class="space-y-1">
          <p>Set one value in the agent’s service environment and restart the agent.</p>
          <p>
            <strong>Allow</strong> <code>PULSE_ENABLE_APT_UPDATE_CHECKS=true</code>
          </p>
          <p>
            <strong>Stop</strong> <code>PULSE_ENABLE_APT_UPDATE_CHECKS=false</code>
          </p>
          <p class="text-muted">Remote commands can stay off.</p>
        </div>
      </div>
    </TechnicalDetailsDisclosure>
  );
}

export default function SoftwareUpdates() {
  const { resources, loading, error, refetch } = useResources(undefined, { retainReadError: true });
  const [now, setNow] = createSignal(Date.now());
  const [filter, setFilter] = createSignal<Filter>('all');
  const [search, setSearch] = createSignal('');
  const [expanded, setExpanded] = createSignal<string>();
  onMount(() => {
    const timer = window.setInterval(() => setNow(Date.now()), 60_000);
    onCleanup(() => window.clearInterval(timer));
  });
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
        description="Review package and image checks from the last 24 hours. Security fixes are not classified."
        descriptionVisibility="always"
        updateDocumentTitle={false}
      />
      <AptPermission />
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
                  const checked = () =>
                    row().checks.find((check) => !check.problem)?.checkedAt ??
                    row().checks[0].checkedAt;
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
                        <span class="col-start-2 flex flex-wrap items-center gap-2 md:col-start-auto">
                          <span
                            classList={{
                              'font-semibold': row().state === 'pending',
                              'text-muted': row().state === 'reported',
                            }}
                          >
                            {status(row())}
                          </span>
                          <Show when={row().reboot}>
                            <span class="rounded border border-border px-1.5 text-xs font-medium">
                              Restart required
                            </span>
                          </Show>
                        </span>
                        <span class="col-start-2 text-xs text-muted md:col-start-auto md:text-right">
                          <Show when={checked()} fallback="No check time">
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
