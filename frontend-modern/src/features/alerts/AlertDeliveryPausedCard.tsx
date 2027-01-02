import { Show } from 'solid-js';
import { A } from '@solidjs/router';
import BellOffIcon from 'lucide-solid/icons/bell-off';
import RefreshCwIcon from 'lucide-solid/icons/refresh-cw';

import { Card } from '@/components/shared/Card';
import { presentationPolicyIsReadOnly } from '@/stores/sessionPresentationPolicy';
import {
  sessionCanAccessAlertDestinations,
  sessionCanWriteAlertPolicy,
} from '@/stores/sessionSettingsCapabilities';
import {
  type AlertDestinationsDeliveryPausedReason,
  getAlertDestinationsDeliveryPausedActionLabel,
  getAlertDestinationsDeliveryPausedDescription,
  getAlertDestinationsDeliveryPausedTitle,
  getAlertDestinationsDeliverySetupLinkLabel,
} from '@/utils/alertDestinationsPresentation';

interface AlertDeliveryPausedCardProps {
  reason: AlertDestinationsDeliveryPausedReason;
  activating: boolean;
  onActivate: () => void;
  // The overview states the gate once for every listed alert and links to
  // where destinations are set up; the destinations tab is that place.
  surface?: 'destinations' | 'overview';
  setupHref?: string;
  // Nothing is set up to receive alerts, so only setup is offered.
  setupFirst?: boolean;
}

// Shown wherever notification delivery being gated off changes what the user
// should believe. Without it a user configures a destination, sends a passing
// test, and never learns that live alerts are being dropped before they reach
// the queue; on the overview it replaces a warning repeated on every alert.
export function AlertDeliveryPausedCard(props: AlertDeliveryPausedCardProps) {
  const canOpenSetup = () => !presentationPolicyIsReadOnly() && sessionCanAccessAlertDestinations();
  // Mirrors POST /api/alerts/activate (`requireAlertPolicyManager` + `ScopeMonitoringWrite`) and read-only policy.
  const canManageDelivery = () => !presentationPolicyIsReadOnly() && sessionCanWriteAlertPolicy();
  const canActivateDelivery = () => !props.setupFirst && canManageDelivery();

  return (
    <Card
      tone="warning"
      padding="none"
      class="border-amber-200 px-3 py-2 dark:border-amber-800"
      role="alert"
    >
      <div class="flex flex-col gap-2 sm:flex-row sm:items-center sm:justify-between sm:gap-3">
        <div class="flex min-w-0 items-start gap-2.5">
          <BellOffIcon
            class="mt-0.5 h-4 w-4 shrink-0 text-amber-700 dark:text-amber-300"
            aria-hidden="true"
          />
          <div class="min-w-0">
            <h2 class="text-xs font-semibold text-amber-900 dark:text-amber-100">
              {getAlertDestinationsDeliveryPausedTitle()}
            </h2>
            <p class="mt-0.5 text-xs leading-snug text-amber-800 dark:text-amber-200">
              {getAlertDestinationsDeliveryPausedDescription(
                props.reason,
                props.surface,
                canManageDelivery(),
              )}
            </p>
          </div>
        </div>
        <Show when={(props.setupHref && canOpenSetup()) || canActivateDelivery()}>
          <div class="flex shrink-0 flex-wrap items-center gap-2.5">
            <Show when={canOpenSetup() ? props.setupHref : undefined}>
              {(href) => (
                <A
                  href={href()}
                  class="inline-flex min-h-11 items-center rounded-sm text-xs font-medium text-amber-800 underline underline-offset-2 hover:text-amber-900 focus-visible:outline-solid focus-visible:outline-2 focus-visible:outline-offset-2 focus-visible:outline-blue-500 sm:min-h-0 dark:text-amber-200 dark:hover:text-amber-100"
                >
                  {getAlertDestinationsDeliverySetupLinkLabel()}
                </A>
              )}
            </Show>
            <Show when={canActivateDelivery()}>
              <button
                type="button"
                class="inline-flex min-h-11 shrink-0 items-center justify-center gap-1.5 rounded-md border border-amber-300 bg-transparent px-2.5 py-1 text-xs font-medium text-amber-800 transition hover:bg-amber-100 focus-visible:outline-solid focus-visible:outline-2 focus-visible:outline-offset-2 focus-visible:outline-blue-500 disabled:cursor-not-allowed disabled:opacity-50 sm:min-h-0 dark:border-amber-700 dark:text-amber-200 dark:hover:bg-amber-900/30"
                disabled={props.activating}
                aria-busy={props.activating}
                onClick={props.onActivate}
              >
                <Show when={props.activating}>
                  <RefreshCwIcon class="h-3.5 w-3.5 animate-spin" aria-hidden="true" />
                </Show>
                {getAlertDestinationsDeliveryPausedActionLabel()}
              </button>
            </Show>
          </div>
        </Show>
      </div>
    </Card>
  );
}
