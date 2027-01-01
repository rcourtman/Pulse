import { MemoryRouter, Route } from '@solidjs/router';
import { cleanup, fireEvent, render, screen, waitFor } from '@solidjs/testing-library';
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest';

import { NotificationSetupDialog } from './NotificationSetupDialog';

const api = vi.hoisted(() => ({
  getHealth: vi.fn(),
  getEmailConfig: vi.fn(),
  getEmailProviders: vi.fn(),
  testWebhook: vi.fn(),
  testNotification: vi.fn(),
  createWebhook: vi.fn(),
  updateEmailConfig: vi.fn(),
}));
const activation = vi.hoisted(() => ({
  detection: true,
  delivering: false,
  activate: vi.fn(),
}));
const session = vi.hoisted(() => ({ allowed: true }));

vi.mock('@/api/notifications', () => ({ NotificationsAPI: api }));
vi.mock('@/stores/alertsActivation', () => ({
  useAlertsActivation: () => ({
    detectionEnabled: () => activation.detection,
    notificationDeliveryEnabled: () => activation.delivering,
    activate: activation.activate,
  }),
}));
vi.mock('@/stores/sessionSettingsCapabilities', () => ({
  sessionCanAccessAlertDestinations: () => session.allowed,
  sessionCanWriteAlertPolicy: () => session.allowed,
  sessionCanReadSystemSettings: () => session.allowed,
}));

const open = (openAlerts = 0) => {
  const onClose = vi.fn();
  render(() => (
    <MemoryRouter>
      <Route
        path="*"
        component={() => <NotificationSetupDialog openAlerts={openAlerts} onClose={onClose} />}
      />
    </MemoryRouter>
  ));
  return onClose;
};
const press = (name: string) => fireEvent.click(screen.getByRole('button', { name }));
const type = (label: string, value: string) =>
  fireEvent.input(screen.getByLabelText(label), { target: { value } });

describe('NotificationSetupDialog', () => {
  beforeEach(() => {
    vi.resetAllMocks();
    activation.detection = true;
    activation.delivering = false;
    session.allowed = true;
    api.getHealth.mockResolvedValue({ destinations: { available: true, enabledCount: 0 } });
    api.testWebhook.mockResolvedValue({ deliveryPaused: true });
    api.createWebhook.mockResolvedValue({ id: '1' });
    activation.activate.mockResolvedValue(true);
  });
  afterEach(cleanup);

  it('tests a place before saving it, then turns alerts on', async () => {
    open(2);
    press('ntfy');
    type('Topic', 'my-topic');
    press('Send a test');
    await screen.findByText(/Test sent/);
    expect(api.testWebhook.mock.calls[0][0]).toMatchObject({
      url: 'https://ntfy.sh/my-topic',
      service: 'ntfy',
      headers: { 'Content-Type': 'text/plain' },
    });
    expect(api.createWebhook).not.toHaveBeenCalled();

    press('It arrived');
    expect(screen.getByText(/2 problems are open now/)).toBeTruthy();
    fireEvent.click(screen.getByLabelText('Only critical ones'));
    press('Turn alerts on');
    await screen.findByText('Alerts are on');
    expect(api.createWebhook.mock.calls[0][0]).toMatchObject({
      enabled: true,
      minimumSeverity: 'critical',
    });
    expect(activation.activate).toHaveBeenCalledTimes(1);
  });

  it('does not send anything until every value is there', () => {
    open();
    press('Telegram');
    type('Bot token', '123:abc');
    press('Send a test');
    expect(screen.getByRole('alert')).toHaveTextContent('Fill in “Chat ID”.');
    expect(api.testWebhook).not.toHaveBeenCalled();
  });

  it('shows why a test failed and keeps what was typed', async () => {
    api.testWebhook.mockRejectedValue(new Error('404 Not Found'));
    open();
    press('Discord');
    type('Webhook link', 'https://discord.com/api/webhooks/1/abc');
    press('Send a test');
    await screen.findByText(/404 Not Found/);
    expect(screen.getByLabelText('Webhook link')).toHaveValue(
      'https://discord.com/api/webhooks/1/abc',
    );
    expect(screen.getByRole('button', { name: 'Skip the test' })).toBeTruthy();
  });

  it('does not verify a topic changed while the test was in flight', async () => {
    open();
    press('ntfy');
    type('Topic', 'on-call');
    press('Send a test');
    type('Topic', 'different-topic');
    await waitFor(() => expect(screen.getByRole('button', { name: /Send .*test/ })).toBeEnabled());
    expect(screen.queryByText(/Test sent/)).toBeNull();
    expect(screen.queryByRole('button', { name: 'It arrived' })).toBeNull();
    expect(screen.getByLabelText('Topic')).toHaveValue('different-topic');

    press('Send a test');
    await screen.findByText(/Test sent/);
    expect(api.testWebhook).toHaveBeenCalledTimes(2);
    expect(api.testWebhook.mock.calls[1][0].url).toBe('https://ntfy.sh/different-topic');
    expect(api.createWebhook).not.toHaveBeenCalled();
  });

  it('identifies a late refusal as belonging to the earlier settings', async () => {
    api.testWebhook.mockRejectedValueOnce(
      Object.assign(new Error('HTTP 400 from previous topic'), { failureClass: 'rejected' }),
    );
    open();
    press('ntfy');
    type('Topic', 'on-call');
    press('Send a test');
    type('Topic', 'different-topic');
    const result = await screen.findByTestId('destination-test-result');
    expect(result).toHaveTextContent('Settings changed since this test.');
    expect(result.querySelector('details pre')).toHaveTextContent('HTTP 400 from previous topic');
    expect(screen.getByLabelText('Topic')).toHaveValue('different-topic');
    expect(screen.queryByRole('button', { name: 'It arrived' })).toBeNull();
  });

  it('keeps a classified refusal in details beside the setup correction', async () => {
    api.testWebhook.mockRejectedValueOnce(
      Object.assign(new Error('Destination returned HTTP 400'), { failureClass: 'rejected' }),
    );
    open();
    press('Discord');
    type('Webhook link', 'https://discord.com/api/webhooks/1/abc');
    press('Send a test');
    const result = await screen.findByTestId('destination-test-result');
    expect(result).toHaveTextContent('Check the destination URL, message format and size limit.');
    expect(result.querySelector('details pre')).toHaveTextContent('Destination returned HTTP 400');
    expect(result.querySelectorAll('p')).toHaveLength(1);
  });

  it('brings read and save errors into focus and keeps the draft', async () => {
    activation.delivering = true;
    api.getEmailConfig.mockRejectedValueOnce(new Error('Unavailable'));
    api.getEmailProviders.mockResolvedValue([]);
    api.createWebhook
      .mockRejectedValueOnce(Object.assign(new Error('Check the topic.'), { status: 400 }))
      .mockRejectedValueOnce(new Error('No response'));
    open();
    press('Email');
    const read = await screen.findByText(/could not load the email settings/);
    await waitFor(() => expect(read).toHaveFocus());
    press('ntfy');
    type('Topic', 'my-topic');
    press('Skip the test');
    press('Save');
    const refused = await screen.findByText('Not saved. Check the topic.');
    await waitFor(() => expect(refused).toHaveFocus());
    press('Back');
    expect(screen.getByLabelText('Topic')).toHaveValue('my-topic');
    press('Skip the test');
    press('Save');
    const uncertain = await screen.findByText(/Check Notifications to avoid adding it twice/);
    await waitFor(() => expect(uncertain).toHaveFocus());
    expect(api.createWebhook).toHaveBeenCalledTimes(2);
  });

  it('does not add the place twice when only turning on failed', async () => {
    activation.activate.mockResolvedValueOnce(false);
    open();
    press('Gotify');
    type('Gotify address', 'https://gotify.example.com/');
    type('Application token', 'abc');
    press('Skip the test');
    press('Turn alerts on');
    const saved = await screen.findByText(/That is saved/);
    await waitFor(() => expect(saved).toHaveFocus());
    press('Turn alerts on');
    await screen.findByText('Alerts are on');
    expect(api.createWebhook).toHaveBeenCalledTimes(1);
    expect(api.createWebhook.mock.calls[0][0].url).toBe(
      'https://gotify.example.com/message?token=abc',
    );
  });

  it('turns on places that are already set up without adding another', async () => {
    api.getHealth.mockResolvedValue({ destinations: { available: true, enabledCount: 1 } });
    open();
    fireEvent.click(await screen.findByRole('button', { name: 'Use it' }));
    press('Turn alerts on');
    await screen.findByText('Alerts are on');
    expect(api.createWebhook).not.toHaveBeenCalled();
    expect(api.updateEmailConfig).not.toHaveBeenCalled();
  });

  it.each(['warning-only', 'all'])(
    'shows the saved email rule and saves %s without losing tags',
    async (choice) => {
      api.getEmailProviders.mockResolvedValue([]);
      api.getEmailConfig.mockResolvedValue({
        enabled: false,
        provider: '',
        server: 'smtp.example.com',
        port: 587,
        username: 'me',
        hasPassword: true,
        from: 'pulse@example.com',
        to: [],
        tls: false,
        startTLS: true,
        tagFilter: ['prod', 'west'],
        tagFilterMode: choice === 'all' ? 'any' : 'all',
        minimumSeverity: 'warning-only',
      });
      open();
      press('Email');
      await screen.findByLabelText('SMTP server');
      press('Skip the test');
      const match = choice === 'all' ? 'at least one' : 'all';
      const rule = `Pulse will only email you about alerts matching ${match} of these tags: prod, west.`;
      expect(screen.getByText(rule)).toBeVisible();
      expect(screen.getByLabelText('Warning alerts only')).toBeChecked();
      if (choice === 'all') fireEvent.click(screen.getByLabelText('All alerts'));
      press('Turn alerts on');
      await screen.findByText('Alerts are on');
      expect(screen.getByText(rule)).toBeVisible();
      expect(api.updateEmailConfig).toHaveBeenCalledTimes(1);
      expect(api.updateEmailConfig.mock.calls[0][0]).toMatchObject({
        enabled: true,
        server: 'smtp.example.com',
        tagFilter: ['prod', 'west'],
        tagFilterMode: choice === 'all' ? 'any' : 'all',
        minimumSeverity: choice,
      });
    },
  );

  it('offers nothing to change to someone who may not', () => {
    session.allowed = false;
    open();
    expect(screen.getByText(/Ask your Pulse administrator/)).toBeTruthy();
    expect(screen.queryByRole('button', { name: 'Discord' })).toBeNull();
    expect(api.getHealth).not.toHaveBeenCalled();
  });

  it('shows setup-accurate STARTTLS guidance for manual and preset email providers', async () => {
    api.getEmailProviders.mockResolvedValue([
      {
        name: 'Fastmail',
        smtpHost: 'smtp.fastmail.com',
        smtpPort: 587,
        tls: false,
        startTLS: true,
        instructions: 'Create an app password.',
      },
    ]);
    api.getEmailConfig.mockResolvedValue({
      enabled: false,
      provider: '',
      server: 'smtp.example.com',
      port: 587,
      username: 'me',
      hasPassword: true,
      from: 'Pulse Alerts <pulse@example.com>',
      to: [],
      tls: false,
      startTLS: true,
    });
    api.testNotification.mockRejectedValue(
      Object.assign(new Error('Test email failed.'), {
        detail: 'STARTTLS failed: 502 "5.5.1 Error: command not implemented"',
        failureClass: 'configuration',
      }),
    );

    open();
    press('Email');
    const fromInput = await screen.findByLabelText('Send from');
    expect(fromInput).toHaveAttribute('type', 'text');
    expect(fromInput).toHaveAttribute('inputmode', 'email');

    press('Send a test');
    const manualBanner = await screen.findByTestId('destination-test-result');
    expect(manualBanner).toHaveTextContent(
      'This mail server does not accept STARTTLS. Set Security to TLS/SSL if the server offers it.',
    );
    expect(manualBanner).not.toHaveTextContent('Show advanced options');

    fireEvent.change(screen.getByLabelText('Email provider'), { target: { value: 'Fastmail' } });
    type('Password / API key', 'app-password');
    press('Send a test');
    const presetBanner = await screen.findByTestId('destination-test-result');
    expect(presetBanner).toHaveTextContent(
      'This mail server does not accept STARTTLS. Choose Another mail server above and set Security to TLS/SSL if the server offers it.',
    );
    expect(presetBanner).not.toHaveTextContent('Show advanced options');
  });

  it('keeps the saved password hint and the setup error mutually exclusive', async () => {
    api.getEmailProviders.mockResolvedValue([]);
    api.getEmailConfig.mockResolvedValue({
      enabled: true,
      provider: '',
      server: 'smtp.example.com',
      port: 587,
      username: 'me',
      hasPassword: true,
      from: 'pulse@example.com',
      to: ['ops@example.com'],
      tls: false,
      startTLS: true,
    });
    open();
    press('Email');
    const input = await screen.findByLabelText('Password / API key');
    const hint = 'Leave blank to keep the saved password.';
    expect(input).toHaveAccessibleDescription(hint);
    type('SMTP port', '25');
    expect(input).not.toHaveAttribute('aria-describedby');
    expect(input).not.toHaveAttribute('placeholder');
    expect(screen.queryByText(hint)).toBeNull();

    for (const action of ['Send a test', 'Skip the test']) {
      screen.getByRole('button', { name: action }).focus();
      press(action);
      const warning = await screen.findByRole('alert');
      expect(warning).toHaveTextContent('SMTP port changed. Enter the password again.');
      await waitFor(() => expect(warning).toHaveFocus());
    }
    expect(api.testNotification).not.toHaveBeenCalled();
    type('SMTP port', '587');
    expect(screen.queryByRole('alert')).toBeNull();
    expect(input).toHaveAccessibleDescription(hint);
  });

  it('invalidates an in-flight email test immediately when Send to is edited', async () => {
    let finishTest!: () => void;
    api.getEmailProviders.mockResolvedValue([]);
    api.getEmailConfig.mockResolvedValue({
      enabled: false,
      provider: '',
      server: 'smtp.example.com',
      port: 587,
      username: 'me',
      hasPassword: true,
      from: 'pulse@example.com',
      to: ['ops@example.com'],
      tls: false,
      startTLS: true,
    });
    api.testNotification.mockReturnValueOnce(
      new Promise((resolve) => {
        finishTest = () => resolve({ deliveryPaused: true });
      }),
    );

    open();
    press('Email');
    const sendToInput = await screen.findByLabelText('Send to');
    expect(sendToInput).toHaveValue('ops@example.com');

    press('Send a test');
    fireEvent.input(sendToInput, { target: { value: 'ops@example.com, oncall@example.com, ' } });
    expect(sendToInput).toHaveValue('ops@example.com, oncall@example.com, ');

    finishTest();
    await waitFor(() => expect(screen.getByRole('button', { name: /Send .*test/ })).toBeEnabled());
    expect(screen.queryByText(/Test sent/)).toBeNull();
    expect(screen.queryByRole('button', { name: 'It arrived' })).toBeNull();

    api.testNotification.mockResolvedValueOnce({ deliveryPaused: true });
    press('Send a test');
    await screen.findByText(/Test sent/);
    expect(api.testNotification).toHaveBeenLastCalledWith(
      {
        type: 'email',
        config: expect.objectContaining({
          to: ['ops@example.com', 'oncall@example.com'],
        }),
      },
      { expectedOrgID: 'default', retry: false },
    );
  });

  it('clears fixed provider usernames when switching providers and blocks partial email credentials', async () => {
    api.getEmailProviders.mockResolvedValue([
      {
        name: 'SendGrid',
        smtpHost: 'smtp.sendgrid.net',
        smtpPort: 587,
        tls: false,
        startTLS: true,
        instructions: 'Use an API key.',
      },
      {
        name: 'Gmail',
        smtpHost: 'smtp.gmail.com',
        smtpPort: 587,
        tls: false,
        startTLS: true,
        instructions: 'Use an app password.',
      },
    ]);
    api.getEmailConfig.mockResolvedValue({
      enabled: false,
      provider: '',
      server: '',
      port: 587,
      username: '',
      hasPassword: false,
      from: 'pulse@example.com',
      to: [],
      tls: false,
      startTLS: true,
    });

    open();
    press('Email');
    const providerSelect = await screen.findByLabelText('Email provider');
    const usernameInput = screen.getByLabelText('Username');

    fireEvent.change(providerSelect, { target: { value: 'SendGrid' } });
    expect(usernameInput).toHaveValue('apikey');

    press('Send a test');
    expect(api.testNotification).not.toHaveBeenCalled();
    expect(
      screen.getByText('Enter your provider API key to authenticate with this mail provider.'),
    ).toBeVisible();

    fireEvent.change(providerSelect, { target: { value: 'Gmail' } });
    expect(usernameInput).toHaveValue('');
  });
});
