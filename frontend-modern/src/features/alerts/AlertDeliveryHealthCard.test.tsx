import { cleanup, fireEvent, render, screen, within } from '@solidjs/testing-library';
import { MemoryRouter, Route, Router } from '@solidjs/router';
import { createSignal } from 'solid-js';
import { afterEach, describe, expect, it, vi } from 'vitest';

import type { NotificationQueueHealth } from '@/api/notifications';

import { AlertQueueActionFeedback } from './AlertQueueActionFeedback';
import { AlertDeliveryHealthCard } from './AlertDeliveryHealthCard';
import { AlertDeliveryLogCard } from './AlertDeliveryLogCard';
import { DELIVERY_ACTIVITY_URL } from './deliveryDiagnosisPresentation';

const degradedHealth: NotificationQueueHealth = {
  pending: 2,
  sending: 0,
  sent: 12,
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

describe('AlertDeliveryHealthCard', () => {
  afterEach(() => cleanup());

  it('says that Pulse is still trying a delivery that keeps failing', () => {
    render(() => (
      <Router>
        <Route
          path="/"
          component={() => (
            <AlertDeliveryHealthCard
              health={{ ...degradedHealth, failed: 0, deadLetter: 0, retrying: 1 }}
              unavailable={false}
              refreshing={false}
              onRefresh={vi.fn()}
              onRetryFailures={vi.fn()}
              onDismissFailures={vi.fn()}
            />
          )}
        />
      </Router>
    ));

    expect(screen.getByRole('alert')).toHaveTextContent(
      '1 delivery has failed repeatedly. Pulse is still trying.',
    );
    expect(screen.getByRole('alert')).not.toHaveTextContent('were not delivered');
    expect(screen.getByRole('alert')).toHaveTextContent('Check the errors marked Retrying');
    expect(screen.getByRole('alert')).not.toHaveTextContent(
      /retained|dismiss|send a test|authentication failure/i,
    );
    expect(screen.queryByRole('button', { name: 'Retry retained deliveries' })).toBeNull();
  });

  it('explains which sends continue after a dismissal', () => {
    const [retained, setRetained] = createSignal(1);
    render(() => (
      <AlertDeliveryHealthCard
        health={{ ...degradedHealth, failed: 0, deadLetter: retained(), retrying: 1 }}
        unavailable={false}
        refreshing={false}
        onRefresh={vi.fn()}
        onDismissFailures={() => setRetained(0)}
      />
    ));

    const alert = screen.getByRole('alert');
    expect(alert).toHaveTextContent('Retrying 1 other notification.');
    expect(alert).not.toHaveTextContent('clear this warning');
    fireEvent.click(screen.getByRole('button', { name: 'Dismiss retained failures' }));
    expect(alert).toHaveTextContent('Other retries will continue.');
    expect(alert).not.toHaveTextContent('clear the warning');
    fireEvent.click(screen.getByRole('button', { name: 'Confirm dismiss' }));
    expect(alert).toHaveTextContent('1 delivery has failed repeatedly. Pulse is still trying.');
    expect(alert).not.toHaveTextContent(/retained|dismiss|authentication failure/i);
  });

  it('shows stopped retries immediately and keeps the retention policy in details', () => {
    const onRefresh = vi.fn();
    const onRetryFailures = vi.fn();
    const onDismissFailures = vi.fn();
    render(() => (
      <Router>
        <Route
          path="/"
          component={() => (
            <AlertDeliveryHealthCard
              health={degradedHealth}
              unavailable={false}
              refreshing={false}
              onRefresh={onRefresh}
              onRetryFailures={onRetryFailures}
              onDismissFailures={onDismissFailures}
              detailsHref="/alerts/notifications"
            />
          )}
        />
      </Router>
    ));

    expect(screen.getByRole('alert')).toHaveTextContent('Notification delivery needs attention');
    const details = screen.getByTestId('delivery-health-details');
    expect(screen.getByText('3 deliveries failed. Retries stopped.')).toBeVisible();
    expect(
      within(screen.getByTestId('delivery-health-failure-breakdown')).getByText(
        'Authentication failure (2)',
      ),
    ).toBeVisible();
    expect(details).not.toHaveAttribute('open');
    expect(screen.getByTestId('delivery-health-queue-metrics')).not.toBeVisible();
    expect(screen.getByRole('alert')).not.toHaveTextContent(
      'These notifications were not delivered',
    );
    fireEvent.click(screen.getByText('Delivery details'));
    expect(details).toHaveAttribute('open');
    expect(details).toHaveTextContent('1 failed delivery retained for 7 days');
    expect(details).toHaveTextContent('2 failed deliveries retained for 30 days');
    expect(details).toHaveTextContent(
      'Check destination credentials, tokens, and account permissions',
    );
    expect(details).toHaveTextContent('Dismiss failures to clear the warning and keep the history');
    expect(screen.getByTestId('delivery-health-queue-metrics')).toBeVisible();
    expect(screen.getByRole('link', { name: 'Review delivery activity' })).toHaveAttribute(
      'href',
      '/alerts/notifications',
    );

    fireEvent.click(screen.getByRole('button', { name: 'Refresh delivery status' }));
    expect(onRefresh).toHaveBeenCalledTimes(1);

    const retryBtn = screen.getByRole('button', { name: 'Retry retained deliveries' });
    fireEvent.click(retryBtn);
    expect(onRetryFailures).not.toHaveBeenCalled();
    expect(screen.getByTestId('delivery-health-confirm')).toHaveTextContent(
      'Retry all 3 failed deliveries?',
    );
    fireEvent.click(screen.getByRole('button', { name: 'Cancel' }));
    expect(screen.queryByTestId('delivery-health-confirm')).toBeNull();
    expect(onRetryFailures).not.toHaveBeenCalled();

    fireEvent.click(retryBtn);
    fireEvent.click(screen.getByRole('button', { name: 'Confirm retry' }));
    expect(onRetryFailures).toHaveBeenCalledTimes(1);
    expect(screen.queryByTestId('delivery-health-confirm')).toBeNull();

    const dismissBtn = screen.getByRole('button', { name: 'Dismiss retained failures' });
    fireEvent.click(dismissBtn);
    expect(onDismissFailures).not.toHaveBeenCalled();
    expect(screen.getByTestId('delivery-health-confirm')).toHaveTextContent(
      'Dismiss all 3 failed deliveries?',
    );
    fireEvent.keyDown(screen.getByTestId('delivery-health-confirm'), { key: 'Escape' });
    expect(screen.queryByTestId('delivery-health-confirm')).toBeNull();
    expect(onDismissFailures).not.toHaveBeenCalled();

    fireEvent.click(dismissBtn);
    fireEvent.click(screen.getByRole('button', { name: 'Confirm dismiss' }));
    expect(onDismissFailures).toHaveBeenCalledTimes(1);
    expect(screen.queryByTestId('delivery-health-confirm')).toBeNull();
  });

  it('fails closed when queue health cannot be verified', () => {
    render(() => (
      <AlertDeliveryHealthCard health={null} unavailable refreshing onRefresh={vi.fn()} />
    ));

    expect(screen.getByRole('alert')).toHaveTextContent(
      'Notification delivery status is unavailable',
    );
    expect(screen.getByRole('alert')).toHaveTextContent('send a test before relying on delivery');
    expect(screen.getByRole('button', { name: 'Refresh delivery status' })).toBeDisabled();
    expect(screen.getByRole('button', { name: 'Refresh delivery status' })).toHaveAttribute(
      'aria-busy',
      'true',
    );
  });

  it.each([0, 3])('keeps storage settlement separate from %s known terminal failures', (failed) => {
    render(() => (
      <AlertDeliveryHealthCard
        health={{
          ...degradedHealth,
          status: 'unavailable',
          failed,
          deadLetter: 0,
          reasonCodes: ['notification_storage_unsettled'],
        }}
        unavailable
        refreshing={false}
        onRefresh={vi.fn()}
        onRetryFailures={vi.fn()}
        onDismissFailures={vi.fn()}
      />
    ));
    expect(screen.getByRole('heading')).toHaveTextContent('Pulse cannot save delivery records');
    expect(screen.getByRole('alert')).toHaveTextContent(
      'Check server disk space and write permissions, then refresh.',
    );
    expect(screen.getByRole('alert')).not.toHaveTextContent(
      'send a test before relying on delivery',
    );
    expect(screen.queryByTestId('delivery-health-details')).toBeNull();
    if (failed > 0) {
      expect(screen.getByRole('alert')).toHaveTextContent(
        '3 failed deliveries retained for 7 days',
      );
      expect(screen.getByRole('button', { name: 'Retry retained deliveries' })).toBeEnabled();
      expect(screen.getByRole('button', { name: 'Dismiss retained failures' })).toBeEnabled();
    } else {
      expect(screen.queryByRole('button', { name: 'Retry retained deliveries' })).toBeNull();
      expect(screen.queryByRole('button', { name: 'Dismiss retained failures' })).toBeNull();
    }
  });

  it('keeps the breakdown when a stopped retry adds information to the warning', () => {
    render(() => (
      <AlertDeliveryHealthCard
        health={{
          ...degradedHealth,
          status: 'unavailable',
          reasonCodes: ['notification_storage_unsettled'],
        }}
        unavailable
        refreshing={false}
        onRefresh={vi.fn()}
      />
    ));
    fireEvent.click(screen.getByText('Delivery details'));
    const details = screen.getByTestId('delivery-health-queue-metrics');
    expect(details).toHaveTextContent('Failed1');
    expect(details).toHaveTextContent('Retries stopped2');
    expect(details).not.toHaveTextContent('Queued');
  });

  it('allows unavailable summary health to be rechecked without a queue mutation', () => {
    const onRefresh = vi.fn();
    render(() => (
      <AlertDeliveryHealthCard
        health={null}
        unavailable
        refreshing={false}
        onRefresh={onRefresh}
        detailLevel="summary"
        showRefresh
      />
    ));
    expect(screen.getByRole('alert')).toHaveTextContent(
      'Notification delivery status is unavailable',
    );
    fireEvent.click(screen.getByRole('button', { name: 'Refresh delivery status' }));
    expect(onRefresh).toHaveBeenCalledOnce();
    expect(screen.getByRole('alert')).toBeTruthy();
  });

  it('replaces stale failure advice when status becomes unavailable, then restores fresh evidence', () => {
    const [unavailable, setUnavailable] = createSignal(false);
    render(() => (
      <AlertDeliveryHealthCard
        health={degradedHealth}
        unavailable={unavailable()}
        refreshing={false}
        onRefresh={vi.fn()}
        onRetryFailures={vi.fn()}
        onDismissFailures={vi.fn()}
      />
    ));

    expect(screen.getByRole('alert')).toHaveTextContent('Authentication failure (2)');
    setUnavailable(true);
    expect(screen.queryByTestId('delivery-health-details')).toBeNull();
    expect(screen.getByRole('alert')).not.toHaveTextContent('retained for');
    expect(screen.getByRole('alert')).toHaveTextContent(
      'Notification delivery status is unavailable',
    );
    expect(screen.getByRole('alert')).toHaveTextContent('send a test before relying on delivery');
    expect(screen.getByRole('alert')).not.toHaveTextContent('Authentication failure (2)');
    expect(
      screen.queryByRole('button', { name: 'Retry retained deliveries' }),
    ).not.toBeInTheDocument();
    expect(
      screen.queryByRole('button', { name: 'Dismiss retained failures' }),
    ).not.toBeInTheDocument();
    expect(screen.getByRole('button', { name: 'Refresh delivery status' })).toBeEnabled();
    setUnavailable(false);
    expect(screen.getByRole('alert')).toHaveTextContent('Notification delivery needs attention');
    expect(screen.getByRole('alert')).toHaveTextContent('Authentication failure (2)');
    expect(screen.getByRole('button', { name: 'Retry retained deliveries' })).toBeEnabled();
    expect(screen.getByRole('button', { name: 'Dismiss retained failures' })).toBeEnabled();
    expect(screen.getByRole('alert')).not.toHaveTextContent(
      'Notification delivery status is unavailable',
    );
  });

  it('cancels from the trigger and prevents a new confirmation during a refresh', () => {
    const [refreshing, setRefreshing] = createSignal(false);
    const retry = vi.fn();
    const dismiss = vi.fn();
    render(() => (
      <AlertDeliveryHealthCard
        health={degradedHealth}
        unavailable={false}
        refreshing={refreshing()}
        onRefresh={vi.fn()}
        onRetryFailures={retry}
        onDismissFailures={dismiss}
      />
    ));
    const start = screen.getByRole('button', { name: 'Retry retained deliveries' });
    const clear = screen.getByRole('button', { name: 'Dismiss retained failures' });
    start.focus();
    start.click();
    expect(start).toHaveAttribute('aria-expanded', 'true');
    fireEvent.keyDown(start, { key: 'Escape' });
    expect(start).toHaveAttribute('aria-expanded', 'false');
    clear.click();
    expect(clear).toHaveAttribute('aria-expanded', 'true');
    setRefreshing(true);
    expect(start).toBeDisabled();
    expect(clear).toBeDisabled();
    expect(screen.queryByTestId('delivery-health-confirm')).toBeNull();
    start.click();
    clear.click();
    setRefreshing(false);
    expect(start).toBeEnabled();
    expect(clear).toBeEnabled();
    expect(screen.queryByTestId('delivery-health-confirm')).toBeNull();
    expect(retry).not.toHaveBeenCalled();
    expect(dismiss).not.toHaveBeenCalled();
  });

  it.each(['retry', 'dismiss'] as const)(
    'disables conflicting controls throughout %s and restores them afterwards',
    (action) => {
      const [busy, setBusy] = createSignal(true);
      render(() => (
        <AlertDeliveryHealthCard
          health={degradedHealth}
          unavailable={false}
          refreshing={false}
          retryingFailures={action === 'retry' && busy()}
          dismissingFailures={action === 'dismiss' && busy()}
          onRefresh={vi.fn()}
          onRetryFailures={vi.fn()}
          onDismissFailures={vi.fn()}
        />
      ));

      const labels = [
        'Refresh delivery status',
        'Retry retained deliveries',
        'Dismiss retained failures',
      ];
      for (const name of labels) expect(screen.getByRole('button', { name })).toBeDisabled();
      expect(screen.getByRole('alert')).toHaveTextContent('Notification delivery needs attention');
      setBusy(false);
      for (const name of labels) expect(screen.getByRole('button', { name })).toBeEnabled();
      expect(screen.getByRole('alert')).toHaveTextContent('Notification delivery needs attention');
    },
  );

  it('keeps the overview concise and links to the log while attempts are loading', async () => {
    render(() => (
      <MemoryRouter>
        <Route
          path="/"
          component={() => (
            <AlertDeliveryHealthCard
              health={degradedHealth}
              unavailable={false}
              refreshing={false}
              onRefresh={vi.fn()}
              onRetryFailures={vi.fn()}
              onDismissFailures={vi.fn()}
              detailsHref={DELIVERY_ACTIVITY_URL}
              detailLevel="summary"
              showRefresh={false}
            />
          )}
        />
        <Route
          path="/alerts/notifications"
          component={() => (
            <AlertDeliveryLogCard
              log={null}
              unavailable={false}
              refreshing
              onRefresh={vi.fn()}
              webhooks={[]}
            />
          )}
        />
      </MemoryRouter>
    ));

    const alert = screen.getByRole('alert');
    expect(alert).toHaveTextContent('3 deliveries failed. Retries stopped.');
    expect(alert).not.toHaveTextContent('Review delivery activity for timestamps');
    expect(screen.getAllByText('Authentication failure (2)')).toHaveLength(1);
    expect(screen.getByTestId('delivery-health-queue-metrics')).not.toBeVisible();
    expect(alert).not.toHaveTextContent('Otherwise Pulse removes expired records hourly');
    expect(screen.getByTestId('delivery-health-failure-summary')).toHaveTextContent(
      'Authentication failure',
    );
    expect(screen.getByTestId('delivery-health-failure-summary')).toHaveTextContent(
      'Connectivity failure',
    );
    expect(screen.queryByRole('button', { name: 'Refresh delivery status' })).toBeNull();
    const review = screen.getByRole<HTMLAnchorElement>('link', {
      name: 'Review delivery activity',
    });
    expect(review).toHaveAttribute('href', '/alerts/notifications#notification-delivery-activity');
    const { hash } = review;
    fireEvent.click(review);
    const log = await screen.findByRole('region', { name: 'Recent delivery activity' });
    expect(document.querySelector(hash)).toBe(log);
    expect(log).toHaveAttribute('tabindex', '-1');
    expect(within(log).getByText('Loading delivery attempts...')).toBeVisible();
  });

  it('surfaces every active failure cause with remediation and live queue counts in full mode', () => {
    render(() => (
      <AlertDeliveryHealthCard
        health={{
          ...degradedHealth,
          pending: 3,
          sending: 1,
          sent: 14,
          failureClasses7d: {
            ...degradedHealth.failureClasses7d,
            authentication: 2,
            connectivity: 1,
            tls: 1,
          },
        }}
        unavailable={false}
        refreshing={false}
        onRefresh={vi.fn()}
        onRetryFailures={vi.fn()}
        onDismissFailures={vi.fn()}
      />
    ));

    fireEvent.click(screen.getByText('Delivery details'));
    const queue = screen.getByTestId('delivery-health-queue-metrics');
    expect(queue).toHaveTextContent('Failed1');
    expect(queue).toHaveTextContent('Retries stopped2');
    expect(queue).toHaveTextContent('Queued3');
    expect(queue).toHaveTextContent('Sending1');
    expect(queue).toHaveTextContent('Sent14');

    const filters = screen.getByTestId('delivery-health-failure-breakdown');
    expect(filters).toHaveAccessibleName('Failure causes (last 7 days)');
    expect(filters).toHaveTextContent('Last 7 days');
    expect(filters).toHaveTextContent('Authentication failure (2)');
    const breakdown = screen.getByTestId('delivery-health-details');
    expect(breakdown).toHaveTextContent('Authentication failure');
    expect(breakdown).toHaveTextContent(
      'Check destination credentials, tokens, and account permissions.',
    );
    expect(breakdown).toHaveTextContent('Connectivity failure');
    expect(breakdown).toHaveTextContent(
      'DNS, a firewall, a refused connection, or a timeout between Pulse and the destination. Test reachability from the Pulse server or container, not from your browser.',
    );
    expect(breakdown).toHaveTextContent('TLS failure');
    expect(breakdown).toHaveTextContent(
      'Check certificate trust, expiry, and hostname, and that an https:// URL is not pointing at a plain HTTP server.',
    );
    // Causes Pulse stops retrying carry a tag, and the reason is said once.
    const rows = within(breakdown).getAllByRole('listitem');
    const taggedLabels = rows
      .filter((row) => within(row).queryByTestId('delivery-health-not-retried'))
      .map((row) => row.textContent ?? '');
    expect(taggedLabels.some((text) => text.startsWith('Authentication failure'))).toBe(true);
    expect(taggedLabels.some((text) => text.startsWith('TLS failure'))).toBe(true);
    expect(taggedLabels.some((text) => text.startsWith('Connectivity failure'))).toBe(false);
    expect(within(breakdown).getAllByTestId('delivery-health-not-retried-note')).toHaveLength(1);
    expect(breakdown.textContent?.match(/Fix causes marked Not retried/g)).toHaveLength(1);
  });

  it('hides stale failure breakdown and live queue counts when status becomes unavailable', () => {
    const [unavailable, setUnavailable] = createSignal(false);
    render(() => (
      <AlertDeliveryHealthCard
        health={degradedHealth}
        unavailable={unavailable()}
        refreshing={false}
        onRefresh={vi.fn()}
      />
    ));

    expect(screen.getByTestId('delivery-health-failure-breakdown')).toBeInTheDocument();
    expect(screen.getByTestId('delivery-health-queue-metrics')).toHaveTextContent('Queued2');
    setUnavailable(true);
    expect(screen.queryByTestId('delivery-health-failure-breakdown')).toBeNull();
    expect(screen.queryByTestId('delivery-health-queue-metrics')).toBeNull();
  });

  it('lets operators toggle a failure cause filter for Recent delivery activity', () => {
    const [selectedCause, setSelectedCause] = createSignal<string | null>(null);
    render(() => (
      <AlertDeliveryHealthCard
        health={degradedHealth}
        unavailable={false}
        refreshing={false}
        onRefresh={vi.fn()}
        selectedFailureClass={selectedCause()}
        onSelectFailureClass={setSelectedCause}
      />
    ));

    const authButton = screen.getByTestId('delivery-health-cause-filter-authentication');
    const connButton = screen.getByTestId('delivery-health-cause-filter-connectivity');
    expect(authButton.className).toContain('min-h-11');
    expect(connButton.className).toContain('min-h-11');
    expect(authButton).toHaveAttribute('aria-pressed', 'false');
    expect(connButton).toHaveAttribute('aria-pressed', 'false');

    fireEvent.click(authButton);
    expect(selectedCause()).toBe('authentication');
    expect(authButton).toHaveAttribute('aria-pressed', 'true');
    expect(connButton).toHaveAttribute('aria-pressed', 'false');

    fireEvent.click(connButton);
    expect(selectedCause()).toBe('connectivity');
    expect(authButton).toHaveAttribute('aria-pressed', 'false');
    expect(connButton).toHaveAttribute('aria-pressed', 'true');

    fireEvent.click(connButton);
    expect(selectedCause()).toBeNull();
    expect(connButton).toHaveAttribute('aria-pressed', 'false');
  });

  it('warns in the retry confirmation when non-retryable or rate-limited causes are present', () => {
    render(() => (
      <AlertDeliveryHealthCard
        health={{
          ...degradedHealth,
          failureClasses7d: {
            ...degradedHealth.failureClasses7d,
            authentication: 2,
            rate_limited: 4,
            connectivity: 0,
          },
        }}
        unavailable={false}
        refreshing={false}
        onRefresh={vi.fn()}
        onRetryFailures={vi.fn()}
      />
    ));

    fireEvent.click(screen.getByRole('button', { name: 'Retry retained deliveries' }));
    const confirm = screen.getByTestId('delivery-health-confirm');
    expect(confirm).toHaveTextContent(
      'If you changed settings in Pulse, dismiss the old failures. Otherwise fix the cause at the destination first.',
    );
    expect(confirm).toHaveTextContent('Wait for any rate limits to clear.');
  });

  it('keeps the retry confirmation concise when only ordinary retryable causes are present', () => {
    render(() => (
      <AlertDeliveryHealthCard
        health={{
          ...degradedHealth,
          failureClasses7d: {
            authentication: 0,
            rate_limited: 0,
            connectivity: 3,
            tls: 0,
            configuration: 0,
            rejected: 0,
            server_error: 0,
            unknown: 0,
          },
        }}
        unavailable={false}
        refreshing={false}
        onRefresh={vi.fn()}
        onRetryFailures={vi.fn()}
      />
    ));

    fireEvent.click(screen.getByRole('button', { name: 'Retry retained deliveries' }));
    const confirm = screen.getByTestId('delivery-health-confirm');
    expect(confirm).toHaveTextContent('Retry all 3 failed deliveries?');
    expect(confirm).toHaveTextContent('Pulse uses the original settings.');
    expect(confirm).toHaveTextContent('may receive a duplicate');
    expect(confirm).not.toHaveTextContent('dismiss the old failures');
    expect(confirm).not.toHaveTextContent('provider rate limits');
  });
});

describe('recovery feedback beside delivery health', () => {
  afterEach(() => cleanup());
  it('preserves editing focus and live-region identity when failure feedback changes', () => {
    const [message, setMessage] = createSignal<string | null>(null);
    render(() => (
      <>
        <input aria-label="Destination name" />
        <AlertQueueActionFeedback message={message()} onClear={() => setMessage(null)} />
      </>
    ));
    const input = screen.getByRole('textbox', { name: 'Destination name' });
    const status = screen.getByRole('status');
    expect(status).toHaveAttribute('aria-live', 'polite');
    expect(status).toHaveAttribute('aria-atomic', 'true');
    input.focus();
    fireEvent.input(input, { target: { value: 'Unfinished edit' } });
    for (const failure of [
      'Unable to retry retained notification deliveries.',
      'Unable to dismiss retained notification failures.',
    ]) {
      setMessage(failure);
      expect(screen.getByRole('status')).toBe(status);
      expect(status).toHaveTextContent(failure);
      expect(input).toHaveFocus();
      expect(input).toHaveValue('Unfinished edit');
    }
  });
  it('keeps a mounted live region and returns focus to it when deliberately cleared', () => {
    const [message, setMessage] = createSignal<string | null>(null);
    render(() => <AlertQueueActionFeedback message={message()} onClear={() => setMessage(null)} />);
    const region = screen.getByRole('region', { name: 'Notification recovery feedback' });
    expect(region).toHaveClass('sr-only');
    expect(screen.getByRole('status')).toBeEmptyDOMElement();
    setMessage('Unable to retry retained notification deliveries.');
    expect(region).not.toHaveClass('sr-only');
    expect(screen.getByRole('status')).toHaveTextContent('Unable to retry');
    const clear = screen.getByRole('button', { name: 'Clear recovery message' });
    clear.focus();
    fireEvent.click(clear);
    expect(screen.getByRole('status')).toBeEmptyDOMElement();
    expect(region).toHaveClass('sr-only');
    expect(region).toHaveFocus();
  });
});
