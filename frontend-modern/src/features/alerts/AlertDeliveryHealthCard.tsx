import { createEffect, createSignal, createUniqueId, For, Show } from 'solid-js';
import AlertTriangleIcon from 'lucide-solid/icons/alert-triangle';
import RefreshCwIcon from 'lucide-solid/icons/refresh-cw';

import type { NotificationQueueHealth } from '@/api/notifications';
import { Button, ButtonLink } from '@/components/shared/Button';
import { Card } from '@/components/shared/Card';
import { presentationPolicyIsReadOnly } from '@/stores/sessionPresentationPolicy';
import {
  sessionCanAccessAlertDestinations,
  sessionCanManageNotificationQueue,
} from '@/stores/sessionSettingsCapabilities';
import {
  ALERT_DESTINATIONS_DELIVERY_NOT_RETRIED_NOTE,
  getAlertDestinationsDeliveryConfirmCancelLabel,
  getAlertDestinationsDeliveryDismissConfirmLabel,
  getAlertDestinationsDeliveryDismissConfirmation,
  getAlertDestinationsDeliveryDismissLabel,
  getAlertDestinationsDeliveryFailureBreakdown,
  getAlertDestinationsDeliveryHealthDescription,
  getAlertDestinationsDeliveryHealthSummary,
  getAlertDestinationsDeliveryHealthTitle,
  getAlertDestinationsDeliveryLeadSummary,
  getAlertDestinationsDeliveryQueueMetrics,
  getAlertDestinationsDeliveryRecoveryNote,
  getAlertDestinationsDeliveryRefreshLabel,
  getAlertDestinationsDeliveryRetryConfirmLabel,
  getAlertDestinationsDeliveryRetryConfirmation,
  getAlertDestinationsDeliveryReviewLabel,
  getAlertDestinationsDeliveryRetryLabel,
  type AlertDeliveryQueueMetric,
} from '@/utils/alertDestinationsPresentation';

const QUEUE_METRIC_TONE_CLASSES: Record<AlertDeliveryQueueMetric['tone'], string> = {
  danger:
    'border-red-300 bg-red-100/80 text-red-900 dark:border-red-800 dark:bg-red-950/50 dark:text-red-200',
  warning:
    'border-amber-300 bg-amber-100/80 text-amber-900 dark:border-amber-800 dark:bg-amber-950/50 dark:text-amber-200',
  info: 'border-blue-300 bg-blue-100/80 text-blue-900 dark:border-blue-800 dark:bg-blue-950/50 dark:text-blue-200',
  success:
    'border-emerald-300 bg-emerald-100/80 text-emerald-900 dark:border-emerald-800 dark:bg-emerald-950/50 dark:text-emerald-200',
};

interface AlertDeliveryHealthCardProps {
  health: NotificationQueueHealth | null;
  unavailable: boolean;
  refreshing: boolean;
  onRefresh: () => void;
  retryingFailures?: boolean;
  dismissingFailures?: boolean;
  onRetryFailures?: () => void;
  onDismissFailures?: () => void;
  selectedFailureClass?: string | null;
  onSelectFailureClass?: (failureClass: string | null) => void;
  detailsHref?: string;
  detailLevel?: 'summary' | 'full';
  showRefresh?: boolean;
}

export function AlertDeliveryHealthCard(props: AlertDeliveryHealthCardProps) {
  const [pendingAction, setPendingAction] = createSignal<'retry' | 'dismiss' | null>(null);
  const confirmRegionId = `delivery-health-confirm-${createUniqueId()}`;
  let retryTriggerRef: HTMLButtonElement | undefined;
  let dismissTriggerRef: HTMLButtonElement | undefined;

  const status = (): 'degraded' | 'unavailable' =>
    props.unavailable || props.health?.status === 'unavailable' ? 'unavailable' : 'degraded';
  const failed = () => props.health?.failed ?? 0;
  const deadLetter = () => props.health?.deadLetter ?? 0;
  const terminalFailureCount = () => failed() + deadLetter();
  const knownTerminalFailures = () =>
    (!props.unavailable || props.health?.status === 'unavailable') && terminalFailureCount() > 0;
  const canReviewDeliveryActivity = () =>
    !presentationPolicyIsReadOnly() && sessionCanAccessAlertDestinations();
  // Mirrors POST /api/notifications/terminal-failures/retry and dismiss (`RequireAdmin` + `ScopeSettingsWrite`).
  const canManageQueue = () =>
    !presentationPolicyIsReadOnly() && sessionCanManageNotificationQueue();
  const actionBusy = () => Boolean(props.retryingFailures || props.dismissingFailures);

  // Close inline confirmation if retained failures clear, session turns read-only, or an action/refresh starts.
  createEffect(() => {
    if (!knownTerminalFailures() || !canManageQueue() || actionBusy() || props.refreshing) {
      setPendingAction(null);
    }
  });

  const cancelPendingAction = (restoreFocus = false) => {
    const action = pendingAction();
    setPendingAction(null);
    if (!restoreFocus) return;
    queueMicrotask(() => {
      const target = action === 'retry' ? retryTriggerRef : dismissTriggerRef;
      if (target?.isConnected && !target.disabled) {
        target.focus();
      }
    });
  };

  const confirmPendingAction = () => {
    const action = pendingAction();
    if (!action || actionBusy() || !knownTerminalFailures()) return;
    setPendingAction(null);
    if (action === 'retry') {
      props.onRetryFailures?.();
    } else {
      props.onDismissFailures?.();
    }
  };

  const pendingConfirmationMessage = () => {
    const action = pendingAction();
    const count = terminalFailureCount();
    if (!action || count <= 0) return '';
    if (action === 'retry') {
      const breakdown = failureBreakdown();
      return getAlertDestinationsDeliveryRetryConfirmation(count, {
        hasNotRetried: breakdown.some((item) => item.notRetried),
        hasRateLimited: breakdown.some((item) => item.failureClass === 'rate_limited'),
      });
    }
    return getAlertDestinationsDeliveryDismissConfirmation(count, props.health?.retrying);
  };
  const completedRetentionDays = () => props.health?.completedRetentionDays ?? 7;
  const deadLetterRetentionDays = () => props.health?.deadLetterRetentionDays ?? 30;
  const failureWindowDays = () => props.health?.failureClassWindowDays || 7;
  const isSummary = () => props.detailLevel === 'summary';
  const showRetainedFailures = () => status() === 'degraded' && knownTerminalFailures();
  const showRetainedDetails = () => showRetainedFailures() && !isSummary();
  const healthInput = () => ({
    status: status(),
    failed: failed(),
    deadLetter: deadLetter(),
    retrying: props.health?.retrying,
    completedRetentionDays: completedRetentionDays(),
    deadLetterRetentionDays: deadLetterRetentionDays(),
    failureClasses7d: props.health?.failureClasses7d,
    failureClassesAvailable: props.health?.failureClassesAvailable ?? false,
    failureClassWindowDays: failureWindowDays(),
    storageUnsettled: props.health?.reasonCodes?.includes('notification_storage_unsettled'),
    configurationUnavailable: props.health?.reasonCodes?.includes(
      'notification_configuration_unavailable',
    ),
    storageBootstrapUnavailable: props.health?.reasonCodes?.includes(
      'notification_storage_bootstrap_unavailable',
    ),
    occurrenceUnavailable: props.health?.reasonCodes?.includes('occurrence_lifecycle_unavailable'),
    canReviewDeliveryActivity: canReviewDeliveryActivity(),
  });
  const description = () =>
    isSummary()
      ? getAlertDestinationsDeliveryHealthSummary(healthInput())
      : getAlertDestinationsDeliveryHealthDescription(healthInput());
  const failureBreakdown = () =>
    showRetainedFailures()
      ? getAlertDestinationsDeliveryFailureBreakdown(
          props.health?.failureClasses7d,
          props.health?.failureClassesAvailable ?? false,
        )
      : [];
  const queueMetrics = () => {
    const health = props.health;
    if (!health) return [];
    if (status() === 'unavailable') {
      return knownTerminalFailures()
        ? getAlertDestinationsDeliveryQueueMetrics(health, { terminalOnly: true })
        : [];
    }
    return getAlertDestinationsDeliveryQueueMetrics(health);
  };

  return (
    <Card tone="danger" padding="sm" class="border-red-200 dark:border-red-800 sm:p-4" role="alert">
      <div class="flex flex-wrap items-start justify-between gap-3">
        <div class="flex min-w-0 flex-1 basis-72 items-start gap-3">
          <AlertTriangleIcon
            class="mt-0.5 h-4 w-4 shrink-0 text-red-700 dark:text-red-300"
            aria-hidden="true"
          />
          <div class="min-w-0 flex-1">
            <h3 class="text-sm font-semibold text-base-content">
              {getAlertDestinationsDeliveryHealthTitle(status())}
            </h3>
            <Show
              when={showRetainedDetails()}
              fallback={
                <p class="mt-1 text-sm leading-6 text-red-800 dark:text-red-200">{description()}</p>
              }
            >
              <p class="mt-1 text-sm leading-6 text-red-900 dark:text-red-200">
                {getAlertDestinationsDeliveryLeadSummary(healthInput())}
              </p>
            </Show>
          </div>
        </div>
        <div class="flex max-w-full flex-wrap items-center gap-2">
          {props.detailsHref && canReviewDeliveryActivity() ? (
            <ButtonLink
              variant="secondary"
              size="sm"
              class="min-h-11 sm:min-h-0"
              href={props.detailsHref}
            >
              {getAlertDestinationsDeliveryReviewLabel()}
            </ButtonLink>
          ) : null}
          {props.onRetryFailures && knownTerminalFailures() && canManageQueue() ? (
            <Button
              ref={(el) => {
                retryTriggerRef = el;
              }}
              variant="secondary"
              size="sm"
              class="min-h-11 sm:min-h-0"
              isLoading={props.retryingFailures}
              disabled={props.dismissingFailures}
              aria-expanded={pendingAction() === 'retry'}
              aria-controls={pendingAction() === 'retry' ? confirmRegionId : undefined}
              onClick={() => setPendingAction((current) => (current === 'retry' ? null : 'retry'))}
            >
              {getAlertDestinationsDeliveryRetryLabel()}
            </Button>
          ) : null}
          {props.onDismissFailures && knownTerminalFailures() && canManageQueue() ? (
            <Button
              ref={(el) => {
                dismissTriggerRef = el;
              }}
              variant="danger"
              size="sm"
              class="min-h-11 sm:min-h-0"
              isLoading={props.dismissingFailures}
              disabled={props.retryingFailures}
              aria-expanded={pendingAction() === 'dismiss'}
              aria-controls={pendingAction() === 'dismiss' ? confirmRegionId : undefined}
              onClick={() =>
                setPendingAction((current) => (current === 'dismiss' ? null : 'dismiss'))
              }
            >
              {getAlertDestinationsDeliveryDismissLabel()}
            </Button>
          ) : null}
          {props.showRefresh !== false ? (
            <Button
              variant="ghost"
              size="sm"
              class="min-h-11 sm:min-h-0"
              aria-busy={props.refreshing}
              disabled={props.refreshing || props.retryingFailures || props.dismissingFailures}
              onClick={props.onRefresh}
            >
              <RefreshCwIcon
                class={`mr-2 h-4 w-4 ${props.refreshing ? 'animate-spin' : ''}`}
                aria-hidden="true"
              />
              {getAlertDestinationsDeliveryRefreshLabel()}
            </Button>
          ) : null}
        </div>
      </div>

      <Show when={knownTerminalFailures() && canManageQueue() ? pendingAction() : null}>
        {(action) => (
          <div
            id={confirmRegionId}
            role="region"
            aria-label="Confirm retained delivery action"
            data-testid="delivery-health-confirm"
            class="mt-3 flex flex-col gap-3 rounded-md border border-red-300 bg-surface p-3 sm:flex-row sm:items-center sm:justify-between dark:border-red-800/70"
            onKeyDown={(event) => {
              if (event.key === 'Escape') {
                event.preventDefault();
                cancelPendingAction(true);
              }
            }}
          >
            <p class="min-w-0 flex-1 text-xs leading-5 text-base-content">
              {pendingConfirmationMessage()}
            </p>
            <div class="flex shrink-0 flex-wrap items-center justify-end gap-2">
              <Button
                variant="ghost"
                size="sm"
                class="min-h-11 sm:min-h-0"
                disabled={actionBusy()}
                onClick={() => cancelPendingAction(true)}
              >
                {getAlertDestinationsDeliveryConfirmCancelLabel()}
              </Button>
              <Button
                variant={action() === 'dismiss' ? 'danger' : 'primary'}
                size="sm"
                class="min-h-11 sm:min-h-0"
                disabled={actionBusy()}
                onClick={confirmPendingAction}
              >
                {action() === 'dismiss'
                  ? getAlertDestinationsDeliveryDismissConfirmLabel()
                  : getAlertDestinationsDeliveryRetryConfirmLabel()}
              </Button>
            </div>
          </div>
        )}
      </Show>

      <Show when={queueMetrics().length > 0}>
        <dl
          class="mt-3 flex flex-wrap gap-2"
          data-testid="delivery-health-queue-metrics"
          aria-label="Notification queue counts"
        >
          <For each={queueMetrics()}>
            {(metric) => (
              <div
                class={`inline-flex items-center gap-1.5 rounded-sm border px-2 py-1 text-xs ${QUEUE_METRIC_TONE_CLASSES[metric.tone]}`}
              >
                <dt class="font-medium">{metric.label}</dt>
                <dd class="font-semibold tabular-nums">{metric.count}</dd>
              </div>
            )}
          </For>
        </dl>
      </Show>

      <Show when={status() === 'degraded' && isSummary() && failureBreakdown().length > 1}>
        <div
          class="mt-2.5 flex flex-wrap items-center gap-1.5"
          data-testid="delivery-health-failure-summary"
        >
          <span class="text-xs font-medium text-muted">
            Failure causes ({failureWindowDays()}d):
          </span>
          <For each={failureBreakdown()}>
            {(item) => (
              <span class="inline-flex items-center gap-1 rounded-sm border border-border bg-surface px-2 py-0.5 text-xs text-base-content">
                <span>{item.label}</span>
                <span class="font-semibold tabular-nums text-red-700 dark:text-red-300">
                  {item.count}
                </span>
              </span>
            )}
          </For>
        </div>
      </Show>

      <Show when={showRetainedDetails()}>
        <Show
          when={failureBreakdown().length > 0}
          fallback={
            <p class="mt-2.5 text-xs text-base-content">
              Check each enabled destination and send a test.
            </p>
          }
        >
          <div
            class="mt-3 rounded-sm border border-border bg-surface p-3"
            data-testid="delivery-health-failure-breakdown"
          >
            <div class="flex flex-wrap items-baseline justify-between gap-2">
              <h4 class="text-xs font-semibold uppercase tracking-wide text-base-content">
                Failure causes (last {failureWindowDays()} days)
              </h4>
              <span class="text-xs text-muted">
                Most common: {failureBreakdown()[0].label} ({failureBreakdown()[0].count})
              </span>
            </div>
            <ul class="mt-2 divide-y divide-border-subtle">
              <For each={failureBreakdown()}>
                {(item) => {
                  const isSelected = () => props.selectedFailureClass === item.failureClass;
                  return (
                    <li class="flex flex-col gap-0.5 py-1.5 first:pt-0 last:pb-0 sm:flex-row sm:items-baseline sm:gap-2.5">
                      <span class="inline-flex shrink-0 flex-wrap items-center gap-1.5 text-xs font-semibold text-base-content">
                        <Show
                          when={props.onSelectFailureClass}
                          fallback={
                            <>
                              <span>{item.label}</span>
                              <span class="rounded-sm bg-red-100 px-1.5 py-0.5 text-[11px] font-semibold tabular-nums text-red-800 dark:bg-red-900/40 dark:text-red-200">
                                {item.count}
                              </span>
                            </>
                          }
                        >
                          <button
                            type="button"
                            aria-pressed={isSelected()}
                            data-testid={`delivery-health-cause-filter-${item.failureClass}`}
                            title={
                              isSelected()
                                ? `Clear ${item.label} filter in Recent delivery activity (${item.count} in last ${failureWindowDays()} days)`
                                : `Filter Recent delivery activity by ${item.label} (${item.count} in last ${failureWindowDays()} days)`
                            }
                            onClick={() =>
                              props.onSelectFailureClass?.(isSelected() ? null : item.failureClass)
                            }
                            class={`inline-flex min-h-11 items-center gap-1.5 rounded-md border px-2 py-0.5 text-left text-xs font-semibold transition focus-visible:outline-hidden focus-visible:ring-2 focus-visible:ring-blue-500 focus-visible:ring-offset-1 sm:min-h-0 dark:focus-visible:ring-offset-surface ${
                              isSelected()
                                ? 'border-blue-500 bg-blue-50 text-blue-700 dark:border-blue-500/70 dark:bg-blue-950/40 dark:text-blue-300'
                                : 'border-border bg-surface-alt text-base-content hover:bg-surface-hover'
                            }`}
                          >
                            <span>{item.label}</span>
                            <span
                              class={`rounded-sm px-1.5 py-0.5 text-[11px] font-semibold tabular-nums ${
                                isSelected()
                                  ? 'bg-blue-100 text-blue-800 dark:bg-blue-900/50 dark:text-blue-200'
                                  : 'bg-red-100 text-red-800 dark:bg-red-900/40 dark:text-red-200'
                              }`}
                            >
                              {item.count}
                            </span>
                          </button>
                        </Show>
                        <Show when={item.notRetried}>
                          <span
                            class="rounded-sm border border-border px-1.5 py-0.5 text-[11px] font-medium text-base-content"
                            data-testid="delivery-health-not-retried"
                          >
                            Not retried
                          </span>
                        </Show>
                      </span>
                      <span class="text-xs leading-relaxed text-muted">{item.guidance}</span>
                    </li>
                  );
                }}
              </For>
            </ul>
            <Show when={failureBreakdown().some((item) => item.notRetried)}>
              <p
                class="mt-2 border-t border-border-subtle pt-2 text-xs leading-relaxed text-muted"
                data-testid="delivery-health-not-retried-note"
              >
                {ALERT_DESTINATIONS_DELIVERY_NOT_RETRIED_NOTE}
              </p>
            </Show>
          </div>
        </Show>

        <p class="mt-3 text-xs leading-relaxed text-muted">
          {getAlertDestinationsDeliveryRecoveryNote(props.health?.retrying)}
        </p>
      </Show>
    </Card>
  );
}
