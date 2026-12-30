import { A } from '@solidjs/router';
import { Show, Suspense, createEffect, createMemo, createSignal, lazy, on } from 'solid-js';
import { ResourceActionsAPI } from '@/api/resourceActions';
import { Button } from '@/components/shared/Button';
import { getUpdatePlanErrorMessage } from '@/components/shared/containerUpdateBadgeModel';
import { extractHostCommandAccessContext } from '@/components/shared/hostCommandAccessContext';
import { buildPatrolWorkspacePath } from '@/features/patrol/patrolWorkspaceRouting';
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
  const linkedInstall = createMemo(() => {
    const linked = props.row.linkedResource;
    const hold = linked && patrolUpdatesStore.forResource(linked.id);
    return hold?.installing ? hold : undefined;
  });
  // A separate report already shows the linked resource's decision.
  const patrol = () =>
    (!props.row.linkedResource?.separateReport && linkedInstall()) ||
    patrolUpdatesStore.forResource(props.row.id);
  const action = createMemo(() => {
    const current = updateAction(props.row);
    if (current?.name === 'install_os_updates' && (patrol()?.installing || linkedInstall())) return;
    if (current?.unavailable && !current.needsCommands && current.unavailable === patrol()?.reason)
      return;
    return current;
  });
  const actionName = createMemo(() => action()?.name);
  const checking = () => actionName() === 'check_os_updates';
  const repeatedError = () => !!error() && error() === patrol()?.reason;
  createEffect(on(actionName, () => setError('')));

  async function prepare() {
    const wanted = action();
    if (!wanted?.name || preparing()) return;
    const from = trigger;
    const stillOffered = () => from?.isConnected && actionName() === wanted.name;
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
      const detail = await ResourceActionsAPI.getAction(plan.actionId);
      if (stillOffered()) openReview(detail, from);
    } catch (cause) {
      if (stillOffered()) setError(getUpdatePlanErrorMessage(cause));
    } finally {
      setPreparing(false);
    }
  }

  return (
    <>
      <Show when={patrol()}>
        {(hold) => (
          <p
            classList={{ 'text-muted': !hold().held }}
            role={repeatedError() ? 'alert' : undefined}
            data-prevent-toggle
          >
            {hold().detail}{' '}
            <A
              href={buildPatrolWorkspacePath('protection')}
              class="text-blue-700 hover:underline dark:text-blue-300"
            >
              View Patrol schedules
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
        <Show when={error() && !repeatedError()}>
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
