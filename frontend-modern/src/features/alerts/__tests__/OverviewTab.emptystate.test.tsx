import { afterEach, describe, expect, it, vi } from 'vitest';
import { cleanup, fireEvent, render, screen, waitFor } from '@solidjs/testing-library';
import { DEFAULT_LOCALE, setActiveLocale } from '@/i18n';

vi.mock('@solidjs/router', () => ({
  useLocation: () => ({ hash: '', pathname: '/alerts', search: '', query: {} }),
  A: (props: Record<string, unknown>) => props.children,
}));

const getConfigMock = vi.hoisted(() => vi.fn());
const activateMock = vi.hoisted(() => vi.fn());
const updateConfigMock = vi.hoisted(() => vi.fn());
const getHealthMock = vi.hoisted(() => vi.fn());

vi.mock('@/api/alerts', () => ({
  AlertsAPI: { getConfig: getConfigMock, activate: activateMock, updateConfig: updateConfigMock },
}));

vi.mock('@/api/notifications', () => ({
  NotificationsAPI: {
    getHealth: getHealthMock,
    retryTerminalFailures: vi.fn(),
    dismissTerminalFailures: vi.fn(),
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

import { OverviewTab } from '../OverviewTab';
import { createAlertAcknowledgementRequests } from '@/stores/alertAcknowledgementRequests';
import { useAlertsActivation } from '@/stores/alertsActivation';
import { eventBus } from '@/stores/events';
import { notificationStore } from '@/stores/notifications';
import { setOrgID } from '@/utils/apiClient';

function defaultProps(overrides: Record<string, unknown> = {}) {
  return {
    overrides: [] as never[],
    activeAlerts: {} as Record<string, never>,
    updateAlert: vi.fn(),
    acknowledgementRequests: createAlertAcknowledgementRequests(),
    showQuickTip: () => false,
    dismissQuickTip: vi.fn(),
    showAcknowledged: () => false,
    setShowAcknowledged: vi.fn(),
    alertsDisabled: () => false,
    ...overrides,
  };
}

describe('OverviewTab empty state', () => {
  afterEach(() => {
    cleanup();
    setActiveLocale(DEFAULT_LOCALE);
  });

  it('shows "No active alerts" when alerts are enabled and none exist', () => {
    setActiveLocale(DEFAULT_LOCALE);
    render(() => <OverviewTab {...defaultProps()} />);

    expect(screen.getByText('No active alerts')).toBeInTheDocument();
    expect(
      screen.getByText('Alerts will appear here when thresholds are exceeded'),
    ).toBeInTheDocument();
    expect(screen.queryByText('Alerting is paused')).not.toBeInTheDocument();
  });

  it('shows "Alerting is paused" when alerts are disabled', () => {
    setActiveLocale(DEFAULT_LOCALE);
    render(() => <OverviewTab {...defaultProps({ alertsDisabled: () => true })} />);

    expect(screen.getByText('Alerting is paused')).toBeInTheDocument();
    expect(
      screen.getByText('Toggle alerts on to resume monitoring and unlock configuration tabs'),
    ).toBeInTheDocument();
    expect(screen.queryByText('No active alerts')).not.toBeInTheDocument();
  });

  it('localizes the enabled and paused empty states through the active locale', () => {
    setActiveLocale('es');
    const { unmount } = render(() => <OverviewTab {...defaultProps()} />);

    expect(screen.getByText('No hay alertas activas')).toBeInTheDocument();
    expect(
      screen.getByText('Las alertas aparecerán aquí cuando se superen los umbrales'),
    ).toBeInTheDocument();
    expect(screen.queryByText('No active alerts')).not.toBeInTheDocument();

    unmount();

    render(() => <OverviewTab {...defaultProps({ alertsDisabled: () => true })} />);

    expect(screen.getByText('Las alertas están pausadas')).toBeInTheDocument();
    expect(
      screen.getByText(
        'Activa las alertas para reanudar la monitorización y desbloquear las pestañas de configuración',
      ),
    ).toBeInTheDocument();
    expect(screen.queryByText('Alerting is paused')).not.toBeInTheDocument();
  });
});

// Runs last: it loads the shared activation store, which the empty-state tests
// above rely on staying unloaded.
describe('OverviewTab delivery paused banner', () => {
  afterEach(() => {
    cleanup();
    setOrgID(null);
    eventBus.emit('org_switched');
  });

  it.each([
    ['a fresh install', { enabled: true, activationState: 'pending_review' }],
    [
      'an install whose delivery was switched off',
      { enabled: true, activationState: 'pending_review', activationTime: '2026-10-01T09:00:00Z' },
    ],
  ])('says only that delivery is off for %s', async (_case, config) => {
    getConfigMock.mockResolvedValue(config);
    await useAlertsActivation().refreshConfig();

    render(() => <OverviewTab {...defaultProps()} />);

    expect(screen.getByText(/Notification delivery is turned off\./)).toBeInTheDocument();
    expect(screen.queryByText(/for this install yet/)).not.toBeInTheDocument();
  });

  it('keeps the new workspace resume button usable while the old request is outstanding', async () => {
    setOrgID('west');
    getConfigMock.mockClear();
    getConfigMock.mockResolvedValue({ enabled: true, activationState: 'pending_review' });
    let finishOutgoing!: (result: { success: boolean }) => void;
    activateMock.mockReturnValueOnce(
      new Promise<{ success: boolean }>((resolve) => {
        finishOutgoing = resolve;
      }),
    );
    const store = useAlertsActivation();
    await store.refreshConfig();
    render(() => <OverviewTab {...defaultProps()} />);

    const resume = () => screen.getByRole('button', { name: 'Turn on delivery' });
    fireEvent.click(resume());
    expect(resume()).toBeDisabled();
    setOrgID('east');
    eventBus.emit('org_switched', 'east');
    await store.refreshConfig();
    expect(resume()).toBeEnabled();

    finishOutgoing({ success: true });
    await Promise.resolve();
    expect(getConfigMock).toHaveBeenCalledTimes(2);
    expect(resume()).toBeEnabled();
    expect(notificationStore.success).not.toHaveBeenCalled();
    expect(notificationStore.error).not.toHaveBeenCalled();
  });

  it('reports activation failure when Turn on delivery fails from the paused banner', async () => {
    vi.mocked(notificationStore.success).mockClear();
    vi.mocked(notificationStore.error).mockClear();
    getConfigMock.mockReset();
    activateMock.mockReset();
    getConfigMock.mockResolvedValue({ enabled: true, activationState: 'pending_review' });
    activateMock.mockRejectedValueOnce(new Error('server error'));
    const store = useAlertsActivation();
    await store.refreshConfig();

    render(() => <OverviewTab {...defaultProps()} />);
    const resume = screen.getByRole('button', { name: 'Turn on delivery' });
    fireEvent.click(resume);

    await waitFor(() =>
      expect(notificationStore.error).toHaveBeenCalledWith(
        'Unable to enable notifications. Please try again.',
      ),
    );
    expect(notificationStore.success).not.toHaveBeenCalled();
    expect(resume).toBeEnabled();
    expect(screen.getByText('Notifications are paused')).toBeInTheDocument();
  });

  it('turns detection and delivery back on with confirmation from the detection-off banner', async () => {
    vi.mocked(notificationStore.success).mockClear();
    vi.mocked(notificationStore.error).mockClear();
    getConfigMock.mockReset();
    activateMock.mockReset();
    updateConfigMock.mockReset();
    getConfigMock
      .mockResolvedValueOnce({ enabled: false, activationState: 'active' })
      .mockResolvedValueOnce({ enabled: false, activationState: 'active' })
      .mockResolvedValueOnce({ enabled: true, activationState: 'active' });
    activateMock.mockResolvedValueOnce({ success: true, state: 'active' });
    updateConfigMock.mockResolvedValueOnce({ success: true });
    const store = useAlertsActivation();
    await store.refreshConfig();

    render(() => (
      <OverviewTab {...defaultProps({ alertsDisabled: () => !store.detectionEnabled() })} />
    ));
    expect(
      screen.getByText(/Alerts are switched off in the alert configuration/),
    ).toBeInTheDocument();
    expect(screen.getByText('Alerting is paused')).toBeInTheDocument();

    fireEvent.click(screen.getByRole('button', { name: 'Turn on delivery' }));

    await waitFor(() =>
      expect(notificationStore.success).toHaveBeenCalledWith(
        "Notifications enabled. You'll now receive notifications when issues are detected.",
      ),
    );
    expect(updateConfigMock).toHaveBeenCalledWith(
      { enabled: true },
      expect.objectContaining({ retry: false }),
    );
    expect(notificationStore.error).not.toHaveBeenCalled();
    expect(screen.queryByText('Notifications are paused')).toBeNull();
    expect(screen.getByText('No active alerts')).toBeInTheDocument();
  });
});

describe('OverviewTab zero-destination setup card', () => {
  const healthyQueue = {
    pending: 0,
    sending: 0,
    sent: 0,
    failed: 0,
    deadLetter: 0,
    healthy: true,
    status: 'healthy' as const,
    attentionRequired: 0,
    reasonCodes: [],
    completedRetentionDays: 7,
    deadLetterRetentionDays: 30,
    countsAreRetentionBounded: true,
    retryAttemptsAffectHealth: false,
    terminalFailuresAffectHealth: true,
    failureClasses7d: {
      authentication: 0,
      rate_limited: 0,
      connectivity: 0,
      tls: 0,
      configuration: 0,
      rejected: 0,
      server_error: 0,
      unknown: 0,
    },
    failureClassesAvailable: true,
    failureClassWindowDays: 7,
  };
  const noEnabledDestinations = {
    overallHealthy: true,
    queue: healthyQueue,
    destinations: { available: true, enabledCount: 0 },
  };
  const card = () => screen.queryByTestId('alerts-no-destinations-card');

  afterEach(() => {
    cleanup();
    localStorage.removeItem('pulseAlertsNoDestinationsDismissed');
    getHealthMock.mockReset();
    setOrgID(null);
    eventBus.emit('org_switched');
  });

  it('shows a dismissible setup card when delivery is active and zero destinations are enabled', async () => {
    getConfigMock.mockResolvedValue({ enabled: true, activationState: 'active' });
    await useAlertsActivation().refreshConfig();
    getHealthMock.mockResolvedValue(noEnabledDestinations);

    const { unmount } = render(() => <OverviewTab {...defaultProps()} />);

    expect(await screen.findByText('No notification destinations enabled')).toBeInTheDocument();
    expect(screen.getByText(/add or enable email/i)).toBeInTheDocument();
    expect(screen.getByText('Set up alerts')).toBeInTheDocument();

    fireEvent.click(screen.getByRole('button', { name: 'Dismiss' }));
    expect(card()).toBeNull();
    expect(localStorage.getItem('pulseAlertsNoDestinationsDismissed')).toBe('true');
    unmount();
    render(() => <OverviewTab {...defaultProps()} />);
    await Promise.resolve();
    expect(card()).toBeNull();
  });

  it('offers setup, not delivery, while delivery is off and nowhere is set up', async () => {
    getConfigMock.mockResolvedValue({ enabled: true, activationState: 'pending_review' });
    await useAlertsActivation().refreshConfig();
    getHealthMock.mockResolvedValue(noEnabledDestinations);
    render(() => <OverviewTab {...defaultProps()} />);

    await waitFor(() =>
      expect(screen.queryByRole('button', { name: 'Turn on delivery' })).toBeNull(),
    );
    expect(screen.getByText('Set up where alerts go')).toBeInTheDocument();
  });

  it('waits for confirmed activation even when the empty destination read finishes first', async () => {
    let finishConfig!: (config: { enabled: true; activationState: 'active' }) => void;
    getConfigMock.mockReturnValueOnce(
      new Promise((resolve) => {
        finishConfig = resolve;
      }),
    );
    const readingConfig = useAlertsActivation().refreshConfig();
    getHealthMock.mockResolvedValue(noEnabledDestinations);
    render(() => <OverviewTab {...defaultProps()} />);
    await getHealthMock.mock.results[0].value;

    expect(card()).toBeNull();
    expect(screen.getByText('No active alerts')).toBeInTheDocument();
    expect(screen.queryByText(/Notification delivery is turned off/)).toBeNull();

    finishConfig({ enabled: true, activationState: 'active' });
    await readingConfig;
    expect(card()).toBeInTheDocument();
  });

  it.each(['unavailable', 'not reported'] as const)(
    'does not infer active delivery when activation is %s',
    async (state) => {
      if (state === 'unavailable') getConfigMock.mockRejectedValueOnce(new Error('unavailable'));
      else getConfigMock.mockResolvedValueOnce({ enabled: true });
      await useAlertsActivation().refreshConfig();
      getHealthMock.mockResolvedValue(noEnabledDestinations);
      render(() => <OverviewTab {...defaultProps()} />);
      await getHealthMock.mock.results[0].value;
      expect(card()).toBeNull();
      expect(screen.getByText('No active alerts')).toBeInTheDocument();
    },
  );

  it('keeps the delivery health warning ahead of setup guidance', async () => {
    getConfigMock.mockResolvedValue({ enabled: true, activationState: 'active' });
    await useAlertsActivation().refreshConfig();
    getHealthMock.mockResolvedValue({
      ...noEnabledDestinations,
      overallHealthy: false,
      queue: { ...healthyQueue, healthy: false, status: 'unavailable' },
    });
    render(() => <OverviewTab {...defaultProps()} />);
    expect(await screen.findByRole('alert')).toBeInTheDocument();
    expect(card()).toBeNull();
  });

  it('stays hidden when at least one destination is enabled or inventory is unavailable', async () => {
    getConfigMock.mockResolvedValue({ enabled: true, activationState: 'active' });
    await useAlertsActivation().refreshConfig();

    for (const destinations of [
      { available: true, enabledCount: 1 },
      { available: false, enabledCount: 0 },
    ]) {
      getHealthMock.mockResolvedValueOnce({
        overallHealthy: true,
        queue: healthyQueue,
        destinations,
      });

      const { unmount } = render(() => <OverviewTab {...defaultProps()} />);
      await Promise.resolve();
      await Promise.resolve();
      expect(card()).toBeNull();
      unmount();
    }
  });

  it('does not stack with AlertDeliveryPausedCard when delivery is paused', async () => {
    getConfigMock.mockResolvedValue({ enabled: true, activationState: 'pending_review' });
    await useAlertsActivation().refreshConfig();
    getHealthMock.mockResolvedValue(noEnabledDestinations);

    render(() => <OverviewTab {...defaultProps()} />);
    await Promise.resolve();
    await Promise.resolve();

    expect(screen.getByText(/Notification delivery is turned off\./)).toBeInTheDocument();
    expect(card()).toBeNull();
  });
});
