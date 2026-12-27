import { Accessor, Setter, createSignal } from 'solid-js';
import { SettingsAPI, type TelemetryPreviewResponse } from '@/api/settings';
import type { UpdateInfo, UpdatePlan } from '@/api/updates';
import { notificationStore } from '@/stores/notifications';
import { getUpdateCheckNotice } from '@/utils/updatesPresentation';
import { logger } from '@/utils/logger';
import { updateStore } from '@/stores/updates';
import { getUpdatePlanForOffer } from '@/stores/updatePlan';
import { isHostedModeEnabled } from '@/stores/license';
import { sessionCanReadSystemSettings } from '@/stores/sessionSettingsCapabilities';
import { copyToClipboard } from '@/utils/clipboard';
import { loadRuntimeBranding, updateDockerUpdateActionsSetting } from '@/stores/systemSettings';
import type { AutoUpdateCapability, ReportBrandSettings } from '@/types/config';
import {
  SETTINGS_NOT_LOADED_MESSAGE,
  BACKUP_INTERVAL_OPTIONS,
  getCheckForUpdatesErrorMessage,
  getBackupIntervalSelectValue,
  getBackupIntervalSummary,
  getDockerUpdateActionsUpdateErrorMessage,
  getGuestDockerInventoryUpdateErrorMessage,
  getHideLocalLoginUpdateErrorMessage,
  getSystemSettingsSaveErrorMessage,
  getTelemetryUpdateErrorMessage,
  getTemperatureMonitoringUpdateErrorMessage,
  PVE_POLLING_MAX_SECONDS,
  PVE_POLLING_MIN_SECONDS,
  PVE_POLLING_PRESETS,
} from '@/utils/systemSettingsPresentation';
import { getSettingsTabSaveBehavior } from './settingsTabSaveBehavior';
import type { SettingsTab } from './settingsTypes';

interface UseSystemSettingsStateParams {
  activeTab: Accessor<SettingsTab>;
  loadSecurityStatus: () => Promise<void>;
  setDiscoveryEnabled: Setter<boolean>;
  applySavedDiscoverySubnet: (subnet?: string | null) => void;
}

function isCompletePulseURL(value: string): boolean {
  return /^https?:\/\/[^\s/?#]+[^\s?#]*$/i.test(value);
}

export function useSystemSettingsState({
  activeTab,
  loadSecurityStatus,
  setDiscoveryEnabled,
  applySavedDiscoverySubnet,
}: UseSystemSettingsStateParams) {
  const normalizeAutoUpdateEnabled = (
    channel: 'stable' | 'rc',
    enabled: boolean,
    previewConsent: boolean,
    isProInApp = false,
    proConsent = false,
  ) => {
    if (!enabled) return false;
    if (isProInApp && !proConsent) return false;
    return channel === 'stable' ? true : previewConsent;
  };
  const [hasUnsavedChanges, setHasUnsavedChanges] = createSignal(false);
  const [pvePollingInterval, setPVEPollingInterval] = createSignal<number>(PVE_POLLING_MIN_SECONDS);
  const [pvePollingSelection, setPVEPollingSelection] = createSignal<number | 'custom'>(
    PVE_POLLING_MIN_SECONDS,
  );
  const [pvePollingCustomSeconds, setPVEPollingCustomSeconds] = createSignal(30);
  const [allowedOrigins, setAllowedOrigins] = createSignal('');
  const [allowEmbedding, setAllowEmbedding] = createSignal(false);
  const [allowedEmbedOrigins, setAllowedEmbedOrigins] = createSignal('');
  const [webhookAllowedPrivateCIDRs, setWebhookAllowedPrivateCIDRs] = createSignal('');
  const [publicURL, setPublicURL] = createSignal('');
  const [envOverrides, setEnvOverrides] = createSignal<Record<string, boolean>>({});
  const [temperatureMonitoringEnabled, setTemperatureMonitoringEnabled] = createSignal(true);
  const [savingTemperatureSetting, setSavingTemperatureSetting] = createSignal(false);
  const [hideLocalLogin, setHideLocalLogin] = createSignal(false);
  const [savingHideLocalLogin, setSavingHideLocalLogin] = createSignal(false);
  const [disableDockerUpdateActions, setDisableDockerUpdateActions] = createSignal(false);
  const [savingDockerUpdateActions, setSavingDockerUpdateActions] = createSignal(false);
  const [enableProxmoxGuestDockerInventory, setEnableProxmoxGuestDockerInventory] =
    createSignal(false);
  const [savingGuestDockerInventory, setSavingGuestDockerInventory] = createSignal(false);
  const [telemetryEnabled, setTelemetryEnabled] = createSignal(true);
  const [reportBrandDisplayName, setReportBrandDisplayName] = createSignal('');
  const [reportBrandLogoBase64, setReportBrandLogoBase64] = createSignal('');
  const [reportBrandLogoFormat, setReportBrandLogoFormat] =
    createSignal<NonNullable<ReportBrandSettings['logoFormat']>>('');
  const [savingTelemetry, setSavingTelemetry] = createSignal(false);
  const [telemetryPreview, setTelemetryPreview] = createSignal<TelemetryPreviewResponse | null>(
    null,
  );
  const [loadingTelemetryPreview, setLoadingTelemetryPreview] = createSignal(false);
  const [resettingTelemetryInstallID, setResettingTelemetryInstallID] = createSignal(false);
  const versionInfo = updateStore.versionInfo;
  const updateInfo = () =>
    !isHostedModeEnabled() && sessionCanReadSystemSettings() ? updateStore.updateInfo() : null;
  const [checkingForUpdates, setCheckingForUpdates] = createSignal(false);
  const [updateChannel, setUpdateChannel] = createSignal<'stable' | 'rc'>('stable');
  const [autoUpdateEnabled, setAutoUpdateEnabled] = createSignal(false);
  const [autoUpdatePreviewConsent, setAutoUpdatePreviewConsent] = createSignal(false);
  const [autoUpdateProConsent, setAutoUpdateProConsent] = createSignal(false);
  const [autoUpdateCapability, setAutoUpdateCapability] = createSignal<AutoUpdateCapability | null>(
    null,
  );
  const [checkedPlan, setCheckedPlan] = createSignal<{
    offer: UpdateInfo;
    plan: UpdatePlan;
  } | null>(null);
  const updatePlan = () => {
    const result = checkedPlan();
    return result && result.offer === updateInfo() ? result.plan : null;
  };
  const [isInstallingUpdate, setIsInstallingUpdate] = createSignal(false);
  const [confirmingPlan, setConfirmingPlan] = createSignal<UpdatePlan | null>(null);
  const showUpdateConfirmation = () => !!confirmingPlan() && confirmingPlan() === updatePlan();
  const setShowUpdateConfirmation = (show: boolean) =>
    setConfirmingPlan(show ? updatePlan() : null);
  const [backupPollingEnabled, setBackupPollingEnabled] = createSignal(true);
  const [backupPollingInterval, setBackupPollingInterval] = createSignal(0);
  const [backupPollingCustomMinutes, setBackupPollingCustomMinutes] = createSignal(60);
  const [backupPollingUseCustom, setBackupPollingUseCustom] = createSignal(false);

  const temperatureMonitoringLocked = () =>
    Boolean(
      envOverrides().temperatureMonitoringEnabled ||
      envOverrides()['ENABLE_TEMPERATURE_MONITORING'],
    );
  const autoUpdateEnvLocked = () =>
    Boolean(envOverrides().autoUpdateEnabled || envOverrides()['PULSE_DISABLE_AUTO_UPDATE']);
  const hideLocalLoginLocked = () =>
    Boolean(envOverrides().hideLocalLogin || envOverrides()['PULSE_AUTH_HIDE_LOCAL_LOGIN']);
  const disableDockerUpdateActionsLocked = () =>
    Boolean(
      envOverrides().disableDockerUpdateActions ||
      envOverrides()['PULSE_DISABLE_DOCKER_UPDATE_ACTIONS'],
    );
  const guestDockerInventoryLocked = () =>
    Boolean(
      envOverrides().enableProxmoxGuestDockerInventory ||
      envOverrides()['PULSE_ENABLE_PROXMOX_GUEST_DOCKER_INVENTORY'],
    );
  const telemetryEnabledLocked = () =>
    Boolean(envOverrides().telemetryEnabled || envOverrides()['PULSE_TELEMETRY']);
  const telemetryLockEnvVar = () =>
    envOverrides()['DO_NOT_TRACK'] ? 'DO_NOT_TRACK' : 'PULSE_TELEMETRY';
  const pvePollingEnvLocked = () =>
    Boolean(envOverrides().pvePollingInterval || envOverrides().PVE_POLLING_INTERVAL);
  const backupPollingEnvLocked = () =>
    Boolean(envOverrides()['ENABLE_BACKUP_POLLING'] || envOverrides()['BACKUP_POLLING_INTERVAL']);

  const backupIntervalSelectValue = () =>
    getBackupIntervalSelectValue(backupPollingUseCustom(), backupPollingInterval());

  const backupIntervalSummary = () =>
    getBackupIntervalSummary(backupPollingEnabled(), backupPollingInterval());
  const telemetryPreviewPayload = () =>
    telemetryPreview() ? JSON.stringify(telemetryPreview()!.payload, null, 2) : '';
  const telemetryPreviewEnabled = () => telemetryPreview()?.enabled ?? telemetryEnabled();

  const applyPVEPollingSeconds = (rawSeconds: number) => {
    const clamped = Math.min(
      PVE_POLLING_MAX_SECONDS,
      Math.max(PVE_POLLING_MIN_SECONDS, Math.round(rawSeconds)),
    );
    setPVEPollingInterval(clamped);
    const presetMatch = PVE_POLLING_PRESETS.find((opt) => opt.value === clamped);
    if (presetMatch) {
      setPVEPollingSelection(presetMatch.value);
    } else {
      setPVEPollingSelection('custom');
      setPVEPollingCustomSeconds(clamped);
    }
  };

  function parseRuntimeBrandLogoDataUrl(logoDataUrl: string): {
    logoBase64: string;
    logoFormat: '' | 'png' | 'jpg' | 'gif';
  } {
    const trimmed = logoDataUrl.trim();
    const match = trimmed.match(/^data:image\/(png|jpeg|jpg|gif);base64,(.+)$/i);
    if (!match) {
      return { logoBase64: '', logoFormat: '' };
    }
    const format =
      match[1].toLowerCase() === 'jpeg' ? 'jpg' : (match[1].toLowerCase() as 'png' | 'jpg' | 'gif');
    return { logoBase64: trimmed, logoFormat: format };
  }

  const loadReadOnlyRuntimeDisplay = async (isLatest: () => boolean) => {
    // Viewers and org owners cannot read the admin settings payload, but they
    // still need the effective server-wide state of read-only controls.
    try {
      const runtimeDisplay = await SettingsAPI.getRuntimeDisplay();
      if (!isLatest()) return;
      const dockerActionsDisabled = runtimeDisplay.disableDockerUpdateActions ?? false;
      setDisableDockerUpdateActions(dockerActionsDisabled);
      updateDockerUpdateActionsSetting(dockerActionsDisabled);
      setTelemetryEnabled(runtimeDisplay.telemetryEnabled ?? true);
      // Without this, the Monitoring Cadence card shows the Realtime (10s)
      // default instead of the interval the server actually polls at.
      if (
        typeof runtimeDisplay.pvePollingInterval === 'number' &&
        runtimeDisplay.pvePollingInterval > 0
      ) {
        applyPVEPollingSeconds(runtimeDisplay.pvePollingInterval);
      }
      if (!sessionCanReadSystemSettings()) setSystemSettingsLoadFailed(false);
    } catch (runtimeDisplayError) {
      logger.warn('Failed to load read-only runtime settings', runtimeDisplayError);
      if (isLatest()) setSystemSettingsLoadFailed(true);
    }

    if (typeof SettingsAPI.getRuntimeBranding !== 'function') {
      return;
    }

    try {
      const runtimeBranding = await SettingsAPI.getRuntimeBranding();
      if (!isLatest()) return;
      if (runtimeBranding?.enabled) {
        setReportBrandDisplayName(runtimeBranding.displayName ?? '');
        const parsedLogo = parseRuntimeBrandLogoDataUrl(runtimeBranding.logoDataUrl ?? '');
        setReportBrandLogoBase64(parsedLogo.logoBase64);
        setReportBrandLogoFormat(parsedLogo.logoFormat);
      } else {
        setReportBrandDisplayName('');
        setReportBrandLogoBase64('');
        setReportBrandLogoFormat('');
      }
      loadedSettings = 'branding';
    } catch (runtimeBrandingError) {
      logger.warn('Failed to load runtime branding', runtimeBrandingError);
    }
  };

  // The form holds its defaults until the saved values arrive. When they never
  // do, the page has to say that what it shows is not what is saved.
  const [systemSettingsLoadFailed, setSystemSettingsLoadFailed] = createSignal(false);

  const loadUpdatePlan = async () => {
    setCheckedPlan(null);
    const offer = updateInfo();
    if (!offer?.available || !offer.latestVersion?.trim()) return;
    try {
      const plan = await getUpdatePlanForOffer(offer);
      if (offer === updateInfo()) setCheckedPlan({ offer, plan });
    } catch (error) {
      logger.warn('Failed to fetch update plan', error);
    }
  };

  const initializeSystemSettingsState = async () => {
    const load = ++latestLoad;
    const isLatest = () => load === latestLoad;
    if (!sessionCanReadSystemSettings()) {
      await loadReadOnlyRuntimeDisplay(isLatest);
      return;
    }

    try {
      const systemSettings = await SettingsAPI.getSystemSettings();
      if (!isLatest()) return;
      applyPVEPollingSeconds(
        typeof systemSettings.pvePollingInterval === 'number'
          ? systemSettings.pvePollingInterval
          : PVE_POLLING_MIN_SECONDS,
      );

      setAllowedOrigins(systemSettings.allowedOrigins ?? '');
      setDiscoveryEnabled(systemSettings.discoveryEnabled ?? false);
      applySavedDiscoverySubnet(systemSettings.discoverySubnet);
      setAllowEmbedding(systemSettings.allowEmbedding ?? false);
      setAllowedEmbedOrigins(systemSettings.allowedEmbedOrigins || '');
      setWebhookAllowedPrivateCIDRs(systemSettings.webhookAllowedPrivateCIDRs || '');
      savedPublicURL = (systemSettings.publicURL || '').trim();
      setPublicURL(systemSettings.publicURL || '');
      setTemperatureMonitoringEnabled(
        typeof systemSettings.temperatureMonitoringEnabled === 'boolean'
          ? systemSettings.temperatureMonitoringEnabled
          : true,
      );
      setHideLocalLogin(systemSettings.hideLocalLogin ?? false);
      setDisableDockerUpdateActions(systemSettings.disableDockerUpdateActions ?? false);
      setEnableProxmoxGuestDockerInventory(
        systemSettings.enableProxmoxGuestDockerInventory ?? false,
      );
      setTelemetryEnabled(systemSettings.telemetryEnabled ?? true);
      // Branding stays editable while access is unknown, so a retry can find an
      // edit to it here.
      if (loadedSettings !== 'branding' || !hasUnsavedChanges()) {
        setReportBrandDisplayName(systemSettings.reportBranding?.displayName ?? '');
        setReportBrandLogoBase64(systemSettings.reportBranding?.logoBase64 ?? '');
        setReportBrandLogoFormat(systemSettings.reportBranding?.logoFormat ?? '');
      }

      if (typeof systemSettings.backupPollingEnabled === 'boolean') {
        setBackupPollingEnabled(systemSettings.backupPollingEnabled);
      } else {
        setBackupPollingEnabled(true);
      }

      const intervalSeconds =
        typeof systemSettings.backupPollingInterval === 'number'
          ? Math.max(0, Math.floor(systemSettings.backupPollingInterval))
          : 0;
      setBackupPollingInterval(intervalSeconds);
      if (intervalSeconds > 0) {
        setBackupPollingCustomMinutes(Math.max(1, Math.round(intervalSeconds / 60)));
      }

      const isPresetInterval = BACKUP_INTERVAL_OPTIONS.some((opt) => opt.value === intervalSeconds);
      setBackupPollingUseCustom(!isPresetInterval && intervalSeconds > 0);
      const savedUpdateChannel =
        systemSettings.updateChannel === 'rc' ? ('rc' as const) : ('stable' as const);
      const savedCapability = systemSettings.autoUpdateCapability ?? null;
      const savedIsProInApp = savedCapability?.mechanism === 'in_app';
      const savedEnvLocked = Boolean(
        systemSettings.envOverrides?.autoUpdateEnabled ||
        systemSettings.envOverrides?.['PULSE_DISABLE_AUTO_UPDATE'],
      );
      const savedProConsent =
        !savedEnvLocked &&
        savedIsProInApp &&
        Boolean(systemSettings.autoUpdateEnabled) &&
        Boolean(systemSettings.autoUpdateProConsent);
      const savedPreviewConsent =
        !savedEnvLocked &&
        savedUpdateChannel === 'rc' &&
        Boolean(systemSettings.autoUpdateEnabled) &&
        Boolean(systemSettings.autoUpdatePreviewConsent) &&
        (!savedIsProInApp || savedProConsent);
      setUpdateChannel(savedUpdateChannel);
      setAutoUpdateProConsent(savedProConsent);
      setAutoUpdatePreviewConsent(savedPreviewConsent);
      setAutoUpdateEnabled(
        savedEnvLocked
          ? false
          : normalizeAutoUpdateEnabled(
              savedUpdateChannel,
              systemSettings.autoUpdateEnabled || false,
              savedPreviewConsent,
              savedIsProInApp,
              savedProConsent,
            ),
      );
      setAutoUpdateCapability(savedCapability);

      if (systemSettings.envOverrides) {
        setEnvOverrides(systemSettings.envOverrides);
      }
      loadedSettings = 'system';
      setSystemSettingsLoadFailed(false);
    } catch (error) {
      logger.error('Failed to load settings', error);
      if (!isLatest()) return;
      setSystemSettingsLoadFailed(true);
      await loadReadOnlyRuntimeDisplay(isLatest);
    }

    if (isHostedModeEnabled() || !sessionCanReadSystemSettings()) {
      return;
    }

    try {
      await updateStore.checkForUpdates();
      if (!isLatest()) return;
      await loadUpdatePlan();

      const version = versionInfo();
      if (version?.channel && !updateChannel()) {
        setUpdateChannel(version.channel as 'stable' | 'rc');
      }
    } catch (error) {
      logger.error('Failed to load version', error);
    }
  };

  let savedPublicURL = '';
  // Saving sends every field, so until the saved values have loaded it would
  // replace them with this form's defaults.
  let loadedSettings: 'none' | 'branding' | 'system' = 'none';
  // Sessions without access to system settings can only edit branding.
  const hasLoadedSystemSettings = () =>
    loadedSettings === 'system' ||
    (loadedSettings === 'branding' && !sessionCanReadSystemSettings());
  // Only the newest load may fill the form. A slow answer to an earlier one
  // would otherwise replace what a retry has loaded since.
  let latestLoad = 0;

  const saveSettings = async () => {
    const initiatingTab = activeTab();
    const pulseURL = publicURL().trim();
    if (getSettingsTabSaveBehavior(initiatingTab) === 'system' && !hasLoadedSystemSettings()) {
      notificationStore.error(SETTINGS_NOT_LOADED_MESSAGE);
      return;
    }
    if (
      initiatingTab === 'system-network' &&
      pulseURL &&
      pulseURL !== savedPublicURL &&
      !envOverrides().publicURL &&
      !isCompletePulseURL(pulseURL)
    ) {
      // Agent install commands are built from this address and fail without it.
      notificationStore.error(
        'The Pulse URL must be a full address starting with http:// or https://, for example https://pulse.example.com',
      );
      return;
    }
    try {
      if (getSettingsTabSaveBehavior(initiatingTab) === 'system') {
        const brandingPayload = {
          displayName: reportBrandDisplayName().trim(),
          logoBase64: reportBrandLogoBase64(),
          logoFormat: reportBrandLogoFormat(),
        };
        if (!sessionCanReadSystemSettings()) {
          if (initiatingTab === 'system-general') {
            await SettingsAPI.updateRuntimeBranding(brandingPayload);
            await loadRuntimeBranding();
          }
        } else {
          await SettingsAPI.updateSystemSettings({
            pvePollingInterval: pvePollingInterval(),
            allowedOrigins: allowedOrigins(),
            updateChannel: updateChannel(),
            ...(autoUpdateEnvLocked()
              ? {}
              : (() => {
                  const isProInApp = autoUpdateCapability()?.mechanism === 'in_app';
                  const effectiveProConsent =
                    isProInApp && autoUpdateEnabled() && autoUpdateProConsent();
                  const effectivePreviewConsent =
                    updateChannel() === 'rc' &&
                    autoUpdateEnabled() &&
                    autoUpdatePreviewConsent() &&
                    (!isProInApp || effectiveProConsent);
                  return {
                    autoUpdateEnabled: normalizeAutoUpdateEnabled(
                      updateChannel(),
                      autoUpdateEnabled(),
                      effectivePreviewConsent,
                      isProInApp,
                      effectiveProConsent,
                    ),
                    autoUpdatePreviewConsent: effectivePreviewConsent,
                    autoUpdateProConsent: effectiveProConsent,
                  };
                })()),
            backupPollingEnabled: backupPollingEnabled(),
            backupPollingInterval: backupPollingInterval(),
            allowEmbedding: allowEmbedding(),
            allowedEmbedOrigins: allowedEmbedOrigins(),
            webhookAllowedPrivateCIDRs: webhookAllowedPrivateCIDRs(),
            publicURL: pulseURL,
            reportBranding: brandingPayload,
          });
          savedPublicURL = pulseURL;
          await loadRuntimeBranding();
        }
      }

      notificationStore.success('Settings saved successfully.');
      setHasUnsavedChanges(false);

      // Saving an update channel changes the comparison being requested.
      // Replace the old channel's cached verdict with a fresh check.
      if (initiatingTab === 'system-updates') await checkForUpdates();

      // The status carries the address that copied agent commands use.
      if (initiatingTab === 'system-network') await loadSecurityStatus();
    } catch (error) {
      notificationStore.error(
        getSystemSettingsSaveErrorMessage(error instanceof Error ? error.message : undefined),
      );
    }
  };

  const handleHideLocalLoginChange = async (enabled: boolean): Promise<void> => {
    if (hideLocalLoginLocked() || savingHideLocalLogin()) {
      return;
    }

    const previous = hideLocalLogin();
    setHideLocalLogin(enabled);
    setSavingHideLocalLogin(true);

    try {
      await SettingsAPI.updateSystemSettings({ hideLocalLogin: enabled });
      if (enabled) {
        notificationStore.success('Local sign-in form hidden', 2000);
      } else {
        notificationStore.info('Local sign-in form shown', 2000);
      }
      await loadSecurityStatus();
    } catch (error) {
      logger.error('Failed to update hide local login setting', error);
      notificationStore.error(
        getHideLocalLoginUpdateErrorMessage(error instanceof Error ? error.message : undefined),
      );
      setHideLocalLogin(previous);
    } finally {
      setSavingHideLocalLogin(false);
    }
  };

  const handleDisableDockerUpdateActionsChange = async (disabled: boolean): Promise<void> => {
    if (disableDockerUpdateActionsLocked() || savingDockerUpdateActions()) {
      return;
    }

    const previous = disableDockerUpdateActions();
    setDisableDockerUpdateActions(disabled);
    setSavingDockerUpdateActions(true);

    try {
      await SettingsAPI.updateSystemSettings({ disableDockerUpdateActions: disabled });
      updateDockerUpdateActionsSetting(disabled);

      if (disabled) {
        notificationStore.success('Docker update buttons hidden', 2000);
      } else {
        notificationStore.info('Docker update buttons visible', 2000);
      }
    } catch (error) {
      logger.error('Failed to update Docker update actions setting', error);
      notificationStore.error(
        getDockerUpdateActionsUpdateErrorMessage(
          error instanceof Error ? error.message : undefined,
        ),
      );
      setDisableDockerUpdateActions(previous);
    } finally {
      setSavingDockerUpdateActions(false);
    }
  };

  const handleGuestDockerInventoryChange = async (enabled: boolean): Promise<void> => {
    if (guestDockerInventoryLocked() || savingGuestDockerInventory()) {
      return;
    }

    const previous = enableProxmoxGuestDockerInventory();
    setEnableProxmoxGuestDockerInventory(enabled);
    setSavingGuestDockerInventory(true);

    try {
      await SettingsAPI.updateSystemSettings({ enableProxmoxGuestDockerInventory: enabled });

      if (enabled) {
        notificationStore.success('Docker discovery in LXC guests enabled', 2000);
      } else {
        notificationStore.info('Docker discovery in LXC guests disabled', 2000);
      }
    } catch (error) {
      logger.error('Failed to update guest Docker discovery setting', error);
      notificationStore.error(
        getGuestDockerInventoryUpdateErrorMessage(
          error instanceof Error ? error.message : undefined,
        ),
      );
      setEnableProxmoxGuestDockerInventory(previous);
    } finally {
      setSavingGuestDockerInventory(false);
    }
  };

  const handleTelemetryEnabledChange = async (enabled: boolean): Promise<void> => {
    if (telemetryEnabledLocked() || savingTelemetry()) {
      return;
    }

    const previous = telemetryEnabled();
    setTelemetryEnabled(enabled);
    setSavingTelemetry(true);

    try {
      await SettingsAPI.updateSystemSettings({ telemetryEnabled: enabled });
      notificationStore.success(
        enabled ? 'Outbound usage telemetry enabled' : 'Outbound usage telemetry disabled',
        3000,
      );
    } catch (error) {
      logger.error('Failed to update telemetry setting', error);
      notificationStore.error(
        getTelemetryUpdateErrorMessage(error instanceof Error ? error.message : undefined),
      );
      setTelemetryEnabled(previous);
    } finally {
      setSavingTelemetry(false);
    }
  };

  const handleLoadTelemetryPreview = async (): Promise<void> => {
    if (loadingTelemetryPreview()) {
      return;
    }

    setLoadingTelemetryPreview(true);
    try {
      const preview = await SettingsAPI.getTelemetryPreview();
      setTelemetryPreview(preview);
    } catch (error) {
      logger.error('Failed to load telemetry preview', error);
      notificationStore.error('Failed to load telemetry preview');
    } finally {
      setLoadingTelemetryPreview(false);
    }
  };

  const handleCopyTelemetryPreview = async (): Promise<void> => {
    const payload = telemetryPreviewPayload();
    if (!payload) {
      return;
    }

    const copied = await copyToClipboard(payload);
    if (copied) {
      notificationStore.success('Telemetry payload copied to clipboard', 2000);
      return;
    }
    notificationStore.error('Failed to copy telemetry payload');
  };

  const handleResetTelemetryInstallID = async (): Promise<void> => {
    if (resettingTelemetryInstallID()) {
      return;
    }

    if (
      !confirm(
        'Reset the rotating telemetry install ID now? This immediately replaces the local pseudonymous identifier used for outbound usage telemetry.',
      )
    ) {
      return;
    }

    setResettingTelemetryInstallID(true);
    try {
      const preview = await SettingsAPI.resetTelemetryInstallID();
      setTelemetryPreview(preview);
      notificationStore.success('Telemetry install ID reset', 3000);
    } catch (error) {
      logger.error('Failed to reset telemetry install ID', error);
      notificationStore.error('Failed to reset telemetry install ID');
    } finally {
      setResettingTelemetryInstallID(false);
    }
  };

  const handleTemperatureMonitoringChange = async (enabled: boolean): Promise<void> => {
    if (temperatureMonitoringLocked() || savingTemperatureSetting()) {
      return;
    }

    const previous = temperatureMonitoringEnabled();
    setTemperatureMonitoringEnabled(enabled);
    setSavingTemperatureSetting(true);

    try {
      await SettingsAPI.updateSystemSettings({ temperatureMonitoringEnabled: enabled });
      if (enabled) {
        notificationStore.success('Temperature monitoring enabled', 2000);
      } else {
        notificationStore.info('Temperature monitoring disabled', 2000);
      }
    } catch (error) {
      logger.error('Failed to update temperature monitoring setting', error);
      notificationStore.error(
        getTemperatureMonitoringUpdateErrorMessage(
          error instanceof Error ? error.message : undefined,
        ),
      );
      setTemperatureMonitoringEnabled(previous);
    } finally {
      setSavingTemperatureSetting(false);
    }
  };

  const checkForUpdates = async () => {
    setCheckingForUpdates(true);
    setCheckedPlan(null);
    try {
      await updateStore.checkForUpdates(true);
      if (updateStore.lastError()) return;
      const info = updateInfo();
      await loadUpdatePlan();
      if (info !== updateInfo()) return;

      if (info?.available && updateStore.isDismissed()) {
        updateStore.clearDismissed();
      }

      const notice = getUpdateCheckNotice(info);
      if (notice) notificationStore[notice.tone](notice.message);
    } catch (error) {
      notificationStore.error(getCheckForUpdatesErrorMessage());
      logger.error('Update check error', error);
    } finally {
      setCheckingForUpdates(false);
    }
  };

  const handleInstallUpdate = async () => {
    setShowUpdateConfirmation(true);
  };

  const handleConfirmUpdate = async () => {
    const plan = updatePlan();
    if (!showUpdateConfirmation() || !plan?.canAutoUpdate || plan.readiness?.status === 'blocked') {
      setShowUpdateConfirmation(false);
      return;
    }
    setIsInstallingUpdate(true);
    try {
      // The shared store action owns the POST and error toast.
      const started = await updateStore.applyUpdate();
      if (started) {
        setShowUpdateConfirmation(false);
      }
    } finally {
      setIsInstallingUpdate(false);
    }
  };

  return {
    hasUnsavedChanges,
    setHasUnsavedChanges,
    pvePollingInterval,
    setPVEPollingInterval,
    pvePollingSelection,
    setPVEPollingSelection,
    pvePollingCustomSeconds,
    setPVEPollingCustomSeconds,
    pvePollingEnvLocked,
    allowedOrigins,
    setAllowedOrigins,
    allowEmbedding,
    setAllowEmbedding,
    allowedEmbedOrigins,
    setAllowedEmbedOrigins,
    webhookAllowedPrivateCIDRs,
    setWebhookAllowedPrivateCIDRs,
    publicURL,
    setPublicURL,
    envOverrides,
    temperatureMonitoringEnabled,
    setTemperatureMonitoringEnabled,
    temperatureMonitoringLocked,
    savingTemperatureSetting,
    setSavingTemperatureSetting,
    handleTemperatureMonitoringChange,
    hideLocalLogin,
    hideLocalLoginLocked,
    savingHideLocalLogin,
    handleHideLocalLoginChange,
    disableDockerUpdateActions,
    disableDockerUpdateActionsLocked,
    savingDockerUpdateActions,
    handleDisableDockerUpdateActionsChange,
    enableProxmoxGuestDockerInventory,
    guestDockerInventoryLocked,
    savingGuestDockerInventory,
    handleGuestDockerInventoryChange,
    telemetryEnabled,
    reportBrandDisplayName,
    setReportBrandDisplayName,
    reportBrandLogoBase64,
    setReportBrandLogoBase64,
    reportBrandLogoFormat,
    setReportBrandLogoFormat,
    telemetryEnabledLocked,
    telemetryLockEnvVar,
    savingTelemetry,
    handleTelemetryEnabledChange,
    telemetryPreview,
    telemetryPreviewEnabled,
    telemetryPreviewPayload,
    loadingTelemetryPreview,
    resettingTelemetryInstallID,
    handleLoadTelemetryPreview,
    handleCopyTelemetryPreview,
    handleResetTelemetryInstallID,
    versionInfo,
    updateInfo,
    checkingForUpdates,
    updateChannel,
    setUpdateChannel,
    autoUpdateEnabled,
    setAutoUpdateEnabled,
    autoUpdatePreviewConsent,
    setAutoUpdatePreviewConsent,
    autoUpdateProConsent,
    setAutoUpdateProConsent,
    autoUpdateEnvLocked,
    autoUpdateCapability,
    updatePlan,
    isInstallingUpdate,
    showUpdateConfirmation,
    setShowUpdateConfirmation,
    backupPollingEnabled,
    setBackupPollingEnabled,
    backupPollingInterval,
    setBackupPollingInterval,
    backupPollingCustomMinutes,
    setBackupPollingCustomMinutes,
    backupPollingUseCustom,
    setBackupPollingUseCustom,
    backupPollingEnvLocked,
    backupIntervalSelectValue,
    backupIntervalSummary,
    initializeSystemSettingsState,
    hasLoadedSystemSettings,
    systemSettingsLoadFailed,
    saveSettings,
    checkForUpdates,
    handleInstallUpdate,
    handleConfirmUpdate,
  };
}
