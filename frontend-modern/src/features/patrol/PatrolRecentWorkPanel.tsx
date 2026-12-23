import { For, Show, createMemo, createSignal, onCleanup, onMount } from 'solid-js';
import CheckCircleIcon from 'lucide-solid/icons/circle-check';
import RefreshIcon from 'lucide-solid/icons/refresh-cw';
import { getPatrolWorkReceipts, type PatrolWorkReceipt } from '@/api/patrolAttention';
import { Button } from '@/components/shared/Button';
import {
  formatActionName,
  getActionResourcePresentation,
  verificationTruthLabel,
} from '@/features/actions/actionPresentation';
import { formatRelativeTime } from '@/utils/format';
import { useRelativeTimeNow } from '@/utils/relativeTimeClock';

const RECEIPT_LIMIT = 6;

const formatRecentWorkError = (error: unknown): string =>
  error instanceof Error ? error.message : 'Verified work could not be loaded.';

export function PatrolRecentWorkPanel(props: { onInitialLoad?: () => void } = {}) {
  const now = useRelativeTimeNow();
  const [items, setItems] = createSignal<PatrolWorkReceipt[]>([]);
  const [loading, setLoading] = createSignal(true);
  const [error, setError] = createSignal('');
  const receipts = createMemo(() => items().slice(0, RECEIPT_LIMIT));

  const load = async (quiet = false) => {
    if (!quiet) setLoading(true);
    try {
      const response = await getPatrolWorkReceipts(RECEIPT_LIMIT);
      // Keep this secondary panel from taking down the primary workbench if an
      // older server or a partially available endpoint omits its receipts.
      setItems(Array.isArray(response.data) ? response.data : []);
      setError('');
    } catch (cause) {
      setError(formatRecentWorkError(cause));
    } finally {
      if (!quiet) setLoading(false);
    }
  };

  onMount(() => {
    let disposed = false;
    onCleanup(() => {
      disposed = true;
    });
    void load().then(() => {
      if (!disposed) props.onInitialLoad?.();
    });
    const refresh = () => {
      if (document.visibilityState === 'visible') void load(true);
    };
    const timer = window.setInterval(refresh, 30_000);
    document.addEventListener('visibilitychange', refresh);
    onCleanup(() => {
      window.clearInterval(timer);
      document.removeEventListener('visibilitychange', refresh);
    });
  });

  return (
    <Show when={error() || receipts().length > 0}>
      <section
        class="h-full overflow-hidden rounded-lg border border-border bg-surface"
        aria-labelledby="patrol-recent-work-title"
      >
        <div class="flex items-start justify-between gap-3 border-b border-border px-4 py-4 sm:px-5">
          <div>
            <h2 id="patrol-recent-work-title" class="text-base font-semibold text-base-content">
              Fixes that worked
            </h2>
            <p class="mt-1 max-w-3xl text-sm leading-5 text-muted">
              Patrol checked each of these again afterwards.
            </p>
          </div>
          <Button
            variant="secondary"
            size="sm"
            class="min-h-11 gap-1.5 sm:min-h-0"
            onClick={() => void load()}
            disabled={loading()}
            aria-label="Refresh recently handled work"
          >
            <RefreshIcon
              class={`h-4 w-4 ${loading() ? 'motion-safe:animate-spin' : ''}`}
              aria-hidden="true"
            />
            <span class="hidden sm:inline">Refresh</span>
          </Button>
        </div>

        <div aria-live="polite">
          <Show when={error()}>
            {(message) => (
              <div
                role="alert"
                class="m-4 flex flex-wrap items-center justify-between gap-3 rounded-md border border-red-200 bg-red-50 px-4 py-3 text-sm text-red-800 dark:border-red-800/60 dark:bg-red-950/30 dark:text-red-200"
              >
                <div class="min-w-0 flex-1">
                  <p class="font-semibold">Verified work is unavailable</p>
                  <p class="mt-1 text-xs leading-5">{message()}</p>
                </div>
                <Button
                  variant="secondary"
                  size="sm"
                  class="min-h-11 shrink-0 sm:min-h-0"
                  disabled={loading()}
                  onClick={() => void load()}
                >
                  {loading() ? 'Retrying…' : 'Retry'}
                </Button>
              </div>
            )}
          </Show>

          <Show
            when={!loading() || receipts().length > 0}
            fallback={
              <p role="status" class="px-4 py-8 text-center text-sm text-muted">
                Loading verified work…
              </p>
            }
          >
            <Show
              when={receipts().length > 0}
              fallback={
                <div class="flex min-h-24 items-start gap-3 px-4 py-4 sm:px-5">
                  <CheckCircleIcon class="mt-0.5 h-5 w-5 shrink-0 text-muted" aria-hidden="true" />
                  <div>
                    <h3 class="text-sm font-semibold text-base-content">
                      No verified outcomes yet
                    </h3>
                    <p class="mt-1 text-xs leading-5 text-muted">
                      Patrol records a receipt after an issue is resolved and the expected result is
                      confirmed.
                    </p>
                  </div>
                </div>
              }
            >
              <ol class="divide-y divide-border" aria-label="Verified Patrol receipts">
                <For each={receipts()}>
                  {(item) => {
                    const resolvedName = item.resourceName.trim();
                    const resource = getActionResourcePresentation(
                      item.resourceId,
                      resolvedName && resolvedName !== item.resourceId.trim()
                        ? {
                            id: item.resourceId,
                            name: resolvedName,
                            type: item.resourceType ?? '',
                          }
                        : undefined,
                    );
                    return (
                      <li class="flex items-start gap-3 px-4 py-3 sm:px-5">
                        <CheckCircleIcon
                          class="mt-0.5 h-5 w-5 shrink-0 text-emerald-500"
                          aria-hidden="true"
                        />
                        <div class="min-w-0 flex-1">
                          <div class="flex flex-wrap items-center gap-x-2 gap-y-1">
                            <span class="text-xs font-semibold uppercase tracking-wide text-emerald-700 dark:text-emerald-300">
                              Verified
                            </span>
                            <span class="text-xs text-muted">
                              {formatRelativeTime(item.verifiedAt, { compact: true, now: now() })}
                            </span>
                          </div>
                          <p class="mt-1 text-sm font-semibold text-base-content">
                            {formatActionName(item.capabilityName)} completed
                          </p>
                          <p class="mt-1 text-xs leading-5 text-muted">
                            {verificationTruthLabel('confirmed', item.evidenceClass)}
                          </p>
                          <p class="mt-1 truncate text-xs font-medium text-base-content">
                            {resource.label}
                            <Show when={resource.detail}>
                              {(detail) => <span class="text-muted"> · {detail()}</span>}
                            </Show>
                          </p>
                        </div>
                      </li>
                    );
                  }}
                </For>
              </ol>
            </Show>
          </Show>
        </div>
      </section>
    </Show>
  );
}

export default PatrolRecentWorkPanel;
