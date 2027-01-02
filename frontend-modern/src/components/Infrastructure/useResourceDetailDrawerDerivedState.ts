import { createMemo, type Accessor } from 'solid-js';
import { showsPatrolFor } from '@/features/patrol/patrolPresence';
import type { Resource, ResourceAvailabilityMeta, ResourceRelationship } from '@/types/resource';
import type { Alert, HostNetworkInterface } from '@/types/api';
import { requiresGovernedResourceDisplay } from '@/types/resource';
import type { ResourceVMwareMeta } from '@/types/resource';
import { formatAbsoluteTime, formatRelativeTime } from '@/utils/format';
import { getServerNow, useRelativeTimeNow } from '@/utils/relativeTimeClock';
import { getAgentStatusIndicator } from '@/utils/status';
import {
  getAgentFirstReportStatusIndicator,
  hasPulseAgentSourceEvidence,
  isTrueNASSystemResource,
} from '@/utils/agentResources';
import {
  applyDockerSourceFreshness,
  getDockerContainerStaleNotice,
  mapDockerContainerStatus,
  resolveDockerStaleNoticeAt,
} from '@/features/docker/dockerPageModel';
import {
  dedupeResourceBadges,
  getInfrastructureSystemIdentityBadges,
  getPlatformBadge,
  getSourceBadge,
  getTypeBadge,
  getUnifiedSourceBadges,
} from '@/utils/resourceBadgePresentation';
import {
  getPreferredResourceClusterName,
  getPreferredInfrastructureDisplayName,
} from '@/utils/resourceIdentity';
import { areSystemSettingsLoaded, shouldHideDockerUpdateActions } from '@/stores/systemSettings';
import { useAlertsActivation } from '@/stores/alertsActivation';
import { getAlertsForUnifiedResource } from '@/utils/alerts';
import { getTemperatureAlertTone } from '@/utils/temperature';
import { getHostOpenTemperatureAlertSeverity } from '@/features/platformPage/hostRowAlerts';
import { getPhysicalDiskOpenTemperatureAlertSeverity } from '@/features/storageBackups/diskTemperaturePresentation';
import { hostOverrideIdCandidates } from '@/features/alerts/alertOverridesModel';
import { getAgentDiskTempAlertKeys } from '@/components/Storage/physicalDiskAlertOwner';
import {
  getResourcePolicyBadges,
  getResourcePolicyGovernedSummary,
  getResourcePolicyRedactionLabels,
  getResourceRoutingScopeLabel,
  hasDefaultResourcePolicyPosture,
} from '@/utils/resourcePolicyPresentation';
import { formatResourceAnalysisSummary } from '@/utils/resourceAnalysisPresentation';
import type { ResourceIntelligence } from '@/types/aiIntelligence';
import {
  createHostSensorPreferences,
  getSensorCurrentMetrics,
  hasTemperatureSensors,
  withSensorHistorySeries,
  withSensorNames,
} from './hostSensorPreferences';
import {
  buildCustomSensorRows,
  buildNativeSensorChipGroups,
  buildTemperatureRows,
  getAgentSensorTemperatureTone,
  toAgentFromResource,
  toNodeFromProxmox,
  type AgentPlatformData,
  type DockerPlatformData,
  type KubernetesPlatformData,
  type PlatformData,
} from '@/components/Infrastructure/resourceDetailMappers';
import {
  getAgentReadingsLastKnownReason,
  getStandaloneMachineStaleness,
  getStandaloneVMStaleness,
} from '@/features/standalone/standaloneStaleness';
import {
  getResourceGuestReadPrecaution,
  toDiscoveryConfig,
} from '@/components/Infrastructure/resourceDetailDiscoveryModel';
import {
  buildPbsActiveTasks,
  buildPbsVisibleJobBreakdown,
  buildPmgVisibleMailBreakdown,
  buildPmgVisibleQueueBreakdown,
  getPbsJobTotal,
  getPmgQueueBacklog,
  getServiceDetailsSummary,
} from './resourceDetailDrawerServiceModel';
import {
  buildAccessSummary,
  buildHostDetailCards,
  buildHostDetailSummary,
  buildKubernetesCapabilityBadges,
  buildRelatedLinks,
  buildSourceSummary,
  hasRuntimeOperationalContext as buildHasRuntimeOperationalContext,
} from './resourceDetailDrawerOperationalModel';
import {
  getResourceMetricsHistoryCurrentMetrics,
  getResourceMetricsHistoryDeferredMetrics,
  getResourceMetricsHistoryGroups,
  getResourceMetricsHistoryTarget,
  hasLiveResourceMetricsHistoryStaleAge,
  isStandaloneAgentVM,
  isTrueNASScopedResource,
  resourceSupportsMetricsHistory,
} from './resourceDetailDrawerMetricsHistoryModel';
import {
  buildIdentityMatchInfo,
  buildResourceDebugBundle,
  buildResourceIdentityView,
  buildSourceSections,
} from './resourceDetailDrawerIdentityModel';
import { buildVMwareDetailSections } from './resourceDetailDrawerVmwareModel';
import { buildTrueNASDetailSections } from './resourceDetailDrawerTrueNASModel';
import { buildKubernetesDetailSections } from './resourceDetailDrawerKubernetesModel';
import { getResourceHealthIssuePresentation } from './resourceHealthPresentation';
import {
  getKubernetesSourceFreshnessNotice,
  getResourceStaleness,
  hasUnrelatedImpairedSourceFor,
} from '@/features/platformPage/resourceStaleness';
import { getAvailabilityProbePresentation } from '@/utils/availabilityProbePresentation';
import { getPBSServerPollStaleness } from '@/features/proxmox/proxmoxBackupStaleness';
import { getCephClusterStaleNotice } from '@/features/proxmox/proxmoxCephClusterDrawerModel';
import { getMailGatewayStaleNotice } from '@/features/proxmox/ProxmoxMailGatewayDrawer';
import { getTrueNASStaleNotice } from '@/utils/truenasDatasetState';
import { getVmwareStaleNotice } from '@/utils/vmwareDisplay';

// What Patrol can watch by itself: things that run, with readings of their own.
const PATROL_TAB_TYPES: ReadonlySet<string> = new Set(['app-container', 'agent']);

type DrawerTab = 'overview' | 'patrol' | 'manage' | 'mail' | 'namespaces' | 'debug';

interface UseResourceDetailDrawerDerivedStateOptions {
  resource: Resource;
  parentHost?: Resource;
  activeAlerts?: Record<string, Alert>;
  resolveResourceLabel?: (resourceId: string) => string | null | undefined;
  debugEnabled: Accessor<boolean>;
  resourceIntelligence: Accessor<ResourceIntelligence | null>;
  resourceRelationships?: Accessor<readonly ResourceRelationship[] | null | undefined>;
}

export const useResourceDetailDrawerDerivedState = (
  options: UseResourceDetailDrawerDerivedStateOptions,
) => {
  const resource = () => options.resource;
  const parentHost = () => options.parentHost;
  const {
    resolveResourceLabel: resolveResourceLabelInput,
    debugEnabled,
    resourceIntelligence,
  } = options;

  const displayName = createMemo(() => getPreferredInfrastructureDisplayName(resource()));
  const kubernetesClusterName = createMemo(() => getPreferredResourceClusterName(resource()) ?? '');
  const resolveResourceLabel = (resourceId: string): string =>
    resolveResourceLabelInput?.(resourceId)?.trim() || resourceId;
  const dockerContainerStaleNoticeBase = createMemo(() =>
    resource().type === 'app-container' && !isTrueNASScopedResource(resource())
      ? getDockerContainerStaleNotice(resource(), parentHost())
      : null,
  );
  // A container's dot reads its run state, health check, and Docker source
  // freshness, the same mapper its table row uses, so a stale or unhealthy
  // container is not green here while amber/red in the row above. Directly
  // opened platform, standalone, and availability drawers likewise avoid
  // reading green when collection is stale, degraded, or errored.
  const statusIndicator = createMemo(() => {
    const current = resource();
    if (current.type === 'app-container' && !isTrueNASScopedResource(current)) {
      return applyDockerSourceFreshness(current, mapDockerContainerStatus(current), () =>
        dockerContainerStaleNoticeBase(),
      );
    }
    const base =
      getAgentFirstReportStatusIndicator(current) ??
      getAgentStatusIndicator({ status: current.status });
    if (base.variant === 'danger' || base.variant === 'warning') {
      return base;
    }
    const warn = (label: string | null | undefined) =>
      label ? { variant: 'warning' as const, label } : null;
    if (isTrueNASScopedResource(current)) {
      const hit = warn(getTrueNASStaleNotice(current)?.badge);
      if (hit) return hit;
    }
    if (
      current.type.startsWith('k8s-') ||
      current.type === 'pod' ||
      current.platformType === 'kubernetes'
    ) {
      const hit = warn(getKubernetesSourceFreshnessNotice(current)?.label);
      if (hit) return hit;
    }
    if (
      current.platformType === 'vmware-vsphere' ||
      current.platformScopes?.includes('vmware-vsphere') === true ||
      Boolean(current.vmware)
    ) {
      const vmwareFreshness = getVmwareStaleNotice(current);
      const hit = warn(
        vmwareFreshness &&
          (vmwareFreshness.kind === 'error' ? 'Collection error' : vmwareFreshness.badge),
      );
      if (hit) return hit;
    }
    const proxmoxFreshness =
      current.type === 'pbs' || current.platformType === 'proxmox-pbs'
        ? getPBSServerPollStaleness(current, getServerNow())?.badge
        : current.type === 'pmg' || current.platformType === 'proxmox-pmg'
          ? getMailGatewayStaleNotice(current)?.badge
          : current.type === 'ceph'
            ? getCephClusterStaleNotice(current)?.badge
            : null;
    if (proxmoxFreshness) return { variant: 'warning' as const, label: proxmoxFreshness };
    if (
      current.type === 'agent' &&
      current.platformType !== 'vmware-vsphere' &&
      !current.vmware &&
      !isTrueNASScopedResource(current)
    ) {
      const machineFreshness = getStandaloneMachineStaleness(current, getServerNow(), {
        includeClockStale: false,
      });
      const hit = warn(
        machineFreshness &&
          (machineFreshness.kind === 'collection-error' ? 'Collection error' : 'Stale'),
      );
      if (hit) return hit;
    }
    if (
      isStandaloneAgentVM(current) &&
      getStandaloneVMStaleness(current, parentHost(), getServerNow())
    ) {
      return { variant: 'warning' as const, label: 'Stale' };
    }
    if (current.type === 'network-endpoint' || current.platformType === 'availability') {
      const availability =
        current.availability ??
        (current.platformData?.availability as ResourceAvailabilityMeta | undefined);
      if (availability && availability.enabled !== false) {
        const probe = getAvailabilityProbePresentation(current, new Date(getServerNow()));
        if (
          availability.probeOutcome === 'stale' ||
          probe?.freshnessLabel === 'stale' ||
          (probe?.freshnessLabel !== 'fresh' &&
            getResourceStaleness(current) !== null &&
            !hasUnrelatedImpairedSourceFor(current, 'availability', { countSourceErrors: true }))
        ) {
          return { variant: 'warning' as const, label: 'Stale' };
        }
      }
    }
    return base;
  });
  const healthIssue = createMemo(() => getResourceHealthIssuePresentation(resource()));
  // An open drawer keeps its rows while a resource's timestamps stay the same,
  // which is exactly when a silent resource's Last seen must keep aging, so
  // the drawer's ages read the shared clock.
  const now = useRelativeTimeNow();
  const dockerContainerStaleNotice = createMemo(() => {
    const notice = dockerContainerStaleNoticeBase();
    if (!notice) return null;
    if (typeof notice.lastReadingMs === 'number') {
      const resolved = resolveDockerStaleNoticeAt(notice, now());
      return {
        label: resolved.label,
        detail: resolved.detail,
      };
    }
    return {
      label: notice.label,
      detail: notice.detail,
    };
  });
  const lastSeen = createMemo(() => formatRelativeTime(resource().lastSeen, { now: now() }));
  const lastSeenAbsolute = createMemo(() => formatAbsoluteTime(resource().lastSeen));

  const platformBadge = () => getPlatformBadge(resource().platformType);
  const sourceBadge = () => getSourceBadge(resource().sourceType);
  const typeBadge = () => getTypeBadge(resource().type);
  const platformData = () => resource().platformData as PlatformData | undefined;
  const unifiedSourceBadges = createMemo(() => {
    const sources = resource().sources;
    return getUnifiedSourceBadges(
      Array.isArray(sources) && sources.length > 0 ? sources : (platformData()?.sources ?? []),
    );
  });
  const systemIdentityBadges = createMemo(() => getInfrastructureSystemIdentityBadges(resource()));
  const hasUnifiedSources = () => unifiedSourceBadges().length > 0;
  const headerBadges = createMemo(() => {
    const identityBadges =
      systemIdentityBadges().length > 0
        ? systemIdentityBadges()
        : hasUnifiedSources()
          ? unifiedSourceBadges()
          : [platformBadge(), sourceBadge()];
    const current = resource();
    if (!isTrueNASSystemResource(current)) {
      // Ordinary Docker containers already open from the Docker Containers table;
      // repeating "Container" and "Docker / Podman" chips adds header noise without
      // new identity signal. Keep badges when sources are merged or an OS differs.
      const onlyGenericDockerIdentity =
        unifiedSourceBadges().length <= 1 &&
        identityBadges.every((badge) => !badge || badge.label === 'Docker / Podman');
      if (
        current.type === 'app-container' &&
        current.platformType === 'docker' &&
        onlyGenericDockerIdentity
      ) {
        return [];
      }
      // Availability checks already display their protocol chip (ICMP, HTTP, TCP)
      // inside the Availability view; the generic "Network Endpoint" type label
      // adds header noise without extra signal.
      if (
        (current.type === 'network-endpoint' || current.platformType === 'availability') &&
        systemIdentityBadges().length > 0
      ) {
        return dedupeResourceBadges(identityBadges);
      }
      return dedupeResourceBadges([typeBadge(), ...identityBadges]);
    }

    // Native TrueNAS API systems share the agent resource type and may carry
    // an Agent facet for API readings. Only source evidence means Pulse Agent.
    const hasAgent = hasPulseAgentSourceEvidence(current);
    const sourceLabel = hasAgent ? 'API+Agent' : 'API';
    const sourceTitle = hasAgent ? 'TrueNAS API and Pulse Agent' : 'TrueNAS API';
    const [identity, ...otherBadges] = identityBadges;
    const badge = identity ?? getSourceBadge(hasAgent ? 'hybrid' : 'api');
    // Keep the source and version together without another row of chips on phones.
    return dedupeResourceBadges([
      badge && {
        ...badge,
        label: identity ? `${identity.label} · ${sourceLabel}` : sourceLabel,
        title: identity ? `${identity.title ?? identity.label} · ${sourceTitle}` : sourceTitle,
      },
      ...otherBadges,
    ]);
  });
  const policyBadges = createMemo(() => getResourcePolicyBadges(resource().policy));
  const policyRedactions = createMemo(() => getResourcePolicyRedactionLabels(resource().policy));
  const governanceSummary = createMemo(() =>
    requiresGovernedResourceDisplay(resource().policy)
      ? getResourcePolicyGovernedSummary(resource())
      : (resource().aiSafeSummary?.trim() ?? ''),
  );
  const hasGovernanceData = createMemo(
    () =>
      !hasDefaultResourcePolicyPosture(resource().policy) &&
      (policyBadges().length > 0 || Boolean(governanceSummary())),
  );

  const agentMeta = () =>
    resource().agent ?? (platformData()?.agent as AgentPlatformData | undefined);
  const kubernetesMeta = () =>
    resource().kubernetes ?? (platformData()?.kubernetes as KubernetesPlatformData | undefined);
  const vmwareData = () =>
    resource().vmware ?? (platformData()?.vmware as ResourceVMwareMeta | undefined);
  const kubernetesCapabilityBadges = createMemo(() =>
    buildKubernetesCapabilityBadges(kubernetesMeta()?.metricCapabilities),
  );

  const proxmoxNode = createMemo(() => toNodeFromProxmox(resource()));
  const proxmoxNetworkInterfaces = () =>
    resource().proxmox?.networkInterfaces ??
    (platformData()?.proxmox as { networkInterfaces?: HostNetworkInterface[] } | undefined)
      ?.networkInterfaces ??
    [];
  const agentInfo = createMemo(() => toAgentFromResource(resource(), agentMeta()));
  const alertsActivation = useAlertsActivation();
  const activeAlerts = () => options.activeAlerts ?? {};
  const alertsEnabled = () =>
    typeof alertsActivation.detectionEnabled === 'function'
      ? alertsActivation.detectionEnabled()
      : true;
  const alertConfig = () =>
    typeof alertsActivation.config === 'function' ? alertsActivation.config() : null;
  // A silent or failing agent's sensors, custom metrics, disks, and RAID arrays
  // are its last report, even on a row another source keeps online.
  const agentReadingsLastKnownReason = () => getAgentReadingsLastKnownReason(resource());
  const temperatureRows = createMemo(() => {
    const current = resource();
    const agent = agentInfo();
    const allAlerts = alertsEnabled() ? Object.values(activeAlerts()) : [];
    const hostAlerts = alertsEnabled()
      ? getAlertsForUnifiedResource(current, activeAlerts(), true)
      : [];
    const overrideIds = hostOverrideIdCandidates(current);
    const hostTempScope = proxmoxNode()
      ? 'node'
      : isTrueNASSystemResource(current)
        ? 'truenas'
        : null;
    const hostTempThresholds =
      hostTempScope && typeof alertsActivation.getMetricThresholds === 'function'
        ? alertsActivation.getMetricThresholds(hostTempScope, 'temperature', overrideIds)
        : null;
    const hostTempAlertSeverity = getHostOpenTemperatureAlertSeverity(
      current,
      hostAlerts,
      'temperature',
    );
    return buildTemperatureRows(agent?.sensors, {
      lastKnownReason: agentReadingsLastKnownReason(),
      resolveTemperatureTone: (celsius) =>
        getTemperatureAlertTone(celsius, hostTempThresholds, hostTempAlertSeverity),
      resolveDiskTemperatureTone: (disk) => {
        const thresholds =
          typeof alertsActivation.getDiskTemperatureThresholds === 'function'
            ? alertsActivation.getDiskTemperatureThresholds(disk.type, overrideIds)
            : null;
        const diskKeys = new Set(getAgentDiskTempAlertKeys(agent?.id ?? '', disk.device));
        const diskAlerts = allAlerts.filter((alert) => diskKeys.has(alert.resourceId));
        return getTemperatureAlertTone(
          disk.temperature,
          thresholds,
          getPhysicalDiskOpenTemperatureAlertSeverity(diskAlerts),
        );
      },
    });
  });
  const nativeSensorGroups = createMemo(() => {
    const agent = agentInfo();
    const allAlerts = alertsEnabled() ? Object.values(activeAlerts()) : [];
    return buildNativeSensorChipGroups(agent?.sensors, {
      lastKnownReason: agentReadingsLastKnownReason(),
      resolveNativeSensorTone: (sensorId, celsius) =>
        getAgentSensorTemperatureTone(alertConfig(), agent?.id, allAlerts, sensorId, celsius),
    });
  });
  // Sensor history is stored under the reporting agent, so only a drawer that
  // charts that agent can name its sensors and offer them for history.
  const sensorAgentId = createMemo(() => {
    const target = getResourceMetricsHistoryTarget(resource());
    return target?.resourceType === 'agent' && hasTemperatureSensors(nativeSensorGroups())
      ? target.resourceId
      : '';
  });
  const sensorPreferences = createHostSensorPreferences(sensorAgentId);
  const namedSensorGroups = createMemo(() =>
    withSensorNames(nativeSensorGroups(), sensorPreferences()),
  );
  const nativeSensorRowCount = () =>
    nativeSensorGroups().reduce((total, group) => total + group.rows.length, 0);
  const customSensorRows = createMemo(() =>
    buildCustomSensorRows(agentInfo()?.sensors, {
      lastKnownReason: agentReadingsLastKnownReason(),
    }),
  );

  const dockerHostData = () => platformData()?.docker as DockerPlatformData | undefined;
  const dockerHostSourceId = () => (dockerHostData()?.hostSourceId || '').trim() || null;
  const dockerUpdatesAvailable = () => dockerHostData()?.updatesAvailableCount ?? 0;
  const dockerContainerCount = () => dockerHostData()?.containerCount ?? 0;
  const dockerUpdatesCheckedRelative = createMemo(() => {
    const raw = dockerHostData()?.updatesLastCheckedAt;
    if (!raw) return '';
    const parsed = Date.parse(raw);
    if (!Number.isFinite(parsed)) return '';
    return formatRelativeTime(parsed, { now: now() });
  });
  const dockerHostCommand = () => dockerHostData()?.command;
  const dockerHostCommandActive = () =>
    ['queued', 'dispatched', 'acknowledged', 'in_progress'].includes(
      (dockerHostCommand()?.status || '').trim().toLowerCase(),
    );
  const dockerUpdateActionsDisabled = () => shouldHideDockerUpdateActions();
  const dockerUpdateActionsLoading = () => !areSystemSettingsLoaded();

  const resourceDependencies = () => resourceIntelligence()?.dependencies ?? [];
  const resourceDependents = () => resourceIntelligence()?.dependents ?? [];
  const resourceCorrelations = () => resourceIntelligence()?.correlations ?? [];
  const resourceRelationships = () =>
    options.resourceRelationships?.() ?? resource().relationships ?? [];
  const hasMeaningfulResourceIntelligence = createMemo(() => {
    const intel = resourceIntelligence();
    if (!intel) return false;

    return (
      (intel.health.score ?? 100) < 100 ||
      intel.health.trend !== 'stable' ||
      (intel.health.prediction?.trim() ?? '') !== '' ||
      (intel.health.factors?.length ?? 0) > 0 ||
      (intel.note_count ?? 0) > 0 ||
      (intel.recent_changes?.length ?? 0) > 0
    );
  });
  const hasCorrelationContext = createMemo(
    () =>
      resourceRelationships().length > 0 ||
      resourceDependencies().length > 0 ||
      resourceDependents().length > 0 ||
      resourceCorrelations().length > 0,
  );
  const hasInvestigationContext = createMemo(
    () => hasMeaningfulResourceIntelligence() || hasGovernanceData(),
  );
  const investigationContextSummary = createMemo(() => {
    const intel = resourceIntelligence();
    const summary: string[] = [];

    if (intel && hasMeaningfulResourceIntelligence()) {
      summary.push(formatResourceAnalysisSummary(intel.health.grade, intel.health.score));
    }
    const policy = resource().policy;
    if (policy?.routing.scope && !hasDefaultResourcePolicyPosture(policy)) {
      summary.push(`Routing ${getResourceRoutingScopeLabel(policy.routing.scope)}`);
    }

    return summary.join(' · ');
  });

  const pbsData = () => platformData()?.pbs;
  const pmgData = () => platformData()?.pmg;
  const pbsJobTotal = () => getPbsJobTotal(pbsData());
  const pmgQueueBacklog = () => getPmgQueueBacklog(pmgData());
  const pmgUpdatedRelative = createMemo(() => {
    const raw = pmgData()?.lastUpdated;
    if (!raw) return '';
    const parsed = Date.parse(raw);
    if (!Number.isFinite(parsed)) return '';
    return formatRelativeTime(parsed, { now: now() });
  });
  const pbsVisibleJobBreakdown = createMemo(() => buildPbsVisibleJobBreakdown(pbsData()));
  const pbsActiveTasks = createMemo(() => buildPbsActiveTasks(pbsData()));
  const pbsActiveTaskCount = () => pbsActiveTasks().length;
  const pmgVisibleQueueBreakdown = createMemo(() => buildPmgVisibleQueueBreakdown(pmgData()));
  const pmgVisibleMailBreakdown = createMemo(() => buildPmgVisibleMailBreakdown(pmgData()));

  const mergedSources = () => platformData()?.sources ?? [];
  const sourceStatus = createMemo<NonNullable<PlatformData['sourceStatus']>>(() => ({
    ...platformData()?.sourceStatus,
    ...resource().sourceStatus,
  }));
  const sourceSummary = createMemo(() => buildSourceSummary(mergedSources(), sourceStatus()));

  const identityView = createMemo(() => buildResourceIdentityView(resource()));
  const identityAliasValues = () => identityView().identityAliasValues;
  const identityIpValues = () => identityView().identityIpValues;
  const primaryIdentityRows = () => identityView().primaryIdentityRows;
  const identityCardHasRichData = () => identityView().identityCardHasRichData;
  const aliasPreviewValues = () => identityView().aliasPreviewValues;
  const hasAliasOverflow = () => identityView().hasAliasOverflow;
  const hasMergedSources = () => mergedSources().length > 1;
  const discoveryConfig = createMemo(() => toDiscoveryConfig(resource()));
  const guestReadPrecaution = createMemo(() => getResourceGuestReadPrecaution(resource()));

  const hostDetailCards = createMemo(() =>
    buildHostDetailCards({
      hasProxmoxNode: Boolean(proxmoxNode()),
      hasAgentDetails: Boolean(agentInfo()),
      networkInterfaceCount: Math.max(
        agentInfo()?.networkInterfaces?.length ?? 0,
        proxmoxNetworkInterfaces().length,
      ),
      diskCount: agentInfo()?.disks?.length ?? 0,
      raidCount: agentMeta()?.raid?.length ?? 0,
      temperatureRowCount:
        temperatureRows().length + nativeSensorRowCount() + customSensorRows().length,
    }),
  );
  const hasHostDetails = () => hostDetailCards().length > 0;
  const hostDetailSummary = () => buildHostDetailSummary(hostDetailCards());
  const hasServiceDetails = () =>
    resource().type === 'docker-host' || Boolean(pbsData()) || Boolean(pmgData());
  const serviceDetailsSummary = () =>
    getServiceDetailsSummary({
      resourceType: resource().type,
      docker: dockerHostData(),
      pbs: pbsData(),
      pmg: pmgData(),
    });
  const hasLiveVmwareStaleAge = createMemo(
    () => Boolean(vmwareData()) && getVmwareStaleNotice(resource())?.lastReadingMs !== undefined,
  );
  const vmwareDetailSections = createMemo(() =>
    buildVMwareDetailSections(
      resource().type,
      vmwareData(),
      resource(),
      hasLiveVmwareStaleAge() ? now() : undefined,
    ),
  );
  const hasLiveTrueNASStaleAge = createMemo(
    () => typeof getTrueNASStaleNotice(resource())?.lastReadingMs === 'number',
  );
  const trueNASDetailSections = createMemo(() => {
    const current = resource();
    const openTempAlertSeverity =
      current.type === 'physical_disk' && alertsEnabled()
        ? getPhysicalDiskOpenTemperatureAlertSeverity(
            getAlertsForUnifiedResource(current, activeAlerts(), true),
          )
        : null;
    return buildTrueNASDetailSections(
      current,
      alertsActivation.getTrueNASDiskTemperatureThresholds,
      hasLiveTrueNASStaleAge() ? now() : undefined,
      openTempAlertSeverity,
    );
  });
  const kubernetesDetailSections = createMemo(() => buildKubernetesDetailSections(resource()));
  const metricsHistoryTarget = createMemo(() => getResourceMetricsHistoryTarget(resource()));
  const metricsHistoryCurrentMetrics = createMemo(() => ({
    ...getResourceMetricsHistoryCurrentMetrics(resource(), parentHost()),
    ...(agentReadingsLastKnownReason()
      ? {}
      : getSensorCurrentMetrics(agentInfo()?.sensors, sensorPreferences())),
  }));
  const hasLiveDeferredMetricsStaleAge = createMemo(() =>
    hasLiveResourceMetricsHistoryStaleAge(resource(), parentHost()),
  );
  const metricsHistoryDeferredMetrics = createMemo(() =>
    getResourceMetricsHistoryDeferredMetrics(
      resource(),
      hasLiveDeferredMetricsStaleAge() ? now() : undefined,
      parentHost(),
    ),
  );
  const metricsHistoryGroups = createMemo(() =>
    withSensorHistorySeries(
      getResourceMetricsHistoryGroups(resource()),
      nativeSensorGroups(),
      sensorPreferences(),
    ),
  );
  const hasMetricsHistory = () => resourceSupportsMetricsHistory(resource());
  const relatedLinks = createMemo(() => buildRelatedLinks(resource(), displayName()));
  const accessSummary = () =>
    buildAccessSummary({
      hasWebInterface: Boolean(discoveryConfig()),
      links: relatedLinks(),
    });
  const hasAccessContext = () => Boolean(discoveryConfig()) || relatedLinks().length > 0;
  const hasRuntimeOperationalContext = () =>
    buildHasRuntimeOperationalContext(kubernetesCapabilityBadges());

  const sourceSections = createMemo(() => buildSourceSections(platformData()));
  const identityMatchInfo = createMemo(() => buildIdentityMatchInfo(platformData()));
  const debugBundle = createMemo(() =>
    buildResourceDebugBundle({
      resource: resource(),
      platformData: platformData(),
      sourceStatus: sourceStatus(),
      identityMatchInfo: identityMatchInfo(),
    }),
  );
  const debugJson = createMemo(() => JSON.stringify(debugBundle(), null, 2));

  const tabs = createMemo(() => {
    const base = [
      // A resource with stored history charts it on Overview; there is no
      // separate History tab repeating those charts at another range.
      { id: 'overview' as DrawerTab, label: 'Overview' },
      ...(PATROL_TAB_TYPES.has(resource().type) && showsPatrolFor(resource().id)
        ? [{ id: 'patrol' as DrawerTab, label: 'Patrol' }]
        : []),
      { id: 'manage' as DrawerTab, label: 'Manage' },
      ...(resource().type === 'pmg' ? [{ id: 'mail' as DrawerTab, label: 'Mail' }] : []),
      // Deployments and Swarm services have their own platform tabs
      // (Kubernetes > Workloads, Docker > Swarm), so the drawer does not
      // repeat them; namespaces scope those tabs from here.
      ...(resource().type === 'k8s-cluster'
        ? [{ id: 'namespaces' as DrawerTab, label: 'Namespaces' }]
        : []),
    ];
    if (debugEnabled()) {
      base.push({ id: 'debug' as DrawerTab, label: 'Debug' });
    }
    return base;
  });

  return {
    displayName,
    kubernetesClusterName,
    resolveResourceLabel,
    statusIndicator,
    dockerContainerStaleNotice,
    healthIssue,
    lastSeen,
    lastSeenAbsolute,
    platformBadge,
    sourceBadge,
    typeBadge,
    platformData,
    unifiedSourceBadges,
    hasUnifiedSources,
    headerBadges,
    policyBadges,
    policyRedactions,
    governanceSummary,
    hasGovernanceData,
    agentMeta,
    kubernetesMeta,
    vmwareData,
    kubernetesCapabilityBadges,
    proxmoxNode,
    proxmoxNetworkInterfaces,
    agentInfo,
    agentReadingsLastKnownReason,
    temperatureRows,
    nativeSensorGroups,
    namedSensorGroups,
    sensorAgentId,
    customSensorRows,
    dockerHostData,
    dockerHostSourceId,
    dockerUpdatesAvailable,
    dockerContainerCount,
    dockerUpdatesCheckedRelative,
    dockerHostCommand,
    dockerHostCommandActive,
    dockerUpdateActionsDisabled,
    dockerUpdateActionsLoading,
    resourceDependencies,
    resourceDependents,
    resourceCorrelations,
    resourceRelationships,
    hasCorrelationContext,
    hasMeaningfulResourceIntelligence,
    hasInvestigationContext,
    investigationContextSummary,
    pbsData,
    pmgData,
    pbsJobTotal,
    pbsActiveTasks,
    pbsActiveTaskCount,
    pmgQueueBacklog,
    pmgUpdatedRelative,
    pbsVisibleJobBreakdown,
    pmgVisibleQueueBreakdown,
    pmgVisibleMailBreakdown,
    mergedSources,
    sourceStatus,
    sourceSummary,
    identityIpValues,
    identityAliasValues,
    primaryIdentityRows,
    identityCardHasRichData,
    aliasPreviewValues,
    hasAliasOverflow,
    hasMergedSources,
    discoveryConfig,
    accessSummary,
    hasAccessContext,
    hasHostDetails,
    hostDetailSummary,
    hasServiceDetails,
    serviceDetailsSummary,
    metricsHistoryTarget,
    metricsHistoryCurrentMetrics,
    metricsHistoryDeferredMetrics,
    metricsHistoryGroups,
    hasMetricsHistory,
    guestReadPrecaution,
    vmwareDetailSections,
    trueNASDetailSections,
    kubernetesDetailSections,
    relatedLinks,
    hasRuntimeOperationalContext,
    sourceSections,
    identityMatchInfo,
    debugJson,
    tabs,
  };
};
