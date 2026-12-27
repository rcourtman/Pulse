import type { DockerUpdateCommands, UpdateInfo, UpdatePlan, VersionInfo } from '@/api/updates';
import { isDockerPullStep, needsDockerDataMove } from '@/utils/updatesPresentation';

export type UpdateChannelOptionValue = 'stable' | 'rc';

interface UpdateChannelCardOption {
  value: UpdateChannelOptionValue;
  title: string;
  description: string;
  tone: 'success' | 'accent';
  disabled?: boolean;
}

export interface UpdateInstallStep {
  id: string;
  title: string;
  command?: string;
  note?: string;
  commandCodeClass?: string;
}

export interface UpdateInstallGuide {
  headerTitle: string;
  headerSummary: string;
  introText: string;
  steps: UpdateInstallStep[];
  manualGuide?: boolean;
  registryLogin?: { promptCommand: string | null };
}

export function getUpdateChannelCardOptions(
  versionInfo?: Pick<VersionInfo, 'isSourceBuild'> | null,
): UpdateChannelCardOption[] {
  return [
    {
      value: 'stable',
      title: 'Stable',
      description: 'Production-ready releases for paid and self-hosted environments',
      tone: 'success',
      disabled: versionInfo?.isSourceBuild,
    },
    {
      value: 'rc',
      title: 'Preview',
      description: 'Beta user-testing builds and release candidates for opt-in validation',
      tone: 'accent',
      disabled: versionInfo?.isSourceBuild,
    },
  ];
}

// Copy shown in the idle Docker box for Pro-runtime containers instead of the
// community pull commands: a Pro compose file pins the exact image digest, so
// a plain `docker compose pull` can never update it, and pulling the public
// rcourtman/pulse image would silently downgrade the install to the community
// build. The digest-pinned commands come from the license server on the
// update-check response when a new release is available.
export const IDLE_DOCKER_PRO_NOTICE =
  'This container runs the Pulse Pro image, so it updates with digest-pinned commands from your license server, not the public rcourtman/pulse image. When a new release is available, the exact commands appear here.';

const proDockerCommandClass =
  'block rounded-md border border-border bg-page p-2 pr-14 font-mono text-xs text-green-700 dark:text-green-400 whitespace-pre-wrap break-all sm:p-3 sm:pr-14 sm:text-sm';

// Reconstruct only the non-secret arguments from the two known broker forms.
// Never redisplay an unrecognised line or carry a password into the command.
const legacyLogin =
  /^printf '%s' '<activation-key>' \| docker login ([a-z0-9.:-]+) -u '([a-z0-9_.@-]+)' --password-stdin$/i;
const promptLogin = /^docker login ('?)([a-z0-9.:-]+)\1 (?:-u|--username) '([a-z0-9_.@-]+)'$/i;
const registryHost =
  /^[a-z0-9](?:[a-z0-9-]*[a-z0-9])?(?:\.[a-z0-9](?:[a-z0-9-]*[a-z0-9])?)*(?::[0-9]{1,5})?$/i;

export function getBrokerRegistryLoginPrompt({
  image,
  loginCommand,
}: DockerUpdateCommands): string | null {
  if (typeof loginCommand !== 'string' || typeof image !== 'string') return null;
  const legacy = legacyLogin.exec(loginCommand);
  const current = legacy ? null : promptLogin.exec(loginCommand);
  const match = legacy ?? current;
  if (!match || match[0] !== loginCommand) return null;
  const [registry, username] = match.slice(legacy ? 1 : 2);
  if (
    registry.length > 253 ||
    !registryHost.test(registry) ||
    !image.startsWith(`${registry}/`) ||
    username.length > 128 ||
    username.startsWith('-') ||
    username.toLowerCase().includes('ppk_live_')
  ) {
    return null;
  }
  return `docker login ${registry} --username '${username}'`;
}

function brokerPasswordPrompt(dockerUpdate: DockerUpdateCommands): string | null {
  return getBrokerRegistryLoginPrompt(dockerUpdate);
}

// The broker's commands set PULSE_IMAGE for that one command. Compose reads
// the same variable from the project's .env on every later run, so without
// this line a plain `docker compose up -d` recreates the container on the
// compose file's default image: the community build after a switch, or the
// previous Pro release after an update.
const pinnedImageRef = /^[a-z0-9][a-z0-9._/:-]*@sha256:[a-f0-9]{64}$/;

export function getDockerImageEnvLine({
  image,
  imageDigest,
}: Pick<DockerUpdateCommands, 'image' | 'imageDigest'>): string | null {
  if (typeof image !== 'string' || typeof imageDigest !== 'string') return null;
  const ref = `${image.trim().toLowerCase()}@${imageDigest.trim().toLowerCase()}`;
  return pinnedImageRef.test(ref) ? `PULSE_IMAGE=${ref}` : null;
}

function buildProDockerUpdateSteps(dockerUpdate: DockerUpdateCommands): UpdateInstallStep[] {
  const envLine = getDockerImageEnvLine(dockerUpdate);
  return [
    ...(envLine
      ? [
          {
            id: 'docker-pro-env',
            title: 'Save the new image in .env',
            command: envLine,
            commandCodeClass: proDockerCommandClass,
            note: 'Put this line in the .env file beside your compose file, replacing any PULSE_IMAGE line already there. Without it, a later plain docker compose up -d puts this container back on the previous image.',
          },
        ]
      : []),
    {
      id: 'docker-pro-pull',
      title: 'Pull the new Pulse Pro image (pinned to this release’s digest)',
      command: dockerUpdate.composePullCommand,
      commandCodeClass: proDockerCommandClass,
    },
    {
      id: 'docker-pro-up',
      title: 'Recreate the container on the new image',
      command: dockerUpdate.composeUpCommand,
      commandCodeClass: proDockerCommandClass,
    },
  ];
}

export function buildUpdateInstallGuide(
  versionInfo: Pick<VersionInfo, 'deploymentType' | 'isDocker'> | null | undefined,
  updateInfo: Pick<UpdateInfo, 'latestVersion' | 'dockerUpdate'> | null | undefined,
  updatePlan: Pick<UpdatePlan, 'canAutoUpdate' | 'readiness' | 'instructions'> | null | undefined,
  isProRuntime = false,
): UpdateInstallGuide | null {
  if (!versionInfo || !updateInfo?.latestVersion) {
    return null;
  }

  const introText = updatePlan?.canAutoUpdate
    ? 'Click "Install Update" above for automatic installation, or update manually:'
    : 'Follow these steps to update manually:';

  if (versionInfo.deploymentType === 'proxmoxve') {
    if (!updatePlan) return null;
    const canAutoUpdate = updatePlan?.canAutoUpdate === true;
    return {
      headerTitle: 'Update Available',
      headerSummary: `Version ${updateInfo?.latestVersion} is ready to install`,
      introText: canAutoUpdate
        ? 'Use "Install Update" above. It stages and verifies the release before stopping Pulse and preserves rollback.'
        : 'Use the supported signed Pulse installer for this manual update.',
      ...(!canAutoUpdate && { manualGuide: true }),
      steps: canAutoUpdate
        ? [
            {
              id: 'proxmox-safe-update',
              title: 'Install from this page',
              note: 'Do not run a legacy community-scripts `update` helper. Under memory or disk pressure it can stop Pulse before its download succeeds.',
            },
          ]
        : [
            {
              id: 'proxmox-signed-installer',
              title: 'Follow the signed installer instructions',
              note: 'Use docs/INSTALL.md from the matching Pulse release and follow its pinned SSH-signature verification flow. Do not run a legacy community-scripts `update` helper.',
            },
          ],
    };
  }

  if (
    versionInfo.deploymentType === 'docker' ||
    (!versionInfo.deploymentType && versionInfo.isDocker)
  ) {
    if (!updatePlan || updatePlan.readiness?.checks.some(needsDockerDataMove)) {
      return null;
    }
    // Pro runtime: only ever show the broker's digest-pinned commands. The
    // community pull below would replace the container with the community
    // build and silently strip Pro features.
    if (updateInfo?.dockerUpdate) {
      return {
        headerTitle: 'Update Available',
        headerSummary: `Version ${updateInfo?.latestVersion} is ready to install`,
        introText:
          'Run these steps on the Docker host, in the folder that holds your compose file:',
        steps: buildProDockerUpdateSteps(updateInfo.dockerUpdate),
        ...(updateInfo.dockerUpdate.loginCommand
          ? { registryLogin: { promptCommand: brokerPasswordPrompt(updateInfo.dockerUpdate) } }
          : {}),
      };
    }
    if (isProRuntime) {
      return {
        headerTitle: 'Update Available',
        headerSummary: `Version ${updateInfo?.latestVersion} is ready to install`,
        introText: 'Follow these steps to update:',
        steps: [
          {
            id: 'docker-pro-unavailable',
            title: '',
            note: 'This container runs the Pulse Pro image, and the license server did not provide Docker update commands for this release. Update from Private Release Access (https://pulserelay.pro/download.html), which shows the digest-pinned pull commands for your license. Do not pull the public rcourtman/pulse image: it would replace this container with the community build.',
          },
        ],
      };
    }
    return {
      headerTitle: 'Update Available',
      headerSummary: `Version ${updateInfo?.latestVersion} is ready to install`,
      introText: updatePlan.instructions?.length
        ? 'Use your existing Docker deployment. Check the backup and data mount before changing the image.'
        : 'Check Now to load the instructions for your Docker deployment.',
      steps: (updatePlan.instructions ?? []).map((instruction, index) =>
        isDockerPullStep(instruction, index)
          ? { id: 'docker-pull', title: 'Pull the image', command: instruction }
          : { id: `docker-step-${index}`, title: '', note: instruction },
      ),
    };
  }

  if (versionInfo.deploymentType === 'systemd' || versionInfo.deploymentType === 'manual') {
    if (!updatePlan) return null;
    return {
      headerTitle: 'Update Available',
      headerSummary: `Version ${updateInfo.latestVersion} is available`,
      introText: updatePlan.canAutoUpdate
        ? 'The installer downloads and verifies the update before stopping Pulse. Keep a full backup of your data and keys.'
        : isProRuntime
          ? 'Use the private Pulse Pro archive for this host. Verify the signature and version before stopping Pulse.'
          : 'Verify the signature and version of the package for this host before stopping Pulse. Keep your existing service and data paths.',
      manualGuide: !updatePlan.canAutoUpdate,
      steps: [],
    };
  }

  if (versionInfo.deploymentType === 'development') {
    return {
      headerTitle: 'Update Available',
      headerSummary: `Version ${updateInfo?.latestVersion} is ready to install`,
      introText,
      steps: [
        {
          id: 'development-pull',
          title: 'Pull the latest changes',
          command: 'git pull origin main',
        },
        {
          id: 'development-build',
          title: 'Rebuild and restart',
          command: 'make build && make run',
        },
      ],
    };
  }

  return null;
}
