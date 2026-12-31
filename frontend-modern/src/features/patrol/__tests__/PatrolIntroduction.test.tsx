import { Route, Router } from '@solidjs/router';
import { cleanup, fireEvent, render, screen } from '@solidjs/testing-library';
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

  it('says what Patrol does and offers a first instruction', () => {
    open();
    const panel = screen.getByRole('region', { name: 'Meet Patrol' });
    expect(panel).toHaveTextContent(
      "Patrol's everyday checks look for problems without AI and change nothing.",
    );
    expect(screen.getByRole('link', { name: 'Give Patrol an instruction' })).toHaveAttribute(
      'href',
      '/patrol/protection',
    );
  });

  it('stays dismissed when the user returns to Patrol', () => {
    const view = open();
    fireEvent.click(screen.getByRole('button', { name: 'Got it' }));
    expect(screen.queryByRole('region', { name: 'Meet Patrol' })).toBeNull();
    view.unmount();
    open();
    expect(screen.queryByRole('region', { name: 'Meet Patrol' })).toBeNull();
  });

  it('waits until Patrol has looked at something', () => {
    for (const rounds of [
      null,
      { ...looked, completed_at: undefined },
      { ...looked, total: 0 },
      { ...looked, enabled: false },
    ]) {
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
