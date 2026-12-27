import { A, useNavigate } from '@solidjs/router';
import BoxesIcon from 'lucide-solid/icons/boxes';
import ChevronRightIcon from 'lucide-solid/icons/chevron-right';
import HardDriveIcon from 'lucide-solid/icons/hard-drive';
import { For, Show, createEffect, onCleanup, onMount, type Component } from 'solid-js';
import { SettingsAPI } from '@/api/settings';
import { buildInfrastructureOnboardingPath } from '@/components/Settings/infrastructureWorkspaceModel';
import { PageHeader } from '@/components/shared/PageHeader';
import { useWebSocket } from '@/contexts/appRuntime';
import { startsWithFirstSystem } from '@/features/firstSystem/firstSystem';
import { getPlatformIcon } from '@/features/platformPage/platformIcon';
import { AI_SETUP_PATH } from '@/routing/resourceLinks';
import { sessionCanManageAPIAccess } from '@/stores/sessionSettingsCapabilities';
import { updateRuntimeDisplayFromResponse } from '@/stores/systemSettings';
import { isFeatureAvailable } from '@/utils/featureReleases';
import { logger } from '@/utils/logger';

const CHECK_INTERVAL_MS = 10_000;

const CHOICES: readonly {
  name: string;
  shows: string;
  needs: string;
  step: Parameters<typeof buildInfrastructureOnboardingPath>[0];
  icon: Component<{ class?: string; title?: string }>;
}[] = [
  {
    name: 'Proxmox',
    shows: 'Virtual machines, containers, storage and backups',
    needs: 'You run one command on the Proxmox server',
    step: 'pve',
    icon: getPlatformIcon('proxmox'),
  },
  {
    name: 'A Linux, Windows or Mac machine',
    shows: 'Processor, memory, disks and temperatures',
    needs: 'You run one command on the machine',
    step: 'linux-host',
    icon: getPlatformIcon('standalone'),
  },
  {
    name: 'Docker',
    shows: 'Every container, and whether it is healthy',
    needs: 'You run one command on the Docker machine',
    step: 'docker',
    icon: getPlatformIcon('docker'),
  },
  {
    name: 'TrueNAS',
    shows: 'Pools, disks, apps and replication',
    needs: 'You need an API key from TrueNAS',
    step: 'truenas',
    icon: getPlatformIcon('truenas'),
  },
  {
    name: 'Unraid',
    shows: 'The array, disks and containers',
    needs: 'You run one command in the Unraid terminal',
    step: 'unraid',
    icon: HardDriveIcon,
  },
  {
    name: 'Something else',
    shows: 'VMware, Kubernetes, Proxmox Backup Server and more',
    needs: 'See the full list',
    step: 'pick',
    icon: BoxesIcon,
  },
];

/** Where a new install starts: one question, and nothing else to learn yet. */
export default function FirstSystem() {
  const navigate = useNavigate();
  const { state } = useWebSocket();

  // Someone can come here with nothing left to do, from a bookmark or because
  // the first system has just reported.
  createEffect(() => {
    if (startsWithFirstSystem(state.resources) === false) navigate('/', { replace: true });
  });

  // A saved connection counts before its first reading arrives.
  onMount(() => {
    const check = async () => {
      try {
        updateRuntimeDisplayFromResponse(await SettingsAPI.getRuntimeDisplay());
      } catch (error) {
        logger.debug('Could not check for a first system', error);
      }
    };
    void check();
    const timer = setInterval(() => void check(), CHECK_INTERVAL_MS);
    onCleanup(() => clearInterval(timer));
  });

  return (
    <div class="mx-auto max-w-3xl px-1 py-6 sm:py-12">
      <PageHeader
        title="What should Pulse look after first?"
        description="Pick one to begin with. You can add the rest whenever you like, and pages appear as there is something to put in them."
        descriptionVisibility="always"
        descriptionClass="max-w-xl"
      />
      <ul class="mt-6 grid gap-3 sm:mt-8 sm:grid-cols-2">
        <For each={CHOICES}>
          {({ name, shows, needs, step, icon: Icon }) => (
            <li>
              <A
                href={buildInfrastructureOnboardingPath(step)}
                class="group flex h-full items-center gap-3 rounded-lg border border-border bg-surface p-4 transition-colors hover:border-blue-500 hover:bg-surface-hover focus-visible:outline-solid focus-visible:outline-2 focus-visible:outline-offset-2 focus-visible:outline-blue-500"
              >
                <span
                  aria-hidden="true"
                  class="flex h-10 w-10 shrink-0 items-center justify-center rounded-md bg-surface-alt text-base-content"
                >
                  <Icon class="h-5 w-5" title="" />
                </span>
                <span class="min-w-0 flex-1">
                  <span class="block text-sm font-semibold text-base-content">{name}</span>
                  <span class="mt-0.5 block text-sm text-base-content">{shows}</span>
                  <span class="mt-0.5 block text-xs text-muted">{needs}</span>
                </span>
                <ChevronRightIcon
                  class="h-4 w-4 shrink-0 text-muted group-hover:text-blue-600 dark:group-hover:text-blue-400"
                  aria-hidden="true"
                />
              </A>
            </li>
          )}
        </For>
      </ul>
      <p class="mt-6 text-sm text-muted">
        Know its address but not what it is?{' '}
        <A
          href={buildInfrastructureOnboardingPath('detect')}
          class="font-medium text-blue-700 hover:underline dark:text-blue-300"
        >
          Let Pulse find out
        </A>
        <Show when={isFeatureAvailable('aiSetup') && sessionCanManageAPIAccess()}>
          <span class="mt-2 block">
            Use an AI assistant such as Claude Code?{' '}
            <A
              href={AI_SETUP_PATH}
              class="font-medium text-blue-700 hover:underline dark:text-blue-300"
            >
              Set up with your own AI
            </A>
          </span>
        </Show>
      </p>
    </div>
  );
}
