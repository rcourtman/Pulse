import { cleanup, fireEvent, render, screen, waitFor, within } from '@solidjs/testing-library';
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest';
import { createSignal } from 'solid-js';
import { NotificationsAPI, type DeliveryRehearsal } from '@/api/notifications';
import { syncSessionPresentationPolicy } from '@/stores/sessionPresentationPolicy';
import { AlertDeliveryRehearsal } from './AlertDeliveryRehearsal';

let org = 'org-a';
vi.mock('@/utils/apiClient', () => ({ getOrgID: () => org }));
vi.mock('@/api/notifications', () => ({
  NotificationsAPI: {
    listRehearsals: vi.fn(),
    getRehearsal: vi.fn(),
    startRehearsal: vi.fn(),
    recoverRehearsal: vi.fn(),
  },
}));

const fixture = (): DeliveryRehearsal => ({
  id: 'run-a',
  createdAt: '2026-11-16T12:00:00Z',
  level: 'warning',
  tags: [],
  policy: { status: 'passed', reason: 'admitted', message: 'Delivery is enabled.', attempts: 0 },
  destinations: [
    {
      id: 'ops',
      name: 'Ops',
      firing: {
        status: 'failed',
        reason: 'rejected',
        message: 'Receiver rejected the message.',
        attempts: 1,
      },
      recovery: {
        status: 'not_started',
        reason: 'not_started',
        message: 'Send recovery after inspecting firing.',
        attempts: 0,
      },
    },
  ],
});
function open() {
  fireEvent.click(screen.getByText('Rehearse alert delivery'));
}

describe('AlertDeliveryRehearsal', () => {
  beforeEach(() => {
    org = 'org-a';
    vi.resetAllMocks();
    vi.mocked(NotificationsAPI.listRehearsals).mockResolvedValue([]);
  });
  afterEach(() => {
    syncSessionPresentationPolicy(null);
    cleanup();
  });

  it('summarizes firing separately from recovery and keeps destination evidence expandable', async () => {
    const run = fixture();
    run.recoveredAt = '2026-11-16T12:05:00Z';
    run.destinations = [
      {
        ...run.destinations[0],
        id: 'accepted',
        name: 'Accepted receiver',
        firing: { status: 'passed', reason: 'accepted', message: 'Alert accepted.', attempts: 1 },
        recovery: {
          status: 'passed',
          reason: 'accepted',
          message: 'Recovery accepted.',
          attempts: 1,
        },
      },
      {
        ...run.destinations[0],
        id: 'rejected',
        name: 'Rejected receiver',
        firing: {
          ...run.destinations[0].firing,
          diagnostic: 'Provider HTTP 400, response body withheld.',
        },
        recovery: {
          status: 'suppressed',
          reason: 'no_receipt',
          message: 'No firing receipt for recovery.',
          attempts: 0,
        },
      },
      {
        ...run.destinations[0],
        id: 'filtered',
        name: 'Critical-only receiver',
        firing: {
          status: 'suppressed',
          reason: 'severity',
          message: 'Below the minimum severity.',
          attempts: 0,
        },
        recovery: {
          status: 'suppressed',
          reason: 'no_receipt',
          message: 'No firing receipt for recovery.',
          attempts: 0,
        },
      },
    ];
    vi.mocked(NotificationsAPI.listRehearsals).mockResolvedValue([run]);
    render(() => <AlertDeliveryRehearsal />);
    open();
    expect(await screen.findByText(/1 passed · 1 failed · 1 suppressed/)).toBeInTheDocument();
    expect(screen.getAllByRole('listitem')).toHaveLength(3);
    const rejected = within(screen.getByRole('listitem', { name: 'Rejected receiver' }));
    expect(rejected.getByText('Receiver rejected the message.')).toBeVisible();
    expect(rejected.getByText('No firing receipt for recovery.')).not.toBeVisible();
    expect(rejected.getByText('Provider HTTP 400, response body withheld.')).not.toBeVisible();
    fireEvent.click(rejected.getByText('Delivery details', { exact: true }));
    expect(rejected.getByText('No firing receipt for recovery.')).toBeVisible();
    expect(rejected.getByText('Provider HTTP 400, response body withheld.')).toBeVisible();
  });

  it('keeps deferred recovery visible after a finish request', async () => {
    const run = fixture();
    run.recoveredAt = '2026-11-16T12:05:00Z';
    run.destinations[0].firing = {
      status: 'passed',
      reason: 'accepted',
      message: 'Alert accepted.',
      attempts: 1,
    };
    run.destinations[0].recovery = {
      status: 'deferred',
      reason: 'quiet_hours',
      message: 'Quiet hours are holding recovery.',
      attempts: 0,
      nextAt: '2026-11-17T00:00:00Z',
    };
    vi.mocked(NotificationsAPI.listRehearsals).mockResolvedValue([run]);
    render(() => <AlertDeliveryRehearsal />);
    open();
    expect(await screen.findByText('Recovery requested', { exact: true })).toBeInTheDocument();
    expect(screen.queryByText(/Pending deliveries continue/)).toBeNull();
    expect(screen.queryByText(/Finishing cancels/)).toBeNull();
    const times = screen.getByTestId('rehearsal-report').querySelectorAll('time');
    expect(Array.from(times, (time) => time.dateTime)).toEqual(
      expect.arrayContaining([run.createdAt, run.recoveredAt]),
    );
    expect(screen.getByText('Deferred', { exact: true })).toBeVisible();
    expect(screen.getByText('Quiet hours are holding recovery.')).toBeVisible();
    expect(screen.queryByText('Finished', { exact: true })).not.toBeInTheDocument();
  });

  it('retains separate history identities when starting and selecting another run', async () => {
    const older = { ...fixture(), tags: ['retained-old'], recoveredAt: '2026-11-16T12:02:00Z' };
    const newer = {
      ...fixture(),
      id: 'run-b',
      createdAt: '2026-11-16T12:03:00Z',
      tags: ['current-new'],
    };
    vi.mocked(NotificationsAPI.listRehearsals).mockResolvedValue([older]);
    vi.mocked(NotificationsAPI.startRehearsal).mockResolvedValue(newer);
    render(() => <AlertDeliveryRehearsal />);
    open();
    expect(await screen.findByText('retained-old')).toBeInTheDocument();
    expect(within(screen.getByTestId('rehearsal-report')).getByText('Warning')).toBeInTheDocument();
    fireEvent.click(screen.getByRole('button', { name: 'Send rehearsal alert' }));
    expect(await screen.findByText('current-new')).toBeInTheDocument();
    const select = screen.getByRole('combobox', { name: /Recent rehearsals/ }) as HTMLSelectElement;
    expect(Array.from(select.options, (option) => option.value)).toEqual(['run-b', 'run-a']);
    expect(select.options[0].textContent).toContain('Warning');
    fireEvent.change(select, { target: { value: 'run-a' } });
    expect(await screen.findByText('retained-old')).toBeInTheDocument();
    expect(screen.getByRole('button', { name: 'Resume current rehearsal' })).toBeInTheDocument();
  });

  it('opens an exact linked report outside the recent list and follows a new link', async () => {
    const old = {
      ...fixture(),
      id: 'older-run',
      tags: ['linked-older'],
      recoveredAt: '2026-11-16T12:01:00Z',
    };
    const recent = {
      ...fixture(),
      id: 'recent-run',
      tags: ['recent'],
      recoveredAt: '2026-11-16T12:02:00Z',
    };
    vi.mocked(NotificationsAPI.listRehearsals).mockResolvedValue([recent]);
    vi.mocked(NotificationsAPI.getRehearsal).mockResolvedValue(old);
    const [requested, setRequested] = createSignal<string | undefined>('older-run');
    render(() => <AlertDeliveryRehearsal requestedRehearsalID={requested} />);
    expect(await screen.findByText('linked-older')).toBeInTheDocument();
    await waitFor(() =>
      expect(screen.getByRole('heading', { name: /Rehearsal started/ })).toHaveFocus(),
    );
    expect(screen.getByTestId('delivery-rehearsal')).toHaveAttribute('open');
    expect(NotificationsAPI.getRehearsal).toHaveBeenCalledWith('older-run', {
      expectedOrgID: 'org-a',
      retry: false,
    });
    setRequested('recent-run');
    expect(await screen.findByText('recent')).toBeInTheDocument();
  });

  it('returns to recent evidence when a linked report cannot be read', async () => {
    const recent = { ...fixture(), tags: ['recent'], recoveredAt: '2026-11-16T12:02:00Z' };
    vi.mocked(NotificationsAPI.listRehearsals).mockResolvedValue([recent]);
    vi.mocked(NotificationsAPI.getRehearsal).mockRejectedValue(new Error('missing report'));
    render(() => <AlertDeliveryRehearsal requestedRehearsalID={() => 'expired-link'} />);
    expect(await screen.findByRole('alert')).toHaveTextContent('evidence is unavailable');
    fireEvent.click(screen.getByRole('button', { name: 'Show recent rehearsals' }));
    expect(await screen.findByText('recent')).toBeInTheDocument();
    expect(screen.queryByRole('alert')).not.toBeInTheDocument();
  });

  it('distinguishes queue failures, provider acceptance and suppressed recovery', async () => {
    const run = fixture();
    run.destinations[0].firing.diagnostic = 'Provider HTTP 400, response body withheld.';
    vi.mocked(NotificationsAPI.startRehearsal).mockResolvedValue(run);
    vi.mocked(NotificationsAPI.recoverRehearsal).mockResolvedValue({
      ...run,
      recoveredAt: '2026-11-16T12:05:00Z',
      destinations: [
        {
          ...run.destinations[0],
          recovery: {
            status: 'suppressed',
            reason: 'firing_not_delivered',
            message: 'No successful firing receipt.',
            attempts: 0,
          },
        },
      ],
    });
    render(() => <AlertDeliveryRehearsal />);
    open();
    await waitFor(() =>
      expect(screen.getByRole('button', { name: 'Send rehearsal alert' })).toBeEnabled(),
    );
    fireEvent.click(screen.getByRole('button', { name: 'Send rehearsal alert' }));
    expect(await screen.findByText('Failed')).toBeInTheDocument();
    await waitFor(() =>
      expect(screen.getByRole('heading', { name: /Rehearsal started/ })).toHaveFocus(),
    );
    expect(screen.queryByRole('combobox', { name: 'Rehearsal severity' })).not.toBeInTheDocument();
    expect(screen.getByText('Receiver rejected the message.')).toBeInTheDocument();
    expect(screen.getByText('Provider HTTP 400, response body withheld.')).not.toBeVisible();
    fireEvent.click(screen.getByText('Delivery details', { exact: true }));
    expect(screen.getByText('Provider HTTP 400, response body withheld.')).toBeVisible();
    const detailsSummary = screen.getByText('Delivery details', { exact: true });
    const refreshed = structuredClone(run);
    refreshed.policy.message = 'Fresh admission evidence.';
    vi.mocked(NotificationsAPI.listRehearsals).mockResolvedValue([refreshed]);
    fireEvent.click(screen.getByRole('button', { name: 'Refresh rehearsal' }));
    expect(await screen.findByText('Fresh admission evidence.')).toBeInTheDocument();
    expect(screen.getByText('Delivery details', { exact: true })).toBe(detailsSummary);
    expect(screen.getByText('Provider HTTP 400, response body withheld.')).toBeVisible();
    const finish = screen.getByRole('button', { name: 'Send recovery and finish rehearsal' });
    expect(finish).toHaveAccessibleDescription(
      'Only destinations that accepted the alert can receive recovery.',
    );
    fireEvent.click(finish);
    expect(await screen.findByText('Suppressed')).toBeInTheDocument();
    await waitFor(() =>
      expect(screen.getByRole('heading', { name: /Rehearsal started/ })).toHaveFocus(),
    );
    expect(screen.getByText('No successful firing receipt.')).toBeInTheDocument();
    expect(NotificationsAPI.recoverRehearsal).toHaveBeenCalledWith('run-a', {
      expectedOrgID: 'org-a',
      retry: false,
    });
  });

  it('blocks unsaved settings and unreadable history, and validates tags before any send', async () => {
    vi.mocked(NotificationsAPI.listRehearsals).mockRejectedValueOnce(new Error('unreadable'));
    render(() => <AlertDeliveryRehearsal hasUnsavedChanges={() => true} />);
    open();
    expect(await screen.findByRole('alert')).toHaveTextContent('unavailable');
    expect(screen.getByRole('button', { name: 'Send rehearsal alert' })).toBeDisabled();
    expect(screen.getByText(/Save or discard/)).toBeInTheDocument();
    expect(NotificationsAPI.startRehearsal).not.toHaveBeenCalled();
    cleanup();
    vi.mocked(NotificationsAPI.listRehearsals).mockResolvedValue([]);
    render(() => <AlertDeliveryRehearsal />);
    open();
    await waitFor(() =>
      expect(screen.getByRole('button', { name: 'Send rehearsal alert' })).toBeEnabled(),
    );
    fireEvent.input(screen.getByLabelText(/Routing tags/), { target: { value: 'x'.repeat(65) } });
    fireEvent.click(screen.getByRole('button', { name: 'Send rehearsal alert' }));
    expect(screen.getByRole('alert')).toHaveTextContent('at most 32 routing tags');
    expect(NotificationsAPI.startRehearsal).not.toHaveBeenCalled();
  });

  it('retries an uncertain start with the same ID and reconciles a committed request on Refresh', async () => {
    vi.mocked(NotificationsAPI.startRehearsal).mockRejectedValue(new Error('response lost'));
    render(() => <AlertDeliveryRehearsal />);
    open();
    await waitFor(() =>
      expect(screen.getByRole('button', { name: 'Send rehearsal alert' })).toBeEnabled(),
    );
    fireEvent.click(screen.getByRole('button', { name: 'Send rehearsal alert' }));
    const retry = await screen.findByRole('button', { name: 'Retry same rehearsal request' });
    await waitFor(() => expect(retry).toBeEnabled());
    const firstID = vi.mocked(NotificationsAPI.startRehearsal).mock.calls[0][0].id;
    fireEvent.click(retry);
    await waitFor(() => expect(NotificationsAPI.startRehearsal).toHaveBeenCalledTimes(2));
    expect(vi.mocked(NotificationsAPI.startRehearsal).mock.calls[1][0].id).toBe(firstID);
    await waitFor(() =>
      expect(screen.getByRole('button', { name: 'Refresh rehearsal' })).toBeEnabled(),
    );
    vi.mocked(NotificationsAPI.listRehearsals).mockResolvedValue([{ ...fixture(), id: firstID }]);
    fireEvent.click(screen.getByRole('button', { name: 'Refresh rehearsal' }));
    expect(await screen.findByText('Receiver rejected the message.')).toBeInTheDocument();
    expect(
      screen.queryByRole('button', { name: 'Retry same rehearsal request' }),
    ).not.toBeInTheDocument();
  });

  it('never applies an old workspace reply after the context changes', async () => {
    let resolve!: (run: DeliveryRehearsal) => void;
    vi.mocked(NotificationsAPI.startRehearsal).mockReturnValue(
      new Promise((done) => {
        resolve = done;
      }),
    );
    render(() => <AlertDeliveryRehearsal />);
    open();
    await waitFor(() =>
      expect(screen.getByRole('button', { name: 'Send rehearsal alert' })).toBeEnabled(),
    );
    fireEvent.click(screen.getByRole('button', { name: 'Send rehearsal alert' }));
    org = 'org-b';
    resolve(fixture());
    await Promise.resolve();
    expect(screen.queryByText('Receiver rejected the message.')).not.toBeInTheDocument();
  });

  it('uses plain-language failure categories, guards Go zero-time nextAt, and wraps timestamps in <time>', async () => {
    const run = fixture();
    run.recoveredAt = '2026-11-16T12:05:00Z';
    run.destinations[0].firing = {
      ...run.destinations[0].firing,
      failureClass: 'server_error',
      nextAt: '0001-01-01T00:00:00Z',
    };
    vi.mocked(NotificationsAPI.listRehearsals).mockResolvedValue([run]);
    const { container } = render(() => <AlertDeliveryRehearsal />);
    open();
    expect(await screen.findByText('Receiver rejected the message.')).toBeVisible();
    fireEvent.click(screen.getByText('Delivery details', { exact: true }));
    expect(screen.getByText('Destination server error')).toBeVisible();
    expect(screen.queryByText(/Next eligible check/)).toBeNull();
    expect(container.textContent).not.toMatch(/1\/1\/1|0001/);
    const times = Array.from(container.querySelectorAll('time'));
    expect(times.some((el) => el.getAttribute('datetime') === '2026-11-16T12:00:00Z')).toBe(true);
    expect(times.some((el) => el.getAttribute('datetime') === '2026-11-16T12:05:00Z')).toBe(true);
  });

  it('shows that the mail server accepted only some addresses', async () => {
    const run = fixture();
    run.destinations[0].name = 'Email';
    run.destinations[0].firing = {
      status: 'failed',
      reason: 'some_recipients_refused',
      failureClass: 'rejected',
      message: 'The mail server refused one address.',
      attempts: 1,
    };
    vi.mocked(NotificationsAPI.listRehearsals).mockResolvedValue([run]);
    const jump = vi.fn();
    render(() => (
      <AlertDeliveryRehearsal destinationsAvailable emailEnabled onJumpToDestination={jump} />
    ));
    open();
    expect(await screen.findByText('Sent to some')).toBeVisible();
    expect(screen.getByText(/Send a test email to check for refused addresses/)).toBeVisible();
    expect(screen.queryByText(/size limit/)).toBeNull();
    expect(
      screen.getByRole('button', { name: 'Send recovery and finish rehearsal' }),
    ).toHaveAccessibleDescription('Check your inbox or service before sending recovery.');
    fireEvent.click(screen.getByRole('button', { name: 'Open settings for Email' }));
    expect(jump).toHaveBeenCalledWith({ type: 'email', sectionId: 'email-notifications' });
  });

  it('labels each partially accepted phase and gives the advice once', async () => {
    const run = fixture();
    run.recoveredAt = '2026-11-16T12:05:00Z';
    const step = 'Send a test email to check for refused addresses.';
    const email = run.destinations[0];
    email.name = 'Email';
    email.firing = {
      status: 'failed',
      reason: 'some_recipients_refused',
      failureClass: 'rejected',
      message: 'Sent to some recipients. ' + step,
      attempts: 1,
    };
    email.recovery = { ...email.firing };
    vi.mocked(NotificationsAPI.listRehearsals).mockResolvedValue([run]);
    render(() => <AlertDeliveryRehearsal />);
    expect(await screen.findByTestId('rehearsal-summary-failure')).toHaveTextContent(
      'Last rehearsal: 1 partial',
    );
    open();
    expect(screen.getByTestId('rehearsal-recovery-summary')).toHaveTextContent('1 partial');
    const row = within(screen.getByRole('listitem', { name: 'Email' }));
    fireEvent.click(row.getByText('Delivery details'));
    expect(row.getAllByText('Sent to some')).toHaveLength(2);
    expect(row.queryByText('Failed')).toBeNull();
    expect(row.queryByText('Not retried')).toBeNull();
    expect(row.getAllByText(step, { exact: false })).toHaveLength(1);
    expect(row.getAllByText('Attempts')).toHaveLength(2);
  });

  it('counts a full failure and partial acceptance on one destination once', async () => {
    const run = fixture();
    run.recoveredAt = '2026-11-16T12:05:00Z';
    const email = run.destinations[0];
    email.name = 'Email';
    email.firing = {
      status: 'failed',
      reason: 'some_recipients_refused',
      failureClass: 'rejected',
      message: 'Only some addresses were accepted.',
      attempts: 1,
    };
    email.recovery = {
      status: 'failed',
      reason: 'delivery_failed',
      failureClass: 'rejected',
      message: 'All addresses refused.',
      attempts: 1,
    };
    vi.mocked(NotificationsAPI.listRehearsals).mockResolvedValue([run]);
    render(() => <AlertDeliveryRehearsal />);
    expect(await screen.findByTestId('rehearsal-summary-failure')).toHaveTextContent(
      /^Last rehearsal: 1 failed$/,
    );
    open();
    expect(screen.getByTestId('rehearsal-recovery-summary')).toHaveTextContent('1 failed');
    const row = within(screen.getByRole('listitem', { name: 'Email' }));
    expect(row.getByText('Sent to some')).toBeVisible();
    expect(row.getByText('Failed')).toBeVisible();
    fireEvent.click(row.getByText('Delivery details'));
    expect(row.getByText('All addresses refused.')).toBeVisible();
  });

  it('keeps the recorded name lookup failure after a rehearsal stops retrying', async () => {
    const run = fixture();
    run.recoveredAt = '2026-11-16T12:05:00Z';
    run.destinations[0].firing = {
      status: 'suppressed',
      reason: 'cancelled',
      attempts: 1,
      message: 'The rehearsal ended before the next retry.',
      failureClass: 'connectivity',
      connectionIssue: 'dns',
    };
    vi.mocked(NotificationsAPI.listRehearsals).mockResolvedValue([run]);
    render(() => <AlertDeliveryRehearsal />);
    open();
    expect(await screen.findByText('Name lookup failed')).toBeVisible();
    expect(screen.getByText('The rehearsal ended before the next retry.')).toBeVisible();
    fireEvent.click(screen.getByText('Delivery details', { exact: true }));
    expect(screen.getByText('Check the hostname and DNS on the Pulse server.')).toBeVisible();
    expect(screen.getAllByText('Name lookup failed')).toHaveLength(1);
  });

  it('keeps the sender refusal attached to its phase after finishing', async () => {
    const run = fixture();
    run.recoveredAt = '2026-11-16T12:05:00Z';
    run.destinations = [
      {
        id: 'mail',
        name: 'Email',
        firing: {
          status: 'failed',
          reason: 'delivery_failed',
          message: 'Check delivery activity.',
          attempts: 1,
          failureClass: 'rejected',
          emailRefusal: 'sender',
          diagnostic: 'SMTP 550',
        },
        recovery: {
          status: 'suppressed',
          reason: 'firing_not_delivered',
          attempts: 0,
          message: 'No recovery sent.',
        },
      },
    ];
    vi.mocked(NotificationsAPI.listRehearsals).mockResolvedValue([run]);
    render(() => <AlertDeliveryRehearsal />);
    open();
    const mail = await screen.findByRole('listitem', { name: 'Email' });
    expect(within(mail).getByText('Sender refused')).toBeVisible();
    expect(within(mail).getByText(/Use a From address/)).toBeVisible();
    fireEvent.click(within(mail).getByText('Delivery details'));
    expect(within(mail).getAllByText(/Use a From address/)).toHaveLength(1);
    expect(within(mail).getByText('SMTP 550')).toBeVisible();
    expect(mail).not.toHaveTextContent('size limit');
  });

  it('shows the fix once per run of matching refusals and keeps it in each row', async () => {
    const run = fixture();
    const refusal = {
      status: 'failed',
      reason: 'delivery_failed',
      message: 'Check the error in Recent delivery activity.',
      attempts: 1,
      failureClass: 'rejected',
      diagnostic: 'HTTP 400',
    } as const;
    run.destinations = ['First', 'Second', 'Email', 'Third', 'Retry', 'Last'].map((name) => ({
      ...run.destinations[0],
      id: name === 'Email' ? 'mail' : 'webhook:' + name,
      name,
      firing:
        name === 'Retry'
          ? { ...refusal, attempts: 2, message: 'Check for the message before retrying.' }
          : { ...refusal },
    }));
    vi.mocked(NotificationsAPI.listRehearsals).mockResolvedValue([run]);
    render(() => <AlertDeliveryRehearsal />);
    open();

    await screen.findByText('Second');
    const step = /Check the destination URL, message format and size limit/;
    const row = (name: string) => within(screen.getByRole('listitem', { name }));
    for (const name of ['First', 'Third', 'Last']) {
      expect(row(name).getByText(step)).toBeVisible();
      expect(row(name).getByText('Not retried')).toBeVisible();
    }
    expect(row('Email').getByText(/Check the sender, recipients/)).toBeVisible();
    expect(row('Retry').getByText(/Check for the message before retrying/)).toBeVisible();
    const second = row('Second');
    expect(second.getByText('Rejected by destination', { selector: 'span' })).toBeVisible();
    expect(second.getByText(step)).not.toBeVisible();
    expect(second.getByText('Not retried')).not.toBeVisible();
    fireEvent.click(second.getByText('Delivery details'));
    expect(second.getByText(step)).toBeVisible();
    expect(second.getByText('Not retried')).toBeVisible();
    expect(second.getByText('HTTP 400')).toBeVisible();
  });

  it('summarizes cancelled retries and keeps each cause and unrelated warning', async () => {
    const run = fixture();
    run.recoveredAt = '2026-11-16T12:05:00Z';
    const original = run.destinations[0];
    const message = 'The rehearsal ended before the next retry.';
    for (const name of ['Mail', 'Chat']) {
      run.destinations.push({
        ...original,
        id: name,
        name,
        firing: {
          status: 'suppressed',
          reason: 'cancelled',
          attempts: 1,
          message,
          failureClass: 'connectivity',
          connectionIssue: 'refused',
        },
      });
    }
    vi.mocked(NotificationsAPI.listRehearsals).mockResolvedValue([run]);
    render(() => <AlertDeliveryRehearsal />);
    open();
    expect(await screen.findByText(/1 failed · 2 retries cancelled/)).toBeVisible();
    expect(screen.getByText(/Receiver rejected the message/)).toBeVisible();
    for (const name of ['Mail', 'Chat']) {
      const row = within(screen.getByRole('listitem', { name }));
      expect(row.getByText('Connection refused')).toBeVisible();
      expect(row.getByText(message)).not.toBeVisible();
      fireEvent.click(row.getByText('Delivery details'));
      expect(row.getByText(message)).toBeVisible();
      expect(row.getByTestId('rehearsal-failure-guidance')).toHaveTextContent(
        'Check that the service is running on the configured port.',
      );
    }
  });

  it.each([
    ['firing', 'queue', 'Waiting for queue processing.'],
    ['recovery', 'queue', 'Waiting for queue processing.'],
    ['recovery', 'sending', 'A delivery attempt is in progress.'],
  ] as const)(
    'keeps the initial queue message in details for %s in %s',
    async (phase, reason, message) => {
      const run = fixture();
      const destination = run.destinations[0];
      if (phase === 'recovery') {
        run.recoveredAt = '2026-11-16T12:05:00Z';
        destination.firing = {
          status: 'passed',
          reason: 'accepted',
          message: 'Alert accepted.',
          attempts: 1,
        };
      }
      destination[phase] = {
        status: 'pending',
        reason,
        message,
        attempts: reason === 'sending' ? 1 : 0,
      };
      vi.mocked(NotificationsAPI.listRehearsals).mockResolvedValue([run]);
      render(() => <AlertDeliveryRehearsal />);
      open();

      const row = within(await screen.findByRole('listitem', { name: 'Ops' }));
      expect(row.getByText('Pending')).toBeVisible();
      expect(row.getByText(message)).not.toBeVisible();
      fireEvent.click(row.getByText('Delivery details'));
      expect(row.getByText(message)).toBeVisible();
    },
  );

  it('updates the finish warning when the last pending destination accepts the alert', async () => {
    const run = fixture();
    run.destinations[0].firing = {
      status: 'pending',
      reason: 'queue',
      message: 'Waiting for delivery.',
      attempts: 0,
    };
    vi.mocked(NotificationsAPI.listRehearsals).mockResolvedValue([run]);
    render(() => <AlertDeliveryRehearsal />);
    open();
    const finish = await screen.findByRole('button', {
      name: 'Send recovery and finish rehearsal',
    });
    expect(finish).toHaveAccessibleDescription('Finishing cancels pending alerts.');
    expect(screen.queryByText('No routing tags')).toBeNull();

    const accepted = structuredClone(run);
    accepted.destinations[0].firing = {
      status: 'passed',
      reason: 'accepted',
      message: 'Alert accepted.',
      attempts: 1,
    };
    vi.mocked(NotificationsAPI.listRehearsals).mockResolvedValue([accepted]);
    fireEvent.click(screen.getByRole('button', { name: 'Refresh rehearsal' }));
    await waitFor(() =>
      expect(finish).toHaveAccessibleDescription(
        'Check your inbox or service before sending recovery.',
      ),
    );
    expect(screen.queryByText(/Finishing cancels/)).toBeNull();
  });

  it('keeps scheduled retries distinct from grouping and quiet hours', async () => {
    const run = fixture();
    const original = run.destinations[0];
    const firing = {
      status: 'deferred',
      reason: 'scheduled',
      message: 'Pulse will retry automatically.',
      attempts: 1,
      failureClass: 'connectivity',
      connectionIssue: 'refused',
    } as const;
    run.destinations = [
      { ...original, firing },
      { ...original, id: 'chat', name: 'Chat', firing: { ...firing } },
      {
        ...original,
        id: 'held',
        name: 'Held',
        firing: {
          ...firing,
          reason: 'quiet_hours',
          message: 'Quiet hours are holding this delivery.',
        },
      },
      {
        ...original,
        id: 'group',
        name: 'Group',
        firing: {
          status: 'deferred',
          reason: 'scheduled',
          message: 'Waiting for the group.',
          attempts: 0,
        },
      },
    ];
    vi.mocked(NotificationsAPI.listRehearsals).mockResolvedValue([run]);
    render(() => <AlertDeliveryRehearsal />);
    open();
    expect(await screen.findByText(/4 deferred/)).toBeVisible();
    expect(
      screen.getByRole('button', { name: 'Send recovery and finish rehearsal' }),
    ).toHaveAccessibleDescription('Finishing cancels pending alerts.');
    expect(screen.queryByText(/4 retrying automatically/)).toBeNull();
    expect(screen.getByText(/Quiet hours are holding/)).toBeVisible();
    expect(screen.getByText(/Waiting for the group/)).toBeVisible();
    expect(screen.getAllByText(/Pulse will retry automatically/)).toHaveLength(2);
  });

  it('marks manual Refresh busy while in flight and re-enables once settled', async () => {
    vi.mocked(NotificationsAPI.listRehearsals).mockResolvedValueOnce([fixture()]);
    let resolveRefresh!: (runs: DeliveryRehearsal[]) => void;
    vi.mocked(NotificationsAPI.listRehearsals).mockReturnValueOnce(
      new Promise((done) => {
        resolveRefresh = done;
      }),
    );
    render(() => <AlertDeliveryRehearsal />);
    const refreshBtn = screen.getByRole('button', { name: 'Refresh rehearsal' });
    await waitFor(() => expect(refreshBtn).toBeEnabled());
    fireEvent.click(refreshBtn);
    expect(refreshBtn).toBeDisabled();
    resolveRefresh([fixture()]);
    await waitFor(() => expect(refreshBtn).toBeEnabled());
  });

  it('surfaces an In progress badge on the collapsed summary while an active rehearsal is open and shows loading during recovery', async () => {
    const activeRun: DeliveryRehearsal = { ...fixture(), level: 'critical', tags: ['prod'] };
    let resolveRecover!: (run: DeliveryRehearsal) => void;
    vi.mocked(NotificationsAPI.listRehearsals).mockResolvedValue([activeRun]);
    vi.mocked(NotificationsAPI.recoverRehearsal).mockReturnValueOnce(
      new Promise((done) => {
        resolveRecover = done;
      }),
    );

    render(() => <AlertDeliveryRehearsal />);
    expect(await screen.findByTestId('rehearsal-summary-status')).toHaveTextContent('In progress');

    open();
    const details = screen.getByTestId('delivery-rehearsal') as HTMLDetailsElement;
    details.open = true;
    fireEvent(details, new Event('toggle'));
    expect(screen.queryByTestId('rehearsal-summary-status')).toBeNull();
    expect(
      within(screen.getByTestId('rehearsal-report')).getByText('Critical'),
    ).toBeInTheDocument();
    expect(within(screen.getByTestId('rehearsal-report')).getByText('prod')).toBeInTheDocument();

    const finishBtn = screen.getByRole('button', { name: 'Send recovery and finish rehearsal' });
    fireEvent.click(finishBtn);
    expect(finishBtn).toBeDisabled();
    expect(finishBtn).toHaveAttribute('aria-busy', 'true');

    resolveRecover({ ...activeRun, recoveredAt: '2026-11-16T12:06:00Z' });
    expect(await screen.findByText('Recovery requested')).toBeInTheDocument();
  });

  it('keeps saved rehearsal reports inspectable while hiding start and recovery controls for settings:read-only tokens', async () => {
    syncSessionPresentationPolicy({
      requiresAuth: true,
      tokenScopes: ['monitoring:read', 'settings:read'],
      settingsCapabilities: { infrastructureRead: true } as never,
    });
    const activeRun: DeliveryRehearsal = { ...fixture(), level: 'warning', tags: ['prod'] };
    vi.mocked(NotificationsAPI.listRehearsals).mockResolvedValue([activeRun]);

    render(() => <AlertDeliveryRehearsal />);
    open();

    expect(await screen.findByTestId('rehearsal-readonly-notice')).toHaveTextContent(
      'settings:write',
    );
    expect(await screen.findByText('Receiver rejected the message.')).toBeVisible();
    expect(screen.queryByRole('button', { name: 'Send rehearsal alert' })).toBeNull();
    expect(screen.queryByRole('button', { name: 'Send recovery and finish rehearsal' })).toBeNull();
    expect(screen.getByRole('button', { name: 'Refresh rehearsal' })).toBeEnabled();
    expect(within(screen.getByTestId('rehearsal-report')).getByText('In progress')).toBeVisible();
    fireEvent.click(screen.getByText('Delivery details', { exact: true }));
    expect(screen.getByText('Firing notification')).toBeVisible();
    expect(NotificationsAPI.startRehearsal).not.toHaveBeenCalled();
    expect(NotificationsAPI.recoverRehearsal).not.toHaveBeenCalled();
  });

  it('surfaces inline failure categories, Not retried badges, actionable guidance, and recovery summary', async () => {
    const run = fixture();
    run.recoveredAt = '2026-11-16T12:05:00Z';
    run.destinations = [
      {
        id: 'webhook:wh-discord',
        name: 'Discord Ops',
        firing: {
          status: 'failed',
          reason: 'rejected',
          message: 'Webhook rejected the payload (HTTP 400).',
          attempts: 1,
          failureClass: 'rejected',
          diagnostic: 'Provider HTTP 400, response body withheld.',
        },
        recovery: {
          status: 'suppressed',
          reason: 'no_receipt',
          message: 'No firing receipt for recovery.',
          attempts: 0,
        },
      },
      {
        id: 'destination:apprise-1',
        name: 'Apprise',
        firing: {
          status: 'passed',
          reason: 'accepted',
          message: 'Alert accepted.',
          attempts: 1,
        },
        recovery: {
          status: 'failed',
          reason: 'server_error',
          message: 'Apprise returned HTTP 503.',
          attempts: 2,
          failureClass: 'server_error',
        },
      },
    ];
    vi.mocked(NotificationsAPI.listRehearsals).mockResolvedValue([run]);
    render(() => <AlertDeliveryRehearsal />);

    expect(await screen.findByTestId('rehearsal-summary-failure')).toHaveTextContent(
      'Last rehearsal: 2 failed',
    );
    open();

    expect(await screen.findByTestId('rehearsal-recovery-summary')).toHaveTextContent(
      'Recovery delivery: 1 failed · 1 suppressed',
    );
    const discordRow = within(screen.getByRole('listitem', { name: 'Discord Ops' }));
    expect(discordRow.getByText('Rejected by destination')).toBeVisible();
    expect(discordRow.getByTestId('rehearsal-not-retried')).toHaveTextContent('Not retried');
    fireEvent.click(discordRow.getByText('Delivery details', { exact: true }));
    expect(discordRow.getByTestId('rehearsal-failure-guidance')).toHaveTextContent(
      /Check the destination URL, message format and size limit/,
    );

    const appriseRow = within(screen.getByRole('listitem', { name: 'Apprise' }));
    expect(appriseRow.getByText('Destination server error')).toBeVisible();
    expect(appriseRow.queryByTestId('rehearsal-not-retried')).toBeNull();
    fireEvent.click(appriseRow.getByText('Delivery details', { exact: true }));
    expect(appriseRow.getByTestId('rehearsal-failure-guidance')).toHaveTextContent(
      'Check the Apprise service and its targets.',
    );
  });

  it('keeps a webhook named Email distinct from the mail server without settings access', async () => {
    const run = fixture();
    const mail = run.destinations[0];
    mail.name = 'Email';
    mail.firing = {
      status: 'failed',
      reason: 'delivery_failed',
      message: 'Check for the message before retrying.',
      attempts: 2,
      failureClass: 'rejected',
      diagnostic: 'SMTP 550',
    };
    run.destinations.push({
      ...mail,
      id: 'webhook:mail',
      firing: {
        ...mail.firing,
        attempts: 1,
        message: 'Check the error in Recent delivery activity.',
        diagnostic: 'HTTP 400',
      },
    });
    vi.mocked(NotificationsAPI.listRehearsals).mockResolvedValue([run]);
    render(() => <AlertDeliveryRehearsal destinationsAvailable={false} />);
    open();

    const [email, webhook] = await screen.findAllByRole('listitem', { name: 'Email' });
    expect(email).toHaveTextContent('Check for the message before retrying.');
    expect(webhook).toHaveTextContent('Check the destination URL, message format and size limit.');
    fireEvent.click(within(email).getByText('Delivery details'));
    fireEvent.click(within(webhook).getByText('Delivery details'));
    expect(email).toHaveTextContent('Check the sender, recipients and message size limit.');
    expect(email).not.toHaveTextContent('URL');
    expect(email).toHaveTextContent('SMTP 550');
    expect(webhook).toHaveTextContent('HTTP 400');
    expect(within(webhook).getAllByText(/Check the destination URL/)).toHaveLength(1);
    expect(screen.queryByText('Open settings')).toBeNull();
  });

  it.each(['firing', 'recovery'] as const)(
    'does not describe a refused %s retry as Not retried',
    async (phase) => {
      const run = fixture();
      const destination = run.destinations[0];
      if (phase === 'recovery') {
        run.recoveredAt = '2026-11-16T12:05:00Z';
        destination.firing = {
          status: 'passed',
          reason: 'accepted',
          message: 'Alert accepted.',
          attempts: 1,
        };
      }
      destination[phase] = {
        status: 'failed',
        reason: 'delivery_failed',
        message: 'Check for the message before retrying.',
        attempts: 2,
        failureClass: 'rejected',
      };
      vi.mocked(NotificationsAPI.listRehearsals).mockResolvedValue([run]);
      render(() => <AlertDeliveryRehearsal />);
      open();

      const row = within(await screen.findByRole('listitem', { name: 'Ops' }));
      expect(row.getByText('Rejected by destination')).toBeVisible();
      expect(row.getByText(/Check for the message before retrying/)).toBeVisible();
      fireEvent.click(row.getByText('Delivery details', { exact: true }));
      expect(row.getByText('2')).toBeVisible();
      expect(row.queryByTestId('rehearsal-not-retried')).toBeNull();
    },
  );

  it('shows collapsed failure count alongside In progress for active failing rehearsals', async () => {
    const activeRun = fixture();
    vi.mocked(NotificationsAPI.listRehearsals).mockResolvedValue([activeRun]);
    render(() => <AlertDeliveryRehearsal />);

    expect(await screen.findByTestId('rehearsal-summary-status')).toHaveTextContent('In progress');
    expect(screen.getByTestId('rehearsal-summary-failure')).toHaveTextContent('1 failed');
    open();
    expect(screen.queryByTestId('rehearsal-recovery-summary')).toBeNull();
  });

  it('resolves destination settings jump links and Disabled/Removed badges truthfully and stays fail-closed when unavailable', async () => {
    const onJump = vi.fn();
    const run = fixture();
    run.recoveredAt = '2026-11-16T12:05:00Z';
    run.destinations = [
      {
        id: 'webhook:wh-discord',
        name: 'Discord Ops',
        firing: {
          status: 'failed',
          reason: 'rejected',
          message: 'HTTP 400.',
          attempts: 1,
          failureClass: 'rejected',
        },
        recovery: {
          status: 'suppressed',
          reason: 'no_receipt',
          message: 'No firing receipt.',
          attempts: 0,
        },
      },
      {
        id: 'webhook:wh-ntfy',
        name: 'ntfy Backup',
        firing: {
          status: 'suppressed',
          reason: 'disabled',
          message: 'Destination is disabled.',
          attempts: 0,
        },
        recovery: {
          status: 'suppressed',
          reason: 'no_receipt',
          message: 'No firing receipt.',
          attempts: 0,
        },
      },
      {
        id: 'webhook:wh-deleted-email',
        name: 'Email',
        firing: {
          status: 'failed',
          reason: 'authentication',
          message: 'HTTP 401.',
          attempts: 1,
          failureClass: 'authentication',
        },
        recovery: {
          status: 'suppressed',
          reason: 'no_receipt',
          message: 'No firing receipt.',
          attempts: 0,
        },
      },
      {
        id: 'destination:email-hash',
        name: 'Email',
        firing: {
          status: 'failed',
          reason: 'tls',
          message: 'TLS handshake failed.',
          attempts: 1,
          failureClass: 'tls',
        },
        recovery: {
          status: 'suppressed',
          reason: 'no_receipt',
          message: 'No firing receipt.',
          attempts: 0,
        },
      },
      {
        id: 'destination:apprise-hash',
        name: 'Apprise',
        firing: {
          status: 'passed',
          reason: 'accepted',
          message: 'Alert accepted.',
          attempts: 1,
        },
        recovery: {
          status: 'passed',
          reason: 'accepted',
          message: 'Recovery accepted.',
          attempts: 1,
        },
      },
    ];
    vi.mocked(NotificationsAPI.listRehearsals).mockResolvedValue([run]);

    const webhooks = [
      {
        id: 'wh-discord',
        name: 'Discord Ops',
        url: 'https://discord.com/api/webhooks/1/a',
        method: 'POST',
        service: 'discord',
        enabled: true,
        headers: {},
      },
      {
        id: 'wh-ntfy',
        name: 'ntfy Backup',
        url: 'https://ntfy.sh/backup',
        method: 'POST',
        service: 'ntfy',
        enabled: false,
        headers: {},
      },
    ];

    render(() => (
      <AlertDeliveryRehearsal
        webhooks={webhooks}
        destinationsAvailable
        emailEnabled={false}
        appriseEnabled
        onJumpToDestination={onJump}
      />
    ));
    open();

    const discordRow = within(await screen.findByRole('listitem', { name: 'Discord Ops' }));
    expect(discordRow.queryByTestId('rehearsal-destination-state')).toBeNull();
    fireEvent.click(discordRow.getByRole('button', { name: 'Open settings for Discord Ops' }));
    expect(onJump).toHaveBeenCalledWith({
      type: 'webhook',
      sectionId: 'webhook-notifications',
      webhookId: 'wh-discord',
    });

    const ntfyRow = within(screen.getByRole('listitem', { name: 'ntfy Backup' }));
    expect(ntfyRow.getByTestId('rehearsal-destination-state')).toHaveTextContent('Disabled');
    fireEvent.click(ntfyRow.getByRole('button', { name: 'Open settings for ntfy Backup' }));
    expect(onJump).toHaveBeenCalledWith({
      type: 'webhook',
      sectionId: 'webhook-notifications',
      webhookId: 'wh-ntfy',
    });

    const emailNamedItems = screen.getAllByRole('listitem', { name: 'Email' });
    expect(emailNamedItems).toHaveLength(2);
    // Deleted webhook literally named "Email" must resolve as Removed, not the Email panel.
    const deletedWebhookRow = within(emailNamedItems[0]);
    expect(deletedWebhookRow.getByTestId('rehearsal-destination-state')).toHaveTextContent(
      'Removed',
    );
    expect(deletedWebhookRow.queryByTestId('rehearsal-jump-destination')).toBeNull();

    // Actual Email destination (hashed ID) resolves as Disabled and links to #email-notifications.
    const emailRow = within(emailNamedItems[1]);
    expect(emailRow.getByTestId('rehearsal-destination-state')).toHaveTextContent('Disabled');
    fireEvent.click(emailRow.getByRole('button', { name: 'Open settings for Email' }));
    expect(onJump).toHaveBeenCalledWith({
      type: 'email',
      sectionId: 'email-notifications',
    });

    // Healthy enabled Apprise omits Open settings and state badges.
    const appriseRow = within(screen.getByRole('listitem', { name: 'Apprise' }));
    expect(appriseRow.queryByTestId('rehearsal-destination-state')).toBeNull();
    expect(appriseRow.queryByTestId('rehearsal-jump-destination')).toBeNull();

    // Fail-closed when destinationsAvailable is false.
    cleanup();
    render(() => (
      <AlertDeliveryRehearsal
        webhooks={[]}
        destinationsAvailable={false}
        emailEnabled={false}
        appriseEnabled={false}
        onJumpToDestination={onJump}
      />
    ));
    open();
    await screen.findByRole('listitem', { name: 'Discord Ops' });
    expect(screen.queryByTestId('rehearsal-destination-state')).toBeNull();
    expect(screen.queryByTestId('rehearsal-jump-destination')).toBeNull();
  });

  it('surfaces 409 conflicts clearly and loads the active rehearsal instead of locking into an uncertain retry', async () => {
    const older = {
      ...fixture(),
      id: 'older-run',
      tags: ['old'],
      recoveredAt: '2026-11-16T11:00:00Z',
    };
    const otherActive = { ...fixture(), id: 'other-active-run', tags: ['oncall'] };
    vi.mocked(NotificationsAPI.listRehearsals)
      .mockResolvedValueOnce([older])
      .mockResolvedValueOnce([otherActive, older])
      .mockResolvedValueOnce([otherActive, older]);
    vi.mocked(NotificationsAPI.startRehearsal).mockRejectedValueOnce(
      Object.assign(new Error('finish the current delivery rehearsal before starting another'), {
        status: 409,
      }),
    );

    render(() => <AlertDeliveryRehearsal />);
    open();
    await waitFor(() =>
      expect(screen.getByRole('button', { name: 'Send rehearsal alert' })).toBeEnabled(),
    );

    fireEvent.click(screen.getByRole('button', { name: 'Send rehearsal alert' }));
    expect(await screen.findByRole('alert')).toHaveTextContent(
      'Finish the current delivery rehearsal before starting another.',
    );
    expect(await screen.findByText('oncall')).toBeInTheDocument();
    expect(
      screen.getByRole('button', { name: 'Send recovery and finish rehearsal' }),
    ).toBeEnabled();
    expect(screen.queryByRole('button', { name: 'Retry same rehearsal request' })).toBeNull();
    expect(screen.queryByRole('button', { name: 'Start over' })).toBeNull();

    fireEvent.click(screen.getByRole('button', { name: 'Refresh rehearsal' }));
    await waitFor(() => expect(screen.queryByRole('alert')).toBeNull());
  });

  it('keeps form inputs unlocked after deterministic 4xx start rejections and clears stale errors on edit', async () => {
    vi.mocked(NotificationsAPI.startRehearsal)
      .mockRejectedValueOnce(
        Object.assign(new Error('Choose a valid rehearsal ID, level and tags'), { status: 400 }),
      )
      .mockResolvedValueOnce(fixture());

    render(() => <AlertDeliveryRehearsal />);
    open();
    await waitFor(() =>
      expect(screen.getByRole('button', { name: 'Send rehearsal alert' })).toBeEnabled(),
    );

    const tagsInput = screen.getByLabelText(/Routing tags/);
    fireEvent.input(tagsInput, { target: { value: 'prod' } });
    fireEvent.click(screen.getByRole('button', { name: 'Send rehearsal alert' }));

    expect(await screen.findByRole('alert')).toHaveTextContent(
      'Choose a valid rehearsal ID, level and tags.',
    );
    expect(screen.getByRole('combobox', { name: 'Rehearsal severity' })).toBeEnabled();
    expect(tagsInput).toBeEnabled();
    expect(screen.getByRole('button', { name: 'Send rehearsal alert' })).toBeEnabled();
    expect(screen.queryByRole('button', { name: 'Retry same rehearsal request' })).toBeNull();

    const rejectedID = vi.mocked(NotificationsAPI.startRehearsal).mock.calls[0][0].id;
    fireEvent.input(tagsInput, { target: { value: 'staging' } });
    expect(screen.queryByRole('alert')).toBeNull();

    fireEvent.click(screen.getByRole('button', { name: 'Send rehearsal alert' }));
    expect(await screen.findByText('Receiver rejected the message.')).toBeInTheDocument();
    expect(vi.mocked(NotificationsAPI.startRehearsal).mock.calls[1][0].id).not.toBe(rejectedID);
  });

  it('lets operators Start over after an unconfirmed 503 start and clears stale retry state when Refresh finds another active run', async () => {
    vi.mocked(NotificationsAPI.startRehearsal)
      .mockRejectedValueOnce(Object.assign(new Error('Service unavailable'), { status: 503 }))
      .mockRejectedValueOnce(Object.assign(new Error('Timed out'), { status: 408 }));

    render(() => <AlertDeliveryRehearsal />);
    open();
    await waitFor(() =>
      expect(screen.getByRole('button', { name: 'Send rehearsal alert' })).toBeEnabled(),
    );

    fireEvent.click(screen.getByRole('button', { name: 'Send rehearsal alert' }));
    const retryBtn = await screen.findByRole('button', { name: 'Retry same rehearsal request' });
    const startOverBtn = screen.getByRole('button', { name: 'Start over' });
    const firstID = vi.mocked(NotificationsAPI.startRehearsal).mock.calls[0][0].id;
    expect(screen.getByLabelText(/Routing tags/)).toBeDisabled();

    fireEvent.click(startOverBtn);
    expect(screen.queryByRole('alert')).toBeNull();
    expect(screen.queryByRole('button', { name: 'Start over' })).toBeNull();
    expect(screen.getByLabelText(/Routing tags/)).toBeEnabled();
    expect(retryBtn).toHaveTextContent('Send rehearsal alert');

    fireEvent.click(screen.getByRole('button', { name: 'Send rehearsal alert' }));
    await screen.findByRole('button', { name: 'Retry same rehearsal request' });
    const secondID = vi.mocked(NotificationsAPI.startRehearsal).mock.calls[1][0].id;
    expect(secondID).not.toBe(firstID);

    const otherActive = { ...fixture(), id: 'another-operator-run', tags: ['peer-run'] };
    vi.mocked(NotificationsAPI.listRehearsals).mockResolvedValueOnce([otherActive]);
    fireEvent.click(screen.getByRole('button', { name: 'Refresh rehearsal' }));
    expect(await screen.findByText('peer-run')).toBeInTheDocument();
    expect(screen.queryByRole('alert')).toBeNull();
    expect(screen.queryByRole('button', { name: 'Retry same rehearsal request' })).toBeNull();
    expect(screen.queryByRole('button', { name: 'Start over' })).toBeNull();
  });

  it('shows definite 403 recovery rejections directly without marking evidence unavailable', async () => {
    const activeRun = fixture();
    vi.mocked(NotificationsAPI.listRehearsals).mockResolvedValue([activeRun]);
    vi.mocked(NotificationsAPI.recoverRehearsal).mockRejectedValueOnce(
      Object.assign(new Error('Missing settings:write permission'), { status: 403 }),
    );

    render(() => <AlertDeliveryRehearsal />);
    open();
    const finishBtn = await screen.findByRole('button', {
      name: 'Send recovery and finish rehearsal',
    });
    fireEvent.click(finishBtn);

    expect(await screen.findByRole('alert')).toHaveTextContent(
      'Missing settings:write permission.',
    );
    expect(screen.queryByText(/Current outcomes are unknown/)).toBeNull();
    expect(finishBtn).toBeEnabled();
  });
});
