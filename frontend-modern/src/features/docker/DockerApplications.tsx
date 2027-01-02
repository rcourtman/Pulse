import { A, useNavigate, useSearchParams } from '@solidjs/router';
import ChevronRightIcon from 'lucide-solid/icons/chevron-right';
import LayersIcon from 'lucide-solid/icons/layers';
import { For, Show, Suspense, createEffect, createMemo, createSignal, lazy } from 'solid-js';
import { createStore, reconcile } from 'solid-js/store';
import { filterChipStatusDot } from '@/components/shared/FilterBar';
import { DisclosureNotice } from '@/components/shared/DisclosureNotice';
import { InlineNotice } from '@/components/shared/InlineNotice';
import { StatusDot } from '@/components/shared/StatusDot';
import { TableCell, TableHead, TableRow } from '@/components/shared/Table';
import {
  PlatformTableEmptyState,
  PlatformTableResetFiltersButton,
  PlatformTableShell,
  PlatformTableToolbar,
  getPlatformTableCellClassForKind,
  getPlatformTableHeadClassForKind,
  type PlatformTableFilterOption,
  withPlatformStatusCounts,
} from '@/features/platformPage/sharedPlatformPage';
import {
  describeStaleSourceItems,
  type StaleSourceItem,
} from '@/features/platformPage/staleSourceSummary';
import type { Resource, ResourceAvailabilityMeta } from '@/types/resource';
import { buildDockerPath } from '@/routing/resourceLinks';
import { formatAbsoluteTime, formatRelativeTime } from '@/utils/format';
import {
  getAvailabilityProbeEndpointLabel,
  getAvailabilityProbePresentation,
} from '@/utils/availabilityProbePresentation';
import { useRelativeTimeNow } from '@/utils/relativeTimeClock';
import type { StatusIndicatorVariant } from '@/utils/status';
import {
  buildDockerComposeApplications,
  composeActivity,
  composeGuestLocation,
  getDockerComposeApplicationStaleness,
  summarizeComposeContainers,
  type DockerComposeApplication,
} from './dockerComposeApplication';
import { useDockerHostIdentities } from './dockerHostIdentity';
import {
  dockerComposeMembership,
  isDockerCollectionErrorNotice,
  summarizeStaleDockerApplicationHosts,
} from './dockerPageModel';
// Loaded only when an operator opens an application detail view.
const DockerComposeDeployments = lazy(() =>
  import('./DockerComposeDeployments').then(({ DockerComposeDeployments }) => ({
    default: DockerComposeDeployments,
  })),
);
const DockerLiveLogs = lazy(() =>
  import('./DockerLiveLogs').then(({ DockerLiveLogs }) => ({
    default: DockerLiveLogs,
  })),
);
import {
  DockerStaleCueBadge,
  DockerStaleDataCue,
  DockerStaleReadingsNoticeContent,
} from './DockerNativeTableShared';
import { DockerPortChecksNotice } from './DockerPortChecksNotice';
import { DockerContainersTable } from './DockerContainersTable';
import { DockerHostsTable } from './DockerHostsTable';

const applicationsPath = buildDockerPath('applications');

type DockerApplicationStatus = 'attention' | 'running' | 'other';
type DockerApplicationStatusFilter = 'all' | DockerApplicationStatus;
type DockerApplicationStatusVariant = Exclude<StatusIndicatorVariant, 'info'>;

const DOCKER_APPLICATION_FILTER_OPTIONS: PlatformTableFilterOption<DockerApplicationStatusFilter>[] =
  [
    { value: 'all', label: 'All' },
    {
      value: 'attention',
      label: 'Attention',
      tone: 'warning',
      leading: filterChipStatusDot('bg-amber-500'),
    },
    {
      value: 'running',
      label: 'Running normally',
      compactLabel: 'Running',
      tone: 'success',
      leading: filterChipStatusDot('bg-emerald-500'),
    },
    {
      value: 'other',
      label: 'Not all running',
      compactLabel: 'Not all up',
      leading: filterChipStatusDot('bg-slate-400'),
    },
  ];

const APPLICATION_STATUS_PILL_CLASSES: Record<DockerApplicationStatusVariant, string> = {
  success: 'bg-emerald-100 text-emerald-700 dark:bg-emerald-950/40 dark:text-emerald-300',
  warning: 'bg-amber-100 text-amber-800 dark:bg-amber-950/50 dark:text-amber-300',
  danger: 'bg-red-100 text-red-700 dark:bg-red-950/50 dark:text-red-300',
  muted: 'bg-surface-alt text-base-content',
};

function applicationPath(app: Pick<DockerComposeApplication, 'hostId' | 'project'>) {
  return (
    applicationsPath + '?' + new URLSearchParams({ runtime: app.hostId, project: app.project })
  );
}

function attachedChecks(container: Resource) {
  const checks = container.availabilityChecks?.length
    ? container.availabilityChecks
    : container.availability
      ? [container.availability]
      : [];
  return checks.filter((check) => check.correlationState === 'attached');
}

type EndpointCheckAttentionCue = {
  kind: 'stale' | 'freshness-unknown';
  label: string;
  title: string;
};

function endpointOutcomeVariant(
  check: ResourceAvailabilityMeta,
): 'success' | 'warning' | 'danger' | 'muted' {
  if (check.enabled === false) return 'muted';
  if (
    check.available === false ||
    check.applicationOutcome === 'failed' ||
    check.aggregateState === 'unavailable'
  ) {
    return 'danger';
  }
  const code = check.applicationStatusCode;
  if (typeof code === 'number') {
    if (code >= 500) return 'danger';
    if (code >= 400) return 'warning';
  }
  if (
    check.probeOutcome === 'indeterminate' ||
    check.aggregateState === 'degraded' ||
    check.disagreement === true
  ) {
    return 'warning';
  }
  if (check.available === true) return 'success';
  return 'muted';
}

function endpointAttentionCue(
  check: ResourceAvailabilityMeta,
  presentation: ReturnType<typeof getAvailabilityProbePresentation>,
): EndpointCheckAttentionCue | null {
  if (check.enabled === false || !presentation) return null;
  if (presentation.freshnessLabel === 'stale') {
    return {
      kind: 'stale',
      label: 'Stale reading',
      title: presentation.detailLabel,
    };
  }
  if (presentation.freshnessLabel === 'freshness unknown' && Boolean(check.lastChecked)) {
    return {
      kind: 'freshness-unknown',
      label: 'Freshness unknown',
      title: presentation.detailLabel,
    };
  }
  return null;
}

function endpointVariant(
  check: ResourceAvailabilityMeta,
  attentionCue: EndpointCheckAttentionCue | null,
): 'success' | 'warning' | 'danger' | 'muted' {
  const outcome = endpointOutcomeVariant(check);
  if (check.enabled === false) return 'muted';
  if (outcome === 'danger' || outcome === 'warning') return outcome;
  if (attentionCue) return 'warning';
  return outcome;
}

function EndpointResult(props: { check: ResourceAvailabilityMeta; container: Resource }) {
  const now = useRelativeTimeNow();
  const presentation = createMemo(() =>
    getAvailabilityProbePresentation(
      {
        type: 'network-endpoint',
        platformType: 'availability',
        status: 'unknown',
        availability: props.check,
      },
      new Date(now()),
    ),
  );
  const outcome = () => endpointOutcomeVariant(props.check);
  const attentionCue = () => endpointAttentionCue(props.check, presentation());
  const variant = () => endpointVariant(props.check, attentionCue());
  const isOutcomeAttention = () => outcome() === 'danger' || outcome() === 'warning';
  const dotTitle = () =>
    props.check.enabled === false
      ? 'Disabled'
      : attentionCue()?.title || presentation()?.detailLabel || undefined;
  return (
    <li
      class="flex flex-wrap items-center justify-between gap-x-4 gap-y-1 border-b border-border py-2 last:border-0"
      data-endpoint-check-row={props.check.targetId || props.check.name || props.container.id}
    >
      <div class="flex min-w-0 items-center gap-2">
        <StatusDot size="sm" variant={variant()} title={dotTitle()} ariaHidden />
        <span class="font-medium text-base-content">
          {props.check.name || props.container.name}
        </span>
        <span class="break-all text-muted">{getAvailabilityProbeEndpointLabel(props.check)}</span>
      </div>
      <div class="flex flex-wrap items-center gap-x-2 gap-y-1">
        <span
          class={
            props.check.enabled === false
              ? 'text-xs text-muted'
              : isOutcomeAttention()
                ? `inline-flex items-center rounded-full px-2 py-0.5 text-xs font-medium ${
                    outcome() === 'danger'
                      ? 'bg-red-100 text-red-700 dark:bg-red-950/50 dark:text-red-300'
                      : 'bg-amber-100 text-amber-800 dark:bg-amber-950/50 dark:text-amber-300'
                  }`
                : attentionCue()
                  ? 'text-xs font-medium text-amber-700 dark:text-amber-300'
                  : `text-xs font-medium ${presentation()?.toneClassName ?? 'text-base-content'}`
          }
          title={props.check.enabled === false ? 'Disabled' : presentation()?.detailLabel}
          data-endpoint-check-result
        >
          {props.check.enabled === false ? 'Disabled' : presentation()?.rowLabel}
        </span>
        <Show when={attentionCue()}>
          {(cue) => (
            <span
              class="text-xs font-medium text-amber-700 dark:text-amber-300"
              title={cue().title}
              data-endpoint-check-attention-cue={cue().kind}
            >
              {cue().label}
            </span>
          )}
        </Show>
      </div>
    </li>
  );
}

function ApplicationDetail(props: { app: DockerComposeApplication; refresh: () => Promise<void> }) {
  const containerIds = createMemo(
    () => new Set(props.app.containers.map((c) => c.docker?.containerId).filter(Boolean)),
  );
  const [events, setEvents] = createStore<ReturnType<typeof composeActivity>>([]);
  createEffect(() => setEvents(reconcile(composeActivity(props.app.containers))));
  const readActivityNow = createMemo<() => number | undefined>(() =>
    events.length > 0 ? useRelativeTimeNow() : () => undefined,
  );
  const activityVariantFor = (
    event: ReturnType<typeof composeActivity>[number],
  ): StatusIndicatorVariant => {
    if (event.lines?.length) return 'danger';
    if (event.message === 'Started') return 'success';
    if (event.message === 'Exited') return 'muted';
    return 'warning';
  };
  const checks = createMemo(() =>
    props.app.containers.flatMap((container) =>
      attachedChecks(container).map((check) => ({ container, check })),
    ),
  );
  const hosts = createMemo(() => (props.app.host ? [props.app.host] : []));
  const staleness = createMemo(() => getDockerComposeApplicationStaleness(props.app));
  return (
    <div class="space-y-4">
      <div>
        <A
          class="inline-flex items-center rounded-sm text-sm font-medium text-blue-600 hover:underline focus-visible:outline-solid focus-visible:outline-2 focus-visible:outline-offset-2 focus-visible:outline-blue-500 dark:text-blue-400"
          href={applicationsPath}
        >
          All applications
        </A>
        <h1 class="break-words text-xl font-normal text-heading">{props.app.project}</h1>
        <Show when={composeGuestLocation(props.app.host)}>
          {(location) => <p class="mt-1 break-words text-sm text-muted">{location()}</p>}
        </Show>
      </div>
      <Show when={staleness()}>
        {(stale) => (
          <div data-testid="docker-application-stale-notice">
            <InlineNotice tone="warning" role="status">
              <DockerStaleReadingsNoticeContent notice={stale()} />
            </InlineNotice>
          </div>
        )}
      </Show>
      <Show when={hosts().length}>
        <DockerHostsTable
          title="Runtime host"
          resources={hosts()}
          sourceCount={hosts().length}
          emptyIcon={null}
          emptyTitle="Runtime host unavailable"
          emptyDescription=""
          showToolbar={false}
          showStaleBanner={false}
        />
      </Show>
      <section class="rounded-lg border border-border bg-surface p-4 text-sm">
        <h2 class="font-medium text-heading">Service checks</h2>
        <DockerPortChecksNotice
          containerSignature={JSON.stringify([...containerIds()].sort())}
          includesPort={(port) =>
            port.hostId === props.app.hostId && containerIds().has(port.containerId)
          }
          onChecksAdded={() => void props.refresh()}
        />

        <ul>
          <For
            each={checks()}
            fallback={<li class="mt-2 text-muted">No linked endpoint checks.</li>}
          >
            {(entry) => <EndpointResult check={entry.check} container={entry.container} />}
          </For>
        </ul>
      </section>
      <Suspense>
        <DockerComposeDeployments runtime={props.app.hostId} project={props.app.project} />
        <DockerLiveLogs
          hostId={props.app.hostId}
          enabled={props.app.host?.docker?.liveLogsEnabled === true}
          containers={props.app.containers}
        />
      </Suspense>
      <DockerContainersTable
        resources={props.app.containers}
        hosts={hosts()}
        title="Service containers"
        emptyIcon={null}
        emptyTitle="No service containers"
        emptyDescription=""
        onLifecycleActionSettled={props.refresh}
      />
      <section class="rounded-lg border border-border bg-surface p-4 text-sm">
        <h2 class="font-medium text-heading">Recent activity</h2>
        <ol class="mt-1 divide-y divide-border">
          <For
            each={events}
            fallback={<li class="mt-2 text-muted">No timestamped activity reported.</li>}
          >
            {(event) => {
              const variant = () => activityVariantFor(event);
              const relative = () => formatRelativeTime(event.time, { now: readActivityNow()() });
              return (
                <li class="py-2">
                  <div class="flex flex-wrap items-center gap-x-2 gap-y-0.5">
                    <StatusDot size="sm" variant={variant()} ariaHidden />
                    <span class="break-all font-medium text-base-content">{event.container}</span>
                    <span
                      class={
                        variant() === 'danger'
                          ? 'font-medium text-red-700 dark:text-red-300'
                          : variant() === 'warning'
                            ? 'font-medium text-amber-700 dark:text-amber-300'
                            : 'text-base-content'
                      }
                    >
                      {event.message}
                    </span>
                    <time
                      class="text-xs text-muted"
                      dateTime={new Date(event.time).toISOString()}
                      title={formatAbsoluteTime(event.time)}
                    >
                      <Show when={relative()} fallback={formatAbsoluteTime(event.time)}>
                        {(rel) => (
                          <>
                            {rel()} · {formatAbsoluteTime(event.time)}
                          </>
                        )}
                      </Show>
                    </time>
                  </div>
                  <Show when={event.lines}>
                    {(lines) => (
                      <details class="mt-1.5 pl-4">
                        <summary class="cursor-pointer rounded-xs text-xs font-medium text-muted hover:text-base-content focus-visible:outline-solid focus-visible:outline-2 focus-visible:outline-offset-2 focus-visible:outline-blue-500">
                          Last log lines
                        </summary>
                        <pre class="mt-2 max-h-64 overflow-auto rounded bg-surface-alt p-2 font-mono text-xs whitespace-pre-wrap wrap-anywhere">
                          {lines().join('\n')}
                        </pre>
                      </details>
                    )}
                  </Show>
                </li>
              );
            }}
          </For>
        </ol>
      </section>
    </div>
  );
}

const DockerApplicationsStaleDetail = (props: {
  items: readonly StaleSourceItem[];
  testId?: string;
}) => {
  const now = useRelativeTimeNow();
  const detail = () =>
    describeStaleSourceItems(props.items, now(), {
      sourceLabel: 'Docker',
      moreNoun: ['more host', 'more hosts'],
    });
  return (
    <Show when={detail()}>
      {(text) => (
        <p
          class="mt-1 text-xs font-medium leading-5"
          aria-live="off"
          data-testid={props.testId ?? 'docker-applications-stale-notice-detail'}
        >
          {text()}
        </p>
      )}
    </Show>
  );
};

export function DockerApplications(props: {
  hosts: Resource[];
  containers: Resource[];
  refresh: () => Promise<void>;
}) {
  const [params] = useSearchParams();
  const navigate = useNavigate();
  const identities = useDockerHostIdentities();
  const [search, setSearch] = createSignal('');
  const [statusFilter, setStatusFilter] = createSignal<DockerApplicationStatusFilter>('all');

  const appEntries = createMemo(() =>
    buildDockerComposeApplications(props.hosts, props.containers)
      .map((app) => {
        const path = applicationPath(app);
        const hostLabel = identities().labelFor(app.containers[0]);
        const serviceCount = new Set(
          app.containers
            .map((container) => dockerComposeMembership(container.docker).service)
            .filter(Boolean),
        ).size;
        const { attentionCount, hasCritical, allRunning, allHealthy } =
          summarizeComposeContainers(app);
        const staleness = getDockerComposeApplicationStaleness(app);
        const status: DockerApplicationStatus =
          attentionCount > 0 || staleness ? 'attention' : allRunning ? 'running' : 'other';
        const variant: DockerApplicationStatusVariant =
          attentionCount > 0 && hasCritical
            ? 'danger'
            : status === 'attention'
              ? 'warning'
              : status === 'running'
                ? 'success'
                : 'muted';
        const statusLabel =
          attentionCount > 0
            ? `${attentionCount} ${attentionCount === 1 ? 'needs' : 'need'} attention`
            : (staleness?.label ??
              (status === 'other' ? 'Not all running' : allHealthy ? 'Healthy' : 'Running'));
        const statusDetail = [
          status === 'other' ? 'Not all containers report running.' : statusLabel,
          staleness?.detail,
        ]
          .filter(Boolean)
          .join(' · ');
        const searchHaystack = [
          app.project,
          hostLabel,
          staleness?.label ?? '',
          staleness?.detail ?? '',
          ...app.containers.map((container) => container.name),
        ]
          .join(' ')
          .toLowerCase();
        return {
          path,
          app,
          hostLabel,
          serviceCount,
          attentionCount,
          staleness,
          status,
          variant,
          statusLabel,
          statusDetail,
          searchHaystack,
        };
      })
      .sort(
        (left, right) =>
          right.attentionCount - left.attentionCount ||
          Number(Boolean(right.staleness)) - Number(Boolean(left.staleness)) ||
          left.app.project.localeCompare(right.app.project),
      ),
  );

  const entriesByPath = createMemo(
    () => new Map(appEntries().map((entry) => [entry.path, entry] as const)),
  );

  const selection = createMemo(() => {
    if (typeof params.runtime !== 'string' || typeof params.project !== 'string') return undefined;
    return entriesByPath().get(applicationPath({ hostId: params.runtime, project: params.project }))
      ?.app;
  });

  const filterEntries = (filter: DockerApplicationStatusFilter) => {
    const needle = search().trim().toLowerCase();
    return appEntries().filter((entry) => {
      if (filter !== 'all' && entry.status !== filter) return false;
      if (!needle) return true;
      return entry.searchHaystack.includes(needle);
    });
  };

  const filteredEntries = createMemo(() => filterEntries(statusFilter()));
  // Every live update builds new entries. Rows key on the path, so a row and
  // the keyboard focus inside it survive the update.
  const filteredPaths = createMemo(() => filteredEntries().map((entry) => entry.path));
  const hasStaleDisplayedApplications = createMemo(() =>
    filteredEntries().some((entry) => Boolean(entry.staleness)),
  );
  const collectionErrorDisplayedEntries = createMemo(() =>
    hasStaleDisplayedApplications()
      ? filteredEntries().filter((entry) => isDockerCollectionErrorNotice(entry.staleness))
      : [],
  );
  const staleDisplayedEntries = createMemo(() =>
    hasStaleDisplayedApplications()
      ? filteredEntries().filter(
          (entry) => Boolean(entry.staleness) && !isDockerCollectionErrorNotice(entry.staleness),
        )
      : [],
  );
  const hasCollectionErrorDisplayedApplications = () =>
    collectionErrorDisplayedEntries().length > 0;
  const hasQuietStaleDisplayedApplications = () => staleDisplayedEntries().length > 0;
  const collectionErrorDisplayedHosts = createMemo<StaleSourceItem[]>(() =>
    hasCollectionErrorDisplayedApplications()
      ? summarizeStaleDockerApplicationHosts(collectionErrorDisplayedEntries())
      : [],
  );
  const staleDisplayedHosts = createMemo<StaleSourceItem[]>(() =>
    hasQuietStaleDisplayedApplications()
      ? summarizeStaleDockerApplicationHosts(staleDisplayedEntries())
      : [],
  );
  const countForStatus = (value: DockerApplicationStatusFilter) => filterEntries(value).length;
  const hasActiveFilters = () => search().trim().length > 0 || statusFilter() !== 'all';
  const resetFilters = () => {
    setSearch('');
    setStatusFilter('all');
  };

  return (
    <Show
      when={params.runtime || params.project}
      fallback={
        <Show
          when={appEntries().length > 0}
          fallback={
            <PlatformTableEmptyState
              icon={<LayersIcon class="h-6 w-6 text-slate-400" />}
              title="No Compose applications reported"
              description="No Compose projects reported. Standalone containers appear in Overview."
            />
          }
        >
          <div class="space-y-3">
            <PlatformTableToolbar
              search={search}
              onSearchChange={setSearch}
              searchPlaceholder="Search Compose applications or hosts"
              status={statusFilter()}
              onStatusChange={setStatusFilter}
              statusOptions={withPlatformStatusCounts(
                DOCKER_APPLICATION_FILTER_OPTIONS,
                countForStatus,
              )}
              visible={filteredEntries().length}
              total={appEntries().length}
              rowNoun="applications"
              hasActiveFilters={hasActiveFilters()}
              onResetFilters={resetFilters}
            />

            <Show
              when={filteredEntries().length > 0}
              fallback={
                <PlatformTableEmptyState
                  icon={<LayersIcon class="h-6 w-6 text-slate-400" />}
                  title="No applications match current filters"
                  description="Adjust the search or status filter to see more Compose applications."
                  actions={<PlatformTableResetFiltersButton onReset={resetFilters} />}
                />
              }
            >
              <Show when={hasCollectionErrorDisplayedApplications()}>
                <DisclosureNotice
                  tone="warning"
                  role="status"
                  data-testid="docker-applications-collection-error-notice"
                  headline="Some Compose application collections failed."
                >
                  Affected service, container, and status figures reflect the last successful Docker
                  report, not current conditions.
                  <DockerApplicationsStaleDetail
                    items={collectionErrorDisplayedHosts()}
                    testId="docker-applications-collection-error-notice-detail"
                  />
                </DisclosureNotice>
              </Show>
              <Show when={hasQuietStaleDisplayedApplications()}>
                <DisclosureNotice
                  tone="warning"
                  role="status"
                  data-testid="docker-applications-stale-notice"
                  headline="Some Compose application readings are stale."
                >
                  Affected service, container, and status figures reflect the last successful Docker
                  report, not current conditions.
                  <DockerApplicationsStaleDetail items={staleDisplayedHosts()} />
                </DisclosureNotice>
              </Show>
              <PlatformTableShell
                title="Compose applications"
                tableClass="min-w-full table-fixed text-xs md:min-w-[780px]"
                header={
                  <>
                    <TableHead
                      class={`${getPlatformTableHeadClassForKind('name')} platform-table-mobile-w-38 md:w-[30%]`}
                    >
                      Application
                    </TableHead>
                    <TableHead
                      class={`${getPlatformTableHeadClassForKind('text')} platform-table-mobile-w-25 md:w-[22%]`}
                    >
                      Host
                    </TableHead>
                    <TableHead
                      class={`${getPlatformTableHeadClassForKind('numeric-value')} hidden sm:table-cell md:w-[11%]`}
                    >
                      Services
                    </TableHead>
                    <TableHead
                      class={`${getPlatformTableHeadClassForKind('numeric-value')} hidden sm:table-cell md:w-[12%]`}
                    >
                      Containers
                    </TableHead>
                    <TableHead
                      class={`${getPlatformTableHeadClassForKind('text')} platform-table-mobile-w-30 md:w-[21%]`}
                    >
                      Status
                    </TableHead>
                    <TableHead class="platform-table-phone-hidden w-8">
                      <span class="sr-only">Open</span>
                    </TableHead>
                  </>
                }
                body={
                  <For each={filteredPaths()}>
                    {(path) => {
                      const entry = createMemo<ReturnType<typeof appEntries>[number]>(
                        (previous) => entriesByPath().get(path) ?? previous,
                        entriesByPath().get(path)!,
                      );
                      return (
                        <TableRow
                          class="cursor-pointer text-[11px] sm:text-xs"
                          data-docker-application-row={entry().app.project}
                          onClick={(event) => {
                            if ((event.target as HTMLElement | null)?.closest('a,button')) return;
                            navigate(entry().path);
                          }}
                        >
                          <TableCell class={getPlatformTableCellClassForKind('name')}>
                            <div class="flex min-w-0 items-start gap-2 sm:items-center">
                              <StatusDot
                                size="sm"
                                variant={entry().variant}
                                title={entry().statusDetail}
                                class="mt-1 sm:mt-0"
                                ariaHidden
                              />
                              <div class="flex min-w-0 flex-1 flex-col items-start gap-0.5 sm:flex-row sm:items-center sm:gap-2">
                                <A
                                  href={entry().path}
                                  class="-my-1.5 block max-w-full truncate rounded-xs py-1.5 font-semibold text-base-content hover:text-blue-600 hover:underline focus-visible:outline-solid focus-visible:outline-2 focus-visible:outline-offset-2 focus-visible:outline-blue-500 dark:hover:text-blue-400"
                                  title={entry().app.project}
                                >
                                  {entry().app.project}
                                </A>
                                <Show when={entry().attentionCount > 0 && entry().staleness}>
                                  <DockerStaleDataCue
                                    notice={entry().staleness}
                                    scope="application"
                                  />
                                </Show>
                              </div>
                            </div>
                          </TableCell>
                          <TableCell class={getPlatformTableCellClassForKind('text')}>
                            <span class="block truncate text-muted" title={entry().hostLabel}>
                              {entry().hostLabel}
                            </span>
                          </TableCell>
                          <TableCell
                            class={`${getPlatformTableCellClassForKind('numeric-value')} hidden text-base-content tabular-nums sm:table-cell`}
                          >
                            <Show when={entry().serviceCount > 0} fallback="—">
                              <span
                                class={entry().staleness ? 'last-known-reading' : undefined}
                                title={entry().staleness?.detail}
                                data-services-reading={entry().staleness ? 'last-known' : 'current'}
                              >
                                {entry().serviceCount}
                                <Show when={entry().staleness}>
                                  <span class="sr-only">, last known</span>
                                </Show>
                              </span>
                            </Show>
                          </TableCell>
                          <TableCell
                            class={`${getPlatformTableCellClassForKind('numeric-value')} hidden text-base-content tabular-nums sm:table-cell`}
                          >
                            <span
                              class={entry().staleness ? 'last-known-reading' : undefined}
                              title={entry().staleness?.detail}
                              data-containers-reading={entry().staleness ? 'last-known' : 'current'}
                            >
                              {entry().app.containers.length}
                              <Show when={entry().staleness}>
                                <span class="sr-only">, last known</span>
                              </Show>
                            </span>
                          </TableCell>
                          <TableCell class={getPlatformTableCellClassForKind('text')}>
                            <Show
                              when={entry().attentionCount === 0 && entry().staleness}
                              fallback={
                                <span
                                  class={`inline-flex items-center rounded-full px-2 py-0.5 text-[11px] font-medium ${APPLICATION_STATUS_PILL_CLASSES[entry().variant]}`}
                                  title={entry().statusDetail}
                                  data-docker-application-attention-pill={
                                    entry().attentionCount > 0 ? '' : undefined
                                  }
                                >
                                  {entry().statusLabel}
                                </span>
                              }
                            >
                              {(stale) => (
                                <DockerStaleCueBadge
                                  notice={stale()}
                                  class={`inline-flex items-center rounded-full px-2 py-0.5 text-[11px] font-medium ${APPLICATION_STATUS_PILL_CLASSES[entry().variant]}`}
                                  pillAttr
                                />
                              )}
                            </Show>
                          </TableCell>
                          <TableCell class="platform-table-phone-hidden text-right text-muted">
                            <ChevronRightIcon
                              class="ml-auto h-4 w-4 transition-transform group-hover:translate-x-0.5 group-hover:text-base-content"
                              aria-hidden="true"
                            />
                          </TableCell>
                        </TableRow>
                      );
                    }}
                  </For>
                }
              />
            </Show>
          </div>
        </Show>
      }
    >
      <Show
        when={selection()}
        fallback={
          <div class="space-y-2 rounded-lg border border-border bg-surface p-6 text-sm">
            <p class="font-medium text-base-content">
              This application is missing from the current Docker inventory.
            </p>
            <p class="text-muted">
              It may have been stopped, removed, or reported under another host.
            </p>
            <A
              href={applicationsPath}
              class="inline-flex items-center rounded-sm font-medium text-blue-600 hover:underline focus-visible:outline-solid focus-visible:outline-2 focus-visible:outline-offset-2 focus-visible:outline-blue-500 dark:text-blue-400"
            >
              All applications
            </A>
          </div>
        }
      >
        {(app) => <ApplicationDetail app={app()} refresh={props.refresh} />}
      </Show>
    </Show>
  );
}
