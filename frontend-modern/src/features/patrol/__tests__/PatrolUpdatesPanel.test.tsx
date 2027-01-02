import { cleanup, fireEvent, render, screen, waitFor, within } from '@solidjs/testing-library';
import { Route, Router } from '@solidjs/router';
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest';
import type { PatrolRounds, PatrolUpdatePlan, PatrolUpdateSubject } from '@/api/patrol';

const api = vi.hoisted(() => ({
  getPatrolUpdateSubjects: vi.fn(),
  installPatrolUpdatesNow: vi.fn(),
  savePatrolUpdates: vi.fn(),
  setPatrolStopped: vi.fn(),
  stopPatrolUpdates: vi.fn(),
}));
const upgrade = vi.hoisted(() => ({ hidden: false }));
const access = vi.hoisted(() => ({ canAct: true }));
const mocks = vi.hoisted(() => ({ rounds: null as unknown }));
vi.mock('@/api/patrol', () => api);
vi.mock('@/hooks/useResources', () => ({ useResources: () => ({ resources: () => [] }) }));
vi.mock('@/stores/patrolRounds', () => ({
  patrolRoundsStore: { rounds: () => mocks.rounds as PatrolRounds | null },
}));
vi.mock('../patrolSessionAccess', () => ({
  sessionCanActOnPatrolActions: () => access.canAct,
  sessionCanManagePatrolSettings: () => access.canAct,
}));
vi.mock('@/stores/sessionPresentationPolicy', async (original) => ({
  ...(await original<typeof import('@/stores/sessionPresentationPolicy')>()),
  presentationPolicyHidesUpgradePrompts: () => upgrade.hidden,
}));

vi.mock('@/stores/sessionSettingsCapabilities', async (original) => ({
  ...(await original<typeof import('@/stores/sessionSettingsCapabilities')>()),
  sessionCanReadInfrastructureSettings: () => true,
  sessionCanWriteOrgSettings: () => true,
}));

import { PATROL_UPDATES_REFRESH_MS } from '../PatrolUpdateFields';
import { PatrolUpdatesPanel } from '../PatrolUpdatesPanel';

const subject = (
  id: string,
  type: string,
  status: Partial<PatrolUpdateSubject['status']> = {},
  plan?: PatrolUpdatePlan,
): PatrolUpdateSubject => ({
  resource_id: id,
  name: id,
  type,
  status: { waiting: 0, ...status },
  ...(plan ? { plan } : {}),
});

const plan = (overrides: Partial<PatrolUpdatePlan> = {}): PatrolUpdatePlan => ({
  days: ['sun'],
  start_minute: 180,
  end_minute: 300,
  timezone: 'Europe/London',
  backup_days: 0,
  revision: 2,
  ...overrides,
});

const show = async (subjects: PatrolUpdateSubject[], path = '/patrol/protection') => {
  window.history.replaceState(null, '', path);
  api.getPatrolUpdateSubjects.mockResolvedValue({ subjects, stopped: false, untilRestart: false });
  render(() => (
    <Router>
      <Route path="*" component={PatrolUpdatesPanel} />
    </Router>
  ));
  return screen.findByTestId('patrol-updates');
};

describe('PatrolUpdatesPanel', () => {
  beforeEach(() => {
    vi.resetAllMocks();
    upgrade.hidden = false;
    access.canAct = true;
    mocks.rounds = null;
  });
  afterEach(cleanup);

  it('distinguishes identical hours in different time zones without opening an editor', async () => {
    const night = { start_minute: 1380, end_minute: 120 };
    await show([
      subject('ledger', 'vm', {}, plan({ ...night, timezone: 'America/New_York' })),
      subject('reports', 'vm', {}, plan({ ...night, timezone: 'Asia/Kolkata' })),
    ]);
    for (const zone of ['America/New_York', 'Asia/Kolkata']) {
      const hours = `every Sunday between 23:00 and 02:00 (${zone})`;
      const group = screen.getByRole('region', { name: `Updated ${hours}` });
      expect(within(group).getByRole('heading')).toHaveTextContent(hours);
      expect(within(group).getByRole('button', { name: `Change ${hours}` })).toBeVisible();
    }
    const change = () => screen.getByRole('button', { name: /^Change .*Kolkata/ });
    fireEvent.click(change());
    const form = screen.getByRole('form', { name: 'Keep these updated' });
    await waitFor(() => expect(form).toHaveFocus());
    expect(form).toHaveTextContent('For reports');
    expect(form).toHaveTextContent(/without asking again/);
    fireEvent.click(screen.getByRole('button', { name: 'Saturday' }));
    fireEvent.click(screen.getByRole('button', { name: 'Cancel' }));
    await waitFor(() => expect(change()).toHaveFocus());
    expect(api.savePatrolUpdates).not.toHaveBeenCalled();
  });

  it('shows a missing time zone to a viewer without assuming their local zone', async () => {
    access.canAct = false;
    const panel = await show([subject('db', 'vm', {}, plan({ timezone: '' }))]);
    expect(panel).toHaveTextContent('every Sunday between 03:00 and 05:00 (time zone unavailable)');
    expect(screen.queryByRole('button', { name: /^Change / })).toBeNull();
  });

  it('keeps the warning and the draft when a missing time zone is rejected', async () => {
    api.savePatrolUpdates.mockRejectedValueOnce(new Error("Pulse doesn't know that time zone."));
    await show([subject('db', 'vm', {}, plan({ timezone: '' }))]);
    fireEvent.click(screen.getByRole('button', { name: /^Change every Sunday/ }));
    const form = screen.getByRole('form', { name: 'Keep these updated' });
    expect(form).toHaveTextContent(
      'Time zone unavailable. Services can restart briefly while an update installs. If one fails, Patrol stops and tells you.',
    );
    fireEvent.click(screen.getByRole('button', { name: 'Saturday' }));
    fireEvent.click(screen.getByRole('button', { name: 'Save' }));
    await waitFor(() =>
      expect(api.savePatrolUpdates).toHaveBeenCalledWith(
        'db',
        expect.objectContaining({ timezone: '', days: ['sat', 'sun'] }),
        2,
      ),
    );
    expect(await screen.findByRole('alert')).toHaveTextContent(
      "db: Pulse doesn't know that time zone.",
    );
    expect(form).toHaveTextContent('Time zone unavailable.');
    expect(within(form).getByRole('button', { name: 'Saturday' })).toHaveAttribute(
      'aria-pressed',
      'true',
    );
  });

  it.each([
    { reason: 'failure', changed: false, stopped: true },
    { reason: 'replacement', changed: true, stopped: false },
  ])(
    'keeps explicit consent after a $reason separate from saving a schedule',
    async ({ changed, stopped }) => {
      await show([subject('db', 'vm', { changed }, plan({ stopped }))]);
      fireEvent.click(screen.getByRole('button', { name: /^Change every Sunday/ }));
      expect(screen.getByRole('form', { name: 'Keep these updated' })).toHaveTextContent(
        'Stopped updates still require Carry on.',
      );
      fireEvent.click(screen.getByRole('button', { name: 'Cancel' }));
      expect(screen.getByRole('button', { name: 'Carry on updating db' })).toBeVisible();
      expect(api.savePatrolUpdates).not.toHaveBeenCalled();
    },
  );

  it('keeps a temporary stop visible while choosing automatic updates', async () => {
    const subjects = [subject('db', 'vm', { guest: true })];
    api.getPatrolUpdateSubjects.mockResolvedValueOnce({
      subjects,
      stopped: true,
      untilRestart: true,
    });
    const panel = await show(subjects);
    expect(within(panel).getByRole('heading', { name: 'Automatic updates' })).toBeVisible();
    const choose = () => screen.getByRole('button', { name: 'Choose what to keep updated' });
    fireEvent.click(choose());
    expect(panel).toHaveTextContent('All changes are stopped.');
    expect(panel).toHaveTextContent('it ends when Pulse restarts.');
    expect(panel).toHaveTextContent('Saving does not lift the stop.');
    expect(screen.queryByRole('button', { name: 'Allow changes again' })).toBeNull();
    expect(choose()).toBeDisabled();
    fireEvent.click(screen.getByRole('checkbox', { name: 'db' }));
    expect(screen.getByRole('combobox', { name: 'Only with a backup from' })).toHaveValue('7');
    fireEvent.click(screen.getByRole('button', { name: 'Cancel' }));
    await waitFor(() => expect(choose()).toHaveFocus());
    expect(screen.getByRole('button', { name: 'Allow changes again' })).toBeVisible();
    expect(api.setPatrolStopped).not.toHaveBeenCalled();
    expect(api.savePatrolUpdates).not.toHaveBeenCalled();
  });

  it('counts updates APT kept back on machines without schedules', async () => {
    const panel = await show([
      subject('nas', 'agent', { kept_back: 1 }),
      subject('db', 'vm', { kept_back: 2 }),
    ]);
    expect(panel).toHaveTextContent('APT kept 3 updates back.');
    expect(panel).not.toHaveTextContent('No updates are waiting');
    fireEvent.click(screen.getByRole('button', { name: 'Choose what to keep updated' }));
    expect(screen.getByRole('checkbox', { name: /nas.*1 kept back/ })).toBeInTheDocument();
  });

  it('keeps held updates separate on schedules too', async () => {
    const panel = await show([
      subject('nas', 'agent', { kept_back: 1 }, plan()),
      subject('db', 'vm', { waiting: 1, kept_back: 2 }, plan()),
    ]);
    expect(panel).toHaveTextContent('APT kept 1 update back.');
    expect(panel).toHaveTextContent(
      '1 update waiting for the next window. APT kept 2 updates back.',
    );
    expect(panel).not.toHaveTextContent('No updates waiting');
    expect(screen.queryByRole('button', { name: 'Update nas now' })).toBeNull();
  });

  it('says that it could not read the schedules, and reads them again', async () => {
    api.getPatrolUpdateSubjects.mockRejectedValueOnce(
      Object.assign(new Error('boom'), { status: 500 }),
    );
    render(() => (
      <Router>
        <Route path="*" component={PatrolUpdatesPanel} />
      </Router>
    ));
    expect(await screen.findByRole('alert')).toHaveTextContent('could not load what Patrol keeps');
    api.getPatrolUpdateSubjects.mockResolvedValue({
      subjects: [subject('nas', 'agent', {}, plan())],
      stopped: false,
      untilRestart: false,
    });
    fireEvent.click(screen.getByRole('button', { name: 'Try again' }));
    await screen.findByTestId('patrol-updates');
    expect(screen.queryByRole('alert')).not.toBeInTheDocument();
  });

  it('stays hidden for someone who may not read the schedules', async () => {
    api.getPatrolUpdateSubjects.mockRejectedValue(
      Object.assign(new Error('forbidden'), { status: 403 }),
    );
    render(() => (
      <Router>
        <Route path="*" component={PatrolUpdatesPanel} />
      </Router>
    ));
    await waitFor(() => expect(api.getPatrolUpdateSubjects).toHaveBeenCalled());
    await Promise.resolve();
    expect(screen.queryByRole('alert')).not.toBeInTheDocument();
  });

  it('updates one of them now', async () => {
    api.installPatrolUpdatesNow.mockResolvedValue({ status: { waiting: 2, due: true } });
    await show([
      subject('pihole', 'system-container', { waiting: 2 }, plan()),
      subject('nas', 'agent', {}, plan()),
    ]);
    expect(screen.getAllByRole('button', { name: /^Update .* now$/ })).toHaveLength(1);
    fireEvent.click(screen.getByRole('button', { name: 'Update pihole now' }));
    await waitFor(() => expect(api.installPatrolUpdatesNow).toHaveBeenCalledWith('pihole', 2));
  });

  it('updates many now, after saying how', async () => {
    api.installPatrolUpdatesNow.mockResolvedValue({ status: { waiting: 1, due: true } });
    await show([
      subject('pihole', 'system-container', { waiting: 2 }, plan()),
      subject('zigbee', 'system-container', { waiting: 1 }, plan({ revision: 5 })),
      subject('nas', 'agent', {}, plan()),
    ]);
    fireEvent.click(screen.getByRole('button', { name: 'Update 2 now' }));
    expect(api.installPatrolUpdatesNow).not.toHaveBeenCalled();
    expect(screen.getByText(/one at a time/, { selector: 'p.text-sm.text-muted:not(.max-w-3xl)' }));
    fireEvent.click(screen.getByRole('button', { name: 'Update 2 now' }));
    await waitFor(() => expect(api.installPatrolUpdatesNow).toHaveBeenCalledTimes(2));
    expect(api.installPatrolUpdatesNow).toHaveBeenLastCalledWith('zigbee', 5);
  });

  it('offers the fix next to a schedule that cannot run', async () => {
    await show([
      subject('pve', 'agent', { gap: 'No agent here.', fix: 'agent' }, plan()),
      subject(
        'nas',
        'agent',
        {},
        plan({
          last_run: {
            at: '2026-12-22T03:10:00Z',
            state: 'installed',
            summary: 'Installed 2 updates: a and b.',
          },
        }),
      ),
    ]);
    expect(screen.getByRole('link', { name: 'Install the agent' })).toBeInTheDocument();
    expect(screen.getByText(/Last time, .*: Installed 2 updates: a and b\./)).toBeInTheDocument();
  });

  it('names a container that is being replaced, and asks for nobody', async () => {
    const gap = 'Pulse is waiting for it to report again.';
    const panel = await show([subject('radarr', 'app-container', { gap, passing: true }, plan())]);
    expect(panel).toHaveTextContent(`radarr: ${gap}`);
    expect(screen.queryByLabelText('Needs you')).toBeNull();
  });

  it('says which machine is being updated right now', async () => {
    const panel = await show([
      subject('nas', 'agent', { waiting: 3, installing: true, gap: 'No information.' }, plan()),
    ]);
    expect(panel).toHaveTextContent('Patrol is installing updates now.');
    expect(panel).not.toHaveTextContent('No information.');
  });

  it('says that something waits for another, not why it was skipped before', async () => {
    const skipped = {
      at: '2026-12-22T03:10:00Z',
      state: 'skipped' as const,
      summary: 'Went wrong.',
    };
    const panel = await show([
      subject(
        'nas',
        'agent',
        { waiting: 3, due: true },
        plan({ last_run: skipped, progress: { waited: true } }),
      ),
    ]);
    expect(panel).toHaveTextContent(
      '3 updates waiting. Something else gets the same updates first.',
    );
    expect(panel).not.toHaveTextContent('Went wrong.');
    expect(panel).not.toHaveTextContent('tries again');
  });

  it('does not promise an install or retry while changes are blocked', async () => {
    const skipped = { at: '2026-12-22T03:10:00Z', state: 'skipped' as const, summary: 'Stopped.' };
    const panel = await show([
      subject('web', 'agent', { waiting: 1, due: true, needs_pro: true }, plan()),
      subject(
        'db',
        'vm',
        { waiting: 2, due: true, blocked: 'Somebody stopped all changes.' },
        plan({ last_run: skipped }),
      ),
    ]);
    expect(panel).toHaveTextContent('1 update waiting.');
    expect(panel).toHaveTextContent('2 updates waiting.');
    expect(panel).not.toHaveTextContent('in a few minutes');
    expect(panel).not.toHaveTextContent('next window');
  });

  it('does not speak of the next window while this one is open', async () => {
    const skipped = { at: '2026-12-22T03:10:00Z', state: 'skipped' as const, summary: 'Busy.' };
    const panel = await show([
      subject('nas', 'agent', { waiting: 3, due: true }, plan({ last_run: skipped })),
      subject('web', 'agent', { waiting: 2, due: true }, plan()),
      subject('db', 'agent', { waiting: 1 }, plan()),
    ]);
    expect(panel).toHaveTextContent('3 updates waiting. Patrol tries again in a few minutes.');
    expect(panel).toHaveTextContent('2 updates waiting. Patrol installs them in a few minutes.');
    expect(panel).toHaveTextContent('1 update waiting for the next window.');
  });

  it('does not call a group current when one member has stale lists', async () => {
    const panel = await show([
      subject('host', 'agent', { stale_lists: true }),
      subject('db', 'vm', { local_lists: true }),
      subject('plex', 'app-container'),
    ]);
    expect(panel).toHaveTextContent('Some package lists are missing or old.');
    expect(panel).not.toHaveTextContent('No updates are waiting');
  });

  it('limits a passive count to the lists on disk', async () => {
    const panel = await show([subject('host', 'agent', { local_lists: true })]);
    expect(panel).toHaveTextContent('local package lists');
    expect(panel).not.toHaveTextContent('No updates are waiting');
  });

  it('shows a missed scheduled check without promising that nothing waits', async () => {
    const panel = await show([subject('host', 'agent', { check_missed: true }, plan())]);
    expect(panel).toHaveTextContent("Pulse can't tell which updates are waiting.");
    expect(panel).not.toHaveTextContent('No updates waiting');
  });

  it('hands a whole group to Patrol at once, and asks for backups only where there can be one', async () => {
    api.savePatrolUpdates.mockResolvedValue({});
    const panel = await show([
      subject('pihole', 'system-container', { waiting: 3, guest: true }),
      subject('plex', 'system-container', { waiting: 1, guest: true }),
      subject('traefik', 'app-container'),
      subject('windows', 'vm', { gap: 'Install the Pulse agent inside it.', guest: true }),
    ]);
    expect(panel).toHaveTextContent('4 updates waiting on 2 unscheduled resources.');
    expect(panel).toHaveTextContent('Install the Pulse agent inside it.windows');

    fireEvent.click(screen.getByRole('button', { name: 'Choose what to keep updated' }));
    expect(screen.queryByRole('checkbox', { name: /windows/ })).toBeNull();
    fireEvent.click(screen.getByRole('button', { name: 'Choose all 2 LXC containers' }));
    fireEvent.click(screen.getByRole('checkbox', { name: 'traefik' }));
    fireEvent.click(screen.getByRole('button', { name: 'Keep 3 things updated' }));

    await waitFor(() => expect(api.savePatrolUpdates).toHaveBeenCalledTimes(3));
    expect(
      api.savePatrolUpdates.mock.calls.map(([id, schedule, revision]) => [
        id,
        schedule.backup_days,
        revision,
      ]),
    ).toEqual([
      ['pihole', 7, 0],
      ['plex', 7, 0],
      ['traefik', 0, 0],
    ]);
    await waitFor(() => expect(api.getPatrolUpdateSubjects).toHaveBeenCalledTimes(2));
  });

  it('stops all changes after saying what that means, and allows them again', async () => {
    const subjects = [subject('pihole', 'vm', { waiting: 2, due: true }, plan())];
    const panel = await show(subjects);
    expect(panel).toHaveTextContent('Patrol installs them in a few minutes.');
    fireEvent.click(await screen.findByRole('button', { name: 'Stop all changes' }));
    expect(screen.getByText(/carries out no action, for anyone/)).toBeInTheDocument();
    expect(api.setPatrolStopped).not.toHaveBeenCalled();
    const cancel = screen.getByRole('button', { name: 'Cancel' });
    await waitFor(() => expect(cancel).toHaveFocus());
    expect(cancel).toHaveAccessibleDescription(/carries out no action, for anyone/);
    fireEvent.click(cancel);
    await waitFor(() =>
      expect(screen.getByRole('button', { name: 'Stop all changes' })).toHaveFocus(),
    );
    fireEvent.click(screen.getByRole('button', { name: 'Stop all changes' }));

    api.getPatrolUpdateSubjects.mockResolvedValue({ subjects, stopped: true, untilRestart: false });
    fireEvent.click(screen.getByRole('button', { name: 'Stop all changes' }));
    const allow = await screen.findByRole('button', { name: 'Allow changes again' });
    expect(api.setPatrolStopped).toHaveBeenLastCalledWith(true);
    expect(screen.queryByRole('button', { name: /Update .*now/ })).toBeNull();
    expect(panel).toHaveTextContent('2 updates waiting.');
    expect(panel).not.toHaveTextContent('in a few minutes');

    api.getPatrolUpdateSubjects.mockResolvedValue({
      subjects,
      stopped: false,
      untilRestart: false,
    });
    fireEvent.click(allow);
    expect(await screen.findByRole('button', { name: 'Stop all changes' })).toBeInTheDocument();
    expect(api.setPatrolStopped).toHaveBeenLastCalledWith(false);
    expect(panel).toHaveTextContent('Patrol installs them in a few minutes.');
  });

  it('can be allowed again when nothing is listed, and says when a restart ends the stop', async () => {
    api.getPatrolUpdateSubjects.mockResolvedValue({
      subjects: [],
      stopped: true,
      untilRestart: true,
    });
    render(() => (
      <Router>
        <Route path="*" component={PatrolUpdatesPanel} />
      </Router>
    ));
    expect(await screen.findByRole('button', { name: 'Allow changes again' })).toBeInTheDocument();
    expect(screen.getByText(/it ends when Pulse restarts/)).toBeInTheDocument();
  });

  it('saves the rest when one of them fails, and names it', async () => {
    api.savePatrolUpdates.mockImplementation(async (id: string) => {
      if (id === 'one') throw new Error('Pulse no longer sees this.');
    });
    await show([subject('one', 'agent'), subject('two', 'agent')]);
    fireEvent.click(screen.getByRole('button', { name: 'Choose what to keep updated' }));
    fireEvent.click(screen.getByRole('button', { name: 'Choose all 2 Machines' }));
    fireEvent.click(screen.getByRole('button', { name: 'Keep 2 things updated' }));
    expect(await screen.findByRole('alert')).toHaveTextContent('one: Pulse no longer sees this.');
    expect(api.savePatrolUpdates).toHaveBeenCalledTimes(2);
  });

  it('lists what shares a schedule together and changes it together', async () => {
    api.savePatrolUpdates.mockResolvedValue({});
    await show([
      subject('a', 'agent', {}, plan()),
      subject('b', 'agent', {}, plan({ revision: 5 })),
      subject('c', 'agent', {}, plan({ days: [], stopped: true })),
    ]);
    const sunday = screen.getByRole('region', { name: /every Sunday between 03:00 and 05:00/ });
    expect(within(sunday).getAllByRole('listitem')).toHaveLength(2);
    expect(screen.getByText(/Patrol stopped installing updates here/)).toBeInTheDocument();

    fireEvent.click(within(sunday).getByRole('button', { name: /^Change every Sunday/ }));
    fireEvent.click(screen.getByRole('button', { name: 'Saturday' }));
    fireEvent.click(screen.getByRole('button', { name: 'Save' }));
    await waitFor(() => expect(api.savePatrolUpdates).toHaveBeenCalledTimes(2));
    expect(api.savePatrolUpdates).toHaveBeenCalledWith(
      'b',
      expect.objectContaining({ days: ['sat', 'sun'], timezone: 'Europe/London' }),
      5,
    );
  });

  it('carries on after a failure, or on another machine, once somebody says so', async () => {
    api.savePatrolUpdates.mockResolvedValue({ status: {} });
    await show([
      subject('a', 'app-container', {}, plan({ stopped: true, revision: 3 })),
      subject('b', 'vm', { changed: true, blocked: 'This may be another machine.' }, plan()),
      subject('c', 'vm', {}, plan()),
    ]);
    expect(
      screen.getByText(/Patrol installs nothing here\. This may be another machine\./),
    ).toBeInTheDocument();
    expect(screen.getAllByRole('button', { name: /^Carry on updating/ })).toHaveLength(2);
    fireEvent.click(screen.getByRole('button', { name: 'Carry on updating a' }));
    await waitFor(() =>
      expect(api.savePatrolUpdates).toHaveBeenCalledWith(
        'a',
        expect.objectContaining({ days: ['sun'], start_minute: 180 }),
        3,
        true,
      ),
    );
  });

  it('lets someone choose what is updated first', async () => {
    api.savePatrolUpdates.mockResolvedValue({});
    await show([
      subject('a', 'agent', {}, plan({ first: true })),
      subject('b', 'agent', {}, plan()),
      subject('c', 'agent', {}, plan({ days: [] })),
    ]);
    expect(screen.getByRole('heading', { name: /a goes first/ })).toBeInTheDocument();
    fireEvent.click(screen.getByRole('button', { name: /^Change every Sunday/ }));
    const first = screen.getByRole('combobox', { name: 'Update first' });
    expect(first).toHaveValue('a');
    fireEvent.change(first, { target: { value: 'b' } });
    fireEvent.click(screen.getByRole('button', { name: 'Save' }));
    await waitFor(() => expect(api.savePatrolUpdates).toHaveBeenCalledTimes(2));
    expect(
      api.savePatrolUpdates.mock.calls.map(([id, schedule, , carryOn]) => [
        id,
        schedule.first,
        carryOn,
      ]),
    ).toEqual([
      ['a', false, undefined],
      ['b', true, undefined],
    ]);
  });

  it('points only at the one that failed, not at those it holds back', async () => {
    const summary = 'Not installed, because some of the same updates went wrong on a.';
    const last_run = { at: new Date().toISOString(), state: 'skipped' as const, summary };
    await show([
      subject('b', 'agent', {}, plan({ last_run, held: { since: '', summary, by_other: true } })),
      subject('c', 'agent', {}, plan({ last_run, held: { since: '', summary } })),
    ]);
    expect(screen.getAllByLabelText('Needs you')).toHaveLength(1);
    expect(screen.getAllByLabelText('Fine')).toHaveLength(1);
  });

  it('asks before it stops updating something', async () => {
    api.stopPatrolUpdates.mockResolvedValue(undefined);
    await show([subject('a', 'agent', {}, plan())]);
    fireEvent.click(screen.getByRole('button', { name: 'Turn off updates for a' }));
    expect(api.stopPatrolUpdates).not.toHaveBeenCalled();
    const keep = screen.getByRole('button', { name: 'Keep updating a' });
    await waitFor(() => expect(keep).toHaveFocus());
    fireEvent.click(keep);
    const turnOff = screen.getByRole('button', { name: 'Turn off updates for a' });
    await waitFor(() => expect(turnOff).toHaveFocus());
    fireEvent.click(turnOff);
    fireEvent.click(screen.getByRole('button', { name: 'Stop updating it' }));
    await waitFor(() => expect(api.stopPatrolUpdates).toHaveBeenCalledWith('a'));
  });

  it('opens the missing systems from Overview without choosing anything to install', async () => {
    const hosts = Array.from({ length: 8 }, (_, i) =>
      subject(`web-${i + 1}`, 'agent', { gap: 'Checks are off.', fix: 'update_checks' }),
    );
    const panel = await show(
      [subject('db', 'agent', { waiting: 2 }), ...hosts],
      '/patrol/protection#update-gaps',
    );
    const summary = within(panel).getByText("8 things Patrol can't update yet");
    expect(summary.closest('details')).toHaveAttribute('open');
    expect(summary).toHaveFocus();
    expect(screen.getByText(hosts.map((host) => host.name).join(', '))).toBeVisible();
    expect(screen.getByRole('button', { name: 'Turn on update checks' })).toBeVisible();
    expect(screen.queryByRole('dialog')).toBeNull();
    expect(screen.queryByRole('checkbox')).toBeNull();
  });

  it('returns to the instructions tab if the missing coverage has cleared', async () => {
    const tab = document.body.appendChild(document.createElement('button'));
    tab.id = 'patrol-protection-tab';
    try {
      await show([subject('db', 'agent')], '/patrol/protection#update-gaps');
      expect(tab).toHaveFocus();
      expect(screen.queryByText(/Patrol can't update yet/)).toBeNull();
      expect(screen.queryByRole('dialog')).toBeNull();
    } finally {
      tab.remove();
    }
  });

  it('does not move focus or scroll after someone moves on during a slow read', async () => {
    const original = HTMLElement.prototype.scrollIntoView;
    const scroll = vi.fn();
    HTMLElement.prototype.scrollIntoView = scroll;
    const other = document.body.appendChild(document.createElement('button'));
    try {
      let finish!: () => void;
      const pending = new Promise<void>((resolve) => (finish = resolve));
      api.getPatrolUpdateSubjects.mockImplementationOnce(async () => {
        await pending;
        return { subjects: [subject('db', 'agent'), subject('web', 'vm', { gap: 'Offline.' })] };
      });
      const loaded = show([], '/patrol/protection#update-gaps');
      await waitFor(() => expect(api.getPatrolUpdateSubjects).toHaveBeenCalledOnce());
      fireEvent.pointerDown(other);
      other.focus();
      finish();
      await loaded;
      expect(screen.getByText('web')).toBeVisible();
      expect(other).toHaveFocus();
      expect(scroll).not.toHaveBeenCalled();
    } finally {
      other.remove();
      HTMLElement.prototype.scrollIntoView = original;
    }
  });

  it('keeps a normal visit compact and puts every name under the right reason', async () => {
    const hosts = Array.from({ length: 8 }, (_, i) =>
      subject(`web-${i + 1}`, 'vm', { gap: 'No agent.', fix: 'agent' }),
    );
    await show([...hosts, subject('db', 'agent'), subject('nas', 'agent', { gap: 'Offline.' })]);
    const summary = screen.getByText("9 things Patrol can't update yet");
    expect(summary.closest('details')).not.toHaveAttribute('open');
    fireEvent.click(summary);
    const more = screen.getByText(/web-1, .*web-6 and 2 more/);
    fireEvent.click(more);
    const group = more.closest('li')!;
    expect(within(group).getByText('web-7, web-8')).toBeVisible();
    expect(group).toHaveTextContent('No agent.');
    expect(group).not.toHaveTextContent('nas');
    expect(screen.getByText('nas').closest('li')).toHaveTextContent('Offline.');
  });

  it('does not offer one host’s command setup for a different host with the same reason', async () => {
    const guest = (name: string, host?: string) =>
      subject(name, 'system-container', {
        gap: 'Commands are off.',
        fix: 'commands',
        fix_host_id: host,
      });
    await show([guest('one', 'a'), guest('two', 'b'), guest('three', 'a'), guest('four')]);
    expect(screen.getByText("4 things Patrol can't update yet").closest('details')).toHaveAttribute(
      'open',
    );
    expect(screen.getAllByText('Commands are off.')).toHaveLength(3);
    expect(screen.getByText('one, three')).toBeVisible();
    expect(screen.getByText('two')).toBeVisible();
    expect(screen.getByText('four')).toBeVisible();
  });

  it('lands on the scheduled reason when there is no separate list', async () => {
    await show(
      [
        subject('nas', 'agent', {}, plan()),
        subject('web', 'agent', { gap: 'No agent.', fix: 'agent' }, plan()),
      ],
      '/patrol/protection#update-gaps',
    );
    expect(screen.getByText('No agent.').closest('p')).toHaveFocus();
    expect(screen.queryByText(/Patrol can't update yet/)).toBeNull();
    expect(screen.getAllByRole('link', { name: 'Install the agent' })).toHaveLength(1);
  });

  it('keeps a closed group closed and leaves focus alone when schedules refresh', async () => {
    vi.useFakeTimers({ toFake: ['setInterval', 'clearInterval'] });
    try {
      const subjects = [
        subject('db', 'agent', {}, plan()),
        subject('spare', 'agent'),
        subject('web', 'vm', { gap: 'Offline.' }),
      ];
      await show(subjects, '/patrol/protection#update-gaps');
      const summary = screen.getByText("1 thing Patrol can't update yet");
      expect(summary.closest('details')).toHaveAttribute('open');
      fireEvent.click(summary);
      const add = screen.getByRole('button', { name: 'Keep more updated' });
      add.focus();
      api.getPatrolUpdateSubjects.mockResolvedValue({
        subjects: [...subjects, subject('nas', 'vm', { gap: 'No agent.' })],
        stopped: false,
      });
      vi.advanceTimersByTime(PATROL_UPDATES_REFRESH_MS);
      await screen.findByText("2 things Patrol can't update yet");
      expect(summary.closest('details')).not.toHaveAttribute('open');
      expect(add).toHaveFocus();
    } finally {
      vi.useRealTimers();
    }
  });

  it('comes from waiting security updates with those chosen', async () => {
    mocks.rounds = {
      checks: [],
      resources: [
        { resource_id: 'pihole', issues: [{ id: 'security_updates' }] },
        { resource_id: 'plex', issues: [{ id: 'backup' }] },
      ],
    };
    const otherControl = document.body.appendChild(document.createElement('button'));
    try {
      otherControl.focus();
      await show(
        [subject('pihole', 'system-container'), subject('plex', 'system-container')],
        '/patrol/protection?keep-updated=security_updates',
      );
      expect(await screen.findByRole('checkbox', { name: 'pihole' })).toBeChecked();
      expect(screen.getByRole('checkbox', { name: 'plex' })).not.toBeChecked();
      expect(otherControl).toHaveFocus();
    } finally {
      otherControl.remove();
    }
  });

  it('says what waits and leads to Pro without it', async () => {
    await show([subject('a', 'agent', { waiting: 2, needs_pro: true })]);
    expect(screen.getByRole('link', { name: 'Get Pro to turn this on' })).toBeInTheDocument();
    expect(screen.queryByRole('button', { name: 'Choose what to keep updated' })).toBeNull();
  });

  it('still says that it needs Pro where upgrade buttons are hidden', async () => {
    upgrade.hidden = true;
    const panel = await show([subject('a', 'agent', { needs_pro: true })]);
    expect(panel).toHaveTextContent('Installing updates on a schedule needs Pulse Pro.');
    expect(screen.queryByRole('link', { name: 'Get Pro to turn this on' })).toBeNull();
  });

  it('keeps what could not be saved chosen', async () => {
    api.savePatrolUpdates.mockImplementation(async (id: string) => {
      if (id === 'plex') throw new Error('Pulse is busy.');
      return { status: { waiting: 0 } };
    });
    await show([
      subject('pihole', 'system-container'),
      subject('plex', 'system-container'),
      subject('nas', 'agent'),
    ]);
    fireEvent.click(screen.getByRole('button', { name: 'Choose what to keep updated' }));
    fireEvent.click(screen.getByRole('checkbox', { name: 'pihole' }));
    fireEvent.click(screen.getByRole('checkbox', { name: 'plex' }));
    fireEvent.click(screen.getByRole('button', { name: 'Keep 2 things updated' }));
    expect(await screen.findByText('plex: Pulse is busy.')).toBeInTheDocument();
    expect(screen.getByRole('checkbox', { name: 'plex' })).toBeChecked();
    expect(screen.getByRole('checkbox', { name: 'pihole' })).not.toBeChecked();
    expect(screen.getByRole('checkbox', { name: 'nas' })).not.toBeChecked();
  });

  it('keeps the setup button, and its focus, when a reload brings nothing new', async () => {
    const subjects = [
      subject('nas', 'agent', { gap: 'Checks are off.', fix: 'update_checks' }, plan()),
      subject('web', 'agent', { gap: 'Checks are off.', fix: 'update_checks' }),
    ];
    await show(subjects);
    api.getPatrolUpdateSubjects.mockImplementation(async () => ({
      subjects: structuredClone(subjects),
      stopped: false,
    }));
    const buttons = screen.getAllByRole('button', { name: 'Turn on update checks' });
    expect(buttons).toHaveLength(2);
    for (const button of buttons) {
      api.getPatrolUpdateSubjects.mockClear();
      button.focus();
      fireEvent.click(button);
      const dialog = await screen.findByRole('dialog', { name: 'Turn on update checks' });
      fireEvent.click(within(dialog).getByRole('button', { name: 'Close' }));
      await waitFor(() => expect(api.getPatrolUpdateSubjects).toHaveBeenCalledOnce());
      await new Promise((resolve) => setTimeout(resolve, 20));
      expect(button).toBeInTheDocument();
      expect(button).toHaveFocus();
    }
  });

  it('leaves an open setup dialog alone when it refreshes', async () => {
    vi.useFakeTimers({ toFake: ['setInterval', 'clearInterval'] });
    try {
      const subjects = [
        subject('nas', 'agent', { gap: 'Checks are off.', fix: 'update_checks' }, plan()),
      ];
      await show(subjects);
      fireEvent.click(screen.getByRole('button', { name: 'Turn on update checks' }));
      const dialog = await screen.findByRole('dialog', { name: 'Turn on update checks' });
      api.getPatrolUpdateSubjects.mockClear();
      api.getPatrolUpdateSubjects.mockImplementation(async () => ({
        subjects: structuredClone(subjects),
        stopped: false,
      }));
      vi.advanceTimersByTime(PATROL_UPDATES_REFRESH_MS);
      expect(api.getPatrolUpdateSubjects).toHaveBeenCalledOnce();
      await new Promise((resolve) => setTimeout(resolve, 20));
      expect(dialog).toBeInTheDocument();
    } finally {
      vi.useRealTimers();
    }
  });

  it('only shows the schedules to someone who cannot change them', async () => {
    access.canAct = false;
    await show([subject('a', 'agent', {}, plan()), subject('b', 'agent')]);
    expect(screen.queryByRole('button', { name: /^(?!Help)/ })).toBeNull();
  });
});
