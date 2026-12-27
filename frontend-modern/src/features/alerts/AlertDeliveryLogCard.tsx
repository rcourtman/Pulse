import { createEffect, createMemo, createSignal, createUniqueId, For, Show } from 'solid-js';
import ChevronRightIcon from 'lucide-solid/icons/chevron-right';
import RefreshCwIcon from 'lucide-solid/icons/refresh-cw';

import type {
  NotificationDeliveryLog,
  NotificationDeliveryLogEntry,
  Webhook,
} from '@/api/notifications';
import { Card } from '@/components/shared/Card';
import { HelpNote } from '@/components/shared/HelpNote';
import type { AlertEvent } from '@/types/api';
import {
  compareDeliveryFailureClasses,
  getAlertDeliveryLogFailureClassGuidance,
  getAlertDeliveryLogFailureClassLabel,
  getAlertDeliveryLogNextStep,
  getAlertDeliveryLogOutcomeLabel,
  getAlertDestinationsDeliveryLogDescription,
  getAlertDestinationsDeliveryLogHelp,
  getAlertDestinationsDeliveryLogEmpty,
  getAlertDestinationsDeliveryLogTitle,
  getAlertDestinationsDeliveryLogUnavailable,
  getAlertDestinationsDeliveryLogLoading,
  getAlertDestinationsHeldEventsLoading,
  getAlertDestinationsHeldEventsUnavailable,
  getAlertDestinationsDeliveryRefreshLabel,
  isDeliveryFailureClassNotRetried,
} from '@/utils/alertDestinationsPresentation';
import { formatRelativeTime } from '@/utils/format';
import { useRelativeTimeNow } from '@/utils/relativeTimeClock';

import { describeAlertEventReason } from './deliveryDiagnosisPresentation';
import { alertTypeDisplayLabel } from './helpers';

export interface DeliveryLogDestinationTarget {
  type: 'email' | 'apprise' | 'webhook';
  sectionId: 'email-notifications' | 'apprise-notifications' | 'webhook-notifications';
  webhookId?: string;
}

interface ResolvedDeliveryLogDestination {
  key: string;
  label: string;
  filterLabel: string;
  status: 'active' | 'disabled' | 'removed' | 'unknown';
  target: DeliveryLogDestinationTarget | null;
}

interface AlertDeliveryLogCardProps {
  log: NotificationDeliveryLog | null;
  unavailable: boolean;
  refreshing: boolean;
  onRefresh: () => void;
  webhooks: Webhook[];
  heldEvents?: AlertEvent[];
  heldEventsUnavailable?: boolean;
  refreshingHeldEvents?: boolean;
  selectedFailureClass?: string | null;
  onSelectFailureClass?: (failureClass: string | null) => void;
  destinationsAvailable?: boolean;
  emailEnabled?: boolean;
  appriseEnabled?: boolean;
  showFailureCauseGuidance?: boolean;
  onJumpToDestination?: (target: DeliveryLogDestinationTarget) => void;
}

type DeliveryLogRow =
  | { kind: 'attempt'; timestamp: string; entry: NotificationDeliveryLogEntry }
  | { kind: 'held'; timestamp: string; event: AlertEvent };

type DeliveryLogFilter = 'all' | 'problems' | 'held' | 'sent' | 'cancelled';

const DELIVERY_LOG_FILTER_IDS: readonly DeliveryLogFilter[] = [
  'all',
  'problems',
  'held',
  'sent',
  'cancelled',
];

const DELIVERY_LOG_FILTER_LABELS: Record<DeliveryLogFilter, string> = {
  all: 'All',
  problems: 'Failures & retries',
  held: 'Held & deferred',
  sent: 'Sent',
  cancelled: 'Cancelled',
};

const classifyDeliveryLogRow = (row: DeliveryLogRow): Exclude<DeliveryLogFilter, 'all'> => {
  if (row.kind === 'held') return 'held';
  if (row.entry.outcome === 'sent') return 'sent';
  if (row.entry.outcome === 'cancelled') return 'cancelled';
  return 'problems';
};

const isCurrentFailure = (entry: NotificationDeliveryLogEntry) =>
  !entry.success && entry.outcome !== 'cancelled' && !entry.followUp;

const isValidDeliveryTimestamp = (value?: string): boolean => {
  if (!value || value.trim().startsWith('0001-')) return false;
  const parsed = new Date(value);
  return !Number.isNaN(parsed.getTime()) && parsed.getUTCFullYear() > 1;
};

const formatDeliveryAbsoluteTimestamp = (value: string): string => {
  const parsed = new Date(value);
  return parsed.toLocaleString(undefined, {
    year: 'numeric',
    month: 'short',
    day: 'numeric',
    hour: '2-digit',
    minute: '2-digit',
    second: '2-digit',
  });
};

function DeliveryLogTimestamp(props: { value: string }) {
  // Log rows stay mounted between refreshes and their times never change, so
  // each rendered row reads the shared clock for its relative-age tooltip
  // without subscribing when the activity list is empty or unavailable.
  const now = useRelativeTimeNow();
  return (
    <Show
      when={isValidDeliveryTimestamp(props.value)}
      fallback={<span class="ml-auto shrink-0 text-xs text-muted">Time unavailable</span>}
    >
      <time
        class="ml-auto shrink-0 text-xs tabular-nums text-muted"
        dateTime={props.value}
        title={formatRelativeTime(props.value, { now: now() })}
      >
        {formatDeliveryAbsoluteTimestamp(props.value)}
      </time>
    </Show>
  );
}

// mergeDeliveryLogRows interleaves delivery attempts with held-notification
// events, newest first, so the activity list tells the whole story: what was
// sent, what failed, and what was deliberately not attempted and why.
export const mergeDeliveryLogRows = (
  entries: NotificationDeliveryLogEntry[],
  heldEvents: AlertEvent[],
): DeliveryLogRow[] => {
  const rows: DeliveryLogRow[] = [
    ...entries.map((entry): DeliveryLogRow => ({
      kind: 'attempt',
      timestamp: entry.timestamp,
      entry,
    })),
    ...heldEvents.map((event): DeliveryLogRow => ({
      kind: 'held',
      timestamp: event.occurredAt,
      event,
    })),
  ];
  return rows.sort((a, b) => {
    const at = new Date(a.timestamp).getTime() || 0;
    const bt = new Date(b.timestamp).getTime() || 0;
    return bt - at;
  });
};

// All-clear messages queue under the destination type plus this suffix.
const RESOLVED_TYPE_SUFFIX = '_resolved';
const isResolvedEntry = (entry: NotificationDeliveryLogEntry): boolean =>
  entry.type.endsWith(RESOLVED_TYPE_SUFFIX);

const WEBHOOK_DESTINATION_PREFIX = 'webhook:';

const outcomeBadgeClasses: Record<NotificationDeliveryLogEntry['outcome'], string> = {
  sent: 'bg-green-100 text-green-800 dark:bg-green-900/40 dark:text-green-300',
  retry: 'bg-amber-100 text-amber-800 dark:bg-amber-900/40 dark:text-amber-300',
  failed: 'bg-red-100 text-red-800 dark:bg-red-900/40 dark:text-red-300',
  dead_letter: 'bg-red-100 text-red-800 dark:bg-red-900/40 dark:text-red-300',
  cancelled: 'bg-surface-alt text-muted',
};

const resourceAndTypeLabel = (resource: string, alertType?: string): string =>
  alertType ? `${resource} (${alertTypeDisplayLabel(alertType)})` : resource;

export function AlertDeliveryLogCard(props: AlertDeliveryLogCardProps) {
  const titleId = createUniqueId();
  const [activeFilter, setActiveFilter] = createSignal<DeliveryLogFilter>('all');
  const [localFailureClass, setLocalFailureClass] = createSignal<string | null>(null);
  const [selectedDestination, setSelectedDestination] = createSignal<{
    key: string;
    label: string;
  } | null>(null);

  const selectedFailureClass = () =>
    props.selectedFailureClass !== undefined ? props.selectedFailureClass : localFailureClass();
  const selectedDestinationKey = () => selectedDestination()?.key ?? null;
  const updateSelectedFailureClass = (next: string | null) => {
    if (props.onSelectFailureClass) {
      props.onSelectFailureClass(next);
    } else {
      setLocalFailureClass(next);
    }
  };
  createEffect(() => {
    if (selectedFailureClass()) {
      setActiveFilter('problems');
    }
  });

  // Destination ids are opaque on purpose (hashes for email/apprise, config
  // ids for webhooks); only webhook ids can be resolved to a configured name.
  // When destination settings failed to load (`destinationsAvailable` false),
  // stay fail-closed: never label destinations as Disabled/Removed or link to
  // hidden editors.
  const resolveDestination = (
    entry: NotificationDeliveryLogEntry,
  ): ResolvedDeliveryLogDestination => {
    const canInspectConfig = props.destinationsAvailable === true;
    if (entry.destinationId?.startsWith(WEBHOOK_DESTINATION_PREFIX)) {
      const webhookId = entry.destinationId.slice(WEBHOOK_DESTINATION_PREFIX.length);
      const webhook = props.webhooks.find((candidate) => candidate.id === webhookId);
      if (webhook) {
        const label = webhook.name || 'Webhook';
        return {
          key: entry.destinationId,
          label,
          filterLabel: label,
          status: canInspectConfig && !webhook.enabled ? 'disabled' : 'active',
          target: canInspectConfig
            ? {
                type: 'webhook',
                sectionId: 'webhook-notifications',
                webhookId: webhook.id,
              }
            : null,
        };
      }
      if (canInspectConfig) {
        return {
          key: 'webhook:removed',
          label: 'Webhook',
          filterLabel: 'Removed webhook',
          status: 'removed',
          target: null,
        };
      }
      return {
        key: 'type:webhook',
        label: 'Webhook',
        filterLabel: 'Webhook',
        status: 'unknown',
        target: null,
      };
    }
    const type = isResolvedEntry(entry)
      ? entry.type.slice(0, -RESOLVED_TYPE_SUFFIX.length)
      : entry.type;
    switch (type) {
      case 'email':
        return {
          key: 'type:email',
          label: 'Email',
          filterLabel: 'Email',
          status: canInspectConfig && props.emailEnabled === false ? 'disabled' : 'active',
          target: canInspectConfig ? { type: 'email', sectionId: 'email-notifications' } : null,
        };
      case 'apprise':
        return {
          key: 'type:apprise',
          label: 'Apprise',
          filterLabel: 'Apprise',
          status: canInspectConfig && props.appriseEnabled === false ? 'disabled' : 'active',
          target: canInspectConfig ? { type: 'apprise', sectionId: 'apprise-notifications' } : null,
        };
      case 'webhook':
        return {
          key: 'type:webhook',
          label: 'Webhook',
          filterLabel: 'Webhook',
          status: 'unknown',
          target: canInspectConfig ? { type: 'webhook', sectionId: 'webhook-notifications' } : null,
        };
      default: {
        const label = type || 'Destination';
        return {
          key: `type:${type || 'destination'}`,
          label,
          filterLabel: label,
          status: 'unknown',
          target: null,
        };
      }
    }
  };

  const alertLabel = (entry: NotificationDeliveryLogEntry, alertId: string): string => {
    const alert = entry.alerts?.find((candidate) => candidate.id === alertId);
    return alert ? resourceAndTypeLabel(alert.resourceName, alert.type) : alertId;
  };

  const alertSummary = (entry: NotificationDeliveryLogEntry): string => {
    if (entry.alertIds.length === 0) {
      return entry.alertCount === 1 ? '1 alert' : `${entry.alertCount} alerts`;
    }
    const [first, ...rest] = entry.alertIds;
    const label = alertLabel(entry, first);
    return rest.length > 0 ? `${label} +${rest.length} more` : label;
  };

  const entries = () => (props.unavailable ? [] : (props.log?.entries ?? []));
  const completedRetentionDays = () => props.log?.completedRetentionDays ?? 7;
  const deadLetterRetentionDays = () => props.log?.deadLetterRetentionDays ?? 30;
  const rows = createMemo(() =>
    mergeDeliveryLogRows(entries(), props.heldEventsUnavailable ? [] : (props.heldEvents ?? [])),
  );
  const categoryCounts = createMemo(() => {
    const counts = { all: 0, problems: 0, held: 0, sent: 0, cancelled: 0 };
    for (const row of rows()) {
      counts.all += 1;
      counts[classifyDeliveryLogRow(row)] += 1;
    }
    return counts;
  });
  const visibleFilterIds = createMemo(() => {
    const counts = categoryCounts();
    const current = activeFilter();
    return DELIVERY_LOG_FILTER_IDS.filter((id) => id === 'all' || counts[id] > 0 || current === id);
  });
  const showFilterBar = createMemo(
    () =>
      rows().length > 0 &&
      (activeFilter() !== 'all' ||
        selectedFailureClass() !== null ||
        visibleFilterIds().length > 2),
  );
  const failureClassOptions = createMemo(() => {
    const counts = new Map<string, number>();
    for (const row of rows()) {
      if (row.kind !== 'attempt' || classifyDeliveryLogRow(row) !== 'problems') continue;
      if (!row.entry.failureClass) continue;
      counts.set(row.entry.failureClass, (counts.get(row.entry.failureClass) ?? 0) + 1);
    }
    const activeCause = selectedFailureClass();
    if (activeCause && !counts.has(activeCause)) {
      counts.set(activeCause, 0);
    }
    return Array.from(counts.entries())
      .sort(([leftKey, leftCount], [rightKey, rightCount]) =>
        compareDeliveryFailureClasses(leftKey, leftCount, rightKey, rightCount),
      )
      .map(([failureClass, count]) => ({
        failureClass,
        label: getAlertDeliveryLogFailureClassLabel(failureClass),
        count,
      }));
  });
  const showCauseFilterBar = createMemo(
    () =>
      rows().length > 0 &&
      (selectedFailureClass() !== null ||
        (activeFilter() === 'problems' && failureClassOptions().length > 1)),
  );
  const matchesStatusAndCause = (row: DeliveryLogRow): boolean => {
    const cause = selectedFailureClass();
    if (cause) {
      return (
        row.kind === 'attempt' &&
        classifyDeliveryLogRow(row) === 'problems' &&
        row.entry.failureClass === cause
      );
    }
    const filter = activeFilter();
    if (filter === 'all') return true;
    return classifyDeliveryLogRow(row) === filter;
  };
  const destinationFilterSummary = createMemo(() => {
    if (activeFilter() === 'held') {
      return { total: 0, options: [] as { key: string; label: string; count: number }[] };
    }
    const counts = new Map<string, { label: string; count: number }>();
    let total = 0;
    for (const row of rows()) {
      if (row.kind !== 'attempt' || !matchesStatusAndCause(row)) continue;
      total += 1;
      const dest = resolveDestination(row.entry);
      const existing = counts.get(dest.key);
      if (existing) {
        existing.count += 1;
      } else {
        counts.set(dest.key, { label: dest.filterLabel, count: 1 });
      }
    }
    const selected = selectedDestination();
    if (selected && !counts.has(selected.key)) {
      counts.set(selected.key, { label: selected.label, count: 0 });
    }
    const options = Array.from(counts.entries())
      .map(([key, item]) => ({ key, label: item.label, count: item.count }))
      .sort((left, right) => right.count - left.count || left.label.localeCompare(right.label));
    return { total, options };
  });
  const selectedDestinationLabel = createMemo(() => {
    const selected = selectedDestination();
    if (!selected) return null;
    return (
      destinationFilterSummary().options.find((option) => option.key === selected.key)?.label ??
      selected.label
    );
  });
  const showDestinationFilterBar = createMemo(
    () =>
      rows().length > 0 &&
      activeFilter() !== 'held' &&
      (selectedDestinationKey() !== null || destinationFilterSummary().options.length > 1),
  );
  const visibleRows = createMemo(() => {
    const destKey = selectedDestinationKey();
    return rows().filter((row) => {
      if (!matchesStatusAndCause(row)) return false;
      if (!destKey) return true;
      return row.kind === 'attempt' && resolveDestination(row.entry).key === destKey;
    });
  });
  const causeNeedingAttention = createMemo(() => {
    const cause = selectedFailureClass();
    if (!cause || props.showFailureCauseGuidance === false) return null;
    return visibleRows().some(
      (row) =>
        row.kind === 'attempt' &&
        isCurrentFailure(row.entry) &&
        resolveDestination(row.entry).status !== 'removed',
    )
      ? cause
      : null;
  });
  const emptyFilterMessage = createMemo(() => {
    const cause = selectedFailureClass();
    const destLabel = selectedDestinationLabel();
    if (cause && destLabel) {
      return `No recent delivery activity matches ${getAlertDeliveryLogFailureClassLabel(cause)} for ${destLabel}.`;
    }
    if (cause) {
      return `No recent delivery activity matches ${getAlertDeliveryLogFailureClassLabel(cause)}.`;
    }
    if (destLabel) {
      return `No recent delivery activity matches ${destLabel}.`;
    }
    return 'No delivery activity matches this filter.';
  });
  const attemptsLoading = () => props.refreshing || (!props.log && !props.unavailable);
  const confirmedEmpty = () =>
    props.log !== null &&
    !props.unavailable &&
    !attemptsLoading() &&
    !props.heldEventsUnavailable &&
    !props.refreshingHeldEvents;

  const heldResourceLabel = (event: AlertEvent): string =>
    resourceAndTypeLabel(event.resourceName || event.alertId, event.alertType);

  return (
    <Card id="notification-delivery-activity" padding="sm" class="scroll-mt-24 sm:p-4">
      <div class="flex flex-col gap-3">
        <div class="flex flex-col gap-3 sm:flex-row sm:items-start sm:justify-between">
          <div class="min-w-0">
            <h3 id={titleId} class="text-sm font-semibold text-base-content">
              {getAlertDestinationsDeliveryLogTitle()}
            </h3>
            <HelpNote
              class="mt-1 text-sm leading-6 text-muted"
              title={getAlertDestinationsDeliveryLogTitle()}
              more={getAlertDestinationsDeliveryLogHelp(
                completedRetentionDays(),
                deadLetterRetentionDays(),
              )}
            >
              {getAlertDestinationsDeliveryLogDescription()}
            </HelpNote>
          </div>
          <button
            type="button"
            class="inline-flex min-h-11 shrink-0 items-center justify-center gap-2 rounded-md border border-border bg-transparent px-3 py-1.5 text-sm font-medium text-base-content transition hover:bg-surface-hover focus-visible:outline-hidden focus-visible:ring-2 focus-visible:ring-blue-500 focus-visible:ring-offset-2 aria-disabled:cursor-not-allowed aria-disabled:opacity-50 sm:min-h-0 dark:focus-visible:ring-offset-surface"
            aria-disabled={props.refreshing}
            aria-busy={props.refreshing}
            onClick={() => {
              if (!props.refreshing) props.onRefresh();
            }}
          >
            <RefreshCwIcon
              aria-hidden="true"
              class={`h-4 w-4 ${props.refreshing ? 'animate-spin' : ''}`}
            />
            {getAlertDestinationsDeliveryRefreshLabel()}
          </button>
        </div>

        <Show when={props.unavailable}>
          <p class="text-sm text-red-800 dark:text-red-300" role="alert">
            {getAlertDestinationsDeliveryLogUnavailable()}
          </p>
        </Show>
        <Show when={props.heldEventsUnavailable}>
          <p class="text-sm text-red-800 dark:text-red-300" role="alert">
            {getAlertDestinationsHeldEventsUnavailable()}
          </p>
        </Show>
        <Show when={attemptsLoading() && entries().length === 0}>
          <p class="text-sm text-muted" role="status">
            {getAlertDestinationsDeliveryLogLoading()}
          </p>
        </Show>
        <Show when={props.refreshingHeldEvents}>
          <p class="text-sm text-muted" role="status">
            {getAlertDestinationsHeldEventsLoading()}
          </p>
        </Show>
        <Show when={showFilterBar() || showCauseFilterBar() || showDestinationFilterBar()}>
          <div class="flex flex-col gap-2">
            <Show when={showFilterBar()}>
              <div
                role="group"
                aria-label="Filter delivery activity"
                class="flex flex-wrap items-center gap-1.5"
              >
                <For each={visibleFilterIds()}>
                  {(filterId) => (
                    <button
                      type="button"
                      aria-pressed={activeFilter() === filterId}
                      onClick={() => {
                        setActiveFilter(filterId);
                        if (selectedFailureClass() !== null) {
                          updateSelectedFailureClass(null);
                        }
                        if (filterId === 'held' && selectedDestinationKey() !== null) {
                          setSelectedDestination(null);
                        }
                      }}
                      class={`inline-flex min-h-11 items-center rounded-md border px-2.5 py-1 text-xs font-medium tabular-nums transition focus-visible:outline-hidden focus-visible:ring-2 focus-visible:ring-blue-500 focus-visible:ring-offset-1 sm:min-h-0 dark:focus-visible:ring-offset-surface ${
                        activeFilter() === filterId
                          ? 'border-blue-500 bg-blue-50 text-blue-700 dark:border-blue-500/70 dark:bg-blue-950/40 dark:text-blue-300'
                          : 'border-border bg-surface text-muted hover:bg-surface-hover hover:text-base-content'
                      }`}
                    >
                      {`${DELIVERY_LOG_FILTER_LABELS[filterId]} (${categoryCounts()[filterId]})`}
                    </button>
                  )}
                </For>
              </div>
            </Show>
            <Show when={showCauseFilterBar()}>
              <div class="flex flex-col gap-1.5">
                <div
                  role="group"
                  aria-label="Filter failures by cause"
                  data-testid="delivery-log-cause-filters"
                  class="flex flex-wrap items-center gap-1.5"
                >
                  <span class="mr-0.5 text-xs font-medium text-muted">Cause (recent list):</span>
                  <button
                    type="button"
                    aria-pressed={activeFilter() === 'problems' && selectedFailureClass() === null}
                    onClick={() => {
                      setActiveFilter('problems');
                      updateSelectedFailureClass(null);
                    }}
                    class={`inline-flex min-h-11 items-center rounded-md border px-2 py-0.5 text-xs font-medium tabular-nums transition focus-visible:outline-hidden focus-visible:ring-2 focus-visible:ring-blue-500 focus-visible:ring-offset-1 sm:min-h-0 dark:focus-visible:ring-offset-surface ${
                      activeFilter() === 'problems' && selectedFailureClass() === null
                        ? 'border-blue-500 bg-blue-50 text-blue-700 dark:border-blue-500/70 dark:bg-blue-950/40 dark:text-blue-300'
                        : 'border-border bg-surface text-muted hover:bg-surface-hover hover:text-base-content'
                    }`}
                  >
                    {`All causes (${categoryCounts().problems})`}
                  </button>
                  <For each={failureClassOptions()}>
                    {(option) => {
                      const isSelected = () => selectedFailureClass() === option.failureClass;
                      return (
                        <button
                          type="button"
                          aria-pressed={isSelected()}
                          onClick={() => {
                            if (isSelected()) {
                              updateSelectedFailureClass(null);
                            } else {
                              setActiveFilter('problems');
                              updateSelectedFailureClass(option.failureClass);
                            }
                          }}
                          class={`inline-flex min-h-11 items-center rounded-md border px-2 py-0.5 text-xs font-medium tabular-nums transition focus-visible:outline-hidden focus-visible:ring-2 focus-visible:ring-blue-500 focus-visible:ring-offset-1 sm:min-h-0 dark:focus-visible:ring-offset-surface ${
                            isSelected()
                              ? 'border-blue-500 bg-blue-50 text-blue-700 dark:border-blue-500/70 dark:bg-blue-950/40 dark:text-blue-300'
                              : 'border-border bg-surface text-muted hover:bg-surface-hover hover:text-base-content'
                          }`}
                        >
                          {`${option.label} (${option.count})`}
                        </button>
                      );
                    }}
                  </For>
                </div>
                <Show when={causeNeedingAttention()}>
                  {(cause) => (
                    <p
                      data-testid="delivery-log-cause-guidance"
                      class="text-xs leading-5 text-muted"
                    >
                      {getAlertDeliveryLogFailureClassGuidance(cause())}
                    </p>
                  )}
                </Show>
              </div>
            </Show>
            <Show when={showDestinationFilterBar()}>
              <div
                role="group"
                aria-label="Filter delivery attempts by destination"
                data-testid="delivery-log-destination-filters"
                class="flex flex-wrap items-center gap-1.5"
              >
                <span class="mr-0.5 text-xs font-medium text-muted">Destination:</span>
                <button
                  type="button"
                  aria-pressed={selectedDestinationKey() === null}
                  onClick={() => setSelectedDestination(null)}
                  class={`inline-flex min-h-11 items-center rounded-md border px-2 py-0.5 text-xs font-medium tabular-nums transition focus-visible:outline-hidden focus-visible:ring-2 focus-visible:ring-blue-500 focus-visible:ring-offset-1 sm:min-h-0 dark:focus-visible:ring-offset-surface ${
                    selectedDestinationKey() === null
                      ? 'border-blue-500 bg-blue-50 text-blue-700 dark:border-blue-500/70 dark:bg-blue-950/40 dark:text-blue-300'
                      : 'border-border bg-surface text-muted hover:bg-surface-hover hover:text-base-content'
                  }`}
                >
                  {`All destinations (${destinationFilterSummary().total})`}
                </button>
                <For each={destinationFilterSummary().options}>
                  {(option) => {
                    const isSelected = () => selectedDestinationKey() === option.key;
                    return (
                      <button
                        type="button"
                        aria-pressed={isSelected()}
                        onClick={() => {
                          if (isSelected()) {
                            setSelectedDestination(null);
                          } else {
                            setSelectedDestination({ key: option.key, label: option.label });
                          }
                        }}
                        class={`inline-flex min-h-11 items-center rounded-md border px-2 py-0.5 text-xs font-medium tabular-nums transition focus-visible:outline-hidden focus-visible:ring-2 focus-visible:ring-blue-500 focus-visible:ring-offset-1 sm:min-h-0 dark:focus-visible:ring-offset-surface ${
                          isSelected()
                            ? 'border-blue-500 bg-blue-50 text-blue-700 dark:border-blue-500/70 dark:bg-blue-950/40 dark:text-blue-300'
                            : 'border-border bg-surface text-muted hover:bg-surface-hover hover:text-base-content'
                        }`}
                      >
                        {`${option.label} (${option.count})`}
                      </button>
                    );
                  }}
                </For>
              </div>
            </Show>
          </div>
        </Show>
        <Show
          when={rows().length > 0}
          fallback={
            <Show when={confirmedEmpty()}>
              <p class="text-sm text-muted">{getAlertDestinationsDeliveryLogEmpty()}</p>
            </Show>
          }
        >
          <Show
            when={visibleRows().length > 0}
            fallback={
              <div class="flex flex-wrap items-center justify-between gap-2 rounded-md border border-border bg-surface-alt px-3 py-2.5 text-sm text-muted">
                <span>{emptyFilterMessage()}</span>
                <button
                  type="button"
                  class="inline-flex min-h-11 items-center rounded-md border border-border bg-surface px-2.5 py-1 text-xs font-medium text-base-content transition hover:bg-surface-hover focus-visible:outline-hidden focus-visible:ring-2 focus-visible:ring-blue-500 sm:min-h-0"
                  onClick={() => {
                    setActiveFilter('all');
                    updateSelectedFailureClass(null);
                    setSelectedDestination(null);
                  }}
                >
                  Show all activity
                </button>
              </div>
            }
          >
            <ul
              tabIndex={0}
              aria-labelledby={titleId}
              class="max-h-80 divide-y divide-border overflow-y-auto rounded-sm focus-visible:outline-solid focus-visible:outline-2 focus-visible:outline-offset-2 focus-visible:outline-blue-500"
            >
              <For each={visibleRows()}>
                {(row) => {
                  if (row.kind !== 'attempt') {
                    return (
                      <li class="flex flex-col gap-1 py-2">
                        <div class="flex flex-wrap items-center gap-x-3 gap-y-1">
                          <span
                            class={`inline-flex shrink-0 items-center rounded-full px-2 py-0.5 text-xs font-medium ${
                              row.event.type === 'notification_deferred'
                                ? 'bg-amber-100 text-amber-800 dark:bg-amber-900/40 dark:text-amber-300'
                                : 'bg-surface-alt text-muted'
                            }`}
                          >
                            {row.event.type === 'notification_deferred' ? 'Deferred' : 'Held'}
                          </span>
                          <span class="min-w-0 truncate text-sm font-medium text-base-content">
                            {heldResourceLabel(row.event)}
                          </span>
                          <Show
                            when={row.event.message?.trim()}
                            fallback={
                              <span class="min-w-0 truncate text-sm text-muted">
                                {describeAlertEventReason(row.event.reason)}
                              </span>
                            }
                          >
                            {(message) => (
                              <details class="group min-w-0 text-sm text-muted open:order-last open:w-full">
                                <summary class="flex min-h-11 cursor-pointer list-none items-center gap-1 rounded-sm focus-visible:outline-solid focus-visible:outline-2 focus-visible:outline-blue-500 sm:min-h-6 [&::-webkit-details-marker]:hidden">
                                  <span class="min-w-0 truncate">
                                    {describeAlertEventReason(row.event.reason)}
                                  </span>
                                  <ChevronRightIcon
                                    class="h-3.5 w-3.5 shrink-0 transition-transform group-open:rotate-90"
                                    aria-hidden="true"
                                  />
                                </summary>
                                <p class="text-xs leading-5">{message()}</p>
                              </details>
                            )}
                          </Show>
                          <DeliveryLogTimestamp value={row.event.occurredAt} />
                        </div>
                      </li>
                    );
                  }
                  // Several attempts can share a notification ID and a timestamp.
                  // Each disclosure belongs to this one rendered attempt.
                  const batchId = createUniqueId();
                  const [expanded, setExpanded] = createSignal(false);
                  const { followUp, outcome, failureClass, errorMessage } = row.entry;
                  const activeFailure = isCurrentFailure(row.entry);
                  const badge =
                    followUp === 'requeued'
                      ? 'retry'
                      : followUp === 'sent'
                        ? 'sent'
                        : followUp
                          ? 'cancelled'
                          : outcome;
                  const destination = () => resolveDestination(row.entry);
                  const jumpTarget = () =>
                    activeFailure && props.onJumpToDestination ? destination().target : null;
                  return (
                    <li class="flex flex-col gap-1 py-2">
                      <div class="flex flex-wrap items-center gap-x-3 gap-y-1">
                        <span
                          class={`inline-flex shrink-0 items-center rounded-full px-2 py-0.5 text-xs font-medium ${outcomeBadgeClasses[badge]}`}
                        >
                          {getAlertDeliveryLogOutcomeLabel(outcome, followUp)}
                        </span>
                        <span class="min-w-0 truncate text-sm font-medium text-base-content">
                          {destination().label}
                        </span>
                        <Show when={isResolvedEntry(row.entry)}>
                          <span class="shrink-0 text-sm text-muted">Resolved</span>
                        </Show>
                        <Show
                          when={
                            destination().status === 'disabled' ||
                            destination().status === 'removed'
                          }
                        >
                          <span
                            data-testid="delivery-log-destination-state"
                            title={
                              destination().status === 'removed'
                                ? 'This webhook is no longer configured. Dismiss retained failures if no longer needed.'
                                : 'This destination is currently turned off.'
                            }
                            class="inline-flex shrink-0 items-center rounded-sm border border-border bg-surface-alt px-1.5 py-0.5 text-[11px] font-medium leading-none text-muted"
                          >
                            {destination().status === 'removed' ? 'Removed' : 'Disabled'}
                          </span>
                        </Show>
                        <Show
                          when={row.entry.alertIds.length > 1}
                          fallback={
                            <span
                              class="min-w-0 truncate text-sm text-muted"
                              title={row.entry.alertIds.join(', ')}
                            >
                              {alertSummary(row.entry)}
                            </span>
                          }
                        >
                          <button
                            type="button"
                            aria-expanded={expanded()}
                            aria-controls={batchId}
                            class="min-w-0 truncate rounded-xs text-left text-sm text-muted underline decoration-border underline-offset-2 transition hover:text-base-content hover:decoration-current focus-visible:outline-hidden focus-visible:ring-2 focus-visible:ring-blue-500"
                            onClick={() => setExpanded((value) => !value)}
                          >
                            {alertSummary(row.entry)}
                          </button>
                        </Show>
                        <Show when={!row.entry.success && row.entry.attempts > 1}>
                          <span class="shrink-0 text-xs tabular-nums text-muted">
                            {row.entry.attempts} attempts
                          </span>
                        </Show>
                        <DeliveryLogTimestamp value={row.entry.timestamp} />
                      </div>
                      <Show when={row.entry.alertIds.length > 1 && expanded()}>
                        <div id={batchId} class="flex flex-wrap gap-1.5 pt-0.5">
                          <For each={row.entry.alertIds}>
                            {(alertId) => (
                              <span
                                title={alertId}
                                class="min-w-0 max-w-full rounded-sm border border-border bg-surface-alt px-1.5 py-0.5 text-[11px] text-base-content [overflow-wrap:anywhere]"
                              >
                                {alertLabel(row.entry, alertId)}
                              </span>
                            )}
                          </For>
                        </div>
                      </Show>
                      <Show when={failureClass || errorMessage || jumpTarget()}>
                        <div class="flex flex-wrap items-baseline justify-between gap-x-3 gap-y-1">
                          <Show when={!row.entry.success && (failureClass || errorMessage)}>
                            <div class="min-w-0 flex-[1_1_18rem] text-xs leading-5 text-muted">
                              <Show
                                when={
                                  activeFailure && isDeliveryFailureClassNotRetried(failureClass)
                                }
                              >
                                <span
                                  class="mr-1.5 inline-flex items-center rounded-sm border border-border px-1.5 py-0.5 align-baseline text-[11px] font-medium leading-none text-base-content"
                                  data-testid="delivery-log-not-retried"
                                >
                                  Not retried
                                </span>
                              </Show>
                              <Show when={failureClass}>
                                {(cause) => (
                                  <span
                                    class={
                                      activeFailure
                                        ? 'font-medium text-red-700 dark:text-red-300'
                                        : 'font-medium'
                                    }
                                  >
                                    {getAlertDeliveryLogFailureClassLabel(cause())}
                                  </span>
                                )}
                              </Show>
                              <Show when={activeFailure}>
                                <span class="block text-base-content">
                                  {destination().status === 'removed'
                                    ? 'This webhook was removed. Dismiss retained failures if you no longer need them.'
                                    : getAlertDeliveryLogNextStep(
                                        failureClass ?? 'unknown',
                                        row.entry.type,
                                      )}
                                </span>
                              </Show>
                              <Show when={errorMessage}>
                                <details class="mt-0.5">
                                  <summary class="min-h-11 w-fit cursor-pointer rounded-xs py-3 text-muted underline decoration-border underline-offset-2 hover:text-base-content focus-visible:outline-hidden focus-visible:ring-2 focus-visible:ring-blue-500 sm:min-h-0 sm:py-0">
                                    Technical details
                                  </summary>
                                  <p class="select-text [overflow-wrap:anywhere]">{errorMessage}</p>
                                </details>
                              </Show>
                            </div>
                          </Show>
                          <Show when={jumpTarget()}>
                            {(target) => (
                              <button
                                type="button"
                                data-testid="delivery-log-jump-destination"
                                aria-label={`Open settings for ${destination().label}`}
                                onClick={() => props.onJumpToDestination?.(target())}
                                class="inline-flex min-h-11 shrink-0 items-center rounded-xs text-xs font-medium text-blue-700 underline decoration-blue-700/40 underline-offset-2 transition hover:text-blue-800 hover:decoration-current focus-visible:outline-hidden focus-visible:ring-2 focus-visible:ring-blue-500 focus-visible:ring-offset-1 sm:min-h-0 dark:text-blue-300 dark:decoration-blue-300/40 dark:hover:text-blue-200 dark:focus-visible:ring-offset-surface"
                              >
                                Open settings
                              </button>
                            )}
                          </Show>
                        </div>
                      </Show>
                    </li>
                  );
                }}
              </For>
            </ul>
          </Show>
        </Show>
      </div>
    </Card>
  );
}
