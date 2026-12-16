import { For, Show } from 'solid-js';
import AlertTriangle from 'lucide-solid/icons/alert-triangle';

import type { ThresholdPairIssue } from '@/features/alerts/thresholds/helpers';

interface ThresholdPairValidationBannerProps {
  id?: string;
  issues: readonly ThresholdPairIssue[];
  class?: string;
  hideQuickFixes?: boolean;
}

export function ThresholdPairValidationBanner(props: ThresholdPairValidationBannerProps) {
  return (
    <Show when={props.issues.length > 0}>
      <div
        id={props.id}
        role="alert"
        class={`rounded-md border border-red-300 bg-red-50 px-3 py-2.5 text-xs text-red-800 dark:border-red-800/70 dark:bg-red-950/40 dark:text-red-200 ${props.class ?? 'mt-3'}`}
      >
        <div class="space-y-2">
          <For each={props.issues}>
            {(issue) => (
              <div class="flex flex-col gap-2 sm:flex-row sm:items-center sm:justify-between">
                <div class="flex items-start gap-2">
                  <AlertTriangle
                    class="mt-0.5 h-4 w-4 shrink-0 text-red-600 dark:text-red-400"
                    aria-hidden="true"
                  />
                  <span class="font-medium leading-5">{issue.message}</span>
                </div>
                <Show when={!props.hideQuickFixes && issue.quickFixes.length > 0}>
                  <div class="flex shrink-0 flex-wrap items-center gap-2">
                    <For each={issue.quickFixes}>
                      {(fix) => (
                        <button
                          type="button"
                          onClick={fix.apply}
                          class="min-h-11 rounded-md border border-red-300 bg-surface px-2.5 py-1 text-xs font-medium text-red-800 transition-colors hover:bg-red-100 focus:outline-hidden focus-visible:ring-2 focus-visible:ring-red-500 dark:border-red-700 dark:bg-red-950/60 dark:text-red-100 dark:hover:bg-red-900/60 sm:min-h-0"
                        >
                          {fix.label}
                        </button>
                      )}
                    </For>
                  </div>
                </Show>
              </div>
            )}
          </For>
        </div>
      </div>
    </Show>
  );
}
