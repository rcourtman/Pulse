import { cleanup, fireEvent, render, screen, waitFor } from '@solidjs/testing-library';
import { createSignal } from 'solid-js';
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest';

import { AlertsAPI } from '@/api/alerts';
import { AlertIntentPoliciesAPI } from '@/api/alertIntentPolicies';
import { NotificationsAPI, type Webhook } from '@/api/notifications';
import { syncSessionPresentationPolicy } from '@/stores/sessionPresentationPolicy';
import { createDefaultAppriseConfig, createDefaultEmailConfig } from '../helpers';
import { AlertIntentPolicyPanel } from '../AlertIntentPolicyPanel';
import { DestinationsTabContent } from '../tabs/DestinationsTabContent';

vi.mock('@/api/alerts', () => ({
  AlertsAPI: {
    getDeadManStatus: vi.fn(),
    getEvents: vi.fn(),
  },
}));

vi.mock('@/api/alertIntentPolicies', () => ({
  AlertIntentPoliciesAPI: {
    get: vi.fn(),
    update: vi.fn(),
    preview: vi.fn(),
  },
}));

vi.mock('@/api/notifications', () => ({
  NotificationsAPI: {
    getHealth: vi.fn(),
    getDeliveryLog: vi.fn(),
    getEmailProviders: vi.fn(),
    getWebhookTemplates: vi.fn(),
    listRehearsals: vi.fn(),
    getRehearsal: vi.fn(),
    startRehearsal: vi.fn(),
    recoverRehearsal: vi.fn(),
    testNotification: vi.fn(),
    testWebhook: vi.fn(),
    createWebhook: vi.fn(),
    updateWebhook: vi.fn(),
    deleteWebhook: vi.fn(),
    getWebhooks: vi.fn(),
  },
}));

vi.mock('@/stores/license', () => ({
  hasFeature: (feature: string) => feature === 'relay',
}));

vi.mock('@/stores/alertsActivation', () => ({
  useAlertsActivation: () => ({
    config: () => ({ enabled: true }),
    activationState: () => 'active',
    detectionEnabled: () => true,
    notificationDeliveryEnabled: () => true,
    isWritingActivation: () => false,
    activate: vi.fn(),
  }),
}));

const sampleWebhook: Webhook = {
  id: 'wh-1',
  name: 'Ops Discord',
  url: 'https://hooks.example.test/ops',
  method: 'POST',
  service: 'discord',
  enabled: true,
  headers: {},
  minimumSeverity: 'warning',
  tagFilter: ['prod'],
};

function renderDestinations() {
  const [emailConfig, setEmailConfig] = createSignal({
    ...createDefaultEmailConfig(),
    enabled: true,
    server: 'smtp.example.test',
    port: 587,
    from: 'pulse@example.test',
    to: ['oncall@example.test'],
    tagFilter: ['prod'],
  });
  const [appriseConfig, setAppriseConfig] = createSignal({
    ...createDefaultAppriseConfig(),
    enabled: true,
    mode: 'http' as const,
    serverUrl: 'https://apprise.example.test/notify',
    targetsText: 'tgram://token/chat',
  });
  const [webhooks, setWebhooks] = createSignal<Webhook[]>([sampleWebhook]);
  const [pingUrl, setPingUrl] = createSignal('***REDACTED***');
  const [pushSeverity, setPushSeverity] = createSignal<'all' | 'critical'>('all');
  const setHasUnsavedChanges = vi.fn();

  const view = render(() => (
    <DestinationsTabContent
      emailConfig={emailConfig}
      setEmailConfig={setEmailConfig}
      appriseConfig={appriseConfig}
      setAppriseConfig={setAppriseConfig}
      configLoadError={() => null}
      isRetrying={() => false}
      isLoadingDestinations={() => false}
      onRetryLoad={vi.fn()}
      webhooks={webhooks}
      setWebhooks={setWebhooks}
      hasUnsavedChanges={() => false}
      setHasUnsavedChanges={setHasUnsavedChanges}
      deadManPingUrl={pingUrl}
      setDeadManPingUrl={setPingUrl}
      deadManSavedConfigured={() => true}
      pushMinimumSeverity={pushSeverity}
      setPushMinimumSeverity={setPushSeverity}
    />
  ));

  return { view, setHasUnsavedChanges };
}

describe('Alerts destinations and intent-policy write-scope gating', () => {
  beforeEach(() => {
    vi.resetAllMocks();
    syncSessionPresentationPolicy(null);
    vi.mocked(NotificationsAPI.getHealth).mockResolvedValue({
      queue: {
        pending: 0,
        sending: 0,
        sent: 5,
        failed: 0,
        deadLetter: 0,
        healthy: true,
        status: 'healthy',
        attentionRequired: 0,
        reasonCodes: [],
      },
    } as never);
    vi.mocked(NotificationsAPI.getDeliveryLog).mockResolvedValue({ entries: [] } as never);
    vi.mocked(NotificationsAPI.getEmailProviders).mockResolvedValue([]);
    vi.mocked(NotificationsAPI.getWebhookTemplates).mockResolvedValue([]);
    vi.mocked(NotificationsAPI.listRehearsals).mockResolvedValue([]);
    vi.mocked(AlertsAPI.getEvents).mockResolvedValue([] as never);
    vi.mocked(AlertsAPI.getDeadManStatus).mockResolvedValue({
      configured: true,
      state: 'healthy',
      heartbeatIntervalSeconds: 60,
      recommendedGraceSeconds: 180,
      consecutiveFailures: 0,
      lastSuccessAt: '2026-12-16T11:55:00Z',
    } as never);
    vi.mocked(AlertIntentPoliciesAPI.get).mockResolvedValue({
      defaults: {
        offlineGraceSeconds: 30,
        honorOperatorState: true,
      },
      resources: {},
    } as never);
  });

  afterEach(() => {
    syncSessionPresentationPolicy(null);
    cleanup();
  });

  it('keeps destinations, rehearsals, and watchdog readable while gating all write/test controls for monitoring:read + settings:read tokens', async () => {
    syncSessionPresentationPolicy({
      requiresAuth: true,
      tokenScopes: ['monitoring:read', 'settings:read'],
      settingsCapabilities: {
        infrastructureRead: true,
        alertPolicyWrite: false,
        relayRead: true,
      } as never,
    });

    renderDestinations();

    const notice = await screen.findByTestId('alerts-destinations-readonly-notice');
    expect(notice).toHaveTextContent('Read only. Ask an administrator');
    const summary = screen.getByText('Required permissions');
    expect(summary.closest('details')).not.toHaveAttribute('open');
    fireEvent.click(summary);
    expect(summary.closest('details')).toHaveAttribute('open');
    expect(notice).toHaveTextContent('settings:write');
    expect(notice).toHaveTextContent('monitoring:write');

    // Webhooks remain inspectable without Add/Edit/Delete/Test/Toggle controls.
    expect(screen.getByText('Ops Discord')).toBeInTheDocument();
    expect(screen.getByText(/1 of 1 webhooks enabled/)).toBeInTheDocument();
    expect(screen.queryByText('1 configured')).not.toBeInTheDocument();
    expect(screen.queryByText(/Discord, Telegram, Slack/)).not.toBeInTheDocument();
    expect(screen.getByText('https://hooks.example.test/ops')).toBeInTheDocument();
    expect(screen.queryByRole('button', { name: /\+ Add Webhook/i })).toBeNull();
    expect(screen.queryByRole('button', { name: /Test Ops Discord/i })).toBeNull();
    expect(screen.queryByRole('button', { name: /Edit Ops Discord/i })).toBeNull();
    expect(screen.queryByRole('button', { name: /Delete Ops Discord/i })).toBeNull();
    expect(screen.queryByRole('button', { name: /Disable all/i })).toBeNull();

    // Email and Apprise remain visible with disabled inputs and no Test buttons.
    expect(screen.getByDisplayValue('smtp.example.test')).toBeDisabled();
    expect(screen.queryByRole('button', { name: /Test Email/i })).toBeNull();
    expect(screen.getByDisplayValue('https://apprise.example.test/notify')).toBeDisabled();
    expect(screen.queryByRole('button', { name: /Send Test/i })).toBeNull();

    // Watchdog status stays readable and refreshable, while URL editing and Remove are gated.
    expect(screen.getByLabelText(/Healthchecks-compatible success ping URL/i)).toBeDisabled();
    expect(screen.queryByRole('button', { name: 'Remove' })).toBeNull();

    // Push severity selector is disabled without settings:write.
    expect(document.getElementById('alert-push-minimum-severity')).toBeDisabled();

    // Rehearsal section hides Send rehearsal alert while keeping inspection open.
    fireEvent.click(screen.getByText('Rehearse alert delivery'));
    expect(await screen.findByTestId('rehearsal-readonly-notice')).toHaveTextContent(
      'settings:write',
    );
    expect(screen.queryByRole('button', { name: 'Send rehearsal alert' })).toBeNull();
  });

  it('splits destination and watchdog editability for partial write-scope tokens', async () => {
    // 1. monitoring:write without settings:write -> watchdog editable, destinations read-only
    syncSessionPresentationPolicy({
      requiresAuth: true,
      tokenScopes: ['monitoring:read', 'monitoring:write', 'settings:read'],
      settingsCapabilities: {
        infrastructureRead: true,
        alertPolicyWrite: true,
        relayRead: false,
      } as never,
    });

    const first = renderDestinations();
    expect(await screen.findByTestId('alerts-destinations-readonly-notice')).toHaveTextContent(
      'can update the external watchdog',
    );
    const watchOnly = screen.getByTestId('alerts-destinations-readonly-notice');
    expect(watchOnly).toHaveTextContent('settings:write');
    expect(watchOnly).not.toHaveTextContent('monitoring:write');
    expect(screen.queryByRole('button', { name: /\+ Add Webhook/i })).toBeNull();
    expect(screen.getByLabelText(/Healthchecks-compatible success ping URL/i)).toBeEnabled();
    expect(screen.getByRole('button', { name: 'Remove' })).toBeEnabled();
    first.view.unmount();

    // 2. settings:write without monitoring:write -> destinations editable, watchdog read-only
    syncSessionPresentationPolicy({
      requiresAuth: true,
      tokenScopes: ['monitoring:read', 'settings:read', 'settings:write'],
      settingsCapabilities: {
        infrastructureRead: true,
        alertPolicyWrite: false,
        relayRead: true,
      } as never,
    });

    renderDestinations();
    expect(await screen.findByTestId('alerts-destinations-readonly-notice')).toHaveTextContent(
      'Ask an administrator to change the external watchdog.',
    );
    const destinationsOnly = screen.getByTestId('alerts-destinations-readonly-notice');
    expect(destinationsOnly).toHaveTextContent('monitoring:write');
    expect(destinationsOnly).not.toHaveTextContent('settings:write');
    expect(screen.getByRole('button', { name: /\+ Add Webhook/i })).toBeEnabled();
    expect(screen.getByRole('button', { name: /Test Email/i })).toBeEnabled();
    expect(screen.getByDisplayValue('smtp.example.test')).toBeEnabled();
    expect(screen.getByLabelText(/Healthchecks-compatible success ping URL/i)).toBeDisabled();
    expect(screen.queryByRole('button', { name: 'Remove' })).toBeNull();
  });

  it('keeps AlertIntentPolicyPanel save controls hidden for tokens lacking monitoring:write while preserving policy inspection', async () => {
    syncSessionPresentationPolicy({
      requiresAuth: true,
      tokenScopes: ['monitoring:read', 'settings:read'],
      settingsCapabilities: {
        infrastructureRead: true,
        alertPolicyWrite: false,
      } as never,
    });

    render(() => <AlertIntentPolicyPanel resources={[]} />);
    fireEvent.click(screen.getByRole('button', { name: /Configure policies/i }));

    await waitFor(() => expect(AlertIntentPoliciesAPI.get).toHaveBeenCalledTimes(1));
    expect(screen.queryByRole('button', { name: /Save defaults/i })).toBeNull();
    expect(screen.queryByRole('button', { name: /Save override/i })).toBeNull();
  });
});
