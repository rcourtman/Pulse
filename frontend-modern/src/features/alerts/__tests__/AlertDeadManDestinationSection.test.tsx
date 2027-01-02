import { cleanup, fireEvent, render, screen, waitFor } from '@solidjs/testing-library';
import { createSignal } from 'solid-js';
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest';

import { AlertsAPI } from '@/api/alerts';

import {
  AlertDeadManDestinationSection,
  DEAD_MAN_STATUS_POLL_MS,
  formatInterruptionDuration,
} from '../AlertDeadManDestinationSection';

vi.mock('@/api/alerts', () => ({
  AlertsAPI: {
    getDeadManStatus: vi.fn(),
  },
}));

vi.mock('@/utils/logger', () => ({
  logger: { error: vi.fn() },
}));

describe('AlertDeadManDestinationSection', () => {
  beforeEach(() => {
    vi.mocked(AlertsAPI.getDeadManStatus).mockReset();
    vi.mocked(AlertsAPI.getDeadManStatus).mockResolvedValue({
      configured: true,
      state: 'healthy',
      heartbeatIntervalSeconds: 60,
      recommendedGraceSeconds: 180,
      lastMonitoringProgress: '2026-08-27T11:59:55Z',
      lastSuccessAt: '2026-08-27T12:00:00Z',
      consecutiveFailures: 0,
      lastInterruption: {
        from: '2026-08-27T11:55:00Z',
        to: '2026-08-27T12:00:00Z',
        durationSeconds: 300,
        cleanShutdown: false,
      },
    });
  });

  afterEach(() => {
    cleanup();
    vi.useRealTimers();
  });

  it('never places the stored credential in the DOM and makes removal explicit', async () => {
    vi.useFakeTimers({ toFake: ['Date'], now: Date.parse('2026-08-27T12:00:30Z') });
    const [pingUrl, setPingUrl] = createSignal('***REDACTED***');
    const setHasUnsavedChanges = vi.fn();
    const { container } = render(() => (
      <AlertDeadManDestinationSection
        pingUrl={pingUrl}
        setPingUrl={setPingUrl}
        setHasUnsavedChanges={setHasUnsavedChanges}
      />
    ));

    expect(container.textContent).not.toContain('credential-token');
    expect(container.querySelector('#external-watchdog')).toHaveClass('scroll-mt-24');
    const input = screen.getByLabelText('Healthchecks-compatible success ping URL');
    expect(input).toHaveAttribute('type', 'password');
    // Chrome fills the saved Pulse login into a masked field that says "off".
    expect(input).toHaveAttribute('autocomplete', 'new-password');
    expect(input).toHaveValue('');
    expect(input).toHaveAttribute('placeholder', 'Replace URL');

    await waitFor(() => expect(screen.getByText('Heartbeat healthy')).toBeInTheDocument());
    expect(screen.getByText('5 min (unexpected stop)')).toBeInTheDocument();
    expect(screen.getByText('0')).toBeInTheDocument();
    expect(screen.queryByText('Last ping attempt')).not.toBeInTheDocument();

    const removeButton = screen.getByRole('button', { name: 'Remove' });
    expect(removeButton).toHaveClass('min-h-11', 'sm:min-h-0');
    fireEvent.click(removeButton);
    expect(pingUrl()).toBe('');
    expect(setHasUnsavedChanges).toHaveBeenCalledWith(true);
  });

  it('supports replacing and revealing only a newly entered URL', async () => {
    const [pingUrl, setPingUrl] = createSignal('***REDACTED***');
    const { container } = render(() => (
      <AlertDeadManDestinationSection
        pingUrl={pingUrl}
        setPingUrl={setPingUrl}
        setHasUnsavedChanges={vi.fn()}
      />
    ));
    const input = screen.getByLabelText('Healthchecks-compatible success ping URL');
    fireEvent.input(input, {
      target: { value: 'https://watchdog.example.test/ping/new-token' },
    });

    expect(input).toHaveValue('https://watchdog.example.test/ping/new-token');
    expect(container.textContent).not.toContain('***REDACTED***');
    // The section's actions are the shared outline Buttons, which give a
    // phone a 44px touch target.
    expect(screen.getByRole('button', { name: 'Show' })).toHaveClass('min-h-11', 'sm:min-h-9');
    expect(screen.getByRole('button', { name: /^Refresh/ })).toHaveClass('min-h-11', 'sm:min-h-0');
    fireEvent.click(screen.getByRole('button', { name: 'Show' }));
    expect(input).toHaveAttribute('type', 'text');
    fireEvent.click(screen.getByRole('button', { name: 'Hide' }));
    expect(input).toHaveAttribute('type', 'password');
  });

  it('shows the recorded stop and restart in UTC even when the gap crosses midnight', async () => {
    const readStatus = vi.mocked(AlertsAPI.getDeadManStatus);
    const base = await readStatus();
    const from = '2026-08-27T01:58:03+02:00';
    const to = '2026-08-27T02:03:06+02:00';
    readStatus.mockResolvedValue({
      ...base,
      lastInterruption: { from, to, durationSeconds: 303, cleanShutdown: true },
    });

    render(() => (
      <AlertDeadManDestinationSection
        pingUrl={() => ''}
        setPingUrl={() => {}}
        setHasUnsavedChanges={() => {}}
      />
    ));

    expect(await screen.findByText('5 min (clean restart)')).toBeInTheDocument();
    const start = screen.getByText('2026-08-26 23:58:03 UTC');
    const end = screen.getByText('2026-08-27 00:03:06 UTC');
    expect(start).toHaveAttribute('datetime', from);
    expect(end).toHaveAttribute('datetime', to);
    expect(start.parentElement).toHaveTextContent('Stopped:');
    expect(end.parentElement).toHaveTextContent('Restarted:');
  });

  it('surfaces encrypted configuration failures as an actionable state', async () => {
    vi.mocked(AlertsAPI.getDeadManStatus).mockResolvedValue({
      configured: true,
      state: 'configuration_unavailable',
      heartbeatIntervalSeconds: 60,
      recommendedGraceSeconds: 180,
      consecutiveFailures: 0,
      lastError: 'Saved external watchdog configuration could not be read',
    });
    const [pingUrl, setPingUrl] = createSignal('***REDACTED***');
    render(() => (
      <AlertDeadManDestinationSection
        pingUrl={pingUrl}
        setPingUrl={setPingUrl}
        setHasUnsavedChanges={vi.fn()}
      />
    ));

    await waitFor(() => expect(screen.getByText('Configuration unavailable')).toBeInTheDocument());
    expect(
      screen.getByText('Saved external watchdog configuration could not be read'),
    ).toBeInTheDocument();
  });

  it.each([
    ['an unrelated JSON envelope', undefined],
    ['an unknown state', { state: 'not_a_watchdog_state' }],
    ['a prototype property as a state', { state: 'constructor' }],
    ['a malformed interruption', { lastInterruption: { durationSeconds: '300' } }],
    ['an invalid grace period', { recommendedGraceSeconds: 0 }],
    ['an invalid heartbeat time', { lastSuccessAt: 'unavailable' }],
  ])('rejects %s without inventing watchdog evidence on first read', async (_label, patch) => {
    const readStatus = vi.mocked(AlertsAPI.getDeadManStatus);
    const base = await readStatus();
    const response: unknown = patch ? { ...base, ...patch } : { status: 'ok' };
    readStatus.mockResolvedValueOnce(response as typeof base);

    render(() => (
      <AlertDeadManDestinationSection
        pingUrl={() => ''}
        setPingUrl={() => {}}
        setHasUnsavedChanges={() => {}}
      />
    ));

    await waitFor(() => expect(screen.getByRole('status')).toHaveTextContent('Status unavailable'));
    expect(screen.getByText('No watchdog status received yet.')).toBeInTheDocument();
    expect(screen.queryByText('Last success')).not.toBeInTheDocument();
    expect(screen.queryByText('Heartbeat healthy')).not.toBeInTheDocument();
    expect(screen.queryByText('Not configured')).not.toBeInTheDocument();
  });

  it('keeps stall guidance when a healthy response lacks heartbeat evidence', async () => {
    vi.useFakeTimers({ toFake: ['Date'], now: Date.parse('2026-08-27T12:00:30Z') });
    const readStatus = vi.mocked(AlertsAPI.getDeadManStatus);
    const base = await readStatus();
    const stalledAttempt = '2026-08-27T14:00:20+02:00';
    const recoveredAttempt = '2026-08-27T12:00:28Z';
    readStatus
      .mockResolvedValueOnce({
        ...base,
        state: 'monitor_stalled',
        lastError: 'Monitor stopped',
        lastAttemptAt: stalledAttempt,
      })
      .mockResolvedValueOnce({ ...base, lastSuccessAt: undefined, lastInterruption: undefined })
      .mockResolvedValueOnce({
        ...base,
        lastAttemptAt: recoveredAttempt,
        lastSuccessAt: '2026-08-27T12:00:29Z',
        lastInterruption: {
          from: '2026-08-27T11:57:00Z',
          to: '2026-08-27T12:00:15Z',
          durationSeconds: 195,
          cleanShutdown: true,
        },
      });
    render(() => (
      <AlertDeadManDestinationSection
        pingUrl={() => ''}
        setPingUrl={() => {}}
        setHasUnsavedChanges={() => {}}
      />
    ));

    const guidance = /Delivery is unconfirmed/;
    await waitFor(() => expect(screen.getByRole('status')).toHaveTextContent('Monitoring stalled'));
    expect(screen.getByText(guidance)).toHaveTextContent(
      'Check the watchdog for the failure signal and any alerts.',
    );
    expect(screen.getByText(guidance)).toHaveTextContent(
      'Last success only confirms a healthy ping.',
    );
    const attempt = () => screen.getByText('Last ping attempt').nextElementSibling;
    expect(attempt()).toHaveTextContent('2026-08-27 12:00:20 UTC');
    expect(attempt()).toHaveAttribute('datetime', stalledAttempt);
    fireEvent.click(screen.getByRole('button', { name: 'Refresh' }));
    await waitFor(() => expect(screen.getByRole('status')).toHaveTextContent('Status unavailable'));
    expect(screen.getByText('Last known status: Monitoring stalled.')).toBeInTheDocument();
    expect(screen.getByText(guidance)).toBeInTheDocument();
    expect(screen.getByText('Monitor stopped')).toBeInTheDocument();
    expect(screen.getByText('5 min (unexpected stop)')).toBeInTheDocument();
    expect(screen.getByText('2026-08-27 11:55:00 UTC').parentElement).toHaveTextContent(
      'Last known progress:',
    );
    expect(screen.getByText('2026-08-27 12:00:00 UTC').parentElement).toHaveTextContent(
      'Restarted:',
    );
    expect(screen.getByText('Last success').nextElementSibling).toHaveTextContent('30s ago');
    expect(attempt()).toHaveAttribute('datetime', stalledAttempt);

    fireEvent.click(screen.getByRole('button', { name: 'Refresh' }));
    await waitFor(() => expect(screen.getByRole('status')).toHaveTextContent('Heartbeat healthy'));
    expect(screen.queryByText('Last known status: Monitoring stalled.')).not.toBeInTheDocument();
    expect(screen.queryByText(guidance)).not.toBeInTheDocument();
    expect(screen.queryByText('Monitor stopped')).not.toBeInTheDocument();
    expect(screen.queryByText('5 min (unexpected stop)')).not.toBeInTheDocument();
    expect(screen.queryByText('2026-08-27 11:55:00 UTC')).not.toBeInTheDocument();
    expect(screen.getByText('3 min (clean restart)')).toBeInTheDocument();
    expect(screen.getByText('2026-08-27 12:00:15 UTC')).toBeInTheDocument();
    expect(attempt()).toHaveTextContent('2026-08-27 12:00:28 UTC');
    expect(attempt()).toHaveAttribute('datetime', recoveredAttempt);
  });

  it('distinguishes an unanswered first read from a confirmed unconfigured watchdog', async () => {
    vi.useFakeTimers({
      toFake: ['Date', 'setInterval', 'clearInterval'],
      now: Date.parse('2026-08-27T12:00:30Z'),
    });
    const readStatus = vi.mocked(AlertsAPI.getDeadManStatus);
    const base = await readStatus();
    readStatus.mockImplementation(() => new Promise(() => undefined));
    const [pingUrl, setPingUrl] = createSignal('');

    try {
      render(() => (
        <AlertDeadManDestinationSection
          pingUrl={pingUrl}
          setPingUrl={setPingUrl}
          setHasUnsavedChanges={vi.fn()}
        />
      ));
      expect(screen.getByText('Checking status…')).toBeInTheDocument();
      expect(screen.queryByText('Not configured')).not.toBeInTheDocument();
      await vi.advanceTimersByTimeAsync(DEAD_MAN_STATUS_POLL_MS);
      expect(screen.getByText('Checking status…')).toBeInTheDocument();
      await vi.advanceTimersByTimeAsync(DEAD_MAN_STATUS_POLL_MS);
      expect(screen.getByText('Status read overdue')).toBeInTheDocument();
      expect(screen.getByText('No watchdog status received yet.')).toBeInTheDocument();
      expect(screen.queryByText('Last success')).not.toBeInTheDocument();

      readStatus.mockResolvedValueOnce({
        configured: false,
        state: 'disabled',
        heartbeatIntervalSeconds: base.heartbeatIntervalSeconds,
        recommendedGraceSeconds: base.recommendedGraceSeconds,
        consecutiveFailures: 0,
      });
      fireEvent.click(screen.getByRole('button', { name: 'Refresh' }));
      await waitFor(() => expect(screen.getByText('Not configured')).toBeInTheDocument());
      expect(screen.queryByText('Status read overdue')).not.toBeInTheDocument();
      expect(screen.queryByText('No watchdog status received yet.')).not.toBeInTheDocument();
      expect(screen.queryByText('Last success')).not.toBeInTheDocument();
      expect(
        screen.getByLabelText('Healthchecks-compatible success ping URL'),
      ).toHaveAccessibleDescription(/another machine.*every minute.*three-minute grace period/);

      readStatus.mockResolvedValueOnce({
        ...base,
        state: 'disabled',
        configured: false,
        lastSuccessAt: undefined,
        lastMonitoringProgress: undefined,
      });
      fireEvent.click(screen.getByRole('button', { name: 'Refresh' }));
      expect(await screen.findByText('5 min (unexpected stop)')).toBeInTheDocument();
      expect(screen.getByText('Not configured')).toBeInTheDocument();
    } finally {
      cleanup();
      vi.useRealTimers();
    }
  });

  it('qualifies retained readings only after a quiet read window and distinguishes a confirmed stall', async () => {
    vi.useFakeTimers({
      toFake: ['Date', 'setInterval', 'clearInterval'],
      now: Date.parse('2026-08-27T12:00:30Z'),
    });
    const readStatus = vi.mocked(AlertsAPI.getDeadManStatus);
    const base = await readStatus();
    readStatus
      .mockResolvedValueOnce(base)
      .mockResolvedValueOnce(base)
      .mockImplementation(() => new Promise(() => undefined));
    const [pingUrl, setPingUrl] = createSignal('***REDACTED***');

    try {
      render(() => (
        <AlertDeadManDestinationSection
          pingUrl={pingUrl}
          setPingUrl={setPingUrl}
          setHasUnsavedChanges={vi.fn()}
        />
      ));
      await waitFor(() => expect(screen.getByText('Heartbeat healthy')).toBeInTheDocument());
      await vi.advanceTimersByTimeAsync(2 * DEAD_MAN_STATUS_POLL_MS);
      // A successful read at the first poll kept the status current even
      // though the heartbeat timestamp in its body had not changed.
      expect(screen.getByText('Heartbeat healthy')).toBeInTheDocument();
      expect(screen.queryByText('Status read overdue')).not.toBeInTheDocument();

      await vi.advanceTimersByTimeAsync(DEAD_MAN_STATUS_POLL_MS);
      expect(screen.getByText('Status read overdue')).toBeInTheDocument();
      expect(screen.getByRole('status')).toHaveTextContent('Status read overdue');
      expect(screen.getByText('Last known status: Heartbeat healthy.')).toBeInTheDocument();
      expect(screen.queryByText('Monitoring stalled')).not.toBeInTheDocument();
      expect(screen.getByText('Last success').nextElementSibling).toHaveTextContent('2 mins ago');
      expect(screen.getByText('Monitor progress')).toBeInTheDocument();
      expect(screen.getByText('5 min (unexpected stop)')).toBeInTheDocument();

      readStatus.mockResolvedValueOnce({ ...base, state: 'monitor_stalled' });
      await vi.advanceTimersByTimeAsync(DEAD_MAN_STATUS_POLL_MS);
      expect(screen.getByRole('status')).toHaveTextContent('Monitoring stalled');
      expect(screen.queryByText('Status read overdue')).not.toBeInTheDocument();
      expect(screen.queryByText(/Last known status:/)).not.toBeInTheDocument();
      expect(screen.getByRole('button', { name: 'Refresh' })).not.toBeDisabled();
    } finally {
      cleanup();
      vi.useRealTimers();
    }
  });

  it('distinguishes an old success ping from an old status read', async () => {
    const start = Date.parse('2026-08-27T12:00:30Z');
    vi.useFakeTimers({ toFake: ['Date', 'setInterval', 'clearInterval'], now: start });
    const [pingUrl, setPingUrl] = createSignal('***REDACTED***');

    try {
      render(() => (
        <AlertDeadManDestinationSection
          pingUrl={pingUrl}
          setPingUrl={setPingUrl}
          setHasUnsavedChanges={vi.fn()}
        />
      ));
      const badge = () => screen.getByRole('status');
      const lastSuccess = () => screen.getByText('Last success').nextElementSibling;
      await waitFor(() => expect(lastSuccess()).toHaveTextContent('30s ago'));
      expect(AlertsAPI.getDeadManStatus).toHaveBeenCalledTimes(1);

      // The watchdog stops being reached: every background re-read returns the
      // same last success, and its age keeps moving on the clock.
      for (let poll = 2; poll <= 5; poll += 1) {
        vi.advanceTimersByTime(DEAD_MAN_STATUS_POLL_MS);
        await waitFor(() => expect(AlertsAPI.getDeadManStatus).toHaveBeenCalledTimes(poll));
      }
      expect(lastSuccess()).toHaveTextContent('2 mins ago');
      expect(badge()).toHaveTextContent('Heartbeat healthy');

      // The status request succeeds again, but the same heartbeat is now
      // older than the recommended grace. This is not a failed read or a
      // server-confirmed monitoring stall.
      await vi.advanceTimersByTimeAsync(DEAD_MAN_STATUS_POLL_MS);
      expect(AlertsAPI.getDeadManStatus).toHaveBeenCalledTimes(6);
      expect(lastSuccess()).toHaveTextContent('3 mins ago');
      expect(badge()).toHaveTextContent('No recent heartbeat');
      expect(screen.queryByText(/Last known status:/)).not.toBeInTheDocument();
      expect(screen.getByText('5 min (unexpected stop)')).toBeInTheDocument();
      expect(screen.getByRole('button', { name: 'Refresh' })).not.toBeDisabled();

      // Losing status visibility must not make that same heartbeat sound
      // healthy again. Keep both the read failure and the aged evidence.
      vi.mocked(AlertsAPI.getDeadManStatus).mockRejectedValueOnce(new Error('timeout'));
      fireEvent.click(screen.getByRole('button', { name: 'Refresh' }));
      await waitFor(() => expect(badge()).toHaveTextContent('Status unavailable'));
      expect(
        screen.getByText(/Last known status: Heartbeat healthy when reported/),
      ).toHaveTextContent('No recent heartbeat.');
      expect(lastSuccess()).toHaveTextContent('3 mins ago');

      // A later heartbeat lands: the next background re-read picks it up.
      vi.mocked(AlertsAPI.getDeadManStatus).mockResolvedValue({
        ...(await AlertsAPI.getDeadManStatus()),
        lastSuccessAt: '2026-08-27T12:03:00Z',
      });
      await vi.advanceTimersByTimeAsync(DEAD_MAN_STATUS_POLL_MS);
      await waitFor(() => expect(lastSuccess()).toHaveTextContent('30s ago'));
      expect(badge()).toHaveTextContent('Heartbeat healthy');
    } finally {
      vi.useRealTimers();
    }
  });

  it('keeps Refresh working and ignores a stale answer when a background read hangs', async () => {
    const start = Date.parse('2026-08-27T12:00:30Z');
    vi.useFakeTimers({ toFake: ['Date', 'setInterval', 'clearInterval'], now: start });
    const base = await AlertsAPI.getDeadManStatus();
    vi.mocked(AlertsAPI.getDeadManStatus).mockClear();
    let releaseHungRead: (value: typeof base) => void = () => undefined;
    vi.mocked(AlertsAPI.getDeadManStatus)
      .mockResolvedValueOnce(base)
      .mockImplementationOnce(
        () =>
          new Promise((resolve) => {
            releaseHungRead = resolve;
          }),
      )
      .mockResolvedValue({ ...base, lastSuccessAt: '2026-08-27T12:00:55Z' });
    const [pingUrl, setPingUrl] = createSignal('***REDACTED***');

    try {
      render(() => (
        <AlertDeadManDestinationSection
          pingUrl={pingUrl}
          setPingUrl={setPingUrl}
          setHasUnsavedChanges={vi.fn()}
        />
      ));
      const lastSuccess = () => screen.getByText('Last success').nextElementSibling;
      await waitFor(() => expect(lastSuccess()).toHaveTextContent('30s ago'));

      // The first background read never settles.
      vi.advanceTimersByTime(DEAD_MAN_STATUS_POLL_MS);
      await waitFor(() => expect(AlertsAPI.getDeadManStatus).toHaveBeenCalledTimes(2));

      // Refresh still reads and applies the newer status.
      fireEvent.click(screen.getByRole('button', { name: 'Refresh' }));
      await waitFor(() => expect(AlertsAPI.getDeadManStatus).toHaveBeenCalledTimes(3));
      await waitFor(() => expect(lastSuccess()).toHaveTextContent('5s ago'));
      expect(screen.getByRole('button', { name: 'Refresh' })).not.toBeDisabled();

      // The hung read finally answers with the older status; it must not win.
      releaseHungRead(base);
      await Promise.resolve();
      await Promise.resolve();
      expect(lastSuccess()).toHaveTextContent('5s ago');

      // Background reads keep going after the hang.
      vi.advanceTimersByTime(DEAD_MAN_STATUS_POLL_MS);
      await waitFor(() => expect(AlertsAPI.getDeadManStatus).toHaveBeenCalledTimes(4));
    } finally {
      vi.useRealTimers();
    }
  });

  it('applies reads slower than the poll in order and never lets an older answer win', async () => {
    const start = Date.parse('2026-08-27T12:10:00Z');
    vi.useFakeTimers({ toFake: ['Date', 'setInterval', 'clearInterval'], now: start });
    const base = await AlertsAPI.getDeadManStatus();
    vi.mocked(AlertsAPI.getDeadManStatus).mockReset();
    const pending: Array<(value: typeof base) => void> = [];
    vi.mocked(AlertsAPI.getDeadManStatus).mockImplementation(
      () =>
        new Promise((resolve) => {
          pending.push(resolve);
        }),
    );
    const at = (time: string) => ({ ...base, lastSuccessAt: time });
    const [pingUrl, setPingUrl] = createSignal('***REDACTED***');

    try {
      render(() => (
        <AlertDeadManDestinationSection
          pingUrl={pingUrl}
          setPingUrl={setPingUrl}
          setHasUnsavedChanges={vi.fn()}
        />
      ));
      await waitFor(() => expect(pending).toHaveLength(1));

      // Every read takes longer than one poll interval.
      vi.advanceTimersByTime(DEAD_MAN_STATUS_POLL_MS);
      await waitFor(() => expect(pending).toHaveLength(2));
      pending[0](at('2026-08-27T12:00:00Z'));
      const lastSuccess = () => screen.getByText('Last success').nextElementSibling;
      await waitFor(() => expect(lastSuccess()).toHaveTextContent('10 mins ago'));

      vi.advanceTimersByTime(DEAD_MAN_STATUS_POLL_MS);
      await waitFor(() => expect(pending).toHaveLength(3));
      pending[1](at('2026-08-27T12:10:00Z'));
      await waitFor(() => expect(lastSuccess()).toHaveTextContent('1 min ago'));

      // A newer read answers before an older one: the older answer is dropped.
      vi.advanceTimersByTime(DEAD_MAN_STATUS_POLL_MS);
      await waitFor(() => expect(pending).toHaveLength(4));
      pending[3](at('2026-08-27T12:11:30Z'));
      await waitFor(() => expect(lastSuccess()).toHaveTextContent('0s ago'));
      pending[2](at('2026-08-27T11:00:00Z'));
      await Promise.resolve();
      await Promise.resolve();
      expect(lastSuccess()).toHaveTextContent('0s ago');
    } finally {
      vi.useRealTimers();
    }
  });

  it('frees a Refresh that hangs for a whole poll interval', async () => {
    const start = Date.parse('2026-08-27T12:00:30Z');
    vi.useFakeTimers({ toFake: ['Date', 'setInterval', 'clearInterval'], now: start });
    const base = await AlertsAPI.getDeadManStatus();
    vi.mocked(AlertsAPI.getDeadManStatus).mockReset();
    vi.mocked(AlertsAPI.getDeadManStatus)
      .mockResolvedValueOnce(base)
      .mockImplementationOnce(() => new Promise(() => undefined))
      .mockImplementationOnce(() => new Promise(() => undefined))
      .mockResolvedValue({ ...base, lastSuccessAt: '2026-08-27T12:00:55Z' });
    const [pingUrl, setPingUrl] = createSignal('***REDACTED***');

    try {
      render(() => (
        <AlertDeadManDestinationSection
          pingUrl={pingUrl}
          setPingUrl={setPingUrl}
          setHasUnsavedChanges={vi.fn()}
        />
      ));
      const lastSuccess = () => screen.getByText('Last success').nextElementSibling;
      await waitFor(() => expect(lastSuccess()).toHaveTextContent('30s ago'));

      fireEvent.click(screen.getByRole('button', { name: 'Refresh' }));
      await waitFor(() =>
        expect(screen.getByRole('button', { name: 'Refreshing…' })).toBeDisabled(),
      );

      // The Refresh read never settles, and neither does the background read
      // that the next poll starts. The button is usable again after one poll
      // interval, and a second Refresh brings the newer status.
      vi.advanceTimersByTime(DEAD_MAN_STATUS_POLL_MS);
      await waitFor(() => expect(AlertsAPI.getDeadManStatus).toHaveBeenCalledTimes(3));
      await waitFor(() =>
        expect(screen.getByRole('button', { name: 'Refresh' })).not.toBeDisabled(),
      );
      fireEvent.click(screen.getByRole('button', { name: 'Refresh' }));
      await waitFor(() => expect(lastSuccess()).toHaveTextContent('5s ago'));
    } finally {
      vi.useRealTimers();
    }
  });

  it('lets the newest settled read decide availability, even when reads outlast the poll', async () => {
    const start = Date.parse('2026-08-27T12:00:30Z');
    vi.useFakeTimers({ toFake: ['Date', 'setInterval', 'clearInterval'], now: start });
    const base = await AlertsAPI.getDeadManStatus();
    vi.mocked(AlertsAPI.getDeadManStatus).mockReset();
    const pending: Array<{
      resolve: (value: typeof base) => void;
      reject: (error: Error) => void;
    }> = [];
    vi.mocked(AlertsAPI.getDeadManStatus).mockImplementation(
      () =>
        new Promise((resolve, reject) => {
          pending.push({ resolve, reject });
        }),
    );
    const [pingUrl, setPingUrl] = createSignal('***REDACTED***');
    const badge = () =>
      screen.getByText(/^(Status unavailable|Heartbeat healthy|Status read overdue)$/);
    const settle = async () => {
      await Promise.resolve();
      await Promise.resolve();
    };

    try {
      render(() => (
        <AlertDeadManDestinationSection
          pingUrl={pingUrl}
          setPingUrl={setPingUrl}
          setHasUnsavedChanges={vi.fn()}
        />
      ));
      await waitFor(() => expect(pending).toHaveLength(1));
      pending[0].resolve(base);
      await waitFor(() => expect(badge()).toHaveTextContent('Heartbeat healthy'));

      // Every read now fails, and each failure arrives after the next poll has
      // already started a newer read. The failures still mark the status.
      vi.advanceTimersByTime(DEAD_MAN_STATUS_POLL_MS);
      await waitFor(() => expect(pending).toHaveLength(2));
      vi.advanceTimersByTime(DEAD_MAN_STATUS_POLL_MS);
      await waitFor(() => expect(pending).toHaveLength(3));
      pending[1].reject(new Error('timeout'));
      await waitFor(() => expect(badge()).toHaveTextContent('Status unavailable'));
      expect(screen.getByText('Last known status: Heartbeat healthy.')).toBeInTheDocument();

      // The newest read fails; an older read then succeeds late. The older
      // success must not report a recovery.
      vi.advanceTimersByTime(DEAD_MAN_STATUS_POLL_MS);
      await waitFor(() => expect(pending).toHaveLength(4));
      pending[3].reject(new Error('timeout'));
      await settle();
      pending[2].resolve(base);
      await settle();
      expect(badge()).toHaveTextContent('Status unavailable');
    } finally {
      vi.useRealTimers();
    }
  });

  it('formats multi-hour and multi-day interruptions readably, renders UTC time titles, sets aria-busy, and rejects Go zero-time', async () => {
    expect(formatInterruptionDuration(45)).toBe('1 min');
    expect(formatInterruptionDuration(300)).toBe('5 min');
    expect(formatInterruptionDuration(7200)).toBe('2h');
    expect(formatInterruptionDuration(36900)).toBe('10h 15m');
    expect(formatInterruptionDuration(97200)).toBe('1d 3h');
    expect(formatInterruptionDuration(172800)).toBe('2d');

    vi.useFakeTimers({ toFake: ['Date'], now: Date.parse('2026-12-06T12:30:00Z') });
    vi.mocked(AlertsAPI.getDeadManStatus).mockResolvedValueOnce({
      configured: true,
      state: 'healthy',
      heartbeatIntervalSeconds: 60,
      recommendedGraceSeconds: 180,
      lastSuccessAt: '2026-12-06T12:29:30Z',
      lastMonitoringProgress: '2026-12-06T12:29:50Z',
      consecutiveFailures: 0,
      lastInterruption: {
        from: '2026-12-06T02:00:00Z',
        to: '2026-12-06T12:15:00Z',
        durationSeconds: 36900,
        cleanShutdown: false,
      },
    });

    const { container } = render(() => (
      <AlertDeadManDestinationSection
        pingUrl={() => '***REDACTED***'}
        setPingUrl={vi.fn()}
        setHasUnsavedChanges={vi.fn()}
      />
    ));

    expect(await screen.findByText('10h 15m (unexpected stop)')).toBeInTheDocument();
    const times = Array.from(container.querySelectorAll('time'));
    expect(times.some((el) => el.getAttribute('title') === '2026-12-06 12:29:30 UTC')).toBe(true);
    expect(times.some((el) => el.getAttribute('title') === '2026-12-06 12:29:50 UTC')).toBe(true);
    expect(screen.getByRole('button', { name: 'Refresh' })).toHaveAttribute('aria-busy', 'false');

    // Go zero-time payload must be rejected as an invalid status read, not treated as a valid timestamp.
    vi.mocked(AlertsAPI.getDeadManStatus).mockResolvedValueOnce({
      configured: true,
      state: 'healthy',
      heartbeatIntervalSeconds: 60,
      recommendedGraceSeconds: 180,
      lastSuccessAt: '0001-01-01T00:00:00Z',
      consecutiveFailures: 0,
    });
    fireEvent.click(screen.getByRole('button', { name: 'Refresh' }));
    expect(await screen.findByText('Status unavailable')).toBeInTheDocument();
  });

  it('validates watchdog URLs inline with one-click fixes and restores saved URLs on accidental removal', async () => {
    vi.useFakeTimers({ toFake: ['Date'], now: Date.parse('2026-08-27T12:00:30Z') });
    const [pingUrl, setPingUrl] = createSignal('***REDACTED***');
    const [savedConfigured] = createSignal(true);
    const setHasUnsavedChanges = vi.fn();

    render(() => (
      <AlertDeadManDestinationSection
        pingUrl={pingUrl}
        setPingUrl={setPingUrl}
        setHasUnsavedChanges={setHasUnsavedChanges}
        savedConfigured={savedConfigured}
      />
    ));

    await waitFor(() => expect(screen.getByRole('status')).toHaveTextContent('Heartbeat healthy'));

    // Accidental removal shows pending-removal notice and lets the user restore the saved URL.
    fireEvent.click(screen.getByRole('button', { name: 'Remove' }));
    expect(pingUrl()).toBe('');
    expect(screen.getByTestId('deadman-pending-change')).toHaveTextContent(
      'Saving removes the URL. Pause the old check separately.',
    );
    fireEvent.click(screen.getByRole('button', { name: 'Keep saved URL' }));
    expect(pingUrl()).toBe('***REDACTED***');
    expect(screen.queryByTestId('deadman-pending-change')).not.toBeInTheDocument();

    // Entering a /fail endpoint URL shows an inline alert and one-click base URL fix.
    const input = screen.getByLabelText('Healthchecks-compatible success ping URL');
    fireEvent.input(input, {
      target: { value: 'https://hc-ping.com/11111111-2222-3333-4444-555555555555/fail' },
    });
    expect(input).toHaveAttribute('aria-invalid', 'true');
    expect(input).toHaveAccessibleDescription(
      /without \/fail.*Saving replaces the URL.*Pause the old check separately/,
    );
    expect(screen.getByRole('alert')).toHaveTextContent(
      'Use the base success ping URL without /fail.',
    );
    expect(screen.getByTestId('deadman-pending-change')).toHaveTextContent(
      'Saving replaces the URL. Pause the old check separately.',
    );

    fireEvent.click(screen.getByRole('button', { name: 'Use base URL' }));
    expect(pingUrl()).toBe('https://hc-ping.com/11111111-2222-3333-4444-555555555555');
    expect(screen.queryByRole('alert')).not.toBeInTheDocument();
    expect(input).not.toHaveAttribute('aria-invalid');
  });

  it('refreshes status immediately and resets visibility when a save increments statusRefreshVersion', async () => {
    const readStatus = vi.mocked(AlertsAPI.getDeadManStatus);
    readStatus
      .mockResolvedValueOnce({
        configured: false,
        state: 'disabled',
        heartbeatIntervalSeconds: 60,
        recommendedGraceSeconds: 180,
        consecutiveFailures: 0,
      })
      .mockResolvedValueOnce({
        configured: true,
        state: 'starting',
        heartbeatIntervalSeconds: 60,
        recommendedGraceSeconds: 180,
        consecutiveFailures: 0,
      });

    const [pingUrl, setPingUrl] = createSignal('https://hc-ping.com/new-token');
    const [savedConfigured, setSavedConfigured] = createSignal(false);
    const [statusRefreshVersion, setStatusRefreshVersion] = createSignal(0);

    render(() => (
      <AlertDeadManDestinationSection
        pingUrl={pingUrl}
        setPingUrl={setPingUrl}
        setHasUnsavedChanges={vi.fn()}
        savedConfigured={savedConfigured}
        statusRefreshVersion={statusRefreshVersion}
      />
    ));

    await waitFor(() => expect(screen.getByRole('status')).toHaveTextContent('Not configured'));
    fireEvent.click(screen.getByRole('button', { name: 'Show' }));
    expect(screen.getByLabelText('Healthchecks-compatible success ping URL')).toHaveAttribute(
      'type',
      'text',
    );

    // Simulate save acknowledgement masking the URL and incrementing the refresh trigger.
    setPingUrl('***REDACTED***');
    setSavedConfigured(true);
    setStatusRefreshVersion(1);

    await waitFor(() => expect(screen.getByRole('status')).toHaveTextContent('Starting'));
    expect(readStatus).toHaveBeenCalledTimes(2);
    expect(screen.getByLabelText('Healthchecks-compatible success ping URL')).toHaveAttribute(
      'type',
      'password',
    );
    expect(screen.getByRole('button', { name: 'Remove' })).toBeInTheDocument();
  });

  it('keeps setup and removal advice on the input and puts polling details in a disclosure', async () => {
    vi.useFakeTimers({ toFake: ['Date'], now: Date.parse('2026-08-27T12:00:30Z') });
    render(() => (
      <AlertDeadManDestinationSection
        pingUrl={() => '***REDACTED***'}
        setPingUrl={vi.fn()}
        setHasUnsavedChanges={vi.fn()}
      />
    ));

    await waitFor(() => expect(screen.getByRole('status')).toHaveTextContent('Heartbeat healthy'));
    const input = screen.getByLabelText('Healthchecks-compatible success ping URL');
    expect(input).toHaveAccessibleDescription(
      'Pulse checks in every minute. Allow a three-minute grace period. Removing the URL won’t pause the remote check.',
    );
    const summary = screen.getByText('What Pulse sends');
    const details = summary.closest('details');
    expect(summary.tagName).toBe('SUMMARY');
    expect(details).not.toHaveAttribute('open');
    fireEvent.click(summary);
    expect(details).toHaveAttribute('open');
    expect(details).toHaveTextContent('/fail');
    expect(details).toHaveTextContent(
      'One stuck system won’t trigger it while other checks keep finishing.',
    );
    expect(details).toHaveTextContent('more than two minutes past its time limit');
    expect(details).toHaveTextContent('no other check has finished since it started');
    expect(details).toHaveTextContent('without a worker picking up or returning work');
    expect(details).toHaveTextContent('another worker still holds an older assignment');
    expect(details).toHaveTextContent('After a restart, Pulse reports gaps of two minutes or more');
    expect(details).toHaveTextContent('only Pulse health and UTC timestamps');
    fireEvent.click(summary);
    expect(details).not.toHaveAttribute('open');
  });

  it('does not render or invoke URL quick-fix or keep-saved actions when read-only', async () => {
    vi.useFakeTimers({ toFake: ['Date'], now: Date.parse('2026-08-27T12:00:30Z') });
    const setPingUrl = vi.fn();
    const setHasUnsavedChanges = vi.fn();

    render(() => (
      <AlertDeadManDestinationSection
        pingUrl={() => 'https://hc-ping.com/11111111-2222-3333-4444-555555555555/fail'}
        setPingUrl={setPingUrl}
        setHasUnsavedChanges={setHasUnsavedChanges}
        savedConfigured={() => true}
        canWrite={false}
      />
    ));

    await waitFor(() => expect(screen.getByRole('status')).toHaveTextContent('Heartbeat healthy'));
    const input = screen.getByLabelText('Healthchecks-compatible success ping URL');
    expect(input).toBeDisabled();
    expect(input).not.toHaveAttribute('aria-invalid');
    expect(screen.queryByTestId('deadman-url-error')).not.toBeInTheDocument();
    expect(screen.queryByTestId('deadman-pending-change')).not.toBeInTheDocument();
    expect(screen.queryByRole('button', { name: 'Use base URL' })).not.toBeInTheDocument();
    expect(screen.queryByRole('button', { name: 'Keep saved URL' })).not.toBeInTheDocument();
    expect(setPingUrl).not.toHaveBeenCalled();
    expect(setHasUnsavedChanges).not.toHaveBeenCalled();
  });

  it('offers one-click fixes for pasted curl snippets and Healthchecks dashboard URLs', async () => {
    vi.useFakeTimers({ toFake: ['Date'], now: Date.parse('2026-08-27T12:00:30Z') });
    const uuid = '11111111-2222-3333-4444-555555555555';
    const [pingUrl, setPingUrl] = createSignal('');
    const setHasUnsavedChanges = vi.fn();

    render(() => (
      <AlertDeadManDestinationSection
        pingUrl={pingUrl}
        setPingUrl={setPingUrl}
        setHasUnsavedChanges={setHasUnsavedChanges}
      />
    ));

    await waitFor(() => expect(screen.getByRole('status')).toHaveTextContent('Heartbeat healthy'));
    const input = screen.getByLabelText('Healthchecks-compatible success ping URL');

    fireEvent.input(input, {
      target: { value: `curl -fsS -m 10 --retry 5 -o /dev/null https://hc-ping.com/${uuid}` },
    });
    expect(screen.getByTestId('deadman-url-error')).toHaveTextContent(
      'Paste only the ping URL, not the full command.',
    );
    fireEvent.click(screen.getByRole('button', { name: 'Use URL' }));
    expect(pingUrl()).toBe(`https://hc-ping.com/${uuid}`);
    expect(screen.queryByTestId('deadman-url-error')).not.toBeInTheDocument();

    fireEvent.input(input, {
      target: { value: `https://healthchecks.io/checks/${uuid}/details/` },
    });
    expect(screen.getByTestId('deadman-url-error')).toHaveTextContent(
      'Use the Healthchecks ping URL (hc-ping.com), not the web dashboard URL.',
    );
    fireEvent.click(screen.getByRole('button', { name: 'Use ping URL' }));
    expect(pingUrl()).toBe(`https://hc-ping.com/${uuid}`);
    expect(screen.queryByTestId('deadman-url-error')).not.toBeInTheDocument();
  });
});
