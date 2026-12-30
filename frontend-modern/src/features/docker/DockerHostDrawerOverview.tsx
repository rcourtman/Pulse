import { For, Show, Suspense, createMemo, lazy } from 'solid-js';

import {
  buildDrawerDiskListItems,
  type DrawerDiskListItem,
} from '@/components/Workloads/DrawerDiskListCard';
import { AvailabilityProbeStatusCards } from '@/components/Infrastructure/AvailabilityProbeStatusCard';
import { Button } from '@/components/shared/Button';
import { InfoCardFrame, InfoCardKeyValueRow } from '@/components/shared/InfoCardFrame';
import { InlineNotice } from '@/components/shared/InlineNotice';
import { TechnicalDetailsDisclosure } from '@/components/shared/TechnicalDetailsDisclosure';
import { DrawerExceptionList } from '@/components/Workloads/DrawerExceptionList';
import { DrawerAttentionSection } from '@/components/shared/DrawerAttentionSection';
import {
  DetailSectionTable,
  compactDetailRows,
  compactDetailSections,
  makeDetailRow,
  type DetailRow,
  type DetailValueTone,
} from '@/components/shared/DetailSectionTable';
import { useResourceDetailDrawerDockerActionsState } from '@/components/Infrastructure/useResourceDetailDrawerDockerActionsState';
import { useWebSocket } from '@/contexts/appRuntime';
import { getResourceStaleness } from '@/features/platformPage/resourceStaleness';
import { hostOverrideIdCandidates } from '@/features/alerts/alertOverridesModel';
import { alertTypeDisplayLabel } from '@/features/alerts/helpers';
import { getAlertAttentionCopy } from '@/features/alerts/metricAlertPresentation';
import { areSystemSettingsLoaded, shouldHideDockerUpdateActions } from '@/stores/systemSettings';
import { useAlertsActivation } from '@/stores/alertsActivation';
import { presentationPolicyIsReadOnly } from '@/stores/sessionPresentationPolicy';
import { sessionCanManageDocker } from '@/stores/sessionSettingsCapabilities';
import type { Disk } from '@/types/api';
import type { Resource } from '@/types/resource';
import { resolveHostFilesystemDiskThresholds } from '@/utils/resourceThresholds';
import { getAlertsForUnifiedResource, getOwnAlertsForUnifiedResource } from '@/utils/alerts';
import {
  formatBytes,
  formatRelativeTime,
  formatObservedSpeed,
  normalizeDiskArray,
} from '@/utils/format';
import { formatTemperature, getTemperatureTextClass } from '@/utils/temperature';
import { useRelativeTimeNow } from '@/utils/relativeTimeClock';
import { getSimpleStatusIndicator } from '@/utils/status';
import type { HistoryTimeRange } from '@/api/charts';
import {
  getAlertStatedRowLabels,
  getDrawerChartAlerts,
  isDrawerAvailabilityHealthy,
  partitionDrawerExceptionRows,
} from '@/components/Workloads/drawerOverviewModel';
import {
  GUEST_DRAWER_HISTORY_DEFAULT_RANGE,
  type GuestDrawerHistoryGroupConfig,
  type GuestDrawerHistoryTarget,
} from '@/components/Workloads/guestDrawerModel';
import type { HistoryWindowControl } from '@/components/Workloads/GuestDrawerHistoryRangeSelect';
import { DockerStaleReadingsNotice } from './DockerNativeTableShared';
import { getDockerStaleNotice } from './dockerPageModel';

// Loaded once a host drawer opens, so the Docker table chunk does not carry it.
const GuestDrawerHistory = lazy(() =>
  import('@/components/Workloads/GuestDrawerHistory').then(({ GuestDrawerHistory }) => ({
    default: GuestDrawerHistory,
  })),
);

interface DockerHostDrawerOverviewProps {
  host: Resource;
  historyTarget?: GuestDrawerHistoryTarget | null;
  historyRange?: HistoryTimeRange;
  onHistoryRangeChange?: (range: HistoryTimeRange) => void;
  historyWindow?: HistoryWindowControl;
  historyGroups?: GuestDrawerHistoryGroupConfig[];
  /** Live readings the charts show before any history is stored. */
  currentMetrics?: Record<string, number | undefined>;
  /** True while Overview is the visible tab; hidden charts do not poll. */
  historyEnabled?: boolean;
}

interface DockerOverviewRow {
  label: string;
  value: string;
  valueClass?: string;
  title?: string;
}

type DockerHostCommandMeta = {
  type?: string;
  status?: string;
  message?: string;
  failureReason?: string;
};

const cleanText = (value: string | null | undefined): string => {
  const trimmed = (value || '').trim();
  return trimmed && trimmed.toLowerCase() !== 'unknown' ? trimmed : '';
};

const stripAgentPrefix = (value: string): string =>
  value.startsWith('agent:') ? value.slice('agent:'.length) : value;

const titleCase = (value: string): string =>
  value.length === 0 ? value : value.charAt(0).toUpperCase() + value.slice(1);

const getDetailTone = (valueClass: string | undefined): DetailValueTone => {
  if (valueClass?.includes('red') || valueClass?.includes('rose')) return 'danger';
  if (valueClass?.includes('yellow') || valueClass?.includes('amber')) return 'warning';
  if (valueClass?.includes('green') || valueClass?.includes('emerald')) return 'success';
  if (valueClass?.includes('blue') || valueClass?.includes('cyan')) return 'accent';
  return 'default';
};

const toDetailRows = (rows: DockerOverviewRow[]): DetailRow[] =>
  compactDetailRows(
    rows.map((row) =>
      // Details is where a reader goes for the full value; wrap rather than
      // cut it off behind an ellipsis and a hover-only title.
      makeDetailRow(row.label, row.value, {
        title: row.title,
        tone: getDetailTone(row.valueClass),
        wrap: true,
      }),
    ),
  );

/**
 * The host's container update controls for Manage, built like the other
 * Manage sections: a titled card, key facts, then its actions.
 */
export function DockerHostDrawerManagement(props: { host: Resource }) {
  const now = useRelativeTimeNow();
  const docker = () => props.host.docker;
  const hostSourceId = createMemo(() => cleanText(docker()?.hostSourceId) || null);
  const summaryOnly = createMemo(
    () => cleanText(docker()?.collectionMode) === 'typed-helper-summary',
  );
  const updatesAvailable = createMemo(() => docker()?.updatesAvailableCount ?? 0);
  const hostCommand = createMemo(() => docker()?.command as DockerHostCommandMeta | undefined);
  const hostCommandStatus = createMemo(() => cleanText(hostCommand()?.status).toLowerCase());
  const hostCommandActive = createMemo(() =>
    ['queued', 'dispatched', 'acknowledged', 'in_progress'].includes(hostCommandStatus()),
  );
  const hostCommandFailed = createMemo(() =>
    ['failed', 'error', 'timed_out', 'timeout', 'expired'].includes(hostCommandStatus()),
  );
  const hostCommandCompleted = createMemo(() =>
    ['completed', 'succeeded', 'success'].includes(hostCommandStatus()),
  );
  const hostCommandStatusClass = createMemo(() => {
    if (hostCommandFailed()) return 'font-medium text-red-700 dark:text-red-300';
    if (hostCommandActive()) return 'font-medium text-sky-700 dark:text-sky-300';
    if (hostCommandCompleted()) return 'font-medium text-emerald-700 dark:text-emerald-300';
    return undefined;
  });
  const hostCommandFailureReason = createMemo(() => {
    const reason = cleanText(hostCommand()?.failureReason);
    if (reason) return reason;
    return hostCommandFailed() ? cleanText(hostCommand()?.message) : '';
  });
  const hostCommandNote = createMemo(() => {
    if (hostCommandFailureReason()) return '';
    return cleanText(hostCommand()?.message);
  });
  const updateActions = useResourceDetailDrawerDockerActionsState({
    dockerHostSourceId: hostSourceId,
  });
  const updateActionsLoading = () => !areSystemSettingsLoaded();
  const updatesHidden = () => shouldHideDockerUpdateActions();
  // POST /api/agents/docker/runtimes/{id}/check-updates requires RequireOrgAdmin + docker:manage.
  const canManageDocker = () => !presentationPolicyIsReadOnly() && sessionCanManageDocker();
  const checkedAt = () => cleanText(docker()?.updatesLastCheckedAt);
  const checkedAtMillis = createMemo(() => {
    const parsed = Date.parse(checkedAt());
    return Number.isFinite(parsed) && parsed > 0 ? parsed : null;
  });

  return (
    <Show when={hostSourceId() && !summaryOnly()}>
      <InfoCardFrame data-testid="docker-host-management-actions">
        <h3 class="mb-2 text-[11px] font-medium uppercase tracking-wide text-base-content">
          Container updates
        </h3>
        <div class="space-y-1.5 text-[11px]">
          <InfoCardKeyValueRow label="Available" value={updatesAvailable()} />
          <Show when={checkedAtMillis()} keyed>
            {(timestamp) => (
              <InfoCardKeyValueRow
                label="Last checked"
                value={formatRelativeTime(timestamp, { now: now() })}
              />
            )}
          </Show>
          <Show when={hostCommand()?.type || hostCommand()?.status}>
            <InfoCardKeyValueRow
              label={titleCase(cleanText(hostCommand()?.type).replace(/_/g, ' ') || 'Command')}
              value={titleCase(cleanText(hostCommand()?.status).replace(/_/g, ' ') || 'unknown')}
              valueClass={hostCommandStatusClass()}
              valueTitle={hostCommand()?.failureReason || hostCommand()?.message || undefined}
            />
          </Show>
        </div>
        <Show when={hostCommandFailureReason()}>
          {(reason) => (
            <InlineNotice
              tone="danger"
              role="alert"
              class="mt-2"
              data-testid="docker-host-command-error"
            >
              <span class="wrap-break-word">{reason()}</span>
            </InlineNotice>
          )}
        </Show>
        <Show when={hostCommandNote()}>
          {(note) => (
            <p
              class="mt-1.5 text-[11px] text-muted wrap-break-word"
              data-testid="docker-host-command-message"
            >
              {note()}
            </p>
          )}
        </Show>
        <Show when={updateActions.dockerActionError()}>
          {(message) => (
            <InlineNotice tone="danger" role="alert" class="mt-2">
              {message()}
            </InlineNotice>
          )}
        </Show>
        <Show when={updateActions.dockerActionNote()}>
          {(message) => (
            <InlineNotice tone="info" role="status" class="mt-2">
              {message()}
            </InlineNotice>
          )}
        </Show>
        <Show when={canManageDocker()}>
          <div class="mt-2 flex flex-wrap items-center gap-2 border-t border-border pt-2">
            <Button
              variant="secondary"
              size="sm"
              disabled={
                updateActions.dockerActionBusy() || updateActionsLoading() || hostCommandActive()
              }
              aria-busy={updateActions.dockerActionBusy()}
              onClick={() => {
                if (!canManageDocker()) return;
                void updateActions.queueDockerUpdateCheck();
              }}
              title={updateActionsLoading() ? 'Loading settings...' : undefined}
            >
              {updateActions.dockerActionBusy() ? 'Queuing check…' : 'Check updates'}
            </Button>
          </div>
          {/* Pulse updates one container at a time, each with its own review. */}
          <Show when={updatesAvailable() > 0 && !updateActionsLoading() && !updatesHidden()}>
            <p class="mt-1.5 text-[11px] text-muted" data-testid="docker-host-update-hint">
              To update a container, select Update on its row in the Containers table.
            </p>
          </Show>
        </Show>
      </InfoCardFrame>
    </Show>
  );
}

export function DockerHostDrawerOverview(props: DockerHostDrawerOverviewProps) {
  const now = useRelativeTimeNow();
  const { activeAlerts } = useWebSocket();
  const alertsActivation = useAlertsActivation();
  const docker = () => props.host.docker;
  const agent = () => props.host.agent;
  const linkedAgentId = () => cleanText(agent()?.agentId);
  const summaryOnly = () => cleanText(docker()?.collectionMode) === 'typed-helper-summary';
  const hostAlerts = () =>
    getAlertsForUnifiedResource(props.host, activeAlerts, alertsActivation.detectionEnabled());
  // Needs attention lists the host's containers and services too; the charts
  // describe the host itself, so only its own alerts draw a trigger.
  const chartAlerts = () =>
    getDrawerChartAlerts(
      getOwnAlertsForUnifiedResource(props.host, activeAlerts, alertsActivation.detectionEnabled()),
      (props.historyGroups ?? []).flatMap((group) => group.series.map((series) => series.metric)),
    );
  const diskThresholds = (disk: Disk) =>
    typeof alertsActivation.config === 'function'
      ? resolveHostFilesystemDiskThresholds(
          alertsActivation.config(),
          hostOverrideIdCandidates(props.host),
          disk,
        )
      : alertsActivation.getMetricThresholds('agent', 'disk', hostOverrideIdCandidates(props.host));
  const temperatureThresholds = createMemo(() =>
    alertsActivation.getMetricThresholds(
      'node',
      'temperature',
      hostOverrideIdCandidates(props.host),
    ),
  );

  const runtimeLabel = (): string => {
    const runtime = cleanText(docker()?.runtime) || 'Docker';
    const version = cleanText(docker()?.runtimeVersion) || cleanText(docker()?.dockerVersion);
    if (!version) return titleCase(runtime);
    return `${titleCase(runtime)} ${version}`;
  };

  const osLabel = (): string => {
    const dockerOs = cleanText(docker()?.os);
    const agentOs =
      cleanText(agent()?.osName) && cleanText(agent()?.osVersion)
        ? `${cleanText(agent()?.osName)} ${cleanText(agent()?.osVersion)}`
        : cleanText(agent()?.osName) || cleanText(agent()?.osVersion);
    return dockerOs || agentOs || '';
  };

  const memorySource = () => props.host.memory ?? agent()?.memory ?? docker()?.memory;
  const diskSource = () => props.host.disk;

  const runtimeRows = (): DockerOverviewRow[] => [
    ...(cleanText(docker()?.kernelVersion) || cleanText(agent()?.kernelVersion)
      ? [
          {
            label: 'Kernel',
            value: cleanText(docker()?.kernelVersion) || cleanText(agent()?.kernelVersion),
            title: docker()?.kernelVersion || agent()?.kernelVersion,
          } satisfies DockerOverviewRow,
        ]
      : []),
    ...(cleanText(docker()?.architecture)
      ? [
          {
            label: 'Arch',
            value: cleanText(docker()?.architecture),
          } satisfies DockerOverviewRow,
        ]
      : []),
    ...(cleanText(docker()?.agentVersion)
      ? [
          {
            label: 'Agent',
            value: cleanText(docker()?.agentVersion),
          } satisfies DockerOverviewRow,
        ]
      : []),
  ];

  const memoryRows = (): DockerOverviewRow[] => {
    const memory = memorySource();
    if (!memory) return [];
    const rows: DockerOverviewRow[] = [];
    if ('usageUnavailable' in memory && memory.usageUnavailable === true) {
      rows.push({ label: 'Usage', value: 'Unavailable', valueClass: 'text-muted' });
      if (typeof memory.total === 'number' && memory.total > 0) {
        rows.push({ label: 'Total', value: formatBytes(memory.total) });
      }
    } else if (typeof memory.total === 'number' && memory.total > 0) {
      rows.push({ label: 'Total', value: formatBytes(memory.total) });
      if (typeof memory.free === 'number') {
        rows.push({ label: 'Free', value: formatBytes(memory.free) });
      }
    }
    return rows;
  };

  const storageRows = (): DockerOverviewRow[] => {
    const disk = diskSource();
    if (!disk) return [];
    const rows: DockerOverviewRow[] = [];
    if (typeof disk.total === 'number' && disk.total > 0) {
      rows.push({ label: 'Total', value: formatBytes(disk.total) });
      if (typeof disk.free === 'number') {
        rows.push({ label: 'Free', value: formatBytes(disk.free) });
      }
    }
    return rows;
  };

  const telemetryRows = (): DockerOverviewRow[] => {
    const rows: DockerOverviewRow[] = [];
    const withheldReason = liveReadingsWithheld();
    const temperature = props.host.temperature ?? docker()?.temperature;
    if (typeof temperature === 'number' && temperature > 0) {
      rows.push({
        label: 'CPU temp',
        value: formatTemperature(temperature),
        valueClass: withheldReason
          ? undefined
          : getTemperatureTextClass(temperature, temperatureThresholds()),
        title: withheldReason ? (staleNotice()?.detail ?? withheldReason) : undefined,
      });
    }
    if (
      typeof props.host.network?.rxBytes === 'number' ||
      typeof props.host.network?.txBytes === 'number'
    ) {
      rows.push({
        label: 'Network I/O',
        value: `${formatObservedSpeed(props.host.network?.rxBytes)} / ${formatObservedSpeed(props.host.network?.txBytes)}`,
      });
    }
    if (
      typeof props.host.diskIO?.readRate === 'number' ||
      typeof props.host.diskIO?.writeRate === 'number'
    ) {
      rows.push({
        label: 'Disk I/O',
        value: `${formatObservedSpeed(props.host.diskIO?.readRate)} / ${formatObservedSpeed(props.host.diskIO?.writeRate)}`,
      });
    }
    return rows;
  };

  const perDiskItems = (): DrawerDiskListItem[] => {
    const disks = normalizeDiskArray(agent()?.disks) ?? [];
    if (disks.length < 2) return [];
    return buildDrawerDiskListItems(disks, diskThresholds);
  };

  const technicalSections = () =>
    compactDetailSections([
      { label: 'Runtime', rows: toDetailRows(runtimeRows()) },
      { label: 'Memory', rows: toDetailRows(memoryRows()) },
      {
        label: 'Storage',
        rows:
          perDiskItems().length > 0
            ? compactDetailRows(
                perDiskItems().map((disk) =>
                  makeDetailRow(disk.label, disk.usageText, {
                    title: disk.device ? `${disk.label} · ${disk.device}` : disk.label,
                    tone: disk.percent === null ? 'muted' : getDetailTone(disk.textClass),
                    wrap: true,
                  }),
                ),
              )
            : toDetailRows(storageRows()),
      },
      { label: 'Telemetry', rows: toDetailRows(telemetryRows()) },
    ]);

  const hostStatus = createMemo(() => getSimpleStatusIndicator(props.host.status));
  const staleNotice = createMemo(() => getDockerStaleNotice(props.host, now()));

  const overviewSections = () => {
    const swarm = cleanText(docker()?.swarm?.localState);
    const status = hostStatus();
    return compactDetailSections([
      {
        label: 'Operator context',
        rows: compactDetailRows([
          // A host that is not reporting says so in front of the charts.
          status.variant === 'danger'
            ? makeDetailRow(
                'Observed state',
                props.host.lastSeen
                  ? `${status.label} · last seen ${formatRelativeTime(props.host.lastSeen, { now: now() })}`
                  : status.label,
                { tone: 'danger' },
              )
            : null,
          makeDetailRow('Runtime', runtimeLabel(), { wrap: true }),
          makeDetailRow('System', osLabel(), { wrap: true }),
          makeDetailRow(
            'Pulse coverage',
            linkedAgentId() ? `Agent ${stripAgentPrefix(linkedAgentId())}` : 'Direct API',
            { wrap: true },
          ),
          typeof docker()?.updatesAvailableCount === 'number' &&
          (docker()?.updatesAvailableCount ?? 0) > 0
            ? makeDetailRow('Updates', `${docker()?.updatesAvailableCount} available`, {
                tone: 'warning',
              })
            : null,
          makeDetailRow('Swarm', swarm ? titleCase(swarm) : null),
        ]),
      },
    ]);
  };

  // Inventory follows the Proxmox drawers: anything wrong is lifted in front,
  // one facts line adds what the row does not say, and the rest waits under a
  // closed Details section rather than as five equal-weight cards.
  const inventorySections = () => [...overviewSections(), ...technicalSections()];
  const inventory = () =>
    partitionDrawerExceptionRows(
      inventorySections(),
      getAlertStatedRowLabels(
        getOwnAlertsForUnifiedResource(
          props.host,
          activeAlerts,
          alertsActivation.detectionEnabled(),
        ),
      ),
    );
  const exceptionRows = () => inventory().lifted;
  const detailSections = () => inventory().details;
  // The table withholds readings from an offline host and dims a stale one;
  // the charts do the same instead of presenting the last numbers as live.
  const liveReadingsWithheld = (): string | null => {
    const status = hostStatus();
    if (status.variant === 'danger') {
      return `Docker host is ${status.label.toLowerCase()}. Showing its history only.`;
    }
    const notice = staleNotice();
    if (!notice) return null;
    if (notice.kind === 'collection-error' || notice.detail.startsWith('Docker collection error')) {
      return 'Docker collection error. Showing its history only.';
    }
    if (notice.age) {
      return `No report for ${notice.age}. Showing its history only.`;
    }
    const stale = getResourceStaleness(props.host);
    if (stale) return `${stale.label}. Showing its history only.`;
    return 'No recent report. Showing its history only.';
  };
  const liveMetrics = () => (liveReadingsWithheld() ? undefined : props.currentMetrics);
  const sizeFact = (
    source: { total?: number; used?: number; free?: number } | undefined,
    label: string,
  ): string => {
    const total = source?.total ?? 0;
    if (!(total > 0)) return '';
    if (source && 'usageUnavailable' in source && source.usageUnavailable === true) {
      return `${formatBytes(total)} ${label}`;
    }
    const used =
      typeof source?.used === 'number'
        ? source.used
        : typeof source?.free === 'number'
          ? total - source.free
          : undefined;
    const observation = (source as { observation?: { state?: string } } | undefined)?.observation;
    const current = !observation || observation.state === 'current';
    const reporting =
      (props.host.status === 'online' || props.host.status === 'running') &&
      !liveReadingsWithheld();
    return reporting && current && typeof used === 'number' && used >= 0
      ? `${formatBytes(used)} of ${formatBytes(total)} ${label}`
      : `${formatBytes(total)} ${label}`;
  };
  const availabilityChecks = () => [
    ...(props.host.availability ? [props.host.availability] : []),
    ...(props.host.availabilityChecks ?? []),
  ];
  const availabilityHealthy = () =>
    availabilityChecks().length > 0 &&
    availabilityChecks().every((check) => isDrawerAvailabilityHealthy(check, now()));
  const facts = () => {
    const system = osLabel();
    // The row already states the engine version; the facts add what it lacks.
    return [
      // A bare "linux" from the engine adds nothing; a named OS does.
      system && system.toLowerCase() !== 'linux' ? system : '',
      sizeFact(memorySource(), 'RAM'),
      sizeFact(diskSource(), 'disk'),
      availabilityHealthy() ? 'Availability checks passing' : '',
    ].filter(Boolean);
  };
  const attentionItems = () => [
    ...(summaryOnly()
      ? [
          {
            id: `${props.host.id}:typed-helper-summary`,
            subject: 'Reduced container coverage',
            message:
              'The typed helper reports container summaries only. Stats, secondary inventory, update checks, and lifecycle actions are unavailable.',
            severity: 'warning' as const,
          },
        ]
      : []),
    ...hostAlerts().map((alert) => ({
      id: alert.id,
      ...getAlertAttentionCopy(alert, now),
      subject: cleanText(alert.resourceName) || props.host.displayName || props.host.name,
      metric: alertTypeDisplayLabel(alert.type),
      severity: alert.level,
      acknowledged: alert.acknowledged,
    })),
  ];

  return (
    <div class="space-y-2.5">
      <DockerStaleReadingsNotice notice={staleNotice()} />
      <DrawerAttentionSection
        items={attentionItems()}
        drawerSubject={props.host.displayName || props.host.name}
      />
      <DrawerExceptionList
        testId="docker-host-drawer-exceptions"
        rows={exceptionRows()}
        coveredMessages={attentionItems().map((item) => item.message)}
      />
      <Show when={props.historyTarget}>
        <Show when={liveReadingsWithheld()}>
          {(message) => (
            <p data-testid="docker-host-drawer-readings-withheld" class="text-xs text-muted">
              {message()}
            </p>
          )}
        </Show>
        <Suspense fallback={<div class="h-48" aria-hidden="true" />}>
          <GuestDrawerHistory
            target={props.historyTarget ?? null}
            range={props.historyRange ?? GUEST_DRAWER_HISTORY_DEFAULT_RANGE}
            onRangeChange={props.onHistoryRangeChange}
            windowControl={props.historyWindow}
            enabled={props.historyEnabled ?? true}
            liveReadingsAvailable={!liveReadingsWithheld()}
            groups={props.historyGroups}
            currentMetrics={liveMetrics()}
            alerts={chartAlerts()}
          />
        </Suspense>
      </Show>
      {/* A failing check stays in front, after the charts as in every drawer. */}
      <Show when={availabilityChecks().length > 0 && !availabilityHealthy()}>
        <div class="max-w-sm">
          <AvailabilityProbeStatusCards
            availability={props.host.availability}
            checks={props.host.availabilityChecks}
          />
        </div>
      </Show>
      <Show when={facts().length > 0}>
        <div
          data-testid="docker-host-drawer-facts"
          class="flex flex-wrap items-center gap-x-4 gap-y-1 text-xs text-muted"
        >
          <For each={facts()}>
            {(fact) => <span class="max-w-full whitespace-normal wrap-anywhere">{fact}</span>}
          </For>
        </div>
      </Show>
      <Show when={detailSections().length > 0 || availabilityHealthy()}>
        <TechnicalDetailsDisclosure
          dataTestId="docker-host-technical-details"
          title="Details"
          keepMounted
          subtitle={[
            ...detailSections().map((section) => section.label.toLowerCase()),
            availabilityHealthy() ? 'availability checks' : '',
          ]
            .filter(Boolean)
            .join(', ')}
          class="border-t border-border pt-2"
          contentClass="mt-2 space-y-3"
        >
          <DetailSectionTable
            sections={detailSections()}
            dataTestId="docker-host-technical-sections"
          />
          <Show when={availabilityHealthy()}>
            <div class="max-w-sm">
              <AvailabilityProbeStatusCards
                availability={props.host.availability}
                checks={props.host.availabilityChecks}
              />
            </div>
          </Show>
        </TechnicalDetailsDisclosure>
      </Show>
    </div>
  );
}
