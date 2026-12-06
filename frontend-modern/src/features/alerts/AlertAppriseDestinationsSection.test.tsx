import { cleanup, fireEvent, render, screen } from '@solidjs/testing-library';
import { afterEach, describe, expect, it, vi } from 'vitest';
import { AlertAppriseDestinationsSection } from './AlertAppriseDestinationsSection';
import type { UIAppriseConfig } from './types';

function makeConfig(overrides: Partial<UIAppriseConfig> = {}): UIAppriseConfig {
  return {
    enabled: true,
    mode: 'cli',
    targetsText: '',
    cliPath: 'apprise',
    timeoutSeconds: 15,
    serverUrl: '',
    configKey: 'default',
    apiKey: '',
    apiKeyHeader: 'X-API-KEY',
    skipTlsVerify: false,
    hasApiKey: false,
    ...overrides,
  };
}

function renderSection(config: UIAppriseConfig) {
  return render(() => (
    <AlertAppriseDestinationsSection
      config={config}
      updateApprise={vi.fn()}
      setHasUnsavedChanges={vi.fn()}
      onTest={vi.fn()}
      testing={false}
    />
  ));
}

describe('AlertAppriseDestinationsSection', () => {
  afterEach(() => {
    cleanup();
  });

  it('associates visible labels with CLI mode fields', () => {
    renderSection(makeConfig({ mode: 'cli' }));

    expect(screen.getByRole('button', { name: 'Apprise notifications Enabled' })).toHaveAttribute(
      'aria-pressed',
      'true',
    );
    expect(screen.getByRole('combobox', { name: 'Delivery mode' })).toBeInTheDocument();
    expect(screen.getByRole('textbox', { name: 'Delivery targets' })).toBeInTheDocument();
    expect(screen.getByRole('textbox', { name: 'CLI path' })).toBeInTheDocument();
    expect(screen.getByRole('spinbutton', { name: 'Timeout (seconds)' })).toBeInTheDocument();
    expect(
      screen.getByRole('option', { name: 'Warnings and critical alerts' }),
    ).toBeInTheDocument();
  });

  it('associates visible labels with HTTP mode fields', () => {
    renderSection(makeConfig({ mode: 'http' }));

    expect(screen.getByRole('textbox', { name: 'Server URL' })).toBeInTheDocument();
    expect(screen.getByRole('textbox', { name: 'Config key (optional)' })).toBeInTheDocument();
    expect(screen.getByLabelText('API key')).toHaveAttribute('type', 'password');
    expect(screen.getByRole('textbox', { name: 'API key header' })).toBeInTheDocument();
    expect(
      screen.getByRole('checkbox', { name: 'Allow self-signed certificates' }),
    ).toBeInTheDocument();
  });

  // The API never returns the stored key, so the field renders empty; the
  // placeholder is the only signal that a key is already saved.
  it('tells the user a saved API key is kept when the field is left blank', () => {
    renderSection(makeConfig({ mode: 'http', apiKey: '', hasApiKey: true }));

    expect(screen.getByLabelText('API key')).toHaveAttribute(
      'placeholder',
      'Saved. Leave blank to keep the current key',
    );
  });

  it('offers the optional-key placeholder when no key is saved', () => {
    renderSection(makeConfig({ mode: 'http', apiKey: '', hasApiKey: false }));

    expect(screen.getByLabelText('API key')).toHaveAttribute('placeholder', 'Optional API key');
  });

  it('warns, with the fix, while self-signed certificates are allowed', () => {
    renderSection(makeConfig({ mode: 'http', skipTlsVerify: true }));

    const warning = screen.getByRole('alert');
    expect(warning).toHaveTextContent('TLS verification disabled.');
    expect(warning).toHaveTextContent('this Apprise API endpoint');
    expect(warning).toHaveTextContent(
      'Install a trusted certificate on the Apprise server before using this in production.',
    );
  });

  it('shows no TLS warning while certificates are verified', () => {
    renderSection(makeConfig({ mode: 'http', skipTlsVerify: false }));

    expect(screen.queryByRole('alert')).not.toBeInTheDocument();
  });

  it('hides the Send test button while Apprise is disabled and collapsed, matching Email', () => {
    renderSection(makeConfig({ enabled: false }));

    expect(screen.queryByRole('button', { name: /send test/i })).not.toBeInTheDocument();

    fireEvent.click(screen.getByRole('button', { name: /show settings/i }));
    const testButton = screen.getByRole('button', { name: /send test/i });
    expect(testButton).toBeInTheDocument();
    expect(testButton).toBeDisabled();
    expect(testButton.className).toContain('focus-visible:ring-2');
  });

  it('gives the off-state Show settings button a visible keyboard focus ring', () => {
    renderSection(makeConfig({ enabled: false }));

    const showSettings = screen.getByRole('button', { name: /show settings/i });
    expect(showSettings.className).toContain('focus-visible:ring-2');
  });

  it('explains disabled test button when settings are revealed while off and sets aria-busy while testing', () => {
    render(() => (
      <AlertAppriseDestinationsSection
        config={makeConfig({ enabled: false })}
        updateApprise={vi.fn()}
        setHasUnsavedChanges={vi.fn()}
        onTest={vi.fn()}
        testing={true}
      />
    ));

    fireEvent.click(screen.getByRole('button', { name: /show settings/i }));
    expect(screen.getByText('Enable Apprise notifications to send a test.')).toBeInTheDocument();
    expect(screen.getByRole('button', { name: /testing/i })).toHaveAttribute('aria-busy', 'true');
  });

  it('shows inline requirement guidance when enabled CLI or HTTP settings are incomplete', () => {
    renderSection(makeConfig({ enabled: true, mode: 'cli', targetsText: '   ' }));
    expect(screen.getByRole('status')).toHaveTextContent(
      'Add at least one delivery target URL to send Apprise notifications.',
    );
    cleanup();

    renderSection(makeConfig({ enabled: true, mode: 'http', serverUrl: '   ' }));
    expect(screen.getByRole('status')).toHaveTextContent(
      'Enter an Apprise server URL to send HTTP notifications.',
    );
    cleanup();

    renderSection(
      makeConfig({ enabled: true, mode: 'cli', targetsText: 'mailto://user:pass@gmail.com' }),
    );
    expect(screen.queryByRole('status')).not.toBeInTheDocument();
  });
});
