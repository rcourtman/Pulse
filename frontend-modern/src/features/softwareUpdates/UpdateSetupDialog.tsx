import { Show, createSignal, type JSX } from 'solid-js';
import Box from 'lucide-solid/icons/box';
import ChevronRight from 'lucide-solid/icons/chevron-right';
import Server from 'lucide-solid/icons/server';
import X from 'lucide-solid/icons/x';
import { AptCheckInstructions } from '@/components/AptChecks';
import { buildInfrastructureOnboardingPath } from '@/components/Settings/infrastructureWorkspaceModel';
import { Button } from '@/components/shared/Button';
import { FilterButtonGroup } from '@/components/shared/FilterButtonGroup';
import { Dialog } from '@/components/shared/Dialog';
import { presentationPolicyIsReadOnly } from '@/stores/sessionPresentationPolicy';
import {
  sessionCanAccessAlertPolicyConfiguration,
  sessionCanReadInfrastructureSettings,
  sessionCanWriteOrgSettings,
  sessionCanWriteAlertPolicy,
} from '@/stores/sessionSettingsCapabilities';
import { isFeatureAvailable } from '@/utils/featureReleases';
import type { UpdateKind } from './model';

function Step(props: { title: string; children: JSX.Element }) {
  return (
    <li class="space-y-1 pl-1 marker:text-muted">
      <h3 class="font-medium text-base-content">{props.title}</h3>
      {props.children}
    </li>
  );
}

function InstallerLink(props: { kind: UpdateKind }) {
  const machines = props.kind === 'machines';
  return (
    <Show
      when={
        !presentationPolicyIsReadOnly() &&
        sessionCanReadInfrastructureSettings() &&
        sessionCanWriteOrgSettings()
      }
      fallback={<p>Ask your Pulse administrator for help connecting the host.</p>}
    >
      <a
        class="inline-flex min-h-9 items-center gap-1 font-medium text-blue-700 hover:underline dark:text-blue-300"
        href={buildInfrastructureOnboardingPath(machines ? 'linux-host' : 'docker')}
      >
        {machines ? 'Linux agent setup' : 'Docker setup'}
        <ChevronRight class="size-4" aria-hidden="true" />
      </a>
    </Show>
  );
}

function AptInstructions() {
  const [open, setOpen] = createSignal(false);
  return (
    <div class="mt-3 rounded-md border border-border text-xs text-base-content">
      <button
        type="button"
        class="flex min-h-11 w-full items-center gap-2 rounded-md px-3 text-left font-medium hover:bg-surface-hover"
        aria-expanded={open()}
        onClick={() => setOpen(!open())}
      >
        <ChevronRight
          class="size-4 shrink-0 text-muted"
          classList={{ 'rotate-90': open() }}
          aria-hidden="true"
        />
        How to allow or stop APT checks
      </button>
      <Show when={open()}>
        <div class="space-y-3 border-t border-border p-3 leading-5 [overflow-wrap:anywhere] [&_pre]:border [&_pre]:border-border [&_strong]:block [&_strong]:font-medium">
          <AptCheckInstructions>
            <p>
              Development agents also inspect local list names, sizes and dates and report the
              refresh time or why it’s unknown. Kernel inventory requires a separate opt-in.
            </p>
          </AptCheckInstructions>
        </div>
      </Show>
    </div>
  );
}

function MachineSteps() {
  return (
    <>
      <Step title="Connect each machine">
        <p>
          For Debian, Ubuntu or Proxmox, check that the Pulse agent monitors the host. Run it inside
          each VM or LXC you want to check. Proxmox can report node updates separately.
        </p>
        <InstallerLink kind="machines" />
      </Step>
      <Step title="Choose whether to report packages">
        <p>
          The agent reads local package lists using APT. Older agents checked automatically. Checks
          are now off until you opt in on each machine. Remote commands can stay off.
        </p>
        <AptInstructions />
      </Step>
      <Step title="Verify the report">
        <p>
          After the next report, expand the machine’s row. Look for an APT count and a list refresh,
          both within 24 hours. If you stopped checks, look for “APT checks are off” instead.
        </p>
        <Show
          when={
            isFeatureAvailable('softwareUpdates') &&
            !presentationPolicyIsReadOnly() &&
            sessionCanAccessAlertPolicyConfiguration() &&
            sessionCanWriteAlertPolicy()
          }
        >
          {/* A document navigation keeps repeated reloads after leaving the
              setup dialog reliable in WebKit. The client router skips targets. */}
          <a
            target="_self"
            class="inline-flex min-h-9 items-center gap-1 font-medium text-blue-700 hover:underline dark:text-blue-300"
            href="/alerts/thresholds#package-updates"
          >
            Configure package alerts
            <ChevronRight class="size-4" aria-hidden="true" />
          </a>
        </Show>
      </Step>
    </>
  );
}

function ImageSteps() {
  return (
    <>
      <Step title="Connect the container host">
        <p>
          For standalone Docker or Podman, monitor the host with the Pulse agent. Image checks don’t
          need APT permission or an agent in each app container.
        </p>
        <InstallerLink kind="images" />
      </Step>
      <Step title="Check registry access">
        <p>
          The agent normally checks image tags every six hours. Check that the host can reach the
          registry. A summary-only connection or{' '}
          <code class="[overflow-wrap:anywhere]">PULSE_DISABLE_DOCKER_UPDATE_CHECKS=true</code>{' '}
          prevents image checks.
        </p>
      </Step>
      <Step title="Verify the image">
        <p>
          Select Container images and expand the container’s row. Check the time and image details.
          A changed image can contain the same software version. Local and pinned images are
          excluded.
        </p>
      </Step>
    </>
  );
}

export default function UpdateSetupDialog(props: {
  initialKind: UpdateKind;
  onClose: () => void;
  returnFocus: () => HTMLElement | undefined;
}) {
  const [kind, setKind] = createSignal(props.initialKind);
  return (
    <Dialog
      isOpen
      onClose={props.onClose}
      returnFocus={props.returnFocus}
      ariaLabel="Update checks"
      panelClass="max-w-xl"
    >
      <header class="flex shrink-0 items-center justify-between border-b border-border px-4 py-2">
        <h2 class="text-sm font-medium">Update checks</h2>
        <Button
          type="button"
          size="iconMd"
          variant="ghost"
          aria-label="Close setup guide"
          onClick={props.onClose}
        >
          <X class="size-4" aria-hidden="true" />
        </Button>
      </header>
      <div class="space-y-3 overflow-y-auto p-4 text-xs leading-5">
        <FilterButtonGroup<UpdateKind>
          ariaLabel="Check type"
          variant="compact"
          class="w-full [&>button]:flex-1"
          value={kind()}
          options={[
            {
              value: 'machines',
              label: 'Machines',
              ariaLabel: 'Machines',
              leading: <Server class="size-3.5" aria-hidden="true" />,
            },
            {
              value: 'images',
              label: 'Container images',
              ariaLabel: 'Container images',
              compactLabel: 'Container images',
              leading: <Box class="size-3.5" aria-hidden="true" />,
            },
          ]}
          onChange={setKind}
        />
        <ol class="list-decimal space-y-3 pl-5 text-muted">
          <Show when={kind() === 'machines'} fallback={<ImageSteps />}>
            <MachineSteps />
          </Show>
        </ol>
      </div>
      <p class="shrink-0 border-t border-border bg-surface-alt px-4 py-3 text-xs text-muted">
        This guide doesn’t enable checks or install updates.
      </p>
    </Dialog>
  );
}
