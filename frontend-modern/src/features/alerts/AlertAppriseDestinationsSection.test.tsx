import { createSignal } from 'solid-js';
import { syncSessionSettingsCapabilities } from '@/stores/sessionSettingsCapabilities';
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

  it('associates visible labels with CLI mode fields and omits the unsupported CLI path input', () => {
    renderSection(makeConfig({ mode: 'cli' }));

    expect(screen.getByRole('button', { name: 'Apprise notifications Enabled' })).toHaveAttribute(
      'aria-pressed',
      'true',
    );
    expect(screen.getByRole('combobox', { name: 'Delivery mode' })).toBeInTheDocument();
    expect(screen.getByRole('textbox', { name: 'Delivery targets' })).toBeInTheDocument();
    expect(screen.queryByRole('textbox', { name: 'CLI path' })).not.toBeInTheDocument();
    expect(screen.getByText(/Pulse runs apprise from the server’s PATH/i)).toBeInTheDocument();
    expect(screen.getByRole('spinbutton', { name: 'Timeout (seconds)' })).toBeInTheDocument();
    expect(
      screen.getByRole('option', { name: 'Warnings and critical alerts' }),
    ).toBeInTheDocument();
  });

  it('offers only an Apprise server to an organization admin', () => {
    syncSessionSettingsCapabilities({
      requiresAuth: true,
      settingsCapabilities: { infrastructureRead: true, patrolRun: false } as never,
    });
    try {
      renderSection(makeConfig({ mode: 'http', serverUrl: 'https://apprise.example' }));
      expect(screen.queryByRole('option', { name: 'Local Apprise CLI' })).not.toBeInTheDocument();
      expect(screen.getByRole('option', { name: 'Remote Apprise API' })).toBeInTheDocument();
      cleanup();
      // A command-line setup the server's administrator saved stays readable.
      renderSection(makeConfig({ mode: 'cli' }));
      expect(screen.getByRole('option', { name: 'Local Apprise CLI' })).toBeInTheDocument();
    } finally {
      syncSessionSettingsCapabilities({ requiresAuth: false });
    }
  });

  it('associates visible labels with HTTP mode fields and touch-sizes the TLS checkbox', () => {
    renderSection(makeConfig({ mode: 'http', serverUrl: 'https://apprise.internal' }));

    expect(screen.getByRole('textbox', { name: 'Server URL' })).toHaveAccessibleDescription(
      'Use the base address without /notify.',
    );
    expect(screen.getByRole('textbox', { name: 'Delivery targets' })).toHaveAccessibleDescription(
      'Leave blank to use the server’s targets.',
    );
    expect(screen.getByRole('textbox', { name: 'Config key (optional)' })).toBeInTheDocument();
    expect(screen.getByLabelText('API key')).toHaveAttribute('type', 'password');
    expect(screen.getByRole('textbox', { name: 'API key header' })).toBeInTheDocument();
    const tlsCheckbox = screen.getByRole('checkbox', { name: 'Allow self-signed certificates' });
    expect(tlsCheckbox).toBeInTheDocument();
    expect(tlsCheckbox.className).toContain('focus-visible:ring-2');
    expect(tlsCheckbox.closest('label')?.className).toContain('min-h-11');
  });

  it('describes a reusable saved API key once', () => {
    renderSection(
      makeConfig({
        mode: 'http',
        serverUrl: 'https://apprise.example.com',
        savedServerUrl: 'https://apprise.example.com',
        hasApiKey: true,
      }),
    );

    const input = screen.getByLabelText('API key');
    expect(input).not.toHaveAttribute('placeholder');
    expect(input).toHaveAccessibleDescription('Leave blank to keep the saved API key.');
  });

  it('offers the optional-key placeholder when no key is saved', () => {
    renderSection(makeConfig({ mode: 'http', apiKey: '', hasApiKey: false }));

    expect(screen.getByLabelText('API key')).toHaveAttribute('placeholder', 'Optional API key');
  });

  it.each([
    ['X-API-KEY', ''],
    ['x-api-key', ''],
    ['', 'Defaults to X-API-KEY.'],
    ['Custom-Key', 'Defaults to X-API-KEY.'],
    ['X-API-KEY: invalid', 'Enter only the header name, without a colon or value.'],
  ])('describes the API key header %s once', (apiKeyHeader, expected) => {
    renderSection(
      makeConfig({ mode: 'http', serverUrl: 'https://apprise.internal', apiKeyHeader }),
    );
    const header = screen.getByRole('textbox', { name: 'API key header' });
    expect(header).toHaveValue(apiKeyHeader);
    expect(header).toHaveAccessibleDescription(expected);
    expect(header).not.toHaveAttribute('placeholder');
  });

  it('warns, with the fix, while self-signed certificates are allowed', () => {
    renderSection(
      makeConfig({
        mode: 'http',
        serverUrl: 'https://apprise.internal:8000',
        skipTlsVerify: true,
      }),
    );

    const warning = screen.getByRole('alert');
    const checkbox = screen.getByRole('checkbox', { name: 'Allow self-signed certificates' });
    expect(checkbox).toHaveAccessibleDescription(/TLS verification disabled/);
    const position = checkbox.compareDocumentPosition(warning);
    expect(position & Node.DOCUMENT_POSITION_FOLLOWING).toBeTruthy();
    expect(warning).toHaveTextContent('TLS verification disabled.');
    expect(screen.queryByText(/This turns off certificate verification/)).toBeNull();
    expect(warning).toHaveTextContent('this Apprise API endpoint');
    expect(warning).toHaveTextContent(
      'Install a trusted certificate on the Apprise server before using this in production.',
    );
  });

  it('shows no TLS warning while certificates are verified', () => {
    renderSection(
      makeConfig({
        mode: 'http',
        serverUrl: 'https://apprise.internal:8000',
        skipTlsVerify: false,
      }),
    );

    expect(screen.queryByRole('alert')).not.toBeInTheDocument();
    expect(
      screen.getByRole('checkbox', { name: 'Allow self-signed certificates' }),
    ).toHaveAccessibleDescription(/This turns off certificate verification/);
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

  it('shows inline requirement guidance when enabled CLI or HTTP settings are incomplete or invalid', () => {
    renderSection(makeConfig({ enabled: true, mode: 'cli', targetsText: '   ' }));
    expect(screen.getByRole('status')).toHaveTextContent(
      'Add at least one delivery target URL to send Apprise notifications.',
    );
    expect(screen.getByRole('textbox', { name: 'Delivery targets' })).toHaveAttribute(
      'aria-invalid',
      'true',
    );
    cleanup();

    renderSection(makeConfig({ enabled: true, mode: 'cli', targetsText: '--attach=/etc/passwd' }));
    expect(screen.getByRole('status')).toHaveTextContent(
      'Targets starting with "-" are discarded by Pulse for CLI security. Add a valid Apprise URL, or saving will disable Apprise.',
    );
    expect(screen.getByRole('textbox', { name: 'Delivery targets' })).toHaveAttribute(
      'aria-invalid',
      'true',
    );
    cleanup();

    renderSection(
      makeConfig({
        enabled: true,
        mode: 'cli',
        targetsText: 'mailto://user:pass@gmail.com\n--verbose',
      }),
    );
    expect(screen.getByRole('status')).toHaveTextContent(
      'Targets starting with "-" are discarded by Pulse for CLI security and will not receive alerts.',
    );
    expect(screen.getByRole('textbox', { name: 'Delivery targets' })).not.toHaveAttribute(
      'aria-invalid',
    );
    cleanup();

    renderSection(makeConfig({ enabled: true, mode: 'http', serverUrl: '   ' }));
    expect(screen.getByRole('alert')).toHaveTextContent(
      'Enter an Apprise server URL to send HTTP notifications.',
    );
    const emptyServerInput = screen.getByRole('textbox', { name: 'Server URL' });
    expect(emptyServerInput).toHaveAttribute('aria-invalid', 'true');
    expect(emptyServerInput).toHaveAccessibleDescription(
      /Enter an Apprise server URL to send HTTP notifications\./,
    );
    expect(screen.getByRole('button', { name: /send test/i })).toBeDisabled();
    cleanup();

    const updateApprise = vi.fn();
    const setHasUnsavedChanges = vi.fn();
    render(() => (
      <AlertAppriseDestinationsSection
        config={makeConfig({ enabled: true, mode: 'http', serverUrl: 'apprise.internal:8000' })}
        updateApprise={updateApprise}
        setHasUnsavedChanges={setHasUnsavedChanges}
        onTest={vi.fn()}
        testing={false}
      />
    ));
    expect(screen.getByRole('alert')).toHaveTextContent(
      'Apprise server URL must start with http:// or https://.',
    );
    expect(screen.getByRole('textbox', { name: 'Server URL' })).toHaveAttribute(
      'aria-invalid',
      'true',
    );
    fireEvent.click(screen.getByRole('button', { name: 'Add https://' }));
    expect(updateApprise).toHaveBeenCalledWith({ serverUrl: 'https://apprise.internal:8000' });
    expect(setHasUnsavedChanges).toHaveBeenCalledWith(true);
    cleanup();

    renderSection(
      makeConfig({ enabled: true, mode: 'cli', targetsText: 'mailto://user:pass@gmail.com' }),
    );
    expect(screen.queryByRole('status')).not.toBeInTheDocument();
    expect(screen.queryByRole('alert')).not.toBeInTheDocument();
  });

  it('offers one-click base URL cleanup for /notify paths and warns on HTTPS IP addresses', () => {
    const updateApprise = vi.fn();
    const setHasUnsavedChanges = vi.fn();
    render(() => (
      <AlertAppriseDestinationsSection
        config={makeConfig({
          enabled: true,
          mode: 'http',
          serverUrl: 'https://apprise.internal:8000/notify',
        })}
        updateApprise={updateApprise}
        setHasUnsavedChanges={setHasUnsavedChanges}
        onTest={vi.fn()}
        testing={false}
      />
    ));

    expect(screen.getByRole('status')).toHaveTextContent(
      'Use the base Apprise server URL without /notify.',
    );
    fireEvent.click(screen.getByRole('button', { name: 'Use base URL' }));
    expect(updateApprise).toHaveBeenCalledWith({ serverUrl: 'https://apprise.internal:8000' });
    expect(setHasUnsavedChanges).toHaveBeenCalledWith(true);
    cleanup();

    // /notify/<key> offers Move key to Config key when Config key is blank,
    // and falls back to Use base URL without overwriting an existing custom key.
    updateApprise.mockClear();
    render(() => (
      <AlertAppriseDestinationsSection
        config={makeConfig({
          enabled: true,
          mode: 'http',
          serverUrl: 'https://apprise.internal:8000/notify/ops',
          configKey: '',
        })}
        updateApprise={updateApprise}
        setHasUnsavedChanges={setHasUnsavedChanges}
        onTest={vi.fn()}
        testing={false}
      />
    ));
    fireEvent.click(screen.getByRole('button', { name: 'Move key to Config key' }));
    expect(updateApprise).toHaveBeenCalledWith({
      serverUrl: 'https://apprise.internal:8000',
      configKey: 'ops',
    });
    cleanup();

    updateApprise.mockClear();
    render(() => (
      <AlertAppriseDestinationsSection
        config={makeConfig({
          enabled: true,
          mode: 'http',
          serverUrl: 'https://apprise.internal:8000/notify/ops',
          configKey: 'existing-key',
        })}
        updateApprise={updateApprise}
        setHasUnsavedChanges={setHasUnsavedChanges}
        onTest={vi.fn()}
        testing={false}
      />
    ));
    fireEvent.click(screen.getByRole('button', { name: 'Use base URL' }));
    expect(updateApprise).toHaveBeenCalledWith({
      serverUrl: 'https://apprise.internal:8000',
    });
    cleanup();

    renderSection(
      makeConfig({
        enabled: true,
        mode: 'http',
        serverUrl: 'https://192.168.1.50:8000',
        skipTlsVerify: false,
      }),
    );
    expect(screen.getByRole('status')).toHaveTextContent(
      /Using https:\/\/ with an IP address will fail TLS verification/,
    );
    cleanup();

    renderSection(
      makeConfig({
        enabled: true,
        mode: 'http',
        serverUrl: 'https://192.168.1.50:8000',
        skipTlsVerify: true,
      }),
    );
    expect(screen.queryByRole('status')).not.toBeInTheDocument();
  });

  it('does not promise a saved key on a changed server when Apprise is disabled', () => {
    renderSection(
      makeConfig({
        enabled: false,
        mode: 'http',
        serverUrl: 'https://other.example.com',
        savedServerUrl: 'https://apprise.example.com',
        hasApiKey: true,
      }),
    );
    fireEvent.click(screen.getByRole('button', { name: /settings/i }));
    const input = screen.getByLabelText('API key');
    expect(input).not.toHaveAttribute('aria-describedby');
    expect(input).not.toHaveAttribute('placeholder');
  });

  it('warns inline and disables Send test when a saved API key must be re-entered', () => {
    renderSection(
      makeConfig({
        enabled: true,
        mode: 'http',
        serverUrl: 'https://apprise-new.internal:8000',
        savedServerUrl: 'https://apprise.internal:8000',
        savedSkipTlsVerify: false,
        skipTlsVerify: false,
        hasApiKey: true,
        apiKey: '',
      }),
    );

    const apiKeyInput = screen.getByLabelText('API key');
    expect(apiKeyInput).toHaveAttribute('aria-invalid', 'true');
    expect(apiKeyInput).not.toHaveAttribute('placeholder');
    expect(apiKeyInput).toHaveAccessibleDescription(screen.getByRole('alert').textContent!);
    expect(screen.queryByText(/leave blank to keep/i)).toBeNull();
    expect(screen.getByRole('alert')).toHaveTextContent(
      'Apprise server changed. Enter the API key again.',
    );
    expect(screen.getByRole('button', { name: /send test/i })).toBeDisabled();
  });

  it('allows typing multi-digit timeout values without clamping on keystroke and clamps on blur', () => {
    const updateApprise = vi.fn();
    const setHasUnsavedChanges = vi.fn();
    render(() => (
      <AlertAppriseDestinationsSection
        config={makeConfig({ enabled: true, mode: 'cli', timeoutSeconds: 15 })}
        updateApprise={updateApprise}
        setHasUnsavedChanges={setHasUnsavedChanges}
        onTest={vi.fn()}
        testing={false}
      />
    ));

    const timeoutInput = screen.getByRole('spinbutton', {
      name: 'Timeout (seconds)',
    }) as HTMLInputElement;
    timeoutInput.focus();

    fireEvent.input(timeoutInput, { target: { value: '' } });
    expect(timeoutInput.value).toBe('');
    expect(updateApprise).not.toHaveBeenCalled();

    fireEvent.input(timeoutInput, { target: { value: '3' } });
    expect(timeoutInput.value).toBe('3');
    expect(updateApprise).not.toHaveBeenCalled();

    fireEvent.input(timeoutInput, { target: { value: '30' } });
    expect(timeoutInput.value).toBe('30');
    expect(updateApprise).toHaveBeenLastCalledWith({ timeoutSeconds: 30 });
    expect(setHasUnsavedChanges).toHaveBeenCalledWith(true);

    // Out-of-range values clamp to [5, 120] on blur and surface an inline notice.
    fireEvent.input(timeoutInput, { target: { value: '2' } });
    fireEvent.blur(timeoutInput, { target: { value: '2' } });
    expect(timeoutInput.value).toBe('5');
    expect(updateApprise).toHaveBeenLastCalledWith({ timeoutSeconds: 5 });
    expect(timeoutInput).toHaveAccessibleDescription(
      /Timeout adjusted to 5 seconds \(allowed: 5–120 seconds\)\./,
    );

    fireEvent.input(timeoutInput, { target: { value: '300' } });
    fireEvent.blur(timeoutInput, { target: { value: '300' } });
    expect(timeoutInput.value).toBe('120');
    expect(updateApprise).toHaveBeenLastCalledWith({ timeoutSeconds: 120 });
    expect(timeoutInput).toHaveAccessibleDescription(
      /Timeout adjusted to 120 seconds \(allowed: 5–120 seconds\)\./,
    );

    // Clearing timeout restores the current saved timeout instead of resetting to 15.
    cleanup();
    const restoreUpdate = vi.fn();
    render(() => (
      <AlertAppriseDestinationsSection
        config={makeConfig({
          enabled: true,
          mode: 'cli',
          targetsText: 'mailto://ops@example.com',
          timeoutSeconds: 45,
        })}
        updateApprise={restoreUpdate}
        setHasUnsavedChanges={vi.fn()}
        onTest={vi.fn()}
        testing={false}
      />
    ));
    const restoreInput = screen.getByRole('spinbutton', {
      name: 'Timeout (seconds)',
    }) as HTMLInputElement;
    restoreInput.focus();
    fireEvent.input(restoreInput, { target: { value: '' } });
    fireEvent.blur(restoreInput, { target: { value: '' } });
    expect(restoreInput.value).toBe('45');
    expect(restoreUpdate).not.toHaveBeenCalled();
    expect(screen.getByRole('status')).toHaveTextContent(
      'Timeout restored to 45 seconds (allowed: 5–120 seconds).',
    );
  });

  it('validates config key and API key header inline, offers one-click cleanup, and hides cleanup when read-only', () => {
    const updateApprise = vi.fn();
    const setHasUnsavedChanges = vi.fn();
    render(() => (
      <AlertAppriseDestinationsSection
        config={makeConfig({
          enabled: true,
          mode: 'http',
          serverUrl: 'https://apprise.internal:8000',
          configKey: '/notify/homelab',
          apiKeyHeader: 'X-API-KEY: secret',
        })}
        updateApprise={updateApprise}
        setHasUnsavedChanges={setHasUnsavedChanges}
        onTest={vi.fn()}
        testing={false}
      />
    ));

    const configKeyInput = screen.getByRole('textbox', { name: 'Config key (optional)' });
    expect(configKeyInput).toHaveAttribute('aria-invalid', 'true');
    expect(configKeyInput).toHaveAccessibleDescription(
      /Enter only the config key without \/notify\/\./,
    );
    const headerInput = screen.getByRole('textbox', { name: 'API key header' });
    expect(headerInput).toHaveAttribute('aria-invalid', 'true');
    expect(headerInput).toHaveAccessibleDescription(
      /Enter only the header name, without a colon or value\./,
    );
    expect(screen.getByRole('button', { name: /send test/i })).toBeDisabled();

    fireEvent.click(screen.getByRole('button', { name: 'Use "homelab"' }));
    expect(updateApprise).toHaveBeenCalledWith({ configKey: 'homelab' });
    expect(setHasUnsavedChanges).toHaveBeenCalledWith(true);

    // Read-only sessions see validation feedback without quick-fix mutation buttons.
    cleanup();
    render(() => (
      <AlertAppriseDestinationsSection
        config={makeConfig({
          enabled: true,
          mode: 'http',
          serverUrl: 'https://apprise.internal:8000/notify/ops',
          configKey: '/notify/homelab',
        })}
        updateApprise={vi.fn()}
        setHasUnsavedChanges={vi.fn()}
        onTest={vi.fn()}
        testing={false}
        canWrite={false}
      />
    ));
    expect(screen.queryByRole('button', { name: 'Use "homelab"' })).not.toBeInTheDocument();
    expect(
      screen.queryByRole('button', { name: 'Move key to Config key' }),
    ).not.toBeInTheDocument();
  });

  it('reveals collapsed disabled Apprise settings when revealRequest increments', () => {
    const [revealRequest, setRevealRequest] = createSignal(0);
    render(() => (
      <AlertAppriseDestinationsSection
        config={makeConfig({ enabled: false })}
        updateApprise={vi.fn()}
        setHasUnsavedChanges={vi.fn()}
        onTest={vi.fn()}
        testing={false}
        revealRequest={revealRequest()}
      />
    ));

    expect(screen.queryByRole('combobox', { name: 'Delivery mode' })).not.toBeInTheDocument();
    setRevealRequest(1);
    expect(screen.getByRole('combobox', { name: 'Delivery mode' })).toBeInTheDocument();

    cleanup();
    render(() => (
      <AlertAppriseDestinationsSection
        config={makeConfig({ enabled: false })}
        updateApprise={vi.fn()}
        setHasUnsavedChanges={vi.fn()}
        onTest={vi.fn()}
        testing={false}
        revealRequest={1}
      />
    ));
    expect(screen.getByRole('combobox', { name: 'Delivery mode' })).toBeInTheDocument();
  });
});
