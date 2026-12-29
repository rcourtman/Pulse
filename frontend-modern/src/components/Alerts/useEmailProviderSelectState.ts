import { createMemo, createSignal, onCleanup, onMount } from 'solid-js';

import { NotificationsAPI, type EmailProvider } from '@/api/notifications';
import type { UIEmailConfig } from '@/features/alerts/types';
import { resolveAlertEmailProviderChangeUsername } from '@/utils/alertEmailPresentation';
import { getOrgID } from '@/utils/apiClient';
import { logger } from '@/utils/logger';

export interface EmailProviderSelectStateProps {
  config: UIEmailConfig;
  onChange: (config: UIEmailConfig) => void;
}

export function useEmailProviderSelectState(props: EmailProviderSelectStateProps) {
  const [providers, setProviders] = createSignal<EmailProvider[]>([]);
  const [loadingProviders, setLoadingProviders] = createSignal(false);
  const [providerLoadError, setProviderLoadError] = createSignal(false);
  const [showAdvanced, setShowAdvanced] = createSignal(false);
  const [showInstructions, setShowInstructions] = createSignal(false);
  const org = getOrgID() || 'default';
  let loadInFlight = false;
  let disposed = false;
  onCleanup(() => {
    disposed = true;
  });
  const isCurrentReader = () => !disposed && (getOrgID() || 'default') === org;

  const loadEmailProviders = async () => {
    if (!isCurrentReader() || loadInFlight) return;
    loadInFlight = true;
    setLoadingProviders(true);
    setProviderLoadError(false);
    try {
      const data = await NotificationsAPI.getEmailProviders();
      if (!isCurrentReader()) return;
      setProviders(data);
    } catch (err) {
      if (!isCurrentReader()) return;
      logger.error('Failed to load email providers', err);
      setProviderLoadError(true);
    } finally {
      loadInFlight = false;
      if (isCurrentReader()) setLoadingProviders(false);
    }
  };

  onMount(() => void loadEmailProviders());

  const retryLoadEmailProviders = () => void loadEmailProviders();

  const currentProvider = createMemo(() =>
    providers().find((provider) => provider.name === props.config.provider),
  );

  const applyProviderDefaults = (provider: EmailProvider | undefined) => {
    const username = resolveAlertEmailProviderChangeUsername(
      provider?.name ?? '',
      props.config.provider,
      props.config.username,
    );
    if (!provider) {
      props.onChange({ ...props.config, provider: '', username });
      setShowInstructions(false);
      return;
    }

    props.onChange({
      ...props.config,
      provider: provider.name,
      server: provider.smtpHost,
      port: provider.smtpPort,
      tls: provider.tls,
      startTLS: provider.startTLS,
      username,
    });
    setShowInstructions(true);
  };

  const handleProviderChange = (value: string) =>
    applyProviderDefaults(value ? providers().find((p) => p.name === value) : undefined);
  const toggleShowAdvanced = () => setShowAdvanced((value) => !value);
  const toggleShowInstructions = () => setShowInstructions((value) => !value);

  return {
    providers,
    loadingProviders,
    providerLoadError,
    retryLoadEmailProviders,
    currentProvider,
    showAdvanced,
    showInstructions,
    handleProviderChange,
    applyProviderDefaults,
    toggleShowAdvanced,
    toggleShowInstructions,
  };
}
