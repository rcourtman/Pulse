interface AISettingsReadinessPresentation {
  containerClassName: string;
  dotClassName: string;
  summary: string;
}

interface AISettingsReadinessInput {
  configured: boolean;
  providerCount: number;
  providerIssueCount: number;
  modelCount: number;
}

const AI_OAUTH_ERROR_MESSAGES: Record<string, string> = {
  missing_params: 'The authentication callback is missing required parameters.',
  invalid_state: 'The authentication session is no longer valid. Try again.',
  token_exchange_failed: 'Unable to complete authentication with Claude.',
  save_failed: 'Unable to save OAuth credentials.',
  unsupported:
    'Anthropic subscription OAuth is not supported. Configure an Anthropic API key instead.',
};

export const AI_SETTINGS_PANEL_TITLE = 'Provider & Models';
export const AI_SETTINGS_PANEL_DESCRIPTION =
  'Configure providers, default models, provider health, budget, and usage for Pulse Intelligence.';
export const AI_SETTINGS_MODEL_OVERRIDES_TITLE = 'Model Overrides';
const AI_SETTINGS_LOAD_MODELS_ERROR = 'Unable to load models.';
export const AI_MODEL_PICKER_EMPTY_STATE = 'No matching models.';
const AI_SETTINGS_LOAD_FAILURE_MESSAGE =
  'Unable to load Provider & Models settings. Your configuration could not be retrieved.';
const AI_SETTINGS_LOAD_RETRY_LABEL = 'Retry';

interface AISettingsSetupDialogPresentation {
  ariaLabel: string;
  description: string;
  submitLabel: string;
  title: string;
}

export function getAIProviderTestResultTextClass(success: boolean): string {
  return success ? 'text-green-600' : 'text-red-600';
}

export function getAISettingsSetupDialogPresentation(): AISettingsSetupDialogPresentation {
  return {
    ariaLabel: 'Set up Pulse Intelligence',
    title: 'Set Up Pulse Intelligence',
    description: 'Connect a provider to power Patrol.',
    submitLabel: 'Enable Pulse Intelligence',
  };
}

export function getAISettingsReadinessPresentation(
  input: AISettingsReadinessInput,
): AISettingsReadinessPresentation {
  const { configured, providerCount, providerIssueCount, modelCount } = input;
  const noUsableProvider = providerCount > 0 && providerIssueCount >= providerCount;

  if (configured && !noUsableProvider) {
    return {
      containerClassName: 'bg-green-50 dark:bg-green-900/25 text-green-800 dark:text-green-200',
      dotClassName: 'bg-emerald-400',
      summary: `Ready • ${providerCount} provider${providerCount !== 1 ? 's' : ''} • ${modelCount} models`,
    };
  }

  return {
    containerClassName: 'bg-amber-50 dark:bg-amber-900/25 text-amber-800 dark:text-amber-200',
    dotClassName: 'bg-amber-400',
    summary:
      providerCount === 0
        ? 'Configure at least one provider above to enable Patrol.'
        : configured
          ? 'Pulse cannot use your provider yet. See the problem listed above.'
          : 'Turn on Pulse Intelligence above to use your provider.',
  };
}

export function getAIOAuthErrorMessage(errorCode: string): string {
  return AI_OAUTH_ERROR_MESSAGES[errorCode] || `Authentication error: ${errorCode}`;
}

export function getAISettingsLoadingState() {
  return {
    text: 'Loading Provider & Models settings...',
  } as const;
}

export function getAISettingsLoadErrorMessage() {
  return AI_SETTINGS_LOAD_FAILURE_MESSAGE;
}

export function getAISettingsRetryLabel() {
  return AI_SETTINGS_LOAD_RETRY_LABEL;
}

export function getAIModelsLoadErrorMessage(message?: string | null) {
  const detail = (message || '').trim();
  return detail || AI_SETTINGS_LOAD_MODELS_ERROR;
}

export function getAISettingsSaveErrorMessage(
  message?: string | null,
  fallback = 'Unable to save Provider & Models settings.',
) {
  const detail = (message || '').trim();
  return detail || fallback;
}

export function getAICredentialsClearErrorMessage(message?: string | null) {
  const detail = (message || '').trim();
  return detail || 'Unable to clear credentials.';
}

export function getAISettingsToggleErrorMessage(message?: string | null) {
  const detail = (message || '').trim();
  return detail || 'Unable to update Pulse Intelligence settings.';
}
