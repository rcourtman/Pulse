import { A } from '@solidjs/router';
import { Match, Show, Suspense, Switch, createSignal, lazy, type Component } from 'solid-js';
import X from 'lucide-solid/icons/x';
import type { PatrolUpdateStatus } from '@/api/patrol';
import { AptCheckInstructions } from '@/components/AptChecks';
import { buildInfrastructureOnboardingPath } from '@/components/Settings/infrastructureWorkspaceModel';
import { Button } from '@/components/shared/Button';
import { Dialog } from '@/components/shared/Dialog';
import { extractHostCommandAccessContext } from '@/components/shared/hostCommandAccessContext';
import { useResources } from '@/hooks/useResources';
import { presentationPolicyIsReadOnly } from '@/stores/sessionPresentationPolicy';
import {
  sessionCanReadInfrastructureSettings,
  sessionCanWriteOrgSettings,
} from '@/stores/sessionSettingsCapabilities';

const EnableRemoteCommandsDialog = lazy(
  () => import('@/components/shared/EnableRemoteCommandsDialog'),
);

// A finger gets a tall target without pushing the lines of text apart.
const LINK_CLASS =
  'relative font-medium text-blue-600 underline-offset-2 after:absolute after:-inset-x-1 after:-inset-y-3 hover:underline sm:after:-inset-y-1 dark:text-blue-400';

/** Why Patrol can't install updates here, with the setup that changes that. */
export const PatrolUpdateGap: Component<{
  status: PatrolUpdateStatus;
  onChanged?: () => void;
}> = (props) => {
  const { resources } = useResources();
  const [open, setOpen] = createSignal(false);
  const close = () => {
    setOpen(false);
    props.onChanged?.();
  };
  let trigger: HTMLButtonElement | undefined;
  const host = () => resources().find((resource) => resource.id === props.status.fix_host_id);
  const canSetUp = () =>
    !presentationPolicyIsReadOnly() &&
    sessionCanReadInfrastructureSettings() &&
    sessionCanWriteOrgSettings();

  return (
    <>
      {/* Its own element, so opening the dialog doesn't move the button and drop its focus. */}
      <span>
        {props.status.gap}
        <Show when={canSetUp()}>
          <Switch>
            <Match when={props.status.fix === 'agent'}>
              {' '}
              <A href={buildInfrastructureOnboardingPath()} class={LINK_CLASS}>
                Install the agent
              </A>
            </Match>
            <Match when={props.status.fix === 'update_checks' || (props.status.fix && host())}>
              {' '}
              <button
                ref={trigger}
                type="button"
                class={LINK_CLASS}
                aria-haspopup="dialog"
                onClick={() => setOpen(true)}
              >
                {props.status.fix === 'commands' ? 'Allow commands' : 'Turn on update checks'}
              </button>
            </Match>
          </Switch>
        </Show>
      </span>
      <Show when={open()}>
        <Suspense>
          <Show
            when={props.status.fix === 'commands'}
            fallback={
              <Dialog
                isOpen
                onClose={close}
                returnFocus={() => trigger}
                ariaLabel="Turn on update checks"
                panelClass="max-w-xl"
              >
                <header class="flex shrink-0 items-center justify-between border-b border-border px-4 py-2">
                  <h2 class="text-sm font-medium">Turn on update checks</h2>
                  <Button
                    type="button"
                    size="iconMd"
                    variant="ghost"
                    aria-label="Close"
                    onClick={close}
                  >
                    <X class="size-4" aria-hidden="true" />
                  </Button>
                </header>
                <div class="space-y-3 overflow-y-auto p-4 text-xs leading-5 text-muted">
                  <p>
                    Turn checks on where the agent runs, not in Pulse. Patrol can use them after the
                    agent’s next report.
                  </p>
                  <AptCheckInstructions />
                </div>
              </Dialog>
            }
          >
            <EnableRemoteCommandsDialog
              isOpen
              target={extractHostCommandAccessContext(host())}
              commandsEnabled={host()?.agent?.commandsEnabled === true}
              onClose={close}
              returnFocus={() => trigger}
            />
          </Show>
        </Suspense>
      </Show>
    </>
  );
};
