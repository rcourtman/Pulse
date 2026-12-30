import { cleanup, render, screen, waitFor } from '@solidjs/testing-library';
import { afterEach, describe, expect, it, vi } from 'vitest';
import type { PatrolUpdateSubject } from '@/api/patrol';

const { getPatrolUpdateSubjects, scheduled } = vi.hoisted(() => ({
  getPatrolUpdateSubjects: vi.fn(),
  scheduled: { count: 1 },
}));
vi.mock('@/api/patrol', () => ({ getPatrolUpdateSubjects }));
vi.mock('../patrolRounds', () => ({
  patrolRoundsStore: { rounds: () => ({ update_schedules: scheduled.count }) },
}));

import { PatrolUpdateMark } from '@/features/patrol/PatrolUpdateMark';
import { patrolUpdateHold } from '@/features/patrol/patrolUpdateHold';
import { patrolUpdatesStore } from '../patrolUpdates';

const schedule = { days: [], start_minute: 0, end_minute: 60, timezone: 'UTC', backup_days: 0 };
const subject = (
  plan: Partial<NonNullable<PatrolUpdateSubject['plan']>>,
  status: Partial<PatrolUpdateSubject['status']> = {},
): PatrolUpdateSubject => ({
  resource_id: 'web',
  name: 'web',
  type: 'agent',
  status: { waiting: 2, ...status },
  plan: { ...schedule, revision: 1, ...plan },
});

const Page = () => {
  patrolUpdatesStore.use();
  return <PatrolUpdateMark resourceId="web" />;
};

afterEach(() => {
  cleanup();
  getPatrolUpdateSubjects.mockReset();
  scheduled.count = 1;
});

describe('what Patrol decided about an update', () => {
  const skipped = {
    at: '',
    state: 'skipped' as const,
    summary: 'Not installed, because some of the same updates went wrong on db1.',
  };

  it.each([
    ['Patrol stopped', true, subject({ stopped: true })],
    ['Held back by Patrol', true, subject({ last_run: skipped })],
    ['Held back by Patrol', true, subject({ held: { since: '', summary: skipped.summary } })],
    ['Patrol is waiting', true, subject({ progress: { waited: true } }, { due: true })],
    ['Patrol is checking', true, subject({ watch: { from: '' } })],
    ['Patrol is updating', true, subject({}, { installing: true })],
    ['Patrol can’t update', false, subject({}, { gap: 'Its agent is offline.' })],
    ['Patrol updates this', false, subject({})],
    // Nothing waits any more, so an old reason to hold back no longer applies.
    ['Patrol updates this', false, subject({ last_run: skipped }, { waiting: 0 })],
  ])('says "%s"', (label, held, view) => {
    expect(patrolUpdateHold(view, false)).toMatchObject({ label, held });
  });

  it('keeps the reported gap separate from its explanation', () => {
    const gap = 'The agent needs systemd.';
    expect(patrolUpdateHold(subject({}, { gap }), false)).toMatchObject({
      reason: gap,
      detail: `Patrol installs nothing here. ${gap}`,
    });
  });

  it('does not promise scheduled updates after the license ends', () => {
    const view = subject({}, { needs_pro: true, due: true });
    expect(patrolUpdateHold(view, false)).toMatchObject({
      label: 'Patrol can’t update',
      detail: 'Installing updates on a schedule needs Pulse Pro.',
      held: false,
    });
    expect(patrolUpdateHold(view, true)?.label).toBe('Patrol stopped');
    expect(patrolUpdateHold({ ...view, plan: undefined }, false)).toBeUndefined();
  });

  it('keeps an uncertain result on hold without calling it a failed install', () => {
    const summary = "Pulse can't tell whether the updates finished.";
    const view = subject({ stopped: true, last_run: { at: '', state: 'failed', summary } });
    expect(patrolUpdateHold(view, false)).toMatchObject({
      held: true,
      detail: `Patrol stopped installing updates here. ${summary}`,
    });
  });

  it('gives the reason, and says when somebody stopped every change', () => {
    expect(patrolUpdateHold(subject({ last_run: skipped }), false)?.detail).toContain('db1');
    expect(patrolUpdateHold(subject({}), true)).toMatchObject({ held: true });
    expect(patrolUpdateHold({ ...subject({}), plan: undefined }, true)).toBeUndefined();
  });
});

describe('the update marks', () => {
  it('shows the decision, and forgets it when the page closes', async () => {
    getPatrolUpdateSubjects.mockResolvedValue({
      subjects: [subject({ stopped: true })],
      stopped: false,
    });
    const page = render(() => <Page />);
    expect(await screen.findByText('Patrol stopped')).toBeInTheDocument();
    page.unmount();
    expect(patrolUpdatesStore.forResource('web')).toBeUndefined();
  });

  it('looks more often while something is being installed', async () => {
    vi.useFakeTimers({ shouldAdvanceTime: true });
    try {
      const view = (status: Partial<PatrolUpdateSubject['status']>) => ({
        subjects: [subject({}, status)],
        stopped: false,
      });
      getPatrolUpdateSubjects.mockResolvedValue(view({ installing: true }));
      render(() => <Page />);
      await waitFor(() => expect(patrolUpdatesStore.subjects()).toHaveLength(1));
      expect(patrolUpdatesStore.forResource('web')?.installing).toBe(true);
      getPatrolUpdateSubjects.mockResolvedValue(view({ due: true }));
      await vi.advanceTimersByTimeAsync(5_000);
      expect(getPatrolUpdateSubjects).toHaveBeenCalledTimes(2);
      expect(patrolUpdatesStore.forResource('web')?.installing).toBeFalsy();
      getPatrolUpdateSubjects.mockResolvedValue(view({}));
      await vi.advanceTimersByTimeAsync(15_000);
      expect(getPatrolUpdateSubjects).toHaveBeenCalledTimes(3);
      await vi.advanceTimersByTimeAsync(30_000);
      expect(getPatrolUpdateSubjects).toHaveBeenCalledTimes(3);
    } finally {
      vi.useRealTimers();
    }
  });

  it('asks for nothing where nobody made a schedule', async () => {
    scheduled.count = 0;
    render(() => <Page />);
    await Promise.resolve();
    expect(getPatrolUpdateSubjects).not.toHaveBeenCalled();
  });

  it('stays quiet when Patrol cannot be read', async () => {
    getPatrolUpdateSubjects.mockRejectedValue(new Error('403'));
    render(() => <Page />);
    await waitFor(() => expect(getPatrolUpdateSubjects).toHaveBeenCalled());
    expect(screen.queryByTestId('patrol-update-mark')).toBeNull();
  });
});
