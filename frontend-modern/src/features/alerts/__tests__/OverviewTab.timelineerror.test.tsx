import { afterEach, describe, expect, it, vi } from 'vitest';
import { openAlertRows } from '../__fixtures__/openAlertRows';
import { cleanup, render, screen, fireEvent, waitFor } from '@solidjs/testing-library';
import { DEFAULT_LOCALE, setActiveLocale } from '@/i18n';
import { createAlertAcknowledgementRequests } from '@/stores/alertAcknowledgementRequests';
import { eventBus } from '@/stores/events';
import { notificationStore } from '@/stores/notifications';
import type { Alert } from '@/types/api';

const mockGetIncidentTimeline = vi.fn();

vi.mock('@solidjs/router', () => ({
  useLocation: () => ({ hash: '', pathname: '/alerts', search: '', query: {} }),
  A: (props: Record<string, unknown>) => props.children,
}));

vi.mock('@/api/alerts', () => ({
  AlertsAPI: {
    getIncidentTimeline: (...args: unknown[]) => mockGetIncidentTimeline(...args),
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

function defaultProps(overrides: Record<string, unknown> = {}) {
  return {
    overrides: [] as never[],
    activeAlerts: {
      'alert-1': {
        id: 'alert-1',
        type: 'cpu',
        level: 'warning' as const,
        resourceId: 'vm-100',
        resourceName: 'test-vm',
        node: 'node1',
        instance: 'cpu0',
        message: 'CPU high',
        value: 95,
        threshold: 90,
        startTime: '2026-01-01T00:00:00Z',
        acknowledged: false,
      },
    } as Record<string, Alert>,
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

describe('OverviewTab incident timeline error state', () => {
  afterEach(() => {
    cleanup();
    vi.clearAllMocks();
    setActiveLocale(DEFAULT_LOCALE);
  });

  it('shows error message with Retry button when timeline fetch fails', async () => {
    setActiveLocale(DEFAULT_LOCALE);
    mockGetIncidentTimeline.mockRejectedValueOnce(new Error('Network error'));

    render(() => <OverviewTab {...defaultProps()} />);

    // Click the Timeline button to expand
    openAlertRows();
    const timelineBtn = screen.getByRole('button', { name: 'Timeline' });
    expect(timelineBtn).toHaveAttribute('aria-expanded', 'false');
    fireEvent.click(timelineBtn);
    expect(screen.getByRole('button', { name: 'Hide Timeline' })).toHaveAttribute(
      'aria-expanded',
      'true',
    );

    // Wait for the error state to appear
    await waitFor(() => {
      expect(screen.getByText('Failed to load timeline.')).toBeInTheDocument();
    });
    expect(screen.getByText('Retry')).toBeInTheDocument();
    expect(screen.queryByText('No incident timeline available.')).not.toBeInTheDocument();
  });

  it('announces the failure inline and clears it on Retry without a second notification', async () => {
    setActiveLocale(DEFAULT_LOCALE);
    mockGetIncidentTimeline
      .mockRejectedValueOnce(new Error('Network error'))
      .mockResolvedValueOnce({
        id: 'inc-1',
        status: 'open',
        acknowledged: false,
        openedAt: '2026-01-01T00:00:00Z',
        closedAt: null,
        events: [],
      });

    render(() => <OverviewTab {...defaultProps()} />);
    openAlertRows();
    fireEvent.click(screen.getByRole('button', { name: 'Timeline' }));

    const failure = await screen.findByText('Failed to load timeline.');
    expect(failure).toHaveAttribute('role', 'alert');
    expect(notificationStore.error).not.toHaveBeenCalled();

    fireEvent.click(screen.getByRole('button', { name: 'Retry' }));
    expect(await screen.findByText('Incident')).toBeInTheDocument();
    expect(screen.getByText('open')).toBeInTheDocument();
    expect(failure).not.toBeInTheDocument();
    expect(screen.queryByRole('button', { name: 'Retry' })).not.toBeInTheDocument();
    expect(notificationStore.error).not.toHaveBeenCalled();
  });

  it('shows "No incident timeline available." when fetch succeeds with null', async () => {
    setActiveLocale(DEFAULT_LOCALE);
    mockGetIncidentTimeline.mockResolvedValueOnce(null);

    render(() => <OverviewTab {...defaultProps()} />);

    openAlertRows();
    const timelineBtn = screen.getByText('Timeline');
    fireEvent.click(timelineBtn);

    await waitFor(() => {
      expect(screen.getByText('No incident timeline available.')).toBeInTheDocument();
    });
    expect(screen.queryByText('Failed to load timeline.')).not.toBeInTheDocument();
    expect(screen.queryByText('Retry')).not.toBeInTheDocument();
  });

  it('renders the shared incident event card when the timeline loads successfully', async () => {
    setActiveLocale(DEFAULT_LOCALE);
    mockGetIncidentTimeline.mockResolvedValueOnce({
      id: 'inc-1',
      status: 'open',
      acknowledged: false,
      openedAt: '2026-01-01T00:00:00Z',
      closedAt: null,
      events: [
        {
          id: 'evt-1',
          type: 'command',
          timestamp: '2026-01-01T00:05:00Z',
          summary: 'Command executed',
          details: {
            note: 'checked service health',
            command: 'systemctl status pulse',
            output_excerpt: 'Active: active (running)',
          },
        },
      ],
    });

    render(() => <OverviewTab {...defaultProps()} />);

    openAlertRows();
    const timelineBtn = screen.getByText('Timeline');
    fireEvent.click(timelineBtn);

    await waitFor(() => {
      expect(screen.getByText('Command executed')).toBeInTheDocument();
    });
    expect(mockGetIncidentTimeline).toHaveBeenCalledWith('alert-1', '2026-01-01T00:00:00Z', {
      expectedOrgID: 'default',
    });
    expect(screen.getByText('checked service health')).toBeInTheDocument();
    expect(screen.getByText('systemctl status pulse')).toBeInTheDocument();
    expect(screen.getByText('Active: active (running)')).toBeInTheDocument();
  });

  it('localizes timeline controls while preserving source event payloads', async () => {
    setActiveLocale('de');
    mockGetIncidentTimeline.mockResolvedValueOnce({
      id: 'inc-1',
      status: 'open',
      acknowledged: true,
      openedAt: '2026-01-01T00:00:00Z',
      closedAt: null,
      events: [
        {
          id: 'evt-1',
          type: 'command',
          timestamp: '2026-01-01T00:05:00Z',
          summary: 'Command executed',
          details: {
            note: 'checked service health',
            command: 'systemctl status pulse',
            output_excerpt: 'Active: active (running)',
          },
        },
      ],
    });

    render(() => <OverviewTab {...defaultProps()} />);

    openAlertRows('Mehr');
    fireEvent.click(screen.getByText('Zeitleiste'));

    await waitFor(() => {
      expect(screen.getByText('Vorfall')).toBeInTheDocument();
    });
    expect(screen.getByText('bestätigt')).toBeInTheDocument();
    expect(screen.getByText('Ereignisse filtern:')).toBeInTheDocument();
    expect(screen.getByText('Befehl')).toBeInTheDocument();
    expect(
      screen.getByPlaceholderText('Notiz für diesen Vorfall hinzufügen...'),
    ).toBeInTheDocument();
    expect(screen.getByText('Notiz speichern')).toBeInTheDocument();

    expect(screen.getByText('Command executed')).toBeInTheDocument();
    expect(screen.getByText('checked service health')).toBeInTheDocument();
    expect(screen.getByText('systemctl status pulse')).toBeInTheDocument();
    expect(screen.getByText('Active: active (running)')).toBeInTheDocument();
  });

  it('clears cached timelines and note drafts on org switch before fetching the new org timeline', async () => {
    setActiveLocale(DEFAULT_LOCALE);
    mockGetIncidentTimeline
      .mockResolvedValueOnce({
        id: 'inc-org-a',
        status: 'open',
        acknowledged: false,
        openedAt: '2026-01-01T00:00:00Z',
        closedAt: null,
        events: [
          {
            id: 'evt-a',
            type: 'note',
            timestamp: '2026-01-01T00:05:00Z',
            summary: 'Org A private event',
          },
        ],
      })
      .mockResolvedValueOnce({
        id: 'inc-org-b',
        status: 'open',
        acknowledged: false,
        openedAt: '2026-01-01T00:00:00Z',
        closedAt: null,
        events: [
          {
            id: 'evt-b',
            type: 'note',
            timestamp: '2026-01-01T00:06:00Z',
            summary: 'Org B fresh event',
          },
        ],
      });

    render(() => <OverviewTab {...defaultProps()} />);
    openAlertRows();
    fireEvent.click(screen.getByRole('button', { name: 'Timeline' }));
    expect(await screen.findByText('Org A private event')).toBeInTheDocument();

    eventBus.emit('org_switched', 'org-b');
    await waitFor(() => {
      expect(screen.queryByText('Org A private event')).not.toBeInTheDocument();
    });

    fireEvent.click(screen.getByRole('button', { name: 'Timeline' }));
    expect(await screen.findByText('Org B fresh event')).toBeInTheDocument();
    expect(mockGetIncidentTimeline).toHaveBeenCalledTimes(2);
  });
});
