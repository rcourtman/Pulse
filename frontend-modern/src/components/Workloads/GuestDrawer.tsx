import { Component, Show, createMemo } from 'solid-js';
import ExternalLinkIcon from 'lucide-solid/icons/external-link';
import { normalizeGuestIgnoredMetrics, type GuestIgnoredMetric } from '@/api/guestMetadata';
import { getDrawerHeaderActionButtonClass } from '@/components/shared/buttonModel';
import { DrawerSubjectHeading } from '@/components/shared/DrawerSubjectHeading';
import { ObjectDrawerCollapseButton } from '@/components/shared/ObjectDrawerHeader';
import { Subtabs } from '@/components/shared/Subtabs';
import { WebInterfaceLink } from '@/components/shared/WebInterfaceLink';
import { getGuestHealthIndicator } from '@/utils/status';
import { resolveWorkloadStalePresentation } from '@/hooks/useWorkloads';
import { useRelativeTimeNow } from '@/utils/relativeTimeClock';
import {
  GUEST_DRAWER_BACKUP_PRECAUTION,
  getGuestDrawerGuestReadPrecaution,
  getGuestDrawerCurrentMetrics,
  getGuestDrawerDeferredMetrics,
  type GuestDrawerHistoryDeferredMetric,
  type GuestDrawerProps,
} from './guestDrawerModel';
import { getCanonicalWorkloadId } from '@/utils/workloads';
import { InlineNotice } from '@/components/shared/InlineNotice';
import { getShippedDocUrl } from '@/utils/docsLinks';
import { useGuestDrawerState } from './useGuestDrawerState';
import {
  createHistoryWindowControl,
  GuestDrawerHistoryRangeSelect,
} from './GuestDrawerHistoryRangeSelect';
import { GuestDrawerOverview } from './GuestDrawerOverview';
import { GuestDrawerManage } from './GuestDrawerManage';
import { PatrolTabLabel } from '@/features/patrol/PatrolTabLabel';
import { ResourcePatrolSection } from '@/features/patrol/ResourcePatrolSection';
import { patrolRoundsStore } from '@/stores/patrolRounds';
import { sessionCanExecuteAI } from '@/stores/sessionCapabilities';

const GuestDrawerContent: Component<GuestDrawerProps> = (props) => {
  const {
    activeTab,
    agentHeading,
    agentLabel,
    agentTitle,
    backupPresentation,
    diskThresholds,
    guestId,
    hasAgentInfo,
    hasFilesystemDetails,
    hasHistorySupport,
    hasNetworkInterfaces,
    hasOsInfo,
    hasWorkloadActionAgent,
    historyRange,
    historyTarget,
    ipAddresses,
    guestOsSummary,
    networkInterfaces,
    normalizedTags,
    setHistoryRange,
    showInGuestAgentInstallCue,
    switchTab,
    webInterfaceMetadataId,
    webInterfaceTargetLabel,
    workloadActionAgentTitle,
  } = useGuestDrawerState(props);
  const headingId = () => `guest-drawer-heading-${guestId()}`;
  const now = useRelativeTimeNow();
  const liveTelemetryStale = createMemo(() => {
    const stale = props.guest.telemetryStale;
    if (!stale) return null;
    return resolveWorkloadStalePresentation(stale, now());
  });
  const ignoredMetricSet = createMemo(
    () => new Set<GuestIgnoredMetric>(normalizeGuestIgnoredMetrics(props.ignoredMetrics)),
  );
  const baseCurrentMetrics = createMemo(() => getGuestDrawerCurrentMetrics(props.guest));
  const historyCurrentMetrics = createMemo(() => {
    const base = baseCurrentMetrics();
    const ignored = ignoredMetricSet();
    const current: Record<string, number | undefined> = {};
    for (const [metric, value] of Object.entries(base)) {
      if (ignored.has(metric as GuestIgnoredMetric)) continue;
      current[metric] = value;
    }
    if (!props.guest.telemetryStale) return current;
    return props.guest.disksFromAgent && current.disk !== undefined ? { disk: current.disk } : {};
  });
  const historyDeferredMetrics = createMemo(() => {
    const ignored = ignoredMetricSet();
    const deferred = getGuestDrawerDeferredMetrics(props.guest);
    const stale = liveTelemetryStale();
    const next: Record<string, GuestDrawerHistoryDeferredMetric> = { ...deferred };
    if (stale) {
      const staleMessage = stale.deferredMetricMessage;
      for (const [metric, lastKnownValue] of Object.entries(baseCurrentMetrics())) {
        if (metric === 'disk' && props.guest.disksFromAgent) continue;
        if (!next[metric] && lastKnownValue !== undefined) {
          next[metric] = { lastKnownValue, message: staleMessage };
        }
      }
    }
    for (const metric of ignored) {
      delete next[metric];
    }
    return next;
  });

  const guestReadPrecaution = createMemo(() => getGuestDrawerGuestReadPrecaution(props.guest));
  const historyWindow = createHistoryWindowControl();

  const headerIndicator = createMemo(() => {
    const poweredOff = (props.alerts ?? []).some(
      (alert) => alert.type === 'powered-off' && !alert.acknowledged,
    );
    const stale = props.guest.telemetryStale;
    const live = liveTelemetryStale();
    if (stale && live) {
      return getGuestHealthIndicator(
        { ...props.guest, telemetryStale: { ...stale, detail: live.detail } },
        props.parentNodeOnline !== false,
        poweredOff,
      );
    }
    return getGuestHealthIndicator(props.guest, props.parentNodeOnline !== false, poweredOff);
  });

  const showsPatrol = () =>
    sessionCanExecuteAI() || patrolRoundsStore.forResource(guestId()) !== undefined;

  return (
    <section class="space-y-2.5" aria-labelledby={headingId()}>
      {/* Phone rows hide the adjacent web link so names stay distinguishable;
          the drawer bar keeps the saved service one tap from the expanded row. */}
      <Subtabs
        ariaLabel="Guest drawer sections"
        listClass="sm:gap-4"
        tabClass="sm:min-h-8 sm:py-1.5 sm:text-[13px]"
        value={activeTab()}
        onChange={(value) => switchTab(value as Parameters<typeof switchTab>[0])}
        tabs={[
          { value: 'overview', label: 'Overview' },
          ...(showsPatrol() ? [{ value: 'patrol', label: <PatrolTabLabel /> }] : []),
          { value: 'manage', label: 'Manage' },
        ]}
        leading={
          <DrawerSubjectHeading
            headingId={headingId()}
            title={props.guest.name}
            statusVariant={headerIndicator().variant}
            statusLabel={headerIndicator().label}
          />
        }
        trailing={
          <Show when={activeTab() === 'overview' && hasHistorySupport() && historyTarget()}>
            <GuestDrawerHistoryRangeSelect
              range={historyRange()}
              onRangeChange={setHistoryRange}
              windowControl={historyWindow}
            />
          </Show>
        }
        actions={
          <>
            <Show when={props.customUrl?.trim()}>
              <WebInterfaceLink
                url={props.customUrl}
                ariaLabel={`Open web interface for ${props.guest.name}`}
                class={getDrawerHeaderActionButtonClass()}
              >
                <ExternalLinkIcon class="h-3.5 w-3.5" aria-hidden="true" />
                <span>Open</span>
              </WebInterfaceLink>
            </Show>
            <ObjectDrawerCollapseButton
              collapseLabel={`Collapse ${props.guest.name} details`}
              onCollapse={props.onClose}
            />
          </>
        }
      />
      <Show when={liveTelemetryStale()}>
        {(stale) => (
          <InlineNotice tone="warning" role="status" data-testid="guest-telemetry-stale-notice">
            <Show
              when={props.guest.telemetryStale?.kind === 'collection-error'}
              fallback={<p class="font-medium">Readings are stale</p>}
            >
              <p class="font-medium">Collection error</p>
            </Show>
            <p aria-live="off">{stale().detail}</p>
          </InlineNotice>
        )}
      </Show>
      <Show when={guestReadPrecaution()}>
        {(message) => (
          <InlineNotice
            tone="warning"
            role="status"
            data-testid="guest-read-precaution"
            actionHref={getShippedDocUrl('VM_DISK_MONITORING.md')}
            actionLabel="Backup safety guidance"
          >
            <p>{message()}</p>
            <p>{GUEST_DRAWER_BACKUP_PRECAUTION}</p>
          </InlineNotice>
        )}
      </Show>

      {/* Use CSS hidden instead of Show to avoid mount/unmount which causes scroll jumps.
                 overflow-anchor: none prevents browser scroll anchoring from jumping when display toggles. */}
      <div class={`[overflow-anchor:none] ${activeTab() === 'overview' ? '' : 'hidden'}`}>
        <GuestDrawerOverview
          guest={props.guest}
          guestOsSummary={guestOsSummary()}
          agentHeading={agentHeading()}
          agentLabel={agentLabel()}
          agentTitle={agentTitle()}
          hasAgentInfo={hasAgentInfo()}
          hasFilesystemDetails={hasFilesystemDetails()}
          hasNetworkInterfaces={hasNetworkInterfaces()}
          hasOsInfo={hasOsInfo()}
          ipAddresses={ipAddresses()}
          networkInterfaces={networkInterfaces()}
          nestedWorkloadContext={props.nestedWorkloadContext}
          normalizedTags={normalizedTags()}
          backupPresentation={backupPresentation()}
          diskThresholds={diskThresholds()}
          hasWorkloadActionAgent={hasWorkloadActionAgent()}
          showInGuestAgentInstallCue={showInGuestAgentInstallCue()}
          workloadActionAgentTitle={workloadActionAgentTitle()}
          parentMemoryTotal={props.parentMemoryTotal}
          memoryDisplayBasis={props.memoryDisplayBasis}
          alerts={props.alerts}
          historyTarget={hasHistorySupport() ? historyTarget() : null}
          historyRange={historyRange()}
          historyWindow={historyWindow}
          historyEnabled={activeTab() === 'overview'}
          currentMetrics={historyCurrentMetrics()}
          deferredMetrics={historyDeferredMetrics()}
          ignoredMetrics={props.ignoredMetrics}
        />
      </div>

      <Show when={activeTab() === 'patrol'}>
        <ResourcePatrolSection resourceId={guestId()} resourceName={props.guest.name} />
      </Show>

      <div class={`[overflow-anchor:none] ${activeTab() === 'manage' ? '' : 'hidden'}`}>
        <Show when={activeTab() === 'manage'}>
          <GuestDrawerManage
            guest={props.guest}
            resourceId={guestId()}
            metadataId={webInterfaceMetadataId()}
            targetLabel={webInterfaceTargetLabel()}
            customUrl={props.customUrl}
            ignoredMetrics={props.ignoredMetrics}
            onCustomUrlChange={props.onCustomUrlChange}
            onIgnoredMetricsChange={props.onIgnoredMetricsChange}
          />
        </Show>
      </div>
    </section>
  );
};

// A new canonical guest must not inherit another guest's tabs, editable forms
// or outstanding requests. Ordinary same-ID snapshots remain reactive/mounted.
export const GuestDrawer: Component<GuestDrawerProps> = (props) => (
  <Show when={getCanonicalWorkloadId(props.guest)} keyed>
    {(_guestId) => <GuestDrawerContent {...props} />}
  </Show>
);
