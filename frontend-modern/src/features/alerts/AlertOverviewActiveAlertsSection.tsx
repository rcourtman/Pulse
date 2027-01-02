import { For, Show, createMemo, type Accessor } from 'solid-js';

import { FilterBar, filterChipStatusDot, type FilterDef } from '@/components/shared/FilterBar';
import { SectionHeader } from '@/components/shared/SectionHeader';
import { PlatformWindowedList } from '@/features/platformPage/PlatformWindowedList';
import { useBreakpoint } from '@/hooks/useBreakpoint';
import { t } from '@/i18n';
import type { Alert } from '@/types/api';
import {
  ALERT_HISTORY_EMPTY_STATE,
  ALERT_HISTORY_SEARCH_PLACEHOLDER,
  getAlertOverviewAcknowledgedToggleLabel,
  getAlertOverviewBulkAcknowledgeLabel,
  getAlertOverviewGroupAcknowledgeLabel,
  getAlertOverviewGroupDisclosureLabel,
  getAlertListEmptyState,
} from '@/utils/alertOverviewPresentation';

import { AlertFilterResultStatus } from './AlertFilterResultStatus';
import { AlertOverviewAlertCard } from './AlertOverviewAlertCard';
import { AlertOverviewStatsCards } from './AlertOverviewStatsCards';
import { getIncidentRowKey } from './alertHistoryModel';
import { getCanonicalAlertId } from './identity';
import { keepAlertListFocus } from './keepAlertListFocus';
import { createAcknowledgementButtonState } from './useAlertAcknowledgementState';
import { useAlertGroupExpansion } from './useAlertGroupExpansion';
import { AlertIncidentSynthesisSummary } from './AlertIncidentSynthesisSummary';
import { sessionCanWriteMonitoringMetadata } from '@/stores/sessionCapabilities';
import { presentationPolicyIsReadOnly } from '@/stores/sessionPresentationPolicy';
import type { AlertIncidentTimelineState } from './useAlertIncidentTimelineState';
import type {
  AlertGroup,
  AlertOverviewSeverityFilter,
  AlertOverviewState,
} from './useAlertOverviewState';

function pmgMessageAgeScope(alert: Alert): 'gateway' | 'node' | undefined {
  if (alert.type !== 'message-age' || alert.metadata?.resourceType !== 'pmg' || !alert.resourceId) {
    return undefined;
  }
  // The PMG evaluator uses the gateway resource for both readings. The
  // canonical spec names scope. REST sends it at the top level; connected
  // state retains the same identifier in metadata.
  const specId = alert.canonicalSpecId ?? alert.metadata.canonicalSpecID;
  if (specId === `${alert.resourceId}-oldest-message`) return 'gateway';
  if (alert.node && specId === `${alert.resourceId}-${alert.node}-oldest-message`) {
    return 'node';
  }
  return undefined;
}

function pmgMessageAgeCompanion(group: AlertGroup) {
  const scope = pmgMessageAgeScope(group.primary);
  if (group.correlated || !scope) return undefined;
  // Keep the existing severity/time order, and use only rows already shown
  // by the acknowledgement filter. Other related alerts stay in the group.
  const companionScope = scope === 'gateway' ? 'node' : 'gateway';
  const alert = group.related.find((alert) => pmgMessageAgeScope(alert) === companionScope);
  return alert ? ({ alert, scope, companionScope } as const) : undefined;
}

const pmgScopeLabel = (scope: 'gateway' | 'node') =>
  t(scope === 'gateway' ? 'alerts.overview.group.pmgGateway' : 'alerts.overview.group.pmgNode');

// Both the windowed list and For retain children by identity. API
// snapshots and optimistic actions can replace the object for an open
// alert. Keep its controls mounted only for that occurrence.
function rowsByOccurrence<T>(items: Accessor<readonly T[]>, alertFor: (row: T) => Alert) {
  const byKey = createMemo(
    () => new Map(items().map((row) => [getIncidentRowKey(alertFor(row)), row] as const)),
  );
  return {
    keys: createMemo(() => [...byKey().keys()]),
    get: (key: string) => byKey().get(key),
  };
}

interface AlertOverviewActiveAlertsSectionProps {
  state: AlertOverviewState;
  timelineState: AlertIncidentTimelineState;
  activeAlerts: Record<string, Alert>;
  alertsDisabled: boolean;
  showAcknowledged: boolean;
  setShowAcknowledged: (value: boolean) => void;
  deliveryPausedGlobally?: boolean;
  deliveryWarningVisible?: boolean;
}

export function AlertOverviewActiveAlertsSection(props: AlertOverviewActiveAlertsSectionProps) {
  const { isGroupExpanded, toggleGroup } = useAlertGroupExpansion();
  const { isMobile } = useBreakpoint();
  const canWriteMonitoring = () =>
    !presentationPolicyIsReadOnly() && sessionCanWriteMonitoringMetadata();
  const showBulkAcknowledge = () =>
    canWriteMonitoring() &&
    (props.state.alertStats().active > 1 || props.state.bulkAckProcessing());
  const bulkAction = createAcknowledgementButtonState(() => props.state.bulkAckProcessing());
  const groups = rowsByOccurrence(props.state.groupedAlerts, (group) => group.primary);
  const renderAcknowledgementErrors = (group?: Accessor<AlertGroup>) => (
    <For
      each={props.state
        .bulkAcknowledgementErrors?.()
        .filter((item) => item.groupKey === group?.().key)}
    >
      {(result) => (
        <p
          role="alert"
          class="mb-2 text-sm text-red-700 dark:text-red-300"
          classList={{ 'px-3': !!group }}
        >
          {result.message}
        </p>
      )}
    </For>
  );
  const renderGroup = (group: Accessor<AlertGroup>) => {
    const companion = createMemo(() => pmgMessageAgeCompanion(group()));
    const primaryScope = () => {
      const peer = companion();
      return peer && pmgScopeLabel(peer.scope);
    };
    const folded = rowsByOccurrence(
      () => group().related.filter((alert) => alert !== companion()?.alert),
      (alert) => alert,
    );
    const unacknowledged = () =>
      [group().primary, ...group().related].filter((alert) => !alert.acknowledged);
    // The row already handles one alert. Acknowledge all covers the
    // whole list, including alerts a search or filter has hidden.
    const canAcknowledgeGroup = () => {
      const count = unacknowledged().length;
      return canWriteMonitoring() && count > 1 && count < props.state.alertStats().active;
    };
    const acknowledgingGroup = () =>
      props.state.bulkAckProcessing() ||
      unacknowledged().some((alert) => {
        const id = getCanonicalAlertId(alert);
        return (
          props.state.processingAlerts().has(id) || props.state.snoozeProcessingAlerts().has(id)
        );
      });
    const groupAction = createAcknowledgementButtonState(acknowledgingGroup);
    return (
      <div>
        <AlertIncidentSynthesisSummary alert={group().primary} />
        <AlertOverviewAlertCard
          alert={group().primary}
          scopeLabel={primaryScope()}
          state={props.state}
          timelineState={props.timelineState}
          deliveryPausedGlobally={props.deliveryPausedGlobally}
          deliveryWarningVisible={props.deliveryWarningVisible}
        />
        {renderAcknowledgementErrors(group)}
        <Show when={group().related.length > 0}>
          <div class="divide-y divide-border border-t border-border pl-4 sm:pl-6">
            <Show when={folded.keys().length > 0 || canAcknowledgeGroup()}>
              <div class="flex flex-wrap items-center gap-3 px-3 py-1.5">
                <Show when={folded.keys().length > 0}>
                  <button
                    type="button"
                    class="inline-flex min-h-11 items-center rounded-sm px-1 text-xs text-muted hover:text-base-content focus:outline-hidden focus-visible:ring-2 focus-visible:ring-blue-500 transition-colors sm:min-h-0"
                    aria-expanded={isGroupExpanded(group().key)}
                    onClick={() => toggleGroup(group().key)}
                  >
                    {getAlertOverviewGroupDisclosureLabel({
                      count: folded.keys().length,
                      correlated: group().correlated,
                      expanded: isGroupExpanded(group().key),
                    })}
                  </button>
                </Show>
                <Show when={canAcknowledgeGroup()}>
                  <button
                    type="button"
                    class="inline-flex min-h-11 items-center rounded-sm px-1 text-xs text-blue-600 dark:text-blue-400 hover:text-blue-700 dark:hover:text-blue-300 focus:outline-hidden focus-visible:ring-2 focus-visible:ring-blue-500 transition-colors disabled:cursor-not-allowed disabled:opacity-60 sm:min-h-0"
                    {...groupAction}
                    onClick={() => {
                      if (acknowledgingGroup()) return;
                      void props.state.handleGroupAcknowledge([
                        group().primary,
                        ...group().related,
                      ]);
                    }}
                  >
                    {getAlertOverviewGroupAcknowledgeLabel(unacknowledged().length)}
                  </button>
                </Show>
              </div>
            </Show>
            <Show when={companion()}>
              {(row) => (
                <Show keyed when={getIncidentRowKey(row().alert)}>
                  <AlertOverviewAlertCard
                    alert={row().alert}
                    scopeLabel={pmgScopeLabel(row().companionScope)}
                    state={props.state}
                    timelineState={props.timelineState}
                    deliveryPausedGlobally={props.deliveryPausedGlobally}
                    deliveryWarningVisible={props.deliveryWarningVisible}
                  />
                </Show>
              )}
            </Show>
            <Show when={folded.keys().length > 0 && isGroupExpanded(group().key)}>
              <div class="divide-y divide-border">
                <For each={folded.keys()}>
                  {(key) => (
                    <Show when={folded.get(key)}>
                      {(alert) => (
                        <AlertOverviewAlertCard
                          alert={alert()}
                          state={props.state}
                          timelineState={props.timelineState}
                          deliveryPausedGlobally={props.deliveryPausedGlobally}
                          deliveryWarningVisible={props.deliveryWarningVisible}
                        />
                      )}
                    </Show>
                  )}
                </For>
              </div>
            </Show>
          </div>
        </Show>
      </div>
    );
  };

  const buildFilters = (): FilterDef[] => [
    {
      id: 'active-alert-severity',
      label: 'Severity',
      group: 'status',
      inline: true,
      value: props.state.severityFilter,
      setValue: (value: string) =>
        props.state.setSeverityFilter(value as AlertOverviewSeverityFilter),
      defaultValue: 'all',
      options: () => {
        const infoCount = props.state.countForSeverity('info');
        return [
          { value: 'all', label: 'All', count: props.state.countForSeverity('all') },
          {
            value: 'critical',
            label: 'Critical',
            leading: filterChipStatusDot('bg-red-500'),
            tone: 'danger' as const,
            count: props.state.countForSeverity('critical'),
          },
          {
            value: 'warning',
            label: 'Warning',
            leading: filterChipStatusDot('bg-amber-500'),
            tone: 'warning' as const,
            count: props.state.countForSeverity('warning'),
          },
          ...(infoCount > 0 || props.state.severityFilter() === 'info'
            ? [
                {
                  value: 'info',
                  label: 'Info',
                  leading: filterChipStatusDot('bg-blue-500'),
                  count: infoCount,
                },
              ]
            : []),
        ];
      },
    },
  ];
  return (
    <div ref={keepAlertListFocus} tabIndex={-1} class="outline-hidden">
      <span role="status" class="sr-only" aria-atomic="true">
        {props.state.acknowledgementStatus?.()}
      </span>
      <div class="mb-2 flex flex-wrap items-center justify-between gap-x-4 gap-y-1.5">
        <div class="flex flex-wrap items-baseline gap-x-3 gap-y-1">
          <SectionHeader title={t('alerts.overview.section.activeAlerts')} size="md" />
          <AlertOverviewStatsCards state={props.state} />
        </div>
        <Show
          when={
            Object.keys(props.activeAlerts).length > 0 &&
            (props.state.alertStats().acknowledged > 0 || showBulkAcknowledge())
          }
        >
          <div class="flex flex-wrap items-center gap-2">
            <Show when={props.state.alertStats().acknowledged > 0}>
              <button
                type="button"
                onClick={() => props.setShowAcknowledged(!props.showAcknowledged)}
                class="inline-flex min-h-11 items-center rounded-sm px-1 text-xs text-muted hover:text-base-content focus:outline-hidden focus-visible:ring-2 focus-visible:ring-blue-500 transition-colors sm:min-h-0"
              >
                {getAlertOverviewAcknowledgedToggleLabel(props.showAcknowledged)}
              </button>
            </Show>
            <Show when={showBulkAcknowledge()}>
              <button
                type="button"
                class="inline-flex min-h-11 items-center gap-1 rounded-md border border-blue-200 bg-blue-50 px-2.5 py-1 text-xs font-medium text-blue-700 transition-colors hover:bg-blue-100 focus:outline-hidden focus-visible:ring-2 focus-visible:ring-blue-500 disabled:cursor-not-allowed disabled:opacity-60 sm:min-h-0 dark:border-blue-700 dark:bg-blue-900/25 dark:text-blue-200 dark:hover:bg-blue-900/25"
                {...bulkAction}
                onClick={() => {
                  if (props.state.bulkAckProcessing()) return;
                  void props.state.handleBulkAcknowledge();
                }}
              >
                {getAlertOverviewBulkAcknowledgeLabel(
                  props.state.alertStats().active,
                  props.state.bulkAckProcessing(),
                )}
              </button>
            </Show>
          </div>
        </Show>
      </div>
      {renderAcknowledgementErrors()}
      <Show
        when={Object.keys(props.activeAlerts).length > 0}
        fallback={
          <div class="text-center py-8 text-muted">
            <Show
              when={!props.alertsDisabled}
              fallback={
                <>
                  <div class="flex justify-center mb-3">
                    <svg
                      class="w-12 h-12 text-muted"
                      fill="none"
                      stroke="currentColor"
                      viewBox="0 0 24 24"
                    >
                      <circle cx="12" cy="12" r="10" stroke-width="2" />
                      <line x1="4" y1="4" x2="20" y2="20" stroke-width="2" stroke-linecap="round" />
                    </svg>
                  </div>
                  <p class="text-sm">{t('alerts.overview.paused.title')}</p>
                </>
              }
            >
              <div class="flex justify-center mb-3">
                <svg
                  class="w-12 h-12 text-green-500 dark:text-green-400"
                  fill="none"
                  stroke="currentColor"
                  viewBox="0 0 24 24"
                >
                  <circle
                    cx="12"
                    cy="12"
                    r="10"
                    stroke="currentColor"
                    stroke-width="2"
                    fill="none"
                  />
                  <path
                    stroke-linecap="round"
                    stroke-linejoin="round"
                    stroke-width="2"
                    d="M9 12l2 2 4-4"
                  />
                </svg>
              </div>
              <p class="text-sm">{t('alerts.overview.empty.title')}</p>
              <p class="text-xs mt-1">{t('alerts.overview.empty.description')}</p>
            </Show>
          </div>
        }
      >
        <FilterBar
          role="group"
          ariaLabel="Active alert filters"
          isMobile={isMobile}
          search={{
            value: props.state.searchTerm,
            setValue: props.state.setSearchTerm,
            placeholder: ALERT_HISTORY_SEARCH_PLACEHOLDER,
            clearOnEscape: true,
          }}
          filters={buildFilters()}
          onClearAll={props.state.clearFilters}
          showClearAll={() => props.state.activeFilterCount() > 0}
        />
        <AlertFilterResultStatus
          filters={JSON.stringify([props.state.severityFilter(), props.state.searchTerm()])}
          count={props.state.filteredAlerts().length}
        />
        <div class="mt-2 divide-y divide-border overflow-hidden rounded-md border border-border bg-surface">
          <Show when={props.state.filteredAlerts().length === 0}>
            <div class="text-center py-8 text-muted">
              <Show
                when={props.state.activeFilterCount() > 0}
                fallback={getAlertListEmptyState(props.showAcknowledged)}
              >
                <p class="text-sm">{ALERT_HISTORY_EMPTY_STATE.title}</p>
                <p class="mt-1 text-xs">{ALERT_HISTORY_EMPTY_STATE.description}</p>
                <button
                  type="button"
                  onClick={props.state.clearFilters}
                  class="mt-2 inline-flex min-h-11 items-center rounded-md border border-border px-3 py-1.5 text-xs font-medium text-base-content hover:bg-surface-hover focus:outline-hidden focus-visible:ring-2 focus-visible:ring-blue-500 sm:min-h-0"
                >
                  Clear filters
                </button>
              </Show>
            </div>
          </Show>
          <PlatformWindowedList
            items={groups.keys}
            estimatedItemHeight={isMobile() ? 66 : 42}
            enableThreshold={24}
            windowSize={32}
          >
            {(key) => <Show when={groups.get(key)}>{renderGroup}</Show>}
          </PlatformWindowedList>
        </div>
      </Show>
    </div>
  );
}
