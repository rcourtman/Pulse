import { describe, it, expect, vi, beforeEach, afterEach } from 'vitest';
import { createSignal } from 'solid-js';
import { cleanup, fireEvent, render, screen, waitFor } from '@solidjs/testing-library';
import type { UIEmailConfig } from '@/features/alerts/types';

// --- Mock setup (must be before component import) ---
const getEmailProvidersMock = vi.fn();

vi.mock('@/api/notifications', () => ({
  NotificationsAPI: {
    getEmailProviders: (...args: unknown[]) => getEmailProvidersMock(...args),
  },
}));

vi.mock('@/utils/logger', () => ({
  logger: {
    debug: vi.fn(),
    error: vi.fn(),
    warn: vi.fn(),
  },
}));

import { EmailProviderSelect } from './EmailProviderSelect';
import { logger } from '@/utils/logger';

// --- Helpers ---
function makeConfig(overrides: Partial<UIEmailConfig> = {}): UIEmailConfig {
  return {
    enabled: true,
    provider: '',
    server: '',
    port: 587,
    from: 'noreply@example.com',
    username: '',
    password: '',
    to: [],
    tls: false,
    startTLS: true,
    rateLimit: 60,
    ...overrides,
  };
}

const gmailProvider = {
  name: 'Gmail',
  smtpHost: 'smtp.gmail.com',
  smtpPort: 587,
  tls: false,
  startTLS: true,
  authRequired: true,
  instructions: 'Use an App Password from your Google Account settings.',
};

const sendgridProvider = {
  name: 'SendGrid',
  smtpHost: 'smtp.sendgrid.net',
  smtpPort: 587,
  tls: false,
  startTLS: true,
  authRequired: true,
  instructions: 'Create an API key in the SendGrid dashboard.',
};

const outlookProvider = {
  name: 'Outlook',
  smtpHost: 'smtp.office365.com',
  smtpPort: 587,
  tls: false,
  startTLS: true,
  authRequired: true,
  instructions: 'Use your Outlook email and password.',
};

const mockProviders = [gmailProvider, sendgridProvider, outlookProvider];

// --- Tests ---
describe('EmailProviderSelect', () => {
  let onChangeMock: ReturnType<typeof vi.fn<(...args: any[]) => any>>;
  let onTestMock: ReturnType<typeof vi.fn<(...args: any[]) => any>>;

  beforeEach(() => {
    onChangeMock = vi.fn();
    onTestMock = vi.fn();
    getEmailProvidersMock.mockReset();
    getEmailProvidersMock.mockResolvedValue(mockProviders);
    vi.mocked(logger.debug).mockReset();
    vi.mocked(logger.error).mockReset();
    vi.mocked(logger.warn).mockReset();
  });

  afterEach(() => {
    cleanup();
  });

  // --- Rendering & Provider Loading ---

  it('renders the provider select and form fields', async () => {
    render(() => (
      <EmailProviderSelect config={makeConfig()} onChange={onChangeMock} onTest={onTestMock} />
    ));

    await waitFor(() => {
      expect(getEmailProvidersMock).toHaveBeenCalled();
    });

    expect(screen.getByText('Email provider')).toBeInTheDocument();
    expect(screen.getByText('SMTP server')).toBeInTheDocument();
    expect(screen.getByText('SMTP port')).toBeInTheDocument();
    expect(screen.getByText('From address')).toBeInTheDocument();
    expect(screen.getByText('Username')).toBeInTheDocument();
    expect(screen.getByText('Password / API key')).toBeInTheDocument();
    expect(screen.getByText('Recipients (one per line)')).toBeInTheDocument();
    expect(screen.getByRole('textbox', { name: 'Recipients (one per line)' }).tagName).toBe(
      'TEXTAREA',
    );
  });

  it('names the security setting when the mail server refuses STARTTLS', () => {
    render(() => (
      <EmailProviderSelect
        config={makeConfig()}
        onChange={onChangeMock}
        onTest={onTestMock}
        testResult={{
          status: 'error',
          message: 'STARTTLS failed: 502 "5.5.1 Error: command not implemented"',
          failureClass: 'configuration',
        }}
      />
    ));
    const result = screen.getByTestId('destination-test-result');
    expect(result).toHaveTextContent('set Security to TLS/SSL');
    expect(result).not.toHaveTextContent('Webhooks');
  });

  it('edits resource tag routing and its all-or-any matching mode', () => {
    render(() => (
      <EmailProviderSelect
        config={makeConfig({
          minimumSeverity: 'critical',
          tagFilter: ['customer:alpha', 'critical'],
          tagFilterMode: 'all',
        })}
        onChange={onChangeMock}
        onTest={onTestMock}
      />
    ));

    expect(screen.getByText('Resource tag routing')).toBeInTheDocument();
    expect(
      screen.getByText('Leave blank for all resources at the selected severity.'),
    ).toBeInTheDocument();
    expect(screen.getByRole('combobox', { name: 'Minimum alert severity' })).toHaveValue(
      'critical',
    );
    expect(screen.getByText('customer:alpha')).toBeInTheDocument();
    expect(screen.getByText('critical')).toBeInTheDocument();

    fireEvent.change(screen.getByRole('combobox', { name: 'Tag matching' }), {
      target: { value: 'any' },
    });

    expect(onChangeMock).toHaveBeenCalledWith(
      expect.objectContaining({
        tagFilter: ['customer:alpha', 'critical'],
        tagFilterMode: 'any',
      }),
    );
  });

  it('exposes canonical labels for provider and security selects', () => {
    render(() => (
      <EmailProviderSelect config={makeConfig()} onChange={onChangeMock} onTest={onTestMock} />
    ));

    expect(screen.getByRole('combobox', { name: 'Email provider' })).toHaveAttribute(
      'id',
      'alert-email-provider-select',
    );

    fireEvent.click(screen.getByText('Show advanced options'));

    expect(screen.getByRole('combobox', { name: 'Security' })).toHaveAttribute(
      'id',
      'alert-email-security-select',
    );
  });

  it('associates visible labels with manual SMTP fields', () => {
    render(() => (
      <EmailProviderSelect config={makeConfig()} onChange={onChangeMock} onTest={onTestMock} />
    ));

    expect(screen.getByRole('textbox', { name: 'SMTP server' })).toBeInTheDocument();
    expect(screen.getByRole('spinbutton', { name: 'SMTP port' })).toBeInTheDocument();
    expect(screen.getByRole('textbox', { name: 'From address' })).toBeInTheDocument();
    expect(screen.getByRole('textbox', { name: 'Username' })).toBeInTheDocument();
    expect(screen.getByLabelText('Password / API key')).toHaveAttribute('type', 'password');
    expect(screen.getByRole('textbox', { name: 'Recipients (one per line)' })).toBeInTheDocument();

    fireEvent.click(screen.getByText('Show advanced options'));

    expect(screen.getByRole('spinbutton', { name: 'Rate limit' })).toBeInTheDocument();
  });

  it('loads providers from the API and populates the select', async () => {
    render(() => (
      <EmailProviderSelect config={makeConfig()} onChange={onChangeMock} onTest={onTestMock} />
    ));

    await waitFor(() => {
      expect(screen.getByText('Gmail (smtp.gmail.com:587)')).toBeInTheDocument();
    });

    expect(screen.getByText('SendGrid (smtp.sendgrid.net:587)')).toBeInTheDocument();
    expect(screen.getByText('Outlook (smtp.office365.com:587)')).toBeInTheDocument();
    expect(screen.getByText('Manual configuration')).toBeInTheDocument();
  });

  it('handles API error loading providers gracefully', async () => {
    getEmailProvidersMock.mockRejectedValue(new Error('Network error'));
    const { logger } = await import('@/utils/logger');

    render(() => (
      <EmailProviderSelect config={makeConfig()} onChange={onChangeMock} onTest={onTestMock} />
    ));

    await waitFor(() => {
      expect(logger.error).toHaveBeenCalledWith(
        'Failed to load email providers',
        expect.any(Error),
      );
    });

    // Should still have the manual option
    expect(screen.getByText('Manual configuration')).toBeInTheDocument();
  });

  // --- Provider Selection ---

  it('applies provider settings when selecting a provider', async () => {
    render(() => (
      <EmailProviderSelect config={makeConfig()} onChange={onChangeMock} onTest={onTestMock} />
    ));

    await waitFor(() => {
      expect(screen.getByText('Gmail (smtp.gmail.com:587)')).toBeInTheDocument();
    });

    const select = screen.getByRole('combobox', { name: 'Email provider' }) as HTMLSelectElement;
    fireEvent.change(select, { target: { value: 'Gmail' } });

    expect(onChangeMock).toHaveBeenCalledWith(
      expect.objectContaining({
        provider: 'Gmail',
        server: 'smtp.gmail.com',
        port: 587,
        tls: false,
        startTLS: true,
      }),
    );
  });

  it('sets username to "apikey" when selecting SendGrid', async () => {
    render(() => (
      <EmailProviderSelect
        config={makeConfig({ username: 'myuser' })}
        onChange={onChangeMock}
        onTest={onTestMock}
      />
    ));

    await waitFor(() => {
      expect(screen.getByText('SendGrid (smtp.sendgrid.net:587)')).toBeInTheDocument();
    });

    const select = screen.getByRole('combobox', { name: 'Email provider' }) as HTMLSelectElement;
    fireEvent.change(select, { target: { value: 'SendGrid' } });

    expect(onChangeMock).toHaveBeenCalledWith(
      expect.objectContaining({
        provider: 'SendGrid',
        username: 'apikey',
      }),
    );
  });

  it('drops the SendGrid login when switching to another provider', async () => {
    render(() => (
      <EmailProviderSelect
        config={makeConfig({ provider: 'SendGrid', username: 'apikey' })}
        onChange={onChangeMock}
        onTest={onTestMock}
      />
    ));
    await screen.findByText('Gmail (smtp.gmail.com:587)');
    fireEvent.change(screen.getByRole('combobox', { name: 'Email provider' }), {
      target: { value: 'Gmail' },
    });
    expect(onChangeMock).toHaveBeenCalledWith(
      expect.objectContaining({ provider: 'Gmail', username: '' }),
    );
  });

  it('preserves existing username when selecting non-SendGrid provider', async () => {
    render(() => (
      <EmailProviderSelect
        config={makeConfig({ username: 'myuser@example.com' })}
        onChange={onChangeMock}
        onTest={onTestMock}
      />
    ));

    await waitFor(() => {
      expect(screen.getByText('Gmail (smtp.gmail.com:587)')).toBeInTheDocument();
    });

    const select = screen.getByRole('combobox', { name: 'Email provider' }) as HTMLSelectElement;
    fireEvent.change(select, { target: { value: 'Gmail' } });

    expect(onChangeMock).toHaveBeenCalledWith(
      expect.objectContaining({
        provider: 'Gmail',
        username: 'myuser@example.com',
      }),
    );
  });

  it('clears provider when selecting "Manual configuration"', async () => {
    render(() => (
      <EmailProviderSelect
        config={makeConfig({ provider: 'Gmail', server: 'smtp.gmail.com' })}
        onChange={onChangeMock}
        onTest={onTestMock}
      />
    ));

    await waitFor(() => {
      expect(screen.getByText('Gmail (smtp.gmail.com:587)')).toBeInTheDocument();
    });

    const select = screen.getByRole('combobox', { name: 'Email provider' }) as HTMLSelectElement;
    fireEvent.change(select, { target: { value: '' } });

    expect(onChangeMock).toHaveBeenCalledWith(
      expect.objectContaining({
        provider: '',
      }),
    );
  });

  // --- Form Input Fields ---

  it('updates SMTP server on input', async () => {
    render(() => (
      <EmailProviderSelect config={makeConfig()} onChange={onChangeMock} onTest={onTestMock} />
    ));

    const serverInput = screen.getByPlaceholderText('smtp.example.com');
    fireEvent.input(serverInput, { target: { value: 'mail.test.com' } });

    expect(onChangeMock).toHaveBeenCalledWith(expect.objectContaining({ server: 'mail.test.com' }));
  });

  it('updates port on input and defaults to 587 on blur if empty', async () => {
    render(() => (
      <EmailProviderSelect
        config={makeConfig({ port: 465 })}
        onChange={onChangeMock}
        onTest={onTestMock}
      />
    ));

    const portInput = screen.getByPlaceholderText('587');

    // Type a valid port
    fireEvent.input(portInput, { target: { value: '465' } });
    expect(onChangeMock).toHaveBeenCalledWith(expect.objectContaining({ port: 465 }));

    // Clear the port and blur — should default to 587
    onChangeMock.mockClear();
    fireEvent.input(portInput, { target: { value: '' } });
    expect(onChangeMock).toHaveBeenCalledWith(expect.objectContaining({ port: 0 }));

    onChangeMock.mockClear();
    fireEvent.blur(portInput);
    expect(onChangeMock).toHaveBeenCalledWith(expect.objectContaining({ port: 587 }));
  });

  it('updates from address on input', async () => {
    render(() => (
      <EmailProviderSelect config={makeConfig()} onChange={onChangeMock} onTest={onTestMock} />
    ));

    const fromInput = screen.getByPlaceholderText('noreply@example.com');
    fireEvent.input(fromInput, { target: { value: 'alerts@myco.com' } });

    expect(onChangeMock).toHaveBeenCalledWith(expect.objectContaining({ from: 'alerts@myco.com' }));
  });

  it('updates username on input', async () => {
    render(() => (
      <EmailProviderSelect config={makeConfig()} onChange={onChangeMock} onTest={onTestMock} />
    ));

    // Username placeholder depends on provider — when no provider, it's generic
    const usernameInputs = screen.getAllByRole('textbox');
    // Find the one after "Username" label
    const usernameInput = usernameInputs.find(
      (el) => (el as HTMLInputElement).placeholder === 'username@example.com',
    );
    expect(usernameInput).toBeTruthy();

    fireEvent.input(usernameInput!, { target: { value: 'me@test.com' } });
    expect(onChangeMock).toHaveBeenCalledWith(expect.objectContaining({ username: 'me@test.com' }));
  });

  it('splits recipients textarea into one entry per line, preserving raw text', async () => {
    render(() => (
      <EmailProviderSelect
        config={makeConfig({ to: [] })}
        onChange={onChangeMock}
        onTest={onTestMock}
      />
    ));

    const textarea = document.querySelector('textarea') as HTMLTextAreaElement;
    expect(textarea).toBeTruthy();
    fireEvent.input(textarea, {
      target: { value: 'alice@test.com\nbob@test.com\n\n  charlie@test.com  ' },
    });

    // Raw lines pass through during edit — whitespace and empty lines are
    // preserved so the textarea cursor doesn't fight the user. Cleanup
    // happens in buildEmailConfigPayload at save.
    expect(onChangeMock).toHaveBeenCalledWith(
      expect.objectContaining({
        to: ['alice@test.com', 'bob@test.com', '', '  charlie@test.com  '],
      }),
    );
  });

  it('keeps a trailing empty line while the user is mid-type (regression for #1462)', async () => {
    render(() => (
      <EmailProviderSelect
        config={makeConfig({ to: ['alice@test.com'] })}
        onChange={onChangeMock}
        onTest={onTestMock}
      />
    ));

    const textarea = document.querySelector('textarea') as HTMLTextAreaElement;
    expect(textarea).toBeTruthy();

    // Simulates pressing Enter at the end of line 1 — previously filtered out,
    // which made line 2 impossible to type into.
    fireEvent.input(textarea, { target: { value: 'alice@test.com\n' } });

    expect(onChangeMock).toHaveBeenCalledWith(
      expect.objectContaining({ to: ['alice@test.com', ''] }),
    );
  });

  // --- Advanced Options ---

  it('toggles advanced options section', async () => {
    render(() => (
      <EmailProviderSelect config={makeConfig()} onChange={onChangeMock} onTest={onTestMock} />
    ));

    // Advanced options hidden by default
    expect(screen.queryByText('Security')).not.toBeInTheDocument();

    // Click to show
    fireEvent.click(screen.getByText('Show advanced options'));
    expect(screen.getByText('Security')).toBeInTheDocument();
    expect(screen.getByText('Rate limit')).toBeInTheDocument();
    expect(
      screen.getByText('Email retries are managed by Pulse, not by this form.'),
    ).toBeInTheDocument();
    expect(screen.getByText('Hide advanced options')).toBeInTheDocument();

    // Click to hide
    fireEvent.click(screen.getByText('Hide advanced options'));
    expect(screen.queryByText('Security')).not.toBeInTheDocument();
  });

  it('changes security mode via advanced options', async () => {
    render(() => (
      <EmailProviderSelect
        config={makeConfig({ tls: false, startTLS: true })}
        onChange={onChangeMock}
        onTest={onTestMock}
      />
    ));

    fireEvent.click(screen.getByText('Show advanced options'));

    // Find the security select (there are two comboboxes now — provider and security)
    const selects = screen.getAllByRole('combobox');
    const securitySelect = selects.find((el) => {
      const options = (el as HTMLSelectElement).options;
      return Array.from(options).some((opt) => opt.value === 'tls');
    }) as HTMLSelectElement;
    expect(securitySelect).toBeTruthy();

    // Change to TLS
    fireEvent.change(securitySelect!, { target: { value: 'tls' } });
    expect(onChangeMock).toHaveBeenCalledWith(
      expect.objectContaining({ tls: true, startTLS: false }),
    );

    // Change to none
    onChangeMock.mockClear();
    fireEvent.change(securitySelect!, { target: { value: 'none' } });
    expect(onChangeMock).toHaveBeenCalledWith(
      expect.objectContaining({ tls: false, startTLS: false }),
    );
  });

  it('updates rate limit via advanced options', async () => {
    render(() => (
      <EmailProviderSelect
        config={makeConfig({ rateLimit: 60 })}
        onChange={onChangeMock}
        onTest={onTestMock}
      />
    ));

    fireEvent.click(screen.getByText('Show advanced options'));

    // Rate limit input — find by current value
    const numberInputs = screen.getAllByRole('spinbutton');
    const rateLimitInput = numberInputs.find((el) => (el as HTMLInputElement).value === '60');
    expect(rateLimitInput).toBeTruthy();

    fireEvent.input(rateLimitInput!, { target: { value: '120' } });
    expect(onChangeMock).toHaveBeenCalledWith(expect.objectContaining({ rateLimit: 120 }));
  });

  it('coerces rateLimit=0 to default display value of 60 (known || coercion)', async () => {
    // The backend interprets the legacy zero sentinel as the default rate limit.
    render(() => (
      <EmailProviderSelect
        config={makeConfig({ rateLimit: 0 })}
        onChange={onChangeMock}
        onTest={onTestMock}
      />
    ));

    fireEvent.click(screen.getByText('Show advanced options'));

    const numberInputs = screen.getAllByRole('spinbutton');
    const rateLimitInput = numberInputs.find((el) => (el as HTMLInputElement).value === '60');
    expect(rateLimitInput).toBeTruthy();
  });

  it('stops Enter key propagation in recipients textarea', async () => {
    render(() => (
      <EmailProviderSelect
        config={makeConfig({ to: [] })}
        onChange={onChangeMock}
        onTest={onTestMock}
      />
    ));

    const textarea = document.querySelector('textarea') as HTMLTextAreaElement;
    expect(textarea).toBeTruthy();

    const event = new KeyboardEvent('keydown', {
      key: 'Enter',
      bubbles: true,
      cancelable: true,
    });
    const stopPropagationSpy = vi.spyOn(event, 'stopPropagation');
    textarea.dispatchEvent(event);

    expect(stopPropagationSpy).toHaveBeenCalled();
  });

  it('does not stop propagation for non-Enter keys in recipients textarea', async () => {
    render(() => (
      <EmailProviderSelect
        config={makeConfig({ to: [] })}
        onChange={onChangeMock}
        onTest={onTestMock}
      />
    ));

    const textarea = document.querySelector('textarea') as HTMLTextAreaElement;
    expect(textarea).toBeTruthy();

    const event = new KeyboardEvent('keydown', {
      key: 'Tab',
      bubbles: true,
      cancelable: true,
    });
    const stopPropagationSpy = vi.spyOn(event, 'stopPropagation');
    textarea.dispatchEvent(event);

    expect(stopPropagationSpy).not.toHaveBeenCalled();
  });

  // --- Mobile Instructions Toggle ---

  it('toggles instructions on mobile view', async () => {
    render(() => (
      <EmailProviderSelect
        config={makeConfig({ provider: 'Gmail' })}
        onChange={onChangeMock}
        onTest={onTestMock}
      />
    ));

    await waitFor(() => {
      expect(screen.getByText('Gmail (smtp.gmail.com:587)')).toBeInTheDocument();
    });

    // Mobile toggle starts with showInstructions=false (signal default)
    const toggleBtn = screen.getByText('Show setup instructions');
    expect(toggleBtn).toBeInTheDocument();

    // The sm:hidden container exists but no instruction content in mobile section yet
    const mobileContainer = toggleBtn.closest('.sm\\:hidden') as HTMLElement;
    expect(mobileContainer).toBeTruthy();

    // Click to show — instruction text appears in the mobile section
    fireEvent.click(toggleBtn);
    expect(screen.getByText('Hide setup instructions')).toBeInTheDocument();
    const instructionTexts = screen.getAllByText(
      'Use an App Password from your Google Account settings.',
    );
    // Should have at least 2: one in mobile section, one in desktop section
    expect(instructionTexts.length).toBeGreaterThanOrEqual(2);

    // Click to hide — mobile instruction text should disappear
    fireEvent.click(screen.getByText('Hide setup instructions'));
    expect(screen.getByText('Show setup instructions')).toBeInTheDocument();
    // Desktop always shows instructions; mobile hides them, so count drops
    const afterHide = screen.getAllByText('Use an App Password from your Google Account settings.');
    expect(afterHide.length).toBeLessThan(instructionTexts.length);
  });

  it('resets the mobile instructions toggle after switching back to manual configuration', async () => {
    const Wrapper = () => {
      const [config, setConfig] = createSignal(makeConfig({ provider: 'Gmail' }));
      return <EmailProviderSelect config={config()} onChange={setConfig} onTest={onTestMock} />;
    };

    render(() => <Wrapper />);

    await waitFor(() => {
      expect(screen.getByText('Gmail (smtp.gmail.com:587)')).toBeInTheDocument();
    });

    fireEvent.click(screen.getByText('Show setup instructions'));
    expect(screen.getByText('Hide setup instructions')).toBeInTheDocument();

    const providerSelect = screen.getAllByRole('combobox')[0] as HTMLSelectElement;
    fireEvent.change(providerSelect, { target: { value: '' } });

    expect(screen.queryByText('Hide setup instructions')).not.toBeInTheDocument();
    expect(screen.queryByText('Show setup instructions')).not.toBeInTheDocument();
  });

  // --- Test Email Button ---

  it('renders "Send test email" button', async () => {
    render(() => (
      <EmailProviderSelect
        config={makeConfig({ server: 'smtp.example.com' })}
        onChange={onChangeMock}
        onTest={onTestMock}
      />
    ));

    const button = screen.getByRole('button', { name: 'Send test email' });
    expect(button).toBeInTheDocument();
    expect(button).not.toBeDisabled();
    expect(button).toHaveClass('min-h-11', 'sm:min-h-0');
    expect(screen.getByRole('button', { name: 'Show advanced options' })).toHaveClass(
      'min-h-11',
      'sm:min-h-0',
    );
  });

  it('calls onTest when test button is clicked', async () => {
    render(() => (
      <EmailProviderSelect
        config={makeConfig({ server: 'smtp.example.com' })}
        onChange={onChangeMock}
        onTest={onTestMock}
      />
    ));

    fireEvent.click(screen.getByRole('button', { name: 'Send test email' }));
    expect(onTestMock).toHaveBeenCalledOnce();
  });

  it('disables test button when testing is true', async () => {
    render(() => (
      <EmailProviderSelect
        config={makeConfig()}
        onChange={onChangeMock}
        onTest={onTestMock}
        testing={true}
      />
    ));

    const button = screen.getByRole('button', { name: 'Sending test email…' });
    expect(button).toBeDisabled();
  });

  it('disables test button when email is not enabled', async () => {
    render(() => (
      <EmailProviderSelect
        config={makeConfig({ enabled: false })}
        onChange={onChangeMock}
        onTest={onTestMock}
      />
    ));

    const button = screen.getByRole('button', { name: 'Send test email' });
    expect(button).toBeDisabled();
  });

  // --- Reapply Defaults Button ---

  it('shows "Reapply defaults" when a provider is selected', async () => {
    render(() => (
      <EmailProviderSelect
        config={makeConfig({ provider: 'Gmail' })}
        onChange={onChangeMock}
        onTest={onTestMock}
      />
    ));

    await waitFor(() => {
      expect(screen.getByText('Gmail (smtp.gmail.com:587)')).toBeInTheDocument();
    });

    expect(screen.getByText('Reapply defaults')).toBeInTheDocument();
  });

  it('does not show "Reapply defaults" when no provider is selected', async () => {
    render(() => (
      <EmailProviderSelect
        config={makeConfig({ provider: '' })}
        onChange={onChangeMock}
        onTest={onTestMock}
      />
    ));

    expect(screen.queryByText('Reapply defaults')).not.toBeInTheDocument();
  });

  it('reapplies provider defaults when clicking "Reapply defaults"', async () => {
    render(() => (
      <EmailProviderSelect
        config={makeConfig({ provider: 'Gmail', server: 'custom.server.com', port: 25 })}
        onChange={onChangeMock}
        onTest={onTestMock}
      />
    ));

    await waitFor(() => {
      expect(screen.getByText('Gmail (smtp.gmail.com:587)')).toBeInTheDocument();
    });

    fireEvent.click(screen.getByText('Reapply defaults'));

    expect(onChangeMock).toHaveBeenCalledWith(
      expect.objectContaining({
        provider: 'Gmail',
        server: 'smtp.gmail.com',
        port: 587,
        tls: false,
        startTLS: true,
      }),
    );
  });

  // --- Instructions Display ---

  it('shows provider instructions when a provider is selected', async () => {
    render(() => (
      <EmailProviderSelect
        config={makeConfig({ provider: 'Gmail' })}
        onChange={onChangeMock}
        onTest={onTestMock}
      />
    ));

    await waitFor(() => {
      expect(screen.getByText('Gmail (smtp.gmail.com:587)')).toBeInTheDocument();
    });

    // Instructions appear in the desktop (sm:block) view
    expect(
      screen.getByText('Use an App Password from your Google Account settings.'),
    ).toBeInTheDocument();
  });

  it('does not show instructions when no provider is selected', async () => {
    render(() => (
      <EmailProviderSelect
        config={makeConfig({ provider: '' })}
        onChange={onChangeMock}
        onTest={onTestMock}
      />
    ));

    await waitFor(() => {
      expect(getEmailProvidersMock).toHaveBeenCalled();
    });

    expect(
      screen.queryByText('Use an App Password from your Google Account settings.'),
    ).not.toBeInTheDocument();
  });

  // --- SendGrid Username Placeholder ---

  it('shows "apikey" placeholder for username when SendGrid is selected', async () => {
    render(() => (
      <EmailProviderSelect
        config={makeConfig({ provider: 'SendGrid' })}
        onChange={onChangeMock}
        onTest={onTestMock}
      />
    ));

    const usernameInputs = screen.getAllByRole('textbox');
    const usernameInput = usernameInputs.find(
      (el) => (el as HTMLInputElement).placeholder === 'apikey',
    );
    expect(usernameInput).toBeTruthy();
  });

  it('keeps email branding fields collapsed by default and edits subject prefix, brand name, and footer note under advanced options', () => {
    const [config, setConfig] = createSignal(
      makeConfig({
        subjectPrefix: '',
        brandName: '',
        footerNote: '',
      }),
    );

    render(() => (
      <EmailProviderSelect
        config={config()}
        onChange={(next) => {
          setConfig(next);
          onChangeMock(next);
        }}
        onTest={onTestMock}
      />
    ));

    expect(screen.queryByRole('textbox', { name: 'Subject prefix' })).not.toBeInTheDocument();
    expect(screen.queryByRole('textbox', { name: 'Brand name' })).not.toBeInTheDocument();
    expect(screen.queryByRole('textbox', { name: 'Footer note' })).not.toBeInTheDocument();

    fireEvent.click(screen.getByRole('button', { name: 'Show advanced options' }));

    const subjectInput = screen.getByRole('textbox', { name: 'Subject prefix' });
    const brandInput = screen.getByRole('textbox', { name: 'Brand name' });
    const footerInput = screen.getByRole('textbox', { name: 'Footer note' });

    fireEvent.input(subjectInput, { target: { value: '[Acme Ops]' } });
    fireEvent.input(brandInput, { target: { value: 'Acme Infrastructure' } });
    fireEvent.input(footerInput, { target: { value: 'Escalation desk' } });

    expect(config().subjectPrefix).toBe('[Acme Ops]');
    expect(config().brandName).toBe('Acme Infrastructure');
    expect(config().footerNote).toBe('Escalation desk');
    expect(onChangeMock).toHaveBeenLastCalledWith(
      expect.objectContaining({
        subjectPrefix: '[Acme Ops]',
        brandName: 'Acme Infrastructure',
        footerNote: 'Escalation desk',
      }),
    );
  });

  it('tracks aria-expanded on disclosures and ignores empty/NaN rate limit edits without corrupting state', async () => {
    const [config, setConfig] = createSignal(makeConfig({ provider: 'Gmail', rateLimit: 45 }));

    render(() => (
      <EmailProviderSelect
        config={config()}
        onChange={(next) => {
          setConfig(next);
          onChangeMock(next);
        }}
        onTest={onTestMock}
      />
    ));

    await waitFor(() => {
      expect(getEmailProvidersMock).toHaveBeenCalled();
    });

    const instructionsToggle = screen.getByRole('button', { name: 'Show setup instructions' });
    expect(instructionsToggle).toHaveAttribute('aria-expanded', 'false');
    fireEvent.click(instructionsToggle);
    expect(screen.getByRole('button', { name: 'Hide setup instructions' })).toHaveAttribute(
      'aria-expanded',
      'true',
    );

    const advancedToggle = screen.getByRole('button', { name: 'Show advanced options' });
    expect(advancedToggle).toHaveAttribute('aria-expanded', 'false');
    fireEvent.click(advancedToggle);
    expect(screen.getByRole('button', { name: 'Hide advanced options' })).toHaveAttribute(
      'aria-expanded',
      'true',
    );

    const rateLimitInput = screen.getByRole('spinbutton', {
      name: 'Rate limit',
    }) as HTMLInputElement;
    onChangeMock.mockClear();
    fireEvent.input(rateLimitInput, { target: { value: '' } });
    expect(onChangeMock).not.toHaveBeenCalled();
    expect(config().rateLimit).toBe(45);

    fireEvent.blur(rateLimitInput);
    expect(rateLimitInput.value).toBe('45');

    fireEvent.input(rateLimitInput, { target: { value: '25' } });
    expect(config().rateLimit).toBe(25);
  });

  it('avoids clipping focus rings on root wrapper and gives Reapply defaults and Test focus rings', async () => {
    const { container } = render(() => (
      <EmailProviderSelect
        config={makeConfig({ enabled: true, provider: 'Gmail' })}
        onChange={onChangeMock}
        onTest={onTestMock}
      />
    ));

    await waitFor(() => {
      expect(getEmailProvidersMock).toHaveBeenCalled();
    });

    expect(container.firstElementChild?.className).not.toContain('overflow-hidden');
    expect(container.firstElementChild?.className).toContain('min-w-0');

    const reapplyButton = screen.getByRole('button', { name: /reapply defaults/i });
    expect(reapplyButton.className).toContain('focus-visible:ring-2');

    const testButton = screen.getByRole('button', { name: /send test email/i });
    expect(testButton.className).toContain('focus-visible:ring-2');
    expect(testButton).toHaveAttribute('aria-busy', 'false');
  });

  it('warns on port 587 with implicit TLS and offers one-click switch to STARTTLS even while advanced options stay collapsed', () => {
    const [config, setConfig] = createSignal(
      makeConfig({ enabled: false, port: 587, tls: true, startTLS: false }),
    );
    render(() => (
      <EmailProviderSelect config={config()} onChange={setConfig} onTest={onTestMock} testing />
    ));

    const alert = screen.getByRole('alert');
    expect(alert).toHaveTextContent(
      'Port 587 usually uses STARTTLS. Implicit TLS/SSL often fails handshake on this port.',
    );
    expect(screen.getByText('Enable email notifications to send a test.')).toBeInTheDocument();
    expect(screen.getByRole('button', { name: 'Sending test email…' })).toHaveAttribute(
      'aria-busy',
      'true',
    );

    fireEvent.click(screen.getByRole('button', { name: 'Switch to STARTTLS' }));
    expect(config().tls).toBe(false);
    expect(config().startTLS).toBe(true);
    expect(screen.queryByRole('alert')).not.toBeInTheDocument();

    fireEvent.input(screen.getByLabelText('SMTP port'), { target: { value: '465' } });
    expect(screen.getByRole('status')).toHaveTextContent(
      'Port 465 always uses implicit TLS/SSL in Pulse regardless of the Security option.',
    );
    fireEvent.click(screen.getByRole('button', { name: 'Set security to TLS/SSL' }));
    expect(config().tls).toBe(true);
    expect(config().startTLS).toBe(false);
    expect(screen.queryByRole('status')).not.toBeInTheDocument();
  });

  it('warns on port 587 without encryption and port 25 with implicit TLS with one-click fixes', () => {
    const [config, setConfig] = createSignal(
      makeConfig({ server: 'smtp.example.com', port: 587, tls: false, startTLS: false }),
    );
    render(() => (
      <EmailProviderSelect config={config()} onChange={setConfig} onTest={onTestMock} />
    ));

    expect(screen.getByRole('alert')).toHaveTextContent(
      'Port 587 normally requires STARTTLS. Sending without encryption often fails or exposes credentials.',
    );
    fireEvent.click(screen.getByRole('button', { name: 'Enable STARTTLS' }));
    expect(config().tls).toBe(false);
    expect(config().startTLS).toBe(true);
    expect(screen.queryByRole('alert')).not.toBeInTheDocument();

    setConfig({ ...config(), port: 25, tls: true, startTLS: false });
    expect(screen.getByRole('alert')).toHaveTextContent(
      'Port 25 does not use implicit TLS/SSL and usually fails TLS handshake. Use None or STARTTLS instead.',
    );
    fireEvent.click(screen.getByRole('button', { name: 'Switch to None' }));
    expect(config().tls).toBe(false);
    expect(config().startTLS).toBe(false);
    expect(screen.queryByRole('alert')).not.toBeInTheDocument();
  });

  it('requires an SMTP server only while email notifications are on', () => {
    const [config, setConfig] = createSignal(makeConfig({ enabled: true, server: '' }));
    render(() => (
      <EmailProviderSelect config={config()} onChange={setConfig} onTest={onTestMock} />
    ));

    const serverInput = screen.getByLabelText('SMTP server');
    expect(serverInput).toHaveAttribute('aria-invalid', 'true');
    expect(screen.getByRole('alert')).toHaveTextContent(
      'Enter an SMTP server, or choose an email provider to fill it in. Without one, no alert email can be sent.',
    );
    expect(document.getElementById(serverInput.getAttribute('aria-describedby')!)).toBe(
      screen.getByRole('alert'),
    );

    fireEvent.input(serverInput, { target: { value: 'smtp.example.com' } });
    expect(serverInput).toHaveAttribute('aria-invalid', 'false');
    expect(screen.queryByRole('alert')).not.toBeInTheDocument();

    setConfig(makeConfig({ enabled: false, server: '' }));
    expect(serverInput).toHaveAttribute('aria-invalid', 'false');
    expect(screen.queryByRole('alert')).not.toBeInTheDocument();
  });

  it('warns on pasted protocol or host:port in SMTP server and applies one-click cleanup', () => {
    const [config, setConfig] = createSignal(makeConfig({ server: 'smtps://smtp.gmail.com:465' }));
    render(() => (
      <EmailProviderSelect config={config()} onChange={setConfig} onTest={onTestMock} />
    ));

    const serverInput = screen.getByLabelText('SMTP server');
    expect(serverInput).toHaveAttribute('aria-invalid', 'true');
    expect(screen.getByRole('alert')).toHaveTextContent(
      'Enter only the SMTP hostname or IP address, without a protocol or port.',
    );

    fireEvent.click(screen.getByRole('button', { name: 'Use smtp.gmail.com (port 465)' }));
    expect(config()).toMatchObject({
      server: 'smtp.gmail.com',
      port: 465,
      tls: true,
      startTLS: false,
    });
    expect(serverInput).toHaveAttribute('aria-invalid', 'false');
  });

  it('flags out-of-range SMTP ports and resets them to 587 on blur', () => {
    const [config, setConfig] = createSignal(makeConfig({ server: 'smtp.example.com', port: 587 }));
    render(() => (
      <EmailProviderSelect config={config()} onChange={setConfig} onTest={onTestMock} />
    ));

    const portInput = screen.getByLabelText('SMTP port') as HTMLInputElement;
    fireEvent.input(portInput, { target: { value: '70000' } });
    expect(portInput).toHaveAttribute('aria-invalid', 'true');
    expect(screen.getByRole('alert')).toHaveTextContent(
      'SMTP port must be between 1 and 65535. Out-of-range ports reset to 587.',
    );

    fireEvent.blur(portInput);
    expect(config().port).toBe(587);
    expect(portInput.value).toBe('587');
    expect(portInput).toHaveAttribute('aria-invalid', 'false');
  });

  it('warns on comma- or semicolon-separated recipients and splits them onto separate lines on click', () => {
    const [config, setConfig] = createSignal(
      makeConfig({ server: 'smtp.example.com', to: ['ops@example.com, oncall@example.com'] }),
    );
    render(() => (
      <EmailProviderSelect config={config()} onChange={setConfig} onTest={onTestMock} />
    ));

    const recipientsInput = screen.getByLabelText('Recipients (one per line)');
    expect(recipientsInput).toHaveAttribute('aria-invalid', 'true');
    expect(screen.getByRole('alert')).toHaveTextContent(
      'Put one recipient address per line. Comma- or semicolon-separated addresses on one line fail email delivery.',
    );

    fireEvent.click(screen.getByRole('button', { name: 'Split onto separate lines' }));
    expect(config().to).toEqual(['ops@example.com', 'oncall@example.com']);
    expect(recipientsInput).toHaveAttribute('aria-invalid', 'false');
  });

  it('omits saved password help on a new relay and offers retry when provider loading fails', async () => {
    getEmailProvidersMock
      .mockRejectedValueOnce(new Error('timeout'))
      .mockResolvedValueOnce(mockProviders);

    render(() => (
      <EmailProviderSelect config={makeConfig()} onChange={onChangeMock} onTest={onTestMock} />
    ));

    const passwordInput = screen.getByLabelText('Password / API key');
    expect(passwordInput).not.toHaveAttribute('aria-describedby');
    expect(passwordInput).not.toHaveAttribute('placeholder');
    expect(screen.queryByText(/leave blank to keep/i)).toBeNull();

    await waitFor(() => {
      expect(
        screen.getByText(
          'Could not load email provider presets. You can still configure SMTP manually.',
        ),
      ).toBeInTheDocument();
    });

    fireEvent.click(screen.getByRole('button', { name: 'Retry' }));
    await waitFor(() => {
      expect(screen.getByText('Gmail (smtp.gmail.com:587)')).toBeInTheDocument();
    });
    expect(
      screen.queryByText(
        'Could not load email provider presets. You can still configure SMTP manually.',
      ),
    ).not.toBeInTheDocument();
  });

  it('validates From address inline, disables Send test email, and clears when fixed', () => {
    const [config, setConfig] = createSignal(makeConfig({ server: 'smtp.example.com', from: '' }));
    render(() => (
      <EmailProviderSelect config={config()} onChange={setConfig} onTest={onTestMock} />
    ));

    const fromInput = screen.getByLabelText('From address');
    const testButton = screen.getByRole('button', { name: 'Send test email' });
    expect(fromInput).toHaveAttribute('aria-invalid', 'true');
    expect(screen.getByRole('alert')).toHaveTextContent(
      'Enter a From address. Without one, no alert email can be sent.',
    );
    expect(testButton).toBeDisabled();
    expect(
      screen.getByText('Fix the highlighted email fields above to send a test.'),
    ).toBeInTheDocument();

    fireEvent.input(fromInput, { target: { value: 'alerts@' } });
    expect(fromInput).toHaveAttribute('aria-invalid', 'true');
    expect(screen.getByRole('alert')).toHaveTextContent('Enter a valid email address');
    expect(testButton).toBeDisabled();

    fireEvent.input(fromInput, { target: { value: 'Pulse Alerts <alerts@example.com>' } });
    expect(fromInput).toHaveAttribute('aria-invalid', 'false');
    expect(screen.queryByRole('alert')).not.toBeInTheDocument();
    expect(testButton).not.toBeDisabled();
  });

  it('warns inline when a saved SMTP password needs re-entry after destination changes', () => {
    const [config, setConfig] = createSignal(
      makeConfig({
        server: 'smtp.example.com',
        port: 587,
        startTLS: true,
        tls: false,
        username: 'alerts@example.com',
        hasPassword: true,
        savedServer: 'smtp.example.com',
        savedPort: 587,
        savedStartTLS: true,
        savedTls: false,
      }),
    );
    render(() => (
      <EmailProviderSelect config={config()} onChange={setConfig} onTest={onTestMock} />
    ));

    const passwordInput = screen.getByLabelText('Password / API key');
    const serverInput = screen.getByLabelText('SMTP server');
    const testButton = screen.getByRole('button', { name: 'Send test email' });

    const hint = 'Leave blank to keep the saved password.';
    expect(passwordInput).toHaveAccessibleDescription(hint);
    expect(passwordInput).not.toHaveAttribute('placeholder');
    expect(passwordInput).toHaveAttribute('aria-invalid', 'false');
    expect(testButton).not.toBeDisabled();

    fireEvent.input(serverInput, { target: { value: 'smtp.new-relay.example' } });
    expect(passwordInput).toHaveAttribute('aria-invalid', 'true');
    expect(passwordInput).not.toHaveAttribute('placeholder');
    expect(passwordInput).toHaveAccessibleDescription(screen.getByRole('alert').textContent!);
    expect(screen.queryByText(hint)).toBeNull();
    expect(screen.getByRole('alert')).toHaveTextContent(
      'SMTP server changed. Enter the password again.',
    );
    expect(testButton).toBeDisabled();

    fireEvent.input(passwordInput, { target: { value: 'fresh-secret' } });
    expect(passwordInput).toHaveAttribute('aria-invalid', 'false');
    expect(passwordInput).not.toHaveAttribute('aria-describedby');
    expect(screen.queryByRole('alert')).not.toBeInTheDocument();
    expect(testButton).not.toBeDisabled();
  });

  it('flags invalid recipient lines without a split button and splits space-separated recipients', () => {
    const [config, setConfig] = createSignal(
      makeConfig({
        server: 'smtp.example.com',
        to: ['ops@example.com oncall@example.com'],
      }),
    );
    render(() => (
      <EmailProviderSelect config={config()} onChange={setConfig} onTest={onTestMock} />
    ));

    const recipientsInput = screen.getByLabelText('Recipients (one per line)');
    const testButton = screen.getByRole('button', { name: 'Send test email' });
    expect(recipientsInput).toHaveAttribute('aria-invalid', 'true');
    expect(testButton).toBeDisabled();
    fireEvent.click(screen.getByRole('button', { name: 'Split onto separate lines' }));
    expect(config().to).toEqual(['ops@example.com', 'oncall@example.com']);
    expect(testButton).not.toBeDisabled();

    fireEvent.input(recipientsInput, { target: { value: 'ops@example.com\nbad-address' } });
    expect(recipientsInput).toHaveAttribute('aria-invalid', 'true');
    expect(screen.getByRole('alert')).toHaveTextContent(
      'Recipient line 2 ("bad-address") is not a valid email address.',
    );
    expect(
      screen.queryByRole('button', { name: 'Split onto separate lines' }),
    ).not.toBeInTheDocument();
    expect(testButton).toBeDisabled();
  });

  it('keeps a saved provider selected and hides dead Reapply defaults while presets fail or load', async () => {
    getEmailProvidersMock
      .mockRejectedValueOnce(new Error('presets unavailable'))
      .mockResolvedValueOnce(mockProviders);

    render(() => (
      <EmailProviderSelect
        config={makeConfig({ provider: 'Gmail', server: 'smtp.gmail.com' })}
        onChange={onChangeMock}
        onTest={onTestMock}
      />
    ));

    const select = screen.getByRole('combobox', { name: 'Email provider' }) as HTMLSelectElement;
    expect(select.value).toBe('Gmail');
    expect(screen.queryByRole('button', { name: 'Reapply defaults' })).not.toBeInTheDocument();

    await waitFor(() => {
      expect(
        screen.getByText(
          'Could not load email provider presets. You can still configure SMTP manually.',
        ),
      ).toBeInTheDocument();
    });
    expect(select.value).toBe('Gmail');
    expect(screen.queryByRole('button', { name: 'Reapply defaults' })).not.toBeInTheDocument();

    fireEvent.click(screen.getByRole('button', { name: 'Retry' }));
    await waitFor(() => {
      expect(screen.getByText('Gmail (smtp.gmail.com:587)')).toBeInTheDocument();
    });
    expect(select.value).toBe('Gmail');
    expect(screen.getByRole('button', { name: 'Reapply defaults' })).toBeInTheDocument();
  });

  it('ignores late email provider preset responses after unmount', async () => {
    let rejectProviders!: (error: Error) => void;
    getEmailProvidersMock.mockReturnValueOnce(
      new Promise((_resolve, reject) => {
        rejectProviders = reject;
      }),
    );

    const { unmount } = render(() => (
      <EmailProviderSelect config={makeConfig()} onChange={onChangeMock} onTest={onTestMock} />
    ));

    unmount();
    rejectProviders(new Error('late unmount error'));
    await Promise.resolve();
    expect(logger.error).not.toHaveBeenCalled();
  });

  it('flags partial SMTP credentials inline and disables Send test email until completed', async () => {
    const [config, setConfig] = createSignal(
      makeConfig({ server: 'smtp.example.com', username: 'ops@example.com', password: '' }),
    );
    render(() => (
      <EmailProviderSelect config={config()} onChange={setConfig} onTest={onTestMock} />
    ));

    const usernameInput = screen.getByLabelText('Username');
    const passwordInput = screen.getByLabelText('Password / API key');
    const testButton = screen.getByRole('button', { name: 'Send test email' });

    expect(passwordInput).toHaveAttribute('aria-invalid', 'true');
    expect(screen.getByRole('alert')).toHaveTextContent(
      'Enter a password or API key for this SMTP username, or clear the username for an unauthenticated relay.',
    );
    expect(testButton).toBeDisabled();

    fireEvent.input(usernameInput, { target: { value: '' } });
    fireEvent.input(passwordInput, { target: { value: 'smtp-secret' } });
    expect(usernameInput).toHaveAttribute('aria-invalid', 'true');
    expect(passwordInput).toHaveAttribute('aria-invalid', 'false');
    expect(screen.getByRole('alert')).toHaveTextContent(
      'Enter an SMTP username when using a password, or clear the password for an unauthenticated relay.',
    );
    expect(testButton).toBeDisabled();

    fireEvent.input(usernameInput, { target: { value: 'ops@example.com' } });
    expect(usernameInput).toHaveAttribute('aria-invalid', 'false');
    expect(passwordInput).toHaveAttribute('aria-invalid', 'false');
    expect(screen.queryByRole('alert')).not.toBeInTheDocument();
    expect(testButton).not.toBeDisabled();
  });

  it('catches pasted email/path in SMTP server, URL in username, and missing Postmark API key', () => {
    const [config, setConfig] = createSignal(
      makeConfig({ server: 'alerts@gmail.com', from: 'alerts@example.com' }),
    );
    render(() => (
      <EmailProviderSelect config={config()} onChange={setConfig} onTest={onTestMock} />
    ));

    const serverInput = screen.getByLabelText('SMTP server');
    const usernameInput = screen.getByLabelText('Username');
    const passwordInput = screen.getByLabelText('Password / API key');
    const testButton = screen.getByRole('button', { name: 'Send test email' });

    expect(serverInput).toHaveAttribute('aria-invalid', 'true');
    expect(screen.getByRole('alert')).toHaveTextContent(
      'Enter the SMTP server hostname (for example, smtp.example.com), not an email address.',
    );
    expect(testButton).toBeDisabled();

    fireEvent.input(serverInput, { target: { value: 'smtp.example.com:587/relay' } });
    const fixButton = screen.getByRole('button', { name: 'Use smtp.example.com (port 587)' });
    fireEvent.click(fixButton);
    expect(serverInput).toHaveValue('smtp.example.com');
    expect(screen.queryByRole('alert')).not.toBeInTheDocument();
    expect(testButton).not.toBeDisabled();

    setConfig((current) => ({ ...current, provider: 'Postmark', username: '', password: '' }));
    expect(usernameInput).toHaveAttribute('placeholder', 'API token (optional)');
    expect(passwordInput).toHaveAttribute('aria-invalid', 'true');
    expect(screen.getByRole('alert')).toHaveTextContent(
      'Enter your provider API key to authenticate with this mail provider.',
    );
    expect(testButton).toBeDisabled();

    fireEvent.input(usernameInput, { target: { value: 'https://postmarkapp.com' } });
    expect(usernameInput).toHaveAttribute('aria-invalid', 'true');
    expect(screen.getByText('Enter your SMTP username or login, not a URL.')).toBeInTheDocument();

    fireEvent.input(usernameInput, { target: { value: '' } });
    fireEvent.input(passwordInput, { target: { value: 'pm-server-token' } });
    expect(screen.queryByRole('alert')).not.toBeInTheDocument();
    expect(testButton).not.toBeDisabled();
  });
});
