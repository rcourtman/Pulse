import { createSignal } from 'solid-js';
import { cleanup, fireEvent, render, screen } from '@solidjs/testing-library';
import { afterEach, describe, expect, it, vi } from 'vitest';

import type { NotificationDeliveryLog, Webhook } from '@/api/notifications';
import type { AlertEvent } from '@/types/api';
import { RELATIVE_TIME_TICK_MS } from '@/utils/relativeTimeClock';

import { AlertDeliveryLogCard, mergeDeliveryLogRows } from './AlertDeliveryLogCard';

const webhooks: Webhook[] = [
  {
    id: 'wh-ops',
    name: 'Ops Discord',
    url: 'https://discord.example.test/hook',
    method: 'POST',
    headers: {},
    enabled: true,
  },
];

// All four timestamps in the ordering test share one reference, even if
// earlier tests take longer than the gap between two events.
const activityTime = Date.now();
const log: NotificationDeliveryLog = {
  entries: [
    {
      notificationId: 'webhook-1',
      type: 'webhook',
      destinationId: 'webhook:wh-ops',
      outcome: 'dead_letter',
      alertIds: ['vm-offline-101', 'vm-offline-102'],
      alertCount: 2,
      attempts: 3,
      success: false,
      errorMessage: 'HTTP 401 Unauthorized',
      failureClass: 'authentication',
      timestamp: new Date(activityTime - 60_000).toISOString(),
    },
    {
      notificationId: 'email-1',
      type: 'email',
      destinationId: 'destination:abcd',
      outcome: 'sent',
      alertIds: ['disk-critical-1'],
      alertCount: 1,
      attempts: 1,
      success: true,
      timestamp: new Date(activityTime - 120_000).toISOString(),
    },
  ],
  windowDays: 7,
  completedRetentionDays: 7,
  deadLetterRetentionDays: 30,
};

describe('AlertDeliveryLogCard', () => {
  afterEach(() => cleanup());

  it('names the machine and reading, and says when a message was an all-clear', () => {
    const base = log.entries[1];
    render(() => (
      <AlertDeliveryLogCard
        log={{
          ...log,
          entries: [
            {
              ...base,
              type: 'webhook_resolved',
              destinationId: 'webhook:wh-ops',
              alerts: [{ id: 'disk-critical-1', type: 'disk', resourceName: 'web1' }],
            },
            { ...base, notificationId: 'email-2', type: 'email_resolved' },
          ],
        }}
        unavailable={false}
        refreshing={false}
        onRefresh={vi.fn()}
        webhooks={webhooks}
      />
    ));
    expect(screen.getByText('web1 (Disk)')).toHaveAttribute('title', 'disk-critical-1');
    expect(screen.getAllByText('Resolved')).toHaveLength(2);
    // Without a retained name the identifier is still better than nothing.
    expect(screen.getByText('disk-critical-1')).toBeInTheDocument();
    expect(screen.getByText('Email')).toBeInTheDocument();
    expect(screen.queryByText('email_resolved')).toBeNull();
  });

  it('shows each attempt with a plain-language outcome and the resolved destination name', () => {
    render(() => (
      <AlertDeliveryLogCard
        log={log}
        unavailable={false}
        refreshing={false}
        onRefresh={vi.fn()}
        webhooks={webhooks}
      />
    ));

    expect(screen.getByText('Ops Discord')).toBeInTheDocument();
    expect(screen.getByText('Email')).toBeInTheDocument();
    expect(screen.getByText('Failed, retries stopped')).toBeInTheDocument();
    expect(screen.getByText('Sent')).toBeInTheDocument();
    expect(screen.getByText(/not confirmed receipt/)).toBeVisible();
    expect(screen.getByText('vm-offline-101 +1 more')).toBeInTheDocument();
    expect(screen.getByText(/Authentication failure/)).toBeInTheDocument();
    expect(screen.getByText(/HTTP 401 Unauthorized/)).toBeInTheDocument();
  });

  it('makes recent delivery activity a named keyboard scroll target', () => {
    render(() => (
      <AlertDeliveryLogCard
        log={log}
        unavailable={false}
        refreshing={false}
        onRefresh={vi.fn()}
        webhooks={webhooks}
      />
    ));

    const activity = screen.getByRole('list');
    expect(activity).toHaveAccessibleName('Recent delivery activity');
    expect(activity).toHaveAttribute('tabindex', '0');
    activity.focus();
    expect(activity).toHaveFocus();
  });

  it('keeps the reason and next step visible when there is only one cause', () => {
    render(() => (
      <AlertDeliveryLogCard
        log={{ ...log, entries: [log.entries[0]] }}
        unavailable={false}
        refreshing={false}
        onRefresh={vi.fn()}
        webhooks={webhooks}
      />
    ));
    expect(screen.getByText(/Check the login, token and permissions/)).toBeVisible();
    const diagnostic = screen.getByText(/HTTP 401 Unauthorized/);
    expect(diagnostic.closest('details')).not.toHaveAttribute('open');
    fireEvent.click(screen.getByText('Technical details'));
    expect(diagnostic.closest('details')).toHaveAttribute('open');
    expect(diagnostic).toBeVisible();
  });

  it('stops advising a settings change when the selected failures have been repaired', () => {
    const [entry, setEntry] = createSignal(log.entries[0]);
    render(() => (
      <AlertDeliveryLogCard
        log={{ ...log, entries: [entry()] }}
        selectedFailureClass="authentication"
        unavailable={false}
        refreshing={false}
        onRefresh={vi.fn()}
        webhooks={webhooks}
      />
    ));
    expect(screen.getByTestId('delivery-log-cause-guidance')).toHaveTextContent(
      'Check destination credentials, tokens, and account permissions.',
    );
    setEntry({ ...log.entries[0], followUp: 'sent' });
    expect(screen.getByText('Sent later')).toBeVisible();
    expect(screen.queryByTestId('delivery-log-cause-guidance')).toBeNull();
    expect(screen.queryByText(/Check the login/)).toBeNull();
  });

  it('keeps repaired failures historical under filters and expands each attempt independently', () => {
    const failed = { ...log.entries[0], followUp: 'sent' as const };
    const sent = {
      ...failed,
      outcome: 'sent' as const,
      followUp: undefined,
      attempts: 1,
      success: true,
      errorMessage: undefined,
      failureClass: undefined,
    };
    render(() => (
      <AlertDeliveryLogCard
        log={{ ...log, entries: [sent, failed] }}
        unavailable={false}
        refreshing={false}
        onRefresh={vi.fn()}
        webhooks={webhooks}
        destinationsAvailable
        onJumpToDestination={vi.fn()}
      />
    ));
    const toggles = screen.getAllByRole('button', { name: 'vm-offline-101 +1 more' });
    expect(toggles).toHaveLength(2);
    expect(toggles[0].getAttribute('aria-controls')).not.toEqual(
      toggles[1].getAttribute('aria-controls'),
    );
    fireEvent.click(toggles[1]);
    expect(toggles[0]).toHaveAttribute('aria-expanded', 'false');
    expect(toggles[1]).toHaveAttribute('aria-expanded', 'true');
    expect(screen.getAllByText('vm-offline-102')).toHaveLength(1);
    fireEvent.click(screen.getByRole('button', { name: 'Failures & retries (1)' }));
    expect(screen.getByText('Sent later')).toBeVisible();
    expect(screen.getByText('Authentication failure')).toBeVisible();
    expect(screen.getByText(/HTTP 401 Unauthorized/)).toBeInTheDocument();
    expect(screen.queryByText(/Check the login/)).toBeNull();
    expect(screen.queryByText('Not retried')).toBeNull();
    expect(screen.queryByText('Open settings')).toBeNull();
    expect(screen.queryByText('Failed, retries stopped')).toBeNull();
  });

  it.each([
    ['retried', 'Earlier attempt'],
    ['cancelled', 'Cancelled later'],
    ['requeued', 'Retry queued'],
  ] as const)('does not show stale instructions after a delivery is %s', (followUp, label) => {
    render(() => (
      <AlertDeliveryLogCard
        log={{ ...log, entries: [{ ...log.entries[0], followUp }] }}
        unavailable={false}
        refreshing={false}
        onRefresh={vi.fn()}
        webhooks={webhooks}
        destinationsAvailable
        onJumpToDestination={vi.fn()}
      />
    ));
    expect(screen.getByText(label)).toBeVisible();
    expect(screen.queryByText('Not retried')).toBeNull();
    expect(screen.queryByText('Open settings')).toBeNull();
  });

  it('retains the keyboard scroll target when fresh attempts replace loaded rows', () => {
    const [currentLog, setCurrentLog] = createSignal<NotificationDeliveryLog>(log);
    render(() => (
      <AlertDeliveryLogCard
        log={currentLog()}
        unavailable={false}
        refreshing={false}
        onRefresh={vi.fn()}
        webhooks={webhooks}
      />
    ));
    const activity = screen.getByRole('list');
    activity.focus();
    expect(activity).toHaveFocus();

    setCurrentLog({ ...log, entries: [log.entries[1]] });
    expect(screen.getByRole('list')).toBe(activity);
    expect(activity).toHaveFocus();
    expect(activity).toHaveAccessibleName('Recent delivery activity');
    expect(screen.getAllByRole('listitem')).toHaveLength(1);
  });

  it('keeps independently readable held activity reachable by keyboard', () => {
    render(() => (
      <AlertDeliveryLogCard
        log={null}
        unavailable={true}
        refreshing={false}
        onRefresh={vi.fn()}
        webhooks={webhooks}
        heldEvents={[
          {
            id: 25,
            occurredAt: '2026-10-26T10:00:00Z',
            type: 'notification_suppressed',
            alertId: 'held-keyboard-evidence',
            reason: 'flapping',
          },
        ]}
      />
    ));

    expect(screen.getByRole('alert')).toHaveTextContent(/could not read the delivery log/);
    const activity = screen.getByRole('list');
    expect(activity).toHaveAccessibleName('Recent delivery activity');
    expect(activity).toHaveAttribute('tabindex', '0');
    activity.focus();
    expect(activity).toHaveFocus();
    expect(screen.getAllByRole('listitem')).toHaveLength(1);
    expect(screen.getByText('held-keyboard-evidence')).toBeInTheDocument();
  });

  it('keeps refresh keyboard focus while busy without admitting duplicate reads', () => {
    const [refreshing, setRefreshing] = createSignal(false);
    const onRefresh = vi.fn(() => setRefreshing(true));
    render(() => (
      <AlertDeliveryLogCard
        log={log}
        unavailable={false}
        refreshing={refreshing()}
        onRefresh={onRefresh}
        webhooks={webhooks}
      />
    ));
    const refresh = screen.getByRole('button', { name: 'Refresh delivery status' });
    refresh.focus();
    refresh.click();
    expect(onRefresh).toHaveBeenCalledTimes(1);
    expect(refresh).toHaveAttribute('aria-disabled', 'true');
    // Native disabled controls lose keyboard focus in WebKit. Keep the
    // button mounted and focusable, but reject both mouse and keyboard clicks.
    expect(refresh).not.toHaveAttribute('disabled');
    expect(refresh).toHaveFocus();
    refresh.click();
    expect(onRefresh).toHaveBeenCalledTimes(1);

    setRefreshing(false);
    expect(refresh).toHaveAttribute('aria-disabled', 'false');
    expect(refresh).toHaveFocus();
    refresh.click();
    expect(onRefresh).toHaveBeenCalledTimes(2);
  });

  it('says test sends are not listed so their absence is not read as failure', () => {
    render(() => (
      <AlertDeliveryLogCard
        log={log}
        unavailable={false}
        refreshing={false}
        onRefresh={vi.fn()}
        webhooks={webhooks}
      />
    ));

    expect(screen.getByText(/Test sends skip the queue/)).toBeInTheDocument();
  });

  it.each([
    ['retry', 'Retrying'],
    ['failed', 'Failed'],
    ['dead_letter', 'Failed, retries stopped'],
    ['cancelled', 'Cancelled'],
  ] as const)(
    'replaces a previous successful row with %s evidence on refresh',
    (outcome, label) => {
      const [currentLog, setCurrentLog] = createSignal<NotificationDeliveryLog>({
        ...log,
        entries: [log.entries[1]],
      });
      render(() => (
        <AlertDeliveryLogCard
          log={currentLog()}
          unavailable={false}
          refreshing={false}
          onRefresh={vi.fn()}
          webhooks={webhooks}
        />
      ));
      expect(screen.getByText('Sent')).toBeInTheDocument();

      setCurrentLog({
        ...log,
        entries: [{ ...log.entries[0], outcome }],
      });

      expect(screen.getByText(label)).toBeInTheDocument();
      expect(screen.queryByText('Sent')).not.toBeInTheDocument();
      expect(screen.queryByText('disk-critical-1')).not.toBeInTheDocument();
      expect(screen.getByText('Ops Discord')).toBeInTheDocument();
      expect(screen.getAllByRole('listitem')).toHaveLength(1);
    },
  );

  it('renders an honest empty state when no deliveries were attempted', () => {
    render(() => (
      <AlertDeliveryLogCard
        log={{
          entries: [],
          windowDays: 30,
          completedRetentionDays: 7,
          deadLetterRetentionDays: 30,
        }}
        unavailable={false}
        refreshing={false}
        onRefresh={vi.fn()}
        webhooks={[]}
      />
    ));

    expect(screen.getByText(/No alert deliveries were attempted/)).toBeInTheDocument();
  });

  it('shows the mixed retention windows and visible correlation timestamps', () => {
    const { container } = render(() => (
      <AlertDeliveryLogCard
        log={log}
        unavailable={false}
        refreshing={false}
        onRefresh={vi.fn()}
        webhooks={webhooks}
      />
    ));

    expect(screen.getByText(/Completed attempts are retained for 7 days/)).toBeInTheDocument();
    expect(
      screen.getByText(/Deliveries Pulse has stopped retrying remain available for 30 days/),
    ).toBeInTheDocument();
    const timestamps = Array.from(container.querySelectorAll('time'));
    expect(timestamps[0]).toHaveAttribute('datetime', log.entries[0].timestamp);
    expect(timestamps[0]).not.toHaveTextContent(/ago$/);
  });

  it('interleaves held notifications with delivery attempts, newest first', () => {
    const heldEvents: AlertEvent[] = [
      {
        id: 1,
        occurredAt: new Date(activityTime - 30_000).toISOString(),
        type: 'notification_suppressed',
        alertId: 'cpu-alert-1',
        resourceName: 'pve1',
        alertType: 'cpu',
        reason: 'flapping',
        message: 'Notification suppressed: alert is flapping.',
      },
      {
        id: 2,
        occurredAt: new Date(activityTime - 90_000).toISOString(),
        type: 'notification_deferred',
        alertId: 'mem-alert-1',
        resourceName: 'pve2',
        alertType: 'memory',
        reason: 'quiet_hours:performance',
        message: 'Notification deferred by quiet hours; the queue replays it when they end.',
      },
    ];

    render(() => (
      <AlertDeliveryLogCard
        log={log}
        unavailable={false}
        refreshing={false}
        onRefresh={vi.fn()}
        webhooks={webhooks}
        heldEvents={heldEvents}
      />
    ));

    expect(screen.getByText('Held')).toBeInTheDocument();
    expect(screen.getByText('pve1 (CPU)')).toBeInTheDocument();
    expect(screen.getByText('Flapping')).toBeInTheDocument();
    expect(screen.getByText('Deferred')).toBeInTheDocument();
    expect(screen.getByText('pve2 (Memory)')).toBeInTheDocument();
    expect(screen.getByText('Quiet hours')).toBeInTheDocument();

    const rows = mergeDeliveryLogRows(log.entries, heldEvents);
    expect(rows.map((row) => row.kind)).toEqual(['held', 'attempt', 'held', 'attempt']);
  });

  it('shows held rows even when no delivery was attempted', () => {
    render(() => (
      <AlertDeliveryLogCard
        log={{
          entries: [],
          windowDays: 30,
          completedRetentionDays: 7,
          deadLetterRetentionDays: 30,
        }}
        unavailable={false}
        refreshing={false}
        onRefresh={vi.fn()}
        webhooks={[]}
        heldEvents={[
          {
            id: 3,
            occurredAt: new Date().toISOString(),
            type: 'notification_suppressed',
            alertId: 'held-only',
            resourceName: 'nas-1',
            alertType: 'usage',
            reason: 'notifications_inactive',
            message: 'Notification suppressed: alert delivery is not turned on.',
          },
        ]}
      />
    ));

    expect(screen.getByText('Held')).toBeInTheDocument();
    expect(screen.getByText('Delivery not turned on')).toBeInTheDocument();
    expect(screen.queryByText(/No alert deliveries were attempted/)).not.toBeInTheDocument();
  });

  it('hides previously loaded rows during an outage and restores fresh results after recovery', () => {
    const [currentLog, setCurrentLog] = createSignal<NotificationDeliveryLog>(log);
    const [unavailable, setUnavailable] = createSignal(false);
    render(() => (
      <AlertDeliveryLogCard
        log={currentLog()}
        unavailable={unavailable()}
        refreshing={false}
        onRefresh={vi.fn()}
        webhooks={webhooks}
      />
    ));

    expect(screen.getByText('Ops Discord')).toBeInTheDocument();
    setUnavailable(true);
    expect(screen.getByRole('alert')).toHaveTextContent(/could not read the delivery log/);
    expect(screen.queryByRole('list')).not.toBeInTheDocument();
    expect(screen.queryByText('Sent')).not.toBeInTheDocument();
    expect(screen.queryByText(/No alert deliveries were attempted/)).not.toBeInTheDocument();

    setCurrentLog({ ...log, entries: [log.entries[1]] });
    setUnavailable(false);
    expect(screen.queryByRole('alert')).not.toBeInTheDocument();
    expect(screen.getByText('Sent')).toBeInTheDocument();
    expect(screen.queryByText('Ops Discord')).not.toBeInTheDocument();
    expect(screen.getAllByRole('listitem')).toHaveLength(1);

    setCurrentLog({ ...log, entries: [] });
    expect(screen.getByText(/No alert deliveries were attempted/)).toBeInTheDocument();
    expect(screen.queryByRole('list')).not.toBeInTheDocument();
  });

  it('hides held rows when their own read fails and restores them on recovery', () => {
    const [unavailable, setUnavailable] = createSignal(false);
    const [heldEvents, setHeldEvents] = createSignal<AlertEvent[]>([
      {
        id: 4,
        occurredAt: '2026-09-07T08:00:00Z',
        type: 'notification_deferred',
        alertId: 'quiet-hours-alert',
        resourceName: 'nas-quiet',
        alertType: 'usage',
        reason: 'quiet_hours:performance',
        message: 'Notification deferred by quiet hours.',
      },
    ]);
    render(() => (
      <AlertDeliveryLogCard
        log={{ ...log, entries: [] }}
        unavailable={false}
        heldEventsUnavailable={unavailable()}
        refreshing={false}
        onRefresh={vi.fn()}
        webhooks={[]}
        heldEvents={heldEvents()}
      />
    ));

    expect(screen.getByText('Deferred')).toBeInTheDocument();
    setUnavailable(true);
    expect(screen.getByRole('alert')).toHaveTextContent(
      /could not read held or deferred notifications/,
    );
    expect(screen.queryByRole('list')).not.toBeInTheDocument();
    expect(screen.queryByText('nas-quiet (usage)')).not.toBeInTheDocument();
    expect(screen.queryByText(/No alert deliveries were attempted/)).not.toBeInTheDocument();

    setUnavailable(false);
    expect(screen.queryByRole('alert')).not.toBeInTheDocument();
    expect(screen.getByText('Deferred')).toBeInTheDocument();
    expect(screen.getAllByRole('listitem')).toHaveLength(1);

    setUnavailable(true);
    setHeldEvents([]);
    setUnavailable(false);
    expect(screen.queryByText('Deferred')).not.toBeInTheDocument();
    expect(screen.queryByRole('list')).not.toBeInTheDocument();
    expect(screen.getByText(/No alert deliveries were attempted/)).toBeInTheDocument();
  });

  it('reports an unreadable log as unavailable instead of empty', () => {
    render(() => (
      <AlertDeliveryLogCard
        log={null}
        unavailable={true}
        refreshing={false}
        onRefresh={vi.fn()}
        webhooks={[]}
      />
    ));

    expect(screen.getByRole('alert')).toHaveTextContent(/could not read the delivery log/);
    expect(screen.queryByText(/No alert deliveries were attempted/)).not.toBeInTheDocument();
  });
  it('keeps independently readable held evidence when delivery attempts are unavailable', () => {
    render(() => (
      <AlertDeliveryLogCard
        log={log}
        unavailable={true}
        refreshing={false}
        heldEvents={[
          {
            id: 7,
            type: 'notification_deferred',
            alertId: 'held-known',
            occurredAt: '2026-10-03T10:00:00Z',
            reason: 'quiet_hours:performance',
          },
        ]}
        onRefresh={vi.fn()}
        webhooks={webhooks}
      />
    ));
    expect(screen.getByRole('alert')).toHaveTextContent(/could not read the delivery log/);
    expect(screen.getByText('held-known')).toBeInTheDocument();
    expect(screen.getByText('Quiet hours')).toBeInTheDocument();
    expect(screen.queryByText('Sent')).not.toBeInTheDocument();
    expect(screen.queryByText(/No alert deliveries were attempted/)).not.toBeInTheDocument();
  });

  it('reports missing held evidence without hiding readable attempts', () => {
    render(() => (
      <AlertDeliveryLogCard
        log={log}
        unavailable={false}
        refreshing={false}
        heldEventsUnavailable={true}
        heldEvents={[
          {
            id: 8,
            type: 'notification_suppressed',
            alertId: 'stale-held',
            occurredAt: '2026-10-03T10:00:00Z',
          },
        ]}
        onRefresh={vi.fn()}
        webhooks={webhooks}
      />
    ));
    expect(screen.getByRole('alert')).toHaveTextContent(
      /could not read held or deferred notifications/,
    );
    expect(screen.getByText('Sent')).toBeInTheDocument();
    expect(screen.getByText('Ops Discord')).toBeInTheDocument();
    expect(screen.queryByText('stale-held')).not.toBeInTheDocument();
  });

  it('does not claim an empty activity window while held evidence is pending', () => {
    render(() => (
      <AlertDeliveryLogCard
        log={{ ...log, entries: [] }}
        unavailable={false}
        refreshing={false}
        refreshingHeldEvents={true}
        onRefresh={vi.fn()}
        webhooks={[]}
      />
    ));
    expect(screen.getByRole('status')).toHaveTextContent(
      'Loading held and deferred notifications...',
    );
    expect(screen.queryByText(/No alert deliveries were attempted/)).not.toBeInTheDocument();
    // A slow held read must not prevent a new delivery-attempt refresh.
    expect(screen.getByRole('button', { name: 'Refresh delivery status' })).toBeEnabled();
  });

  it('does not claim an empty activity window when held evidence is unavailable', () => {
    render(() => (
      <AlertDeliveryLogCard
        log={{ ...log, entries: [] }}
        unavailable={false}
        refreshing={false}
        heldEventsUnavailable={true}
        onRefresh={vi.fn()}
        webhooks={[]}
      />
    ));
    expect(screen.getByRole('alert')).toHaveTextContent(
      /could not read held or deferred notifications/,
    );
    expect(screen.queryByText(/No alert deliveries were attempted/)).not.toBeInTheDocument();
  });

  it('labels the initial attempt read as loading rather than empty', () => {
    render(() => (
      <AlertDeliveryLogCard
        log={null}
        unavailable={false}
        refreshing={true}
        onRefresh={vi.fn()}
        webhooks={[]}
      />
    ));
    expect(screen.getByRole('status')).toHaveTextContent('Loading delivery attempts...');
    expect(screen.queryByText(/No alert deliveries were attempted/)).not.toBeInTheDocument();
  });

  it("keeps each row's age tooltip moving while the log is not refreshed", () => {
    vi.useFakeTimers({
      toFake: ['Date', 'setInterval', 'clearInterval'],
      now: Date.parse('2026-08-27T12:05:00Z'),
    });

    try {
      render(() => (
        <AlertDeliveryLogCard
          log={{
            ...log,
            entries: [{ ...log.entries[1], timestamp: '2026-08-27T12:00:00Z' }],
          }}
          unavailable={false}
          refreshing={false}
          onRefresh={vi.fn()}
          webhooks={webhooks}
        />
      ));
      const time = () => document.querySelector('time[datetime="2026-08-27T12:00:00Z"]');

      expect(time()).toHaveAttribute('title', '5 mins ago');

      // The log is not re-read: the entry never changes and only the clock moves.
      vi.advanceTimersByTime(2 * 60 * 2 * RELATIVE_TIME_TICK_MS);

      expect(time()).toHaveAttribute('title', '2 hours ago');
    } finally {
      vi.useRealTimers();
    }
  });

  it('uses semantic neutral tokens and accessible touch/focus styling on the refresh control', () => {
    const { container } = render(() => (
      <AlertDeliveryLogCard
        log={log}
        unavailable={false}
        refreshing={false}
        onRefresh={vi.fn()}
        webhooks={webhooks}
      />
    ));

    const refresh = screen.getByRole('button', { name: 'Refresh delivery status' });
    expect(refresh.className).toContain('min-h-11');
    expect(refresh.className).toContain('focus-visible:ring-2');
    expect(refresh.className).toContain('border-border');
    expect(refresh.className).toContain('text-base-content');
    expect(refresh).toHaveAttribute('aria-busy', 'false');
    expect(refresh.querySelector('svg')).toHaveAttribute('aria-hidden', 'true');
    expect(container.innerHTML).not.toMatch(/(?:text|bg|border|divide)-gray-/);
  });

  it('shows held explanations visibly, retry attempt counts, and expandable multi-alert batches', () => {
    const heldEvents: AlertEvent[] = [
      {
        id: 41,
        occurredAt: '2026-12-06T12:27:00Z',
        type: 'notification_deferred',
        alertId: 'pve-node-2::cpu',
        resourceName: 'pve-node-2',
        alertType: 'cpu',
        reason: 'quiet_hours:performance',
        message: 'Notification deferred by quiet hours; the queue replays it at 07:00 UTC.',
      },
    ];
    render(() => (
      <AlertDeliveryLogCard
        log={log}
        unavailable={false}
        refreshing={false}
        onRefresh={vi.fn()}
        webhooks={webhooks}
        heldEvents={heldEvents}
      />
    ));

    expect(
      screen.getByText('Notification deferred by quiet hours; the queue replays it at 07:00 UTC.'),
    ).toBeVisible();
    expect(screen.getByText('3 attempts')).toBeInTheDocument();

    const batchToggle = screen.getByRole('button', { name: 'vm-offline-101 +1 more' });
    expect(batchToggle).toHaveAttribute('aria-expanded', 'false');
    expect(screen.queryByText('vm-offline-102')).not.toBeInTheDocument();

    fireEvent.click(batchToggle);
    expect(batchToggle).toHaveAttribute('aria-expanded', 'true');
    expect(screen.getByText('vm-offline-101')).toBeInTheDocument();
    expect(screen.getByText('vm-offline-102')).toBeInTheDocument();
  });

  it('filters mixed delivery activity by outcome and recovers inline when a refresh empties the filter', () => {
    const [currentLog, setCurrentLog] = createSignal<NotificationDeliveryLog>(log);
    const heldEvents: AlertEvent[] = [
      {
        id: 42,
        occurredAt: '2026-12-06T12:27:00Z',
        type: 'notification_suppressed',
        alertId: 'pve-node-1::temp',
        resourceName: 'pve-node-1',
        alertType: 'temperature',
        reason: 'flapping',
        message: 'Notification suppressed: alert is flapping.',
      },
    ];
    render(() => (
      <AlertDeliveryLogCard
        log={currentLog()}
        unavailable={false}
        refreshing={false}
        onRefresh={vi.fn()}
        webhooks={webhooks}
        heldEvents={heldEvents}
      />
    ));

    const filterGroup = screen.getByRole('group', { name: 'Filter delivery activity' });
    expect(filterGroup).toBeInTheDocument();
    const problemsBtn = screen.getByRole('button', { name: 'Failures & retries (1)' });
    const heldBtn = screen.getByRole('button', { name: 'Held & deferred (1)' });
    const sentBtn = screen.getByRole('button', { name: 'Sent (1)' });

    problemsBtn.focus();
    fireEvent.click(problemsBtn);
    expect(problemsBtn).toHaveAttribute('aria-pressed', 'true');
    expect(problemsBtn).toHaveFocus();
    expect(screen.getAllByRole('listitem')).toHaveLength(1);
    expect(screen.getByText('Ops Discord')).toBeInTheDocument();
    expect(screen.queryByText('Email')).not.toBeInTheDocument();

    fireEvent.click(heldBtn);
    expect(screen.getAllByRole('listitem')).toHaveLength(1);
    expect(screen.getByText('pve-node-1 (Temperature)')).toBeInTheDocument();

    fireEvent.click(sentBtn);
    expect(screen.getAllByRole('listitem')).toHaveLength(1);
    expect(screen.getByText('Email')).toBeInTheDocument();

    // Switch to Failures & retries, then clear failures on refresh
    fireEvent.click(problemsBtn);
    setCurrentLog({ ...log, entries: [log.entries[1]] });
    expect(screen.getByText('No delivery activity matches this filter.')).toBeInTheDocument();
    expect(screen.queryByRole('list')).not.toBeInTheDocument();

    fireEvent.click(screen.getByRole('button', { name: 'Show all activity' }));
    expect(screen.getAllByRole('listitem')).toHaveLength(2);
    expect(screen.getByText('Email')).toBeInTheDocument();
  });

  it('omits bogus year-1 timestamps when a Go zero-time is present in activity rows', () => {
    const { container } = render(() => (
      <AlertDeliveryLogCard
        log={{
          ...log,
          entries: [{ ...log.entries[1], timestamp: '0001-01-01T00:00:00Z' }],
        }}
        unavailable={false}
        refreshing={false}
        onRefresh={vi.fn()}
        webhooks={webhooks}
      />
    ));

    expect(screen.getByText('Time unavailable')).toBeInTheDocument();
    expect(container.querySelector('time')).toBeNull();
    expect(container.textContent).not.toMatch(/1\/1\/1|0001/);
  });

  it('formats machine alert types on held and deferred rows into human-readable labels', () => {
    render(() => (
      <AlertDeliveryLogCard
        log={{ ...log, entries: [] }}
        unavailable={false}
        refreshing={false}
        onRefresh={vi.fn()}
        webhooks={webhooks}
        heldEvents={[
          {
            id: 51,
            occurredAt: '2026-12-06T13:28:00Z',
            type: 'notification_deferred',
            alertId: 'db::disk_temperature',
            resourceName: 'database',
            alertType: 'disk_temperature',
            reason: 'quiet_hours',
          },
          {
            id: 52,
            occurredAt: '2026-12-06T13:22:00Z',
            type: 'notification_suppressed',
            alertId: 'node1::host_offline',
            resourceName: 'pve-node-1',
            alertType: 'host_offline',
            reason: 'flapping',
          },
        ]}
      />
    ));

    expect(screen.getByText('database (Temperature)')).toBeInTheDocument();
    expect(screen.getByText('pve-node-1 (Host Offline)')).toBeInTheDocument();
    expect(screen.queryByText(/disk_temperature/)).toBeNull();
    expect(screen.queryByText(/host_offline/)).toBeNull();
  });

  it('formats all backend suppression reasons into plain-language held labels', () => {
    const cases = [
      ['operator_maintenance', 'Maintenance window'],
      ['operator_muted', 'Resource muted'],
      ['operator_retired', 'Resource retired'],
      ['operator_expected_offline', 'Expected offline'],
      ['docker_runtime_container_mute', 'Container runtime muted'],
      ['correlated_primary', 'Grouped under primary alert'],
      ['awaiting_backup_evaluation', 'Awaiting backup check'],
      ['snoozed', 'Snoozed'],
    ] as const;

    render(() => (
      <AlertDeliveryLogCard
        log={{ ...log, entries: [] }}
        unavailable={false}
        refreshing={false}
        onRefresh={vi.fn()}
        webhooks={webhooks}
        heldEvents={cases.map(([reason], idx) => ({
          id: 200 + idx,
          occurredAt: `2026-12-15T17:${String(50 - idx).padStart(2, '0')}:00Z`,
          type: 'notification_suppressed' as const,
          alertId: `alert-${reason}`,
          resourceName: `res-${idx}`,
          alertType: 'cpu',
          reason,
        }))}
      />
    ));

    for (const [rawReason, label] of cases) {
      expect(screen.getByText(label)).toBeInTheDocument();
      expect(screen.queryByText(rawReason)).toBeNull();
    }
  });

  it('tags non-retryable failure rows as Not retried while leaving retryable causes untagged', () => {
    const mixedLog: NotificationDeliveryLog = {
      ...log,
      entries: [
        {
          ...log.entries[0],
          notificationId: 'auth-fail',
          failureClass: 'authentication',
          attempts: 1,
          errorMessage: 'HTTP 401 Unauthorized',
        },
        {
          ...log.entries[0],
          notificationId: 'rejected-fail',
          failureClass: 'rejected',
          attempts: 1,
          errorMessage: 'HTTP 400 Bad Request',
        },
        {
          ...log.entries[0],
          notificationId: 'rate-limit-retry',
          outcome: 'retry',
          failureClass: 'rate_limited',
          attempts: 2,
          errorMessage: 'HTTP 429 Too Many Requests',
        },
        {
          ...log.entries[0],
          notificationId: 'conn-fail',
          failureClass: 'connectivity',
          attempts: 4,
          errorMessage: 'dial tcp timeout',
        },
        log.entries[1],
      ],
    };

    render(() => (
      <AlertDeliveryLogCard
        log={mixedLog}
        unavailable={false}
        refreshing={false}
        onRefresh={vi.fn()}
        webhooks={webhooks}
      />
    ));

    const items = screen.getAllByRole('listitem');
    expect(items).toHaveLength(5);
    expect(items[0].querySelector('[data-testid="delivery-log-not-retried"]')).toHaveTextContent(
      'Not retried',
    );
    expect(items[0]).toHaveTextContent('Authentication failure');
    expect(items[0]).toHaveTextContent('HTTP 401 Unauthorized');
    expect(items[0].textContent).not.toContain(' : ');
    expect(items[1].querySelector('[data-testid="delivery-log-not-retried"]')).toHaveTextContent(
      'Not retried',
    );
    expect(items[1]).toHaveTextContent('Rejected by destination');
    expect(items[1]).toHaveTextContent('HTTP 400 Bad Request');
    expect(items[2].querySelector('[data-testid="delivery-log-not-retried"]')).toBeNull();
    expect(items[3].querySelector('[data-testid="delivery-log-not-retried"]')).toBeNull();
    expect(items[4].querySelector('[data-testid="delivery-log-not-retried"]')).toBeNull();
  });

  it('filters multi-cause failures by cause and recovers cleanly when a selected cause has no recent rows', () => {
    const [selectedCause, setSelectedCause] = createSignal<string | null>(null);
    const mixedLog: NotificationDeliveryLog = {
      ...log,
      entries: [
        {
          ...log.entries[0],
          notificationId: 'rate-1',
          outcome: 'retry',
          failureClass: 'rate_limited',
          errorMessage: 'HTTP 429 Too Many Requests',
        },
        {
          ...log.entries[0],
          notificationId: 'rate-2',
          outcome: 'dead_letter',
          failureClass: 'rate_limited',
          errorMessage: 'SMTP 421 rate limit exceeded',
        },
        {
          ...log.entries[0],
          notificationId: 'auth-1',
          outcome: 'dead_letter',
          failureClass: 'authentication',
          errorMessage: 'HTTP 401 Unauthorized',
        },
        log.entries[1],
      ],
    };

    render(() => (
      <AlertDeliveryLogCard
        log={mixedLog}
        unavailable={false}
        refreshing={false}
        onRefresh={vi.fn()}
        webhooks={webhooks}
        selectedFailureClass={selectedCause()}
        onSelectFailureClass={setSelectedCause}
      />
    ));

    // Cause chips stay tucked away in the default All view so phones keep row density,
    // then appear when filtering Failures & retries or selecting a cause directly.
    expect(screen.queryByRole('group', { name: 'Filter failures by cause' })).toBeNull();

    fireEvent.click(screen.getByRole('button', { name: 'Failures & retries (3)' }));
    const causeGroup = screen.getByRole('group', { name: 'Filter failures by cause' });
    expect(causeGroup).toHaveTextContent('Cause (recent list):');
    const causeButtons = Array.from(causeGroup.querySelectorAll('button')).map(
      (btn) => btn.textContent,
    );
    expect(causeButtons).toEqual([
      'All causes (3)',
      'Rate limited (2)',
      'Authentication failure (1)',
    ]);
    expect(screen.getByRole('button', { name: 'All causes (3)' })).toHaveAttribute(
      'aria-pressed',
      'true',
    );

    fireEvent.click(screen.getByRole('button', { name: 'Authentication failure (1)' }));
    expect(selectedCause()).toBe('authentication');
    expect(screen.getByRole('button', { name: 'Failures & retries (3)' })).toHaveAttribute(
      'aria-pressed',
      'true',
    );
    expect(screen.getAllByRole('listitem')).toHaveLength(1);
    expect(screen.getByText(/HTTP 401 Unauthorized/)).toBeInTheDocument();

    // Selecting a 7-day cause from AlertDeliveryHealthCard that is absent from recent activity
    setSelectedCause('tls');
    expect(
      screen.getByText('No recent delivery activity matches TLS failure.'),
    ).toBeInTheDocument();
    expect(screen.getByRole('button', { name: 'TLS failure (0)' })).toHaveAttribute(
      'aria-pressed',
      'true',
    );

    fireEvent.click(screen.getByRole('button', { name: 'Show all activity' }));
    expect(selectedCause()).toBeNull();
    expect(screen.getAllByRole('listitem')).toHaveLength(4);
  });

  it('filters delivery attempts by destination, combines with cause filters, and keeps 44px phone touch targets', () => {
    const [selectedCause, setSelectedCause] = createSignal<string | null>(null);
    const multiDestLog: NotificationDeliveryLog = {
      ...log,
      entries: [
        {
          notificationId: 'wh-fail-1',
          type: 'webhook',
          destinationId: 'webhook:wh-ops',
          outcome: 'dead_letter',
          alertIds: ['vm-101'],
          alertCount: 1,
          attempts: 1,
          success: false,
          failureClass: 'rejected',
          errorMessage: 'HTTP 400 Bad Request',
          timestamp: '2026-12-20T03:50:00Z',
        },
        {
          notificationId: 'email-fail-1',
          type: 'email',
          destinationId: 'destination:email',
          outcome: 'failed',
          alertIds: ['node-1'],
          alertCount: 1,
          attempts: 1,
          success: false,
          failureClass: 'authentication',
          errorMessage: '535 Authentication failed',
          timestamp: '2026-12-20T03:45:00Z',
        },
        {
          notificationId: 'wh-sent-1',
          type: 'webhook',
          destinationId: 'webhook:wh-ops',
          outcome: 'sent',
          alertIds: ['vm-102'],
          alertCount: 1,
          attempts: 1,
          success: true,
          timestamp: '2026-12-20T03:40:00Z',
        },
      ],
    };
    const heldEvents: AlertEvent[] = [
      {
        id: 99,
        occurredAt: '2026-12-20T03:55:00Z',
        type: 'notification_deferred',
        alertId: 'pve::cpu',
        resourceName: 'pve1',
        alertType: 'cpu',
        reason: 'quiet_hours',
      },
    ];

    render(() => (
      <AlertDeliveryLogCard
        log={multiDestLog}
        unavailable={false}
        refreshing={false}
        onRefresh={vi.fn()}
        webhooks={webhooks}
        heldEvents={heldEvents}
        selectedFailureClass={selectedCause()}
        onSelectFailureClass={setSelectedCause}
      />
    ));

    const destGroup = screen.getByRole('group', {
      name: 'Filter delivery attempts by destination',
    });
    const destButtons = Array.from(destGroup.querySelectorAll('button'));
    expect(destButtons.map((btn) => btn.textContent)).toEqual([
      'All destinations (3)',
      'Ops Discord (2)',
      'Email (1)',
    ]);
    for (const button of destButtons) {
      expect(button.className).toContain('min-h-11');
    }

    // Selecting Ops Discord hides Email and held rows.
    fireEvent.click(screen.getByRole('button', { name: 'Ops Discord (2)' }));
    expect(screen.getAllByRole('listitem')).toHaveLength(2);
    expect(screen.queryByText('535 Authentication failed')).toBeNull();
    expect(screen.queryByText('pve1 (CPU)')).toBeNull();

    // Combining with a cause that only Email hit explains the empty intersection and lets one click reset.
    fireEvent.click(screen.getByRole('button', { name: 'Failures & retries (2)' }));
    const causeButtons = Array.from(
      screen.getByRole('group', { name: 'Filter failures by cause' }).querySelectorAll('button'),
    );
    for (const button of causeButtons) {
      expect(button.className).toContain('min-h-11');
    }
    fireEvent.click(screen.getByRole('button', { name: 'Authentication failure (1)' }));
    expect(screen.queryByTestId('delivery-log-cause-guidance')).toBeNull();
    expect(
      screen.getByText(
        'No recent delivery activity matches Authentication failure for Ops Discord.',
      ),
    ).toBeInTheDocument();

    fireEvent.click(screen.getByRole('button', { name: 'Show all activity' }));
    expect(selectedCause()).toBeNull();
    expect(screen.getAllByRole('listitem')).toHaveLength(4);

    // Switching to Held & deferred clears any active destination filter and hides the destination bar.
    fireEvent.click(screen.getByRole('button', { name: 'Ops Discord (2)' }));
    fireEvent.click(screen.getByRole('button', { name: 'Held & deferred (1)' }));
    expect(
      screen.queryByRole('group', { name: 'Filter delivery attempts by destination' }),
    ).toBeNull();
    expect(screen.getAllByRole('listitem')).toHaveLength(1);
    expect(screen.getByText('pve1 (CPU)')).toBeInTheDocument();
  });

  it('marks disabled and removed destinations truthfully and links active failures to their settings', () => {
    const onJumpToDestination = vi.fn();
    const [destinationsAvailable, setDestinationsAvailable] = createSignal(true);
    const mixedWebhooks: Webhook[] = [
      {
        id: 'wh-active',
        name: 'Ops Discord',
        url: 'https://discord.example.test/hook',
        method: 'POST',
        headers: {},
        enabled: true,
      },
      {
        id: 'wh-disabled',
        name: 'Muted Slack',
        url: 'https://hooks.slack.com/services/T/B/X',
        method: 'POST',
        headers: {},
        enabled: false,
      },
    ];
    const mixedLog: NotificationDeliveryLog = {
      ...log,
      entries: [
        {
          notificationId: 'wh-active-fail',
          type: 'webhook',
          destinationId: 'webhook:wh-active',
          outcome: 'failed',
          alertIds: ['a-1'],
          alertCount: 1,
          attempts: 1,
          success: false,
          failureClass: 'rejected',
          errorMessage: 'HTTP 400 Bad Request',
          timestamp: '2026-12-20T03:54:00Z',
        },
        {
          notificationId: 'wh-disabled-fail',
          type: 'webhook',
          destinationId: 'webhook:wh-disabled',
          outcome: 'retry',
          alertIds: ['a-2'],
          alertCount: 1,
          attempts: 2,
          success: false,
          failureClass: 'connectivity',
          errorMessage: 'dial tcp timeout',
          timestamp: '2026-12-20T03:53:00Z',
        },
        {
          notificationId: 'wh-removed-fail',
          type: 'webhook',
          destinationId: 'webhook:wh-deleted',
          outcome: 'dead_letter',
          alertIds: ['a-3'],
          alertCount: 1,
          attempts: 1,
          success: false,
          failureClass: 'rejected',
          errorMessage: 'HTTP 404 Not Found',
          timestamp: '2026-12-20T03:52:00Z',
        },
        {
          notificationId: 'email-disabled-fail',
          type: 'email',
          destinationId: 'destination:email',
          outcome: 'failed',
          alertIds: ['a-4'],
          alertCount: 1,
          attempts: 1,
          success: false,
          failureClass: 'authentication',
          errorMessage: '535 auth failed',
          timestamp: '2026-12-20T03:51:00Z',
        },
        {
          notificationId: 'apprise-fail',
          type: 'apprise',
          destinationId: 'destination:apprise',
          outcome: 'failed',
          alertIds: ['a-5'],
          alertCount: 1,
          attempts: 1,
          success: false,
          failureClass: 'configuration',
          errorMessage: 'invalid server url',
          timestamp: '2026-12-20T03:50:00Z',
        },
        {
          notificationId: 'wh-active-sent',
          type: 'webhook',
          destinationId: 'webhook:wh-active',
          outcome: 'sent',
          alertIds: ['a-6'],
          alertCount: 1,
          attempts: 1,
          success: true,
          timestamp: '2026-12-20T03:49:00Z',
        },
      ],
    };

    render(() => (
      <AlertDeliveryLogCard
        log={mixedLog}
        unavailable={false}
        refreshing={false}
        onRefresh={vi.fn()}
        webhooks={destinationsAvailable() ? mixedWebhooks : []}
        destinationsAvailable={destinationsAvailable()}
        emailEnabled={false}
        appriseEnabled={true}
        showFailureCauseGuidance={false}
        onJumpToDestination={onJumpToDestination}
      />
    ));

    const items = screen.getAllByRole('listitem');
    expect(items).toHaveLength(6);

    // Active failed webhook: no Disabled/Removed badge, has Open settings action.
    expect(items[0].querySelector('[data-testid="delivery-log-destination-state"]')).toBeNull();
    fireEvent.click(screen.getByRole('button', { name: 'Open settings for Ops Discord' }));
    expect(onJumpToDestination).toHaveBeenCalledWith({
      type: 'webhook',
      sectionId: 'webhook-notifications',
      webhookId: 'wh-active',
    });

    // Disabled webhook: marked Disabled, still jumps to its settings card.
    expect(
      items[1].querySelector('[data-testid="delivery-log-destination-state"]'),
    ).toHaveTextContent('Disabled');
    fireEvent.click(screen.getByRole('button', { name: 'Open settings for Muted Slack' }));
    expect(onJumpToDestination).toHaveBeenCalledWith({
      type: 'webhook',
      sectionId: 'webhook-notifications',
      webhookId: 'wh-disabled',
    });

    // Removed webhook: marked Removed, no dead Open settings link, grouped in filter as Removed webhook.
    expect(
      items[2].querySelector('[data-testid="delivery-log-destination-state"]'),
    ).toHaveTextContent('Removed');
    expect(items[2].querySelector('[data-testid="delivery-log-jump-destination"]')).toBeNull();
    expect(screen.getByRole('button', { name: 'Removed webhook (1)' })).toBeInTheDocument();

    // Disabled email and active apprise: accurate badges and section jumps.
    expect(
      items[3].querySelector('[data-testid="delivery-log-destination-state"]'),
    ).toHaveTextContent('Disabled');
    fireEvent.click(screen.getByRole('button', { name: 'Open settings for Email' }));
    expect(onJumpToDestination).toHaveBeenCalledWith({
      type: 'email',
      sectionId: 'email-notifications',
    });

    expect(items[4].querySelector('[data-testid="delivery-log-destination-state"]')).toBeNull();
    fireEvent.click(screen.getByRole('button', { name: 'Open settings for Apprise' }));
    expect(onJumpToDestination).toHaveBeenCalledWith({
      type: 'apprise',
      sectionId: 'apprise-notifications',
    });

    // Sent row omits Open settings.
    expect(items[5].querySelector('[data-testid="delivery-log-jump-destination"]')).toBeNull();

    // Fail-closed: when destinations could not load, withdraw Disabled/Removed badges and settings links.
    setDestinationsAvailable(false);
    expect(screen.queryAllByTestId('delivery-log-destination-state')).toHaveLength(0);
    expect(screen.queryAllByTestId('delivery-log-jump-destination')).toHaveLength(0);
    expect(screen.queryByRole('button', { name: /Removed webhook/ })).toBeNull();
  });

  it('keeps focus on cause and destination filter buttons and wraps long activity labels', () => {
    const longWebhooks: Webhook[] = [
      {
        id: 'wh-primary',
        name: 'Production On-Call - Primary PagerDuty (EU-West Critical)',
        url: 'https://events.pagerduty.com/v2/enqueue',
        method: 'POST',
        headers: {},
        enabled: true,
      },
      {
        id: 'wh-secondary',
        name: 'Production On-Call - Secondary Escalation Slack (EU-West)',
        url: 'https://hooks.slack.com/services/T/B/X',
        method: 'POST',
        headers: {},
        enabled: true,
      },
    ];
    const richLog: NotificationDeliveryLog = {
      ...log,
      entries: [
        {
          notificationId: 'batch-auth',
          type: 'webhook',
          destinationId: 'webhook:wh-primary',
          outcome: 'dead_letter',
          alertIds: ['vm-1', 'vm-2', 'vm-3'],
          alerts: [
            {
              id: 'vm-1',
              type: 'disk',
              resourceName: 'pve-prod-cluster-eu-west-node-01-storage-pool',
            },
          ],
          alertCount: 3,
          attempts: 3,
          success: false,
          failureClass: 'authentication',
          errorMessage: 'HTTP 401 Unauthorized',
          timestamp: '2026-12-26T19:17:00Z',
        },
        {
          notificationId: 'single-conn',
          type: 'webhook',
          destinationId: 'webhook:wh-secondary',
          outcome: 'retry',
          alertIds: ['node-1'],
          alerts: [
            {
              id: 'node-1',
              type: 'offline',
              resourceName: 'pve-prod-cluster-edge-gateway-01',
            },
          ],
          alertCount: 1,
          attempts: 2,
          success: false,
          failureClass: 'connectivity',
          errorMessage: 'dial tcp timeout',
          timestamp: '2026-12-26T19:13:00Z',
        },
      ],
    };
    const held: AlertEvent[] = [
      {
        id: 101,
        occurredAt: '2026-12-26T19:15:00Z',
        type: 'notification_deferred',
        alertId: 'vault-1',
        resourceName: 'pve-prod-cluster-eu-west-node-02-backup-vault',
        alertType: 'disk',
        reason: 'quiet_hours',
      },
    ];

    render(() => (
      <AlertDeliveryLogCard
        log={richLog}
        unavailable={false}
        refreshing={false}
        onRefresh={vi.fn()}
        webhooks={longWebhooks}
        heldEvents={held}
        destinationsAvailable
      />
    ));

    // Destination filter pill stays mounted and retains keyboard focus when toggled.
    const destBtn = screen.getByRole('button', {
      name: 'Production On-Call - Primary PagerDuty (EU-West Critical) (1)',
    });
    destBtn.focus();
    expect(destBtn).toHaveFocus();
    fireEvent.click(destBtn);
    expect(destBtn.isConnected).toBe(true);
    expect(destBtn).toHaveFocus();
    expect(destBtn).toHaveAttribute('aria-pressed', 'true');
    fireEvent.click(destBtn);
    expect(destBtn.isConnected).toBe(true);
    expect(destBtn).toHaveFocus();
    expect(destBtn).toHaveAttribute('aria-pressed', 'false');

    // Cause filter pill stays mounted and retains keyboard focus when toggled.
    fireEvent.click(screen.getByRole('button', { name: 'Failures & retries (2)' }));
    const causeBtn = screen.getByRole('button', { name: 'Authentication failure (1)' });
    causeBtn.focus();
    expect(causeBtn).toHaveFocus();
    fireEvent.click(causeBtn);
    expect(causeBtn.isConnected).toBe(true);
    expect(causeBtn).toHaveFocus();
    expect(causeBtn).toHaveAttribute('aria-pressed', 'true');
    fireEvent.click(causeBtn);
    expect(causeBtn.isConnected).toBe(true);
    expect(causeBtn).toHaveFocus();
    expect(causeBtn).toHaveAttribute('aria-pressed', 'false');

    // Reset filter and verify activity labels wrap instead of truncating.
    fireEvent.click(screen.getByRole('button', { name: 'All (3)' }));
    const destinationLabel = screen.getByText(
      'Production On-Call - Primary PagerDuty (EU-West Critical)',
    );
    const batchButton = screen.getByRole('button', {
      name: 'pve-prod-cluster-eu-west-node-01-storage-pool (Disk) +2 more',
    });
    const singleSummary = screen.getByText('pve-prod-cluster-edge-gateway-01 (Offline)');
    const heldResource = screen.getByText('pve-prod-cluster-eu-west-node-02-backup-vault (Disk)');
    const heldReason = screen.getByText('Quiet hours');
    for (const el of [destinationLabel, batchButton, singleSummary, heldResource, heldReason]) {
      expect(el.className).not.toContain('truncate');
      expect(el.className).toContain('[overflow-wrap:anywhere]');
    }
  });
});
