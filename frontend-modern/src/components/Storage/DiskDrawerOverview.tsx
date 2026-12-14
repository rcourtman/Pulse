import { Component, For, Show, Suspense, createMemo, lazy } from 'solid-js';
import type { HistoryTimeRange } from '@/api/charts';
import type { DetailSection } from '@/components/shared/DetailSectionTable';
import { DrawerAttentionSection } from '@/components/shared/DrawerAttentionSection';
import { InlineNotice } from '@/components/shared/InlineNotice';
import {
  TechnicalDetailsDisclosure,
  TechnicalDetailsSection,
} from '@/components/shared/TechnicalDetailsDisclosure';
import { DrawerExceptionList } from '@/components/Workloads/DrawerExceptionList';
import {
  getAlertStatedRowLabels,
  getDrawerChartAlerts,
  partitionDrawerExceptionRows,
} from '@/components/Workloads/drawerOverviewModel';
import {
  GUEST_DRAWER_HISTORY_DEFAULT_RANGE,
  type GuestDrawerHistoryTarget,
} from '@/components/Workloads/guestDrawerModel';
import type { HistoryWindowControl } from '@/components/Workloads/GuestDrawerHistoryRangeSelect';
import { alertTypeDisplayLabel } from '@/features/alerts/helpers';
import { getAlertAttentionCopy } from '@/features/alerts/metricAlertPresentation';
import {
  buildDiskDrawerDetailSections,
  buildDiskDrawerHealthSection,
  getDiskDrawerCurrentMetrics,
  getDiskDrawerDeferredMetrics,
  getDiskDrawerFacts,
  getDiskDrawerHistoryGroups,
  getDiskDrawerNotices,
  isDiskDrawerIOAvailable,
} from '@/features/storageBackups/diskDrawerPresentation';
import {
  PHYSICAL_DISK_POLL_FAILED,
  getPhysicalDiskStaleDetail,
  hasPhysicalDiskCollectionFailure,
  type PhysicalDiskPresentationData,
} from '@/features/storageBackups/diskPresentation';
import type { Alert } from '@/types/api';
import type { Resource } from '@/types/resource';
import { useRelativeTimeNow } from '@/utils/relativeTimeClock';
import { resolvePhysicalDiskHistoryResourceId } from './diskResourceUtils';

// Loaded once a disk drawer opens, so the Storage table chunk does not carry it.
const GuestDrawerHistory = lazy(() =>
  import('@/components/Workloads/GuestDrawerHistory').then(({ GuestDrawerHistory }) => ({
    default: GuestDrawerHistory,
  })),
);

interface DiskDrawerOverviewProps {
  disk: Resource;
  /** The disk's presentation, judged under its reporting machine's thresholds. */
  diskData: PhysicalDiskPresentationData;
  /** The disk's own open alerts. */
  alerts?: Alert[];
  historyRange?: HistoryTimeRange;
  onHistoryRangeChange?: (range: HistoryTimeRange) => void;
  historyWindow?: HistoryWindowControl;
  /** True while Overview is the visible tab; hidden charts do not poll. */
  historyEnabled?: boolean;
}

const cleanText = (value: string | null | undefined): string => (value || '').trim();

/**
 * The disk drawer's Overview: its alerts, what is worth checking, its
 * temperature, I/O and wear history, a facts strip, the SMART health card,
 * then identity, every SMART attribute and the I/O counters behind a closed
 * Details disclosure.
 */
export const DiskDrawerOverview: Component<DiskDrawerOverviewProps> = (props) => {
  const now = useRelativeTimeNow();

  // Snapshot replacement keeps the same coordinates; only a real change of
  // disk identity starts another history read.
  const historyResourceId = createMemo(() => resolvePhysicalDiskHistoryResourceId(props.disk));
  const historyTarget = createMemo((): GuestDrawerHistoryTarget | null => {
    const resourceId = historyResourceId();
    return resourceId ? { resourceType: 'disk', resourceId } : null;
  });
  const historyGroups = createMemo(() =>
    getDiskDrawerHistoryGroups(props.diskData, isDiskDrawerIOAvailable(props.diskData)),
  );
  const chartAlerts = createMemo(() =>
    getDrawerChartAlerts(
      props.alerts,
      historyGroups().flatMap((group) => group.series.map((series) => series.metric)),
    ),
  );

  const staleNow = () => (props.diskData.freshness === 'stale' ? now() : undefined);
  const healthSection = createMemo(() => buildDiskDrawerHealthSection(props.diskData, staleNow()));
  const detailSections = createMemo(() =>
    buildDiskDrawerDetailSections(props.diskData, props.disk),
  );
  const allSections = (): DetailSection[] => [healthSection(), ...detailSections()];
  // A warning or danger fact moves in front; it is not repeated where it
  // lives. A fact one of the disk's own alerts already states stays put, so
  // the alert above is not restated beneath it.
  const inventory = createMemo(() =>
    partitionDrawerExceptionRows(allSections(), getAlertStatedRowLabels(props.alerts ?? [])),
  );
  const exceptionRows = () => inventory().lifted;
  const frontSections = createMemo(() =>
    inventory().details.filter((section) => section.testId === healthSection().testId),
  );
  const remainingDetailSections = createMemo(() =>
    inventory().details.filter((section) => section.testId !== healthSection().testId),
  );
  const notices = createMemo(() => getDiskDrawerNotices(props.diskData));
  const facts = createMemo(() => getDiskDrawerFacts(props.diskData, props.disk));
  const isCollectionFailure = () => hasPhysicalDiskCollectionFailure(props.diskData);
  const staleDetail = createMemo(() => {
    const raw = getPhysicalDiskStaleDetail(props.diskData, staleNow());
    const prefix = `${PHYSICAL_DISK_POLL_FAILED}. `;
    const detail = isCollectionFailure() && raw.startsWith(prefix) ? raw.slice(prefix.length) : raw;
    return detail && !/[.!?]$/.test(detail) ? `${detail}.` : detail;
  });

  const attentionItems = createMemo(() =>
    (props.alerts ?? []).map((alert) => ({
      id: alert.id,
      ...getAlertAttentionCopy(alert, now),
      subject: cleanText(alert.resourceName) || props.diskData.model || props.disk.name,
      metric: alertTypeDisplayLabel(alert.type),
      severity: alert.level,
      acknowledged: alert.acknowledged,
    })),
  );

  return (
    <div class="space-y-2.5" data-testid="disk-drawer-overview">
      <DrawerAttentionSection
        items={attentionItems()}
        drawerSubject={props.diskData.model || props.disk.name}
      />

      <Show when={props.diskData.freshness === 'stale'}>
        <div data-testid="disk-drawer-stale-notice">
          <InlineNotice tone="warning" role="status">
            <span class="font-medium">
              {isCollectionFailure() ? `${PHYSICAL_DISK_POLL_FAILED}.` : 'Stale data.'}
            </span>{' '}
            <span aria-live="off">{staleDetail()}</span> Health, temperature, and{' '}
            <span>
              SMART readings reflect the last report received and may no longer be current.
            </span>
          </InlineNotice>
        </div>
      </Show>

      <DrawerExceptionList
        testId="disk-drawer-exceptions"
        rows={exceptionRows()}
        coveredMessages={attentionItems().map((item) => item.message)}
      />

      {/* What the collector could not read says so once, above the charts it
          affects, rather than as an empty chart. */}
      <Show when={notices().length > 0}>
        <div data-testid="disk-drawer-notices" role="status" class="space-y-0.5 text-xs text-muted">
          <For each={notices()}>{(message) => <p>{message}</p>}</For>
        </div>
      </Show>

      <Show
        when={historyTarget()}
        fallback={
          <p data-testid="disk-drawer-history-unavailable" class="text-xs text-muted">
            History is unavailable until Pulse can resolve a stable identity for this disk.
          </p>
        }
      >
        <Suspense fallback={<div class="h-48" aria-hidden="true" />}>
          <GuestDrawerHistory
            target={historyTarget()}
            range={props.historyRange ?? GUEST_DRAWER_HISTORY_DEFAULT_RANGE}
            onRangeChange={props.onHistoryRangeChange}
            windowControl={props.historyWindow}
            enabled={props.historyEnabled ?? true}
            liveReadingsAvailable={props.diskData.freshness !== 'stale'}
            groups={historyGroups()}
            currentMetrics={getDiskDrawerCurrentMetrics(props.diskData)}
            deferredMetrics={getDiskDrawerDeferredMetrics(props.diskData, staleNow())}
            alerts={chartAlerts()}
          />
        </Suspense>
      </Show>

      <Show when={facts().length > 0}>
        <div
          data-testid="disk-drawer-facts"
          class="flex flex-wrap items-center gap-x-4 gap-y-1 text-xs text-muted"
        >
          <For each={facts()}>
            {(fact) => <span class="max-w-full whitespace-normal wrap-anywhere">{fact}</span>}
          </For>
        </div>
      </Show>

      <Show when={frontSections().length > 0}>
        <TechnicalDetailsSection dataTestId="disk-drawer-health-card" sections={frontSections()} />
      </Show>

      <Show when={remainingDetailSections().length > 0}>
        <TechnicalDetailsDisclosure
          dataTestId="disk-technical-details"
          title="Details"
          keepMounted
          subtitle={remainingDetailSections()
            .map((section) => section.label.toLowerCase())
            .join(', ')}
          class="border-t border-border pt-2"
          contentClass="mt-2"
          sections={remainingDetailSections()}
        />
      </Show>
    </div>
  );
};
