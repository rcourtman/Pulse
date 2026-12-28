import { createEffect, createMemo, createSignal, onCleanup, onMount } from 'solid-js';
import type { Accessor } from 'solid-js';

import { AlertsAPI, type BackupAlertPreviewDraft } from '@/api/alerts';
import { useAlertsActivation } from '@/stores/alertsActivation';
import { eventBus } from '@/stores/events';
import { notificationStore } from '@/stores/notifications';
import { sessionCanWriteSettings } from '@/stores/sessionCapabilities';
import { presentationPolicyIsReadOnly } from '@/stores/sessionPresentationPolicy';
import {
  sessionCanAccessAlertDestinations,
  sessionCanReadRelaySettings,
  sessionCanWriteAlertPolicy,
  sessionSettingsCapabilities,
} from '@/stores/sessionSettingsCapabilities';
import type { AlertConfig, RawOverrideConfig } from '@/types/alerts';
import type { Alert } from '@/types/api';
import type { Resource, ResourceType } from '@/types/resource';
import {
  getAlertConfigDiscardedSuccess,
  getAlertConfigLoadError,
  getAlertConfigReloadFailure,
  getAlertConfigSaveFailure,
  getAlertConfigSaveSuccess,
} from '@/utils/alertConfigPresentation';
import { getDeadManPingUrlValidationError } from '@/utils/alertDeadManPresentation';
import {
  getAlertDestinationsAppriseApiKeyIssue,
  getAlertDestinationsAppriseConfigNotice,
  getAlertDestinationsAppriseServerUrlIssue,
} from '@/utils/alertDestinationsPresentation';
import {
  getAlertEmailFromIssue,
  getAlertEmailPasswordIssue,
  getAlertEmailPortIssue,
  getAlertEmailRecipientsIssue,
  getAlertEmailServerIssue,
} from '@/utils/alertEmailPresentation';
import { logger } from '@/utils/logger';
import { getOrgID } from '@/utils/apiClient';

import {
  ALERT_DOCKER_GAP_VALIDATION_ERROR,
  createDefaultAlertsConfigurationSnapshot,
  buildAlertsConfigurationPayload,
  getThresholdsConfigurationValidationIssue,
  readAlertsConfigurationSnapshot,
  type ThresholdsConfigurationValidationIssue,
} from './alertsConfigurationModel';
import { getQuietHoursValidationError, parseAppriseTargets } from './helpers';
import { useAlertDestinationsState } from './useAlertDestinationsState';
import { useAlertsConfigurationSnapshotState } from './useAlertsConfigurationSnapshotState';
import { useAlertOverridesState } from './useAlertOverridesState';
import type { AlertTab, Override, UIAppriseConfig, UIEmailConfig } from './types';

export type AlertsSaveValidationIssue = ThresholdsConfigurationValidationIssue;

const getIssueTab = (path: string): 'thresholds' | 'schedule' | 'destinations' => {
  if (path.startsWith('/alerts/schedule')) return 'schedule';
  if (path.startsWith('/alerts/notifications')) return 'destinations';
  return 'thresholds';
};

export function getDestinationSaveValidationIssue(args: {
  emailConfig?: UIEmailConfig | null;
  appriseConfig?: UIAppriseConfig | null;
  deadManPingUrl?: string | null;
}): AlertsSaveValidationIssue | null {
  const { emailConfig, appriseConfig, deadManPingUrl } = args;

  if (emailConfig?.enabled) {
    const serverIssue = getAlertEmailServerIssue(emailConfig.server, { required: true });
    if (serverIssue) {
      return {
        message: serverIssue.message,
        locationLabel: 'Notifications → Email',
        path: '/alerts/notifications#email-notifications',
      };
    }
    const portIssue = getAlertEmailPortIssue(emailConfig.port);
    if (portIssue) {
      return {
        message: portIssue,
        locationLabel: 'Notifications → Email',
        path: '/alerts/notifications#email-notifications',
      };
    }
    const fromIssue = getAlertEmailFromIssue(emailConfig.from, { required: true });
    if (fromIssue) {
      return {
        message: fromIssue,
        locationLabel: 'Notifications → Email',
        path: '/alerts/notifications#email-notifications',
      };
    }
    const passwordIssue = getAlertEmailPasswordIssue(emailConfig);
    if (passwordIssue) {
      return {
        message: passwordIssue,
        locationLabel: 'Notifications → Email',
        path: '/alerts/notifications#email-notifications',
      };
    }
    const recipientsIssue = getAlertEmailRecipientsIssue(emailConfig.to);
    if (recipientsIssue) {
      return {
        message: recipientsIssue.message,
        locationLabel: 'Notifications → Email',
        path: '/alerts/notifications#email-notifications',
      };
    }
  }

  if (appriseConfig?.enabled) {
    const targets = parseAppriseTargets(appriseConfig.targetsText);
    const validTargets = targets.filter((target) => !target.startsWith('-'));

    if (appriseConfig.mode === 'cli' && validTargets.length === 0) {
      const notice = getAlertDestinationsAppriseConfigNotice({
        enabled: true,
        mode: 'cli',
        targets,
        serverUrl: appriseConfig.serverUrl,
      });
      if (notice) {
        return {
          message: notice,
          locationLabel: 'Notifications → Apprise',
          path: '/alerts/notifications#apprise-notifications',
        };
      }
    }

    if (appriseConfig.mode === 'http') {
      const serverUrlIssue = getAlertDestinationsAppriseServerUrlIssue(appriseConfig.serverUrl, {
        required: true,
      });
      if (serverUrlIssue) {
        return {
          message: serverUrlIssue.message,
          locationLabel: 'Notifications → Apprise',
          path: '/alerts/notifications#apprise-notifications',
        };
      }
      const apiKeyIssue = getAlertDestinationsAppriseApiKeyIssue(appriseConfig);
      if (apiKeyIssue) {
        return {
          message: apiKeyIssue,
          locationLabel: 'Notifications → Apprise',
          path: '/alerts/notifications#apprise-notifications',
        };
      }
    }
  }

  const deadManValidationError = getDeadManPingUrlValidationError(deadManPingUrl ?? '');
  if (deadManValidationError) {
    return {
      message: deadManValidationError,
      locationLabel: 'Notifications → External watchdog',
      path: '/alerts/notifications#external-watchdog',
    };
  }

  return null;
}

export interface AlertsConfigurationSurfaceProps {
  isCurrentReader?: Accessor<boolean>;
  canManageDestinations?: Accessor<boolean>;
  activeTab: Accessor<AlertTab>;
  allResources: Accessor<Resource[]>;
  resourcesLoading?: Accessor<boolean>;
  byType: (resourceType: ResourceType) => Resource[];
  children: (resourceId: string) => Resource[];
  activeAlerts: Record<string, Alert>;
  removeAlerts: (predicate: (alert: Alert) => boolean) => void;
  setOverviewOverrides: (value: Override[]) => void;
  hasUnsavedChanges: Accessor<boolean>;
  setHasUnsavedChanges: (value: boolean) => void;
  /** Keeps the change in a threshold row that is still open, if there is one. */
  openEdit?: Accessor<(() => void) | null>;
  setOpenEdit?: (commit: (() => void) | null) => void;
}

/** The same text for the same settings, whatever order they were set in. */
const fingerprint = (value: unknown): string =>
  JSON.stringify(value, (_key, part: unknown) =>
    part && typeof part === 'object' && !Array.isArray(part)
      ? Object.fromEntries(Object.entries(part).sort(([a], [b]) => (a < b ? -1 : 1)))
      : part,
  );

const normalizePreviewStringList = (values: string[] | undefined): string[] =>
  (values ?? []).map((value) => value.trim()).filter((value) => value.length > 0);

// Keep only override fields that affect backup/snapshot evaluation so unrelated
// threshold or note edits do not re-trigger preview requests.
const projectRecoveryPreviewOverrides = (
  overrides: Record<string, RawOverrideConfig> | undefined,
): AlertConfig['overrides'] => {
  const projected: AlertConfig['overrides'] = {};
  for (const [id, override] of Object.entries(overrides ?? {})) {
    if (!override) continue;
    const next: RawOverrideConfig = {};
    if (override.disabled) next.disabled = true;
    if (override.backup) next.backup = override.backup;
    if (override.snapshot) next.snapshot = override.snapshot;
    if (Object.keys(next).length > 0) {
      projected[id] = next;
    }
  }
  return projected;
};

const hasEnabledRecoveryAlerts = (draft: BackupAlertPreviewDraft): boolean =>
  Boolean(draft.backupDefaults.enabled || draft.snapshotDefaults.enabled) ||
  Object.values(draft.overrides ?? {}).some((override) =>
    Boolean(!override?.disabled && (override?.backup?.enabled || override?.snapshot?.enabled)),
  );

export function useAlertsConfigurationState(props: AlertsConfigurationSurfaceProps) {
  const org = getOrgID() || 'default';
  const requestOptions = { expectedOrgID: org, retry: false } as const;
  let disposed = false;
  let readController: AbortController | undefined;
  const isCurrentReader = () =>
    !disposed && props.isCurrentReader?.() !== false && (getOrgID() || 'default') === org;
  const canManageDestinations = () => props.canManageDestinations?.() !== false;
  // Mirrors PUT /api/alerts/config and PUT /api/alerts/deadman/config (`requireAlertPolicyManager` + `monitoring:write`).
  const canWritePolicy = () => !presentationPolicyIsReadOnly() && sessionCanWriteAlertPolicy();
  // Mirrors PUT /api/notifications/email and PUT /api/notifications/apprise (`RequireOrgManager` + `settings:write`).
  const canWriteDestinationConfigs = () =>
    canManageDestinations() &&
    !presentationPolicyIsReadOnly() &&
    sessionCanAccessAlertDestinations() &&
    sessionCanWriteSettings();
  // Mirrors PUT /api/settings/relay (`RequireAdmin` + `settings:write`).
  const canWriteRelayConfig = () =>
    canManageDestinations() &&
    !presentationPolicyIsReadOnly() &&
    sessionCanWriteSettings() &&
    (sessionSettingsCapabilities() === null || sessionCanReadRelaySettings());
  const canSaveAnyConfiguration = () =>
    canWritePolicy() || canWriteDestinationConfigs() || canWriteRelayConfig();
  const alertsActivation = useAlertsActivation();
  const [isReloadingConfig, setIsReloadingConfig] = createSignal(false);
  const [isConfigLoaded, setIsConfigLoaded] = createSignal(false);
  const [configLoadError, setConfigLoadError] = createSignal<string | null>(null);
  const [isSavingConfig, setIsSavingConfig] = createSignal(false);
  const [showBlockedThresholdGuidance, setShowBlockedThresholdGuidance] = createSignal(false);
  const [saveError, setSaveError] = createSignal<string | null>(null);
  let draftRevision = 0;
  let configurationVersion = 0;
  const [suppressDirtyFlag, setSuppressDirtyFlag] = createSignal(false);
  const guardedSetHasUnsavedChanges = (value: boolean) => {
    if (!isCurrentReader()) return;
    if (value && (suppressDirtyFlag() || !canSaveAnyConfiguration())) return;
    if (value) ++draftRevision;
    else setSaveError(null);
    props.setHasUnsavedChanges(value);
  };
  const configurationSnapshotState = useAlertsConfigurationSnapshotState({
    setHasUnsavedChanges: guardedSetHasUnsavedChanges,
  });
  const destinationsState = useAlertDestinationsState({
    activeTab: props.activeTab,
    isCurrentReader,
    canReload: () =>
      canManageDestinations() &&
      isConfigLoaded() &&
      !props.hasUnsavedChanges() &&
      !isSavingConfig() &&
      !isReloadingConfig(),
  });
  const currentThresholdValidationIssue = createMemo<AlertsSaveValidationIssue | null>(() => {
    if (!isConfigLoaded()) return null;
    if (canWritePolicy()) {
      const snapshot = configurationSnapshotState.captureConfigurationSnapshot();
      if (
        snapshot.dockerDefaults.serviceCriticalGapPercent > 0 &&
        snapshot.dockerDefaults.serviceWarnGapPercent >
          snapshot.dockerDefaults.serviceCriticalGapPercent
      ) {
        return {
          message: ALERT_DOCKER_GAP_VALIDATION_ERROR,
          locationLabel: 'Thresholds → Docker (Swarm Services)',
          path: '/alerts/thresholds/docker#dockerServiceGap',
        };
      }
      const thresholdIssue = getThresholdsConfigurationValidationIssue(
        snapshot,
        overridesState.rawOverridesConfig(),
      );
      if (thresholdIssue) return thresholdIssue;

      const quietHoursError = getQuietHoursValidationError(snapshot.scheduleQuietHours);
      if (quietHoursError) {
        return {
          message: quietHoursError,
          locationLabel: 'Schedule → Quiet hours',
          path: '/alerts/schedule#quiet-hours',
        };
      }
    }

    if (!canManageDestinations() || (!canWriteDestinationConfigs() && !canWritePolicy())) {
      return null;
    }

    return getDestinationSaveValidationIssue({
      emailConfig: canWriteDestinationConfigs() ? destinationsState.emailConfig?.() : null,
      appriseConfig: canWriteDestinationConfigs() ? destinationsState.appriseConfig?.() : null,
      deadManPingUrl: canWritePolicy() ? destinationsState.deadManPingUrl?.() : null,
    });
  });
  createEffect(() => {
    if (!currentThresholdValidationIssue()) {
      setShowBlockedThresholdGuidance(false);
    }
  });
  const blockedThresholdValidationIssue = createMemo<AlertsSaveValidationIssue | null>(() =>
    showBlockedThresholdGuidance() ? currentThresholdValidationIssue() : null,
  );
  const clearSaveError = () => setSaveError(null);
  const overridesState = useAlertOverridesState({
    allResources: props.allResources,
    byType: props.byType,
    children: props.children,
    hasUnsavedChanges: props.hasUnsavedChanges,
    setOverviewOverrides: props.setOverviewOverrides,
  });

  const backupAlertPreviewDraft = (): BackupAlertPreviewDraft => {
    const backupDefaults = configurationSnapshotState.backupDefaults();
    return {
      backupDefaults: {
        ...backupDefaults,
        ignoreVMIDs: normalizePreviewStringList(backupDefaults.ignoreVMIDs),
      },
      snapshotDefaults: configurationSnapshotState.snapshotDefaults(),
      overrides: projectRecoveryPreviewOverrides(overridesState.rawOverridesConfig()),
      ignoredGuestPrefixes: normalizePreviewStringList(
        configurationSnapshotState.ignoredGuestPrefixes(),
      ),
      guestTagWhitelist: normalizePreviewStringList(configurationSnapshotState.guestTagWhitelist()),
      guestTagBlacklist: normalizePreviewStringList(configurationSnapshotState.guestTagBlacklist()),
    };
  };

  const loadAlertConfiguration = async (options: { notify?: boolean } = {}) => {
    if (!isCurrentReader()) return;
    readController?.abort();
    const controller = new AbortController();
    readController = controller;
    const thisVersion = ++configurationVersion;
    const ownsRead = () => isCurrentReader() && thisVersion === configurationVersion;
    // A context change invalidates unsent writes from the old editor. It cannot
    // cancel or undo a request that has already reached the server.
    setIsSavingConfig(false);
    setShowBlockedThresholdGuidance(false);
    setSaveError(null);
    setIsReloadingConfig(true);
    setIsConfigLoaded(false);
    setConfigLoadError(null);
    setSuppressDirtyFlag(true);
    props.setHasUnsavedChanges(false);
    destinationsState.resetDestinations();
    configurationSnapshotState.applyConfigurationSnapshot(
      createDefaultAlertsConfigurationSnapshot(),
    );

    try {
      const config = await AlertsAPI.getConfig({
        ...requestOptions,
        cache: 'no-store',
        signal: controller.signal,
      });
      if (!ownsRead()) return;
      configurationSnapshotState.applyConfigurationSnapshot(
        readAlertsConfigurationSnapshot(config),
      );

      overridesState.replaceRawOverridesConfig(config.overrides || {});

      if (canManageDestinations()) {
        await destinationsState.loadDestinations();
        if (!ownsRead()) return;
      }
      savedBackupDraft = fingerprint(backupAlertPreviewDraft());
      setIsConfigLoaded(true);

      if (options.notify) {
        notificationStore.success(getAlertConfigDiscardedSuccess());
      }
    } catch (error) {
      if (!ownsRead()) return;
      setConfigLoadError(getAlertConfigLoadError());
      logger.error('Failed to load alert configuration:', error);
      if (options.notify) {
        notificationStore.error(getAlertConfigReloadFailure());
      }
    } finally {
      if (ownsRead()) {
        readController = undefined;
        setIsReloadingConfig(false);
        queueMicrotask(() => {
          if (ownsRead()) setSuppressDirtyFlag(false);
        });
      }
    }
  };

  const saveAlertConfiguration = async () => {
    const managingDestinations = canManageDestinations();
    const writingPolicy = canWritePolicy();
    const writingDestinations = canWriteDestinationConfigs();
    const writingRelay = canWriteRelayConfig();
    if (
      !isCurrentReader() ||
      !isConfigLoaded() ||
      !(writingPolicy || writingDestinations || writingRelay) ||
      isSavingConfig() ||
      isReloadingConfig() ||
      (managingDestinations &&
        (destinationsState.isLoadingDestinations() ||
          Boolean(destinationsState.destConfigLoadError())))
    )
      return;
    setSaveError(null);
    const reportBlockedValidation = (issue: AlertsSaveValidationIssue) => {
      setShowBlockedThresholdGuidance(true);
      const locationSuffix =
        props.activeTab() !== getIssueTab(issue.path)
          ? ` Open ${issue.locationLabel} to fix it.`
          : '';
      notificationStore.error(`${issue.message}${locationSuffix}`);
    };
    const result = writingPolicy
      ? buildAlertsConfigurationPayload({
          snapshot: configurationSnapshotState.captureConfigurationSnapshot(),
          rawOverridesConfig: overridesState.rawOverridesConfig(),
        })
      : null;
    if (result?.dockerValidationError) {
      reportBlockedValidation(
        result.thresholdValidationIssue ?? {
          message: ALERT_DOCKER_GAP_VALIDATION_ERROR,
          locationLabel: 'Thresholds → Docker (Swarm Services)',
          path: '/alerts/thresholds/docker#dockerServiceGap',
        },
      );
      return;
    }
    if (result?.thresholdValidationError) {
      reportBlockedValidation(
        result.thresholdValidationIssue ?? {
          message: result.thresholdValidationError,
          locationLabel: 'Thresholds',
          path: '/alerts/thresholds',
        },
      );
      return;
    }
    if (result?.quietHoursValidationError) {
      reportBlockedValidation({
        message: result.quietHoursValidationError,
        locationLabel: 'Schedule → Quiet hours',
        path: '/alerts/schedule#quiet-hours',
      });
      return;
    }
    if (managingDestinations && (writingDestinations || writingPolicy)) {
      const destinationValidationIssue = getDestinationSaveValidationIssue({
        emailConfig: writingDestinations ? destinationsState.emailConfig?.() : null,
        appriseConfig: writingDestinations ? destinationsState.appriseConfig?.() : null,
        deadManPingUrl: writingPolicy ? destinationsState.deadManPingUrl?.() : null,
      });
      if (destinationValidationIssue) {
        reportBlockedValidation(destinationValidationIssue);
        return;
      }
    }

    const shouldSaveDestinationsSlice =
      managingDestinations && (writingDestinations || writingPolicy || writingRelay);
    const destinationsSnapshot = shouldSaveDestinationsSlice
      ? destinationsState.captureDestinations()
      : null;
    const savedRevision = draftRevision;
    const backupDraftBeingSaved = fingerprint(backupAlertPreviewDraft());
    const savedVersion = configurationVersion;
    const ownsSave = () => isCurrentReader() && savedVersion === configurationVersion;
    setIsSavingConfig(true);
    let configSaved = false;
    try {
      if (writingPolicy && result?.alertConfig) {
        await AlertsAPI.updateConfig(result.alertConfig, requestOptions);
        configSaved = true;
        if (!ownsSave()) return;
        savedBackupDraft = backupDraftBeingSaved;
        configurationSnapshotState.rememberSavedThresholds(result.alertConfig);
      }
      if (shouldSaveDestinationsSlice && destinationsSnapshot) {
        await destinationsState.saveDestinations(destinationsSnapshot, ownsSave, {
          saveDestinations: writingDestinations,
          saveDeadMan: writingPolicy,
          saveRelay: writingRelay,
        });
        if (!ownsSave()) return;
      }

      const hasNewerChanges = savedRevision !== draftRevision;
      setShowBlockedThresholdGuidance(false);
      setSaveError(null);
      if (!hasNewerChanges) props.setHasUnsavedChanges(false);
      notificationStore.success(getAlertConfigSaveSuccess(hasNewerChanges));
    } catch (error) {
      if (ownsSave()) {
        const detail = error instanceof Error && error.message.trim() ? error.message.trim() : '';
        setSaveError(
          configSaved
            ? detail
              ? `Thresholds and schedule were saved, but notification destinations failed to save: ${detail}`
              : 'Thresholds and schedule were saved, but notification destinations failed to save.'
            : detail || getAlertConfigSaveFailure(),
        );
        throw error;
      }
    } finally {
      if (ownsSave()) setIsSavingConfig(false);
      // Backup shields and metric bars on every page colour by the shared
      // activation config; re-read it so a saved limit shows without a
      // reload, even when a later destinations write fails.
      if (configSaved && ownsSave()) void alertsActivation.refreshConfig();
    }
  };

  // Turning backup or snapshot alerts on (globally or per guest) or editing
  // draft overrides/exclusions changes how many alerts saving would raise.
  let savedBackupDraft: string | null = null;
  const [newBackupAlerts, setNewBackupAlerts] = createSignal(0);
  createEffect(() => {
    const draft = backupAlertPreviewDraft();
    setNewBackupAlerts(0);
    if (
      !props.hasUnsavedChanges() ||
      !isConfigLoaded() ||
      !canWritePolicy() ||
      !hasEnabledRecoveryAlerts(draft) ||
      fingerprint(draft) === savedBackupDraft
    ) {
      return;
    }
    const controller = new AbortController();
    const timer = setTimeout(async () => {
      try {
        const count = await AlertsAPI.previewBackupAlerts(draft, {
          ...requestOptions,
          signal: controller.signal,
        });
        if (!controller.signal.aborted && isCurrentReader()) setNewBackupAlerts(count);
      } catch (error) {
        if (!controller.signal.aborted) logger.warn('Failed to preview backup alerts', error);
      }
    }, 300);
    onCleanup(() => {
      clearTimeout(timer);
      controller.abort();
    });
  });

  onMount(() => {
    void loadAlertConfiguration();
    // The page's keyed reader owns workspace replacement. Standalone callers
    // without that owner retain the existing explicit reload event.
    const unsubscribeOrgSwitched = props.isCurrentReader
      ? () => undefined
      : eventBus.on('org_switched', () => {
          void loadAlertConfiguration();
        });
    onCleanup(() => {
      disposed = true;
      readController?.abort();
      ++configurationVersion;
      unsubscribeOrgSwitched();
    });
  });

  return {
    canWritePolicy,
    canWriteDestinationConfigs,
    canWriteRelayConfig,
    canSaveAnyConfiguration,
    isReloadingConfig,
    isConfigLoaded,
    configLoadError,
    isSavingConfig,
    blockedThresholdValidationIssue,
    saveError,
    clearSaveError,
    newBackupAlerts,
    guardedSetHasUnsavedChanges,
    isLoadingDestinations: destinationsState.isLoadingDestinations,
    destConfigLoadError: destinationsState.destConfigLoadError,
    overrides: overridesState.overrides,
    setOverrides: overridesState.setOverrides,
    rawOverridesConfig: overridesState.rawOverridesConfig,
    setRawOverridesConfig: overridesState.setRawOverridesConfig,
    emailConfig: destinationsState.emailConfig,
    setEmailConfig: destinationsState.setEmailConfig,
    appriseConfig: destinationsState.appriseConfig,
    setAppriseConfig: destinationsState.setAppriseConfig,
    deadManPingUrl: destinationsState.deadManPingUrl,
    setDeadManPingUrl: destinationsState.setDeadManPingUrl,
    deadManSavedConfigured: destinationsState.deadManSavedConfigured,
    deadManStatusRefreshVersion: destinationsState.deadManStatusRefreshVersion,
    pushMinimumSeverity: destinationsState.pushMinimumSeverity,
    setPushMinimumSeverity: destinationsState.setPushMinimumSeverity,
    webhooks: destinationsState.webhooks,
    setWebhooks: destinationsState.setWebhooks,
    ...configurationSnapshotState,
    allGuests: overridesState.allGuests,
    agentResources: overridesState.agentResources,
    virtualizationHostResources: overridesState.virtualizationHostResources,
    containerRuntimeResources: overridesState.containerRuntimeResources,
    pbsInstances: overridesState.pbsInstances,
    pmgInstances: overridesState.pmgInstances,
    loadAlertConfiguration,
    saveAlertConfiguration,
  };
}
