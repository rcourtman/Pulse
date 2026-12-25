import { describe, expect, it } from 'vitest';
import {
  AI_SETTINGS_MODEL_OVERRIDES_TITLE,
  AI_SETTINGS_PANEL_DESCRIPTION,
  AI_SETTINGS_PANEL_TITLE,
  getAICredentialsClearErrorMessage,
  getAIOAuthErrorMessage,
  getAIModelsLoadErrorMessage,
  getAIProviderTestResultTextClass,
  getAISettingsLoadErrorMessage,
  getAISettingsLoadingState,
  getAISettingsReadinessPresentation,
  getAISettingsRetryLabel,
  getAISettingsSaveErrorMessage,
  getAISettingsSetupDialogPresentation,
  getAISettingsToggleErrorMessage,
} from '@/utils/aiSettingsPresentation';

describe('aiSettingsPresentation', () => {
  it('returns the canonical provider and models shell framing copy', () => {
    expect(AI_SETTINGS_PANEL_TITLE).toBe('Provider & Models');
    expect(AI_SETTINGS_PANEL_DESCRIPTION).toBe(
      'Configure providers, default models, provider health, budget, and usage for Pulse Intelligence.',
    );
    expect(AI_SETTINGS_MODEL_OVERRIDES_TITLE).toBe('Model Overrides');
    expect(getAISettingsSetupDialogPresentation()).toEqual({
      ariaLabel: 'Set up Pulse Intelligence',
      title: 'Set Up Pulse Intelligence',
      description: 'Connect a provider to power Patrol.',
      submitLabel: 'Enable Pulse Intelligence',
    });
  });

  it('returns the canonical provider-backed ready presentation', () => {
    expect(
      getAISettingsReadinessPresentation({
        configured: true,
        providerCount: 2,
        providerIssueCount: 0,
        modelCount: 5,
      }),
    ).toEqual({
      containerClassName: 'bg-green-50 dark:bg-green-900/25 text-green-800 dark:text-green-200',
      dotClassName: 'bg-emerald-400',
      summary: 'Ready • 2 providers • 5 models',
    });
  });

  it('returns the canonical not-configured presentation', () => {
    expect(
      getAISettingsReadinessPresentation({
        configured: false,
        providerCount: 0,
        providerIssueCount: 0,
        modelCount: 0,
      }),
    ).toEqual({
      containerClassName: 'bg-amber-50 dark:bg-amber-900/25 text-amber-800 dark:text-amber-200',
      dotClassName: 'bg-amber-400',
      summary: 'Configure at least one provider above to enable Patrol.',
    });
  });

  it.each([
    [{ configured: true, providerIssueCount: 1 }, 'Pulse cannot use your provider yet'],
    [{ configured: false, providerIssueCount: 0 }, 'Turn on Pulse Intelligence above'],
  ])('does not claim to be ready when it is not (%o)', (input, summary) => {
    const presentation = getAISettingsReadinessPresentation({
      ...input,
      providerCount: 1,
      modelCount: 0,
    });
    expect(presentation.summary).toContain(summary);
    expect(presentation.dotClassName).toBe('bg-amber-400');
  });

  it('returns canonical provider test result text classes', () => {
    expect(getAIProviderTestResultTextClass(true)).toBe('text-green-600');
    expect(getAIProviderTestResultTextClass(false)).toBe('text-red-600');
  });

  it('returns canonical OAuth callback error messages', () => {
    expect(getAIOAuthErrorMessage('missing_params')).toBe(
      'The authentication callback is missing required parameters.',
    );
    expect(getAIOAuthErrorMessage('invalid_state')).toBe(
      'The authentication session is no longer valid. Try again.',
    );
    expect(getAIOAuthErrorMessage('token_exchange_failed')).toBe(
      'Unable to complete authentication with Claude.',
    );
    expect(getAIOAuthErrorMessage('save_failed')).toBe('Unable to save OAuth credentials.');
    expect(getAIOAuthErrorMessage('unsupported')).toBe(
      'Anthropic subscription OAuth is not supported. Configure an Anthropic API key instead.',
    );
    expect(getAIOAuthErrorMessage('other')).toBe('Authentication error: other');
  });

  it('returns canonical ai settings loading and chat-session copy', () => {
    expect(getAISettingsLoadingState()).toEqual({
      text: 'Loading Provider & Models settings...',
    });
    expect(getAISettingsLoadErrorMessage()).toBe(
      'Unable to load Provider & Models settings. Your configuration could not be retrieved.',
    );
    expect(getAISettingsRetryLabel()).toBe('Retry');
    expect(getAIModelsLoadErrorMessage()).toBe('Unable to load models.');
    expect(getAIModelsLoadErrorMessage('Network request failed')).toBe('Network request failed');
  });

  it('returns canonical ai settings operational failure copy', () => {
    expect(getAISettingsSaveErrorMessage()).toBe('Unable to save Provider & Models settings.');
    expect(getAISettingsSaveErrorMessage(undefined, 'Unable to save Patrol settings.')).toBe(
      'Unable to save Patrol settings.',
    );
    expect(getAISettingsSaveErrorMessage('bad request')).toBe('bad request');
    expect(getAICredentialsClearErrorMessage()).toBe('Unable to clear credentials.');
    expect(getAICredentialsClearErrorMessage('permission denied')).toBe('permission denied');
    expect(getAISettingsToggleErrorMessage()).toBe('Unable to update Pulse Intelligence settings.');
    expect(getAISettingsToggleErrorMessage('rate limited')).toBe('rate limited');
  });
});
