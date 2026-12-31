import { Show, For } from 'solid-js';
import type { Component, JSX } from 'solid-js';
import type { Resource } from '@/types/resource';
import ExternalLinkIcon from 'lucide-solid/icons/external-link';
import { getDrawerHeaderActionButtonClass } from '@/components/shared/buttonModel';
import { DrawerSubjectHeading } from '@/components/shared/DrawerSubjectHeading';
import { ObjectDrawerCollapseButton } from '@/components/shared/ObjectDrawerHeader';
import { Subtabs } from '@/components/shared/Subtabs';
import { WebInterfaceLink } from '@/components/shared/WebInterfaceLink';
import type { StatusIndicator } from '@/utils/status';
import { ReportMergeModal } from './ReportMergeModal';
import { ProxmoxMailGatewayMailFlow } from '@/features/proxmox/ProxmoxMailGatewayDrawer';
import { K8sNamespacesDrawer } from '@/components/Kubernetes/K8sNamespacesDrawer';
import { ResourceDetailDrawerDebugTab } from './ResourceDetailDrawerDebugTab';
import {
  ResourceAccessDisclosure,
  ResourceDetailDrawerOverviewTab,
} from './ResourceDetailDrawerOverviewTab';
import type { MachineNaming } from './MachineNameField';
import { useResourceDetailDrawerState } from './useResourceDetailDrawerState';
import { isStandaloneAgentVM } from './resourceDetailDrawerMetricsHistoryModel';
import {
  DEFAULT_RESOURCE_DETAIL_DRAWER_PRESENTATION,
  type ResourceDetailDrawerPresentation,
} from './resourceDetailDrawerPresentation';
import { DockerContainerLifecycleControls } from '@/features/docker/DockerContainerLifecycleControls';
import { isDockerContainerLifecycleResource } from '@/features/docker/dockerContainerLifecycleActions';
import { PatrolTabLabel } from '@/features/patrol/PatrolTabLabel';
import { ResourcePatrolSection } from '@/features/patrol/ResourcePatrolSection';
import { ResourceOperatorStateSection } from './ResourceOperatorStateSection';
import { MaintenanceVerificationSection } from './MaintenanceVerificationSection';
import { ResourceActionHistory } from './ResourceActionHistory';
import { InlineNotice } from '@/components/shared/InlineNotice';
import { GUEST_DRAWER_BACKUP_PRECAUTION } from '@/components/Workloads/guestDrawerModel';
import {
  createHistoryWindowControl,
  GuestDrawerHistoryRangeSelect,
} from '@/components/Workloads/GuestDrawerHistoryRangeSelect';
import { useResolvedResource } from '@/features/platformNavigation/useResolvedResource';
import { useWebSocket } from '@/contexts/appRuntime';
import { getShippedDocUrl } from '@/utils/docsLinks';

interface ResourceDetailDrawerProps {
  resource: Resource;
  parentHost?: Resource;
  onClose?: () => void;
  /**
   * The status the table row's own dot shows. Rows judge staleness, impaired
   * sources and platform states (a succeeded pod, a scaled-to-zero
   * deployment) that the raw status does not carry, so the drawer takes the
   * row's verdict rather than recomputing a second, disagreeing one.
   */
  statusIndicator?: StatusIndicator;
  presentation?: ResourceDetailDrawerPresentation;
  resolveResourceLabel?: (resourceId: string) => string | null | undefined;
  initialShowAccessContext?: boolean;
  initialShowHostDetails?: boolean;
  headerActions?: JSX.Element;
  /** Set by the Machines page, whose rows can be renamed in Pulse. */
  machineNaming?: MachineNaming;
  onResourceActionSettled?: () => void | Promise<void>;
}

const TabAvailabilityNotice: Component<{ message: string }> = (props) => (
  <InlineNotice tone="info" role="status">
    {props.message}
  </InlineNotice>
);

type SpecializedDrawerTab = 'mail' | 'namespaces';

export const getSpecializedTabAvailabilityMessage = (tab: SpecializedDrawerTab): string => {
  switch (tab) {
    case 'mail':
      return 'PMG resources only.';
    case 'namespaces':
      return 'Kubernetes clusters only.';
  }
};

const DrawerContent: Component<ResourceDetailDrawerProps> = (props) => {
  const { activeAlerts } = useWebSocket();
  const presentation = () => props.presentation ?? DEFAULT_RESOURCE_DETAIL_DRAWER_PRESENTATION;
  const resolvedParentHost = useResolvedResource(() =>
    props.parentHost ||
    (props.resource.type !== 'app-container' && !isStandaloneAgentVM(props.resource))
      ? undefined
      : props.resource.parentId,
  );
  const parentHost = () => props.parentHost ?? resolvedParentHost() ?? undefined;
  const drawer = useResourceDetailDrawerState({
    get resource() {
      return props.resource;
    },
    get parentHost() {
      return parentHost();
    },
    get activeAlerts() {
      return activeAlerts;
    },
    presentation: presentation(),
    resolveResourceLabel: props.resolveResourceLabel,
    initialShowAccessContext: props.initialShowAccessContext,
    initialShowHostDetails: props.initialShowHostDetails,
  });
  const headingId = () => `resource-detail-drawer-heading-${props.resource.id}`;
  const title = () => props.machineNaming?.customName || drawer.displayName();
  const statusIndicator = () => props.statusIndicator ?? drawer.statusIndicator();
  const customUrl = () => props.resource.customUrl?.trim() ?? '';
  // The Kubernetes page scopes its rows by cluster id, or by name when no id
  // is reported, the same value its cluster table writes into the URL.
  const kubernetesScopeCluster = () =>
    drawer.kubernetesMeta()?.clusterId?.trim() || drawer.kubernetesClusterName();
  // The health issue is the first "Worth checking" item on Overview, so the
  // header names the subject only; source and identity badges say what the
  // row cannot (an agent merged with PVE, an Unraid host).
  const HeaderIdentity = () => (
    <DrawerSubjectHeading
      headingId={headingId()}
      title={title()}
      statusVariant={statusIndicator().variant}
      statusLabel={statusIndicator().label}
      trailing={
        <>
          <Show when={props.machineNaming?.customName}>
            <span class="text-xs text-muted wrap-anywhere" title="Reported hostname">
              {props.machineNaming?.reportedName}
            </span>
          </Show>
          <Show when={drawer.headerBadges().length > 0}>
            <div class="flex flex-wrap gap-1.5" data-testid="resource-header-badges">
              <For each={drawer.headerBadges()}>
                {(badge) => (
                  <span class={badge.classes} title={badge.title}>
                    {badge.label}
                  </span>
                )}
              </For>
            </div>
          </Show>
        </>
      }
    />
  );
  const HeaderActions = () => (
    <>
      {props.headerActions}
      <Show when={customUrl()}>
        <WebInterfaceLink
          url={customUrl()}
          ariaLabel={`Open web interface for ${title()}`}
          class={getDrawerHeaderActionButtonClass()}
        >
          <ExternalLinkIcon class="h-3.5 w-3.5" aria-hidden="true" />
          <span>Open</span>
        </WebInterfaceLink>
      </Show>
      <Show when={isDockerContainerLifecycleResource(props.resource)}>
        <DockerContainerLifecycleControls
          resource={props.resource}
          host={parentHost()}
          surface="resource-detail"
          onActionSettled={props.onResourceActionSettled}
        />
      </Show>
    </>
  );

  const historyWindow = createHistoryWindowControl();

  return (
    <section class="space-y-2.5" aria-labelledby={headingId()}>
      <Subtabs
        ariaLabel="Resource detail sections"
        listClass="sm:gap-4"
        tabClass="sm:min-h-8 sm:py-1.5 sm:text-[13px]"
        value={drawer.activeTab()}
        onChange={(value) =>
          drawer.setActiveTab(value as Parameters<typeof drawer.setActiveTab>[0])
        }
        tabs={drawer.tabs().map((tab) => ({
          value: tab.id,
          label: tab.id === 'patrol' ? <PatrolTabLabel /> : tab.label,
        }))}
        leading={<HeaderIdentity />}
        trailing={
          <Show when={drawer.activeTab() === 'overview' && drawer.metricsHistoryTarget()}>
            <GuestDrawerHistoryRangeSelect
              range={drawer.metricsHistoryRange()}
              onRangeChange={drawer.setMetricsHistoryRange}
              windowControl={historyWindow}
            />
          </Show>
        }
        actions={
          <>
            <HeaderActions />
            <Show when={props.onClose}>
              {(onClose) => (
                <ObjectDrawerCollapseButton
                  collapseLabel={`Collapse ${title()} details`}
                  onCollapse={onClose()}
                />
              )}
            </Show>
          </>
        }
      />

      <Show when={drawer.guestReadPrecaution()}>
        {(message) => (
          <InlineNotice
            tone="warning"
            role="status"
            data-testid="resource-guest-read-precaution"
            actionHref={getShippedDocUrl('VM_DISK_MONITORING.md')}
            actionLabel="Backup safety guidance"
          >
            <p>{message()}</p>
            <p>{GUEST_DRAWER_BACKUP_PRECAUTION}</p>
          </InlineNotice>
        )}
      </Show>

      <div class={`[overflow-anchor:none] ${drawer.activeTab() === 'overview' ? '' : 'hidden'}`}>
        <ResourceDetailDrawerOverviewTab
          resource={props.resource}
          parentHost={parentHost()}
          drawer={drawer}
          historyWindow={historyWindow}
          presentation={presentation()}
        />
      </div>

      <Show when={drawer.activeTab() === 'patrol'}>
        <ResourcePatrolSection
          resourceId={props.resource.id}
          resourceName={drawer.displayName()}
          hasDisk={props.resource.type !== 'app-container'}
        />
      </Show>

      <div class={`[overflow-anchor:none] ${drawer.activeTab() === 'manage' ? '' : 'hidden'}`}>
        <Show when={drawer.activeTab() === 'manage'}>
          <div class="space-y-3" data-testid="resource-manage-tab">
            <ResourceOperatorStateSection
              resourceId={props.resource.id}
              resourceType={props.resource.type}
              platformType={props.resource.platformType}
              capabilities={props.resource.capabilities}
            />
            <Show when={drawer.hasAccessContext()}>
              <ResourceAccessDisclosure
                resource={props.resource}
                drawer={drawer}
                machineNaming={props.machineNaming}
              />
            </Show>
            <Show when={presentation() !== 'table-row'}>
              <MaintenanceVerificationSection resourceId={props.resource.id} />
            </Show>
            <Show when={drawer.actionAuditAvailable() || drawer.actionAuditError()}>
              <ResourceActionHistory
                audits={drawer.sortedActionAudits()}
                count={drawer.actionAuditCount()}
                loadingLabel={drawer.actionAuditLoadingLabel()}
                error={drawer.actionAuditError()}
                onRetry={drawer.refetchActionAudits}
              />
            </Show>
          </div>
        </Show>
      </div>

      {/* PMG Mail Tab */}
      <div class={`[overflow-anchor:none] ${drawer.activeTab() === 'mail' ? '' : 'hidden'}`}>
        {/* Mount on-demand to avoid background fetching when the tab isn't open. */}
        <Show when={drawer.activeTab() === 'mail'}>
          <Show
            when={props.resource.type === 'pmg'}
            fallback={
              <TabAvailabilityNotice message={getSpecializedTabAvailabilityMessage('mail')} />
            }
          >
            <ProxmoxMailGatewayMailFlow resource={props.resource} />
          </Show>
        </Show>
      </div>

      {/* Kubernetes Namespaces Tab */}
      <div class={`[overflow-anchor:none] ${drawer.activeTab() === 'namespaces' ? '' : 'hidden'}`}>
        {/* Mount on-demand to avoid background fetching when the tab isn't open. */}
        <Show when={drawer.activeTab() === 'namespaces'}>
          <Show
            when={props.resource.type === 'k8s-cluster'}
            fallback={
              <TabAvailabilityNotice message={getSpecializedTabAvailabilityMessage('namespaces')} />
            }
          >
            <K8sNamespacesDrawer
              cluster={drawer.kubernetesClusterName()}
              scopeCluster={kubernetesScopeCluster()}
            />
          </Show>
        </Show>
      </div>

      {/* Debug Tab */}
      <Show when={drawer.debugEnabled()}>
        <div class={`[overflow-anchor:none] ${drawer.activeTab() === 'debug' ? '' : 'hidden'}`}>
          <ResourceDetailDrawerDebugTab resource={props.resource} drawer={drawer} />
        </div>
      </Show>

      <Show when={drawer.hasMergedSources() && drawer.activeTab() === 'manage'}>
        <div class="flex items-center justify-end">
          <button
            type="button"
            onClick={() => drawer.setShowReportModal(true)}
            class="text-xs font-medium transition-colors hover:text-muted"
          >
            Split merged resource
          </button>
        </div>
      </Show>

      <ReportMergeModal
        isOpen={drawer.showReportModal()}
        resourceId={props.resource.id}
        resourceName={drawer.displayName()}
        sources={drawer.mergedSources()}
        onClose={() => drawer.setShowReportModal(false)}
      />
    </section>
  );
};

export const ResourceDetailDrawer: Component<ResourceDetailDrawerProps> = (props) => {
  return (
    // Local tabs, disclosures and asynchronous reads belong to one canonical
    // resource. Same-ID snapshots stay mounted; a different ID starts fresh.
    <Show when={props.resource.id} keyed>
      {(_resourceId) => (
        <DrawerContent
          resource={props.resource}
          parentHost={props.parentHost}
          onClose={props.onClose}
          statusIndicator={props.statusIndicator}
          presentation={props.presentation}
          resolveResourceLabel={props.resolveResourceLabel}
          initialShowAccessContext={props.initialShowAccessContext}
          initialShowHostDetails={props.initialShowHostDetails}
          headerActions={props.headerActions}
          machineNaming={props.machineNaming}
          onResourceActionSettled={props.onResourceActionSettled}
        />
      )}
    </Show>
  );
};

export default ResourceDetailDrawer;
