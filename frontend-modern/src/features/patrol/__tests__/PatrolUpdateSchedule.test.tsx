import { cleanup, fireEvent, render, screen, waitFor } from '@solidjs/testing-library';
import { Route, Router } from '@solidjs/router';
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest';
import type { PatrolUpdatePlan, PatrolUpdateView } from '@/api/patrol';

const api = vi.hoisted(() => ({
  getPatrolUpdates: vi.fn(),
  installPatrolUpdatesNow: vi.fn(),
  savePatrolUpdates: vi.fn(),
  stopPatrolUpdates: vi.fn(),
  getPatrolRounds: vi.fn(),
}));
const upgrade = vi.hoisted(() => ({ hidden: false }));
const access = vi.hoisted(() => ({ sessionCanActOnPatrolActions: vi.fn() }));
vi.mock('@/api/patrol', () => api);
vi.mock('../patrolSessionAccess', () => access);
vi.mock('@/stores/sessionPresentationPolicy', async (original) => ({
  ...(await original<typeof import('@/stores/sessionPresentationPolicy')>()),
  presentationPolicyHidesUpgradePrompts: () => upgrade.hidden,
}));

import { PATROL_UPDATES_REFRESH_MS } from '../PatrolUpdateFields';
import { PatrolUpdateSchedule } from '../PatrolUpdateSchedule';

const plan: PatrolUpdatePlan = {
  days: ['sat', 'sun'],
  start_minute: 180,
  end_minute: 300,
  timezone: 'Europe/London',
  backup_days: 7,
  revision: 4,
};
const guest: PatrolUpdateView = { status: { waiting: 3, guest: true } };

describe('PatrolUpdateSchedule', () => {
  const show = (view: PatrolUpdateView) => {
    api.getPatrolUpdates.mockResolvedValue(view);
    render(() => (
      <Router>
        <Route path="*" component={() => <PatrolUpdateSchedule resourceId="lxc 1" />} />
      </Router>
    ));
    return screen.findByTestId('patrol-update-schedule');
  };

  beforeEach(() => {
    vi.resetAllMocks();
    upgrade.hidden = false;
    access.sessionCanActOnPatrolActions.mockReturnValue(true);
  });
  afterEach(cleanup);

  it('hands updates to Patrol with a safe default', async () => {
    api.savePatrolUpdates.mockResolvedValue({ ...guest, plan });
    expect(await show(guest)).toHaveTextContent('3 updates are waiting.');
    fireEvent.click(screen.getByRole('button', { name: 'Keep it updated' }));
    fireEvent.click(screen.getByRole('button', { name: 'Monday' }));
    fireEvent.change(screen.getByLabelText('Not after'), { target: { value: '06:30' } });
    fireEvent.click(screen.getByRole('button', { name: 'Save' }));

    await waitFor(() =>
      expect(api.savePatrolUpdates).toHaveBeenCalledWith(
        'lxc 1',
        {
          days: ['tue', 'wed', 'thu', 'fri', 'sat', 'sun'],
          start_minute: 180,
          end_minute: 390,
          timezone: Intl.DateTimeFormat().resolvedOptions().timeZone,
          backup_days: 7,
        },
        0,
      ),
    );
    expect(
      await screen.findByText(/every Saturday and Sunday between 03:00 and 05:00, with a backup/),
    ).toBeInTheDocument();
  });

  it('updates now, and then says that it is checking', async () => {
    const last_run = {
      at: '2026-12-22T03:10:00Z',
      state: 'installed' as const,
      summary: 'Installed 3 updates: a, b and c.',
    };
    api.installPatrolUpdatesNow.mockResolvedValue({
      status: { waiting: 0, guest: true },
      plan: { ...plan, last_run, watch: { from: last_run.at } },
    });
    const panel = await show({ ...guest, plan });
    fireEvent.click(screen.getByRole('button', { name: 'Update now' }));
    await waitFor(() => expect(api.installPatrolUpdatesNow).toHaveBeenCalledWith('lxc 1', 4));
    await waitFor(() =>
      expect(panel).toHaveTextContent('Patrol is checking that everything still works.'),
    );
    expect(screen.queryByRole('button', { name: 'Update now' })).not.toBeInTheDocument();
  });

  it.each([
    ['nothing waits', { status: { waiting: 0 }, plan }],
    ['it is about to', { status: { waiting: 3, due: true }, plan }],
    ['it stopped', { status: { waiting: 3 }, plan: { ...plan, stopped: true } }],
    ['it may not', { status: { waiting: 3, blocked: 'All actions are stopped.' }, plan }],
    ['there is no schedule', { status: { waiting: 3 } }],
  ])('does not offer to update now when %s', async (_, view) => {
    await show(view);
    expect(screen.queryByRole('button', { name: 'Update now' })).not.toBeInTheDocument();
  });

  it('does not offer a backup check where none could exist', async () => {
    await show({ status: { waiting: 1 } });
    fireEvent.click(screen.getByRole('button', { name: 'Keep it updated' }));
    expect(screen.queryByLabelText('Only with a backup from')).not.toBeInTheDocument();
  });

  it('says that it is installing, and when it is done', async () => {
    vi.useFakeTimers({ toFake: ['setInterval', 'clearInterval'] });
    const last_run = {
      at: '2026-12-22T03:10:00Z',
      state: 'installed' as const,
      summary: 'Installed 3 updates: a, b and c.',
    };
    const panel = await show({ status: { ...guest.status, installing: true }, plan });
    expect(panel).toHaveTextContent('Patrol is installing updates now.');
    expect(panel).not.toHaveTextContent('waiting');
    api.getPatrolUpdates.mockResolvedValue({
      status: { waiting: 0, guest: true },
      plan: { ...plan, last_run },
    });
    vi.advanceTimersByTime(PATROL_UPDATES_REFRESH_MS);
    await waitFor(() => expect(panel).toHaveTextContent('Installed 3 updates: a, b and c.'));
    // The checks beside it speak of the same updates.
    expect(api.getPatrolRounds).toHaveBeenCalledOnce();
    expect(panel).not.toHaveTextContent('installing updates now');
    vi.useRealTimers();
  });

  it('explains an APT hold without offering to install it', async () => {
    const card = await show({ status: { waiting: 0, kept_back: 1 }, plan });
    expect(card).toHaveTextContent('APT kept 1 update back.');
    expect(card).not.toHaveTextContent('No updates are waiting');
    expect(screen.queryByRole('button', { name: 'Update now' })).toBeNull();
  });

  it('counts only installable updates as waiting', async () => {
    const card = await show({ status: { waiting: 1, kept_back: 2 } });
    expect(card).toHaveTextContent('1 update is waiting. APT kept 2 updates back.');
  });

  it('does not call old package lists up to date', async () => {
    const card = await show({ status: { waiting: 0, stale_lists: true } });
    expect(card).toHaveTextContent("Pulse can't tell which updates are waiting");
    expect(card).not.toHaveTextContent('No updates are waiting');
  });

  it('limits an unconfirmed count to the local package lists', async () => {
    const card = await show({ status: { waiting: 0, local_lists: true } });
    expect(card).toHaveTextContent("Pulse can't tell when they were last refreshed.");
    expect(card).not.toHaveTextContent('No updates are waiting');
  });

  it('gives a missed check priority over an empty local list', async () => {
    const card = await show({
      status: { waiting: 0, local_lists: true, check_missed: true },
      plan,
    });
    expect(card).toHaveTextContent("Pulse can't tell which updates are waiting.");
    expect(card).not.toHaveTextContent('show no updates');
  });

  it('keeps at least one day', async () => {
    await show({ status: { waiting: 0 }, plan: { ...plan, days: ['sun'] } });
    fireEvent.click(screen.getByRole('button', { name: 'Change' }));
    const sunday = screen.getByRole('button', { name: 'Sunday' });
    fireEvent.click(sunday);
    expect(sunday).toHaveAttribute('aria-pressed', 'true');
  });

  it('says why it cannot, without offering a button', async () => {
    const card = await show({ status: { waiting: 0, gap: 'Install the Pulse agent inside it.' } });
    expect(card).toHaveTextContent('Install the Pulse agent inside it.');
    expect(screen.queryByRole('button')).not.toBeInTheDocument();
  });

  it('shows what Pro would do on the free plan', async () => {
    await show({ status: { waiting: 2, needs_pro: true } });
    expect(screen.getByRole('link', { name: /Get Pro/ })).toBeInTheDocument();
    expect(screen.queryByRole('button', { name: 'Keep it updated' })).not.toBeInTheDocument();
  });

  it('says that it needs Pro where upgrade buttons are hidden', async () => {
    upgrade.hidden = true;
    const card = await show({ status: { waiting: 2, needs_pro: true } });
    expect(card).toHaveTextContent('Installing updates on a schedule needs Pulse Pro.');
    expect(screen.queryByRole('button')).not.toBeInTheDocument();
  });

  it('refuses less than an hour before anything is sent', async () => {
    await show(guest);
    fireEvent.click(screen.getByRole('button', { name: 'Keep it updated' }));
    const notAfter = screen.getByLabelText<HTMLInputElement>('Not after');
    fireEvent.change(notAfter, { target: { value: '03:30' } });
    expect(screen.getByRole('alert')).toHaveTextContent('Give Patrol at least an hour.');
    expect(notAfter.validity.valid).toBe(false);
    fireEvent.change(notAfter, { target: { value: '01:00' } });
    expect(screen.queryByRole('alert')).not.toBeInTheDocument();
    expect(notAfter.validity.valid).toBe(true);
  });

  it('does not claim to install updates once Pro has ended', async () => {
    const card = await show({ status: { waiting: 2, needs_pro: true, due: true }, plan });
    expect(card).toHaveTextContent("Patrol isn't installing updates now");
    expect(card).not.toHaveTextContent('in a few minutes');
    expect(screen.getByRole('link', { name: /Get Pro/ })).toBeInTheDocument();
    expect(screen.getByRole('button', { name: 'Turn off' })).toBeInTheDocument();
  });

  it('keeps the hours without promising to install on a different machine', async () => {
    const card = await show({
      status: { waiting: 1, due: true, changed: true, blocked: 'This may be another machine.' },
      plan,
    });
    expect(card).toHaveTextContent('Patrol installs nothing here. This may be another machine.');
    expect(card).toHaveTextContent('every Saturday and Sunday between 03:00 and 05:00');
    expect(card).toHaveTextContent('1 update is waiting.');
    expect(card).not.toHaveTextContent('in a few minutes');
    expect(card).not.toHaveTextContent('Patrol installs updates');
    expect(screen.getByRole('button', { name: 'Carry on installing updates' })).toBeInTheDocument();
  });

  it('distinguishes a retry from an install while the window is open', async () => {
    const last_run = {
      at: new Date().toISOString(),
      state: 'skipped' as const,
      summary: 'Pulse has not seen a backup of this guest.',
    };
    const card = await show({ status: { waiting: 1, due: true }, plan: { ...plan, last_run } });
    expect(card).toHaveTextContent('Patrol tries again in a few minutes.');
    expect(card).toHaveTextContent(last_run.summary);
    expect(card).not.toHaveTextContent('Patrol installs it');
  });

  it('keeps the next step on a machine that can proceed', async () => {
    const card = await show({ status: { waiting: 1, due: true }, plan });
    expect(card).toHaveTextContent('Patrol installs it in a few minutes.');
  });

  it.each([
    [[], 'every day between 03:00 and 05:00'],
    [['sat', 'sun'], 'every Saturday and Sunday between'],
    [['mon', 'tue', 'thu', 'fri', 'sat', 'sun'], 'every day except Wednesday between'],
  ])('describes the days %j', async (days, text) => {
    expect(await show({ ...guest, plan: { ...plan, days } })).toHaveTextContent(text);
  });

  it('does not turn a lost result into a claim that the install failed', async () => {
    const summary = "Patrol can't tell whether the updates finished.";
    const card = await show({
      ...guest,
      plan: {
        ...plan,
        stopped: true,
        last_run: { at: new Date().toISOString(), state: 'failed', summary },
      },
    });
    expect(card).toHaveTextContent(summary);
    expect(card).not.toHaveTextContent(/failed/);
  });

  it('carries on after a failure only when asked', async () => {
    const stopped: PatrolUpdatePlan = {
      ...plan,
      stopped: true,
      last_run: { at: new Date().toISOString(), state: 'failed', summary: 'It did not start.' },
    };
    api.savePatrolUpdates.mockResolvedValue({ ...guest, plan });
    expect(await show({ ...guest, plan: stopped })).toHaveTextContent('It did not start.');
    fireEvent.click(screen.getByRole('button', { name: 'Carry on installing updates' }));
    await waitFor(() => expect(api.savePatrolUpdates.mock.calls[0]?.[2]).toBe(4));
    expect(api.savePatrolUpdates.mock.calls[0]?.[3]).toBe(true);
    await waitFor(() => expect(screen.queryByText(/It did not start/)).not.toBeInTheDocument());
  });

  it('starts at the first field and returns to the button that opened it', async () => {
    await show({ ...guest, plan });
    fireEvent.click(screen.getByRole('button', { name: 'Change' }));
    await waitFor(() =>
      expect(document.activeElement?.matches('form input, form select')).toBe(true),
    );
    fireEvent.click(screen.getByRole('button', { name: 'Cancel' }));
    await waitFor(() => expect(screen.getByRole('button', { name: 'Change' })).toHaveFocus());
  });

  it('turns off after a second click', async () => {
    api.stopPatrolUpdates.mockResolvedValue(undefined);
    await show({ ...guest, plan });
    fireEvent.click(screen.getByRole('button', { name: 'Turn off' }));
    expect(api.stopPatrolUpdates).not.toHaveBeenCalled();
    await waitFor(() => expect(screen.getByRole('button', { name: 'Keep' })).toHaveFocus());
    fireEvent.click(screen.getByRole('button', { name: 'Keep' }));
    await waitFor(() => expect(screen.getByRole('button', { name: 'Turn off' })).toHaveFocus());
    fireEvent.click(screen.getByRole('button', { name: 'Turn off' }));
    fireEvent.click(screen.getByRole('button', { name: 'Stop installing updates' }));
    await waitFor(() => expect(api.stopPatrolUpdates).toHaveBeenCalledWith('lxc 1'));
  });

  it('is only readable without the right to approve actions', async () => {
    access.sessionCanActOnPatrolActions.mockReturnValue(false);
    expect(await show({ ...guest, plan })).toHaveTextContent('every Saturday and Sunday');
    expect(screen.queryByRole('button')).not.toBeInTheDocument();
  });
});
