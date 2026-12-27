import { Show, createMemo, createSignal, type Component, type JSX } from 'solid-js';
import { Button } from '@/components/shared/Button';
import { patrolRoundsStore } from '@/stores/patrolRounds';
import { patrolRoundCheckLabel, type PatrolRoundIssue } from './patrolRoundsPresentation';
import { sessionCanManagePatrolObjectives } from './patrolSessionAccess';

const TOUCH = 'min-h-11 sm:min-h-0';

/** One problem, with the button that says it is fine, or that takes that back. */
export const PatrolIssue: Component<{
  issue: PatrolRoundIssue;
  undo?: boolean;
  onError: (message: string) => void;
  children: JSX.Element;
}> = (props) => {
  const [busy, setBusy] = createSignal(false);
  const canChange = createMemo(() => sessionCanManagePatrolObjectives());
  const accept = async () => {
    setBusy(true);
    props.onError('');
    try {
      await patrolRoundsStore.change({
        resource_id: props.issue.resourceId,
        check: props.issue.check.id,
        accepted: !props.undo,
      });
    } catch (cause) {
      props.onError(
        cause instanceof Error && cause.message ? cause.message : 'Pulse could not save that.',
      );
    } finally {
      setBusy(false);
    }
  };
  return (
    <div class="flex flex-col gap-1 sm:flex-row sm:items-center sm:justify-between sm:gap-3">
      <p class="min-w-0 wrap-break-word text-sm">{props.children}</p>
      {/* A schedule that can't run is fixed or turned off, not waved through. */}
      <Show when={canChange() && (props.undo || props.issue.check.id !== 'automatic_updates')}>
        <Button
          variant="ghost"
          size="sm"
          class={`shrink-0 self-start sm:self-auto ${TOUCH}`}
          isLoading={busy()}
          title={
            props.undo
              ? undefined
              : 'Patrol stops asking about this until it has been fine and goes wrong again.'
          }
          aria-label={`${props.undo ? 'Ask me again' : 'This is fine'}: ${props.issue.name}, ${patrolRoundCheckLabel(props.issue.check.id)}`}
          onClick={() => void accept()}
        >
          {props.undo ? 'Ask me again' : 'This is fine'}
        </Button>
      </Show>
    </div>
  );
};
