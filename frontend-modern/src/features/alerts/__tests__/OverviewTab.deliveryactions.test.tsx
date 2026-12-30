import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest';
import { cleanup, fireEvent, render, screen, waitFor } from '@solidjs/testing-library';
import { DEFAULT_LOCALE, setActiveLocale } from '@/i18n';
import { createAlertAcknowledgementRequests } from '@/stores/alertAcknowledgementRequests';
import type { Alert, AlertDeliveryDiagnosis } from '@/types/api';
import type { AlertConfig } from '@/types/alerts';
import type { NotificationHealth } from '@/api/notifications';

vi.mock('@solidjs/router', () => ({
  useLocation: () => ({ hash: '', pathname: '/alerts', search: '', query: {} }),
  A: (props: Record<string, unknown>) => props.children,
}));

const getDeliveryDiagnoses = vi.fn<() => Promise<AlertDeliveryDiagnosis[]>>();
const getConfig = vi.fn<() => Promise<AlertConfig>>();
const activate = vi.fn<() => Promise<{ success: boolean; state: string }>>();

vi.mock('@/api/alerts', () => ({
  AlertsAPI: {
    get getDeliveryDiagnoses() {
      return getDeliveryDiagnoses;
    },
    get getConfig() {
      return getConfig;
    },
    get activate() {
      return activate;
    },
  },
}));

const getHealth = vi.fn<() => Promise<NotificationHealth>>();
const retryTerminalFailures = vi.fn();
const dismissTerminalFailures = vi.fn();

vi.mock('@/api/notifications', () => ({
  NotificationsAPI: {
    get getHealth() {
      return getHealth;
    },
    get retryTerminalFailures() {
      return retryTerminalFailures;
    },
    get dismissTerminalFailures() {
      return dismissTerminalFailures;
    },
  },
}));

vi.mock('@/stores/notifications', () => ({
  notificationStore: { success: vi.fn(), error: vi.fn() },
}));

vi.mock('@/utils/logger', () => ({
  logger: { error: vi.fn() },
}));

vi.mock('@/components/Alerts/InvestigateAlertButton', () => ({
  InvestigateAlertButton: () => null,
}));

import { useAlertsActivation } from '@/stores/alertsActivation';
import { eventBus } from '@/stores/events';
import { notificationStore } from '@/stores/notifications';
import { syncSessionPresentationPolicy } from '@/stores/sessionPresentationPolicy';

import { OverviewTab } from '../OverviewTab';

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

function defaultProps() {
  return {
    overrides: [] as never[],
    activeAlerts: {} as Record<string, Alert>,
    updateAlert: vi.fn(),
    acknowledgementRequests: createAlertAcknowledgementRequests(),
    showQuickTip: () => false,
    dismissQuickTip: vi.fn(),
    showAcknowledged: () => true,
    setShowAcknowledged: vi.fn(),
    alertsDisabled: () => false,
  };
}

// The delivery warning shows up on the alerts overview, so the actions that
// clear it must be there too. A warning whose only remedy lives on another
// tab is the complaint in #1812.
describe('OverviewTab delivery health actions', () => {
  beforeEach(() => {
    setActiveLocale(DEFAULT_LOCALE);
    eventBus.emit('org_switched', 'default');
    getDeliveryDiagnoses.mockReset();
    getDeliveryDiagnoses.mockResolvedValue([]);
    getConfig.mockReset();
    activate.mockReset();
    getHealth.mockReset();
    retryTerminalFailures.mockReset();
    dismissTerminalFailures.mockReset();
    vi.mocked(notificationStore.success).mockClear();
    vi.mocked(notificationStore.error).mockClear();
  });

  afterEach(() => {
    syncSessionPresentationPolicy({ requiresAuth: false });
    cleanup();
    vi.restoreAllMocks();
    setActiveLocale(DEFAULT_LOCALE);
  });

  it('offers retry and dismiss on the overview delivery warning', async () => {
    getHealth.mockResolvedValue(degradedHealth());

    render(() => <OverviewTab {...defaultProps()} />);

    await waitFor(() => {
      expect(screen.getByRole('alert')).toBeTruthy();
    });
    expect(screen.getByRole('button', { name: 'Retry retained deliveries' })).toBeTruthy();
    expect(screen.getByRole('button', { name: 'Dismiss retained failures' })).toBeTruthy();
    expect(screen.queryByRole('button', { name: 'Refresh delivery status' })).toBeNull();
    expect(screen.getByRole('alert')).toHaveTextContent('Connectivity failure (1)');
  });
  for (const action of [
    {
      name: 'Retry retained deliveries',
      confirmName: 'Confirm retry',
      api: retryTerminalFailures,
    },
    {
      name: 'Dismiss retained failures',
      confirmName: 'Confirm dismiss',
      api: dismissTerminalFailures,
    },
  ]) {
    it(`does not mutate or refresh when ${action.name} is cancelled inline`, async () => {
      getHealth.mockResolvedValue(degradedHealth());
      const confirmation = vi.spyOn(window, 'confirm');
      render(() => <OverviewTab {...defaultProps()} />);
      fireEvent.click(await screen.findByRole('button', { name: action.name }));
      expect(screen.getByTestId('delivery-health-confirm')).toBeInTheDocument();
      fireEvent.click(screen.getByRole('button', { name: 'Cancel' }));

      expect(confirmation).not.toHaveBeenCalled();
      expect(screen.queryByTestId('delivery-health-confirm')).toBeNull();
      expect(action.api).not.toHaveBeenCalled();
      expect(getHealth).toHaveBeenCalledTimes(1);
      expect(screen.getByRole('alert')).toBeTruthy();
    });

    it(`retains attention and enables another attempt when ${action.name} fails`, async () => {
      getHealth.mockResolvedValue(degradedHealth());
      const confirmation = vi.spyOn(window, 'confirm');
      action.api.mockRejectedValue(new Error('queue action unavailable'));
      render(() => <OverviewTab {...defaultProps()} />);
      fireEvent.click(await screen.findByRole('button', { name: action.name }));
      fireEvent.click(screen.getByRole('button', { name: action.confirmName }));

      await waitFor(() => expect(notificationStore.error).toHaveBeenCalledOnce());
      expect(confirmation).not.toHaveBeenCalled();
      expect(notificationStore.success).not.toHaveBeenCalled();
      expect(getHealth).toHaveBeenCalledTimes(1);
      expect(screen.getByRole('alert')).toHaveTextContent('Connectivity failure (1)');
      expect(screen.getByRole('button', { name: action.name })).not.toBeDisabled();
    });

    it(`keeps health visibly unknown after ${action.name} succeeds but refresh fails`, async () => {
      getHealth
        .mockResolvedValueOnce(degradedHealth())
        .mockRejectedValueOnce(new Error('health unavailable'));
      action.api.mockResolvedValue({ affected: 85 });
      render(() => <OverviewTab {...defaultProps()} />);
      fireEvent.click(await screen.findByRole('button', { name: action.name }));
      fireEvent.click(screen.getByRole('button', { name: action.confirmName }));

      const refresh = await screen.findByRole('button', { name: 'Refresh delivery status' });
      expect(screen.getByRole('alert')).toBeTruthy();
      expect(notificationStore.success).toHaveBeenCalledOnce();
      expect(notificationStore.error).not.toHaveBeenCalled();

      const healthy = degradedHealth();
      healthy.overallHealthy = true;
      healthy.queue = {
        ...healthy.queue,
        status: 'healthy',
        healthy: true,
        attentionRequired: 0,
        deadLetter: 0,
      };
      getHealth.mockResolvedValueOnce(healthy);
      await waitFor(() => expect(refresh).not.toBeDisabled());
      fireEvent.click(refresh);
      await waitFor(() => expect(screen.queryByRole('alert')).toBeNull());
      expect(getHealth).toHaveBeenCalledTimes(3);
      expect(action.api).toHaveBeenCalledOnce();
    });

    it(`keeps both actions disabled until ${action.name} and its health refresh finish`, async () => {
      const healthy = degradedHealth();
      healthy.overallHealthy = true;
      healthy.queue = {
        ...healthy.queue,
        status: 'healthy',
        healthy: true,
        attentionRequired: 0,
        deadLetter: 0,
      };
      let completeAction!: (value: { affected: number }) => void;
      let completeHealth!: (value: NotificationHealth) => void;
      action.api.mockReturnValue(
        new Promise((resolve) => {
          completeAction = resolve;
        }),
      );
      getHealth.mockResolvedValueOnce(degradedHealth()).mockReturnValueOnce(
        new Promise((resolve) => {
          completeHealth = resolve;
        }),
      );
      render(() => <OverviewTab {...defaultProps()} />);
      fireEvent.click(await screen.findByRole('button', { name: action.name }));
      fireEvent.click(screen.getByRole('button', { name: action.confirmName }));

      const expectActionsDisabled = () => {
        const buttons = screen.getByRole('alert').querySelectorAll('button');
        expect(buttons.length).toBe(2);
        for (const button of buttons) expect(button).toBeDisabled();
      };
      expectActionsDisabled();
      expect(getHealth).toHaveBeenCalledTimes(1);
      completeAction({ affected: 85 });
      await waitFor(() => expect(getHealth).toHaveBeenCalledTimes(2));
      expectActionsDisabled();
      expect(screen.getByRole('alert')).toBeTruthy();

      completeHealth(healthy);
      await waitFor(() => expect(screen.queryByRole('alert')).toBeNull());
      expect(action.api).toHaveBeenCalledOnce();
      expect(notificationStore.success).toHaveBeenCalledOnce();
      expect(notificationStore.error).not.toHaveBeenCalled();
    });
  }

  it('skips GET /api/notifications/health for monitoring:read tokens and non-admin viewers so no false unavailable alert appears', async () => {
    getHealth.mockRejectedValue(new Error('Forbidden'));

    syncSessionPresentationPolicy({
      requiresAuth: true,
      tokenScopes: ['monitoring:read'],
      settingsCapabilities: { infrastructureRead: false, discoveryRead: false } as never,
    });
    const tokenView = render(() => <OverviewTab {...defaultProps()} />);
    await Promise.resolve();
    expect(getHealth).not.toHaveBeenCalled();
    expect(screen.queryByText('Notification delivery status is unavailable')).toBeNull();
    tokenView.unmount();

    syncSessionPresentationPolicy({
      requiresAuth: true,
      settingsCapabilities: { infrastructureRead: false, discoveryRead: false } as never,
    });
    render(() => <OverviewTab {...defaultProps()} />);
    await Promise.resolve();
    expect(getHealth).not.toHaveBeenCalled();
    expect(screen.queryByText('Notification delivery status is unavailable')).toBeNull();
  });

  it('loads delivery health for org managers while withholding instance-admin retry and dismiss buttons', async () => {
    getHealth.mockResolvedValue(degradedHealth());
    syncSessionPresentationPolicy({
      requiresAuth: true,
      settingsCapabilities: { infrastructureRead: true, discoveryRead: false } as never,
    });

    render(() => <OverviewTab {...defaultProps()} />);

    await waitFor(() => {
      expect(screen.getByRole('alert')).toBeTruthy();
    });
    expect(getHealth).toHaveBeenCalledTimes(1);
    expect(screen.queryByRole('button', { name: 'Retry retained deliveries' })).toBeNull();
    expect(screen.queryByRole('button', { name: 'Dismiss retained failures' })).toBeNull();
  });

  it('refreshes active alert delivery diagnoses immediately after turning delivery on from the paused banner', async () => {
    getHealth.mockResolvedValue({
      overallHealthy: true,
      queue: {
        ...degradedHealth().queue,
        healthy: true,
        status: 'healthy',
        deadLetter: 0,
        attentionRequired: 0,
      },
      destinations: { available: true, enabledCount: 1 },
    });
    getConfig
      .mockResolvedValueOnce({ enabled: true, activationState: 'pending_review' } as AlertConfig)
      .mockResolvedValueOnce({ enabled: true, activationState: 'active' } as AlertConfig);
    activate.mockResolvedValue({ success: true, state: 'active' });
    getDeliveryDiagnoses
      .mockResolvedValueOnce([
        {
          alertId: 'a1',
          alertIdentifier: 'a1',
          status: 'suppressed',
          reason: 'notifications_inactive',
        } as AlertDeliveryDiagnosis,
      ])
      .mockResolvedValueOnce([
        {
          alertId: 'a1',
          alertIdentifier: 'a1',
          status: 'would_send',
          reason: 'ready',
        } as AlertDeliveryDiagnosis,
      ]);

    const activationStore = useAlertsActivation();
    await activationStore.refreshConfig();

    const alert: Alert = {
      id: 'a1',
      resourceId: 'vm-101',
      resourceName: 'db-primary',
      type: 'cpu',
      level: 'warning',
      message: 'CPU usage high',
      startTime: new Date().toISOString(),
      acknowledged: false,
      node: 'pve1',
    } as Alert;

    render(() => <OverviewTab {...defaultProps()} activeAlerts={{ a1: alert }} />);

    await waitFor(() => {
      expect(getDeliveryDiagnoses).toHaveBeenCalledTimes(1);
    });
    const activateButton = await screen.findByRole('button', { name: 'Turn on delivery' });
    fireEvent.click(activateButton);

    await waitFor(() => {
      expect(getDeliveryDiagnoses).toHaveBeenCalledTimes(2);
    });

    fireEvent.click(screen.getByRole('button', { name: /More: db-primary/i }));
    expect(await screen.findByText('Notification pending')).toBeInTheDocument();
    expect(screen.queryByText('Notification delivery not turned on')).toBeNull();
  });
});
