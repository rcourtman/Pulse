import { createRoot, createSignal } from 'solid-js';
import { useWebhookConfigState } from './useWebhookConfigState';
import { describe, it, expect, vi, beforeEach, afterEach } from 'vitest';
import { cleanup, fireEvent, render, screen, waitFor } from '@solidjs/testing-library';

// --- Mock setup (must be before component import) ---
const getWebhookTemplatesMock = vi.fn();

vi.mock('@/api/notifications', () => ({
  NotificationsAPI: {
    getWebhookTemplates: (...args: unknown[]) => getWebhookTemplatesMock(...args),
  },
}));

vi.mock('@/stores/notifications', () => ({
  notificationStore: { success: vi.fn() },
}));

vi.mock('@/utils/logger', () => ({
  logger: {
    debug: vi.fn(),
    error: vi.fn(),
    warn: vi.fn(),
  },
}));

import { WebhookConfig } from './WebhookConfig';
import { logger } from '@/utils/logger';
import type { Webhook, WebhookTemplate } from '@/api/notifications';

// --- Helpers ---

function makeWebhook(overrides: Partial<Webhook> = {}): Webhook {
  return {
    id: 'wh-1',
    name: 'Test Webhook',
    url: 'https://example.com/hook',
    method: 'POST',
    headers: { 'Content-Type': 'application/json' },
    enabled: true,
    service: 'generic',
    ...overrides,
  };
}

const discordTemplate: WebhookTemplate = {
  service: 'discord',
  label: 'Discord',
  mentionPlaceholder: '@everyone or <@USER_ID> or <@&ROLE_ID>',
  mentionHelp: 'Discord: Use @everyone, @here, <@USER_ID>, or <@&ROLE_ID>',
  name: 'Discord Webhook',
  description: 'Discord server webhook',
  urlPattern: 'https://discord.com/api/webhooks/...',
  method: 'POST',
  headers: { 'Content-Type': 'application/json' },
  payloadTemplate: '',
  instructions: 'Go to Server Settings → Integrations → Webhooks → New Webhook.',
};

const slackTemplate: WebhookTemplate = {
  service: 'slack',
  label: 'Slack',
  mentionPlaceholder: '@channel, @here, or <@USER_ID>',
  mentionHelp: 'Slack: Use @channel, @here, <@USER_ID>, or <!subteam^ID>',
  name: 'Slack Webhook',
  description: 'Slack incoming webhook',
  urlPattern: 'https://hooks.slack.com/services/...',
  method: 'POST',
  headers: { 'Content-Type': 'application/json' },
  payloadTemplate: '',
  instructions: 'Create an incoming webhook in your Slack workspace.',
};

const genericTemplate: WebhookTemplate = {
  service: 'generic',
  label: 'Generic',
  name: 'Generic Webhook',
  description: 'Custom webhook endpoint',
  urlPattern: 'https://example.com/webhook',
  method: 'POST',
  headers: { 'Content-Type': 'application/json' },
  payloadTemplate: '',
  instructions: '',
};

const pushoverTemplate: WebhookTemplate = {
  service: 'pushover',
  label: 'Pushover',
  name: 'Pushover',
  description: 'Mobile push notifications',
  urlPattern: 'https://api.pushover.net/1/messages.json',
  method: 'POST',
  headers: { 'Content-Type': 'application/json' },
  payloadTemplate: '',
  instructions: 'Create an application at https://pushover.net/apps',
};

const pagerdutyTemplate: WebhookTemplate = {
  service: 'pagerduty',
  label: 'PagerDuty',
  name: 'PagerDuty Events API v2',
  description: 'PagerDuty Events API v2',
  urlPattern: 'https://events.pagerduty.com/v2/enqueue',
  method: 'POST',
  headers: {
    'Content-Type': 'application/json',
    Accept: 'application/vnd.pagerduty+json;version=2',
  },
  payloadTemplate: '',
  instructions: "Add the key as a custom field named 'routing_key'",
};

const mockTemplates: WebhookTemplate[] = [
  genericTemplate,
  discordTemplate,
  slackTemplate,
  pushoverTemplate,
  pagerdutyTemplate,
];

// --- Tests ---
describe('WebhookConfig', () => {
  let onAddMock: ReturnType<typeof vi.fn<(...args: any[]) => any>>;
  let onUpdateMock: ReturnType<typeof vi.fn<(...args: any[]) => any>>;
  let onDeleteMock: ReturnType<typeof vi.fn<(...args: any[]) => any>>;
  let onTestMock: ReturnType<typeof vi.fn<(...args: any[]) => any>>;

  beforeEach(() => {
    onAddMock = vi.fn().mockResolvedValue(true);
    onUpdateMock = vi.fn().mockResolvedValue(true);
    onDeleteMock = vi.fn().mockResolvedValue(true);
    onTestMock = vi.fn();
    getWebhookTemplatesMock.mockReset();
    getWebhookTemplatesMock.mockResolvedValue(mockTemplates);
    vi.mocked(logger.debug).mockReset();
    vi.mocked(logger.error).mockReset();
    vi.mocked(logger.warn).mockReset();
  });

  afterEach(() => {
    cleanup();
  });

  // --- Rendering existing webhooks ---

  it('renders the "Add Webhook" button when no form is open', () => {
    render(() => (
      <WebhookConfig
        webhooks={[]}
        onAdd={onAddMock}
        onUpdate={onUpdateMock}
        onDelete={onDeleteMock}
        onTest={onTestMock}
      />
    ));

    expect(screen.getByText('+ Add Webhook')).toHaveClass('min-h-11', 'sm:min-h-0');
  });

  it('stacks webhook header fields and keeps form actions touch-sized on mobile', async () => {
    render(() => (
      <WebhookConfig
        webhooks={[]}
        onAdd={onAddMock}
        onUpdate={onUpdateMock}
        onDelete={onDeleteMock}
        onTest={onTestMock}
      />
    ));

    fireEvent.click(screen.getByText('+ Add Webhook'));

    const headerName = screen.getByLabelText('Custom header 1 name');
    const headerValue = screen.getByLabelText('Custom header 1 value');
    expect(headerName.parentElement).toHaveClass('flex-col', 'sm:flex-row');
    expect(headerName).toHaveClass('w-full');
    expect(headerValue).toHaveClass('w-full');
    expect(screen.getByRole('button', { name: 'Remove custom header 1' })).toHaveClass(
      'min-h-11',
      'sm:min-h-0',
    );
    expect(screen.getByRole('button', { name: 'Cancel' })).toHaveClass('min-h-11', 'sm:min-h-0');
  });

  it('renders webhook list with names, services, methods, and URLs', () => {
    const webhooks = [
      makeWebhook({
        id: 'wh-1',
        name: 'Discord Alert',
        service: 'discord',
        method: 'POST',
        url: 'https://discord.com/api/webhooks/123',
      }),
      makeWebhook({
        id: 'wh-2',
        name: 'Slack Alert',
        service: 'slack',
        method: 'PUT',
        url: 'https://hooks.slack.com/services/abc',
      }),
    ];

    render(() => (
      <WebhookConfig
        webhooks={webhooks}
        onAdd={onAddMock}
        onUpdate={onUpdateMock}
        onDelete={onDeleteMock}
        onTest={onTestMock}
      />
    ));

    expect(screen.getByText('Discord Alert')).toBeInTheDocument();
    expect(screen.getByText('Slack Alert')).toBeInTheDocument();
    expect(screen.getByText('Discord')).toBeInTheDocument();
    expect(screen.getByText('Slack')).toBeInTheDocument();
    expect(screen.getByText('POST')).toBeInTheDocument();
    expect(screen.getByText('PUT')).toBeInTheDocument();
    expect(screen.getByText('https://discord.com/api/webhooks/123')).toBeInTheDocument();
    expect(screen.getByText('https://hooks.slack.com/services/abc')).toBeInTheDocument();
  });

  it('renders and preserves webhook resource tag routing while editing', () => {
    const webhook = makeWebhook({
      id: 'wh-routed',
      tagFilter: ['customer:alpha', 'critical'],
      tagFilterMode: 'any',
    });

    render(() => (
      <WebhookConfig
        webhooks={[webhook]}
        onAdd={onAddMock}
        onUpdate={onUpdateMock}
        onDelete={onDeleteMock}
        onTest={onTestMock}
      />
    ));

    expect(screen.getByText('customer:alpha')).toBeInTheDocument();
    expect(screen.getByText('critical')).toBeInTheDocument();
    expect(screen.getByText('Match any')).toBeInTheDocument();

    fireEvent.click(screen.getByText('Edit'));
    expect(screen.getByRole('combobox', { name: 'Tag matching' })).toHaveValue('any');
    fireEvent.click(screen.getByText('Update Webhook'));

    expect(onUpdateMock).toHaveBeenCalledWith(
      expect.objectContaining({
        id: 'wh-routed',
        tagFilter: ['customer:alpha', 'critical'],
        tagFilterMode: 'any',
      }),
    );
  });

  it('shows enabled count summary', () => {
    const webhooks = [
      makeWebhook({ id: 'wh-1', enabled: true }),
      makeWebhook({ id: 'wh-2', enabled: false }),
      makeWebhook({ id: 'wh-3', enabled: true }),
    ];

    render(() => (
      <WebhookConfig
        webhooks={webhooks}
        onAdd={onAddMock}
        onUpdate={onUpdateMock}
        onDelete={onDeleteMock}
        onTest={onTestMock}
      />
    ));

    expect(screen.getByText(/2 of 3 webhooks/)).toBeInTheDocument();
  });

  it('shows "Enabled" for enabled webhooks and "Disabled" for disabled ones', () => {
    const webhooks = [
      makeWebhook({ id: 'wh-1', name: 'Active', enabled: true }),
      makeWebhook({ id: 'wh-2', name: 'Inactive', enabled: false }),
    ];

    render(() => (
      <WebhookConfig
        webhooks={webhooks}
        onAdd={onAddMock}
        onUpdate={onUpdateMock}
        onDelete={onDeleteMock}
        onTest={onTestMock}
      />
    ));

    expect(screen.getByText('Enabled')).toBeInTheDocument();
    expect(screen.getByText('Disabled')).toBeInTheDocument();
  });

  it('falls back to "Generic" for webhooks with no service', () => {
    const webhooks = [makeWebhook({ id: 'wh-1', service: undefined })];

    render(() => (
      <WebhookConfig
        webhooks={webhooks}
        onAdd={onAddMock}
        onUpdate={onUpdateMock}
        onDelete={onDeleteMock}
        onTest={onTestMock}
      />
    ));

    expect(screen.getByText('Generic')).toBeInTheDocument();
  });

  it('does not display internal webhook ID in the card', () => {
    const webhooks = [makeWebhook({ id: 'wh-1', name: 'Test Hook' })];

    render(() => (
      <WebhookConfig
        webhooks={webhooks}
        onAdd={onAddMock}
        onUpdate={onUpdateMock}
        onDelete={onDeleteMock}
        onTest={onTestMock}
      />
    ));

    expect(screen.queryByText('ID: wh-1')).not.toBeInTheDocument();
  });

  // --- Enable/Disable toggles ---

  it('toggles individual webhook enabled state', () => {
    const webhook = makeWebhook({ id: 'wh-1', enabled: true });

    render(() => (
      <WebhookConfig
        webhooks={[webhook]}
        onAdd={onAddMock}
        onUpdate={onUpdateMock}
        onDelete={onDeleteMock}
        onTest={onTestMock}
      />
    ));

    fireEvent.click(screen.getByText('Enabled'));

    expect(onUpdateMock).toHaveBeenCalledWith(
      expect.objectContaining({ id: 'wh-1', enabled: false }),
    );
  });

  it('"Enable All" awaits onUpdate for each webhook with enabled=true', async () => {
    const webhooks = [
      makeWebhook({ id: 'wh-1', enabled: false }),
      makeWebhook({ id: 'wh-2', enabled: false }),
    ];

    render(() => (
      <WebhookConfig
        webhooks={webhooks}
        onAdd={onAddMock}
        onUpdate={onUpdateMock}
        onDelete={onDeleteMock}
        onTest={onTestMock}
      />
    ));

    fireEvent.click(screen.getByText('Enable All'));

    await waitFor(() => expect(onUpdateMock).toHaveBeenCalledTimes(2));
    expect(onUpdateMock).toHaveBeenCalledWith(
      expect.objectContaining({ id: 'wh-1', enabled: true }),
    );
    expect(onUpdateMock).toHaveBeenCalledWith(
      expect.objectContaining({ id: 'wh-2', enabled: true }),
    );
  });

  it('"Disable All" awaits onUpdate for each webhook with enabled=false', async () => {
    const webhooks = [
      makeWebhook({ id: 'wh-1', enabled: true }),
      makeWebhook({ id: 'wh-2', enabled: true }),
    ];

    render(() => (
      <WebhookConfig
        webhooks={webhooks}
        onAdd={onAddMock}
        onUpdate={onUpdateMock}
        onDelete={onDeleteMock}
        onTest={onTestMock}
      />
    ));

    fireEvent.click(screen.getByText('Disable All'));

    await waitFor(() => expect(onUpdateMock).toHaveBeenCalledTimes(2));
    expect(onUpdateMock).toHaveBeenCalledWith(
      expect.objectContaining({ id: 'wh-1', enabled: false }),
    );
    expect(onUpdateMock).toHaveBeenCalledWith(
      expect.objectContaining({ id: 'wh-2', enabled: false }),
    );
  });

  it('"Enable All" is disabled when all webhooks are already enabled', () => {
    const webhooks = [
      makeWebhook({ id: 'wh-1', enabled: true }),
      makeWebhook({ id: 'wh-2', enabled: true }),
    ];

    render(() => (
      <WebhookConfig
        webhooks={webhooks}
        onAdd={onAddMock}
        onUpdate={onUpdateMock}
        onDelete={onDeleteMock}
        onTest={onTestMock}
      />
    ));

    const enableAllBtn = screen.getByText('Enable All');
    expect(enableAllBtn).toBeDisabled();
  });

  it('"Disable All" is disabled when no webhooks are enabled', () => {
    const webhooks = [
      makeWebhook({ id: 'wh-1', enabled: false }),
      makeWebhook({ id: 'wh-2', enabled: false }),
    ];

    render(() => (
      <WebhookConfig
        webhooks={webhooks}
        onAdd={onAddMock}
        onUpdate={onUpdateMock}
        onDelete={onDeleteMock}
        onTest={onTestMock}
      />
    ));

    const disableAllBtn = screen.getByText('Disable All');
    expect(disableAllBtn).toBeDisabled();
  });

  // --- Delete ---

  it('requires inline confirmation before calling onDelete and supports cancelling', () => {
    const webhooks = [makeWebhook({ id: 'wh-1', name: 'Ops Discord' })];

    render(() => (
      <WebhookConfig
        webhooks={webhooks}
        onAdd={onAddMock}
        onUpdate={onUpdateMock}
        onDelete={onDeleteMock}
        onTest={onTestMock}
      />
    ));

    fireEvent.click(screen.getByRole('button', { name: 'Delete Ops Discord' }));
    expect(onDeleteMock).not.toHaveBeenCalled();
    expect(screen.getByText('Delete "Ops Discord"?')).toBeInTheDocument();

    fireEvent.click(screen.getByRole('button', { name: 'Cancel delete Ops Discord' }));
    expect(onDeleteMock).not.toHaveBeenCalled();
    expect(screen.queryByText('Delete "Ops Discord"?')).not.toBeInTheDocument();

    fireEvent.click(screen.getByRole('button', { name: 'Delete Ops Discord' }));
    fireEvent.click(screen.getByRole('button', { name: 'Confirm delete Ops Discord' }));
    expect(onDeleteMock).toHaveBeenCalledWith('wh-1');
  });

  // --- Test button on existing webhook ---

  it('calls onTest with webhook id when Test button is clicked', () => {
    const webhooks = [makeWebhook({ id: 'wh-1', enabled: true })];

    render(() => (
      <WebhookConfig
        webhooks={webhooks}
        onAdd={onAddMock}
        onUpdate={onUpdateMock}
        onDelete={onDeleteMock}
        onTest={onTestMock}
      />
    ));

    fireEvent.click(screen.getByText('Test'));

    expect(onTestMock).toHaveBeenCalledWith('wh-1');
  });

  it('disables Test button when webhook is disabled', () => {
    const webhooks = [makeWebhook({ id: 'wh-1', enabled: false })];

    render(() => (
      <WebhookConfig
        webhooks={webhooks}
        onAdd={onAddMock}
        onUpdate={onUpdateMock}
        onDelete={onDeleteMock}
        onTest={onTestMock}
      />
    ));

    const testBtn = screen.getByText('Test');
    expect(testBtn).toBeDisabled();
  });

  it('shows "Testing…" and disables button when testing matches webhook id', () => {
    const webhooks = [makeWebhook({ id: 'wh-1', enabled: true })];

    render(() => (
      <WebhookConfig
        webhooks={webhooks}
        onAdd={onAddMock}
        onUpdate={onUpdateMock}
        onDelete={onDeleteMock}
        onTest={onTestMock}
        testing="wh-1"
      />
    ));

    const testBtn = screen.getByText('Testing…');
    expect(testBtn).toBeDisabled();
  });

  // --- Add webhook flow ---

  it('opens add form when "+ Add Webhook" is clicked', () => {
    render(() => (
      <WebhookConfig
        webhooks={[]}
        onAdd={onAddMock}
        onUpdate={onUpdateMock}
        onDelete={onDeleteMock}
        onTest={onTestMock}
      />
    ));

    fireEvent.click(screen.getByText('+ Add Webhook'));

    // Form elements should appear
    expect(screen.getByText('Service Type')).toBeInTheDocument();
    expect(screen.getByText('Name')).toBeInTheDocument();
    expect(screen.getByText('Webhook URL')).toBeInTheDocument();
    expect(screen.getByText('HTTP method')).toBeInTheDocument();
  });

  it('hides "+ Add Webhook" button when form is open', () => {
    render(() => (
      <WebhookConfig
        webhooks={[]}
        onAdd={onAddMock}
        onUpdate={onUpdateMock}
        onDelete={onDeleteMock}
        onTest={onTestMock}
      />
    ));

    fireEvent.click(screen.getByText('+ Add Webhook'));

    expect(screen.queryByText('+ Add Webhook')).not.toBeInTheDocument();
  });

  it('initializes with default Content-Type header when opening add form', () => {
    render(() => (
      <WebhookConfig
        webhooks={[]}
        onAdd={onAddMock}
        onUpdate={onUpdateMock}
        onDelete={onDeleteMock}
        onTest={onTestMock}
      />
    ));

    fireEvent.click(screen.getByText('+ Add Webhook'));

    // Check that the Content-Type header input is present
    const inputs = document.querySelectorAll('input[type="text"]');
    const headerKeyInput = Array.from(inputs).find(
      (el) => (el as HTMLInputElement).value === 'Content-Type',
    ) as HTMLInputElement;
    expect(headerKeyInput).toBeTruthy();
  });

  it('calls onAdd with form data when saving a new webhook', () => {
    render(() => (
      <WebhookConfig
        webhooks={[]}
        onAdd={onAddMock}
        onUpdate={onUpdateMock}
        onDelete={onDeleteMock}
        onTest={onTestMock}
      />
    ));

    fireEvent.click(screen.getByText('+ Add Webhook'));

    // Fill in name
    const nameInput = screen.getByPlaceholderText('My Webhook');
    fireEvent.input(nameInput, { target: { value: 'My New Webhook' } });

    // Fill in URL
    const urlInput = screen.getByPlaceholderText('https://example.com/webhook');
    fireEvent.input(urlInput, { target: { value: 'https://hooks.example.com/notify' } });

    // Save
    fireEvent.click(screen.getByText('Add Webhook'));

    expect(onAddMock).toHaveBeenCalledWith(
      expect.objectContaining({
        name: 'My New Webhook',
        url: 'https://hooks.example.com/notify',
        method: 'POST',
        enabled: true,
        service: 'generic',
      }),
    );
  });

  it('does not call onAdd when name or url is missing', () => {
    render(() => (
      <WebhookConfig
        webhooks={[]}
        onAdd={onAddMock}
        onUpdate={onUpdateMock}
        onDelete={onDeleteMock}
        onTest={onTestMock}
      />
    ));

    fireEvent.click(screen.getByText('+ Add Webhook'));

    // The "Add Webhook" save button should be disabled since name and url are empty
    const saveBtn = screen.getByText('Add Webhook');
    expect(saveBtn).toBeDisabled();

    // Click anyway to verify onAdd is never called
    fireEvent.click(saveBtn);
    expect(onAddMock).not.toHaveBeenCalled();
  });

  it('resets form and closes panel after adding a webhook', async () => {
    render(() => (
      <WebhookConfig
        webhooks={[]}
        onAdd={onAddMock}
        onUpdate={onUpdateMock}
        onDelete={onDeleteMock}
        onTest={onTestMock}
      />
    ));

    fireEvent.click(screen.getByText('+ Add Webhook'));

    const nameInput = screen.getByPlaceholderText('My Webhook');
    fireEvent.input(nameInput, { target: { value: 'Webhook X' } });

    const urlInput = screen.getByPlaceholderText('https://example.com/webhook');
    fireEvent.input(urlInput, { target: { value: 'https://example.com' } });

    fireEvent.click(screen.getByText('Add Webhook'));

    // Form closes only after the owner acknowledges the save.
    await waitFor(() => expect(screen.getByText('+ Add Webhook')).toHaveFocus());
    expect(screen.queryByText('Service Type')).not.toBeInTheDocument();
  });

  // --- Cancel form ---

  it('closes form when Cancel is clicked', () => {
    render(() => (
      <WebhookConfig
        webhooks={[]}
        onAdd={onAddMock}
        onUpdate={onUpdateMock}
        onDelete={onDeleteMock}
        onTest={onTestMock}
      />
    ));

    fireEvent.click(screen.getByText('+ Add Webhook'));
    expect(screen.getByText('Service Type')).toBeInTheDocument();

    fireEvent.click(screen.getByText('Cancel'));

    expect(screen.queryByText('Service Type')).not.toBeInTheDocument();
    expect(screen.getByText('+ Add Webhook')).toHaveFocus();
  });

  // --- Edit webhook flow ---

  it('brings the editor into focus and returns to the selected webhook on cancel', async () => {
    render(() => (
      <WebhookConfig
        webhooks={[
          makeWebhook({ id: 'one', name: 'First', service: 'discord' }),
          makeWebhook({ id: 'two', name: 'Second', service: 'slack' }),
        ]}
        onAdd={onAddMock}
        onUpdate={onUpdateMock}
        onDelete={onDeleteMock}
        onTest={onTestMock}
      />
    ));
    const edit = screen.getByRole('button', { name: 'Edit Second' });
    fireEvent.click(edit);
    const title = await screen.findByText('Setup Instructions');
    const service = screen.getByRole('button', { name: /Slack →/ });
    expect(service).toHaveFocus();
    expect(service).toHaveAccessibleDescription(/stops recovery messages for alerts already sent/);
    expect(title.closest('details')).not.toHaveAttribute('open');
    fireEvent.click(title);
    expect(title.closest('details')).toHaveAttribute('open');
    fireEvent.click(title);
    fireEvent.click(service);
    const choice = screen.getByText('Discord server webhook').closest('button')!;
    choice.focus();
    fireEvent.keyDown(choice, { key: 'Escape' });
    expect(service).toHaveFocus();
    expect(service).toHaveAttribute('aria-expanded', 'false');
    fireEvent.click(service);
    fireEvent.click(screen.getByText('Discord server webhook').closest('button')!);
    expect(service).toHaveFocus();
    expect(screen.getByText('Setup Instructions').closest('details')).toHaveAttribute('open');
    fireEvent.click(screen.getByText('Cancel'));
    expect(edit).toHaveFocus();
  });

  it('restores the save button with its error unless focus moved during the request', async () => {
    onUpdateMock.mockResolvedValue(false);
    render(() => (
      <>
        <WebhookConfig
          webhooks={[makeWebhook()]}
          onAdd={onAddMock}
          onUpdate={onUpdateMock}
          onDelete={onDeleteMock}
          onTest={onTestMock}
        />
        <button type="button">Another setting</button>
      </>
    ));
    fireEvent.click(screen.getByRole('button', { name: 'Edit Test Webhook' }));
    const submit = screen.getByRole('button', { name: 'Update Webhook' });
    const elsewhere = screen.getByRole('button', { name: 'Another setting' });
    submit.focus();
    fireEvent.click(submit);
    // jsdom does not blur a control when its fieldset is disabled.
    submit.blur();
    await waitFor(() => expect(submit).toHaveFocus());
    expect(submit).toHaveAccessibleDescription(/Could not confirm the save/);
    fireEvent.click(submit);
    expect(submit).not.toHaveAttribute('aria-describedby');
    elsewhere.focus();
    await waitFor(() => expect(submit).toHaveAccessibleDescription(/Could not confirm the save/));
    expect(elsewhere).toHaveFocus();
    expect(onUpdateMock).toHaveBeenCalledTimes(2);
  });

  it('returns to the same ID after saving replaces the list and the button', async () => {
    const [hooks, setHooks] = createSignal([makeWebhook({ name: 'Original' })]);
    render(() => (
      <WebhookConfig
        webhooks={hooks()}
        onAdd={onAddMock}
        onUpdate={(hook) => {
          setHooks([{ ...hook }]);
          return true;
        }}
        onDelete={onDeleteMock}
        onTest={onTestMock}
      />
    ));
    fireEvent.click(screen.getByRole('button', { name: 'Edit Original' }));
    fireEvent.input(screen.getByLabelText('Name'), { target: { value: 'Renamed' } });
    fireEvent.click(screen.getByText('Update Webhook'));
    await waitFor(() => expect(screen.getByRole('button', { name: 'Edit Renamed' })).toHaveFocus());
  });

  it('populates form with webhook data when Edit is clicked', () => {
    const webhook = makeWebhook({
      id: 'wh-edit',
      name: 'Edit Me',
      url: 'https://edit.example.com',
      method: 'PUT',
      service: 'discord',
      headers: { Authorization: 'Bearer token123' },
    });

    render(() => (
      <WebhookConfig
        webhooks={[webhook]}
        onAdd={onAddMock}
        onUpdate={onUpdateMock}
        onDelete={onDeleteMock}
        onTest={onTestMock}
      />
    ));

    fireEvent.click(screen.getByText('Edit'));

    // Check form is populated
    const nameInput = document.querySelector('input[type="text"]') as HTMLInputElement;
    expect(nameInput.value).toBe('Edit Me');

    const urlInput = document.querySelector('input[type="url"]') as HTMLInputElement;
    expect(urlInput.value).toBe('https://edit.example.com');
  });

  it('preserves warning severity when editing and saving a webhook', () => {
    const webhook = makeWebhook({ minimumSeverity: 'warning' });
    render(() => (
      <WebhookConfig
        webhooks={[webhook]}
        onAdd={onAddMock}
        onUpdate={onUpdateMock}
        onDelete={onDeleteMock}
        onTest={onTestMock}
      />
    ));
    fireEvent.click(screen.getByText('Edit'));
    fireEvent.click(screen.getByText('Update Webhook'));
    expect(onUpdateMock).toHaveBeenCalledWith(
      expect.objectContaining({ minimumSeverity: 'warning' }),
    );
  });

  it('shows, preserves and selects warning-only severity for a webhook (#2430)', () => {
    const webhook = makeWebhook({ minimumSeverity: 'warning-only' });
    render(() => (
      <WebhookConfig
        webhooks={[webhook]}
        onAdd={onAddMock}
        onUpdate={onUpdateMock}
        onDelete={onDeleteMock}
        onTest={onTestMock}
      />
    ));
    expect(screen.getByText('Warning alerts only')).toBeInTheDocument();
    fireEvent.click(screen.getByText('Edit'));
    const severity = screen.getByRole('combobox', { name: 'Minimum alert severity' });
    expect(severity).toHaveValue('warning-only');
    expect(
      screen.getByText('Leave blank for all resources at the selected severity.'),
    ).toBeInTheDocument();
    expect(severity).toHaveAccessibleDescription(
      'This excludes critical alerts. Recoveries use the same destinations as the original alert.',
    );
    fireEvent.change(severity, { target: { value: 'warning' } });
    expect(severity).toHaveAccessibleDescription(
      'Recoveries use the same destinations as the original alert.',
    );
    fireEvent.change(severity, { target: { value: 'warning-only' } });
    expect(severity).toHaveAccessibleDescription(
      'This excludes critical alerts. Recoveries use the same destinations as the original alert.',
    );
    expect(severity).toHaveValue('warning-only');
    fireEvent.click(screen.getByText('Update Webhook'));
    expect(onUpdateMock).toHaveBeenLastCalledWith(
      expect.objectContaining({ minimumSeverity: 'warning-only' }),
    );
  });

  it('calls onUpdate with updated data when saving an edited webhook', () => {
    const webhook = makeWebhook({
      id: 'wh-edit',
      name: 'Original',
      url: 'https://original.example.com',
      headers: { 'Content-Type': 'application/json' },
    });

    render(() => (
      <WebhookConfig
        webhooks={[webhook]}
        onAdd={onAddMock}
        onUpdate={onUpdateMock}
        onDelete={onDeleteMock}
        onTest={onTestMock}
      />
    ));

    fireEvent.click(screen.getByText('Edit'));

    // Change name
    const nameInput = document.querySelector('input[type="text"]') as HTMLInputElement;
    fireEvent.input(nameInput, { target: { value: 'Updated Name' } });

    // Save
    fireEvent.click(screen.getByText('Update Webhook'));

    expect(onUpdateMock).toHaveBeenCalledWith(
      expect.objectContaining({
        id: 'wh-edit',
        name: 'Updated Name',
      }),
    );
    // Should not call onAdd
    expect(onAddMock).not.toHaveBeenCalled();
  });

  it('shows "Update Webhook" button label when editing', () => {
    const webhook = makeWebhook({ id: 'wh-edit', name: 'Editable' });

    render(() => (
      <WebhookConfig
        webhooks={[webhook]}
        onAdd={onAddMock}
        onUpdate={onUpdateMock}
        onDelete={onDeleteMock}
        onTest={onTestMock}
      />
    ));

    fireEvent.click(screen.getByText('Edit'));

    expect(screen.getByText('Update Webhook')).toBeInTheDocument();
  });

  // --- Service selection ---

  it('opens a new webhook on the service choice and toggles it from the service button', async () => {
    render(() => (
      <WebhookConfig
        webhooks={[]}
        onAdd={onAddMock}
        onUpdate={onUpdateMock}
        onDelete={onDeleteMock}
        onTest={onTestMock}
      />
    ));

    fireEvent.click(screen.getByText('+ Add Webhook'));

    // Adding starts on the service choice, not the generic JSON form.
    await waitFor(() => {
      expect(screen.getByText('Discord')).toBeInTheDocument();
    });
    expect(screen.getByText('Slack')).toBeInTheDocument();
    expect(screen.getByText('Pushover')).toBeInTheDocument();

    fireEvent.click(screen.getByText(/Generic →/));
    expect(screen.queryByText('Discord')).toBeNull();

    fireEvent.click(screen.getByText(/Generic →/));
    expect(screen.getByText('Discord')).toBeInTheDocument();
  });

  it('applies template settings when selecting a service', async () => {
    render(() => (
      <WebhookConfig
        webhooks={[]}
        onAdd={onAddMock}
        onUpdate={onUpdateMock}
        onDelete={onDeleteMock}
        onTest={onTestMock}
      />
    ));

    fireEvent.click(screen.getByText('+ Add Webhook'));

    // Wait for templates to load by checking a UI effect: the name placeholder
    // changes from fallback "My Webhook" to the generic template name
    await waitFor(() => {
      expect(screen.getByPlaceholderText('Generic Webhook')).toBeInTheDocument();
    });

    // Open service dropdown
    // The service choice is already open on a new webhook.

    await waitFor(() => {
      expect(screen.getByText('Discord')).toBeInTheDocument();
    });

    // Select Discord
    const discordBtn = screen.getByText('Discord server webhook').closest('button')!;
    fireEvent.click(discordBtn);

    // Dropdown should close
    expect(screen.queryByText('Discord server webhook')).not.toBeInTheDocument();

    // Service should be updated in the button
    expect(screen.getByText(/Discord →/)).toBeInTheDocument();

    // Verify template method is applied — the select should now show POST (Discord template method)
    const methodSelect = screen.getByRole('combobox', { name: 'HTTP method' }) as HTMLSelectElement;
    expect(methodSelect.value).toBe('POST');

    // Verify template name was applied to form since name was empty
    const nameField = screen.getByPlaceholderText('Discord Webhook') as HTMLInputElement;
    expect(nameField.value).toBe('Discord Webhook');
  });

  it('shows setup instructions when a template with instructions is selected', async () => {
    render(() => (
      <WebhookConfig
        webhooks={[]}
        onAdd={onAddMock}
        onUpdate={onUpdateMock}
        onDelete={onDeleteMock}
        onTest={onTestMock}
      />
    ));

    fireEvent.click(screen.getByText('+ Add Webhook'));

    // Wait for templates to be in state
    await waitFor(() => {
      expect(screen.getByPlaceholderText('Generic Webhook')).toBeInTheDocument();
    });

    // The service choice is already open on a new webhook.

    await waitFor(() => {
      expect(screen.getByText('Discord')).toBeInTheDocument();
    });

    const discordBtn = screen.getByText('Discord server webhook').closest('button')!;
    fireEvent.click(discordBtn);

    expect(screen.getByText('Setup Instructions').closest('details')).toHaveAttribute('open');
    expect(screen.getByText(/Integrations → Webhooks/)).toBeInTheDocument();
  });

  // --- Mention field visibility ---

  it('shows mention field for discord service', async () => {
    render(() => (
      <WebhookConfig
        webhooks={[]}
        onAdd={onAddMock}
        onUpdate={onUpdateMock}
        onDelete={onDeleteMock}
        onTest={onTestMock}
      />
    ));

    fireEvent.click(screen.getByText('+ Add Webhook'));

    // Wait for templates to be in state
    await waitFor(() => {
      expect(screen.getByPlaceholderText('Generic Webhook')).toBeInTheDocument();
    });

    // Open service dropdown and select Discord
    // The service choice is already open on a new webhook.

    await waitFor(() => {
      expect(screen.getByText('Discord')).toBeInTheDocument();
    });

    const discordBtn = screen.getByText('Discord server webhook').closest('button')!;
    fireEvent.click(discordBtn);

    expect(screen.getByText('Mention')).toBeInTheDocument();
    expect(screen.getByPlaceholderText(/@everyone or/)).toBeInTheDocument();
  });

  it('does not show mention field for generic service', () => {
    render(() => (
      <WebhookConfig
        webhooks={[]}
        onAdd={onAddMock}
        onUpdate={onUpdateMock}
        onDelete={onDeleteMock}
        onTest={onTestMock}
      />
    ));

    fireEvent.click(screen.getByText('+ Add Webhook'));

    // Generic is default, should not show mention
    expect(screen.queryByText('Mention')).not.toBeInTheDocument();
  });

  // --- Custom payload template ---

  it('keeps optional JSON and header examples out of default webhook setup', () => {
    render(() => (
      <WebhookConfig
        webhooks={[]}
        onAdd={onAddMock}
        onUpdate={onUpdateMock}
        onDelete={onDeleteMock}
        onTest={onTestMock}
      />
    ));

    fireEvent.click(screen.getByText('+ Add Webhook'));

    const input = screen.getByLabelText(/Custom payload template/);
    const format = screen.getByText('Message format');
    expect(format).toHaveTextContent('Default JSON');
    expect(input).not.toBeVisible();
    expect(screen.getByText(/Put \| jsonString after every text variable/)).not.toBeVisible();
    expect(screen.getByRole('button', { name: '+ Add header' })).toBeVisible();
    expect(screen.getByRole('button', { name: '+ Add custom field' })).toBeVisible();
    expect(screen.queryByText(/X-Auth-Token/)).toBeNull();
    fireEvent.click(screen.getByRole('button', { name: '+ Add header' }));
    expect(screen.getByText(/X-Auth-Token/)).toBeVisible();
    fireEvent.click(screen.getByRole('button', { name: 'Remove custom header 2' }));
    expect(screen.queryByText(/X-Auth-Token/)).toBeNull();

    const url = screen.getByLabelText('Webhook URL');
    expect(screen.queryByText(/urlquery/)).toBeNull();
    fireEvent.input(url, { target: { value: 'https://test.invalid/?q={{urlquery .Message}}' } });
    expect(screen.getByText(/urlquery/)).toBeVisible();
    expect(url.getAttribute('aria-describedby')).toContain('alert-webhook-url-help');
    fireEvent.input(url, { target: { value: 'https://test.invalid' } });
    expect(screen.queryByText(/urlquery/)).toBeNull();
    expect(url.getAttribute('aria-describedby') || '').not.toContain('alert-webhook-url-help');

    expect(screen.queryByText(/CustomFields\.<name>/)).toBeNull();

    fireEvent.click(format);
    expect(input).toBeVisible();
    expect(screen.getByText(/Put \| jsonString after every text variable/)).toBeVisible();
    fireEvent.input(input, { target: { value: '{"broken":' } });
    fireEvent.click(format);
    expect(input).not.toBeVisible();
    expect(screen.getByText(/Custom payload template must be valid JSON/)).toBeVisible();

    fireEvent.click(format);
    fireEvent.input(input, { target: { value: '{"text":"hello"}' } });
    expect(format).toHaveTextContent('Custom JSON');
    fireEvent.input(input, { target: { value: '' } });
    expect(input).toBeVisible();
    expect(format).toHaveTextContent('Default JSON');
    fireEvent.click(screen.getByRole('button', { name: '+ Add custom field' }));
    expect(screen.getByText(/CustomFields\.<name>/)).toBeVisible();
  });

  it('hides payload template when non-generic service is selected', async () => {
    render(() => (
      <WebhookConfig
        webhooks={[]}
        onAdd={onAddMock}
        onUpdate={onUpdateMock}
        onDelete={onDeleteMock}
        onTest={onTestMock}
      />
    ));

    fireEvent.click(screen.getByText('+ Add Webhook'));

    // Wait for templates to be in state
    await waitFor(() => {
      expect(screen.getByPlaceholderText('Generic Webhook')).toBeInTheDocument();
    });

    // Initially shows for generic
    expect(screen.getByText(/Custom payload template/)).toBeInTheDocument();

    // Switch to Discord
    // The service choice is already open on a new webhook.

    await waitFor(() => {
      expect(screen.getByText('Discord')).toBeInTheDocument();
    });

    const discordBtn = screen.getByText('Discord server webhook').closest('button')!;
    fireEvent.click(discordBtn);

    // Should be hidden now
    expect(screen.queryByText(/Custom payload template/)).not.toBeInTheDocument();
  });

  // --- Header management ---

  it('adds a custom header when "+ Add header" is clicked', () => {
    render(() => (
      <WebhookConfig
        webhooks={[]}
        onAdd={onAddMock}
        onUpdate={onUpdateMock}
        onDelete={onDeleteMock}
        onTest={onTestMock}
      />
    ));

    fireEvent.click(screen.getByText('+ Add Webhook'));

    // Initially has one header (Content-Type)
    const removeButtons = screen.getAllByText('Remove');
    const initialCount = removeButtons.length;

    fireEvent.click(screen.getByText('+ Add header'));

    // Should have one more Remove button
    expect(screen.getAllByText('Remove').length).toBe(initialCount + 1);
  });

  it('removes a header when Remove is clicked', () => {
    render(() => (
      <WebhookConfig
        webhooks={[]}
        onAdd={onAddMock}
        onUpdate={onUpdateMock}
        onDelete={onDeleteMock}
        onTest={onTestMock}
      />
    ));

    fireEvent.click(screen.getByText('+ Add Webhook'));

    // Add an extra header so there are two Remove buttons
    fireEvent.click(screen.getByText('+ Add header'));
    const removeButtons = screen.getAllByText('Remove');
    expect(removeButtons.length).toBe(2);

    // Click Remove on the first header
    fireEvent.click(removeButtons[0]);

    // Should have one fewer Remove button
    expect(screen.getAllByText('Remove').length).toBe(1);
  });

  // --- HTTP method ---

  it('allows changing HTTP method', () => {
    render(() => (
      <WebhookConfig
        webhooks={[]}
        onAdd={onAddMock}
        onUpdate={onUpdateMock}
        onDelete={onDeleteMock}
        onTest={onTestMock}
      />
    ));

    fireEvent.click(screen.getByText('+ Add Webhook'));

    const methodSelect = screen.getByRole('combobox', { name: 'HTTP method' }) as HTMLSelectElement;
    expect(methodSelect.value).toBe('POST');

    fireEvent.change(methodSelect, { target: { value: 'PUT' } });
    expect(methodSelect.value).toBe('PUT');
  });

  // --- Enable checkbox ---

  it('toggles enabled checkbox in the form', () => {
    render(() => (
      <WebhookConfig
        webhooks={[]}
        onAdd={onAddMock}
        onUpdate={onUpdateMock}
        onDelete={onDeleteMock}
        onTest={onTestMock}
      />
    ));

    fireEvent.click(screen.getByText('+ Add Webhook'));

    const enableCheckbox = screen.getByRole('checkbox') as HTMLInputElement;
    expect(enableCheckbox.checked).toBe(true);

    fireEvent.change(enableCheckbox, { target: { checked: false } });
    expect(enableCheckbox.checked).toBe(false);
  });

  // --- Test from form ---

  it('shows Test button in form only when name and url are filled', () => {
    render(() => (
      <WebhookConfig
        webhooks={[]}
        onAdd={onAddMock}
        onUpdate={onUpdateMock}
        onDelete={onDeleteMock}
        onTest={onTestMock}
      />
    ));

    fireEvent.click(screen.getByText('+ Add Webhook'));

    // No Test button initially (name and url empty)
    // The save button says "Add Webhook" and there should be no "Test" button (form test button)
    const buttons = screen.getAllByRole('button');
    const testBtns = buttons.filter((b) => b.textContent === 'Test');
    expect(testBtns.length).toBe(0);

    // Fill name and url
    const nameInput = screen.getByPlaceholderText('My Webhook');
    fireEvent.input(nameInput, { target: { value: 'Test WH' } });

    const urlInput = screen.getByPlaceholderText('https://example.com/webhook');
    fireEvent.input(urlInput, { target: { value: 'https://test.com' } });

    // Now the Test button should appear
    const formTestBtn = screen.getByText('Test');
    expect(formTestBtn).toBeInTheDocument();
  });

  it('calls onTest with temp id and form data when form Test button is clicked', () => {
    render(() => (
      <WebhookConfig
        webhooks={[]}
        onAdd={onAddMock}
        onUpdate={onUpdateMock}
        onDelete={onDeleteMock}
        onTest={onTestMock}
      />
    ));

    fireEvent.click(screen.getByText('+ Add Webhook'));

    const nameInput = screen.getByPlaceholderText('My Webhook');
    fireEvent.input(nameInput, { target: { value: 'Form Test' } });

    const urlInput = screen.getByPlaceholderText('https://example.com/webhook');
    fireEvent.input(urlInput, { target: { value: 'https://form-test.com' } });

    fireEvent.click(screen.getByText('Test'));

    expect(onTestMock).toHaveBeenCalledWith(
      'temp-new-webhook',
      expect.objectContaining({
        name: 'Form Test',
        url: 'https://form-test.com',
      }),
    );
  });

  it('shows "Testing..." in form when testing matches temp id', () => {
    render(() => (
      <WebhookConfig
        webhooks={[]}
        onAdd={onAddMock}
        onUpdate={onUpdateMock}
        onDelete={onDeleteMock}
        onTest={onTestMock}
        testing="temp-new-webhook"
      />
    ));

    fireEvent.click(screen.getByText('+ Add Webhook'));

    const nameInput = screen.getByPlaceholderText('My Webhook');
    fireEvent.input(nameInput, { target: { value: 'Form Test' } });

    const urlInput = screen.getByPlaceholderText('https://example.com/webhook');
    fireEvent.input(urlInput, { target: { value: 'https://form-test.com' } });

    expect(screen.getByText('Testing...')).toBeInTheDocument();
  });

  // --- Template loading error ---

  it('handles template loading error gracefully', async () => {
    getWebhookTemplatesMock.mockRejectedValue(new Error('Network error'));
    const { logger } = await import('@/utils/logger');

    render(() => (
      <WebhookConfig
        webhooks={[]}
        onAdd={onAddMock}
        onUpdate={onUpdateMock}
        onDelete={onDeleteMock}
        onTest={onTestMock}
      />
    ));

    await waitFor(() => {
      expect(logger.error).toHaveBeenCalledWith(
        'Failed to load webhook templates:',
        expect.any(Error),
      );
    });

    // Component should still render and work
    expect(screen.getByText('+ Add Webhook')).toBeInTheDocument();
  });

  // --- Service name mapping ---

  it('displays correct service names for all known services', () => {
    const services = [
      { service: 'discord', expected: 'Discord' },
      { service: 'slack', expected: 'Slack' },
      { service: 'teams', expected: 'Microsoft Teams' },
      { service: 'pagerduty', expected: 'PagerDuty' },
      { service: 'telegram', expected: 'Telegram' },
      { service: 'gotify', expected: 'Gotify' },
      { service: 'ntfy', expected: 'ntfy' },
      { service: 'halopsa', expected: 'HaloPSA' },
      { service: 'connectwise', expected: 'ConnectWise PSA' },
    ];

    for (const { service, expected } of services) {
      cleanup();
      const webhooks = [makeWebhook({ id: `wh-${service}`, service, name: `${expected} Hook` })];
      render(() => (
        <WebhookConfig
          webhooks={webhooks}
          onAdd={onAddMock}
          onUpdate={onUpdateMock}
          onDelete={onDeleteMock}
          onTest={onTestMock}
        />
      ));
      expect(screen.getByText(expected)).toBeInTheDocument();
    }
  });

  it('falls back to raw service string for unknown services', () => {
    const webhooks = [makeWebhook({ id: 'wh-custom', service: 'custom-svc' })];

    render(() => (
      <WebhookConfig
        webhooks={webhooks}
        onAdd={onAddMock}
        onUpdate={onUpdateMock}
        onDelete={onDeleteMock}
        onTest={onTestMock}
      />
    ));

    expect(screen.getByText('custom-svc')).toBeInTheDocument();
  });

  // --- Custom fields for pushover ---

  it('shows preset custom fields when editing a pushover webhook', () => {
    const webhook = makeWebhook({
      id: 'wh-push',
      service: 'pushover',
      customFields: { app_token: 'my-app-token', user_token: 'my-user-key' },
    });

    render(() => (
      <WebhookConfig
        webhooks={[webhook]}
        onAdd={onAddMock}
        onUpdate={onUpdateMock}
        onDelete={onDeleteMock}
        onTest={onTestMock}
      />
    ));

    fireEvent.click(screen.getByText('Edit'));

    // Preset labels should be shown
    expect(screen.getByText('Application Token')).toBeInTheDocument();
    expect(screen.getByText('User Key')).toBeInTheDocument();

    // Values should be populated
    const inputs = document.querySelectorAll('input[type="text"]');
    const tokenInput = Array.from(inputs).find(
      (el) => (el as HTMLInputElement).value === 'my-app-token',
    );
    expect(tokenInput).toBeTruthy();
    expect(screen.getByDisplayValue('my-app-token')).toBeInTheDocument();
    expect(screen.getByDisplayValue('my-user-key')).toBeInTheDocument();
  });

  it('shows shared pushover custom fields when creating a webhook', async () => {
    render(() => (
      <WebhookConfig
        webhooks={[]}
        onAdd={onAddMock}
        onUpdate={onUpdateMock}
        onDelete={onDeleteMock}
        onTest={onTestMock}
      />
    ));

    fireEvent.click(screen.getByText('+ Add Webhook'));

    await waitFor(() => {
      expect(screen.getByPlaceholderText('Generic Webhook')).toBeInTheDocument();
    });

    // The service choice is already open on a new webhook.
    await waitFor(() => {
      expect(screen.getByText('Pushover')).toBeInTheDocument();
    });
    fireEvent.click(screen.getByText('Pushover').closest('button')!);

    expect(screen.getByText('Application Token')).toBeInTheDocument();
    expect(screen.getByText('User Key')).toBeInTheDocument();
    expect(screen.getAllByText('(required)')).toHaveLength(2);
  });

  it('blocks saving or testing Pushover webhooks until required custom fields are filled and rejects whitespace-only name/URL', async () => {
    render(() => (
      <WebhookConfig
        webhooks={[]}
        onAdd={onAddMock}
        onUpdate={onUpdateMock}
        onDelete={onDeleteMock}
        onTest={onTestMock}
      />
    ));

    fireEvent.click(screen.getByRole('button', { name: '+ Add Webhook' }));
    await waitFor(() => expect(screen.getByText('Pushover')).toBeInTheDocument());
    fireEvent.click(screen.getByText('Pushover').closest('button')!);

    fireEvent.input(screen.getByLabelText('Name'), { target: { value: '   ' } });
    fireEvent.input(screen.getByLabelText('Webhook URL'), { target: { value: '   ' } });
    expect(screen.getByRole('button', { name: 'Add Webhook' })).toBeDisabled();

    fireEvent.input(screen.getByLabelText('Name'), { target: { value: 'Pager Pushover' } });
    fireEvent.input(screen.getByLabelText('Webhook URL'), {
      target: { value: 'https://api.pushover.net/1/messages.json' },
    });
    expect(
      screen.getByText('Enter Application Token and User Key to save or test.'),
    ).toBeInTheDocument();
    expect(screen.getByRole('button', { name: 'Add Webhook' })).toBeDisabled();
    expect(screen.getByRole('button', { name: 'Test' })).toBeDisabled();

    fireEvent.input(screen.getByLabelText('Application Token value'), {
      target: { value: 'app-tok' },
    });
    fireEvent.input(screen.getByLabelText('User Key value'), {
      target: { value: 'usr-key' },
    });
    expect(screen.getByRole('button', { name: 'Add Webhook' })).toBeEnabled();
    expect(screen.getByRole('button', { name: 'Test' })).toBeEnabled();
  });

  it('shows required PagerDuty routing_key custom field, validates it, and omits Pushover help', async () => {
    render(() => (
      <WebhookConfig
        webhooks={[]}
        onAdd={onAddMock}
        onUpdate={onUpdateMock}
        onDelete={onDeleteMock}
        onTest={onTestMock}
      />
    ));

    fireEvent.click(screen.getByRole('button', { name: '+ Add Webhook' }));
    await waitFor(() => expect(screen.getByText('PagerDuty')).toBeInTheDocument());
    fireEvent.click(screen.getByText('PagerDuty').closest('button')!);

    expect(screen.getByText('Integration Key')).toBeInTheDocument();
    expect(
      screen.getByText('PagerDuty Events API v2 requires your Integration Key as routing_key.'),
    ).toBeInTheDocument();
    expect(screen.queryByText(/Need Pushover\?/)).not.toBeInTheDocument();

    fireEvent.input(screen.getByLabelText('Name'), { target: { value: 'Ops PagerDuty' } });
    fireEvent.input(screen.getByLabelText('Webhook URL'), {
      target: { value: 'https://events.pagerduty.com/v2/enqueue' },
    });
    expect(screen.getByText('Enter Integration Key to save or test.')).toBeInTheDocument();
    expect(screen.getByRole('button', { name: 'Add Webhook' })).toBeDisabled();
    expect(screen.getByRole('button', { name: 'Test' })).toBeDisabled();

    fireEvent.input(screen.getByLabelText('Integration Key value'), {
      target: { value: 'pd-routing-key-123' },
    });
    expect(screen.getByRole('button', { name: 'Add Webhook' })).toBeEnabled();
    expect(screen.getByRole('button', { name: 'Test' })).toBeEnabled();

    fireEvent.click(screen.getByRole('button', { name: 'Add Webhook' }));
    await waitFor(() =>
      expect(onAddMock).toHaveBeenCalledWith(
        expect.objectContaining({
          service: 'pagerduty',
          customFields: { routing_key: 'pd-routing-key-123' },
        }),
      ),
    );
  });

  it('keeps legacy PagerDuty webhooks with header routing_key saveable', async () => {
    const legacyPagerDuty = makeWebhook({
      id: 'wh-pd-legacy',
      name: 'Legacy PagerDuty',
      service: 'pagerduty',
      url: 'https://events.pagerduty.com/v2/enqueue',
      headers: {
        'Content-Type': 'application/json',
        routing_key: 'legacy-header-key',
      },
      customFields: {},
    });

    render(() => (
      <WebhookConfig
        webhooks={[legacyPagerDuty]}
        onAdd={onAddMock}
        onUpdate={onUpdateMock}
        onDelete={onDeleteMock}
        onTest={onTestMock}
      />
    ));

    fireEvent.click(screen.getByRole('button', { name: 'Edit Legacy PagerDuty' }));
    expect(screen.queryByText('Enter Integration Key to save or test.')).not.toBeInTheDocument();
    expect(screen.getByRole('button', { name: 'Update Webhook' })).toBeEnabled();
  });

  it('allows adding custom fields on a new Generic webhook and clears empty presets when switching services', async () => {
    render(() => (
      <WebhookConfig
        webhooks={[]}
        onAdd={onAddMock}
        onUpdate={onUpdateMock}
        onDelete={onDeleteMock}
        onTest={onTestMock}
      />
    ));

    fireEvent.click(screen.getByRole('button', { name: '+ Add Webhook' }));
    await waitFor(() => expect(screen.getByText('Pushover')).toBeInTheDocument());

    // Generic offers custom fields before any have been added.
    expect(screen.getByRole('button', { name: '+ Add custom field' })).toBeInTheDocument();
    expect(screen.queryByText(/Need Pushover\?/)).not.toBeInTheDocument();

    // Selecting Pushover and then switching to Discord must not leak untouched blank Pushover fields.
    fireEvent.click(screen.getByText('Pushover').closest('button')!);
    expect(screen.getByLabelText('Application Token value')).toBeInTheDocument();
    fireEvent.click(screen.getByRole('button', { name: /Pushover/ }));
    fireEvent.click(screen.getByText('Discord').closest('button')!);
    expect(screen.queryByText('Custom fields')).not.toBeInTheDocument();

    // Switching back to Generic allows adding a custom field and saving it.
    fireEvent.click(screen.getByRole('button', { name: /Discord/ }));
    fireEvent.click(screen.getByText('Generic').closest('button')!);
    fireEvent.click(screen.getByRole('button', { name: '+ Add custom field' }));
    fireEvent.input(screen.getByLabelText('Custom field 1 key'), { target: { value: 'env' } });
    fireEvent.input(screen.getByLabelText('Custom field 1 value'), { target: { value: 'prod' } });
    fireEvent.input(screen.getByLabelText('Name'), { target: { value: 'Generic Hook' } });
    fireEvent.input(screen.getByLabelText('Webhook URL'), {
      target: { value: 'https://example.com/hook' },
    });
    fireEvent.click(screen.getByRole('button', { name: 'Add Webhook' }));
    await waitFor(() =>
      expect(onAddMock).toHaveBeenCalledWith(
        expect.objectContaining({
          service: 'generic',
          customFields: { env: 'prod' },
        }),
      ),
    );
  });

  it('shows disabled-test explanation and template-load warning when templates fail', async () => {
    getWebhookTemplatesMock.mockRejectedValueOnce(new Error('network down'));
    render(() => (
      <WebhookConfig
        webhooks={[
          makeWebhook({ id: 'wh-off', name: 'Quiet Gotify', enabled: false }),
          makeWebhook({ id: 'wh-other', name: 'Quiet Slack', enabled: false }),
        ]}
        onAdd={onAddMock}
        onUpdate={onUpdateMock}
        onDelete={onDeleteMock}
        onTest={onTestMock}
      />
    ));

    const hint = 'Enable a webhook to test it.';
    expect(screen.getByText(hint)).toBeInTheDocument();
    for (const name of ['Test Quiet Gotify', 'Test Quiet Slack']) {
      const test = screen.getByRole('button', { name });
      expect(test).toBeDisabled();
      expect(test).toHaveAccessibleDescription(hint);
    }
    fireEvent.click(screen.getByRole('button', { name: '+ Add Webhook' }));
    await waitFor(() =>
      expect(
        screen.getByText(
          'Could not load service presets. You can still configure a Generic webhook manually.',
        ),
      ).toBeInTheDocument(),
    );
  });

  // --- Edge case: webhook with no id for delete/test ---

  it('does not call onDelete when webhook has no id', () => {
    const webhook = makeWebhook({ id: '' });

    render(() => (
      <WebhookConfig
        webhooks={[webhook]}
        onAdd={onAddMock}
        onUpdate={onUpdateMock}
        onDelete={onDeleteMock}
        onTest={onTestMock}
      />
    ));

    fireEvent.click(screen.getByText('Delete'));

    // Empty identities cannot dispatch a delete.
    expect(onDeleteMock).not.toHaveBeenCalled();
  });

  it('does not call onTest when webhook has no id', () => {
    const webhook = makeWebhook({ id: '' });

    render(() => (
      <WebhookConfig
        webhooks={[webhook]}
        onAdd={onAddMock}
        onUpdate={onUpdateMock}
        onDelete={onDeleteMock}
        onTest={onTestMock}
      />
    ));

    fireEvent.click(screen.getByText('Test'));

    expect(onTestMock).not.toHaveBeenCalled();
  });

  // --- Headers in saved webhook ---

  it('includes headers from form inputs when saving a new webhook', () => {
    render(() => (
      <WebhookConfig
        webhooks={[]}
        onAdd={onAddMock}
        onUpdate={onUpdateMock}
        onDelete={onDeleteMock}
        onTest={onTestMock}
      />
    ));

    fireEvent.click(screen.getByText('+ Add Webhook'));

    // Fill name and url
    const nameInput = screen.getByPlaceholderText('My Webhook');
    fireEvent.input(nameInput, { target: { value: 'Header Test' } });

    const urlInput = screen.getByPlaceholderText('https://example.com/webhook');
    fireEvent.input(urlInput, { target: { value: 'https://test.com' } });

    // Add a new header
    fireEvent.click(screen.getByText('+ Add header'));

    // Find the new empty header inputs (the ones with placeholder "Header name" / "Header value")
    const headerNameInputs = screen.getAllByPlaceholderText('Header name');
    const headerValueInputs = screen.getAllByPlaceholderText('Header value');

    // Fill the last (new) header
    const lastNameInput = headerNameInputs[headerNameInputs.length - 1];
    const lastValueInput = headerValueInputs[headerValueInputs.length - 1];

    fireEvent.input(lastNameInput, { target: { value: 'X-API-Key' } });
    fireEvent.input(lastValueInput, { target: { value: 'secret123' } });

    // Save
    fireEvent.click(screen.getByText('Add Webhook'));

    expect(onAddMock).toHaveBeenCalledWith(
      expect.objectContaining({
        headers: expect.objectContaining({
          'Content-Type': 'application/json',
          'X-API-Key': 'secret123',
        }),
      }),
    );
  });

  // --- No webhooks scenario ---

  it('does not render quick actions bar when there are no webhooks', () => {
    render(() => (
      <WebhookConfig
        webhooks={[]}
        onAdd={onAddMock}
        onUpdate={onUpdateMock}
        onDelete={onDeleteMock}
        onTest={onTestMock}
      />
    ));

    expect(screen.queryByText('Enable All')).not.toBeInTheDocument();
    expect(screen.queryByText('Disable All')).not.toBeInTheDocument();
  });

  // --- Mention and customFields in saved payloads ---

  it('includes mention in onAdd payload when set', async () => {
    render(() => (
      <WebhookConfig
        webhooks={[]}
        onAdd={onAddMock}
        onUpdate={onUpdateMock}
        onDelete={onDeleteMock}
        onTest={onTestMock}
      />
    ));

    fireEvent.click(screen.getByText('+ Add Webhook'));

    // Wait for templates to be in state
    await waitFor(() => {
      expect(screen.getByPlaceholderText('Generic Webhook')).toBeInTheDocument();
    });

    // Switch to Discord to show mention field
    // The service choice is already open on a new webhook.

    await waitFor(() => {
      expect(screen.getByText('Discord')).toBeInTheDocument();
    });

    const discordBtn = screen.getByText('Discord server webhook').closest('button')!;
    fireEvent.click(discordBtn);

    // Fill required fields — use the URL input via placeholder
    const urlInput = screen.getByPlaceholderText('https://discord.com/api/webhooks/...');
    fireEvent.input(urlInput, { target: { value: 'https://discord.com/api/webhooks/123/abc' } });

    // Fill mention
    const mentionInput = screen.getByPlaceholderText(/@everyone or/);
    fireEvent.input(mentionInput, { target: { value: '@everyone' } });

    // Save
    fireEvent.click(screen.getByText('Add Webhook'));

    expect(onAddMock).toHaveBeenCalledWith(
      expect.objectContaining({
        mention: '@everyone',
        service: 'discord',
      }),
    );
  });

  it('includes customFields in onUpdate payload', () => {
    const webhook = makeWebhook({
      id: 'wh-push',
      name: 'Pushover Alert',
      service: 'pushover',
      customFields: { app_token: 'old-token', user_token: 'old-user' },
    });

    render(() => (
      <WebhookConfig
        webhooks={[webhook]}
        onAdd={onAddMock}
        onUpdate={onUpdateMock}
        onDelete={onDeleteMock}
        onTest={onTestMock}
      />
    ));

    fireEvent.click(screen.getByText('Edit'));

    // Save without changes — customFields should still be present
    fireEvent.click(screen.getByText('Update Webhook'));

    expect(onUpdateMock).toHaveBeenCalledWith(
      expect.objectContaining({
        id: 'wh-push',
        customFields: expect.objectContaining({
          token: 'old-token',
          user: 'old-user',
        }),
      }),
    );
    expect(onUpdateMock).toHaveBeenCalledWith(
      expect.objectContaining({
        customFields: expect.not.objectContaining({
          app_token: expect.anything(),
          user_token: expect.anything(),
        }),
      }),
    );
  });

  // --- Form Test button uses editingId when editing ---

  it('uses editingId for form test when editing an existing webhook', () => {
    const webhook = makeWebhook({
      id: 'wh-edit-test',
      name: 'Edit Test WH',
      url: 'https://edit-test.com',
    });

    render(() => (
      <WebhookConfig
        webhooks={[webhook]}
        onAdd={onAddMock}
        onUpdate={onUpdateMock}
        onDelete={onDeleteMock}
        onTest={onTestMock}
      />
    ));

    fireEvent.click(screen.getByText('Edit'));

    // There are multiple Test buttons: one on the webhook card and one in the form.
    // The form Test button is the last one since the form renders after the card.
    const testButtons = screen.getAllByText('Test');
    const formTestBtn = testButtons[testButtons.length - 1];
    fireEvent.click(formTestBtn);

    expect(onTestMock).toHaveBeenCalledWith(
      'wh-edit-test',
      expect.objectContaining({
        name: 'Edit Test WH',
        url: 'https://edit-test.com',
      }),
    );
  });

  // --- Payload template clearing when switching services ---

  it('clears payload template when switching from generic to non-generic service', async () => {
    render(() => (
      <WebhookConfig
        webhooks={[]}
        onAdd={onAddMock}
        onUpdate={onUpdateMock}
        onDelete={onDeleteMock}
        onTest={onTestMock}
      />
    ));

    fireEvent.click(screen.getByText('+ Add Webhook'));

    // Wait for templates to be in state
    await waitFor(() => {
      expect(screen.getByPlaceholderText('Generic Webhook')).toBeInTheDocument();
    });

    // Fill in a custom payload template while on generic
    const payloadTextarea = document.querySelector('textarea') as HTMLTextAreaElement;
    fireEvent.input(payloadTextarea, {
      target: { value: '{"custom": "{{.Message}}"}' },
    });

    // Fill name and url
    const nameInput = screen.getByPlaceholderText('Generic Webhook');
    fireEvent.input(nameInput, { target: { value: 'WH with payload' } });

    const urlInput = screen.getByPlaceholderText('https://example.com/webhook');
    fireEvent.input(urlInput, { target: { value: 'https://test.com/hook' } });

    // Switch to Discord
    // The service choice is already open on a new webhook.

    await waitFor(() => {
      expect(screen.getByText('Discord')).toBeInTheDocument();
    });

    const discordBtn = screen.getByText('Discord server webhook').closest('button')!;
    fireEvent.click(discordBtn);

    // Switch back to generic
    const serviceBtn2 = screen.getByText(/Discord →/);
    fireEvent.click(serviceBtn2);

    const genericBtn = screen.getByText('Custom webhook endpoint').closest('button')!;
    fireEvent.click(genericBtn);

    // The payload template should have been cleared when we left generic
    const payloadTextareaAfter = document.querySelector('textarea') as HTMLTextAreaElement;
    expect(payloadTextareaAfter.value).toBe('');
  });

  it('uses explicit button semantics, ARIA states, and theme-safe hover classes on webhook controls', async () => {
    render(() => (
      <WebhookConfig
        webhooks={[makeWebhook({ enabled: true })]}
        onAdd={onAddMock}
        onUpdate={onUpdateMock}
        onDelete={onDeleteMock}
        onTest={onTestMock}
      />
    ));

    const toggleButton = screen.getByRole('button', { name: 'Enabled: Test Webhook' });
    expect(toggleButton).toHaveAttribute('type', 'button');
    expect(toggleButton).toHaveAttribute('aria-pressed', 'true');

    for (const label of [
      'Disable All',
      'Enable All',
      'Test Test Webhook',
      'Edit Test Webhook',
      'Delete Test Webhook',
      '+ Add Webhook',
    ]) {
      expect(screen.getByRole('button', { name: label })).toHaveAttribute('type', 'button');
    }

    fireEvent.click(screen.getByRole('button', { name: 'Edit Test Webhook' }));

    const serviceButton = await screen.findByRole('button', { name: /Generic →/ });
    expect(serviceButton).toHaveAttribute('aria-expanded', 'false');
    fireEvent.click(serviceButton);
    expect(serviceButton).toHaveAttribute('aria-expanded', 'true');

    const formTestButtons = screen.getAllByRole('button', { name: 'Test' });
    const formTestButton = formTestButtons[formTestButtons.length - 1];
    expect(formTestButton).toHaveAttribute('type', 'button');
    expect(formTestButton.className).toContain('hover:bg-surface-hover');
    expect(formTestButton.className).not.toContain('hover:bg-slate-100');
    expect(screen.getByRole('button', { name: 'Cancel' })).toHaveAttribute('type', 'button');
    expect(screen.getByRole('button', { name: 'Update Webhook' })).toHaveAttribute(
      'type',
      'button',
    );
  });

  it('exposes aria-pressed and focus-visible rings on webhook service selector and field controls', async () => {
    render(() => (
      <WebhookConfig
        webhooks={[]}
        onAdd={onAddMock}
        onUpdate={onUpdateMock}
        onDelete={onDeleteMock}
        onTest={onTestMock}
      />
    ));

    fireEvent.click(screen.getByRole('button', { name: /add webhook/i }));

    // Adding starts with the service picker already open.
    const serviceButtons = await waitFor(() => {
      const buttons = screen
        .getAllByRole('button')
        .filter((button) => button.hasAttribute('aria-pressed'));
      expect(buttons.length).toBeGreaterThan(0);
      return buttons;
    });
    expect(serviceButtons.some((button) => button.getAttribute('aria-pressed') === 'true')).toBe(
      true,
    );
    for (const button of serviceButtons) {
      expect(button.className).toContain('focus-visible:ring-2');
    }

    const addHeaderButton = screen.getByRole('button', { name: /add header/i });
    expect(addHeaderButton.className).toContain('focus-visible:ring-2');
  });

  it('retries loading service presets from the inline warning banner', async () => {
    getWebhookTemplatesMock
      .mockRejectedValueOnce(new Error('temporary outage'))
      .mockResolvedValueOnce(mockTemplates);

    render(() => (
      <WebhookConfig
        webhooks={[]}
        onAdd={onAddMock}
        onUpdate={onUpdateMock}
        onDelete={onDeleteMock}
        onTest={onTestMock}
      />
    ));

    fireEvent.click(screen.getByRole('button', { name: '+ Add Webhook' }));
    await waitFor(() =>
      expect(
        screen.getByText(
          'Could not load service presets. You can still configure a Generic webhook manually.',
        ),
      ).toBeInTheDocument(),
    );

    const service = screen.getByRole('button', { name: 'Generic' });
    expect(service).toHaveAttribute('aria-disabled', 'true');
    expect(service).toHaveAttribute('aria-expanded', 'false');
    fireEvent.click(service);
    expect(service).toHaveAttribute('aria-expanded', 'false');
    const retryButton = screen.getByRole('button', { name: 'Retry' });
    expect(retryButton).toHaveClass('min-h-11', 'sm:min-h-0');
    retryButton.focus();
    fireEvent.click(retryButton);

    await waitFor(() => expect(screen.getByText('Discord')).toBeInTheDocument());
    expect(service).toHaveFocus();
    expect(service).toHaveAttribute('aria-disabled', 'false');
    expect(service).toHaveAttribute('aria-expanded', 'true');
    expect(
      screen.queryByText(
        'Could not load service presets. You can still configure a Generic webhook manually.',
      ),
    ).not.toBeInTheDocument();
  });

  it('flags missing https:// scheme and Telegram chat_id, offers quick fix, and blocks save/test until valid', async () => {
    getWebhookTemplatesMock.mockResolvedValue([
      ...mockTemplates,
      {
        service: 'telegram',
        label: 'Telegram',
        name: 'Telegram Bot',
        description: 'Telegram bot notifications',
        urlPattern: 'https://api.telegram.org/bot{bot_token}/sendMessage',
        method: 'POST',
        headers: { 'Content-Type': 'application/json' },
        payloadTemplate: '',
        instructions: 'Include ?chat_id=<CHAT_ID> in the URL.',
      },
    ]);

    render(() => (
      <WebhookConfig
        webhooks={[]}
        onAdd={onAddMock}
        onUpdate={onUpdateMock}
        onDelete={onDeleteMock}
        onTest={onTestMock}
      />
    ));

    fireEvent.click(screen.getByRole('button', { name: '+ Add Webhook' }));
    await waitFor(() => expect(screen.getByText('Telegram')).toBeInTheDocument());
    fireEvent.click(screen.getByText('Telegram').closest('button')!);

    fireEvent.input(screen.getByLabelText('Name'), { target: { value: 'Ops Telegram' } });
    const urlInput = screen.getByLabelText('Webhook URL');

    // Missing scheme -> Add https:// quick fix
    fireEvent.input(urlInput, {
      target: { value: 'api.telegram.org/bot123:ABC/sendMessage?chat_id=@ops_alerts' },
    });
    expect(urlInput).toHaveAttribute('aria-invalid', 'true');
    expect(screen.getByRole('button', { name: 'Add Webhook' })).toBeDisabled();
    fireEvent.click(screen.getByRole('button', { name: 'Add https://' }));
    expect(urlInput).toHaveValue(
      'https://api.telegram.org/bot123:ABC/sendMessage?chat_id=@ops_alerts',
    );
    expect(screen.getByRole('button', { name: 'Add Webhook' })).toBeEnabled();

    // Missing Telegram chat_id -> blocked
    fireEvent.input(urlInput, {
      target: { value: 'https://api.telegram.org/bot123:ABC/sendMessage' },
    });
    expect(screen.getByText(/Telegram webhook URLs must include \?chat_id=/)).toBeInTheDocument();
    expect(screen.getByRole('button', { name: 'Add Webhook' })).toBeDisabled();
    expect(screen.getByRole('button', { name: 'Test' })).toBeDisabled();
  });

  it('requires re-entering ***REDACTED*** headers and custom fields when URL origin changes and offers one-click clear', async () => {
    const saved = makeWebhook({
      id: 'wh-masked',
      name: 'Masked Hook',
      url: 'https://alerts.example.com/hook',
      headers: { Authorization: '***REDACTED***' },
      customFields: { api_token: '***REDACTED***' },
    });

    render(() => (
      <WebhookConfig
        webhooks={[saved]}
        onAdd={onAddMock}
        onUpdate={onUpdateMock}
        onDelete={onDeleteMock}
        onTest={onTestMock}
      />
    ));

    fireEvent.click(screen.getByRole('button', { name: 'Edit Masked Hook' }));
    expect(
      screen.getByText(/Saved values shown as \*\*\*REDACTED\*\*\* stay unchanged/),
    ).toBeInTheDocument();
    expect(screen.getByRole('button', { name: 'Update Webhook' })).toBeEnabled();

    // Changing path on same origin stays valid
    const urlInput = screen.getByLabelText('Webhook URL');
    fireEvent.input(urlInput, { target: { value: 'https://alerts.example.com/v2/hook' } });
    expect(screen.getByRole('button', { name: 'Update Webhook' })).toBeEnabled();

    // Changing host triggers masked-secret origin alert and blocks save/test
    fireEvent.input(urlInput, { target: { value: 'https://new.example.com/hook' } });
    expect(
      screen.getByText(
        /Changing the webhook scheme, host, or port requires re-entering saved values for Authorization and api_token/,
      ),
    ).toBeInTheDocument();
    expect(screen.getByRole('button', { name: 'Update Webhook' })).toBeDisabled();
    expect(screen.getByRole('button', { name: 'Test' })).toBeDisabled();

    // Clear saved values quick fix clears both masked inputs and re-enables save
    fireEvent.click(screen.getByRole('button', { name: 'Clear saved values' }));
    expect(screen.getByLabelText('Custom header 1 value')).toHaveValue('');
    expect(screen.getByLabelText('Custom field 1 value')).toHaveValue('');
    expect(screen.getByRole('button', { name: 'Update Webhook' })).toBeEnabled();
  });

  it('blocks duplicate case-insensitive headers, malformed generic JSON, and invalid Pushover priority', async () => {
    render(() => (
      <WebhookConfig
        webhooks={[]}
        onAdd={onAddMock}
        onUpdate={onUpdateMock}
        onDelete={onDeleteMock}
        onTest={onTestMock}
      />
    ));

    fireEvent.click(screen.getByRole('button', { name: '+ Add Webhook' }));
    await waitFor(() => expect(screen.getByText('Pushover')).toBeInTheDocument());

    fireEvent.input(screen.getByLabelText('Name'), { target: { value: 'Validation Hook' } });
    fireEvent.input(screen.getByLabelText('Webhook URL'), {
      target: { value: 'https://example.com/hook' },
    });

    // Duplicate case-insensitive header blocks save
    fireEvent.click(screen.getByRole('button', { name: '+ Add header' }));
    fireEvent.input(screen.getByLabelText('Custom header 2 name'), {
      target: { value: 'content-type' },
    });
    fireEvent.input(screen.getByLabelText('Custom header 2 value'), {
      target: { value: 'text/plain' },
    });
    expect(screen.getByText(/Duplicate header "content-type"/)).toBeInTheDocument();
    expect(screen.getByRole('button', { name: 'Add Webhook' })).toBeDisabled();
    fireEvent.click(screen.getByRole('button', { name: 'Remove custom header 2' }));

    // Malformed static JSON payload blocks save
    const payloadInput = screen.getByLabelText(/Custom payload template/);
    fireEvent.input(payloadInput, { target: { value: '{ "text": "broken", }' } });
    expect(payloadInput).toHaveAttribute('aria-invalid', 'true');
    expect(screen.getByText(/Custom payload template must be valid JSON/)).toBeInTheDocument();
    expect(screen.getByRole('button', { name: 'Add Webhook' })).toBeDisabled();
    fireEvent.input(payloadInput, { target: { value: '{"text":"{{.Message | jsonString}}"}' } });
    expect(screen.getByRole('button', { name: 'Add Webhook' })).toBeEnabled();

    // Pushover default URL quick-fill + invalid priority check
    fireEvent.click(screen.getByText('Pushover').closest('button')!);
    fireEvent.input(screen.getByLabelText('Webhook URL'), { target: { value: '' } });
    fireEvent.click(screen.getByRole('button', { name: 'Use default URL' }));
    expect(screen.getByLabelText('Webhook URL')).toHaveValue(
      'https://api.pushover.net/1/messages.json',
    );
    fireEvent.input(screen.getByLabelText('Application Token value'), { target: { value: 'tok' } });
    fireEvent.input(screen.getByLabelText('User Key value'), { target: { value: 'usr' } });
    fireEvent.click(screen.getByRole('button', { name: '+ Add custom field' }));
    fireEvent.input(screen.getByLabelText('Custom field 3 key'), { target: { value: 'priority' } });
    fireEvent.input(screen.getByLabelText('Custom field 3 value'), { target: { value: 'high' } });
    expect(screen.getByText(/Pushover priority must be a whole number/)).toBeInTheDocument();
    expect(screen.getByRole('button', { name: 'Add Webhook' })).toBeDisabled();

    // Emergency priority 2 + retry/expire validation
    fireEvent.input(screen.getByLabelText('Custom field 3 value'), { target: { value: '2' } });
    fireEvent.click(screen.getByRole('button', { name: '+ Add custom field' }));
    fireEvent.input(screen.getByLabelText('Custom field 4 key'), { target: { value: 'retry' } });
    fireEvent.input(screen.getByLabelText('Custom field 4 value'), { target: { value: '15' } });
    expect(
      screen.getByText(/Pushover retry must be a whole number of seconds, at least 30/),
    ).toBeInTheDocument();
    expect(screen.getByRole('button', { name: 'Add Webhook' })).toBeDisabled();
    fireEvent.input(screen.getByLabelText('Custom field 4 value'), { target: { value: '60' } });
    fireEvent.click(screen.getByRole('button', { name: '+ Add custom field' }));
    fireEvent.input(screen.getByLabelText('Custom field 5 key'), { target: { value: 'expire' } });
    fireEvent.input(screen.getByLabelText('Custom field 5 value'), { target: { value: '20000' } });
    expect(
      screen.getByText(/Pushover expire must be a whole number of seconds from 1 to 10800/),
    ).toBeInTheDocument();
    expect(screen.getByRole('button', { name: 'Add Webhook' })).toBeDisabled();
    fireEvent.input(screen.getByLabelText('Custom field 5 value'), { target: { value: '3600' } });
    expect(screen.getByRole('button', { name: 'Add Webhook' })).toBeEnabled();
  });

  it('allows compact nested JSON payloads when adding and editing generic webhooks', async () => {
    const compactStatic = '{"a":{"b":1}}';
    const compactTemplated = '{"text":"{{.Message}}","meta":{"level":"{{.Level}}"}}';
    const saved = makeWebhook({
      id: 'wh-compact-json',
      name: 'Compact JSON Hook',
      url: 'https://alerts.example.com/hook',
      service: 'generic',
      template: compactTemplated,
    });

    render(() => (
      <WebhookConfig
        webhooks={[saved]}
        onAdd={onAddMock}
        onUpdate={onUpdateMock}
        onDelete={onDeleteMock}
        onTest={onTestMock}
      />
    ));

    // Editing an existing saved webhook with compact nested JSON remains editable and testable
    fireEvent.click(screen.getByRole('button', { name: 'Edit Compact JSON Hook' }));
    const editPayloadInput = screen.getByLabelText(/Custom payload template/);
    expect(editPayloadInput).toBeVisible();
    expect(screen.getByText('Message format')).toHaveTextContent('Custom JSON');
    expect(editPayloadInput).toHaveValue(compactTemplated);
    expect(editPayloadInput).not.toHaveAttribute('aria-invalid', 'true');
    expect(screen.getByRole('button', { name: 'Update Webhook' })).toBeEnabled();
    expect(screen.getByRole('button', { name: 'Test' })).toBeEnabled();

    fireEvent.input(screen.getByLabelText('Name'), {
      target: { value: 'Compact JSON Hook Updated' },
    });
    fireEvent.click(screen.getByRole('button', { name: 'Update Webhook' }));
    await waitFor(() =>
      expect(onUpdateMock).toHaveBeenCalledWith(
        expect.objectContaining({
          id: 'wh-compact-json',
          name: 'Compact JSON Hook Updated',
          template: compactTemplated,
        }),
      ),
    );

    // Adding a new Generic webhook accepts compact static and templated nested JSON
    await waitFor(() =>
      expect(screen.getByRole('button', { name: '+ Add Webhook' })).toBeInTheDocument(),
    );
    fireEvent.click(screen.getByRole('button', { name: '+ Add Webhook' }));
    await waitFor(() => expect(screen.getByText('Discord')).toBeInTheDocument());
    fireEvent.input(screen.getByLabelText('Name'), { target: { value: 'Static Nested Hook' } });
    fireEvent.input(screen.getByLabelText('Webhook URL'), {
      target: { value: 'https://alerts.example.com/static' },
    });

    const addPayloadInput = screen.getByLabelText(/Custom payload template/);
    fireEvent.input(addPayloadInput, { target: { value: compactStatic } });
    expect(addPayloadInput).not.toHaveAttribute('aria-invalid', 'true');
    expect(screen.getByRole('button', { name: 'Add Webhook' })).toBeEnabled();
    expect(screen.getByRole('button', { name: 'Test' })).toBeEnabled();

    fireEvent.input(addPayloadInput, { target: { value: compactTemplated } });
    expect(addPayloadInput).not.toHaveAttribute('aria-invalid', 'true');
    expect(screen.getByRole('button', { name: 'Add Webhook' })).toBeEnabled();
    expect(screen.getByRole('button', { name: 'Test' })).toBeEnabled();

    fireEvent.click(screen.getByRole('button', { name: 'Add Webhook' }));
    expect(onAddMock).toHaveBeenCalledWith(
      expect.objectContaining({
        name: 'Static Nested Hook',
        template: compactTemplated,
      }),
    );
  });

  it('offers one-click service switching for mismatched provider URLs while preserving custom headers, and quick-fixes Telegram/Gotify/ntfy/Discord issues', async () => {
    getWebhookTemplatesMock.mockResolvedValue([
      ...mockTemplates,
      {
        service: 'telegram',
        label: 'Telegram',
        name: 'Telegram Bot',
        description: 'Telegram bot notifications',
        urlPattern: 'https://api.telegram.org/bot{bot_token}/sendMessage',
        method: 'POST',
        headers: { 'Content-Type': 'application/json' },
        payloadTemplate: '',
        instructions: 'Include ?chat_id=<CHAT_ID> in the URL.',
      },
      {
        service: 'teams',
        label: 'Microsoft Teams',
        name: 'Microsoft Teams',
        description: 'Microsoft Teams webhook',
        urlPattern: 'https://{tenant}.webhook.office.com/webhookb2/{webhook_path}',
        method: 'POST',
        headers: { 'Content-Type': 'application/json' },
        payloadTemplate: '',
        instructions: 'Legacy MessageCard format.',
      },
      {
        service: 'teams-adaptive',
        label: 'Teams (Adaptive)',
        name: 'Microsoft Teams (Adaptive Card)',
        description: 'Teams with Adaptive Cards',
        urlPattern: 'https://{tenant}.webhook.office.com/webhookb2/{webhook_path}',
        method: 'POST',
        headers: { 'Content-Type': 'application/json' },
        payloadTemplate: '',
        instructions: 'Adaptive Card format.',
      },
      {
        service: 'gotify',
        label: 'Gotify',
        name: 'Gotify',
        description: 'Self-hosted push notifications',
        urlPattern: 'https://{your-gotify-server}/message?token={your-app-token}',
        method: 'POST',
        headers: { 'Content-Type': 'application/json' },
        payloadTemplate: '',
        instructions: 'Include /message?token=YOUR_APP_TOKEN.',
      },
      {
        service: 'ntfy',
        label: 'ntfy',
        name: 'ntfy.sh',
        description: 'Push notifications via ntfy.sh',
        urlPattern: 'https://ntfy.sh/{topic}',
        method: 'POST',
        headers: { 'Content-Type': 'text/plain' },
        payloadTemplate: '',
        instructions: 'Enter topic URL.',
      },
    ]);

    render(() => (
      <WebhookConfig
        webhooks={[]}
        onAdd={onAddMock}
        onUpdate={onUpdateMock}
        onDelete={onDeleteMock}
        onTest={onTestMock}
      />
    ));

    fireEvent.click(screen.getByRole('button', { name: '+ Add Webhook' }));
    await waitFor(() => expect(screen.getByText('ntfy')).toBeInTheDocument());

    fireEvent.input(screen.getByLabelText('Name'), { target: { value: 'Ops Alerts' } });
    const urlInput = screen.getByLabelText('Webhook URL');

    // Add a custom Authorization header while on Generic, paste ntfy.sh URL, then one-click Switch to ntfy
    fireEvent.click(screen.getByRole('button', { name: '+ Add header' }));
    fireEvent.input(screen.getByLabelText('Custom header 2 name'), {
      target: { value: 'Authorization' },
    });
    fireEvent.input(screen.getByLabelText('Custom header 2 value'), {
      target: { value: 'Bearer my-secret' },
    });
    fireEvent.input(urlInput, { target: { value: 'https://ntfy.sh/ops-prod' } });
    expect(screen.getByText(/This looks like an ntfy\.sh URL/)).toBeInTheDocument();
    fireEvent.click(screen.getByRole('button', { name: 'Switch to ntfy' }));

    expect(screen.getByRole('button', { name: /ntfy →/ })).toBeInTheDocument();
    expect(screen.getByLabelText('Custom header 1 value')).toHaveValue('text/plain');
    expect(screen.getByLabelText('Custom header 2 name')).toHaveValue('Authorization');
    expect(screen.getByLabelText('Custom header 2 value')).toHaveValue('Bearer my-secret');

    // Bare ntfy URL blocks save/test; custom Title header shows firing overwrite notice
    fireEvent.input(urlInput, { target: { value: 'https://ntfy.sh/' } });
    expect(screen.getByText(/Include a topic name in the ntfy URL path/)).toBeInTheDocument();
    expect(screen.getByRole('button', { name: 'Add Webhook' })).toBeDisabled();
    fireEvent.click(screen.getByRole('button', { name: '+ Add header' }));
    fireEvent.input(screen.getByLabelText('Custom header 3 name'), { target: { value: 'Title' } });
    fireEvent.input(screen.getByLabelText('Custom header 3 value'), {
      target: { value: 'Custom' },
    });
    expect(
      screen.getByText(/Built-in ntfy sets Title automatically on firing alerts/),
    ).toBeInTheDocument();

    // Legacy Teams + Teams Workflows URL offers one-click Switch to Teams (Adaptive)
    fireEvent.click(screen.getByRole('button', { name: /ntfy →/ }));
    fireEvent.click(screen.getByText('Microsoft Teams').closest('button')!);
    fireEvent.input(urlInput, {
      target: {
        value:
          'https://prod-12.westus.logic.azure.com:443/workflows/abc/triggers/manual/paths/invoke',
      },
    });
    expect(
      screen.getByText(/Teams Workflows \/ Power Automate URLs require Adaptive Cards/),
    ).toBeInTheDocument();
    fireEvent.click(screen.getByRole('button', { name: 'Switch to Teams (Adaptive)' }));
    expect(screen.getByRole('button', { name: /Teams \(Adaptive\) →/ })).toBeInTheDocument();
    expect(
      screen.queryByText(/Teams Workflows \/ Power Automate URLs require Adaptive Cards/),
    ).not.toBeInTheDocument();

    // Telegram /getUpdates blocks save and offers one-click Use /sendMessage
    fireEvent.click(screen.getByRole('button', { name: /Teams \(Adaptive\) →/ }));
    fireEvent.click(screen.getByText('Telegram').closest('button')!);
    fireEvent.input(urlInput, {
      target: { value: 'https://api.telegram.org/bot123:ABC/getUpdates?chat_id=-100123' },
    });
    expect(
      screen.getByText(/Telegram webhook URLs must call \/sendMessage, not \/getUpdates/),
    ).toBeInTheDocument();
    expect(screen.getByRole('button', { name: 'Add Webhook' })).toBeDisabled();
    fireEvent.click(screen.getByRole('button', { name: 'Use /sendMessage' }));
    expect(urlInput).toHaveValue('https://api.telegram.org/bot123:ABC/sendMessage?chat_id=-100123');
    expect(screen.getByRole('button', { name: 'Add Webhook' })).toBeEnabled();

    // Gotify missing /message offers one-click Add /message
    fireEvent.click(screen.getByRole('button', { name: /Telegram →/ }));
    fireEvent.click(screen.getByText('Gotify').closest('button')!);
    fireEvent.input(urlInput, { target: { value: 'https://gotify.example.com?token=app-tok' } });
    fireEvent.click(screen.getByRole('button', { name: 'Add /message' }));
    expect(urlInput).toHaveValue('https://gotify.example.com/message?token=app-tok');

    // Discord channel link is blocked
    fireEvent.click(screen.getByRole('button', { name: /Gotify →/ }));
    fireEvent.click(screen.getByText('Discord').closest('button')!);
    fireEvent.input(urlInput, { target: { value: 'https://discord.com/channels/12345/67890' } });
    expect(screen.getByText(/This is a Discord channel link/)).toBeInTheDocument();
    expect(screen.getByRole('button', { name: 'Add Webhook' })).toBeDisabled();
  });
});

describe('webhook test/save parity', () => {
  it('normalises manually entered Pushover aliases identically for test and save', () => {
    createRoot((dispose) => {
      try {
        const onTest = vi.fn();
        const onAdd = vi.fn();
        const state = useWebhookConfigState({
          webhooks: [],
          onTest,
          onAdd,
          onUpdate: vi.fn(),
          onDelete: vi.fn(),
        });
        state.openAddForm();
        state.setFormData((data) => ({
          ...data,
          name: 'Example',
          url: 'https://example.invalid',
          service: 'pushover',
        }));
        for (const [index, key] of ['app_token', 'user_token'].entries()) {
          state.addCustomFieldInput();
          state.updateCustomFieldInput(index, { key, value: `synthetic-${index}` });
        }
        state.testWebhookForm();
        state.saveWebhook();
        expect(onAdd.mock.calls[0][0].customFields).toEqual({
          token: 'synthetic-0',
          user: 'synthetic-1',
        });
        expect(onTest.mock.calls[0][1].customFields).toEqual(onAdd.mock.calls[0][0].customFields);
      } finally {
        dispose();
      }
    });
  });

  describe('inline test result diagnostics', () => {
    it('returns focus after testing and dismissal without taking it from another control', async () => {
      const hook = makeWebhook({ id: 'wh-1', name: 'Ops' });
      const [testing, setTesting] = createSignal<string | null>(null);
      const [passed, setPassed] = createSignal(false);
      render(() => (
        <WebhookConfig
          webhooks={[hook]}
          onAdd={vi.fn()}
          onUpdate={vi.fn()}
          onDelete={vi.fn()}
          onTest={(id) => setTesting(id)}
          testing={testing()}
          testResults={passed() ? { 'wh-1': { status: 'success' } } : {}}
          onDismissTestResult={() => setPassed(false)}
        />
      ));

      const test = screen.getByRole('button', { name: 'Test Ops' });
      vi.spyOn(test, 'getBoundingClientRect').mockReturnValue(new DOMRect(0, 100, 80, 44));
      test.focus();
      fireEvent.click(test);
      expect(test).toBeDisabled();
      test.blur();
      setPassed(true);
      setTesting(null);
      await waitFor(() => expect(test).toHaveFocus());

      const dismiss = screen.getByRole('button', { name: 'Dismiss test result for Ops' });
      dismiss.focus();
      fireEvent.click(dismiss);
      expect(screen.queryByTestId('destination-test-result')).toBeNull();
      expect(test).toHaveFocus();

      fireEvent.click(test);
      const edit = screen.getByRole('button', { name: 'Edit Ops' });
      edit.focus();
      setPassed(true);
      setTesting(null);
      expect(screen.getByText('Test passed')).toBeTruthy();
      expect(edit).toHaveFocus();
    });

    it('moves a webhook test failure from the card into the edit form, marks edits stale, and clears on cancel after edit', async () => {
      const hook = makeWebhook({ id: 'wh-diag', name: 'Discord Ops' });
      const onDismissTestResult = vi.fn();
      const onDraftEdited = vi.fn();

      render(() => (
        <WebhookConfig
          webhooks={[hook]}
          onAdd={vi.fn()}
          onUpdate={vi.fn()}
          onDelete={vi.fn()}
          onTest={vi.fn()}
          testResults={{
            'wh-diag': {
              status: 'error',
              message: 'Webhook returned HTTP 401: Unauthorized',
              detail: 'HTTP 401 Invalid Webhook Token',
              failureClass: 'authentication',
            },
          }}
          onDismissTestResult={onDismissTestResult}
          onDraftEdited={onDraftEdited}
        />
      ));

      // Shown once on the webhook card before editing.
      expect(screen.getAllByTestId('destination-test-result')).toHaveLength(1);
      expect(screen.getByText('Authentication failure')).toBeTruthy();

      // Opening edit keeps a single banner inside the form (no duplicate on the card).
      fireEvent.click(screen.getByRole('button', { name: 'Edit Discord Ops' }));
      await waitFor(() => expect(screen.getByLabelText('Name')).toBeTruthy());
      expect(screen.getAllByTestId('destination-test-result')).toHaveLength(1);
      expect(onDraftEdited).not.toHaveBeenCalled();

      // Editing a field notifies the owner so the failure can be marked stale.
      fireEvent.input(screen.getByLabelText('Name'), { target: { value: 'Discord Primary' } });
      expect(onDraftEdited).toHaveBeenCalledWith('wh-diag');

      // Cancelling an edited draft clears both temp and edited-webhook test state.
      fireEvent.click(screen.getByRole('button', { name: 'Cancel' }));
      expect(onDismissTestResult).toHaveBeenCalledWith('temp-new-webhook');
      expect(onDismissTestResult).toHaveBeenCalledWith('wh-diag');
    });

    it('blocks pasted Header: value names and trims webhook names, header keys, and custom field keys on save and test', async () => {
      const addMock = vi.fn().mockResolvedValue(true);
      const updateMock = vi.fn().mockResolvedValue(true);
      const testMock = vi.fn();

      const { unmount } = render(() => (
        <WebhookConfig
          webhooks={[]}
          onAdd={addMock}
          onUpdate={updateMock}
          onDelete={vi.fn()}
          onTest={testMock}
        />
      ));

      fireEvent.click(screen.getByRole('button', { name: '+ Add Webhook' }));
      fireEvent.input(screen.getByLabelText('Name'), { target: { value: '  Ops Hook  ' } });
      fireEvent.input(screen.getByLabelText('Webhook URL'), {
        target: { value: '  https://example.com/hook  ' },
      });

      // Pasting "Authorization: Bearer secret" into Header name blocks Save and Test.
      fireEvent.click(screen.getByRole('button', { name: '+ Add header' }));
      const headerNameInput = screen.getByLabelText('Custom header 2 name');
      const headerValueInput = screen.getByLabelText('Custom header 2 value');
      fireEvent.input(headerNameInput, { target: { value: 'Authorization: Bearer secret' } });
      expect(screen.getByText(/cannot contain ":"/)).toBeInTheDocument();
      expect(headerNameInput).toHaveAttribute('aria-invalid', 'true');
      expect(headerNameInput).toHaveAttribute('aria-describedby', 'alert-webhook-headers-issue');
      expect(screen.getByRole('button', { name: 'Add Webhook' })).toBeDisabled();
      expect(screen.getByRole('button', { name: 'Test' })).toBeDisabled();

      // Fix header with padded key + whitespace-only row + padded custom field key.
      fireEvent.input(headerNameInput, { target: { value: '  Authorization  ' } });
      fireEvent.input(headerValueInput, { target: { value: 'Bearer secret' } });
      fireEvent.click(screen.getByRole('button', { name: '+ Add header' }));
      fireEvent.input(screen.getByLabelText('Custom header 3 name'), { target: { value: '   ' } });
      fireEvent.click(screen.getByRole('button', { name: '+ Add custom field' }));
      fireEvent.input(screen.getByLabelText('Custom field 1 key'), {
        target: { value: '  env  ' },
      });
      fireEvent.input(screen.getByLabelText('Custom field 1 value'), { target: { value: 'prod' } });

      fireEvent.click(screen.getByRole('button', { name: 'Test' }));
      expect(testMock).toHaveBeenCalledWith(
        'temp-new-webhook',
        expect.objectContaining({
          name: 'Ops Hook',
          url: 'https://example.com/hook',
          headers: { 'Content-Type': 'application/json', Authorization: 'Bearer secret' },
          customFields: { env: 'prod' },
        }),
      );

      fireEvent.click(screen.getByRole('button', { name: 'Add Webhook' }));
      await waitFor(() => expect(addMock).toHaveBeenCalledTimes(1));
      expect(addMock).toHaveBeenCalledWith(
        expect.objectContaining({
          name: 'Ops Hook',
          url: 'https://example.com/hook',
          headers: { 'Content-Type': 'application/json', Authorization: 'Bearer secret' },
          customFields: { env: 'prod' },
        }),
      );
      expect(addMock.mock.calls[0][0]).not.toHaveProperty('payloadTemplate');

      unmount();

      // Editing omits frontend-only payloadTemplate and trims the updated name.
      const saved = makeWebhook({
        id: 'wh-edit-trim',
        name: 'Saved Hook',
        url: 'https://example.com/hook',
        headers: { Authorization: 'Bearer old' },
      });
      render(() => (
        <WebhookConfig
          webhooks={[saved]}
          onAdd={addMock}
          onUpdate={updateMock}
          onDelete={vi.fn()}
          onTest={testMock}
        />
      ));
      fireEvent.click(screen.getByRole('button', { name: 'Edit Saved Hook' }));
      fireEvent.input(screen.getByLabelText('Name'), { target: { value: '  Renamed Hook  ' } });
      fireEvent.click(screen.getByRole('button', { name: 'Update Webhook' }));
      await waitFor(() => expect(updateMock).toHaveBeenCalledTimes(1));
      expect(updateMock).toHaveBeenCalledWith(
        expect.objectContaining({ id: 'wh-edit-trim', name: 'Renamed Hook' }),
      );
      expect(updateMock.mock.calls[0][0]).not.toHaveProperty('payloadTemplate');
    });

    it('keeps the Mention field editable on Discord webhooks when templates fail to load and clears stale list errors on Edit', async () => {
      getWebhookTemplatesMock.mockRejectedValueOnce(new Error('Templates offline'));
      const updateMock = vi.fn().mockResolvedValueOnce(false);
      const saved = makeWebhook({
        id: 'wh-discord-offline',
        name: 'Discord Ops',
        service: 'discord',
        url: 'https://discord.com/api/webhooks/123/token',
        mention: '@everyone',
      });

      render(() => (
        <WebhookConfig
          webhooks={[saved]}
          onAdd={vi.fn()}
          onUpdate={updateMock}
          onDelete={vi.fn()}
          onTest={vi.fn()}
        />
      ));

      // Trigger a failed list toggle to create a mutationError banner.
      fireEvent.click(screen.getByRole('button', { name: 'Enabled: Discord Ops' }));
      await waitFor(() =>
        expect(screen.getByText(/Could not confirm the change/)).toBeInTheDocument(),
      );

      // Opening Edit clears the stale list error and still shows Mention despite template load failure.
      fireEvent.click(screen.getByRole('button', { name: 'Edit Discord Ops' }));
      expect(screen.queryByText(/Could not confirm the change/)).not.toBeInTheDocument();
      const mentionInput = screen.getByLabelText(/Mention/);
      expect(mentionInput).toHaveValue('@everyone');
      expect(mentionInput).toHaveAttribute('placeholder', '@everyone or <@USER_ID> or <@&ROLE_ID>');
      expect(
        screen.getByText('Discord: Use @everyone, @here, <@USER_ID>, or <@&ROLE_ID>'),
      ).toBeInTheDocument();
    });
  });
});
