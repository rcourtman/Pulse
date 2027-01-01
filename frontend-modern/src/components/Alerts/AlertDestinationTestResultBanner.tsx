import { createEffect, on, Show, type Accessor } from 'solid-js';
import AlertTriangleIcon from 'lucide-solid/icons/alert-triangle';
import CheckCircle2Icon from 'lucide-solid/icons/check-circle-2';
import CircleAlertIcon from 'lucide-solid/icons/circle-alert';

import { presentationPolicyIsReadOnly } from '@/stores/sessionPresentationPolicy';
import {
  sessionCanReadSystemSettings,
  sessionCanWriteAlertPolicy,
} from '@/stores/sessionSettingsCapabilities';
import {
  ALERT_DESTINATION_TEST_DETAILS_LABEL,
  ALERT_DESTINATION_TEST_STALE_NOTE,
  getAlertDeliveryLogDiagnosis,
  getAlertDestinationTestDismissDescription,
  getAlertDestinationTestDismissLabel,
  getAlertDestinationTestLabel,
  getAlertDestinationTestPausedGuidance,
  getAlertPrivateAddressDiagnosis,
  isDeliveryFailureClassNotRetried,
  PARTIAL_EMAIL_LABEL,
  PRIVATE_WEBHOOK_SETTINGS_URL,
  normalizeAlertDestinationTestFailureClass,
  type AlertDestinationTestResult,
} from '@/utils/alertDestinationsPresentation';

// A pending test disables its button, which can drop keyboard focus onto the
// page. Keep the result and the button together unless the user has moved on.
export function createDestinationTestFocus(testing: Accessor<boolean>) {
  let button: HTMLButtonElement | undefined;
  let banner: HTMLDivElement | undefined;

  createEffect(
    on(testing, (busy, wasBusy) => {
      if (busy || !wasBusy || !button?.isConnected || button.disabled || !banner?.isConnected)
        return;
      if (document.activeElement !== document.body && document.activeElement !== button) return;
      const inView = (el: HTMLElement) => {
        const rect = el.getBoundingClientRect();
        return rect.top < window.innerHeight && rect.bottom > 0;
      };
      if (!inView(button) && !inView(banner)) return;
      button.focus({ preventScroll: true });
      button.scrollIntoView?.({ block: 'nearest' });
      banner.scrollIntoView?.({ block: 'nearest' });
    }),
  );

  return {
    setButton: (el: HTMLButtonElement) => {
      button = el;
    },
    setBanner: (el: HTMLDivElement) => {
      banner = el;
    },
    returnFocus: () => {
      button?.focus({ preventScroll: true });
      button?.scrollIntoView?.({ block: 'nearest' });
    },
  };
}

export interface AlertDestinationTestResultBannerProps {
  result: AlertDestinationTestResult;
  destinationType: 'email' | 'apprise' | 'webhook';
  destinationLabel?: string;
  focus?: ReturnType<typeof createDestinationTestFocus>;
  /** Replaces the general advice for the failure's class. */
  guidance?: string;
  onDismiss?: () => void;
  class?: string;
}

type TestResultTone = 'success' | 'warning' | 'error';
const CONTAINER_TONE_CLASSES: Record<TestResultTone, string> = {
  success:
    'border-emerald-300 bg-emerald-50 text-emerald-900 dark:border-emerald-800 dark:bg-emerald-950/30 dark:text-emerald-100',
  warning:
    'border-amber-300 bg-amber-50 text-amber-900 dark:border-amber-700 dark:bg-amber-950/30 dark:text-amber-100',
  error:
    'border-red-300 bg-red-50 text-red-900 dark:border-red-800 dark:bg-red-950/30 dark:text-red-100',
};

const ICON_TONE_CLASSES: Record<TestResultTone, string> = {
  success: 'text-emerald-700 dark:text-emerald-300',
  warning: 'text-amber-700 dark:text-amber-300',
  error: 'text-red-700 dark:text-red-300',
};

export function AlertDestinationTestResultBanner(props: AlertDestinationTestResultBannerProps) {
  const failureClass = () =>
    props.result.status === 'error'
      ? normalizeAlertDestinationTestFailureClass(props.result.failureClass)
      : null;
  const notRetried = () => {
    const cause = failureClass();
    return cause && isDeliveryFailureClassNotRetried(cause);
  };
  const partial = () =>
    props.destinationType === 'email' &&
    failureClass() === 'rejected' &&
    props.result.someRecipientsRefused;
  const mailResult = () =>
    partial() ||
    (props.destinationType === 'email' &&
      failureClass() === 'rejected' &&
      props.result.emailRefusal);
  const tone = (): TestResultTone => {
    const status = props.result.status;
    return status === 'paused' || partial() ? 'warning' : status;
  };
  const privateAddress = () =>
    getAlertPrivateAddressDiagnosis(props.result, sessionCanReadSystemSettings());
  const diagnosis = () => {
    const blocked = privateAddress();
    if (blocked) return blocked;
    if (partial()) {
      return {
        label: PARTIAL_EMAIL_LABEL,
        step: 'Check the refused addresses in Technical details.',
      };
    }
    return getAlertDeliveryLogDiagnosis({
      type: props.destinationType,
      failureClass: failureClass() ?? undefined,
      connectionIssue: props.result.connectionIssue,
      emailRefusal: props.result.emailRefusal,
    });
  };
  // A classified failure has one cause and one next step. Preserve the
  // server's wording for inspection. With no class it is the only explanation.
  const message = () => {
    if (props.result.status === 'paused') {
      return getAlertDestinationTestPausedGuidance(
        !presentationPolicyIsReadOnly() && sessionCanWriteAlertPolicy(),
      );
    }
    return failureClass() ? undefined : props.result.message;
  };
  const diagnostic = () => {
    if (partial() && props.result.detail) return props.result.detail;
    return [failureClass() && props.result.message, props.result.detail].filter(Boolean).join('\n');
  };

  return (
    <div
      ref={(el) => props.focus?.setBanner(el)}
      data-testid="destination-test-result"
      data-test-status={props.result.status}
      role={props.result.status === 'error' ? 'alert' : 'status'}
      class={`space-y-2 rounded-sm border px-3 py-2.5 text-xs leading-5 ${CONTAINER_TONE_CLASSES[tone()]} ${props.class ?? ''}`}
    >
      <div class="flex items-center justify-between gap-2">
        <div class="flex min-w-0 flex-wrap items-center gap-1.5">
          <span class="inline-flex min-w-0 items-center gap-1.5">
            <Show when={props.result.status === 'success'}>
              <CheckCircle2Icon
                class={`h-4 w-4 shrink-0 ${ICON_TONE_CLASSES.success}`}
                aria-hidden="true"
              />
            </Show>
            <Show when={tone() === 'warning'}>
              <AlertTriangleIcon
                class={`h-4 w-4 shrink-0 ${ICON_TONE_CLASSES.warning}`}
                aria-hidden="true"
              />
            </Show>
            <Show when={tone() === 'error'}>
              <CircleAlertIcon
                class={`h-4 w-4 shrink-0 ${ICON_TONE_CLASSES.error}`}
                aria-hidden="true"
              />
            </Show>
            <span class="font-semibold">
              {mailResult() ? diagnosis().label : getAlertDestinationTestLabel(props.result.status)}
            </span>
          </span>
          <Show when={failureClass() && !mailResult()}>
            <span class="rounded-sm border border-red-300 bg-surface px-1.5 py-0.5 text-[11px] font-medium text-red-800 dark:border-red-800 dark:text-red-200">
              {diagnosis().label}
            </span>
          </Show>
        </div>

        <Show when={props.onDismiss}>
          {(onDismiss) => (
            <button
              type="button"
              aria-label={getAlertDestinationTestDismissDescription(props.destinationLabel)}
              onClick={() => {
                const focus = props.focus;
                onDismiss()();
                focus?.returnFocus();
              }}
              class="inline-flex min-h-11 shrink-0 items-center rounded-sm border border-current/25 bg-surface px-2.5 py-1 text-xs font-medium text-base-content transition-colors hover:bg-surface-hover focus-visible:outline-hidden focus-visible:ring-2 focus-visible:ring-blue-500 sm:min-h-0"
            >
              {getAlertDestinationTestDismissLabel()}
            </button>
          )}
        </Show>
      </div>

      <Show when={message()}>{(text) => <p class="min-w-0 break-words">{text()}</p>}</Show>

      <Show when={failureClass()}>
        <p class="min-w-0 break-words opacity-90">{props.guidance ?? diagnosis().step}</p>
      </Show>

      {/* A new tab keeps the form the user is filling in. */}
      <Show when={privateAddress() && sessionCanReadSystemSettings()}>
        <a
          href={PRIVATE_WEBHOOK_SETTINGS_URL}
          target="_blank"
          rel="noopener noreferrer"
          class="inline-flex min-h-11 items-center font-medium underline underline-offset-2 sm:min-h-0"
        >
          Open network settings
        </a>
      </Show>

      <Show when={props.result.staleAfterEdit}>
        <p class="font-medium opacity-90">{ALERT_DESTINATION_TEST_STALE_NOTE}</p>
      </Show>

      <Show when={diagnostic()}>
        {(detail) => (
          <details class="min-w-0">
            <summary class="min-h-11 w-fit cursor-pointer rounded-xs py-3 text-xs font-medium underline decoration-current/40 underline-offset-2 hover:decoration-current focus-visible:outline-hidden focus-visible:ring-2 focus-visible:ring-blue-500 sm:min-h-0 sm:py-0">
              {ALERT_DESTINATION_TEST_DETAILS_LABEL}
            </summary>
            <Show when={notRetried()}>
              <span class="mt-1 block font-medium">Not retried</span>
            </Show>
            <pre class="mt-1.5 max-h-40 overflow-auto rounded-xs border border-border bg-surface p-2 font-mono text-[11px] leading-4 whitespace-pre-wrap text-base-content [overflow-wrap:anywhere]">
              {detail()}
            </pre>
          </details>
        )}
      </Show>
    </div>
  );
}
