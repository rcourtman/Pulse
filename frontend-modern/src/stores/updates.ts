import { createSignal } from 'solid-js';
import { UpdatesAPI } from '@/api/updates';
import type { DockerUpdateCommands, UpdateInfo, VersionInfo } from '@/api/updates';
import { notificationStore } from '@/stores/notifications';
import { isHostedModeEnabled } from '@/stores/license';
import { sessionCanReadSystemSettings } from '@/stores/sessionSettingsCapabilities';
import { getPulseHostname } from '@/utils/url';
import { logger } from '@/utils/logger';
import { STORAGE_KEYS } from '@/utils/localStorage';
import { apiErrorStatus } from '@/api/responseUtils';
import { getStartUpdateErrorMessage } from '@/utils/systemSettingsPresentation';

const CHECK_INTERVAL = 24 * 60 * 60 * 1000; // 24 hours
const PREPARING_CHECK_INTERVAL = 5 * 60 * 1000;
const TRANSIENT_RETRY_MAX_ATTEMPTS = 3;
const TRANSIENT_RETRY_BASE_DELAY_MS = import.meta.env.MODE === 'test' ? 0 : 400;

// Persisted before POSTing an apply so the boot after the post-update page
// reload can confirm the update landed (in-memory state does not survive it).
interface PendingApply {
  fromVersion: string;
  toVersion: string;
  startedAt: number;
  // Distinguishes the post-restart toast wording; absent on markers written
  // before rollbacks existed, which read as updates.
  action?: 'update' | 'rollback';
}

interface UpdateState {
  lastCheck: number;
  dismissedVersion?: string;
  updateInfo?: UpdateInfo;
  pendingApply?: PendingApply;
}

const isRecord = (value: unknown): value is Record<string, unknown> =>
  typeof value === 'object' && value !== null;

const isFiniteNumber = (value: unknown): value is number =>
  typeof value === 'number' && Number.isFinite(value);

const normalizeDockerUpdate = (value: unknown): DockerUpdateCommands | undefined => {
  if (!isRecord(value)) return undefined;

  const { version, image, imageDigest, loginCommand, composePullCommand, composeUpCommand } = value;
  if (
    typeof version !== 'string' ||
    !version.trim() ||
    typeof image !== 'string' ||
    !image.trim() ||
    typeof imageDigest !== 'string' ||
    !imageDigest.trim() ||
    typeof composePullCommand !== 'string' ||
    !composePullCommand.trim() ||
    typeof composeUpCommand !== 'string' ||
    !composeUpCommand.trim()
  ) {
    return undefined;
  }
  if (loginCommand !== undefined && typeof loginCommand !== 'string') {
    return undefined;
  }

  return {
    version,
    image,
    imageDigest,
    ...(loginCommand !== undefined ? { loginCommand } : {}),
    composePullCommand,
    composeUpCommand,
  };
};

const normalizeUpdateInfo = (value: unknown): UpdateInfo | undefined => {
  if (!isRecord(value)) return undefined;

  const {
    available,
    currentVersion,
    latestVersion,
    releaseNotes,
    releaseDate,
    downloadUrl,
    isPrerelease,
    isMajorUpgrade,
    warning,
    availability,
    preparingVersion,
    dockerUpdate,
  } = value;

  if (
    typeof available !== 'boolean' ||
    typeof currentVersion !== 'string' ||
    typeof latestVersion !== 'string' ||
    typeof releaseNotes !== 'string' ||
    (releaseDate !== undefined && typeof releaseDate !== 'string') ||
    typeof downloadUrl !== 'string' ||
    typeof isPrerelease !== 'boolean'
  ) {
    return undefined;
  }

  if (warning !== undefined && typeof warning !== 'string') {
    return undefined;
  }
  if (
    availability !== undefined &&
    availability !== 'available' &&
    availability !== 'up_to_date' &&
    availability !== 'preparing' &&
    availability !== 'unavailable'
  )
    return undefined;
  if (
    preparingVersion !== undefined &&
    (typeof preparingVersion !== 'string' || !preparingVersion.trim())
  )
    return undefined;

  const normalizedDockerUpdate =
    dockerUpdate !== undefined ? normalizeDockerUpdate(dockerUpdate) : undefined;

  return {
    available,
    currentVersion,
    latestVersion,
    releaseNotes,
    releaseDate,
    downloadUrl,
    isPrerelease,
    isMajorUpgrade: typeof isMajorUpgrade === 'boolean' ? isMajorUpgrade : false,
    ...(warning !== undefined ? { warning } : {}),
    ...(availability !== undefined ? { availability } : {}),
    ...(preparingVersion !== undefined ? { preparingVersion } : {}),
    ...(normalizedDockerUpdate ? { dockerUpdate: normalizedDockerUpdate } : {}),
  };
};

const normalizePendingApply = (value: unknown): PendingApply | undefined => {
  if (!isRecord(value)) return undefined;

  const { fromVersion, toVersion, startedAt, action } = value;
  if (
    typeof fromVersion !== 'string' ||
    typeof toVersion !== 'string' ||
    !isFiniteNumber(startedAt)
  ) {
    return undefined;
  }

  return {
    fromVersion,
    toVersion,
    startedAt,
    ...(action === 'update' || action === 'rollback' ? { action } : {}),
  };
};

const normalizeUpdateState = (value: unknown): UpdateState => {
  if (!isRecord(value)) {
    return { lastCheck: 0 };
  }

  const normalized: UpdateState = {
    lastCheck: isFiniteNumber(value.lastCheck) && value.lastCheck >= 0 ? value.lastCheck : 0,
  };

  if (typeof value.dismissedVersion === 'string') {
    normalized.dismissedVersion = value.dismissedVersion;
  }

  const normalizedUpdateInfo = normalizeUpdateInfo(value.updateInfo);
  if (normalizedUpdateInfo) {
    normalized.updateInfo = normalizedUpdateInfo;
  }

  const normalizedPendingApply = normalizePendingApply(value.pendingApply);
  if (normalizedPendingApply) {
    normalized.pendingApply = normalizedPendingApply;
  }

  return normalized;
};

// Load state from localStorage
const loadState = (): UpdateState => {
  try {
    const stored = localStorage.getItem(STORAGE_KEYS.UPDATES);
    if (stored) {
      return normalizeUpdateState(JSON.parse(stored));
    }
  } catch (e) {
    logger.error('Failed to load update state:', e);
  }
  return { lastCheck: 0 };
};

// Save state to localStorage
const saveState = (state: UpdateState) => {
  try {
    localStorage.setItem(STORAGE_KEYS.UPDATES, JSON.stringify(state));
  } catch (e) {
    logger.error('Failed to save update state:', e);
  }
};

// Create signals
const [updateAvailable, setUpdateAvailable] = createSignal(false);
const [updateInfo, setUpdateInfo] = createSignal<UpdateInfo | null>(null);
const [versionInfo, setVersionInfo] = createSignal<VersionInfo | null>(null);
const [isChecking, setIsChecking] = createSignal(false);
const [isDismissed, setIsDismissed] = createSignal(false);
const [lastError, setLastError] = createSignal<string | null>(null);
// Epoch ms of the check that produced the currently displayed verdict. The
// verdict can be served from the 24h localStorage cache, so the panel pairs
// its no-update status with this timestamp to avoid reading as a live
// comparison (#1601).
const [lastCheckedAt, setLastCheckedAt] = createSignal<number | null>(null);

const sleep = (ms: number): Promise<void> =>
  new Promise((resolve) => {
    setTimeout(resolve, ms);
  });

const isTransientUpdateCheckError = (error: unknown): boolean => {
  if (error instanceof Error && error.name === 'PulseUnreachableError') return true;
  const message = (error instanceof Error ? error.message : String(error)).toLowerCase();
  if (!message) {
    return false;
  }

  if (
    message.includes('failed to fetch') ||
    message.includes('networkerror') ||
    message.includes('timeout')
  ) {
    return true;
  }

  return /\bstatus (408|429|5\d\d)\b/.test(message);
};

const withTransientRetry = async <T>(label: string, operation: () => Promise<T>): Promise<T> => {
  let attempt = 1;
  for (;;) {
    try {
      return await operation();
    } catch (error) {
      const shouldRetry =
        isTransientUpdateCheckError(error) && attempt < TRANSIENT_RETRY_MAX_ATTEMPTS;
      if (!shouldRetry) {
        throw error;
      }
      const delay = TRANSIENT_RETRY_BASE_DELAY_MS * 2 ** (attempt - 1);
      logger.warn(`Transient update ${label} failure, retrying`, {
        attempt,
        maxAttempts: TRANSIENT_RETRY_MAX_ATTEMPTS,
        delayMs: delay,
      });
      await sleep(delay);
      attempt += 1;
    }
  }
};

const markApplyStarted = (
  fromVersion: string,
  toVersion: string,
  action: 'update' | 'rollback' = 'update',
) => {
  const state = loadState();
  saveState({ ...state, pendingApply: { fromVersion, toVersion, startedAt: Date.now(), action } });
};

const clearPendingApply = () => {
  const state = loadState();
  if (!state.pendingApply) return;
  delete state.pendingApply;
  saveState(state);
};

const formatVersionLabel = (version: string) => (version.startsWith('v') ? version : `v${version}`);

// One-time post-update confirmation: consume the pending-apply marker on the
// first version fetch after an apply. When the running version moved off the
// recorded pre-update version, the update landed; toast it once. When it did
// not (apply failed or rolled back), clear the marker silently. Mutates the
// caller's state object so later saveState(state) calls in the same check
// cannot resurrect the consumed marker.
const confirmPendingApply = (currentVersion: string, state: UpdateState) => {
  const pending = state.pendingApply;
  if (!pending) return;

  delete state.pendingApply;
  saveState(state);

  if (currentVersion && currentVersion !== pending.fromVersion) {
    const verb = pending.action === 'rollback' ? 'Rolled back to' : 'Updated to';
    notificationStore.success(`${verb} ${formatVersionLabel(currentVersion)}`);
  }
};

// The server explains a refused (409) or stopped (500) update in plain text.
// Anything else, such as a proxy's error page or a dropped connection, is not
// Pulse's own explanation, so the general message stands.
const startUpdateFailureReason = (error: unknown): string | undefined => {
  const status = apiErrorStatus(error);
  if (status !== 409 && status !== 500) return undefined;
  const reason = error instanceof Error ? error.message.trim() : '';
  return reason && reason !== 'Failed to start update' ? reason : undefined;
};

// Shared confirm/apply action for both update surfaces (banner and Settings).
// Persists the pre-update version so the post-restart boot can confirm the
// update, and owns the single error-handling path. Returns true when the
// backend accepted the apply request.
const applyUpdate = async (): Promise<boolean> => {
  const info = updateInfo();
  if (!info?.downloadUrl) {
    logger.error(
      'Failed to start update',
      new Error('The update check did not return an installable download URL'),
    );
    notificationStore.error(getStartUpdateErrorMessage());
    return false;
  }

  markApplyStarted(versionInfo()?.version || info.currentVersion, info.latestVersion);
  try {
    await UpdatesAPI.applyUpdate(info.downloadUrl);
    return true;
  } catch (error) {
    clearPendingApply();
    logger.error('Failed to start update', error);
    const reason = startUpdateFailureReason(error);
    notificationStore.error(
      reason ? `Unable to start the update. ${reason}` : getStartUpdateErrorMessage(),
    );
    return false;
  }
};

// Sanctioned rollback of a recorded update: restores the retained backup on
// the selected history entry. Reuses the pending-apply marker so the boot
// after the post-rollback restart confirms the version moved, with rollback
// wording on the toast. Returns true when the backend accepted the request.
const rollbackUpdate = async (params: {
  eventId: string;
  fromVersion: string;
  toVersion: string;
}): Promise<boolean> => {
  markApplyStarted(params.fromVersion, params.toVersion, 'rollback');
  try {
    await UpdatesAPI.rollbackUpdate(params.eventId);
    return true;
  } catch (error) {
    clearPendingApply();
    logger.error('Failed to start rollback', error);
    notificationStore.error(
      error instanceof Error && error.message
        ? error.message
        : 'Unable to start the rollback. Please try again.',
    );
    return false;
  }
};

// Check for updates
let checkInFlight: Promise<void> | undefined;

const checkForUpdates = async (force = false): Promise<void> => {
  // A manual check arriving during a background check must still request fresh data.
  while (checkInFlight) {
    await checkInFlight;
    if (!force) return;
  }
  const pending = performUpdateCheck(force);
  checkInFlight = pending;
  try {
    await pending;
  } finally {
    if (checkInFlight === pending) checkInFlight = undefined;
  }
};

const canReadServerUpdates = () => !isHostedModeEnabled() && sessionCanReadSystemSettings();

const performUpdateCheck = async (force: boolean): Promise<void> => {
  const state = loadState();
  const now = Date.now();

  // Skip if checked recently (unless forced). Never serve another user's cached
  // admin update check to a hosted workspace or a session without update-read
  // authority, because UpdateBanner would immediately hit 403 on /api/updates/plan.
  const checkInterval = state.updateInfo?.preparingVersion
    ? PREPARING_CHECK_INTERVAL
    : CHECK_INTERVAL;
  // Old negative cache entries predate publication/delivery comparison and
  // cannot establish that this installation is current.
  const hasVerifiedResult =
    state.updateInfo?.available ||
    state.updateInfo?.availability === 'up_to_date' ||
    state.updateInfo?.availability === 'preparing';
  if (
    !force &&
    canReadServerUpdates() &&
    hasVerifiedResult &&
    state.lastCheck &&
    now - state.lastCheck < checkInterval
  ) {
    // Use cached data if available
    if (state.updateInfo) {
      // First check if version matches (in case user updated)
      try {
        const currentVersion = await withTransientRetry('version check', () =>
          UpdatesAPI.getVersion(),
        );
        confirmPendingApply(currentVersion.version, state);
        if (
          state.updateInfo.currentVersion !== currentVersion.version ||
          currentVersion.isDevelopment ||
          currentVersion.isSourceBuild
        ) {
          // Build identity also controls eligibility, even when a source
          // marker keeps the same version as a previously installed release.
          state.updateInfo = undefined;
          state.dismissedVersion = undefined;
          state.lastCheck = 0;
          saveState(state);
          // Continue to check for updates
        } else {
          // Version matches, use cached data
          setVersionInfo(currentVersion);
          setUpdateInfo(state.updateInfo);
          setUpdateAvailable(state.updateInfo.available);
          setLastCheckedAt(state.lastCheck || null);
          setLastError(null);

          // Check if this version was dismissed
          setIsDismissed(state.dismissedVersion === state.updateInfo.latestVersion);
          return;
        }
      } catch (e) {
        // If we can't get version, continue with normal check
        logger.error('Failed to verify version for cache:', e);
      }
    } else {
      // Cached payload is missing/corrupted; perform a fresh fetch.
    }
  }

  setIsChecking(true);
  setLastError(null);

  try {
    // First get version info to check deployment type
    const version = await withTransientRetry('version check', () => UpdatesAPI.getVersion());
    setVersionInfo(version);
    confirmPendingApply(version.version, state);

    // Clear cache if version has changed (user updated)
    if (state.updateInfo && state.updateInfo.currentVersion !== version.version) {
      // Version changed, clear the cache
      state.updateInfo = undefined;
      state.dismissedVersion = undefined;
      saveState(state);
    }

    // For development or source builds, skip update checks entirely
    if (version.isDevelopment || version.isSourceBuild) {
      setUpdateAvailable(false);
      setUpdateInfo(null);
      setIsDismissed(false);
      return;
    }
    // For Docker, we still check for available updates so users know a new version exists.
    // The update mechanism is different (docker pull), but the user should see the notification.

    // Skip dev builds unless forcing (contains -dirty or commit hash after version)
    const isDirtyBuild =
      version.version.includes('-dirty') || /v\d+\.\d+\.\d+.*-g[0-9a-f]+/.test(version.version);
    if (isDirtyBuild && !force) {
      setUpdateAvailable(false);
      setUpdateInfo(null);
      setIsDismissed(false);
      return;
    }

    // Hosted workspaces are upgraded centrally by Pulse Cloud, and non-admin
    // sessions (including org owners) are refused by /api/updates/check.
    if (!force && !canReadServerUpdates()) {
      setUpdateAvailable(false);
      setUpdateInfo(null);
      setIsDismissed(false);
      return;
    }

    // Get the saved update channel from system settings
    const info = await withTransientRetry('check request', () =>
      UpdatesAPI.checkForUpdates(undefined, force),
    );

    setUpdateInfo(info);
    setUpdateAvailable(info.available);

    // Check if this version was dismissed
    if (state.dismissedVersion === info.latestVersion) {
      setIsDismissed(true);
    } else {
      setIsDismissed(false);
    }

    // Save to cache
    const completedAt = Date.now();
    setLastCheckedAt(completedAt);
    saveState({
      ...state,
      lastCheck: completedAt,
      updateInfo: info,
    });
  } catch (error) {
    logger.error('Failed to check for updates:', error);
    setLastError(error instanceof Error ? error.message : 'Failed to check for updates');
    const fallbackInfo = canReadServerUpdates() ? (state.updateInfo ?? updateInfo()) : null;
    if (fallbackInfo) {
      logger.warn('Using cached update info after update check failure');
      setUpdateInfo(fallbackInfo);
      setUpdateAvailable(fallbackInfo.available);
      setLastCheckedAt(state.lastCheck || null);
      setIsDismissed(state.dismissedVersion === fallbackInfo.latestVersion);
    } else {
      setUpdateAvailable(false);
      setUpdateInfo(null);
      setIsDismissed(false);
    }
  } finally {
    setIsChecking(false);
  }
};

// Dismiss current update
const dismissUpdate = () => {
  const info = updateInfo();
  if (!info) return;

  const state = loadState();
  saveState({
    ...state,
    dismissedVersion: info.latestVersion,
  });

  setIsDismissed(true);
};

// Clear dismissed version (useful when user wants to see the update again)
const clearDismissed = () => {
  const state = loadState();
  delete state.dismissedVersion;
  saveState(state);
  setIsDismissed(false);
};

// Check if update is visible (available, not dismissed, and authorized to read updates)
const isUpdateVisible = () => updateAvailable() && !isDismissed() && canReadServerUpdates();

// Export store
// First-run setup and a signed-out reader have no session, so they cannot check
// for updates, but still need to know which build this is. False when Pulse
// could not say.
const loadVersionInfo = async (): Promise<boolean> => {
  if (versionInfo()) return true;
  try {
    const version = await withTransientRetry('version check', () => UpdatesAPI.getVersion());
    if (!versionInfo()) setVersionInfo(version);
    return true;
  } catch (error) {
    logger.debug('Version not available yet', error);
    return false;
  }
};

export const updateStore = {
  // State
  updateAvailable,
  updateInfo,
  versionInfo,
  loadVersionInfo,
  isChecking,
  isDismissed,
  lastError,
  lastCheckedAt,
  isUpdateVisible,

  // Actions
  checkForUpdates,
  applyUpdate,
  rollbackUpdate,
  dismissUpdate,
  clearDismissed,

  // Manual testing helpers
  simulateUpdate: (
    version: string = 'v6.0.0',
    releaseNotes: string = '## Highlights\n- Preview the release highlights shown to users',
  ) => {
    setUpdateInfo({
      available: true,
      currentVersion: versionInfo()?.version || 'v6.0.0',
      latestVersion: version,
      releaseNotes,
      releaseDate: new Date().toISOString(),
      downloadUrl: '#',
      isPrerelease: false,
      isMajorUpgrade: false,
    });
    setUpdateAvailable(true);
    setIsDismissed(false);
  },
};

// Expose for testing in development
declare global {
  interface Window {
    updateStore?: typeof updateStore;
  }
}

const pulseHostname = getPulseHostname();

if (import.meta.env.DEV || pulseHostname === 'localhost' || pulseHostname.startsWith('192.168')) {
  window.updateStore = updateStore;
}
