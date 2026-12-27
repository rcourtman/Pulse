import { Show, createMemo, type Component } from 'solid-js';
import {
  FeatureIntroduction,
  type IntroductionPoint,
} from '@/components/shared/FeatureIntroduction';
import { ButtonLink } from '@/components/shared/Button';
import { patrolRoundsStore } from '@/stores/patrolRounds';
import { presentationPolicyHidesUpgradePrompts } from '@/stores/sessionPresentationPolicy';
import { patrolLooks } from '@/utils/patrolPagePresentation';
import { sessionCanManagePatrolObjectives } from './patrolSessionAccess';
import { describePatrolRoundInterval } from './patrolRoundsPresentation';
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
    return rounds && patrolLooks(rounds) ? rounds : undefined;
  });
  const points = (interval?: number): IntroductionPoint[] => [
    {
      name: 'Everyday checks',
      state: 'On',
      on: true,
      text: `${describePatrolRoundInterval(interval)}. They use no AI, change nothing and send no notifications.`,
    },
    {
      name: 'Your instructions',
      state: 'You choose',
      on: false,
      text: 'Ask for something of your own, such as “Tell me 7 days before the disk fills up”.',
    },
    {
      name: 'Keeping things updated',
      state: presentationPolicyHidesUpgradePrompts() ? 'You choose' : 'Pulse Pro',
      on: false,
      text: 'Patrol can install updates at times you set, and checks that everything still works.',
    },
  ];
  return (
    <Show when={looking()}>
      {(rounds) => (
        <FeatureIntroduction
          feature="patrolWithoutAI"
          title="Meet Patrol"
          lead={`Patrol looks for problems so you don't have to. It has already looked at ${rounds().total.toLocaleString()} ${rounds().total === 1 ? 'thing' : 'things'} Pulse monitors for you.`}
          points={points(rounds().interval_seconds)}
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
      )}
    </Show>
  );
};
