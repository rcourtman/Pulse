import { createEffect, createMemo, createSignal, onCleanup, onMount, Show } from 'solid-js';
import CreditCardIcon from 'lucide-solid/icons/credit-card';
import { ExternalTextLink } from '@/components/shared/ExternalTextLink';
import { InlineNotice } from '@/components/shared/InlineNotice';
import {
  commercialPosture,
  commercialPostureLoaded,
  loadCommercialPosture,
} from '@/stores/licenseCommercial';
import { sessionPresentationPolicyResolved } from '@/stores/sessionPresentationPolicy';
import { getPaymentFailedNotice } from '@/utils/licensePresentation';

const DISMISSED_KEY_PREFIX = 'paymentFailedBannerDismissed:';
const RECHECK_INTERVAL_MS = 60_000;

/**
 * Global banner for a Pro subscription whose last payment failed. The licence
 * server keeps paid features on for a grace period, and until now the only
 * sign of it was a small "Grace until" line in Settings. Tell the customer
 * while there is still time to fix it, and where. Many subscriptions are paid
 * by PayPal, so the wording says payment method, not card.
 */
export function PaymentFailedBanner() {
  const [dismissedKey, setDismissedKey] = createSignal<string | null>(null);

  const notice = createMemo(() => getPaymentFailedNotice(commercialPosture()));

  // Dismissal is per browser session and per grace window, so a later failed
  // payment shows the banner again.
  const dismissalKey = createMemo(() =>
    notice() ? DISMISSED_KEY_PREFIX + (commercialPosture()?.payment_grace_end ?? 'unknown') : null,
  );
  const dismissed = createMemo(() => {
    const key = dismissalKey();
    if (!key) return false;
    return dismissedKey() === key || sessionStorage.getItem(key) === 'true';
  });

  // A failed payment is service continuity, not an upgrade prompt, so load
  // the posture this banner depends on even where upgrade prompts are off.
  createEffect(() => {
    if (sessionPresentationPolicyResolved() && !commercialPostureLoaded()) {
      void loadCommercialPosture();
    }
  });

  onMount(() => {
    // Once the card is updated the payment is retried and the licence
    // returns to active. Re-check so the banner clears without a reload.
    const timer = setInterval(() => {
      if (commercialPosture()?.payment_failed) {
        void loadCommercialPosture(true);
      }
    }, RECHECK_INTERVAL_MS);
    onCleanup(() => clearInterval(timer));
  });

  const handleDismiss = () => {
    const key = dismissalKey();
    if (!key) return;
    setDismissedKey(key);
    sessionStorage.setItem(key, 'true');
  };

  return (
    <Show when={!dismissed() && notice()}>
      {(activeNotice) => (
        <InlineNotice
          role="status"
          tone="warning"
          layout="banner"
          icon={<CreditCardIcon class="h-4 w-4" aria-hidden="true" />}
          onDismiss={handleDismiss}
          dismissLabel="Dismiss failed payment notice"
          dismissTitle="Dismiss for this session"
        >
          <span class="font-medium">{activeNotice().title}.</span> {activeNotice().body}{' '}
          <ExternalTextLink
            href={activeNotice().actionUrl}
            variant="inlineInherit"
            class="font-semibold"
          >
            {activeNotice().actionLabel}
          </ExternalTextLink>{' '}
          to keep them.
        </InlineNotice>
      )}
    </Show>
  );
}
