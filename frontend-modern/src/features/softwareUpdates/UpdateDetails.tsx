import { createSignal, For, Show } from 'solid-js';
import { RecordOwnerLink } from '@/features/platformPage/RecordOwnerLink';
import { matchingPackages, type UpdateCheck, type UpdateRow } from './model';

export function PackageVersion(props: { pkg: ReturnType<typeof matchingPackages>[number] }) {
  return (
    <span class="grid gap-1 sm:grid-cols-3 sm:gap-4">
      <span class="font-medium">{props.pkg.name}</span>
      <span>
        <span class="text-muted">Installed </span>
        {props.pkg.installedVersion || 'unknown'}
      </span>
      <span>
        <span class="text-muted">Available </span>
        {props.pkg.availableVersion || 'unknown'}
      </span>
    </span>
  );
}

function PackageVersions(props: {
  check: UpdateCheck;
  matches: ReturnType<typeof matchingPackages>;
}) {
  const [showAll, setShowAll] = createSignal(false);
  const packages = () => props.check.packages ?? [];
  const matches = () => props.matches;
  const preview = () => (matches().length ? matches() : packages().slice(0, 5));
  const omitted = () => (props.check.count ?? 0) - packages().length;
  return (
    <>
      <Show when={packages().length}>
        <div>
          <div class="mb-1 flex flex-wrap items-center justify-between gap-2">
            <h4 class="font-medium">
              {props.check.problem ? 'Previously reported packages' : 'Package versions'}
            </h4>
            <Show when={preview().length < packages().length}>
              <button
                type="button"
                class="rounded px-1 py-1 text-xs font-medium text-blue-700 hover:underline dark:text-blue-300"
                aria-expanded={showAll()}
                onClick={() => setShowAll(!showAll())}
              >
                {showAll()
                  ? matches().length
                    ? 'Show matches'
                    : 'Show fewer'
                  : `Show all ${packages().length} reported`}
              </button>
            </Show>
          </div>
          <ul class="divide-y divide-border text-xs [overflow-wrap:anywhere]">
            <For each={showAll() ? packages() : preview()}>
              {(pkg) => (
                <li class="py-2">
                  <PackageVersion pkg={pkg} />
                </li>
              )}
            </For>
          </ul>
        </div>
      </Show>
      <Show when={omitted() > 0}>
        <p class="text-xs text-muted">
          Version details unavailable for {omitted()} {omitted() === 1 ? 'package' : 'packages'}.
        </p>
      </Show>
    </>
  );
}

function SourceDetails(props: { check: UpdateCheck }) {
  const check = () => props.check;
  return (
    <section class="min-w-0 space-y-1 text-xs [overflow-wrap:anywhere]">
      <div class="flex flex-wrap items-baseline gap-x-3 gap-y-1">
        <h4 class="text-sm font-semibold">{check().source}</h4>
        <Show when={check().checkedAt}>
          {(when) => (
            <time class="text-muted" dateTime={new Date(when()).toISOString()}>
              Checked {new Date(when()).toLocaleString()}
            </time>
          )}
        </Show>
      </div>
      <Show when={check().problem}>{(problem) => <p class="font-medium">{problem()}</p>}</Show>
      <Show when={check().count !== undefined && check().source !== 'Image registry'}>
        <p>
          {check().problem
            ? check().source === 'APT'
              ? 'The agent last reported '
              : 'Proxmox last reported '
            : ''}
          {check().count} pending {check().count === 1 ? 'package' : 'packages'}
          {check().problem ? '.' : ' reported.'}
        </p>
      </Show>
      <Show when={check().source === 'APT' && check().count !== undefined}>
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
      <Show when={check().source === 'Image registry' && !check().problem}>
        <p>
          {check().count ? 'The registry reports a different image.' : 'No image update reported.'}
        </p>
      </Show>
      <Show when={check().image}>
        <p>{check().image}</p>
      </Show>
      <Show when={check().installed}>
        <p>
          Installed digest <code>{check().installed}</code>
        </p>
      </Show>
      <Show when={check().available}>
        <p>
          Available digest <code>{check().available}</code>
        </p>
      </Show>
    </section>
  );
}

export function UpdateDetails(props: { row: UpdateRow; query: string }) {
  const resource = () => props.row.resource;
  const apt = () => props.row.checks.find((check) => check.source === 'APT');
  return (
    <div class="space-y-3 text-xs">
      <div class="flex flex-wrap items-start justify-between gap-3">
        <div class="grid min-w-0 flex-1 gap-3 sm:grid-cols-[repeat(auto-fit,minmax(min(100%,17rem),1fr))]">
          <For each={props.row.checks}>{(check) => <SourceDetails check={check} />}</For>
        </div>
        <RecordOwnerLink
          subject={{ id: resource().id, resource: resource() }}
          name={props.row.name}
        />
      </div>
      <Show when={apt()}>
        {(check) => (
          <PackageVersions check={check()} matches={matchingPackages(props.row, props.query)} />
        )}
      </Show>
    </div>
  );
}
