import { Show, createMemo, type Component } from 'solid-js';
import { FeatureIntroduction } from '@/components/shared/FeatureIntroduction';
import { ButtonLink } from '@/components/shared/Button';
import { patrolRoundsStore } from '@/stores/patrolRounds';
import { patrolLooks } from '@/utils/patrolPagePresentation';
import { sessionCanManagePatrolObjectives } from './patrolSessionAccess';
import { buildPatrolWorkspacePath } from './patrolWorkspaceRouting';

/** Says once what Patrol is, as soon as it has looked at something. */
export const PatrolIntroduction: Component<{ onOpenInstructions?: () => void }> = (props) => {
  const openInstructions = (event: MouseEvent) => {
    if (!props.onOpenInstructions || event.defaultPrevented || event.button !== 0) return;
    if (event.metaKey || event.ctrlKey || event.shiftKey || event.altKey) return;
    event.preventDefault();
    props.onOpenInstructions();
  };
  const looking = createMemo(() => {
    const rounds = patrolRoundsStore.rounds();
    return !!rounds && patrolLooks(rounds);
  });
  return (
    <Show when={looking()}>
      <FeatureIntroduction
        feature="patrolWithoutAI"
        title="Meet Patrol"
        lead="Patrol looks for problems so you don't have to. Its everyday checks use no AI and change nothing."
        action={
          <Show when={sessionCanManagePatrolObjectives()}>
            <ButtonLink
              href={buildPatrolWorkspacePath('protection')}
              onClick={openInstructions}
              variant="primary"
              size="sm"
              class="min-h-11 sm:min-h-0"
            >
              Give Patrol an instruction
            </ButtonLink>
          </Show>
        }
      />
    </Show>
  );
};
