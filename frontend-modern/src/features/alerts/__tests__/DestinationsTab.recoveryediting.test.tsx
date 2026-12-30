import { cleanup, fireEvent, render, screen, waitFor } from '@solidjs/testing-library';
import { createMemoryHistory, MemoryRouter, Route } from '@solidjs/router';
import { createSignal } from 'solid-js';
import { afterEach, beforeAll, beforeEach, describe, expect, it, vi } from 'vitest';
import { NotificationsAPI, type NotificationHealth } from '@/api/notifications';
import { notificationStore } from '@/stores/notifications';
import { DEFAULT_LOCALE, setActiveLocale } from '@/i18n';
import { DestinationsTab } from '../tabs/DestinationsTab';
import type { UIAppriseConfig, UIEmailConfig } from '../types';

vi.mock('@/api/notifications', () => ({
  NotificationsAPI: {
    getHealth: vi.fn(),
    getDeliveryLog: vi.fn(),
    getEmailProviders: vi.fn(),
    listRehearsals: vi.fn().mockResolvedValue([]),
    retryTerminalFailures: vi.fn(),
    dismissTerminalFailures: vi.fn(),
  },
}));
vi.mock('@/api/alerts', () => ({ AlertsAPI: { getEvents: vi.fn().mockResolvedValue([]) } }));
vi.mock('@/stores/notifications', () => ({
  notificationStore: { success: vi.fn(), error: vi.fn(), warning: vi.fn() },
}));
vi.mock('@/utils/logger', () => ({ logger: { error: vi.fn() } }));
vi.mock('@/stores/license', () => ({ hasFeature: () => false }));
vi.mock('@/stores/licenseCommercial', () => ({ getUpgradeActionDestination: () => null }));
vi.mock('@/stores/sessionPresentationPolicy', () => ({
  presentationPolicyHidesUpgradePrompts: () => true,
  presentationPolicyIsReadOnly: () => false,
}));
vi.mock('@/stores/alertsActivation', () => ({
  useAlertsActivation: () => ({ config: () => null }),
}));
// Keep the actual tab, delivery hooks, health/log/feedback cards and SMTP editor.
// Unrelated destination transports and their independent network calls are excluded.
vi.mock('../AlertAppriseDestinationsSection', () => ({
  AlertAppriseDestinationsSection: () => null,
}));
vi.mock('../AlertWebhookDestinationsSection', () => ({
  AlertWebhookDestinationsSection: () => null,
}));
vi.mock('../AlertDeadManDestinationSection', () => ({
  AlertDeadManDestinationSection: () => null,
}));
vi.mock('../AlertPushDestinationsSection', () => ({ AlertPushDestinationsSection: () => null }));

const buildEmailConfig = (): UIEmailConfig => ({
  enabled: true,
  from: 'pulse@example.com',
  password: '',
  port: 587,
  provider: 'smtp',
  rateLimit: 60,
  server: 'smtp.example.com',
  startTLS: true,
  tls: true,
  to: ['alerts@example.com'],
  username: 'ops@example.com',
});

const buildAppriseConfig = (): UIAppriseConfig => ({
  apiKey: '',
  apiKeyHeader: 'X-API-KEY',
  cliPath: '/usr/local/bin/apprise',
  configKey: '',
  enabled: true,
  hasApiKey: false,
  mode: 'cli',
  serverUrl: '',
  skipTlsVerify: false,
  targetsText: 'mailto://alerts@example.com',
  timeoutSeconds: 20,
});

function degradedHealth(): NotificationHealth {
  return {
    overallHealthy: false,
    queue: {
      pending: 0,
      sending: 0,
      sent: 12,
      failed: 0,
      deadLetter: 85,
      healthy: false,
      status: 'degraded',
      attentionRequired: 85,
      reasonCodes: ['dead_letter_retained'],
      completedRetentionDays: 7,
      deadLetterRetentionDays: 30,
      countsAreRetentionBounded: true,
      retryAttemptsAffectHealth: false,
      terminalFailuresAffectHealth: true,
      failureClasses7d: {
        authentication: 0,
        rate_limited: 0,
        connectivity: 1,
        tls: 0,
        configuration: 0,
        rejected: 0,
        server_error: 0,
        unknown: 0,
      },
      failureClassesAvailable: true,
      failureClassWindowDays: 7,
    },
  };
}

describe('DestinationsTab recovery while editing SMTP', () => {
  beforeAll(async () => {
    await import('../tabs/DestinationsTabContent');
  });

  it('withdraws saved destination details and all editors during a failed read, then recovers explicitly', async () => {
    const [emailConfig, setEmailConfig] = createSignal(buildEmailConfig());
    const [appriseConfig, setAppriseConfig] = createSignal(buildAppriseConfig());
    const [error, setError] = createSignal<string | null>(null);
    const [loading, setLoading] = createSignal(false);
    const retry = vi.fn();
    render(() => (
      <DestinationsTab
        emailConfig={emailConfig}
        setEmailConfig={setEmailConfig}
        appriseConfig={appriseConfig}
        setAppriseConfig={setAppriseConfig}
        setHasUnsavedChanges={vi.fn()}
        configLoadError={error}
        isRetrying={() => false}
        isLoadingDestinations={loading}
        onRetryLoad={retry}
        webhooks={() => [
          {
            id: 'fixture',
            name: 'Saved receiver name',
            url: 'https://example.test/notify',
            method: 'POST',
            headers: {},
            enabled: true,
          },
        ]}
        deadManPingUrl={() => ''}
        setDeadManPingUrl={vi.fn()}
        pushMinimumSeverity={() => 'all'}
        setPushMinimumSeverity={vi.fn()}
      />
    ));
    await screen.findByRole('textbox', { name: 'SMTP server' });
    await screen.findByText('Saved receiver name');
    setLoading(true);
    expect(screen.queryByRole('textbox', { name: 'SMTP server' })).not.toBeInTheDocument();
    const held = degradedHealth();
    held.queue = {
      ...held.queue,
      status: 'unavailable',
      failed: 0,
      deadLetter: 0,
      attentionRequired: 0,
      reasonCodes: ['notification_configuration_unavailable'],
    };
    vi.mocked(NotificationsAPI.getHealth).mockResolvedValue(held);
    setError('Unable to load notification settings.');
    setLoading(false);
    expect(
      await screen.findByText(
        'Pulse could not load saved notification settings. Restore a configuration backup and restart Pulse. Existing queued notifications are paused. New notifications are not queued.',
      ),
    ).toBeInTheDocument();
    expect(screen.queryByRole('textbox', { name: 'SMTP server' })).not.toBeInTheDocument();
    expect(screen.queryByRole('button', { name: /Test/ })).not.toBeInTheDocument();
    expect(screen.queryByText('Saved receiver name')).not.toBeInTheDocument();
    expect(screen.queryByTestId('delivery-log-destination-state')).toBeNull();
    expect(screen.queryByTestId('delivery-log-jump-destination')).toBeNull();
    expect(
      screen.queryByRole('button', { name: 'Retry retained deliveries' }),
    ).not.toBeInTheDocument();
    fireEvent.click(screen.getByRole('button', { name: /^Retry$/ }));
    expect(retry).toHaveBeenCalledOnce();
    expect(screen.getByText(/Destination details and controls stay hidden/)).toBeInTheDocument();
    setEmailConfig({ ...emailConfig(), server: 'smtp.current.example.test' });
    setError(null);
    expect(await screen.findByRole('textbox', { name: 'SMTP server' })).toHaveValue(
      'smtp.current.example.test',
    );
  });

  beforeEach(() => {
    vi.resetAllMocks();
    setActiveLocale(DEFAULT_LOCALE);
    vi.spyOn(window, 'confirm').mockReturnValue(true);
    vi.mocked(NotificationsAPI.getHealth).mockResolvedValue(degradedHealth());
    vi.mocked(NotificationsAPI.getEmailProviders).mockResolvedValue([]);
    vi.mocked(NotificationsAPI.listRehearsals).mockResolvedValue([]);
    vi.mocked(NotificationsAPI.getDeliveryLog).mockResolvedValue({
      entries: [
        {
          notificationId: 'retained-attempt',
          type: 'webhook',
          destinationId: 'webhook:fixture',
          outcome: 'failed',
          success: false,
          alertIds: ['retained-alert'],
          alertCount: 1,
          attempts: 3,
          timestamp: '2026-09-07T12:00:00Z',
          errorMessage: 'SMTP fixture rejected',
        },
      ],
      windowDays: 7,
      completedRetentionDays: 7,
      deadLetterRetentionDays: 30,
    });
  });
  afterEach(() => {
    cleanup();
    vi.restoreAllMocks();
  });

  it('collapses switched-off email to one line and reveals settings without enabling it', async () => {
    const [emailConfig, setEmailConfig] = createSignal({ ...buildEmailConfig(), enabled: false });
    const [appriseConfig, setAppriseConfig] = createSignal(buildAppriseConfig());
    const dirty = vi.fn();
    render(() => (
      <DestinationsTab
        emailConfig={emailConfig}
        setEmailConfig={setEmailConfig}
        appriseConfig={appriseConfig}
        setAppriseConfig={setAppriseConfig}
        setHasUnsavedChanges={dirty}
        configLoadError={() => null}
        isRetrying={() => false}
        isLoadingDestinations={() => false}
        onRetryLoad={vi.fn()}
        webhooks={() => []}
        deadManPingUrl={() => ''}
        setDeadManPingUrl={vi.fn()}
        pushMinimumSeverity={() => 'all'}
        setPushMinimumSeverity={vi.fn()}
      />
    ));

    await screen.findByText('Send alerts through your SMTP server.');
    expect(screen.queryByRole('textbox', { name: 'SMTP server' })).toBeNull();

    const reveal = screen.getByRole('button', { name: 'Show settings' });
    reveal.focus();
    fireEvent.click(reveal);

    expect(screen.getByRole('textbox', { name: 'SMTP server' })).toBeInTheDocument();
    // The button unmounts, so focus lands on the first revealed control.
    expect(document.activeElement).not.toBe(document.body);
    expect(document.activeElement?.closest('[data-settings-panel]')).not.toBeNull();
    expect(emailConfig().enabled).toBe(false);
    expect(dirty).not.toHaveBeenCalled();
  });

  it.each([
    { health: 'healthy', review: false },
    { health: 'degraded', review: false },
    { health: 'healthy', review: true },
    { health: 'degraded', review: true },
    { health: 'unavailable', review: true },
  ] as const)(
    'keeps delivery activity in place for a review link ($review) with $health status',
    async ({ health, review }) => {
      const history = createMemoryHistory();
      const fragment = review ? '#notification-delivery-activity' : '';
      history.set({ value: '/alerts/notifications' + fragment });
      const reply = degradedHealth();
      if (health === 'healthy') {
        reply.overallHealthy = true;
        reply.queue.status = 'healthy';
        reply.queue.healthy = true;
      }
      let respond!: () => void;
      vi.mocked(NotificationsAPI.getHealth).mockReturnValueOnce(
        new Promise((resolve, reject) => {
          respond = () => {
            if (health === 'unavailable') reject(new Error('missing status'));
            else resolve(reply);
          };
        }),
      );
      const [emailConfig, setEmailConfig] = createSignal(buildEmailConfig());
      const [appriseConfig, setAppriseConfig] = createSignal(buildAppriseConfig());
      const tab = () => (
        <DestinationsTab
          emailConfig={emailConfig}
          setEmailConfig={setEmailConfig}
          appriseConfig={appriseConfig}
          setAppriseConfig={setAppriseConfig}
          setHasUnsavedChanges={vi.fn()}
          configLoadError={() => null}
          isRetrying={() => false}
          isLoadingDestinations={() => false}
          onRetryLoad={vi.fn()}
          webhooks={() => []}
          deadManPingUrl={() => ''}
          setDeadManPingUrl={vi.fn()}
          pushMinimumSeverity={() => 'all'}
          setPushMinimumSeverity={vi.fn()}
        />
      );
      render(() => (
        <MemoryRouter history={history}>
          <Route path="*" component={tab} />
        </MemoryRouter>
      ));

      const smtp = await screen.findByRole('textbox', { name: 'SMTP server' });
      const original = await screen.findByText('SMTP fixture rejected');
      const target = original.closest('#notification-delivery-activity');
      if (review) {
        const order = original.compareDocumentPosition(smtp);
        expect(order & Node.DOCUMENT_POSITION_FOLLOWING).toBeTruthy();
        expect(target).toHaveFocus();
      }
      respond();
      if (health === 'degraded') {
        const retry = await screen.findByRole('button', { name: 'Retry retained deliveries' });
        const log = screen.getByRole('region', { name: 'Recent delivery activity' });
        const order = log.compareDocumentPosition(retry);
        expect(Boolean(order & Node.DOCUMENT_POSITION_FOLLOWING)).toBe(review);
      }
      if (health === 'unavailable') {
        await screen.findByText('Notification delivery status is unavailable');
      }
      const refresh = screen.getByRole('button', { name: 'Refresh delivery status' });
      await waitFor(() => expect(refresh).toHaveAttribute('aria-disabled', 'false'));
      if (review) {
        expect(document.getElementById('notification-delivery-activity')).toBe(target);
        expect(target).toHaveFocus();
      }
      const activity = await screen.findByText('SMTP fixture rejected');
      const activityFollowsSmtp = Boolean(
        smtp.compareDocumentPosition(activity) & Node.DOCUMENT_POSITION_FOLLOWING,
      );
      expect(activityFollowsSmtp).toBe(!review && health === 'healthy');
      let finish!: (status: NotificationHealth) => void;
      vi.mocked(NotificationsAPI.getHealth).mockReturnValueOnce(
        new Promise((resolve) => {
          finish = resolve;
        }),
      );
      const current = document.getElementById('notification-delivery-activity');
      refresh.focus();
      fireEvent.click(refresh);
      smtp.focus();
      expect(smtp).toHaveFocus();
      finish(degradedHealth());
      await screen.findByRole('button', { name: 'Retry retained deliveries' });
      await waitFor(() => expect(NotificationsAPI.getHealth).toHaveBeenCalledTimes(2));
      await waitFor(() => expect(NotificationsAPI.getDeliveryLog).toHaveBeenCalledTimes(2));
      await waitFor(() => expect(screen.getAllByText('SMTP fixture rejected')).toHaveLength(1));
      expect(smtp).toHaveFocus();
      expect(document.getElementById('notification-delivery-activity')).toBe(current);
      const warning = screen.getByRole('button', { name: 'Retry retained deliveries' });
      const warningFollowsSmtp = Boolean(
        smtp.compareDocumentPosition(warning) & Node.DOCUMENT_POSITION_FOLLOWING,
      );
      expect(warningFollowsSmtp).toBe(activityFollowsSmtp);
    },
  );

  it.each(
    (
      [
        ['retryTerminalFailures', 'Retry retained deliveries', 'Confirm retry', 'retry'],
        ['dismissTerminalFailures', 'Dismiss retained failures', 'Confirm dismiss', 'dismiss'],
      ] as const
    ).flatMap(([action, label, confirmLabel, verb]) =>
      (['available', 'unavailable'] as const).map((refresh) => ({
        action,
        label,
        confirmLabel,
        verb,
        refresh,
      })),
    ),
  )(
    'preserves unfinished edits through $action with $refresh refresh',
    async ({ action, label, confirmLabel, verb, refresh }) => {
      const [emailConfig, setEmailConfig] = createSignal(buildEmailConfig());
      const [appriseConfig, setAppriseConfig] = createSignal(buildAppriseConfig());
      const dirty = vi.fn();
      render(() => (
        <DestinationsTab
          emailConfig={emailConfig}
          setEmailConfig={setEmailConfig}
          appriseConfig={appriseConfig}
          setAppriseConfig={setAppriseConfig}
          setHasUnsavedChanges={dirty}
          configLoadError={() => null}
          isRetrying={() => false}
          isLoadingDestinations={() => false}
          onRetryLoad={vi.fn()}
          webhooks={() => []}
          deadManPingUrl={() => ''}
          setDeadManPingUrl={vi.fn()}
          pushMinimumSeverity={() => 'all'}
          setPushMinimumSeverity={vi.fn()}
        />
      ));
      await screen.findByRole('button', { name: label });
      await screen.findByText('SMTP fixture rejected');
      const editor = screen.getByRole('textbox', { name: 'SMTP server' });
      fireEvent.input(editor, { target: { value: 'unfinished.smtp.example' } });
      expect(dirty).toHaveBeenCalledWith(true);
      dirty.mockClear();
      const status = screen.getByRole('status');

      let reject!: (error: Error) => void;
      vi.mocked(NotificationsAPI[action]).mockReturnValueOnce(
        new Promise((_, fail) => {
          reject = fail;
        }),
      );
      fireEvent.click(screen.getByRole('button', { name: label }));
      fireEvent.click(screen.getByRole('button', { name: confirmLabel }));
      editor.focus();
      expect(screen.getByRole('button', { name: label })).toBeDisabled();
      reject(new Error('fixture rejection'));
      await waitFor(() => expect(status).toHaveTextContent('Unable to ' + verb));
      expect(editor).toHaveFocus();
      expect(editor).toHaveValue('unfinished.smtp.example');
      expect(emailConfig().server).toBe('unfinished.smtp.example');
      expect(dirty).not.toHaveBeenCalledWith(false);
      expect(screen.getByText('SMTP fixture rejected')).toBeInTheDocument();
      expect(NotificationsAPI.getDeliveryLog).toHaveBeenCalledTimes(1);

      // Cancelling inline after a failure must not erase that evidence or start work.
      fireEvent.click(screen.getByRole('button', { name: label }));
      fireEvent.click(screen.getByRole('button', { name: 'Cancel' }));
      expect(window.confirm).not.toHaveBeenCalled();
      expect(NotificationsAPI[action]).toHaveBeenCalledTimes(1);
      expect(NotificationsAPI.getHealth).toHaveBeenCalledTimes(1);
      expect(NotificationsAPI.getDeliveryLog).toHaveBeenCalledTimes(1);
      expect(screen.getByRole('button', { name: label })).toBeEnabled();
      expect(screen.getByRole('status')).toBe(status);
      expect(status).toHaveTextContent('Unable to ' + verb);
      expect(editor).toHaveValue('unfinished.smtp.example');
      expect(dirty).not.toHaveBeenCalledWith(false);
      expect(screen.getByText('SMTP fixture rejected')).toBeInTheDocument();

      let accept!: (result: { success: boolean; affected: number }) => void;
      vi.mocked(NotificationsAPI[action]).mockReturnValueOnce(
        new Promise((resolve) => {
          accept = resolve;
        }),
      );
      const healthy = degradedHealth();
      healthy.queue = {
        ...healthy.queue,
        status: 'healthy',
        healthy: true,
        attentionRequired: 0,
        failed: 0,
        deadLetter: 0,
      };
      if (refresh === 'unavailable') {
        vi.mocked(NotificationsAPI.getHealth).mockRejectedValueOnce(
          new Error('health unavailable'),
        );
        vi.mocked(NotificationsAPI.getDeliveryLog).mockRejectedValueOnce(
          new Error('history unavailable'),
        );
      } else {
        vi.mocked(NotificationsAPI.getHealth).mockResolvedValueOnce(healthy);
      }
      vi.mocked(notificationStore.error).mockClear();
      fireEvent.click(screen.getByRole('button', { name: label }));
      fireEvent.click(screen.getByRole('button', { name: confirmLabel }));
      editor.focus();
      accept({ success: true, affected: 85 });
      if (refresh === 'available') {
        await waitFor(() => expect(screen.queryByRole('button', { name: label })).toBeNull());
      } else {
        await screen.findByText('Notification delivery status is unavailable');
        await waitFor(() => expect(screen.queryByRole('button', { name: label })).toBeNull());
        await waitFor(() =>
          expect(screen.getByRole('button', { name: 'Refresh delivery status' })).toBeEnabled(),
        );
      }
      await waitFor(() => expect(NotificationsAPI.getDeliveryLog).toHaveBeenCalledTimes(2));
      expect(screen.getByRole('textbox', { name: 'SMTP server' })).toBe(editor);
      expect(editor).toHaveFocus();
      expect(editor).toHaveValue('unfinished.smtp.example');
      expect(emailConfig().server).toBe('unfinished.smtp.example');
      expect(dirty).not.toHaveBeenCalledWith(false);
      expect(screen.getByRole('status')).toBe(status);
      expect(status).toBeEmptyDOMElement();
      if (refresh === 'unavailable') {
        expect(
          await screen.findByText('Notification delivery status is unavailable'),
        ).toBeInTheDocument();
        expect(
          await screen.findByText(
            'Pulse could not read the delivery log. Refresh to check delivery attempts.',
          ),
        ).toBeInTheDocument();
        expect(screen.queryByText('SMTP fixture rejected')).not.toBeInTheDocument();
      } else {
        expect(screen.getByText('SMTP fixture rejected')).toBeInTheDocument();
      }
      // A failed read must not relabel an accepted mutation as rejected.
      expect(notificationStore.success).toHaveBeenCalledTimes(1);
      expect(notificationStore.error).not.toHaveBeenCalled();
      expect(NotificationsAPI.getHealth).toHaveBeenCalledTimes(2);
      expect(NotificationsAPI[action]).toHaveBeenCalledTimes(2);
    },
  );

  it('jumps from a failed delivery log row to the matching destination settings panel', async () => {
    const scrollIntoView = vi.fn();
    const previousScrollIntoView = Element.prototype.scrollIntoView;
    Object.defineProperty(Element.prototype, 'scrollIntoView', {
      configurable: true,
      writable: true,
      value: scrollIntoView,
    });
    vi.mocked(NotificationsAPI.getDeliveryLog).mockResolvedValueOnce({
      entries: [
        {
          notificationId: 'email-fail-jump',
          type: 'email',
          destinationId: 'destination:email',
          outcome: 'failed',
          success: false,
          alertIds: ['disk-1'],
          alertCount: 1,
          attempts: 1,
          failureClass: 'authentication',
          errorMessage: '535 Authentication failed',
          timestamp: '2026-12-20T03:00:00Z',
        },
      ],
      windowDays: 7,
      completedRetentionDays: 7,
      deadLetterRetentionDays: 30,
    });
    try {
      const [emailConfig, setEmailConfig] = createSignal(buildEmailConfig());
      const [appriseConfig, setAppriseConfig] = createSignal(buildAppriseConfig());
      render(() => (
        <DestinationsTab
          emailConfig={emailConfig}
          setEmailConfig={setEmailConfig}
          appriseConfig={appriseConfig}
          setAppriseConfig={setAppriseConfig}
          setHasUnsavedChanges={vi.fn()}
          configLoadError={() => null}
          isRetrying={() => false}
          isLoadingDestinations={() => false}
          onRetryLoad={vi.fn()}
          webhooks={() => []}
          deadManPingUrl={() => ''}
          setDeadManPingUrl={vi.fn()}
          pushMinimumSeverity={() => 'all'}
          setPushMinimumSeverity={vi.fn()}
        />
      ));

      const jumpButton = await screen.findByRole('button', { name: 'Open settings for Email' });
      fireEvent.click(jumpButton);

      const emailSection = document.getElementById('email-notifications');
      expect(emailSection).not.toBeNull();
      expect(scrollIntoView).toHaveBeenCalledTimes(1);
      expect(document.activeElement).toBe(emailSection);
    } finally {
      if (previousScrollIntoView) {
        Object.defineProperty(Element.prototype, 'scrollIntoView', {
          configurable: true,
          writable: true,
          value: previousScrollIntoView,
        });
      } else {
        Reflect.deleteProperty(Element.prototype, 'scrollIntoView');
      }
    }
  });

  it('jumps from a failing delivery rehearsal destination to the matching destination settings panel', async () => {
    const scrollIntoView = vi.fn();
    const previousScrollIntoView = Element.prototype.scrollIntoView;
    Object.defineProperty(Element.prototype, 'scrollIntoView', {
      configurable: true,
      writable: true,
      value: scrollIntoView,
    });
    vi.mocked(NotificationsAPI.listRehearsals).mockResolvedValueOnce([
      {
        id: 'rehearsal-jump-1',
        createdAt: '2026-12-20T10:12:00Z',
        recoveredAt: '2026-12-20T10:15:00Z',
        level: 'warning',
        tags: ['prod'],
        policy: {
          status: 'passed',
          reason: 'admitted',
          message: 'Delivery is enabled.',
          attempts: 0,
        },
        destinations: [
          {
            id: 'destination:email-hash',
            name: 'Email',
            firing: {
              status: 'failed',
              reason: 'tls',
              message: 'SMTP TLS handshake failed.',
              attempts: 1,
              failureClass: 'tls',
            },
            recovery: {
              status: 'suppressed',
              reason: 'no_receipt',
              message: 'No firing receipt for recovery.',
              attempts: 0,
            },
          },
          {
            id: 'webhook:wh-disabled',
            name: 'Discord Ops',
            firing: {
              status: 'suppressed',
              reason: 'disabled',
              message: 'Destination is currently disabled.',
              attempts: 0,
            },
            recovery: {
              status: 'suppressed',
              reason: 'no_receipt',
              message: 'No firing receipt for recovery.',
              attempts: 0,
            },
          },
        ],
      },
    ]);
    try {
      const [emailConfig, setEmailConfig] = createSignal(buildEmailConfig());
      const [appriseConfig, setAppriseConfig] = createSignal(buildAppriseConfig());
      render(() => (
        <DestinationsTab
          emailConfig={emailConfig}
          setEmailConfig={setEmailConfig}
          appriseConfig={appriseConfig}
          setAppriseConfig={setAppriseConfig}
          setHasUnsavedChanges={vi.fn()}
          configLoadError={() => null}
          isRetrying={() => false}
          isLoadingDestinations={() => false}
          onRetryLoad={vi.fn()}
          webhooks={() => [
            {
              id: 'wh-disabled',
              name: 'Discord Ops',
              url: 'https://discord.com/api/webhooks/1/a',
              method: 'POST',
              service: 'discord',
              enabled: false,
              headers: {},
            },
          ]}
          deadManPingUrl={() => ''}
          setDeadManPingUrl={vi.fn()}
          pushMinimumSeverity={() => 'all'}
          setPushMinimumSeverity={vi.fn()}
        />
      ));

      expect(await screen.findByTestId('rehearsal-summary-failure')).toHaveTextContent(
        'Last rehearsal: 1 failed',
      );
      fireEvent.click(screen.getByText('Rehearse alert delivery'));
      expect(await screen.findByTestId('rehearsal-destination-state')).toHaveTextContent(
        'Disabled',
      );
      const jumpButton = screen.getByRole('button', {
        name: 'Open settings for Email',
      });
      fireEvent.click(jumpButton);

      const emailSection = document.getElementById('email-notifications');
      expect(emailSection).not.toBeNull();
      expect(scrollIntoView).toHaveBeenCalledTimes(1);
      expect(document.activeElement).toBe(emailSection);
    } finally {
      if (previousScrollIntoView) {
        Object.defineProperty(Element.prototype, 'scrollIntoView', {
          configurable: true,
          writable: true,
          value: previousScrollIntoView,
        });
      } else {
        Reflect.deleteProperty(Element.prototype, 'scrollIntoView');
      }
    }
  });

  it('reveals a collapsed disabled Email panel when Open settings is clicked from delivery activity', async () => {
    vi.mocked(NotificationsAPI.getDeliveryLog).mockResolvedValueOnce({
      entries: [
        {
          notificationId: 'email-disabled-jump',
          type: 'email',
          destinationId: 'destination:email',
          outcome: 'failed',
          success: false,
          alertIds: ['disk-1'],
          alertCount: 1,
          attempts: 1,
          failureClass: 'authentication',
          errorMessage: '535 Authentication failed',
          timestamp: '2026-12-20T03:00:00Z',
        },
      ],
      windowDays: 7,
      completedRetentionDays: 7,
      deadLetterRetentionDays: 30,
    });
    const [emailConfig, setEmailConfig] = createSignal({ ...buildEmailConfig(), enabled: false });
    const [appriseConfig, setAppriseConfig] = createSignal(buildAppriseConfig());
    const dirty = vi.fn();
    render(() => (
      <DestinationsTab
        emailConfig={emailConfig}
        setEmailConfig={setEmailConfig}
        appriseConfig={appriseConfig}
        setAppriseConfig={setAppriseConfig}
        setHasUnsavedChanges={dirty}
        configLoadError={() => null}
        isRetrying={() => false}
        isLoadingDestinations={() => false}
        onRetryLoad={vi.fn()}
        webhooks={() => []}
        deadManPingUrl={() => ''}
        setDeadManPingUrl={vi.fn()}
        pushMinimumSeverity={() => 'all'}
        setPushMinimumSeverity={vi.fn()}
      />
    ));

    await screen.findByText('Send alerts through your SMTP server.');
    expect(screen.queryByRole('textbox', { name: 'SMTP server' })).toBeNull();

    fireEvent.click(await screen.findByRole('button', { name: 'Open settings for Email' }));

    expect(await screen.findByRole('textbox', { name: 'SMTP server' })).toBeInTheDocument();
    expect(emailConfig().enabled).toBe(false);
    expect(dirty).not.toHaveBeenCalled();
  });

  it('reveals and focuses a collapsed disabled destination when opened via section hash', async () => {
    const scrollIntoView = vi.fn();
    const previousScrollIntoView = Element.prototype.scrollIntoView;
    Object.defineProperty(Element.prototype, 'scrollIntoView', {
      configurable: true,
      writable: true,
      value: scrollIntoView,
    });
    try {
      const history = createMemoryHistory();
      history.set({ value: '/alerts/notifications#email-notifications' });
      const [emailConfig, setEmailConfig] = createSignal({ ...buildEmailConfig(), enabled: false });
      const [appriseConfig, setAppriseConfig] = createSignal({
        ...buildAppriseConfig(),
        enabled: false,
      });
      const dirty = vi.fn();

      render(() => (
        <MemoryRouter history={history}>
          <Route
            path="/alerts/notifications"
            component={() => (
              <DestinationsTab
                emailConfig={emailConfig}
                setEmailConfig={setEmailConfig}
                appriseConfig={appriseConfig}
                setAppriseConfig={setAppriseConfig}
                setHasUnsavedChanges={dirty}
                configLoadError={() => null}
                isRetrying={() => false}
                isLoadingDestinations={() => false}
                onRetryLoad={vi.fn()}
                webhooks={() => []}
                deadManPingUrl={() => ''}
                setDeadManPingUrl={vi.fn()}
                pushMinimumSeverity={() => 'all'}
                setPushMinimumSeverity={vi.fn()}
              />
            )}
          />
        </MemoryRouter>
      ));

      expect(await screen.findByRole('textbox', { name: 'SMTP server' })).toBeInTheDocument();
      expect(emailConfig().enabled).toBe(false);
      expect(dirty).not.toHaveBeenCalled();
      await Promise.resolve();
      const emailSection = document.getElementById('email-notifications');
      expect(emailSection).not.toBeNull();
      expect(scrollIntoView).toHaveBeenCalledWith({ block: 'start' });
      expect(document.activeElement).toBe(emailSection);
    } finally {
      if (previousScrollIntoView) {
        Object.defineProperty(Element.prototype, 'scrollIntoView', {
          configurable: true,
          writable: true,
          value: previousScrollIntoView,
        });
      } else {
        Reflect.deleteProperty(Element.prototype, 'scrollIntoView');
      }
    }
  });
});
