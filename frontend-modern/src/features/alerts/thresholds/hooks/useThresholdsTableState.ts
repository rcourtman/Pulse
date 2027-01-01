import { isRowOfflineDisabled } from '@/components/Alerts/alertResourceTableModel';
import { batch, createEffect, createMemo, createSignal, onCleanup } from 'solid-js';
import { useLocation, useNavigate } from '@solidjs/router';
import { ALERT_THRESHOLDS_QUERY_PARAMS } from '@/routing/resourceLinks';

import type { PMGThresholdDefaults, SnapshotAlertConfig, BackupAlertConfig } from '@/types/alerts';
import { useAlertsActivation } from '@/stores/alertsActivation';
import { isTrueNASSystemResource } from '@/utils/agentResources';
import { isAlertsConfigurationPath } from '@/utils/alertConfigPresentation';
import { logger } from '@/utils/logger';
import {
  AGENT_DISKS_EMPTY_STATE,
  AGENT_DISKS_FILTER_EMPTY_STATE,
  AGENT_SENSORS_EMPTY_STATE,
  AGENT_SENSORS_FILTER_EMPTY_STATE,
  AGENT_GPUS_FILTER_EMPTY_STATE,
  AGENT_THRESHOLDS_FILTER_EMPTY_STATE,
  ALERT_THRESHOLDS_BACKUP_ORPHANED_PRESENTATION,
  ALERT_THRESHOLDS_DOCKER_IGNORED_PREFIXES_PRESENTATION,
  ALERT_THRESHOLDS_DOCKER_SERVICE_PRESENTATION,
  ALERT_THRESHOLDS_DOCKER_UPDATE_PRESENTATION,
  ALERT_THRESHOLDS_GUEST_FILTER_PRESENTATION,
  ALERT_THRESHOLDS_HELP_BANNER,
  ALERT_THRESHOLDS_HELP_DISMISS_LABEL,
  ALERT_THRESHOLDS_OVERRIDES_PRESENTATION,
  ALERT_THRESHOLDS_SEARCH_PLACEHOLDER,
  ALERT_THRESHOLDS_SECTION_TITLES,
  getAlertThresholdsOverrideCountLabel,
  BACKUP_THRESHOLDS_EMPTY_STATE,
  CONTAINERS_FILTER_EMPTY_STATE,
  CONTAINER_RUNTIMES_FILTER_EMPTY_STATE,
  GUEST_DISKS_EMPTY_STATE,
  GUEST_DISKS_FILTER_EMPTY_STATE,
  GUEST_THRESHOLDS_EMPTY_STATE,
  GUEST_THRESHOLDS_FILTER_EMPTY_STATE,
  GUEST_FILTERING_EMPTY_STATE,
  NODE_THRESHOLDS_FILTER_EMPTY_STATE,
  PBS_THRESHOLDS_EMPTY_STATE,
  PBS_THRESHOLDS_FILTER_EMPTY_STATE,
  PMG_THRESHOLDS_EMPTY_STATE,
  PMG_THRESHOLDS_FILTER_EMPTY_STATE,
  SNAPSHOT_THRESHOLDS_EMPTY_STATE,
  STORAGE_THRESHOLDS_EMPTY_STATE,
  STORAGE_THRESHOLDS_FILTER_EMPTY_STATE,
} from '@/utils/alertThresholdsPresentation';
import { PMG_THRESHOLD_COLUMNS } from '@/features/alerts/thresholds/constants';
import {
  getDockerMemoryLimitValidationError,
  getPMGThresholdValidationIssues,
  normalizeDockerIgnoredInput,
} from '@/features/alerts/thresholds/helpers';
import {
  indexActiveMetricAlerts,
  thresholdRowHasActiveAlert,
} from '@/features/alerts/thresholds/thresholdsResourceModel';
import {
  resolveGuestBackupFreshnessState,
  type GuestBackupFreshnessTarget,
} from '@/features/alerts/thresholds/guestBackupFreshnessModel';
import type { ThresholdsTableProps } from '@/features/alerts/thresholds/types';
import type {
  Resource as TableResource,
  ThresholdsActiveTab,
} from '@/features/alerts/thresholds/tableTypes';
import { useCollapsedSections } from '@/components/Alerts/Thresholds/hooks/useCollapsedSections';
import { useThresholdsAvailabilityMutations } from './useThresholdsAvailabilityMutations';
import { useThresholdsData } from './useThresholdsData';
import { useThresholdsRecoveryDefaultsState } from './useThresholdsRecoveryDefaultsState';
import { useThresholdsOverrideMutations } from './useThresholdsOverrideMutations';

const HELP_BANNER_KEY = 'pulse-thresholds-help-dismissed';

interface ThresholdsSummaryItem {
  key:
    | 'agentDisks'
    | 'agentSensors'
    | 'agentGPUs'
    | 'agents'
    | 'backups'
    | 'dockerContainers'
    | 'dockerHosts'
    | 'guestDisks'
    | 'guests'
    | 'kubernetesClusters'
    | 'kubernetesDeployments'
    | 'kubernetesNamespaces'
    | 'kubernetesNodes'
    | 'kubernetesPods'
    | 'nodes'
    | 'pbs'
    | 'pmg'
    | 'snapshots'
    | 'storage'
    | 'trueNASDatasets'
    | 'trueNASDisks'
    | 'trueNASPools'
    | 'trueNASSystems'
    | 'vmwareDatastores'
    | 'vmwareHosts'
    | 'vmwareNetworks'
    | 'vmwareVMs';
  label: string;
  matched: number;
  overrides: number;
  tab: ThresholdsActiveTab;
  total: number;
}

const FILTERED_EMPTY_STATE_BY_TAB: Record<ThresholdsActiveTab, string> = {
  proxmox: 'No Proxmox alert targets match the current filters.',
  docker: 'No Docker alert targets match the current filters.',
  kubernetes: 'No Kubernetes alert targets match the current filters.',
  truenas: 'No TrueNAS alert targets match the current filters.',
  vmware: 'No vSphere alert targets match the current filters.',
  systems: 'No machine alert targets match the current filters.',
};

export function useThresholdsTableState(props: ThresholdsTableProps) {
  const navigate = useNavigate();
  const location = useLocation();
  const alertsActivation = useAlertsActivation();
  const alertsEnabled = alertsActivation.detectionEnabled;
  const sectionTitles = ALERT_THRESHOLDS_SECTION_TITLES;
  const guestFilterPresentation = ALERT_THRESHOLDS_GUEST_FILTER_PRESENTATION;
  const backupOrphanedPresentation = ALERT_THRESHOLDS_BACKUP_ORPHANED_PRESENTATION;
  const dockerServicePresentation = ALERT_THRESHOLDS_DOCKER_SERVICE_PRESENTATION;
  const dockerUpdatePresentation = ALERT_THRESHOLDS_DOCKER_UPDATE_PRESENTATION;
  const dockerIgnoredPrefixesPresentation = ALERT_THRESHOLDS_DOCKER_IGNORED_PREFIXES_PRESENTATION;

  const { isCollapsed, toggleSection, setCollapsed, expandAll, collapseAll } =
    useCollapsedSections();

  const [helpBannerDismissed, setHelpBannerDismissed] = createSignal(
    typeof window !== 'undefined' && localStorage.getItem(HELP_BANNER_KEY) === 'true',
  );

  const dismissHelpBanner = () => {
    setHelpBannerDismissed(true);
    if (typeof window !== 'undefined') {
      localStorage.setItem(HELP_BANNER_KEY, 'true');
    }
  };

  // The resource search is route-owned (`?q=`) so a link can open the
  // thresholds already narrowed to one resource, and a narrowed view survives
  // reload, tab switches and sharing.
  const searchTerm = (): string =>
    new URLSearchParams(location.search ?? '').get(ALERT_THRESHOLDS_QUERY_PARAMS.query) ?? '';
  const setSearchTerm = (value: string): void => {
    closeOpenEdit();
    const params = new URLSearchParams(location.search ?? '');
    if (value === '') params.delete(ALERT_THRESHOLDS_QUERY_PARAMS.query);
    else params.set(ALERT_THRESHOLDS_QUERY_PARAMS.query, value);
    const query = params.toString();
    navigate(`${location.pathname}${query ? `?${query}` : ''}${location.hash ?? ''}`, {
      replace: true,
    });
  };
  const withSearch = (path: string): string => {
    const query = location.search ?? '';
    const [route, hash] = path.split('#');
    return `${route}${query}${hash ? `#${hash}` : ''}`;
  };
  const getActiveTabFromRoute = (): ThresholdsActiveTab => {
    const path = location.pathname;
    if (path.includes('/thresholds/containers') || path.includes('/thresholds/docker'))
      return 'docker';
    if (path.includes('/thresholds/kubernetes')) return 'kubernetes';
    if (path.includes('/thresholds/truenas')) return 'truenas';
    if (path.includes('/thresholds/vmware') || path.includes('/thresholds/vsphere'))
      return 'vmware';
    if (path.includes('/thresholds/systems') || path.includes('/thresholds/agents'))
      return 'systems';
    // PBS and PMG are Proxmox sections, not peer tabs. Legacy section
    // deep-links resolve to the Proxmox tab (the redirect effect rewrites
    // them to `/proxmox#pbs` / `/proxmox#pmg` so the section scrolls into view).
    return 'proxmox';
  };

  const [overrideFilter, setOverrideFilterValue] = createSignal('all');
  const setOverrideFilter = (value: string): void => {
    closeOpenEdit();
    setOverrideFilterValue(value);
  };
  const [editingId, setEditingId] = createSignal<string | null>(null);
  const [editingThresholds, setEditingThresholdDraft] = createSignal<
    Record<string, number | undefined>
  >({});
  const [editingNote, setEditingNoteDraft] = createSignal('');
  const [bulkEditIds, setBulkEditIds] = createSignal<string[]>([]);
  const [bulkEditColumns, setBulkEditColumns] = createSignal<string[]>([]);
  const [isBulkEditDialogOpen, setIsBulkEditDialogOpen] = createSignal(false);
  const [activeTab, setActiveTab] = createSignal<ThresholdsActiveTab>(getActiveTabFromRoute());
  const [dockerIgnoredInput, setDockerIgnoredInput] = createSignal(
    props.dockerIgnoredPrefixes().join('\n'),
  );

  const serviceWarnInputId = 'docker-service-warn-gap';
  const serviceCriticalInputId = 'docker-service-critical-gap';
  const dockerUpdateDelayInputId = 'docker-update-alert-delay';

  createEffect(() => {
    const remote = props.dockerIgnoredPrefixes();
    const local = dockerIgnoredInput();
    const normalizedLocal = normalizeDockerIgnoredInput(local);
    const isSynced =
      remote.length === normalizedLocal.length &&
      remote.every((value, index) => value === normalizedLocal[index]);

    if (!isSynced) {
      setDockerIgnoredInput(remote.join('\n'));
    }
  });

  const serviceGapValidationMessage = createMemo(() => {
    const warn = Number(props.dockerDefaults.serviceWarnGapPercent ?? 0);
    const crit = Number(props.dockerDefaults.serviceCriticalGapPercent ?? 0);
    if (crit > 0 && warn > crit) {
      return dockerServicePresentation.gapValidationMessage;
    }
    return '';
  });

  const hasDockerContainerPairError = createMemo(() =>
    Boolean(
      getDockerMemoryLimitValidationError(
        props.dockerDefaults?.memoryWarnPct,
        props.dockerDefaults?.memoryCriticalPct,
      ),
    ),
  );
  const hasPMGPairError = createMemo(
    () => getPMGThresholdValidationIssues(props.pmgThresholds?.() ?? {}).length > 0,
  );

  // Docker-only cards (ignored prefixes, update alerts, swarm gaps) stay hidden for
  // TrueNAS-only setups, but must show for unified-agent Docker hosts (which are not
  // typed 'docker-host' and only appear in the runtime list via their app-containers)
  // or when a pre-existing invalid Swarm gap pair must be fixed before saving.
  const hasDockerSpecificControls = createMemo(
    () =>
      (props.dockerHosts?.length ?? 0) > 0 ||
      (props.containerRuntimes ?? []).some((runtime) => !isTrueNASSystemResource(runtime)) ||
      Boolean(serviceGapValidationMessage()),
  );

  createEffect(() => {
    const tabFromRoute = getActiveTabFromRoute();
    if (activeTab() !== tabFromRoute) {
      setActiveTab(tabFromRoute);
    }
  });

  createEffect(() => {
    if (location.pathname === '/alerts/thresholds') {
      navigate(withSearch('/alerts/thresholds/proxmox'), { replace: true });
      return;
    }

    if (location.pathname === '/alerts/thresholds/infrastructure') {
      navigate(withSearch('/alerts/thresholds/proxmox'), { replace: true });
      return;
    }

    if (location.pathname === '/alerts/thresholds/containers') {
      navigate(withSearch('/alerts/thresholds/docker'), { replace: true });
      return;
    }

    if (
      location.pathname === '/alerts/thresholds/mail-gateway' ||
      location.pathname === '/alerts/thresholds/pmg'
    ) {
      navigate(withSearch('/alerts/thresholds/proxmox#pmg'), { replace: true });
      return;
    }

    if (location.pathname === '/alerts/thresholds/pbs') {
      navigate(withSearch('/alerts/thresholds/proxmox#pbs'), { replace: true });
      return;
    }

    if (location.pathname === '/alerts/thresholds/agents') {
      navigate(withSearch('/alerts/thresholds/systems'), { replace: true });
    }
  });

  const handleTabClick = (tab: ThresholdsActiveTab) => {
    const tabRoutes: Record<ThresholdsActiveTab, string> = {
      proxmox: '/alerts/thresholds/proxmox',
      docker: '/alerts/thresholds/docker',
      kubernetes: '/alerts/thresholds/kubernetes',
      truenas: '/alerts/thresholds/truenas',
      vmware: '/alerts/thresholds/vmware',
      systems: '/alerts/thresholds/systems',
    };
    navigate(withSearch(tabRoutes[tab]));
  };

  const handleDockerIgnoredChange = (value: string) => {
    // Together, or the sync effect above sees the text ahead of the list and
    // puts the old text back, which throws the caret to the end mid-word.
    batch(() => {
      setDockerIgnoredInput(value);
      props.setDockerIgnoredPrefixes(normalizeDockerIgnoredInput(value));
    });
    props.setHasUnsavedChanges(true);
  };

  const handleResetDockerIgnored = () => {
    if (props.resetDockerIgnoredPrefixes) {
      props.resetDockerIgnoredPrefixes();
    } else {
      props.setDockerIgnoredPrefixes([]);
    }
    setDockerIgnoredInput('');
    props.setHasUnsavedChanges(true);
  };

  const activeMetricAlerts = createMemo(() => indexActiveMetricAlerts(props.activeAlerts));

  const hasActiveAlert = (resource: TableResource, metric: string): boolean => {
    if (!alertsEnabled()) return false;
    return thresholdRowHasActiveAlert(activeMetricAlerts(), resource, metric);
  };

  const {
    nodesWithOverrides: rawNodesWithOverrides,
    agentsWithOverrides: rawAgentsWithOverrides,
    agentsTotal,
    agentDisksTotal,
    agentDisksWithOverrides: rawAgentDisksWithOverrides,
    agentDisksGroupedByAgent: rawAgentDisksGroupedByAgent,
    agentSensorsTotal,
    agentSensorsWithOverrides: rawAgentSensorsWithOverrides = () => [],
    agentSensorsGroupedByAgent: rawAgentSensorsGroupedByAgent = () => ({}),
    agentGPUsTotal,
    agentGPUsWithOverrides: rawAgentGPUsWithOverrides = () => [],
    agentGPUsGroupedByAgent: rawAgentGPUsGroupedByAgent = () => ({}),
    agentGroupHeaderMeta,
    dockerHostsWithOverrides: rawDockerHostsWithOverrides,
    dockerContainersGroupedByHost: rawDockerContainersGroupedByHost,
    dockerContainersFlat: rawDockerContainersFlat,
    totalDockerContainers,
    dockerHostGroupMeta,
    guestsGroupedByNode: rawGuestsGroupedByNode,
    guestsFlat: rawGuestsFlat,
    guestGroupHeaderMeta,
    cachedMemoryVMNames,
    guestDisksGroupedByGuest: rawGuestDisksGroupedByGuest = () => ({}),
    guestDisksTotal,
    guestDisksWithOverrides: rawGuestDisksWithOverrides = () => [],
    platformTotals,
    kubernetesClustersWithOverrides: rawKubernetesClustersWithOverrides = () => [],
    kubernetesDeploymentsWithOverrides: rawKubernetesDeploymentsWithOverrides = () => [],
    kubernetesNamespacesWithOverrides: rawKubernetesNamespacesWithOverrides = () => [],
    kubernetesNodesWithOverrides: rawKubernetesNodesWithOverrides = () => [],
    kubernetesPodsWithOverrides: rawKubernetesPodsWithOverrides = () => [],
    pbsServersWithOverrides: rawPbsServersWithOverrides,
    pmgGlobalDefaults,
    pmgServersWithOverrides: rawPmgServersWithOverrides,
    storageWithOverrides: rawStorageWithOverrides,
    storageGroupedByNode: rawStorageGroupedByNode,
    trueNASDatasetsWithOverrides: rawTrueNASDatasetsWithOverrides = () => [],
    trueNASDisksWithOverrides: rawTrueNASDisksWithOverrides = () => [],
    trueNASPoolsWithOverrides: rawTrueNASPoolsWithOverrides = () => [],
    trueNASSystemsWithOverrides: rawTrueNASSystemsWithOverrides = () => [],
    vmwareDatastoresWithOverrides: rawVmwareDatastoresWithOverrides = () => [],
    vmwareHostsWithOverrides: rawVmwareHostsWithOverrides = () => [],
    vmwareNetworksWithOverrides: rawVmwareNetworksWithOverrides = () => [],
    vmwareVMsWithOverrides: rawVmwareVMsWithOverrides = () => [],
  } = useThresholdsData(props, editingId, searchTerm);

  // Disabled can come from a linked node, not a Machine override. Count
  // exactly the rows the Custom only filter will show.
  const hasCustomOverride = (resource: TableResource) =>
    Boolean(resource.hasOverride || resource.disableConnectivity || resource.poweredOffSeverity);

  const resourceMatchesOverrideFilter = (resource: TableResource): boolean => {
    const filter = overrideFilter();
    if (filter === 'custom') {
      return hasCustomOverride(resource);
    }
    if (filter === 'disabled') {
      return Boolean(resource.disabled || isRowOfflineDisabled(resource));
    }
    return true;
  };

  const filterResources = (resources: TableResource[]): TableResource[] =>
    resources.filter(resourceMatchesOverrideFilter);

  const filterGroupedResources = (
    groups: Record<string, TableResource[]>,
  ): Record<string, TableResource[]> => {
    const filtered: Record<string, TableResource[]> = {};
    Object.entries(groups).forEach(([groupKey, resources]) => {
      const visibleResources = filterResources(resources);
      if (visibleResources.length > 0) {
        filtered[groupKey] = visibleResources;
      }
    });
    return filtered;
  };

  const nodesWithOverrides = createMemo(() => filterResources(rawNodesWithOverrides()));
  const agentsWithOverrides = createMemo(() => filterResources(rawAgentsWithOverrides()));
  const agentDisksWithOverrides = createMemo(() => filterResources(rawAgentDisksWithOverrides()));
  const agentDisksGroupedByAgent = createMemo(() =>
    filterGroupedResources(rawAgentDisksGroupedByAgent()),
  );
  const agentSensorsWithOverrides = createMemo(() =>
    filterResources(rawAgentSensorsWithOverrides()),
  );
  const agentSensorsGroupedByAgent = createMemo(() =>
    filterGroupedResources(rawAgentSensorsGroupedByAgent()),
  );
  const agentGPUsWithOverrides = createMemo(() => filterResources(rawAgentGPUsWithOverrides()));
  const agentGPUsGroupedByAgent = createMemo(() =>
    filterGroupedResources(rawAgentGPUsGroupedByAgent()),
  );
  const dockerHostsWithOverrides = createMemo(() => filterResources(rawDockerHostsWithOverrides()));
  const dockerContainersGroupedByHost = createMemo(() =>
    filterGroupedResources(rawDockerContainersGroupedByHost()),
  );
  const dockerContainersFlat = createMemo(() => filterResources(rawDockerContainersFlat()));
  const guestsGroupedByNode = createMemo(() => filterGroupedResources(rawGuestsGroupedByNode()));
  const guestsFlat = createMemo(() => filterResources(rawGuestsFlat()));
  const guestDisksGroupedByGuest = createMemo(() =>
    filterGroupedResources(rawGuestDisksGroupedByGuest()),
  );
  const guestDisksWithOverrides = createMemo(() => filterResources(rawGuestDisksWithOverrides()));
  const kubernetesClustersWithOverrides = createMemo(() =>
    filterResources(rawKubernetesClustersWithOverrides()),
  );
  const kubernetesDeploymentsWithOverrides = createMemo(() =>
    filterResources(rawKubernetesDeploymentsWithOverrides()),
  );
  const kubernetesNamespacesWithOverrides = createMemo(() =>
    filterResources(rawKubernetesNamespacesWithOverrides()),
  );
  const kubernetesNodesWithOverrides = createMemo(() =>
    filterResources(rawKubernetesNodesWithOverrides()),
  );
  const kubernetesPodsWithOverrides = createMemo(() =>
    filterResources(rawKubernetesPodsWithOverrides()),
  );
  const pbsServersWithOverrides = createMemo(() => filterResources(rawPbsServersWithOverrides()));
  const pmgServersWithOverrides = createMemo(() => filterResources(rawPmgServersWithOverrides()));
  const storageWithOverrides = createMemo(() => filterResources(rawStorageWithOverrides()));
  const storageGroupedByNode = createMemo(() => filterGroupedResources(rawStorageGroupedByNode()));
  const trueNASDatasetsWithOverrides = createMemo(() =>
    filterResources(rawTrueNASDatasetsWithOverrides()),
  );
  const trueNASDisksWithOverrides = createMemo(() =>
    filterResources(rawTrueNASDisksWithOverrides()),
  );
  const trueNASPoolsWithOverrides = createMemo(() =>
    filterResources(rawTrueNASPoolsWithOverrides()),
  );
  const trueNASSystemsWithOverrides = createMemo(() =>
    filterResources(rawTrueNASSystemsWithOverrides()),
  );
  const vmwareDatastoresWithOverrides = createMemo(() =>
    filterResources(rawVmwareDatastoresWithOverrides()),
  );
  const vmwareHostsWithOverrides = createMemo(() => filterResources(rawVmwareHostsWithOverrides()));
  const vmwareNetworksWithOverrides = createMemo(() =>
    filterResources(rawVmwareNetworksWithOverrides()),
  );
  const vmwareVMsWithOverrides = createMemo(() => filterResources(rawVmwareVMsWithOverrides()));

  // Deep-links to a threshold section arrive as `#pbs`, `#pmg`, `#backups`,
  // `#snapshots`, `#dockerContainers`, `#dockerServiceGap`, or `#smart`.
  // Expand collapsible targets and scroll them into view once their anchor mounts.
  const [sectionElements, setSectionElements] = createSignal<Record<string, HTMLElement | null>>(
    {},
  );
  const SECTION_HASH_TABS: Record<string, ThresholdsActiveTab> = {
    pbs: 'proxmox',
    pmg: 'proxmox',
    backups: 'proxmox',
    snapshots: 'proxmox',
    dockerContainers: 'docker',
    dockerServiceGap: 'docker',
    smart: 'systems',
  };
  const [lastSectionHashScrolled, setLastSectionHashScrolled] = createSignal<string | null>(null);
  let lastSectionHashExpanded: string | null = null;
  let pendingPostExpandSection: string | null = null;
  let pendingScrollFrame: number | undefined;
  let pendingScrollInnerFrame: number | undefined;

  const cancelPendingSectionScroll = () => {
    if (typeof window === 'undefined') return;
    if (pendingScrollFrame !== undefined) {
      window.cancelAnimationFrame(pendingScrollFrame);
      pendingScrollFrame = undefined;
    }
    if (pendingScrollInnerFrame !== undefined) {
      window.cancelAnimationFrame(pendingScrollInnerFrame);
      pendingScrollInnerFrame = undefined;
    }
  };

  onCleanup(cancelPendingSectionScroll);

  createEffect(() => {
    const hash = location.hash ?? '';
    const sectionId = hash.startsWith('#') ? hash.slice(1) : '';
    const expectedTab = SECTION_HASH_TABS[sectionId];
    const target = sectionElements()[sectionId];

    if (!expectedTab || activeTab() !== expectedTab) {
      if (!expectedTab) {
        setLastSectionHashScrolled(null);
        lastSectionHashExpanded = null;
        pendingPostExpandSection = null;
        cancelPendingSectionScroll();
      }
      return;
    }

    if (hash === lastSectionHashScrolled()) {
      return;
    }

    const wasCollapsed = isCollapsed(sectionId);
    if (wasCollapsed) {
      lastSectionHashExpanded = hash;
      pendingPostExpandSection = sectionId;
      setCollapsed(sectionId, false);
      return;
    }

    if (lastSectionHashExpanded !== hash) {
      lastSectionHashExpanded = hash;
      setCollapsed(sectionId, false);
    }

    if (!target || target.isConnected === false) {
      return;
    }

    const shouldWaitForExpandLayout = pendingPostExpandSection === sectionId;
    pendingPostExpandSection = null;
    setLastSectionHashScrolled(hash);

    if (
      shouldWaitForExpandLayout &&
      typeof window !== 'undefined' &&
      typeof window.requestAnimationFrame === 'function'
    ) {
      cancelPendingSectionScroll();
      pendingScrollFrame = window.requestAnimationFrame(() => {
        pendingScrollFrame = undefined;
        pendingScrollInnerFrame = window.requestAnimationFrame(() => {
          pendingScrollInnerFrame = undefined;
          const currentTarget = sectionElements()[sectionId] ?? target;
          if (currentTarget.isConnected === false) {
            return;
          }
          currentTarget.scrollIntoView({ block: 'start' });
        });
      });
      return;
    }

    target.scrollIntoView({ block: 'start' });
  });

  const {
    backupDefaultsRecord,
    backupFactoryConfig,
    backupFactoryDefaultsRecord,
    backupOverridesCount,
    sanitizeBackupConfig,
    sanitizeSnapshotConfig,
    snapshotDefaultsRecord,
    snapshotFactoryConfig,
    snapshotFactoryDefaultsRecord,
    snapshotOverridesCount,
  } = useThresholdsRecoveryDefaultsState(props);

  const [draftBackupFreshnessIds, setDraftBackupFreshnessIds] = createSignal<string[]>([]);

  const guestBackupFreshnessState = createMemo(() =>
    resolveGuestBackupFreshnessState({
      guests: props.allGuests?.() ?? [],
      overrides: props.overrides?.() ?? [],
      rawOverridesConfig: props.rawOverridesConfig?.() ?? {},
      backupDefaults: props.backupDefaults(),
      draftStorageIds: draftBackupFreshnessIds(),
    }),
  );

  const addDraftGuestBackupFreshness = (storageId: string) => {
    setDraftBackupFreshnessIds((prev) => (prev.includes(storageId) ? prev : [...prev, storageId]));
  };

  const countOverrides = (resources: TableResource[] | undefined) =>
    resources?.filter(hasCustomOverride).length ?? 0;

  const registerSection = (key: string) => (element: HTMLElement | null) => {
    setSectionElements((prev) => {
      if (prev[key] === element) {
        return prev;
      }
      return { ...prev, [key]: element };
    });
  };

  const updateSnapshotDefaults = (
    updater: SnapshotAlertConfig | ((prev: SnapshotAlertConfig) => SnapshotAlertConfig),
  ) => {
    props.setSnapshotDefaults((prev) => {
      const next =
        typeof updater === 'function'
          ? (updater as (prev: SnapshotAlertConfig) => SnapshotAlertConfig)(prev)
          : { ...prev, ...updater };
      return sanitizeSnapshotConfig(next);
    });
    props.setHasUnsavedChanges(true);
  };

  const updateBackupDefaults = (
    updater: BackupAlertConfig | ((prev: BackupAlertConfig) => BackupAlertConfig),
  ) => {
    props.setBackupDefaults((prev) => {
      const next =
        typeof updater === 'function'
          ? (updater as (prev: BackupAlertConfig) => BackupAlertConfig)(prev)
          : { ...prev, ...updater };
      return sanitizeBackupConfig(next);
    });
    props.setHasUnsavedChanges(true);
  };

  const setPMGGlobalDefaults = (
    value:
      | Record<string, number | undefined>
      | ((prev: Record<string, number | undefined>) => Record<string, number | undefined>),
  ) => {
    const current = pmgGlobalDefaults();
    const nextRecord =
      typeof value === 'function' ? value({ ...current }) : { ...current, ...value };

    let changed = false;
    props.setPMGThresholds((prev: PMGThresholdDefaults) => {
      const updated: PMGThresholdDefaults = { ...prev };
      PMG_THRESHOLD_COLUMNS.forEach(({ key, normalized }) => {
        const raw = nextRecord[normalized];
        if (typeof raw === 'number' && !Number.isNaN(raw)) {
          const sanitized = Math.max(0, Math.round(raw));
          if (updated[key] !== sanitized) {
            updated[key] = sanitized;
            changed = true;
          }
        }
      });
      return updated;
    });

    if (changed) {
      props.setHasUnsavedChanges(true);
    }
  };

  const summaryItems = createMemo<ThresholdsSummaryItem[]>(() => {
    try {
      const items: ThresholdsSummaryItem[] = [
        {
          key: 'nodes',
          label: 'Virtualization Hosts',
          matched: nodesWithOverrides().length,
          overrides: countOverrides(rawNodesWithOverrides()),
          tab: 'proxmox',
          total: props.nodes?.length ?? 0,
        },
        {
          key: 'dockerHosts',
          label: 'Container Runtimes',
          matched: dockerHostsWithOverrides().length,
          overrides: countOverrides(rawDockerHostsWithOverrides()),
          tab: 'docker',
          total: props.containerRuntimes?.length ?? 0,
        },
        {
          key: 'agents',
          label: 'Machines',
          matched: agentsWithOverrides().length,
          overrides: countOverrides(rawAgentsWithOverrides()),
          tab: 'systems',
          total: agentsTotal?.() ?? props.agents?.length ?? 0,
        },
        {
          key: 'agentDisks',
          label: 'Machine Disks',
          matched: agentDisksWithOverrides().length,
          overrides: countOverrides(rawAgentDisksWithOverrides()),
          tab: 'systems',
          total: agentDisksTotal?.() ?? rawAgentDisksWithOverrides().length,
        },
        {
          key: 'agentSensors',
          label: 'Machine Sensors',
          matched: agentSensorsWithOverrides().length,
          overrides: countOverrides(rawAgentSensorsWithOverrides()),
          tab: 'systems',
          total: agentSensorsTotal?.() ?? rawAgentSensorsWithOverrides().length,
        },
        {
          key: 'agentGPUs',
          label: 'Machine GPUs',
          matched: agentGPUsWithOverrides().length,
          overrides: countOverrides(rawAgentGPUsWithOverrides()),
          tab: 'systems',
          total: agentGPUsTotal?.() ?? rawAgentGPUsWithOverrides().length,
        },
        {
          key: 'storage',
          label: 'Storage',
          matched: storageWithOverrides().length,
          overrides: countOverrides(rawStorageWithOverrides()),
          tab: 'proxmox',
          total: props.storage?.length ?? 0,
        },
        {
          key: 'backups',
          label: 'Recovery',
          matched: 1,
          overrides: backupOverridesCount() + guestBackupFreshnessState().savedOverrideCount,
          tab: 'proxmox',
          total: 1,
        },
        {
          key: 'snapshots',
          label: 'Snapshot Age',
          matched: 1,
          overrides: snapshotOverridesCount(),
          tab: 'proxmox',
          total: 1,
        },
        {
          key: 'pbs',
          label: 'PBS Servers',
          matched: pbsServersWithOverrides().length,
          overrides: countOverrides(rawPbsServersWithOverrides()),
          tab: 'proxmox',
          total: props.pbsInstances?.length ?? 0,
        },
        {
          key: 'pmg',
          label: 'Mail Gateways',
          matched: pmgServersWithOverrides().length,
          overrides: countOverrides(rawPmgServersWithOverrides()),
          tab: 'proxmox',
          total: props.pmgInstances?.length ?? 0,
        },
        {
          key: 'dockerContainers',
          label: 'Containers',
          matched: dockerContainersFlat().length,
          overrides: countOverrides(rawDockerContainersFlat()),
          tab: 'docker',
          total: totalDockerContainers() ?? 0,
        },
        {
          key: 'guests',
          label: 'VMs & Containers',
          matched: guestsFlat().length,
          overrides: countOverrides(rawGuestsFlat()),
          tab: 'proxmox',
          total: props.allGuests?.()?.length ?? 0,
        },
        {
          key: 'guestDisks',
          label: 'Guest Filesystems',
          matched: guestDisksWithOverrides().length,
          overrides: countOverrides(rawGuestDisksWithOverrides()),
          tab: 'proxmox',
          total: guestDisksTotal?.() ?? rawGuestDisksWithOverrides().length,
        },
        {
          key: 'kubernetesClusters',
          label: 'Kubernetes Clusters',
          matched: kubernetesClustersWithOverrides().length,
          overrides: countOverrides(rawKubernetesClustersWithOverrides()),
          tab: 'kubernetes',
          total:
            platformTotals?.kubernetesClusters?.() ?? rawKubernetesClustersWithOverrides().length,
        },
        {
          key: 'kubernetesNodes',
          label: 'Kubernetes Nodes',
          matched: kubernetesNodesWithOverrides().length,
          overrides: countOverrides(rawKubernetesNodesWithOverrides()),
          tab: 'kubernetes',
          total: platformTotals?.kubernetesNodes?.() ?? rawKubernetesNodesWithOverrides().length,
        },
        {
          key: 'kubernetesNamespaces',
          label: 'Namespaces',
          matched: kubernetesNamespacesWithOverrides().length,
          overrides: countOverrides(rawKubernetesNamespacesWithOverrides()),
          tab: 'kubernetes',
          total:
            platformTotals?.kubernetesNamespaces?.() ??
            rawKubernetesNamespacesWithOverrides().length,
        },
        {
          key: 'kubernetesDeployments',
          label: 'Deployments',
          matched: kubernetesDeploymentsWithOverrides().length,
          overrides: countOverrides(rawKubernetesDeploymentsWithOverrides()),
          tab: 'kubernetes',
          total:
            platformTotals?.kubernetesDeployments?.() ??
            rawKubernetesDeploymentsWithOverrides().length,
        },
        {
          key: 'kubernetesPods',
          label: 'Pods',
          matched: kubernetesPodsWithOverrides().length,
          overrides: countOverrides(rawKubernetesPodsWithOverrides()),
          tab: 'kubernetes',
          total: platformTotals?.kubernetesPods?.() ?? rawKubernetesPodsWithOverrides().length,
        },
        {
          key: 'trueNASSystems',
          label: 'TrueNAS Systems',
          matched: trueNASSystemsWithOverrides().length,
          overrides: countOverrides(rawTrueNASSystemsWithOverrides()),
          tab: 'truenas',
          total: platformTotals?.trueNASSystems?.() ?? rawTrueNASSystemsWithOverrides().length,
        },
        {
          key: 'trueNASPools',
          label: 'Pools',
          matched: trueNASPoolsWithOverrides().length,
          overrides: countOverrides(rawTrueNASPoolsWithOverrides()),
          tab: 'truenas',
          total: platformTotals?.trueNASPools?.() ?? rawTrueNASPoolsWithOverrides().length,
        },
        {
          key: 'trueNASDatasets',
          label: 'Datasets',
          matched: trueNASDatasetsWithOverrides().length,
          overrides: countOverrides(rawTrueNASDatasetsWithOverrides()),
          tab: 'truenas',
          total: platformTotals?.trueNASDatasets?.() ?? rawTrueNASDatasetsWithOverrides().length,
        },
        {
          key: 'trueNASDisks',
          label: 'Disks',
          matched: trueNASDisksWithOverrides().length,
          overrides: countOverrides(rawTrueNASDisksWithOverrides()),
          tab: 'truenas',
          total: platformTotals?.trueNASDisks?.() ?? rawTrueNASDisksWithOverrides().length,
        },
        {
          key: 'vmwareHosts',
          label: 'vSphere Hosts',
          matched: vmwareHostsWithOverrides().length,
          overrides: countOverrides(rawVmwareHostsWithOverrides()),
          tab: 'vmware',
          total: platformTotals?.vmwareHosts?.() ?? rawVmwareHostsWithOverrides().length,
        },
        {
          key: 'vmwareVMs',
          label: 'vSphere VMs',
          matched: vmwareVMsWithOverrides().length,
          overrides: countOverrides(rawVmwareVMsWithOverrides()),
          tab: 'vmware',
          total: platformTotals?.vmwareVMs?.() ?? rawVmwareVMsWithOverrides().length,
        },
        {
          key: 'vmwareDatastores',
          label: 'Datastores',
          matched: vmwareDatastoresWithOverrides().length,
          overrides: countOverrides(rawVmwareDatastoresWithOverrides()),
          tab: 'vmware',
          total: platformTotals?.vmwareDatastores?.() ?? rawVmwareDatastoresWithOverrides().length,
        },
        {
          key: 'vmwareNetworks',
          label: 'Networks',
          matched: vmwareNetworksWithOverrides().length,
          overrides: countOverrides(rawVmwareNetworksWithOverrides()),
          tab: 'vmware',
          total: platformTotals?.vmwareNetworks?.() ?? rawVmwareNetworksWithOverrides().length,
        },
      ];

      return items
        .filter(
          (item) =>
            item.total > 0 ||
            item.overrides > 0 ||
            (item.key === 'dockerContainers' && hasDockerContainerPairError()) ||
            (item.key === 'pmg' && hasPMGPairError()),
        )
        .filter((item) => item.tab === activeTab());
    } catch (error) {
      logger.error('Error in summaryItems memo:', error);
      return [];
    }
  });

  const revealCustomOverrides = (sectionId: ThresholdsSummaryItem['key']) => {
    setOverrideFilter('custom');
    setCollapsed(sectionId, false);
    queueMicrotask(() => sectionElements()[sectionId]?.scrollIntoView({ block: 'start' }));
  };

  const hasSection = (key: string) => summaryItems().some((item) => item.key === key);

  const hasActiveFilters = createMemo(
    () => searchTerm().trim().length > 0 || overrideFilter() !== 'all',
  );

  const clearFilters = () => {
    setSearchTerm('');
    setOverrideFilter('all');
  };

  const resourceSummaryItems = createMemo(() =>
    summaryItems().filter((item) => item.key !== 'backups' && item.key !== 'snapshots'),
  );

  const showFilteredEmptyState = createMemo(
    () =>
      hasActiveFilters() &&
      resourceSummaryItems().length > 0 &&
      resourceSummaryItems().every((item) => item.matched === 0),
  );

  const filteredEmptyStateMessage = createMemo(() => FILTERED_EMPTY_STATE_BY_TAB[activeTab()]);

  const startEditing = (
    resourceId: string,
    currentThresholds: Record<string, number | undefined>,
    defaults: Record<string, number | undefined>,
    note?: string,
  ) => {
    keepOpenEdit();
    setEditingId(resourceId);
    setEditingThresholdDraft({ ...defaults, ...currentThresholds });
    setEditingNoteDraft(note ?? '');
  };

  const cancelEdit = () => {
    openEditChanged = false;
    props.setOpenEdit?.(null);
    setEditingId(null);
    setEditingThresholdDraft({});
    setEditingNoteDraft('');
  };

  // A changed row counts as unsaved while it is still open, so the page offers
  // Save and asks before it is left. Opening a row to look at it does not.
  let openEditChanged = false;
  const markOpenEditChanged = () => {
    if (openEditChanged) return;
    openEditChanged = true;
    props.setOpenEdit?.(keepOpenEdit);
  };
  const setEditingThresholds = (value: Record<string, number | undefined>) => {
    setEditingThresholdDraft(value);
    markOpenEditChanged();
  };
  const setEditingNote = (value: string) => {
    setEditingNoteDraft(value);
    markOpenEditChanged();
  };
  const saveEdit = (resourceId: string) => {
    if (openEditChanged) persistEdit(resourceId);
    // Nothing changed, or the resource is gone, so there is nothing to keep.
    if (editingId() !== null) cancelEdit();
  };
  function keepOpenEdit() {
    const resourceId = editingId();
    if (resourceId !== null && openEditChanged) saveEdit(resourceId);
  }
  // An open row holds the lists still, and a row that a filter hides can no
  // longer be saved, so the row closes, with its change kept, before they narrow.
  function closeOpenEdit() {
    const resourceId = editingId();
    if (resourceId !== null) saveEdit(resourceId);
  }
  onCleanup(() => {
    // Moving to another alert settings tab keeps every other edit, so it keeps
    // this one. Leaving the settings has already asked.
    if (isAlertsConfigurationPath(location.pathname)) keepOpenEdit();
    props.setOpenEdit?.(null);
  });

  const {
    handleSaveBulkEdit: persistBulkEdit,
    removeOverride,
    saveEdit: persistEdit,
    toggleBackup,
    toggleSnapshot,
    updateGuestBackupFreshness: persistGuestBackupFreshness,
  } = useThresholdsOverrideMutations({
    props,
    resources: {
      nodesWithOverrides,
      agentsWithOverrides,
      agentDisksWithOverrides,
      agentSensorsWithOverrides,
      agentGPUsWithOverrides,
      guestDisksWithOverrides,
      dockerHostsWithOverrides,
      guestsFlat,
      dockerContainersFlat,
      pbsServersWithOverrides,
      pmgServersWithOverrides,
      storageWithOverrides,
      kubernetesClustersWithOverrides,
      kubernetesNodesWithOverrides,
      kubernetesNamespacesWithOverrides,
      kubernetesDeploymentsWithOverrides,
      kubernetesPodsWithOverrides,
      trueNASSystemsWithOverrides,
      trueNASPoolsWithOverrides,
      trueNASDatasetsWithOverrides,
      trueNASDisksWithOverrides,
      vmwareHostsWithOverrides,
      vmwareVMsWithOverrides,
      vmwareDatastoresWithOverrides,
      vmwareNetworksWithOverrides,
    },
    editingThresholds,
    editingNote,
    bulkEditIds,
    cancelEdit,
  });

  const { setOfflineState, toggleDisabled, toggleNodeConnectivity } =
    useThresholdsAvailabilityMutations({
      props,
      resources: {
        nodesWithOverrides,
        agentsWithOverrides,
        agentDisksWithOverrides,
        agentSensorsWithOverrides,
        agentGPUsWithOverrides,
        guestDisksWithOverrides,
        dockerHostsWithOverrides,
        guestsFlat,
        dockerContainersFlat,
        pbsServersWithOverrides,
        pmgServersWithOverrides,
        storageWithOverrides,
        kubernetesClustersWithOverrides,
        kubernetesNodesWithOverrides,
        kubernetesNamespacesWithOverrides,
        kubernetesDeploymentsWithOverrides,
        kubernetesPodsWithOverrides,
        trueNASSystemsWithOverrides,
        trueNASPoolsWithOverrides,
        trueNASDatasetsWithOverrides,
        trueNASDisksWithOverrides,
        vmwareHostsWithOverrides,
        vmwareVMsWithOverrides,
        vmwareDatastoresWithOverrides,
        vmwareNetworksWithOverrides,
      },
    });

  const updateGuestBackupFreshness = (
    target: GuestBackupFreshnessTarget,
    freshHours: number | undefined,
    staleHours: number | undefined,
  ) => {
    addDraftGuestBackupFreshness(target.storageId);
    persistGuestBackupFreshness(target, freshHours, staleHours);
  };

  const resetGuestBackupFreshness = (target: GuestBackupFreshnessTarget) => {
    const hadSavedOverride = guestBackupFreshnessState().rows.some(
      (row) => row.storageId === target.storageId && row.hasSavedOverride,
    );
    setDraftBackupFreshnessIds((prev) => prev.filter((id) => id !== target.storageId));
    if (hadSavedOverride) {
      persistGuestBackupFreshness(target, undefined, undefined);
    }
  };

  const handleBulkEdit = (ids: string[], columns: string[]) => {
    setBulkEditIds(ids);
    setBulkEditColumns(columns);
    setIsBulkEditDialogOpen(true);
  };

  const handleSaveBulkEdit = (thresholds: Record<string, number | undefined>) => {
    setIsBulkEditDialogOpen(false);
    persistBulkEdit(thresholds);
    setBulkEditIds([]);
    setBulkEditColumns([]);
  };

  const updateMetricDelay = (
    typeKey:
      | 'guest'
      | 'node'
      | 'storage'
      | 'pbs'
      | 'agent'
      | 'k8s-cluster'
      | 'k8s-node'
      | 'k8s-deployment'
      | 'k8s-namespace'
      | 'pod'
      | 'truenas-system'
      | 'truenas-pool'
      | 'truenas-dataset'
      | 'truenas-disk'
      | 'vmware-host'
      | 'vmware-vm'
      | 'vmware-datastore'
      | 'vmware-network',
    metricKey: string,
    value: number | null,
  ) => {
    const normalizedMetric = metricKey.trim().toLowerCase();
    if (!normalizedMetric) return;

    let changed = false;
    props.setMetricTimeThresholds((prev) => {
      const current = prev ? { ...prev } : {};
      const existing = prev?.[typeKey];
      const typeOverrides = existing ? { ...existing } : {};

      if (value === null) {
        if (typeOverrides[normalizedMetric] === undefined) {
          return prev;
        }
        delete typeOverrides[normalizedMetric];
        changed = true;
      } else {
        const sanitized = Math.max(0, Math.round(value));
        if (typeOverrides[normalizedMetric] === sanitized) {
          return prev;
        }
        typeOverrides[normalizedMetric] = sanitized;
        changed = true;
      }

      if (!changed) {
        return prev;
      }

      if (Object.keys(typeOverrides).length === 0) {
        delete current[typeKey];
      } else {
        current[typeKey] = typeOverrides;
      }

      return current;
    });

    if (changed) {
      props.setHasUnsavedChanges(true);
    }
  };

  return {
    activeTab,
    addDraftGuestBackupFreshness,
    agentDisksGroupedByAgent,
    agentGroupHeaderMeta,
    agentDisksWithOverrides,
    agentSensorsGroupedByAgent,
    agentSensorsWithOverrides,
    agentGPUsGroupedByAgent,
    agentGPUsWithOverrides,
    agentsWithOverrides,
    alertsEnabled,
    backupDefaultsRecord,
    backupFactoryConfig,
    backupFactoryDefaultsRecord,
    backupOrphanedPresentation,
    backupOverridesCount,
    BACKUP_THRESHOLDS_EMPTY_STATE,
    bulkEditColumns,
    bulkEditIds,
    cancelEdit,
    clearFilters,
    collapseAll,
    CONTAINERS_FILTER_EMPTY_STATE,
    CONTAINER_RUNTIMES_FILTER_EMPTY_STATE,
    dismissHelpBanner,
    dockerContainersFlat,
    dockerContainersGroupedByHost,
    dockerHostGroupMeta,
    dockerHostsWithOverrides,
    dockerIgnoredInput,
    dockerIgnoredPrefixesPresentation,
    dockerServicePresentation,
    dockerUpdatePresentation,
    dockerUpdateDelayInputId,
    editingId,
    editingNote,
    editingThresholds,
    expandAll,
    filteredEmptyStateMessage,
    GUEST_DISKS_EMPTY_STATE,
    GUEST_DISKS_FILTER_EMPTY_STATE,
    GUEST_FILTERING_EMPTY_STATE,
    GUEST_THRESHOLDS_EMPTY_STATE,
    GUEST_THRESHOLDS_FILTER_EMPTY_STATE,
    guestBackupFreshnessState,
    guestFilterPresentation,
    guestDisksGroupedByGuest,
    guestDisksWithOverrides,
    guestGroupHeaderMeta,
    cachedMemoryVMNames,
    guestsFlat,
    guestsGroupedByNode,
    handleBulkEdit,
    handleDockerIgnoredChange,
    handleResetDockerIgnored,
    handleSaveBulkEdit,
    handleTabClick,
    hasActiveAlert,
    hasActiveFilters,
    hasSection,
    helpBannerDismissed,
    hasDockerSpecificControls,
    isBulkEditDialogOpen,
    isCollapsed,
    showFilteredEmptyState,
    kubernetesClustersWithOverrides,
    kubernetesDeploymentsWithOverrides,
    kubernetesNamespacesWithOverrides,
    kubernetesNodesWithOverrides,
    kubernetesPodsWithOverrides,
    nodesWithOverrides,
    NODE_THRESHOLDS_FILTER_EMPTY_STATE,
    pbsServersWithOverrides,
    PBS_THRESHOLDS_EMPTY_STATE,
    PBS_THRESHOLDS_FILTER_EMPTY_STATE,
    pmgGlobalDefaults,
    PMG_THRESHOLDS_EMPTY_STATE,
    PMG_THRESHOLDS_FILTER_EMPTY_STATE,
    pmgServersWithOverrides,
    registerSection,
    removeOverride,
    resetGuestBackupFreshness,
    overrideFilter,
    saveEdit,
    searchTerm,
    sectionTitles,
    serviceCriticalInputId,
    serviceGapValidationMessage,
    serviceWarnInputId,
    setActiveTab,
    setBulkEditColumns,
    setBulkEditIds,
    setDockerIgnoredInput,
    setEditingId,
    setEditingNote,
    setEditingThresholds,
    setHasUnsavedChanges: props.setHasUnsavedChanges,
    setIsBulkEditDialogOpen,
    setOverrideFilter,
    setOfflineState,
    setPMGGlobalDefaults,
    SNAPSHOT_THRESHOLDS_EMPTY_STATE,
    snapshotDefaultsRecord,
    snapshotFactoryConfig,
    snapshotFactoryDefaultsRecord,
    snapshotOverridesCount,
    startEditing,
    storageGroupedByNode,
    storageWithOverrides,
    STORAGE_THRESHOLDS_EMPTY_STATE,
    STORAGE_THRESHOLDS_FILTER_EMPTY_STATE,
    summaryItems,
    trueNASDatasetsWithOverrides,
    trueNASDisksWithOverrides,
    trueNASPoolsWithOverrides,
    trueNASSystemsWithOverrides,
    vmwareDatastoresWithOverrides,
    vmwareHostsWithOverrides,
    vmwareNetworksWithOverrides,
    vmwareVMsWithOverrides,
    toggleBackup,
    toggleDisabled,
    toggleNodeConnectivity,
    toggleSection,
    toggleSnapshot,
    totalDockerContainers,
    updateBackupDefaults,
    updateGuestBackupFreshness,
    updateMetricDelay,
    updateSnapshotDefaults,
    setSearchTerm,
    AGENT_DISKS_EMPTY_STATE,
    AGENT_DISKS_FILTER_EMPTY_STATE,
    AGENT_SENSORS_EMPTY_STATE,
    AGENT_SENSORS_FILTER_EMPTY_STATE,
    AGENT_GPUS_FILTER_EMPTY_STATE,
    AGENT_THRESHOLDS_FILTER_EMPTY_STATE,
    helpBanner: ALERT_THRESHOLDS_HELP_BANNER,
    helpDismissLabel: ALERT_THRESHOLDS_HELP_DISMISS_LABEL,
    getAlertThresholdsOverrideCountLabel,
    overridesPresentation: ALERT_THRESHOLDS_OVERRIDES_PRESENTATION,
    searchPlaceholder: ALERT_THRESHOLDS_SEARCH_PLACEHOLDER,
    revealCustomOverrides,
  } as const;
}

export type ThresholdsTableState = ReturnType<typeof useThresholdsTableState>;
