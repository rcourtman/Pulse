import { Route, Router } from '@solidjs/router';
import { cleanup, render, screen } from '@solidjs/testing-library';
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest';
import { PatrolIntroduction } from '../PatrolIntroduction';

const mocks = vi.hoisted(() => ({ rounds: null as unknown, mayInstruct: true }));
vi.mock('@/stores/patrolRounds', () => ({
  patrolRoundsStore: { rounds: () => mocks.rounds },
}));
vi.mock('../patrolSessionAccess', () => ({
  sessionCanManagePatrolObjectives: () => mocks.mayInstruct,
}));

const looked = {
  enabled: true,
  completed_at: '2026-12-27T09:00:00Z',
  interval_seconds: 300,
  total: 47,
};
const open = () =>
  render(() => (
    <Router>
      <Route path="*" component={PatrolIntroduction} />
    </Router>
  ));

describe('PatrolIntroduction', () => {
  beforeEach(() => {
    localStorage.clear();
    mocks.rounds = looked;
    mocks.mayInstruct = true;
  });
  afterEach(cleanup);

  it('says what Patrol has looked at and offers a first instruction', () => {
    open();
    const panel = screen.getByRole('region', { name: 'Meet Patrol' });
    expect(panel).toHaveTextContent('It has already looked at 47 things Pulse monitors for you.');
    expect(panel).toHaveTextContent('Every 5 minutes. They use no AI');
    expect(screen.getByRole('link', { name: 'Give Patrol an instruction' })).toHaveAttribute(
      'href',
      '/patrol/protection',
    );
  });

  it('waits until Patrol has looked at something', () => {
    for (const rounds of [null, { ...looked, completed_at: undefined }, { ...looked, total: 0 }]) {
      mocks.rounds = rounds;
      open();
      expect(screen.queryByRole('region')).toBeNull();
      cleanup();
    }
  });

  it('offers no instruction to someone who may not give one', () => {
    mocks.mayInstruct = false;
    open();
    expect(screen.getByRole('region', { name: 'Meet Patrol' })).toBeInTheDocument();
    expect(screen.queryByRole('link', { name: 'Give Patrol an instruction' })).toBeNull();
  });
});
