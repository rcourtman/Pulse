import { Show, createMemo, createSignal, createUniqueId, type Component } from 'solid-js';
import { A } from '@solidjs/router';
import { Button } from '@/components/shared/Button';
import { InlineNotice } from '@/components/shared/InlineNotice';
import { pageWaitsToBeAdded } from '@/features/firstSystem/optionalPages';
import { useKioskMode } from '@/hooks/useKioskMode';
import { sessionCanReadSettings } from '@/stores/sessionCapabilities';
import { presentationPolicyIsReadOnly } from '@/stores/sessionPresentationPolicy';
import { introductionPending } from '@/stores/featureIntroductions';
import { patrolRoundsStore } from '@/stores/patrolRounds';
import { patrolWatchStore } from '@/stores/patrolWatches';
import { createLocalStorageBooleanSignal } from '@/utils/localStorage';
import { showError, showSuccess } from '@/utils/toast';
import {
  activePatrolFindings,
  describePatrolPresence,
  patrolPresenceFor,
  usePatrolPresence,
} from './patrolPresence';
import { sessionCanManagePatrolObjectives } from './patrolSessionAccess';
import { countPatrolWatches, describePatrolWatchCount } from './patrolWatchPresentation';
import { buildPatrolWorkspacePath } from './patrolWorkspaceRouting';

const CHECKS_INTRODUCED_KEY = 'pulse-patrol-checks-introduced';

/**
 * Says once, in each browser, what the everyday checks are, because they start
 * by themselves after an update. Turning them off here is the same switch as in
 * Patrol's settings.
 */
const PatrolChecksIntroduction: Component<{ onDismiss: () => void }> = (props) => {
  const descriptionId = createUniqueId();
  const [saving, setSaving] = createSignal(false);
  const turnOff = async (button: HTMLButtonElement) => {
    // Disabling a focused button can leave focus on the document until the save finishes.
    let restoreFocus = document.activeElement === button;
    const cancelRestore = () => {
      restoreFocus = false;
    };
    if (restoreFocus) document.addEventListener('focusin', cancelRestore, true);
    let failed = false;
    setSaving(true);
    try {
      await patrolRoundsStore.change({ enabled: false });
      props.onDismiss();
      showSuccess(
        'Everyday checks are off.',
        'You can turn them back on in Settings, under Patrol.',
      );
    } catch {
      failed = true;
      showError('Pulse could not save that. Try again.');
    } finally {
      document.removeEventListener('focusin', cancelRestore, true);
      setSaving(false);
    }
    if (
      failed &&
      restoreFocus &&
      button.isConnected &&
      !button.disabled &&
      document.activeElement === document.body
    ) {
      button.focus({ preventScroll: true });
    }
  };
  return (
    <div
      role="group"
      aria-label="Everyday checks"
      class="flex flex-col gap-1 sm:flex-row sm:items-center sm:gap-3"
      data-testid="patrol-checks-introduction"
    >
      <p id={descriptionId} class="min-w-0 flex-1 text-muted">
        Patrol checks for problems every few minutes. These checks use no AI, change nothing and
        send no notifications.
      </p>
      <div class="flex shrink-0 flex-wrap gap-2">
        <Show when={sessionCanManagePatrolObjectives()}>
          <Button
            variant="ghost"
            size="sm"
            class="min-h-11 sm:min-h-0"
            title="Turn off everyday checks"
            aria-describedby={descriptionId}
            isLoading={saving()}
            onClick={(event) => void turnOff(event.currentTarget)}
          >
            Turn off
          </Button>
        </Show>
        <Button
          variant="secondary"
          size="sm"
          class="min-h-11 sm:min-h-0"
          disabled={saving()}
          onClick={props.onDismiss}
        >
          Got it
        </Button>
      </div>
    </div>
  );
};

/** Keep the table marks up to date even when the page needs no notice. */
export const PatrolWatchStrip: Component<{ resourceIds: readonly string[] }> = (props) => {
  usePatrolPresence();
  const kioskMode = useKioskMode();
  const [introduced, setIntroduced] = createLocalStorageBooleanSignal(CHECKS_INTRODUCED_KEY, false);
  const here = createMemo(() => new Set(props.resourceIds));
  const hasRoundReading = createMemo(() =>
    props.resourceIds.some((id) => {
      const state = patrolRoundsStore.forResource(id)?.state;
      return state !== undefined && state !== 'unknown';
    }),
  );
  const watches = createMemo(() =>
    countPatrolWatches(
      patrolWatchStore
        .all()
        .filter((objective) => objective.scope.resource_ids.some((id) => here().has(id))),
    ),
  );
  const attention = createMemo(() => {
    let count = 0;
    for (const id of here()) {
      if (patrolPresenceFor(id)?.tone === 'attention') count++;
    }
    return count;
  });
  const noReadings = () => !hasRoundReading() && watches().active > 0 && watches().watching === 0;
  const showStatus = () => attention() > 0 || noReadings();
  const showIntroduction = () =>
    hasRoundReading() &&
    !kioskMode() &&
    !introduced() &&
    introductionPending('patrolWithoutAI') &&
    !presentationPolicyIsReadOnly();
  const canOpen = () => !kioskMode() && sessionCanReadSettings();
  // A tripped watch can mask a round issue or finding on the same resource.
  // Keep Overview for mixed warnings. Only instructions explain a watch alone.
  const watchOnly = () =>
    watches().attention > 0 &&
    !activePatrolFindings().some((finding) => here().has(finding.resourceId)) &&
    !props.resourceIds.some(
      (id) => describePatrolPresence([], patrolRoundsStore.forResource(id))?.tone === 'attention',
    );

  return (
    <Show
      when={
        (showStatus() || showIntroduction()) && (!pageWaitsToBeAdded('patrol') || attention() > 0)
      }
    >
      <InlineNotice
        tone={attention() > 0 ? 'warning' : 'info'}
        surface={attention() > 0 ? 'tinted' : 'solid'}
        class={showStatus() && canOpen() ? 'max-sm:py-0' : ''}
        data-testid="patrol-notice"
      >
        <div class="flex flex-col gap-1">
          <Show when={showStatus()}>
            <div
              class="flex flex-wrap items-center justify-between gap-x-3"
              data-testid="patrol-watch-strip"
            >
              <p role="status">
                <Show
                  when={attention() > 0}
                  fallback={`${describePatrolWatchCount(watches(), 'here')}.`}
                >
                  Patrol flagged {attention()} {attention() === 1 ? 'resource' : 'resources'}.
                </Show>
              </p>
              <Show when={canOpen()}>
                <A
                  href={buildPatrolWorkspacePath(watchOnly() ? 'protection' : 'inbox')}
                  class="inline-flex min-h-11 items-center font-medium underline underline-offset-2 sm:min-h-6"
                >
                  Open Patrol
                </A>
              </Show>
            </div>
          </Show>
          <Show when={showIntroduction()}>
            <PatrolChecksIntroduction onDismiss={() => setIntroduced(true)} />
          </Show>
        </div>
      </InlineNotice>
    </Show>
  );
};
