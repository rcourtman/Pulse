import { createMemo, Show } from 'solid-js';
import RefreshCwIcon from 'lucide-solid/icons/refresh-cw';
import ShieldAlertIcon from 'lucide-solid/icons/shield-alert';
import SettingsIcon from 'lucide-solid/icons/settings';
import { AnimatedNumber } from '@/components/shared/AnimatedNumber';
import { formatRelativeTime } from '@/utils/format';
import { useRelativeTimeNow } from '@/utils/relativeTimeClock';
import { getAIProviderDisplayName } from '@/utils/aiProviderPresentation';
import { getPatrolSetupAction } from '@/utils/patrolRuntimeActions';
import {
  resolvePatrolBlockedActionCause,
  type PatrolIntelligenceState,
} from './usePatrolIntelligenceState';
import { sessionCanOpenPatrolSettingsLinks } from './patrolSessionAccess';

// Strip a provider prefix ("deepseek:deepseek-v4-flash" -> "deepseek-v4-flash")
// so the model id reads cleanly to operators without losing the provider
// label that's already rendered alongside it.
function modelIdWithoutProviderPrefix(modelId: string | undefined): string {
  if (!modelId) return '';
  const colonIndex = modelId.indexOf(':');
  return colonIndex > 0 ? modelId.substring(colonIndex + 1) : modelId;
}

export function PatrolIntelligenceBanners(props: { state: PatrolIntelligenceState }) {
  const state = props.state;
  // Patrol status re-reads keep the same blocked time while Patrol stays
  // paused, so the Blocked age reads the shared clock.
  const now = useRelativeTimeNow();
  const setupAction = createMemo(() =>
    getPatrolSetupAction(
      resolvePatrolBlockedActionCause(state.blockedCause(), state.patrolReadiness()?.cause),
    ),
  );
  const canOpenSettings = createMemo(() => sessionCanOpenPatrolSettingsLinks());
  const shouldShowReadinessAction = createMemo(
    () => canOpenSettings() && state.patrolReadiness()?.status !== 'not_ready',
  );

  return (
    <>
      <Show when={state.patrolStream.isStreaming()}>
        <div class="shrink-0 bg-blue-50 dark:bg-blue-900/25 border-b border-blue-200 dark:border-blue-800 px-4 py-2">
          <div class="flex items-center justify-between gap-3 text-sm">
            <div
              role="status"
              aria-live="polite"
              class="flex min-w-0 flex-wrap items-center gap-x-3 gap-y-1.5"
            >
              <div class="flex items-center gap-2">
                <div
                  class="w-2 h-2 rounded-full bg-blue-600 dark:bg-blue-400 motion-safe:animate-pulse"
                  aria-hidden="true"
                />
                <span class="font-medium text-blue-800 dark:text-blue-200">Patrol running</span>
              </div>
              <Show when={state.patrolStream.phase()}>
                <span class="text-blue-700 dark:text-blue-300">{state.patrolStream.phase()}</span>
              </Show>
              <Show when={state.patrolStream.currentTool()}>
                <span class="text-blue-800 dark:text-blue-200 font-mono text-xs bg-blue-100 dark:bg-blue-900/40 px-1.5 py-0.5 rounded-sm">
                  {state.patrolStream.currentTool()}
                </span>
              </Show>
            </div>
            <Show when={state.patrolStream.tokens() > 0}>
              <span class="shrink-0 text-blue-700 dark:text-blue-300 text-xs tabular-nums">
                <AnimatedNumber
                  value={state.patrolStream.tokens()}
                  format={(value) => Math.round(value).toLocaleString()}
                />{' '}
                tokens
              </span>
            </Show>
          </div>
        </div>
      </Show>

      <Show when={state.patrolLoadError()}>
        <div
          role="alert"
          class="shrink-0 border-b border-amber-200 bg-amber-50 px-4 py-3 dark:border-amber-800 dark:bg-amber-900/25"
        >
          <div class="flex flex-wrap items-center justify-between gap-3">
            <div>
              <p class="text-sm font-semibold text-amber-900 dark:text-amber-100">
                Patrol could not refresh
              </p>
              <p class="text-xs text-amber-800 dark:text-amber-200">
                Last known issues are shown if available.
              </p>
            </div>
            <button
              type="button"
              onClick={() => void state.handleRefreshPatrol()}
              disabled={state.isManualRefreshRunning()}
              aria-busy={state.isManualRefreshRunning()}
              class="inline-flex min-h-11 items-center justify-center gap-2 rounded-md border border-amber-300 bg-amber-100 px-3 py-1.5 text-xs font-semibold text-amber-900 transition-colors hover:bg-amber-200 focus:outline-hidden focus-visible:ring-2 focus-visible:ring-amber-600 disabled:cursor-wait disabled:opacity-60 sm:min-h-0 dark:border-amber-700 dark:bg-amber-900/35 dark:text-amber-100 dark:hover:bg-amber-900/55"
            >
              <RefreshCwIcon
                class={`h-3.5 w-3.5 ${state.isManualRefreshRunning() ? 'motion-safe:animate-spin' : ''}`}
                aria-hidden="true"
              />
              Retry
            </button>
          </div>
        </div>
      </Show>

      <Show
        when={
          state.showReadinessBanner() &&
          !state.showBlockedBanner() &&
          !state.shouldShowPatrolSetupOnly()
        }
      >
        <div
          role={state.patrolReadiness()?.status === 'not_ready' ? 'alert' : 'status'}
          class={`shrink-0 border-b px-4 py-3 ${
            state.patrolReadiness()?.status === 'not_ready'
              ? 'bg-red-50 dark:bg-red-950/25 border-red-200 dark:border-red-800'
              : 'bg-amber-50 dark:bg-amber-900/25 border-amber-200 dark:border-amber-800'
          }`}
        >
          <div class="flex flex-wrap items-center justify-between gap-3">
            <div class="flex items-start gap-3">
              <div
                class={`shrink-0 p-1.5 rounded-md ${
                  state.patrolReadiness()?.status === 'not_ready'
                    ? 'bg-red-100 dark:bg-red-900/25'
                    : 'bg-amber-100 dark:bg-amber-900/25'
                }`}
              >
                <ShieldAlertIcon
                  class={`w-4 h-4 ${
                    state.patrolReadiness()?.status === 'not_ready'
                      ? 'text-red-700 dark:text-red-300'
                      : 'text-amber-800 dark:text-amber-200'
                  }`}
                  aria-hidden="true"
                />
              </div>
              <div>
                <p
                  class={`text-sm font-semibold ${
                    state.patrolReadiness()?.status === 'not_ready'
                      ? 'text-red-900 dark:text-red-100'
                      : 'text-amber-900 dark:text-amber-100'
                  }`}
                >
                  {state.patrolReadiness()?.status === 'not_ready'
                    ? 'Patrol model issue'
                    : 'Patrol model warning'}
                </p>
                <p
                  class={`text-xs ${
                    state.patrolReadiness()?.status === 'not_ready'
                      ? 'text-red-700 dark:text-red-200'
                      : 'text-amber-800 dark:text-amber-200'
                  }`}
                >
                  {state.patrolReadiness()?.summary}
                </p>
                {/* Keep the Patrol page at operator level: show the provider
                    and model that need attention, while raw diagnostics stay
                    in Provider & Models. */}
                <Show when={state.patrolReadiness()?.provider || state.patrolReadiness()?.model}>
                  <p
                    class={`text-xs mt-1 ${
                      state.patrolReadiness()?.status === 'not_ready'
                        ? 'text-red-700 dark:text-red-200'
                        : 'text-amber-800 dark:text-amber-200'
                    }`}
                  >
                    <Show when={state.patrolReadiness()?.provider}>
                      <span class="font-medium">Provider:</span>{' '}
                      {getAIProviderDisplayName(state.patrolReadiness()!.provider!)}
                    </Show>
                    <Show
                      when={state.patrolReadiness()?.provider && state.patrolReadiness()?.model}
                    >
                      {' · '}
                    </Show>
                    <Show when={state.patrolReadiness()?.model}>
                      <span class="font-medium">Model:</span>{' '}
                      <code class="font-mono">
                        {modelIdWithoutProviderPrefix(state.patrolReadiness()!.model)}
                      </code>
                    </Show>
                    <Show
                      when={
                        state.patrolPreflight()?.duration_ms !== undefined &&
                        state.patrolPreflight()!.duration_ms > 0
                      }
                    >
                      {' · '}
                      <span class="font-medium">Model check:</span>{' '}
                      {(state.patrolPreflight()!.duration_ms / 1000).toFixed(1)}s
                    </Show>
                  </p>
                </Show>
                <Show when={state.patrolPreflight()?.recommendation}>
                  <p
                    class={`text-xs mt-1 italic ${
                      state.patrolReadiness()?.status === 'not_ready'
                        ? 'text-red-700 dark:text-red-200'
                        : 'text-amber-800 dark:text-amber-200'
                    }`}
                  >
                    {state.patrolPreflight()!.recommendation}
                  </p>
                </Show>
              </div>
            </div>
            <Show when={shouldShowReadinessAction()}>
              <a
                href={setupAction().href}
                class="inline-flex min-h-11 items-center justify-center gap-2 rounded-md border border-amber-300 bg-amber-100 px-3 py-1.5 text-xs font-semibold text-amber-900 transition-colors hover:bg-amber-200 focus:outline-hidden focus-visible:ring-2 focus-visible:ring-amber-600 sm:min-h-0 dark:border-amber-700 dark:bg-amber-900/35 dark:text-amber-100 dark:hover:bg-amber-900/55"
              >
                <SettingsIcon class="w-3.5 h-3.5" aria-hidden="true" />
                {setupAction().label}
              </a>
            </Show>
          </div>
        </div>
      </Show>

      <Show when={state.showBlockedBanner()}>
        <div
          role="alert"
          class="shrink-0 bg-amber-50 dark:bg-amber-900/25 border-b border-amber-200 dark:border-amber-800 px-4 py-3"
        >
          <div class="flex flex-wrap items-center justify-between gap-3">
            <div class="flex items-start gap-3">
              <div class="shrink-0 p-1.5 bg-amber-100 dark:bg-amber-900/25 rounded-md">
                <ShieldAlertIcon
                  class="w-4 h-4 text-amber-800 dark:text-amber-200"
                  aria-hidden="true"
                />
              </div>
              <div>
                <p class="text-sm font-semibold text-amber-900 dark:text-amber-100">
                  Patrol paused
                </p>
                <p class="text-xs text-amber-800 dark:text-amber-200">{state.blockedReason()}</p>
                <Show when={state.blockedAt()}>
                  <p class="text-[10px] text-amber-800 dark:text-amber-200">
                    Blocked {formatRelativeTime(state.blockedAt(), { compact: true, now: now() })}
                  </p>
                </Show>
              </div>
            </div>
            <Show when={canOpenSettings()}>
              <div class="flex items-center gap-2">
                <a
                  href={setupAction().href}
                  class="inline-flex min-h-11 items-center justify-center gap-2 rounded-md border border-amber-300 bg-amber-100 px-3 py-1.5 text-xs font-semibold text-amber-900 transition-colors hover:bg-amber-200 focus:outline-hidden focus-visible:ring-2 focus-visible:ring-amber-600 sm:min-h-0 dark:border-amber-700 dark:bg-amber-900/35 dark:text-amber-100 dark:hover:bg-amber-900/55"
                >
                  <SettingsIcon class="w-3.5 h-3.5" aria-hidden="true" />
                  {setupAction().label}
                </a>
              </div>
            </Show>
          </div>
        </div>
      </Show>
    </>
  );
}
