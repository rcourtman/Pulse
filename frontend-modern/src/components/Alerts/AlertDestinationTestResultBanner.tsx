import { Show } from 'solid-js';
import AlertTriangleIcon from 'lucide-solid/icons/alert-triangle';
import CheckCircle2Icon from 'lucide-solid/icons/check-circle-2';
import CircleAlertIcon from 'lucide-solid/icons/circle-alert';

import {
  ALERT_DESTINATION_TEST_DETAILS_LABEL,
  ALERT_DESTINATION_TEST_DISMISS_LABEL,
  ALERT_DESTINATION_TEST_FAILED_LABEL,
  ALERT_DESTINATION_TEST_PASSED_LABEL,
  ALERT_DESTINATION_TEST_PAUSED_LABEL,
  ALERT_DESTINATION_TEST_STALE_NOTE,
  getAlertDeliveryLogFailureClassGuidance,
  getAlertDeliveryLogFailureClassLabel,
  isDeliveryFailureClassNotRetried,
  normalizeAlertDestinationTestFailureClass,
  type AlertDestinationTestResult,
} from '@/utils/alertDestinationsPresentation';

export interface AlertDestinationTestResultBannerProps {
  result: AlertDestinationTestResult;
  destinationLabel?: string;
  /** Replaces the general advice for the failure's class. */
  guidance?: string;
  onDismiss?: () => void;
  class?: string;
}

const CONTAINER_TONE_CLASSES: Record<AlertDestinationTestResult['status'], string> = {
  success:
    'border-emerald-300 bg-emerald-50 text-emerald-900 dark:border-emerald-800 dark:bg-emerald-950/30 dark:text-emerald-100',
  paused:
    'border-amber-300 bg-amber-50 text-amber-900 dark:border-amber-700 dark:bg-amber-950/30 dark:text-amber-100',
  error:
    'border-red-300 bg-red-50 text-red-900 dark:border-red-800 dark:bg-red-950/30 dark:text-red-100',
};

const ICON_TONE_CLASSES: Record<AlertDestinationTestResult['status'], string> = {
  success: 'text-emerald-700 dark:text-emerald-300',
  paused: 'text-amber-700 dark:text-amber-300',
  error: 'text-red-700 dark:text-red-300',
};

const STATUS_LABELS: Record<AlertDestinationTestResult['status'], string> = {
  success: ALERT_DESTINATION_TEST_PASSED_LABEL,
  paused: ALERT_DESTINATION_TEST_PAUSED_LABEL,
  error: ALERT_DESTINATION_TEST_FAILED_LABEL,
};

export function AlertDestinationTestResultBanner(props: AlertDestinationTestResultBannerProps) {
  const failureClass = () =>
    props.result.status === 'error'
      ? normalizeAlertDestinationTestFailureClass(props.result.failureClass)
      : null;
  const dismissLabel = () =>
    props.destinationLabel
      ? `Dismiss test result for ${props.destinationLabel}`
      : 'Dismiss test result';

  return (
    <div
      data-testid="destination-test-result"
      data-test-status={props.result.status}
      role={props.result.status === 'error' ? 'alert' : 'status'}
      class={`space-y-2 rounded-sm border px-3 py-2.5 text-xs leading-5 ${CONTAINER_TONE_CLASSES[props.result.status]} ${props.class ?? ''}`}
    >
      <div class="flex flex-wrap items-center justify-between gap-2">
        <div class="flex min-w-0 flex-wrap items-center gap-1.5">
          <Show when={props.result.status === 'success'}>
            <CheckCircle2Icon
              class={`h-4 w-4 shrink-0 ${ICON_TONE_CLASSES.success}`}
              aria-hidden="true"
            />
          </Show>
          <Show when={props.result.status === 'paused'}>
            <AlertTriangleIcon
              class={`h-4 w-4 shrink-0 ${ICON_TONE_CLASSES.paused}`}
              aria-hidden="true"
            />
          </Show>
          <Show when={props.result.status === 'error'}>
            <CircleAlertIcon
              class={`h-4 w-4 shrink-0 ${ICON_TONE_CLASSES.error}`}
              aria-hidden="true"
            />
          </Show>
          <span class="font-semibold">{STATUS_LABELS[props.result.status]}</span>
          <Show when={failureClass()}>
            {(cls) => (
              <>
                <span class="rounded-sm border border-red-300 bg-surface px-1.5 py-0.5 text-[11px] font-medium text-red-800 dark:border-red-800 dark:text-red-200">
                  {getAlertDeliveryLogFailureClassLabel(cls())}
                </span>
                <Show when={isDeliveryFailureClassNotRetried(cls())}>
                  <span class="rounded-sm bg-red-100 px-1.5 py-0.5 text-[11px] font-medium text-red-900 dark:bg-red-900/40 dark:text-red-100">
                    Not retried
                  </span>
                </Show>
              </>
            )}
          </Show>
        </div>

        <Show when={props.onDismiss}>
          {(onDismiss) => (
            <button
              type="button"
              aria-label={dismissLabel()}
              onClick={() => onDismiss()()}
              class="inline-flex min-h-11 shrink-0 items-center rounded-sm border border-current/25 bg-surface px-2.5 py-1 text-xs font-medium text-base-content transition-colors hover:bg-surface-hover focus-visible:outline-hidden focus-visible:ring-2 focus-visible:ring-blue-500 sm:min-h-0"
            >
              {ALERT_DESTINATION_TEST_DISMISS_LABEL}
            </button>
          )}
        </Show>
      </div>

      <p class="min-w-0 break-words">{props.result.message}</p>

      <Show when={failureClass()}>
        {(cls) => (
          <p class="min-w-0 break-words opacity-90">
            {props.guidance ?? getAlertDeliveryLogFailureClassGuidance(cls())}
          </p>
        )}
      </Show>

      <Show when={props.result.staleAfterEdit}>
        <p class="font-medium opacity-90">{ALERT_DESTINATION_TEST_STALE_NOTE}</p>
      </Show>

      <Show when={props.result.detail}>
        {(detail) => (
          <details class="min-w-0">
            <summary class="inline-flex min-h-11 cursor-pointer items-center text-xs font-medium underline-offset-2 hover:underline focus-visible:outline-hidden focus-visible:ring-2 focus-visible:ring-blue-500 sm:min-h-0">
              {ALERT_DESTINATION_TEST_DETAILS_LABEL}
            </summary>
            <pre class="mt-1.5 max-h-40 overflow-auto rounded-xs border border-border bg-surface p-2 font-mono text-[11px] leading-4 whitespace-pre-wrap break-all text-base-content">
              {detail()}
            </pre>
          </details>
        )}
      </Show>
    </div>
  );
}
