import { createEffect, createMemo, createSignal, onCleanup } from 'solid-js';
import {
  CompanionAPI,
  type CompanionBrowserTokenResponse,
  type CompanionConfigState,
  type CompanionWebhookFormat,
} from '@/api/companion';
import { LicenseAPI, type LicenseStatus } from '@/api/license';
import { eventBus } from '@/stores/events';
import { registerSettingsPanelDraft } from './settingsUnsavedChanges';
import { hasFeature, loadRuntimeCapabilities, runtimeCapabilitiesLoaded } from '@/stores/license';
import { presentationPolicyHidesCommercialSurfaces } from '@/stores/sessionPresentationPolicy';
import { getOrgID } from '@/utils/apiClient';
import { normalizeOrgScope } from '@/utils/orgScope';
import { copyToClipboard } from '@/utils/clipboard';

export interface CloudCompanionPanelProps {
  canManage?: boolean;
}

export const COMPANION_GRACE_OPTIONS: ReadonlyArray<{ seconds: number; label: string }> = [
  { seconds: 60, label: '1 minute' },
  { seconds: 120, label: '2 minutes' },
  { seconds: 300, label: '5 minutes' },
  { seconds: 900, label: '15 minutes' },
  { seconds: 1800, label: '30 minutes' },
  { seconds: 3600, label: '1 hour' },
];

export const COMPANION_WEBHOOK_FORMATS: ReadonlyArray<{
  value: CompanionWebhookFormat;
  label: string;
}> = [
  { value: 'generic', label: 'Generic JSON webhook' },
  { value: 'discord', label: 'Discord webhook' },
  { value: 'ntfy', label: 'ntfy topic URL' },
  { value: 'slack', label: 'Slack webhook' },
];

export function useCloudCompanionPanelState(props: CloudCompanionPanelProps) {
  const canManage = createMemo(() => props.canManage !== false);
  const licenseReady = createMemo(() => runtimeCapabilitiesLoaded());
  const companionEntitled = createMemo(() => licenseReady() && hasFeature('relay'));
  const showCommercialPreview = createMemo(() => !presentationPolicyHidesCommercialSurfaces());

  const [loading, setLoading] = createSignal(true);
  const [saving, setSaving] = createSignal(false);
  const [testingAlert, setTestingAlert] = createSignal(false);
  const [mintingToken, setMintingToken] = createSignal(false);
  const [revokingToken, setRevokingToken] = createSignal(false);

  const [state, setState] = createSignal<CompanionConfigState | null>(null);
  const [errorMessage, setErrorMessage] = createSignal<string | null>(null);
  const [noticeMessage, setNoticeMessage] = createSignal<string | null>(null);

  const [watchdogEnabled, setWatchdogEnabled] = createSignal(false);
  const [graceSeconds, setGraceSeconds] = createSignal(300);
  const [webhookFormat, setWebhookFormat] = createSignal<CompanionWebhookFormat>('generic');
  const [webhookUrlDraft, setWebhookUrlDraft] = createSignal('');
  const [instanceLabel, setInstanceLabel] = createSignal('');
  const [browserRemoteEnabled, setBrowserRemoteEnabled] = createSignal(false);

  const [revealedToken, setRevealedToken] = createSignal<CompanionBrowserTokenResponse | null>(
    null,
  );
  const [copiedLink, setCopiedLink] = createSignal(false);

  const [trialStep, setTrialStep] = createSignal<'idle' | 'email' | 'code'>('idle');
  const [trialEmail, setTrialEmail] = createSignal('');
  const [trialCode, setTrialCode] = createSignal('');
  const [trialSubmitting, setTrialSubmitting] = createSignal(false);
  const [trialError, setTrialError] = createSignal<string | null>(null);
  const [trialNotice, setTrialNotice] = createSignal<string | null>(null);
  const [activeCompanionTrial, setActiveCompanionTrial] = createSignal<{
    daysRemaining: number;
  } | null>(null);

  const applyCompanionTrialStatus = (status?: LicenseStatus | null) => {
    if (status?.valid && status.plan_version === 'companion_trial') {
      setActiveCompanionTrial({
        daysRemaining: Math.max(0, Math.round(status.days_remaining ?? 0)),
      });
      return;
    }
    setActiveCompanionTrial(null);
  };

  const activeOrgID = () => normalizeOrgScope(getOrgID());

  const hasUnsavedChanges = createMemo(() => {
    const saved = state();
    if (!saved) return false;
    return (
      watchdogEnabled() !== saved.watchdog_enabled ||
      graceSeconds() !== (saved.grace_seconds || 300) ||
      webhookFormat() !== (saved.webhook_format || 'generic') ||
      webhookUrlDraft().trim() !== '' ||
      instanceLabel() !== (saved.instance_label ?? '') ||
      browserRemoteEnabled() !== saved.browser_remote_enabled
    );
  });
  registerSettingsPanelDraft(hasUnsavedChanges);

  let loadGeneration = 0;
  let trialStatusGeneration = 0;
  let trialStatusController: AbortController | undefined;
  let trialStatusOrgID: string | null = null;
  let disposed = false;

  const invalidateTrialStatus = (clearValue: boolean) => {
    trialStatusGeneration += 1;
    trialStatusController?.abort();
    trialStatusController = undefined;
    if (clearValue) {
      trialStatusOrgID = null;
      setActiveCompanionTrial(null);
    }
  };

  const loadTrialStatus = () => {
    if (disposed) return;
    const orgId = activeOrgID();
    const tenantChanged = trialStatusOrgID !== null && trialStatusOrgID !== orgId;
    trialStatusGeneration += 1;
    const gen = trialStatusGeneration;
    trialStatusController?.abort();
    if (tenantChanged) {
      setActiveCompanionTrial(null);
    }
    trialStatusOrgID = orgId;

    const controller = new AbortController();
    trialStatusController = controller;
    void LicenseAPI.getStatus({
      expectedOrgID: orgId,
      signal: controller.signal,
      retry: false,
      preferSessionAuth: true,
    })
      .then((status) => {
        if (disposed || gen !== trialStatusGeneration || activeOrgID() !== orgId) return;
        applyCompanionTrialStatus(status);
      })
      .catch(() => {
        // Non-critical display metadata; keep existing same-tenant trial badge on transient failure,
        // while org switches and entitlement resets clear it before requesting.
      })
      .finally(() => {
        if (trialStatusController === controller) {
          trialStatusController = undefined;
        }
      });
  };

  const hydrateDraft = (cfg: CompanionConfigState) => {
    setState(cfg);
    setWatchdogEnabled(cfg.watchdog_enabled);
    setGraceSeconds(cfg.grace_seconds || 300);
    setWebhookFormat(cfg.webhook_format || 'generic');
    setInstanceLabel(cfg.instance_label ?? '');
    setBrowserRemoteEnabled(cfg.browser_remote_enabled);
  };

  const refresh = async () => {
    const gen = ++loadGeneration;
    setErrorMessage(null);
    try {
      const cfg = await CompanionAPI.getConfig();
      if (disposed || gen !== loadGeneration) return;
      hydrateDraft(cfg);
    } catch (err) {
      if (disposed || gen !== loadGeneration) return;
      setErrorMessage(err instanceof Error ? err.message : 'Failed to load Cloud Companion state.');
    } finally {
      if (!disposed && gen === loadGeneration) {
        setLoading(false);
      }
    }
  };

  const unsubscribeOrgSwitched = eventBus.on('org_switched', () => {
    loadGeneration += 1;
    invalidateTrialStatus(true);
    setState(null);
    setRevealedToken(null);
  });

  createEffect(() => {
    void loadRuntimeCapabilities();
  });

  createEffect(() => {
    if (!licenseReady()) {
      invalidateTrialStatus(true);
      return;
    }
    if (!companionEntitled()) {
      loadGeneration += 1;
      invalidateTrialStatus(true);
      setLoading(false);
      setState(null);
      setRevealedToken(null);
      return;
    }
    setLoading(true);
    void refresh();
    if (showCommercialPreview()) {
      loadTrialStatus();
    } else {
      invalidateTrialStatus(true);
    }
  });

  onCleanup(() => {
    disposed = true;
    loadGeneration += 1;
    invalidateTrialStatus(false);
    unsubscribeOrgSwitched();
  });

  const handleSave = async () => {
    if (!canManage() || saving()) return;
    setSaving(true);
    setErrorMessage(null);
    setNoticeMessage(null);
    try {
      const updated = await CompanionAPI.updateConfig({
        watchdog_enabled: watchdogEnabled(),
        grace_seconds: graceSeconds(),
        webhook_url: webhookUrlDraft().trim() || undefined,
        webhook_format: webhookFormat(),
        instance_label: instanceLabel().trim(),
        browser_remote_enabled: browserRemoteEnabled(),
      });
      hydrateDraft(updated);
      setWebhookUrlDraft('');
      setNoticeMessage('Cloud Companion settings saved.');
    } catch (err) {
      setErrorMessage(err instanceof Error ? err.message : 'Failed to save settings.');
    } finally {
      setSaving(false);
    }
  };

  const handleClearWebhook = async () => {
    if (!canManage() || saving()) return;
    setSaving(true);
    setErrorMessage(null);
    setNoticeMessage(null);
    try {
      const updated = await CompanionAPI.updateConfig({
        watchdog_enabled: false,
        clear_webhook: true,
      });
      hydrateDraft(updated);
      setWebhookUrlDraft('');
      setNoticeMessage('Saved webhook removed and off-site watchdog paused.');
    } catch (err) {
      setErrorMessage(err instanceof Error ? err.message : 'Failed to remove webhook.');
    } finally {
      setSaving(false);
    }
  };

  const handleSendTestAlert = async () => {
    if (!canManage() || testingAlert()) return;
    setTestingAlert(true);
    setErrorMessage(null);
    setNoticeMessage(null);
    try {
      const result = await CompanionAPI.sendTestAlert();
      setNoticeMessage(result.message || 'Off-site test alert sent.');
      await refresh();
    } catch (err) {
      setErrorMessage(err instanceof Error ? err.message : 'Failed to send test alert.');
    } finally {
      setTestingAlert(false);
    }
  };

  const handleCreateBrowserToken = async () => {
    if (!canManage() || mintingToken()) return;
    setMintingToken(true);
    setErrorMessage(null);
    setNoticeMessage(null);
    setCopiedLink(false);
    try {
      const minted = await CompanionAPI.createBrowserToken();
      setRevealedToken(minted);
      setNoticeMessage('New browser remote access link generated. Copy it now before leaving.');
      await refresh();
    } catch (err) {
      setErrorMessage(err instanceof Error ? err.message : 'Failed to create remote access link.');
    } finally {
      setMintingToken(false);
    }
  };

  const handleRevokeBrowserToken = async () => {
    if (!canManage() || revokingToken()) return;
    setRevokingToken(true);
    setErrorMessage(null);
    setNoticeMessage(null);
    try {
      const updated = await CompanionAPI.revokeBrowserToken();
      hydrateDraft(updated);
      setRevealedToken(null);
      setNoticeMessage('Active browser remote access link revoked.');
    } catch (err) {
      setErrorMessage(err instanceof Error ? err.message : 'Failed to revoke remote access link.');
    } finally {
      setRevokingToken(false);
    }
  };

  const handleCopyRemoteLink = async () => {
    const token = revealedToken();
    const text = token?.remote_url || token?.token;
    if (!text) return;
    if (await copyToClipboard(text)) {
      setCopiedLink(true);
    } else {
      setErrorMessage('Clipboard access unavailable. Select and copy the link manually.');
    }
  };

  const handleOpenTrialForm = () => {
    setTrialError(null);
    setTrialNotice(null);
    setTrialStep('email');
  };

  const handleCancelTrialForm = () => {
    setTrialError(null);
    setTrialNotice(null);
    setTrialCode('');
    setTrialStep('idle');
  };

  const handleRequestTrialCode = async () => {
    if (!canManage() || trialSubmitting()) return;
    const email = trialEmail().trim();
    if (!email) {
      setTrialError('Enter an email address to receive your verification code.');
      return;
    }
    setTrialSubmitting(true);
    setTrialError(null);
    setTrialNotice(null);
    try {
      const resp = await LicenseAPI.requestCompanionTrial(email);
      setTrialStep('code');
      setTrialNotice(
        resp.message || 'Verification code sent. Check your inbox and enter the 6-digit code.',
      );
    } catch (err) {
      setTrialError(
        err instanceof Error ? err.message : 'Could not send a verification code right now.',
      );
    } finally {
      setTrialSubmitting(false);
    }
  };

  const handleConfirmTrialCode = async () => {
    if (!canManage() || trialSubmitting()) return;
    const email = trialEmail().trim();
    const code = trialCode().trim();
    if (!email || !code) {
      setTrialError('Enter the verification code sent to your email.');
      return;
    }
    setTrialSubmitting(true);
    setTrialError(null);
    setTrialNotice(null);
    try {
      const resp = await LicenseAPI.confirmCompanionTrial(email, code);
      setTrialStep('idle');
      setTrialCode('');
      trialStatusOrgID = activeOrgID();
      if (resp?.status) {
        applyCompanionTrialStatus(resp.status);
      } else {
        setActiveCompanionTrial({ daysRemaining: 14 });
      }
      setNoticeMessage('14-day Cloud Companion trial activated.');
      await loadRuntimeCapabilities(true);
    } catch (err) {
      setTrialError(
        err instanceof Error ? err.message : 'Could not verify the code and start the trial.',
      );
    } finally {
      setTrialSubmitting(false);
    }
  };

  return {
    canManage,
    licenseReady,
    companionEntitled,
    showCommercialPreview,
    loading,
    saving,
    testingAlert,
    mintingToken,
    revokingToken,
    state,
    errorMessage,
    noticeMessage,
    watchdogEnabled,
    setWatchdogEnabled,
    graceSeconds,
    setGraceSeconds,
    webhookFormat,
    setWebhookFormat,
    webhookUrlDraft,
    setWebhookUrlDraft,
    instanceLabel,
    setInstanceLabel,
    browserRemoteEnabled,
    setBrowserRemoteEnabled,
    revealedToken,
    copiedLink,
    trialStep,
    trialEmail,
    setTrialEmail,
    trialCode,
    setTrialCode,
    trialSubmitting,
    trialError,
    trialNotice,
    activeCompanionTrial,
    handleOpenTrialForm,
    handleCancelTrialForm,
    handleRequestTrialCode,
    handleConfirmTrialCode,
    refresh,
    handleSave,
    handleClearWebhook,
    handleSendTestAlert,
    handleCreateBrowserToken,
    handleRevokeBrowserToken,
    handleCopyRemoteLink,
  };
}
