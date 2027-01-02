import type {
  UpdateAvailability,
  UpdateInfo,
  UpdatePlan,
  UpdateReadinessCheck,
  VersionInfo,
} from '@/api/updates';
import type { AutoUpdateCapability, UpdateChannel } from '@/types/config';
import { isReleaseVersion, normalizeReleaseVersion } from '@/components/updateVersion';
import { formatRelativeTime } from '@/utils/format';

export function needsDockerDataMove(check: UpdateReadinessCheck): boolean {
  return check.id === 'container-data-persistence' && check.status !== 'pass';
}

// An available release can still need a storage move, an operator or a
// missing readiness result. Only a checked, automatic plan is ready to run.
export function getUpdateReviewLabel(
  plan: Pick<UpdatePlan, 'readiness' | 'canAutoUpdate'> | null | undefined,
): string | null {
  if (!plan?.readiness) return 'Check required';
  const { readiness } = plan;
  if (readiness.checks.some(needsDockerDataMove)) return 'Move data first';
  if (readiness.status !== 'ready' || readiness.checks.some((check) => check.status !== 'pass')) {
    return 'Review checks';
  }
  return plan.canAutoUpdate ? null : 'Manual steps';
}

// The Docker plan supplies one quoted pull command. Its other steps are
// guidance for the operator's existing deployment, never shell snippets.
export function isDockerPullStep(instruction: string, index: number): boolean {
  return index === 0 && instruction.startsWith('docker pull ');
}

interface UpdateBuildBadge {
  label: string;
  className: string;
}

export const UPDATES_PANEL_COPY = {
  title: 'Updates',
  description: 'Keep Pulse up to date. Agent updates are diagnosed under Infrastructure.',
  currentVersionLabel: 'Server version',
  checkNowLabel: 'Check Now',
  checkingLabel: 'Checking...',
  updatePreferencesTitle: 'Update Preferences',
  autoUpdateTitle: 'Automatic Updates',
  autoUpdateDescription: 'Automatically install stable releases overnight. Updates restart Pulse.',
  autoUpdatePreviewDescription:
    'Automatically install Preview builds (alpha, beta, and release candidates) and newer stable releases overnight. Updates restart Pulse.',
  previewChannelTitle: 'Preview channel selected',
  previewChannelDescription:
    'Beta builds and release candidates ship frequently for early testing. Keep preview installs on test or staging environments.',
  previewChannelAutoUpdateNotice:
    'Switching to Preview resets automatic updates to off. Turn on Automatic Updates above to install Preview builds automatically.',
  // The host systemd timer owns the schedule (daily overnight window with a
  // randomized delay, see install.sh). It is not configurable from the UI.
  autoUpdateScheduleNote:
    'Runs once daily overnight via the host systemd timer (stable releases only).',
  autoUpdatePreviewScheduleNote:
    'Runs once daily overnight via the host systemd timer (Preview and newer stable releases).',
  autoUpdateProScheduleNote:
    "Runs once daily overnight between 02:00 and 06:00 local time via Pulse Pro's built-in updater (stable releases only).",
  autoUpdateProPreviewScheduleNote:
    "Runs once daily overnight between 02:00 and 06:00 local time via Pulse Pro's built-in updater (Preview and newer stable releases).",
  autoUpdateUnsupportedEnvDisabled:
    'Automatic updates are disabled by the PULSE_DISABLE_AUTO_UPDATE environment variable on this host.',
  autoUpdateUnsupportedProNotActivated:
    'Activate your Pulse Pro license before enabling automatic updates.',
  autoUpdateUnsupportedBinaryNotWritable:
    'The Pulse binary directory is not writable by the service user, so Pulse Pro cannot install updates automatically.',
  autoUpdateUnsupportedDocker:
    'Your container manager controls updates. First check that Pulse uses persistent storage and verify a full backup.',
  autoUpdateUnsupportedPro:
    'Automatic updates are not available for Pulse Pro installations. Use Check Now to install updates manually.',
  autoUpdateUnsupportedSource: 'Automatic updates are unavailable for source builds.',
  autoUpdateUnsupportedTimerMissing:
    'Automatic updates require the Pulse systemd update timer. Run the server installer with --enable-auto-updates to set it up.',
  autoUpdateUnsupportedTimerDisabled:
    'The host pulse-update.timer systemd unit is disabled. Enable it on the host to allow automatic updates.',
  autoUpdateUnsupportedHelperMissing:
    'The host auto-update helper script is missing. Re-run the server installer to restore it.',
  autoUpdateUnsupportedDeployment:
    'Automatic updates are only supported on systemd and Proxmox VE host installations.',
  autoUpdatePreviewHelperOutdated:
    'This host has an older auto-update script that only installs stable releases. Run the server installer once to refresh it before enabling automatic Preview updates.',
} as const;

interface AutoUpdateControlState {
  supported: boolean;
  disabledReason: string | null;
  description: string;
  scheduleNote: string;
}

export function getAutoUpdateControlState(params: {
  channel: UpdateChannel;
  versionInfo?: Pick<VersionInfo, 'isSourceBuild' | 'isDocker' | 'deploymentType'> | null;
  isProRuntime?: boolean;
  capability?: AutoUpdateCapability | null;
  envLocked?: boolean;
}): AutoUpdateControlState {
  const isPreview = params.channel === 'rc';
  const isInAppPro = params.capability?.mechanism === 'in_app' || Boolean(params.isProRuntime);
  const description = isPreview
    ? UPDATES_PANEL_COPY.autoUpdatePreviewDescription
    : UPDATES_PANEL_COPY.autoUpdateDescription;
  const scheduleNote = isInAppPro
    ? isPreview
      ? UPDATES_PANEL_COPY.autoUpdateProPreviewScheduleNote
      : UPDATES_PANEL_COPY.autoUpdateProScheduleNote
    : isPreview
      ? UPDATES_PANEL_COPY.autoUpdatePreviewScheduleNote
      : UPDATES_PANEL_COPY.autoUpdateScheduleNote;

  const reasonToCopy = (reason?: string): string => {
    switch (reason) {
      case 'env_disabled':
        return UPDATES_PANEL_COPY.autoUpdateUnsupportedEnvDisabled;
      case 'docker':
        return UPDATES_PANEL_COPY.autoUpdateUnsupportedDocker;
      case 'pro':
        return UPDATES_PANEL_COPY.autoUpdateUnsupportedPro;
      case 'pro_not_activated':
        return UPDATES_PANEL_COPY.autoUpdateUnsupportedProNotActivated;
      case 'binary_not_writable':
        return UPDATES_PANEL_COPY.autoUpdateUnsupportedBinaryNotWritable;
      case 'source_build':
        return UPDATES_PANEL_COPY.autoUpdateUnsupportedSource;
      case 'timer_not_installed':
        return UPDATES_PANEL_COPY.autoUpdateUnsupportedTimerMissing;
      case 'timer_disabled':
        return UPDATES_PANEL_COPY.autoUpdateUnsupportedTimerDisabled;
      case 'helper_missing':
        return UPDATES_PANEL_COPY.autoUpdateUnsupportedHelperMissing;
      default:
        return UPDATES_PANEL_COPY.autoUpdateUnsupportedDeployment;
    }
  };

  if (params.envLocked) {
    return {
      supported: false,
      disabledReason: UPDATES_PANEL_COPY.autoUpdateUnsupportedEnvDisabled,
      description,
      scheduleNote,
    };
  }

  if (params.capability) {
    if (!params.capability.supported) {
      return {
        supported: false,
        disabledReason: reasonToCopy(params.capability.reason),
        description,
        scheduleNote,
      };
    }
    if (isPreview && !params.capability.previewSupported) {
      return {
        supported: false,
        disabledReason:
          params.capability.previewReason === 'helper_outdated'
            ? UPDATES_PANEL_COPY.autoUpdatePreviewHelperOutdated
            : UPDATES_PANEL_COPY.autoUpdateUnsupportedDeployment,
        description,
        scheduleNote,
      };
    }
    return {
      supported: true,
      disabledReason: null,
      description,
      scheduleNote,
    };
  }

  if (params.versionInfo?.isSourceBuild) {
    return {
      supported: false,
      disabledReason: UPDATES_PANEL_COPY.autoUpdateUnsupportedSource,
      description,
      scheduleNote,
    };
  }
  if (params.versionInfo?.isDocker || params.versionInfo?.deploymentType === 'docker') {
    return {
      supported: false,
      disabledReason: UPDATES_PANEL_COPY.autoUpdateUnsupportedDocker,
      description,
      scheduleNote,
    };
  }
  if (params.isProRuntime) {
    return {
      supported: false,
      disabledReason: UPDATES_PANEL_COPY.autoUpdateUnsupportedPro,
      description,
      scheduleNote,
    };
  }

  return {
    supported: true,
    disabledReason: null,
    description,
    scheduleNote,
  };
}

export function getUpdateBuildBadges(
  versionInfo?: Pick<VersionInfo, 'isDevelopment' | 'isDocker' | 'isSourceBuild'> | null,
): UpdateBuildBadge[] {
  if (!versionInfo) return [];

  const badges: UpdateBuildBadge[] = [];

  if (versionInfo.isDevelopment) {
    badges.push({
      label: 'Development',
      className:
        'inline-flex items-center px-2 py-0.5 text-[10px] font-medium rounded-full bg-amber-100 text-amber-700 dark:bg-amber-900/25 dark:text-amber-300',
    });
  }

  if (versionInfo.isDocker) {
    badges.push({
      label: 'Docker',
      className:
        'inline-flex items-center px-2 py-0.5 text-[10px] font-medium rounded-full bg-blue-100 text-blue-700 dark:bg-blue-900/25 dark:text-blue-300',
    });
  }

  if (versionInfo.isSourceBuild) {
    badges.push({
      label: 'Source',
      className:
        'inline-flex items-center px-2 py-0.5 text-[10px] font-medium rounded-full bg-surface-alt text-base-content',
    });
  }

  return badges;
}

export function getUpdateAvailabilityHeading(available: boolean): string {
  return available ? 'Available' : 'Status';
}

type UpdatePresentationState =
  UpdateAvailability | 'ahead_of_stable' | 'not_checked' | 'checking' | 'source';

const isPreviewVersion = (version?: string): boolean =>
  Boolean(version) && isReleaseVersion(version!) && version!.includes('-');

// The server confirmed there is nothing newer to offer, but the newest release
// it compared against is a stable version older than the running preview.
function isAheadOfStable(info: UpdateInfo): boolean {
  return (
    isPreviewVersion(info.currentVersion) &&
    !info.isPrerelease &&
    isReleaseVersion(info.latestVersion ?? '') &&
    !isPreviewVersion(info.latestVersion)
  );
}

export function getUpdateAvailabilityState(
  info: UpdateInfo | null | undefined,
  options: { sourceBuild?: boolean; checking?: boolean; error?: string | null } = {},
): UpdatePresentationState {
  if (options.sourceBuild) return 'source';
  if (options.checking) return 'checking';
  if (options.error) return 'unavailable';
  if (!info) return 'not_checked';
  if (info.available) return 'available';
  if (info.availability === 'unavailable' || info.warning) return 'unavailable';
  if (info.preparingVersion) return 'preparing';
  if (info.availability === 'up_to_date') {
    return isAheadOfStable(info) ? 'ahead_of_stable' : 'up_to_date';
  }
  return 'unavailable';
}

export function getUpdatePrimaryStatusLabel(state: UpdatePresentationState): string {
  switch (state) {
    case 'source':
      return 'Source build';
    case 'checking':
      return UPDATES_PANEL_COPY.checkingLabel;
    case 'available':
      return 'Update Ready';
    case 'preparing':
      return 'Update is still being prepared';
    case 'up_to_date':
      return 'Up to date';
    case 'ahead_of_stable':
      return 'Ahead of stable';
    case 'unavailable':
      return 'Could not confirm update status';
    default:
      return 'Not checked yet';
  }
}

export function getUpdatePreparationDescription(
  info: UpdateInfo | null | undefined,
): string | undefined {
  if (!info?.preparingVersion) return undefined;
  return `Version ${info.preparingVersion} has been released. Its update for this installation is still being prepared. Check again shortly.`;
}

export function getAheadOfStableDescription(
  info: UpdateInfo | null | undefined,
  channel: UpdateChannel,
): string | undefined {
  if (!info || getUpdateAvailabilityState(info) !== 'ahead_of_stable') return undefined;
  const current = normalizeReleaseVersion(info.currentVersion);
  const latest = normalizeReleaseVersion(info.latestVersion);
  const comparison = `The latest stable version is ${latest}. You are running ${current}, a newer preview version.`;
  if (channel !== 'stable') return comparison;
  return `${comparison} Stable will offer an update once a stable version newer than yours is released. To get new preview versions before then, choose Preview below.`;
}

export function getUpdateCheckNotice(info: UpdateInfo | null | undefined):
  | {
      tone: 'success' | 'info' | 'error';
      message: string;
    }
  | undefined {
  const state = getUpdateAvailabilityState(info);
  if (state === 'available') return undefined;
  if (state === 'up_to_date')
    return { tone: 'success', message: 'You are running the latest version' };
  if (state === 'ahead_of_stable')
    return {
      tone: 'info',
      message: `You are ahead of the latest stable version, ${normalizeReleaseVersion(info?.latestVersion)}`,
    };
  if (state === 'preparing') return { tone: 'info', message: getUpdatePrimaryStatusLabel(state) };
  return { tone: 'error', message: getUpdatePrimaryStatusLabel('unavailable') };
}

export function getUpdateCheckModeLabel(enabled: boolean, sourceBuild = false): string {
  if (sourceBuild) return 'Release updates disabled';
  return enabled ? 'Auto-check enabled' : 'Manual checks only';
}

// The displayed verdict can come from a day-old cached check, so "Up to date"
// must carry the age of the check it is based on or it reads as a live
// comparison (#1601).
export function getUpdateCheckedLabel(
  lastCheckedMs: number | null | undefined,
  nowMs = Date.now(),
  checkFailed = false,
): string {
  if (!lastCheckedMs || lastCheckedMs <= 0) return checkFailed ? '' : 'Not checked yet';
  const relative = formatRelativeTime(lastCheckedMs, { now: nowMs });
  return relative ? `Checked ${relative}` : 'Not checked yet';
}

export function getUpdateCheckActionLabel(checking: boolean): string {
  return checking ? UPDATES_PANEL_COPY.checkingLabel : UPDATES_PANEL_COPY.checkNowLabel;
}

// Older servers serialize an unknown release date as Go's zero time.
export function formatUpdateReleaseDate(value?: string): string | undefined {
  if (!value || value.startsWith('0001-01-01')) return undefined;
  const date = new Date(value);
  return Number.isFinite(date.getTime()) ? date.toLocaleDateString() : undefined;
}
