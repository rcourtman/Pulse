import { createSignal, For, Index, Show } from 'solid-js';
import { UpdateSetup } from './UpdateSetup';
import { RecordOwnerLink } from '@/features/platformPage/RecordOwnerLink';
import { matchingPackages, type UpdateCheck, type UpdateRow } from './model';

function PackageVersion(props: { pkg: ReturnType<typeof matchingPackages>[number] }) {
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

function CheckGuidance(props: { row: UpdateRow; check: UpdateCheck }) {
  const hint = () => {
    const { resource, guest } = props.row;
    const check = props.check;
    if (!check.problem) return;
    if (check.source === 'Proxmox') {
      return resource.proxmox?.pendingUpdatesReason === 'permission_denied'
        ? 'Ask the Proxmox administrator to check the connection’s access to node updates. APT permission is separate.'
        : 'Check the node’s update status and connection in Proxmox.';
    }
    if (check.source === 'Image registry') {
      if (check.coverage === 'pinned' || check.coverage === 'local')
        return 'Excluded from registry comparisons.';
      return 'Check image monitoring and registry access on the container host.';
    }
    const agent = resource.agent;
    if (agent?.identityConflict)
      return 'Resolve the shared agent identity before trusting a report for this machine.';
    if (check.coverage === 'unsupported')
      return 'This agent can’t report APT updates on this system.';
    if (check.coverage === 'disabled')
      return agent?.aptCheckState === 'disabled-after-upgrade'
        ? 'Older agents checked automatically. You can leave checks off or resume them on this machine.'
        : 'This agent won’t send an APT count or package versions while checks are off.';
    if (resource.status === 'offline' || agent?.stale)
      return 'Check the connection when this machine is online again.';
    if (check.coverage === 'missingPackages') {
      if (agent?.aptCheckState === 'enabled')
        return 'APT checks are allowed. Check that the agent is sending host reports.';
      if (agent?.agentId) return 'Check host monitoring and local APT permission on this agent.';
      return guest
        ? 'Check for a Pulse agent inside this guest. The node’s package report doesn’t cover guests.'
        : 'Check for a Pulse agent with host monitoring and local APT permission on this machine.';
    }
    if (agent?.packageUpdates?.error)
      return (
        check.inspectionDetail ??
        'Check the agent logs and local APT configuration. Remote commands can stay off.'
      );
    if (check.count !== undefined && !check.aptRefreshMarkerAt && !check.metadataDetail)
      return 'Check local lists and the agent version. Older agents may omit refresh times.';
  };
  const showSetup = () => {
    const { coverage } = props.check;
    const { agent, status } = props.row.resource;
    if (coverage === 'missingImages') return true;
    if (agent?.identityConflict || agent?.stale || status === 'offline') return false;
    return (
      props.check.source === 'APT' &&
      coverage !== 'unsupported' &&
      (coverage === 'disabled' ||
        coverage === 'missingPackages' ||
        agent?.aptCheckState === 'enabled')
    );
  };
  return (
    <>
      <Show when={hint()}>{(text) => <p class="text-muted">{text()}</p>}</Show>
      <Show when={showSetup()}>
        <UpdateSetup kind={props.row.kind} />
      </Show>
    </>
  );
}

function SourceDetails(props: { row: UpdateRow; check: UpdateCheck }) {
  const check = () => props.check;
  return (
    <section class="min-w-0 space-y-1 text-xs [overflow-wrap:anywhere]">
      <div class="flex flex-wrap items-baseline gap-x-3 gap-y-1">
        <h4 class="text-xs font-medium">{check().source}</h4>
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
        <Show when={check().problem && check().aptRefreshMarkerAt}>
          <p>Check the package lists on this machine before relying on this count.</p>
        </Show>
      </Show>
      <CheckGuidance row={props.row} check={check()} />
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

export default function UpdateDetails(props: {
  row: UpdateRow;
  expanded: boolean;
  matches: ReturnType<typeof matchingPackages>;
}) {
  const resource = () => props.row.resource;
  const apt = () => props.row.checks.find((check) => check.source === 'APT');
  return (
    <Show
      when={props.expanded}
      fallback={
        <div class="space-y-1 text-xs [overflow-wrap:anywhere]">
          <Show when={apt()?.problem}>
            <span class="text-muted">Previously reported packages</span>
          </Show>
          <For each={props.matches.slice(0, 3)}>{(pkg) => <PackageVersion pkg={pkg} />}</For>
          <Show when={props.matches.length > 3}>
            <span class="text-muted">+{props.matches.length - 3} more matches</span>
          </Show>
        </div>
      }
    >
      <div class="space-y-3 text-xs">
        <div class="flex flex-wrap items-start justify-between gap-3">
          <div class="grid min-w-0 flex-1 gap-3 sm:grid-cols-[repeat(auto-fit,minmax(min(100%,17rem),1fr))]">
            {/* The clock rebuilds check objects. Keep setup open across ticks and new reports. */}
            <Index each={props.row.checks}>
              {(check) => <SourceDetails check={check()} row={props.row} />}
            </Index>
          </div>
          <RecordOwnerLink
            subject={{ id: resource().id, resource: resource() }}
            name={props.row.name}
          />
        </div>
        <Show when={props.row.conflict}>
          <p>
            Compare the check times and confirm the package count on the machine before planning
            updates.
          </p>
        </Show>
        <Show when={apt()}>
          {(check) => <PackageVersions check={check()} matches={props.matches} />}
        </Show>
      </div>
    </Show>
  );
}
