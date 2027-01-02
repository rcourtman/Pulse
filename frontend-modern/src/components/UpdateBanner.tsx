import {
  Show,
  Suspense,
  createSignal,
  createEffect,
  createMemo,
  For,
  lazy,
  onCleanup,
} from 'solid-js';
import AlertTriangleIcon from 'lucide-solid/icons/alert-triangle';
import ChevronDownIcon from 'lucide-solid/icons/chevron-down';
import CircleAlertIcon from 'lucide-solid/icons/circle-alert';
import DownloadIcon from 'lucide-solid/icons/download';
import XIcon from 'lucide-solid/icons/x';
import { ActionIconButton, Button, CopyValueButton } from '@/components/shared/Button';
import { updateStore } from '@/stores/updates';
import { runtimeCapabilities } from '@/stores/license';
import { presentationPolicyIsReadOnly } from '@/stores/sessionPresentationPolicy';
import {
  sessionCanApplySystemUpdates,
  sessionCanReadSystemSettings,
} from '@/stores/sessionSettingsCapabilities';
import type { UpdatePlan } from '@/api/updates';
import { getUpdatePlanForOffer } from '@/stores/updatePlan';
import { UpdateConfirmationModal } from './UpdateConfirmationModal';
import { UpdateReadinessChecksPanel, getUpdateReadinessCounts } from './UpdateReadinessChecksPanel';
import { copyToClipboard } from '@/utils/clipboard';
import { logger } from '@/utils/logger';
import { buildReleaseNotesUrl } from '@/components/updateVersion';
import { isDockerPullStep, needsDockerDataMove } from '@/utils/updatesPresentation';

// Needs the markdown parser and sanitizer, which no page waits for. The banner
// works without this preview, so one that fails to load is left out.
const UpdateHighlights = lazy(() =>
  import('./UpdateHighlights').catch(() => ({ default: () => null })),
);

// The Pro binary self-updates from the license server download broker (see
// internal/updates/pro_update.go), so in-app apply keeps the Pro runtime.
// The portal is the manual path for deployments the updater cannot drive
// (e.g. Docker), where the community pull/instructions would strip Pro.
const PRO_RELEASE_ACCESS_URL = 'https://pulserelay.pro/download.html';
const BANNER_DETAILS_ID = 'update-banner-details';

export function UpdateBanner() {
  const [isExpanded, setIsExpanded] = createSignal(false);
  const [updatePlan, setUpdatePlan] = createSignal<UpdatePlan | null>(null);
  const [planLoading, setPlanLoading] = createSignal(false);
  const [planError, setPlanError] = createSignal<string | null>(null);
  const [planRetryCount, setPlanRetryCount] = createSignal(0);
  const [showConfirmModal, setShowConfirmModal] = createSignal(false);
  const [isApplying, setIsApplying] = createSignal(false);
  const [copiedKey, setCopiedKey] = createSignal<string | null>(null);
  const [copyError, setCopyError] = createSignal<string | null>(null);
  const [copyAnnouncement, setCopyAnnouncement] = createSignal('');
  let latestPlanRequestID = 0;
  let copiedTimer: ReturnType<typeof setTimeout> | undefined;

  onCleanup(() => {
    // Invalidate any plan request still settling after this banner unmounts.
    // Navigation-aborted requests are stale work, not user-visible failures.
    latestPlanRequestID += 1;
    if (copiedTimer) clearTimeout(copiedTimer);
  });

  const canReadUpdates = () =>
    runtimeCapabilities()?.hosted_mode !== true && sessionCanReadSystemSettings();
  const canApplyUpdate = () =>
    canReadUpdates() && !presentationPolicyIsReadOnly() && sessionCanApplySystemUpdates();
  const bannerVisible = () => updateStore.isUpdateVisible() && canReadUpdates();

  const visibleOffer = createMemo(() => {
    if (!bannerVisible()) return null;
    const info = updateStore.updateInfo();
    return info?.available && info.latestVersion?.trim() ? info : null;
  });

  createEffect(() => {
    const info = visibleOffer();
    planRetryCount();
    const requestID = ++latestPlanRequestID;
    setShowConfirmModal(false);
    setUpdatePlan(null);
    setPlanError(null);

    if (!info) {
      setPlanLoading(false);
      return;
    }

    setPlanLoading(true);
    void getUpdatePlanForOffer(info)
      .then((plan) => {
        if (requestID === latestPlanRequestID) {
          setUpdatePlan(plan);
          setPlanError(null);
          setPlanLoading(false);
        }
      })
      .catch((error) => {
        if (requestID !== latestPlanRequestID) return;
        setUpdatePlan(null);
        setPlanLoading(false);
        const detail = error instanceof Error && error.message.trim() ? error.message.trim() : '';
        setPlanError(detail || 'Could not load update instructions or upgrade checks.');
        logger.error('Failed to fetch update plan', error);
      });
  });

  const retryPlanFetch = () => {
    setPlanRetryCount((count) => count + 1);
  };

  const releaseNotesUrl = createMemo(() =>
    buildReleaseNotesUrl(updateStore.updateInfo()?.latestVersion),
  );

  // The compiled Pro binary self-updates from the license server download
  // broker, so in-app apply is safe and keeps the Pro runtime; only the
  // manual instructions differ (community pull/console steps would install
  // the community build). This keys off the binary's runtime identity
  // (business hooks presence), NOT the license tier: a community binary with
  // an active Pro license follows the normal community paths.
  const isProEdition = () => runtimeCapabilities()?.runtime?.build === 'pro';
  const readiness = () => updatePlan()?.readiness;
  const storageWarning = () => readiness()?.checks.some(needsDockerDataMove);
  const isDocker = () =>
    updateStore.versionInfo()?.deploymentType === 'docker' || updateStore.versionInfo()?.isDocker;
  const readinessCounts = createMemo(() => getUpdateReadinessCounts(readiness()));
  const readinessBlocked = () => readinessCounts().isBlocked;
  const readinessWarningLabel = () => {
    const warnings = readinessCounts().warnings;
    if (warnings > 0) {
      return `${warnings} upgrade ${warnings === 1 ? 'warning' : 'warnings'}`;
    }
    return 'Upgrade checks need review';
  };

  const handleApplyUpdate = () => {
    if (!canApplyUpdate()) {
      return;
    }
    if (readinessBlocked()) {
      setIsExpanded(true);
      return;
    }
    setShowConfirmModal(true);
  };

  const handleConfirmUpdate = async () => {
    setIsApplying(true);
    try {
      // The shared store action owns the POST and error toast.
      const started = await updateStore.applyUpdate();
      if (started) {
        // Close confirmation - GlobalUpdateProgressWatcher will auto-open the progress modal
        setShowConfirmModal(false);
      }
    } finally {
      setIsApplying(false);
    }
  };

  const handleCopy = async (text: string, key: string, label: string) => {
    setCopyError(null);
    const success = await copyToClipboard(text);
    if (!success) {
      setCopiedKey(null);
      const failureMessage =
        'Unable to copy to clipboard. Select the command text to copy manually.';
      setCopyError(failureMessage);
      setCopyAnnouncement(failureMessage);
      logger.error(
        'Failed to copy update instruction to clipboard',
        new Error('clipboard copy failed'),
      );
      return;
    }
    setCopiedKey(key);
    setCopyAnnouncement(`${label} copied to clipboard.`);
    if (copiedTimer) clearTimeout(copiedTimer);
    copiedTimer = setTimeout(() => {
      setCopiedKey(null);
      setCopyAnnouncement('');
    }, 2000);
  };

  // Get deployment type message
  const getUpdateInstructions = () => {
    const versionInfo = updateStore.versionInfo();
    const deploymentType = versionInfo?.deploymentType || 'systemd';

    switch (deploymentType) {
      case 'proxmoxve': {
        // Pulse's own update helper also gives native systemd hosts this type.
        const plan = updatePlan();
        if (!plan) return '';
        return plan.canAutoUpdate
          ? 'Use Apply Update here. Avoid legacy community update helpers.'
          : 'Use the signed Pulse installer. Avoid legacy community update helpers.';
      }
      case 'source':
        return 'Source: pull and rebuild';
      case 'mock':
        return 'Mock environment: updates run automatically for integration tests';
      default:
        return ''; // No message, just the version info
    }
  };

  const getShortMessage = () => {
    const info = updateStore.updateInfo();
    if (!info) return '';
    if (storageWarning()) return 'Move Pulse data before updating';
    return `New version available: ${info.latestVersion}`;
  };

  return (
    <Show when={bannerVisible()}>
      <div
        data-testid="update-banner"
        role="region"
        aria-label="Pulse update available"
        class="update-banner bg-blue-50 dark:bg-blue-900/25 border-b border-blue-200 dark:border-blue-800 text-blue-800 dark:text-blue-200 relative animate-slideDown"
      >
        <span class="sr-only" role="status" aria-live="polite">
          {copyAnnouncement()}
        </span>
        {/* On a phone the banner is one line above every page: what is new, and
            the arrow that opens the checks and steps. */}
        <div class="px-4 py-1.5 max-sm:py-0.5">
          <div class="flex items-center justify-between gap-2">
            <div class="flex min-w-0 items-center gap-3">
              {/* Update icon */}
              <DownloadIcon class="w-4 h-4 shrink-0" aria-hidden="true" />

              <div class="flex items-center gap-2.5 sm:gap-3 flex-wrap">
                <span class="text-sm font-medium">{getShortMessage()}</span>

                {/* Pre-release badge */}
                <Show when={updateStore.updateInfo()?.isPrerelease && !isExpanded()}>
                  <span class="px-2 py-0.5 text-xs font-medium bg-orange-100 dark:bg-orange-900 text-orange-800 dark:text-orange-200 rounded-sm">
                    Pre-release
                  </span>
                </Show>

                {/* Loading update plan indicator */}
                <Show when={planLoading() && !updatePlan() && !isExpanded()}>
                  <span role="status" class="text-xs text-blue-700 dark:text-blue-300">
                    Checking update options…
                  </span>
                </Show>

                {/* Plan fetch error indicator & retry */}
                <Show when={planError() && !isExpanded()}>
                  <span class="inline-flex items-center gap-1 rounded-sm bg-red-100 px-2 py-0.5 text-xs font-medium text-red-800 dark:bg-red-900/50 dark:text-red-200">
                    <CircleAlertIcon class="h-3.5 w-3.5 shrink-0" aria-hidden="true" />
                    Update check incomplete
                  </span>
                  <Button type="button" variant="secondary" size="xs" onClick={retryPlanFetch}>
                    Retry
                  </Button>
                </Show>

                {/* Blocked upgrade checks (all deployments) */}
                <Show when={readinessBlocked() && !isExpanded()}>
                  <span class="inline-flex items-center gap-1 max-sm:hidden rounded-sm bg-red-100 px-2 py-0.5 text-xs font-medium text-red-800 dark:bg-red-900/50 dark:text-red-200">
                    <CircleAlertIcon class="h-3.5 w-3.5 shrink-0" aria-hidden="true" />
                    Update blocked
                  </span>
                  <button
                    type="button"
                    onClick={() => setIsExpanded(true)}
                    class="max-sm:hidden min-h-6 rounded-sm border border-red-300 bg-surface px-2.5 py-0.5 text-xs font-medium text-red-800 transition-colors hover:bg-red-100 focus:outline-hidden focus-visible:ring-2 focus-visible:ring-red-500/70 dark:border-red-700 dark:text-red-200 dark:hover:bg-red-900/40"
                  >
                    Review checks
                  </button>
                </Show>

                {/* Apply Update Button (automated deployments; Pro applies
                    the private build from the license server broker) */}
                <Show
                  when={
                    canApplyUpdate() &&
                    updatePlan()?.canAutoUpdate &&
                    !isExpanded() &&
                    !readinessBlocked()
                  }
                >
                  <Button type="button" variant="primary" size="sm" onClick={handleApplyUpdate}>
                    Apply Update
                  </Button>
                </Show>

                {/* Upgrade warnings indicator (non-blocking attention checks) */}
                <Show when={!readinessBlocked() && readinessCounts().hasWarnings && !isExpanded()}>
                  <button
                    type="button"
                    onClick={() => setIsExpanded(true)}
                    class="max-sm:hidden rounded-sm bg-amber-100 px-2 py-0.5 text-xs font-medium text-amber-900 transition-colors hover:bg-amber-200/80 focus:outline-hidden focus-visible:ring-2 focus-visible:ring-amber-500/70 dark:bg-amber-900/50 dark:text-amber-200 dark:hover:bg-amber-900/75"
                  >
                    {readinessWarningLabel()}
                  </button>
                </Show>

                {/* Manual Steps Badge (non-automated community deployments) */}
                <Show
                  when={
                    updatePlan() &&
                    !updatePlan()?.canAutoUpdate &&
                    !isExpanded() &&
                    !isProEdition() &&
                    !readinessBlocked()
                  }
                >
                  <span class="max-sm:hidden px-2 py-0.5 text-xs font-medium bg-orange-100 dark:bg-orange-900 text-orange-800 dark:text-orange-200 rounded-sm">
                    Manual steps required
                  </span>
                </Show>

                {/* Pro edition without auto-update (e.g. Docker): the community
                    pull instructions would strip Pro, so route to the portal */}
                <Show
                  when={
                    isProEdition() &&
                    updatePlan() &&
                    !updatePlan()?.canAutoUpdate &&
                    !isExpanded() &&
                    !storageWarning() &&
                    !readinessBlocked()
                  }
                >
                  <a
                    href={PRO_RELEASE_ACCESS_URL}
                    target="_blank"
                    rel="noopener noreferrer"
                    class="px-3 py-1 text-sm font-medium text-white bg-blue-600 hover:bg-blue-700 rounded-sm transition-colors focus:outline-hidden focus-visible:ring-2 focus-visible:ring-blue-500 focus-visible:ring-offset-1"
                  >
                    Update via Private Release Access →
                  </a>
                </Show>

                {!isExpanded() &&
                  !isProEdition() &&
                  !readinessBlocked() &&
                  getUpdateInstructions() && (
                    <>
                      <span class="text-blue-600 dark:text-blue-400 text-sm hidden sm:inline short-phone:hidden">
                        •
                      </span>
                      <span class="text-blue-600 dark:text-blue-400 text-sm hidden sm:inline short-phone:hidden">
                        {getUpdateInstructions()}
                      </span>
                    </>
                  )}
                {!isExpanded() && (
                  <a
                    href={releaseNotesUrl()}
                    target="_blank"
                    rel="noopener noreferrer"
                    class="text-blue-600 dark:text-blue-400 underline text-sm hidden min-h-6 items-center sm:inline-flex short-phone:hidden hover:text-blue-700 dark:hover:text-blue-300 rounded-xs focus:outline-hidden focus-visible:ring-2 focus-visible:ring-blue-500/70"
                  >
                    View details →
                  </a>
                )}
              </div>
            </div>

            <div class="flex shrink-0 items-center gap-1">
              {/* Expand/Collapse button */}
              <ActionIconButton
                onClick={() => setIsExpanded(!isExpanded())}
                tone="accentGhost"
                size="sm"
                title={isExpanded() ? 'Show less' : 'Show more'}
                label={isExpanded() ? 'Hide update details' : 'Show update details'}
                aria-expanded={isExpanded()}
                aria-controls={BANNER_DETAILS_ID}
              >
                <ChevronDownIcon
                  class={`w-4 h-4 transform transition-transform ${isExpanded() ? 'rotate-180' : ''}`}
                  aria-hidden="true"
                />
              </ActionIconButton>

              {/* Dismiss button */}
              <ActionIconButton
                onClick={() => updateStore.dismissUpdate()}
                tone="accentGhost"
                size="sm"
                label="Dismiss this update"
              >
                <XIcon class="w-4 h-4" aria-hidden="true" />
              </ActionIconButton>
            </div>
          </div>

          {/* Expanded content */}
          <Show when={isExpanded()}>
            <div id={BANNER_DETAILS_ID} class="mt-2 pb-1">
              <div class="text-sm text-blue-700 dark:text-blue-300 space-y-1">
                <p>
                  <span class="font-medium">Current:</span>{' '}
                  {updateStore.versionInfo()?.version || 'Unknown'} →
                  <span class="font-medium ml-1">Latest:</span>{' '}
                  {updateStore.updateInfo()?.latestVersion}
                </p>

                {/* Plan fetch loading or error state */}
                <Show when={planLoading() && !updatePlan()}>
                  <p role="status" class="text-xs text-blue-700 dark:text-blue-300 pt-1">
                    Loading update instructions and upgrade checks…
                  </p>
                </Show>

                <Show when={planError()}>
                  {(message) => (
                    <div
                      role="alert"
                      class="mt-2 flex flex-wrap items-center justify-between gap-2 rounded-md border border-red-300 bg-red-50 p-3 text-sm text-red-900 dark:border-red-800 dark:bg-red-950/40 dark:text-red-100"
                    >
                      <div class="flex min-w-0 items-start gap-2">
                        <CircleAlertIcon class="mt-0.5 h-4 w-4 shrink-0" aria-hidden="true" />
                        <div class="min-w-0">
                          <div class="font-medium">
                            Could not load update instructions or upgrade checks
                          </div>
                          <Show
                            when={
                              message() !== 'Could not load update instructions or upgrade checks.'
                            }
                          >
                            <p class="mt-0.5 text-xs text-red-800 dark:text-red-200">{message()}</p>
                          </Show>
                        </div>
                      </div>
                      <Button type="button" variant="secondary" size="sm" onClick={retryPlanFetch}>
                        Retry
                      </Button>
                    </div>
                  )}
                </Show>

                {/* What's new preview (customer-facing improvements or historical Highlights) */}
                <Suspense>
                  <UpdateHighlights
                    releaseNotes={updateStore.updateInfo()?.releaseNotes}
                    version={updateStore.updateInfo()?.latestVersion}
                  />
                </Suspense>

                {/* Pro edition with in-app apply: updates install the private
                    Pulse Pro build from the license server */}
                <Show when={isProEdition() && updatePlan()?.canAutoUpdate}>
                  <p class="text-xs">
                    Updates install the private Pulse Pro build from the license server, so applying
                    keeps Pro features (Audit, RBAC, Reporting, SSO).
                  </p>
                </Show>

                {/* Pro edition without auto-update: portal update path (the
                    community instructions below would strip Pro features) */}
                <Show
                  when={
                    isProEdition() &&
                    updatePlan() &&
                    !updatePlan()?.canAutoUpdate &&
                    !storageWarning() &&
                    !readinessBlocked()
                  }
                >
                  <div class="mt-2 p-3 rounded-md border bg-blue-100 dark:bg-blue-950/25 border-blue-300 dark:border-blue-700 text-blue-800 dark:text-blue-200">
                    <div class="font-medium mb-1">Pulse Pro update</div>
                    <Show
                      when={updateStore.updateInfo()?.dockerUpdate}
                      fallback={
                        <>
                          <p>
                            This deployment updates manually, and the public community build would
                            remove Pro features (Audit, RBAC, Reporting, SSO). Update from Private
                            Release Access instead:
                          </p>
                          <ol class="list-decimal ml-5 mt-1 space-y-0.5">
                            <li>
                              Download the new Pro archive and its{' '}
                              <code class="font-mono text-xs">.sshsig</code> sidecar from the
                              portal.
                            </li>
                            <li>
                              Run{' '}
                              <code class="font-mono text-xs">
                                sudo bash install.sh --archive ./pulse-pro-…tar.gz
                              </code>
                              .
                            </li>
                          </ol>
                        </>
                      }
                    >
                      {(dockerUpdate) => (
                        <>
                          <p>
                            This container runs the Pulse Pro image (the public rcourtman/pulse
                            image would remove Pro features). Run these digest-pinned commands on
                            the Docker host, or copy them from Settings → Updates:
                          </p>
                          <ol class="mt-2 space-y-2">
                            <li class="bg-surface-alt rounded-sm border border-blue-200 dark:border-blue-700 p-2">
                              <div class="flex items-start justify-between gap-2">
                                <code class="text-xs text-base-content font-mono flex-1 break-all">
                                  {dockerUpdate().composePullCommand}
                                </code>
                                <CopyValueButton
                                  value={dockerUpdate().composePullCommand}
                                  copied={copiedKey() === 'pro-docker-pull'}
                                  onCopyValue={(val) =>
                                    handleCopy(val, 'pro-docker-pull', 'Docker pull command')
                                  }
                                  label={
                                    copiedKey() === 'pro-docker-pull'
                                      ? 'Copied Docker pull command'
                                      : 'Copy Docker pull command'
                                  }
                                  variant="neutral"
                                  size="sm"
                                  class="gap-1 px-2 text-xs font-medium"
                                >
                                  <span>
                                    {copiedKey() === 'pro-docker-pull' ? 'Copied' : 'Copy'}
                                  </span>
                                </CopyValueButton>
                              </div>
                            </li>
                            <li class="bg-surface-alt rounded-sm border border-blue-200 dark:border-blue-700 p-2">
                              <div class="flex items-start justify-between gap-2">
                                <code class="text-xs text-base-content font-mono flex-1 break-all">
                                  {dockerUpdate().composeUpCommand}
                                </code>
                                <CopyValueButton
                                  value={dockerUpdate().composeUpCommand}
                                  copied={copiedKey() === 'pro-docker-up'}
                                  onCopyValue={(val) =>
                                    handleCopy(val, 'pro-docker-up', 'Docker restart command')
                                  }
                                  label={
                                    copiedKey() === 'pro-docker-up'
                                      ? 'Copied Docker restart command'
                                      : 'Copy Docker restart command'
                                  }
                                  variant="neutral"
                                  size="sm"
                                  class="gap-1 px-2 text-xs font-medium"
                                >
                                  <span>{copiedKey() === 'pro-docker-up' ? 'Copied' : 'Copy'}</span>
                                </CopyValueButton>
                              </div>
                            </li>
                          </ol>
                        </>
                      )}
                    </Show>
                    <a
                      href={PRO_RELEASE_ACCESS_URL}
                      target="_blank"
                      rel="noopener noreferrer"
                      class="inline-block mt-2 underline hover:text-blue-900 dark:hover:text-blue-100 rounded-xs focus:outline-hidden focus-visible:ring-2 focus-visible:ring-blue-500/70"
                    >
                      Open Private Release Access →
                    </a>
                  </div>
                </Show>

                {!isProEdition() && !readinessBlocked() && getUpdateInstructions() && (
                  <p>
                    <span class="font-medium">Safe upgrade:</span> {getUpdateInstructions()}
                  </p>
                )}
                <Show when={updateStore.updateInfo()?.warning}>
                  <div
                    class={`mt-2 p-3 rounded-md border text-sm ${
                      updateStore.updateInfo()?.isMajorUpgrade &&
                      updateStore.updateInfo()?.isPrerelease
                        ? 'bg-orange-50 dark:bg-orange-950 border-orange-300 dark:border-orange-700 text-orange-800 dark:text-orange-200'
                        : updateStore.updateInfo()?.isMajorUpgrade
                          ? 'bg-amber-50 dark:bg-amber-950/25 border-amber-300 dark:border-amber-700 text-amber-800 dark:text-amber-200'
                          : 'bg-blue-100 dark:bg-blue-950/25 border-blue-300 dark:border-blue-700 text-blue-800 dark:text-blue-200'
                    }`}
                  >
                    <div class="flex items-start gap-2">
                      <AlertTriangleIcon class="w-4 h-4 mt-0.5 shrink-0" aria-hidden="true" />
                      <span>{updateStore.updateInfo()?.warning}</span>
                    </div>
                  </div>
                </Show>

                {/* Preflight upgrade readiness checks */}
                <Show when={readiness()}>
                  {(current) => <UpdateReadinessChecksPanel readiness={current()} class="mt-2" />}
                </Show>

                {/* Manual Update Instructions (community deployments; Pro uses the portal block above) */}
                <Show
                  when={
                    !isProEdition() &&
                    !storageWarning() &&
                    !readinessBlocked() &&
                    updatePlan()?.instructions &&
                    (updatePlan()?.instructions?.length ?? 0) > 0
                  }
                >
                  <div class="mt-3 pt-3 border-t border-blue-200 dark:border-blue-800">
                    <div class="font-medium mb-2">Update Instructions</div>
                    <div class="space-y-2">
                      <For each={updatePlan()?.instructions || []}>
                        {(instruction, index) => {
                          const command = isDocker()
                            ? isDockerPullStep(instruction, index())
                            : updateStore.versionInfo()?.deploymentType === 'aur' &&
                              instruction !== '# or';
                          if (!command) {
                            return <p class="text-sm break-words">{instruction}</p>;
                          }
                          const key = () => `instruction-${index()}`;
                          const isCopied = () => copiedKey() === key();
                          return (
                            <div class="bg-surface-alt rounded-sm border border-blue-200 dark:border-blue-700 p-2">
                              <div class="flex items-start justify-between gap-2">
                                <code class="text-xs text-base-content font-mono flex-1 break-all">
                                  {instruction}
                                </code>
                                <CopyValueButton
                                  value={instruction}
                                  copied={isCopied()}
                                  onCopyValue={(val) =>
                                    handleCopy(val, key(), `Step ${index() + 1} command`)
                                  }
                                  label={
                                    isCopied()
                                      ? `Copied step ${index() + 1} command`
                                      : `Copy step ${index() + 1} command`
                                  }
                                  variant="neutral"
                                  size="sm"
                                  class="gap-1 px-2 text-xs font-medium"
                                >
                                  <span>{isCopied() ? 'Copied' : 'Copy'}</span>
                                </CopyValueButton>
                              </div>
                            </div>
                          );
                        }}
                      </For>
                    </div>
                  </div>
                </Show>

                <Show when={copyError()}>
                  {(message) => (
                    <p role="alert" class="mt-2 text-xs font-medium text-red-800 dark:text-red-200">
                      {message()}
                    </p>
                  )}
                </Show>

                {/* Apply Update Button (expanded view for automated deployments) */}
                <Show when={updatePlan()?.canAutoUpdate}>
                  <div class="mt-3 pt-3 border-t border-blue-200 dark:border-blue-800 flex flex-wrap items-center gap-3">
                    <Show
                      when={readinessBlocked()}
                      fallback={
                        <Show
                          when={canApplyUpdate()}
                          fallback={
                            <p
                              data-testid="update-banner-apply-restricted"
                              class="text-xs text-blue-800 dark:text-blue-200"
                            >
                              {presentationPolicyIsReadOnly()
                                ? 'Applying updates is unavailable in read-only mode.'
                                : 'Applying updates from Pulse requires write access (settings:write).'}
                            </p>
                          }
                        >
                          <Button
                            type="button"
                            variant="primary"
                            size="md"
                            onClick={handleApplyUpdate}
                          >
                            Apply Update Automatically
                          </Button>
                        </Show>
                      }
                    >
                      <button
                        type="button"
                        disabled
                        class="inline-flex cursor-not-allowed items-center gap-1.5 rounded-sm bg-red-200 px-4 py-2 text-sm font-medium text-red-900 dark:bg-red-900/40 dark:text-red-200"
                      >
                        <CircleAlertIcon class="h-4 w-4 shrink-0" aria-hidden="true" />
                        Install blocked
                      </button>
                      <span class="text-xs text-red-800 dark:text-red-200">
                        Resolve blocked upgrade checks before installing.
                      </span>
                    </Show>
                  </div>
                </Show>

                <div class="flex flex-wrap gap-3 mt-2">
                  <a
                    href={releaseNotesUrl()}
                    target="_blank"
                    rel="noopener noreferrer"
                    class="text-blue-600 dark:text-blue-400 underline hover:text-blue-700 dark:hover:text-blue-300 text-xs rounded-xs focus:outline-hidden focus-visible:ring-2 focus-visible:ring-blue-500/70"
                  >
                    View release notes
                  </a>
                  <button
                    type="button"
                    onClick={() => updateStore.dismissUpdate()}
                    class="text-blue-600 dark:text-blue-400 hover:text-blue-700 dark:hover:text-blue-300 text-xs underline rounded-xs focus:outline-hidden focus-visible:ring-2 focus-visible:ring-blue-500/70"
                  >
                    Don't show again for this version
                  </button>
                </div>
              </div>
            </div>
          </Show>
        </div>
      </div>

      {/* Update Confirmation Modal */}
      <UpdateConfirmationModal
        isOpen={showConfirmModal() && canApplyUpdate()}
        onClose={() => setShowConfirmModal(false)}
        onConfirm={handleConfirmUpdate}
        currentVersion={updateStore.versionInfo()?.version || 'Unknown'}
        latestVersion={updateStore.updateInfo()?.latestVersion || ''}
        plan={
          updatePlan() || {
            canAutoUpdate: false,
            requiresRoot: false,
            rollbackSupport: false,
          }
        }
        isApplying={isApplying()}
        isPrerelease={updateStore.updateInfo()?.isPrerelease}
        isMajorUpgrade={updateStore.updateInfo()?.isMajorUpgrade}
        warning={updateStore.updateInfo()?.warning}
      />
    </Show>
  );
}
