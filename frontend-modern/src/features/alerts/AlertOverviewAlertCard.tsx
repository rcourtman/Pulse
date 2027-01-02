import { Show, createMemo, createUniqueId, onCleanup } from 'solid-js';
import { A } from '@solidjs/router';
import BellOffIcon from 'lucide-solid/icons/bell-off';
import ChevronRightIcon from 'lucide-solid/icons/chevron-right';
import OctagonAlertIcon from 'lucide-solid/icons/octagon-alert';

import { InvestigateAlertButton } from '@/components/Alerts/InvestigateAlertButton';
import { IncidentTimelinePanel } from '@/components/Alerts/IncidentTimelinePanel';
import { t } from '@/i18n';
import type { Alert } from '@/types/api';
import {
  formatAlertSeverityLabel,
  getAlertSeverityBadgeClass,
} from '@/utils/alertSeverityPresentation';
import {
  ALERT_OVERVIEW_STARTED_AT_CLASS,
  getAlertOverviewCardPresentation,
  getAlertOverviewPrimaryActionLabel,
  getAlertOverviewPrimaryActionClass,
  getAlertOverviewTimelineActionLabel,
  getAlertOverviewMoreActionsLabel,
  formatAlertOverviewStartedAgo,
} from '@/utils/alertOverviewPresentation';

import { alertTypeDisplayLabel } from './helpers';
import {
  DELIVERY_ACTIVITY_URL,
  describeAlertDeliveryStatus,
} from './deliveryDiagnosisPresentation';
import { getCanonicalAlertId } from './identity';
import { createAcknowledgementButtonState } from './useAlertAcknowledgementState';
import { getMetricAlertPresentation } from './metricAlertPresentation';
import type { AlertIncidentTimelineState } from './useAlertIncidentTimelineState';
import type { AlertOverviewState } from './useAlertOverviewState';
import { ResourceMonitoringPolicyAction } from './ResourceMonitoringPolicyAction';
import { AlertRemoveDockerHostAction } from './AlertRemoveDockerHostAction';
import { AlertSnoozeAction } from './AlertSnoozeAction';
import { isAlertSnoozed } from './useAlertSnoozeState';
import { eventBus } from '@/stores/events';
import { isPulseSystemAlert } from '@/utils/alertScope';
import { getOrgID } from '@/utils/apiClient';
import { getShippedDocUrl } from '@/utils/docsLinks';
import { formatTemperature } from '@/utils/temperature';
import { useRelativeTimeNow } from '@/utils/relativeTimeClock';
import { sessionCanWriteMonitoringMetadata } from '@/stores/sessionCapabilities';
import { presentationPolicyIsReadOnly } from '@/stores/sessionPresentationPolicy';
import { sessionCanAccessAlertDestinations } from '@/stores/sessionSettingsCapabilities';
import {
  normalizeSourcePlatformQueryValue,
  resolvePlatformTypeFromSources,
} from '@/utils/sourcePlatforms';
import {
  AVAILABILITY_PATH,
  DOCKER_PATH,
  KUBERNETES_PATH,
  PROXMOX_PATH,
  STANDALONE_PATH,
  TRUENAS_PATH,
  VMWARE_PATH,
  buildDockerPath,
  buildKubernetesPath,
  buildProxmoxPath,
  buildAvailabilityCheckPath,
  buildAvailabilityPath,
  buildStandalonePath,
  buildTrueNASPath,
  buildVmwarePath,
  buildStorageRouteSearch,
  buildWorkloadsRouteSearch,
} from '@/routing/resourceLinks';
import {
  PRIMARY_PLATFORM_NAV_IDS,
  PRIMARY_PLATFORM_NAV_SCOPE_IDS,
  type PrimaryPlatformNavId,
} from '@/features/platformNavigation/platformNavigationModel';

interface AlertOverviewAlertCardProps {
  alert: Alert;
  scopeLabel?: string;
  state: AlertOverviewState;
  timelineState: AlertIncidentTimelineState;
  // True while the page states that delivery is off for every alert; the
  // per-alert line would only repeat that banner.
  deliveryPausedGlobally?: boolean;
  deliveryWarningVisible?: boolean;
}

// Delivery holds that apply to every alert at once. The overview states them
// in one banner instead of on each card.
const GLOBAL_DELIVERY_HOLD_REASONS = new Set(['notifications_inactive', 'notifications_disabled']);
const MONITORING_RECOVERY_URL = `${getShippedDocUrl('ALERTING.md')}#detect-an-outage-of-pulse-itself`;
const METRICS_PERSISTENCE_RECOVERY_URL = `${getShippedDocUrl('METRICS_HISTORY.md')}#persistence-health-and-stall-detection`;
const EXTERNAL_WATCHDOG_URL = '/alerts/notifications#external-watchdog';
const RECOVERY_LINK_CLASS =
  'rounded-xs font-medium text-blue-700 underline underline-offset-2 focus-visible:ring-2 focus-visible:ring-blue-500 dark:text-blue-300';

// The page that lists each primary platform's resources, keyed by nav id so
// a new platform page cannot ship without an alert link.
const PLATFORM_PAGE_PATHS: Record<PrimaryPlatformNavId, string> = {
  proxmox: buildProxmoxPath(),
  docker: buildDockerPath(),
  kubernetes: buildKubernetesPath(),
  truenas: buildTrueNASPath(),
  vmware: buildVmwarePath(),
  standalone: buildStandalonePath(),
  availability: buildAvailabilityPath(),
};

// Units of the threshold metrics, matching the evaluator's metric status unit.
const THRESHOLD_UNIT_BY_ALERT_TYPE: Record<string, string> = {
  cpu: '%',
  memory: '%',
  disk: '%',
  'disk-usage': '%',
  usage: '%',
  temperature: '°C',
  disk_temperature: '°C',
  'disk-temperature': '°C',
  diskTemperature: '°C',
  diskRead: ' MB/s',
  diskWrite: ' MB/s',
  networkIn: ' MB/s',
  networkOut: ' MB/s',
  'disk-wearout': '%',
  'docker-container-memory-limit': '%',
  'requested-cpu': '%',
  'requested-memory': '%',
  'requested-disk': '%',
  'requested-temperature': '°C',
};

// Guest alerts whose platform page lists them in the shared workloads table.
// That table opens the guest named by ?resource=, resolving source ids such
// as a Proxmox alert's through the resource registry, and scrolls to it.
const GUEST_ALERT_RESOURCE_TYPES = new Set([
  'vm',
  'qemu',
  'container',
  'lxc',
  'system-container',
  'oci-container',
  'vmware-vm',
  'vsphere vm',
]);
const GUEST_WORKLOAD_PAGE_PATHS = [PROXMOX_PATH, VMWARE_PATH];
const PROXMOX_DISK_RESOURCE_TYPES = new Set(['proxmox-disk', 'physical_disk', 'disk']);
const TRUENAS_STORAGE_RESOURCE_TYPES = new Set([
  'storage',
  'truenas-pool',
  'truenas-dataset',
  'truenas-disk',
  'truenas pool',
  'truenas dataset',
  'truenas disk',
]);
const VMWARE_STORAGE_RESOURCE_TYPES = new Set([
  'storage',
  'datastore',
  'vmware-datastore',
  'vsphere datastore',
]);
const VMWARE_NETWORK_RESOURCE_TYPES = new Set(['network', 'vmware-network', 'vsphere network']);
const DOCKER_TAB_BY_ALERT_RESOURCE_TYPE: Record<string, string> = {
  'docker-service': 'swarm',
  'docker-task': 'swarm',
  'docker-swarm-node': 'swarm',
  'docker-secret': 'swarm',
  'docker-config': 'swarm',
  'docker-image': 'images',
  'docker-volume': 'storage',
  'docker-network': 'networks',
};
const KUBERNETES_TAB_BY_ALERT_RESOURCE_TYPE: Record<string, string> = {
  'k8s-node': 'nodes',
  'kubernetes node': 'nodes',
  pod: 'workloads',
  'kubernetes pod': 'workloads',
  'k8s-deployment': 'workloads',
  'kubernetes deployment': 'workloads',
  'k8s-statefulset': 'workloads',
  'k8s-daemonset': 'workloads',
  'k8s-replicaset': 'workloads',
  'k8s-job': 'workloads',
  'k8s-cronjob': 'workloads',
  'k8s-service': 'services',
  'k8s-ingress': 'services',
  'k8s-endpoint-slice': 'services',
  'k8s-persistent-volume': 'storage',
  'k8s-persistent-volume-claim': 'storage',
  'k8s-storage-class': 'storage',
  'k8s-namespace': 'configuration',
  'kubernetes namespace': 'configuration',
  'k8s-configmap': 'configuration',
  'k8s-secret': 'configuration',
  'k8s-serviceaccount': 'configuration',
  'k8s-role': 'configuration',
  'k8s-cluster-role': 'configuration',
  'k8s-role-binding': 'configuration',
  'k8s-cluster-role-binding': 'configuration',
  'k8s-resource-quota': 'configuration',
  'k8s-network-policy': 'configuration',
  'k8s-limit-range': 'configuration',
  'k8s-pod-disruption-budget': 'configuration',
  'k8s-event': 'events',
};

const platformPagePath = (platform: string | undefined): string | undefined => {
  if (!platform) return undefined;
  const navId = PRIMARY_PLATFORM_NAV_IDS.find((id) =>
    PRIMARY_PLATFORM_NAV_SCOPE_IDS[id].includes(platform),
  );
  return navId ? PLATFORM_PAGE_PATHS[navId] : undefined;
};

const formatValidAlertTimestamp = (value?: string): string | null => {
  if (!value || value.trim().startsWith('0001-')) return null;
  const parsed = new Date(value);
  if (Number.isNaN(parsed.getTime()) || parsed.getUTCFullYear() <= 1) return null;
  return parsed.toLocaleString();
};

export function AlertOverviewAlertCard(props: AlertOverviewAlertCardProps) {
  // The started age and the live reading's stale cut-off and ages measure
  // from the wall clock, so a card that mounts between ticks is current.
  const now = useRelativeTimeNow();
  let scopeVersion = 0;
  let disposed = false;
  const unsubscribeOrgSwitched = eventBus.on('org_switched', () => {
    ++scopeVersion;
  });
  onCleanup(() => {
    disposed = true;
    ++scopeVersion;
    unsubscribeOrgSwitched();
  });
  const isReadOnly = () => presentationPolicyIsReadOnly();
  const canOpenAlertConfig = () => !isReadOnly() && sessionCanAccessAlertDestinations();
  const canWriteMonitoring = () => !isReadOnly() && sessionCanWriteMonitoringMetadata();
  const alertKey = () => getCanonicalAlertId(props.alert);
  const hasResource = () =>
    !isPulseSystemAlert(props.alert) && Boolean(props.alert.resourceId?.trim());
  const systemAlertType = () => (isPulseSystemAlert(props.alert) ? props.alert.type : null);
  const processing = () =>
    props.state.processingAlerts().has(alertKey()) ||
    props.state.snoozeProcessingAlerts().has(alertKey());
  const alertCardPresentation = () =>
    getAlertOverviewCardPresentation({
      level: props.alert.level ?? 'warning',
      acknowledged: props.alert.acknowledged,
      expanded: isOpen(),
    });

  const snoozed = () => isAlertSnoozed(props.alert, now());
  const acknowledgement = createAcknowledgementButtonState(processing);
  const deliveryDiagnosis = () => props.state.deliveryDiagnoses()[alertKey()];
  const deliveryLine = () => {
    const diagnosis = deliveryDiagnosis();
    if (
      props.deliveryPausedGlobally &&
      GLOBAL_DELIVERY_HOLD_REASONS.has((diagnosis?.reason || '').split(':')[0])
    ) {
      return null;
    }
    return describeAlertDeliveryStatus(diagnosis, props.alert.acknowledged, snoozed());
  };
  const moreOpen = () => props.state.openAlerts().has(alertKey());
  const setMoreOpen = (open: boolean) => props.state.setAlertOpen(alertKey(), open);
  // Only the degraded warning repeats the live counts and the path to
  // delivery activity. A storage or configuration failure has its own fix.
  const warningInBanner = () =>
    systemAlertType() === 'notification-delivery' &&
    props.alert.metadata?.deliveryStatus === 'degraded' &&
    props.deliveryWarningVisible &&
    canOpenAlertConfig();
  const warningDispatch = () => {
    const diagnosis = deliveryDiagnosis();
    return (
      warningInBanner() &&
      (diagnosis?.status === 'would_send' ||
        (!!diagnosis?.lastNotified && diagnosis.reason?.split(':')[0] === 'cooldown'))
    );
  };
  // This dispatch belongs to the warning itself, not to the failed delivery.
  const deliveryStatusLine = () => (warningDispatch() ? null : deliveryLine());
  const nodeLabel = () => props.alert.nodeDisplayName || props.alert.node;
  // A threshold alert can stay open below its trigger, so the card leads with
  // the reading Pulse is evaluating now; the message keeps the last breach.
  const metricPresentation = createMemo(() =>
    isPulseSystemAlert(props.alert) ? null : getMetricAlertPresentation(props.alert, now()),
  );
  const extraAlertLevel = () => {
    const presentation = metricPresentation();
    if (presentation) {
      // The clear rule always names its level. A stale summary or a recovery
      // without a recorded breach can leave the trigger out of the reading.
      const triggerShown =
        presentation.lastBreach || (!presentation.stale && presentation.phase !== 'recovering');
      return triggerShown ? null : presentation.alertLevel;
    }
    if (isPulseSystemAlert(props.alert) || !(props.alert.threshold > 0)) return null;
    // Without a live status only the metric types carry a known unit; other
    // thresholds (queue ages, counts) are stated in their own message.
    const unit = THRESHOLD_UNIT_BY_ALERT_TYPE[props.alert.type];
    if (!unit) return null;
    return unit === '°C'
      ? formatTemperature(props.alert.threshold)
      : `${props.alert.threshold}${unit}`;
  };
  const startTimeFormatted = () => formatValidAlertTimestamp(props.alert.startTime);
  const snoozedUntil = () => {
    if (!snoozed()) return null;
    const raw = props.alert.operationalRecord?.suppression?.expiresAt;
    const formatted = formatValidAlertTimestamp(raw);
    return raw && formatted ? { raw, formatted } : null;
  };
  const hasMetaLine = () =>
    Boolean(extraAlertLevel()) || Boolean(deliveryStatusLine()) || Boolean(snoozedUntil());
  const timelineOpen = () => props.timelineState.expandedIncidents().has(alertKey());
  // An alert id can contain spaces, which aria-controls reads as a list of ids.
  const detailsId = createUniqueId();
  const snoozeAction = () => (
    <Show when={!props.alert.acknowledged || snoozed()}>
      <AlertSnoozeAction
        alert={props.alert}
        state={props.state}
        timelineState={props.timelineState}
      />
    </Show>
  );
  // Incident alerts land on canonical agent/vm/storage/network resources, so
  // the resource type alone cannot name the platform. Their metadata carries
  // the incident's provider and the resource's sources, which do, whatever
  // the message says.
  const metadataPlatform = (): string | undefined => {
    const metadata = props.alert.metadata;
    const explicit =
      typeof metadata?.platformType === 'string'
        ? normalizeSourcePlatformQueryValue(metadata.platformType)
        : '';
    if (explicit) return explicit;
    const provider =
      typeof metadata?.incidentProvider === 'string'
        ? resolvePlatformTypeFromSources([metadata.incidentProvider])
        : undefined;
    if (provider) return provider;
    const sources = Array.isArray(metadata?.resourceSources)
      ? metadata.resourceSources.filter((source): source is string => typeof source === 'string')
      : [];
    return resolvePlatformTypeFromSources(sources);
  };

  // The name opens the owning tab or resource the alert is about.
  // A Proxmox storage alert opens its pool on Storage, which resolves the id
  // through the resource registry and reveals the pool. ZFS pool and device
  // alerts are raised under "<storage>/zfs-pool:..." ids the registry cannot
  // open, so they carry their storage as storageResourceId; one raised before
  // that stamp still opens the Storage page, without naming a pool.
  const storagePoolLink = (): string | undefined => {
    const metadata = props.alert.metadata;
    const resourceType = metadata?.resourceType;
    if (
      typeof resourceType !== 'string' ||
      resourceType.trim().toLowerCase() !== 'storage' ||
      platformLink() !== buildProxmoxPath()
    ) {
      return undefined;
    }
    const stamped =
      typeof metadata?.storageResourceId === 'string' ? metadata.storageResourceId.trim() : '';
    const ownId = props.alert.resourceId?.trim() ?? '';
    const resourceId = stamped || (ownId.includes('/zfs-pool:') ? '' : ownId);
    const search = resourceId ? buildStorageRouteSearch({ resource: resourceId }) : '';
    return `${buildProxmoxPath('storage')}${search}`;
  };

  const resourceLink = (): string => {
    const storageLink = storagePoolLink();
    if (storageLink) return storageLink;
    const metadata = props.alert.metadata;
    const normalizedType =
      typeof metadata?.resourceType === 'string' ? metadata.resourceType.trim().toLowerCase() : '';
    // An availability alert is about one check, and its page opens that
    // check. Left to the platform rules below it landed on Proxmox.
    const ownId = props.alert.resourceId?.trim() ?? '';
    if (normalizedType === 'network-endpoint') {
      return ownId ? buildAvailabilityCheckPath(ownId) : buildAvailabilityPath();
    }
    const page = platformLink();

    if (page === buildProxmoxPath()) {
      if (normalizedType === 'pbs') return buildProxmoxPath('backups');
      if (normalizedType === 'pmg') return buildProxmoxPath('mail');
      if (normalizedType === 'ceph') return buildProxmoxPath('ceph');
      if (PROXMOX_DISK_RESOURCE_TYPES.has(normalizedType)) {
        return `${buildProxmoxPath('storage')}${buildStorageRouteSearch({ tab: 'disks' })}`;
      }
    } else if (page === buildVmwarePath()) {
      if (VMWARE_STORAGE_RESOURCE_TYPES.has(normalizedType)) {
        return ownId
          ? `${buildVmwarePath('storage')}${buildStorageRouteSearch({ resource: ownId })}`
          : buildVmwarePath('storage');
      }
      if (VMWARE_NETWORK_RESOURCE_TYPES.has(normalizedType)) return buildVmwarePath('networks');
    } else if (page === buildTrueNASPath()) {
      if (TRUENAS_STORAGE_RESOURCE_TYPES.has(normalizedType)) return buildTrueNASPath('storage');
      if (normalizedType === 'app-container' || normalizedType === 'truenas-app') {
        return buildTrueNASPath('apps');
      }
      if (normalizedType === 'vm' || normalizedType === 'truenas-vm') {
        return buildTrueNASPath('vms');
      }
      if (normalizedType === 'network-share' || normalizedType === 'truenas-share') {
        return buildTrueNASPath('shares');
      }
    } else if (page === buildDockerPath()) {
      const dockerTab = DOCKER_TAB_BY_ALERT_RESOURCE_TYPE[normalizedType];
      if (dockerTab) return buildDockerPath(dockerTab);
    } else if (page === buildKubernetesPath()) {
      const k8sTab = KUBERNETES_TAB_BY_ALERT_RESOURCE_TYPE[normalizedType];
      if (k8sTab) return buildKubernetesPath(k8sTab);
    }

    // A per-filesystem alert names `<guest>-disk-<key>` and an orphaned backup
    // names `backup-subject:...`; neither is a resource the registry can open.
    // A filesystem alert that carries its guest's id opens that guest.
    const isFilesystem = metadata?.mountpoint !== undefined || metadata?.diskIndex !== undefined;
    const owningGuestId =
      typeof metadata?.guestResourceId === 'string' ? metadata.guestResourceId.trim() : '';
    const resourceId = isFilesystem ? owningGuestId : ownId;
    const namesSubResource = Boolean(resourceId?.startsWith('backup-subject:'));
    if (
      !resourceId ||
      namesSubResource ||
      !GUEST_ALERT_RESOURCE_TYPES.has(normalizedType) ||
      !GUEST_WORKLOAD_PAGE_PATHS.some((path) => page.startsWith(path))
    ) {
      return page;
    }
    return `${page}${buildWorkloadsRouteSearch({ resource: resourceId })}`;
  };

  const platformLink = (): string => {
    const platformPage = platformPagePath(metadataPlatform());
    if (platformPage) return platformPage;
    const rid = props.alert.resourceId ?? '';
    const rawResourceType =
      typeof props.alert.metadata?.resourceType === 'string'
        ? (props.alert.metadata.resourceType as string)
        : '';
    const resourceType = rawResourceType.trim().toLowerCase();
    // Ids and messages carry names the user chose: a Proxmox guest id embeds
    // its cluster and node names (docker-01:docker-01:100, agent:pve1:100) and
    // a powered-off message names the guest. They may only decide the page
    // when the alert names no resource type at all.
    const typeless = !resourceType;
    if (
      resourceType === 'agent' ||
      resourceType.startsWith('agent-') ||
      (typeless && rid.startsWith('agent:'))
    )
      return buildStandalonePath();
    if (
      resourceType.startsWith('docker-') ||
      resourceType === 'app-container' ||
      (typeless && rid.includes('docker'))
    )
      return buildDockerPath();
    if (
      resourceType === 'kubernetes' ||
      resourceType.startsWith('k8s-') ||
      resourceType.startsWith('kubernetes ')
    )
      return buildKubernetesPath();
    if (resourceType.startsWith('truenas-') || resourceType.startsWith('truenas '))
      return buildTrueNASPath();
    if (
      resourceType.startsWith('vmware-') ||
      resourceType.startsWith('vsphere ') ||
      (typeless && props.alert.message?.toLowerCase().includes('vmware'))
    )
      return buildVmwarePath();
    return buildProxmoxPath();
  };

  const platformTypeForPolicy = (): string | undefined => {
    const platform = metadataPlatform();
    if (platform) return platform;
    const link = platformLink();
    if (link.startsWith(PROXMOX_PATH)) return 'proxmox';
    if (link.startsWith(DOCKER_PATH)) return 'docker';
    if (link.startsWith(KUBERNETES_PATH)) return 'kubernetes';
    if (link.startsWith(TRUENAS_PATH)) return 'truenas';
    if (link.startsWith(VMWARE_PATH)) return 'vmware';
    if (link.startsWith(STANDALONE_PATH)) return 'agent';
    if (link.startsWith(AVAILABILITY_PATH)) return 'availability';
    return undefined;
  };

  const resourceTypeForPolicy = (): string | undefined => {
    const metadataType = props.alert.metadata?.resourceType;
    if (typeof metadataType === 'string' && metadataType.trim()) return metadataType;
    const resourceId = (props.alert.resourceId || '').toLowerCase();
    if (resourceId.startsWith('agent:')) return 'agent';
    if (resourceId.includes('docker')) return 'app-container';
    if (resourceId.includes('k8s') || resourceId.includes('kubernetes')) return 'pod';
    if (platformLink() === buildProxmoxPath()) return 'vm';
    return undefined;
  };

  const isProxmoxReplicationAlert = () =>
    (props.alert.type === 'replication-failed' || props.alert.type === 'replication-late') &&
    platformLink() === buildProxmoxPath();
  const replicationJobId = () => {
    const raw = props.alert.metadata?.replicationJobId;
    return typeof raw === 'string' && raw.trim() ? raw.trim() : '';
  };

  const isOpen = () => moreOpen() || timelineOpen();
  const toggleOpen = () => {
    if (!isOpen()) {
      setMoreOpen(true);
      return;
    }
    // Less closes everything the row opened, timeline included.
    setMoreOpen(false);
    if (timelineOpen()) {
      void props.timelineState.toggleIncidentTimeline(
        alertKey(),
        alertKey(),
        props.alert.startTime,
      );
    }
  };
  // A state alert's summary is its condition without the subject. Expand
  // that same line into the full sentence. Live readings and Pulse's own
  // warnings have a separate explanation in the panel.
  const condition = () => props.alert.summary?.trim() || '';
  const showFullMessage = () => isOpen() && !systemAlertType() && !metricPresentation();
  const compactReading = () => !isOpen() && metricPresentation()?.breachReading;
  const reason = () => {
    if (systemAlertType()) return alertTypeDisplayLabel(props.alert.type);
    const reading = metricPresentation();
    if (reading) return reading.summary;
    return (!isOpen() && condition()) || props.alert.message || condition();
  };

  return (
    <div
      id={`alert-${alertKey()}`}
      data-alert-row={props.alert.acknowledged ? 'acknowledged' : 'open'}
      class={`@container/alert ${alertCardPresentation().cardClassName}`}
    >
      <div
        class="relative flex items-center gap-x-1 gap-y-2 px-2 py-1.5 hover:bg-surface-hover @max-xs/alert:flex-wrap sm:gap-3 sm:px-3"
        classList={{ 'max-sm:flex-wrap': isOpen() }}
      >
        {/* The arrow's target is the whole row; the name and the action sit above it. */}
        <button
          type="button"
          class="inline-flex h-6 w-6 shrink-0 items-center justify-center rounded-sm text-muted after:absolute after:inset-0 focus:outline-hidden focus-visible:ring-2 focus-visible:ring-blue-500"
          aria-expanded={isOpen()}
          aria-controls={isOpen() ? detailsId : undefined}
          aria-label={`${getAlertOverviewMoreActionsLabel(isOpen())}: ${props.alert.resourceName}, ${alertTypeDisplayLabel(props.alert.type)}`}
          onClick={toggleOpen}
        >
          <ChevronRightIcon
            class={`h-4 w-4 transition-transform ${isOpen() ? 'rotate-90' : ''}`}
            aria-hidden="true"
          />
        </button>
        <div
          class="grid min-w-0 flex-1 items-center gap-x-3 gap-y-0.5"
          classList={{
            'sm:grid-cols-[minmax(0,5fr)_minmax(0,6fr)]': !showFullMessage(),
          }}
        >
          <div class="flex min-w-0 items-center">
            <div class={alertCardPresentation().iconClassName}>
              {props.alert.acknowledged ? (
                <svg class="w-4 h-4" fill="none" stroke="currentColor" viewBox="0 0 24 24">
                  <path
                    stroke-linecap="round"
                    stroke-linejoin="round"
                    stroke-width="2"
                    d="M9 12l2 2 4-4m6 2a9 9 0 11-18 0 9 9 0 0118 0z"
                  />
                </svg>
              ) : (
                <Show
                  when={props.alert.level === 'critical'}
                  fallback={
                    <svg class="w-4 h-4" fill="none" stroke="currentColor" viewBox="0 0 24 24">
                      <path
                        stroke-linecap="round"
                        stroke-linejoin="round"
                        stroke-width="2"
                        d="M12 9v2m0 4h.01m-6.938 4h13.856c1.54 0 2.502-1.667 1.732-3L13.732 4c-.77-1.333-2.694-1.333-3.464 0L3.34 16c-.77 1.333.192 3 1.732 3z"
                      />
                    </svg>
                  }
                >
                  <OctagonAlertIcon class="h-4 w-4" aria-hidden="true" />
                </Show>
              )}
            </div>
            <div class="flex min-w-0 flex-wrap items-center gap-x-2 gap-y-0.5 wrap-anywhere">
              <Show
                when={hasResource()}
                fallback={
                  <span class={alertCardPresentation().resourceClassName}>
                    {props.alert.resourceName}
                  </span>
                }
              >
                <A
                  href={resourceLink()}
                  class={`${alertCardPresentation().resourceClassName} relative z-1 rounded-xs hover:underline cursor-pointer focus:outline-hidden focus-visible:ring-2 focus-visible:ring-blue-500`}
                  title="View resource"
                >
                  {props.alert.resourceName}
                </A>
              </Show>
              <Show
                when={
                  !isPulseSystemAlert(props.alert) &&
                  props.alert.node &&
                  nodeLabel() !== props.alert.resourceName
                }
              >
                <span class="text-xs text-muted">
                  {t('alerts.overview.nodePrefix', { node: nodeLabel()! })}
                </span>
              </Show>
              <Show when={props.scopeLabel}>
                {(scope) => <span class="text-xs text-muted">{scope()}</span>}
              </Show>
              <Show when={props.alert.acknowledged}>
                <span
                  class="px-2 py-0.5 text-xs bg-yellow-200 dark:bg-yellow-800 text-yellow-800 dark:text-yellow-200 rounded-sm"
                  classList={{ 'max-sm:sr-only': canWriteMonitoring() && !isOpen() }}
                >
                  {t('alerts.overview.acknowledgedBadge')}
                </span>
              </Show>
              <Show when={snoozed()}>
                <span class="shrink-0 rounded-sm bg-blue-100 px-1.5 py-0.5 text-[10px] font-semibold uppercase tracking-wide text-blue-700 dark:bg-blue-900/50 dark:text-blue-300">
                  {t('alerts.overview.snoozedBadge')}
                </span>
              </Show>
            </div>
          </div>
          <div class="flex min-w-0 items-center gap-2">
            <Show when={!props.alert.acknowledged}>
              {/* A phone says it with the icon's shape and the edge, so the reason has the room. */}
              <span class={`max-sm:sr-only ${getAlertSeverityBadgeClass(props.alert.level)}`}>
                {formatAlertSeverityLabel(props.alert.level)}
              </span>
            </Show>
            <span
              class={`min-w-0 text-sm text-base-content ${isOpen() ? 'wrap-break-word' : 'line-clamp-1 max-sm:text-[13px]'}`}
              classList={{ '@container/reading flex-1': !!compactReading() }}
              title={reason()}
            >
              <Show when={compactReading()} fallback={reason()}>
                {(reading) => (
                  <>
                    <span class="@3xs/reading:hidden">{reading()}</span>
                    <span class="hidden @3xs/reading:inline">
                      {reading()} · {metricPresentation()?.phaseLabel}
                    </span>
                  </>
                )}
              </Show>
            </span>
            <Show when={deliveryStatusLine()?.tone === 'attention' && deliveryStatusLine()}>
              {(line) => (
                <span
                  class="relative z-1 shrink-0 text-amber-700 dark:text-amber-300"
                  title={line().label}
                >
                  <BellOffIcon class="h-3.5 w-3.5" aria-hidden="true" />
                  <span class="sr-only">{line().label}</span>
                </span>
              )}
            </Show>
          </div>
        </div>
        <div
          class="flex shrink-0 @max-xs/alert:w-full @max-xs/alert:flex-wrap @max-xs/alert:items-center @max-xs/alert:justify-end @max-xs/alert:gap-3 sm:items-center sm:gap-3"
          classList={{
            'max-sm:w-full max-sm:items-center max-sm:justify-end max-sm:gap-3': isOpen(),
            'max-sm:@xs/alert:flex-col max-sm:@xs/alert:items-end max-sm:@xs/alert:gap-1':
              !isOpen(),
          }}
        >
          <time
            dateTime={startTimeFormatted() ? props.alert.startTime : undefined}
            class={`${ALERT_OVERVIEW_STARTED_AT_CLASS} shrink-0 whitespace-nowrap`}
            title={
              startTimeFormatted()
                ? t('alerts.overview.startedAt', { startedAt: startTimeFormatted()! })
                : undefined
            }
          >
            {formatAlertOverviewStartedAgo(props.alert.startTime, now())}
          </time>
          <Show when={canWriteMonitoring()}>
            <button
              type="button"
              class={`relative z-1 shrink-0 ${getAlertOverviewPrimaryActionClass(props.alert.acknowledged)}`}
              {...acknowledgement}
              data-alert-acknowledge=""
              onClick={async (e) => {
                e.preventDefault();
                e.stopPropagation();
                if (processing()) return;
                const version = scopeVersion;
                const org = getOrgID() || 'default';
                const targetKey = alertKey();
                const startedAt = props.alert.startTime;
                await props.state.handleAlertAcknowledgement(props.alert);
                if (disposed || scopeVersion !== version || (getOrgID() || 'default') !== org) {
                  return;
                }
                // An open timeline names the acknowledgement, so read it again.
                if (timelineOpen() && alertKey() === targetKey) {
                  await props.timelineState.loadIncidentTimeline(targetKey, targetKey, startedAt);
                }
              }}
            >
              {getAlertOverviewPrimaryActionLabel({
                acknowledged: props.alert.acknowledged,
                processing: processing(),
              })}
            </button>
          </Show>
        </div>
      </div>
      <Show when={props.state.acknowledgementError?.(props.alert)}>
        {(message) => (
          <p role="alert" class="px-3 pb-2 text-sm text-red-700 dark:text-red-300">
            {message()}
          </p>
        )}
      </Show>
      <Show when={isOpen()}>
        <div id={detailsId} class="border-t border-border bg-surface-alt px-3 py-3 sm:pl-12">
          {/* The open row shows its reason in full, so only what that leaves out is here. */}
          <Show when={!systemAlertType() && !condition() && !metricPresentation()}>
            <p class="text-xs text-muted">{alertTypeDisplayLabel(props.alert.type)}</p>
          </Show>
          <Show
            when={metricPresentation()}
            fallback={
              <Show when={!warningInBanner() && props.alert.message !== reason()}>
                <p class="text-sm text-base-content wrap-break-word">{props.alert.message}</p>
              </Show>
            }
          >
            {(presentation) => (
              <>
                <p class="text-xs text-muted wrap-break-word">{presentation().detail}</p>
                <Show when={presentation().lastBreach}>
                  {(lastBreach) => (
                    <p
                      class="text-xs text-muted wrap-break-word"
                      data-testid="alert-overview-last-breach"
                    >
                      {lastBreach()}
                    </p>
                  )}
                </Show>
              </>
            )}
          </Show>
          <Show when={systemAlertType() === 'deadman-monitoring-stalled'}>
            <p class="mt-1 text-xs text-muted">
              <A href={MONITORING_RECOVERY_URL} class={RECOVERY_LINK_CLASS}>
                Check monitoring progress
              </A>
              . Check the external watchdog separately: this alert does not confirm it received
              Pulse’s failure signal.
            </p>
          </Show>
          <Show when={systemAlertType() === 'notification-delivery' && canOpenAlertConfig()}>
            <div class="flex flex-wrap items-baseline gap-x-4 gap-y-1 text-xs text-muted">
              <A
                href={DELIVERY_ACTIVITY_URL}
                class={`${RECOVERY_LINK_CLASS} inline-flex min-h-11 items-center sm:min-h-0`}
              >
                Review delivery activity
              </A>
              <Show when={warningInBanner()}>
                <details class="min-w-0 open:w-full">
                  <summary class="w-fit cursor-pointer rounded-xs py-3.5 focus-visible:ring-2 focus-visible:ring-blue-500 sm:py-1">
                    Warning details
                  </summary>
                  <p class="text-sm text-base-content wrap-break-word">{props.alert.message}</p>
                  <Show when={warningDispatch() && deliveryLine()}>
                    {(line) => <p title={deliveryDiagnosis()?.message}>{line().label}</p>}
                  </Show>
                </details>
              </Show>
            </div>
          </Show>
          <Show when={systemAlertType() === 'deadman-delivery' && canOpenAlertConfig()}>
            <p class="mt-1 text-xs text-muted">
              <A href={EXTERNAL_WATCHDOG_URL} class={RECOVERY_LINK_CLASS}>
                Open external watchdog
              </A>{' '}
              to check the configured ping URL, recent delivery errors, and heartbeat status.
            </p>
          </Show>
          <Show
            when={
              systemAlertType() === 'deadman-interruption' || systemAlertType() === 'deadman-state'
            }
          >
            <p class="mt-1 text-xs text-muted">
              <Show
                when={canOpenAlertConfig()}
                fallback={
                  <A href={MONITORING_RECOVERY_URL} class={RECOVERY_LINK_CLASS}>
                    Check monitoring recovery steps
                  </A>
                }
              >
                <A href={EXTERNAL_WATCHDOG_URL} class={RECOVERY_LINK_CLASS}>
                  Open external watchdog
                </A>{' '}
                or{' '}
                <A href={MONITORING_RECOVERY_URL} class={RECOVERY_LINK_CLASS}>
                  check monitoring recovery steps
                </A>
              </Show>
              .
            </p>
          </Show>
          <Show when={systemAlertType() === 'backup-evaluation'}>
            <p class="mt-1 text-xs text-muted">
              <A href={buildProxmoxPath('backups')} class={RECOVERY_LINK_CLASS}>
                Open Proxmox Backups
              </A>{' '}
              to inspect backup source health and stale or unreadable stores.
            </p>
          </Show>
          <Show when={systemAlertType() === 'metrics-persistence'}>
            <p class="mt-1 text-xs text-muted">
              <A href={METRICS_PERSISTENCE_RECOVERY_URL} class={RECOVERY_LINK_CLASS}>
                Check metrics storage health
              </A>{' '}
              to inspect stalled writes and server storage guidance.
            </p>
          </Show>
          <Show when={isProxmoxReplicationAlert()}>
            <div class="mt-1 flex flex-wrap items-center gap-x-1 gap-y-0.5 text-xs text-muted">
              <A
                href={buildProxmoxPath('replication')}
                class={`${RECOVERY_LINK_CLASS} inline-flex min-h-11 items-center sm:min-h-0`}
              >
                Open Proxmox Replication
              </A>
              <span>
                {replicationJobId()
                  ? `to inspect job ${replicationJobId()}, its schedule, and sync history.`
                  : 'to inspect replication schedules, routes, and sync history.'}
              </span>
            </div>
          </Show>
          <Show when={hasMetaLine()}>
            <div class="flex flex-wrap items-center gap-x-3 gap-y-0.5 mt-0.5">
              <Show when={extraAlertLevel()}>
                {(level) => <span class="text-xs text-muted">Alert level {level()}</span>}
              </Show>
              <Show when={deliveryStatusLine()}>
                <span
                  class={
                    deliveryStatusLine()?.tone === 'attention'
                      ? 'text-xs text-amber-700 dark:text-amber-300'
                      : 'text-xs text-muted'
                  }
                  title={deliveryDiagnosis()?.message}
                >
                  {deliveryStatusLine()?.label}
                </span>
              </Show>
              <Show when={snoozedUntil()}>
                {(expires) => (
                  <time dateTime={expires().raw} class="text-xs text-blue-700 dark:text-blue-300">
                    {t('alerts.overview.snoozedUntil', { until: expires().formatted })}
                  </time>
                )}
              </Show>
            </div>
          </Show>
          <div class="mt-2 flex flex-wrap items-center gap-1.5">
            <Show when={canWriteMonitoring()}>{snoozeAction()}</Show>
            <InvestigateAlertButton alert={props.alert} variant="text" size="sm" />
            <button
              type="button"
              class="min-h-11 px-3 py-1.5 text-xs font-medium border rounded-md transition-all bg-surface text-base-content border-border hover:bg-surface-hover focus:outline-hidden focus-visible:ring-2 focus-visible:ring-blue-500 sm:min-h-0"
              aria-expanded={timelineOpen()}
              onClick={() => {
                void props.timelineState.toggleIncidentTimeline(
                  alertKey(),
                  alertKey(),
                  props.alert.startTime,
                );
              }}
            >
              {getAlertOverviewTimelineActionLabel(timelineOpen())}
            </button>
            <Show when={canWriteMonitoring()}>
              <AlertRemoveDockerHostAction alert={props.alert} />
              <Show when={hasResource()}>
                <ResourceMonitoringPolicyAction
                  resourceId={props.alert.resourceId}
                  resourceName={props.alert.resourceName || props.alert.resourceId}
                  resourceType={resourceTypeForPolicy()}
                  platformType={platformTypeForPolicy()}
                  onPolicyApplied={() => props.state.refreshDeliveryDiagnoses?.()}
                />
              </Show>
            </Show>
          </div>
          <Show when={timelineOpen()}>
            <div class="mt-3 border-t border-border pt-3">
              <IncidentTimelinePanel
                loading={() => props.timelineState.incidentLoading()[alertKey()]}
                error={() => props.timelineState.incidentErrors()[alertKey()]}
                timeline={() => props.timelineState.incidentTimelines()[alertKey()]}
                filters={props.timelineState.eventFilters}
                setFilters={props.timelineState.setEventFilters}
                filterVariant="panel"
                eventCardVariant="alt"
                noteDraft={() => props.timelineState.incidentNoteDrafts()[alertKey()] || ''}
                onNoteDraftChange={(value) =>
                  props.timelineState.setIncidentNoteDraft(alertKey(), value)
                }
                noteSaving={() => props.timelineState.incidentNoteSaving().has(alertKey())}
                onSaveNote={() => {
                  void props.timelineState.saveIncidentNote(
                    alertKey(),
                    alertKey(),
                    props.alert.startTime,
                  );
                }}
                onRetry={() => {
                  void props.timelineState.loadIncidentTimeline(
                    alertKey(),
                    alertKey(),
                    props.alert.startTime,
                  );
                }}
              />
            </div>
          </Show>
        </div>
      </Show>
    </div>
  );
}
