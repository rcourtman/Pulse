import { A, useLocation, useSearchParams } from '@solidjs/router';
import AlertTriangle from 'lucide-solid/icons/triangle-alert';
import { For, Show, createEffect, createMemo, createSignal, type Accessor } from 'solid-js';
import { buildInfrastructureAgentUpdatesPath } from '@/components/Settings/infrastructureWorkspaceModel';
import { getPlatformIcon } from '@/features/platformPage/platformIcon';
import { PlatformOutdatedAgentNotice } from '@/features/platformPage/PlatformOutdatedAgentNotice';
import {
  collectOutdatedAgentHosts,
  formatAgentVersionDisplay,
} from '@/features/platformPage/agentVersion';
import { InlineNotice } from '@/components/shared/InlineNotice';
import { useRecoveryPoints } from '@/hooks/useRecoveryPoints';
import { TRUENAS_QUERY_PARAMS } from '@/routing/resourceLinks';
import { useUnifiedResources, type UnifiedResourceFacets } from '@/hooks/useUnifiedResources';
import { updateStore } from '@/stores/updates';
import type { Resource } from '@/types/resource';
import { getResourceStaleness } from '@/features/platformPage/resourceStaleness';
import { getResourceSourceStatus } from '@/utils/resourceSourceHealth';
import {
  describeStaleSourceItems,
  summarizeStaleSourceItems,
  type StaleSourceItem,
} from '@/features/platformPage/staleSourceSummary';
import { useRelativeTimeNow } from '@/utils/relativeTimeClock';
import {
  PlatformErrorState,
  PlatformSectionTabs,
  PlatformTableEmptyState,
  PlatformTableLoadingState,
} from '@/features/platformPage/sharedPlatformPage';
import { TrueNASAppsTable } from './TrueNASAppsTable';
import { TrueNASAlertsTable } from './TrueNASAlertsTable';
import { TrueNASProblemsNotice } from './TrueNASProblemsNotice';
import { TrueNASNetworkSharesTable } from './TrueNASNetworkSharesTable';
import { TrueNASProtectionTable } from './TrueNASProtectionTable';
import { TrueNASServicesTable } from './TrueNASServicesTable';
import { TrueNASStorageTopologyTable } from './TrueNASStorageTopologyTable';
import { TrueNASSystemsTable } from './TrueNASSystemsTable';
import { TrueNASVirtualMachinesTable } from './TrueNASVirtualMachinesTable';
import {
  TRUENAS_TAB_SPECS,
  buildTrueNASPageModel,
  describeTrueNASUnread,
  getTrueNASPageTabSpecs,
  getTrueNASStaleNotice,
  listTrueNASFailedReplications,
  listTrueNASServicesDown,
  type TrueNASPageModel,
  type TrueNASPageTabId,
  type TrueNASStorageKindFilter,
} from './truenasPageModel';

// `pool` and `dataset` collapse into `storage` at the API boundary
// (with `storage.topology` differentiating them) — they are not
// first-class type tokens and including them triggers a 400 from
// `/api/resources`. The page model still buckets by topology
// client-side. Canonical TrueNAS systems retain `truenas` in their merged
// source set even when a Pulse agent enriches the same appliance, so the page
// can stay provider-scoped without hydrating every agent in the estate.
const TRUENAS_RESOURCE_QUERY_BY_TAB: Record<TrueNASPageTabId, string> = {
  overview: 'source=truenas&type=agent,vm,app-container,network-share,storage,physical_disk',
  storage: 'source=truenas&type=agent,storage,physical_disk',
  services: 'source=truenas&type=agent',
  apps: 'source=truenas&type=agent,app-container',
  vms: 'source=truenas&type=agent,vm',
  shares: 'source=truenas&type=agent,network-share',
  protection: 'source=truenas&type=agent',
};
const TRUENAS_PLATFORM_FILTER = 'truenas';
const VALID_TABS = new Set<TrueNASPageTabId>(TRUENAS_TAB_SPECS.map((tab) => tab.id));

const TrueNASIcon = getPlatformIcon('truenas');
const truenasIcon = () => <TrueNASIcon class="h-6 w-6 text-slate-400" />;

type TrueNASReadingWarning = 'stale' | 'collection';

const getTrueNASReadingWarning = (resource: Resource): TrueNASReadingWarning | null => {
  if (!getTrueNASStaleNotice(resource)) return null;
  const rawStatus = getResourceSourceStatus(resource, TRUENAS_PLATFORM_FILTER)?.status;
  const status = typeof rawStatus === 'string' ? rawStatus.trim().toLowerCase() : '';
  // An explicit failure is actionable; elapsed time alone does not establish
  // a failed poll. Keep ordinary pending discovery quiet.
  if (status === 'error' || status === 'failed' || status === 'unauthorized') return 'collection';
  if (status === 'pending' && !getResourceStaleness(resource)) return null;
  return 'stale';
};

// Names the stale systems and the age of each one's last TrueNAS reading, so
// the notice says which appliance went quiet and for how long without
// hovering each row's badge. The age ticks with the shared clock; the line is
// not re-announced on each tick.
const TrueNASStaleReadingDetail = (props: {
  systems: readonly StaleSourceItem[];
  alertCount: number;
  testId: string;
}) => {
  const now = useRelativeTimeNow();
  const detail = () =>
    describeStaleSourceItems(props.systems, now(), {
      sourceLabel: 'TrueNAS',
      moreNoun: ['more system', 'more systems'],
      affectedCount: props.alertCount,
      affectedNoun: ['alert', 'alerts'],
    });
  return (
    <Show when={detail()}>
      {(text) => (
        <p class="text-xs font-medium leading-5" aria-live="off" data-testid={props.testId}>
          {text()}
        </p>
      )}
    </Show>
  );
};

export function TrueNASPageSurface() {
  const location = useLocation();
  const [searchParams, setSearchParams] = useSearchParams();
  const requestedTab = createMemo<TrueNASPageTabId>(() => {
    const segment = location.pathname.split('/').filter(Boolean)[1] as TrueNASPageTabId | undefined;
    return segment && VALID_TABS.has(segment) ? segment : 'overview';
  });
  const [navigationResources, setNavigationResources] = createSignal<Resource[]>([]);
  const [resourceFacets, setResourceFacets] = createSignal<UnifiedResourceFacets | null>(null);
  const navigationModel = createMemo(() => buildTrueNASPageModel(navigationResources()));
  const tabs = createMemo(() => {
    const facets = resourceFacets();
    if (!facets) {
      return navigationResources().length > 0
        ? getTrueNASPageTabSpecs(navigationModel())
        : TRUENAS_TAB_SPECS;
    }
    return getTrueNASPageTabSpecs(navigationModel(), {
      typeCounts: facets.byType,
    });
  });
  const activeTab = createMemo<TrueNASPageTabId>(() =>
    tabs().some((tab) => tab.id === requestedTab()) ? requestedTab() : 'overview',
  );
  const shouldHydrateTab = (tab: TrueNASPageTabId) => activeTab() === tab;
  const createTabResources = (tab: TrueNASPageTabId) =>
    useUnifiedResources({
      query: TRUENAS_RESOURCE_QUERY_BY_TAB[tab],
      cacheKey: `truenas-${tab}`,
      initialHydration: 'prefer-ws-then-rest',
      enabled: () => shouldHydrateTab(tab),
      realtimeEnabled: () => shouldHydrateTab(tab),
    });
  const tabResources = Object.fromEntries(
    TRUENAS_TAB_SPECS.map((tab) => [tab.id, createTabResources(tab.id)]),
  ) as Record<TrueNASPageTabId, ReturnType<typeof createTabResources>>;
  const resourceState = createMemo(() => tabResources[activeTab()]);
  const resources = () => resourceState().resources();
  const loading = () => resourceState().loading();
  const error = () => resourceState().error();
  const refetch = () => resourceState().refetch();
  createEffect(() => {
    const state = resourceState();
    setNavigationResources(state.resources());
    const nextFacets = state.facets?.();
    if (nextFacets) setResourceFacets(nextFacets);
  });
  const model = createMemo(() => buildTrueNASPageModel(resources()));
  const overviewWarnings = createMemo(() => {
    const summarize = (kind: TrueNASReadingWarning) => ({
      systems: summarizeStaleSourceItems(
        model().systems,
        TRUENAS_PLATFORM_FILTER,
        (system) => getTrueNASReadingWarning(system) === kind,
      ),
      alertCount: model().incidents.filter(
        ({ resource }) => getTrueNASReadingWarning(resource) === kind,
      ).length,
    });
    return { stale: summarize('stale'), collection: summarize('collection') };
  });
  const staleOverview = () => overviewWarnings().stale;
  const collectionOverview = () => overviewWarnings().collection;
  const hasStaleOverview = () =>
    staleOverview().systems.length > 0 || staleOverview().alertCount > 0;
  const hasCollectionOverview = () =>
    collectionOverview().systems.length > 0 || collectionOverview().alertCount > 0;
  const protection = useRecoveryPoints(() =>
    requestedTab() === 'protection' && model().systems.length > 0
      ? {
          platform: TRUENAS_PLATFORM_FILTER,
          page: 1,
          limit: 200,
        }
      : null,
  );
  // Replication runs only: a page of every recovery point can be all snapshots.
  const replicationRuns = useRecoveryPoints(() =>
    activeTab() === 'overview' && model().systems.length > 0
      ? { platform: TRUENAS_PLATFORM_FILTER, mode: 'remote', page: 1, limit: 200 }
      : null,
  );
  const servicesDown = createMemo(() => listTrueNASServicesDown(model().services));
  const unread = createMemo(() => describeTrueNASUnread(model().systems, activeTab()));
  // "No TrueNAS apps" would be a claim about a list Pulse never got.
  const emptyCopy = (noun: string, description: string) =>
    unread().length > 0
      ? {
          emptyTitle: `TrueNAS ${noun} not read`,
          emptyDescription: 'They appear here once Pulse can read them.',
        }
      : { emptyTitle: `No TrueNAS ${noun}`, emptyDescription: description };
  const failedReplications = createMemo(() =>
    listTrueNASFailedReplications(replicationRuns.points()),
  );
  const storageKindFilter = (): TrueNASStorageKindFilter => {
    const value = searchParams.kind;
    return value === 'volumes' || value === 'disks' ? value : 'all';
  };
  const setStorageKindFilter = (value: TrueNASStorageKindFilter) =>
    setSearchParams({ kind: value === 'all' ? null : value }, { replace: true });
  // Each tab's table search lives in the URL, so a link from a drawer or an
  // alert can open a tab already narrowed to one pool, app, VM or share.
  const search = () => {
    const value = searchParams[TRUENAS_QUERY_PARAMS.query];
    return typeof value === 'string' ? value : '';
  };
  const setSearch = (value: string) =>
    setSearchParams({ [TRUENAS_QUERY_PARAMS.query]: value || null }, { replace: true });
  const tableSearch = { search, onSearchChange: setSearch };
  const agentUpdateTargetVersion = createMemo(
    () => updateStore.versionInfo()?.agentUpdateTargetVersion,
  );
  const outdatedAgentHosts = createMemo(() =>
    collectOutdatedAgentHosts(model().systems, agentUpdateTargetVersion()),
  );
  const outdatedAgentUpdatePath = createMemo(() =>
    buildInfrastructureAgentUpdatesPath(outdatedAgentHosts().map((host) => host.agentId)),
  );
  const serverVersionDisplay = createMemo(() =>
    formatAgentVersionDisplay(agentUpdateTargetVersion()),
  );

  return (
    <div data-testid="truenas-page" class="pulse-wide-data-surface space-y-3">
      <PlatformSectionTabs tabs={tabs()} active={activeTab()} ariaLabel="TrueNAS sections" />

      <Show
        when={!loading() || model().resources.length > 0}
        fallback={
          <PlatformTableLoadingState
            title="Loading TrueNAS resources"
            description="Pulse is loading the TrueNAS resource snapshot."
          />
        }
      >
        <Show
          when={!error()}
          fallback={
            <PlatformErrorState
              title="Could not load TrueNAS resources"
              description="Refresh the resource snapshot or check the API connection state."
              onRefresh={() => void refetch()}
            />
          }
        >
          <Show
            when={model().resources.length > 0}
            fallback={
              <PlatformTableEmptyState
                icon={truenasIcon()}
                title="No TrueNAS systems"
                description="Add a TrueNAS connection in Settings or install the Pulse agent on a TrueNAS host."
              />
            }
          >
            <PlatformOutdatedAgentNotice
              hosts={outdatedAgentHosts()}
              targetVersion={serverVersionDisplay()}
              missingLabel="fixes and system details"
              copyVariant="latest-detail"
              actionHref={outdatedAgentUpdatePath()}
              actionLabel="Open agent upgrade commands"
            />
            <Show when={unread().length > 0}>
              <InlineNotice tone="warning" role="status" data-testid="truenas-unread-notice">
                <For each={unread()}>{(line) => <p>{line}</p>}</For>
              </InlineNotice>
            </Show>
            <Show when={activeTab() === 'overview'}>
              <div class="space-y-4">
                <Show when={hasStaleOverview() || hasCollectionOverview()}>
                  <div
                    role="status"
                    class="flex items-start gap-2 rounded-xs border border-amber-300 bg-amber-50/70 px-3 py-2.5 text-amber-950 dark:border-amber-900/70 dark:bg-amber-950/20 dark:text-amber-100"
                  >
                    <AlertTriangle class="mt-0.5 h-4 w-4 shrink-0" aria-hidden="true" />
                    <div class="min-w-0 space-y-2">
                      <Show when={hasStaleOverview()}>
                        <div data-testid="truenas-overview-stale-notice">
                          <p class="text-sm font-semibold">Some TrueNAS readings are stale</p>
                          <p class="text-xs leading-5">
                            An online Pulse agent does not confirm that TrueNAS is still updating.
                            Health alerts may be missing or still reflect an earlier poll.
                          </p>
                          <TrueNASStaleReadingDetail
                            systems={staleOverview().systems}
                            alertCount={staleOverview().alertCount}
                            testId="truenas-overview-stale-detail"
                          />
                        </div>
                      </Show>
                      <Show when={hasCollectionOverview()}>
                        <div data-testid="truenas-overview-collection-notice">
                          <p class="text-sm font-semibold">TrueNAS collection failed</p>
                          <p class="text-xs leading-5">
                            Health alerts may be missing or out of date. Check the affected TrueNAS
                            connections in Settings, even if the Pulse agent is online.
                          </p>
                          <TrueNASStaleReadingDetail
                            systems={collectionOverview().systems}
                            alertCount={collectionOverview().alertCount}
                            testId="truenas-overview-collection-detail"
                          />
                        </div>
                      </Show>
                      <A
                        href="/docs/TRUENAS#stale-truenas-data"
                        class="inline-block text-xs font-medium underline underline-offset-2"
                      >
                        How to check TrueNAS polling
                      </A>
                    </div>
                  </div>
                </Show>
                <TrueNASProblemsNotice
                  servicesDown={servicesDown()}
                  failedReplications={failedReplications()}
                />
                <TrueNASSystemsTable
                  systems={model().systems}
                  scope={model().resources}
                  emptyIcon={truenasIcon()}
                  emptyTitle="No TrueNAS systems"
                  emptyDescription="TrueNAS systems appear here once a TrueNAS connection reports its top-level appliance."
                  showToolbar={false}
                />
                <Show when={model().incidents.length > 0}>
                  <TrueNASAlertsTable
                    incidents={model().incidents}
                    scope={model().resources}
                    emptyIcon={truenasIcon()}
                    emptyTitle="No active TrueNAS alerts"
                    emptyDescription="TrueNAS health alerts appear here when the TrueNAS API reports active system, pool, or disk incidents."
                  />
                </Show>
              </div>
            </Show>
            <Show when={activeTab() === 'storage'}>
              <TrueNASStorage
                model={model}
                {...tableSearch}
                kindFilter={storageKindFilter()}
                onKindFilterChange={setStorageKindFilter}
              />
            </Show>
            <Show when={activeTab() === 'services'}>
              <TrueNASServicesTable
                {...tableSearch}
                services={model().services}
                emptyIcon={truenasIcon()}
                {...emptyCopy(
                  'services',
                  'System services appear here once the TrueNAS API reports service.query inventory.',
                )}
              />
            </Show>
            <Show when={activeTab() === 'apps'}>
              <TrueNASAppsTable
                {...tableSearch}
                apps={model().apps}
                scope={model().resources}
                emptyIcon={truenasIcon()}
                {...emptyCopy(
                  'apps',
                  'Apps appear here once the TrueNAS API reports app.query inventory.',
                )}
              />
            </Show>
            <Show when={activeTab() === 'vms'}>
              <TrueNASVirtualMachinesTable
                {...tableSearch}
                vms={model().vms}
                scope={model().resources}
                emptyIcon={truenasIcon()}
                {...emptyCopy(
                  'VMs',
                  'VMs appear here once the TrueNAS API reports vm.query inventory.',
                )}
              />
            </Show>
            <Show when={activeTab() === 'shares'}>
              <TrueNASNetworkSharesTable
                {...tableSearch}
                shares={model().shares}
                scope={model().resources}
                emptyIcon={truenasIcon()}
                {...emptyCopy(
                  'shares',
                  'Shares appear here once the TrueNAS API reports SMB or NFS sharing inventory.',
                )}
              />
            </Show>
            <Show when={activeTab() === 'protection'}>
              <TrueNASProtection
                recoveryPoints={protection}
                systems={model().systems}
                {...emptyCopy(
                  'snapshots or replication',
                  'ZFS snapshots and replication tasks appear here once the TrueNAS API reports snapshot or replication activity.',
                )}
                {...tableSearch}
              />
            </Show>
          </Show>
        </Show>
      </Show>
    </div>
  );
}

interface TrueNASTableSearchProps {
  search?: () => string;
  onSearchChange?: (value: string) => void;
}

interface TrueNASStorageProps extends TrueNASTableSearchProps {
  model: Accessor<TrueNASPageModel>;
  kindFilter: TrueNASStorageKindFilter;
  onKindFilterChange: (value: TrueNASStorageKindFilter) => void;
}

function TrueNASStorage(props: TrueNASStorageProps) {
  return (
    <TrueNASStorageTopologyTable
      search={props.search}
      onSearchChange={props.onSearchChange}
      resources={props.model().resources}
      scope={props.model().resources}
      emptyIcon={truenasIcon()}
      emptyTitle="No TrueNAS storage inventory"
      emptyDescription="Pools, datasets, and physical disks appear here once the TrueNAS API reports storage inventory."
      kindFilter={props.kindFilter}
      onKindFilterChange={props.onKindFilterChange}
    />
  );
}

function TrueNASProtection(
  props: {
    recoveryPoints: ReturnType<typeof useRecoveryPoints>;
    systems: Resource[];
    emptyTitle: string;
    emptyDescription: string;
  } & TrueNASTableSearchProps,
) {
  return (
    <TrueNASProtectionTable
      search={props.search}
      onSearchChange={props.onSearchChange}
      points={props.recoveryPoints.points()}
      systems={props.systems}
      loading={props.recoveryPoints.response.loading}
      error={props.recoveryPoints.response.error}
      onRefresh={() => void props.recoveryPoints.refetch()}
      emptyIcon={truenasIcon()}
      emptyTitle={props.emptyTitle}
      emptyDescription={props.emptyDescription}
    />
  );
}

export default TrueNASPageSurface;
