import { createEffect, createMemo, createSignal } from 'solid-js';
import { resolveResourcePlatformType } from '@/utils/sourcePlatforms';
import type { Resource } from '@/types/resource';
import type { Alert } from '@/types/api';
import type { HistoryTimeRange } from '@/api/charts';
import { GUEST_DRAWER_HISTORY_DEFAULT_RANGE } from '@/components/Workloads/guestDrawerModel';
import { createLocalStorageBooleanSignal, STORAGE_KEYS } from '@/utils/localStorage';
import { copyToClipboard } from '@/utils/clipboard';
import { useResourceDetailDrawerDockerActionsState } from './useResourceDetailDrawerDockerActionsState';
import { useResourceDetailDrawerHistoryState } from './useResourceDetailDrawerHistoryState';
import { useResourceDetailDrawerDerivedState } from './useResourceDetailDrawerDerivedState';
import type { ResourceDetailDrawerPresentation } from './resourceDetailDrawerPresentation';

type DrawerTab = 'overview' | 'patrol' | 'manage' | 'mail' | 'namespaces' | 'debug';

interface UseResourceDetailDrawerStateOptions {
  resource: Resource;
  parentHost?: Resource;
  activeAlerts?: Record<string, Alert>;
  resolveResourceLabel?: (resourceId: string) => string | null | undefined;
  presentation?: ResourceDetailDrawerPresentation;
  initialShowAccessContext?: boolean;
  initialShowHostDetails?: boolean;
}

export const useResourceDetailDrawerState = (options: UseResourceDetailDrawerStateOptions) => {
  // Read the caller's getter inside each computation, supporting replacement
  // snapshots as well as the stable store proxies used by platform rows.
  const resource = () => options.resource;
  const resolveResourceLabelInput = options.resolveResourceLabel;
  const [activeTab, setActiveTab] = createSignal<DrawerTab>('overview');
  const [metricsHistoryRange, setMetricsHistoryRange] = createSignal<HistoryTimeRange>(
    GUEST_DRAWER_HISTORY_DEFAULT_RANGE,
  );
  const [debugEnabled] = createLocalStorageBooleanSignal(STORAGE_KEYS.DEBUG_MODE, false);
  const [copied, setCopied] = createSignal(false);
  const [showReportModal, setShowReportModal] = createSignal(false);
  const [showHistoryFilters, setShowHistoryFilters] = createSignal(false);
  const [showAccessContext, setShowAccessContext] = createSignal(
    options.initialShowAccessContext === true,
  );
  const [showInvestigationContext, setShowInvestigationContext] = createSignal(false);
  const [showHostDetails, setShowHostDetails] = createSignal(
    options.initialShowHostDetails === true,
  );
  const [showServiceDetails, setShowServiceDetails] = createSignal(false);
  const [showPbsJobDetail, setShowPbsJobDetail] = createSignal(false);
  const [showPmgMailFlowDetail, setShowPmgMailFlowDetail] = createSignal(false);

  // The vSphere host row is the inspector for that host's vCenter events.
  // Other inline rows keep their local snapshot and avoid extra requests.
  const inline = options.presentation === 'table-row';
  // Memoized so a replacement snapshot of the same host only notifies the
  // history queries when the answer changes, not on every live refresh.
  const vsphereHost = createMemo(
    () =>
      resource().type === 'agent' && resolveResourcePlatformType(resource()) === 'vmware-vsphere',
  );
  const history = useResourceDetailDrawerHistoryState({
    get resource() {
      return resource();
    },
    get enableRemoteHistory() {
      return !inline || vsphereHost();
    },
    enableIntelligence: !inline,
    get enableActionAudit() {
      return !inline || activeTab() === 'manage';
    },
  });
  const derived = useResourceDetailDrawerDerivedState({
    get resource() {
      return resource();
    },
    get parentHost() {
      return options.parentHost;
    },
    get activeAlerts() {
      return options.activeAlerts;
    },
    resolveResourceLabel: resolveResourceLabelInput,
    debugEnabled,
    resourceIntelligence: history.resourceIntelligence,
    resourceRelationships: history.resourceFacetRelationships,
  });
  const dockerActions = useResourceDetailDrawerDockerActionsState({
    dockerHostSourceId: derived.dockerHostSourceId,
  });

  createEffect(() => {
    if (!debugEnabled() && activeTab() === 'debug') {
      setActiveTab('overview');
    }
  });

  createEffect(() => {
    if (options.initialShowAccessContext === true) {
      setShowAccessContext(true);
    }
  });

  // Fall back to Overview only when the drawer starts showing a different
  // resource. A live snapshot can transiently omit a field that gates a tab
  // (for example a merged metrics target during a refresh), and discarding the
  // user's selection on that change made the History tab silently jump back to
  // Overview. Each tab body already renders an availability notice while its
  // tab is unavailable, so a same-resource change must not reset the selection.
  let lastResourceId: string | undefined;
  createEffect(() => {
    const resourceId = resource().id;
    const available = new Set(derived.tabs().map((tab) => tab.id));
    if (resourceId !== lastResourceId) {
      if (!available.has(activeTab())) {
        setActiveTab('overview');
      }
      lastResourceId = resourceId;
    }
  });

  const handleCopyJson = async () => {
    const copiedOk = await copyToClipboard(derived.debugJson());
    setCopied(copiedOk);
    if (copiedOk) {
      setTimeout(() => setCopied(false), 2000);
    }
  };

  return {
    activeTab,
    setActiveTab,
    metricsHistoryRange,
    setMetricsHistoryRange,
    debugEnabled,
    copied,
    showReportModal,
    setShowReportModal,
    showHistoryFilters,
    setShowHistoryFilters,
    showAccessContext,
    setShowAccessContext,
    showInvestigationContext,
    setShowInvestigationContext,
    showHostDetails,
    setShowHostDetails,
    showServiceDetails,
    setShowServiceDetails,
    showPbsJobDetail,
    setShowPbsJobDetail,
    showPmgMailFlowDetail,
    setShowPmgMailFlowDetail,
    ...history,
    ...derived,
    ...dockerActions,
    handleCopyJson,
  };
};

export type UseResourceDetailDrawerStateResult = ReturnType<typeof useResourceDetailDrawerState>;
