import { Show, createMemo, type Component, type JSX } from 'solid-js';
import { Button, ButtonLink } from '@/components/shared/Button';
import { HelpIcon } from '@/components/shared/HelpIcon';
import { patrolRoundsStore } from '@/stores/patrolRounds';
import { PatrolCard } from './PatrolCard';
import { sessionCanActOnPatrolActions } from './patrolSessionAccess';
import { buildPatrolWorkspacePath } from './patrolWorkspaceRouting';

const TOUCH = 'min-h-11 sm:min-h-0';

const Row: Component<{
  title: string;
  /** What the question mark says. */
  help?: string;
  testId?: string;
  children: JSX.Element;
}> = (props) => (
  <li
    class="flex min-h-11 items-center gap-1 px-3 py-1 text-sm text-base-content sm:px-4"
    data-testid={props.testId}
  >
    <span class="min-w-0">{props.title}</span>
    <Show when={props.help}>
      {(help) => <HelpIcon inline={{ title: props.title, description: help() }} size="xs" />}
    </Show>
    <span class="ml-auto shrink-0">{props.children}</span>
  </li>
);

/** What else Patrol can do, one line each. */
export const PatrolMorePanel: Component<{
  offersAI: boolean;
  onConnectAI: () => void;
  /** How many alerts Patrol can look at, where it has a model to do that with. */
  alerts: number;
  onReviewAlerts: () => void;
}> = (props) => {
  const offersUpdates = createMemo(
    () =>
      patrolRoundsStore.on() &&
      sessionCanActOnPatrolActions() &&
      (patrolRoundsStore.rounds()?.total ?? 0) > 0,
  );
  return (
    <Show when={offersUpdates() || props.offersAI || props.alerts > 0}>
      <PatrolCard id="patrol-more-title" title="More Patrol can do" testId="patrol-more">
        <ul class="divide-y divide-border">
          <Show when={offersUpdates()}>
            <Row
              title="Install updates for you"
              help="Patrol can install updates at times you set. For a VM or container it waits for a recent backup first."
            >
              <ButtonLink
                href={buildPatrolWorkspacePath('protection')}
                variant="secondary"
                size="sm"
                class={TOUCH}
              >
                Choose what
              </ButtonLink>
            </Row>
          </Show>
          <Show when={props.offersAI}>
            <Row
              title="Explain problems with AI"
              help="Optional. An AI model works out why something broke, and can follow instructions in any words. Use a ChatGPT plan, an API key, or a model on your own hardware."
              testId="patrol-ai-offer"
            >
              <Button variant="secondary" size="sm" class={TOUCH} onClick={props.onConnectAI}>
                Connect AI
              </Button>
            </Row>
          </Show>
          <Show when={props.alerts > 0}>
            <Row
              title={`Look into ${props.alerts} active ${props.alerts === 1 ? 'alert' : 'alerts'}`}
            >
              <Button
                variant="secondary"
                size="sm"
                class={TOUCH}
                aria-label="Review alerts with Patrol"
                onClick={props.onReviewAlerts}
              >
                Review
              </Button>
            </Row>
          </Show>
        </ul>
      </PatrolCard>
    </Show>
  );
};
