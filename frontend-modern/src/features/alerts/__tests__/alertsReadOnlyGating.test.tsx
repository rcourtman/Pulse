import { MemoryRouter, Route } from '@solidjs/router';
import { cleanup, fireEvent, render, screen } from '@solidjs/testing-library';
import { createSignal } from 'solid-js';
import { afterEach, describe, expect, it, vi } from 'vitest';

import type { NotificationQueueHealth } from '@/api/notifications';
import { IncidentTimelinePanel } from '@/components/Alerts/IncidentTimelinePanel';
import { aiAvailabilityStore } from '@/stores/aiAvailability';
import { syncSessionPresentationPolicy } from '@/stores/sessionPresentationPolicy';
import { openAlertRows } from '../__fixtures__/openAlertRows';
import type { Alert, Incident } from '@/types/api';

import { AlertDeliveryHealthCard } from '../AlertDeliveryHealthCard';
import { AlertDeliveryPausedCard } from '../AlertDeliveryPausedCard';
import { AlertHistoryAdministrationCard } from '../AlertHistoryAdministrationCard';
import { AlertNoDestinationsCard } from '../AlertNoDestinationsCard';
import { AlertOverviewActiveAlertsSection } from '../AlertOverviewActiveAlertsSection';
import { AlertOverviewAlertCard } from '../AlertOverviewAlertCard';
import { AlertSnoozeAction } from '../AlertSnoozeAction';
import type { AlertHistoryState } from '../useAlertHistoryState';
import type { AlertIncidentTimelineState } from '../useAlertIncidentTimelineState';
import {
  createOpenAlertRows,
  type AlertGroup,
  type AlertOverviewState,
} from '../useAlertOverviewState';

const makeAlert = (overrides: Partial<Alert> = {}): Alert => ({
  id: 'alert-1',
  type: 'cpu',
  level: 'critical',
  resourceId: 'pve1:vm:101',
  resourceName: 'db-primary',
  node: 'pve1',
  instance: 'pve1',
  message: 'CPU usage at 96%',
  value: 96,
  threshold: 80,
  startTime: '2026-12-15T22:00:00Z',
  acknowledged: false,
  ...overrides,
});

const makeTimeline = (): Incident => ({
  id: 'incident-1',
  alertIdentifier: 'alert-1',
  alertType: 'cpu',
  level: 'critical',
  resourceId: 'pve1:vm:101',
  resourceName: 'db-primary',
  status: 'open',
  openedAt: '2026-12-15T22:00:00Z',
  acknowledged: false,
  events: [
    {
      id: 'event-1',
      type: 'triggered',
      timestamp: '2026-12-15T22:00:00Z',
      summary: 'Alert triggered',
    },
  ],
});

const degradedQueueHealth: NotificationQueueHealth = {
  pending: 1,
  sending: 0,
  sent: 10,
  failed: 1,
  deadLetter: 2,
  healthy: false,
  status: 'degraded',
  attentionRequired: 3,
  reasonCodes: ['retained_failed_deliveries', 'retained_dead_letter_deliveries'],
  completedRetentionDays: 7,
  deadLetterRetentionDays: 30,
  countsAreRetentionBounded: true,
  retryAttemptsAffectHealth: false,
  terminalFailuresAffectHealth: true,
  failureClasses7d: {
    authentication: 2,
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
};

function createStubOverviewState(alerts: Alert[], groups: AlertGroup[]): AlertOverviewState {
  const [severityFilter, setSeverityFilter] = createSignal<'all' | 'critical' | 'warning' | 'info'>(
    'all',
  );
  const [searchTerm, setSearchTerm] = createSignal('');
  const activeCount = alerts.filter((a) => !a.acknowledged).length;
  const ackCount = alerts.filter((a) => a.acknowledged).length;
  return {
    ...createOpenAlertRows(),
    severityFilter,
    setSeverityFilter,
    searchTerm,
    setSearchTerm,
    activeFilterCount: () => 0,
    clearFilters: vi.fn(),
    countForSeverity: () => alerts.length,
    alertStats: () => ({
      total: alerts.length,
      active: activeCount,
      acknowledged: ackCount,
      critical: alerts.filter((a) => a.level === 'critical').length,
      warning: alerts.filter((a) => a.level === 'warning').length,
    }),
    filteredAlerts: () => alerts,
    groupedAlerts: () => groups,
    processingAlerts: () => new Set<string>(),
    snoozeProcessingAlerts: () => new Set<string>(),
    bulkAckProcessing: () => false,
    deliveryDiagnoses: () => ({}),
    handleAlertAcknowledgement: vi.fn(async () => undefined),
    handleBulkAcknowledge: vi.fn(async () => undefined),
    handleGroupAcknowledge: vi.fn(async () => undefined),
    handleSnooze: vi.fn(async () => undefined),
    handleUnsnooze: vi.fn(async () => undefined),
  } as unknown as AlertOverviewState;
}

function createStubTimelineState(initialExpanded: string[] = []): AlertIncidentTimelineState {
  const [expanded, setExpanded] = createSignal<Set<string>>(new Set(initialExpanded));
  const [filters, setFilters] = createSignal<Set<string>>(new Set(['triggered']));
  const [noteDrafts, setNoteDrafts] = createSignal<Record<string, string>>({});
  const timelines: Record<string, Incident> = {
    'alert-1': makeTimeline(),
  };
  return {
    incidentTimelines: () => timelines,
    incidentLoading: () => ({}),
    incidentErrors: () => ({}),
    expandedIncidents: expanded,
    incidentNoteDrafts: noteDrafts,
    incidentNoteSaving: () => new Set<string>(),
    eventFilters: filters,
    setEventFilters: setFilters,
    resetState: vi.fn(),
    loadIncidentTimeline: vi.fn(async () => undefined),
    toggleIncidentTimeline: vi.fn(async (key: string) => {
      setExpanded((prev) => {
        const next = new Set(prev);
        if (next.has(key)) next.delete(key);
        else next.add(key);
        return next;
      });
    }),
    setIncidentNoteDraft: (key: string, value: string) =>
      setNoteDrafts((prev) => ({ ...prev, [key]: value })),
    saveIncidentNote: vi.fn(async () => undefined),
  };
}

describe('Alerts read-only and scoped-token mutation gating', () => {
  afterEach(() => {
    syncSessionPresentationPolicy(null);
    aiAvailabilityStore.setEnabled(false);
    cleanup();
    vi.clearAllMocks();
  });

  it('hides overview bulk, group, and card mutations in read-only sessions while keeping Timeline inspection', () => {
    aiAvailabilityStore.setEnabled(true);
    syncSessionPresentationPolicy({
      presentationPolicy: {
        readOnly: true,
        demoMode: true,
        hideCommercial: true,
        hideUpgrade: true,
      },
      settingsCapabilities: { patrolRun: true } as never,
    });

    const primary = makeAlert({ id: 'alert-1', resourceName: 'db-primary' });
    const related = makeAlert({
      id: 'alert-2',
      type: 'memory',
      resourceName: 'db-primary',
      message: 'Memory usage at 92%',
    });
    const activeAlerts = { [primary.id]: primary, [related.id]: related };
    const overviewState = createStubOverviewState(
      [primary, related],
      [
        {
          key: 'group-1',
          primary,
          related: [related],
          correlated: false,
        },
      ],
    );
    const timelineState = createStubTimelineState();

    render(() => (
      <MemoryRouter>
        <Route
          path="*"
          component={() => (
            <AlertOverviewActiveAlertsSection
              state={overviewState}
              timelineState={timelineState}
              activeAlerts={activeAlerts}
              alertsDisabled={false}
              showAcknowledged={false}
              setShowAcknowledged={vi.fn()}
            />
          )}
        />
      </MemoryRouter>
    ));

    openAlertRows();
    expect(screen.queryByRole('button', { name: /Acknowledge all/i })).not.toBeInTheDocument();
    expect(screen.queryByRole('button', { name: /^Acknowledge$/i })).not.toBeInTheDocument();
    expect(screen.queryByRole('button', { name: /^Snooze$/i })).not.toBeInTheDocument();
    expect(screen.queryByRole('button', { name: /^Monitoring$/i })).not.toBeInTheDocument();
    expect(screen.queryByRole('button', { name: /^Investigate$/i })).not.toBeInTheDocument();

    // Group disclosure remains usable for viewers.
    expect(screen.getByRole('button', { name: /1 related/i })).toBeInTheDocument();

    // Timeline opens directly on click without the note composer.
    const timelineButton = screen.getByRole('button', { name: 'Timeline' });
    fireEvent.click(timelineButton);
    expect(screen.getByText('Alert triggered')).toBeInTheDocument();
    expect(screen.queryByRole('button', { name: 'Save note' })).not.toBeInTheDocument();
    expect(screen.queryByPlaceholderText(/Add a note/i)).not.toBeInTheDocument();
  });

  it('hides dead /alerts/notifications system-alert recovery links in read-only mode while preserving Docs recovery links', () => {
    syncSessionPresentationPolicy({
      presentationPolicy: {
        readOnly: true,
        demoMode: true,
        hideCommercial: true,
        hideUpgrade: true,
      },
    });

    const deliveryAlert = makeAlert({
      id: 'pulse-system-notification-delivery',
      type: 'notification-delivery',
      resourceId: 'pulse:system',
      resourceName: 'Pulse notification delivery',
      message: 'Webhook failed',
      metadata: { systemAlert: true },
    });
    const watchdogDeliveryAlert = makeAlert({
      id: 'pulse-system-deadman-delivery',
      type: 'deadman-delivery',
      resourceId: 'pulse:system',
      resourceName: 'Pulse external watchdog',
      message: 'Watchdog ping failed',
      metadata: { systemAlert: true },
    });
    const interruptionAlert = makeAlert({
      id: 'pulse-system-deadman-interruption',
      type: 'deadman-interruption',
      resourceId: 'pulse:system',
      resourceName: 'Pulse monitoring',
      message: 'Monitoring interrupted',
      metadata: { systemAlert: true },
    });
    const overviewState = createStubOverviewState(
      [deliveryAlert, watchdogDeliveryAlert, interruptionAlert],
      [],
    );
    const timelineState = createStubTimelineState();

    render(() => (
      <MemoryRouter>
        <Route
          path="*"
          component={() => (
            <div>
              <AlertOverviewAlertCard
                alert={deliveryAlert}
                state={overviewState}
                timelineState={timelineState}
              />
              <AlertOverviewAlertCard
                alert={watchdogDeliveryAlert}
                state={overviewState}
                timelineState={timelineState}
              />
              <AlertOverviewAlertCard
                alert={interruptionAlert}
                state={overviewState}
                timelineState={timelineState}
              />
            </div>
          )}
        />
      </MemoryRouter>
    ));

    openAlertRows();
    expect(
      screen.queryByRole('link', { name: 'Review delivery activity' }),
    ).not.toBeInTheDocument();
    expect(screen.queryByRole('link', { name: 'Open external watchdog' })).not.toBeInTheDocument();
    expect(
      screen.getByRole('link', { name: 'Check monitoring recovery steps' }),
    ).toBeInTheDocument();
  });

  it('withholds monitoring:write actions and dead /alerts/notifications links for monitoring:read-only API tokens without settings:read', () => {
    syncSessionPresentationPolicy({
      presentationPolicy: {
        readOnly: false,
        demoMode: false,
        hideCommercial: false,
        hideUpgrade: true,
      },
      tokenScopes: ['monitoring:read'],
    });

    const alert = makeAlert();
    const deliveryAlert = makeAlert({
      id: 'pulse-system-notification-delivery',
      type: 'notification-delivery',
      resourceId: 'pulse:system',
      resourceName: 'Pulse notification delivery',
      message: 'Webhook failed',
      metadata: { systemAlert: true },
    });
    const overviewState = createStubOverviewState([alert, deliveryAlert], []);
    const timelineState = createStubTimelineState(['alert-1']);

    render(() => (
      <MemoryRouter>
        <Route
          path="*"
          component={() => (
            <div>
              <AlertSnoozeAction
                alert={alert}
                state={overviewState}
                timelineState={timelineState}
              />
              <AlertOverviewAlertCard
                alert={deliveryAlert}
                state={overviewState}
                timelineState={timelineState}
              />
              <IncidentTimelinePanel
                loading={() => false}
                error={() => false}
                timeline={() => makeTimeline()}
                filters={timelineState.eventFilters}
                setFilters={timelineState.setEventFilters}
                filterVariant="panel"
                eventCardVariant="alt"
                noteDraft={() => 'Investigating'}
                onNoteDraftChange={vi.fn()}
                noteSaving={() => false}
                onSaveNote={vi.fn()}
                onRetry={vi.fn()}
              />
              <AlertDeliveryHealthCard
                health={degradedQueueHealth}
                unavailable={false}
                refreshing={false}
                onRefresh={vi.fn()}
                onRetryFailures={vi.fn()}
                onDismissFailures={vi.fn()}
                detailsHref="/alerts/notifications#notification-delivery-activity"
              />
              <AlertDeliveryPausedCard
                reason="not_activated"
                activating={false}
                onActivate={vi.fn()}
                surface="overview"
                setupHref="/alerts/notifications"
              />
              <AlertNoDestinationsCard setupHref="/alerts/notifications" onDismiss={vi.fn()} />
            </div>
          )}
        />
      </MemoryRouter>
    ));

    openAlertRows();
    expect(screen.queryByRole('button', { name: 'Snooze' })).not.toBeInTheDocument();
    expect(screen.queryByRole('button', { name: 'Save note' })).not.toBeInTheDocument();
    expect(screen.queryByRole('button', { name: 'Turn on delivery' })).not.toBeInTheDocument();
    expect(
      screen.queryByRole('button', { name: 'Retry retained deliveries' }),
    ).not.toBeInTheDocument();
    expect(
      screen.queryByRole('button', { name: 'Dismiss retained failures' }),
    ).not.toBeInTheDocument();
    // Without settings:read, AppLayout redirects off /alerts/notifications, so all setup/review links stay hidden.
    expect(screen.getByText('Notification delivery needs attention')).toBeInTheDocument();
    expect(screen.getByText('Notifications are paused')).toBeInTheDocument();
    expect(screen.getByText('No notification destinations enabled')).toBeInTheDocument();
    expect(
      screen.queryByRole('link', { name: 'Review delivery activity' }),
    ).not.toBeInTheDocument();
    expect(screen.queryByRole('link', { name: 'Set up where alerts go' })).not.toBeInTheDocument();
    expect(screen.queryByRole('link', { name: 'Set up alerts' })).not.toBeInTheDocument();
  });

  it('gates AlertDeliveryHealthCard and AlertNoDestinationsCard links and queue mutations by read-only, settings:read, and settings:write', () => {
    // 1. Read-only mode hides setup/review links and retry/dismiss buttons while keeping truthful banners.
    syncSessionPresentationPolicy({
      presentationPolicy: {
        readOnly: true,
        demoMode: true,
        hideCommercial: true,
        hideUpgrade: true,
      },
    });
    const readOnlyView = render(() => (
      <MemoryRouter>
        <Route
          path="*"
          component={() => (
            <div>
              <AlertDeliveryHealthCard
                health={degradedQueueHealth}
                unavailable={false}
                refreshing={false}
                onRefresh={vi.fn()}
                onRetryFailures={vi.fn()}
                onDismissFailures={vi.fn()}
                detailsHref="/alerts/notifications#notification-delivery-activity"
              />
              <AlertDeliveryPausedCard
                reason="not_activated"
                activating={false}
                onActivate={vi.fn()}
                surface="overview"
                setupHref="/alerts/notifications"
              />
              <AlertNoDestinationsCard setupHref="/alerts/notifications" onDismiss={vi.fn()} />
            </div>
          )}
        />
      </MemoryRouter>
    ));

    expect(screen.getByText('Notification delivery needs attention')).toBeInTheDocument();
    expect(screen.getByText('Notifications are paused')).toBeInTheDocument();
    expect(screen.getByText('No notification destinations enabled')).toBeInTheDocument();
    expect(
      screen.queryByRole('link', { name: 'Review delivery activity' }),
    ).not.toBeInTheDocument();
    expect(screen.queryByRole('link', { name: 'Set up where alerts go' })).not.toBeInTheDocument();
    expect(screen.queryByRole('link', { name: 'Set up alerts' })).not.toBeInTheDocument();
    expect(
      screen.queryByRole('button', { name: 'Retry retained deliveries' }),
    ).not.toBeInTheDocument();
    expect(
      screen.queryByRole('button', { name: 'Dismiss retained failures' }),
    ).not.toBeInTheDocument();
    expect(screen.queryByRole('button', { name: 'Turn on delivery' })).not.toBeInTheDocument();
    readOnlyView.unmount();

    // 2. monitoring:write without settings:read hides dead /alerts/notifications links and queue writes while allowing Turn on delivery.
    syncSessionPresentationPolicy({
      presentationPolicy: {
        readOnly: false,
        demoMode: false,
        hideCommercial: false,
        hideUpgrade: true,
      },
      tokenScopes: ['monitoring:read', 'monitoring:write'],
    });
    const monitoringOnlyView = render(() => (
      <MemoryRouter>
        <Route
          path="*"
          component={() => (
            <div>
              <AlertDeliveryHealthCard
                health={degradedQueueHealth}
                unavailable={false}
                refreshing={false}
                onRefresh={vi.fn()}
                onRetryFailures={vi.fn()}
                onDismissFailures={vi.fn()}
                detailsHref="/alerts/notifications#notification-delivery-activity"
              />
              <AlertDeliveryPausedCard
                reason="not_activated"
                activating={false}
                onActivate={vi.fn()}
                surface="overview"
                setupHref="/alerts/notifications"
              />
            </div>
          )}
        />
      </MemoryRouter>
    ));
    expect(
      screen.queryByRole('link', { name: 'Review delivery activity' }),
    ).not.toBeInTheDocument();
    expect(screen.queryByRole('link', { name: 'Set up where alerts go' })).not.toBeInTheDocument();
    expect(screen.getByRole('button', { name: 'Turn on delivery' })).toBeEnabled();
    expect(
      screen.queryByRole('button', { name: 'Retry retained deliveries' }),
    ).not.toBeInTheDocument();
    expect(
      screen.queryByRole('button', { name: 'Dismiss retained failures' }),
    ).not.toBeInTheDocument();
    monitoringOnlyView.unmount();

    // 3. settings:read without settings:write keeps /alerts/notifications links while withholding queue writes.
    syncSessionPresentationPolicy({
      presentationPolicy: {
        readOnly: false,
        demoMode: false,
        hideCommercial: false,
        hideUpgrade: true,
      },
      tokenScopes: ['monitoring:read', 'settings:read'],
    });
    const settingsReadView = render(() => (
      <MemoryRouter>
        <Route
          path="*"
          component={() => (
            <div>
              <AlertDeliveryHealthCard
                health={degradedQueueHealth}
                unavailable={false}
                refreshing={false}
                onRefresh={vi.fn()}
                onRetryFailures={vi.fn()}
                onDismissFailures={vi.fn()}
                detailsHref="/alerts/notifications#notification-delivery-activity"
              />
              <AlertDeliveryPausedCard
                reason="not_activated"
                activating={false}
                onActivate={vi.fn()}
                surface="overview"
                setupHref="/alerts/notifications"
              />
              <AlertNoDestinationsCard setupHref="/alerts/notifications" onDismiss={vi.fn()} />
            </div>
          )}
        />
      </MemoryRouter>
    ));
    expect(screen.getByRole('link', { name: 'Review delivery activity' })).toBeInTheDocument();
    expect(screen.getByRole('link', { name: 'Set up where alerts go' })).toBeInTheDocument();
    expect(screen.getByRole('link', { name: 'Set up alerts' })).toBeInTheDocument();
    expect(
      screen.queryByRole('button', { name: 'Retry retained deliveries' }),
    ).not.toBeInTheDocument();
    expect(
      screen.queryByRole('button', { name: 'Dismiss retained failures' }),
    ).not.toBeInTheDocument();
    expect(screen.queryByRole('button', { name: 'Turn on delivery' })).not.toBeInTheDocument();
    const details = screen.getByTestId('delivery-health-details');
    expect(details).toHaveTextContent('Ask an administrator to review the failed deliveries.');
    expect(details).toHaveTextContent('2 failed deliveries retained for 30 days');
    expect(details).not.toHaveTextContent(/Test your fix|Dismiss failures|Fix causes marked/);
    settingsReadView.unmount();

    // 4. settings:read + settings:write enables both links and queue retry/dismiss actions.
    syncSessionPresentationPolicy({
      presentationPolicy: {
        readOnly: false,
        demoMode: false,
        hideCommercial: false,
        hideUpgrade: true,
      },
      tokenScopes: ['settings:read', 'settings:write'],
    });
    render(() => (
      <MemoryRouter>
        <Route
          path="*"
          component={() => (
            <AlertDeliveryHealthCard
              health={degradedQueueHealth}
              unavailable={false}
              refreshing={false}
              onRefresh={vi.fn()}
              onRetryFailures={vi.fn()}
              onDismissFailures={vi.fn()}
              detailsHref="/alerts/notifications#notification-delivery-activity"
            />
          )}
        />
      </MemoryRouter>
    ));
    expect(screen.getByRole('link', { name: 'Review delivery activity' })).toBeInTheDocument();
    expect(screen.getByRole('button', { name: 'Retry retained deliveries' })).toBeEnabled();
    expect(screen.getByRole('button', { name: 'Dismiss retained failures' })).toBeEnabled();
    expect(screen.getByTestId('delivery-health-details')).toHaveTextContent('Test your fix first.');
    expect(screen.getByTestId('delivery-health-details')).not.toHaveTextContent(
      'Ask an administrator',
    );
  });

  it('rewords AlertDeliveryHealthCard summary copy when delivery activity cannot be reviewed and gates queue mutations for org managers and viewers', () => {
    // 1. Read-only demo summary mode replaces dead "Review delivery activity for timestamps..." copy.
    syncSessionPresentationPolicy({
      requiresAuth: false,
      presentationPolicy: {
        readOnly: true,
        demoMode: true,
        hideCommercial: true,
        hideUpgrade: true,
      },
    });
    const demoView = render(() => (
      <MemoryRouter>
        <Route
          path="*"
          component={() => (
            <AlertDeliveryHealthCard
              health={degradedQueueHealth}
              unavailable={false}
              refreshing={false}
              onRefresh={vi.fn()}
              onRetryFailures={vi.fn()}
              onDismissFailures={vi.fn()}
              detailsHref="/alerts/notifications#notification-delivery-activity"
              detailLevel="summary"
              showRefresh={false}
            />
          )}
        />
      </MemoryRouter>
    ));
    expect(screen.getByRole('alert')).toHaveTextContent(
      'Ask an administrator to check delivery activity.',
    );
    expect(screen.getByRole('alert')).not.toHaveTextContent(
      'Review delivery activity for timestamps, destinations, alerts, and errors.',
    );
    expect(
      screen.queryByRole('link', { name: 'Review delivery activity' }),
    ).not.toBeInTheDocument();
    demoView.unmount();

    // 2. Org manager (infrastructureRead: true, discoveryRead: false) keeps Review delivery activity link & copy
    // while hiding instance-admin-only Retry/Dismiss queue buttons.
    syncSessionPresentationPolicy({
      requiresAuth: true,
      presentationPolicy: {
        readOnly: false,
        demoMode: false,
        hideCommercial: false,
        hideUpgrade: true,
      },
      settingsCapabilities: {
        infrastructureRead: true,
        discoveryRead: false,
      } as never,
    });
    const orgManagerView = render(() => (
      <MemoryRouter>
        <Route
          path="*"
          component={() => (
            <AlertDeliveryHealthCard
              health={degradedQueueHealth}
              unavailable={false}
              refreshing={false}
              onRefresh={vi.fn()}
              onRetryFailures={vi.fn()}
              onDismissFailures={vi.fn()}
              detailsHref="/alerts/notifications#notification-delivery-activity"
              detailLevel="summary"
              showRefresh={false}
            />
          )}
        />
      </MemoryRouter>
    ));
    expect(screen.getByRole('link', { name: 'Review delivery activity' })).toBeInTheDocument();
    expect(screen.getByRole('alert')).not.toHaveTextContent('Ask an administrator');
    expect(screen.getByRole('alert')).toHaveTextContent('3 deliveries failed. Retries stopped.');
    expect(
      screen.queryByRole('button', { name: 'Retry retained deliveries' }),
    ).not.toBeInTheDocument();
    expect(
      screen.queryByRole('button', { name: 'Dismiss retained failures' }),
    ).not.toBeInTheDocument();
    orgManagerView.unmount();

    // 3. Non-admin browser viewer (infrastructureRead: false, alertPolicyWrite: false) hides all dead
    // /alerts/notifications links as well as policy-mutation buttons (Turn on delivery, Clear Alert History).
    syncSessionPresentationPolicy({
      requiresAuth: true,
      presentationPolicy: {
        readOnly: false,
        demoMode: false,
        hideCommercial: false,
        hideUpgrade: true,
      },
      settingsCapabilities: {
        infrastructureRead: false,
        discoveryRead: false,
        alertPolicyWrite: false,
      } as never,
    });
    const deliveryAlert = makeAlert({
      id: 'pulse-system-notification-delivery',
      type: 'notification-delivery',
      resourceId: 'pulse:system',
      resourceName: 'Pulse notification delivery',
      message: 'Webhook failed',
      metadata: { systemAlert: true },
    });
    const overviewState = createStubOverviewState([deliveryAlert], []);
    const timelineState = createStubTimelineState();
    const createStubHistoryState = () =>
      ({
        alertHistory: () => [makeAlert()],
        clearingHistory: () => false,
        clearAlertHistory: vi.fn(async () => undefined),
      }) as unknown as AlertHistoryState;
    const viewerView = render(() => (
      <MemoryRouter>
        <Route
          path="*"
          component={() => (
            <div>
              <AlertOverviewAlertCard
                alert={deliveryAlert}
                state={overviewState}
                timelineState={timelineState}
              />
              <AlertDeliveryPausedCard
                reason="not_activated"
                activating={false}
                onActivate={vi.fn()}
                surface="overview"
                setupHref="/alerts/notifications"
              />
              <AlertNoDestinationsCard setupHref="/alerts/notifications" onDismiss={vi.fn()} />
              <AlertHistoryAdministrationCard state={createStubHistoryState()} />
            </div>
          )}
        />
      </MemoryRouter>
    ));
    expect(
      screen.queryByRole('link', { name: 'Review delivery activity' }),
    ).not.toBeInTheDocument();
    expect(screen.queryByRole('link', { name: 'Set up where alerts go' })).not.toBeInTheDocument();
    expect(screen.queryByRole('link', { name: 'Set up alerts' })).not.toBeInTheDocument();
    expect(screen.queryByRole('button', { name: 'Turn on delivery' })).not.toBeInTheDocument();
    expect(screen.queryByRole('button', { name: 'Clear All History' })).not.toBeInTheDocument();
    viewerView.unmount();

    // 4. Non-admin RBAC alert operator (alertPolicyWrite: true, infrastructureRead: false) keeps
    // Turn on delivery and Clear Alert History while hiding dead /alerts/notifications links.
    syncSessionPresentationPolicy({
      requiresAuth: true,
      presentationPolicy: {
        readOnly: false,
        demoMode: false,
        hideCommercial: false,
        hideUpgrade: true,
      },
      settingsCapabilities: {
        infrastructureRead: false,
        discoveryRead: false,
        alertPolicyWrite: true,
      } as never,
    });
    render(() => (
      <MemoryRouter>
        <Route
          path="*"
          component={() => (
            <div>
              <AlertOverviewAlertCard
                alert={deliveryAlert}
                state={overviewState}
                timelineState={timelineState}
              />
              <AlertDeliveryPausedCard
                reason="not_activated"
                activating={false}
                onActivate={vi.fn()}
                surface="overview"
                setupHref="/alerts/notifications"
              />
              <AlertNoDestinationsCard setupHref="/alerts/notifications" onDismiss={vi.fn()} />
              <AlertHistoryAdministrationCard state={createStubHistoryState()} />
            </div>
          )}
        />
      </MemoryRouter>
    ));
    expect(
      screen.queryByRole('link', { name: 'Review delivery activity' }),
    ).not.toBeInTheDocument();
    expect(screen.queryByRole('link', { name: 'Set up where alerts go' })).not.toBeInTheDocument();
    expect(screen.queryByRole('link', { name: 'Set up alerts' })).not.toBeInTheDocument();
    expect(screen.getByRole('button', { name: 'Turn on delivery' })).toBeInTheDocument();
    expect(screen.getByRole('button', { name: 'Clear All History' })).toBeInTheDocument();
  });
});
