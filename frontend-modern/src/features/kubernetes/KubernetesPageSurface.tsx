import { AlertTriangle } from 'lucide-solid';
import { useLocation, useSearchParams } from '@solidjs/router';
import { Show, createEffect, createMemo, createSignal, type Accessor } from 'solid-js';
import { ButtonLink } from '@/components/shared/Button';
import { buildInfrastructureAgentUpdatesPath } from '@/components/Settings/infrastructureWorkspaceModel';
import { PlatformConnectAction } from '@/features/platformPage/PlatformConnectAction';
import type { FilterDef } from '@/components/shared/FilterBar';
import { getPlatformIcon } from '@/features/platformPage/platformIcon';
import { PlatformOutdatedAgentNotice } from '@/features/platformPage/PlatformOutdatedAgentNotice';
import {
  collectOutdatedAgentHosts,
  formatAgentVersionDisplay,
} from '@/features/platformPage/agentVersion';
import {
  describeStaleSourceItems,
  summarizeStaleSourceItems,
} from '@/features/platformPage/staleSourceSummary';
import { useWebSocket } from '@/contexts/appRuntime';
import { useUnifiedResources, type UnifiedResourceFacets } from '@/hooks/useUnifiedResources';
import { buildKubernetesPath, KUBERNETES_QUERY_PARAMS } from '@/routing/resourceLinks';
import { useAlertsActivation } from '@/stores/alertsActivation';
import { updateStore } from '@/stores/updates';
import { useRelativeTimeNow } from '@/utils/relativeTimeClock';
import { asTrimmedString } from '@/utils/stringUtils';
import {
  PLATFORM_HEALTH_FILTER_OPTIONS,
  PlatformErrorState,
  PlatformSectionTabs,
  PlatformTableEmptyState,
  PlatformTableLoadingState,
  PlatformTableResetFiltersButton,
  PlatformTableToolbar,
  type PlatformTableFilterOption,
  withPlatformStatusCounts,
} from '@/features/platformPage/sharedPlatformPage';
import type { Resource } from '@/types/resource';
import { buildPlatformResourceSearchSuggestions } from '@/features/platformPage/platformSearchSuggestions';
import { KubernetesAlertsTable } from './KubernetesAlertsTable';
import { KubernetesAutoscalingTable } from './KubernetesAutoscalingTable';
import { KubernetesClustersTable } from './KubernetesClustersTable';
import { KubernetesConfigTable } from './KubernetesConfigTable';
import { KubernetesControllersTable } from './KubernetesControllersTable';
import { KubernetesDeploymentsTable } from './KubernetesDeploymentsTable';
import { KubernetesEventsTable } from './KubernetesEventsTable';
import { KubernetesNetworkingTable } from './KubernetesNetworkingTable';
import { KubernetesNodesTable } from './KubernetesNodesTable';
import { KubernetesPodsTable } from './KubernetesPodsTable';
import { KubernetesPolicyTable } from './KubernetesPolicyTable';
import { KubernetesServicesTable } from './KubernetesServicesTable';
import { KubernetesStorageTable } from './KubernetesStorageTable';
import {
  KUBERNETES_TAB_SPECS,
  buildKubernetesPageModel,
  getKubernetesNodesNeedingAttention,
  filterKubernetesResources,
  getKubernetesPageTabSpecs,
  getKubernetesSourceFreshnessKind,
  isKubernetesWorkloadAttention,
  matchesKubernetesConfigCategory,
  matchesKubernetesServiceCategory,
  resolveKubernetesPageTabId,
  type KubernetesConfigCategoryFilter,
  type KubernetesPageModel,
  type KubernetesPageTabId,
  type KubernetesResourceStatusFilter,
  type KubernetesServiceCategoryFilter,
} from './kubernetesPageModel';

const KUBERNETES_SERVICE_CATEGORY_OPTIONS: PlatformTableFilterOption<KubernetesServiceCategoryFilter>[] =
  [
    { value: 'all', label: 'All' },
    { value: 'service', label: 'Services' },
    { value: 'ingress', label: 'Ingresses' },
    { value: 'endpoint', label: 'Endpoints' },
  ];

const KUBERNETES_CONFIG_CATEGORY_OPTIONS: PlatformTableFilterOption<KubernetesConfigCategoryFilter>[] =
  [
    { value: 'all', label: 'All' },
    { value: 'namespace', label: 'Namespaces' },
    { value: 'config', label: 'Config & Secrets' },
    { value: 'access', label: 'Access' },
    { value: 'policy', label: 'Policy' },
  ];

// Include `agent` rows so K8s nodes that the backend registry merged onto
// the linked agent host (sources=['agent','kubernetes']) still appear in the
// Nodes section of the Overview stack; the page model filters them down to
// those tagged kubernetes.
const KUBERNETES_RESOURCE_QUERY_BY_TAB: Record<KubernetesPageTabId, string> = {
  overview:
    'type=agent,k8s-cluster,k8s-node,pod,k8s-deployment,k8s-replicaset,k8s-statefulset,k8s-daemonset,k8s-job,k8s-cronjob,k8s-horizontal-pod-autoscaler&source=kubernetes',
  nodes: 'type=agent,k8s-cluster,k8s-node&source=kubernetes',
  workloads:
    'type=agent,k8s-cluster,k8s-node,pod,k8s-deployment,k8s-replicaset,k8s-statefulset,k8s-daemonset,k8s-job,k8s-cronjob,k8s-horizontal-pod-autoscaler&source=kubernetes',
  services: 'type=agent,k8s-cluster,k8s-service,k8s-ingress,k8s-endpoint-slice&source=kubernetes',
  storage:
    'type=agent,k8s-cluster,k8s-persistent-volume,k8s-persistent-volume-claim,k8s-storage-class&source=kubernetes',
  configuration:
    'type=agent,k8s-cluster,k8s-namespace,k8s-configmap,k8s-secret,k8s-serviceaccount,k8s-role,k8s-cluster-role,k8s-role-binding,k8s-cluster-role-binding,k8s-resource-quota,k8s-limit-range,k8s-network-policy,k8s-pod-disruption-budget&source=kubernetes',
  events: 'type=agent,k8s-cluster,k8s-event&source=kubernetes',
};

const KubernetesIcon = getPlatformIcon('kubernetes');
const k8sIcon = () => <KubernetesIcon class="h-6 w-6 text-slate-400" />;

export function KubernetesPageSurface() {
  const location = useLocation();
  const requestedTab = createMemo<KubernetesPageTabId>(() => {
    const segment = location.pathname.split('/').filter(Boolean)[1];
    return resolveKubernetesPageTabId(segment);
  });
  const [navigationResources, setNavigationResources] = createSignal<Resource[]>([]);
  const [resourceFacets, setResourceFacets] = createSignal<UnifiedResourceFacets | null>(null);
  const navigationModel = createMemo(() => buildKubernetesPageModel(navigationResources()));
  const tabs = createMemo(() => {
    const facets = resourceFacets();
    return facets
      ? getKubernetesPageTabSpecs(navigationModel(), facets.byType)
      : navigationResources().length > 0
        ? getKubernetesPageTabSpecs(navigationModel())
        : KUBERNETES_TAB_SPECS;
  });
  const activeTab = createMemo<KubernetesPageTabId>(() =>
    tabs().some((tab) => tab.id === requestedTab()) ? requestedTab() : 'overview',
  );
  const shouldHydrateTab = (tab: KubernetesPageTabId) => activeTab() === tab;
  const createTabResources = (tab: KubernetesPageTabId) =>
    useUnifiedResources({
      query: KUBERNETES_RESOURCE_QUERY_BY_TAB[tab],
      cacheKey: `kubernetes-${tab}`,
      initialHydration: 'prefer-ws-then-rest',
      enabled: () => shouldHydrateTab(tab),
      realtimeEnabled: () => shouldHydrateTab(tab),
    });
  const overviewResources = createTabResources('overview');
  const nodeResources = createTabResources('nodes');
  const workloadResources = createTabResources('workloads');
  const serviceResources = createTabResources('services');
  const storageResources = createTabResources('storage');
  const configurationResources = createTabResources('configuration');
  const eventResources = createTabResources('events');
  const resourceState = createMemo(() => {
    switch (activeTab()) {
      case 'nodes':
        return nodeResources;
      case 'workloads':
        return workloadResources;
      case 'services':
        return serviceResources;
      case 'storage':
        return storageResources;
      case 'configuration':
        return configurationResources;
      case 'events':
        return eventResources;
      default:
        return overviewResources;
    }
  });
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
  const model = createMemo(() => buildKubernetesPageModel(resources()));
  const toolbar = createKubernetesSharedToolbar();
  const controllerResources = createMemo(() => getKubernetesControllerResources(model()));
  const agentUpdateTargetVersion = createMemo(
    () => updateStore.versionInfo()?.agentUpdateTargetVersion,
  );
  const outdatedAgentHosts = createMemo(() =>
    collectOutdatedAgentHosts(model().nodes, agentUpdateTargetVersion()),
  );
  const outdatedAgentUpdatePath = createMemo(() =>
    buildInfrastructureAgentUpdatesPath(outdatedAgentHosts().map((host) => host.agentId)),
  );
  const serverVersionDisplay = createMemo(() =>
    formatAgentVersionDisplay(agentUpdateTargetVersion()),
  );

  return (
    <div data-testid="kubernetes-page" class="pulse-wide-data-surface space-y-3">
      <PlatformSectionTabs tabs={tabs()} active={activeTab()} ariaLabel="Kubernetes sections" />

      <Show
        when={!loading() || model().resources.length > 0}
        fallback={
          <PlatformTableLoadingState
            title="Loading Kubernetes resources"
            description="Pulse is loading the Kubernetes resource snapshot."
          />
        }
      >
        <Show
          when={!error()}
          fallback={
            <PlatformErrorState
              title="Could not load Kubernetes resources"
              description="Refresh the resource snapshot or check the API connection state."
              onRefresh={() => void refetch()}
            />
          }
        >
          <Show
            when={model().resources.length > 0}
            fallback={
              <PlatformTableEmptyState
                icon={k8sIcon()}
                title="No Kubernetes clusters"
                description="Install Pulse Agent in a cluster to see its nodes and workloads here."
                actions={<PlatformConnectAction step="kubernetes" label="Set up Kubernetes" />}
              />
            }
          >
            <PlatformOutdatedAgentNotice
              hosts={outdatedAgentHosts()}
              targetVersion={serverVersionDisplay()}
              missingLabel="Kubernetes nodes, workloads, services, storage, configuration, and events"
              actionHref={outdatedAgentUpdatePath()}
              actionLabel="Open agent upgrade commands"
              subjectSingular="node"
              subjectPlural="nodes"
            />
            <Show when={activeTab() !== 'overview'}>
              <KubernetesStaleReadingsBanner model={model} />
            </Show>
            <Show when={activeTab() === 'overview'}>
              <div class="space-y-4">
                <KubernetesStaleReadingsBanner model={model} />
                <KubernetesOverview model={model} />
              </div>
            </Show>
            <Show when={activeTab() === 'nodes'}>
              <KubernetesNodes model={model} />
            </Show>
            <Show when={activeTab() === 'workloads'}>
              <KubernetesWorkloads model={model()} controllers={controllerResources()} />
            </Show>
            <Show when={activeTab() === 'services'}>
              <KubernetesServices model={model()} />
            </Show>
            <Show when={activeTab() === 'storage'}>
              <KubernetesStorageTable
                resources={model().storage}
                search={toolbar.search}
                onSearchChange={toolbar.setSearch}
                emptyIcon={k8sIcon()}
                emptyTitle="No Kubernetes volume resources reported"
                emptyDescription="StorageClasses, persistent volumes, and claims appear here once the agent can read storage inventory."
              />
            </Show>
            <Show when={activeTab() === 'configuration'}>
              <KubernetesConfiguration model={model()} />
            </Show>
            <Show when={activeTab() === 'events'}>
              <KubernetesEventsTable
                resources={model().events}
                search={toolbar.search}
                onSearchChange={toolbar.setSearch}
                emptyIcon={k8sIcon()}
                emptyTitle="No events reported"
                emptyDescription="Events appear here when the agent can read the Kubernetes Events API."
              />
            </Show>
          </Show>
        </Show>
      </Show>
    </div>
  );
}

const resolveKubernetesClusterName = (cluster: Resource): string =>
  asTrimmedString(cluster.kubernetes?.clusterName) || asTrimmedString(cluster.name) || cluster.id;

type KubernetesReadingGroup = { clusters: Resource[]; otherCount: number };

// Keep the last report's age and source name visible without hovering a row.
// The age uses the shared clock and isn't separately announced on each tick.
const KubernetesStaleReadingDetail = (props: { group: KubernetesReadingGroup; testId: string }) => {
  const now = useRelativeTimeNow();
  const clusters = createMemo(() =>
    summarizeStaleSourceItems(
      props.group.clusters.map((cluster) => ({
        ...cluster,
        name: resolveKubernetesClusterName(cluster),
      })),
      'kubernetes',
      () => true,
    ),
  );
  const detail = () =>
    describeStaleSourceItems(clusters(), now(), {
      sourceLabel: 'Kubernetes',
      moreNoun: ['more cluster', 'more clusters'],
      affectedCount: props.group.otherCount,
      affectedNoun: ['resource', 'resources'],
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

function KubernetesStaleReadingsBanner(props: { model: Accessor<KubernetesPageModel> }) {
  const warnings = createMemo(() => {
    const stale: KubernetesReadingGroup = { clusters: [], otherCount: 0 };
    const collection: KubernetesReadingGroup = { clusters: [], otherCount: 0 };
    for (const resource of props.model().resources) {
      const kind = getKubernetesSourceFreshnessKind(resource);
      if (!kind) continue;
      const group = kind === 'stale' ? stale : collection;
      if (resource.type === 'k8s-cluster') group.clusters.push(resource);
      else group.otherCount++;
    }
    return {
      stale: stale.clusters.length || stale.otherCount ? stale : null,
      collection: collection.clusters.length || collection.otherCount ? collection : null,
    };
  });

  return (
    <Show when={warnings().stale || warnings().collection}>
      <div
        role="status"
        data-testid="kubernetes-stale-readings-banner"
        class="flex items-start gap-2 rounded-xs border border-amber-300 bg-amber-50/70 px-3 py-2.5 text-amber-950 dark:border-amber-900/70 dark:bg-amber-950/20 dark:text-amber-100"
      >
        <AlertTriangle class="mt-0.5 h-4 w-4 shrink-0" aria-hidden="true" />
        <div class="min-w-0 space-y-2">
          <Show when={warnings().stale}>
            {(group) => (
              <div>
                <p class="text-sm font-semibold">Some Kubernetes readings are stale</p>
                <p class="text-xs leading-5">
                  Readiness and alerts may reflect an older report. Check that the Pulse agent is
                  still reporting Kubernetes data.
                </p>
                <KubernetesStaleReadingDetail
                  group={group()}
                  testId="kubernetes-stale-readings-detail"
                />
              </div>
            )}
          </Show>
          <Show when={warnings().collection}>
            {(group) => (
              <div>
                <p class="text-sm font-semibold">Some Kubernetes collection sources are degraded</p>
                <p class="text-xs leading-5">
                  Readiness and alerts may reflect an older report because Pulse could not refresh
                  Kubernetes data. Check the Pulse agent and cluster API connection.
                </p>
                <KubernetesStaleReadingDetail
                  group={group()}
                  testId="kubernetes-degraded-readings-detail"
                />
              </div>
            )}
          </Show>
        </div>
      </div>
    </Show>
  );
}

interface KubernetesOverviewProps {
  model: Accessor<KubernetesPageModel>;
}

const getKubernetesControllerResources = (model: KubernetesPageModel): Resource[] => [
  ...model.replicaSets,
  ...model.statefulSets,
  ...model.daemonSets,
  ...model.jobs,
  ...model.cronJobs,
];

type SharedToolbarState = {
  search: Accessor<string>;
  setSearch: (value: string) => void;
  status: Accessor<KubernetesResourceStatusFilter>;
  setStatus: (value: KubernetesResourceStatusFilter) => void;
  hasActiveFilters: Accessor<boolean>;
  resetFilters: (extraParams?: Record<string, string | null>) => void;
};

// Search and status live in the URL, like the namespace scope below, so the
// whole filter state is shareable and bookmarkable. That is what makes -term
// exclusions portable: search `-name`, bookmark the resulting URL, and the
// noisy rows stay hidden every time you open it. URL writes replace the
// history entry so typing does not pile up back-button states.
function createKubernetesSharedToolbar(): SharedToolbarState {
  const [searchParams, setSearchParams] = useSearchParams();
  const search = () => {
    const value = searchParams[KUBERNETES_QUERY_PARAMS.query];
    return typeof value === 'string' ? value : '';
  };
  const setSearch = (value: string) =>
    setSearchParams({ [KUBERNETES_QUERY_PARAMS.query]: value || null }, { replace: true });
  const status = (): KubernetesResourceStatusFilter => {
    const value = searchParams[KUBERNETES_QUERY_PARAMS.status];
    return value === 'online' || value === 'degraded' || value === 'offline' ? value : 'all';
  };
  const setStatus = (value: KubernetesResourceStatusFilter) =>
    setSearchParams(
      { [KUBERNETES_QUERY_PARAMS.status]: value === 'all' ? null : value },
      { replace: true },
    );
  const hasActiveFilters = createMemo(() => search().trim().length > 0 || status() !== 'all');
  // Reset must clear every URL param in ONE navigation. Consecutive
  // setSearchParams calls each merge against the pre-navigation URL (the
  // router commits inside an async transition), so a second call would
  // resurrect the params the first one just cleared. Callers pass the params
  // they own (e.g. namespace) instead of issuing their own follow-up write.
  const resetFilters = (extraParams?: Record<string, string | null>) =>
    setSearchParams(
      {
        [KUBERNETES_QUERY_PARAMS.query]: null,
        [KUBERNETES_QUERY_PARAMS.status]: null,
        ...extraParams,
      },
      { replace: true },
    );
  return { search, setSearch, status, setStatus, hasActiveFilters, resetFilters };
}

function countKubernetesVisible(
  sections: ReadonlyArray<Resource[]>,
  search: string,
  status: KubernetesResourceStatusFilter,
): number {
  let visible = 0;
  for (const section of sections) {
    visible += filterKubernetesResources(section, search, status).length;
  }
  return visible;
}

// The address carries the cluster's own id, or its name when it reports no id.
// Links from the search, the map, Patrol and alerts only know the cluster by
// its Pulse resource id, so that one is translated.
function resolveKubernetesClusterScope(
  value: string | string[] | undefined,
  clusters: readonly Resource[],
): string {
  if (typeof value !== 'string') return '';
  const cluster = clusters.find((candidate) => candidate.id === value);
  if (!cluster) return value;
  return (
    asTrimmedString(cluster.kubernetes?.clusterId) ||
    asTrimmedString(cluster.kubernetes?.clusterName) ||
    value
  );
}

type KubernetesInventoryScope = {
  scopedSections: Accessor<Resource[][]>;
  scopeFilters: Accessor<FilterDef[]>;
  hasActiveScope: Accessor<boolean>;
};

// Cluster and namespace scope for a shared-toolbar Kubernetes tab. The shared
// toolbar drives several stacked tables at once, so both facets pre-filter every
// section rather than living on any one table. URL-backed scope is shareable and
// bookmarkable, and lets the Overview cluster table drive the workload
// inventory beneath it.
function createKubernetesInventoryScope(
  sections: Accessor<Resource[][]>,
  clusters: Accessor<Resource[]>,
): KubernetesInventoryScope {
  const [searchParams, setSearchParams] = useSearchParams();
  const clusterFilter = createMemo(() =>
    resolveKubernetesClusterScope(searchParams[KUBERNETES_QUERY_PARAMS.cluster], clusters()),
  );
  const namespaceFilter = () => {
    const value = searchParams[KUBERNETES_QUERY_PARAMS.namespace];
    return typeof value === 'string' ? value : '';
  };
  const clusterOf = (resource: Resource) =>
    (resource.kubernetes?.clusterId ?? resource.kubernetes?.clusterName ?? '').trim();
  const namespaceOf = (resource: Resource) => (resource.kubernetes?.namespace ?? '').trim();
  const matchesCluster = (resource: Resource) => {
    const cluster = clusterFilter();
    return !cluster || clusterOf(resource) === cluster;
  };
  const matchesNamespace = (resource: Resource) => {
    const namespace = namespaceFilter();
    return !namespace || namespaceOf(resource) === namespace;
  };
  const clusterOptions = createMemo(() => {
    const clusters = new Map<string, string>();
    for (const section of sections()) {
      for (const resource of section) {
        const value = clusterOf(resource);
        if (!value) continue;
        const label = (resource.kubernetes?.clusterName ?? value).trim() || value;
        if (!clusters.has(value)) clusters.set(value, label);
      }
    }
    return [...clusters.entries()].sort((left, right) => left[1].localeCompare(right[1]));
  });
  const namespaceOptions = createMemo(() => {
    const seen = new Set<string>();
    for (const section of sections()) {
      for (const resource of section) {
        if (!matchesCluster(resource)) continue;
        const namespace = namespaceOf(resource);
        if (namespace) seen.add(namespace);
      }
    }
    return [...seen].sort((a, b) => a.localeCompare(b));
  });
  const scopedSections = createMemo<Resource[][]>(() =>
    sections().map((rows) =>
      rows.filter((resource) => matchesCluster(resource) && matchesNamespace(resource)),
    ),
  );
  const clusterScopeFilter: FilterDef = {
    id: 'cluster',
    label: 'Cluster',
    group: 'scope',
    options: () => [
      { value: '', label: 'All clusters' },
      ...clusterOptions().map(([value, label]) => ({ value, label })),
    ],
    value: clusterFilter,
    setValue: (value: string) =>
      setSearchParams({
        [KUBERNETES_QUERY_PARAMS.cluster]: value || null,
        [KUBERNETES_QUERY_PARAMS.namespace]: null,
      }),
    defaultValue: '',
  };
  const namespaceScopeFilter: FilterDef = {
    id: 'namespace',
    label: 'Namespace',
    group: 'scope',
    options: () => [
      { value: '', label: 'All namespaces' },
      ...namespaceOptions().map((namespace) => ({ value: namespace, label: namespace })),
    ],
    value: namespaceFilter,
    setValue: (value: string) =>
      setSearchParams({ [KUBERNETES_QUERY_PARAMS.namespace]: value || null }),
    defaultValue: '',
  };
  // Each scope is offered once there is a choice to make, and stays while it is
  // set so it can be seen and removed.
  const scopeFilters = () => [
    ...(clusterOptions().length > 1 || clusterFilter() !== '' ? [clusterScopeFilter] : []),
    ...(namespaceOptions().length > 1 || namespaceFilter() !== '' ? [namespaceScopeFilter] : []),
  ];
  return {
    scopedSections,
    scopeFilters,
    hasActiveScope: () => clusterFilter() !== '' || namespaceFilter() !== '',
  };
}

type KubernetesWorkloadKindFilter = '' | 'deployments' | 'pods' | 'controllers' | 'autoscaling';

// A link from Patrol, an alert or the search names one node.
function KubernetesNodes(props: { model: Accessor<KubernetesPageModel> }) {
  const toolbar = createKubernetesSharedToolbar();
  return (
    <KubernetesNodesTable
      resources={props.model().nodes}
      toolbar={toolbar}
      emptyIcon={k8sIcon()}
      emptyTitle="No nodes reported"
      emptyDescription="Kubernetes nodes appear here as soon as the agent enumerates Node resources."
    />
  );
}

function KubernetesWorkloads(props: {
  model: KubernetesPageModel;
  controllers: Resource[];
  attentionCount?: number;
}) {
  const [searchParams] = useSearchParams();
  const hasWorkloadInventory = createMemo(
    () => props.model.workloads.length > 0 || props.model.autoscaling.length > 0,
  );
  const toolbar = createKubernetesSharedToolbar();
  const [kindFilter, setKindFilter] = createSignal<KubernetesWorkloadKindFilter>('');
  const sections = createMemo<Resource[][]>(() => [
    props.model.deployments,
    props.model.pods,
    props.controllers,
    props.model.autoscaling,
  ]);
  const searchSuggestions = createMemo(() =>
    buildPlatformResourceSearchSuggestions(sections().flat()),
  );
  const totalRows = createMemo(() => sections().reduce((sum, rows) => sum + rows.length, 0));

  // Cluster and namespace scope apply across every workload section at once
  // (see the shared helper). Section order defines the scoped accessors below.
  const scope = createKubernetesInventoryScope(sections, () => props.model.clusters);
  const scopedDeployments = () => scope.scopedSections()[0];
  const scopedPods = () => scope.scopedSections()[1];
  const scopedControllers = () => scope.scopedSections()[2];
  const scopedAutoscaling = () => scope.scopedSections()[3];

  const kindOptions = createMemo(() => {
    const options: Array<{ value: KubernetesWorkloadKindFilter; label: string }> = [
      { value: '', label: 'All kinds' },
    ];
    if (scopedDeployments().length > 0) {
      options.push({ value: 'deployments', label: 'Deployments' });
    }
    if (scopedPods().length > 0) {
      options.push({ value: 'pods', label: 'Pods' });
    }
    if (scopedControllers().length > 0) {
      options.push({ value: 'controllers', label: 'Controllers' });
    }
    if (scopedAutoscaling().length > 0) {
      options.push({ value: 'autoscaling', label: 'Autoscaling' });
    }
    return options;
  });

  const activeKindFilter = createMemo<KubernetesWorkloadKindFilter>(() => {
    const current = kindFilter();
    return kindOptions().some((opt) => opt.value === current) ? current : '';
  });

  const kindScopeFilter: FilterDef = {
    id: 'kind',
    label: 'Kind',
    group: 'scope',
    options: kindOptions,
    value: activeKindFilter,
    setValue: (value: string) => setKindFilter(value as KubernetesWorkloadKindFilter),
    defaultValue: '',
  };
  const toolbarFilters = () => [
    ...scope.scopeFilters(),
    ...(kindOptions().length > 2 || activeKindFilter() !== '' ? [kindScopeFilter] : []),
  ];

  const kindScopedDeployments = createMemo(() =>
    activeKindFilter() === '' || activeKindFilter() === 'deployments' ? scopedDeployments() : [],
  );
  const kindScopedPods = createMemo(() =>
    activeKindFilter() === '' || activeKindFilter() === 'pods' ? scopedPods() : [],
  );
  const kindScopedControllers = createMemo(() =>
    activeKindFilter() === '' || activeKindFilter() === 'controllers' ? scopedControllers() : [],
  );
  const kindScopedAutoscaling = createMemo(() =>
    activeKindFilter() === '' || activeKindFilter() === 'autoscaling' ? scopedAutoscaling() : [],
  );

  const kindScopedSections = createMemo<Resource[][]>(() => [
    kindScopedDeployments(),
    kindScopedPods(),
    kindScopedControllers(),
    kindScopedAutoscaling(),
  ]);

  const matchedDeployments = createMemo(() =>
    filterKubernetesResources(kindScopedDeployments(), toolbar.search(), toolbar.status()),
  );
  const matchedPods = createMemo(() =>
    filterKubernetesResources(kindScopedPods(), toolbar.search(), toolbar.status()),
  );
  const matchedControllers = createMemo(() =>
    filterKubernetesResources(kindScopedControllers(), toolbar.search(), toolbar.status()),
  );
  const matchedAutoscaling = createMemo(() =>
    filterKubernetesResources(kindScopedAutoscaling(), toolbar.search(), toolbar.status()),
  );

  const countForStatus = (value: KubernetesResourceStatusFilter): number =>
    countKubernetesVisible(kindScopedSections(), toolbar.search(), value);

  const attentionCount = createMemo(() => {
    if (props.attentionCount === undefined) return 0;
    if (!toolbar.search().trim() && !scope.hasActiveScope() && activeKindFilter() === '') {
      return props.attentionCount;
    }
    return kindScopedSections().reduce(
      (sum, rows) =>
        sum +
        filterKubernetesResources(rows, toolbar.search(), 'all').filter(
          isKubernetesWorkloadAttention,
        ).length,
      0,
    );
  });

  const reviewWorkloadsHref = createMemo(() => {
    const params = new URLSearchParams();
    const cluster = searchParams[KUBERNETES_QUERY_PARAMS.cluster];
    const namespace = searchParams[KUBERNETES_QUERY_PARAMS.namespace];
    if (typeof cluster === 'string' && cluster.trim()) {
      params.set(KUBERNETES_QUERY_PARAMS.cluster, cluster.trim());
    }
    if (typeof namespace === 'string' && namespace.trim()) {
      params.set(KUBERNETES_QUERY_PARAMS.namespace, namespace.trim());
    }
    params.set(KUBERNETES_QUERY_PARAMS.status, 'degraded');
    return `${buildKubernetesPath('workloads')}?${params.toString()}`;
  });

  const visibleRows = createMemo(
    () =>
      matchedDeployments().length +
      matchedPods().length +
      matchedControllers().length +
      matchedAutoscaling().length,
  );
  const hasActiveFilters = () =>
    toolbar.hasActiveFilters() || scope.hasActiveScope() || activeKindFilter() !== '';
  const resetFilters = () => {
    setKindFilter('');
    toolbar.resetFilters({
      [KUBERNETES_QUERY_PARAMS.cluster]: null,
      [KUBERNETES_QUERY_PARAMS.namespace]: null,
    });
  };

  return (
    <Show
      when={hasWorkloadInventory()}
      fallback={
        <PlatformTableEmptyState
          icon={k8sIcon()}
          title="No workload resources reported"
          description="Pods, Deployments, workload controllers, and HorizontalPodAutoscalers appear here once the agent can read them."
        />
      }
    >
      <div class="space-y-4">
        <PlatformTableToolbar
          search={toolbar.search}
          onSearchChange={toolbar.setSearch}
          searchPlaceholder="Search workload inventory"
          searchSuggestions={searchSuggestions}
          status={toolbar.status()}
          onStatusChange={toolbar.setStatus}
          statusOptions={withPlatformStatusCounts(PLATFORM_HEALTH_FILTER_OPTIONS, countForStatus)}
          filters={toolbarFilters()}
          leadingControls={
            <Show when={attentionCount() > 0}>
              <div
                class="inline-flex min-w-0 items-center gap-1.5 text-xs font-medium text-amber-700 dark:text-amber-300"
                role="status"
              >
                <span class="h-1.5 w-1.5 shrink-0 rounded-full bg-amber-500" aria-hidden="true" />
                <span class="whitespace-nowrap">
                  {attentionCount()} workload{attentionCount() === 1 ? '' : 's'}{' '}
                  {attentionCount() === 1 ? 'needs' : 'need'} attention
                </span>
                <ButtonLink
                  href={reviewWorkloadsHref()}
                  variant="warning"
                  size="xs"
                  class="shrink-0 whitespace-nowrap"
                >
                  Review
                </ButtonLink>
              </div>
            </Show>
          }
          visible={visibleRows()}
          total={totalRows()}
          rowNoun="rows"
          hasActiveFilters={hasActiveFilters()}
          onResetFilters={resetFilters}
        />
        <Show
          when={visibleRows() > 0}
          fallback={
            <PlatformTableEmptyState
              icon={k8sIcon()}
              title="No workloads match current filters"
              description="Adjust the search, status, scope, or kind filter to see more Kubernetes workloads."
              actions={<PlatformTableResetFiltersButton onReset={resetFilters} />}
            />
          }
        >
          <Show when={matchedDeployments().length > 0}>
            <KubernetesDeploymentsTable
              resources={kindScopedDeployments()}
              emptyIcon={k8sIcon()}
              emptyTitle="No deployments reported"
              emptyDescription="Deployments appear here once the agent can read Deployment resources."
              showToolbar={false}
              externalSearch={toolbar.search}
              externalStatus={toolbar.status}
            />
          </Show>
          <Show when={matchedPods().length > 0}>
            <KubernetesPodsTable
              resources={kindScopedPods()}
              emptyIcon={k8sIcon()}
              emptyTitle="No pods reported"
              emptyDescription="Pods appear here once the agent can read Pod resources."
              showToolbar={false}
              externalSearch={toolbar.search}
              externalStatus={toolbar.status}
            />
          </Show>
          <Show when={matchedControllers().length > 0}>
            <KubernetesControllersTable
              resources={kindScopedControllers()}
              emptyIcon={k8sIcon()}
              emptyTitle="No workload controllers reported"
              emptyDescription="ReplicaSets, StatefulSets, DaemonSets, Jobs, and CronJobs appear here when the agent reports them."
              showToolbar={false}
              externalSearch={toolbar.search}
              externalStatus={toolbar.status}
            />
          </Show>
          <Show when={matchedAutoscaling().length > 0}>
            <KubernetesAutoscalingTable
              resources={kindScopedAutoscaling()}
              emptyIcon={k8sIcon()}
              emptyTitle="No autoscaling resources reported"
              emptyDescription="HorizontalPodAutoscalers appear here once the agent can read autoscaling inventory."
              showToolbar={false}
              externalSearch={toolbar.search}
              externalStatus={toolbar.status}
            />
          </Show>
        </Show>
      </div>
    </Show>
  );
}

function KubernetesServices(props: { model: KubernetesPageModel }) {
  const hasServiceInventory = createMemo(
    () => props.model.services.length > 0 || props.model.serviceNetworking.length > 0,
  );
  const toolbar = createKubernetesSharedToolbar();
  const [category, setCategory] = createSignal<KubernetesServiceCategoryFilter>('all');
  const sections = createMemo<Resource[][]>(() => [
    props.model.services,
    props.model.serviceNetworking,
  ]);
  const searchSuggestions = createMemo(() =>
    buildPlatformResourceSearchSuggestions(sections().flat()),
  );
  const totalRows = createMemo(() => sections().reduce((sum, rows) => sum + rows.length, 0));
  const scope = createKubernetesInventoryScope(sections, () => props.model.clusters);
  const scopedServices = createMemo(() =>
    scope
      .scopedSections()[0]
      .filter((resource) => matchesKubernetesServiceCategory(resource, category())),
  );
  const scopedNetworking = createMemo(() =>
    scope
      .scopedSections()[1]
      .filter((resource) => matchesKubernetesServiceCategory(resource, category())),
  );
  const countForCategory = (value: KubernetesServiceCategoryFilter): number =>
    scope
      .scopedSections()
      .reduce(
        (sum, rows) =>
          sum +
          filterKubernetesResources(rows, toolbar.search(), 'all').filter((resource) =>
            matchesKubernetesServiceCategory(resource, value),
          ).length,
        0,
      );
  const visibleRows = createMemo(() => countForCategory(category()));
  const hasActiveFilters = () =>
    toolbar.hasActiveFilters() || scope.hasActiveScope() || category() !== 'all';
  const resetFilters = () => {
    setCategory('all');
    toolbar.resetFilters({
      [KUBERNETES_QUERY_PARAMS.cluster]: null,
      [KUBERNETES_QUERY_PARAMS.namespace]: null,
    });
  };

  return (
    <Show
      when={hasServiceInventory()}
      fallback={
        <PlatformTableEmptyState
          icon={k8sIcon()}
          title="No service or networking resources reported"
          description="Services, ingresses, and endpoint slices appear here once the agent can read cluster traffic resources."
        />
      }
    >
      <div class="space-y-4">
        <PlatformTableToolbar
          search={toolbar.search}
          onSearchChange={toolbar.setSearch}
          searchPlaceholder="Search services and networking"
          searchSuggestions={searchSuggestions}
          status={category()}
          onStatusChange={setCategory}
          statusOptions={withPlatformStatusCounts(
            KUBERNETES_SERVICE_CATEGORY_OPTIONS,
            countForCategory,
          )}
          filters={scope.scopeFilters()}
          visible={visibleRows()}
          total={totalRows()}
          rowNoun="rows"
          hasActiveFilters={hasActiveFilters()}
          onResetFilters={resetFilters}
        />
        <Show
          when={visibleRows() > 0}
          fallback={
            <PlatformTableEmptyState
              icon={k8sIcon()}
              title="No service or networking resources match current filters"
              description="Adjust the search, category, or scope filter to see more Kubernetes traffic resources."
              actions={<PlatformTableResetFiltersButton onReset={resetFilters} />}
            />
          }
        >
          <Show
            when={filterKubernetesResources(scopedServices(), toolbar.search(), 'all').length > 0}
          >
            <KubernetesServicesTable
              resources={scopedServices()}
              emptyIcon={k8sIcon()}
              emptyTitle="No services reported"
              emptyDescription="Services appear here once the agent can read Service resources."
              showToolbar={false}
              externalSearch={toolbar.search}
            />
          </Show>
          <Show
            when={filterKubernetesResources(scopedNetworking(), toolbar.search(), 'all').length > 0}
          >
            <KubernetesNetworkingTable
              resources={scopedNetworking()}
              emptyIcon={k8sIcon()}
              emptyTitle="No ingress or endpoint resources reported"
              emptyDescription="Ingresses and endpoint slices appear here once the agent can read networking inventory."
              showToolbar={false}
              externalSearch={toolbar.search}
            />
          </Show>
        </Show>
      </div>
    </Show>
  );
}

function KubernetesConfiguration(props: { model: KubernetesPageModel }) {
  const hasConfigurationInventory = createMemo(
    () => props.model.config.length > 0 || props.model.policy.length > 0,
  );
  const toolbar = createKubernetesSharedToolbar();
  const [category, setCategory] = createSignal<KubernetesConfigCategoryFilter>('all');
  const sections = createMemo<Resource[][]>(() => [props.model.config, props.model.policy]);
  const searchSuggestions = createMemo(() =>
    buildPlatformResourceSearchSuggestions(sections().flat()),
  );
  const totalRows = createMemo(() => sections().reduce((sum, rows) => sum + rows.length, 0));
  const scope = createKubernetesInventoryScope(sections, () => props.model.clusters);
  const scopedConfig = createMemo(() =>
    scope
      .scopedSections()[0]
      .filter((resource) => matchesKubernetesConfigCategory(resource, category())),
  );
  const scopedPolicy = createMemo(() =>
    scope
      .scopedSections()[1]
      .filter((resource) => matchesKubernetesConfigCategory(resource, category())),
  );
  const countForCategory = (value: KubernetesConfigCategoryFilter): number =>
    scope
      .scopedSections()
      .reduce(
        (sum, rows) =>
          sum +
          filterKubernetesResources(rows, toolbar.search(), 'all').filter((resource) =>
            matchesKubernetesConfigCategory(resource, value),
          ).length,
        0,
      );
  const visibleRows = createMemo(() => countForCategory(category()));
  const hasActiveFilters = () =>
    toolbar.hasActiveFilters() || scope.hasActiveScope() || category() !== 'all';
  const resetFilters = () => {
    setCategory('all');
    toolbar.resetFilters({
      [KUBERNETES_QUERY_PARAMS.cluster]: null,
      [KUBERNETES_QUERY_PARAMS.namespace]: null,
    });
  };

  return (
    <Show
      when={hasConfigurationInventory()}
      fallback={
        <PlatformTableEmptyState
          icon={k8sIcon()}
          title="No configuration or policy resources reported"
          description="Namespaces, ConfigMaps, Secrets, ServiceAccounts, RBAC, policies, quotas, and limits appear here once the agent can read them."
        />
      }
    >
      <div class="space-y-4">
        <PlatformTableToolbar
          search={toolbar.search}
          onSearchChange={toolbar.setSearch}
          searchPlaceholder="Search configuration and policy"
          searchSuggestions={searchSuggestions}
          status={category()}
          onStatusChange={setCategory}
          statusOptions={withPlatformStatusCounts(
            KUBERNETES_CONFIG_CATEGORY_OPTIONS,
            countForCategory,
          )}
          filters={scope.scopeFilters()}
          visible={visibleRows()}
          total={totalRows()}
          rowNoun="rows"
          hasActiveFilters={hasActiveFilters()}
          onResetFilters={resetFilters}
        />
        <Show
          when={visibleRows() > 0}
          fallback={
            <PlatformTableEmptyState
              icon={k8sIcon()}
              title="No configuration or policy resources match current filters"
              description="Adjust the search, category, or scope filter to see more Kubernetes configuration resources."
              actions={<PlatformTableResetFiltersButton onReset={resetFilters} />}
            />
          }
        >
          <Show
            when={filterKubernetesResources(scopedConfig(), toolbar.search(), 'all').length > 0}
          >
            <KubernetesConfigTable
              resources={scopedConfig()}
              emptyIcon={k8sIcon()}
              emptyTitle="No config resources reported"
              emptyDescription="Namespaces, ConfigMaps, Secrets, and ServiceAccounts appear here once the agent can read cluster configuration inventory."
              showToolbar={false}
              externalSearch={toolbar.search}
              showRoutineConfig={category() !== 'all'}
            />
          </Show>
          <Show
            when={filterKubernetesResources(scopedPolicy(), toolbar.search(), 'all').length > 0}
          >
            <KubernetesPolicyTable
              resources={scopedPolicy()}
              emptyIcon={k8sIcon()}
              emptyTitle="No policy resources reported"
              emptyDescription="NetworkPolicies, PodDisruptionBudgets, ResourceQuotas, and LimitRanges appear here once the agent can read policy inventory."
              showToolbar={false}
              externalSearch={toolbar.search}
            />
          </Show>
        </Show>
      </div>
    </Show>
  );
}

function KubernetesOverview(props: KubernetesOverviewProps) {
  const [searchParams, setSearchParams] = useSearchParams();
  const selectedClusterId = createMemo(() =>
    resolveKubernetesClusterScope(
      searchParams[KUBERNETES_QUERY_PARAMS.cluster],
      props.model().clusters,
    ),
  );

  const workloadAttention = createMemo(
    () =>
      [
        ...props.model().deployments,
        ...props.model().pods,
        ...getKubernetesControllerResources(props.model()),
        ...props.model().autoscaling,
      ].filter(isKubernetesWorkloadAttention).length,
  );
  const { activeAlerts } = useWebSocket();
  const alertsActivation = useAlertsActivation();
  const nodesNeedingAttention = createMemo(() =>
    getKubernetesNodesNeedingAttention(
      props.model(),
      activeAlerts,
      alertsActivation.detectionEnabled(),
    ),
  );

  return (
    <div class="space-y-4">
      {/*
        Problems lead, inventory follows: active health signals, then the
        nodes that are not Ready or have an open alert, before the cluster
        summary and workloads. Filtering stays on the Nodes and Events tabs.
      */}
      <Show when={props.model().incidents.length > 0}>
        <div id="kubernetes-health-signals">
          <KubernetesAlertsTable
            incidents={props.model().incidents}
            emptyIcon={k8sIcon()}
            emptyTitle="No active Kubernetes alerts"
            emptyDescription="Kubernetes health alerts appear here when the Pulse alert engine reports active workload, node, or cluster incidents."
            showToolbar={false}
          />
        </div>
      </Show>
      <Show when={nodesNeedingAttention().length > 0}>
        <div data-kubernetes-nodes-needing-attention>
          <KubernetesNodesTable
            resources={nodesNeedingAttention()}
            showAttentionReason
            title="Nodes needing attention"
            sortStorageKey="kubernetesNodesNeedingAttention"
            emptyIcon={k8sIcon()}
            emptyTitle="All nodes are Ready"
            emptyDescription="Nodes appear here when they are not Ready, cordoned, degraded or alerting."
            showToolbar={false}
          />
        </div>
      </Show>
      <KubernetesClustersTable
        clusters={props.model().clusters}
        scope={props.model().resources}
        emptyIcon={k8sIcon()}
        emptyTitle="No clusters reported"
        emptyDescription="Kubernetes clusters appear here once at least one agent reports cluster context."
        showToolbar={false}
        selectedClusterId={selectedClusterId()}
        onSelectCluster={(cluster) => {
          const clusterId =
            cluster.kubernetes?.clusterId?.trim() || cluster.kubernetes?.clusterName?.trim() || '';
          setSearchParams({
            [KUBERNETES_QUERY_PARAMS.cluster]: selectedClusterId() === clusterId ? null : clusterId,
            [KUBERNETES_QUERY_PARAMS.namespace]: null,
          });
        }}
      />
      <KubernetesWorkloads
        model={props.model()}
        controllers={getKubernetesControllerResources(props.model())}
        attentionCount={workloadAttention()}
      />
    </div>
  );
}

export default KubernetesPageSurface;
