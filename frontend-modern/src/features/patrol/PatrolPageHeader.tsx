import { A } from '@solidjs/router';
import { Show, createMemo, createSignal, type Component } from 'solid-js';
import RefreshCwIcon from 'lucide-solid/icons/refresh-cw';
import SettingsIcon from 'lucide-solid/icons/settings';
import { PulsePatrolLogo } from '@/components/Brand/PulsePatrolLogo';
import { FeaturePreviewTag } from '@/components/FeatureRelease';
import { settingsTabPath } from '@/components/Settings/settingsNavigationModel';
import { Button } from '@/components/shared/Button';
import { InlineNotice } from '@/components/shared/InlineNotice';
import { PageHeader } from '@/components/shared/PageHeader';
import { SUMMARY_PATH } from '@/routing/resourceLinks';
import { aiAvailabilityStore } from '@/stores/aiAvailability';
import { summaryListsNeeds } from '@/stores/patrolAvailability';
import { patrolRoundsStore } from '@/stores/patrolRounds';
import { formatRelativeTime } from '@/utils/format';
import {
  describePatrolRound,
  patrolLooks,
  PATROL_PAGE_TITLE,
} from '@/utils/patrolPagePresentation';
import { useRelativeTimeNow } from '@/utils/relativeTimeClock';
import { showError } from '@/utils/toast';
import { countPatrolNeedsYou } from './patrolPresence';
import {
  sessionCanManagePatrolObjectives,
  sessionCanOpenPatrolSettingsLinks,
} from './patrolSessionAccess';

/** Patrol's name, and how things are in one sentence. */
export const PatrolPageHeader: Component = () => {
  patrolRoundsStore.use();
  const now = useRelativeTimeNow();
  const [busy, setBusy] = createSignal(false);
  const rounds = patrolRoundsStore.rounds;
  const canChange = createMemo(() => sessionCanManagePatrolObjectives());

  const change = async (what: Parameters<typeof patrolRoundsStore.change>[0]) => {
    setBusy(true);
    try {
      await patrolRoundsStore.change(what);
    } catch (cause) {
      showError(cause instanceof Error ? cause.message : 'Pulse could not do that. Try again.');
    } finally {
      setBusy(false);
    }
  };

  return (
    <div class="flex flex-col gap-3 sm:flex-row sm:items-start sm:justify-between">
      <div class="min-w-0">
        <PageHeader
          id="patrol-title"
          title={
            <span class="inline-flex items-center gap-2.5">
              <PulsePatrolLogo class="h-6 w-6" decorative />
              <span>{PATROL_PAGE_TITLE}</span>
            </span>
          }
          titleMeta={
            // With AI on, this page is in every build. Without it, the page itself is in preview.
            <Show when={aiAvailabilityStore.enabled === false}>
              <FeaturePreviewTag feature="patrolWithoutAI" />
            </Show>
          }
        />
        <Show when={patrolRoundsStore.unavailable()}>
          <InlineNotice tone="warning" role="status" class="mt-1">
            Pulse could not load the latest Patrol checks.
            <Show when={rounds()}> Showing the last known status.</Show>
          </InlineNotice>
        </Show>
        <Show when={rounds()}>
          {(current) => (
            <p class="mt-1 text-base text-base-content" data-testid="patrol-status">
              <span role="status">
                {describePatrolRound(
                  current(),
                  // A zero count covers rounds and findings, but a watch can still need attention.
                  summaryListsNeeds() ? undefined : countPatrolNeedsYou() || undefined,
                )}
                <Show when={summaryListsNeeds() && patrolLooks(current())}>
                  {' '}
                  What needs you is on{' '}
                  <A
                    href={SUMMARY_PATH}
                    class="text-blue-600 underline underline-offset-2 hover:no-underline dark:text-blue-400"
                  >
                    Summary
                  </A>
                  .
                </Show>
                <Show when={current().enabled && current().completed_at && current().total === 0}>
                  {' '}
                  <Show when={sessionCanOpenPatrolSettingsLinks()}>
                    <A
                      href={settingsTabPath('infrastructure-systems')}
                      class="text-blue-600 underline underline-offset-2 hover:no-underline dark:text-blue-400"
                    >
                      Add your first system
                    </A>
                  </Show>
                </Show>
              </span>
              {/* Kept out of the status, which would be read out again each minute. */}
              <Show when={current().total > 0 && current().completed_at}>
                {(at) => (
                  <span class="text-sm text-muted">
                    {' '}
                    Last look {formatRelativeTime(at(), { now: now() })}.
                  </span>
                )}
              </Show>
            </p>
          )}
        </Show>
      </div>
      <div class="flex shrink-0 gap-1">
        <Show when={canChange() && rounds()}>
          <Show
            when={rounds()!.enabled}
            fallback={
              <Button
                variant="primary"
                size="sm"
                class="min-h-11 sm:min-h-0"
                isLoading={busy()}
                onClick={() => void change({ enabled: true })}
              >
                Turn on
              </Button>
            }
          >
            <Button
              variant="secondary"
              size="sm"
              class="min-h-11 gap-1.5 sm:min-h-0"
              isLoading={busy()}
              onClick={() => void change({ now: true })}
            >
              <RefreshCwIcon class="h-4 w-4" aria-hidden="true" />
              Look now
            </Button>
          </Show>
        </Show>
        <Show when={sessionCanOpenPatrolSettingsLinks()}>
          <A
            href={settingsTabPath('system-ai-patrol')}
            aria-label="Open Patrol settings"
            class="inline-flex min-h-11 items-center gap-1.5 rounded-md px-3 text-xs font-medium text-muted hover:bg-surface-hover hover:text-base-content focus:outline-hidden focus-visible:ring-2 focus-visible:ring-blue-500 sm:min-h-0"
          >
            <SettingsIcon class="h-4 w-4" aria-hidden="true" />
            Settings
          </A>
        </Show>
      </div>
    </div>
  );
};
