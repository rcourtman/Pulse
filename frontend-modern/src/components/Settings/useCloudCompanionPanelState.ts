import { createEffect, createMemo, createSignal, onCleanup } from 'solid-js';
import {
  CompanionAPI,
  type CompanionBrowserTokenResponse,
  type CompanionConfigState,
  type CompanionWebhookFormat,
} from '@/api/companion';
import { hasFeature, loadRuntimeCapabilities, runtimeCapabilitiesLoaded } from '@/stores/license';
import { presentationPolicyHidesCommercialSurfaces } from '@/stores/sessionPresentationPolicy';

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

  let loadGeneration = 0;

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
      if (gen !== loadGeneration) return;
      hydrateDraft(cfg);
    } catch (err) {
      if (gen !== loadGeneration) return;
      setErrorMessage(err instanceof Error ? err.message : 'Failed to load Cloud Companion state.');
    } finally {
      if (gen === loadGeneration) {
        setLoading(false);
      }
    }
  };

  createEffect(() => {
    void loadRuntimeCapabilities();
  });

  createEffect(() => {
    if (!licenseReady()) return;
    if (!companionEntitled()) {
      setLoading(false);
      setState(null);
      setRevealedToken(null);
      return;
    }
    setLoading(true);
    void refresh();
  });

  onCleanup(() => {
    loadGeneration++;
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
    try {
      await navigator.clipboard.writeText(text);
      setCopiedLink(true);
    } catch {
      setErrorMessage('Clipboard access unavailable. Select and copy the link manually.');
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
    refresh,
    handleSave,
    handleClearWebhook,
    handleSendTestAlert,
    handleCreateBrowserToken,
    handleRevokeBrowserToken,
    handleCopyRemoteLink,
  };
}
