import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest';
import { openAlertRows } from '../__fixtures__/openAlertRows';
import { cleanup, render, screen, waitFor } from '@solidjs/testing-library';
import { DEFAULT_LOCALE, setActiveLocale } from '@/i18n';
import { createAlertAcknowledgementRequests } from '@/stores/alertAcknowledgementRequests';
import type { Alert, AlertDeliveryDiagnosis } from '@/types/api';

vi.mock('@solidjs/router', () => ({
  useLocation: () => ({ hash: '', pathname: '/alerts', search: '', query: {} }),
  A: (props: Record<string, unknown>) => props.children,
}));

const getDeliveryDiagnoses = vi.fn<() => Promise<AlertDeliveryDiagnosis[]>>();

vi.mock('@/api/alerts', () => ({
  AlertsAPI: {
    getHistory: () => Promise.resolve([]),
    get getDeliveryDiagnoses() {
      return getDeliveryDiagnoses;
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

import { OverviewTab } from '../OverviewTab';

function makeAlert(id: string, startTime: string, ack = false): Alert {
  return {
    id,
    resourceId: `vm-${id}`,
    resourceName: `VM ${id}`,
    type: 'cpu',
    level: 'warning',
    message: `High CPU on VM ${id}`,
    startTime,
    acknowledged: ack,
    node: 'node1',
  } as Alert;
}

function defaultProps(overrides: Record<string, unknown> = {}) {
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
    ...overrides,
  };
}

describe('OverviewTab Last 24 Hours stat', () => {
  beforeEach(() => {
    setActiveLocale(DEFAULT_LOCALE);
    getDeliveryDiagnoses.mockReset();
    getDeliveryDiagnoses.mockResolvedValue([]);
    vi.useFakeTimers();
    vi.setSystemTime(new Date('2026-03-06T12:00:00Z'));
  });

  afterEach(() => {
    cleanup();
    vi.useRealTimers();
    setActiveLocale(DEFAULT_LOCALE);
  });

  it('keeps dispatch evidence separate from the triggered count', async () => {
    vi.useRealTimers();
    const now = Date.now();
    getDeliveryDiagnoses.mockResolvedValue([
      {
        alertIdentifier: 'old',
        alertId: 'old',
        status: 'would_send',
        reason: 'ready',
        lastNotified: new Date(now).toISOString(),
      } as AlertDeliveryDiagnosis,
    ]);
    render(() => (
      <OverviewTab
        {...defaultProps({
          activeAlerts: {
            old: makeAlert('old', new Date(now - 3 * 86_400_000).toISOString()),
          },
        })}
      />
    ));
    openAlertRows();
    await waitFor(() => expect(screen.getByText(/^Notification queued /)).toBeTruthy());
    expect(screen.queryByText(/^Notified /)).toBeNull();
    expect(
      screen
        .getByText('Triggered (24h)')
        .closest('[data-alert-overview-stat]')
        ?.querySelector('[data-testid="alert-overview-stat-value"]')?.textContent,
    ).toBe('0');
  });

  it('counts only alerts with startTime within the last 24 hours', async () => {
    const now = Date.now();
    const oneHourAgo = new Date(now - 3_600_000).toISOString();
    const twoDaysAgo = new Date(now - 2 * 86_400_000).toISOString();

    const activeAlerts: Record<string, Alert> = {
      recent: makeAlert('recent', oneHourAgo),
      old: makeAlert('old', twoDaysAgo),
    };

    render(() => <OverviewTab {...defaultProps({ activeAlerts })} />);
    await vi.advanceTimersByTimeAsync(0);

    const label = screen.getByText('Triggered (24h)');
    const statValue = label
      .closest('[data-alert-overview-stat]')
      ?.querySelector('[data-testid="alert-overview-stat-value"]');
    expect(statValue?.textContent).toBe('1');
    expect(screen.getAllByRole('button', { name: /^More: / })).toHaveLength(2);
  });

  it('shows 0 when all alerts are older than 24 hours', async () => {
    const now = Date.now();
    const threeDaysAgo = new Date(now - 3 * 86_400_000).toISOString();

    const activeAlerts: Record<string, Alert> = {
      old1: makeAlert('old1', threeDaysAgo),
      old2: makeAlert('old2', threeDaysAgo),
    };

    render(() => <OverviewTab {...defaultProps({ activeAlerts })} />);
    await vi.advanceTimersByTimeAsync(0);

    const label = screen.getByText('Triggered (24h)');
    const statValue = label
      .closest('[data-alert-overview-stat]')
      ?.querySelector('[data-testid="alert-overview-stat-value"]');
    expect(statValue?.textContent).toBe('0');
  });

  it('counts all alerts when all are within 24 hours', async () => {
    const now = Date.now();
    const recentTime = new Date(now - 1_800_000).toISOString();

    const activeAlerts: Record<string, Alert> = {
      a: makeAlert('a', recentTime),
      b: makeAlert('b', recentTime),
      c: makeAlert('c', recentTime),
    };

    render(() => <OverviewTab {...defaultProps({ activeAlerts })} />);
    await vi.advanceTimersByTimeAsync(0);

    const label = screen.getByText('Triggered (24h)');
    const statValue = label
      .closest('[data-alert-overview-stat]')
      ?.querySelector('[data-testid="alert-overview-stat-value"]');
    expect(statValue?.textContent).toBe('3');
  });

  it('states open alerts by severity separately from the triggered count', async () => {
    const recentTime = new Date(Date.now() - 1_800_000).toISOString();

    const activeAlerts: Record<string, Alert> = {
      critical: { ...makeAlert('critical', recentTime), level: 'critical' },
      warning: { ...makeAlert('warning', recentTime), level: 'warning' },
      acked: { ...makeAlert('acked', recentTime), level: 'critical', acknowledged: true },
    };

    render(() => <OverviewTab {...defaultProps({ activeAlerts })} />);
    await vi.advanceTimersByTimeAsync(0);

    // Severity counts cover open alerts only; the triggered count keeps every
    // alert that fired in the window, acknowledged or not.
    expect(screen.getByText('1 critical')).toBeTruthy();
    expect(screen.getByText('1 warning')).toBeTruthy();
    const triggered = screen
      .getByText('Triggered (24h)')
      .closest('[data-alert-overview-stat]')
      ?.querySelector('[data-testid="alert-overview-stat-value"]');
    expect(triggered?.textContent).toBe('3');
    const acknowledged = document.querySelector(
      '[data-alert-overview-stat="acknowledged"] [data-testid="alert-overview-stat-value"]',
    );
    expect(acknowledged?.textContent).toBe('1');
    expect(screen.queryByText('Workload Overrides')).toBeNull();
  });

  it('excludes future-dated alerts (clock skew)', async () => {
    const futureTime = new Date(Date.now() + 3_600_000).toISOString();

    const activeAlerts: Record<string, Alert> = {
      future: makeAlert('future', futureTime),
    };

    render(() => <OverviewTab {...defaultProps({ activeAlerts })} />);
    await vi.advanceTimersByTimeAsync(0);

    const label = screen.getByText('Triggered (24h)');
    const statValue = label
      .closest('[data-alert-overview-stat]')
      ?.querySelector('[data-testid="alert-overview-stat-value"]');
    expect(statValue?.textContent).toBe('0');
  });

  it('ages out alerts as the tick advances past 24h', async () => {
    // Alert started 23h 59m ago — just inside the window
    const almostExpired = new Date(Date.now() - (86_400_000 - 60_000)).toISOString();

    const activeAlerts: Record<string, Alert> = {
      borderline: makeAlert('borderline', almostExpired),
    };

    render(() => <OverviewTab {...defaultProps({ activeAlerts })} />);
    await vi.advanceTimersByTimeAsync(0);

    const label = screen.getByText('Triggered (24h)');
    const statValue = label
      .closest('[data-alert-overview-stat]')
      ?.querySelector('[data-testid="alert-overview-stat-value"]');
    expect(statValue?.textContent).toBe('1');

    // Advance time by 2 minutes — alert is now 24h 1m old, outside the window
    vi.advanceTimersByTime(120_000);

    expect(statValue?.textContent).toBe('0');
  });

  it('renders acknowledged alert cards through the canonical overview presentation path', () => {
    const recentTime = new Date(Date.now() - 1_800_000).toISOString();

    const activeAlerts: Record<string, Alert> = {
      acknowledged: makeAlert('acknowledged', recentTime, true),
    };

    const { container } = render(() => <OverviewTab {...defaultProps({ activeAlerts })} />);

    expect(screen.getByText('Unacknowledge')).toBeInTheDocument();
    expect(screen.getAllByText('Acknowledged').length).toBeGreaterThan(0);
    expect(container.querySelector('#alert-acknowledged.bg-surface-alt')).toBeTruthy();
  });

  it('renders the bulk delivery diagnosis on an unacknowledged active alert card', async () => {
    const recentTime = new Date(Date.now() - 1_800_000).toISOString();
    const activeAlerts: Record<string, Alert> = {
      recent: makeAlert('recent', recentTime),
    };
    getDeliveryDiagnoses.mockResolvedValue([
      {
        alertIdentifier: 'recent',
        alertId: 'recent',
        trackingKey: 'vm-recent/cpu',
        status: 'suppressed',
        reason: 'notifications_inactive',
        message: 'Alert notifications are not active yet.',
        alertType: 'cpu',
        level: 'warning',
        notificationsEnabled: false,
        activationState: 'pending',
        cooldownMinutes: 5,
        maxAlertsHour: 10,
        recentAlertsInHour: 0,
        flappingActive: false,
        flappingHistoryInWindow: 0,
        flappingThreshold: 5,
        flappingWindowSeconds: 300,
      },
    ]);

    render(() => <OverviewTab {...defaultProps({ activeAlerts })} />);

    expect(await screen.findByText('Notification delivery not turned on')).toBeInTheDocument();
    expect(getDeliveryDiagnoses).toHaveBeenCalledTimes(1);
  });

  it('localizes stats and active alert card controls without translating source fields', () => {
    setActiveLocale('es');
    const recentTime = new Date(Date.now() - 1_800_000).toISOString();

    const activeAlerts: Record<string, Alert> = {
      recent: makeAlert('recent', recentTime),
      acked: { ...makeAlert('acked', recentTime), acknowledged: true },
    };

    render(() => <OverviewTab {...defaultProps({ activeAlerts })} />);

    expect(screen.getByText('Activadas (24h)')).toBeInTheDocument();
    expect(screen.getByText('Reconocidas')).toBeInTheDocument();
    expect(screen.getByText('Alertas activas')).toBeInTheDocument();
    expect(screen.getAllByText('Reconocer').length).toBeGreaterThan(0);
    openAlertRows('Más');
    expect(screen.getAllByText('Línea de tiempo')[0]).toBeInTheDocument();
    expect(screen.getAllByText('en node1').length).toBeGreaterThan(0);
    expect(screen.getByText('VM recent')).toBeInTheDocument();
    expect(screen.getByText('High CPU on VM recent')).toBeInTheDocument();
  });
});
