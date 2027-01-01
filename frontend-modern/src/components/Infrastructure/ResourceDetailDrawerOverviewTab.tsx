import { For, Index, Show, Suspense, createMemo, lazy } from 'solid-js';
import type { Component } from 'solid-js';
import ExternalLinkIcon from 'lucide-solid/icons/external-link';
import type {
  Resource,
  ResourceChangeKind,
  ResourceChangeSourceAdapter,
  ResourceChangeSourceType,
} from '@/types/resource';
import { useWebSocket } from '@/contexts/appRuntime';
import { hostOverrideIdCandidates } from '@/features/alerts/alertOverridesModel';
import { alertTypeDisplayLabel } from '@/features/alerts/helpers';
import { getAlertAttentionCopy } from '@/features/alerts/metricAlertPresentation';
import { useAlertsActivation } from '@/stores/alertsActivation';
import type { Disk } from '@/types/api';
import {
  resolveHostFilesystemDiskThresholds,
  resolveProxmoxFilesystemDiskThresholds,
} from '@/utils/resourceThresholds';
import { getAlertsForUnifiedResource, getOwnAlertsForUnifiedResource } from '@/utils/alerts';
import { LazyGuestDrawerHistory } from '@/components/Workloads/LazyGuestDrawerHistory';
import { InlineNotice } from '@/components/shared/InlineNotice';
import {
  getAgentFirstReportStatusIndicator,
  getExplicitAgentIdFromResource,
  isPulseAgentPlatformResource,
  isTrueNASSystemResource,
} from '@/utils/agentResources';
import {
  getAlertStatedRowLabels,
  getDrawerChartAlerts,
  isDrawerAvailabilityHealthy,
} from '@/components/Workloads/drawerOverviewModel';
import { DrawerExceptionList } from '@/components/Workloads/DrawerExceptionList';
import { formatUptime, formatRelativeTime } from '@/utils/format';
import { useRelativeTimeNow } from '@/utils/relativeTimeClock';
import { SystemInfoCard } from '@/components/shared/cards/SystemInfoCard';
import { HardwareCard } from '@/components/shared/cards/HardwareCard';
import { RootDiskCard } from '@/components/shared/cards/RootDiskCard';
import { NetworkInterfacesCard } from '@/components/shared/cards/NetworkInterfacesCard';
import { DisksCard } from '@/components/shared/cards/DisksCard';
import { TemperaturesCard } from '@/components/shared/cards/TemperaturesCard';
import { RaidCard } from '@/components/shared/cards/RaidCard';
import { FormSelect } from '@/components/shared/FormSelect';
import { InfoCardFrame, InfoCardKeyValueRow } from '@/components/shared/InfoCardFrame';
import { WebInterfaceUrlField } from '@/components/shared/WebInterfaceUrlField';
import {
  WEB_INTERFACE_LINK_COLOR_CLASS,
  WebInterfaceLink,
} from '@/components/shared/WebInterfaceLink';
import { getAllFilterOptionLabel } from '@/components/shared/filterOptionPresentation';
import { getServiceHealthPresentation } from '@/utils/serviceHealthPresentation';
import { ResourceCorrelationSummary } from './ResourceCorrelationSummary';
import { ResourceFacetSummary } from './ResourceFacetSummary';
import { getResourceDrawerFacts, useResourceSummarySections } from './ResourceDetailSummary';
import { ResourceInvestigationContextTables } from './ResourceInvestigationContextTables';
import { DetailSectionTable } from '@/components/shared/DetailSectionTable';
import {
  TechnicalDetailsDisclosure,
  TechnicalDetailsSection,
} from '@/components/shared/TechnicalDetailsDisclosure';
import {
  DrawerAttentionSection,
  type DrawerAttentionItem,
} from '@/components/shared/DrawerAttentionSection';
import {
  RESOURCE_CHANGE_KIND_ORDER,
  RESOURCE_CHANGE_SOURCE_ADAPTER_ORDER,
  RESOURCE_CHANGE_SOURCE_TYPE_ORDER,
  getResourceChangeKindPresentation,
  getResourceChangePresentation,
  getResourceChangeSourceAdapterPresentation,
  getResourceChangeSourceTypePresentation,
} from '@/utils/resourceChangePresentation';
import { formatConfidenceLabel } from '@/utils/confidencePresentation';
import { formatIdentifierLabel } from '@/utils/textPresentation';
import { shouldShowResourcePlatformId } from '@/utils/resourceIdentity';
import { MachineNameField, type MachineNaming } from './MachineNameField';
import { formatInteger } from './resourceDetailMappers';
import {
  buildPbsJobHealthEvidenceModel,
  isPmgQueueUnreported,
} from './resourceDetailDrawerServiceModel';
import { buildResourceDrawerOverviewInventory } from './resourceDetailDrawerOverviewModel';
import { AvailabilityProbeStatusCards } from './AvailabilityProbeStatusCard';
import { ResourceDetailDrawerSupportDisclosure as SupportDisclosure } from './ResourceDetailDrawerSupportDisclosure';
import { CONTAINER_CPU_CAPACITY_DESCRIPTION } from '@/features/docker/dockerCpuPresentation';
import type { HistoryWindowControl } from '@/components/Workloads/GuestDrawerHistoryRangeSelect';
import type { UseResourceDetailDrawerStateResult } from './useResourceDetailDrawerState';
import type { ResourceDetailDrawerPresentation } from './resourceDetailDrawerPresentation';

// Keep the physical-disk SMART drawer out of the initial drawer bundle until
// an agent-backed machine or host with physical disk telemetry is opened.
const LazyResourcePhysicalDisks = lazy(() =>
  import('@/components/Workloads/GuestPhysicalDisks').then(({ GuestPhysicalDisks }) => ({
    default: GuestPhysicalDisks,
  })),
);
const LazyAvailabilityDrawerHistory = lazy(() => import('./AvailabilityDrawerHistory'));

interface ResourceDetailDrawerOverviewTabProps {
  resource: Resource;
  parentHost?: Resource;
  drawer: UseResourceDetailDrawerStateResult;
  historyWindow?: HistoryWindowControl;
  presentation?: ResourceDetailDrawerPresentation;
}

const hasMetadataEntries = (value?: Record<string, unknown> | null): boolean =>
  Boolean(value && Object.keys(value).length > 0);

const machineHostDetailsTitle = (resource: Resource): string =>
  isPulseAgentPlatformResource(resource) ? 'Machine' : 'Host';

const machineHostDetailsNoun = (resource: Resource): string =>
  isPulseAgentPlatformResource(resource) ? 'machine' : 'host';

const HostDetailsDisclosure: Component<{
  resource: Resource;
  drawer: UseResourceDetailDrawerStateResult;
  class?: string;
  contentClass?: string;
}> = (props) => {
  const alertsActivation = useAlertsActivation();
  const noun = () => machineHostDetailsNoun(props.resource);
  const diskThresholds = (disk: Disk) => {
    const ids = hostOverrideIdCandidates(props.resource);
    if (typeof alertsActivation.config !== 'function') {
      return alertsActivation.getMetricThresholds(
        props.drawer.proxmoxNode() ? 'node' : 'agent',
        'disk',
        ids,
      );
    }
    return props.drawer.proxmoxNode()
      ? resolveProxmoxFilesystemDiskThresholds(alertsActivation.config(), props.resource, ids, disk)
      : resolveHostFilesystemDiskThresholds(alertsActivation.config(), ids, disk);
  };
  const rootDiskThresholds = createMemo(() => {
    const disks = props.resource.agent?.disks?.filter((d) => (d.total ?? 0) > 0);
    const summary = disks?.find((d) => d.mountpoint?.trim() === '/') ?? disks?.[0];
    return diskThresholds(summary ?? { mountpoint: '/' });
  });

  return (
    <SupportDisclosure
      title={machineHostDetailsTitle(props.resource)}
      summary={props.drawer.hostDetailSummary()}
      expanded={props.drawer.showHostDetails()}
      onToggle={() => props.drawer.setShowHostDetails((value) => !value)}
      showLabel={isPulseAgentPlatformResource(props.resource) ? 'Show details' : `Show ${noun()}`}
      hideLabel={isPulseAgentPlatformResource(props.resource) ? 'Hide details' : `Hide ${noun()}`}
      class={props.class}
      contentClass={
        props.contentClass ??
        'mt-3 flex flex-wrap gap-3 *:flex-1 *:basis-[calc(50%-0.375rem)] *:min-w-[220px] *:max-w-full *:overflow-hidden'
      }
      dataTestId="resource-host-details-section"
    >
      <Show when={props.drawer.proxmoxNode()}>
        {(node) => (
          <>
            <SystemInfoCard variant="node" node={node()} />
            <HardwareCard variant="node" node={node()} />
            <RootDiskCard node={node()} thresholds={rootDiskThresholds()} />
            <Show when={!props.drawer.agentInfo()?.networkInterfaces?.length}>
              <NetworkInterfacesCard interfaces={props.drawer.proxmoxNetworkInterfaces()} />
            </Show>
          </>
        )}
      </Show>
      <Show when={props.drawer.agentInfo()}>
        {(agent) => (
          <>
            <SystemInfoCard variant="agent" agent={agent()} />
            <HardwareCard variant="agent" agent={agent()} />
            <NetworkInterfacesCard interfaces={agent().networkInterfaces} />
            <DisksCard
              disks={agent().disks}
              thresholds={diskThresholds}
              lastKnownReason={props.drawer.agentReadingsLastKnownReason()}
            />
            <RaidCard
              arrays={props.drawer.agentMeta()?.raid}
              lastKnownReason={props.drawer.agentReadingsLastKnownReason()}
            />
            <TemperaturesCard
              rows={props.drawer.temperatureRows()}
              nativeGroups={props.drawer.nativeSensorGroups()}
              title="Thermals"
            />
            <TemperaturesCard rows={props.drawer.customSensorRows()} title="Custom Metrics" />
          </>
        )}
      </Show>
    </SupportDisclosure>
  );
};

const pbsEvidenceBadgeClass = (tone: string): string => {
  switch (tone) {
    case 'danger':
      return 'border-rose-200 bg-rose-50 text-rose-700 dark:border-rose-700 dark:bg-rose-950/40 dark:text-rose-300';
    case 'warning':
      return 'border-amber-200 bg-amber-50 text-amber-700 dark:border-amber-700 dark:bg-amber-950/40 dark:text-amber-300';
    case 'success':
      return 'border-emerald-200 bg-emerald-50 text-emerald-700 dark:border-emerald-700 dark:bg-emerald-950/40 dark:text-emerald-300';
    case 'info':
      return 'border-sky-200 bg-sky-50 text-sky-700 dark:border-sky-700 dark:bg-sky-950/40 dark:text-sky-300';
    default:
      return 'border-border bg-surface-hover text-muted';
  }
};

const timelineKindOptions: Array<{ label: string; value: ResourceChangeKind | '' }> = [
  { label: getAllFilterOptionLabel('kinds'), value: '' },
  ...RESOURCE_CHANGE_KIND_ORDER.map((kind) => ({
    label: getResourceChangeKindPresentation(kind).label,
    value: kind,
  })),
];

const timelineSourceTypeOptions: Array<{ label: string; value: ResourceChangeSourceType | '' }> = [
  { label: getAllFilterOptionLabel('sources'), value: '' },
  ...RESOURCE_CHANGE_SOURCE_TYPE_ORDER.map((sourceType) => ({
    label: getResourceChangeSourceTypePresentation(sourceType).label,
    value: sourceType,
  })),
];

const timelineSourceAdapterOptions: Array<{
  label: string;
  value: ResourceChangeSourceAdapter | '';
}> = [
  { label: getAllFilterOptionLabel('adapters'), value: '' },
  ...RESOURCE_CHANGE_SOURCE_ADAPTER_ORDER.map((sourceAdapter) => ({
    label: getResourceChangeSourceAdapterPresentation(sourceAdapter).label,
    value: sourceAdapter,
  })),
];

export const ResourceAccessDisclosure: Component<{
  resource: Resource;
  drawer: UseResourceDetailDrawerStateResult;
  machineNaming?: MachineNaming;
  class?: string;
}> = (props) => {
  const customUrl = () => (props.resource.customUrl ?? '').trim();

  return (
    <SupportDisclosure
      title="Access"
      summary={[props.machineNaming && 'Name', props.drawer.accessSummary()]
        .filter(Boolean)
        .join(' · ')}
      expanded={props.drawer.showAccessContext()}
      onToggle={() => props.drawer.setShowAccessContext((value) => !value)}
      showLabel="Show access"
      hideLabel="Hide access"
      class={props.class}
      contentClass="mt-3 space-y-3"
      dataTestId="resource-access-section"
      headerExtra={
        <Show when={customUrl()}>
          {(href) => (
            <WebInterfaceLink
              url={href()}
              ariaLabel={`Open web interface for ${props.resource.name}`}
              invalidAriaLabel={`Web interface URL for ${props.resource.name} is invalid`}
              class={`inline-flex min-w-0 max-w-[260px] items-center gap-1 text-[11px] font-medium ${WEB_INTERFACE_LINK_COLOR_CLASS}`}
              title={`Open ${href()}`}
            >
              <span class="truncate" data-testid="resource-access-open-url">
                {href()}
              </span>
              <ExternalLinkIcon class="h-3 w-3 shrink-0" aria-hidden="true" />
            </WebInterfaceLink>
          )}
        </Show>
      }
    >
      <Show when={props.drawer.relatedLinks().length > 0}>
        <div class="space-y-1">
          <div class="text-[10px] font-medium uppercase tracking-wide text-base-content">Links</div>
          <div class="flex flex-wrap gap-2">
            <For each={props.drawer.relatedLinks()}>
              {(link) => (
                <a
                  href={link.href}
                  aria-label={link.ariaLabel}
                  class="inline-flex items-center rounded-sm border border-blue-200 bg-blue-50 px-2.5 py-1 text-[11px] font-medium text-blue-700 transition-colors hover:bg-blue-100 dark:border-blue-700 dark:bg-blue-900/25 dark:text-blue-200 dark:hover:bg-blue-900/25"
                >
                  {link.compactLabel}
                </a>
              )}
            </For>
          </div>
        </div>
      </Show>

      <Show when={props.machineNaming}>{(naming) => <MachineNameField naming={naming()} />}</Show>

      <Show when={props.drawer.discoveryConfig()}>
        {(config) => (
          <div class="space-y-3">
            <WebInterfaceUrlField
              metadataKind={config().metadataKind}
              metadataId={config().metadataId}
              targetLabel={config().targetLabel}
              title="Web interface"
              customUrl={props.resource.customUrl}
              embedded
            />
          </div>
        )}
      </Show>
    </SupportDisclosure>
  );
};

export const ResourceDetailDrawerOverviewTab: Component<ResourceDetailDrawerOverviewTabProps> = (
  props,
) => {
  const now = useRelativeTimeNow();
  const resource = () => props.resource;
  const { drawer } = props;
  const showPlatformId = () => shouldShowResourcePlatformId(resource());
  const pbsJobHealthEvidence = () => buildPbsJobHealthEvidenceModel(drawer.pbsData());
  const compactTableRow = () => props.presentation === 'table-row';
  const shouldRenderChangeHistorySection = () =>
    !compactTableRow() ||
    drawer.hasTimelineFilters() ||
    drawer.sortedResourceTimeline().length > 0 ||
    drawer.resourceTimelineCount() > 0 ||
    Boolean(drawer.facetBundleError());
  const webSocket = useWebSocket();
  const { activeAlerts } = webSocket;
  // An image's consumers and update verdict come from the containers that use
  // it, as on the images table. Only an image drawer reads the estate.
  const relatedResources = () =>
    resource().type === 'docker-image' ? (webSocket.state?.resources ?? []) : undefined;
  const alertsActivation = useAlertsActivation();
  const resourceAlerts = () =>
    getAlertsForUnifiedResource(resource(), activeAlerts, alertsActivation.detectionEnabled());
  // The charts describe this resource itself, so a nested resource's alert
  // (a machine's disk, a host's container) draws no trigger on them.
  const chartAlerts = () =>
    getDrawerChartAlerts(
      getOwnAlertsForUnifiedResource(resource(), activeAlerts, alertsActivation.detectionEnabled()),
      drawer.metricsHistoryGroups().flatMap((group) => group.series.map((series) => series.metric)),
    );
  const attentionItems = () => {
    const alerts = resourceAlerts();
    // The shared copy explains a latched or recovering alert, whose message
    // keeps its breach-time value while the chart below shows the current one.
    const items: DrawerAttentionItem[] = alerts.map((alert) => ({
      id: alert.id,
      ...getAlertAttentionCopy(alert, now),
      subject: alert.resourceName?.trim() || resource().displayName || resource().name,
      metric: alertTypeDisplayLabel(alert.type),
      severity: alert.level,
      acknowledged: alert.acknowledged,
    }));
    const healthIssue = drawer.healthIssue();
    if (healthIssue) {
      // Skip only the reasons an open alert already states. One matching alert
      // must not hide the other reasons (a pool's own degraded state beside a
      // copied disk alert). An incident alert may join the reason and its
      // impact as sentences ("... above threshold. Affects 2 dependent
      // resources: ..."), so a reason that is a whole sentence of an alert is
      // already stated.
      const messageKey = (message: string) =>
        message
          .trim()
          .toLowerCase()
          .replace(/[.\s]+$/, '');
      const alertSentences = alerts.map((alert) => `. ${messageKey(alert.message)}. `);
      const isStated = (message: string) => {
        const sentence = `. ${messageKey(message)}. `;
        return alertSentences.some((stated) => stated.includes(sentence));
      };
      const severity = /critical|failed|faulted|error/i.test(resource().status)
        ? 'critical'
        : 'warning';
      const incidentSeverity = (message: string) =>
        resource().incidents?.find(
          (incident) =>
            messageKey(incident.summary) === messageKey(message) &&
            /^(critical|warning)$/.test(incident.severity),
        )?.severity;
      items.unshift(
        ...[healthIssue.primary, ...healthIssue.details]
          .filter((message) => !isStated(message))
          .map((message, index) => ({
            id: `resource-health-issue-${index}`,
            message,
            severity: incidentSeverity(message) ?? severity,
          })),
      );
    }
    return items;
  };

  // Inventory follows the Proxmox drawers: anything wrong is lifted in front,
  // the object's own content (a pod's containers, a pool's or disk's health)
  // stays in view, one facts line adds what the row does not say, and the
  // rest waits under a closed Details section rather than as a grid of
  // equal-weight cards. Platform sections (TrueNAS, Kubernetes, vSphere) join
  // the same split, so a pool's ZFS errors or a cordoned node reach the front.
  const summarySections = useResourceSummarySections({
    get resource() {
      return resource();
    },
    get parentHost() {
      return props.parentHost;
    },
    drawer,
    get showPlatformId() {
      return showPlatformId();
    },
    get relatedResources() {
      return relatedResources();
    },
    content: 'all',
    showsIdentityFacts: true,
  });
  const platformSections = () => [
    ...drawer.trueNASDetailSections(),
    ...drawer.kubernetesDetailSections(),
    ...drawer.vmwareDetailSections(),
  ];
  // One split per change, shared by the lifted rows, cards and Details.
  const inventory = createMemo(() =>
    buildResourceDrawerOverviewInventory({
      summarySections: summarySections(),
      platformSections: platformSections(),
      statedRowLabels: getAlertStatedRowLabels(
        getOwnAlertsForUnifiedResource(
          resource(),
          activeAlerts,
          alertsActivation.detectionEnabled(),
        ),
      ),
      statedMessages: attentionItems().map((item) => item.message),
    }),
  );
  const exceptionRows = () => inventory().lifted;
  const contentCards = () => inventory().cards;
  const detailSections = () => inventory().details;
  const detailsSubtitle = () =>
    detailSections()
      .map((section) => section.label.toLowerCase())
      .join(', ');
  const hasPlatformDetails = () =>
    drawer.hasServiceDetails() || drawer.hasHostDetails() || drawer.hasInvestigationContext();
  const showAgentPhysicalDisks = () =>
    Boolean(drawer.agentInfo()) &&
    resource().type !== 'physical_disk' &&
    resource().type !== 'storage' &&
    !isTrueNASSystemResource(resource()) &&
    (Boolean(drawer.agentInfo()?.sensors?.smart?.length) ||
      Boolean(drawer.agentMeta()?.raid?.length) ||
      Boolean(resource().agent?.unraid?.disks?.length));
  const availabilityChecks = () => [
    ...(resource().availability ? [resource().availability!] : []),
    ...(resource().availabilityChecks ?? []),
  ];
  // A failing or unknown check stays in front; a passing one is summarised in
  // the facts strip and kept under Details. An endpoint that is itself an
  // availability check keeps its cards in front: they are its whole reading.
  const isAvailabilityResource = () =>
    resource().type === 'network-endpoint' || resource().platformType === 'availability';
  const availabilityHistoryTargetId = () =>
    isAvailabilityResource() ? resource().availability?.targetId?.trim() || '' : '';
  const availabilityHealthy = () =>
    !isAvailabilityResource() &&
    availabilityChecks().length > 0 &&
    availabilityChecks().every((check) => isDrawerAvailabilityHealthy(check, now()));
  // Keep the text nodes in place while other readings refresh so a selected
  // address or image reference stays selected.
  const facts = createMemo(() =>
    [
      ...getResourceDrawerFacts(
        resource(),
        drawer.identityIpValues()[0],
        relatedResources(),
        drawer.metricsHistoryCurrentMetrics(),
      ),
      ...(availabilityHealthy() ? ['Availability checks passing'] : []),
    ].map((fact) => (typeof fact === 'string' ? { label: '', value: fact } : fact)),
  );

  return (
    <div class="space-y-2.5">
      <Show when={getAgentFirstReportStatusIndicator(resource())}>
        {(waiting) => (
          <InlineNotice tone="info" role="status">
            {waiting().label}
          </InlineNotice>
        )}
      </Show>
      <Show when={drawer.dockerContainerStaleNotice()}>
        {(stale) => (
          <div data-testid="docker-stale-readings-notice">
            <InlineNotice tone="warning" role="status">
              <span aria-live="off">
                <span class="font-medium">{stale().label}.</span> {stale().detail}
              </span>
            </InlineNotice>
          </div>
        )}
      </Show>
      <DrawerAttentionSection items={attentionItems()} drawerSubject={drawer.displayName()} />
      <DrawerExceptionList
        testId="resource-drawer-exceptions"
        rows={exceptionRows()}
        coveredMessages={attentionItems().map((item) => item.message)}
      />
      {/* Stored history leads the reading path: the charts answer "is this
          normal or getting worse?" before the inventory below. */}
      <Show when={drawer.metricsHistoryTarget()}>
        {(target) => (
          <div data-testid="resource-metrics-history">
            <Suspense>
              <LazyGuestDrawerHistory
                target={target()}
                range={drawer.metricsHistoryRange()}
                windowControl={props.historyWindow}
                enabled={drawer.activeTab() === 'overview'}
                currentMetrics={drawer.metricsHistoryCurrentMetrics()}
                liveReadingsAvailable={
                  !(resource().type === 'agent' && resource().status === 'offline') &&
                  !getAgentFirstReportStatusIndicator(resource())
                }
                deferredMetrics={drawer.metricsHistoryDeferredMetrics()}
                groups={drawer.metricsHistoryGroups()}
                alerts={chartAlerts()}
                diskIOFromAgent={resource().diskIO?.measuredBy === 'agent'}
              />
            </Suspense>
          </div>
        )}
      </Show>
      <Show when={resource().type === 'app-container' && resource().platformType === 'docker'}>
        <p class="text-xs leading-relaxed text-muted" data-testid="container-drawer-cpu-scale">
          {CONTAINER_CPU_CAPACITY_DESCRIPTION}
        </p>
      </Show>
      <Show when={!drawer.metricsHistoryTarget() && availabilityHistoryTargetId()}>
        {(targetId) => (
          <Suspense fallback={null}>
            <LazyAvailabilityDrawerHistory
              targetId={targetId()}
              protocol={resource().availability?.protocol}
              enabled={drawer.activeTab() === 'overview'}
            />
          </Suspense>
        )}
      </Show>
      <Show when={contentCards().length > 0}>
        <TechnicalDetailsSection dataTestId="resource-drawer-cards" sections={contentCards()} />
      </Show>
      <Show when={showAgentPhysicalDisks()}>
        <Suspense fallback={null}>
          <LazyResourcePhysicalDisks
            parentId={resource().id}
            ownerResource={resource()}
            reportingAgentId={getExplicitAgentIdFromResource(resource())}
            historyEnabled={drawer.activeTab() === 'overview'}
            subjectNoun={isPulseAgentPlatformResource(resource()) ? 'machine' : 'host'}
            testIdPrefix="resource-physical-disk"
          />
        </Suspense>
      </Show>
      <Show when={availabilityChecks().length > 0 && !availabilityHealthy()}>
        <div class="flex flex-wrap gap-3 *:min-w-[240px] *:flex-1">
          <AvailabilityProbeStatusCards
            availability={resource().availability}
            checks={resource().availabilityChecks}
          />
        </div>
      </Show>

      <Show when={facts().length > 0}>
        <div
          data-testid="resource-drawer-facts"
          class="flex flex-wrap items-center gap-x-4 gap-y-1 text-xs text-muted"
        >
          <Index each={facts()}>
            {(fact) => (
              <Show
                when={fact().label}
                fallback={<span class="wrap-break-word">{fact().value}</span>}
              >
                <span class="min-w-0 max-w-full wrap-anywhere select-text">
                  {fact().label} <span class="font-medium text-base-content">{fact().value}</span>
                </span>
              </Show>
            )}
          </Index>
        </div>
      </Show>

      <Show when={detailSections().length > 0 || availabilityHealthy() || hasPlatformDetails()}>
        <TechnicalDetailsDisclosure
          dataTestId="resource-technical-details"
          title="Details"
          keepMounted
          subtitle={[
            detailsSubtitle(),
            availabilityHealthy() ? 'availability checks' : '',
            hasPlatformDetails() ? 'platform' : '',
          ]
            .filter(Boolean)
            .join(', ')}
          class="border-t border-border pt-2"
          contentClass="mt-2 space-y-3"
        >
          <DetailSectionTable
            sections={detailSections()}
            dataTestId="resource-technical-summary-section"
          />
          <Show when={availabilityHealthy()}>
            <div class="flex flex-wrap gap-3 *:min-w-[240px] *:flex-1">
              <AvailabilityProbeStatusCards
                availability={resource().availability}
                checks={resource().availabilityChecks}
              />
            </div>
          </Show>
          {/* Platform sections (TrueNAS, Kubernetes, vSphere) are already in
              the table above. Service, host and investigation context are
              cards and panels rather than rows, so they keep their own
              blocks, still behind this one Details entrance. */}
          <Show when={hasPlatformDetails()}>
            <section data-testid="resource-platform-details" class="space-y-2">
              <h4 class="text-[11px] font-medium uppercase tracking-wide text-muted">
                Platform details
              </h4>
              <div
                data-testid="resource-support-sections"
                class="flex flex-wrap gap-3 *:flex-1 *:basis-[calc(50%-0.375rem)] *:min-w-[260px] *:max-w-full *:overflow-hidden"
              >
                <Show when={drawer.hasInvestigationContext()}>
                  <SupportDisclosure
                    title="Context"
                    summary={drawer.investigationContextSummary()}
                    expanded={drawer.showInvestigationContext()}
                    onToggle={() => drawer.setShowInvestigationContext((value) => !value)}
                    showLabel="Show context"
                    hideLabel="Hide context"
                    class="h-full"
                    contentClass="mt-3 space-y-3"
                    dataTestId="resource-investigation-context"
                  >
                    <ResourceInvestigationContextTables resource={resource()} drawer={drawer} />
                  </SupportDisclosure>
                </Show>

                <Show when={drawer.hasServiceDetails()}>
                  <SupportDisclosure
                    title="Service"
                    summary={drawer.serviceDetailsSummary()}
                    expanded={drawer.showServiceDetails()}
                    onToggle={() => drawer.setShowServiceDetails((value) => !value)}
                    showLabel="Show service"
                    hideLabel="Hide service"
                    class="h-full"
                    contentClass="mt-3 space-y-3"
                    dataTestId="resource-service-details-section"
                  >
                    <Show when={resource().type === 'docker-host'}>
                      <div class="rounded-sm border border-sky-200 bg-sky-50 p-3 dark:border-sky-700 dark:bg-sky-900/25">
                        <div class="mb-2 flex items-center justify-between gap-2">
                          <div class="text-[11px] font-medium uppercase tracking-wide text-sky-700 dark:text-sky-300">
                            Docker runtime
                          </div>
                          <Show when={drawer.dockerHostData()?.runtime}>
                            <span
                              class="max-w-[55%] truncate text-[10px] text-sky-700 dark:text-sky-300"
                              title={drawer.dockerHostData()?.runtime}
                            >
                              {drawer.dockerHostData()?.runtime}
                            </span>
                          </Show>
                        </div>

                        <div class="space-y-1.5 text-[11px]">
                          <InfoCardKeyValueRow
                            label="Containers"
                            value={formatInteger(drawer.dockerContainerCount())}
                          />
                          <InfoCardKeyValueRow
                            label="Updates"
                            value={formatInteger(drawer.dockerUpdatesAvailable())}
                            valueClass={
                              drawer.dockerUpdatesAvailable() > 0
                                ? 'text-sky-700 dark:text-sky-300'
                                : ''
                            }
                          />
                          <Show when={drawer.dockerUpdatesCheckedRelative()}>
                            <InfoCardKeyValueRow
                              label="Checked"
                              value={drawer.dockerUpdatesCheckedRelative()}
                            />
                          </Show>

                          <Show when={drawer.showDockerUpdateControls()}>
                            <div class="space-y-1.5 border-t border-sky-200 pt-2 dark:border-sky-700">
                              <Show
                                when={
                                  drawer.dockerHostCommand()?.type ||
                                  drawer.dockerHostCommand()?.status
                                }
                              >
                                <div class="rounded-sm border border-sky-200 bg-surface px-2 py-1.5 text-[10px] dark:border-sky-700">
                                  <InfoCardKeyValueRow
                                    label="Action"
                                    value={formatIdentifierLabel(drawer.dockerHostCommand()?.type, {
                                      fallback: 'command',
                                    })}
                                  />
                                  <InfoCardKeyValueRow
                                    class="mt-1"
                                    label="State"
                                    value={formatIdentifierLabel(
                                      drawer.dockerHostCommand()?.status,
                                      {
                                        fallback: 'unknown',
                                      },
                                    )}
                                    valueClass={
                                      drawer.dockerHostCommandActive()
                                        ? 'text-sky-700 dark:text-sky-300'
                                        : ''
                                    }
                                  />
                                  <Show when={drawer.dockerHostCommand()?.message}>
                                    <div
                                      class="mt-1 text-muted truncate"
                                      title={drawer.dockerHostCommand()?.message}
                                    >
                                      {drawer.dockerHostCommand()?.message}
                                    </div>
                                  </Show>
                                  <Show when={drawer.dockerHostCommand()?.failureReason}>
                                    <div
                                      class="mt-1 text-red-700 dark:text-red-300 truncate"
                                      title={drawer.dockerHostCommand()?.failureReason}
                                    >
                                      {drawer.dockerHostCommand()?.failureReason}
                                    </div>
                                  </Show>
                                </div>
                              </Show>

                              <Show when={drawer.dockerActionError()}>
                                <div class="rounded-sm border border-red-200 bg-red-50 px-2 py-1.5 text-[10px] text-red-700 dark:border-red-700 dark:bg-red-900/25 dark:text-red-200">
                                  {drawer.dockerActionError()}
                                </div>
                              </Show>
                              <Show when={drawer.dockerActionNote()}>
                                <div class="rounded-sm border border-sky-200 bg-surface px-2 py-1.5 text-[10px] text-base-content dark:border-sky-700">
                                  {drawer.dockerActionNote()}
                                </div>
                              </Show>

                              <div class="flex flex-wrap items-center gap-2">
                                <button
                                  type="button"
                                  disabled={
                                    drawer.dockerActionBusy() ||
                                    drawer.dockerUpdateActionsLoading() ||
                                    drawer.dockerHostCommandActive() ||
                                    drawer.dockerHostSourceId() === null
                                  }
                                  onClick={drawer.queueDockerUpdateCheck}
                                  class="rounded-md border border-border bg-surface px-2.5 py-1 text-[11px] font-semibold text-base-content hover:bg-surface-hover disabled:opacity-60"
                                  title={
                                    drawer.dockerUpdateActionsLoading()
                                      ? 'Loading settings...'
                                      : undefined
                                  }
                                >
                                  Check now
                                </button>
                              </div>
                              {/* Pulse updates one container at a time, each with its own review. */}
                              <Show
                                when={
                                  drawer.dockerUpdatesAvailable() > 0 &&
                                  !drawer.dockerUpdateActionsLoading() &&
                                  !drawer.dockerUpdateActionsDisabled()
                                }
                              >
                                <p class="text-[11px] text-muted">
                                  To update a container, select Update on its row in the Containers
                                  table.
                                </p>
                              </Show>
                            </div>
                          </Show>

                          <button
                            type="button"
                            onClick={drawer.toggleDockerUpdateControls}
                            class="inline-flex items-center rounded-md border border-sky-200 bg-surface px-2.5 py-1 text-[10px] font-medium text-sky-700 transition-colors hover:bg-surface-hover dark:border-sky-700 dark:text-sky-300"
                          >
                            {drawer.showDockerUpdateControls() ? 'Hide actions' : 'Show actions'}
                          </button>
                        </div>
                      </div>
                    </Show>

                    <Show when={drawer.pbsData()}>
                      {(pbs) => {
                        const connection = getServiceHealthPresentation(
                          resource().status,
                          pbs().connectionHealth,
                        );
                        return (
                          <div class="rounded-sm border border-indigo-200 bg-indigo-50 p-3 dark:border-indigo-700 dark:bg-indigo-900/25">
                            <div class="mb-2 flex items-center justify-between gap-2">
                              <div class="text-[11px] font-medium uppercase tracking-wide text-indigo-700 dark:text-indigo-300">
                                PBS
                              </div>
                              <Show when={pbs().hostname}>
                                <span
                                  class="max-w-[55%] truncate text-[10px] text-indigo-700 dark:text-indigo-300"
                                  title={pbs().hostname}
                                >
                                  {pbs().hostname}
                                </span>
                              </Show>
                            </div>
                            <div class="space-y-1.5 text-[11px]">
                              <InfoCardKeyValueRow
                                label="State"
                                value={connection.label}
                                valueClass={connection.text}
                              />
                              <Show when={pbs().version}>
                                <InfoCardKeyValueRow label="Version" value={pbs().version} />
                              </Show>
                              <Show when={pbs().uptimeSeconds || resource().uptime}>
                                <InfoCardKeyValueRow
                                  label="Uptime"
                                  value={formatUptime(
                                    pbs().uptimeSeconds ?? resource().uptime ?? 0,
                                  )}
                                />
                              </Show>
                              <Show when={drawer.pbsActiveTaskCount() > 0}>
                                <InfoCardKeyValueRow
                                  label="Active tasks"
                                  value={formatInteger(drawer.pbsActiveTaskCount())}
                                  valueClass="text-emerald-700 dark:text-emerald-300"
                                />
                              </Show>
                              <Show when={drawer.showPbsJobDetail()}>
                                <div class="space-y-1.5 border-t border-indigo-200 pt-2 dark:border-indigo-700">
                                  <div class="grid grid-cols-2 gap-2 md:grid-cols-3">
                                    <div class="rounded-sm border border-indigo-200 bg-surface px-2 py-1.5 dark:border-indigo-700">
                                      <div class="text-[10px] text-muted">Datastores</div>
                                      <div class="text-sm font-semibold text-base-content">
                                        {formatInteger(pbs().datastoreCount)}
                                      </div>
                                    </div>
                                    <div class="rounded-sm border border-indigo-200 bg-surface px-2 py-1.5 dark:border-indigo-700">
                                      <div class="text-[10px] text-muted">Jobs</div>
                                      <div class="text-sm font-semibold text-base-content">
                                        {formatInteger(drawer.pbsJobTotal())}
                                      </div>
                                    </div>
                                    <Show when={drawer.pbsActiveTaskCount() > 0}>
                                      <div class="rounded-sm border border-emerald-200 bg-emerald-50 px-2 py-1.5 dark:border-emerald-700 dark:bg-emerald-950/40">
                                        <div class="text-[10px] text-muted">Active</div>
                                        <div class="text-sm font-semibold text-emerald-700 dark:text-emerald-300">
                                          {formatInteger(drawer.pbsActiveTaskCount())}
                                        </div>
                                      </div>
                                    </Show>
                                  </div>
                                  <Show when={drawer.pbsActiveTaskCount() > 0}>
                                    <div
                                      data-testid="pbs-active-tasks"
                                      class="rounded-sm border border-emerald-200 bg-surface px-2 py-1.5 dark:border-emerald-700"
                                    >
                                      <div class="flex items-center justify-between gap-2">
                                        <span class="text-[10px] font-medium uppercase tracking-wide text-muted">
                                          Active tasks
                                        </span>
                                        <span class="text-[10px] font-semibold text-emerald-700 dark:text-emerald-300">
                                          {formatInteger(drawer.pbsActiveTaskCount())}
                                        </span>
                                      </div>
                                      <div class="mt-2 space-y-2 border-t border-emerald-200 pt-2 dark:border-emerald-700">
                                        <For each={drawer.pbsActiveTasks()}>
                                          {(task) => (
                                            <div class="flex items-start justify-between gap-2 text-[10px]">
                                              <div class="min-w-0">
                                                <div
                                                  class="truncate font-medium text-base-content"
                                                  title={task.label}
                                                >
                                                  {task.label}
                                                </div>
                                                <Show when={task.context}>
                                                  <div
                                                    class="truncate text-muted"
                                                    title={task.context ?? undefined}
                                                  >
                                                    {task.context}
                                                  </div>
                                                </Show>
                                                <Show when={task.error}>
                                                  <div
                                                    class="truncate text-rose-700 dark:text-rose-300"
                                                    title={task.error}
                                                  >
                                                    {task.error}
                                                  </div>
                                                </Show>
                                              </div>
                                              <span class="shrink-0 rounded-full border border-emerald-200 bg-emerald-50 px-2 py-0.5 font-medium text-emerald-700 dark:border-emerald-700 dark:bg-emerald-950/40 dark:text-emerald-300">
                                                {task.statusLabel}
                                              </span>
                                            </div>
                                          )}
                                        </For>
                                      </div>
                                    </div>
                                  </Show>
                                  <Show when={pbsJobHealthEvidence().evidenceCount > 0}>
                                    <div
                                      data-testid="pbs-job-health-evidence"
                                      class="rounded-sm border border-indigo-200 bg-surface px-2 py-1.5 dark:border-indigo-700"
                                    >
                                      <div class="flex flex-wrap items-center justify-between gap-2">
                                        <span class="text-[10px] font-medium uppercase tracking-wide text-muted">
                                          Job health evidence
                                        </span>
                                        <span class="text-[10px] font-semibold text-indigo-700 dark:text-indigo-300">
                                          {pbsJobHealthEvidence().countLabel}
                                        </span>
                                      </div>
                                      <div class="mt-2 space-y-2 border-t border-indigo-200 pt-2 dark:border-indigo-700">
                                        <For each={pbsJobHealthEvidence().entries}>
                                          {(entry) => (
                                            <div class="min-w-0 rounded-sm border border-border bg-surface-hover px-2 py-1.5 text-[10px]">
                                              <div class="flex flex-wrap items-start justify-between gap-2">
                                                <div class="min-w-0">
                                                  <div
                                                    class="truncate font-medium text-base-content"
                                                    title={entry.label}
                                                  >
                                                    {entry.label}
                                                  </div>
                                                  <div
                                                    class="truncate text-muted"
                                                    title={entry.sourceLabel}
                                                  >
                                                    {entry.sourceLabel}
                                                  </div>
                                                </div>
                                                <div class="flex max-w-full flex-wrap justify-end gap-1">
                                                  <For each={entry.badges}>
                                                    {(badge) => (
                                                      <span
                                                        class={`shrink-0 rounded-full border px-2 py-0.5 font-medium ${pbsEvidenceBadgeClass(
                                                          badge.tone,
                                                        )}`}
                                                      >
                                                        {badge.label}
                                                      </span>
                                                    )}
                                                  </For>
                                                </div>
                                              </div>
                                              <div class="mt-1 grid gap-1 text-muted sm:grid-cols-2">
                                                <Show when={entry.context}>
                                                  <span
                                                    class="truncate"
                                                    title={entry.context ?? undefined}
                                                  >
                                                    {entry.context}
                                                  </span>
                                                </Show>
                                                <Show when={entry.stateLabel}>
                                                  <span
                                                    class="truncate"
                                                    title={entry.stateLabel ?? undefined}
                                                  >
                                                    State:{' '}
                                                    <span class="font-medium text-base-content">
                                                      {entry.stateLabel}
                                                    </span>
                                                  </span>
                                                </Show>
                                                <Show when={entry.freshnessLabel}>
                                                  <span
                                                    class="truncate"
                                                    title={entry.freshnessLabel ?? undefined}
                                                  >
                                                    {entry.freshnessLabel}
                                                  </span>
                                                </Show>
                                                <Show when={entry.postureReason}>
                                                  <span
                                                    class="truncate text-amber-700 dark:text-amber-300"
                                                    title={entry.postureReason ?? undefined}
                                                  >
                                                    {entry.postureReason}
                                                  </span>
                                                </Show>
                                                <Show when={entry.error}>
                                                  <span
                                                    class="truncate text-rose-700 dark:text-rose-300"
                                                    title={entry.error ?? undefined}
                                                  >
                                                    {entry.error}
                                                  </span>
                                                </Show>
                                              </div>
                                            </div>
                                          )}
                                        </For>
                                      </div>
                                    </div>
                                  </Show>
                                  <details class="rounded-sm border border-indigo-200 bg-surface px-2 py-1.5 dark:border-indigo-700">
                                    <summary class="flex cursor-pointer list-none items-center justify-between text-[10px] font-medium text-muted">
                                      <span>Types</span>
                                      <span class="text-muted">
                                        {drawer.pbsVisibleJobBreakdown().length}
                                      </span>
                                    </summary>
                                    <div class="mt-2 grid grid-cols-2 gap-x-3 gap-y-1 border-t border-indigo-200 pt-2 text-[10px] dark:border-indigo-700">
                                      <For each={drawer.pbsVisibleJobBreakdown()}>
                                        {(entry) => (
                                          <span class="text-muted">
                                            {entry.label}:{' '}
                                            <span class="font-medium text-base-content">
                                              {formatInteger(entry.value)}
                                            </span>
                                          </span>
                                        )}
                                      </For>
                                    </div>
                                  </details>
                                </div>
                              </Show>
                              <button
                                type="button"
                                onClick={() => drawer.setShowPbsJobDetail((value) => !value)}
                                class="inline-flex items-center rounded-md border border-indigo-200 bg-surface px-2.5 py-1 text-[10px] font-medium text-indigo-700 transition-colors hover:bg-surface-hover dark:border-indigo-700 dark:text-indigo-300"
                              >
                                {drawer.showPbsJobDetail() ? 'Hide jobs' : 'Show jobs'}
                              </button>
                            </div>
                          </div>
                        );
                      }}
                    </Show>

                    <Show when={drawer.pmgData()}>
                      {(pmg) => {
                        const connection = getServiceHealthPresentation(
                          resource().status,
                          pmg().connectionHealth,
                        );
                        return (
                          <div class="rounded-sm border border-rose-200 bg-rose-50 p-3 dark:border-rose-700 dark:bg-rose-900/25">
                            <div class="mb-2 flex items-center justify-between gap-2">
                              <div class="text-[11px] font-medium uppercase tracking-wide text-rose-700 dark:text-rose-300">
                                PMG
                              </div>
                              <Show when={pmg().hostname}>
                                <span
                                  class="max-w-[55%] truncate text-[10px] text-rose-700 dark:text-rose-300"
                                  title={pmg().hostname}
                                >
                                  {pmg().hostname}
                                </span>
                              </Show>
                            </div>
                            <div class="space-y-1.5 text-[11px]">
                              <InfoCardKeyValueRow
                                label="State"
                                value={connection.label}
                                valueClass={connection.text}
                              />
                              <Show when={pmg().version}>
                                <InfoCardKeyValueRow label="Version" value={pmg().version} />
                              </Show>
                              <Show when={pmg().uptimeSeconds || resource().uptime}>
                                <InfoCardKeyValueRow
                                  label="Uptime"
                                  value={formatUptime(
                                    pmg().uptimeSeconds ?? resource().uptime ?? 0,
                                  )}
                                />
                              </Show>
                              <Show when={drawer.showPmgMailFlowDetail()}>
                                <div class="space-y-1.5 border-t border-rose-200 pt-2 dark:border-rose-700">
                                  <div class="grid grid-cols-2 gap-2">
                                    <div class="rounded-sm border border-rose-200 bg-surface px-2 py-1.5 dark:border-rose-700">
                                      <div class="text-[10px] text-muted">Queue</div>
                                      <div
                                        class={`text-sm font-semibold ${drawer.pmgQueueBacklog() > 0 ? 'text-amber-600 dark:text-amber-400' : 'text-base-content'}`}
                                      >
                                        {isPmgQueueUnreported(pmg())
                                          ? '—'
                                          : formatInteger(pmg().queueTotal ?? 0)}
                                      </div>
                                    </div>
                                    <div class="rounded-sm border border-rose-200 bg-surface px-2 py-1.5 dark:border-rose-700">
                                      <div class="text-[10px] text-muted">Backlog</div>
                                      <div
                                        class={`text-sm font-semibold ${drawer.pmgQueueBacklog() > 0 ? 'text-amber-600 dark:text-amber-400' : 'text-base-content'}`}
                                      >
                                        {isPmgQueueUnreported(pmg())
                                          ? '—'
                                          : formatInteger(drawer.pmgQueueBacklog())}
                                      </div>
                                    </div>
                                  </div>
                                  <Show when={pmg().nodeCount || drawer.pmgUpdatedRelative()}>
                                    <div
                                      data-testid="pmg-support-context"
                                      class="space-y-1.5 rounded-sm border border-dashed border-rose-200 bg-surface px-2 py-1.5 text-[10px] dark:border-rose-700"
                                    >
                                      <Show when={pmg().nodeCount}>
                                        <InfoCardKeyValueRow
                                          label="Nodes"
                                          value={formatInteger(pmg().nodeCount)}
                                        />
                                      </Show>
                                      <Show when={drawer.pmgUpdatedRelative()}>
                                        <InfoCardKeyValueRow
                                          class={
                                            pmg().nodeCount
                                              ? 'border-t border-rose-200 pt-1.5 dark:border-rose-700'
                                              : ''
                                          }
                                          label="Updated"
                                          value={drawer.pmgUpdatedRelative()}
                                        />
                                      </Show>
                                    </div>
                                  </Show>
                                  <details class="rounded-sm border border-rose-200 bg-surface px-2 py-1.5 dark:border-rose-700">
                                    <summary class="cursor-pointer list-none text-[10px] font-medium text-muted">
                                      Queue detail
                                    </summary>
                                    <div class="mt-2 space-y-1.5 border-t border-rose-200 pt-2 text-[10px] dark:border-rose-700">
                                      <For each={drawer.pmgVisibleQueueBreakdown()}>
                                        {(entry) => (
                                          <InfoCardKeyValueRow
                                            label={entry.label}
                                            value={formatInteger(entry.value)}
                                            valueClass={
                                              entry.warn ? 'text-amber-600 dark:text-amber-400' : ''
                                            }
                                          />
                                        )}
                                      </For>
                                    </div>
                                  </details>
                                  <details class="rounded-sm border border-rose-200 bg-surface px-2 py-1.5 dark:border-rose-700">
                                    <summary class="cursor-pointer list-none text-[10px] font-medium text-muted">
                                      Mail detail
                                    </summary>
                                    <div class="mt-2 space-y-1.5 border-t border-rose-200 pt-2 text-[10px] dark:border-rose-700">
                                      <For each={drawer.pmgVisibleMailBreakdown()}>
                                        {(entry) => (
                                          <InfoCardKeyValueRow
                                            label={entry.label}
                                            value={formatInteger(entry.value)}
                                          />
                                        )}
                                      </For>
                                    </div>
                                  </details>
                                </div>
                              </Show>
                              <button
                                type="button"
                                onClick={() => drawer.setShowPmgMailFlowDetail((value) => !value)}
                                class="inline-flex items-center rounded-md border border-rose-200 bg-surface px-2.5 py-1 text-[10px] font-medium text-rose-700 transition-colors hover:bg-surface-hover dark:border-rose-700 dark:text-rose-300"
                              >
                                {drawer.showPmgMailFlowDetail()
                                  ? 'Hide mail flow'
                                  : 'Show mail flow'}
                              </button>
                            </div>
                          </div>
                        );
                      }}
                    </Show>
                  </SupportDisclosure>
                </Show>

                <Show when={drawer.hasHostDetails()}>
                  <HostDetailsDisclosure resource={resource()} drawer={drawer} class="h-full" />
                </Show>
              </div>
            </section>
          </Show>
        </TechnicalDetailsDisclosure>
      </Show>

      <div data-testid="resource-secondary-sections" class="space-y-3">
        <Show when={shouldRenderChangeHistorySection()}>
          <InfoCardFrame data-testid="resource-change-history-section" class="w-full">
            <div class="flex items-center justify-between gap-3">
              <div>
                <div class="text-[11px] font-medium uppercase tracking-wide text-base-content">
                  Change history
                </div>
                <Show when={drawer.resourceTimelineCount() > 0}>
                  <div class="mt-1">
                    <ResourceFacetSummary
                      recentChanges={drawer.historyRecentChanges()}
                      counts={drawer.historyFacetCounts()}
                    />
                  </div>
                </Show>
              </div>
              <div class="text-right text-[10px] text-muted">
                <div>{drawer.historyLoadingLabel()}</div>
                <div class="mt-1 flex flex-wrap justify-end gap-2">
                  <Show when={drawer.hasTimelineFilters()}>
                    <div class="text-blue-700 dark:text-blue-300">Change filters active</div>
                  </Show>
                  <Show
                    when={!drawer.showHistoryFilters() && !drawer.hasTimelineFilters()}
                    fallback={
                      <Show when={drawer.showHistoryFilters() && !drawer.hasTimelineFilters()}>
                        <button
                          type="button"
                          class="rounded-md border border-border bg-surface-hover px-2.5 py-1 text-[10px] font-semibold text-base-content hover:bg-surface"
                          onClick={() => drawer.setShowHistoryFilters(false)}
                        >
                          Hide filters
                        </button>
                      </Show>
                    }
                  >
                    <button
                      type="button"
                      class="rounded-md border border-border bg-surface-hover px-2.5 py-1 text-[10px] font-semibold text-base-content hover:bg-surface"
                      onClick={() => drawer.setShowHistoryFilters(true)}
                    >
                      Filter history
                    </button>
                  </Show>
                </div>
              </div>
            </div>
            <Show when={drawer.showHistoryFilters() || drawer.hasTimelineFilters()}>
              <div class="mt-3 space-y-2">
                <FormSelect
                  label="Change kind"
                  fieldBaseClass="space-y-1 text-[10px]"
                  labelClass="text-muted"
                  selectBaseClass="w-full rounded-sm border border-border bg-surface px-2 py-1 text-[11px] text-base-content"
                  value={drawer.timelineKindFilter()}
                  onChange={(event) =>
                    drawer.setTimelineKindFilter(
                      (event.currentTarget.value || '') as ResourceChangeKind | '',
                    )
                  }
                >
                  <For each={timelineKindOptions}>
                    {(option) => <option value={option.value}>{option.label}</option>}
                  </For>
                </FormSelect>
                <FormSelect
                  label="Source type"
                  fieldBaseClass="space-y-1 text-[10px]"
                  labelClass="text-muted"
                  selectBaseClass="w-full rounded-sm border border-border bg-surface px-2 py-1 text-[11px] text-base-content"
                  value={drawer.timelineSourceTypeFilter()}
                  onChange={(event) =>
                    drawer.setTimelineSourceTypeFilter(
                      (event.currentTarget.value || '') as ResourceChangeSourceType | '',
                    )
                  }
                >
                  <For each={timelineSourceTypeOptions}>
                    {(option) => <option value={option.value}>{option.label}</option>}
                  </For>
                </FormSelect>
                <FormSelect
                  label="Source adapter"
                  fieldBaseClass="space-y-1 text-[10px]"
                  labelClass="text-muted"
                  selectBaseClass="w-full rounded-sm border border-border bg-surface px-2 py-1 text-[11px] text-base-content"
                  value={drawer.timelineSourceAdapterFilter()}
                  onChange={(event) =>
                    drawer.setTimelineSourceAdapterFilter(
                      (event.currentTarget.value || '') as ResourceChangeSourceAdapter | '',
                    )
                  }
                >
                  <For each={timelineSourceAdapterOptions}>
                    {(option) => <option value={option.value}>{option.label}</option>}
                  </For>
                </FormSelect>

                <Show when={drawer.hasTimelineFilters()}>
                  <div class="flex justify-end">
                    <button
                      type="button"
                      class="rounded-md border border-border bg-surface-hover px-2.5 py-1 text-[10px] font-semibold text-base-content hover:bg-surface"
                      onClick={() => {
                        drawer.setTimelineKindFilter('');
                        drawer.setTimelineSourceTypeFilter('');
                        drawer.setTimelineSourceAdapterFilter('');
                        drawer.setShowHistoryFilters(false);
                      }}
                    >
                      Clear filters
                    </button>
                  </div>
                </Show>
              </div>
            </Show>

            <Show when={drawer.facetBundleError()}>
              <div
                role="alert"
                class="mt-2 rounded-sm border border-amber-200 bg-amber-50 px-2 py-1.5 text-[10px] text-amber-700 dark:border-amber-700 dark:bg-amber-900/25 dark:text-amber-200"
              >
                <div class="flex items-start justify-between gap-2">
                  <span>{drawer.facetBundleError()}</span>
                  <button
                    type="button"
                    class="shrink-0 font-medium text-amber-700 underline dark:text-amber-200"
                    onClick={() => drawer.refetchHistoryFacets()}
                  >
                    Retry
                  </button>
                </div>
              </div>
            </Show>

            <Show
              when={drawer.sortedResourceTimeline().length > 0}
              fallback={
                <Show when={!drawer.facetBundleError()}>
                  <div class="mt-3 rounded-sm border border-dashed border-border bg-surface-hover px-2 py-2 text-[10px] text-muted">
                    No events yet.
                  </div>
                </Show>
              }
            >
              <div class="mt-3 space-y-2">
                <For each={drawer.sortedResourceTimeline()}>
                  {(change) => {
                    // A close that was not a recovery reads as a move, not "Alert resolved".
                    const kindPresentation = getResourceChangePresentation(change);
                    const sourceTypePresentation = getResourceChangeSourceTypePresentation(
                      change.sourceType,
                    );
                    const sourceAdapterPresentation = change.sourceAdapter
                      ? getResourceChangeSourceAdapterPresentation(change.sourceAdapter)
                      : null;

                    return (
                      <div class="rounded-sm border border-border bg-surface-hover px-2 py-1.5 text-[10px]">
                        <div class="flex items-start justify-between gap-3">
                          <div class="min-w-0">
                            <div class="font-medium text-base-content">
                              {kindPresentation.label}
                            </div>
                            <div class="mt-0.5 text-muted">
                              {formatRelativeTime(change.observedAt, { now: now() })}
                              <Show when={change.occurredAt}>
                                <span class="mx-1">•</span>
                                <span>
                                  Occurred {formatRelativeTime(change.occurredAt, { now: now() })}
                                </span>
                              </Show>
                            </div>
                          </div>
                          <span class="text-muted">{sourceTypePresentation.label}</span>
                        </div>
                        <div class="mt-1 space-y-1">
                          <InfoCardKeyValueRow
                            label="Confidence"
                            value={formatConfidenceLabel(change.confidence)}
                          />
                          <InfoCardKeyValueRow
                            label="Adapter"
                            value={sourceAdapterPresentation?.label || '—'}
                          />
                          <Show when={change.actor}>
                            <InfoCardKeyValueRow
                              label="Actor"
                              value={change.actor}
                              valueClass="wrap-break-word"
                            />
                          </Show>
                          <Show when={change.from || change.to}>
                            <InfoCardKeyValueRow
                              label="Transition"
                              value={`${change.from || '—'} → ${change.to || '—'}`}
                              valueClass="wrap-break-word"
                            />
                          </Show>
                        </div>
                        <Show when={change.reason}>
                          <div class="mt-1 rounded-sm border border-border bg-page px-2 py-1 text-[10px] text-base-content">
                            {change.reason}
                          </div>
                        </Show>
                        <Show when={hasMetadataEntries(change.metadata)}>
                          <details class="mt-1 rounded-sm border border-border bg-page px-2 py-1">
                            <summary class="cursor-pointer list-none text-[10px] font-medium text-muted">
                              Metadata
                            </summary>
                            <pre class="mt-2 overflow-auto whitespace-pre-wrap wrap-break-word text-[10px] text-base-content">
                              {JSON.stringify(change.metadata ?? {}, null, 2)}
                            </pre>
                          </details>
                        </Show>
                        <Show when={change.relatedResources && change.relatedResources.length > 0}>
                          <div class="mt-1 flex flex-wrap items-center gap-1 text-muted">
                            <span>Related:</span>
                            <For each={change.relatedResources ?? []}>
                              {(relatedResource) => {
                                const label = drawer.resolveResourceLabel(relatedResource);
                                return (
                                  <span class="inline-flex rounded-sm bg-surface px-1.5 py-0.5 text-[10px] text-base-content">
                                    {label}
                                  </span>
                                );
                              }}
                            </For>
                          </div>
                        </Show>
                      </div>
                    );
                  }}
                </For>
              </div>
            </Show>
          </InfoCardFrame>
        </Show>

        <Show when={drawer.hasCorrelationContext()}>
          <ResourceCorrelationSummary
            dataTestId="resource-relationship-map-section"
            title="Relationship map"
            relationships={drawer.resourceRelationships()}
            dependencies={drawer.resourceDependencies()}
            dependents={drawer.resourceDependents()}
            correlations={drawer.resourceCorrelations()}
            resolveResourceLabel={drawer.resolveResourceLabel}
            showLastSeen
          />
        </Show>
      </div>
    </div>
  );
};
