import { createSignal } from 'solid-js';
import {
  cleanup,
  fireEvent,
  render,
  renderHook,
  screen,
  waitFor,
  within,
} from '@solidjs/testing-library';
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest';

import { NotificationsAPI, type Webhook } from '@/api/notifications';
import { setOrgID } from '@/utils/apiClient';
import { notificationStore } from '@/stores/notifications';
import { useAlertWebhookDestinationsState } from '@/features/alerts/useAlertWebhookDestinationsState';
import { WebhookConfig } from './WebhookConfig';

vi.mock('@/api/notifications', () => ({
  NotificationsAPI: {
    getWebhookTemplates: vi.fn(),
    createWebhook: vi.fn(),
    updateWebhook: vi.fn(),
    deleteWebhook: vi.fn(),
    testNotification: vi.fn(),
  },
}));
vi.mock('@/stores/notifications', () => ({
  notificationStore: { success: vi.fn(), error: vi.fn() },
}));
vi.mock('@/utils/logger', () => ({ logger: { error: vi.fn() } }));

const webhook: Webhook = {
  id: 'hook-1',
  name: 'First destination',
  url: 'https://example.test/receiver',
  method: 'POST',
  enabled: true,
  service: 'generic',
  headers: { Authorization: '********' },
  customFields: { team: 'ops' },
  template: '{"message":"{{message}}"}',
  mention: 'operators',
  tagFilter: ['department-a'],
  tagFilterMode: 'any',
  minimumSeverity: 'warning',
};
const secondWebhook = { ...webhook, id: 'hook-2', name: 'Second destination' };
const thirdWebhook = { ...webhook, id: 'hook-3', name: 'Third destination' };

function deferred<T>() {
  let resolve!: (value: T) => void;
  let reject!: (reason: Error) => void;
  const promise = new Promise<T>((yes, no) => {
    resolve = yes;
    reject = no;
  });
  return { promise, resolve, reject };
}

function mount(initial: Webhook[] = [webhook]) {
  const { result: owner } = renderHook(() => {
    const [webhooks, setWebhooks] = createSignal(initial);
    return useAlertWebhookDestinationsState({ webhooks, setWebhooks, autoLoad: false });
  });
  const rendered = render(() => (
    <WebhookConfig
      webhooks={owner.webhooks()}
      onAdd={owner.addWebhook}
      onUpdate={owner.updateWebhook}
      onDelete={owner.deleteWebhook}
      onTest={owner.testWebhook}
    />
  ));
  return { owner, unmount: rendered.unmount };
}

function expectListLocked() {
  const list = screen.getByRole('button', { name: 'Disable All' }).closest('.space-y-3')!;
  for (const name of [
    /^Disable All$/,
    /^Enable All$/,
    /^Edit\b/,
    /^Delete\b/,
    /^Enabled:/,
    /^Disabled:/,
    /^Test\b/,
  ]) {
    for (const button of within(list as HTMLElement).queryAllByRole('button', {
      name,
    })) {
      expect(button).toBeDisabled();
    }
  }
}

describe('acknowledged webhook list mutations', () => {
  beforeEach(() => {
    vi.resetAllMocks();
    setOrgID('default');
    vi.mocked(NotificationsAPI.getWebhookTemplates).mockResolvedValue([]);
  });
  afterEach(cleanup);

  it('serialises a bulk change, skips unchanged rows and locks all conflicting controls', async () => {
    const first = deferred<Webhook>();
    const second = deferred<Webhook>();
    vi.mocked(NotificationsAPI.updateWebhook)
      .mockReturnValueOnce(first.promise)
      .mockReturnValueOnce(second.promise);
    const unchanged = { ...thirdWebhook, enabled: false };
    const { owner } = mount([webhook, secondWebhook, unchanged]);
    const disableAll = screen.getByRole('button', { name: 'Disable All' });
    fireEvent.click(disableAll);
    fireEvent.click(disableAll);

    expect(NotificationsAPI.updateWebhook).toHaveBeenCalledTimes(1);
    expect(NotificationsAPI.updateWebhook).toHaveBeenNthCalledWith(
      1,
      'hook-1',
      { ...webhook, enabled: false },
      { expectedOrgID: 'default', retry: false },
    );
    expectListLocked();
    expect(screen.getByRole('button', { name: '+ Add Webhook' })).toBeDisabled();
    expect(screen.getByRole('status')).toHaveTextContent('Saving webhook changes');
    expect(owner.webhooks()).toEqual([webhook, secondWebhook, unchanged]);

    first.resolve({ ...webhook, enabled: false });
    await waitFor(() => expect(NotificationsAPI.updateWebhook).toHaveBeenCalledTimes(2));
    expect(NotificationsAPI.updateWebhook).toHaveBeenNthCalledWith(
      2,
      'hook-2',
      { ...secondWebhook, enabled: false },
      { expectedOrgID: 'default', retry: false },
    );
    expect(owner.webhooks()).toEqual([{ ...webhook, enabled: false }, secondWebhook, unchanged]);
    expect(notificationStore.success).not.toHaveBeenCalled();
    expectListLocked();

    second.resolve({ ...secondWebhook, enabled: false });
    await waitFor(() => expect(screen.queryByRole('status')).not.toBeInTheDocument());
    expect(owner.webhooks().every((entry) => !entry.enabled)).toBe(true);
    expect(screen.getByText('0 of 3 webhooks enabled')).toHaveAttribute('aria-live', 'polite');
    expect(notificationStore.success).not.toHaveBeenCalled();
    expect(NotificationsAPI.updateWebhook).toHaveBeenCalledTimes(2);
    expect(screen.getByRole('button', { name: 'Enable All' })).toBeEnabled();
  });

  it('keeps the saved row unchanged and admits no competing action during a pending toggle', async () => {
    const pending = deferred<Webhook>();
    vi.mocked(NotificationsAPI.updateWebhook).mockReturnValueOnce(pending.promise);
    const { owner } = mount();
    const toggle = screen.getByRole('button', { name: 'Enabled: First destination' });
    fireEvent.click(toggle);
    fireEvent.click(toggle);
    fireEvent.click(screen.getByRole('button', { name: 'Delete First destination' }));
    fireEvent.click(screen.getByRole('button', { name: 'Edit First destination' }));
    fireEvent.click(screen.getByRole('button', { name: '+ Add Webhook' }));
    expect(NotificationsAPI.updateWebhook).toHaveBeenCalledTimes(1);
    expect(NotificationsAPI.deleteWebhook).not.toHaveBeenCalled();
    expect(screen.queryByLabelText('Name')).not.toBeInTheDocument();
    expect(owner.webhooks()).toEqual([webhook]);
    expectListLocked();

    pending.resolve({ ...webhook, enabled: false });
    await waitFor(() => expect(screen.queryByRole('status')).not.toBeInTheDocument());
    expect(owner.webhooks()).toEqual([{ ...webhook, enabled: false }]);
    expect(screen.getByRole('button', { name: 'Disabled: First destination' })).toBeEnabled();
  });

  it('waits for deletion acknowledgement without removing the row or allowing another write', async () => {
    const pending = deferred<{ success: boolean }>();
    vi.mocked(NotificationsAPI.deleteWebhook).mockReturnValueOnce(pending.promise);
    const { owner } = mount();
    fireEvent.click(screen.getByRole('button', { name: 'Delete First destination' }));
    expect(NotificationsAPI.deleteWebhook).not.toHaveBeenCalled();
    const confirm = screen.getByRole('button', { name: 'Confirm delete First destination' });
    fireEvent.click(confirm);
    fireEvent.click(confirm);
    expect(NotificationsAPI.deleteWebhook).toHaveBeenCalledTimes(1);
    expect(owner.webhooks()).toEqual([webhook]);
    expectListLocked();
    expect(screen.getByRole('button', { name: '+ Add Webhook' })).toBeDisabled();

    pending.resolve({ success: true });
    await waitFor(() => expect(screen.queryByText(webhook.name)).not.toBeInTheDocument());
    expect(screen.queryByRole('status')).not.toBeInTheDocument();
    expect(screen.getByRole('button', { name: '+ Add Webhook' })).toBeEnabled();
  });

  it('stops a partially acknowledged bulk change at the first failed write without rollback or retry', async () => {
    vi.mocked(NotificationsAPI.updateWebhook)
      .mockResolvedValueOnce({ ...webhook, enabled: false })
      .mockRejectedValueOnce(new Error('Synthetic receiver detail'));
    const { owner } = mount([webhook, secondWebhook, thirdWebhook]);
    fireEvent.click(screen.getByRole('button', { name: 'Disable All' }));
    await waitFor(() => expect(screen.getByRole('alert')).toBeInTheDocument());
    expect(screen.getByRole('alert')).toHaveTextContent(
      'Some destinations may already have changed',
    );
    expect(screen.getByRole('alert')).toHaveTextContent('Stopped at Second destination.');
    expect(screen.getByRole('alert')).not.toHaveTextContent('Synthetic receiver detail');
    expect(notificationStore.success).not.toHaveBeenCalled();
    expect(notificationStore.error).not.toHaveBeenCalled();
    expect(screen.getByRole('alert').closest('[data-webhook-id]')).toBeNull();
    expect(owner.webhooks()).toEqual([{ ...webhook, enabled: false }, secondWebhook, thirdWebhook]);
    expect(NotificationsAPI.updateWebhook).toHaveBeenCalledTimes(2);
    expect(screen.queryByRole('status')).not.toBeInTheDocument();
    expect(screen.getByRole('button', { name: 'Disable All' })).toBeEnabled();
  });

  it('preserves an open edit draft by refusing list changes until it is saved or cancelled', async () => {
    const { owner } = mount();
    fireEvent.click(screen.getByRole('button', { name: 'Edit First destination' }));
    expect(
      screen.getByText(
        /Changing the URL, headers, custom fields, HTTP method, service or template/,
      ),
    ).toHaveTextContent('stops recovery messages for alerts already sent.');
    fireEvent.input(screen.getByLabelText('Name'), { target: { value: 'Unsaved destination' } });
    expectListLocked();
    fireEvent.click(screen.getByRole('button', { name: 'Enabled: First destination' }));
    fireEvent.click(screen.getByRole('button', { name: 'Disable All' }));
    fireEvent.click(screen.getByRole('button', { name: 'Delete First destination' }));
    expect(NotificationsAPI.updateWebhook).not.toHaveBeenCalled();
    expect(NotificationsAPI.deleteWebhook).not.toHaveBeenCalled();
    expect(owner.webhooks()).toEqual([webhook]);
    expect(screen.getByLabelText('Name')).toHaveValue('Unsaved destination');
    expect(screen.getByLabelText('Custom header 1 value')).toHaveValue('********');
    expect(screen.getByRole('button', { name: 'Update Webhook' })).toBeEnabled();
    fireEvent.click(screen.getByRole('button', { name: 'Cancel' }));
    expect(screen.getByRole('button', { name: 'Enabled: First destination' })).toBeEnabled();
  });

  it('withdraws unsent bulk writes when the editor is unmounted', async () => {
    const pending = deferred<Webhook>();
    vi.mocked(NotificationsAPI.updateWebhook).mockReturnValueOnce(pending.promise);
    const { unmount } = mount([webhook, secondWebhook]);
    fireEvent.click(screen.getByRole('button', { name: 'Disable All' }));
    expect(NotificationsAPI.updateWebhook).toHaveBeenCalledTimes(1);
    unmount();
    pending.resolve({ ...webhook, enabled: false });
    // Drain the promise chain, including the batch continuation, without a timer retry.
    for (let index = 0; index < 10; index++) await Promise.resolve();
    expect(NotificationsAPI.updateWebhook).toHaveBeenCalledTimes(1);
  });

  it('retains a failed deletion and requires a deliberate retry before changing inventory', async () => {
    vi.mocked(NotificationsAPI.deleteWebhook).mockRejectedValueOnce(
      new Error('Delete unavailable'),
    );
    const { owner } = mount();
    fireEvent.click(screen.getByRole('button', { name: 'Delete First destination' }));
    fireEvent.click(screen.getByRole('button', { name: 'Confirm delete First destination' }));
    await waitFor(() => expect(screen.getByRole('alert')).toBeInTheDocument());
    expect(owner.webhooks()).toEqual([webhook]);
    expect(NotificationsAPI.deleteWebhook).toHaveBeenCalledTimes(1);
    expect(screen.getByRole('alert')).toHaveTextContent('Check the configured destinations');
    expect(screen.getByRole('alert').closest('[data-webhook-id]')).toHaveAttribute(
      'data-webhook-id',
      webhook.id,
    );
    expect(notificationStore.error).not.toHaveBeenCalled();

    const retry = deferred<{ success: boolean }>();
    vi.mocked(NotificationsAPI.deleteWebhook).mockReturnValueOnce(retry.promise);
    fireEvent.click(screen.getByRole('button', { name: 'Delete First destination' }));
    fireEvent.click(screen.getByRole('button', { name: 'Confirm delete First destination' }));
    expect(screen.queryByRole('alert')).not.toBeInTheDocument();
    expectListLocked();
    retry.resolve({ success: true });
    await waitFor(() => expect(owner.webhooks()).toEqual([]));
    expect(NotificationsAPI.deleteWebhook).toHaveBeenCalledTimes(2);
    expect(notificationStore.success).toHaveBeenCalledTimes(1);
  });

  it('does not treat an unaccepted deletion response as an acknowledged removal', async () => {
    vi.mocked(NotificationsAPI.deleteWebhook).mockResolvedValueOnce({ success: false });
    const { owner } = mount();
    expect(await owner.deleteWebhook(webhook.id)).toBe(false);
    expect(owner.webhooks()).toEqual([webhook]);
    expect(NotificationsAPI.deleteWebhook).toHaveBeenCalledTimes(1);
  });
});

describe('webhook form entry and exit', () => {
  const template = (service: string, name: string) => ({
    service,
    name,
    label: service,
    urlPattern: '',
    method: 'POST',
    headers: { 'Content-Type': service === 'ntfy' ? 'text/plain' : 'application/json' },
    payloadTemplate: '',
    instructions: '',
  });

  beforeEach(() => {
    vi.resetAllMocks();
    setOrgID('default');
    vi.mocked(NotificationsAPI.getWebhookTemplates).mockResolvedValue([
      template('discord', 'Discord Webhook'),
      template('ntfy', 'ntfy.sh'),
    ]);
  });
  afterEach(cleanup);

  it('renames an untouched destination with the service but keeps a typed name', async () => {
    mount([]);
    fireEvent.click(screen.getByRole('button', { name: '+ Add Webhook' }));
    const pick = async (service: RegExp) => {
      if (!screen.queryAllByRole('button', { pressed: true }).length) {
        const toggle = screen.queryByRole('button', { expanded: false });
        if (toggle) fireEvent.click(toggle);
      }
      const options = await screen.findAllByRole('button', { name: service });
      fireEvent.click(options.find((option) => option.hasAttribute('aria-pressed'))!);
    };
    await pick(/^discord/);
    expect(screen.getByLabelText('Name')).toHaveValue('Discord Webhook');
    await pick(/^ntfy/);
    expect(screen.getByLabelText('Name')).toHaveValue('ntfy.sh');
    fireEvent.input(screen.getByLabelText('Name'), { target: { value: 'My phone' } });
    await pick(/^discord/);
    expect(screen.getByLabelText('Name')).toHaveValue('My phone');
  });

  it('restores the service content type when saved values are cleared', async () => {
    mount([
      {
        ...webhook,
        service: 'ntfy',
        headers: { Authorization: '***REDACTED***', 'Content-Type': '***REDACTED***' },
      },
    ]);
    await Promise.resolve();
    fireEvent.click(screen.getByRole('button', { name: /^Edit/ }));
    fireEvent.input(screen.getByLabelText('Webhook URL'), {
      target: { value: 'https://moved.example.test/topic' },
    });
    fireEvent.click(screen.getByRole('button', { name: 'Clear saved values' }));
    expect(screen.getByLabelText('Custom header 1 value')).toHaveValue('');
    expect(screen.getByLabelText('Custom header 2 value')).toHaveValue('text/plain');
  });

  it('moves focus into the form and back to the webhook that opened it', async () => {
    mount([webhook, secondWebhook]);
    fireEvent.click(screen.getByRole('button', { name: 'Edit Second destination' }));
    const editor = screen.getByRole('group', { name: 'Webhook configuration' });
    expect(within(editor).getByRole('button', { expanded: false })).toHaveFocus();
    const cancel = screen.getByRole('button', { name: 'Cancel' });
    cancel.focus();
    fireEvent.click(cancel);
    expect(screen.getByRole('button', { name: 'Edit Second destination' })).toHaveFocus();
  });

  it('locks every test button while one test is running', () => {
    const noop = async () => true;
    render(() => (
      <WebhookConfig
        webhooks={[webhook, secondWebhook]}
        onAdd={noop}
        onUpdate={noop}
        onDelete={noop}
        onTest={vi.fn()}
        testing="hook-1"
      />
    ));
    expect(screen.getByRole('button', { name: 'Test Second destination' })).toBeDisabled();
  });
  it('keeps the card mounted and restores focus after toggling a webhook', async () => {
    const pending = deferred<Webhook>();
    vi.mocked(NotificationsAPI.updateWebhook).mockReturnValueOnce(pending.promise);
    mount([webhook, secondWebhook]);

    const card = document.querySelector<HTMLElement>('[data-webhook-id="hook-1"]')!;
    const toggle = screen.getByRole('button', { name: 'Enabled: First destination' });
    toggle.focus();
    fireEvent.click(toggle);
    expectListLocked();

    pending.resolve({ ...webhook, enabled: false });
    await waitFor(() =>
      expect(screen.getByRole('button', { name: 'Disabled: First destination' })).toBeEnabled(),
    );

    const updatedToggle = screen.getByRole('button', { name: 'Disabled: First destination' });
    expect(document.querySelector('[data-webhook-id="hook-1"]')).toBe(card);
    expect(updatedToggle).toBe(toggle);
    expect(updatedToggle).toHaveAttribute('aria-pressed', 'false');
    await waitFor(() => expect(document.activeElement).toBe(updatedToggle));
  });

  it('moves focus into delete confirmation, closes on Escape or Cancel, and wraps long names', async () => {
    const longHook = {
      ...webhook,
      name: 'prod_proxmox_eu_west_primary_pagerduty_critical_alerts_webhook',
      tagFilter: ['region:eu-west-production-primary-cluster'],
    };
    mount([longHook]);

    expect(screen.getByRole('button', { name: 'Enable All' })).toHaveClass(
      'disabled:cursor-not-allowed',
      'disabled:opacity-50',
    );
    expect(screen.getByText(longHook.name)).toHaveClass('min-w-0', '[overflow-wrap:anywhere]');
    expect(screen.getByText(longHook.tagFilter[0])).toHaveClass(
      'max-w-full',
      '[overflow-wrap:anywhere]',
    );

    const deleteButton = screen.getByRole('button', { name: `Delete ${longHook.name}` });
    deleteButton.focus();
    fireEvent.click(deleteButton);

    const cancelButton = screen.getByRole('button', { name: `Cancel delete ${longHook.name}` });
    const confirmGroup = screen.getByRole('group', { name: `Delete "${longHook.name}"?` });
    expect(within(confirmGroup).getByText(`Delete "${longHook.name}"?`)).toHaveClass(
      'min-w-0',
      '[overflow-wrap:anywhere]',
    );
    await waitFor(() => expect(document.activeElement).toBe(cancelButton));

    fireEvent.keyDown(confirmGroup, { key: 'Escape' });
    expect(
      screen.queryByRole('group', { name: `Delete "${longHook.name}"?` }),
    ).not.toBeInTheDocument();
    await waitFor(() =>
      expect(document.activeElement).toBe(
        screen.getByRole('button', { name: `Delete ${longHook.name}` }),
      ),
    );

    fireEvent.click(screen.getByRole('button', { name: `Delete ${longHook.name}` }));
    const cancelAgain = screen.getByRole('button', { name: `Cancel delete ${longHook.name}` });
    await waitFor(() => expect(document.activeElement).toBe(cancelAgain));
    fireEvent.click(cancelAgain);
    await waitFor(() =>
      expect(document.activeElement).toBe(
        screen.getByRole('button', { name: `Delete ${longHook.name}` }),
      ),
    );
  });

  it('keeps keyboard focus in the list after a webhook is deleted', async () => {
    vi.mocked(NotificationsAPI.deleteWebhook).mockResolvedValue({ success: true });
    mount([webhook, secondWebhook]);
    const remove = async (name: string) => {
      const ask = screen.getByRole('button', { name: `Delete ${name}` });
      ask.focus();
      fireEvent.click(ask);
      const confirm = screen.getByRole('button', { name: `Confirm delete ${name}` });
      confirm.focus();
      fireEvent.click(confirm);
      await waitFor(() => expect(screen.queryByText(name)).not.toBeInTheDocument());
    };
    await remove('First destination');
    await waitFor(() =>
      expect(screen.getByRole('button', { name: 'Edit Second destination' })).toHaveFocus(),
    );
    await remove('Second destination');
    await waitFor(() =>
      expect(screen.getByRole('button', { name: '+ Add Webhook' })).toHaveFocus(),
    );
  });
});
