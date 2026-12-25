import { A } from '@solidjs/router';
import { Show, Suspense, createMemo, createSignal, lazy } from 'solid-js';
import { ResourceActionsAPI } from '@/api/resourceActions';
import { Button } from '@/components/shared/Button';
import { extractHostCommandAccessContext } from '@/components/shared/hostCommandAccessContext';
import { PATROL_PATH } from '@/routing/resourceLinks';
import { patrolUpdatesStore } from '@/stores/patrolUpdates';
import { presentationPolicyIsReadOnly } from '@/stores/sessionPresentationPolicy';
import { sessionCanWriteOrgSettings } from '@/stores/sessionSettingsCapabilities';
import { updateAction, type UpdateRow } from './model';
import { useUpdateReview } from './UpdateReview';

const EnableRemoteCommandsDialog = lazy(
  () => import('@/components/shared/EnableRemoteCommandsDialog'),
);

const requestId = () =>
  typeof crypto !== 'undefined' && typeof crypto.randomUUID === 'function'
    ? crypto.randomUUID()
    : `software-updates-${Date.now()}-${Math.random().toString(16).slice(2)}`;

// One machine at a time. Nothing runs until somebody confirms it in the review,
// and the agent refuses if what is waiting has changed since.
export function UpdateActions(props: { row: UpdateRow }) {
  const [preparing, setPreparing] = createSignal(false);
  const openReview = useUpdateReview();
  const [error, setError] = createSignal('');
  const [enabling, setEnabling] = createSignal(false);
  let trigger: HTMLButtonElement | undefined;
  const action = createMemo(() => updateAction(props.row));
  const checking = () => action()?.name === 'check_os_updates';
  const patrol = () => patrolUpdatesStore.forResource(props.row.id);

  async function prepare() {
    const wanted = action();
    if (!wanted?.name || preparing()) return;
    setPreparing(true);
    setError('');
    try {
      const plan = await ResourceActionsAPI.planAction({
        requestId: requestId(),
        resourceId: props.row.resource.id,
        capabilityName: wanted.name,
        params: {},
        reason: checking()
          ? `Look for package updates on ${props.row.name}, from the Software updates page.`
          : `Install the package updates waiting on ${props.row.name}, from the Software updates page.`,
        requestedBy: 'ui:software-updates',
      });
      if (!plan.allowed) throw new Error(plan.message || 'Pulse refused this action.');
      openReview(await ResourceActionsAPI.getAction(plan.actionId), trigger);
    } catch (cause) {
      setError(
        cause instanceof Error && cause.message.trim()
          ? cause.message.trim()
          : 'Pulse couldn’t prepare this. Try again.',
      );
    } finally {
      setPreparing(false);
    }
  }

  return (
    <>
      <Show when={patrol()}>
        {(hold) => (
          <p classList={{ 'text-muted': !hold().held }} data-prevent-toggle>
            {hold().detail}{' '}
            <A href={PATROL_PATH} class="text-blue-700 hover:underline dark:text-blue-300">
              Open Patrol
            </A>
          </p>
        )}
      </Show>
      <Show when={!presentationPolicyIsReadOnly()}>
        <Show when={action()}>
          {(current) => (
            <div class="space-y-1.5" data-testid="update-actions" data-prevent-toggle>
              <Show when={current().name}>
                <Button
                  ref={trigger}
                  size="sm"
                  variant={checking() || patrol()?.held ? 'secondary' : 'primary'}
                  isLoading={preparing()}
                  aria-label={
                    checking()
                      ? `Check ${props.row.name} for updates now`
                      : `Install updates on ${props.row.name}`
                  }
                  onClick={() => void prepare()}
                >
                  {checking() ? 'Check now…' : 'Install updates…'}
                </Button>
              </Show>
              <Show when={current().unavailable}>
                {(reason) => <p class="text-muted">{reason()}</p>}
              </Show>
              <Show when={current().needsCommands && sessionCanWriteOrgSettings()}>
                <Button
                  ref={trigger}
                  size="sm"
                  variant="secondary"
                  aria-haspopup="dialog"
                  onClick={() => setEnabling(true)}
                >
                  Turn on remote commands…
                </Button>
              </Show>
            </div>
          )}
        </Show>
        <Show when={error()}>
          <p role="alert" class="text-red-700 dark:text-red-300">
            {error()}
          </p>
        </Show>
        <Show when={enabling()}>
          <Suspense>
            <EnableRemoteCommandsDialog
              isOpen
              target={extractHostCommandAccessContext(props.row.resource)}
              onClose={() => setEnabling(false)}
            />
          </Suspense>
        </Show>
      </Show>
    </>
  );
}
