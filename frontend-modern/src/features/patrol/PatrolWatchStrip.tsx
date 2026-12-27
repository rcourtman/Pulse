import { Show, createMemo, createSignal, type Component } from 'solid-js';
import { A } from '@solidjs/router';
import { PulsePatrolLogo } from '@/components/Brand/PulsePatrolLogo';
import { Button } from '@/components/shared/Button';
import { useKioskMode } from '@/hooks/useKioskMode';
import { sessionCanReadSettings } from '@/stores/sessionCapabilities';
import { presentationPolicyIsReadOnly } from '@/stores/sessionPresentationPolicy';
import { introductionPending } from '@/stores/featureIntroductions';
import { patrolRoundsStore } from '@/stores/patrolRounds';
import { patrolWatchStore } from '@/stores/patrolWatches';
import { formatRelativeTime } from '@/utils/format';
import { createLocalStorageBooleanSignal } from '@/utils/localStorage';
import { useRelativeTimeNow } from '@/utils/relativeTimeClock';
import { showError, showSuccess } from '@/utils/toast';
import { pageWaitsToBeAdded } from '@/features/firstSystem/optionalPages';
import { patrolPresenceFor, usePatrolPresence } from './patrolPresence';
import { sessionCanManagePatrolObjectives } from './patrolSessionAccess';
import { countPatrolWatches, describePatrolWatchCount } from './patrolWatchPresentation';
import { buildPatrolWorkspacePath } from './patrolWorkspaceRouting';

const LINK_CLASS =
  'inline-flex min-h-11 items-center font-medium text-blue-600 underline-offset-2 hover:underline sm:min-h-0 dark:text-blue-400';

const CHECKS_INTRODUCED_KEY = 'pulse-patrol-checks-introduced';

/**
 * Says once, in each browser, what the everyday checks are, because they start
 * by themselves after an update. Turning them off here is the same switch as in
 * Patrol's settings.
 */
const PatrolChecksIntroduction: Component = () => {
  const [introduced, setIntroduced] = createLocalStorageBooleanSignal(CHECKS_INTRODUCED_KEY, false);
  const [saving, setSaving] = createSignal(false);
  const turnOff = async () => {
    setSaving(true);
    try {
      await patrolRoundsStore.change({ enabled: false });
      setIntroduced(true);
      showSuccess(
        'Everyday checks are off.',
        'You can turn them back on in Settings, under Patrol.',
      );
    } catch {
      showError('Pulse could not save that. Try again.');
    } finally {
      setSaving(false);
    }
  };
  return (
    <Show
      when={
        !introduced() && introductionPending('patrolWithoutAI') && !presentationPolicyIsReadOnly()
      }
    >
      <div
        class="mt-1 flex flex-col gap-2 border-t border-patrol-edge pt-2 max-sm:mt-0 max-sm:pb-2 sm:flex-row sm:items-center sm:gap-4"
        data-testid="patrol-checks-introduction"
      >
        <p class="min-w-0 flex-1 text-muted">
          <span class="font-medium text-base-content">New: everyday checks.</span> Every few
          minutes, Patrol looks for problems in everything Pulse monitors. This uses no AI, changes
          nothing and sends no notifications.
        </p>
        <div class="flex shrink-0 gap-2">
          <Show when={sessionCanManagePatrolObjectives()}>
            <Button
              variant="secondary"
              size="sm"
              class="min-h-11 sm:min-h-0"
              isLoading={saving()}
              onClick={() => void turnOff()}
            >
              Turn off
            </Button>
          </Show>
          <Button
            variant="primary"
            size="sm"
            class="min-h-11 sm:min-h-0"
            disabled={saving()}
            onClick={() => setIntroduced(true)}
          >
            Got it
          </Button>
        </div>
      </div>
    </Show>
  );
};

/** One line on a platform page: what Patrol is looking after there. */
export const PatrolWatchStrip: Component<{ resourceIds: readonly string[] }> = (props) => {
  usePatrolPresence();
  const now = useRelativeTimeNow();
  const looked = createMemo(
    () =>
      props.resourceIds.filter((id) => {
        const state = patrolRoundsStore.forResource(id)?.state;
        return state !== undefined && state !== 'unknown';
      }).length,
  );
  const watches = createMemo(() => {
    const here = new Set(props.resourceIds);
    return countPatrolWatches(
      patrolWatchStore
        .all()
        .filter((objective) => objective.scope.resource_ids.some((id) => here.has(id))),
    );
  });
  const kioskMode = useKioskMode();
  const attention = createMemo(
    () => props.resourceIds.filter((id) => patrolPresenceFor(id)?.tone === 'attention').length,
  );
  const checkedAt = () =>
    looked() > 0 ? patrolRoundsStore.rounds()?.completed_at : watches().lastCheckedAt;

  return (
    <Show
      when={
        (looked() > 0 || watches().active > 0) && (!pageWaitsToBeAdded('patrol') || attention() > 0)
      }
    >
      <div
        class="rounded-lg border border-patrol-edge bg-patrol-tint px-3 py-2 text-sm max-sm:py-0"
        data-testid="patrol-watch-strip"
      >
        <div class="flex items-center gap-2">
          <PulsePatrolLogo class="h-4 w-4 shrink-0" decorative />
          <p class="flex min-w-0 flex-1 flex-wrap items-center gap-x-2 text-muted max-sm:py-1">
            <span class="text-base-content">
              <Show
                when={looked() > 0}
                fallback={`${describePatrolWatchCount(watches(), 'here')}.`}
              >
                Patrol is looking after {looked()} {looked() === 1 ? 'thing' : 'things'}
                <span class="max-sm:hidden"> here</span>.
              </Show>
            </span>
            <Show when={checkedAt()}>
              {(at) => (
                <span class="max-sm:hidden">
                  Last look {formatRelativeTime(at(), { now: now() })}.
                </span>
              )}
            </Show>
            <Show when={attention() > 0}>
              <span class="font-medium text-amber-700 dark:text-amber-300">
                {attention()} {attention() === 1 ? 'needs' : 'need'} you.
              </span>
            </Show>
          </p>
          {/* AppLayout keeps view-only screens off Patrol's page. */}
          <Show when={!kioskMode() && sessionCanReadSettings()}>
            <A href={buildPatrolWorkspacePath('inbox')} class={LINK_CLASS}>
              Open Patrol
            </A>
          </Show>
        </div>
        <Show when={looked() > 0 && !kioskMode()}>
          <PatrolChecksIntroduction />
        </Show>
      </div>
    </Show>
  );
};
