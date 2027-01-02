import { createSignal, For, Index, Show } from 'solid-js';
import { UpdateActions } from './UpdateActions';
import { UpdateSetup } from './UpdateSetup';
import { RecordOwnerLink } from '@/features/platformPage/RecordOwnerLink';
import { matchingPackages, type UpdateCheck, type UpdateRow } from './model';

function PackageVersion(props: { pkg: ReturnType<typeof matchingPackages>[number] }) {
  return (
    <span class="grid gap-1 sm:grid-cols-3 sm:gap-4">
      <span class="flex flex-wrap items-baseline gap-x-2 font-medium">
        {props.pkg.name}
        <Show when={props.pkg.security}>
          <span class="text-xs font-medium text-amber-800 dark:text-amber-300">Security</span>
        </Show>
      </span>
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
            <h3 class="font-medium">
              {props.check.problem ? 'Previously reported packages' : 'Package versions'}
            </h3>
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
      <Show when={!props.check.problem && props.check.keptBack}>
        {(count) => (
          <p class="text-xs text-muted">
            APT is holding back {count()} more. {count() === 1 ? 'It is' : 'They are'} pinned, still
            being rolled out, or {count() === 1 ? 'needs' : 'need'} a new package, as new kernels
            do. Install {count() === 1 ? 'it' : 'them'} on the machine itself.
          </p>
        )}
      </Show>
    </>
  );
}

const refreshAdvice =
  'APT compares against lists stored on the machine, and they need a regular refresh. Run “apt-get update” there, or set up unattended-upgrades to refresh them every day.';

function CheckGuidance(props: { row: UpdateRow; check: UpdateCheck }) {
  const hint = () => {
    const { resource, guest } = props.row;
    const check = props.check;
    if (check.caveat) return refreshAdvice;
    if (!check.problem) return;
    if (check.report?.needsRepair && check.inspectionDetail) return check.inspectionDetail;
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
      return 'Pulse checks packages only on systems that use APT, such as Debian and Ubuntu.';
    if (check.coverage === 'disabled')
      return agent?.aptCheckState === 'disabled-after-upgrade'
        ? 'Older agents checked automatically. You can leave checks off or resume them on this machine.'
        : 'This agent won’t send an APT count or package versions while checks are off.';
    if (resource.status === 'offline' || agent?.stale)
      return 'Check the connection when this machine is online again.';
    if (agent?.aptCheckState === 'enabled' && !agent.packageUpdates)
      return 'APT checks are on. The first report arrives a few minutes after the agent starts.';
    if (check.coverage === 'missingPackages') {
      if (agent?.agentId) return 'Check host monitoring and local APT permission on this agent.';
      return guest
        ? resource.type === 'system-container'
          ? 'Two ways to check this container: turn checks on for the agent on its Proxmox node, with remote commands, or run an agent inside it.'
          : 'Run a Pulse agent inside this VM and turn checks on there. The node’s own report doesn’t cover its VMs.'
        : 'Check for a Pulse agent with host monitoring and local APT permission on this machine.';
    }
    if (check.inspectionDetail) return check.inspectionDetail;
    if (agent?.packageUpdates?.error)
      return 'Check the agent logs and local APT configuration. Remote commands can stay off.';
    if (check.count !== undefined) return refreshAdvice;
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
  const hasInstalled = () => !!check().installed?.trim();
  const hasAvailable = () => !!check().available?.trim();
  return (
    <section class="min-w-0 space-y-1 text-xs [overflow-wrap:anywhere]">
      <div class="flex flex-wrap items-baseline gap-x-3 gap-y-1">
        <h3 class="text-xs font-medium">{check().source}</h3>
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
          when={!check().fromNode}
          fallback={
            <p class="text-muted">
              Checked by the agent on this container’s Proxmox node, against the lists inside the
              container.
            </p>
          }
        >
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
      <Show when={hasInstalled() || hasAvailable()}>
        <details class="space-y-1">
          <summary class="w-fit cursor-pointer rounded-xs py-3.5 font-medium text-blue-700 hover:underline focus-visible:outline-solid focus-visible:outline-2 focus-visible:outline-offset-2 focus-visible:outline-blue-500 sm:py-1 dark:text-blue-300">
            {hasInstalled() && hasAvailable()
              ? 'Installed digest · Available digest'
              : hasInstalled()
                ? 'Installed digest'
                : 'Available digest'}
          </summary>
          <Show when={hasInstalled()}>
            <p>
              Installed <code>{check().installed}</code>
            </p>
          </Show>
          <Show when={hasAvailable()}>
            <p>
              Available <code>{check().available}</code>
            </p>
          </Show>
        </details>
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
  const differs = () =>
    new Set(props.row.checks.flatMap((check) => (check.problem ? [] : [check.count]))).size > 1;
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
        <Show when={differs()}>
          <p>APT and Proxmox report different package counts. The list shows the higher count.</p>
        </Show>
        <UpdateActions row={props.row} />
        <Show when={apt()}>
          {(check) => <PackageVersions check={check()} matches={props.matches} />}
        </Show>
      </div>
    </Show>
  );
}
