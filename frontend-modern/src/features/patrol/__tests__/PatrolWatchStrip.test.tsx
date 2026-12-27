import { cleanup, fireEvent, render, screen, waitFor } from '@solidjs/testing-library';
import { Route, Router } from '@solidjs/router';
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest';
import type { PatrolObjective } from '@/api/patrol';
import { setKioskMode } from '@/utils/url';
import { PatrolWatchStrip } from '../PatrolWatchStrip';

const mocks = vi.hoisted(() => ({
  all: [] as PatrolObjective[],
  rounds: {} as Record<string, { state: string; issues?: unknown[] }>,
  change: vi.fn(),
  mayChange: true,
}));

vi.mock('@/stores/patrolWatches', () => ({
  patrolWatchStore: {
    use: () => {},
    all: () => mocks.all,
    forResource: (id: string) =>
      mocks.all.filter((objective) => objective.scope.resource_ids.includes(id)),
  },
}));
vi.mock('@/stores/patrolRounds', () => ({
  patrolRoundsStore: {
    use: () => {},
    rounds: () => ({ completed_at: new Date().toISOString() }),
    change: mocks.change,
    forResource: (id: string) => mocks.rounds[id],
  },
}));
vi.mock('../patrolSessionAccess', () => ({
  sessionCanManagePatrolObjectives: () => mocks.mayChange,
}));

const watch = (id: string, resourceId: string, state: string) =>
  ({
    id,
    brief: id,
    status: 'active',
    scope: { resource_ids: [resourceId] },
    coverage: { state: 'covered', reason_code: '', summary: '' },
    watch: { kind: 'running', state, summary: '', checked_at: new Date().toISOString() },
  }) as unknown as PatrolObjective;

const renderStrip = () =>
  render(() => (
    <Router>
      <Route path="*" component={() => <PatrolWatchStrip resourceIds={['vm-1', 'vm-2']} />} />
    </Router>
  ));

describe('PatrolWatchStrip', () => {
  beforeEach(() => {
    mocks.all = [];
    mocks.rounds = {};
    mocks.mayChange = true;
    mocks.change.mockReset().mockResolvedValue(undefined);
    localStorage.clear();
  });
  afterEach(cleanup);

  it('counts only what Patrol watches on this page', () => {
    mocks.all = [
      watch('a', 'vm-1', 'ok'),
      watch('b', 'vm-2', 'tripped'),
      watch('c', 'elsewhere', 'tripped'),
    ];
    renderStrip();
    expect(screen.getByTestId('patrol-watch-strip')).toHaveTextContent(
      'Patrol is watching 2 things here.',
    );
    expect(screen.getByText('1 needs you.')).toBeInTheDocument();
    expect(screen.getByRole('link', { name: 'Open Patrol' })).toHaveAttribute('href', '/patrol');
  });

  it('has no link on a view-only screen, which cannot open Patrol', () => {
    mocks.rounds = { 'vm-1': { state: 'ok' } };
    setKioskMode(true);
    renderStrip();
    expect(screen.getByTestId('patrol-watch-strip')).toBeInTheDocument();
    expect(screen.queryByRole('link', { name: 'Open Patrol' })).toBeNull();
    expect(screen.queryByTestId('patrol-checks-introduction')).toBeNull();
    setKioskMode(false);
  });

  it('does not claim to watch what it cannot read', () => {
    mocks.all = [watch('a', 'vm-1', 'unknown')];
    renderStrip();
    expect(screen.getByText('Patrol has no readings here yet.')).toBeInTheDocument();
  });

  it('says how much Patrol looks after without being asked', () => {
    mocks.rounds = {
      'vm-1': { state: 'ok' },
      'vm-2': {
        state: 'attention',
        issues: [{ check: 'disk', state: 'attention', summary: 'The disk is 95% full.' }],
      },
      elsewhere: { state: 'attention' },
    };
    renderStrip();
    expect(screen.getByTestId('patrol-watch-strip')).toHaveTextContent(
      'Patrol checks 2 things here.',
    );
    expect(screen.getByText('1 needs you.')).toBeInTheDocument();
    // A phone keeps the count and what needs the reader, on one line.
    expect(screen.getByText('1 needs you.')).not.toHaveClass('max-sm:hidden');
    expect(screen.getByText(/^Last look/)).toHaveClass('max-sm:hidden');
  });

  it('is not there when Patrol looks after nothing here', () => {
    mocks.rounds = { 'vm-1': { state: 'unknown' } };
    renderStrip();
    expect(screen.queryByTestId('patrol-watch-strip')).toBeNull();
  });

  it('introduces the everyday checks once', () => {
    mocks.rounds = { 'vm-1': { state: 'ok' } };
    renderStrip();
    expect(screen.getByTestId('patrol-checks-introduction')).toHaveTextContent(
      'New: everyday checks run every few minutes. They use no AI, change nothing and send no notifications.',
    );
    fireEvent.click(screen.getByRole('button', { name: 'Got it' }));
    expect(screen.queryByTestId('patrol-checks-introduction')).toBeNull();
    expect(mocks.change).not.toHaveBeenCalled();

    cleanup();
    renderStrip();
    expect(screen.getByTestId('patrol-watch-strip')).toBeInTheDocument();
    expect(screen.queryByTestId('patrol-checks-introduction')).toBeNull();
  });

  it('does not introduce them again to someone who met Patrol on its page', () => {
    localStorage.setItem('pulse-introduced-patrolWithoutAI', 'true');
    mocks.rounds = { 'vm-1': { state: 'ok' } };
    renderStrip();
    expect(screen.getByTestId('patrol-watch-strip')).toBeInTheDocument();
    expect(screen.queryByTestId('patrol-checks-introduction')).toBeNull();
  });

  it('turns the checks off from the introduction, and stays when that fails', async () => {
    mocks.rounds = { 'vm-1': { state: 'ok' } };
    mocks.change.mockRejectedValueOnce(new Error('offline'));
    renderStrip();
    const turnOff = () => screen.getByRole('button', { name: 'Turn off' });
    fireEvent.click(turnOff());
    await waitFor(() => expect(turnOff()).toBeEnabled());
    expect(screen.getByTestId('patrol-checks-introduction')).toBeInTheDocument();

    fireEvent.click(turnOff());
    await waitFor(() => expect(screen.queryByTestId('patrol-checks-introduction')).toBeNull());
    expect(mocks.change).toHaveBeenLastCalledWith({ enabled: false });
  });

  it('offers the switch only to those who may use it', () => {
    mocks.rounds = { 'vm-1': { state: 'ok' } };
    mocks.mayChange = false;
    renderStrip();
    expect(screen.queryByRole('button', { name: 'Turn off' })).toBeNull();
    expect(screen.getByRole('button', { name: 'Got it' })).toBeInTheDocument();
  });

  it('does not introduce the checks where only an instruction is followed', () => {
    mocks.all = [watch('a', 'vm-1', 'ok')];
    renderStrip();
    expect(screen.queryByTestId('patrol-checks-introduction')).toBeNull();
  });
});
